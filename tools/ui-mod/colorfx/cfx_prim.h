/* Shared DSP primitives for the ColorFX processors.
 *
 * C99, no libm, no allocation. Every function is static inline and deterministic: the same float operations in the
 * same order on every target (build tests with -ffp-contract=off to compare armhf and arm64 bit for bit).
 *
 * API STABILITY: other files depend on these signatures. Add new functions freely, never change or remove one.
 * An effect group that needs something else keeps it in its own header under its own prefix.
 *
 * Conventions
 *  - Rates are unsigned Hz; times are seconds; frequencies Hz; gains linear unless named _db.
 *  - Delay lines are plain power-of-two float arrays inside the effect struct, driven through (buf, mask, &write):
 *    cfx_dl_put() stores a sample and advances; cfx_dl_tap(buf, mask, w, d) is the sample put d puts ago (d >= 1), so
 *    "read, then put" is a delay of exactly d samples. Fractional taps need d >= 1 (linear) or d >= 2 (Hermite) and
 *    d <= mask - 2.
 *  - Smoothers run per sample and keep their coefficient in seconds, so block boundaries do not matter.
 *  - Every recursive state goes through cfx_flush() (denormals to zero); anything fed back also through cfx_san().
 */
#ifndef CFX_PRIM_H
#define CFX_PRIM_H

#include "cfx.h"

#define CFX_PI 3.14159265358979f

/* ---- bits, clamps, rounding ---- */
static inline uint32_t cfx_f2u(float x) { uint32_t u; memcpy(&u, &x, sizeof u); return u; }
static inline float cfx_u2f(uint32_t u) { float x; memcpy(&x, &u, sizeof x); return x; }
static inline float cfx_absf(float x) { return cfx_u2f(cfx_f2u(x) & 0x7fffffffu); }
static inline float cfx_minf(float a, float b) { return a < b ? a : b; }
static inline float cfx_maxf(float a, float b) { return a > b ? a : b; }
static inline float cfx_clampf(float x, float lo, float hi) { return x < lo ? lo : (x > hi ? hi : x); }
static inline float cfx_lerp(float a, float b, float t) { return a + (b - a) * t; }
static inline int cfx_isfinite(float x) { return (cfx_f2u(x) & 0x7f800000u) != 0x7f800000u; }
/* Denormals and tiny values to exact zero: apply to every recursive state each sample. */
static inline float cfx_flush(float x) { return cfx_absf(x) < 1.0e-20f ? 0.0f : x; }
/* Input guard: cfx_in_guard() and CFX_IN_LIMIT are defined in cfx.h (included above) so the unprepared pass-through
 * (cfx_copy_through) applies the same rule; signature and behaviour unchanged. */
/* NaN / inf to zero, tiny to zero: apply to anything fed back. */
static inline float cfx_san(float x) { return cfx_isfinite(x) ? cfx_flush(x) : 0.0f; }
/* floor for |x| < 2^23 (control values, delays, phases). */
static inline float cfx_floorf(float x) {
    int i = (int)x;
    return (float)(i - (x < (float)i));
}
static inline float cfx_roundf(float x) { return cfx_floorf(x + 0.5f); }
static inline float cfx_smoothstep(float x) {
    x = cfx_clampf(x, 0.0f, 1.0f);
    return x * x * (3.0f - 2.0f * x);
}

