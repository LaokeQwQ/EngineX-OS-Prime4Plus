//go:build arm

#include "textflag.h"

// All ARMv7 NEON 32-bit WORD opcodes below were assembled and verified with
// arm-linux-gnueabihf-as (-march=armv7-a -mfpu=neon-vfpv4) + objdump.
// R10 (g) and R11 (linker temp) are never modified.

// func dotF32NEON(a, b *float32, n int) float32
TEXT ·dotF32NEON(SB), NOSPLIT, $0-16
	MOVW	a+0(FP), R0
	MOVW	b+4(FP), R1
	MOVW	n+8(FP), R2

	WORD	$0xf2c00050 // vmov.i32 q8, #0
	WORD	$0xf2c02050 // vmov.i32 q9, #0
	WORD	$0xf2c04050 // vmov.i32 q10, #0
	WORD	$0xf2c06050 // vmov.i32 q11, #0

	CMP	$16, R2
	BLT	dot4_check

dot16_loop:
	WORD	$0xf420028d // vld1.32 {d0-d3}, [r0]!
	WORD	$0xf421828d // vld1.32 {d8-d11}, [r1]!
	WORD	$0xf2400d58 // vmla.f32 q8, q0, q4
	WORD	$0xf2422d5a // vmla.f32 q9, q1, q5
	WORD	$0xf420428d // vld1.32 {d4-d7}, [r0]!
	WORD	$0xf421c28d // vld1.32 {d12-d15}, [r1]!
	WORD	$0xf2444d5c // vmla.f32 q10, q2, q6
	WORD	$0xf2466d5e // vmla.f32 q11, q3, q7
	SUB	$16, R2
	CMP	$16, R2
	BGE	dot16_loop

	WORD	$0xf2400de2 // vadd.f32 q8, q8, q9
	WORD	$0xf2444de6 // vadd.f32 q10, q10, q11
	WORD	$0xf2400de4 // vadd.f32 q8, q8, q10

dot4_check:
	CMP	$4, R2
	BLT	dot_reduce

dot4_loop:
	WORD	$0xf4200a8d // vld1.32 {d0-d1}, [r0]!
	WORD	$0xf4218a8d // vld1.32 {d8-d9}, [r1]!
	WORD	$0xf2400d58 // vmla.f32 q8, q0, q4
	SUB	$4, R2
	CMP	$4, R2
	BGE	dot4_loop

dot_reduce:
	WORD	$0xf2000da1 // vadd.f32 d0, d16, d17
	WORD	$0xf3000d00 // vpadd.f32 d0, d0, d0 (result in s0 = F0)

	CMP	$0, R2
	BLE	dot_done

dot1_loop:
	MOVF	(R0), F1
	ADD	$4, R0
	MOVF	(R1), F2
	ADD	$4, R1
	MULF	F2, F1
	ADDF	F1, F0
	SUB.S	$1, R2
	BNE	dot1_loop

dot_done:
	MOVF	F0, ret+12(FP)
	RET

// func resampleDecim2SymNEON(src, fHalf *float32, fCenter float32, dst *float32, nOut, half int)
// Requires nOut > 0, nOut % 4 == 0, half > 0.
TEXT ·resampleDecim2SymNEON(SB), NOSPLIT, $0-24
	MOVW	src+0(FP), R0
	MOVW	fHalf+4(FP), R1
	MOVW	fCenter+8(FP), R5
	MOVW	dst+12(FP), R2
	MOVW	nOut+16(FP), R3
	MOVW	half+20(FP), R4

	WORD	$0xeeae5b90 // vdup.32 q15, r5 (fCenter)
	MOVW	R4<<3, R12  // 2 * half * 4 bytes

res_outer:
	ADD	R4<<2, R0, R6
	WORD	$0xf426038f // vld2.32 {d0-d3}, [r6] -> q0 = 4 stride-2 center samples
	WORD	$0xf3400d7e // vmul.f32 q8, q0, q15
	WORD	$0xf2c02050 // vmov.i32 q9, #0

	MOVW	R0, R6
	ADD	R12, R0, R7
	MOVW	R1, R8
	MOVW	R4, R9

	CMP	$2, R9
	BLT	res_k_tail

res_k2_loop:
	WORD	$0xf428c78d // vld1.32 {d12}, [r8]! -> d12[0]=f[k], d12[1]=f[k+1]

	WORD	$0xf426038f // vld2.32 {d0-d3}, [r6]
	WORD	$0xf427438f // vld2.32 {d4-d7}, [r7]
	WORD	$0xf2000d44 // vadd.f32 q0, q0, q2
	WORD	$0xf3e0014c // vmla.f32 q8, q0, d12[0]
	ADD	$4, R6
	SUB	$4, R7

	WORD	$0xf426038f // vld2.32 {d0-d3}, [r6]
	WORD	$0xf427438f // vld2.32 {d4-d7}, [r7]
	WORD	$0xf2000d44 // vadd.f32 q0, q0, q2
	WORD	$0xf3e0216c // vmla.f32 q9, q0, d12[1]
	ADD	$4, R6
	SUB	$4, R7

	SUB	$2, R9
	CMP	$2, R9
	BGE	res_k2_loop

res_k_tail:
	CMP	$1, R9
	BLT	res_store
	WORD	$0xf4a8c80f // vld1.32 {d12[0]}, [r8]
	WORD	$0xf426038f // vld2.32 {d0-d3}, [r6]
	WORD	$0xf427438f // vld2.32 {d4-d7}, [r7]
	WORD	$0xf2000d44 // vadd.f32 q0, q0, q2
	WORD	$0xf3e0014c // vmla.f32 q8, q0, d12[0]

res_store:
	WORD	$0xf2400de2 // vadd.f32 q8, q8, q9
	WORD	$0xf4420a8d // vst1.32 {d16-d17}, [r2]!
	ADD	$32, R0     // advance src by 8 samples (4 stride-2 outputs)
	SUB.S	$4, R3
	BGT	res_outer
	RET

// func magScaleF32NEON(re, im, dst *float32, scale float32, n int)
// Requires n > 0, n % 4 == 0. Uses NEON rsqrt + 2 Newton-Raphson iterations.
TEXT ·magScaleF32NEON(SB), NOSPLIT, $0-20
	MOVW	re+0(FP), R0
	MOVW	im+4(FP), R1
	MOVW	dst+8(FP), R2
	MOVW	scale+12(FP), R4
	MOVW	n+16(FP), R3

	WORD	$0xeeae4b90 // vdup.32 q15, r4
	WORD	$0xf2c0c050 // vmov.i32 q14, #0

