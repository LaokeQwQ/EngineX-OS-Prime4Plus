/* #207 / #369: a longer top end for the stock Reverb's decay, plus an optional
 * adjustable FX-OFF tail mode so tapping Beat FX Reverb ON then OFF rings out
 * naturally while new incoming audio passes dry.
 *
 * Engine's "Reverb" is the Classic 1 type of its one reverb DSP. It turns the Parameter knob
 * A (0..1) into a decay value: for A >= 0.5, time = 0.65 + (A - 0.5) * 0.5, so the knob ends
 * at 0.90. The DSP has no limit of its own there. Measured on the real DSP in the PRIME 4 /
 * SC LIVE 4 sandboxes (60 dB decay after a noise burst): 0.90 is ~5.0 s, 0.942 is ~8.0 s,
 * 0.963 is ~12.0 s, 0.975 is ~16 s, 0.99 is ~28 s, 1.00 is ~55 s, and 1.05 grows until it
 * is not a number. Every mode below stays strictly < 1.00: there is no "infinite".
 *
 * While FX is ON ([dsp + 0x610] == 1.0f): above SC_REVERB_KNEE the slope doubles (up to 0.99);
 * at and below it every position is stock.
 *
 * While FX is OFF ([dsp + 0x610] == 0.0f, input send muted, new incoming audio dry):
 *   - SC_REVERB_OFF_STOCK  ("off", default): stock decay 0.65..0.90 (1.35..5.05 s)
 *   - SC_REVERB_OFF_5_8S   ("5-8s"):         0.900..0.942 (~5.0..8.0 s across 50..100% knob)
 *   - SC_REVERB_OFF_8_12S  ("8-12s"):        0.942..0.963 (~8.0..12.0 s across 50..100% knob)
 *   - SC_REVERB_OFF_FOLLOW ("follow"):       keeps #207's ON curve up to 0.975 (~16 s max)
 * Turning the Time knob below 50% (A < 0.5) still uses Engine's short stock decay (0..1.3 s)
 * so the DJ can always shorten or kill a tail immediately.
 *
 * #509: a longer decay also holds more energy. With the effect held on over music, the stock
 * top (0.90) settles at its own level; at 0.99 the louder (right) channel settled 7.5 dB louder,
 * the left 7.0 dB (measured on the real PRIME 4 5.4.0 DSP; right: +0.9 dB at 0.92, +2.0 at 0.94,
 * +3.5 at 0.96, +5.7 at 0.98), which drove the output past full scale (the crackle in #509).
 * So while FX is ON with a decay above stock's top, the
 * code also scales the DSP's input send target ([dsp + 0x610], which Engine's process ramps to
 * per block) by sc_reverb_send_gain(decay): the held level stays at stock's top level and the
 * tail keeps its length (the decay value is unchanged). At and below 0.90 and while FX is OFF
 * (send 0.0, the #369 tail modes) nothing changes, and only the Classic type is scaled. */
#ifndef SC_REVERB_TIME_H
#define SC_REVERB_TIME_H
#include <stddef.h>
#include <stdint.h>
#include <string.h>

#define SC_REVERB_KNEE 0.82f
#define SC_REVERB_TOP ((1.0f - SC_REVERB_KNEE) + 0.5f) /* 0.68: A - 0.5 plus the part above the knee, at A = 1 */
#define SC_REVERB_TIME_MAX 0.99f                       /* 0.65 + SC_REVERB_TOP / 2; keep it below 1.00 */
#define SC_REVERB_OFF_FOLLOW_TOP 0.65f                 /* 0.65 + 0.65 / 2 = 0.975 (~16 s max on FX OFF) */
/* #509: input send above stock's top decay. k^2 = 1 + u * (B + C * u), u = decay - 0.90, fitted to the
 * held wet power of the louder channel the real DSP measured from 0.91 to 0.99 (within 0.02 dB), so
 * neither channel settles above stock's top. */
#define SC_REVERB_SEND_TOP 0.90f
#define SC_REVERB_SEND_B (-9.284842f)
#define SC_REVERB_SEND_C (1.680576f)

enum {
    SC_REVERB_OFF_STOCK      = 0,
    SC_REVERB_OFF_5_8S       = 1,
    SC_REVERB_OFF_8_12S      = 2,
    SC_REVERB_OFF_FOLLOW     = 3,
    SC_REVERB_OFF_MODE_COUNT = 4
};

struct sc_reverb_curve {
    float base;
    float scale;
    float knee_d;
    float top_d;
};

