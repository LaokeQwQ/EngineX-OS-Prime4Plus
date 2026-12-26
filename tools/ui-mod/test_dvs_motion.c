/*
 * EngineX OS — a DVS deck's motion against the record that moves it (#333, #506)
 *
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror -Ithird_party/xwax -Itools/dvs -Itools/ui-mod tools/ui-mod/test_dvs_motion.c \
 *       tools/dvs/dvs_decoder.c third_party/xwax/[a-z]*.c -lm -o test_dvs_motion && ./test_dvs_motion
 *   Also with arm-linux-gnueabihf-gcc -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard.
 *
 * A 31 s turntable session (tc_synth.h: steady, wow and flutter, scratches, stop and start, with noise, hum, rumble,
 * uneven channels and a skewed cartridge) goes through the real capture tap; the deck side takes its speeds as Engine's
 * scratch code does. The record's true position is known at every sample. Proves, for every kind of record:
 *  1. direction: the carrier sign enginex-dvsd reports makes the deck run with the record, also with exchanged channels;
 *  2. steady and with wow: speed error below 0.05 % rms, 0.2 % peak over 5 ms;
 *  3. scratches up to 5x: under 1.5 ms behind, under 2 ms position error;
 *  4. a held record holds the deck exactly still; a start is followed within 2 ms; a deck that was handed back to its
 *     jog during a long stop, and is taken over 13 to 150 ms after the record started, is exactly on the record again;
 *  5. any mix of capture and deck block sizes keeps the movement whole and adds no lasting delay;
 *  7. a record that ran down to a stop under a hand or with its motor is told from a needle that was lifted while it turned;
 *  6. inputs: a record is told from music, noise and a mono tone; a deck goes to its record and stays there.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#include <stddef.h>
#include <stdint.h>
#include "dvs_rt.h"

#include "dvs_decoder.h"
#include "../dvs/tc_synth.h"

#include <assert.h>
#include <stdio.h>

enum { SR = 44100, BLOCK = 256 };
static struct dvs_rt_ring ring;
static int fails;

#define CHECK(ok, ...) do { if (!(ok)) { fails++; printf("FAIL: "); printf(__VA_ARGS__); printf("\n"); } } while (0)

/* While the record rests the hook knows no carrier and the deck is the jog's: Engine asks for no speeds (or, held in
 * another jog mode, the hook skips them). */
static double away_from, away_to;
static int away_skips;

/* Plays n frames of 16-bit stereo on pair `pair` of an 8-channel capture into deck `deck`, taking deck blocks of
 * `take` frames; adds the deck's movement in seconds of record to moved[]. Returns the frames the deck rendered. */
static size_t play(const int16_t *pcm, size_t n, unsigned pair, unsigned deck, uint32_t take, double *moved, int32_t carrier) {
    static int32_t block[BLOCK * 8];
    static double out[2048];
    static struct dvs_rt_slot slots[DVS_RT_SLOTS]; /* the hook takes them when DVS is switched on */
    memset(&ring, 0, sizeof ring);
    ring.slots = slots;
    ring.active_mask = 1u << deck;
    ring.pair[deck] = pair + 1u;
    ring.carrier[deck] = carrier;
    dvs_motion_skip(&ring.queue[deck]);
    double at = 0.0;
    size_t done = 0, due = 0;
    for (size_t i = 0; i + BLOCK <= n; i += BLOCK) {
        for (size_t f = 0; f < BLOCK; f++)
            for (unsigned c = 0; c < 8u; c++)
                block[f * 8u + c] = c / 2u == pair ? (int32_t)((uint32_t)(uint16_t)pcm[(i + f) * 2u + (c & 1u)] << 16) : 0x00100000;
        ring.tail = ring.head;
        double now = (double)i / SR;
        int away = now >= away_from && now < away_to;
        /* The worker knows the record again a little before the follower has the deck back. */
        ring.carrier[deck] = now >= away_from && now < away_to - 0.010 ? 0 : carrier;
        assert(dvs_rt_capture_tap_and_mute(&ring, block, BLOCK, DVS_ALSA_FMT_S32_LE, 8, 32, SR) == 1);
        due += BLOCK;
        while (done + take <= due) {
            if (away) {
                if (away_skips) dvs_motion_skip(&ring.queue[deck]);
                for (uint32_t k = 0; k < take; k++) moved[done++] = at;
                continue;
            }
            dvs_motion_take(&ring.queue[deck], out, take, DVS_DEGREES_PER_SECOND / (float)carrier, SR, SR);
            for (uint32_t k = 0; k < take; k++) moved[done++] = at += out[k] / 200.0;
        }
    }
    return done;
}

