//go:build arm

#include "textflag.h"

// All ARMv7 NEON 32-bit WORD opcodes below were assembled and verified with
// arm-linux-gnueabihf-as (-march=armv7-a -mfpu=neon-vfpv4) + objdump.
// R10 (g) and R11 (linker temp) are NEVER modified.

// func sgemmMicro4x8NEON(a, w, c *float32, kPad, ldaBytes, ldcBytes int)
// Software-pipelined 4x8 GEMM using q0..q1 / q2..q3 double-buffering + PLD.
// Requires kPad > 0 and kPad % 4 == 0.
TEXT ·sgemmMicro4x8NEON(SB), NOSPLIT, $0-24
	MOVW	a+0(FP), R0
	MOVW	ldaBytes+16(FP), R12
	ADD	R12, R0, R1
	ADD	R12, R1, R2
	ADD	R12, R2, R3
	MOVW	w+4(FP), R4
	MOVW	kPad+12(FP), R9
	MOVW	R9>>2, R9

	WORD	$0xf2c00050 // vmov.i32 q8, #0
	WORD	$0xf2c02050 // vmov.i32 q9, #0
	WORD	$0xf2c04050 // vmov.i32 q10, #0
	WORD	$0xf2c06050 // vmov.i32 q11, #0
	WORD	$0xf2c08050 // vmov.i32 q12, #0
	WORD	$0xf2c0a050 // vmov.i32 q13, #0
	WORD	$0xf2c0c050 // vmov.i32 q14, #0
	WORD	$0xf2c0e050 // vmov.i32 q15, #0

	WORD	$0xf5d4f080 // pld [r4, #128]
	WORD	$0xf424028d // vld1.32 {d0-d3}, [r4]! (k+0)

sg4x8_loop:
	WORD	$0xf5d0f040 // pld [r0, #64]
	WORD	$0xf4208a8d // vld1.32 {d8-d9}, [r0]!
	WORD	$0xf421aa8d // vld1.32 {d10-d11}, [r1]!
	WORD	$0xf422ca8d // vld1.32 {d12-d13}, [r2]!
	WORD	$0xf423ea8d // vld1.32 {d14-d15}, [r3]!

	// Load k+1 into q2..q3 while running k+0 from q0..q1
	WORD	$0xf424428d // vld1.32 {d4-d7}, [r4]!
	WORD	$0xf3e00148 // vmla.f32 q8, q0, d8[0]
	WORD	$0xf3e28148 // vmla.f32 q12, q1, d8[0]
	WORD	$0xf3e0214a // vmla.f32 q9, q0, d10[0]
	WORD	$0xf3e2a14a // vmla.f32 q13, q1, d10[0]
	WORD	$0xf3e0414c // vmla.f32 q10, q0, d12[0]
	WORD	$0xf3e2c14c // vmla.f32 q14, q1, d12[0]
	WORD	$0xf3e0614e // vmla.f32 q11, q0, d14[0]
	WORD	$0xf3e2e14e // vmla.f32 q15, q1, d14[0]

	// Load k+2 into q0..q1 while running k+1 from q2..q3
	WORD	$0xf424028d // vld1.32 {d0-d3}, [r4]!
	WORD	$0xf3e40168 // vmla.f32 q8, q2, d8[1]
	WORD	$0xf3e68168 // vmla.f32 q12, q3, d8[1]
	WORD	$0xf3e4216a // vmla.f32 q9, q2, d10[1]
	WORD	$0xf3e6a16a // vmla.f32 q13, q3, d10[1]
	WORD	$0xf3e4416c // vmla.f32 q10, q2, d12[1]
	WORD	$0xf3e6c16c // vmla.f32 q14, q3, d12[1]
	WORD	$0xf3e4616e // vmla.f32 q11, q2, d14[1]
	WORD	$0xf3e6e16e // vmla.f32 q15, q3, d14[1]

	// Load k+3 into q2..q3 while running k+2 from q0..q1
	WORD	$0xf424428d // vld1.32 {d4-d7}, [r4]!
	WORD	$0xf5d4f080 // pld [r4, #128]
	WORD	$0xf3e00149 // vmla.f32 q8, q0, d9[0]
	WORD	$0xf3e28149 // vmla.f32 q12, q1, d9[0]
	WORD	$0xf3e0214b // vmla.f32 q9, q0, d11[0]
	WORD	$0xf3e2a14b // vmla.f32 q13, q1, d11[0]
	WORD	$0xf3e0414d // vmla.f32 q10, q0, d13[0]
	WORD	$0xf3e2c14d // vmla.f32 q14, q1, d13[0]
	WORD	$0xf3e0614f // vmla.f32 q11, q0, d15[0]
	WORD	$0xf3e2e14f // vmla.f32 q15, q1, d15[0]

	SUB.S	$1, R9
	BEQ	sg4x8_last_k3

	// Load next iter k+0 into q0..q1 while running k+3 from q2..q3
	WORD	$0xf424028d // vld1.32 {d0-d3}, [r4]!
	WORD	$0xf3e40169 // vmla.f32 q8, q2, d9[1]
	WORD	$0xf3e68169 // vmla.f32 q12, q3, d9[1]
	WORD	$0xf3e4216b // vmla.f32 q9, q2, d11[1]
	WORD	$0xf3e6a16b // vmla.f32 q13, q3, d11[1]
	WORD	$0xf3e4416d // vmla.f32 q10, q2, d13[1]
	WORD	$0xf3e6c16d // vmla.f32 q14, q3, d13[1]
	WORD	$0xf3e4616f // vmla.f32 q11, q2, d15[1]
	WORD	$0xf3e6e16f // vmla.f32 q15, q3, d15[1]
	B	sg4x8_loop

