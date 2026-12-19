/* Filter: the DJ-mixer Color FX filter. Bipolar COLOR: left of the neutral band a resonant 24 dB/oct low-pass whose cutoff
 * falls from open to low, right of it a resonant 24 dB/oct high-pass whose cutoff rises. PARAM is the resonance.
 * Curves, ranges and the reasoning are in params/filter.md.
 *
 * Structure per channel: LP (two TPT state-variable stages) -> HP (two stages) -> wet limiter -> crossfade with the dry input.
 * Both paths run all the time ("warm"), so moving the knob through the centre hands over without a click: the inactive path
 * simply sits at its open position (LP at 20 kHz, HP at 20 Hz). The wet signal is crossfaded in over the first few codes
 * beside the neutral band; inside the band the mix is exactly 0 and the output is the dry input, bit for bit.
 *
 * Cutoffs move in the log-frequency domain: the target (octaves above 20 Hz) goes through a per-sample one-pole smoother and
 * the filter coefficients follow it sample by sample (refreshed only while it still moves), so a fast knob move leaves no
 * steps and the result does not depend on the host block size.
 *
 * Shared helpers (prefix cfx_flt_) are also used by Crush. */
#ifndef CFX_FILTER_H
#define CFX_FILTER_H

#include "cfx_prim.h"

/* ---- every tunable number ---- */
/* Cutoff conversion tables: knob distance u (0 = edge of the neutral band, 1 = end stop) to octaves above 20 Hz (o = log2(f / 20)).
 * Low-pass: 20 kHz, 14 kHz, 5 kHz, 1.8 kHz, 650 Hz, 200 Hz, 60 Hz. High-pass: 20 Hz, 60 Hz, 200 Hz, 700 Hz, 2 kHz, 6 kHz. */
static const float cfx_flt_lp_tab[] = {0.00f, 9.966f, 0.06f, 9.451f, 0.25f, 7.966f, 0.45f, 6.492f, 0.65f, 5.025f, 0.85f, 3.322f, 1.00f, 1.585f};
static const float cfx_flt_hp_tab[] = {0.00f, 0.000f, 0.15f, 1.585f, 0.35f, 3.322f, 0.55f, 5.129f, 0.75f, 6.644f, 1.00f, 8.229f};
#define CFX_FLT_LP_N 7u
#define CFX_FLT_HP_N 6u
/* Resonance: PARAM to the Q of the second stage (1.307 = the flat 4th-order Butterworth stage). */
static const float cfx_flt_q_tab[] = {0.00f, 1.307f, 0.25f, 1.600f, 0.50f, 2.200f, 0.75f, 4.000f, 1.00f, 9.000f};
#define CFX_FLT_Q_N 5u
#define CFX_FLT_Q_BUTTER 1.307f   /* second stage of a 4th-order Butterworth */
#define CFX_FLT_Q1_BASE 0.541f    /* first stage of a 4th-order Butterworth */
#define CFX_FLT_Q1_RISE 0.35f     /* the first stage widens the peak a little as resonance rises */
#define CFX_FLT_O_TOP 9.966f      /* open low-pass: 20 kHz */
#define CFX_FLT_OCT_BASE_HZ 20.0f
#define CFX_FLT_MAX_FC 0.45f      /* cutoff never above this share of the sample rate */
#define CFX_FLT_BAND_LO 127       /* neutral band: codes 127 and 128 */
#define CFX_FLT_BAND_HI 128
#define CFX_FLT_MIX_U 0.06f       /* the wet signal is fully in at this knob distance */
#define CFX_FLT_TAU_CUT 0.018f    /* seconds, cutoff (octave domain) */
#define CFX_FLT_TAU_RES 0.020f
#define CFX_FLT_TAU_MIX 0.006f
#define CFX_FLT_BASS_FLOOR 0.45f  /* resonance share left at the lowest cutoffs (bass stays under control) */
#define CFX_FLT_BASS_OCT 3.9f     /* ... rising to the full share at 300 Hz */
#define CFX_FLT_COMP 0.06f        /* wet gain 1 / (1 + COMP * resonance excess) */
#define CFX_FLT_ST_KNEE 2.0f      /* soft limiter on the resonant stage's integrator states */
#define CFX_FLT_ST_CEIL 4.0f
#define CFX_FLT_OUT_KNEE 1.0f     /* soft limiter on the wet output */
#define CFX_FLT_OUT_CEIL 2.0f
#define CFX_FLT_IN_CLAMP 16.0f    /* absurd inputs are clamped before they enter the recursive part */

/* ---- shared helpers ---- */
/* Soft limiter: identity up to the knee, then tanh-shaped towards the ceiling; odd, continuous, slope 1 at the knee. */
static inline float cfx_flt_lim(float x, float knee, float ceiling) {
    float a = cfx_absf(x);
    if (a <= knee) return x;
    float y = knee + (ceiling - knee) * cfx_tanhf((a - knee) / (ceiling - knee));
    return x < 0.0f ? -y : y;
}

