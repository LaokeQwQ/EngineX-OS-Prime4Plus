/* Noise tests: conformance, neutral band, the white source (flat spectrum, statistics, no repetition, channel decorrelation,
 * determinism), noise level (dBFS RMS) vs control code, band-pass shape vs code (Welch spectrum against the analytic response),
 * the input duck, the output bound, clicks across the neutral centre, an independent double-precision oracle on fast knob
 * moves, stability, extreme inputs, stereo independence, mono, CPU and the listening renders (set CFX_LISTEN_DIR). */
#define _POSIX_C_SOURCE 200809L
#include "test_cfx_nsaudio.h"

static float code_f(int code) { return (float)code / 255.0f; }
static double db(double x) { return 20.0 * log10(x > 1e-30 ? x : 1e-30); }

/* Independent fixtures: every number the effect is designed with, copied from params/noise.md and not read from cfx_noise.h, so a
 * mutated table or define in the header cannot move the code and its oracle together. (Update both when the design is tuned.) */
#define FXN_BAND_LO 127
#define FXN_BAND_HI 128
#define FXN_FADE_U 0.06f
static const float fxn_lvl_r_tab[] = {0.00f, -54.0f, 0.10f, -47.0f, 0.25f, -39.5f, 0.50f, -29.0f, 0.75f, -21.0f, 1.00f, -15.0f};
static const float fxn_lvl_l_tab[] = {0.00f, -54.0f, 0.10f, -47.0f, 0.25f, -39.5f, 0.50f, -30.0f, 0.75f, -22.5f, 1.00f, -16.5f};
#define FXN_LVL_N 6u
static const float fxn_duck_tab[] = {0.00f, 0.00f, 0.10f, -0.15f, 0.25f, -1.00f, 0.50f, -3.00f, 0.75f, -5.00f, 1.00f, -7.00f};
#define FXN_DUCK_N 6u
static const float fxn_fc_r_tab[] = {0.00f, 2.000f, 0.25f, 3.907f, 0.50f, 6.229f, 0.75f, 7.966f, 1.00f, 9.344f};
static const float fxn_fc_l_tab[] = {0.00f, 2.000f, 0.50f, 2.907f, 1.00f, 3.907f};
#define FXN_FC_R_N 5u
#define FXN_FC_L_N 3u
static const float fxn_q_tab[] = {0.00f, 0.45f, 0.25f, 0.70f, 0.50f, 1.00f, 0.75f, 2.40f, 1.00f, 8.00f};
#define FXN_Q_N 5u
#define FXN_Q_LEFT 0.55f
#define FXN_Q_MIN 0.25f
#define FXN_MAX_FC 0.45f
#define FXN_TAU_FC 0.025f
#define FXN_TAU_Q 0.025f
#define FXN_TAU_GAIN 0.012f
#define FXN_LIM_KNEE 0.9f
#define FXN_LIM_CEIL 1.4f
#define FXN_SEED0 0x1f123bb5u
#define FXN_SEED1 0x6c078965u
#define FXN_WARMUP 32u
#define FXN_UNIT 1.7320508f

#define BIGN (8u * 48000u)
static float big_in[2][BIGN], big_out[2][BIGN];

/* Table values as the effect uses them. */
struct law { double u, fade, lvl_db, duck_db, oct, q; };
static double dpwl(const float *xy, unsigned n, double x) {
    if (x <= xy[0]) return xy[1];
    for (unsigned i = 1; i < n; ++i)
        if (x <= xy[2u * i]) {
            double x0 = xy[2u * (i - 1u)], x1 = xy[2u * i];
            double t = (x - x0) / (x1 - x0);
            return xy[2u * (i - 1u) + 1u] + (xy[2u * i + 1u] - xy[2u * (i - 1u) + 1u]) * t;
        }
    return xy[2u * (n - 1u) + 1u];
}
static double dsmooth(double x) { x = x < 0 ? 0 : (x > 1 ? 1 : x); return x * x * (3.0 - 2.0 * x); }
static struct law law_of(int code, double param) {
    struct law l;
    double b = 0.0;
    if (code < FXN_BAND_LO) b = -(double)(FXN_BAND_LO - code) / (double)FXN_BAND_LO;
    else if (code > FXN_BAND_HI) b = (double)(code - FXN_BAND_HI) / (double)(255 - FXN_BAND_HI);
    l.u = fabs(b);
    if (b == 0.0) { l.fade = 0.0; l.lvl_db = -200.0; l.duck_db = 0.0; l.oct = fxn_fc_r_tab[1]; l.q = dpwl(fxn_q_tab, FXN_Q_N, param); return l; }
    int left = b < 0.0;
    l.fade = dsmooth(l.u / FXN_FADE_U);
    l.lvl_db = dpwl(left ? fxn_lvl_l_tab : fxn_lvl_r_tab, FXN_LVL_N, l.u);
    l.duck_db = dpwl(fxn_duck_tab, FXN_DUCK_N, l.u);
    l.oct = left ? dpwl(fxn_fc_l_tab, FXN_FC_L_N, l.u) : dpwl(fxn_fc_r_tab, FXN_FC_R_N, l.u);
    l.q = dpwl(fxn_q_tab, FXN_Q_N, param) * (left ? 1.0 + (FXN_Q_LEFT - 1.0) * l.u : 1.0);
    return l;
}
static double law_fc(const struct law *l, unsigned rate) {
    double fc = 20.0 * pow(2.0, l->oct), top = FXN_MAX_FC * rate;
    return fc > top ? top : fc;
}
/* Exact white-noise power gain of the bilinear band-pass of unity peak gain, and its squared response at f. */
static double bp_pg(double g, double k) { return k * g / (1.0 + g * g + g * k); }
static double bp_h2(double g, double k, double f, unsigned rate) {
    double w = tan(3.14159265358979323846 * f / rate) / g;
    return k * k * w * w / ((1.0 - w * w) * (1.0 - w * w) + k * k * w * w);
}

static void test_conformance(void) {
    struct cfx_t_opts o = cfx_t_opts_default();
    o.generates = 1; /* sound from silence: the tail and neutral checks of the kit do not apply; test_neutral and test_reset cover them */
    o.mono_matches_left = 1;
    /* the added noise is soft limited at FXN_LIM_CEIL (1.4) and the kit feeds 0.5-amplitude noise ducked to at least -7 dB: below 1.4 + 0.5 */
    o.peak_limit = 2.0f;
    cfx_t_conformance(CFX_NOISE, &o);
}

/* ---- neutral band ---- */
static void test_neutral(void) {
    unsigned rate = 48000u, n = rate;
    cfx_t_gen_noise(cfx_t_in[0], n, 0.5f, 21u);
    cfx_t_gen_noise(cfx_t_in[1], n, 0.5f, 22u);
    const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
    float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
    static const float centres[] = {0.5f, 127.0f / 255.0f, 128.0f / 255.0f};
    for (unsigned c = 0; c < 3u; ++c) {
        struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 2u);
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, centres[c]}, {0, CFX_P_PARAM, c == 1u ? 1.0f : 0.5f}};
        cfx_t_render(p, in, out, n, 333u, ev, 2u, 0, 0);
        CFX_T_CHECK(cfx_t_maxdiff(cfx_t_out[0][0], cfx_t_in[0], n) == 0.0f && cfx_t_maxdiff(cfx_t_out[0][1], cfx_t_in[1], n) == 0.0f,
                    "centre code %d is not bit-exact dry from the first sample", cfx_ctl8(centres[c]));
    }
    /* hard excursions, then back into the band: settled output is bit-exact dry, with no noise left */
    struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 2u);
    struct cfx_t_ev ev[] = {{0, CFX_P_COLOR, code_f(0)}, {4800, CFX_P_COLOR, code_f(255)}, {9600, CFX_P_PARAM, 1.0f}, {14400, CFX_P_COLOR, code_f(128)}};
    cfx_t_render(p, in, out, n, 333u, ev, 4u, 0, 0);
    float d = 0.0f;
    unsigned settle = 14400u + rate / 2u;
    for (unsigned i = settle; i < n; ++i) d = fmaxf(d, fmaxf(fabsf(cfx_t_out[0][0][i] - cfx_t_in[0][i]), fabsf(cfx_t_out[0][1][i] - cfx_t_in[1][i])));
    CFX_T_CHECK(d == 0.0f, "neutral band after excursions is not bit-exact dry (%.3g)", (double)d);
    unsigned exact = n;
    for (unsigned i = 14400u; i < n; ++i)
        if (cfx_t_out[0][0][i] == cfx_t_in[0][i] && cfx_t_out[0][1][i] == cfx_t_in[1][i]) { exact = i; break; }
    printf("neutral: dry exact %.1f ms after the knob returns to the band (excursion to code 255, PARAM 1)\n", (double)(exact - 14400u) * 1000.0 / rate);
    /* the band edges: codes 127 and 128 are dry, 126 and 129 are not; a silent input in the band stays exactly silent */
    for (int code = 124; code <= 131; ++code) {
        struct cfx_processor *q = cfx_t_make(CFX_NOISE, 1, rate, 2u);
        struct cfx_t_ev e1[1] = {{0, CFX_P_COLOR, code_f(code)}};
        cfx_t_render(q, in, out, n / 2u, 512u, e1, 1u, 0, 0);
        float dd = 0.0f;
        for (unsigned i = n / 4u; i < n / 2u; ++i) dd = fmaxf(dd, fabsf(cfx_t_out[0][0][i] - cfx_t_in[0][i]));
        int in_band = code == 127 || code == 128;
        CFX_T_CHECK(in_band ? dd == 0.0f : dd > 0.0f, "code %d: difference to dry %.3g (band is 127..128)", code, (double)dd);
        printf("  code %3d: max |out - dry| = %.5f on noise 0.5\n", code, (double)dd);
    }
    memset(cfx_t_in[0], 0, n * sizeof(float));
    memset(cfx_t_in[1], 0, n * sizeof(float));
    struct cfx_processor *q = cfx_t_make(CFX_NOISE, 1, rate, 2u);
    struct cfx_t_ev e2[2] = {{0, CFX_P_COLOR, code_f(127)}, {0, CFX_P_PARAM, 1.0f}};
    cfx_t_render(q, in, out, n, 256u, e2, 2u, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(cfx_t_out[0][0], n) == 0.0f && cfx_t_maxabs(cfx_t_out[0][1], n) == 0.0f, "silent input in the neutral band is not silent");
    /* reset during a fade: nothing of the old noise comes out (the colour is neutral again after the reset) */
    struct cfx_processor *r = cfx_t_make(CFX_NOISE, 2, rate, 2u);
    struct cfx_t_ev e3[2] = {{0, CFX_P_COLOR, code_f(255)}, {2400, CFX_P_COLOR, code_f(127)}};
    cfx_t_render(r, in, out, 2500u, 256u, e3, 2u, 0, 0); /* fade-out in progress, band-pass ringing */
    cfx_t_render(r, in, out, 100u, 100u, NULL, 0u, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(cfx_t_out[0][0], 100u) > 0.0f, "no noise during the fade-out (test setup)");
    cfx_reset(r);
    cfx_t_render(r, in, out, 2000u, 256u, NULL, 0u, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(cfx_t_out[0][0], 2000u) == 0.0f && cfx_t_maxabs(cfx_t_out[0][1], 2000u) == 0.0f, "sound after a reset with the colour back in the neutral band");
}

