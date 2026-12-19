/* src-lab (#464): filter design and allocation for src_lab_rt.h.
 *
 * Not real-time: srcl_init() allocates, and the minimum-phase design runs a
 * few FFTs of up to 2^19 points (a few tens of milliseconds on a desktop
 * core, more on a deck). Call it from a worker and hand the finished struct
 * to the audio thread, or design the tables offline.
 */
#define _POSIX_C_SOURCE 200809L
#include "src_lab.h"

#include <complex.h>
#include <math.h>
#include <stdlib.h>
#include <string.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

const char *srcl_kind_name(enum srcl_kind k)
{
    switch (k) {
    case SRCL_CUBIC: return "cubic";
    case SRCL_SINC: return "sinc";
    case SRCL_SINC_MINPHASE: return "sinc-minphase";
    }
    return "?";
}

static int rate_ok(unsigned r)
{
    return r == 44100 || r == 48000 || r == 88200 || r == 96000;
}

int srcl_config_normalise(struct srcl_config *c)
{
    if (!rate_ok(c->in_rate) || !rate_ok(c->out_rate))
        return -1;
    if (c->kind != SRCL_CUBIC && c->kind != SRCL_SINC && c->kind != SRCL_SINC_MINPHASE)
        return -2;
    if (c->taps == 0)
        c->taps = 32;
    if (c->taps % 4 || c->taps < 8 || c->taps > 512)
        return -3;
    if (c->cutoff == 0.0)
        c->cutoff = 0.97;
    if (!(c->cutoff >= 0.1 && c->cutoff <= 1.0))
        return -4;
    if (c->kaiser_beta == 0.0)
        c->kaiser_beta = 9.0;
    if (!(c->kaiser_beta > 0.0 && c->kaiser_beta <= 40.0))
        return -5;
    if (!(c->gain_db >= -40.0 && c->gain_db <= 12.0))
        return -6;
    return 0;
}

static unsigned gcd_u(unsigned a, unsigned b)
{
    while (b) {
        unsigned t = a % b;
        a = b;
        b = t;
    }
    return a;
}

/* Modified Bessel function of the first kind, order 0 (power series). */
static double bessel_i0(double x)
{
    double sum = 1.0, term = 1.0, q = x * x / 4.0;
    for (int k = 1; k < 200; k++) {
        term *= q / ((double)k * k);
        sum += term;
        if (term < sum * 1e-17)
            break;
    }
    return sum;
}

/* In-place radix-2 FFT; sign -1 forward, +1 inverse (unscaled). tw holds
 * exp(-2 pi i k / n) for k < n/2, computed once with cos/sin so the
 * twiddles are exact to double rounding even at 2^19 points. */
static void fft(double complex *x, size_t n, int sign, const double complex *tw)
{
    for (size_t i = 1, j = 0; i < n; i++) {
        size_t bit = n >> 1;
        for (; j & bit; bit >>= 1)
            j ^= bit;
        j ^= bit;
        if (i < j) {
            double complex t = x[i];
            x[i] = x[j];
            x[j] = t;
        }
    }
    for (size_t len = 2; len <= n; len <<= 1) {
        size_t stride = n / len;
        for (size_t i = 0; i < n; i += len) {
            for (size_t k = 0; k < len / 2; k++) {
                double complex wk = tw[k * stride];
                if (sign > 0)
                    wk = conj(wk);
                double complex u = x[i + k], v = x[i + k + len / 2] * wk;
                x[i + k] = u + v;
                x[i + k + len / 2] = u - v;
            }
        }
    }
}

/* Replace h[0..T) by the minimum-phase filter with the same magnitude
 * response (homomorphic method: fold the real cepstrum of log|H|). */
static int minimum_phase(double *h, size_t T)
{
    size_t F = 1;
    while (F < 8 * T)
        F <<= 1;
    double complex *X = calloc(F, sizeof *X), *tw = malloc(F / 2 * sizeof *tw);
    if (!X || !tw) {
        free(X);
        free(tw);
        return -1;
    }
    for (size_t k = 0; k < F / 2; k++)
        tw[k] = cos(2.0 * M_PI * (double)k / (double)F) - I * sin(2.0 * M_PI * (double)k / (double)F);
    for (size_t i = 0; i < T; i++)
        X[i] = h[i];
    fft(X, F, -1, tw);
    double peak = 0.0;
    for (size_t i = 0; i < F; i++)
        if (cabs(X[i]) > peak)
            peak = cabs(X[i]);
    double floor_mag = peak * 1e-10; /* -200 dB: far below any stopband here */
    for (size_t i = 0; i < F; i++) {
        double m = cabs(X[i]);
        X[i] = log(m > floor_mag ? m : floor_mag);
    }
    fft(X, F, +1, tw); /* real cepstrum (times F) */
    for (size_t i = 0; i < F; i++) {
        double c = creal(X[i]) / (double)F;
        if (i == 0 || i == F / 2)
            X[i] = c;
        else if (i < F / 2)
            X[i] = 2.0 * c;
        else
            X[i] = 0.0;
    }
    fft(X, F, -1, tw);
    for (size_t i = 0; i < F; i++)
        X[i] = cexp(X[i]);
    fft(X, F, +1, tw);
    for (size_t i = 0; i < T; i++)
        h[i] = creal(X[i]) / (double)F;
    free(X);
    free(tw);
    return 0;
}

