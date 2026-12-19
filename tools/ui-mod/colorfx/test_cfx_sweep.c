/* Sweep tests: conformance, neutral band, edge positions and window shape against an analytic response, level compensation
 * (pink-noise power and music RMS vs code), resonance bound, an independent double-precision oracle on fast knob moves,
 * stability (spectral radius incl. interpolated midpoints, random control sequences), clicks and zipper, stereo independence,
 * CPU and the listening renders (set CFX_LISTEN_DIR). */
#define _POSIX_C_SOURCE 200809L
#include "test_cfx_nsaudio.h"


/* Independent fixtures: every number the effect is designed with, copied from params/sweep.md and not read from cfx_sweep.h, so a
 * mutated table or define in the header cannot move the code and its oracle together. (Update both when the design is tuned.) */
#define FXS_BAND_LO 127
#define FXS_BAND_HI 128
#define FXS_MIX_U 0.06f
#define FXS_CLOSE_U 0.80f
#define FXS_O_TOP 9.966f
#define FXS_MAX_FC 0.45f
static const float fxs_hp_tab[] = {0.00f, 0.00f, 0.12f, 1.30f, 0.30f, 3.20f, 0.55f, 5.30f, 0.80f, 7.20f, 1.00f, 8.55f};
static const float fxs_lp_tab[] = {0.00f, 9.966f, 0.12f, 9.00f, 0.30f, 7.30f, 0.55f, 5.10f, 0.80f, 3.70f, 1.00f, 2.90f};
#define FXS_EDGE_N 6u
static const float fxs_w_tab[] = {0.00f, 5.00f, 0.25f, 3.40f, 0.50f, 2.20f, 0.75f, 1.40f, 1.00f, 0.90f};
static const float fxs_q_tab[] = {0.00f, 0.60f, 0.25f, 0.70f, 0.50f, 0.80f, 0.75f, 0.98f, 1.00f, 1.15f};
#define FXS_PAR_N 5u
#define FXS_Q_FLAT 0.7071f
#define FXS_TAU_CUT 0.018f
#define FXS_TAU_RES 0.020f
#define FXS_TAU_MIX 0.006f
#define FXS_BASS_FLOOR 0.45f
#define FXS_BASS_OCT 3.9f
static const float fxs_spec_tab[] = {0.0f, 0.00f, 1.0f, 0.04f, 2.0f, 0.24f, 3.0f, 0.52f, 4.0f, 0.69f, 5.0f, 0.80f, 6.0f, 0.87f, 7.0f, 0.92f, 8.0f, 0.96f, 9.0f, 0.99f, 10.0f, 1.00f};
#define FXS_SPEC_N 11u
#define FXS_COMP_EXP 0.30f
#define FXS_COMP_RES 0.7f
#define FXS_COMP_FLOOR 0.03f
#define FXS_COMP_MAX 2.4f
#define FXS_PEAK_MAX 2.2f
#define FXS_OUT_KNEE 1.0f
#define FXS_OUT_CEIL 2.0f

static float code_f(int code) { return (float)code / 255.0f; }
static double db(double x) { return 20.0 * log10(x > 1e-30 ? x : 1e-30); }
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

static double g_of(double oct, unsigned rate);
/* The law of the effect in double precision, written from params/sweep.md. */
struct law { double u, oh, ol, q, mix, qhp, qlp; };
static struct law law_of(int code, double param) {
    struct law l;
    memset(&l, 0, sizeof l);
    double b = 0.0;
    if (code < FXS_BAND_LO) b = -(double)(FXS_BAND_LO - code) / (double)FXS_BAND_LO;
    else if (code > FXS_BAND_HI) b = (double)(code - FXS_BAND_HI) / (double)(255 - FXS_BAND_HI);
    l.u = fabs(b);
    double w = dpwl(fxs_w_tab, FXS_PAR_N, param);
    l.q = dpwl(fxs_q_tab, FXS_PAR_N, param);
    l.oh = 0.0;
    l.ol = FXS_O_TOP;
    if (b != 0.0) {
        double s = dsmooth(l.u / FXS_CLOSE_U);
        if (b > 0.0) {
            l.oh = dpwl(fxs_hp_tab, FXS_EDGE_N, l.u);
            double want = fmin(FXS_O_TOP, l.oh + w);
            l.ol = FXS_O_TOP - s * (FXS_O_TOP - want);
        } else {
            l.ol = dpwl(fxs_lp_tab, FXS_EDGE_N, l.u);
            l.oh = s * fmax(0.0, l.ol - w);
        }
    }
    l.mix = dsmooth(l.u / FXS_MIX_U);
    double ex = l.q - FXS_Q_FLAT;
    double act_hp = dsmooth((l.oh - 0.3) / 1.2), act_lp = 1.0 - dsmooth(l.ol - 8.6);
    double s_hp = FXS_BASS_FLOOR + (1.0 - FXS_BASS_FLOOR) * fmin(fmax(l.oh / FXS_BASS_OCT, 0.0), 1.0);
    double s_lp = FXS_BASS_FLOOR + (1.0 - FXS_BASS_FLOOR) * fmin(fmax(l.ol / FXS_BASS_OCT, 0.0), 1.0);
    l.qhp = FXS_Q_FLAT + ex * act_hp * s_hp;
    l.qlp = FXS_Q_FLAT + ex * act_lp * s_lp;
    return l;
}
static double g_of(double oct, unsigned rate) {
    double fc = fmin(20.0 * pow(2.0, oct), FXS_MAX_FC * rate);
    return tan(3.14159265358979323846 * fc / rate);
}
static double law_ex(const struct law *l) { return fmax(l->qhp - FXS_Q_FLAT, l->qlp - FXS_Q_FLAT); }
/* The level compensation of the effect: window energy share (model spectrum), capped, held back by the estimated response peak. */
static double law_gc(const struct law *l, unsigned rate) {
    double share = fmax(dpwl(fxs_spec_tab, FXS_SPEC_N, l->ol) - dpwl(fxs_spec_tab, FXS_SPEC_N, l->oh), FXS_COMP_FLOOR);
    double gc = fmin(pow(share, -FXS_COMP_EXP), FXS_COMP_MAX);
    double ex = law_ex(l);
    gc /= 1.0 + FXS_COMP_RES * fmax(ex, 0.0);
    double gh = g_of(l->oh, rate), gl = g_of(l->ol, rate), pk = 0.0, kh = 1.0 / l->qhp, kl = 1.0 / l->qlp;
    for (int i = 0; i < 3; ++i) {
        double o = i == 0 ? l->oh + 0.15 : (i == 1 ? 0.5 * (l->oh + l->ol) : l->ol - 0.15), th = g_of(o, rate);
        double wh = th / gh, wl = th / gl, hp2 = wh * wh * wh * wh / ((1.0 - wh * wh) * (1.0 - wh * wh) + kh * kh * wh * wh), lp2 = 1.0 / ((1.0 - wl * wl) * (1.0 - wl * wl) + kl * kl * wl * wl);
        pk = fmax(pk, sqrt(hp2 * lp2));
    }
    if (pk * gc > FXS_PEAK_MAX) gc = FXS_PEAK_MAX / pk;
    return gc;
}
/* Analytic wet magnitude of the two cascaded TPT stages (no limiter, no crossfade) at f. */
static double wet_mag(const struct law *l, unsigned rate, double f) {
    double gh = g_of(l->oh, rate), gl = g_of(l->ol, rate);
    double th = tan(3.14159265358979323846 * f / rate);
    double wh = th / gh, wl = th / gl, kh = 1.0 / l->qhp, kl = 1.0 / l->qlp;
    double hp2 = wh * wh * wh * wh / ((1.0 - wh * wh) * (1.0 - wh * wh) + kh * kh * wh * wh);
    double lp2 = 1.0 / ((1.0 - wl * wl) * (1.0 - wl * wl) + kl * kl * wl * wl);
    return sqrt(hp2 * lp2) * law_gc(l, rate);
}

