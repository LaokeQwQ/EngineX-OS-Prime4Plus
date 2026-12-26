/* Unit tests of the shared primitives (cfx_prim.h): accuracy against libm, filters against their analytic responses,
 * smoothers, delay lines, all-pass energy, oscillators, noise statistics, control mapping, denormals. */
#include "cfx_test.h"

static double rel(double a, double b) { return fabs(a - b) / (fabs(b) > 1e-30 ? fabs(b) : 1e-30); }
/* the exact value of the float the primitive receives: the reference is evaluated there, not at the double */
#define FL(x) ((double)(float)(x))

static void test_math(void) {
    double worst = 0;
    for (double x = -100.0; x <= 100.0; x += 0.0137) {
        double e = rel(cfx_exp2f((float)x), exp2(FL(x)));
        if (e > worst) worst = e;
    }
    printf("exp2 worst relative error %.3g\n", worst);
    CFX_T_CHECK(worst < 5.0e-7, "exp2 error %.3g", worst);

    worst = 0;
    for (double x = 1e-6; x < 1e7; x *= 1.0371) {
        double e = fabs((double)cfx_log2f((float)x) - log2(FL(x)));
        if (e > worst) worst = e;
    }
    printf("log2 worst absolute error %.3g\n", worst);
    CFX_T_CHECK(worst < 4.0e-6, "log2 error %.3g", worst);
    CFX_T_CHECK(cfx_log2f(0.0f) == -126.0f && cfx_log2f(-1.0f) == -126.0f && cfx_log2f((float)NAN) == -126.0f, "log2 of 0, negative, NaN");

    worst = 0;
    for (double t = -3.0; t <= 3.0; t += 0.00071) {
        double e = fabs((double)cfx_sin_turns((float)t) - sin(6.283185307179586 * FL(t)));
        if (e > worst) worst = e;
    }
    printf("sin worst absolute error %.3g\n", worst);
    CFX_T_CHECK(worst < 2.0e-6, "sin error %.3g", worst);
    worst = 0;
    for (double x = -20.0; x <= 20.0; x += 0.0123) {
        double e = fabs((double)cfx_cosf((float)x) - cos(FL(x)));
        if (e > worst) worst = e;
    }
    CFX_T_CHECK(worst < 4.0e-6, "cos error %.3g", worst);

    worst = 0;
    for (double u = 0.001; u < 0.49; u += 0.0007) {
        double e = rel(cfx_tan_pi((float)u), tan(3.141592653589793 * FL(u)));
        if (e > worst) worst = e;
    }
    printf("tan_pi worst relative error %.3g\n", worst);
    CFX_T_CHECK(worst < 2.0e-5, "tan_pi error %.3g", worst);

    worst = 0;
    for (double x = 1e-6; x < 1e6; x *= 1.07) {
        double e = rel(cfx_sqrtf((float)x), sqrt(FL(x)));
        if (e > worst) worst = e;
    }
    CFX_T_CHECK(worst < 2.0e-6, "sqrt error %.3g", worst);
    CFX_T_CHECK(cfx_sqrtf(0.0f) == 0.0f && cfx_sqrtf(-4.0f) == 0.0f, "sqrt of 0 / negative");

    worst = 0;
    for (double x = -6.0; x <= 6.0; x += 0.0031) {
        double e = fabs((double)cfx_tanhf((float)x) - tanh(FL(x)));
        if (e > worst) worst = e;
    }
    printf("tanh worst absolute error %.3g\n", worst);
    CFX_T_CHECK(worst < 1.5e-3, "tanh error %.3g", worst);
    float prev = -2.0f;
    for (float x = -8.0f; x <= 8.0f; x += 0.01f) {
        float y = cfx_sat3(x), z = cfx_tanhf(x);
        CFX_T_CHECK(y >= prev - 1e-6f && y >= -1.0f && y <= 1.0f, "sat3 not monotone or out of range at %.2f", (double)x);
        CFX_T_CHECK(z >= -1.0f && z <= 1.0f, "tanh out of range at %.2f", (double)x);
        prev = y;
    }
    CFX_T_CHECK(cfx_softclip(5.0f) == 0.66666667f && cfx_softclip(-5.0f) == -0.66666667f && cfx_softclip(0.0f) == 0.0f, "softclip ends");

    worst = 0;
    for (double x = 1e-4; x < 12.0; x *= 1.05) {
        double e = rel(cfx_one_minus_exp_neg((float)x), 1.0 - exp(-FL(x)));
        if (e > worst) worst = e;
    }
    CFX_T_CHECK(worst < 2.0e-5, "1-exp(-x) error %.3g", worst);
    CFX_T_CHECK(rel(cfx_db2lin(-6.0206f), 0.5) < 1e-5 && fabs((double)cfx_lin2db(0.5f) + 6.0206) < 1e-4, "dB conversions");
    CFX_T_CHECK(rel(cfx_semitones_to_ratio(12.0f), 2.0) < 1e-6 && rel(cfx_semitones_to_ratio(-12.0f), 0.5) < 1e-6, "semitone ratio");
    CFX_T_CHECK(cfx_floorf(-0.5f) == -1.0f && cfx_floorf(2.0f) == 2.0f && cfx_floorf(2.9f) == 2.0f && cfx_floorf(-2.0f) == -2.0f, "floor");
    CFX_T_CHECK(cfx_in_guard(0.25f) == 0.25f && cfx_in_guard(-63.9f) == -63.9f && cfx_in_guard(64.0f) == 64.0f && cfx_in_guard(-0.0f) == 0.0f, "in_guard passes normal samples");
    CFX_T_CHECK(cfx_in_guard((float)NAN) == 0.0f && cfx_in_guard((float)INFINITY) == CFX_IN_LIMIT && cfx_in_guard(-(float)INFINITY) == -CFX_IN_LIMIT &&
                    cfx_in_guard(1e30f) == CFX_IN_LIMIT && cfx_in_guard(-3e38f) == -CFX_IN_LIMIT, "in_guard hostile samples");
    CFX_T_CHECK(cfx_flush(1e-30f) == 0.0f && cfx_flush(1e-3f) == 1e-3f && cfx_san((float)NAN) == 0.0f && cfx_san((float)INFINITY) == 0.0f, "flush / san");
}

