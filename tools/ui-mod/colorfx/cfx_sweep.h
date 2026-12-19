/* Sweep: a DJ-mixer band-pass sweep. Two independent resonant filters per channel, a high-pass (the lower window edge) and
 * a low-pass (the upper window edge), each with its own coefficients and state, run in series and form a travelling window.
 * Bipolar COLOR with a neutral band (codes 127..128, bit-exact dry): right of it the high-pass edge climbs while the low-pass
 * edge closes in behind it, so the window narrows towards an airy top end; left of it the low-pass edge falls and the
 * high-pass edge follows, narrowing the window towards a low rumble end. PARAM sets the window width and, with it, the
 * resonance (wide and flat at 0, narrow and resonant at 1), default 0.5. Curves, ranges and the reasoning are in params/sweep.md.
 *
 * Per channel: input copy xf (the dry path, kept for the crossfade so dry and filtered paths line up sample for sample)
 * -> HP (TPT state-variable stage) -> LP (TPT stage) -> level compensation -> soft limiter -> crossfade with xf. Both
 * filters run all the time ("warm"), so moving the knob through the centre hands over without a click: the inactive
 * edge simply sits at its open position (HP at 20 Hz, LP at 20 kHz). The wet signal is crossfaded in over the first few
 * codes beside the neutral band; inside the band the output is the dry input, bit for bit.
 *
 * Cutoffs move in the log-frequency domain: each edge has its own one-pole smoother (octaves above 20 Hz) evaluated on the
 * CFX_COEF_BLOCK lattice keyed to base.tick; the coefficients of both filters, the compensation gain and the wet share are
 * interpolated linearly between lattice ticks (see cfx_lat.h). A fast knob move leaves no steps and the result does not
 * depend on the host block size. */
#ifndef CFX_SWEEP_H
#define CFX_SWEEP_H

#include "cfx_lat.h"

/* ---- every tunable number ---- */
#define CFX_SW_BAND_LO 127        /* neutral band: codes 127 and 128 */
#define CFX_SW_BAND_HI 128
#define CFX_SW_MIX_U 0.06f        /* the wet signal is fully in at this knob distance */
#define CFX_SW_CLOSE_U 0.80f      /* the second edge has closed in to the window width at this knob distance */
#define CFX_SW_O_TOP 9.966f       /* open low-pass: 20 kHz (octaves above 20 Hz) */
#define CFX_SW_OCT_BASE_HZ 20.0f
#define CFX_SW_MAX_FC 0.45f       /* cutoff never above this share of the sample rate */
/* Knob distance u (0 = edge of the neutral band, 1 = end stop) to the leading edge, in octaves above 20 Hz.
 * Right, high-pass: 20 Hz, 49 Hz, 184 Hz, 780 Hz, 2.9 kHz, 7.3 kHz.  Left, low-pass: 20 kHz, 10 kHz, 4 kHz, 680 Hz, 270 Hz, 150 Hz. */