static void test_conformance(void) {
    struct cfx_t_opts o = cfx_t_opts_default();
    o.neutral_centre = 1;
    o.neutral_tol = 0.0f; /* the neutral band is the dry input, bit for bit */
    o.mono_matches_left = 1;
    o.peak_limit = 2.5f;  /* wet limiter ceiling 2.0, the kit feeds 0.5-amplitude noise */
    cfx_t_conformance(CFX_SWEEP, &o);
}

static void test_neutral(void) {
    unsigned rate = 48000u, n = rate;
    cfx_t_gen_noise(cfx_t_in[0], n, 0.5f, 21u);
    cfx_t_gen_noise(cfx_t_in[1], n, 0.5f, 22u);
    const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
    float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
    struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 2u);
    struct cfx_t_ev ev[] = {{0, CFX_P_COLOR, code_f(0)}, {4800, CFX_P_COLOR, code_f(255)}, {9600, CFX_P_PARAM, 1.0f}, {14400, CFX_P_COLOR, code_f(128)}};
    cfx_t_render(p, in, out, n, 333u, ev, 4u, 0, 0);
    float d = 0.0f;
    unsigned settle = 14400u + rate / 4u;
    for (unsigned i = settle; i < n; ++i) d = fmaxf(d, fmaxf(fabsf(cfx_t_out[0][0][i] - cfx_t_in[0][i]), fabsf(cfx_t_out[0][1][i] - cfx_t_in[1][i])));
    CFX_T_CHECK(d == 0.0f, "neutral band after excursions is not bit-exact dry (%.3g)", (double)d);
    unsigned exact = n;
    for (unsigned i = 14400u; i < n; ++i)
        if (cfx_t_out[0][0][i] == cfx_t_in[0][i]) { exact = i; break; }
    printf("neutral: dry exact %.1f ms after the knob returns to the band (excursion to code 255, PARAM 1)\n", (double)(exact - 14400u) * 1000.0 / rate);
    for (int code = 124; code <= 131; ++code) {
        struct cfx_processor *q = cfx_t_make(CFX_SWEEP, 1, rate, 2u);
        struct cfx_t_ev e1[1] = {{0, CFX_P_COLOR, code_f(code)}};
        cfx_t_render(q, in, out, n / 2u, 512u, e1, 1u, 0, 0);
        float dd = 0.0f;
        for (unsigned i = n / 4u; i < n / 2u; ++i) dd = fmaxf(dd, fabsf(cfx_t_out[0][0][i] - cfx_t_in[0][i]));
        int in_band = code == 127 || code == 128;
        CFX_T_CHECK(in_band ? dd == 0.0f : dd > 0.0f, "code %d: difference to dry %.3g (band is 127..128)", code, (double)dd);
        printf("  code %3d: max |out - dry| = %.4f on noise 0.5\n", code, (double)dd);
    }
}

