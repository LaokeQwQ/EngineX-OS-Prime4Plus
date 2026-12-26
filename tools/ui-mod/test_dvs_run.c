/*
 * EngineX OS — Key Lock on a deck that a record drives: when the deck keeps the key (#333)
 *
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror -Itools/ui-mod tools/ui-mod/test_dvs_run.c -lm -o test_dvs_run && ./test_dvs_run
 *
 * The record is a hand and a platter with wow and flutter, heard by a needle (60 Hz). What moves the deck may never change, Key Lock or not.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#include "dvs_run.h"

#include <math.h>
#include <stdio.h>
#include <string.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

static const double RATE = 44100.0;
static uint32_t block_size = 256;
static int failed;
#define CHECK(ok, ...) do { if (!(ok)) { failed++; printf("FAIL %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

struct deck {
    struct dvs_run r;
    double v, angle, time;           /* the record's speed as the needle hears it, where it is in its turn, s */
    double held, rested, key;        /* when it changed last; how far the speed it tells was from the true one while it held the key */
    double told;
    int may, changes, steps;         /* steps: how often the stretcher was told another speed */
};

/* From a to b in `ramp` s, then on, for `seconds` in all; or, with hz, a hand that scratches it. */
static void play(struct deck *k, double a, double b, double ramp, double seconds, double hz, double size) {
    double v[2048], keep[2048];
    const double t0 = k->time;
    k->changes = k->steps = 0;
    k->key = 0.0;
    for (long left = (long)(seconds * RATE); left > 0; left -= block_size) {
        for (uint32_t i = 0; i < block_size; i++) {
            const double t = k->time - t0 + i / RATE, x = t < ramp ? 0.5 - 0.5 * cos(M_PI * t / ramp) : 1.0;
            double s = a + (b - a) * x;
            k->angle += s / RATE;
            s *= 1.0 + 0.002 * sin(2.0 * M_PI * k->angle / 1.8) + 0.0008 * sin(2.0 * M_PI * 6.3 * (k->time + i / RATE));
            if (hz > 0.0) s = size * sin(2.0 * M_PI * hz * t);
            k->v += (s - k->v) * (2.0 * M_PI * 60.0 / RATE);
            v[i] = keep[i] = k->v * 200.0 / RATE;
        }
        const int was = k->r.free, now = dvs_run_block(&k->r, v, block_size, RATE, k->may);
        CHECK(!memcmp(v, keep, block_size * sizeof *v), "the record's movement was changed");
        CHECK(now == k->r.free && (!now || k->may), "it says %d", now);
        k->time += block_size / RATE;
        if (now && was && k->r.told != k->told) k->steps++;
        k->told = k->r.told;
        if (now != was) { k->changes++; *(now ? &k->held : &k->rested) = k->time; }
        if (now && fabs(k->r.told / k->v - 1.0) > k->key) k->key = fabs(k->r.told / k->v - 1.0);
    }
}

