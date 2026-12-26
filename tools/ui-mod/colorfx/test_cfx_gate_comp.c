#define _POSIX_C_SOURCE 200809L
/* Gate Comp tests: the conformance suite, then the effect's own checks with numbers: neutral transparency, control curves,
 * compressor and gate static curves measured with sine probes, hysteresis and hold, attack / release against the design,
 * stereo link, clicks, extremes, mono, reset, rates, level safety, CPU, and (CFX_LISTEN_DIR set) the 48 kHz listening renders.
 * Host-side: libm, stdio and big static buffers are fine here. */
#include <time.h>

#include "cfx_test.h"
#include "harness/cfx_music.h"
#include "harness/cfx_wav.h"

#define GN 400000u
/* Idle-phase transient peak ceilings: ratio of the output peak to the dry peak, measured once on this build at 48 kHz (kick train 0.958,
 * square 60 Hz 1.663, saw 55 Hz 1.397, music 1.117, impulses 0.676, hand-over window square 1.517 / saw 1.325) plus about 2 to 3 %. */
/* time from the return to code 128 to the last sample that differs from the dry input: measured 63.6 ms (params/gate_comp.md) */
#define GC_RETURN_MIN_MS 55.0
#define GC_RETURN_MAX_MS 72.0
#define KR_KICK 0.99
#define KR_SQ 1.70
#define KR_SAW 1.43
#define KR_MUS 1.15
#define KR_IMP 0.70
#define KR_HAND_SQ 1.55
#define KR_HAND_SAW 1.36
static float in_[2][GN], out_[2][GN], ref_[2][GN], alt_[2][GN], mus_[2][GN];
static float gtr[4][GN], btr[GN];
static unsigned trace_band = 1u;

#define RENDER_GAIN 0.7079f /* every listening file is written 3 dB down so the engaged peaks (up to the 1.5 ceiling) cannot clip a 16-bit file */
static double db_of(double x) { return 20.0 * log10(x + 1.0e-30); }
static double rms_of(const float *x, unsigned n) {
    double s = 0.0;
    for (unsigned i = 0; i < n; ++i) s += (double)x[i] * (double)x[i];
    return n ? sqrt(s / (double)n) : 0.0;
}
static struct cfx_gate_comp *gc_of(struct cfx_processor *p) { return (struct cfx_gate_comp *)p; }

static struct cfx_processor *gc_new(unsigned slot, unsigned rate, unsigned ch, int colour, int param, int link) {
    struct cfx_processor *p = cfx_t_make(CFX_GATE_COMP, slot, rate, ch);
    if (!p) return NULL;
    cfx_set_parameter(p, CFX_P_COLOR, cfx_ctl8_norm(colour));
    cfx_set_parameter(p, CFX_P_PARAM, cfx_ctl8_norm(param));
    cfx_set_parameter(p, CFX_P_X0, link ? 1.0f : 0.0f);
    return p;
}
/* Runs n frames. trace: one frame per call, recording the band gains (gtr) and the band-sample of trace_band (btr) of channel 0. */
static void gc_run(struct cfx_processor *p, const float *l, const float *r, float *ol, float *orr, unsigned n, unsigned block, int trace) {
    struct cfx_gate_comp *g = gc_of(p);
    unsigned done = 0;
    while (done < n) {
        unsigned k = trace ? 1u : (n - done < block ? n - done : block);
        const float *ip[2] = {l + done, r ? r + done : NULL};
        float *op[2] = {ol + done, orr ? orr + done : NULL};
        cfx_process(p, ip, op, k);
        if (trace) {
            for (unsigned b = 0; b < 4u; ++b) gtr[b][done] = g->c.st[0][b].gain;
            btr[done] = g->c.band[0][trace_band];
        }
        done += k;
    }
}
static void gc_music(unsigned rate, unsigned seconds) {
    unsigned n = rate * seconds;
    if (n > GN) n = GN;
    CFX_T_CHECK(cfx_music_render(mus_[0], mus_[1], n, rate, 1u) == 0, "music render failed");
}
/* A sine (L = R), phase carried over; returns the output gain in dB over the last m samples. */
static double sine_gain_db(struct cfx_processor *p, double freq, double level_db, unsigned n, unsigned m, double *ph) {
    double amp = pow(10.0, level_db / 20.0), w = 6.283185307179586 * freq / (double)p->rate;
    for (unsigned i = 0; i < n; ++i) {
        in_[0][i] = in_[1][i] = (float)(amp * sin(*ph));
        *ph += w;
        if (*ph > 6.283185307179586) *ph -= 6.283185307179586;
    }
    gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 480u, 0);
    return db_of(rms_of(out_[0] + (n - m), m) / rms_of(in_[0] + (n - m), m));
}
static const char *const band_name[4] = {"low", "low-mid", "high-mid", "high"};
static const double band_freq[4] = {100.0, 400.0, 2500.0, 9000.0};

/* ---------------------------------------------------------------- neutral */
static void test_neutral(void) {
    const unsigned rate = 48000u, n = 2u * rate;
    gc_music(rate, 2u);
    static const int codes[2] = {127, 128};
    static const int params[4] = {0, 64, 128, 255};
    for (unsigned c = 0; c < 2u; ++c)
        for (unsigned pi = 0; pi < 4u; ++pi)
            for (unsigned lk = 0; lk < 2u; ++lk) {
                struct cfx_processor *p = gc_new(0, rate, 2u, codes[c], params[pi], (int)lk);
                gc_run(p, mus_[0], mus_[1], out_[0], out_[1], n, 225u, 0);
                float d = cfx_t_maxdiff(out_[0], mus_[0], n);
                float d1 = cfx_t_maxdiff(out_[1], mus_[1], n);
                CFX_T_CHECK(d == 0.0f && d1 == 0.0f, "neutral code %d param %d link %u: not bit exact (%.3g, %.3g)", codes[c], params[pi], lk, (double)d, (double)d1);
            }
    {
        struct cfx_processor *p = gc_new(0, rate, 1u, 128, 128, 1);
        gc_run(p, mus_[0], NULL, out_[0], NULL, n, 225u, 0);
        CFX_T_CHECK(cfx_t_maxdiff(out_[0], mus_[0], n) == 0.0f, "neutral mono: not bit exact");
    }
    /* from engaged back to the centre: bit exact again once the dynamics are idle; how long it takes */
    gc_music(rate, 8u);
    static const int starts[4] = {255, 190, 0, 60};
    for (unsigned s = 0; s < 4u; ++s) {
        struct cfx_processor *p = gc_new(0, rate, 2u, starts[s], 128, 1);
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, cfx_ctl8_norm(starts[s])}, {(uint64_t)(2u * rate), CFX_P_COLOR, 0.5f}};
        const float *ip[2] = {mus_[0], mus_[1]};
        float *op[2] = {out_[0], out_[1]};
        cfx_t_render(p, ip, op, 8u * rate, 480u, ev, 2u, 0, 0);
        unsigned last_bad = 0;
        for (unsigned i = 2u * rate; i < 8u * rate; ++i)
            if (out_[0][i] != mus_[0][i] || out_[1][i] != mus_[1][i]) last_bad = i;
        double settle = (double)(last_bad - 2u * rate) / (double)rate;
        printf("neutral: back to the centre from code %3d, bit exact again after %.3f s\n", starts[s], settle);
        CFX_T_CHECK(settle < 1.5, "neutral: still not dry %.2f s after returning from code %d", settle, starts[s]);
        CFX_T_CHECK(last_bad < 8u * rate - rate, "neutral: never settles from code %d", starts[s]);
    }
}

/* Codes next to the centre: the dynamics are idle (gains exactly 1 on the compressor side), the band sum keeps the level. */
static void test_idle(void) {
    const unsigned rate = 48000u, n = 8u * rate;
    gc_music(rate, 8u);
    static const int codes[4] = {126, 129, 124, 131};
    for (unsigned c = 0; c < 4u; ++c) {
        struct cfx_processor *p = gc_new(0, rate, 2u, codes[c], 128, 1);
        gc_run(p, mus_[0], mus_[1], out_[0], out_[1], n, 1u, 1);
        float gmin = 1.0f, gmax = 1.0f;
        for (unsigned b = 0; b < 4u; ++b)
            for (unsigned i = 0; i < n; ++i) {
                if (gtr[b][i] < gmin) gmin = gtr[b][i];
                if (gtr[b][i] > gmax) gmax = gtr[b][i];
            }
        double dl = db_of(rms_of(out_[0], n) / rms_of(mus_[0], n));
        printf("idle: code %3d: band gains %.6f .. %.6f, output level %+.4f dB re dry\n", codes[c], (double)gmin, (double)gmax, dl);
        if (codes[c] > 128) CFX_T_CHECK(gmin == 1.0f && gmax == 1.0f, "idle code %d: gains not exactly 1 (%.6f .. %.6f)", codes[c], (double)gmin, (double)gmax);
        else CFX_T_CHECK(gmin > 0.9f && gmax == 1.0f, "idle code %d: gate gain %.5f", codes[c], (double)gmin);
        CFX_T_CHECK(fabs(dl) < 0.1, "idle code %d: the band sum changes the level by %.4f dB", codes[c], dl);
    }
}

