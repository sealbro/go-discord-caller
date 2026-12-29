package opus

import (
	"math"
	"testing"
	"testing/synctest"
)

// Floors sit about 3 dB under what production settings score (64 kbps, FEC
// on: 13.8 to 14.1 dB mixed, 12.3 to 12.6 dB relayed), so libopus differences
// between machines pass and a real loss does not. `make test-quality` runs
// the full matrix.
const (
	qualityTestFrames = 150 // 3 s
	mixSISDRFloor     = 11.0
	relaySISDRFloor   = 9.0
	maxLevelChangeDB  = 1.0
)

func TestMixSoundsLikeTheIdealMix(t *testing.T) {
	for _, tc := range channelCases {
		t.Run(tc.name, func(t *testing.T) {
			useChannels(t, tc.channels)
			sources := speechSources(t, 2, qualityTestFrames)
			var out []int16
			synctest.Test(t, func(t *testing.T) { out = mixPCM(t, sources, productionMix) })
			assertQuality(t, scoreAgainst(idealMix(sources), out, tc.channels), mixSISDRFloor)
		})
	}
}

// A guest hears the host's relay mix re-encoded by its own channel mixer, so
// the loss of two encodes adds up.
func TestRelayChainSoundsLikeTheIdealMix(t *testing.T) {
	for _, tc := range channelCases {
		t.Run(tc.name, func(t *testing.T) {
			useChannels(t, tc.channels)
			sources := speechSources(t, 3, qualityTestFrames)
			var out, ideal []int16
			synctest.Test(t, func(t *testing.T) { out, ideal = relayChain(t, sources[:2], sources[2], productionMix) })
			assertQuality(t, scoreAgainst(ideal, out, tc.channels), relaySISDRFloor)
		})
	}
}

func TestStereoMixKeepsTheChannelLayout(t *testing.T) {
	useChannels(t, 2)
	sources := speechSources(t, 2, qualityTestFrames)
	for _, src := range sources {
		for i := 1; i < len(src); i += 2 {
			src[i] = 0
		}
	}
	var out []int16
	synctest.Test(t, func(t *testing.T) { out = mixPCM(t, sources, productionMix) })
	left, right := channelRMS(out, 2, 0), channelRMS(out, 2, 1)
	if balance := 20 * math.Log10(right/left); balance > -20 {
		t.Errorf("left-only voices: right channel at %.1f dB of the left, want under -20 dB", balance)
	}
}

func assertQuality(t *testing.T, s qualityScore, floor float64) {
	t.Helper()
	if s.SISDR < floor {
		t.Errorf("SI-SDR %.1f dB against the ideal mix, want at least %.1f dB", s.SISDR, floor)
	}
	if math.Abs(s.LevelDB) > maxLevelChangeDB {
		t.Errorf("level %+.2f dB against the ideal mix, want within %.1f dB", s.LevelDB, maxLevelChangeDB)
	}
	if s.Clipped != 0 {
		t.Errorf("%d clipped samples, want none", s.Clipped)
	}
}

// Production encodes with in-band FEC so a listener's client can rebuild a
// lost packet from the next one. If the packets stop carrying it, FEC decoding
// falls back to concealment and the two score the same.
func TestMixPacketsCarryFECForLostPackets(t *testing.T) {
	const minFECGainDB = 1.5 // the 6 s matrix case gains 2.5 dB
	for _, tc := range channelCases {
		t.Run(tc.name, func(t *testing.T) {
			useChannels(t, tc.channels)
			sources := speechSources(t, 2, qualityTestFrames)
			var packets [][]byte
			synctest.Test(t, func(t *testing.T) { packets = mixPackets(t, sources, productionMix) })
			lost := lostPackets(len(packets), packetLoss{rate: 0.05, burst: 1}, 0)
			ideal := idealMix(sources)
			withFEC := scoreAgainst(ideal, decodeAsListener(t, packets, lost, true), tc.channels)
			concealed := scoreAgainst(ideal, decodeAsListener(t, packets, lost, false), tc.channels)
			gain := withFEC.SISDR - concealed.SISDR
			if gain < minFECGainDB {
				t.Errorf("5 %% loss: FEC recovery %.1f dB, concealment %.1f dB: gain %.1f dB, want at least %.1f dB",
					withFEC.SISDR, concealed.SISDR, gain, minFECGainDB)
			}
		})
	}
}
