package bgxsolver

import (
	"math"
	"sort"
)

func assignSlidingWindows(peaks, heights []float64, phi, P, thr float64, half, step int, tol, delta float64) (nOut, pOut, hOut []float64, ok bool) {
	var p, h []float64
	for i, ht := range heights {
		if ht > thr {
			p = append(p, peaks[i])
			h = append(h, ht)
		}
	}
	if len(p) < 16 {
		return nil, nil, nil, false
	}

	var goodP []float64
	for _, pk := range p {
		n0 := math.RoundToEven((pk - phi) / P)
		if math.Abs(pk-(phi+n0*P)) < tol*P {
			goodP = append(goodP, pk)
		}
	}
	if len(goodP) < 8 {
		return nil, nil, nil, false
	}
	centre := median(goodP)
	idx := make([]float64, len(p))
	assigned := make([]bool, len(p))

	isSorted := sort.Float64sAreSorted(p)
	nP := len(p)
	var nAcc, pAcc, hAcc []float64

	for _, dir := range [2]int{1, -1} {
		a, b, c := phi, P, centre
		for (dir == 1 && c-float64(half)*b < p[nP-1]) || (dir == -1 && c+float64(half)*b > p[0]) {
			nAcc = nAcc[:0]
			pAcc = pAcc[:0]
			hAcc = hAcc[:0]
			win := float64(half) * b
			iStart, iEnd := 0, nP
			if isSorted {
				iStart = sort.SearchFloat64s(p, c-win)
				iEnd = sort.Search(nP, func(i int) bool { return p[i] > c+win })
			}
			for i := iStart; i < iEnd; i++ {
				pk := p[i]
				if math.Abs(pk-c) <= win {
					ni := math.RoundToEven((pk - a) / b)
					if math.Abs(pk-(a+ni*b)) < tol*b {
						nAcc = append(nAcc, ni)
						pAcc = append(pAcc, pk)
						hAcc = append(hAcc, h[i])
					}
				}
			}
			if len(nAcc) >= 6 {
				a, b, _, _ = huberLine(nAcc, pAcc, hAcc, delta, 20)
				win2 := float64(half) * b
				jStart, jEnd := 0, nP
				if isSorted {
					jStart = sort.SearchFloat64s(p, c-win2)
					jEnd = sort.Search(nP, func(i int) bool { return p[i] > c+win2 })
				}
				for i := jStart; i < jEnd; i++ {
					if assigned[i] {
						continue
					}
					pk := p[i]
					if math.Abs(pk-c) <= win2 {
						ni := math.RoundToEven((pk - a) / b)
						if math.Abs(pk-(a+ni*b)) < tol*b {
							idx[i] = ni
							assigned[i] = true
						}
					}
				}
			}
			c += float64(dir*step) * b
		}
	}

	for i := range p {
		if assigned[i] {
			nOut = append(nOut, idx[i])
			pOut = append(pOut, p[i])
			hOut = append(hOut, h[i])
		}
	}
	return nOut, pOut, hOut, true
}

func splineBasis(n, knots []float64) []float64 {
	N := len(n)
	m := 2 + len(knots)
	X := make([]float64, N*m)
	for i, ni := range n {
		row := X[i*m : (i+1)*m]
		row[0] = 1.0
		row[1] = ni
		for k, kn := range knots {
			d := ni - kn
			if d > 0.0 {
				row[2+k] = d
			}
		}
	}
	return X
}

