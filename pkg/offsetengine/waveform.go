package offsetengine

import (
	"math"
	"sort"
)

// WaveformMatch is the result of aligning a stored detail waveform (rekordbox PWV3/PWV5/PWV7 heights) with a decode.
type WaveformMatch struct {
	Shift   float64 // samples: the waveform's timeline starts Shift samples after the decode's (source = decode delayed by Shift)
	Rho     float64 // Spearman correlation at the best shift
	Margin  float64 // best rho minus the best rho farther than one waveform entry away (ambiguity)
	Plateau float64 // width in samples of the shifts scoring within a small epsilon of the best (0: sharp)
	N       int     // entries compared
}

// Informative says whether a match can serve as evidence: a sharp, unambiguous peak.
func (m WaveformMatch) Informative() bool { return m.N >= 200 && m.Plateau <= 60 && m.Margin >= 0.05 }

// Sigma is the evidence's standard deviation in samples for the library solver.
func (m WaveformMatch) Sigma() float64 { return math.Max(4, m.Plateau/2) }

// MatchWaveform aligns heights (one value per entry, entryRate entries per second, any monotone level mapping) with
// the mono decode x at sampleRate, searching ±maxShiftMS. The score is rank correlation, so the unknown waveform
// algorithm (peak, RMS, log scaling, 5-bit quantisation) does not matter; the decode's RMS envelope is evaluated at
// fractional positions on a ~0.5 ms grid and the peak is refined parabolically.
func MatchWaveform(heights []float64, x []float64, sampleRate int, entryRate, maxShiftMS float64) (WaveformMatch, bool) {
	sr := float64(sampleRate)
	hop := sampleRate / 2000
	if hop < 1 {
		hop = 1
	}
	w := int(math.Round(sr / entryRate))
	if w < 2 || len(x) < 4*w {
		return WaveformMatch{}, false
	}
	// RMS envelope on starts 0, hop, 2hop, ...
	c2 := make([]float64, len(x)+1)
	for i, v := range x {
		c2[i+1] = c2[i] + v*v
	}
	ne := (len(x) - w) / hop
	env := make([]float64, ne)
	for i := range env {
		s := i * hop
		env[i] = math.Sqrt(math.Max((c2[s+w]-c2[s])/float64(w), 0))
	}
	S := int(maxShiftMS * sr / 1000 / float64(hop))
	var hk, base []float64
	for k, h := range heights {
		b := float64(k) * sr / entryRate / float64(hop)
		if b-float64(S) >= 0 && b+float64(S) < float64(ne-1) {
			hk = append(hk, h)
			base = append(base, b)
		}
	}
	if len(hk) < 50 {
		return WaveformMatch{}, false
	}
	rh := ranks(hk)
	centre(rh)
	rhn := norm(rh)
	rho := make([]float64, 2*S+1)
	p := make([]float64, len(hk))
	for si := -S; si <= S; si++ {
		for k, b := range base {
			idx := b - float64(si)
			i0 := int(math.Floor(idx))
			f := idx - float64(i0)
			p[k] = env[i0]*(1-f) + env[i0+1]*f
		}
		rp := ranks(p)
		centre(rp)
		d := 0.0
		for k := range rp {
			d += rp[k] * rh[k]
		}
		rho[si+S] = d / (norm(rp)*rhn + 1e-12)
	}
	j := 0
	for i := range rho {
		if rho[i] > rho[j] {
			j = i
		}
	}
	d := 0.0
	if j > 0 && j < len(rho)-1 {
		y0, y1, y2 := rho[j-1], rho[j], rho[j+1]
		if den := y0 - 2*y1 + y2; den < 0 {
			d = 0.5 * (y0 - y2) / den
		}
	}
	m := WaveformMatch{Shift: (float64(j-S) + d) * float64(hop), Rho: rho[j], N: len(hk), Margin: math.NaN()}
	farBest := math.Inf(-1)
	eps := math.Max(1e-3, 0.002*(1-rho[j])+1e-3)
	lo, hi := j, j
	for i := range rho {
		if math.Abs(float64(i-j))*float64(hop) > sr/entryRate && rho[i] > farBest {
			farBest = rho[i]
		}
		if rho[i] >= rho[j]-eps {
			lo, hi = min(lo, i), max(hi, i)
		}
	}
	if !math.IsInf(farBest, -1) {
		m.Margin = rho[j] - farBest
	}
	m.Plateau = float64(hi-lo) * float64(hop)
	return m, true
}

func ranks(v []float64) []float64 {
	idx := make([]int, len(v))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return v[idx[a]] < v[idx[b]] })
	r := make([]float64, len(v))
	for i := 0; i < len(idx); {
		j := i
		for j+1 < len(idx) && v[idx[j+1]] == v[idx[i]] {
			j++
		}
		for k := i; k <= j; k++ {
			r[idx[k]] = float64(i+j) / 2
		}
		i = j + 1
	}
	return r
}

func centre(v []float64) {
	s := 0.0
	for _, x := range v {
		s += x
	}
	s /= float64(len(v))
	for i := range v {
		v[i] -= s
	}
}

func norm(v []float64) float64 {
	s := 0.0
	for _, x := range v {
		s += x * x
	}
	return math.Sqrt(s)
}