/* ---- the white source ---- */
#define SRC_N (1u << 21)
static float src[2][SRC_N];
static uint32_t src_state[SRC_N];
static int cmp_u32(const void *a, const void *b) {
    uint32_t x = *(const uint32_t *)a, y = *(const uint32_t *)b;
    return x < y ? -1 : (x > y);
}
static void gen_source(unsigned ch) {
    uint32_t s = ch ? FXN_SEED1 : FXN_SEED0;
    for (unsigned i = 0; i < FXN_WARMUP; ++i) (void)cfx_rng_next(&s);
    for (unsigned i = 0; i < SRC_N; ++i) {
        src[ch][i] = cfx_rng_f(&s) * FXN_UNIT;
        if (ch == 0u) src_state[i] = s;
    }
}
static double corr_at(const float *a, const float *b, unsigned n, int lag) {
    double sab = 0, saa = 0, sbb = 0;
    unsigned lo = lag < 0 ? (unsigned)-lag : 0u, hi = n - (lag > 0 ? (unsigned)lag : 0u);
    for (unsigned i = lo; i < hi; ++i) {
        unsigned j = (unsigned)((int)i + lag);
        sab += (double)a[i] * b[j];
        saa += (double)a[i] * a[i];
        sbb += (double)b[j] * b[j];
    }
    return sab / sqrt(saa * sbb);
}
static void test_source(void) {
    gen_source(0);
    gen_source(1);
    double sum = 0, sq = 0, mx = 0;
    for (unsigned i = 0; i < SRC_N; ++i) { sum += src[0][i]; sq += (double)src[0][i] * src[0][i]; if (fabs(src[0][i]) > mx) mx = fabs(src[0][i]); }
    double mean = sum / SRC_N, var = sq / SRC_N - mean * mean;
    printf("source (%u samples): mean %.5f, variance %.5f, peak %.4f\n", SRC_N, mean, var, mx);
    CFX_T_CHECK(fabs(mean) < 5.0 / sqrt((double)SRC_N), "source mean %.5f", mean);
    CFX_T_CHECK(fabs(var - 1.0) < 0.005, "source variance %.5f (unit variance wanted)", var);
    CFX_T_CHECK(mx <= 1.7321, "source peak %.4f over sqrt(3)", mx);
    /* flat spectrum: 16 groups of bins, each within 0.2 dB of the variance (Welch, 1000 frames) */
    static double psd[CFX_NS_PN / 2u];
    unsigned frames = cfx_ns_psd(src[0], SRC_N, psd);
    double worst = 0.0;
    for (unsigned gp = 0; gp < 16u; ++gp) {
        double acc = 0.0;
        for (unsigned k = gp * (CFX_NS_PN / 32u); k < (gp + 1u) * (CFX_NS_PN / 32u); ++k) acc += psd[k];
        double dbv = 10.0 * log10(acc / (CFX_NS_PN / 32u) / var);
        if (fabs(dbv) > worst) worst = fabs(dbv);
    }
    printf("source spectrum (%u frames): worst of 16 band groups %.3f dB from flat\n", frames, worst);
    CFX_T_CHECK(worst < 0.2, "source spectrum is %.3f dB from flat (tolerance 0.2 dB)", worst);
    /* whiteness: autocorrelation at lags 1..200 */
    double wr = 0.0;
    for (int lag = 1; lag <= 200; ++lag) { double r = fabs(corr_at(src[0], src[0], SRC_N, lag)); if (r > wr) wr = r; }
    printf("source autocorrelation, lags 1..200: largest |r| %.5f (5 sigma = %.5f)\n", wr, 5.0 / sqrt((double)SRC_N));
    CFX_T_CHECK(wr < 5.0 / sqrt((double)SRC_N), "source autocorrelation %.5f", wr);
    /* no repetition: every generator state of the window is distinct (the period is 2^32 - 1) */
    qsort(src_state, SRC_N, sizeof src_state[0], cmp_u32);
    unsigned dup = 0;
    for (unsigned i = 1; i < SRC_N; ++i) if (src_state[i] == src_state[i - 1u]) ++dup;
    CFX_T_CHECK(dup == 0u, "%u repeated generator states in %u samples", dup, SRC_N);
    /* decorrelation of the two channels' sources at lags -200..200 */
    double cr = 0.0;
    for (int lag = -200; lag <= 200; ++lag) { double r = fabs(corr_at(src[0], src[1], SRC_N, lag)); if (r > cr) cr = r; }
    printf("source L/R cross-correlation, lags -200..200: largest |r| %.5f\n", cr);
    CFX_T_CHECK(cr < 5.0 / sqrt((double)SRC_N), "source channels correlate (%.5f)", cr);
    /* the effect output: decorrelated channels (wide band: colour 255, PARAM 0) and a run-to-run identical render */
    unsigned rate = 48000u, n = BIGN;
    memset(big_in[0], 0, n * sizeof(float));
    memset(big_in[1], 0, n * sizeof(float));
    const float *in[2] = {big_in[0], big_in[1]};
    float *out[2] = {big_out[0], big_out[1]};
    struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 2u);
    struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 0.0f}};
    cfx_t_render(p, in, out, n, 480u, ev, 2u, 0, 0);
    double c0 = corr_at(big_out[0] + 4800, big_out[1] + 4800, n - 4800u, 0);
    double bound = 5.0 / sqrt((double)n * 0.3);
    printf("effect L/R correlation, colour 255 PARAM 0, silent input: r = %.5f (bound %.5f)\n", c0, bound);
    CFX_T_CHECK(fabs(c0) < bound, "effect channels correlate (r = %.5f)", c0);
    double lagmax = 0;
    for (int lag = -8; lag <= 8; ++lag) { double r = fabs(corr_at(big_out[0] + 4800, big_out[1] + 4800, n - 4900u, lag)); if (r > lagmax) lagmax = r; }
    CFX_T_CHECK(lagmax < bound, "effect channels correlate at some lag (|r| = %.5f)", lagmax);
}

