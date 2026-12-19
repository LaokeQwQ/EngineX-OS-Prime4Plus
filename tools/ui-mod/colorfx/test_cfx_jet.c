/* Tests of JET (cfx_jet.h): conformance, control curves, the sweep (delay range, rate, stereo phase) measured with impulses at several
 * rates, regeneration and ring time, level on music, no clicks, deterministic phase after reset, stereo independence, mono, extremes,
 * stability, CPU, listening renders. */
#define _POSIX_C_SOURCE 200809L
#include "test_cfx_edj_common.h"

static const struct cfx_t_ev base_none[1] = {{0, CFX_P_COLOR, 0.5f}};
static const struct edj_cfg cfg = {CFX_JET, "jet", base_none, 1u, 1.6};

/* Impulses every 25 ms; the first peak 0.15 .. 14 ms after each is the comb's delay at that moment. Returns the number of readings. */
static unsigned measure_sweep(unsigned rate, float colour, float param, unsigned seconds, double *d_ms, unsigned maxn) {
    const unsigned n = seconds * rate, step = rate / 40u;
    memset(edj_in[0], 0, (size_t)n * sizeof(float));
    memset(edj_in[1], 0, (size_t)n * sizeof(float));
    for (unsigned i = step; i + step < n; i += step) edj_in[0][i] = edj_in[1][i] = 0.5f;
    struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, colour}, {0, CFX_P_PARAM, param}, {0, CFX_P_LEVEL, 1.0f}};
    edj_run(CFX_JET, rate, ev, 3u, n, 480u);
    unsigned k = 0;
    for (unsigned i = step; i + step < n && k < maxn; i += step) {
        unsigned a = i + (unsigned)(0.00015 * rate), b = i + (unsigned)(0.014 * rate);
        float best = 0.0f;
        unsigned at = a;
        for (unsigned j = a; j < b; ++j) {
            float v = fabsf(edj_out[0][j]);
            if (v > best) { best = v; at = j; }
        }
        d_ms[k++] = (double)(at - i) * 1000.0 / (double)rate;
    }
    return k;
}

static void test_sweep(void) {
    static double d[600];
    static const unsigned rates[] = {44100u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r) {
        for (unsigned level = 0; level < 2u; ++level) {
            float colour = level ? 1.0f : 0.78f; /* max, and a moderate setting (|colour| about 0.5) */
            unsigned k = measure_sweep(rates[r], colour, 0.5f, 12u, d, 600u);
            double lo = 1e9, hi = 0.0, mean = 0.0;
            for (unsigned i = 0; i < k; ++i) { if (d[i] < lo) lo = d[i]; if (d[i] > hi) hi = d[i]; mean += d[i]; }
            mean /= (double)k;
            unsigned cross = 0;
            for (unsigned i = 1; i < k; ++i) if ((d[i - 1u] - 1.9) * (d[i] - 1.9) < 0.0) ++cross; /* around the geometric centre 1.9 ms */
            double hz = (double)cross / 2.0 / 12.0;
            double nn = level ? 1.0 : (double)(cfx_ctl8(colour) - 128) / 127.0;
            double oct = 1.4 + 3.9 * nn; /* params/jet.md: sweep depth 1.4 + 3.9 n octaves around 1.9 ms */
            double elo = 1.9 * pow(2.0, -0.5 * oct), ehi = 1.9 * pow(2.0, 0.5 * oct);
            printf("jet sweep %u Hz, colour %.2f: delay %.2f .. %.2f ms (design %.2f .. %.2f), sweep %.2f Hz (design 0.49)\n", rates[r], (double)colour, lo, hi, elo, ehi, hz);
            CFX_T_CHECK(lo < elo + 0.08 + 0.4 * elo && lo > elo * 0.6 - 0.05, "jet %u Hz: shortest delay %.3f ms vs design %.3f", rates[r], lo, elo);
            CFX_T_CHECK(hi > ehi * 0.93 && hi < ehi * 1.05, "jet %u Hz: longest delay %.3f ms vs design %.3f", rates[r], hi, ehi);
            CFX_T_CHECK(fabs(hz - 0.49) < 0.12, "jet %u Hz: sweep rate %.3f Hz vs 0.49", rates[r], hz);
        }
    }
    /* the rate control: 0.75 -> 0.08 * 2^(5.23 * 0.75) = 1.2 Hz, 1.0 -> 3 Hz */
    static const float ps[2] = {0.75f, 1.0f};
    for (unsigned i = 0; i < 2u; ++i) {
        unsigned k = measure_sweep(48000u, 1.0f, ps[i], 12u, d, 600u);
        unsigned cross = 0;
        for (unsigned j = 1; j < k; ++j) if ((d[j - 1u] - 1.9) * (d[j] - 1.9) < 0.0) ++cross;
        double want = 0.08 * pow(2.0, 5.23 * (double)ps[i]); /* params/jet.md */
        double hz = (double)cross / 2.0 / 12.0;
        printf("jet rate PARAM %.2f: %.2f Hz measured, %.2f Hz design (impulses every 25 ms resolve it up to about 10 Hz)\n", (double)ps[i], hz, want);
        CFX_T_CHECK(fabs(hz - want) < 0.25 * want + 0.15, "jet PARAM %.2f: rate %.2f Hz vs %.2f", (double)ps[i], hz, want);
    }
}


