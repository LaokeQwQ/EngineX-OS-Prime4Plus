/* Shared stereo pitch shifter of Pitch and Auto Tune (struct cfx_ps), run one frame at a time.
 *
 * Structure: two read heads on a delay line, half a grain apart, each swept through the line at the resampling speed
 * `ratio` (so the delay of a head drifts by 1 - ratio per sample) and cross-faded with complementary sin^2 windows
 * (w_A + w_B = 1). When a head's window is at zero it jumps back to the start of its sweep. The jump target is
 * chosen WSOLA style: the new head position is searched within +-search around the nominal one for the best
 * normalised cross-correlation (on a low-passed mono sum, coarse then fine) with what the other head is playing,
 * so both heads are in phase while they cross-fade. One search serves both channels, so the stereo image holds and the
 * channels stay independent otherwise. Reads use 4-point Hermite interpolation at a fractional position kept in double
 * precision; for ratio > 1 the signal entering the line is low-passed (8th-order Butterworth) at 0.44 rate / ratio so the
 * faster read does not alias.
 *
 * Latency and the dry path: the wet path has an average delay of dm samples (the window centre: constant for every
 * ratio). The dry path is a plain delay of exactly dm samples, so wet and dry stay time-aligned while they cross-fade
 * and an engaging or releasing shift does not move the sound in time. When |st| is below the release threshold and the
 * fade has settled the output is that delayed dry signal bit for bit.
 *
 * Everything is per-sample state keyed to the sample counter, so the output does not depend on the host's block size.
 * All buffers are inside the struct, sized for 96 kHz. */
#ifndef CFX_PITCHSHIFT_H
#define CFX_PITCHSHIFT_H

#include "cfx_prim.h"

#define CFX_PS_BUF 4096u  /* wet and analysis lines (power of two; the longest delay is about 3300 samples at 96 kHz) */
#define CFX_PS_DBUF 2048u /* dry line (power of two, >= dm + 1) */
#define CFX_PS_MAXNL 128u /* correlation points */

/* All tunables of the shifter. */
static const struct cfx_ps_cfg {
    float grain_s;    /* window length: both heads together cover it twice over; the latency follows from it */
    float search_s;   /* alignment search range, +- */
    float corr_s;     /* correlation length */
    unsigned margin;  /* extra samples of delay headroom */
    float bias;       /* score penalty at the edge of the search range: ties go to the nominal position */
    float fade_s;     /* dry <-> wet cross-fade time constant */
    float eng_on;     /* |semitones| above this engages the wet path */
    float eng_off;    /* below this the wet path is released */
    float st_max;     /* shift range, +- semitones */
    float mon_hz;     /* analysis low-pass of the mono sum used for the alignment search */
    float lp_frac;    /* anti-alias cut-off at ratio 1, as a share of the sample rate */
    float q[4];       /* the four sections of the 8th-order Butterworth anti-alias filter */
    float min_energy; /* correlation window energy below which no search is made */
    float cut_slew;   /* per control tick (16 samples) share of the way the anti-alias cut-off moves to its target */
    float xfade;      /* cross-fade length as a share of the grain (0.5 = full overlap, sin^2 windows); the head plays alone in between */
    float edge_ramp;  /* a head closer than this to the write point (samples) fades out instead of clamping hard */
} cfx_ps_cfg = {0.022f, 0.010f, 0.010f, 4u, 0.0015f, 0.012f, 0.02f, 0.005f, 12.0f, 1200.0f, 0.44f, {0.5098f, 0.6013f, 0.8999f, 2.5629f}, 1.0e-7f, 0.06f, 0.5f, 64.0f};

