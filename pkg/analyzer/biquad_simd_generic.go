//go:build !arm && !arm64

package analyzer

const hasMonoPeakSIMD = false

func monoPeakNEON(p *[4]float32, s *peakMonoState, samples []float32) {
	monoPeakScalar(p, s, samples)
}

// 32-bit NEON has no float64 lanes. Use the unchanged scalar analysis path.
const hasBandPair64SIMD = false

const hasOverview3BandVFP64 = false

func wavePairASIMD(*[4]float32, *bandPair64, *bandPair64, []float32) {
	panic("wavePairASIMD called without float64 ASIMD")
}

func overviewPairASIMD(*[4]float64, *bandPair64, []float32) {
	panic("overviewPairASIMD called without float64 ASIMD")
}

func overviewAll3BandsASIMD(*[4]float64, *bandPair64, *biquadFast, *biquadFast, []float32) {
	panic("overviewAll3BandsASIMD called without float64 ASIMD")
}

func overviewCellsASIMD(*[4]float64, *bandPair64, *bandPair64, *float32, int, int) {
	panic("overviewCellsASIMD called without float64 ASIMD")
}

func overviewAll3BandsVFP64(*[4]float64, *biquadFast, *biquadFast, *biquadFast, *biquadFast, []float32) {
	panic("overviewAll3BandsVFP64 called without VFP64")
}

func overviewCellsVFP64(*[4]float64, *biquadFast, *biquadFast, *biquadFast, *biquadFast, *float32, int, int) {
	panic("overviewCellsVFP64 called without VFP64")
}

const hasDecimBiquadSIMD = false

func decimBiquadSIMD(*float32, *float32, *biquadFast, *biquadFast, int, int, *int) int {
	panic("decimBiquadSIMD called without SIMD")
}