/* ---- design numbers of params/jet.md, written here independently of cfx_jet.h ---- */
static const double ref_mix[] = {0.00, 0.00, 0.10, 0.25, 0.40, 0.60, 1.00, 0.95};  /* |colour| -> wet mix */
static const double ref_level[] = {0.00, 0.00, 0.50, 1.00, 1.00, 1.30};            /* LEVEL -> wet trim */
static double ref_fb(double n, double fbparam) { /* regeneration magnitude, cap 0.92 */
    if (n <= 0.0) return 0.0;
    double g = 0.85 * pow(n, 0.7) * (0.5 + fbparam);
    return g > 0.92 ? 0.92 : g;
}
static double ref_n(int code) { return fabs(edj_bip(code)); }

/* The control targets after a settle, read from the effect's smoothers, against the design law; the compensation too. */
static void test_targets(void) {
    const unsigned rate = 48000u;
    static const int codes[] = {255, 240, 224, 192, 160, 140, 130, 0, 16, 32, 64, 100, 120};
    static const float lvs[] = {0.5f, 1.0f, 0.25f};
    static const float fbs[] = {0.5f, 0.0f, 1.0f};
    for (unsigned c = 0; c < sizeof codes / sizeof codes[0]; ++c) {
        for (unsigned k = 0; k < 3u; ++k) {
            struct cfx_processor *p = edj_make(CFX_JET, 0, rate, 2u);
            if (!p) return;
            const struct cfx_jet *j = (const struct cfx_jet *)p;
            cfx_set_parameter(p, CFX_P_COLOR, cfx_ctl8_norm(codes[c]));
            cfx_set_parameter(p, CFX_P_LEVEL, lvs[k]);
            cfx_set_parameter(p, CFX_P_FEEDBACK, fbs[k]);
            cfx_set_parameter(p, CFX_P_PARAM, 0.25f * (float)k + 0.1f);
            static float z[4800];
            const float *in[2] = {z, z};
            float *out[2] = {edj_aux[0], edj_aux[1]};
            for (unsigned b = 0; b < 8u; ++b) cfx_process(p, in, out, 4800u);
            const double n = ref_n(codes[c]), sgn = edj_bip(codes[c]) < 0.0 ? -1.0 : 1.0;
            const double mix = edj_pwl(ref_mix, 4u, n) * edj_pwl(ref_level, 3u, (double)lvs[k]);
            const double g = sgn * ref_fb(n, (double)fbs[k]);
            CFX_T_CHECK(fabs((double)j->sm_mix.y - mix) < 1e-5, "jet colour code %d LEVEL %.2f: wet mix %.5f vs design %.5f", codes[c], (double)lvs[k], (double)j->sm_mix.y, mix);
            CFX_T_CHECK(fabs((double)j->sm_fb.y - g) < 1e-5, "jet colour code %d FEEDBACK %.2f: regeneration %.5f vs design %.5f", codes[c], (double)fbs[k], (double)j->sm_fb.y, g);
            CFX_T_CHECK(fabs((double)j->sm_oct.y - (n > 0.0 ? 1.4 + 3.9 * n : 0.0)) < 1e-5, "jet colour code %d: depth %.4f octaves vs design %.4f", codes[c], (double)j->sm_oct.y, 1.4 + 3.9 * n);
            CFX_T_CHECK(fabs((double)j->sm_off.y - (0.10 + 0.15 * n)) < 1e-5, "jet colour code %d: stereo phase offset %.5f turns vs design %.5f", codes[c], (double)j->sm_off.y, 0.10 + 0.15 * n);
            CFX_T_CHECK(fabs((double)j->sm_lp.y - 7500.0 * (1.0 - 0.35 * n)) < 0.01, "jet colour code %d: loop low-pass %.2f Hz vs design %.2f", codes[c], (double)j->sm_lp.y, 7500.0 * (1.0 - 0.35 * n));
            CFX_T_CHECK(fabs((double)j->sm_rate.y - 0.08 * pow(2.0, 5.23 * (double)cfx_param_canon(0.25f * (float)k + 0.1f))) < 1e-3, "jet sweep rate %.4f Hz", (double)j->sm_rate.y);
            CFX_T_CHECK(fabs((double)j->comp - sqrt(1.0 - 0.7 * g * g)) < 1e-4, "jet colour code %d: wet compensation %.5f vs design %.5f", codes[c], (double)j->comp, sqrt(1.0 - 0.7 * g * g));
            const double fcl = 7500.0 * (1.0 - 0.35 * n), a = 1.0 - exp(-6.283185307179586 * fcl / (double)rate);
            CFX_T_CHECK(fabs((double)j->q.a_lp - a) < 2e-4 * a + 1e-6, "jet colour code %d: loop low-pass coefficient %.5f vs %.5f", codes[c], (double)j->q.a_lp, a);
            CFX_T_CHECK(fabs((double)j->q.a_hp - (1.0 - exp(-6.283185307179586 * 80.0 / (double)rate))) < 2e-6, "jet loop high-pass coefficient %.6f", (double)j->q.a_hp);
            CFX_T_CHECK(j->q.lim == 1.6f, "jet saturator ceiling %.3f vs 1.6", (double)j->q.lim);
            if (c == 0u && k == 0u) printf("jet targets: colour code 255 -> mix %.4f, regeneration %+.4f, depth %.3f oct, offset %.3f turns, loop low-pass %.0f Hz\n", (double)j->sm_mix.y, (double)j->sm_fb.y, (double)j->sm_oct.y, (double)j->sm_off.y, (double)j->sm_lp.y);
        }
    }
}

