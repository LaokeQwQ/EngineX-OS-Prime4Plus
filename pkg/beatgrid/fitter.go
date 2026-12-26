package beatgrid

import (
	"math"
	"sort"
)

// Grid is a DJ beatgrid fitted to beat/downbeat activations.
type Grid struct {
	// Mode is "constant" (one tempo, two anchors like stock Engine) or "fluid" (one anchor per beat).
	Mode string
	BPM  float64
	// Beats are all beat times (s) inside the track; Downbeats the subset with BeatNumber % 4 == 0.
	Beats     []float64
	Downbeats []float64
	// Markers are the grid anchors: time (s) and Engine beat number (beat 0 = first downbeat in the track).
	Markers []Marker
	Conf    Confidence
}

// Marker is one grid anchor. Positions between anchors are linear in beat number (Engine semantics).
type Marker struct {
	Time float64
	Beat int64
}

// Confidence summarises how well the grid is supported by the activations.
type Confidence struct {
	ConstF   float64 // agreement between the network's peaks and the best constant grid (F, ±50 ms)
	Hold     float64 // fraction of peaks within ±35 ms of the constant grid
	Rec      float64
	Prec     float64
	BarPhase float64 // margin of the winning bar phase (mean downbeat activation)
}

// FitOptions tunes the fitter; zero values take the defaults.
type FitOptions struct {
	BPMLo, BPMHi float64 // tempo search range (default 55–215)
	PeakThr      float64 // activation peak threshold (default 0.5)
	ConstTol     float64 // largest 16-beat median residual (s) of on-beat peaks that still counts as constant (default 0.030)
	ConstFrac    float64 // fraction of 16-beat windows that must hold for a constant grid (default 0.9)
	ConstRec     float64 // fraction of the network's peaks the constant grid must explain (default 0.5)
	// HintBPM/HintPhase (s): a DSP tempo and beat phase (the current analyzer's) offered as one more
	// candidate; it wins only if its grid explains the network's peaks best.
	HintBPM, HintPhase float64
}

func (o *FitOptions) defaults() {
	if o.BPMLo <= 0 {
		o.BPMLo = 55
	}
	if o.BPMHi <= o.BPMLo {
		o.BPMHi = 215
	}
	if o.PeakThr <= 0 {
		o.PeakThr = 0.5
	}
	if o.ConstTol <= 0 {
		o.ConstTol = 0.030
	}
	if o.ConstFrac <= 0 {
		o.ConstFrac = 0.9
	}
	if o.ConstRec <= 0 {
		o.ConstRec = 0.5
	}
}

// localPeaks returns local maxima within ±radius frames above thr, refined by parabolic interpolation.
func localPeaks(a []float64, thr float64, radius int) (times, heights []float64) {
	n := len(a)
	if n < 3 {
		return nil, nil
	}
	last := -1 << 30
	for i := 0; i < n; i++ {
		v := a[i]
		if !(v > thr) {
			continue
		}
		isMax := true
		for j := max(0, i-radius); j <= min(n-1, i+radius); j++ {
			if a[j] > v {
				isMax = false
				break
			}
		}
		if !isMax || i-last <= radius {
			continue
		}
		last = i
		t := float64(i)
		if i > 0 && i < n-1 {
			l, c, r := a[i-1], a[i], a[i+1]
			if den := l - 2*c + r; den < 0 {
				t += math.Max(-0.5, math.Min(0.5, 0.5*(l-r)/den))
			}
		}
		times = append(times, t/FPS)
		heights = append(heights, v)
	}
	return times, heights
}

// foldProfile folds act at period (frames) into nbins phase bins (linear interpolation, mean).
func foldProfile(act []float64, period float64, nbins int, h, c []float64) {
	for i := range h {
		h[i], c[i] = 0, 0
	}
	invP := 1.0 / period
	fBins := float64(nbins)
	for i, v := range act {
		pos := float64(i) * invP
		ph := (pos - float64(int(pos))) * fBins
		i0 := int(ph)
		f := ph - float64(i0)
		if i0 >= nbins {
			i0 = 0
			f = 0
		}
		i1 := i0 + 1
		if i1 == nbins {
			i1 = 0
		}
		cf := 1 - f
		h[i0] += v * cf
		h[i1] += v * f
		c[i0] += cf
		c[i1] += f
	}
	for i := range h {
		h[i] /= math.Max(c[i], 1e-9)
	}
}

