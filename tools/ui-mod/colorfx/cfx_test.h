/* Host-side test kit for the ColorFX processors (libm, stdio and static buffers are fine here; the module itself
 * stays free of them). Include it from a test .c file; build with the commands in colorfx/run_tests.sh.
 *
 * cfx_t_conformance(effect, &opts) holds one effect to the whole processor contract of cfx.h at 44.1, 48 and 96 kHz,
 * stereo and mono: sane output (finite, bounded, no denormals), exact block-size invariance, reset, rate changes, in-place
 * operation, zero-length calls, mono without touching channel 1, unprepared / failed prepare pass-through, silent tails,
 * and the neutral centre. Each effect's own test file calls it first and then adds its effect-specific checks.
 */
#ifndef CFX_TEST_H
#define CFX_TEST_H

#include <float.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "cfx_all.h"

/* A test file uses some of these helpers, not all. */
#pragma GCC diagnostic ignored "-Wunused-function"
#pragma GCC diagnostic ignored "-Wunused-variable"

static unsigned cfx_t_failures, cfx_t_checks;
#define CFX_T_CHECK(cond, ...)                                  \
    do {                                                        \
        ++cfx_t_checks;                                         \
        if (!(cond)) {                                          \
            ++cfx_t_failures;                                   \
            printf("FAIL %s:%d: ", __FILE__, __LINE__);         \
            printf(__VA_ARGS__);                                \
            printf("\n");                                       \
        }                                                       \
    } while (0)

/* CPU-time assertions are meaningless in a sanitizer build (instrumented code is several times slower): the timings are still
 * printed, only the check is skipped. The same guard as CFX_PAS_TIMED (cfx_pitchat_stim.h), test_cfx_gate_comp.c and
 * test_color_fx_rate.c. Use as CFX_T_CHECK(!CFX_T_TIMED || <time within budget>, ...). */
#if defined(__SANITIZE_ADDRESS__) || defined(__SANITIZE_THREAD__)
#define CFX_T_TIMED 0
#else
#define CFX_T_TIMED 1
#endif

static int cfx_t_done(const char *name) {
    printf("%s: %s (%u checks, %u failed)\n", name, cfx_t_failures ? "FAIL" : "PASS", cfx_t_checks, cfx_t_failures);
    return cfx_t_failures ? 1 : 0;
}

/* Three static effect slots, enough for the comparisons below. */
static union cfx_any cfx_t_slot[3];

/* ---- signals ---- */
static void cfx_t_gen_noise(float *x, unsigned n, float amp, uint32_t seed) {
    uint32_t s = seed ? seed : 1u;
    for (unsigned i = 0; i < n; ++i) x[i] = amp * cfx_rng_f(&s);
}
static void cfx_t_gen_sine(float *x, unsigned n, double freq, unsigned rate, float amp) {
    for (unsigned i = 0; i < n; ++i) x[i] = amp * (float)sin(6.283185307179586 * freq * (double)i / (double)rate);
}
/* Logarithmic sweep f0 .. f1 over n samples. */
static void cfx_t_gen_sweep(float *x, unsigned n, double f0, double f1, unsigned rate, float amp) {
    double ph = 0.0, k = log(f1 / f0) / (double)n;
    for (unsigned i = 0; i < n; ++i) {
        double f = f0 * exp(k * (double)i);
        ph += 6.283185307179586 * f / (double)rate;
        x[i] = amp * (float)sin(ph);
    }
}
static void cfx_t_gen_impulse(float *x, unsigned n, unsigned at, float amp) {
    memset(x, 0, (size_t)n * sizeof(float));
    if (at < n) x[at] = amp;
}

/* ---- rendering ---- */
struct cfx_t_ev { uint64_t at; int id; float v; };
#define CFX_T_MAXN 200000u
static float cfx_t_in[2][CFX_T_MAXN], cfx_t_out[3][2][CFX_T_MAXN];

/* Renders n frames. Events (sorted by `at`) are applied at exactly their sample index: blocks are split there, so the
 * result is comparable across block sizes. in[ch] / out[ch] may be NULL for a channel a mono processor never touches.
 * inplace: process(out, out), out preloaded by the caller with the input. zero_calls: a zero-length call before each block. */
static void cfx_t_render(struct cfx_processor *p, const float *const in[2], float *const out[2], unsigned n, unsigned block,
                         const struct cfx_t_ev *ev, unsigned nev, int inplace, int zero_calls) {
    unsigned pos = 0, e = 0;
    if (block == 0u) block = n ? n : 1u;
    while (pos < n) {
        while (e < nev && ev[e].at <= pos) { cfx_set_parameter(p, ev[e].id, ev[e].v); ++e; }
        unsigned end = pos + block;
        if (end > n) end = n;
        if (e < nev && ev[e].at < end) end = (unsigned)ev[e].at;
        const float *ip[2];
        float *op[2];
        for (unsigned ch = 0; ch < 2u; ++ch) {
            op[ch] = out[ch] ? out[ch] + pos : NULL;
            ip[ch] = inplace ? (const float *)op[ch] : (in[ch] ? in[ch] + pos : NULL);
        }
        if (zero_calls) cfx_process(p, ip, op, 0u);
        cfx_process(p, ip, op, end - pos);
        pos = end;
    }
}

