/* Tests of DUB ECHO (cfx_dub_echo.h): conformance, control curves, delay-time accuracy at every rate and type, tail length versus
 * feedback per type, darkening of the repeats, distinct characters, pre / post filter and HF control, controlled self-oscillation,
 * ring-out, time glide, hold over ten minutes per type, stereo independence, mono, extremes, CPU, listening renders. */
#define _POSIX_C_SOURCE 200809L
#include "test_cfx_edj_common.h"

static const struct cfx_t_ev base_none[1] = {{0, CFX_P_COLOR, 0.5f}};
static const struct edj_cfg cfg = {CFX_DUB_ECHO, "dub_echo", base_none, 1u, 1.5};
static const char *const type_name[3] = {"digital", "tape", "analog"};
static const float type_val[3] = {0.0f, 0.5f, 1.0f};

/* The design numbers of params/dub_echo.md, written here independently of cfx_dub_echo.h: a changed table in the effect must fail a test. */
static const double ref_time[] = {0.00, 0.035, 0.25, 0.120, 0.50, 0.375, 0.75, 0.600, 1.00, 0.950}; /* PARAM -> seconds */
static const double ref_fb[] = {0.00, 0.00, 0.50, 0.50, 0.80, 0.82, 0.90, 0.98, 1.00, 1.10};         /* FEEDBACK -> loop gain */
static const double ref_in[] = {0.00, 0.00, 0.50, 1.00, 1.00, 1.60};                                 /* LEVEL -> input volume */
static const double ref_ret[] = {0.00, 0.00, 0.25, 0.25, 0.50, 1.00, 1.00, 1.80};                    /* X2 -> return gain */
static const double ref_send[] = {0.00, 0.00, 0.02, 0.06, 0.20, 0.35, 0.50, 0.68, 1.00, 1.00};      /* |colour| -> send */
struct ref_voice { double lp, lp2, hp, lim, wow_ms, flut_ms, tau_g, vmax; };
static const struct ref_voice ref_voices[3] = {
    /* digital */ {12000.0, 20000.0, 40.0, 2.00, 0.00, 0.000, 0.040, 0.70},
    /* tape    */ {5200.0, 16000.0, 80.0, 1.15, 0.18, 0.040, 0.110, 0.45},
    /* analog  */ {2800.0, 4500.0, 120.0, 0.75, 0.35, 0.060, 0.200, 0.30},
};

static double dub_seconds(float param) { return edj_pwl(ref_time, 5u, (double)param); }

/* Magnitude of the loop's linear filters at f for a type, colour b (tilt 2^(0.7 b)) and TONE (x 2^(3.2 (tone - 0.5))), the corners capped at
 * 0.45 of the rate as the effect caps them. */
static double loop_resp(unsigned ty, double f, unsigned rate, double b, double tone_param) {
    const struct ref_voice *v = &ref_voices[ty];
    const double k = pow(2.0, 0.7 * b) * pow(2.0, 3.2 * (tone_param - 0.5)), cap = 0.45 * (double)rate;
    return edj_loop_mag(f, rate, v->hp, fmin(v->lp * k, cap), fmin(v->lp2 * k, cap));
}
static double loop_response(unsigned ty, double f, unsigned rate, double tilt) {
    return loop_resp(ty, f, rate, log(tilt) / (0.7 * log(2.0)), 0.5);
}

/* An impulse comes back at the delay length, at every rate and every type, for the whole range. */
static void test_time_accuracy(void) {
    static const unsigned rates[] = {22050u, 44100u, 48000u, 88200u, 96000u};
    static const float params[] = {0.0f, 0.1f, 0.25f, 0.5f, 0.75f, 0.9f, 1.0f};
    double worst[3] = {0, 0, 0};
    for (unsigned ty = 0; ty < 3u; ++ty) {
        for (unsigned r = 0; r < 5u; ++r) {
            for (unsigned k = 0; k < sizeof params / sizeof params[0]; ++k) {
                unsigned n = rates[r] * 2u;
                memset(edj_in[0], 0, (size_t)n * sizeof(float));
                memset(edj_in[1], 0, (size_t)n * sizeof(float));
                edj_in[0][100] = 0.5f;
                edj_in[1][100] = 0.5f;
                struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, params[k]}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_TYPE, type_val[ty]}};
                edj_run(CFX_DUB_ECHO, rates[r], ev, 4u, n, 512u);
                unsigned at = 0;
                float best = 0.0f;
                for (unsigned i = 200; i < n; ++i) {
                    float v = fabsf(edj_out[0][i] - edj_in[0][i]);
                    if (v > best) { best = v; at = i; }
                }
                double want = dub_seconds(cfx_param_canon(params[k])) * (double)rates[r] + 100.0;
                double err = (double)at - want;
                double allow = (ty == 0 ? 2.5 : (ty == 1 ? 5.0 : 11.0)) * (double)rates[r] / 48000.0 + 1.0 /* group delay of the loop poles */
                               + (ref_voices[ty].wow_ms + ref_voices[ty].flut_ms) * 0.001 * (double)rates[r]; /* wow and flutter swing the delay */
                if (fabs(err) > worst[ty]) worst[ty] = fabs(err);
                CFX_T_CHECK(fabs(err) <= allow, "dub %s %u Hz LENGTH %.2f: first repeat at %u, expected %.1f (error %.1f, allowed %.1f)", type_name[ty], rates[r], (double)params[k], at, want, err, allow);
            }
        }
        printf("dub delay time accuracy, %s: worst |error| %.1f samples over 5 rates x 7 lengths (peak of the filtered repeat, loop filter group delay included)\n", type_name[ty], worst[ty]);
    }
}

/* Tail length versus feedback per type: repeat ratio against loop gain times the loop filters' response, time to -60 dB. */
static void test_tail_vs_feedback(void) {
    const unsigned rate = 48000u, n = 40u * rate;
    static const float fbs[] = {0.25f, 0.5f, 0.7f, 0.8f};
    const double T = dub_seconds(0.5);
    for (unsigned ty = 0; ty < 3u; ++ty) {
        double prev_t60 = 0.0;
        for (unsigned k = 0; k < sizeof fbs / sizeof fbs[0]; ++k) {
            for (unsigned i = 0; i < n; ++i) edj_in[0][i] = edj_in[1][i] = 0.0f;
            for (unsigned i = 0; i < rate / 10u; ++i) edj_in[0][i] = edj_in[1][i] = 0.1f * (float)sin(6.283185307179586 * 300.0 * (double)i / (double)rate);
            struct cfx_t_ev ev[5] = {{0, CFX_P_COLOR, 0.0f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_FEEDBACK, fbs[k]}, {0, CFX_P_TYPE, type_val[ty]}, {0, CFX_P_TONE, 0.5f}};
            edj_run(CFX_DUB_ECHO, rate, ev, 5u, n, 512u);
            double g = edj_pwl(ref_fb, 5u, (double)fbs[k]);
            /* colour 0 tilts the low-pass by 2^-0.7: use the response at the tilted corners */
            double h = loop_resp(ty, 300.0, rate, -1.0, 0.5); /* COLOR 0 tilts the loop low-passes by 2^-0.7 */
            double gl = g * h;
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
            double pred = gl < 1.0 ? -3.0 / log10(gl) * T : 1e9;
            printf("dub tail (%s): FEEDBACK %.2f -> loop gain %.3f x filters %.3f = %.3f, repeat ratio %.3f, -60 dB after %.1f s (ideal %.1f s)\n", type_name[ty], (double)fbs[k], g, h,
                   gl, ratio, t60s, pred);
            CFX_T_CHECK(fabs(ratio - gl) < 0.05, "dub %s FEEDBACK %.2f: repeat ratio %.3f vs expected %.3f", type_name[ty], (double)fbs[k], ratio, gl);
            CFX_T_CHECK(t60s > prev_t60, "dub %s: tail does not lengthen with feedback (%.1f s after %.1f s)", type_name[ty], t60s, prev_t60);
            CFX_T_CHECK(t60s < 1.3 * pred + 2.0 * T && t60s > 0.7 * pred - 2.0 * T, "dub %s FEEDBACK %.2f: -60 dB after %.1f s, ideal %.1f s", type_name[ty], (double)fbs[k], t60s, pred);
            prev_t60 = t60s;
        }
    }
}

