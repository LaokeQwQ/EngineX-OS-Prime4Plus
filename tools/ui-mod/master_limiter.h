/* End-of-chain master soft clipper + envelope peak limiter (#58).
 *
 * Header-only C11 for Engine's audio device callback: no allocation, no lookahead
 * (zero latency), no locks, no libm. Samples at or below the knee (-1.5 dBFS)
 * pass bit-exact. Above it a rational tanh (3/3 Pade) curve bends the peak into
 * the -0.1 dBFS ceiling with a continuous slope at both ends, so there is no
 * corner to create the harsh odd harmonics of a hard clip. When the input is
 * hotter than the curve's range an instant-attack peak envelope lowers the gain
 * instead, so the curve never flattens into a square wave. */
#ifndef SC_MASTER_LIMITER_H
#define SC_MASTER_LIMITER_H

#include <stdint.h>
#include <string.h>
#if defined(__ARM_NEON)
#include <arm_neon.h>
#endif

#define SC_LIM_KNEE 0.841f                            /* -1.5 dBFS */
#define SC_LIM_CEIL 0.988f                            /* -0.1 dBFS */
#define SC_LIM_RANGE (SC_LIM_CEIL - SC_LIM_KNEE)
#define SC_LIM_SAT (SC_LIM_KNEE + 3.0f * SC_LIM_RANGE) /* input at which the curve reaches the ceiling */
/* Envelope release per frame, ~100 ms at the rate Engine opened. */
#define SC_LIM_RELEASE 0.999896f /* 96 kHz compatibility value */
#define SC_LIM_RELEASE_INV_TAU 9.984508f /* -1/log(SC_LIM_RELEASE) / 96 kHz */
#define SC_DSP_DEFAULT_RATE 96000u

static inline unsigned sc_dsp_rate_from_output(unsigned output_rate, int gen1_player)
{
    if (!output_rate)
        return SC_DSP_DEFAULT_RATE;
    /* A player doubles Engine's rate on the way out; with Output Resampler on 48 kHz Direct (#464) it does not. */
    return gen1_player && output_rate > 48000u ? output_rate / 2 : output_rate;
}

struct sc_lim {
    float env; /* peak envelope, 0 while below SC_LIM_SAT */
    float release;
    unsigned rate;
};

static inline void sc_lim_set_rate(struct sc_lim *s, unsigned rate)
{
    if (!s)
        return;
    if (!rate)
        rate = SC_DSP_DEFAULT_RATE;
    if (s->rate == rate && s->release > 0.0f)
        return;
    s->rate = rate;
    s->release = 1.0f - SC_LIM_RELEASE_INV_TAU / (float)rate;
}

/* Static curve. Non-finite input becomes silence. */
static inline float sc_lim_clip(float x)
{
    float a = x < 0.0f ? -x : x;
    if (!(a <= 3.0e38f))
        return 0.0f;
    if (a <= SC_LIM_KNEE)
        return x;
    float u = (a - SC_LIM_KNEE) * (1.0f / SC_LIM_RANGE), y = SC_LIM_CEIL;
    if (u < 3.0f) /* tanh(u) ~ u(27+u^2)/(27+9u^2): slope 1 at u=0, 0 at u=3, monotonic between */
        y = SC_LIM_KNEE + SC_LIM_RANGE * u * (27.0f + u * u) / (27.0f + 9.0f * u * u);
    if (y > SC_LIM_CEIL)
        y = SC_LIM_CEIL;
    return x < 0.0f ? -y : y;
}