static void test_control(void) {
    CFX_T_CHECK(cfx_ctl8(0.0f) == 0 && cfx_ctl8(1.0f) == 255 && cfx_ctl8(0.5f) == 128 && cfx_ctl8(-1.0f) == 0 && cfx_ctl8(9.0f) == 255, "ctl8 ends and centre");
    for (int c = 0; c < 256; ++c) CFX_T_CHECK(cfx_ctl8(cfx_ctl8_norm(c)) == c, "ctl8 round trip at %d", c);
    CFX_T_CHECK(cfx_bipolar8(0, 127, 128) == -1.0f && cfx_bipolar8(255, 127, 128) == 1.0f, "bipolar ends");
    CFX_T_CHECK(cfx_bipolar8(127, 127, 128) == 0.0f && cfx_bipolar8(128, 127, 128) == 0.0f, "bipolar neutral band");
    CFX_T_CHECK(cfx_bipolar8(126, 127, 128) < 0.0f && cfx_bipolar8(129, 127, 128) > 0.0f, "bipolar leaves the band");
    float prev = -2.0f;
    for (int c = 0; c < 256; ++c) {
        float v = cfx_bipolar8(c, 127, 128);
        CFX_T_CHECK(v >= prev, "bipolar not monotone at %d", c);
        prev = v;
    }
    CFX_T_CHECK(cfx_bipolar(0.5f, 128, 128) == 0.0f && cfx_bipolar(0.0f, 127, 127) == -1.0f, "bipolar from a normalised value");
    static const float tbl[] = {0.0f, 0.0f, 0.5f, 10.0f, 1.0f, 20.0f};
    CFX_T_CHECK(cfx_pwl(tbl, 3u, -1.0f) == 0.0f && cfx_pwl(tbl, 3u, 0.25f) == 5.0f && cfx_pwl(tbl, 3u, 0.75f) == 15.0f && cfx_pwl(tbl, 3u, 2.0f) == 20.0f, "pwl");
    struct cfx_processor base;
    cfx_base_attach(&base, NULL);
    CFX_T_CHECK(cfx_base_set(&base, CFX_P_COLOR, 7.0f) && base.param[CFX_P_COLOR] == 1.0f, "set clamps high");
    CFX_T_CHECK(cfx_base_set(&base, CFX_P_COLOR, -7.0f) && base.param[CFX_P_COLOR] == 0.0f, "set clamps low");
    CFX_T_CHECK(!cfx_base_set(&base, CFX_P_COLOR, (float)NAN) && base.param[CFX_P_COLOR] == 0.0f, "set ignores NaN");
    CFX_T_CHECK(!cfx_base_set(&base, CFX_P_COUNT, 0.5f) && !cfx_base_set(&base, -1, 0.5f), "set ignores a bad id");
}