/* ---- the window against the analytic response ---- */
static void test_window(void) {
    const unsigned rate = 48000u;
    static const struct { int code; float param; } cases[] = {{255, 0.5f}, {230, 1.0f}, {200, 0.5f}, {190, 0.0f}, {160, 0.75f}, {0, 0.5f}, {25, 1.0f}, {60, 0.5f}, {90, 0.0f}, {110, 0.25f}};
    double worst_all = 0.0;
    for (unsigned c = 0; c < sizeof cases / sizeof cases[0]; ++c) {
        struct law l = law_of(cases[c].code, cases[c].param);
        double worst = 0.0, peak = 0.0, peak_f = 0.0;
        for (int j = 0; j <= 40; ++j) {
            double f = 25.0 * pow(0.45 * rate / 25.0, j / 40.0);
            double got = cfx_ns_gain(CFX_SWEEP, rate, code_f(cases[c].code), cases[c].param, f, 0.02f);
            double want = wet_mag(&l, rate, f);
            if (got > peak) { peak = got; peak_f = f; }
            double dd = fabs(db(got) - db(want));
            if (want > 1e-3 && dd > worst) worst = dd;
            CFX_T_CHECK(want < 1e-3 || dd < 0.35, "code %d PARAM %.2f at %.0f Hz: %.2f dB, analytic %.2f dB", cases[c].code, (double)cases[c].param, f, db(got), db(want));
        }
        printf("window code %3d PARAM %.2f: edges %.0f Hz (HP, Q %.2f) / %.0f Hz (LP, Q %.2f), gain comp %+.1f dB; peak %+.1f dB at %.0f Hz; worst deviation from the analytic response %.2f dB\n", cases[c].code,
               (double)cases[c].param, 20.0 * pow(2.0, l.oh), l.qhp, fmin(20.0 * pow(2.0, l.ol), 0.45 * rate), l.qlp, db(law_gc(&l, rate)), db(peak), peak_f, worst);
        if (worst > worst_all) worst_all = worst;
        CFX_T_CHECK(db(peak) < 8.5, "code %d PARAM %.2f: peak gain %+.1f dB is harsh (limit +8.5 dB)", cases[c].code, (double)cases[c].param, db(peak));
    }
    printf("window: largest deviation from the analytic response %.2f dB\n", worst_all);
    /* the -3 dB point of the leading edge where the second edge is far away (PARAM 0: window 5 octaves) */
    static const struct { int code; double want_hz; int low; } edges[] = {{128 + 70, 0, 0}, {128 + 95, 0, 0}, {127 - 70, 0, 1}, {127 - 95, 0, 1}};
    for (unsigned e = 0; e < 4u; ++e) {
        struct law l = law_of(edges[e].code, 0.0);
        double target_oct = edges[e].low ? l.ol : l.oh, want = 20.0 * pow(2.0, target_oct), prev_g = 0, prev_f = 0, got = 0;
        for (int j = 0; j <= 200; ++j) {
            double f = 20.0 * pow(0.45 * rate / 20.0, j / 200.0);
            double g = cfx_ns_gain(CFX_SWEEP, rate, code_f(edges[e].code), 0.0f, f, 0.02f) / law_gc(&l, rate);
            if (j > 0 && ((edges[e].low && prev_g >= 0.70710678 && g < 0.70710678) || (!edges[e].low && prev_g < 0.70710678 && g >= 0.70710678))) { got = exp(log(prev_f) + (0.70710678 - prev_g) / (g - prev_g) * (log(f) - log(prev_f))); break; }
            prev_g = g; prev_f = f;
        }
        printf("  leading edge, code %d, PARAM 0: table %.0f Hz, -3 dB point %.0f Hz (window of 5 octaves)\n", edges[e].code, want, got);
        CFX_T_CHECK(got > 0.0 && fabs(got / want - 1.0) < 0.30, "code %d: leading edge at %.0f Hz, table %.0f Hz", edges[e].code, got, want);
    }
    /* the window narrows monotonically as the knob moves out, and its leading edge moves monotonically */
    double last_w = 100.0, last_lead = -1.0;
    for (int code = 129; code <= 255; ++code) {
        struct law l = law_of(code, 0.5);
        CFX_T_CHECK(l.ol - l.oh <= last_w + 1e-9, "right side: the window widens at code %d", code);
        CFX_T_CHECK(l.oh >= last_lead - 1e-9, "right side: the HP edge falls at code %d", code);
        last_w = l.ol - l.oh; last_lead = l.oh;
    }
    last_w = 100.0; last_lead = 100.0;
    for (int code = 126; code >= 0; --code) {
        struct law l = law_of(code, 0.5);
        CFX_T_CHECK(l.ol - l.oh <= last_w + 1e-9, "left side: the window widens at code %d", code);
        CFX_T_CHECK(l.ol <= last_lead + 1e-9, "left side: the LP edge rises at code %d", code);
        last_w = l.ol - l.oh; last_lead = l.ol;
    }
    /* rate independence of the edge positions in Hz */
    for (unsigned r = 0; r < 3u; ++r) {
        static const unsigned rates[] = {44100u, 96000u, 22050u};
        struct law l = law_of(200, 0.5);
        double worst = 0.0;
        for (int j = 0; j <= 12; ++j) {
            double f = 200.0 * pow(2.0, j * 0.5);
            if (f > 0.4 * rates[r]) break;
            double got = cfx_ns_gain(CFX_SWEEP, rates[r], code_f(200), 0.5f, f, 0.02f), want = wet_mag(&l, rates[r], f);
            if (want > 1e-3) worst = fmax(worst, fabs(db(got) - db(want)));
        }
        CFX_T_CHECK(worst < 0.5, "%u Hz: response differs from the analytic one by %.2f dB", rates[r], worst);
        printf("  rate %u: code 200 PARAM 0.5, worst deviation from the analytic response %.2f dB\n", rates[r], worst);
    }
}

/* ---- level compensation ---- */
/* pink-noise power of the wet path in dB re the input: the squared sine-probe gain averaged over log frequency from 20 Hz to 20 kHz */
static double pink_db(unsigned rate, int code, float param) {
    double acc = 0.0;
    int cnt = 0;
    for (int j = 0; j < 40; ++j) {
        double f = 20.0 * pow(1000.0, (j + 0.5) / 40.0);
        if (f > 0.45 * rate) break;
        double g = cfx_ns_gain(CFX_SWEEP, rate, code_f(code), param, f, 0.02f);
        acc += g * g;
        ++cnt;
    }
    return 10.0 * log10(acc / cnt + 1e-20);
}
/* The same with the model spectrum of the compensation as the weighting (the energy share of each octave, 6 probes per octave). */
static double model_db(unsigned rate, int code, float param) {
    double acc = 0.0, wsum = 0.0;
    for (int oct = 0; oct < 10; ++oct) {
        double w = dpwl(fxs_spec_tab, FXS_SPEC_N, oct + 1.0) - dpwl(fxs_spec_tab, FXS_SPEC_N, (double)oct);
        for (int j = 0; j < 6; ++j) {
            double f = 20.0 * pow(2.0, oct + (j + 0.5) / 6.0);
            if (f > 0.45 * rate) continue;
            double g = cfx_ns_gain(CFX_SWEEP, rate, code_f(code), param, f, 0.02f);
            acc += w / 6.0 * g * g;
            wsum += w / 6.0;
        }
    }
    return 10.0 * log10(acc / wsum + 1e-20);
}
static double music_rms_db(const float *x, unsigned n) {
    double a = 0;
    for (unsigned i = 0; i < n; ++i) a += (double)x[i] * x[i];
    return 10.0 * log10(a / n + 1e-20);
}
static void test_level(void) {
    const unsigned rate = 48000u;
    static const int codes[] = {140, 150, 165, 180, 200, 220, 240, 255, 114, 100, 85, 70, 50, 30, 10, 0};
    static const float params[] = {0.0f, 0.5f, 1.0f};
    printf("level compensation: pink-noise power of the sweep (dB re input), 20 Hz..20 kHz, and the music RMS (dB re input) by code and PARAM:\n");
    printf("  code |  pink P0   P.5   P1  | model P0   P.5   P1  | music P0   P.5   P1\n");
    cfx_ns_music(cfx_ns_mus[0], cfx_ns_mus[1], CFX_NS_MUSIC_N, CFX_NS_MUSIC_RATE);
    double in_db = music_rms_db(cfx_ns_mus[0], CFX_NS_MUSIC_N);
    double pmin = 1e9, pmax = -1e9, mmin = 1e9, mmax = -1e9, dmin = 1e9, dmax = -1e9;
    for (unsigned c = 0; c < sizeof codes / sizeof codes[0]; ++c) {
        printf("  %4d |", codes[c]);
        double pk[3], mu[3], md[3];
        for (unsigned pi = 0; pi < 3u; ++pi) {
            pk[pi] = pink_db(rate, codes[c], params[pi]);
            md[pi] = model_db(rate, codes[c], params[pi]);
            struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 2u);
            memcpy(cfx_ns_res[0], cfx_ns_mus[0], CFX_NS_MUSIC_N * sizeof(float));
            memcpy(cfx_ns_res[1], cfx_ns_mus[1], CFX_NS_MUSIC_N * sizeof(float));
            const float *in[2] = {cfx_ns_mus[0], cfx_ns_mus[1]};
            float *out[2] = {cfx_ns_res[0], cfx_ns_res[1]};
            struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(codes[c])}, {0, CFX_P_PARAM, params[pi]}};
            cfx_t_render(p, in, out, CFX_NS_MUSIC_N, 225u, ev, 2u, 0, 0);
            mu[pi] = music_rms_db(cfx_ns_res[0] + rate, CFX_NS_MUSIC_N - rate) - music_rms_db(cfx_ns_mus[0] + rate, CFX_NS_MUSIC_N - rate);
            if (codes[c] >= 150 || codes[c] <= 100) {
                if (md[pi] < dmin) dmin = md[pi];
                if (md[pi] > dmax) dmax = md[pi];
                if (pk[pi] < pmin) pmin = pk[pi];
                if (pk[pi] > pmax) pmax = pk[pi];
                if (mu[pi] < mmin) mmin = mu[pi];
                if (mu[pi] > mmax) mmax = mu[pi];
            }
        }
        printf(" %6.1f %6.1f %6.1f | %6.1f %6.1f %6.1f |  %6.1f %6.1f %6.1f\n", pk[0], pk[1], pk[2], md[0], md[1], md[2], mu[0], mu[1], mu[2]);
    }
    (void)in_db;
    printf("  codes outside the first crossfade (<=100, >=150): pink power %.1f .. %.1f dB (span %.1f), model-spectrum power %.1f .. %.1f dB (span %.1f), music RMS %.1f .. %.1f dB (span %.1f)\n", pmin, pmax, pmax - pmin, dmin, dmax, dmax - dmin, mmin, mmax, mmax - mmin);
    CFX_T_CHECK(dmax - dmin < 12.0, "model-spectrum level of the sweep spans %.1f dB over the knob and PARAM (limit 12 dB)", dmax - dmin);
    CFX_T_CHECK(dmax < 3.0 && dmin > -10.0, "the sweep level on the model spectrum is %.1f .. %.1f dB re the input", dmin, dmax);
    /* smoothness: neighbouring codes never jump in loudness (pink noise, every code, three PARAM values) */
    double jump = 0.0;
    for (unsigned pi = 0; pi < 3u; ++pi) {
        double last = pink_db(rate, 129, params[pi]);
        for (int code = 130; code <= 255; ++code) {
            double v = pink_db(rate, code, params[pi]);
            if (fabs(v - last) > jump) jump = fabs(v - last);
            last = v;
        }
        last = pink_db(rate, 126, params[pi]);
        for (int code = 125; code >= 0; --code) {
            double v = pink_db(rate, code, params[pi]);
            if (fabs(v - last) > jump) jump = fabs(v - last);
            last = v;
        }
    }
    printf("  largest loudness step between neighbouring codes (pink noise): %.2f dB\n", jump);
    CFX_T_CHECK(jump < 0.9, "loudness jumps %.2f dB between neighbouring codes", jump);
}

