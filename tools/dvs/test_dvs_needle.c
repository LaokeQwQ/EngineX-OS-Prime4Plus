/*
 * EngineX OS — where a needle was put down, and what is no needle at all (#506).
 *
 * Every kind of record on a modelled turntable. A needle that goes up and comes down somewhere else is one needle drop, at that
 * place of the record, with the lead-in the record has (10 s on every vinyl, none on a CD). A hand on the record never is one:
 * spun back over the first seconds at up to six times the speed, scrubbed over the first beat, rocked slowly to a cue, stopped
 * and let go. Otherwise the track would jump to its start in the middle of a set. Nor is a deck that hums while its record stands.
 * A needle that skips some grooves never left the record: the decoder says how far it skipped, and the track goes along by that.
 *
 *   test_dvs_needle [record] [-v]
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#define _POSIX_C_SOURCE 200809L
#include "dvs_decoder.h"
#include "tc_synth.h"

#include <stdio.h>

enum { RATE = 44100, BLOCK = 256 };
static int failed, verbose;
#define CHECK(ok, ...) do { if (!(ok)) { failed++; printf("FAIL %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

struct table {
    struct tc_synth s;
    struct tc_turntable t;
    struct dvs_decoder *dec;
    dvs_state_t st;
    double at, time, v;
    double hum, hum_hz, hum_apart; /* of a badly earthed turntable, whatever its record does; the right channel is behind the left by hum_apart */
    int16_t pcm[BLOCK * 2];
    int fill;
};

static void sample(struct table *k, int up) {
    int16_t f[2];
    if (up) for (int c = 0; c < 2; c++) f[c] = (int16_t)lrint(4.0 * tc_synth_noise(&k->t.rng));
    else tc_turntable_sample(&k->s, &k->t, k->at * k->s.def->resolution, k->v, k->time, f);
    for (int c = 0; c < 2; c++) f[c] = (int16_t)(f[c] + lrint(k->hum * sin(2.0 * M_PI * k->hum_hz * k->time - c * k->hum_apart)));
    memcpy(k->pcm + k->fill * 2, f, sizeof f);
    k->time += 1.0 / RATE;
    if (!up) k->at += k->v / RATE;
    if (k->at < 0.0) k->at = 0.0; /* the edge */
    if (++k->fill < BLOCK) return;
    k->fill = 0;
    dvs_decoder_process(k->dec, k->pcm, BLOCK, &k->st);
}

/* To speed `to` in `ramp` seconds, and on for `seconds` in all. */
static void turn(struct table *k, double to, double ramp, double seconds) {
    const double from = k->v;
    for (long i = 0; i < (long)(seconds * RATE); i++) {
        double x = ramp > 0.0 && i < ramp * RATE ? 0.5 - 0.5 * cos(M_PI * i / (ramp * RATE)) : 1.0;
        k->v = from + (to - from) * x;
        sample(k, 0);
    }
}
static void scrub(struct table *k, double hz, double size, double seconds) {
    for (long i = 0; i < (long)(seconds * RATE); i++) { k->v = size * sin(2.0 * M_PI * hz * i / RATE); sample(k, 0); }
    k->v = 0.0;
}
static void up(struct table *k, double seconds) { for (long i = 0; i < (long)(seconds * RATE); i++) sample(k, 1); }
static void down(struct table *k, double at) { k->at = at; k->v = 1.0; }