/* Max IEEE-754 |x| bit pattern across stereo pair; NaN/Inf always exceeds any finite threshold. */
static inline uint32_t sc_lim_max_abs_bits(const float *l, const float *r, unsigned frames)
{
    uint32_t max_u = 0u;
    unsigned i = 0u;
#if defined(__ARM_NEON)
    const uint32x4_t abs_mask = vdupq_n_u32(0x7fffffffu);
    uint32x4_t vmax_u = vdupq_n_u32(0u);
    for (; i + 4u <= frames; i += 4u) {
        uint32x4_t al = vandq_u32(vreinterpretq_u32_f32(vld1q_f32(l + i)), abs_mask);
        vmax_u = vmaxq_u32(vmax_u, al);
        if (r) {
            uint32x4_t ar = vandq_u32(vreinterpretq_u32_f32(vld1q_f32(r + i)), abs_mask);
            vmax_u = vmaxq_u32(vmax_u, ar);
        }
    }
    uint32x2_t m2 = vmax_u32(vget_low_u32(vmax_u), vget_high_u32(vmax_u));
    max_u = vget_lane_u32(m2, 0);
    uint32_t m1 = vget_lane_u32(m2, 1);
    if (m1 > max_u) max_u = m1;
#endif
    for (; i < frames; i++) {
        uint32_t bl;
        memcpy(&bl, l + i, sizeof bl);
        bl &= 0x7fffffffu;
        if (bl > max_u) max_u = bl;
        if (r) {
            uint32_t br;
            memcpy(&br, r + i, sizeof br);
            br &= 0x7fffffffu;
            if (br > max_u) max_u = br;
        }
    }
    return max_u;
}

/* One stereo pair of Engine's planar float output, in place; r may be NULL
 * for a lone channel. Both channels share one gain, so the image does not move. */
static inline void sc_lim_planar(struct sc_lim *s, float *l, float *r, unsigned frames)
{
    if (!s || !l || !frames)
        return;
    sc_lim_set_rate(s, s->rate);
    float env = s->env;
    /* Fast pass-through: if envelope is idle and every sample is finite with |x| <= SC_LIM_KNEE,
     * the limiter is a bit-exact no-op (NaN/Inf have abs bits >= 0x7f800000 > knee_bits). */
    if (env == 0.0f) {
        const float knee = SC_LIM_KNEE;
        uint32_t knee_bits;
        memcpy(&knee_bits, &knee, sizeof knee_bits);
        if (sc_lim_max_abs_bits(l, r, frames) <= knee_bits)
            return;
    }
    const float release = s->release;
    for (unsigned i = 0; i < frames; i++) {
        float a = l[i] < 0.0f ? -l[i] : l[i], b = r ? (r[i] < 0.0f ? -r[i] : r[i]) : 0.0f, peak = 0.0f;
        if (a <= 3.0e38f) peak = a; /* false for NaN/Inf: they do not drive the envelope */
        if (b <= 3.0e38f && b > peak) peak = b;
        env *= release;
        if (peak > env)
            env = peak; /* instant attack: no lookahead, no added latency */
        if (env <= SC_LIM_SAT)
            env = 0.0f; /* gain is unity there; also keeps the decay out of denormals */
        float g = env > 0.0f ? SC_LIM_SAT / env : 1.0f;
        if (g != 1.0f || !(a <= SC_LIM_KNEE))
            l[i] = sc_lim_clip(l[i] * g);
        if (r && (g != 1.0f || !(b <= SC_LIM_KNEE)))
            r[i] = sc_lim_clip(r[i] * g);
    }
    s->env = env;
}

/* #506: a mix that is too loud for what comes after it is turned down, and stays down, so that the limiter above bends its first peak and not every beat.
 * The loudest peak of the last four seconds decides (a bar is over in two, so between two kicks nothing moves): it may be SC_ROOM_TOP, full scale, where the
 * limiter's curve takes a third of a dB off the highest tips and nobody hears it. Down within some 15 ms; up again by 2 dB a second when those four seconds have
 * become quieter. It never goes below SC_ROOM_LEAST: the way in question carries at most five times full scale, and a single broken sample beyond all that must
 * not switch the music off, nor bring the gain to 0, which means "not started". A mix that never gets there passes bit-exact, and nothing is delayed. Same rules as above: no lookahead, no allocation, no libm. */
#define SC_ROOM_TOP 1.0f
#define SC_ROOM_LEAST 0.1f   /* -20 dB */
#define SC_ROOM_DOWN 200.0f  /* 1/s: a time constant of 5 ms */
#define SC_ROOM_UP 0.23026f  /* 1/s: 2 dB a second */
enum { SC_ROOM_PARTS = 8 };  /* half a second each */