struct cfx_t_stat { double rms; float peak; unsigned nonfinite, denormal; };
static struct cfx_t_stat cfx_t_stat_of(const float *x, unsigned n) {
    struct cfx_t_stat s = {0.0, 0.0f, 0u, 0u};
    double sum = 0.0;
    for (unsigned i = 0; i < n; ++i) {
        float v = x[i];
        if (!isfinite(v)) { ++s.nonfinite; continue; }
        if (v != 0.0f && fabsf(v) < 1.17549435e-38f) ++s.denormal;
        if (fabsf(v) > s.peak) s.peak = fabsf(v);
        sum += (double)v * (double)v;
    }
    s.rms = n ? sqrt(sum / (double)n) : 0.0;
    return s;
}
static float cfx_t_maxdiff(const float *a, const float *b, unsigned n) {
    float m = 0.0f;
    for (unsigned i = 0; i < n; ++i) {
        float d = fabsf(a[i] - b[i]);
        if (!(d <= m)) m = d; /* NaN counts as the maximum */
    }
    return m;
}
/* Largest sample-to-sample step: the click detector. */
static float cfx_t_maxstep(const float *x, unsigned n) {
    float m = 0.0f;
    for (unsigned i = 1; i < n; ++i) {
        float d = fabsf(x[i] - x[i - 1u]);
        if (d > m) m = d;
    }
    return m;
}
static float cfx_t_maxabs(const float *x, unsigned n) {
    float m = 0.0f;
    for (unsigned i = 0; i < n; ++i)
        if (fabsf(x[i]) > m) m = fabsf(x[i]);
    return m;
}
/* Index of the first sample whose magnitude exceeds thresh, or n. */
static unsigned cfx_t_first_over(const float *x, unsigned n, float thresh) {
    for (unsigned i = 0; i < n; ++i)
        if (fabsf(x[i]) > thresh) return i;
    return n;
}

/* A prepared processor in cfx_t_slot[slot]; NULL (and a failed check) when it cannot be made. */
static struct cfx_processor *cfx_t_make(int effect, unsigned slot, unsigned rate, unsigned channels) {
    memset(&cfx_t_slot[slot], 0, sizeof cfx_t_slot[slot]); /* pristine memory: a prepare() that forgets to clear state shows up */
    struct cfx_processor *p = cfx_create(effect, &cfx_t_slot[slot], sizeof cfx_t_slot[slot]);
    CFX_T_CHECK(p != NULL, "%s: cfx_create failed", cfx_effect_name(effect));
    if (!p) return NULL;
    CFX_T_CHECK(cfx_prepare(p, rate, 512u, channels) == 0, "%s: prepare(%u, %u) failed", cfx_effect_name(effect), rate, channels);
    return p;
}

/* ---- conformance ---- */
struct cfx_t_opts {
    float peak_limit;   /* output must stay below this (default 8) */
    float block_tol;    /* largest allowed difference between block sizes (default 0: bit-exact) */
    float tail_seconds; /* silent input for this long must end below tail_floor (default 15) */
    float tail_floor;   /* default 1e-5 */
    int generates;      /* the effect makes sound from silence (Noise): skip the tail and neutral checks */
    int neutral_centre; /* COLOR 0.5 (codes 127 and 128 too) gives the input back, within neutral_tol */
    float neutral_tol;  /* default 1e-6 */
    unsigned latency_max; /* reported latency must not exceed this (default 8192) */
    int mono_matches_left; /* mono output equals the left channel of a stereo run fed the same left and a silent right */
    float hostile_limit;   /* output bound for the hostile-input check (default 512: a 64-sample input guard times resonant gain) */
};
static struct cfx_t_opts cfx_t_opts_default(void) {
    struct cfx_t_opts o;
    memset(&o, 0, sizeof o);
    o.peak_limit = 8.0f;
    o.tail_seconds = 15.0f;
    o.tail_floor = 1.0e-5f;
    o.neutral_tol = 1.0e-6f;
    o.latency_max = 8192u;
    o.hostile_limit = 512.0f;
    return o;
}

/* The control script every check uses: moves, jumps across the neutral centre, hold on and off. */
static unsigned cfx_t_script(struct cfx_t_ev *ev, unsigned n) {
    unsigned k = 0;
    /* Every parameter is set at sample 0: parameters persist across reset() and prepare() by contract, so a run that continues
     * an earlier one must start from the same parameter set as a fresh instance for the comparisons below to mean anything
     * (an effect with a delay time, a feedback or a type is audible from those from the first sample). Defaults as in cfx_base_defaults(). */
    for (int id = CFX_P_PARAM; id < CFX_P_COUNT; ++id) ev[k++] = (struct cfx_t_ev){0, id, id == CFX_P_HOLD ? 0.0f : 0.5f};
    ev[k++] = (struct cfx_t_ev){0, CFX_P_COLOR, 0.5f};
    ev[k++] = (struct cfx_t_ev){n / 8u, CFX_P_COLOR, 0.12f};
    ev[k++] = (struct cfx_t_ev){n / 8u, CFX_P_PARAM, 0.85f};
    ev[k++] = (struct cfx_t_ev){n / 4u, CFX_P_HOLD, 1.0f};
    ev[k++] = (struct cfx_t_ev){n / 4u + 7u, CFX_P_TIME, 0.35f};
    ev[k++] = (struct cfx_t_ev){3u * n / 8u, CFX_P_COLOR, 0.5f};
    ev[k++] = (struct cfx_t_ev){n / 2u, CFX_P_COLOR, 0.91f};
    ev[k++] = (struct cfx_t_ev){n / 2u, CFX_P_HOLD, 0.0f};
    ev[k++] = (struct cfx_t_ev){5u * n / 8u, CFX_P_PARAM, 0.15f};
    ev[k++] = (struct cfx_t_ev){5u * n / 8u + 1u, CFX_P_FEEDBACK, 0.8f};
    ev[k++] = (struct cfx_t_ev){3u * n / 4u, CFX_P_COLOR, 0.3f};
    ev[k++] = (struct cfx_t_ev){7u * n / 8u, CFX_P_COLOR, 0.88f};
    ev[k++] = (struct cfx_t_ev){7u * n / 8u, CFX_P_FEEDBACK, 0.4f};
    return k;
}

