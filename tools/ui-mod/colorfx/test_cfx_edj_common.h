/* Test helpers shared by test_cfx_echo.c, test_cfx_dub_echo.c and test_cfx_jet.c (Echo / Dub Echo / Jet group).
 * Host only (libm, stdio, clock_gettime). Not a test file itself: run_tests.sh builds test_cfx_*.c only. */
#ifndef TEST_CFX_EDJ_COMMON_H
#define TEST_CFX_EDJ_COMMON_H

#include <time.h>

#include "cfx_test.h"

#define EDJ_N 2000000u /* 41 s at 48 kHz */
static float edj_in[2][EDJ_N], edj_out[2][EDJ_N], edj_aux[2][EDJ_N];

/* ---- a deterministic music-like stimulus: kick thump, hat noise bursts, saw bass, saw chord (120 BPM) ---- */
static void edj_music(float *l, float *r, unsigned n, unsigned rate) {
    uint32_t rng = 12345u;
    static const double bass[4] = {55.0, 55.0, 82.41, 73.42};
    double bph = 0.0, cph[3] = {0, 0.2, 0.5}, nprev = 0.0;
    const double chord[3] = {220.0, 261.63, 329.63};
    double peak = 0.0;
    for (unsigned i = 0; i < n; ++i) {
        double t = (double)i / (double)rate;
        double bt = fmod(t, 0.5);
        int bi = (int)(t / 0.5);
        double k = bt < 0.35 ? 0.9 * sin(6.283185307179586 * (45.0 * bt + 90.0 * (1.0 - exp(-30.0 * bt)) / 30.0)) * exp(-bt * 9.0) : 0.0;
        double ht = fmod(t + 0.125, 0.25);
        double nz = (double)cfx_rng_f(&rng);
        double hat = 0.30 * (nz - nprev) * 0.5 * exp(-ht * 70.0);
        nprev = nz;
        bph += bass[bi & 3] / (double)rate;
        bph -= floor(bph);
        double b = 0.26 * (2.0 * bph - 1.0) * (0.3 + 0.7 * exp(-bt * 5.0));
        double cl = 0.0, cr = 0.0;
        for (int c = 0; c < 3; ++c) {
            cph[c] += chord[c] / (double)rate;
            cph[c] -= floor(cph[c]);
            double s = 0.6 * (2.0 * cph[c] - 1.0) + 0.4 * sin(6.283185307179586 * cph[c]);
            cl += 0.05 * s * (c == 1 ? 1.0 : 0.8);
            cr += 0.05 * s * (c == 1 ? 0.8 : 1.0);
        }
        l[i] = (float)(k + hat + b + cl);
        r[i] = (float)(k + hat * 0.8 + b + cr);
        if (fabs((double)l[i]) > peak) peak = fabs((double)l[i]);
        if (fabs((double)r[i]) > peak) peak = fabs((double)r[i]);
    }
    float g = peak > 0.0 ? (float)(0.8 / peak) : 1.0f;
    for (unsigned i = 0; i < n; ++i) { l[i] *= g; r[i] *= g; }
}

/* ---- WAV (16-bit stereo) ---- */
static void edj_wav(const char *name, const float *l, const float *r, unsigned n, unsigned rate) {
    const char *dir = getenv("CFX_LISTEN_DIR");
    if (!dir || !*dir) return;
    char path[512];
    snprintf(path, sizeof path, "%s/%s.wav", dir, name);
    FILE *f = fopen(path, "wb");
    if (!f) { printf("cannot write %s\n", path); return; }
    uint32_t dsz = n * 4u, v32;
    uint16_t v16;
    fwrite("RIFF", 1, 4, f); v32 = 36u + dsz; fwrite(&v32, 4, 1, f);
    fwrite("WAVEfmt ", 1, 8, f); v32 = 16u; fwrite(&v32, 4, 1, f);
    v16 = 1; fwrite(&v16, 2, 1, f); v16 = 2; fwrite(&v16, 2, 1, f);
    v32 = rate; fwrite(&v32, 4, 1, f); v32 = rate * 4u; fwrite(&v32, 4, 1, f);
    v16 = 4; fwrite(&v16, 2, 1, f); v16 = 16; fwrite(&v16, 2, 1, f);
    fwrite("data", 1, 4, f); fwrite(&dsz, 4, 1, f);
    for (unsigned i = 0; i < n; ++i) {
        for (int c = 0; c < 2; ++c) {
            float x = c ? r[i] : l[i];
            if (x > 1.0f) x = 1.0f;
            if (x < -1.0f) x = -1.0f;
            int16_t s = (int16_t)lrintf(x * 32767.0f);
            fwrite(&s, 2, 1, f);
        }
    }
    fclose(f);
}

/* ---- running an effect ---- */
static struct cfx_processor *edj_make(int effect, unsigned slot, unsigned rate, unsigned channels) { return cfx_t_make(effect, slot, rate, channels); }

/* Renders edj_in -> edj_out (stereo, slot 0, a fresh prepared processor) with the events. */
static void edj_run(int effect, unsigned rate, const struct cfx_t_ev *ev, unsigned nev, unsigned n, unsigned block) {
    struct cfx_processor *p = edj_make(effect, 0, rate, 2u);
    if (!p) return;
    const float *in[2] = {edj_in[0], edj_in[1]};
    float *out[2] = {edj_out[0], edj_out[1]};
    cfx_t_render(p, in, out, n, block, ev, nev, 0, 0);
}

/* Zero-frame calls with NULL buffers must not touch anything (and must not use up the post-reset snap), and CFX_P_TIME, the alias of
 * CFX_P_PARAM, must give the sound of the canonical PARAM code whichever of the two is set, however the value is spelled. */
