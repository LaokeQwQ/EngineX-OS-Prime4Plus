/* Tests of the shared pitch shifter core (cfx_pitchshift.h) driven directly: pitch accuracy in cents over ratios, rates and
 * frequencies, latency by impulse, level steadiness, spectral purity and aliasing, stereo independence and image, no clicks
 * on ratio sweeps and jumps, extreme inputs. */
#define _POSIX_C_SOURCE 200112L
#include <stddef.h>
#include <string.h>
static size_t cfx_test_mem_bytes;
static size_t cfx_test_mem_max;
static void *cfx_test_memset(void *, int, size_t);
static void *cfx_test_memcpy(void *, const void *, size_t);
static void *cfx_test_memmove(void *, const void *, size_t);
#define memset cfx_test_memset
#define memcpy cfx_test_memcpy
#define memmove cfx_test_memmove
#include "cfx_pitchat_stim.h"
#undef memset
#undef memcpy
#undef memmove
static void cfx_test_mem_count(size_t n) { cfx_test_mem_bytes += n; if (n > cfx_test_mem_max) cfx_test_mem_max = n; }
static void *cfx_test_memset(void *d, int c, size_t n) { cfx_test_mem_count(n); return memset(d, c, n); }
static void *cfx_test_memcpy(void *d, const void *s, size_t n) { cfx_test_mem_count(n); return memcpy(d, s, n); }
static void *cfx_test_memmove(void *d, const void *s, size_t n) { cfx_test_mem_count(n); return memmove(d, s, n); }

static struct cfx_ps g_ps;
#define N_MAX 200000u
static float g_in[2][N_MAX], g_out[2][N_MAX];

/* constant-shift run on stereo input g_in -> g_out */
static void run_const(unsigned rate, float st, unsigned n) {
    cfx_ps_prepare(&g_ps, rate, 2u);
    for (unsigned i = 0; i < n; ++i) cfx_ps_run(&g_ps, g_in[0][i], g_in[1][i], st, &g_out[0][i], &g_out[1][i]);
}

static void test_accuracy(void) {
    static const unsigned rates[] = {44100u, 48000u, 96000u};
    static const double freqs[] = {55.0, 65.4, 110.0, 440.0, 1000.0};
    static const double sts[] = {-12.0, -7.0, -3.0, -1.0, 1.0, 3.0, 7.0, 12.0};
    double worst = 0.0;
    unsigned cases = 0;
    for (unsigned ri = 0; ri < 3u; ++ri) {
        unsigned rate = rates[ri], n = rate * 3u / 2u;
    for (unsigned fi = 0; fi < 5u; ++fi) {
            cfx_t_gen_sine(g_in[0], n, freqs[fi], rate, 0.5f);
            memcpy(g_in[1], g_in[0], (size_t)n * sizeof(float));
            for (unsigned si = 0; si < 8u; ++si) {
                run_const(rate, (float)sts[si], n);
                double want = freqs[fi] * pow(2.0, sts[si] / 12.0);
                double got = cfx_pas_freq(g_out[0], rate / 2u, n, rate, 0.2);
                double ce = got > 0.0 ? cfx_pas_cents(got, want) : 999.0;
                if (fabs(ce) > worst) worst = fabs(ce);
                ++cases;
                const double limit = 12.0;
                CFX_T_CHECK(fabs(ce) < limit, "pitch %u Hz sine %.1f Hz st %+.1f: %.2f Hz, want %.2f Hz (%+.2f cents, limit %.1f)", rate, freqs[fi], sts[si], got, want, ce, limit);
            }
        }
    }
    printf("pitch accuracy: %u cases (3 rates x 5 freqs x 8 shifts), worst %.3f cents\n", cases, worst);
    /* The 41.2 Hz +/-1 st case is the documented exception: its half-period is 12.1 ms,
     * longer than the 10 ms search, so the nearest stable alignment is the unshifted tone. */
    {
        unsigned rate = 48000u, n = rate * 3u / 2u;
        static const double lf[] = {82.4, 65.4, 55.0, 41.2};
        static const double lst[] = {-12.0, -5.0, -1.0, 1.0, 5.0, 12.0};
        for (unsigned fi = 0; fi < 4u; ++fi) {
            cfx_t_gen_sine(g_in[0], n, lf[fi], rate, 0.5f);
            memcpy(g_in[1], g_in[0], (size_t)n * sizeof(float));
            printf("bass %.1f Hz (period %.1f ms), cents error at st", lf[fi], 1000.0 / lf[fi]);
            for (unsigned si = 0; si < 6u; ++si) {
                run_const(rate, (float)lst[si], n);
                double got = cfx_pas_freq(g_out[0], rate / 2u, n, rate, 0.2);
                const double ce = got > 0.0 ? cfx_pas_cents(got, lf[fi] * pow(2.0, lst[si] / 12.0)) : 999.0;
                const double limit = lf[fi] == 41.2 && fabs(lst[si]) == 1.0 ? 105.0 : 12.0;
                printf(" %+.0f: %+.1f", lst[si], ce);
                CFX_T_CHECK(fabs(ce) < limit, "bass %.1f Hz st %+.0f: %.1f cents (limit %.1f)", lf[fi], lst[si], ce, limit);
            }
            printf("\n");
        }
    }
}

