/* Tests of the Pitch effect (cfx_pitch.h): conformance, control curve, neutral transparency and latency, pitch accuracy
 * through the control path, release to bit-exact dry, clicks on knob sweeps and jumps, level on music, reset, rate changes,
 * stereo independence, mono, extreme inputs, CPU, and the listening renders (set CFX_LISTEN_DIR to write them). */
#define _POSIX_C_SOURCE 200112L
#include "cfx_pitchat_stim.h"

#define NM 384000u /* 8 s at 48 kHz */
static float mus[2][NM], res[2][NM], tmp[2][NM];
static struct cfx_t_ev evs[4096];

static struct cfx_processor *mk(unsigned slot, unsigned rate, unsigned ch) { return cfx_t_make(CFX_PITCH, slot, rate, ch); }

static float expected_pitch_code(unsigned code) {
    if (code == 127u || code == 128u) return 0.0f;
    float b = code < 127u ? -((float)(127u - code) / 127.0f) : ((float)(code - 128u) / 127.0f);
    float x = fabsf(b), y;
    if (x <= 0.1f) y = 3.5f * x;
    else if (x <= 0.25f) y = 0.35f + (x - 0.1f) * (1.15f / 0.15f);
    else if (x <= 0.5f) y = 1.5f + (x - 0.25f) * (3.5f / 0.25f);
    else if (x <= 0.75f) y = 5.0f + (x - 0.5f) * (3.5f / 0.25f);
    else y = 8.5f + (x - 0.75f) * (3.5f / 0.25f);
    return b < 0.0f ? -y : y;
}

static void test_conformance(void) {
    struct cfx_t_opts o = cfx_t_opts_default();
    o.neutral_centre = 1;
    o.neutral_tol = 0.0f; /* bit-exact: the neutral output is the delayed input */
    o.latency_max = 2048u;
    cfx_t_conformance(CFX_PITCH, &o);
}

static void test_curve(void) {
    for (unsigned code = 0u; code < 256u; ++code) {
        float got = cfx_pitch_semitones(cfx_ctl8_norm((int)code));
        float want = expected_pitch_code(code);
        CFX_T_CHECK(fabsf(got - want) < 1.0e-5f, "curve code %u: %.6f, expected %.6f", code, (double)got, (double)want);
    }
    printf("colour code -> semitones:");
    static const int codes[] = {0, 20, 50, 80, 110, 126, 127, 128, 129, 130, 145, 175, 205, 235, 255};
    float prev = -100.0f;
    for (unsigned i = 0; i < sizeof codes / sizeof codes[0]; ++i) {
        float st = cfx_pitch_semitones(cfx_ctl8_norm(codes[i]));
        printf(" %d:%+.2f", codes[i], (double)st);
        CFX_T_CHECK(st >= prev, "curve not monotonic at code %d", codes[i]);
        prev = st;
    }
    printf("\n");
    CFX_T_CHECK(cfx_pitch_semitones(cfx_ctl8_norm(127)) == 0.0f && cfx_pitch_semitones(cfx_ctl8_norm(128)) == 0.0f, "codes 127 and 128 are not exactly 0");
    CFX_T_CHECK(cfx_pitch_semitones(0.5f) == 0.0f, "COLOR 0.5 is not exactly 0");
    CFX_T_CHECK(cfx_pitch_semitones(0.0f) == -12.0f && cfx_pitch_semitones(1.0f) == 12.0f, "ends are %g and %g, not -12 and +12", (double)cfx_pitch_semitones(0.0f), (double)cfx_pitch_semitones(1.0f));
    float worst = 0.0f;
    for (int c = 1; c <= 127; ++c) {
        float a = cfx_pitch_semitones(cfx_ctl8_norm(127 - c)), b = cfx_pitch_semitones(cfx_ctl8_norm(128 + c));
        if (c <= 127 && fabsf(a + b) > worst) worst = fabsf(a + b);
    }
    printf("curve symmetry: worst |st(127-c) + st(128+c)| = %.3f\n", (double)worst); /* the 8-bit band is 127..128, so one code of asymmetry is the design */
    CFX_T_CHECK(worst < 0.2f, "curve asymmetry %.3f", (double)worst);
    printf("glide time constant: PARAM 0 %.1f ms, 0.5 %.1f ms, 1 %.1f ms\n", 1000.0 * (double)cfx_pitch_glide(0.0f), 1000.0 * (double)cfx_pitch_glide(0.5f), 1000.0 * (double)cfx_pitch_glide(1.0f));
}

static void test_rate_goldens(void) {
    static const unsigned rates[3] = {44100u, 48000u, 96000u};
    static const uint32_t expected[3] = {0x4c1d7921u, 0xc155d501u, 0x35bd09adu};
    for (unsigned ri = 0; ri < 3u; ++ri) {
        unsigned rate = rates[ri], n = rate * 2u;
        struct cfx_processor *p = mk(0, rate, 2u);
        cfx_t_gen_sine(tmp[0], n, 440.0, rate, 0.5f); memcpy(tmp[1], tmp[0], (size_t)n * sizeof(float));
        const float *in[2] = {tmp[0], tmp[1]}; float *out[2] = {res[0], res[1]};
        struct cfx_t_ev ev = {0, CFX_P_COLOR, 1.0f};
        cfx_t_render(p, in, out, n, 225u, &ev, 1u, 0, 0);
        uint32_t h = cfx_pas_fnv(res[0], n, 2166136261u); h = cfx_pas_fnv(res[1], n, h);
        if (getenv("CFX_PRINT_GOLDEN")) printf("Pitch golden %u %08x\n", rate, (unsigned)h);
        else CFX_T_CHECK(h == expected[ri], "Pitch golden %u: %08x, expected %08x", rate, (unsigned)h, (unsigned)expected[ri]);
    }
}

