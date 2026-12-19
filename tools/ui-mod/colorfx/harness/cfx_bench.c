/* cfx_bench: CPU benchmark of the ColorFX effects, 48 kHz stereo, 225-frame blocks (4.6875 ms), over a grid of worst-case settings.
 *
 *   cfx_bench [--effect NAME|all] [--rate 48000] [--block 225] [--blocks 200] [--warm 40] [--passes 3] [--full] [--quick]
 *             [--input noise|music|both] [--csv FILE] [--limit PERCENT] [--channels 2]
 *
 * Grid (default): colour 0, 0.25, 0.5, 0.75, 1 x param 0, 0.5, 1 x hold off/on x (time, feedback) = (0.1, 0.1) and (0.9, 0.9),
 * on noise and on the music signal (cfx_music). --full uses all four time/feedback combinations; --quick uses colour 0/0.5/1,
 * param 0.5, hold off, one time/feedback pair (a smoke test).
 * Each setting: reset, warm-up blocks (untimed), then --blocks timed blocks. Three identical passes (--passes); like
 * test_rt_budget.c the LEAST of the passes counts for every figure, because a shared host adds scheduling jitter that only ever
 * makes a pass slower. Reported per effect: the worst setting's average, p99 and worst block time and their share of the block
 * duration. "worst" is the single slowest block of the best pass: on a shared host it can still contain a preemption, so judge by
 * average and p99. The decks' RK3288 is several times slower than the build hosts (budget target: at most 10 % of the block here).
 * --csv writes one row per effect/input/setting. --limit P: exit 1 when any effect's worst-setting average exceeds P % of the block.
 */
#define _POSIX_C_SOURCE 200809L
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#include "cfx_gen.h"
#include "cfx_hfx.h"

static union { union cfx_any a; struct cfx_h_test t; } slot;

static double now_us(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (double)ts.tv_sec * 1e6 + (double)ts.tv_nsec * 1e-3;
}
static int cmp_d(const void *a, const void *b) { double x = *(const double *)a, y = *(const double *)b; return x < y ? -1 : (x > y ? 1 : 0); }

struct res { double avg, p99, worst; int bad; };

static struct res run_setting(struct cfx_processor *p, const float *const *in, size_t in_len, unsigned block, unsigned nblocks, unsigned warm, unsigned passes,
                              unsigned channels, double *scratch, float *const *out) {
    struct res best = {1e30, 1e30, 1e30, 0};
    for (unsigned pass = 0; pass < passes; ++pass) {
        cfx_reset(p);
        size_t pos = 0;
        const float *ip[2];
        float *op[2];
        for (unsigned b = 0; b < warm + nblocks; ++b) {
            if (pos + block > in_len) pos = 0;
            for (unsigned c = 0; c < channels; ++c) { ip[c] = in[c] + pos; op[c] = out[c]; }
            double t0 = now_us();
            cfx_process(p, ip, op, block);
            double t1 = now_us();
            if (b >= warm) scratch[b - warm] = t1 - t0;
            pos += block;
        }
        int bad = 0;
        for (unsigned c = 0; c < channels; ++c) for (unsigned i = 0; i < block; ++i) if (!cfx_isfinite(out[c][i])) bad = 1;
        double sum = 0, worst = 0;
        for (unsigned i = 0; i < nblocks; ++i) { sum += scratch[i]; if (scratch[i] > worst) worst = scratch[i]; }
        qsort(scratch, nblocks, sizeof(double), cmp_d);
        double p99 = scratch[(size_t)((double)(nblocks - 1) * 0.99)], avg = sum / nblocks;
        if (avg < best.avg) best.avg = avg;
        if (p99 < best.p99) best.p99 = p99;
        if (worst < best.worst) best.worst = worst;
        if (bad) best.bad = 1;
    }
    return best;
}