static void cfx_t_conformance_rate(int effect, unsigned rate, unsigned channels, const struct cfx_t_opts *o) {
    const char *name = cfx_effect_name(effect);
    unsigned n = rate; /* one second */
    struct cfx_t_ev ev[32];
    unsigned nev = cfx_t_script(ev, n);
    static const unsigned blocks[] = {1u, 7u, 64u, 128u, 225u, 512u, 1024u, 2048u};
    const float *in[2] = {cfx_t_in[0], channels > 1u ? cfx_t_in[1] : NULL};
    float *outp[3][2];
    for (unsigned k = 0; k < 3u; ++k) { outp[k][0] = cfx_t_out[k][0]; outp[k][1] = channels > 1u ? cfx_t_out[k][1] : NULL; }
    cfx_t_gen_noise(cfx_t_in[0], n, 0.5f, 101u);
    cfx_t_gen_noise(cfx_t_in[1], n, 0.5f, 202u);

    /* reference render, block 512 */
    struct cfx_processor *p = cfx_t_make(effect, 0, rate, channels);
    if (!p) return;
    cfx_t_render(p, in, outp[0], n, 512u, ev, nev, 0, 0);
    for (unsigned ch = 0; ch < channels; ++ch) {
        struct cfx_t_stat s = cfx_t_stat_of(cfx_t_out[0][ch], n);
        CFX_T_CHECK(s.nonfinite == 0u, "%s %u Hz ch%u: %u non-finite samples", name, rate, ch, s.nonfinite);
        CFX_T_CHECK(s.denormal == 0u, "%s %u Hz ch%u: %u denormal samples", name, rate, ch, s.denormal);
        CFX_T_CHECK(s.peak < o->peak_limit, "%s %u Hz ch%u: peak %.3f over %.1f", name, rate, ch, (double)s.peak, (double)o->peak_limit);
    }
    CFX_T_CHECK(p->tick == (uint64_t)n, "%s %u Hz: tick %llu after %u frames", name, rate, (unsigned long long)p->tick, n);

    /* block-size invariance */
    for (unsigned b = 0; b < sizeof blocks / sizeof blocks[0]; ++b) {
        struct cfx_processor *q = cfx_t_make(effect, 1, rate, channels);
        if (!q) return;
        cfx_t_render(q, in, outp[1], n, blocks[b], ev, nev, 0, 0);
        for (unsigned ch = 0; ch < channels; ++ch) {
            float d = cfx_t_maxdiff(cfx_t_out[0][ch], cfx_t_out[1][ch], n);
            CFX_T_CHECK(d <= o->block_tol, "%s %u Hz ch%u: block %u differs from block 512 by %.3g (tolerance %.3g)", name, rate, ch,
                        blocks[b], (double)d, (double)o->block_tol);
        }
    }
    /* zero-length calls change nothing */
    {
        struct cfx_processor *q = cfx_t_make(effect, 1, rate, channels);
        if (!q) return;
        cfx_t_render(q, in, outp[1], n, 128u, ev, nev, 0, 1);
        for (unsigned ch = 0; ch < channels; ++ch) {
            float d = cfx_t_maxdiff(cfx_t_out[0][ch], cfx_t_out[1][ch], n);
            CFX_T_CHECK(d <= o->block_tol, "%s %u Hz ch%u: zero-length calls change the output by %.3g", name, rate, ch, (double)d);
        }
    }
    /* in place equals out of place */
    {
        struct cfx_processor *q = cfx_t_make(effect, 1, rate, channels);
        if (!q) return;
        for (unsigned ch = 0; ch < channels; ++ch) memcpy(cfx_t_out[1][ch], cfx_t_in[ch], (size_t)n * sizeof(float));
        cfx_t_render(q, in, outp[1], n, 225u, ev, nev, 1, 0);
        for (unsigned ch = 0; ch < channels; ++ch) {
            float d = cfx_t_maxdiff(cfx_t_out[0][ch], cfx_t_out[1][ch], n);
            CFX_T_CHECK(d <= o->block_tol, "%s %u Hz ch%u: in-place differs by %.3g", name, rate, ch, (double)d);
        }
    }
    /* two fresh instances agree (determinism) and a reset one equals a fresh one */
    {
        struct cfx_processor *q = cfx_t_make(effect, 1, rate, channels);
        if (!q) return;
        cfx_t_render(q, in, outp[1], n, 300u, ev, nev, 0, 0); /* garbage run: state, tick, parameters all disturbed */
        cfx_reset(q);
        CFX_T_CHECK(q->tick == 0u, "%s %u Hz: tick %llu after reset", name, rate, (unsigned long long)q->tick);
        cfx_t_render(q, in, outp[1], n, 512u, ev, nev, 0, 0);
        for (unsigned ch = 0; ch < channels; ++ch) {
            float d = cfx_t_maxdiff(cfx_t_out[0][ch], cfx_t_out[1][ch], n);
            CFX_T_CHECK(d <= o->block_tol, "%s %u Hz ch%u: after reset the output differs from a fresh run by %.3g", name, rate, ch, (double)d);
        }
        /* a reset during a tail: nothing of the old tail may come out */
        cfx_t_render(q, in, outp[1], n / 2u, 512u, ev, nev, 0, 0);
        cfx_reset(q);
        static float zeros[4096];
        const float *zin[2] = {zeros, channels > 1u ? zeros : NULL};
        float *zout[2] = {cfx_t_out[2][0], channels > 1u ? cfx_t_out[2][1] : NULL};
        struct cfx_t_ev quiet[2] = {{0, CFX_P_COLOR, 0.5f}, {0, CFX_P_HOLD, 0.0f}};
        cfx_t_render(q, zin, zout, 4096u, 512u, quiet, 2u, 0, 0);
        if (!o->generates)
            for (unsigned ch = 0; ch < channels; ++ch)
                CFX_T_CHECK(cfx_t_maxabs(cfx_t_out[2][ch], 4096u) == 0.0f, "%s %u Hz ch%u: sound after a reset with silent input", name, rate, ch);
    }
}

