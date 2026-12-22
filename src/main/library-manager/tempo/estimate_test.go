package tempo

import (
	"math"
	"testing"
)

// clicks returns sec seconds of mono samples at SampleRate with a 1 kHz click (20 ms,
// decaying) on every beat of bpm, and, if offbeats, a quieter 3 kHz click halfway between
// (eighth notes), over a little deterministic noise.
func clicks(bpm, sec float64, offbeats bool) []float32 {
	if offbeats {
		return subdivided(bpm, sec, 2, 0.4)
	}
	return subdivided(bpm, sec, 1, 0)
}

// subdivided is clicks with div - 1 evenly spaced 3 kHz clicks of the given gain between
// the beats (div 3: triplets).
func subdivided(bpm, sec float64, div int, gain float64) []float32 {
	n := int(sec * SampleRate)
	s := make([]float32, n)
	seed := uint32(1)
	for i := range s {
		seed = seed*1664525 + 1013904223
		s[i] = (float32(seed>>8)/float32(1<<24) - 0.5) * 0.02
	}
	click := func(at float64, hz, gain float64) {
		start := int(at * SampleRate)
		for i := 0; i < SampleRate/50 && start+i < n; i++ {
			t := float64(i) / SampleRate
			s[start+i] += float32(gain * math.Sin(2*math.Pi*hz*t) * math.Exp(-t*200))
		}
	}
	period := 60 / bpm
	for at := 0.0; at < sec; at += period {
		click(at, 1000, 0.8)
		for k := 1; k < div; k++ {
			click(at+period*float64(k)/float64(div), 3000, gain)
		}
	}
	return s
}

func near(got, want, rel float64) bool { return math.Abs(got/want-1) <= rel }

func TestAnalyzeClickTracks(t *testing.T) {
	for _, c := range []struct {
		bpm      float64
		offbeats bool
	}{
		{70, false}, {92, false}, {120, false}, {128, true}, {150.5, false}, {165, true}, {96, true},
	} {
		r := Analyze(clicks(c.bpm, 40, c.offbeats))
		if !near(r.BPM, c.bpm, 0.01) {
			t.Errorf("%g BPM (offbeats %v): got %.2f (confidence %.2f)", c.bpm, c.offbeats, r.BPM, r.Confidence)
		}
		if r.Confidence < 0.3 {
			t.Errorf("%g BPM: confidence %.2f, want a clear beat", c.bpm, r.Confidence)
		}
	}
}

// A tempo and its half fit a click track equally well, so the prior decides: above
// preferredBPM·√2 (about 170) the half wins. Real songs are estimated in the same octave
// as long as the onsets do not tell the two apart.
func TestAnalyzeOctaveByPrior(t *testing.T) {
	for _, c := range []struct {
		bpm, want float64
		offbeats  bool
	}{
		{160, 160, true},
		{176, 176, false},
		// The prior alone picks 88 for 176 with off-beats; the dense onsets double it.
		{176, 176, true},
		// 176 onsets a minute (2.93 per second) are dense enough, 168 (2.8) are not.
		{88, 176, true},
		{84, 84, true},
		// 192 is above fastMaxBPM, 186 too: the prior's half stays.
		{96, 96, true},
		{186, 93, false},
		{80, 80, false},
	} {
		if r := Analyze(clicks(c.bpm, 40, c.offbeats)); !near(r.BPM, c.want, 0.01) {
			t.Errorf("%g BPM (off-beats %v): got %.2f, want %g", c.bpm, c.offbeats, r.BPM, c.want)
		}
	}
}

// Strong triplets make 1.5 times the beat fit nearly as well as the beat (the prior
// otherwise picks 2/3 of a fast song's tempo); weak ones do not, and 1.5T above
// fastMaxBPM is never taken.
func TestAnalyzeTriplets(t *testing.T) {
	for _, c := range []struct {
		bpm, gain, want float64
	}{
		{115, 0.4, 172.5},
		{100, 0.4, 150},
		{100, 0.2, 100},
		{120, 0.4, 120},
		{125, 0.8, 125},
	} {
		if r := Analyze(subdivided(c.bpm, 40, 3, c.gain)); !near(r.BPM, c.want, 0.01) {
			t.Errorf("%g BPM, triplets at %g: got %.2f, want %g", c.bpm, c.gain, r.BPM, c.want)
		}
	}
}

func TestOnsetDensity(t *testing.T) {
	env := make([]float64, 1000) // 10 s at 100 per second
	for i := 5; i < len(env); i += 25 {
		env[i] = 1 // 4 per second
	}
	env[500] = 0.1 // above the mean, below mean + sd: not counted
	if got := onsetDensity(env, 100); got != 4 {
		t.Errorf("onsetDensity = %g, want 4", got)
	}
	env[6] = 1 // a plateau counts once
	if got := onsetDensity(env, 100); got != 4 {
		t.Errorf("plateau: onsetDensity = %g, want 4", got)
	}
	if got := onsetDensity(nil, 100); got != 0 {
		t.Errorf("empty: %g", got)
	}
	if got := onsetDensity(env, 0); got != 0 {
		t.Errorf("fps 0: %g", got)
	}
}

