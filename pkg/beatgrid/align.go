package beatgrid

import (
	"math"
	"sort"
)

// Fine alignment: the network works at 20 ms frames and learned the annotators' beat convention.
// DJs expect the grid line on the attack of the beat (the kick's transient). alignGrid measures,
// on a 1 ms onset envelope of the full-rate audio, where the transients sit relative to the fitted
// grid and moves the grid there when the evidence is clear. Only small corrections (<= alignMax)
// are made: tempo and bar phase always come from the fitter.

const (
	envRate  = 1000.0 // onset envelope rate (Hz)
	alignMax = 0.045  // largest correction (s); below a 1/16 note at 174 BPM (86 ms)
)

// onsetEnvelope returns a 1 kHz onset-strength function of mono audio: the half-wave rectified
// derivative of log energy in a low band (kick, < 150 Hz) plus a broadband high-passed band (> 2 kHz).
// The envelope peaks a few ms after a transient starts (filter group delay, 1 ms frames); Refine
// subtracts the calibrated onsetLag.
func onsetEnvelope(x []float32, sr int) []float64 {
	low, high := bandEnvelopes(x, sr)
	env := make([]float64, len(low))
	for i := range env {
		env[i] = 2*low[i] + high[i]
	}
	return env
}

// bandEnvelopes returns the normalised 1 kHz onset functions of the kick band (< 150 Hz) and the
// high band (> 2 kHz).
func bandEnvelopes(x []float32, sr int) (low, high []float64) {
	if sr <= 0 || len(x) == 0 {
		return nil, nil
	}
	lp := newBiquadLP(float64(sr), 150, 0.707)
	lp2 := newBiquadLP(float64(sr), 150, 0.707)
	hp := newBiquadHP(float64(sr), 2000, 0.707)
	step := float64(sr) / envRate
	n := int(float64(len(x)) / step)
	lowE := make([]float64, n)
	highE := make([]float64, n)
	var accL, accH float64
	cnt := 0
	j := 0
	next := step
	for i, v := range x {
		l := lp2.process(lp.process(float64(v)))
		h := hp.process(float64(v))
		accL += l * l
		accH += h * h
		cnt++
		if float64(i+1) >= next && j < n {
			lowE[j] = accL / float64(cnt)
			highE[j] = accH / float64(cnt)
			accL, accH, cnt = 0, 0, 0
			j++
			next += step
		}
	}
	// log-energy derivative over 2 ms, rectified; normalise each band by its 99th percentile
	der := func(e []float64) []float64 {
		d := make([]float64, len(e))
		for i := 2; i < len(e); i++ {
			if dv := math.Log(1e-10+e[i]) - math.Log(1e-10+e[i-2]); dv > 0 {
				d[i] = dv
			}
		}
		return d
	}
	dl, dh := der(lowE), der(highE)
	scale := func(d []float64) {
		c := append([]float64(nil), d...)
		sort.Float64s(c)
		p := c[int(0.99*float64(len(c)-1))]
		if p <= 0 {
			return
		}
		for i := range d {
			d[i] = math.Min(d[i]/p, 3)
		}
	}
	scale(dl)
	scale(dh)
	return dl, dh
}

type biquad struct{ b0, b1, b2, a1, a2, z1, z2 float64 }

func newBiquadLP(sr, fc, q float64) *biquad {
	w := 2 * math.Pi * fc / sr
	al := math.Sin(w) / (2 * q)
	c := math.Cos(w)
	a0 := 1 + al
	return &biquad{b0: (1 - c) / 2 / a0, b1: (1 - c) / a0, b2: (1 - c) / 2 / a0, a1: -2 * c / a0, a2: (1 - al) / a0}
}

func newBiquadHP(sr, fc, q float64) *biquad {
	w := 2 * math.Pi * fc / sr
	al := math.Sin(w) / (2 * q)
	c := math.Cos(w)
	a0 := 1 + al
	return &biquad{b0: (1 + c) / 2 / a0, b1: -(1 + c) / a0, b2: (1 + c) / 2 / a0, a1: -2 * c / a0, a2: (1 - al) / a0}
}

func (f *biquad) process(x float64) float64 {
	y := f.b0*x + f.z1
	f.z1 = f.b1*x - f.a1*y + f.z2
	f.z2 = f.b2*x - f.a2*y
	return y
}

// AlignResult reports what fine alignment did.
type AlignResult struct {
	Shift     float64 // applied shift (s), 0 when not applied
	Measured  float64 // measured transient offset before bias (s)
	Sharpness float64 // peak / mean of the folded profile
	Applied   bool
}

// alignOffset folds the onset envelope around the given beat times and returns the offset (s) in
// [-alignMax, alignMax] where transients are densest, and the peak sharpness.
func alignOffset(env []float64, beats []float64) (float64, float64) {
	w := int(alignMax * envRate)
	prof := make([]float64, 2*w+1)
	used := 0
	for _, b := range beats {
		c := int(math.Round(b * envRate))
		if c-w < 0 || c+w >= len(env) {
			continue
		}
		for o := -w; o <= w; o++ {
			prof[o+w] += env[c+o]
		}
		used++
	}
	if used < 8 {
		return 0, 0
	}
	// smooth over 3 ms
	sm := make([]float64, len(prof))
	for i := range prof {
		s, k := 0.0, 0
		for j := max(0, i-1); j <= min(len(prof)-1, i+1); j++ {
			s += prof[j]
			k++
		}
		sm[i] = s / float64(k)
	}
	bi := 0
	mean := 0.0
	for i, v := range sm {
		mean += v
		if v > sm[bi] {
			bi = i
		}
	}
	mean /= float64(len(sm))
	if mean <= 0 {
		return 0, 0
	}
	pos := float64(bi - w)
	if bi > 0 && bi < len(sm)-1 { // parabolic sub-millisecond refinement
		l, c, r := sm[bi-1], sm[bi], sm[bi+1]
		if den := l - 2*c + r; den < 0 {
			pos += math.Max(-0.5, math.Min(0.5, 0.5*(l-r)/den))
		}
	}
	return pos / envRate, sm[bi] / mean
}
