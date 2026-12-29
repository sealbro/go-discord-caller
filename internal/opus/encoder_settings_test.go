package opus

import (
	"testing"
	"testing/synctest"
)

func useEncoderSettings(t testing.TB, s EncoderSettings) {
	t.Helper()
	if err := SetEncoderSettings(s); err != nil {
		t.Fatalf("SetEncoderSettings(%+v): %v", s, err)
	}
	t.Cleanup(func() {
		if err := SetEncoderSettings(DefaultEncoderSettings); err != nil {
			t.Errorf("restore encoder settings: %v", err)
		}
	})
}

// libopus carries FEC only in hybrid mode and below complexity 7 stops
// choosing it at the default expected loss, so a lower complexity must not
// quietly turn FEC off. A libopus upgrade that moves the threshold fails here.
func TestEveryComplexityKeepsFEC(t *testing.T) {
	useChannels(t, 1)
	sources := speechSources(t, 2, 100)
	for c := 0; c <= 10; c++ {
		for _, fec := range []bool{true, false} {
			useEncoderSettings(t, EncoderSettings{Complexity: c, FEC: fec})
			var packets [][]byte
			synctest.Test(t, func(t *testing.T) { packets = mixPackets(t, sources, mixSettings{bitrate: DefaultBitrate}) })
			mode := opusMode(packets)
			if fec && mode != "hybrid" {
				t.Errorf("complexity %d, FEC on: packets in %s mode, want hybrid, the only mode that carries FEC", c, mode)
			}
			if !fec && mode == "hybrid" {
				t.Errorf("complexity %d, FEC off: packets in hybrid mode, want CELT", c)
			}
		}
	}
}

func TestSetEncoderSettingsRejectsComplexityOutOfRange(t *testing.T) {
	for _, c := range []int{-1, 11} {
		if err := SetEncoderSettings(EncoderSettings{Complexity: c, FEC: true}); err == nil {
			t.Errorf("SetEncoderSettings(complexity %d) = nil, want an error", c)
		}
	}
	if got := CurrentEncoderSettings(); got != DefaultEncoderSettings {
		t.Errorf("after rejected settings: %+v, want the defaults %+v", got, DefaultEncoderSettings)
	}
}