static const float cfx_sw_hp_tab[] = {0.00f, 0.00f, 0.12f, 1.30f, 0.30f, 3.20f, 0.55f, 5.30f, 0.80f, 7.20f, 1.00f, 8.55f};
static const float cfx_sw_lp_tab[] = {0.00f, 9.966f, 0.12f, 9.00f, 0.30f, 7.30f, 0.55f, 5.10f, 0.80f, 3.70f, 1.00f, 2.90f};
#define CFX_SW_EDGE_N 6u
/* PARAM to the window width in octaves (leading edge to trailing edge once closed in) and to the resonance Q of both edges. */
static const float cfx_sw_w_tab[] = {0.00f, 5.00f, 0.25f, 3.40f, 0.50f, 2.20f, 0.75f, 1.40f, 1.00f, 0.90f};
static const float cfx_sw_q_tab[] = {0.00f, 0.60f, 0.25f, 0.70f, 0.50f, 0.80f, 0.75f, 0.98f, 1.00f, 1.15f};
#define CFX_SW_PAR_N 5u
#define CFX_SW_Q_FLAT 0.7071f     /* Butterworth: the resonance excess is measured from here */
#define CFX_SW_TAU_CUT 0.018f     /* seconds: both edges (octave domain) */
#define CFX_SW_TAU_RES 0.020f
#define CFX_SW_TAU_MIX 0.006f
#define CFX_SW_BASS_FLOOR 0.45f   /* resonance share left at the lowest cutoffs (bass stays under control) */
#define CFX_SW_BASS_OCT 3.9f      /* ... rising to the full share at 300 Hz */
/* Level compensation. A model of the long-term energy of dance music: the cumulative share of the energy below each octave
 * edge (o = octaves above 20 Hz, 0 = 20 Hz, 10 = 20 kHz). The share the window lets through, P, sets the wet gain P^-COMP_EXP
 * (amplitude; 0.5 would be full compensation), so a narrow or top-end window is not quiet and a wide one is left alone. */
static const float cfx_sw_spec_tab[] = {0.0f, 0.00f, 1.0f, 0.04f, 2.0f, 0.24f, 3.0f, 0.52f, 4.0f, 0.69f, 5.0f, 0.80f, 6.0f, 0.87f, 7.0f, 0.92f, 8.0f, 0.96f, 9.0f, 0.99f, 10.0f, 1.00f};
#define CFX_SW_SPEC_N 11u
#define CFX_SW_COMP_EXP 0.30f
#define CFX_SW_COMP_RES 0.7f      /* wet gain / (1 + this x the larger resonance excess): a resonant window is not louder */
#define CFX_SW_COMP_FLOOR 0.03f   /* share used at the least (a window over empty spectrum) */
#define CFX_SW_COMP_MAX 2.4f      /* wet gain never above this (+7.6 dB) ... */
#define CFX_SW_PEAK_MAX 2.2f      /* ... and never so much that the estimated response peak exceeds this (+6.8 dB): resonant, not harsh */
#define CFX_SW_OUT_KNEE 1.0f      /* soft limiter on the wet output */
#define CFX_SW_OUT_CEIL 2.0f

#define CFX_SW_NV 10u             /* interpolated values: hp a1 a2 a3 k, lp a1 a2 a3 k, gain, mix */
enum { CFX_SW_HP = 0, CFX_SW_LP = 4, CFX_SW_GAIN = 8, CFX_SW_MIX = 9 };

struct cfx_sweep {
    struct cfx_processor base;
    struct cfx_lsm o_hp, o_lp, res, mix; /* edge positions (octaves), Q, wet share */
    struct cfx_lat c;
    unsigned ready;
    unsigned resnap;                     /* edges and Q were snapped while the wet share was 0: the filters follow at the next lattice tick */
    float st[2][4];                      /* per channel: hp ic1 ic2, lp ic1 ic2 */
};

static inline float cfx_sw_lim(float x) {
    float a = cfx_absf(x);
    if (a <= CFX_SW_OUT_KNEE) return x;
    float y = CFX_SW_OUT_KNEE + (CFX_SW_OUT_CEIL - CFX_SW_OUT_KNEE) * cfx_tanhf((a - CFX_SW_OUT_KNEE) / (CFX_SW_OUT_CEIL - CFX_SW_OUT_KNEE));
    return x < 0.0f ? -y : y;
}
/* Octaves above 20 Hz to the g of the TPT filter, with the cutoff clamped below CFX_SW_MAX_FC * rate. */
static inline float cfx_sw_g(float oct, unsigned rate) {
    float fc = CFX_SW_OCT_BASE_HZ * cfx_exp2f(oct);
    float top = CFX_SW_MAX_FC * (float)rate;
    if (fc > top) fc = top;
    return cfx_tan_pi(fc / (float)rate);
}