struct cfx_flt_co { float a1, a2, a3, k; };
struct cfx_flt_st { float ic1, ic2; };

static inline void cfx_flt_co_set(struct cfx_flt_co *c, float g, float q) {
    float k = 1.0f / q;
    c->k = k;
    c->a1 = 1.0f / (1.0f + g * (g + k));
    c->a2 = g * c->a1;
    c->a3 = g * c->a2;
}
/* One TPT SVF step. Returns the low-pass (hp == NULL) or the high-pass output. lim: limit the integrator states. */
static inline float cfx_flt_run(const struct cfx_flt_co *c, struct cfx_flt_st *s, float x, int high, int lim) {
    float v3 = x - s->ic2;
    float v1 = c->a1 * s->ic1 + c->a2 * v3;
    float v2 = s->ic2 + c->a2 * s->ic1 + c->a3 * v3;
    float n1 = 2.0f * v1 - s->ic1;
    float n2 = 2.0f * v2 - s->ic2;
    if (lim) {
        n1 = cfx_flt_lim(n1, CFX_FLT_ST_KNEE, CFX_FLT_ST_CEIL);
        n2 = cfx_flt_lim(n2, CFX_FLT_ST_KNEE, CFX_FLT_ST_CEIL);
    }
    s->ic1 = cfx_flush(n1);
    s->ic2 = cfx_flush(n2);
    return high ? x - c->k * v1 - v2 : v2;
}
/* Octaves above 20 Hz to the g of the TPT filter, with the cutoff clamped below CFX_FLT_MAX_FC * rate. */
static inline float cfx_flt_g(float oct, unsigned rate) {
    float fc = CFX_FLT_OCT_BASE_HZ * cfx_exp2f(oct);
    float top = CFX_FLT_MAX_FC * (float)rate;
    if (fc > top) fc = top;
    return cfx_tan_pi(fc / (float)rate);
}

/* ---- the effect ---- */
struct cfx_filter {
    struct cfx_processor base;
    struct cfx_sm o_lp, o_hp, res, mix; /* octave targets, resonance control, wet share */
    struct cfx_flt_co lp1, lp2, hp1, hp2;
    float gc;                           /* wet gain compensation */
    float last_olp, last_ohp, last_res; /* the values the coefficients were built for */
    unsigned coef_ok;
    struct cfx_flt_st st[2][4];         /* per channel: lp1, lp2, hp1, hp2 */
};

static void cfx_filter_retarget(struct cfx_filter *f) {
    int code = cfx_ctl8(f->base.param[CFX_P_COLOR]);
    float b = cfx_bipolar8(code, CFX_FLT_BAND_LO, CFX_FLT_BAND_HI);
    float olp = CFX_FLT_O_TOP, ohp = 0.0f, u = cfx_absf(b);
    if (b < 0.0f) olp = cfx_pwl(cfx_flt_lp_tab, CFX_FLT_LP_N, u);
    else if (b > 0.0f) ohp = cfx_pwl(cfx_flt_hp_tab, CFX_FLT_HP_N, u);
    cfx_sm_set(&f->o_lp, olp);
    cfx_sm_set(&f->o_hp, ohp);
    cfx_sm_set(&f->mix, cfx_smoothstep(u * (1.0f / CFX_FLT_MIX_U)));
    cfx_sm_set(&f->res, f->base.param[CFX_P_PARAM]);
    /* While the wet share is still 0 the resonance is inaudible, so it takes its value at once: the first move out of the
     * neutral band then does not depend on where PARAM happened to be before (reset, rate change, history). */
    if (f->mix.y == 0.0f) cfx_sm_snap(&f->res);
}
static void cfx_filter_clear(struct cfx_filter *f) {
    memset(f->st, 0, sizeof f->st);
    f->coef_ok = 0u;
}
static void cfx_filter_snap(struct cfx_filter *f) {
    cfx_filter_retarget(f);
    cfx_sm_snap(&f->o_lp);
    cfx_sm_snap(&f->o_hp);
    cfx_sm_snap(&f->mix);
    cfx_sm_snap(&f->res);
}
static int cfx_filter_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_filter *f = (struct cfx_filter *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    cfx_sm_init(&f->o_lp, CFX_FLT_O_TOP, CFX_FLT_TAU_CUT, rate);
    cfx_sm_init(&f->o_hp, 0.0f, CFX_FLT_TAU_CUT, rate);
    cfx_sm_init(&f->res, 0.5f, CFX_FLT_TAU_RES, rate);
    cfx_sm_init(&f->mix, 0.0f, CFX_FLT_TAU_MIX, rate);
    cfx_filter_clear(f);
    cfx_filter_retarget(f);
    return 0;
}
static void cfx_filter_reset(struct cfx_processor *p) {
    struct cfx_filter *f = (struct cfx_filter *)p;
    cfx_base_reset(p);
    if (p->rate) cfx_filter_clear(f);
}
static void cfx_filter_set_parameter(struct cfx_processor *p, int id, float v) {
    if (!cfx_base_set(p, id, v)) return;
    if (p->rate && (id == CFX_P_COLOR || id == CFX_P_PARAM)) cfx_filter_retarget((struct cfx_filter *)p);
}

