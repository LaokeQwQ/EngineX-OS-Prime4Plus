/* Unit tests of the harness libraries: deterministic double math, WAV reader/writer, generators, the music signal.
 * Build and run with harness/run_harness_tests.sh (host tool: libm and stdio are fine here). */
#define _POSIX_C_SOURCE 200809L
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#include "cfx_gen.h"
#include "cfx_hfx.h"
#include "cfx_wav.h"

static unsigned checks, failures;
#define CHECK(cond, ...) do { ++checks; if (!(cond)) { ++failures; printf("FAIL %s:%d: ", __FILE__, __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

static void test_hmath(void) {
    double worst_sin = 0, worst_exp = 0, worst_log = 0;
    for (int i = -2000; i <= 2000; ++i) {
        double t = (double)i * 0.00137;
        double e = fabs(cfx_h_sin_turns(t) - sin(6.283185307179586 * t));
        if (e > worst_sin) worst_sin = e;
    }
    for (int i = -300; i <= 300; ++i) {
        double x = (double)i * 0.0771, a = cfx_h_exp(x), b = exp(x);
        double e = fabs(a - b) / b;
        if (e > worst_exp) worst_exp = e;
    }
    for (int i = 1; i <= 2000; ++i) {
        double x = (double)i * 0.37, e = fabs(cfx_h_log(x) - log(x));
        if (e > worst_log) worst_log = e;
    }
    CHECK(worst_sin < 2e-9, "sin_turns error %g", worst_sin); /* the 2 pi t product limits large arguments, not the series */
    CHECK(worst_exp < 1e-13, "exp relative error %g", worst_exp);
    CHECK(worst_log < 1e-13, "log error %g", worst_log);
    CHECK(cfx_h_floor(-0.5) == -1.0 && cfx_h_floor(2.0) == 2.0 && cfx_h_floor(2.9) == 2.0, "floor");
}

static void test_wav(void) {
    char path[] = "/tmp/cfx-harness-wav-XXXXXX";
    int fd = mkstemp(path);
    CHECK(fd >= 0, "mkstemp");
    close(fd);
    enum { N = 1000 };
    static float a[N], b[N];
    for (int i = 0; i < N; ++i) { a[i] = 0.9f * (float)sin(i * 0.05); b[i] = -0.5f * (float)cos(i * 0.031); }
    const float *pl[2] = {a, b};
    int fmts[3] = {CFX_WAV_PCM16, CFX_WAV_PCM24, CFX_WAV_F32};
    double tol[3] = {1.0 / 32768.0, 1.0 / 8388608.0, 0.0};
    for (int k = 0; k < 3; ++k) {
        char err[200];
        struct cfx_wav w;
        CHECK(cfx_wav_write(path, 44100, 2, N, pl, fmts[k]) == 0, "write fmt %d", k);
        CHECK(cfx_wav_read(path, &w, err, sizeof err) == 0, "read fmt %d: %s", k, err);
        CHECK(w.rate == 44100 && w.channels == 2 && w.frames == N, "header fmt %d", k);
        double worst = 0;
        for (int i = 0; i < N && w.frames == N; ++i) worst = fmax(worst, fmax(fabs(w.ch[0][i] - a[i]), fabs(w.ch[1][i] - b[i])));
        CHECK(worst <= tol[k] * 0.51 + (k == 2 ? 0.0 : 1e-9), "fmt %d round-trip error %g", k, worst);
        cfx_wav_free(&w);
    }
    /* clipping and NaN */
    float c[3] = {2.0f, -2.0f, (float)NAN};
    const float *pc[1] = {c};
    struct cfx_wav w;
    char err[200];
    CHECK(cfx_wav_write(path, 8000, 1, 3, pc, CFX_WAV_PCM16) == 0, "write clip");
    CHECK(cfx_wav_read(path, &w, err, sizeof err) == 0 && w.ch[0][0] > 0.999f && w.ch[0][1] <= -1.0f && w.ch[0][2] == 0.0f, "clip/NaN handling");
    cfx_wav_free(&w);
    /* hand-made WAVE_FORMAT_EXTENSIBLE, 24-bit stereo, a LIST chunk of odd size before data, data size field too large */
    {
        unsigned char f[200];
        memset(f, 0, sizeof f);
        size_t o = 0;
        memcpy(f, "RIFF\0\0\0\0WAVE", 12); o = 12;
        memcpy(f + o, "LIST", 4); cfx_wav_put32(f + o + 4, 3); memcpy(f + o + 8, "abc", 3); o += 8 + 3 + 1;
        memcpy(f + o, "fmt ", 4); cfx_wav_put32(f + o + 4, 40);
        cfx_wav_put16(f + o + 8, 0xFFFE); cfx_wav_put16(f + o + 10, 2); cfx_wav_put32(f + o + 12, 96000); cfx_wav_put32(f + o + 16, 96000 * 6);
        cfx_wav_put16(f + o + 20, 6); cfx_wav_put16(f + o + 22, 24); cfx_wav_put16(f + o + 24, 22); cfx_wav_put16(f + o + 26, 24);
        cfx_wav_put32(f + o + 28, 3); cfx_wav_put16(f + o + 32, 1); /* sub-format PCM */
        o += 8 + 40;
        memcpy(f + o, "data", 4); cfx_wav_put32(f + o + 4, 0x7fffffffu); o += 8;
        /* two frames: L = +0.5, R = -0.5 ; L = 0, R = -1 */
        unsigned char fr[12] = {0x00, 0x00, 0x40, 0x00, 0x00, 0xC0, 0, 0, 0, 0x00, 0x00, 0x80};
        memcpy(f + o, fr, 12); o += 12;
        FILE *fp = fopen(path, "wb");
        fwrite(f, 1, o, fp);
        fclose(fp);
        CHECK(cfx_wav_read(path, &w, err, sizeof err) == 0, "extensible read: %s", err);
        CHECK(w.rate == 96000 && w.channels == 2 && w.frames == 2 && w.bits == 24, "extensible header %u %u %zu %u", w.rate, w.channels, w.frames, w.bits);
        CHECK(w.frames == 2 && w.ch[0][0] == 0.5f && w.ch[1][0] == -0.5f && w.ch[0][1] == 0.0f && w.ch[1][1] == -1.0f, "extensible samples");
        cfx_wav_free(&w);
    }
    CHECK(cfx_wav_read("/nonexistent/x.wav", &w, err, sizeof err) != 0, "missing file must fail");
    unlink(path);
}

