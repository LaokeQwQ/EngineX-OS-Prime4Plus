/*
 * EngineX OS — SLIP on a deck that a record drives: when a hand is on the record, and how far the song has gone underneath (#506)
 *
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror -Itools/ui-mod tools/ui-mod/test_dvs_slip.c -lm -o test_dvs_slip && ./test_dvs_slip
 *
 * The record is a hand and a platter with wow and flutter, heard by a needle (60 Hz). Beside it a second record runs that no hand touches: that is where the song
 * has to be when the hand has let go.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#include "dvs_slip.h"

#include <math.h>
#include <stdio.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

static const double RATE = 44100.0;
static uint32_t block_size;
static int failed;
#define CHECK(ok, ...) do { if (!(ok)) { failed++; printf("FAIL %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

struct deck {
    struct dvs_slip s;
    double v, turned, time, wow;      /* what the needle hears, where the record is in its turn, s, how much it swings */
    double song, slip, alone;         /* s: the deck, the song underneath, and the record that nobody touches */
    double held, rested;              /* when a hand came and went last */
    int hands;
    struct dvs_run run;               /* and Key Lock on the same deck: */
    int key, keys;                    /* it is on; how often it came */
    double lost;                      /* when it went last */
};

/* From a to b in `ramp` s, then on; or, with hz, scratched at hz. `alone`: the speed of the record nobody touches. */
static void play(struct deck *k, double a, double b, double ramp, double seconds, double hz, double size, double alone) {
    double v[2048];
    const double t0 = k->time;
    k->hands = k->keys = 0;
    for (long left = (long)(seconds * RATE); left > 0; left -= block_size) {
        double moved = 0.0;
        for (uint32_t i = 0; i < block_size; i++) {
            const double now = k->time + i / RATE, t = now - t0, x = t < ramp ? 0.5 - 0.5 * cos(M_PI * t / ramp) : 1.0;
            const double swing = 1.0 + k->wow * sin(2.0 * M_PI * now / 1.8) + 0.0008 * sin(2.0 * M_PI * 6.3 * now);
            const double s = hz > 0.0 ? size * sin(2.0 * M_PI * hz * t) : (a + (b - a) * x) * swing;
            k->v += (s - k->v) * (2.0 * M_PI * 60.0 / RATE);
            v[i] = k->v * 200.0 / RATE;
            moved += k->v / RATE;
            k->alone += alone * swing / RATE;
        }
        const int was = k->s.hand, now = dvs_slip_block(&k->s, v, block_size, RATE);
        const int key = dvs_run_block(&k->run, v, block_size, RATE, 1);
        k->time += block_size / RATE;
        k->keys += key && !k->key;
        if (k->key && !key) k->lost = k->time;
        k->key = key;
        k->song += moved;
        /* Engine: the song underneath is the deck while no hand is on it, goes on by itself while one is, and the deck returns to it when it lets go. */
        k->slip = now ? k->slip + k->s.speed * block_size / RATE : was ? k->slip + moved : k->song;
        if (was && !now) k->song = k->slip;
        if (now != was) { k->hands++; *(now ? &k->held : &k->rested) = k->time; }
    }
}

/* The slider is moved, and then a hand is on the record, at once or a moment later: that change of speed is no motor that goes on becoming slower or faster. The song goes on at the
 * speed it had, for as long as the hand stays. And with Key Lock on the hand is known as soon as ever, and the key stays away for as long. */