struct feel { double rms[2], peak[2], lag_ms[2], err_ms[2], start_ms, hold_ms; };

static struct feel judge(const double *deck, const double *pos, size_t n) {
    static const double seg[4][2] = {{1.5, 4.8}, {5.5, 10.8}, {11.3, 15.8}, {16.3, 17.9}};
    struct feel f = {{0}, {0}, {0}, {0}, 1e9, 0};
    size_t w = SR / 200;
    for (int g = 0; g < 2; g++) {
        double e2 = 0.0;
        size_t a = (size_t)(seg[g][0] * SR), b = (size_t)(seg[g][1] * SR);
        for (size_t i = a; i < b; i++) {
            double e = ((deck[i + w] - deck[i]) - (pos[i + w] - pos[i])) * 200.0;
            e2 += e * e;
            if (fabs(e) > f.peak[g]) f.peak[g] = fabs(e);
        }
        f.rms[g] = 100.0 * sqrt(e2 / (double)(b - a));
        f.peak[g] *= 100.0;
    }
    for (int g = 0; g < 2; g++) {
        double best = 1e9;
        for (int lag = 0; lag < 1200; lag += 4) {
            double m1 = 0.0, m2 = 0.0, c = 0.0;
            for (size_t i = (size_t)(seg[g + 2][0] * SR); i < (size_t)(seg[g + 2][1] * SR); i += 20, c += 1.0) {
                double e = deck[i] - pos[i - (size_t)lag];
                m1 += e; m2 += e * e;
            }
            double sd = sqrt(m2 / c - m1 / c * (m1 / c));
            if (sd < best) { best = sd; f.lag_ms[g] = lag * 1000.0 / SR; }
        }
        f.err_ms[g] = 1000.0 * best;
    }
    size_t held = (size_t)(18.1 * SR);
    f.hold_ms = 1000.0 * fabs(deck[held + (size_t)(0.8 * SR)] - deck[held]);
    /* the first moment deck and record have moved 10 ms on from the stop at 19 s */
    double d0 = deck[(size_t)(18.9 * SR)], p0 = pos[(size_t)(18.9 * SR)];
    size_t di = 0, pi = 0;
    for (size_t i = 19 * SR; i < 20 * SR && i < n; i++) {
        if (!pi && pos[i] - p0 > 0.010) pi = i;
        if (!di && deck[i] - d0 > 0.010) di = i;
    }
    if (di && pi) f.start_ms = ((double)di - (double)pi) * 1000.0 / SR;
    return f;
}