/* ---------------------------------------------------------------- control curves */
static void test_curves(void) {
    const unsigned rate = 48000u;
    static const int comp[7] = {128, 130, 140, 160, 190, 220, 255};
    static const int gate[7] = {127, 125, 115, 95, 65, 35, 0};
    float prev_t[4] = {1e9f, 1e9f, 1e9f, 1e9f}, prev_m[4] = {-1, -1, -1, -1}, prev_mk[4] = {-1, -1, -1, -1};
    float prev_tg[4] = {-1e9f, -1e9f, -1e9f, -1e9f}, prev_rg[4] = {1, 1, 1, 1};
    for (unsigned c = 0; c < 7u; ++c) {
        struct cfx_processor *p = gc_new(0, rate, 2u, comp[c], 128, 1);
        gc_run(p, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
        struct cfx_gate_comp *g = gc_of(p);
        printf("curve compressor code %3d:", comp[c]);
        for (unsigned k = 0; k < 4u; ++k) {
            float tc = g->c.ctl[k].tc.y, m = g->c.ctl[k].mc.y, mk = cfx_gc_makeup(k, tc, m);
            printf("  [%s] T %+6.1f dB, ratio %4.2f:1, makeup %4.1f dB", band_name[k], (double)tc, (double)(1.0f / (1.0f - m)), (double)mk);
            CFX_T_CHECK(tc <= prev_t[k] + 1.0e-4f, "compressor threshold rises with the control (band %u code %d)", k, comp[c]);
            CFX_T_CHECK(m >= prev_m[k] - 1.0e-6f, "compressor slope falls with the control (band %u code %d)", k, comp[c]);
            CFX_T_CHECK(mk >= prev_mk[k] - 1.0e-6f && mk <= CFX_GC_MAKEUP_MAX_DB + 0.0001f, "compressor makeup %.2f dB (band %u code %d)", (double)mk, k, comp[c]);
            prev_t[k] = tc; prev_m[k] = m; prev_mk[k] = mk;
        }
        printf("\n");
        p = gc_new(0, rate, 2u, gate[c], 128, 1);
        gc_run(p, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
        g = gc_of(p);
        printf("curve gate       code %3d:", gate[c]);
        for (unsigned k = 0; k < 4u; ++k) {
            float tg = g->c.ctl[k].tg.y, rg = g->c.ctl[k].rg.y;
            printf("  [%s] T %+6.1f dB, range %6.1f dB", band_name[k], (double)tg, (double)rg);
            CFX_T_CHECK(tg >= prev_tg[k] - 1.0e-4f, "gate threshold falls with the control (band %u code %d)", k, gate[c]);
            CFX_T_CHECK(rg <= prev_rg[k] + 1.0e-5f, "gate range rises with the control (band %u code %d)", k, gate[c]);
            prev_tg[k] = tg; prev_rg[k] = rg;
        }
        printf("\n");
    }
    /* the sides are exclusive: the compressor side has no gate (range 0 dB), the gate side no compressor (slope 0) */
    struct cfx_processor *p = gc_new(0, rate, 2u, 230, 128, 1);
    gc_run(p, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
    for (unsigned k = 0; k < 4u; ++k) CFX_T_CHECK(gc_of(p)->c.ctl[k].rg.y == 0.0f, "compressor side: gate range %.3f dB", (double)gc_of(p)->c.ctl[k].rg.y);
    p = gc_new(0, rate, 2u, 25, 128, 1);
    gc_run(p, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
    for (unsigned k = 0; k < 4u; ++k)
        CFX_T_CHECK(gc_of(p)->c.ctl[k].mc.y == 0.0f, "gate side: compressor slope %.3f", (double)gc_of(p)->c.ctl[k].mc.y);
}

/* ---------------------------------------------------------------- compressor static curve */
/* Gain in dB of the band for a detector reading L (peak-equivalent dB) from the controls in force. */
static double comp_expected_db(struct cfx_gate_comp *g, unsigned band, double L) {
    double t = (double)g->c.ctl[band].tc.y, m = (double)g->c.ctl[band].mc.y, mk = (double)cfx_gc_makeup(band, g->c.ctl[band].tc.y, g->c.ctl[band].mc.y), over = L - t, h = 4.0, gr;
    if (over <= -h) gr = 0.0;
    else if (over >= h) gr = m * over;
    else gr = m * (over + h) * (over + h) / 16.0;
    return mk - gr;
}
/* A steady sine on both channels for n samples (state carried over); the band gain (dB) and the detector reading (dB) of band b at the end.
 * The band gain is what the design defines: the output of a single tone also holds the leakage of the neighbouring bands (crossover
 * slopes), which carry their own gains. */
static void sine_band(struct cfx_processor *p, unsigned b, double freq, double level_db, unsigned n, double *ph, double *gain_db, double *read_db) {
    double amp = pow(10.0, level_db / 20.0), w = 6.283185307179586 * freq / (double)p->rate;
    for (unsigned i = 0; i < n; ++i) {
        in_[0][i] = in_[1][i] = (float)(amp * sin(*ph));
        *ph += w;
        if (*ph > 6.283185307179586) *ph -= 6.283185307179586;
    }
    gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 480u, 0);
    *gain_db = db_of((double)gc_of(p)->c.st[0][b].gain);
    *read_db = (double)cfx_dy_pow_to_db(gc_of(p)->c.st[0][b].ec);
}
static void test_comp_static(void) {
    const unsigned rate = 48000u;
    static const int codes[3] = {170, 210, 255};
    for (unsigned c = 0; c < 3u; ++c)
        for (unsigned b = 0; b < 4u; ++b) {
            struct cfx_processor *p = gc_new(0, rate, 2u, codes[c], 128, 1);
            memset(in_[0], 0, 16u * sizeof(float));
            memset(in_[1], 0, 16u * sizeof(float));
            gc_run(p, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
            double ph = 0.0, worst = 0.0, bias_lo = 99.0, bias_hi = -99.0, g_hi = 0.0, g_lo = 0.0, l_hi = 0.0, l_lo = 0.0, r_lo = 0.0;
            printf("comp static code %3d %-8s %5.0f Hz (T %+.1f, ratio %.2f, makeup %.1f dB), band gain by input level:", codes[c], band_name[b], band_freq[b], (double)gc_of(p)->c.ctl[b].tc.t,
                   1.0 / (1.0 - (double)gc_of(p)->c.ctl[b].mc.t), (double)cfx_gc_makeup(b, gc_of(p)->c.ctl[b].tc.t, gc_of(p)->c.ctl[b].mc.t));
            for (int lev = -66; lev <= 0; lev += 6) {
                double gdb, rd;
                sine_band(p, b, band_freq[b], (double)lev, rate + rate / 2u, &ph, &gdb, &rd);
                double want = comp_expected_db(gc_of(p), b, rd), d = gdb - want;
                printf(" %d:%+.1f", lev, gdb);
                if (fabs(d) > worst) worst = fabs(d);
                if (lev >= -48) {
                    if (rd - (double)lev < bias_lo) bias_lo = rd - (double)lev;
                    if (rd - (double)lev > bias_hi) bias_hi = rd - (double)lev;
                }
                if (lev == -18) { g_lo = gdb; l_lo = (double)lev; r_lo = rd; }
                if (lev == -6) { g_hi = gdb; l_hi = (double)lev; }
            }
            printf("\n    worst deviation of the gain from the curve at the detector reading: %.3f dB; detector reads the tone %+.2f .. %+.2f dB above its level\n", worst, bias_lo, bias_hi);
            CFX_T_CHECK(worst < 0.1, "comp static code %d %s: gain %.3f dB away from the soft-knee curve", codes[c], band_name[b], worst);
            CFX_T_CHECK(bias_lo > -0.5 && bias_hi < 3.3, "comp static code %d %s: detector reads %+.2f .. %+.2f dB re the tone", codes[c], band_name[b], bias_lo, bias_hi);
            /* above the knee the output slope is 1 / ratio */
            double T = (double)gc_of(p)->c.ctl[b].tc.y, m = (double)gc_of(p)->c.ctl[b].mc.y;
            if (T + 4.5 < r_lo) {
                double slope = 1.0 + (g_hi - g_lo) / (l_hi - l_lo);
                CFX_T_CHECK(fabs(slope - (1.0 - m)) < 0.03, "comp static code %d %s: output slope %.3f, design %.3f", codes[c], band_name[b], slope, 1.0 - m);
            }
        }
    /* the same curve at other rates: 400 Hz at -20 dB, the band gain agrees within 0.3 dB */
    static const unsigned rates[3] = {44100u, 48000u, 96000u};
    double gref = 0.0;
    for (unsigned r = 0; r < 3u; ++r) {
        struct cfx_processor *p = gc_new(0, rates[r], 2u, 230, 128, 1);
        double ph = 0.0, g, rd;
        sine_band(p, 1u, 400.0, -20.0, rates[r] * 2u, &ph, &g, &rd);
        printf("comp static at %6u Hz: band gain at -20 dB / 400 Hz %+.3f dB (detector reads %+.2f dB)\n", rates[r], g, rd - -20.0);
        if (r == 0u) gref = g;
        else CFX_T_CHECK(fabs(g - gref) < 0.3, "comp static: %u Hz band gain %.3f vs %.3f at 44.1 kHz", rates[r], g, gref);
    }
}

/* ---------------------------------------------------------------- gate static curve, hysteresis, hold */
static void test_gate_static(void) {
    const unsigned rate = 48000u;
    for (unsigned b = 0; b < 4u; ++b) {
        struct cfx_processor *p = gc_new(0, rate, 2u, 20, 128, 1);
        struct cfx_gate_comp *g = gc_of(p);
        double ph = 0.0, closed_gain = 0.0;
        double meas = sine_gain_db(p, band_freq[b], -10.0, rate / 2u, rate / 10u, &ph);
        CFX_T_CHECK(fabs(meas) < 0.5, "gate static %s: open gain %.2f dB at -10 dB", band_name[b], meas);
        double thr = (double)g->c.ctl[b].tg.y, range = (double)g->c.ctl[b].rg.y;
        double a_close = 99.0, a_open = -99.0;
        for (int lev = -10; lev >= -90; lev -= 2) {
            meas = sine_gain_db(p, band_freq[b], (double)lev, rate * 3u / 5u, rate / 10u, &ph);
            if (meas < range * 0.5 - 0.5 && a_close > 98.0) a_close = (double)(lev + 2); /* the last level that held it open */
        }
        closed_gain = meas;
        for (int lev = -90; lev <= -10; lev += 2) {
            meas = sine_gain_db(p, band_freq[b], (double)lev, rate * 3u / 5u, rate / 10u, &ph);
            if (meas > range * 0.5 + 0.5 && a_open < -98.0) a_open = (double)lev;
        }
        printf("gate static %-8s: design open threshold %+.1f dB, closed gain %+.1f dB; measured: closes below %+.0f dB, reopens at %+.0f dB (hysteresis %.0f dB), closed gain %+.1f dB\n",
               band_name[b], thr, range, a_close, a_open, a_open - a_close, closed_gain);
        CFX_T_CHECK(fabs(closed_gain - range) < 1.0, "gate static %s: closed gain %.2f dB, design %.2f dB", band_name[b], closed_gain, range);
        CFX_T_CHECK(fabs(a_open - thr) < 3.5, "gate static %s: reopens at %.0f dB, design threshold %.1f dB", band_name[b], a_open, thr);
        CFX_T_CHECK(a_open - a_close >= 2.0 && a_open - a_close <= 7.0, "gate static %s: hysteresis %.1f dB (design 4)", band_name[b], a_open - a_close);
    }
    /* steady tones around the threshold do not chatter: count state changes of the band-1 gate */
    for (int off = -3; off <= 3; ++off) {
        struct cfx_processor *p = gc_new(0, rate, 2u, 40, 128, 1);
        struct cfx_gate_comp *g = gc_of(p);
        double ph = 0.0;
        (void)sine_gain_db(p, 400.0, -10.0, rate / 4u, rate / 10u, &ph);
        double thr = (double)g->c.ctl[1].tg.y;
        double amp = pow(10.0, (thr + (double)off) / 20.0), w = 6.283185307179586 * 400.0 / (double)rate;
        unsigned flips = 0, prev = g->c.st[0][1].gate.open;
        for (unsigned i = 0; i < 2u * rate; ++i) {
            in_[0][0] = in_[1][0] = (float)(amp * sin(ph));
            ph += w;
            const float *ip[2] = {in_[0], in_[1]};
            float *op[2] = {out_[0], out_[1]};
            cfx_process(p, ip, op, 1u);
            if (g->c.st[0][1].gate.open != prev) { ++flips; prev = g->c.st[0][1].gate.open; }
        }
        CFX_T_CHECK(flips <= 2u, "gate chatter: %u state changes with a steady tone at threshold %+d dB", flips, off);
        if (off == 0) printf("gate chatter: steady 400 Hz at the threshold: %u state changes in 2 s\n", flips);
    }
}

/* ---------------------------------------------------------------- times against the design */
static double tau_of_coef(float a, unsigned rate) { return -1.0 / ((double)rate * log(1.0 - (double)a)); }
static void test_times(void) {
    static const unsigned rates[3] = {44100u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r) {
        unsigned rate = rates[r];
        struct cfx_processor *p = gc_new(0, rate, 2u, 255, 128, 1);
        gc_run(p, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
        struct cfx_gate_comp *g = gc_of(p);
        double tf = (double)g->c.tf;
        for (unsigned k = 0; k < 4u; ++k) {
            double ta = tau_of_coef(g->c.ctl[k].c_att, rate), tr = tau_of_coef(g->c.ctl[k].c_rel, rate), to = tau_of_coef(g->c.ctl[k].g_open, rate), tc = tau_of_coef(g->c.ctl[k].g_close, rate);
            CFX_T_CHECK(fabs(ta / ((double)cfx_gc_c_att_s[k] * tf) - 1.0) < 0.01, "comp attack %.5f s, design %.5f (band %u, %u Hz)", ta, (double)cfx_gc_c_att_s[k] * tf, k, rate);
            CFX_T_CHECK(fabs(tr / ((double)cfx_gc_c_rel_s[k] * tf) - 1.0) < 0.01, "comp release %.5f s, design %.5f (band %u, %u Hz)", tr, (double)cfx_gc_c_rel_s[k] * tf, k, rate);
            CFX_T_CHECK(fabs(to / ((double)cfx_gc_g_open_s[k] * tf) - 1.0) < 0.01, "gate opening %.6f s, design %.6f (band %u, %u Hz)", to, (double)cfx_gc_g_open_s[k] * tf, k, rate);
            CFX_T_CHECK(fabs(tc / ((double)cfx_gc_g_close_s[k] * tf) - 1.0) < 0.01, "gate closing %.5f s, design %.5f (band %u, %u Hz)", tc, (double)cfx_gc_g_close_s[k] * tf, k, rate);
            double hold = (double)g->c.ctl[k].hold_n / (double)rate;
            CFX_T_CHECK(fabs(hold - (double)cfx_gc_g_hold_s[k] * tf) < 2.0 / (double)rate, "gate hold %.5f s, design %.5f", hold, (double)cfx_gc_g_hold_s[k] * tf);
        }
    }
    /* the speed control: 0.25x .. 4x */
    {
        struct cfx_processor *p0 = gc_new(0, 48000u, 2u, 255, 0, 1), *p1 = gc_new(1, 48000u, 2u, 255, 255, 1);
        gc_run(p0, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
        gc_run(p1, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
        double t0 = tau_of_coef(gc_of(p0)->c.ctl[1].c_rel, 48000u), t1 = tau_of_coef(gc_of(p1)->c.ctl[1].c_rel, 48000u);
        printf("speed: compressor release of the low-mid band %.1f ms at PARAM 0, %.1f ms at PARAM 255 (design %.0f / %.0f ms)\n", t0 * 1e3, t1 * 1e3,
               (double)cfx_gc_c_rel_s[1] * 250.0, (double)cfx_gc_c_rel_s[1] * 4000.0);
        CFX_T_CHECK(fabs(t0 / ((double)cfx_gc_c_rel_s[1] * 0.25) - 1.0) < 0.02 && fabs(t1 / ((double)cfx_gc_c_rel_s[1] * 4.0) - 1.0) < 0.02, "speed range not 0.25x .. 4x");
    }
    /* compressor trace against a double-precision simulation of the design: a 400 Hz tone, -50 dB, up to -10 dB and down again */
    {
        const unsigned rate = 48000u, n = rate * 2u;
        struct cfx_processor *p = gc_new(0, rate, 2u, 255, 128, 1);
        double ph = 0.0, w = 6.283185307179586 * 400.0 / (double)rate;
        for (unsigned i = 0; i < n; ++i) {
            double lev = (i >= rate / 4u && i < rate * 5u / 4u) ? -4.0 : -50.0;
            in_[0][i] = in_[1][i] = (float)(pow(10.0, lev / 20.0) * sin(ph));
            ph += w;
        }
        trace_band = 1u;
        gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 1u, 1);
        struct cfx_gate_comp *g = gc_of(p);
        double T = (double)g->c.ctl[1].tc.y, m = (double)g->c.ctl[1].mc.y, mk = (double)cfx_gc_makeup(1u, g->c.ctl[1].tc.y, g->c.ctl[1].mc.y);
        double a_att = (double)g->c.ctl[1].c_att, a_rel = (double)g->c.ctl[1].c_rel, e = 0.0, worst = 0.0, gmin = 0.0, t_min = 0.0;
        for (unsigned i = 0; i < n; ++i) {
            double x2 = (double)btr[i] * (double)btr[i];
            e += (x2 - e) * (x2 > e ? a_att : a_rel);
            double L = 10.0 * log10(2.0 * e + 1.0e-30), over = L - T, gr;
            if (over <= -4.0) gr = 0.0;
            else if (over >= 4.0) gr = m * over;
            else gr = m * (over + 4.0) * (over + 4.0) / 16.0;
            double want = mk - gr, got = db_of((double)gtr[1][i]);
            if (i > 2000u && fabs(got - want) > worst) worst = fabs(got - want);
            if (got < gmin) { gmin = got; t_min = (double)i / (double)rate; }
        }
        printf("compressor trace (attack/release): deepest gain %.2f dB at %.3f s; worst deviation from the simulated design %.4f dB\n", gmin, t_min, worst);
        CFX_T_CHECK(worst < 0.05, "compressor trace deviates %.4f dB from the simulated design", worst);
        CFX_T_CHECK(gmin < -2.0, "compressor trace: deepest gain only %.2f dB", gmin);
        /* time for the gain to cover 90 % of its way from the quiet-level makeup to the final value after the step */
        double g0 = db_of((double)gtr[1][rate / 4u - 1u]), gfin = db_of((double)gtr[1][rate * 5u / 4u - 100u]), t90 = -1.0;
        for (unsigned i = rate / 4u; i < rate * 5u / 4u; ++i)
            if (db_of((double)gtr[1][i]) <= g0 + 0.9 * (gfin - g0)) { t90 = (double)(i - rate / 4u) / (double)rate; break; }
        printf("compressor attack: gain goes from %+.2f dB to %+.2f dB, 90 %% of the way after %.2f ms (attack constant %.1f ms)\n", g0, gfin, t90 * 1e3, (double)cfx_gc_c_att_s[1] * 1e3);
        CFX_T_CHECK(t90 > 0.0 && t90 < 0.03, "compressor attack too slow: %.2f ms", t90 * 1e3);
    }
    /* gate: hold, closing constant, opening */
    {
        const unsigned rate = 48000u, n = rate * 2u;
        struct cfx_processor *p = gc_new(0, rate, 2u, 10, 128, 1);
        double ph = 0.0, w = 6.283185307179586 * 400.0 / (double)rate;
        const unsigned t_off = rate / 2u, t_on = rate * 3u / 2u;
        for (unsigned i = 0; i < n; ++i) {
            double lev = (i < t_off || i >= t_on) ? -6.0 : -90.0;
            in_[0][i] = in_[1][i] = (float)(pow(10.0, lev / 20.0) * sin(ph));
            ph += w;
        }
        trace_band = 1u;
        gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 1u, 1);
        struct cfx_gate_comp *g = gc_of(p);
        double range = (double)g->c.ctl[1].range_lin, hold = (double)g->c.ctl[1].hold_n / (double)rate;
        unsigned t_start = 0, t_63 = 0, t_open63 = 0;
        for (unsigned i = t_off; i < t_on; ++i) {
            if (!t_start && gtr[1][i] < 0.9999f) t_start = i;
            if (!t_63 && gtr[1][i] <= (float)(range + (1.0 - range) * 0.36788)) t_63 = i;
        }
        for (unsigned i = t_on; i < n; ++i)
            if (!t_open63 && gtr[1][i] >= (float)(range + (1.0 - range) * 0.63212)) t_open63 = i;
        double delay = (double)(t_start - t_off) / (double)rate, tclose = (double)(t_63 - t_start) / (double)rate, topen = (double)(t_open63 - t_on) / (double)rate;
        double want_close = (double)cfx_gc_g_close_s[1] * (double)g->c.tf, want_open = (double)cfx_gc_g_open_s[1] * (double)g->c.tf;
        printf("gate timing (low-mid band): level drop to first gain change %.1f ms (hold %.1f ms + detector), closing constant %.1f ms (design %.1f), opening to 63 %% in %.2f ms (design %.2f + detector)\n",
               delay * 1e3, hold * 1e3, tclose * 1e3, want_close * 1e3, topen * 1e3, want_open * 1e3);
        CFX_T_CHECK(delay >= hold - 0.001 && delay <= hold + 0.05, "gate: gain starts to fall %.1f ms after the level drop, hold is %.1f ms", delay * 1e3, hold * 1e3);
        CFX_T_CHECK(fabs(tclose / want_close - 1.0) < 0.06, "gate: closing time constant %.2f ms, design %.2f ms", tclose * 1e3, want_close * 1e3);
        CFX_T_CHECK(topen > 0.0 && topen < want_open + 0.002, "gate: opening to 63 %% took %.2f ms", topen * 1e3);
        /* fixed fixtures from params/gate_comp.md (low-mid band at speed 1.005x: hold 20 ms, closing 28 ms, opening 0.8 ms; measured 46.1 ms, 28.1 ms, 1.31 ms) */
        CFX_T_CHECK(delay > 0.040 && delay < 0.052, "gate fixture: gain starts to fall %.1f ms after the level drop, expected 40 .. 52 ms (hold 20 ms)", delay * 1e3);
        CFX_T_CHECK(tclose > 0.0262 && tclose < 0.0302, "gate fixture: closing constant %.2f ms, expected 28 ms +-7 %%", tclose * 1e3);
        CFX_T_CHECK(topen > 0.0008 && topen < 0.0021, "gate fixture: opening to 63 %% took %.2f ms, expected 0.8 .. 2.1 ms", topen * 1e3);
    }
}

/* ---------------------------------------------------------------- stereo link */
static void test_stereo(void) {
    const unsigned rate = 48000u, n = 4u * rate;
    gc_music(rate, 8u);
    for (unsigned i = 0; i < n; ++i) {
        in_[0][i] = mus_[0][i];
        in_[1][i] = 0.4f * mus_[0][i];
    }
    static const int codes[2] = {255, 0};
    for (unsigned c = 0; c < 2u; ++c)
        for (unsigned lk = 0; lk < 2u; ++lk) {
            struct cfx_processor *p = gc_new(0, rate, 2u, codes[c], 128, (int)lk);
            gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 225u, 0);
            double worst = 0.0;
            for (unsigned i = 0; i < n; ++i)
                if (fabsf(out_[0][i]) > 0.05f && fabsf(out_[0][i]) < 0.7f && fabsf(out_[1][i]) < 0.7f) {
                    double d = fabs((double)out_[1][i] / (double)out_[0][i] - 0.4);
                    if (d > worst) worst = d;
                }
            printf("stereo: code %3d %s: a source panned to the left (R = 0.4 L): channel ratio wanders by %.5f\n", codes[c], lk ? "linked  " : "unlinked", worst);
            if (lk) CFX_T_CHECK(worst < 2.0e-3, "stereo link: image wanders by %.5f", worst);
            else CFX_T_CHECK(worst > 0.01, "unlinked: channels did not act independently (%.5f)", worst);
        }
    /* an impulse or a tone on one channel does not leak to the other, linked or not */
    for (unsigned lk = 0; lk < 2u; ++lk)
        for (unsigned c = 0; c < 2u; ++c) {
            struct cfx_processor *p = gc_new(0, rate, 2u, codes[c], 128, (int)lk);
            for (unsigned i = 0; i < rate; ++i) {
                in_[0][i] = 0.8f * (float)sin(6.283185307179586 * 300.0 * (double)i / (double)rate);
                in_[1][i] = 0.0f;
            }
            gc_run(p, in_[0], in_[1], out_[0], out_[1], rate, 225u, 0);
            CFX_T_CHECK(cfx_t_maxabs(out_[1], rate) == 0.0f, "stereo: left tone leaks into a silent right channel (code %d link %u): %.3g", codes[c], lk, (double)cfx_t_maxabs(out_[1], rate));
        }
    /* unlinked: the right channel does not depend on the left; linked: it is pulled down by a loud left */
    for (unsigned lk = 0; lk < 2u; ++lk) {
        for (unsigned i = 0; i < n; ++i) {
            in_[0][i] = 0.9f * mus_[0][i];
            in_[1][i] = 0.1f * mus_[1][i];
            ref_[0][i] = 0.0f;
            ref_[1][i] = in_[1][i];
        }
        struct cfx_processor *p = gc_new(0, rate, 2u, 255, 128, (int)lk), *q = gc_new(1, rate, 2u, 255, 128, (int)lk);
        gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 225u, 0);
        gc_run(q, ref_[0], ref_[1], alt_[0], alt_[1], n, 225u, 0);
        float d = cfx_t_maxdiff(out_[1], alt_[1], n);
        if (!lk) CFX_T_CHECK(d == 0.0f, "unlinked: the right channel changes by %.3g when the left is loud", (double)d);
        else CFX_T_CHECK(d > 0.01f, "linked: a loud left channel does not act on the right (%.3g)", (double)d);
        printf("stereo: %s: right channel with / without a loud left differs by up to %.4f\n", lk ? "linked  " : "unlinked", (double)d);
    }
    /* mono equals the left channel of a stereo run with a silent right, at both link settings */
    for (unsigned c = 0; c < 3u; ++c) {
        static const int mc[3] = {255, 20, 128};
        for (unsigned lk = 0; lk < 2u; ++lk) {
            struct cfx_processor *p = gc_new(0, rate, 1u, mc[c], 128, (int)lk), *q = gc_new(1, rate, 2u, mc[c], 128, (int)lk);
            memset(ref_[1], 0, (size_t)n * sizeof(float));
            gc_run(p, mus_[0], NULL, out_[0], NULL, n, 225u, 0);
            gc_run(q, mus_[0], ref_[1], alt_[0], alt_[1], n, 225u, 0);
            CFX_T_CHECK(cfx_t_maxdiff(out_[0], alt_[0], n) == 0.0f, "mono differs from the left channel of a stereo run (code %d link %u)", mc[c], lk);
        }
    }
    /* switching the link on and off on the fly stays finite and bounded */
    {
        struct cfx_processor *p = gc_new(0, rate, 2u, 230, 128, 1);
        struct cfx_t_ev ev[6];
        for (unsigned k = 0; k < 6u; ++k) ev[k] = (struct cfx_t_ev){(uint64_t)(k + 1u) * n / 7u, CFX_P_X0, (k & 1u) ? 1.0f : 0.0f};
        const float *ip[2] = {mus_[0], mus_[1]};
        float *op[2] = {out_[0], out_[1]};
        cfx_t_render(p, ip, op, n, 300u, ev, 6u, 0, 0);
        CFX_T_CHECK(cfx_t_stat_of(out_[0], n).nonfinite == 0u && cfx_t_maxabs(out_[0], n) < 1.51f, "link switching: output not finite or bounded");
        CFX_T_CHECK(cfx_t_maxstep(out_[0], n) < 1.6f * cfx_t_maxstep(mus_[0], n) + 0.2f, "link switching: a click of %.3f (dry %.3f)", (double)cfx_t_maxstep(out_[0], n),
                    (double)cfx_t_maxstep(mus_[0], n));
    }
}

/* ---------------------------------------------------------------- clicks */
static float window_step(const float *x, unsigned a, unsigned b) { return cfx_t_maxstep(x + a, b - a); }
static void test_clicks(void) {
    const unsigned rate = 48000u, n = 8u * rate;
    gc_music(rate, 8u);
    const float *ip[2] = {mus_[0], mus_[1]};
    float dry = cfx_t_maxstep(mus_[0], n);
    /* static renders at the extremes and the centre */
    float stat_max = dry;
    static const int sc[4] = {0, 80, 190, 255};
    for (unsigned s = 0; s < 4u; ++s) {
        struct cfx_processor *p = gc_new(0, rate, 2u, sc[s], 128, 1);
        gc_run(p, mus_[0], mus_[1], out_[0], out_[1], n, 480u, 0);
        float m = cfx_t_maxstep(out_[0], n);
        printf("clicks: static code %3d: largest step %.4f (dry %.4f)\n", sc[s], (double)m, (double)dry);
        if (m > stat_max) stat_max = m;
    }
    /* slow sweep through the whole range both ways, every 10 ms */
    {
        static struct cfx_t_ev ev[1000];
        unsigned k = 0;
        for (unsigned i = 0; i < 800u; ++i) {
            double ph = (double)i / 800.0;
            double v = ph < 0.5 ? 2.0 * ph : 2.0 - 2.0 * ph; /* 0 -> 1 -> 0 */
            ev[k++] = (struct cfx_t_ev){(uint64_t)i * (rate / 100u), CFX_P_COLOR, (float)v};
        }
        struct cfx_processor *p = gc_new(0, rate, 2u, 0, 128, 1);
        float *op[2] = {out_[0], out_[1]};
        cfx_t_render(p, ip, op, n, 480u, ev, k, 0, 0);
        float m = cfx_t_maxstep(out_[0], n);
        printf("clicks: full sweep both ways in 8 s: largest step %.4f (static worst %.4f)\n", (double)m, (double)stat_max);
        CFX_T_CHECK(m <= 1.25f * stat_max, "clicks: the sweep produces a step of %.4f against %.4f", (double)m, (double)stat_max);
        CFX_T_CHECK(cfx_t_stat_of(out_[0], n).nonfinite == 0u, "clicks: sweep not finite");
    }
    /* jumps across the centre and to the extremes: compare the 60 ms after each jump with the static render of the new setting */
    static const float jumps[8] = {0.5f, 0.95f, 0.05f, 0.5f, 0.05f, 0.95f, 0.5f, 0.95f};
    {
        struct cfx_t_ev ev[8];
        for (unsigned k = 0; k < 8u; ++k) ev[k] = (struct cfx_t_ev){(uint64_t)k * rate, CFX_P_COLOR, jumps[k]};
        struct cfx_processor *p = gc_new(0, rate, 2u, 128, 128, 1);
        float *op[2] = {out_[0], out_[1]};
        cfx_t_render(p, ip, op, n, 480u, ev, 8u, 0, 0);
        for (unsigned k = 1; k < 8u; ++k) {
            struct cfx_processor *q = gc_new(1, rate, 2u, cfx_ctl8(jumps[k]), 128, 1);
            struct cfx_processor *q0 = gc_new(2, rate, 2u, cfx_ctl8(jumps[k - 1u]), 128, 1);
            gc_run(q, mus_[0], mus_[1], alt_[0], alt_[1], n, 480u, 0);
            gc_run(q0, mus_[0], mus_[1], ref_[0], ref_[1], n, 480u, 0);
            unsigned a = k * rate, b = a + rate / 16u;
            float got = window_step(out_[0], a, b), want = cfx_maxf(window_step(alt_[0], a, b), window_step(ref_[0], a, b));
            printf("clicks: jump %.2f -> %.2f: largest step in 60 ms %.4f (static old %.4f / new %.4f)\n", (double)jumps[k - 1u], (double)jumps[k], (double)got,
                   (double)window_step(ref_[0], a, b), (double)window_step(alt_[0], a, b));
            CFX_T_CHECK(got <= 1.3f * want + 5.0e-3f, "clicks: jump %.2f -> %.2f gives a step of %.4f against %.4f", (double)jumps[k - 1u], (double)jumps[k], (double)got, (double)want);
        }
    }
    /* PARAM moves (the speed) do not click either */
    {
        struct cfx_t_ev ev[6];
        for (unsigned k = 0; k < 6u; ++k) ev[k] = (struct cfx_t_ev){(uint64_t)k * n / 6u, CFX_P_PARAM, (k & 1u) ? 1.0f : 0.0f};
        for (unsigned side = 0; side < 2u; ++side) {
            struct cfx_processor *p = gc_new(0, rate, 2u, side ? 20 : 230, 128, 1);
            float *op[2] = {out_[0], out_[1]};
            cfx_t_render(p, ip, op, n, 480u, ev, 6u, 0, 0);
            struct cfx_processor *q = gc_new(1, rate, 2u, side ? 20 : 230, 128, 1);
            gc_run(q, mus_[0], mus_[1], alt_[0], alt_[1], n, 480u, 0);
            float m = cfx_t_maxstep(out_[0], n), s = cfx_t_maxstep(alt_[0], n);
            printf("clicks: PARAM jumps on the %s side: largest step %.4f (PARAM centre %.4f)\n", side ? "gate" : "compressor", (double)m, (double)s);
            CFX_T_CHECK(m <= 1.3f * s + 1.0e-3f, "clicks: PARAM jumps give a step of %.4f against %.4f", (double)m, (double)s);
        }
    }
}

/* ---------------------------------------------------------------- extremes */
static void test_extremes(void) {
    const unsigned rate = 48000u, n = rate;
    static const int codes[4] = {0, 127, 200, 255};
    for (unsigned c = 0; c < 4u; ++c)
        for (unsigned lk = 0; lk < 2u; ++lk) {
            struct cfx_processor *p = gc_new(0, rate, 2u, codes[c], 255, (int)lk);
            cfx_t_gen_noise(in_[0], n, 0.5f, 31u);
            cfx_t_gen_noise(in_[1], n, 0.5f, 32u);
            const float bad[8] = {(float)NAN, (float)INFINITY, -(float)INFINITY, 1.0e30f, -1.0e30f, 3.0e38f, 0.0f, 1.0e-42f};
            for (unsigned k = 0; k < 8u; ++k) {
                in_[0][3000u + 41u * k] = bad[k];
                in_[1][9000u + 17u * k] = bad[7u - k];
            }
            gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 225u, 0);
            for (unsigned ch = 0; ch < 2u; ++ch) {
                struct cfx_t_stat s = cfx_t_stat_of(out_[ch], n);
                CFX_T_CHECK(s.nonfinite == 0u && s.denormal == 0u && s.peak <= 64.01f, "extremes code %d: %u non-finite, %u denormal, peak %.2f", codes[c], s.nonfinite, s.denormal, (double)s.peak);
            }
            /* silence afterwards: everything dies away, nothing stays poisoned */
            memset(in_[0], 0, (size_t)n * sizeof(float));
            memset(in_[1], 0, (size_t)n * sizeof(float));
            for (unsigned k = 0; k < 4u; ++k) gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 225u, 0);
            CFX_T_CHECK(cfx_t_maxabs(out_[0], n) < 1.0e-6f && cfx_t_maxabs(out_[1], n) < 1.0e-6f, "extremes code %d: output %.3g after 4 s of silence", codes[c], (double)cfx_t_maxabs(out_[0], n));
            /* huge constant input */
            for (unsigned i = 0; i < n; ++i) in_[0][i] = in_[1][i] = (i & 64u) ? 1.0e20f : -1.0e20f;
            gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 225u, 0);
            CFX_T_CHECK(cfx_t_stat_of(out_[0], n).nonfinite == 0u && cfx_t_maxabs(out_[0], n) <= 64.01f, "extremes code %d: huge square wave gives %.3g", codes[c], (double)cfx_t_maxabs(out_[0], n));
        }
    /* the all-zero input gives all-zero output, with and without engagement */
    for (unsigned c = 0; c < 4u; ++c) {
        struct cfx_processor *p = gc_new(0, rate, 2u, codes[c], 128, 1);
        memset(in_[0], 0, (size_t)n * sizeof(float));
        memset(in_[1], 0, (size_t)n * sizeof(float));
        gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 225u, 0);
        CFX_T_CHECK(cfx_t_maxabs(out_[0], n) == 0.0f && cfx_t_maxabs(out_[1], n) == 0.0f, "zero input gives non-zero output at code %d", codes[c]);
    }
}