/* The first output sample of an impulse is the input times the normalisation 1 / (1 + 0.4 mix + 0.4 mix |g|) (nothing has come back yet). */
static void test_normalisation(void) {
    const unsigned rate = 48000u, n = 64u;
    static const int codes[] = {255, 224, 192, 160, 140, 0, 32, 100};
    static const float lvs[] = {0.5f, 1.0f, 0.25f};
    for (unsigned c = 0; c < sizeof codes / sizeof codes[0]; ++c) {
        for (unsigned k = 0; k < 3u; ++k) {
            memset(edj_in[0], 0, (size_t)n * sizeof(float));
            memset(edj_in[1], 0, (size_t)n * sizeof(float));
            edj_in[0][0] = edj_in[1][0] = 0.5f;
            struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, cfx_ctl8_norm(codes[c])}, {0, CFX_P_LEVEL, lvs[k]}, {0, CFX_P_FEEDBACK, 0.25f * (float)k + 0.25f}};
            edj_run(CFX_JET, rate, ev, 3u, n, 64u);
            const double nn = ref_n(codes[c]), mix = edj_pwl(ref_mix, 4u, nn) * edj_pwl(ref_level, 3u, (double)lvs[k]), g = ref_fb(nn, 0.25 * (double)k + 0.25);
            const double want = 0.5 / (1.0 + 0.4 * mix + 0.4 * mix * g);
            CFX_T_CHECK(fabs((double)edj_out[0][0] - want) < 2e-5, "jet colour code %d LEVEL %.2f: first sample %.6f vs design %.6f", codes[c], (double)lvs[k], (double)edj_out[0][0], want);
        }
    }
}

/* The right channel sweeps with a phase offset of 0.10 + 0.15 |colour| turns: delay readings of both channels, fitted to a sine of the
 * known sweep rate in the log domain; also the depth (+-oct/2 octaves around 1.9 ms) and the centre. */
