#define _POSIX_C_SOURCE 200809L
/* Reverb tests: the conformance suite, then the effect's own checks with numbers (see cfx_rs_testkit.h). Set CFX_LISTEN_DIR to
 * write the 48 kHz listening renders. */
#include "cfx_rs_testkit.h"

/* ---- independent expectations: every number below is written out from params/reverb.md, not read from cfx_reverb.h ---- */
static const double ref_line_s[8] = {0.0297, 0.0371, 0.0411, 0.0437, 0.0509, 0.0563, 0.0617, 0.0683};
static const double ref_lfo_hz[8] = {0.19, 0.27, 0.34, 0.41, 0.52, 0.61, 0.73, 0.89};
static const double ref_ap_s[2][4] = {{0.0047, 0.0036, 0.0127, 0.0093}, {0.0051, 0.0039, 0.0121, 0.0097}};
static const float ref_sign_l[8] = {1.f, 1.f, 1.f, -1.f, 1.f, -1.f, -1.f, -1.f};
static const float ref_sign_r[8] = {1.f, -1.f, 1.f, 1.f, -1.f, -1.f, 1.f, -1.f};

/* Delay lengths of every line, diffuser and the pre-delay at the four rates come out of seconds as the prime at or above round(s * rate);
 * the modulation depth is 0.25 ms and the eight LFO rates are the documented ones, so a mutated table or a zero depth fails here. */
static void test_reverb_design_numbers(void) {
    static const unsigned rates[] = {44100u, 48000u, 88200u, 96000u};
    for (unsigned k = 0; k < 4u; ++k) {
        struct cfx_processor *p = cfx_t_make(CFX_REVERB, 2, rates[k], 2u);
        if (!p) return;
        struct cfx_reverb *r = (struct cfx_reverb *)p;
        double fr = (double)rates[k];
        for (unsigned i = 0; i < 8u; ++i) {
            unsigned want = rs_ref_prime((unsigned)floor(ref_line_s[i] * fr + 0.5));
            CFX_T_CHECK(r->len[i] == want, "reverb %u Hz: line %u is %u samples, the design gives %u", rates[k], i, r->len[i], want);
            CFX_T_CHECK(fabs((double)r->lfo_inc[i] - ref_lfo_hz[i] / fr) < 1.0e-9, "reverb %u Hz: LFO %u increment %.9g, design %.9g", rates[k], i, (double)r->lfo_inc[i],
                        ref_lfo_hz[i] / fr);
        }
        for (unsigned ch = 0; ch < 2u; ++ch)
            for (unsigned a = 0; a < 4u; ++a) {
                unsigned want = rs_ref_prime((unsigned)floor(ref_ap_s[ch][a] * fr + 0.5));
                CFX_T_CHECK(r->ap_len[ch][a] == want, "reverb %u Hz: diffuser %u/%u is %u samples, the design gives %u", rates[k], ch, a, r->ap_len[ch][a], want);
            }
        CFX_T_CHECK(r->pd_len == (unsigned)floor(0.012 * fr + 0.5), "reverb %u Hz: pre-delay %u samples, design %.0f", rates[k], r->pd_len, floor(0.012 * fr + 0.5));
        CFX_T_CHECK(fabs((double)r->depth - 0.00025 * fr) < 1.0e-4, "reverb %u Hz: modulation depth %.4f samples, design %.4f (0.25 ms)", rates[k], (double)r->depth, 0.00025 * fr);
    }
    /* the two output sign patterns are the documented ones and orthogonal to each other and to the all-ones vector's complement set */
    float dot = 0.0f;
    for (unsigned i = 0; i < 8u; ++i) {
        CFX_T_CHECK(cfx_rv_sign_l[i] == ref_sign_l[i] && cfx_rv_sign_r[i] == ref_sign_r[i], "reverb: sign pattern entry %u differs from the design", i);
        dot += ref_sign_l[i] * ref_sign_r[i];
    }
    CFX_T_CHECK(dot == 0.0f, "reverb: design sign patterns are not orthogonal");
}

/* The modulation is real and slow: the network is linear but not time invariant. A second impulse that arrives 1.37 s after the first (the
 * LFOs have moved a fraction of a turn) must get a different response from the first one; with a fixed delay (modulation off) the two
 * responses are the same sequence, and the difference of the two renders is only float rounding. Measured once on the build: the relative
 * difference over 0.05 .. 0.6 s is ~1 (a clearly different response); the unmodulated reference is below 1e-5. */