/* Builds the four coefficient sets for the current smoothed octaves and resonance. */
static void cfx_filter_coefs(struct cfx_filter *f, float olp, float ohp, float res) {
    unsigned rate = f->base.rate;
    float q2 = cfx_pwl(cfx_flt_q_tab, CFX_FLT_Q_N, res);
    float excess = q2 - CFX_FLT_Q_BUTTER;
    /* The resonance is for the side that is working: the open path stays Butterworth, and the bass end gets less of it. */
    float act_lp = 1.0f - cfx_smoothstep((olp - 8.6f) * 1.0f);
    float act_hp = cfx_smoothstep((ohp - 0.3f) * (1.0f / 1.2f));
    float s_lp = CFX_FLT_BASS_FLOOR + (1.0f - CFX_FLT_BASS_FLOOR) * cfx_clampf(olp * (1.0f / CFX_FLT_BASS_OCT), 0.0f, 1.0f);
    float s_hp = CFX_FLT_BASS_FLOOR + (1.0f - CFX_FLT_BASS_FLOOR) * cfx_clampf(ohp * (1.0f / CFX_FLT_BASS_OCT), 0.0f, 1.0f);
    float e_lp = excess * act_lp * s_lp, e_hp = excess * act_hp * s_hp;
    float g_lp = cfx_flt_g(olp, rate), g_hp = cfx_flt_g(ohp, rate);
    float q1_lp = CFX_FLT_Q1_BASE + CFX_FLT_Q1_RISE * res * act_lp, q1_hp = CFX_FLT_Q1_BASE + CFX_FLT_Q1_RISE * res * act_hp;
    cfx_flt_co_set(&f->lp1, g_lp, q1_lp);
    cfx_flt_co_set(&f->lp2, g_lp, CFX_FLT_Q_BUTTER + e_lp);
    cfx_flt_co_set(&f->hp1, g_hp, q1_hp);
    cfx_flt_co_set(&f->hp2, g_hp, CFX_FLT_Q_BUTTER + e_hp);
    f->gc = 1.0f / (1.0f + CFX_FLT_COMP * cfx_maxf(e_lp, e_hp));
    f->last_olp = olp;
    f->last_ohp = ohp;
    f->last_res = res;
    f->coef_ok = 1u;
}

static void cfx_filter_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    if (frames == 0u) return; /* an empty call touches nothing (buffers may be NULL) */
    struct cfx_filter *f = (struct cfx_filter *)p;
    if (!p->rate) {
        cfx_copy_through(p, in, out, frames);
        return;
    }
    if (cfx_base_take_fresh(p)) cfx_filter_snap(f);
    unsigned chans = p->channels;
    for (unsigned i = 0; i < frames; ++i) {
        float olp = cfx_sm_step(&f->o_lp), ohp = cfx_sm_step(&f->o_hp), res = cfx_sm_step(&f->res), m = cfx_sm_step(&f->mix);
        if (!f->coef_ok || olp != f->last_olp || ohp != f->last_ohp || res != f->last_res) cfx_filter_coefs(f, olp, ohp, res);
        for (unsigned ch = 0; ch < chans; ++ch) {
            float x = cfx_in_guard(in[ch][i]); /* the one place the input is read: dry, neutral and wet all use the guarded value */
            float xf = cfx_clampf(x, -CFX_FLT_IN_CLAMP, CFX_FLT_IN_CLAMP);
            struct cfx_flt_st *s = f->st[ch];
            float y = cfx_flt_run(&f->lp1, &s[0], xf, 0, 0);
            y = cfx_flt_run(&f->lp2, &s[1], y, 0, 1);
            y = cfx_flt_run(&f->hp1, &s[2], y, 1, 0);
            y = cfx_flt_run(&f->hp2, &s[3], y, 1, 1);
            float wet = cfx_flt_lim(y * f->gc, CFX_FLT_OUT_KNEE, CFX_FLT_OUT_CEIL);
            out[ch][i] = m == 0.0f ? x : xf + m * (wet - xf);
        }
    }
    p->tick += frames;
}
static unsigned cfx_filter_latency(const struct cfx_processor *p) {
    (void)p;
    return 0u;
}
static const struct cfx_vtbl cfx_filter_vtbl = {CFX_FILTER, "filter", sizeof(struct cfx_filter), cfx_filter_prepare, cfx_filter_reset,
                                          cfx_filter_set_parameter, cfx_filter_process, cfx_filter_latency};

static inline struct cfx_processor *cfx_filter_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_filter)) return NULL;
    struct cfx_filter *e = (struct cfx_filter *)mem;
    cfx_base_attach(&e->base, &cfx_filter_vtbl);
    return &e->base;
}

#endif /* CFX_FILTER_H */
