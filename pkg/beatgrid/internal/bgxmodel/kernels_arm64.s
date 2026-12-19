//go:build arm64

#include "textflag.h"

// Verified ARM64 ASIMD + ARMv8.2-A DotProd encodings (aarch64-linux-gnu-as + objdump -d).
#define FMUL4S(m, n, d)             WORD $(0x6e20dc00 | ((m)<<16) | ((n)<<5) | (d))
#define FADD4S(m, n, d)             WORD $(0x4e20d400 | ((m)<<16) | ((n)<<5) | (d))
#define FSUB4S(m, n, d)             WORD $(0x4ea0d400 | ((m)<<16) | ((n)<<5) | (d))
#define FNEG4S(n, d)                WORD $(0x6ea0f800 | ((n)<<5) | (d))
#define FABS4S(n, d)                WORD $(0x4ea0f800 | ((n)<<5) | (d))
#define FMAX4S(m, n, d)             WORD $(0x4e20f400 | ((m)<<16) | ((n)<<5) | (d))
#define FMIN4S(m, n, d)             WORD $(0x4ea0f400 | ((m)<<16) | ((n)<<5) | (d))
#define FMAXNM4S(m, n, d)           WORD $(0x4e20c400 | ((m)<<16) | ((n)<<5) | (d))
#define FMAXNMV_S(n, d)             WORD $(0x6e30c800 | ((n)<<5) | (d))
#define FCVTZS4S(n, d)              WORD $(0x4ea1b800 | ((n)<<5) | (d))
#define FCVTNS4S(n, d)              WORD $(0x4e21a800 | ((n)<<5) | (d))
#define SCVTF4S(n, d)               WORD $(0x4e21d800 | ((n)<<5) | (d))
#define SQXTN4H(n, d)               WORD $(0x0e614800 | ((n)<<5) | (d))
#define SQXTN2_8H(n, d)             WORD $(0x4e614800 | ((n)<<5) | (d))
#define SQXTN8B(n, d)               WORD $(0x0e214800 | ((n)<<5) | (d))
#define SQXTN2_16B(n, d)            WORD $(0x4e214800 | ((n)<<5) | (d))
#define FRECPE4S(n, d)              WORD $(0x4ea1d800 | ((n)<<5) | (d))
#define FRECPS4S(m, n, d)           WORD $(0x4e20fc00 | ((m)<<16) | ((n)<<5) | (d))
#define TRN1_4S(m, n, d)            WORD $(0x4e802800 | ((m)<<16) | ((n)<<5) | (d))
#define TRN2_4S(m, n, d)            WORD $(0x4e806800 | ((m)<<16) | ((n)<<5) | (d))
#define TRN1_2D(m, n, d)            WORD $(0x4ec02800 | ((m)<<16) | ((n)<<5) | (d))
#define TRN2_2D(m, n, d)            WORD $(0x4ec06800 | ((m)<<16) | ((n)<<5) | (d))
// Indexed element ops: m MUST be in V0..V15.
#define FMLA4S_ELEM(d, n, m, idx)   WORD $(0x4f801000 | (((idx)&1)<<21) | (((idx)>>1)<<11) | ((m)<<16) | ((n)<<5) | (d))
#define SDOT4S_ELEM(d, n, m, idx)   WORD $(0x4f80e000 | (((idx)&1)<<21) | (((idx)>>1)<<11) | ((m)<<16) | ((n)<<5) | (d))

#define ZERO_V16_31 \
	VEOR	V16.B16, V16.B16, V16.B16; \
	VEOR	V17.B16, V17.B16, V17.B16; \
	VEOR	V18.B16, V18.B16, V18.B16; \
	VEOR	V19.B16, V19.B16, V19.B16; \
	VEOR	V20.B16, V20.B16, V20.B16; \
	VEOR	V21.B16, V21.B16, V21.B16; \
	VEOR	V22.B16, V22.B16, V22.B16; \
	VEOR	V23.B16, V23.B16, V23.B16; \
	VEOR	V24.B16, V24.B16, V24.B16; \
	VEOR	V25.B16, V25.B16, V25.B16; \
	VEOR	V26.B16, V26.B16, V26.B16; \
	VEOR	V27.B16, V27.B16, V27.B16; \
	VEOR	V28.B16, V28.B16, V28.B16; \
	VEOR	V29.B16, V29.B16, V29.B16; \
	VEOR	V30.B16, V30.B16, V30.B16; \
	VEOR	V31.B16, V31.B16, V31.B16

#define FMLA_8ROW_PAIR(w0, w1, idx) \
	FMLA4S_ELEM(16, w0, 8, idx);  FMLA4S_ELEM(17, w1, 8, idx); \
	FMLA4S_ELEM(18, w0, 9, idx);  FMLA4S_ELEM(19, w1, 9, idx); \
	FMLA4S_ELEM(20, w0, 10, idx); FMLA4S_ELEM(21, w1, 10, idx); \
	FMLA4S_ELEM(22, w0, 11, idx); FMLA4S_ELEM(23, w1, 11, idx); \
	FMLA4S_ELEM(24, w0, 12, idx); FMLA4S_ELEM(25, w1, 12, idx); \
	FMLA4S_ELEM(26, w0, 13, idx); FMLA4S_ELEM(27, w1, 13, idx); \
	FMLA4S_ELEM(28, w0, 14, idx); FMLA4S_ELEM(29, w1, 14, idx); \
	FMLA4S_ELEM(30, w0, 15, idx); FMLA4S_ELEM(31, w1, 15, idx)

#define SDOT_8ROW_PAIR(w0, w1) \
	SDOT4S_ELEM(16, w0, 2, 0); SDOT4S_ELEM(17, w1, 2, 0); \
	SDOT4S_ELEM(18, w0, 2, 1); SDOT4S_ELEM(19, w1, 2, 1); \
	SDOT4S_ELEM(20, w0, 2, 2); SDOT4S_ELEM(21, w1, 2, 2); \
	SDOT4S_ELEM(22, w0, 2, 3); SDOT4S_ELEM(23, w1, 2, 3); \
	SDOT4S_ELEM(24, w0, 3, 0); SDOT4S_ELEM(25, w1, 3, 0); \
	SDOT4S_ELEM(26, w0, 3, 1); SDOT4S_ELEM(27, w1, 3, 1); \
	SDOT4S_ELEM(28, w0, 3, 2); SDOT4S_ELEM(29, w1, 3, 2); \
	SDOT4S_ELEM(30, w0, 3, 3); SDOT4S_ELEM(31, w1, 3, 3)