static void edj_t_zero_and_alias(int effect, int has_alias) {
    const char *name = cfx_effect_name(effect);
    const unsigned rate = 48000u, n = 4800u;
    cfx_t_gen_noise(edj_in[0], n, 0.5f, 61u);
    cfx_t_gen_noise(edj_in[1], n, 0.5f, 62u);
    const float *in[2] = {edj_in[0], edj_in[1]};
    float *ref[2] = {edj_out[0], edj_out[1]};
    float *aux[2] = {edj_aux[0], edj_aux[1]};
    struct cfx_t_ev ev[3] = {{0, CFX_P_COLOR, 0.9f}, {0, CFX_P_PARAM, 0.3f}, {0, CFX_P_FEEDBACK, 0.6f}};
    struct cfx_processor *a = edj_make(effect, 0, rate, 2u);
    if (!a) return;
    cfx_t_render(a, in, ref, n, 225u, ev, 3u, 0, 0);
    struct cfx_processor *b = edj_make(effect, 1, rate, 2u);
    if (!b) return;
    cfx_process(b, NULL, NULL, 0u);
    cfx_t_render(b, in, aux, n, 225u, ev, 3u, 0, 0);
    for (unsigned ch = 0; ch < 2u; ++ch)
        CFX_T_CHECK(cfx_t_maxdiff(edj_out[ch], edj_aux[ch], n) == 0.0f, "%s: a zero-frame call with NULL buffers changed ch%u", name, ch);
    static const int codes[] = {0, 64, 100, 128, 200, 255};
    static const float deltas[] = {-0.4f, 0.0f, 0.4f};
    for (unsigned c = 0; has_alias && c < sizeof codes / sizeof codes[0]; ++c) {
        struct cfx_t_ev e1[3] = {{0, CFX_P_COLOR, 0.9f}, {0, CFX_P_FEEDBACK, 0.6f}, {0, CFX_P_PARAM, cfx_ctl8_norm(codes[c])}};
        struct cfx_processor *r = edj_make(effect, 0, rate, 2u);
        if (!r) return;
        cfx_t_render(r, in, ref, n, 225u, e1, 3u, 0, 0);
        for (unsigned d = 0; d < 3u; ++d) {
            float v = ((float)codes[c] + deltas[d]) * (1.0f / 255.0f);
            v = v < 0.0f ? 0.0f : (v > 1.0f ? 1.0f : v);
            struct cfx_t_ev e2[4] = {{0, CFX_P_COLOR, 0.9f}, {0, CFX_P_FEEDBACK, 0.6f}, {0, CFX_P_PARAM, 0.7f}, {0, CFX_P_TIME, v}};
            struct cfx_processor *t = edj_make(effect, 1, rate, 2u);
            if (!t) return;
            cfx_t_render(t, in, aux, n, 225u, e2, 4u, 0, 0);
            for (unsigned ch = 0; ch < 2u; ++ch)
                CFX_T_CHECK(cfx_t_maxdiff(edj_out[ch], edj_aux[ch], n) == 0.0f, "%s: TIME code %d given as %.4f differs from PARAM's code value on ch%u", name, codes[c], (double)v, ch);
        }
    }
}

/* ---- measures ---- */
static double edj_rms(const float *x, unsigned a, unsigned b) {
    double s = 0.0;
    for (unsigned i = a; i < b; ++i) s += (double)x[i] * (double)x[i];
    return b > a ? sqrt(s / (double)(b - a)) : 0.0;
}
static double edj_db(double x) { return 20.0 * log10(x > 1e-12 ? x : 1e-12); }
static float edj_peak(const float *x, unsigned a, unsigned b) {
    float m = 0.0f;
    for (unsigned i = a; i < b; ++i)
        if (fabsf(x[i]) > m) m = fabsf(x[i]);
    return m;
}
static double edj_mean(const float *x, unsigned a, unsigned b) {
    double s = 0.0;
    for (unsigned i = a; i < b; ++i) s += (double)x[i];
    return b > a ? s / (double)(b - a) : 0.0;
}
/* Mean frequency of a roughly sinusoidal signal in [a, b): positive-going zero crossings with linear interpolation. */
static double edj_freq(const float *x, unsigned a, unsigned b, unsigned rate) {
    double first = -1.0, last = -1.0;
    unsigned cnt = 0;
    for (unsigned i = a + 1u; i < b; ++i) {
        if (x[i - 1u] < 0.0f && x[i] >= 0.0f) {
            double pos = (double)(i - 1u) + (double)(-x[i - 1u]) / (double)(x[i] - x[i - 1u]);
            if (cnt == 0u) first = pos;
            last = pos;
            ++cnt;
        }
    }
    return cnt >= 2u ? (double)(cnt - 1u) * (double)rate / (last - first) : 0.0;
}
/* Click ratio of a signal that should be a sinusoid of frequency f with a smooth envelope: its largest sample step relative
 * to the largest step a pure sinusoid of the same peak would have. About 1 for a clean signal, several for a click. */