static void test_latency_impulse(void) {
    static const unsigned rates[] = {44100u, 48000u, 88200u, 96000u};
    for (unsigned ri = 0; ri < 4u; ++ri) {
        unsigned rate = rates[ri], n = 8000u;
        cfx_t_gen_impulse(g_in[0], n, 1000u, 1.0f);
        memset(g_in[1], 0, (size_t)n * sizeof(float));
        run_const(rate, 0.0f, n);
        unsigned lat = cfx_ps_latency(&g_ps);
        unsigned at = cfx_t_first_over(g_out[0], n, 0.5f);
        CFX_T_CHECK(at == 1000u + lat && g_out[0][at] == 1.0f, "impulse at %u Hz arrives at %u, reported latency %u", rate, at - 1000u, lat);
        float other = 0.0f;
        for (unsigned i = 0; i < n; ++i)
            if (i != at && fabsf(g_out[0][i]) > other) other = fabsf(g_out[0][i]);
        CFX_T_CHECK(other == 0.0f, "neutral impulse leaves %.3g elsewhere", (double)other);
        printf("latency %u Hz: %u samples = %.3f ms\n", rate, lat, 1000.0 * lat / rate);
        CFX_T_CHECK(1000.0 * lat / rate <= 25.0, "latency %.2f ms over the 25 ms target", 1000.0 * lat / rate);
    }
}

static void test_memory_budget(void) {
    cfx_ps_prepare(&g_ps, 48000u, 2u);
    cfx_test_mem_bytes = 0u;
    cfx_test_mem_max = 0u;
    cfx_ps_reset(&g_ps);
    CFX_T_CHECK(cfx_test_mem_bytes >= 65536u && cfx_test_mem_max <= 65536u, "pitch reset memory work %zu bytes, largest call %zu", cfx_test_mem_bytes, cfx_test_mem_max);
    cfx_test_mem_bytes = 0u;
    cfx_test_mem_max = 0u;
    float ol, orr;
    cfx_ps_run(&g_ps, 0.1f, -0.1f, 12.0f, &ol, &orr);
    CFX_T_CHECK(cfx_test_mem_bytes <= 65536u, "pitch process memory work %zu bytes exceeds 64 KiB", cfx_test_mem_bytes);
}

static void test_level(void) {
    unsigned rate = 48000u, n = rate * 3u;
    cfx_t_gen_sine(g_in[0], n, 440.0, rate, 0.5f);
    memcpy(g_in[1], g_in[0], (size_t)n * sizeof(float));
    static const double sts[] = {-12.0, -5.0, -0.5, 0.5, 2.0, 7.0, 12.0};
    for (unsigned si = 0; si < 7u; ++si) {
        run_const(rate, (float)sts[si], n);
        double sp50 = cfx_pas_level_spread_db(g_out[0], rate, n, rate / 20u);   /* 50 ms rms windows */
        double sp10 = cfx_pas_level_spread_db(g_out[0], rate, n, rate / 100u);  /* 10 ms rms windows */
        double rms = cfx_pas_rms(g_out[0], rate, n), rin = cfx_pas_rms(g_in[0], rate, n);
        printf("level 440 Hz st %+5.1f: 50 ms spread %.2f dB, 10 ms spread %.2f dB, gain %+.2f dB\n", sts[si], sp50, sp10, 20.0 * log10(rms / rin));
        CFX_T_CHECK(sp50 < 0.6, "level spread over 50 ms windows %.2f dB at st %+.1f", sp50, sts[si]);
        CFX_T_CHECK(fabs(20.0 * log10(rms / rin)) < 1.0, "gain %.2f dB at st %+.1f", 20.0 * log10(rms / rin), sts[si]);
    }
}

