/* Tests of ECHO (cfx_echo.h) on the shared tape core: conformance, control curves, delay-time accuracy at every rate, tail length
 * versus feedback, ring-out after COLOR returns to the centre, time glide (pitch bend without clicks), hold over ten minutes
 * of audio, stability beyond unity feedback, stereo independence, mono, extremes, CPU, listening renders (CFX_LISTEN_DIR). */
#define _POSIX_C_SOURCE 200809L
#include "test_cfx_edj_common.h"

static const struct cfx_t_ev base_none[1] = {{0, CFX_P_COLOR, 0.5f}};
static const struct edj_cfg cfg = {CFX_ECHO, "echo", base_none, 1u, 1.5};

/* The design numbers of params/echo.md, written here independently of cfx_echo.h: a changed table in the effect must fail a test. */
static const double ref_time[] = {0.00, 0.060, 0.25, 0.190, 0.50, 0.375, 0.75, 0.620, 1.00, 0.950};  /* PARAM -> seconds */
static const double ref_fb[] = {0.00, 0.00, 0.50, 0.50, 0.85, 0.92, 1.00, 1.04};                      /* FEEDBACK -> loop gain */
static const double ref_level[] = {0.00, 0.00, 0.25, 0.25, 0.50, 1.00, 1.00, 1.80};                  /* LEVEL -> return gain */
static const double ref_send[] = {0.00, 0.00, 0.02, 0.06, 0.20, 0.32, 0.50, 0.62, 1.00, 0.95};       /* |colour| -> send */

static double echo_seconds(float param) { return edj_pwl(ref_time, 5u, (double)param); }
/* Loop magnitude of Echo at frequency f for the colour b (-1 .. 1): high-pass 90 Hz x 2^(1.6 b), low-pass 5 kHz x 2^b (params/echo.md). */
static double echo_loop(double f, unsigned rate, double b) { return edj_loop_mag(f, rate, 90.0 * pow(2.0, 1.6 * b), 5000.0 * pow(2.0, b), 0.0); }


/* An impulse comes back at the delay time, at every rate, for the whole PARAM range. */
static void test_time_accuracy(void) {
    static const unsigned rates[] = {22050u, 44100u, 48000u, 88200u, 96000u};
    static const float params[] = {0.0f, 0.1f, 0.25f, 0.5f, 0.75f, 0.9f, 1.0f};
    double worst = 0.0;
    for (unsigned r = 0; r < 5u; ++r) {
        for (unsigned k = 0; k < sizeof params / sizeof params[0]; ++k) {
            unsigned n = rates[r] * 2u;
            memset(edj_in[0], 0, (size_t)n * sizeof(float));
            memset(edj_in[1], 0, (size_t)n * sizeof(float));
            edj_in[0][100] = 0.5f;
            edj_in[1][100] = 0.5f;
            struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, params[k]}, {0, CFX_P_FEEDBACK, 0.0f}};
            edj_run(CFX_ECHO, rates[r], ev, 3u, n, 512u);
            unsigned at = 0;
            float best = 0.0f;
            for (unsigned i = 200; i < n; ++i) {
                float v = fabsf(edj_out[0][i] - edj_in[0][i]);
                if (v > best) { best = v; at = i; }
            }
            double want = echo_seconds(cfx_param_canon(params[k])) * (double)rates[r] + 100.0;
            double err = (double)at - want;
            if (fabs(err) > worst) worst = fabs(err);
            CFX_T_CHECK(fabs(err) <= 2.0, "echo %u Hz PARAM %.2f: first repeat at %u, expected %.1f (error %.1f samples)", rates[r], (double)params[k], at, want, err);
        }
    }
    printf("echo delay time accuracy: worst |error| %.1f samples over 5 rates x 7 times (peak of the filtered repeat, loop filter group delay included)\n", worst);
}

/* Tail length versus feedback: sine burst, peak of each repeat, ratio to the next, time to -60 dB. */
static void test_tail_vs_feedback(void) {
    const unsigned rate = 48000u, n = 40u * rate;
    static const float fbs[] = {0.25f, 0.5f, 0.7f, 0.8f};
    const double T = echo_seconds(0.5);
    double prev_t60 = 0.0;
    for (unsigned k = 0; k < sizeof fbs / sizeof fbs[0]; ++k) {
        for (unsigned i = 0; i < n; ++i) edj_in[0][i] = edj_in[1][i] = 0.0f;
        for (unsigned i = 0; i < rate / 10u; ++i) edj_in[0][i] = edj_in[1][i] = 0.1f * (float)sin(6.283185307179586 * 300.0 * (double)i / (double)rate);
        struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, 0.0f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_FEEDBACK, fbs[k]}, {0, CFX_P_X1, 0.5f}};
        edj_run(CFX_ECHO, rate, ev, 4u, n, 512u);
        double g = edj_pwl(ref_fb, 4u, (double)fbs[k]);
        double p1 = 0, ratio_sum = 0.0;
        unsigned t60 = 0, nr = 0;
        double first = 0.0;
        for (unsigned r = 1; r < 400u; ++r) {
            unsigned a = (unsigned)((double)r * T * rate) - rate / 100u, b = a + (unsigned)(0.12 * rate);
            if (b >= n) break;
            double pk = 0.0;
            for (unsigned i = a; i < b; ++i) {
                double v = fabs((double)edj_out[0][i] - (double)edj_in[0][i]);
                if (v > pk) pk = v;
            }
            if (r == 1u) first = pk;
            else if (p1 > 0.0 && r <= 6u) { ratio_sum += pk / p1; ++nr; }
            if (!t60 && r > 1u && pk < first * 0.001) t60 = r;
            p1 = pk;
        }
        double ratio = nr ? ratio_sum / (double)nr : 0.0;
        double t60s = t60 ? (double)t60 * T : 1e9;
        double pred = g < 1.0 ? -3.0 / log10(g) * T : 1e9;
        printf("echo tail: FEEDBACK %.2f -> loop gain %.3f, repeat ratio %.3f (expected about %.3f), -60 dB after %.1f s (ideal %.1f s)\n", (double)fbs[k], g, ratio, g, t60s, pred);
        CFX_T_CHECK(fabs(ratio - g) < 0.06, "echo FEEDBACK %.2f: repeat ratio %.3f vs loop gain %.3f", (double)fbs[k], ratio, g);
        CFX_T_CHECK(t60s > prev_t60, "echo: tail does not lengthen with feedback (%.1f s after %.1f s)", t60s, prev_t60);
        CFX_T_CHECK(t60s < 1.25 * pred + 2.0 * T && t60s > 0.7 * pred - 2.0 * T, "echo FEEDBACK %.2f: -60 dB after %.1f s, ideal %.1f s", (double)fbs[k], t60s, pred);
        prev_t60 = t60s;
    }
}

