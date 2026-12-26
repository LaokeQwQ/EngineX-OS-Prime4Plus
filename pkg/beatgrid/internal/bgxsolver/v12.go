package bgxsolver

import "sort"

var candidateMeters = []int{2, 3, 4, 5, 6, 7}

type meterScore struct {
	contrast float64
	bestK    int
	means    []float64
}

func computeMeterScores(dv []float64) map[int]meterScore {
	out := make(map[int]meterScore, len(candidateMeters))
	for _, M := range candidateMeters {
		s := make([]float64, M)
		cnt := make([]int, M)
		for i, v := range dv {
			pos := i % M
			s[pos] += v
			cnt[pos]++
		}
		var sumMeans float64
		bestK := 0
		for k := 0; k < M; k++ {
			if cnt[k] > 0 {
				s[k] /= float64(cnt[k])
			}
			sumMeans += s[k]
			if k > 0 && s[k] > s[bestK] {
				bestK = k
			}
		}
		meanAll := sumMeans / float64(M)
		out[M] = meterScore{
			contrast: s[bestK] - meanAll,
			bestK:    bestK,
			means:    s,
		}
	}
	return out
}

// SolveV12 implements BeatGridX Global Grid Solver v1.2:
// v1.1 + frozen evidence-selection parameters + meter detection with bar-phase abstention.
func SolveV12(beat, down []float64, cfg Config, onsetEnv []float64, onsetFPS float64) Result {
	r := SolveV11(beat, down, cfg, onsetEnv, onsetFPS)
	if r.Error != nil || len(down) == 0 || len(r.Beats) == 0 {
		return r
	}

	dv := interpSlice(down, cfg.FPS, r.Beats)
	sc := computeMeterScores(dv)

	fam4 := sc[2].contrast
	if sc[4].contrast > fam4 {
		fam4 = sc[4].contrast
	}
	fam4 *= cfg.Prior4

	otherMeters := []int{3, 5, 6, 7}
	mBest := otherMeters[0]
	for _, M := range otherMeters[1:] {
		if sc[M].contrast > sc[mBest].contrast {
			mBest = M
		}
	}

	mScores := make(map[int]float64, len(candidateMeters))
	for _, M := range candidateMeters {
		mScores[M] = sc[M].contrast
	}
	r.Solver.MeterScores = mScores

	if sc[mBest].contrast > fam4 {
		k := sc[mBest].bestK
		abstain := true
		mh := mBest
		r.Solver.MeterHat = &mh
		r.Solver.BarAbstain = &abstain
		var dbM []float64
		for i, tv := range r.Beats {
			if i%mBest == k {
				dbM = append(dbM, tv)
			}
		}
		r.Solver.DownbeatsMeter = dbM
		r.Downbeats = []float64{}
		r.Markers = []Marker{}
	} else {
		s4 := sc[4].means
		k := sc[4].bestK
		srt := make([]float64, 4)
		copy(srt, s4)
		sort.Slice(srt, func(i, j int) bool { return srt[i] > srt[j] })
		margin := srt[0] - srt[1]
		denom := s4[k]
		if denom < 1e-9 {
			denom = 1e-9
		}
		halfRatio := s4[(k+2)%4] / denom
		abstain := false
		mh := 4
		r.Solver.MeterHat = &mh
		r.Solver.BarAbstain = &abstain
		r.Solver.BarMargin = &margin
		r.Solver.BarHalfBarRatio = &halfRatio
		var dbs []float64
		for i, tv := range r.Beats {
			if i%4 == k {
				dbs = append(dbs, tv)
			}
		}
		r.Downbeats = dbs
	}

	return r
}
