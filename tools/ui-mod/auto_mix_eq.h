/* Auto Mix Style "EQ" (#578): the highs of the new song come in first, then its mids, the basses change hands in the middle, then the old mids and
 * highs go out. The order was found and published by @LoxlC for the Mod Automix DJ on the PRIME GO; the idea is taken with thanks, no line of the Mod.
 *
 * It is done in the deck's own sound, where the fade is: no knob and no fader moves, and it is the same on every model. Two shelves. The low one has
 * its corner at 300 Hz and two steps (Butterworth each), from the gain of the bass at 0 Hz to the gain of the mids above: with the bass out, what is below
 * 120 Hz is 30 dB and more down. The high one has its corner at 2.7 kHz and one step, from the mids to the highs. Each is a state variable filter in
 * trapezoid form whose states do not depend on the gains, so a gain may move from one frame to the next, and at rest the output is the input.
 *
 * "EQ Light" is a volume fade of equal power with the low shelf alone: 6 dB off the bass of the new song until that place and off the old one's from
 * there on, so the two do not add up and a bar stays within a decibel of a song alone (measured on six pairs of songs, 2 to 16 bars).
 *
 * The bass changes hands at a place in the song, not at a time: the hook knows of every frame it reads which one of the song it is, so the change falls
 * on the bar line also with Key Lock, where Engine reads the song ahead of what is heard.
 *
 * For the audio threads: no allocation, no lock, no wait, no I/O, no libm. */
#ifndef ENGINEX_AUTO_MIX_EQ_H
#define ENGINEX_AUTO_MIX_EQ_H

#include <stdint.h>
#include <string.h>
#if defined(__arm__) || defined(__aarch64__)
#include <arm_neon.h>
#endif

#define SC_AM_LOW_HZ 300.0f
#define SC_AM_HIGH_HZ 2700.0f
#define SC_AM_SWAP_S 0.02f  /* the basses cross over in so long, over when the bar line is there */
#define SC_AM_LIGHT 0.8409f   /* EQ Light: the fourth root of a half, the bass that is not to be heard is 6 dB down */
#define SC_AM_HIGH_MOST 8.0f /* the highs over the mids, at the most: below that the mids follow the highs */
enum { SC_AM_CHANNELS = 8, SC_AM_PAIRS = SC_AM_CHANNELS / 2, SC_AM_CHUNK = 64 };
enum { SC_AM_EQ_NONE, SC_AM_EQ_IN, SC_AM_EQ_OUT }; /* which way the bass goes at its place */

/* Two channels at once. */
#if defined(__arm__) || defined(__aarch64__)
#if defined(__arm__)
#define SC_AM_SIMD __attribute__((target("fpu=neon")))
#else
#define SC_AM_SIMD
#endif
typedef float32x2_t sc_am_v;
#define SC_AM_LOAD(p) vld1_f32(p)
#define SC_AM_STORE(p, v) vst1_f32(p, v)
#define SC_AM_BOTH(l, r) vld1_lane_f32(r, vld1_dup_f32(l), 1) /* one sample of each of two channels */
#define SC_AM_APART(l, r, v) (vst1_lane_f32(l, v, 0), vst1_lane_f32(r, v, 1))
#define SC_AM_ADD(a, b) vadd_f32(a, b)
#define SC_AM_SUB(a, b) vsub_f32(a, b)
#define SC_AM_MUL(a, s) vmul_n_f32(a, s)
#else
#define SC_AM_SIMD
typedef float sc_am_v __attribute__((vector_size(8)));
#define SC_AM_LOAD(p) ((sc_am_v){(p)[0], (p)[1]})
#define SC_AM_STORE(p, v) ((p)[0] = (v)[0], (p)[1] = (v)[1])
#define SC_AM_BOTH(l, r) ((sc_am_v){*(l), *(r)})
#define SC_AM_APART(l, r, v) (*(l) = (v)[0], *(r) = (v)[1])
#define SC_AM_ADD(a, b) ((a) + (b))
#define SC_AM_SUB(a, b) ((a) - (b))
#define SC_AM_MUL(a, s) ((a) * (s))
#endif

struct sc_am_coef {
    float a1, a2, a3;
};
struct sc_am_eq {
    struct sc_am_coef low, high;
    uint32_t rate;
    float per; /* 1 / the frames of the basses' crossing */
    float z[SC_AM_PAIRS][3][2][2]; /* channel pair, step (two of the low shelf, one of the high), ic1 and ic2, the two channels */
};

static inline float sc_am_sqrt(float x) /* x >= 0; the C library's one is libm */
{
#if defined(__aarch64__)
    float r;
    __asm__("fsqrt %s0, %s1" : "=w"(r) : "w"(x));
    return r;
#elif defined(__arm__)
    float r;
    __asm__("vsqrt.f32 %0, %1" : "=t"(r) : "t"(x));
    return r;
#else
    return __builtin_sqrtf(x);
#endif
}

static inline float sc_am_tan(float x) /* 0 <= x <= 1.2, to a third of a hundredth */
{
    const float q = x * x;
    return x * (945.0f - q * (105.0f - q)) / (945.0f - q * (420.0f - 15.0f * q));
}

static inline struct sc_am_coef sc_am_coef_at(float hz, uint32_t rate)
{
    const float g = sc_am_tan(3.14159265f * hz / (float)rate), k = 1.41421356f;
    struct sc_am_coef c;
    c.a1 = 1.0f / (1.0f + g * (g + k));
    c.a2 = g * c.a1;
    c.a3 = g * c.a2;
    return c;
}