/* Repeats darken as they decay; the three types differ in colour and in saturation; HF control and filters do what they say. */
static double band_hf_ratio_db(const float *x, unsigned a, unsigned b, unsigned rate) {
    double bands[3];
    edj_bands(x + a, b - a, rate, bands);
    return bands[2] - bands[1];
}
static void test_character(void) {
    const unsigned rate = 48000u, n = 6u * rate;
    const double T = dub_seconds(0.5);
    double hf[3] = {0, 0, 0}, thd[3] = {0, 0, 0}, dark[3];
    for (unsigned ty = 0; ty < 3u; ++ty) {
        /* a noise burst; the HF share (above 3 kHz relative to the mid band) of repeat 1 .. 4 */
        for (unsigned i = 0; i < n; ++i) edj_in[0][i] = edj_in[1][i] = 0.0f;
        cfx_t_gen_noise(edj_in[0], rate / 20u, 0.3f, 1u);
        for (unsigned i = 0; i < rate / 20u; ++i) edj_in[1][i] = edj_in[0][i];
        struct cfx_t_ev ev[5] = {{0, CFX_P_COLOR, 0.8f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_FEEDBACK, 0.75f}, {0, CFX_P_TYPE, type_val[ty]}, {0, CFX_P_TONE, 0.5f}};
        edj_run(CFX_DUB_ECHO, rate, ev, 5u, n, 512u);
        double hfk[4];
        for (unsigned r = 1; r <= 4u; ++r) {
            unsigned a = (unsigned)((double)r * T * rate) - 100u;
            hfk[r - 1u] = band_hf_ratio_db(edj_out[0], a, a + rate / 10u, rate);
        }
        hf[ty] = hfk[0];
        dark[ty] = hfk[0] - hfk[3];
        printf("dub character %s: HF share (>3 kHz vs 0.3-3 kHz) of repeats 1..4: %.1f %.1f %.1f %.1f dB (darkens by %.1f dB over 3 repeats)\n", type_name[ty], hfk[0], hfk[1], hfk[2], hfk[3], dark[ty]);
        CFX_T_CHECK(dark[ty] > 2.5, "dub %s: repeats do not darken as they decay (%.1f dB)", type_name[ty], dark[ty]);
        /* saturation: a loud 440 Hz sine, third harmonic of the first repeat relative to the fundamental */
        cfx_t_gen_sine(edj_in[0], n, 440.0, rate, 0.9f);
        cfx_t_gen_sine(edj_in[1], n, 440.0, rate, 0.9f);
        for (unsigned i = rate / 2u; i < n; ++i) edj_in[0][i] = edj_in[1][i] = 0.0f;
        struct cfx_t_ev ev2[6] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_TYPE, type_val[ty]}, {0, CFX_P_TONE, 1.0f}, {0, CFX_P_LEVEL, 1.0f}};
        edj_run(CFX_DUB_ECHO, rate, ev2, 6u, n, 512u);
        unsigned a = (unsigned)(T * rate) + rate / 10u, len = rate / 4u; /* inside the first repeat of the burst */
        double w1 = 6.283185307179586 * 440.0 / rate, w3 = 3.0 * w1, s1r = 0, s1i = 0, s3r = 0, s3i = 0;
        for (unsigned i = 0; i < len; ++i) {
            double v = (double)edj_out[0][a + i] - 0.0;
            s1r += v * cos(w1 * (a + i)); s1i += v * sin(w1 * (a + i));
            s3r += v * cos(w3 * (a + i)); s3i += v * sin(w3 * (a + i));
        }
        thd[ty] = 20.0 * log10(sqrt(s3r * s3r + s3i * s3i) / (sqrt(s1r * s1r + s1i * s1i) + 1e-12) + 1e-12);
        printf("dub character %s: 3rd harmonic of the first repeat of a loud sine %.1f dB re fundamental\n", type_name[ty], thd[ty]);
    }
    CFX_T_CHECK(hf[0] > hf[1] + 1.0 && hf[1] > hf[2] + 1.0, "dub types are not ordered digital > tape > analog in brightness (%.1f, %.1f, %.1f dB)", hf[0], hf[1], hf[2]);
    CFX_T_CHECK(thd[2] > thd[1] + 3.0 && thd[1] > thd[0] + 3.0, "dub types are not ordered digital < tape < analog in saturation (%.1f, %.1f, %.1f dB)", thd[0], thd[1], thd[2]);
}

static void test_filters(void) {
    const unsigned rate = 48000u, n = 4u * rate;
    cfx_t_gen_noise(edj_in[0], n, 0.3f, 91u);
    cfx_t_gen_noise(edj_in[1], n, 0.3f, 92u);
    for (unsigned i = rate / 20u; i < n; ++i) edj_in[0][i] = edj_in[1][i] = 0.0f;
    cfx_t_gen_noise(edj_in[1], rate / 20u, 0.3f, 92u);
    const unsigned T = (unsigned)(dub_seconds(0.5) * rate);
    double base[3];
    /* knob settings: 0.5 off, 0.0 low-pass closed, 1.0 band-pass up high ; pre = X0, post = X1, HF = TONE */
    const struct { const char *label; int id; float v; } cases[] = {
        {"off", CFX_P_X0, 0.5f}, {"pre 0.0 (low-pass 250 Hz)", CFX_P_X0, 0.0f}, {"pre 1.0 (band-pass 4 kHz)", CFX_P_X0, 1.0f},
        {"post 0.0 (low-pass 250 Hz)", CFX_P_X1, 0.0f}, {"post 1.0 (band-pass 4 kHz)", CFX_P_X1, 1.0f}, {"HF control 0.0", CFX_P_TONE, 0.0f}, {"HF control 1.0", CFX_P_TONE, 1.0f}};
    for (unsigned c = 0; c < sizeof cases / sizeof cases[0]; ++c) {
        struct cfx_t_ev ev[5] = {{0, CFX_P_COLOR, 0.8f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_FEEDBACK, 0.4f}, {0, CFX_P_TYPE, 0.5f}, {0, cases[c].id, cases[c].v}};
        edj_run(CFX_DUB_ECHO, rate, ev, 5u, n, 512u);
        for (unsigned i = 0; i < n; ++i) edj_aux[0][i] = edj_out[0][i] - edj_in[0][i];
        double b[3];
        edj_bands(edj_aux[0] + T - 200u, T, rate, b);
        if (c == 0) memcpy(base, b, sizeof b);
        printf("dub filter %-28s: first repeat bands <300 %.1f / 300-3k %.1f / >3k %.1f dB (off: %.1f / %.1f / %.1f)\n", cases[c].label, b[0], b[1], b[2], base[0], base[1], base[2]);
        if (c == 1 || c == 3) CFX_T_CHECK(b[2] < base[2] - 10.0 && b[1] < base[1] - 3.0, "dub %s: no low-pass effect", cases[c].label);
        if (c == 2 || c == 4) CFX_T_CHECK(b[0] < base[0] - 10.0, "dub %s: lows not removed (%.1f vs %.1f)", cases[c].label, b[0], base[0]);
        if (c == 5) CFX_T_CHECK(b[2] < base[2] - 3.0, "dub HF control 0 does not darken the repeats");
        if (c == 6) CFX_T_CHECK(b[2] > base[2] + 2.0, "dub HF control 1 does not brighten the repeats");
    }
    /* a knob just off the centre is nearly transparent (the engagement is smooth) */
    struct cfx_t_ev ev[5] = {{0, CFX_P_COLOR, 0.8f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_FEEDBACK, 0.4f}, {0, CFX_P_TYPE, 0.5f}, {0, CFX_P_X0, 0.502f}};
    edj_run(CFX_DUB_ECHO, rate, ev, 5u, n, 512u);
    for (unsigned i = 0; i < n; ++i) edj_aux[0][i] = edj_out[0][i] - edj_in[0][i];
    double b[3];
    edj_bands(edj_aux[0] + T - 200u, T, rate, b);
    CFX_T_CHECK(fabs(b[2] - base[2]) < 1.0 && fabs(b[0] - base[0]) < 1.0, "dub pre-filter just off the centre changes the sound by %.2f / %.2f dB", b[0] - base[0], b[2] - base[2]);
}

