/* Tests of the shared dynamics primitives (cfx_dynamics.h): crossover flatness and phase, envelope accuracy, compressor
 * gain computer, gate hysteresis / hold / smoothing, ceiling, input sanitiser. Host-side: libm is fine here. */
#include "cfx_test.h"

/* Magnitude (dB) of a real impulse response y[0..n) at frequency f. */
static double dy_mag_db(const double *y, unsigned n, double f, double rate) {
    double re = 0.0, im = 0.0, w = 6.283185307179586 * f / rate;
    for (unsigned i = 0; i < n; ++i) {
        re += y[i] * cos(w * (double)i);
        im -= y[i] * sin(w * (double)i);
    }
    return 20.0 * log10(sqrt(re * re + im * im) + 1.0e-30);
}

#define DY_N 16384u
static double dy_ir[4][DY_N], dy_sum[DY_N];

static void dy_split_ir(unsigned rate) {
    static struct cfx_dy_split s;
    memset(&s, 0, sizeof s);
    cfx_dy_split_set(&s, 150.0f, 1000.0f, 5000.0f, rate);
    for (unsigned i = 0; i < DY_N; ++i) {
        float b[4];
        cfx_dy_split_run(&s, i == 0u ? 1.0f : 0.0f, b);
        double sum = 0.0;
        for (unsigned k = 0; k < 4u; ++k) {
            dy_ir[k][i] = (double)b[k];
            sum += (double)b[k];
        }
        dy_sum[i] = sum;
    }
}

static void test_split(void) {
    static const unsigned rates[] = {22050u, 44100u, 48000u, 88200u, 96000u};
    for (unsigned r = 0; r < 5u; ++r) {
        unsigned rate = rates[r];
        dy_split_ir(rate);
        /* flat magnitude of the sum from 20 Hz to 0.45 of the rate */
        double worst = 0.0, fworst = 0.0, fmax = 0.45 * (double)rate;
        for (unsigned i = 0; i < 400u; ++i) {
            double f = 20.0 * pow(fmax / 20.0, (double)i / 399.0);
            double d = fabs(dy_mag_db(dy_sum, DY_N, f, (double)rate));
            if (d > worst) { worst = d; fworst = f; }
        }
        printf("split %6u Hz: sum of the four bands flat within %.5f dB (worst at %.0f Hz)\n", rate, worst, fworst);
        CFX_T_CHECK(worst < 0.1, "split %u Hz: sum magnitude error %.4f dB at %.0f Hz over 0.1", rate, worst, fworst);
        /* all-pass: the energy of the recombined impulse response is 1 */
        double en = 0.0;
        for (unsigned i = 0; i < DY_N; ++i) en += dy_sum[i] * dy_sum[i];
        CFX_T_CHECK(fabs(en - 1.0) < 1.0e-3, "split %u Hz: recombined impulse energy %.5f, not 1", rate, en);
        /* zero latency: the first sample of the sum is not zero */
        CFX_T_CHECK(fabs(dy_sum[0]) > 0.05, "split %u Hz: first sample of the sum is %.4f (latency?)", rate, dy_sum[0]);
        /* crossover points: -6 dB on both sides (Linkwitz-Riley), 24 dB per octave away from them */
        static const double fx[3] = {150.0, 1000.0, 5000.0};
        for (unsigned c = 0; c < 3u; ++c) {
            double lo = dy_mag_db(dy_ir[c], DY_N, fx[c], (double)rate), hi = dy_mag_db(dy_ir[c + 1u], DY_N, fx[c], (double)rate);
            CFX_T_CHECK(fabs(lo + 6.02) < 0.15 && fabs(hi + 6.02) < 0.15, "split %u Hz: crossover %.0f Hz: bands read %.3f and %.3f dB, expected -6.02", rate, fx[c], lo, hi);
        }
        /* separation: band 0 two octaves above its edge, band 3 two octaves below its edge */
        double a0 = dy_mag_db(dy_ir[0], DY_N, 600.0, (double)rate), a3 = dy_mag_db(dy_ir[3], DY_N, 1250.0, (double)rate);
        CFX_T_CHECK(a0 < -40.0, "split %u Hz: band 0 at 600 Hz is %.1f dB", rate, a0);
        CFX_T_CHECK(a3 < -40.0, "split %u Hz: band 3 at 1250 Hz is %.1f dB", rate, a3);
        /* the bands are silent in their stop-bands only: each has unity gain in its pass-band centre */
        double p1 = dy_mag_db(dy_ir[1], DY_N, 400.0, (double)rate), p2 = dy_mag_db(dy_ir[2], DY_N, 2200.0, (double)rate);
        CFX_T_CHECK(fabs(p1) < 1.0 && fabs(p2) < 1.0, "split %u Hz: pass-band gains %.2f / %.2f dB", rate, p1, p2);
    }
    /* long run: finite, decaying, no denormals after a burst */
    static struct cfx_dy_split s;
    memset(&s, 0, sizeof s);
    cfx_dy_split_set(&s, 150.0f, 1000.0f, 5000.0f, 48000u);
    uint32_t seed = 5u;
    float b[4];
    for (unsigned i = 0; i < 48000u; ++i) cfx_dy_split_run(&s, cfx_rng_f(&seed), b);
    float m = 0.0f;
    for (unsigned i = 0; i < 4u * 48000u; ++i) {
        cfx_dy_split_run(&s, 0.0f, b);
        for (unsigned k = 0; k < 4u; ++k) m = fmaxf(m, fabsf(b[k]));
    }
    CFX_T_CHECK(b[0] == 0.0f && b[1] == 0.0f && b[2] == 0.0f && b[3] == 0.0f, "split: state does not flush to zero after 4 s of silence (%.3g)", (double)m);
}