/* ---- level vs code ---- */
static double rms_silent(unsigned rate, float colour, float param, double secs, double skip_s, double *peak) {
    struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 1u);
    cfx_set_parameter(p, CFX_P_COLOR, colour);
    cfx_set_parameter(p, CFX_P_PARAM, param);
    static float z[4096], o[4096];
    const float *in[2] = {z, NULL};
    float *out[2] = {o, NULL};
    unsigned total = (unsigned)(secs * rate), skip = (unsigned)(skip_s * rate), done = 0;
    double acc = 0.0, pk = 0.0;
    unsigned counted = 0;
    while (done < total) {
        unsigned k = total - done < 4096u ? total - done : 4096u;
        cfx_process(p, in, out, k);
        for (unsigned i = 0; i < k; ++i)
            if (done + i >= skip) { acc += (double)o[i] * o[i]; ++counted; if (fabs(o[i]) > pk) pk = fabs(o[i]); }
        done += k;
    }
    if (peak) *peak = pk;
    return sqrt(acc / (double)(counted ? counted : 1u));
}
static void test_levels(void) {
    const unsigned rate = 48000u;
    static const int codes[] = {255, 240, 215, 190, 170, 150, 140, 133, 129, 0, 15, 40, 65, 90, 110, 120, 126};
    static const float params[] = {0.5f, 0.0f, 1.0f};
    double worst = 0.0;
    printf("Noise level (dBFS RMS of the added noise, silent input) vs colour code, 48 kHz; table = fade x level table:\n");
    printf("  code  side    u     |  PARAM 0.5: table  meas  | PARAM 0: table  meas | PARAM 1: table  meas  | band centre Hz (P.5)\n");
    for (unsigned c = 0; c < sizeof codes / sizeof codes[0]; ++c) {
        int code = codes[c];
        printf("  %3d   %s  %5.3f  ", code, code > 127 ? "right" : "left ", law_of(code, 0.5).u);
        for (unsigned pi = 0; pi < 3u; ++pi) {
            struct law l = law_of(code, params[pi]);
            double want = db(l.fade) + l.lvl_db;
            /* narrow bands need long averages: BW about 1.57 fc / Q */
            double fc = law_fc(&l, rate), bw = 1.57 * fc / l.q;
            double secs = 1.0 + 600.0 / (bw > 5.0 ? bw : 5.0);
            if (secs > 30.0) secs = 30.0;
            double got = db(rms_silent(rate, code_f(code), params[pi], secs, 0.4, NULL));
            double tol = 0.5 + 12.0 / (bw * secs > 1.0 ? sqrt(bw * secs) : 1.0) * 0.25;
            if (fabs(got - want) > worst) worst = fabs(got - want);
            CFX_T_CHECK(fabs(got - want) < tol, "code %d PARAM %.1f: noise %.2f dBFS, table %.2f (tol %.2f)", code, (double)params[pi], got, want, tol);
            printf("| %6.1f %6.1f ", want, got);
        }
        struct law l5 = law_of(code, 0.5);
        printf("| %7.0f\n", law_fc(&l5, rate));
    }
    printf("  largest deviation %.2f dB\n", worst);
    /* monotonic in the knob on each side (PARAM 0.5) */
    double last = -200.0;
    for (int code = 129; code <= 255; code += 2) {
        double v = db(rms_silent(rate, code_f(code), 0.5f, 2.0, 0.4, NULL));
        CFX_T_CHECK(v > last - 0.5, "right-side level falls at code %d (%.2f after %.2f dBFS)", code, v, last);
        last = v;
    }
    last = -200.0;
    for (int code = 126; code >= 0; code -= 2) {
        double v = db(rms_silent(rate, code_f(code), 0.5f, 2.0, 0.4, NULL));
        CFX_T_CHECK(v > last - 0.5, "left-side level falls at code %d (%.2f after %.2f dBFS)", code, v, last);
        last = v;
    }
    /* the level does not depend on the rate */
    for (unsigned r = 0; r < 3u; ++r) {
        static const unsigned rates[] = {22050u, 44100u, 96000u};
        double got = db(rms_silent(rates[r], code_f(230), 0.5f, 3.0, 0.4, NULL));
        struct law l = law_of(230, 0.5);
        CFX_T_CHECK(fabs(got - (db(l.fade) + l.lvl_db)) < 0.5, "level at %u Hz is %.2f dBFS, table %.2f", rates[r], got, db(l.fade) + l.lvl_db);
        printf("  rate %u: code 230 -> %.2f dBFS (table %.2f)\n", rates[r], got, db(l.fade) + l.lvl_db);
    }
}

/* ---- band-pass shape ---- */
static void test_shape(void) {
    const unsigned rate = 48000u, n = BIGN;
    static const int codes[] = {255, 200, 160, 0, 60};
    static const float params[] = {0.5f, 0.25f, 0.75f, 0.5f, 0.5f};
    memset(big_in[0], 0, n * sizeof(float));
    const float *in[2] = {big_in[0], NULL};
    float *out[2] = {big_out[0], NULL};
    for (unsigned c = 0; c < 5u; ++c) {
        struct law l = law_of(codes[c], params[c]);
        double fc = law_fc(&l, rate);
        double g = tan(3.14159265358979323846 * fc / rate), k = 1.0 / (l.q > FXN_Q_MIN ? l.q : FXN_Q_MIN), pg = bp_pg(g, k);
        double lvl = l.fade * pow(10.0, l.lvl_db / 20.0);
        struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 1u);
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(codes[c])}, {0, CFX_P_PARAM, params[c]}};
        cfx_t_render(p, in, out, n, 480u, ev, 2u, 0, 0);
        static double psd[CFX_NS_PN / 2u];
        cfx_ns_psd(big_out[0] + 4800, n - 4800u, psd);
        double peak_exp = lvl * lvl / pg, worst = 0.0, best_f = 0.0, best_p = 0.0;
        printf("band shape, code %d PARAM %.2f: centre %.0f Hz, Q %.2f (-3 dB width %.0f Hz)\n", codes[c], (double)params[c], fc, l.q, fc / l.q);
        for (int j = -12; j <= 12; ++j) {
            double fm = fc * pow(2.0, j / 3.0);
            if (fm < 90.0 || fm * pow(2.0, 1.0 / 6.0) > 0.45 * rate) continue;
            double meas = cfx_ns_psd_band(psd, rate, fm * pow(2.0, -1.0 / 6.0), fm * pow(2.0, 1.0 / 6.0));
            double gm = bp_h2(g, k, fm, rate) * lvl * lvl / pg;
            /* the expected band mean (the response is not flat inside a third-octave band): integrate it the same way */
            double acc = 0.0;
            unsigned cnt = 0;
            for (unsigned b = 1; b < CFX_NS_PN / 2u; ++b) {
                double f = (double)b * rate / CFX_NS_PN;
                if (f >= fm * pow(2.0, -1.0 / 6.0) && f < fm * pow(2.0, 1.0 / 6.0)) { acc += bp_h2(g, k, f, rate) * lvl * lvl / pg; ++cnt; }
            }
            if (cnt) gm = acc / cnt;
            double dev = 10.0 * log10((meas + 1e-30) / (gm + 1e-30));
            if (meas > best_p) { best_p = meas; best_f = fm; }
            if (gm > peak_exp * 1e-3) {
                if (fabs(dev) > worst) worst = fabs(dev);
                CFX_T_CHECK(fabs(dev) < 1.0, "code %d: band at %.0f Hz is %.2f dB from the analytic response", codes[c], fm, dev);
            }
        }
        printf("  strongest third-octave band at %.0f Hz (expected near %.0f), worst deviation from the analytic response %.2f dB\n", best_f, fc, worst);
        if (l.q >= 1.0) CFX_T_CHECK(fabs(log2(best_f / fc)) < 0.34, "code %d: strongest band at %.0f Hz, centre %.0f Hz", codes[c], best_f, fc);
    }
}

/* ---- input duck and output bound ---- */
static void test_duck_bound(void) {
    const unsigned rate = 48000u, n = rate * 2u;
    const double f = 1000.0, amp = 0.5;
    static const int codes[] = {255, 230, 200, 160, 140, 133, 20, 60, 95, 120};
    printf("input duck (1 kHz sine 0.5, lock-in over 1 s) vs table:\n");
    for (unsigned c = 0; c < sizeof codes / sizeof codes[0]; ++c) {
        struct law l = law_of(codes[c], 0.5);
        cfx_t_gen_sine(cfx_t_in[0], n, f, rate, (float)amp);
        struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 1u);
        const float *in[2] = {cfx_t_in[0], NULL};
        float *out[2] = {cfx_t_out[0][0], NULL};
        struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, code_f(codes[c])}};
        cfx_t_render(p, in, out, n, 480u, ev, 1u, 0, 0);
        double sr = 0, si = 0, w2 = 0;
        for (unsigned i = n / 2u; i < n; ++i) {
            double ph = 6.283185307179586 * f * (double)i / rate;
            sr += (double)cfx_t_out[0][0][i] * sin(ph);
            si += (double)cfx_t_out[0][0][i] * cos(ph);
            w2 += 1.0;
        }
        double gain = 2.0 * sqrt(sr * sr + si * si) / (w2 * amp);
        double want = l.duck_db;
        printf("  code %3d: duck table %+5.2f dB, measured %+6.2f dB\n", codes[c], want, db(gain));
        CFX_T_CHECK(fabs(db(gain) - want) < 0.15, "code %d: input gain %.2f dB, table %.2f dB", codes[c], db(gain), want);
    }
    /* the duck is monotonic and never deeper than the end stop */
    CFX_T_CHECK(fxn_duck_tab[2 * (FXN_DUCK_N - 1u) + 1u] >= -7.01f, "duck deeper than -7 dB at the end stop");
    /* bound: full-scale square and sine inputs over a grid of codes and PARAM, every rate: |out| < duck + noise ceiling */
    double worst = 0.0, worst_margin = 1e9;
    static const unsigned rates[] = {22050u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r) {
        unsigned nn = rates[r] / 2u;
        for (unsigned i = 0; i < nn; ++i) cfx_t_in[0][i] = (i & 63u) < 32u ? 1.0f : -1.0f;
        cfx_t_gen_sine(cfx_t_in[1], nn, 90.0, rates[r], 1.0f);
        for (int code = 0; code <= 255; code += 5)
            for (unsigned pi = 0; pi < 3u; ++pi) {
                struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rates[r], 2u);
                const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
                float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
                struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(code)}, {0, CFX_P_PARAM, 0.5f * (float)pi}};
                cfx_t_render(p, in, out, nn, 512u, ev, 2u, 0, 0);
                struct law l = law_of(code, 0.5 * pi);
                double bound = pow(10.0, l.duck_db / 20.0) + FXN_LIM_CEIL;
                for (unsigned ch = 0; ch < 2u; ++ch) {
                    float pk = cfx_t_maxabs(cfx_t_out[0][ch], nn);
                    if (pk > worst) worst = pk;
                    if (bound - pk < worst_margin) worst_margin = bound - pk;
                    CFX_T_CHECK(pk < bound, "%u Hz code %d PARAM %.1f: peak %.3f over the bound %.3f", rates[r], code, 0.5 * pi, (double)pk, bound);
                }
            }
    }
    printf("output bound, full-scale square and 90 Hz sine over all codes (step 5) x PARAM x 22.05/48/96 kHz: worst peak %.3f (bound = duck + %.1f)\n", worst, (double)FXN_LIM_CEIL);
}