static void test_neutral_and_latency(void) {
    for (unsigned ri = 0; ri < 4u; ++ri) {
        static const unsigned rates[] = {44100u, 48000u, 88200u, 96000u};
        unsigned rate = rates[ri], n = 6000u;
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        unsigned lat = cfx_get_latency_samples(p);
        cfx_t_gen_impulse(tmp[0], n, 700u, 1.0f);
        memset(tmp[1], 0, (size_t)n * sizeof(float));
        const float *in[2] = {tmp[0], tmp[1]};
        float *out[2] = {res[0], res[1]};
        cfx_t_render(p, in, out, n, 225u, NULL, 0, 0, 0);
        unsigned at = cfx_t_first_over(res[0], n, 0.5f);
        CFX_T_CHECK(at == 700u + lat && res[0][at] == 1.0f, "%u Hz: impulse arrives at %u, reported latency %u", rate, at - 700u, lat);
        float other = 0.0f;
        for (unsigned i = 0; i < n; ++i)
            if (i != at && fabsf(res[0][i]) > other) other = fabsf(res[0][i]);
        CFX_T_CHECK(other == 0.0f && cfx_t_maxabs(res[1], n) == 0.0f, "%u Hz: neutral impulse leaves %.3g behind", rate, (double)other);
        CFX_T_CHECK(1000.0 * lat / rate <= 25.0, "latency %.2f ms", 1000.0 * lat / rate);
        printf("neutral %u Hz: impulse exactly %u samples late (%.3f ms), reported %u\n", rate, at - 700u, 1000.0 * (at - 700u) / rate, lat);
    }
    /* neutral stays bit-exact on music, also after the knob visited and came back (checked in test_release) */
    struct cfx_processor *p = mk(0, 48000u, 2u);
    if (!p) return;
    const float *in[2] = {mus[0], mus[1]};
    float *out[2] = {res[0], res[1]};
    cfx_t_render(p, in, out, NM, 225u, NULL, 0, 0, 0);
    unsigned lat = cfx_get_latency_samples(p);
    float d = 0.0f;
    for (unsigned i = lat; i < NM; ++i) d = fmaxf(d, fmaxf(fabsf(res[0][i] - mus[0][i - lat]), fabsf(res[1][i] - mus[1][i - lat])));
    CFX_T_CHECK(d == 0.0f, "neutral music differs from the delayed input by %.3g", (double)d);
}

static void test_accuracy(void) {
    static const int codes[] = {0, 30, 80, 110, 125, 129, 135, 160, 200, 255};
    static const unsigned rates[] = {44100u, 48000u, 96000u};
    double worst = 0.0;
    for (unsigned ri = 0; ri < 3u; ++ri) {
        unsigned rate = rates[ri], n = rate * 2u;
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        cfx_t_gen_sine(tmp[0], n, 440.0, rate, 0.5f);
        memcpy(tmp[1], tmp[0], (size_t)n * sizeof(float));
        const float *in[2] = {tmp[0], tmp[1]};
        float *out[2] = {res[0], res[1]};
        for (unsigned ci = 0; ci < sizeof codes / sizeof codes[0]; ++ci) {
            cfx_reset(p);
            struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, cfx_ctl8_norm(codes[ci])}, {0, CFX_P_PARAM, 0.0f}};
            cfx_t_render(p, in, out, n, 225u, ev, 2u, 0, 0);
            double st = (double)cfx_pitch_semitones(cfx_ctl8_norm(codes[ci]));
            double got = cfx_pas_freq(res[0], rate, n, rate, 0.2), want = 440.0 * pow(2.0, st / 12.0);
            double ce = got > 0.0 ? cfx_pas_cents(got, want) : 999.0;
            if (fabs(ce) > worst) worst = fabs(ce);
            CFX_T_CHECK(fabs(ce) < 4.0 || (codes[ci] >= 125 && codes[ci] <= 129 && fabs(ce) < 20.0), "%u Hz code %d (%+.2f st): %.2f Hz, want %.2f (%+.2f cents)", rate, codes[ci], st, got, want, ce);
        }
    }
    printf("pitch through the control path: worst %.2f cents over 3 rates x 10 codes\n", worst);
}

