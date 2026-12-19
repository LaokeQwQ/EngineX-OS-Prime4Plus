#include "textflag.h"

// The ASIMD instructions match the scalar ARM64 FMA rounding.
TEXT ·monoPeakNEON(SB), NOSPLIT, $0-40
	MOVD p+0(FP), R0
	MOVD s+8(FP), R1
	MOVD samples_base+16(FP), R2
	MOVD samples_len+24(FP), R3
	WORD $0xb4000423 // cbz x3, 84 <.text+0x84>
	WORD $0xad400420 // ldp q0, q1, [x1]
	WORD $0xad410c22 // ldp q2, q3, [x1, #32]
	WORD $0xad421424 // ldp q4, q5, [x1, #64]
	WORD $0xad431c26 // ldp q6, q7, [x1, #96]
	WORD $0xad442428 // ldp q8, q9, [x1, #128]
	WORD $0xad452c2a // ldp q10, q11, [x1, #160]
	WORD $0x3dc0302c // ldr q12, [x1, #192]
	WORD $0x3dc0000d // ldr q13, [x0]
	WORD $0x4ddfc84f // ld1r {v15.4s}, [x2], #4
	WORD $0x4ea51cae // mov v14.16b, v5.16b
	WORD $0x4e2fcc0e // fmla v14.4s, v0.4s, v15.4s
	WORD $0x6e2fdc25 // fmul v5.4s, v1.4s, v15.4s
	WORD $0x4eaecc65 // fmls v5.4s, v3.4s, v14.4s
	WORD $0x4e26d4a5 // fadd v5.4s, v5.4s, v6.4s
	WORD $0x6e2fdc46 // fmul v6.4s, v2.4s, v15.4s
	WORD $0x4eaecc86 // fmls v6.4s, v4.4s, v14.4s
	WORD $0x4ea0f9cf // fabs v15.4s, v14.4s
	WORD $0x4e0c1fef // mov v15.s[1], wzr
	WORD $0x4e2ff5ad // fmax v13.4s, v13.4s, v15.4s
	WORD $0x4eab1d6f // mov v15.16b, v11.16b
	WORD $0x4e2eccef // fmla v15.4s, v7.4s, v14.4s
	WORD $0x4eac1d8b // mov v11.16b, v12.16b
	WORD $0x4eafcd2b // fmls v11.4s, v9.4s, v15.4s
	WORD $0x6e2edd0c // fmul v12.4s, v8.4s, v14.4s
	WORD $0x4eafcd4c // fmls v12.4s, v10.4s, v15.4s
	WORD $0x4ea0f9ef // fabs v15.4s, v15.4s
	WORD $0x4e2ff5ad // fmax v13.4s, v13.4s, v15.4s
	WORD $0xf1000463 // subs x3, x3, #0x1
	WORD $0x54fffd81 // b.ne 24 <.text+0x24> // b.any
	WORD $0xad029825 // stp q5, q6, [x1, #80]
	WORD $0xad05b02b // stp q11, q12, [x1, #176]
	WORD $0x3d80000d // str q13, [x0]
	RET

