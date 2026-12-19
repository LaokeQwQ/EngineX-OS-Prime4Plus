#include "textflag.h"
TEXT ·monoPeakNEON(SB), NOSPLIT, $0-20
	MOVW p+0(FP), R0
	MOVW s+4(FP), R1
	MOVW samples_base+8(FP), R2
	MOVW samples_len+12(FP), R3
	WORD $0xe3530000 // cmp r3, #0
	WORD $0x0a000023 // beq 98 <.text+0x98>
	WORD $0xe3a04000 // mov r4, #0
	WORD $0xe1a05001 // mov r5, r1
	WORD $0xf425028d // vld1.32 {d0-d3}, [r5]!
	WORD $0xf425428d // vld1.32 {d4-d7}, [r5]!
	WORD $0xf425828d // vld1.32 {d8-d11}, [r5]!
	WORD $0xf425c28d // vld1.32 {d12-d15}, [r5]!
	WORD $0xf465028d // vld1.32 {d16-d19}, [r5]!
	WORD $0xf465428d // vld1.32 {d20-d23}, [r5]!
	WORD $0xf4658a8d // vld1.32 {d24-d25}, [r5]!
	WORD $0xf460aa8f // vld1.32 {d26-d27}, [r0]
	WORD $0xf4e2ecad // vld1.32 {d30[]-d31[]}, [r2]!
	WORD $0xf340cd7e // vmul.f32 q14, q0, q15
	WORD $0xf24ccdca // vadd.f32 q14, q14, q5
	WORD $0xf302ad7e // vmul.f32 q5, q1, q15
	WORD $0xf226ad7c // vmls.f32 q5, q3, q14
	WORD $0xf20aad4c // vadd.f32 q5, q5, q6
	WORD $0xf304cd7e // vmul.f32 q6, q2, q15
	WORD $0xf228cd7c // vmls.f32 q6, q4, q14
	WORD $0xf3f9e76c // vabs.f32 q15, q14
	WORD $0xee2e4b90 // vmov.32 d30[1], r4
	WORD $0xf24aafee // vmax.f32 q13, q13, q15
	WORD $0xf34eed7c // vmul.f32 q15, q7, q14
	WORD $0xf24eede6 // vadd.f32 q15, q15, q11
	WORD $0xf3426dfe // vmul.f32 q11, q9, q15
	WORD $0xf2686de6 // vsub.f32 q11, q12, q11
	WORD $0xf3408dfc // vmul.f32 q12, q8, q14
	WORD $0xf2648dfe // vmls.f32 q12, q10, q15
	WORD $0xf3f9e76e // vabs.f32 q15, q15
	WORD $0xf24aafee // vmax.f32 q13, q13, q15
	WORD $0xe2533001 // subs r3, r3, #1
	WORD $0x1affffea // bne 30 <.text+0x30>
	WORD $0xe2815050 // add r5, r1, #80 @ 0x50
	WORD $0xf405a28f // vst1.32 {d10-d13}, [r5]
	WORD $0xe28150b0 // add r5, r1, #176 @ 0xb0
	WORD $0xf445628f // vst1.32 {d22-d25}, [r5]
	WORD $0xf440aa8f // vst1.32 {d26-d27}, [r0]
	RET

// Single-pass bit-exact 3-band VFP64 overview matching Go armv7 VFPv3 rounding (unfused vmla/vmls/vmul/vadd).
TEXT ·overviewAll3BandsVFP64(SB), NOSPLIT, $0-32
	MOVW	stats+0(FP), R0
	MOVW	low+4(FP), R1
	MOVW	midHP+8(FP), R2
	MOVW	midLP+12(FP), R3
	MOVW	high+16(FP), R4
	MOVW	samples_base+20(FP), R5
	MOVW	samples_len+24(FP), R6
	CMP	$0, R6
	BLE	ov32_done

	WORD	$0xec900b08 // vldmia r0, {d0-d3}      (sl, sm, sh, ah)
	WORD	$0xecd10b0a // vldmia r1, {d16-d20}    (low.b0..a2)
	WORD	$0xe2817028 // add r7, r1, #40
	WORD	$0xec974b04 // vldmia r7, {d4-d5}      (low.z1, z2)
	WORD	$0xecd25b0a // vldmia r2, {d21-d25}    (midHP.b0..a2)
	WORD	$0xe2827028 // add r7, r2, #40
	WORD	$0xec976b04 // vldmia r7, {d6-d7}      (midHP.z1, z2)
	WORD	$0xecd3ab0a // vldmia r3, {d26-d30}    (midLP.b0..a2)
	WORD	$0xe2837028 // add r7, r3, #40
	WORD	$0xec978b04 // vldmia r7, {d8-d9}      (midLP.z1, z2)
	WORD	$0xedd4fb00 // vldr d31, [r4]          (high.b0)
	WORD	$0xe2847028 // add r7, r4, #40
	WORD	$0xec97ab04 // vldmia r7, {d10-d11}    (high.z1, z2)

