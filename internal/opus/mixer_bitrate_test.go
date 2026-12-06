package opus

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// noisePCM returns a stereo 20 ms frame of pseudo-random noise. Noise rather
// than a sine: a pure tone compresses far below any target bitrate, so it
// would encode the same at every setting.
func noisePCM(seed *uint32, amplitude int) []int16 {
	pcm := GetPCM()
	for i := range pcm {
		*seed = *seed*1664525 + 1013904223
		pcm[i] = int16(int(*seed>>16)%(2*amplitude) - amplitude)
	}
	return pcm
}

// meanMixedPacketSize runs a mixer built with opts over two noise sources, so
// every tick takes the decode-mix-encode path, and returns the mean size of
// the packets it emits.
func meanMixedPacketSize(t *testing.T, opts ...MixerOption) int {
	t.Helper()
	const ticks = 50
	var mean int
	synctest.Test(t, func(t *testing.T) {
		m, err := NewMixer(telemetry.OpusRecorder{}, opts...)
		if err != nil {
			t.Fatalf("NewMixer: %v", err)
		}
		col := &outputCollector{}
		m.SetSink(col.sink)
		runMixer(t, m)
		a, b := newSource(), newSource()
		m.AddInput(newID(), a)
		m.AddInput(newID(), b)

		seed := uint32(1)
		time.Sleep(mixerFrameDur / 2)
		for range ticks {
			a.Feed(Frame{PCM: noisePCM(&seed, testAmplitude), CreatedAt: time.Now()})
			b.Feed(Frame{PCM: noisePCM(&seed, testAmplitude), CreatedAt: time.Now()})
			runTicks(1)
		}

		packets := col.from(0)
		if len(packets) != ticks {
			t.Fatalf("mixer emitted %d packets, want %d", len(packets), ticks)
		}
		total := 0
		for _, p := range packets {
			total += len(p)
		}
		mean = total / len(packets)
	})
	return mean
}

func TestMixerEncodesAtConfiguredBitrate(t *testing.T) {
	t.Parallel()
	const highBitrate = 256000
	defaultSize := meanMixedPacketSize(t)
	highSize := meanMixedPacketSize(t, WithBitrate(highBitrate))

	// A 20 ms frame at b bit/s is b/400 bytes. VBR lands near the target on
	// noise but not exactly on it, so check each against half its nominal size
	// and that the higher setting really produced bigger packets.
	if want := DefaultBitrate / 400 / 2; defaultSize < want {
		t.Errorf("default mixer: mean packet %d bytes, want at least %d", defaultSize, want)
	}
	if want := highBitrate / 400 / 2; highSize < want {
		t.Errorf("WithBitrate(%d): mean packet %d bytes, want at least %d (default gave %d)",
			highBitrate, highSize, want, defaultSize)
	}
	if highSize <= defaultSize*2 {
		t.Errorf("WithBitrate(%d): mean packet %d bytes, not over twice the default's %d",
			highBitrate, highSize, defaultSize)
	}
}