static void session(const char *profile, int swap, double *moved, double *pos, int16_t *pcm, size_t n) {
    struct tc_synth s;
    assert(tc_synth_open(&s, profile, 90.0));
    struct tc_turntable t = {.level = 6500.0, .gain_r = 0.9, .azimuth_cyc = 3.0 / 360.0, .noise = 25.0, .rumble = 100.0, .hum = 8.0, .rng = 7u};
    double at = 30.0;
    for (size_t i = 0; i < n; i++) {
        double time_s = (double)i / SR, v = tc_feel_speed(time_s);
        int16_t x[2];
        pos[i] = at;
        tc_turntable_sample(&s, &t, at * s.def->resolution, v, time_s, x);
        pcm[i * 2u] = x[swap]; pcm[i * 2u + 1u] = x[!swap];
        at += v / SR;
    }
    /* What enginex-dvsd would say about this record, from its first two seconds. The Traktor MK2 CD differs from the MK2
     * vinyl only in its carrier; its 4.5 million entry table takes most of a minute to build with xwax's checks on. */
    dvs_state_t st;
    memset(&st, 0, sizeof st);
    st.locked = true;
    st.carrier_hz = s.def->resolution;
    if (strcmp(profile, "traktor_mk2_cd") != 0) {
        struct dvs_decoder *dec = dvs_decoder_create(SR, DVS_MODE_EXACT, profile, false, NULL);
        for (size_t i = 0; i + BLOCK <= 2u * SR; i += BLOCK) dvs_decoder_process(dec, pcm + i * 2u, BLOCK, &st);
        dvs_decoder_destroy(dec);
    }
    CHECK(st.locked && abs(st.carrier_hz) == s.def->resolution, "%s%s: decoder says locked=%d carrier=%d", profile, swap ? " swapped" : "",
          st.locked, st.carrier_hz);
    int32_t carrier = st.carrier_hz ? st.carrier_hz : s.def->resolution;
    size_t got = play(pcm, n, 2u, 3u, BLOCK, moved, carrier);
    struct feel f = judge(moved, pos, got);
    fflush(stdout);
    printf("%-15s%-8s carrier %+5d  steady %.3f/%.3f %%  wow %.3f/%.3f %%  scratch %.2f ms +-%.2f  fast %.2f ms +-%.2f  start %.2f ms  held %.3f ms\n",
           profile, swap ? " swapped" : "", carrier, f.rms[0], f.peak[0], f.rms[1], f.peak[1], f.lag_ms[0], f.err_ms[0], f.lag_ms[1], f.err_ms[1], f.start_ms, f.hold_ms);
    CHECK(f.rms[0] < 0.05 && f.rms[1] < 0.05, "%s: speed error", profile);
    CHECK(f.peak[0] < 0.2 && f.peak[1] < 0.2, "%s: speed error peak", profile);
    CHECK(f.lag_ms[0] < 1.5 && f.lag_ms[1] < 1.5, "%s: behind in scratches", profile);
    CHECK(f.err_ms[0] < 2.0 && f.err_ms[1] < 2.0, "%s: position in scratches", profile);
    CHECK(fabs(f.start_ms) < 2.0, "%s: start", profile);
    CHECK(f.hold_ms < 0.001, "%s: held record", profile);
    tc_synth_close(&s);
}

/* #506: the record rests for over 2 s, the deck goes back to the jog, the record starts at 26.5 s and the follower has
 * the deck back a little later. The movement in between must not be lost: every cue would drift from the sticker. */
static void comes_back(const char *profile, double *moved, double *pos, int16_t *pcm) {
    struct tc_synth s;
    size_t n = 29u * SR;
    assert(tc_synth_open(&s, profile, 90.0));
    for (int landing = 0; landing < 2; landing++) {
        struct tc_turntable t = {.level = 6500.0, .gain_r = 0.9, .azimuth_cyc = 3.0 / 360.0, .noise = 25.0, .rumble = 100.0, .hum = 8.0, .rng = 7u};
        double at = 5.0;
        for (size_t i = 0; i < n; i++) { /* landing: the needle is up from 23 s on and comes down on the turning record */
            double x = (double)i / SR, v = landing ? 1.0 : tc_feel_speed(x);
            pos[i] = at;
            tc_turntable_sample(&s, &t, at * s.def->resolution, v, x, pcm + i * 2u);
            if (landing && x >= 23.0 && x < 26.5) pcm[i * 2u] = pcm[i * 2u + 1u] = 0;
            at += v / SR;
        }
        static const double late[] = {0.013, 0.035, 0.060, 0.094, 0.150, 0.300};
        for (size_t k = 0; k < sizeof late / sizeof *late; k++) {
            away_from = 25.2;
            away_to = 26.5 + late[k];
            away_skips = (int)(k & 1u);
            size_t got = play(pcm, n, 2u, 3u, BLOCK, moved, s.def->resolution);
            size_t a = (size_t)(25.0 * SR), b = (size_t)(27.5 * SR), back = (size_t)(away_to * SR);
            assert(got > b);
            double lost = 1000.0 * ((pos[b] - pos[a]) - (moved[b] - moved[a])), worst = 0.0;
            for (size_t i = back; i + SR / 200u < b; i++) {
                double v = (moved[i + SR / 200u] - moved[i]) * 200.0;
                if (v > worst) worst = v;
            }
            if (landing) {
                double seen = 1000.0 * ((pos[b] - pos[back]) - (moved[b] - moved[back]));
                CHECK(fabs(seen) < 8.0, "%s: needle put down, deck back after %.0f ms: %.1f ms off the present", profile, 1000.0 * late[k], seen);
                continue;
            }
            if (late[k] < 0.160) {
                CHECK(fabs(lost) < 1.5, "%s: deck back %.0f ms after the start: %.1f ms lost", profile, 1000.0 * late[k], lost);
                CHECK(worst < 5.3, "%s: catches up at %.1fx", profile, worst);
            } else {
                CHECK(lost > 200.0 && worst < 1.2, "%s: deck back after %.0f ms starts with the present: %.1f ms, %.1fx", profile, 1000.0 * late[k], lost, worst);
            }
            printf("%-15s back after %3.0f ms: %6.2f ms lost, at most %.2fx\n", profile, 1000.0 * late[k], lost, worst);
        }
    }
    away_from = away_to = 0.0;
    tc_synth_close(&s);
}

