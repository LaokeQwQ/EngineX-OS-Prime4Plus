/*
 * EngineX OS — a record that is not clean, and a deck that keeps the key all the same (#506)
 *
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror -Ithird_party/xwax -Itools/dvs -Itools/ui-mod tools/ui-mod/test_dvs_dust.c \
 *       third_party/xwax/[a-z]*.c -lm -o test_dvs_dust && ./test_dvs_dust [-v]
 *
 * "A very quick pitch shift glitch every now and then, as if I quickly disengaged key lock, then turned it back on again", said the owner of a PRIME 4 with two
 * turntables, only with Key Lock on. A grain of dust makes the angle of the record's tone jump, the deck's speed jumps after it, and that was taken for a hand on
 * the record: the key was gone for half a second and more. Here the whole way is run, as in the hook: a turntable with its slider at some per cent, dust, pops, a
 * scratch in the record that comes again with every turn, fluff on the needle, a block of sound that is lost, one that is late -> the capture -> the tracker -> the
 * deck -> dvs_run.h and dvs_slip.h. And then hands: they have to be known as soon as before, to a sound block, and a record that a hand moves never has the key.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#include <stddef.h>
#include <stdint.h>
#include "dvs_rt.h"
#include "dvs_run.h"
#include "dvs_slip.h"

#include "../dvs/tc_dirt.h"

#include <stdio.h>

enum { SR = 44100, MOST = 1024 };
static struct dvs_rt_ring ring;
static struct dvs_rt_slot slots[DVS_RT_SLOTS];
static int fails, verbose;
#define CHECK(ok, ...) do { if (!(ok)) { fails++; printf("FAIL %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

struct table {
    struct tc_synth s;
    struct tc_turntable t;
    struct tc_dirt d;
    struct dvs_run run;
    struct dvs_slip slip;
    uint32_t block;
    double at, now, v;               /* the record: s; the time; its speed at the last sample */
    double deck, under, alone;       /* s of the song: the deck, the one underneath (SLIP), and a record that nobody touches */
    int lose, late;                  /* this block never comes; or it comes after the deck has asked for it */
    int key, hand;
};

static void needle(struct table *k, const struct tc_synth *s, uint32_t block, unsigned seed, enum tc_dirt_kind kind, double size, double every) {
    memset(&ring, 0, sizeof ring);
    memset(k, 0, sizeof *k);
    ring.slots = slots; ring.active_mask = 8u; ring.pair[3] = 3u; ring.carrier[3] = s->def->resolution;
    dvs_motion_skip(&ring.queue[3]);
    k->s = *s;
    k->t = (struct tc_turntable){.level = 6500.0, .gain_r = 0.9, .azimuth_cyc = 3.0 / 360.0, .noise = 25.0, .rumble = 100.0, .hum = 8.0, .rng = 7u + seed, .input_hz = SR};
    tc_dirt_open(&k->d, kind, size, every, seed);
    k->block = block;
    k->at = 5.0 + 0.77 * seed;
    k->v = 1.0;
}

/* One sound block; speed(k, time) is the record's. Returns its mean speed. */
static double turn(struct table *k, double (*speed)(const struct table *, double)) {
    static int32_t in[MOST * 8];
    static double v[MOST];
    double mean = 0.0, moved = 0.0;
    for (uint32_t i = 0u; i < k->block; i++) {
        const double t = k->now + (double)i / SR, swing = 1.0 + 0.001 * sin(2.0 * M_PI * t / 1.8) + 0.0006 * sin(2.0 * M_PI * 6.3 * t) + 0.0003 * sin(2.0 * M_PI * 22.0 * t);
        double add[2] = {0.0, 0.0};
        int16_t f[2];
        k->v = speed(k, t) * swing;
        const double level = k->t.level;
        k->t.level *= tc_dirt_sample(&k->d, k->v, SR, level, t, add);
        tc_turntable_sample(&k->s, &k->t, k->at * k->s.def->resolution, k->v, t, f);
        k->t.level = level;
        for (int c = 0; c < 2; c++) in[i * 8u + 4u + (unsigned)c] = (int32_t)((uint32_t)(uint16_t)(int16_t)fmax(-32768.0, fmin(32767.0, f[c] + add[c])) << 16);
        k->at += k->v / SR;
        mean += k->v / k->block;
    }
    k->now += (double)k->block / SR;
    ring.tail = ring.head;
    if (!k->lose && !k->late) dvs_rt_capture_tap_and_mute(&ring, in, k->block, DVS_ALSA_FMT_S32_LE, 8, 32, SR);
    dvs_motion_take(&ring.queue[3], v, k->block, DVS_DEGREES_PER_SECOND / (float)ring.carrier[3], SR, SR);
    if (k->late) dvs_rt_capture_tap_and_mute(&ring, in, k->block, DVS_ALSA_FMT_S32_LE, 8, 32, SR);
    k->key = dvs_run_block(&k->run, v, k->block, SR, 1);
    const int was = k->hand;
    k->hand = dvs_slip_block(&k->slip, v, k->block, SR);
    for (uint32_t i = 0u; i < k->block; i++) moved += v[i] / 200.0;
    /* Engine: underneath the song goes on while a hand is on the record, and the deck goes there when it lets go. */
    k->deck += moved;
    k->under = k->hand ? k->under + k->slip.speed * k->block / SR : was ? k->under + moved : k->deck;
    if (was && !k->hand) k->deck = k->under;
    return mean;
}