static void cfx_t_conformance_rate_change(int effect, const struct cfx_t_opts *o) {
    const char *name = cfx_effect_name(effect);
    static const unsigned rates[] = {44100u, 96000u, 48000u, 88200u};
    struct cfx_t_ev ev[32];
    struct cfx_processor *p = cfx_t_make(effect, 0, 44100u, 2u);
    if (!p) return;
    for (unsigned r = 0; r < sizeof rates / sizeof rates[0]; ++r) {
        unsigned rate = rates[r], n = rate / 2u;
        unsigned nev = cfx_t_script(ev, n);
        cfx_t_gen_noise(cfx_t_in[0], n, 0.5f, 7u + r);
        cfx_t_gen_noise(cfx_t_in[1], n, 0.5f, 77u + r);
        const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
        float *o0[2] = {cfx_t_out[0][0], cfx_t_out[0][1]}, *o1[2] = {cfx_t_out[1][0], cfx_t_out[1][1]};
        CFX_T_CHECK(cfx_prepare(p, rate, 512u, 2u) == 0, "%s: prepare(%u) failed in the rate sequence", name, rate);
        struct cfx_processor *q = cfx_t_make(effect, 1, rate, 2u);
        if (!q) return;
        cfx_t_render(p, in, o0, n, 512u, ev, nev, 0, 0);
        cfx_t_render(q, in, o1, n, 512u, ev, nev, 0, 0);
        for (unsigned ch = 0; ch < 2u; ++ch) {
            struct cfx_t_stat s = cfx_t_stat_of(cfx_t_out[0][ch], n);
            CFX_T_CHECK(s.nonfinite == 0u && s.denormal == 0u && s.peak < o->peak_limit, "%s: rate change to %u Hz ch%u: %u non-finite, %u denormal, peak %.3f", name,
                        rate, ch, s.nonfinite, s.denormal, (double)s.peak);
            float d = cfx_t_maxdiff(cfx_t_out[0][ch], cfx_t_out[1][ch], n);
            CFX_T_CHECK(d <= o->block_tol, "%s: prepare at %u Hz after another rate differs from a fresh instance by %.3g", name, rate, (double)d);
        }
    }
}

static void cfx_t_conformance_edges(int effect, const struct cfx_t_opts *o) {
    const char *name = cfx_effect_name(effect);
    /* unprepared: audio passes through; failed prepare: the same */
    memset(&cfx_t_slot[0], 0, sizeof cfx_t_slot[0]);
    struct cfx_processor *p = cfx_create(effect, &cfx_t_slot[0], sizeof cfx_t_slot[0]);
    CFX_T_CHECK(p != NULL, "%s: create", name);
    if (!p) return;
    float a[64], b[64];
    cfx_t_gen_noise(a, 64u, 0.5f, 3u);
    const float *in[2] = {a, NULL};
    float *out[2] = {b, NULL};
    cfx_process(p, in, out, 64u);
    CFX_T_CHECK(!memcmp(a, b, sizeof a), "%s: unprepared process is not a pass-through", name);
    CFX_T_CHECK(cfx_prepare(p, 8000u, 512u, 2u) != 0, "%s: prepare accepted 8000 Hz", name);
    CFX_T_CHECK(cfx_prepare(p, 192000u, 512u, 2u) != 0, "%s: prepare accepted 192000 Hz", name);
    CFX_T_CHECK(cfx_prepare(p, 48000u, 512u, 3u) != 0, "%s: prepare accepted 3 channels", name);
    CFX_T_CHECK(cfx_prepare(p, 48000u, 512u, 0u) != 0, "%s: prepare accepted 0 channels", name);
    memset(b, 0, sizeof b);
    cfx_process(p, in, out, 64u);
    CFX_T_CHECK(!memcmp(a, b, sizeof a), "%s: process after a failed prepare is not a pass-through", name);
    /* bad parameter values are ignored or clamped, never poison the output */
    CFX_T_CHECK(cfx_prepare(p, 48000u, 512u, 1u) == 0, "%s: mono prepare", name);
    cfx_set_parameter(p, CFX_P_COLOR, (float)NAN);
    cfx_set_parameter(p, CFX_P_PARAM, 7.0f);
    cfx_set_parameter(p, CFX_P_TIME, -3.0f);
    cfx_set_parameter(p, 99, 0.5f);
    cfx_set_parameter(p, -1, 0.5f);
    unsigned n = 48000u / 2u;
    cfx_t_gen_noise(cfx_t_in[0], n, 0.5f, 9u);
    const float *mi[2] = {cfx_t_in[0], NULL};
    float *mo[2] = {cfx_t_out[0][0], NULL}; /* channel 1 pointers are NULL: a mono processor must not touch them */
    cfx_t_render(p, mi, mo, n, 480u, NULL, 0u, 0, 0);
    struct cfx_t_stat s = cfx_t_stat_of(cfx_t_out[0][0], n);
    CFX_T_CHECK(s.nonfinite == 0u && s.denormal == 0u && s.peak < o->peak_limit, "%s: mono run with odd parameters: %u non-finite, %u denormal, peak %.3f", name,
                s.nonfinite, s.denormal, (double)s.peak);
    CFX_T_CHECK(cfx_get_latency_samples(p) <= o->latency_max, "%s: latency %u over %u", name, cfx_get_latency_samples(p), o->latency_max);
}