// Float64 low/high lanes; operation rounding mirrors Go/arm64's scalar FMA.
TEXT ·wavePairASIMD(SB), NOSPLIT, $0-48
	MOVD stats+0(FP), R0
	MOVD first+8(FP), R1
	MOVD second+16(FP), R2
	MOVD samples_base+24(FP), R3
	MOVD samples_len+32(FP), R4
	WORD $0xb4000484 // cbz	x4, 90 <wavePairASIMD+0x90>
	WORD $0xad400420 // ldp	q0, q1, [x1]
	WORD $0xad410c22 // ldp	q2, q3, [x1, #32]
	WORD $0xad421424 // ldp	q4, q5, [x1, #64]
	WORD $0x3dc01826 // ldr	q6, [x1, #96]
	WORD $0xad402047 // ldp	q7, q8, [x2]
	WORD $0xad412849 // ldp	q9, q10, [x2, #32]
	WORD $0xad42304b // ldp	q11, q12, [x2, #64]
	WORD $0x3dc0184d // ldr	q13, [x2, #96]
	WORD $0x6d405013 // ldp	d19, d20, [x0]
	WORD $0xbc40446e // ldr	s14, [x3], #4
	WORD $0x1e22c1ce // fcvt	d14, s14
	WORD $0x4e0805ce // dup	v14.2d, v14.d[0]
	WORD $0x4ea51caf // mov	v15.16b, v5.16b
	WORD $0x4e6ecc0f // fmla	v15.2d, v0.2d, v14.2d
	WORD $0x6e6edc25 // fmul	v5.2d, v1.2d, v14.2d
	WORD $0x4eefcc65 // fmls	v5.2d, v3.2d, v15.2d
	WORD $0x4e66d4a5 // fadd	v5.2d, v5.2d, v6.2d
	WORD $0x6e6edc46 // fmul	v6.2d, v2.2d, v14.2d
	WORD $0x4eefcc86 // fmls	v6.2d, v4.2d, v15.2d
	WORD $0x4eac1d90 // mov	v16.16b, v12.16b
	WORD $0x4e6fccf0 // fmla	v16.2d, v7.2d, v15.2d
	WORD $0x6e6fdd0c // fmul	v12.2d, v8.2d, v15.2d
	WORD $0x4ef0cd4c // fmls	v12.2d, v10.2d, v16.2d
	WORD $0x4e6dd58c // fadd	v12.2d, v12.2d, v13.2d
	WORD $0x6e6fdd2d // fmul	v13.2d, v9.2d, v15.2d
	WORD $0x4ef0cd6d // fmls	v13.2d, v11.2d, v16.2d
	WORD $0x0e616a11 // fcvtn	v17.2s, v16.2d
	WORD $0x0ea0fa32 // fabs	v18.2s, v17.2s
	WORD $0x0e32c673 // fmaxnm	v19.2s, v19.2s, v18.2s
	WORD $0x0e31ce34 // fmla	v20.2s, v17.2s, v17.2s
	WORD $0xf1000484 // subs	x4, x4, #0x1
	WORD $0x54fffd41 // b.ne	28 <wavePairASIMD+0x28>  // b.any
	WORD $0xad029825 // stp	q5, q6, [x1, #80]
	WORD $0xad02b44c // stp	q12, q13, [x2, #80]
	WORD $0x6d005013 // stp	d19, d20, [x0]
	RET

// Float64 low/high lanes; operation rounding mirrors Go/arm64's scalar FMA.
TEXT ·overviewPairASIMD(SB), NOSPLIT, $0-40
	MOVD stats+0(FP), R0
	MOVD pair+8(FP), R1
	MOVD samples_base+16(FP), R2
	MOVD samples_len+24(FP), R3
	WORD $0xb4000343 // cbz	x3, fc <overviewPairASIMD+0x68>
	WORD $0xad400420 // ldp	q0, q1, [x1]
	WORD $0xad410c22 // ldp	q2, q3, [x1, #32]
	WORD $0xad421424 // ldp	q4, q5, [x1, #64]
	WORD $0x3dc01826 // ldr	q6, [x1, #96]
	WORD $0x3dc00013 // ldr	q19, [x0]
	WORD $0xfd400814 // ldr	d20, [x0, #16]
	WORD $0xbc40444e // ldr	s14, [x2], #4
	WORD $0x1e22c1ce // fcvt	d14, s14
	WORD $0x4e0805ce // dup	v14.2d, v14.d[0]
	WORD $0x4ea51caf // mov	v15.16b, v5.16b
	WORD $0x4e6ecc0f // fmla	v15.2d, v0.2d, v14.2d
	WORD $0x6e6edc25 // fmul	v5.2d, v1.2d, v14.2d
	WORD $0x4eefcc65 // fmls	v5.2d, v3.2d, v15.2d
	WORD $0x4e66d4a5 // fadd	v5.2d, v5.2d, v6.2d
	WORD $0x6e6edc46 // fmul	v6.2d, v2.2d, v14.2d
	WORD $0x4eefcc86 // fmls	v6.2d, v4.2d, v15.2d
	WORD $0x4e6fcdf3 // fmla	v19.2d, v15.2d, v15.2d
	WORD $0x5e1805f2 // mov	d18, v15.d[1]
	WORD $0x1e60c252 // fabs	d18, d18
	WORD $0x1e722a94 // fadd	d20, d20, d18
	WORD $0xf1000463 // subs	x3, x3, #0x1
	WORD $0x54fffe21 // b.ne	b0 <overviewPairASIMD+0x1c>  // b.any
	WORD $0xad029825 // stp	q5, q6, [x1, #80]
	WORD $0x3d800013 // str	q19, [x0]
	WORD $0xfd000814 // str	d20, [x0, #16]
	RET

