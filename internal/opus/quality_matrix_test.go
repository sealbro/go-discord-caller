//go:build quality

package opus

import (
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// The quality matrix scores the mixer over every combination of channel
// count, bitrate, caller count and chain, then sweeps packet loss and encoder
// complexity at the production bitrate. It writes the audio and a report, and fails when a case
// drops below the committed baseline. Run it with
// `make test-quality`. Environment:
//
//	QUALITY_OUT              output directory (default quality-out)
//	VISQOL                   path to a ViSQOL v3 binary (C++ visqol or visqol-jax);
//	                         adds MOS-LQO in audio and speech mode when set
//	QUALITY_UPDATE_BASELINE  1 rewrites testdata/quality_baseline.json

const (
	qualityFrames     = 300 // 6 s of audio per case
	lossFrames        = 750 // 15 s, so the drawn loss lands near its rate
	baselinePath      = "testdata/quality_baseline.json"
	sisdrTolerance    = 1.0 // dB
	mosTolerance      = 0.15
	defaultQualityOut = "quality-out"
)

var (
	qualityBitrates = []int{32000, 64000, 96000, 128000}
	qualityCallers  = []int{2, 3, 4}
	// mix: a listener hears one mixer's packets, a channel mixer's or a host
	// relay mixer's that a guest passes through unchanged (listener and guest
	// star modes). relay: the guest decodes the host's packets and mixes them
	// again with its own callers. ingress, run only under loss: the loss is
	// on each caller's way to the bot instead, filled by the receiver.
	qualityChains = []string{"mix", "relay"}
	qualityFEC    = []bool{true, false}
	qualityLosses = []packetLoss{
		{name: "loss2", rate: 0.02, burst: 1},
		{name: "loss5", rate: 0.05, burst: 1},
		{name: "loss10", rate: 0.10, burst: 1},
		{name: "burst5", rate: 0.05, burst: 3},
	}
	// Run beside production's mixerComplexity, clean and at 5 % loss, to show
	// what a cheaper encoder costs in quality. Below 7 libopus skips its
	// signal analysis and, at the mixer's 5 % expected loss, encodes CELT
	// only, so in-band FEC goes with it.
	qualityComplexities = []int{10, 7, 6, 5, 4, 2, 0}
	complexityLosses    = []packetLoss{noLoss, qualityLosses[1]}
	// hybridComplexities rerun with 6 % expected loss, enough to keep hybrid
	// mode and FEC below 7, so a complexity can be compared in both modes.
	// 8 is the control: the setting alone, in a mode it does not change.
	hybridComplexities = []int{8, 6, 5}
	hybridExpectedLoss = 6
)

type qualityCase struct {
	Name     string `json:"name"`
	Channels int    `json:"channels"`
	Bitrate  int    `json:"bitrate"`
	Callers  int    `json:"callers"`
	Chain    string `json:"chain"`
	FEC      bool   `json:"fec"` // on the mixer the listener hears
	// SplitFEC turns FEC off on the host relay mixer only, whose output
	// reaches the guest in-process and so is never lost.
	SplitFEC   bool `json:"split_fec,omitempty"`
	Complexity int  `json:"complexity"`
	// ExpectedLoss overrides the mixer's expected loss percentage when set.
	ExpectedLoss int `json:"expected_loss,omitempty"`
	// Mode is the Opus mode of the packets the listener decodes, from their
	// TOC byte.
	Mode string `json:"mode,omitempty"`
	// customComplexity marks a sweep case, whose Complexity may be 0.
	customComplexity bool
	Loss             string       `json:"loss,omitempty"`
	LostPct          float64      `json:"lost_pct,omitempty"` // share actually dropped
	Score            qualityScore `json:"score"`
	// MOS is ViSQOL's audio mode (fullband, saturates near 4.75); SpeechMOS
	// its speech mode (up to 8 kHz, with voice activity detection).
	MOS       *float64 `json:"mos,omitempty"`
	SpeechMOS *float64 `json:"speech_mos,omitempty"`
	// EncodeMicros is one mixer's encode time per 20 ms frame on this
	// machine, for comparing cases; it is not checked against the baseline.
	EncodeMicros float64 `json:"encode_us,omitempty"`
}

func TestQualityMatrix(t *testing.T) {
	outDir := orDefault(os.Getenv("QUALITY_OUT"), defaultQualityOut)
	visqol := os.Getenv("VISQOL")
	var results []qualityCase

	run := func(t *testing.T, qc qualityCase, l packetLoss) {
		if qc.Complexity == 0 && !qc.customComplexity {
			qc.Complexity = mixerComplexity
		}
		qc.Name = caseName(qc, l)
		ideal, out, lostPct, mode := runQualityCase(t, qc, l)
		qc.LostPct, qc.Mode = lostPct, mode
		qc.EncodeMicros = encodeMicros(t, ideal, qc)
		qc.Score = scoreAgainst(ideal, out, qc.Channels)
		writeCaseAudio(t, filepath.Join(outDir, qc.Name), ideal, out, qc.Score.Lag, qc.Channels)
		results = append(results, qc)
	}
	for _, tc := range channelCases {
		t.Run(tc.name, func(t *testing.T) {
			useChannels(t, tc.channels)
			for _, chain := range qualityChains {
				for _, base := range fecVariants(tc.channels, chain) {
					for _, callers := range qualityCallers {
						for _, bitrate := range qualityBitrates {
							qc := base
							qc.Callers, qc.Bitrate = callers, bitrate
							run(t, qc, noLoss)
						}
					}
					for _, l := range qualityLosses {
						qc := base
						qc.Callers, qc.Bitrate, qc.Loss = 2, DefaultBitrate, l.name
						run(t, qc, l)
					}
				}
			}
			for _, l := range qualityLosses {
				run(t, qualityCase{Channels: tc.channels, Chain: "ingress", FEC: true, Callers: 2, Bitrate: DefaultBitrate, Loss: l.name}, l)
			}
			for _, chain := range qualityChains {
				for _, l := range complexityLosses {
					for _, c := range qualityComplexities {
						run(t, qualityCase{Channels: tc.channels, Chain: chain, FEC: true, Callers: 2, Bitrate: DefaultBitrate,
							Complexity: c, customComplexity: true, Loss: l.name}, l)
					}
					for _, c := range hybridComplexities {
						run(t, qualityCase{Channels: tc.channels, Chain: chain, FEC: true, Callers: 2, Bitrate: DefaultBitrate,
							Complexity: c, customComplexity: true, ExpectedLoss: hybridExpectedLoss, Loss: l.name}, l)
					}
				}
			}
		})
	}

	if visqol != "" {
		scoreWithVisqol(t, visqol, outDir, results)
	}
	writeReport(t, outDir, results)
	if os.Getenv("QUALITY_UPDATE_BASELINE") == "1" {
		if err := os.MkdirAll(filepath.Dir(baselinePath), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		writeJSON(t, baselinePath, withoutTimings(results))
		t.Logf("baseline rewritten: %s", baselinePath)
		return
	}
	compareBaseline(t, results)
}

// withoutTimings drops the encode times, which depend on the machine.
func withoutTimings(results []qualityCase) []qualityCase {
	out := append([]qualityCase(nil), results...)
	for i := range out {
		out[i].EncodeMicros = 0
	}
	return out
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// fecVariants are the FEC settings a chain is run with: on and off, and for
// the relay chain also split.
func fecVariants(channels int, chain string) []qualityCase {
	var out []qualityCase
	for _, fec := range qualityFEC {
		out = append(out, qualityCase{Channels: channels, Chain: chain, FEC: fec})
	}
	if chain == "relay" {
		out = append(out, qualityCase{Channels: channels, Chain: chain, FEC: true, SplitFEC: true})
	}
	return out
}

func caseName(qc qualityCase, l packetLoss) string {
	fec := fecName(qc.FEC)
	if qc.SplitFEC {
		fec = "splitfec"
	}
	name := fmt.Sprintf("%s-%s-%dcallers-%dk-%s", channelName(qc.Channels), qc.Chain, qc.Callers, qc.Bitrate/1000, fec)
	if qc.Complexity != mixerComplexity {
		name += fmt.Sprintf("-c%d", qc.Complexity)
	}
	if qc.ExpectedLoss != 0 {
		name += fmt.Sprintf("-el%d", qc.ExpectedLoss)
	}
	if l.rate > 0 {
		name += "-" + l.name
	}
	return name
}

func channelName(n int) string {
	if n == 1 {
		return "mono"
	}
	return "stereo"
}

func fecName(on bool) string {
	if on {
		return "fec"
	}
	return "nofec"
}

// runQualityCase returns the ideal and what a listener decodes in one case,
// and the share of packets lost. The relay chain mixes the callers at the
// host and one more voice at the guest.
func runQualityCase(t *testing.T, qc qualityCase, l packetLoss) (ideal, out []int16, lostPct float64, mode string) {
	t.Helper()
	frames := qualityFrames
	if l.rate > 0 {
		frames = lossFrames
	}
	sources := speechSources(t, qc.Callers+1, frames)
	if qc.Chain == "ingress" {
		ideal, out, lostPct = ingressCase(t, sources[:qc.Callers], l, qc.Bitrate)
		return ideal, out, lostPct, ""
	}
	s := mixSettings{bitrate: qc.Bitrate, noFEC: !qc.FEC, complexity: &qc.Complexity, expectedLoss: qc.ExpectedLoss}
	host := mixSettings{bitrate: qc.Bitrate, noFEC: !qc.FEC || qc.SplitFEC, complexity: &qc.Complexity, expectedLoss: qc.ExpectedLoss}
	var packets [][]byte
	synctest.Test(t, func(t *testing.T) {
		if qc.Chain == "relay" {
			packets, ideal = relayChainPackets(t, sources[:qc.Callers], sources[qc.Callers], host, s)
			return
		}
		hosts := sources[:qc.Callers]
		packets, ideal = mixPackets(t, hosts, s), idealMix(hosts)
	})
	lost := lostPackets(len(packets), l, 0)
	return ideal, decodeAsListener(t, packets, lost, true), lostShare(lost), opusMode(packets)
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

// ingressCase sends each caller's speech, encoded as a Discord client does,
// through a real receiver with its own loss pattern, mixes what reached the
// mixer inputs, and decodes the mix losslessly. The ideal mixes the callers'
// lossless decodes.
func ingressCase(t *testing.T, sources [][]int16, l packetLoss, bitrate int) (ideal, out []int16, lostPct float64) {
	t.Helper()
	clean := make([][]int16, len(sources))
	received := make([][]int16, len(sources))
	for i, src := range sources {
		packets := clientPackets(t, src)
		lost := lostPackets(len(packets), l, uint64(i))
		lostPct += lostShare(lost) / float64(len(sources))
		lostAt := map[int]bool{}
		for j, x := range lost {
			if x {
				lostAt[j] = true
			}
		}
		clean[i] = decodeOpusFrames(t, packets)
		got, _ := receiveWithLoss(t, packets, lostAt)
		received[i] = onTimeline(t, got, lost)
	}
	synctest.Test(t, func(t *testing.T) {
		out = mixPCM(t, received, mixSettings{bitrate: bitrate})
	})
	return idealMix(clean), out, lostPct
}

// onTimeline puts the frames that reached a mixer input back in their 20 ms
// slots, as the mixer's clock does: a run of lost frames the receiver did not
// fill is silence for its length, not a skip. A run is filled when it is
// short enough and packets arrived on both sides of it, the earlier one
// giving the receiver the stream position and the later one revealing it.
func onTimeline(t *testing.T, frames []int16, lost []bool) []int16 {
	t.Helper()
	frameLen := PCMLen()
	out := make([]int16, len(lost)*frameLen)
	next := 0
	for i := 0; i < len(lost); {
		run := 1
		if lost[i] {
			for i+run < len(lost) && lost[i+run] {
				run++
			}
			filled := i > 0 && i+run < len(lost) && run <= maxRecoveredFrames
			if !filled {
				i += run
				continue
			}
		}
		for range run {
			if (next+1)*frameLen > len(frames) {
				t.Fatalf("timeline: frames run out at slot %d", i)
			}
			copy(out[i*frameLen:], frames[next*frameLen:(next+1)*frameLen])
			next++
			i++
		}
	}
	if next*frameLen != len(frames) {
		t.Fatalf("timeline placed %d of %d frames", next, len(frames)/frameLen)
	}
	return out
}

// encodeMicros times a mixer's encoder, set up as in the case, over the
// case's ideal mix. It runs outside a synctest bubble, whose clock is fake.
func encodeMicros(t *testing.T, pcm []int16, qc qualityCase) float64 {
	t.Helper()
	const rounds = 3
	m, err := NewMixer(telemetry.OpusRecorder{}, WithBitrate(qc.Bitrate))
	if err != nil {
		t.Fatalf("NewMixer: %v", err)
	}
	if err := m.enc.SetInBandFEC(qc.FEC); err != nil {
		t.Fatalf("set FEC: %v", err)
	}
	if err := m.enc.SetComplexity(qc.Complexity); err != nil {
		t.Fatalf("set complexity: %v", err)
	}
	if qc.ExpectedLoss != 0 {
		if err := m.enc.SetPacketLossPerc(qc.ExpectedLoss); err != nil {
			t.Fatalf("set expected loss: %v", err)
		}
	}
	frameLen := PCMLen()
	frames := len(pcm) / frameLen
	buf := make([]byte, encodedFrameCap)
	start := time.Now()
	for range rounds {
		for f := range frames {
			if _, err := m.enc.Encode(pcm[f*frameLen:(f+1)*frameLen], buf); err != nil {
				t.Fatalf("encode: %v", err)
			}
		}
	}
	return float64(time.Since(start).Microseconds()) / float64(rounds*frames)
}

func lostShare(lost []bool) float64 {
	dropped := 0
	for _, x := range lost {
		if x {
			dropped++
		}
	}
	return 100 * float64(dropped) / float64(len(lost))
}

// writeCaseAudio writes ideal.wav and out.wav, with out shifted back by its
// delay so the two line up for a listener or an external scorer.
func writeCaseAudio(t *testing.T, dir string, ideal, out []int16, lag, ch int) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	ref, deg := overlap(ideal, out, lag, ch)
	writeWAV(t, filepath.Join(dir, "ideal.wav"), ref, ch)
	writeWAV(t, filepath.Join(dir, "out.wav"), deg, ch)
}

func writeWAV(t *testing.T, path string, pcm []int16, ch int) {
	t.Helper()
	const bits = 16
	dataLen := len(pcm) * 2
	buf := make([]byte, 0, 44+dataLen)
	le := binary.LittleEndian
	buf = append(buf, "RIFF"...)
	buf = le.AppendUint32(buf, uint32(36+dataLen))
	buf = append(buf, "WAVEfmt "...)
	buf = le.AppendUint32(buf, 16)
	buf = le.AppendUint16(buf, 1)
	buf = le.AppendUint16(buf, uint16(ch))
	buf = le.AppendUint32(buf, MixerSampleRate)
	buf = le.AppendUint32(buf, uint32(MixerSampleRate*ch*bits/8))
	buf = le.AppendUint16(buf, uint16(ch*bits/8))
	buf = le.AppendUint16(buf, bits)
	buf = append(buf, "data"...)
	buf = le.AppendUint32(buf, uint32(dataLen))
	for _, v := range pcm {
		buf = le.AppendUint16(buf, uint16(v))
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// scoreWithVisqol scores every case in one batch per mode, so ViSQOL loads
// its model once rather than once per case.
func scoreWithVisqol(t *testing.T, bin, outDir string, results []qualityCase) {
	t.Helper()
	abs, err := filepath.Abs(outDir)
	if err != nil {
		t.Fatalf("abs %s: %v", outDir, err)
	}
	pairs := [][]string{{"reference", "degraded"}}
	for _, r := range results {
		dir := filepath.Join(abs, r.Name)
		pairs = append(pairs, []string{filepath.Join(dir, "ideal.wav"), filepath.Join(dir, "out.wav")})
	}
	pairsPath := filepath.Join(abs, "visqol-pairs.csv")
	writeCSV(t, pairsPath, pairs)

	for _, mode := range []struct {
		name  string
		flags []string
		set   func(*qualityCase, float64)
	}{
		{"audio", nil, func(c *qualityCase, v float64) { c.MOS = &v }},
		{"speech", []string{"--use_speech_mode"}, func(c *qualityCase, v float64) { c.SpeechMOS = &v }},
	} {
		resultsPath := filepath.Join(abs, "visqol-"+mode.name+".csv")
		if err := os.Remove(resultsPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("remove %s: %v", resultsPath, err)
		}
		args := append([]string{"--batch_input_csv", pairsPath, "--results_csv", resultsPath}, mode.flags...)
		if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
			t.Fatalf("visqol %s mode: %v: %s", mode.name, err, strings.TrimSpace(string(out)))
		}
		mos := readVisqolResults(t, resultsPath)
		for i := range results {
			v, ok := mos[pairs[i+1][1]]
			if !ok {
				t.Fatalf("visqol %s mode: no score for %s", mode.name, results[i].Name)
			}
			mode.set(&results[i], v)
		}
	}
}

// readVisqolResults maps each degraded file to its MOS-LQO.
func readVisqolResults(t *testing.T, path string) map[string]float64 {
	t.Helper()
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil || len(rows) == 0 {
		t.Fatalf("read %s: %v", path, err)
	}
	col := map[string]int{}
	for i, name := range rows[0] {
		col[name] = i
	}
	deg, okDeg := col["degraded"]
	mosCol, okMOS := col["moslqo"]
	if !okDeg || !okMOS {
		t.Fatalf("%s: header %v has no degraded or moslqo column", path, rows[0])
	}
	out := make(map[string]float64, len(rows)-1)
	for _, row := range rows[1:] {
		v, err := strconv.ParseFloat(row[mosCol], 64)
		if err != nil {
			t.Fatalf("%s: moslqo %q: %v", path, row[mosCol], err)
		}
		out[row[deg]] = v
	}
	return out
}

func writeCSV(t *testing.T, path string, rows [][]string) {
	t.Helper()
	var b strings.Builder
	w := csv.NewWriter(&b)
	if err := w.WriteAll(rows); err != nil {
		t.Fatalf("csv %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func writeReport(t *testing.T, outDir string, results []qualityCase) {
	t.Helper()
	if err := os.MkdirAll(outDir, 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}
	writeJSON(t, filepath.Join(outDir, "report.json"), results)

	var b strings.Builder
	b.WriteString("| case | mode | lost % | SI-SDR dB | level dB | clipped | MOS audio | MOS speech | encode µs |\n|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, r := range results {
		fmt.Fprintf(&b, "| %s | %s | %.1f | %.1f | %+.2f | %d | %s | %s | %.0f |\n",
			r.Name, orDefault(r.Mode, "-"), r.LostPct, r.Score.SISDR, r.Score.LevelDB, r.Score.Clipped, formatMOS(r.MOS), formatMOS(r.SpeechMOS), r.EncodeMicros)
	}
	path := filepath.Join(outDir, "report.md")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	t.Logf("report: %s\n%s", path, b.String())
}

func formatMOS(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f", *v)
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// compareBaseline fails each case that scores worse than the baseline by more
// than the tolerance. MOS is compared only where both runs have one.
func compareBaseline(t *testing.T, results []qualityCase) {
	t.Helper()
	data, err := os.ReadFile(baselinePath)
	if errors.Is(err, fs.ErrNotExist) {
		t.Logf("no baseline at %s: run with QUALITY_UPDATE_BASELINE=1 to create one", baselinePath)
		return
	}
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	var baseline []qualityCase
	if err := json.Unmarshal(data, &baseline); err != nil {
		t.Fatalf("parse baseline: %v", err)
	}
	byName := make(map[string]qualityCase, len(baseline))
	for _, b := range baseline {
		byName[b.Name] = b
	}
	for _, r := range results {
		b, ok := byName[r.Name]
		if !ok {
			continue
		}
		if r.Score.SISDR < b.Score.SISDR-sisdrTolerance {
			t.Errorf("%s: SI-SDR %.1f dB, baseline %.1f dB", r.Name, r.Score.SISDR, b.Score.SISDR)
		}
		checkMOS(t, r.Name, "audio", r.MOS, b.MOS)
		checkMOS(t, r.Name, "speech", r.SpeechMOS, b.SpeechMOS)
	}
}

func checkMOS(t *testing.T, name, mode string, got, base *float64) {
	t.Helper()
	if got != nil && base != nil && *got < *base-mosTolerance {
		t.Errorf("%s: %s MOS %.2f, baseline %.2f", name, mode, *got, *base)
	}
}
