/* Pioneer DJ Beat FX & Sound Color FX DSP emulations (#88).
 *
 * Header-only C11 for Engine's audio device callback: no allocation, no locks, no libm.
 * Real-time emulations of signature Pioneer DJ effects:
 *  - Spiral: pitch-shifting recirculation delay with soft saturation
 *  - Pitch Echo: dual harmonic octave/fifth pitch-shifted delay with 1st-order low-pass
 *  - Slip Roll: beat-slice circular loop repeater with 64-frame crossfade & background timeline
 *  - Dub Echo: Sound Color FX resonant bandpass + analog tape saturation echo
 *  - Space: Sound Color FX multi-tap delay + 3-stage allpass diffuser reverb
 *  - Jet / Jet Flanger (#195): swept comb with regeneration (Beat FX + Color FX Jet)
 *  - Filter: Sound Color FX bipolar 24 dB/oct resonant LPF/HPF (TPT-SVF)
 *  - Crush: Sound Color FX / Beat FX sample-rate decimation + bitcrush + bipolar resonant filter
 *  - Low Cut Echo: DJM-900NXS2/A9 crisp echo with 2-pole HPF low-cut feedback & air rolloff
 *  - Mobius Saw: DJM-900NXS2/A9 endless 4-octave Shepard-Risset sawtooth build-up / dive-bomb
 *  - Pitch: DJM-900NXS2/A9 real-time dual-head smoothstep granular stereo pitch shifter (-12..+12 st)
 */
#ifndef SC_PIONEER_FX_H
#define SC_PIONEER_FX_H

#include <stdint.h>
#include <stddef.h>
#include <string.h>
#if defined(__ARM_NEON)
#include <arm_neon.h>
#endif
#include "pioneer_ms.h"

enum sc_pioneer_fx_mode {
    SC_PFX_OFF = 0,
    SC_PFX_SPIRAL = 1,       /* Pioneer DJM Spiral: pitch-shifting feedback delay */
    SC_PFX_PITCH_ECHO = 2,   /* Pioneer Pitch Echo: harmonic pitch-shifted recirculation delay */
    SC_PFX_SLIP_ROLL = 3,    /* Pioneer Slip Roll: beat-slice circular loop repeater */
    SC_PFX_DUB_ECHO = 4,     /* Pioneer Sound Color FX Dub Echo: resonant band-pass + tape saturation echo */
    SC_PFX_SPACE = 5,        /* Pioneer Sound Color FX Space: lush multi-tap allpass reverb + delay */
    SC_PFX_FLANGER = 6,      /* #195 Jet Flanger (Beat FX) & Pioneer Sound Color FX Jet */
    SC_PFX_FILTER = 7,       /* Pioneer Sound Color FX Filter: bipolar 24 dB/oct resonant LPF/HPF */
    SC_PFX_CRUSH = 8,        /* Pioneer Sound Color FX / Beat FX Crush: S&H decimation + bitcrush + resonant filter */
    SC_PFX_LOW_CUT_ECHO = 9, /* Pioneer Beat FX / Color FX Low Cut Echo: clean echo with 2-pole HPF feedback */
    SC_PFX_MOBIUS_SAW = 10,  /* Pioneer Beat FX / Color FX Mobius Saw: 4-octave endless Shepard sawtooth */
    SC_PFX_PITCH = 11        /* Pioneer Beat FX / Color FX Pitch: real-time dual-head granular pitch shifter */
};
#define SC_PFX_MAX_MODE SC_PFX_PITCH

#define SC_PFX_RING_SIZE 48000u
#define SC_PFX_ROLL_FRAMES 12000u
#define SC_PFX_ROLL_XFADE 64u

struct sc_pioneer_fx {
    float buf_l[SC_PFX_RING_SIZE];
    float buf_r[SC_PFX_RING_SIZE];
    uint32_t write_pos;
    int active_mode;
    /* Zero preserves the legacy master effect behavior. */
    int controlled;
    float time, parameter;

    /* Spiral: variable fractional delay pitch-shifting feedback delay */
    float spiral_head_a;   /* fractional head offset [0, W) */
    float spiral_lp_l;
    float spiral_lp_r;

    /* Pitch Echo: dual harmonic pitch-shifted taps (octave + fifth) with lowpass */
    float pe_head_fifth;   /* fractional head offset for 3:2 ratio */
    float pe_head_octave;  /* fractional head offset for 2:1 ratio */
    float pe_lp_l;
    float pe_lp_r;

    /* Slip Roll: 12000-frame slice repeater with 64-frame crossfade */
    float roll_buf_l[SC_PFX_ROLL_FRAMES];
    float roll_buf_r[SC_PFX_ROLL_FRAMES];
    uint32_t roll_captured; /* number of frames captured, up to SC_PFX_ROLL_FRAMES */
    uint32_t roll_play_pos; /* playback index [0, SC_PFX_ROLL_FRAMES) */
    int roll_active;        /* 1 once slice is fully captured */

    /* Dub Echo: resonant bandpass (HPF + LPF) + tape saturation */
    float dub_hp_l, dub_hp_r;
    float dub_lp_l, dub_lp_r;
    uint32_t dub_fade;

    /* Space: multi-tap delay + decorrelated L/R allpass diffusers */
    float ap1_l[149], ap1_r[173];
    uint32_t ap1_pos_l, ap1_pos_r;
    float ap2_l[373], ap2_r[409];
    uint32_t ap2_pos_l, ap2_pos_r;
    float ap3_l[541], ap3_r[587];
    uint32_t ap3_pos_l, ap3_pos_r;
    float space_lp_l, space_lp_r;

    /* Jet Flanger: sweep phase 0..1, bass low-pass, and cached feedback/step coefficients */
    float fl_phase;
    float fl_lp_l, fl_lp_r;
    int fl_cache_valid;
    uint32_t fl_param_age, fl_time_age;
    float fl_cached_param, fl_cached_time;
    float fl_g, fl_level, fl_step;

    /* Filter: 2 cascaded 2-pole TPT-SVF stages (24 dB/oct) per channel + cached SVF coefficients */
    float flt_ic1_l[2], flt_ic2_l[2];
    float flt_ic1_r[2], flt_ic2_r[2];
    int flt_cache_valid, flt_is_hp;
    uint32_t flt_cache_age;
    float flt_cached_time, flt_cached_param;
    float flt_k2, flt_a1_1, flt_a2_1, flt_a3_1, flt_a1_2, flt_a2_2, flt_a3_2;

    /* Crush: sample-and-hold decimation state (reuses flt_ic1/ic2 SVF filter stage) */
    float crush_hold_l, crush_hold_r, crush_phase;

    /* Low Cut Echo: 2-pole cascaded HPF + air LPF + smoothed delay */
    float lce_hp1_l, lce_hp1_r;
    float lce_hp2_l, lce_hp2_r;
    float lce_lp_l, lce_lp_r;
    float lce_delay;

    /* Mobius Saw: 4-octave endless Shepard sawtooth synthesizer */
    float mob_shep_u;
    float mob_osc_l[4], mob_osc_r[4];
    float mob_env;
    float mob_lp_l, mob_lp_r;

    /* Pitch: dual-head smoothstep granular stereo pitch shifter */
    float pitch_head;
};

static inline int sc_pioneer_fx_parse(const char *val)
{
    if (!val)
        return SC_PFX_OFF;
    while (*val == ' ' || *val == '\t')
        val++;
    if (!*val)
        return SC_PFX_OFF;

    char buf[32];
    size_t i = 0;
    while (val[i] && val[i] != ' ' && val[i] != '\t' && val[i] != '\r' && val[i] != '\n' && i < sizeof(buf) - 1) {
        buf[i] = val[i];
        i++;
    }
    buf[i] = '\0';

    if (!strcmp(buf, "spiral") || !strcmp(buf, "1"))
        return SC_PFX_SPIRAL;
    if (!strcmp(buf, "pitch_echo") || !strcmp(buf, "2"))
        return SC_PFX_PITCH_ECHO;
    if (!strcmp(buf, "slip_roll") || !strcmp(buf, "3"))
        return SC_PFX_SLIP_ROLL;
    if (!strcmp(buf, "dub_echo") || !strcmp(buf, "4"))
        return SC_PFX_DUB_ECHO;
    if (!strcmp(buf, "space") || !strcmp(buf, "5"))
        return SC_PFX_SPACE;
    if (!strcmp(buf, "jet") || !strcmp(buf, "6"))
        return SC_PFX_FLANGER;
    if (!strcmp(buf, "filter") || !strcmp(buf, "7"))
        return SC_PFX_FILTER;
    if (!strcmp(buf, "crush") || !strcmp(buf, "8"))
        return SC_PFX_CRUSH;
    if (!strcmp(buf, "low_cut_echo") || !strcmp(buf, "9"))
        return SC_PFX_LOW_CUT_ECHO;
    if (!strcmp(buf, "mobius_saw") || !strcmp(buf, "10"))
        return SC_PFX_MOBIUS_SAW;
    if (!strcmp(buf, "pitch") || !strcmp(buf, "11"))
        return SC_PFX_PITCH;
    return SC_PFX_OFF;
}

/* Branchless IEEE-754 bit-range helpers (0x1e3ce508 = 1e-20f, 0x40800000 = 4.0f, 0x7f61b1e6 = 3e38f).
 * Avoids ARM VFP vmrs/fpscr stalls while remaining bit-exact on NaN, Inf, and subnormals. */
