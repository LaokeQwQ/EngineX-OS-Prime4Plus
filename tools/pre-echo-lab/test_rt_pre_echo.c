/* #465 lab: real-time budget of pre_echo.h, after the pattern of tools/ui-mod/test_rt_budget.c.
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror tools/pre-echo-lab/test_rt_pre_echo.c -lm -o /tmp/rt-pre-echo && /tmp/rt-pre-echo
 * Run it natively and as armhf on the build host; the deck's own numbers come from there.
 *
 * 1. The headers are compiled with allocation, locking, waiting, I/O and clock calls
 *    poisoned, so any such call anywhere in them (used or not) fails the build.
 * 2. Every block of every mode, sample rate and block size is timed; a block's time is the
 *    least of PASSES identical passes, which filters out host preemption but cannot hide
 *    a wait or a clear that happens every pass. The worst block must stay inside
 *    BUDGET_SHARE of the block's own duration, and the run includes the costly blocks: a
 *    reverse reverb warm-up after a seek and a generation change for every mode. */
#define _POSIX_C_SOURCE 200809L
#include <assert.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static uint64_t now_ns(void)
{
    struct timespec t;
    assert(clock_gettime(CLOCK_MONOTONIC, &t) == 0);
    return (uint64_t)t.tv_sec * 1000000000u + (uint64_t)t.tv_nsec;
}

static void say(const char *s) { fputs(s, stdout); }

#pragma GCC poison malloc calloc realloc free aligned_alloc posix_memalign
#pragma GCC poison pthread_mutex_lock pthread_mutex_trylock pthread_rwlock_rdlock pthread_rwlock_wrlock
#pragma GCC poison pthread_cond_wait pthread_cond_timedwait pthread_join sem_wait sem_timedwait
#pragma GCC poison open openat fopen read write close fprintf printf syscall ioctl
#pragma GCC poison mmap munmap poll select sleep usleep nanosleep clock_nanosleep clock_gettime
#include "pre_echo.h"
#include "px_track.h"

enum { MAXF = 96000 * 6, PASSES = 3, MAXBLOCKS = MAXF / 32 + 1 };
#define BUDGET_SHARE 0.25

static struct px PX;
static float trk_l[MAXF], trk_r[MAXF], io_l[MAXF], io_r[MAXF];
static uint64_t best[MAXBLOCKS], observed;
static unsigned misses;

static void make_track(int64_t n)
{
    unsigned seed = 7;
    for (int64_t i = 0; i < n; i++) {
        seed = seed * 1664525u + 1013904223u;
        float v = ((float)(seed >> 8) / 16777216.0f - 0.5f) * 0.5f;
        trk_l[i] = v + 0.3f * sinf((float)i * 0.01f);
        trk_r[i] = v - 0.3f * sinf((float)i * 0.013f);
    }
}

/* Plays 5 s; at 2 s the deck seeks (new generation). Returns the worst block time. */
static uint64_t pass(float fs, uint32_t block, struct px_params p, int keep_best)
{
    const int64_t n = (int64_t)(5 * fs);
    struct px_track t;
    memset(&t, 0, sizeof t);
    t.l = trk_l;
    t.r = trk_r;
    t.len = MAXF;
    t.horizon = (uint32_t)(6 * fs);
    struct px_provider prov = px_track_provider(&t);
    px_init(&PX, fs, &prov);
    uint64_t worst = 0;
    int b = 0;
    for (int64_t f = 0; f < n; f += block, b++) {
        uint32_t m = (uint32_t)(n - f < block ? n - f : block);
        if (f <= (int64_t)(2 * fs) && (int64_t)(2 * fs) < f + block) {
            t.seek_to = f + (int64_t)(fs / 3);
            t.start = f;
            t.gen++;
        }
        t.now = f;
        px_track_dry(&t, f, m, io_l + f, io_r + f);
        px_set_params(&PX, &p);
        uint64_t a = now_ns();
        px_process(&PX, f, io_l + f, io_r + f, io_l + f, io_r + f, m);
        uint64_t d = now_ns() - a;
        if (d > observed) observed = d;
        if ((double)d > 1e9 * block / fs) misses++;
        if (!keep_best || d < best[b]) best[b] = d;
        if (best[b] > worst) worst = best[b];
    }
    return worst;
}

int main(void)
{
    static const struct { const char *name; struct px_params p; } modes[] = {
        {"pre-echo", {-1.0f, 120.0f, 1.0f, 0.6f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO}},
        {"reverse-reverb", {-1.0f, 120.0f, 1.0f, 0.5f, PX_LEFT_REVERSE_REVERB, PX_RIGHT_ECHO}},
        {"reverse-reverb-4beats", {-1.0f, 120.0f, 4.0f, 0.5f, PX_LEFT_REVERSE_REVERB, PX_RIGHT_ECHO}},
        {"echo", {1.0f, 120.0f, 0.75f, 0.6f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO}},
        {"reverse-delay", {1.0f, 120.0f, 1.0f, 0.5f, PX_LEFT_PRE_ECHO, PX_RIGHT_REVERSE_DELAY}},
        {"centre(dry)", {0.0f, 120.0f, 1.0f, 0.5f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO}},
    };
    const float rates[] = {44100, 48000, 96000};
    const uint32_t blocks[] = {64, 128, 512};
    char line[256];
    int bad = 0;
    make_track(MAXF);
    snprintf(line, sizeof line, "instance %zu bytes (PX_MAX_RATE %d)\n", sizeof(struct px), PX_MAX_RATE);
    say(line);
    say("mode                  rate   block  budget_us  cost_us   cost_share   mean_cpu   max_us  misses\n");
    for (unsigned m = 0; m < sizeof modes / sizeof *modes; m++)
        for (int r = 0; r < 3; r++)
            for (int k = 0; k < 3; k++) {
                const float fs = rates[r];
                const uint32_t block = blocks[k];
                observed = misses = 0;
                uint64_t worst = 0;
                for (int ps = 0; ps < PASSES; ps++) worst = pass(fs, block, modes[m].p, ps > 0);
                double total = 0;
                int nb = (int)(((int64_t)(5 * fs) + block - 1) / block);
                for (int b = 0; b < nb; b++) total += (double)best[b];
                double budget = 1e9 * block / fs, share = (double)worst / budget;
                double cpu = total / (5e9);
                snprintf(line, sizeof line, "%-21s %6.0f %6u %10.1f %9.1f %11.3f %8.3f%% %9.1f %u\n", modes[m].name, fs, block,
                         budget / 1e3, worst / 1e3, share, 100.0 * cpu, observed / 1e3, misses);
                say(line);
                if (share > BUDGET_SHARE) bad++;
            }
    if (bad) {
        say("test_rt_pre_echo: FAIL, a block used more than its share of the budget\n");
        return 1;
    }
    say("test_rt_pre_echo: cost gate passed; see max_us and misses for unfiltered timing\n");
    return 0;
}
