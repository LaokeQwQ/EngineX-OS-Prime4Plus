/* cfx_dynamics.h: shared dynamics primitives for the ColorFX processors (prefix cfx_dy_). Gate Comp is the first user.
 *
 * C99, header-only, no libm, no allocation. Every function is static inline and deterministic (same float operations in
 * the same order on every target). These sit next to cfx_prim.h, not inside it, because that API is frozen: they are
 * candidates for promotion. Contents:
 *
 *   cfx_dy_split_*   four-band Linkwitz-Riley 4th-order crossover with all-pass compensation: the four bands sum to an
 *                    all-pass (flat magnitude, no notch at the crossover points). Zero latency (IIR only).
 *   cfx_dy_pow_to_db level of a power envelope in dB, peak-equivalent (a sine of amplitude A reads 20 log10 A).
 *   cfx_dy_comp_gr   soft-knee compressor gain computer: gain reduction in dB from the level over threshold.
 *   cfx_dy_gate_*    gate with hysteresis, hold, and separate opening and closing smoothing.
 *   cfx_dy_ceiling_k transparent up to a knee, smooth bound at a ceiling above it (cfx_dy_ceiling: 1.0 and 1.5).
 *   cfx_dy_clean     input sanitiser (NaN to 0, clamp to +-64).
 *
 * Envelope followers: use cfx_env_run() from cfx_prim.h on the squared band signal (a power envelope): coefficients
 * from cfx_sm_coef(time, rate). A power envelope with one time constant per direction gives a constant dB-per-second
 * release and an RMS-like reading of steady tones without a square root, and the dB level needs one log2 per sample.
 */
#ifndef CFX_DYNAMICS_H
#define CFX_DYNAMICS_H

#include "cfx_prim.h"

#define CFX_DY_BANDS 4u
#define CFX_DY_IN_LIMIT CFX_IN_LIMIT /* kept for the tests: the one module-wide guard bound */
/* Butterworth Q: two cascaded 2nd-order sections give a Linkwitz-Riley 4th-order low-pass or high-pass. */
#define CFX_DY_Q 0.70710678f

/* Input sanitiser: the shared module rule cfx_in_guard() (NaN to 0, +-inf and anything beyond +-CFX_IN_LIMIT clamped to +-64, 36 dB
 * over full scale), then denormals and anything under 1e-20 (-400 dB) to 0. Bit-exact for every signal an audio path carries. */
static inline float cfx_dy_clean(float x) { return cfx_flush(cfx_in_guard(x)); }
/* cfx_sm_step() that does no work once the smoother has settled (e == 0 means y == t). Same result. */
static inline float cfx_dy_sm(struct cfx_sm *s) {
    if (s->e == 0.0f) {
        s->y = s->t;
        return s->t;
    }
    return cfx_sm_step(s);
}

/* ---- four-band crossover ----
 * Topology (f1 < f2 < f3): the input is split at f2 into LP2(x) and HP2(x), each an LR4 (two Butterworth sections). The low
 * branch passes the all-pass of f3, then is split at f1 into band 0 (LP1) and band 1 (HP1). The high branch passes the
 * all-pass of f1, then is split at f3 into band 2 (LP3) and band 3 (HP3). Since LR4 LP + HP is exactly the 2nd-order
 * Butterworth all-pass A of its crossover point, band0 + band1 = A1 A3 LP2 and band2 + band3 = A3 A1 HP2, so the sum of the
 * four bands is A1 A2 A3: unit magnitude at every frequency, phase only. Each section is a TPT state-variable filter (stable
 * and accurate at low frequencies in float32); eleven sections per channel. */
