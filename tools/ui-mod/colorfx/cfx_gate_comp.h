/* Gate Comp: a four-band gate / compressor, one knob.
 *
 * The input is split into four bands (Linkwitz-Riley crossover at 150 Hz, 1 kHz and 5 kHz, all-pass compensated so the bands
 * sum flat, cfx_dynamics.h). Every band has one compressor path and one gate path (four plus four), each driven by its own
 * power envelope; the band gain is compressor gain times gate gain, the bands are summed and a ceiling bounds the result.
 *
 *   COLOR  bipolar, neutral band codes 127 and 128 (exactly dry). Below the centre the GATE engages and deepens: the
 *          threshold rises and the closed gain (range) falls, so the quiet material between the hits is pulled down
 *          (tight, punchy, dry). Above the centre the COMPRESSOR engages and deepens: the threshold falls, the ratio and
 *          the makeup gain grow (dense, pumping, loud and glued). Only one side is ever active.
 *   PARAM  speed of the dynamics: every attack, release and hold time is scaled by 2^(4 (p - 0.5)), from 0.25x (tight,
 *          fast) over 1x at the centre to 4x (slow, smooth). It only counts while COLOR is off the centre.
 *   X0     stereo link: 0.5 and up (the default) detects on the louder channel and applies one gain to both channels, so the
 *          image does not wander; below 0.5 every channel is detected and gained on its own.
 *
 * Latency 0 (no look-ahead; the crossover is IIR). Neutral: the output is the input bit for bit once the dynamics are idle
 * (all band gains within 2e-4 of 1): then a 50 ms linear cross-fade hands over from the band sum, which is flat in magnitude but
 * not in phase, to the dry signal. Engaging cross-fades the other way in 20 ms. All tunable numbers are in the block below;
 * the curves are documented in params/gate_comp.md. Clean room: designed from the report's structure line only. */
#ifndef CFX_GATE_COMP_H
#define CFX_GATE_COMP_H

#include "cfx_dynamics.h"

/* ---- every tunable number ---- */
#define CFX_GC_BANDS 4u
#define CFX_GC_KNEE_DB 8.0f      /* compressor soft knee width */
#define CFX_GC_HYST_FACTOR 0.39810717f /* gate close threshold = open threshold x this (4 dB hysteresis) */
#define CFX_GC_MAKEUP_SHARE 1.0f /* makeup = share x gain reduction of a typical-level band, capped by CFX_GC_MAKEUP_MAX_DB */
#define CFX_GC_MAKEUP_MAX_DB 14.0f
/* Output ceiling: lenient (knee 1.0, asymptote 1.5) next to the centre and on the gate side; with the compressor deep in (the makeup
 * gain can lift a quiet passage 14 dB ahead of a loud hit) a firm one (knee 0.8, asymptote 1.0): no output above full scale. */
#define CFX_GC_CEIL_KNEE_LAX 1.0f
#define CFX_GC_CEIL_TOP_LAX 1.5f
#define CFX_GC_CEIL_KNEE_FIRM 0.8f
#define CFX_GC_CEIL_TOP_FIRM 1.0f
#define CFX_GC_CEIL_FULL_AT 0.3f /* colour distance at which the firm ceiling is fully in */
#define CFX_GC_SM_S 0.035f       /* smoothing of the dynamics controls (threshold, ratio, makeup, range) */
#define CFX_GC_ENGAGE_S 0.02f    /* cross-fade dry to bands */
#define CFX_GC_DISENGAGE_S 0.05f /* cross-fade bands to dry, once the dynamics are idle */
#define CFX_GC_IDLE_TOL 2.0e-4f  /* a band gain within this of 1 is idle */
static const float cfx_gc_xover_hz[3] = {150.0f, 1000.0f, 5000.0f};
/* Typical level of each band (peak-equivalent dB) of full-scale music: thresholds are set relative to it, so the same
 * colour acts alike on every band although the bands carry very different levels. */
static const float cfx_gc_lref_db[CFX_GC_BANDS] = {-8.0f, -12.0f, -19.5f, -21.0f}; /* compressor: the level a band is net-unity at */
static const float cfx_gc_lref_g_db[CFX_GC_BANDS] = {-14.0f, -21.0f, -27.0f, -34.0f}; /* gate: thresholds count from here */
/* Colour distance a = |colour| 0..1 (xy pairs). Compressor: threshold depth under the typical level (dB; negative = above it,
 * so no action) and ratio. Gate: threshold depth under the typical level and the closed gain (dB). */