static inline int sc_reverb_parse_off_tail(const char *s) {
    if (!s) return SC_REVERB_OFF_STOCK;
    while (*s == ' ' || *s == '\t') s++;
    size_t len = 0;
    while (s[len] && s[len] != '\r' && s[len] != '\n' && s[len] != ' ' && s[len] != '\t' && s[len] != '#')
        len++;
    if (len == 4 && s[0] == '5' && s[1] == '-' && s[2] == '8' && (s[3] == 's' || s[3] == 'S'))
        return SC_REVERB_OFF_5_8S;
    if (len == 5 && s[0] == '8' && s[1] == '-' && s[2] == '1' && s[3] == '2' && (s[4] == 's' || s[4] == 'S'))
        return SC_REVERB_OFF_8_12S;
    if (len == 6 && (s[0] == 'f' || s[0] == 'F') && (s[1] == 'o' || s[1] == 'O') &&
        (s[2] == 'l' || s[2] == 'L') && (s[3] == 'l' || s[3] == 'L') &&
        (s[4] == 'o' || s[4] == 'O') && (s[5] == 'w' || s[5] == 'W'))
        return SC_REVERB_OFF_FOLLOW;
    return SC_REVERB_OFF_STOCK;
}

static inline struct sc_reverb_curve sc_reverb_curve_for(int on, int off_mode) {
    if (on)
        return (struct sc_reverb_curve){0.65f, 1.0f, SC_REVERB_KNEE - 0.5f, SC_REVERB_TOP};
    switch (off_mode) {
    case SC_REVERB_OFF_5_8S:
        return (struct sc_reverb_curve){0.90f, 0.168f, 0.50f, 0.50f};  /* 0.900 .. 0.942 (~5.0-8.0 s) */
    case SC_REVERB_OFF_8_12S:
        return (struct sc_reverb_curve){0.942f, 0.084f, 0.50f, 0.50f}; /* 0.942 .. 0.963 (~8.0-12.0 s) */
    case SC_REVERB_OFF_FOLLOW:
        return (struct sc_reverb_curve){0.65f, 1.0f, SC_REVERB_KNEE - 0.5f, SC_REVERB_OFF_FOLLOW_TOP}; /* up to 0.975 */
    default:
        return (struct sc_reverb_curve){0.65f, 1.0f, 0.50f, 0.50f};    /* stock 0.650 .. 0.900 */
    }
}

/* What Engine computes with the code below in place, for a knob at or above its centre.
 * Whatever arrives, the result is strictly below 1.00 (the stock formula has no limit). */
static inline float sc_reverb_time_ex(float a, int on, int off_mode) {
    struct sc_reverb_curve c = sc_reverb_curve_for(on, off_mode);
    float d = a - 0.5f;
    float e = d - c.knee_d;
    if (e > 0.0f) d += e;
    if (d > c.top_d) d = c.top_d;
    return c.base + (d * c.scale) * 0.5f;
}

static inline float sc_reverb_time(float a, int on) {
    return sc_reverb_time_ex(a, on, SC_REVERB_OFF_STOCK);
}

/* #509: what the code below stores as the input send target while FX is ON (1.0 is stock's own value).
 * The same operations as the code (fused multiply-adds, one square root), so the results are equal. */
static inline float sc_reverb_send_gain(float decay) {
    float u = decay - SC_REVERB_SEND_TOP;
    if (!(u > 0.0f)) return 1.0f;
    float k2 = __builtin_fmaf(__builtin_fmaf(SC_REVERB_SEND_C, u, SC_REVERB_SEND_B), u, 1.0f);
    return k2 > 0.0f ? __builtin_sqrtf(k2) : 1.0f;
}

/* Runs in place of the formula's first two instructions (vsub s14, s14, s15 and the load of
 * 0.65 into s16) and resumes at the third, Engine's own vfma s16, s14, s15 (s15 is 0.5).
 * r0 is the DSP object + 0x5f0 there (and unconditionally reloaded immediately after vfma);
 * [r0, #32] (+0x610) is 1.0f while the effect is on and 0.0f when off: the input send target,
 * written by the same function before the site and ramped to by Engine's process.
 * s14 is dead after that vfma and the flags are set again before their next use; ip is written
 * before it is read on both paths after the site (sc_reverb_time_context checks them), and
 * s11-s13 are saved on the stack around their use. The send gain is gated to the Classic type
 * ([dsp + 0x38] == 0, the field the function loads into r5 before its type dispatch): it was
 * calibrated on Classic only. In 5.4.0 only Classic reaches the formula at all (every other type
 * branches past it), so the gate restates that rather than changes it; #509 round 4 measured the
 * other five reverb effects unchanged in decay, send and held level.
 * off_mode_ptr points to an aligned 32-bit word (0..3) updated off-RT; NULL keeps stock OFF. */
enum { SC_REVERB_CODE_WORDS = 78, SC_REVERB_CURVES_AT = 58, SC_REVERB_TYPE_AT = 0x38 /* dsp + 0x38: 0 = Classic */,
       SC_REVERB_FUNCTION = 0x280 /* from the function's start to the site */ };

