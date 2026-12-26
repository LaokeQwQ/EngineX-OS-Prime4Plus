/*
 * EngineX OS — a control record that rests under a hand: what is its start, and what is not? (#506, discussion 565)
 *
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror -Ithird_party/xwax -Itools/dvs -Itools/ui-mod tools/ui-mod/test_dvs_rest.c -lm -o test_dvs_rest && ./test_dvs_rest
 *   Also with arm-linux-gnueabihf-gcc -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard.
 *
 * A record that a hand holds for longer than two seconds has let go of its deck. When it starts again the hook takes the deck back itself (dvs_held_look), so everything hangs on
 * this one question (dvs_motion_watch). Too eager, and a paused deck is taken from the DJ by hum, or by a hand that is not quite still; too careful, and a slow start by hand is
 * left to the page. For eight makers' records at three levels, with noise, rumble and hum from the synthesizer (tc_synth.h):
 *  1. a hand that lets go (30 ms to 1 s), a motor that starts (0.7 to 4 s), a hand that turns the record slowly or backwards: a start, named soon after it is as fast as the border,
 *     and with the place of its first movement: nothing of the way is missing that can be heard at all;
 *  2. a record that creeps, trembles under the hand or is pushed by a bump of the table, a knock at the arm, hum, rumble, silence: never;
 *     (A jerk that is as fast as the border is a start: the deck goes along, and is let go of a quarter of a second after the record stands again: test_dvs_route.c.)
 *  3. a real start after any of these is still seen, and one start is told once.
 * And it prints where the border is: the slowest even turn that counts, for each record.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#include <stdint.h>
#include "dvs_motion.h"

#include "../dvs/tc_synth.h"

#include <assert.h>
#include <math.h>
#include <stdio.h>
#include <string.h>

enum { SR = 44100, BLOCK = 256 };
#define UNHEARD 0.062
static int fails, checks;
#define CHECK(ok, ...) do { checks++; if (!(ok)) { fails++; printf("FAIL: "); printf(__VA_ARGS__); printf("\n"); } } while (0)

enum what { LETS_GO, MOTOR, EVEN, SLOWLY, BACK, TREMBLES, BUMP, KNOCK, HUM, RUMBLE, NOTHING };
struct scene { const char *name; enum what what; double a, b; int starts; };
static const struct scene all[] = {
    {"a hand lets go, 30 ms", LETS_GO, 0.03, 1.0, 1}, {"80 ms", LETS_GO, 0.08, 1.0, 1}, {"0.3 s", LETS_GO, 0.3, 1.0, 1}, {"1 s", LETS_GO, 1.0, 1.0, 1},
    {"the motor starts, 0.7 s", MOTOR, 0.7, 1.0, 1}, {"the motor starts, 4 s", MOTOR, 4.0, 1.0, 1},
    {"a hand turns it slowly, 0.3", SLOWLY, 0.2, 0.3, 1}, {"slowly, 0.2", SLOWLY, 0.4, 0.2, 1}, {"back, 0.5", BACK, 0.1, -0.5, 1}, {"back, 3", BACK, 0.05, -3.0, 1},
    {"creeps, 0.02", EVEN, 0.2, 0.02, 0}, {"creeps, 0.05", EVEN, 0.2, 0.05, 0}, {"creeps, 0.1", EVEN, 0.2, 0.10, 0}, {"creeps back, 0.1", EVEN, 0.2, -0.10, 0},
    {"trembles under the hand", TREMBLES, 3.0, 0.10, 0}, {"trembles fast", TREMBLES, 9.0, 0.10, 0}, {"the table is bumped", BUMP, 12.0, 0.12, 0},
    {"a knock at the arm", KNOCK, 90.0, 900.0, 0}, {"a loud hum", HUM, 0, 0, 0}, {"rumble", RUMBLE, 0, 0, 0}, {"nothing", NOTHING, 0, 0, 0},
};

/* How fast the record is t s after the scene began. */
static double speed_at(const struct scene *c, double t) {
    switch (c->what) {
    case LETS_GO: case MOTOR: case EVEN: case SLOWLY: case BACK: return t < c->a ? c->b * t / c->a : c->b;
    case TREMBLES: return t < 3.0 ? c->b * sin(2.0 * M_PI * c->a * t) : 0.0;
    case BUMP: return c->b * exp(-t * 6.0) * sin(2.0 * M_PI * c->a * t);
    default: return 0.0;
    }
}

struct bed {
    struct tc_synth s;
    struct tc_turntable t;
    struct dvs_motion m;
    struct dvs_motion_coef k;
    struct dvs_motion_queue q;
    double at, now, moved;           /* where the record is, s of it; time; how far the tracker says it went */
    double went[1 << 20];            /* moved, at each sample */
    uint32_t w;
};
static struct bed bed;

static void turn(struct bed *b, double v, double thump) {
    int16_t f[2];
    tc_turntable_sample(&b->s, &b->t, b->at * b->s.def->resolution, v, b->now, f);
    b->at += v / SR; b->now += 1.0 / SR;
    const float d = dvs_motion_sample(&b->m, &b->k, (float)(f[0] + thump), (float)(f[1] + thump));
    b->went[b->w & ((1u << 20) - 1u)] = b->moved;
    dvs_motion_push(&b->q, &b->w, d);
    b->moved += d;
    if (b->w % BLOCK == 0u) dvs_motion_watch(&b->q, &b->m, &b->k, b->w);
}

