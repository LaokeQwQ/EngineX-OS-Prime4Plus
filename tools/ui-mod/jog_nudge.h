/*
 * #391: Selectable outer-ring jog nudge curve (Stock / CDJ) and max nudge bend
 * (100% / 150% / 200%) for standalone players (SC5000/SC5000M/SC6000/SC6000M).
 *
 * Pure C11 header — zero allocations, locks, waits, I/O, or libm calls so it is
 * safe inside Engine's audio-rate jog/platter update callback.
 *
 * Hook points in Engine 5.4.0 Gen-1 (engine-5.4.0-gen1):
 *   1. JogWheelScratchControl (SC5000 JP07 / SC6000 JP13), mode == 1 (PlayNudge
 *      only; vinyl scratch, StopNudge, Shift+Jog, and pitch-bend buttons never
 *      enter this branch):
 *        0xfe6ab8..0xfe6af0  (15 instructions, 60 bytes; resumes at 0xfe6af4)
 *        Stock formula:
 *          rpm  = *(double *)(r5 + 0x80)    // unclamped instantaneous RPM
 *          sens = *(double *)(r4 + 0x41d0)  // NudgeSensitivity slider
 *          bend = min(|rpm| / 360.0 * sens, 1.0)
 *          d8   = (rpm >= 0) ? (1.0 + bend) : (1.0 - bend)
 *   2. MotorizedPlatterScratchControl (SC5000M JP08 / SC6000M JP14), state == 2
 *      motor-OFF branch only (PlayNudgeMotorOff; motor-ON PlayNudge at 0xec0b14
 *      keeps the stock physical platter speed ratio untouched):
 *        0xec0b20..0xec0b28  (3 instructions, 12 bytes; resumes at 0xec0900)
 *        Stock formula (computed earlier at 0xec0328..0xec0350):
 *          stock_speed = *(double *)(r4 + 0x498) = 1.0 + 0.1 * (v / v_ref)
 *        (MotorizedPlatter downstream at 0xec0d74 keeps its >= 0.2 brake floor.)
 */
#ifndef ENGINEX_JOG_NUDGE_H
#define ENGINEX_JOG_NUDGE_H

#include <stddef.h>
#include <stdint.h>
#include <string.h>

enum sc_jog_nudge_curve {
    SC_JOG_CURVE_STOCK = 0,
    SC_JOG_CURVE_CDJ   = 1
};

enum sc_jog_nudge_max {
    SC_JOG_MAX_100 = 0, /* +100% (2.0x) — stock cap */
    SC_JOG_MAX_150 = 1, /* +150% (2.5x) */
    SC_JOG_MAX_200 = 2  /* +200% (3.0x) */
};

enum {
    SC_JOG_WHEEL_CODE_WORDS     = 10,
    SC_JOG_MOTOR_OFF_CODE_WORDS = 8
};

static inline int sc_jog_is_sep(char c) {
    return c == '\0' || c == '\n' || c == '\r' || c == ' ' || c == '\t';
}

static inline int sc_jog_nudge_parse_curve(const char *s) {
    if (!s) return SC_JOG_CURVE_STOCK;
    while (*s == ' ' || *s == '\t') s++;
    if ((s[0] == 'c' || s[0] == 'C') &&
        (s[1] == 'd' || s[1] == 'D') &&
        (s[2] == 'j' || s[2] == 'J') &&
        sc_jog_is_sep(s[3]))
        return SC_JOG_CURVE_CDJ;
    return SC_JOG_CURVE_STOCK;
}

static inline int sc_jog_nudge_parse_max(const char *s) {
    if (!s) return SC_JOG_MAX_100;
    while (*s == ' ' || *s == '\t') s++;
    if (s[0] == '1' && s[1] == '5' && s[2] == '0' && sc_jog_is_sep(s[3]))
        return SC_JOG_MAX_150;
    if (s[0] == '2' && s[1] == '0' && s[2] == '0' && sc_jog_is_sep(s[3]))
        return SC_JOG_MAX_200;
    return SC_JOG_MAX_100;
}