static void test_stereo_phase(void) {
    const unsigned rate = 48000u, secs = 12u, step = rate / 40u, n = secs * rate;
    static const int codes[] = {255, 200, 160};
    for (unsigned c = 0; c < 3u; ++c) {
        memset(edj_in[0], 0, (size_t)n * sizeof(float));
        memset(edj_in[1], 0, (size_t)n * sizeof(float));
        for (unsigned i = step; i + step < n; i += step) edj_in[0][i] = edj_in[1][i] = 0.5f;
        struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, cfx_ctl8_norm(codes[c])}, {0, CFX_P_PARAM, 0.5f}, {0, CFX_P_LEVEL, 1.0f}};
        edj_run(CFX_JET, rate, ev, 3u, n, 480u);
        const double f = 0.08 * pow(2.0, 5.23 * 0.5), tp = 6.283185307179586;
        double a[2], b[2], m0[2];
        double yy[2][600], tt[600];
        unsigned k = 0;
        for (unsigned i = step; i + step < n && k < 600u; i += step, ++k) {
            unsigned lo = i + (unsigned)(0.00015 * rate), hi = i + (unsigned)(0.014 * rate);
            for (unsigned ch = 0; ch < 2u; ++ch) {
                float best = 0.0f;
                unsigned at = lo;
                for (unsigned q = lo; q < hi; ++q) {
                    float v = fabsf(edj_out[ch][q]);
                    if (v > best) { best = v; at = q; }
                }
                yy[ch][k] = log((double)(at - i) * 1000.0 / (double)rate / 1.9) / log(2.0);
            }
            tt[k] = (double)i / (double)rate;
        }
        for (unsigned ch = 0; ch < 2u; ++ch) { /* least squares y = m + a sin + b cos, normal equations */
            double M[3][4] = {{0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}};
            for (unsigned q = 0; q < k; ++q) {
                const double bas[3] = {1.0, sin(tp * f * tt[q]), cos(tp * f * tt[q])};
                for (int r = 0; r < 3; ++r) {
                    for (int col = 0; col < 3; ++col) M[r][col] += bas[r] * bas[col];
                    M[r][3] += bas[r] * yy[ch][q];
                }
            }
            for (int i = 0; i < 3; ++i) {
                for (int r = i + 1; r < 3; ++r) {
                    double fct = M[r][i] / M[i][i];
                    for (int col = i; col < 4; ++col) M[r][col] -= fct * M[i][col];
                }
            }
            double cof[3] = {0, 0, 0};
            for (int i = 2; i >= 0; --i) {
                double v = M[i][3];
                for (int col = i + 1; col < 3; ++col) v -= M[i][col] * cof[col];
                cof[i] = v / M[i][i];
            }
            m0[ch] = cof[0]; a[ch] = cof[1]; b[ch] = cof[2];
        }
        double ph[2], amp[2];
        for (unsigned ch = 0; ch < 2u; ++ch) { ph[ch] = atan2(b[ch], a[ch]) / tp; amp[ch] = sqrt(a[ch] * a[ch] + b[ch] * b[ch]); }
        double dphi = ph[1] - ph[0];
        if (dphi < 0.0) dphi += 1.0;
        const double nn = ref_n(codes[c]), want = 0.10 + 0.15 * nn, oct = 1.4 + 3.9 * nn;
        printf("jet stereo phase, colour code %d: right leads by %.3f turns (design %.3f), depth %.2f / %.2f octaves peak (design %.2f), centre %+.3f / %+.3f octaves\n", codes[c], dphi, want, amp[0], amp[1], 0.5 * oct, m0[0], m0[1]);
        CFX_T_CHECK(fabs(dphi - want) < 0.03, "jet colour code %d: stereo phase offset %.3f turns vs design %.3f", codes[c], dphi, want);
        CFX_T_CHECK(fabs(amp[0] - 0.5 * oct) < 0.07 * oct && fabs(amp[1] - 0.5 * oct) < 0.07 * oct, "jet colour code %d: sweep depth %.2f / %.2f vs design %.2f octaves", codes[c], amp[0], amp[1], 0.5 * oct);
        CFX_T_CHECK(fabs(m0[0]) < 0.12 && fabs(m0[1]) < 0.12, "jet colour code %d: sweep centre off 1.9 ms by %.3f / %.3f octaves", codes[c], m0[0], m0[1]);
    }
}


/* Smoother times (params/jet.md): after one time constant of a colour step from the centre to full, a smoothed control has covered
 * 1 - 1/e of the way; reset puts the sweep phase back to 0. */