static double slider;
static double runs(const struct table *k, double t) { (void)k; (void)t; return slider; }

struct heard { double wrong, longest; int times, hands; unsigned dirt; };
/* 13 s of a record that nobody touches: how long is the song's key wrong by more than 12 cents, and how often is a hand seen? lost, late: s between two such blocks. */
static struct heard listen(const struct tc_synth *s, uint32_t block, unsigned seed, enum tc_dirt_kind kind, double size, double lost, double late) {
    static struct table k;
    struct heard h = {0};
    double since = 0.0, next = 3.0;
    needle(&k, s, block, seed, kind, size, 1.6);
    slider = 1.021 + 0.0117 * seed;
    while (k.now < 15.5) {
        k.lose = k.late = 0;
        if (lost + late > 0.0 && k.now > next) {
            k.lose = lost > 0.0;
            k.late = late > 0.0;
            next += lost + late;
        }
        const int hand = k.hand;
        const double mean = turn(&k, runs), cents = 1200.0 * log2(mean / (k.key ? k.run.told : 1.0)), dt = (double)block / SR;
        if (k.now < 2.5) continue;
        h.hands += k.hand && !hand;
        if (fabs(cents) < 12.0) { since = 0.0; continue; }
        h.times += since == 0.0;
        h.wrong += dt;
        since += dt;
        if (since > h.longest) h.longest = since;
    }
    h.dirt = k.d.count;
    return h;
}

static void dust(const struct tc_synth *s, unsigned seeds) {
    static const struct { enum tc_dirt_kind kind; double size; int never; } dirt[] = {
        {TC_CLEAN, 0.0, 1}, {TC_GRAINS, 1.0, 1}, {TC_GRAINS, 2.0, 1}, {TC_GRAINS, 4.0, 0}, {TC_POPS, 0.6, 1}, {TC_POPS, 1.0, 0}, {TC_POPS, 2.0, 0}, {TC_POPS, 4.0, 0},
        {TC_BURSTS, 0.6, 0}, {TC_BURSTS, 2.0, 0}, {TC_SCRATCHED, 1.0, 1}, {TC_SCRATCHED, 4.0, 0}, {TC_FLUFF, 0.5, 1}, {TC_FLUFF, 0.1, 0}, {TC_FLUFF, 0.0, 0}, {TC_BASS, 0.3, 1}};
    static const uint32_t blocks[] = {256, 225, 1024};
    for (unsigned i = 0u; i < sizeof dirt / sizeof *dirt + 2u; i++) {
        const int block_lost = i == sizeof dirt / sizeof *dirt, block_late = i == sizeof dirt / sizeof *dirt + 1u, more = block_lost || block_late;
        const char *const name = block_lost ? "a sound block that is lost" : block_late ? "a sound block that is late" : tc_dirt_name[dirt[i].kind];
        const double size = more ? 0.0 : dirt[i].size;
        struct heard all = {0};
        for (unsigned seed = 1u; seed <= seeds; seed++) {
            const uint32_t block = blocks[(seed + i) % 3u];
            const struct heard h = listen(s, block, seed, more ? TC_CLEAN : dirt[i].kind, size, block_lost ? 1.3 : 0.0, block_late ? 1.3 : 0.0);
            all.wrong += h.wrong; all.times += h.times; all.hands += h.hands; all.dirt += h.dirt;
            if (h.longest > all.longest) all.longest = h.longest;
            /* It is no hand, whatever it is: at once, or before anybody can hear another key in it. */
            CHECK(h.longest < 0.075 + 0.5 * (double)block / SR, "%s, %s of %.1f, blocks of %u: the key was wrong for %.0f ms", s->def->name, name, size, block, h.longest * 1000.0);
            if (more || dirt[i].never) CHECK(!h.times && !h.hands, "%s, %s of %.1f, blocks of %u: the key was wrong %d times, a hand seen %d times", s->def->name, name, size, block, h.times, h.hands);
        }
        if (verbose) printf("%-14s %-24s %.1f: %3u in a minute, the key wrong %2d times, %4.0f ms in all, %3.0f at a time; for SLIP %d hands\n", s->def->name, name, size, all.dirt, all.times,
                            all.wrong * 1000.0, all.longest * 1000.0, all.hands);
    }
}