static void sliders(void) {
    static const double tos[] = {0.98, 1.02, 0.94, 1.06, 0.84, 1.16}, moves[] = {0.2, 0.6, 2.0, 5.0}, holds[] = {0.5, 4.0}, waits[] = {0.0, 0.3};
    int seen = 0, keys = 0;
    for (unsigned c = 0; c < 6 * 4 * 2 * 2 * 2; c++) {
        const double to = tos[c % 6], move = moves[c / 6 % 4], hold = holds[c / 24 % 2], wait = waits[c / 48 % 2];
        const int scratch = c / 96 % 2;
        block_size = c % 7 ? 225 : 1024;
        struct deck k = {0};
        play(&k, 1.0, 1.0, 0, 3.0, 0, 0, 1.0);
        play(&k, 1.0, to, move, move + wait, 0, 0, 1.0);
        if (k.s.hand) continue; /* 16 % in a fifth of a second is a hand itself */
        const double before = k.s.mean, slip = k.slip, touched = k.time;
        const int key = k.key;
        if (scratch) play(&k, 0, 0, 0, hold, 2.5, 2.5, 1.0);
        else play(&k, to, 0.0, 0.03, hold, 0, 0, 1.0);
        const double stood = k.s.mean, off = (k.slip - slip - stood * (k.time - touched)) * 1000.0, block = 1000.0 * block_size / RATE;
        CHECK(fabs(stood - before) < 0.02, "%u: slider to %.2f in %.1f s: what stands under a hand went from %.3f to %.3f", block_size, to, move, before, stood);
        CHECK(k.s.hand && fabs(off) < 3.0 + block, "%u: slider to %.2f in %.1f s, a hand %.1f s later for %.1f s%s: the song is %.1f ms from where its speed would have taken it", block_size, to, move, wait, hold,
              scratch ? ", scratching" : "", off);
        if (key) CHECK(!k.key && !k.keys && k.lost - touched < 0.035 + 1.5 * block_size / RATE, "%u: Key Lock, slider to %.2f in %.1f s, a hand %.1f s later for %.1f s%s: known after %.0f ms, the key back %d times", block_size,
                       to, move, wait, hold, scratch ? ", scratching" : "", (k.lost - touched) * 1000.0, k.keys);
        keys += key;
        seen++;
        play(&k, 0.0, to, 0.08, 1.5, 0, 0, 1.0);
        CHECK(!k.s.hand && k.rested - touched - hold < 1.3, "%u: slider to %.2f in %.1f s, a hand %.1f s later for %.1f s: let go, and back %.2f s later", block_size, to, move, wait, hold, k.rested - touched - hold);
    }
    CHECK(seen > 165 && keys > 130, "only %d, and %d with the key", seen, keys);
}

