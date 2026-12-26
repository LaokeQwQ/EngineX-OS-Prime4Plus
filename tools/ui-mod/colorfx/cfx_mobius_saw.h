#ifndef CFX_MOBIUS_SAW_H
#define CFX_MOBIUS_SAW_H

#include "cfx_prim.h"

/* #454: four octave-spaced saws fade through a bell window. The knob
 * sets direction and depth; no track data or lookahead is needed. */
struct cfx_mobius_saw {
    struct cfx_processor base;
    struct cfx_sm color;
    double sweep;
    float phase[2][4], lp[2], tone;
};

static void cfx_mobius_saw_reset(struct cfx_processor *p) {
    struct cfx_mobius_saw *e = (struct cfx_mobius_saw *)p;
    cfx_base_reset(p);
    if (!p->rate) return;
    e->sweep = 0;
    memset(e->phase, 0, sizeof e->phase);
    memset(e->lp, 0, sizeof e->lp);
    cfx_sm_init(&e->color, 0, 0.02f, p->rate);
    e->tone = cfx_op_coef(1450, p->rate);
}

static int cfx_mobius_saw_prepare(struct cfx_processor *p, unsigned rate, unsigned block, unsigned channels) {
    if (cfx_base_prepare(p, rate, block, channels)) return -1;
    cfx_mobius_saw_reset(p);
    return 0;
}

/* Polynomial correction at the saw discontinuity, one sample on either side. */
static inline float cfx_mobius_wave(float t, float step) {
    float x = 2 * t - 1;
    if (t < step) { float z = 1 - t / step; x += z * z; }
    if (t > 1 - step) { float z = 1 + (t - 1) / step; x -= z * z; }
    return x;
}

static void cfx_mobius_saw_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    struct cfx_mobius_saw *e = (struct cfx_mobius_saw *)p;
    if (!p->rate) { cfx_copy_through(p, in, out, frames); p->tick += frames; return; }
    if (!frames) return;
    cfx_sm_set(&e->color, cfx_bipolar(p->param[CFX_P_COLOR], 127, 128));
    if (cfx_base_take_fresh(p)) cfx_sm_snap(&e->color);
    const float root = 55.0f / p->rate;
    for (unsigned i = 0; i < frames; ++i) {
        float color = cfx_sm_step(&e->color);
        float sum[2] = {0};
        for (unsigned k = 0; k < 4; ++k) {
            float t = (float)e->sweep + k * 0.25f;
            if (t >= 1) t -= 1;
            float bell = 4 * t * (1 - t);
            float step = root * cfx_exp2f(4 * t);
            for (unsigned ch = 0; ch < p->channels; ++ch) {
                float inc = ch ? step * 1.0035f : step;
                float phase = cfx_phase_step(e->phase[ch][k], inc);
                e->phase[ch][k] = phase;
                sum[ch] += bell * bell * cfx_mobius_wave(phase, inc);
            }
        }
        e->sweep += color * (0.15 + 0.35 * p->param[CFX_P_PARAM]) / p->rate;
        if (e->sweep >= 1) e->sweep -= 1;
        if (e->sweep < 0) e->sweep += 1;
        for (unsigned ch = 0; ch < p->channels; ++ch) {
            float dry = cfx_in_guard(in[ch][i]);
            float saw = cfx_op_lp(&e->lp[ch], e->tone, sum[ch]);
            out[ch][i] = dry + cfx_absf(color) * (0.115f * saw - 0.25f * dry);
        }
    }
    p->tick += frames;
}

static void cfx_mobius_saw_set(struct cfx_processor *p, int id, float v) {
    cfx_base_set(p, id, v);
}
static unsigned cfx_mobius_saw_latency(const struct cfx_processor *p) {
    (void)p;
    return 0;
}
static const struct cfx_vtbl cfx_mobius_saw_vtbl = {
    CFX_MOBIUS_SAW, "mobius_saw", sizeof(struct cfx_mobius_saw), cfx_mobius_saw_prepare,
    cfx_mobius_saw_reset, cfx_mobius_saw_set, cfx_mobius_saw_process, cfx_mobius_saw_latency
};
static inline struct cfx_processor *cfx_mobius_saw_create(void *mem, size_t size) {
    if (!mem || size < sizeof(struct cfx_mobius_saw)) return NULL;
    struct cfx_mobius_saw *e = mem;
    cfx_base_attach(&e->base, &cfx_mobius_saw_vtbl);
    return &e->base;
}
#endif