/* Silent input after sound: the tail must end (HOLD off), and a processor with the neutral centre must give the input back. */
static void cfx_t_conformance_tail_neutral(int effect, unsigned rate, const struct cfx_t_opts *o) {
    const char *name = cfx_effect_name(effect);
    if (o->generates) return;
    struct cfx_processor *p = cfx_t_make(effect, 0, rate, 2u);
    if (!p) return;
    unsigned n = rate / 2u;
    cfx_t_gen_noise(cfx_t_in[0], n, 0.5f, 11u);
    cfx_t_gen_noise(cfx_t_in[1], n, 0.5f, 12u);
    const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
    float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
    struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 0.88f}, {0, CFX_P_PARAM, 0.6f}, {0, CFX_P_HOLD, 0.0f}};
    cfx_t_render(p, in, out, n, 256u, ev, 3u, 0, 0);
    static float zeros[2048], sink[2][2048];
    const float *zin[2] = {zeros, zeros};
    float *zout[2] = {sink[0], sink[1]};
    unsigned total = (unsigned)((double)o->tail_seconds * (double)rate), done = 0u;
    float last = 0.0f;
    while (done < total) {
        unsigned k = total - done < 2048u ? total - done : 2048u;
        cfx_t_render(p, zin, zout, k, 2048u, NULL, 0u, 0, 0);
        done += k;
        if (done + rate >= total) {
            float m = cfx_t_maxabs(sink[0], k);
            float m1 = cfx_t_maxabs(sink[1], k);
            if (m1 > m) m = m1;
            if (m > last) last = m;
        }
    }
    CFX_T_CHECK(last < o->tail_floor, "%s %u Hz: still %.3g in the last second after %.0f s of silence", name, rate, (double)last, (double)o->tail_seconds);

    if (!o->neutral_centre) return;
    static const float centres[] = {0.5f, 127.0f / 255.0f, 128.0f / 255.0f};
    for (unsigned c = 0; c < 3u; ++c) {
        struct cfx_processor *q = cfx_t_make(effect, 1, rate, 2u);
        if (!q) return;
        struct cfx_t_ev nev[1] = {{0, CFX_P_COLOR, centres[c]}};
        cfx_t_render(q, in, out, n, 256u, nev, 1u, 0, 0);
        unsigned lat = cfx_get_latency_samples(q);
        for (unsigned ch = 0; ch < 2u; ++ch) {
            float d = 0.0f;
            for (unsigned i = n / 2u; i < n; ++i) {
                float x = i >= lat ? cfx_t_in[ch][i - lat] : 0.0f;
                float e = fabsf(cfx_t_out[0][ch][i] - x);
                if (e > d) d = e;
            }
            CFX_T_CHECK(d <= o->neutral_tol, "%s %u Hz ch%u: colour code %d is not neutral (off by %.3g, tolerance %.3g)", name, rate, ch, cfx_ctl8(centres[c]),
                        (double)d, (double)o->neutral_tol);
        }
    }
}

/* Hostile input: NaN, infinities and absurd finite values inside normal audio must never reach the output as a non-finite or
 * unbounded sample and must not poison the state (a NaN that enters a feedback loop stays for ever, so the whole run is checked,
 * not just the burst). Neutral and engaged controls, hold on, stereo and mono. Bit-exact neutral behaviour on ordinary audio is
 * untouched (cfx_in_guard passes |x| <= CFX_IN_LIMIT unchanged). */