static inline float sc_pfx_sanitize(float x)
{
    uint32_t bits;
    memcpy(&bits, &x, sizeof bits);
    return (bits & 0x7fffffffu) <= 0x7f61b1e6u ? x : 0.0f;
}

/* Recursive state: flush subnormals & tiny values < 1e-20f as well as > 3e38f / inf / NaN. */
static inline float sc_pfx_state(float x)
{
    uint32_t bits;
    memcpy(&bits, &x, sizeof bits);
    uint32_t a = bits & 0x7fffffffu;
    return ((a - 0x1e3ce508u) <= (0x7f61b1e6u - 0x1e3ce508u)) ? x : 0.0f;
}

static inline float sc_pfx_clamp_out(float x)
{
    uint32_t bits;
    memcpy(&bits, &x, sizeof bits);
    uint32_t a = bits & 0x7fffffffu;
    if (a <= 0x40800000u)
        return x;
    if (a > 0x7f61b1e6u)
        return 0.0f;
    return (bits & 0x80000000u) ? -4.0f : 4.0f;
}

#if defined(__ARM_NEON)
/* Fast 1/d via NEON vrecpe_f32 + 1 Newton-Raphson step (< 3e-5 rel error, ~ -90 dB). */
static inline float sc_pfx_rcp_fast(float d)
{
    float32x2_t vd = vdup_n_f32(d);
    float32x2_t vr = vrecpe_f32(vd);
    vr = vmul_f32(vr, vrecps_f32(vd, vr));
    return vget_lane_f32(vr, 0);
}
#endif

/* Mild soft saturation: x / (1 + |x|) curve preserving sign */
static inline float sc_pfx_soft_sat(float x)
{
    float a = x < 0.0f ? -x : x;
#if defined(__ARM_NEON)
    return x * sc_pfx_rcp_fast(1.0f + a);
#else
    return x / (1.0f + a);
#endif
}

/* Unity-gain below 0.80, C1 soft knee asymptotically approaching +-1.0 (no libm). */
static inline float sc_pfx_soft_clip(float x)
{
    float a = x < 0.0f ? -x : x;
    if (a <= 0.80f)
        return x;
    float excess = a - 0.80f;
#if defined(__ARM_NEON)
    float y = 0.80f + 0.20f * (excess * sc_pfx_rcp_fast(0.20f + excess));
    if (y > 1.0f) y = 1.0f;
#else
    float y = 0.80f + 0.20f * (excess / (0.20f + excess));
#endif
    return x < 0.0f ? -y : y;
}

/* 2^x for 0 <= x < 16 without libm; the polynomial is within 0.01% on the fraction. */
static inline float sc_pfx_exp2(float x)
{
    if (!(x > 0.0f)) return 1.0f;
    if (x > 15.0f) x = 15.0f;
    unsigned whole = (unsigned)x;
    float f = x - (float)whole;
    return (float)(1u << whole) * (1.0f + f * (0.6931472f + f * (0.2402265f + f * (0.0555041f + f * 0.0096181f + f * f * 0.0014444f))));
}

/* Padé [5/4] tan(x) approximation for 0 < x <= 1.26 (error < 0.03% across 15 Hz..19.2 kHz @ 48 kHz, no libm). */
static inline float sc_pfx_tan(float x)
{
    if (x < 0.0005f) x = 0.0005f;
    if (x > 1.26f) x = 1.26f;
    float x2 = x * x;
    float x4 = x2 * x2;
    float num = x * (945.0f - 105.0f * x2 + x4);
    float den = 945.0f - 420.0f * x2 + 15.0f * x4;
    return den > 1.0f ? (num / den) : 3.2f;
}

/* #195 Jet Flanger. What the request asks of a flanger, and how each part is met:
 *  - resonance: the delayed signal is fed back (0.30 at Parameter 0 to 0.93 at 1) through the
 *    soft saturation, so the comb's peaks are sharp and a held note cannot run away;
 *  - an exponential sweep: the delay is 2 samples * 2^(7 * triangle), so the comb moves the
 *    same number of octaves each second instead of crowding the top;
 *  - "it does not suck the tone out": the comb sees nothing below about 120 Hz, and the wet
 *    level falls as the feedback rises (sqrt(1 - g^2)), so loudness stays near the dry level.
 * Time is the sweep period, 0.25 s at 0 to 16 s at 1 (the Rate steps are positions, not beats).
 * Rates assume Engine's 48 kHz mixer (the master callback measured on a deck runs at 48 kHz);
 * at another rate the sweep and the low cut move in proportion, nothing else changes.
 * The shortest delay is 2 samples: the first notch leaves the audio band there. A true
 * through-zero flanger delays the dry signal as well, which would comb against the unit's
 * own dry path at any Wet below full, so it is not done. */
#define SC_PFX_FLANGER_MIN 2.0f
#define SC_PFX_FLANGER_OCTAVES 7.0f
static inline float sc_pfx_flanger_feedback(float param) { return 0.30f + 0.63f * param; }
static inline float sc_pfx_flanger_step(float time) { return 8.3333e-5f / sc_pfx_exp2(6.0f * time); } /* 1 / (0.25 s * 48000) */
static inline float sc_pfx_flanger_delay(float phase)
{
    float tri = phase < 0.5f ? phase * 2.0f : 2.0f - phase * 2.0f;
    return SC_PFX_FLANGER_MIN * sc_pfx_exp2(SC_PFX_FLANGER_OCTAVES * tri);
}
/* sqrt(1 - g^2) for g in 0.30..0.93, from two Newton steps (no libm). */
static inline float sc_pfx_flanger_level(float g)
{
    float x = 1.0f - g * g, y = 0.5f + 0.5f * x;
    y = 0.5f * (y + x / y);
    return 0.5f * (y + x / y);
}

/* Linear interpolation read from mono ring buffer (fast single-wrap common path). */
static inline float sc_pfx_read_ring(const float *buf, float fpos)
{
    const float ring_f = (float)SC_PFX_RING_SIZE;
    if (fpos < 0.0f) {
        fpos += ring_f;
        if (__builtin_expect(fpos < 0.0f, 0)) {
            while (fpos < 0.0f) fpos += ring_f;
        }
    }
    if (fpos >= ring_f) {
        fpos -= ring_f;
        if (__builtin_expect(fpos >= ring_f, 0)) {
            while (fpos >= ring_f) fpos -= ring_f;
        }
    }
    uint32_t i0 = (uint32_t)fpos;
    if (__builtin_expect(i0 >= SC_PFX_RING_SIZE, 0)) {
        i0 = 0u;
        fpos = 0.0f;
    }
    uint32_t i1 = (i0 + 1u == SC_PFX_RING_SIZE) ? 0u : i0 + 1u;
    float frac = fpos - (float)i0;
    float s0 = buf[i0];
    return s0 + frac * (buf[i1] - s0);
}

/* Shared stereo ring read: computes wrap, i0, i1, and frac ONCE for both L and R. */
static inline void sc_pfx_read_stereo(const float *buf_l, const float *buf_r, float fpos,
                                      float *out_l, float *out_r)
{
    const float ring_f = (float)SC_PFX_RING_SIZE;
    if (fpos < 0.0f) {
        fpos += ring_f;
        if (__builtin_expect(fpos < 0.0f, 0)) {
            while (fpos < 0.0f) fpos += ring_f;
        }
    }
    if (fpos >= ring_f) {
        fpos -= ring_f;
        if (__builtin_expect(fpos >= ring_f, 0)) {
            while (fpos >= ring_f) fpos -= ring_f;
        }
    }
    uint32_t i0 = (uint32_t)fpos;
    if (__builtin_expect(i0 >= SC_PFX_RING_SIZE, 0)) {
        i0 = 0u;
        fpos = 0.0f;
    }
    uint32_t i1 = (i0 + 1u == SC_PFX_RING_SIZE) ? 0u : i0 + 1u;
    float frac = fpos - (float)i0;
    float sl0 = buf_l[i0];
    float sr0 = buf_r[i0];
    *out_l = sl0 + frac * (buf_l[i1] - sl0);
    *out_r = sr0 + frac * (buf_r[i1] - sr0);
}

/* Canonical Schroeder allpass filter stage */
static inline float sc_pfx_allpass(float *buf, uint32_t *pos, uint32_t len, float in, float g)
{
    uint32_t p = *pos;
    if (__builtin_expect(p >= len, 0))
        p = 0u;
    float buf_out = buf[p];
    float out = -g * in + buf_out;
    buf[p] = sc_pfx_state(in + g * out);
    if (++p == len)
        p = 0u;
    *pos = p;
    return out;
}