// tempoScores scores tempi by on-beat minus half-period offbeat activation of the folded profile.
func tempoScores(act []float64, lo, hi, step float64) (bpms, sc, ph []float64) {
	const nb = 48
	h, c, hs := make([]float64, nb), make([]float64, nb), make([]float64, nb)
	for b := lo; b <= hi+1e-9; b += step {
		p := 60 * FPS / b
		foldProfile(act, p, nb, h, c)
		for i := 0; i < nb; i++ {
			hs[i] = (h[(i+nb-1)%nb] + 2*h[i] + h[(i+1)%nb]) / 4
		}
		best, bj := math.Inf(-1), 0
		for i := 0; i < nb; i++ {
			if v := hs[i] - hs[(i+nb/2)%nb]; v > best {
				best, bj = v, i
			}
		}
		bpms = append(bpms, b)
		sc = append(sc, best)
		ph = append(ph, float64(bj)/nb*p)
	}
	return
}

// robustLine fits t = a + b·k with Huber weights (scale c seconds).
func robustLine(k, t, w []float64) (a, b float64) {
	const c = 0.02
	ww := append([]float64(nil), w...)
	for it := 0; it < 6; it++ {
		var W, km, tm float64
		for i := range k {
			W += ww[i]
			km += ww[i] * k[i]
			tm += ww[i] * t[i]
		}
		if W <= 0 || len(k) < 2 {
			break
		}
		km /= W
		tm /= W
		var vr, cv float64
		for i := range k {
			vr += ww[i] * (k[i] - km) * (k[i] - km)
			cv += ww[i] * (k[i] - km) * (t[i] - tm)
		}
		if vr <= 0 {
			break
		}
		b = cv / vr
		a = tm - b*km
		for i := range k {
			r := math.Abs(t[i] - (a + b*k[i]))
			if r <= c {
				ww[i] = w[i]
			} else {
				ww[i] = w[i] * c / math.Max(r, 1e-12)
			}
		}
	}
	return a, b
}

// barPhase returns which beat index (mod 4) carries the downbeats, its margin, and the scores.
func barPhase(beats []float64, down []float64) (int, float64) {
	n := len(down)
	var sc [4]float64
	var cnt [4]int
	for i, bt := range beats {
		fi := int(math.Round(bt * FPS))
		best := 0.0
		for o := -2; o <= 2; o++ {
			j := min(max(fi+o, 0), n-1)
			best = math.Max(best, down[j])
		}
		sc[i%4] += best
		cnt[i%4]++
	}
	for p := range sc {
		if cnt[p] > 0 {
			sc[p] /= float64(cnt[p])
		}
	}
	bp := 0
	for p := 1; p < 4; p++ {
		if sc[p] > sc[bp] {
			bp = p
		}
	}
	s := sc[:]
	cp := append([]float64(nil), s...)
	sort.Float64s(cp)
	return bp, cp[3] - cp[2]
}

// matchFrac is the fraction of a (sorted) with an element of b (sorted) within tol.
func matchFrac(a, b []float64, tol float64) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	hit := 0
	for _, x := range a {
		j := sort.SearchFloat64s(b, x)
		d := math.Inf(1)
		if j < len(b) {
			d = math.Abs(b[j] - x)
		}
		if j > 0 {
			d = math.Min(d, math.Abs(x-b[j-1]))
		}
		if d <= tol {
			hit++
		}
	}
	return float64(hit) / float64(len(a))
}

// combRefine searches (period, phase) around (P, phase) maximising the summed smoothed activation.
func combRefine(actS []float64, P, phase float64) (float64, float64) {
	const span, steps, nph = 0.015, 121, 40
	n := len(actS)
	if n < 2 || P <= 0 {
		return P, phase
	}
	lim := float64(n - 1)
	bestV, bestP, bestPh := -1.0, P, phase
	for si := 0; si < steps; si++ {
		Pc := P * (1 - span + 2*span*float64(si)/float64(steps-1))
		stepF := Pc * FPS
		invStepF := 1.0 / stepF
		kmax := int(float64(n)/stepF) + 1
		for pi := 0; pi < nph; pi++ {
			ph := phase + (-0.5+float64(pi)/nph)*Pc*0.5
			phF := ph * FPS
			kStart := -1
			if phF < stepF {
				ks := int(math.Ceil(-phF * invStepF))
				if ks > kStart {
					kStart = ks
				}
			}
			for kStart <= kmax && phF+float64(kStart)*stepF < 0 {
				kStart++
			}
			kEnd := int((lim - phF) * invStepF)
			if kEnd > kmax {
				kEnd = kmax
			}
			for kEnd >= kStart && phF+float64(kEnd)*stepF >= lim {
				kEnd--
			}
			v := 0.0
			for k := kStart; k <= kEnd; k++ {
				x := phF + float64(k)*stepF
				i := int(x)
				f := x - float64(i)
				a0 := actS[i]
				v += a0 + f*(actS[i+1]-a0)
			}
			if v > bestV {
				bestV, bestP, bestPh = v, Pc, ph
			}
		}
	}
	return bestP, bestPh
}