#define SDOT_STORE_ROW(acc0, acc1, vAcc0, vAcc1, aReg, aIdx, ptr) \
	SCVTF4S(acc0, acc0); SCVTF4S(acc1, acc1); \
	VDUP	aReg.S[aIdx], V4.S4; \
	FMUL4S(0, 4, 5); FMUL4S(1, 4, 6); \
	FMUL4S(5, acc0, acc0); FMUL4S(6, acc1, acc1); \
	VST1.P	[vAcc0.S4], 16(ptr); \
	VST1	[vAcc1.S4], (ptr)

// func sgemmMicro8x8NEON64(a, w, c *float32, kPad, ldaBytes, ldcBytes int)
TEXT ·sgemmMicro8x8NEON64(SB), NOSPLIT, $0-48
	MOVD	a+0(FP), R0
	MOVD	w+8(FP), R9
	MOVD	kPad+24(FP), R11
	MOVD	ldaBytes+32(FP), R12
	ADD	R12, R0, R1
	ADD	R12, R1, R2
	ADD	R12, R2, R3
	ADD	R12, R3, R4
	ADD	R12, R4, R5
	ADD	R12, R5, R6
	ADD	R12, R6, R7
	LSR	$2, R11

	ZERO_V16_31

sg64_8x8_loop:
	VLD1.P	16(R0), [V8.S4]
	VLD1.P	16(R1), [V9.S4]
	VLD1.P	16(R2), [V10.S4]
	VLD1.P	16(R3), [V11.S4]
	VLD1.P	16(R4), [V12.S4]
	VLD1.P	16(R5), [V13.S4]
	VLD1.P	16(R6), [V14.S4]
	VLD1.P	16(R7), [V15.S4]

	VLD1.P	32(R9), [V0.S4, V1.S4]
	VLD1.P	32(R9), [V2.S4, V3.S4]
	FMLA_8ROW_PAIR(0, 1, 0)

	VLD1.P	32(R9), [V0.S4, V1.S4]
	FMLA_8ROW_PAIR(2, 3, 1)

	VLD1.P	32(R9), [V2.S4, V3.S4]
	FMLA_8ROW_PAIR(0, 1, 2)

	FMLA_8ROW_PAIR(2, 3, 3)

	SUBS	$1, R11
	BGT	sg64_8x8_loop

	MOVD	c+16(FP), R0
	MOVD	ldcBytes+40(FP), R12
	ADD	R12, R0, R1
	ADD	R12, R1, R2
	ADD	R12, R2, R3
	ADD	R12, R3, R4
	ADD	R12, R4, R5
	ADD	R12, R5, R6
	ADD	R12, R6, R7

	VST1.P	[V16.S4], 16(R0)
	VST1	[V17.S4], (R0)
	VST1.P	[V18.S4], 16(R1)
	VST1	[V19.S4], (R1)
	VST1.P	[V20.S4], 16(R2)
	VST1	[V21.S4], (R2)
	VST1.P	[V22.S4], 16(R3)
	VST1	[V23.S4], (R3)
	VST1.P	[V24.S4], 16(R4)
	VST1	[V25.S4], (R4)
	VST1.P	[V26.S4], 16(R5)
	VST1	[V27.S4], (R5)
	VST1.P	[V28.S4], 16(R6)
	VST1	[V29.S4], (R6)
	VST1.P	[V30.S4], 16(R7)
	VST1	[V31.S4], (R7)
	RET

// func sgemmMicro4x8NEON64(a, w, c *float32, kPad, ldaBytes, ldcBytes int)
TEXT ·sgemmMicro4x8NEON64(SB), NOSPLIT, $0-48
	MOVD	a+0(FP), R0
	MOVD	ldaBytes+32(FP), R12
	ADD	R12, R0, R1
	ADD	R12, R1, R2
	ADD	R12, R2, R3
	MOVD	w+8(FP), R4
	MOVD	kPad+24(FP), R9
	LSR	$2, R9

	VEOR	V16.B16, V16.B16, V16.B16
	VEOR	V17.B16, V17.B16, V17.B16
	VEOR	V18.B16, V18.B16, V18.B16
	VEOR	V19.B16, V19.B16, V19.B16
	VEOR	V20.B16, V20.B16, V20.B16
	VEOR	V21.B16, V21.B16, V21.B16
	VEOR	V22.B16, V22.B16, V22.B16
	VEOR	V23.B16, V23.B16, V23.B16

