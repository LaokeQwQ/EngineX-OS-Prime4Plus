/* Test helpers of the Filter + Crush group (host side only: libm, stdio and big static buffers are fine here):
 * a deterministic music-like stimulus, a 16-bit WAV writer, an FFT band-energy report, a steady-state gain probe and a
 * timing loop. Prefix cfx_fa_. */
#ifndef TEST_CFX_FCAUDIO_H
#define TEST_CFX_FCAUDIO_H

#include <time.h>
#include "cfx_test.h"

#define CFX_FA_MUSIC_RATE 48000u
#define CFX_FA_MUSIC_N (8u * CFX_FA_MUSIC_RATE)
static float cfx_fa_mus[2][CFX_FA_MUSIC_N];
static float cfx_fa_res[2][CFX_FA_MUSIC_N];

/* 8 s at 124 BPM: kick-like thump on every beat, hat-like noise bursts on the off beats, a saw bass line, an A minor 7 chord
 * pad with stabs on 2 and 4. Deterministic (fixed noise seed), peak normalised to 0.8. */
static void cfx_fa_music(float *l, float *r, unsigned n, unsigned rate) {
    const double beat = 60.0 / 124.0, tau = 6.283185307179586;
    uint32_t seed = 12345u;
    double hat_hp = 0.0;
    static const double bass_f[8] = {55.0, 55.0, 65.41, 55.0, 49.0, 49.0, 61.74, 55.0};
    static const double chord_f[4] = {220.0, 261.63, 329.63, 392.0};
    double bass_ph = 0.0, kick_ph = 0.0, chord_ph[4][2] = {{0}};
    for (unsigned i = 0; i < n; ++i) {
        double t = (double)i / (double)rate;
        double bt = t / beat;
        double in_beat = (bt - floor(bt)) * beat; /* seconds since the beat */
        double in_eighth = fmod(t, beat * 0.5);
        unsigned eighth = (unsigned)(t / (beat * 0.5));
        /* kick */
        double kf = 48.0 + 110.0 * exp(-in_beat * 38.0);
        kick_ph += tau * kf / (double)rate;
        double kick = 0.85 * sin(kick_ph) * exp(-in_beat * 7.0) * (in_beat < 0.4 ? 1.0 : 0.0);
        if (in_beat < 0.004) kick += 0.25 * (1.0 - in_beat / 0.004);
        /* hats on the off-beat eighths */
        double hat = 0.0;
        if (eighth & 1u) {
            double w = (double)cfx_rng_f(&seed);
            double h = w - hat_hp;
            hat_hp = w;
            hat = 0.30 * h * exp(-in_eighth * 55.0);
        } else {
            hat_hp = (double)cfx_rng_f(&seed);
        }
        /* bass: band-limited saw, 16 harmonics, plucked */
        double bf = bass_f[eighth & 7u];
        bass_ph += bf / (double)rate;
        bass_ph -= floor(bass_ph);
        double bass = 0.0;
        for (int h = 1; h <= 16; ++h) bass += sin(tau * bass_ph * h) / (double)h;
        bass *= 0.30 * (2.0 / 3.14159265) * exp(-in_eighth * 6.0) * (0.4 + 0.6 * (in_eighth < 0.2 ? 1.0 : 0.6));
        /* chord pad plus stabs */
        double padl = 0.0, padr = 0.0;
        unsigned beat_no = (unsigned)bt;
        double stab = ((beat_no & 1u) ? exp(-in_beat * 5.0) : 0.15);
        for (int c = 0; c < 4; ++c) {
            for (int s = 0; s < 2; ++s) {
                double f = chord_f[c] * (s ? 1.004 : 0.996);
                chord_ph[c][s] += f / (double)rate;
                chord_ph[c][s] -= floor(chord_ph[c][s]);
                double v = 0.0;
                for (int h = 1; h <= 6; ++h) v += sin(tau * chord_ph[c][s] * h) / (double)h;
                v *= 0.045 * stab;
                if (s) padr += v; else padl += v;
            }
        }
        l[i] = (float)(kick + hat + bass + padl + 0.5 * padr);
        r[i] = (float)(kick + 0.8 * hat + bass + padr + 0.5 * padl);
    }
    float pk = 0.0f;
    for (unsigned i = 0; i < n; ++i) {
        if (fabsf(l[i]) > pk) pk = fabsf(l[i]);
        if (fabsf(r[i]) > pk) pk = fabsf(r[i]);
    }
    float g = pk > 0.0f ? 0.8f / pk : 1.0f;
    for (unsigned i = 0; i < n; ++i) { l[i] *= g; r[i] *= g; }
}

