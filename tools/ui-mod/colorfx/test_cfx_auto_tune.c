/* Tests of Auto Tune (cfx_auto_tune.h): conformance, note snapping and scales, neutral transparency, corrected pitch error in
 * cents on sines and on a detuned melody, convergence time against PARAM, silence / noise / quiet / drum loops left alone,
 * polyphonic music without jumps, hold through gaps, reset, stereo, mono, rate changes, extremes, CPU and listening renders
 * (set CFX_LISTEN_DIR to write them). */
#define _POSIX_C_SOURCE 200112L
#include "cfx_pitchat_stim.h"

#define NM 384000u /* 8 s at 48 kHz */
static float mus[2][NM], mel[2][NM], res[2][NM], tmp[2][NM];
static float trace_st[NM / 64u + 4u];
static struct cfx_t_ev evs[2048];

static struct cfx_processor *mk(unsigned slot, unsigned rate, unsigned ch) { return cfx_t_make(CFX_AUTO_TUNE, slot, rate, ch); }
static struct cfx_auto_tune *at_of(struct cfx_processor *p) { return (struct cfx_auto_tune *)p; }

static float expected_amount_code(unsigned code) {
    if (code == 127u || code == 128u) return 0.0f;
    float b = code < 127u ? ((float)(127u - code) / 127.0f) : ((float)(code - 128u) / 127.0f);
    return b >= 0.7f ? 1.0f : b / 0.7f;
}

/* Renders in 64-frame blocks (events applied at block starts) and records the shifter's semitone value after each block. */
static void run_trace(struct cfx_processor *p, const float *l, const float *r, float *ol, float *orr, unsigned n, const struct cfx_t_ev *ev, unsigned nev) {
    unsigned e = 0, k = 0;
    for (unsigned pos = 0; pos < n; pos += 64u) {
        while (e < nev && ev[e].at <= pos) { cfx_set_parameter(p, ev[e].id, ev[e].v); ++e; }
        unsigned m = n - pos < 64u ? n - pos : 64u;
        const float *ip[2] = {l + pos, r ? r + pos : NULL};
        float *op[2] = {ol + pos, orr ? orr + pos : NULL};
        cfx_process(p, ip, op, m);
        trace_st[k++] = at_of(p)->amount.y * at_of(p)->corr.y;
    }
}

static void test_conformance(void) {
    struct cfx_t_opts o = cfx_t_opts_default();
    o.neutral_centre = 1;
    o.neutral_tol = 0.0f;
    o.latency_max = 2048u;
    cfx_t_conformance(CFX_AUTO_TUNE, &o);
}

static void test_units(void) {
    for (unsigned code = 0u; code < 256u; ++code) {
        float got = cfx_at_amount(cfx_ctl8_norm((int)code));
        float want = expected_amount_code(code);
        CFX_T_CHECK(fabsf(got - want) < 1.0e-6f, "amount code %u: %.7f, expected %.7f", code, (double)got, (double)want);
    }
    /* snapping */
    CFX_T_CHECK(cfx_at_snap(60.4f, 0u, cfx_at_scales[2]) == 60 && cfx_at_snap(60.6f, 0u, cfx_at_scales[2]) == 61, "chromatic snap");
    CFX_T_CHECK(cfx_at_snap(61.0f, 0u, cfx_at_scales[0]) == 60, "C major: 61.0 ties to the lower note 60");
    CFX_T_CHECK(cfx_at_snap(61.2f, 0u, cfx_at_scales[0]) == 62 && cfx_at_snap(70.0f, 0u, cfx_at_scales[0]) == 69, "C major: 61.2 -> 62, 70.0 -> 69");
    CFX_T_CHECK(cfx_at_snap(61.0f, 2u, cfx_at_scales[0]) == 61 && cfx_at_snap(60.0f, 2u, cfx_at_scales[0]) == 59, "D major: 61 is in, 60 -> 59");
    CFX_T_CHECK(cfx_at_snap(63.0f, 0u, cfx_at_scales[1]) == 63 && cfx_at_snap(64.0f, 0u, cfx_at_scales[1]) == 63, "C minor: 63 in, 64 -> 63");
    CFX_T_CHECK(cfx_at_snap(61.4f, 0u, cfx_at_scales[3]) == 60 || cfx_at_snap(61.4f, 0u, cfx_at_scales[3]) == 62, "C major pentatonic");
    CFX_T_CHECK(cfx_at_snap(66.0f, 0u, cfx_at_scales[4]) == 65 || cfx_at_snap(66.0f, 0u, cfx_at_scales[4]) == 67, "C minor pentatonic: 66 -> 65 or 67");
    CFX_T_CHECK(cfx_at_snap(3.2f, 0u, cfx_at_scales[0]) == 4 && cfx_at_snap(0.1f, 0u, cfx_at_scales[0]) == 0, "snap near MIDI 0");
    /* control mapping */
    struct cfx_processor *p = mk(0, 48000u, 2u);
    if (!p) return;
    CFX_T_CHECK(cfx_at_amount(0.5f) == 0.0f && cfx_at_amount(cfx_ctl8_norm(127)) == 0.0f && cfx_at_amount(cfx_ctl8_norm(128)) == 0.0f, "COLOR centre is not amount 0");
    CFX_T_CHECK(cfx_at_amount(0.0f) == 1.0f && cfx_at_amount(1.0f) == 1.0f, "COLOR ends are not amount 1");
    printf("amount by colour code:");
    for (int c = 128; c <= 255; c += 16) printf(" %d:%.2f", c, (double)cfx_at_amount(cfx_ctl8_norm(c)));
    printf("\nretune time constant: PARAM 0 %.0f ms, 0.5 %.1f ms, 1 %.2f ms\n", 1000.0 * (double)cfx_at_retune(0.0f), 1000.0 * (double)cfx_at_retune(0.5f), 1000.0 * (double)cfx_at_retune(1.0f));
    CFX_T_CHECK(at_of(p)->scale == 2u && at_of(p)->key == 0u && at_of(p)->tune_cents == 0.0f, "defaults are not chromatic / C / 440: scale %u key %u cents %.1f", at_of(p)->scale, at_of(p)->key, (double)at_of(p)->tune_cents);
    cfx_set_parameter(p, CFX_P_X0, 0.0f);
    cfx_set_parameter(p, CFX_P_X1, 0.5f + 1.0f / 11.0f);
    CFX_T_CHECK(at_of(p)->scale == 0u && at_of(p)->key == 1u, "X0 0 -> major, X1 one step up -> C#: scale %u key %u", at_of(p)->scale, at_of(p)->key);
    cfx_set_parameter(p, CFX_P_X2, 1.0f);
    CFX_T_CHECK(cfx_absf(at_of(p)->tune_cents - 50.0f) < 1.0e-3f, "X2 1.0 -> +50 cents");
}