sg64_4x8_loop:
	VLD1.P	16(R0), [V8.S4]
	VLD1.P	16(R1), [V9.S4]
	VLD1.P	16(R2), [V10.S4]
	VLD1.P	16(R3), [V11.S4]

	VLD1.P	32(R4), [V0.S4, V1.S4]
	VLD1.P	32(R4), [V2.S4, V3.S4]
	FMLA4S_ELEM(16, 0, 8, 0);  FMLA4S_ELEM(17, 1, 8, 0)
	FMLA4S_ELEM(18, 0, 9, 0);  FMLA4S_ELEM(19, 1, 9, 0)
	FMLA4S_ELEM(20, 0, 10, 0); FMLA4S_ELEM(21, 1, 10, 0)
	FMLA4S_ELEM(22, 0, 11, 0); FMLA4S_ELEM(23, 1, 11, 0)

	VLD1.P	32(R4), [V0.S4, V1.S4]
	FMLA4S_ELEM(16, 2, 8, 1);  FMLA4S_ELEM(17, 3, 8, 1)
	FMLA4S_ELEM(18, 2, 9, 1);  FMLA4S_ELEM(19, 3, 9, 1)
	FMLA4S_ELEM(20, 2, 10, 1); FMLA4S_ELEM(21, 3, 10, 1)
	FMLA4S_ELEM(22, 2, 11, 1); FMLA4S_ELEM(23, 3, 11, 1)

	VLD1.P	32(R4), [V2.S4, V3.S4]
	FMLA4S_ELEM(16, 0, 8, 2);  FMLA4S_ELEM(17, 1, 8, 2)
	FMLA4S_ELEM(18, 0, 9, 2);  FMLA4S_ELEM(19, 1, 9, 2)
	FMLA4S_ELEM(20, 0, 10, 2); FMLA4S_ELEM(21, 1, 10, 2)
	FMLA4S_ELEM(22, 0, 11, 2); FMLA4S_ELEM(23, 1, 11, 2)

	FMLA4S_ELEM(16, 2, 8, 3);  FMLA4S_ELEM(17, 3, 8, 3)
	FMLA4S_ELEM(18, 2, 9, 3);  FMLA4S_ELEM(19, 3, 9, 3)
	FMLA4S_ELEM(20, 2, 10, 3); FMLA4S_ELEM(21, 3, 10, 3)
	FMLA4S_ELEM(22, 2, 11, 3); FMLA4S_ELEM(23, 3, 11, 3)

	SUBS	$1, R9
	BGT	sg64_4x8_loop

	MOVD	c+16(FP), R5
	MOVD	ldcBytes+40(FP), R12
	ADD	R12, R5, R6
	ADD	R12, R6, R7
	ADD	R12, R7, R8

	VST1.P	[V16.S4], 16(R5)
	VST1	[V17.S4], (R5)
	VST1.P	[V18.S4], 16(R6)
	VST1	[V19.S4], (R6)
	VST1.P	[V20.S4], 16(R7)
	VST1	[V21.S4], (R7)
	VST1.P	[V22.S4], 16(R8)
	VST1	[V23.S4], (R8)
	RET

// func sgemmMicro1x8NEON64(a, w, c *float32, kPad int)
TEXT ·sgemmMicro1x8NEON64(SB), NOSPLIT, $0-32
	MOVD	a+0(FP), R0
	MOVD	w+8(FP), R4
	MOVD	c+16(FP), R5
	MOVD	kPad+24(FP), R9
	LSR	$2, R9

	VEOR	V16.B16, V16.B16, V16.B16
	VEOR	V17.B16, V17.B16, V17.B16

sg64_1x8_loop:
	VLD1.P	16(R0), [V8.S4]
	VLD1.P	32(R4), [V0.S4, V1.S4]
	VLD1.P	32(R4), [V2.S4, V3.S4]
	FMLA4S_ELEM(16, 0, 8, 0); FMLA4S_ELEM(17, 1, 8, 0)
	VLD1.P	32(R4), [V0.S4, V1.S4]
	FMLA4S_ELEM(16, 2, 8, 1); FMLA4S_ELEM(17, 3, 8, 1)
	VLD1.P	32(R4), [V2.S4, V3.S4]
	FMLA4S_ELEM(16, 0, 8, 2); FMLA4S_ELEM(17, 1, 8, 2)
	FMLA4S_ELEM(16, 2, 8, 3); FMLA4S_ELEM(17, 3, 8, 3)

	SUBS	$1, R9
	BGT	sg64_1x8_loop

	VST1.P	[V16.S4], 16(R5)
	VST1	[V17.S4], (R5)
	RET

// func quantizeRowsF32ToI8NEON64(a *float32, qRows *int8, rowScales, coeffs *float32, m, ldaBytes, kPad int)
TEXT ·quantizeRowsF32ToI8NEON64(SB), NOSPLIT, $0-56
	MOVD	a+0(FP), R0
	MOVD	qRows+8(FP), R1
	MOVD	rowScales+16(FP), R2
	MOVD	coeffs+24(FP), R3
	MOVD	m+32(FP), R6
	MOVD	ldaBytes+40(FP), R7
	MOVD	kPad+48(FP), R8
	FMOVS	40(R3), F15       // 127.0
	VEOR	V14.B16, V14.B16, V14.B16 // zero

q8_row_loop:
	MOVD	R0, R4
	LSR	$4, R8, R9        // k16 chunks
	LSR	$2, R8, R10
	AND	$3, R10, R10      // tail k4 chunks (0..3)
	VEOR	V0.B16, V0.B16, V0.B16

	CBZ	R9, q8_max_tail
q8_max_16:
	VLD1.P	64(R4), [V4.S4, V5.S4, V6.S4, V7.S4]
	FABS4S(4, 4); FABS4S(5, 5); FABS4S(6, 6); FABS4S(7, 7)
	FMAXNM4S(4, 0, 0)
	FMAXNM4S(5, 0, 0)
	FMAXNM4S(6, 0, 0)
	FMAXNM4S(7, 0, 0)
	SUBS	$1, R9
	BGT	q8_max_16

q8_max_tail:
	CBZ	R10, q8_max_done
q8_max_4:
	VLD1.P	16(R4), [V4.S4]
	FABS4S(4, 4)
	FMAXNM4S(4, 0, 0)
	SUBS	$1, R10
	BGT	q8_max_4

q8_max_done:
	FMAXNMV_S(0, 0)
	FCMPS	F14, F0
	BLE	q8_zero_row
	FDIVS	F15, F0, F1       // scale = maxAbs / 127.0
	FDIVS	F0, F15, F2       // invScale = 127.0 / maxAbs
	FMOVS	F1, (R2)
	ADD	$4, R2
	VDUP	V2.S[0], V1.S4
	B	q8_quant_pass

q8_zero_row:
	MOVW	ZR, (R2)
	ADD	$4, R2
	VEOR	V1.B16, V1.B16, V1.B16

q8_quant_pass:
	MOVD	R0, R4
	MOVD	R1, R5
	LSR	$4, R8, R9
	LSR	$2, R8, R10
	AND	$3, R10, R10

	CBZ	R9, q8_q_tail