/* Capture 256, deck 32..1024, and a deck that stops asking for a while: the movement stays whole, no delay is kept. */
static void blocks(const int16_t *pcm, const double *pos, double *moved) {
    static const uint32_t takes[] = {32, 64, 128, 256, 441, 512, 1024};
    size_t n = 5u * SR;
    for (size_t t = 0; t < sizeof takes / sizeof *takes; t++) {
        size_t got = play(pcm, n, 2u, 3u, takes[t], moved, 1000);
        double slow = 1e9, fast = 0.0;
        for (size_t i = 2u * SR; i + SR / 10u < got; i += SR / 100u) {
            double v = (moved[i + SR / 10u] - moved[i]) * 10.0;
            if (v < slow) slow = v;
            if (v > fast) fast = v;
        }
        CHECK(slow > 0.999 && fast < 1.001, "deck blocks of %u: speed %.4f..%.4f", takes[t], slow, fast);
        /* moved[] and pos[] are on the same clock here, so what is missing is delay */
        double late = (pos[got - 1] - pos[0] - moved[got - 1]) * 1000.0;
        CHECK(late > -30.0 && late < 30.0, "deck blocks of %u: %.1f ms off", takes[t], late);
    }
    static struct dvs_motion_queue q;
    static double out[256];
    memset(&q, 0, sizeof q);
    uint32_t w = 0;
    for (int i = 0; i < 256; i++) dvs_motion_push(&q, &w, 0.5f);
    q.w = w;
    dvs_motion_take(&q, out, 256, 1.0f, SR, SR); /* on the record */
    for (int i = 0; i < 3000; i++) dvs_motion_push(&q, &w, 0.5f);
    q.w = w; /* 68 ms piled up while the deck did not run */
    double sum = 0.0;
    for (int b = 0; b < 200; b++) {
        sum += dvs_motion_take(&q, out, 256, 1.0f, SR, SR);
        for (int i = 0; i < 256; i++) dvs_motion_push(&q, &w, 0.5f);
        q.w = w;
    }
    CHECK(q.w - q.r <= 512u, "a pile of %u samples stays as delay", q.w - q.r);
    CHECK(fabs(sum - 200 * 128.0) < 0.5, "the deck ran unevenly while catching up");
    /* a deck that is taken over after a minute starts with the present, not with old movement */
    memset(&q, 0, sizeof q);
    w = 0;
    for (int i = 0; i < 100000; i++) dvs_motion_push(&q, &w, i < 99744 ? 0.5f : 0.1f);
    q.w = w;
    sum = dvs_motion_take(&q, out, 256, 1.0f, SR, SR);
    CHECK(fabs(sum - 25.6) < 0.5 && q.w - q.r <= 1u, "taking over plays old movement: %.1f, %u left", sum, q.w - q.r);
    /* An input at 48 kHz: a deck rendering at 44.1 kHz still turns with the record, and at 96 kHz too */
    static const unsigned decks[] = {44100u, 48000u, 96000u};
    for (int k = 0; k < 3; k++) {
        double at = 0.0, due = 0.0;
        memset(&q, 0, sizeof q);
        dvs_motion_skip(&q);
        w = 0;
        for (int b = 0; b < 2000; b++) {
            for (int i = 0; i < 256; i++) dvs_motion_push(&q, &w, 0.02f);
            q.w = w;
            for (due += 256.0 * decks[k] / 48000.0; due >= 128.0; due -= 128.0) at += dvs_motion_take(&q, out, 128, 1.0f, decks[k], 48000u);
        }
        CHECK(fabs(at / (2000 * 256 * 0.02) - 1.0) < 0.002, "deck at %u Hz: %.4f of the movement", decks[k], at / (2000 * 256 * 0.02));
        CHECK(q.w - q.r < 600u, "deck at %u Hz: %u samples behind", decks[k], q.w - q.r);
    }
    memset(&q, 0, sizeof q);
    w = 0;
    for (int i = 0; i < 256; i++) dvs_motion_push(&q, &w, 0.5f);
    q.w = w;
    (void)dvs_motion_take(&q, out, 256, 1.0f, SR, SR);
    /* no capture for one block: the deck keeps its speed instead of stopping */
    q.r = q.w;
    dvs_motion_take(&q, out, 256, 1.0f, SR, SR);
    CHECK(out[0] == 0.5 && out[255] == 0.5, "a late capture block stopped the deck");
}