static void test_rate_goldens(void) {
    static const unsigned rates[3] = {44100u, 48000u, 96000u};
    static const uint32_t expected[3] = {0xe01cb475u, 0x3100feedu, 0x00cd4fddu};
    for (unsigned ri = 0; ri < 3u; ++ri) {
        unsigned rate = rates[ri], n = rate * 2u;
        struct cfx_processor *p = mk(0, rate, 2u);
        cfx_t_gen_sine(tmp[0], n, 460.0, rate, 0.5f); memcpy(tmp[1], tmp[0], (size_t)n * sizeof(float));
        const float *in[2] = {tmp[0], tmp[1]}; float *out[2] = {res[0], res[1]};
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 1.0f}};
        cfx_t_render(p, in, out, n, 225u, ev, 2u, 0, 0);
        uint32_t h = cfx_pas_fnv(res[0], n, 2166136261u); h = cfx_pas_fnv(res[1], n, h);
        if (getenv("CFX_PRINT_GOLDEN")) printf("Auto Tune golden %u %08x\n", rate, (unsigned)h);
        else CFX_T_CHECK(h == expected[ri], "Auto Tune golden %u: %08x, expected %08x", rate, (unsigned)h, (unsigned)expected[ri]);
    }
}

/* Mean absolute error in cents of the melody notes in y[] against the nearest ideal note, window w0..w1 s into each note (delayed by lat). */
static unsigned mel_notes = CFX_PAS_NOTES; /* notes present in the rendered signal */
static double melody_err(const float *y, unsigned rate, unsigned lat, double w0, double w1, double *errs) {
    double sum = 0.0;
    unsigned cnt = 0;
    for (unsigned k = 0; k < mel_notes; ++k) {
        unsigned on = (unsigned)(0.5 * k * rate) + lat;
        double ideal = cfx_pas_hz_of_midi((double)cfx_pas_midi[k]);
        double f = cfx_pas_f0(y, on + (unsigned)(w0 * rate), on + (unsigned)(w1 * rate), rate, ideal);
        double e = f > 0.0 ? cfx_pas_cents(f, ideal) : 999.0;
        if (errs) errs[k] = e;
        if (f > 0.0) { sum += fabs(e); ++cnt; }
    }
    return cnt ? sum / cnt : 999.0;
}
/* Mean time (ms, from the note start plus latency) at which a 60 ms window first measures within tol cents; unconverged notes counted. */
static double convergence(const float *y, unsigned rate, unsigned lat, double tol, unsigned *converged) {
    double sum = 0.0;
    unsigned cnt = 0;
    for (unsigned k = 0; k < CFX_PAS_NOTES; ++k) {
        unsigned on = (unsigned)(0.5 * k * rate) + lat;
        double ideal = cfx_pas_hz_of_midi((double)cfx_pas_midi[k]);
        for (double t = 0.0; t < 0.36; t += 0.005) {
            unsigned a = on + (unsigned)(t * rate);
            double f = cfx_pas_f0(y, a, a + (unsigned)(0.06 * rate), rate, ideal);
            if (f > 0.0 && fabs(cfx_pas_cents(f, ideal)) < tol) { sum += (t + 0.03) * 1000.0; ++cnt; break; }
        }
    }
    *converged = cnt;
    return cnt ? sum / cnt : 0.0;
}

