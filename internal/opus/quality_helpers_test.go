package opus

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// speechSamples are the integration harness's TTS clips, Opus-encoded the way
// a Discord client sends them, so decoding one gives what the mixer receives.
var speechSamples = []string{"alex", "samantha", "victoria", "karen", "daniel", "nico"}

// loadSpeech decodes integration/samples/<name>.dca at the current channel
// count. A .dca file here is a run of little-endian int16 lengths, each
// followed by one Opus packet.
func loadSpeech(t testing.TB, name string) []int16 {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "integration", "samples", name+".dca"))
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	var packets [][]byte
	for len(raw) >= 2 {
		n := int(int16(binary.LittleEndian.Uint16(raw)))
		raw = raw[2:]
		if n <= 0 || n > len(raw) {
			t.Fatalf("load %s: bad frame length %d", name, n)
		}
		packets = append(packets, raw[:n])
		raw = raw[n:]
	}
	return decodeOpusFrames(t, packets)
}

// loopSpeech returns frames 20 ms frames of pcm played on a loop, starting
// offset frames in, so several voices overlap instead of starting together.
func loopSpeech(pcm []int16, frames, offset int) []int16 {
	frameLen := PCMLen()
	clipFrames := len(pcm) / frameLen
	out := make([]int16, 0, frames*frameLen)
	for f := range frames {
		i := (f + offset) % clipFrames
		out = append(out, pcm[i*frameLen:(i+1)*frameLen]...)
	}
	return out
}

// speechSources loads n distinct voices, each frames long and staggered.
func speechSources(t testing.TB, n, frames int) [][]int16 {
	t.Helper()
	sources := make([][]int16, n)
	for i := range sources {
		sources[i] = loopSpeech(loadSpeech(t, speechSamples[i]), frames, i*17)
	}
	return sources
}

// mixSettings is what a quality case varies on the mixer. FEC is on in
// production, and with packet loss expected it moves libopus from CELT to
// hybrid mode, so cases compare it with FEC off. A nil complexity and a zero
// expectedLoss keep the mixer's own.
type mixSettings struct {
	bitrate      int
	noFEC        bool
	complexity   *int
	expectedLoss int
}

var productionMix = mixSettings{bitrate: DefaultBitrate}

// mixPCM runs a real Mixer over sources and returns its decoded output. Call
// it inside a synctest bubble.
func mixPCM(t *testing.T, sources [][]int16, s mixSettings) []int16 {
	t.Helper()
	return decodeOpusFrames(t, mixPackets(t, sources, s))
}

// mixPackets runs a real Mixer over sources, one 20 ms frame of each per tick
// so every tick mixes, and returns the packets it emits. Call it inside a
// synctest bubble.
func mixPackets(t *testing.T, sources [][]int16, s mixSettings) [][]byte {
	t.Helper()
	m, err := NewMixer(telemetry.OpusRecorder{}, WithBitrate(s.bitrate))
	if err != nil {
		t.Fatalf("NewMixer: %v", err)
	}
	if s.noFEC {
		if err := m.enc.SetInBandFEC(false); err != nil {
			t.Fatalf("disable FEC: %v", err)
		}
	}
	if s.complexity != nil {
		if err := m.enc.SetComplexity(*s.complexity); err != nil {
			t.Fatalf("set complexity %d: %v", *s.complexity, err)
		}
	}
	if s.expectedLoss != 0 {
		if err := m.enc.SetPacketLossPerc(s.expectedLoss); err != nil {
			t.Fatalf("set expected loss %d: %v", s.expectedLoss, err)
		}
	}
	col := &outputCollector{}
	m.SetSink(col.sink)
	runMixer(t, m)
	inputs := make([]*SourceBuffer, len(sources))
	for i := range inputs {
		inputs[i] = newSource()
		m.AddInput(newID(), inputs[i])
	}

	frameLen := PCMLen()
	frames := len(sources[0]) / frameLen
	time.Sleep(mixerFrameDur / 2)
	for f := range frames {
		for i, src := range sources {
			pcm := GetPCM()
			copy(pcm, src[f*frameLen:(f+1)*frameLen])
			inputs[i].Feed(Frame{PCM: pcm, CreatedAt: time.Now()})
		}
		runTicks(1)
	}
	packets := col.from(0)
	if len(packets) != frames {
		t.Fatalf("mixer emitted %d packets, want %d", len(packets), frames)
	}
	return packets
}

// idealMix is what the mixer is meant to produce before encoding: the sum of
// sources at the mixer's 1/sqrt(N) gain, clamped to int16. It mirrors the
// arithmetic on purpose, so a score against it measures only the re-encode.
func idealMix(sources [][]int16) []int16 {
	scale := int64(float64(1<<15) / math.Sqrt(float64(len(sources))))
	out := make([]int16, len(sources[0]))
	for i := range out {
		var sum int64
		for _, src := range sources {
			sum += int64(src[i])
		}
		out[i] = int16(max(math.MinInt16, min(math.MaxInt16, (sum*scale)>>15)))
	}
	return out
}

// relayChain is relayChainPackets with both mixers set alike and the guest's
// output decoded.
func relayChain(t *testing.T, hosts [][]int16, guest []int16, s mixSettings) (out, ideal []int16) {
	t.Helper()
	packets, ideal := relayChainPackets(t, hosts, guest, s, s)
	return decodeOpusFrames(t, packets), ideal
}

// relayChainPackets runs the host-to-guest relay: the host relay mixer mixes
// hosts (two or more, or it would forward the client's packets untouched)
// with hostMix, its output is decoded as the guest's relay bridge does and
// mixed again with the guest's own caller with guestMix. It returns the guest mixer's packets and their
// ideal, the unencoded two-stage mix. The host output is shifted back by the
// encoder's delay first, as the real chain's alignment does not matter to a
// listener but would to a waveform score.
func relayChainPackets(t *testing.T, hosts [][]int16, guest []int16, hostMix, guestMix mixSettings) (packets [][]byte, ideal []int16) {
	t.Helper()
	hostIdeal := idealMix(hosts)
	hostOut := mixPCM(t, hosts, hostMix)
	lag := alignLag(hostIdeal, hostOut, Channels())
	shifted := make([]int16, len(hostOut))
	copy(shifted, hostOut[max(0, lag)*Channels():])
	return mixPackets(t, [][]int16{shifted, guest}, guestMix), idealMix([][]int16{hostIdeal, guest})
}

// opusMode names the mode all packets were encoded in (RFC 6716 §3.1: TOC
// configs 0 to 11 are SILK, 12 to 15 hybrid, 16 to 31 CELT), or "mixed".
func opusMode(packets [][]byte) string {
	mode := ""
	for _, p := range packets {
		m := "celt"
		switch config := p[0] >> 3; {
		case config < 12:
			m = "silk"
		case config < 16:
			m = "hybrid"
		}
		if mode != "" && m != mode {
			return "mixed"
		}
		mode = m
	}
	return mode
}
