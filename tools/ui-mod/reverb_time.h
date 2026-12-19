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
 * so the DJ can always shorten or kill a tail immediately. */
#ifndef SC_REVERB_TIME_H
#define SC_REVERB_TIME_H
#include <stddef.h>
#include <stdint.h>
#include <string.h>

#define SC_REVERB_KNEE 0.82f
#define SC_REVERB_TOP ((1.0f - SC_REVERB_KNEE) + 0.5f) /* 0.68: A - 0.5 plus the part above the knee, at A = 1 */
#define SC_REVERB_TIME_MAX 0.99f                       /* 0.65 + SC_REVERB_TOP / 2; keep it below 1.00 */
#define SC_REVERB_OFF_FOLLOW_TOP 0.65f                 /* 0.65 + 0.65 / 2 = 0.975 (~16 s max on FX OFF) */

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

/* Runs in place of the formula's first two instructions (vsub s14, s14, s15 and the load of
 * 0.65 into s16) and resumes at the third, Engine's own vfma s16, s14, s15 (s15 is 0.5).
 * r0 is the DSP object + 0x5f0 there (and unconditionally reloaded immediately after vfma);
 * [r0, #32] (+0x610) is 1.0f while the effect is on and 0.0f when off.
 * s14 is dead after that vfma and the flags are set again before their next use.
 * off_mode_ptr points to an aligned 32-bit word (0..3) updated off-RT; NULL keeps stock OFF. */
enum { SC_REVERB_CODE_WORDS = 48, SC_REVERB_FUNCTION = 0x280 /* from the function's start to the site */ };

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
    const uint32_t text[28] = {
        0xee377a67u, /*  0: vsub.f32   s14, s14, s15    displaced: d = A - 0.5 */
        0xed908a08u, /*  1: vldr       s16, [r0, #32]   on: 1.0, off: 0.0 */
        0xeeb58ac0u, /*  2: vcmpe.f32  s16, #0.0 */
        0xeef1fa10u, /*  3: vmrs       APSR_nzcv, fpscr */
        0xc3a00004u, /*  4: movgt      r0, #4           on -> curves[4] */
        0xca000003u, /*  5: bgt        word 10 */
        0xe59f004cu, /*  6: ldr        r0, [pc, #76]    word 27 (mode_addr) */
        0xe5900000u, /*  7: ldr        r0, [r0]         atomic 32-bit off_mode */
        0xe3500003u, /*  8: cmp        r0, #3 */
        0x83a00000u, /*  9: movhi      r0, #0           invalid -> stock */
        0xe1a00200u, /* 10: lsl        r0, r0, #4       idx * sizeof(curve) */
        0xe080000fu, /* 11: add        r0, r0, pc       pc = word 13 */
        0xe280003cu, /* 12: add        r0, r0, #60      word 13 + 15 = word 28 (&curves[0]) */
        0xed908a02u, /* 13: vldr       s16, [r0, #8]    knee_d */
        0xee378a48u, /* 14: vsub.f32   s16, s14, s16    e = d - knee_d */
        0xeeb58ac0u, /* 15: vcmpe.f32  s16, #0.0 */
        0xeef1fa10u, /* 16: vmrs       APSR_nzcv, fpscr */
        0xce377a08u, /* 17: vaddgt.f32 s14, s14, s16    if (e > 0) d += e */
        0xed908a03u, /* 18: vldr       s16, [r0, #12]   top_d */
        0xeeb47ac8u, /* 19: vcmpe.f32  s14, s16 */
        0xeef1fa10u, /* 20: vmrs       APSR_nzcv, fpscr */
        0xceb07a48u, /* 21: vmovgt.f32 s14, s16         if (d > top_d) d = top_d */
        0xed908a01u, /* 22: vldr       s16, [r0, #4]    scale */
        0xee277a08u, /* 23: vmul.f32   s14, s14, s16    d *= scale */
        0xed908a00u, /* 24: vldr       s16, [r0, #0]    base */
        0xe51ff004u, /* 25: ldr        pc, [pc, #-4]    -> resume (vfma s16, s14, s15) */
        resume,      /* 26: resume address */
        mode_addr,   /* 27: pointer to volatile uint32_t off_mode */
    };
    memcpy(code, text, sizeof text);
    memcpy(&code[28], curves, sizeof curves);
}

static inline void sc_reverb_time_code(uint32_t code[SC_REVERB_CODE_WORDS], uint32_t resume) {
    sc_reverb_time_code_ex(code, resume, NULL);
}

/* The code above relies on r0 (reloaded at +0x10) and on the on/off float. `site` is the formula
 * in a loaded or mapped Engine: true when the function around it sets them up as in the builds measured. */
static inline int sc_reverb_time_context(const void *site) {
    static const struct { int at; uint32_t word; } expected[] = {
        {-SC_REVERB_FUNCTION + 0x24, 0xe5d02644}, /* ldrb r2, [r0, #0x644]  the on/off byte */
        {-SC_REVERB_FUNCTION + 0x30, 0xe280ce61}, /* add  ip, r0, #0x610 */
        {-SC_REVERB_FUNCTION + 0x4c, 0x1eb06a47}, /* vmovne.f32 s12, s14    1.0 when on */
        {-SC_REVERB_FUNCTION + 0x54, 0xed8c6a00}, /* vstr s12, [ip] */
        {-0x18, 0xe2840e5f},                      /* add  r0, r4, #0x5f0 */
        {8, 0xeea78a27},                          /* vfma.f32 s16, s14, s15 */
        {16, 0xe2840e5f},                         /* add  r0, r4, #0x5f0 (r0 reloaded right after vfma) */
    };
    for (unsigned i = 0; i < sizeof expected / sizeof *expected; ++i)
        if (memcmp((const char *)site + expected[i].at, &expected[i].word, 4)) return 0;
    return 1;
}
#endif