/* ---- clicks ---- */
static void test_clicks(void) {
    const unsigned rate = 48000u, n = rate;
    const double amp = 0.5, f = 220.0;
    static const float jumps[][2] = {{0.0f, 1.0f}, {1.0f, 0.0f}, {0.3f, 0.7f}, {0.7f, 0.3f}, {0.49f, 0.51f}, {0.2f, 0.5f}, {0.5f, 0.85f}, {1.0f, 0.5f}, {0.5f, 0.0f}};
    for (int silent = 0; silent < 2; ++silent) {
        if (silent) memset(cfx_t_in[0], 0, n * sizeof(float)); else cfx_t_gen_sine(cfx_t_in[0], n, f, rate, (float)amp);
        const float *in[2] = {cfx_t_in[0], NULL};
        float *out[2] = {cfx_t_out[0][0], NULL};
        for (unsigned j = 0; j < sizeof jumps / sizeof jumps[0]; ++j) {
            struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 1u);
            struct cfx_t_ev ev[] = {{0, CFX_P_COLOR, jumps[j][0]}, {rate / 2u, CFX_P_COLOR, jumps[j][1]}};
            cfx_t_render(p, in, out, n, 512u, ev, 2u, 0, 0);
            /* the click detector: the largest sample step around the jump against the largest step of the settled signal at
             * either end (noise steps are random, so the reference is the louder of the two ends) */
            float s_before = cfx_t_maxstep(cfx_t_out[0][0] + rate / 2u - 4000u, 3500u), s_after = cfx_t_maxstep(cfx_t_out[0][0] + rate - 5000u, 4500u);
            float s_jump = cfx_t_maxstep(cfx_t_out[0][0] + rate / 2u - 100u, 3200u);
            float ref = fmaxf(s_before, s_after);
            double ratio = s_jump / (double)ref;
            CFX_T_CHECK(ratio < 1.25, "%s jump %.2f -> %.2f: step %.4f is %.2fx the larger settled end (%.4f)", silent ? "silent" : "sine", (double)jumps[j][0], (double)jumps[j][1],
                        (double)s_jump, ratio, (double)ref);
            printf("  %-6s jump %.2f -> %.2f: largest step %.4f, %.2fx the settled ends (%.4f / %.4f)\n", silent ? "silent" : "sine", (double)jumps[j][0], (double)jumps[j][1], (double)s_jump,
                   ratio, (double)s_before, (double)s_after);
        }
    }
    /* engage from silence: the first samples of the noise start from zero and grow (no step) */
    memset(cfx_t_in[0], 0, n * sizeof(float));
    const float *in[2] = {cfx_t_in[0], NULL};
    float *out[2] = {cfx_t_out[0][0], NULL};
    struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 1u);
    struct cfx_t_ev ev[] = {{0, CFX_P_COLOR, 0.5f}, {4000u, CFX_P_COLOR, 1.0f}};
    cfx_t_render(p, in, out, 12000u, 512u, ev, 2u, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(cfx_t_out[0][0], 4000u) == 0.0f, "noise before the engage");
    float first = cfx_t_maxabs(cfx_t_out[0][0] + 4000u, 32u), later = cfx_t_maxabs(cfx_t_out[0][0] + 4000u + 6000u, 2000u);
    printf("  engage: peak in the first 32 samples %.5f, peak after 125 ms %.3f\n", (double)first, (double)later);
    float step_first = cfx_t_maxstep(cfx_t_out[0][0] + 4000u, 64u), step_later = cfx_t_maxstep(cfx_t_out[0][0] + 4000u + 6000u, 2000u);
    printf("  engage: largest step in the first 64 samples %.5f, later %.4f\n", (double)step_first, (double)step_later);
    CFX_T_CHECK(step_first < 0.15f * step_later, "engage is abrupt: largest step in the first 64 samples %.4f vs %.4f later", (double)step_first, (double)step_later);
    /* the knob as a real control path delivers it: one code per 4 ms across the whole range and back, no lattice or smoothing artefacts */
    cfx_t_gen_sine(cfx_t_in[0], n, f, rate, (float)amp);
    struct cfx_processor *q = cfx_t_make(CFX_NOISE, 1, rate, 1u);
    static struct cfx_t_ev evs[1200];
    unsigned nev = 0;
    for (unsigned k = 0; k < 1020u && (k * 192u) < n; ++k) {
        int code = k < 510u ? (int)(k >> 1) : 255 - (int)((k - 510u) >> 1);
        evs[nev++] = (struct cfx_t_ev){k * 192u, CFX_P_COLOR, code_f(code)};
    }
    cfx_t_render(q, in, out, n, 512u, evs, nev, 0, 0);
    double st = cfx_t_maxstep(cfx_t_out[0][0], n);
    /* the noise itself sets the scale: compare with the largest step of the same noise at the loudest setting */
    double ref = cfx_t_maxstep(cfx_t_out[0][0] + rate / 2u - 2400u, 4800u);
    printf("  code-by-code knob sweep: largest step %.4f, loudest region's step %.4f\n", st, ref);
    CFX_T_CHECK(st < 1.6 * (ref > 0.1 ? ref : 0.1), "knob sweep by single codes steps %.4f", st);
}