static void test_neutral(void) {
    unsigned rate = 48000u;
    static const float xs[3] = {0.0f, 0.5f, 0.7f};
    const float *in[2] = {mus[0], mus[1]};
    float *out[2] = {res[0], res[1]};
    for (unsigned k = 0; k < 3u; ++k) {
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        struct cfx_t_ev ev[4] = {{0, CFX_P_PARAM, xs[k]}, {0, CFX_P_X0, xs[k]}, {0, CFX_P_X1, xs[k]}, {0, CFX_P_COLOR, cfx_ctl8_norm(k == 1 ? 128 : 127)}};
        cfx_t_render(p, in, out, NM, 225u, ev, 4u, 0, 0);
        unsigned lat = cfx_get_latency_samples(p);
        float d = 0.0f;
        for (unsigned i = lat; i < NM; ++i) d = fmaxf(d, fmaxf(fabsf(res[0][i] - mus[0][i - lat]), fabsf(res[1][i] - mus[1][i - lat])));
        CFX_T_CHECK(d == 0.0f, "neutral colour with settings %.1f: differs from the delayed input by %.3g", (double)xs[k], (double)d);
        if (k == 0) {
            printf("neutral: bit-exact delayed input on the music mix, latency %u samples = %.3f ms at 48 kHz\n", lat, 1000.0 * lat / rate);
            CFX_T_CHECK(1000.0 * lat / rate <= 25.0, "latency %.2f ms", 1000.0 * lat / rate);
        }
    }
}

static void test_sines(void) {
    static const unsigned rates[] = {44100u, 48000u, 96000u};
    static const double freqs[] = {220.0, 440.0, 880.0};
    static const double dets[] = {35.0, -35.0, 12.0, -22.0};
    double worst = 0.0;
    for (unsigned ri = 0; ri < 3u; ++ri) {
        unsigned rate = rates[ri], n = rate * 2u;
        for (unsigned fi = 0; fi < 3u; ++fi)
            for (unsigned di = 0; di < 4u; ++di) {
                double fin = freqs[fi] * pow(2.0, dets[di] / 1200.0);
                cfx_t_gen_sine(tmp[0], n, fin, rate, 0.4f);
                memcpy(tmp[1], tmp[0], (size_t)n * sizeof(float));
                struct cfx_processor *p = mk(0, rate, 2u);
                if (!p) return;
                const float *in[2] = {tmp[0], tmp[1]};
                float *out[2] = {res[0], res[1]};
                struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 1.0f}};
                cfx_t_render(p, in, out, n, 225u, ev, 2u, 0, 0);
                double got = cfx_pas_freq(res[0], rate, n, rate, 0.2), ce = got > 0.0 ? cfx_pas_cents(got, freqs[fi]) : 999.0;
                if (fabs(ce) > worst) worst = fabs(ce);
                CFX_T_CHECK(fabs(ce) < 6.0, "%u Hz sine %.1f Hz (%+.0f cents): corrected to %.2f Hz (%+.2f cents)", rate, fin, dets[di], got, ce);
            }
    }
    printf("sines: 3 rates x 3 pitches x 4 detunes, fast retune: worst residual %.2f cents\n", worst);
}

static void test_melody(void) {
    unsigned rate = 48000u;
    cfx_pas_melody(mel[0], NM, rate, 0.0);
    memcpy(mel[1], mel[0], sizeof mel[0]);
    double in_err = melody_err(mel[0], rate, 0u, 0.30, 0.43, NULL);
    printf("melody input: mean |detune| %.1f cents\n", in_err);
    static const float params[5] = {1.0f, 0.75f, 0.5f, 0.25f, 0.0f};
    static const double want[5] = {8.0, 10.0, 16.0, 40.0, 1000.0};
    double prev_conv = 0.0;
    for (unsigned k = 0; k < 5u; ++k) {
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        const float *in[2] = {mel[0], mel[1]};
        float *out[2] = {res[0], res[1]};
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, params[k]}};
        cfx_t_render(p, in, out, NM, 225u, ev, 2u, 0, 0);
        unsigned lat = cfx_get_latency_samples(p), conv = 0;
        double errs[CFX_PAS_NOTES];
        double e = melody_err(res[0], rate, lat, 0.30, 0.43, errs);
        double ct = convergence(res[0], rate, lat, 12.0, &conv);
        printf("melody PARAM %.2f (retune %.1f ms): mean |error| at 300..430 ms into the notes %.1f cents (input %.1f); within 12 cents after %.0f ms on average (%u of 16 notes)\n", (double)params[k],
               1000.0 * (double)cfx_at_retune(params[k]), e, in_err, ct, conv);
        CFX_T_CHECK(e <= want[k] && e < in_err, "PARAM %.2f: residual %.1f cents (limit %.0f, input %.1f)", (double)params[k], e, want[k], in_err);
        if (k < 3u) {
            CFX_T_CHECK(conv >= 14u, "PARAM %.2f: only %u of 16 notes converged", (double)params[k], conv);
            CFX_T_CHECK(ct >= prev_conv - 1.0, "convergence time not growing as the retune slows: %.0f after %.0f", ct, prev_conv);
            prev_conv = ct;
        }
    }
    /* vibrato: fast retune flattens it, slow keeps it. Swing = max - min of the f0 of five 45 ms windows across 100..300 ms into the notes with a detune of 22 cents or less. */
    cfx_pas_melody(tmp[0], NM, rate, 30.0);
    memcpy(tmp[1], tmp[0], sizeof tmp[0]);
    static const unsigned vn[6] = {2, 5, 8, 9, 11, 14};
    for (unsigned k = 0; k < 3u; ++k) {
        const float *sig = tmp[0];
        unsigned lat = 0;
        if (k) {
            struct cfx_processor *p = mk(0, rate, 2u);
            if (!p) return;
            const float *in[2] = {tmp[0], tmp[1]};
            float *out[2] = {res[0], res[1]};
            struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, k == 1u ? 1.0f : 0.0f}};
            cfx_t_render(p, in, out, NM, 225u, ev, 2u, 0, 0);
            lat = cfx_get_latency_samples(p);
            sig = res[0];
        }
        double sp = 0.0;
        unsigned c = 0;
        for (unsigned q = 0; q < 6u; ++q) {
            unsigned nn = vn[q];
            double lo = 1e9, hi = -1e9, ideal = cfx_pas_hz_of_midi((double)cfx_pas_midi[nn]);
            unsigned on = (unsigned)(0.5 * nn * rate) + lat;
            for (unsigned w = 0; w < 5u; ++w) {
                unsigned a = on + (unsigned)((0.10 + 0.04 * w) * rate);
                double f = cfx_pas_f0(sig, a, a + (unsigned)(0.045 * rate), rate, ideal);
                if (f > 0.0) { double ce = cfx_pas_cents(f, ideal); lo = fmin(lo, ce); hi = fmax(hi, ce); }
            }
            if (hi > lo) { sp += hi - lo; ++c; }
        }
        printf("vibrato +-30 cents, pitch swing inside the notes: %s %.1f cents\n", k == 0 ? "input" : (k == 1 ? "hard tune (PARAM 1)" : "slow retune (PARAM 0)"), c ? sp / c : 0.0);
    }
}

