/* JET: a jet-plane sweeping comb on the shared TapeEchoCore (cfx_tape.h), used as a short modulated delay. Parameters,
 * curves and choices: params/jet.md. (Prior art: the Jet Flanger #195 in pioneer_fx.h: exponential sweep, regeneration,
 * bass kept out of the comb. This one keeps those ideas and adds: through the tape core's Hermite read the sweep is
 * click-free at any speed; both channels sweep with a stereo phase offset that grows with the colour; the regeneration
 * runs through a loop low-pass that darkens with the amount so full mixes do not ring metallically; the wet level is
 * compensated for the regeneration; every control moves through a smoother; the LFO phase starts at 0 after reset.)
 *
 * COLOR is bipolar from the centre (codes 127 and 128 neutral = exactly dry): the amount of the effect (wet mix, sweep
 * depth in octaves, regeneration) rises with the distance from the centre; the left half regenerates with negative sign
 * (hollow, "through-zero" flavour), the right half with positive sign (ringing, jet-engine flavour). PARAM is the sweep
 * rate, 0.08 Hz .. 3 Hz. FEEDBACK scales the regeneration (0.5 = nominal), LEVEL scales the wet part.
 * The delay sweeps exponentially between about 0.3 ms and 12 ms (up to 5.3 octaves). */
#ifndef CFX_JET_H
#define CFX_JET_H

#include "cfx_tape.h"

/* ---- every tunable number of Jet ---- */
static const float cfx_jet_mix_xy[] = {0.00f, 0.00f, 0.10f, 0.25f, 0.40f, 0.60f, 1.00f, 0.95f}; /* |colour| -> wet mix */
static const float cfx_jet_level_xy[] = {0.00f, 0.00f, 0.50f, 1.00f, 1.00f, 1.30f};            /* LEVEL -> wet trim */
#define CFX_JET_CODE_LO 127
#define CFX_JET_CODE_HI 128
#define CFX_JET_DMID_MS 1.9f      /* geometric centre of the sweep */
#define CFX_JET_OCT_MIN 1.4f      /* sweep depth in octaves at the smallest colour ... */
#define CFX_JET_OCT_SPAN 3.9f     /* ... plus this at full colour (5.3 octaves = 0.3 .. 12 ms) */
#define CFX_JET_RATE_MIN_HZ 0.08f
#define CFX_JET_RATE_OCT 5.23f    /* rate = 0.08 Hz * 2^(5.23 PARAM): 3 Hz at PARAM = 1, 0.49 Hz at 0.5 */
#define CFX_JET_FB_MAX 0.85f      /* regeneration at full colour, nominal FEEDBACK */
#define CFX_JET_FB_POW 0.7f
#define CFX_JET_FB_CAP 0.92f
#define CFX_JET_PHASE_MIN 0.10f   /* stereo phase offset of the right sweep, turns: 0.10 + 0.15 |colour| */
#define CFX_JET_PHASE_SPAN 0.15f
#define CFX_JET_LP_HZ 7500.0f     /* loop low-pass, times (1 - 0.35 |colour|) */
#define CFX_JET_LP_DARK 0.35f
#define CFX_JET_HP_HZ 80.0f       /* bass stays out of the comb (a kick on a comb peak is what clips) */
#define CFX_JET_LIM 1.6f
#define CFX_JET_COMP 0.7f         /* wet compensation sqrt(1 - 0.7 g^2) */
#define CFX_JET_NORM 0.4f         /* output normalisation 1 / (1 + 0.4 mix + 0.4 mix |g|) */
#define CFX_JET_NORM_FB 0.4f
#define CFX_JET_TAU_MIX 0.040f
#define CFX_JET_TAU_FB 0.060f
#define CFX_JET_TAU_DEPTH 0.120f
#define CFX_JET_TAU_RATE 0.150f
#define CFX_JET_LINE 2048u

struct cfx_jet {
    struct cfx_processor base;
    struct cfx_tape_q q;
    struct cfx_tape_st st[2];
    struct cfx_sm sm_mix, sm_fb, sm_oct, sm_rate, sm_off, sm_lp;
    float ph;        /* sweep phase, turns */
    float comp;      /* wet compensation, refreshed on the lattice */
    float dmid;      /* samples */
    float buf[2][CFX_JET_LINE];
};

static void cfx_jet_apply(struct cfx_jet *j) {
    struct cfx_processor *p = &j->base;
    const float b = cfx_bipolar(p->param[CFX_P_COLOR], CFX_JET_CODE_LO, CFX_JET_CODE_HI);
    const float n = cfx_absf(b);
    const float sgn = b < 0.0f ? -1.0f : 1.0f;
    cfx_sm_set(&j->sm_mix, cfx_pwl(cfx_jet_mix_xy, 4u, n) * cfx_pwl(cfx_jet_level_xy, 3u, p->param[CFX_P_LEVEL]));
    float mult = 0.5f + p->param[CFX_P_FEEDBACK];
    float fb = n > 0.0f ? CFX_JET_FB_MAX * cfx_powf(n, CFX_JET_FB_POW) * mult : 0.0f;
    cfx_sm_set(&j->sm_fb, sgn * cfx_minf(fb, CFX_JET_FB_CAP));
    cfx_sm_set(&j->sm_oct, n > 0.0f ? CFX_JET_OCT_MIN + CFX_JET_OCT_SPAN * n : 0.0f);
    cfx_sm_set(&j->sm_rate, CFX_JET_RATE_MIN_HZ * cfx_exp2f(CFX_JET_RATE_OCT * p->param[CFX_P_PARAM]));
    cfx_sm_set(&j->sm_off, CFX_JET_PHASE_MIN + CFX_JET_PHASE_SPAN * n);
    cfx_sm_set(&j->sm_lp, CFX_JET_LP_HZ * (1.0f - CFX_JET_LP_DARK * n));
}