static void record(const char *name, double lead) {
    struct table k;
    memset(&k, 0, sizeof k);
    if (!tc_synth_open(&k.s, name, 200.0)) { CHECK(0, "no record %s", name); return; }
    k.t = (struct tc_turntable){.level = 6000, .gain_r = 0.85, .azimuth_cyc = 0.01, .noise = 40, .rumble = 120, .hum = 20, .rng = 5u};
    k.dec = dvs_decoder_create(RATE, DVS_MODE_AUTO, NULL, false, NULL);
    k.v = 1.0; k.at = 100.0;
    turn(&k, 1.0, 0, 3.0);
    CHECK(k.st.locked && !strcmp(k.st.profile, name) && k.st.needle_seq == 0, "%s: the first record is no needle drop (%s, %u)", name, k.st.profile, k.st.needle_seq);
    CHECK(k.st.lead_ms == lead, "%s: lead-in %.0f ms, should be %.0f", name, k.st.lead_ms, lead);
    static const double places[] = {1.0, 5.0, 9.5, 11.0, 40.0, 1.5, 150.0};
    unsigned seq = 0;
    for (unsigned i = 0; i < sizeof places / sizeof *places; i++) {
        up(&k, 0.8);
        down(&k, places[i]);
        turn(&k, 1.0, 0, 0.6);
        const double off = k.st.needle_ms / 1000.0 - places[i]; /* it is known a moment after it came down */
        CHECK(k.st.needle_seq == ++seq && off > -0.02 && off < 0.35, "%s: needle put down at %.1f s: %u drops, %.3f s", name, places[i], k.st.needle_seq - seq + 1, k.st.needle_ms / 1000.0);
        CHECK(k.st.needle_skip_ms == 0.0, "%s: the needle was lifted for 0.8 s, and still it skipped %.2f s", name, k.st.needle_skip_ms / 1000.0);
        if (verbose) printf("%-14s needle at %5.1f s: known %.0f ms later\n", name, places[i], off * 1000.0);
        seq = k.st.needle_seq;
    }
    static const double spins[] = {-1.0, -2.0, -4.0, -6.0};
    for (unsigned i = 0; i < sizeof spins / sizeof *spins; i++) { /* from 17 s back to 3 s, and on */
        if (k.s.def->resolution * -spins[i] > 16000.0) continue; /* a tone the input cannot follow (Traktor's CD, 18 kHz) */
        up(&k, 0.5);
        down(&k, 17.0);
        turn(&k, 1.0, 0, 1.0);
        seq = k.st.needle_seq;
        turn(&k, spins[i], 0.12, 14.0 / -spins[i]);
        const double back = k.at;
        turn(&k, 1.0, 0.15, 2.0);
        CHECK(k.st.needle_seq == seq && k.st.locked, "%s: spun back by hand at %.0f times the speed to %.1f s: %u needle drops, the last at %.1f s", name, -spins[i], back, k.st.needle_seq - seq, k.st.needle_ms / 1000.0);
        CHECK(fabs(k.st.position_ms / 1000.0 - k.at) < 0.05, "%s: and the position is %.2f s, should be %.2f", name, k.st.position_ms / 1000.0, k.at);
    }
    seq = k.st.needle_seq;
    scrub(&k, 4.0, 1.5, 4.0);        /* the first beat, */
    scrub(&k, 0.5, 0.6, 6.0);        /* slowly to its edge */
    turn(&k, 0.03, 0.1, 6.0);        /* a hand that pushes the record along, slower than the needle can read */
    turn(&k, 0.0, 0.05, 3.0);
    turn(&k, 1.0, 0.05, 1.5);
    CHECK(k.st.needle_seq == seq, "%s: pushed along slowly: %u needle drops, the last at %.2f s", name, k.st.needle_seq - seq, k.st.needle_ms / 1000.0);
    seq = k.st.needle_seq;
    turn(&k, 0.01, 0.05, 20.0);      /* so slowly that nothing is heard at all: 0.2 s of the record */
    turn(&k, 1.0, 0.05, 1.5);
    CHECK(k.st.needle_seq == seq, "%s: crept on unheard: %u needle drops, the last at %.2f s", name, k.st.needle_seq - seq, k.st.needle_ms / 1000.0);
    seq = k.st.needle_seq;
    scrub(&k, 5.0, 5.0, 3.0);        /* a hard scratch */
    turn(&k, 1.0, 0.05, 1.0);
    CHECK(k.st.needle_seq == seq, "%s: a hand on the record in the lead-in: %u needle drops, the last at %.2f s", name, k.st.needle_seq - seq, k.st.needle_ms / 1000.0);
    static const struct { double by, air; } skips[] = {{-1.8, 0.0}, {1.8, 0.0}, {-3.6, 0.04}, {9.0, 0.1}, {-1.8, 0.004}, {-7.2, 0.0}};
    up(&k, 0.8);
    down(&k, 30.0);
    turn(&k, 1.0, 0, 1.0);
    for (unsigned i = 0; i < sizeof skips / sizeof *skips; i++) { /* over some grooves, some of them with a hop */
        seq = k.st.needle_seq;
        up(&k, skips[i].air);
        k.at += skips[i].by;
        turn(&k, 1.0, 0, 0.6);
        CHECK(k.st.needle_seq == seq + 1 && fabs(k.st.needle_skip_ms / 1000.0 - skips[i].by) < 0.03,
              "%s: skipped by %.1f s after %.0f ms in the air: %u times, by %.2f s", name, skips[i].by, skips[i].air * 1000.0, k.st.needle_seq - seq, k.st.needle_skip_ms / 1000.0);
    }
    scrub(&k, 3.0, 1.5, 2.1);        /* and in a scratch, where the hand is rough */
    seq = k.st.needle_seq;
    k.at -= 1.8;
    scrub(&k, 3.0, 1.5, 2.1);
    turn(&k, 1.0, 0.05, 0.6);
    CHECK(k.st.needle_seq == seq + 1 && fabs(k.st.needle_skip_ms / 1000.0 + 1.8) < 0.05, "%s: skipped by -1.8 s in a scratch: %u times, by %.2f s", name, k.st.needle_seq - seq, k.st.needle_skip_ms / 1000.0);
    static const struct { double held, by, on; } holds[] = {{0.5, -1.8, 0.15}, {0.3, 1.8, 0.05}, {4.0, -3.6, 0.3}, {1.0, 5.4, 0.08}};
    for (unsigned i = 0; i < sizeof holds / sizeof *holds; i++) { /* a hand stops the record, and the needle jumps a groove under it */
        turn(&k, 1.0, 0.05, 1.0);
        turn(&k, 0.0, 0.06, holds[i].held);
        seq = k.st.needle_seq;
        k.at += holds[i].by;
        turn(&k, 0.0, 0, 0.1);
        turn(&k, 1.0, holds[i].on, 0.8);
        CHECK(k.st.needle_seq == seq + 1 && fabs(k.st.needle_skip_ms / 1000.0 - holds[i].by) < 0.1, "%s: held for %.1f s and skipped by %.1f s: %u times, by %.2f s",
              name, holds[i].held, holds[i].by, k.st.needle_seq - seq, k.st.needle_skip_ms / 1000.0);
    }
    static const struct { double hz, size, by; } throws[] = {{3.0, 3.0, -1.8}, {2.5, 4.0, 1.8}, {4.0, 4.0, -1.8}, {2.0, -3.0, 1.8}, {1.5, 6.0, -3.6}};
    for (unsigned i = 0; i < sizeof throws / sizeof *throws; i++) { /* the same between two scratches: a hand holds it, and throws it on faster than any platter starts */
        turn(&k, 1.0, 0.05, 1.0);
        turn(&k, 0.0, 0.06, 0.35);
        seq = k.st.needle_seq;
        k.at += throws[i].by;
        scrub(&k, throws[i].hz, throws[i].size, 1.0 / throws[i].hz);
        turn(&k, 1.0, 0.05, 0.6);
        CHECK(k.st.needle_seq == seq + 1 && fabs(k.st.needle_skip_ms / 1000.0 - throws[i].by) < 0.1, "%s: held, skipped by %.1f s and thrown at up to %.0f times the speed: %u times, by %.2f s",
              name, throws[i].by, fabs(throws[i].size), k.st.needle_seq - seq, k.st.needle_skip_ms / 1000.0);
    }
    turn(&k, 0.0, 0.06, 0.5); /* and lifted from the standing record, put down by hand somewhere else */
    seq = k.st.needle_seq;
    up(&k, 1.0);
    k.at += 4.6;
    turn(&k, 1.0, 0.4, 1.0);
    CHECK(k.st.needle_seq == seq + 1 && k.st.needle_skip_ms == 0.0, "%s: put down 4.6 s further on the standing record: %u needle drops, skipped %.2f s", name, k.st.needle_seq - seq, k.st.needle_skip_ms / 1000.0);
    static const double hops[] = {0.03, 0.1, 0.2, 0.3};
    for (unsigned i = 0; i < sizeof hops / sizeof *hops; i++) { /* put down, and it hops: that is where it was put */
        up(&k, 0.8);
        down(&k, 60.0 + 10.0 * i);
        turn(&k, 1.0, 0, hops[i]);
        k.at -= 1.8;
        turn(&k, 1.0, 0, 0.6);
        CHECK(k.st.needle_skip_ms == 0.0 && fabs(k.st.needle_ms / 1000.0 - (k.at - 0.55)) < 0.12, "%s: hopped %.2f s after it was put down: at %.2f s, skipped %.2f s", name, hops[i], k.st.needle_ms / 1000.0, k.st.needle_skip_ms / 1000.0);
        turn(&k, 1.0, 0, 0.5);
        seq = k.st.needle_seq;
        k.at += 1.8;
        turn(&k, 1.0, 0, 0.6);
        CHECK(k.st.needle_seq == seq + 1 && fabs(k.st.needle_skip_ms / 1000.0 - 1.8) < 0.05, "%s: and a skip a second later is one: %.2f s", name, k.st.needle_skip_ms / 1000.0);
    }
    static const struct { double air, by; } puts[] = {{15, 0.6}, {25, 0.9}, {25, -0.8}, {0.3, -1.8}, {60, 0.4}};
    for (unsigned i = 0; i < sizeof puts / sizeof *puts; i++) { /* a sticker on the record: put down again right beside, while the platter turns */
        seq = k.st.needle_seq;
        const double at = k.at + puts[i].by;
        up(&k, puts[i].air);
        down(&k, at);
        turn(&k, 1.0, 0, 0.6);
        CHECK(k.st.needle_seq == seq + 1 && k.st.needle_skip_ms == 0.0, "%s: up for %.1f s and down %+.1f s from there: %u needle drops, skipped %.2f s", name, puts[i].air, puts[i].by, k.st.needle_seq - seq, k.st.needle_skip_ms / 1000.0);
    }
    /* Lifted, and put down again near its old place: never a skip, wherever in the code the needle leaves the record and comes back. The old place can be read once more
     * in that moment (#506: 3 of 100, and the track went on from where the DJ had moved the deck meanwhile). */
    static const double airs[] = {0.3, 0.45, 0.6, 1.0, 1.3, 2.6}, bys[] = {1.8, 1.3, -1.8, 3.6, -2.5, 0.9};
    int wrong = 0;
    for (unsigned i = 0; i < 72; i++) {
        if (i % 24 == 0) { up(&k, 0.8); down(&k, 60.0); turn(&k, 1.0, 0, 1.0); }
        turn(&k, 1.0, 0, 0.5 + 0.0007 * i);
        seq = k.st.needle_seq;
        const double to = k.at + bys[i / 6 % 6];
        const int quiet = i % 2; /* exact silence, or an input's hiss */
        for (long n = 0; n < (long)(airs[i % 6] * RATE); n++) {
            sample(&k, 1);
            if (quiet && k.fill) k.pcm[k.fill * 2 - 1] = k.pcm[k.fill * 2 - 2] = 0;
        }
        down(&k, to);
        turn(&k, 1.0, 0, 0.3);
        wrong += k.st.needle_seq != seq + 1 || k.st.needle_skip_ms != 0.0;
    }
    CHECK(wrong == 0, "%s: lifted and put down near its old place 72 times: %d times taken for a needle that skipped", name, wrong);
    static const struct { double size, hz, apart, seconds; } hums[] = {{180, 100, 0.3, 20}, {120, 100, 1.2, 60}, {250, 100, 0.3, 20}, {250, 50, 1.2, 60}, {180, 50, 0.3, 60}, {60, 50, 0.3, 20}};
    for (unsigned i = 0; i < sizeof hums / sizeof *hums; i++) { /* the other deck plays, this one waits with the needle on its record */
        k.hum = hums[i].size; k.hum_hz = hums[i].hz; k.hum_apart = hums[i].apart;
        turn(&k, 1.0, 0, 2.0);
        seq = k.st.needle_seq;
        turn(&k, 0.0, 0.4, hums[i].seconds);
        turn(&k, 1.0, 0.5, 2.5);
        CHECK(k.st.needle_seq == seq, "%s: stood %.0f s with hum of %.0f at %.0f Hz, %.1f apart: %u needle drops, the last at %.2f s (the needle is at %.2f)", name, hums[i].seconds, hums[i].size, hums[i].hz, hums[i].apart, k.st.needle_seq - seq, k.st.needle_ms / 1000.0, k.at);
        up(&k, 5.0);
        seq = k.st.needle_seq; /* 50 Hz on the bare needle is read as a place on a Mixvibes record, before 5.4.0.6 too */
        down(&k, k.at + 20.0);
        turn(&k, 1.0, 0, 0.6);
        CHECK(k.st.needle_seq == seq + 1 && k.st.needle_skip_ms == 0.0, "%s: lifted for 5 s while it hums (%.0f at %.0f Hz, %.1f apart), put down at %.2f s: %u needle drops, the last at %.2f s, skipped %.2f s", name,
              hums[i].size, hums[i].hz, hums[i].apart, k.at - 0.6, k.st.needle_seq - seq, k.st.needle_ms / 1000.0, k.st.needle_skip_ms / 1000.0);
        k.at -= 20.0;
        k.hum = 0.0;
        turn(&k, 1.0, 0, 1.0);
    }
    /* Held and rocked at the cue, as slowly as a hand does it: it stays the record it is. Taken for another maker's, the deck let go of it. */
    turn(&k, 1.0, 0, 1.0);
    const int carrier = k.st.carrier_hz;
    int lost = 0;
    seq = k.st.needle_seq;
    for (unsigned i = 0; i < 90; i++) {
        static const double creep[] = {0.02, -0.03, 0.04, 0.03, -0.02, 0.06};
        const double from = k.time;
        turn(&k, creep[i % 6], 0.05, 0.4);
        scrub(&k, 0.3 + 0.17 * (i % 9), 0.05 + 0.04 * (i % 11), 0.6);
        if (k.st.carrier_hz != carrier || strcmp(k.st.profile, name)) {
            lost++;
            if (lost == 1) printf("%s: rocked at the cue from %.1f s on: now %s, %d Hz\n", name, from, k.st.profile, k.st.carrier_hz);
            turn(&k, 1.0, 0.05, 3.0);
        }
    }
    CHECK(!lost, "%s: lost %d times while a hand rocked it at the cue", name, lost);
    turn(&k, 1.0, 0.05, 1.0);
    CHECK(k.st.locked && k.st.needle_seq == seq, "%s: and it plays on from there: %u needle drops", name, k.st.needle_seq - seq);
    dvs_decoder_destroy(k.dec);
    dvs_decoder_free_all_luts();
    tc_synth_close(&k.s);
}