/* ---------------------------------------------------------------- reset */
static void test_reset(void) {
    const unsigned rate = 48000u, n = rate;
    gc_music(rate, 8u);
    static const int codes[3] = {255, 20, 150};
    for (unsigned c = 0; c < 3u; ++c) {
        /* reference: a fresh instance on the first second of music */
        struct cfx_processor *f = gc_new(1, rate, 2u, codes[c], 90, 1);
        gc_run(f, mus_[0], mus_[1], ref_[0], ref_[1], n, 225u, 0);
        for (unsigned mode = 0; mode < 3u; ++mode) {
            struct cfx_processor *p = gc_new(0, rate, 2u, codes[c], 90, 1);
            if (mode == 0u) { /* during silence: some music first, then 1 s of silence, then reset */
                gc_run(p, mus_[0] + 3u * rate, mus_[1] + 3u * rate, out_[0], out_[1], n, 225u, 0);
                memset(in_[0], 0, (size_t)n * sizeof(float));
                memset(in_[1], 0, (size_t)n * sizeof(float));
                gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 225u, 0);
            } else if (mode == 1u) { /* during a tail: the music stops, reset while the envelopes are still moving */
                gc_run(p, mus_[0] + 3u * rate, mus_[1] + 3u * rate, out_[0], out_[1], n, 225u, 0);
                memset(in_[0], 0, 2000u * sizeof(float));
                memset(in_[1], 0, 2000u * sizeof(float));
                gc_run(p, in_[0], in_[1], out_[0], out_[1], 2000u, 225u, 0);
            } else { /* during active input, mid block */
                gc_run(p, mus_[0] + 3u * rate, mus_[1] + 3u * rate, out_[0], out_[1], n + 77u, 225u, 0);
            }
            cfx_reset(p);
            gc_run(p, mus_[0], mus_[1], out_[0], out_[1], n, 225u, 0);
            float d0 = cfx_t_maxdiff(out_[0], ref_[0], n), d1 = cfx_t_maxdiff(out_[1], ref_[1], n);
            CFX_T_CHECK(d0 == 0.0f && d1 == 0.0f, "reset (code %d, mode %u): output differs from a fresh instance by %.3g / %.3g", codes[c], mode, (double)d0, (double)d1);
        }
    }
    /* reset returns the gate to open and the envelopes to zero */
    struct cfx_processor *p = gc_new(0, rate, 2u, 0, 128, 1);
    gc_run(p, mus_[0], mus_[1], out_[0], out_[1], 3u * rate, 225u, 0);
    cfx_reset(p);
    struct cfx_gate_comp *g = gc_of(p);
    int clean = 1;
    for (unsigned ch = 0; ch < 2u; ++ch)
        for (unsigned k = 0; k < 4u; ++k) {
            struct cfx_gc_st *s = &g->c.st[ch][k];
            if (s->ec != 0.0f || s->eg != 0.0f || s->gain != 1.0f || s->gate.g != 1.0f || !s->gate.open || s->gate.hold) clean = 0;
        }
    CFX_T_CHECK(clean, "reset: envelopes or gate state not back to the initial state");
}