static double edj_click_ratio(const float *x, unsigned a, unsigned b, double f, unsigned rate) {
    float pk = edj_peak(x, a, b);
    float st = 0.0f;
    for (unsigned i = a + 1u; i < b; ++i) {
        float d = fabsf(x[i] - x[i - 1u]);
        if (d > st) st = d;
    }
    double ref = (double)pk * 6.283185307179586 * f / (double)rate;
    return ref > 0.0 ? (double)st / ref : 0.0;
}
/* Energy split of a signal: below 300 Hz, 300 Hz .. 3 kHz, above 3 kHz (one-pole splits), rms in dB. */
static void edj_bands(const float *x, unsigned n, unsigned rate, double out[3]) {
    double lp1 = 0.0, lp2 = 0.0, e[3] = {0, 0, 0};
    double a1 = 1.0 - exp(-6.283185307179586 * 300.0 / (double)rate), a2 = 1.0 - exp(-6.283185307179586 * 3000.0 / (double)rate);
    for (unsigned i = 0; i < n; ++i) {
        double v = (double)x[i];
        lp1 += a1 * (v - lp1);
        lp2 += a2 * (v - lp2);
        e[0] += lp1 * lp1;
        e[1] += (lp2 - lp1) * (lp2 - lp1);
        e[2] += (v - lp2) * (v - lp2);
    }
    for (int k = 0; k < 3; ++k) out[k] = edj_db(sqrt(e[k] / (double)n));
}
/* FNV-1a over the float bits of both channels: native and armhf renders must print the same value. */
static uint32_t edj_crc(const float *l, const float *r, unsigned n) {
    uint32_t h = 2166136261u;
    for (unsigned i = 0; i < n; ++i) {
        uint32_t a = cfx_f2u(l[i]), b = cfx_f2u(r[i]);
        for (int k = 0; k < 4; ++k) { h = (h ^ ((a >> (8 * k)) & 255u)) * 16777619u; h = (h ^ ((b >> (8 * k)) & 255u)) * 16777619u; }
    }
    return h;
}
static void edj_report(const char *label, const float *l, const float *r, const float *dry, unsigned n, unsigned rate) {
    double b[3], bd[3];
    edj_bands(l, n, rate, b);
    edj_bands(dry, n, rate, bd);
    double dc = edj_mean(l, 0, n);
    unsigned clip = 0;
    for (unsigned i = 0; i < n; ++i)
        if (fabsf(l[i]) >= 1.0f || fabsf(r[i]) >= 1.0f) ++clip;
    printf("  crc %08x", edj_crc(l, r, n));
    printf("  %-14s peak %.3f rms %.1f dB (dry %.1f) dc %.5f clipped %u  bands <300 %.1f / 300-3k %.1f / >3k %.1f dB (dry %.1f / %.1f / %.1f)\n", label,
           (double)cfx_t_maxabs(l, n) > (double)cfx_t_maxabs(r, n) ? (double)cfx_t_maxabs(l, n) : (double)cfx_t_maxabs(r, n), edj_db(edj_rms(l, 0, n)),
           edj_db(edj_rms(dry, 0, n)), dc, clip, b[0], b[1], b[2], bd[0], bd[1], bd[2]);
}

/* ---- timing: worst-case CPU at 48 kHz, 225-frame blocks, stereo ---- */
static void edj_cpu(int effect, const struct cfx_t_ev *ev, unsigned nev, const char *label, double limit_pct) {
    const unsigned rate = 48000u, blk = 225u, blocks = 3200u;
    struct cfx_processor *p = edj_make(effect, 0, rate, 2u);
    if (!p) return;
    unsigned n = 4u * rate;
    edj_music(edj_in[0], edj_in[1], n, rate);
    for (unsigned i = 0; i < nev; ++i) cfx_set_parameter(p, ev[i].id, ev[i].v);
    double sum = 0.0, worst = 0.0;
    static double times[4000];
    unsigned pos = 0;
    for (unsigned b = 0; b < blocks + 200u; ++b) {
        if (pos + blk > n) pos = 0;
        const float *in[2] = {edj_in[0] + pos, edj_in[1] + pos};
        float *out[2] = {edj_out[0] + pos, edj_out[1] + pos};
        struct timespec t0, t1;
        clock_gettime(CLOCK_MONOTONIC, &t0);
        cfx_process(p, in, out, blk);
        clock_gettime(CLOCK_MONOTONIC, &t1);
        pos += blk;
        if (b < 200u) continue; /* warm-up */
        double us = (double)(t1.tv_sec - t0.tv_sec) * 1e6 + (double)(t1.tv_nsec - t0.tv_nsec) * 1e-3;
        sum += us;
        times[b - 200u] = us;
        if (us > worst) worst = us;
    }
    double blk_us = (double)blk * 1e6 / (double)rate;
    double avg = sum / blocks;
    for (unsigned i = 1; i < blocks; ++i) { /* insertion sort of the block times for the 99th percentile */
        double v = times[i];
        unsigned j = i;
        while (j > 0 && times[j - 1u] > v) { times[j] = times[j - 1u]; --j; }
        times[j] = v;
    }
    double p99 = times[(unsigned)(0.99 * blocks)], med = times[blocks / 2u];
    printf("CPU %s: average %.1f us (%.2f %% of the %.0f us block), median %.1f us, 99th percentile %.1f us (%.2f %%), worst %.1f us (%.2f %%, one block of %u)\n", label, avg,
           100.0 * avg / blk_us, blk_us, med, p99, 100.0 * p99 / blk_us, worst, 100.0 * worst / blk_us, blocks);
    CFX_T_CHECK(!CFX_T_TIMED || 100.0 * avg / blk_us < limit_pct, "%s: average CPU %.2f %% over %.1f %%", label, 100.0 * avg / blk_us, limit_pct);
}


/* ================= generic checks, parametrised by effect and a base event list ================= */
struct edj_cfg {
    int effect;
    const char *name;
    const struct cfx_t_ev *base; /* parameter events applied at sample 0 of every render */
    unsigned nbase;
    double click_limit;          /* largest accepted click ratio of the colour sweep and jump */
};

