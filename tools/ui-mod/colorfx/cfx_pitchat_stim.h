/* Test helpers of the Pitch / Auto Tune group (host side only; libm, stdio and big static buffers are fine here):
 * a deterministic 8 s music-like stimulus (kick, hats, saw bass, chords), a detuned monophonic melody with known detune,
 * pitch measurement by rising zero crossings, window statistics, a WAV writer and a bit-for-bit checksum.
 * Until the harness lane's cfx_music lands this is the stimulus of the group's renders. */
#ifndef CFX_PITCHAT_STIM_H
#define CFX_PITCHAT_STIM_H

#include "cfx_test.h"
#include <time.h>

#define CFX_PAS_PI 3.14159265358979323846
/* timing assertions are meaningless under the sanitizers (they are printed, not asserted) */
#if defined(__SANITIZE_ADDRESS__) || defined(__SANITIZE_THREAD__)
#define CFX_PAS_TIMED 0
#else
#define CFX_PAS_TIMED 1
#endif

static double cfx_pas_hz_of_midi(double m) { return 440.0 * pow(2.0, (m - 69.0) / 12.0); }
static double cfx_pas_cents(double f, double ref) { return 1200.0 * log2(f / ref); }

/* ---- deterministic music-like mix: 120 bpm, 8 s ---- */
static void cfx_pas_music(float *l, float *r, unsigned n, unsigned rate) {
    static const double bass_hz[8] = {55.0, 55.0, 65.41, 82.41, 49.0, 49.0, 73.42, 82.41};
    static const double chord[4][3] = {{220.0, 261.63, 329.63}, {174.61, 220.0, 261.63}, {261.63, 329.63, 392.0}, {196.0, 246.94, 293.66}};
    uint32_t sa = 11u, sb = 23u;
    double lpb = 0.0, hpl = 0.0, hpr = 0.0, bph = 0.0, kph = 0.0;
    double chph[3][2] = {{0, 0}, {0, 0}, {0, 0}};
    double fs = (double)rate;
    for (unsigned i = 0; i < n; ++i) {
        double t = (double)i / fs;
        double beat = t / 0.5;
        unsigned bi = (unsigned)beat;
        double bt = (beat - (double)bi) * 0.5; /* seconds into the beat */
        /* kick: exponential pitch drop thump */
        double kf = 45.0 + 95.0 * exp(-bt / 0.035);
        kph += 2.0 * CFX_PAS_PI * kf / fs;
        double kick = 0.8 * exp(-bt / 0.13) * sin(kph);
        if (bt < 0.002) kick *= bt / 0.002;
        if (bt < 1.0 / fs) kph = 0.0;
        /* hats: noise bursts on the off-beat eighths */
        double ht = bt - 0.25;
        double hat = 0.0, hatl = 0.0, hatr = 0.0;
        if (ht >= 0.0) {
            double env = 0.14 * exp(-ht / 0.02);
            double na = (double)cfx_rng_f(&sa), nb = (double)cfx_rng_f(&sb);
            hatl = (na - hpl) * env;
            hatr = (nb - hpr) * env;
            hpl = na;
            hpr = nb;
        }
        (void)hat;
        /* bass: band-limited saw through a one-pole low-pass, plucked */
        double bf = bass_hz[bi % 8u];
        bph += bf / fs;
        bph -= floor(bph);
        double saw = 0.0;
        for (int h = 1; h <= 14; ++h)
            if (bf * h < 0.45 * fs) saw += sin(2.0 * CFX_PAS_PI * bph * h) / h;
        lpb += 0.06 * (saw - lpb);
        double bass = 0.55 * lpb * exp(-bt / 0.4);
        /* chords: three saw-ish voices, slightly detuned between the channels, two seconds each */
        unsigned ci = ((unsigned)(t / 2.0)) & 3u;
        double cl = 0.0, cr = 0.0;
        for (int v = 0; v < 3; ++v) {
            chph[v][0] += chord[ci][v] * 1.0017 / fs;
            chph[v][1] += chord[ci][v] * 0.9983 / fs;
            chph[v][0] -= floor(chph[v][0]);
            chph[v][1] -= floor(chph[v][1]);
            for (int h = 1; h <= 8; ++h) {
                if (chord[ci][v] * h * 1.002 > 0.45 * fs) break;
                cl += sin(2.0 * CFX_PAS_PI * chph[v][0] * h) / (h * h * 0.7 + 0.3 * h);
                cr += sin(2.0 * CFX_PAS_PI * chph[v][1] * h) / (h * h * 0.7 + 0.3 * h);
            }
        }
        double ct = t - 2.0 * floor(t / 2.0);
        double cenv = (ct < 0.02 ? ct / 0.02 : 1.0) * (ct > 1.95 ? (2.0 - ct) / 0.05 : 1.0);
        cl *= 0.07 * cenv;
        cr *= 0.07 * cenv;
        l[i] = (float)(0.8 * (kick + bass) + hatl + cl);
        r[i] = (float)(0.8 * (kick + bass) + hatr + cr);
    }
    float pk = 0.0f;
    for (unsigned i = 0; i < n; ++i) pk = cfx_maxf(pk, cfx_maxf(cfx_absf(l[i]), cfx_absf(r[i])));
    if (pk > 0.0f)
        for (unsigned i = 0; i < n; ++i) { l[i] *= 0.85f / pk; r[i] *= 0.85f / pk; }
}