/* Another maker's record, put on after one with a tone up to three times as high, at any speed of the slider: recognised, and soon. */
static void another(const char *first, const char *then, double speed) {
    struct table k;
    memset(&k, 0, sizeof k);
    struct tc_synth other;
    if (!tc_synth_open(&k.s, first, 200.0) || !tc_synth_open(&other, then, 200.0)) { CHECK(0, "no record %s or %s", first, then); return; }
    k.t = (struct tc_turntable){.level = 6000, .gain_r = 0.85, .azimuth_cyc = 0.01, .noise = 40, .rumble = 120, .hum = 20, .rng = 5u};
    k.dec = dvs_decoder_create(RATE, DVS_MODE_AUTO, NULL, false, NULL);
    k.at = 20.0;
    k.v = 1.0;
    turn(&k, 1.0, 0, 3.0);
    CHECK(k.st.locked && !strcmp(k.st.profile, first), "%s: %s", first, k.st.profile);
    const struct tc_synth before = k.s;
    up(&k, 5.0);
    k.s = other;
    down(&k, 30.0);
    turn(&k, speed, 0, 3.0);
    CHECK(k.st.locked && !strcmp(k.st.profile, then), "%s after %s at %.2f of the speed: %s, locked %d", then, first, speed, k.st.profile, k.st.locked);
    k.s = before;
    dvs_decoder_destroy(k.dec);
    dvs_decoder_free_all_luts();
    tc_synth_close(&k.s);
    tc_synth_close(&other);
}