/* COLOR back to the centre: the repeats ring out and decay, then it is dry; a reset clears it at once. */
static void test_ring_out(void) {
    const unsigned rate = 48000u, n = 14u * rate;
    cfx_t_gen_noise(edj_in[0], n, 0.5f, 55u);
    cfx_t_gen_noise(edj_in[1], n, 0.5f, 56u);
    for (unsigned i = rate; i < n; ++i) edj_in[0][i] = edj_in[1][i] = 0.0f; /* 1 s of noise, then silence */
    struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, 0.9f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_FEEDBACK, 0.5f}, {rate, CFX_P_COLOR, 0.5f}};
    edj_run(CFX_ECHO, rate, ev, 4u, n, 300u);
    double r1 = edj_rms(edj_out[0], rate + rate / 10u, rate + rate / 2u), r2 = edj_rms(edj_out[0], 2u * rate, 3u * rate), r3 = edj_rms(edj_out[0], 5u * rate, 6u * rate);
    float last = edj_peak(edj_out[0], 12u * rate, n);
    printf("echo ring-out: rms 0.1-0.5 s after COLOR returns %.4f, 1-2 s %.5f, 4-5 s %.6f, peak after 11 s %.2g\n", r1, r2, r3, (double)last);
    CFX_T_CHECK(r1 > 0.02, "echo: the repeats are cut when COLOR returns to the centre (rms %.4f)", r1);
    CFX_T_CHECK(r2 < r1 && r3 < r2, "echo: the tail does not decay");
    CFX_T_CHECK(last == 0.0f || last < 1.0e-6f, "echo: not dry after the tail (%.3g)", (double)last);
    /* the first sample after the colour moves is continuous: no cut of the running repeat */
    float step = fabsf(edj_out[0][rate + 1] - edj_out[0][rate]);
    CFX_T_CHECK(step < 0.3f, "echo: step %.3f when COLOR returns to the centre", (double)step);
}

/* Time glide: the repeats bend in pitch (down when the time grows, up when it shrinks), smoothly, then settle. */
static void test_glide_pitch(void) {
    const unsigned rate = 48000u, n = 9u * rate;
    for (int dir = 0; dir < 2; ++dir) {
        float p0 = dir ? 0.70f : 0.30f, p1 = dir ? 0.30f : 0.70f;
        cfx_t_gen_sine(edj_in[0], n, 1000.0, rate, 0.2f);
        cfx_t_gen_sine(edj_in[1], n, 1000.0, rate, 0.2f);
        struct cfx_t_ev ev[5] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, p0}, {4u * rate, CFX_P_PARAM, p1}, {0, CFX_P_X1, 0.5f}};
        /* events must be sorted */
        struct cfx_t_ev s[5] = {ev[0], ev[1], ev[2], ev[4], ev[3]};
        edj_run(CFX_ECHO, rate, s, 5u, n, 225u);
        for (unsigned i = 0; i < n; ++i) edj_aux[0][i] = edj_out[0][i] - edj_in[0][i];
        double fmin_ = 1e9, fmax_ = 0.0;
        double worst_click = 0.0;
        for (unsigned w = 4u * rate; w + 4800u < 8u * rate; w += 2400u) {
            double f = edj_freq(edj_aux[0], w, w + 4800u, rate);
            if (f > 0.0 && f < fmin_) fmin_ = f;
            if (f > fmax_) fmax_ = f;
            double cr = edj_click_ratio(edj_aux[0], w, w + 4800u, dir ? 1000.0 * (1.0 + CFX_ECHO_VMAX) : 1000.0, rate);
            if (cr > worst_click) worst_click = cr;
        }
        double fsettled = edj_freq(edj_aux[0], 8u * rate, 9u * rate, rate);
        double fbefore = edj_freq(edj_aux[0], 3u * rate, 4u * rate - 2400u, rate);
        printf("echo time glide %s (%.2f s -> %.2f s): repeat pitch before %.1f Hz, during %.1f .. %.1f Hz, settled %.2f Hz, worst click ratio %.2f\n", dir ? "shorter" : "longer",
               echo_seconds(p0), echo_seconds(p1), fbefore, fmin_, fmax_, fsettled, worst_click);
        CFX_T_CHECK(fabs(fbefore - 1000.0) < 1.0 && fabs(fsettled - 1000.0) < 1.0, "echo glide: pitch not restored (%.2f, %.2f)", fbefore, fsettled);
        /* the speed limit 0.45 (params/echo.md): the repeats bend to 1 - 0.45 = 0.55x down and 1.45x up; measured 549.8 and 1450.3 Hz */
        if (dir == 0) CFX_T_CHECK(fmin_ > 535.0 && fmin_ < 565.0, "echo glide: pitch bend down to %.1f Hz, design 550", fmin_);
        else CFX_T_CHECK(fmax_ > 1435.0 && fmax_ < 1465.0, "echo glide: pitch bend up to %.1f Hz, design 1450", fmax_);
        CFX_T_CHECK(worst_click < 1.2, "echo glide: click ratio %.2f (re the highest pitch reached)", worst_click);
    }
}