sg4x8_last_k3:
	WORD	$0xf3e40169 // vmla.f32 q8, q2, d9[1]
	WORD	$0xf3e68169 // vmla.f32 q12, q3, d9[1]
	WORD	$0xf3e4216b // vmla.f32 q9, q2, d11[1]
	WORD	$0xf3e6a16b // vmla.f32 q13, q3, d11[1]
	WORD	$0xf3e4416d // vmla.f32 q10, q2, d13[1]
	WORD	$0xf3e6c16d // vmla.f32 q14, q3, d13[1]
	WORD	$0xf3e4616f // vmla.f32 q11, q2, d15[1]
	WORD	$0xf3e6e16f // vmla.f32 q15, q3, d15[1]

	MOVW	c+8(FP), R5
	MOVW	ldcBytes+20(FP), R12
	ADD	R12, R5, R6
	ADD	R12, R6, R7
	ADD	R12, R7, R8

	WORD	$0xf4450a8d // vst1.32 {d16-d17}, [r5]!
	WORD	$0xf4458a8f // vst1.32 {d24-d25}, [r5]
	WORD	$0xf4462a8d // vst1.32 {d18-d19}, [r6]!
	WORD	$0xf446aa8f // vst1.32 {d26-d27}, [r6]
	WORD	$0xf4474a8d // vst1.32 {d20-d21}, [r7]!
	WORD	$0xf447ca8f // vst1.32 {d28-d29}, [r7]
	WORD	$0xf4486a8d // vst1.32 {d22-d23}, [r8]!
	WORD	$0xf448ea8f // vst1.32 {d30-d31}, [r8]
	RET

// func sgemmMicro1x8NEON(a, w, c *float32, kPad int)
TEXT ·sgemmMicro1x8NEON(SB), NOSPLIT, $0-16
	MOVW	a+0(FP), R0
	MOVW	w+4(FP), R4
	MOVW	c+8(FP), R5
	MOVW	kPad+12(FP), R9
	MOVW	R9>>2, R9

	WORD	$0xf2c00050 // vmov.i32 q8, #0
	WORD	$0xf2c08050 // vmov.i32 q12, #0

sg1x8_loop:
	WORD	$0xf4208a8d // vld1.32 {d8-d9}, [r0]!

	WORD	$0xf424028d // vld1.32 {d0-d3}, [r4]!
	WORD	$0xf3e00148 // vmla.f32 q8, q0, d8[0]
	WORD	$0xf3e28148 // vmla.f32 q12, q1, d8[0]

	WORD	$0xf424028d // vld1.32 {d0-d3}, [r4]!
	WORD	$0xf3e00168 // vmla.f32 q8, q0, d8[1]
	WORD	$0xf3e28168 // vmla.f32 q12, q1, d8[1]

	WORD	$0xf424028d // vld1.32 {d0-d3}, [r4]!
	WORD	$0xf3e00149 // vmla.f32 q8, q0, d9[0]
	WORD	$0xf3e28149 // vmla.f32 q12, q1, d9[0]

	WORD	$0xf424028d // vld1.32 {d0-d3}, [r4]!
	WORD	$0xf3e00169 // vmla.f32 q8, q0, d9[1]
	WORD	$0xf3e28169 // vmla.f32 q12, q1, d9[1]

	SUB.S	$1, R9
	BGT	sg1x8_loop

	WORD	$0xf4450a8d // vst1.32 {d16-d17}, [r5]!
	WORD	$0xf4458a8f // vst1.32 {d24-d25}, [r5]
	RET