static int cfx_fa_wav(const char *path, const float *l, const float *r, unsigned n, unsigned rate) {
    FILE *f = fopen(path, "wb");
    if (!f) return -1;
    uint32_t bytes = n * 4u;
    uint8_t h[44] = {'R','I','F','F',0,0,0,0,'W','A','V','E','f','m','t',' ',16,0,0,0,1,0,2,0,0,0,0,0,0,0,0,0,4,0,16,0,'d','a','t','a',0,0,0,0};
    uint32_t v = 36u + bytes; memcpy(h + 4, &v, 4);
    v = rate; memcpy(h + 24, &v, 4);
    v = rate * 4u; memcpy(h + 28, &v, 4);
    memcpy(h + 40, &bytes, 4);
    fwrite(h, 1, 44, f);
    for (unsigned i = 0; i < n; ++i) {
        int16_t s[2];
        for (int c = 0; c < 2; ++c) {
            float x = (c ? r[i] : l[i]) * 32767.0f;
            if (x > 32767.0f) x = 32767.0f;
            if (x < -32768.0f) x = -32768.0f;
            s[c] = (int16_t)lrintf(x);
        }
        fwrite(s, 2, 2, f);
    }
    fclose(f);
    return 0;
}

/* Power spectrum of x[start .. start+len) (Hann, 4096-point FFT frames, averaged) summed into 7 bands, in dB re 1.0 amplitude. */
#define CFX_FA_NB 7
static const double cfx_fa_band_edges[CFX_FA_NB + 1] = {0.0, 100.0, 300.0, 1000.0, 3000.0, 8000.0, 16000.0, 1.0e9};
static void cfx_fa_fft(double *re, double *im, unsigned n) {
    for (unsigned i = 1, j = 0; i < n; ++i) {
        unsigned bit = n >> 1;
        for (; j & bit; bit >>= 1) j ^= bit;
        j ^= bit;
        if (i < j) { double t = re[i]; re[i] = re[j]; re[j] = t; t = im[i]; im[i] = im[j]; im[j] = t; }
    }
    for (unsigned len = 2; len <= n; len <<= 1) {
        double ang = -6.283185307179586 / (double)len;
        for (unsigned i = 0; i < n; i += len)
            for (unsigned k = 0; k < len / 2u; ++k) {
                double wr = cos(ang * (double)k), wi = sin(ang * (double)k);
                unsigned a = i + k, b = i + k + len / 2u;
                double tr = re[b] * wr - im[b] * wi, ti = re[b] * wi + im[b] * wr;
                re[b] = re[a] - tr; im[b] = im[a] - ti;
                re[a] += tr; im[a] += ti;
            }
    }
}
static void cfx_fa_bands(const float *x, unsigned start, unsigned len, unsigned rate, double *db) {
    enum { N = 4096 };
    static double re[N], im[N], acc[CFX_FA_NB];
    for (int b = 0; b < CFX_FA_NB; ++b) acc[b] = 0.0;
    unsigned frames = 0;
    for (unsigned s = start; s + N <= start + len; s += N / 2u) {
        for (unsigned i = 0; i < N; ++i) {
            double w = 0.5 - 0.5 * cos(6.283185307179586 * (double)i / (double)N);
            re[i] = (double)x[s + i] * w;
            im[i] = 0.0;
        }
        cfx_fa_fft(re, im, N);
        for (unsigned k = 1; k < N / 2u; ++k) {
            double f = (double)k * (double)rate / (double)N;
            double p = (re[k] * re[k] + im[k] * im[k]) * 4.0 / ((double)N * (double)N * 0.375);
            for (int b = 0; b < CFX_FA_NB; ++b)
                if (f >= cfx_fa_band_edges[b] && f < cfx_fa_band_edges[b + 1]) { acc[b] += p * 0.5; break; }
        }
        ++frames;
    }
    for (int b = 0; b < CFX_FA_NB; ++b) db[b] = 10.0 * log10((frames ? acc[b] / (double)frames : 0.0) + 1e-20);
}
static void cfx_fa_print_bands(const char *label, const float *x, unsigned start, unsigned len, unsigned rate) {
    double db[CFX_FA_NB];
    cfx_fa_bands(x, start, len, rate, db);
    printf("  %-22s <100 %6.1f | 100-300 %6.1f | 300-1k %6.1f | 1-3k %6.1f | 3-8k %6.1f | 8-16k %6.1f | >16k %6.1f dB\n", label, db[0], db[1], db[2],
           db[3], db[4], db[5], db[6]);
}