/* Send curve, return level and loop gain measured on sine bursts and compared with numbers written from params/echo.md and with the
 * loop filters' analytic response: a changed table, filter corner, colour feedback or level curve fails here. */
static void test_measured_curves(void) {
    const unsigned rate = 48000u;
    static const double T = 0.375;
    double pk[8];
    /* first repeat = amp x send(|colour|) x return(LEVEL 0.5 = 1) x one pass through the loop filters */
    static const int codes[] = {255, 224, 192, 160, 140, 0, 32, 64, 100};
    for (unsigned c = 0; c < sizeof codes / sizeof codes[0]; ++c) {
        const double b = edj_bip(codes[c]), n = fabs(b);
        struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, cfx_ctl8_norm(codes[c])}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, 0.5f}};
        edj_burst_peaks(CFX_ECHO, rate, ev, 3u, 300.0, 0.1f, T, 1u, pk);
        const double want = 0.1 * edj_pwl(ref_send, 5u, n) * echo_loop(300.0, rate, b);
        printf("echo send: colour code %3d -> first repeat %.5f, design %.5f\n", codes[c], pk[0], want);
        CFX_T_CHECK(fabs(pk[0] / want - 1.0) < 0.04, "echo send at colour code %d: first repeat %.5f vs design %.5f", codes[c], pk[0], want);
    }
    /* return level (LEVEL) */
    static const float lv[] = {0.0f, 0.25f, 0.375f, 0.5f, 0.75f, 1.0f};
    for (unsigned k = 0; k < sizeof lv / sizeof lv[0]; ++k) {
        struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_LEVEL, lv[k]}};
        edj_burst_peaks(CFX_ECHO, rate, ev, 4u, 300.0, 0.1f, T, 1u, pk);
        const double want = 0.1 * 0.95 * edj_pwl(ref_level, 4u, (double)lv[k]) * echo_loop(300.0, rate, 1.0);
        printf("echo level: LEVEL %.3f -> first repeat %.5f, design %.5f\n", (double)lv[k], pk[0], want);
        CFX_T_CHECK(fabs(pk[0] - want) < 0.04 * want + 1.0e-6, "echo LEVEL %.3f: first repeat %.5f vs design %.5f", (double)lv[k], pk[0], want);
    }
    /* loop gain: repeat ratio = loop gain x loop filters, at three frequencies (the high-pass, the low-pass and the middle), both colour sides
     * (the right side adds 0.10 x colour to the loop gain), small signal so the saturator is linear */
    static const float fbs[] = {0.25f, 0.5f, 0.7f, 0.85f, 1.0f};
    static const double freqs_side[2][3] = {{100.0, 300.0, 3000.0}, {300.0, 1000.0, 6000.0}}; /* the right side's 273 Hz high-pass would smear a 100 Hz burst */
    for (unsigned side = 0; side < 2u; ++side) {
        const int code = side ? 255 : 0;
        const double b = edj_bip(code);
        const double *freqs = freqs_side[side];
        for (unsigned k = 0; k < sizeof fbs / sizeof fbs[0]; ++k) {
            for (unsigned fi = 0; fi < 3u; ++fi) {
                struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, cfx_ctl8_norm(code)}, {0, CFX_P_FEEDBACK, fbs[k]}, {0, CFX_P_PARAM, 0.5f}};
                edj_burst_peaks(CFX_ECHO, rate, ev, 3u, freqs[fi], 0.03f, T, 5u, pk);
                const double g = edj_pwl(ref_fb, 4u, (double)fbs[k]) + (b > 0.0 ? 0.10 * b : 0.0);
                const double want = g * echo_loop(freqs[fi], rate, b);
                const double got = edj_ratio(pk, 1u, 4u);
                CFX_T_CHECK(fabs(got - want) < 0.03 * want + 0.005, "echo FEEDBACK %.2f colour code %d at %.0f Hz: repeat ratio %.4f vs design %.4f", (double)fbs[k], code, freqs[fi], got, want);
                if (fi == 0u && (k == 2u || k == 4u)) printf("echo loop gain: colour code %d FEEDBACK %.2f at %.0f Hz: repeat ratio %.4f, design %.4f\n", code, (double)fbs[k], freqs[fi], got, want);
            }
        }
    }
}