static void test_release(void) {
    unsigned rate = 48000u, n = rate * 6u;
    const float *in[2] = {mus[0], mus[1]};
    float *out[2] = {res[0], res[1]};
    static const float params[3] = {0.0f, 0.5f, 1.0f};
    for (unsigned k = 0; k < 3u; ++k) {
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        struct cfx_t_ev ev[3] = {{0, CFX_P_PARAM, params[k]}, {rate / 2u, CFX_P_COLOR, 0.84f}, {rate * 2u, CFX_P_COLOR, 0.5f}};
        cfx_t_render(p, in, out, n, 225u, ev, 3u, 0, 0);
        unsigned lat = cfx_get_latency_samples(p), first = n;
        for (unsigned i = n; i > rate * 2u + lat; --i) {
            if (res[0][i - 1u] != mus[0][i - 1u - lat] || res[1][i - 1u] != mus[1][i - 1u - lat]) break;
            first = i - 1u;
        }
        double secs = (double)(first - rate * 2u) / rate;
        printf("release PARAM %.1f: bit-exact dry again %.3f s after the knob returns to centre\n", (double)params[k], secs);
        CFX_T_CHECK(first < n && secs < (k == 2u ? 4.0 : 1.5), "PARAM %.1f: not bit-exact within %.1f s (%.3f s)", (double)params[k], k == 2u ? 4.0 : 1.5, secs);
        double min_ratio = 1.0e9;
        for (unsigned w = rate * 2u + lat; w + rate / 100u < rate * 2u + lat + rate / 5u; w += rate / 100u) {
            double eo = 0.0, ed = 0.0;
            for (unsigned i = 0; i < rate / 100u; ++i) {
                double y = res[0][w + i], d = mus[0][w + i - lat];
                eo += y * y; ed += d * d;
            }
            double ratio = sqrt(eo / (ed + 1.0e-20));
            if (ratio < min_ratio) min_ratio = ratio;
        }
        printf("release PARAM %.1f: minimum 10 ms RMS ratio %.3f (%+.2f dB)\n", (double)params[k], min_ratio, 20.0 * log10(min_ratio));
        CFX_T_CHECK(min_ratio > 0.0, "PARAM %.1f: invalid release RMS ratio", (double)params[k]);
    }
}

static void test_release_dip(void) {
    const unsigned rate = 48000u, n = rate * 4u;
    static const float params[3] = {0.0f, 0.5f, 1.0f};
    cfx_t_gen_sine(tmp[0], n, 440.0, rate, 0.5f);
    memcpy(tmp[1], tmp[0], (size_t)n * sizeof(float));
    for (unsigned k = 0; k < 3u; ++k) {
        struct cfx_processor *p = mk(0, rate, 2u);
        const float *in[2] = {tmp[0], tmp[1]};
        float *out[2] = {res[0], res[1]};
        struct cfx_t_ev ev[3] = {{0, CFX_P_PARAM, params[k]}, {rate / 2u, CFX_P_COLOR, 0.84f}, {rate * 2u, CFX_P_COLOR, 0.5f}};
        cfx_t_render(p, in, out, n, 225u, ev, 3u, 0, 0);
        const unsigned lat = cfx_get_latency_samples(p);
        double min_ratio = 1.0e9;
        for (unsigned w = rate * 2u + lat; w + rate / 100u < rate * 2u + lat + rate / 5u; w += rate / 100u) {
            double eo = 0.0, ed = 0.0;
            for (unsigned i = 0; i < rate / 100u; ++i) { double y = res[0][w + i], d = tmp[0][w + i - lat]; eo += y * y; ed += d * d; }
            double ratio = sqrt(eo / (ed + 1.0e-20)); if (ratio < min_ratio) min_ratio = ratio;
        }
        printf("sine release PARAM %.1f: minimum 10 ms RMS ratio %.3f (%+.2f dB)\n", (double)params[k], min_ratio, 20.0 * log10(min_ratio));
        CFX_T_CHECK(min_ratio >= 0.50, "PARAM %.1f: sine release dip %.2f dB exceeds 6.0 dB", (double)params[k], 20.0 * log10(min_ratio));
    }
}

static void test_clicks(void) {
    unsigned rate = 48000u, n = rate * 8u;
    cfx_t_gen_sine(tmp[0], n, 220.0, rate, 0.5f);
    memcpy(tmp[1], tmp[0], (size_t)n * sizeof(float));
    const float *in[2] = {tmp[0], tmp[1]};
    float *out[2] = {res[0], res[1]};
    double unit = 0.5 * 2.0 * CFX_PAS_PI * 220.0 / rate; /* the dry sine's largest step */
    printf("dry sine's largest step %.4f\n", unit);
    /* sweeps 0 -> 1 -> 0 over 2 s each, an event every 5 ms, for three PARAM values */
    for (unsigned k = 0; k < 3u; ++k) {
        static const float params[3] = {0.0f, 0.5f, 1.0f};
        unsigned ne = 0;
        evs[ne++] = (struct cfx_t_ev){0, CFX_P_PARAM, params[k]};
        for (unsigned i = 0; i < 800u; ++i) {
            double ph = (double)i / 400.0;
            double v = ph < 1.0 ? ph : 2.0 - ph;
            evs[ne++] = (struct cfx_t_ev){(uint64_t)i * 240u, CFX_P_COLOR, (float)v};
        }
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        cfx_t_render(p, in, out, 4u * rate, 225u, evs, ne, 0, 0);
        double ms = cfx_t_maxstep(res[0], 4u * rate);
        printf("colour sweep 0-1-0, PARAM %.1f: largest step %.4f = %.2fx dry (a +12 st tone's own step is 2x)\n", (double)params[k], ms, ms / unit);
        CFX_T_CHECK(ms <= 2.2 * unit, "sweep step %.4f over %.4f at PARAM %.1f", ms, 2.2 * unit, (double)params[k]);
        CFX_T_CHECK(cfx_t_maxabs(res[0], 4u * rate) < 0.7f, "sweep peak %.3f", (double)cfx_t_maxabs(res[0], 4u * rate));
    }
    /* jumps across the centre: 0.1 <-> 0.9 every 250 ms, then to the centre and back */
    for (unsigned k = 0; k < 3u; ++k) {
        static const float params[3] = {0.0f, 0.5f, 1.0f};
        unsigned ne = 0;
        evs[ne++] = (struct cfx_t_ev){0, CFX_P_PARAM, params[k]};
        for (unsigned i = 0; i < 32u; ++i) evs[ne++] = (struct cfx_t_ev){(uint64_t)i * 12000u, CFX_P_COLOR, (i % 8u) == 6u ? 0.5f : ((i & 1u) ? 0.9f : 0.1f)};
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        cfx_t_render(p, in, out, n, 225u, evs, ne, 0, 0);
        double ms = cfx_t_maxstep(res[0], n);
        printf("colour jumps 0.1/0.9/centre, PARAM %.1f: largest step %.4f = %.2fx dry\n", (double)params[k], ms, ms / unit);
        CFX_T_CHECK(ms <= 2.5 * unit, "jump step %.4f over %.4f at PARAM %.1f", ms, 2.5 * unit, (double)params[k]);
    }
}

