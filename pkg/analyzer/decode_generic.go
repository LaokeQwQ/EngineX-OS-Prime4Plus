//go:build !arm && !arm64

package analyzer

func decodeStereo16Fast(raw []byte, dst []float32, frames int) {
	decodeStereo16Scalar(raw, dst, frames)
}

func scrubF32MonoFast(raw []byte, dst []float32, frames int) {
	scrubF32MonoScalar(raw, dst, frames)
}

func scrubF32StereoFast(raw []byte, left, right []float32, frames int) {
	scrubF32StereoScalar(raw, left, right, frames)
}

func sumSqF32Fast(xs []float32) float64 {
	return sumSqF32Scalar(xs)
}