// func diagSSMTileNEON(x, buf, params, state *float32, tb, hVec4, deltaRowBytes, addToBuf int)
// Channel-outer, L1-tiled recurrence keeping all 8 params (q4..q11) + (sr, si) (q12..q13)
// pinned across the entire tb-frame tile.
TEXT ·diagSSMTileNEON(SB), NOSPLIT, $0-32
	MOVW	x+0(FP), R0
	MOVW	buf+4(FP), R1
	MOVW	params+8(FP), R8
	MOVW	state+12(FP), R9
	MOVW	hVec4+20(FP), R7
	MOVW	deltaRowBytes+24(FP), R6
	MOVW	addToBuf+28(FP), R5
	CMP	$0, R5
	BNE	ssm_t_bwd_ch

ssm_t_fwd_ch:
	WORD	$0xf428828d // vld1.32 {d8-d11}, [r8]!   (bnS=q4, bnB=q5)
	WORD	$0xf428c28d // vld1.32 {d12-d15}, [r8]!  (ar=q6, ai=q7)
	WORD	$0xf468028d // vld1.32 {d16-d19}, [r8]!  (gam=q8, cr=q9)
	WORD	$0xf468428d // vld1.32 {d20-d23}, [r8]!  (ci=q10, skip=q11)
	WORD	$0xf469828f // vld1.32 {d24-d27}, [r9]   (sr=q12, si=q13)
	MOVW	R0, R2
	MOVW	R1, R3
	MOVW	tb+16(FP), R12

ssm_t_fwd_t:
	CMP	$2, R12
	BLT	ssm_t_fwd_t1

ssm_t_fwd_t2:
	WORD	$0xf4220a8f // vld1.32 {d0-d1}, [r2]     (x[t]=q0)
	ADD	R6, R2
	WORD	$0xf462ea8f // vld1.32 {d30-d31}, [r2]   (preload x[t+1]=q15)
	ADD	R6, R2
	WORD	$0xf22a215a // vorr q1, q5, q5           (bnB -> q1)
	WORD	$0xf2002d58 // vmla.f32 q1, q0, q4       (u = bnB + x*bnS)
	WORD	$0xf3084ddc // vmul.f32 q2, q12, q6      (ar*sr)
	WORD	$0xf22a4dde // vmls.f32 q2, q13, q7      (-ai*si)
	WORD	$0xf2024d70 // vmla.f32 q2, q1, q8       (nsr -> q2)
	WORD	$0xf3086dde // vmul.f32 q3, q12, q7      (ai*sr)
	WORD	$0xf20a6ddc // vmla.f32 q3, q13, q6      (nsi -> q3)
	WORD	$0xf3040d72 // vmul.f32 q0, q2, q9       (cr*nsr)
	WORD	$0xf2260d74 // vmls.f32 q0, q3, q10      (-ci*nsi)
	WORD	$0xf2020d76 // vmla.f32 q0, q1, q11      (+skip*u -> y[t])
	WORD	$0xf4030a8f // vst1.32 {d0-d1}, [r3]
	ADD	R6, R3

	// Odd step: reads q15 (x[t+1]) and state (q2,q3) -> writes (q12,q13)
	WORD	$0xf22a215a // vorr q1, q5, q5
	WORD	$0xf20e2dd8 // vmla.f32 q1, q15, q4
	WORD	$0xf3448d5c // vmul.f32 q12, q2, q6
	WORD	$0xf2668d5e // vmls.f32 q12, q3, q7
	WORD	$0xf2428d70 // vmla.f32 q12, q1, q8
	WORD	$0xf344ad5e // vmul.f32 q13, q2, q7
	WORD	$0xf246ad5c // vmla.f32 q13, q3, q6
	WORD	$0xf3080df2 // vmul.f32 q0, q12, q9
	WORD	$0xf22a0df4 // vmls.f32 q0, q13, q10
	WORD	$0xf2020d76 // vmla.f32 q0, q1, q11
	WORD	$0xf4030a8f // vst1.32 {d0-d1}, [r3]
	ADD	R6, R3

	SUB	$2, R12
	CMP	$2, R12
	BGE	ssm_t_fwd_t2