/* Controlled self-oscillation: FEEDBACK at the top rings on with a bounded level in every type; below it decays. */
static void test_self_oscillation(void) {
    const unsigned rate = 48000u, n = 40u * rate;
    for (unsigned ty = 0; ty < 3u; ++ty) {
        for (unsigned fi = 0; fi < 3u; ++fi) {
            static const float fbv[3] = {0.85f, 0.95f, 1.0f};
            cfx_t_gen_noise(edj_in[0], n, 0.8f, 61u);
            cfx_t_gen_noise(edj_in[1], n, 0.8f, 62u);
            for (unsigned i = 4u * rate; i < n; ++i) edj_in[0][i] = edj_in[1][i] = 0.0f;
            struct cfx_t_ev ev[6] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, fbv[fi]}, {0, CFX_P_PARAM, 0.2f}, {0, CFX_P_LEVEL, 1.0f}, {0, CFX_P_TYPE, type_val[ty]}, {0, CFX_P_TONE, 0.5f}};
            edj_run(CFX_DUB_ECHO, rate, ev, 6u, n, 512u);
            struct cfx_t_stat s = cfx_t_stat_of(edj_out[0], n);
            float held = edj_peak(edj_out[0], 30u * rate, n);
            printf("dub %s FEEDBACK %.2f (loop gain %.2f): peak %.3f, level after 26 s of silence %.4f\n", type_name[ty], (double)fbv[fi], edj_pwl(ref_fb, 5u, (double)fbv[fi]), (double)s.peak, (double)held);
            CFX_T_CHECK(s.nonfinite == 0u && s.denormal == 0u, "dub %s: non-finite or denormal samples at FEEDBACK %.2f", type_name[ty], (double)fbv[fi]);
            CFX_T_CHECK(s.peak < 4.0f && held < 2.5f, "dub %s FEEDBACK %.2f: unbounded (peak %.3f, held %.3f)", type_name[ty], (double)fbv[fi], (double)s.peak, (double)held);
            if (fi == 0u) CFX_T_CHECK(held < 1.0e-3f, "dub %s FEEDBACK 0.85 does not decay (%.4f)", type_name[ty], (double)held);
            if (fi == 2u) CFX_T_CHECK(held > 0.02f, "dub %s FEEDBACK 1.0 does not self-oscillate (%.4f)", type_name[ty], (double)held);
            /* the oscillation level is a design number of each voice (saturator ceiling and loop filters), measured once: 1.224, 0.688, 0.403 */
            if (fi == 2u) {
                static const float lo[3] = {1.08f, 0.60f, 0.35f}, hi[3] = {1.37f, 0.78f, 0.46f};
                CFX_T_CHECK(held > lo[ty] && held < hi[ty], "dub %s FEEDBACK 1.0: self-oscillation level %.3f outside the measured %.2f .. %.2f", type_name[ty], (double)held, (double)lo[ty], (double)hi[ty]);
            }
        }
    }
}

/* COLOR back to the centre: the repeats ring out and decay, then it is dry. */
static void test_ring_out(void) {
    const unsigned rate = 48000u, n = 14u * rate;
    cfx_t_gen_noise(edj_in[0], n, 0.5f, 55u);
    cfx_t_gen_noise(edj_in[1], n, 0.5f, 56u);
    for (unsigned i = rate; i < n; ++i) edj_in[0][i] = edj_in[1][i] = 0.0f;
    struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, 0.9f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_FEEDBACK, 0.5f}, {rate, CFX_P_COLOR, 0.5f}};
    edj_run(CFX_DUB_ECHO, rate, ev, 4u, n, 300u);
    double r1 = edj_rms(edj_out[0], rate + rate / 10u, rate + rate / 2u), r2 = edj_rms(edj_out[0], 2u * rate, 3u * rate), r3 = edj_rms(edj_out[0], 5u * rate, 6u * rate);
    float last = edj_peak(edj_out[0], 12u * rate, n);
    printf("dub ring-out: rms 0.1-0.5 s after COLOR returns %.4f, 1-2 s %.5f, 4-5 s %.6f, peak after 11 s %.2g\n", r1, r2, r3, (double)last);
    CFX_T_CHECK(r1 > 0.02, "dub: the repeats are cut when COLOR returns to the centre (rms %.4f)", r1);
    CFX_T_CHECK(r2 < r1 && r3 < r2, "dub: the tail does not decay");
    CFX_T_CHECK(last < 1.0e-6f, "dub: not dry after the tail (%.3g)", (double)last);
}

/* Time glide per type: pitch bend of the repeats, no clicks, pitch restored. */
static void test_glide_pitch(void) {
    const unsigned rate = 48000u, n = 9u * rate;
    for (unsigned ty = 0; ty < 3u; ++ty) {
        for (int dir = 0; dir < 2; ++dir) {
            float p0 = dir ? 0.70f : 0.30f, p1 = dir ? 0.30f : 0.70f;
            cfx_t_gen_sine(edj_in[0], n, 1000.0, rate, 0.2f);
            cfx_t_gen_sine(edj_in[1], n, 1000.0, rate, 0.2f);
            struct cfx_t_ev ev[7] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, p0}, {0, CFX_P_TYPE, type_val[ty]}, {0, CFX_P_TONE, 1.0f},
                                     {0, CFX_P_X0, 0.5f}, {4u * rate, CFX_P_PARAM, p1}};
            edj_run(CFX_DUB_ECHO, rate, ev, 7u, n, 225u);
            for (unsigned i = 0; i < n; ++i) edj_aux[0][i] = edj_out[0][i] - edj_in[0][i];
            double fmin_ = 1e9, fmax_ = 0.0, worst_click = 0.0;
            for (unsigned w = 4u * rate; w + 4800u < 8u * rate; w += 2400u) {
                double f = edj_freq(edj_aux[0], w, w + 4800u, rate);
                if (f > 0.0 && f < fmin_) fmin_ = f;
                if (f > fmax_) fmax_ = f;
                double cr = edj_click_ratio(edj_aux[0], w, w + 4800u, dir ? 1000.0 * (1.0 + ref_voices[ty].vmax) : 1000.0, rate);
                if (cr > worst_click) worst_click = cr;
            }
            double fsettled = edj_freq(edj_aux[0], 8u * rate, 9u * rate, rate);
            printf("dub time glide %s %s (%.2f s -> %.2f s): repeat pitch %.1f .. %.1f Hz, settled %.2f Hz, worst click ratio %.2f\n", type_name[ty], dir ? "shorter" : "longer", dub_seconds(p0),
                   dub_seconds(p1), fmin_, fmax_, fsettled, worst_click);
            CFX_T_CHECK(fabs(fsettled - 1000.0) < 1.5, "dub glide: pitch not restored (%.2f)", fsettled);
            /* the speed limit of the type (design table: 0.70, 0.45, 0.30) bends the repeats to 1 - v down and 1 + v up */
            if (dir == 0) CFX_T_CHECK(fabs(fmin_ - 1000.0 * (1.0 - ref_voices[ty].vmax)) < 20.0, "dub %s glide: pitch bend down to %.1f Hz, design %.0f", type_name[ty], fmin_, 1000.0 * (1.0 - ref_voices[ty].vmax));
            else CFX_T_CHECK(fabs(fmax_ - 1000.0 * (1.0 + ref_voices[ty].vmax)) < 20.0, "dub %s glide: pitch bend up to %.1f Hz, design %.0f", type_name[ty], fmax_, 1000.0 * (1.0 + ref_voices[ty].vmax));
            CFX_T_CHECK(worst_click < 1.2, "dub %s glide: click ratio %.2f (re the highest pitch reached)", type_name[ty], worst_click);
        }
    }
}


/* ---- measured against the design numbers: send, input volume, return, loop gain per type, TONE, filter knobs, voices, spread ---- */
static double ssmooth(double x) { x = x < 0.0 ? 0.0 : (x > 1.0 ? 1.0 : x); return x * x * (3.0 - 2.0 * x); }

