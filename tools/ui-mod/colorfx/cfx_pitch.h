/* Pitch: stereo pitch shifter Color FX. COLOR is the shift, bipolar around the neutral centre (codes 127 and 128 = no
 * shift); PARAM is the glide time of the shift. See params/pitch.md. The shifter itself is cfx_pitchshift.h (shared with
 * Auto Tune). Keep struct cfx_pitch (first member `base`), cfx_pitch_create() and the vtable. */
#ifndef CFX_PITCH_H
#define CFX_PITCH_H

#include "cfx_pitchshift.h"

/* Every tunable number of the Pitch control mapping. */
static const struct cfx_pitch_cfg {
    int lo, hi;        /* neutral band of the 8-bit colour code: no shift from code lo to hi inclusive */
    float curve[12];   /* piecewise-linear: |bipolar| 0..1 -> semitones, as (x, y) pairs */
    unsigned curve_n;
    float glide_min_s; /* PARAM 0: glide time constant */
    float glide_oct;   /* octaves of glide time from PARAM 0 to 1 (min * 2^oct at PARAM 1) */
} cfx_pitch_cfg = {127, 128, {0.0f, 0.0f, 0.1f, 0.35f, 0.25f, 1.5f, 0.5f, 5.0f, 0.75f, 8.5f, 1.0f, 12.0f}, 6u, 0.004f, 6.9658f};

struct cfx_pitch {
    struct cfx_processor base;
    struct cfx_ps ps;
    struct cfx_sm st; /* shift in semitones */
};

/* Colour value -> semitones: exactly 0 in the neutral band, then the table, mirrored for the negative side. */
static inline float cfx_pitch_semitones(float colour) {
    const struct cfx_pitch_cfg *c = &cfx_pitch_cfg;
    float b = cfx_bipolar(colour, c->lo, c->hi);
    float s = cfx_pwl(c->curve, c->curve_n, cfx_absf(b));
    return b < 0.0f ? -s : s;
}
static inline float cfx_pitch_glide(float param) {
    return cfx_pitch_cfg.glide_min_s * cfx_exp2f(param * cfx_pitch_cfg.glide_oct);
}

static int cfx_pitch_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_pitch *e = (struct cfx_pitch *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    cfx_ps_prepare(&e->ps, rate, channels);
    cfx_sm_init(&e->st, cfx_pitch_semitones(p->param[CFX_P_COLOR]), cfx_pitch_glide(p->param[CFX_P_PARAM]), rate);
    return 0;
}
static void cfx_pitch_reset(struct cfx_processor *p) {
    struct cfx_pitch *e = (struct cfx_pitch *)p;
    if (p->rate == 0u) return;
    cfx_base_reset(p);
    cfx_ps_reset(&e->ps);
    cfx_sm_init(&e->st, cfx_pitch_semitones(p->param[CFX_P_COLOR]), cfx_pitch_glide(p->param[CFX_P_PARAM]), p->rate);
}
static void cfx_pitch_set_parameter(struct cfx_processor *p, int id, float v) {
    struct cfx_pitch *e = (struct cfx_pitch *)p;
    if (!cfx_base_set(p, id, v)) return;
    if (p->rate == 0u) return;
    if (id == CFX_P_COLOR) cfx_sm_set(&e->st, cfx_pitch_semitones(p->param[CFX_P_COLOR]));
    else if (id == CFX_P_PARAM) cfx_sm_time(&e->st, cfx_pitch_glide(p->param[CFX_P_PARAM]), p->rate);
}
static void cfx_pitch_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    struct cfx_pitch *e = (struct cfx_pitch *)p;
    if (p->rate == 0u) {
        cfx_copy_through(p, in, out, frames);
        return;
    }
    if (frames == 0u) return;
    if (cfx_base_take_fresh(p)) cfx_sm_snap(&e->st);
    const unsigned nch = p->channels;
    for (unsigned i = 0; i < frames; ++i) {
        float l = in[0][i], r = nch > 1u ? in[1][i] : 0.0f, ol, orr = 0.0f;
        float st = cfx_ps_settle(&e->st);
        cfx_ps_run(&e->ps, l, r, st, &ol, &orr);
        out[0][i] = ol;
        if (nch > 1u) out[1][i] = orr;
    }
    p->tick += frames;
}
static unsigned cfx_pitch_latency(const struct cfx_processor *p) {
    const struct cfx_pitch *e = (const struct cfx_pitch *)p;
    return p->rate ? cfx_ps_latency(&e->ps) : 0u;
}
static const struct cfx_vtbl cfx_pitch_vtbl = {CFX_PITCH, "pitch", sizeof(struct cfx_pitch), cfx_pitch_prepare, cfx_pitch_reset,
                                          cfx_pitch_set_parameter, cfx_pitch_process, cfx_pitch_latency};

static inline struct cfx_processor *cfx_pitch_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_pitch)) return NULL;
    struct cfx_pitch *e = (struct cfx_pitch *)mem;
    cfx_base_attach(&e->base, &cfx_pitch_vtbl);
    return &e->base;
}

#endif /* CFX_PITCH_H */