int main(int argc, char **argv) {
    static const struct { const char *name; double lead; } records[] = {
        {"serato_2a", 10000}, {"serato_2b", 10000}, {"serato_cd", 0}, {"traktor_a", 10000}, {"traktor_b", 10000}, {"traktor_mk2_a", 10000}, {"traktor_mk2_b", 10000},
        {"traktor_mk2_cd", 0}, {"mixvibes_v2", 10000}, {"pioneer_a", 10000}, {"pioneer_b", 10000}, {"pioneer_cd", 0}, {"virtualdj_cd", 0}, {"algoriddim_a", 10000}, {"algoriddim_b", 10000}};
    const char *only = argc > 1 && argv[1][0] != '-' ? argv[1] : "";
    verbose = argc > 1 && !strcmp(argv[argc - 1], "-v");
    for (unsigned i = 0; i < sizeof records / sizeof *records; i++)
        if (strstr(records[i].name, only)) record(records[i].name, records[i].lead);
    if (!*only || !strcmp(only, "another")) {
        another("traktor_mk2_cd", "serato_2a", 0.84);
        another("traktor_mk2_a", "pioneer_a", 0.92);
        another("traktor_a", "serato_2b", 1.0);
        another("serato_2a", "traktor_a", 1.08);
    }
    printf(failed ? "test_dvs_needle: %d FAILED\n" : "test_dvs_needle: OK\n", failed);
    return failed != 0;
}