/* ---- the double-precision oracle ---- */
struct osm { double y, t, e, k; };
static void osm_set(struct osm *s, double t) { s->e += s->t - t; s->t = t; }
static double osm_step(struct osm *s) { s->y = s->t + s->e; s->e *= s->k; return s->y; }
struct osvf { double a1, a2, a3, k, c1, c2; };
static void osvf_set(struct osvf *s, double g, double q) { s->k = 1.0 / q; s->a1 = 1.0 / (1.0 + g * (g + s->k)); s->a2 = g * s->a1; s->a3 = g * s->a2; }
static double osvf_run(struct osvf *s, double x, int high) {
    double v3 = x - s->c2, v1 = s->a1 * s->c1 + s->a2 * v3, v2 = s->c2 + s->a2 * s->c1 + s->a3 * v3;
    s->c1 = 2.0 * v1 - s->c1;
    s->c2 = 2.0 * v2 - s->c2;
    return high ? x - s->k * v1 - v2 : v2;
}
static double osvf_q(double ex, double act, double sc) { return FXS_Q_FLAT + ex * act * sc; }
static double olim(double x) {
    double a = fabs(x), k = FXS_OUT_KNEE, c = FXS_OUT_CEIL;
    if (a <= k) return x;
    double y = k + (c - k) * tanh((a - k) / (c - k));
    return x < 0 ? -y : y;
}
static double oracle_buf[CFX_T_MAXN];
static void oracle_run(const float *x, double *y, unsigned n, unsigned rate, const struct cfx_t_ev *ev, unsigned nev, int code0, double p0, int quantise) {
    struct law l = law_of(code0, p0);
    struct osm oh = {l.oh, l.oh, 0, exp(-1.0 / (FXS_TAU_CUT * rate))}, ol = {l.ol, l.ol, 0, exp(-1.0 / (FXS_TAU_CUT * rate))};
    struct osm res = {l.q, l.q, 0, exp(-1.0 / (FXS_TAU_RES * rate))}, mix = {l.mix, l.mix, 0, exp(-1.0 / (FXS_TAU_MIX * rate))};
    int code = code0;
    double param = p0;
    struct osvf h = {0}, lp = {0};
    unsigned e = 0;
    for (unsigned i = 0; i < n; ++i) {
        while (e < nev && (quantise ? ((ev[e].at + 15u) & ~15u) : ev[e].at) <= i) {
            if (ev[e].id == CFX_P_COLOR) code = cfx_ctl8(ev[e].v); else if (ev[e].id == CFX_P_PARAM) param = ev[e].v;
            struct law t = law_of(code, param);
            osm_set(&oh, t.oh); osm_set(&ol, t.ol); osm_set(&res, t.q); osm_set(&mix, t.mix);
            ++e;
        }
        double a = osm_step(&oh), b = osm_step(&ol), q = osm_step(&res), m = osm_step(&mix);
        double ex = q - FXS_Q_FLAT;
        double act_hp = dsmooth((a - 0.3) / 1.2), act_lp = 1.0 - dsmooth(b - 8.6);
        double s_hp = FXS_BASS_FLOOR + (1.0 - FXS_BASS_FLOOR) * fmin(fmax(a / FXS_BASS_OCT, 0.0), 1.0);
        double s_lp = FXS_BASS_FLOOR + (1.0 - FXS_BASS_FLOOR) * fmin(fmax(b / FXS_BASS_OCT, 0.0), 1.0);
        osvf_set(&h, g_of(a, rate), FXS_Q_FLAT + ex * act_hp * s_hp);
        osvf_set(&lp, g_of(b, rate), FXS_Q_FLAT + ex * act_lp * s_lp);
        double gc;
        {
            struct law tl;
            memset(&tl, 0, sizeof tl);
            tl.oh = a; tl.ol = b; tl.qhp = osvf_q(ex, act_hp, s_hp); tl.qlp = osvf_q(ex, act_lp, s_lp);
            gc = law_gc(&tl, rate);
        }
        double v = osvf_run(&h, x[i], 1);
        v = osvf_run(&lp, v, 0);
        double wet = olim(v * gc);
        y[i] = x[i] + m * (wet - x[i]);
    }
}
static void test_oracle(void) {
    static const unsigned rates[] = {44100u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r) {
        unsigned rate = rates[r], n = rate * 12u / 10u;
        uint32_t s = 7u;
        for (unsigned i = 0; i < n; ++i) cfx_t_in[0][i] = 0.04f * cfx_rng_f(&s) + 0.03f * (float)sin(6.283185307179586 * 180.0 * (double)i / rate);
        struct cfx_t_ev ev[] = {
            {rate / 5u, CFX_P_COLOR, code_f(5)},     {rate * 35u / 100u, CFX_P_COLOR, code_f(126)},  {rate / 2u, CFX_P_COLOR, code_f(250)},
            {rate * 62u / 100u + 3u, CFX_P_COLOR, code_f(140)}, {rate * 62u / 100u + 3u, CFX_P_PARAM, 0.8f}, {rate * 80u / 100u + 5u, CFX_P_COLOR, code_f(131)},
            {rate * 85u / 100u + 1u, CFX_P_COLOR, code_f(40)},   {rate * 90u / 100u, CFX_P_COLOR, code_f(200)}, {rate * 95u / 100u + 9u, CFX_P_COLOR, code_f(90)},
            {rate * 95u / 100u + 10u, CFX_P_PARAM, 0.1f},
        };
        unsigned nev = sizeof ev / sizeof ev[0];
        struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 1u);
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
        printf("oracle %u Hz: fast knob moves, max |sweep - oracle| = %.3g with the lattice rule (%.3g with events at the exact sample), signal rms %.3g, peak %.3f\n", rate, worst[1], worst[0], rms, (double)pk);
        CFX_T_CHECK(pk < 0.95f, "oracle input is not below the limiter (%.3f)", (double)pk);
        CFX_T_CHECK(worst[1] < 0.006 * pk, "%u Hz: output differs from the per-sample oracle by %.3g", rate, worst[1]);
        CFX_T_CHECK(worst[0] < 0.02, "%u Hz: output differs from the exact-event oracle by %.3g", rate, worst[0]);
    }
}