mag_loop:
	WORD	$0xf4200a8d // vld1.32 {d0-d1}, [r0]!
	WORD	$0xf4212a8d // vld1.32 {d2-d3}, [r1]!
	WORD	$0xf3000d50 // vmul.f32 q0, q0, q0
	WORD	$0xf2020d52 // vmla.f32 q0, q1, q1
	WORD	$0xf3206e6c // vcgt.f32 q3, q0, q14
	WORD	$0xf3bb25c0 // vrsqrte.f32 q1, q0
	WORD	$0xf3024d52 // vmul.f32 q2, q1, q1
	WORD	$0xf2204f54 // vrsqrts.f32 q2, q0, q2
	WORD	$0xf3022d54 // vmul.f32 q1, q1, q2
	WORD	$0xf3024d52 // vmul.f32 q2, q1, q1
	WORD	$0xf2204f54 // vrsqrts.f32 q2, q0, q2
	WORD	$0xf3022d54 // vmul.f32 q1, q1, q2
	WORD	$0xf3000d52 // vmul.f32 q0, q0, q1
	WORD	$0xf2000156 // vand q0, q0, q3
	WORD	$0xf3000d7e // vmul.f32 q0, q0, q15
	WORD	$0xf4020a8d // vst1.32 {d0-d1}, [r2]!
	SUB.S	$4, R3
	BGT	mag_loop
	RET

// func onsetFluxNEON(re, im, prevLog, coeffs *float32, n, initOnly int) float32
// Requires n > 0, n % 4 == 0.
TEXT ·onsetFluxNEON(SB), NOSPLIT, $0-28
	MOVW	re+0(FP), R0
	MOVW	im+4(FP), R1
	MOVW	prevLog+8(FP), R2
	MOVW	coeffs+12(FP), R4
	MOVW	n+16(FP), R3

	// Load constants into q8..q15 and polynomial coeffs into q4, q5
	MOVW	$0x42c80000, R5  // float32(100.0)
	MOVW	$0x3f800000, R6  // float32(1.0)
	MOVW	$0x004afb0d, R7  // 0x3f800000 - 0x3f3504f3
	MOVW	$127, R8
	MOVW	$0x007fffff, R9
	MOVW	$0x3f3504f3, R12
	WORD	$0xeea05b90 // vdup.32 q8, r5   (100.0)
	WORD	$0xeea26b90 // vdup.32 q9, r6   (1.0)
	WORD	$0xeea47b90 // vdup.32 q10, r7  (off)
	WORD	$0xeea68b90 // vdup.32 q11, r8  (127)
	WORD	$0xeea89b90 // vdup.32 q12, r9  (0x007fffff)
	WORD	$0xeeaacb90 // vdup.32 q13, r12 (0x3f3504f3)
	WORD	$0xf2c0c050 // vmov.i32 q14, #0 (0.0)
	WORD	$0xf2c0e050 // vmov.i32 q15, #0 (fluxAcc)
	WORD	$0xf424828f // vld1.32 {d8-d11}, [r4] -> q4, q5 = [c8..c2, ln2]

	MOVW	initOnly+20(FP), R5
	MOVW	$0x3a83126f, R6  // float32(1e-3)
	MOVW	$0x3f000000, R7  // float32(0.5)

onset_loop:
	WORD	$0xf4200a8d // vld1.32 {d0-d1}, [r0]! (re)
	WORD	$0xf4212a8d // vld1.32 {d2-d3}, [r1]! (im)
	WORD	$0xf3000d50 // vmul.f32 q0, q0, q0
	WORD	$0xf2020d52 // vmla.f32 q0, q1, q1
	WORD	$0xf3206e6c // vcgt.f32 q3, q0, q14
	WORD	$0xf3bb25c0 // vrsqrte.f32 q1, q0
	WORD	$0xf3024d52 // vmul.f32 q2, q1, q1
	WORD	$0xf2204f54 // vrsqrts.f32 q2, q0, q2
	WORD	$0xf3022d54 // vmul.f32 q1, q1, q2
	WORD	$0xf3024d52 // vmul.f32 q2, q1, q1
	WORD	$0xf2204f54 // vrsqrts.f32 q2, q0, q2
	WORD	$0xf3022d54 // vmul.f32 q1, q1, q2
	WORD	$0xf3000d52 // vmul.f32 q0, q0, q1
	WORD	$0xf2000156 // vand q0, q0, q3
	WORD	$0xf3000d70 // vmul.f32 q0, q0, q8  (x = 100 * mag)
	WORD	$0xf2002d62 // vadd.f32 q1, q0, q9  (y = 1 + x)
	WORD	$0xf2224864 // vadd.i32 q2, q1, q10 (b2 = y_u32 + off)
	WORD	$0xf3a96054 // vshr.u32 q3, q2, #23
	WORD	$0xf3266866 // vsub.i32 q3, q3, q11 (e)
	WORD	$0xf3bb6646 // vcvt.f32.s32 q3, q3  (float32(e))
	WORD	$0xf2044178 // vand q2, q2, q12
	WORD	$0xf224486a // vadd.i32 q2, q2, q13 (mBits)
	WORD	$0xf2244d62 // vsub.f32 q2, q2, q9  (f = m - 1.0)

	// Degree-8 Horner polynomial using q4, q5 = [c8, c7, c6, c5, c4, c3, c2, ln2]
	WORD	$0xf3b4cc48 // vdup.32 q6, d8[0]  (c8)
	WORD	$0xf3bcec48 // vdup.32 q7, d8[1]  (c7)
	WORD	$0xf20ced54 // vmla.f32 q7, q6, q2
	WORD	$0xf3b4cc49 // vdup.32 q6, d9[0]  (c6)
	WORD	$0xf20ecd54 // vmla.f32 q6, q7, q2
	WORD	$0xf3bcec49 // vdup.32 q7, d9[1]  (c5)
	WORD	$0xf20ced54 // vmla.f32 q7, q6, q2
	WORD	$0xf3b4cc4a // vdup.32 q6, d10[0] (c4)
	WORD	$0xf20ecd54 // vmla.f32 q6, q7, q2
	WORD	$0xf3bcec4a // vdup.32 q7, d10[1] (c3)
	WORD	$0xf20ced54 // vmla.f32 q7, q6, q2
	WORD	$0xf3b4cc4b // vdup.32 q6, d11[0] (c2)
	WORD	$0xf20ecd54 // vmla.f32 q6, q7, q2
	WORD	$0xf304ed54 // vmul.f32 q7, q2, q2 (f*f)
	WORD	$0xf20e4d5c // vmla.f32 q2, q7, q6 (f + f*f*p)
	WORD	$0xf3a6416b // vmla.f32 q2, q3, d11[1] (lv = e*ln2 + f + f*f*p)
	WORD	$0xeeac6b10 // vdup.32 q6, r6   (1e-3)
	WORD	$0xf32cce40 // vcgt.f32 q6, q6, q0 (x < 1e-3)
	WORD	$0xeeae7b10 // vdup.32 q7, r7   (0.5)
	WORD	$0xf22221f2 // vorr q1, q9, q9    (1.0)
	WORD	$0xf22e2d50 // vmls.f32 q1, q7, q0
	WORD	$0xf3002d52 // vmul.f32 q1, q0, q1
	WORD	$0xf312c154 // vbsl q6, q1, q2
	WORD	$0xf22c415c // vorr q2, q6, q6

	CMP	$0, R5
	BNE	onset_init_only

	WORD	$0xf4220a8f // vld1.32 {d0-d1}, [r2]  (prev)
	WORD	$0xf4024a8d // vst1.32 {d4-d5}, [r2]! (prevLog = lv)
	WORD	$0xf2240d40 // vsub.f32 q0, q2, q0    (diff)
	WORD	$0xf2000f6c // vmax.f32 q0, q0, q14   (max(diff, 0))
	WORD	$0xf24eedc0 // vadd.f32 q15, q15, q0  (fluxAcc += diff)
	SUB.S	$4, R3
	BGT	onset_loop
	B	onset_done

