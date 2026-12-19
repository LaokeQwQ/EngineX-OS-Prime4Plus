/* rt_probe: does an analysis job on another core disturb a real-time audio-style loop?
 *
 * A SCHED_FIFO 49 thread pinned to one CPU wakes every block (default 225 frames at 96 kHz = 2.34 ms,
 * the Gen-1 player block), runs a fixed DSP-like workload over a 256 KB working set (biquads + table
 * reads, like a deck's mixer/FX pass) and records how late it woke and how long the work took.
 * Run it once alone and once while the analysis runs elsewhere; compare p99 / p99.9 / max and overruns
 * (work + lateness > block). Build: gcc -O2 -pthread rt_probe.c -o rt_probe -lm
 * (armhf: arm-linux-gnueabihf-gcc -O2 -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard ...).
 * Usage: rt_probe <cpu> <seconds> [frames] > stats.txt
 */
#define _GNU_SOURCE
#include <math.h>
#include <pthread.h>
#include <sched.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static long long now_ns(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (long long)t.tv_sec * 1000000000LL + t.tv_nsec;
}

static int cmp(const void *a, const void *b) {
    long long x = *(const long long *)a, y = *(const long long *)b;
    return (x > y) - (x < y);
}

static float buf[65536]; /* 256 KB working set */

int main(int argc, char **argv) {
    if (argc < 3) {
        fprintf(stderr, "usage: rt_probe <cpu> <seconds> [frames]\n");
        return 2;
    }
    int cpu = atoi(argv[1]);
    double secs = atof(argv[2]);
    int frames = argc > 3 ? atoi(argv[3]) : 225;
    long long period = (long long)frames * 1000000000LL / 96000;
    cpu_set_t set;
    CPU_ZERO(&set);
    CPU_SET(cpu, &set);
    if (sched_setaffinity(0, sizeof set, &set)) perror("affinity");
    struct sched_param sp = {.sched_priority = 49};
    if (sched_setscheduler(0, SCHED_FIFO, &sp)) perror("SCHED_FIFO (run as root)");
    for (int i = 0; i < 65536; i++) buf[i] = sinf(i * 0.01f);
    long n = (long)(secs * 1e9 / period);
    long long *work = malloc(n * sizeof *work), *late = malloc(n * sizeof *late);
    long overruns = 0;
    float z1 = 0, z2 = 0, acc = 0;
    long long next = now_ns() + period;
    for (long b = 0; b < n; b++) {
        struct timespec ts = {next / 1000000000LL, next % 1000000000LL};
        clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &ts, NULL);
        long long t0 = now_ns();
        late[b] = t0 - next;
        /* workload: per frame, 8 biquads + 16 table reads spread over the working set */
        for (int f = 0; f < frames; f++) {
            float x = buf[(f * 97 + b * 13) & 65535];
            for (int k = 0; k < 8; k++) {
                float y = 0.2f * x + z1;
                z1 = 0.3f * x - 0.1f * y + z2;
                z2 = 0.05f * x - 0.02f * y;
                x = y;
            }
            for (int k = 0; k < 16; k++) acc += buf[(f * 4099 + k * 1021 + b * 7) & 65535];
            buf[(f * 31 + b) & 65535] = x * 0.999f;
        }
        long long t1 = now_ns();
        work[b] = t1 - t0;
        if (late[b] + work[b] > period) overruns++;
        next += period;
    }
    qsort(work, n, sizeof *work, cmp);
    qsort(late, n, sizeof *late, cmp);
#define P(a, q) ((a)[(long)((n - 1) * (q))] / 1000.0)
    printf("blocks %ld period_us %.1f overruns %ld\n", n, period / 1000.0, overruns);
    printf("work_us p50 %.1f p99 %.1f p999 %.1f max %.1f\n", P(work, .5), P(work, .99), P(work, .999), work[n - 1] / 1000.0);
    printf("late_us p50 %.1f p99 %.1f p999 %.1f max %.1f\n", P(late, .5), P(late, .99), P(late, .999), late[n - 1] / 1000.0);
    fprintf(stderr, "%g\n", acc); /* keep the workload */
    return 0;
}