static void cfx_sweep_retarget(struct cfx_sweep *f) {
    int code = cfx_ctl8(f->base.param[CFX_P_COLOR]);
    float b = cfx_bipolar8(code, CFX_SW_BAND_LO, CFX_SW_BAND_HI);
    float u = cfx_absf(b);
    float w = cfx_pwl(cfx_sw_w_tab, CFX_SW_PAR_N, f->base.param[CFX_P_PARAM]);
    float oh = 0.0f, ol = CFX_SW_O_TOP;
    if (b != 0.0f) {
        float s = cfx_smoothstep(u * (1.0f / CFX_SW_CLOSE_U)); /* how far the second edge has closed in */
        if (b > 0.0f) {
            oh = cfx_pwl(cfx_sw_hp_tab, CFX_SW_EDGE_N, u);
            float want = cfx_minf(CFX_SW_O_TOP, oh + w);
            ol = CFX_SW_O_TOP - s * (CFX_SW_O_TOP - want);
        } else {
            ol = cfx_pwl(cfx_sw_lp_tab, CFX_SW_EDGE_N, u);
            oh = s * cfx_maxf(0.0f, ol - w);
        }
    }
    cfx_lsm_set(&f->o_hp, oh);
    cfx_lsm_set(&f->o_lp, ol);
    cfx_lsm_set(&f->mix, cfx_smoothstep(u * (1.0f / CFX_SW_MIX_U)));
    cfx_lsm_set(&f->res, cfx_pwl(cfx_sw_q_tab, CFX_SW_PAR_N, f->base.param[CFX_P_PARAM]));
    /* While the wet share is still 0 the edges are inaudible, so they take their values at once: the first move out of the
     * neutral band then does not depend on where they were before (reset, rate change, history). */
    if (f->mix.s.y == 0.0f) {
        cfx_lsm_snap(&f->o_hp);
        cfx_lsm_snap(&f->o_lp);
        cfx_lsm_snap(&f->res);
        f->resnap = 1u;
    }
}

static void cfx_sw_co(float *v, float g, float q) {
    float k = 1.0f / q;
    v[0] = 1.0f / (1.0f + g * (g + k));
    v[1] = g * v[0];
    v[2] = g * v[1];
    v[3] = k;
}
/* Coefficients for the smoothed edge positions, resonance and wet share. */
static void cfx_sweep_coefs(const struct cfx_sweep *f, float oh, float ol, float q, float mix, float *v) {
    unsigned rate = f->base.rate;
    float excess = q - CFX_SW_Q_FLAT;
    /* The resonance belongs to an edge that is working: an open edge stays flat, and the bass end gets less of it. */
    float act_hp = cfx_smoothstep((oh - 0.3f) * (1.0f / 1.2f));
    float act_lp = 1.0f - cfx_smoothstep(ol - 8.6f);
    float s_hp = CFX_SW_BASS_FLOOR + (1.0f - CFX_SW_BASS_FLOOR) * cfx_clampf(oh * (1.0f / CFX_SW_BASS_OCT), 0.0f, 1.0f);
    float s_lp = CFX_SW_BASS_FLOOR + (1.0f - CFX_SW_BASS_FLOOR) * cfx_clampf(ol * (1.0f / CFX_SW_BASS_OCT), 0.0f, 1.0f);
    cfx_sw_co(v + CFX_SW_HP, cfx_sw_g(oh, rate), CFX_SW_Q_FLAT + excess * act_hp * s_hp);
    cfx_sw_co(v + CFX_SW_LP, cfx_sw_g(ol, rate), CFX_SW_Q_FLAT + excess * act_lp * s_lp);
    float share = cfx_maxf(cfx_pwl(cfx_sw_spec_tab, CFX_SW_SPEC_N, ol) - cfx_pwl(cfx_sw_spec_tab, CFX_SW_SPEC_N, oh), CFX_SW_COMP_FLOOR);
    float gc = cfx_minf(cfx_exp2f(-CFX_SW_COMP_EXP * cfx_log2f(share)), CFX_SW_COMP_MAX);
    /* Estimated response peak of the two edges (just inside each edge, and the middle of the window): the gain is held
     * back so that the peak stays under CFX_SW_PEAK_MAX. */
    float eh = excess * act_hp * s_hp, el = excess * act_lp * s_lp;
    gc /= 1.0f + CFX_SW_COMP_RES * cfx_maxf(cfx_maxf(eh, el), 0.0f);
    float kh = 1.0f / (CFX_SW_Q_FLAT + eh), kl = 1.0f / (CFX_SW_Q_FLAT + el);
    float gh = cfx_sw_g(oh, rate), gl = cfx_sw_g(ol, rate);
    float peak = 0.0f;
    for (unsigned i = 0; i < 3u; ++i) {
        float o = i == 0u ? oh + 0.15f : (i == 1u ? 0.5f * (oh + ol) : ol - 0.15f);
        float th = cfx_sw_g(o, rate);
        float wh = th / gh, wl = th / gl;
        float wh2 = wh * wh, wl2 = wl * wl;
        float hp2 = wh2 * wh2 / ((1.0f - wh2) * (1.0f - wh2) + kh * kh * wh2);
        float lp2 = 1.0f / ((1.0f - wl2) * (1.0f - wl2) + kl * kl * wl2);
        peak = cfx_maxf(peak, cfx_sqrtf(hp2 * lp2));
    }
    if (peak * gc > CFX_SW_PEAK_MAX) gc = CFX_SW_PEAK_MAX / peak;
    v[CFX_SW_GAIN] = gc;
    v[CFX_SW_MIX] = mix;
}