/* ---------------------------------------------------------------- rates */
static void test_rates(void) {
    static const unsigned rates[6] = {22050u, 32000u, 44100u, 48000u, 88200u, 96000u};
    for (unsigned r = 0; r < 6u; ++r) {
        unsigned rate = rates[r], n = 2u * rate;
        gc_music(rate, 2u);
        for (unsigned c = 0; c < 3u; ++c) {
            static const int codes[3] = {255, 0, 128};
            struct cfx_processor *p = gc_new(0, rate, 2u, codes[c], 128, 1);
            gc_run(p, mus_[0], mus_[1], out_[0], out_[1], n, 225u, 0);
            struct cfx_t_stat s = cfx_t_stat_of(out_[0], n);
            CFX_T_CHECK(s.nonfinite == 0u && s.denormal == 0u && s.peak <= 1.5005f, "rate %u code %d: %u non-finite, peak %.3f", rate, codes[c], s.nonfinite, (double)s.peak);
            if (codes[c] == 128) CFX_T_CHECK(cfx_t_maxdiff(out_[0], mus_[0], n) == 0.0f, "rate %u: neutral not bit exact", rate);
        }
    }
}

/* ---------------------------------------------------------------- level safety, steady tones */
static void test_safety(void) {
    const unsigned rate = 48000u, n = 14400u;
    /* quiet material then full-scale hits of every kind */
    uint32_t seed = 77u;
    for (unsigned i = 0; i < n; ++i) {
        double t = (double)i / (double)rate;
        float v;
        if (i < n / 2u) v = 0.006f * cfx_rng_f(&seed) + 0.004f * (float)sin(6.283185307179586 * 90.0 * t);
        else if (i < n * 3u / 4u) v = 0.25f * ((float)sin(6.283185307179586 * 60.0 * t) + (float)sin(6.283185307179586 * 400.0 * t) + (float)sin(6.283185307179586 * 3000.0 * t) + (float)sin(6.283185307179586 * 9000.0 * t));
        else v = cfx_rng_f(&seed);
        in_[0][i] = v;
        in_[1][i] = -v;
    }
    float worst = 0.0f;
    int wc = 0, wp = 0;
    for (unsigned pi = 0; pi < 3u; ++pi) {
        static const int params[3] = {0, 128, 255};
        for (int code = 0; code < 256; ++code) {
            struct cfx_processor *p = gc_new(0, rate, 2u, code, params[pi], 1);
            gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 225u, 0);
            float m = cfx_maxf(cfx_t_maxabs(out_[0], n), cfx_t_maxabs(out_[1], n));
            if (m > worst) { worst = m; wc = code; wp = params[pi]; }
            float lim = code >= 170 ? 1.0005f : 1.5005f; /* the firm ceiling is fully in from a colour distance of 0.3 (code 166) */
            CFX_T_CHECK(m <= lim && cfx_t_stat_of(out_[0], n).nonfinite == 0u, "level safety: code %d param %d: peak %.4f over %.2f for a full-scale input", code, params[pi], (double)m, (double)lim);
        }
    }
    printf("level safety: highest output peak %.4f (code %d, PARAM %d) for inputs up to full scale, makeup up to %.0f dB (ceiling 1.5, firm 1.0 from code 170)\n", (double)worst, wc, wp, (double)CFX_GC_MAKEUP_MAX_DB);
}