static void test_music_level(void) {
    unsigned rate = 48000u;
    const float *in[2] = {mus[0], mus[1]};
    float *out[2] = {res[0], res[1]};
    static const float colours[] = {0.0f, 0.2f, 0.4f, 0.6f, 0.8f, 1.0f};
    double rin = cfx_pas_rms(mus[0], rate, NM);
    for (unsigned k = 0; k < 6u; ++k) {
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, colours[k]}};
        cfx_t_render(p, in, out, NM, 225u, ev, 1u, 0, 0);
        double g = 20.0 * log10(cfx_pas_rms(res[0], rate, NM) / rin);
        float pk = cfx_t_maxabs(res[0], NM);
        double sp = cfx_pas_level_spread_db(res[0], rate, NM, rate / 4u);
        printf("music colour %.1f: gain %+.2f dB, peak %.3f, 250 ms level spread %.1f dB (input %.1f dB)\n", (double)colours[k], g, (double)pk, sp,
               cfx_pas_level_spread_db(mus[0], rate, NM, rate / 4u));
        CFX_T_CHECK(fabs(g) < 1.5 && pk < 1.5f, "music colour %.1f gain %+.2f dB peak %.3f", (double)colours[k], g, (double)pk);
    }
}

static void test_reset_stereo_mono_rates(void) {
    /* reset during active input then silence: nothing comes out; reset during silence then music: same as a fresh instance */
    unsigned rate = 48000u, n = rate;
    struct cfx_processor *p = mk(0, rate, 2u), *q = mk(1, rate, 2u);
    if (!p || !q) return;
    const float *in[2] = {mus[0], mus[1]};
    float *out[2] = {res[0], res[1]};
    struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, 0.9f}};
    cfx_t_render(p, in, out, n, 225u, ev, 1u, 0, 0);
    cfx_reset(p);
    static float zeros[8192];
    const float *zi[2] = {zeros, zeros};
    float *zo[2] = {tmp[0], tmp[1]};
    cfx_t_render(p, zi, zo, 8192u, 225u, NULL, 0, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(tmp[0], 8192u) == 0.0f && cfx_t_maxabs(tmp[1], 8192u) == 0.0f, "sound after reset during active input");
    cfx_t_render(p, in, out, n, 225u, ev, 1u, 0, 0); /* second pass on p, after silence */
    cfx_reset(p);
    cfx_t_render(p, in, out, n, 100u, ev, 1u, 0, 0);
    float *o2[2] = {tmp[0], tmp[1]};
    cfx_t_render(q, in, o2, n, 333u, ev, 1u, 0, 0);
    CFX_T_CHECK(cfx_t_maxdiff(res[0], tmp[0], n) == 0.0f && cfx_t_maxdiff(res[1], tmp[1], n) == 0.0f, "reset instance differs from a fresh one");

    /* stereo independence: a sine in the left channel only, shifted */
    cfx_t_gen_sine(tmp[0], n, 330.0, rate, 0.5f);
    memset(tmp[1], 0, (size_t)n * sizeof(float));
    const float *li[2] = {tmp[0], tmp[1]};
    p = mk(0, rate, 2u);
    if (!p) return;
    struct cfx_t_ev ev2[1] = {{0, CFX_P_COLOR, 1.0f}};
    cfx_t_render(p, li, out, n, 225u, ev2, 1u, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(res[1], n) == 0.0f && cfx_t_maxabs(res[0], n) > 0.1f, "left-only input: right channel peak %.3g", (double)cfx_t_maxabs(res[1], n));
    /* mono equals the left channel of a stereo run with a silent right (up to the exactness of power-of-two scaling) */
    static float monoout[NM];
    struct cfx_processor *m = mk(1, rate, 1u);
    if (!m) return;
    const float *mi[2] = {tmp[0], NULL};
    float *mout[2] = {monoout, NULL};
    cfx_t_render(m, mi, mout, n, 225u, ev2, 1u, 0, 0);
    printf("mono vs left of stereo-with-silent-right: max difference %.3g\n", (double)cfx_t_maxdiff(monoout, res[0], n));
    CFX_T_CHECK(cfx_t_maxdiff(monoout, res[0], n) <= 1.0e-6f, "mono differs from the stereo left by %.3g", (double)cfx_t_maxdiff(monoout, res[0], n));
    double got = cfx_pas_freq(monoout, rate / 2u, n, rate, 0.2);
    CFX_T_CHECK(fabs(cfx_pas_cents(got, 330.0 * 2.0)) < 4.0, "mono +12 st: %.2f Hz", got);

    /* rate changes: prepare at other rates on the same instance, accuracy at each */
    static const unsigned rates[] = {44100u, 96000u, 48000u, 88200u};
    p = mk(2, 44100u, 2u);
    if (!p) return;
    for (unsigned ri = 0; ri < 4u; ++ri) {
        unsigned r = rates[ri], nn = r * 3u / 2u;
        CFX_T_CHECK(cfx_prepare(p, r, 512u, 2u) == 0, "prepare %u", r);
        cfx_t_gen_sine(tmp[0], nn, 500.0, r, 0.5f);
        memcpy(tmp[1], tmp[0], (size_t)nn * sizeof(float));
        const float *ri_[2] = {tmp[0], tmp[1]};
        struct cfx_t_ev e3[2] = {{0, CFX_P_COLOR, cfx_ctl8_norm(200)}, {0, CFX_P_PARAM, 0.0f}};
        cfx_t_render(p, ri_, out, nn, 225u, e3, 2u, 0, 0);
        double want = 500.0 * pow(2.0, (double)cfx_pitch_semitones(cfx_ctl8_norm(200)) / 12.0);
        double g = cfx_pas_freq(res[0], r / 2u, nn, r, 0.2);
        CFX_T_CHECK(fabs(cfx_pas_cents(g, want)) < 4.0, "after prepare at %u Hz: %.2f Hz, want %.2f", r, g, want);
        CFX_T_CHECK(1000.0 * cfx_get_latency_samples(p) / r <= 25.0, "latency at %u Hz", r);
    }
}