static const float cfx_gc_c_depth[] = {0.0f, -50.0f, 0.04f, -36.0f, 0.08f, -8.0f, 0.2f, 0.0f, 0.5f, 8.0f, 1.0f, 16.0f};
static const float cfx_gc_c_ratio[] = {0.0f, 1.0f, 0.06f, 1.2f, 0.25f, 2.0f, 0.6f, 3.5f, 1.0f, 6.0f};
static const float cfx_gc_g_depth[] = {0.0f, 90.0f, 0.06f, 66.0f, 0.5f, 26.0f, 1.0f, 8.0f};
static const float cfx_gc_g_range[] = {0.0f, 0.0f, 0.06f, -3.0f, 0.3f, -16.0f, 0.65f, -34.0f, 1.0f, -48.0f};
#define CFX_GC_N(a) ((unsigned)(sizeof(a) / sizeof((a)[0]) / 2u))
/* Per band weights: the lows are held tighter (more depth, a higher ratio), the highs stay airier (less depth, a lower
 * ratio and a shallower gate range). */
static const float cfx_gc_c_depth_w[CFX_GC_BANDS] = {1.0f, 1.0f, 0.9f, 0.6f};
static const float cfx_gc_c_ratio_w[CFX_GC_BANDS] = {1.0f, 1.0f, 0.95f, 0.75f}; /* scales the slope 1 - 1/R */
static const float cfx_gc_g_range_w[CFX_GC_BANDS] = {1.0f, 1.0f, 0.85f, 0.6f};
/* Times in seconds at speed 1x (PARAM centre). */
static const float cfx_gc_c_att_s[CFX_GC_BANDS] = {0.025f, 0.006f, 0.0025f, 0.0012f};
static const float cfx_gc_c_rel_s[CFX_GC_BANDS] = {0.300f, 0.160f, 0.100f, 0.065f};
static const float cfx_gc_g_open_s[CFX_GC_BANDS] = {0.0015f, 0.0008f, 0.0004f, 0.00025f};
static const float cfx_gc_g_close_s[CFX_GC_BANDS] = {0.045f, 0.028f, 0.018f, 0.012f};
static const float cfx_gc_g_hold_s[CFX_GC_BANDS] = {0.030f, 0.020f, 0.012f, 0.008f};
/* Gate detector (not scaled by speed): fast attack, release over about half a period of the band's lowest frequency. */
static const float cfx_gc_det_att_s = 0.0004f;
static const float cfx_gc_det_rel_s[CFX_GC_BANDS] = {0.007f, 0.0035f, 0.0018f, 0.0010f};

/* Per band controls, shared by the channels. */
struct cfx_gc_ctl {
    struct cfx_sm tc, mc;     /* compressor threshold (dB), slope m = 1 - 1/R; the makeup follows from them (cfx_gc_makeup) */
    struct cfx_sm tg, rg;     /* gate open threshold (dB, peak-equivalent), closed gain (dB) */
    float c_att, c_rel;       /* compressor envelope coefficients (fraction of the distance per sample) */
    float g_open, g_close;    /* gate gain coefficients */
    float det_att, det_rel;   /* gate detector coefficients */
    float thr_open, thr_close, range_lin; /* power thresholds and the closed gain, refreshed on the lattice */
    unsigned hold_n;
};
/* Per band and channel state. */
struct cfx_gc_st {
    float ec, eg; /* compressor and gate power envelopes */
    struct cfx_dy_gate gate;
    float gain;   /* the gain applied on the last sample (diagnostics, idle detection) */
};
struct cfx_gc_core {
    struct cfx_dy_split split[2];
    struct cfx_gc_st st[2][CFX_GC_BANDS];
    struct cfx_gc_ctl ctl[CFX_GC_BANDS];
    struct cfx_sm ceil_amt; /* 0 lenient .. 1 firm ceiling */
    float tf;              /* the speed scale in force: 1 while neutral, else 2^(4 (PARAM - 0.5)) */
    struct cfx_ramp wet;   /* 0 dry .. 1 bands */
    float band[2][CFX_GC_BANDS]; /* last band samples (diagnostics) */
    unsigned linked, wet_on, neutral, idle;
    unsigned long ceil_hits; /* diagnostics: samples where the ceiling acted */
    unsigned engage_n, disengage_n;
};
struct cfx_gate_comp {
    struct cfx_processor base;
    struct cfx_gc_core c;
};