/* ---- stability ---- */
static double radius3(double a1, double a2, double a3) {
    double m00 = 2.0 * a1 - 1.0, m01 = -2.0 * a2, m10 = 2.0 * a2, m11 = 2.0 * (1.0 - a3) - 1.0;
    double tr = m00 + m11, det = m00 * m11 - m01 * m10, disc = tr * tr - 4.0 * det;
    if (disc < 0) return sqrt(det);
    return fmax(fabs((tr + sqrt(disc)) / 2.0), fabs((tr - sqrt(disc)) / 2.0));
}
static void test_stability(void) {
    static const unsigned rates[] = {22050u, 32000u, 44100u, 48000u, 88200u, 96000u};
    double worst = 0.0, worst_mid = 0.0;
    unsigned cases = 0;
    for (unsigned r = 0; r < 6u; ++r)
        for (int ci = 0; ci <= 80; ++ci) {
            double fc = 20.0 * pow(0.45 * rates[r] / 20.0, ci / 80.0), g = tan(3.14159265358979323846 * fc / rates[r]);
            double fc1 = 20.0 * pow(0.45 * rates[r] / 20.0, fmin(ci + 1, 80) / 80.0), g1 = tan(3.14159265358979323846 * fc1 / rates[r]);
            for (int qi = 0; qi <= 24; ++qi) {
                double q = 0.4 * pow(6.0 / 0.4, qi / 24.0), q1 = 0.4 * pow(6.0 / 0.4, fmin(qi + 1, 24) / 24.0);
                double k = 1.0 / q, k1 = 1.0 / q1;
                double a1 = 1.0 / (1.0 + g * (g + k)), a2 = g * a1, a3 = g * a2, b1 = 1.0 / (1.0 + g1 * (g1 + k1)), b2 = g1 * b1, b3 = g1 * b2;
                double rad = radius3(a1, a2, a3), mid = radius3(0.5 * (a1 + b1), 0.5 * (a2 + b2), 0.5 * (a3 + b3));
                if (rad > worst) worst = rad;
                if (mid > worst_mid) worst_mid = mid;
                ++cases;
            }
        }
    printf("stability: %u (cutoff x Q x rate) cases, largest pole radius %.9f; interpolated midpoints %.9f\n", cases, worst, worst_mid);
    CFX_T_CHECK(worst < 1.0 && worst_mid < 1.0, "pole outside the unit circle (%.9f / %.9f)", worst, worst_mid);
    for (unsigned r = 0; r < 6u; ++r) {
        unsigned rate = rates[r], n = rate * 2u;
        if (n > CFX_T_MAXN) n = CFX_T_MAXN;
        struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 2u);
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
            CFX_T_CHECK(st.nonfinite == 0u && st.denormal == 0u && st.peak < 4.0f, "random sequence %u Hz ch%u: %u non-finite, %u denormal, peak %.2f", rate, ch, st.nonfinite, st.denormal, (double)st.peak);
        }
    }
    /* every code and PARAM, full-scale sweep input at every rate: bounded */
    double worst_pk = 0.0;
    for (unsigned r = 0; r < 6u; ++r) {
        unsigned rate = rates[r], n = rate / 2u;
        cfx_t_gen_sweep(cfx_t_in[0], n, 30.0, 0.45 * rate, rate, 1.0f);
        for (int code = 0; code <= 255; code += 5)
            for (int pi = 0; pi <= 2; ++pi) {
                struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 1u);
                const float *in[2] = {cfx_t_in[0], NULL};
                float *out[2] = {cfx_t_out[0][0], NULL};
                struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(code)}, {0, CFX_P_PARAM, 0.5f * (float)pi}};
                cfx_t_render(p, in, out, n, 512u, ev, 2u, 0, 0);
                float pk = cfx_t_maxabs(cfx_t_out[0][0], n);
                if (pk > worst_pk) worst_pk = pk;
                CFX_T_CHECK(pk < 2.1f, "%u Hz code %d PARAM %.1f: peak %.3f over the limiter ceiling", rate, code, 0.5 * pi, (double)pk);
            }
    }
    printf("stability: full-scale log sweep over all codes (step 5) x PARAM x 6 rates: worst peak %.3f (limiter ceiling %.1f)\n", worst_pk, (double)FXS_OUT_CEIL);
    struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, 48000u, 2u);
    unsigned n = 4800u;
    for (unsigned i = 0; i < n; ++i) { cfx_t_in[0][i] = 0.3f * (float)sin(i * 0.05); cfx_t_in[1][i] = cfx_t_in[0][i]; }
    cfx_t_in[0][100] = (float)NAN; cfx_t_in[0][101] = INFINITY; cfx_t_in[0][102] = -INFINITY; cfx_t_in[0][200] = 1.0e30f; cfx_t_in[1][300] = -3.0e38f;
    float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
    const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
    struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(200)}, {0, CFX_P_PARAM, 1.0f}};
    cfx_t_render(p, in, out, n, 480u, ev, 2u, 0, 0);
    unsigned bad = 0;
    for (unsigned ch = 0; ch < 2u; ++ch) for (unsigned i = 1000; i < n; ++i) if (!isfinite(cfx_t_out[0][ch][i]) || fabsf(cfx_t_out[0][ch][i]) > 3.0f) ++bad;
    CFX_T_CHECK(bad == 0u, "%u bad samples after NaN / inf / huge input", bad);
}