int main(void) {
    static const uint32_t sizes[] = {64, 225, 256, 1024};
    static const double wows[] = {0.0, 0.002, 0.006}, speeds[] = {1.0, 1.08, 0.92};
    for (unsigned n = 0; n < sizeof sizes / sizeof *sizes; n++)
        for (unsigned w = 0; w < 3; w++)
            for (unsigned p = 0; p < 3; p++) {
                const double v = speeds[p];
                block_size = sizes[n];
                struct deck k = {.wow = wows[w]};
                play(&k, 0.0, v, 0.5, 1.0, 0, 0, v);
                CHECK(!k.s.hand && k.hands == 0, "%u: a needle put down, a record that starts: that is no hand", block_size);
                play(&k, v, v, 0, 3.0, 0, 0, v);
                CHECK(k.s.ran && k.hands == 0, "%u: a steady record", block_size);
                play(&k, v, v + 0.05, 0.8, 1.5, 0, 0, v);
                play(&k, v + 0.05, v, 0.8, 2.5, 0, 0, v);
                CHECK(k.hands == 0, "%u: the slider is no hand: %d", block_size, k.hands);
                play(&k, v, v - 0.04, 0.12, 0.35, 0, 0, v);
                play(&k, v - 0.04, v, 0.12, 2.0, 0, 0, v);
                CHECK(k.hands == 0 && fabs(k.slip - k.song) < 1e-9, "%u: a finger on the rim is none: the song goes with the record", block_size);

                /* A hand stops it for a second, a baby scratch, a backspin: afterwards the song is where the record nobody touched is. */
                for (int what = 0; what < 3; what++) {
                    const double apart = k.song - k.alone, begin = k.time;
                    if (what == 0) { play(&k, v, 0.0, 0.05, 1.0, 0, 0, v); }
                    if (what == 1) { play(&k, v, 0.0, 0.03, 0.05, 0, 0, v); play(&k, 0, 0, 0, 2.0, 2.5, 2.5, v); }
                    if (what == 2) { play(&k, v, -6.0, 0.08, 0.3, 0, 0, v); play(&k, -6.0, 0.0, 0.7, 0.8, 0, 0, v); }
                    CHECK(k.s.hand && k.held - begin < 0.03 + block_size / RATE, "%u: %d: the hand is noticed after %.0f ms", block_size, what, (k.held - begin) * 1000.0);
                    const double let = k.time;
                    play(&k, 0.0, v, 0.25, 1.5, 0, 0, v);
                    CHECK(!k.s.hand && k.rested - let < 0.45 + 2.0 * block_size / RATE, "%u: %d: let go, and back %.2f s later", block_size, what, k.rested - let);
                    const double late = (k.song - k.alone - apart) * 1000.0;
                    CHECK(fabs(late) < 4.0 + 4000.0 * wows[w], "%u: wow %.3f, speed %.2f, %d: the song is %.1f ms from where it would have been", block_size, k.wow, v, what, late);
                }
                /* Slow strokes whose top is just as fast as the record was: the hand is still on it. */
                static const double strokes[] = {0.8, 1.0, 1.6};
                for (int what = 0; what < 3 && w != 1 && p == 0; what++)
                    for (double top = 0.96; top < 1.07; top += 0.02) {
                        play(&k, v, 0.0, 0.05, 0.4, 0, 0, v);
                        CHECK(k.s.hand, "%u: stopped", block_size);
                        play(&k, 0, 0, 0, 2.0 / strokes[what], strokes[what], top * v, v);
                        CHECK(k.hands == 0, "%u: wow %.3f, strokes of %.1f Hz, %.2f times as fast as the record ran: let go %d times", block_size, k.wow, strokes[what], top, (k.hands + 1) / 2);
                        play(&k, 0.0, v, 0.25, 3.0, 0, 0, v);
                        CHECK(!k.s.hand, "%u: let go", block_size);
                    }
                /* The hand moves the slider as well: another speed, and that counts. */
                play(&k, v, 0.0, 0.05, 1.0, 0, 0, v);
                play(&k, 0.0, v + 0.06, 0.25, 2.0, 0, 0, v);
                CHECK(!k.s.hand && fabs(k.s.slow - v - 0.06) < 0.01, "%u: another speed afterwards: hand %d, %.3f", block_size, k.s.hand, k.s.slow);
                /* The motor is switched off. */
                play(&k, v + 0.06, 0.0, 6.0, 8.0, 0, 0, v);
                CHECK(!k.s.hand && k.hands == 0 && !k.s.ran, "%u: a record that runs out is no hand: the song stops with it", block_size);
                play(&k, 0.0, v, 1.0, 3.0, 0, 0, v);
                CHECK(k.hands == 0 && k.s.ran, "%u: and is started again: %d", block_size, k.hands);
                play(&k, v, 0.0, 0.4, 0.6, 0, 0, v);
                CHECK(k.s.hand, "%u: stopped by its button within half a second: like a hand", block_size);
                dvs_slip_reset(&k.s);
                CHECK(!k.s.hand && !k.s.ran && k.s.speed == 0.0, "reset");
                /* Scratched from the start on: nothing has run yet that could go on. */
                play(&k, 0, 0, 0, 3.0, 2.5, 2.5, v);
                CHECK(!k.s.hand && !k.s.ran, "%u: a record that never ran", block_size);
            }
    sliders();
    printf(failed ? "test_dvs_slip: %d FAILED\n" : "test_dvs_slip: OK\n", failed);
    return failed != 0;
}