struct sc_room {
    float gain;                 /* 0: not started, which is 1 */
    float top[SC_ROOM_PARTS];   /* the greatest sample of each half second */
    unsigned part, frames;      /* the one that is being filled, and how much of it */
};

static inline float sc_room_gain(const struct sc_room *s) { return s->gain > 0.0f ? s->gain : 1.0f; }

static inline float sc_room_want(float most) { return most < SC_ROOM_TOP / SC_ROOM_LEAST ? SC_ROOM_TOP / most : SC_ROOM_LEAST; }

static inline void sc_room_planar(struct sc_room *s, float *l, float *r, unsigned frames, unsigned rate)
{
    if (!s || !l || !r || !rate)
        return;
    float gain = sc_room_gain(s), top = s->top[s->part], most = SC_ROOM_TOP;
    for (unsigned k = 0; k < SC_ROOM_PARTS; k++)
        if (s->top[k] > most) most = s->top[k];
    const float down = SC_ROOM_DOWN / (float)rate, up = 1.0f + SC_ROOM_UP / (float)rate;
    float want = sc_room_want(most);
    for (unsigned i = 0; i < frames; i++) {
        const float a = l[i] < 0.0f ? -l[i] : l[i], b = r[i] < 0.0f ? -r[i] : r[i], peak = a > b ? a : b;
        if (peak > top && peak <= 3.0e38f) { /* infinite, or not a number: silence after the limiter */
            top = peak;
            if (peak > most) {
                most = peak;
                want = sc_room_want(most);
            }
        }
        if (gain > want)
            gain += (want - gain) * down;
        else if (gain < want) {
            gain *= up;
            if (gain > want) gain = want;
        }
        if (gain != 1.0f) {
            l[i] *= gain;
            r[i] *= gain;
        }
    }
    s->gain = gain;
    s->top[s->part] = top;
    s->frames += frames;
    if (s->frames >= rate / 2u) {
        s->frames = 0u;
        s->part = (s->part + 1u) % SC_ROOM_PARTS;
        s->top[s->part] = 0.0f;
    }
}

/* #64 Auto-Gain: brings quiet material up toward a -4.4 dBFS peak before the
 * limiter above, which always runs after it. A stereo-linked peak follower
 * (instant rise, ~3 s fall) sets the target; the gain only ever boosts (at
 * most +9 dB), falls within ~200 ms when the music gets louder, rises over
 * ~2 s, and moves linearly sample by sample inside a block (no zipper noise).
 * A block whose peak is under -42 dBFS freezes everything, so silence, intros
 * and noise floors are never pulled up. Time constants are scaled to the
 * output rate Engine opened. */
#define SC_GAIN_TARGET 0.600f /* -4.4 dBFS: about 2.9 dB below the limiter knee */
#define SC_GAIN_MAX 2.82f     /* +9 dB */
#define SC_GAIN_GATE 0.008f   /* -42 dBFS */
#define SC_GAIN_FALL 288000.0f /* level follower release, frames (~3 s) */
#define SC_GAIN_DOWN 19200.0f  /* gain decrease time constant, frames (~200 ms) */
#define SC_GAIN_UP 192000.0f   /* gain increase time constant, frames (~2 s) */

struct sc_gain {
    float level, gain; /* 0 means not started: unity gain */
    float fall, down, up;
    unsigned rate;
};

static inline void sc_gain_set_rate(struct sc_gain *s, unsigned rate)
{
    if (!s)
        return;
    if (!rate)
        rate = SC_DSP_DEFAULT_RATE;
    if (s->rate == rate && s->fall > 0.0f)
        return;
    s->rate = rate;
    float scale = (float)rate * (1.0f / (float)SC_DSP_DEFAULT_RATE);
    s->fall = SC_GAIN_FALL * scale;
    s->down = SC_GAIN_DOWN * scale;
    s->up = SC_GAIN_UP * scale;
}