static void test_scales(void) {
    unsigned rate = 48000u, n = rate * 2u;
    const float *in[2] = {tmp[0], tmp[1]};
    float *out[2] = {res[0], res[1]};
    /* C major: a tone at MIDI 70.2 (a little above A#) goes to B (71, 0.8 away) not to A (69, 1.2 away) */
    double f = cfx_pas_hz_of_midi(70.2);
    cfx_t_gen_sine(tmp[0], n, f, rate, 0.4f);
    memcpy(tmp[1], tmp[0], (size_t)n * sizeof(float));
    struct cfx_processor *p = mk(0, rate, 2u);
    if (!p) return;
    struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 1.0f}, {0, CFX_P_X0, 0.0f}};
    cfx_t_render(p, in, out, n, 225u, ev, 3u, 0, 0);
    double got = cfx_pas_freq(res[0], rate, n, rate, 0.2);
    CFX_T_CHECK(fabs(cfx_pas_cents(got, cfx_pas_hz_of_midi(71.0))) < 8.0, "C major: 70.2 -> %.2f Hz, wanted B (%.2f Hz)", got, cfx_pas_hz_of_midi(71.0));
    /* chromatic default: 70.2 -> 70 */
    p = mk(0, rate, 2u);
    if (!p) return;
    struct cfx_t_ev ev2[2] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 1.0f}};
    cfx_t_render(p, in, out, n, 225u, ev2, 2u, 0, 0);
    got = cfx_pas_freq(res[0], rate, n, rate, 0.2);
    CFX_T_CHECK(fabs(cfx_pas_cents(got, cfx_pas_hz_of_midi(70.0))) < 8.0, "chromatic: 70.2 -> %.2f Hz", got);
    /* key D major (X1): 70.2 is A#, D major has B (71) and A (69): still B */
    /* reference tuning: A4 = 440 + 20 cents (X2 = 0.7): a 440 Hz tone is 20 cents flat of the reference and lands on 445.1 Hz */
    cfx_t_gen_sine(tmp[0], n, 440.0, rate, 0.4f);
    memcpy(tmp[1], tmp[0], (size_t)n * sizeof(float));
    p = mk(0, rate, 2u);
    if (!p) return;
    struct cfx_t_ev ev3[3] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 1.0f}, {0, CFX_P_X2, 0.7f}};
    cfx_t_render(p, in, out, n, 225u, ev3, 3u, 0, 0);
    got = cfx_pas_freq(res[0], rate, n, rate, 0.2);
    double want = 440.0 * pow(2.0, 20.0 / 1200.0);
    CFX_T_CHECK(fabs(cfx_pas_cents(got, want)) < 5.0, "reference +20 cents: 440 Hz -> %.2f Hz, want %.2f", got, want);
    printf("scales: C major 70.2 -> B, chromatic 70.2 -> 70, reference +20 cents: 440 Hz -> %.2f Hz (want %.2f)\n", got, want);
}

