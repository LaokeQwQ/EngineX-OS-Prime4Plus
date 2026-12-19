//go:build arm64

package analyzer

//go:noescape
func decodeWAVStereo16NEON64(src *byte, dst *float32, frames int)

//go:noescape
func scrubF32MonoNEON64(src *byte, dst *float32, frames int)

//go:noescape
func scrubF32StereoNEON64(src *byte, left, right *float32, frames int)

//go:noescape
func sumSqF32NEON64(p *float32, n int) float64

func decodeStereo16Fast(raw []byte, dst []float32, frames int) {
	if frames >= 4 {
		_ = raw[frames*4-1]
		_ = dst[frames-1]
		n4 := frames &^ 3
		decodeWAVStereo16NEON64(&raw[0], &dst[0], n4)
		if n4 < frames {
			decodeStereo16Scalar(raw[n4*4:], dst[n4:], frames-n4)
		}
		return
	}
	decodeStereo16Scalar(raw, dst, frames)
}

func scrubF32MonoFast(raw []byte, dst []float32, frames int) {
	if frames >= 4 {
		_ = raw[frames*4-1]
		_ = dst[frames-1]
		n4 := frames &^ 3
		scrubF32MonoNEON64(&raw[0], &dst[0], n4)
		if n4 < frames {
			scrubF32MonoScalar(raw[n4*4:], dst[n4:], frames-n4)
		}
		return
	}
	scrubF32MonoScalar(raw, dst, frames)
}

func scrubF32StereoFast(raw []byte, left, right []float32, frames int) {
	if frames >= 4 {
		_ = raw[frames*8-1]
		_ = left[frames-1]
		_ = right[frames-1]
		n4 := frames &^ 3
		scrubF32StereoNEON64(&raw[0], &left[0], &right[0], n4)
		if n4 < frames {
			scrubF32StereoScalar(raw[n4*8:], left[n4:], right[n4:], frames-n4)
		}
		return
	}
	scrubF32StereoScalar(raw, left, right, frames)
}

func sumSqF32Fast(xs []float32) float64 {
	if len(xs) >= 4 {
		return sumSqF32NEON64(&xs[0], len(xs))
	}
	return sumSqF32Scalar(xs)
}