static inline uint32_t sc_reverb_float_bits(float f) {
    uint32_t u;
    memcpy(&u, &f, sizeof u);
    return u;
}

static inline void sc_reverb_time_code_ex(uint32_t code[SC_REVERB_CODE_WORDS], uint32_t resume,
                                          const volatile uint32_t *off_mode_ptr) {
    static const uint32_t zero_mode = SC_REVERB_OFF_STOCK;
    const uint32_t mode_addr = (uint32_t)(uintptr_t)(off_mode_ptr ? off_mode_ptr : &zero_mode);
    const struct sc_reverb_curve curves[5] = {
        sc_reverb_curve_for(0, SC_REVERB_OFF_STOCK),
        sc_reverb_curve_for(0, SC_REVERB_OFF_5_8S),
        sc_reverb_curve_for(0, SC_REVERB_OFF_8_12S),
        sc_reverb_curve_for(0, SC_REVERB_OFF_FOLLOW),
        sc_reverb_curve_for(1, SC_REVERB_OFF_STOCK),
    };
    const uint32_t text[SC_REVERB_CURVES_AT] = {
        0xe1a0c000u, /*  0: mov        ip, r0           dsp + 0x5f0, kept for the type and the send store */
        0xee377a67u, /*  1: vsub.f32   s14, s14, s15    displaced: d = A - 0.5 */
        0xed908a08u, /*  2: vldr       s16, [r0, #32]   on: 1.0, off: 0.0 */
        0xeeb58ac0u, /*  3: vcmpe.f32  s16, #0.0 */
        0xeef1fa10u, /*  4: vmrs       APSR_nzcv, fpscr */
        0xc3a00004u, /*  5: movgt      r0, #4           on -> curves[4] */
        0xca000003u, /*  6: bgt        word 11 */
        0xe59f00b4u, /*  7: ldr        r0, [pc, #180]   word 54 (mode_addr) */
        0xe5900000u, /*  8: ldr        r0, [r0]         atomic 32-bit off_mode */
        0xe3500003u, /*  9: cmp        r0, #3 */
        0x83a00000u, /* 10: movhi      r0, #0           invalid -> stock */
        0xe1a00200u, /* 11: lsl        r0, r0, #4       idx * sizeof(curve) */
        0xe080000fu, /* 12: add        r0, r0, pc       pc = word 14 */
        0xe28000b0u, /* 13: add        r0, r0, #176     word 14 + 44 = word 58 (&curves[0]) */
        0xed908a02u, /* 14: vldr       s16, [r0, #8]    knee_d */
        0xee378a48u, /* 15: vsub.f32   s16, s14, s16    e = d - knee_d */
        0xeeb58ac0u, /* 16: vcmpe.f32  s16, #0.0 */
        0xeef1fa10u, /* 17: vmrs       APSR_nzcv, fpscr */
        0xce377a08u, /* 18: vaddgt.f32 s14, s14, s16    if (e > 0) d += e */
        0xed908a03u, /* 19: vldr       s16, [r0, #12]   top_d */
        0xeeb47ac8u, /* 20: vcmpe.f32  s14, s16 */
        0xeef1fa10u, /* 21: vmrs       APSR_nzcv, fpscr */
        0xceb07a48u, /* 22: vmovgt.f32 s14, s16         if (d > top_d) d = top_d */
        0xed908a01u, /* 23: vldr       s16, [r0, #4]    scale */
        0xee277a08u, /* 24: vmul.f32   s14, s14, s16    d *= scale */
        0xed908a00u, /* 25: vldr       s16, [r0, #0]    base */
        0xed6d5a03u, /* 26: vpush      {s11-s13}        #509 send gain from here to word 51 */
        0xe51c05b8u, /* 27: ldr        r0, [ip, #-1464] the type (dsp + 0x38): 0 is Classic */
        0xe3500000u, /* 28: cmp        r0, #0 */
        0x1a000014u, /* 29: bne        word 51          another type: send untouched (it never reaches here in 5.4.0) */
        0xeddc6a08u, /* 30: vldr       s13, [ip, #32]   the send target stock just wrote */
        0xeef56ac0u, /* 31: vcmpe.f32  s13, #0.0 */
        0xeef1fa10u, /* 32: vmrs       APSR_nzcv, fpscr */
        0xda000010u, /* 33: ble        word 51          off: the send stays 0.0 */
        0xeef06a48u, /* 34: vmov.f32   s13, s16 */
        0xeee76a27u, /* 35: vfma.f32   s13, s14, s15    the decay Engine computes next */
        0xed9f6a11u, /* 36: vldr       s12, [pc, #68]   word 55: SC_REVERB_SEND_TOP */
        0xee766ac6u, /* 37: vsub.f32   s13, s13, s12    u = decay - 0.90 */
        0xeef56ac0u, /* 38: vcmpe.f32  s13, #0.0 */
        0xeef1fa10u, /* 39: vmrs       APSR_nzcv, fpscr */
        0xda000009u, /* 40: ble        word 51          at or below stock's top (or NaN): send untouched */
        0xeddf5a0du, /* 41: vldr       s11, [pc, #52]   word 56: SC_REVERB_SEND_B */
        0xed9f6a0du, /* 42: vldr       s12, [pc, #52]   word 57: SC_REVERB_SEND_C */
        0xeee65a26u, /* 43: vfma.f32   s11, s12, s13    B + C * u */
        0xeeb76a00u, /* 44: vmov.f32   s12, #1.0 */
        0xeea56aa6u, /* 45: vfma.f32   s12, s11, s13    k^2 = 1 + u * (B + C * u) */
        0xeeb56ac0u, /* 46: vcmpe.f32  s12, #0.0 */
        0xeef1fa10u, /* 47: vmrs       APSR_nzcv, fpscr */
        0xda000001u, /* 48: ble        word 51 */
        0xeeb16ac6u, /* 49: vsqrt.f32  s12, s12 */
        0xed8c6a08u, /* 50: vstr       s12, [ip, #32]   send target = k */
        0xecfd5a03u, /* 51: vpop       {s11-s13} */
        0xe51ff004u, /* 52: ldr        pc, [pc, #-4]    -> resume (vfma s16, s14, s15) */
        resume,      /* 53: resume address */
        mode_addr,   /* 54: pointer to volatile uint32_t off_mode */
        sc_reverb_float_bits(SC_REVERB_SEND_TOP), /* 55 */
        sc_reverb_float_bits(SC_REVERB_SEND_B),   /* 56 */
        sc_reverb_float_bits(SC_REVERB_SEND_C),   /* 57 */
    };
    memcpy(code, text, sizeof text);
    memcpy(&code[SC_REVERB_CURVES_AT], curves, sizeof curves);
}