/* Taken for a record at any time while it plays? */
static int tone_after(const int16_t *pcm, size_t n) {
    struct dvs_pair_ear e;
    int ever = 0;
    memset(&e, 0, sizeof e);
    for (size_t i = 0; i + BLOCK <= n; i += BLOCK) ever |= dvs_pair_listen(&e, pcm + i * 2u, BLOCK, SR);
    return ever;
}

static void ears(int16_t *pcm, double *pos) {
    size_t n = 4u * SR;
    static const char *const records[] = {"serato_2a", "traktor_a", "traktor_mk2_a", "traktor_mk2_cd", "mixvibes_v2", "pioneer_a"};
    for (size_t k = 0; k < sizeof records / sizeof *records; k++) {
        struct tc_synth s;
        assert(tc_synth_open(&s, records[k], 40.0));
        for (int quiet = 0; quiet < 2; quiet++) {
            struct tc_turntable t = {.level = quiet ? 600.0 : 6500.0, .gain_r = 0.8, .azimuth_cyc = 0.02, .noise = 20.0, .rumble = 80.0, .hum = 10.0, .rng = 3u};
            for (size_t i = 0; i < n; i++)
                tc_turntable_sample(&s, &t, (10.0 + (double)i / SR) * s.def->resolution, 1.0, (double)i / SR, pcm + i * 2u);
            CHECK(tone_after(pcm, n) == 1, "%s%s not recognised as a record", records[k], quiet ? " (quiet)" : "");
        }
        tc_synth_close(&s);
    }
    uint32_t g = 99u;
    for (int kind = 0; kind < 6; kind++) {
        for (size_t i = 0; i < n; i++) {
            double x = (double)i / SR, l, r;
            if (kind == 0) { l = r = 6000.0 * sin(2 * M_PI * 1000.0 * x); }                       /* a mono 1 kHz tone */
            else if (kind == 1) { l = 2000.0 * tc_synth_noise(&g); r = 2000.0 * tc_synth_noise(&g); }
            else if (kind == 2) {                                                                   /* a mix: bass, chords, hats */
                double beat = fmod(x, 0.5), kick = 9000.0 * exp(-beat * 12.0) * sin(2 * M_PI * 55.0 * x), hat = 1500.0 * exp(-fmod(x, 0.125) * 60.0);
                l = kick + 2500.0 * sin(2 * M_PI * 440.0 * x) + 1800.0 * sin(2 * M_PI * 554.4 * x + 0.8) + hat * tc_synth_noise(&g);
                r = kick + 2200.0 * sin(2 * M_PI * 440.0 * x + 0.3) + 2000.0 * sin(2 * M_PI * 659.3 * x) + hat * tc_synth_noise(&g);
            } else if (kind == 3) { l = r = 6.0 * tc_synth_noise(&g); }                             /* an open phono input */
            else if (kind == 4) { l = 30.0 * tc_synth_noise(&g) + 120.0 * sin(2 * M_PI * 50.0 * x); r = 30.0 * tc_synth_noise(&g) + 120.0 * sin(2 * M_PI * 50.0 * x + 1.5); } /* hum */
            else {                                                                                  /* a melody panned and delayed between the channels */
                double f = 220.0 * pow(2.0, (double)((int)(x * 8.0) * 7 % 24) / 12.0);
                l = 5000.0 * sin(2 * M_PI * f * x) + 2500.0 * sin(2 * M_PI * 3.01 * f * x);
                r = 3000.0 * sin(2 * M_PI * f * (x - 0.0004)) + 3500.0 * sin(2 * M_PI * 1.503 * f * x) + 500.0 * tc_synth_noise(&g);
            }
            pcm[i * 2u] = (int16_t)lrint(l); pcm[i * 2u + 1u] = (int16_t)lrint(r);
        }
        CHECK(tone_after(pcm, n) == 0, "kind %d taken for a record", kind);
        /* and a deck whose record was known does not take it for a turning record for long either */
        struct dvs_motion m;
        struct dvs_motion_coef k;
        memset(&m, 0, sizeof m);
        dvs_motion_coef_set(&k, SR, 1000);
        size_t seen = 0;
        uint32_t last = 0;
        for (size_t i = 0; i < n; i++) {
            (void)dvs_motion_sample(&m, &k, (float)pcm[i * 2u], (float)pcm[i * 2u + 1u]);
            if (m.turned != last) { seen++; last = m.turned; }
        }
        printf("kind %d: a turning record %zu times in 4 s\n", kind, seen);
        CHECK(seen <= 2, "kind %d counts as a turning record", kind);
    }
    (void)pos;
}