static inline void sc_pioneer_fx_planar(struct sc_pioneer_fx *s, float *l, float *r, unsigned frames, int mode)
{
    if (!s || !l || frames == 0)
        return;

    if (mode == SC_PFX_OFF) {
        s->active_mode = SC_PFX_OFF;
        s->roll_active = 0;
        s->roll_captured = 0;
        return;
    }

    if (mode != s->active_mode) {
        s->active_mode = mode;
        s->spiral_head_a = 0.0f;
        s->spiral_lp_l = s->spiral_lp_r = 0.0f;
        s->pe_head_fifth = s->pe_head_octave = 0.0f;
        s->pe_lp_l = s->pe_lp_r = 0.0f;
        s->roll_captured = 0;
        s->roll_play_pos = 0;
        s->roll_active = 0;
        s->dub_hp_l = s->dub_hp_r = 0.0f;
        s->dub_lp_l = s->dub_lp_r = 0.0f;
        s->dub_fade = 0;
        s->space_lp_l = s->space_lp_r = 0.0f;
        s->fl_phase = s->fl_lp_l = s->fl_lp_r = 0.0f;
        s->fl_cache_valid = 0;
        s->flt_ic1_l[0] = s->flt_ic1_l[1] = s->flt_ic2_l[0] = s->flt_ic2_l[1] = 0.0f;
        s->flt_ic1_r[0] = s->flt_ic1_r[1] = s->flt_ic2_r[0] = s->flt_ic2_r[1] = 0.0f;
        s->flt_cache_valid = 0;
        s->ap1_pos_l = s->ap1_pos_r = 0;
        s->ap2_pos_l = s->ap2_pos_r = 0;
        s->ap3_pos_l = s->ap3_pos_r = 0;
        memset(s->buf_l, 0, sizeof(s->buf_l));
        memset(s->buf_r, 0, sizeof(s->buf_r));
        memset(s->roll_buf_l, 0, sizeof(s->roll_buf_l));
        memset(s->roll_buf_r, 0, sizeof(s->roll_buf_r));
        memset(s->ap1_l, 0, sizeof(s->ap1_l));
        memset(s->ap1_r, 0, sizeof(s->ap1_r));
        memset(s->ap2_l, 0, sizeof(s->ap2_l));
        memset(s->ap2_r, 0, sizeof(s->ap2_r));
        memset(s->ap3_l, 0, sizeof(s->ap3_l));
        memset(s->ap3_r, 0, sizeof(s->ap3_r));
    }

    const int controlled = s->controlled;
    const float time = controlled ? s->time : 0.5f;
    const float param = controlled ? s->parameter : 0.5f;
    uint32_t wpos = s->write_pos;
    float *const buf_l = s->buf_l;
    float *const buf_r = s->buf_r;

    /* Hoist switch(mode) outside the sample loop so every mode runs a tight, branch-free loop
     * with block-constant parameters and filter state held in VFP registers. */
    switch (mode) {
    case SC_PFX_SPIRAL: {
        const float D = controlled ? 4800.0f + time * 38400.0f : 24000.0f;
        const float feedback = controlled ? 0.15f + param * 0.70f : 0.68f;
        const float W = 4096.0f;
        const float inv_W = 1.0f / 4096.0f;
        const float speed = controlled ? 0.005f + param * 0.15f : 0.05f;
        float head_a = s->spiral_head_a;

        for (unsigned i = 0; i < frames; i++) {
            float in_l = sc_pfx_sanitize(l[i]);
            float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;

            float pA = head_a * inv_W;
            float pB = pA + 0.5f;
            if (pB >= 1.0f) pB -= 1.0f;
            float wA = 1.0f - 2.0f * (pA < 0.5f ? (0.5f - pA) : (pA - 0.5f));
            float wB = 1.0f - wA;

            float base_pos = (float)wpos - D;
            float dlA, drA, dlB, drB;
            sc_pfx_read_stereo(buf_l, buf_r, base_pos + head_a, &dlA, &drA);
            sc_pfx_read_stereo(buf_l, buf_r, base_pos + pB * W, &dlB, &drB);
            float dl = wA * dlA + wB * dlB;
            float dr = wA * drA + wB * drB;

            head_a += speed;
            if (head_a >= W) head_a -= W;

            float fb_l = controlled ? sc_pfx_soft_clip(dl * feedback) : sc_pfx_soft_sat(dl * feedback);
            float fb_r = controlled ? sc_pfx_soft_clip(dr * feedback) : sc_pfx_soft_sat(dr * feedback);
            buf_l[wpos] = sc_pfx_state(in_l + fb_l);
            buf_r[wpos] = sc_pfx_state(in_r + fb_r);
            if (++wpos == SC_PFX_RING_SIZE) wpos = 0u;

            l[i] = sc_pfx_clamp_out(in_l + (controlled ? sc_pfx_soft_clip(dl) : dl * 0.70f));
            if (r) r[i] = sc_pfx_clamp_out(in_r + (controlled ? sc_pfx_soft_clip(dr) : dr * 0.70f));
        }
        s->spiral_head_a = head_a;
        break;
    }

    case SC_PFX_PITCH_ECHO: {
        const float D = controlled ? 4800.0f + time * 38400.0f : 24000.0f;
        const float feedback = controlled ? 0.15f + param * 0.70f : 0.65f;
        const float W1 = 3072.0f, inv_W1 = 1.0f / 3072.0f;
        const float W2 = 2048.0f, inv_W2 = 1.0f / 2048.0f;
        float head_fifth = s->pe_head_fifth;
        float head_octave = s->pe_head_octave;
        float lp_l = s->pe_lp_l, lp_r = s->pe_lp_r;

        for (unsigned i = 0; i < frames; i++) {
            float in_l = sc_pfx_sanitize(l[i]);
            float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;
            float base_pos = (float)wpos - D;

            float p1A = head_fifth * inv_W1;
            float p1B = p1A + 0.5f;
            if (p1B >= 1.0f) p1B -= 1.0f;
            float w1A = 1.0f - 2.0f * (p1A < 0.5f ? (0.5f - p1A) : (p1A - 0.5f));
            float w1B = 1.0f - w1A;
            float t1A_l, t1A_r, t1B_l, t1B_r;
            sc_pfx_read_stereo(buf_l, buf_r, base_pos + head_fifth, &t1A_l, &t1A_r);
            sc_pfx_read_stereo(buf_l, buf_r, base_pos + p1B * W1, &t1B_l, &t1B_r);
            float t1_l = w1A * t1A_l + w1B * t1B_l;
            float t1_r = w1A * t1A_r + w1B * t1B_r;
            head_fifth += 0.5f;
            if (head_fifth >= W1) head_fifth -= W1;

            float p2A = head_octave * inv_W2;
            float p2B = p2A + 0.5f;
            if (p2B >= 1.0f) p2B -= 1.0f;
            float w2A = 1.0f - 2.0f * (p2A < 0.5f ? (0.5f - p2A) : (p2A - 0.5f));
            float w2B = 1.0f - w2A;
            float t2A_l, t2A_r, t2B_l, t2B_r;
            sc_pfx_read_stereo(buf_l, buf_r, base_pos + head_octave, &t2A_l, &t2A_r);
            sc_pfx_read_stereo(buf_l, buf_r, base_pos + p2B * W2, &t2B_l, &t2B_r);
            float t2_l = w2A * t2A_l + w2B * t2B_l;
            float t2_r = w2A * t2A_r + w2B * t2B_r;
            head_octave += 1.0f;
            if (head_octave >= W2) head_octave -= W2;

            float mix_l = 0.5f * (t1_l + t2_l);
            float mix_r = 0.5f * (t1_r + t2_r);
            lp_l = sc_pfx_state(lp_l + 0.40f * (mix_l - lp_l));
            lp_r = sc_pfx_state(lp_r + 0.40f * (mix_r - lp_r));

            float fb_l = controlled ? sc_pfx_soft_clip(lp_l * feedback) : sc_pfx_soft_sat(lp_l * 0.65f);
            float fb_r = controlled ? sc_pfx_soft_clip(lp_r * feedback) : sc_pfx_soft_sat(lp_r * 0.65f);
            buf_l[wpos] = sc_pfx_state(in_l + fb_l);
            buf_r[wpos] = sc_pfx_state(in_r + fb_r);
            if (++wpos == SC_PFX_RING_SIZE) wpos = 0u;

            l[i] = sc_pfx_clamp_out(in_l + (controlled ? sc_pfx_soft_clip(lp_l) : lp_l * 0.65f));
            if (r) r[i] = sc_pfx_clamp_out(in_r + (controlled ? sc_pfx_soft_clip(lp_r) : lp_r * 0.65f));
        }
        s->pe_head_fifth = head_fifth;
        s->pe_head_octave = head_octave;
        s->pe_lp_l = lp_l;
        s->pe_lp_r = lp_r;
        break;
    }

    case SC_PFX_SLIP_ROLL: {
        const uint32_t roll_frames = controlled ? 512u + (uint32_t)(time * (SC_PFX_ROLL_FRAMES - 512u)) : SC_PFX_ROLL_FRAMES;
        const float inv_xfade = 1.0f / (float)SC_PFX_ROLL_XFADE;
        const uint32_t wrap_at = roll_frames - SC_PFX_ROLL_XFADE;

        for (unsigned i = 0; i < frames; i++) {
            float in_l = sc_pfx_sanitize(l[i]);
            float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;
            float out_l, out_r;

            if (controlled && s->roll_active) {
                if (roll_frames > s->roll_captured + SC_PFX_ROLL_XFADE) {
                    s->roll_active = 0; s->roll_captured = 0; s->roll_play_pos = 0;
                } else if (s->roll_captured < roll_frames) {
                    s->roll_buf_l[s->roll_captured] = in_l;
                    s->roll_buf_r[s->roll_captured++] = in_r;
                }
            }
            if (!s->roll_active) {
                float mag = (in_l < 0.0f ? -in_l : in_l) + (in_r < 0.0f ? -in_r : in_r);
                if (s->roll_captured > 0 || mag > 1.0e-4f) {
                    if (s->roll_captured >= roll_frames) s->roll_captured = 0;
                    s->roll_buf_l[s->roll_captured] = in_l;
                    s->roll_buf_r[s->roll_captured] = in_r;
                    if (++s->roll_captured >= roll_frames) {
                        s->roll_active = 1;
                        s->roll_play_pos = 0;
                    }
                }
                out_l = in_l;
                out_r = in_r;
            } else {
                uint32_t p = s->roll_play_pos;
                if (p >= wrap_at) p = 0u;
                float rl = s->roll_buf_l[p];
                float rr = s->roll_buf_r[p];
                if (p < SC_PFX_ROLL_XFADE) {
                    float fade_in = (float)p * inv_xfade;
                    float fade_out = 1.0f - fade_in;
                    uint32_t tail_idx = wrap_at + p;
                    rl = fade_in * rl + fade_out * s->roll_buf_l[tail_idx];
                    rr = fade_in * rr + fade_out * s->roll_buf_r[tail_idx];
                }
                if (++p >= wrap_at) p = 0u;
                s->roll_play_pos = p;
                out_l = rl;
                out_r = rr;
            }
            buf_l[wpos] = in_l;
            buf_r[wpos] = in_r;
            if (++wpos == SC_PFX_RING_SIZE) wpos = 0u;
            l[i] = sc_pfx_clamp_out(out_l);
            if (r) r[i] = sc_pfx_clamp_out(out_r);
        }
        break;
    }

    case SC_PFX_DUB_ECHO: {
        const float ccw = time < 0.5f ? (0.5f - time) * 2.0f : 0.0f;
        const float cw = time > 0.5f ? (time - 0.5f) * 2.0f : 0.0f;
        const float amt = ccw + cw;
        const float d_samp = (ccw > 0.0f) ? (5726.0f + ccw * 768.0f) : 5726.0f;
        const float d_samp_r = d_samp + 24.0f;
        const float hc = 0.014f + cw * 0.16f;
        const float lc = 0.62f - ccw * 0.44f + cw * 0.14f;
        float fb = 0.78f + amt * 0.10f + (param - 0.5f) * 0.16f;
        if (fb < 0.25f) fb = 0.25f;
        if (fb > 0.89f) fb = 0.89f;
        const float wet_g = 0.48f + amt * 0.44f;
        const float dub_dry = 1.0f - 0.28f * amt;
        float hp_l = s->dub_hp_l, hp_r = s->dub_hp_r;
        float lp_l = s->dub_lp_l, lp_r = s->dub_lp_r;
        uint32_t dub_fade = s->dub_fade;

        for (unsigned i = 0; i < frames; i++) {
            float in_l = sc_pfx_sanitize(l[i]);
            float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;
            float dl = sc_pfx_read_ring(buf_l, (float)wpos - d_samp);
            float dr = sc_pfx_read_ring(buf_r, (float)wpos - d_samp_r);

            hp_l = sc_pfx_state(hp_l + hc * (dl - hp_l));
            hp_r = sc_pfx_state(hp_r + hc * (dr - hp_r));
            float bpl = dl - hp_l;
            float bpr = dr - hp_r;
            lp_l = sc_pfx_state(lp_l + lc * (bpl - lp_l));
            lp_r = sc_pfx_state(lp_r + lc * (bpr - lp_r));

            float in_send = 0.92f;
            if (__builtin_expect(dub_fade < 64u, 0))
                in_send *= (float)(++dub_fade) * (1.0f / 64.0f);
            float clp_l = sc_pfx_soft_clip(lp_l);
            float clp_r = sc_pfx_soft_clip(lp_r);
            buf_l[wpos] = sc_pfx_state(in_l * in_send + clp_l * fb);
            buf_r[wpos] = sc_pfx_state(in_r * in_send + clp_r * fb);
            if (++wpos == SC_PFX_RING_SIZE) wpos = 0u;

            l[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(in_l * dub_dry + clp_l * wet_g));
            if (r) r[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(in_r * dub_dry + clp_r * wet_g));
        }
        s->dub_hp_l = hp_l; s->dub_hp_r = hp_r;
        s->dub_lp_l = lp_l; s->dub_lp_r = lp_r;
        s->dub_fade = dub_fade;
        break;
    }

    case SC_PFX_SPACE: {
        static const uint32_t tap_l[6] = { 2160, 4800, 8160, 11760, 15600, 19680 };
        static const uint32_t tap_r[6] = { 2640, 5520, 8880, 12480, 16320, 20400 };
        const float ccw = time < 0.5f ? (0.5f - time) * 2.0f : 0.0f;
        const float cw = time > 0.5f ? (time - 0.5f) * 2.0f : 0.0f;
        const float amt = ccw + cw;
        const float ap_g = 0.68f + amt * 0.04f;
        const float ap_g2 = ap_g - 0.03f;
        const float ap_g3 = ap_g - 0.06f;
        const float hc = 0.010f + cw * 0.20f;
        const float lc = 0.62f - ccw * 0.46f + cw * 0.14f;
        float fb = 0.62f + amt * 0.12f + (param - 0.5f) * 0.16f;
        if (fb < 0.25f) fb = 0.25f;
        if (fb > 0.78f) fb = 0.78f;
        const float sp_out = 0.72f + ccw * 0.28f + cw * 0.42f;
        const float sp_dry = 1.0f - 0.30f * amt;
        float phase = s->fl_phase;
        float hp_l = s->dub_hp_l, hp_r = s->dub_hp_r;
        float lp_l = s->space_lp_l, lp_r = s->space_lp_r;

        for (unsigned i = 0; i < frames; i++) {
            float in_l = sc_pfx_sanitize(l[i]);
            float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;

            phase += 0.00010f;
            if (phase >= 1.0f) phase -= 1.0f;
            float tri = (phase < 0.5f ? phase * 2.0f : (1.0f - phase) * 2.0f) - 0.5f;

            float dl = sc_pfx_allpass(s->ap1_l, &s->ap1_pos_l, 149u, in_l, ap_g);
            dl = sc_pfx_allpass(s->ap2_l, &s->ap2_pos_l, 373u, dl, ap_g2);
            dl = sc_pfx_allpass(s->ap3_l, &s->ap3_pos_l, 541u, dl, ap_g3);
            float dr = sc_pfx_allpass(s->ap1_r, &s->ap1_pos_r, 173u, in_r, ap_g);
            dr = sc_pfx_allpass(s->ap2_r, &s->ap2_pos_r, 409u, dr, ap_g2);
            dr = sc_pfx_allpass(s->ap3_r, &s->ap3_pos_r, 587u, dr, ap_g3);

            float sl = 0.0f, sr = 0.0f;
            float fw = (float)wpos;
            for (int t = 0; t < 6; ++t) {
                float mod = tri * (float)(8 + t * 4);
                float g = (t == 1 || t == 2) ? 0.25f : 0.17f;
                sl += g * sc_pfx_read_ring(buf_l, fw - ((float)tap_l[t] + mod));
                sr += g * sc_pfx_read_ring(buf_r, fw - ((float)tap_r[t] - mod));
            }

            hp_l = sc_pfx_state(hp_l + hc * (sl - hp_l));
            hp_r = sc_pfx_state(hp_r + hc * (sr - hp_r));
            lp_l = sc_pfx_state(lp_l + lc * ((sl - hp_l) - lp_l));
            lp_r = sc_pfx_state(lp_r + lc * ((sr - hp_r) - lp_r));

            buf_l[wpos] = sc_pfx_state(dl * 0.78f + sc_pfx_soft_clip(lp_l) * fb);
            buf_r[wpos] = sc_pfx_state(dr * 0.78f + sc_pfx_soft_clip(lp_r) * fb);
            if (++wpos == SC_PFX_RING_SIZE) wpos = 0u;

            float wet_l = 0.80f * lp_l + 0.36f * lp_r;
            float wet_r = 0.80f * lp_r + 0.36f * lp_l;
            l[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(in_l * sp_dry + sc_pfx_soft_clip(wet_l * 1.10f) * sp_out));
            if (r) r[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(in_r * sp_dry + sc_pfx_soft_clip(wet_r * 1.10f) * sp_out));
        }
        s->fl_phase = phase;
        s->dub_hp_l = hp_l; s->dub_hp_r = hp_r;
        s->space_lp_l = lp_l; s->space_lp_r = lp_r;
        break;
    }

    case SC_PFX_FLANGER: {
        float dp = param - s->fl_cached_param;
        if (dp < 0.0f) dp = -dp;
        if (!s->fl_cache_valid || dp > 2.0e-3f || (dp != 0.0f && ++s->fl_param_age >= 8u)) {
            float g_new = sc_pfx_flanger_feedback(param);
            s->fl_g = g_new;
            s->fl_level = sc_pfx_flanger_level(g_new);
            s->fl_cached_param = param;
            s->fl_param_age = 0;
        }
        float dt = time - s->fl_cached_time;
        if (dt < 0.0f) dt = -dt;
        if (!s->fl_cache_valid || dt > 2.0e-3f || (dt != 0.0f && ++s->fl_time_age >= 8u)) {
            s->fl_step = sc_pfx_flanger_step(time);
            s->fl_cached_time = time;
            s->fl_time_age = 0;
        }
        s->fl_cache_valid = 1;

        const float g = s->fl_g;
        const float level = s->fl_level;
        const float step = s->fl_step;
        float phase = s->fl_phase;
        float lp_l = s->fl_lp_l, lp_r = s->fl_lp_r;
        /* Evaluate sc_pfx_flanger_delay (sc_pfx_exp2) once per 16 samples and linearly interpolate
         * across the chunk (~5e-6 max relative error; exact single call when frames == 1). */
        float d_cur = sc_pfx_flanger_delay(phase);
        unsigned i = 0u;
        while (i < frames) {
            unsigned chunk = frames - i;
            if (chunk > 16u) chunk = 16u;
            float phase_next = phase + step * (float)chunk;
            if (phase_next >= 1.0f) phase_next -= 1.0f;
            float d_next = (chunk > 1u) ? sc_pfx_flanger_delay(phase_next) : d_cur;
            float dd = (chunk > 1u) ? (d_next - d_cur) * (chunk == 16u ? (1.0f / 16.0f) : (1.0f / (float)chunk)) : 0.0f;
            float delay_i = d_cur;
            for (unsigned k = 0u; k < chunk; ++k, ++i) {
                float in_l = sc_pfx_sanitize(l[i]);
                float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;
                float dl, dr;
                sc_pfx_read_stereo(buf_l, buf_r, (float)wpos - delay_i, &dl, &dr);
                delay_i += dd;

                /* one pole at about 120 Hz at 48 kHz: what is below it stays out of the comb */
                lp_l = sc_pfx_state(lp_l + 0.0156f * (dl - lp_l));
                lp_r = sc_pfx_state(lp_r + 0.0156f * (dr - lp_r));
                dl -= lp_l;
                dr -= lp_r;

                buf_l[wpos] = sc_pfx_state(in_l + sc_pfx_soft_sat(dl * g));
                buf_r[wpos] = sc_pfx_state(in_r + sc_pfx_soft_sat(dr * g));
                if (++wpos == SC_PFX_RING_SIZE) wpos = 0u;

                /* The whole flanged signal, not a part to add: see sc_pfx_replaces_dry. */
                l[i] = sc_pfx_clamp_out(0.75f * (in_l + dl * level));
                if (r) r[i] = sc_pfx_clamp_out(0.75f * (in_r + dr * level));
            }
            phase = phase_next;
            d_cur = d_next;
        }
        s->fl_phase = phase;
        s->fl_lp_l = lp_l;
        s->fl_lp_r = lp_r;
        break;
    }

    case SC_PFX_FILTER: {
        int is_hp = time > 0.5f;
        float dt = time - s->flt_cached_time;
        if (dt < 0.0f) dt = -dt;
        float dp = param - s->flt_cached_param;
        if (dp < 0.0f) dp = -dp;
        if (!s->flt_cache_valid || is_hp != s->flt_is_hp ||
            dt > 2.0e-3f || dp > 2.0e-3f ||
            ((dt != 0.0f || dp != 0.0f) && ++s->flt_cache_age >= 8u)) {
            float amt = is_hp ? (time - 0.5f) * 2.0f : (0.5f - time) * 2.0f;
            if (amt > 1.0f) amt = 1.0f;
            float fc = is_hp
                ? 30.0f * sc_pfx_exp2(8.228819f * amt)       /* 30 Hz -> 9000 Hz */
                : 18000.0f / sc_pfx_exp2(8.643856f * amt);   /* 18000 Hz -> 45 Hz */
            float g = sc_pfx_tan(3.14159265f * fc * (1.0f / 48000.0f));
            float res_ramp = amt < 0.12f ? (amt * (1.0f / 0.12f)) : 1.0f;
            float q2 = 0.7071068f + res_ramp * (0.40f + param * 3.40f);
            float k1 = 1.4142136f;
            float k2 = 1.0f / q2;
            float a1_1 = 1.0f / (1.0f + g * (g + k1));
            float a2_1 = g * a1_1, a3_1 = g * a2_1;
            float a1_2 = 1.0f / (1.0f + g * (g + k2));
            float a2_2 = g * a1_2, a3_2 = g * a2_2;
            s->flt_cache_valid = 1;
            s->flt_is_hp = is_hp;
            s->flt_cache_age = 0;
            s->flt_cached_time = time;
            s->flt_cached_param = param;
            s->flt_k2 = k2;
            s->flt_a1_1 = a1_1; s->flt_a2_1 = a2_1; s->flt_a3_1 = a3_1;
            s->flt_a1_2 = a1_2; s->flt_a2_2 = a2_2; s->flt_a3_2 = a3_2;
        }
        const float k1 = 1.4142136f;
        const float k2 = s->flt_k2;
        const float a1_1 = s->flt_a1_1, a2_1 = s->flt_a2_1, a3_1 = s->flt_a3_1;
        const float a1_2 = s->flt_a1_2, a2_2 = s->flt_a2_2, a3_2 = s->flt_a3_2;
        float ic1_l0 = s->flt_ic1_l[0], ic2_l0 = s->flt_ic2_l[0];
        float ic1_l1 = s->flt_ic1_l[1], ic2_l1 = s->flt_ic2_l[1];
        float ic1_r0 = s->flt_ic1_r[0], ic2_r0 = s->flt_ic2_r[0];
        float ic1_r1 = s->flt_ic1_r[1], ic2_r1 = s->flt_ic2_r[1];

        if (s->flt_is_hp) {
            for (unsigned i = 0; i < frames; i++) {
                float in_l = sc_pfx_sanitize(l[i]);
                float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;

                float v3 = in_l - ic2_l0;
                float v1 = a1_1 * ic1_l0 + a2_1 * v3;
                float v2 = ic2_l0 + a2_1 * ic1_l0 + a3_1 * v3;
                ic1_l0 = sc_pfx_state(2.0f * v1 - ic1_l0);
                ic2_l0 = sc_pfx_state(2.0f * v2 - ic2_l0);
                float s1_l = sc_pfx_soft_clip(in_l - k1 * v1 - v2);

                v3 = s1_l - ic2_l1;
                v1 = a1_2 * ic1_l1 + a2_2 * v3;
                v2 = ic2_l1 + a2_2 * ic1_l1 + a3_2 * v3;
                ic1_l1 = sc_pfx_state(2.0f * v1 - ic1_l1);
                ic2_l1 = sc_pfx_state(2.0f * v2 - ic2_l1);
                l[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(s1_l - k2 * v1 - v2));

                v3 = in_r - ic2_r0;
                v1 = a1_1 * ic1_r0 + a2_1 * v3;
                v2 = ic2_r0 + a2_1 * ic1_r0 + a3_1 * v3;
                ic1_r0 = sc_pfx_state(2.0f * v1 - ic1_r0);
                ic2_r0 = sc_pfx_state(2.0f * v2 - ic2_r0);
                float s1_r = sc_pfx_soft_clip(in_r - k1 * v1 - v2);

                v3 = s1_r - ic2_r1;
                v1 = a1_2 * ic1_r1 + a2_2 * v3;
                v2 = ic2_r1 + a2_2 * ic1_r1 + a3_2 * v3;
                ic1_r1 = sc_pfx_state(2.0f * v1 - ic1_r1);
                ic2_r1 = sc_pfx_state(2.0f * v2 - ic2_r1);
                if (r) r[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(s1_r - k2 * v1 - v2));
            }
        } else {
            for (unsigned i = 0; i < frames; i++) {
                float in_l = sc_pfx_sanitize(l[i]);
                float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;

                float v3 = in_l - ic2_l0;
                float v1 = a1_1 * ic1_l0 + a2_1 * v3;
                float v2 = ic2_l0 + a2_1 * ic1_l0 + a3_1 * v3;
                ic1_l0 = sc_pfx_state(2.0f * v1 - ic1_l0);
                ic2_l0 = sc_pfx_state(2.0f * v2 - ic2_l0);
                float s1_l = sc_pfx_soft_clip(v2);

                v3 = s1_l - ic2_l1;
                v1 = a1_2 * ic1_l1 + a2_2 * v3;
                v2 = ic2_l1 + a2_2 * ic1_l1 + a3_2 * v3;
                ic1_l1 = sc_pfx_state(2.0f * v1 - ic1_l1);
                ic2_l1 = sc_pfx_state(2.0f * v2 - ic2_l1);
                l[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(v2));

                v3 = in_r - ic2_r0;
                v1 = a1_1 * ic1_r0 + a2_1 * v3;
                v2 = ic2_r0 + a2_1 * ic1_r0 + a3_1 * v3;
                ic1_r0 = sc_pfx_state(2.0f * v1 - ic1_r0);
                ic2_r0 = sc_pfx_state(2.0f * v2 - ic2_r0);
                float s1_r = sc_pfx_soft_clip(v2);

                v3 = s1_r - ic2_r1;
                v1 = a1_2 * ic1_r1 + a2_2 * v3;
                v2 = ic2_r1 + a2_2 * ic1_r1 + a3_2 * v3;
                ic1_r1 = sc_pfx_state(2.0f * v1 - ic1_r1);
                ic2_r1 = sc_pfx_state(2.0f * v2 - ic2_r1);
                if (r) r[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(v2));
            }
        }
        s->flt_ic1_l[0] = ic1_l0; s->flt_ic2_l[0] = ic2_l0;
        s->flt_ic1_l[1] = ic1_l1; s->flt_ic2_l[1] = ic2_l1;
        s->flt_ic1_r[0] = ic1_r0; s->flt_ic2_r[0] = ic2_r0;
        s->flt_ic1_r[1] = ic1_r1; s->flt_ic2_r[1] = ic2_r1;
        wpos = (wpos + frames) % SC_PFX_RING_SIZE;
        break;
    }

    case SC_PFX_CRUSH: {
        /* Pioneer DJM-900NXS2 / DJM-A9 Sound Color FX Crush:
         *  - Crush stage: fractional sample-and-hold decimation + soft bit quantization + harmonic drive.
         *  - Bipolar filter stage (official manual spec):
         *      CCW (time < 0.5): crushed signal -> warm resonant LPF (14 kHz -> 850 Hz) + extra distortion drive.
         *      CW  (time >= 0.5): crushed signal -> crisp resonant HPF (90 Hz -> 4.6 kHz) metallic sweep.
         *  - Parameter: crush intensity (decimation factor & bit depth) + filter resonance. */
        const float ccw = time < 0.5f ? (0.5f - time) * 2.0f : 0.0f;
        const float cw = time > 0.5f ? (time - 0.5f) * 2.0f : 0.0f;
        const float amt = ccw + cw;
        const int is_hp = time >= 0.5f;

        float dt = time - s->flt_cached_time;
        if (dt < 0.0f) dt = -dt;
        float dp = param - s->flt_cached_param;
        if (dp < 0.0f) dp = -dp;
        if (!s->flt_cache_valid || is_hp != s->flt_is_hp ||
            dt > 2.0e-3f || dp > 2.0e-3f ||
            ((dt != 0.0f || dp != 0.0f) && ++s->flt_cache_age >= 8u)) {
            float fc = is_hp
                ? 85.0f * sc_pfx_exp2(5.78f * cw)          /* 85 Hz -> ~4.7 kHz HPF */
                : 14500.0f / sc_pfx_exp2(4.10f * ccw);     /* 14.5 kHz -> ~845 Hz LPF */
            float g = sc_pfx_tan(3.14159265f * fc * (1.0f / 48000.0f));
            float q = 0.85f + (0.25f + 0.75f * amt) * (0.45f + param * 2.35f);
            float k = 1.0f / q;
            float a1 = 1.0f / (1.0f + g * (g + k));
            float a2 = g * a1;
            float a3 = g * a2;
            s->flt_cache_valid = 1;
            s->flt_is_hp = is_hp;
            s->flt_cache_age = 0;
            s->flt_cached_time = time;
            s->flt_cached_param = param;
            s->flt_k2 = k;
            s->flt_a1_1 = a1; s->flt_a2_1 = a2; s->flt_a3_1 = a3;
        }
        const float k = s->flt_k2;
        const float a1 = s->flt_a1_1, a2 = s->flt_a2_1, a3 = s->flt_a3_1;
        /* Effective crush intensity stays audible at center (time=0.5) for Beat FX while ramping smoothly with knob. */
        const float depth = 0.25f + 0.75f * amt;
        const float hold_step = 1.0f + depth * (2.5f + param * 17.5f); /* ~1.6..21.0 samples (48kHz..2.3kHz) */
        const float inv_hold = 1.0f / hold_step;
        float q_steps = 48.0f / sc_pfx_exp2(depth * (1.4f + param * 2.2f));
        if (q_steps < 4.0f) q_steps = 4.0f;
        if (q_steps > 48.0f) q_steps = 48.0f;
        const float inv_q = 1.0f / q_steps;
        const float drive = 1.0f + ccw * (0.65f + param * 0.95f) + cw * (0.35f + param * 0.55f);

        float hold_l = s->crush_hold_l, hold_r = s->crush_hold_r;
        float cphase = s->crush_phase;
        float ic1_l = s->flt_ic1_l[0], ic2_l = s->flt_ic2_l[0];
        float ic1_r = s->flt_ic1_r[0], ic2_r = s->flt_ic2_r[0];

        for (unsigned i = 0; i < frames; i++) {
            float in_l = sc_pfx_sanitize(l[i]);
            float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;

            cphase += inv_hold;
            if (cphase >= 1.0f) {
                cphase -= 1.0f;
                if (cphase >= 1.0f) cphase = 0.0f;
                float dl = sc_pfx_soft_clip(in_l * drive);
                float dr = sc_pfx_soft_clip(in_r * drive);
                int ql = (int)(dl * q_steps + (dl >= 0.0f ? 0.5f : -0.5f));
                int qr = (int)(dr * q_steps + (dr >= 0.0f ? 0.5f : -0.5f));
                hold_l = (float)ql * inv_q;
                hold_r = (float)qr * inv_q;
            }

            float v3 = hold_l - ic2_l;
            float v1 = a1 * ic1_l + a2 * v3;
            float v2 = ic2_l + a2 * ic1_l + a3 * v3;
            ic1_l = sc_pfx_state(2.0f * v1 - ic1_l);
            ic2_l = sc_pfx_state(2.0f * v2 - ic2_l);
            float out_l = is_hp ? (hold_l - k * v1 - v2) : v2;

            v3 = hold_r - ic2_r;
            v1 = a1 * ic1_r + a2 * v3;
            v2 = ic2_r + a2 * ic1_r + a3 * v3;
            ic1_r = sc_pfx_state(2.0f * v1 - ic1_r);
            ic2_r = sc_pfx_state(2.0f * v2 - ic2_r);
            float out_r = is_hp ? (hold_r - k * v1 - v2) : v2;

            l[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(out_l));
            if (r) r[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(out_r));
        }
        s->crush_hold_l = sc_pfx_state(hold_l);
        s->crush_hold_r = sc_pfx_state(hold_r);
        s->crush_phase = cphase;
        s->flt_ic1_l[0] = ic1_l; s->flt_ic2_l[0] = ic2_l;
        s->flt_ic1_r[0] = ic1_r; s->flt_ic2_r[0] = ic2_r;
        wpos = (wpos + frames) % SC_PFX_RING_SIZE;
        break;
    }

    case SC_PFX_LOW_CUT_ECHO: {
        /* Pioneer DJM-900NXS2 / DJM-A9 / DDJ-1000 Low Cut Echo:
         * Clean stereo echo whose wet & feedback path passes through a steep cascaded 2-pole HPF
         * (removing kick/sub-bass mud on repeats) plus gentle 1-pole high-frequency air rolloff.
         * Also supports 10..4000 ms millisecond mode via pioneer_ms.h and post-fader tail ring-down. */
        const float ccw = time < 0.5f ? (0.5f - time) * 2.0f : 0.0f;
        const float cw = time > 0.5f ? (time - 0.5f) * 2.0f : 0.0f;
        const float amt = ccw + cw;
        /* Delay time: 75 ms .. 675 ms (375 ms at center = 3/4 beat @ 120 BPM). */
        const float target_d = 3600.0f + time * 28800.0f;
        float d_cur = s->lce_delay;
        if (!(d_cur >= 2000.0f && d_cur <= 40000.0f)) d_cur = target_d;

        /* 2-stage cascaded 1-pole HPF (~300 Hz .. ~2.6 kHz) + gentle air LPF (~10 kHz). */
        float hc = 0.055f + param * 0.22f + cw * 0.10f;
        if (hc > 0.42f) hc = 0.42f;
        const float lc = 0.72f - ccw * 0.14f;
        float fb = 0.30f + param * 0.54f + amt * 0.06f;
        if (fb < 0.22f) fb = 0.22f;
        if (fb > 0.86f) fb = 0.86f;
        const float wet_g = 0.58f + amt * 0.36f;
        const float dry_g = 1.0f - 0.20f * amt;

        float hp1_l = s->lce_hp1_l, hp1_r = s->lce_hp1_r;
        float hp2_l = s->lce_hp2_l, hp2_r = s->lce_hp2_r;
        float lp_l = s->lce_lp_l, lp_r = s->lce_lp_r;
        uint32_t dub_fade = s->dub_fade;

        for (unsigned i = 0; i < frames; i++) {
            float in_l = sc_pfx_sanitize(l[i]);
            float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;
            d_cur += (target_d - d_cur) * 0.002f;

            float dl, dr;
            sc_pfx_read_stereo(buf_l, buf_r, (float)wpos - d_cur, &dl, &dr);

            /* 12 dB/oct low-cut (2 cascaded 1-pole HPFs) on echo tap */
            hp1_l = sc_pfx_state(hp1_l + hc * (dl - hp1_l));
            hp1_r = sc_pfx_state(hp1_r + hc * (dr - hp1_r));
            float h1l = dl - hp1_l;
            float h1r = dr - hp1_r;
            hp2_l = sc_pfx_state(hp2_l + hc * (h1l - hp2_l));
            hp2_r = sc_pfx_state(hp2_r + hc * (h1r - hp2_r));
            float h2l = h1l - hp2_l;
            float h2r = h1r - hp2_r;

            /* Gentle high-frequency air rolloff */
            lp_l = sc_pfx_state(lp_l + lc * (h2l - lp_l));
            lp_r = sc_pfx_state(lp_r + lc * (h2r - lp_r));

            float in_send = 0.94f;
            if (__builtin_expect(dub_fade < 64u, 0))
                in_send *= (float)(++dub_fade) * (1.0f / 64.0f);
            float clp_l = sc_pfx_soft_clip(lp_l);
            float clp_r = sc_pfx_soft_clip(lp_r);

            buf_l[wpos] = sc_pfx_state(in_l * in_send + clp_l * fb);
            buf_r[wpos] = sc_pfx_state(in_r * in_send + clp_r * fb);
            if (++wpos == SC_PFX_RING_SIZE) wpos = 0u;

            l[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(in_l * dry_g + clp_l * wet_g));
            if (r) r[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(in_r * dry_g + clp_r * wet_g));
        }
        s->lce_hp1_l = hp1_l; s->lce_hp1_r = hp1_r;
        s->lce_hp2_l = hp2_l; s->lce_hp2_r = hp2_r;
        s->lce_lp_l = lp_l; s->lce_lp_r = lp_r;
        s->lce_delay = d_cur;
        s->dub_fade = dub_fade;
        break;
    }

    case SC_PFX_MOBIUS_SAW: {
        /* Pioneer DJM-A9 / DDJ-1000 Mobius Saw:
         * 4-octave Shepard-Risset endless rising/falling sawtooth oscillator with C^1 bell window
         * (16 * p^2 * (1-p)^2 = exact zero at wrap edges), stereo detune, low-pass analog shaping,
         * and track-envelope coupling.
         *  - Beat FX: time = sweep rate (slow build-up to fast laser), param < 0.35 = falling, >= 0.35 = rising + tone.
         *  - Color FX: hook maps CW -> rising build-up, CCW -> falling dive-bomb. */
        const int rising = param >= 0.35f;
        const float bright = rising ? ((param - 0.35f) * (1.0f / 0.65f)) : ((0.35f - param) * (1.0f / 0.35f));
        const float rate_step = (1.0f / (48000.0f * 6.5f)) * sc_pfx_exp2(3.6f * time);
        const float du = rising ? rate_step : -rate_step;
        /* Keep LPF smooth enough so wet fadeouts stay click-free while preserving punchy saw harmonics. */
        const float lc = 0.12f + bright * 0.24f;

        float u = s->mob_shep_u;
        float env_track = s->mob_env;
        float lp_l = s->mob_lp_l, lp_r = s->mob_lp_r;
        float ol0 = s->mob_osc_l[0], ol1 = s->mob_osc_l[1], ol2 = s->mob_osc_l[2], ol3 = s->mob_osc_l[3];
        float or0 = s->mob_osc_r[0], or1 = s->mob_osc_r[1], or2 = s->mob_osc_r[2], or3 = s->mob_osc_r[3];

        unsigned i = 0u;
        while (i < frames) {
            unsigned chunk = frames - i;
            if (chunk > 16u) chunk = 16u;

            float inc_l[4], inc_r[4], w_bell[4];
            for (int k = 0; k < 4; ++k) {
                float p = u + 0.25f * (float)k;
                if (p >= 1.0f) p -= 1.0f;
                if (p < 0.0f) p += 1.0f;
                float fk = 55.0f * sc_pfx_exp2(4.0f * p); /* 55 Hz .. 880 Hz (4 full octaves) */
                inc_l[k] = fk * (1.0f / 48000.0f);
                inc_r[k] = fk * (1.0035f / 48000.0f);     /* +6 cents stereo width */
                float q = p * (1.0f - p);
                w_bell[k] = 16.0f * q * q;                /* exact C^1 bell: 0 at 0 & 1, 1.0 at 0.5 */
            }

            for (unsigned c = 0u; c < chunk; ++c, ++i) {
                float in_l = sc_pfx_sanitize(l[i]);
                float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;
                float abs_in = (in_l < 0.0f ? -in_l : in_l) + (in_r < 0.0f ? -in_r : in_r);
                float coeff = abs_in > env_track ? 0.008f : 0.00025f;
                env_track = sc_pfx_state(env_track + coeff * (abs_in * 0.5f - env_track));

                ol0 += inc_l[0]; if (ol0 >= 1.0f) ol0 -= 1.0f;
                ol1 += inc_l[1]; if (ol1 >= 1.0f) ol1 -= 1.0f;
                ol2 += inc_l[2]; if (ol2 >= 1.0f) ol2 -= 1.0f;
                ol3 += inc_l[3]; if (ol3 >= 1.0f) ol3 -= 1.0f;

                or0 += inc_r[0]; if (or0 >= 1.0f) or0 -= 1.0f;
                or1 += inc_r[1]; if (or1 >= 1.0f) or1 -= 1.0f;
                or2 += inc_r[2]; if (or2 >= 1.0f) or2 -= 1.0f;
                or3 += inc_r[3]; if (or3 >= 1.0f) or3 -= 1.0f;

                float saw_l = ((2.0f * ol0 - 1.0f) * w_bell[0] +
                               (2.0f * ol1 - 1.0f) * w_bell[1] +
                               (2.0f * ol2 - 1.0f) * w_bell[2] +
                               (2.0f * ol3 - 1.0f) * w_bell[3]) * 0.34f;
                float saw_r = ((2.0f * or0 - 1.0f) * w_bell[0] +
                               (2.0f * or1 - 1.0f) * w_bell[1] +
                               (2.0f * or2 - 1.0f) * w_bell[2] +
                               (2.0f * or3 - 1.0f) * w_bell[3]) * 0.34f;

                lp_l = sc_pfx_state(lp_l + lc * (saw_l - lp_l));
                lp_r = sc_pfx_state(lp_r + lc * (saw_r - lp_r));

                float osc_g = 0.24f + 0.34f * (env_track < 1.0f ? env_track : 1.0f);
                l[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(in_l * 0.62f + lp_l * osc_g));
                if (r) r[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(in_r * 0.62f + lp_r * osc_g));
            }
            u += du * (float)chunk;
            if (u >= 1.0f) u -= 1.0f;
            if (u < 0.0f) u += 1.0f;
        }
        s->mob_shep_u = u;
        s->mob_env = env_track;
        s->mob_lp_l = lp_l; s->mob_lp_r = lp_r;
        s->mob_osc_l[0] = ol0; s->mob_osc_l[1] = ol1; s->mob_osc_l[2] = ol2; s->mob_osc_l[3] = ol3;
        s->mob_osc_r[0] = or0; s->mob_osc_r[1] = or1; s->mob_osc_r[2] = or2; s->mob_osc_r[3] = or3;
        wpos = (wpos + frames) % SC_PFX_RING_SIZE;
        break;
    }

    case SC_PFX_PITCH: {
        /* Pioneer DJM-900NXS2 / DJM-A9 Beat FX Pitch (-50% to +100% -> -12 st to +12 st):
         * Pure real-time dual-head granular stereo pitch shifter (no echo tail) using exact
         * constant-sum smoothstep windowing (S(t) + S(1-t) == 1.0) so loudness stays flat.
         *  - time: -12 semitones (0.5x) at 0.0, 0 st (1.0x) at 0.5, +12 semitones (2.0x) at 1.0.
         *  - param: fine pitch trim (+-2 st around center 0.5) & grain size (20 ms .. 50 ms). */
        float semi = (time - 0.5f) * 24.0f + (param - 0.5f) * 4.0f;
        if (semi < -12.0f) semi = -12.0f;
        if (semi > 12.0f) semi = 12.0f;
        if (semi > -0.15f && semi < 0.15f) semi = 0.0f;

        float ratio;
        if (semi > 0.0f) {
            ratio = sc_pfx_exp2(semi * (1.0f / 12.0f));
        } else if (semi < 0.0f) {
            ratio = 1.0f / sc_pfx_exp2(-semi * (1.0f / 12.0f));
        } else {
            ratio = 1.0f;
        }
        const float win = 960.0f + param * 1440.0f; /* 20 ms .. 50 ms @ 48 kHz */
        const float delta = (1.0f - ratio) / win;
        float head_a = s->pitch_head;

        for (unsigned i = 0; i < frames; i++) {
            float in_l = sc_pfx_sanitize(l[i]);
            float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;

            buf_l[wpos] = in_l;
            buf_r[wpos] = in_r;

            float head_b = head_a + 0.5f;
            if (head_b >= 1.0f) head_b -= 1.0f;

            float fw = (float)wpos;
            float al, ar, bl, br;
            sc_pfx_read_stereo(buf_l, buf_r, fw - (64.0f + head_a * win), &al, &ar);
            sc_pfx_read_stereo(buf_l, buf_r, fw - (64.0f + head_b * win), &bl, &br);

            float ta = head_a < 0.5f ? (2.0f * head_a) : (2.0f * (1.0f - head_a));
            float wa = ta * ta * (3.0f - 2.0f * ta);
            float wb = 1.0f - wa;

            head_a += delta;
            if (head_a >= 1.0f) head_a -= 1.0f;
            if (head_a < 0.0f) head_a += 1.0f;
            if (++wpos == SC_PFX_RING_SIZE) wpos = 0u;

            l[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(wa * al + wb * bl));
            if (r) r[i] = sc_pfx_clamp_out(sc_pfx_soft_clip(wa * ar + wb * br));
        }
        s->pitch_head = head_a;
        break;
    }

    default:
        wpos = (wpos + frames) % SC_PFX_RING_SIZE;
        break;
    }

    s->write_pos = wpos;
}