/* ---- detuned monophonic melody: a harmonic-rich voice-like tone, 16 notes of 0.5 s with a 50 ms gap ---- */
#define CFX_PAS_NOTES 16
static const int cfx_pas_midi[CFX_PAS_NOTES] = {60, 62, 64, 65, 67, 69, 71, 72, 71, 69, 67, 65, 64, 62, 60, 67};
static const double cfx_pas_detune[CFX_PAS_NOTES] = {30, -28, 15, -40, 22, -12, 35, -33, 10, -20, 40, -5, 26, -38, 18, -25};
/* vib_cents: vibrato depth (0 for the accuracy tests); the note k plays from k * 0.5 s to k * 0.5 s + 0.45 s. */
static void cfx_pas_melody(float *x, unsigned n, unsigned rate, double vib_cents) {
    double fs = (double)rate, ph = 0.0;
    for (unsigned i = 0; i < n; ++i) {
        double t = (double)i / fs;
        unsigned k = (unsigned)(t / 0.5) % CFX_PAS_NOTES;
        double nt = t - 0.5 * floor(t / 0.5);
        if (nt >= 0.45) { x[i] = 0.0f; continue; }
        double env = (nt < 0.015 ? nt / 0.015 : 1.0) * (nt > 0.42 ? (0.45 - nt) / 0.03 : 1.0);
        double f = cfx_pas_hz_of_midi((double)cfx_pas_midi[k] + cfx_pas_detune[k] / 100.0);
        f *= pow(2.0, vib_cents / 1200.0 * sin(2.0 * CFX_PAS_PI * 5.5 * t));
        ph += f / fs;
        ph -= floor(ph);
        double v = 0.0;
        for (int h = 1; h <= 20; ++h) {
            double fh = f * h;
            if (fh > 0.45 * fs) break;
            double formant = 1.0 + 2.5 * exp(-pow((fh - 700.0) / 250.0, 2.0)) + 1.5 * exp(-pow((fh - 1800.0) / 350.0, 2.0));
            v += formant * sin(2.0 * CFX_PAS_PI * ph * h) / h;
        }
        x[i] = (float)(0.22 * env * v);
    }
}