/* X0 spreads the right channel's time by 2^(0.8 (x - 0.5)); measured on impulses. */
static void test_spread(void) {
    const unsigned rate = 48000u, n = 2u * rate;
    static const float xs[] = {0.0f, 0.25f, 0.5f, 0.75f, 1.0f};
    for (unsigned k = 0; k < sizeof xs / sizeof xs[0]; ++k) {
        memset(edj_in[0], 0, (size_t)n * sizeof(float));
        memset(edj_in[1], 0, (size_t)n * sizeof(float));
        edj_in[0][100] = edj_in[1][100] = 0.5f;
        struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_X0, xs[k]}};
        edj_run(CFX_ECHO, rate, ev, 4u, n, 480u);
        unsigned at[2] = {0, 0};
        for (unsigned ch = 0; ch < 2u; ++ch) {
            float best = 0.0f;
            for (unsigned i = 200; i < n; ++i) {
                float v = fabsf(edj_out[ch][i] - edj_in[ch][i]);
                if (v > best) { best = v; at[ch] = i; }
            }
        }
        const double ratio = ((double)at[1] - 100.0) / ((double)at[0] - 100.0), want = pow(2.0, 0.8 * ((double)xs[k] - 0.5));
        printf("echo spread: X0 %.2f -> right / left time %.4f, design %.4f\n", (double)xs[k], ratio, want);
        CFX_T_CHECK(fabs(ratio / want - 1.0) < 0.006, "echo X0 %.2f: right / left time %.4f vs design %.4f", (double)xs[k], ratio, want);
    }
}

/* Wow and flutter depth at X1 = 1: wow 0.45 ms at 0.6 Hz, flutter 1/7.5 of it (params/echo.md); half at 0.75; none at or below 0.5. Read
 * from the effect's coefficient block (the depth in samples). */
static void test_wow_depth(void) {
    const unsigned rate = 48000u;
    static const float xs[] = {0.0f, 0.5f, 0.75f, 1.0f};
    static const double want_ms[] = {0.0, 0.0, 0.225, 0.45};
    for (unsigned k = 0; k < 4u; ++k) {
        struct cfx_processor *p = edj_make(CFX_ECHO, 0, rate, 2u);
        if (!p) return;
        const struct cfx_echo *e = (const struct cfx_echo *)p;
        cfx_set_parameter(p, CFX_P_X1, xs[k]);
        static float z[4800];
        const float *in[2] = {z, z};
        float *out[2] = {edj_aux[0], edj_aux[1]};
        cfx_process(p, in, out, 4800u);
        const double want = want_ms[k] * 0.001 * (double)rate;
        printf("echo wow: X1 %.2f -> depth %.3f samples (design %.3f), flutter %.3f\n", (double)xs[k], (double)e->q.wow, want, (double)e->q.flut);
        CFX_T_CHECK(fabs((double)e->q.wow - want) < 0.01 * want + 1.0e-9, "echo X1 %.2f: wow depth %.4f samples vs %.4f", (double)xs[k], (double)e->q.wow, want);
        CFX_T_CHECK(fabs((double)e->q.flut - want / 7.5) < 0.01 * want / 7.5 + 1.0e-9, "echo X1 %.2f: flutter depth %.4f samples vs %.4f", (double)xs[k], (double)e->q.flut, want / 7.5);
        CFX_T_CHECK(fabs((double)e->q.wow_inc * rate - 0.6) < 1.0e-4 && fabs((double)e->q.flut_inc * rate - 6.8) < 1.0e-3, "echo wow / flutter rates %.3f / %.3f Hz", (double)e->q.wow_inc * rate, (double)e->q.flut_inc * rate);
    }
}


/* The send smoother (30 ms): a colour step from the centre to full, the wet envelope at the output rises as 1 - exp(-t / 30 ms)
 * after the shortest delay (60 ms) has passed. */
static void test_send_smoothing(void) {
    const unsigned rate = 48000u, n = rate;
    const unsigned t0 = rate / 5u;
    cfx_t_gen_sine(edj_in[0], n, 300.0, rate, 0.2f);
    cfx_t_gen_sine(edj_in[1], n, 300.0, rate, 0.2f);
    struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, 0.5f}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, 0.0f}, {t0, CFX_P_COLOR, 1.0f}};
    edj_run(CFX_ECHO, rate, ev, 4u, n, 300u);
    const double fin = 0.2 * 0.95 * echo_loop(300.0, rate, 1.0);
    static const double ms[] = {10.0, 30.0, 60.0, 120.0};
    for (unsigned k = 0; k < 4u; ++k) {
        unsigned a = t0 + (unsigned)(0.060 * rate) + (unsigned)(ms[k] * 0.001 * rate); /* the window of one 300 Hz cycle at that moment */
        double pk = 0.0;
        for (unsigned i = a; i < a + 160u; ++i) {
            double v = fabs((double)edj_out[0][i] - (double)edj_in[0][i]);
            if (v > pk) pk = v;
        }
        const double want = fin * (1.0 - exp(-(ms[k] + 1.7) / 30.0)); /* the window's centre is 1.7 ms later */
        printf("echo send smoothing: %.0f ms after the step the wet envelope is %.4f (design %.4f of the final %.4f)\n", ms[k], pk, want, fin);
        CFX_T_CHECK(fabs(pk - want) < 0.08 * fin, "echo send smoothing at %.0f ms: %.4f vs %.4f", ms[k], pk, want);
    }
}