static void test_env(void) {
    static const unsigned rates[] = {44100u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r) {
        unsigned rate = rates[r];
        for (unsigned t = 0; t < 3u; ++t) {
            static const float taus[3] = {0.001f, 0.012f, 0.25f};
            float tau = taus[t], a = cfx_sm_coef(tau, rate), e = 0.0f;
            unsigned n = (unsigned)(tau * (float)rate + 0.5f);
            for (unsigned i = 0; i < n; ++i) cfx_env_run(&e, 1.0f, a, a);
            CFX_T_CHECK(fabs((double)e - (1.0 - exp(-1.0))) < 0.01, "env %u Hz tau %.3f: power after one tau is %.4f (expected 0.632)", rate, (double)tau, (double)e);
            for (unsigned i = 0; i < n; ++i) cfx_env_run(&e, 0.0f, a, a);
            CFX_T_CHECK(fabs((double)e - (1.0 - exp(-1.0)) * exp(-1.0)) < 0.01, "env %u Hz tau %.3f: power after attack and release is %.4f", rate, (double)tau, (double)e);
        }
    }
    /* level reading: a sine of amplitude A reads 20 log10 A (power envelope, 20 ms, steady state) */
    for (unsigned k = 0; k < 6u; ++k) {
        static const double amps[6] = {1.0, 0.5, 0.1, 0.01, 0.001, 1.5};
        static const double fr[6] = {100.0, 440.0, 1000.0, 3000.0, 9000.0, 250.0};
        unsigned rate = 48000u;
        float a = cfx_sm_coef(0.02f, rate), e = 0.0f;
        for (unsigned i = 0; i < 24000u; ++i) {
            float x = (float)(amps[k] * sin(6.283185307179586 * fr[k] * (double)i / (double)rate));
            cfx_env_run(&e, x * x, a, a);
        }
        double db = (double)cfx_dy_pow_to_db(e), want = 20.0 * log10(amps[k]);
        printf("level reading: sine %.0f Hz amplitude %.3f reads %.3f dB (true %.3f)\n", fr[k], amps[k], db, want);
        CFX_T_CHECK(fabs(db - want) < 0.3, "level reading %.0f Hz: %.3f dB for %.3f dB", fr[k], db, want);
    }
    /* pow_to_db accuracy against libm over 14 decades; silence reads very low */
    double worst = 0.0;
    for (int d = -130; d <= 10; ++d) {
        float e = (float)pow(10.0, (double)d / 10.0);
        double err = fabs((double)cfx_dy_pow_to_db(e) - (10.0 * log10(2.0 * (double)e)));
        if (err > worst) worst = err;
    }
    CFX_T_CHECK(worst < 0.01, "pow_to_db error %.5f dB", worst);
    CFX_T_CHECK(cfx_dy_pow_to_db(0.0f) < -300.0f, "pow_to_db(0) = %.1f", (double)cfx_dy_pow_to_db(0.0f));
}