q8_q_16:
	VLD1.P	64(R4), [V4.S4, V5.S4, V6.S4, V7.S4]
	FMUL4S(1, 4, 4); FMUL4S(1, 5, 5); FMUL4S(1, 6, 6); FMUL4S(1, 7, 7)
	FCVTNS4S(4, 4); FCVTNS4S(5, 5); FCVTNS4S(6, 6); FCVTNS4S(7, 7)
	SQXTN4H(4, 4); SQXTN2_8H(5, 4)
	SQXTN4H(6, 6); SQXTN2_8H(7, 6)
	SQXTN8B(4, 4); SQXTN2_16B(6, 4)
	VST1.P	[V4.B16], 16(R5)
	SUBS	$1, R9
	BGT	q8_q_16

q8_q_tail:
	CBZ	R10, q8_next_row
q8_q_4:
	VLD1.P	16(R4), [V4.S4]
	FMUL4S(1, 4, 4)
	FCVTNS4S(4, 4)
	SQXTN4H(4, 4)
	SQXTN8B(4, 4)
	VMOV	V4.S[0], R11
	MOVW	R11, (R5)
	ADD	$4, R5
	SUBS	$1, R10
	BGT	q8_q_4

q8_next_row:
	ADD	R7, R0
	ADD	R8, R1
	SUBS	$1, R6
	BGT	q8_row_loop
	RET

// func packRowsI8To8x4NEON64(qRows, aPacked *int8, m8, k4, qRowStrideBytes int)
TEXT ·packRowsI8To8x4NEON64(SB), NOSPLIT, $0-40
	MOVD	qRows+0(FP), R10
	MOVD	aPacked+8(FP), R9
	MOVD	m8+16(FP), R11
	MOVD	k4+24(FP), R12
	MOVD	qRowStrideBytes+32(FP), R13
	LSL	$3, R13, R14      // 8 * qRowStrideBytes

p8_block:
	MOVD	R10, R0
	ADD	R13, R0, R1
	ADD	R13, R1, R2
	ADD	R13, R2, R3
	ADD	R13, R3, R4
	ADD	R13, R4, R5
	ADD	R13, R5, R6
	ADD	R13, R6, R7

	LSR	$2, R12, R15      // k16 blocks
	CBZ	R15, p8_tail_check

p8_k16_loop:
	VLD1.P	16(R0), [V0.B16]
	VLD1.P	16(R1), [V1.B16]
	VLD1.P	16(R2), [V2.B16]
	VLD1.P	16(R3), [V3.B16]
	VLD1.P	16(R4), [V4.B16]
	VLD1.P	16(R5), [V5.B16]
	VLD1.P	16(R6), [V6.B16]
	VLD1.P	16(R7), [V7.B16]

	TRN1_4S(1, 0, 8);  TRN2_4S(1, 0, 9)
	TRN1_4S(3, 2, 10); TRN2_4S(3, 2, 11)
	TRN1_2D(10, 8, 16)
	TRN1_2D(11, 9, 18)
	TRN2_2D(10, 8, 20)
	TRN2_2D(11, 9, 22)

	TRN1_4S(5, 4, 8);  TRN2_4S(5, 4, 9)
	TRN1_4S(7, 6, 10); TRN2_4S(7, 6, 11)
	TRN1_2D(10, 8, 17)
	TRN1_2D(11, 9, 19)
	TRN2_2D(10, 8, 21)
	TRN2_2D(11, 9, 23)

	VST1.P	[V16.B16, V17.B16], 32(R9)
	VST1.P	[V18.B16, V19.B16], 32(R9)
	VST1.P	[V20.B16, V21.B16], 32(R9)
	VST1.P	[V22.B16, V23.B16], 32(R9)

	SUBS	$1, R15
	BGT	p8_k16_loop

p8_tail_check:
	AND	$3, R12, R15
	CBZ	R15, p8_next_block

p8_tail_loop:
	MOVW	(R0), R8; ADD $4, R0; MOVW R8, 0(R9)
	MOVW	(R1), R8; ADD $4, R1; MOVW R8, 4(R9)
	MOVW	(R2), R8; ADD $4, R2; MOVW R8, 8(R9)
	MOVW	(R3), R8; ADD $4, R3; MOVW R8, 12(R9)
	MOVW	(R4), R8; ADD $4, R4; MOVW R8, 16(R9)
	MOVW	(R5), R8; ADD $4, R5; MOVW R8, 20(R9)
	MOVW	(R6), R8; ADD $4, R6; MOVW R8, 24(R9)
	MOVW	(R7), R8; ADD $4, R7; MOVW R8, 28(R9)
	ADD	$32, R9
	SUBS	$1, R15
	BGT	p8_tail_loop

p8_next_block:
	ADD	R14, R10
	SUBS	$1, R11
	BGT	p8_block
	RET

// func gemmI8Micro8x8SDOT64(aPacked, wPacked *int8, c *float32, k4, ldcBytes int, aScales, wScales *float32)
TEXT ·gemmI8Micro8x8SDOT64(SB), NOSPLIT, $0-56
	MOVD	aPacked+0(FP), R0
	MOVD	wPacked+8(FP), R1
	MOVD	k4+24(FP), R9

	ZERO_V16_31

sdot64_8x8_loop:
	VLD1.P	32(R0), [V2.B16, V3.B16]
	VLD1.P	32(R1), [V0.B16, V1.B16]
	SDOT_8ROW_PAIR(0, 1)
	SUBS	$1, R9
	BGT	sdot64_8x8_loop

	MOVD	aScales+40(FP), R2
	MOVD	wScales+48(FP), R3
	VLD1	(R2), [V2.S4, V3.S4]
	VLD1	(R3), [V0.S4, V1.S4]

	MOVD	c+16(FP), R0
	MOVD	ldcBytes+32(FP), R12
	ADD	R12, R0, R1
	ADD	R12, R1, R2
	ADD	R12, R2, R3
	ADD	R12, R3, R4
	ADD	R12, R4, R5
	ADD	R12, R5, R6
	ADD	R12, R6, R7

	SDOT_STORE_ROW(16, 17, V16, V17, V2, 0, R0)
	SDOT_STORE_ROW(18, 19, V18, V19, V2, 1, R1)
	SDOT_STORE_ROW(20, 21, V20, V21, V2, 2, R2)
	SDOT_STORE_ROW(22, 23, V22, V23, V2, 3, R3)
	SDOT_STORE_ROW(24, 25, V24, V25, V3, 0, R4)
	SDOT_STORE_ROW(26, 27, V26, V27, V3, 1, R5)
	SDOT_STORE_ROW(28, 29, V28, V29, V3, 2, R6)
	SDOT_STORE_ROW(30, 31, V30, V31, V3, 3, R7)
	RET

