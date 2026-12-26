/*
 * EngineX OS — a record spun back by hand (#333, "Incorrect position correction after a fast backspin").
 *
 * Two to ten turns back at up to fifteen times the speed, let go, and on: the needle never leaves the groove, so there is no needle drop
 * and the track does not jump. The deck goes back by as much as the record did, although a Traktor record (2000 and 2500 Hz) is out of
 * hearing for a moment at such speeds: the pickup falls off, and a sound input at 44.1 kHz ends at 20 kHz (tc_input_level). Also when the
 * hand catches the record in the middle of it, pushes it twice, or with a dull, a quiet or a noisy pickup. And a needle that is lifted out of the
 * spin is still a needle that was put down.
 *
 * A real needle does not stay in its groove (tc_hops, from a film of a PRIME 4+): from three or four times the speed on it hops, reads noise and lands some grooves
 * further out. The track goes back by as much as the hand turned the record, and on from there, whatever groove that is.
 *
 * The deck here is what the hook makes of the same sound (dvs_motion.h), and it jumps where the interface would send it.
 *
 *   test_dvs_spin [record] [-v]
 *   test_dvs_spin record -f N       N hopping needles, each with a throw and an arm of its own; -n N: the Nth alone
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#define _POSIX_C_SOURCE 200809L
#include "dvs_decoder.h"
#include "../ui-mod/dvs_motion.h"
#include "tc_synth.h"

#include <stdio.h>

enum { BLOCK = 256 };
static int failed, verbose;
#define CHECK(ok, ...) do { if (!(ok)) { failed++; printf("FAIL %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

struct table {
    struct tc_synth s;
    struct tc_turntable t;
    struct dvs_decoder *dec;
    dvs_state_t st;
    struct dvs_motion m;
    struct dvs_motion_coef k;
    double rate, dull;               /* the input's sampling rate; an old pickup falls off from here on */
    double at, time, v;
    double deck, jumped, on;         /* where the deck is, how far it jumped in all, and its longest way forwards while the record ran back */
    struct tc_hops hops;
    double slow, slowest, wild;      /* s in a row that the deck lagged far behind a spin, at most; and its greatest speed */
    uint32_t drops;
    int16_t pcm[BLOCK * 2];
    int fill;
};

static void sample(struct table *k, int up) {
    int16_t f[2];
    if (up) {
        for (int c = 0; c < 2; c++) f[c] = (int16_t)lrint(4.0 * tc_synth_noise(&k->t.rng));
    } else {
        const double level = k->t.level, hz = fabs(k->v) * k->s.def->resolution;
        if (k->dull > 0.0) k->t.level /= sqrt(1.0 + pow(hz / k->dull, 4.0));
        double arm[2] = {0.0, 0.0};
        k->t.level *= tc_hops_sample(&k->hops, k->v * k->s.def->resolution, k->rate, level, arm);
        tc_turntable_sample(&k->s, &k->t, (k->at + k->hops.out) * k->s.def->resolution, k->v, k->time, f);
        for (int c = 0; c < 2; c++) f[c] = (int16_t)fmax(-32768.0, fmin(32767.0, f[c] + arm[c]));
        k->t.level = level;
        k->at += k->v / k->rate;
        if (k->at < 0.0) k->at = 0.0;
    }
    memcpy(k->pcm + k->fill * 2, f, sizeof f);
    k->time += 1.0 / k->rate;
    if (++k->fill < BLOCK) return;
    k->fill = 0;
    double way = 0.0;
    if (k->k.carrier) for (int i = 0; i < BLOCK; i++) way += (double)dvs_motion_sample(&k->m, &k->k, k->pcm[i * 2], k->pcm[i * 2 + 1]) / k->k.carrier;
    k->deck += way;
    if (k->v < -1.5 && way > 0.0) k->on += way;
    const double speed = way * k->rate / BLOCK;
    k->slow = fabs(k->v) > 2.0 && speed / k->v < 0.4 ? k->slow + BLOCK / k->rate : 0.0;
    if (k->slow > k->slowest) k->slowest = k->slow;
    if (fabs(speed) > k->wild) k->wild = fabs(speed);
    dvs_decoder_process(k->dec, k->pcm, BLOCK, &k->st);
    if (k->st.carrier_hz && k->st.carrier_hz != k->k.carrier) {
        dvs_motion_coef_set(&k->k, (unsigned)k->rate, k->st.carrier_hz);
        dvs_motion_stand(&k->m);
    }
    if (k->st.needle_seq == k->drops) return;
    k->drops = k->st.needle_seq;
    const double goal = k->st.needle_skip_ms != 0.0 ? k->deck + k->st.needle_skip_ms / 1000.0 : k->st.position_ms / 1000.0;
    k->jumped += goal - k->deck;
    k->deck = goal;
}