static void test_measured_curves(void) {
    const unsigned rate = 48000u;
    static const double T = 0.375;
    double pk[8];
    /* first repeat = amp x send(|colour|) x input volume (LEVEL 0.5 = 1) x return (X2 0.5 = 1) x one pass of the loop filters (tape type) */
    static const int codes[] = {255, 224, 192, 160, 140, 0, 32, 64, 100};
    for (unsigned c = 0; c < sizeof codes / sizeof codes[0]; ++c) {
        const double b = edj_bip(codes[c]);
        struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, cfx_ctl8_norm(codes[c])}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, 0.5f}};
        edj_burst_peaks(CFX_DUB_ECHO, rate, ev, 3u, 300.0, 0.1f, T, 1u, pk);
        const double want = 0.1 * edj_pwl(ref_send, 5u, fabs(b)) * loop_resp(1u, 300.0, rate, b, 0.5);
        CFX_T_CHECK(fabs(pk[0] / want - 1.0) < 0.04, "dub send at colour code %d: first repeat %.5f vs design %.5f", codes[c], pk[0], want);
        if (c == 0u || c == 4u) printf("dub send: colour code %3d -> first repeat %.5f, design %.5f\n", codes[c], pk[0], want);
    }
    static const float lv[] = {0.0f, 0.25f, 0.5f, 0.75f, 1.0f};
    for (unsigned k = 0; k < sizeof lv / sizeof lv[0]; ++k) { /* LEVEL (input volume) and X2 (return) */
        struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_LEVEL, lv[k]}};
        edj_burst_peaks(CFX_DUB_ECHO, rate, ev, 4u, 300.0, 0.05f, T, 1u, pk);
        double want = 0.05 * edj_pwl(ref_in, 3u, (double)lv[k]) * loop_resp(1u, 300.0, rate, 1.0, 0.5);
        CFX_T_CHECK(fabs(pk[0] - want) < 0.04 * want + 1.0e-6, "dub LEVEL %.2f: first repeat %.5f vs design %.5f", (double)lv[k], pk[0], want);
        struct cfx_t_ev ev2[4] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_X2, lv[k]}};
        edj_burst_peaks(CFX_DUB_ECHO, rate, ev2, 4u, 300.0, 0.05f, T, 1u, pk);
        want = 0.05 * edj_pwl(ref_ret, 4u, (double)lv[k]) * loop_resp(1u, 300.0, rate, 1.0, 0.5);
        CFX_T_CHECK(fabs(pk[0] - want) < 0.04 * want + 1.0e-6, "dub X2 %.2f: first repeat %.5f vs design %.5f", (double)lv[k], pk[0], want);
        if (k == 4u) printf("dub level / return: LEVEL 1.0 and X2 1.0 first repeats vs design agree within 4 %% (last %.5f vs %.5f)\n", pk[0], want);
    }
    /* loop gain per type and colour side, at the high-pass corner, the middle and the low-pass corner */
    static const float fbs[] = {0.25f, 0.5f, 0.8f, 0.9f};
    static const double freqs[3] = {100.0, 300.0, 3000.0};
    for (unsigned ty = 0; ty < 3u; ++ty) {
        for (unsigned side = 0; side < 2u; ++side) {
            const int code = side ? 255 : 0;
            const double b = edj_bip(code);
            for (unsigned k = 0; k < sizeof fbs / sizeof fbs[0]; ++k) {
                for (unsigned fi = 0; fi < 3u; ++fi) {
                    if (side && fi == 0u) continue; /* tilted corners are higher at the right: skip the burst the high-pass would smear */
                    struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, cfx_ctl8_norm(code)}, {0, CFX_P_FEEDBACK, fbs[k]}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_TYPE, type_val[ty]}};
                    edj_burst_peaks(CFX_DUB_ECHO, rate, ev, 4u, freqs[fi], 0.03f, T, 5u, pk);
                    const double want = edj_pwl(ref_fb, 5u, (double)fbs[k]) * loop_resp(ty, freqs[fi], rate, b, 0.5);
                    const double got = edj_ratio(pk, 1u, 4u);
                    CFX_T_CHECK(fabs(got - want) < 0.04 * want + 0.004, "dub %s FEEDBACK %.2f colour code %d at %.0f Hz: repeat ratio %.4f vs design %.4f", type_name[ty], (double)fbs[k], code, freqs[fi], got, want);
                    if (k == 2u && side == 0u) printf("dub loop gain (%s) FEEDBACK 0.80 at %.0f Hz: repeat ratio %.4f, design %.4f\n", type_name[ty], freqs[fi], got, want);
                }
            }
        }
    }
    /* the HF control: loop low-passes x 2^(3.2 (tone - 0.5)) */
    static const float tones[] = {0.0f, 0.25f, 0.75f, 1.0f};
    for (unsigned ty = 0; ty < 3u; ++ty) {
        for (unsigned k = 0; k < 4u; ++k) {
            struct cfx_t_ev ev[5] = {{0, CFX_P_COLOR, cfx_ctl8_norm(0)}, {0, CFX_P_FEEDBACK, 0.5f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_TYPE, type_val[ty]}, {0, CFX_P_TONE, tones[k]}};
            edj_burst_peaks(CFX_DUB_ECHO, rate, ev, 5u, 3000.0, 0.03f, T, 5u, pk);
            const double want = 0.5 * loop_resp(ty, 3000.0, rate, -1.0, (double)tones[k]), got = edj_ratio(pk, 1u, 4u);
            if (want < 0.08) continue; /* a 3 kHz burst through a closed low-pass: what is left is the burst's own edge, not the sine */
            CFX_T_CHECK(fabs(got - want) < 0.04 * want + 0.004, "dub %s TONE %.2f: repeat ratio at 3 kHz %.4f vs design %.4f", type_name[ty], (double)tones[k], got, want);
        }
    }
}

/* Voice values: after a settle, the smoothed targets and the glide constants of every type equal the design table. */
static void test_voices(void) {
    const unsigned rate = 48000u;
    for (unsigned ty = 0; ty < 3u; ++ty) {
        struct cfx_processor *p = edj_make(CFX_DUB_ECHO, 0, rate, 2u);
        if (!p) return;
        const struct cfx_dub_echo *e = (const struct cfx_dub_echo *)p;
        cfx_set_parameter(p, CFX_P_TYPE, type_val[ty]);
        static float z[4800];
        const float *in[2] = {z, z};
        float *out[2] = {edj_aux[0], edj_aux[1]};
        for (unsigned b = 0; b < 40u; ++b) cfx_process(p, in, out, 4800u); /* 4 s: every smoother has settled */
        const struct ref_voice *v = &ref_voices[ty];
        CFX_T_CHECK(fabs((double)e->sm_lp.y / v->lp - 1.0) < 1e-4, "dub %s: loop low-pass %.1f Hz vs %.1f", type_name[ty], (double)e->sm_lp.y, v->lp);
        CFX_T_CHECK(fabs((double)e->sm_lp2.y / v->lp2 - 1.0) < 1e-4, "dub %s: second low-pass %.1f Hz vs %.1f", type_name[ty], (double)e->sm_lp2.y, v->lp2);
        CFX_T_CHECK(fabs((double)e->sm_hp.y / v->hp - 1.0) < 1e-4, "dub %s: high-pass %.1f Hz vs %.1f", type_name[ty], (double)e->sm_hp.y, v->hp);
        CFX_T_CHECK(fabs((double)e->q.lim / v->lim - 1.0) < 1e-4, "dub %s: saturator ceiling %.3f vs %.3f", type_name[ty], (double)e->q.lim, v->lim);
        CFX_T_CHECK(fabs((double)e->q.wow - v->wow_ms * 0.001 * rate) < 1e-3, "dub %s: wow %.3f samples vs %.3f", type_name[ty], (double)e->q.wow, v->wow_ms * 0.001 * rate);
        CFX_T_CHECK(fabs((double)e->q.flut - v->flut_ms * 0.001 * rate) < 1e-3, "dub %s: flutter %.3f samples vs %.3f", type_name[ty], (double)e->q.flut, v->flut_ms * 0.001 * rate);
        CFX_T_CHECK(fabs((double)e->q.vmax / v->vmax - 1.0) < 1e-4, "dub %s: speed limit %.4f vs %.4f", type_name[ty], (double)e->q.vmax, v->vmax);
        const double kg = 1.0 / (v->tau_g * rate), av = 1.0 - exp(-1.0 / (0.2 * v->tau_g * rate)); /* speed lag = 0.2 tau (params file) */
        CFX_T_CHECK(fabs((double)e->q.kg / kg - 1.0) < 1e-4, "dub %s: glide constant %.3g vs %.3g", type_name[ty], (double)e->q.kg, kg);
        CFX_T_CHECK(fabs((double)e->q.av / av - 1.0) < 2e-3, "dub %s: glide speed lag %.3g vs %.3g", type_name[ty], (double)e->q.av, av);
        CFX_T_CHECK(fabs((double)e->q.wow_inc * rate - 0.55) < 1e-3 && fabs((double)e->q.flut_inc * rate - 7.3) < 1e-2, "dub wow / flutter rates %.3f / %.3f Hz", (double)e->q.wow_inc * rate, (double)e->q.flut_inc * rate);
    }
}