/* ---- clicks and zipper ---- */
static void test_clicks(void) {
    const unsigned rate = 48000u, n = rate;
    const double amp = 0.5, f = 220.0;
    cfx_t_gen_sine(cfx_t_in[0], n, f, rate, (float)amp);
    double dry_step = amp * 6.283185307179586 * f / rate;
    const float *in[2] = {cfx_t_in[0], NULL};
    float *out[2] = {cfx_t_out[0][0], NULL};
    static const float jumps[][2] = {{0.0f, 1.0f}, {1.0f, 0.0f}, {0.3f, 0.7f}, {0.7f, 0.3f}, {0.49f, 0.51f}, {0.2f, 0.5f}, {0.5f, 0.85f}, {1.0f, 0.5f}};
    for (int pi = 0; pi < 2; ++pi)
        for (unsigned j = 0; j < sizeof jumps / sizeof jumps[0]; ++j) {
            struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 1u);
            struct cfx_t_ev ev[] = {{0, CFX_P_COLOR, jumps[j][0]}, {0, CFX_P_PARAM, pi ? 1.0f : 0.5f}, {rate / 2u, CFX_P_COLOR, jumps[j][1]}};
            cfx_t_render(p, in, out, n, 512u, ev, 3u, 0, 0);
            double st = cfx_t_maxstep(cfx_t_out[0][0] + rate / 2u - 200u, 1200u);
            double rel_step = st / (dry_step / amp * cfx_t_maxabs(cfx_t_out[0][0] + rate / 2u - 200u, 1200u));
            double lim = (jumps[j][0] == 0.0f && jumps[j][1] == 1.0f) || (jumps[j][0] == 1.0f && jumps[j][1] == 0.0f) ? 2.2 : 1.5;
            CFX_T_CHECK(rel_step < lim, "PARAM %.1f jump %.2f -> %.2f steps %.2fx a sine of its own peak (limit %.1f)", pi ? 1.0 : 0.5, (double)jumps[j][0], (double)jumps[j][1], rel_step, lim);
            printf("  PARAM %.1f jump %.2f -> %.2f: largest step %.4f, %.2fx the step of a sine of the output's own peak\n", pi ? 1.0 : 0.5, (double)jumps[j][0], (double)jumps[j][1], st, rel_step);
        }
    struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 1u);
    static struct cfx_t_ev ev[1200];
    unsigned nev = 0;
    for (unsigned k = 0; k < 1020u && (k * 192u) < n; ++k) {
        int code = k < 510u ? (int)(k >> 1) : 255 - (int)((k - 510u) >> 1);
        ev[nev++] = (struct cfx_t_ev){k * 192u, CFX_P_COLOR, code_f(code)};
    }
    cfx_t_render(p, in, out, n, 512u, ev, nev, 0, 0);
    double st = cfx_t_maxstep(cfx_t_out[0][0], n), own = dry_step / amp * cfx_t_maxabs(cfx_t_out[0][0], n);
    printf("  knob sweep by single codes: largest step %.4f, %.2fx the step of a sine of the output's own peak (%.3f)\n", st, st / own, cfx_t_maxabs(cfx_t_out[0][0], n));
    CFX_T_CHECK(st < 1.15 * own, "knob sweep by codes steps %.2fx a sine of its own peak", st / own);
    cfx_t_gen_sine(cfx_t_in[0], n, 1000.0, rate, 0.4f);
    struct cfx_processor *q = cfx_t_make(CFX_SWEEP, 1, rate, 1u);
    struct cfx_t_ev ev2[] = {{0, CFX_P_COLOR, code_f(120)}, {rate / 4u, CFX_P_COLOR, code_f(0)}, {rate / 2u, CFX_P_COLOR, code_f(120)}};
    cfx_t_render(q, in, out, n, 1u, ev2, 3u, 0, 0);
    double stz = cfx_t_maxstep(cfx_t_out[0][0], n), own1k = 6.283185307179586 * 1000.0 / rate * cfx_t_maxabs(cfx_t_out[0][0], n);
    printf("  1 kHz through a fast close/open (block 1): largest step %.4f, %.2fx a sine of the output's own peak\n", stz, stz / own1k);
    CFX_T_CHECK(stz < 1.15 * own1k, "close/open moves steps %.2fx a sine of its own peak", stz / own1k);
    /* zipper on noise: a fast sweep of the window over white noise has no broadband step energy: compare the high-band energy of
     * the second difference of a slow and a very fast move of the same range (a stepped coefficient would raise it a lot) */
    cfx_t_gen_noise(cfx_t_in[0], n, 0.3f, 77u);
    double e_hf[2];
    for (int fast = 0; fast < 2; ++fast) {
        struct cfx_processor *z = cfx_t_make(CFX_SWEEP, 1, rate, 1u);
        static struct cfx_t_ev evz[400];
        unsigned nz = 0;
        for (unsigned k = 0; k < 300u; ++k) {
            double t = (double)k / 299.0;
            evz[nz++] = (struct cfx_t_ev){(unsigned)(fast ? k * 20u : k * 60u), CFX_P_COLOR, (float)(0.5 + 0.5 * t)};
        }
        cfx_t_render(z, in, out, n, 512u, evz, nz, 0, 0);
        double a = 0;
        for (unsigned i = 3u * n / 4u; i < n; ++i) { double d2 = (double)cfx_t_out[0][0][i] - 2.0 * cfx_t_out[0][0][i - 1] + cfx_t_out[0][0][i - 2]; a += d2 * d2; }
        e_hf[fast] = a;
    }
    printf("  zipper check on white noise (settled end state, second-difference energy after a slow vs a fast sweep): ratio %.4f\n", e_hf[1] / e_hf[0]);
    CFX_T_CHECK(fabs(e_hf[1] / e_hf[0] - 1.0) < 0.001, "settled output depends on how fast the knob moved (ratio %.4f)", e_hf[1] / e_hf[0]);
}