/* Ten minutes of audio with hold on: the loop neither decays nor grows. */
static void test_hold_ten_minutes(void) {
    const unsigned rate = 48000u;
    struct cfx_processor *p = edj_make(CFX_ECHO, 0, rate, 2u);
    if (!p) return;
    const unsigned musicn = 8u * rate;
    edj_music(edj_in[0], edj_in[1], musicn, rate);
    cfx_set_parameter(p, CFX_P_COLOR, 0.8f);
    cfx_set_parameter(p, CFX_P_PARAM, 0.37f); /* a fractional delay: hold rounds it to whole samples */
    cfx_set_parameter(p, CFX_P_FEEDBACK, 0.6f);
    cfx_set_parameter(p, CFX_P_X1, 1.0f); /* wow and flutter on: hold must fade them out */
    const unsigned T = (unsigned)(echo_seconds(cfx_param_canon(0.37f)) * rate + 0.5);
    const unsigned win = (unsigned)(10u * rate / T) * T; /* whole loop periods, about 10 s */
    unsigned pos = 0, done = 0;
    double rms_hist[64];
    unsigned nw = 0;
    double e = 0.0, level_before = 0.0, level_after = 0.0, worst_step = 0.0;
    float peak = 0.0f, prev_wet = 0.0f;
    const unsigned engage = 6u * rate, total = 60u * 10u * rate + 8u * rate;
    unsigned wcount = 0;
    float wetbuf[225];
    while (done < total) {
        if (done == engage) cfx_set_parameter(p, CFX_P_HOLD, 1.0f);
        unsigned blk = 225u;
        const float *in[2] = {edj_in[0] + pos, edj_in[1] + pos};
        float *out[2] = {edj_out[0], edj_out[1]};
        if (pos + blk > musicn) blk = musicn - pos;
        cfx_process(p, in, out, blk);
        for (unsigned i = 0; i < blk; ++i) {
            float wet = edj_out[0][i] - in[0][i];
            wetbuf[i % 225u] = wet;
            double a = fabs((double)(wet - prev_wet));
            prev_wet = wet;
            unsigned t = done + i;
            if (t >= engage - rate && t < engage) level_before += (double)wet * wet;
            if (t >= engage + rate / 2u && t < engage + rate / 2u + rate) level_after += (double)wet * wet;
            if (t >= engage + 8u * rate) { /* settled: whole-period windows */
                e += (double)wet * wet;
                if (cfx_absf(wet) > peak) peak = cfx_absf(wet);
                if (++wcount == win) {
                    if (nw < 64u) rms_hist[nw++] = sqrt(e / (double)win);
                    e = 0.0;
                    wcount = 0;
                }
            }
            if (t >= engage && t < engage + 2u * rate && a > worst_step) worst_step = a;
        }
        done += blk;
        pos += blk;
        if (pos >= musicn) pos = 0;
    }
    double dev = 0.0;
    for (unsigned w = 1; w < nw; ++w) {
        double d = fabs(rms_hist[w] - rms_hist[0]) / rms_hist[0];
        if (d > dev) dev = d;
    }
    double surge = sqrt(level_after / (double)rate) / sqrt(level_before / (double)rate);
    printf("echo hold: %u windows of %.2f s, wet rms first %.6f last %.6f, worst relative deviation %.3g, peak %.4f; level 0.5 s after engage / 1 s before: %.3f\n", nw,
           (double)win / (double)rate, rms_hist[0], rms_hist[nw - 1u], dev, (double)peak, surge);
    CFX_T_CHECK(nw >= 59u, "echo hold: only %u windows", nw);
    CFX_T_CHECK(dev < 1.0e-4, "echo hold changes the level over ten minutes (deviation %.3g)", dev);
    CFX_T_CHECK(rms_hist[0] > 0.01, "echo hold: frozen loop is silent (%.5f)", rms_hist[0]);
    CFX_T_CHECK(surge < 1.6 && surge > 0.4, "echo hold: level jumps by %.2f when hold engages", surge);
    (void)wetbuf;
    /* hold off again: no surge above the held level, then it decays */
    cfx_set_parameter(p, CFX_P_HOLD, 0.0f);
    float rel_peak = 0.0f;
    for (unsigned b = 0; b < 40u * rate / 225u; ++b) {
        float z[225] = {0};
        const float *zin[2] = {z, z};
        float *out[2] = {edj_aux[0], edj_aux[1]};
        cfx_process(p, zin, out, 225u);
        if (b < 3u * rate / 225u) {
            float m = cfx_t_maxabs(edj_aux[0], 225u);
            if (m > rel_peak) rel_peak = m;
        }
    }
    float tail_last = cfx_t_maxabs(edj_aux[0], 225u);
    printf("echo hold release: peak in the first 3 s %.4f (held peak %.4f), level after 40 s %.2g\n", (double)rel_peak, (double)peak, (double)tail_last);
    CFX_T_CHECK(rel_peak < 1.5f * peak, "echo hold release surges: %.4f vs held %.4f", (double)rel_peak, (double)peak);
    CFX_T_CHECK(tail_last < 1.0e-4f, "echo: tail does not decay after hold release (%.3g)", (double)tail_last);
}