/* radix-2 FFT magnitude spectrum power of a Hann-windowed block */
static void fft(double *re, double *im, unsigned n) {
    for (unsigned i = 1, j = 0; i < n; ++i) {
        unsigned bit = n >> 1;
        for (; j & bit; bit >>= 1) j ^= bit;
        j ^= bit;
        if (i < j) { double t = re[i]; re[i] = re[j]; re[j] = t; t = im[i]; im[i] = im[j]; im[j] = t; }
    }
    for (unsigned len = 2; len <= n; len <<= 1) {
        double ang = -2.0 * CFX_PAS_PI / (double)len;
        for (unsigned i = 0; i < n; i += len)
            for (unsigned k = 0; k < len / 2u; ++k) {
                double wr = cos(ang * k), wi = sin(ang * k);
                double ur = re[i + k], ui = im[i + k];
                double vr = re[i + k + len / 2u] * wr - im[i + k + len / 2u] * wi, vi = re[i + k + len / 2u] * wi + im[i + k + len / 2u] * wr;
                re[i + k] = ur + vr; im[i + k] = ui + vi;
                re[i + k + len / 2u] = ur - vr; im[i + k + len / 2u] = ui - vi;
            }
    }
}
/* Share (dB) of the power outside +-guard bins around the strongest peak of a 16384-point Hann block of x starting at a. */
static double spur_db(const float *x, unsigned a, unsigned guard) {
    static double re[16384], im[16384];
    for (unsigned i = 0; i < 16384u; ++i) {
        re[i] = (double)x[a + i] * (0.5 - 0.5 * cos(2.0 * CFX_PAS_PI * i / 16384.0));
        im[i] = 0.0;
    }
    fft(re, im, 16384u);
    unsigned pk = 1;
    double pw[8192];
    double tot = 0.0, in = 0.0;
    for (unsigned k = 1; k < 8192u; ++k) {
        pw[k] = re[k] * re[k] + im[k] * im[k];
        if (pw[k] > pw[pk]) pk = k;
    }
    for (unsigned k = 1; k < 8192u; ++k) {
        tot += pw[k];
        if (k + guard >= pk && k <= pk + guard) in += pw[k];
    }
    return 10.0 * log10((tot - in) / in + 1.0e-30);
}
static void test_purity(void) {
    unsigned rate = 48000u, n = rate * 2u;
    static const double sts[] = {-7.0, -2.0, 3.0, 7.0, 12.0};
    cfx_t_gen_sine(g_in[0], n, 1000.0, rate, 0.5f);
    memcpy(g_in[1], g_in[0], (size_t)n * sizeof(float));
    for (unsigned si = 0; si < 5u; ++si) {
        run_const(rate, (float)sts[si], n);
        double s = spur_db(g_out[0], rate / 2u, 40u);
        printf("purity 1 kHz sine st %+5.1f: everything outside +-%.0f Hz of the peak is %.1f dB below it\n", sts[si], 40.0 * rate / 16384.0, -s);
        CFX_T_CHECK(s < -30.0, "spurs only %.1f dB down at st %+.1f", -s, sts[si]);
    }
    /* aliasing: a tone above half the output band folds back when the read speeds up; the anti-alias filter removes it */
    static const double alias_hz[2] = {14000.0, 16000.0};
    static const double alias_max[2] = {0.25, 0.05}; /* 14 kHz sits next to the 12 kHz edge at +12 st: -12 dB is all a Butterworth gives there */
    for (unsigned ai = 0; ai < 2u; ++ai) {
        cfx_t_gen_sine(g_in[0], n, alias_hz[ai], rate, 0.5f);
        memcpy(g_in[1], g_in[0], (size_t)n * sizeof(float));
        run_const(rate, 12.0f, n);
        double ratio = cfx_pas_rms(g_out[0], rate, n) / cfx_pas_rms(g_in[0], rate, n);
        printf("aliasing: %.0f Hz sine at +12 st leaves %.1f dB\n", alias_hz[ai], 20.0 * log10(ratio));
        CFX_T_CHECK(ratio < alias_max[ai], "%.0f Hz at +12 st leaves %.1f dB (aliasing)", alias_hz[ai], 20.0 * log10(ratio));
    }
}