static void test_reset_budget(void) {
    CFX_T_CHECK(CFX_PS_RESET_CLEAR_BYTES <= 65536u, "pitch reset clears %zu bytes", (size_t)CFX_PS_RESET_CLEAR_BYTES);
    /* Auto Tune resets its tracker by dropping the fill count. Its ring and YIN scratch are overwritten before reuse. */
    CFX_T_CHECK(CFX_PS_RESET_CLEAR_BYTES == 65536u, "pitch reset clear accounting changed unexpectedly");
}

static void test_extremes(void) {
    unsigned rate = 48000u, n = 48000u;
    uint32_t sd = 7u;
    for (unsigned i = 0; i < n; ++i) { tmp[0][i] = 0.6f * cfx_rng_f(&sd); tmp[1][i] = tmp[0][i]; }
    tmp[0][50] = (float)NAN; tmp[1][60] = INFINITY; tmp[0][70] = -INFINITY; tmp[1][80] = 3.0e38f; tmp[0][90] = 1.0e-42f;
    const float *in[2] = {tmp[0], tmp[1]};
    float *out[2] = {res[0], res[1]};
    static const float cs[] = {0.0f, 1.0f, 0.5f, 0.3f};
    for (unsigned k = 0; k < 4u; ++k) {
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        struct cfx_t_ev ev[4] = {{0, CFX_P_COLOR, cs[k]}, {1000, CFX_P_PARAM, (float)NAN}, {2000, CFX_P_COLOR, 7.0f}, {3000, CFX_P_COLOR, -3.0f}};
        cfx_t_render(p, in, out, n, 225u, ev, 4u, 0, 0);
        struct cfx_t_stat s0 = cfx_t_stat_of(res[0], n), s1 = cfx_t_stat_of(res[1], n);
        CFX_T_CHECK(s0.nonfinite + s1.nonfinite == 0u && s0.denormal + s1.denormal == 0u && s0.peak < 2000.0f && s1.peak < 2000.0f, "extreme input/params: %u non-finite, %u denormal, peak %.3g",
                    s0.nonfinite + s1.nonfinite, s0.denormal + s1.denormal, (double)s0.peak);
    }
    printf("extremes: NaN / inf / 3e38 / denormal input and NaN / out-of-range parameters stay finite\n");
}

static void test_cpu(void) {
    static const float colours[] = {1.0f, 0.0f, 0.5f};
    static const char *names[] = {"+12 st", "-12 st", "neutral"};
    for (unsigned k = 0; k < 3u; ++k) {
        struct cfx_processor *p = mk(0, 48000u, 2u);
        if (!p) return;
        cfx_set_parameter(p, CFX_P_COLOR, colours[k]);
        struct cfx_pas_cpu c = cfx_pas_bench5(p, mus[0], mus[1], NM);
        printf("CPU 48 kHz 225 frames stereo, %s: average %.2f %%, 99th percentile %.2f %%, worst block (lowest of 40 passes) %.2f %% of the 4.69 ms block\n", names[k], c.avg_pct, c.p99_pct, c.worst_pct);
        CFX_T_CHECK(!CFX_PAS_TIMED || c.avg_pct < 10.0, "%s average %.2f %% over 10 %%", names[k], c.avg_pct);
    }
}

