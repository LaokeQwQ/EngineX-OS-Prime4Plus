/* TapeEchoCore: the delay core shared by Echo, Dub Echo and Jet (prefix cfx_tape_).
 *
 * One core is one channel: a power-of-two delay line (owned by the effect, passed in as buf + mask) plus a small state
 * struct. Left and right never share state. Per sample, cfx_tape_run() does, in this order:
 *
 *   1. delay time  d glides toward its target dt like a tape machine's capstan: a velocity-limited, critically damped
 *                  approach (d' = v, v follows clamp((dt - d) / tau_g, +-vmax) through a short lag). The repeats are
 *                  re-read at speed 1 - v, so a time change bends the pitch smoothly and never steps. Jet switches the
 *                  glide off and drives dt from its LFO.
 *   2. wow / flutter  two sine terms added to d (samples, peak), off when their depths are 0; phases are turns, 0 at reset.
 *                  They fade out with HOLD so a frozen loop is a pure integer delay.
 *   3. tap         four-point Hermite read at the fractional delay (d is kept in [2, mask - 4]).
 *   4. loop filter one-pole high-pass (removes DC and mud), one or two one-pole low-passes (tape / BBD darkening), then a
 *                  smooth saturator with ceiling `lim` (cfx_sat3, linear for small signals).
 *   5. hold        h = 0 .. 1 crossfades the loop's feedback path to "frozen": filters and saturator out, loop gain exactly 1,
 *                  input muted (the returned wet tap stays the filtered one, so the sound does not jump). At h = 1 the loop
 *                  is a bit-exact pure delay (whole-sample taps are read exactly), so it neither decays nor grows.
 *   6. write       line_in = send * (1 - h) + loop_gain * wet, through cfx_san (NaN / inf / denormal safe).
 *
 * The loop gain may exceed 1 (feedback "slightly beyond 1"): the saturator then limits the oscillation to a bounded level
 * (about lim * sqrt(3 * (1 - 1 / g)) for the cubic law) and nothing blows up. A negative gain gives a negative-feedback comb
 * (Jet). The function returns the wet tap (after the loop filter and saturator, before the loop gain), which the effect
 * mixes in. Everything is per sample and uses only cfx_prim.h, so the result does not depend on the block size.
 */
#ifndef CFX_TAPE_H
#define CFX_TAPE_H

#include "cfx_prim.h"

/* Longest delay line (floats per channel): 1 s at 96 kHz. cfx_tape_mask_for() picks the smallest power of two that holds
 * the needed time at the actual rate, so lower rates touch less memory. */
#define CFX_TAPE_LONG_LEN 131072u

/* Mask of the smallest power-of-two line (>= 64) holding `seconds` at `rate` plus a margin, at most max_len. */
static inline uint32_t cfx_tape_mask_for(unsigned rate, float seconds, uint32_t max_len) {
    uint32_t need = (uint32_t)((float)rate * seconds) + 24u, len = 64u;
    while (len < need && len < max_len) len <<= 1;
    return len - 1u;
}

/* Per-sample parameters, shared by the channels of one effect. The effect refreshes the filter coefficients on the
 * CFX_COEF_BLOCK lattice and the gains (g, hold) every sample from its smoothers. */
struct cfx_tape_q {
    float g;            /* loop gain, signed, may exceed 1 slightly */
    float a_hp, a_lp, a_lp2; /* one-pole coefficients; a_hp is the high-pass corner's low-pass share, a_lp2 = 1 bypasses the second pole */
    float lim, lim_inv; /* saturator ceiling and its inverse */
    float hold;         /* 0 .. 1 */
    float wow, flut;    /* modulation depth, samples peak */
    float wow_inc, flut_inc; /* turns per sample */
    float kg, av, vmax; /* glide: 1 / (tau_g * rate), per-sample lag coefficient, speed limit (samples per sample) */
    float dmax;         /* largest delay in samples (mask - 4) */
    int glide;          /* 0: d follows dt exactly */
};

struct cfx_tape_st {
    uint32_t w;
    double d, v, dt;    /* delay, its velocity, its target (samples); double so a glide lands exactly (float stalls an ulp short at 10^4 samples) */
    float hp, lp, lp2;  /* loop filter states */
    float wph, fph;     /* wow / flutter phases, turns */
};

static inline void cfx_tape_st_clear(struct cfx_tape_st *s) {
    memset(s, 0, sizeof *s);
}