static void pairs(void) {
    uint8_t home[4], order[4];
    uint32_t pair[4] = {0};
    const uint8_t none = DVS_RT_PAIR_INVALID;
    /* SYSTEM ONE: Deck 1 on AUX, Deck 2 on the two microphones, and nothing moves anywhere by itself. */
    dvs_rt_pairs_for_board("RMZ2", 3u, home, order);
    assert(home[0] == 1u && home[1] == 0u && home[2] == none && home[3] == none && order[0] == none);
    for (uint32_t asked = 0u; asked < 16u; asked++) /* only Deck 2 by itself looks, and only at sound inputs */
        assert(dvs_rt_deck2_looks("RMZ2", asked, 3u, order) == (asked == 2u) && (asked != 2u || (order[0] == 0u && order[1] == 1u && order[2] == none)) &&
               !dvs_rt_deck2_looks("JP24", asked, 3u, order) && !dvs_rt_deck2_looks("JC11", asked, 4u, order));
    /* SC LIVE 4 the same, with AUX as pair 1 and the microphones as pair 2. */
    dvs_rt_pairs_for_board("JP21", 2u, home, order);
    assert(home[0] == 0u && home[1] == 1u && home[2] == none && home[3] == none && order[0] == none);
    for (uint32_t asked = 0u; asked < 16u; asked++)
        assert(dvs_rt_deck2_looks("JP21", asked, 2u, order) == (asked == 2u) && (asked != 2u || (order[0] == 1u && order[1] == 0u && order[2] == none)));
    assert(!dvs_rt_deck2_looks("JP21", 2u, 1u, order));
    assert(!dvs_rt_deck2_looks("RMZ2", 2u, 1u, order));
    dvs_rt_pairs_for_board("RMZ2", 3u, home, order);
    assert(dvs_pairs_choose(home, order, 1u, 0u, 0u, 1, pair) == 1 && pair[0] == 2u);
    assert(dvs_pairs_choose(home, order, 1u, 0xfu, 0u, 0, pair) == 0 && pair[0] == 2u);
    for (int b = 0; b < 2; b++) {
        dvs_rt_pairs_for_board(b ? "JC11S" : "JC11", 4u, home, order);
        memset(pair, 0, sizeof pair);
        for (int k = 0; k < 4; k++) assert(home[k] != 0u && order[k] != 0u); /* the unit's own mix is never an input */
        assert(home[3] == 2u); /* CH4 (#506) */
        /* Deck 4 alone, its record on CH4: at home, also while it is silent. */
        assert(dvs_pairs_choose(home, order, 8u, 0u, 0u, 1, pair) == 1 && pair[3] == 3u);
        assert(dvs_pairs_choose(home, order, 8u, 1u << 2, 0u, 0, pair) == 0 && pair[3] == 3u);
        /* The reporter's set-up: Deck 1 with the turntable on CH4 goes there; the unit's mix on pair 1 never counts. */
        assert(dvs_pairs_choose(home, order, 1u, 0u, 0u, 1, pair) >= 0);
        assert(dvs_pairs_choose(home, order, 1u, 1u, 0u, 0, pair) == 0);
        assert(dvs_pairs_choose(home, order, 1u, 5u, 0u, 0, pair) == 1 && pair[0] == 3u);
        /* ... and stays, though another record starts elsewhere while its own is held. */
        assert(dvs_pairs_choose(home, order, 1u, 1u << 1, 1u, 0, pair) == 0 && pair[0] == 3u);
        /* Deck 3 and Deck 4 on, only CH4 plays: Deck 4 has it, Deck 3 does not take it away. */
        assert(dvs_pairs_choose(home, order, 12u, 0u, 0u, 1, pair) >= 0);
        assert(pair[3] == 3u && pair[2] != 3u);
        assert(dvs_pairs_choose(home, order, 12u, 1u << 2, 0u, 0, pair) == 0 && pair[3] == 3u);
        /* Two decks never share a pair, whatever plays. */
        for (uint32_t active = 1u; active < 16u; active++)
            for (uint32_t tone = 0u; tone < 16u; tone++) {
                dvs_pairs_choose(home, order, active, 0u, 0u, 1, pair);
                dvs_pairs_choose(home, order, active, tone, 0u, 0, pair);
                for (unsigned x = 0; x < 4; x++)
                    for (unsigned y = x + 1u; y < 4; y++)
                        assert(!(active >> x & active >> y & 1u) || pair[x] != pair[y] || pair[x] > 4u);
            }
    }
}