static void cfx_gc_clear(struct cfx_gc_core *c) {
    for (unsigned ch = 0; ch < 2u; ++ch) {
        cfx_dy_split_clear(&c->split[ch]);
        for (unsigned k = 0; k < CFX_GC_BANDS; ++k) {
            c->st[ch][k].ec = c->st[ch][k].eg = 0.0f;
            c->st[ch][k].gain = 1.0f;
            cfx_dy_gate_init(&c->st[ch][k].gate);
            c->band[ch][k] = 0.0f;
        }
    }
    cfx_ramp_snap(&c->wet, 0.0f);
    c->wet_on = 0u;
    c->idle = 1u;
    c->ceil_hits = 0u;
}

/* Control targets from the parameters; on the lattice and at the first sample after prepare / reset (snap). */
static void cfx_gc_update(struct cfx_gate_comp *e, int snap) {
    struct cfx_processor *p = &e->base;
    struct cfx_gc_core *c = &e->c;
    unsigned rate = p->rate;
    float b = cfx_bipolar8(cfx_ctl8(p->param[CFX_P_COLOR]), 127, 128);
    float a = cfx_absf(b);
    float ga = b < 0.0f ? a : 0.0f, ca = b > 0.0f ? a : 0.0f;
    c->neutral = b == 0.0f;
    float lt = 4.0f * ((float)cfx_ctl8(p->param[CFX_P_PARAM]) * (1.0f / 255.0f) - 0.5f);
    unsigned lk = p->param[CFX_P_X0] >= 0.5f ? 1u : 0u;
    if (lk != c->linked) {
        if (!lk)
            for (unsigned k = 0; k < CFX_GC_BANDS; ++k) c->st[1][k] = c->st[0][k]; /* leaving the link: channel 1 continues from the shared state */
        c->linked = lk;
    }
    c->tf = cfx_exp2f(c->neutral ? 0.0f : lt); /* the speed only counts while engaged, so a stale PARAM cannot change what the idle dynamics remember; */
    /* time constants may jump: the envelopes and gains are continuous, only their pace changes */
    cfx_sm_set(&c->ceil_amt, cfx_smoothstep(ca / CFX_GC_CEIL_FULL_AT));
    float ratio = cfx_pwl(cfx_gc_c_ratio, CFX_GC_N(cfx_gc_c_ratio), ca);
    float depth_c = cfx_pwl(cfx_gc_c_depth, CFX_GC_N(cfx_gc_c_depth), ca);
    float depth_g = cfx_pwl(cfx_gc_g_depth, CFX_GC_N(cfx_gc_g_depth), ga);
    float range = cfx_pwl(cfx_gc_g_range, CFX_GC_N(cfx_gc_g_range), ga);
    for (unsigned k = 0; k < CFX_GC_BANDS; ++k) {
        struct cfx_gc_ctl *t = &c->ctl[k];
        float dep = depth_c * cfx_gc_c_depth_w[k];
        float m = (1.0f - 1.0f / ratio) * cfx_gc_c_ratio_w[k];
        cfx_sm_set(&t->tc, cfx_gc_lref_db[k] - dep);
        cfx_sm_set(&t->mc, m);
        cfx_sm_set(&t->tg, cfx_gc_lref_g_db[k] - depth_g);
        cfx_sm_set(&t->rg, range * cfx_gc_g_range_w[k]);
    }
    if (snap) {
        cfx_sm_snap(&c->ceil_amt);
        for (unsigned k = 0; k < CFX_GC_BANDS; ++k) {
            struct cfx_gc_ctl *t = &c->ctl[k];
            cfx_sm_snap(&t->tc);
            cfx_sm_snap(&t->mc);
            cfx_sm_snap(&t->tg);
            cfx_sm_snap(&t->rg);
        }
    }
    /* derived values from the smoothed controls */
    float tf = c->tf;
    for (unsigned k = 0; k < CFX_GC_BANDS; ++k) {
        struct cfx_gc_ctl *t = &c->ctl[k];
        t->thr_open = 0.5f * cfx_exp2f(t->tg.y * 0.33219281f);
        t->thr_close = t->thr_open * CFX_GC_HYST_FACTOR;
        t->range_lin = cfx_db2lin(t->rg.y);
        t->c_att = cfx_sm_coef(cfx_gc_c_att_s[k] * tf, rate);
        t->c_rel = cfx_sm_coef(cfx_gc_c_rel_s[k] * tf, rate);
        t->g_open = cfx_sm_coef(cfx_gc_g_open_s[k] * tf, rate);
        t->g_close = cfx_sm_coef(cfx_gc_g_close_s[k] * tf, rate);
        t->hold_n = (unsigned)(cfx_gc_g_hold_s[k] * tf * (float)rate + 0.5f);
    }
    /* the band sum is only handed back to the dry signal once every gain is idle */
    unsigned idle = 1u;
    for (unsigned ch = 0; ch < p->channels; ++ch)
        for (unsigned k = 0; k < CFX_GC_BANDS; ++k)
            if (cfx_absf(c->st[ch][k].gain - 1.0f) > CFX_GC_IDLE_TOL) idle = 0u;
    c->idle = idle;
    unsigned want = (!c->neutral || !idle) ? 1u : 0u;
    if (snap) {
        cfx_ramp_snap(&c->wet, want ? 1.0f : 0.0f);
        c->wet_on = want;
    } else if (want != c->wet_on) {
        cfx_ramp_to(&c->wet, want ? 1.0f : 0.0f, want ? c->engage_n : c->disengage_n);
        c->wet_on = want;
    }
}