static void test_smoothing_and_reset(void) {
    const unsigned rate = 48000u;
    struct cfx_processor *p = edj_make(CFX_JET, 0, rate, 2u);
    if (!p) return;
    const struct cfx_jet *j = (const struct cfx_jet *)p;
    static float z[4800];
    const float *in[2] = {z, z};
    float *out[2] = {edj_aux[0], edj_aux[1]};
    cfx_process(p, in, out, 480u);
    /* mix 40 ms, regeneration 60 ms, depth 120 ms: read at their own time constants (the sample after the step is 1 away) */
    const struct { const char *name; unsigned ms; double target; const struct cfx_sm *sm; } chk[3] = {
        {"mix", 40u, 0.95, &j->sm_mix}, {"regeneration", 60u, 0.85, &j->sm_fb}, {"depth", 120u, 5.3, &j->sm_oct}};
    for (unsigned k = 0; k < 3u; ++k) {
        struct cfx_processor *q = edj_make(CFX_JET, 1, rate, 2u);
        if (!q) return;
        const struct cfx_jet *jq = (const struct cfx_jet *)q;
        cfx_process(q, in, out, 480u);
        cfx_set_parameter(q, CFX_P_COLOR, 1.0f);
        const unsigned want = chk[k].ms * rate / 1000u;
        for (unsigned i = 0; i < want; ++i) cfx_process(q, in, out, 1u);
        const struct cfx_sm *sm = k == 0u ? &jq->sm_mix : (k == 1u ? &jq->sm_fb : &jq->sm_oct);
        const double got = (double)sm->y / chk[k].target;
        printf("jet smoothing: %s covers %.3f of its step after %u ms (design %.3f)\n", chk[k].name, got, chk[k].ms, 1.0 - exp(-1.0));
        CFX_T_CHECK(fabs(got - (1.0 - exp(-1.0))) < 0.03, "jet %s smoother: %.3f of the step after %u ms, design 0.632", chk[k].name, got, chk[k].ms);
    }
    cfx_reset(p);
    CFX_T_CHECK(j->ph == 0.0f, "jet: sweep phase %.3f after reset, design 0", (double)j->ph);
    cfx_set_parameter(p, CFX_P_COLOR, 1.0f);
    cfx_process(p, in, out, 4800u);
    CFX_T_CHECK(j->ph > 0.0f, "jet: sweep does not run");
    cfx_reset(p);
    CFX_T_CHECK(j->ph == 0.0f, "jet: sweep phase %.3f after a second reset, design 0", (double)j->ph);
}

/* Ring time of the regeneration: T20 of the impulse response, moderate versus maximum. */
static void test_ringing(void) {
    const unsigned rate = 48000u, n = rate;
    double t20[2];
    static const float cols[2] = {0.78f, 1.0f};
    for (unsigned c = 0; c < 2u; ++c) {
        memset(edj_in[0], 0, (size_t)n * sizeof(float));
        memset(edj_in[1], 0, (size_t)n * sizeof(float));
        edj_in[0][rate / 4u] = edj_in[1][rate / 4u] = 0.5f;
        struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, cols[c]}, {0, CFX_P_PARAM, 0.0f}, {0, CFX_P_LEVEL, 1.0f}};
        edj_run(CFX_JET, rate, ev, 3u, n, 512u);
        double peak = 0.0;
        for (unsigned i = rate / 4u + 1u; i < n; ++i) if (fabs((double)edj_out[0][i]) > peak) peak = fabs((double)edj_out[0][i]);
        unsigned last = rate / 4u;
        for (unsigned i = rate / 4u + 1u; i < n; ++i) if (fabs((double)edj_out[0][i]) > 0.1 * peak) last = i;
        t20[c] = (double)(last - rate / 4u) * 1000.0 / (double)rate;
        printf("jet regeneration at colour %.2f: impulse response above -20 dB (re its largest echo) for %.1f ms\n", (double)cols[c], t20[c]);
    }
    CFX_T_CHECK(t20[0] < 40.0, "jet moderate setting rings for %.1f ms (metallic)", t20[0]);
    CFX_T_CHECK(t20[1] > 1.8 * t20[0] && t20[1] > 10.0, "jet maximum does not ring out into a strong whoosh (%.1f ms vs %.1f ms)", t20[1], t20[0]);
}