static double gain_ripple_db(unsigned band, unsigned from, unsigned n) {
    double lo = 1e9, hi = -1e9;
    for (unsigned i = from; i < n; ++i) {
        double g = db_of((double)gtr[band][i]);
        if (g < lo) lo = g;
        if (g > hi) hi = g;
    }
    return hi - lo;
}
static void test_steady(void) {
    const unsigned rate = 48000u, n = 3u * rate;
    static const double fr[4] = {440.0, 3000.0, 9000.0, 70.0};
    static const unsigned bands[4] = {1, 2, 3, 0};
    static const double limit[4] = {0.05, 0.05, 0.05, 0.8};
    for (unsigned t = 0; t < 4u; ++t) {
        for (unsigned code = 0; code < 256u; code += 5u) {
            double w = 6.283185307179586 * fr[t] / (double)rate;
            for (unsigned i = 0; i < n; ++i) in_[0][i] = in_[1][i] = (float)(0.35 * sin(w * (double)i));
            struct cfx_processor *p = gc_new(0, rate, 2u, (int)code, 128, 1);
            gc_run(p, in_[0], in_[1], out_[0], out_[1], n, 1u, 1);
            double rip = gain_ripple_db(bands[t], rate, n);
            if (code % 50u == 0u || code == 255u) printf("steady: %5.0f Hz at -9 dBFS, code %3u: band gain ripple %.4f dB\n", fr[t], code, rip);
            CFX_T_CHECK(rip < limit[t], "steady tone %.0f Hz code %u: gain ripple %.4f dB (pumping)", fr[t], code, rip);
        }
    }
}

/* ---------------------------------------------------------------- CPU */
static double now_us(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (double)ts.tv_sec * 1.0e6 + (double)ts.tv_nsec * 1.0e-3;
}
static int cmp_d(const void *a, const void *b) { double x = *(const double *)a, y = *(const double *)b; return x < y ? -1 : (x > y ? 1 : 0); }
static void bench_one(const char *label, int colour, int param, int link) {
    const unsigned rate = 48000u, block = 225u, nblocks = 600u;
    static double t[600];
    struct cfx_processor *p = gc_new(0, rate, 2u, colour, param, link);
    double best_avg = 1e30, best_p99 = 1e30, best_worst = 1e30;
    for (unsigned pass = 0; pass < 3u; ++pass) {
        cfx_reset(p);
        unsigned pos = 0;
        for (unsigned b = 0; b < 60u + nblocks; ++b) {
            if (pos + block > 8u * rate) pos = 0;
            const float *ip[2] = {mus_[0] + pos, mus_[1] + pos};
            float *op[2] = {out_[0], out_[1]};
            double t0 = now_us();
            cfx_process(p, ip, op, block);
            double t1 = now_us();
            if (b >= 60u) t[b - 60u] = t1 - t0;
            pos += block;
        }
        double sum = 0.0;
        for (unsigned b = 0; b < nblocks; ++b) sum += t[b];
        qsort(t, nblocks, sizeof t[0], cmp_d);
        double avg = sum / nblocks, p99 = t[nblocks * 99u / 100u], worst = t[nblocks - 1u];
        if (avg < best_avg) best_avg = avg;
        if (p99 < best_p99) best_p99 = p99;
        if (worst < best_worst) best_worst = worst;
    }
    const double blk = 1.0e6 * (double)block / (double)rate;
    printf("cpu %-34s: average %.1f us = %.2f %% of the %.2f ms block, p99 %.2f %%, worst %.2f %%\n", label, best_avg, 100.0 * best_avg / blk, blk / 1000.0, 100.0 * best_p99 / blk,
           100.0 * best_worst / blk);
#if !defined(__SANITIZE_ADDRESS__) && !defined(__SANITIZE_THREAD__)
    CFX_T_CHECK(best_avg < 0.10 * blk, "cpu %s: %.1f %% of the block on this host (target 10 %%)", label, 100.0 * best_avg / blk);
#endif
}
static void test_cpu(void) {
    gc_music(48000u, 8u);
    bench_one("compressor max, speed fast", 255, 0, 1);
    bench_one("compressor max, speed slow", 255, 255, 1);
    bench_one("compressor max, unlinked", 255, 128, 0);
    bench_one("gate max", 0, 128, 1);
    bench_one("gate max, unlinked", 0, 128, 0);
    bench_one("centre (bypass, splitter running)", 128, 128, 1);
}