/* Feedback far beyond unity: bounded, finite, the self-oscillation level is limited. */
static void test_stability(void) {
    const unsigned rate = 48000u, n = 40u * rate;
    cfx_t_gen_noise(edj_in[0], n, 0.8f, 61u);
    cfx_t_gen_noise(edj_in[1], n, 0.8f, 62u);
    for (unsigned i = 4u * rate; i < n; ++i) edj_in[0][i] = edj_in[1][i] = 0.0f;
    struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 1.0f}, {0, CFX_P_PARAM, 0.2f}, {0, CFX_P_LEVEL, 1.0f}};
    edj_run(CFX_ECHO, rate, ev, 4u, n, 512u);
    struct cfx_t_stat s = cfx_t_stat_of(edj_out[0], n);
    float held = edj_peak(edj_out[0], 30u * rate, n);
    printf("echo feedback 1.0 (+colour 0.10 = loop gain %.2f): peak %.3f, self-oscillation level after 26 s of silence %.3f, rms %.3f\n", 1.04 + 0.10, (double)s.peak, (double)held,
           edj_rms(edj_out[0], 30u * rate, n));
    CFX_T_CHECK(s.nonfinite == 0u && s.denormal == 0u, "echo unity feedback: non-finite or denormal samples");
    CFX_T_CHECK(s.peak < 4.0f && held < 3.0f, "echo unity feedback: unbounded (peak %.3f, held %.3f)", (double)s.peak, (double)held);
    /* loop gain 1.14 against a 1.2 saturator ceiling: the oscillation level is a design number (measured once: 1.396); a lower loop gain
     * (the 1.04 endpoint) or another ceiling moves it far outside this band */
    CFX_T_CHECK(held > 1.2f && held < 1.6f, "echo unity feedback: self-oscillation level %.3f outside the measured 1.2 .. 1.6 band", (double)held);
}

static void render(const char *name, const struct cfx_t_ev *ev, unsigned nev) {
    const unsigned rate = 48000u, n = 8u * rate;
    edj_music(edj_in[0], edj_in[1], n, rate);
    edj_run(CFX_ECHO, rate, ev, nev, n, 225u);
    char label[64];
    snprintf(label, sizeof label, "echo-%s", name);
    edj_report(label, edj_out[0], edj_out[1], edj_in[0], n, rate);
    edj_wav(label, edj_out[0], edj_out[1], n, rate);
}

static void test_renders(void) {
    const unsigned rate = 48000u;
    printf("listening renders (8 s music-like input, 48 kHz):\n");
    {
        struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, 0.5f}};
        render("centre", ev, 1u);
        /* the centre render must be the input, bit for bit */
        float d = cfx_t_maxdiff(edj_out[0], edj_in[0], 8u * rate);
        CFX_T_CHECK(d == 0.0f, "echo centre render differs from the input by %.3g", (double)d);
    }
    { struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, 0.0f}}; render("min", ev, 1u); }
    { struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, 1.0f}}; render("max", ev, 1u); }
    {
        static struct cfx_t_ev ev[200];
        unsigned k = 0;
        for (unsigned i = 0; i < 160u; ++i) { /* 0 -> 1 -> 0 over 8 s */
            float t = (float)i / 159.0f;
            ev[k++] = (struct cfx_t_ev){(uint64_t)i * (8u * rate / 160u), CFX_P_COLOR, t < 0.5f ? 2.0f * t : 2.0f - 2.0f * t};
        }
        render("sweep", ev, k);
    }
    { struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 0.85f}, {0, CFX_P_PARAM, 0.12f}}; render("param-short", ev, 2u); }
    { struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 0.85f}, {0, CFX_P_PARAM, 0.92f}}; render("param-long", ev, 2u); }
    { struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 0.15f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_FEEDBACK, 0.88f}}; render("dark-feedback", ev, 3u); }
    {
        static struct cfx_t_ev ev[100];
        unsigned k = 0;
        ev[k++] = (struct cfx_t_ev){0, CFX_P_COLOR, 0.8f};
        ev[k++] = (struct cfx_t_ev){0, CFX_P_PARAM, 0.5f};
        ev[k++] = (struct cfx_t_ev){(uint64_t)rate / 2u + 480u, CFX_P_HOLD, 1.0f}; /* just after the kick at 0.5 s: the transient is in the loop */
        ev[k++] = (struct cfx_t_ev){(uint64_t)5u * rate, CFX_P_HOLD, 0.0f};
        render("hold", ev, k);
        /* the held loop repeats the captured bar: the output must be periodic with the loop length */
        unsigned T = (unsigned)(echo_seconds(0.5) * rate + 0.5);
        double diff = 0.0, ref = 0.0;
        for (unsigned i = 2u * rate; i < 2u * rate + 20000u; ++i) {
            double wa = (double)edj_out[0][i] - (double)edj_in[0][i], wb = (double)edj_out[0][i + T] - (double)edj_in[0][i + T];
            diff += (wa - wb) * (wa - wb);
            ref += wa * wa;
        }
        printf("  hold render: wet periodic with the loop (relative difference one loop later %.2g)\n", sqrt(diff / (ref + 1e-30)));
        CFX_T_CHECK(sqrt(diff / (ref + 1e-30)) < 1.0e-3, "echo hold render is not periodic with the loop");
    }
    {
        static struct cfx_t_ev ev[100];
        unsigned k = 0;
        ev[k++] = (struct cfx_t_ev){0, CFX_P_COLOR, 0.85f};
        for (unsigned i = 0; i < 80u; ++i) ev[k++] = (struct cfx_t_ev){(uint64_t)i * (8u * rate / 80u), CFX_P_PARAM, 0.15f + 0.7f * (float)i / 79.0f};
        render("timebend", ev, k);
    }
    { struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 0.85f}, {0, CFX_P_X1, 1.0f}, {0, CFX_P_X0, 0.9f}}; render("wow-spread", ev, 3u); }
}

