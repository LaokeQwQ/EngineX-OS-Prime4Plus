package bgxsolver

import (
	"math"
	"sort"

	frontend "github.com/Cd1s/EngineX-OS/pkg/beatgrid/internal/bgxfrontend"
)

const (
	BPMMin = 55.0
	BPMMax = 215.0
)

func subFramePeaks(act []float64, fps, thr float64) (times []float64, heights []float64) {
	n := len(act)
	if n < 3 {
		return nil, nil
	}
	for k := 1; k < n-1; k++ {
		y0, y1, y2 := act[k-1], act[k], act[k+1]
		if y1 > y0 && y1 >= y2 && y1 > thr {
			den := y0 - 2.0*y1 + y2
			off := 0.0
			if math.Abs(den) > 1e-12 {
				off = 0.5 * (y0 - y2) / den
			}
			if off < -0.5 {
				off = -0.5
			} else if off > 0.5 {
				off = 0.5
			}
			times = append(times, (float64(k)+off)/fps)
			heights = append(heights, y1-0.25*(y0-y2)*off)
		}
	}
	return times, heights
}

func tempoCandidates(act []float64, fps float64, k int) []float64 {
	n := len(act)
	if n < 4 {
		return nil
	}
	var mean float64
	for _, v := range act {
		mean += v
	}
	mean /= float64(n)

	fftN := frontend.NextPow2(2 * n)
	half := fftN / 2
	buf := make([]float64, fftN)
	for i := 0; i < n; i++ {
		buf[i] = act[i] - mean
	}
	rplan := frontend.NewRealFFTPlan(fftN)
	outRe := make([]float64, half+1)
	outIm := make([]float64, half+1)
	rplan.Forward(buf, outRe, outIm)

	buf[0] = outRe[0]*outRe[0] + outIm[0]*outIm[0]
	buf[half] = outRe[half]*outRe[half] + outIm[half]*outIm[half]
	for i := 1; i < half; i++ {
		p := outRe[i]*outRe[i] + outIm[i]*outIm[i]
		buf[i] = p
		buf[fftN-i] = p
	}
	rplan.Forward(buf, outRe, outIm)
	invN := 1.0 / float64(fftN)
	ac := outRe[:n]
	for i := 0; i < n; i++ {
		ac[i] *= invN
	}

	lo := int(fps * 60.0 / BPMMax)
	hi := int(fps*60.0/BPMMin) + 1
	if hi > n-2 {
		hi = n - 2
	}
	if hi-lo < 2 {
		return nil
	}
	seg := ac[lo : hi+1]
	type pkItem struct {
		idx int
		val float64
	}
	var pks []pkItem
	for p := 1; p < len(seg)-1; p++ {
		if seg[p] > seg[p-1] && seg[p] >= seg[p+1] {
			pks = append(pks, pkItem{idx: p, val: seg[p]})
		}
	}
	sort.SliceStable(pks, func(i, j int) bool {
		return pks[i].val > pks[j].val
	})
	if len(pks) > k {
		pks = pks[:k]
	}

	candMap := make(map[float64]struct{})
	minP := 60.0 / BPMMax
	maxP := 60.0 / BPMMin
	for _, pk := range pks {
		p := pk.idx
		y0, y1, y2 := seg[p-1], seg[p], seg[p+1]
		den := y0 - 2.0*y1 + y2
		off := 0.0
		if math.Abs(den) > 1e-12 {
			off = 0.5 * (y0 - y2) / den
		}
		P := (float64(lo+p) + off) / fps
		for _, mult := range [3]float64{0.5, 1.0, 2.0} {
			Q := P * mult
			if Q >= minP && Q <= maxP {
				qRound := math.Round(Q*1e6) / 1e6
				candMap[qRound] = struct{}{}
			}
		}
	}
	cands := make([]float64, 0, len(candMap))
	for q := range candMap {
		cands = append(cands, q)
	}
	sort.Float64s(cands)
	return cands
}

