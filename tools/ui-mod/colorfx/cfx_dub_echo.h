/* DUB ECHO: DubEchoCore = the TapeEchoCore (cfx_tape.h) with three voicings, a pre-filter on the send, a post-filter on
 * the return and a high-frequency control for the repeats. Parameters, curves and choices: params/dub_echo.md.
 *
 * COLOR rides the send into the delay line, bipolar from the centre (codes 127 and 128 neutral = dry; the dry signal is
 * never touched): its distance from the centre is the send, its side tilts the repeats dark (left) or bright (right).
 * PARAM (alias TIME) is the delay length, 35 ms .. 950 ms on a musical curve; LEVEL is the input volume (it also drives
 * the saturator harder, as turning up a dub send does); FEEDBACK reaches controlled self-oscillation near the top; HOLD
 * freezes the loop; TYPE picks the character: clean digital, tape, or dark analog (BBD-like: two low-pass poles, heavier
 * high-cut, dirtier saturation, slower and deeper pitch bend). TONE is the high-frequency control (damping of the
 * repeats); X0 is the pre-filter and X1 the post-filter (centre = off, below = low-pass sweep, above = band-pass sweep);
 * X2 is the return level; X3 the stereo spread (centre = both channels the same time). Left and right are independent. */
#ifndef CFX_DUB_ECHO_H
#define CFX_DUB_ECHO_H

#include "cfx_tape.h"

/* ---- every tunable number of Dub Echo ---- */
static const float cfx_dub_time_xy[] = {0.00f, 0.035f, 0.25f, 0.120f, 0.50f, 0.375f, 0.75f, 0.600f, 1.00f, 0.950f}; /* PARAM / TIME -> seconds */
static const float cfx_dub_fb_xy[] = {0.00f, 0.00f, 0.50f, 0.50f, 0.80f, 0.82f, 0.90f, 0.98f, 1.00f, 1.10f};      /* FEEDBACK -> loop gain */
static const float cfx_dub_in_xy[] = {0.00f, 0.00f, 0.50f, 1.00f, 1.00f, 1.60f};                                  /* LEVEL -> input volume */
static const float cfx_dub_ret_xy[] = {0.00f, 0.00f, 0.25f, 0.25f, 0.50f, 1.00f, 1.00f, 1.80f};                   /* X2 -> return gain */
static const float cfx_dub_send_xy[] = {0.00f, 0.00f, 0.02f, 0.06f, 0.20f, 0.35f, 0.50f, 0.68f, 1.00f, 1.00f};   /* |colour| -> send */
#define CFX_DUB_CODE_LO 127
#define CFX_DUB_CODE_HI 128
#define CFX_DUB_TYPES 3u
struct cfx_dub_voice {
    float lp_hz, lp2_hz, hp_hz; /* loop low-pass poles and high-pass */
    float lim;                  /* saturator ceiling: lower = dirtier */
    float wow_ms, flut_ms;      /* modulation depth, peak */
    float tau_g, vmax;          /* time glide: time constant (s), speed limit */
};
static const struct cfx_dub_voice cfx_dub_voices[CFX_DUB_TYPES] = {
    /* digital */ {12000.0f, 20000.0f, 40.0f, 2.00f, 0.00f, 0.000f, 0.040f, 0.70f},
    /* tape    */ {5200.0f, 16000.0f, 80.0f, 1.15f, 0.18f, 0.040f, 0.110f, 0.45f},
    /* analog  */ {2800.0f, 4500.0f, 120.0f, 0.75f, 0.35f, 0.060f, 0.200f, 0.30f},
};
#define CFX_DUB_TILT_OCT 0.7f      /* COLOR side tilts the loop low-pass by 2^(0.7 colour) */
#define CFX_DUB_TONE_OCT 3.2f      /* TONE: loop low-pass times 2^(3.2 (tone - 0.5)) */
#define CFX_DUB_WOW_HZ 0.55f
#define CFX_DUB_FLUT_HZ 7.3f
#define CFX_DUB_SPREAD_OCT 0.8f
#define CFX_DUB_FLT_ENGAGE 0.15f   /* filter knob: engaged fully at |x - 0.5| * 2 = 0.15 */
#define CFX_DUB_FLT_LP_TOP 20000.0f
#define CFX_DUB_FLT_LP_BOT 250.0f
#define CFX_DUB_FLT_BP_LO 250.0f
#define CFX_DUB_FLT_BP_HI 4000.0f
#define CFX_DUB_FLT_Q 0.9f
#define CFX_DUB_TAU_V_RATIO 0.2f   /* glide speed lag = 0.2 tau_g */
#define CFX_DUB_TAU_SEND 0.030f
#define CFX_DUB_TAU_FB 0.050f
#define CFX_DUB_TAU_RET 0.030f
#define CFX_DUB_TAU_HOLD 0.040f
#define CFX_DUB_TAU_TONE 0.060f
#define CFX_DUB_TAU_FLT 0.030f