ov32_loop:
	WORD	$0xed95ca00 // vldr s24, [r5]
	ADD	$4, R5
	WORD	$0xeeb7cacc // vcvt.f64.f32 d12, s24

	// low
	WORD	$0xeeb0db44 // vmov.f64 d13, d4
	WORD	$0xee0cdb20 // vmla.f64 d13, d12, d16
	WORD	$0xee2ceb21 // vmul.f64 d14, d12, d17
	WORD	$0xee0deb63 // vmls.f64 d14, d13, d19
	WORD	$0xee3e4b05 // vadd.f64 d4, d14, d5
	WORD	$0xee2ceb22 // vmul.f64 d14, d12, d18
	WORD	$0xee0deb64 // vmls.f64 d14, d13, d20
	WORD	$0xeeb05b4e // vmov.f64 d5, d14
	WORD	$0xee2deb0d // vmul.f64 d14, d13, d13
	WORD	$0xee300b0e // vadd.f64 d0, d0, d14

	// midHP -> d15
	WORD	$0xeeb0fb46 // vmov.f64 d15, d6
	WORD	$0xee0cfb25 // vmla.f64 d15, d12, d21
	WORD	$0xee2ceb26 // vmul.f64 d14, d12, d22
	WORD	$0xee0feb68 // vmls.f64 d14, d15, d24
	WORD	$0xee3e6b07 // vadd.f64 d6, d14, d7
	WORD	$0xee2ceb27 // vmul.f64 d14, d12, d23
	WORD	$0xee0feb69 // vmls.f64 d14, d15, d25
	WORD	$0xeeb07b4e // vmov.f64 d7, d14

	// midLP (x=d15) -> d13
	WORD	$0xeeb0db48 // vmov.f64 d13, d8
	WORD	$0xee0fdb2a // vmla.f64 d13, d15, d26
	WORD	$0xee2feb2b // vmul.f64 d14, d15, d27
	WORD	$0xee0deb6d // vmls.f64 d14, d13, d29
	WORD	$0xee3e8b09 // vadd.f64 d8, d14, d9
	WORD	$0xee2feb2c // vmul.f64 d14, d15, d28
	WORD	$0xee0deb6e // vmls.f64 d14, d13, d30
	WORD	$0xeeb09b4e // vmov.f64 d9, d14
	WORD	$0xee2deb0d // vmul.f64 d14, d13, d13
	WORD	$0xee311b0e // vadd.f64 d1, d1, d14

	// high (x=d12, b0=d31, coeffs from [r4]) -> d13
	WORD	$0xeeb0db4a // vmov.f64 d13, d10
	WORD	$0xee0cdb2f // vmla.f64 d13, d12, d31
	WORD	$0xed94fb02 // vldr d15, [r4, #8]
	WORD	$0xee2ceb0f // vmul.f64 d14, d12, d15
	WORD	$0xed94fb06 // vldr d15, [r4, #24]
	WORD	$0xee0deb4f // vmls.f64 d14, d13, d15
	WORD	$0xee3eab0b // vadd.f64 d10, d14, d11
	WORD	$0xed94fb04 // vldr d15, [r4, #16]
	WORD	$0xee2ceb0f // vmul.f64 d14, d12, d15
	WORD	$0xed94fb08 // vldr d15, [r4, #32]
	WORD	$0xee0deb4f // vmls.f64 d14, d13, d15
	WORD	$0xeeb0bb4e // vmov.f64 d11, d14
	WORD	$0xee2deb0d // vmul.f64 d14, d13, d13
	WORD	$0xee322b0e // vadd.f64 d2, d2, d14
	WORD	$0xeeb0fbcd // vabs.f64 d15, d13
	WORD	$0xee333b0f // vadd.f64 d3, d3, d15

	SUB.S	$1, R6
	BGT	ov32_loop

	WORD	$0xec800b08 // vstmia r0, {d0-d3}
	WORD	$0xe2817028 // add r7, r1, #40
	WORD	$0xec874b04 // vstmia r7, {d4-d5}
	WORD	$0xe2827028 // add r7, r2, #40
	WORD	$0xec876b04 // vstmia r7, {d6-d7}
	WORD	$0xe2837028 // add r7, r3, #40
	WORD	$0xec878b04 // vstmia r7, {d8-d9}
	WORD	$0xe2847028 // add r7, r4, #40
	WORD	$0xec87ab04 // vstmia r7, {d10-d11}

ov32_done:
	RET