static void test_independence(void) {
    const unsigned rate = 48000u, n = 4800u;
    struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 2u);
    cfx_t_gen_impulse(cfx_t_in[0], n, 10u, 0.9f);
    memset(cfx_t_in[1], 0, n * sizeof(float));
    const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
    float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
    struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(30)}, {0, CFX_P_PARAM, 0.9f}};
    cfx_t_render(p, in, out, n, 256u, ev, 2u, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(cfx_t_out[0][1], n) == 0.0f, "an impulse on the left leaks into the right");
    CFX_T_CHECK(cfx_t_maxabs(cfx_t_out[0][0], n) > 0.01f, "no response on the left");
    CFX_T_CHECK(cfx_get_latency_samples(p) == 0u, "latency not 0");
    /* the response of the filter chain to an impulse dies out (no limit cycle), at the most resonant setting */
    struct cfx_processor *q = cfx_t_make(CFX_SWEEP, 1, rate, 1u);
    cfx_t_gen_impulse(cfx_t_in[0], 48000u, 10u, 0.9f);
    struct cfx_t_ev e2[2] = {{0, CFX_P_COLOR, code_f(200)}, {0, CFX_P_PARAM, 1.0f}};
    const float *min[2] = {cfx_t_in[0], NULL};
    float *mo[2] = {cfx_t_out[1][0], NULL};
    cfx_t_render(q, min, mo, 48000u, 480u, e2, 2u, 0, 0);
    float tail = cfx_t_maxabs(cfx_t_out[1][0] + 40000u, 8000u);
    printf("impulse ring-out at code 200 PARAM 1: peak %.4f, after 0.83 s %.3g\n", (double)cfx_t_maxabs(cfx_t_out[1][0], 2000u), (double)tail);
    CFX_T_CHECK(tail < 1e-5f, "impulse tail %.3g after 0.83 s", (double)tail);
}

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
    struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 2u);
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
    /* measured on aarch64 and armhf (-ffp-contract=off); re-pinned from 0x3fb4a762ede4b084: PARAM 0.7 is now canonicalised to its 8-bit code (QA item 3) */
    CFX_T_CHECK(h == 0xa030a65f854bfb0eull, "fixed render checksum %016llx differs from the recorded 0xa030a65f854bfb0e (architecture or algorithm change)", (unsigned long long)h);
    printf("determinism: fixed 1 s stereo render checksum %016llx (compare native and armhf with -ffp-contract=off)\n", (unsigned long long)h);
}

