/* src-lab (#464) tests: numerical correctness, chunk boundaries, real-time
 * rules and block budget for the converter in src_lab_rt.h.
 *
 * Native:  make -C tools/src-lab test        (also: make asan, make tsan-free ubsan in Makefile)
 * By hand: gcc -std=c11 -O2 -Wall -Wextra -Werror -Itools/src-lab \
 *            -Wl,--wrap=malloc,--wrap=calloc,--wrap=realloc,--wrap=free,--wrap=posix_memalign \
 *            tools/src-lab/test_src_lab.c tools/src-lab/src_lab.c -lm -o /tmp/test_src_lab
 * armhf:   make -C tools/src-lab test-armhf   (NEON against the scalar loop; under
 *          qemu-user the block-budget check is skipped with --no-timing)
 *
 * The real-time rules are checked twice: src_lab_rt.h is compiled below with
 * the allocation, locking, I/O and waiting APIs poisoned, and at run time the
 * allocator is wrapped so any allocation made while a block is converted
 * fails the test. The block budget is host timing of our own code only, not
 * a deck certification: the least of PASSES identical passes, as in
 * tools/ui-mod/test_rt_budget.c.
 */
#define _POSIX_C_SOURCE 200809L
#include <math.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#if defined(__ARM_NEON) || defined(__ARM_NEON__)
#include <arm_neon.h>
#endif

/* ---- everything that may block or allocate is defined before the poison ---- */

static int failures, checks;
static int rt_section;           /* 1 while an audio-path call runs */
static long rt_allocs;           /* allocator calls seen while rt_section */

void *__real_malloc(size_t);
void *__real_calloc(size_t, size_t);
void *__real_realloc(void *, size_t);
void __real_free(void *);
int __real_posix_memalign(void **, size_t, size_t);
void *__wrap_malloc(size_t n) { rt_allocs += rt_section; return __real_malloc(n); }
void *__wrap_calloc(size_t a, size_t b) { rt_allocs += rt_section; return __real_calloc(a, b); }
void *__wrap_realloc(void *p, size_t n) { rt_allocs += rt_section; return __real_realloc(p, n); }
void __wrap_free(void *p) { rt_allocs += rt_section; __real_free(p); }
int __wrap_posix_memalign(void **p, size_t a, size_t n) { rt_allocs += rt_section; return __real_posix_memalign(p, a, n); }

static void check_at(int ok, const char *file, int line, const char *what, const char *ctx)
{
    checks++;
    if (!ok) {
        failures++;
        fprintf(stderr, "%s:%d: FAIL %s [%s]\n", file, line, what, ctx);
    }
}
#define CHECK(cond, ctx) check_at(!!(cond), __FILE__, __LINE__, #cond, (ctx))

static void say(const char *fmt, ...)
{
    va_list ap;
    va_start(ap, fmt);
    vprintf(fmt, ap);
    va_end(ap);
}

static float *falloc(size_t n) { float *p = calloc(n, sizeof *p); if (!p) abort(); return p; }
static void release(void *p) { free(p); }

static uint64_t now_ns(void)
{
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint64_t)t.tv_sec * 1000000000u + (uint64_t)t.tv_nsec;
}

static void fmt_ctx(char *buf, size_t n, const char *name, unsigned in, unsigned out)
{
    snprintf(buf, n, "%s %u->%u", name, in, out);
}

/* ---- the audio path, compiled with the blocking APIs banned ---- */
#pragma GCC poison malloc calloc realloc free aligned_alloc posix_memalign
#pragma GCC poison pthread_mutex_lock pthread_mutex_trylock pthread_rwlock_rdlock pthread_rwlock_wrlock
#pragma GCC poison pthread_cond_wait pthread_cond_timedwait pthread_join sem_wait sem_timedwait
#pragma GCC poison open openat fopen read write close fprintf printf syscall ioctl
#pragma GCC poison mmap munmap poll select sleep usleep nanosleep clock_nanosleep clock_gettime
#include "src_lab.h"

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

static const unsigned rates[4] = {44100, 48000, 88200, 96000};