static void test_comp_curve(void) {
    const float knee = 8.0f;
    for (unsigned mi = 0; mi < 4u; ++mi) {
        static const float ms[4] = {0.5f, 0.75f, 0.875f, 0.9f};
        float m = ms[mi];
        CFX_T_CHECK(cfx_dy_comp_gr(-4.0f, m, knee) == 0.0f, "comp: reduction below the knee");
        CFX_T_CHECK(cfx_dy_comp_gr(-100.0f, m, knee) == 0.0f, "comp: reduction far below");
        float at_top = cfx_dy_comp_gr(4.0f, m, knee);
        CFX_T_CHECK(fabsf(at_top - m * 4.0f) < 1.0e-5f, "comp: knee top %.5f vs %.5f", (double)at_top, (double)(m * 4.0f));
        CFX_T_CHECK(fabsf(cfx_dy_comp_gr(0.0f, m, knee) - m * knee / 8.0f) < 1.0e-5f, "comp: value at threshold");
        CFX_T_CHECK(fabsf(cfx_dy_comp_gr(30.0f, m, knee) - m * 30.0f) < 1.0e-4f, "comp: slope above the knee");
        float prev = 0.0f, worst_step = 0.0f;
        for (int i = -200; i <= 400; ++i) {
            float over = (float)i * 0.1f, gr = cfx_dy_comp_gr(over, m, knee);
            CFX_T_CHECK(gr + 1.0e-6f >= prev, "comp: not monotonic at %.1f dB", (double)over);
            if (gr - prev > worst_step) worst_step = gr - prev;
            prev = gr;
        }
        CFX_T_CHECK(worst_step <= m * 0.1f + 1.0e-4f, "comp: reduction jumps by %.4f dB per 0.1 dB", (double)worst_step);
        /* the output slope (1 - dGR/dover) above the knee is 1 / ratio */
        float slope = 1.0f - (cfx_dy_comp_gr(21.0f, m, knee) - cfx_dy_comp_gr(20.0f, m, knee));
        CFX_T_CHECK(fabsf(slope - (1.0f - m)) < 1.0e-4f, "comp: output slope %.4f, expected %.4f", (double)slope, (double)(1.0f - m));
    }
}