/* One dub filter: shared control state; per channel the SVF below. */
struct cfx_dub_knob {
    struct cfx_sm amt, fc, wl; /* engagement, cut-off Hz, low-pass (1) / band-pass (0) weight */
};
struct cfx_dub_echo {
    struct cfx_processor base;
    uint32_t mask;
    struct cfx_tape_q q;
    struct cfx_tape_st st[2];
    struct cfx_sm sm_send, sm_fb, sm_ret, sm_hold, sm_lp, sm_lp2, sm_hp, sm_lim, sm_wow, sm_flut, sm_in, sm_vmax, sm_taug;
    struct cfx_dub_knob pre, post;
    struct cfx_svf f_pre[2], f_post[2];
    float tau_g;      /* glide time constant the coefficients q.kg / q.av were last derived from (follows sm_taug) */
    float spread;
    float buf[2][CFX_TAPE_LONG_LEN];
};

static void cfx_dub_knob_apply(struct cfx_dub_knob *k, float x) {
    const float dp = x - 0.5f;
    const float t = cfx_minf(1.0f, cfx_absf(dp) * 2.0f);
    cfx_sm_set(&k->amt, cfx_smoothstep(t / CFX_DUB_FLT_ENGAGE));
    float fc;
    if (dp < 0.0f) fc = CFX_DUB_FLT_LP_TOP * cfx_powf(CFX_DUB_FLT_LP_BOT / CFX_DUB_FLT_LP_TOP, t);
    else fc = CFX_DUB_FLT_BP_LO * cfx_powf(CFX_DUB_FLT_BP_HI / CFX_DUB_FLT_BP_LO, t);
    cfx_sm_set(&k->fc, fc);
    cfx_sm_set(&k->wl, dp < 0.0f ? 1.0f : 0.0f);
}
static void cfx_dub_knob_step(struct cfx_dub_knob *k) {
    (void)cfx_sm_step(&k->amt);
    (void)cfx_sm_step(&k->fc);
    (void)cfx_sm_step(&k->wl);
}
static void cfx_dub_knob_snap(struct cfx_dub_knob *k) {
    cfx_sm_snap(&k->amt);
    cfx_sm_snap(&k->fc);
    cfx_sm_snap(&k->wl);
}
static void cfx_dub_knob_init(struct cfx_dub_knob *k, unsigned rate) {
    cfx_sm_init(&k->amt, 0.0f, CFX_DUB_TAU_FLT, rate);
    cfx_sm_init(&k->fc, 1000.0f, CFX_DUB_TAU_FLT, rate);
    cfx_sm_init(&k->wl, 1.0f, CFX_DUB_TAU_FLT, rate);
}
static inline float cfx_dub_knob_run(const struct cfx_dub_knob *k, struct cfx_svf *s, float x) {
    float lp, bp, hp;
    cfx_svf_run(s, x, &lp, &bp, &hp);
    const float f = k->wl.y * lp + (1.0f - k->wl.y) * (s->k * bp);
    return x + k->amt.y * (f - x);
}