func phaseScan(actS []float64, fps, P, dur float64) float64 {
	step := 0.25 / fps
	nb := int(dur/P) + 1
	best := -1.0
	bphi := 0.0
	for phi := 0.0; phi < P; phi += step {
		var s float64
		for n := 0; n < nb; n++ {
			s += interpScalar(actS, fps, phi+float64(n)*P)
		}
		if s > best {
			best = s
			bphi = phi
		}
	}
	return bphi
}

func huberLine(n, y, w []float64, delta float64, iters int) (c0, c1 float64, res []float64, finalW []float64) {
	m := len(n)
	rw := make([]float64, m)
	for i := range rw {
		rw[i] = 1.0
	}
	res = make([]float64, m)
	finalW = make([]float64, m)

	for it := 0; it < iters; it++ {
		var s00, s01, s11, b0, b1 float64
		for i := 0; i < m; i++ {
			W := w[i] * rw[i]
			ni := n[i]
			yi := y[i]
			s00 += W
			s01 += W * ni
			s11 += W * ni * ni
			b0 += W * yi
			b1 += W * ni * yi
		}
		det := s00*s11 - s01*s01
		if math.Abs(det) > 1e-18*math.Max(1.0, math.Abs(s00*s11)) {
			c0 = (s11*b0 - s01*b1) / det
			c1 = (-s01*b0 + s00*b1) / det
		} else {
			// Fallback via ridge
			reg := 1e-12
			s00 += reg
			s11 += reg
			det = s00*s11 - s01*s01
			if math.Abs(det) > 0 {
				c0 = (s11*b0 - s01*b1) / det
				c1 = (-s01*b0 + s00*b1) / det
			}
		}
		for i := 0; i < m; i++ {
			r := y[i] - (c0 + c1*n[i])
			res[i] = r
			ar := math.Abs(r)
			if ar <= delta {
				rw[i] = 1.0
			} else {
				if ar < 1e-12 {
					ar = 1e-12
				}
				rw[i] = delta / ar
			}
		}
	}
	for i := 0; i < m; i++ {
		res[i] = y[i] - (c0 + c1*n[i])
		finalW[i] = w[i] * rw[i]
	}
	return c0, c1, res, finalW
}

func fPeaks(grid, peaks []float64, tol float64) float64 {
	if len(grid) == 0 || len(peaks) == 0 {
		return 0.0
	}
	hit := 0
	np := len(peaks)
	for _, g := range grid {
		j := sort.SearchFloat64s(peaks, g)
		if j < 1 {
			j = 1
		}
		if j > np-1 {
			j = np - 1
		}
		var d float64
		if np == 1 {
			d = math.Abs(peaks[0] - g)
		} else {
			d1 := math.Abs(peaks[j] - g)
			d0 := math.Abs(peaks[j-1] - g)
			if d0 < d1 {
				d = d0
			} else {
				d = d1
			}
		}
		if d <= tol {
			hit++
		}
	}
	p := float64(hit) / float64(len(grid))
	hCap := hit
	if hCap > np {
		hCap = np
	}
	r := float64(hCap) / float64(np)
	if p+r == 0.0 {
		return 0.0
	}
	return 2.0 * p * r / (p + r)
}

