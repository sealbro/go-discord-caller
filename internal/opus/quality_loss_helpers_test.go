package opus

import (
	"math/rand/v2"
	"testing"

	hraban "github.com/hraban/opus"
)

// packetLoss describes which packets a listener never receives. Loss is
// modelled only on the speaker-to-listener leg: the relay between guilds runs
// in one process, and the owner's receiver neither conceals nor recovers loss.
type packetLoss struct {
	name string
	rate float64 // average share of packets lost
	// burst is the mean run of consecutive losses; 1 drops each packet
	// independently.
	burst float64
}

var noLoss = packetLoss{name: "noloss"}

// lostPackets marks n packets lost or not, the same for every run with the
// same seed; give each independent stream its own. A bursty
// pattern is a two-state Gilbert model: from received, a loss starts with
// probability rate/(burst*(1-rate)); a loss run ends with probability 1/burst,
// which keeps the average at rate.
func lostPackets(n int, l packetLoss, seed uint64) []bool {
	lost := make([]bool, n)
	if l.rate == 0 {
		return lost
	}
	rng := rand.New(rand.NewPCG(1, 2+seed))
	start, end := l.rate, 1-l.rate
	if l.burst > 1 {
		start, end = l.rate/(l.burst*(1-l.rate)), 1/l.burst
	}
	inLoss := false
	for i := range lost {
		if inLoss {
			inLoss = rng.Float64() >= end
		} else {
			inLoss = rng.Float64() < start
		}
		lost[i] = inLoss
	}
	return lost
}

// decodeAsListener decodes packets the way a Discord client does with some
// lost: a lost packet is rebuilt from the FEC data of the next one when that
// arrived (libopus falls back to concealment when it carries none), and
// concealed otherwise. With useFEC false every loss is concealed.
func decodeAsListener(t *testing.T, packets [][]byte, lost []bool, useFEC bool) []int16 {
	t.Helper()
	dec, err := hraban.NewDecoder(MixerSampleRate, Channels())
	if err != nil {
		t.Fatalf("new decoder: %v", err)
	}
	frame := make([]int16, PCMLen())
	out := make([]int16, 0, len(packets)*PCMLen())
	for i, pkt := range packets {
		switch {
		case !lost[i]:
			n, err := dec.Decode(pkt, frame)
			if err != nil {
				t.Fatalf("decode packet %d: %v", i, err)
			}
			out = append(out, frame[:n*Channels()]...)
			continue
		case useFEC && i+1 < len(packets) && !lost[i+1]:
			err = dec.DecodeFEC(packets[i+1], frame)
		default:
			err = dec.DecodePLC(frame)
		}
		if err != nil {
			t.Fatalf("recover packet %d: %v", i, err)
		}
		out = append(out, frame...)
	}
	return out
}