onset_init_only:
	WORD	$0xf4024a8d // vst1.32 {d4-d5}, [r2]! (prevLog = lv)
	SUB.S	$4, R3
	BGT	onset_loop

onset_done:
	WORD	$0xf20e0daf // vadd.f32 d0, d30, d31
	WORD	$0xf3000d00 // vpadd.f32 d0, d0, d0
	MOVF	F0, ret+24(FP)
	RET

// func fft32Radix4StageNEON(re, im, stageW *float32, nGroups, q int)
// Executes one complete radix-4 FFT stage (nGroups groups of 4*q complex elements)
// processing 4 complex butterflies simultaneously in ARMv7 NEON.
// Requires q >= 4, q % 4 == 0, nGroups > 0.
TEXT ·fft32Radix4StageNEON(SB), NOSPLIT, $0-20
	MOVW	re+0(FP), R0
	MOVW	im+4(FP), R4
	MOVW	nGroups+12(FP), R12
	MOVW	q+16(FP), R9
	MOVW	R9<<2, R9          // qBytes = q * 4

	ADD	R9, R0, R1         // re1
	ADD	R9, R1, R2         // re2
	ADD	R9, R2, R3         // re3
	ADD	R9, R4, R5         // im1
	ADD	R9, R5, R6         // im2
	ADD	R9, R6, R7         // im3

fft4_group:
	MOVW	stageW+8(FP), R8
	MOVW	q+16(FP), R9
	MOVW	R9>>2, R9          // j4 = q / 4

fft4_inner:
	// x1' = w1 * x1 -> q4 (r1), q5 (i1)
	WORD	$0xf428028d // vld1.32 {d0-d3}, [r8]!
	WORD	$0xf4214a8f // vld1.32 {d4-d5}, [r1]
	WORD	$0xf4256a8f // vld1.32 {d6-d7}, [r5]
	WORD	$0xf3008d54 // vmul.f32 q4, q0, q2
	WORD	$0xf2228d56 // vmls.f32 q4, q1, q3
	WORD	$0xf300ad56 // vmul.f32 q5, q0, q3
	WORD	$0xf202ad54 // vmla.f32 q5, q1, q2

	// x2' = w2 * x2 -> q6 (r2), q7 (i2)
	WORD	$0xf428028d // vld1.32 {d0-d3}, [r8]!
	WORD	$0xf4224a8f // vld1.32 {d4-d5}, [r2]
	WORD	$0xf4266a8f // vld1.32 {d6-d7}, [r6]
	WORD	$0xf300cd54 // vmul.f32 q6, q0, q2
	WORD	$0xf222cd56 // vmls.f32 q6, q1, q3
	WORD	$0xf300ed56 // vmul.f32 q7, q0, q3
	WORD	$0xf202ed54 // vmla.f32 q7, q1, q2

	// x3' = w3 * x3 -> q8 (r3), q9 (i3)
	WORD	$0xf428028d // vld1.32 {d0-d3}, [r8]!
	WORD	$0xf4234a8f // vld1.32 {d4-d5}, [r3]
	WORD	$0xf4276a8f // vld1.32 {d6-d7}, [r7]
	WORD	$0xf3400d54 // vmul.f32 q8, q0, q2
	WORD	$0xf2620d56 // vmls.f32 q8, q1, q3
	WORD	$0xf3402d56 // vmul.f32 q9, q0, q3
	WORD	$0xf2422d54 // vmla.f32 q9, q1, q2

	// Load x0 -> q0 (r0), q1 (i0)
	WORD	$0xf4200a8f // vld1.32 {d0-d1}, [r0]
	WORD	$0xf4242a8f // vld1.32 {d2-d3}, [r4]

	// Radix-4 butterfly
	WORD	$0xf2404d4c // vadd.f32 q10, q0, q6
	WORD	$0xf2606d4c // vsub.f32 q11, q0, q6
	WORD	$0xf2428d4e // vadd.f32 q12, q1, q7
	WORD	$0xf262ad4e // vsub.f32 q13, q1, q7
	WORD	$0xf248cd60 // vadd.f32 q14, q4, q8
	WORD	$0xf26aed62 // vsub.f32 q15, q5, q9
	WORD	$0xf20a4d62 // vadd.f32 q2, q5, q9
	WORD	$0xf2206dc8 // vsub.f32 q3, q8, q4

	// Store out0..out3 and post-increment all 8 pointers by 16 bytes
	WORD	$0xf2040dec // vadd.f32 q0, q10, q14
	WORD	$0xf2082dc4 // vadd.f32 q1, q12, q2
	WORD	$0xf4000a8d // vst1.32 {d0-d1}, [r0]!
	WORD	$0xf4042a8d // vst1.32 {d2-d3}, [r4]!

	WORD	$0xf2240dec // vsub.f32 q0, q10, q14
	WORD	$0xf2282dc4 // vsub.f32 q1, q12, q2
	WORD	$0xf4020a8d // vst1.32 {d0-d1}, [r2]!
	WORD	$0xf4062a8d // vst1.32 {d2-d3}, [r6]!

	WORD	$0xf2060dee // vadd.f32 q0, q11, q15
	WORD	$0xf20a2dc6 // vadd.f32 q1, q13, q3
	WORD	$0xf4010a8d // vst1.32 {d0-d1}, [r1]!
	WORD	$0xf4052a8d // vst1.32 {d2-d3}, [r5]!

	WORD	$0xf2260dee // vsub.f32 q0, q11, q15
	WORD	$0xf22a2dc6 // vsub.f32 q1, q13, q3
	WORD	$0xf4030a8d // vst1.32 {d0-d1}, [r3]!
	WORD	$0xf4072a8d // vst1.32 {d2-d3}, [r7]!

	SUB.S	$1, R9
	BGT	fft4_inner

	SUB.S	$1, R12
	BLE	fft4_done

	// Advance all 8 pointers by 3 * q * 4 bytes to the next radix-4 group
	MOVW	q+16(FP), R9
	ADD	R9<<1, R9, R9      // 3 * q
	MOVW	R9<<2, R9          // 3 * q * 4 bytes
	ADD	R9, R0
	ADD	R9, R1
	ADD	R9, R2
	ADD	R9, R3
	ADD	R9, R4
	ADD	R9, R5
	ADD	R9, R6
	ADD	R9, R7
	B	fft4_group