/* The pre (X0) and post (X1) filter knobs: engagement, cut-off and low-pass / band-pass weight against the design law, then the effect on a
 * sine against the analytic response of the 12 dB filter mixed in by the engagement. */
static void test_filter_knobs(void) {
    const unsigned rate = 48000u;
    static const float xs[] = {0.0f, 0.2f, 0.4f, 0.4625f, 0.5f, 0.5375f, 0.575f, 0.65f, 0.8f, 1.0f};
    for (unsigned k = 0; k < sizeof xs / sizeof xs[0]; ++k) {
        for (unsigned which = 0; which < 2u; ++which) {
            struct cfx_processor *p = edj_make(CFX_DUB_ECHO, 0, rate, 2u);
            if (!p) return;
            const struct cfx_dub_echo *e = (const struct cfx_dub_echo *)p;
            cfx_set_parameter(p, which ? CFX_P_X1 : CFX_P_X0, xs[k]);
            static float z[4800];
            const float *in[2] = {z, z};
            float *out[2] = {edj_aux[0], edj_aux[1]};
            for (unsigned b = 0; b < 4u; ++b) cfx_process(p, in, out, 4800u);
            const struct cfx_dub_knob *kn = which ? &e->post : &e->pre;
            const double dp = (double)xs[k] - 0.5, t = fmin(1.0, fabs(dp) * 2.0);
            const double amt = ssmooth(t / 0.15), fc = dp < 0.0 ? 20000.0 * pow(250.0 / 20000.0, t) : 250.0 * pow(4000.0 / 250.0, t), wl = dp < 0.0 ? 1.0 : 0.0;
            CFX_T_CHECK(fabs((double)kn->amt.y - amt) < 2e-3, "dub %s knob %.4f: engagement %.4f vs %.4f", which ? "post" : "pre", (double)xs[k], (double)kn->amt.y, amt);
            CFX_T_CHECK(dp == 0.0 || fabs((double)kn->fc.y / fc - 1.0) < 2e-3, "dub %s knob %.4f: cut-off %.1f vs %.1f Hz", which ? "post" : "pre", (double)xs[k], (double)kn->fc.y, fc);
            CFX_T_CHECK(fabs((double)kn->wl.y - wl) < 1e-6, "dub %s knob %.4f: low-pass weight %.3f vs %.3f", which ? "post" : "pre", (double)xs[k], (double)kn->wl.y, wl);
        }
    }
    { /* the knob smoother is 30 ms: a step to the left end covers 1 - 1/e of the engagement after 30 ms */
        struct cfx_processor *p = edj_make(CFX_DUB_ECHO, 0, rate, 2u);
        if (!p) return;
        const struct cfx_dub_echo *e = (const struct cfx_dub_echo *)p;
        static float z[1440];
        const float *in[2] = {z, z};
        float *out[2] = {edj_aux[0], edj_aux[1]};
        cfx_process(p, in, out, 480u);
        cfx_set_parameter(p, CFX_P_X0, 0.0f);
        cfx_process(p, in, out, 1440u);
        CFX_T_CHECK(fabs((double)e->pre.amt.y - (1.0 - exp(-1.0))) < 0.03, "dub filter knob smoother: %.3f of the step after 30 ms, design 0.632", (double)e->pre.amt.y);
    }
    /* on a sine: the engaged filter is a 12 dB band-pass of Q 0.9 (above the centre); the first repeat of a 100 Hz burst is x + amt (H - x) */
    static const float bx[] = {0.5375f, 0.575f, 0.8f};
    double pk[2], base;
    struct cfx_t_ev ev0[3] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, 0.5f}};
    edj_burst_peaks(CFX_DUB_ECHO, rate, ev0, 3u, 100.0, 0.05f, 0.375, 1u, pk);
    base = pk[0];
    for (unsigned k = 0; k < 3u; ++k) {
        struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_X0, bx[k]}};
        edj_burst_peaks(CFX_DUB_ECHO, rate, ev, 4u, 100.0, 0.05f, 0.375, 1u, pk);
        const double t = fmin(1.0, 2.0 * ((double)bx[k] - 0.5)), amt = ssmooth(t / 0.15), fc = 250.0 * pow(16.0, t), u = 100.0 / fc, r = 1.0 - u * u, im = u / 0.9;
        /* H = j u / Q / (r + j u / Q); mix = 1 - amt (1 - H) = 1 - amt r (r - j im) / (r^2 + im^2) */
        const double den = r * r + im * im, mr = 1.0 - amt * r * r / den, mi = amt * r * im / den, mag = sqrt(mr * mr + mi * mi);
        printf("dub pre-filter X0 %.4f at 100 Hz: first repeat %.4f of the unfiltered %.4f (design %.3f, measured %.3f)\n", (double)bx[k], pk[0], base, mag, pk[0] / base);
        CFX_T_CHECK(fabs(pk[0] / base - mag) < 0.06 * mag + 0.01, "dub pre-filter X0 %.4f: first repeat ratio %.3f vs design %.3f", (double)bx[k], pk[0] / base, mag);
    }
}

/* X3 spreads the right channel's time by 2^(0.8 (x - 0.5)); measured on impulses. */
static void test_spread(void) {
    const unsigned rate = 48000u, n = 2u * rate;
    static const float xs[] = {0.0f, 0.25f, 0.5f, 0.75f, 1.0f};
    for (unsigned k = 0; k < sizeof xs / sizeof xs[0]; ++k) {
        memset(edj_in[0], 0, (size_t)n * sizeof(float));
        memset(edj_in[1], 0, (size_t)n * sizeof(float));
        edj_in[0][100] = edj_in[1][100] = 0.5f;
        struct cfx_t_ev ev[5] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.0f}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_TYPE, 0.0f}, {0, CFX_P_X3, xs[k]}};
        edj_run(CFX_DUB_ECHO, rate, ev, 5u, n, 480u);
        unsigned at[2] = {0, 0};
        for (unsigned ch = 0; ch < 2u; ++ch) {
            float best = 0.0f;
            for (unsigned i = 200; i < n; ++i) {
                float v = fabsf(edj_out[ch][i] - edj_in[ch][i]);
                if (v > best) { best = v; at[ch] = i; }
            }
        }
        const double ratio = ((double)at[1] - 100.0) / ((double)at[0] - 100.0), want = pow(2.0, 0.8 * ((double)xs[k] - 0.5));
        CFX_T_CHECK(fabs(ratio / want - 1.0) < 0.006, "dub X3 %.2f: right / left time %.4f vs design %.4f", (double)xs[k], ratio, want);
        if (k == 0u || k == 4u) printf("dub spread: X3 %.2f -> right / left time %.4f, design %.4f\n", (double)xs[k], ratio, want);
    }
}

/* A type change in the middle of a delay-time glide must not step the glide dynamics: the delay's speed (state v) is the time derivative
 * of the delay, its change per sample the acceleration, and the jump of that acceleration the jerk. The old code set the glide time
 * constant and the speed lag the instant the type changed: the acceleration target jumped, a visible jerk spike. Now they move through
 * the same 60 ms smoother as every other voice value, so the largest jerk around the change stays at the glide's own level. */