// Single-pass bit-exact 3-band float64 overview (ASIMD pair for low/high + pinned scalar FMA DF2T for midHP/midLP).
TEXT ·overviewAll3BandsASIMD(SB), NOSPLIT, $0-56
	MOVD	stats+0(FP), R0
	MOVD	pair+8(FP), R1
	MOVD	midHP+16(FP), R2
	MOVD	midLP+24(FP), R3
	MOVD	samples_base+32(FP), R4
	MOVD	samples_len+40(FP), R5
	CBZ	R5, ov64_done

	// pair: v0..v6
	WORD	$0xad400420 // ldp q0, q1, [x1]
	WORD	$0xad410c22 // ldp q2, q3, [x1, #32]
	WORD	$0xad421424 // ldp q4, q5, [x1, #64]
	WORD	$0x3dc01826 // ldr q6, [x1, #96]

	// midHP: d7..d13
	WORD	$0x6d402047 // ldp d7, d8, [x2]
	WORD	$0x6d412849 // ldp d9, d10, [x2, #16]
	WORD	$0x6d42304b // ldp d11, d12, [x2, #32]
	WORD	$0xfd40184d // ldr d13, [x2, #48]

	// midLP: d21..d27
	WORD	$0x6d405875 // ldp d21, d22, [x3]
	WORD	$0x6d416077 // ldp d23, d24, [x3, #16]
	WORD	$0x6d426879 // ldp d25, d26, [x3, #32]
	WORD	$0xfd40187b // ldr d27, [x3, #48]

	// stats = [sl, sm, sh, ah] -> v19={sl, sh}, d17=sm, d20=ah
	WORD	$0xfd400013 // ldr d19, [x0]
	WORD	$0x91004009 // add x9, x0, #16
	WORD	$0x4d408533 // ld1 {v19.d}[1], [x9]
	WORD	$0xfd400411 // ldr d17, [x0, #8]
	WORD	$0xfd400c14 // ldr d20, [x0, #24]

ov64_loop:
	WORD	$0xbc40448e // ldr s14, [x4], #4
	WORD	$0x1e22c1ce // fcvt d14, s14
	WORD	$0x4e0805ce // dup v14.2d, v14.d[0]

	// low + high vector step
	WORD	$0x4ea51caf // mov v15.16b, v5.16b
	WORD	$0x4e6ecc0f // fmla v15.2d, v0.2d, v14.2d
	WORD	$0x6e6edc25 // fmul v5.2d, v1.2d, v14.2d
	WORD	$0x4eefcc65 // fmls v5.2d, v3.2d, v15.2d
	WORD	$0x4e66d4a5 // fadd v5.2d, v5.2d, v6.2d
	WORD	$0x6e6edc46 // fmul v6.2d, v2.2d, v14.2d
	WORD	$0x4eefcc86 // fmls v6.2d, v4.2d, v15.2d
	WORD	$0x4e6fcdf3 // fmla v19.2d, v15.2d, v15.2d
	WORD	$0x5e1805f2 // mov d18, v15.d[1]
	WORD	$0x1e60c252 // fabs d18, d18
	WORD	$0x1e722a94 // fadd d20, d20, d18

	// midHP scalar FMA step -> d16
	WORD	$0x1f4e30f0 // fmadd d16, d7, d14, d12
	WORD	$0x1e6809d2 // fmul d18, d14, d8
	WORD	$0x1f50c952 // fmsub d18, d10, d16, d18
	WORD	$0x1e6d2a4c // fadd d12, d18, d13
	WORD	$0x1e6909cd // fmul d13, d14, d9
	WORD	$0x1f50b56d // fmsub d13, d11, d16, d13

	// midLP scalar FMA step -> d28, sm in d17
	WORD	$0x1f506abc // fmadd d28, d21, d16, d26
	WORD	$0x1e760a1d // fmul d29, d16, d22
	WORD	$0x1f5cf71d // fmsub d29, d24, d28, d29
	WORD	$0x1e7b2bba // fadd d26, d29, d27
	WORD	$0x1e770a1b // fmul d27, d16, d23
	WORD	$0x1f5cef3b // fmsub d27, d25, d28, d27
	WORD	$0x1f5c4791 // fmadd d17, d28, d28, d17

	SUBS	$1, R5
	BNE	ov64_loop

	WORD	$0xad029825 // stp q5, q6, [x1, #80]
	WORD	$0xfd00144c // str d12, [x2, #40]
	WORD	$0xfd00184d // str d13, [x2, #48]
	WORD	$0xfd00147a // str d26, [x3, #40]
	WORD	$0xfd00187b // str d27, [x3, #48]
	WORD	$0xfd000013 // str d19, [x0]
	WORD	$0x4d008533 // st1 {v19.d}[1], [x9]
	WORD	$0xfd000411 // str d17, [x0, #8]
	WORD	$0xfd000c14 // str d20, [x0, #24]

