/* Noise: a DJ-mixer noise riser. A deterministic white-noise oscillator is band-pass filtered by a resonant IirFilter (a
 * TPT state-variable band-pass whose centre frequency and Q follow the controls) and added to the input through a smoothed
 * gain; the input ducks slightly as the noise grows. Bipolar COLOR with a neutral band (codes 127..128, bit-exact dry):
 * right of it a rising sweep noise (band centre climbs from a low rumble to bright hiss, level rises), left of it a darker,
 * wide, band-limited wash. PARAM is the filter resonance (band width), 0..1, default 0.5. Every number is in the tables and
 * defines below; the curves, the gain law and the level table are in params/noise.md.
 *
 * Per channel: xorshift32 (own seed per channel, restarts on prepare and reset) -> unit-variance uniform white noise ->
 * band-pass v1 (peak gain 1) x normalisation so the filtered noise has the calibrated RMS whatever the centre and Q ->
 * smoothed noise gain -> soft limiter -> out = duck * input + noise. The normalisation is exact: the white-noise power gain
 * of the bilinear band-pass is k g / (1 + g^2 + g k) (g = tan(pi fc / rate), k = 1 / Q).
 *
 * Controls go through one-pole smoothers (fixed times in seconds) evaluated on the CFX_COEF_BLOCK lattice keyed to base.tick;
 * the filter coefficients and both gains are interpolated linearly between lattice ticks (see cfx_lat.h), so a fast knob
 * move leaves no steps and the output does not depend on the host block size. */
#ifndef CFX_NOISE_H
#define CFX_NOISE_H

#include "cfx_lat.h"

/* ---- every tunable number ---- */
#define CFX_NZ_BAND_LO 127      /* neutral band: codes 127 and 128 */
#define CFX_NZ_BAND_HI 128
#define CFX_NZ_FADE_U 0.06f     /* the noise is fully faded in at this knob distance (about 8 codes) */
/* Level of the added noise in dBFS RMS (after the band-pass), by knob distance u (0 = edge of the neutral band, 1 = end stop).
 * Right side (rising sweep) and left side (dark wash). The fade-in over the first CFX_NZ_FADE_U multiplies these. */
static const float cfx_nz_lvl_r_tab[] = {0.00f, -54.0f, 0.10f, -47.0f, 0.25f, -39.5f, 0.50f, -29.0f, 0.75f, -21.0f, 1.00f, -15.0f};
static const float cfx_nz_lvl_l_tab[] = {0.00f, -54.0f, 0.10f, -47.0f, 0.25f, -39.5f, 0.50f, -30.0f, 0.75f, -22.5f, 1.00f, -16.5f};
#define CFX_NZ_LVL_N 6u
/* Input gain in dB (the duck), by u: 0 dB at the neutral band down to -7 dB at the end stop. */
static const float cfx_nz_duck_tab[] = {0.00f, 0.00f, 0.10f, -0.15f, 0.25f, -1.00f, 0.50f, -3.00f, 0.75f, -5.00f, 1.00f, -7.00f};
#define CFX_NZ_DUCK_N 6u
/* Band centre in octaves above 20 Hz (o = log2(fc / 20)). Right: 80, 300 Hz, 1.5, 5, 13 kHz. Left: 80, 150, 300 Hz. */
static const float cfx_nz_fc_r_tab[] = {0.00f, 2.000f, 0.25f, 3.907f, 0.50f, 6.229f, 0.75f, 7.966f, 1.00f, 9.344f};
static const float cfx_nz_fc_l_tab[] = {0.00f, 2.000f, 0.50f, 2.907f, 1.00f, 3.907f};
#define CFX_NZ_FC_R_N 5u
#define CFX_NZ_FC_L_N 3u
/* PARAM to the Q of the band-pass: wide hiss at 0, narrow whistling band at 1. */
static const float cfx_nz_q_tab[] = {0.00f, 0.45f, 0.25f, 0.70f, 0.50f, 1.00f, 0.75f, 2.40f, 1.00f, 8.00f};
#define CFX_NZ_Q_N 5u
#define CFX_NZ_Q_LEFT 0.55f     /* the wash widens: the Q is scaled down to this share at the left end stop */
#define CFX_NZ_Q_MIN 0.25f
#define CFX_NZ_MAX_FC 0.45f     /* centre never above this share of the sample rate */
#define CFX_NZ_OCT_BASE_HZ 20.0f
#define CFX_NZ_TAU_FC 0.025f    /* seconds: centre (octave domain) and Q */
#define CFX_NZ_TAU_Q 0.025f
#define CFX_NZ_TAU_GAIN 0.012f  /* noise gain and input duck */
#define CFX_NZ_LIM_KNEE 0.9f    /* soft limiter on the noise (identity up to the knee): a hard bound on the added noise */
#define CFX_NZ_LIM_CEIL 1.4f
#define CFX_NZ_SEED0 0x1f123bb5u
#define CFX_NZ_SEED1 0x6c078965u
#define CFX_NZ_WARMUP 32u
#define CFX_NZ_UNIT 1.7320508f  /* sqrt(3): uniform [-1, 1) to unit variance */

