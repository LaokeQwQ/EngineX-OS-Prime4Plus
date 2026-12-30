/* ECHO: a stereo tape echo on the shared TapeEchoCore (cfx_tape.h). Parameters, curves and choices: params/echo.md.
 *
 * COLOR is the send: bipolar from the centre (codes 127 and 128 are neutral = dry, no wet at all). Away from the centre the
 * send into the delay line rises smoothly; the left half is a dark, warm, long tape (low loop cut-offs), the right half a
 * bright, thinner, slightly more regenerative echo. The dry signal is never touched. Returning COLOR to the centre stops
 * feeding the line only: the repeats ring out and decay naturally (the return stays open), then the output is dry again.
 * PARAM (alias TIME) is the delay time, 60 ms .. 950 ms; FEEDBACK, HOLD, LEVEL (return gain) and X0 / X1 are direct ids.
 * Left and right are independent cores (no cross-feed), so an impulse on one channel never reaches the other. */
#ifndef CFX_ECHO_H
#define CFX_ECHO_H

#include "cfx_tape.h"

/* ---- every tunable number of Echo ---- */
static const float cfx_echo_time_xy[] = {0.00f, 0.060f, 0.25f, 0.190f, 0.50f, 0.375f, 0.75f, 0.620f, 1.00f, 0.950f}; /* PARAM / TIME -> seconds */
static const float cfx_echo_fb_xy[] = {0.00f, 0.00f, 0.50f, 0.50f, 0.85f, 0.92f, 1.00f, 1.04f};                   /* FEEDBACK -> loop gain */
static const float cfx_echo_level_xy[] = {0.00f, 0.00f, 0.25f, 0.25f, 0.50f, 1.00f, 1.00f, 1.80f};               /* LEVEL -> return gain */
static const float cfx_echo_send_xy[] = {0.00f, 0.00f, 0.02f, 0.06f, 0.20f, 0.32f, 0.50f, 0.62f, 1.00f, 0.95f};  /* |colour| -> send gain */
#define CFX_ECHO_CODE_LO 127
#define CFX_ECHO_CODE_HI 128
#define CFX_ECHO_FB_COLOR 0.10f     /* extra loop gain at full colour (right half only) */
#define CFX_ECHO_LP_HZ 5000.0f      /* loop low-pass at the centre; times 2^(colour) (2.5 kHz left .. 10 kHz right) */
#define CFX_ECHO_HP_HZ 90.0f        /* loop high-pass at the centre; times 2^(1.6 colour) (30 Hz .. 273 Hz) */
#define CFX_ECHO_LIM 1.2f           /* loop saturator ceiling */
#define CFX_ECHO_WOW_MS 0.45f       /* wow depth at X1 = 1 (peak, ms); flutter is 1/7.5 of it */
#define CFX_ECHO_WOW_HZ 0.6f
#define CFX_ECHO_FLUT_HZ 6.8f
#define CFX_ECHO_SPREAD_OCT 0.8f    /* X0: right-channel time factor 2^(0.8 (x - 0.5)) */
#define CFX_ECHO_TAU_G 0.090f       /* glide: time constant of the delay approach, lag of its speed, speed limit */
#define CFX_ECHO_TAU_V 0.016f
#define CFX_ECHO_VMAX 0.45f
#define CFX_ECHO_TAU_SEND 0.030f
#define CFX_ECHO_TAU_FB 0.050f
#define CFX_ECHO_TAU_RET 0.030f
#define CFX_ECHO_TAU_HOLD 0.040f
#define CFX_ECHO_TAU_TONE 0.060f

struct cfx_echo {
    struct cfx_processor base;
    uint32_t mask;
    struct cfx_tape_q q;
    struct cfx_tape_st st[2];
    struct cfx_sm sm_send, sm_fb, sm_ret, sm_hold, sm_lp, sm_hp, sm_wow;
    float t_samples;   /* left delay target, samples, before the spread */
    float spread;      /* right / left time factor */
    float buf[2][CFX_TAPE_LONG_LEN];
};