static void test_reverb_modulation_present(void) {
    const unsigned rate = 48000u, n = rate * 3u, T = (rate * 137u) / 100u, F = rate / 100u; /* F: the first impulse, behind the 2 ms in which the effect starts */
    struct cfx_t_ev ev[2];
    unsigned ne = 0;
    rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(200));
    rs_events(ev, &ne, 0, CFX_P_PARAM, rs_code(127));
    memset(rs_x, 0, sizeof rs_x);
    rs_x[0][F] = 1.0f;
    rs_x[1][F] = 0.7f;
    rs_run(CFX_REVERB, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne); /* one impulse */
    rs_x[0][F + T] = 1.0f;
    rs_x[1][F + T] = 0.7f;
    rs_run(CFX_REVERB, rate, 2u, rs_x[0], rs_x[1], rs_z[0], rs_z[1], n, ev, ne); /* the same impulse again at T */
    const unsigned from = rate / 20u, len = rate * 11u / 20u;
    for (unsigned ch = 0; ch < 2u; ++ch) {
        double num = 0.0, den = 0.0;
        for (unsigned i = from; i < from + len; ++i) {
            double r1 = (double)rs_y[ch][F + i];
            double r2 = (double)rs_z[ch][F + T + i] - (double)rs_y[ch][F + T + i];
            num += (r2 - r1) * (r2 - r1);
            den += r1 * r1;
        }
        double rel = sqrt(num / (den + 1e-300));
        printf("reverb modulation: channel %u response to a later impulse differs by %.4f (relative rms)\n", ch, rel);
        CFX_T_CHECK(rel > 0.2, "reverb: the response does not change over time (relative difference %.3g): the modulation is missing", rel);
        CFX_T_CHECK(rel < 3.0, "reverb: the response differs completely over time (%.3g)", rel);
    }
}

/* fingerprints of the renders in cfx_rs_testkit.h (rs_gold_cases order), measured on aarch64 and armhf (equal); CFX_PRINT_GOLDEN=1 prints new ones */
static const unsigned long long golden[RS_GOLDEN_N] = {
    0x28a35dd11f542895ull, 0x820b423ee73e0896ull, 0xa65016025e94003cull, 0x39eb18f3ac81024aull, 0x13b711e1d24bf4daull, 0x5367886babe47747ull,
    0xde66fe51c107df2eull, 0xdfe29eb4082491e9ull, 0x54150cdbb0fac5fcull, 0x682eb813bd6a5c50ull, 0xf2ef9dac80db5085ull, 0x9e636df3e0806820ull,
    0x767887d0ddc9e030ull, 0x85bccb2f9eaee52full, 0x5a31eb93c4ed8cf0ull,
};

static uint32_t wk_idle(const struct cfx_processor *p) { return ((const struct cfx_reverb *)p)->idle; }
static uint32_t wk_filled(const struct cfx_processor *p) { return ((const struct cfx_reverb *)p)->fill == CFX_RS_FILLED; }
static void wk_wipe(struct cfx_processor *p) { cfx_rv_wipe((struct cfx_reverb *)p); }
static void wk_hold(struct cfx_processor *p) { ((struct cfx_reverb *)p)->quiet_blocks = 0u; }

int main(void) {
    struct rs_cfg c = {CFX_REVERB, "reverb", 255, 9.0f};
    struct cfx_t_opts o = cfx_t_opts_default();
    o.neutral_centre = 1;
    o.neutral_tol = 0.0f; /* bit exact */
    o.tail_seconds = 30.0f;
    o.tail_floor = 1.0e-5f;
    cfx_t_conformance(CFX_REVERB, &o);
    printf("reverb struct: %zu bytes\n", sizeof(struct cfx_reverb));

    rs_test_neutral(&c);
    rs_test_curve(&c);
    rs_test_clicks(&c);
    /* RT60 of PARAM: 0.35 s, 2 s, 9 s at codes 0, 127.5, 255, geometric in between (params/reverb.md), independent of the production table */
    rs_test_tail(&c, rs_ref_rt(127.0 / 255.0, 0.35, 2.0, 9.0));
    CFX_T_CHECK(fabs((double)cfx_rv_rt60(0.0f) - 0.35) < 0.002 && fabs((double)cfx_rv_rt60(1.0f) - 9.0) < 0.02 && fabs((double)cfx_rv_rt60(rs_code(128)) - 2.0) < 0.02,
                "reverb: RT60 corners %.3f / %.3f / %.3f s, design 0.35 / 2 / 9", (double)cfx_rv_rt60(0.0f), (double)cfx_rv_rt60(rs_code(128)), (double)cfx_rv_rt60(1.0f));
    /* RT60 against PARAM (colour 130: the wet tone filters are all but open) */
    static const int params[] = {0, 64, 127, 191, 255};
    for (unsigned k = 0; k < 5u; ++k) rs_test_rt(&c, 130, params[k], rs_ref_rt((double)params[k] / 255.0, 0.35, 2.0, 9.0), 0.10, 0.04);
    test_reverb_design_numbers();
    test_reverb_modulation_present();
    rs_test_hostile(&c);
    rs_test_golden(&c, golden);
    rs_test_texture(&c, 130, 127, 0.55, 0.92);
    rs_test_channels(&c);
    rs_test_reset(&c);
    static const struct rs_wake_ops wake_ops = {wk_idle, wk_filled, wk_wipe, wk_hold};
    rs_test_wake(&c, &wake_ops);
    rs_test_stability(&c);
    rs_test_cpu(&c, "colour and PARAM at maximum, 8 modulated lines");
    const char *dir = getenv("CFX_LISTEN_DIR");
    static const struct rs_render extra[] = {{"param-lo", 200, 0}, {"param-hi", 200, 255}, {"left-mid", 40, 127}, {"right-mid", 215, 127}};
    rs_test_renders(&c, dir && *dir ? dir : NULL, extra, 4u);
    return cfx_t_done("test_cfx_reverb");
}