#define CFX_NZ_NV 6u            /* interpolated values: a1 a2 a3 norm gain duck */
enum { CFX_NZ_A1, CFX_NZ_A2, CFX_NZ_A3, CFX_NZ_NORM, CFX_NZ_GAIN, CFX_NZ_DUCK };

struct cfx_noise {
    struct cfx_processor base;
    struct cfx_lsm o, q, gain, duck; /* centre (octaves), Q, noise gain (linear), input gain (linear) */
    struct cfx_lat c;
    unsigned ready;                  /* coefficients valid */
    unsigned resnap;                 /* centre and Q were snapped while silent: the filter coefficients follow at the next lattice tick */
    uint32_t seed[2];
    float ic1[2], ic2[2];            /* band-pass state per channel */
};

/* Noise level and duck for knob distance u, and the band centre and Q scale for the side. */
static float cfx_nz_soft(float x) {
    float a = cfx_absf(x);
    if (a <= CFX_NZ_LIM_KNEE) return x;
    float y = CFX_NZ_LIM_KNEE + (CFX_NZ_LIM_CEIL - CFX_NZ_LIM_KNEE) * cfx_tanhf((a - CFX_NZ_LIM_KNEE) / (CFX_NZ_LIM_CEIL - CFX_NZ_LIM_KNEE));
    return x < 0.0f ? -y : y;
}

static void cfx_noise_retarget(struct cfx_noise *f) {
    float b = cfx_bipolar8(cfx_ctl8(f->base.param[CFX_P_COLOR]), CFX_NZ_BAND_LO, CFX_NZ_BAND_HI);
    float u = cfx_absf(b);
    float gain = 0.0f, duck = 1.0f, o = cfx_nz_fc_r_tab[1], qs = 1.0f;
    if (b != 0.0f) {
        int left = b < 0.0f;
        float db = cfx_pwl(left ? cfx_nz_lvl_l_tab : cfx_nz_lvl_r_tab, CFX_NZ_LVL_N, u);
        gain = cfx_smoothstep(u * (1.0f / CFX_NZ_FADE_U)) * cfx_db2lin(db);
        duck = cfx_db2lin(cfx_pwl(cfx_nz_duck_tab, CFX_NZ_DUCK_N, u));
        o = left ? cfx_pwl(cfx_nz_fc_l_tab, CFX_NZ_FC_L_N, u) : cfx_pwl(cfx_nz_fc_r_tab, CFX_NZ_FC_R_N, u);
        if (left) qs = cfx_lerp(1.0f, CFX_NZ_Q_LEFT, u);
    }
    float q = cfx_pwl(cfx_nz_q_tab, CFX_NZ_Q_N, f->base.param[CFX_P_PARAM]) * qs;
    cfx_lsm_set(&f->gain, gain);
    cfx_lsm_set(&f->duck, duck);
    cfx_lsm_set(&f->o, o);
    cfx_lsm_set(&f->q, q);
    /* While no noise is audible the band follows the knob at once: the first move out of the neutral band then does not
     * depend on where the band or PARAM were before (reset, rate change, history). */
    if (f->gain.s.y == 0.0f) {
        cfx_lsm_snap(&f->o);
        cfx_lsm_snap(&f->q);
        f->resnap = 1u;
    }
}