struct cfx_ps {
    uint32_t rate, nch;
    uint32_t grain, half, search, nl, stride, dm;
    float inv_grain, mon_a, cut_r, prev_st;
    uint32_t w, ph; /* samples written since prepare; position in the grain, 0 .. grain - 1 */
    int engaged, release_realign;
    double da, db; /* head delays in samples */
    float lp1, lp2;
    struct cfx_sm fade;
    struct cfx_biquad bq[2][4];
    float wet[2][CFX_PS_BUF];
    float mon[CFX_PS_BUF];
    float dry[2][CFX_PS_DBUF];
};
#define CFX_PS_RESET_CLEAR_BYTES (sizeof(((struct cfx_ps *)0)->wet[0]) * 2u + sizeof(((struct cfx_ps *)0)->mon) + sizeof(((struct cfx_ps *)0)->dry[0]) * 2u)

/* Guard every source sample before it reaches dry, wet, monitor, or feedback state. */
static inline float cfx_ps_clean(float x) { return cfx_flush(cfx_in_guard(x)); }
/* Weight of a head by its distance to the write point: 1 beyond edge_ramp samples, falling to 0 at the 2-sample minimum. */
static inline float cfx_ps_edge(double d) { return cfx_clampf((float)(d - 2.0) * (1.0f / cfx_ps_cfg.edge_ramp), 0.0f, 1.0f); }
/* Weight of head A at grain position x (0 .. 1): rises over the first xfade of the grain, flat to the middle, falls over xfade after it; head B is
 * the same shifted by half a grain, so the two weights sum to 1. */
static inline float cfx_ps_window(float x) {
    const float cf = cfx_ps_cfg.xfade;
    float u;
    if (x < cf) u = x / cf;
    else if (x < 0.5f) return 1.0f;
    else if (x < 0.5f + cf) u = 1.0f - (x - 0.5f) / cf;
    else return 0.0f;
    return 0.5f - 0.5f * cfx_cos_turns(0.5f * u);
}
static inline float cfx_ps_aa(struct cfx_biquad *q, float x) {
    return cfx_bq_run(&q[3], cfx_bq_run(&q[2], cfx_bq_run(&q[1], cfx_bq_run(&q[0], x))));
}
static inline int32_t cfx_ps_ifloor(double x) {
    int32_t i = (int32_t)x;
    return i - (x < (double)i);
}
/* 4-point Hermite at (i + fr) samples back, i >= 2, 0 <= fr < 1: the same formula as cfx_dl_tap_herm with an exact split position. */
static inline float cfx_ps_herm(const float *buf, uint32_t mask, uint32_t w, int32_t i, float fr) {
    uint32_t u = (uint32_t)i;
    float xm1 = buf[(w - u - 2u) & mask], x0 = buf[(w - u - 1u) & mask], x1 = buf[(w - u) & mask], x2 = buf[(w - u + 1u) & mask];
    float f = 1.0f - fr;
    float c1 = 0.5f * (x1 - xm1);
    float c2 = xm1 - 2.5f * x0 + 2.0f * x1 - 0.5f * x2;
    float c3 = 0.5f * (x2 - xm1) + 1.5f * (x0 - x1);
    return ((c3 * f + c2) * f + c1) * f + x0;
}

static inline void cfx_ps_cut_set(struct cfx_ps *ps, float cr) {
    float fc = cfx_ps_cfg.lp_frac * (float)ps->rate / cr;
    for (unsigned k = 0; k < 4u; ++k) {
        struct cfx_biquad a;
        cfx_bq_set(&a, CFX_BQ_LP, fc, cfx_ps_cfg.q[k], 0.0f, ps->rate);
        for (unsigned ch = 0; ch < 2u; ++ch) {
            struct cfx_biquad *s = &ps->bq[ch][k];
            s->b0 = a.b0; s->b1 = a.b1; s->b2 = a.b2; s->a1 = a.a1; s->a2 = a.a2;
        }
    }
    ps->cut_r = cr;
}