/* Drums only: a kick (pitch drop thump) and hat bursts, 120 bpm. */
static void drums(float *l, float *r, unsigned n, unsigned rate) {
    uint32_t sa = 31u, sb = 41u;
    double kph = 0.0, hpl = 0.0, hpr = 0.0;
    for (unsigned i = 0; i < n; ++i) {
        double t = (double)i / rate, bt = fmod(t, 0.5);
        double kf = 45.0 + 95.0 * exp(-bt / 0.035);
        kph += 2.0 * CFX_PAS_PI * kf / rate;
        double kick = 0.7 * exp(-bt / 0.13) * sin(kph) * (bt < 0.002 ? bt / 0.002 : 1.0);
        double ht = bt - 0.25, hl = 0.0, hr = 0.0;
        if (ht >= 0.0) {
            double na = (double)cfx_rng_f(&sa), nb = (double)cfx_rng_f(&sb), env = 0.3 * exp(-ht / 0.02);
            hl = (na - hpl) * env; hr = (nb - hpr) * env; hpl = na; hpr = nb;
        }
        l[i] = (float)(kick + hl);
        r[i] = (float)(kick + hr);
    }
}

static void test_left_alone(void) {
    unsigned rate = 48000u;
    float *out[2] = {res[0], res[1]};
    struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 1.0f}};
    /* silence */
    memset(tmp, 0, sizeof tmp);
    struct cfx_processor *p = mk(0, rate, 2u);
    if (!p) return;
    const float *in[2] = {tmp[0], tmp[1]};
    cfx_t_render(p, in, out, 2u * rate, 225u, ev, 2u, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(res[0], 2u * rate) == 0.0f && cfx_t_maxabs(res[1], 2u * rate) == 0.0f, "output from silence");
    /* white noise, a quiet tone below the gate, drums: output equals the delayed input except for rare moments */
    struct { const char *name; } names[3] = {{"white noise 0.3"}, {"220 Hz tone at -48 dBFS (under the gate)"}, {"drum loop"}};
    for (unsigned k = 0; k < 3u; ++k) {
        if (k == 0) { uint32_t sd = 3u; for (unsigned i = 0; i < NM; ++i) { tmp[0][i] = 0.3f * cfx_rng_f(&sd); tmp[1][i] = 0.3f * cfx_rng_f(&sd); } }
        if (k == 1) { cfx_t_gen_sine(tmp[0], NM, 220.0 * pow(2.0, 0.3 / 12.0), rate, 0.003f); memcpy(tmp[1], tmp[0], sizeof tmp[0]); }
        if (k == 2) drums(tmp[0], tmp[1], NM, rate);
        p = mk(0, rate, 2u);
        if (!p) return;
        run_trace(p, tmp[0], tmp[1], res[0], res[1], NM, ev, 2u);
        unsigned lat = cfx_get_latency_samples(p), moved = 0;
        float mx = 0.0f;
        for (unsigned i = lat; i < NM; ++i)
            if (res[0][i] != tmp[0][i - lat]) ++moved;
        for (unsigned b = 0; b < NM / 64u; ++b) mx = fmaxf(mx, fabsf(trace_st[b]));
        printf("%-42s: %.3f %% of the samples differ from the delayed input, largest correction %.3f st\n", names[k].name, 100.0 * moved / NM, (double)mx);
        CFX_T_CHECK(100.0 * moved / NM < (k == 2 ? 6.0 : 1.0), "%s: %.2f %% of the samples are processed", names[k].name, 100.0 * moved / NM);
    }
}

static void test_music_and_hold(void) {
    unsigned rate = 48000u;
    static const float params[2] = {0.5f, 1.0f};
    for (unsigned k = 0; k < 2u; ++k) {
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, params[k]}};
        run_trace(p, mus[0], mus[1], res[0], res[1], NM, ev, 2u);
        float mx = 0.0f, jump = 0.0f;
        unsigned active = 0, blocks = NM / 64u;
        for (unsigned b = 0; b < blocks; ++b) {
            mx = fmaxf(mx, fabsf(trace_st[b]));
            if (fabsf(trace_st[b]) > 0.02f) ++active;
            if (b) jump = fmaxf(jump, fabsf(trace_st[b] - trace_st[b - 1u]));
        }
        printf("music mix, PARAM %.1f: shifting %.1f %% of the time, largest shift %.3f st, largest change per 1.3 ms %.4f st, peak %.3f\n", (double)params[k], 100.0 * active / blocks, (double)mx,
               (double)jump, (double)cfx_t_maxabs(res[0], NM));
        CFX_T_CHECK(mx <= 1.5f && cfx_t_maxabs(res[0], NM) < 1.0f, "music: shift %.3f st, peak %.3f", (double)mx, (double)cfx_t_maxabs(res[0], NM));
        if (k == 0) CFX_T_CHECK(jump < 0.1f, "music at PARAM 0.5: the shift changes by %.4f st in 1.3 ms", (double)jump);
    }
    /* hold across the gap between notes: note 0 is +30 cents sharp, its gap runs 0.45 .. 0.5 s; hold is 120 ms */
    struct cfx_processor *p = mk(0, rate, 2u);
    if (!p) return;
    struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 1.0f}};
    run_trace(p, mel[0], mel[1], res[0], res[1], NM, ev, 2u);
    float before = trace_st[(unsigned)(0.44 * rate / 64.0)], during = trace_st[(unsigned)(0.495 * rate / 64.0)];
    float after_gap = trace_st[(unsigned)(0.62 * rate / 64.0)];
    printf("hold: shift at the end of note 0 %.3f st, in the gap %.3f st; next note (-28 cents) %.3f st\n", (double)before, (double)during, (double)after_gap);
    CFX_T_CHECK(before < -0.2f && fabsf(during - before) < 0.05f, "hold: %.3f before the gap, %.3f in it", (double)before, (double)during);
    /* a gap longer than the hold lets the correction go: 0.3 s of silence after a held tone */
    cfx_t_gen_sine(tmp[0], 2u * rate, 440.0 * pow(2.0, 0.3 / 12.0), rate, 0.4f);
    memset(tmp[0] + rate / 2u, 0, (size_t)(2u * rate - rate / 2u) * sizeof(float));
    memcpy(tmp[1], tmp[0], (size_t)2u * rate * sizeof(float));
    p = mk(0, rate, 2u);
    if (!p) return;
    run_trace(p, tmp[0], tmp[1], res[0], res[1], 2u * rate, ev, 2u);
    float held = trace_st[(unsigned)(0.55 * rate / 64.0)], gone = trace_st[(unsigned)(1.4 * rate / 64.0)];
    printf("long gap: shift 50 ms after the tone stops %.3f st, 0.9 s later %.3f st\n", (double)held, (double)gone);
    CFX_T_CHECK(fabsf(held) > 0.2f && fabsf(gone) < 0.01f, "long gap: held %.3f, later %.3f", (double)held, (double)gone);
}

