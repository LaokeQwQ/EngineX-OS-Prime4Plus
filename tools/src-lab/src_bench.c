/* src-lab (#464): CPU and memory of every method and rate pair.
 *
 * Converts SECONDS of stereo noise per configuration in blocks that give
 * about 225 output frames (the Gen-1 player block at 96 kHz), and prints one
 * CSV row per configuration on stdout:
 *
 *   method,in,out,taps_per_phase,path,ns_per_out_frame,cpu_pct_one_core,
 *   worst_block_us,block_budget_pct,table_bytes,state_bytes,init_ms,latency_ms,misses
 *
 * cpu_pct_one_core is the share of one core that one stereo stream takes in
 * real time. CPU uses per-block minima; worst_block_us and misses include all three passes (see
 * tools/ui-mod/test_rt_budget.c). Numbers are only meaningful when run
 * natively: under qemu-user they measure the emulator.
 *
 *   src_bench [SECONDS]      (default 10)
 */
#define _POSIX_C_SOURCE 200809L
#include "src_lab.h"

#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static uint64_t now_ns(void)
{
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint64_t)t.tv_sec * 1000000000u + (uint64_t)t.tv_nsec;
}

struct method {
    const char *name;
    enum srcl_kind kind;
    unsigned taps;
    double cutoff;
};

static const struct method methods[] = {
    {"cubic", SRCL_CUBIC, 0, 0},
    {"sinc32", SRCL_SINC, 32, 0},
    {"sinc64", SRCL_SINC, 64, 0},
    {"sinc128", SRCL_SINC, 128, 0},
    {"minphase32", SRCL_SINC_MINPHASE, 32, 0},
    {"minphase64", SRCL_SINC_MINPHASE, 64, 0},
    {"minphase128", SRCL_SINC_MINPHASE, 128, 0},
    {"sinc64-c0.91", SRCL_SINC, 64, 0.91},
};
static const unsigned rates[4] = {44100, 48000, 88200, 96000};

int main(int argc, char **argv)
{
    double seconds = argc > 1 ? atof(argv[1]) : 10.0;
    if (seconds <= 0)
        seconds = 10.0;
    printf("method,in,out,taps_per_phase,path,ns_per_out_frame,cpu_pct_one_core,"
           "worst_block_us,block_budget_pct,table_bytes,state_bytes,init_ms,latency_ms,misses\n");

    size_t max_in = 96000 * (size_t)(seconds + 1);
    float *in = malloc(max_in * 2 * sizeof *in);
    float *out = malloc(2 * 4096 * sizeof *out);
    uint64_t *best = NULL;
    if (!in || !out)
        return 1;
    uint32_t r = 1;
    for (size_t i = 0; i < 2 * max_in; i++) {
        r = r * 1664525u + 1013904223u;
        in[i] = (float)((double)(r >> 8) / 16777216.0 - 0.5);
    }

    for (size_t mi = 0; mi < sizeof methods / sizeof methods[0]; mi++)
        for (int a = 0; a < 4; a++)
            for (int b = 0; b < 4; b++) {
                if (a == b)
                    continue;
                for (int scalar = 1; scalar >= 0; scalar--) {
                    if (!scalar && !SRCL_HAVE_NEON)
                        continue;
                    const struct method *m = &methods[mi];
                    struct srcl_config cfg = {rates[a], rates[b], m->kind, m->taps, m->cutoff, 0, 0, scalar};
                    struct srcl s;
                    uint64_t t0 = now_ns();
                    if (srcl_init(&s, &cfg))
                        return 1;
                    double init_ms = (now_ns() - t0) / 1e6;
                    size_t frames = (size_t)(225.0 * rates[a] / rates[b] + 0.5);
                    size_t total = (size_t)(seconds * rates[a]) / frames * frames;
                    size_t blocks = total / frames;
                    free(best);
                    best = malloc(blocks * sizeof *best);
                    if (!best)
                        return 1;
                    for (size_t k = 0; k < blocks; k++)
                        best[k] = UINT64_MAX;
                    uint64_t sum_best = 0, outs = 0, worst = 0;
                    unsigned misses = 0;
                    double budget_ns = 225.0 / rates[b] * 1e9;
                    for (int pass = 0; pass < 3; pass++) {
                        srcl_reset(&s);
                        outs = 0;
                        for (size_t k = 0; k < blocks; k++) {
                            size_t used;
                            uint64_t b0 = now_ns();
                            outs += srcl_process(&s, in + 2 * k * frames, frames, out, 4096, &used);
                            uint64_t dt = now_ns() - b0;
                            if (dt > worst) worst = dt;
                            if (dt > budget_ns) misses++;
                            if (dt < best[k])
                                best[k] = dt;
                        }
                    }
                    for (size_t k = 0; k < blocks; k++) sum_best += best[k];
                    double audio_ns = (double)total / rates[a] * 1e9;
                    printf("%s,%u,%u,%u,%s,%.2f,%.3f,%.2f,%.3f,%zu,%zu,%.2f,%.4f,%u\n", m->name, rates[a],
                           rates[b], s.N, s.use_neon ? "neon" : "scalar", (double)sum_best / outs,
                           100.0 * sum_best / audio_ns, worst / 1000.0, 100.0 * worst / budget_ns,
                           s.table_bytes, s.state_bytes, init_ms, 1000.0 * s.latency_in_frames / rates[a], misses);
                    fflush(stdout);
                    srcl_free(&s);
                }
            }
    free(best);
    free(in);
    free(out);
    return 0;
}