struct preset {
    const char *name;
    enum srcl_kind kind;
    unsigned taps;
};
static const struct preset presets[] = {
    {"cubic", SRCL_CUBIC, 0},
    {"sinc32", SRCL_SINC, 32},
    {"sinc64", SRCL_SINC, 64},
    {"sinc128", SRCL_SINC, 128},
    {"minphase64", SRCL_SINC_MINPHASE, 64},
};
enum { NPRESET = sizeof presets / sizeof presets[0] };

static int make(struct srcl *s, const struct preset *p, unsigned in, unsigned out, int scalar)
{
    struct srcl_config c = {in, out, p->kind, p->taps, 0, 0, 0, scalar};
    return srcl_init(s, &c);
}

static uint32_t rng = 0x12345678u;
static uint32_t xr(void) { rng ^= rng << 13; rng ^= rng >> 17; rng ^= rng << 5; return rng; }
static float noise(void) { return (float)((double)xr() / 4294967296.0 * 2.0 - 1.0); }

/* Convert in one call with a buffer that always fits. */
static size_t run_all(struct srcl *s, const float *in, size_t n, float *out)
{
    size_t used = 0;
    rt_section = 1;
    size_t o = srcl_process(s, in, n, out, srcl_out_frames_max(s, n), &used);
    rt_section = 0;
    CHECK(used == n, "run_all consumed everything");
    return o;
}

/* Expected output count after n input frames: outputs k with floor(kM/L) <= n-1,
 * that is k < nL/M. */
static size_t expected_out(const struct srcl *s, size_t n)
{
    return (size_t)(((uint64_t)n * s->L + s->M - 1) / s->M);
}

/* First frame of the lobe that holds the peak: walk back while the sign holds. */
static size_t lobe_start(const float *x, size_t peak)
{
    size_t k = peak;
    while (k > 0 && (x[2 * (k - 1)] > 0) == (x[2 * peak] > 0) && x[2 * (k - 1)] != 0.0f)
        k--;
    return k;
}

/* Least-squares amplitude of a sinusoid at f (Hz) in x (one channel of
 * interleaved stereo), over frames [a, b). Returns linear amplitude. */
static double tone_amp(const float *x, size_t a, size_t b, double f, double fs)
{
    double ss = 0, sc = 0, cc = 0, xs = 0, xc = 0;
    for (size_t i = a; i < b; i++) {
        double w = 2.0 * M_PI * f * (double)i / fs, sn = sin(w), cs = cos(w);
        ss += sn * sn; cc += cs * cs; sc += sn * cs;
        xs += x[2 * i] * sn; xc += x[2 * i] * cs;
    }
    double det = ss * cc - sc * sc, A = (xs * cc - xc * sc) / det, B = (xc * ss - xs * sc) / det;
    return sqrt(A * A + B * B);
}

static void test_config(void)
{
    struct srcl_config c = {44100, 48000, SRCL_SINC, 0, 0, 0, 0, 0};
    CHECK(srcl_config_normalise(&c) == 0 && c.taps == 32 && c.cutoff == 0.97 && c.kaiser_beta == 9.0, "defaults");
    struct srcl_config bad1 = {44100, 32000, SRCL_SINC, 32, 0, 0, 0, 0};
    struct srcl_config bad2 = {44100, 48000, SRCL_SINC, 30, 0, 0, 0, 0};
    struct srcl_config bad3 = {44100, 48000, SRCL_SINC, 32, 1.5, 0, 0, 0};
    struct srcl_config bad4 = {44100, 48000, (enum srcl_kind)7, 32, 0, 0, 0, 0};
    CHECK(srcl_config_normalise(&bad1) < 0, "unsupported rate");
    CHECK(srcl_config_normalise(&bad2) < 0, "taps not a multiple of 4");
    CHECK(srcl_config_normalise(&bad3) < 0, "cutoff above Nyquist");
    CHECK(srcl_config_normalise(&bad4) < 0, "unknown kind");
    struct srcl s;
    CHECK(srcl_init(&s, &bad1) < 0, "init refuses a bad config");
}