static void cfx_echo_apply(struct cfx_echo *e) {
    struct cfx_processor *p = &e->base;
    const unsigned rate = p->rate;
    const float b = cfx_bipolar(p->param[CFX_P_COLOR], CFX_ECHO_CODE_LO, CFX_ECHO_CODE_HI);
    const float n = cfx_absf(b);
    const float hold = p->param[CFX_P_HOLD] >= 0.5f ? 1.0f : 0.0f;
    cfx_sm_set(&e->sm_send, cfx_pwl(cfx_echo_send_xy, 5u, n));
    float fb = cfx_pwl(cfx_echo_fb_xy, 4u, p->param[CFX_P_FEEDBACK]);
    if (b > 0.0f) fb += CFX_ECHO_FB_COLOR * b;
    cfx_sm_set(&e->sm_fb, fb);
    cfx_sm_set(&e->sm_ret, cfx_pwl(cfx_echo_level_xy, 4u, p->param[CFX_P_LEVEL]));
    cfx_sm_set(&e->sm_hold, hold);
    cfx_sm_set(&e->sm_lp, cfx_minf(CFX_ECHO_LP_HZ * cfx_exp2f(b), 0.45f * (float)rate));
    cfx_sm_set(&e->sm_hp, CFX_ECHO_HP_HZ * cfx_exp2f(1.6f * b));
    cfx_sm_set(&e->sm_wow, cfx_maxf(0.0f, (p->param[CFX_P_X1] - 0.5f) * 2.0f));
    float t = cfx_pwl(cfx_echo_time_xy, 5u, p->param[CFX_P_TIME]) * (float)rate;
    if (hold >= 0.5f) t = cfx_roundf(t); /* a frozen loop is an integer delay: no interpolation loss, no decay over minutes */
    e->t_samples = t;
    e->spread = cfx_exp2f(CFX_ECHO_SPREAD_OCT * (p->param[CFX_P_X0] - 0.5f));
    e->st[0].dt = (double)cfx_clampf(t, 8.0f, e->q.dmax);
    float tr = hold >= 0.5f ? cfx_roundf(t * e->spread) : t * e->spread;
    e->st[1].dt = (double)cfx_clampf(tr, 8.0f, e->q.dmax);
}

static void cfx_echo_refresh(struct cfx_echo *e) {
    const unsigned rate = e->base.rate;
    struct cfx_tape_q *q = &e->q;
    q->a_hp = cfx_op_coef(e->sm_hp.y, rate);
    q->a_lp = cfx_op_coef(e->sm_lp.y, rate);
    q->wow = e->sm_wow.y * CFX_ECHO_WOW_MS * 0.001f * (float)rate;
    q->flut = q->wow * (1.0f / 7.5f);
}

static void cfx_echo_clear(struct cfx_echo *e) {
    memset(e->buf[0], 0, ((size_t)e->mask + 1u) * sizeof(float));
    memset(e->buf[1], 0, ((size_t)e->mask + 1u) * sizeof(float));
    for (unsigned ch = 0; ch < 2u; ++ch) {
        double dt = e->st[ch].dt;
        cfx_tape_st_clear(&e->st[ch]);
        e->st[ch].dt = dt;
        e->st[ch].d = dt;
    }
}

static void cfx_echo_fresh(struct cfx_echo *e) {
    cfx_echo_apply(e);
    cfx_sm_snap(&e->sm_send);
    cfx_sm_snap(&e->sm_fb);
    cfx_sm_snap(&e->sm_ret);
    cfx_sm_snap(&e->sm_hold);
    cfx_sm_snap(&e->sm_lp);
    cfx_sm_snap(&e->sm_hp);
    cfx_sm_snap(&e->sm_wow);
    for (unsigned ch = 0; ch < 2u; ++ch) e->st[ch].d = e->st[ch].dt;
}