ssm_t_fwd_t1:
	CMP	$1, R12
	BLT	ssm_t_fwd_done
	WORD	$0xf4220a8f // vld1.32 {d0-d1}, [r2]     (x=q0)
	ADD	R6, R2
	WORD	$0xf22a215a // vorr q1, q5, q5
	WORD	$0xf2002d58 // vmla.f32 q1, q0, q4
	WORD	$0xf3084ddc // vmul.f32 q2, q12, q6
	WORD	$0xf22a4dde // vmls.f32 q2, q13, q7
	WORD	$0xf2024d70 // vmla.f32 q2, q1, q8
	WORD	$0xf3086dde // vmul.f32 q3, q12, q7
	WORD	$0xf20a6ddc // vmla.f32 q3, q13, q6
	WORD	$0xf2648154 // vorr q12, q2, q2
	WORD	$0xf266a156 // vorr q13, q3, q3
	WORD	$0xf3040d72 // vmul.f32 q0, q2, q9
	WORD	$0xf2260d74 // vmls.f32 q0, q3, q10
	WORD	$0xf2020d76 // vmla.f32 q0, q1, q11
	WORD	$0xf4030a8f // vst1.32 {d0-d1}, [r3]
	ADD	R6, R3

ssm_t_fwd_done:

	WORD	$0xf449828d // vst1.32 {d24-d27}, [r9]!
	ADD	$16, R0
	ADD	$16, R1
	SUB.S	$1, R7
	BGT	ssm_t_fwd_ch
	RET

ssm_t_bwd_ch:
	WORD	$0xf428828d // vld1.32 {d8-d11}, [r8]!
	WORD	$0xf428c28d // vld1.32 {d12-d15}, [r8]!
	WORD	$0xf468028d // vld1.32 {d16-d19}, [r8]!
	WORD	$0xf468428d // vld1.32 {d20-d23}, [r8]!
	WORD	$0xf469828f // vld1.32 {d24-d27}, [r9]
	MOVW	R0, R2
	MOVW	R1, R3
	MOVW	tb+16(FP), R12

ssm_t_bwd_t:
	CMP	$2, R12
	BLT	ssm_t_bwd_t1

ssm_t_bwd_t2:
	WORD	$0xf4220a8f // vld1.32 {d0-d1}, [r2]     (x[t]=q0)
	ADD	R6, R2
	WORD	$0xf462ea8f // vld1.32 {d30-d31}, [r2]   (preload x[t-1]=q15)
	ADD	R6, R2
	WORD	$0xf22a215a // vorr q1, q5, q5
	WORD	$0xf2002d58 // vmla.f32 q1, q0, q4
	WORD	$0xf3084ddc // vmul.f32 q2, q12, q6
	WORD	$0xf22a4dde // vmls.f32 q2, q13, q7
	WORD	$0xf2024d70 // vmla.f32 q2, q1, q8
	WORD	$0xf3086dde // vmul.f32 q3, q12, q7
	WORD	$0xf20a6ddc // vmla.f32 q3, q13, q6
	WORD	$0xf3040d72 // vmul.f32 q0, q2, q9
	WORD	$0xf2260d74 // vmls.f32 q0, q3, q10
	WORD	$0xf2020d76 // vmla.f32 q0, q1, q11
	WORD	$0xf463ca8f // vld1.32 {d28-d29}, [r3]   (buf=q14)
	WORD	$0xf2000d6c // vadd.f32 q0, q0, q14
	WORD	$0xf4030a8f // vst1.32 {d0-d1}, [r3]
	ADD	R6, R3

	WORD	$0xf22a215a // vorr q1, q5, q5
	WORD	$0xf20e2dd8 // vmla.f32 q1, q15, q4
	WORD	$0xf3448d5c // vmul.f32 q12, q2, q6
	WORD	$0xf2668d5e // vmls.f32 q12, q3, q7
	WORD	$0xf2428d70 // vmla.f32 q12, q1, q8
	WORD	$0xf344ad5e // vmul.f32 q13, q2, q7
	WORD	$0xf246ad5c // vmla.f32 q13, q3, q6
	WORD	$0xf3080df2 // vmul.f32 q0, q12, q9
	WORD	$0xf22a0df4 // vmls.f32 q0, q13, q10
	WORD	$0xf2020d76 // vmla.f32 q0, q1, q11
	WORD	$0xf463ca8f // vld1.32 {d28-d29}, [r3]
	WORD	$0xf2000d6c // vadd.f32 q0, q0, q14
	WORD	$0xf4030a8f // vst1.32 {d0-d1}, [r3]
	ADD	R6, R3

	SUB	$2, R12
	CMP	$2, R12
	BGE	ssm_t_bwd_t2