fft4_done:
	RET

// func sumSqBlockNEON(a *float32, n int) float32
TEXT ·sumSqBlockNEON(SB), NOSPLIT, $0-12
	MOVW	a+0(FP), R0
	MOVW	n+4(FP), R1

	WORD	$0xf2c00050 // vmov.i32 q8, #0
	WORD	$0xf2c02050 // vmov.i32 q9, #0
	WORD	$0xf2c04050 // vmov.i32 q10, #0
	WORD	$0xf2c06050 // vmov.i32 q11, #0

	CMP	$16, R1
	BLT	ssq_4_check

ssq_16_loop:
	WORD	$0xf420028d // vld1.32 {d0-d3}, [r0]!
	WORD	$0xf2400d50 // vmla.f32 q8, q0, q0
	WORD	$0xf2422d52 // vmla.f32 q9, q1, q1
	WORD	$0xf420428d // vld1.32 {d4-d7}, [r0]!
	WORD	$0xf2444d54 // vmla.f32 q10, q2, q2
	WORD	$0xf2466d56 // vmla.f32 q11, q3, q3
	SUB	$16, R1
	CMP	$16, R1
	BGE	ssq_16_loop

	WORD	$0xf2400de2 // vadd.f32 q8, q8, q9
	WORD	$0xf2444de6 // vadd.f32 q10, q10, q11
	WORD	$0xf2400de4 // vadd.f32 q8, q8, q10

ssq_4_check:
	CMP	$4, R1
	BLT	ssq_reduce

ssq_4_loop:
	WORD	$0xf4200a8d // vld1.32 {d0-d1}, [r0]!
	WORD	$0xf2400d50 // vmla.f32 q8, q0, q0
	SUB	$4, R1
	CMP	$4, R1
	BGE	ssq_4_loop

ssq_reduce:
	WORD	$0xf2000da1 // vadd.f32 d0, d16, d17
	WORD	$0xf3000d00 // vpadd.f32 d0, d0, d0 (result in s0 = F0)

	CMP	$0, R1
	BLE	ssq_done

ssq_1_loop:
	MOVF	(R0), F1
	ADD	$4, R0
	MULF	F1, F1
	ADDF	F1, F0
	SUB.S	$1, R1
	BGT	ssq_1_loop

ssq_done:
	MOVF	F0, ret+8(FP)
	RET

// func log1pVecF32NEON(x, coeffs *float32, n int)
// Requires n > 0, n % 4 == 0.
TEXT ·log1pVecF32NEON(SB), NOSPLIT, $0-12
	MOVW	x+0(FP), R0
	MOVW	coeffs+4(FP), R4
	MOVW	n+8(FP), R3

	MOVW	$0x3f800000, R6  // float32(1.0)
	MOVW	$0x004afb0d, R7  // 0x3f800000 - 0x3f3504f3
	MOVW	$127, R8
	MOVW	$0x007fffff, R9
	MOVW	$0x3f3504f3, R12
	WORD	$0xeea26b90 // vdup.32 q9, r6   (1.0)
	WORD	$0xeea47b90 // vdup.32 q10, r7  (off)
	WORD	$0xeea68b90 // vdup.32 q11, r8  (127)
	WORD	$0xeea89b90 // vdup.32 q12, r9  (0x007fffff)
	WORD	$0xeeaacb90 // vdup.32 q13, r12 (0x3f3504f3)
	WORD	$0xf2c0c050 // vmov.i32 q14, #0 (0.0)
	WORD	$0xf424828f // vld1.32 {d8-d11}, [r4] -> q4, q5 = [c8..c2, ln2]

	MOVW	$0x3a83126f, R6  // float32(1e-3)
	MOVW	$0x3f000000, R7  // float32(0.5)