static int cfx_echo_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_echo *e = (struct cfx_echo *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    e->mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    memset(&e->q, 0, sizeof e->q);
    e->q.dmax = (float)(e->mask - 4u);
    e->q.lim = CFX_ECHO_LIM;
    e->q.lim_inv = 1.0f / CFX_ECHO_LIM;
    e->q.a_lp2 = 1.0f;
    e->q.wow_inc = CFX_ECHO_WOW_HZ / (float)rate;
    e->q.flut_inc = CFX_ECHO_FLUT_HZ / (float)rate;
    cfx_tape_set_glide(&e->q, CFX_ECHO_TAU_G, CFX_ECHO_TAU_V, CFX_ECHO_VMAX, rate);
    cfx_sm_init(&e->sm_send, 0.0f, CFX_ECHO_TAU_SEND, rate);
    cfx_sm_init(&e->sm_fb, 0.0f, CFX_ECHO_TAU_FB, rate);
    cfx_sm_init(&e->sm_ret, 1.0f, CFX_ECHO_TAU_RET, rate);
    cfx_sm_init(&e->sm_hold, 0.0f, CFX_ECHO_TAU_HOLD, rate);
    cfx_sm_init(&e->sm_lp, 5000.0f, CFX_ECHO_TAU_TONE, rate);
    cfx_sm_init(&e->sm_hp, 90.0f, CFX_ECHO_TAU_TONE, rate);
    cfx_sm_init(&e->sm_wow, 0.0f, CFX_ECHO_TAU_TONE, rate);
    cfx_echo_apply(e);
    cfx_echo_clear(e);
    cfx_echo_fresh(e);
    return 0;
}

static void cfx_echo_reset(struct cfx_processor *p) {
    struct cfx_echo *e = (struct cfx_echo *)p;
    cfx_base_reset(p);
    if (!p->rate) return;
    cfx_echo_apply(e);
    cfx_echo_clear(e);
}

static void cfx_echo_set_parameter(struct cfx_processor *p, int id, float v) {
    if (!cfx_base_set(p, id, v)) return;
    /* PARAM and TIME are one 8-bit control: both hold the canonical value of its code */
    if (id == CFX_P_TIME) p->param[CFX_P_PARAM] = cfx_param_canon(p->param[CFX_P_TIME]);
    if (id == CFX_P_PARAM || id == CFX_P_TIME) p->param[CFX_P_TIME] = p->param[CFX_P_PARAM];
    if (p->rate) cfx_echo_apply((struct cfx_echo *)p);
}

static void cfx_echo_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    struct cfx_echo *e = (struct cfx_echo *)p;
    if (!p->rate) {
        cfx_copy_through(p, in, out, frames);
        p->tick += frames;
        return;
    }
    if (!frames) return;
    if (cfx_base_take_fresh(p)) cfx_echo_fresh(e);
    struct cfx_tape_q *q = &e->q;
    const unsigned chans = p->channels;
    for (unsigned i = 0; i < frames; ++i) {
        const float send = cfx_sm_step(&e->sm_send) * cfx_first_ms(p->tick + i, p->rate);
        const float ret = cfx_sm_step(&e->sm_ret);
        q->g = cfx_sm_step(&e->sm_fb);
        q->hold = cfx_sm_step(&e->sm_hold);
        (void)cfx_sm_step(&e->sm_lp);
        (void)cfx_sm_step(&e->sm_hp);
        (void)cfx_sm_step(&e->sm_wow);
        if (((p->tick + i) & (CFX_COEF_BLOCK - 1u)) == 0u) cfx_echo_refresh(e);
        for (unsigned ch = 0; ch < chans; ++ch) {
            const float x = cfx_tape_in(in[ch][i]);
            const float wet = cfx_tape_run(&e->st[ch], e->buf[ch], e->mask, q, send * cfx_tape_send_in(x));
            out[ch][i] = x + ret * wet;
        }
    }
    p->tick += frames;
}

static unsigned cfx_echo_latency(const struct cfx_processor *p) {
    (void)p;
    return 0u;
}
static const struct cfx_vtbl cfx_echo_vtbl = {CFX_ECHO, "echo", sizeof(struct cfx_echo), cfx_echo_prepare, cfx_echo_reset,
                                          cfx_echo_set_parameter, cfx_echo_process, cfx_echo_latency};

static inline struct cfx_processor *cfx_echo_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_echo)) return NULL;
    struct cfx_echo *e = (struct cfx_echo *)mem;
    cfx_base_attach(&e->base, &cfx_echo_vtbl);
    return &e->base;
}

#endif /* CFX_ECHO_H */