func tvHuberFit(n, y, w, knots []float64, lamTV, delta float64, iters int) []float64 {
	N := len(n)
	m := 2 + len(knots)
	X := splineBasis(n, knots)

	// Initial beta = lstsq(X * w[:, None], y * w)
	Xw := make([]float64, N*m)
	yw := make([]float64, N)
	for i := 0; i < N; i++ {
		wi := w[i]
		yw[i] = y[i] * wi
		for j := 0; j < m; j++ {
			Xw[i*m+j] = X[i*m+j] * wi
		}
	}
	beta := solveLstsqQR(Xw, yw, N, m)

	A := make([]float64, m*m)
	rhs := make([]float64, m)
	for it := 0; it < iters; it++ {
		for k := range A {
			A[k] = 0
		}
		for k := range rhs {
			rhs[k] = 0
		}
		for i := 0; i < N; i++ {
			row := X[i*m : (i+1)*m]
			var pred float64
			for j := 0; j < m; j++ {
				pred += row[j] * beta[j]
			}
			r := y[i] - pred
			ar := math.Abs(r)
			hw := 1.0
			if ar > delta {
				if ar < 1e-12 {
					ar = 1e-12
				}
				hw = delta / ar
			}
			W := w[i] * hw
			yi := y[i]
			for j := 0; j < m; j++ {
				wrj := W * row[j]
				rhs[j] += wrj * yi
				for k := j; k < m; k++ {
					A[j*m+k] += wrj * row[k]
				}
			}
		}
		for j := 0; j < m; j++ {
			for k := 0; k < j; k++ {
				A[j*m+k] = A[k*m+j]
			}
			// MM majorizer of lam*|b|: lam / (2 * max(|beta|, 1e-6)) for hinge coeffs j >= 2
			if j >= 2 {
				ab := math.Abs(beta[j])
				if ab < 1e-6 {
					ab = 1e-6
				}
				A[j*m+j] += lamTV / (2.0 * ab)
			}
			A[j*m+j] += 1e-12
		}
		beta = solveSPD(A, rhs, m)
	}
	return beta
}