log1p_loop:
	WORD	$0xf4200a8f // vld1.32 {d0-d1}, [r0]
	WORD	$0xf2000f6c // vmax.f32 q0, q0, q14 (clamp x >= 0)
	WORD	$0xf2002d62 // vadd.f32 q1, q0, q9  (y = 1 + x)
	WORD	$0xf2224864 // vadd.i32 q2, q1, q10
	WORD	$0xf3a96054 // vshr.u32 q3, q2, #23
	WORD	$0xf3266866 // vsub.i32 q3, q3, q11
	WORD	$0xf3bb6646 // vcvt.f32.s32 q3, q3
	WORD	$0xf2044178 // vand q2, q2, q12
	WORD	$0xf224486a // vadd.i32 q2, q2, q13
	WORD	$0xf2244d62 // vsub.f32 q2, q2, q9  (f)

	WORD	$0xf3b4cc48 // vdup.32 q6, d8[0]
	WORD	$0xf3bcec48 // vdup.32 q7, d8[1]
	WORD	$0xf20ced54 // vmla.f32 q7, q6, q2
	WORD	$0xf3b4cc49 // vdup.32 q6, d9[0]
	WORD	$0xf20ecd54 // vmla.f32 q6, q7, q2
	WORD	$0xf3bcec49 // vdup.32 q7, d9[1]
	WORD	$0xf20ced54 // vmla.f32 q7, q6, q2
	WORD	$0xf3b4cc4a // vdup.32 q6, d10[0]
	WORD	$0xf20ecd54 // vmla.f32 q6, q7, q2
	WORD	$0xf3bcec4a // vdup.32 q7, d10[1]
	WORD	$0xf20ced54 // vmla.f32 q7, q6, q2
	WORD	$0xf3b4cc4b // vdup.32 q6, d11[0]
	WORD	$0xf20ecd54 // vmla.f32 q6, q7, q2
	WORD	$0xf304ed54 // vmul.f32 q7, q2, q2
	WORD	$0xf20e4d5c // vmla.f32 q2, q7, q6
	WORD	$0xf3a6416b // vmla.f32 q2, q3, d11[1]

	WORD	$0xeeac6b10 // vdup.32 q6, r6   (1e-3)
	WORD	$0xf32cce40 // vcgt.f32 q6, q6, q0 (x < 1e-3)
	WORD	$0xeeae7b10 // vdup.32 q7, r7   (0.5)
	WORD	$0xf22221f2 // vorr q1, q9, q9
	WORD	$0xf22e2d50 // vmls.f32 q1, q7, q0
	WORD	$0xf3002d52 // vmul.f32 q1, q0, q1
	WORD	$0xf312c154 // vbsl q6, q1, q2
	WORD	$0xf22c415c // vorr q2, q6, q6
	WORD	$0xf4004a8d // vst1.32 {d4-d5}, [r0]!
	SUB.S	$4, R3
	BGT	log1p_loop
	RET

// func unpackRealNEON(zRe, zIm, rCos, rSin, outRe, outIm *float32, half, nSIMD int)
TEXT ·unpackRealNEON(SB), NOSPLIT, $0-32
	MOVW	$0x3f000000, R6  // +0.5
	MOVW	$0xbf000000, R7  // -0.5
	WORD	$0xeeae6b90 // vdup.32 q15, r6
	WORD	$0xeeac7b90 // vdup.32 q14, r7

	MOVW	half+24(FP), R12
	MOVW	R12<<2, R12
	SUB	$16, R12         // offM = (half - 4) * 4

	MOVW	zRe+0(FP), R0
	ADD	R12, R0, R6
	ADD	$4, R0
	MOVW	zIm+4(FP), R1
	ADD	R12, R1, R7
	ADD	$4, R1
	MOVW	rCos+8(FP), R2
	ADD	$4, R2
	MOVW	rSin+12(FP), R3
	ADD	$4, R3
	MOVW	outRe+16(FP), R4
	ADD	R12, R4, R8
	ADD	$4, R4
	MOVW	outIm+20(FP), R5
	ADD	R12, R5, R9
	ADD	$4, R5
	MOVW	nSIMD+28(FP), R12

unpack_loop:
	WORD	$0xf4200a8d // vld1.32 {d0-d1}, [r0]! (zrK)
	WORD	$0xf4212a8d // vld1.32 {d2-d3}, [r1]! (ziK)
	WORD	$0xf4264a8f // vld1.32 {d4-d5}, [r6]
	SUB	$16, R6
	WORD	$0xf4276a8f // vld1.32 {d6-d7}, [r7]
	SUB	$16, R7
	WORD	$0xf3b84044 // vrev64.32 q2, q2
	WORD	$0xf3b24005 // vswp d4, d5 (zrM)
	WORD	$0xf3b86046 // vrev64.32 q3, q3
	WORD	$0xf3b26007 // vswp d6, d7 (ziM)

	WORD	$0xf2008d44 // vadd.f32 q4, q0, q2
	WORD	$0xf3088d7e // vmul.f32 q4, q4, q15 (er)
	WORD	$0xf222ad46 // vsub.f32 q5, q1, q3
	WORD	$0xf30aad7e // vmul.f32 q5, q5, q15 (ei)
	WORD	$0xf202cd46 // vadd.f32 q6, q1, q3
	WORD	$0xf30ccd7e // vmul.f32 q6, q6, q15 (or)
	WORD	$0xf220ed44 // vsub.f32 q7, q0, q2
	WORD	$0xf30eed7c // vmul.f32 q7, q7, q14 (oi)

	WORD	$0xf4620a8d // vld1.32 {d16-d17}, [r2]! (wr)
	WORD	$0xf4632a8d // vld1.32 {d18-d19}, [r3]! (+rSin)
	WORD	$0xf3404ddc // vmul.f32 q10, q8, q6
	WORD	$0xf2424dde // vmla.f32 q10, q9, q7  (tr)
	WORD	$0xf3406dde // vmul.f32 q11, q8, q7
	WORD	$0xf2626ddc // vmls.f32 q11, q9, q6  (ti)

	WORD	$0xf2488d64 // vadd.f32 q12, q4, q10
	WORD	$0xf24aad66 // vadd.f32 q13, q5, q11
	WORD	$0xf4448a8d // vst1.32 {d24-d25}, [r4]!
	WORD	$0xf445aa8d // vst1.32 {d26-d27}, [r5]!

	WORD	$0xf2280d64 // vsub.f32 q0, q4, q10
	WORD	$0xf2262dca // vsub.f32 q1, q11, q5
	WORD	$0xf3b80040 // vrev64.32 q0, q0
	WORD	$0xf3b20001 // vswp d0, d1
	WORD	$0xf3b82042 // vrev64.32 q1, q1
	WORD	$0xf3b22003 // vswp d2, d3
	WORD	$0xf4080a8f // vst1.32 {d0-d1}, [r8]
	SUB	$16, R8
	WORD	$0xf4092a8f // vst1.32 {d2-d3}, [r9]
	SUB	$16, R9

	SUB.S	$4, R12
	BGT	unpack_loop
	RET