/* Events: the base list followed by extra, all at sample 0 unless `at` says otherwise. */
static unsigned edj_events(const struct edj_cfg *c, struct cfx_t_ev *ev, const struct cfx_t_ev *extra, unsigned nextra) {
    unsigned k = 0;
    for (unsigned i = 0; i < c->nbase; ++i) ev[k++] = c->base[i];
    for (unsigned i = 0; i < nextra; ++i) ev[k++] = extra[i];
    return k;
}

/* Control curve: rms of (out - in) for white noise at a set of colour codes, both halves; neutral band exact. */
static void edj_t_curve(const struct edj_cfg *c) {
    static const int codes[] = {0, 16, 32, 64, 96, 120, 126, 127, 128, 129, 135, 160, 192, 224, 240, 255};
    const unsigned rate = 48000u, n = 2u * rate;
    cfx_t_gen_noise(edj_in[0], n, 0.3f, 31u);
    cfx_t_gen_noise(edj_in[1], n, 0.3f, 32u);
    double lev[16];
    printf("%s control curve (colour code -> rms of out - in, dB re input):", c->name);
    for (unsigned k = 0; k < 16u; ++k) {
        struct cfx_t_ev ev[40];
        struct cfx_t_ev x = {0, CFX_P_COLOR, cfx_ctl8_norm(codes[k])};
        unsigned nev = edj_events(c, ev, &x, 1u);
        edj_run(c->effect, rate, ev, nev, n, 512u);
        for (unsigned i = 0; i < n; ++i) edj_aux[0][i] = edj_out[0][i] - edj_in[0][i];
        lev[k] = edj_rms(edj_aux[0], rate, n);
        printf(" %d:%.1f", codes[k], edj_db(lev[k] / 0.1732));
    }
    printf("\n");
    CFX_T_CHECK(lev[7] == 0.0 && lev[8] == 0.0, "%s: colour codes 127 / 128 are not exactly dry (%.3g, %.3g)", c->name, lev[7], lev[8]);
    CFX_T_CHECK(lev[6] > 0.0 && lev[9] > 0.0, "%s: codes 126 / 129 give no effect at all", c->name);
    /* engages smoothly: the first code off the centre is far below the full effect */
    CFX_T_CHECK(lev[6] < 0.3 * lev[0] && lev[9] < 0.3 * lev[15], "%s: the effect jumps in at the first code (%.3g vs %.3g)", c->name, lev[9], lev[15]);
    for (unsigned k = 0; k < 6u; ++k) CFX_T_CHECK(lev[k] >= lev[k + 1u] * 0.97, "%s: left half not rising away from the centre (code %d: %.3g, code %d: %.3g)", c->name, codes[k], lev[k], codes[k + 1u], lev[k + 1u]);
    for (unsigned k = 8; k < 15u; ++k) CFX_T_CHECK(lev[k + 1u] >= lev[k] * 0.97, "%s: right half not rising away from the centre (code %d: %.3g, code %d: %.3g)", c->name, codes[k], lev[k], codes[k + 1u], lev[k + 1u]);
}

/* Colour sweeps and jumps across the centre: no clicks (ratio of the largest step to a pure sinusoid's). */
static void edj_t_clicks(const struct edj_cfg *c) {
    const unsigned rate = 48000u, n = 7u * rate;
    static const double freqs[2] = {300.0, 2000.0};
    for (unsigned fi = 0; fi < 2u; ++fi) {
        cfx_t_gen_sine(edj_in[0], n, freqs[fi], rate, 0.3f);
        cfx_t_gen_sine(edj_in[1], n, freqs[fi] * 1.01, rate, 0.3f);
        static struct cfx_t_ev ev[900];
        unsigned nev = 0;
        for (unsigned i = 0; i < c->nbase; ++i) ev[nev++] = c->base[i];
        /* 0 .. 3 s: colour 0 -> 1 in 10 ms steps; 3 .. 4 s: back to 0.5; 4 .. 7 s: jumps between 0.12 and 0.91 every 0.25 s */
        for (unsigned k = 0; k < 300u; ++k) ev[nev++] = (struct cfx_t_ev){(uint64_t)k * (rate / 100u), CFX_P_COLOR, (float)k / 299.0f};
        for (unsigned k = 0; k < 100u; ++k) ev[nev++] = (struct cfx_t_ev){(uint64_t)(300u + k) * (rate / 100u), CFX_P_COLOR, 1.0f - 0.5f * (float)k / 99.0f};
        for (unsigned k = 0; k < 12u; ++k) ev[nev++] = (struct cfx_t_ev){(uint64_t)4u * rate + (uint64_t)k * (rate / 4u), CFX_P_COLOR, (k & 1u) ? 0.91f : 0.12f};
        edj_run(c->effect, rate, ev, nev, n, 225u);
        for (unsigned ch = 0; ch < 2u; ++ch) {
            double ratio = edj_click_ratio(edj_out[ch], 0, n, freqs[fi] * (ch ? 1.01 : 1.0), rate);
            double wet = 0;
            (void)wet;
            printf("%s clicks %.0f Hz ch%u: sweep + jumps click ratio %.3f (limit %.2f), peak %.3f\n", c->name, freqs[fi], ch, ratio, c->click_limit, (double)cfx_t_maxabs(edj_out[ch], n));
            CFX_T_CHECK(ratio < c->click_limit, "%s: clicks at %.0f Hz ch%u: ratio %.3f", c->name, freqs[fi], ch, ratio);
        }
    }
}