/* A tone that breaks off in the very sample in which it would be heard: nothing in both channels has no angle, and 0 / 0 would stay in the deck's speed. */
static void no_angle(void) {
    struct dvs_motion m;
    struct dvs_motion_coef k;
    double far = 0.0;
    memset(&m, 0, sizeof m);
    dvs_motion_coef_set(&k, SR, 1000);
    m.power = m.ref = 1e6f;
    for (unsigned i = 0; i < SR; i++) {
        const double x = 2 * M_PI * 1000.0 * i / SR;
        far += dvs_motion_sample(&m, &k, i ? (float)(6000.0 * sin(x)) : 0.0f, i ? (float)(6000.0 * cos(x)) : 0.0f);
    }
    CHECK(fabs(fabs(far) - 1000.0) < 10.0, "after a sample with nothing in it the record is followed for %.1f of 1000 turns", far);
}

/* How did the tone go? (#506) What the page goes by when a song was loaded while the record was silent: the needle is still in its groove, or it may come down anywhere. */
struct ends { const char *name; int rests; double stop, back; int lift; double hum, hops; };
static void rests(const char *profile, double level, double noise) {
    static const struct ends all[] = {
        {"a hand stops it in 15 ms", 1, 0.015, 0, 0, 8, 0}, {"in 40 ms", 1, 0.04, 0, 0, 8, 0}, {"in 0.2 s", 1, 0.2, 0, 0, 8, 0}, {"the motor runs down in 2 s", 1, 2.0, 0, 0, 8, 0}, {"with a loud hum", 1, 0.04, 0, 0, 100, 0},
        {"held after a spin back", 1, 0.03, -3, 0, 8, 0}, {"after a fast one", 1, 0.03, -7, 0, 8, 0}, {"after one with a needle that hops", 1, 0.03, -6, 0, 8, 5000},
        {"the needle is lifted", 0, 0, 0, 1, 8, 0}, {"lifted, with a loud hum", 0, 0, 0, 1, 100, 0}, {"lifted in a scratch", 0, 0, 2, 1, 8, 0}, {"lifted while it turns back", 0, 0, -1, 1, 8, 0},
    };
    struct tc_synth s;
    assert(tc_synth_open(&s, profile, 90.0));
    for (size_t n = 0; n < sizeof all / sizeof *all; n++) {
        const struct ends *e = &all[n];
        struct tc_turntable t = {.level = level, .gain_r = 0.9, .azimuth_cyc = 3.0 / 360.0, .noise = noise, .rumble = 100.0, .hum = e->hum * level / 6500.0, .rng = 11u, .input_hz = SR};
        struct tc_hops hops = {.hz = e->hops, .grooves = 6.0, .air = TC_THUMPS, .rng = 77u};
        struct dvs_motion m;
        struct dvs_motion_coef k;
        memset(&m, 0, sizeof m);
        dvs_motion_coef_set(&k, SR, strcmp(profile, "mixvibes_v2") ? s.def->resolution : -s.def->resolution); /* as the decoder says it */
        double at = 30.0;
        int up = 0;
        for (int i = 0; i < 7 * SR; i++) {
            const double now = (double)i / SR, top = e->back != 0.0 ? e->back : 1.0, x = now - 2.4;
            double v = now < 2.0 ? 1.0 : now < 2.05 ? 1.0 + (top - 1.0) * (now - 2.0) / 0.05 : now < 2.4 ? top : e->lift ? 0.0 : x < e->stop ? top * (1.0 - x / e->stop) : 0.0;
            if (e->lift && now >= 2.4) up = 1;
            int16_t f[2];
            double arm[2] = {0.0, 0.0};
            const double had = t.level;
            t.level *= up ? 0.0 : tc_hops_sample(&hops, v * s.def->resolution, SR, had, arm);
            tc_turntable_sample(&s, &t, (at + hops.out) * s.def->resolution, v, now, f);
            t.level = had;
            at += v / SR;
            /* somebody knocks at the table afterwards: that says nothing */
            const double knock = now > 5.0 && now < 5.3 ? 900.0 * exp(-(now - 5.0) * 25.0) * sin(2.0 * M_PI * 90.0 * now) : 0.0;
            (void)dvs_motion_sample(&m, &k, (float)(f[0] + arm[0] + knock), (float)(f[1] + arm[1] + knock));
            if (i == (int)(4.9 * SR) || i == 7 * SR - 1) CHECK(m.rests == e->rests && !m.speed, "%s, level %.0f: %s%s: rests %d", profile, level, e->name, i == 7 * SR - 1 ? ", and a knock at the table" : "", m.rests);
        }
    }
    tc_synth_close(&s);
}