// func gemmI8Micro1x8SDOT64(qRow, wPacked *int8, c *float32, k4 int, aScale, wScales *float32)
TEXT ·gemmI8Micro1x8SDOT64(SB), NOSPLIT, $0-48
	MOVD	qRow+0(FP), R0
	MOVD	wPacked+8(FP), R1
	MOVD	c+16(FP), R2
	MOVD	k4+24(FP), R9

	VEOR	V16.B16, V16.B16, V16.B16
	VEOR	V17.B16, V17.B16, V17.B16

sdot64_1x8_loop:
	MOVWU	(R0), R10
	ADD	$4, R0
	VDUP	R10, V2.S4
	VLD1.P	32(R1), [V0.B16, V1.B16]
	SDOT4S_ELEM(16, 0, 2, 0)
	SDOT4S_ELEM(17, 1, 2, 0)
	SUBS	$1, R9
	BGT	sdot64_1x8_loop

	MOVD	aScale+32(FP), R3
	MOVD	wScales+40(FP), R4
	FMOVS	(R3), F2
	VDUP	V2.S[0], V2.S4
	VLD1	(R4), [V0.S4, V1.S4]
	SCVTF4S(16, 16)
	SCVTF4S(17, 17)
	FMUL4S(0, 2, 0)
	FMUL4S(1, 2, 1)
	FMUL4S(0, 16, 16)
	FMUL4S(1, 17, 17)
	VST1.P	[V16.S4], 16(R2)
	VST1	[V17.S4], (R2)
	RET

// func diagSSMFwdTiledNEON64(x, buf, params, state *float32, T, hVec4, hPadBytes int)
// Processes T frames in L1-resident tiles of up to 128 frames, outer-channel loop per tile
// so all 8 SSM param vectors + (sr, si) stay pinned in V6..V15 across the entire tile.
TEXT ·diagSSMFwdTiledNEON64(SB), NOSPLIT, $0-56
	MOVD	x+0(FP), R0
	MOVD	buf+8(FP), R1
	MOVD	params+16(FP), R2
	MOVD	state+24(FP), R3
	MOVD	T+32(FP), R4
	MOVD	hVec4+40(FP), R5
	MOVD	hPadBytes+48(FP), R6

ssm_fwd_tile:
	CMP	$128, R4
	MOVD	$128, R7
	CSEL	LT, R4, R7, R7    // tb = min(128, remT)

	MOVD	R2, R8            // pPtr
	MOVD	R3, R9            // stPtr
	MOVD	R0, R10           // xColStart
	MOVD	R1, R11           // bufColStart
	MOVD	R5, R12           // vCnt

ssm_fwd_ch:
	VLD1.P	32(R8), [V8.S4, V9.S4]    // bnS, bnB
	VLD1.P	32(R8), [V10.S4, V11.S4]  // ar, ai
	VLD1.P	32(R8), [V12.S4, V13.S4]  // gam, cr
	VLD1.P	32(R8), [V14.S4, V15.S4]  // ci, skip
	VLD1	(R9), [V6.S4, V7.S4]      // sr, si

	MOVD	R10, R13
	MOVD	R11, R14
	MOVD	R7, R15

ssm_fwd_t:
	VLD1	(R13), [V0.S4]
	ADD	R6, R13
	VORR	V9.B16, V9.B16, V5.B16    // bnB
	VFMLA	V8.S4, V0.S4, V5.S4       // u = x*bnS + bnB

	FMUL4S(6, 10, 1)                  // ar*sr
	VFMLS	V7.S4, V11.S4, V1.S4      // ar*sr - ai*si
	VFMLA	V5.S4, V12.S4, V1.S4      // nsr

	FMUL4S(6, 11, 2)                  // ai*sr
	VFMLA	V7.S4, V10.S4, V2.S4      // nsi

	VORR	V1.B16, V1.B16, V6.B16
	VORR	V2.B16, V2.B16, V7.B16

	FMUL4S(1, 13, 3)                  // cr*nsr
	VFMLS	V2.S4, V14.S4, V3.S4      // cr*nsr - ci*nsi
	VFMLA	V5.S4, V15.S4, V3.S4      // y
	VST1	[V3.S4], (R14)
	ADD	R6, R14

	SUBS	$1, R15
	BGT	ssm_fwd_t

	VST1.P	[V6.S4, V7.S4], 32(R9)
	ADD	$16, R10
	ADD	$16, R11
	SUBS	$1, R12
	BGT	ssm_fwd_ch

	MUL	R6, R7, R13
	ADD	R13, R0
	ADD	R13, R1
	SUBS	R7, R4
	BGT	ssm_fwd_tile
	RET

// func diagSSMBwdTiledNEON64(xEnd, bufEnd, params, state *float32, T, hVec4, hPadBytes int)
TEXT ·diagSSMBwdTiledNEON64(SB), NOSPLIT, $0-56
	MOVD	xEnd+0(FP), R0
	MOVD	bufEnd+8(FP), R1
	MOVD	params+16(FP), R2
	MOVD	state+24(FP), R3
	MOVD	T+32(FP), R4
	MOVD	hVec4+40(FP), R5
	MOVD	hPadBytes+48(FP), R6

ssm_bwd_tile:
	CMP	$128, R4
	MOVD	$128, R7
	CSEL	LT, R4, R7, R7

	MOVD	R2, R8
	MOVD	R3, R9
	MOVD	R0, R10
	MOVD	R1, R11
	MOVD	R5, R12