static void test_gen(void) {
    enum { N = 48000 };
    static float x[2][N];
    float *o[2] = {x[0], x[1]};
    char err[100];
    CHECK(cfx_gen_make("impulse:0.25", o, 2, N, 48000, 1, err, sizeof err) == 0 && x[0][12000] == 1.0f && x[1][12000] == 1.0f && x[0][11999] == 0.0f, "impulse position");
    CHECK(cfx_gen_make("silence", o, 2, N, 48000, 1, err, sizeof err) == 0 && x[0][5] == 0.0f, "silence");
    CHECK(cfx_gen_make("dc:0.3", o, 1, N, 48000, 1, err, sizeof err) == 0 && x[0][N - 1] == 0.3f, "dc");
    CHECK(cfx_gen_make("sine:1000:0.5", o, 2, N, 48000, 1, err, sizeof err) == 0, "sine");
    {
        int zc = 0;
        for (int i = 1; i < N; ++i) if (x[0][i - 1] < 0 && x[0][i] >= 0) ++zc;
        CHECK(zc >= 999 && zc <= 1001, "1 kHz sine has %d rising zero crossings", zc);
        float pk = 0;
        for (int i = 0; i < N; ++i) pk = fmaxf(pk, fabsf(x[0][i]));
        CHECK(pk > 0.499f && pk <= 0.5f, "sine peak %g", pk);
        CHECK(!memcmp(x[0], x[1], sizeof x[0]), "sine identical on both channels");
    }
    CHECK(cfx_gen_make("sweep", o, 2, N, 48000, 1, err, sizeof err) == 0, "sweep");
    {
        /* instantaneous frequency by zero-crossing spacing: low at the start, near Nyquist at the end */
        int first = -1, second = -1;
        for (int i = 1; i < N && second < 0; ++i)
            if (x[0][i - 1] < 0 && x[0][i] >= 0) { if (first < 0) first = i; else second = i; }
        double f0 = 48000.0 / (double)(second - first);
        CHECK(f0 > 15.0 && f0 < 80.0, "sweep starts near 20 Hz (%g)", f0);
        double e_lo = 0, e_hi = 0;
        for (int i = 0; i < N / 4; ++i) { e_lo += x[0][i] * x[0][i]; e_hi += (double)x[0][N - 1 - i] * x[0][N - 1 - i]; }
        CHECK(e_hi > 0.2 * e_lo && e_lo > 0.2 * e_hi, "sweep amplitude constant (%g vs %g)", e_lo, e_hi);
        int alt = 0;
        for (int i = N - 200; i < N - 1; ++i) if ((x[0][i] > 0) != (x[0][i + 1] > 0)) ++alt;
        CHECK(alt > 120, "sweep ends near Nyquist (%d sign changes in 200 samples)", alt);
    }
    CHECK(cfx_gen_make("noise:0.5", o, 2, N, 48000, 7, err, sizeof err) == 0, "noise");
    {
        double sxy = 0, sxx = 0, syy = 0;
        for (int i = 0; i < N; ++i) { sxy += x[0][i] * x[1][i]; sxx += x[0][i] * x[0][i]; syy += x[1][i] * x[1][i]; }
        CHECK(fabs(sxy / sqrt(sxx * syy)) < 0.02, "stereo noise channels must be independent (corr %g)", sxy / sqrt(sxx * syy));
        CHECK(fabs(10 * log10(sxx / N) - 20 * log10(0.5 / sqrt(3.0))) < 0.3, "noise rms");
    }
    CHECK(cfx_gen_make("bogus", o, 2, N, 48000, 1, err, sizeof err) != 0, "unknown generator rejected");
}