func median(x []float64) float64 {
	c := append([]float64(nil), x...)
	sort.Float64s(c)
	m := len(c)
	if m == 0 {
		return 0
	}
	if m%2 == 1 {
		return c[m/2]
	}
	return (c[m/2-1] + c[m/2]) / 2
}

func diffs(t []float64) []float64 {
	if len(t) < 2 {
		return nil
	}
	d := make([]float64, len(t)-1)
	for i := range d {
		d[i] = t[i+1] - t[i]
	}
	return d
}

// driftHold is the fraction of win-beat windows whose median residual of on-beat peaks (within a quarter
// beat of the constant grid) stays within tol. Off-beat peaks (hats, gallop bass) are ignored; a drifting
// tempo fails windows, a detector whose bias changes between sections does not.
func driftHold(pt []float64, phase, P float64, win int, tol float64) float64 {
	type kr struct{ k, r float64 }
	var on []kr
	for _, t := range pt {
		k := math.Round((t - phase) / P)
		r := t - (phase + k*P)
		if math.Abs(r) < P/4 {
			on = append(on, kr{k, r})
		}
	}
	if len(on) < 4 {
		return 0
	}
	sort.SliceStable(on, func(i, j int) bool { return on[i].k < on[j].k })
	r := make([]float64, len(on))
	for i := range on {
		r[i] = on[i].r
	}
	if len(r) < win {
		if math.Abs(median(r)) <= tol {
			return 1
		}
		return 0
	}
	ok := 0
	for i := range r {
		lo, hi := max(0, i-win/2), min(len(r), i+win/2)
		if math.Abs(median(r[lo:hi])) <= tol {
			ok++
		}
	}
	return float64(ok) / float64(len(r))
}

// cleanSequence makes fluid beats from peaks: drop the weaker of too-close pairs, fill gaps of ~n local IBIs.
func cleanSequence(pt, ph []float64) []float64 {
	t := append([]float64(nil), pt...)
	h := append([]float64(nil), ph...)
	for changed := true; changed && len(t) > 3; {
		changed = false
		ibi := diffs(t)
		med := median(ibi)
		for i := range ibi {
			if ibi[i] < 0.6*med {
				j := i
				if !(h[i] < h[i+1]) {
					j = i + 1
				}
				t = append(t[:j], t[j+1:]...)
				h = append(h[:j], h[j+1:]...)
				changed = true
				break
			}
		}
	}
	if len(t) < 3 {
		return t
	}
	out := []float64{t[0]}
	all := median(diffs(t))
	for i := 1; i < len(t); i++ {
		lo, hi := max(0, i-5), min(len(t)-1, i+4)
		loc := all
		if hi-lo >= 2 {
			loc = median(diffs(t[lo : hi+1]))
		}
		gap := t[i] - t[i-1]
		m := int(math.Round(gap / loc))
		if m >= 2 && math.Abs(gap/float64(m)-loc) < 0.2*loc {
			for q := 1; q < m; q++ {
				out = append(out, t[i-1]+float64(q)*gap/float64(m))
			}
		}
		out = append(out, t[i])
	}
	return out
}

