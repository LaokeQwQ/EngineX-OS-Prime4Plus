package bgxsolver

import (
	"fmt"
	"math"
	"sort"

	frontend "github.com/Cd1s/EngineX-OS/pkg/beatgrid/internal/bgxfrontend"
)

func errorResultV14(msg string) Result {
	return Result{
		BPM:       nil,
		Beats:     []float64{},
		Downbeats: []float64{},
		Markers:   []Marker{},
		Error:     &msg,
		Solver:    SolverInfo{Version: "v1.4"},
	}
}

func tempoCandidatesV14(act []float64, fps float64, k int) []float64 {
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
	multsTop3 := []float64{0.5, 1.0, 2.0, 2.0 / 3.0, 0.75, 4.0 / 3.0, 1.5}
	multsRest := []float64{0.5, 1.0, 2.0}
	for rank, pk := range pks {
		p := pk.idx
		y0, y1, y2 := seg[p-1], seg[p], seg[p+1]
		den := y0 - 2.0*y1 + y2
		off := 0.0
		if math.Abs(den) > 1e-12 {
			off = 0.5 * (y0 - y2) / den
		}
		P := (float64(lo+p) + off) / fps
		mults := multsRest
		if rank < 3 {
			mults = multsTop3
		}
		for _, mult := range mults {
			Q := P * mult
			if Q >= minP && Q <= maxP {
				qRound := math.RoundToEven(Q*1e6) / 1e6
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

func fPeaks1To1(grid, peaks []float64, tol float64) float64 {
	if len(grid) == 0 || len(peaks) == 0 {
		return 0.0
	}
	nhit := 0
	if len(grid) == 1 {
		g0 := grid[0]
		for _, pk := range peaks {
			if math.Abs(pk-g0) <= tol {
				nhit = 1
				break
			}
		}
	} else {
		hitG := make([]bool, len(grid))
		for _, pk := range peaks {
			j := sort.SearchFloat64s(grid, pk)
			if j < 1 {
				j = 1
			}
			if j > len(grid)-1 {
				j = len(grid) - 1
			}
			d1 := math.Abs(grid[j] - pk)
			d0 := math.Abs(grid[j-1] - pk)
			bestJ := j
			bestD := d1
			if d0 < d1 {
				bestJ = j - 1
				bestD = d0
			}
			if bestD <= tol && !hitG[bestJ] {
				hitG[bestJ] = true
				nhit++
			}
		}
	}
	p := float64(nhit) / float64(len(grid))
	r := float64(nhit) / float64(len(peaks))
	if p+r == 0.0 {
		return 0.0
	}
	return 2.0 * p * r / (p + r)
}

func solveV0CoreV14(beat, down []float64, fps float64) Result {
	dur := float64(len(beat)) / fps
	smooth := convolveSame(beat, []float64{0.25, 0.5, 0.25})
	peaks, heights := subFramePeaks(beat, fps, 0.1)
	if len(peaks) < 8 {
		return errorResultV14("too few beat peaks")
	}
	cands := tempoCandidatesV14(beat, fps, 6)
	if len(cands) == 0 {
		return errorResultV14("no tempo candidate")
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

	minPFit := (60.0 / BPMMax) * 0.95
	maxPFit := (60.0 / BPMMin) * 1.05

	type candState struct {
		score  float64
		fRel   float64
		phi    float64
		period float64
		grid   []float64
		nfit   []float64
		rfit   []float64
	}
	var best, bestAny *candState

	for _, P0 := range cands {
		phi := phaseScanV13(smooth, fps, P0, dur)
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
				phiFit, PFit, rTmp, _ := huberLine(nOk, pOk, hOk, 0.015, 20)
				if !math.IsNaN(PFit) && !math.IsInf(PFit, 0) && PFit > 0.0 {
					phi = phiFit
					P = PFit
					nfit = nOk
					rfit = rTmp
				}
			}
			if half >= dur {
				break
			}
			half *= 2.0
		}

		if math.IsNaN(P) || math.IsInf(P, 0) || P <= 0.0 {
			continue
		}
		n0 := int(math.Ceil(-phi / P))
		n1 := int(math.Floor((dur - phi) / P))
		var grid []float64
		if n1 >= n0 {
			grid = make([]float64, 0, n1-n0+1)
			for i := n0; i <= n1; i++ {
				tv := phi + float64(i)*P
				if tv >= 0.0 && tv <= dur {
					grid = append(grid, tv)
				}
			}
		}
		if len(grid) == 0 {
			continue
		}

		tol := math.Min(0.07, 0.15*P)
		fRel := fPeaks1To1(grid, strong, tol)

		bv := interpSlice(smooth, fps, grid)
		var sumOn float64
		for _, v := range bv {
			sumOn += v
		}
		bOn := sumOn / float64(len(bv))

		bOff := 0.0
		if len(grid) >= 2 {
			mids := make([]float64, len(grid)-1)
			for i := 0; i < len(grid)-1; i++ {
				mids[i] = grid[i] + 0.5*P
			}
			bm := interpSlice(smooth, fps, mids)
			var sumOff float64
			for _, v := range bm {
				sumOff += v
			}
			bOff = sumOff / float64(len(bm))
		}
		bContrast := (bOn - bOff) / (bOn + bOff + 1e-6)

		dTerm := 0.0
		if len(down) > 0 && len(grid) >= 4 {
			dv := interpSlice(down, fps, grid)
			var sumD float64
			for _, v := range dv {
				sumD += v
			}
			meanD := sumD / float64(len(dv))
			var sumSq float64
			for _, v := range dv {
				d := v - meanD
				sumSq += d * d
			}
			stdD := math.Sqrt(sumSq / float64(len(dv)))
			if stdD > 1e-12 {
				r2, _ := rawCorr1Hot(dv, 2, 2)
				r3, _ := rawCorr1Hot(dv, 3, 2)
				r4, _ := rawCorr1Hot(dv, 4, 2)
				r5, _ := rawCorr1Hot(dv, 5, 2)
				r6, _ := rawCorr1Hot(dv, 6, 2)
				r7, _ := rawCorr1Hot(dv, 7, 2)
				r8, _ := rawCorr1Hot(dv, 8, 2)
				rBar := r3
				for _, rv := range [4]float64{r4, r5, r6, r7} {
					if rv > rBar {
						rBar = rv
					}
				}
				pen2 := r2 - r4
				if pen2 < 0.0 {
					pen2 = 0.0
				}
				pen8 := r8 - r4
				if pen8 < 0.0 {
					pen8 = 0.0
				}
				dTerm = 0.15*rBar - 0.30*pen2 - 0.30*pen8
			}
		}

		score := fRel + 0.50*bContrast + dTerm
		cand := &candState{
			score:  score,
			fRel:   fRel,
			phi:    phi,
			period: P,
			grid:   grid,
			nfit:   nfit,
			rfit:   rfit,
		}
		if bestAny == nil || score > bestAny.score {
			bestAny = cand
		}
		if P >= minPFit && P <= maxPFit && len(grid) >= 4 {
			if best == nil || score > best.score {
				best = cand
			}
		}
	}

	chosen := best
	if chosen == nil {
		chosen = bestAny
	}
	if chosen == nil {
		return errorResultV14("no tempo candidate")
	}

	bpm := 60.0 / chosen.period
	tstat := 0.0
	if len(chosen.nfit) > 0 {
		tstat = t4Test(chosen.nfit, chosen.rfit, 8)
	}
	dynFlag := math.Abs(tstat) > 4.0
	v14Score := chosen.score
	return Result{
		BPM:       &bpm,
		Beats:     chosen.grid,
		Downbeats: []float64{},
		Markers:   []Marker{},
		Solver: SolverInfo{
			Version:     "v1.4",
			PhaseS:      chosen.phi,
			PeriodS:     chosen.period,
			PeakF:       chosen.fRel,
			V14Score:    &v14Score,
			T4TStat:     &tstat,
			DynamicFlag: &dynFlag,
		},
	}
}

// SolveV14 implements BeatGridX Global Grid Solver v1.4 with exact parity to solver/gridsolver_v14.py.
func SolveV14(beat, down []float64, cfg Config, onsetEnv []float64, onsetFPS float64) Result {
	if math.IsNaN(cfg.FPS) || math.IsInf(cfg.FPS, 0) || cfg.FPS <= 0.0 {
		return errorResultV14("invalid fps")
	}
	if cfg.Meter < 2 {
		return errorResultV14("invalid meter")
	}
	if len(beat) == 0 {
		return errorResultV14("empty beat activation")
	}
	if !allFinite(beat) {
		return errorResultV14("non-finite beat activation")
	}
	if len(down) > 0 && !allFinite(down) {
		return errorResultV14("non-finite downbeat activation")
	}
	if len(onsetEnv) > 0 && !allFinite(onsetEnv) {
		return errorResultV14("non-finite onset_env")
	}

	epsTV := cfg.EpsTV
	if epsTV <= 0.0 {
		epsTV = EpsTVDefault
	}
	rhoRidge := cfg.RhoRidge
	if rhoRidge <= 0.0 {
		rhoRidge = RhoRidgeDefault
	}
	gammaSlip := cfg.GammaSlipBars
	if gammaSlip <= 0.0 {
		gammaSlip = GammaSlipBarsDefault
	}
	prior4 := cfg.Prior4
	if prior4 <= 0.0 {
		prior4 = 1.0
	}

	dur := float64(len(beat)) / cfg.FPS
	base := solveV0CoreV14(beat, down, cfg.FPS)
	if base.Error != nil {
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
	if len(onsetEnv) > 0 && !math.IsNaN(onsetFPS) && !math.IsInf(onsetFPS, 0) && onsetFPS > 0.0 {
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
	sol := base.Solver
	var tKeep []float64
	var bpmVal float64
	var dynamic bool

	if !ok || len(n) < 32 {
		tKeep = base.Beats
		dynamic = false
		sol.V11Fallback = "fallback_constant_few_peaks"
		sol.V11Dynamic = &dynamic
		zeroInc := 0.0
		sol.V13MMMaxIncrease = &zeroInc
		bpmVal = *base.BPM
	} else {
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
		for ik := 1; ; ik++ {
			kn := nMin + float64(ik)*kStep
			if kn >= kLimit {
				break
			}
			knots = append(knots, kn)
		}

		beta, objHist := TVHuberFitV13(n, p, h, knots, cfg.LamTV, cfg.HuberDelta, 40, epsTV, rhoRidge)
		maxInc := 0.0
		for i := 1; i < len(objHist); i++ {
			if diff := objHist[i] - objHist[i-1]; diff > maxInc {
				maxInc = diff
			}
		}
		if math.IsNaN(maxInc) || math.IsInf(maxInc, 0) || maxInc > 1e-11 {
			return errorResultV14("mm monotonicity violated")
		}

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
		dynamic = (d95 > cfg.EpsMs) && validDyn

		var tAll []float64
		if dynamic {
			slope0 := tSp[1] - tSp[0]
			slope1 := tSp[nAllCount-1] - tSp[nAllCount-2]
			nPre := int(math.Floor(tSp[0] / slope0))
			for k := nPre; k >= 1; k-- {
				tAll = append(tAll, tSp[0]-float64(k)*slope0)
			}
			tAll = append(tAll, tSp...)
			nPost := int(math.Floor((dur - tSp[nAllCount-1]) / slope1))
			for k := 1; k <= nPost; k++ {
				tAll = append(tAll, tSp[nAllCount-1]+float64(k)*slope1)
			}
		} else {
			k0 := int(math.Ceil(-c0 / c1))
			k1 := int(math.Floor((dur - c0) / c1))
			for k := k0; k <= k1; k++ {
				tAll = append(tAll, c0+c1*float64(k))
			}
		}

		for _, tv := range tAll {
			if tv >= 0.0 && tv <= dur {
				tKeep = append(tKeep, tv)
			}
		}
		if len(tKeep) == 0 {
			return errorResultV14("no tempo candidate")
		}
		for i := 1; i < len(tKeep); i++ {
			if !(tKeep[i] > tKeep[i-1]) {
				return errorResultV14("non-monotone grid")
			}
		}

		if len(tKeep) > 2 {
			diffs := make([]float64, len(tKeep)-1)
			for i := 1; i < len(tKeep); i++ {
				diffs[i-1] = tKeep[i] - tKeep[i-1]
			}
			bpmVal = 60.0 / median(diffs)
		} else {
			bpmVal = *base.BPM
		}

		nAssigned := len(n)
		epsMs := cfg.EpsMs
		sol.V11D95Ms = &d95
		sol.V11Dynamic = &dynamic
		sol.V11EpsMs = &epsMs
		sol.V11NAssigned = &nAssigned
		sol.V11ConstPhaseS = &c0
		sol.V11ConstPeriodS = &c1
		sol.V11DynValid = &validDyn
		sol.V13MMMaxIncrease = &maxInc
	}

	out := Result{
		BPM:       &bpmVal,
		Beats:     tKeep,
		Downbeats: []float64{},
		Markers:   []Marker{},
		Solver:    sol,
	}

	L := len(tKeep)
	if len(down) == 0 || L < 4 {
		abstain := true
		reason := "missing_downbeat_activation"
		zeroSlips := 0
		zeroBoundary := 0
		out.Solver.BarAbstain = &abstain
		out.Solver.BarAbstainReason = &reason
		out.Solver.DownbeatsMeter = []float64{}
		out.Solver.BarPhaseSlips = &zeroSlips
		out.Solver.BarPhaseBoundaryUnidentifiableBeats = &zeroBoundary
		out.Solver.BarPhaseSegments = []BarPhaseSegment{}
		return out
	}

	dv := interpSlice(down, cfg.FPS, tKeep)
	var sumD float64
	for _, v := range dv {
		sumD += v
	}
	meanD := sumD / float64(L)
	var sumSq float64
	for _, v := range dv {
		d := v - meanD
		sumSq += d * d
	}
	stdD := math.Sqrt(sumSq / float64(L))

	if stdD <= 1e-12 {
		mScores := make(map[int]float64, len(candidateMeters))
		for _, M := range candidateMeters {
			mScores[M] = 0.0
		}
		abstain := true
		reason := "flat_downbeat_activation"
		zeroSlips := 0
		zeroBoundary := 0
		out.Solver.MeterScores = mScores
		out.Solver.BarAbstain = &abstain
		out.Solver.BarAbstainReason = &reason
		out.Solver.DownbeatsMeter = []float64{}
		out.Solver.BarPhaseSlips = &zeroSlips
		out.Solver.BarPhaseBoundaryUnidentifiableBeats = &zeroBoundary
		out.Solver.BarPhaseSegments = []BarPhaseSegment{}
		return out
	}

	sel := SelectMeterV13(dv, prior4, dynamic, gammaSlip)
	sc := sel.RawScores
	vitCache := sel.vitCache
	out.Solver.MeterScores = sel.AdjScores

	maxRaw := -2.0
	for _, M := range candidateMeters {
		rM := sc[M].Corr
		if vr, ok := vitCache[M]; dynamic && ok && vr.slips > 0 && vr.score > rM {
			rM = vr.score
		}
		if rM > maxRaw {
			maxRaw = rM
		}
	}
	if maxRaw <= TieEps {
		abstain := true
		reason := "flat_downbeat_activation"
		zeroSlips := 0
		zeroBoundary := 0
		out.Solver.BarAbstain = &abstain
		out.Solver.BarAbstainReason = &reason
		out.Solver.DownbeatsMeter = []float64{}
		out.Solver.BarPhaseSlips = &zeroSlips
		out.Solver.BarPhaseBoundaryUnidentifiableBeats = &zeroBoundary
		out.Solver.BarPhaseSegments = []BarPhaseSegment{}
		return out
	}

	if sel.BarAbstain {
		mBest := sel.MeterHat
		var states []int
		var slips int
		if vr, ok := vitCache[mBest]; dynamic && ok {
			states = vr.states
			slips = vr.slips
		} else {
			states = make([]int, L)
			kM := sc[mBest].BestK
			for i := range states {
				states[i] = kM
			}
			slips = 0
		}
		boundaryUnid := 0
		if dynamic {
			boundaryUnid = int(math.Ceil(gammaSlip * float64(mBest)))
			if boundaryUnid > L {
				boundaryUnid = L
			}
		}
		dbMeter := []float64{}
		for i, tv := range tKeep {
			if i%mBest == states[i] {
				dbMeter = append(dbMeter, tv)
			}
		}
		abstain := true
		reason := "non_4_4_meter"
		mh := mBest
		out.Solver.MeterHat = &mh
		out.Solver.BarAbstain = &abstain
		out.Solver.BarAbstainReason = &reason
		out.Solver.DownbeatsMeter = dbMeter
		out.Solver.BarPhaseSlips = &slips
		out.Solver.BarPhaseBoundaryUnidentifiableBeats = &boundaryUnid
		out.Solver.BarPhaseSegments = segmentsFromStates(states, tKeep)
		out.Downbeats = []float64{}
		out.Markers = []Marker{}
	} else {
		s4 := sc[4].Means
		k4 := sc[4].BestK
		srt := make([]float64, 4)
		copy(srt, s4)
		sort.Slice(srt, func(i, j int) bool { return srt[i] > srt[j] })
		margin := srt[0] - srt[1]
		denom := s4[k4]
		if denom < 1e-9 {
			denom = 1e-9
		}
		halfRatio := s4[(k4+2)%4] / denom

		var states []int
		var slips int
		if vr, ok := vitCache[4]; dynamic && ok {
			states = vr.states
			slips = vr.slips
		} else {
			states = make([]int, L)
			for i := range states {
				states[i] = k4
			}
			slips = 0
		}
		boundaryUnid := 0
		if dynamic {
			boundaryUnid = int(math.Ceil(gammaSlip * 4.0))
			if boundaryUnid > L {
				boundaryUnid = L
			}
		}
		dbs := []float64{}
		firstIdx := -1
		for i, tv := range tKeep {
			if i%4 == states[i] {
				if firstIdx < 0 {
					firstIdx = i
				}
				dbs = append(dbs, tv)
			}
		}
		dbMeter := make([]float64, len(dbs))
		copy(dbMeter, dbs)

		abstain := false
		mh := 4
		out.Solver.MeterHat = &mh
		out.Solver.BarAbstain = &abstain
		out.Solver.BarAbstainReason = nil
		out.Solver.BarPosMeans = s4
		out.Solver.BarMargin = &margin
		out.Solver.BarHalfBarRatio = &halfRatio
		out.Solver.DownbeatsMeter = dbMeter
		out.Solver.BarPhaseSlips = &slips
		out.Solver.BarPhaseBoundaryUnidentifiableBeats = &boundaryUnid
		out.Solver.BarPhaseSegments = segmentsFromStates(states, tKeep)
		out.Downbeats = dbs
		if !dynamic && firstIdx >= 0 {
			out.Markers = []Marker{
				{T: tKeep[firstIdx], Beat: 0},
				{T: tKeep[L-1], Beat: L - 1 - firstIdx},
			}
		} else {
			out.Markers = []Marker{}
		}
	}

	return out
}

// ValidateV14Contract checks every schema & abstention invariant on Solver v1.4 output.
func ValidateV14Contract(res Result, dur float64) []string {
	var errs []string
	if res.Beats == nil || res.Downbeats == nil || res.Markers == nil {
		errs = append(errs, "beats/downbeats/markers must be non-nil slices")
		return errs
	}
	if res.Error != nil {
		if res.BPM != nil {
			errs = append(errs, "error result must have BPM=nil")
		}
		if len(res.Beats) != 0 || len(res.Downbeats) != 0 || len(res.Markers) != 0 {
			errs = append(errs, "error result must have empty beats/downbeats/markers")
		}
		sol := res.Solver
		if sol.Version != "v1.4" || sol.T4TStat != nil || sol.DynamicFlag != nil ||
			sol.V14Score != nil || sol.BarAbstain != nil || sol.MeterHat != nil ||
			sol.BarPhaseSlips != nil || sol.BarPhaseBoundaryUnidentifiableBeats != nil {
			errs = append(errs, "error result solver must contain only version='v1.4'")
		}
		return errs
	}

	sol := res.Solver
	if sol.Version != "v1.4" {
		errs = append(errs, fmt.Sprintf("expected solver.version='v1.4', got %q", sol.Version))
	}
	if res.BPM == nil || math.IsNaN(*res.BPM) || math.IsInf(*res.BPM, 0) || *res.BPM <= 0.0 {
		errs = append(errs, "invalid BPM on non-error result")
	}
	if len(res.Beats) == 0 {
		errs = append(errs, "non-error result has empty beats")
	}
	for i := 1; i < len(res.Beats); i++ {
		if !(res.Beats[i] > res.Beats[i-1]) {
			errs = append(errs, fmt.Sprintf("non-monotone beats at %d", i))
			break
		}
	}
	if dur > 0.0 && len(res.Beats) > 0 {
		if res.Beats[0] < -1e-12 || res.Beats[len(res.Beats)-1] > dur+1e-12 {
			errs = append(errs, "beats outside [0, dur]")
		}
	}

	if sol.BarAbstain == nil {
		errs = append(errs, "solver.BarAbstain must be set")
		return errs
	}
	abstain := *sol.BarAbstain
	dynamic := sol.V11Dynamic != nil && *sol.V11Dynamic
	if sol.BarPhaseSlips == nil || *sol.BarPhaseSlips < 0 {
		errs = append(errs, "solver.BarPhaseSlips must be non-negative")
	}
	if sol.BarPhaseBoundaryUnidentifiableBeats == nil || *sol.BarPhaseBoundaryUnidentifiableBeats < 0 || *sol.BarPhaseBoundaryUnidentifiableBeats > len(res.Beats) {
		errs = append(errs, "solver.BarPhaseBoundaryUnidentifiableBeats must be in [0, len(beats)]")
	} else if (!dynamic || sol.MeterHat == nil) && *sol.BarPhaseBoundaryUnidentifiableBeats != 0 {
		errs = append(errs, "BarPhaseBoundaryUnidentifiableBeats must be 0 when constant or MeterHat is nil")
	} else if dynamic && sol.MeterHat != nil && len(res.Beats) > 0 && *sol.BarPhaseBoundaryUnidentifiableBeats == 0 {
		errs = append(errs, "BarPhaseBoundaryUnidentifiableBeats must be > 0 on dynamic tracks with MeterHat")
	}
	if sol.DownbeatsMeter == nil {
		errs = append(errs, "solver.DownbeatsMeter must be non-nil")
	}
	if sol.BarPhaseSegments == nil {
		errs = append(errs, "solver.BarPhaseSegments must be non-nil")
	}

	beatSet := make(map[float64]struct{}, len(res.Beats))
	for _, b := range res.Beats {
		beatSet[b] = struct{}{}
	}

	if abstain {
		if sol.BarAbstainReason == nil {
			errs = append(errs, "bar_abstain=true requires bar_abstain_reason")
		} else {
			r := *sol.BarAbstainReason
			if r != "missing_downbeat_activation" && r != "flat_downbeat_activation" && r != "non_4_4_meter" {
				errs = append(errs, fmt.Sprintf("invalid bar_abstain_reason: %s", r))
			}
			if r == "non_4_4_meter" {
				if sol.MeterHat == nil || (*sol.MeterHat != 3 && *sol.MeterHat != 5 && *sol.MeterHat != 6 && *sol.MeterHat != 7) {
					errs = append(errs, "non_4_4_meter requires meter_hat in {3,5,6,7}")
				}
				for i := 1; i < len(sol.DownbeatsMeter); i++ {
					if !(sol.DownbeatsMeter[i] > sol.DownbeatsMeter[i-1]) {
						errs = append(errs, "downbeats_meter not strictly increasing")
						break
					}
				}
				for _, x := range sol.DownbeatsMeter {
					if _, ok := beatSet[x]; !ok {
						errs = append(errs, "downbeats_meter not subset of beats")
						break
					}
				}
			} else {
				if sol.MeterHat != nil {
					errs = append(errs, "missing/flat downbeat must have meter_hat=nil")
				}
				if len(sol.DownbeatsMeter) != 0 {
					errs = append(errs, "missing/flat downbeat must have empty downbeats_meter")
				}
				if len(sol.BarPhaseSegments) != 0 {
					errs = append(errs, "missing/flat downbeat must have empty bar_phase_segments")
				}
			}
		}
		if len(res.Downbeats) != 0 {
			errs = append(errs, "downbeats must be empty when bar_abstain=true")
		}
		if len(res.Markers) != 0 {
			errs = append(errs, "markers must be empty when bar_abstain=true")
		}
	} else {
		if sol.BarAbstainReason != nil {
			errs = append(errs, "bar_abstain=false must have bar_abstain_reason=nil")
		}
		if sol.MeterHat == nil || *sol.MeterHat != 4 {
			errs = append(errs, "bar_abstain=false requires meter_hat=4")
		}
		for i := 1; i < len(res.Downbeats); i++ {
			if !(res.Downbeats[i] > res.Downbeats[i-1]) {
				errs = append(errs, "downbeats not strictly increasing")
				break
			}
		}
		for _, x := range res.Downbeats {
			if _, ok := beatSet[x]; !ok {
				errs = append(errs, "downbeats not subset of beats")
				break
			}
		}
		if len(sol.DownbeatsMeter) != len(res.Downbeats) {
			errs = append(errs, "downbeats_meter must equal downbeats when bar_abstain=false")
		} else {
			for i := range res.Downbeats {
				if sol.DownbeatsMeter[i] != res.Downbeats[i] {
					errs = append(errs, "downbeats_meter value mismatch")
					break
				}
			}
		}
		if !dynamic {
			if sol.BarPhaseSlips != nil && *sol.BarPhaseSlips != 0 {
				errs = append(errs, "constant track must have bar_phase_slips == 0")
			}
			if len(res.Downbeats) > 0 {
				if len(res.Markers) != 2 {
					errs = append(errs, "constant 4/4 must have 2 markers")
				} else {
					if res.Markers[0].Beat != 0 || res.Markers[0].T != res.Downbeats[0] {
						errs = append(errs, "marker[0] must anchor downbeats[0] at beat 0")
					}
					if res.Markers[1].T != res.Beats[len(res.Beats)-1] {
						errs = append(errs, "marker[1] must anchor last beat")
					}
				}
			}
		} else if len(res.Markers) != 0 {
			errs = append(errs, "dynamic track must have empty markers")
		}
	}

	if len(sol.BarPhaseSegments) > 0 {
		segs := sol.BarPhaseSegments
		if sol.BarPhaseSlips != nil && len(segs) != *sol.BarPhaseSlips+1 {
			errs = append(errs, "len(bar_phase_segments) != bar_phase_slips + 1")
		}
		if segs[0].StartBeat != 0 || segs[len(segs)-1].EndBeat != len(res.Beats)-1 {
			errs = append(errs, "bar_phase_segments do not span [0, len(beats)-1]")
		}
		for i, s := range segs {
			if s.StartBeat < 0 || s.StartBeat > s.EndBeat || s.EndBeat >= len(res.Beats) {
				errs = append(errs, "segment bounds invalid")
				break
			}
			if sol.MeterHat != nil && (s.Phase < 0 || s.Phase >= *sol.MeterHat) {
				errs = append(errs, "segment phase out of range")
				break
			}
			if s.StartT != res.Beats[s.StartBeat] || s.EndT != res.Beats[s.EndBeat] {
				errs = append(errs, "segment timestamp mismatch")
				break
			}
			if i > 0 {
				if s.StartBeat != segs[i-1].EndBeat+1 {
					errs = append(errs, "segments not contiguous")
					break
				}
				if s.Phase == segs[i-1].Phase {
					errs = append(errs, "adjacent segments have same phase")
					break
				}
			}
		}
	}

	return errs
}
