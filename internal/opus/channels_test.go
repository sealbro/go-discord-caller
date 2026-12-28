package opus

import (
	"testing"
	"testing/synctest"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	hraban "github.com/hraban/opus"

	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// useChannels sets the process-wide channel count for one test and restores
// stereo after it. A test calling it must not call t.Parallel: parallel tests
// only resume once every sequential test of the package has finished, so they
// never see the changed count.
func useChannels(t *testing.T, n int) {
	t.Helper()
	if err := SetChannels(n); err != nil {
		t.Fatalf("SetChannels(%d): %v", n, err)
	}
	t.Cleanup(func() {
		if err := SetChannels(maxChannels); err != nil {
			t.Errorf("restore channels: %v", err)
		}
	})
}

var channelCases = []struct {
	name     string
	channels int
}{
	{"mono", 1},
	{"stereo", 2},
}

// tocStereo reports the stereo flag of an Opus packet's TOC byte (RFC 6716
// §3.1), which says how many channels the packet was encoded with.
func tocStereo(pkt []byte) bool { return pkt[0]&0x04 != 0 }

func TestSetChannelsRejectsOtherCounts(t *testing.T) {
	for _, n := range []int{0, 3, -1} {
		if err := SetChannels(n); err == nil {
			t.Errorf("SetChannels(%d) = nil, want an error", n)
		}
	}
	if got := Channels(); got != maxChannels {
		t.Errorf("Channels() = %d after rejected settings, want the default %d", got, maxChannels)
	}
}

func TestMixerEncodesWithTheConfiguredChannels(t *testing.T) {
	for _, tc := range channelCases {
		t.Run(tc.name, func(t *testing.T) {
			useChannels(t, tc.channels)
			synctest.Test(t, func(t *testing.T) {
				for i, pkt := range mixNoise(t, telemetry.OpusRecorder{}, 5) {
					if got := tocStereo(pkt); got != (tc.channels == 2) {
						t.Fatalf("mixed packet %d: stereo flag %v, want %v for %d channel(s)", i, got, tc.channels == 2, tc.channels)
					}
				}
			})
		})
	}
}

// Discord clients send stereo-coded Opus whatever the mixer runs at, so the
// receiver has to decode it to the mixer's layout: a mono mixer summing stereo
// PCM would read past its own frame.
func TestReceiverDecodesCallersToTheConfiguredChannels(t *testing.T) {
	stereoEnc, err := hraban.NewEncoder(MixerSampleRate, 2, hraban.AppVoIP)
	if err != nil {
		t.Fatalf("new encoder: %v", err)
	}
	pcm := make([]int16, mixerFrameSize*2)
	for i := range pcm {
		pcm[i] = int16((i % 64) * 200)
	}
	raw := make([]byte, 4096)
	n, err := stereoEnc.Encode(pcm, raw)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	callerPacket := raw[:n]

	for _, tc := range channelCases {
		t.Run(tc.name, func(t *testing.T) {
			useChannels(t, tc.channels)
			const caller = 7
			src := newSource()
			handle := NewFanoutHandle()
			handle.Install(FanoutInstall{SourceTargets: map[snowflake.ID][]*SourceBuffer{caller: {src}}})
			receiver := NewVoiceReceiver(0, nil, telemetry.OpusRecorder{}, handle)

			if err := receiver.ReceiveOpusFrame(caller, &voice.Packet{Opus: callerPacket}); err != nil {
				t.Fatalf("ReceiveOpusFrame: %v", err)
			}
			f, ok := src.Pull()
			if !ok {
				t.Fatal("the caller's frame never reached the mixer input")
			}
			if want := mixerFrameSize * tc.channels; len(f.PCM) != want {
				t.Errorf("mixer input got %d PCM samples, want %d for %d channel(s)", len(f.PCM), want, tc.channels)
			}
		})
	}
}