static void test_type_change_during_glide(void) {
    const unsigned rate = 48000u, tmove = rate / 5u, total = 3u * rate;
    static const unsigned from_to[4][2] = {{1u, 2u}, {1u, 0u}, {2u, 0u}, {0u, 2u}};
    static const unsigned after_ms[4] = {160u, 160u, 160u, 90u}; /* the change comes this long after the delay move starts */
    /* measured once, jerk added by the change: smoothed 9e-8, 9e-8, 2e-7, 1.0e-6; the old immediate switch 3.0e-6, 1.4e-4, 4.5e-4, 1.2e-5 */
    static const double limit[4] = {4.0e-7, 4.0e-7, 6.0e-7, 2.5e-6};
    static double jerk_run[2][4800];
    for (unsigned k = 0; k < 4u; ++k) {
        const unsigned tswitch = tmove + after_ms[k] * (rate / 1000u);
        double vsw = 0.0, arrive = 0.0;
        for (unsigned run = 0; run < 2u; ++run) { /* run 0: the control, no type change; run 1: the type changes during the glide */
            struct cfx_processor *p = edj_make(CFX_DUB_ECHO, 0, rate, 2u);
            if (!p) return;
            const struct cfx_dub_echo *e = (const struct cfx_dub_echo *)p;
            cfx_set_parameter(p, CFX_P_COLOR, 1.0f);
            cfx_set_parameter(p, CFX_P_TYPE, type_val[from_to[k][0]]);
            cfx_set_parameter(p, CFX_P_PARAM, 0.50f);
            static float z[1];
            double vprev = 0.0, aprev = 0.0;
            for (unsigned i = 0; i < total; ++i) {
                if (i == tmove) cfx_set_parameter(p, CFX_P_PARAM, 0.52f);
                if (run == 1u && i == tswitch) cfx_set_parameter(p, CFX_P_TYPE, type_val[from_to[k][1]]);
                const float *in[2] = {z, z};
                float *out[2] = {edj_aux[0], edj_aux[1]};
                cfx_process(p, in, out, 1u);
                const double v = e->st[0].v, a = v - vprev;
                if (i >= tswitch - 2u && i < tswitch + 4800u - 2u) jerk_run[run][i - (tswitch - 2u)] = fabs(a - aprev);
                if (run == 1u && i == tswitch) vsw = v;
                vprev = v;
                aprev = a;
            }
            if (run == 1u) arrive = fabs(e->st[0].d - e->st[0].dt);
        }
        /* the glide's own jerk (control) is subtracted: what is left is what the type change added in the 100 ms after it */
        double added = 0.0, own = 0.0;
        for (unsigned i = 0; i < 4800u; ++i) {
            double d = fabs(jerk_run[1][i] - jerk_run[0][i]);
            if (d > added) added = d;
            if (jerk_run[0][i] > own) own = jerk_run[0][i];
        }
        printf("dub type change %s -> %s during a glide (speed %.4f at the change): jerk added by the change %.3g (the glide's own %.3g)\n", type_name[from_to[k][0]],
               type_name[from_to[k][1]], vsw, added, own);
        CFX_T_CHECK(fabs(vsw) > 0.02, "dub type change %u: the glide is not running at the change (speed %.4f)", k, vsw);
        CFX_T_CHECK(added < limit[k], "dub type change %s -> %s: glide acceleration steps (jerk added %.3g)", type_name[from_to[k][0]], type_name[from_to[k][1]], added);
        CFX_T_CHECK(arrive < 0.01, "dub type change %u: glide did not arrive (%.4f samples short)", k, arrive);
    }
}

/* Ten minutes of audio with hold on, for each type: the loop neither decays nor grows. */
static void test_hold_ten_minutes(unsigned ty) {
    const unsigned rate = 48000u;
    struct cfx_processor *p = edj_make(CFX_DUB_ECHO, 0, rate, 2u);
    if (!p) return;
    const unsigned musicn = 8u * rate;
    edj_music(edj_in[0], edj_in[1], musicn, rate);
    cfx_set_parameter(p, CFX_P_COLOR, 0.8f);
    cfx_set_parameter(p, CFX_P_PARAM, 0.37f);
    cfx_set_parameter(p, CFX_P_FEEDBACK, 0.6f);
    cfx_set_parameter(p, CFX_P_TYPE, type_val[ty]);
    cfx_set_parameter(p, CFX_P_X0, 0.3f); /* pre-filter on */
    cfx_set_parameter(p, CFX_P_X1, 0.7f); /* post-filter on */
    const unsigned T = (unsigned)(dub_seconds(cfx_param_canon(0.37f)) * rate + 0.5);
    const unsigned win = (unsigned)(10u * rate / T) * T;
    unsigned pos = 0, done = 0, nw = 0, wcount = 0;
    double rms_hist[64], e = 0.0, level_before = 0.0, level_after = 0.0;
    float peak = 0.0f;
    const unsigned engage = 6u * rate, total = 60u * 10u * rate + 8u * rate;
    while (done < total) {
        if (done == engage) cfx_set_parameter(p, CFX_P_HOLD, 1.0f);
        unsigned blk = 225u;
        const float *in[2] = {edj_in[0] + pos, edj_in[1] + pos};
        float *out[2] = {edj_out[0], edj_out[1]};
        if (pos + blk > musicn) blk = musicn - pos;
        cfx_process(p, in, out, blk);
        for (unsigned i = 0; i < blk; ++i) {
            float wet = edj_out[0][i] - in[0][i];
            unsigned t = done + i;
            if (t >= engage - rate && t < engage) level_before += (double)wet * wet;
            if (t >= engage + rate / 2u && t < engage + rate / 2u + rate) level_after += (double)wet * wet;
            if (t >= engage + 8u * rate) {
                e += (double)wet * wet;
                if (cfx_absf(wet) > peak) peak = cfx_absf(wet);
                if (++wcount == win) {
                    if (nw < 64u) rms_hist[nw++] = sqrt(e / (double)win);
                    e = 0.0;
                    wcount = 0;
                }
            }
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
    printf("dub hold (%s): %u windows of %.2f s, wet rms first %.6f last %.6f, worst relative deviation %.3g, peak %.4f; level after engage / before: %.3f\n", type_name[ty], nw,
           (double)win / (double)rate, rms_hist[0], rms_hist[nw - 1u], dev, (double)peak, surge);
    CFX_T_CHECK(nw >= 59u, "dub hold: only %u windows", nw);
    CFX_T_CHECK(dev < 1.0e-4, "dub %s hold changes the level over ten minutes (deviation %.3g)", type_name[ty], dev);
    CFX_T_CHECK(rms_hist[0] > 0.005, "dub %s hold: frozen loop is silent (%.5f)", type_name[ty], rms_hist[0]);
    CFX_T_CHECK(surge < 1.6 && surge > 0.3, "dub %s hold: level jumps by %.2f when hold engages", type_name[ty], surge);
    cfx_set_parameter(p, CFX_P_HOLD, 0.0f);
    float rel_peak = 0.0f, tail_last = 0.0f;
    for (unsigned b = 0; b < 40u * rate / 225u; ++b) {
        float z[225] = {0};
        const float *zin[2] = {z, z};
        float *out[2] = {edj_aux[0], edj_aux[1]};
        cfx_process(p, zin, out, 225u);
        float m = cfx_t_maxabs(edj_aux[0], 225u);
        if (b < 3u * rate / 225u && m > rel_peak) rel_peak = m;
        tail_last = m;
    }
    CFX_T_CHECK(rel_peak < 1.5f * peak, "dub %s hold release surges: %.4f vs held %.4f", type_name[ty], (double)rel_peak, (double)peak);
    CFX_T_CHECK(tail_last < 1.0e-4f, "dub %s: tail does not decay after hold release (%.3g)", type_name[ty], (double)tail_last);
}

static void render(const char *name, const struct cfx_t_ev *ev, unsigned nev) {
    const unsigned rate = 48000u, n = 8u * rate;
    edj_music(edj_in[0], edj_in[1], n, rate);
    edj_run(CFX_DUB_ECHO, rate, ev, nev, n, 225u);
    char label[64];
    snprintf(label, sizeof label, "dub_echo-%s", name);
    edj_report(label, edj_out[0], edj_out[1], edj_in[0], n, rate);
    edj_wav(label, edj_out[0], edj_out[1], n, rate);
}

static void test_renders(void) {
    const unsigned rate = 48000u;
    printf("listening renders (8 s music-like input, 48 kHz):\n");
    {
        struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, 0.5f}};
        render("centre", ev, 1u);
        float d = cfx_t_maxdiff(edj_out[0], edj_in[0], 8u * rate);
        CFX_T_CHECK(d == 0.0f, "dub centre render differs from the input by %.3g", (double)d);
    }
    { struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, 0.0f}}; render("min", ev, 1u); }
    { struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, 1.0f}}; render("max", ev, 1u); }
    {
        static struct cfx_t_ev ev[200];
        unsigned k = 0;
        for (unsigned i = 0; i < 160u; ++i) {
            float t = (float)i / 159.0f;
            ev[k++] = (struct cfx_t_ev){(uint64_t)i * (8u * rate / 160u), CFX_P_COLOR, t < 0.5f ? 2.0f * t : 2.0f - 2.0f * t};
        }
        render("sweep", ev, k);
    }
    for (unsigned ty = 0; ty < 3u; ++ty) {
        struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, 0.85f}, {0, CFX_P_TYPE, type_val[ty]}, {0, CFX_P_FEEDBACK, 0.6f}, {0, CFX_P_TIME, 0.5f}};
        char nm[32];
        snprintf(nm, sizeof nm, "type-%s", type_name[ty]);
        render(nm, ev, 4u);
    }
    { struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 0.85f}, {0, CFX_P_PARAM, 0.12f}, {0, CFX_P_FEEDBACK, 0.5f}}; render("length-short", ev, 3u); }
    { struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 0.85f}, {0, CFX_P_PARAM, 0.92f}, {0, CFX_P_FEEDBACK, 0.5f}}; render("length-long", ev, 3u); }
    { struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 0.8f}, {0, CFX_P_FEEDBACK, 1.0f}, {0, CFX_P_TYPE, 1.0f}}; render("self-oscillation", ev, 3u); }
    {
        static struct cfx_t_ev ev[100];
        unsigned k = 0;
        ev[k++] = (struct cfx_t_ev){0, CFX_P_COLOR, 0.8f};
        ev[k++] = (struct cfx_t_ev){0, CFX_P_PARAM, 0.5f};
        ev[k++] = (struct cfx_t_ev){(uint64_t)rate / 2u + 480u, CFX_P_HOLD, 1.0f};
        ev[k++] = (struct cfx_t_ev){(uint64_t)5u * rate, CFX_P_HOLD, 0.0f};
        render("hold", ev, k);
        unsigned T = (unsigned)(dub_seconds(0.5) * rate + 0.5);
        double diff = 0.0, ref = 0.0;
        for (unsigned i = 2u * rate; i < 2u * rate + 20000u; ++i) {
            double wa = (double)edj_out[0][i] - (double)edj_in[0][i], wb = (double)edj_out[0][i + T] - (double)edj_in[0][i + T];
            diff += (wa - wb) * (wa - wb);
            ref += wa * wa;
        }
        printf("  hold render: wet periodic with the loop (relative difference one loop later %.2g)\n", sqrt(diff / (ref + 1e-30)));
        CFX_T_CHECK(sqrt(diff / (ref + 1e-30)) < 1.0e-3, "dub hold render is not periodic with the loop");
    }
    {
        static struct cfx_t_ev ev[400];
        unsigned k = 0;
        ev[k++] = (struct cfx_t_ev){0, CFX_P_COLOR, 0.85f};
        ev[k++] = (struct cfx_t_ev){0, CFX_P_FEEDBACK, 0.6f};
        for (unsigned i = 0; i < 160u; ++i) { /* the post filter sweeps down and back, the pre filter up and back */
            float t = (float)i / 159.0f, tri = t < 0.5f ? 2.0f * t : 2.0f - 2.0f * t;
            ev[k++] = (struct cfx_t_ev){(uint64_t)i * (8u * rate / 160u), CFX_P_X1, 0.5f - 0.5f * tri};
            ev[k++] = (struct cfx_t_ev){(uint64_t)i * (8u * rate / 160u), CFX_P_X0, 0.5f + 0.4f * tri};
        }
        render("filters-sweep", ev, k);
    }
    {
        static struct cfx_t_ev ev[100];
        unsigned k = 0;
        ev[k++] = (struct cfx_t_ev){0, CFX_P_COLOR, 0.85f};
        for (unsigned i = 0; i < 80u; ++i) ev[k++] = (struct cfx_t_ev){(uint64_t)i * (8u * rate / 80u), CFX_P_PARAM, 0.15f + 0.7f * (float)i / 79.0f};
        render("timebend", ev, k);
    }
}