/* An impulse or burst on one channel never reaches the other; mono equals the left of a stereo run. */
static void edj_t_independence_mono(const struct edj_cfg *c) {
    const unsigned rate = 48000u, n = 3u * rate;
    for (unsigned side = 0; side < 2u; ++side) {
        for (unsigned i = 0; i < n; ++i) edj_in[0][i] = edj_in[1][i] = 0.0f;
        cfx_t_gen_noise(edj_in[side] , rate / 4u, 0.5f, 77u + side);
        edj_in[side][rate / 2u] = 0.9f;
        struct cfx_t_ev ev[40], x[2] = {{0, CFX_P_COLOR, 0.95f}, {0, CFX_P_PARAM, 0.3f}};
        unsigned nev = edj_events(c, ev, x, 2u);
        edj_run(c->effect, rate, ev, nev, n, 300u);
        const unsigned other = 1u - side;
        float leak = cfx_t_maxabs(edj_out[other], n);
        float own = cfx_t_maxabs(edj_out[side], n);
        printf("%s independence: input only on %s: other channel peak %.3g (own %.3f)\n", c->name, side ? "right" : "left", (double)leak, (double)own);
        CFX_T_CHECK(leak == 0.0f, "%s: input on channel %u leaks %.3g into channel %u", c->name, side, (double)leak, other);
        CFX_T_CHECK(own > 0.2f, "%s: channel %u does not produce sound (%.3f)", c->name, side, (double)own);
    }
    /* mono */
    cfx_t_gen_noise(edj_in[0], n, 0.4f, 5u);
    for (unsigned i = 0; i < n; ++i) edj_in[1][i] = 0.0f;
    struct cfx_t_ev ev[40], x[3] = {{0, CFX_P_COLOR, 0.9f}, {0, CFX_P_PARAM, 0.4f}, {n / 2u, CFX_P_COLOR, 0.2f}};
    unsigned nev = edj_events(c, ev, x, 3u);
    edj_run(c->effect, rate, ev, nev, n, 225u);
    struct cfx_processor *p = edj_make(c->effect, 1, rate, 1u);
    if (!p) return;
    const float *in1[2] = {edj_in[0], NULL};
    float *out1[2] = {edj_aux[0], NULL};
    cfx_t_render(p, in1, out1, n, 225u, ev, nev, 0, 0);
    float d = cfx_t_maxdiff(edj_out[0], edj_aux[0], n);
    printf("%s mono: difference to the left channel of a stereo run %.3g\n", c->name, (double)d);
    CFX_T_CHECK(d == 0.0f, "%s: mono differs from the stereo left channel by %.3g", c->name, (double)d);
}

/* Extreme and random parameters, hostile input values: finite, bounded, no denormals, recovers. */
static void edj_t_extremes(const struct edj_cfg *c, float peak_limit) {
    const unsigned rate = 48000u, n = 6u * rate;
    uint32_t rng = 4242u;
    cfx_t_gen_noise(edj_in[0], n, 1.0f, 8u);
    cfx_t_gen_noise(edj_in[1], n, 1.0f, 9u);
    /* hostile input values in the first second: zero run, huge, NaN, +-inf, denormal */
    for (unsigned i = 0; i < 2000u; ++i) edj_in[0][1000u + i] = 0.0f;
    edj_in[0][5000] = 1.0e30f;
    edj_in[1][5001] = -1.0e30f;
    edj_in[0][5002] = (float)NAN;
    edj_in[1][5003] = (float)INFINITY;
    edj_in[0][5004] = -(float)INFINITY;
    edj_in[1][5005] = 1.0e-40f;
    static struct cfx_t_ev ev[400];
    unsigned nev = 0;
    for (unsigned i = 0; i < c->nbase; ++i) ev[nev++] = c->base[i];
    ev[nev++] = (struct cfx_t_ev){0, CFX_P_COLOR, 1.0f};
    for (unsigned k = 1; k < 280u; ++k) {
        uint32_t r = cfx_rng_next(&rng);
        int id = (int)(r % CFX_P_COUNT);
        float vv = (r >> 8) % 5u == 0u ? 0.0f : ((r >> 8) % 5u == 1u ? 1.0f : (float)((r >> 12) & 1023u) / 1023.0f);
        ev[nev++] = (struct cfx_t_ev){(uint64_t)k * 1000u, id, vv};
    }
    edj_run(c->effect, rate, ev, nev, n, 480u);
    for (unsigned ch = 0; ch < 2u; ++ch) {
        struct cfx_t_stat st0 = cfx_t_stat_of(edj_out[ch], n);
        struct cfx_t_stat st = cfx_t_stat_of(edj_out[ch] + 6000, n - 6000u); /* after the hostile samples: the normal level limit */
        printf("%s extremes ch%u: peak %.3f (whole run %.3f), %u non-finite, %u denormal\n", c->name, ch, (double)st.peak, (double)st0.peak, st0.nonfinite, st0.denormal);
        CFX_T_CHECK(st0.nonfinite == 0u && st0.denormal == 0u, "%s extremes ch%u: %u non-finite, %u denormal", c->name, ch, st0.nonfinite, st0.denormal);
        CFX_T_CHECK(st.peak < peak_limit, "%s extremes ch%u: peak %.3f over %.1f", c->name, ch, (double)st.peak, (double)peak_limit);
        /* the hostile samples are bounded too (guard +-64, written from the contract, not read from the define) plus the bounded wet part */
        CFX_T_CHECK(st0.peak < 64.0f + peak_limit, "%s extremes ch%u: peak %.3f during the hostile samples", c->name, ch, (double)st0.peak);
    }
}

/* Hostile input at neutral colour: the dry path carries the guarded sample only. +-64 and below pass bit for bit, NaN reads 0,
 * infinities and huge finite values clamp to +-64, a denormal reads 0. Stereo and mono, every rate. */