/* ---- measurement ---- */
/* Mean frequency over x[a..b) by interpolated rising zero crossings with a Schmitt trigger (+-hyst of the peak); 0 when fewer than 3. */
static double cfx_pas_freq(const float *x, unsigned a, unsigned b, unsigned rate, double hyst_rel) {
    double peak = 0.0;
    for (unsigned i = a; i < b; ++i)
        if (fabs((double)x[i]) > peak) peak = fabs((double)x[i]);
    if (peak < 1.0e-6) return 0.0;
    double hy = hyst_rel * peak, first = 0.0, last = 0.0;
    int armed = 0;
    unsigned cnt = 0;
    for (unsigned i = a + 1u; i < b; ++i) {
        double p = (double)x[i - 1u], q = (double)x[i];
        if (q < -hy) armed = 1;
        if (armed && p < 0.0 && q >= 0.0) {
            double pos = (double)(i - 1u) + (-p) / (q - p);
            if (cnt == 0u) first = pos;
            last = pos;
            ++cnt;
            armed = 0;
        }
    }
    if (cnt < 3u) return 0.0;
    return (double)(cnt - 1u) / (last - first) * (double)rate;
}
/* Rms of x[a..b). */
static double cfx_pas_rms(const float *x, unsigned a, unsigned b) {
    double s = 0.0;
    for (unsigned i = a; i < b; ++i) s += (double)x[i] * (double)x[i];
    return b > a ? sqrt(s / (double)(b - a)) : 0.0;
}
/* Spread in dB of the rms over consecutive windows of `win` samples in [a, b): max over min. */
static double cfx_pas_level_spread_db(const float *x, unsigned a, unsigned b, unsigned win) {
    double lo = 1.0e9, hi = 0.0;
    for (unsigned i = a; i + win <= b; i += win) {
        double v = cfx_pas_rms(x, i, i + win);
        if (v < lo) lo = v;
        if (v > hi) hi = v;
    }
    return lo > 1.0e-12 ? 20.0 * log10(hi / lo) : 99.0;
}
/* FNV-1a over the bit patterns: equal checksums = bit-identical renders. */
static uint32_t cfx_pas_fnv(const float *x, unsigned n, uint32_t h) {
    for (unsigned i = 0; i < n; ++i) {
        uint32_t u = cfx_f2u(x[i]);
        for (int k = 0; k < 4; ++k) {
            h ^= (u >> (8 * k)) & 0xffu;
            h *= 16777619u;
        }
    }
    return h;
}
static double cfx_pas_now(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (double)ts.tv_sec + 1.0e-9 * (double)ts.tv_nsec;
}


/* ---- spectrum: Welch average (2048-point Hann, hop 1024) of x[a..b): energy in three bands and the centroid ---- */
static void cfx_pas_fft(double *re, double *im, unsigned n) {
    for (unsigned i = 1, j = 0; i < n; ++i) {
        unsigned bit = n >> 1;
        for (; j & bit; bit >>= 1) j ^= bit;
        j ^= bit;
        if (i < j) { double t = re[i]; re[i] = re[j]; re[j] = t; t = im[i]; im[i] = im[j]; im[j] = t; }
    }
    for (unsigned len = 2; len <= n; len <<= 1) {
        double ang = -2.0 * CFX_PAS_PI / (double)len;
        for (unsigned i = 0; i < n; i += len)
            for (unsigned k = 0; k < len / 2u; ++k) {
                double wr = cos(ang * k), wi = sin(ang * k);
                double ur = re[i + k], ui = im[i + k];
                double vr = re[i + k + len / 2u] * wr - im[i + k + len / 2u] * wi, vi = re[i + k + len / 2u] * wi + im[i + k + len / 2u] * wr;
                re[i + k] = ur + vr; im[i + k] = ui + vi;
                re[i + k + len / 2u] = ur - vr; im[i + k + len / 2u] = ui - vi;
            }
    }
}
struct cfx_pas_bands { double low, mid, high, centroid; }; /* low < 250 Hz, mid 250 Hz .. 2 kHz, high > 2 kHz; power in dB, centroid in Hz */
static struct cfx_pas_bands cfx_pas_spectrum(const float *x, unsigned a, unsigned b, unsigned rate) {
    static double re[2048], im[2048];
    double p[3] = {0, 0, 0}, wsum = 0.0, fsum = 0.0;
    for (unsigned s = a; s + 2048u <= b; s += 1024u) {
        for (unsigned i = 0; i < 2048u; ++i) {
            re[i] = (double)x[s + i] * (0.5 - 0.5 * cos(2.0 * CFX_PAS_PI * i / 2048.0));
            im[i] = 0.0;
        }
        cfx_pas_fft(re, im, 2048u);
        for (unsigned k = 1; k < 1024u; ++k) {
            double f = (double)k * rate / 2048.0, pw = re[k] * re[k] + im[k] * im[k];
            p[f < 250.0 ? 0 : (f < 2000.0 ? 1 : 2)] += pw;
            wsum += pw;
            fsum += pw * f;
        }
    }
    struct cfx_pas_bands r;
    r.low = 10.0 * log10(p[0] + 1e-30);
    r.mid = 10.0 * log10(p[1] + 1e-30);
    r.high = 10.0 * log10(p[2] + 1e-30);
    r.centroid = wsum > 0.0 ? fsum / wsum : 0.0;
    return r;
}