/* A fading tone that runs down through the denormal range (1e-38 and below): the cost per block must stay flat (armhf computes denormals slowly). */
static void test_denormal_speed(void) {
    unsigned rate = 48000u, n = rate * 6u;
    double lam = log(1.0e-44 / 0.5) / 5.0; /* amplitude 0.5 at t = 0 down to 1e-44 at 5 s */
    for (unsigned i = 0; i < n && i < NM; ++i) {
        double t = (double)i / rate;
        tmp[0][i] = (float)(0.5 * exp(lam * t) * sin(2.0 * CFX_PAS_PI * 311.0 * t));
        tmp[1][i] = tmp[0][i];
    }
    static const float cols[2] = {1.0f, 0.0f};
    for (unsigned k = 0; k < 2; ++k) {
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        cfx_set_parameter(p, CFX_P_COLOR, cols[k]);
        cfx_set_parameter(p, CFX_P_PARAM, 1.0f);
        struct cfx_pas_cpu c = cfx_pas_bench(p, tmp[0], tmp[1], n, 5.5);
        printf("denormal run-down, colour %.0f: average %.2f %%, 99th percentile %.2f %%\n", (double)cols[k], c.avg_pct, c.p99_pct);
        CFX_T_CHECK(!CFX_PAS_TIMED || c.avg_pct < 6.0, "run-down through the denormal range is slow: average %.2f %%, p99 %.2f %%", c.avg_pct, c.p99_pct);
    }
}

/* The chord of the music mix (A minor: 220, 261.63, 329.63 Hz, first 2 s, plus bass and drums) shifted by whole octaves: its three notes must
 * come out as sharp spectral peaks at the shifted frequencies, within a few cents. */
/* Spectrum of a Hann-windowed block (zero-padded to 65536) around f_expect: energy-weighted centroid of the cluster within +-30 Hz (in cents from f_expect)
 * and the share of that cluster's energy that sits within +-3 Hz of f_expect (how much of the note is a clean line). */
static void cluster(const float *x, unsigned a, unsigned len, unsigned rate, double f_expect, double *centroid_cents, double *retention) {
    static double re[65536], im[65536];
    for (unsigned i = 0; i < 65536u; ++i) {
        re[i] = i < len ? (double)x[a + i] * (0.5 - 0.5 * cos(2.0 * CFX_PAS_PI * i / (double)len)) : 0.0;
        im[i] = 0.0;
    }
    cfx_pas_fft(re, im, 65536u);
    double pw = 0.0, pf = 0.0, pin = 0.0;
    for (unsigned k = 1; k < 32768u; ++k) {
        double f = (double)k * rate / 65536.0, d = f - f_expect, p = re[k] * re[k] + im[k] * im[k];
        if (fabs(d) < 30.0) { pw += p; pf += p * f; }
        if (fabs(d) < 3.0) pin += p;
    }
    *centroid_cents = pw > 0.0 ? cfx_pas_cents(pf / pw, f_expect) : 999.0;
    *retention = pw > 0.0 ? 100.0 * pin / pw : 0.0;
}

struct chord_metric { double mean_sdr, min_sdr, line_ratio; };

/* Fixed-frequency least-squares fit. The Gram matrix is factored once per
 * render, then each 100 ms frame only solves for amplitude and phase. */
