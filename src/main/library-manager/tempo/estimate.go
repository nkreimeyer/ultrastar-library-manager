// Package tempo estimates the tempo of a song (beats per minute of the music) from its
// audio.
//
// The #BPM tag of an UltraStar txt is no tempo: it sets how fine the beat grid of the
// chart is (one txt beat lasts 60000 / (4 · #BPM) ms), and charters choose a multiple of
// the real tempo that suits them (most often twice it, sometimes 1, 3 or 4 times, now and
// then an uneven factor). Nothing in the txt tells which factor was used, so the tempo
// has to come from the audio.
//
// The estimate follows the usual onset-autocorrelation method: the audio is decoded to
// mono at a low sample rate (Decode, ffmpeg), an onset-strength curve is built from the
// rise of the energy in log-spaced frequency bands (OnsetEnvelope), and the period that
// repeats most in that curve, counted with its multiples and weighted towards 120 BPM, is
// the tempo (Estimate); a slow result is doubled when the onsets are dense and the double
// fits about as well (fast songs with a strong backbeat). Snap then prefers #BPM / k (k = 1, 2, 3, 4, 6, 8) when that is
// within SnapTolerance of the estimate: the charter's value is more precise than the
// estimate. A song can be estimated at half or double its tempo, and a song whose tempo
// changes has no single right value.
//
// Everything except Decode and Measure is pure and tested without ffmpeg.
package tempo

import (
	"math"
)

const (
	// SampleRate is the rate the audio is decoded at (mono). Onsets need no high
	// frequencies, and a low rate keeps the decode and the analysis fast.
	SampleRate = 11025
	// frameSize is the FFT size (about 93 ms at SampleRate); hop is the step between
	// frames (about 11.6 ms, the time resolution of the onset curve).
	frameSize = 1024
	hop       = 128

	// MinBPM and MaxBPM are the tempos Estimate chooses from.
	MinBPM = 50.0
	MaxBPM = 220.0
	// preferredBPM is the centre of the tempo prior, priorOctaves its width (standard
	// deviation in octaves). Listeners tap most songs near 120 BPM; the prior decides
	// between a tempo and its half or double when both fit the onsets about equally.
	preferredBPM = 120.0
	priorOctaves = 0.9
	// harmonics is how many multiples of a beat period are summed: a real beat repeats
	// at every multiple of its period, which makes the estimate precise and keeps a
	// single strong period (a fill, a riff) from winning.
	harmonics = 4

	// A tempo T with 2T <= fastMaxBPM is doubled when 2T fits the onsets nearly as well
	// (score(2T) >= fastScoreRatio * score(T)) and the onsets are dense (at least
	// fastOnsetsPerSecond strong ones per second, onsetDensity): a fast rock or pop song
	// has a strong backbeat on every second beat, which makes its half tempo win under the
	// prior, while a ballad at the same T has few onsets. Measured against reference
	// tempos of 337 songs, this halves the octave errors.
	fastMaxBPM          = 185.0
	fastScoreRatio      = 0.8
	fastOnsetsPerSecond = 2.8
	// A tempo T with 1.5T <= fastMaxBPM is raised to 1.5T when 1.5T fits the onsets at
	// least tripletScoreRatio as well: the prior otherwise picks 2/3 of the tempo of fast
	// songs whose half beat is strong (about 1 song in 25, #BPM confirms the faster tempo);
	// for a song at T, score(1.5T) is far lower (about 0.1 of score(T)).
	tripletScoreRatio = 0.7

	// minSeconds is the shortest audio Estimate works with.
	minSeconds = 10.0
	// MinConfidence is the confidence below which Estimate reports no tempo: the onsets
	// do not repeat at any period (speech, a free-time ballad, silence).
	MinConfidence = 0.05

	// SnapTolerance is how close (relative) the estimate must be to #BPM / k for Snap to
	// take the charter's value.
	SnapTolerance = 0.03

	// bandLow and bandHigh bound the frequency bands of the onset curve; bands is their
	// number (log-spaced). compression is the gain before the log compression.
	bandLow     = 40.0
	bandHigh    = 5000.0
	bands       = 36
	compression = 100.0
	// meanWindow is the length (in seconds) of the moving average subtracted from the
	// onset curve, so that only rises above the local level count.
	meanWindow = 1.0
)

// FramesPerSecond is the rate of the onset curve.
const FramesPerSecond = float64(SampleRate) / hop

// snapDivisors are the factors k of #BPM / k that Snap tries.
var snapDivisors = []float64{1, 2, 3, 4, 6, 8}

