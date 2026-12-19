/* Crush: bit and sample-rate reduction behind an input low-pass, with a dry/wet engage near the neutral centre.
 * Bipolar COLOR: from the neutral band outward the effect engages. Left of centre is a bit crusher (bit depth 16 -> 2, a
 * darkening input low-pass); right of centre is a digital crusher (bit depth 16 -> 5 plus sample-and-hold decimation up to
 * 12x with the input low-pass following the reduced rate). PARAM is the tone / bite: low = dark and smooth (the input
 * filter sits well below the folding frequency), high = bright and aliasing.
 *
 * Chain per channel: input clamp -> 4th-order Butterworth low-pass (shared helpers of cfx_filter.h) -> sample-and-hold on an
 * integer phase accumulator -> integer quantizer -> crossfade with the dry input. The quantizer works on a 16-bit integer
 * representation: scale to int32, add the offset, round and mask away the low bits with integer shifts, scale back. At a
 * whole number of bits the result is exact; between two depths the two exact quantizations are crossfaded, so the amount
 * moves without steps. No dither (off by design: the grit is the effect, and dither would add a noise floor under the
 * quiet parts). Everything is deterministic and identical on armhf and arm64.
 *
 * Tables and the reasoning are in params/crush.md. */
#ifndef CFX_CRUSH_H
#define CFX_CRUSH_H

#include "cfx_prim.h"
#include "cfx_filter.h"

/* ---- every tunable number ---- */
/* knob distance a (0 = band edge, 1 = end stop) to bit depth, per side */
static const float cfx_crs_bits_l[] = {0.00f, 16.0f, 0.15f, 12.5f, 0.35f, 9.0f, 0.60f, 6.0f, 0.80f, 4.0f, 1.00f, 2.0f};
static const float cfx_crs_bits_r[] = {0.00f, 16.0f, 0.20f, 14.0f, 0.50f, 10.0f, 0.80f, 7.0f, 1.00f, 5.0f};
#define CFX_CRS_BITS_L_N 6u
#define CFX_CRS_BITS_R_N 5u
/* sample-and-hold ratio R (right side only): the held sample is renewed every R samples (fractional ratios allowed) */
static const float cfx_crs_rate_r[] = {0.00f, 1.0f, 0.20f, 1.0f, 0.50f, 2.5f, 0.80f, 6.0f, 1.00f, 12.0f};
#define CFX_CRS_RATE_R_N 5u
/* input low-pass cutoff before the tone control, Hz */
static const float cfx_crs_fc_l[] = {0.00f, 20000.0f, 0.30f, 14000.0f, 0.60f, 9000.0f, 1.00f, 5000.0f};
static const float cfx_crs_fc_r[] = {0.00f, 20000.0f, 0.50f, 18000.0f, 1.00f, 14000.0f};
#define CFX_CRS_FC_L_N 4u
#define CFX_CRS_FC_R_N 3u
#define CFX_CRS_TONE_OCT 3.5f      /* PARAM 0 .. 1 moves the cutoff by this many octaves, centred on 0.5 */
#define CFX_CRS_FC_MIN 150.0f
#define CFX_CRS_BAND_LO 127        /* neutral band: codes 127 and 128 */
#define CFX_CRS_BAND_HI 128
#define CFX_CRS_MIX_A 0.08f        /* the wet signal is fully in at this knob distance */
#define CFX_CRS_TAU_AMT 0.020f     /* seconds, the smoothed signed amount */
#define CFX_CRS_TAU_TONE 0.025f
#define CFX_CRS_FULL_BITS 16u
#define CFX_CRS_SETTLE 5.0e-5f     /* a smoothed amount this close to the neutral centre lands on it (-120 dB effect) */
#define CFX_CRS_ONE 65536u         /* sample-and-hold accumulator unit */

