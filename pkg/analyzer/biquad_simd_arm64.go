package analyzer

import "golang.org/x/sys/cpu"

var hasMonoPeakSIMD = cpu.ARM64.HasASIMD

//go:noescape
func monoPeakNEON(p *[4]float32, s *peakMonoState, samples []float32)

var hasBandPair64SIMD = cpu.ARM64.HasASIMD

// stats: low peak, high peak, low square sum, high square sum.
const hasOverview3BandVFP64 = false

//go:noescape
func wavePairASIMD(stats *[4]float32, first, second *bandPair64, samples []float32)

// stats: low square sum, high square sum, high absolute sum, padding.
//
//go:noescape
func overviewPairASIMD(stats *[4]float64, pair *bandPair64, samples []float32)

// stats: low square sum, mid square sum, high square sum, high absolute sum.
//
//go:noescape
func overviewAll3BandsASIMD(stats *[4]float64, pair *bandPair64, midHP, midLP *biquadFast, samples []float32)

// out holds [sl, sm, sh, ah] for nCells consecutive cellLen-sample cells.
//
//go:noescape
func overviewCellsASIMD(out *[4]float64, lhPair, midPair *bandPair64, samples *float32, cellLen, nCells int)

func overviewAll3BandsVFP64(*[4]float64, *biquadFast, *biquadFast, *biquadFast, *biquadFast, []float32) {
	panic("overviewAll3BandsVFP64 called on arm64")
}

func overviewCellsVFP64(*[4]float64, *biquadFast, *biquadFast, *biquadFast, *biquadFast, *float32, int, int) {
	panic("overviewCellsVFP64 called on arm64")
}

var hasDecimBiquadSIMD = cpu.ARM64.HasASIMD

//go:noescape
func decimBiquadASIMD(src, dst *float32, f1, f2 *biquadFast, n, fac int, decim *int) int

func decimBiquadSIMD(src, dst *float32, f1, f2 *biquadFast, n, fac int, decim *int) int {
	return decimBiquadASIMD(src, dst, f1, f2, n, fac, decim)
}