/* Clears all state and recomputes everything that depends on the rate. nch is 1 or 2. */
static inline void cfx_ps_prepare(struct cfx_ps *ps, unsigned rate, unsigned nch) {
    const struct cfx_ps_cfg *c = &cfx_ps_cfg;
    memset(ps, 0, sizeof *ps);
    ps->rate = rate;
    ps->nch = nch;
    ps->stride = rate >= 66000u ? 8u : 4u;
    unsigned g = (unsigned)(c->grain_s * (float)rate + 0.5f);
    g = (g + 1u) & ~1u;
    ps->grain = g;
    ps->half = g / 2u;
    ps->inv_grain = 1.0f / (float)g;
    ps->search = ((unsigned)(c->search_s * (float)rate + 0.5f) / ps->stride) * ps->stride;
    ps->nl = (unsigned)(c->corr_s * (float)rate / (float)ps->stride + 0.5f);
    if (ps->nl > CFX_PS_MAXNL) ps->nl = CFX_PS_MAXNL;
    ps->dm = ps->half + ps->search + c->margin;
    ps->mon_a = cfx_op_coef(c->mon_hz, rate);
    cfx_sm_init(&ps->fade, 0.0f, c->fade_s, rate);
    cfx_ps_cut_set(ps, 1.0f);
    ps->da = ps->db = (double)ps->dm;
}
/* Reset state without the oversized struct clear used by prepare(). The five line clears total exactly 64 KiB,
 * which keeps an audio-thread reset within the callback budget while preserving the prepared coefficients. */
static inline void cfx_ps_reset(struct cfx_ps *ps) {
    memset(ps->wet[0], 0, sizeof ps->wet[0]);
    memset(ps->wet[1], 0, sizeof ps->wet[1]);
    memset(ps->mon, 0, sizeof ps->mon);
    memset(ps->dry[0], 0, sizeof ps->dry[0]);
    memset(ps->dry[1], 0, sizeof ps->dry[1]);
    ps->w = ps->ph = 0u;
    ps->lp1 = ps->lp2 = 0.0f;
    ps->prev_st = 0.0f;
    ps->engaged = 0;
    ps->release_realign = 0;
    ps->da = ps->db = (double)ps->dm;
    cfx_sm_init(&ps->fade, 0.0f, cfx_ps_cfg.fade_s, ps->rate);
    cfx_ps_cut_set(ps, 1.0f);
    for (unsigned ch = 0; ch < 2u; ++ch)
        for (unsigned k = 0; k < 4u; ++k) cfx_bq_clear(&ps->bq[ch][k]);
}
static inline unsigned cfx_ps_latency(const struct cfx_ps *ps) { return ps->dm; }

/* Normalised cross-correlation of the reference t[] (energy et) with the line at delay dd, sampled at the offsets off[]. */
static inline float cfx_ps_ncc(const struct cfx_ps *ps, const float *t, float et, const int32_t *off, int32_t dd) {
    const uint32_t mask = CFX_PS_BUF - 1u;
    float sxy = 0.0f, sxx = 0.0f;
    for (unsigned j = 0; j < ps->nl; ++j) {
        int32_t k = off[j] - dd;
        if (k > -1) k = -1;
        float x = ps->mon[(ps->w + (uint32_t)k) & mask];
        sxy += t[j] * x;
        sxx += x * x;
    }
    if (sxx < 1.0e-9f) return 0.0f;
    return sxy / cfx_sqrtf(et * sxx + 1.0e-12f);
}

