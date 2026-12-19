package analyzer

import (
	"encoding/binary"
	"math"
)

func decodeStereo16Scalar(raw []byte, dst []float32, frames int) {
	const scaleStereo16 = float32(0.5 / 32768.0)
	i := 0
	for ; i+3 < frames; i += 4 {
		off := i * 4
		b := raw[off : off+16]
		l0 := int32(int16(uint16(b[0]) | uint16(b[1])<<8))
		r0 := int32(int16(uint16(b[2]) | uint16(b[3])<<8))
		l1 := int32(int16(uint16(b[4]) | uint16(b[5])<<8))
		r1 := int32(int16(uint16(b[6]) | uint16(b[7])<<8))
		l2 := int32(int16(uint16(b[8]) | uint16(b[9])<<8))
		r2 := int32(int16(uint16(b[10]) | uint16(b[11])<<8))
		l3 := int32(int16(uint16(b[12]) | uint16(b[13])<<8))
		r3 := int32(int16(uint16(b[14]) | uint16(b[15])<<8))
		dst[i] = float32(l0+r0) * scaleStereo16
		dst[i+1] = float32(l1+r1) * scaleStereo16
		dst[i+2] = float32(l2+r2) * scaleStereo16
		dst[i+3] = float32(l3+r3) * scaleStereo16
	}
	for ; i < frames; i++ {
		off := i * 4
		l := int32(int16(uint16(raw[off]) | uint16(raw[off+1])<<8))
		r := int32(int16(uint16(raw[off+2]) | uint16(raw[off+3])<<8))
		dst[i] = float32(l+r) * scaleStereo16
	}
}

func scrubF32MonoScalar(raw []byte, dst []float32, frames int) {
	if frames <= 0 {
		return
	}
	_ = raw[frames*4-1]
	_ = dst[frames-1]
	for i := 0; i < frames; i++ {
		off := i * 4
		u := uint32(raw[off]) | uint32(raw[off+1])<<8 | uint32(raw[off+2])<<16 | uint32(raw[off+3])<<24
		if u&0x7f800000 == 0x7f800000 {
			u = 0
		}
		dst[i] = math.Float32frombits(u)
	}
}

func scrubF32StereoScalar(raw []byte, left, right []float32, frames int) {
	if frames <= 0 {
		return
	}
	_ = raw[frames*8-1]
	_ = left[frames-1]
	_ = right[frames-1]
	for i := 0; i < frames; i++ {
		off := i * 8
		ul := binary.LittleEndian.Uint32(raw[off : off+4])
		if ul&0x7f800000 == 0x7f800000 {
			ul = 0
		}
		ur := binary.LittleEndian.Uint32(raw[off+4 : off+8])
		if ur&0x7f800000 == 0x7f800000 {
			ur = 0
		}
		left[i] = math.Float32frombits(ul)
		right[i] = math.Float32frombits(ur)
	}
}

func sumSqF32Scalar(xs []float32) float64 {
	var s0, s1, s2, s3 float64
	i := 0
	n := len(xs)
	for ; i+3 < n; i += 4 {
		v0, v1, v2, v3 := float64(xs[i]), float64(xs[i+1]), float64(xs[i+2]), float64(xs[i+3])
		s0 += v0 * v0
		s1 += v1 * v1
		s2 += v2 * v2
		s3 += v3 * v3
	}
	sum := (s0 + s1) + (s2 + s3)
	for ; i < n; i++ {
		v := float64(xs[i])
		sum += v * v
	}
	return sum
}