/* Output level on music stays near the input's at every setting (wet level is compensated). */
static void test_level(void) {
    const unsigned rate = 48000u, n = 8u * rate;
    edj_music(edj_in[0], edj_in[1], n, rate);
    double din = edj_db(edj_rms(edj_in[0], 0, n));
    static const float cols[] = {0.0f, 0.2f, 0.35f, 0.5f, 0.65f, 0.8f, 1.0f};
    printf("jet level on music (dry %.1f dB):", din);
    for (unsigned i = 0; i < sizeof cols / sizeof cols[0]; ++i) {
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, cols[i]}, {0, CFX_P_PARAM, 0.5f}};
        edj_run(CFX_JET, rate, ev, 2u, n, 225u);
        double dout = edj_db(edj_rms(edj_out[0], 0, n));
        float pk = cfx_t_maxabs(edj_out[0], n);
        printf(" %.2f:%+.1f", (double)cols[i], dout - din);
        CFX_T_CHECK(fabs(dout - din) < 4.0, "jet colour %.2f: level %+.1f dB against the input", (double)cols[i], dout - din);
        CFX_T_CHECK(pk < 1.6f, "jet colour %.2f: peak %.2f", (double)cols[i], (double)pk);
    }
    printf(" dB\n");
}

/* Reset puts the sweep back to phase 0: the render after a reset equals a fresh render (also compared after a different history). */
static void test_reset_phase(void) {
    const unsigned rate = 48000u, n = 2u * rate;
    cfx_t_gen_noise(edj_in[0], n, 0.4f, 3u);
    cfx_t_gen_noise(edj_in[1], n, 0.4f, 4u);
    struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 0.9f}, {0, CFX_P_PARAM, 0.6f}};
    edj_run(CFX_JET, rate, ev, 2u, n, 512u);
    memcpy(edj_aux[0], edj_out[0], (size_t)n * sizeof(float));
    struct cfx_processor *p = edj_make(CFX_JET, 1, rate, 2u);
    if (!p) return;
    const float *in[2] = {edj_in[0], edj_in[1]};
    float *out[2] = {edj_out[0], edj_out[1]};
    cfx_t_render(p, in, out, rate / 3u + 17u, 300u, ev, 2u, 0, 0); /* some history */
    cfx_reset(p);
    cfx_t_render(p, in, out, n, 777u, ev, 2u, 0, 0);
    float d = cfx_t_maxdiff(edj_aux[0], edj_out[0], n);
    printf("jet reset: difference between a fresh render and a render after a reset %.3g\n", (double)d);
    CFX_T_CHECK(d == 0.0f, "jet: sweep phase is not deterministic after reset (%.3g)", (double)d);
    /* HOLD is not used by Jet: switching it changes nothing */
    struct cfx_t_ev ev2[3] = {{0, CFX_P_COLOR, 0.9f}, {0, CFX_P_PARAM, 0.6f}, {0, CFX_P_HOLD, 1.0f}};
    edj_run(CFX_JET, rate, ev2, 3u, n, 512u);
    CFX_T_CHECK(cfx_t_maxdiff(edj_aux[0], edj_out[0], n) == 0.0f, "jet: HOLD changes the sound");
}

/* Regeneration at the top with the FEEDBACK trim at its maximum: bounded. */
static void test_stability(void) {
    const unsigned rate = 48000u, n = 30u * rate;
    cfx_t_gen_noise(edj_in[0], n, 0.9f, 71u);
    cfx_t_gen_noise(edj_in[1], n, 0.9f, 72u);
    for (unsigned i = 10u * rate; i < n; ++i) edj_in[0][i] = edj_in[1][i] = 0.0f;
    for (unsigned s = 0; s < 2u; ++s) {
        struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, s ? 0.0f : 1.0f}, {0, CFX_P_FEEDBACK, 1.0f}, {0, CFX_P_PARAM, 0.9f}};
        edj_run(CFX_JET, rate, ev, 3u, n, 512u);
        struct cfx_t_stat st = cfx_t_stat_of(edj_out[0], n);
        float tail = edj_peak(edj_out[0], 11u * rate, n);
        printf("jet maximum regeneration (%s sign, FEEDBACK trim max): peak %.3f, after 1 s of silence %.2g\n", s ? "negative" : "positive", (double)st.peak, (double)tail);
        CFX_T_CHECK(st.nonfinite == 0u && st.denormal == 0u && st.peak < 6.0f, "jet unstable: peak %.3f, %u non-finite", (double)st.peak, st.nonfinite);
        CFX_T_CHECK(tail < 1.0e-3f, "jet regeneration does not die out in silence (%.3g)", (double)tail);
    }
}