/* ---- mutation-hardening tests: numbers written from params/dub_echo.md, never read from cfx_dub_echo.h ---- */

/* The control tables at their targets on a fine grid that includes every breakpoint (delay length by PARAM and TIME, loop gain, input volume,
 * return gain, send, colour), to 1e-5 relative: a few percent in one table entry hides inside the burst-level tolerances above. */
static void test_tables_exact(void) {
    static const unsigned rates[] = {44100u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r) {
        struct cfx_processor *p = edj_make(CFX_DUB_ECHO, 0, rates[r], 2u);
        if (!p) return;
        const struct cfx_dub_echo *e = (const struct cfx_dub_echo *)p;
        const double dmax = (double)e->q.dmax;
        for (int code = 0; code <= 255; ++code) {
            cfx_set_parameter(p, CFX_P_PARAM, cfx_ctl8_norm(code));
            const double want = fmin(fmax(dub_seconds(cfx_param_canon(cfx_ctl8_norm(code))) * (double)rates[r], 8.0), dmax);
            CFX_T_CHECK(fabs(e->st[0].dt - want) <= 2.0e-5 * want, "dub %u Hz PARAM code %d: delay target %.4f samples, design %.4f", rates[r], code, e->st[0].dt, want);
            cfx_set_parameter(p, CFX_P_TIME, cfx_ctl8_norm(code));
            CFX_T_CHECK(fabs(e->st[0].dt - want) <= 2.0e-5 * want, "dub %u Hz TIME code %d: delay target %.4f samples, design %.4f", rates[r], code, e->st[0].dt, want);
        }
    }
    struct cfx_processor *p = edj_make(CFX_DUB_ECHO, 0, 48000u, 2u);
    if (!p) return;
    const struct cfx_dub_echo *e = (const struct cfx_dub_echo *)p;
    for (int k = 0; k <= 40; ++k) {
        const float x = (float)k / 40.0f;
        cfx_set_parameter(p, CFX_P_FEEDBACK, x);
        double want = edj_pwl(ref_fb, 5u, (double)x);
        CFX_T_CHECK(fabs((double)e->sm_fb.t - want) <= 1.0e-5 * (want + 0.01), "dub FEEDBACK %.3f: loop gain %.5f, design %.5f", (double)x, (double)e->sm_fb.t, want);
        cfx_set_parameter(p, CFX_P_LEVEL, x);
        want = edj_pwl(ref_in, 3u, (double)x);
        CFX_T_CHECK(fabs((double)e->sm_in.t - want) <= 1.0e-5 * (want + 0.01), "dub LEVEL %.3f: input volume %.5f, design %.5f", (double)x, (double)e->sm_in.t, want);
        cfx_set_parameter(p, CFX_P_X2, x);
        want = edj_pwl(ref_ret, 4u, (double)x);
        CFX_T_CHECK(fabs((double)e->sm_ret.t - want) <= 1.0e-5 * (want + 0.01), "dub X2 %.3f: return gain %.5f, design %.5f", (double)x, (double)e->sm_ret.t, want);
    }
    for (int code = 0; code <= 255; ++code) {
        cfx_set_parameter(p, CFX_P_COLOR, cfx_ctl8_norm(code));
        const double want = edj_pwl(ref_send, 5u, fabs(edj_bip(code)));
        CFX_T_CHECK(fabs((double)e->sm_send.t - want) <= 1.0e-5 * (want + 0.01), "dub colour code %d: send %.5f, design %.5f", code, (double)e->sm_send.t, want);
    }
}

