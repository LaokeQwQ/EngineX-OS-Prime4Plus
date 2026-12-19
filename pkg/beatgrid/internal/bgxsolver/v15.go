package bgxsolver

import (
	"fmt"
	"math"
	"sort"
)

func errorResultV15(msg string) Result {
	return Result{
		BPM:       nil,
		Beats:     []float64{},
		Downbeats: []float64{},
		Markers:   []Marker{},
		Error:     &msg,
		Solver:    SolverInfo{Version: "v1.5"},
	}
}

func solveV0CoreV15(beat []float64, fps float64) Result {
	dur := float64(len(beat)) / fps
	smooth := convolveSame(beat, []float64{0.25, 0.5, 0.25})
	peaks, heights := subFramePeaks(beat, fps, 0.1)
	if len(peaks) < 8 {
		return errorResultV15("too few beat peaks")
	}
	cands := tempoCandidatesV13(beat, fps, 6)
	if len(cands) == 0 {
		return errorResultV15("no tempo candidate")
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
		score := fPeaks1To1(grid, strong, tol)
		cand := &candState{
			score:  score,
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
		return errorResultV15("no tempo candidate")
	}

	bpm := 60.0 / chosen.period
	tstat := 0.0
	if len(chosen.nfit) > 0 {
		tstat = t4Test(chosen.nfit, chosen.rfit, 8)
	}
	dynFlag := math.Abs(tstat) > 4.0
	return Result{
		BPM:       &bpm,
		Beats:     chosen.grid,
		Downbeats: []float64{},
		Markers:   []Marker{},
		Solver: SolverInfo{
			Version:     "v1.5",
			PhaseS:      chosen.phi,
			PeriodS:     chosen.period,
			PeakF:       chosen.score,
			T4TStat:     &tstat,
			DynamicFlag: &dynFlag,
		},
	}
}

// SolveV15 implements BeatGridX Global Grid Solver v1.5 with exact parity to solver/gridsolver_v15.py.
// Keeps v1.3's {0.5, 1.0, 2.0} octave candidates and spline/meter pipeline while replacing
// many-to-one fPeaks(0.07) with 1-to-1 fPeaks1To1(grid, strong, min(0.07, 0.15*P)).
func SolveV15(beat, down []float64, cfg Config, onsetEnv []float64, onsetFPS float64) Result {
	if math.IsNaN(cfg.FPS) || math.IsInf(cfg.FPS, 0) || cfg.FPS <= 0.0 {
		return errorResultV15("invalid fps")
	}
	if cfg.Meter < 2 {
		return errorResultV15("invalid meter")
	}
	if len(beat) == 0 {
		return errorResultV15("empty beat activation")
	}
	if !allFinite(beat) {
		return errorResultV15("non-finite beat activation")
	}
	if len(down) > 0 && !allFinite(down) {
		return errorResultV15("non-finite downbeat activation")
	}
	if len(onsetEnv) > 0 && !allFinite(onsetEnv) {
		return errorResultV15("non-finite onset_env")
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
	base := solveV0CoreV15(beat, cfg.FPS)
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
			return errorResultV15("mm monotonicity violated")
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
			return errorResultV15("no tempo candidate")
		}
		for i := 1; i < len(tKeep); i++ {
			if !(tKeep[i] > tKeep[i-1]) {
				return errorResultV15("non-monotone grid")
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

// ValidateV15Contract checks every schema & abstention invariant on Solver v1.5 output.
func ValidateV15Contract(res Result, dur float64) []string {
	if res.Solver.Version != "v1.5" {
		return []string{fmt.Sprintf("expected solver.version='v1.5', got %q", res.Solver.Version)}
	}
	cp := res
	cp.Solver.Version = "v1.3"
	return ValidateV13Contract(cp, dur)
}
