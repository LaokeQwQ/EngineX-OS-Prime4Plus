//go:build arm64

#include "textflag.h"

// func decodeWAVStereo16NEON64(src *byte, dst *float32, frames int)
// Requires frames > 0 and frames % 4 == 0.
TEXT ·decodeWAVStereo16NEON64(SB), NOSPLIT, $0-24
	MOVD	src+0(FP), R0
	MOVD	dst+8(FP), R1
	MOVD	frames+16(FP), R2

	// float32(0.5 / 32768.0) = float32(1.0 / 65536.0) = 0x37800000
	MOVD	$0x37800000, R3
	VDUP	R3, V15.S4

wav16_64_loop:
	WORD	$0x0cdf8400 // ld2 {v0.4h-v1.4h}, [x0], #16
	WORD	$0x0e610002 // saddl v2.4s, v0.4h, v1.4h
	WORD	$0x4e21d842 // scvtf v2.4s, v2.4s
	WORD	$0x6e2fdc42 // fmul v2.4s, v2.4s, v15.4s
	VST1.P	[V2.S4], 16(R1)
	SUBS	$4, R2
	BGT	wav16_64_loop
	RET

// func scrubF32MonoNEON64(src *byte, dst *float32, frames int)
// Requires frames > 0 and frames % 4 == 0. Zeroes NaN/Inf (exp == 0xff).
TEXT ·scrubF32MonoNEON64(SB), NOSPLIT, $0-24
	MOVD	src+0(FP), R0
	MOVD	dst+8(FP), R1
	MOVD	frames+16(FP), R2

	MOVD	$0x7f800000, R3
	VDUP	R3, V14.S4

scrubm64_loop:
	VLD1.P	16(R0), [V0.S4]
	WORD	$0x4e2e1c02 // and v2.16b, v0.16b, v14.16b
	WORD	$0x6eae8c42 // cmeq v2.4s, v2.4s, v14.4s
	WORD	$0x4e621c00 // bic v0.16b, v0.16b, v2.16b
	VST1.P	[V0.S4], 16(R1)
	SUBS	$4, R2
	BGT	scrubm64_loop
	RET

// func scrubF32StereoNEON64(src *byte, left, right *float32, frames int)
// Requires frames > 0 and frames % 4 == 0. De-interleaves and zeroes NaN/Inf.
TEXT ·scrubF32StereoNEON64(SB), NOSPLIT, $0-32
	MOVD	src+0(FP), R0
	MOVD	left+8(FP), R1
	MOVD	right+16(FP), R2
	MOVD	frames+24(FP), R3

	MOVD	$0x7f800000, R4
	VDUP	R4, V14.S4

scrubs64_loop:
	WORD	$0x4cdf8800 // ld2 {v0.4s-v1.4s}, [x0], #32
	WORD	$0x4e2e1c02 // and v2.16b, v0.16b, v14.16b
	WORD	$0x6eae8c42 // cmeq v2.4s, v2.4s, v14.4s
	WORD	$0x4e621c00 // bic v0.16b, v0.16b, v2.16b
	WORD	$0x4e2e1c23 // and v3.16b, v1.16b, v14.16b
	WORD	$0x6eae8c63 // cmeq v3.4s, v3.4s, v14.4s
	WORD	$0x4e631c21 // bic v1.16b, v1.16b, v3.16b
	VST1.P	[V0.S4], 16(R1)
	VST1.P	[V1.S4], 16(R2)
	SUBS	$4, R3
	BGT	scrubs64_loop
	RET

// func sumSqF32NEON64(p *float32, n int) float64
// Accumulates float64(v)*float64(v) in 2D lanes via fcvtl/fcvtl2 + fmla.2d.
TEXT ·sumSqF32NEON64(SB), NOSPLIT, $0-24
	MOVD	p+0(FP), R0
	MOVD	n+8(FP), R1

	VEOR	V8.B16, V8.B16, V8.B16
	VEOR	V9.B16, V9.B16, V9.B16

	CMP	$4, R1
	BLT	ssqan64_reduce

ssqan64_4_loop:
	VLD1.P	16(R0), [V0.S4]
	WORD	$0x0e617802 // fcvtl v2.2d, v0.2s
	WORD	$0x4e617803 // fcvtl2 v3.2d, v0.4s
	WORD	$0x4e62cc48 // fmla v8.2d, v2.2d, v2.2d
	WORD	$0x4e63cc69 // fmla v9.2d, v3.2d, v3.2d
	SUB	$4, R1
	CMP	$4, R1
	BGE	ssqan64_4_loop

ssqan64_reduce:
	WORD	$0x7e70d900 // faddp d0, v8.2d
	WORD	$0x7e70d921 // faddp d1, v9.2d
	FADDD	F1, F0, F0

	CBZ	R1, ssqan64_done

ssqan64_1_loop:
	FMOVS.P	4(R0), F1
	FCVTSD	F1, F1
	FMULD	F1, F1, F1
	FADDD	F1, F0, F0
	SUBS	$1, R1
	BNE	ssqan64_1_loop

ssqan64_done:
	FMOVD	F0, ret+16(FP)
	RET