/* Steady-state gain of a prepared mono processor at one sine frequency: projects the last half of the output on the input
 * sine (Hann window). The processor must be fresh; colour and param are set before the first sample. */
static double cfx_fa_gain(int effect, unsigned rate, float colour, float param, double freq, float amp) {
    struct cfx_processor *p = cfx_t_make(effect, 2, rate, 1u);
    if (!p) return 0.0;
    unsigned n = rate * 6u / 10u;
    cfx_t_gen_sine(cfx_t_in[0], n, freq, rate, amp);
    const float *in[2] = {cfx_t_in[0], NULL};
    float *out[2] = {cfx_t_out[0][0], NULL};
    struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, colour}, {0, CFX_P_PARAM, param}};
    cfx_t_render(p, in, out, n, 480u, ev, 2u, 0, 0);
    double sr = 0, si = 0, w2 = 0;
    for (unsigned i = n / 2u; i < n; ++i) {
        double w = 0.5 - 0.5 * cos(6.283185307179586 * (double)(i - n / 2u) / (double)(n - n / 2u));
        double ph = 6.283185307179586 * freq * (double)i / (double)rate;
        sr += w * (double)cfx_t_out[0][0][i] * sin(ph);
        si += w * (double)cfx_t_out[0][0][i] * cos(ph);
        w2 += w;
    }
    return 2.0 * sqrt(sr * sr + si * si) / (w2 * (double)amp);
}


/* FNV-1a over the bit patterns of a float buffer: fixed expected values are pinned with it (identical on armhf and arm64). */
static uint32_t cfx_fa_fnv(uint32_t h, const float *x, unsigned n) {
    for (unsigned i = 0; i < n; ++i) { uint32_t u; memcpy(&u, &x[i], 4); h = (h ^ u) * 16777619u; }
    return h;
}

/* The hostile-input contract on the dry/neutral path, with fixed expectations written from the contract (cfx_prim.h: |x| <= 64 passes
 * bit for bit, NaN is 0, anything beyond +-64 and infinities clamp to +-64): at the neutral centre the output is exactly that value;
 * engaged (any colour, both sides, resonance / tone at the maximum) it stays finite, bounded by 64 + the wet limiter, and clean audio
 * afterwards is not disturbed beyond the settling of the filter state. */