ov64_done:
	RET

// Multi-cell 3-band float64 overview (ASIMD 2-pair skewed pipeline for lhPair + midPair).
// Loads coeffs/states once per batch and flushes [sl, sm, sh, ah] per cellLen cell.
TEXT ·overviewCellsASIMD(SB), NOSPLIT, $0-48
	MOVD	out+0(FP), R0
	MOVD	lhPair+8(FP), R1
	MOVD	midPair+16(FP), R2
	MOVD	samples+24(FP), R3
	MOVD	cellLen+32(FP), R4
	MOVD	nCells+40(FP), R5
	CMP	$0, R4
	BLE	ovcells_done
	CMP	$0, R5
	BLE	ovcells_done

	// lhPair: v0..v6
	WORD	$0xad400420 // ldp q0, q1, [x1]
	WORD	$0xad410c22 // ldp q2, q3, [x1, #32]
	WORD	$0xad421424 // ldp q4, q5, [x1, #64]
	WORD	$0x3dc01826 // ldr q6, [x1, #96]

	// midPair: v7..v13 (lane 0 = midHP, lane 1 = midLP)
	WORD	$0xad402047 // ldp q7, q8, [x2]
	WORD	$0xad412849 // ldp q9, q10, [x2, #32]
	WORD	$0xad42304b // ldp q11, q12, [x2, #64]
	WORD	$0x3dc0184d // ldr q13, [x2, #96]

ovcells_outer:
	WORD	$0x6f00e413 // movi v19.2d, #0  ({sl, sh})
	WORD	$0x9e6703f4 // fmov d20, xzr    (ah)
	WORD	$0x9e6703f5 // fmov d21, xzr    (sm)

	// t = 0: lhPair step + scalar midHP prologue
	WORD	$0xbc40446e // ldr s14, [x3], #4
	WORD	$0x1e22c1ce // fcvt d14, s14
	WORD	$0x4e0805ce // dup v14.2d, v14.d[0]

	WORD	$0x4ea51caf // mov v15.16b, v5.16b
	WORD	$0x4e6ecc0f // fmla v15.2d, v0.2d, v14.2d
	WORD	$0x6e6edc25 // fmul v5.2d, v1.2d, v14.2d
	WORD	$0x4eefcc65 // fmls v5.2d, v3.2d, v15.2d
	WORD	$0x4e66d4a5 // fadd v5.2d, v5.2d, v6.2d
	WORD	$0x6e6edc46 // fmul v6.2d, v2.2d, v14.2d
	WORD	$0x4eefcc86 // fmls v6.2d, v4.2d, v15.2d
	WORD	$0x4e6fcdf3 // fmla v19.2d, v15.2d, v15.2d
	WORD	$0x5e1805f2 // mov d18, v15.d[1]
	WORD	$0x1e60c252 // fabs d18, d18
	WORD	$0x1e722a94 // fadd d20, d20, d18

	// Preserve v12/v13 lane 1 (midLP state) across scalar d12/d13 midHP step.
	WORD	$0x4eac1d96 // mov v22.16b, v12.16b
	WORD	$0x4ead1db7 // mov v23.16b, v13.16b
	WORD	$0x1f4e30f1 // fmadd d17, d7, d14, d12
	WORD	$0x1e6809d8 // fmul d24, d14, d8
	WORD	$0x1f51e158 // fmsub d24, d10, d17, d24
	WORD	$0x1e6d2b0c // fadd d12, d24, d13
	WORD	$0x1e6909cd // fmul d13, d14, d9
	WORD	$0x1f51b56d // fmsub d13, d11, d17, d13
	WORD	$0x6e1846cc // mov v12.d[1], v22.d[1]
	WORD	$0x6e1846ed // mov v13.d[1], v23.d[1]

	SUB	$1, R4, R6
	CBZ	R6, ovcells_epilogue