ssm_t_bwd_t1:
	CMP	$1, R12
	BLT	ssm_t_bwd_done
	WORD	$0xf4220a8f // vld1.32 {d0-d1}, [r2]
	ADD	R6, R2
	WORD	$0xf22a215a // vorr q1, q5, q5
	WORD	$0xf2002d58 // vmla.f32 q1, q0, q4
	WORD	$0xf3084ddc // vmul.f32 q2, q12, q6
	WORD	$0xf22a4dde // vmls.f32 q2, q13, q7
	WORD	$0xf2024d70 // vmla.f32 q2, q1, q8
	WORD	$0xf3086dde // vmul.f32 q3, q12, q7
	WORD	$0xf20a6ddc // vmla.f32 q3, q13, q6
	WORD	$0xf2648154 // vorr q12, q2, q2
	WORD	$0xf266a156 // vorr q13, q3, q3
	WORD	$0xf3040d72 // vmul.f32 q0, q2, q9
	WORD	$0xf2260d74 // vmls.f32 q0, q3, q10
	WORD	$0xf2020d76 // vmla.f32 q0, q1, q11
	WORD	$0xf463ca8f // vld1.32 {d28-d29}, [r3]   (buf=q14)
	WORD	$0xf2000d6c // vadd.f32 q0, q0, q14
	WORD	$0xf4030a8f // vst1.32 {d0-d1}, [r3]
	ADD	R6, R3

ssm_t_bwd_done:

	WORD	$0xf449828d // vst1.32 {d24-d27}, [r9]!
	ADD	$16, R0
	ADD	$16, R1
	SUB.S	$1, R7
	BGT	ssm_t_bwd_ch
	RET

// func geluInplaceNEON(x, coeffs *float32, n4 int)
TEXT ·geluInplaceNEON(SB), NOSPLIT, $0-12
	MOVW	x+0(FP), R0
	MOVW	coeffs+4(FP), R3
	MOVW	n4+8(FP), R2

	WORD	$0xf423828d // vld1.32 {d8-d11}, [r3]!
	WORD	$0xf423c28f // vld1.32 {d12-d15}, [r3]
	WORD	$0xf3fc8c4b // vdup.32 q12, d11[1] (-86.0)
	WORD	$0xf3f4ac4c // vdup.32 q13, d12[0] (+86.0)
	WORD	$0xf3fccc4c // vdup.32 q14, d12[1] (127.5)
	WORD	$0xf3f4ec4d // vdup.32 q15, d13[0] (127.0)

gelu_loop:
	WORD	$0xf4200a8f // vld1.32 {d0-d1}, [r0]
	WORD	$0xf3002d50 // vmul.f32 q1, q0, q0
	WORD	$0xf3bc4c4d // vdup.32 q2, d13[1]
	WORD	$0xf3a2414e // vmla.f32 q2, q1, d14[0]
	WORD	$0xf3002d54 // vmul.f32 q1, q0, q2
	WORD	$0xf3b927c2 // vneg.f32 q1, q1
	WORD	$0xf2022f68 // vmax.f32 q1, q1, q12
	WORD	$0xf2222f6a // vmin.f32 q1, q1, q13
	WORD	$0xf3a2296a // vmul.f32 q1, q1, d10[1]
	WORD	$0xf2024d6c // vadd.f32 q2, q1, q14
	WORD	$0xf3fb0744 // vcvt.s32.f32 q8, q2
	WORD	$0xf3bb6660 // vcvt.f32.s32 q3, q8
	WORD	$0xf2022d6e // vadd.f32 q1, q1, q15
	WORD	$0xf2222d46 // vsub.f32 q1, q1, q3
	WORD	$0xf2f70570 // vshl.s32 q8, q8, #23
	WORD	$0xf3024d52 // vmul.f32 q2, q1, q1
	WORD	$0xf3b46c48 // vdup.32 q3, d8[0]
	WORD	$0xf3f42c49 // vdup.32 q9, d9[0]
	WORD	$0xf3a26168 // vmla.f32 q3, q1, d8[1]
	WORD	$0xf3e22169 // vmla.f32 q9, q1, d9[1]
	WORD	$0xf3446d54 // vmul.f32 q11, q2, q2
	WORD	$0xf2026dd4 // vmla.f32 q3, q9, q2
	WORD	$0xf3a661ca // vmla.f32 q3, q11, d10[0]
	WORD	$0xf3400dd6 // vmul.f32 q8, q8, q3
	WORD	$0xf3f42c4b // vdup.32 q9, d11[0]
	WORD	$0xf2400de2 // vadd.f32 q8, q8, q9
	WORD	$0xf3fb2560 // vrecpe.f32 q9, q8
	WORD	$0xf2404ff2 // vrecps.f32 q10, q8, q9
	WORD	$0xf3422df4 // vmul.f32 q9, q9, q10
	WORD	$0xf2404ff2 // vrecps.f32 q10, q8, q9
	WORD	$0xf3422df4 // vmul.f32 q9, q9, q10
	WORD	$0xf3000d72 // vmul.f32 q0, q0, q9
	WORD	$0xf4000a8d // vst1.32 {d0-d1}, [r0]!
	SUB.S	$1, R2
	BGT	gelu_loop
	RET