static void cfx_dub_apply(struct cfx_dub_echo *e) {
    struct cfx_processor *p = &e->base;
    const unsigned rate = p->rate;
    const float b = cfx_bipolar(p->param[CFX_P_COLOR], CFX_DUB_CODE_LO, CFX_DUB_CODE_HI);
    const float n = cfx_absf(b);
    const float hold = p->param[CFX_P_HOLD] >= 0.5f ? 1.0f : 0.0f;
    unsigned ty = (unsigned)(p->param[CFX_P_TYPE] * (float)(CFX_DUB_TYPES - 1u) + 0.5f);
    if (ty >= CFX_DUB_TYPES) ty = CFX_DUB_TYPES - 1u;
    const struct cfx_dub_voice *v = &cfx_dub_voices[ty];
    const float tone = cfx_exp2f(CFX_DUB_TONE_OCT * (p->param[CFX_P_TONE] - 0.5f));
    const float tilt = cfx_exp2f(CFX_DUB_TILT_OCT * b);
    const float nyq = 0.45f * (float)rate;
    cfx_sm_set(&e->sm_send, cfx_pwl(cfx_dub_send_xy, 5u, n));
    cfx_sm_set(&e->sm_in, cfx_pwl(cfx_dub_in_xy, 3u, p->param[CFX_P_LEVEL]));
    cfx_sm_set(&e->sm_fb, cfx_pwl(cfx_dub_fb_xy, 5u, p->param[CFX_P_FEEDBACK]));
    cfx_sm_set(&e->sm_ret, cfx_pwl(cfx_dub_ret_xy, 4u, p->param[CFX_P_X2]));
    cfx_sm_set(&e->sm_hold, hold);
    cfx_sm_set(&e->sm_lp, cfx_minf(v->lp_hz * tone * tilt, nyq));
    cfx_sm_set(&e->sm_lp2, cfx_minf(v->lp2_hz * tone * tilt, nyq));
    cfx_sm_set(&e->sm_hp, v->hp_hz);
    cfx_sm_set(&e->sm_lim, v->lim);
    cfx_sm_set(&e->sm_wow, v->wow_ms);
    cfx_sm_set(&e->sm_flut, v->flut_ms);
    cfx_sm_set(&e->sm_vmax, v->vmax);
    cfx_sm_set(&e->sm_taug, v->tau_g); /* the glide time constant moves like every other voice value; kg and av follow it on the lattice */
    cfx_dub_knob_apply(&e->pre, p->param[CFX_P_X0]);
    cfx_dub_knob_apply(&e->post, p->param[CFX_P_X1]);
    float t = cfx_pwl(cfx_dub_time_xy, 5u, p->param[CFX_P_TIME]) * (float)rate;
    if (hold >= 0.5f) t = cfx_roundf(t);
    e->spread = cfx_exp2f(CFX_DUB_SPREAD_OCT * (p->param[CFX_P_X3] - 0.5f));
    e->st[0].dt = (double)cfx_clampf(t, 8.0f, e->q.dmax);
    float tr = hold >= 0.5f ? cfx_roundf(t * e->spread) : t * e->spread;
    e->st[1].dt = (double)cfx_clampf(tr, 8.0f, e->q.dmax);
}

/* Glide constants from the (smoothed) time constant: kg = 1 / (tau rate), the speed lag av = tau * CFX_DUB_TAU_V_RATIO. */
static void cfx_dub_glide(struct cfx_dub_echo *e, float tau) {
    const unsigned rate = e->base.rate;
    e->tau_g = tau;
    e->q.kg = 1.0f / (tau * (float)rate);
    e->q.av = cfx_sm_coef(tau * CFX_DUB_TAU_V_RATIO, rate);
}

static void cfx_dub_refresh(struct cfx_dub_echo *e) {
    const unsigned rate = e->base.rate;
    struct cfx_tape_q *q = &e->q;
    if (e->sm_taug.y != e->tau_g) cfx_dub_glide(e, e->sm_taug.y);
    q->a_hp = cfx_op_coef(e->sm_hp.y, rate);
    q->a_lp = cfx_op_coef(e->sm_lp.y, rate);
    q->a_lp2 = cfx_op_coef(e->sm_lp2.y, rate);
    q->lim = e->sm_lim.y;
    q->lim_inv = 1.0f / e->sm_lim.y;
    q->wow = e->sm_wow.y * 0.001f * (float)rate;
    q->flut = e->sm_flut.y * 0.001f * (float)rate;
    q->vmax = e->sm_vmax.y;
    for (unsigned ch = 0; ch < 2u; ++ch) {
        cfx_svf_set(&e->f_pre[ch], e->pre.fc.y, CFX_DUB_FLT_Q, rate);
        cfx_svf_set(&e->f_post[ch], e->post.fc.y, CFX_DUB_FLT_Q, rate);
    }
}

