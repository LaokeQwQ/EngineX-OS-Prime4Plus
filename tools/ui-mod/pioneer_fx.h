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
    SC_PFX_SPIRAL = 1,     /* Pioneer DJM Spiral: pitch-shifting feedback delay */
    SC_PFX_PITCH_ECHO = 2, /* Pioneer Pitch Echo: harmonic pitch-shifted recirculation delay */
    SC_PFX_SLIP_ROLL = 3,  /* Pioneer Slip Roll: beat-slice circular loop repeater */
    SC_PFX_DUB_ECHO = 4,   /* Pioneer Sound Color FX Dub Echo: resonant band-pass + tape saturation echo */
    SC_PFX_SPACE = 5,      /* Pioneer Sound Color FX Space: lush multi-tap allpass reverb + delay */
    SC_PFX_FLANGER = 6,    /* #195 Jet Flanger: selector only, the master menu and its parser do not list it */
    SC_PFX_FILTER = 7,     /* Pioneer Sound Color FX Filter: bipolar 24 dB/oct resonant LPF/HPF */
    /* 8..17: styles of the new Color FX engine (colorfx/cfx_all.h) only. The classic engine (sc_pfx_process, the PX
     * selector, the master output) treats every one of them as OFF; 6 (the Jet Flanger) is "jet" in the new engine. */
    SC_PFX_CRUSH = 8,
    SC_PFX_ECHO = 9,
    SC_PFX_NOISE = 10,
    SC_PFX_PITCH = 11,
    SC_PFX_REVERB = 12,
    SC_PFX_SWEEP = 13,
    SC_PFX_GATE_COMP = 14,
    SC_PFX_AUTO_TUNE = 15,
    SC_PFX_LOW_CUT_ECHO = 16,
    SC_PFX_MOBIUS_SAW = 17
};
#define SC_PFX_MAX_MODE SC_PFX_PITCH

/* The delay ring holds one second at the highest render rate (96 kHz); the 48 kHz tuning below it is 500 ms .. 1 s of
 * that. The Slip Roll slice is 12000 frames and its crossfade 64 frames at 48 kHz (250 ms and 1.3 ms), scaled with the
 * render rate up to 2x, so its buffer holds SC_PFX_ROLL_MAX. */
#define SC_PFX_RING_SIZE 96000u
#define SC_PFX_ROLL_FRAMES 12000u
#define SC_PFX_ROLL_XFADE 64u
#define SC_PFX_ROLL_MAX (2u * SC_PFX_ROLL_FRAMES)

/* Test builds define SC_PFX_GUARD_ARRAYS: every delay buffer is followed by a guard array (test_color_fx_guards.c poisons
 * them under ASan and checks them for writes), so an index past a buffer's end is caught inside the struct. */
#ifdef SC_PFX_GUARD_ARRAYS
#define SC_PFX_GUARD_LEN 64
#define SC_PFX_GUARD(n) float n##_guard[SC_PFX_GUARD_LEN];
#else
#define SC_PFX_GUARD(n)
#endif

/* One set of Filter coefficients, side * 2 + stage as the index: a1, a2, a3 of the two TPT-SVF stages of both sides, the
 * damping of each side's second stage and the weight of the high-pass side (0 .. 1 across the centre dead band). A plain
 * float array so that the per-sample step is one loop. */
#define SC_PFX_FLT_N 15
struct sc_pfx_flt_set {
    float v[SC_PFX_FLT_N]; /* a1[4], a2[4], a3[4], k2[2], w */
};
#define SC_PFX_FLT_A1(set) ((set).v)
#define SC_PFX_FLT_A2(set) ((set).v + 4)
#define SC_PFX_FLT_A3(set) ((set).v + 8)
#define SC_PFX_FLT_K2(set) ((set).v + 12)
#define SC_PFX_FLT_W(set) ((set).v[14])

struct sc_pioneer_fx {
    float buf_l[SC_PFX_RING_SIZE];
    SC_PFX_GUARD(buf_l)
    float buf_r[SC_PFX_RING_SIZE];
    SC_PFX_GUARD(buf_r)
    uint32_t write_pos;
    int active_mode;
    /* Zero preserves the legacy master effect behavior. */
    int controlled;
    float time, parameter;
    /* #518: this bank plays for a Beat FX unit (the PX selector), whose Wet/Dry decides the balance. 0 = Color FX knob and master. */
    int beat_fx;
    /* The same two, one coefficient block (SC_PFX_COEF_BLOCK samples) ahead on the path the smoother is taking to the knob:
     * the Filter evaluates its law there, so its interpolated coefficients are exactly the law's at every block boundary
     * and do not trail the knob by a block. Equal to time / parameter when nothing moves. */
    float time_ahead, param_ahead;
    /* Render rate in Hz of the callback this bank runs in; 0 means 48000 (legacy and Beat FX). Color FX sets it from
     * the measured master rate (engine_ui_hook.c cfx_render_rate) so cutoffs and delay times are the same in Hz and ms. */
    unsigned rate, rate_seen;
    float rate_sc, rate_isc;  /* rate / 48000 and its inverse, clamped to 0.5 .. 2 (the ring holds 500 ms at 96 kHz) */
    uint32_t ring_len;        /* length of the delay ring in use: 48000 up to a 48 kHz render rate (exactly the legacy ring), 96000 above it */
    uint32_t coef_cnt;        /* samples until the next coefficient refresh (Color FX styles recompute per block, not per sample) */
    float c_hc, c_lc;         /* Dub Echo / Space one-pole coefficients at this rate */
    float c_pe;               /* Pitch Echo low-pass coefficient at this rate (0.40 at 48 kHz) */
    float duck;               /* 0 normally; sc_pfx_process raises it to 1 around a rate change: the delay lines are fed by (1 - duck), so
                               * what they record after the clear fades in and no step comes back out of them later */
    float flt_ob_lp;          /* octaves between the 20 kHz of the Filter law and its open corner (0.49 x rate) */
    /* Incremental clear for a real rate change (sc_pfx_rate_clear): the region being cleared and the offset in it, and
     * whether the lines are already empty so that sc_pfx_rate_sync must not clear them again in the audio callback. */
    uint32_t clr_reg, clr_off;
    int pre_cleared;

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
    float roll_buf_l[SC_PFX_ROLL_MAX];
    SC_PFX_GUARD(roll_buf_l)
    float roll_buf_r[SC_PFX_ROLL_MAX];
    SC_PFX_GUARD(roll_buf_r)
    uint32_t roll_captured; /* number of frames captured, up to SC_PFX_ROLL_FRAMES */
    uint32_t roll_play_pos; /* playback index [0, SC_PFX_ROLL_FRAMES) */
    int roll_active;        /* 1 once slice is fully captured */

    /* Dub Echo: resonant bandpass (HPF + LPF) + tape saturation */
    float dub_hp_l, dub_hp_r;
    float dub_lp_l, dub_lp_r;
    uint32_t dub_fade;

    /* Space: multi-tap delay + decorrelated L/R allpass diffusers */
    /* Allpass lengths are 149/173, 373/409 and 541/587 samples at 48 kHz, scaled with the rate (up to 2x). */
    float ap1_l[298];
    SC_PFX_GUARD(ap1_l)
    float ap1_r[346];
    SC_PFX_GUARD(ap1_r)
    uint32_t ap1_pos_l, ap1_pos_r;
    float ap2_l[746];
    SC_PFX_GUARD(ap2_l)
    float ap2_r[818];
    SC_PFX_GUARD(ap2_r)
    uint32_t ap2_pos_l, ap2_pos_r;
    float ap3_l[1082];
    SC_PFX_GUARD(ap3_l)
    float ap3_r[1174];
    SC_PFX_GUARD(ap3_r)
    uint32_t ap3_pos_l, ap3_pos_r;
    float space_lp_l, space_lp_r;

    /* Jet Flanger: sweep phase 0..1 and the low-pass that keeps bass out of the comb. fl_step: the phase per sample of a sweep
     * that lasts the deck's beat division (#342); 0 = the sweep time of `time`. */
    float fl_step;
    float fl_phase;
    float fl_lp_l, fl_lp_r;
    int fl_cache_valid;
    uint32_t fl_param_age, fl_time_age;
    float fl_cached_param, fl_cached_time;
    float fl_g, fl_level, fl_step;