/* The integer quantizer: x (clamped to +-1) to a 16-bit integer, round to `bits` significant bits, back to float. */
static inline int32_t cfx_crs_to_int(float x) {
    float s = x * 32768.0f;
    if (!(s > -32768.0f)) s = -32768.0f; /* also catches NaN */
    if (s > 32768.0f) s = 32768.0f;
    return (int32_t)cfx_floorf(s + 0.5f);
}
static inline int32_t cfx_crs_mask(int32_t i, unsigned bits) {
    unsigned drop = CFX_CRS_FULL_BITS - bits;
    if (drop == 0u) return i;
    uint32_t u = (uint32_t)(i + 32768);          /* 0 .. 65536, non-negative so the shifts are plain */
    u = ((u + (1u << (drop - 1u))) >> drop) << drop;
    return (int32_t)u - 32768;
}
static inline float cfx_crs_quant(float x, unsigned bits) { return (float)cfx_crs_mask(cfx_crs_to_int(x), bits) * (1.0f / 32768.0f); }
/* Fractional depth: the two neighbouring exact depths crossfaded. */
static inline float cfx_crs_quant_f(float x, unsigned lo, float frac) {
    int32_t i = cfx_crs_to_int(x);
    float a = (float)cfx_crs_mask(i, lo) * (1.0f / 32768.0f);
    if (frac <= 0.0f || lo >= CFX_CRS_FULL_BITS) return a;
    float b = (float)cfx_crs_mask(i, lo + 1u) * (1.0f / 32768.0f);
    return a + frac * (b - a);
}

struct cfx_crush {
    struct cfx_processor base;
    struct cfx_sm amt, tone;
    struct cfx_flt_co lp1, lp2;
    float last_amt, last_tone;
    float mix, bits_frac;
    unsigned bits_lo, coef_ok, right;
    uint32_t inc, acc;
    float hold[2];
    struct cfx_flt_st st[2][2];
};

static void cfx_crush_retarget(struct cfx_crush *c) {
    float b = cfx_bipolar8(cfx_ctl8(c->base.param[CFX_P_COLOR]), CFX_CRS_BAND_LO, CFX_CRS_BAND_HI);
    cfx_sm_set(&c->amt, b);
    cfx_sm_set(&c->tone, c->base.param[CFX_P_PARAM]);
    /* Tone is inaudible while the amount is 0 (dry): it takes its value at once, so engaging does not depend on history. */
    if (c->amt.y == 0.0f) cfx_sm_snap(&c->tone);
}
static void cfx_crush_clear(struct cfx_crush *c) {
    memset(c->st, 0, sizeof c->st);
    c->hold[0] = c->hold[1] = 0.0f;
    c->acc = 0u;
    c->coef_ok = 0u;
}
static int cfx_crush_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_crush *c = (struct cfx_crush *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    cfx_sm_init(&c->amt, 0.0f, CFX_CRS_TAU_AMT, rate);
    cfx_sm_init(&c->tone, 0.5f, CFX_CRS_TAU_TONE, rate);
    cfx_crush_clear(c);
    cfx_crush_retarget(c);
    return 0;
}
static void cfx_crush_reset(struct cfx_processor *p) {
    cfx_base_reset(p);
    if (p->rate) cfx_crush_clear((struct cfx_crush *)p);
}
static void cfx_crush_set_parameter(struct cfx_processor *p, int id, float v) {
    if (!cfx_base_set(p, id, v)) return;
    if (p->rate && (id == CFX_P_COLOR || id == CFX_P_PARAM)) cfx_crush_retarget((struct cfx_crush *)p);
}