ovcells_inner:
	WORD	$0xbc40446e // ldr s14, [x3], #4
	WORD	$0x1e22c1ce // fcvt d14, s14
	WORD	$0x4e0805ce // dup v14.2d, v14.d[0]

	// lhPair vector step
	WORD	$0x4ea51caf // mov v15.16b, v5.16b
	WORD	$0x4e6ecc0f // fmla v15.2d, v0.2d, v14.2d
	WORD	$0x6e6edc25 // fmul v5.2d, v1.2d, v14.2d
	WORD	$0x4eefcc65 // fmls v5.2d, v3.2d, v15.2d
	WORD	$0x4e66d4a5 // fadd v5.2d, v5.2d, v6.2d
	WORD	$0x6e6edc46 // fmul v6.2d, v2.2d, v14.2d
	WORD	$0x4eefcc86 // fmls v6.2d, v4.2d, v15.2d
	WORD	$0x4e6fcdf3 // fmla v19.2d, v15.2d, v15.2d
	WORD	$0x5e1805f2 // mov d18, v15.d[1]
	WORD	$0x1e60c252 // fabs d18, d18
	WORD	$0x1e722a94 // fadd d20, d20, d18

	// Skewed midPair: lane 0 computes midHP(x[t]), lane 1 computes midLP(y_hp[t-1])
	WORD	$0x1e6041d0 // fmov d16, d14
	WORD	$0x6e180630 // mov v16.d[1], v17.d[0]
	WORD	$0x4eac1d91 // mov v17.16b, v12.16b
	WORD	$0x4e70ccf1 // fmla v17.2d, v7.2d, v16.2d
	WORD	$0x6e70dd0c // fmul v12.2d, v8.2d, v16.2d
	WORD	$0x4ef1cd4c // fmls v12.2d, v10.2d, v17.2d
	WORD	$0x4e6dd58c // fadd v12.2d, v12.2d, v13.2d
	WORD	$0x6e70dd2d // fmul v13.2d, v9.2d, v16.2d
	WORD	$0x4ef1cd6d // fmls v13.2d, v11.2d, v17.2d
	WORD	$0x5e180638 // mov d24, v17.d[1]
	WORD	$0x1f585715 // fmadd d21, d24, d24, d21

	SUBS	$1, R6
	BNE	ovcells_inner