/* One band, one detector: envelopes, compressor gain, gate gain. pw = the band's power (square of the sample, or the
 * larger of the two channels when linked). Returns the band gain. */
/* Makeup (dB) from the smoothed threshold and slope: a share of the gain reduction the band would have at its typical level, so a
 * signal at that level is net unity and anything louder is always net reduced, at every instant of a control move (the makeup
 * never runs ahead of the reduction). Zero while the threshold is above the typical level. */
static inline float cfx_gc_makeup(unsigned k, float tc, float mc) {
    float dep = cfx_gc_lref_db[k] - tc;
    return dep > 0.0f ? cfx_minf(CFX_GC_MAKEUP_SHARE * mc * dep, CFX_GC_MAKEUP_MAX_DB) : 0.0f;
}
static inline float cfx_gc_band(unsigned k, const struct cfx_gc_ctl *t, struct cfx_gc_st *s, float pw, float tc, float mc) {
    cfx_env_run(&s->ec, pw, t->c_att, t->c_rel);
    float gc = 1.0f;
    if (mc > 0.0f) {
        float mk = cfx_gc_makeup(k, tc, mc);
        float gr = cfx_dy_comp_gr(cfx_dy_pow_to_db(s->ec) - tc, mc, CFX_GC_KNEE_DB);
        float gdb = mk - gr;
        if (gdb != 0.0f) gc = cfx_db2lin(gdb);
    }
    cfx_env_run(&s->eg, pw, t->det_att, t->det_rel);
    float gg = cfx_dy_gate_step(&s->gate, s->eg, t->thr_open, t->thr_close, t->hold_n, t->range_lin, t->g_open, t->g_close);
    s->gain = gc * gg;
    return s->gain;
}

static int cfx_gate_comp_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    struct cfx_gc_core *c = &((struct cfx_gate_comp *)p)->c;
    memset(c, 0, sizeof *c);
    for (unsigned ch = 0; ch < 2u; ++ch) cfx_dy_split_set(&c->split[ch], cfx_gc_xover_hz[0], cfx_gc_xover_hz[1], cfx_gc_xover_hz[2], rate);
    for (unsigned k = 0; k < CFX_GC_BANDS; ++k) {
        struct cfx_gc_ctl *t = &c->ctl[k];
        cfx_sm_init(&t->tc, 0.0f, CFX_GC_SM_S, rate);
        cfx_sm_init(&t->mc, 0.0f, CFX_GC_SM_S, rate);
        cfx_sm_init(&t->tg, 0.0f, CFX_GC_SM_S, rate);
        cfx_sm_init(&t->rg, 0.0f, CFX_GC_SM_S, rate);
        t->det_att = cfx_sm_coef(cfx_gc_det_att_s, rate);
        t->det_rel = cfx_sm_coef(cfx_gc_det_rel_s[k], rate);
    }
    cfx_sm_init(&c->ceil_amt, 0.0f, CFX_GC_SM_S, rate);
    c->tf = 1.0f;
    c->engage_n = (unsigned)(CFX_GC_ENGAGE_S * (float)rate);
    c->disengage_n = (unsigned)(CFX_GC_DISENGAGE_S * (float)rate);
    c->linked = p->param[CFX_P_X0] >= 0.5f ? 1u : 0u;
    cfx_gc_clear(c);
    return 0;
}
static void cfx_gate_comp_reset(struct cfx_processor *p) {
    cfx_base_reset(p);
    if (!p->rate) return;
    cfx_gc_clear(&((struct cfx_gate_comp *)p)->c);
}
/* CFX_P_COLOR and CFX_P_PARAM as described at the top; CFX_P_X0 is the stereo link; every other id is ignored. */
static void cfx_gate_comp_set_parameter(struct cfx_processor *p, int id, float v) { (void)cfx_base_set(p, id, v); }