static inline void sc_reverb_time_code(uint32_t code[SC_REVERB_CODE_WORDS], uint32_t resume) {
    sc_reverb_time_code_ex(code, resume, NULL);
}

/* The code above relies on r0 (reloaded at +0x10) and on the on/off float. `site` is the formula
 * in a loaded or mapped Engine: true when the function around it sets them up as in the builds measured. */
static inline int sc_reverb_time_context(const void *site) {
    static const struct { int at; uint32_t word; } expected[] = {
        {-SC_REVERB_FUNCTION + 0x24, 0xe5d02644}, /* ldrb r2, [r0, #0x644]  the on/off byte */
        {-SC_REVERB_FUNCTION + 0x5c, 0xe5945038}, /* ldr  r5, [r4, #0x38]   the type the send gain is gated on */
        {-SC_REVERB_FUNCTION + 0x30, 0xe280ce61}, /* add  ip, r0, #0x610 */
        {-SC_REVERB_FUNCTION + 0x4c, 0x1eb06a47}, /* vmovne.f32 s12, s14    1.0 when on */
        {-SC_REVERB_FUNCTION + 0x54, 0xed8c6a00}, /* vstr s12, [ip] */
        {-0x18, 0xe2840e5f},                      /* add  r0, r4, #0x5f0 */
        {8, 0xeea78a27},                          /* vfma.f32 s16, s14, s15 */
        {16, 0xe2840e5f},                         /* add  r0, r4, #0x5f0 (r0 reloaded right after vfma) */
        /* #509: ip is free at the site: written at +0x28, and on the bne path (+0x24 -> +0x3c) not
         * read before the bl at +0x58 (a call, which may clobber it). */
        {0x24, 0x1a000004},                       /* bne  +0x3c */
        {0x28, 0xe5d4c645},                       /* ldrb ip, [r4, #0x645] */
        {0x3c, 0xe50b3048},                       /* str  r3, [fp, #-72] */
        {0x40, 0xe2843f62},                       /* add  r3, r4, #0x188 */
        {0x44, 0xedc07a00},                       /* vstr s15, [r0] */
        {0x48, 0xe1a00003},                       /* mov  r0, r3 */
        {0x4c, 0xedc47a64},                       /* vstr s15, [r4, #0x190] */
        {0x50, 0xe50b2044},                       /* str  r2, [fp, #-68] */
        {0x54, 0xe50b3040},                       /* str  r3, [fp, #-64] */
    };
    for (unsigned i = 0; i < sizeof expected / sizeof *expected; ++i)
        if (memcmp((const char *)site + expected[i].at, &expected[i].word, 4)) return 0;
    uint32_t call;
    memcpy(&call, (const char *)site + 0x58, 4);
    return (call & 0xff000000u) == 0xeb000000u; /* bl */
}
#endif