// Result is a tempo estimate.
type Result struct {
	// BPM is the tempo in beats per minute; 0 = no clear beat (or too little audio).
	BPM float64 `json:"bpm"`
	// Confidence is the normalized autocorrelation of the onset curve at the beat period
	// (0 = no repetition, 1 = a perfect click track).
	Confidence float64 `json:"confidence"`
}

// Analyze estimates the tempo of mono samples at SampleRate.
func Analyze(samples []float32) Result {
	return Estimate(OnsetEnvelope(samples), FramesPerSecond)
}

// OnsetEnvelope returns the onset-strength curve of mono samples at SampleRate: per frame
// (hop samples apart) the sum over log-spaced frequency bands of the rise of the band's
// log-compressed magnitude since the previous frame, minus its moving average over
// meanWindow, never below 0. It is empty for audio shorter than one frame.
func OnsetEnvelope(samples []float32) []float64 {
	if len(samples) < frameSize {
		return nil
	}
	n := (len(samples)-frameSize)/hop + 1
	window := hann(frameSize)
	edges := bandEdges()
	re := make([]float64, frameSize)
	im := make([]float64, frameSize)
	prev := make([]float64, bands)
	cur := make([]float64, bands)
	flux := make([]float64, n)
	for f := range n {
		off := f * hop
		for i := range frameSize {
			re[i] = float64(samples[off+i]) * window[i]
			im[i] = 0
		}
		fft(re, im)
		for b := range bands {
			var sum float64
			for k := edges[b]; k < edges[b+1]; k++ {
				sum += math.Hypot(re[k], im[k])
			}
			cur[b] = math.Log1p(compression * sum / frameSize)
		}
		if f > 0 {
			var rise float64
			for b := range bands {
				if d := cur[b] - prev[b]; d > 0 {
					rise += d
				}
			}
			flux[f] = rise
		}
		prev, cur = cur, prev
	}
	return subtractLocalMean(flux, int(math.Round(meanWindow*FramesPerSecond)))
}

// bandEdges returns the FFT bin bounds of the bands: band b covers the bins
// [edges[b], edges[b+1]), at least one bin each.
func bandEdges() []int {
	binHz := float64(SampleRate) / frameSize
	edges := make([]int, bands+1)
	last := 0
	for b := range bands + 1 {
		hz := bandLow * math.Pow(bandHigh/bandLow, float64(b)/bands)
		k := int(math.Round(hz / binHz))
		if b > 0 && k <= last {
			k = last + 1
		}
		edges[b] = k
		last = k
	}
	return edges
}

// subtractLocalMean returns x minus its centred moving average over width values,
// clipped at 0.
func subtractLocalMean(x []float64, width int) []float64 {
	if width < 1 {
		width = 1
	}
	prefix := make([]float64, len(x)+1)
	for i, v := range x {
		prefix[i+1] = prefix[i] + v
	}
	out := make([]float64, len(x))
	half := width / 2
	for i := range x {
		lo, hi := max(0, i-half), min(len(x), i+half+1)
		if d := x[i] - (prefix[hi]-prefix[lo])/float64(hi-lo); d > 0 {
			out[i] = d
		}
	}
	return out
}

// Estimate returns the tempo of an onset curve with fps values per second: the tempo T
// in [MinBPM, MaxBPM] whose beat period and its first harmonics multiples carry the most
// autocorrelation, weighted with a log-normal prior around preferredBPM, doubled by the fast-song rule
// (fastMaxBPM). A curve shorter
// than minSeconds, without onsets or with a confidence below MinConfidence gives a zero
// Result (BPM 0) with the confidence that was found.
func Estimate(env []float64, fps float64) Result {
	if fps <= 0 || float64(len(env)) < minSeconds*fps {
		return Result{}
	}
	var mean float64
	for _, v := range env {
		mean += v
	}
	mean /= float64(len(env))
	x := make([]float64, len(env))
	for i, v := range env {
		x[i] = v - mean
	}
	maxLag := int(math.Ceil(harmonics*60*fps/MinBPM)) + 2
	if maxLag >= len(x) {
		maxLag = len(x) - 1
	}
	acf := autocorrelation(x, maxLag)
	if acf[0] <= 0 {
		return Result{} // a constant curve: no onsets
	}

	score := func(bpm float64) float64 {
		period := 60 * fps / bpm
		var s float64
		for k := 1; k <= harmonics; k++ {
			s += interpolate(acf, float64(k)*period)
		}
		return s / harmonics
	}
	weighted := func(bpm float64) float64 {
		o := math.Log2(bpm/preferredBPM) / priorOctaves
		return score(bpm) * math.Exp(-0.5*o*o)
	}

	// A grid of 0.1 BPM, then the parabola through the best point and its neighbours.
	const step = 0.1
	best, bestW := 0.0, math.Inf(-1)
	for bpm := MinBPM; bpm <= MaxBPM+1e-9; bpm += step {
		if w := weighted(bpm); w > bestW {
			best, bestW = bpm, w
		}
	}
	if bestW <= 0 {
		return Result{}
	}
	if best-step >= MinBPM && best+step <= MaxBPM {
		l, c, r := weighted(best-step), bestW, weighted(best+step)
		if d := l - 2*c + r; d < 0 {
			best += step * 0.5 * (l - r) / d
		}
	}
	if 2*best <= fastMaxBPM && score(2*best) >= fastScoreRatio*score(best) &&
		onsetDensity(env, fps) >= fastOnsetsPerSecond {
		best *= 2
	}
	if 1.5*best <= fastMaxBPM && score(1.5*best) >= tripletScoreRatio*score(best) {
		best *= 1.5
	}
	conf := score(best) / acf[0]
	if conf < MinConfidence {
		return Result{Confidence: conf}
	}
	return Result{BPM: best, Confidence: conf}
}