/* The motor is switched off, and the record runs down evenly: 12 s from full speed to a stand on a real unit (#333). The key stays until half the speed, dust or not. And it
 * is switched on again before that: the same way up. */
static struct { double begin, turns, rate; } motor;
static double stopped = 1e9; /* by a hand, in 50 ms */
static double coasts(const struct table *k, double t) {
    (void)k;
    const double x = t - motor.begin, speed = x < 0.0 ? 1.0 : x < motor.turns ? 1.0 - motor.rate * x : fmin(1.0, 1.0 - motor.rate * (2.0 * motor.turns - x));
    return t < stopped ? speed : t < stopped + 0.05 ? speed * (0.5 + 0.5 * cos(M_PI * (t - stopped) / 0.05)) : 0.0;
}

static void run_down(const struct tc_synth *s, unsigned seeds, int ways) {
    static const struct { enum tc_dirt_kind kind; double size; } dirt[] = {{TC_CLEAN, 0.0}, {TC_GRAINS, 1.0}, {TC_GRAINS, 4.0}, {TC_POPS, 1.0}, {TC_POPS, 2.0}, {TC_POPS, 4.0}, {TC_BURSTS, 0.6},
        {TC_BURSTS, 2.0}, {TC_SCRATCHED, 1.0}, {TC_SCRATCHED, 4.0}, {TC_FLUFF, 0.5}, {TC_FLUFF, 0.1}, {TC_FLUFF, 0.0}, {TC_BASS, 0.3}};
    static const uint32_t blocks[] = {256, 225, 1024};
    static struct table k;
    for (int up = 0; up < ways; up++) /* off; and on again on the way */
        for (unsigned i = 0u; i < sizeof dirt / sizeof *dirt; i++) {
            unsigned good = 0u, back = 0u, times = 0u, slips = 0u;
            double longest = 0.0, away = 0.0, first = 0.0, high = 0.0, low = 2.0;
            for (unsigned seed = 1u; seed <= seeds; seed++) {
                needle(&k, s, blocks[(seed + i) % 3u], seed, dirt[i].kind, dirt[i].size, 1.6);
                motor.begin = 3.0 + 0.11 * seed; motor.rate = 1.0 / 12.0; motor.turns = up ? 4.5 : 1e9; /* down to 0.625, and up again */
                double since = 0.0, lost = 0.0, worst = 0.0, gone = 0.0, at_turn = 0.0;
                int turning = 0; /* dirt within half a second of the moment in which the motor goes on: neither the old speed nor the old change holds, and it takes its half second of even running */
                while (up ? k.now < motor.begin + 10.0 : k.v > 0.505 || k.now < motor.begin) {
                    const double dt = (double)k.block / SR;
                    const int hand = k.hand;
                    (void)turn(&k, coasts);
                    if (k.now < motor.begin) { CHECK(k.now < 1.5 || k.key || dirt[i].kind != TC_CLEAN, "the motor: no key before it is off"); continue; }
                    slips += k.hand && !hand;
                    if (k.hand) gone += dt;
                    if (k.key) { since = 0.0; continue; }
                    if (since == 0.0) turning = up && fabs(k.now - motor.begin - motor.turns) < 0.5;
                    if (turning) { since += dt; at_turn += dt; continue; }
                    if (since == 0.0) { times++; if (lost == 0.0) { first += k.v; if (k.v > high) high = k.v; if (k.v < low) low = k.v; } }
                    since += dt; lost += dt;
                    if (since > worst) worst = since;
                }
                good += lost == 0.0;
                back += lost > 0.0 && k.key;
                away += lost;
                if (worst > longest) longest = worst;
                CHECK(worst < 0.075 + 0.5 * (double)k.block / SR, "%s, the motor is switched off%s, %s of %.1f, blocks of %u: the key was gone for %.0f ms, %.0f in all", s->def->name, up ? " and on" : "",
                      tc_dirt_name[dirt[i].kind], dirt[i].size, k.block, worst * 1000.0, lost * 1000.0);
                CHECK(at_turn < 3.0, "%s, %s of %.1f, just when the motor goes on: the key was gone for %.0f ms", s->def->name, tc_dirt_name[dirt[i].kind], dirt[i].size, at_turn * 1000.0);
                CHECK(gone < 1.0 + 0.2 * slips, "%s, the motor is switched off%s, %s of %.1f: SLIP took it for a hand for %.1f s", s->def->name, up ? " and on" : "", tc_dirt_name[dirt[i].kind], dirt[i].size, gone);
            }
            if (verbose) printf("%-14s motor off%s, %-24s %.1f: key never gone in %2u of %u, back in %2u; gone %2u times, first at %.2f (%.2f to %.2f) of the speed, %5.0f ms at the longest; SLIP: %u hands\n", s->def->name,
                                up ? " and on" : "       ", tc_dirt_name[dirt[i].kind], dirt[i].size, good, seeds, back, times, good < seeds ? first / (seeds - good) : 0.0, high, low > 1.5 ? 0.0 : low, longest * 1000.0, slips);
        }
}