/* Glide constants: tau_g is the time constant of the approach, tau_v the lag of the speed (keep tau_v <= tau_g / 4.5 so the
 * motion stays overdamped, no overshoot), vmax the speed limit (0.45 = repeats bend down to 0.55x / up to 1.45x). */
static inline void cfx_tape_set_glide(struct cfx_tape_q *q, float tau_g, float tau_v, float vmax, unsigned rate) {
    q->kg = 1.0f / (tau_g * (float)rate);
    q->av = cfx_sm_coef(tau_v, rate);
    q->vmax = vmax;
    q->glide = 1;
}

/* Input guard, taken once per input sample by the effect's process loop; the guarded value feeds the dry path, the neutral path
 * and the send alike. cfx_in_guard (cfx.h): |x| <= 64 passes bit for bit, NaN reads as 0, inf and huge values clamp to
 * +-64; then denormals read as silence (the dry path stays finite, bounded and denormal-free too). */
static inline float cfx_tape_in(float x) { return cfx_san(cfx_in_guard(x)); }
/* The send path takes at most +-8 (18 dB over full scale): a huge but finite input cannot fill the loop with garbage. */
static inline float cfx_tape_send_in(float x) { return cfx_clampf(x, -8.0f, 8.0f); }

/* The wet tap for one sample, and the line write. `send` is the already scaled input (it is muted by HOLD here). */
static inline float cfx_tape_run(struct cfx_tape_st *s, float *buf, uint32_t mask, const struct cfx_tape_q *q, float send) {
    if (q->glide) {
        double err = s->dt - s->d;
        double vd = err * (double)q->kg;
        if (vd > (double)q->vmax) vd = (double)q->vmax;
        if (vd < -(double)q->vmax) vd = -(double)q->vmax;
        s->v += (vd - s->v) * (double)q->av;
        if (s->v < 1.0e-30 && s->v > -1.0e-30) s->v = 0.0;
        s->d += s->v;
        double rem = s->dt - s->d;
        if (rem < 1.0e-4 && rem > -1.0e-4 && s->v < 1.0e-6 && s->v > -1.0e-6) {
            s->d = s->dt;
            s->v = 0.0;
        }
    } else {
        s->d = s->dt;
        s->v = 0.0;
    }
    const float h = q->hold;
    float d = (float)s->d;
    if (q->wow > 0.0f || q->flut > 0.0f) {
        d += (1.0f - h) * (q->wow * cfx_sin_turns(s->wph) + q->flut * cfx_sin_turns(s->fph));
        s->wph = cfx_phase_step(s->wph, q->wow_inc);
        s->fph = cfx_phase_step(s->fph, q->flut_inc);
    }
    d = cfx_clampf(d, 2.0f, q->dmax);
    /* a whole-sample delay is read exactly (no interpolation rounding): a frozen loop is then a bit-exact pure delay */
    const uint32_t di = (uint32_t)d;
    const float tap = (float)di == d ? buf[(s->w - di) & mask] : cfx_dl_tap_herm(buf, mask, s->w, d);

    s->hp = cfx_flush(s->hp + q->a_hp * (tap - s->hp));
    float x = tap - s->hp;
    s->lp = cfx_flush(s->lp + q->a_lp * (x - s->lp));
    s->lp2 = cfx_flush(s->lp2 + q->a_lp2 * (s->lp - s->lp2));
    float ls = q->lim * cfx_sat3(s->lp2 * q->lim_inv);

    /* The output is always the filtered, saturated tap (so engaging hold does not change what you hear); only the loop's own
     * feedback path crosses over to the raw tap, which makes a frozen loop a pure delay. */
    float fbv, g;
    if (h >= 1.0f) {
        fbv = tap;
        g = 1.0f;
    } else if (h > 0.0f) {
        fbv = ls + (tap - ls) * h;
        g = q->g + (1.0f - q->g) * (h * h); /* the loop gain rises slower than the input is muted: no surge */
    } else {
        fbv = ls;
        g = q->g;
    }
    float lin = send * cfx_maxf(0.0f, 1.0f - 2.0f * h) + fbv * g; /* the input is muted by h = 0.5 */
    buf[s->w] = cfx_san(lin);
    s->w = (s->w + 1u) & mask;
    return ls;
}

#endif /* CFX_TAPE_H */