static void test_reset_stereo_mono_rates_extremes(void) {
    unsigned rate = 48000u, n = rate * 2u;
    struct cfx_processor *p = mk(0, rate, 2u), *q = mk(1, rate, 2u);
    if (!p || !q) return;
    const float *in[2] = {mel[0], mel[1]};
    float *out[2] = {res[0], res[1]};
    struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 0.9f}};
    cfx_t_render(p, in, out, n, 225u, ev, 2u, 0, 0);
    cfx_reset(p);
    static float zeros[8192];
    const float *zi[2] = {zeros, zeros};
    float *zo[2] = {tmp[0], tmp[1]};
    cfx_t_render(p, zi, zo, 8192u, 225u, NULL, 0, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(tmp[0], 8192u) == 0.0f && cfx_t_maxabs(tmp[1], 8192u) == 0.0f, "sound after a reset during a corrected note");
    cfx_reset(p);
    cfx_t_render(p, in, out, n, 100u, ev, 2u, 0, 0);
    float *o2[2] = {tmp[0], tmp[1]};
    cfx_t_render(q, in, o2, n, 333u, ev, 2u, 0, 0);
    CFX_T_CHECK(cfx_t_maxdiff(res[0], tmp[0], n) == 0.0f && cfx_t_maxdiff(res[1], tmp[1], n) == 0.0f, "reset instance differs from a fresh one");

    /* left only in: right out stays 0 */
    memset(tmp[1], 0, sizeof tmp[1]);
    memcpy(tmp[0], mel[0], (size_t)n * sizeof(float));
    p = mk(0, rate, 2u);
    if (!p) return;
    const float *li[2] = {tmp[0], tmp[1]};
    cfx_t_render(p, li, out, n, 225u, ev, 2u, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(res[1], n) == 0.0f && cfx_t_maxabs(res[0], n) > 0.1f, "left-only input leaks %.3g into the right channel", (double)cfx_t_maxabs(res[1], n));

    /* mono: same correction */
    static float monoout[NM];
    p = mk(1, rate, 1u);
    if (!p) return;
    const float *mi[2] = {mel[0], NULL};
    float *mo[2] = {monoout, NULL};
    cfx_t_render(p, mi, mo, 6u * rate, 225u, ev, 2u, 0, 0);
    mel_notes = 12u;
    double me = melody_err(monoout, rate, cfx_get_latency_samples(p), 0.30, 0.43, NULL);
    mel_notes = CFX_PAS_NOTES;
    printf("mono: mean residual %.1f cents\n", me);
    CFX_T_CHECK(me < 10.0, "mono residual %.1f cents", me);

    /* rate changes on one instance */
    static const unsigned rates[] = {44100u, 96000u, 48000u, 88200u};
    p = mk(2, 44100u, 2u);
    if (!p) return;
    for (unsigned ri = 0; ri < 4u; ++ri) {
        unsigned r = rates[ri];
        CFX_T_CHECK(cfx_prepare(p, r, 512u, 2u) == 0, "prepare %u", r);
        cfx_pas_melody(tmp[0], r * 4u, r, 0.0);
        memcpy(tmp[1], tmp[0], (size_t)r * 4u * sizeof(float));
        const float *ri_[2] = {tmp[0], tmp[1]};
        struct cfx_t_ev e3[2] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 1.0f}};
        cfx_t_render(p, ri_, out, r * 4u, 225u, e3, 2u, 0, 0);
        mel_notes = 8u;
        double e = melody_err(res[0], r, cfx_get_latency_samples(p), 0.30, 0.43, NULL);
        mel_notes = CFX_PAS_NOTES;
        CFX_T_CHECK(e < 10.0, "after prepare at %u Hz the residual is %.1f cents", r, e);
    }

    /* extremes */
    uint32_t sd = 5u;
    for (unsigned i = 0; i < 48000u; ++i) { tmp[0][i] = 0.6f * cfx_rng_f(&sd); tmp[1][i] = tmp[0][i]; }
    tmp[0][50] = (float)NAN; tmp[1][60] = INFINITY; tmp[0][70] = -INFINITY; tmp[1][80] = 3.0e38f; tmp[0][90] = 1.0e-42f;
    p = mk(0, rate, 2u);
    if (!p) return;
    const float *xi[2] = {tmp[0], tmp[1]};
    struct cfx_t_ev ex[6] = {{0, CFX_P_COLOR, 1.0f}, {1000, CFX_P_PARAM, (float)NAN}, {2000, CFX_P_COLOR, 7.0f}, {3000, CFX_P_X0, -2.0f}, {4000, CFX_P_X1, 9.0f}, {5000, CFX_P_X2, (float)NAN}};
    cfx_t_render(p, xi, out, 48000u, 225u, ex, 6u, 0, 0);
    struct cfx_t_stat s0 = cfx_t_stat_of(res[0], 48000u), s1 = cfx_t_stat_of(res[1], 48000u);
    CFX_T_CHECK(s0.nonfinite + s1.nonfinite == 0u && s0.denormal + s1.denormal == 0u && s0.peak < 2000.0f && s1.peak < 2000.0f, "extremes: %u non-finite, %u denormal, peak %.3g",
                s0.nonfinite + s1.nonfinite, s0.denormal + s1.denormal, (double)s0.peak);
    printf("extremes: NaN / inf / 3e38 / denormal input and NaN / out-of-range parameters stay finite\n");
}