static void cfx_t_conformance_hostile(int effect, unsigned rate, const struct cfx_t_opts *o) {
    const char *name = cfx_effect_name(effect);
    float limit = o->hostile_limit > 0.0f ? o->hostile_limit : 512.0f;
    static const float bad[] = {(float)NAN, (float)INFINITY, -(float)INFINITY, 1.0e30f, -1.0e30f, 3.0e38f, -3.0e38f, 1.0e10f};
    static const float colours[] = {0.5f, 0.12f, 0.9f, 0.0f, 1.0f};
    unsigned n = rate;
    for (unsigned chans = 1u; chans <= 2u; ++chans) {
        for (unsigned c = 0; c < sizeof colours / sizeof colours[0]; ++c) {
            struct cfx_processor *p = cfx_t_make(effect, 0, rate, chans);
            if (!p) return;
            cfx_t_gen_noise(cfx_t_in[0], n, 0.5f, 31u + c);
            cfx_t_gen_noise(cfx_t_in[1], n, 0.5f, 61u + c);
            for (unsigned k = 0; k < 16u; ++k)
                for (unsigned ch = 0; ch < chans; ++ch) {
                    unsigned at = n / 8u + k * (n / 40u);
                    for (unsigned j = 0; j < 3u; ++j) cfx_t_in[ch][at + j] = bad[(k + ch + j) % (sizeof bad / sizeof bad[0])];
                }
            struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, colours[c]}, {0, CFX_P_PARAM, 0.9f}, {0, CFX_P_HOLD, c == 2u ? 1.0f : 0.0f}, {0, CFX_P_FEEDBACK, 0.9f}};
            const float *in[2] = {cfx_t_in[0], chans > 1u ? cfx_t_in[1] : NULL};
            float *out[2] = {cfx_t_out[0][0], chans > 1u ? cfx_t_out[0][1] : NULL};
            cfx_t_render(p, in, out, n, 225u, ev, 4u, 0, 0);
            for (unsigned ch = 0; ch < chans; ++ch) {
                struct cfx_t_stat s = cfx_t_stat_of(cfx_t_out[0][ch], n);
                CFX_T_CHECK(s.nonfinite == 0u && s.denormal == 0u && s.peak <= limit,
                            "%s %u Hz %uch colour %.2f ch%u: hostile input gave %u non-finite, %u denormal samples, peak %.4g (limit %.0f)", name, rate, chans,
                            (double)colours[c], ch, s.nonfinite, s.denormal, (double)s.peak, (double)limit);
            }
        }
    }
}

/* Layout after a failed prepare: the pass-through must follow the channel count the caller asked for (a stereo request copies both
 * channels even though the rate was rejected; after a successful stereo prepare, a rejected mono request must not touch channel 1). */
static void cfx_t_conformance_layout(int effect) {
    const char *name = cfx_effect_name(effect);
    enum { N = 64 };
    float a[2][N], b[2][N];
    cfx_t_gen_noise(a[0], N, 0.5f, 5u);
    cfx_t_gen_noise(a[1], N, 0.5f, 6u);
    /* 1. fresh instance, stereo request at an unsupported rate */
    memset(&cfx_t_slot[0], 0, sizeof cfx_t_slot[0]);
    struct cfx_processor *p = cfx_create(effect, &cfx_t_slot[0], sizeof cfx_t_slot[0]);
    CFX_T_CHECK(p != NULL, "%s: create", name);
    if (!p) return;
    CFX_T_CHECK(cfx_prepare(p, 8000u, 512u, 2u) != 0, "%s: prepare accepted 8000 Hz", name);
    const float *in2[2] = {a[0], a[1]};
    float *out2[2] = {b[0], b[1]};
    memset(b, 0, sizeof b);
    cfx_process(p, in2, out2, N);
    CFX_T_CHECK(!memcmp(a[0], b[0], sizeof a[0]) && !memcmp(a[1], b[1], sizeof a[1]), "%s: a stereo request rejected for its rate does not pass both channels through", name);
    /* 2. after a successful stereo prepare, a mono request at an unsupported rate: channel 1 is never touched (NULL pointers) */
    CFX_T_CHECK(cfx_prepare(p, 48000u, 512u, 2u) == 0, "%s: stereo prepare", name);
    CFX_T_CHECK(cfx_prepare(p, 8000u, 512u, 1u) != 0, "%s: prepare accepted 8000 Hz (mono)", name);
    const float *in1[2] = {a[0], NULL};
    float *out1[2] = {b[0], NULL};
    memset(b, 0, sizeof b);
    cfx_process(p, in1, out1, N);
    CFX_T_CHECK(!memcmp(a[0], b[0], sizeof a[0]), "%s: a mono request rejected for its rate does not pass channel 0 through", name);
    /* 3. after a successful mono prepare, a stereo request at an unsupported rate copies both channels */
    CFX_T_CHECK(cfx_prepare(p, 48000u, 512u, 1u) == 0, "%s: mono prepare", name);
    CFX_T_CHECK(cfx_prepare(p, 8000u, 512u, 2u) != 0, "%s: prepare accepted 8000 Hz (stereo again)", name);
    memset(b, 0, sizeof b);
    cfx_process(p, in2, out2, N);
    CFX_T_CHECK(!memcmp(a[0], b[0], sizeof a[0]) && !memcmp(a[1], b[1], sizeof a[1]), "%s: stereo request after a mono prepare does not pass both channels through", name);
    /* 4. an invalid channel count leaves the layout as it was and iterates over nothing untrusted */
    CFX_T_CHECK(cfx_prepare(p, 48000u, 512u, 7u) != 0 && cfx_prepare(p, 48000u, 512u, 0u) != 0, "%s: prepare accepted a bad channel count", name);
    memset(b, 0, sizeof b);
    cfx_process(p, in2, out2, N);
    CFX_T_CHECK(!memcmp(a[0], b[0], sizeof a[0]) && !memcmp(a[1], b[1], sizeof a[1]), "%s: pass-through after a bad channel count", name);
}

/* A zero-frame call returns before touching any state or pointer: an empty call between prepare (or reset) and the first parameter
 * update changes nothing, whatever the first-block snap would have done. */
