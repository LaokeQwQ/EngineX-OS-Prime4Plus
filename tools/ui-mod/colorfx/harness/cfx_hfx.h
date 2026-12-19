/* Harness-only effects (not part of the registry, never shipped): used to validate the harness and the differential
 * pipeline while the real effects are being written, and as a reference for what a minimal effect looks like.
 *
 *   "_test": gain (colour: 0..1 -> 0..2, 0.5 = unity) feeding a one-pole low-pass (param: 0..1 -> 200 Hz..20 kHz, exp) and a
 *            feedback echo (time: 10..200 ms, feedback: 0..0.9, default 0.5). X0 adds a pure delay of
 *            0..255 samples (reported as latency). Independent per channel. Block-size invariant by construction.
 *   "none": no processor, the render passes the input through (used to generate stimuli files).
 */
#ifndef CFX_HFX_H
#define CFX_HFX_H

#include "../cfx_all.h"

#define CFX_H_TEST_BUF 32768u

struct cfx_h_test {
    struct cfx_processor base;
    struct cfx_sm gain, lpc, fb, echo_len;
    float dl[2][CFX_H_TEST_BUF];
    float lp[2];
    float pre[2][256];
    uint32_t w[2], pw[2];
    unsigned pre_len;
};

static int cfx_h_test_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_h_test *e = (struct cfx_h_test *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    cfx_sm_init(&e->gain, p->param[CFX_P_COLOR] * 2.0f, 0.02f, rate);
    cfx_sm_init(&e->lpc, 0.0f, 0.02f, rate);
    cfx_sm_init(&e->fb, 0.0f, 0.02f, rate);
    cfx_sm_init(&e->echo_len, 0.0f, 0.05f, rate);
    memset(e->dl, 0, sizeof e->dl);
    memset(e->pre, 0, sizeof e->pre);
    e->lp[0] = e->lp[1] = 0.0f;
    e->w[0] = e->w[1] = e->pw[0] = e->pw[1] = 0u;
    return 0;
}
static void cfx_h_test_reset(struct cfx_processor *p) {
    struct cfx_h_test *e = (struct cfx_h_test *)p;
    cfx_base_reset(p);
    memset(e->dl, 0, sizeof e->dl);
    memset(e->pre, 0, sizeof e->pre);
    e->lp[0] = e->lp[1] = 0.0f;
    e->w[0] = e->w[1] = e->pw[0] = e->pw[1] = 0u;
}
static void cfx_h_test_set_parameter(struct cfx_processor *p, int id, float v) { (void)cfx_base_set(p, id, v); }
static void cfx_h_test_targets(struct cfx_h_test *e, const struct cfx_processor *p) {
    cfx_sm_set(&e->gain, p->param[CFX_P_COLOR] * 2.0f);
    cfx_sm_set(&e->lpc, cfx_op_coef(200.0f * cfx_exp2f(p->param[CFX_P_PARAM] * 6.6438562f), p->rate));
    cfx_sm_set(&e->fb, p->param[CFX_P_FEEDBACK] * 0.9f);
    cfx_sm_set(&e->echo_len, (0.01f + 0.19f * p->param[CFX_P_TIME]) * (float)p->rate);
}
static void cfx_h_test_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    struct cfx_h_test *e = (struct cfx_h_test *)p;
    if (p->rate == 0u) { cfx_copy_through(p, in, out, frames); return; }
    if (cfx_base_take_fresh(p)) {
        cfx_h_test_targets(e, p);
        cfx_sm_snap(&e->gain); cfx_sm_snap(&e->lpc); cfx_sm_snap(&e->fb); cfx_sm_snap(&e->echo_len);
    }
    unsigned chans = p->channels;
    e->pre_len = (unsigned)(p->param[CFX_P_X0] * 255.0f + 0.5f);
    for (unsigned i = 0; i < frames; ++i) {
        cfx_h_test_targets(e, p);
        float g = cfx_sm_step(&e->gain), a = cfx_sm_step(&e->lpc), fb = cfx_sm_step(&e->fb), dl = cfx_sm_step(&e->echo_len);
        for (unsigned ch = 0; ch < chans; ++ch) {
            float x = cfx_san(in[ch][i]);
            float d = cfx_dl_tap_lin(e->dl[ch], CFX_H_TEST_BUF - 1u, e->w[ch], dl);
            float y = cfx_op_lp(&e->lp[ch], a, x * g);
            cfx_dl_put(e->dl[ch], CFX_H_TEST_BUF - 1u, &e->w[ch], y + fb * d);
            y += 0.5f * d;
            if (e->pre_len) {
                float yy = e->pre[ch][(e->pw[ch] - e->pre_len) & 255u];
                e->pre[ch][e->pw[ch] & 255u] = y;
                y = yy;
            }
            out[ch][i] = y;
        }
        e->pw[0]++;
        e->pw[1]++;
    }
    p->tick += frames;
}
static unsigned cfx_h_test_latency(const struct cfx_processor *p) { return (unsigned)(p->param[CFX_P_X0] * 255.0f + 0.5f); }

static const struct cfx_vtbl cfx_h_test_vtbl = {CFX_EFFECT_COUNT, "_test", sizeof(struct cfx_h_test), cfx_h_test_prepare, cfx_h_test_reset,
                                                cfx_h_test_set_parameter, cfx_h_test_process, cfx_h_test_latency};

static inline struct cfx_processor *cfx_h_test_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_h_test)) return NULL;
    struct cfx_h_test *e = (struct cfx_h_test *)mem;
    cfx_base_attach(&e->base, &cfx_h_test_vtbl);
    e->base.param[CFX_P_FEEDBACK] = 0.5f;
    e->base.param[CFX_P_TIME] = 0.5f;
    e->base.param[CFX_P_X0] = 0.0f; /* no pre-delay by default */
    return &e->base;
}

#endif /* CFX_HFX_H */