/* Head X restarts its sweep: nominal delay for ratio r, moved by the best alignment with head Y (delay dy). */
static inline void cfx_ps_reposition(struct cfx_ps *ps, double *dx, double dy, float r, int search_on) {
    const uint32_t mask = CFX_PS_BUF - 1u;
    double d0 = (double)ps->dm + ((double)r - 1.0) * (double)ps->half;
    int32_t dd0 = cfx_ps_ifloor(d0 + 0.5);
    int32_t best = 0;
    float frac = 0.0f;
    if (search_on) {
        float t[CFX_PS_MAXNL];
        int32_t off[CFX_PS_MAXNL];
        int32_t dyi = cfx_ps_ifloor(dy + 0.5);
        float et = 0.0f;
        for (unsigned j = 0; j < ps->nl; ++j) {
            off[j] = cfx_ps_ifloor((double)r * (double)(j * ps->stride) + 0.5);
            int32_t k = off[j] - dyi;
            if (k > -1) k = -1;
            t[j] = ps->mon[(ps->w + (uint32_t)k) & mask];
            et += t[j] * t[j];
        }
        if (et >= cfx_ps_cfg.min_energy) {
            const int32_t S = (int32_t)ps->search, st = (int32_t)ps->stride;
            const float bias = cfx_ps_cfg.bias / (float)(S > 0 ? S : 1);
            float bs = cfx_ps_ncc(ps, t, et, off, dd0);
            for (int32_t dl = st; dl <= S; dl += st) {
                float s1 = cfx_ps_ncc(ps, t, et, off, dd0 + dl) - bias * (float)dl;
                if (s1 > bs) { bs = s1; best = dl; }
                float s2 = cfx_ps_ncc(ps, t, et, off, dd0 - dl) - bias * (float)dl;
                if (s2 > bs) { bs = s2; best = -dl; }
            }
            int32_t centre = best;
            for (int32_t dl = centre - st + 1; dl < centre + st; ++dl) {
                if (dl == centre || dl < -S || dl > S) continue;
                float s = cfx_ps_ncc(ps, t, et, off, dd0 + dl) - bias * (float)(dl < 0 ? -dl : dl);
                if (s > bs) { bs = s; best = dl; }
            }
            /* sub-sample position: parabola through the correlation at best - 1, best, best + 1 (without the bias) */
            if (best > -S && best < S) {
                float sm = cfx_ps_ncc(ps, t, et, off, dd0 + best - 1), s0 = cfx_ps_ncc(ps, t, et, off, dd0 + best);
                float sp = cfx_ps_ncc(ps, t, et, off, dd0 + best + 1);
                float den = sm - 2.0f * s0 + sp;
                if (den < -1.0e-6f) frac = cfx_clampf(0.5f * (sm - sp) / den, -0.5f, 0.5f);
            }
        }
    }
    double dn = (double)(dd0 + best) + (double)frac;
    if (dn < 2.0) dn = 2.0;
    if (dn > (double)(CFX_PS_BUF - 8u)) dn = (double)(CFX_PS_BUF - 8u);
    *dx = dn;
}

/* One frame. st: shift in semitones (clamped to +-12); the caller smooths it and makes it exactly 0 when neutral.
 * inr / outr are ignored for a mono instance. */