/* Output count, chunk boundaries, reset, DC gain, against the defining sum. */
static void test_streaming(void)
{
    const size_t n = 9000;
    float *in = falloc(2 * n), *ref = falloc(2 * 3 * n), *got = falloc(2 * 3 * n);
    for (size_t i = 0; i < 2 * n; i++)
        in[i] = 0.7f * noise();
    char ctx[64];
    for (unsigned pi = 0; pi < NPRESET; pi++)
        for (unsigned a = 0; a < 4; a++)
            for (unsigned b = 0; b < 4; b++) {
                const struct preset *p = &presets[pi];
                fmt_ctx(ctx, sizeof ctx, p->name, rates[a], rates[b]);
                struct srcl s;
                if (make(&s, p, rates[a], rates[b], 1)) {
                    CHECK(0, ctx);
                    continue;
                }
                size_t nref = run_all(&s, in, n, ref);
                CHECK(nref == expected_out(&s, n), ctx);

                /* Defining sum, in double, straight from the table. */
                double maxerr = 0.0;
                for (size_t k = 0; k < nref; k++) {
                    uint64_t m = (uint64_t)k * s.M;
                    size_t nn = (size_t)(m / s.L), ph = (size_t)(m % s.L);
                    for (int ch = 0; ch < 2; ch++) {
                        double y = 0.0;
                        for (unsigned j = 0; j < s.N; j++) {
                            long idx = (long)nn - (long)(s.N - 1 - j);
                            if (idx >= 0)
                                y += (double)s.coef[ph * s.N + j] * in[2 * idx + ch];
                        }
                        double e = fabs(y - ref[2 * k + ch]);
                        if (e > maxerr)
                            maxerr = e;
                    }
                }
                CHECK(maxerr < 2e-6, ctx);

                /* Random chunks and output capacities: identical bits. */
                for (int trial = 0; trial < 3; trial++) {
                    s.hist[0][0] = 0.75f;
                    srcl_reset(&s);
                    CHECK(s.hist[0][0] == 0.75f, "seek must not clear history storage");
                    size_t i = 0, o = 0;
                    while (i < n) {
                        size_t take = xr() % 700;            /* 0 is a legal chunk */
                        if (take > n - i)
                            take = n - i;
                        size_t cap = srcl_out_frames_max(&s, take);
                        if (trial == 2 && cap)
                            cap = s.max_out_per_in + xr() % cap; /* sometimes too small */
                        size_t used = 0;
                        rt_section = 1;
                        o += srcl_process(&s, in + 2 * i, take, got + 2 * o, cap, &used);
                        rt_section = 0;
                        CHECK(used <= take, ctx);
                        i += used;
                    }
                    CHECK(o == nref, ctx);
                    CHECK(memcmp(got, ref, nref * 2 * sizeof(float)) == 0, ctx);
                }

                /* An output buffer smaller than one input frame's worth takes nothing. */
                size_t used = 99;
                if (s.max_out_per_in > 1) {
                    CHECK(srcl_process(&s, in, 1, got, s.max_out_per_in - 1, &used) == 0 && used == 0, ctx);
                }
                CHECK(srcl_process(&s, in, 0, got, 64, &used) == 0 && used == 0, ctx);

                /* DC: a constant comes out constant once the filter has filled. */
                srcl_reset(&s);
                float *dc = falloc(2 * 4000), *dco = falloc(2 * 4000 * 3);
                for (size_t i = 0; i < 2 * 4000; i++)
                    dc[i] = 0.5f;
                size_t nd = run_all(&s, dc, 4000, dco);
                double worst = 0;
                for (size_t k = nd / 2; k < nd; k++)
                    for (int ch = 0; ch < 2; ch++)
                        if (fabs(dco[2 * k + ch] - 0.5) > worst)
                            worst = fabs(dco[2 * k + ch] - 0.5);
                CHECK(worst < 2e-6, ctx);
                release(dc);
                release(dco);
                srcl_free(&s);
            }
    release(in);
    release(ref);
    release(got);
}