static void test_cpu(void) {
    unsigned rate = 48000u;
    static const char *names[2] = {"music mix", "voiced melody"};
    for (unsigned k = 0; k < 2u; ++k) {
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        cfx_set_parameter(p, CFX_P_COLOR, 1.0f);
        cfx_set_parameter(p, CFX_P_PARAM, 1.0f);
        struct cfx_pas_cpu c = k ? cfx_pas_bench5(p, mel[0], mel[1], NM) : cfx_pas_bench5(p, mus[0], mus[1], NM);
        printf("CPU 48 kHz 225 frames stereo, %s at full amount: average %.2f %%, 99th percentile %.2f %%, worst block (lowest of 40 passes) %.2f %% of the 4.69 ms block\n", names[k], c.avg_pct, c.p99_pct, c.worst_pct);
        CFX_T_CHECK(!CFX_PAS_TIMED || c.avg_pct < 10.0, "%s average %.2f %% over 10 %%", names[k], c.avg_pct);
    }
    struct cfx_processor *p = mk(0, rate, 2u);
    if (!p) return;
    struct cfx_pas_cpu c = cfx_pas_bench5(p, mus[0], mus[1], NM);
    printf("CPU neutral (tracker running, wet path idle): average %.2f %%, worst %.2f %%\n", c.avg_pct, c.worst_pct);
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
    for (unsigned k = 0; k < 1; ++k) {
        struct cfx_processor *p = mk(0, rate, 2u);
        if (!p) return;
        cfx_set_parameter(p, CFX_P_COLOR, cols[k]);
        cfx_set_parameter(p, CFX_P_PARAM, 1.0f);
        struct cfx_pas_cpu c = cfx_pas_bench(p, tmp[0], tmp[1], n, 5.5);
        printf("denormal run-down, colour %.0f: average %.2f %%, 99th percentile %.2f %%\n", (double)cols[k], c.avg_pct, c.p99_pct);
        CFX_T_CHECK(!CFX_PAS_TIMED || c.avg_pct < 6.0, "run-down through the denormal range is slow: average %.2f %%, p99 %.2f %%", c.avg_pct, c.p99_pct);
    }
}