static void cfx_dub_clear(struct cfx_dub_echo *e) {
    memset(e->buf[0], 0, ((size_t)e->mask + 1u) * sizeof(float));
    memset(e->buf[1], 0, ((size_t)e->mask + 1u) * sizeof(float));
    for (unsigned ch = 0; ch < 2u; ++ch) {
        double dt = e->st[ch].dt;
        cfx_tape_st_clear(&e->st[ch]);
        e->st[ch].dt = dt;
        e->st[ch].d = dt;
        cfx_svf_clear(&e->f_pre[ch]);
        cfx_svf_clear(&e->f_post[ch]);
    }
}

static void cfx_dub_fresh(struct cfx_dub_echo *e) {
    cfx_dub_apply(e);
    cfx_sm_snap(&e->sm_send);
    cfx_sm_snap(&e->sm_fb);
    cfx_sm_snap(&e->sm_ret);
    cfx_sm_snap(&e->sm_hold);
    cfx_sm_snap(&e->sm_lp);
    cfx_sm_snap(&e->sm_lp2);
    cfx_sm_snap(&e->sm_hp);
    cfx_sm_snap(&e->sm_lim);
    cfx_sm_snap(&e->sm_wow);
    cfx_sm_snap(&e->sm_flut);
    cfx_sm_snap(&e->sm_in);
    cfx_sm_snap(&e->sm_vmax);
    cfx_sm_snap(&e->sm_taug);
    cfx_dub_glide(e, e->sm_taug.y);
    cfx_dub_knob_snap(&e->pre);
    cfx_dub_knob_snap(&e->post);
    for (unsigned ch = 0; ch < 2u; ++ch) e->st[ch].d = e->st[ch].dt;
}

static int cfx_dub_echo_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_dub_echo *e = (struct cfx_dub_echo *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    e->mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    memset(&e->q, 0, sizeof e->q);
    e->q.dmax = (float)(e->mask - 4u);
    e->q.wow_inc = CFX_DUB_WOW_HZ / (float)rate;
    e->q.flut_inc = CFX_DUB_FLUT_HZ / (float)rate;
    e->q.glide = 1;
    cfx_sm_init(&e->sm_send, 0.0f, CFX_DUB_TAU_SEND, rate);
    cfx_sm_init(&e->sm_in, 1.0f, CFX_DUB_TAU_SEND, rate);
    cfx_sm_init(&e->sm_fb, 0.0f, CFX_DUB_TAU_FB, rate);
    cfx_sm_init(&e->sm_ret, 1.0f, CFX_DUB_TAU_RET, rate);
    cfx_sm_init(&e->sm_hold, 0.0f, CFX_DUB_TAU_HOLD, rate);
    cfx_sm_init(&e->sm_lp, 5000.0f, CFX_DUB_TAU_TONE, rate);
    cfx_sm_init(&e->sm_lp2, 16000.0f, CFX_DUB_TAU_TONE, rate);
    cfx_sm_init(&e->sm_hp, 80.0f, CFX_DUB_TAU_TONE, rate);
    cfx_sm_init(&e->sm_lim, 1.15f, CFX_DUB_TAU_TONE, rate);
    cfx_sm_init(&e->sm_wow, 0.0f, CFX_DUB_TAU_TONE, rate);
    cfx_sm_init(&e->sm_flut, 0.0f, CFX_DUB_TAU_TONE, rate);
    cfx_sm_init(&e->sm_vmax, 0.45f, CFX_DUB_TAU_TONE, rate);
    cfx_sm_init(&e->sm_taug, 0.110f, CFX_DUB_TAU_TONE, rate);
    cfx_dub_knob_init(&e->pre, rate);
    cfx_dub_knob_init(&e->post, rate);
    cfx_dub_apply(e);
    cfx_dub_clear(e);
    cfx_dub_fresh(e);
    return 0;
}