/* Passband level, stopband / image rejection and the cubic's shape. */
static void test_frequency(void)
{
    const size_t n = 48000;
    float *in = falloc(2 * n), *out = falloc(2 * 3 * n);
    struct srcl s;
    char ctx[96];

    /* 1 kHz is flat for every method and every pair (cubic: within 0.05 dB). */
    for (unsigned pi = 0; pi < NPRESET; pi++)
        for (unsigned a = 0; a < 4; a++)
            for (unsigned b = 0; b < 4; b++) {
                if (make(&s, &presets[pi], rates[a], rates[b], 1))
                    continue;
                for (size_t i = 0; i < n; i++)
                    in[2 * i] = in[2 * i + 1] = (float)(0.5 * sin(2 * M_PI * 1000.0 * i / rates[a]));
                size_t no = run_all(&s, in, n, out);
                double amp = tone_amp(out, no / 4, no - 256, 1000.0, rates[b]) / 0.5;
                fmt_ctx(ctx, sizeof ctx, presets[pi].name, rates[a], rates[b]);
                double tol = presets[pi].kind == SRCL_CUBIC ? 0.05 : 0.002;
                CHECK(fabs(20 * log10(amp)) < tol, ctx);
                srcl_free(&s);
            }

    /* Downsampling 96 -> 48: a 30 kHz tone must not alias to 18 kHz. */
    for (unsigned pi = 1; pi < NPRESET; pi++) {
        make(&s, &presets[pi], 96000, 48000, 1);
        for (size_t i = 0; i < n; i++)
            in[2 * i] = in[2 * i + 1] = (float)(0.5 * sin(2 * M_PI * 30000.0 * i / 96000));
        size_t no = run_all(&s, in, n, out);
        double alias = 20 * log10(tone_amp(out, no / 4, no - 256, 18000.0, 48000) / 0.5);
        fmt_ctx(ctx, sizeof ctx, presets[pi].name, 96000, 48000);
        CHECK(alias < -80.0, ctx);
        srcl_free(&s);
    }
    /* The cubic has no anti-alias filter: the same alias is plainly audible.
     * This pins the model of the stock 5.3.0 method, not a goal. */
    make(&s, &presets[0], 96000, 48000, 1);
    {
        size_t no = run_all(&s, in, n, out);
        double alias = 20 * log10(tone_amp(out, no / 4, no - 256, 18000.0, 48000) / 0.5);
        CHECK(alias > -40.0, "cubic aliases 30 kHz");
        say("  cubic 96->48: 30 kHz aliases to 18 kHz at %.1f dB (sinc presets: below -80 dB)\n", alias);
    }
    srcl_free(&s);

    /* Upsampling 44.1 -> 96: the image of 10 kHz at 34.1 kHz is removed. */
    for (unsigned pi = 1; pi < NPRESET; pi++) {
        make(&s, &presets[pi], 44100, 96000, 1);
        for (size_t i = 0; i < n; i++)
            in[2 * i] = in[2 * i + 1] = (float)(0.5 * sin(2 * M_PI * 10000.0 * i / 44100));
        size_t no = run_all(&s, in, n, out);
        double image = 20 * log10(tone_amp(out, no / 4, no - 256, 34100.0, 96000) / 0.5);
        fmt_ctx(ctx, sizeof ctx, presets[pi].name, 44100, 96000);
        CHECK(image < -80.0, ctx);
        srcl_free(&s);
    }

    /* Catmull-Rom: passes through every input sample and reproduces straight
     * lines and parabolas exactly (44.1 -> 88.2, L = 2). */
    make(&s, &presets[0], 44100, 88200, 1);
    for (size_t i = 0; i < 2000; i++) {
        double x = (double)i / 2000.0;
        in[2 * i] = (float)x;
        in[2 * i + 1] = (float)(x * x);
    }
    size_t no = run_all(&s, in, 2000, out);
    double e_lin = 0, e_quad = 0, e_knot = 0;
    for (size_t k = 8; k < no; k++) {
        double t = (double)k / 2.0 - 2.0; /* constant delay of 2 input frames */
        double x = t / 2000.0;
        if (fabs(out[2 * k] - x) > e_lin) e_lin = fabs(out[2 * k] - x);
        if (fabs(out[2 * k + 1] - x * x) > e_quad) e_quad = fabs(out[2 * k + 1] - x * x);
        if (k % 2 == 0 && fabs(out[2 * k] - in[2 * (k / 2 - 2)]) > e_knot)
            e_knot = fabs(out[2 * k] - in[2 * (k / 2 - 2)]);
    }
    CHECK(e_lin < 1e-6, "cubic reproduces a line");
    CHECK(e_quad < 1e-6, "cubic reproduces a parabola");
    CHECK(e_knot == 0.0, "cubic passes through the samples");
    srcl_free(&s);
    release(in);
    release(out);
}