static void test_smoothers(void) {
    struct cfx_sm s;
    const unsigned rate = 48000u;
    cfx_sm_init(&s, 0.0f, 0.020f, rate);
    cfx_sm_set(&s, 1.0f);
    float y = 0.0f;
    for (unsigned i = 0; i < 960u; ++i) y = cfx_sm_step(&s); /* one time constant */
    CFX_T_CHECK(fabs((double)y - (1.0 - exp(-1.0))) < 0.004, "smoother at one tau: %.4f (want 0.632)", (double)y);
    for (unsigned i = 0; i < 48000u; ++i) y = cfx_sm_step(&s);
    CFX_T_CHECK(y == 1.0f, "smoother lands exactly: %.9f", (double)y);
    /* the same path whatever the block structure: stepping is per sample, nothing else */
    struct cfx_sm a, b;
    cfx_sm_init(&a, 0.2f, 0.01f, rate);
    cfx_sm_init(&b, 0.2f, 0.01f, rate);
    cfx_sm_set(&a, 0.9f);
    cfx_sm_set(&b, 0.9f);
    for (unsigned i = 0; i < 5000u; ++i) {
        if (i == 123u) { cfx_sm_set(&a, 0.1f); cfx_sm_set(&b, 0.1f); }
        float ya = cfx_sm_step(&a), yb = cfx_sm_step(&b);
        CFX_T_CHECK(ya == yb, "smoothers diverged");
    }
    struct cfx_ramp r;
    cfx_ramp_snap(&r, 1.0f);
    cfx_ramp_to(&r, 0.25f, 100u);
    float last = 1.0f;
    for (unsigned i = 0; i < 100u; ++i) {
        last = cfx_ramp_step(&r);
        CFX_T_CHECK(last <= 1.0f && last >= 0.25f, "ramp out of range");
    }
    CFX_T_CHECK(last == 0.25f && cfx_ramp_step(&r) == 0.25f, "ramp lands exactly: %.9f", (double)last);
}

static void test_delay(void) {
    enum { LEN = 1024, MASK = LEN - 1 };
    static float buf[LEN];
    uint32_t w = 0;
    memset(buf, 0, sizeof buf);
    for (unsigned i = 0; i < 300u; ++i) {
        float x = i == 0u ? 1.0f : 0.0f;
        float y = cfx_dl_tap(buf, MASK, w, 100u); /* read, then put: exactly 100 samples */
        cfx_dl_put(buf, MASK, &w, x);
        if (i == 100u) CFX_T_CHECK(y == 1.0f, "integer delay: impulse came back as %.3f", (double)y);
        else CFX_T_CHECK(y == 0.0f, "integer delay: stray %.3f at %u", (double)y, i);
    }
    /* fractional taps on a sine: Hermite is far better than linear */
    const double f = 1000.0, rate = 48000.0;
    memset(buf, 0, sizeof buf);
    w = 0;
    double worst_h = 0, worst_l = 0;
    for (unsigned i = 0; i < 4000u; ++i) {
        float x = (float)sin(6.283185307179586 * f * (double)i / rate);
        cfx_dl_put(buf, MASK, &w, x); /* x[i] is now delay 1 */
        if (i > 600u) {
            double d = 100.37; /* samples behind the newest */
            double want = sin(6.283185307179586 * f * ((double)i - (d - 1.0)) / rate);
            double eh = fabs((double)cfx_dl_tap_herm(buf, MASK, w, (float)d) - want);
            double el = fabs((double)cfx_dl_tap_lin(buf, MASK, w, (float)d) - want);
            if (eh > worst_h) worst_h = eh;
            if (el > worst_l) worst_l = el;
        }
    }
    printf("fractional delay on 1 kHz at 48 kHz: Hermite %.3g, linear %.3g\n", worst_h, worst_l);
    CFX_T_CHECK(worst_h < 1.5e-3 && worst_l > worst_h, "Hermite %.3g not better than linear %.3g", worst_h, worst_l);
    /* an integer delay through the fractional taps returns the stored sample */
    CFX_T_CHECK(fabs((double)cfx_dl_tap_herm(buf, MASK, w, 50.0f) - (double)cfx_dl_tap(buf, MASK, w, 50u)) < 1e-6, "Hermite at an integer delay");
    CFX_T_CHECK(cfx_dl_tap_lin(buf, MASK, w, 50.0f) == cfx_dl_tap(buf, MASK, w, 50u), "linear at an integer delay");
}