static void turn(struct table *k, double to, double ramp, double seconds) {
    const double from = k->v;
    for (long i = 0; i < (long)(seconds * k->rate); i++) {
        k->v = from + (to - from) * (ramp > 0.0 && i < ramp * k->rate ? 0.5 - 0.5 * cos(M_PI * (double)i / (ramp * k->rate)) : 1.0);
        sample(k, 0);
    }
}
/* Slows down evenly on its slipmat from a throw that would last for so many turns, until it is this fast. */
static void slide(struct table *k, double turns, double until) {
    const double fall = k->v * k->v / (2.0 * turns * 1.8) / k->rate;
    while (k->v < until) {
        k->v += fall;
        if (k->v > until) k->v = until;
        sample(k, 0);
    }
}

static int start(struct table *k, const char *name, double rate) {
    memset(k, 0, sizeof *k);
    if (!tc_synth_open(&k->s, name, 200.0)) { CHECK(0, "no record %s", name); return 0; }
    k->rate = rate;
    k->t = (struct tc_turntable){.level = 6000, .gain_r = 0.85, .azimuth_cyc = 0.01, .noise = 40, .rumble = 120, .hum = 20, .rng = 5u, .input_hz = rate};
    k->dec = dvs_decoder_create((unsigned)rate, DVS_MODE_AUTO, NULL, false, NULL);
    k->at = 60.0;
    k->v = 1.0;
    turn(k, 1.0, 0, 2.5);
    CHECK(k->st.locked && !strcmp(k->st.profile, name), "%s: %s", name, k->st.profile);
    return 1;
}
static void stop(struct table *k) { dvs_decoder_destroy(k->dec); tc_synth_close(&k->s); }

enum { LET_GO, CAUGHT, TWICE, DULL, QUIET, NOISY, FORWARDS, KINDS };
static const char *const kinds[] = {"let go", "caught by the hand", "pushed twice", "with a dull pickup", "with a quiet pickup", "with a worn record", "forwards"};

static void spin(const char *name, double top, double turns, int kind, double rate, double off) {
    struct table k;
    if (!start(&k, name, rate)) return;
    if (kind == DULL) k.dull = 11000.0;
    if (kind == QUIET) { k.t.level = 1500.0; k.t.noise = 20.0; }
    if (kind == NOISY) k.t.noise = 100.0;
    turn(&k, 1.0, 0, 0.5);
    k.jumped = k.on = 0.0;
    const double apart = k.deck - k.at, from = k.at;
    const uint32_t drops = k.drops;
    if (kind == FORWARDS) {
        turn(&k, top, 0.12, 0.12);
        const double fall = top * top / (2.0 * turns * 1.8) / rate;
        while (k.v > 1.0) {
            k.v = k.v - fall > 1.0 ? k.v - fall : 1.0;
            sample(&k, 0);
        }
    } else {
        turn(&k, -top, 0.12, 0.12);
        if (kind == CAUGHT) {
            slide(&k, turns, -0.6 * top);
            turn(&k, 0.0, 0.06, 0.45);
            turn(&k, 1.0, 0.1, 0.1);
        } else if (kind == TWICE) {
            slide(&k, turns, -0.7 * top);
            turn(&k, -top, 0.08, 0.08);
        }
        slide(&k, turns, 1.0);
    }
    const double went = k.at - from, short_by = (k.deck - k.jumped - k.at) - apart;
    turn(&k, 1.0, 0, 1.2);
    if (verbose) printf("%-15s %2.0f times the speed, %2.0f turns, %s: the record went %+6.2f s, the deck %+.3f s off it\n", name, top, turns, kinds[kind], went, short_by);
    CHECK(k.drops == drops && k.jumped == 0.0, "%s spun at up to %.0f times the speed for %.0f turns, %s: %u needle drops, and the track jumped %+.2f s", name, top, turns, kinds[kind], k.drops - drops, k.jumped);
    CHECK(fabs(short_by) < off, "%s spun at up to %.0f times the speed for %.0f turns, %s: the record went %.2f s, the deck is %+.2f s off it", name, top, turns, kinds[kind], went, short_by);
    CHECK(k.on < 0.02, "%s spun back at up to %.0f times the speed for %.0f turns, %s: the deck ran forwards for %.2f s", name, top, turns, kinds[kind], k.on);
    CHECK(k.st.locked && fabs(k.st.position_ms / 1000.0 - k.at) < 0.05 && !strcmp(k.st.profile, name), "%s: and it reads %s at %.2f s, should be %.2f", name, k.st.profile, k.st.position_ms / 1000.0, k.at);
    /* It is over: the next needle that is put down counts at once. */
    for (long i = 0; i < (long)(0.6 * rate); i++) sample(&k, 1);
    k.at = 20.0;
    turn(&k, 1.0, 0, 0.6);
    CHECK(k.drops == drops + 1 && k.st.needle_skip_ms == 0.0 && fabs(k.st.needle_ms / 1000.0 - 20.2) < 0.25, "%s after a spin, %s: needle put down at 20 s: %u drops, %.2f s", name, kinds[kind], k.drops - drops, k.st.needle_ms / 1000.0);
    stop(&k);
}