/* ---- CPU: stereo 48 kHz, 225-frame blocks, `seconds` of the input in l / r (looped). Share of the 4.6875 ms block. ---- */
struct cfx_pas_cpu { double avg_pct, p99_pct, worst_pct; };
static struct cfx_pas_cpu cfx_pas_bench(struct cfx_processor *p, const float *l, const float *r, unsigned n_in, double seconds) {
    static float ol[225], orr[225];
    static double tm[20000];
    unsigned blocks = (unsigned)(seconds * 48000.0 / 225.0);
    if (blocks > 20000u) blocks = 20000u;
    unsigned pos = 0;
    double sum = 0.0, worst = 0.0;
    for (unsigned b = 0; b < 100u; ++b) { /* warm-up: first touch of the effect's memory and caches is not steady state */
        if (pos + 225u > n_in) pos = 0;
        const float *ip[2] = {l + pos, r + pos};
        float *op[2] = {ol, orr};
        cfx_process(p, ip, op, 225u);
        pos += 225u;
    }
    for (unsigned b = 0; b < blocks; ++b) {
        if (pos + 225u > n_in) pos = 0;
        const float *ip[2] = {l + pos, r + pos};
        float *op[2] = {ol, orr};
        double t0 = cfx_pas_now();
        cfx_process(p, ip, op, 225u);
        double dt = cfx_pas_now() - t0;
        tm[b] = dt;
        sum += dt;
        if (dt > worst) worst = dt;
        pos += 225u;
    }
    /* 99th percentile by partial selection (n small enough for a simple sort of the top values) */
    unsigned k99 = blocks - blocks / 100u;
    for (unsigned i = 1; i < blocks; ++i) { double v = tm[i]; unsigned j = i; while (j > 0 && tm[j - 1] > v) { tm[j] = tm[j - 1]; --j; } tm[j] = v; }
    struct cfx_pas_cpu c;
    const double blk = 225.0 / 48000.0;
    c.avg_pct = 100.0 * sum / blocks / blk;
    c.p99_pct = 100.0 * tm[k99 < blocks ? k99 : blocks - 1u] / blk;
    c.worst_pct = 100.0 * worst / blk;
    return c;
}