/* ---- transcendental functions without libm (float accuracy for audio control and LFOs) ---- */
/* 2^x, relative error < 2e-7 for |x| < 120. */
static inline float cfx_exp2f(float x) {
    if (x > 120.0f) x = 120.0f;
    if (x < -120.0f) x = -120.0f;
    int n = (int)(x + (x >= 0.0f ? 0.5f : -0.5f));
    float f = x - (float)n;
    float p = 1.0f + f * (0.69314718f + f * (0.24022651f + f * (0.05550411f + f * (0.00961813f + f * (0.00133336f + f * (0.00015404f + f * 0.0000152527f))))));
    return p * cfx_u2f((uint32_t)(n + 127) << 23);
}
/* log2(x), absolute error < 1e-6 for finite x > 0; <= 0 and NaN give -126. */
static inline float cfx_log2f(float x) {
    if (!(x > 1.17549435e-38f)) return -126.0f;
    uint32_t u = cfx_f2u(x);
    int e = (int)(u >> 23) - 127;
    float m = cfx_u2f((u & 0x007fffffu) | 0x3f800000u);
    if (m > 1.41421356f) { m *= 0.5f; e += 1; }
    float t = (m - 1.0f) / (m + 1.0f);
    float t2 = t * t;
    float s = t * (2.0f + t2 * (0.66666667f + t2 * (0.4f + t2 * (0.28571429f + t2 * 0.22222222f))));
    return (float)e + s * 1.44269504f;
}
static inline float cfx_powf(float a, float b) { return a > 0.0f ? cfx_exp2f(b * cfx_log2f(a)) : 0.0f; }
/* sin(2 pi t) for any |t| < 2^23, absolute error < 1e-6. */
static inline float cfx_sin_turns(float t) {
    t -= cfx_floorf(t);
    if (t > 0.5f) t -= 1.0f;
    if (t > 0.25f) t = 0.5f - t;
    else if (t < -0.25f) t = -0.5f - t;
    float x = t * 6.28318531f;
    float x2 = x * x;
    return x * (1.0f + x2 * (-0.16666667f + x2 * (0.00833333f + x2 * (-0.000198413f + x2 * (2.75573e-6f + x2 * -2.50521e-8f)))));
}
static inline float cfx_cos_turns(float t) { return cfx_sin_turns(t + 0.25f); }
static inline float cfx_sinf(float r) { return cfx_sin_turns(r * 0.15915494f); }
static inline float cfx_cosf(float r) { return cfx_sin_turns(r * 0.15915494f + 0.25f); }
/* tan(pi u) for the filter pre-warp, u = fc / rate; clamped to 1e-6 .. 0.4999. */
static inline float cfx_tan_pi(float u) {
    u = cfx_clampf(u, 1.0e-6f, 0.4999f);
    return cfx_sin_turns(u * 0.5f) / cfx_sin_turns(u * 0.5f + 0.25f);
}
/* sqrt, relative error < 1e-6; x <= 0 gives 0. */
static inline float cfx_sqrtf(float x) {
    if (!(x > 0.0f) || !cfx_isfinite(x)) return 0.0f;
    float y = cfx_u2f(0x1fbd1df5u + (cfx_f2u(x) >> 1));
    y = 0.5f * (y + x / y);
    y = 0.5f * (y + x / y);
    y = 0.5f * (y + x / y);
    return y;
}
/* tanh by the [7/6] Pade form, error < 1e-3 over the range, exactly +-1 beyond 4.97. */
static inline float cfx_tanhf(float x) {
    if (x >= 4.97f) return 1.0f;
    if (x <= -4.97f) return -1.0f;
    float x2 = x * x;
    return x * (135135.0f + x2 * (17325.0f + x2 * (378.0f + x2))) / (135135.0f + x2 * (62370.0f + x2 * (3150.0f + x2 * 28.0f)));
}
/* Smooth saturator: x * (27 + x^2) / (27 + 9 x^2), hard +-1 from |x| = 3 where it reaches 1 exactly. */
static inline float cfx_sat3(float x) {
    if (x >= 3.0f) return 1.0f;
    if (x <= -3.0f) return -1.0f;
    float x2 = x * x;
    return x * (27.0f + x2) / (27.0f + 9.0f * x2);
}
/* Cubic soft clip, ceiling 2/3 reached at |x| = 1 and held. */
static inline float cfx_softclip(float x) {
    if (x >= 1.0f) return 0.66666667f;
    if (x <= -1.0f) return -0.66666667f;
    return x - x * x * x * 0.33333333f;
}
static inline float cfx_db2lin(float db) { return cfx_exp2f(db * 0.16609640f); }
static inline float cfx_lin2db(float x) { return 6.0205999f * cfx_log2f(x); }
static inline float cfx_semitones_to_ratio(float st) { return cfx_exp2f(st * (1.0f / 12.0f)); }