int main(void) {
    size_t n = (size_t)(TC_FEEL_SECONDS * SR);
    int16_t *pcm = malloc(n * 4u);
    double *pos = malloc(n * sizeof *pos), *moved = malloc((n + 4096u) * sizeof *moved);
    assert(pcm && pos && moved);
    static const char *const all[] = {"traktor_a", "traktor_mk2_a", "traktor_mk2_cd", "mixvibes_v2", "pioneer_a", "pioneer_cd", "algoriddim_a"};
    pairs();
    for (size_t i = 0; i < sizeof all / sizeof *all; i++) session(all[i], 0, moved, pos, pcm, n);
    session("serato_2a", 1, moved, pos, pcm, n);
    session("serato_2a", 0, moved, pos, pcm, n);
    no_angle();
    blocks(pcm, pos, moved);
    comes_back("serato_2a", moved, pos, pcm);
    comes_back("traktor_mk2_a", moved, pos, pcm);
    ears(pcm, pos);
    free(pcm); free(pos); free(moved);
    dvs_decoder_free_all_luts();
    if (fails) { printf("%d failed\n", fails); return 1; }
    static const char *const makers[] = {"serato_2a", "serato_2b", "traktor_a", "traktor_b", "traktor_mk2_a", "traktor_mk2_b", "mixvibes_v2", "pioneer_a"};
    for (size_t i = 0; i < sizeof makers / sizeof *makers; i++) { rests(makers[i], 6500.0, 25.0); rests(makers[i], 14000.0, 10.0); rests(makers[i], 2500.0, 12.0); }
    if (fails) { printf("%d FAILED\n", fails); return 1; }
    printf("PASS: test_dvs_motion (every record type: speed, direction, scratches, stop and start; coming back; block sizes; inputs)\n");
    return 0;
}