/* ---------------------------------------------------------------- renders */
static void gappy(float *l, float *r, unsigned n, unsigned rate) {
    /* kick, saw bass, hats, chord stabs and a late pad over a -72 dB noise floor: 0.5 s beats, deep gaps between the hits */
    uint32_t s1 = 11u, s2 = 12u, s3 = 13u;
    float kph = 0.0f, bph = 0.0f, hp1 = 0.0f, lp = 0.0f;
    static const float bass_hz[4] = {55.0f, 55.0f, 65.41f, 49.0f};
    for (unsigned i = 0; i < n; ++i) {
        double t = (double)i / (double)rate;
        unsigned beat = (unsigned)(t / 0.5);
        float tb = (float)(t - 0.5 * (double)beat);
        float kenv = cfx_exp2f(-tb * 1.4427f / 0.06f);
        float kf = 48.0f + 90.0f * cfx_exp2f(-tb * 1.4427f / 0.03f);
        kph = cfx_phase_step(tb == 0.0f ? 0.0f : kph, kf / (float)rate);
        float kick = 0.8f * cfx_sin_turns(kph) * kenv;
        bph = cfx_phase_step(bph, bass_hz[beat & 3u] / (float)rate);
        float saw = cfx_lfo_saw(bph);
        lp += 0.08f * (saw - lp);
        float bass = 0.55f * lp * cfx_exp2f(-tb * 1.4427f / 0.07f);
        float hat = 0.0f;
        if (tb >= 0.25f) {
            float nz = cfx_rng_f(&s1);
            hat = 0.16f * (nz - hp1) * cfx_exp2f(-(tb - 0.25f) * 1.4427f / 0.018f);
            hp1 = nz;
        }
        float cL = 0.0f, cR = 0.0f;
        for (unsigned st = 0; st < 2u; ++st) {
            float dt = tb - (st ? 0.375f : 0.0f);
            if (dt < 0.0f) continue;
            float e = 0.10f * cfx_exp2f(-dt * 1.4427f / 0.05f);
            float a = cfx_sin_turns(220.0f * (float)t) + cfx_sin_turns(261.63f * (float)t), b2 = cfx_sin_turns(329.63f * (float)t) + cfx_sin_turns(440.0f * (float)t);
            cL += e * (a + 0.5f * b2);
            cR += e * (0.5f * a + b2);
        }
        float pad = 0.0f;
        if (t >= 4.0) {
            float swell = (float)((t - 4.0) / 4.0);
            pad = 0.03f * swell * (cfx_sin_turns(110.0f * (float)t) + cfx_sin_turns(164.81f * (float)t) + cfx_sin_turns(220.0f * (float)t));
        }
        float fl = 2.5e-4f * cfx_rng_f(&s2), fr = 2.5e-4f * cfx_rng_f(&s3);
        l[i] = kick + bass + hat + cL + pad + fl;
        r[i] = kick + bass + hat * 0.8f + cR + pad + fr;
    }
}
static void band_energy_db(const float *x, unsigned n, unsigned rate, double out[4]) {
    static struct cfx_dy_split s;
    memset(&s, 0, sizeof s);
    cfx_dy_split_set(&s, 150.0f, 1000.0f, 5000.0f, rate);
    double e[4] = {0, 0, 0, 0};
    for (unsigned i = 0; i < n; ++i) {
        float b[4];
        cfx_dy_split_run(&s, x[i], b);
        for (unsigned k = 0; k < 4u; ++k) e[k] += (double)b[k] * (double)b[k];
    }
    for (unsigned k = 0; k < 4u; ++k) out[k] = 10.0 * log10(e[k] / (double)n + 1.0e-30);
}
static void render_one(const char *dir, const char *name, const float *l, const float *r, unsigned n, unsigned rate, int colour, int param, int link, const struct cfx_t_ev *ev, unsigned nev) {
    struct cfx_processor *p = gc_new(0, rate, 2u, colour, param, link);
    struct cfx_gate_comp *g = gc_of(p);
    /* one frame per call so the band gains can be logged; events applied at their sample */
    double gsum[4] = {0, 0, 0, 0}, gmin[4] = {0, 0, 0, 0};
    unsigned e = 0;
    for (unsigned i = 0; i < n; ++i) {
        while (e < nev && ev[e].at <= i) { cfx_set_parameter(p, ev[e].id, ev[e].v); ++e; }
        const float *ip[2] = {l + i, r + i};
        float *op[2] = {out_[0] + i, out_[1] + i};
        cfx_process(p, ip, op, 1u);
        for (unsigned b = 0; b < 4u; ++b) {
            double gdb = db_of((double)g->c.st[0][b].gain);
            gsum[b] += gdb;
            if (gdb < gmin[b]) gmin[b] = gdb;
        }
    }
    double ein[4], eout[4];
    band_energy_db(l, n, rate, ein);
    band_energy_db(out_[0], n, rate, eout);
    float peak = cfx_maxf(cfx_t_maxabs(out_[0], n), cfx_t_maxabs(out_[1], n));
    double dc = 0.0;
    for (unsigned i = 0; i < n; ++i) dc += (double)out_[0][i];
    dc /= (double)n;
    printf("render %-22s ceiling acted on %.2f %% of the samples, peak %.3f (%.1f dBFS), level %+.2f dB re dry, DC %.5f | mean gain dB per band %+.1f %+.1f %+.1f %+.1f, deepest %+.1f %+.1f %+.1f %+.1f | band energy change dB %+.1f %+.1f %+.1f %+.1f\n",
           name, 100.0 * (double)g->c.ceil_hits / (2.0 * (double)n), (double)peak, db_of((double)peak), db_of(rms_of(out_[0], n) / rms_of(l, n)), dc, gsum[0] / n, gsum[1] / n, gsum[2] / n, gsum[3] / n, gmin[0], gmin[1], gmin[2], gmin[3],
           eout[0] - ein[0], eout[1] - ein[1], eout[2] - ein[2], eout[3] - ein[3]);
    printf("    dry band energies (dB re full scale RMS) %+.1f %+.1f %+.1f %+.1f\n", ein[0], ein[1], ein[2], ein[3]);
    CFX_T_CHECK(peak * RENDER_GAIN <= 0.99f, "render %s: peak %.3f would clip a 16-bit file even 3 dB down", name, (double)peak);
    CFX_T_CHECK(fabs(dc) < 0.01, "render %s: DC %.4f", name, dc);
    CFX_T_CHECK(cfx_t_stat_of(out_[0], n).nonfinite == 0u, "render %s: non-finite samples", name);
    if (dir) {
        char path[512];
        snprintf(path, sizeof path, "%s/gate_comp-%s.wav", dir, name);
        for (unsigned i = 0; i < n; ++i) { alt_[0][i] = out_[0][i] * RENDER_GAIN; alt_[1][i] = out_[1][i] * RENDER_GAIN; }
        const float *planar[2] = {alt_[0], alt_[1]};
        CFX_T_CHECK(cfx_wav_write(path, rate, 2u, n, planar, CFX_WAV_PCM16) == 0, "could not write %s", path);
    }
}
static void test_renders(void) {
    const unsigned rate = 48000u, n = 8u * rate;
    const char *dir = getenv("CFX_LISTEN_DIR");
    gc_music(rate, 8u);
    static struct cfx_t_ev sweep[1100];
    unsigned ns = 0;
    for (unsigned i = 0; i <= 1000u; ++i) {
        double ph = (double)i / 1000.0, v = ph < 0.25 ? 0.5 - 2.0 * ph : (ph < 0.75 ? -0.5 + 2.0 * (ph - 0.25) : 1.0 - 2.0 * (ph - 0.75)); /* 0.5 -> 0 -> 1 -> 0.5 */
        sweep[ns++] = (struct cfx_t_ev){(uint64_t)((double)n * ph), CFX_P_COLOR, (float)v};
    }
    static const struct { const char *name; int colour, param, link; } cases[] = {
        {"centre", 128, 128, 1}, {"min", 0, 128, 1}, {"max", 255, 128, 1}, {"min-fast", 0, 0, 1}, {"min-slow", 0, 255, 1}, {"max-fast", 255, 0, 1},
        {"max-slow", 255, 255, 1}, {"gate-half", 64, 128, 1}, {"comp-half", 192, 128, 1}, {"max-unlinked", 255, 128, 0}};
    for (unsigned c = 0; c < sizeof cases / sizeof cases[0]; ++c) {
        char nm[64];
        snprintf(nm, sizeof nm, "%s", cases[c].name);
        render_one(dir, nm, mus_[0], mus_[1], n, rate, cases[c].colour, cases[c].param, cases[c].link, NULL, 0u);
    }
    render_one(dir, "sweep", mus_[0], mus_[1], n, rate, 128, 128, 1, sweep, ns);
    /* the stimulus with deep gaps: the gate is audible and measurable */
    gappy(ref_[0], ref_[1], n, rate);
    /* normalise the stimulus peak to -3 dBFS */
    float pk = cfx_maxf(cfx_t_maxabs(ref_[0], n), cfx_t_maxabs(ref_[1], n)), sc = 0.7079f / pk;
    for (unsigned i = 0; i < n; ++i) { ref_[0][i] *= sc; ref_[1][i] *= sc; }
    if (dir) {
        char path[512];
        snprintf(path, sizeof path, "%s/gate_comp-gappy-dry.wav", dir);
        for (unsigned i = 0; i < n; ++i) { alt_[0][i] = ref_[0][i] * RENDER_GAIN; alt_[1][i] = ref_[1][i] * RENDER_GAIN; }
        const float *planar[2] = {alt_[0], alt_[1]};
        CFX_T_CHECK(cfx_wav_write(path, rate, 2u, n, planar, CFX_WAV_PCM16) == 0, "could not write %s", path);
    }
    static const struct { const char *name; int colour, param; } gc2[] = {{"centre", 128, 128}, {"min", 0, 128}, {"gate-half", 64, 128}, {"max", 255, 128}, {"comp-half", 192, 128}, {"min-fast", 0, 0}, {"min-slow", 0, 255}};
    for (unsigned c = 0; c < sizeof gc2 / sizeof gc2[0]; ++c) {
        char nm[64];
        snprintf(nm, sizeof nm, "gappy-%s", gc2[c].name);
        render_one(dir, nm, ref_[0], ref_[1], n, rate, gc2[c].colour, gc2[c].param, 1, NULL, 0u);
        if (c == 1u) {
            /* gate action on the gappy stimulus: the near-silent gaps (the last 150 ms of each beat before the hat is not a gap; use 0.34 .. 0.37 s) lose at least 20 dB, the kick keeps its level */
            double gin = 0.0, gout = 0.0;
            unsigned cnt = 0;
            float kin = 0.0f, kout = 0.0f;
            for (unsigned beat = 0; beat < 8u; ++beat) {
                unsigned a = (unsigned)((beat * 0.5 + 0.34) * rate), b = a + rate / 33u;
                for (unsigned i = a; i < b; ++i) { gin += (double)ref_[0][i] * ref_[0][i]; gout += (double)out_[0][i] * out_[0][i]; ++cnt; }
                unsigned ka = (unsigned)(beat * 0.5 * rate), kb = ka + rate / 40u;
                for (unsigned i = ka; i < kb; ++i) { kin = cfx_maxf(kin, fabsf(ref_[0][i])); kout = cfx_maxf(kout, fabsf(out_[0][i])); }
            }
            double red = db_of(sqrt(gout / cnt)) - db_of(sqrt(gin / cnt));
            {
                static float gi[48000], go[48000];
                unsigned m = 0;
                for (unsigned beat = 0; beat < 8u; ++beat) {
                    unsigned a = (unsigned)((beat * 0.5 + 0.34) * rate), b = a + rate / 33u;
                    for (unsigned i = a; i < b && m < 48000u; ++i, ++m) { gi[m] = ref_[0][i]; go[m] = out_[0][i]; }
                }
                double ei[4], eo[4];
                band_energy_db(gi, m, rate, ei);
                band_energy_db(go, m, rate, eo);
                printf("gap windows, band levels dB (in -> out): low %.1f -> %.1f, low-mid %.1f -> %.1f, high-mid %.1f -> %.1f, high %.1f -> %.1f\n", ei[0], eo[0], ei[1], eo[1], ei[2], eo[2], ei[3], eo[3]);
            }
            printf("gate on the gappy stimulus (min): gap level changes by %+.1f dB, kick peak %.3f -> %.3f\n", red, (double)kin, (double)kout);
            CFX_T_CHECK(red < -20.0, "gate: gaps only lose %.1f dB", -red);
            CFX_T_CHECK(kout > 0.7f * kin, "gate: the kick is cut from %.3f to %.3f", (double)kin, (double)kout);
        }
    }
}


/* ---------------------------------------------------------------- independent fixtures (written from params/gate_comp.md)
 * None of these values is read from the production tables, so a mutated table or define cannot move code and oracle together. */