static void cfx_jet_refresh(struct cfx_jet *j) {
    const unsigned rate = j->base.rate;
    j->q.a_lp = cfx_op_coef(cfx_minf(j->sm_lp.y, 0.45f * (float)rate), rate);
    const float g = j->sm_fb.y;
    j->comp = cfx_sqrtf(1.0f - CFX_JET_COMP * g * g);
}

static void cfx_jet_clear(struct cfx_jet *j) {
    memset(j->buf, 0, sizeof j->buf);
    for (unsigned ch = 0; ch < 2u; ++ch) cfx_tape_st_clear(&j->st[ch]);
    j->ph = 0.0f;
}

static void cfx_jet_fresh(struct cfx_jet *j) {
    cfx_jet_apply(j);
    cfx_sm_snap(&j->sm_mix);
    cfx_sm_snap(&j->sm_fb);
    cfx_sm_snap(&j->sm_oct);
    cfx_sm_snap(&j->sm_rate);
    cfx_sm_snap(&j->sm_off);
    cfx_sm_snap(&j->sm_lp);
}

static int cfx_jet_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_jet *j = (struct cfx_jet *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    memset(&j->q, 0, sizeof j->q);
    j->q.dmax = (float)(CFX_JET_LINE - 4u);
    j->q.lim = CFX_JET_LIM;
    j->q.lim_inv = 1.0f / CFX_JET_LIM;
    j->q.a_lp2 = 1.0f;
    j->q.a_hp = cfx_op_coef(CFX_JET_HP_HZ, rate);
    j->q.glide = 0;
    j->dmid = CFX_JET_DMID_MS * 0.001f * (float)rate;
    cfx_sm_init(&j->sm_mix, 0.0f, CFX_JET_TAU_MIX, rate);
    cfx_sm_init(&j->sm_fb, 0.0f, CFX_JET_TAU_FB, rate);
    cfx_sm_init(&j->sm_oct, 0.0f, CFX_JET_TAU_DEPTH, rate);
    cfx_sm_init(&j->sm_rate, 0.5f, CFX_JET_TAU_RATE, rate);
    cfx_sm_init(&j->sm_off, 0.1f, CFX_JET_TAU_DEPTH, rate);
    cfx_sm_init(&j->sm_lp, CFX_JET_LP_HZ, CFX_JET_TAU_DEPTH, rate);
    cfx_jet_clear(j);
    cfx_jet_fresh(j);
    return 0;
}

static void cfx_jet_reset(struct cfx_processor *p) {
    struct cfx_jet *j = (struct cfx_jet *)p;
    cfx_base_reset(p);
    if (!p->rate) return;
    cfx_jet_clear(j);
}

static void cfx_jet_set_parameter(struct cfx_processor *p, int id, float v) {
    if (!cfx_base_set(p, id, v)) return;
    if (p->rate) cfx_jet_apply((struct cfx_jet *)p);
}

static void cfx_jet_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    struct cfx_jet *j = (struct cfx_jet *)p;
    if (!p->rate) {
        cfx_copy_through(p, in, out, frames);
        p->tick += frames;
        return;
    }
    if (!frames) return;
    if (cfx_base_take_fresh(p)) cfx_jet_fresh(j);
    struct cfx_tape_q *q = &j->q;
    const unsigned chans = p->channels;
    const float inv_rate = 1.0f / (float)p->rate;
    for (unsigned i = 0; i < frames; ++i) {
        const float mix = cfx_sm_step(&j->sm_mix);
        q->g = cfx_sm_step(&j->sm_fb);
        const float oct = cfx_sm_step(&j->sm_oct);
        const float hz = cfx_sm_step(&j->sm_rate);
        const float off = cfx_sm_step(&j->sm_off);
        (void)cfx_sm_step(&j->sm_lp);
        if (((p->tick + i) & (CFX_COEF_BLOCK - 1u)) == 0u) cfx_jet_refresh(j);
        const float wet_gain = mix * j->comp;
        const float norm = 1.0f / (1.0f + CFX_JET_NORM * mix + CFX_JET_NORM_FB * mix * cfx_absf(q->g));
        for (unsigned ch = 0; ch < chans; ++ch) {
            float phc = j->ph + (ch ? off : 0.0f);
            phc -= (float)(int)phc;
            const float lfo = cfx_sin_turns(phc);
            j->st[ch].dt = j->dmid * cfx_exp2f(0.5f * oct * lfo);
            const float x = cfx_tape_in(in[ch][i]);
            const float wet = cfx_tape_run(&j->st[ch], j->buf[ch], CFX_JET_LINE - 1u, q, cfx_tape_send_in(x));
            out[ch][i] = (x + wet_gain * wet) * norm;
        }
        j->ph = cfx_phase_step(j->ph, hz * inv_rate);
    }
    p->tick += frames;
}

static unsigned cfx_jet_latency(const struct cfx_processor *p) {
    (void)p;
    return 0u;
}
static const struct cfx_vtbl cfx_jet_vtbl = {CFX_JET, "jet", sizeof(struct cfx_jet), cfx_jet_prepare, cfx_jet_reset,
                                         cfx_jet_set_parameter, cfx_jet_process, cfx_jet_latency};

static inline struct cfx_processor *cfx_jet_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_jet)) return NULL;
    struct cfx_jet *j = (struct cfx_jet *)mem;
    cfx_base_attach(&j->base, &cfx_jet_vtbl);
    return &j->base;
}

#endif /* CFX_JET_H */