// SolveV11 implements BeatGridX grid solver v1.1 (continuous TV-Huber spline + monotonicity guard + onset weighting).
func SolveV11(beat, down []float64, cfg Config, onsetEnv []float64, onsetFPS float64) Result {
	dur := float64(len(beat)) / cfg.FPS
	base := SolveV0(beat, down, cfg.FPS, cfg.Meter)
	if base.Error != nil || base.Solver.PeriodS == 0 {
		return base
	}

	phi := base.Solver.PhaseS
	P := base.Solver.PeriodS
	peaks, heights := subFramePeaks(beat, cfg.FPS, 0.1)
	if cfg.PeakMode == "frame" {
		for i, pk := range peaks {
			peaks[i] = math.RoundToEven(pk*cfg.FPS) / cfg.FPS
		}
	}
	if len(onsetEnv) > 0 && onsetFPS > 0 {
		sup := Support(peaks, onsetEnv, onsetFPS, 0.025)
		for i := range heights {
			s := sup[i]
			if s < cfg.OnsetFloor {
				s = cfg.OnsetFloor
			}
			heights[i] *= s
		}
	}

	n, p, h, ok := assignSlidingWindows(peaks, heights, phi, P, cfg.FitThr, 32, 16, cfg.AssignTol, cfg.HuberDelta)
	if !ok || len(n) < 32 {
		base.Solver.V11Fallback = "fallback_constant_few_peaks"
		return base
	}

	c0, c1, _, _ := huberLine(n, p, h, cfg.HuberDelta, 20)

	nMin, nMax := n[0], n[0]
	for _, ni := range n[1:] {
		if ni < nMin {
			nMin = ni
		}
		if ni > nMax {
			nMax = ni
		}
	}

	var knots []float64
	kStep := float64(cfg.KnotStep)
	kLimit := nMax - kStep/2.0
	for kn := nMin + kStep; kn < kLimit; kn += kStep {
		knots = append(knots, kn)
	}

	beta := tvHuberFit(n, p, h, knots, cfg.LamTV, cfg.HuberDelta, 40)

	iMin := int(nMin)
	iMax := int(nMax)
	nAllCount := iMax - iMin + 1
	tSp := evalSplineOnGrid(iMin, iMax, knots, beta)
	dev := make([]float64, nAllCount)
	for i := 0; i < nAllCount; i++ {
		tC := c0 + c1*float64(iMin+i)
		dev[i] = math.Abs(tSp[i]-tC) * 1e3
	}

	validDyn := nAllCount >= 2
	for i := 1; i < nAllCount && validDyn; i++ {
		dt := tSp[i] - tSp[i-1]
		if !(dt > 0.5*c1 && dt < 2.0*c1) {
			validDyn = false
		}
	}
	d95 := percentileLinear(dev, 95.0)
	dynamic := (d95 > cfg.EpsMs) && validDyn

	var tAll []float64
	var nsInt []int
	if dynamic {
		slope0 := tSp[1] - tSp[0]
		slope1 := tSp[nAllCount-1] - tSp[nAllCount-2]
		nPre := int(math.Floor(tSp[0] / slope0))
		for k := nPre; k >= 1; k-- {
			tAll = append(tAll, tSp[0]-float64(k)*slope0)
			nsInt = append(nsInt, iMin-k)
		}
		for i := 0; i < nAllCount; i++ {
			tAll = append(tAll, tSp[i])
			nsInt = append(nsInt, iMin+i)
		}
		nPost := int(math.Floor((dur - tSp[nAllCount-1]) / slope1))
		for k := 1; k <= nPost; k++ {
			tAll = append(tAll, tSp[nAllCount-1]+float64(k)*slope1)
			nsInt = append(nsInt, iMax+k)
		}
	} else {
		k0 := int(math.Ceil(-c0 / c1))
		k1 := int(math.Floor((dur - c0) / c1))
		for k := k0; k <= k1; k++ {
			tAll = append(tAll, c0+c1*float64(k))
			nsInt = append(nsInt, k)
		}
	}

	var tKeep []float64
	var nsKeep []int
	for i, tv := range tAll {
		if tv >= 0.0 && tv <= dur {
			tKeep = append(tKeep, tv)
			nsKeep = append(nsKeep, nsInt[i])
		}
	}

	// Monotonicity invariant check
	for i := 1; i < len(tKeep); i++ {
		if tKeep[i] <= tKeep[i-1] {
			msg := "non-monotone grid"
			return Result{Beats: []float64{}, Downbeats: []float64{}, Markers: []Marker{}, Error: &msg}
		}
	}

	var bpmPtr *float64
	if len(tKeep) > 2 {
		diffs := make([]float64, len(tKeep)-1)
		for i := 1; i < len(tKeep); i++ {
			diffs[i-1] = tKeep[i] - tKeep[i-1]
		}
		b := 60.0 / median(diffs)
		bpmPtr = &b
	} else {
		bpmPtr = base.BPM
	}

	nAssigned := len(n)
	epsMs := cfg.EpsMs
	sol := base.Solver
	sol.V11D95Ms = &d95
	sol.V11Dynamic = &dynamic
	sol.V11EpsMs = &epsMs
	sol.V11NAssigned = &nAssigned
	sol.V11ConstPhaseS = &c0
	sol.V11ConstPeriodS = &c1
	sol.V11DynValid = &validDyn

	out := Result{
		BPM:       bpmPtr,
		Beats:     tKeep,
		Downbeats: []float64{},
		Markers:   []Marker{},
		Solver:    sol,
	}

	if len(down) > 0 && len(tKeep) >= cfg.Meter*2 {
		dv := interpSlice(down, cfg.FPS, tKeep)
		s := make([]float64, cfg.Meter)
		cnt := make([]int, cfg.Meter)
		for i, v := range dv {
			pos := modPos(nsKeep[i], cfg.Meter)
			s[pos] += v
			cnt[pos]++
		}
		for pos := 0; pos < cfg.Meter; pos++ {
			if cnt[pos] > 0 {
				s[pos] /= float64(cnt[pos])
			}
		}
		k := 0
		for pos := 1; pos < cfg.Meter; pos++ {
			if s[pos] > s[k] {
				k = pos
			}
		}
		out.Solver.BarPosMeans = s
		var dbs []float64
		firstIdx := -1
		for i, tv := range tKeep {
			if modPos(nsKeep[i], cfg.Meter) == k {
				if firstIdx < 0 {
					firstIdx = i
				}
				dbs = append(dbs, tv)
			}
		}
		out.Downbeats = dbs
		if !dynamic && firstIdx >= 0 {
			out.Markers = []Marker{
				{T: tKeep[firstIdx], Beat: 0},
				{T: tKeep[len(tKeep)-1], Beat: nsKeep[len(nsKeep)-1] - nsKeep[firstIdx]},
			}
		}
	}

	return out
}