static void cfx_t_conformance_zero_first(int effect, const struct cfx_t_opts *o) {
    const char *name = cfx_effect_name(effect);
    const unsigned rate = 48000u, n = 12000u;
    struct cfx_t_ev ev[32];
    unsigned nev = cfx_t_script(ev, n);
    cfx_t_gen_noise(cfx_t_in[0], n, 0.5f, 41u);
    cfx_t_gen_noise(cfx_t_in[1], n, 0.5f, 42u);
    for (unsigned chans = 1u; chans <= 2u; ++chans) {
        const float *in[2] = {cfx_t_in[0], chans > 1u ? cfx_t_in[1] : NULL};
        float *ref[2] = {cfx_t_out[0][0], chans > 1u ? cfx_t_out[0][1] : NULL};
        float *tst[2] = {cfx_t_out[1][0], chans > 1u ? cfx_t_out[1][1] : NULL};
        struct cfx_processor *a = cfx_t_make(effect, 0, rate, chans);
        if (!a) return;
        cfx_t_render(a, in, ref, n, 225u, ev, nev, 0, 0);
        for (unsigned variant = 0; variant < 2u; ++variant) {
            struct cfx_processor *q = cfx_t_make(effect, 1, rate, chans);
            if (!q) return;
            if (variant) {
                cfx_t_render(q, in, tst, 3000u, 225u, ev, nev, 0, 0); /* something to reset away */
                cfx_reset(q);
            }
            cfx_process(q, NULL, NULL, 0u); /* the empty call comes before the first parameter update */
            cfx_t_render(q, in, tst, n, 225u, ev, nev, 0, 0);
            for (unsigned ch = 0; ch < chans; ++ch) {
                float d = cfx_t_maxdiff(cfx_t_out[0][ch], cfx_t_out[1][ch], n);
                CFX_T_CHECK(d <= o->block_tol, "%s %uch ch%u %s: an empty call before the first parameter update changes the output by %.5g", name, chans, ch,
                            variant ? "after reset" : "after prepare", (double)d);
            }
        }
    }
}

/* PARAM (like COLOR) is an 8-bit control: every value that rounds to one code must sound identical, including a change in the middle
 * of a run. Code 128 is exactly the default 0.5. */