/* Peak of a kick-like impulse train: a pitch-falling thump with a click on its first 4 ms every 0.5 s, plus single-sample impulses. */
static void kick_train(float *l, float *r, unsigned n, unsigned rate, double amp) {
    double ph = 0.0;
    memset(l, 0, n * sizeof(float));
    memset(r, 0, n * sizeof(float));
    for (unsigned i = 0; i < n; ++i) {
        double t = fmod((double)i / (double)rate, 0.5);
        if (t < 0.004) { ph = 0.0; }
        double f = 48.0 + 112.0 * exp(-t * 38.0);
        ph += 6.283185307179586 * f / (double)rate;
        double v = 0.9 * sin(ph) * exp(-t * 7.0) + (t < 0.004 ? 0.3 * (1.0 - t / 0.004) : 0.0);
        l[i] = (float)(amp * v);
        r[i] = (float)(amp * 0.9 * v);
    }
    for (unsigned i = rate / 8u; i < n; i += rate / 2u) { l[i] += (float)(0.4 * amp); r[i] -= (float)(0.4 * amp); }
}
static float peak_of(const float *x, unsigned a, unsigned b) {
    float pk = 0.0f;
    for (unsigned i = a; i < b; ++i) if (fabsf(x[i]) > pk) pk = fabsf(x[i]);
    return pk;
}
/* Steady amplitude of one band sample (the crossover output of the instance) for a sine of amplitude 0.1. */
static double band_amp(struct cfx_processor *p, unsigned band, double freq, double *ph) {
    const unsigned rate = p->rate, n = rate / 5u;
    double w = 6.283185307179586 * freq / (double)rate, pk = 0.0;
    struct cfx_gate_comp *g = gc_of(p);
    for (unsigned i = 0; i < 2u * n; ++i) {
        in_[0][0] = in_[1][0] = (float)(0.1 * sin(*ph));
        *ph += w;
        if (*ph > 6.283185307179586) *ph -= 6.283185307179586;
        const float *ip[2] = {in_[0], in_[1]};
        float *op[2] = {out_[0], out_[1]};
        cfx_process(p, ip, op, 1u);
        if (i >= n && fabs((double)g->c.band[0][band]) > pk) pk = fabs((double)g->c.band[0][band]);
    }
    return pk / 0.1;
}
static void test_fixtures(void) {
    /* 1. crossover through a Gate Comp instance: fixed frequencies 150 / 1000 / 5000 Hz, the two neighbouring bands read -6.02 dB each,
     *    and a tone one octave away sits in one band (the other side is more than 24 dB down). */
    static const double xf[3] = {150.0, 1000.0, 5000.0};
    static const unsigned rates[3] = {44100u, 48000u, 96000u};
    for (unsigned r = 0; r < 3u; ++r) {
        for (unsigned c = 0; c < 3u; ++c) {
            struct cfx_processor *p = gc_new(0, rates[r], 2u, 129, 128, 1);
            double ph = 0.0, lo = db_of(band_amp(p, c, xf[c], &ph)), hi = db_of(band_amp(p, c + 1u, xf[c], &ph));
            CFX_T_CHECK(fabs(lo + 6.02) < 0.3 && fabs(hi + 6.02) < 0.3, "crossover %.0f Hz at %u Hz: bands %u / %u read %.2f / %.2f dB, expected -6.02", xf[c], rates[r], c, c + 1u, lo, hi);
        }
        static const double octave_f[4] = {75.0, 500.0, 2500.0, 10000.0};
        for (unsigned k = 0; k < 4u; ++k) {
            struct cfx_processor *p = gc_new(0, rates[r], 2u, 129, 128, 1);
            double ph = 0.0, own = db_of(band_amp(p, k, octave_f[k], &ph));
            CFX_T_CHECK(own > -1.6 && own < 0.2, "crossover: %.0f Hz reads %.2f dB in its own band %u", octave_f[k], own, k);
        }
    }
    /* 2. gate hold times (params/gate_comp.md): 30 / 20 / 12 / 8 ms at speed 1x; PARAM code 255 is 4x, code 0 is 0.25x. 48 kHz samples. */
    static const unsigned hold255[4] = {5760u, 3840u, 2304u, 1536u};
    static const unsigned hold0[4] = {360u, 240u, 144u, 96u};
    for (unsigned k = 0; k < 4u; ++k) {
        struct cfx_processor *p = gc_new(0, 48000u, 2u, 10, 255, 1), *q = gc_new(1, 48000u, 2u, 10, 0, 1);
        gc_run(p, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
        gc_run(q, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
        unsigned a = gc_of(p)->c.ctl[k].hold_n, b = gc_of(q)->c.ctl[k].hold_n;
        CFX_T_CHECK(a + 2u >= hold255[k] && a <= hold255[k] + 2u, "gate hold band %u at 4x: %u samples, fixture %u", k, a, hold255[k]);
        CFX_T_CHECK(b + 2u >= hold0[k] && b <= hold0[k] + 2u, "gate hold band %u at 0.25x: %u samples, fixture %u", k, b, hold0[k]);
    }
    /* 3. makeup law, documented numbers (code 255, low .. high band): threshold -24 / -28 / -33.9 / -30.6 dB, ratio 6 / 6 / 4.8 / 2.67,
     *    makeup 13.3 / 13.3 / 11.4 / 6.0 dB. Slope m = (1 - 1/ratio) x band weight is rebuilt here from the literal ratio. */
    {
        static const double T[4] = {-24.0, -28.0, -33.9, -30.6}, M[4] = {0.833333, 0.833333, 0.791667, 0.625}, MK[4] = {13.33, 13.33, 11.4, 6.0};
        for (unsigned k = 0; k < 4u; ++k) {
            double mk = (double)cfx_gc_makeup(k, (float)T[k], (float)M[k]);
            CFX_T_CHECK(fabs(mk - MK[k]) < 0.1, "makeup band %u: %.2f dB, documented %.2f dB", k, mk, MK[k]);
        }
        CFX_T_CHECK(cfx_gc_makeup(0u, -200.0f, 1.0f) == 14.0f, "makeup is not capped at 14 dB");
        CFX_T_CHECK(cfx_gc_makeup(0u, -5.0f, 0.8f) == 0.0f, "makeup with the threshold above the typical level");
        /* through the instance: a tone far under the threshold is lifted by exactly the makeup (nothing is reduced), at every rate */
        static const double fq[4] = {100.0, 400.0, 2500.0, 9000.0};
        for (unsigned k = 0; k < 4u; ++k) {
            struct cfx_processor *p = gc_new(0, 48000u, 2u, 255, 128, 1);
            double ph = 0.0, g = sine_gain_db(p, fq[k], -70.0, 48000u, 4800u, &ph);
            CFX_T_CHECK(fabs(g - MK[k]) < 0.8, "makeup through the instance, band %u: gain %.2f dB at -70 dB, documented %.2f dB", k, g, MK[k]);
        }
    }
    /* 3b. times, from params/gate_comp.md (seconds at 1x, per band low .. high); PARAM code 255 is 4x, code 0 is 0.25x; the detector is not scaled */
    {
        static const double c_att[4] = {0.025, 0.006, 0.0025, 0.0012}, c_rel[4] = {0.300, 0.160, 0.100, 0.065};
        static const double g_open[4] = {0.0015, 0.0008, 0.0004, 0.00025}, g_close[4] = {0.045, 0.028, 0.018, 0.012};
        static const double d_rel[4] = {0.007, 0.0035, 0.0018, 0.0010};
        for (unsigned r = 0; r < 2u; ++r)
            for (unsigned sp = 0; sp < 2u; ++sp) {
                unsigned rate = r ? 96000u : 48000u;
                double tf = sp ? 4.0 : 0.25;
                struct cfx_processor *p = gc_new(0, rate, 2u, 255, sp ? 255 : 0, 1);
                gc_run(p, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
                for (unsigned k = 0; k < 4u; ++k) {
                    const struct cfx_gc_ctl *t = &gc_of(p)->c.ctl[k];
                    CFX_T_CHECK(fabs(tau_of_coef(t->c_att, rate) / (c_att[k] * tf) - 1.0) < 0.015, "fixture comp attack band %u: %.5f s, documented %.5f", k, tau_of_coef(t->c_att, rate), c_att[k] * tf);
                    CFX_T_CHECK(fabs(tau_of_coef(t->c_rel, rate) / (c_rel[k] * tf) - 1.0) < 0.015, "fixture comp release band %u: %.5f s, documented %.5f", k, tau_of_coef(t->c_rel, rate), c_rel[k] * tf);
                    CFX_T_CHECK(fabs(tau_of_coef(t->g_open, rate) / (g_open[k] * tf) - 1.0) < 0.015, "fixture gate opening band %u: %.6f s, documented %.6f", k, tau_of_coef(t->g_open, rate), g_open[k] * tf);
                    CFX_T_CHECK(fabs(tau_of_coef(t->g_close, rate) / (g_close[k] * tf) - 1.0) < 0.015, "fixture gate closing band %u: %.5f s, documented %.5f", k, tau_of_coef(t->g_close, rate), g_close[k] * tf);
                    CFX_T_CHECK(fabs(tau_of_coef(t->det_att, rate) / 0.0004 - 1.0) < 0.015, "fixture detector attack band %u: %.6f s, documented 0.0004", k, tau_of_coef(t->det_att, rate));
                    CFX_T_CHECK(fabs(tau_of_coef(t->det_rel, rate) / d_rel[k] - 1.0) < 0.015, "fixture detector release band %u: %.6f s, documented %.5f", k, tau_of_coef(t->det_rel, rate), d_rel[k]);
                    /* hysteresis: close threshold 4 dB under the open threshold */
                    CFX_T_CHECK(fabs(10.0 * log10((double)t->thr_close / (double)t->thr_open) + 4.0) < 0.02, "fixture hysteresis band %u: %.3f dB, documented 4", k, 10.0 * log10((double)t->thr_close / (double)t->thr_open));
                }
                CFX_T_CHECK(gc_of(p)->c.engage_n == (unsigned)(0.02 * rate) && gc_of(p)->c.disengage_n == (unsigned)(0.05 * rate), "cross-fade lengths %u / %u samples, documented 20 / 50 ms at %u Hz", gc_of(p)->c.engage_n,
                            gc_of(p)->c.disengage_n, rate);
            }
        /* the speed counts only while engaged: neutral codes keep 1x whatever PARAM says */
        for (int code = 127; code <= 128; ++code)
            for (int par = 0; par <= 255; par += 255) {
                struct cfx_processor *p = gc_new(0, 48000u, 2u, code, par, 1);
                gc_run(p, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
                CFX_T_CHECK(gc_of(p)->c.tf == 1.0f, "speed scale %.3f at neutral code %d, PARAM %d, expected 1", (double)gc_of(p)->c.tf, code, par);
            }
        /* the control curves of params/gate_comp.md for every colour code: compressor threshold and slope, gate threshold and closed gain, in double precision */
        static const double c_depth[] = {0.0, -50.0, 0.04, -36.0, 0.08, -8.0, 0.2, 0.0, 0.5, 8.0, 1.0, 16.0}, c_ratio[] = {0.0, 1.0, 0.06, 1.2, 0.25, 2.0, 0.6, 3.5, 1.0, 6.0};
        static const double g_depth[] = {0.0, 90.0, 0.06, 66.0, 0.5, 26.0, 1.0, 8.0}, g_range[] = {0.0, 0.0, 0.06, -3.0, 0.3, -16.0, 0.65, -34.0, 1.0, -48.0};
        static const double lref[4] = {-8.0, -12.0, -19.5, -21.0}, lref_g[4] = {-14.0, -21.0, -27.0, -34.0}, w_d[4] = {1.0, 1.0, 0.9, 0.6}, w_r[4] = {1.0, 1.0, 0.95, 0.75}, w_g[4] = {1.0, 1.0, 0.85, 0.6};
        struct { const double *xy; unsigned n; } cv[4] = {{c_depth, 6u}, {c_ratio, 5u}, {g_depth, 4u}, {g_range, 5u}};
        double worst = 0.0;
        for (int code = 0; code <= 255; ++code) {
            double b = code < 127 ? -(double)(127 - code) / 127.0 : (code > 128 ? (double)(code - 128) / 127.0 : 0.0), a = fabs(b), ga = b < 0.0 ? a : 0.0, ca = b > 0.0 ? a : 0.0, v[4];
            double arg[4] = {ca, ca, ga, ga};
            for (unsigned q = 0; q < 4u; ++q) {
                const double *xy = cv[q].xy;
                double x = arg[q], y = xy[2u * (cv[q].n - 1u) + 1u];
                if (x <= xy[0]) y = xy[1];
                else for (unsigned i = 1; i < cv[q].n; ++i) if (x <= xy[2u * i]) { y = xy[2u * i - 1u] + (xy[2u * i + 1u] - xy[2u * i - 1u]) * (x - xy[2u * i - 2u]) / (xy[2u * i] - xy[2u * i - 2u]); break; }
                v[q] = y;
            }
            struct cfx_processor *p = gc_new(0, 48000u, 2u, code, 128, 1);
            gc_run(p, in_[0], in_[1], out_[0], out_[1], 16u, 16u, 0);
            for (unsigned k = 0; k < 4u; ++k) {
                const struct cfx_gc_ctl *t = &gc_of(p)->c.ctl[k];
                double tc = lref[k] - v[0] * w_d[k], mc = (1.0 - 1.0 / v[1]) * w_r[k], tg = lref_g[k] - v[2], rg = v[3] * w_g[k];
                double d[4] = {fabs((double)t->tc.y - tc), fabs((double)t->mc.y - mc) * 20.0, fabs((double)t->tg.y - tg), fabs((double)t->rg.y - rg)};
                for (unsigned q = 0; q < 4u; ++q) if (d[q] > worst) worst = d[q];
                CFX_T_CHECK(d[0] < 0.01 && d[1] < 0.01 && d[2] < 0.01 && d[3] < 0.01, "code %d band %u: threshold %.3f (doc %.3f), slope %.4f (doc %.4f), gate %.3f (doc %.3f), range %.3f (doc %.3f)", code, k, (double)t->tc.y, tc,
                            (double)t->mc.y, mc, (double)t->tg.y, tg, (double)t->rg.y, rg);
            }
        }
        printf("control curves of the documented tables, all 256 codes x 4 bands: worst deviation %.5f\n", worst);
    }
    /* 3c. time from the return to the centre until the output is exactly the dry input again (music, code 255 for 2 s, then 128) */
    {
        const unsigned rate = 48000u, n = rate * 5u;
        gc_music(rate, 5u);
        struct cfx_processor *p = gc_new(0, rate, 2u, 255, 128, 1);
        gc_run(p, mus_[0], mus_[1], out_[0], out_[1], rate * 2u, 225u, 0);
        cfx_set_parameter(p, CFX_P_COLOR, cfx_ctl8_norm(128));
        gc_run(p, mus_[0] + rate * 2u, mus_[1] + rate * 2u, out_[0] + rate * 2u, out_[1] + rate * 2u, n - rate * 2u, 225u, 0);
        /* idle detection: the hand-over to dry starts only when every band gain is within 2e-4 of 1 (params/gate_comp.md) */
        {
            struct cfx_processor *q = gc_new(1, rate, 2u, 255, 128, 1);
            gc_run(q, mus_[0], mus_[1], alt_[0], alt_[1], rate * 2u, 225u, 0);
            cfx_set_parameter(q, CFX_P_COLOR, cfx_ctl8_norm(128));
            unsigned flipped = 0;
            double dev = 0.0;
            for (unsigned at = rate * 2u; at + 16u <= n && !flipped; at += 16u) {
                unsigned was = gc_of(q)->c.wet_on;
                gc_run(q, mus_[0] + at, mus_[1] + at, alt_[0] + at, alt_[1] + at, 16u, 16u, 0);
                if (was && !gc_of(q)->c.wet_on) {
                    flipped = 1;
                    for (unsigned ch = 0; ch < 2u; ++ch)
                        for (unsigned k = 0; k < 4u; ++k) dev = fmax(dev, fabs((double)gc_of(q)->c.st[ch][k].gain - 1.0));
                    printf("idle detection: hand-over started %.1f ms after the return with the largest band gain error %.2e\n", (double)(at - rate * 2u) * 1000.0 / (double)rate, dev);
                }
            }
            CFX_T_CHECK(flipped && dev <= 2.0e-4, "hand-over to dry started with a band gain error of %.2e (idle tolerance 2e-4)", dev);
        }
        unsigned last = rate * 2u;
        for (unsigned i = rate * 2u; i < n; ++i) if (out_[0][i] != mus_[0][i] || out_[1][i] != mus_[1][i]) last = i;
        double ms = (double)(last + 1u - rate * 2u) * 1000.0 / (double)rate;
        printf("return to the centre from code 255: the last sample that differs from the dry input is %.1f ms later\n", ms);
        CFX_T_CHECK(ms > 0.0 && ms < GC_RETURN_MAX_MS && ms > GC_RETURN_MIN_MS, "return to dry took %.1f ms, fixture window %.0f .. %.0f ms", ms, GC_RETURN_MIN_MS, GC_RETURN_MAX_MS);
    }
    /* 4. transient peak of the idle phase rotation (params/gate_comp.md, "Transient peak"): the band sum is flat in magnitude but
     *    rotates phase, so a waveform with aligned harmonics (a square or a saw in the bass, a kick) can peak higher than the dry input
     *    while every band gain is 1. Codes 127 / 128 are exactly dry; the idle codes next to them (126, 129, 131, 124) and a colour that
     *    engages without reducing anything yet (135) must stay under the ceilings below: the ratio of the output peak to the dry peak,
     *    measured once on this build (value in params/gate_comp.md) plus a margin of 0.03. */
    {
        const unsigned rate = 48000u, n = rate * 3u;
        static const char *const sname[5] = {"kick train", "square 60 Hz", "saw 55 Hz", "music", "impulses 0.8"};
        static const double ceil_ratio[5] = {KR_KICK, KR_SQ, KR_SAW, KR_MUS, KR_IMP};
        static const int codes[] = {127, 128, 126, 129, 131, 124, 135};
        for (unsigned s = 0; s < 5u; ++s) {
            float *l = ref_[0], *r = ref_[1];
            memset(l, 0, n * sizeof(float));
            memset(r, 0, n * sizeof(float));
            if (s == 0u) kick_train(l, r, n, rate, 0.9);
            else if (s == 1u) for (unsigned i = 0; i < n; ++i) l[i] = r[i] = ((i * 120u / rate) & 1u) ? -0.8f : 0.8f;
            else if (s == 2u) for (unsigned i = 0; i < n; ++i) l[i] = r[i] = (float)(0.8 * (2.0 * fmod(55.0 * (double)i / (double)rate, 1.0) - 1.0));
            else if (s == 3u) { gc_music(rate, 3u); memcpy(l, mus_[0], n * sizeof(float)); memcpy(r, mus_[1], n * sizeof(float)); }
            else for (unsigned i = rate / 8u; i < n; i += rate / 4u) l[i] = r[i] = 0.8f;
            float dry = fmaxf(peak_of(l, rate / 4u, n), peak_of(r, rate / 4u, n));
            for (unsigned c = 0; c < sizeof codes / sizeof codes[0]; ++c) {
                struct cfx_processor *p = gc_new(0, rate, 2u, codes[c], 128, 1);
                gc_run(p, l, r, out_[0], out_[1], n, 225u, 0);
                float pk = fmaxf(peak_of(out_[0], rate / 4u, n), peak_of(out_[1], rate / 4u, n));
                double lim = codes[c] == 127 || codes[c] == 128 ? 1.0 : ceil_ratio[s];
                printf("transient peak: %-12s code %3d: output %.4f, dry %.4f, ratio %.4f (ceiling %.3f)\n", sname[s], codes[c], (double)pk, (double)dry, (double)(pk / dry), lim);
                CFX_T_CHECK(pk <= dry * (float)lim, "transient peak, %s, code %d: %.4f is %.3fx the dry peak %.4f (ceiling %.3fx)", sname[s], codes[c], (double)pk, (double)(pk / dry), (double)dry, lim);
            }
        }
        /* before and after the wet handover: the worst stimulus engaged (code 170, PARAM centre) for 1.5 s, then back to 128 */
        for (unsigned s = 1u; s <= 2u; ++s) {
            float *l = ref_[0], *r = ref_[1];
            for (unsigned i = 0; i < n; ++i) l[i] = r[i] = s == 1u ? (((i * 120u / rate) & 1u) ? -0.8f : 0.8f) : (float)(0.8 * (2.0 * fmod(55.0 * (double)i / (double)rate, 1.0) - 1.0));
            struct cfx_processor *p = gc_new(0, rate, 2u, 170, 128, 1);
            unsigned h0 = rate * 3u / 2u, h1 = h0 + rate / 4u, h2 = h1 + rate / 4u; /* the hand-over window, then the rest */
            gc_run(p, l, r, out_[0], out_[1], h0, 225u, 0);
            cfx_set_parameter(p, CFX_P_COLOR, cfx_ctl8_norm(128));
            gc_run(p, l + h0, r + h0, out_[0] + h0, out_[1] + h0, n - h0, 225u, 0);
            float d1 = fmaxf(peak_of(l, h0, h1), peak_of(r, h0, h1)), o1 = fmaxf(peak_of(out_[0], h0, h1), peak_of(out_[1], h0, h1));
            float d2 = fmaxf(peak_of(l, h2, n), peak_of(r, h2, n)), o2 = fmaxf(peak_of(out_[0], h2, n), peak_of(out_[1], h2, n));
            double lim = s == 1u ? KR_HAND_SQ : KR_HAND_SAW;
            printf("transient peak: hand-over, %s: window 0..250 ms after code 128: output %.4f, dry %.4f, ratio %.4f (ceiling %.3f); afterwards %.4f vs dry %.4f\n", sname[s], (double)o1,
                   (double)d1, (double)(o1 / d1), lim, (double)o2, (double)d2);
            CFX_T_CHECK(o1 <= d1 * (float)lim, "transient peak in the hand-over window, %s: %.4f is %.3fx the dry peak %.4f (ceiling %.3fx)", sname[s], (double)o1, (double)(o1 / d1), (double)d1, lim);
            CFX_T_CHECK(o2 == d2, "after the hand-over the output is not the dry input (%.6f vs %.6f)", (double)o2, (double)d2);
        }
    }
}

int main(void) {
    struct cfx_t_opts o = cfx_t_opts_default();
    o.neutral_centre = 1;
    o.neutral_tol = 0.0f;
    o.block_tol = 0.0f;
    cfx_t_conformance(CFX_GATE_COMP, &o);
    printf("gate_comp struct: %zu bytes, latency %u samples\n", sizeof(struct cfx_gate_comp), cfx_get_latency_samples(gc_new(0, 48000u, 2u, 128, 128, 1)));
    CFX_T_CHECK(cfx_get_latency_samples(gc_new(0, 48000u, 2u, 255, 128, 1)) == 0u, "latency is not 0");
    test_neutral();
    test_idle();
    test_curves();
    test_comp_static();
    test_gate_static();
    test_times();
    test_fixtures();
    test_stereo();
    test_clicks();
    test_extremes();
    test_reset();
    test_rates();
    test_safety();
    test_steady();
    test_cpu();
    test_renders();
    return cfx_t_done("test_cfx_gate_comp");
}