/* Smoother times of params/dub_echo.md: send and input volume 30 ms, loop gain 50 ms, return 30 ms, hold 40 ms, voice values 60 ms. */
static void test_smoother_times(void) {
    edj_t_smoother("dub send", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_send), CFX_P_COLOR, 0.5f, 1.0f, 30.0);
    edj_t_smoother("dub input volume", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_in), CFX_P_LEVEL, 0.5f, 1.0f, 30.0);
    edj_t_smoother("dub loop gain", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_fb), CFX_P_FEEDBACK, 0.5f, 1.0f, 50.0);
    edj_t_smoother("dub return", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_ret), CFX_P_X2, 0.5f, 1.0f, 30.0);
    edj_t_smoother("dub hold", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_hold), CFX_P_HOLD, 0.0f, 1.0f, 40.0);
    edj_t_smoother("dub loop low-pass (tone)", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_lp), CFX_P_TONE, 0.5f, 1.0f, 60.0);
    edj_t_smoother("dub second low-pass (tone)", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_lp2), CFX_P_TONE, 0.5f, 1.0f, 60.0);
    edj_t_smoother("dub high-pass (type)", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_hp), CFX_P_TYPE, 0.5f, 1.0f, 60.0);
    edj_t_smoother("dub saturator ceiling (type)", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_lim), CFX_P_TYPE, 0.5f, 1.0f, 60.0);
    edj_t_smoother("dub wow (type)", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_wow), CFX_P_TYPE, 0.5f, 1.0f, 60.0);
    edj_t_smoother("dub flutter (type)", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_flut), CFX_P_TYPE, 0.5f, 1.0f, 60.0);
    edj_t_smoother("dub speed limit (type)", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_vmax), CFX_P_TYPE, 0.5f, 1.0f, 60.0);
    edj_t_smoother("dub glide time constant (type)", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, sm_taug), CFX_P_TYPE, 0.5f, 1.0f, 60.0);
}

/* The delay glide per type (params/dub_echo.md voices: tau, speed lag 0.2 tau, speed limit) followed to 0.01 samples, and the time lands exactly. */
static void test_glide_trajectory(void) {
    for (unsigned ty = 0; ty < 3u; ++ty) {
        const struct ref_voice *v = &ref_voices[ty];
        edj_t_glide_trajectory(type_name[ty], CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, st), ref_time, 5u, CFX_P_TYPE, type_val[ty], v->tau_g, 0.2 * v->tau_g, v->vmax, 0.01);
    }
}

/* HOLD: whole-sample times on both channels (also with the stereo spread X3), threshold 0.5. */
static void test_hold_times(void) { edj_t_hold_times("dub", CFX_DUB_ECHO, offsetof(struct cfx_dub_echo, st), CFX_P_X3, ref_time, 5u, 0.8); }

/* The send path clamps at +-8; X2 = 0 (return gain 0) leaves the dry signal bit for bit and the return scales only the wet part. */
static void test_send_clamp_and_return(void) {
    const struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.5f}, {0, CFX_P_PARAM, 0.2f}};
    edj_t_send_clamp("dub", CFX_DUB_ECHO, ev, 3u, 1);
    const unsigned rate = 48000u, n = rate;
    cfx_t_gen_noise(edj_in[0], n, 0.5f, 93u);
    cfx_t_gen_noise(edj_in[1], n, 0.5f, 94u);
    static const float levels[] = {0.0f, 0.25f, 1.0f};
    for (unsigned k = 0; k < 3u; ++k) {
        struct cfx_t_ev e2[4] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.5f}, {0, CFX_P_PARAM, 0.0f}, {0, CFX_P_X2, levels[k]}};
        edj_run(CFX_DUB_ECHO, rate, e2, 4u, n, 480u);
        for (unsigned ch = 0; ch < 2u; ++ch) {
            if (k == 0u) CFX_T_CHECK(cfx_t_maxdiff(edj_out[ch], edj_in[ch], n) == 0.0f, "dub X2 0 ch%u: the output differs from the input (the dry path must stay whole)", ch);
            else CFX_T_CHECK(cfx_t_maxdiff(edj_out[ch], edj_in[ch], rate / 30u) == 0.0f, "dub X2 %.2f ch%u: the dry part before the first repeat is changed", (double)levels[k], ch);
        }
    }
}

/* TYPE is the nearest of three (0 digital, 0.5 tape, 1 analog): just either side of the two boundaries at 0.25 and 0.75. */
static void test_type_boundaries(void) {
    static const float xs[] = {0.0f, 0.1f, 0.24f, 0.26f, 0.4f, 0.5f, 0.6f, 0.74f, 0.76f, 0.9f, 1.0f};
    for (unsigned k = 0; k < sizeof xs / sizeof xs[0]; ++k) {
        struct cfx_processor *p = edj_make(CFX_DUB_ECHO, 0, 48000u, 2u);
        if (!p) return;
        const struct cfx_dub_echo *e = (const struct cfx_dub_echo *)p;
        cfx_set_parameter(p, CFX_P_TYPE, xs[k]);
        const unsigned ty = xs[k] < 0.25f ? 0u : (xs[k] < 0.75f ? 1u : 2u);
        CFX_T_CHECK(fabs((double)e->sm_lp.t - ref_voices[ty].lp) < 0.01 && fabs((double)e->sm_lim.t - ref_voices[ty].lim) < 1.0e-5,
                    "dub TYPE %.2f: loop low-pass %.1f Hz and ceiling %.3f, design %s (%.1f Hz, %.3f)", (double)xs[k], (double)e->sm_lp.t, (double)e->sm_lim.t, type_name[ty], ref_voices[ty].lp, ref_voices[ty].lim);
    }
}

/* The filter knobs engage along a smoothstep: points a quarter and three quarters of the way through the engagement band, where a straight
 * ramp (0.25, 0.75) and the smoothstep (0.156, 0.844) differ. */
static void test_knob_engagement_shape(void) {
    static const float xs[] = {0.48125f, 0.51875f, 0.55625f, 0.44375f};
    for (unsigned k = 0; k < 4u; ++k) {
        for (unsigned which = 0; which < 2u; ++which) {
            struct cfx_processor *p = edj_make(CFX_DUB_ECHO, 0, 48000u, 2u);
            if (!p) return;
            const struct cfx_dub_echo *e = (const struct cfx_dub_echo *)p;
            cfx_set_parameter(p, which ? CFX_P_X1 : CFX_P_X0, xs[k]);
            const struct cfx_dub_knob *kn = which ? &e->post : &e->pre;
            const double u = fmin(1.0, 2.0 * fabs((double)xs[k] - 0.5)) / 0.15, want = ssmooth(u);
            CFX_T_CHECK(fabs((double)kn->amt.t - want) < 1.0e-4, "dub %s knob %.5f: engagement %.5f vs smoothstep %.5f at %.3f of the band", which ? "post" : "pre", (double)xs[k], (double)kn->amt.t, want, u);
        }
    }
}

int main(void) {
    printf("struct sizes: cfx_dub_echo %zu bytes (two 1 s lines of %u floats + state); union cfx_any %zu bytes\n", sizeof(struct cfx_dub_echo), CFX_TAPE_LONG_LEN, sizeof(union cfx_any));
    struct cfx_t_opts o = cfx_t_opts_default();
    o.neutral_centre = 1;
    o.neutral_tol = 0.0f;
    cfx_t_conformance(CFX_DUB_ECHO, &o);
    edj_t_zero_and_alias(CFX_DUB_ECHO, 1);
    edj_t_curve(&cfg);
    edj_t_clicks(&cfg);
    edj_t_independence_mono(&cfg);
    edj_t_extremes(&cfg, 8.0f);
    edj_t_hostile_neutral(&cfg);
    test_time_accuracy();
    test_tail_vs_feedback();
    test_character();
    test_filters();
    test_self_oscillation();
    test_ring_out();
    test_glide_pitch();
    test_measured_curves();
    test_voices();
    test_filter_knobs();
    test_spread();
    test_type_change_during_glide();
    for (unsigned ty = 0; ty < 3u; ++ty) test_hold_ten_minutes(ty);
    test_tables_exact();
    test_smoother_times();
    test_glide_trajectory();
    test_hold_times();
    test_send_clamp_and_return();
    test_type_boundaries();
    test_knob_engagement_shape();
    test_renders();
    {
        struct cfx_t_ev w[9] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 1.0f}, {0, CFX_P_PARAM, 0.9f}, {0, CFX_P_TYPE, 1.0f}, {0, CFX_P_X0, 0.3f}, {0, CFX_P_X1, 0.8f}, {0, CFX_P_X3, 1.0f}, {0, CFX_P_LEVEL, 1.0f}};
        edj_cpu(CFX_DUB_ECHO, w, 8u, "dub_echo worst case (analog, both filters, feedback max, spread)", 10.0);
    }
    return cfx_t_done("test_cfx_dub_echo");
}