static void edj_t_hostile_neutral(const struct edj_cfg *c) {
    static const unsigned rates[] = {22050u, 44100u, 48000u, 96000u};
    static const float hin[] = {1.0e30f, -1.0e30f, (float)NAN, (float)INFINITY, -(float)INFINITY, 64.0f, -64.0f, 65.0f, -65.0f, 1.0e-40f, 0.5f, 63.99f, 3.0e38f, -3.0e38f};
    static const float hwant[] = {64.0f, -64.0f, 0.0f, 64.0f, -64.0f, 64.0f, -64.0f, 64.0f, -64.0f, 0.0f, 0.5f, 63.99f, 64.0f, -64.0f};
    const unsigned nh = (unsigned)(sizeof hin / sizeof hin[0]);
    for (unsigned r = 0; r < 4u; ++r) {
        for (unsigned chans = 1; chans <= 2u; ++chans) {
            struct cfx_processor *p = edj_make(c->effect, 0, rates[r], chans);
            if (!p) return;
            cfx_set_parameter(p, CFX_P_COLOR, 0.5f);
            const unsigned n = 4u * nh;
            for (unsigned i = 0; i < n; ++i) edj_in[0][i] = edj_in[1][i] = (i % 4u == 0u) ? hin[i / 4u] : 0.25f;
            const float *in[2] = {edj_in[0], edj_in[1]};
            float *out[2] = {edj_out[0], edj_out[1]};
            cfx_process(p, in, out, n);
            for (unsigned ch = 0; ch < chans; ++ch)
                for (unsigned i = 0; i < n; ++i) {
                    const float want = (i % 4u == 0u) ? hwant[i / 4u] : 0.25f;
                    CFX_T_CHECK(cfx_f2u(edj_out[ch][i]) == cfx_f2u(want), "%s %u Hz %uch ch%u sample %u: hostile %g gave %g, wanted %g", c->name, rates[r], chans, ch, i, (double)edj_in[ch][i],
                                (double)edj_out[ch][i], (double)want);
                }
        }
    }
}

/* Fill the standard events: a list of (id, value) at sample 0. */
#define EDJ_EV0(id, v) {0u, (id), (v)}


/* ================= independent oracles (written from the params files, never read from the production tables) ================= */

/* Piecewise-linear table of (x, y) pairs, clamped at the ends. */
static double edj_pwl(const double *xy, unsigned npts, double x) {
    if (x <= xy[0]) return xy[1];
    for (unsigned i = 1; i < npts; ++i)
        if (x <= xy[2u * i]) return xy[2u * i - 1u] + (xy[2u * i + 1u] - xy[2u * i - 1u]) * (x - xy[2u * i - 2u]) / (xy[2u * i] - xy[2u * i - 2u]);
    return xy[2u * (npts - 1u) + 1u];
}
/* The colour of an 8-bit code, -1 .. 1: codes 127 and 128 are the neutral band (params files). */
static double edj_bip(int code) { return code <= 127 ? -(double)(127 - code) / 127.0 : (code <= 128 ? 0.0 : (double)(code - 128) / 127.0); }

/* Magnitude at f of the loop's linear part: one-pole high-pass hp_hz, one-pole low-passes lp_hz and (if > 0) lp2_hz; the poles are the
 * discretised y += a (x - y), a = 1 - exp(-2 pi fc / rate), as the effect builds them. */
static double edj_loop_mag(double f, unsigned rate, double hp_hz, double lp_hz, double lp2_hz) {
    const double tp = 6.283185307179586, w = tp * f / (double)rate;
    double a1 = 1.0 - exp(-tp * lp_hz / (double)rate), ah = 1.0 - exp(-tp * hp_hz / (double)rate);
    double re1 = 1.0 - (1.0 - a1) * cos(w), im1 = (1.0 - a1) * sin(w);
    double lp = a1 / sqrt(re1 * re1 + im1 * im1);
    if (lp2_hz > 0.0) {
        double a2 = 1.0 - exp(-tp * lp2_hz / (double)rate);
        double re2 = 1.0 - (1.0 - a2) * cos(w), im2 = (1.0 - a2) * sin(w);
        lp *= a2 / sqrt(re2 * re2 + im2 * im2);
    }
    double reh = 1.0 - (1.0 - ah) * cos(w), imh = (1.0 - ah) * sin(w), dh = reh * reh + imh * imh;
    double hre = ah * reh / dh, him = -ah * imh / dh; /* the low-pass share of the high-pass pole */
    return lp * sqrt((1.0 - hre) * (1.0 - hre) + him * him);
}

/* A sine burst of frequency f (raised-cosine edges over 15 ms, 100 ms long, amplitude amp, both channels) at the start of silence; the
 * effect runs with the events; the peaks of |out - in| around the repeats k * T (k = 1 .. nrep, window -5 ms .. +130 ms) are stored.
 * The wet part is out - in because the dry path is the input itself. */