static void cfx_dub_echo_reset(struct cfx_processor *p) {
    struct cfx_dub_echo *e = (struct cfx_dub_echo *)p;
    cfx_base_reset(p);
    if (!p->rate) return;
    cfx_dub_apply(e);
    cfx_dub_clear(e);
}

static void cfx_dub_echo_set_parameter(struct cfx_processor *p, int id, float v) {
    if (!cfx_base_set(p, id, v)) return;
    /* PARAM and TIME are one 8-bit control: both hold the canonical value of its code */
    if (id == CFX_P_TIME) p->param[CFX_P_PARAM] = cfx_param_canon(p->param[CFX_P_TIME]);
    if (id == CFX_P_PARAM || id == CFX_P_TIME) p->param[CFX_P_TIME] = p->param[CFX_P_PARAM];
    if (p->rate) cfx_dub_apply((struct cfx_dub_echo *)p);
}

static void cfx_dub_echo_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    struct cfx_dub_echo *e = (struct cfx_dub_echo *)p;
    if (!p->rate) {
        cfx_copy_through(p, in, out, frames);
        p->tick += frames;
        return;
    }
    if (!frames) return;
    if (cfx_base_take_fresh(p)) cfx_dub_fresh(e);
    struct cfx_tape_q *q = &e->q;
    const unsigned chans = p->channels;
    for (unsigned i = 0; i < frames; ++i) {
        const float send = cfx_sm_step(&e->sm_send) * cfx_sm_step(&e->sm_in) * cfx_first_ms(p->tick + i, p->rate);
        const float ret = cfx_sm_step(&e->sm_ret);
        q->g = cfx_sm_step(&e->sm_fb);
        q->hold = cfx_sm_step(&e->sm_hold);
        (void)cfx_sm_step(&e->sm_lp);
        (void)cfx_sm_step(&e->sm_lp2);
        (void)cfx_sm_step(&e->sm_hp);
        (void)cfx_sm_step(&e->sm_lim);
        (void)cfx_sm_step(&e->sm_wow);
        (void)cfx_sm_step(&e->sm_flut);
        (void)cfx_sm_step(&e->sm_vmax);
        (void)cfx_sm_step(&e->sm_taug);
        cfx_dub_knob_step(&e->pre);
        cfx_dub_knob_step(&e->post);
        if (((p->tick + i) & (CFX_COEF_BLOCK - 1u)) == 0u) cfx_dub_refresh(e);
        for (unsigned ch = 0; ch < chans; ++ch) {
            const float x = cfx_tape_in(in[ch][i]);
            const float xs = cfx_dub_knob_run(&e->pre, &e->f_pre[ch], cfx_tape_send_in(x));
            const float wet = cfx_tape_run(&e->st[ch], e->buf[ch], e->mask, q, send * xs);
            out[ch][i] = x + ret * cfx_dub_knob_run(&e->post, &e->f_post[ch], wet);
        }
    }
    p->tick += frames;
}

static unsigned cfx_dub_echo_latency(const struct cfx_processor *p) {
    (void)p;
    return 0u;
}
static const struct cfx_vtbl cfx_dub_echo_vtbl = {CFX_DUB_ECHO, "dub_echo", sizeof(struct cfx_dub_echo), cfx_dub_echo_prepare,
                                              cfx_dub_echo_reset, cfx_dub_echo_set_parameter, cfx_dub_echo_process,
                                              cfx_dub_echo_latency};

static inline struct cfx_processor *cfx_dub_echo_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_dub_echo)) return NULL;
    struct cfx_dub_echo *e = (struct cfx_dub_echo *)mem;
    cfx_base_attach(&e->base, &cfx_dub_echo_vtbl);
    return &e->base;
}

#endif /* CFX_DUB_ECHO_H */