/* Latency, minimum phase and gain. */
static void test_phase_and_gain(void)
{
    const size_t n = 6000;
    float *in = falloc(2 * n), *lin = falloc(2 * 3 * n), *mph = falloc(2 * 3 * n);
    struct srcl sl, sm;
    char ctx[64];
    for (unsigned a = 0; a < 4; a++)
        for (unsigned b = 0; b < 4; b++) {
            if (a == b)
                continue;
            fmt_ctx(ctx, sizeof ctx, "sinc64 vs minphase64", rates[a], rates[b]);
            make(&sl, &presets[2], rates[a], rates[b], 1);
            make(&sm, &presets[4], rates[a], rates[b], 1);
            memset(in, 0, 2 * n * sizeof *in);
            in[2 * 1000] = in[2 * 1000 + 1] = 1.0f;
            size_t nl = run_all(&sl, in, n, lin), nm = run_all(&sm, in, n, mph);
            CHECK(nl == nm, ctx);
            size_t pl = 0, pm = 0;
            for (size_t k = 0; k < nl; k++) {
                if (fabs(lin[2 * k]) > fabs(lin[2 * pl])) pl = k;
                if (fabs(mph[2 * k]) > fabs(mph[2 * pm])) pm = k;
            }
            /* The linear-phase peak sits at the reported latency (one output frame). */
            double expect = (1000.0 + sl.latency_in_frames) * rates[b] / rates[a];
            CHECK(fabs((double)pl - expect) <= 1.0, ctx);
            CHECK(sm.latency_in_frames < sl.latency_in_frames / 3.0, ctx);
            /* Pre-ringing: energy before the main lobe, as a share of the total. */
            size_t ll = lobe_start(lin, pl), lm = lobe_start(mph, pm);
            double el = 0, tl = 0, em = 0, tm = 0;
            for (size_t k = 0; k < nl; k++) {
                double a2 = (double)lin[2 * k] * lin[2 * k], b2 = (double)mph[2 * k] * mph[2 * k];
                tl += a2; tm += b2;
                if (k < ll) el += a2;
                if (k < lm) em += b2;
            }
            CHECK(el / tl > 1e-4, ctx);           /* the linear-phase filter does pre-ring */
            CHECK(em / tm < el / tl / 100.0, ctx); /* the minimum-phase one barely does */
            srcl_free(&sl);
            srcl_free(&sm);
        }

    /* Same magnitude: tones at 1, 10 and 18 kHz match within 0.02 dB. */
    make(&sl, &presets[2], 44100, 48000, 1);
    make(&sm, &presets[4], 44100, 48000, 1);
    const double tones[3] = {1000.0, 10000.0, 18000.0};
    for (int t = 0; t < 3; t++) {
        srcl_reset(&sl);
        srcl_reset(&sm);
        for (size_t i = 0; i < n; i++)
            in[2 * i] = in[2 * i + 1] = (float)(0.5 * sin(2 * M_PI * tones[t] * i / 44100));
        size_t nl = run_all(&sl, in, n, lin), nm = run_all(&sm, in, n, mph);
        double al = tone_amp(lin, nl / 4, nl - 256, tones[t], 48000);
        double am = tone_amp(mph, nm / 4, nm - 256, tones[t], 48000);
        CHECK(fabs(20 * log10(am / al)) < 0.02, "minphase magnitude matches linear");
    }
    srcl_free(&sl);
    srcl_free(&sm);

    /* A -6 dB pad is applied exactly. */
    struct srcl_config c = {44100, 96000, SRCL_SINC, 64, 0, 0, -6.0, 1};
    srcl_init(&sl, &c);
    for (size_t i = 0; i < n; i++)
        in[2 * i] = in[2 * i + 1] = (float)(0.5 * sin(2 * M_PI * 1000.0 * i / 44100));
    size_t no = run_all(&sl, in, n, lin);
    CHECK(fabs(20 * log10(tone_amp(lin, no / 4, no - 256, 1000.0, 96000) / 0.5) + 6.0) < 0.002, "gain pad");
    srcl_free(&sl);
    release(in);
    release(lin);
    release(mph);
}