/* 1 - exp(-x), accurate for small x (smoother coefficients). */
static inline float cfx_one_minus_exp_neg(float x) {
    if (x < 0.1f) return x * (1.0f - x * (0.5f - x * (0.16666667f - x * 0.041666668f)));
    return 1.0f - cfx_exp2f(-x * 1.44269504f);
}

/* ---- control mapping ---- */
/* Piecewise-linear table of (x, y) pairs sorted by x, n pairs; clamps outside. For measured control curves. */
static inline float cfx_pwl(const float *xy, unsigned n, float x) {
    if (n == 0u) return 0.0f;
    if (x <= xy[0] || n == 1u) return xy[1];
    for (unsigned i = 1; i < n; ++i) {
        if (x <= xy[2u * i]) {
            float x0 = xy[2u * (i - 1u)], x1 = xy[2u * i];
            float t = x1 > x0 ? (x - x0) / (x1 - x0) : 1.0f;
            return xy[2u * (i - 1u) + 1u] + (xy[2u * i + 1u] - xy[2u * (i - 1u) + 1u]) * t;
        }
    }
    return xy[2u * (n - 1u) + 1u];
}
/* An 8-bit code to -1 .. +1 with a neutral band: codes lo..hi (inclusive) give 0, 0 gives -1, 255 gives +1, linear
 * outside the band. The reference controls centre on 127 or 128 depending on the control: pass the pair that effect uses
 * (127, 128 for a two-code band, 127, 127 or 128, 128 for a single code). */
static inline float cfx_bipolar8(int code, int lo, int hi) {
    if (code < 0) code = 0;
    if (code > 255) code = 255;
    if (code >= lo && code <= hi) return 0.0f;
    if (code < lo) return -(float)(lo - code) / (float)lo;
    return (float)(code - hi) / (float)(255 - hi);
}
/* The same from a normalised control value: quantised to its 8-bit code first, as the control path does. */
static inline float cfx_bipolar(float norm, int lo, int hi) { return cfx_bipolar8(cfx_ctl8(norm), lo, hi); }

/* ---- smoothers ---- */
/* One-pole smoother: y approaches t with time constant tau seconds. It keeps the distance to the target (e = y - t) and
 * shrinks that by a constant factor per sample, so it converges to exactly t (a float y += (t - y) * a stalls a few ulp
 * / a short of the target, 3e-5 for a 20 ms constant). A new target adds the step to e, so the output does not jump. */