static void edj_burst_peaks(int effect, unsigned rate, const struct cfx_t_ev *ev, unsigned nev, double f, float amp, double T, unsigned nrep, double *peaks) {
    const unsigned n = (unsigned)((double)(nrep + 1u) * T * (double)rate), blen = rate / 10u, edge = rate * 15u / 1000u;
    memset(edj_in[0], 0, (size_t)n * sizeof(float));
    memset(edj_in[1], 0, (size_t)n * sizeof(float));
    for (unsigned i = 0; i < blen; ++i) {
        double env = 1.0;
        if (i < edge) env = 0.5 - 0.5 * cos(3.141592653589793 * (double)i / (double)edge);
        if (i + edge > blen) env = 0.5 - 0.5 * cos(3.141592653589793 * (double)(blen - i) / (double)edge);
        edj_in[0][i] = edj_in[1][i] = (float)((double)amp * env * sin(6.283185307179586 * f * (double)i / (double)rate));
    }
    edj_run(effect, rate, ev, nev, n, 480u);
    for (unsigned k = 1; k <= nrep; ++k) {
        unsigned a = (unsigned)(k * T * (double)rate) - rate / 200u, b = a + rate * 135u / 1000u;
        double pk = 0.0;
        for (unsigned i = a; i < b && i < n; ++i) {
            double v = fabs((double)edj_out[0][i] - (double)edj_in[0][i]);
            if (v > pk) pk = v;
        }
        peaks[k - 1u] = pk;
    }
}
/* Mean of peaks[k+1] / peaks[k] for k = first .. last-1 (0-based). */
static double edj_ratio(const double *pk, unsigned first, unsigned last) {
    double s = 0.0;
    for (unsigned k = first; k < last; ++k) s += pk[k + 1u] / pk[k];
    return s / (double)(last - first);
}

/* ================= independent models for the mutation-hardening tests (written from the params files and the cfx_tape.h header comment) ================= */

/* The tape core's time glide: d' = v, v follows clamp((dt - d) / (tau rate), +-vmax) through a lag of tau_v (1 - exp(-1 / (tau_v rate)) per sample). */
struct edj_glide { double d, v, dt, kg, av, vmax; };
static void edj_glide_init(struct edj_glide *g, double d0, double dt, double tau, double tau_v, double vmax, unsigned rate) {
    g->d = d0;
    g->v = 0.0;
    g->dt = dt;
    g->kg = 1.0 / (tau * (double)rate);
    g->av = 1.0 - exp(-1.0 / (tau_v * (double)rate));
    g->vmax = vmax;
}
static double edj_glide_step(struct edj_glide *g) {
    double vd = (g->dt - g->d) * g->kg;
    if (vd > g->vmax) vd = g->vmax;
    if (vd < -g->vmax) vd = -g->vmax;
    g->v += (vd - g->v) * g->av;
    g->d += g->v;
    return g->d;
}

/* Smoother time: a step of control `id` from `before` to `after` moves the smoothed value `sm_off` bytes into the effect struct 1 - 1/e of the way
 * after `ms` milliseconds (one time constant), one frame per call. */
static void edj_t_smoother(const char *name, int effect, size_t sm_off, int id, float before, float after, double ms) {
    const unsigned rate = 48000u;
    struct cfx_processor *p = edj_make(effect, 0, rate, 2u);
    if (!p) return;
    const struct cfx_sm *sm = (const struct cfx_sm *)((const char *)p + sm_off);
    static float z[480];
    const float *in[2] = {z, z};
    float *out[2] = {edj_aux[0], edj_aux[1]};
    cfx_set_parameter(p, id, before);
    cfx_process(p, in, out, 480u);
    const double y0 = (double)sm->y;
    cfx_set_parameter(p, id, after);
    const double t1 = (double)sm->t;
    const unsigned n = (unsigned)(ms * 0.001 * (double)rate + 0.5);
    for (unsigned i = 0; i < n; ++i) cfx_process(p, in, out, 1u);
    const double got = (t1 - y0) != 0.0 ? ((double)sm->y - y0) / (t1 - y0) : -1.0;
    CFX_T_CHECK(fabs(t1 - y0) > 1.0e-6, "%s: the control step does not move the smoother target (%.6g -> %.6g)", name, y0, t1);
    CFX_T_CHECK(fabs(got - (1.0 - exp(-1.0))) < 0.006, "%s smoother: %.4f of the step after %.0f ms, design 0.6321", name, got, ms);
}

/* HOLD rounds the delay times to whole samples (both channels, with the stereo spread), threshold 0.5; without HOLD the times are exact.
 * `spread_oct` is the spread's octave span per unit of the knob (0.8 in both effects). The PARAM code is picked so that both expected
 * times are clearly fractional. */
static void edj_t_hold_times(const char *name, int effect, size_t st_off, int spread_id, const double *ref_time, unsigned npts, double spread_oct) {
    const unsigned rate = 48000u;
    const float xs = 0.9f;
    const double spread = pow(2.0, spread_oct * ((double)xs - 0.5));
    int code = -1;
    double wl = 0.0, wr = 0.0;
    for (int c = 60; c < 200 && code < 0; ++c) {
        const double t = edj_pwl(ref_time, npts, (double)cfx_param_canon(cfx_ctl8_norm(c))) * (double)rate, f1 = fabs(t - floor(t + 0.5)), f2 = fabs(t * spread - floor(t * spread + 0.5));
        if (f1 > 0.1 && f1 < 0.4 && f2 > 0.1 && f2 < 0.4) { code = c; wl = t; wr = t * spread; }
    }
    CFX_T_CHECK(code >= 0, "%s hold: no PARAM code with clearly fractional times", name);
    if (code < 0) return;
    static const float holds[] = {0.0f, 0.3f, 0.49f, 0.5f, 0.55f, 1.0f};
    for (unsigned k = 0; k < sizeof holds / sizeof holds[0]; ++k) {
        struct cfx_processor *p = edj_make(effect, 0, rate, 2u);
        if (!p) return;
        const struct cfx_tape_st *st = (const struct cfx_tape_st *)((const char *)p + st_off);
        static float z[480];
        const float *in[2] = {z, z};
        float *out[2] = {edj_aux[0], edj_aux[1]};
        cfx_set_parameter(p, CFX_P_PARAM, cfx_ctl8_norm(code));
        cfx_set_parameter(p, spread_id, xs);
        cfx_set_parameter(p, CFX_P_HOLD, holds[k]);
        cfx_process(p, in, out, 480u);
        const int held = holds[k] >= 0.5f;
        const double want[2] = {held ? floor(wl + 0.5) : wl, held ? floor(wr + 0.5) : wr};
        for (unsigned ch = 0; ch < 2u; ++ch) {
            const double tol = held ? 0.0 : 0.02;
            CFX_T_CHECK(fabs(st[ch].dt - want[ch]) <= tol, "%s HOLD %.2f ch%u: delay target %.4f samples, design %.4f (%s)", name, (double)holds[k], ch, st[ch].dt, want[ch],
                        held ? "whole samples while held" : "exact while not held");
        }
    }
}