struct cfx_dy_split {
    struct cfx_svf m[3];  /* split at f2: section on the input, LP section on the low half, HP section on the high half */
    struct cfx_svf ap_lo; /* all-pass at f3 on the low branch */
    struct cfx_svf l[3];  /* split at f1 */
    struct cfx_svf ap_hi; /* all-pass at f1 on the high branch */
    struct cfx_svf h[3];  /* split at f3 */
};
static inline void cfx_dy_split_set(struct cfx_dy_split *s, float f1, float f2, float f3, unsigned rate) {
    for (unsigned i = 0; i < 3u; ++i) {
        cfx_svf_set(&s->m[i], f2, CFX_DY_Q, rate);
        cfx_svf_set(&s->l[i], f1, CFX_DY_Q, rate);
        cfx_svf_set(&s->h[i], f3, CFX_DY_Q, rate);
    }
    cfx_svf_set(&s->ap_lo, f3, CFX_DY_Q, rate);
    cfx_svf_set(&s->ap_hi, f1, CFX_DY_Q, rate);
}
static inline void cfx_dy_split_clear(struct cfx_dy_split *s) {
    for (unsigned i = 0; i < 3u; ++i) {
        cfx_svf_clear(&s->m[i]);
        cfx_svf_clear(&s->l[i]);
        cfx_svf_clear(&s->h[i]);
    }
    cfx_svf_clear(&s->ap_lo);
    cfx_svf_clear(&s->ap_hi);
}
/* One sample in, four band samples out (b[0] lowest). */
static inline void cfx_dy_split_run(struct cfx_dy_split *s, float x, float b[4]) {
    float lp, bp, hp, lo, hi, junk;
    cfx_svf_run(&s->m[0], x, &lp, &bp, &hp);
    cfx_svf_run(&s->m[1], lp, &lo, &bp, &junk); /* LP of LP */
    cfx_svf_run(&s->m[2], hp, &junk, &bp, &hi); /* HP of HP */
    cfx_svf_run(&s->ap_lo, lo, &junk, &bp, &hp);
    lo = lo - 2.0f * s->ap_lo.k * bp; /* all-pass = x - 2 k bandpass */
    cfx_svf_run(&s->ap_hi, hi, &junk, &bp, &hp);
    hi = hi - 2.0f * s->ap_hi.k * bp;
    cfx_svf_run(&s->l[0], lo, &lp, &bp, &hp);
    cfx_svf_run(&s->l[1], lp, &b[0], &bp, &junk);
    cfx_svf_run(&s->l[2], hp, &junk, &bp, &b[1]);
    cfx_svf_run(&s->h[0], hi, &lp, &bp, &hp);
    cfx_svf_run(&s->h[1], lp, &b[2], &bp, &junk);
    cfx_svf_run(&s->h[2], hp, &junk, &bp, &b[3]);
}

/* ---- level ---- */
/* Peak-equivalent dB of a power envelope e (mean square): 10 log10(2 e), so a sine of amplitude A reads 20 log10 A.
 * Silence (e <= 0) reads about -372 dB. */
static inline float cfx_dy_pow_to_db(float e) { return 3.0103f * (1.0f + cfx_log2f(e)); }

/* ---- compressor gain computer ----
 * over = level - threshold (dB), m = 1 - 1/ratio, knee = knee width in dB (> 0). Returns the gain reduction in dB (>= 0):
 * zero below the knee, m * over above it, a quadratic blend inside (continuous and with continuous slope). */
static inline float cfx_dy_comp_gr(float over, float m, float knee) {
    float h = 0.5f * knee;
    if (over <= -h) return 0.0f;
    if (over >= h) return m * over;
    float t = over + h;
    return m * t * t / (2.0f * knee);
}

/* ---- gate ----
 * One gate per band and channel. e is the power envelope, thr_open / thr_close its thresholds in the same unit
 * (thr_close < thr_open: the hysteresis). The gate opens when e > thr_open; while open it stays open as long as e stays
 * above thr_close, and for hold_n samples after e falls below it. Closed, the gain target is `range` (linear, 0..1; 1 makes
 * the gate transparent). The gain moves to its target with a_open (rising) or a_close (falling), coefficients from cfx_sm_coef,
 * and lands exactly on its target when it gets within 1e-5. */
struct cfx_dy_gate {
    float g;       /* the gain, initially 1 */
    unsigned hold; /* samples of hold left */
    unsigned open; /* 1 open (initial), 0 closed */
};
static inline void cfx_dy_gate_init(struct cfx_dy_gate *s) {
    s->g = 1.0f;
    s->hold = 0u;
    s->open = 1u;
}
static inline float cfx_dy_gate_step(struct cfx_dy_gate *s, float e, float thr_open, float thr_close, unsigned hold_n, float range, float a_open,
                                     float a_close) {
    if (e > thr_open) {
        s->open = 1u;
        s->hold = hold_n;
    } else if (s->open) {
        if (e > thr_close) s->hold = hold_n;
        else if (s->hold) --s->hold;
        else s->open = 0u;
    }
    float tgt = s->open ? 1.0f : range;
    float d = tgt - s->g;
    s->g += d * (d > 0.0f ? a_open : a_close);
    if (cfx_absf(tgt - s->g) < 1.0e-5f) s->g = tgt; /* a float one-pole stalls a few 1e-6 short of its target */
    return s->g;
}

/* ---- output ceiling ----
 * Identity for |x| <= knee, then a smooth approach (continuous value and slope, tanh) to the asymptote `top` > knee. */
static inline float cfx_dy_ceiling_k(float x, float knee, float top) {
    float a = cfx_absf(x);
    if (a <= knee) return x;
    float r = top - knee;
    float y = knee + r * cfx_tanhf((a - knee) / r);
    return x < 0.0f ? -y : y;
}
/* The lenient ceiling: identity up to 1, asymptote 1.5 (the worst case of a band sum, whose phase shifts raise the peaks of a mix). */
static inline float cfx_dy_ceiling(float x) { return cfx_dy_ceiling_k(x, 1.0f, 1.5f); }

#endif /* CFX_DYNAMICS_H */