/* ---- mutation-hardening tests: numbers written from params/echo.md, never read from cfx_echo.h ---- */

/* The control tables at their targets, on a fine grid that includes every breakpoint: delay time (PARAM and its alias TIME), loop gain,
 * return gain and send, to 1e-5 relative. A few percent of error in one table entry hides inside the burst-level tolerances above. */
static void test_tables_exact(void) {
    static const unsigned rates[] = {44100u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r) {
        struct cfx_processor *p = edj_make(CFX_ECHO, 0, rates[r], 2u);
        if (!p) return;
        const struct cfx_echo *e = (const struct cfx_echo *)p;
        const double dmax = (double)e->q.dmax;
        for (int code = 0; code <= 255; ++code) {
            cfx_set_parameter(p, CFX_P_PARAM, cfx_ctl8_norm(code));
            const double want = fmin(fmax(echo_seconds(cfx_param_canon(cfx_ctl8_norm(code))) * (double)rates[r], 8.0), dmax);
            CFX_T_CHECK(fabs(e->st[0].dt - want) <= 2.0e-5 * want, "echo %u Hz PARAM code %d: delay target %.4f samples, design %.4f", rates[r], code, e->st[0].dt, want);
            cfx_set_parameter(p, CFX_P_TIME, cfx_ctl8_norm(code));
            CFX_T_CHECK(fabs(e->st[0].dt - want) <= 2.0e-5 * want, "echo %u Hz TIME code %d: delay target %.4f samples, design %.4f", rates[r], code, e->st[0].dt, want);
        }
    }
    struct cfx_processor *p = edj_make(CFX_ECHO, 0, 48000u, 2u);
    if (!p) return;
    const struct cfx_echo *e = (const struct cfx_echo *)p;
    for (int k = 0; k <= 40; ++k) {
        const float x = (float)k / 40.0f;
        cfx_set_parameter(p, CFX_P_FEEDBACK, x);
        double want = edj_pwl(ref_fb, 4u, (double)x);
        CFX_T_CHECK(fabs((double)e->sm_fb.t - want) <= 1.0e-5 * (want + 0.01), "echo FEEDBACK %.3f: loop gain %.5f, design %.5f", (double)x, (double)e->sm_fb.t, want);
        cfx_set_parameter(p, CFX_P_LEVEL, x);
        want = edj_pwl(ref_level, 4u, (double)x);
        CFX_T_CHECK(fabs((double)e->sm_ret.t - want) <= 1.0e-5 * (want + 0.01), "echo LEVEL %.3f: return gain %.5f, design %.5f", (double)x, (double)e->sm_ret.t, want);
    }
    cfx_set_parameter(p, CFX_P_FEEDBACK, 0.5f);
    for (int code = 0; code <= 255; ++code) {
        cfx_set_parameter(p, CFX_P_COLOR, cfx_ctl8_norm(code));
        const double b = edj_bip(code), want = edj_pwl(ref_send, 5u, fabs(b));
        CFX_T_CHECK(fabs((double)e->sm_send.t - want) <= 1.0e-5 * (want + 0.01), "echo colour code %d: send %.5f, design %.5f", code, (double)e->sm_send.t, want);
        const double fbc = edj_pwl(ref_fb, 4u, 0.5) + (b > 0.0 ? 0.10 * b : 0.0);
        CFX_T_CHECK(fabs((double)e->sm_fb.t - fbc) <= 1.0e-5, "echo colour code %d: loop gain %.5f, design %.5f (right side adds 0.10 x colour)", code, (double)e->sm_fb.t, fbc);
    }
}

/* Smoother times of params/echo.md: send 30 ms, loop gain 50 ms, return 30 ms, hold 40 ms, filters and wow 60 ms. */
static void test_smoother_times(void) {
    edj_t_smoother("echo send", CFX_ECHO, offsetof(struct cfx_echo, sm_send), CFX_P_COLOR, 0.5f, 1.0f, 30.0);
    edj_t_smoother("echo loop gain", CFX_ECHO, offsetof(struct cfx_echo, sm_fb), CFX_P_FEEDBACK, 0.5f, 1.0f, 50.0);
    edj_t_smoother("echo return", CFX_ECHO, offsetof(struct cfx_echo, sm_ret), CFX_P_LEVEL, 0.5f, 1.0f, 30.0);
    edj_t_smoother("echo hold", CFX_ECHO, offsetof(struct cfx_echo, sm_hold), CFX_P_HOLD, 0.0f, 1.0f, 40.0);
    edj_t_smoother("echo loop low-pass", CFX_ECHO, offsetof(struct cfx_echo, sm_lp), CFX_P_COLOR, 0.5f, 1.0f, 60.0);
    edj_t_smoother("echo loop high-pass", CFX_ECHO, offsetof(struct cfx_echo, sm_hp), CFX_P_COLOR, 0.5f, 1.0f, 60.0);
    edj_t_smoother("echo wow", CFX_ECHO, offsetof(struct cfx_echo, sm_wow), CFX_P_X1, 0.5f, 1.0f, 60.0);
}

/* The delay glide of params/echo.md: tau 90 ms, speed lag 16 ms, speed limit 0.45, followed to 0.01 samples (a 19 ms or 12 % change of any
 * of the three moves the trajectory by tens of samples), and the time lands exactly. */