// func addBiasGeluRowsNEON(data, bias, coeffs *float32, rows, cols4, deltaRowBytes int)
TEXT ·addBiasGeluRowsNEON(SB), NOSPLIT, $0-24
	MOVW	data+0(FP), R0
	MOVW	bias+4(FP), R8
	MOVW	coeffs+8(FP), R3
	MOVW	rows+12(FP), R2
	MOVW	cols4+16(FP), R9
	MOVW	deltaRowBytes+20(FP), R7

	WORD	$0xf423828d // vld1.32 {d8-d11}, [r3]!
	WORD	$0xf423c28f // vld1.32 {d12-d15}, [r3]
	WORD	$0xf3fc8c4b // vdup.32 q12, d11[1] (-86.0)
	WORD	$0xf3f4ac4c // vdup.32 q13, d12[0] (+86.0)
	WORD	$0xf3fccc4c // vdup.32 q14, d12[1] (127.5)
	WORD	$0xf3f4ec4d // vdup.32 q15, d13[0] (127.0)

abg_row:
	MOVW	R8, R1
	MOVW	R9, R6

abg_col:
	WORD	$0xf4200a8f // vld1.32 {d0-d1}, [r0]
	WORD	$0xf4214a8d // vld1.32 {d4-d5}, [r1]!
	WORD	$0xf2000d44 // vadd.f32 q0, q0, q2
	WORD	$0xf3002d50 // vmul.f32 q1, q0, q0
	WORD	$0xf3bc4c4d // vdup.32 q2, d13[1]
	WORD	$0xf3a2414e // vmla.f32 q2, q1, d14[0]
	WORD	$0xf3002d54 // vmul.f32 q1, q0, q2
	WORD	$0xf3b927c2 // vneg.f32 q1, q1
	WORD	$0xf2022f68 // vmax.f32 q1, q1, q12
	WORD	$0xf2222f6a // vmin.f32 q1, q1, q13
	WORD	$0xf3a2296a // vmul.f32 q1, q1, d10[1]
	WORD	$0xf2024d6c // vadd.f32 q2, q1, q14
	WORD	$0xf3fb0744 // vcvt.s32.f32 q8, q2
	WORD	$0xf3bb6660 // vcvt.f32.s32 q3, q8
	WORD	$0xf2022d6e // vadd.f32 q1, q1, q15
	WORD	$0xf2222d46 // vsub.f32 q1, q1, q3
	WORD	$0xf2f70570 // vshl.s32 q8, q8, #23
	WORD	$0xf3024d52 // vmul.f32 q2, q1, q1
	WORD	$0xf3b46c48 // vdup.32 q3, d8[0]
	WORD	$0xf3f42c49 // vdup.32 q9, d9[0]
	WORD	$0xf3a26168 // vmla.f32 q3, q1, d8[1]
	WORD	$0xf3e22169 // vmla.f32 q9, q1, d9[1]
	WORD	$0xf3446d54 // vmul.f32 q11, q2, q2
	WORD	$0xf2026dd4 // vmla.f32 q3, q9, q2
	WORD	$0xf3a661ca // vmla.f32 q3, q11, d10[0]
	WORD	$0xf3400dd6 // vmul.f32 q8, q8, q3
	WORD	$0xf3f42c4b // vdup.32 q9, d11[0]
	WORD	$0xf2400de2 // vadd.f32 q8, q8, q9
	WORD	$0xf3fb2560 // vrecpe.f32 q9, q8
	WORD	$0xf2404ff2 // vrecps.f32 q10, q8, q9
	WORD	$0xf3422df4 // vmul.f32 q9, q9, q10
	WORD	$0xf2404ff2 // vrecps.f32 q10, q8, q9
	WORD	$0xf3422df4 // vmul.f32 q9, q9, q10
	WORD	$0xf3000d72 // vmul.f32 q0, q0, q9
	WORD	$0xf4000a8d // vst1.32 {d0-d1}, [r0]!
	SUB.S	$1, R6
	BGT	abg_col

	ADD	R7, R0
	SUB.S	$1, R2
	BGT	abg_row
	RET

// func gluResidualNEON(x, oA, oG, bA, bG, coeffs *float32, n4 int)
TEXT ·gluResidualNEON(SB), NOSPLIT, $0-28
	MOVW	x+0(FP), R0
	MOVW	oA+4(FP), R1
	MOVW	oG+8(FP), R2
	MOVW	bA+12(FP), R4
	MOVW	bG+16(FP), R5
	MOVW	coeffs+20(FP), R3
	MOVW	n4+24(FP), R6

	WORD	$0xf423828d // vld1.32 {d8-d11}, [r3]!
	WORD	$0xf423c28f // vld1.32 {d12-d15}, [r3]
	WORD	$0xf3fc8c4b // vdup.32 q12, d11[1] (-86.0)
	WORD	$0xf3f4ac4c // vdup.32 q13, d12[0] (+86.0)
	WORD	$0xf3fccc4c // vdup.32 q14, d12[1] (127.5)
	WORD	$0xf3f4ec4d // vdup.32 q15, d13[0] (127.0)