// Fit fits a DJ grid to beat/downbeat activations (FPS frames/s) of a track lasting duration seconds.
func Fit(beatAct, downAct []float32, duration float64, opt FitOptions) Grid {
	opt.defaults()
	n := len(beatAct)
	b := make([]float64, n)
	d := make([]float64, len(downAct))
	for i, v := range beatAct {
		b[i] = float64(v)
	}
	for i, v := range downAct {
		d[i] = float64(v)
	}
	if duration <= 0 {
		duration = float64(n) / FPS
	}
	var g Grid
	g.Mode = "none"
	pt, ph := localPeaks(b, opt.PeakThr, 3)
	if len(pt) < 8 {
		pt, ph = localPeaks(b, 0.2, 3)
	}
	if len(pt) < 4 || len(d) == 0 {
		return g
	}
	kern := []float64{0.25, 0.5, 1.0, 0.5, 0.25}
	actS := make([]float64, n)
	for i := range actS {
		s := 0.0
		for k, w := range kern {
			if j := i + k - 2; j >= 0 && j < n {
				s += w * b[j]
			}
		}
		actS[i] = s / 2.5
	}
	bpms, sc, phs := tempoScores(b, opt.BPMLo, opt.BPMHi, 0.25)
	var cand []int
	for i := 1; i < len(sc)-1; i++ {
		if sc[i] >= sc[i-1] && sc[i] >= sc[i+1] {
			cand = append(cand, i)
		}
	}
	sort.SliceStable(cand, func(x, y int) bool { return sc[cand[x]] > sc[cand[y]] })
	if len(cand) > 5 {
		cand = cand[:5]
	}
	type pc struct{ P, ph float64 }
	var periods []pc
	for _, i := range cand {
		periods = append(periods, pc{60 / bpms[i], phs[i] / FPS})
	}
	if len(pt) > 4 {
		strongest := 0
		for i := range ph {
			if ph[i] > ph[strongest] {
				strongest = i
			}
		}
		periods = append(periods, pc{median(diffs(pt)), pt[strongest]})
	}
	if opt.HintBPM > 0 && !math.IsInf(opt.HintBPM, 0) {
		periods = append(periods, pc{60 / opt.HintBPM, opt.HintPhase})
	}
	a0, a1 := pt[0]-0.5, pt[len(pt)-1]+0.5
	bestF, P, phase, rec, prec := -1.0, 0.0, 0.0, 0.0, 0.0
	for _, c := range periods {
		Pr, phr := combRefine(actS, c.P, c.ph)
		var grid []float64
		for k := int(math.Floor((a0 - phr) / Pr)); k <= int(math.Ceil((a1-phr)/Pr)); k++ {
			if x := phr + float64(k)*Pr; x >= a0 && x <= a1 {
				grid = append(grid, x)
			}
		}
		r := matchFrac(pt, grid, 0.05)
		p := matchFrac(grid, pt, 0.05)
		f := 0.0
		if r+p > 0 {
			f = 2 * r * p / (r + p)
		}
		if f > bestF {
			bestF, P, phase, rec, prec = f, Pr, phr, r, p
		}
	}
	if P <= 0 {
		return g
	}
	var ks, ts, ws []float64
	for i, t := range pt {
		k := math.Round((t - phase) / P)
		if math.Abs(t-(phase+k*P)) < 0.06 {
			ks, ts, ws = append(ks, k), append(ts, t), append(ws, ph[i])
		}
	}
	if len(ks) >= 4 {
		phase, P = robustLine(ks, ts, ws)
	}
	hold := driftHold(pt, phase, P, 16, opt.ConstTol)
	g.Conf = Confidence{ConstF: bestF, Hold: hold, Rec: rec, Prec: prec}
	var kIdx []int64
	var bt []float64
	var knotK []int64
	var knotT []float64
	if hold >= opt.ConstFrac && rec >= opt.ConstRec {
		g.Mode = "constant"
		kmin := int64(math.Floor((0-phase)/P)) - 4
		kmax := int64(math.Ceil((duration-phase)/P)) + 1
		for k := kmin; k <= kmax; k++ {
			kIdx = append(kIdx, k)
			bt = append(bt, phase+float64(k)*P)
		}
		knotK = []int64{kmin, kmax}
		knotT = []float64{phase + float64(kmin)*P, phase + float64(kmax)*P}
	} else {
		g.Mode = "fluid"
		bt = cleanSequence(pt, ph)
		for i := range bt {
			kIdx = append(kIdx, int64(i))
		}
		knotK = append([]int64(nil), kIdx...)
		knotT = append([]float64(nil), bt...)
	}
	var kin []int64
	var tin []float64
	for i, t := range bt {
		if t >= 0 && t <= duration {
			kin, tin = append(kin, kIdx[i]), append(tin, t)
		}
	}
	if len(tin) < 2 {
		g.Mode = "none"
		return g
	}
	p4, conf := barPhase(tin, d)
	g.Conf.BarPhase = conf
	shift := kin[0] + int64(p4)
	if g.Mode == "constant" {
		g.BPM = 60 / P
	} else {
		g.BPM = 60 * float64(len(tin)-1) / (tin[len(tin)-1] - tin[0])
	}
	g.Beats = tin
	for i, k := range kin {
		if ((k-shift)%4+4)%4 == 0 {
			g.Downbeats = append(g.Downbeats, tin[i])
		}
	}
	for i, k := range knotK {
		g.Markers = append(g.Markers, Marker{Time: knotT[i], Beat: k - shift})
	}
	return g
}