struct cfx_sm { float y, t, e, k; };
static inline float cfx_sm_coef(float tau_s, unsigned rate) {
    return cfx_one_minus_exp_neg(1.0f / (tau_s * (float)rate)); /* 1 - k, the share of the distance covered per sample */
}
static inline void cfx_sm_time(struct cfx_sm *s, float tau_s, unsigned rate) { s->k = 1.0f - cfx_sm_coef(tau_s, rate); }
static inline void cfx_sm_init(struct cfx_sm *s, float v, float tau_s, unsigned rate) {
    s->y = s->t = v;
    s->e = 0.0f;
    cfx_sm_time(s, tau_s, rate);
}
static inline void cfx_sm_set(struct cfx_sm *s, float t) {
    s->e += s->t - t;
    s->t = t;
}
static inline void cfx_sm_snap(struct cfx_sm *s) {
    s->e = 0.0f;
    s->y = s->t;
}
static inline float cfx_sm_step(struct cfx_sm *s) {
    s->e *= s->k;
    if (s->e > -1.0e-9f && s->e < 1.0e-9f) s->e = 0.0f;
    s->y = s->t + s->e;
    return s->y;
}
/* Linear ramp over a fixed number of samples (gain ramps, fades): lands exactly on the target. */
struct cfx_ramp { float y, step, tgt; unsigned n; };
static inline void cfx_ramp_to(struct cfx_ramp *r, float target, unsigned samples) {
    r->tgt = target;
    if (samples == 0u) { r->y = target; r->step = 0.0f; r->n = 0u; return; }
    r->step = (target - r->y) / (float)samples;
    r->n = samples;
}
static inline void cfx_ramp_snap(struct cfx_ramp *r, float v) { r->y = r->tgt = v; r->step = 0.0f; r->n = 0u; }
static inline float cfx_ramp_step(struct cfx_ramp *r) {
    if (r->n) {
        if (--r->n == 0u) r->y = r->tgt;
        else r->y += r->step;
    }
    return r->y;
}

/* ---- delay lines ---- */
static inline void cfx_dl_put(float *buf, uint32_t mask, uint32_t *w, float x) {
    buf[*w] = x;
    *w = (*w + 1u) & mask;
}
static inline float cfx_dl_tap(const float *buf, uint32_t mask, uint32_t w, uint32_t d) { return buf[(w - d) & mask]; }
/* Linear interpolation, d >= 1. */
static inline float cfx_dl_tap_lin(const float *buf, uint32_t mask, uint32_t w, float d) {
    uint32_t i = (uint32_t)d;
    float fr = d - (float)i;
    float a = buf[(w - i) & mask], b = buf[(w - i - 1u) & mask];
    return a + (b - a) * fr;
}
/* Four-point Hermite, d >= 2: smooth enough for modulated delays and pitch shifting. */
static inline float cfx_dl_tap_herm(const float *buf, uint32_t mask, uint32_t w, float d) {
    uint32_t i = (uint32_t)d;
    float fr = d - (float)i;
    float xm1 = buf[(w - i - 2u) & mask], x0 = buf[(w - i - 1u) & mask], x1 = buf[(w - i) & mask], x2 = buf[(w - i + 1u) & mask];
    float f = 1.0f - fr;
    float c1 = 0.5f * (x1 - xm1);
    float c2 = xm1 - 2.5f * x0 + 2.0f * x1 - 0.5f * x2;
    float c3 = 0.5f * (x2 - xm1) + 1.5f * (x0 - x1);
    return ((c3 * f + c2) * f + c1) * f + x0;
}
/* Schroeder all-pass of integer length len (unity gain at every frequency): returns the output for input x. */
static inline float cfx_allpass(float *buf, uint32_t mask, uint32_t *w, uint32_t len, float g, float x) {
    float d = buf[(*w - len) & mask];
    float v = cfx_flush(x + g * d);
    buf[*w] = v;
    *w = (*w + 1u) & mask;
    return d - g * v;
}
/* Feedback comb of integer length len with a one-pole damping filter in the loop (state *lp, damp 0..1 = more damping). */
static inline float cfx_comb(float *buf, uint32_t mask, uint32_t *w, uint32_t len, float fb, float damp, float *lp, float x) {
    float d = buf[(*w - len) & mask];
    *lp = cfx_flush(d + damp * (*lp - d));
    buf[*w] = cfx_flush(x + fb * *lp);
    *w = (*w + 1u) & mask;
    return d;
}