func t4Test(n, r []float64, lag int) float64 {
	N := len(n)
	if N < 16 {
		return 0.0
	}
	var meanN float64
	for _, v := range n {
		meanN += v
	}
	meanN /= float64(N)

	m := make([]float64, N)
	var meanM2 float64
	for i, v := range n {
		mi := v - meanN
		m[i] = mi
		meanM2 += mi * mi
	}
	meanM2 /= float64(N)

	q := make([]float64, N)
	for i, mi := range m {
		q[i] = mi*mi - meanM2
	}

	var XtX [3][3]float64
	var Xtr [3]float64
	for i := 0; i < N; i++ {
		x := [3]float64{1.0, m[i], q[i]}
		for a := 0; a < 3; a++ {
			Xtr[a] += x[a] * r[i]
			for b := 0; b < 3; b++ {
				XtX[a][b] += x[a] * x[b]
			}
		}
	}
	XtXInv := pinvSym3(XtX)
	var beta [3]float64
	for a := 0; a < 3; a++ {
		for b := 0; b < 3; b++ {
			beta[a] += XtXInv[a][b] * Xtr[b]
		}
	}

	Xe := make([][3]float64, N)
	var S [3][3]float64
	for i := 0; i < N; i++ {
		e := r[i] - (beta[0] + beta[1]*m[i] + beta[2]*q[i])
		Xe[i] = [3]float64{e, m[i] * e, q[i] * e}
		for a := 0; a < 3; a++ {
			for b := 0; b < 3; b++ {
				S[a][b] += Xe[i][a] * Xe[i][b]
			}
		}
	}
	for l := 1; l <= lag; l++ {
		w := 1.0 - float64(l)/float64(lag+1)
		var G [3][3]float64
		for i := l; i < N; i++ {
			for a := 0; a < 3; a++ {
				for b := 0; b < 3; b++ {
					G[a][b] += Xe[i][a] * Xe[i-l][b]
				}
			}
		}
		for a := 0; a < 3; a++ {
			for b := 0; b < 3; b++ {
				S[a][b] += w * (G[a][b] + G[b][a])
			}
		}
	}

	// V = XtXInv * S * XtXInv
	var tmp [3][3]float64
	for a := 0; a < 3; a++ {
		for b := 0; b < 3; b++ {
			for c := 0; c < 3; c++ {
				tmp[a][b] += XtXInv[a][c] * S[c][b]
			}
		}
	}
	var V22 float64
	for c := 0; c < 3; c++ {
		V22 += tmp[2][c] * XtXInv[c][2]
	}
	if V22 < 1e-30 {
		V22 = 1e-30
	}
	return beta[2] / math.Sqrt(V22)
}

func convolveSame(a, v []float64) []float64 {
	na := len(a)
	nv := len(v)
	if na == 0 || nv == 0 {
		return nil
	}
	fullLen := na + nv - 1
	outLen := na
	if nv > outLen {
		outLen = nv
	}
	offset := (fullLen - outLen) / 2
	out := make([]float64, outLen)
	for i := 0; i < outLen; i++ {
		k := i + offset
		var acc float64
		jLo := k - (nv - 1)
		if jLo < 0 {
			jLo = 0
		}
		jHi := k
		if jHi >= na {
			jHi = na - 1
		}
		for j := jLo; j <= jHi; j++ {
			acc += a[j] * v[k-j]
		}
		out[i] = acc
	}
	return out
}