static void test_allpass_comb(void) {
    enum { LEN = 2048, MASK = LEN - 1 };
    static float b1[LEN], b2[LEN];
    uint32_t w1 = 0, w2 = 0;
    uint32_t seed = 99u;
    double ein = 0, eout = 0;
    for (unsigned i = 0; i < 200000u; ++i) {
        float x = 0.3f * cfx_rng_f(&seed);
        float y = cfx_allpass(b1, MASK, &w1, 347u, 0.6f, x);
        y = cfx_allpass(b2, MASK, &w2, 211u, -0.5f, y);
        ein += (double)x * x;
        eout += (double)y * y;
    }
    printf("allpass chain energy ratio %.4f\n", eout / ein);
    CFX_T_CHECK(fabs(eout / ein - 1.0) < 0.02, "allpass chain energy ratio %.4f", eout / ein);
    static float cb[LEN];
    uint32_t wc = 0;
    float lp = 0.0f;
    double peak = 0;
    for (unsigned i = 0; i < 400000u; ++i) {
        float x = i < 100u ? 1.0f : 0.0f;
        float y = cfx_comb(cb, MASK, &wc, 500u, 0.9f, 0.3f, &lp, x);
        if (fabs((double)y) > peak) peak = fabs((double)y);
    }
    CFX_T_CHECK(peak < 120.0 && lp == 0.0f, "comb unstable or not dying out: peak %.2f, state %.3g", peak, (double)lp);
}

/* Gain of a filter at one frequency by driving a sine through it. */
typedef float (*gain_fn)(void *state, float x);
static double gain_at(gain_fn fn, void *state, double f, unsigned rate) {
    double si = 0, so = 0;
    const unsigned n = 4u * rate;
    for (unsigned i = 0; i < n; ++i) {
        float x = (float)sin(6.283185307179586 * f * (double)i / (double)rate);
        float y = fn(state, x);
        if (i > n / 2u) { si += (double)x * x; so += (double)y * y; }
    }
    return sqrt(so / si);
}
static float svf_lp_fn(void *s, float x) { float lp, bp, hp; cfx_svf_run((struct cfx_svf *)s, x, &lp, &bp, &hp); return lp; }
static float svf_hp_fn(void *s, float x) { float lp, bp, hp; cfx_svf_run((struct cfx_svf *)s, x, &lp, &bp, &hp); return hp; }
static float svf_bp_fn(void *s, float x) { float lp, bp, hp; cfx_svf_run((struct cfx_svf *)s, x, &lp, &bp, &hp); return bp * ((struct cfx_svf *)s)->k; }
static float bq_fn(void *s, float x) { return cfx_bq_run((struct cfx_biquad *)s, x); }
static float op_fn(void *s, float x) { float *y = (float *)s; return cfx_op_lp(y, y[1], x); }