// Multi-cell 3-band VFP64 overview matching Go armv7 VFPv3 rounding across nCells cells.
TEXT ·overviewCellsVFP64(SB), NOSPLIT, $0-32
	MOVW	out+0(FP), R0
	MOVW	low+4(FP), R1
	MOVW	midHP+8(FP), R2
	MOVW	midLP+12(FP), R3
	MOVW	high+16(FP), R4
	MOVW	samples+20(FP), R5
	MOVW	cellLen+24(FP), R8
	MOVW	nCells+28(FP), R9
	CMP	$0, R8
	BLE	ovcells32_done
	CMP	$0, R9
	BLE	ovcells32_done

	WORD	$0xecd10b0a // vldmia r1, {d16-d20}    (low.b0..a2)
	WORD	$0xe2817028 // add r7, r1, #40
	WORD	$0xec974b04 // vldmia r7, {d4-d5}      (low.z1, z2)
	WORD	$0xecd25b0a // vldmia r2, {d21-d25}    (midHP.b0..a2)
	WORD	$0xe2827028 // add r7, r2, #40
	WORD	$0xec976b04 // vldmia r7, {d6-d7}      (midHP.z1, z2)
	WORD	$0xecd3ab0a // vldmia r3, {d26-d30}    (midLP.b0..a2)
	WORD	$0xe2837028 // add r7, r3, #40
	WORD	$0xec978b04 // vldmia r7, {d8-d9}      (midLP.z1, z2)
	WORD	$0xedd4fb00 // vldr d31, [r4]          (high.b0)
	WORD	$0xe2847028 // add r7, r4, #40
	WORD	$0xec97ab04 // vldmia r7, {d10-d11}    (high.z1, z2)

ovcells32_outer:
	WORD	$0xf2800050 // vmov.i32 q0, #0         (sl=d0, sm=d1)
	WORD	$0xf2802050 // vmov.i32 q1, #0         (sh=d2, ah=d3)
	MOVW	R8, R6

ovcells32_inner:
	WORD	$0xed95ca00 // vldr s24, [r5]
	ADD	$4, R5
	WORD	$0xeeb7cacc // vcvt.f64.f32 d12, s24

	// low
	WORD	$0xeeb0db44 // vmov.f64 d13, d4
	WORD	$0xee0cdb20 // vmla.f64 d13, d12, d16
	WORD	$0xee2ceb21 // vmul.f64 d14, d12, d17
	WORD	$0xee0deb63 // vmls.f64 d14, d13, d19
	WORD	$0xee3e4b05 // vadd.f64 d4, d14, d5
	WORD	$0xee2ceb22 // vmul.f64 d14, d12, d18
	WORD	$0xee0deb64 // vmls.f64 d14, d13, d20
	WORD	$0xeeb05b4e // vmov.f64 d5, d14
	WORD	$0xee2deb0d // vmul.f64 d14, d13, d13
	WORD	$0xee300b0e // vadd.f64 d0, d0, d14

	// midHP -> d15
	WORD	$0xeeb0fb46 // vmov.f64 d15, d6
	WORD	$0xee0cfb25 // vmla.f64 d15, d12, d21
	WORD	$0xee2ceb26 // vmul.f64 d14, d12, d22
	WORD	$0xee0feb68 // vmls.f64 d14, d15, d24
	WORD	$0xee3e6b07 // vadd.f64 d6, d14, d7
	WORD	$0xee2ceb27 // vmul.f64 d14, d12, d23
	WORD	$0xee0feb69 // vmls.f64 d14, d15, d25
	WORD	$0xeeb07b4e // vmov.f64 d7, d14

	// midLP (x=d15) -> d13
	WORD	$0xeeb0db48 // vmov.f64 d13, d8
	WORD	$0xee0fdb2a // vmla.f64 d13, d15, d26
	WORD	$0xee2feb2b // vmul.f64 d14, d15, d27
	WORD	$0xee0deb6d // vmls.f64 d14, d13, d29
	WORD	$0xee3e8b09 // vadd.f64 d8, d14, d9
	WORD	$0xee2feb2c // vmul.f64 d14, d15, d28
	WORD	$0xee0deb6e // vmls.f64 d14, d13, d30
	WORD	$0xeeb09b4e // vmov.f64 d9, d14
	WORD	$0xee2deb0d // vmul.f64 d14, d13, d13
	WORD	$0xee311b0e // vadd.f64 d1, d1, d14

	// high (x=d12, b0=d31, coeffs from [r4]) -> d13
	WORD	$0xeeb0db4a // vmov.f64 d13, d10
	WORD	$0xee0cdb2f // vmla.f64 d13, d12, d31
	WORD	$0xed94fb02 // vldr d15, [r4, #8]
	WORD	$0xee2ceb0f // vmul.f64 d14, d12, d15
	WORD	$0xed94fb06 // vldr d15, [r4, #24]
	WORD	$0xee0deb4f // vmls.f64 d14, d13, d15
	WORD	$0xee3eab0b // vadd.f64 d10, d14, d11
	WORD	$0xed94fb04 // vldr d15, [r4, #16]
	WORD	$0xee2ceb0f // vmul.f64 d14, d12, d15
	WORD	$0xed94fb08 // vldr d15, [r4, #32]
	WORD	$0xee0deb4f // vmls.f64 d14, d13, d15
	WORD	$0xeeb0bb4e // vmov.f64 d11, d14
	WORD	$0xee2deb0d // vmul.f64 d14, d13, d13
	WORD	$0xee322b0e // vadd.f64 d2, d2, d14
	WORD	$0xeeb0fbcd // vabs.f64 d15, d13
	WORD	$0xee333b0f // vadd.f64 d3, d3, d15

	SUB.S	$1, R6
	BGT	ovcells32_inner

	WORD	$0xeca00b08 // vstmia r0!, {d0-d3}
	SUB.S	$1, R9
	BGT	ovcells32_outer

	WORD	$0xe2817028 // add r7, r1, #40
	WORD	$0xec874b04 // vstmia r7, {d4-d5}
	WORD	$0xe2827028 // add r7, r2, #40
	WORD	$0xec876b04 // vstmia r7, {d6-d7}
	WORD	$0xe2837028 // add r7, r3, #40
	WORD	$0xec878b04 // vstmia r7, {d8-d9}
	WORD	$0xe2847028 // add r7, r4, #40
	WORD	$0xec87ab04 // vstmia r7, {d10-d11}

