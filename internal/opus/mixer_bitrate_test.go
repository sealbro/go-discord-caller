package opus

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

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

// mixNoise runs a mixer built with opts over two noise sources for ticks
// ticks, so every tick takes the decode-mix-encode path, and returns the
// packets it emits. Call it inside a synctest bubble.
func mixNoise(t *testing.T, rec telemetry.OpusRecorder, ticks int, opts ...MixerOption) [][]byte {
	t.Helper()
	m, err := NewMixer(rec, opts...)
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
	return packets
}

func totalBytes(packets [][]byte) int {
	total := 0
	for _, p := range packets {
		total += len(p)
	}
	return total
}

// meanMixedPacketSize is the mean size of the packets mixNoise emits.
func meanMixedPacketSize(t *testing.T, opts ...MixerOption) int {
	t.Helper()
	const ticks = 50
	var mean int
	synctest.Test(t, func(t *testing.T) {
		mean = totalBytes(mixNoise(t, telemetry.OpusRecorder{}, ticks, opts...)) / ticks
	})
	return mean
}

// The encoded-bytes counter is how production shows the bitrate a mix really
// went out at, so it must count exactly what the mixer emitted.
func TestMixerCountsTheBytesItEncodes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := sdkmetric.NewManualReader()
		metrics, err := telemetry.NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("mixer_test"))
		if err != nil {
			t.Fatalf("NewMetrics: %v", err)
		}
		want := totalBytes(mixNoise(t, metrics.Opus.For("guild-1"), 10, WithBitrate(128000)))

		// The counter's first two exports after a change carry the previous value.
		var rm metricdata.ResourceMetrics
		for range 3 {
			if err := reader.Collect(context.Background(), &rm); err != nil {
				t.Fatalf("Collect: %v", err)
			}
		}
		for _, sm := range rm.ScopeMetrics {
			for _, md := range sm.Metrics {
				if md.Name != "gdc.mixer.encoded.bytes.total" {
					continue
				}
				sum, ok := md.Data.(metricdata.Sum[int64])
				if !ok || len(sum.DataPoints) != 1 {
					t.Fatalf("%s = %T with %d points, want one counter point", md.Name, md.Data, len(sum.DataPoints))
				}
				if g, _ := sum.DataPoints[0].Attributes.Value("guild_id"); g.AsString() != "guild-1" {
					t.Errorf("guild_id = %q, want guild-1", g.AsString())
				}
				if got := sum.DataPoints[0].Value; got != int64(want) {
					t.Errorf("encoded bytes counted = %d, want the %d bytes emitted", got, want)
				}
				return
			}
		}
		t.Fatal("gdc.mixer.encoded.bytes.total was not recorded")
	})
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

// The relay copies every mixed packet once per guest listener, 50 times a
// second, so a packet too big for the pool costs an allocation each time.
func TestMixedPacketCopiesComeFromThePool(t *testing.T) {
	if raceDetector {
		t.Skip("sync.Pool drops buffers at random under the race detector")
	}
	for _, bps := range []int{DefaultBitrate, 128000, MaxBitrate} {
		packet := make([]byte, bps/400)
		copyOnce := func() { PutEncodedFrame(CopyOpusFrame(packet)) }
		copyOnce()
		if allocs := testing.AllocsPerRun(200, copyOnce); allocs != 0 {
			t.Errorf("copying a %d-byte packet (%d bit/s) allocates %.0f times, want 0", len(packet), bps, allocs)
		}
	}
}