/* Coefficients for the smoothed values: v[] = a1 a2 a3 norm gain duck. */
static void cfx_noise_coefs(const struct cfx_noise *f, float o, float q, float gain, float duck, float *v) {
    unsigned rate = f->base.rate;
    float fc = CFX_NZ_OCT_BASE_HZ * cfx_exp2f(o);
    float top = CFX_NZ_MAX_FC * (float)rate;
    if (fc > top) fc = top;
    float g = cfx_tan_pi(fc / (float)rate);
    float k = 1.0f / (q > CFX_NZ_Q_MIN ? q : CFX_NZ_Q_MIN);
    v[CFX_NZ_A1] = 1.0f / (1.0f + g * (g + k));
    v[CFX_NZ_A2] = g * v[CFX_NZ_A1];
    v[CFX_NZ_A3] = g * v[CFX_NZ_A2];
    v[CFX_NZ_NORM] = cfx_sqrtf(k * (1.0f + g * g + g * k) / g); /* k / sqrt(power gain of the unity-peak band-pass) */
    v[CFX_NZ_GAIN] = gain;
    v[CFX_NZ_DUCK] = duck;
}

static void cfx_noise_clear(struct cfx_noise *f) {
    f->seed[0] = CFX_NZ_SEED0;
    f->seed[1] = CFX_NZ_SEED1;
    for (unsigned ch = 0; ch < 2u; ++ch) {
        for (unsigned i = 0; i < CFX_NZ_WARMUP; ++i) (void)cfx_rng_next(&f->seed[ch]);
        f->ic1[ch] = f->ic2[ch] = 0.0f;
    }
    f->ready = 0u;
}
static void cfx_noise_snap(struct cfx_noise *f) {
    cfx_noise_retarget(f);
    f->resnap = 0u;
    cfx_lsm_snap(&f->o);
    cfx_lsm_snap(&f->q);
    cfx_lsm_snap(&f->gain);
    cfx_lsm_snap(&f->duck);
    cfx_noise_coefs(f, f->o.s.y, f->q.s.y, f->gain.s.y, f->duck.s.y, f->c.nxt);
    cfx_lat_snap(&f->c, CFX_NZ_NV);
    f->ready = 1u;
}
static int cfx_noise_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_noise *f = (struct cfx_noise *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    memset((char *)f + sizeof f->base, 0, sizeof *f - sizeof f->base);
    cfx_lsm_init(&f->o, cfx_nz_fc_r_tab[1], CFX_NZ_TAU_FC, rate);
    cfx_lsm_init(&f->q, 1.0f, CFX_NZ_TAU_Q, rate);
    cfx_lsm_init(&f->gain, 0.0f, CFX_NZ_TAU_GAIN, rate);
    cfx_lsm_init(&f->duck, 1.0f, CFX_NZ_TAU_GAIN, rate);
    cfx_noise_clear(f);
    cfx_noise_retarget(f);
    return 0;
}
static void cfx_noise_reset(struct cfx_processor *p) {
    cfx_base_reset(p);
    if (p->rate) cfx_noise_clear((struct cfx_noise *)p);
}
static void cfx_noise_set_parameter(struct cfx_processor *p, int id, float v) {
    if (!cfx_base_set(p, id, v)) return;
    if (p->rate && (id == CFX_P_COLOR || id == CFX_P_PARAM)) cfx_noise_retarget((struct cfx_noise *)p);
}

/* The lattice tick: the segment that starts here runs from the coefficients planned at the previous tick to those of the
 * smoothers 16 samples ahead. */