// func deinterleaveF32NEON(src, even, odd *float32, nPairs int)
TEXT ·deinterleaveF32NEON(SB), NOSPLIT, $0-16
	MOVW	src+0(FP), R0
	MOVW	even+4(FP), R1
	MOVW	odd+8(FP), R2
	MOVW	nPairs+12(FP), R3

	CMP	$8, R3
	BLT	deint_4_check

deint_8_loop:
	WORD	$0xf420038d // vld2.32 {d0-d3}, [r0]!
	WORD	$0xf4010a8d // vst1.32 {d0-d1}, [r1]!
	WORD	$0xf4022a8d // vst1.32 {d2-d3}, [r2]!
	WORD	$0xf420438d // vld2.32 {d4-d7}, [r0]!
	WORD	$0xf4014a8d // vst1.32 {d4-d5}, [r1]!
	WORD	$0xf4026a8d // vst1.32 {d6-d7}, [r2]!
	SUB	$8, R3
	CMP	$8, R3
	BGE	deint_8_loop

deint_4_check:
	CMP	$4, R3
	BLT	deint_1_check
	WORD	$0xf420038d // vld2.32 {d0-d3}, [r0]!
	WORD	$0xf4010a8d // vst1.32 {d0-d1}, [r1]!
	WORD	$0xf4022a8d // vst1.32 {d2-d3}, [r2]!
	SUB	$4, R3

deint_1_check:
	CMP	$0, R3
	BLE	deint_done

deint_1_loop:
	MOVF	(R0), F0
	ADD	$4, R0
	MOVF	(R0), F1
	ADD	$4, R0
	MOVF	F0, (R1)
	ADD	$4, R1
	MOVF	F1, (R2)
	ADD	$4, R2
	SUB.S	$1, R3
	BGT	deint_1_loop

deint_done:
	RET

// func resampleDecim2SymSplitNEON(even, odd, fEven, fOdd *float32, fCenter float32, dst *float32, nOut, half int)
// Requires nOut > 0, nOut % 4 == 0, half > 0.
TEXT ·resampleDecim2SymSplitNEON(SB), NOSPLIT, $0-32
	MOVW	even+0(FP), R0
	MOVW	odd+4(FP), R1
	MOVW	dst+20(FP), R2
	MOVW	nOut+24(FP), R3
	MOVW	half+28(FP), R4
	MOVW	fCenter+16(FP), R5
	WORD	$0xeeaa5b90 // vdup.32 q13, r5

	MOVW	R4>>1, R5
	MOVW	R5<<2, R5
	AND.S	$1, R4, R6
	BEQ	split_center_even
	ADD	R1, R5, R5
	B	split_center_ok
split_center_even:
	ADD	R0, R5, R5
split_center_ok:
	MOVW	R4<<2, R4          // half * 4

	CMP	$8, R3
	BLT	split_4_check

split_8_loop:
	WORD	$0xf425028f // vld1.32 {d0-d3}, [r5]
	ADD	$32, R5
	WORD	$0xf340cd7a // vmul.f32 q14, q0, q13
	WORD	$0xf342ed7a // vmul.f32 q15, q1, q13

	// Even pass
	MOVW	R0, R6
	ADD	R4, R0, R7
	MOVW	fEven+8(FP), R8
	MOVW	half+28(FP), R9
	ADD	$1, R9
	MOVW	R9>>1, R9
	CMP	$4, R9
	BLT	split_8_even_tail

split_8_even4:
	WORD	$0xf428ca8d // vld1.32 {d12-d13}, [r8]!
	WORD	$0xf426028d // vld1.32 {d0-d3}, [r6]!
	WORD	$0xf4264a8f // vld1.32 {d4-d5}, [r6]
	SUB	$16, R6
	SUB	$16, R7, R12
	WORD	$0xf42c628d // vld1.32 {d6-d9}, [ip]!
	WORD	$0xf42caa8f // vld1.32 {d10-d11}, [ip]
	SUB	$16, R7

	WORD	$0xf200ed48 // vadd.f32 q7, q0, q4
	WORD	$0xf2420d4a // vadd.f32 q8, q1, q5
	WORD	$0xf3eec14c // vmla.f32 q14, q7, d12[0]
	WORD	$0xf3e0e1cc // vmla.f32 q15, q8, d12[0]

	WORD	$0xf2b0e442 // vext.8 q7, q0, q1, #4
	WORD	$0xf2f62c48 // vext.8 q9, q3, q4, #12
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec16c // vmla.f32 q14, q7, d12[1]
	WORD	$0xf2f20444 // vext.8 q8, q1, q2, #4
	WORD	$0xf2f84c4a // vext.8 q10, q4, q5, #12
	WORD	$0xf2400de4 // vadd.f32 q8, q8, q10
	WORD	$0xf3e0e1ec // vmla.f32 q15, q8, d12[1]

	WORD	$0xf2b0e842 // vext.8 q7, q0, q1, #8
	WORD	$0xf2f62848 // vext.8 q9, q3, q4, #8
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec14d // vmla.f32 q14, q7, d13[0]
	WORD	$0xf2f20844 // vext.8 q8, q1, q2, #8
	WORD	$0xf2f8484a // vext.8 q10, q4, q5, #8
	WORD	$0xf2400de4 // vadd.f32 q8, q8, q10
	WORD	$0xf3e0e1cd // vmla.f32 q15, q8, d13[0]

	WORD	$0xf2b0ec42 // vext.8 q7, q0, q1, #12
	WORD	$0xf2f62448 // vext.8 q9, q3, q4, #4
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec16d // vmla.f32 q14, q7, d13[1]
	WORD	$0xf2f20c44 // vext.8 q8, q1, q2, #12
	WORD	$0xf2f8444a // vext.8 q10, q4, q5, #4
	WORD	$0xf2400de4 // vadd.f32 q8, q8, q10
	WORD	$0xf3e0e1ed // vmla.f32 q15, q8, d13[1]

	SUB	$4, R9
	CMP	$4, R9
	BGE	split_8_even4

split_8_even_tail:
	CMP	$0, R9
	BLE	split_8_odd
split_8_even1:
	WORD	$0xf4a8c80d // vld1.32 {d12[0]}, [r8]!
	WORD	$0xf426028f // vld1.32 {d0-d3}, [r6]
	ADD	$4, R6
	WORD	$0xf427628f // vld1.32 {d6-d9}, [r7]
	SUB	$4, R7
	WORD	$0xf200ed46 // vadd.f32 q7, q0, q3
	WORD	$0xf2420d48 // vadd.f32 q8, q1, q4
	WORD	$0xf3eec14c // vmla.f32 q14, q7, d12[0]
	WORD	$0xf3e0e1cc // vmla.f32 q15, q8, d12[0]
	SUB.S	$1, R9
	BGT	split_8_even1

