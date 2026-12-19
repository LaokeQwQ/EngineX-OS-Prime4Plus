/* src-lab (#464): the real-time half of the sample-rate converter.
 *
 * Header-only C11. Everything here may run inside an audio callback: no
 * allocation, no lock, no wait, no file or log output and no system call.
 * The tables and history buffers are prepared by srcl_init() in src_lab.c,
 * on a non-real-time thread, and only read or written here.
 *
 * One engine serves every method. A converter from rate in to rate out with
 * out/in = L/M (in lowest terms) is a polyphase FIR: input sample n and phase
 * p in [0, L) give the output
 *
 *     y = sum_{j=0}^{N-1} coef[p][j] * x[n - (N - 1 - j)]
 *
 * Catmull-Rom cubic is the N = 4 case with the cubic's weights in the table;
 * the windowed-sinc and minimum-phase filters are N = 32 .. 280 with the
 * phases of one long prototype. Because the phases are exact (L of them, no
 * interpolation between phases), every conversion between 44.1, 48, 88.2 and
 * 96 kHz is exact and the output never drifts against the input clock.
 *
 * Streams are interleaved stereo float. The history is kept planar and twice
 * as long as the filter, so the newest N frames are always one contiguous
 * window and the inner loop has no wrap-around.
 */
#ifndef SRC_LAB_RT_H
#define SRC_LAB_RT_H

#include <stddef.h>
#include <stdint.h>

#if defined(__ARM_NEON) || defined(__ARM_NEON__)
#include <arm_neon.h>
#define SRCL_HAVE_NEON 1
#else
#define SRCL_HAVE_NEON 0
#endif

#ifdef __cplusplus
extern "C" {
#endif

struct srcl {
    unsigned L, M;          /* out/in = L/M in lowest terms */
    unsigned N;             /* taps per phase, a multiple of 4 */
    unsigned max_out_per_in;/* ceil(L / M): outputs one input frame can complete */
    const float *coef;      /* L * N, phase-major, oldest-to-newest tap order */
    float *hist[2];         /* doubled ring preceded by N permanent zeros per channel */
    unsigned valid;         /* frames written since reset, capped at N */
    unsigned w;             /* next write slot in [0, N) */
    unsigned phase;         /* phase of the next output */
    unsigned skip;          /* input frames still to push before the next output */
    int use_neon;
    /* Filled by srcl_init for reporting; never read by the audio path. */
    double latency_in_frames;
    size_t table_bytes, state_bytes;
    void *mem;
};

/* Output frames that srcl_process() can produce from in_frames input frames
 * at most. Size the output buffer with this and the call consumes all input. */
static inline size_t srcl_out_frames_max(const struct srcl *s, size_t in_frames)
{
    return in_frames * s->max_out_per_in;
}

/* Back to the state right after srcl_init(): silent history, first output
 * phase. The permanent zero prefix replaces stale history in O(1). */
static inline void srcl_reset(struct srcl *s)
{
    s->valid = 0;
    s->w = 0;
    s->phase = 0;
    s->skip = 1;
}

/* Dot product of one phase against both channels' windows. */
static inline void srcl_dot_scalar(const float *c, const float *a, const float *b,
                                   unsigned n, float *ya, float *yb)
{
    /* Four partial sums per channel: lets the compiler vectorise, and keeps the
     * summation order fixed so every chunking of a stream gives the same bits. */
    float a0 = 0, a1 = 0, a2 = 0, a3 = 0, b0 = 0, b1 = 0, b2 = 0, b3 = 0;
    for (unsigned j = 0; j < n; j += 4) {
        a0 += c[j] * a[j];         b0 += c[j] * b[j];
        a1 += c[j + 1] * a[j + 1]; b1 += c[j + 1] * b[j + 1];
        a2 += c[j + 2] * a[j + 2]; b2 += c[j + 2] * b[j + 2];
        a3 += c[j + 3] * a[j + 3]; b3 += c[j + 3] * b[j + 3];
    }
    *ya = (a0 + a1) + (a2 + a3);
    *yb = (b0 + b1) + (b2 + b3);
}

#if SRCL_HAVE_NEON
static inline void srcl_dot_neon(const float *c, const float *a, const float *b,
                                 unsigned n, float *ya, float *yb)
{
    float32x4_t va = vdupq_n_f32(0.0f), vb = vdupq_n_f32(0.0f);
    for (unsigned j = 0; j < n; j += 4) {
        float32x4_t vc = vld1q_f32(c + j);
        va = vmlaq_f32(va, vc, vld1q_f32(a + j));
        vb = vmlaq_f32(vb, vc, vld1q_f32(b + j));
    }
#if defined(__aarch64__)
    *ya = vaddvq_f32(va);
    *yb = vaddvq_f32(vb);
#else
    float32x2_t sa = vadd_f32(vget_low_f32(va), vget_high_f32(va));
    float32x2_t sb = vadd_f32(vget_low_f32(vb), vget_high_f32(vb));
    *ya = vget_lane_f32(vpadd_f32(sa, sa), 0);
    *yb = vget_lane_f32(vpadd_f32(sb, sb), 0);
#endif
}
#endif

/* Convert interleaved stereo. Consumes input frames while the output buffer
 * has room for everything the next input frame can complete, so the stream
 * never loses or repeats a frame whatever the chunk sizes. Returns output
 * frames written; *in_used (if not NULL) gets input frames consumed. The
 * work is bounded: N multiply-adds per channel per output frame plus a
 * constant per input frame. */
static inline size_t srcl_process(struct srcl *s, const float *in, size_t in_frames,
                                  float *out, size_t out_cap, size_t *in_used)
{
    const unsigned N = s->N, L = s->L, M = s->M;
    float *h0 = s->hist[0], *h1 = s->hist[1];
    unsigned w = s->w, phase = s->phase, skip = s->skip;
    size_t i = 0, o = 0;

    for (; i < in_frames; i++) {
        if (out_cap - o < s->max_out_per_in)
            break;
        float l = in[2 * i], r = in[2 * i + 1];
        h0[w] = l; h0[w + N] = l;
        h1[w] = r; h1[w + N] = r;
        /* Until the first wrap the newest frames start at slot zero.
         * Read the prefix and those frames only, never pre-seek samples. */
        if (s->valid < N) ++s->valid;
        int first = s->valid < N ? (int)s->valid - (int)N : (int)w + 1;
        const float *wa = h0 + first, *wb = h1 + first;
        w = (w + 1 == N) ? 0 : w + 1;
        if (--skip)
            continue;
        do {
            const float *c = s->coef + (size_t)phase * N;
            float ya, yb;
#if SRCL_HAVE_NEON
            if (s->use_neon)
                srcl_dot_neon(c, wa, wb, N, &ya, &yb);
            else
#endif
                srcl_dot_scalar(c, wa, wb, N, &ya, &yb);
            out[2 * o] = ya;
            out[2 * o + 1] = yb;
            o++;
            phase += M;
            skip += phase / L;
            phase %= L;
        } while (skip == 0);
    }
    s->w = w; s->phase = phase; s->skip = skip;
    if (in_used)
        *in_used = i;
    return o;
}

#ifdef __cplusplus
}
#endif
#endif /* SRC_LAB_RT_H */