// onsetDensity returns the number of strong onsets per second of an onset curve with fps
// values per second: its local maxima above its mean plus one standard deviation.
func onsetDensity(env []float64, fps float64) float64 {
	if len(env) == 0 || fps <= 0 {
		return 0
	}
	var mean, sd float64
	for _, v := range env {
		mean += v
	}
	mean /= float64(len(env))
	for _, v := range env {
		sd += (v - mean) * (v - mean)
	}
	sd = math.Sqrt(sd / float64(len(env)))
	peaks := 0
	for i := 1; i+1 < len(env); i++ {
		if env[i] > mean+sd && env[i] >= env[i-1] && env[i] > env[i+1] {
			peaks++
		}
	}
	return float64(peaks) / (float64(len(env)) / fps)
}

// autocorrelation returns the unbiased autocorrelation of x for the lags 0..maxLag.
func autocorrelation(x []float64, maxLag int) []float64 {
	r := make([]float64, maxLag+1)
	for lag := 0; lag <= maxLag; lag++ {
		var s float64
		for i := 0; i+lag < len(x); i++ {
			s += x[i] * x[i+lag]
		}
		r[lag] = s / float64(len(x)-lag)
	}
	return r
}

// interpolate returns a at the fractional index pos (linear; 0 outside a).
func interpolate(a []float64, pos float64) float64 {
	i := int(pos)
	if i < 0 || i+1 >= len(a) {
		return 0
	}
	f := pos - float64(i)
	return a[i]*(1-f) + a[i+1]*f
}

// Snap returns chartBPM / k for the k of snapDivisors that comes closest to estimate, if
// it is within SnapTolerance of it, and true; otherwise estimate and false. The charter
// measured #BPM against the audio, so a fitting multiple of it is more precise than the
// estimate. A zero estimate or a chartBPM that is no positive number gives (estimate,
// false).
func Snap(estimate, chartBPM float64) (float64, bool) {
	if estimate <= 0 || !(chartBPM > 0) || math.IsInf(chartBPM, 0) {
		return estimate, false
	}
	best, bestDiff := 0.0, math.Inf(1)
	for _, k := range snapDivisors {
		c := chartBPM / k
		if d := math.Abs(c/estimate - 1); d < bestDiff {
			best, bestDiff = c, d
		}
	}
	if bestDiff <= SnapTolerance {
		return best, true
	}
	return estimate, false
}

// hann returns a Hann window of n values.
func hann(n int) []float64 {
	w := make([]float64, n)
	for i := range w {
		w[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
	}
	return w
}

// fft is an in-place radix-2 complex FFT; len(re) = len(im) must be a power of two.
func fft(re, im []float64) {
	n := len(re)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		ang := -2 * math.Pi / float64(size)
		wr, wi := math.Cos(ang), math.Sin(ang)
		for start := 0; start < n; start += size {
			cr, ci := 1.0, 0.0
			for k := range size / 2 {
				a, b := start+k, start+k+size/2
				tr := re[b]*cr - im[b]*ci
				ti := re[b]*ci + im[b]*cr
				re[b], im[b] = re[a]-tr, im[a]-ti
				re[a], im[a] = re[a]+tr, im[a]+ti
				cr, ci = cr*wr-ci*wi, cr*wi+ci*wr
			}
		}
	}
}