split_8_odd:
	MOVW	half+28(FP), R9
	MOVW	R9>>1, R9
	CMP	$0, R9
	BLE	split_8_store
	MOVW	R1, R6
	ADD	R4, R1, R7
	SUB	$4, R7
	MOVW	fOdd+12(FP), R8
	CMP	$4, R9
	BLT	split_8_odd_tail

split_8_odd4:
	WORD	$0xf428ca8d // vld1.32 {d12-d13}, [r8]!
	WORD	$0xf426028d // vld1.32 {d0-d3}, [r6]!
	WORD	$0xf4264a8f // vld1.32 {d4-d5}, [r6]
	SUB	$16, R6
	SUB	$16, R7, R12
	WORD	$0xf42c628d // vld1.32 {d6-d9}, [ip]!
	WORD	$0xf42caa8f // vld1.32 {d10-d11}, [ip]
	SUB	$16, R7

	WORD	$0xf200ed48 // vadd.f32 q7, q0, q4
	WORD	$0xf2420d4a // vadd.f32 q8, q1, q5
	WORD	$0xf3eec14c // vmla.f32 q14, q7, d12[0]
	WORD	$0xf3e0e1cc // vmla.f32 q15, q8, d12[0]

	WORD	$0xf2b0e442 // vext.8 q7, q0, q1, #4
	WORD	$0xf2f62c48 // vext.8 q9, q3, q4, #12
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec16c // vmla.f32 q14, q7, d12[1]
	WORD	$0xf2f20444 // vext.8 q8, q1, q2, #4
	WORD	$0xf2f84c4a // vext.8 q10, q4, q5, #12
	WORD	$0xf2400de4 // vadd.f32 q8, q8, q10
	WORD	$0xf3e0e1ec // vmla.f32 q15, q8, d12[1]

	WORD	$0xf2b0e842 // vext.8 q7, q0, q1, #8
	WORD	$0xf2f62848 // vext.8 q9, q3, q4, #8
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec14d // vmla.f32 q14, q7, d13[0]
	WORD	$0xf2f20844 // vext.8 q8, q1, q2, #8
	WORD	$0xf2f8484a // vext.8 q10, q4, q5, #8
	WORD	$0xf2400de4 // vadd.f32 q8, q8, q10
	WORD	$0xf3e0e1cd // vmla.f32 q15, q8, d13[0]

	WORD	$0xf2b0ec42 // vext.8 q7, q0, q1, #12
	WORD	$0xf2f62448 // vext.8 q9, q3, q4, #4
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec16d // vmla.f32 q14, q7, d13[1]
	WORD	$0xf2f20c44 // vext.8 q8, q1, q2, #12
	WORD	$0xf2f8444a // vext.8 q10, q4, q5, #4
	WORD	$0xf2400de4 // vadd.f32 q8, q8, q10
	WORD	$0xf3e0e1ed // vmla.f32 q15, q8, d13[1]

	SUB	$4, R9
	CMP	$4, R9
	BGE	split_8_odd4

split_8_odd_tail:
	CMP	$0, R9
	BLE	split_8_store
split_8_odd1:
	WORD	$0xf4a8c80d // vld1.32 {d12[0]}, [r8]!
	WORD	$0xf426028f // vld1.32 {d0-d3}, [r6]
	ADD	$4, R6
	WORD	$0xf427628f // vld1.32 {d6-d9}, [r7]
	SUB	$4, R7
	WORD	$0xf200ed46 // vadd.f32 q7, q0, q3
	WORD	$0xf2420d48 // vadd.f32 q8, q1, q4
	WORD	$0xf3eec14c // vmla.f32 q14, q7, d12[0]
	WORD	$0xf3e0e1cc // vmla.f32 q15, q8, d12[0]
	SUB.S	$1, R9
	BGT	split_8_odd1

split_8_store:
	WORD	$0xf442c28d // vst1.32 {d28-d31}, [r2]!
	ADD	$32, R0
	ADD	$32, R1
	SUB	$8, R3
	CMP	$8, R3
	BGE	split_8_loop

split_4_check:
	CMP	$0, R3
	BLE	split_done

	WORD	$0xf4250a8f // vld1.32 {d0-d1}, [r5]
	WORD	$0xf340cd7a // vmul.f32 q14, q0, q13

	MOVW	R0, R6
	ADD	R4, R0, R7
	MOVW	fEven+8(FP), R8
	MOVW	half+28(FP), R9
	ADD	$1, R9
	MOVW	R9>>1, R9
	CMP	$4, R9
	BLT	split_4_even_tail

split_4_even4:
	WORD	$0xf428ca8d // vld1.32 {d12-d13}, [r8]!
	WORD	$0xf426028f // vld1.32 {d0-d3}, [r6]
	ADD	$16, R6
	SUB	$16, R7, R12
	WORD	$0xf42c628f // vld1.32 {d6-d9}, [ip]
	SUB	$16, R7

	WORD	$0xf200ed48 // vadd.f32 q7, q0, q4
	WORD	$0xf3eec14c // vmla.f32 q14, q7, d12[0]
	WORD	$0xf2b0e442 // vext.8 q7, q0, q1, #4
	WORD	$0xf2f62c48 // vext.8 q9, q3, q4, #12
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec16c // vmla.f32 q14, q7, d12[1]
	WORD	$0xf2b0e842 // vext.8 q7, q0, q1, #8
	WORD	$0xf2f62848 // vext.8 q9, q3, q4, #8
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec14d // vmla.f32 q14, q7, d13[0]
	WORD	$0xf2b0ec42 // vext.8 q7, q0, q1, #12
	WORD	$0xf2f62448 // vext.8 q9, q3, q4, #4
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec16d // vmla.f32 q14, q7, d13[1]

	SUB	$4, R9
	CMP	$4, R9
	BGE	split_4_even4

split_4_even_tail:
	CMP	$0, R9
	BLE	split_4_odd