/* ---- the double-precision oracle: the same law, per sample, libm, exact smoothers (control events at the lattice tick) ---- */
struct osm { double y, t, e, k; };
static void osm_set(struct osm *s, double t) { s->e += s->t - t; s->t = t; }
/* the value at this sample, then one step: an event at sample i leaves the value at i unchanged (continuity) */
static double osm_step(struct osm *s) { s->y = s->t + s->e; s->e *= s->k; return s->y; }
static void oracle_targets(int code, double param, double *gain, double *duck, double *oct, double *q) {
    struct law l = law_of(code, param);
    if (l.u == 0.0) { *gain = 0.0; *duck = 1.0; } else { *gain = l.fade * pow(10.0, l.lvl_db / 20.0); *duck = pow(10.0, l.duck_db / 20.0); }
    *oct = l.oct;
    *q = l.q;
}
static double oracle_soft(double x) {
    double a = fabs(x), k = FXN_LIM_KNEE, c = FXN_LIM_CEIL;
    if (a <= k) return x;
    double y = k + (c - k) * tanh((a - k) / (c - k));
    return x < 0 ? -y : y;
}
static double oracle_buf[CFX_T_MAXN];
/* quantise: events take effect at the next lattice tick (the documented behaviour); 0 = at the exact sample for the informational run */
/* Independent expectation of the 8-bit PARAM control (QA item 3): the value of its code, code 128 being exactly 0.5. */
static double o_param_canon(double v) {
    int c = v <= 0.0 ? 0 : (v >= 1.0 ? 255 : (int)floor(v * 255.0 + 0.5));
    return c == 128 ? 0.5 : (double)c / 255.0;
}
static void oracle_run(const float *x, double *y, unsigned n, unsigned rate, const struct cfx_t_ev *ev, unsigned nev, int code0, double p0, int quantise) {
    p0 = o_param_canon(p0);
    double tau_c = FXN_TAU_FC, tau_q = FXN_TAU_Q, tau_g = FXN_TAU_GAIN;
    struct osm o, q, g, d;
    double gt, dt, ot, qt;
    oracle_targets(code0, p0, &gt, &dt, &ot, &qt);
    o = (struct osm){ot, ot, 0, exp(-1.0 / (tau_c * rate))};
    q = (struct osm){qt, qt, 0, exp(-1.0 / (tau_q * rate))};
    g = (struct osm){gt, gt, 0, exp(-1.0 / (tau_g * rate))};
    d = (struct osm){dt, dt, 0, exp(-1.0 / (tau_g * rate))};
    int code = code0;
    double param = p0;
    uint32_t seed = FXN_SEED0;
    for (unsigned i = 0; i < FXN_WARMUP; ++i) (void)cfx_rng_next(&seed);
    double ic1 = 0, ic2 = 0;
    unsigned e = 0;
    for (unsigned i = 0; i < n; ++i) {
        while (e < nev && (quantise ? ((ev[e].at + 15u) & ~15u) : ev[e].at) <= i) {
            if (ev[e].id == CFX_P_COLOR) code = cfx_ctl8(ev[e].v); else if (ev[e].id == CFX_P_PARAM) param = o_param_canon(ev[e].v);
            oracle_targets(code, param, &gt, &dt, &ot, &qt);
            osm_set(&g, gt); osm_set(&d, dt); osm_set(&o, ot); osm_set(&q, qt);
            ++e;
        }
        double oo = osm_step(&o), qq = osm_step(&q), gg = osm_step(&g), dd = osm_step(&d);
        double fc = fmin(20.0 * pow(2.0, oo), FXN_MAX_FC * rate);
        double gcoef = tan(3.14159265358979323846 * fc / rate), k = 1.0 / fmax(qq, (double)FXN_Q_MIN);
        double a1 = 1.0 / (1.0 + gcoef * (gcoef + k)), a2 = gcoef * a1, a3 = gcoef * a2;
        double norm = sqrt(k * (1.0 + gcoef * gcoef + gcoef * k) / gcoef);
        double w = (double)((int32_t)cfx_rng_next(&seed)) * (1.0 / 2147483648.0) * 1.7320508075688772;
        double v3 = w - ic2, v1 = a1 * ic1 + a2 * v3, v2 = ic2 + a2 * ic1 + a3 * v3;
        ic1 = 2.0 * v1 - ic1;
        ic2 = 2.0 * v2 - ic2;
        y[i] = dd * x[i] + oracle_soft(v1 * norm * gg);
    }
}
static void test_oracle(void) {
    static const unsigned rates[] = {44100u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r) {
        unsigned rate = rates[r], n = rate * 12u / 10u;
        for (unsigned i = 0; i < n; ++i) cfx_t_in[0][i] = 0.3f * (float)sin(6.283185307179586 * 180.0 * (double)i / rate);
        struct cfx_t_ev ev[] = {
            {rate / 5u, CFX_P_COLOR, code_f(5)},     {rate * 35u / 100u, CFX_P_COLOR, code_f(126)},  {rate / 2u, CFX_P_COLOR, code_f(250)},
            {rate * 62u / 100u + 3u, CFX_P_COLOR, code_f(140)}, {rate * 62u / 100u + 3u, CFX_P_PARAM, 0.9f}, {rate * 80u / 100u + 5u, CFX_P_COLOR, code_f(131)},
            {rate * 85u / 100u + 1u, CFX_P_COLOR, code_f(40)},   {rate * 90u / 100u, CFX_P_COLOR, code_f(200)}, {rate * 95u / 100u + 9u, CFX_P_COLOR, code_f(90)},
            {rate * 95u / 100u + 10u, CFX_P_PARAM, 0.1f},
        };
        unsigned nev = sizeof ev / sizeof ev[0];
        struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 1u);
        const float *in[2] = {cfx_t_in[0], NULL};
        float *out[2] = {cfx_t_out[0][0], NULL};
        cfx_set_parameter(p, CFX_P_COLOR, code_f(100));
        cfx_t_render(p, in, out, n, 97u, ev, nev, 0, 0);
        double worst[2] = {0, 0}, rms = 0.0;
        float pk = 0.0f;
        for (int quant = 1; quant >= 0; --quant) {
            oracle_run(cfx_t_in[0], oracle_buf, n, rate, ev, nev, 100, 0.5, quant);
            for (unsigned i = 0; i < n; ++i) {
                double dif = fabs((double)cfx_t_out[0][0][i] - oracle_buf[i]);
                if (dif > worst[quant]) worst[quant] = dif;
                if (quant) { rms += oracle_buf[i] * oracle_buf[i]; if (fabsf(cfx_t_out[0][0][i]) > pk) pk = fabsf(cfx_t_out[0][0][i]); }
            }
        }
        rms = sqrt(rms / n);
        printf("oracle %u Hz: fast knob moves, max |noise - oracle| = %.3g with the lattice rule (%.3g with events at the exact sample), signal rms %.3f, peak %.3f\n", rate, worst[1], worst[0], rms, (double)pk);
        CFX_T_CHECK(worst[1] < 0.006 * pk, "%u Hz: output differs from the per-sample oracle by %.3g (peak %.3f)", rate, worst[1], (double)pk);
        CFX_T_CHECK(worst[0] < 0.1, "%u Hz: output differs from the exact-event oracle by %.3g", rate, worst[0]);
    }
}

/* ---- stability ---- */
static double radius(double g, double k) {
    double a1 = 1.0 / (1.0 + g * (g + k)), a2 = g * a1, a3 = g * a2;
    double m00 = 2.0 * a1 - 1.0, m01 = -2.0 * a2, m10 = 2.0 * a2, m11 = 2.0 * (1.0 - a3) - 1.0;
    double tr = m00 + m11, det = m00 * m11 - m01 * m10, disc = tr * tr - 4.0 * det;
    if (disc < 0) return sqrt(det);
    return fmax(fabs((tr + sqrt(disc)) / 2.0), fabs((tr - sqrt(disc)) / 2.0));
}
static void test_stability(void) {
    static const unsigned rates[] = {22050u, 32000u, 44100u, 48000u, 88200u, 96000u};
    double worst = 0.0;
    unsigned cases = 0;
    for (unsigned r = 0; r < 6u; ++r)
        for (int ci = 0; ci <= 80; ++ci) {
            double fc = 20.0 * pow(0.45 * rates[r] / 20.0, ci / 80.0), g = tan(3.14159265358979323846 * fc / rates[r]);
            for (int qi = 0; qi <= 24; ++qi) {
                double q = 0.15 * pow(12.0 / 0.15, qi / 24.0);
                double rad = radius(g, 1.0 / q);
                if (rad > worst) worst = rad;
                ++cases;
            }
        }
    printf("stability: %u (centre x Q x rate) cases, largest pole radius %.9f\n", cases, worst);
    CFX_T_CHECK(worst < 1.0, "pole outside the unit circle (%.9f)", worst);
    /* the linearly interpolated coefficients between two lattice ticks: midpoints of the largest moves a lattice step can make */
    double worst_mid = 0.0;
    for (unsigned r = 0; r < 6u; ++r)
        for (int ci = 0; ci < 80; ++ci)
            for (int qi = 0; qi < 24; ++qi) {
                double fc0 = 20.0 * pow(0.45 * rates[r] / 20.0, ci / 80.0), fc1 = 20.0 * pow(0.45 * rates[r] / 20.0, (ci + 1) / 80.0);
                double q0 = 0.15 * pow(12.0 / 0.15, qi / 24.0), q1 = 0.15 * pow(12.0 / 0.15, (qi + 1) / 24.0);
                double g0 = tan(3.14159265358979323846 * fc0 / rates[r]), g1 = tan(3.14159265358979323846 * fc1 / rates[r]), k0 = 1.0 / q0, k1 = 1.0 / q1;
                double a0[3] = {1.0 / (1.0 + g0 * (g0 + k0)), 0, 0}, a1[3] = {1.0 / (1.0 + g1 * (g1 + k1)), 0, 0};
                a0[1] = g0 * a0[0]; a0[2] = g0 * a0[1]; a1[1] = g1 * a1[0]; a1[2] = g1 * a1[1];
                double a1m = 0.5 * (a0[0] + a1[0]), a2m = 0.5 * (a0[1] + a1[1]), a3m = 0.5 * (a0[2] + a1[2]);
                double m00 = 2.0 * a1m - 1.0, m01 = -2.0 * a2m, m10 = 2.0 * a2m, m11 = 2.0 * (1.0 - a3m) - 1.0;
                double tr = m00 + m11, det = m00 * m11 - m01 * m10, disc = tr * tr - 4.0 * det;
                double rad = disc < 0 ? sqrt(det) : fmax(fabs((tr + sqrt(disc)) / 2.0), fabs((tr - sqrt(disc)) / 2.0));
                if (rad > worst_mid) worst_mid = rad;
            }
    printf("stability: interpolated midpoints between neighbouring settings (1/80 of the range in centre, 1/24 in Q): largest pole radius %.9f\n", worst_mid);
    CFX_T_CHECK(worst_mid < 1.0, "interpolated coefficients leave the unit circle (%.9f)", worst_mid);
    /* random control sequences, hot input, every rate */
    for (unsigned r = 0; r < 6u; ++r) {
        unsigned rate = rates[r], n = rate * 2u;
        if (n > CFX_T_MAXN) n = CFX_T_MAXN;
        struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 2u);
        uint32_t s = 99u + r;
        for (unsigned i = 0; i < n; ++i) { cfx_t_in[0][i] = cfx_rng_f(&s) * 2.0f; cfx_t_in[1][i] = (i & 1023u) < 512u ? 1.0f : -1.0f; }
        float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
        const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
        static struct cfx_t_ev ev[2000];
        unsigned nev = 0;
        for (unsigned at = 0; at < n && nev + 2u < 2000u; at += 1u + (cfx_rng_next(&s) % 900u)) {
            ev[nev++] = (struct cfx_t_ev){at, CFX_P_COLOR, (float)(cfx_rng_next(&s) & 255u) / 255.0f};
            ev[nev++] = (struct cfx_t_ev){at, CFX_P_PARAM, (float)(cfx_rng_next(&s) & 255u) / 255.0f};
        }
        cfx_t_render(p, in, out, n, 100u + r * 37u, ev, nev, 0, 0);
        for (unsigned ch = 0; ch < 2u; ++ch) {
            struct cfx_t_stat st = cfx_t_stat_of(cfx_t_out[0][ch], n);
            /* the input here is up to +-2 ducked to at least -7 dB, plus the noise ceiling */
            CFX_T_CHECK(st.nonfinite == 0u && st.denormal == 0u && st.peak < 3.5f, "random sequence %u Hz ch%u: %u non-finite, %u denormal, peak %.2f", rate, ch, st.nonfinite, st.denormal, (double)st.peak);
        }
    }
    /* absurd inputs: NaN, infinity, 1e30, then normal audio again must come out clean */
    struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, 48000u, 2u);
    unsigned n = 4800u;
    for (unsigned i = 0; i < n; ++i) { cfx_t_in[0][i] = 0.3f * (float)sin(i * 0.05); cfx_t_in[1][i] = cfx_t_in[0][i]; }
    cfx_t_in[0][100] = (float)NAN; cfx_t_in[0][101] = INFINITY; cfx_t_in[0][102] = -INFINITY; cfx_t_in[0][200] = 1.0e30f; cfx_t_in[1][300] = -3.0e38f;
    float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
    const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
    struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(240)}, {0, CFX_P_PARAM, 1.0f}};
    cfx_t_render(p, in, out, n, 480u, ev, 2u, 0, 0);
    unsigned bad = 0;
    float worst_pk = 0.0f;
    for (unsigned ch = 0; ch < 2u; ++ch)
        for (unsigned i = 0; i < n; ++i) {
            if (!isfinite(cfx_t_out[0][ch][i])) ++bad;
            if (i >= 1000u && fabsf(cfx_t_out[0][ch][i]) > worst_pk) worst_pk = fabsf(cfx_t_out[0][ch][i]);
        }
    CFX_T_CHECK(bad == 0u, "%u non-finite samples after NaN / inf / huge input", bad);
    CFX_T_CHECK(worst_pk < 2.0f, "output after NaN / inf / huge input peaks at %.3f", (double)worst_pk);
}