static void test_filters(void) {
    const unsigned rates[] = {44100u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r) {
        unsigned rate = rates[r];
        struct cfx_svf s;
        cfx_svf_set(&s, 1000.0f, 0.70710678f, rate);
        cfx_svf_clear(&s);
        double g = gain_at(svf_lp_fn, &s, 1000.0, rate);
        CFX_T_CHECK(fabs(g - 0.70710678) < 0.01, "SVF LP at fc %u Hz: %.4f", rate, g);
        cfx_svf_clear(&s);
        g = gain_at(svf_hp_fn, &s, 1000.0, rate);
        CFX_T_CHECK(fabs(g - 0.70710678) < 0.01, "SVF HP at fc %u Hz: %.4f", rate, g);
        cfx_svf_set(&s, 1000.0f, 4.0f, rate);
        cfx_svf_clear(&s);
        g = gain_at(svf_bp_fn, &s, 1000.0, rate);
        CFX_T_CHECK(fabs(g - 1.0) < 0.02, "SVF BP peak at fc %u Hz: %.4f", rate, g);
        cfx_svf_set(&s, 1000.0f, 0.70710678f, rate);
        cfx_svf_clear(&s);
        g = gain_at(svf_lp_fn, &s, 100.0, rate);
        CFX_T_CHECK(fabs(g - 1.0) < 0.01, "SVF LP passband %u Hz: %.4f", rate, g);
        cfx_svf_clear(&s);
        g = gain_at(svf_lp_fn, &s, 10000.0, rate);
        double wr = tan(3.141592653589793 * 10000.0 / (double)rate) / tan(3.141592653589793 * 1000.0 / (double)rate);
        double want = 1.0 / sqrt(1.0 + wr * wr * wr * wr); /* the pre-warped 2nd-order Butterworth magnitude */
        CFX_T_CHECK(fabs(g - want) < 0.03 * want, "SVF LP a decade above fc at %u Hz: %.5f (want %.5f)", rate, g, want);

        struct cfx_biquad b;
        cfx_bq_set(&b, CFX_BQ_LP, 2000.0f, 0.70710678f, 0.0f, rate);
        cfx_bq_clear(&b);
        g = gain_at(bq_fn, &b, 2000.0, rate);
        CFX_T_CHECK(fabs(g - 0.70710678) < 0.01, "biquad LP at fc %u Hz: %.4f", rate, g);
        cfx_bq_set(&b, CFX_BQ_HP, 2000.0f, 0.70710678f, 0.0f, rate);
        cfx_bq_clear(&b);
        g = gain_at(bq_fn, &b, 2000.0, rate);
        CFX_T_CHECK(fabs(g - 0.70710678) < 0.01, "biquad HP at fc %u Hz: %.4f", rate, g);
        cfx_bq_set(&b, CFX_BQ_PEAK, 1500.0f, 1.0f, 9.0f, rate);
        cfx_bq_clear(&b);
        g = gain_at(bq_fn, &b, 1500.0, rate);
        CFX_T_CHECK(fabs(20.0 * log10(g) - 9.0) < 0.15, "biquad peak +9 dB at fc %u Hz: %.3f dB", rate, 20.0 * log10(g));
        cfx_bq_set(&b, CFX_BQ_LOWSHELF, 300.0f, 0.70710678f, -12.0f, rate);
        cfx_bq_clear(&b);
        g = gain_at(bq_fn, &b, 30.0, rate);
        CFX_T_CHECK(fabs(20.0 * log10(g) + 12.0) < 0.3, "biquad low shelf -12 dB at 30 Hz %u Hz: %.3f dB", rate, 20.0 * log10(g));
        cfx_bq_clear(&b);
        g = gain_at(bq_fn, &b, 8000.0, rate);
        CFX_T_CHECK(fabs(20.0 * log10(g)) < 0.3, "biquad low shelf passes 8 kHz %u Hz: %.3f dB", rate, 20.0 * log10(g));
        cfx_bq_set(&b, CFX_BQ_HIGHSHELF, 3000.0f, 0.70710678f, 6.0f, rate);
        cfx_bq_clear(&b);
        g = gain_at(bq_fn, &b, 15000.0, rate);
        CFX_T_CHECK(fabs(20.0 * log10(g) - 6.0) < 0.4, "biquad high shelf +6 dB at 15 kHz %u Hz: %.3f dB", rate, 20.0 * log10(g));
        cfx_bq_set(&b, CFX_BQ_NOTCH, 1000.0f, 5.0f, 0.0f, rate);
        cfx_bq_clear(&b);
        g = gain_at(bq_fn, &b, 1000.0, rate);
        CFX_T_CHECK(g < 0.02, "biquad notch at fc %u Hz: %.4f", rate, g);
        cfx_bq_set(&b, CFX_BQ_ALLPASS, 1000.0f, 1.0f, 0.0f, rate);
        cfx_bq_clear(&b);
        g = gain_at(bq_fn, &b, 777.0, rate);
        CFX_T_CHECK(fabs(g - 1.0) < 0.01, "biquad all-pass %u Hz: %.4f", rate, g);

        float st[2] = {0.0f, cfx_op_coef(1000.0f, rate)};
        g = gain_at(op_fn, st, 1000.0, rate);
        CFX_T_CHECK(g > 0.6 && g < 0.76, "one-pole LP at fc %u Hz: %.4f", rate, g);
        st[0] = 0.0f;
        g = gain_at(op_fn, st, 20.0, rate);
        CFX_T_CHECK(fabs(g - 1.0) < 0.01, "one-pole LP passband %u Hz: %.4f", rate, g);
    }
    /* extreme settings stay stable */
    struct cfx_svf s;
    uint32_t seed = 5u;
    cfx_svf_set(&s, 30000.0f, 40.0f, 48000u);
    cfx_svf_clear(&s);
    double peak = 0;
    for (unsigned i = 0; i < 100000u; ++i) {
        float lp, bp, hp;
        cfx_svf_run(&s, cfx_rng_f(&seed), &lp, &bp, &hp);
        if (!cfx_isfinite(lp + bp + hp)) { peak = 1e30; break; }
        if (fabs((double)bp) > peak) peak = fabs((double)bp);
    }
    CFX_T_CHECK(peak < 1000.0, "SVF at fc above Nyquist and Q 40 blew up: %.3g", peak);
}