/* As in the film: a hand throws the record back, 35 times the speed in a second; above `grip` Hz the needle hops; and the record slows down on its slipmat. */
static double most_off = 0.5, most_slow = 0.02; /* s that the deck may be off the hand, and lag behind it */
static void hopping(const char *name, double top, double turns, enum tc_air air, double grip, double grooves, int caught, uint32_t seed) {
    static const char *const airs[] = {"the arm thumps", "hiss", "nothing is heard"};
    struct table k;
    if (!start(&k, name, 44100.0)) return;
    turn(&k, 1.0, 0, 0.5);
    k.jumped = k.on = k.slowest = k.wild = 0.0;
    k.hops = (struct tc_hops){.hz = grip, .air = air, .grooves = grooves, .rng = seed};
    const double apart = k.deck - k.at, from = k.at, throw_s = (1.0 + top) / 35.0;
    const uint32_t drops = k.drops;
    turn(&k, -top, throw_s, throw_s);
    if (caught) {
        slide(&k, turns, -0.8 * top);
        turn(&k, 0.0, 0.05, 0.35);
        turn(&k, 1.0, 0.1, 0.1);
    }
    slide(&k, turns, 1.0);
    const double went = k.at - from;
    turn(&k, 1.0, 0, 1.2);
    const double off = (k.deck - k.jumped - k.at) - apart;
    char what[160];
    snprintf(what, sizeof what, "%s back %.1f turns at up to %.1f times the speed%s, the needle hops from %.0f Hz on, %s, and lands %.0f grooves further out", name, -went / 1.8, top, caught ? ", caught" : "", grip,
             airs[air], -k.hops.out / 1.8);
    if (verbose) printf("%s: the deck %+.3f s off, %u needle drops, jumped %+.2f s, lagged for %.0f ms, at up to %.1f times the speed\n", what, off, k.drops - drops, k.jumped, k.slowest * 1000.0, k.wild);
    CHECK(k.drops == drops && k.jumped == 0.0, "%s: %u needle drops, and the track jumped %+.2f s", what, k.drops - drops, k.jumped);
    CHECK(fabs(off) < most_off, "%s: the deck is %+.2f s off what the hand did", what, off);
    CHECK(k.on < 0.02, "%s: the deck ran forwards for %.2f s", what, k.on);
    CHECK(k.slowest < most_slow, "%s: the deck lagged far behind for %.0f ms", what, k.slowest * 1000.0);
    CHECK(k.wild < 1.7 * top, "%s: the deck went at up to %.1f times the speed", what, k.wild);
    CHECK(k.st.locked && fabs(k.st.position_ms / 1000.0 - k.at - k.hops.out) < 0.05 && !strcmp(k.st.profile, name), "%s: and it reads %s at %.2f s, should be %.2f", what, k.st.profile, k.st.position_ms / 1000.0, k.at + k.hops.out);
    /* It is over: a needle that hops while the record plays takes the track along, and one that is put down counts at once. */
    k.hops.out -= 1.8;
    turn(&k, 1.0, 0, 0.6);
    CHECK(k.drops == drops + 1 && fabs(k.st.needle_skip_ms / 1000.0 + 1.8) < 0.05, "%s; a groove skipped after that: %u needle drops, by %.2f s", what, k.drops - drops, k.st.needle_skip_ms / 1000.0);
    for (long i = 0; i < (long)(0.6 * k.rate); i++) sample(&k, 1);
    k.at = 20.0;
    k.hops.out = 0.0;
    turn(&k, 1.0, 0, 0.6);
    CHECK(k.drops == drops + 2 && k.st.needle_skip_ms == 0.0 && fabs(k.st.needle_ms / 1000.0 - 20.2) < 0.25, "%s; needle put down at 20 s: %u drops, %.2f s", what, k.drops - drops, k.st.needle_ms / 1000.0);
    stop(&k);
}