/* ---- stereo independence and mono ---- */
static void test_independence_mono(void) {
    const unsigned rate = 48000u, n = 9600u;
    struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 2u);
    cfx_t_gen_impulse(cfx_t_in[0], n, 10u, 0.9f);
    memset(cfx_t_in[1], 0, n * sizeof(float));
    const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
    float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
    struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(240)}, {0, CFX_P_PARAM, 0.6f}};
    cfx_t_render(p, in, out, n, 256u, ev, 2u, 0, 0);
    /* the right channel is the noise of the right channel only: it equals a run whose left input is silent */
    struct cfx_processor *q = cfx_t_make(CFX_NOISE, 1, rate, 2u);
    memset(cfx_t_in[0], 0, n * sizeof(float));
    float *out1[2] = {cfx_t_out[1][0], cfx_t_out[1][1]};
    cfx_t_render(q, in, out1, n, 256u, ev, 2u, 0, 0);
    CFX_T_CHECK(cfx_t_maxdiff(cfx_t_out[0][1], cfx_t_out[1][1], n) == 0.0f, "an impulse on the left leaks into the right");
    CFX_T_CHECK(cfx_t_maxabs(cfx_t_out[0][0], n) > 0.01f, "no response on the left");
    CFX_T_CHECK(cfx_get_latency_samples(p) == 0u, "latency not 0");
    /* mono equals the left channel of a stereo run (same left channel noise stream) */
    cfx_t_gen_noise(cfx_t_in[0], n, 0.4f, 31u);
    cfx_t_gen_noise(cfx_t_in[1], n, 0.4f, 32u);
    struct cfx_processor *s2 = cfx_t_make(CFX_NOISE, 0, rate, 2u);
    cfx_t_render(s2, in, out, n, 256u, ev, 2u, 0, 0);
    struct cfx_processor *m1 = cfx_t_make(CFX_NOISE, 1, rate, 1u);
    const float *min[2] = {cfx_t_in[0], NULL};
    float *mout[2] = {cfx_t_out[1][0], NULL};
    cfx_t_render(m1, min, mout, n, 77u, ev, 2u, 0, 0);
    CFX_T_CHECK(cfx_t_maxdiff(cfx_t_out[0][0], cfx_t_out[1][0], n) == 0.0f, "mono output differs from the left channel of a stereo run");
}

/* ---- determinism: a fixed render has one checksum on every architecture and every run ---- */
static uint64_t fnv(const float *x, unsigned n, uint64_t h) {
    for (unsigned i = 0; i < n; ++i) {
        uint32_t u = cfx_f2u(x[i]);
        for (unsigned b = 0; b < 4u; ++b) { h ^= (u >> (8u * b)) & 0xffu; h *= 1099511628211ull; }
    }
    return h;
}
static uint64_t fixed_render_hash(void) {
    const unsigned rate = 48000u, n = rate;
    cfx_t_gen_noise(cfx_t_in[0], n, 0.3f, 5u);
    cfx_t_gen_noise(cfx_t_in[1], n, 0.3f, 6u);
    const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
    float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
    struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 2u);
    static struct cfx_t_ev ev[8];
    ev[0] = (struct cfx_t_ev){0, CFX_P_COLOR, code_f(200)};
    ev[1] = (struct cfx_t_ev){0, CFX_P_PARAM, 0.7f};
    ev[2] = (struct cfx_t_ev){12000, CFX_P_COLOR, code_f(30)};
    ev[3] = (struct cfx_t_ev){24000, CFX_P_COLOR, code_f(127)};
    ev[4] = (struct cfx_t_ev){30000, CFX_P_COLOR, code_f(255)};
    ev[5] = (struct cfx_t_ev){30000, CFX_P_PARAM, 1.0f};
    cfx_t_render(p, in, out, n, 225u, ev, 6u, 0, 0);
    return fnv(cfx_t_out[0][1], n, fnv(cfx_t_out[0][0], n, 14695981039346656037ull));
}
static void test_determinism(void) {
    uint64_t h = fixed_render_hash(), h2 = fixed_render_hash();
    CFX_T_CHECK(h == h2, "two identical renders differ");
    /* measured on aarch64 and armhf (-ffp-contract=off); re-pinned from 0x30bcb0685e3576ae: PARAM 0.7 is now canonicalised to its 8-bit code (QA item 3) */
    CFX_T_CHECK(h == 0xecd21379a55846a2ull, "fixed render checksum %016llx differs from the recorded 0xecd21379a55846a2 (architecture or algorithm change)", (unsigned long long)h);
    printf("determinism: fixed 1 s stereo render checksum %016llx (compare native and armhf with -ffp-contract=off)\n", (unsigned long long)h);
}

static void test_cpu(void) {
    const unsigned rate = 48000u, blk = 225u, blocks = 4000u;
    struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 2u);
    static float a[2][225], b[2][225];
    uint32_t s = 5u;
    for (unsigned i = 0; i < blk; ++i) { a[0][i] = 0.5f * cfx_rng_f(&s); a[1][i] = 0.5f * cfx_rng_f(&s); }
    const float *in[2] = {a[0], a[1]};
    float *out[2] = {b[0], b[1]};
    double worst = 0.0, total = 0.0, first = 0.0;
    for (unsigned k = 0; k < blocks; ++k) {
        /* worst case: noise on, high Q, the knob moves every block so the coefficients are rebuilt at every lattice tick */
        cfx_set_parameter(p, CFX_P_COLOR, code_f(150 + (int)(k * 7u % 100u)));
        cfx_set_parameter(p, CFX_P_PARAM, 0.9f);
        double t0 = cfx_ns_now();
        cfx_process(p, in, out, blk);
        double dt = cfx_ns_now() - t0;
        total += dt;
        if (k == 0u) first = dt;
        else if (dt > worst) worst = dt;
    }
    double block_s = blk / (double)rate;
    printf("CPU (this host, 48 kHz, 225 frames, stereo, knob moving every block): average %.1f us = %.2f %% of the block, worst of the later blocks %.1f us = %.2f %% (first block %.1f us)\n",
           total / blocks * 1e6, total / blocks / block_s * 100.0, worst * 1e6, worst / block_s * 100.0, first * 1e6);
    CFX_T_CHECK(!CFX_T_TIMED || total / blocks / block_s < 0.10, "average CPU %.2f %% over 10 %%", total / blocks / block_s * 100.0);
}