static void cfx_noise_node(struct cfx_noise *f) {
    cfx_lat_begin(&f->c, CFX_NZ_NV);
    int force = 0;
    if (f->resnap) {
        /* The band-pass takes the snapped centre and Q at once (no noise is running, so nothing is heard), which makes the
         * start of the noise independent of the Q and centre it had before. */
        float v[CFX_NZ_NV];
        cfx_noise_coefs(f, f->o.s.y, f->q.s.y, f->gain.s.y, f->duck.s.y, v);
        for (unsigned i = CFX_NZ_A1; i <= CFX_NZ_NORM; ++i) f->c.cur[i] = f->c.nxt[i] = v[i];
        f->resnap = 0u;
        force = 1;
    }
    if (!force && f->ready && !cfx_lsm_moving(&f->o) && !cfx_lsm_moving(&f->q) && !cfx_lsm_moving(&f->gain) && !cfx_lsm_moving(&f->duck)) {
        cfx_lat_hold(&f->c, CFX_NZ_NV);
        return;
    }
    float o = cfx_lsm_advance(&f->o), q = cfx_lsm_advance(&f->q), g = cfx_lsm_advance(&f->gain), d = cfx_lsm_advance(&f->duck);
    cfx_noise_coefs(f, o, q, g, d, f->c.nxt);
    cfx_lat_plan(&f->c, CFX_NZ_NV);
    f->ready = 1u;
}

static void cfx_noise_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    if (frames == 0u) return; /* an empty call touches nothing (buffers may be NULL) */
    struct cfx_noise *f = (struct cfx_noise *)p;
    if (!p->rate) {
        cfx_copy_through(p, in, out, frames);
        return;
    }
    if (cfx_base_take_fresh(p)) cfx_noise_snap(f);
    unsigned chans = p->channels;
    uint64_t t0 = p->tick;
    for (unsigned i = 0; i < frames; ++i) {
        if (((t0 + i) & (CFX_COEF_BLOCK - 1u)) == 0u) cfx_noise_node(f);
        const float *c = f->c.cur;
        float gain = c[CFX_NZ_GAIN], duck = c[CFX_NZ_DUCK];
        for (unsigned ch = 0; ch < chans; ++ch) {
            float x = cfx_in_guard(in[ch][i]); /* guarded once: NaN to 0, |x| over 64 clamped; used on every path below */
            float w = cfx_rng_f(&f->seed[ch]) * CFX_NZ_UNIT; /* always drawn: the noise at a given tick never depends on the controls */
            if (gain == 0.0f) {
                /* no noise: the band-pass restarts from rest at the next engage */
                f->ic1[ch] = f->ic2[ch] = 0.0f;
                if (duck == 1.0f) out[ch][i] = x;
                else out[ch][i] = duck * x;
                continue;
            }
            float v3 = w - f->ic2[ch];
            float v1 = c[CFX_NZ_A1] * f->ic1[ch] + c[CFX_NZ_A2] * v3;
            float v2 = f->ic2[ch] + c[CFX_NZ_A2] * f->ic1[ch] + c[CFX_NZ_A3] * v3;
            f->ic1[ch] = cfx_flush(2.0f * v1 - f->ic1[ch]);
            f->ic2[ch] = cfx_flush(2.0f * v2 - f->ic2[ch]);
            float noise = cfx_nz_soft(v1 * c[CFX_NZ_NORM] * gain);
            out[ch][i] = duck * x + noise;
        }
        cfx_lat_step(&f->c, CFX_NZ_NV);
    }
    p->tick += frames;
}
static unsigned cfx_noise_latency(const struct cfx_processor *p) {
    (void)p;
    return 0u;
}
static const struct cfx_vtbl cfx_noise_vtbl = {CFX_NOISE, "noise", sizeof(struct cfx_noise), cfx_noise_prepare, cfx_noise_reset,
                                          cfx_noise_set_parameter, cfx_noise_process, cfx_noise_latency};

static inline struct cfx_processor *cfx_noise_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_noise)) return NULL;
    struct cfx_noise *e = (struct cfx_noise *)mem;
    cfx_base_attach(&e->base, &cfx_noise_vtbl);
    return &e->base;
}

#endif /* CFX_NOISE_H */
