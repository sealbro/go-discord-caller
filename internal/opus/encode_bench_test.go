package opus

import (
	"fmt"
	"testing"

	hraban "github.com/hraban/opus"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// benchFrames is 5 s of a two-voice mix, long enough to cover speech and
// pauses, as the encoder's mode decisions depend on the signal.
const benchFrames = 250

type encoderSettings struct {
	complexity   int
	fec          bool
	expectedLoss int
}

func (s encoderSettings) String() string {
	fec := "fec"
	if !s.fec {
		fec = "nofec"
	}
	return fmt.Sprintf("c%d-%s-el%d", s.complexity, fec, s.expectedLoss)
}

// benchEncoderSettings pairs every complexity with production's FEC and
// expected loss, and adds the cases the quality matrix compares them with:
// FEC off, and 6 % expected loss, which keeps hybrid mode below complexity 7.
var benchEncoderSettings = func() []encoderSettings {
	var out []encoderSettings
	for _, c := range []int{10, 8, 7, 6, 5, 4, 2, 0} {
		out = append(out, encoderSettings{complexity: c, fec: true, expectedLoss: 5})
	}
	return append(out,
		encoderSettings{complexity: 8, fec: false, expectedLoss: 5},
		encoderSettings{complexity: 6, fec: true, expectedLoss: 6},
		encoderSettings{complexity: 5, fec: true, expectedLoss: 6},
	)
}()

// BenchmarkMixerEncode times one mixer encode of a 20 ms frame per setting,
// and reports the share of packets encoded in hybrid mode, so a cost can be
// read next to the mode that caused it. Run with `make bench-opus`.
func BenchmarkMixerEncode(b *testing.B) {
	for _, tc := range channelCases {
		for _, s := range benchEncoderSettings {
			b.Run(tc.name+"/"+s.String(), func(b *testing.B) {
				useChannels(b, tc.channels)
				pcm := idealMix(speechSources(b, 2, benchFrames))
				enc := benchEncoder(b, s)
				frameLen := PCMLen()
				buf := make([]byte, encodedFrameCap)
				hybrid := 0
				b.ResetTimer()
				for i := range b.N {
					f := i % benchFrames
					n, err := enc.Encode(pcm[f*frameLen:(f+1)*frameLen], buf)
					if err != nil {
						b.Fatal(err)
					}
					if config := buf[0] >> 3; n > 0 && config >= 12 && config < 16 {
						hybrid++
					}
				}
				b.ReportMetric(float64(hybrid)/float64(b.N), "hybrid/op")
			})
		}
	}
}

// benchEncoder is a mixer's encoder with s applied on top of its defaults.
func benchEncoder(b *testing.B, s encoderSettings) *hraban.Encoder {
	b.Helper()
	m, err := NewMixer(telemetry.OpusRecorder{})
	if err != nil {
		b.Fatalf("NewMixer: %v", err)
	}
	for name, err := range map[string]error{
		"complexity":    m.enc.SetComplexity(s.complexity),
		"FEC":           m.enc.SetInBandFEC(s.fec),
		"expected loss": m.enc.SetPacketLossPerc(s.expectedLoss),
	} {
		if err != nil {
			b.Fatalf("set %s: %v", name, err)
		}
	}
	return m.enc
}

// BenchmarkListenerDecode times what a listener does per 20 ms frame of
// production mixer output: a normal decode, rebuilding a lost frame from the
// next packet's FEC, and concealing it without. Concealment follows an
// untimed decode, as a decoder that has heard nothing conceals with silence
// for almost nothing.
func BenchmarkListenerDecode(b *testing.B) {
	for _, tc := range channelCases {
		b.Run(tc.name, func(b *testing.B) {
			useChannels(b, tc.channels)
			pcm := idealMix(speechSources(b, 2, benchFrames))
			enc := benchEncoder(b, encoderSettings{complexity: mixerComplexity, fec: true, expectedLoss: 5})
			frameLen := PCMLen()
			packets := make([][]byte, benchFrames)
			for f := range packets {
				buf := make([]byte, encodedFrameCap)
				n, err := enc.Encode(pcm[f*frameLen:(f+1)*frameLen], buf)
				if err != nil {
					b.Fatal(err)
				}
				packets[f] = buf[:n]
			}
			decode := func(d *hraban.Decoder, p []byte, out []int16) error { _, err := d.Decode(p, out); return err }
			for _, step := range []struct {
				name    string
				primeBy func(*hraban.Decoder, []byte, []int16) error
				decode  func(*hraban.Decoder, []byte, []int16) error
			}{
				{"decode", nil, decode},
				{"fec", nil, func(d *hraban.Decoder, p []byte, out []int16) error { return d.DecodeFEC(p, out) }},
				{"plc", decode, func(d *hraban.Decoder, _ []byte, out []int16) error { return d.DecodePLC(out) }},
			} {
				b.Run(step.name, func(b *testing.B) {
					dec, err := hraban.NewDecoder(MixerSampleRate, tc.channels)
					if err != nil {
						b.Fatal(err)
					}
					out := make([]int16, frameLen)
					b.ResetTimer()
					for i := range b.N {
						p := packets[i%benchFrames]
						if step.primeBy != nil {
							b.StopTimer()
							if err := step.primeBy(dec, p, out); err != nil {
								b.Fatal(err)
							}
							b.StartTimer()
						}
						if err := step.decode(dec, p, out); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}