/* ---- listening renders ---- */
static void render_variant(const char *dir, const char *name, float colour, float param, int sweep) {
    unsigned rate = CFX_NS_MUSIC_RATE, n = CFX_NS_MUSIC_N;
    struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 2u);
    memcpy(cfx_ns_res[0], cfx_ns_mus[0], n * sizeof(float));
    memcpy(cfx_ns_res[1], cfx_ns_mus[1], n * sizeof(float));
    const float *in[2] = {cfx_ns_mus[0], cfx_ns_mus[1]};
    float *out[2] = {cfx_ns_res[0], cfx_ns_res[1]};
    static struct cfx_t_ev ev[4000];
    unsigned nev = 0;
    ev[nev++] = (struct cfx_t_ev){0, CFX_P_PARAM, param};
    if (!sweep) ev[nev++] = (struct cfx_t_ev){0, CFX_P_COLOR, colour};
    else {
        static const double kf[][2] = {{0, .5}, {0.5, .5}, {2.5, 1.0}, {3.0, 1.0}, {3.5, 0.5}, {4.0, 0.5}, {6.0, 0.0}, {6.5, 0.0}, {7.5, 0.5}, {8.0, 0.5}};
        for (unsigned at = 0; at < n; at += 128u) {
            double t = (double)at / rate, v = 0.5;
            for (unsigned k = 1; k < 10u; ++k) if (t <= kf[k][0]) { v = kf[k - 1][1] + (kf[k][1] - kf[k - 1][1]) * (t - kf[k - 1][0]) / (kf[k][0] - kf[k - 1][0]); break; }
            ev[nev++] = (struct cfx_t_ev){at, CFX_P_COLOR, (float)v};
        }
    }
    cfx_t_render(p, in, out, n, 225u, ev, nev, 0, 0);
    char path[512];
    snprintf(path, sizeof path, "%s/%s.wav", dir, name);
    CFX_T_CHECK(cfx_ns_wav(path, cfx_ns_res[0], cfx_ns_res[1], n, rate) == 0, "cannot write %s", path);
    float pk = fmaxf(cfx_t_maxabs(cfx_ns_res[0], n), cfx_t_maxabs(cfx_ns_res[1], n));
    printf("%s: peak %.3f\n", name, (double)pk);
    if (!sweep) cfx_ns_print_bands(name, cfx_ns_res[0], rate, n - 2u * rate, rate);
    else for (unsigned sec = 0; sec < 8u; sec += 1u) { char lab[40]; snprintf(lab, sizeof lab, "  sweep t=%us", sec); cfx_ns_print_bands(lab, cfx_ns_res[0], sec * rate, rate, rate); }
}
static void test_listen(void) {
    const char *dir = getenv("CFX_LISTEN_DIR");
    cfx_ns_music(cfx_ns_mus[0], cfx_ns_mus[1], CFX_NS_MUSIC_N, CFX_NS_MUSIC_RATE);
    printf("music input bands (L, whole file):\n");
    cfx_ns_print_bands("input", cfx_ns_mus[0], 0, CFX_NS_MUSIC_N, CFX_NS_MUSIC_RATE);
    if (!dir) { printf("CFX_LISTEN_DIR not set: renders skipped\n"); return; }
    render_variant(dir, "noise-centre", 0.5f, 0.5f, 0);
    render_variant(dir, "noise-min", 0.0f, 0.5f, 0);
    render_variant(dir, "noise-max", 1.0f, 0.5f, 0);
    render_variant(dir, "noise-sweep", 0.5f, 0.5f, 1);
    render_variant(dir, "noise-max-param0", 1.0f, 0.0f, 0);
    render_variant(dir, "noise-max-param1", 1.0f, 1.0f, 0);
    render_variant(dir, "noise-min-param0", 0.0f, 0.0f, 0);
    render_variant(dir, "noise-min-param1", 0.0f, 1.0f, 0);
    render_variant(dir, "noise-mid-right", code_f(190), 0.5f, 0);
    render_variant(dir, "noise-mid-left", code_f(60), 0.5f, 0);
    render_variant(dir, "noise-sweep-param0", 0.5f, 0.0f, 1);
    render_variant(dir, "noise-sweep-param1", 0.5f, 1.0f, 1);
}

/* ---- independent fixtures: hostile input, soft limiter, lattice timing, smoothing time ---- */
static void test_fixtures(void) {
    /* 1. hostile input on the neutral path: the guarded value (NaN to 0, |x| over 64 clamped to +-64, everything else bit for bit) */
    static const float bad[] = {(float)NAN, (float)INFINITY, -(float)INFINITY, 1.0e30f, -1.0e30f, 3.0e38f, 65.0f, -64.5f, 64.0f, 0.25f, -63.0f, 1.0e-30f};
    static const float want[] = {0.0f, 64.0f, -64.0f, 64.0f, -64.0f, 64.0f, 64.0f, -64.0f, 64.0f, 0.25f, -63.0f, 1.0e-30f};
    enum { NB = sizeof bad / sizeof bad[0] };
    static const unsigned rates[3] = {44100u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r)
        for (unsigned chans = 1; chans <= 2u; ++chans)
            for (int code = 127; code <= 128; ++code)
                for (unsigned warm = 0; warm < 2u; ++warm) {
                    struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rates[r], chans);
                    unsigned n = rates[r], at = n - 64u;
                    memset(cfx_t_in[0], 0, n * sizeof(float));
                    memset(cfx_t_in[1], 0, n * sizeof(float));
                    for (unsigned k = 0; k < NB; ++k) cfx_t_in[0][at + k] = cfx_t_in[1][at + k] = bad[k];
                    struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, code_f(warm ? 250 : code)}, {rates[r] / 4u, CFX_P_COLOR, code_f(code)}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_PARAM, 0.5f}};
                    const float *in[2] = {cfx_t_in[0], chans > 1u ? cfx_t_in[1] : NULL};
                    float *out[2] = {cfx_t_out[0][0], chans > 1u ? cfx_t_out[0][1] : NULL};
                    cfx_t_render(p, in, out, n, 225u, ev, warm ? 2u : 1u, 0, 0);
                    for (unsigned ch = 0; ch < chans; ++ch)
                        for (unsigned k = 0; k < NB; ++k)
                            CFX_T_CHECK(cfx_t_out[0][ch][at + k] == want[k], "%u Hz %uch ch%u code %d (%s): hostile input %g gave %g, expected %g", rates[r], chans, ch, code, warm ? "after an excursion" : "cold",
                                        (double)bad[k], (double)cfx_t_out[0][ch][at + k], (double)want[k]);
                }
    /* active side: the guarded value is what the duck acts on, and the output stays bounded (duck x 64 + the 1.4 noise ceiling) */
    {
        static const struct { int code; double duck, bound; } act[3] = {{255, 0.4467, 30.1}, {0, 0.4467, 30.1}, {200, 0.6761, 45.0}}; /* duck from -7 dB / -7 dB / -3.4 dB */
        for (unsigned a = 0; a < 3u; ++a) {
            struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, 48000u, 2u);
            unsigned n = 24000u, at = 20000u;
            memset(cfx_t_in[0], 0, n * sizeof(float));
            memset(cfx_t_in[1], 0, n * sizeof(float));
            for (unsigned k = 0; k < NB; ++k) cfx_t_in[0][at + k] = cfx_t_in[1][at + k] = bad[k];
            struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, code_f(act[a].code)}};
            const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
            float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
            cfx_t_render(p, in, out, n, 225u, ev, 1u, 0, 0);
            for (unsigned ch = 0; ch < 2u; ++ch) {
                double mx = 0.0;
                for (unsigned k = 0; k < NB; ++k) {
                    double o = (double)cfx_t_out[0][ch][at + k];
                    CFX_T_CHECK(isfinite(o), "code %d: hostile input %g gave a non-finite output", act[a].code, (double)bad[k]);
                    if (fabs(o) > mx) mx = fabs(o);
                    /* the duck acts on the guarded value: output within the noise (1.5 at the very most) of duck x want */
                    CFX_T_CHECK(fabs(o - act[a].duck * (double)want[k]) < 1.5, "code %d: hostile input %g gave %.3f, expected %.3f +- 1.5", act[a].code, (double)bad[k], o, act[a].duck * (double)want[k]);
                }
                CFX_T_CHECK(mx < act[a].bound, "code %d: hostile input gave peak %.3f over %.1f", act[a].code, mx, act[a].bound);
            }
        }
    }
    /* 2. the soft limiter on the noise, fixed values: identity to 0.9, then 0.9 + 0.5 tanh((a - 0.9) / 0.5), bounded by 1.4 */
    CFX_T_CHECK(cfx_nz_soft(0.0f) == 0.0f && cfx_nz_soft(0.5f) == 0.5f && cfx_nz_soft(-0.9f) == -0.9f && cfx_nz_soft(0.9f) == 0.9f, "soft limiter is not the identity up to 0.9");
    CFX_T_CHECK(fabs((double)cfx_nz_soft(1.0f) - 0.998688) < 2e-5 && fabs((double)cfx_nz_soft(-2.0f) + 1.38787) < 2e-5 && fabs((double)cfx_nz_soft(1.4f) - 1.28080) < 2e-5,
                "soft limiter values %.6f %.6f %.6f, expected 0.998688 -1.38787 1.28080", (double)cfx_nz_soft(1.0f), (double)cfx_nz_soft(-2.0f), (double)cfx_nz_soft(1.4f));
    CFX_T_CHECK(cfx_nz_soft(100.0f) > 1.399f && cfx_nz_soft(100.0f) <= 1.4001f && cfx_nz_soft(-1.0e6f) < -1.399f && cfx_nz_soft(-1.0e6f) >= -1.4001f, "soft limiter ceiling is not 1.4");
    /* 3. lattice timing (documented: a control change takes effect at the next 16-sample tick, the ramp starts there): silent input,
     * the colour moves to the end stop after the first sample; the first non-zero output sample is index 16 of the following run. */
    {
        struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, 48000u, 1u);
        memset(cfx_t_in[0], 0, 512u * sizeof(float));
        const float *in[2] = {cfx_t_in[0], NULL};
        float *out[2] = {cfx_t_out[0][0], NULL};
        cfx_process(p, in, out, 1u);
        cfx_set_parameter(p, CFX_P_COLOR, 1.0f);
        cfx_process(p, in, out, 200u);
        unsigned first = 200u;
        for (unsigned i = 0; i < 200u; ++i) if (cfx_t_out[0][0][i] != 0.0f) { first = i; break; }
        printf("lattice: first non-zero noise sample %u samples after the control change (tick lattice 16)\n", first);
        CFX_T_CHECK(first == 16u, "first noise sample at %u, expected 16 (lattice tick at 16, ramp from zero)", first);
        /* and the same for a change at the first sample of a lattice block: the tick that follows is 16 samples later */
        struct cfx_processor *q = cfx_t_make(CFX_NOISE, 1, 48000u, 1u);
        cfx_process(q, in, out, 16u);
        cfx_set_parameter(q, CFX_P_COLOR, 1.0f);
        cfx_process(q, in, out, 200u);
        first = 200u;
        for (unsigned i = 0; i < 200u; ++i) if (cfx_t_out[0][0][i] != 0.0f) { first = i; break; }
        printf("lattice: change at a tick: first non-zero noise sample %u\n", first);
        CFX_T_CHECK(first == 1u, "first noise sample at %u after a change exactly at a tick, expected 1", first);
    }
    /* 4. smoothing time of the noise gain and the input duck: DC 1.0, the colour jumps 128 -> 255, the duck (1 -> 10^(-7/20) = 0.4467)
     * reaches 63.2 % of its way after 12 ms (+- 1.5 ms; mean over 1 ms windows, the noise is zero-mean). */
    {
        const unsigned rate = 48000u, n = rate / 2u;
        for (unsigned i = 0; i < n; ++i) cfx_t_in[0][i] = 1.0f;
        struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 1u);
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(128)}, {rate / 4u, CFX_P_COLOR, 1.0f}};
        const float *in[2] = {cfx_t_in[0], NULL};
        float *out[2] = {cfx_t_out[0][0], NULL};
        cfx_t_render(p, in, out, n, 225u, ev, 2u, 0, 0);
        double target = 1.0 - 0.632 * (1.0 - 0.4467);
        unsigned w = 0;
        for (unsigned i = rate / 4u; i + 48u < n; ++i) {
            double m = 0.0;
            for (unsigned j = 0; j < 48u; ++j) m += (double)cfx_t_out[0][0][i + j];
            if (m / 48.0 <= target) { w = i + 24u - rate / 4u; break; }
        }
        double ms = (double)w * 1000.0 / (double)rate;
        printf("smoothing: duck reaches 63 %% after %.2f ms (design 12 ms)\n", ms);
        CFX_T_CHECK(ms > 10.5 && ms < 14.0, "duck smoothing: 63 %% after %.2f ms, design 12 ms", ms);
    }
}