ssm_bwd_ch:
	VLD1.P	32(R8), [V8.S4, V9.S4]
	VLD1.P	32(R8), [V10.S4, V11.S4]
	VLD1.P	32(R8), [V12.S4, V13.S4]
	VLD1.P	32(R8), [V14.S4, V15.S4]
	VLD1	(R9), [V6.S4, V7.S4]

	MOVD	R10, R13
	MOVD	R11, R14
	MOVD	R7, R15

ssm_bwd_t:
	VLD1	(R13), [V0.S4]
	SUB	R6, R13
	VORR	V9.B16, V9.B16, V5.B16
	VFMLA	V8.S4, V0.S4, V5.S4

	FMUL4S(6, 10, 1)
	VFMLS	V7.S4, V11.S4, V1.S4
	VFMLA	V5.S4, V12.S4, V1.S4

	FMUL4S(6, 11, 2)
	VFMLA	V7.S4, V10.S4, V2.S4

	VORR	V1.B16, V1.B16, V6.B16
	VORR	V2.B16, V2.B16, V7.B16

	FMUL4S(1, 13, 3)
	VFMLS	V2.S4, V14.S4, V3.S4
	VFMLA	V5.S4, V15.S4, V3.S4
	VLD1	(R14), [V4.S4]
	FADD4S(4, 3, 3)
	VST1	[V3.S4], (R14)
	SUB	R6, R14

	SUBS	$1, R15
	BGT	ssm_bwd_t

	VST1.P	[V6.S4, V7.S4], 32(R9)
	ADD	$16, R10
	ADD	$16, R11
	SUBS	$1, R12
	BGT	ssm_bwd_ch

	MUL	R6, R7, R13
	SUB	R13, R0
	SUB	R13, R1
	SUBS	R7, R4
	BGT	ssm_bwd_tile
	RET

// Expand activation constants once into V16..V28.
#define LOAD_ACT \
	VLD1 (R3), [V28.S4, V29.S4, V30.S4, V31.S4]; \
	VDUP V28.S[0], V16.S4; \
	VDUP V28.S[1], V17.S4; \
	VDUP V28.S[2], V18.S4; \
	VDUP V28.S[3], V19.S4; \
	VDUP V29.S[0], V20.S4; \
	VDUP V29.S[1], V21.S4; \
	VDUP V29.S[2], V22.S4; \
	VDUP V29.S[3], V23.S4; \
	VDUP V30.S[0], V24.S4; \
	VDUP V30.S[1], V25.S4; \
	VDUP V30.S[2], V26.S4; \
	VDUP V30.S[3], V27.S4; \
	VDUP V31.S[0], V28.S4

#define EXP_NEG \
	FNEG4S(1, 1); \
	FMAX4S(23, 1, 1); \
	FMIN4S(24, 1, 1); \
	FMUL4S(21, 1, 1); \
	FADD4S(25, 1, 2); \
	FCVTZS4S(2, 2); \
	SCVTF4S(2, 3); \
	FADD4S(26, 1, 1); \
	FSUB4S(3, 1, 1); \
	VSHL $23, V2.S4, V2.S4; \
	VORR V16.B16, V16.B16, V3.B16; \
	VORR V18.B16, V18.B16, V4.B16; \
	FMUL4S(1, 1, 29); \
	VFMLA V17.S4, V1.S4, V3.S4; \
	VFMLA V19.S4, V1.S4, V4.S4; \
	FMUL4S(29, 29, 30); \
	VFMLA V29.S4, V4.S4, V3.S4; \
	VFMLA V30.S4, V20.S4, V3.S4; \
	FMUL4S(3, 2, 2)

#define GATE \
	EXP_NEG; \
	FADD4S(22, 2, 2); \
	FRECPE4S(2, 3); \
	FRECPS4S(3, 2, 4); \
	FMUL4S(4, 3, 3); \
	FRECPS4S(3, 2, 4); \
	FMUL4S(4, 3, 3); \
	FMUL4S(3, 0, 0)

#define GELU \
	FMUL4S(0, 0, 1); \
	VORR V27.B16, V27.B16, V2.B16; \
	VFMLA V28.S4, V1.S4, V2.S4; \
	FMUL4S(0, 2, 1); \
	GATE

// Dual-pipe sigmoid(V1)->V3 and sigmoid(V6)->V8 using Estrin+VFMLA.
// Clobbers V1..V4, V6..V9, V14..V15, V29..V30. Preserves V0, V5, V10..V13, V16..V28, V31.
#define SIG2 \
	FNEG4S(1, 1);       FNEG4S(6, 6); \
	FMAX4S(23, 1, 1);   FMAX4S(23, 6, 6); \
	FMIN4S(24, 1, 1);   FMIN4S(24, 6, 6); \
	FMUL4S(21, 1, 1);   FMUL4S(21, 6, 6); \
	FADD4S(25, 1, 2);   FADD4S(25, 6, 7); \
	FCVTZS4S(2, 2);     FCVTZS4S(7, 7); \
	SCVTF4S(2, 3);      SCVTF4S(7, 8); \
	FADD4S(26, 1, 1);   FADD4S(26, 6, 6); \
	FSUB4S(3, 1, 1);    FSUB4S(8, 6, 6); \
	VSHL $23, V2.S4, V2.S4; VSHL $23, V7.S4, V7.S4; \
	VORR V16.B16, V16.B16, V3.B16; VORR V16.B16, V16.B16, V8.B16; \
	VORR V18.B16, V18.B16, V4.B16; VORR V18.B16, V18.B16, V9.B16; \
	FMUL4S(1, 1, 14);   FMUL4S(6, 6, 29); \
	VFMLA V17.S4, V1.S4, V3.S4;    VFMLA V17.S4, V6.S4, V8.S4; \
	VFMLA V19.S4, V1.S4, V4.S4;    VFMLA V19.S4, V6.S4, V9.S4; \
	FMUL4S(14, 14, 15); FMUL4S(29, 29, 30); \
	VFMLA V14.S4, V4.S4, V3.S4;    VFMLA V29.S4, V9.S4, V8.S4; \
	VFMLA V15.S4, V20.S4, V3.S4;   VFMLA V30.S4, V20.S4, V8.S4; \
	FMUL4S(3, 2, 2);    FMUL4S(8, 7, 7); \
	FADD4S(22, 2, 2);   FADD4S(22, 7, 7); \
	FRECPE4S(2, 3);     FRECPE4S(7, 8); \
	FRECPS4S(3, 2, 4);  FRECPS4S(8, 7, 9); \
	FMUL4S(4, 3, 3);    FMUL4S(9, 8, 8); \
	FRECPS4S(3, 2, 4);  FRECPS4S(8, 7, 9); \
	FMUL4S(4, 3, 3);    FMUL4S(9, 8, 8)