    /* Filter: two cascaded 2-pole TPT-SVF stages (24 dB/oct) per channel and per side. Both sides always run, so the one
     * that engages starts warm: side 0 is the low-pass chain, side 1 the high-pass chain, index side * 2 + stage. The idle
     * side sits at its open corner (transparent) and follows the input. */
    float flt_ic1_l[4], flt_ic2_l[4];
    float flt_ic1_r[4], flt_ic2_r[4];
    /* Coefficients: the set the filter runs (cur), the set the law asks for at the next block boundary (tgt) and the
     * per-sample step from one to the other (step). The law is evaluated once per SC_PFX_COEF_BLOCK samples, but the filter
     * never sees a block's worth of change at once: cur moves in a straight line to tgt over the block, so a fast knob
     * move gives no step at a block edge (a Filter that applies each new set whole changed one output sample by 0.027 FS
     * on a 5 kHz tone). flt_live is 0 in a cleared bank, after a style change and after a rate change: the next refresh
     * then sets cur = tgt, there being no earlier set to move from. */
    struct sc_pfx_flt_set cur, tgt, step;
    int flt_live;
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

/* Color FX style lines (pioneer_fx=, pioneer_fx_<type>=): the classic names, "jet" (6) and the new-engine names.
 * Only the Color FX parsers use this; the PX selector and the master output keep sc_pioneer_fx_parse(), which rejects them. */
static inline int sc_cfx_style_parse(const char *val)
{
    int style = sc_pioneer_fx_parse(val);
    if (style != SC_PFX_OFF || !val)
        return style;
    while (*val == ' ' || *val == '\t')
        val++;
    char buf[32];
    size_t i = 0;
    while (val[i] && val[i] != ' ' && val[i] != '\t' && val[i] != '\r' && val[i] != '\n' && i < sizeof(buf) - 1) {
        buf[i] = val[i];
        i++;
    }
    buf[i] = '\0';
    static const struct { const char *name; int style; } names[] = {
        {"jet", SC_PFX_FLANGER}, {"crush", SC_PFX_CRUSH}, {"echo", SC_PFX_ECHO}, {"noise", SC_PFX_NOISE},
        {"pitch", SC_PFX_PITCH}, {"reverb", SC_PFX_REVERB}, {"sweep", SC_PFX_SWEEP},
        {"gate_comp", SC_PFX_GATE_COMP}, {"auto_tune", SC_PFX_AUTO_TUNE},
        {"low_cut_echo", SC_PFX_LOW_CUT_ECHO}, {"mobius_saw", SC_PFX_MOBIUS_SAW},
    };
    for (size_t k = 0; k < sizeof names / sizeof names[0]; ++k)
        if (!strcmp(buf, names[k].name))
            return names[k].style;
    return SC_PFX_OFF;
}

/* The classic engine plays 1..5 and 7 (6 is the selector-only Jet Flanger). */
static inline int sc_cfx_style_is_classic(int style)
{
    return style >= SC_PFX_SPIRAL && style <= SC_PFX_FILTER && style != SC_PFX_FLANGER;
}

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

/* Linear interpolation read from ring buffer */
static inline float sc_pfx_read_ring(const float *buf, uint32_t len, float fpos)
{
    while (fpos < 0.0f)
        fpos += (float)len;
    while (fpos >= (float)len)
        fpos -= (float)len;

    uint32_t i0 = (uint32_t)fpos;
    uint32_t i1 = (i0 + 1 == len) ? 0 : i0 + 1;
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

/* ---- Color FX rate handling (Dub Echo, Space, Filter) ----
 * Every constant below that was tuned at 48 kHz is a time or a frequency; at another render rate it is rescaled so a
 * knob position gives the same cutoff in Hz and the same delay in ms. No libm, no allocation. */
#define SC_PFX_BASE_RATE 48000.0f
#define SC_PFX_FLT_LP_TOP 20000.0f /* the Filter law's low-pass corner at the start of its travel (Hz) */
#define SC_PFX_FLT_OPEN 0.49f      /* the low-pass open corner as a fraction of the rate */
#define SC_PFX_COEF_BLOCK 16u /* coefficient refresh interval in samples (0.33 ms at 48 kHz) */

/* log2(x) for 0 < x <= 1 (result <= 0), from the exponent bits and an atanh series on the mantissa (error < 1e-5). */
static inline float sc_pfx_log2_unit(float x)
{
    if (!(x > 1.0e-30f)) return -99.0f;
    if (x >= 1.0f) return 0.0f;
    uint32_t b;
    memcpy(&b, &x, sizeof b);
    int e = (int)((b >> 23) & 0xffu) - 127;
    b = (b & 0x007fffffu) | 0x3f800000u;
    float m;
    memcpy(&m, &b, sizeof m);
    float t = (m - 1.0f) / (m + 1.0f), t2 = t * t;
    float ln = 2.0f * t * (1.0f + t2 * (0.33333334f + t2 * (0.2f + t2 * 0.14285715f)));
    return (float)e + ln * 1.442695f;
}

/* A one-pole coefficient tuned at 48 kHz, moved to another rate: 1 - (1 - c)^(48000 / rate). Same corner frequency. */
static inline float sc_pfx_pole_rate(float c, float inv_sc)
{
    if (inv_sc > 0.9999f && inv_sc < 1.0001f) return c;
    if (!(c > 0.0f)) return 0.0f;
    if (c >= 1.0f) return 1.0f;
    float y = -inv_sc * sc_pfx_log2_unit(1.0f - c);
    if (y > 15.0f) return 1.0f;
    return 1.0f - 1.0f / sc_pfx_exp2(y);
}

/* The render rate a bank runs at: scale 0.5 .. 2 against 48 kHz. Refreshes the cached pair when the rate changes. */
static inline void sc_pfx_rate_sync(struct sc_pioneer_fx *s)
{
    if (s->rate_sc > 0.0f && s->rate == s->rate_seen) return;
    unsigned r = s->rate ? s->rate : 48000u;
    float sc = (float)r * (1.0f / SC_PFX_BASE_RATE);
    if (sc < 0.5f) sc = 0.5f;
    if (sc > 2.0f) sc = 2.0f;
    /* A second of ring at the render rate. A ring that stays 48000 long up to 48 kHz keeps the legacy sound bit for bit (the
     * read position's float precision depends on the ring length). */
    uint32_t nl = sc > 1.0f ? SC_PFX_RING_SIZE : SC_PFX_RING_SIZE / 2u;
    if (s->rate_sc > 0.0f && sc != s->rate_sc) {
        /* A real change of rate (sc_pfx_process has faded the wet path out first). What the lines hold was recorded at the
         * old rate and would come back at the wrong time, with a step where the old write head was: they start empty, the
         * way a stream that restarts does. Window heads are positions in samples: the same fraction of the new window. */
        float k = sc / s->rate_sc;
        /* Color FX empties the lines in small steps while the wet path is silent (sc_pfx_rate_clear) and sets pre_cleared;
         * a caller that changes the rate directly (the tests, a bank without an instance) still clears here, in one go. */
        if (!s->pre_cleared) {
            memset(s->buf_l, 0, nl * sizeof(float));
            memset(s->buf_r, 0, nl * sizeof(float));
            memset(s->ap1_l, 0, sizeof(s->ap1_l));
            memset(s->ap1_r, 0, sizeof(s->ap1_r));
            memset(s->ap2_l, 0, sizeof(s->ap2_l));
            memset(s->ap2_r, 0, sizeof(s->ap2_r));
            memset(s->ap3_l, 0, sizeof(s->ap3_l));
            memset(s->ap3_r, 0, sizeof(s->ap3_r));
        }
        s->pre_cleared = 0;
        s->clr_reg = s->clr_off = 0;
        s->write_pos = 0;
        s->ap1_pos_l = s->ap1_pos_r = s->ap2_pos_l = s->ap2_pos_r = s->ap3_pos_l = s->ap3_pos_r = 0;
        /* and so do the one-poles that feed them back, or their old value would come out of the lines as a step */
        s->dub_hp_l = s->dub_hp_r = s->dub_lp_l = s->dub_lp_r = 0.0f;
        s->space_lp_l = s->space_lp_r = s->pe_lp_l = s->pe_lp_r = s->spiral_lp_l = s->spiral_lp_r = 0.0f;
        s->spiral_head_a *= k;
        s->pe_head_fifth *= k;
        s->pe_head_octave *= k;
        s->roll_captured = 0;
        s->roll_play_pos = 0;
        s->roll_active = 0;
        s->dub_fade = 0;
    }
    s->ring_len = nl;
    s->rate_sc = sc;
    s->rate_isc = 1.0f / sc;
    s->rate_seen = s->rate;
    s->c_pe = sc_pfx_pole_rate(0.40f, s->rate_isc);
    {
        /* log2(0.49 x rate / 20000), only when the open corner is above the law's 20 kHz */
        float lp_open = SC_PFX_FLT_OPEN * (float)r;
        s->flt_ob_lp = lp_open > SC_PFX_FLT_LP_TOP ? -sc_pfx_log2_unit(SC_PFX_FLT_LP_TOP / lp_open) : 0.0f;
    }
    s->coef_cnt = 0;
    s->flt_live = 0;
}

/* tan(x) for 0 < x < pi/2 with no libm: the Pade form up to pi/4, and 1 / tan(pi/2 - x) above it, so a cutoff right up
 * to 0.49 x the rate (x = 1.54) is as accurate as one in the middle of the band (the Pade form alone stops at x = 1.26, 0.4 x the rate). */
static inline float sc_pfx_tan_pade(float x)
{
    float x2 = x * x;
    float x4 = x2 * x2;
    return x * (945.0f - 105.0f * x2 + x4) / (945.0f - 420.0f * x2 + 15.0f * x4);
}
static inline float sc_pfx_tan_wide(float x)
{
    if (x < 1.0e-5f) x = 1.0e-5f;
    if (x <= 0.7853982f) return sc_pfx_tan_pade(x);
    float y = 1.5707963f - x;
    if (y < 1.0e-4f) y = 1.0e-4f;
    return 1.0f / sc_pfx_tan_pade(y);
}

/* ---- Filter law (all frequencies in Hz) ----
 * The knob's distance from centre, with a 0.5 % neutral dead band each side, is amt 0..1. Low-pass (left) sweeps from
 * fully open down to 45 Hz, high-pass (right) from fully open up to 9 kHz, exponential in amt, so the first millimetre
 * of travel moves the cutoff a little and there is no dry/filtered crossfade to phase.
 * "Fully open" is not a corner inside the band: a 24 dB/oct filter with its corner at 20 kHz is already 4 dB down at
 * 18 kHz. The low-pass opens to 0.49 x the render rate (the bilinear warp puts the whole audible band far below it) and
 * the high-pass to 1.25 Hz, and each joins the Hz law over the first SC_PFX_FLT_BLEND of the travel (the law's own 20 kHz /
 * 20 Hz at the end of it), so at 18 kHz or 40 Hz the filter just outside the dead band is flat within 0.1 dB and the
 * cutoff at a given travel is the same Hz at every rate from then on. */
#define SC_PFX_FLT_DEAD 0.005f
#define SC_PFX_FLT_LP_OCT 8.7959f /* log2(20000 / 45) */
#define SC_PFX_FLT_HP_BOTTOM 20.0f
#define SC_PFX_FLT_HP_OCT 8.8138f /* log2(9000 / 20) */
#define SC_PFX_FLT_HP_OPEN_OCT 4.0f /* the high-pass opens 4 octaves below 20 Hz */
#define SC_PFX_FLT_BLEND 0.10f
#define SC_PFX_FLT_Q_MAX 4.0f
#define SC_PFX_FLT_Q_RISE 0.15f /* the resonance reaches its end value over this much of the travel */
#define SC_PFX_BUTTERWORTH_Q 0.7071068f
static inline float sc_pfx_filter_amt(float time)
{
    float a = time < 0.5f ? 0.5f - time : time - 0.5f;
    if (a <= SC_PFX_FLT_DEAD) return 0.0f;
    a = (a - SC_PFX_FLT_DEAD) * (1.0f / (0.5f - SC_PFX_FLT_DEAD));
    return a > 1.0f ? 1.0f : a;
}
/* Cutoff in Hz for the render rate. ob_lp is log2(0.49 x rate / 20000), kept per bank (sc_pfx_rate_sync). */
static inline float sc_pfx_filter_fc(int hp, float amt, unsigned rate, float ob_lp)
{
    float s = amt * (1.0f / SC_PFX_FLT_BLEND);
    float b = s < 1.0f ? (1.0f - s) * (1.0f - s) : 0.0f; /* 1 at the centre, 0 at the end of the blend */
    float fc;
    if (hp) {
        fc = SC_PFX_FLT_HP_BOTTOM * sc_pfx_exp2(SC_PFX_FLT_HP_OCT * amt);
        if (b > 0.0f) fc /= sc_pfx_exp2(SC_PFX_FLT_HP_OPEN_OCT * b);
        return fc;
    }
    fc = SC_PFX_FLT_LP_TOP / sc_pfx_exp2(SC_PFX_FLT_LP_OCT * amt);
    if (b > 0.0f && ob_lp > 0.0f) fc *= sc_pfx_exp2(ob_lp * b);
    float top = SC_PFX_FLT_OPEN * (float)(rate ? rate : 48000u);
    return fc > top ? top : fc;
}
/* Resonance of the second stage, "fast plateau": Butterworth at centre, rising to its end value over the first 15 % of
 * the travel (smoothstep) and holding it to the end, as on a DJ mixer, so a quarter turn already has the character. The
 * end value is 0.707 + 0.6 + 3 x Parameter: Q 2.8 at Parameter 0.5 (what the hook sends), a +9.3 dB peak at Parameter 1,
 * capped at Q 4. The smoothstep keeps the sub-bass bump on the high-pass side near zero for the first few percent. */
static inline float sc_pfx_filter_q(float amt, float param)
{
    float q_end = SC_PFX_BUTTERWORTH_Q + 0.60f + 3.00f * param;
    if (q_end > SC_PFX_FLT_Q_MAX) q_end = SC_PFX_FLT_Q_MAX;
    float u = amt * (1.0f / SC_PFX_FLT_Q_RISE);
    if (u > 1.0f) u = 1.0f;
    return SC_PFX_BUTTERWORTH_Q + (q_end - SC_PFX_BUTTERWORTH_Q) * (u * u * (3.0f - 2.0f * u));
}
static inline void sc_pfx_filter_side(struct sc_pioneer_fx *s, int side, float fc, float k2)
{
    unsigned rate = s->rate ? s->rate : 48000u;
    float g = sc_pfx_tan_wide(3.14159265f * fc / (float)rate);
    float k1 = 1.4142136f;
    float *a1 = SC_PFX_FLT_A1(s->tgt) + side * 2, *a2 = SC_PFX_FLT_A2(s->tgt) + side * 2, *a3 = SC_PFX_FLT_A3(s->tgt) + side * 2;
    SC_PFX_FLT_K2(s->tgt)[side] = k2;
    a1[0] = 1.0f / (1.0f + g * (g + k1));
    a2[0] = g * a1[0];
    a3[0] = g * a2[0];
    a1[1] = 1.0f / (1.0f + g * (g + k2));
    a2[1] = g * a1[1];
    a3[1] = g * a2[1];
}
/* The law's coefficients for the knob position, into the target set. */
static inline void sc_pfx_filter_coefs(struct sc_pioneer_fx *s, float time, float param)
{
    float amt = sc_pfx_filter_amt(time);
    int hp = time > 0.5f;
    unsigned rate = s->rate ? s->rate : 48000u;
    /* The side the knob is on follows the law; the other stays at its open corner and keeps following the input. */
    sc_pfx_filter_side(s, hp, sc_pfx_filter_fc(hp, amt, rate, s->flt_ob_lp), 1.0f / sc_pfx_filter_q(amt, param));
    sc_pfx_filter_side(s, !hp, sc_pfx_filter_fc(!hp, 0.0f, rate, s->flt_ob_lp), 1.0f / SC_PFX_BUTTERWORTH_Q);
    /* Across the dead band both sides are open and in phase, so the hand-over is a blend of two transparent signals. */
    float w = (time - (0.5f - SC_PFX_FLT_DEAD)) * (1.0f / (2.0f * SC_PFX_FLT_DEAD));
    SC_PFX_FLT_W(s->tgt) = w < 0.0f ? 0.0f : (w > 1.0f ? 1.0f : w);
}
/* A block boundary: the running set lands exactly on the target the last boundary asked for (no drift from the per-sample
 * adds), the law is evaluated for the knob one block ahead, and the step to it is spread over the next SC_PFX_COEF_BLOCK
 * samples. Without flt_live (the first block, a reset, a new rate) there is no earlier target: the running set is the law
 * at the knob as it is now, and it moves toward the one a block ahead all the same. */
static inline void sc_pfx_filter_block(struct sc_pioneer_fx *s, float time, float param, float time_ahead, float param_ahead)
{
    if (!s->flt_live) {
        sc_pfx_filter_coefs(s, time, param);
        s->flt_live = 1;
    }
    s->cur = s->tgt;
    sc_pfx_filter_coefs(s, time_ahead, param_ahead);
    for (int k = 0; k < SC_PFX_FLT_N; ++k)
        s->step.v[k] = (s->tgt.v[k] - s->cur.v[k]) * (1.0f / (float)SC_PFX_COEF_BLOCK);
}
/* One side's two stages for one channel: Butterworth stage 1 -> soft clip -> resonant stage 2. Returns the stage-2
 * output before the final soft clip, so the sides can be blended first. */
static inline float sc_pfx_filter_chain(float x, float *ic1, float *ic2, const float *a1, const float *a2, const float *a3,
                                        float k2, int hp)
{
    const float k1 = 1.4142136f;
    float v3 = x - ic2[0];
    float v1 = a1[0] * ic1[0] + a2[0] * v3;
    float v2 = ic2[0] + a2[0] * ic1[0] + a3[0] * v3;
    ic1[0] = sc_pfx_state(2.0f * v1 - ic1[0]);
    ic2[0] = sc_pfx_state(2.0f * v2 - ic2[0]);
    float s1 = sc_pfx_soft_clip(hp ? (x - k1 * v1 - v2) : v2);
    v3 = s1 - ic2[1];
    v1 = a1[1] * ic1[1] + a2[1] * v3;
    v2 = ic2[1] + a2[1] * ic1[1] + a3[1] * v3;
    ic1[1] = sc_pfx_state(2.0f * v1 - ic1[1]);
    ic2[1] = sc_pfx_state(2.0f * v2 - ic2[1]);
    return hp ? (s1 - k2 * v1 - v2) : v2;
}

/* #342: Space on a Beat FX unit has the deck's Feedback control: a short room at 0, the Color FX value at the deck's 80 %, a
 * long tail at 1. Not inlined: a product shared with the Color FX formula changes that one's rounding (test_px_off_golden.c). */
static __attribute__((noinline)) float sc_pfx_space_feedback(float param, float amt)
{
    float fb = 0.20f + param * 0.585f + amt * 0.12f;
    return fb > 0.80f ? 0.80f : fb;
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

    sc_pfx_rate_sync(s);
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
        for (int k = 0; k < 4; ++k)
            s->flt_ic1_l[k] = s->flt_ic2_l[k] = s->flt_ic1_r[k] = s->flt_ic2_r[k] = 0.0f;
        s->coef_cnt = 0;
        s->flt_live = 0;
        s->ap1_pos_l = s->ap1_pos_r = 0;
        s->ap2_pos_l = s->ap2_pos_r = 0;
        s->ap3_pos_l = s->ap3_pos_r = 0;
        memset(s->buf_l, 0, s->ring_len * sizeof(float));
        memset(s->buf_r, 0, s->ring_len * sizeof(float));
        /* The slice is captured whole before it plays, so only the 48 kHz length is cleared (as before) */
        memset(s->roll_buf_l, 0, SC_PFX_ROLL_FRAMES * sizeof(float));
        memset(s->roll_buf_r, 0, SC_PFX_ROLL_FRAMES * sizeof(float));
        memset(s->ap1_l, 0, sizeof(s->ap1_l));
        memset(s->ap1_r, 0, sizeof(s->ap1_r));
        memset(s->ap2_l, 0, sizeof(s->ap2_l));
        memset(s->ap2_r, 0, sizeof(s->ap2_r));
        memset(s->ap3_l, 0, sizeof(s->ap3_l));
        memset(s->ap3_r, 0, sizeof(s->ap3_r));
    }

    const float rsc = s->rate_sc, risc = s->rate_isc;
    const uint32_t rlen = s->ring_len;
    const float time = s->controlled ? s->time : 0.5f;
    const float param = s->controlled ? s->parameter : 0.5f;
    const float time_ahead = s->controlled ? s->time_ahead : 0.5f;
    const float param_ahead = s->controlled ? s->param_ahead : 0.5f;
    /* Times tuned at 48 kHz, in samples there: scaled by the render rate (exactly 1.0 at rate 0 and 48 kHz) */
    const float delay = (s->controlled ? 4800.0f + time * 38400.0f : 24000.0f) * rsc;
    const float feedback = s->controlled ? 0.15f + param * 0.70f : 0.68f;
    const uint32_t roll_base = s->controlled ? 512u + (uint32_t)(time * (SC_PFX_ROLL_FRAMES - 512u)) : SC_PFX_ROLL_FRAMES;
    const uint32_t roll_frames = rsc == 1.0f ? roll_base : (uint32_t)((float)roll_base * rsc + 0.5f);
    const uint32_t roll_xfade = rsc == 1.0f ? SC_PFX_ROLL_XFADE : (uint32_t)((float)SC_PFX_ROLL_XFADE * rsc + 0.5f);
    uint32_t wpos = s->write_pos;
    float *const buf_l = s->buf_l;
    float *const buf_r = s->buf_r;

    for (unsigned i = 0; i < frames; i++) {
        float in_l = sc_pfx_sanitize(l[i]);
        float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;
        float out_l = in_l, out_r = in_r;
        const float feed = 1.0f - s->duck;
        /* Rate 0 is the legacy path (Beat FX routes, and Color FX until the render rate is measured): Dub Echo and Space
         * keep their per-sample coefficients bit for bit (test_px_off_golden.c). The Filter always works per block. */
        const int refresh = s->coef_cnt == 0 || (!s->rate && mode != SC_PFX_FILTER);
        s->coef_cnt = refresh ? SC_PFX_COEF_BLOCK - 1u : s->coef_cnt - 1u;

        switch (mode) {
        case SC_PFX_SPIRAL: {
            /* Spiral: variable fractional delay pitch-shifting recirculation delay */
            const float D = delay;
            const float W = 4096.0f * rsc;
            const float speed = s->controlled ? 0.005f + param * 0.15f : 0.05f; /* pitch upward shift increment per sample */

            float pA = head_a * inv_W;
            float pB = pA + 0.5f;
            if (pB >= 1.0f) pB -= 1.0f;
            float wA = 1.0f - 2.0f * (pA < 0.5f ? (0.5f - pA) : (pA - 0.5f));
            float wB = 1.0f - wA;

            float posA = (float)wpos - D + pA * W;
            float posB = (float)wpos - D + pB * W;

            float dlA = sc_pfx_read_ring(s->buf_l, rlen, posA);
            float dlB = sc_pfx_read_ring(s->buf_l, rlen, posB);
            float dl = wA * dlA + wB * dlB;

            float drA = sc_pfx_read_ring(s->buf_r, rlen, posA);
            float drB = sc_pfx_read_ring(s->buf_r, rlen, posB);
            float dr = wA * drA + wB * drB;

            s->spiral_head_a += speed;
            if (s->spiral_head_a >= W)
                s->spiral_head_a -= W;
            if (s->spiral_head_a >= W)
                s->spiral_head_a = 0.0f;

            float fb_l = controlled ? sc_pfx_soft_clip(dl * feedback) : sc_pfx_soft_sat(dl * feedback);
            float fb_r = controlled ? sc_pfx_soft_clip(dr * feedback) : sc_pfx_soft_sat(dr * feedback);
            buf_l[wpos] = sc_pfx_state(in_l + fb_l);
            buf_r[wpos] = sc_pfx_state(in_r + fb_r);
            if (++wpos == SC_PFX_RING_SIZE) wpos = 0u;

            s->buf_l[wpos] = sc_pfx_state(in_l * feed + fb_l);
            s->buf_r[wpos] = sc_pfx_state(in_r * feed + fb_r);

            out_l = in_l + (s->controlled ? sc_pfx_soft_clip(dl) : dl * 0.70f);
            out_r = in_r + (s->controlled ? sc_pfx_soft_clip(dr) : dr * 0.70f);
            break;
        }
        s->spiral_head_a = head_a;
        break;
    }

        case SC_PFX_PITCH_ECHO: {
            /* Pitch Echo: dual harmonic octave/fifth pitch-shifted delay with 1st-order low-pass */
            const float D = delay;
            const float W1 = 3072.0f * rsc; /* Fifth window */
            const float W2 = 2048.0f * rsc; /* Octave window */

        for (unsigned i = 0; i < frames; i++) {
            float in_l = sc_pfx_sanitize(l[i]);
            float in_r = r ? sc_pfx_sanitize(r[i]) : 0.0f;
            float base_pos = (float)wpos - D;

            float p1A = head_fifth * inv_W1;
            float p1B = p1A + 0.5f;
            if (p1B >= 1.0f) p1B -= 1.0f;
            float w1A = 1.0f - 2.0f * (p1A < 0.5f ? (0.5f - p1A) : (p1A - 0.5f));
            float w1B = 1.0f - w1A;
            float pos1A = (float)wpos - D + p1A * W1;
            float pos1B = (float)wpos - D + p1B * W1;
            float t1_l = w1A * sc_pfx_read_ring(s->buf_l, rlen, pos1A) + w1B * sc_pfx_read_ring(s->buf_l, rlen, pos1B);
            float t1_r = w1A * sc_pfx_read_ring(s->buf_r, rlen, pos1A) + w1B * sc_pfx_read_ring(s->buf_r, rlen, pos1B);

            s->pe_head_fifth += 0.5f;
            if (s->pe_head_fifth >= W1)
                s->pe_head_fifth -= W1;
            if (s->pe_head_fifth >= W1)
                s->pe_head_fifth = 0.0f;

            /* Tap 2: Octave (pitch ratio 2.0) */
            float p2A = s->pe_head_octave / W2;
            float p2B = p2A + 0.5f;
            if (p2B >= 1.0f) p2B -= 1.0f;
            float w2A = 1.0f - 2.0f * (p2A < 0.5f ? (0.5f - p2A) : (p2A - 0.5f));
            float w2B = 1.0f - w2A;
            float pos2A = (float)wpos - D + p2A * W2;
            float pos2B = (float)wpos - D + p2B * W2;
            float t2_l = w2A * sc_pfx_read_ring(s->buf_l, rlen, pos2A) + w2B * sc_pfx_read_ring(s->buf_l, rlen, pos2B);
            float t2_r = w2A * sc_pfx_read_ring(s->buf_r, rlen, pos2A) + w2B * sc_pfx_read_ring(s->buf_r, rlen, pos2B);

            s->pe_head_octave += 1.0f;
            if (s->pe_head_octave >= W2)
                s->pe_head_octave -= W2;
            if (s->pe_head_octave >= W2)
                s->pe_head_octave = 0.0f;

            float fb_l = controlled ? sc_pfx_soft_clip(lp_l * feedback) : sc_pfx_soft_sat(lp_l * 0.65f);
            float fb_r = controlled ? sc_pfx_soft_clip(lp_r * feedback) : sc_pfx_soft_sat(lp_r * 0.65f);
            buf_l[wpos] = sc_pfx_state(in_l + fb_l);
            buf_r[wpos] = sc_pfx_state(in_r + fb_r);
            if (++wpos == SC_PFX_RING_SIZE) wpos = 0u;

            s->pe_lp_l = sc_pfx_state(s->pe_lp_l + s->c_pe * (mix_l - s->pe_lp_l));
            s->pe_lp_r = sc_pfx_state(s->pe_lp_r + s->c_pe * (mix_r - s->pe_lp_r));

            float fb_l = s->controlled ? sc_pfx_soft_clip(s->pe_lp_l * feedback) : sc_pfx_soft_sat(s->pe_lp_l * 0.65f);
            float fb_r = s->controlled ? sc_pfx_soft_clip(s->pe_lp_r * feedback) : sc_pfx_soft_sat(s->pe_lp_r * 0.65f);

            s->buf_l[wpos] = sc_pfx_state(in_l * feed + fb_l);
            s->buf_r[wpos] = sc_pfx_state(in_r * feed + fb_r);

            out_l = in_l + (s->controlled ? sc_pfx_soft_clip(s->pe_lp_l) : s->pe_lp_l * 0.65f);
            out_r = in_r + (s->controlled ? sc_pfx_soft_clip(s->pe_lp_r) : s->pe_lp_r * 0.65f);
            break;
        }
        s->pe_head_fifth = head_fifth;
        s->pe_head_octave = head_octave;
        s->pe_lp_l = lp_l;
        s->pe_lp_r = lp_r;
        break;
    }

        case SC_PFX_SLIP_ROLL: {
            /* Slip Roll: 12000-frame slice repeater with 64-frame crossfade & background timeline */
            float mag = (in_l < 0.0f ? -in_l : in_l) + (in_r < 0.0f ? -in_r : in_r);
            if (s->controlled && s->roll_active) {
                if (roll_frames > s->roll_captured + roll_xfade) {
                    // A longer slice must capture live audio, rather than play
                    // the zero-filled, never-captured part of the buffer.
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
                if (p >= roll_frames - roll_xfade) p = 0;
                float rl = s->roll_buf_l[p];
                float rr = s->roll_buf_r[p];
                if (p < roll_xfade) {
                    float fade_in = (float)p / (float)roll_xfade;
                    float fade_out = 1.0f - fade_in;
                    uint32_t tail_idx = roll_frames - roll_xfade + p;
                    rl = fade_in * rl + fade_out * s->roll_buf_l[tail_idx];
                    rr = fade_in * rr + fade_out * s->roll_buf_r[tail_idx];
                }
                /* Wrap before the tail: its last XFADE frames are only blended into the start,
                 * so the loop stays continuous (wrapping at FRAMES jumped back XFADE-1 samples). */
                if (++p >= roll_frames - roll_xfade)
                    p = 0;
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
            /* Dub Echo: 119.3 ms (5726 samples @ 48 kHz, ~135 ms CCW), the same time in ms at any rate resonant bandpass + tape saturation */
            float ccw = time < 0.5f ? (0.5f - time) * 2.0f : 0.0f;
            float cw = time > 0.5f ? (time - 0.5f) * 2.0f : 0.0f;
            float amt = ccw + cw;
            float d_samp = ((ccw > 0.0f) ? (5726.0f + ccw * 768.0f) : 5726.0f) * rsc;
            float dl = sc_pfx_read_ring(s->buf_l, rlen, (float)wpos - d_samp);
            float dr = sc_pfx_read_ring(s->buf_r, rlen, (float)wpos - (d_samp + 24.0f * rsc));

            /* Spectral tilt bandpass: warm CCW, bright/tight CW */
            if (refresh) {
                s->c_hc = sc_pfx_pole_rate(0.014f + cw * 0.16f, risc);
                s->c_lc = sc_pfx_pole_rate(0.62f - ccw * 0.44f + cw * 0.14f, risc);
            }
            const float hc = s->c_hc, lc = s->c_lc;
            s->dub_hp_l = sc_pfx_state(s->dub_hp_l + hc * (dl - s->dub_hp_l));
            s->dub_hp_r = sc_pfx_state(s->dub_hp_r + hc * (dr - s->dub_hp_r));
            float bpl = dl - s->dub_hp_l;
            float bpr = dr - s->dub_hp_r;
            s->dub_lp_l = sc_pfx_state(s->dub_lp_l + lc * (bpl - s->dub_lp_l));
            s->dub_lp_r = sc_pfx_state(s->dub_lp_r + lc * (bpr - s->dub_lp_r));

            float in_send = 0.92f;
            const uint32_t fade_n = (uint32_t)(64.0f * rsc);
            if (s->dub_fade < fade_n)
                in_send *= (float)(++s->dub_fade) / (float)fade_n;
            s->buf_l[wpos] = sc_pfx_state(in_l * in_send + sc_pfx_soft_clip(s->dub_lp_l) * fb);
            s->buf_r[wpos] = sc_pfx_state(in_r * in_send + sc_pfx_soft_clip(s->dub_lp_r) * fb);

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

            s->fl_phase += 0.00010f * risc;
            if (s->fl_phase >= 1.0f) s->fl_phase -= 1.0f;
            float tri = (s->fl_phase < 0.5f ? s->fl_phase * 2.0f : (1.0f - s->fl_phase) * 2.0f) - 0.5f;

            float ap_g = 0.68f + amt * 0.04f;
            float dl = sc_pfx_allpass(s->ap1_l, &s->ap1_pos_l, (uint32_t)(149.0f * rsc + 0.5f), in_l * feed, ap_g);
            dl = sc_pfx_allpass(s->ap2_l, &s->ap2_pos_l, (uint32_t)(373.0f * rsc + 0.5f), dl, ap_g - 0.03f);
            dl = sc_pfx_allpass(s->ap3_l, &s->ap3_pos_l, (uint32_t)(541.0f * rsc + 0.5f), dl, ap_g - 0.06f);
            float dr = sc_pfx_allpass(s->ap1_r, &s->ap1_pos_r, (uint32_t)(173.0f * rsc + 0.5f), in_r * feed, ap_g);
            dr = sc_pfx_allpass(s->ap2_r, &s->ap2_pos_r, (uint32_t)(409.0f * rsc + 0.5f), dr, ap_g - 0.03f);
            dr = sc_pfx_allpass(s->ap3_r, &s->ap3_pos_r, (uint32_t)(587.0f * rsc + 0.5f), dr, ap_g - 0.06f);

            float sl = 0.0f, sr = 0.0f;
            float fw = (float)wpos;
            for (int t = 0; t < 6; ++t) {
                float mod = tri * (float)(8 + t * 4) * rsc;
                float g = (t == 1 || t == 2) ? 0.25f : 0.17f;
                sl += g * sc_pfx_read_ring(s->buf_l, rlen, (float)wpos - ((float)tap_l[t] * rsc + mod));
                sr += g * sc_pfx_read_ring(s->buf_r, rlen, (float)wpos - ((float)tap_r[t] * rsc - mod));
            }

            /* Spectral tilt: warm low-mid tail CCW, airy/bright CW */
            if (refresh) {
                s->c_hc = sc_pfx_pole_rate(0.010f + cw * 0.20f, risc);
                s->c_lc = sc_pfx_pole_rate(0.62f - ccw * 0.46f + cw * 0.14f, risc);
            }
            const float hc = s->c_hc, lc = s->c_lc;
            s->dub_hp_l = sc_pfx_state(s->dub_hp_l + hc * (sl - s->dub_hp_l));
            s->dub_hp_r = sc_pfx_state(s->dub_hp_r + hc * (sr - s->dub_hp_r));
            float hpl = sl - s->dub_hp_l, hpr = sr - s->dub_hp_r;
            s->space_lp_l = sc_pfx_state(s->space_lp_l + lc * (hpl - s->space_lp_l));
            s->space_lp_r = sc_pfx_state(s->space_lp_r + lc * (hpr - s->space_lp_r));

            float fb = 0.62f + amt * 0.12f + (param - 0.5f) * 0.16f;
            if (fb < 0.25f) fb = 0.25f;
            if (fb > 0.78f) fb = 0.78f;
            if (s->beat_fx) fb = sc_pfx_space_feedback(param, amt);
            s->buf_l[wpos] = sc_pfx_state(dl * 0.78f + sc_pfx_soft_clip(s->space_lp_l) * fb);
            s->buf_r[wpos] = sc_pfx_state(dr * 0.78f + sc_pfx_soft_clip(s->space_lp_r) * fb);

            /* Cross-coupled stereo width + bold Pioneer DJM Space wash (whole signal; see sc_pfx_replaces_dry) */
            float wet_l = 0.80f * s->space_lp_l + 0.36f * s->space_lp_r;
            float wet_r = 0.80f * s->space_lp_r + 0.36f * s->space_lp_l;
            if (s->beat_fx) {
                /* #518: a Beat FX unit gets the wash alone (dry + wet here, sc_pfx_process strips the dry), so Wet/Dry goes from
                 * the track to the reverb like Spiral, Pitch Echo and stock's reverbs. The mix below is voiced for a Color FX knob
                 * that leaves the track in place around its centre: there (Rate 1 beat, the default) the wash stayed 11 dB
                 * under the track at full Wet and 17 dB at half, so Space seemed to do nothing. The make-up holds the wash
                 * within a few dB of the track over the whole Rate travel (the tilt takes the lows away clockwise). */
                float g = 2.5f + cw * 2.4f;
                out_l = in_l + sc_pfx_soft_clip(wet_l * g);
                out_r = in_r + sc_pfx_soft_clip(wet_r * g);
                break;
            }
            float sp_out = 0.72f + ccw * 0.28f + cw * 0.42f;
            float sp_dry = 1.0f - 0.30f * amt;
            out_l = sc_pfx_soft_clip(in_l * sp_dry + sc_pfx_soft_clip(wet_l * 1.10f) * sp_out);
            out_r = sc_pfx_soft_clip(in_r * sp_dry + sc_pfx_soft_clip(wet_r * 1.10f) * sp_out);
            break;
        }
        s->fl_phase = phase;
        s->dub_hp_l = hp_l; s->dub_hp_r = hp_r;
        s->space_lp_l = lp_l; s->space_lp_r = lp_r;
        break;
    }

        case SC_PFX_FLANGER: {
            const float g = sc_pfx_flanger_feedback(param);
            const float level = sc_pfx_flanger_level(g);
            const float at = (float)wpos - sc_pfx_flanger_delay(s->fl_phase);
            float dl = sc_pfx_read_ring(s->buf_l, rlen, at);
            float dr = sc_pfx_read_ring(s->buf_r, rlen, at);
            s->fl_phase += s->fl_step > 0.0f ? s->fl_step : sc_pfx_flanger_step(time);
            if (s->fl_phase >= 1.0f) s->fl_phase -= 1.0f;

            /* one pole at about 120 Hz at 48 kHz: what is below it stays out of the comb */
            s->fl_lp_l = sc_pfx_state(s->fl_lp_l + 0.0156f * (dl - s->fl_lp_l));
            s->fl_lp_r = sc_pfx_state(s->fl_lp_r + 0.0156f * (dr - s->fl_lp_r));
            dl -= s->fl_lp_l;
            dr -= s->fl_lp_r;

            s->buf_l[wpos] = sc_pfx_state(in_l + sc_pfx_soft_sat(dl * g));
            s->buf_r[wpos] = sc_pfx_state(in_r + sc_pfx_soft_sat(dr * g));

            /* The whole flanged signal, not a part to add: see sc_pfx_replaces_dry. */
            out_l = 0.75f * (in_l + dl * level);
            out_r = 0.75f * (in_r + dr * level);
            break;
        }
        float dt = time - s->fl_cached_time;
        if (dt < 0.0f) dt = -dt;
        if (!s->fl_cache_valid || dt > 2.0e-3f || (dt != 0.0f && ++s->fl_time_age >= 8u)) {
            s->fl_step = sc_pfx_flanger_step(time);
            s->fl_cached_time = time;
            s->fl_time_age = 0;
        }
        s->fl_cache_valid = 1;

        case SC_PFX_FILTER: {
            /* Pioneer DJM Sound Color FX Filter: bipolar 24 dB/oct resonant LPF (CCW) / HPF (CW) built from two
             * cascaded TPT-SVF stages (stage 1 Butterworth, stage 2 resonant). The cutoff in Hz, the resonance and the
             * rate come from sc_pfx_filter_*; the coefficients are computed once per SC_PFX_COEF_BLOCK samples. Both
             * sides (low-pass and high-pass chains) run on every sample: the idle one sits at its open corner, so it
             * carries the signal and is warm when the knob crosses to it, instead of starting from the state of the
             * other filter (a click on every crossing). Only across the 1 % dead band, where both are transparent and
             * in phase, does the output hand over from one to the other. */
            if (refresh)
                sc_pfx_filter_block(s, time, param, time_ahead, param_ahead);
            else
                for (int k = 0; k < SC_PFX_FLT_N; ++k)
                    s->cur.v[k] += s->step.v[k];
            const float *a1 = SC_PFX_FLT_A1(s->cur), *a2 = SC_PFX_FLT_A2(s->cur), *a3 = SC_PFX_FLT_A3(s->cur), *k2 = SC_PFX_FLT_K2(s->cur);
            const float w = SC_PFX_FLT_W(s->cur);
            float lo_l = sc_pfx_filter_chain(in_l, &s->flt_ic1_l[0], &s->flt_ic2_l[0], &a1[0], &a2[0], &a3[0], k2[0], 0);
            float hi_l = sc_pfx_filter_chain(in_l, &s->flt_ic1_l[2], &s->flt_ic2_l[2], &a1[2], &a2[2], &a3[2], k2[1], 1);
            float lo_r = sc_pfx_filter_chain(in_r, &s->flt_ic1_r[0], &s->flt_ic2_r[0], &a1[0], &a2[0], &a3[0], k2[0], 0);
            float hi_r = sc_pfx_filter_chain(in_r, &s->flt_ic1_r[2], &s->flt_ic2_r[2], &a1[2], &a2[2], &a3[2], k2[1], 1);
            out_l = sc_pfx_soft_clip(w <= 0.0f ? lo_l : (w >= 1.0f ? hi_l : lo_l + w * (hi_l - lo_l)));
            out_r = sc_pfx_soft_clip(w <= 0.0f ? lo_r : (w >= 1.0f ? hi_r : lo_r + w * (hi_r - lo_r)));
            break;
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

        if (++wpos == rlen)
            wpos = 0;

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
    struct sc_pioneer_fx *bank; /* two, 2 MB together; NULL until sc_pfx_instance_prepare. Read only through a bank that is LIVE */
    unsigned bank_state[2];
    int mode, current; /* current is bank index + 1; zero means no live bank */
    int beat_fx;       /* #518: set by the PX selector's caller, kept across resets; see struct sc_pioneer_fx */
    unsigned fade;
    float last_l, last_r, from_l, from_r;
    float wet, time, parameter;
    unsigned time_ms;
    /* #342: what the unit's own effect plays, set by the PX selector's caller before each block: the deck's beat division as a time
     * at the channel's BPM, and the sample rate the unit runs at (44.1 kHz on the all-in-ones). 0: not known, `time` decides. */
    float beat_ms, unit_rate;
    unsigned rate; /* render rate in Hz wanted for the banks; 0 = 48000 (see struct sc_pioneer_fx) */
    /* The rate the banks run at. It follows `rate` only through a fade: the wet path is faded out over ~10 ms, the banks are
     * given the new rate while it is silent (delay lengths, windows and corners change unheard), then it fades back in.
     * 0 -> 48000 is no change at all. The smoothing and fade lengths below are times, in samples at rate_use. */
    unsigned rate_use;
    float duck, duck_step;  /* 0 = wet path as selected .. 1 = dry; duck_step is 1 / 10 ms */
    int clearing;           /* a rate change is emptying the live banks (sc_pfx_rate_clear); the wet path stays muted until it is done */
    unsigned clr_rate;      /* the rate the clear in progress is for; a different one restarts it */
    float k_smooth;         /* per-sample smoothing of time / parameter / wet: 1/256 at 48 kHz, the same 5.3 ms at any rate */
    float k_ahead;          /* how far the smoother gets in SC_PFX_COEF_BLOCK samples: 1 - (1 - k_smooth)^SC_PFX_COEF_BLOCK */
    unsigned fade_n;        /* style-change crossfade length: 256 samples at 48 kHz, the same 5.3 ms at any rate; 0 = not set up */
    /* #342: FX Bands (Frequency / FilterCutoff) wet-path 2-pole Butterworth SVF. */
    float bands;            /* 0 = LPF ~60 Hz, 0.5 = All Bands (bypass), 1 = HPF ~18.2 kHz */
    float band_ic1_l, band_ic2_l, band_ic1_r, band_ic2_r;
    float band_last, band_a1, band_a2, band_a3, band_k;
    int band_mode;          /* 0 = bypass, 1 = LPF, 2 = HPF */
    unsigned band_rate;
    struct sc_pfx_ms ms;
};

static inline float sc_pfx_unit(float x) {
    return !(x >= 0.0f) ? 0.0f : (x > 1.0f ? 1.0f : x);
}

/* Ordinary polling worker only. The first call takes the two banks; every page of them is faulted in here. The audio thread
 * reads `bank` only after it took a READY bank (acquire), which is published below. 0: no memory, no bank becomes READY. */
static inline int sc_pfx_instance_prepare(struct sc_pfx_instance *s) {
    static int said;
    if (!s->bank) {
        struct sc_pioneer_fx *banks = sc_mem_take(2u * sizeof *banks, "a PX or Color FX effect", &said);
        if (!banks) return 0;
        s->bank = banks;
    }
    for (unsigned i = 0; i < 2; ++i) {
        unsigned expected = SC_PFX_DIRTY;
        if (!__atomic_compare_exchange_n(&s->bank_state[i], &expected, SC_PFX_PREPARING,
                                         0, __ATOMIC_ACQUIRE, __ATOMIC_RELAXED)) continue;
        memset(&s->bank[i], 0, sizeof s->bank[i]);
        __atomic_store_n(&s->bank_state[i], SC_PFX_READY, __ATOMIC_RELEASE);
    }
    return 1;
}

/* Audio owner only: invalidate live banks without touching their buffers. */
static inline void sc_pfx_instance_reset(struct sc_pfx_instance *s) {
    for (unsigned i = 0; i < 2; ++i)
        if (__atomic_load_n(&s->bank_state[i], __ATOMIC_RELAXED) == SC_PFX_LIVE)
            __atomic_store_n(&s->bank_state[i], SC_PFX_DIRTY, __ATOMIC_RELEASE);
    if (__atomic_load_n(&s->ms.ready, __ATOMIC_ACQUIRE) == 2 && s->ms.blend > 0) s->ms.blend = 0;
    s->mode = SC_PFX_OFF; s->current = 0; s->fade = 0; s->clearing = 0;
    s->last_l = s->last_r = s->from_l = s->from_r = 0;
    s->wet = s->time = s->parameter = 0;
    s->bands = 0.5f;
    s->band_ic1_l = s->band_ic2_l = s->band_ic1_r = s->band_ic2_r = 0.0f;
    s->band_last = -1.0f; s->band_mode = 0; s->band_rate = 0;
    sc_ms_roll_reset(&s->ms);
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

/* On a Beat FX unit Space returns dry + wet like Spiral and Pitch Echo (#518). */
static inline int sc_pfx_inst_replaces_dry(const struct sc_pfx_instance *s, int mode) {
    return sc_pfx_replaces_dry(mode) && !(s->beat_fx && mode == SC_PFX_SPACE);
}

/* Smoothing and fade lengths for the rate the banks run at (rate_use). */
static inline void sc_pfx_inst_rate_cfg(struct sc_pfx_instance *s)
{
    unsigned r = s->rate_use ? s->rate_use : 48000u;
    float sc = (float)r * (1.0f / SC_PFX_BASE_RATE);
    if (sc < 0.5f) sc = 0.5f;
    if (sc > 2.0f) sc = 2.0f;
    s->k_smooth = sc_pfx_pole_rate(1.0f / 256.0f, 1.0f / sc);
    {
        float keep = 1.0f - s->k_smooth, left = 1.0f;
        for (unsigned i = 0; i < SC_PFX_COEF_BLOCK; ++i)
            left *= keep;
        s->k_ahead = 1.0f - left;
    }
    s->fade_n = sc == 1.0f ? 256u : (unsigned)(256.0f * sc + 0.5f);
    s->duck_step = 1.0f / (480.0f * sc); /* 10 ms */
}

/* Most floats one callback clears for a rate change, over both live banks of one instance: 2560 floats = 10 KB. The four
 * channels see the same rate and may clear in the same audio cycle, so four instances stay under 64 KB together (40 KB plus what the callback writes anyway;
 * test_color_fx_work.c checks both bounds). One bank at 96 kHz is about 197000 floats: 77 callbacks, about 205 ms of
 * 128-frame blocks at 48 kHz; two live banks (a style fade in progress) twice that. The wet path is muted meanwhile. */
#define SC_PFX_CLEAR_BUDGET 2560u

static inline float sc_pfx_scale_of(unsigned rate)
{
    float sc = (float)(rate ? rate : 48000u) * (1.0f / SC_PFX_BASE_RATE);
    return sc < 0.5f ? 0.5f : (sc > 2.0f ? 2.0f : sc);
}

/* Clear what a real rate change empties (the two rings up to the new ring length and the six allpass lines, the regions
 * sc_pfx_rate_sync used to memset at once) from where the last call stopped, at most *budget floats. Returns 1 when done. */
static inline int sc_pfx_bank_clear_step(struct sc_pioneer_fx *b, uint32_t nl, uint32_t *budget)
{
    for (;;) {
        float *p;
        uint32_t len;
        switch (b->clr_reg) {
        case 0: p = b->buf_l; len = nl; break;
        case 1: p = b->buf_r; len = nl; break;
        case 2: p = b->ap1_l; len = (uint32_t)(sizeof b->ap1_l / sizeof(float)); break;
        case 3: p = b->ap1_r; len = (uint32_t)(sizeof b->ap1_r / sizeof(float)); break;
        case 4: p = b->ap2_l; len = (uint32_t)(sizeof b->ap2_l / sizeof(float)); break;
        case 5: p = b->ap2_r; len = (uint32_t)(sizeof b->ap2_r / sizeof(float)); break;
        case 6: p = b->ap3_l; len = (uint32_t)(sizeof b->ap3_l / sizeof(float)); break;
        case 7: p = b->ap3_r; len = (uint32_t)(sizeof b->ap3_r / sizeof(float)); break;
        default: return 1;
        }
        if (b->clr_off >= len) { b->clr_reg++; b->clr_off = 0; continue; }
        if (!*budget) return 0;
        uint32_t n = len - b->clr_off;
        if (n > *budget) n = *budget;
        memset(p + b->clr_off, 0, n * sizeof(float));
        b->clr_off += n;
        *budget -= n;
    }
}

/* Called while the wet path is silent (duck == 1) and the wanted rate differs from the one the banks run at, or a clear is
 * already in progress. Empties each live bank whose delay lines the new rate would clear, within the callback's budget,
 * and returns 1 once the banks may take the new rate. The banks are not processed meanwhile (the caller skips them), so
 * nothing refills a line behind the clear. Once started the clear always finishes, even if the wanted rate goes back;
 * a different wanted rate restarts it, because the ring length depends on it. */
static inline int sc_pfx_rate_clear(struct sc_pfx_instance *s, uint32_t *budget)
{
    if (!s->clearing || s->clr_rate != s->rate) {
        s->clearing = 1;
        s->clr_rate = s->rate;
        for (unsigned i = 0; i < 2; ++i) s->bank[i].clr_reg = s->bank[i].clr_off = 0, s->bank[i].pre_cleared = 0;
    }
    float sc = sc_pfx_scale_of(s->rate);
    uint32_t nl = sc > 1.0f ? SC_PFX_RING_SIZE : SC_PFX_RING_SIZE / 2u;
    for (unsigned i = 0; i < 2; ++i) {
        struct sc_pioneer_fx *b = &s->bank[i];
        if (__atomic_load_n(&s->bank_state[i], __ATOMIC_RELAXED) != SC_PFX_LIVE) continue;
        if (!(b->rate_sc > 0.0f) || sc == b->rate_sc || b->pre_cleared) continue;
        if (!sc_pfx_bank_clear_step(b, nl, budget)) return 0;
        b->pre_cleared = 1;
    }
    /* Done. A bank whose scale does not change (the wanted rate went back) was only emptied: its flag must not outlive this. */
    for (unsigned i = 0; i < 2; ++i)
        if (sc == s->bank[i].rate_sc) s->bank[i].pre_cleared = 0;
    s->clearing = 0;
    return 1;
}

static inline void sc_pfx_band_update(struct sc_pfx_instance *s, float bands)
{
    if (bands >= 0.495f && bands <= 0.505f) {
        if (s->band_mode != 0) {
            s->band_ic1_l = s->band_ic2_l = s->band_ic1_r = s->band_ic2_r = 0.0f;
            s->band_mode = 0;
        }
        s->band_last = bands;
        return;
    }
    unsigned rate = s->rate_use ? s->rate_use : s->unit_rate >= 8000.0f && s->unit_rate <= 192000.0f ? (unsigned)s->unit_rate : 48000u;
    int next_mode = bands < 0.495f ? 1 : 2;
    if (next_mode == s->band_mode && bands == s->band_last && rate == s->band_rate)
        return;
    if (next_mode != s->band_mode)
        s->band_ic1_l = s->band_ic2_l = s->band_ic1_r = s->band_ic2_r = 0.0f;
    s->band_mode = next_mode;
    s->band_last = bands;
    s->band_rate = rate;
    float fc;
    if (next_mode == 1) {
        float t = bands * (1.0f / 0.495f);
        if (t < 0.0f) t = 0.0f;
        if (t > 1.0f) t = 1.0f;
        fc = 60.0f * sc_pfx_exp2(t * 8.2288187f); /* 60 Hz .. 18 kHz */
    } else {
        float t = (bands - 0.505f) * (1.0f / 0.495f);
        if (t < 0.0f) t = 0.0f;
        if (t > 1.0f) t = 1.0f;
        fc = 60.0f * sc_pfx_exp2(t * 8.2465f); /* 60 Hz .. 18.2 kHz, as the deck shows it (> 1.8 kHz at 0.8) */
    }
    float max_fc = 0.42f * (float)rate;
    if (fc > max_fc) fc = max_fc;
    const float k = 1.41421356f;
    float g = sc_pfx_tan_wide(3.14159265f * fc / (float)rate);
    float a1 = 1.0f / (1.0f + g * (g + k));
    s->band_k = k;
    s->band_a1 = a1;
    s->band_a2 = g * a1;
    s->band_a3 = g * s->band_a2;
}

static inline float sc_pfx_band_tick(const struct sc_pfx_instance *s, float x, float *ic1, float *ic2)
{
    float s1 = *ic1, s2 = *ic2;
    float v3 = x - s2;
    float v1 = s->band_a1 * s1 + s->band_a2 * v3;
    float v2 = s2 + s->band_a2 * s1 + s->band_a3 * v3;
    *ic1 = sc_pfx_state(2.0f * v1 - s1);
    *ic2 = sc_pfx_state(2.0f * v2 - s2);
    return s->band_mode == 1 ? v2 : (x - s->band_k * v1 - v2);
}

/* Zero means no prepared bank: input is unchanged; override callers keep it dry. */
static inline int sc_pfx_process_bands(struct sc_pfx_instance *s, float *l, float *r,
                                      unsigned frames, int mode, float time, float param, float bands, float wet) {
    if (!s || !l || !r) return 0;
    time = sc_pfx_unit(time); param = sc_pfx_unit(param); bands = sc_pfx_unit(bands); wet = sc_pfx_unit(wet);
    if (mode < SC_PFX_OFF || mode > SC_PFX_FILTER) mode = SC_PFX_OFF;
    if (mode == SC_PFX_OFF) wet = 0.0f;
    if (!s->fade_n) { s->rate_use = s->rate; sc_pfx_inst_rate_cfg(s); }
    if ((mode != s->mode || !s->current) && !s->fade) {
        int fresh = !s->current;
        if (fresh) { s->rate_use = s->rate; s->duck = 0.0f; s->clearing = 0; sc_pfx_inst_rate_cfg(s); }
        for (unsigned i = 0; i < 2; ++i) {
            unsigned expected = SC_PFX_READY;
            if (!__atomic_compare_exchange_n(&s->bank_state[i], &expected, SC_PFX_LIVE,
                                             0, __ATOMIC_ACQUIRE, __ATOMIC_RELAXED)) continue;
            s->bank[i].active_mode = mode; /* all other state was cleared by worker */
            s->bank[i].controlled = 1;
            s->current = (int)i + 1; s->mode = mode; s->fade = s->fade_n;
            if (fresh) {
                s->time = time; s->parameter = param; s->bands = bands;
                s->band_ic1_l = s->band_ic2_l = s->band_ic1_r = s->band_ic2_r = 0.0f;
                s->band_last = -1.0f; s->band_mode = 0;
            }
            s->from_l = s->last_l; s->from_r = s->last_r;
            sc_ms_roll_reset(&s->ms); /* it records into the echo's buffer: always from the start */
            break;
        }
    }
    if (!s->current) return 0;
    /* A pending selection must not reset the current bank in planar(). */
    mode = s->mode;
    uint32_t budget = SC_PFX_CLEAR_BUDGET; /* floats this callback may clear for a rate change */
    /* #342: the number under Beats is the time one hears: the echo time of Spiral, Pitch Echo and Dub Echo (10 ms .. 4 s), the
     * piece Slip Roll repeats (up to 4 s) and one sweep of the Jet Flanger. Space has no time; Beats stays its tone. */
    const float per_ms = s->unit_rate >= 8000.0f && s->unit_rate <= 192000.0f ? s->unit_rate * 0.001f : 0.0f;
    const int beat = per_ms > 0.0f && s->beat_ms > 0.0f;
    const int ms_ready = __atomic_load_n(&s->ms.ready, __ATOMIC_ACQUIRE) == 2;
    float fl_step = 0.0f;
    unsigned echo_ms = s->time_ms;
    s->ms.samples = 0.0f; s->ms.beats = 0;
    if (beat) {
        float t = s->beat_ms < 10.0f ? 10.0f : (s->beat_ms > 4000.0f ? 4000.0f : s->beat_ms);
        s->ms.samples = t * per_ms;
        fl_step = 1.0f / (s->beat_ms * per_ms);
        if (fl_step > 0.05f) fl_step = 0.05f;
        if (!echo_ms) { s->ms.beats = 1; echo_ms = 1; }
        if (mode != SC_PFX_SPACE) time = 0.5f;
    }
    if (s->time_ms && per_ms > 0.0f && sc_ms_effect(mode)) s->ms.samples = (float)sc_ms_clamp(s->time_ms) * per_ms;
    for (unsigned i = 0; i < frames; ++i) {
        float dl = l[i], dr = r[i], nl = dl, nr = dr, ol = dl, or_ = dr;
        /* A new render rate: fade the wet path to dry, hand the banks the new rate while it is silent, fade it back. */
        if (s->clearing || (s->rate ? s->rate : 48000u) != (s->rate_use ? s->rate_use : 48000u)) {
            s->duck += s->duck_step;
            if (s->duck >= 1.0f) {
                s->duck = 1.0f;
                if (sc_pfx_rate_clear(s, &budget)) { s->rate_use = s->rate; sc_pfx_inst_rate_cfg(s); }
                else {
                    /* The banks are still being emptied, a few thousand floats per callback: they stand still and the output is the
                     * dry input (the wet weight is 0 at duck 1). */
                    s->time = sc_pfx_state(s->time + (time - s->time) * s->k_smooth);
                    s->parameter = sc_pfx_state(s->parameter + (param - s->parameter) * s->k_smooth);
                    s->bands = sc_pfx_state(s->bands + (bands - s->bands) * s->k_smooth);
                    s->wet = sc_pfx_state(s->wet + (wet - s->wet) * s->k_smooth);
                    if (wet == 0.0f && s->wet < 1.0e-6f) { s->wet = 0.0f; continue; }
                    l[i] = sc_pfx_clamp_out(dl); r[i] = sc_pfx_clamp_out(dr);
                    continue;
                }
            }
        } else if (s->duck > 0.0f) {
            s->duck -= s->duck_step;
            if (s->duck < 0.0f) s->duck = 0.0f;
        }
        s->time = sc_pfx_state(s->time + (time - s->time) * s->k_smooth);
        s->parameter = sc_pfx_state(s->parameter + (param - s->parameter) * s->k_smooth);
        s->bands = sc_pfx_state(s->bands + (bands - s->bands) * s->k_smooth);
        s->wet = sc_pfx_state(s->wet + (wet - s->wet) * s->k_smooth);
        unsigned current = (unsigned)s->current - 1, previous = current ^ 1;
        struct sc_pioneer_fx *n = &s->bank[current], *o = &s->bank[previous];
        n->time = s->time; n->parameter = s->parameter; n->rate = s->rate_use; n->duck = s->duck; n->beat_fx = s->beat_fx;
        n->fl_step = fl_step;
        n->time_ahead = s->time + (time - s->time) * s->k_ahead;
        n->param_ahead = s->parameter + (param - s->parameter) * s->k_ahead;
        sc_pioneer_fx_planar(n, &nl, &nr, 1, mode);
        if (!sc_pfx_inst_replaces_dry(s, mode)) { nl -= dl; nr -= dr; }
        if (!mode) nl = nr = 0.0f;
        if (sc_pfx_inst_replaces_dry(s, mode)) {
            if (ms_ready && ((echo_ms && sc_ms_effect(mode)) || s->ms.blend > 0.0f)) {
                float sdl = sc_ms_clean(dl), sdr = sc_ms_clean(dr);
                float wl = nl - sdl, wr = nr - sdr;
                sc_ms_mix(&s->ms, sdl, sdr, &wl, &wr, mode, echo_ms, s->parameter, 0);
                nl = sdl + wl; nr = sdr + wr;
            } else if (beat && ms_ready && mode == SC_PFX_SLIP_ROLL) {
                sc_ms_roll(&s->ms, dl, dr, &nl, &nr);
            }
        } else {
            sc_ms_mix(&s->ms, dl, dr, &nl, &nr, mode, echo_ms, s->parameter, 0);
        }
        if (mode) {
            sc_pfx_band_update(s, s->bands);
            if (s->band_mode != 0) {
                if (sc_pfx_inst_replaces_dry(s, mode)) {
                    float wl = nl - dl, wr = nr - dr;
                    wl = sc_pfx_band_tick(s, wl, &s->band_ic1_l, &s->band_ic2_l);
                    wr = sc_pfx_band_tick(s, wr, &s->band_ic1_r, &s->band_ic2_r);
                    nl = dl + wl; nr = dr + wr;
                } else {
                    nl = sc_pfx_band_tick(s, nl, &s->band_ic1_l, &s->band_ic2_l);
                    nr = sc_pfx_band_tick(s, nr, &s->band_ic1_r, &s->band_ic2_r);
                }
            }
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
                o->rate = s->rate_use; o->duck = s->duck; o->beat_fx = s->beat_fx;
                sc_pioneer_fx_planar(o, &ol, &or_, 1, old_mode);
                if (!sc_pfx_inst_replaces_dry(s, old_mode)) { ol -= dl; or_ -= dr; }
            } else ol = or_ = 0.0f;
            float a = ((float)s->fade_n - (float)s->fade) / (float)s->fade_n;
            if (a < 0.0f) a = 0.0f; /* the rate changed during the fade */
            float old_l = old_mode ? s->from_l + a * (ol - s->from_l) : dl;
            float old_r = old_mode ? s->from_r + a * (or_ - s->from_r) : dr;
            nl = old_l + a * (nl - old_l); nr = old_r + a * (nr - old_r);
            if (!--s->fade && __atomic_load_n(&s->bank_state[previous], __ATOMIC_RELAXED) == SC_PFX_LIVE)
                __atomic_store_n(&s->bank_state[previous], SC_PFX_DIRTY, __ATOMIC_RELEASE);
        }
        s->last_l = sc_pfx_clamp_out(nl); s->last_r = sc_pfx_clamp_out(nr);
        if (wet == 0.0f && s->wet < 1.0e-6f) { s->wet = 0.0f; continue; }
        float wm = s->wet * (1.0f - s->duck);
        l[i] = sc_pfx_clamp_out(dl * (1.0f - wm) + s->last_l * wm);
        r[i] = sc_pfx_clamp_out(dr * (1.0f - wm) + s->last_r * wm);
    }
    return 1;
}

static inline int sc_pfx_process(struct sc_pfx_instance *s, float *l, float *r,
                                unsigned frames, int mode, float time, float param, float wet) {
    return sc_pfx_process_bands(s, l, r, frames, mode, time, param, 0.5f, wet);
}

#endif