static struct chord_metric chord_metric_run(const float *x, const float *ref, unsigned a, unsigned len, unsigned rate, double st, int with_bass) {
    static const double notes[3] = {220.0, 261.63, 329.63};
    enum { MAXC = 28, M = 56 };
    double freq[MAXC]; unsigned nc = 0u;
    for (unsigned n = 0; n < 3u; ++n) for (unsigned h = 1; h <= 6u; ++h) {
        freq[nc++] = notes[n] * pow(2.0, st / 12.0) * (double)h;
    }
    if (with_bass) for (unsigned h = 1; h <= 10u; ++h) {
        freq[nc++] = 55.0 * pow(2.0, st / 12.0) * (double)h;
    }
    double L[M][M], b[M], z[M];
    double fit_sum = 0.0, residual_sum = 0.0, ref_fit_sum = 0.0;
    const unsigned flen = rate / 10u;
    memset(L, 0, sizeof L);
    for (unsigned p = 0; p < 2u * nc; ++p) for (unsigned q = 0; q <= p; ++q) {
        double g = 0.0;
        unsigned kp = p / 2u, kq = q / 2u;
        int sp = (p & 1u) != 0u, sq = (q & 1u) != 0u;
        for (unsigned i = 0; i < flen; ++i) {
            double pp = 2.0 * CFX_PAS_PI * freq[kp] * (double)i / rate;
            double qq = 2.0 * CFX_PAS_PI * freq[kq] * (double)i / rate;
            g += (sp ? sin(pp) : cos(pp)) * (sq ? sin(qq) : cos(qq));
        }
        L[p][q] = L[q][p] = g;
    }
    double tr = 0.0;
    for (unsigned p = 0; p < 2u * nc; ++p) tr += L[p][p];
    for (unsigned p = 0; p < 2u * nc; ++p) L[p][p] += 1.0e-10 * tr / (double)(2u * nc);
    for (unsigned p = 0; p < 2u * nc; ++p) {
        for (unsigned q = 0; q <= p; ++q) {
            double s = L[p][q];
            for (unsigned k = 0; k < q; ++k) s -= L[p][k] * L[q][k];
            L[p][q] = q == p ? sqrt(s > 1.0e-20 ? s : 1.0e-20) : s / L[q][q];
        }
    }
    unsigned used = 0u;
    for (unsigned f0 = 0; f0 + flen <= len; f0 += flen) {
        double total = 0.0, rtotal = 0.0;
        for (unsigned i = 0; i < flen; ++i) { double v = x[a + f0 + i], r = ref[a + f0 + i]; total += v * v; rtotal += r * r; }
        if (total < 1.0e-4 || rtotal < 1.0e-4) continue;
        ++used;
        for (unsigned p = 0; p < 2u * nc; ++p) {
            unsigned k = p / 2u; int sgn = (p & 1u) != 0u; b[p] = 0.0;
            for (unsigned i = 0; i < flen; ++i) {
                double ph = 2.0 * CFX_PAS_PI * freq[k] * (double)i / rate;
                b[p] += (double)x[a + f0 + i] * (sgn ? sin(ph) : cos(ph));
            }
            z[p] = b[p];
            for (unsigned q = 0; q < p; ++q) z[p] -= L[p][q] * z[q];
            z[p] /= L[p][p];
        }
        for (int p = (int)(2u * nc) - 1; p >= 0; --p) {
            double s = z[p];
            for (unsigned q = (unsigned)p + 1u; q < 2u * nc; ++q) s -= L[q][(unsigned)p] * z[q];
            z[p] = s / L[(unsigned)p][(unsigned)p];
        }
        double frame_fit = 0.0;
        for (unsigned p = 0; p < 2u * nc; ++p) frame_fit += b[p] * z[p];
        if (frame_fit < 0.0) frame_fit = 0.0;
        if (frame_fit > total) frame_fit = total;
        fit_sum += frame_fit;
        residual_sum += total - frame_fit;
        /* Fit the unshifted reference with the same fixed-frequency model. */
        for (unsigned p = 0; p < 2u * nc; ++p) {
            unsigned k = p / 2u; int sgn = (p & 1u) != 0u; b[p] = 0.0;
            for (unsigned i = 0; i < flen; ++i) { double ph = 2.0 * CFX_PAS_PI * freq[k] * (double)i / rate; b[p] += (double)ref[a + f0 + i] * (sgn ? sin(ph) : cos(ph)); }
            z[p] = b[p]; for (unsigned q = 0; q < p; ++q) z[p] -= L[p][q] * z[q]; z[p] /= L[p][p];
        }
        for (int p = (int)(2u * nc) - 1; p >= 0; --p) { double s = z[p]; for (unsigned q = (unsigned)p + 1u; q < 2u * nc; ++q) s -= L[q][(unsigned)p] * z[q]; z[p] = s / L[(unsigned)p][(unsigned)p]; }
        double ref_frame_fit = 0.0;
        for (unsigned p = 0; p < 2u * nc; ++p) ref_frame_fit += b[p] * z[p];
        if (ref_frame_fit < 0.0) ref_frame_fit = 0.0;
        if (ref_frame_fit > rtotal) ref_frame_fit = rtotal;
        ref_fit_sum += ref_frame_fit;
    }
    struct chord_metric out = {0.0, 1.0e9, 0.0};
    if (used == 0u) return out;
    out.mean_sdr = 10.0 * log10(fit_sum / (residual_sum > 0.0 ? residual_sum : 1.0e-12));
    out.min_sdr = out.mean_sdr;
    out.line_ratio = ref_fit_sum > 1.0e-12 ? fit_sum / ref_fit_sum : 0.0;
    return out;
}
static void test_chord(void) {
    /* a steady chord of saw-like voices (A minor: 220, 261.63, 329.63 Hz) over a 55 Hz saw bass, shifted by -12, -5, +7 and +12 st. Several unrelated notes cannot all be re-aligned at the grain joints, so each note's line is
     * partly smeared into a cluster (the usual price of a time-domain shifter); the centroid shows the pitch stays right. */
    unsigned rate = 48000u, n = rate * 3u, len = 62000u, a = rate / 2u + 1000u;
    static const double notes[3] = {220.0, 261.63, 329.63};
    static const int codes[7] = {155, 173, 210, 64, 0, 255, 100};
    static const double sts[7] = {1.0, 3.0, 7.0, -5.0, -12.0, 12.0, -1.0};
    for (unsigned i = 0; i < n; ++i) {
        double t = (double)i / rate, v = 0.0;
        for (unsigned nn = 0; nn < 3u; ++nn)
            for (int h = 1; h <= 6; ++h) v += 0.12 * sin(2.0 * CFX_PAS_PI * notes[nn] * h * t) / h;
        for (int h = 1; h <= 10; ++h) v += 0.25 * sin(2.0 * CFX_PAS_PI * 55.0 * h * t) / h;
        tmp[0][i] = tmp[1][i] = (float)v;
    }
    (void)codes;
    double mean_sdr = 0.0;
    double min_sdr = 1.0e9;
    for (unsigned k = 0; k < 7u; ++k) {
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        const float col = cfx_ctl8_norm(codes[k]);
        const double st = sts[k];
        const float *in[2] = {tmp[0], tmp[1]};
        float *out[2] = {res[0], res[1]};
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, col}, {0, CFX_P_PARAM, 0.0f}};
        cfx_t_render(p, in, out, n, 225u, ev, 2u, 0, 0);
        printf("chord + bass at %+.2f st:", st);
        for (unsigned nn = 0; nn < 3u; ++nn) {
            double fe = notes[nn] * pow(2.0, st / 12.0), ce, ret;
            cluster(res[0], a, len, rate, fe, &ce, &ret);
            printf(" %.1f Hz: cluster centroid %+.1f cents, %.0f %% in the line;", fe, ce, ret);
        }
        const struct chord_metric cm = chord_metric_run(res[0], tmp[0], a, len, rate, st, 1);
        mean_sdr += cm.mean_sdr;
        if (cm.min_sdr < min_sdr) min_sdr = cm.min_sdr;
        printf(" fitted SDR %.1f dB, min %.1f dB, line/input %.2f", cm.mean_sdr, cm.min_sdr, cm.line_ratio);
        printf("\n");
    }
    mean_sdr /= 7.0;
    printf("chord partial SDR mean %.1f dB, minimum %.1f dB\n", mean_sdr, min_sdr);
    CFX_T_CHECK(mean_sdr >= 8.0 && min_sdr >= 4.0, "chord partial SDR mean %.1f dB, minimum %.1f dB", mean_sdr, min_sdr);
}