ovcells_epilogue:
	// Flush midLP(y_hp[L-1]) while keeping midHP state from t=L-1 intact.
	WORD	$0x4eac1d96 // mov v22.16b, v12.16b
	WORD	$0x4ead1db7 // mov v23.16b, v13.16b
	WORD	$0x6f00e410 // movi v16.2d, #0
	WORD	$0x6e180630 // mov v16.d[1], v17.d[0]
	WORD	$0x4eac1d91 // mov v17.16b, v12.16b
	WORD	$0x4e70ccf1 // fmla v17.2d, v7.2d, v16.2d
	WORD	$0x6e70dd0c // fmul v12.2d, v8.2d, v16.2d
	WORD	$0x4ef1cd4c // fmls v12.2d, v10.2d, v17.2d
	WORD	$0x4e6dd58c // fadd v12.2d, v12.2d, v13.2d
	WORD	$0x6e70dd2d // fmul v13.2d, v9.2d, v16.2d
	WORD	$0x4ef1cd6d // fmls v13.2d, v11.2d, v17.2d
	WORD	$0x6e0806cc // mov v12.d[0], v22.d[0]
	WORD	$0x6e0806ed // mov v13.d[0], v23.d[0]
	WORD	$0x5e180638 // mov d24, v17.d[1]
	WORD	$0x1f585715 // fmadd d21, d24, d24, d21

	// Store [sl, sm, sh, ah] and advance out pointer by 32 bytes.
	WORD	$0x6d005413 // stp d19, d21, [x0]
	WORD	$0x91004009 // add x9, x0, #16
	WORD	$0x4d008533 // st1 {v19.d}[1], [x9]
	WORD	$0xfd000c14 // str d20, [x0, #24]
	WORD	$0x91008000 // add x0, x0, #32

	SUBS	$1, R5
	BNE	ovcells_outer

	WORD	$0xad029825 // stp q5, q6, [x1, #80]
	WORD	$0xad02b44c // stp q12, q13, [x2, #80]

ovcells_done:
	RET

// Bit-exact cascaded float64 biquad decimation (f1 -> f2) matching Go/arm64 scalar FMA.
TEXT ·decimBiquadASIMD(SB), NOSPLIT, $0-64
	MOVD	src+0(FP), R0
	MOVD	dst+8(FP), R1
	MOVD	f1+16(FP), R2
	MOVD	f2+24(FP), R3
	MOVD	n+32(FP), R4
	MOVD	fac+40(FP), R5
	MOVD	decim+48(FP), R6
	MOVD	$0, R8
	CMP	$0, R4
	BLE	decim64_ret

	MOVD	(R6), R7

	// f1: d4..d10 = b0, b1, b2, a1, a2, z1, z2
	WORD	$0x6d401444 // ldp d4, d5, [x2]
	WORD	$0x6d411c46 // ldp d6, d7, [x2, #16]
	WORD	$0x6d422448 // ldp d8, d9, [x2, #32]
	WORD	$0xfd40184a // ldr d10, [x2, #48]

	// f2: d11..d17 = b0, b1, b2, a1, a2, z1, z2
	WORD	$0x6d40306b // ldp d11, d12, [x3]
	WORD	$0x6d41386d // ldp d13, d14, [x3, #16]
	WORD	$0x6d42406f // ldp d15, d16, [x3, #32]
	WORD	$0xfd401871 // ldr d17, [x3, #48]

decim64_loop:
	WORD	$0xbc404400 // ldr s0, [x0], #4
	WORD	$0x1e22c000 // fcvt d0, s0

	// f1 step -> d1
	WORD	$0x1f402481 // fmadd d1, d4, d0, d9
	WORD	$0x1e650802 // fmul d2, d0, d5
	WORD	$0x1f4188e2 // fmsub d2, d7, d1, d2
	WORD	$0x1e6a2849 // fadd d9, d2, d10
	WORD	$0x1e66080a // fmul d10, d0, d6
	WORD	$0x1f41a90a // fmsub d10, d8, d1, d10

	// f2 step (in=d1) -> d3
	WORD	$0x1f414163 // fmadd d3, d11, d1, d16
	WORD	$0x1e6c0822 // fmul d2, d1, d12
	WORD	$0x1f4389c2 // fmsub d2, d14, d3, d2
	WORD	$0x1e712850 // fadd d16, d2, d17
	WORD	$0x1e6d0831 // fmul d17, d1, d13
	WORD	$0x1f43c5f1 // fmsub d17, d15, d3, d17

	CBNZ	R7, decim64_skip
	WORD	$0x1e624063 // fcvt s3, d3
	WORD	$0xbc004423 // str s3, [x1], #4
	ADD	$1, R8
	MOVD	R5, R7

decim64_skip:
	SUB	$1, R7
	SUBS	$1, R4
	BNE	decim64_loop

	WORD	$0x6d02a849 // stp d9, d10, [x2, #40]
	WORD	$0x6d02c470 // stp d16, d17, [x3, #40]
	MOVD	R7, (R6)

decim64_ret:
	MOVD	R8, ret+56(FP)
	RET