static void cfx_t_conformance_param_code(int effect, const struct cfx_t_opts *o) {
    const char *name = cfx_effect_name(effect);
    const unsigned rate = 48000u, n = 9600u;
    static const int codes[] = {0, 1, 2, 64, 100, 127, 128, 129, 200, 254, 255};
    static const float deltas[] = {-0.4f, 0.4f};
    static const int ids[] = {CFX_P_PARAM, CFX_P_COLOR};
    cfx_t_gen_noise(cfx_t_in[0], n, 0.5f, 51u);
    cfx_t_gen_noise(cfx_t_in[1], n, 0.5f, 52u);
    const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
    float *ref[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
    float *tst[2] = {cfx_t_out[1][0], cfx_t_out[1][1]};
    for (unsigned k = 0; k < 2u; ++k) {
        int id = ids[k], other = id == CFX_P_PARAM ? CFX_P_COLOR : CFX_P_PARAM;
        for (unsigned c = 0; c < sizeof codes / sizeof codes[0]; ++c) {
            struct cfx_t_ev ev[3] = {{0, other, 0.8f}, {0, id, 0.3f}, {n / 2u, id, cfx_ctl8_norm(codes[c])}};
            struct cfx_processor *a = cfx_t_make(effect, 0, rate, 2u);
            if (!a) return;
            cfx_t_render(a, in, ref, n, 225u, ev, 3u, 0, 0);
            for (unsigned d = 0; d < sizeof deltas / sizeof deltas[0]; ++d) {
                float v = ((float)codes[c] + deltas[d]) * (1.0f / 255.0f);
                struct cfx_t_ev ev2[3] = {{0, other, 0.8f}, {0, id, 0.3f}, {n / 2u, id, v}};
                struct cfx_processor *b = cfx_t_make(effect, 1, rate, 2u);
                if (!b) return;
                cfx_t_render(b, in, tst, n, 225u, ev2, 3u, 0, 0);
                for (unsigned ch = 0; ch < 2u; ++ch) {
                    float diff = cfx_t_maxdiff(cfx_t_out[0][ch], cfx_t_out[1][ch], n);
                    CFX_T_CHECK(diff <= o->block_tol, "%s: %s code %d given as %.4f differs from the code's own value by %.5g on ch%u", name,
                                id == CFX_P_PARAM ? "PARAM" : "COLOR", codes[c], (double)v, (double)diff, ch);
                }
            }
        }
    }
}

/* Hostile input after a rejected prepare (final-round review finding): the pass-through of a processor whose prepare was
 * rejected applies the same input guard as the normal path (|x| <= 64 bit for bit, NaN to 0, infinities and huge finite values
 * clamped to +/-64), with separate and in-place buffers, mono and stereo. Scenarios: never prepared (mono, the
 * default layout), a fresh instance whose first prepare is rejected for its rate, and an instance that ran engaged audio after a
 * successful prepare and then had a prepare rejected for its rate or for its channel count. The expected value comes from a
 * reference written here, not from the module's own guard. */
static float cfx_t_guard_ref(float x) {
    if (isnan(x)) return 0.0f;
    if (x > 64.0f) return 64.0f;
    if (x < -64.0f) return -64.0f;
    return x;
}
static uint32_t cfx_t_bits(float x) {
    uint32_t u;
    memcpy(&u, &x, sizeof u);
    return u;
}
static void cfx_t_conformance_rejected_hostile(int effect) {
    const char *name = cfx_effect_name(effect);
    enum { N = 96 };
    static const char *const scen_name[4] = {"never prepared", "first prepare rejected (8000 Hz)", "rejected (192000 Hz) after a good prepare",
                                             "rejected (3 channels) after a good prepare"};
    const float nan_neg = -(float)NAN, denorm = 1.0e-40f;
    const float bad[] = {(float)NAN, nan_neg, (float)INFINITY, -(float)INFINITY, FLT_MAX, -FLT_MAX, 1.0e30f, -1.0e30f, 3.0e38f,
                         64.0f, -64.0f, nextafterf(64.0f, 1.0e9f), -nextafterf(64.0f, 1.0e9f), 1.0e10f, denorm, -0.0f};
    const unsigned nbad = (unsigned)(sizeof bad / sizeof bad[0]);
    static float src[2][N], buf[2][N], ref[2][N];
    for (unsigned chans = 1u; chans <= 2u; ++chans)
        for (unsigned sc = 0; sc < 4u; ++sc) {
            if (sc == 0u && chans != 1u) continue; /* an unprepared processor has the one-channel layout */
            for (unsigned inplace = 0; inplace < 2u; ++inplace) {
                memset(&cfx_t_slot[0], 0, sizeof cfx_t_slot[0]);
                struct cfx_processor *p = cfx_create(effect, &cfx_t_slot[0], sizeof cfx_t_slot[0]);
                CFX_T_CHECK(p != NULL, "%s: create", name);
                if (!p) return;
                if (sc == 1u) CFX_T_CHECK(cfx_prepare(p, 8000u, 512u, chans) != 0, "%s: prepare accepted 8000 Hz", name);
                if (sc >= 2u) {
                    CFX_T_CHECK(cfx_prepare(p, 48000u, 225u, chans) == 0, "%s: prepare at 48 kHz, %u channels", name, chans);
                    /* engaged audio first, so the rejection meets a processor with live state */
                    cfx_set_parameter(p, CFX_P_COLOR, 0.9f);
                    cfx_set_parameter(p, CFX_P_PARAM, 0.9f);
                    cfx_set_parameter(p, CFX_P_FEEDBACK, 0.9f);
                    cfx_t_gen_noise(src[0], N, 0.5f, 71u);
                    cfx_t_gen_noise(src[1], N, 0.5f, 72u);
                    const float *ein[2] = {src[0], chans > 1u ? src[1] : NULL};
                    float *eout[2] = {buf[0], chans > 1u ? buf[1] : NULL};
                    for (unsigned k = 0; k < 40u; ++k) cfx_process(p, ein, eout, N);
                    if (sc == 2u) CFX_T_CHECK(cfx_prepare(p, 192000u, 225u, chans) != 0, "%s: prepare accepted 192000 Hz", name);
                    else CFX_T_CHECK(cfx_prepare(p, 48000u, 225u, 3u) != 0, "%s: prepare accepted 3 channels", name);
                }
                /* ordinary audio with every hostile value, at different frames on the two channels */
                for (unsigned ch = 0; ch < 2u; ++ch) {
                    cfx_t_gen_noise(src[ch], N, 0.5f, 91u + ch + 7u * sc);
                    for (unsigned j = 0; j < nbad; ++j) src[ch][3u + ch + 5u * j] = bad[j];
                    for (unsigned i = 0; i < N; ++i) ref[ch][i] = cfx_t_guard_ref(src[ch][i]);
                }
                const float *in[2];
                float *out[2];
                for (unsigned ch = 0; ch < 2u; ++ch) {
                    int used = ch < chans;
                    if (inplace) memcpy(buf[ch], src[ch], sizeof buf[ch]);
                    else for (unsigned i = 0; i < N; ++i) buf[ch][i] = 1234.5f; /* every frame must be written */
                    in[ch] = used ? (inplace ? buf[ch] : src[ch]) : NULL; /* mono: channel 1 is NULL, so a touch would crash */
                    out[ch] = used ? buf[ch] : NULL;
                }
                cfx_process(p, in, out, N);
                for (unsigned ch = 0; ch < chans; ++ch) {
                    unsigned wrong = 0, first = N;
                    for (unsigned i = 0; i < N; ++i)
                        if (cfx_t_bits(buf[ch][i]) != cfx_t_bits(ref[ch][i])) {
                            if (first == N) first = i;
                            ++wrong;
                        }
                    CFX_T_CHECK(wrong == 0u, "%s: %s, %uch, %s buffers, ch%u: %u of %u samples are not the guarded input (first at frame %u: in %g, out %g, want %g)", name,
                                scen_name[sc], chans, inplace ? "in-place" : "separate", ch, wrong, (unsigned)N, first, first < N ? (double)src[ch][first] : 0.0,
                                first < N ? (double)buf[ch][first] : 0.0, first < N ? (double)ref[ch][first] : 0.0);
                }
            }
        }
}

static void cfx_t_conformance(int effect, const struct cfx_t_opts *o) {
    static const unsigned rates[] = {44100u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r) {
        cfx_t_conformance_rate(effect, rates[r], 2u, o);
        cfx_t_conformance_rate(effect, rates[r], 1u, o);
        cfx_t_conformance_tail_neutral(effect, rates[r], o);
    }
    for (unsigned r = 0; r < 3u; ++r) cfx_t_conformance_hostile(effect, rates[r], o);
    cfx_t_conformance_rate_change(effect, o);
    cfx_t_conformance_edges(effect, o);
    cfx_t_conformance_layout(effect);
    cfx_t_conformance_rejected_hostile(effect);
    cfx_t_conformance_zero_first(effect, o);
    cfx_t_conformance_param_code(effect, o);
}

#endif /* CFX_TEST_H */
