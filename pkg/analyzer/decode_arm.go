//go:build arm

package analyzer

import "golang.org/x/sys/cpu"

var hasNEON = cpu.ARM.HasNEON

//go:noescape
func decodeWAVStereo16NEON(src *byte, dst *float32, frames int)

//go:noescape
func scrubF32MonoNEON(src *byte, dst *float32, frames int)

//go:noescape
func scrubF32StereoNEON(src *byte, left, right *float32, frames int)

func decodeStereo16Fast(raw []byte, dst []float32, frames int) {
	if hasNEON && frames >= 4 {
		_ = raw[frames*4-1]
		_ = dst[frames-1]
		n4 := frames &^ 3
		decodeWAVStereo16NEON(&raw[0], &dst[0], n4)
		if n4 < frames {
			decodeStereo16Scalar(raw[n4*4:], dst[n4:], frames-n4)
		}
		return
	}
	decodeStereo16Scalar(raw, dst, frames)
}

func scrubF32MonoFast(raw []byte, dst []float32, frames int) {
	if hasNEON && frames >= 4 {
		_ = raw[frames*4-1]
		_ = dst[frames-1]
		n4 := frames &^ 3
		scrubF32MonoNEON(&raw[0], &dst[0], n4)
		if n4 < frames {
			scrubF32MonoScalar(raw[n4*4:], dst[n4:], frames-n4)
		}
		return
	}
	scrubF32MonoScalar(raw, dst, frames)
}

func scrubF32StereoFast(raw []byte, left, right []float32, frames int) {
	if hasNEON && frames >= 4 {
		_ = raw[frames*8-1]
		_ = left[frames-1]
		_ = right[frames-1]
		n4 := frames &^ 3
		scrubF32StereoNEON(&raw[0], &left[0], &right[0], n4)
		if n4 < frames {
			scrubF32StereoScalar(raw[n4*8:], left[n4:], right[n4:], frames-n4)
		}
		return
	}
	scrubF32StereoScalar(raw, left, right, frames)
}

// sumSqF32Fast uses the 4-way unrolled float64 VFPv3 scalar loop on ARMv7 because
// float32 block accumulation in NEON introduces ~1e-7 rounding error that breaks the
// 1e-9 SkipWaveform==false loudness parity contract.
func sumSqF32Fast(xs []float32) float64 {
	return sumSqF32Scalar(xs)
}
