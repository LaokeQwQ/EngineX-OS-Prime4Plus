#ifndef CFX_LOW_CUT_ECHO_H
#define CFX_LOW_CUT_ECHO_H

#include "cfx_prim.h"

/* #454: two high-pass poles on both the return and the feedback path.
 * Keep the dry signal intact. Stop sending at centre but let the tail decay. */
#define CFX_LCE_LEN 65536u /* 675 ms at 96 kHz plus interpolation */
struct cfx_low_cut_echo {
    struct cfx_processor base;
    struct cfx_sm color, delay;
    float hp[2][2], lp[2], air;
    float ring[2][CFX_LCE_LEN];
};

static void cfx_low_cut_echo_reset(struct cfx_processor *p) {
    struct cfx_low_cut_echo *e = (struct cfx_low_cut_echo *)p;
    cfx_base_reset(p);
    if (!p->rate) return;
    memset(e->hp, 0, sizeof e->hp);
    memset(e->lp, 0, sizeof e->lp);
    cfx_sm_init(&e->color, 0, 0.015f, p->rate);
    cfx_sm_init(&e->delay, 0, 0.12f, p->rate);
    e->air = cfx_op_coef(10000, p->rate);
}

static int cfx_low_cut_echo_prepare(struct cfx_processor *p, unsigned rate, unsigned block, unsigned channels) {
    if (cfx_base_prepare(p, rate, block, channels)) return -1;
    cfx_low_cut_echo_reset(p);
    return 0;
}

static void cfx_low_cut_echo_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    struct cfx_low_cut_echo *e = (struct cfx_low_cut_echo *)p;
    if (!p->rate) { cfx_copy_through(p, in, out, frames); p->tick += frames; return; }
    if (!frames) return;
    cfx_sm_set(&e->color, cfx_bipolar(p->param[CFX_P_COLOR], 127, 128));
    cfx_sm_set(&e->delay, (0.075f + 0.6f * p->param[CFX_P_PARAM]) * p->rate);
    if (cfx_base_take_fresh(p)) { cfx_sm_snap(&e->color); cfx_sm_snap(&e->delay); }
    const unsigned mask = CFX_LCE_LEN - 1u;
    for (unsigned i = 0; i < frames; ++i, ++p->tick) {
        float color = cfx_sm_step(&e->color);
        float amt = cfx_absf(color);
        float hp = cfx_op_coef(300.0f * cfx_exp2f(1.5f * (1.0f + color)), p->rate);
        float delay = cfx_sm_step(&e->delay);
        const float first = cfx_first_ms(p->tick, p->rate);
        unsigned d = (unsigned)delay, w = (unsigned)p->tick;
        for (unsigned ch = 0; ch < p->channels; ++ch) {
            /* tick counts valid history, so reset never clears or reads the old ring. */
            float *ring = e->ring[ch];
            float a = p->tick >= d ? ring[(w - d) & mask] : 0;
            float b = p->tick > d ? ring[(w - d - 1u) & mask] : 0;
            float tap = cfx_lerp(a, b, delay - (float)d);
            tap -= cfx_op_lp(&e->hp[ch][0], hp, tap);
            tap -= cfx_op_lp(&e->hp[ch][1], hp, tap);
            float wet = cfx_sat3(cfx_op_lp(&e->lp[ch], e->air, tap));
            float x = cfx_in_guard(in[ch][i]);
            ring[w & mask] = cfx_flush(first * amt * cfx_clampf(x, -2, 2) + (0.52f + 0.2f * amt) * wet);
            out[ch][i] = x + 0.72f * wet;
        }
    }
}

static void cfx_low_cut_echo_set(struct cfx_processor *p, int id, float v) {
    cfx_base_set(p, id, v);
}
static unsigned cfx_low_cut_echo_latency(const struct cfx_processor *p) {
    (void)p;
    return 0;
}
static const struct cfx_vtbl cfx_low_cut_echo_vtbl = {
    CFX_LOW_CUT_ECHO, "low_cut_echo", sizeof(struct cfx_low_cut_echo), cfx_low_cut_echo_prepare,
    cfx_low_cut_echo_reset, cfx_low_cut_echo_set, cfx_low_cut_echo_process, cfx_low_cut_echo_latency
};
static inline struct cfx_processor *cfx_low_cut_echo_create(void *mem, size_t size) {
    if (!mem || size < sizeof(struct cfx_low_cut_echo)) return NULL;
    struct cfx_low_cut_echo *e = mem;
    cfx_base_attach(&e->base, &cfx_low_cut_echo_vtbl);
    return &e->base;
}
#endif
