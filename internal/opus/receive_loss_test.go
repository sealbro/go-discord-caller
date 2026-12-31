package opus

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	hraban "github.com/hraban/opus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

const (
	missingFrames   = "gdc.opus.receive.frames.missing.total"
	recoveredFrames = "gdc.opus.receive.frames.recovered.total"
	// recoveredSISDRFloor sits between the stream with five frames rebuilt
	// from FEC (26 dB against the lossless decode) and the same frames only
	// concealed (18 dB).
	recoveredSISDRFloor = 22.0
)

func receiveSeq(t *testing.T, r *VoiceReceiver, userID snowflake.ID, seq uint16, timestamp uint32, opus []byte) {
	t.Helper()
	if err := r.ReceiveOpusFrame(userID, &voice.Packet{Sequence: seq, Timestamp: timestamp, Opus: opus}); err != nil {
		t.Fatalf("ReceiveOpusFrame: %v", err)
	}
}

func TestReceiverCountsFramesMissingFromAStream(t *testing.T) {
	for _, tc := range []struct {
		name    string
		packets [][2]uint32 // sequence, timestamp in frames
		want    int64
	}{
		{"consecutive", [][2]uint32{{10, 0}, {11, 1}, {12, 2}}, 0},
		{"one lost", [][2]uint32{{10, 0}, {11, 1}, {13, 3}}, 1},
		{"three lost", [][2]uint32{{10, 0}, {14, 4}}, 3},
		// Discord sends nothing while a user is silent: the timestamp moves on,
		// the sequence number does not.
		{"pause in speech", [][2]uint32{{10, 0}, {11, 50}}, 0},
		{"sequence wraps", [][2]uint32{{65534, 0}, {65535, 1}, {1, 3}}, 1},
		// Another payload type took a sequence number, no audio is missing.
		{"sequence skips, timestamp does not", [][2]uint32{{10, 0}, {12, 1}}, 0},
		// Loss running into a pause cannot be told apart from the pause.
		{"gap into a pause", [][2]uint32{{10, 0}, {13, 50}}, 0},
		// A late packet arrives after its successor: not a loss.
		{"reordered", [][2]uint32{{10, 0}, {12, 2}, {11, 1}, {13, 3}}, 1},
		{"duplicate", [][2]uint32{{10, 0}, {10, 0}, {11, 1}}, 0},
		// Over a second missing is a restarted stream, not loss.
		{"restart", [][2]uint32{{10, 0}, {200, 190}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, reader := copyModeReceiver(t)
			for _, p := range tc.packets {
				receiveSeq(t, r, 7, uint16(p[0]), 1000+p[1]*mixerFrameSize, copyFrame)
			}
			if got := counterTotal(t, reader, missingFrames); got != tc.want {
				t.Errorf("missing frames = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestReceiverTracksMissingFramesPerUser(t *testing.T) {
	r, reader := copyModeReceiver(t)
	receiveSeq(t, r, 7, 10, 1000, copyFrame)
	receiveSeq(t, r, 8, 500, 9000, copyFrame)
	receiveSeq(t, r, 7, 11, 1000+mixerFrameSize, copyFrame)
	receiveSeq(t, r, 8, 501, 9000+mixerFrameSize, copyFrame)
	if got := counterTotal(t, reader, missingFrames); got != 0 {
		t.Errorf("missing frames = %d, want 0 for two interleaved gapless streams", got)
	}
}

// clientPackets encodes speech the way a Discord client sends it: voice mode
// with in-band FEC, so a lost packet can be rebuilt from the next one.
func clientPackets(t *testing.T, pcm []int16) [][]byte {
	t.Helper()
	return encodePackets(t, pcm, true)
}

func encodePackets(t *testing.T, pcm []int16, fec bool) [][]byte {
	t.Helper()
	enc, err := hraban.NewEncoder(MixerSampleRate, Channels(), hraban.AppVoIP)
	if err != nil {
		t.Fatalf("new encoder: %v", err)
	}
	for _, set := range []error{enc.SetBitrate(64000), enc.SetInBandFEC(fec), enc.SetPacketLossPerc(10)} {
		if set != nil {
			t.Fatalf("configure encoder: %v", set)
		}
	}
	frameLen := PCMLen()
	buf := make([]byte, encodedFrameCap)
	packets := make([][]byte, len(pcm)/frameLen)
	for i := range packets {
		n, err := enc.Encode(pcm[i*frameLen:(i+1)*frameLen], buf)
		if err != nil {
			t.Fatalf("encode frame %d: %v", i, err)
		}
		packets[i] = append([]byte(nil), buf[:n]...)
	}
	return packets
}

// receiveWithLoss sends packets as user 7's stream, skipping the lost ones,
// to a receiver feeding one mixer input, and returns the PCM that reached the
// input, frame by frame, and the receiver's metrics.
func receiveWithLoss(t *testing.T, packets [][]byte, lost map[int]bool) ([]int16, *sdkmetric.ManualReader) {
	t.Helper()
	input := newSource()
	r, reader := receiverWithMetrics(t, FanoutInstall{SourceTargets: map[snowflake.ID][]*SourceBuffer{7: {input}}})
	var got []int16
	for i, pkt := range packets {
		if lost[i] {
			continue
		}
		receiveSeq(t, r, 7, uint16(100+i), uint32(5000+i*mixerFrameSize), pkt)
		for f, ok := input.Pull(); ok; f, ok = input.Pull() {
			got = append(got, f.PCM...)
			PutPCM(f.PCM)
			if f.Opus != nil {
				PutEncodedFrame(f.Opus)
			}
		}
	}
	return got, reader
}

// A packet lost between a caller's client and the bot used to leave a hole
// the mixer closed up: every later frame of that caller moved 20 ms earlier
// against the others, and the lost words were gone.
func TestReceiverRebuildsLostFrames(t *testing.T) {
	packets := clientPackets(t, loopSpeech(loadSpeech(t, "alex"), qualityTestFrames, 0))
	lost := map[int]bool{30: true, 60: true, 90: true, 120: true, 121: true}
	clean := decodeOpusFrames(t, packets)

	got, reader := receiveWithLoss(t, packets, lost)

	if want := len(packets) * PCMLen(); len(got) != want {
		t.Fatalf("mixer input got %d frames for %d sent with %d lost, want all %d",
			len(got)/PCMLen(), len(packets), len(lost), len(packets))
	}
	if s := siSDR(clean, got); s < recoveredSISDRFloor {
		t.Errorf("rebuilt stream SI-SDR %.1f dB against the lossless decode, want at least %.1f dB", s, recoveredSISDRFloor)
	}
	if n := counterTotal(t, reader, recoveredFrames); n != int64(len(lost)) {
		t.Errorf("recovered frames = %d, want %d", n, len(lost))
	}
	// The last frame of each run comes from the next packet's FEC data: 30,
	// 60, 90 and 121. Frame 120 has no packet after it that carries it.
	if n := counterWithAttr(t, reader, recoveredFrames, "method", "fec"); n != 4 {
		t.Errorf("frames rebuilt from FEC = %d, want 4", n)
	}
	if n := counterWithAttr(t, reader, recoveredFrames, "method", "plc"); n != 1 {
		t.Errorf("frames concealed = %d, want 1", n)
	}
}

// A client that sends no FEC data leaves nothing to rebuild from, so every
// filled frame is concealment, even the one before a received packet.
func TestReceiverCountsFramesWithoutFECAsConcealed(t *testing.T) {
	packets := encodePackets(t, loopSpeech(loadSpeech(t, "alex"), 60, 0), false)
	_, reader := receiveWithLoss(t, packets, map[int]bool{20: true, 40: true, 41: true})
	if n := counterWithAttr(t, reader, recoveredFrames, "method", "plc"); n != 3 {
		t.Errorf("frames concealed = %d, want 3", n)
	}
	if n := counterWithAttr(t, reader, recoveredFrames, "method", "fec"); n != 0 {
		t.Errorf("frames rebuilt from FEC = %d, want 0 from packets without FEC data", n)
	}
}

// Filling a long gap would play invented audio and add its length to the
// caller's delay, so only short runs are rebuilt.
func TestReceiverLeavesLongGapsUnfilled(t *testing.T) {
	packets := clientPackets(t, loopSpeech(loadSpeech(t, "alex"), 60, 0))
	got, _ := receiveWithLoss(t, packets, map[int]bool{20: true, 21: true, 22: true})
	if want := (len(packets) - 3) * PCMLen(); len(got) != want {
		t.Errorf("mixer input got %d frames, want %d: a 3-frame gap is not filled", len(got)/PCMLen(), want/PCMLen())
	}
}

// A frame the receiver rebuilt has no packet of its own. When it is the only
// frame of a tick, the mixer cannot forward a packet and has to encode it: an
// empty packet would tell disgo there is nothing to send.
func TestMixerEncodesALoneFrameWithoutAPacket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, col := newTestMixer(t)
		src := newSource()
		m.AddInput(newID(), src)
		time.Sleep(mixerFrameDur / 2)
		src.Feed(Frame{PCM: sinePCM(440, 0, testAmplitude), CreatedAt: time.Now()})
		runTicks(1)

		packets := col.from(0)
		if len(packets) != 1 || len(packets[0]) == 0 {
			t.Fatalf("mixer emitted %d packets, first %d bytes; want one non-empty packet", len(packets), firstLen(packets))
		}
		if pcm := decodeOpusFrames(t, packets); rmsInt16(pcm) < testAmplitude/4 {
			t.Errorf("encoded frame decodes to RMS %.0f, want the tone back", rmsInt16(pcm))
		}
	})
}

func firstLen(packets [][]byte) int {
	if len(packets) == 0 {
		return 0
	}
	return len(packets[0])
}