static void cfx_gate_comp_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    struct cfx_gate_comp *e = (struct cfx_gate_comp *)p;
    struct cfx_gc_core *c = &e->c;
    if (!p->rate) {
        cfx_copy_through(p, in, out, frames);
        p->tick += frames;
        return;
    }
    if (!frames) return;
    if (cfx_base_take_fresh(p)) cfx_gc_update(e, 1);
    const unsigned nch = p->channels;
    for (unsigned i = 0; i < frames; ++i) {
        if ((p->tick & (CFX_COEF_BLOCK - 1u)) == 0u) cfx_gc_update(e, 0);
        float xs[2] = {0.0f, 0.0f};
        for (unsigned ch = 0; ch < nch; ++ch) {
            xs[ch] = cfx_dy_clean(in[ch][i]);
            cfx_dy_split_run(&c->split[ch], xs[ch], c->band[ch]);
        }
        float amt = cfx_dy_sm(&c->ceil_amt);
        const float knee = CFX_GC_CEIL_KNEE_LAX + (CFX_GC_CEIL_KNEE_FIRM - CFX_GC_CEIL_KNEE_LAX) * amt, top = CFX_GC_CEIL_TOP_LAX + (CFX_GC_CEIL_TOP_FIRM - CFX_GC_CEIL_TOP_LAX) * amt;
        float gain[2][CFX_GC_BANDS];
        const int link = c->linked && nch == 2u;
        for (unsigned k = 0; k < CFX_GC_BANDS; ++k) {
            struct cfx_gc_ctl *t = &c->ctl[k];
            float tc = cfx_dy_sm(&t->tc), mc = cfx_dy_sm(&t->mc);
            (void)cfx_dy_sm(&t->tg);
            (void)cfx_dy_sm(&t->rg);
            if (link) {
                float l = c->band[0][k], r = c->band[1][k];
                float pw = cfx_maxf(l * l, r * r);
                gain[0][k] = gain[1][k] = cfx_gc_band(k, t, &c->st[0][k], pw, tc, mc);
                c->st[1][k].gain = gain[0][k];
            } else {
                for (unsigned ch = 0; ch < nch; ++ch) {
                    float v = c->band[ch][k];
                    gain[ch][k] = cfx_gc_band(k, t, &c->st[ch][k], v * v, tc, mc);
                }
            }
        }
        float w = cfx_ramp_step(&c->wet);
        for (unsigned ch = 0; ch < nch; ++ch) {
            float o = xs[ch];
            if (w > 0.0f) {
                float y = 0.0f;
                for (unsigned k = 0; k < CFX_GC_BANDS; ++k) y += gain[ch][k] * c->band[ch][k];
                if (cfx_absf(y) > knee) ++c->ceil_hits;
                y = cfx_dy_ceiling_k(y, knee, top);
                o = w >= 1.0f ? y : xs[ch] + w * (y - xs[ch]);
            }
            out[ch][i] = o;
        }
        p->tick++;
    }
}
static unsigned cfx_gate_comp_latency(const struct cfx_processor *p) {
    (void)p;
    return 0u;
}
static const struct cfx_vtbl cfx_gate_comp_vtbl = {CFX_GATE_COMP, "gate_comp", sizeof(struct cfx_gate_comp), cfx_gate_comp_prepare, cfx_gate_comp_reset,
                                          cfx_gate_comp_set_parameter, cfx_gate_comp_process, cfx_gate_comp_latency};

static inline struct cfx_processor *cfx_gate_comp_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_gate_comp)) return NULL;
    struct cfx_gate_comp *e = (struct cfx_gate_comp *)mem;
    cfx_base_attach(&e->base, &cfx_gate_comp_vtbl);
    memset(&e->c, 0, sizeof e->c);
    return &e->base;
}

#endif /* CFX_GATE_COMP_H */