/* The glide of the delay time: after a PARAM step from code c0 to code c1 the delay `st[0].d` follows the model above (design numbers of the
 * effect's params file: tau, speed lag, speed limit) to within `tol` samples all the way, one frame per call for `secs` seconds, and lands on target. */
static void edj_t_glide_trajectory(const char *name, int effect, size_t st_off, const double *ref_time, unsigned npts, int type_id, float type_val, double tau, double tau_v,
                                   double vmax, double tol) {
    const unsigned rate = 48000u, n = 6u * rate;
    struct cfx_processor *p = edj_make(effect, 0, rate, 2u);
    if (!p) return;
    const struct cfx_tape_st *st = (const struct cfx_tape_st *)((const char *)p + st_off);
    static float z[480];
    const float *in[2] = {z, z};
    float *out[2] = {edj_aux[0], edj_aux[1]};
    if (type_id >= 0) cfx_set_parameter(p, type_id, type_val);
    cfx_set_parameter(p, CFX_P_PARAM, cfx_ctl8_norm(77));
    cfx_process(p, in, out, 480u);
    cfx_set_parameter(p, CFX_P_PARAM, cfx_ctl8_norm(178));
    struct edj_glide g;
    edj_glide_init(&g, edj_pwl(ref_time, npts, (double)cfx_ctl8_norm(77)) * (double)rate, edj_pwl(ref_time, npts, (double)cfx_ctl8_norm(178)) * (double)rate, tau, tau_v, vmax, rate);
    double worst = 0.0, vtop = 0.0;
    for (unsigned i = 0; i < n; ++i) {
        cfx_process(p, in, out, 1u);
        const double dm = edj_glide_step(&g), dev = fabs(st[0].d - dm);
        if (dev > worst) worst = dev;
        if (fabs(g.v) > vtop) vtop = fabs(g.v);
    }
    printf("%s glide trajectory: worst deviation %.5f samples from the model (top speed %.3f, limit %.2f)\n", name, worst, vtop, vmax);
    CFX_T_CHECK(worst <= tol, "%s glide: the delay leaves the design trajectory by %.5f samples (limit %.3f)", name, worst, tol);
    CFX_T_CHECK(fabs(st[0].d - g.dt) < 1.0e-3, "%s glide: delay %.4f does not land on %.4f", name, st[0].d, g.dt);
}

/* The send path takes at most +-8 (params files): an impulse of 40 (inside the +-64 input guard) makes exactly the wet signal of an impulse of 8,
 * the dry path passes it whole (`dry_exact`; an effect that normalises the output scales it by its gain instead). `ev` is the event list (colour and so on); the impulse is at sample 100 on channel 0 and its negative on channel 1. */
static void edj_t_send_clamp(const char *name, int effect, const struct cfx_t_ev *ev, unsigned nev, int dry_exact) {
    const unsigned rate = 48000u, n = rate / 2u;
    static float ref[2][24000];
    for (int pass = 0; pass < 2; ++pass) {
        const float a = pass ? 40.0f : 8.0f;
        memset(edj_in[0], 0, (size_t)n * sizeof(float));
        memset(edj_in[1], 0, (size_t)n * sizeof(float));
        edj_in[0][100] = a;
        edj_in[1][100] = -a;
        edj_run(effect, rate, ev, nev, n, 480u);
        if (!pass) {
            memcpy(ref[0], edj_out[0], (size_t)n * sizeof(float));
            memcpy(ref[1], edj_out[1], (size_t)n * sizeof(float));
            continue;
        }
        for (unsigned ch = 0; ch < 2u; ++ch) {
            const float sg = ch ? -1.0f : 1.0f;
            unsigned bad = 0, wet = 0;
            for (unsigned i = 0; i < n; ++i) {
                if (i == 100u) continue;
                if (cfx_f2u(edj_out[ch][i]) != cfx_f2u(ref[ch][i])) ++bad;
                if (ref[ch][i] != 0.0f) ++wet;
            }
            CFX_T_CHECK(wet > 100u, "%s send clamp: the reference render has no wet signal", name);
            CFX_T_CHECK(bad == 0u, "%s send clamp ch%u: an impulse of 40 differs from one of 8 in %u samples (the send path must clamp at +-8)", name, ch, bad);
            if (dry_exact) CFX_T_CHECK(edj_out[ch][100] == sg * 40.0f, "%s send clamp ch%u: the dry impulse is %g, expected %g", name, ch, (double)edj_out[ch][100], (double)(sg * 40.0f));
            else CFX_T_CHECK(fabs((double)edj_out[ch][100] / (double)ref[ch][100] - 5.0) < 1.0e-5, "%s send clamp ch%u: the dry impulse %g is not 5 times that of the reference %g", name, ch, (double)edj_out[ch][100], (double)ref[ch][100]);
        }
    }
}

#endif /* TEST_CFX_EDJ_COMMON_H */