/* ---- share of the noise power within half an octave of the centre, against the analytic response (fixture tables) ---- */
static void test_fraction(void) {
    static const struct { unsigned rate; int code; float param; } cases[] = {
        {48000u, 160, 0.25f}, {48000u, 255, 0.0f}, {48000u, 255, 0.75f}, {48000u, 255, 1.0f}, {48000u, 192, 0.5f}, {48000u, 223, 1.0f},
        {48000u, 64, 0.5f}, {48000u, 0, 1.0f}, {48000u, 20, 0.25f}, {22050u, 255, 1.0f}, {96000u, 255, 1.0f}, {44100u, 140, 1.0f}};
    const unsigned n = BIGN;
    static double psd[CFX_NS_PN / 2u];
    memset(big_in[0], 0, n * sizeof(float));
    for (unsigned c = 0; c < sizeof cases / sizeof cases[0]; ++c) {
        unsigned rate = cases[c].rate;
        struct law l = law_of(cases[c].code, cases[c].param);
        double fc = law_fc(&l, rate), g = tan(3.14159265358979323846 * fc / rate), k = 1.0 / (l.q > FXN_Q_MIN ? l.q : FXN_Q_MIN);
        struct cfx_processor *p = cfx_t_make(CFX_NOISE, 0, rate, 1u);
        const float *in[2] = {big_in[0], NULL};
        float *out[2] = {big_out[0], NULL};
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(cases[c].code)}, {0, CFX_P_PARAM, cases[c].param}};
        cfx_t_render(p, in, out, n, 480u, ev, 2u, 0, 0);
        cfx_ns_psd(big_out[0] + 4800, n - 4800u, psd);
        double in_m = 0.0, tot_m = 0.0, in_e = 0.0, tot_e = 0.0, lsum = 0.0, wsum = 0.0;
        for (unsigned b = 1; b < CFX_NS_PN / 2u; ++b) {
            double f = (double)b * rate / CFX_NS_PN, h = bp_h2(g, k, f, rate);
            int inside = f >= fc / 1.41421356 && f < fc * 1.41421356;
            tot_m += psd[b];
            tot_e += h;
            if (inside) { in_m += psd[b]; in_e += h; lsum += psd[b] / f * log(f); wsum += psd[b] / f; }
        }
        double centroid = exp(lsum / wsum); /* response per log-frequency step (psd / f): the band-pass response H2 is symmetric in log f about the centre */
        double got = in_m / tot_m, want = in_e / tot_e;
        printf("band share within half an octave of %.0f Hz (%u Hz, code %d, PARAM %.2f, Q %.2f): measured %.3f, analytic %.3f\n", fc, rate, cases[c].code, (double)cases[c].param, l.q, got, want);
        CFX_T_CHECK(fabs(centroid / fc - 1.0) < 0.065, "%u Hz code %d PARAM %.2f: power centroid %.0f Hz, centre %.0f Hz", rate, cases[c].code, (double)cases[c].param, centroid, fc);
        CFX_T_CHECK(fabs(got - want) < 0.02, "%u Hz code %d PARAM %.2f: %.3f of the noise power within half an octave of %.0f Hz, analytic %.3f", rate, cases[c].code, (double)cases[c].param, got, fc, want);
    }
}
/* ---- the first move out of the neutral band does not depend on the history while no noise was audible ---- */
static void test_history(void) {
    const unsigned rate = 48000u, n = 9600u, t = 4800u;
    cfx_t_gen_noise(cfx_t_in[0], n, 0.3f, 5u);
    const float *in[2] = {cfx_t_in[0], NULL};
    float *outa[2] = {cfx_t_out[0][0], NULL}, *outb[2] = {cfx_t_out[1][0], NULL};
    struct cfx_t_ev ea[3] = {{0, CFX_P_COLOR, code_f(128)}, {0, CFX_P_PARAM, 0.5f}, {t, CFX_P_COLOR, code_f(235)}};
    struct cfx_t_ev eb[4] = {{0, CFX_P_COLOR, code_f(128)}, {0, CFX_P_PARAM, 1.0f}, {t, CFX_P_PARAM, 0.5f}, {t, CFX_P_COLOR, code_f(235)}};
    cfx_t_render(cfx_t_make(CFX_NOISE, 0, rate, 1u), in, outa, n, 480u, ea, 3u, 0, 0);
    cfx_t_render(cfx_t_make(CFX_NOISE, 1, rate, 1u), in, outb, n, 480u, eb, 4u, 0, 0);
    CFX_T_CHECK(cfx_t_maxdiff(cfx_t_out[0][0], cfx_t_out[1][0], n) == 0.0f, "the start of the noise depends on the PARAM history (difference %.3g)", (double)cfx_t_maxdiff(cfx_t_out[0][0], cfx_t_out[1][0], n));
    CFX_T_CHECK(cfx_t_maxabs(cfx_t_out[0][0] + t + 40u, 200u) > 0.0f, "no noise after the move (test setup)");
}

int main(void) {
    test_conformance();
    test_neutral();
    test_source();
    test_levels();
    test_shape();
    test_duck_bound();
    test_clicks();
    test_oracle();
    test_stability();
    test_independence_mono();
    test_fixtures();
    test_fraction();
    test_history();
    test_determinism();
    test_cpu();
    test_listen();
    return cfx_t_done("test_cfx_noise");
}