/* What a hand does from `begin` on: to `to` in `ramp`, there for `holds`, back in `back`; or it scratches. */
static struct { double begin, to, ramp, holds, back, hz, size; } hand;
static double held(const struct table *k, double t) {
    (void)k;
    const double x = t - hand.begin, off = x - hand.ramp - hand.holds;
    if (x < 0.0) return slider;
    if (off >= 0.0) return hand.back > 0.0 && off < hand.back ? hand.to + (slider - hand.to) * (0.5 - 0.5 * cos(M_PI * off / hand.back)) : slider;
    if (x < hand.ramp) return slider + (hand.to - slider) * (0.5 - 0.5 * cos(M_PI * x / hand.ramp));
    return hand.hz > 0.0 ? hand.size * sin(2.0 * M_PI * hand.hz * (x - hand.ramp)) : hand.to;
}

static void hands(const struct tc_synth *s) {
    static const struct { double to, ramp, holds, back, hz, size, known; const char *what; } moves[] = {
        /* known: ms, a sound block more than r10 needed */
        {0.0, 0.005, 0.8, 0.08, 0.0, 0.0, 9.0, "stopped in 5 ms"}, {0.0, 0.02, 0.8, 0.08, 0.0, 0.0, 14.0, "stopped in 20 ms"}, {0.0, 0.05, 0.8, 0.08, 0.0, 0.0, 21.0, "stopped in 50 ms"},
        {0.0, 0.15, 0.8, 0.3, 0.0, 0.0, 37.0, "stopped in 150 ms"}, {0.0, 0.4, 0.8, 0.3, 0.0, 0.0, 82.0, "stopped in 400 ms"}, {1.4, 0.05, 0.4, 0.1, 0.0, 0.0, 25.0, "pushed by 40 %"},
        {-6.0, 0.08, 0.4, 0.2, 0.0, 0.0, 16.0, "spun back"}, {0.0, 0.03, 2.0, 0.08, 2.5, 2.5, 16.0, "a baby scratch"}, {0.0, 0.02, 2.0, 0.05, 5.0, 5.0, 14.0, "a hard scratch"},
        {0.0, 0.02, 2.0, 0.05, 9.0, 1.2, 14.0, "a scribble"}, {0.0, 0.05, 2.0, 0.1, 0.8, 1.0, 21.0, "slow strokes as fast as the record ran"}, {3.0, 0.05, 0.3, 0.3, 0.0, 0.0, 15.0, "thrown forwards"}};
    static struct table k;
    for (unsigned m = 0u; m < sizeof moves / sizeof *moves; m++)
        for (unsigned seed = 0u; seed < 4u; seed++) {
            const uint32_t block = seed % 2u ? 225u : 256u;
            needle(&k, s, block, seed, TC_CLEAN, 0.0, 0.0);
            slider = 1.0;
            hand.begin = 2.0 + 0.0013 * seed; hand.to = moves[m].to; hand.ramp = moves[m].ramp; hand.holds = moves[m].holds; hand.back = moves[m].back; hand.hz = moves[m].hz; hand.size = moves[m].size;
            double let = 0.0, taken = 0.0;
            const double off = hand.begin + hand.ramp + hand.holds;
            while (k.now < off + 3.0) {
                const int key = k.key;
                const double start = k.now;
                (void)turn(&k, held);
                if (k.now < hand.begin) { CHECK(k.now < 1.5 || k.key, "%s: no key before the hand", moves[m].what); continue; }
                if (key && !k.key && let == 0.0) let = start > hand.begin ? start : hand.begin; /* this block is heard without the key */
                if (!key && k.key) taken = start;
            }
            CHECK(let > 0.0 && (let - hand.begin) * 1000.0 < moves[m].known, "%s, %s: noticed after %.1f ms", s->def->name, moves[m].what, (let - hand.begin) * 1000.0);
            CHECK(taken > off + 0.3 && taken < off + 2.0 && k.key, "%s, %s: the key is back %.2f s after the hand let go", s->def->name, moves[m].what, taken - off);
        }

    /* A hand that brakes slowly is no motor: once the key is gone it does not come back while the record becomes slower. And one that stops a record with its motor off is known as soon as ever. */
    static const double brakes[] = {0.7, 1.0, 1.5, 2.0, 3.0, 4.0, 5.0};
    for (unsigned b = 0u; b < sizeof brakes / sizeof *brakes; b++) {
        int went = 0, came = 0;
        needle(&k, s, 256u, b, TC_CLEAN, 0.0, 0.0);
        slider = 1.0;
        hand.begin = 2.5; hand.to = 0.0; hand.ramp = brakes[b]; hand.holds = 0.3; hand.back = 0.0; hand.hz = 0.0;
        while (k.now < hand.begin + hand.ramp) { const int key = k.key; (void)turn(&k, held); went += key && !k.key; came += k.now > hand.begin && !key && k.key; }
        CHECK(went == 1 && !came && !k.key, "%s, braked in %.1f s: the key went %d times and came back %d times", s->def->name, brakes[b], went, came);
    }
    for (unsigned seed = 0u; seed < 4u; seed++) {
        double let = 0.0;
        needle(&k, s, 256u, seed, TC_CLEAN, 0.0, 0.0);
        motor.begin = 2.0; motor.rate = 1.0 / 12.0; motor.turns = 1e9;
        slider = 1.0;
        stopped = 3.5 + 0.7013 * seed;
        while (k.now < stopped + 1.0) { const int key = k.key; const double start = k.now; (void)turn(&k, coasts); if (key && !k.key && k.now > stopped) let = fmax(0.0, start - stopped); }
        stopped = 1e9;
        CHECK(let > 0.0 && let < 0.021 && !k.key, "%s, stopped with the motor off: noticed after %.1f ms", s->def->name, let * 1000.0);
    }

    /* Forty stops one after the other with SLIP on: each time the song goes on underneath, and what the record lost until the hand was known does not add up. */
    needle(&k, s, 256u, 1u, TC_CLEAN, 0.0, 0.0);
    slider = 1.0;
    hand.to = 0.0; hand.ramp = 0.02; hand.holds = 0.25; hand.back = 0.08; hand.hz = 0.0;
    hand.begin = 1e9;
    while (k.now < 2.0) (void)turn(&k, held);
    const double deck = k.deck, now = k.now;
    int seen = 0;
    for (int n = 0; n < 40; n++) {
        hand.begin = k.now + 0.7;
        while (k.now < hand.begin + 0.95) { const int was = k.hand; (void)turn(&k, held); seen += k.hand && !was; }
    }
    const double lost = (now + (k.deck - deck) - k.now) * 1000.0;
    if (verbose) printf("%-14s forty stops with SLIP: seen %d, the song is %.1f ms from where it would have been\n", s->def->name, seen, lost);
    CHECK(seen == 40 && !k.hand && fabs(lost) < 5.0, "%s: forty stops with SLIP: seen %d, the song is %.1f ms from where it would have been", s->def->name, seen, lost);
}

int main(int argc, char **argv) {
    static const char *const records[] = {"serato_2b", "traktor_a", "pioneer_a"};
    verbose = argc > 1 && !strcmp(argv[1], "-v");
    for (unsigned r = 0u; r < sizeof records / sizeof *records; r++) {
        struct tc_synth s;
        if (!tc_synth_open(&s, records[r], 90.0)) { CHECK(0, "no record %s", records[r]); continue; }
        dust(&s, r ? 1u : 3u);
        run_down(&s, argc > 2 ? 8u : r ? 1u : 2u, argc > 2 || !r ? 2 : 1); /* -v 8: all of them eight times */
        hands(&s);
        tc_synth_close(&s);
    }
    printf(fails ? "test_dvs_dust: %d FAILED\n" : "test_dvs_dust: OK\n", fails);
    return fails != 0;
}