static void test_gate(void) {
    const unsigned rate = 48000u, hold_n = 480u;
    const float to = 1.0e-3f, tc = to * 0.39810717f, range = 0.1f;
    const float a_open = cfx_sm_coef(0.001f, rate), a_close = cfx_sm_coef(0.05f, rate);
    struct cfx_dy_gate g;
    cfx_dy_gate_init(&g);
    for (unsigned i = 0; i < 100u; ++i) cfx_dy_gate_step(&g, 1.0e-2f, to, tc, hold_n, range, a_open, a_close);
    CFX_T_CHECK(g.open && g.g == 1.0f, "gate: not open and unity above the threshold");
    /* hysteresis: between the two thresholds an open gate stays open, however long */
    for (unsigned i = 0; i < 5000u; ++i) cfx_dy_gate_step(&g, 6.0e-4f, to, tc, hold_n, range, a_open, a_close);
    CFX_T_CHECK(g.open && g.g == 1.0f, "gate: closed between the thresholds while open");
    /* hold: below the close threshold it stays open hold_n samples, then closes */
    unsigned i = 0;
    for (; i < hold_n - 5u; ++i) cfx_dy_gate_step(&g, 1.0e-4f, to, tc, hold_n, range, a_open, a_close);
    CFX_T_CHECK(g.open && g.g == 1.0f, "gate: closed after %u samples, hold is %u", i, hold_n);
    unsigned closed_at = 0;
    for (; i < hold_n + 40u; ++i) {
        cfx_dy_gate_step(&g, 1.0e-4f, to, tc, hold_n, range, a_open, a_close);
        if (!g.open && !closed_at) closed_at = i + 1u;
    }
    printf("gate: hold %u samples, closed after %u samples below the close threshold\n", hold_n, closed_at);
    CFX_T_CHECK(closed_at >= hold_n && closed_at <= hold_n + 3u, "gate: closes after %u samples, hold is %u", closed_at, hold_n);
    /* closing time constant: one tau after the close, the gain has covered 63 % of the way to the range */
    cfx_dy_gate_init(&g);
    g.open = 0u;
    g.g = 1.0f;
    for (unsigned k = 0; k < (unsigned)(0.05f * (float)rate + 0.5f); ++k) cfx_dy_gate_step(&g, 1.0e-4f, to, tc, hold_n, range, a_open, a_close);
    CFX_T_CHECK(fabsf(g.g - (range + (1.0f - range) * 0.36788f)) < 0.01f, "gate: gain %.4f one release time constant after closing, expected %.4f", (double)g.g,
                (double)(range + (1.0f - range) * 0.36788f));
    for (unsigned k = 0; k < 4u * rate; ++k) cfx_dy_gate_step(&g, 1.0e-4f, to, tc, hold_n, range, a_open, a_close);
    CFX_T_CHECK(g.g == range, "gate: closed gain %.7f is not exactly the range %.7f", (double)g.g, (double)range);
    /* a closed gate stays closed between the thresholds (hysteresis), opens above the open threshold */
    for (unsigned k = 0; k < 5000u; ++k) cfx_dy_gate_step(&g, 6.0e-4f, to, tc, hold_n, range, a_open, a_close);
    CFX_T_CHECK(!g.open && g.g == range, "gate: opened between the thresholds");
    for (unsigned k = 0; k < (unsigned)(0.001f * (float)rate + 0.5f); ++k) cfx_dy_gate_step(&g, 1.0e-2f, to, tc, hold_n, range, a_open, a_close);
    CFX_T_CHECK(g.open && fabsf(g.g - (range + (1.0f - range) * (1.0f - 0.36788f))) < 0.02f, "gate: gain %.4f one opening time constant after opening", (double)g.g);
    for (unsigned k = 0; k < rate / 10u; ++k) cfx_dy_gate_step(&g, 1.0e-2f, to, tc, hold_n, range, a_open, a_close);
    CFX_T_CHECK(g.g == 1.0f, "gate: reopened gain %.7f is not exactly 1", (double)g.g);
    /* range 1 makes the gate transparent for any input */
    cfx_dy_gate_init(&g);
    uint32_t seed = 3u;
    int exact = 1;
    for (unsigned k = 0; k < 200000u; ++k) {
        float e = 1.0e-3f * (cfx_rng_f(&seed) + 1.0f) * ((k >> 12) & 1u ? 10.0f : 0.001f);
        if (cfx_dy_gate_step(&g, e, to, tc, hold_n, 1.0f, a_open, a_close) != 1.0f) exact = 0;
    }
    CFX_T_CHECK(exact, "gate: range 1 is not transparent");
    /* chatter: a level wobbling +-2 dB around the open threshold. With hysteresis few state changes; without it many */
    for (unsigned variant = 0; variant < 2u; ++variant) {
        cfx_dy_gate_init(&g);
        unsigned flips = 0, prev = g.open;
        for (unsigned k = 0; k < 40000u; ++k) {
            float e = to * (1.0f + 0.25f * (float)sin(6.283185307179586 * (double)k / 150.0));
            cfx_dy_gate_step(&g, e, to, variant ? to : tc, 0u, range, a_open, a_close);
            if (g.open != prev) { ++flips; prev = g.open; }
        }
        printf("gate chatter: %s hysteresis: %u state changes in 40000 samples\n", variant ? "without" : "with", flips);
        if (!variant) CFX_T_CHECK(flips <= 2u, "gate: %u state changes with the 4 dB hysteresis", flips);
        else CFX_T_CHECK(flips > 50u, "gate: only %u state changes without hysteresis (test is not testing)", flips);
    }
}