static void render(const char *name, const struct cfx_t_ev *ev, unsigned nev) {
    const unsigned rate = 48000u, n = 8u * rate;
    edj_music(edj_in[0], edj_in[1], n, rate);
    edj_run(CFX_JET, rate, ev, nev, n, 225u);
    char label[64];
    snprintf(label, sizeof label, "jet-%s", name);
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
        CFX_T_CHECK(d == 0.0f, "jet centre render differs from the input by %.3g", (double)d);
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
    { struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 0.75f}, {0, CFX_P_PARAM, 0.15f}}; render("param-slow", ev, 2u); }
    { struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 0.75f}, {0, CFX_P_PARAM, 0.9f}}; render("param-fast", ev, 2u); }
    { struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 0.68f}, {0, CFX_P_PARAM, 0.5f}}; render("moderate-right", ev, 2u); }
    { struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 0.32f}, {0, CFX_P_PARAM, 0.5f}}; render("moderate-left", ev, 2u); }
    {
        static struct cfx_t_ev ev[100];
        unsigned k = 0;
        ev[k++] = (struct cfx_t_ev){0, CFX_P_COLOR, 1.0f};
        for (unsigned i = 0; i < 80u; ++i) ev[k++] = (struct cfx_t_ev){(uint64_t)i * (8u * rate / 80u), CFX_P_PARAM, 0.1f + 0.8f * (float)i / 79.0f};
        render("rate-sweep", ev, k);
    }
}

/* ---- mutation-hardening tests: numbers written from params/jet.md, never read from cfx_jet.h ---- */

/* Smoother times not covered above: sweep rate 150 ms, stereo offset and loop low-pass 120 ms. */
static void test_smoother_times_more(void) {
    edj_t_smoother("jet sweep rate", CFX_JET, offsetof(struct cfx_jet, sm_rate), CFX_P_PARAM, 0.5f, 1.0f, 150.0);
    edj_t_smoother("jet stereo offset", CFX_JET, offsetof(struct cfx_jet, sm_off), CFX_P_COLOR, 0.5f, 1.0f, 120.0);
    edj_t_smoother("jet loop low-pass", CFX_JET, offsetof(struct cfx_jet, sm_lp), CFX_P_COLOR, 0.5f, 1.0f, 120.0);
}

/* The sweep phase is 0 at the very first sample after prepare and after a reset: the left delay is the centre 1.9 ms exactly, the right one
 * (phase offset 0.10 + 0.15 = 0.25 turns at full colour, sine = 1) is 5.3 / 2 octaves above it. */
static void test_first_sample_phase(void) {
    const unsigned rate = 48000u;
    for (unsigned pass = 0; pass < 2u; ++pass) {
        struct cfx_processor *p = edj_make(CFX_JET, 0, rate, 2u);
        if (!p) return;
        const struct cfx_jet *j = (const struct cfx_jet *)p;
        static float z[4];
        const float *in[2] = {z, z};
        float *out[2] = {edj_aux[0], edj_aux[1]};
        if (pass) {
            cfx_set_parameter(p, CFX_P_COLOR, 0.2f);
            cfx_process(p, in, out, 3u);
            cfx_reset(p);
        }
        cfx_set_parameter(p, CFX_P_COLOR, 1.0f);
        cfx_process(p, in, out, 1u);
        const double d0 = 0.0019 * (double)rate, d1 = d0 * pow(2.0, 0.5 * 5.3);
        CFX_T_CHECK(fabs(j->st[0].dt - d0) < 0.003, "jet %s: left delay %.4f samples at the first sample, design %.4f (sweep phase 0)", pass ? "after reset" : "fresh", j->st[0].dt, d0);
        CFX_T_CHECK(fabs(j->st[1].dt / d1 - 1.0) < 1.0e-3, "jet %s: right delay %.3f samples at the first sample, design %.3f (offset 0.25 turns)", pass ? "after reset" : "fresh", j->st[1].dt, d1);
    }
}

/* The wet part is compensated for the regeneration: the first echo of an impulse (before any regeneration has come back) is
 * mix x sqrt(1 - 0.7 g^2) x the tap, times the output normalisation 1 / (1 + 0.4 mix + 0.4 mix |g|). Two FEEDBACK trims (g 0.425 and the cap 0.92)
 * give the same tap, so the ratio of their first echoes is the ratio of compensation times normalisation. */