/* For a song of so many frames a second (8000 to 192000), with nothing left of the song before. */
static inline void sc_am_eq_start(struct sc_am_eq *e, uint32_t rate)
{
    e->rate = rate;
    e->per = 1.0f / (SC_AM_SWAP_S * (float)rate);
    e->low = sc_am_coef_at(SC_AM_LOW_HZ, rate);
    e->high = sc_am_coef_at(SC_AM_HIGH_HZ, rate);
    memset(e->z, 0, sizeof e->z);
}

/* A shelf that rings out would go on in numbers too small to be heard and, on some processors, slow to reckon with. */
static inline void sc_am_eq_quiet(struct sc_am_eq *e, uint32_t channels)
{
    float *z = &e->z[0][0][0][0];
    for (uint32_t i = 0; i < (channels + 1) / 2 * 12; i++)
        if (!(z[i] > 1e-18f || z[i] < -1e-18f)) z[i] = 0.0f;
}

/* One step of a shelf on two channels. m: the three mixes (of what comes in, of the band, of the low-pass); ic1, ic2: its states. */
SC_AM_SIMD static inline sc_am_v sc_am_svf(sc_am_v x, const struct sc_am_coef *c, sc_am_v *ic1, sc_am_v *ic2, const float *m)
{
    const sc_am_v v3 = SC_AM_SUB(x, *ic2);
    const sc_am_v v1 = SC_AM_ADD(SC_AM_MUL(*ic1, c->a1), SC_AM_MUL(v3, c->a2));
    const sc_am_v v2 = SC_AM_ADD(SC_AM_ADD(*ic2, SC_AM_MUL(*ic1, c->a2)), SC_AM_MUL(v3, c->a3));
    *ic1 = SC_AM_SUB(SC_AM_MUL(v1, 2.0f), *ic1);
    *ic2 = SC_AM_SUB(SC_AM_MUL(v2, 2.0f), *ic2);
    return SC_AM_ADD(SC_AM_ADD(SC_AM_MUL(x, m[0]), SC_AM_MUL(v1, m[1])), SC_AM_MUL(v2, m[2]));
}

/* The mixes for one frame, of the low shelf's steps and of the high one's. mid and bass: fourth roots of the gains of the mids and of the bass;
 * high: square root of the highs over the mids. */
static inline void sc_am_eq_mix(float mid, float bass, float high, float mix[6])
{
    const float k = 1.41421356f, m = mid * mid, g = high * high;
    mix[0] = m; /* two equal steps: together mid^4 above the corner and bass^4 below it */
    mix[1] = k * (mid * bass - m);
    mix[2] = bass * bass - m;
    mix[3] = g;
    mix[4] = k * (high - g);
    mix[5] = 1.0f - g;
}

/* n frames of one pair of channels, in place, each with its own mixes. */
SC_AM_SIMD static inline void sc_am_eq_pair(struct sc_am_eq *e, uint32_t pair, float *l, float *r, uint32_t n, const float (*mix)[6])
{
    float (*z)[2][2] = e->z[pair];
    sc_am_v a1 = SC_AM_LOAD(z[0][0]), a2 = SC_AM_LOAD(z[0][1]), b1 = SC_AM_LOAD(z[1][0]), b2 = SC_AM_LOAD(z[1][1]), c1 = SC_AM_LOAD(z[2][0]),
            c2 = SC_AM_LOAD(z[2][1]);
    for (uint32_t i = 0; i < n; i++) {
        sc_am_v x = SC_AM_BOTH(l + i, r + i);
        x = sc_am_svf(x, &e->low, &a1, &a2, mix[i]);
        x = sc_am_svf(x, &e->low, &b1, &b2, mix[i]);
        x = sc_am_svf(x, &e->high, &c1, &c2, mix[i] + 3);
        SC_AM_APART(l + i, r + i, x);
    }
    SC_AM_STORE(z[0][0], a1), SC_AM_STORE(z[0][1], a2), SC_AM_STORE(z[1][0], b1), SC_AM_STORE(z[1][1], b2), SC_AM_STORE(z[2][0], c1), SC_AM_STORE(z[2][1], c2);
}

/* 0 at a, a half at m, 1 at b, straight between them. */
static inline float sc_am_ramp(float x, float a, float m, float b)
{
    if (x <= a) return 0.0f;
    if (x >= b) return 1.0f;
    return x < m ? 0.5f * (x - a) / (m - a) : 0.5f + 0.5f * (x - m) / (b - m);
}

/* How much of the bass is there at this place of the song, as the root the shelf takes. The new song's comes so that it is whole when its bar line is
 * there, the old one's goes in the same time: the two are never both above half. */
static inline float sc_am_bass_at(uint32_t way, double pos, double swap, float per)
{
    float w = (float)(way == SC_AM_EQ_IN ? pos - swap : swap - pos) * per + (way == SC_AM_EQ_IN ? 1.0f : 0.0f);
    if (!(w > 0.0f)) return 0.0f;
    if (w >= 1.0f) return 1.0f;
    return w * (2.0f - w);
}

/* The root the low shelf takes at this place. EQ: the bass alone, whole or gone. EQ Light: the fade's own (rm), 6 dB under it on the side that does
 * not have the bass. */
static inline float sc_am_bass_of(uint32_t way, double pos, double swap, float per, uint32_t light, float rm)
{
    const float w = sc_am_bass_at(way, pos, swap, per);
    return light ? rm * (SC_AM_LIGHT + (1.0f - SC_AM_LIGHT) * w) : w;
}

#endif