static void cfx_sweep_clear(struct cfx_sweep *f) {
    memset(f->st, 0, sizeof f->st);
    f->ready = 0u;
}
static void cfx_sweep_snap(struct cfx_sweep *f) {
    cfx_sweep_retarget(f);
    f->resnap = 0u;
    cfx_lsm_snap(&f->o_hp);
    cfx_lsm_snap(&f->o_lp);
    cfx_lsm_snap(&f->res);
    cfx_lsm_snap(&f->mix);
    cfx_sweep_coefs(f, f->o_hp.s.y, f->o_lp.s.y, f->res.s.y, f->mix.s.y, f->c.nxt);
    cfx_lat_snap(&f->c, CFX_SW_NV);
    f->ready = 1u;
}
static int cfx_sweep_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_sweep *f = (struct cfx_sweep *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    memset((char *)f + sizeof f->base, 0, sizeof *f - sizeof f->base);
    cfx_lsm_init(&f->o_hp, 0.0f, CFX_SW_TAU_CUT, rate);
    cfx_lsm_init(&f->o_lp, CFX_SW_O_TOP, CFX_SW_TAU_CUT, rate);
    cfx_lsm_init(&f->res, 0.95f, CFX_SW_TAU_RES, rate);
    cfx_lsm_init(&f->mix, 0.0f, CFX_SW_TAU_MIX, rate);
    cfx_sweep_clear(f);
    cfx_sweep_retarget(f);
    return 0;
}
static void cfx_sweep_reset(struct cfx_processor *p) {
    cfx_base_reset(p);
    if (p->rate) cfx_sweep_clear((struct cfx_sweep *)p);
}
static void cfx_sweep_set_parameter(struct cfx_processor *p, int id, float v) {
    if (!cfx_base_set(p, id, v)) return;
    if (p->rate && (id == CFX_P_COLOR || id == CFX_P_PARAM)) cfx_sweep_retarget((struct cfx_sweep *)p);
}