split_4_even1:
	WORD	$0xf4a8c80d // vld1.32 {d12[0]}, [r8]!
	WORD	$0xf4260a8f // vld1.32 {d0-d1}, [r6]
	ADD	$4, R6
	WORD	$0xf4276a8f // vld1.32 {d6-d7}, [r7]
	SUB	$4, R7
	WORD	$0xf200ed46 // vadd.f32 q7, q0, q3
	WORD	$0xf3eec14c // vmla.f32 q14, q7, d12[0]
	SUB.S	$1, R9
	BGT	split_4_even1

split_4_odd:
	MOVW	half+28(FP), R9
	MOVW	R9>>1, R9
	CMP	$0, R9
	BLE	split_4_store
	MOVW	R1, R6
	ADD	R4, R1, R7
	SUB	$4, R7
	MOVW	fOdd+12(FP), R8
	CMP	$4, R9
	BLT	split_4_odd_tail

split_4_odd4:
	WORD	$0xf428ca8d // vld1.32 {d12-d13}, [r8]!
	WORD	$0xf426028f // vld1.32 {d0-d3}, [r6]
	ADD	$16, R6
	SUB	$16, R7, R12
	WORD	$0xf42c628f // vld1.32 {d6-d9}, [ip]
	SUB	$16, R7

	WORD	$0xf200ed48 // vadd.f32 q7, q0, q4
	WORD	$0xf3eec14c // vmla.f32 q14, q7, d12[0]
	WORD	$0xf2b0e442 // vext.8 q7, q0, q1, #4
	WORD	$0xf2f62c48 // vext.8 q9, q3, q4, #12
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec16c // vmla.f32 q14, q7, d12[1]
	WORD	$0xf2b0e842 // vext.8 q7, q0, q1, #8
	WORD	$0xf2f62848 // vext.8 q9, q3, q4, #8
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec14d // vmla.f32 q14, q7, d13[0]
	WORD	$0xf2b0ec42 // vext.8 q7, q0, q1, #12
	WORD	$0xf2f62448 // vext.8 q9, q3, q4, #4
	WORD	$0xf20eed62 // vadd.f32 q7, q7, q9
	WORD	$0xf3eec16d // vmla.f32 q14, q7, d13[1]

	SUB	$4, R9
	CMP	$4, R9
	BGE	split_4_odd4

split_4_odd_tail:
	CMP	$0, R9
	BLE	split_4_store
split_4_odd1:
	WORD	$0xf4a8c80d // vld1.32 {d12[0]}, [r8]!
	WORD	$0xf4260a8f // vld1.32 {d0-d1}, [r6]
	ADD	$4, R6
	WORD	$0xf4276a8f // vld1.32 {d6-d7}, [r7]
	SUB	$4, R7
	WORD	$0xf200ed46 // vadd.f32 q7, q0, q3
	WORD	$0xf3eec14c // vmla.f32 q14, q7, d12[0]
	SUB.S	$1, R9
	BGT	split_4_odd1

split_4_store:
	WORD	$0xf442ca8f // vst1.32 {d28-d29}, [r2]

split_done:
	RET

// func resamplePolyBatchNEON(buf, filtFlat, dst *float32, nOut, taps, up, qStep, rStep, p0 int)
TEXT ·resamplePolyBatchNEON(SB), NOSPLIT, $0-36
	MOVW	buf+0(FP), R0
	MOVW	filtFlat+4(FP), R1
	MOVW	dst+8(FP), R2
	MOVW	nOut+12(FP), R3
	MOVW	taps+16(FP), R4
	MOVW	qStep+24(FP), R6
	MOVW	rStep+28(FP), R7
	MOVW	p0+32(FP), R8

	MOVW	R6<<2, R6          // qStep * 4 bytes

poly_outer:
	MUL	R8, R4, R5
	ADD	R5<<2, R1, R5      // rowPtr
	MOVW	R0, R9             // srcPtr
	MOVW	R4, R12            // k

	WORD	$0xf2c00050 // vmov.i32 q8, #0
	WORD	$0xf2c02050 // vmov.i32 q9, #0
	WORD	$0xf2c04050 // vmov.i32 q10, #0
	WORD	$0xf2c06050 // vmov.i32 q11, #0

	CMP	$16, R12
	BLT	poly_4_check

poly_16_loop:
	WORD	$0xf429028d // vld1.32 {d0-d3}, [r9]!
	WORD	$0xf425828d // vld1.32 {d8-d11}, [r5]!
	WORD	$0xf2400d58 // vmla.f32 q8, q0, q4
	WORD	$0xf2422d5a // vmla.f32 q9, q1, q5
	WORD	$0xf429428d // vld1.32 {d4-d7}, [r9]!
	WORD	$0xf425c28d // vld1.32 {d12-d15}, [r5]!
	WORD	$0xf2444d5c // vmla.f32 q10, q2, q6
	WORD	$0xf2466d5e // vmla.f32 q11, q3, q7
	SUB	$16, R12
	CMP	$16, R12
	BGE	poly_16_loop

	WORD	$0xf2400de2 // vadd.f32 q8, q8, q9
	WORD	$0xf2444de6 // vadd.f32 q10, q10, q11
	WORD	$0xf2400de4 // vadd.f32 q8, q8, q10

poly_4_check:
	CMP	$4, R12
	BLT	poly_reduce

poly_4_loop:
	WORD	$0xf4290a8d // vld1.32 {d0-d1}, [r9]!
	WORD	$0xf4258a8d // vld1.32 {d8-d9}, [r5]!
	WORD	$0xf2400d58 // vmla.f32 q8, q0, q4
	SUB	$4, R12
	CMP	$4, R12
	BGE	poly_4_loop

poly_reduce:
	WORD	$0xf2000da1 // vadd.f32 d0, d16, d17
	WORD	$0xf3000d00 // vpadd.f32 d0, d0, d0 (result in s0 = F0)

	CMP	$0, R12
	BLE	poly_store

poly_1_loop:
	MOVF	(R9), F1
	ADD	$4, R9
	MOVF	(R5), F2
	ADD	$4, R5
	MULF	F2, F1
	ADDF	F1, F0
	SUB.S	$1, R12
	BGT	poly_1_loop

poly_store:
	MOVF	F0, (R2)
	ADD	$4, R2

	ADD	R6, R0
	ADD	R7, R8
	MOVW	up+20(FP), R5
	CMP	R5, R8
	BLT	poly_next
	SUB	R5, R8
	ADD	$4, R0

poly_next:
	SUB.S	$1, R3
	BGT	poly_outer
	RET