static void test_transient(void) {
    /* a single click through the shifter: how much of it comes out, and how long it is smeared (90 % of the energy) */
    unsigned rate = 48000u, n = 12000u;
    static const double sts[] = {-12.0, -5.0, 5.0, 12.0};
    for (unsigned si = 0; si < 4u; ++si) {
        double worst_e = 0.0;
        double smear = 0.0, esum = 0.0;
        for (unsigned pos = 0; pos < 24u; ++pos) {
            cfx_t_gen_impulse(g_in[0], n, 2000u + 37u * pos, 1.0f);
            memcpy(g_in[1], g_in[0], (size_t)n * sizeof(float));
            run_const(rate, (float)sts[si], n);
            double e = 0.0;
            for (unsigned i = 0; i < n; ++i) e += (double)g_out[0][i] * (double)g_out[0][i];
            esum += e;
            if (e > worst_e) worst_e = e;
            /* span of the central 90 % of the energy */
            double acc = 0.0;
            unsigned lo = 0, hi = 0;
            for (unsigned i = 0; i < n; ++i) {
                acc += (double)g_out[0][i] * (double)g_out[0][i];
                if (!lo && acc > 0.05 * e) lo = i;
                if (!hi && acc > 0.95 * e) hi = i;
            }
            smear += (double)(hi - lo) / rate * 1000.0;
        }
        printf("click at st %+5.1f: output energy: mean %.2f, worst %.2f over 24 click positions; 90%% of it within %.1f ms\n", sts[si], esum / 24.0, worst_e, smear / 24.0);
        CFX_T_CHECK(worst_e < 2.2, "click energy %.2f at st %+.0f", worst_e, sts[si]);
    }
}

static void test_stereo(void) {
    unsigned rate = 48000u, n = rate;
    cfx_t_gen_sine(g_in[0], n, 330.0, rate, 0.5f);
    memset(g_in[1], 0, (size_t)n * sizeof(float));
    for (float st = -9.0f; st <= 9.0f; st += 6.0f) {
        run_const(rate, st, n);
        CFX_T_CHECK(cfx_t_maxabs(g_out[1], n) == 0.0f, "left-only input leaks %.3g into the right channel at st %+.0f", (double)cfx_t_maxabs(g_out[1], n), (double)st);
        CFX_T_CHECK(cfx_t_maxabs(g_out[0], n) > 0.1f, "left channel silent at st %+.0f", (double)st);
        run_const(rate, st, n);
        memcpy(g_in[1], g_in[0], (size_t)n * sizeof(float));
        memset(g_in[0], 0, (size_t)n * sizeof(float));
        run_const(rate, st, n);
        CFX_T_CHECK(cfx_t_maxabs(g_out[0], n) == 0.0f, "right-only input leaks into the left channel at st %+.0f", (double)st);
        cfx_t_gen_sine(g_in[0], n, 330.0, rate, 0.5f);
        memset(g_in[1], 0, (size_t)n * sizeof(float));
    }
    /* image: the shared alignment keeps a level difference between the channels exactly */
    uint32_t sd = 5u;
    for (unsigned i = 0; i < n; ++i) g_in[0][i] = 0.3f * cfx_rng_f(&sd) + 0.3f * (float)sin(0.05 * i);
    for (unsigned i = 0; i < n; ++i) g_in[1][i] = 0.5f * g_in[0][i];
    run_const(rate, 4.0f, n);
    float d = 0.0f;
    for (unsigned i = 0; i < n; ++i) d = fmaxf(d, fabsf(g_out[1][i] - 0.5f * g_out[0][i]));
    CFX_T_CHECK(d <= 1.0e-7f, "channel level ratio drifts by %.3g (stereo image not held)", (double)d);
    for (unsigned i = 0; i < n; ++i) g_in[1][i] = g_in[0][i];
    run_const(rate, -5.0f, n);
    CFX_T_CHECK(cfx_t_maxdiff(g_out[0], g_out[1], n) == 0.0f, "identical channels come out different");
}