// Dual-pipe GELU processing V0 and V5 simultaneously.
#define GELU2 \
	FMUL4S(0, 0, 1);    FMUL4S(5, 5, 6); \
	VORR V27.B16, V27.B16, V2.B16; VORR V27.B16, V27.B16, V7.B16; \
	VFMLA V28.S4, V1.S4, V2.S4;    VFMLA V28.S4, V6.S4, V7.S4; \
	FMUL4S(0, 2, 1);    FMUL4S(5, 7, 6); \
	SIG2; \
	FMUL4S(3, 0, 0);    FMUL4S(8, 5, 5)

// func diagSSMBwdGeluTiledNEON64(xEnd, bufEnd, params, state, coeffs *float32, T, hVec4, hPadBytes int)
// Fuses backward DiagSSM + add-to-buf + GELU with all 13 GELU constants (V16..V28),
// 8 SSM params (V8..V15), and state (V6..V7) pinned simultaneously across L1 tiles.
TEXT ·diagSSMBwdGeluTiledNEON64(SB), NOSPLIT, $0-64
	MOVD	coeffs+32(FP), R3
	LOAD_ACT

	MOVD	xEnd+0(FP), R0
	MOVD	bufEnd+8(FP), R1
	MOVD	params+16(FP), R2
	MOVD	state+24(FP), R3
	MOVD	T+40(FP), R4
	MOVD	hVec4+48(FP), R5
	MOVD	hPadBytes+56(FP), R6

ssm_bg_tile:
	CMP	$128, R4
	MOVD	$128, R7
	CSEL	LT, R4, R7, R7

	MOVD	R2, R8
	MOVD	R3, R9
	MOVD	R0, R10
	MOVD	R1, R11
	MOVD	R5, R12

ssm_bg_ch:
	VLD1.P	32(R8), [V8.S4, V9.S4]
	VLD1.P	32(R8), [V10.S4, V11.S4]
	VLD1.P	32(R8), [V12.S4, V13.S4]
	VLD1.P	32(R8), [V14.S4, V15.S4]
	VLD1	(R9), [V6.S4, V7.S4]

	MOVD	R10, R13
	MOVD	R11, R14
	MOVD	R7, R15

ssm_bg_t:
	VLD1	(R13), [V0.S4]
	SUB	R6, R13
	VORR	V9.B16, V9.B16, V5.B16
	VFMLA	V8.S4, V0.S4, V5.S4

	FMUL4S(6, 10, 1)
	VFMLS	V7.S4, V11.S4, V1.S4
	VFMLA	V5.S4, V12.S4, V1.S4

	FMUL4S(6, 11, 2)
	VFMLA	V7.S4, V10.S4, V2.S4

	VORR	V1.B16, V1.B16, V6.B16
	VORR	V2.B16, V2.B16, V7.B16

	FMUL4S(1, 13, 3)
	VFMLS	V2.S4, V14.S4, V3.S4
	VFMLA	V5.S4, V15.S4, V3.S4    // V3 = y
	VLD1	(R14), [V0.S4]
	FADD4S(3, 0, 0)                 // V0 = buf + y
	GELU                            // V0 = gelu(buf + y), preserves V6..V28
	VST1	[V0.S4], (R14)
	SUB	R6, R14

	SUBS	$1, R15
	BGT	ssm_bg_t

	VST1.P	[V6.S4, V7.S4], 32(R9)
	ADD	$16, R10
	ADD	$16, R11
	SUBS	$1, R12
	BGT	ssm_bg_ch

	MUL	R6, R7, R13
	SUB	R13, R0
	SUB	R13, R1
	SUBS	R7, R4
	BGT	ssm_bg_tile
	RET

// func geluInplaceNEON64(x, coeffs *float32, n4 int)
TEXT ·geluInplaceNEON64(SB), NOSPLIT, $0-24
	MOVD	x+0(FP), R0
	MOVD	coeffs+8(FP), R3
	MOVD	n4+16(FP), R2
	LOAD_ACT
	LSR	$1, R2, R4
	CBZ	R4, gelu64_tail
gelu64_loop2:
	VLD1	(R0), [V0.S4, V1.S4]
	VORR	V1.B16, V1.B16, V5.B16
	GELU2
	VST1.P	[V0.S4], 16(R0)
	VST1.P	[V5.S4], 16(R0)
	SUBS	$1, R4
	BGT	gelu64_loop2
gelu64_tail:
	TST	$1, R2
	BEQ	gelu64_done
	VLD1	(R0), [V0.S4]
	GELU
	VST1.P	[V0.S4], 16(R0)
gelu64_done:
	RET

// func addBiasGeluRowsNEON64(data, bias, coeffs *float32, rows, cols4, deltaRowBytes int)
TEXT ·addBiasGeluRowsNEON64(SB), NOSPLIT, $0-48
	MOVD	data+0(FP), R0
	MOVD	bias+8(FP), R8
	MOVD	coeffs+16(FP), R3
	MOVD	rows+24(FP), R2
	MOVD	cols4+32(FP), R9
	MOVD	deltaRowBytes+40(FP), R7
	LOAD_ACT