static inline double sc_jog_nudge_max_bend(uint32_t max_id) {
    switch (max_id) {
    case SC_JOG_MAX_150: return 1.5;
    case SC_JOG_MAX_200: return 2.0;
    default:             return 1.0;
    }
}

/*
 * Map instantaneous outer-ring wheel RPM and stock NudgeSensitivity to target
 * playback speed multiplier (1.0 = neutral, >1.0 = speed up, 0.0..1.0 = brake).
 *
 * - Stock curve + 100% max is bit-exact with Engine's linear formula.
 * - CDJ curve uses a smooth convex quadratic (0.30*x + 1.20*x^2):
 *     * 2.2x-3.0x finer response on small touches (10-45 RPM) with zero deadzone
 *     * crosses above linear around ~210 RPM so brisk/hard turns bend stronger
 *     * decouples max_bend from low NudgeSensitivity so turning sensitivity down
 *       for fine control does not cap fast turns below the chosen maximum
 * - Backward nudging clamps bend <= 1.0 (speed >= 0.0) so outer-ring braking
 *   never reverses playback.
 */
static inline double sc_jog_nudge_speed(double rpm, double sens, uint32_t curve, uint32_t max_id) {
    if (!(rpm == rpm) || !(sens == sens)) return 1.0;
    if (rpm > 1e6 || rpm < -1e6) return 1.0;
    if (sens <= 0.0) return 1.0;
    if (sens > 4.0) sens = 4.0;
    double arpm = rpm < 0.0 ? -rpm : rpm;
    double x = (arpm / 360.0) * sens;
    double max_fwd = sc_jog_nudge_max_bend(max_id);
    double bend = (curve == SC_JOG_CURVE_CDJ) ? (0.30 * x + 1.20 * x * x) : x;
    if (rpm >= 0.0) {
        if (bend > max_fwd) bend = max_fwd;
        return 1.0 + bend;
    }
    if (bend > 1.0) bend = 1.0;
    return 1.0 - bend;
}

/*
 * MotorizedPlatterScratchControl Motor-Off PlayNudge wrapper (SC5000M/SC6000M).
 * Stock computes speed = 1.0 + 0.1 * (v_platter / v_ref) before clamping >= 0.2.
 * In Stock + 100% mode this returns stock_speed bit-exact; otherwise it maps
 * the linear bend through the shared curve and max bend cap.
 */
static inline double sc_jog_nudge_motor_off_speed(double stock_speed, uint32_t curve, uint32_t max_id) {
    if (curve == SC_JOG_CURVE_STOCK && max_id == SC_JOG_MAX_100)
        return stock_speed;
    if (!(stock_speed == stock_speed) || stock_speed > 1e6 || stock_speed < -1e6)
        return 1.0;
    double rpm_equiv = (stock_speed - 1.0) * 360.0;
    return sc_jog_nudge_speed(rpm_equiv, 1.0, curve, max_id);
}

/* Verify all 15 stock instructions of JogWheelScratchControl mode==1 (0xfe6ab8..0xfe6af0)
 * plus the preceding mode==1 guard (cmp r3, #1; bne ...). */
static inline int sc_jog_wheel_context(const void *site) {
    static const uint32_t expect[15] = {
        0xedd51b20u, /* vldr     d17, [r5, #128] */
        0xeddf3bc7u, /* vldr     d19, [pc, #796] */
        0xe2843c41u, /* add      r3, r4, #16640  */
        0xeeb78b00u, /* vmov.f64 d8, #1.0        */
        0xedd32b34u, /* vldr     d18, [r3, #208] */
        0xeef04be1u, /* vabs.f64 d20, d17        */
        0xeec40ba3u, /* vdiv.f64 d16, d20, d19   */
        0xee600ba2u, /* vmul.f64 d16, d16, d18   */
        0xeef40bc8u, /* vcmpe.f64 d16, d8        */
        0xeef1fa10u, /* vmrs     APSR_nzcv, fpscr*/
        0xeef51bc0u, /* vcmpe.f64 d17, #0.0      */
        0x5ef00b48u, /* vmovpl.f64 d16, d8       */
        0xeef1fa10u, /* vmrs     APSR_nzcv, fpscr*/
        0xae308b88u, /* vaddge.f64 d8, d16, d8   */
        0xbe388b60u, /* vsublt.f64 d8, d8, d16   */
    };
    const uint32_t *w = (const uint32_t *)site;
    if (w[-2] != 0xe3530001u) return 0;               /* cmp r3, #1 */
    if ((w[-1] & 0xff000000u) != 0x1a000000u) return 0; /* bne ...    */
    return memcmp(w, expect, sizeof expect) == 0;
}