unsigned srcl_flush_frames(const struct srcl *s)
{
    return s->N;
}

void srcl_free(struct srcl *s)
{
    free(s->mem);
    memset(s, 0, sizeof *s);
}

int srcl_init(struct srcl *s, const struct srcl_config *cfg_in)
{
    struct srcl_config cfg = *cfg_in;
    memset(s, 0, sizeof *s);
    int rc = srcl_config_normalise(&cfg);
    if (rc)
        return rc;

    unsigned g = gcd_u(cfg.in_rate, cfg.out_rate);
    unsigned L = cfg.out_rate / g, M = cfg.in_rate / g;
    double gain = pow(10.0, cfg.gain_db / 20.0);
    unsigned N;
    int identity = cfg.in_rate == cfg.out_rate;
    if (identity || cfg.kind == SRCL_CUBIC) {
        N = 4;
    } else {
        double widen = cfg.in_rate > cfg.out_rate ? (double)cfg.in_rate / cfg.out_rate : 1.0;
        N = (unsigned)ceil(cfg.taps * widen);
        N = (N + 3) & ~3u;
    }

    size_t coef_n = (size_t)L * N, hist_n = 3 * (size_t)N;
    size_t bytes = (coef_n + 2 * hist_n) * sizeof(float);
    void *mem = NULL;
    if (posix_memalign(&mem, 64, bytes))
        return -10;
    memset(mem, 0, bytes);
    float *coef = mem;
    s->mem = mem;
    s->coef = coef;
    s->hist[0] = coef + coef_n + N;
    s->hist[1] = coef + coef_n + hist_n + N;
    s->L = L;
    s->M = M;
    s->N = N;
    s->max_out_per_in = (L + M - 1) / M;
    s->table_bytes = coef_n * sizeof(float);
    s->state_bytes = 2 * hist_n * sizeof(float) + sizeof *s;
#if SRCL_HAVE_NEON
    s->use_neon = !cfg.force_scalar;
#endif

    if (identity) {
        coef[3] = (float)gain; /* newest frame, no delay */
        s->latency_in_frames = 0.0;
    } else if (cfg.kind == SRCL_CUBIC) {
        /* Window is x[n-3] x[n-2] x[n-1] x[n] = x(-1) x(0) x(1) x(2); the
         * output at phase p is the spline between x(0) and x(1) at t = p/L,
         * a constant delay of 2 input frames. */
        for (unsigned p = 0; p < L; p++) {
            double t = (double)p / L, t2 = t * t, t3 = t2 * t;
            float *c = coef + (size_t)p * N;
            c[0] = (float)(gain * 0.5 * (-t3 + 2 * t2 - t));
            c[1] = (float)(gain * 0.5 * (3 * t3 - 5 * t2 + 2));
            c[2] = (float)(gain * 0.5 * (-3 * t3 + 4 * t2 + t));
            c[3] = (float)(gain * 0.5 * (t3 - t2));
        }
        s->latency_in_frames = 2.0;
    } else {
        size_t T = (size_t)N * L;
        double *h = malloc(T * sizeof *h);
        if (!h) {
            srcl_free(s);
            return -10;
        }
        double fc = cfg.cutoff * 0.5 * (double)(cfg.in_rate < cfg.out_rate ? cfg.in_rate : cfg.out_rate)
                    / ((double)L * cfg.in_rate);
        double centre = (T - 1) / 2.0, half = T / 2.0, i0b = bessel_i0(cfg.kaiser_beta);
        for (size_t i = 0; i < T; i++) {
            double x = (double)i - centre;
            double a = 2.0 * fc * x;
            double sinc = fabs(a) < 1e-12 ? 1.0 : sin(M_PI * a) / (M_PI * a);
            double r = x / half;
            h[i] = 2.0 * fc * sinc * bessel_i0(cfg.kaiser_beta * sqrt(1.0 - r * r)) / i0b;
        }
        if (cfg.kind == SRCL_SINC_MINPHASE && minimum_phase(h, T)) {
            free(h);
            srcl_free(s);
            return -10;
        }
        /* Group delay at DC from the prototype's centroid, in input frames. */
        double m0 = 0.0, m1 = 0.0;
        for (size_t i = 0; i < T; i++) {
            m0 += h[i];
            m1 += h[i] * (double)i;
        }
        s->latency_in_frames = m1 / m0 / L;
        /* Phase p takes prototype taps p, p + L, ...; normalise each phase to
         * unit DC gain so a constant input gives a constant output. */
        for (unsigned p = 0; p < L; p++) {
            double sum = 0.0;
            for (unsigned k = 0; k < N; k++)
                sum += h[p + (size_t)k * L];
            float *c = coef + (size_t)p * N;
            for (unsigned j = 0; j < N; j++)
                c[j] = (float)(gain * h[p + (size_t)(N - 1 - j) * L] / sum);
        }
        free(h);
    }
    srcl_reset(s);
    return 0;
}