static void test_ceiling_clean(void) {
    CFX_T_CHECK(cfx_dy_ceiling(0.0f) == 0.0f && cfx_dy_ceiling(0.7f) == 0.7f && cfx_dy_ceiling(-1.0f) == -1.0f && cfx_dy_ceiling(1.0f) == 1.0f, "ceiling: not identity up to 1");
    float prev = 1.0f, worst = 0.0f;
    for (int i = 1; i <= 4000; ++i) {
        float x = 1.0f + (float)i * 0.01f, y = cfx_dy_ceiling(x);
        CFX_T_CHECK(y >= prev - 1.0e-6f, "ceiling: not monotonic at %.2f", (double)x);
        CFX_T_CHECK(cfx_dy_ceiling(-x) == -y, "ceiling: not odd at %.2f", (double)x);
        if (y > worst) worst = y;
        prev = y;
    }
    CFX_T_CHECK(worst <= 1.5005f, "ceiling: reaches %.4f", (double)worst);
    CFX_T_CHECK(cfx_dy_ceiling(1000.0f) <= 1.5005f && cfx_dy_ceiling(-1.0e9f) >= -1.5005f, "ceiling: huge input not bounded");
    /* value and slope are continuous at 1 */
    float y1 = cfx_dy_ceiling(1.001f);
    CFX_T_CHECK(fabsf(y1 - 1.001f) < 1.0e-4f, "ceiling: kink at 1 (%.6f at 1.001)", (double)y1);
    /* sanitiser */
    /* the module-wide input rule (cfx_in_guard), fixed literals: NaN to 0, infinities and huge values to +-64 */
    CFX_T_CHECK(cfx_dy_clean((float)NAN) == 0.0f && cfx_dy_clean((float)INFINITY) == 64.0f && cfx_dy_clean(-(float)INFINITY) == -64.0f, "clean: NaN not zeroed or inf not clamped to +-64");
    CFX_T_CHECK(cfx_dy_clean(1.0e30f) == 64.0f && cfx_dy_clean(-1.0e30f) == -64.0f && cfx_dy_clean(64.5f) == 64.0f, "clean: huge not clamped");
    for (unsigned i = 0; i < 2000u; ++i) { /* one rule: the same value as cfx_in_guard for every sample that is not tiny */
        float v = ((float)(int)(i * 2654435761u % 20001u) - 10000.0f) * 0.01f;
        CFX_T_CHECK(cfx_dy_clean(v) == cfx_in_guard(v), "clean differs from cfx_in_guard at %g", (double)v);
    }
    CFX_T_CHECK(cfx_dy_clean(1.0e-25f) == 0.0f && cfx_dy_clean(-1.0e-25f) == 0.0f, "clean: tiny value not flushed");
    CFX_T_CHECK(cfx_dy_clean(0.123456f) == 0.123456f && cfx_dy_clean(-63.5f) == -63.5f, "clean: normal values changed");
}

int main(void) {
    test_split();
    test_env();
    test_comp_curve();
    test_gate();
    test_ceiling_clean();
    return cfx_t_done("test_cfx_dynamics");
}