/* Spun back, and the needle lifted out of the spin; put down somewhere else. */
static void lifted(const char *name, double top) {
    struct table k;
    if (!start(&k, name, 44100.0)) return;
    turn(&k, -top, 0.12, 0.2);
    for (long i = 0; i < (long)(1.4 * k.rate); i++) sample(&k, 1);
    k.at = 100.0;
    k.v = 1.0;
    turn(&k, 1.0, 0, 0.6);
    CHECK(k.drops == 1 && k.st.needle_skip_ms == 0.0 && fabs(k.st.needle_ms / 1000.0 - 100.2) < 0.25, "%s: lifted out of a spin of %.0f times the speed, put down at 100 s: %u drops, %.2f s, skipped %.2f",
          name, top, k.drops, k.st.needle_ms / 1000.0, k.st.needle_skip_ms / 1000.0);
    stop(&k);
}

int main(int argc, char **argv) {
    static const char *const records[] = {"serato_2a", "traktor_a", "traktor_b", "traktor_mk2_a", "mixvibes_v2", "pioneer_b"}; /* one of every tone, and the reporter's both sides */
    static const double tops[] = {2, 6, 10, 12, 15}, turns[] = {2, 5, 10};
    const char *only = argc > 1 && argv[1][0] != '-' ? argv[1] : "";
    verbose = argc > 1 && !strcmp(argv[argc - 1], "-v");
    if (argc == 4 && (!strcmp(argv[2], "-f") || !strcmp(argv[2], "-n"))) {
        verbose = argv[2][1] == 'n';
        most_off = 1.5; /* where the needle hardly ever finds a groove, or the tone is above 20 kHz, nobody can know better */
        most_slow = 0.15;
        for (uint32_t n = verbose ? (uint32_t)atoi(argv[3]) : 1u; n <= (uint32_t)atoi(argv[3]); n++) {
            struct tc_hops d = {.rng = n * 2654435761u | 1u};
            for (int i = 0; i < 4; i++) tc_hops_draw(&d, 0.0, 1.0);
            const double top = tc_hops_draw(&d, 3.0, strstr(argv[1], "mk2") ? 9.5 : 12.0) /* no input hears more than 24 kHz */, turns = tc_hops_draw(&d, 0.5, 5.0), grip = tc_hops_draw(&d, 5500.0, 11000.0), grooves = tc_hops_draw(&d, 0.0, 30.0 / turns);
            const int before = failed;
            hopping(argv[1], top, turns, (enum tc_air)(n % TC_AIRS), grip, grooves, n % 4u == 0u, d.rng);
            if (failed != before) printf("number %u\n", n);
        }
        printf("test_dvs_spin: %d FAILED in %s\n", failed, argv[3]);
        return failed != 0;
    }
    for (unsigned r = 0; r < sizeof records / sizeof *records; r++) {
        const char *name = records[r];
        if (!strstr(name, only)) continue;
        struct tc_synth s;
        if (!tc_synth_open(&s, name, 1.0)) { CHECK(0, "no record %s", name); continue; }
        const double hz = s.def->resolution;
        tc_synth_close(&s);
        for (unsigned i = 0; i < sizeof tops / sizeof *tops; i++) {
            /* What can be heard is followed exactly. Beyond that it is a good guess: a tenth of a turn on the records of 2000 Hz. */
            const double off = tops[i] * hz < 16000.0 ? 0.02 : hz <= 2000.0 ? 0.2 : tops[i] < 11.0 ? 0.25 : 1.2;
            for (unsigned n = 0; n < sizeof turns / sizeof *turns; n++) spin(name, tops[i], turns[n], LET_GO, 44100.0, off);
            if (tops[i] != 10.0 && tops[i] != 15.0) continue;
            for (int kind = CAUGHT; kind < KINDS; kind++) spin(name, tops[i], 4, kind, 44100.0, off > 0.02 ? 2.5 * off : off);
            spin(name, tops[i], 4, LET_GO, 48000.0, off);
            lifted(name, tops[i]);
        }
        lifted(name, 4.0); /* where a needle that hops would have been back long ago */
        most_slow = strcmp(name, "traktor_a") ? 0.08 : 0.02; /* the record of the film */
        for (uint32_t seed = 1; seed <= 4; seed++) {
            for (enum tc_air air = TC_THUMPS; air < TC_AIRS; air++) {
                hopping(name, 7.4, 1.9, air, 8000.0, 20.0, 0, seed * 7919u);        /* the first spin of the film, */
                hopping(name, 5.7, 1.2, air, 8000.0, 13.0, 0, seed * 104729u);      /* and the last */
                if (seed <= 2) hopping(name, 10.0, 3.0, air, 7000.0, 25.0, 0, seed * 1299709u);
                if (seed <= 2) hopping(name, 7.0, 3.0, air, 8000.0, 10.0, 1, seed * 15485863u);
            }
        }
        dvs_decoder_free_all_luts();
    }
    printf(failed ? "test_dvs_spin: %d FAILED\n" : "test_dvs_spin: OK\n", failed);
    return failed != 0;
}