/* Everything that depends only on the smoothed amount and tone. */
static void cfx_crush_coefs(struct cfx_crush *c, float b, float tone) {
    unsigned rate = c->base.rate;
    float a = cfx_clampf(cfx_absf(b), 0.0f, 1.0f);
    c->right = b > 0.0f;
    float bits, ratio = 1.0f, fc;
    if (c->right) {
        bits = cfx_pwl(cfx_crs_bits_r, CFX_CRS_BITS_R_N, a);
        ratio = cfx_pwl(cfx_crs_rate_r, CFX_CRS_RATE_R_N, a);
        fc = cfx_pwl(cfx_crs_fc_r, CFX_CRS_FC_R_N, a);
    } else {
        bits = cfx_pwl(cfx_crs_bits_l, CFX_CRS_BITS_L_N, a);
        fc = cfx_pwl(cfx_crs_fc_l, CFX_CRS_FC_L_N, a);
    }
    float fold = 0.5f * (float)rate / ratio; /* the folding frequency of the reduced rate */
    if (fold < fc) fc = fold;
    c->mix = cfx_smoothstep(a * (1.0f / CFX_CRS_MIX_A));
    /* The tone control acts only as far as the effect is engaged, so the warm filter at the neutral centre never depends on it. */
    fc *= cfx_exp2f((tone - 0.5f) * CFX_CRS_TONE_OCT * c->mix);
    fc = cfx_clampf(fc, CFX_CRS_FC_MIN, CFX_FLT_MAX_FC * (float)rate);
    float g = cfx_tan_pi(fc / (float)rate);
    cfx_flt_co_set(&c->lp1, g, CFX_FLT_Q1_BASE);
    cfx_flt_co_set(&c->lp2, g, CFX_FLT_Q_BUTTER);
    unsigned lo = (unsigned)cfx_floorf(bits);
    if (lo > CFX_CRS_FULL_BITS) lo = CFX_CRS_FULL_BITS;
    c->bits_lo = lo;
    c->bits_frac = bits - (float)lo;
    c->inc = (uint32_t)cfx_floorf((float)CFX_CRS_ONE / ratio + 0.5f);
    c->last_amt = b;
    c->last_tone = tone;
    c->coef_ok = 1u;
}

static void cfx_crush_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    if (frames == 0u) return; /* an empty call touches nothing (buffers may be NULL) */
    struct cfx_crush *c = (struct cfx_crush *)p;
    if (!p->rate) {
        cfx_copy_through(p, in, out, frames);
        return;
    }
    if (cfx_base_take_fresh(p)) {
        cfx_crush_retarget(c);
        cfx_sm_snap(&c->amt);
        cfx_sm_snap(&c->tone);
    }
    unsigned chans = p->channels;
    for (unsigned i = 0; i < frames; ++i) {
        float b = cfx_sm_step(&c->amt), tone = cfx_sm_step(&c->tone);
        if (c->amt.t == 0.0f && cfx_absf(b) < CFX_CRS_SETTLE) { /* far below anything audible: land exactly on dry */
            cfx_sm_snap(&c->amt);
            b = 0.0f;
        }
        if (!c->coef_ok || b != c->last_amt || tone != c->last_tone) cfx_crush_coefs(c, b, tone);
        c->acc += c->inc;
        int take = c->acc >= CFX_CRS_ONE;
        if (take) c->acc -= CFX_CRS_ONE;
        float m = c->mix;
        for (unsigned ch = 0; ch < chans; ++ch) {
            float x = cfx_in_guard(in[ch][i]); /* the one place the input is read: dry, neutral and wet all use the guarded value */
            float xf = cfx_clampf(x, -CFX_FLT_IN_CLAMP, CFX_FLT_IN_CLAMP);
            struct cfx_flt_st *s = c->st[ch];
            float y = cfx_flt_run(&c->lp1, &s[0], xf, 0, 0);
            y = cfx_flt_run(&c->lp2, &s[1], y, 0, 0);
            if (take) c->hold[ch] = y;
            float wet = cfx_crs_quant_f(c->hold[ch], c->bits_lo, c->bits_frac);
            out[ch][i] = m == 0.0f ? x : xf * (1.0f - m) + wet * m;
        }
    }
    p->tick += frames;
}
static unsigned cfx_crush_latency(const struct cfx_processor *p) {
    (void)p;
    return 0u;
}
static const struct cfx_vtbl cfx_crush_vtbl = {CFX_CRUSH, "crush", sizeof(struct cfx_crush), cfx_crush_prepare, cfx_crush_reset,
                                          cfx_crush_set_parameter, cfx_crush_process, cfx_crush_latency};

static inline struct cfx_processor *cfx_crush_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_crush)) return NULL;
    struct cfx_crush *e = (struct cfx_crush *)mem;
    cfx_base_attach(&e->base, &cfx_crush_vtbl);
    return &e->base;
}

#endif /* CFX_CRUSH_H */