/* Worker clears only DIRTY banks. READY -> LIVE is an acquire transfer to
 * the audio thread; LIVE -> DIRTY releases it after the last crossfade read.
 * A rapid selection waits for a prepared spare, retaining the current effect.
 * Legacy master DSP above deliberately keeps its original reset behavior. */
enum { SC_PFX_DIRTY, SC_PFX_PREPARING, SC_PFX_READY, SC_PFX_LIVE };
struct sc_pfx_instance {
    struct sc_pioneer_fx bank[2];
    unsigned bank_state[2];
    int mode, current; /* current is bank index + 1; zero means no live bank */
    unsigned fade;
    float last_l, last_r, from_l, from_r;
    float wet, time, parameter;
    unsigned time_ms;
    struct sc_pfx_ms *ms; /* optional millisecond ring (PX Beat FX only; NULL for Color FX, saves 12 MiB .bss) */
};

static inline float sc_pfx_unit(float x) {
    return !(x >= 0.0f) ? 0.0f : (x > 1.0f ? 1.0f : x);
}

/* Ordinary polling worker only. This also faults in every delay-buffer page. */
static inline void sc_pfx_instance_prepare(struct sc_pfx_instance *s) {
    for (unsigned i = 0; i < 2; ++i) {
        unsigned expected = SC_PFX_DIRTY;
        if (!__atomic_compare_exchange_n(&s->bank_state[i], &expected, SC_PFX_PREPARING,
                                         0, __ATOMIC_ACQUIRE, __ATOMIC_RELAXED)) continue;
        memset(&s->bank[i], 0, sizeof s->bank[i]);
        __atomic_store_n(&s->bank_state[i], SC_PFX_READY, __ATOMIC_RELEASE);
    }
}