int main(int argc, char **argv) {
    const char *eff = "all", *csv = NULL, *input = "both";
    unsigned rate = 48000, block = 225, nblocks = 200, warm = 40, passes = 3, channels = 2;
    int full = 0, quick = 0;
    double limit = -1.0;
    for (int i = 1; i < argc; ++i) {
        const char *a = argv[i];
#define NEXT (i + 1 < argc ? argv[++i] : (fprintf(stderr, "cfx_bench: missing value for %s\n", a), exit(2), (char *)NULL))
        if (!strcmp(a, "--effect")) eff = NEXT;
        else if (!strcmp(a, "--rate")) rate = (unsigned)atoi(NEXT);
        else if (!strcmp(a, "--block")) block = (unsigned)atoi(NEXT);
        else if (!strcmp(a, "--blocks")) nblocks = (unsigned)atoi(NEXT);
        else if (!strcmp(a, "--warm")) warm = (unsigned)atoi(NEXT);
        else if (!strcmp(a, "--passes")) passes = (unsigned)atoi(NEXT);
        else if (!strcmp(a, "--channels")) channels = (unsigned)atoi(NEXT);
        else if (!strcmp(a, "--input")) input = NEXT;
        else if (!strcmp(a, "--csv")) csv = NEXT;
        else if (!strcmp(a, "--limit")) limit = atof(NEXT);
        else if (!strcmp(a, "--full")) full = 1;
        else if (!strcmp(a, "--quick")) quick = 1;
        else { fprintf(stderr, "usage: cfx_bench [--effect NAME|all] [--rate R] [--block N] [--blocks N] [--warm N] [--passes N] [--full|--quick] [--input noise|music|both] [--csv F] [--limit PCT]\n"); return 2; }
#undef NEXT
    }
    if (block < 1 || block > 65536 || nblocks < 2 || passes < 1 || channels < 1 || channels > 2) { fprintf(stderr, "cfx_bench: bad numeric option\n"); return 2; }
    double block_us = (double)block * 1e6 / (double)rate;

    /* inputs */
    size_t nin = (size_t)rate * 4u;
    float *buf[2][2];
    const char *spec[2] = {"noise:0.25", "music"};
    const char *names[2] = {"noise", "music"};
    int use[2] = {strcmp(input, "music") != 0, strcmp(input, "noise") != 0};
    char err[100];
    for (int k = 0; k < 2; ++k) {
        for (unsigned c = 0; c < 2; ++c) buf[k][c] = (float *)calloc(nin, sizeof(float));
        if (use[k] && cfx_gen_make(spec[k], buf[k], channels, nin, rate, 1u, err, sizeof err) != 0) { fprintf(stderr, "cfx_bench: %s\n", err); return 2; }
    }
    double *scratch = (double *)malloc(sizeof(double) * nblocks);
    float *outb[2] = {(float *)calloc(block, sizeof(float)), (float *)calloc(block, sizeof(float))};

    struct { float color, param, hold, time, fb; } grid[512];
    unsigned ng = 0;
    float colors[5] = {0.0f, 0.25f, 0.5f, 0.75f, 1.0f}, params[3] = {0.0f, 0.5f, 1.0f};
    unsigned ncol = quick ? 3 : 5, npar = quick ? 1 : 3, nhold = quick ? 1 : 2;
    for (unsigned ci = 0; ci < ncol; ++ci)
        for (unsigned pi = 0; pi < npar; ++pi)
            for (unsigned hi = 0; hi < nhold; ++hi)
                for (unsigned ti = 0; ti < (quick ? 1u : (full ? 4u : 2u)); ++ti) {
                    float t = full ? (ti & 1u ? 0.9f : 0.1f) : (ti ? 0.9f : 0.1f), f = full ? (ti & 2u ? 0.9f : 0.1f) : t;
                    grid[ng].color = quick ? (ci == 0 ? 0.0f : (ci == 1 ? 0.5f : 1.0f)) : colors[ci];
                    grid[ng].param = quick ? 0.5f : params[pi];
                    grid[ng].hold = hi ? 1.0f : 0.0f;
                    grid[ng].time = t; grid[ng].fb = f;
                    ++ng;
                }

    FILE *cf = NULL;
    if (csv) {
        cf = fopen(csv, "w");
        if (!cf) { fprintf(stderr, "cfx_bench: cannot write %s\n", csv); return 2; }
        fprintf(cf, "effect,input,color,param,hold,time,feedback,avg_us,p99_us,worst_us,avg_share_pct,p99_share_pct,worst_share_pct,nonfinite\n");
    }
    printf("cfx_bench: %u Hz, %u ch, block %u frames (%.4f ms), %u settings x %s x %u timed blocks (+%u warm-up), least of %u passes\n", rate, channels, block, block_us / 1000.0, ng, input, nblocks, warm, passes);
    printf("note: shared hosts add scheduling jitter; the least of identical passes is reported, so 'worst' can still hold a preemption. Judge by avg and p99.\n");
    printf("%-10s %6s %9s %9s %9s %8s %8s %8s  worst setting (color/param/hold/time/fb, input)\n", "effect", "n", "avg us", "p99 us", "worst us", "avg %", "p99 %", "worst %");
    int over = 0, anybad = 0;
    for (int e = -2; e < (int)CFX_EFFECT_COUNT; ++e) {
        const char *name = e == -2 ? "_test" : (e == -1 ? "" : cfx_effect_name(e));
        if (e == -1) continue;
        if (strcmp(eff, "all") ? strcmp(eff, name) != 0 : e == -2) continue;
        struct cfx_processor *p = e == -2 ? cfx_h_test_create(&slot, sizeof slot) : cfx_create(e, &slot, sizeof slot);
        if (!p || cfx_prepare(p, rate, block, channels) != 0) { fprintf(stderr, "cfx_bench: cannot prepare %s\n", name); return 2; }
        struct res worst_avg = {0, 0, 0, 0}, worst_p99 = {0, 0, 0, 0}, worst_one = {0, 0, 0, 0};
        char where[96] = "";
        unsigned runs = 0;
        for (int k = 0; k < 2; ++k) {
            if (!use[k]) continue;
            const float *in[2] = {buf[k][0], buf[k][1]};
            for (unsigned g = 0; g < ng; ++g) {
                cfx_set_parameter(p, CFX_P_COLOR, grid[g].color); cfx_set_parameter(p, CFX_P_PARAM, grid[g].param); cfx_set_parameter(p, CFX_P_HOLD, grid[g].hold);
                cfx_set_parameter(p, CFX_P_TIME, grid[g].time); cfx_set_parameter(p, CFX_P_FEEDBACK, grid[g].fb);
                struct res r = run_setting(p, in, nin, block, nblocks, warm, passes, channels, scratch, outb);
                ++runs;
                if (r.bad) anybad = 1;
                if (r.avg > worst_avg.avg) { worst_avg = r; snprintf(where, sizeof where, "%.2f/%.1f/%d/%.1f/%.1f, %s", grid[g].color, grid[g].param, grid[g].hold > 0.5f, grid[g].time, grid[g].fb, names[k]); }
                if (r.p99 > worst_p99.p99) worst_p99 = r;
                if (r.worst > worst_one.worst) worst_one = r;
                if (cf) fprintf(cf, "%s,%s,%.2f,%.2f,%d,%.1f,%.1f,%.2f,%.2f,%.2f,%.3f,%.3f,%.3f,%d\n", name, names[k], grid[g].color, grid[g].param, grid[g].hold > 0.5f, grid[g].time, grid[g].fb,
                                r.avg, r.p99, r.worst, 100.0 * r.avg / block_us, 100.0 * r.p99 / block_us, 100.0 * r.worst / block_us, r.bad);
            }
        }
        double share = 100.0 * worst_avg.avg / block_us;
        printf("%-10s %6u %9.2f %9.2f %9.2f %7.2f%% %7.2f%% %7.2f%%  %s%s\n", name, runs, worst_avg.avg, worst_p99.p99, worst_one.worst, share, 100.0 * worst_p99.p99 / block_us,
               100.0 * worst_one.worst / block_us, where, worst_avg.bad || worst_p99.bad ? "  NON-FINITE OUTPUT" : "");
        if (limit >= 0.0 && share > limit) over = 1;
    }
    if (cf) fclose(cf);
    for (int k = 0; k < 2; ++k) for (unsigned c = 0; c < 2; ++c) free(buf[k][c]);
    free(scratch); free(outb[0]); free(outb[1]);
    if (anybad) fprintf(stderr, "cfx_bench: non-finite output seen\n");
    if (over) fprintf(stderr, "cfx_bench: an effect exceeds %.1f %% of the block\n", limit);
    return (over || anybad) ? 1 : 0;
}