static void open_bed(const char *profile, double level, double noise) {
    memset(&bed, 0, sizeof bed);
    assert(tc_synth_open(&bed.s, profile, 90.0));
    bed.t = (struct tc_turntable){.level = level, .gain_r = 0.9, .azimuth_cyc = 3.0 / 360.0, .noise = noise, .rumble = 100.0, .hum = 8.0 * level / 6500.0, .rng = 11u, .input_hz = SR};
    dvs_motion_coef_set(&bed.k, SR, strcmp(profile, "mixvibes_v2") ? bed.s.def->resolution : -bed.s.def->resolution);
    bed.at = 30.0; bed.w = 1u;
}

/* The record runs, a hand stops it, and it rests for a while. */
static void held(double seconds) {
    for (int i = 0; i < SR; i++) turn(&bed, 1.0, 0.0);
    for (int i = 0; i < SR / 25; i++) turn(&bed, 1.0 - i / (SR / 25.0), 0.0);
    for (int i = 0; i < seconds * SR; i++) turn(&bed, 0.0, 0.0);
}

static void scenes(const char *profile, double level, double noise) {
    for (size_t n = 0; n < sizeof all / sizeof *all; n++) {
        const struct scene *c = &all[n];
        open_bed(profile, level, noise);
        held(1.0);
        CHECK(bed.q.rests, "%s, level %.0f, before \"%s\": it does not rest", profile, level, c->name);
        if (c->what == HUM) bed.t.hum = 60.0 * level / 6500.0;
        if (c->what == RUMBLE) bed.t.rumble = 400.0;
        const uint32_t before = bed.q.go, from = bed.w;
        const double place = bed.at, sign = bed.k.carrier < 0 ? -1.0 : 1.0;
        double border = -1.0, seen = -1.0, missing = 0.0, fast = 0.0;
        unsigned told = 0;
        for (int i = 0; i < 5 * SR; i++) {
            const double t = (double)i / SR, v = speed_at(c, t);
            if (border < 0.0 && fabs(v) >= DVS_MOTION_GOES && fabs(bed.at - place) * bed.s.def->resolution >= 1.0) border = t;
            const uint32_t go = bed.q.go;
            turn(&bed, v, c->what == KNOCK && t < 0.3 ? c->b * exp(-t * 25.0) * sin(2.0 * M_PI * c->a * t) : 0.0);
            if (bed.q.go == go) continue;
            told++;
            if (seen < 0.0) {
                seen = (double)(i + 1) / SR;
                fast = fabs(v);
                missing = (bed.at - place) * 1000.0 - sign * (bed.moved - bed.went[bed.q.go & ((1u << 20) - 1u)]) / bed.s.def->resolution * 1000.0;
            }
        }
        if (!c->starts) {
            CHECK(bed.q.go == before && !told, "%s, level %.0f: %s: taken for a start %.0f ms after it began", profile, level, c->name, seen * 1000.0);
            for (int i = 0; i < SR / 2; i++) turn(&bed, 0.0, 0.0);
            CHECK(bed.q.rests, "%s, level %.0f: after \"%s\" it does not rest any more", profile, level, c->name);
            for (int i = 0; i < SR / 2; i++) turn(&bed, i < SR / 7 ? i * 7.0 / SR : 1.0, 0.0);
            CHECK(bed.q.go != before && bed.q.go - from > 5u * SR, "%s, level %.0f: a real start after \"%s\" is not seen", profile, level, c->name);
            continue;
        }
        CHECK(told == 1u, "%s, level %.0f: %s: told %u times", profile, level, c->name, told);
        if (!told) continue;
        CHECK(seen - border < 0.020, "%s, level %.0f: %s: seen %.1f ms after it was as fast as the border", profile, level, c->name, (seen - border) * 1000.0);
        /* Slower than 0.06 of its speed no record is heard, held or not: so far it is by then. And the follower is a millisecond behind, whatever the speed. */
        const double unheard = 1000.0 * UNHEARD * UNHEARD * c->a / fabs(c->b) / 2.0;
        CHECK(fabs(missing) < unheard + fast + 0.4, "%s, level %.0f: %s: %.2f ms of its way are missing, %.2f could not be heard", profile, level, c->name, missing, unheard);
    }
}

/* The slowest even turn that is a start, 0.01 apart. */
static double border_of(const char *profile, double level, double noise) {
    for (int step = 5; step < 40; step++) {
        open_bed(profile, level, noise);
        held(1.0);
        const uint32_t before = bed.q.go;
        for (int i = 0; i < 2 * SR; i++) turn(&bed, step / 100.0 * (i < SR / 5 ? i * 5.0 / SR : 1.0), 0.0);
        if (bed.q.go != before) return step / 100.0;
    }
    return 9.0;
}

int main(void) {
    static const char *const makers[] = {"serato_2a", "serato_2b", "traktor_a", "traktor_b", "traktor_mk2_a", "traktor_mk2_b", "mixvibes_v2", "pioneer_a"};
    static const double levels[3][2] = {{6500.0, 25.0}, {14000.0, 10.0}, {2500.0, 12.0}};
    for (size_t i = 0; i < sizeof makers / sizeof *makers; i++) {
        double least = 9.0, most = 0.0;
        for (int l = 0; l < 3; l++) {
            scenes(makers[i], levels[l][0], levels[l][1]);
            const double b = border_of(makers[i], levels[l][0], levels[l][1]);
            if (b < least) least = b;
            if (b > most) most = b;
        }
        printf("%-14s starts from %.2f to %.2f of its speed on\n", makers[i], least, most);
        CHECK(least > 0.10 && most <= 0.16, "%s: the border is at %.2f to %.2f", makers[i], least, most);
    }
    if (fails) { printf("%d of %d FAILED\n", fails, checks); return 1; }
    printf("PASS: test_dvs_rest (%d checks: eight records, three levels, %zu ways to move or not)\n", checks, sizeof all / sizeof *all);
    return 0;
}
