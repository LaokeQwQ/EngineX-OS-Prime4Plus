/* Test signal generators for the harness: music, noise, sine:F, sweep, impulse[:at], silence, dc.
 * Spec strings: "music", "noise[:amp]", "sine:FREQ[:amp]", "sweep[:amp]" (log, 20 Hz to 0.499 x rate over the whole length),
 * "impulse[:at_seconds[:amp]]", "silence", "dc[:amp]". Stereo noise has an independent stream per channel; every other
 * generator puts the same signal on both channels (music is a true stereo mix). Deterministic: double sin/exp from
 * cfx_hmath.h and the module's float noise, so a render hashes the same on armhf and arm64 (-ffp-contract=off). */
#ifndef CFX_GEN_H
#define CFX_GEN_H

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "cfx_hmath.h"
#include "cfx_music.h"

/* Splits "a:b:c" in place; returns the number of fields (up to max). */
static inline unsigned cfx_gen_split(char *s, char **f, unsigned max) {
    unsigned n = 0;
    while (n < max) {
        f[n++] = s;
        char *c = strchr(s, ':');
        if (!c) break;
        *c = 0;
        s = c + 1;
    }
    return n;
}

/* Fills out[0..channels-1], each n floats. Returns 0, or -1 with a message. */
static inline int cfx_gen_make(const char *spec, float *const *out, unsigned channels, size_t n, unsigned rate, uint32_t seed, char *err, size_t errn) {
    char buf[128];
    char *f[4];
    if (strlen(spec) >= sizeof buf) { snprintf(err, errn, "generator spec too long"); return -1; }
    strcpy(buf, spec);
    unsigned nf = cfx_gen_split(buf, f, 4);
    const char *name = f[0];
    double fr = (double)rate;
    if (!strcmp(name, "music")) {
        float *l = out[0], *r = out[channels > 1 ? 1 : 0];
        float *tmp = NULL;
        if (channels == 1) { tmp = (float *)malloc(n * sizeof(float)); r = tmp; if (!tmp) { snprintf(err, errn, "out of memory"); return -1; } }
        if (cfx_music_render(l, r, n, rate, seed ? seed : 1u) != 0) { free(tmp); snprintf(err, errn, "out of memory"); return -1; }
        if (channels == 1) { for (size_t i = 0; i < n; ++i) l[i] = 0.5f * (l[i] + r[i]); free(tmp); }
    } else if (!strcmp(name, "noise")) {
        float amp = nf > 1 ? (float)atof(f[1]) : 0.25f;
        for (unsigned c = 0; c < channels; ++c) {
            uint32_t s = (seed ? seed : 1u) * 2654435761u + 0x9e3779b9u * (c + 1u);
            if (!s) s = 1u;
            for (size_t i = 0; i < n; ++i) out[c][i] = amp * cfx_rng_f(&s);
        }
    } else if (!strcmp(name, "sine")) {
        if (nf < 2) { snprintf(err, errn, "sine needs a frequency: sine:F[:amp]"); return -1; }
        double fq = atof(f[1]);
        double amp = nf > 2 ? atof(f[2]) : 0.5, ph = 0.0, inc = fq / fr;
        if (!(fq > 0.0) || fq >= fr * 0.5) { snprintf(err, errn, "sine frequency out of range"); return -1; }
        for (size_t i = 0; i < n; ++i) {
            float v = (float)(amp * cfx_h_sin_turns(ph));
            for (unsigned c = 0; c < channels; ++c) out[c][i] = v;
            ph += inc;
            ph -= cfx_h_floor(ph);
        }
    } else if (!strcmp(name, "sweep")) {
        double amp = nf > 1 ? atof(f[1]) : 0.5;
        double f0 = 20.0, f1 = 0.499 * fr, T = (double)n / fr;
        double k = cfx_h_log(f1 / f0) / T;
        for (size_t i = 0; i < n; ++i) {
            double t = (double)i / fr;
            double ph = f0 / k * (cfx_h_exp(k * t) - 1.0);
            float v = (float)(amp * cfx_h_sin_turns(ph));
            for (unsigned c = 0; c < channels; ++c) out[c][i] = v;
        }
    } else if (!strcmp(name, "impulse")) {
        double at = nf > 1 ? atof(f[1]) : 0.0, amp = nf > 2 ? atof(f[2]) : 1.0;
        for (unsigned c = 0; c < channels; ++c) memset(out[c], 0, n * sizeof(float));
        size_t p = (size_t)(at * fr + 0.5);
        if (p < n)
            for (unsigned c = 0; c < channels; ++c) out[c][p] = (float)amp;
    } else if (!strcmp(name, "silence")) {
        for (unsigned c = 0; c < channels; ++c) memset(out[c], 0, n * sizeof(float));
    } else if (!strcmp(name, "dc")) {
        float amp = nf > 1 ? (float)atof(f[1]) : 0.5f;
        for (unsigned c = 0; c < channels; ++c)
            for (size_t i = 0; i < n; ++i) out[c][i] = amp;
    } else {
        snprintf(err, errn, "unknown generator '%s' (music, noise, sine:F, sweep, impulse[:at], silence, dc)", name);
        return -1;
    }
    return 0;
}

#endif /* CFX_GEN_H */