static inline void sc_gain_planar(struct sc_gain *s, float *l, float *r, unsigned frames)
{
    if (!s || !l || !frames)
        return;
    sc_gain_set_rate(s, s->rate);
    float peak = 0.0f;
    unsigned i = 0u;
#if defined(__ARM_NEON)
    const uint32x4_t abs_mask = vdupq_n_u32(0x7fffffffu);
    const uint32x4_t max_bits = vdupq_n_u32(0x7f61b1e6u); /* 3.0e38f */
    const uint32x4_t zero_u = vdupq_n_u32(0u);
    uint32x4_t vmax_u = zero_u;
    for (; i + 4u <= frames; i += 4u) {
        uint32x4_t al = vandq_u32(vreinterpretq_u32_f32(vld1q_f32(l + i)), abs_mask);
        al = vbslq_u32(vcleq_u32(al, max_bits), al, zero_u);
        vmax_u = vmaxq_u32(vmax_u, al);
        if (r) {
            uint32x4_t ar = vandq_u32(vreinterpretq_u32_f32(vld1q_f32(r + i)), abs_mask);
            ar = vbslq_u32(vcleq_u32(ar, max_bits), ar, zero_u);
            vmax_u = vmaxq_u32(vmax_u, ar);
        }
    }
    uint32x2_t m2 = vmax_u32(vget_low_u32(vmax_u), vget_high_u32(vmax_u));
    uint32_t peak_u = vget_lane_u32(m2, 0);
    uint32_t peak_u1 = vget_lane_u32(m2, 1);
    if (peak_u1 > peak_u) peak_u = peak_u1;
    memcpy(&peak, &peak_u, sizeof peak);
#endif
    for (; i < frames; i++) {
        float a = l[i] < 0.0f ? -l[i] : l[i], b = r ? (r[i] < 0.0f ? -r[i] : r[i]) : 0.0f;
        if (a <= 3.0e38f && a > peak) peak = a; /* NaN/Inf never drive the level */
        if (b <= 3.0e38f && b > peak) peak = b;
    }
    float g0 = s->gain > 0.0f ? s->gain : 1.0f, g1 = g0;
    if (peak >= SC_GAIN_GATE) {
        float n = (float)frames, fall = n / s->fall;
        if (fall > 1.0f) fall = 1.0f;
        s->level = peak > s->level ? peak : s->level + (peak - s->level) * fall;
        float target = SC_GAIN_TARGET / s->level;
        if (target > SC_GAIN_MAX) target = SC_GAIN_MAX;
        if (target < 1.0f) target = 1.0f;
        float k = n / (target < g0 ? s->down : s->up);
        g1 = g0 + (target - g0) * (k > 1.0f ? 1.0f : k);
        if (g1 - target < 1e-4f && target - g1 < 1e-4f) g1 = target; /* float steps stall one ulp short of unity */
    }
    s->gain = g1;
    if (g0 == 1.0f && g1 == 1.0f)
        return; /* unity: leave the block untouched */
    const float inv_frames = 1.0f / (float)frames;
    i = 0u;
#if defined(__ARM_NEON)
    const float32x4_t vg0 = vdupq_n_f32(g0);
    const float32x4_t vdiff = vdupq_n_f32(g1 - g0);
    const float32x4_t vinv = vdupq_n_f32(inv_frames);
    const float32x4_t vfour = vdupq_n_f32(4.0f);
    const float idx_init[4] = {1.0f, 2.0f, 3.0f, 4.0f};
    float32x4_t vi = vld1q_f32(idx_init);
    for (; i + 4u <= frames; i += 4u) {
        float32x4_t vg = vaddq_f32(vg0, vmulq_f32(vdiff, vmulq_f32(vi, vinv)));
        vst1q_f32(l + i, vmulq_f32(vld1q_f32(l + i), vg));
        if (r)
            vst1q_f32(r + i, vmulq_f32(vld1q_f32(r + i), vg));
        vi = vaddq_f32(vi, vfour);
    }
#endif
    for (; i < frames; i++) {
        float g = g0 + (g1 - g0) * ((float)(i + 1u) * inv_frames);
        l[i] *= g;
        if (r)
            r[i] *= g;
    }
}

#endif
