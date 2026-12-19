/* cfx_music: writes the deterministic music test signal as a WAV file.
 *   cfx_music OUT.wav [--rate 48000] [--duration 8] [--seed 1] [--format pcm16|pcm24|float32] [--mono] [--hash]
 * See cfx_music.h for what the signal is. */
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "cfx_wav.h"
#include "cfx_music.h"

static uint64_t fnv_floats(const float *const *p, unsigned ch, size_t n) {
    uint64_t h = 1469598103934665603ull;
    for (size_t i = 0; i < n; ++i)
        for (unsigned c = 0; c < ch; ++c) {
            uint32_t u = cfx_f2u(p[c][i]);
            for (int b = 0; b < 4; ++b) { h ^= (u >> (8 * b)) & 0xffu; h *= 1099511628211ull; }
        }
    return h;
}

int main(int argc, char **argv) {
    const char *out = NULL;
    unsigned rate = 48000, mono = 0, hash = 0;
    double dur = 8.0;
    unsigned long seed = 1;
    int fmt = CFX_WAV_PCM16;
    for (int i = 1; i < argc; ++i) {
        if (!strcmp(argv[i], "--rate") && i + 1 < argc) rate = (unsigned)atoi(argv[++i]);
        else if (!strcmp(argv[i], "--duration") && i + 1 < argc) dur = atof(argv[++i]);
        else if (!strcmp(argv[i], "--seed") && i + 1 < argc) seed = strtoul(argv[++i], NULL, 10);
        else if (!strcmp(argv[i], "--format") && i + 1 < argc) {
            const char *f = argv[++i];
            fmt = !strcmp(f, "pcm24") ? CFX_WAV_PCM24 : (!strcmp(f, "float32") ? CFX_WAV_F32 : CFX_WAV_PCM16);
        } else if (!strcmp(argv[i], "--mono")) mono = 1;
        else if (!strcmp(argv[i], "--hash")) hash = 1;
        else if (argv[i][0] != '-' && !out) out = argv[i];
        else { fprintf(stderr, "usage: cfx_music OUT.wav [--rate R] [--duration S] [--seed N] [--format pcm16|pcm24|float32] [--mono] [--hash]\n"); return 2; }
    }
    if (rate < 8000 || rate > 192000 || !(dur >= 1.0 && dur <= 120.0)) { fprintf(stderr, "rate or duration out of range\n"); return 2; }
    size_t n = (size_t)(dur * (double)rate + 0.5);
    float *l = (float *)malloc(n * sizeof(float)), *r = (float *)malloc(n * sizeof(float));
    if (!l || !r || cfx_music_render(l, r, n, rate, (uint32_t)seed) != 0) { fprintf(stderr, "render failed\n"); return 1; }
    if (mono) for (size_t i = 0; i < n; ++i) l[i] = 0.5f * (l[i] + r[i]);
    const float *p[2] = {l, mono ? l : r};
    unsigned ch = mono ? 1u : 2u;
    if (out && cfx_wav_write(out, rate, ch, n, p, fmt) != 0) { fprintf(stderr, "cannot write %s\n", out); return 1; }
    double s = 0.0, pk = 0.0;
    for (size_t i = 0; i < n; ++i) for (unsigned c = 0; c < ch; ++c) { double v = p[c][i]; s += v * v; if (v < 0) v = -v; if (v > pk) pk = v; }
    fprintf(stderr, "music: %zu frames at %u Hz, rms %.2f dBFS, peak %.2f dBFS\n", n, rate, 10.0 * log10(s / (double)(n * ch)), 20.0 * log10(pk));
    if (hash) printf("hash=%016llx\n", (unsigned long long)fnv_floats(p, ch, n));
    free(l);
    free(r);
    return 0;
}