// Noise has no beat, and too little audio gives no estimate.
func TestAnalyzeNoBeat(t *testing.T) {
	noise := make([]float32, 40*SampleRate)
	seed := uint32(7)
	for i := range noise {
		seed = seed*1664525 + 1013904223
		noise[i] = float32(seed>>8)/float32(1<<24) - 0.5
	}
	if r := Analyze(noise); r.BPM != 0 || r.Confidence >= MinConfidence {
		t.Errorf("noise: %+v, want no tempo", r)
	}
	if r := Analyze(make([]float32, 40*SampleRate)); r != (Result{}) {
		t.Errorf("silence: %+v", r)
	}
	if r := Analyze(clicks(120, minSeconds-1, false)); r != (Result{}) {
		t.Errorf("%g s of clicks: %+v, want nothing", minSeconds-1, r)
	}
	if r := Analyze(clicks(120, minSeconds+1, false)); !near(r.BPM, 120, 0.01) {
		t.Errorf("%g s of clicks: %+v, want 120", minSeconds+1, r)
	}
	if r := Analyze(nil); r != (Result{}) {
		t.Errorf("no samples: %+v", r)
	}
}

func TestEstimateEdges(t *testing.T) {
	if r := Estimate(make([]float64, 2000), 0); r != (Result{}) {
		t.Errorf("fps 0: %+v", r)
	}
	if r := Estimate(make([]float64, 2000), 100); r != (Result{}) {
		t.Errorf("flat curve: %+v", r)
	}
	// An impulse every 50 frames at 100 frames/s is 120 BPM, however short the
	// autocorrelation window has to be cut.
	env := make([]float64, int(minSeconds*100)+1)
	for i := 0; i < len(env); i += 50 {
		env[i] = 1
	}
	if r := Estimate(env, 100); !near(r.BPM, 120, 0.005) {
		t.Errorf("impulses: %+v, want 120", r)
	}
}

func TestSnap(t *testing.T) {
	for _, c := range []struct {
		est, chart, want float64
		snapped          bool
	}{
		{134.2, 268.02, 134.01, true}, // ×2
		{96.1, 288.06, 96.02, true},   // ×3
		{87, 347.85, 86.9625, true},   // ×4
		{117.8, 353.37, 117.79, true}, // ×3 (closer than ×2 or ×4)
		{152, 360, 152, false},        // uneven: the estimate stays
		{120, 120 * 1.031, 120, false},
		{120, 120 * 1.029, 120 * 1.029, true},
		{61, 366, 61, true},  // ×6
		{50, 400, 50, true},  // ×8
		{0, 300, 0, false},   // no estimate
		{120, 0, 120, false}, // no #BPM
		{120, -240, 120, false},
		{120, math.NaN(), 120, false},
		{120, math.Inf(1), 120, false},
	} {
		got, ok := Snap(c.est, c.chart)
		if ok != c.snapped || math.Abs(got-c.want) > 1e-6 {
			t.Errorf("Snap(%g, %g) = %g, %v; want %g, %v", c.est, c.chart, got, ok, c.want, c.snapped)
		}
	}
}

func TestFFTMatchesDFT(t *testing.T) {
	const n = 64
	re, im := make([]float64, n), make([]float64, n)
	inRe, inIm := make([]float64, n), make([]float64, n)
	for i := range n {
		re[i], im[i] = math.Sin(float64(i)*0.7)+float64(i%5), math.Cos(float64(i)*0.3)
		inRe[i], inIm[i] = re[i], im[i]
	}
	fft(re, im)
	for k := range n {
		var wr, wi float64
		for j := range n {
			a := -2 * math.Pi * float64(j*k) / n
			wr += inRe[j]*math.Cos(a) - inIm[j]*math.Sin(a)
			wi += inRe[j]*math.Sin(a) + inIm[j]*math.Cos(a)
		}
		if math.Hypot(re[k]-wr, im[k]-wi) > 1e-9 {
			t.Fatalf("bin %d: (%g, %g), want (%g, %g)", k, re[k], im[k], wr, wi)
		}
	}
}

func TestBandEdges(t *testing.T) {
	e := bandEdges()
	if len(e) != bands+1 {
		t.Fatalf("%d edges", len(e))
	}
	for b := 1; b < len(e); b++ {
		if e[b] <= e[b-1] {
			t.Errorf("band %d is empty: %v", b-1, e)
		}
	}
	binHz := float64(SampleRate) / frameSize
	if lo, hi := float64(e[0])*binHz, float64(e[bands])*binHz; lo > bandLow+binHz || hi < bandHigh-binHz || e[bands] > frameSize/2 {
		t.Errorf("bands cover %.0f–%.0f Hz (bins %d–%d)", lo, hi, e[0], e[bands])
	}
}

func TestSubtractLocalMean(t *testing.T) {
	got := subtractLocalMean([]float64{1, 1, 4, 1, 1}, 3)
	want := []float64{0, 0, 2, 0, 0}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-9 {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if got := subtractLocalMean([]float64{3, 1}, 0); got[0] != 0 || got[1] != 0 { // width 1: each value is its own mean
		t.Errorf("width 0: %v", got)
	}
	if got := subtractLocalMean([]float64{3, 1}, 2); got[0] != 1 || got[1] != 0 { // half 1: (3+1)/2
		t.Errorf("width 2: %v", got)
	}
}

func TestInterpolate(t *testing.T) {
	a := []float64{0, 2, 4}
	for _, c := range []struct{ pos, want float64 }{{0, 0}, {0.5, 1}, {1.25, 2.5}, {2, 0}, {-1, 0}, {5, 0}} {
		if got := interpolate(a, c.pos); got != c.want {
			t.Errorf("interpolate(%g) = %g, want %g", c.pos, got, c.want)
		}
	}
}