glu_loop:
	WORD	$0xf4210a8d // vld1.32 {d0-d1}, [r1]! (oA)
	WORD	$0xf4646a8d // vld1.32 {d22-d23}, [r4]! (bA)
	WORD	$0xf2000d66 // vadd.f32 q0, q0, q11 (a)
	WORD	$0xf4222a8d // vld1.32 {d2-d3}, [r2]! (oG)
	WORD	$0xf4656a8d // vld1.32 {d22-d23}, [r5]! (bG)
	WORD	$0xf2022d66 // vadd.f32 q1, q1, q11 (g)
	WORD	$0xf3b927c2 // vneg.f32 q1, q1
	WORD	$0xf2022f68 // vmax.f32 q1, q1, q12
	WORD	$0xf2222f6a // vmin.f32 q1, q1, q13
	WORD	$0xf3a2296a // vmul.f32 q1, q1, d10[1]
	WORD	$0xf2024d6c // vadd.f32 q2, q1, q14
	WORD	$0xf3fb0744 // vcvt.s32.f32 q8, q2
	WORD	$0xf3bb6660 // vcvt.f32.s32 q3, q8
	WORD	$0xf2022d6e // vadd.f32 q1, q1, q15
	WORD	$0xf2222d46 // vsub.f32 q1, q1, q3
	WORD	$0xf2f70570 // vshl.s32 q8, q8, #23
	WORD	$0xf3024d52 // vmul.f32 q2, q1, q1
	WORD	$0xf3b46c48 // vdup.32 q3, d8[0]
	WORD	$0xf3f42c49 // vdup.32 q9, d9[0]
	WORD	$0xf3a26168 // vmla.f32 q3, q1, d8[1]
	WORD	$0xf3e22169 // vmla.f32 q9, q1, d9[1]
	WORD	$0xf3446d54 // vmul.f32 q11, q2, q2
	WORD	$0xf2026dd4 // vmla.f32 q3, q9, q2
	WORD	$0xf3a661ca // vmla.f32 q3, q11, d10[0]
	WORD	$0xf3400dd6 // vmul.f32 q8, q8, q3
	WORD	$0xf3f42c4b // vdup.32 q9, d11[0]
	WORD	$0xf2400de2 // vadd.f32 q8, q8, q9
	WORD	$0xf3fb2560 // vrecpe.f32 q9, q8
	WORD	$0xf2404ff2 // vrecps.f32 q10, q8, q9
	WORD	$0xf3422df4 // vmul.f32 q9, q9, q10
	WORD	$0xf2404ff2 // vrecps.f32 q10, q8, q9
	WORD	$0xf3422df4 // vmul.f32 q9, q9, q10
	WORD	$0xf4606a8f // vld1.32 {d22-d23}, [r0] (x)
	WORD	$0xf2406d72 // vmla.f32 q11, q0, q9 (x += a * sig(g))
	WORD	$0xf4406a8d // vst1.32 {d22-d23}, [r0]!
	SUB.S	$1, R6
	BGT	glu_loop
	RET

// func gluResidualTileNEON(x, oA, oG, bA, bG, coeffs *float32, tb, h4, xDeltaBytes, pwDeltaBytes int)
TEXT ·gluResidualTileNEON(SB), NOSPLIT, $0-40
	MOVW	coeffs+20(FP), R3
	WORD	$0xf423828d // vld1.32 {d8-d11}, [r3]!
	WORD	$0xf423c28f // vld1.32 {d12-d15}, [r3]
	WORD	$0xf3fc8c4b // vdup.32 q12, d11[1] (-86.0)
	WORD	$0xf3f4ac4c // vdup.32 q13, d12[0] (+86.0)
	WORD	$0xf3fccc4c // vdup.32 q14, d12[1] (127.5)
	WORD	$0xf3f4ec4d // vdup.32 q15, d13[0] (127.0)

	MOVW	x+0(FP), R0
	MOVW	oA+4(FP), R1
	MOVW	oG+8(FP), R2
	MOVW	bA+12(FP), R8
	MOVW	bG+16(FP), R9
	MOVW	tb+24(FP), R7
	MOVW	xDeltaBytes+32(FP), R3

glt_row:
	MOVW	R8, R4
	MOVW	R9, R5
	MOVW	h4+28(FP), R6