/* Verify MotorizedPlatterScratchControl Motor-Off PlayNudge site (0xec0b20..0xec0b28)
 * and the motor-ON/OFF branch header at 0xec0ae8. */
static inline int sc_jog_motor_off_context(const void *site) {
    static const uint32_t expect[3] = {
        0xe2843e4au, /* add  r3, r4, #0x4a0 */
        0xed530b02u, /* vldr d16, [r3, #-8] */
        0xeaffff74u, /* b    0xec0900       */
    };
    const uint32_t *w = (const uint32_t *)site;
    if (w[-14] != 0xe2843e43u) return 0; /* 0xec0ae8: add r3, r4, #0x430 */
    if (w[-13] != 0xeef60b00u) return 0; /* 0xec0aec: vmov.f64 d16, #0.5 */
    return memcmp(w, expect, sizeof expect) == 0;
}

/* ARMv7/VFPv4 RX trampoline for JogWheelScratchControl mode==1 (0xfe6ab8 -> 0xfe6af4).
 * Calls AAPCS-VFP leaf C helper eval_fn(double rpm, double sens) -> double d0,
 * writes speed to d8, and jumps to resume_pc. Preserves r4-r11, sp, d9-d15. */
static inline void sc_jog_wheel_code(uint32_t out[SC_JOG_WHEEL_CODE_WORDS],
                                     uint32_t resume_pc, uint32_t eval_fn_addr) {
    out[0] = 0xed950b20u; /* vldr     d0, [r5, #128]  */
    out[1] = 0xe2843c41u; /* add      r3, r4, #16640  */
    out[2] = 0xed931b34u; /* vldr     d1, [r3, #208]  */
    out[3] = 0xe59f300cu; /* ldr      r3, [pc, #12]   */
    out[4] = 0xe12fff33u; /* blx      r3              */
    out[5] = 0xeeb08b40u; /* vmov.f64 d8, d0          */
    out[6] = 0xe59ff004u; /* ldr      pc, [pc, #4]    */
    out[7] = 0xe320f000u; /* nop                      */
    out[8] = eval_fn_addr;
    out[9] = resume_pc;
}

/* ARMv7/VFPv4 RX trampoline for MotorizedPlatterScratchControl Motor-Off (0xec0b20 -> 0xec0900).
 * Calls AAPCS-VFP leaf C helper eval_fn(double stock_speed) -> double d0,
 * writes result to d16, and jumps to resume_pc. Preserves r4-r11, sp, d8-d15. */
static inline void sc_jog_motor_off_code(uint32_t out[SC_JOG_MOTOR_OFF_CODE_WORDS],
                                         uint32_t resume_pc, uint32_t eval_fn_addr) {
    out[0] = 0xe2843e4au; /* add      r3, r4, #1184   */
    out[1] = 0xed130b02u; /* vldr     d0, [r3, #-8]   */
    out[2] = 0xe59f3008u; /* ldr      r3, [pc, #8]    */
    out[3] = 0xe12fff33u; /* blx      r3              */
    out[4] = 0xeef00b40u; /* vmov.f64 d16, d0         */
    out[5] = 0xe59ff000u; /* ldr      pc, [pc]        */
    out[6] = eval_fn_addr;
    out[7] = resume_pc;
}

#endif