/* Core assumes inputs have already passed cfx_ps_clean(). */
static inline void cfx_ps_run_guarded(struct cfx_ps *ps, float inl, float inr, float st, float *outl, float *outr) {
    const uint32_t mask = CFX_PS_BUF - 1u, dmask = CFX_PS_DBUF - 1u;
    const unsigned nch = ps->nch;
    inr = nch > 1u ? inr : 0.0f;
    if (!cfx_isfinite(st)) st = 0.0f;
    const float stc = cfx_clampf(st, -cfx_ps_cfg.st_max, cfx_ps_cfg.st_max);
    const float r = cfx_semitones_to_ratio(stc);
    const uint32_t w = ps->w;
    const float ast = cfx_absf(st);
    if (!ps->engaged) {
        if (ast > cfx_ps_cfg.eng_on) { ps->engaged = 1; cfx_sm_set(&ps->fade, 1.0f); }
    } else if (ast < cfx_ps_cfg.eng_off) {
        ps->engaged = 0;
        /* Let the fade reduce the wet contribution first, then realign the
         * heads while their residual contribution is below 20 percent. */
        ps->release_realign = cfx_absf(ps->prev_st) < cfx_ps_cfg.eng_on;
        cfx_sm_set(&ps->fade, 0.0f);
    }
    const float g = cfx_sm_step(&ps->fade);
    const int live = ps->engaged || ps->release_realign || g != 0.0f;
    if ((w & (CFX_COEF_BLOCK - 1u)) == 0u) {
        /* the anti-alias cut-off follows max(ratio, 1) with a slew (about 7 ms), so a ratio jump does not kick the filters */
        const float tgt = r > 1.0f ? r : 1.0f;
        float cr = ps->cut_r + cfx_ps_cfg.cut_slew * (tgt - ps->cut_r);
        if (cfx_absf(tgt - cr) < 1.0e-4f) cr = tgt;
        if (cr != ps->cut_r) cfx_ps_cut_set(ps, cr);
    }
    if (ps->ph == 0u && ps->release_realign && g < 0.20f) {
        ps->da = ps->db = (double)ps->dm;
        ps->release_realign = 0;
    } else if (ps->ph == 0u) cfx_ps_reposition(ps, &ps->da, ps->db, r, live && !ps->release_realign);
    else if (ps->ph == ps->half) cfx_ps_reposition(ps, &ps->db, ps->da, r, live);

    float dl = ps->dry[0][(w - ps->dm) & dmask];
    float dr = nch > 1u ? ps->dry[1][(w - ps->dm) & dmask] : 0.0f;
    float ol = dl, orr = dr;
    if (live) {
        const float wa = cfx_ps_window((float)ps->ph * ps->inv_grain), wb = 1.0f - wa;
        const float ea = cfx_ps_edge(ps->da), eb = cfx_ps_edge(ps->db);
        const float xa = wa * ea, xb = wb * eb;
        const int32_t ia = cfx_ps_ifloor(ps->da), ib = cfx_ps_ifloor(ps->db);
        const float fa = (float)(ps->da - (double)ia), fb = (float)(ps->db - (double)ib);
        float xl = xa * cfx_ps_herm(ps->wet[0], mask, w, ia, fa) + xb * cfx_ps_herm(ps->wet[0], mask, w, ib, fb);
        ol = dl + g * (xl - dl);
        if (nch > 1u) {
            float xr = xa * cfx_ps_herm(ps->wet[1], mask, w, ia, fa) + xb * cfx_ps_herm(ps->wet[1], mask, w, ib, fb);
            orr = dr + g * (xr - dr);
        }
    }
    *outl = ol;
    if (nch > 1u) *outr = orr;

    /* heads move on: the delay drifts by 1 - ratio per sample */
    const double dd = 1.0 - (double)r;
    ps->da += dd;
    ps->db += dd;
    if (ps->da < 2.0) ps->da = 2.0;
    else if (ps->da > (double)(CFX_PS_BUF - 8u)) ps->da = (double)(CFX_PS_BUF - 8u);
    if (ps->db < 2.0) ps->db = 2.0;
    else if (ps->db > (double)(CFX_PS_BUF - 8u)) ps->db = (double)(CFX_PS_BUF - 8u);
    if (++ps->ph == ps->grain) ps->ph = 0u;

    /* put the new input into the lines */
    ps->dry[0][w & dmask] = inl;
    ps->wet[0][w & mask] = cfx_ps_aa(ps->bq[0], inl);
    float s = inl;
    if (nch > 1u) {
        ps->dry[1][w & dmask] = inr;
        ps->wet[1][w & mask] = cfx_ps_aa(ps->bq[1], inr);
        s = 0.5f * (inl + inr);
    }
    cfx_op_lp(&ps->lp1, ps->mon_a, s);
    cfx_op_lp(&ps->lp2, ps->mon_a, ps->lp1);
    /* below -200 dBFS the search sees silence: squares of smaller values would be denormal, which armhf computes slowly */
    ps->mon[w & mask] = cfx_absf(ps->lp2) < 1.0e-10f ? 0.0f : ps->lp2;
    ps->prev_st = st;
    ps->w = w + 1u;
}

static inline void cfx_ps_run(struct cfx_ps *ps, float inl, float inr, float st, float *outl, float *outr) {
    cfx_ps_run_guarded(ps, cfx_ps_clean(inl), cfx_ps_clean(inr), st, outl, outr);
}

/* Helper for the callers that smooth a semitone value: below 0.005 st with a zero target the value is exactly 0. */
static inline float cfx_ps_settle(struct cfx_sm *s) {
    float y = cfx_sm_step(s);
    if (s->t == 0.0f && cfx_absf(y) < 0.005f) {
        cfx_sm_snap(s);
        y = 0.0f;
    }
    return y;
}

#endif /* CFX_PITCHSHIFT_H */