glt_col:
	WORD	$0xf4210a8d // vld1.32 {d0-d1}, [r1]! (oA)
	WORD	$0xf4646a8d // vld1.32 {d22-d23}, [r4]! (bA)
	WORD	$0xf2000d66 // vadd.f32 q0, q0, q11
	WORD	$0xf4222a8d // vld1.32 {d2-d3}, [r2]! (oG)
	WORD	$0xf4656a8d // vld1.32 {d22-d23}, [r5]! (bG)
	WORD	$0xf2022d66 // vadd.f32 q1, q1, q11
	WORD	$0xf3b927c2 // vneg.f32 q1, q1
	WORD	$0xf2022f68 // vmax.f32 q1, q1, q12
	WORD	$0xf2222f6a // vmin.f32 q1, q1, q13
	WORD	$0xf3a2296a // vmul.f32 q1, q1, d10[1]
	WORD	$0xf2024d6c // vadd.f32 q2, q1, q14
	WORD	$0xf3fb0744 // vcvt.s32.f32 q8, q2
	WORD	$0xf3bb6660 // vcvt.f32.s32 q3, q8
	WORD	$0xf2022d6e // vadd.f32 q1, q1, q15
	WORD	$0xf2222d46 // vsub.f32 q1, q1, q3
	WORD	$0xf2f70570 // vshl.s32 q8, q8, #23
	WORD	$0xf3024d52 // vmul.f32 q2, q1, q1
	WORD	$0xf3b46c48 // vdup.32 q3, d8[0]
	WORD	$0xf3f42c49 // vdup.32 q9, d9[0]
	WORD	$0xf3a26168 // vmla.f32 q3, q1, d8[1]
	WORD	$0xf3e22169 // vmla.f32 q9, q1, d9[1]
	WORD	$0xf3446d54 // vmul.f32 q11, q2, q2
	WORD	$0xf2026dd4 // vmla.f32 q3, q9, q2
	WORD	$0xf3a661ca // vmla.f32 q3, q11, d10[0]
	WORD	$0xf3400dd6 // vmul.f32 q8, q8, q3
	WORD	$0xf3f42c4b // vdup.32 q9, d11[0]
	WORD	$0xf2400de2 // vadd.f32 q8, q8, q9
	WORD	$0xf3fb2560 // vrecpe.f32 q9, q8
	WORD	$0xf2404ff2 // vrecps.f32 q10, q8, q9
	WORD	$0xf3422df4 // vmul.f32 q9, q9, q10
	WORD	$0xf2404ff2 // vrecps.f32 q10, q8, q9
	WORD	$0xf3422df4 // vmul.f32 q9, q9, q10
	WORD	$0xf4606a8f // vld1.32 {d22-d23}, [r0]
	WORD	$0xf2406d72 // vmla.f32 q11, q0, q9
	WORD	$0xf4406a8d // vst1.32 {d22-d23}, [r0]!
	SUB.S	$1, R6
	BGT	glt_col

	MOVW	pwDeltaBytes+36(FP), R12
	ADD	R3, R0
	ADD	R12, R1
	ADD	R12, R2
	SUB.S	$1, R7
	BGT	glt_row
	RET

// func bnInRowsNEON(src, dst, scale, bias *float32, rows, srcDeltaBytes, dstDeltaBytes int)
TEXT ·bnInRowsNEON(SB), NOSPLIT, $0-28
	MOVW	src+0(FP), R0
	MOVW	dst+4(FP), R1
	MOVW	scale+8(FP), R8
	MOVW	bias+12(FP), R9
	MOVW	rows+16(FP), R4
	MOVW	srcDeltaBytes+20(FP), R5
	MOVW	dstDeltaBytes+24(FP), R6

bn32_row:
	MOVW	R8, R2
	MOVW	R9, R3
	MOVW	$16, R7           // 16 * 8 = 128 channels
bn32_col:
	WORD	$0xf420028d // vld1.32 {d0-d3}, [r0]!  (src q0,q1)
	WORD	$0xf422428d // vld1.32 {d4-d7}, [r2]!  (scale q2,q3)
	WORD	$0xf423828d // vld1.32 {d8-d11}, [r3]! (bias q4,q5)
	WORD	$0xf2008d54 // vmla.f32 q4, q0, q2
	WORD	$0xf202ad56 // vmla.f32 q5, q1, q3
	WORD	$0xf401828d // vst1.32 {d8-d11}, [r1]!
	SUB.S	$1, R7
	BGT	bn32_col

	ADD	R5, R0
	ADD	R6, R1
	SUB.S	$1, R4
	BGT	bn32_row
	RET
