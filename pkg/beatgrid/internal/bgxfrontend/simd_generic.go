//go:build !arm && !arm64

package bgxfrontend

import "math"

func dotF32Fast(a, b []float32) float32 {
	return dotF32Scalar(a, b)
}

func resampleDecim2SymFast(src, fHalf []float32, fCenter float32, dst []float32, nOut, half int) {
	resampleDecim2SymScalar(src, fHalf, fCenter, dst, nOut, half)
}

func magScaleF32Fast(re, im, dst []float32, scale float32, n int) {
	magScaleF32Scalar(re, im, dst, scale, n)
}

func onsetFluxFast(re, im, prevLog []float32, n int, initOnly bool) float32 {
	return onsetFluxScalar(re, im, prevLog, n, initOnly)
}

func fft32Radix4StageFast(re, im, stageW []float32, n, q int) bool {
	return false
}

func sumSqF32Fast(xs []float32) float64 {
	return sumSqF32Scalar(xs)
}

func log1pVecF32Fast(x []float32, n int) {
	log1pVecF32Scalar(x, n)
}

func unpackRealFast(zRe, zIm, rCos, rSin, outRe, outIm []float32, half int) int {
	return 0
}

func deinterleaveF32Fast(src, even, odd []float32, nPairs int) {
	deinterleaveF32Scalar(src, even, odd, nPairs)
}

func resampleDecim2SymSplitFast(even, odd, fEven, fOdd []float32, fCenter float32, dst []float32, nOut, half int) {
	resampleDecim2SymSplitScalar(even, odd, fEven, fOdd, fCenter, dst, nOut, half)
}

func resamplePolyBatchFast(buf, filtFlat, dst []float32, nOut, taps, up, qStep, rStep, p0 int) {
	resamplePolyBatchScalar(buf, filtFlat, dst, nOut, taps, up, qStep, rStep, p0)
}

// Keep unused math import satisfied if needed in other files.
var _ = math.Sqrt