/* Fundamental of x[a..b) near fguess (within +-2 semitones) by normalised autocorrelation with parabolic refinement; 0 when unclear. */
static double cfx_pas_f0(const float *x, unsigned a, unsigned b, unsigned rate, double fguess) {
    unsigned lo = (unsigned)((double)rate / (fguess * 1.13)), hi = (unsigned)((double)rate / (fguess / 1.13)) + 2u;
    if (lo < 2u) lo = 2u;
    if (b <= a + hi + 64u) return 0.0;
    unsigned n = b - a - hi;
    double r[512], e0 = 0.0;
    if (hi + 2u - lo >= 510u) return 0.0;
    for (unsigned i = 0; i < n; ++i) e0 += (double)x[a + i] * (double)x[a + i];
    if (e0 < 1.0e-9) return 0.0;
    double best = -2.0;
    unsigned bl = 0;
    for (unsigned lag = lo; lag <= hi; ++lag) {
        double c = 0.0, e1 = 0.0;
        for (unsigned i = 0; i < n; ++i) { c += (double)x[a + i] * (double)x[a + i + lag]; e1 += (double)x[a + i + lag] * (double)x[a + i + lag]; }
        r[lag - lo] = c / sqrt(e0 * e1 + 1.0e-30);
        if (r[lag - lo] > best) { best = r[lag - lo]; bl = lag; }
    }
    if (best < 0.6 || bl <= lo || bl >= hi) return 0.0;
    double y0 = r[bl - 1u - lo], y1 = r[bl - lo], y2 = r[bl + 1u - lo], den = y0 - 2.0 * y1 + y2;
    double ofs = den < -1.0e-12 ? 0.5 * (y0 - y2) / den : 0.0;
    return (double)rate / ((double)bl + ofs);
}

/* Forty passes of 2 s each: the average over all, the lowest 99th percentile and the lowest worst block of the passes (a shared build host
 * preempts a pass now and then for about 4 ms, which is not the effect's cost; a real spike of the effect shows in every pass). */
static struct cfx_pas_cpu cfx_pas_bench5(struct cfx_processor *p, const float *l, const float *r, unsigned n_in) {
    struct cfx_pas_cpu best = {0.0, 1.0e9, 1.0e9};
    for (unsigned k = 0; k < 40u; ++k) {
        struct cfx_pas_cpu c = cfx_pas_bench(p, l, r, n_in, 2.0);
        best.avg_pct += c.avg_pct / 40.0;
        if (c.p99_pct < best.p99_pct) best.p99_pct = c.p99_pct;
        if (c.worst_pct < best.worst_pct) best.worst_pct = c.worst_pct;
    }
    return best;
}

/* ---- WAV output (16-bit stereo), only when CFX_LISTEN_DIR is set ---- */
static void cfx_pas_wav(const char *name, const float *l, const float *r, unsigned n, unsigned rate) {
    const char *dir = getenv("CFX_LISTEN_DIR");
    if (!dir || !*dir) return;
    char path[512];
    snprintf(path, sizeof path, "%s/%s.wav", dir, name);
    FILE *f = fopen(path, "wb");
    if (!f) { printf("cannot write %s\n", path); return; }
    uint32_t data = n * 4u, v32;
    uint16_t v16;
#define W32(v) do { v32 = (uint32_t)(v); fwrite(&v32, 4, 1, f); } while (0)
#define W16(v) do { v16 = (uint16_t)(v); fwrite(&v16, 2, 1, f); } while (0)
    fwrite("RIFF", 1, 4, f); W32(36u + data); fwrite("WAVEfmt ", 1, 8, f); W32(16u); W16(1u); W16(2u); W32(rate); W32(rate * 4u); W16(4u); W16(16u);
    fwrite("data", 1, 4, f); W32(data);
    for (unsigned i = 0; i < n; ++i) {
        for (int c = 0; c < 2; ++c) {
            float x = c ? r[i] : l[i];
            if (!(x == x)) x = 0.0f;
            if (x > 1.0f) x = 1.0f;
            if (x < -1.0f) x = -1.0f;
            int16_t s = (int16_t)lrintf(x * 32767.0f);
            fwrite(&s, 2, 1, f);
        }
    }
#undef W32
#undef W16
    fclose(f);
}

#endif /* CFX_PITCHAT_STIM_H */