/* ---- filters ---- */
/* One-pole low-pass coefficient for cutoff fc: y += a * (x - y). */
static inline float cfx_op_coef(float fc, unsigned rate) {
    float x = 6.28318531f * fc / (float)rate;
    return cfx_one_minus_exp_neg(cfx_minf(x, 3.0f));
}
static inline float cfx_op_lp(float *y, float a, float x) {
    *y = cfx_flush(*y + a * (x - *y));
    return *y;
}
/* Zavalishin TPT state-variable filter: 12 dB/oct low-pass, band-pass, high-pass from one set of coefficients. */
struct cfx_svf { float a1, a2, a3, k, ic1, ic2; };
static inline void cfx_svf_set(struct cfx_svf *s, float fc, float q, unsigned rate) {
    float g = cfx_tan_pi(fc / (float)rate);
    float k = 1.0f / (q > 0.05f ? q : 0.05f);
    s->k = k;
    s->a1 = 1.0f / (1.0f + g * (g + k));
    s->a2 = g * s->a1;
    s->a3 = g * s->a2;
}
static inline void cfx_svf_clear(struct cfx_svf *s) { s->ic1 = s->ic2 = 0.0f; }
static inline void cfx_svf_run(struct cfx_svf *s, float x, float *lp, float *bp, float *hp) {
    float v3 = x - s->ic2;
    float v1 = s->a1 * s->ic1 + s->a2 * v3;
    float v2 = s->ic2 + s->a2 * s->ic1 + s->a3 * v3;
    s->ic1 = cfx_flush(2.0f * v1 - s->ic1);
    s->ic2 = cfx_flush(2.0f * v2 - s->ic2);
    *lp = v2;
    *bp = v1;
    *hp = x - s->k * v1 - v2;
}
/* RBJ biquad, transposed direct form II. gain_db only matters for the peak and shelf types. */
enum { CFX_BQ_LP, CFX_BQ_HP, CFX_BQ_BP, CFX_BQ_NOTCH, CFX_BQ_PEAK, CFX_BQ_LOWSHELF, CFX_BQ_HIGHSHELF, CFX_BQ_ALLPASS };
struct cfx_biquad { float b0, b1, b2, a1, a2, z1, z2; };
static inline void cfx_bq_set(struct cfx_biquad *b, int type, float fc, float q, float gain_db, unsigned rate) {
    float u = cfx_clampf(fc / (float)rate, 1.0e-5f, 0.49f);
    float sw = cfx_sin_turns(u), cw = cfx_cos_turns(u);
    float al = sw / (2.0f * (q > 0.01f ? q : 0.01f));
    float A = cfx_exp2f(gain_db * 0.0830482f); /* 10^(db / 40) */
    float b0, b1, b2, a0, a1, a2;
    switch (type) {
    case CFX_BQ_HP:
        b0 = (1.0f + cw) * 0.5f; b1 = -(1.0f + cw); b2 = b0; a0 = 1.0f + al; a1 = -2.0f * cw; a2 = 1.0f - al;
        break;
    case CFX_BQ_BP:
        b0 = al; b1 = 0.0f; b2 = -al; a0 = 1.0f + al; a1 = -2.0f * cw; a2 = 1.0f - al;
        break;
    case CFX_BQ_NOTCH:
        b0 = 1.0f; b1 = -2.0f * cw; b2 = 1.0f; a0 = 1.0f + al; a1 = -2.0f * cw; a2 = 1.0f - al;
        break;
    case CFX_BQ_PEAK:
        b0 = 1.0f + al * A; b1 = -2.0f * cw; b2 = 1.0f - al * A; a0 = 1.0f + al / A; a1 = -2.0f * cw; a2 = 1.0f - al / A;
        break;
    case CFX_BQ_LOWSHELF: {
        float sa = 2.0f * cfx_sqrtf(A) * al;
        b0 = A * ((A + 1.0f) - (A - 1.0f) * cw + sa);
        b1 = 2.0f * A * ((A - 1.0f) - (A + 1.0f) * cw);
        b2 = A * ((A + 1.0f) - (A - 1.0f) * cw - sa);
        a0 = (A + 1.0f) + (A - 1.0f) * cw + sa;
        a1 = -2.0f * ((A - 1.0f) + (A + 1.0f) * cw);
        a2 = (A + 1.0f) + (A - 1.0f) * cw - sa;
        break;
    }
    case CFX_BQ_HIGHSHELF: {
        float sa = 2.0f * cfx_sqrtf(A) * al;
        b0 = A * ((A + 1.0f) + (A - 1.0f) * cw + sa);
        b1 = -2.0f * A * ((A - 1.0f) + (A + 1.0f) * cw);
        b2 = A * ((A + 1.0f) + (A - 1.0f) * cw - sa);
        a0 = (A + 1.0f) - (A - 1.0f) * cw + sa;
        a1 = 2.0f * ((A - 1.0f) - (A + 1.0f) * cw);
        a2 = (A + 1.0f) - (A - 1.0f) * cw - sa;
        break;
    }
    case CFX_BQ_ALLPASS:
        b0 = 1.0f - al; b1 = -2.0f * cw; b2 = 1.0f + al; a0 = 1.0f + al; a1 = -2.0f * cw; a2 = 1.0f - al;
        break;
    case CFX_BQ_LP:
    default:
        b0 = (1.0f - cw) * 0.5f; b1 = 1.0f - cw; b2 = b0; a0 = 1.0f + al; a1 = -2.0f * cw; a2 = 1.0f - al;
        break;
    }
    float ia = 1.0f / a0;
    b->b0 = b0 * ia; b->b1 = b1 * ia; b->b2 = b2 * ia; b->a1 = a1 * ia; b->a2 = a2 * ia;
}
static inline void cfx_bq_clear(struct cfx_biquad *b) { b->z1 = b->z2 = 0.0f; }
static inline float cfx_bq_run(struct cfx_biquad *b, float x) {
    float y = b->b0 * x + b->z1;
    b->z1 = cfx_flush(b->b1 * x - b->a1 * y + b->z2);
    b->z2 = cfx_flush(b->b2 * x - b->a2 * y);
    return y;
}