/* Audio owner only: invalidate live banks without touching their buffers. */
static inline void sc_pfx_instance_reset(struct sc_pfx_instance *s) {
    for (unsigned i = 0; i < 2; ++i)
        if (__atomic_load_n(&s->bank_state[i], __ATOMIC_RELAXED) == SC_PFX_LIVE)
            __atomic_store_n(&s->bank_state[i], SC_PFX_DIRTY, __ATOMIC_RELEASE);
    if (s->ms && __atomic_load_n(&s->ms->ready, __ATOMIC_ACQUIRE) == 2 && s->ms->blend > 0) s->ms->blend = 0;
    s->mode = SC_PFX_OFF; s->current = 0; s->fade = 0;
    s->last_l = s->last_r = s->from_l = s->from_r = 0;
    s->wet = s->time = s->parameter = 0;
}

/* Slip Roll, Jet Flanger, Dub Echo, Space, Filter, Crush, Low Cut Echo, Mobius Saw and Pitch
 * put out the whole signal (dry+wet); Spiral and Pitch Echo return dry + wet, so sc_pfx_process
 * strips dry before mixing. */
static inline int sc_pfx_replaces_dry(int mode) {
    return mode == SC_PFX_SLIP_ROLL || mode == SC_PFX_FLANGER ||
           mode == SC_PFX_DUB_ECHO || mode == SC_PFX_SPACE ||
           mode == SC_PFX_FILTER || mode == SC_PFX_CRUSH ||
           mode == SC_PFX_LOW_CUT_ECHO || mode == SC_PFX_MOBIUS_SAW ||
           mode == SC_PFX_PITCH;
}