static void cfx_fa_hostile(int effect, const char *name, float engaged_bound) {
    static const float in_v[] = {(float)NAN, (float)INFINITY, -(float)INFINITY, 1.0e30f, -1.0e30f, 3.0e38f, 40.0f, -40.0f, 64.0f, -64.0f, 64.5f, 65.0f, 100.0f, 17.0f, -16.5f};
    static const float want[] = {0.0f, 64.0f, -64.0f, 64.0f, -64.0f, 64.0f, 40.0f, -40.0f, 64.0f, -64.0f, 64.0f, 64.0f, 64.0f, 17.0f, -16.5f};
    const unsigned nv = sizeof in_v / sizeof in_v[0];
    for (unsigned chans = 1u; chans <= 2u; ++chans)
        for (int centre = 127; centre <= 128; ++centre) {
            struct cfx_processor *p = cfx_t_make(effect, 0, 48000u, chans);
            unsigned n = 8u * nv;
            for (unsigned i = 0; i < n; ++i) { cfx_t_in[0][i] = in_v[(i / 8u) % nv]; cfx_t_in[1][i] = in_v[(i / 8u + 3u) % nv]; }
            const float *in[2] = {cfx_t_in[0], chans > 1u ? cfx_t_in[1] : NULL};
            float *out[2] = {cfx_t_out[0][0], chans > 1u ? cfx_t_out[0][1] : NULL};
            struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, (float)centre / 255.0f}, {0, CFX_P_PARAM, 1.0f}};
            cfx_t_render(p, in, out, n, 61u, ev, 2u, 0, 0);
            unsigned bad = 0;
            for (unsigned i = 0; i < n; ++i) {
                if (cfx_t_out[0][0][i] != want[(i / 8u) % nv]) ++bad;
                if (chans > 1u && cfx_t_out[0][1][i] != want[(i / 8u + 3u) % nv]) ++bad;
            }
            CFX_T_CHECK(bad == 0u, "%s neutral code %d %uch: %u samples differ from the guarded input (NaN 0, +-inf and |x|>64 -> +-64, else bit for bit)", name, centre, chans, bad);
        }
    static const int codes[] = {0, 30, 126, 129, 200, 255};
    for (unsigned k = 0; k < sizeof codes / sizeof codes[0]; ++k) {
        struct cfx_processor *p = cfx_t_make(effect, 0, 48000u, 2u);
        unsigned n = 4800u;
        for (unsigned i = 0; i < n; ++i) {
            cfx_t_in[0][i] = 0.3f * (float)sin(i * 0.05);
            cfx_t_in[1][i] = cfx_t_in[0][i];
            if ((i & 255u) < 3u) { cfx_t_in[0][i] = in_v[(i / 256u + (i & 255u)) % nv]; cfx_t_in[1][i] = in_v[(i / 256u + (i & 255u) + 5u) % nv]; }
        }
        const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
        float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
        struct cfx_t_ev ev[2] = {{0, CFX_P_COLOR, (float)codes[k] / 255.0f}, {0, CFX_P_PARAM, 1.0f}};
        cfx_t_render(p, in, out, n, 480u, ev, 2u, 0, 0);
        for (unsigned ch = 0; ch < 2u; ++ch) {
            struct cfx_t_stat st = cfx_t_stat_of(cfx_t_out[0][ch], n);
            CFX_T_CHECK(st.nonfinite == 0u && st.denormal == 0u && st.peak <= engaged_bound, "%s code %d ch%u: hostile bursts give %u non-finite, %u denormal, peak %.3f (bound %.1f)", name,
                        codes[k], ch, st.nonfinite, st.denormal, (double)st.peak, (double)engaged_bound);
        }
    }
}


/* The first move out of the neutral band must not depend on where PARAM was before: instance A has PARAM at the final value all along,
 * instance B had another value while neutral and receives the final PARAM together with the colour move. Both outputs must be bit-equal
 * from that sample on (the resonance / tone smoother takes its value at once while the wet share is 0). */
static void cfx_fa_first_move(int effect, const char *name, int code, float param_final, float param_before) {
    const unsigned rate = 48000u, n = rate / 2u, t0 = rate / 4u;
    cfx_t_gen_noise(cfx_t_in[0], n, 0.4f, 91u);
    const float *in[2] = {cfx_t_in[0], NULL};
    for (unsigned k = 0; k < 2u; ++k) {
        struct cfx_processor *p = cfx_t_make(effect, k, rate, 1u);
        float *out[2] = {cfx_t_out[k][0], NULL};
        struct cfx_t_ev ev[4] = {{0, CFX_P_PARAM, k ? param_before : param_final}, {0, CFX_P_COLOR, 0.5f}, {t0, CFX_P_PARAM, param_final}, {t0, CFX_P_COLOR, (float)code / 255.0f}};
        cfx_t_render(p, in, out, n, 97u, ev, 4u, 0, 0);
    }
    unsigned diff = 0;
    for (unsigned i = t0; i < n; ++i) if (cfx_t_out[0][0][i] != cfx_t_out[1][0][i]) ++diff;
    CFX_T_CHECK(diff == 0u, "%s: the first move to code %d depends on the earlier PARAM (%u samples differ)", name, code, diff);
}

static double cfx_fa_now(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (double)ts.tv_sec + 1e-9 * (double)ts.tv_nsec;
}

#endif /* TEST_CFX_FCAUDIO_H */