static void test_wet_compensation_applied(void) {
    const unsigned rate = 48000u, n = 300u;
    static float first[300];
    static const float trims[2] = {0.0f, 1.0f};
    static const double gs[2] = {0.85 * 0.5, 0.92}; /* regeneration at full colour: 0.85 x (0.5 + trim), capped at 0.92 */
    for (unsigned k = 0; k < 2u; ++k) {
        memset(edj_in[0], 0, (size_t)n * sizeof(float));
        memset(edj_in[1], 0, (size_t)n * sizeof(float));
        edj_in[0][0] = edj_in[1][0] = 0.5f;
        struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 0.0f}, {0, CFX_P_FEEDBACK, trims[k]}};
        edj_run(CFX_JET, rate, ev, 3u, n, 300u);
        if (k == 0u) { memcpy(first, edj_out[0], (size_t)n * sizeof(float)); continue; }
        const double mix = 0.95;
        double want[2];
        for (unsigned m = 0; m < 2u; ++m) want[m] = sqrt(1.0 - 0.7 * gs[m] * gs[m]) / (1.0 + 0.4 * mix + 0.4 * mix * gs[m]);
        unsigned used = 0;
        for (unsigned i = 40u; i < 150u; ++i) {
            if (fabs((double)edj_out[0][i]) < 1.0e-3) continue;
            ++used;
            const double ratio = (double)first[i] / (double)edj_out[0][i], wr = want[0] / want[1];
            CFX_T_CHECK(fabs(ratio / wr - 1.0) < 0.005, "jet first echo at sample %u: ratio of the two regeneration trims %.4f vs design %.4f", i, ratio, wr);
        }
        CFX_T_CHECK(used >= 5u, "jet: the first echo is not found (%u samples)", used);
    }
}

/* The loop low-pass corner 7.5 kHz x (1 - 0.35 |colour|) is capped at 0.45 of the rate (the pole coefficient is 1 - exp(-2 pi fc / rate)). */
static void test_lowpass_corner_at_rate(void) {
    static const unsigned rates[] = {22050u, 48000u};
    static const int codes[] = {129, 160, 255};
    for (unsigned r = 0; r < 2u; ++r) {
        for (unsigned c = 0; c < 3u; ++c) {
            struct cfx_processor *p = edj_make(CFX_JET, 0, rates[r], 2u);
            if (!p) return;
            const struct cfx_jet *j = (const struct cfx_jet *)p;
            static float z[480];
            const float *in[2] = {z, z};
            float *out[2] = {edj_aux[0], edj_aux[1]};
            cfx_set_parameter(p, CFX_P_COLOR, cfx_ctl8_norm(codes[c]));
            cfx_process(p, in, out, 480u);
            const double fc = fmin(7500.0 * (1.0 - 0.35 * fabs(edj_bip(codes[c]))), 0.45 * (double)rates[r]), want = 1.0 - exp(-6.283185307179586 * fc / (double)rates[r]);
            CFX_T_CHECK(fabs((double)j->q.a_lp / want - 1.0) < 1.0e-4, "jet %u Hz colour code %d: loop low-pass coefficient %.6f vs %.6f (corner %.1f Hz)", rates[r], codes[c], (double)j->q.a_lp, want, fc);
        }
    }
}

static void test_send_clamp(void) {
    const struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_FEEDBACK, 0.5f}, {0, CFX_P_PARAM, 0.2f}};
    edj_t_send_clamp("jet", CFX_JET, ev, 3u, 0);
}

int main(void) {
    printf("struct sizes: cfx_jet %zu bytes (two 2048-float lines + state); union cfx_any %zu bytes\n", sizeof(struct cfx_jet), sizeof(union cfx_any));
    struct cfx_t_opts o = cfx_t_opts_default();
    o.neutral_centre = 1;
    o.neutral_tol = 0.0f; /* exactly dry: mix is 0 in the neutral band */
    cfx_t_conformance(CFX_JET, &o);
    edj_t_zero_and_alias(CFX_JET, 0);
    edj_t_curve(&cfg);
    edj_t_clicks(&cfg);
    edj_t_independence_mono(&cfg);
    edj_t_extremes(&cfg, 8.0f);
    edj_t_hostile_neutral(&cfg);
    test_sweep();
    test_targets();
    test_normalisation();
    test_stereo_phase();
    test_smoothing_and_reset();
    test_ringing();
    test_level();
    test_reset_phase();
    test_stability();
    test_smoother_times_more();
    test_first_sample_phase();
    test_wet_compensation_applied();
    test_lowpass_corner_at_rate();
    test_send_clamp();
    test_renders();
    {
        struct cfx_t_ev w[4] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 1.0f}, {0, CFX_P_FEEDBACK, 1.0f}, {0, CFX_P_LEVEL, 1.0f}};
        edj_cpu(CFX_JET, w, 4u, "jet worst case (colour max, fastest sweep)", 10.0);
    }
    return cfx_t_done("test_cfx_jet");
}