/* NEON and the portable loop agree (summation order differs: not bit-exact). */
static void test_neon(void)
{
#if SRCL_HAVE_NEON
    const size_t n = 5000;
    float *in = falloc(2 * n), *a = falloc(2 * 3 * n), *b = falloc(2 * 3 * n);
    for (size_t i = 0; i < 2 * n; i++)
        in[i] = 0.9f * noise();
    char ctx[64];
    for (unsigned pi = 0; pi < NPRESET; pi++)
        for (unsigned x = 0; x < 4; x++)
            for (unsigned y = 0; y < 4; y++) {
                struct srcl sv, ss;
                make(&sv, &presets[pi], rates[x], rates[y], 0);
                make(&ss, &presets[pi], rates[x], rates[y], 1);
                fmt_ctx(ctx, sizeof ctx, presets[pi].name, rates[x], rates[y]);
                CHECK(sv.use_neon && !ss.use_neon, ctx);
                size_t na = run_all(&sv, in, n, a), nb = run_all(&ss, in, n, b);
                CHECK(na == nb, ctx);
                double e = 0;
                for (size_t k = 0; k < 2 * na; k++)
                    if (fabs(a[k] - b[k]) > e)
                        e = fabs(a[k] - b[k]);
                CHECK(e < 2e-6, ctx);
                srcl_free(&sv);
                srcl_free(&ss);
            }
    release(in);
    release(a);
    release(b);
    say("  NEON path checked against the portable loop (%d presets x 16 pairs)\n", (int)NPRESET);
#else
    say("  no NEON on this target: portable loop only\n");
#endif
}

/* Block budget: the Gen-1 player block is 225 frames at 96 kHz (2.34 ms). The
 * converter for one stereo stream must use a small part of it; the limit
 * here (20 %) is a host check of our own loop, not a deck measurement. */
enum { PASSES = 3, BLOCKS = 400 };
static void test_budget(int timing)
{
    static float in[2 * 512], out[2 * 1200];
    static uint64_t best[BLOCKS];
    for (size_t i = 0; i < 2 * 512; i++)
        in[i] = 0.5f * noise();
    for (unsigned pi = 0; pi < NPRESET; pi++)
        for (unsigned a = 0; a < 4; a++) {
            unsigned in_rate = rates[a], out_rate = 96000;
            struct srcl s;
            make(&s, &presets[pi], in_rate, out_rate, 0);
            /* Input frames per block so the output is about 225 frames. */
            size_t frames = (size_t)(225.0 * in_rate / out_rate + 0.5);
            for (int b = 0; b < BLOCKS; b++)
                best[b] = UINT64_MAX;
            uint64_t maximum = 0;
            unsigned misses = 0;
            double budget_ns = 225.0 / 96000.0 * 1e9;
            for (int pass = 0; pass < PASSES; pass++) {
                for (int b = 0; b < BLOCKS; b++) {
                    rt_section = 1;
                    uint64_t t0 = now_ns();
                    if (!b) srcl_reset(&s);
                    size_t used = 0;
                    srcl_process(&s, in, frames, out, srcl_out_frames_max(&s, frames), &used);
                    uint64_t dt = now_ns() - t0;
                    rt_section = 0;
                    if (dt > maximum) maximum = dt;
                    if (dt > budget_ns) misses++;
                    if (dt < best[b])
                        best[b] = dt;
                }
            }
            uint64_t worst = 0;
            for (int b = 0; b < BLOCKS; b++)
                if (best[b] > worst)
                    worst = best[b];
            char ctx[64];
            fmt_ctx(ctx, sizeof ctx, presets[pi].name, in_rate, out_rate);
            say("  budget %-28s max %.1f us misses=%u cost %7.1f us (%5.2f %% of 2.34 ms)\n", ctx, maximum / 1000.0, misses,
                   worst / 1000.0, 100.0 * worst / budget_ns);
            if (timing)
                CHECK(worst < 0.20 * budget_ns, ctx);
            srcl_free(&s);
        }
}

static void test_rt_allocs(void)
{
    CHECK(rt_allocs == 0, "no allocator call on the audio path");
}

int main(int argc, char **argv)
{
    int timing = !(argc > 1 && strcmp(argv[1], "--no-timing") == 0);
    test_config();
    test_streaming();
    test_frequency();
    test_phase_and_gain();
    test_neon();
    test_budget(timing);
    test_rt_allocs();
    say("src-lab tests: %d checks, %d failures%s\n", checks, failures,
           timing ? "" : " (block budget not enforced)");
    return failures ? 1 : 0;
}