abg64_row:
	MOVD	R8, R1
	LSR	$1, R9, R6
	CBZ	R6, abg64_tail
abg64_col2:
	VLD1	(R0), [V0.S4, V1.S4]
	VORR	V1.B16, V1.B16, V5.B16
	VLD1.P	32(R1), [V1.S4, V2.S4]
	FADD4S(1, 0, 0)
	FADD4S(2, 5, 5)
	GELU2
	VST1.P	[V0.S4], 16(R0)
	VST1.P	[V5.S4], 16(R0)
	SUBS	$1, R6
	BGT	abg64_col2

abg64_tail:
	TST	$1, R9
	BEQ	abg64_next_row
	VLD1	(R0), [V0.S4]
	VLD1.P	16(R1), [V1.S4]
	FADD4S(1, 0, 0)
	GELU
	VST1.P	[V0.S4], 16(R0)

abg64_next_row:
	ADD	R7, R0
	SUBS	$1, R2
	BGT	abg64_row
	RET

// func gluResidualNEON64(x, oA, oG, bA, bG, coeffs *float32, n4 int)
TEXT ·gluResidualNEON64(SB), NOSPLIT, $0-56
	MOVD	x+0(FP), R0
	MOVD	oA+8(FP), R1
	MOVD	oG+16(FP), R2
	MOVD	bA+24(FP), R4
	MOVD	bG+32(FP), R5
	MOVD	coeffs+40(FP), R3
	MOVD	n4+48(FP), R6
	LOAD_ACT
glu64_loop:
	VLD1.P	16(R1), [V0.S4]
	VLD1.P	16(R4), [V2.S4]
	VLD1.P	16(R2), [V1.S4]
	VLD1.P	16(R5), [V3.S4]
	VLD1	(R0), [V5.S4]
	FADD4S(2, 0, 0)
	FADD4S(3, 1, 1)
	GATE
	FADD4S(0, 5, 5)
	VST1.P	[V5.S4], 16(R0)
	SUBS	$1, R6
	BGT	glu64_loop
	RET

// func gluResidualTileNEON64(x, oA, oG, bA, bG, coeffs *float32, tb, h4, xDeltaBytes, pwDeltaBytes int)
// Batches all tb rows per tile in one call so LOAD_ACT happens once.
TEXT ·gluResidualTileNEON64(SB), NOSPLIT, $0-80
	MOVD	coeffs+40(FP), R3
	LOAD_ACT

	MOVD	x+0(FP), R0
	MOVD	oA+8(FP), R1
	MOVD	oG+16(FP), R2
	MOVD	bA+24(FP), R8
	MOVD	bG+32(FP), R9
	MOVD	tb+48(FP), R10
	MOVD	h4+56(FP), R11
	MOVD	xDeltaBytes+64(FP), R12
	MOVD	pwDeltaBytes+72(FP), R13

glt64_row:
	MOVD	R8, R4
	MOVD	R9, R5
	LSR	$1, R11, R6
	CBZ	R6, glt64_tail
glt64_col2:
	VLD1.P	32(R1), [V0.S4, V1.S4]
	VORR	V1.B16, V1.B16, V5.B16
	VLD1.P	32(R4), [V2.S4, V3.S4]
	FADD4S(2, 0, 0)
	FADD4S(3, 5, 5)
	VLD1.P	32(R2), [V1.S4, V2.S4]
	VORR	V2.B16, V2.B16, V6.B16
	VLD1.P	32(R5), [V2.S4, V3.S4]
	FADD4S(2, 1, 1)
	FADD4S(3, 6, 6)
	VLD1	(R0), [V10.S4, V11.S4]
	SIG2
	VFMLA	V0.S4, V3.S4, V10.S4
	VFMLA	V5.S4, V8.S4, V11.S4
	VST1.P	[V10.S4, V11.S4], 32(R0)
	SUBS	$1, R6
	BGT	glt64_col2

glt64_tail:
	TST	$1, R11
	BEQ	glt64_next_row
	VLD1.P	16(R1), [V0.S4]
	VLD1.P	16(R4), [V6.S4]
	VLD1.P	16(R2), [V1.S4]
	VLD1.P	16(R5), [V7.S4]
	VLD1	(R0), [V5.S4]
	FADD4S(6, 0, 0)
	FADD4S(7, 1, 1)
	GATE
	FADD4S(0, 5, 5)
	VST1.P	[V5.S4], 16(R0)

glt64_next_row:
	ADD	R12, R0
	ADD	R13, R1
	ADD	R13, R2
	SUBS	$1, R10
	BGT	glt64_row
	RET

// func bnInRowsNEON64(src, dst, scale, bias *float32, rows, srcDeltaBytes, dstDeltaBytes int)
TEXT ·bnInRowsNEON64(SB), NOSPLIT, $0-56
	MOVD	src+0(FP), R0
	MOVD	dst+8(FP), R1
	MOVD	scale+16(FP), R8
	MOVD	bias+24(FP), R9
	MOVD	rows+32(FP), R4
	MOVD	srcDeltaBytes+40(FP), R5
	MOVD	dstDeltaBytes+48(FP), R6

bn64_row:
	MOVD	R8, R2
	MOVD	R9, R3
	MOVD	$8, R7            // 8 * 16 = 128 channels
bn64_col:
	VLD1.P	64(R0), [V0.S4, V1.S4, V2.S4, V3.S4]
	VLD1.P	64(R2), [V4.S4, V5.S4, V6.S4, V7.S4]
	VLD1.P	64(R3), [V8.S4, V9.S4, V10.S4, V11.S4]
	VFMLA	V4.S4, V0.S4, V8.S4
	VFMLA	V5.S4, V1.S4, V9.S4
	VFMLA	V6.S4, V2.S4, V10.S4
	VFMLA	V7.S4, V3.S4, V11.S4
	VST1.P	[V8.S4, V9.S4, V10.S4, V11.S4], 64(R1)
	SUBS	$1, R7
	BGT	bn64_col

	ADD	R5, R0
	ADD	R6, R1
	SUBS	$1, R4
	BGT	bn64_row
	RET
