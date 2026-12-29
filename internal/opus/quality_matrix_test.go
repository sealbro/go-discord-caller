//go:build quality

package opus

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
)

// The quality matrix scores the mixer over every combination of channel
// count, bitrate, caller count and chain, writes the audio and a report, and
// fails when a case drops below the committed baseline. Run it with
// `make test-quality`. Environment:
//
//	QUALITY_OUT              output directory (default quality-out)
//	VISQOL                   path to a ViSQOL v3 binary; scores MOS when set
//	VISQOL_MODEL             its audio-mode model file, if not found by default
//	QUALITY_UPDATE_BASELINE  1 rewrites testdata/quality_baseline.json

const (
	qualityFrames     = 300 // 6 s of audio per case
	baselinePath      = "testdata/quality_baseline.json"
	sisdrTolerance    = 1.0 // dB
	mosTolerance      = 0.15
	defaultQualityOut = "quality-out"
)

var (
	qualityBitrates = []int{32000, 64000, 96000, 128000}
	qualityCallers  = []int{2, 3, 4}
	qualityChains   = []string{"mix", "relay"}
	qualityFEC      = []bool{true, false}
	mosPattern      = regexp.MustCompile(`MOS-LQO:\s+([0-9.]+)`)
)

type qualityCase struct {
	Name     string       `json:"name"`
	Channels int          `json:"channels"`
	Bitrate  int          `json:"bitrate"`
	Callers  int          `json:"callers"`
	Chain    string       `json:"chain"`
	FEC      bool         `json:"fec"`
	Score    qualityScore `json:"score"`
	MOS      *float64     `json:"mos,omitempty"`
}

func TestQualityMatrix(t *testing.T) {
	outDir := orDefault(os.Getenv("QUALITY_OUT"), defaultQualityOut)
	visqol := os.Getenv("VISQOL")
	var results []qualityCase

	for _, tc := range channelCases {
		t.Run(tc.name, func(t *testing.T) {
			useChannels(t, tc.channels)
			for _, chain := range qualityChains {
				for _, callers := range qualityCallers {
					for _, bitrate := range qualityBitrates {
						for _, fec := range qualityFEC {
							qc := qualityCase{
								Name:     fmt.Sprintf("%s-%s-%dcallers-%dk-%s", tc.name, chain, callers, bitrate/1000, fecName(fec)),
								Channels: tc.channels, Bitrate: bitrate, Callers: callers, Chain: chain, FEC: fec,
							}
							ideal, out := runQualityCase(t, qc)
							qc.Score = scoreAgainst(ideal, out, tc.channels)
							dir := filepath.Join(outDir, qc.Name)
							writeCaseAudio(t, dir, ideal, out, qc.Score.Lag, tc.channels)
							if visqol != "" {
								mos, err := runVisqol(visqol, dir)
								if err != nil {
									t.Errorf("%s: visqol: %v", qc.Name, err)
								} else {
									qc.MOS = &mos
								}
							}
							results = append(results, qc)
						}
					}
				}
			}
		})
	}

	writeReport(t, outDir, results)
	if os.Getenv("QUALITY_UPDATE_BASELINE") == "1" {
		if err := os.MkdirAll(filepath.Dir(baselinePath), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		writeJSON(t, baselinePath, results)
		t.Logf("baseline rewritten: %s", baselinePath)
		return
	}
	compareBaseline(t, results)
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func fecName(on bool) string {
	if on {
		return "fec"
	}
	return "nofec"
}

// runQualityCase returns the ideal and the decoded output of one case. The
// relay chain mixes the callers at the host and one more voice at the guest.
func runQualityCase(t *testing.T, qc qualityCase) (ideal, out []int16) {
	t.Helper()
	sources := speechSources(t, qc.Callers+1, qualityFrames)
	s := mixSettings{bitrate: qc.Bitrate, noFEC: !qc.FEC}
	synctest.Test(t, func(t *testing.T) {
		if qc.Chain == "relay" {
			out, ideal = relayChain(t, sources[:qc.Callers], sources[qc.Callers], s)
			return
		}
		hosts := sources[:qc.Callers]
		ideal, out = idealMix(hosts), mixPCM(t, hosts, s)
	})
	return ideal, out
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

func runVisqol(bin, dir string) (float64, error) {
	args := []string{
		"--reference_file", filepath.Join(dir, "ideal.wav"),
		"--degraded_file", filepath.Join(dir, "out.wav"),
	}
	if model := os.Getenv("VISQOL_MODEL"); model != "" {
		args = append(args, "--similarity_to_quality_model", model)
	}
	out, err := exec.Command(bin, args...).CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	m := mosPattern.FindSubmatch(out)
	if m == nil {
		return 0, fmt.Errorf("no MOS-LQO in output: %s", strings.TrimSpace(string(out)))
	}
	return strconv.ParseFloat(string(m[1]), 64)
}

func writeReport(t *testing.T, outDir string, results []qualityCase) {
	t.Helper()
	if err := os.MkdirAll(outDir, 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}
	writeJSON(t, filepath.Join(outDir, "report.json"), results)

	var b strings.Builder
	b.WriteString("| case | SI-SDR dB | level dB | clipped | MOS |\n|---|---:|---:|---:|---:|\n")
	for _, r := range results {
		mos := "-"
		if r.MOS != nil {
			mos = fmt.Sprintf("%.2f", *r.MOS)
		}
		fmt.Fprintf(&b, "| %s | %.1f | %+.2f | %d | %s |\n", r.Name, r.Score.SISDR, r.Score.LevelDB, r.Score.Clipped, mos)
	}
	path := filepath.Join(outDir, "report.md")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	t.Logf("report: %s\n%s", path, b.String())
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
		if r.MOS != nil && b.MOS != nil && *r.MOS < *b.MOS-mosTolerance {
			t.Errorf("%s: MOS %.2f, baseline %.2f", r.Name, *r.MOS, *b.MOS)
		}
	}
}
