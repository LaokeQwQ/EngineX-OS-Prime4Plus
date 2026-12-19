/* Helpers shared by Reverb and Space (own prefix cfx_rs_; the frozen primitive API in cfx_prim.h is untouched).
 * Candidates for promotion into cfx_prim.h later: cfx_rs_next_prime, cfx_rs_para, cfx_rs_hadamard8. */
#ifndef CFX_REVSPACE_H
#define CFX_REVSPACE_H

#include "cfx_prim.h"

/* Smallest prime >= n (n is a delay length in samples, at most a few tens of thousands). */
static inline uint32_t cfx_rs_next_prime(uint32_t n) {
    if (n < 3u) return 3u;
    if ((n & 1u) == 0u) ++n;
    for (;; n += 2u) {
        int prime = 1;
        for (uint32_t d = 3u; d * d <= n; d += 2u)
            if (n % d == 0u) { prime = 0; break; }
        if (prime) return n;
    }
}
/* Parabolic sine, phase in turns 0 <= ph < 1, -1 .. +1, continuous with a continuous slope: a cheap slow LFO. */
static inline float cfx_rs_para(float ph) {
    float p = 2.0f * ph - 1.0f;
    return 4.0f * p * (1.0f - cfx_absf(p));
}
/* Unnormalised 8-point Walsh-Hadamard transform in place (multiply by 1/sqrt(8) for an orthogonal matrix). */
static inline void cfx_rs_hadamard8(float *v) {
    for (unsigned i = 0; i < 8u; i += 2u) { float a = v[i], b = v[i + 1u]; v[i] = a + b; v[i + 1u] = a - b; }
    for (unsigned k = 0; k < 8u; k += 4u)
        for (unsigned i = k; i < k + 2u; ++i) { float a = v[i], b = v[i + 2u]; v[i] = a + b; v[i + 2u] = a - b; }
    for (unsigned i = 0; i < 4u; ++i) { float a = v[i], b = v[i + 4u]; v[i] = a + b; v[i + 4u] = a - b; }
}
/* Wet damping design shared by both effects: a loop of delay Ls seconds that must lose 60 dB in rt seconds at low
 * frequencies and in rt_hf seconds at f_ref Hz. Gives the DC gain g of the loop and the pole p of the one-pole damping
 * filter y = (1 - p) x + p y (DC gain 1) whose gain at f_ref is the right fraction of the DC gain, so the damping is the
 * same in Hz at every sample rate (it is NOT tied to the Nyquist frequency). */
static inline void cfx_rs_loop_design(float ls, float rt, float rt_hf, unsigned rate, float f_ref, float *g, float *p) {
    if (rt_hf > rt) rt_hf = rt;
    float lg = -9.9657843f * ls; /* 3 log2(10) Ls: loop gain 10^(-3 Ls / RT) = 2^(lg / RT) */
    float gd = cfx_exp2f(lg / rt);
    float r = cfx_exp2f(lg * (1.0f / rt_hf - 1.0f / rt)); /* gain at f_ref relative to DC, <= 1 */
    if (gd > 0.9995f) gd = 0.9995f;
    *g = gd;
    float r2 = r * r, c = cfx_cos_turns(cfx_minf(f_ref / (float)rate, 0.49f));
    float om = 1.0f - r2;
    if (om < 1.0e-6f) {
        *p = 0.0f;
        return;
    }
    /* |1 - p| / |1 - p e^{-jw}| = r  =>  p = (a - sqrt(a^2 - (1 - r^2)^2)) / (1 - r^2), a = 1 - r^2 cos(w) */
    float a = 1.0f - r2 * c;
    float disc = r2 * (1.0f - c) * (2.0f - r2 * (1.0f + c));
    float pp = (a - cfx_sqrtf(disc)) / om;
    *p = cfx_clampf(pp, 0.0f, 0.999f);
}

/* ---- delay memory that is never wiped inside process() ----
 * After a quiet entry (the tail is gone and the effect goes idle) the big delay buffers are NOT cleared: only the few
 * small states are (write positions, filter states, phases) and `fill` is set to 0. `fill` counts the samples written
 * to every buffer since that logical clear. A read of a sample that was put d puts ago returns 0 when d > fill, which is
 * exactly what a freshly cleared buffer holds there; once fill >= every delay in use (the buffer is overwritten) the
 * plain read is used. prepare() and reset() do wipe the buffers (outside the audio thread) and set fill to CFX_RS_FILLED.
 * Every neighbour a Hermite read touches is checked on its own, so a fractional read near the edge sees zeros too. */
#define CFX_RS_FILLED 0x40000000u
static inline void cfx_rs_fill_step(uint32_t *fill) {
    if (*fill < CFX_RS_FILLED) ++*fill;
}
static inline float cfx_rs_tap(const float *buf, uint32_t mask, uint32_t w, uint32_t d, uint32_t fill) {
    return d <= fill ? buf[(w - d) & mask] : 0.0f;
}
/* Same arithmetic as cfx_dl_tap_herm (bit for bit when every tap is valid). d >= 2. */
static inline float cfx_rs_tap_herm(const float *buf, uint32_t mask, uint32_t w, float d, uint32_t fill) {
    uint32_t i = (uint32_t)d;
    float fr = d - (float)i;
    float xm1, x0, x1, x2;
    if (fill >= i + 2u) {
        xm1 = buf[(w - i - 2u) & mask], x0 = buf[(w - i - 1u) & mask], x1 = buf[(w - i) & mask], x2 = buf[(w - i + 1u) & mask];
    } else {
        xm1 = cfx_rs_tap(buf, mask, w, i + 2u, fill), x0 = cfx_rs_tap(buf, mask, w, i + 1u, fill);
        x1 = cfx_rs_tap(buf, mask, w, i, fill), x2 = cfx_rs_tap(buf, mask, w, i - 1u, fill);
    }
    float f = 1.0f - fr;
    float c1 = 0.5f * (x1 - xm1);
    float c2 = xm1 - 2.5f * x0 + 2.0f * x1 - 0.5f * x2;
    float c3 = 0.5f * (x2 - xm1) + 1.5f * (x0 - x1);
    return ((c3 * f + c2) * f + c1) * f + x0;
}
/* cfx_allpass with the validity rule. */
static inline float cfx_rs_allpass(float *buf, uint32_t mask, uint32_t *w, uint32_t len, float g, float x, uint32_t fill) {
    float d = cfx_rs_tap(buf, mask, *w, len, fill);
    float v = cfx_flush(x + g * d);
    buf[*w] = v;
    *w = (*w + 1u) & mask;
    return d - g * v;
}

#endif /* CFX_REVSPACE_H */