// SolveV0 implements BeatGridX global grid solver v0 (progressive-unwrapping constant grid).
func SolveV0(beat, down []float64, fps float64, meter int) Result {
	dur := float64(len(beat)) / fps
	out := Result{
		Beats:     []float64{},
		Downbeats: []float64{},
		Markers:   []Marker{},
	}
	smooth := convolveSame(beat, []float64{0.25, 0.5, 0.25})
	peaks, heights := subFramePeaks(beat, fps, 0.1)
	if len(peaks) < 8 {
		msg := "too few beat peaks"
		out.Error = &msg
		return out
	}

	cands := tempoCandidates(beat, fps, 6)
	if len(cands) == 0 {
		msg := "no tempo candidate"
		out.Error = &msg
		return out
	}

	var strong []float64
	for i, h := range heights {
		if h > 0.3 {
			strong = append(strong, peaks[i])
		}
	}
	if len(strong) == 0 {
		strong = make([]float64, len(peaks))
		copy(strong, peaks)
	}
	sort.Float64s(strong)

	ones32 := make([]float64, 32)
	for i := range ones32 {
		ones32[i] = 1.0
	}

	hasBest := false
	bestScore := -1.0
	var bestPhi, bestP float64
	var bestGrid, bestN, bestR []float64

	for _, P0 := range cands {
		phi := phaseScan(smooth, fps, P0, dur)
		P := P0
		var nfit, rfit []float64

		nb := int(dur/P) + 1
		centres := make([]float64, nb)
		for i := 0; i < nb; i++ {
			centres[i] = phi + float64(i)*P
		}
		cAct := interpSlice(smooth, fps, centres)
		mass := convolveSame(cAct, ones32)
		maxIdx := 0
		for i := 1; i < len(mass) && i < len(centres); i++ {
			if mass[i] > mass[maxIdx] {
				maxIdx = i
			}
		}
		c := centres[maxIdx]
		half := 16.0 * P

		for {
			var nOk, pOk, hOk []float64
			for i, pk := range peaks {
				if math.Abs(pk-c) <= half {
					ni := math.RoundToEven((pk - phi) / P)
					if math.Abs(pk-(phi+ni*P)) < 0.25*P {
						nOk = append(nOk, ni)
						pOk = append(pOk, pk)
						hOk = append(hOk, heights[i])
					}
				}
			}
			if len(nOk) >= 8 {
				phi, P, rfit, _ = huberLine(nOk, pOk, hOk, 0.015, 20)
				nfit = nOk
			}
			if half >= dur {
				break
			}
			half *= 2.0
		}

		n0 := int(math.Ceil(-phi / P))
		n1 := int(math.Floor((dur - phi) / P))
		var grid []float64
		if n1 >= n0 {
			grid = make([]float64, n1-n0+1)
			for i := n0; i <= n1; i++ {
				grid[i-n0] = phi + float64(i)*P
			}
		}
		score := fPeaks(grid, strong, 0.07)
		if !hasBest || score > bestScore {
			hasBest = true
			bestScore = score
			bestPhi = phi
			bestP = P
			bestGrid = grid
			bestN = nfit
			bestR = rfit
		}
	}

	if !hasBest {
		msg := "no tempo candidate"
		out.Error = &msg
		return out
	}

	bpm := 60.0 / bestP
	out.BPM = &bpm
	out.Beats = bestGrid
	tstat := 0.0
	if len(bestN) > 0 {
		tstat = t4Test(bestN, bestR, 8)
	}
	dynFlag := math.Abs(tstat) > 4.0
	sol := SolverInfo{
		PhaseS:      bestPhi,
		PeriodS:     bestP,
		PeakF:       bestScore,
		T4TStat:     &tstat,
		DynamicFlag: &dynFlag,
	}

	if len(down) > 0 && len(bestGrid) >= meter*2 {
		dv := interpSlice(down, fps, bestGrid)
		s := make([]float64, meter)
		cnt := make([]int, meter)
		for i, v := range dv {
			pos := i % meter
			s[pos] += v
			cnt[pos]++
		}
		for pos := 0; pos < meter; pos++ {
			if cnt[pos] > 0 {
				s[pos] /= float64(cnt[pos])
			}
		}
		k := 0
		for pos := 1; pos < meter; pos++ {
			if s[pos] > s[k] {
				k = pos
			}
		}
		srt := make([]float64, meter)
		copy(srt, s)
		sort.Slice(srt, func(i, j int) bool { return srt[i] > srt[j] })
		margin := srt[0] - srt[1]
		sol.BarPosMeans = s
		sol.BarMargin = &margin
		if meter%2 == 0 {
			denom := s[k]
			if denom < 1e-9 {
				denom = 1e-9
			}
			ratio := s[(k+meter/2)%meter] / denom
			sol.BarHalfBarRatio = &ratio
		}
		var dbs []float64
		for i, t := range bestGrid {
			if i%meter == k {
				dbs = append(dbs, t)
			}
		}
		out.Downbeats = dbs
		first := bestGrid[0]
		if k < len(bestGrid) {
			first = bestGrid[k]
		}
		out.Markers = []Marker{
			{T: first, Beat: 0},
			{T: bestGrid[len(bestGrid)-1], Beat: len(bestGrid) - 1 - k},
		}
	}
	out.Solver = sol
	return out
}