/* Zero means no prepared bank: input is unchanged; override callers keep it dry. */
static inline int sc_pfx_process(struct sc_pfx_instance *s, float *l, float *r,
                                unsigned frames, int mode, float time, float param, float wet) {
    if (!s || !l || !r) return 0;
    time = sc_pfx_unit(time); param = sc_pfx_unit(param); wet = sc_pfx_unit(wet);
    if (mode < SC_PFX_OFF || mode > SC_PFX_MAX_MODE) mode = SC_PFX_OFF;
    if (mode == SC_PFX_OFF) wet = 0.0f;
    if ((mode != s->mode || !s->current) && !s->fade) {
        int fresh = !s->current;
        for (unsigned i = 0; i < 2; ++i) {
            unsigned expected = SC_PFX_READY;
            if (!__atomic_compare_exchange_n(&s->bank_state[i], &expected, SC_PFX_LIVE,
                                             0, __ATOMIC_ACQUIRE, __ATOMIC_RELAXED)) continue;
            s->bank[i].active_mode = mode; /* all other state was cleared by worker */
            s->bank[i].controlled = 1;
            s->current = (int)i + 1; s->mode = mode; s->fade = 256;
            if (fresh) { s->time = time; s->parameter = param; }
            s->from_l = s->last_l; s->from_r = s->last_r;
            break;
        }
    }
    if (!s->current) return 0;
    /* A pending selection must not reset the current bank in planar(). */
    mode = s->mode;
    const int replaces = sc_pfx_replaces_dry(mode);
    const unsigned current = (unsigned)s->current - 1u;
    const unsigned previous = current ^ 1u;
    struct sc_pioneer_fx *const n = &s->bank[current];
    struct sc_pioneer_fx *const o = &s->bank[previous];
    struct sc_pfx_ms *const ms = s->ms;
    const int ms_ready = ms && __atomic_load_n(&ms->ready, __ATOMIC_ACQUIRE) == 2;

    enum { SC_PFX_SUBBLOCK = 32u };
    float nl[SC_PFX_SUBBLOCK], nr[SC_PFX_SUBBLOCK];
    float ol[SC_PFX_SUBBLOCK], or_[SC_PFX_SUBBLOCK];

    unsigned off = 0u;
    while (off < frames) {
        float dt = time - s->time;
        float dp = param - s->parameter;
        if (dt > -1.0e-5f && dt < 1.0e-5f) { s->time = time; dt = 0.0f; }
        if (dp > -1.0e-5f && dp < 1.0e-5f) { s->parameter = param; dp = 0.0f; }
        const int moving = (dt != 0.0f) || (dp != 0.0f);
        unsigned chunk = frames - off;
        if (moving) {
            chunk = 1u;
            s->time = sc_pfx_state(s->time + dt * (1.0f / 256.0f));
            s->parameter = sc_pfx_state(s->parameter + dp * (1.0f / 256.0f));
        } else {
            if (chunk > SC_PFX_SUBBLOCK) chunk = SC_PFX_SUBBLOCK;
            if (s->fade && chunk > s->fade) chunk = s->fade;
        }
        n->time = s->time;
        n->parameter = s->parameter;

        if (mode) {
            memcpy(nl, l + off, chunk * sizeof(float));
            memcpy(nr, r + off, chunk * sizeof(float));
            sc_pioneer_fx_planar(n, nl, nr, chunk, mode);
            if (!replaces) {
                for (unsigned j = 0u; j < chunk; ++j) {
                    nl[j] -= l[off + j];
                    nr[j] -= r[off + j];
                }
            }
        } else {
            memset(nl, 0, chunk * sizeof(float));
            memset(nr, 0, chunk * sizeof(float));
        }

        if (ms_ready && ((s->time_ms && sc_ms_effect(mode)) || ms->blend > 0.0f)) {
            if (replaces) {
                for (unsigned j = 0u; j < chunk; ++j) {
                    float sdl = sc_ms_clean(l[off + j]), sdr = sc_ms_clean(r[off + j]);
                    float wl = nl[j] - sdl, wr = nr[j] - sdr;
                    sc_ms_mix(ms, sdl, sdr, &wl, &wr, mode, s->time_ms, s->parameter, 0);
                    nl[j] = sdl + wl;
                    nr[j] = sdr + wr;
                }
            } else {
                for (unsigned j = 0u; j < chunk; ++j)
                    sc_ms_mix(ms, l[off + j], r[off + j], &nl[j], &nr[j], mode, s->time_ms, s->parameter, 0);
            }
        }

        if (s->fade) {
            int old_mode = __atomic_load_n(&s->bank_state[previous], __ATOMIC_RELAXED) == SC_PFX_LIVE ? o->active_mode : 0;
            if (old_mode) {
                memcpy(ol, l + off, chunk * sizeof(float));
                memcpy(or_, r + off, chunk * sizeof(float));
                sc_pioneer_fx_planar(o, ol, or_, chunk, old_mode);
                if (!sc_pfx_replaces_dry(old_mode)) {
                    for (unsigned j = 0u; j < chunk; ++j) {
                        ol[j] -= l[off + j];
                        or_[j] -= r[off + j];
                    }
                }
                const float from_l = s->from_l, from_r = s->from_r;
                for (unsigned j = 0u; j < chunk; ++j) {
                    float a = (float)(256u - s->fade) * (1.0f / 256.0f);
                    float old_l = from_l + a * (ol[j] - from_l);
                    float old_r = from_r + a * (or_[j] - from_r);
                    nl[j] = old_l + a * (nl[j] - old_l);
                    nr[j] = old_r + a * (nr[j] - old_r);
                    --s->fade;
                }
            } else {
                for (unsigned j = 0u; j < chunk; ++j) {
                    float a = (float)(256u - s->fade) * (1.0f / 256.0f);
                    float dl = l[off + j], dr = r[off + j];
                    nl[j] = dl + a * (nl[j] - dl);
                    nr[j] = dr + a * (nr[j] - dr);
                    --s->fade;
                }
            }
            if (!s->fade && __atomic_load_n(&s->bank_state[previous], __ATOMIC_RELAXED) == SC_PFX_LIVE)
                __atomic_store_n(&s->bank_state[previous], SC_PFX_DIRTY, __ATOMIC_RELEASE);
        }

        if (wet == 0.0f && s->wet < 1.0e-6f) {
            s->wet = 0.0f;
            s->last_l = sc_pfx_clamp_out(nl[chunk - 1u]);
            s->last_r = sc_pfx_clamp_out(nr[chunk - 1u]);
        } else if (wet == 1.0f && s->wet == 1.0f) {
            for (unsigned j = 0u; j < chunk; ++j) {
                l[off + j] = sc_pfx_clamp_out(nl[j]);
                r[off + j] = sc_pfx_clamp_out(nr[j]);
            }
            s->last_l = l[off + chunk - 1u];
            s->last_r = r[off + chunk - 1u];
        } else {
            float w = s->wet;
            float last_l = s->last_l, last_r = s->last_r;
            for (unsigned j = 0u; j < chunk; ++j) {
                w = sc_pfx_state(w + (wet - w) * (1.0f / 256.0f));
                last_l = sc_pfx_clamp_out(nl[j]);
                last_r = sc_pfx_clamp_out(nr[j]);
                if (wet == 0.0f && w < 1.0e-6f) { w = 0.0f; continue; }
                float inv_w = 1.0f - w;
                l[off + j] = sc_pfx_clamp_out(l[off + j] * inv_w + last_l * w);
                r[off + j] = sc_pfx_clamp_out(r[off + j] * inv_w + last_r * w);
            }
            s->wet = w;
            s->last_l = last_l;
            s->last_r = last_r;
        }
        off += chunk;
    }
    return 1;
}

#endif