int main(void) {
    static const uint32_t sizes[] = {64, 225, 256, 1024};
    for (unsigned n = 0; n < sizeof sizes / sizeof *sizes; n++) {
        block_size = sizes[n];
        struct deck k = {.may = 1};
        play(&k, 1.0, 1.0, 0, 3.0, 0, 0);
        CHECK(k.r.free && k.changes == 1 && k.held > 0.5 && k.held < 0.9 + 8.0 * block_size / RATE, "%u: the key is held from %.2f s on", block_size, k.held);
        play(&k, 1.0, 1.0, 0, 20.0, 0, 0);
        CHECK(k.changes == 0 && k.key < 0.0045 && (k.steps == 0 || block_size > 512), "%u: 20 s of a steady record: %d changes, the key off by %.3f %%, told %d times", block_size, k.changes, k.key * 100.0, k.steps);
        play(&k, 1.0, 1.08, 0.8, 3.0, 0, 0);
        CHECK(k.changes == 0 && k.key < 0.012, "%u: the slider goes to +8 %%: %d changes, the key off by %.3f %%", block_size, k.changes, k.key * 100.0);
        play(&k, 1.08, 1.08, 0, 2.0, 0, 0);
        play(&k, 1.08, 1.08, 0, 5.0, 0, 0);
        CHECK(k.steps == 0 && k.key < 0.004, "%u: and stands: told %d times more, the key off by %.3f %%", block_size, k.steps, k.key * 100.0);
        play(&k, 1.08, 1.04, 0.12, 0.35, 0, 0); /* a finger on the rim of the platter */
        play(&k, 1.04, 1.08, 0.12, 2.0, 0, 0);
        CHECK(k.changes == 0 && k.r.free, "%u: a finger brakes it by 4 %%: %d changes", block_size, k.changes);

        static const double hands[] = {0.02, 0.05, 0.15, 0.4}, within[] = {0.012, 0.02, 0.04, 0.1};
        for (unsigned h = 0; h < 4; h++) {
            const double stop = k.time;
            play(&k, 1.08, 0.0, hands[h], 0.6, 0, 0);
            CHECK(!k.r.free && k.changes == 1 && k.rested - stop < within[h] + block_size / RATE, "%u: a hand stops the record within %.2f s: noticed after %.1f ms", block_size, hands[h], (k.rested - stop) * 1000.0);
            play(&k, 0.0, 1.08, 0.08, 0.45, 0, 0);
            CHECK(k.changes == 0, "%u: let go for less than half a second: too soon", block_size);
            play(&k, 0, 0, 0, 2.0, 2.5, 2.5);
            CHECK(k.changes == 0, "%u: scratched: %d changes", block_size, k.changes);
            play(&k, 0.0, 1.08, 0.08, 1.5, 0, 0);
            CHECK(k.r.free && k.changes == 1, "%u: runs again, and the key is not held", block_size);
        }
        play(&k, 0, 0, 0, 0.8, 5.0, 5.0); /* straight into a hard scratch */
        CHECK(!k.r.free, "%u: thrown into a scratch", block_size);
        play(&k, 1.0, 1.0, 0, 2.0, 0, 0);
        play(&k, 1.0, 0.0, 6.0, 7.0, 0, 0); /* the motor is switched off */
        CHECK(!k.r.free && k.changes == 1, "%u: it runs out: %d changes", block_size, k.changes);
        play(&k, 0.0, 1.0, 1.0, 3.0, 0, 0);
        CHECK(k.r.free, "%u: and on again", block_size);

        k.may = 0;
        play(&k, 1.0, 1.0, 0, 0.1, 0, 0);
        CHECK(!k.r.free && k.changes == 1, "%u: Key Lock goes off", block_size);
        play(&k, 1.0, 1.0, 0, 3.0, 0, 0);
        play(&k, 0, 0, 0, 2.0, 2.5, 2.5);
        CHECK(k.changes == 0, "%u: Key Lock is off, and the key is held", block_size);
        play(&k, 1.0, 1.0, 0, 2.0, 0, 0);
        k.may = 1;
        play(&k, 1.0, 1.0, 0, 0.1, 0, 0);
        CHECK(k.r.free, "%u: Key Lock goes on while the record runs: at once", block_size);
        dvs_run_reset(&k.r);
        CHECK(!k.r.free, "reset");

        static const struct { double v; int free; const char *what; } speeds[] = {{0.35, 0, "a third of the speed"}, {1.35, 1, "a record of 33 at 45"}, {0.74, 1, "a record of 45 at 33"}, {-1.0, 0, "backwards"}, {2.2, 0, "twice as fast"}, {0.0, 0, "a record that stands"}};
        for (unsigned i = 0; i < sizeof speeds / sizeof *speeds; i++) {
            struct deck o = {.may = 1};
            play(&o, speeds[i].v, speeds[i].v, 0, 4.0, 0, 0);
            CHECK(o.r.free == speeds[i].free, "%u: %s: the key is held: %d", block_size, speeds[i].what, o.r.free);
        }
    }
    printf(failed ? "test_dvs_run: %d FAILED\n" : "test_dvs_run: OK\n", failed);
    return failed != 0;
}