/* ---- renders ---- */
static uint32_t render(const char *name, const float *l, const float *r, const struct cfx_t_ev *ev, unsigned nev, int melody) {
    unsigned rate = 48000u;
    struct cfx_processor *p = mk(0, rate, 2u);
    if (!p) return 0u;
    const float *in[2] = {l, r};
    float *out[2] = {res[0], res[1]};
    cfx_t_render(p, in, out, NM, 480u, ev, nev, 0, 0);
    uint32_t h = cfx_pas_fnv(res[0], NM, 2166136261u);
    h = cfx_pas_fnv(res[1], NM, h);
    static const struct { const char *name; uint32_t hash; } goldens[] = {
        {"centre", 0x6dce62a0u}, {"min", 0xddce8305u}, {"max", 0x27fecb8du}, {"sweep", 0x59775311u},
        {"melody-param50", 0x632ea7e1u}, {"melody-param25", 0xe5005929u}, {"music-max", 0x6dce62a0u}, {"music-param50", 0x6dce62a0u}, {"melody-cmajor", 0x27fecb8du}
    };
    for (unsigned gi = 0; gi < sizeof goldens / sizeof goldens[0]; ++gi)
        if (strcmp(name, goldens[gi].name) == 0 && !getenv("CFX_PRINT_GOLDEN")) CFX_T_CHECK(h == goldens[gi].hash, "Auto Tune golden %s: %08x, expected %08x", name, (unsigned)h, (unsigned)goldens[gi].hash);
    unsigned lat = cfx_get_latency_samples(p);
    double g = 20.0 * log10(cfx_pas_rms(res[0], rate, NM) / cfx_pas_rms(l, rate, NM));
    unsigned clip = 0;
    for (unsigned i = 0; i < NM; ++i) clip += fabsf(res[0][i]) >= 1.0f;
    struct cfx_pas_bands bi = cfx_pas_spectrum(l, rate, NM, rate), bo = cfx_pas_spectrum(res[0], rate, NM, rate);
    printf("render %-20s gain %+.2f dB, peak %.3f, clipped %u, bands %+.1f/%+.1f/%+.1f dB", name, g, (double)cfx_t_maxabs(res[0], NM), clip, bo.low - bi.low, bo.mid - bi.mid, bo.high - bi.high);
    if (melody) printf(", melody residual %.1f cents (input %.1f)", melody_err(res[0], rate, lat, 0.30, 0.43, NULL), melody_err(l, rate, 0u, 0.30, 0.43, NULL));
    printf(", CHK %08x\n", (unsigned)h);
    CFX_T_CHECK(clip == 0u, "render %s clips %u samples", name, clip);
    char full[128];
    snprintf(full, sizeof full, "auto_tune-%s", name);
    cfx_pas_wav(full, res[0], res[1], NM, rate);
    return h;
}
static void test_renders(void) {
    struct cfx_t_ev ev[4];
    render("centre", mus[0], mus[1], NULL, 0u, 0);
    ev[0] = (struct cfx_t_ev){0, CFX_P_COLOR, 0.0f}; ev[1] = (struct cfx_t_ev){0, CFX_P_PARAM, 0.0f};
    render("min", mel[0], mel[1], ev, 2u, 1);
    ev[0] = (struct cfx_t_ev){0, CFX_P_COLOR, 1.0f}; ev[1] = (struct cfx_t_ev){0, CFX_P_PARAM, 1.0f};
    render("max", mel[0], mel[1], ev, 2u, 1);
    unsigned ne = 0;
    evs[ne++] = (struct cfx_t_ev){0, CFX_P_PARAM, 0.8f};
    for (unsigned i = 0; i < 800u; ++i) evs[ne++] = (struct cfx_t_ev){(uint64_t)i * 480u, CFX_P_COLOR, 0.5f + 0.5f * (float)i / 799.0f};
    render("sweep", mel[0], mel[1], evs, ne, 1);
    ev[0] = (struct cfx_t_ev){0, CFX_P_COLOR, 1.0f}; ev[1] = (struct cfx_t_ev){0, CFX_P_PARAM, 0.5f};
    render("melody-param50", mel[0], mel[1], ev, 2u, 1);
    ev[1] = (struct cfx_t_ev){0, CFX_P_PARAM, 0.25f};
    uint32_t h25 = render("melody-param25", mel[0], mel[1], ev, 2u, 1);
    /* PARAM is an 8-bit control: 0.25 rounds to code 64, so the golden of "melody-param25" (re-pinned from 873b6a05 when PARAM was
     * canonicalised, because it was rendered with the raw 0.25 before) must be exactly the render with the code's own value 64/255,
     * and a value just under the code must not move it. The old raw-0.25 fingerprint differs from it. */
    ev[1] = (struct cfx_t_ev){0, CFX_P_PARAM, cfx_ctl8_norm(64)};
    CFX_T_CHECK(render("melody-param25-code64", mel[0], mel[1], ev, 2u, 0) == h25, "melody PARAM 0.25 differs from its code 64 value");
    ev[1] = (struct cfx_t_ev){0, CFX_P_PARAM, 63.6f / 255.0f};
    CFX_T_CHECK(render("melody-param25-code64b", mel[0], mel[1], ev, 2u, 0) == h25, "melody PARAM 63.6/255 differs from code 64");
    CFX_T_CHECK(h25 != 0x873b6a05u, "melody-param25 still has the pre-canonicalisation fingerprint");
    ev[0] = (struct cfx_t_ev){0, CFX_P_COLOR, 1.0f}; ev[1] = (struct cfx_t_ev){0, CFX_P_PARAM, 1.0f};
    render("music-max", mus[0], mus[1], ev, 2u, 0);
    ev[1] = (struct cfx_t_ev){0, CFX_P_PARAM, 0.5f};
    render("music-param50", mus[0], mus[1], ev, 2u, 0);
    struct cfx_t_ev em[3] = {{0, CFX_P_COLOR, 1.0f}, {0, CFX_P_PARAM, 1.0f}, {0, CFX_P_X0, 0.0f}};
    render("melody-cmajor", mel[0], mel[1], em, 3u, 0);
    cfx_pas_wav("input-melody-detuned", mel[0], mel[1], NM, 48000u);
}

int main(void) {
    cfx_pas_music(mus[0], mus[1], NM, 48000u);
    cfx_pas_melody(mel[0], NM, 48000u, 0.0);
    memcpy(mel[1], mel[0], sizeof mel[0]);
    test_conformance();
    test_units();
    test_rate_goldens();
    test_neutral();
    test_sines();
    test_melody();
    test_scales();
    test_left_alone();
    test_music_and_hold();
    test_reset_stereo_mono_rates_extremes();
    test_cpu();
    test_denormal_speed();
    test_renders();
    return cfx_t_done("test_cfx_auto_tune");
}