static void test_glide_trajectory(void) {
    edj_t_glide_trajectory("echo", CFX_ECHO, offsetof(struct cfx_echo, st), ref_time, 5u, -1, 0.0f, 0.090, 0.016, 0.45, 0.01);
}

/* HOLD: whole-sample times on both channels (also with the stereo spread), threshold 0.5. */
static void test_hold_times(void) { edj_t_hold_times("echo", CFX_ECHO, offsetof(struct cfx_echo, st), CFX_P_X0, ref_time, 5u, 0.8); }

/* The send path clamps at +-8, and LEVEL 0 leaves the dry signal bit for bit (the return gain scales only the wet part). */
static void test_send_clamp_and_return(void) {
    const struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.5f}, {0, CFX_P_PARAM, 0.2f}};
    edj_t_send_clamp("echo", CFX_ECHO, ev, 3u, 1);
    const unsigned rate = 48000u, n = rate;
    cfx_t_gen_noise(edj_in[0], n, 0.5f, 91u);
    cfx_t_gen_noise(edj_in[1], n, 0.5f, 92u);
    static const float levels[] = {0.0f, 0.25f, 1.0f};
    for (unsigned k = 0; k < 3u; ++k) {
        struct cfx_t_ev e2[4] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.5f}, {0, CFX_P_PARAM, 0.0f}, {0, CFX_P_LEVEL, levels[k]}};
        edj_run(CFX_ECHO, rate, e2, 4u, n, 480u);
        if (k == 0u) {
            for (unsigned ch = 0; ch < 2u; ++ch) CFX_T_CHECK(cfx_t_maxdiff(edj_out[ch], edj_in[ch], n) == 0.0f, "echo LEVEL 0 ch%u: the output differs from the input (the dry path must stay whole)", ch);
        } else {
            /* before the first repeat (60 ms at PARAM 0) the output is the input, whatever LEVEL is */
            for (unsigned ch = 0; ch < 2u; ++ch) CFX_T_CHECK(cfx_t_maxdiff(edj_out[ch], edj_in[ch], rate / 20u) == 0.0f, "echo LEVEL %.2f ch%u: the dry part before the first repeat is changed", (double)levels[k], ch);
        }
    }
}

/* The loop low-pass is capped at 0.45 of the rate: at 22.05 kHz and full colour the 10 kHz corner reads 9.9 kHz; at 44.1 kHz and above it is
 * not capped. Read from the smoother's target (a burst at 6 kHz through a fractional Hermite read loses too much to resolve the cap). */
static void test_lowpass_cap(void) {
    static const unsigned rates[] = {22050u, 32000u, 44100u, 96000u};
    for (unsigned r = 0; r < 4u; ++r) {
        struct cfx_processor *p = edj_make(CFX_ECHO, 0, rates[r], 2u);
        if (!p) return;
        const struct cfx_echo *e = (const struct cfx_echo *)p;
        cfx_set_parameter(p, CFX_P_COLOR, 1.0f);
        const double want = fmin(10000.0, 0.45 * (double)rates[r]);
        CFX_T_CHECK(fabs((double)e->sm_lp.t - want) < 0.01, "echo %u Hz colour max: loop low-pass %.2f Hz, design %.2f (5 kHz x 2, capped at 0.45 of the rate)", rates[r], (double)e->sm_lp.t, want);
        cfx_set_parameter(p, CFX_P_COLOR, 0.0f);
        CFX_T_CHECK(fabs((double)e->sm_lp.t - 2500.0) < 0.01, "echo %u Hz colour min: loop low-pass %.2f Hz, design 2500", rates[r], (double)e->sm_lp.t);
    }
}

int main(void) {
    printf("struct sizes: cfx_echo %zu bytes (two 1 s lines of %u floats + state); union cfx_any %zu bytes\n", sizeof(struct cfx_echo), CFX_TAPE_LONG_LEN, sizeof(union cfx_any));
    struct cfx_t_opts o = cfx_t_opts_default();
    o.neutral_centre = 1;
    o.neutral_tol = 0.0f; /* exactly dry: the send is 0 in the neutral band and the lines are empty */
    cfx_t_conformance(CFX_ECHO, &o);
    edj_t_zero_and_alias(CFX_ECHO, 1);
    edj_t_curve(&cfg);
    edj_t_clicks(&cfg);
    edj_t_independence_mono(&cfg);
    edj_t_extremes(&cfg, 8.0f);
    edj_t_hostile_neutral(&cfg);
    test_time_accuracy();
    test_tail_vs_feedback();
    test_ring_out();
    test_glide_pitch();
    test_stability();
    test_measured_curves();
    test_spread();
    test_wow_depth();
    test_send_smoothing();
    test_hold_ten_minutes();
    test_tables_exact();
    test_smoother_times();
    test_glide_trajectory();
    test_hold_times();
    test_send_clamp_and_return();
    test_lowpass_cap();
    test_renders();
    {
        struct cfx_t_ev w[8] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 1.0f}, {0, CFX_P_PARAM, 0.9f}, {0, CFX_P_X1, 1.0f}, {0, CFX_P_X0, 1.0f}, {0, CFX_P_LEVEL, 1.0f}};
        edj_cpu(CFX_ECHO, w, 6u, "echo worst case (colour max, feedback max, wow, spread)", 10.0);
    }
    return cfx_t_done("test_cfx_echo");
}