/* ---- oscillators and noise ---- */
/* Phase accumulators run in turns, 0 <= ph < 1; inc = frequency / rate. Shapes return -1 .. +1. */
static inline float cfx_phase_step(float ph, float inc) {
    ph += inc;
    return ph - (float)(int)ph;
}
static inline float cfx_lfo_sin(float ph) { return cfx_sin_turns(ph); }
static inline float cfx_lfo_tri(float ph) {
    float t = ph < 0.5f ? ph : 1.0f - ph;
    return 4.0f * t - 1.0f;
}
static inline float cfx_lfo_saw(float ph) { return 2.0f * ph - 1.0f; }
/* White noise: xorshift32 (state must start non-zero), uniform in [-1, 1). */
static inline uint32_t cfx_rng_next(uint32_t *s) {
    uint32_t x = *s ? *s : 0x9e3779b9u;
    x ^= x << 13;
    x ^= x >> 17;
    x ^= x << 5;
    *s = x;
    return x;
}
static inline float cfx_rng_f(uint32_t *s) { return (float)(int32_t)cfx_rng_next(s) * 4.65661287e-10f; }

/* ---- envelope followers and gain computers ---- */
/* Attack / release follower on a non-negative level: coefficients from cfx_sm_coef(time, rate). */
static inline float cfx_env_run(float *y, float level, float a_att, float a_rel) {
    float d = level - *y;
    *y = cfx_flush(*y + d * (d > 0.0f ? a_att : a_rel));
    return *y;
}
/* Equal-power crossfade gains for t in 0..1: ga = cos(t pi/2) (outgoing), gb = sin(t pi/2) (incoming). */
static inline void cfx_xfade_eqp(float t, float *ga, float *gb) {
    t = cfx_clampf(t, 0.0f, 1.0f);
    *ga = cfx_sin_turns(t * 0.25f + 0.25f);
    *gb = cfx_sin_turns(t * 0.25f);
}

#endif /* CFX_PRIM_H */