static double rms_db(const float *a, const float *b, size_t i0, size_t i1) {
    double s = 0;
    for (size_t i = i0; i < i1; ++i) s += (double)a[i] * a[i] + (double)b[i] * b[i];
    return 10 * log10(s / (2.0 * (double)(i1 - i0)) + 1e-30);
}
static double band_db(const float *x, size_t i0, size_t n, double f, unsigned rate) {
    /* single-bin Hann-windowed DFT magnitude at f, dB re a full-scale sine */
    double re = 0, im = 0;
    for (size_t i = 0; i < n; ++i) {
        double w = 0.5 - 0.5 * cos(6.283185307179586 * (double)i / (double)n), ph = 6.283185307179586 * f * (double)i / (double)rate;
        re += x[i0 + i] * w * cos(ph); im -= x[i0 + i] * w * sin(ph);
    }
    return 20 * log10(2.0 * sqrt(re * re + im * im) / ((double)n * 0.5) + 1e-30);
}
/* the strongest of 24 log-spaced bins in [lo, hi] */
static double band_max_db(const float *x, size_t i0, size_t n, double lo, double hi, unsigned rate) {
    double best = -300;
    for (int k = 0; k < 24; ++k) {
        double f = lo * pow(hi / lo, (double)k / 23.0), v = band_db(x, i0, n, f, rate);
        if (v > best) best = v;
    }
    return best;
}

static void test_music(void) {
    unsigned rates[3] = {44100, 48000, 96000};
    double durs[3] = {8.0, 8.0, 30.0};
    for (int k = 0; k < 3; ++k) {
        unsigned rate = rates[k];
        size_t n = (size_t)(durs[k] * rate + 0.5);
        float *l = malloc(n * 4), *r = malloc(n * 4), *l2 = malloc(n * 4), *r2 = malloc(n * 4);
        CHECK(cfx_music_render(l, r, n, rate, 1) == 0 && cfx_music_render(l2, r2, n, rate, 1) == 0, "render %u", rate);
        CHECK(!memcmp(l, l2, n * 4) && !memcmp(r, r2, n * 4), "deterministic at %u Hz", rate);
        float pk = 0;
        for (size_t i = 0; i < n; ++i) { pk = fmaxf(pk, fmaxf(fabsf(l[i]), fabsf(r[i]))); if (!isfinite(l[i]) || !isfinite(r[i])) { pk = 1e9f; break; } }
        double peak_db = 20 * log10(pk), all = rms_db(l, r, 0, n);
        CHECK(fabs(peak_db + 3.0) < 0.05, "peak %.3f dBFS at %u", peak_db, rate);
        CHECK(fabs(all + 14.0) < 0.7, "rms %.3f dBFS at %u", all, rate);
        /* sparse section: the groove is quiet there. Segment starting at 4 s (8 s clip) must be >= 8 dB below the first 3.5 s. */
        if (k < 2) {
            double full = rms_db(l, r, 0, (size_t)(3.5 * rate)), sparse = rms_db(l, r, (size_t)(4.2 * rate), (size_t)(5.4 * rate));
            CHECK(full - sparse > 8.0, "sparse section %.1f dB below the groove", full - sparse);
            /* spectrum: sub bass, mids, highs all present in the groove; DC absent; kick in the first beat */
            double sub = band_max_db(l, (size_t)(1.0 * rate), 8192, 40.0, 90.0, rate), mid = band_max_db(l, (size_t)(1.0 * rate), 8192, 500.0, 2000.0, rate);
            double hi = band_max_db(l, (size_t)(1.0 * rate), 8192, 8000.0, 16000.0, rate);
            CHECK(sub > -30.0 && mid > -65.0 && hi > -70.0, "spectrum content sub %.0f mid %.0f hi %.0f dB", sub, mid, hi);
            double dc = 0;
            for (size_t i = 0; i < n; ++i) dc += l[i];
            CHECK(fabs(dc / (double)n) < 0.01, "dc offset %g", dc / (double)n);
            /* stereo width: the sides must not be identical */
            double sd = 0;
            for (size_t i = 0; i < n; ++i) sd += fabs((double)l[i] - r[i]);
            CHECK(sd / (double)n > 0.005, "stereo width %g", sd / (double)n);
        }
        free(l); free(r); free(l2); free(r2);
    }
    /* seed changes the noise parts, not the structure */
    size_t n = 48000 * 2;
    float *a = malloc(n * 4), *b = malloc(n * 4), *c = malloc(n * 4), *d = malloc(n * 4);
    CHECK(cfx_music_render(a, b, n, 48000, 1) == 0 && cfx_music_render(c, d, n, 48000, 2) == 0 && memcmp(a, c, n * 4), "seed 2 differs from seed 1");
    free(a); free(b); free(c); free(d);
}

int main(void) {
    test_hmath();
    test_wav();
    test_gen();
    test_music();
    printf("test_harness: %s (%u checks, %u failed)\n", failures ? "FAIL" : "PASS", checks, failures);
    return failures ? 1 : 0;
}