static void cfx_sweep_node(struct cfx_sweep *f) {
    cfx_lat_begin(&f->c, CFX_SW_NV);
    int force = 0;
    if (f->resnap) {
        /* The filters take the snapped edges and Q at once (the wet share is still 0 or only just rising), which makes the
         * first move out of the neutral band independent of where the edges were before. */
        float v[CFX_SW_NV];
        cfx_sweep_coefs(f, f->o_hp.s.y, f->o_lp.s.y, f->res.s.y, f->mix.s.y, v);
        for (unsigned i = 0; i < CFX_SW_GAIN; ++i) f->c.cur[i] = f->c.nxt[i] = v[i];
        f->resnap = 0u;
        force = 1;
    }
    if (!force && f->ready && !cfx_lsm_moving(&f->o_hp) && !cfx_lsm_moving(&f->o_lp) && !cfx_lsm_moving(&f->res) && !cfx_lsm_moving(&f->mix)) {
        cfx_lat_hold(&f->c, CFX_SW_NV);
        return;
    }
    float oh = cfx_lsm_advance(&f->o_hp), ol = cfx_lsm_advance(&f->o_lp), q = cfx_lsm_advance(&f->res), m = cfx_lsm_advance(&f->mix);
    cfx_sweep_coefs(f, oh, ol, q, m, f->c.nxt);
    cfx_lat_plan(&f->c, CFX_SW_NV);
    f->ready = 1u;
}

/* One TPT state-variable step; high selects the high-pass output (x - k v1 - v2), otherwise the low-pass (v2). */
static inline float cfx_sw_run(const float *co, float *s, float x, int high) {
    float v3 = x - s[1];
    float v1 = co[0] * s[0] + co[1] * v3;
    float v2 = s[1] + co[1] * s[0] + co[2] * v3;
    s[0] = cfx_flush(2.0f * v1 - s[0]);
    s[1] = cfx_flush(2.0f * v2 - s[1]);
    return high ? x - co[3] * v1 - v2 : v2;
}

static void cfx_sweep_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    if (frames == 0u) return; /* an empty call touches nothing (buffers may be NULL) */
    struct cfx_sweep *f = (struct cfx_sweep *)p;
    if (!p->rate) {
        cfx_copy_through(p, in, out, frames);
        return;
    }
    if (cfx_base_take_fresh(p)) cfx_sweep_snap(f);
    unsigned chans = p->channels;
    uint64_t t0 = p->tick;
    for (unsigned i = 0; i < frames; ++i) {
        if (((t0 + i) & (CFX_COEF_BLOCK - 1u)) == 0u) cfx_sweep_node(f);
        const float *c = f->c.cur;
        float gc = c[CFX_SW_GAIN], m = c[CFX_SW_MIX];
        for (unsigned ch = 0; ch < chans; ++ch) {
            float xf = cfx_in_guard(in[ch][i]); /* guarded once (NaN to 0, |x| over 64 clamped): the dry copy and the filter input */
            float y = cfx_sw_run(c + CFX_SW_HP, f->st[ch], xf, 1);
            y = cfx_sw_run(c + CFX_SW_LP, f->st[ch] + 2, y, 0);
            float wet = cfx_sw_lim(y * gc);
            out[ch][i] = m == 0.0f ? xf : xf + m * (wet - xf);
        }
        cfx_lat_step(&f->c, CFX_SW_NV);
    }
    p->tick += frames;
}
static unsigned cfx_sweep_latency(const struct cfx_processor *p) {
    (void)p;
    return 0u;
}
static const struct cfx_vtbl cfx_sweep_vtbl = {CFX_SWEEP, "sweep", sizeof(struct cfx_sweep), cfx_sweep_prepare, cfx_sweep_reset,
                                          cfx_sweep_set_parameter, cfx_sweep_process, cfx_sweep_latency};

static inline struct cfx_processor *cfx_sweep_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_sweep)) return NULL;
    struct cfx_sweep *e = (struct cfx_sweep *)mem;
    cfx_base_attach(&e->base, &cfx_sweep_vtbl);
    return &e->base;
}

#endif /* CFX_SWEEP_H */