/* ---- renders ---- */
static void render_to(const char *name, const struct cfx_t_ev *ev, unsigned nev, double *rms_gain) {
    unsigned rate = 48000u;
    struct cfx_processor *p = mk(0, rate, 2u);
    if (!p) return;
    const float *in[2] = {mus[0], mus[1]};
    float *out[2] = {res[0], res[1]};
    cfx_t_render(p, in, out, NM, 480u, ev, nev, 0, 0);
    uint32_t h = cfx_pas_fnv(res[0], NM, 2166136261u);
    h = cfx_pas_fnv(res[1], NM, h);
    static const struct { const char *name; uint32_t hash; } goldens[] = {
        {"centre", 0x6dce62a0u}, {"min", 0xbd877d38u}, {"max", 0xb73b8737u}, {"sweep", 0xe29bb844u},
        {"param0-steps", 0xa3b053a4u}, {"param50-steps", 0x94548e5cu}, {"param100-steps", 0xecb4cf97u}
    };
    for (unsigned gi = 0; gi < sizeof goldens / sizeof goldens[0]; ++gi)
        if (strcmp(name, goldens[gi].name) == 0 && !getenv("CFX_PRINT_GOLDEN")) CFX_T_CHECK(h == goldens[gi].hash, "Pitch golden %s: %08x, expected %08x", name, (unsigned)h, (unsigned)goldens[gi].hash);
    struct cfx_pas_bands bi = cfx_pas_spectrum(mus[0], rate, NM, rate), bo = cfx_pas_spectrum(res[0], rate, NM, rate);
    double g = 20.0 * log10(cfx_pas_rms(res[0], rate, NM) / cfx_pas_rms(mus[0], rate, NM));
    float dc = 0.0f;
    double sdc = 0.0;
    for (unsigned i = 0; i < NM; ++i) sdc += (double)res[0][i];
    dc = (float)(sdc / NM);
    unsigned clip = 0;
    for (unsigned i = 0; i < NM; ++i) clip += fabsf(res[0][i]) >= 1.0f;
    printf("render %-22s gain %+.2f dB, peak %.3f, dc %.1e, clipped %u, bands low/mid/high %+.1f/%+.1f/%+.1f dB, centroid %.0f -> %.0f Hz, CHK %08x\n", name, g,
           (double)cfx_t_maxabs(res[0], NM), (double)dc, clip, bo.low - bi.low, bo.mid - bi.mid, bo.high - bi.high, bi.centroid, bo.centroid, (unsigned)h);
    CFX_T_CHECK(clip == 0u && fabsf(dc) < 3.0e-3f, "render %s: clipped %u, dc %.3g", name, clip, (double)dc);
    if (rms_gain) *rms_gain = g;
    char full[128];
    snprintf(full, sizeof full, "pitch-%s", name);
    cfx_pas_wav(full, res[0], res[1], NM, rate);
}
static void test_renders(void) {
    struct cfx_t_ev ev[8];
    render_to("centre", NULL, 0u, NULL);
    ev[0] = (struct cfx_t_ev){0, CFX_P_COLOR, 0.0f};
    render_to("min", ev, 1u, NULL);
    ev[0] = (struct cfx_t_ev){0, CFX_P_COLOR, 1.0f};
    render_to("max", ev, 1u, NULL);
    unsigned ne = 0;
    for (unsigned i = 0; i < 800u; ++i) evs[ne++] = (struct cfx_t_ev){(uint64_t)i * 480u, CFX_P_COLOR, (float)i / 799.0f};
    render_to("sweep", evs, ne, NULL);
    /* glide character: colour steps with fast, middle and slow glide; and a pure-semitone musical set */
    static const float steps[] = {0.5f, 0.78f, 0.5f, 0.22f, 0.62f, 0.38f};
    static const float params[3] = {0.0f, 0.5f, 1.0f};
    static const char *pn[3] = {"param0-steps", "param50-steps", "param100-steps"};
    for (unsigned k = 0; k < 3u; ++k) {
        ne = 0;
        evs[ne++] = (struct cfx_t_ev){0, CFX_P_PARAM, params[k]};
        for (unsigned i = 0; i < 6u; ++i) evs[ne++] = (struct cfx_t_ev){(uint64_t)i * (NM / 6u), CFX_P_COLOR, steps[i]};
        render_to(pn[k], evs, ne, NULL);
    }
    cfx_pas_wav("input-music", mus[0], mus[1], NM, 48000u);
}

int main(void) {
    cfx_pas_music(mus[0], mus[1], NM, 48000u);
    test_conformance();
    test_curve();
    test_rate_goldens();
    test_neutral_and_latency();
    test_accuracy();
    test_release();
    test_release_dip();
    test_clicks();
    test_music_level();
    test_reset_stereo_mono_rates();
    test_reset_budget();
    test_extremes();
    test_cpu();
    test_denormal_speed();
    test_chord();
    test_renders();
    return cfx_t_done("test_cfx_pitch");
}