ovcells32_done:
	RET

// Bit-exact cascaded float64 biquad decimation (f1 -> f2) matching Go/armv7 VFPv3 rounding.
TEXT ·decimBiquadVFP64(SB), NOSPLIT, $0-32
	MOVW	src+0(FP), R0
	MOVW	dst+4(FP), R1
	MOVW	f1+8(FP), R2
	MOVW	f2+12(FP), R3
	MOVW	n+16(FP), R4
	MOVW	fac+20(FP), R5
	MOVW	decim+24(FP), R6
	MOVW	$0, R9
	CMP	$0, R4
	BLE	decim32_ret

	MOVW	(R6), R8
	WORD	$0xec924b0e // vldmia r2, {d4-d10}   (f1.b0..a2, z1, z2)
	WORD	$0xec93bb0e // vldmia r3, {d11-d17}  (f2.b0..a2, z1, z2)

decim32_loop:
	WORD	$0xed900a00 // vldr s0, [r0]
	ADD	$4, R0
	WORD	$0xeeb70ac0 // vcvt.f64.f32 d0, s0

	// f1 step -> d1
	WORD	$0xeeb01b49 // vmov.f64 d1, d9
	WORD	$0xee001b04 // vmla.f64 d1, d0, d4
	WORD	$0xee202b05 // vmul.f64 d2, d0, d5
	WORD	$0xee012b47 // vmls.f64 d2, d1, d7
	WORD	$0xee329b0a // vadd.f64 d9, d2, d10
	WORD	$0xee202b06 // vmul.f64 d2, d0, d6
	WORD	$0xee012b48 // vmls.f64 d2, d1, d8
	WORD	$0xeeb0ab42 // vmov.f64 d10, d2

	// f2 step (in=d1) -> d3
	WORD	$0xeeb03b60 // vmov.f64 d3, d16
	WORD	$0xee013b0b // vmla.f64 d3, d1, d11
	WORD	$0xee212b0c // vmul.f64 d2, d1, d12
	WORD	$0xee032b4e // vmls.f64 d2, d3, d14
	WORD	$0xee720b21 // vadd.f64 d16, d2, d17
	WORD	$0xee212b0d // vmul.f64 d2, d1, d13
	WORD	$0xee032b4f // vmls.f64 d2, d3, d15
	WORD	$0xeef01b42 // vmov.f64 d17, d2

	CMP	$0, R8
	BNE	decim32_skip
	WORD	$0xeeb73bc3 // vcvt.f32.f64 s6, d3
	WORD	$0xed813a00 // vstr s6, [r1]
	ADD	$4, R1
	ADD	$1, R9
	MOVW	R5, R8

decim32_skip:
	SUB	$1, R8
	SUB.S	$1, R4
	BGT	decim32_loop

	WORD	$0xe2827028 // add r7, r2, #40
	WORD	$0xec879b04 // vstmia r7, {d9-d10}
	WORD	$0xe2837028 // add r7, r3, #40
	WORD	$0xecc70b04 // vstmia r7, {d16-d17}
	MOVW	R8, (R6)

decim32_ret:
	MOVW	R9, ret+28(FP)
	RET

