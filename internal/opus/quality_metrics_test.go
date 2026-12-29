package opus

import (
	"math"
)

// maxAlignLag bounds the delay alignLag searches, in samples per channel: the
// Opus encoder delays its output by its lookahead (6.5 ms, 312 samples), and
// 20 ms leaves room for any setting.
const maxAlignLag = mixerFrameSize

// qualityScore compares one decoded output with the ideal it should match.
type qualityScore struct {
	Lag     int     `json:"lag"`      // output delay, samples per channel
	SISDR   float64 `json:"si_sdr"`   // scale-invariant signal-to-distortion ratio, dB
	LevelDB float64 `json:"level_db"` // output RMS against the ideal's, dB
	Clipped int     `json:"clipped"`  // output samples at the int16 limits
}

// scoreAgainst aligns out to ideal and scores it. The first and last frame of
// the overlap are left out: the decoder starts cold and the last frame may be
// cut by the shift.
func scoreAgainst(ideal, out []int16, ch int) qualityScore {
	lag := alignLag(ideal, out, ch)
	ref, deg := overlap(ideal, out, lag, ch)
	edge := mixerFrameSize * ch
	if len(ref) > 4*edge {
		ref, deg = ref[edge:len(ref)-edge], deg[edge:len(deg)-edge]
	}
	return qualityScore{
		Lag:     lag,
		SISDR:   siSDR(ref, deg),
		LevelDB: 20 * math.Log10(rmsInt16(deg)/rmsInt16(ref)),
		Clipped: clippedSamples(out),
	}
}

// overlap returns the parts of ref and deg that line up when deg runs lag
// samples per channel behind ref.
func overlap(ref, deg []int16, lag, ch int) ([]int16, []int16) {
	shift := lag * ch
	if shift >= 0 {
		deg = deg[min(shift, len(deg)):]
	} else {
		ref = ref[min(-shift, len(ref)):]
	}
	n := min(len(ref), len(deg))
	return ref[:n], deg[:n]
}

// alignLag finds the delay of deg against ref, in samples per channel, by
// cross-correlating their channel sums: first on every 4th sample over the
// whole range, then exactly around the best coarse lag.
func alignLag(ref, deg []int16, ch int) int {
	r, d := monoSum(ref, ch), monoSum(deg, ch)
	const step = 4
	best := 0
	bestCorr := math.Inf(-1)
	for lag := -maxAlignLag; lag <= maxAlignLag; lag += step {
		if c := correlate(r, d, lag, step); c > bestCorr {
			best, bestCorr = lag, c
		}
	}
	coarse := best
	for lag := coarse - step; lag <= coarse+step; lag++ {
		if c := correlate(r, d, lag, 1); c > bestCorr {
			best, bestCorr = lag, c
		}
	}
	return best
}

func monoSum(pcm []int16, ch int) []float64 {
	out := make([]float64, len(pcm)/ch)
	for i := range out {
		for c := range ch {
			out[i] += float64(pcm[i*ch+c])
		}
	}
	return out
}

// correlate is the dot product of ref[i] and deg[i+lag], over every stride-th i.
func correlate(ref, deg []float64, lag, stride int) float64 {
	var sum float64
	for i := max(0, -lag); i < len(ref) && i+lag < len(deg); i += stride {
		sum += ref[i] * deg[i+lag]
	}
	return sum
}

// siSDR is the scale-invariant signal-to-distortion ratio of deg against ref
// in dB: deg is projected onto ref, and the projection's energy is compared
// with what is left over.
func siSDR(ref, deg []int16) float64 {
	var dot, refEnergy float64
	for i := range ref {
		dot += float64(ref[i]) * float64(deg[i])
		refEnergy += float64(ref[i]) * float64(ref[i])
	}
	if refEnergy == 0 {
		return math.Inf(-1)
	}
	alpha := dot / refEnergy
	var target, noise float64
	for i := range ref {
		s := alpha * float64(ref[i])
		e := float64(deg[i]) - s
		target += s * s
		noise += e * e
	}
	if noise == 0 {
		return math.Inf(1)
	}
	return 10 * math.Log10(target/noise)
}

func clippedSamples(pcm []int16) int {
	n := 0
	for _, v := range pcm {
		if v == math.MaxInt16 || v == math.MinInt16 {
			n++
		}
	}
	return n
}

// channelRMS returns the RMS of channel c of interleaved pcm.
func channelRMS(pcm []int16, ch, c int) float64 {
	var sum float64
	n := 0
	for i := c; i < len(pcm); i += ch {
		sum += float64(pcm[i]) * float64(pcm[i])
		n++
	}
	if n == 0 {
		return 0
	}
	return math.Sqrt(sum / float64(n))
}