static void test_osc_noise(void) {
    float ph = 0.0f, lo = 9.0f, hi = -9.0f;
    for (unsigned i = 0; i < 100000u; ++i) {
        ph = cfx_phase_step(ph, 0.013f);
        CFX_T_CHECK(ph >= 0.0f && ph < 1.0f, "phase out of range: %f", (double)ph);
        float t = cfx_lfo_tri(ph), s = cfx_lfo_sin(ph), a = cfx_lfo_saw(ph);
        if (t < lo) lo = t;
        if (t > hi) hi = t;
        CFX_T_CHECK(fabs((double)s) <= 1.0 + 1e-6 && a >= -1.0f && a < 1.0f, "LFO range");
    }
    CFX_T_CHECK(lo >= -1.0f && lo < -0.99f && hi <= 1.0f && hi > 0.99f, "triangle spans %.3f .. %.3f", (double)lo, (double)hi);
    uint32_t s = 1u;
    double sum = 0, sq = 0;
    const unsigned n = 1000000u;
    for (unsigned i = 0; i < n; ++i) {
        float x = cfx_rng_f(&s);
        CFX_T_CHECK(x >= -1.0f && x < 1.0f, "noise out of range");
        sum += x;
        sq += (double)x * x;
    }
    double mean = sum / n, sd = sqrt(sq / n - mean * mean);
    printf("noise mean %.5f, sd %.5f (uniform: 0, 0.57735)\n", mean, sd);
    CFX_T_CHECK(fabs(mean) < 0.003 && fabs(sd - 0.57735) < 0.003, "noise statistics mean %.5f sd %.5f", mean, sd);
    uint32_t z = 0u;
    CFX_T_CHECK(cfx_rng_next(&z) != 0u, "a zero seed must not lock the generator");
    float e = 0.0f;
    for (unsigned i = 0; i < 2000u; ++i) cfx_env_run(&e, 1.0f, cfx_sm_coef(0.001f, 48000u), cfx_sm_coef(0.100f, 48000u));
    CFX_T_CHECK(e > 0.999f, "envelope attack %.4f", (double)e);
    for (unsigned i = 0; i < 500000u; ++i) cfx_env_run(&e, 0.0f, cfx_sm_coef(0.001f, 48000u), cfx_sm_coef(0.100f, 48000u));
    CFX_T_CHECK(e == 0.0f, "envelope release ends at exact zero: %.3g", (double)e);
    for (float t = 0.0f; t <= 1.0f; t += 0.01f) {
        float ga, gb;
        cfx_xfade_eqp(t, &ga, &gb);
        CFX_T_CHECK(fabs((double)ga * ga + (double)gb * gb - 1.0) < 1e-5, "crossfade power at %.2f", (double)t);
    }
}

int main(void) {
    test_math();
    test_control();
    test_smoothers();
    test_delay();
    test_allpass_comb();
    test_filters();
    test_osc_noise();
    return cfx_t_done("test_cfx_prim");
}