static void test_cpu(void) {
    const unsigned rate = 48000u, blk = 225u, blocks = 4000u;
    struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 2u);
    static float a[2][225], b[2][225];
    uint32_t s = 5u;
    for (unsigned i = 0; i < blk; ++i) { a[0][i] = 0.5f * cfx_rng_f(&s); a[1][i] = 0.5f * cfx_rng_f(&s); }
    const float *in[2] = {a[0], a[1]};
    float *out[2] = {b[0], b[1]};
    double worst = 0.0, total = 0.0, first = 0.0;
    for (unsigned k = 0; k < blocks; ++k) {
        cfx_set_parameter(p, CFX_P_COLOR, code_f(10 + (int)(k * 7u % 100u) + ((k & 1u) ? 130 : 0)));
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
    struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 2u);
    memcpy(cfx_ns_res[0], cfx_ns_mus[0], n * sizeof(float));
    memcpy(cfx_ns_res[1], cfx_ns_mus[1], n * sizeof(float));
    const float *in[2] = {cfx_ns_mus[0], cfx_ns_mus[1]};
    float *out[2] = {cfx_ns_res[0], cfx_ns_res[1]};
    static struct cfx_t_ev ev[4000];
    unsigned nev = 0;
    ev[nev++] = (struct cfx_t_ev){0, CFX_P_PARAM, param};
    if (!sweep) ev[nev++] = (struct cfx_t_ev){0, CFX_P_COLOR, colour};
    else {
        static const double kf[][2] = {{0, .5}, {0.5, .5}, {2.5, 0.0}, {3.0, 0.0}, {5.0, 1.0}, {5.5, 1.0}, {7.5, 0.5}, {8.0, 0.5}};
        for (unsigned at = 0; at < n; at += 128u) {
            double t = (double)at / rate, v = 0.5;
            for (unsigned k = 1; k < 8u; ++k) if (t <= kf[k][0]) { v = kf[k - 1][1] + (kf[k][1] - kf[k - 1][1]) * (t - kf[k - 1][0]) / (kf[k][0] - kf[k - 1][0]); break; }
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
    render_variant(dir, "sweep-centre", 0.5f, 0.5f, 0);
    render_variant(dir, "sweep-min", 0.0f, 0.5f, 0);
    render_variant(dir, "sweep-max", 1.0f, 0.5f, 0);
    render_variant(dir, "sweep-sweep", 0.5f, 0.5f, 1);
    render_variant(dir, "sweep-min-param0", 0.0f, 0.0f, 0);
    render_variant(dir, "sweep-min-param1", 0.0f, 1.0f, 0);
    render_variant(dir, "sweep-max-param0", 1.0f, 0.0f, 0);
    render_variant(dir, "sweep-max-param1", 1.0f, 1.0f, 0);
    render_variant(dir, "sweep-low-mid", code_f(60), 0.5f, 0);
    render_variant(dir, "sweep-high-mid", code_f(190), 0.5f, 0);
    render_variant(dir, "sweep-sweep-param0", 0.5f, 0.0f, 1);
    render_variant(dir, "sweep-sweep-param1", 0.5f, 1.0f, 1);
}
static int fxs_ok_lim(float x, double want) { return fabs((double)cfx_sw_lim(x) - want) < 2e-5; }

/* ---- independent fixtures: hostile input, the limiter, lattice timing, smoothing time ---- */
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
                    struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rates[r], chans);
                    unsigned n = rates[r], at = n - 64u;
                    memset(cfx_t_in[0], 0, n * sizeof(float));
                    memset(cfx_t_in[1], 0, n * sizeof(float));
                    for (unsigned k = 0; k < NB; ++k) cfx_t_in[0][at + k] = cfx_t_in[1][at + k] = bad[k];
                    struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(warm ? 250 : code)}, {rates[r] / 4u, CFX_P_COLOR, code_f(code)}};
                    const float *in[2] = {cfx_t_in[0], chans > 1u ? cfx_t_in[1] : NULL};
                    float *out[2] = {cfx_t_out[0][0], chans > 1u ? cfx_t_out[0][1] : NULL};
                    cfx_t_render(p, in, out, n, 225u, ev, warm ? 2u : 1u, 0, 0);
                    for (unsigned ch = 0; ch < chans; ++ch)
                        for (unsigned k = 0; k < NB; ++k)
                            CFX_T_CHECK(cfx_t_out[0][ch][at + k] == want[k], "%u Hz %uch ch%u code %d (%s): hostile input %g gave %g, expected %g", rates[r], chans, ch, code, warm ? "after an excursion" : "cold",
                                        (double)bad[k], (double)cfx_t_out[0][ch][at + k], (double)want[k]);
                }
    /* active, fully engaged (end stops): the wet path only sees the guarded value and ends in the limiter (asymptote 2.0) */
    for (unsigned a = 0; a < 2u; ++a) {
        struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, 48000u, 2u);
        unsigned n = 24000u, at = 20000u;
        memset(cfx_t_in[0], 0, n * sizeof(float));
        memset(cfx_t_in[1], 0, n * sizeof(float));
        for (unsigned k = 0; k < NB; ++k) cfx_t_in[0][at + k] = cfx_t_in[1][at + k] = bad[k];
        struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, a ? 0.0f : 1.0f}};
        const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
        float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
        cfx_t_render(p, in, out, n, 225u, ev, 1u, 0, 0);
        for (unsigned ch = 0; ch < 2u; ++ch)
            for (unsigned i = at; i < n; ++i) {
                double o = (double)cfx_t_out[0][ch][i];
                CFX_T_CHECK(isfinite(o) && fabs(o) < 2.0001, "end stop %d: hostile input gave %g at +%u", a ? 0 : 255, o, i - at);
            }
    }
    /* 2. the output limiter, fixed values: identity to 1.0, then 1 + tanh(a - 1), bounded by 2.0 */
    CFX_T_CHECK(fxs_ok_lim(0.0f, 0.0) && fxs_ok_lim(0.5f, 0.5) && fxs_ok_lim(-1.0f, -1.0) && fxs_ok_lim(1.0f, 1.0), "limiter is not the identity up to 1");
    CFX_T_CHECK(fxs_ok_lim(1.5f, 1.462117) && fxs_ok_lim(-3.0f, -1.964028) && fxs_ok_lim(1.1f, 1.099668), "limiter values: %.6f %.6f %.6f", (double)cfx_sw_lim(1.5f), (double)cfx_sw_lim(-3.0f), (double)cfx_sw_lim(1.1f));
    CFX_T_CHECK(cfx_sw_lim(100.0f) > 1.9999f && cfx_sw_lim(100.0f) <= 2.0001f && cfx_sw_lim(-1.0e6f) < -1.9999f && cfx_sw_lim(-1.0e6f) >= -2.0001f, "limiter ceiling is not 2.0");
    /* 3. lattice timing: the colour moves to the end stop after the first sample; the output is the dry input exactly until the wet
     * share (ramped from the tick at sample 16) is above zero, the first differing sample is index 16 of the following run. */
    {
        struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, 48000u, 1u);
        cfx_t_gen_noise(cfx_t_in[0], 512u, 0.5f, 7u);
        const float *in[2] = {cfx_t_in[0], NULL};
        float *out[2] = {cfx_t_out[0][0], NULL};
        cfx_process(p, in, out, 1u);
        cfx_set_parameter(p, CFX_P_COLOR, 1.0f);
        in[0] = cfx_t_in[0] + 1;
        cfx_process(p, in, out, 200u);
        unsigned first = 200u;
        for (unsigned i = 0; i < 200u; ++i) if (cfx_t_out[0][0][i] != cfx_t_in[0][1 + i]) { first = i; break; }
        printf("lattice: first wet sample %u samples after the control change (tick lattice 16)\n", first);
        CFX_T_CHECK(first == 16u, "first wet sample at %u, expected 16 (lattice tick at 16, ramp from zero)", first);
    }
    /* 4. smoothing time of the wet share (6 ms) and the edges: DC 0.5 through a window that blocks DC: out = dry x (1 - mix), 63.2 % after 6 ms */
    {
        const unsigned rate = 48000u, n = rate / 2u;
        for (unsigned i = 0; i < n; ++i) cfx_t_in[0][i] = 0.5f;
        struct cfx_processor *p = cfx_t_make(CFX_SWEEP, 0, rate, 1u);
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, code_f(128)}, {rate / 4u, CFX_P_COLOR, 1.0f}};
        const float *in[2] = {cfx_t_in[0], NULL};
        float *out[2] = {cfx_t_out[0][0], NULL};
        cfx_t_render(p, in, out, n, 225u, ev, 2u, 0, 0);
        unsigned w = 0;
        for (unsigned i = rate / 4u; i < n; ++i)
            if (cfx_t_out[0][0][i] <= 0.5f * 0.368f) { w = i - rate / 4u; break; }
        double ms = (double)w * 1000.0 / (double)rate;
        printf("smoothing: dry share falls to 36.8 %% after %.2f ms (design: wet share 6 ms)\n", ms);
        CFX_T_CHECK(ms > 5.0 && ms < 8.0, "wet share smoothing: 63 %% after %.2f ms, design 6 ms", ms);
    }
}

/* ---- the first move out of the neutral band does not depend on the history while the wet share is 0 ---- */
static void test_history(void) {
    const unsigned rate = 48000u, n = 9600u, t = 4800u;
    cfx_t_gen_noise(cfx_t_in[0], n, 0.3f, 5u);
    const float *in[2] = {cfx_t_in[0], NULL};
    float *outa[2] = {cfx_t_out[0][0], NULL}, *outb[2] = {cfx_t_out[1][0], NULL};
    struct cfx_t_ev ea[3] = {{0, CFX_P_COLOR, code_f(128)}, {0, CFX_P_PARAM, 0.5f}, {t, CFX_P_COLOR, code_f(235)}};
    struct cfx_t_ev eb[4] = {{0, CFX_P_COLOR, code_f(128)}, {0, CFX_P_PARAM, 1.0f}, {t, CFX_P_PARAM, 0.5f}, {t, CFX_P_COLOR, code_f(235)}};
    cfx_t_render(cfx_t_make(CFX_SWEEP, 0, rate, 1u), in, outa, n, 480u, ea, 3u, 0, 0);
    cfx_t_render(cfx_t_make(CFX_SWEEP, 1, rate, 1u), in, outb, n, 480u, eb, 4u, 0, 0);
    CFX_T_CHECK(cfx_t_maxdiff(cfx_t_out[0][0], cfx_t_out[1][0], n) == 0.0f, "the first move out of the band depends on the PARAM history (difference %.3g)", (double)cfx_t_maxdiff(cfx_t_out[0][0], cfx_t_out[1][0], n));
    CFX_T_CHECK(cfx_t_maxdiff(cfx_t_out[0][0] + t, cfx_t_in[0] + t, 400u) > 0.0f, "no effect after the move (test setup)");
}

int main(void) {
    test_conformance();
    test_neutral();
    test_window();
    test_level();
    test_oracle();
    test_stability();
    test_clicks();
    test_independence();
    test_fixtures();
    test_history();
    test_determinism();
    test_cpu();
    test_listen();
    return cfx_t_done("test_cfx_sweep");
}