static void test_clicks(void) {
    unsigned rate = 48000u, n = rate * 3u;
    cfx_t_gen_sine(g_in[0], n, 220.0, rate, 0.5f);
    memcpy(g_in[1], g_in[0], (size_t)n * sizeof(float));
    double unit = 0.5 * 2.0 * CFX_PAS_PI * 220.0 / rate; /* largest step of the dry sine */
    /* st sweeps -12 .. +12 and back over 1 s each */
    cfx_ps_prepare(&g_ps, rate, 2u);
    for (unsigned i = 0; i < n; ++i) {
        double ph = (double)i / rate;
        float st = ph < 1.0 ? (float)(-12.0 + 24.0 * ph) : (ph < 2.0 ? (float)(12.0 - 24.0 * (ph - 1.0)) : 0.0f);
        float o1;
        cfx_ps_run(&g_ps, g_in[0][i], g_in[1][i], st, &g_out[0][i], &o1);
    }
    double ms = cfx_t_maxstep(g_out[0], n);
    printf("sweep: largest step %.4f = %.2fx the dry sine's (%.4f), output peak %.3f\n", ms, ms / unit, unit, (double)cfx_t_maxabs(g_out[0], n));
    CFX_T_CHECK(ms <= 2.0 * unit * 1.1, "sweep step %.4f over %.4f", ms, 2.2 * unit);
    /* jumps of the ratio (no smoothing at all): every few hundred ms a different st */
    static const float jumps[] = {0.0f, 7.0f, -7.0f, 12.0f, -12.0f, 3.0f, -1.0f, 0.0f};
    cfx_ps_prepare(&g_ps, rate, 2u);
    for (unsigned i = 0; i < n; ++i) {
        float st = jumps[(i / (rate / 3u)) & 7u], o1;
        cfx_ps_run(&g_ps, g_in[0][i], g_in[1][i], st, &g_out[0][i], &o1);
    }
    ms = cfx_t_maxstep(g_out[0], n);
    printf("ratio jumps: largest step %.4f = %.2fx the dry sine's\n", ms, ms / unit);
    CFX_T_CHECK(ms <= 3.5 * unit, "jump step %.4f over %.4f", ms, 3.5 * unit);
}

static void test_extremes(void) {
    unsigned rate = 48000u, n = 48000u;
    uint32_t sd = 77u;
    for (unsigned i = 0; i < n; ++i) {
        g_in[0][i] = 0.5f * cfx_rng_f(&sd);
        g_in[1][i] = g_in[0][i];
    }
    g_in[0][100] = (float)NAN;
    g_in[1][200] = INFINITY;
    g_in[0][300] = 1.0e30f;
    g_in[1][400] = -1.0e30f;
    g_in[0][500] = 1.0e-42f;
    static const float sts[] = {12.0f, -12.0f, 1.0e9f, -1.0e9f, (float)NAN, 0.001f};
    for (unsigned k = 0; k < 6u; ++k) {
        run_const(rate, sts[k], n);
        struct cfx_t_stat s0 = cfx_t_stat_of(g_out[0], n), s1 = cfx_t_stat_of(g_out[1], n);
        CFX_T_CHECK(s0.nonfinite + s1.nonfinite == 0u && s0.denormal + s1.denormal == 0u && s0.peak < 4000.0f && s1.peak < 4000.0f,
                    "extreme input, st %g: %u non-finite, %u denormal, peaks %.3g %.3g", (double)sts[k], s0.nonfinite + s1.nonfinite, s0.denormal + s1.denormal,
                    (double)s0.peak, (double)s1.peak);
    }
    printf("extremes: NaN, inf, 1e30, denormal inputs and st up to 1e9 / NaN stay finite and bounded\n");
}

static void test_antialias_response(void) {
    const unsigned rate = 48000u, n = 48000u;
    static const double freqs[2] = {1000.0, 16000.0};
    cfx_ps_prepare(&g_ps, rate, 2u);
    cfx_ps_cut_set(&g_ps, 2.0f);
    for (unsigned fi = 0; fi < 2u; ++fi) {
        double ei = 0.0, eo = 0.0;
        for (unsigned i = 0; i < n; ++i) {
            float x = (float)sin(2.0 * CFX_PAS_PI * freqs[fi] * (double)i / rate);
            float y = cfx_ps_aa(g_ps.bq[0], x);
            if (i >= rate / 2u) { ei += (double)x * x; eo += (double)y * y; }
        }
        double gain = sqrt(eo / (ei + 1.0e-30));
        printf("anti-alias response %.0f Hz at ratio 2: %.6f\n", freqs[fi], gain);
        CFX_T_CHECK(gain >= (fi == 0u ? 0.995 : 0.0) && gain <= (fi == 0u ? 1.005 : 0.01), "anti-alias gain %.6f at %.0f Hz", gain, freqs[fi]);
    }
}

int main(void) {
    test_accuracy();
    test_latency_impulse();
    test_memory_budget();
    test_level();
    test_purity();
    test_transient();
    test_stereo();
    test_clicks();
    test_extremes();
    test_antialias_response();
    return cfx_t_done("test_cfx_pitchshift");
}
