/*
 * EngineX OS — the number a DJ reads for the speed of a record (#537): right, soon, and still.
 *
 * Every kind of record on a modelled turntable with wow, flutter and an off-centre hole. The number must be the true speed,
 * follow a pitch slider that is moved while the record plays and be right soon after it stops, without wandering about for the next turns
 * (#333), and not move while the record is scratched, stopped, held, turned backwards or simply plays on. A record that runs out, or that its motor
 * stops, takes it along down to 0 (#333).
 *
 *   test_dvs_tempo [-v]
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#include "dvs_tempo.h"
#include "tc_synth.h"

#include <stdio.h>

enum { RATE = 44100, BLOCK = 256 };

static int failed, verbose;
#define CHECK(ok, ...) do { if (!(ok)) { failed++; printf("FAIL %s:%d ", __FILE__, __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

struct table {
    struct tc_synth s;
    struct tc_turntable t;
    struct dvs_tempo tempo;
    int carrier;
    double at, time;     /* seconds of the record, seconds */
    double wow, flutter, hole;
    double number, low, high;
    int changes;
};

static int carrier_of(const struct timecode_def *d, int swapped) {
    int back = ((d->flags & TIMECODER_SWITCH_PHASE) != 0) ^ ((d->flags & TIMECODER_SWITCH_PRIMARY) != 0) ^ swapped;
    return back ? -d->resolution : d->resolution;
}

/* From speed a to speed b in `ramp` seconds, then on, for `seconds` in all. `scratch`: Hz and size of a hand's movement on top. */
static void play(struct table *k, double a, double b, double ramp, double seconds, double scratch_hz, double scratch, int swapped) {
    int16_t pcm[BLOCK * 2];
    k->changes = 0;
    k->low = 1e9; k->high = -1e9;
    const double t0 = k->time;
    for (long n = (long)(seconds * RATE); n > 0; n -= BLOCK) {
        for (int i = 0; i < BLOCK; i++, k->time += 1.0 / RATE) {
            double t = k->time - t0, x = ramp > 0.0 && t < ramp ? 0.5 - 0.5 * cos(M_PI * t / ramp) : 1.0, v = a + (b - a) * x;
            v *= 1.0 + k->wow * sin(2.0 * M_PI * k->at / 1.8) + k->hole * sin(2.0 * M_PI * k->at / 1.8 + 1.0)
                 + k->flutter * sin(2.0 * M_PI * 6.3 * k->time) + 0.5 * k->flutter * sin(2.0 * M_PI * 22.0 * k->time);
            if (scratch_hz > 0.0) v = scratch * sin(2.0 * M_PI * scratch_hz * t);
            int16_t f[2];
            tc_turntable_sample(&k->s, &k->t, k->at * k->s.def->resolution, v, k->time, f);
            pcm[i * 2 + swapped] = f[0];
            pcm[i * 2 + !swapped] = f[1];
            k->at += v / RATE;
        }
        double was = k->number;
        k->number = dvs_tempo_feed(&k->tempo, pcm, BLOCK, RATE, k->carrier);
        if (k->number != was) k->changes++;
        if (k->number < k->low) k->low = k->number;
        if (k->number > k->high) k->high = k->number;
    }
}

static int open_table(struct table *k, const char *profile, int swapped) {
    memset(k, 0, sizeof *k);
    if (!tc_synth_open(&k->s, profile, 400.0)) return 0;
    k->t = (struct tc_turntable){.level = 6000, .gain_r = 0.85, .azimuth_cyc = 0.01, .noise = 40, .rumble = 120, .hum = 20, .rng = 11u};
    k->carrier = carrier_of(k->s.def, swapped);
    k->at = 60.0;
    k->wow = 0.0012; k->flutter = 0.0006;
    return 1;
}

#define NEAR(k, v, tol, what) CHECK(fabs((k)->number / (v) - 1.0) <= (tol), "%s, %s: %.5f for %.5f", name, what, (k)->number, (double)(v))

static void a_set(const char *name, int swapped, double hole) {
    struct table k;
    if (!open_table(&k, name, swapped)) { CHECK(0, "no record %s", name); return; }
    k.hole = hole;
    const double settle = hole > 0.0 ? 0.0009 : 0.0005; /* the last digit but one */
    play(&k, 0.0, 0.0, 0.0, 0.4, 0, 0, swapped);
    CHECK(k.number == 0.0, "%s: a number from a record that stands: %.5f", name, k.number);
    play(&k, 0.0, 1.0, 0.7, 0.9, 0, 0, swapped);
    CHECK(k.changes == 0 || k.low == 0.0, "%s: start", name);
    play(&k, 1.0, 1.0, 0.0, 0.6, 0, 0, swapped);
    NEAR(&k, 1.0, 0.01, "0.8 s after the platter has its speed");
    play(&k, 1.0, 1.0, 0.0, 3.0, 0, 0, swapped);
    NEAR(&k, 1.0, settle, "settled");
    play(&k, 1.0, 1.0, 0.0, 5.0, 0, 0, swapped);
    NEAR(&k, 1.0, hole > 0.0 ? 0.0002 : 0.0001, "after five turns, to the last digit"); /* 120.01 at most */
    play(&k, 1.0, 1.0, 0.0, 20.0, 0, 0, swapped);
    CHECK(k.changes <= 1, "%s: %d changes in 20 s of a steady record (%.5f to %.5f)", name, k.changes, k.low, k.high);
    static const double slider[] = {1.02, 1.04, 1.08, 0.96, 1.005, 1.0, 1.35, 0.72};
    double was = 1.0;
    for (unsigned i = 0; i < sizeof slider / sizeof *slider; i++) {
        const double v = slider[i], ramp = i == 6 ? 0.4 : 0.8; /* the last but one: from 33 to 45 rpm */
        play(&k, was, v, ramp, ramp + 0.6, 0, 0, swapped);
        NEAR(&k, v, 0.005 + hole, "0.6 s after the slider was moved");
        play(&k, v, v, 0.0, 3.0, 0, 0, swapped);
        NEAR(&k, v, settle, "3.6 s after");
        if (verbose) printf("%-14s %d %.4f -> %.5f\n", name, swapped, v, k.number);
        was = v;
    }
    play(&k, was, 1.03, 0.5, 4.0, 0, 0, swapped);
    const double held = k.number;
    play(&k, 0, 0, 0, 4.0, 2.5, 2.5, swapped);
    CHECK(k.changes == 0, "%s: %d changes while scratching (%.4f to %.4f)", name, k.changes, k.low, k.high);
    play(&k, 0, 0, 0, 3.0, 0.8, 1.2, swapped);
    CHECK(k.changes == 0, "%s: %d changes while rocking slowly to a cue (%.4f to %.4f)", name, k.changes, k.low, k.high);
    play(&k, 1.03, 1.03, 0.0, 3.5, 0, 0, swapped);
    CHECK(fabs(k.number / held - 1.0) < 0.001 && k.low > held * 0.99 && k.high < held * 1.01, "%s: after scratching %.5f, before %.5f (%.5f to %.5f)", name, k.number, held, k.low, k.high);
    const double again = k.number;
    play(&k, 1.03, 0.0, 0.05, 1.5, 0, 0, swapped);
    CHECK(k.changes <= 1 && k.high - k.low < 0.001, "%s: a hand stops the record: %.5f to %.5f", name, k.low, k.high);
    play(&k, 0.0, 1.03, 0.08, 2.0, 0, 0, swapped);
    CHECK(k.low > again * 0.995 && k.high < again * 1.005, "%s: and lets go: %.5f to %.5f", name, k.low, k.high);
    play(&k, 1.03, 1.03, 0.0, 2.0, 0, 0, swapped);
    const double fwd = k.number;
    play(&k, 1.03, -3.0, 0.2, 0.8, 0, 0, swapped);
    play(&k, -3.0, 1.03, 0.2, 0.2, 0, 0, swapped);
    CHECK(fabs(k.number - fwd) < 0.001, "%s: a spin back changed the number from %.5f to %.5f", name, fwd, k.number);
    play(&k, -1.0, -1.0, 0.0, 2.0, 0, 0, swapped);
    CHECK(k.changes == 0, "%s: backwards", name);
    k.carrier = 0;
    play(&k, 1.0, 1.0, 0.0, 0.1, 0, 0, swapped);
    CHECK(k.number == 0.0, "%s: no record, no number", name);
    tc_synth_close(&k.s);
}

/* The slider is moved: half a second after it stops the number is right, and it stays so. Up to 23 corrections in 4 s, by 0.6 %, before (#333). */
static void a_slider(const char *name, double hole) {
    static const struct { double to, ramp; } moves[] = {{1.03, 0.8}, {1.035, 0.3}, {0.96, 2.0}, {1.0, 0.5}, {1.08, 0.4}};
    struct table k;
    if (!open_table(&k, name, 0)) { CHECK(0, "no record %s", name); return; }
    k.hole = hole;
    play(&k, 1.0, 1.0, 0.0, 9.0, 0, 0, 0);
    double was = 1.0;
    for (unsigned i = 0; i < sizeof moves / sizeof *moves; i++) {
        const double v = moves[i].to;
        play(&k, was, v, moves[i].ramp, moves[i].ramp + 0.5, 0, 0, 0);
        NEAR(&k, v, 0.0015, "half a second after the slider stopped");
        const double soon = k.number;
        play(&k, v, v, 0.0, 6.0, 0, 0, 0);
        CHECK(k.changes <= 3 && k.high - k.low < 0.0018, "%s, hole %.3f: from half a second after the slider went to %.3f the number is corrected %d times (%.5f, then %.5f to %.5f)", name, hole, v, k.changes, soon, k.low, k.high);
        was = v;
    }
    /* The needle is put down elsewhere: the record has another angle now. */
    k.at += 0.7;
    dvs_tempo_gap(&k.tempo);
    play(&k, was, 1.02, 0.5, 4.5, 0, 0, 0);
    NEAR(&k, 1.02, 0.001, "after the needle was put down elsewhere");
    tc_synth_close(&k.s);
}

/* It runs out, or its motor stops it, in `seconds`: the number is behind by no more than a third of a second, and says 0 at the end
 * (below a twenty-fifth of its speed a record is hardly heard). */
static void runs_out(const char *name, double hole, double seconds, double catch) {
    struct table k;
    if (!open_table(&k, name, 0)) { CHECK(0, "no record %s", name); return; }
    k.hole = hole;
    play(&k, 1.0, 1.0, 0.0, 6.0, 0, 0, 0);
    double v = 1.0, last = k.number, off = 0.0, up = 0.0;
    const double step = 0.05;
    for (double t = 0.0; t < seconds && v > catch; t += step) {
        const double next = v - step / seconds > 0.0 ? v - step / seconds : 0.0;
        play(&k, v, next, step, step, 0, 0, 0);
        v = next;
        if (t < 0.5) { last = k.number; continue; }
        const double behind = k.number - v;
        if (-behind > off) off = -behind;
        if (behind - 0.35 / seconds > off) off = behind - 0.35 / seconds;
        if (k.number - last > up) up = k.number - last;
        last = k.number;
    }
    if (verbose) printf("%-14s runs out in %4.1f s: at %.2f the number says %.4f, %.3f off, %.4f up\n", name, seconds, v, k.number, off, up);
    CHECK(off < 0.045 && up < 0.004, "%s runs out in %.1f s: the number is off by %.3f, and went up by %.4f", name, seconds, off, up);
    play(&k, v, 0.0, catch > 0.0 ? 0.06 : 0.0, 0.5, 0, 0, 0);
    CHECK(k.number > 0.0 && k.number < 0.0001, "%s ran out in %.1f s and stands: %.5f", name, seconds, k.number);
    play(&k, 0, 0, 0, 1.5, 0.7, 0.3, 0); /* a hand looks for the cue on it */
    CHECK(k.changes == 0, "%s: %d changes while a hand rocks the record that ran out (%.4f to %.4f)", name, k.changes, k.low, k.high);
    play(&k, 0.0, 1.0, 0.7, 1.6, 0, 0, 0);
    NEAR(&k, 1.0, 0.005, "0.9 s after the platter runs again");
    tc_synth_close(&k.s);
}

int main(int argc, char **argv) {
    static const char *const records[] = {"serato_2a", "serato_2b", "serato_cd", "traktor_a", "traktor_b", "traktor_mk2_a", "traktor_mk2_b", "traktor_mk2_cd", "pioneer_a", "pioneer_b", "pioneer_cd"};
    verbose = argc > 1 && !strcmp(argv[1], "-v");
    for (unsigned i = 0; i < sizeof records / sizeof *records; i++) a_set(records[i], 0, 0.0);
    a_set("serato_2a", 1, 0.0);
    a_set("traktor_a", 1, 0.0);
    a_set("serato_2a", 0, 0.005); /* the hole 0.6 mm off the centre */
    a_set("traktor_mk2_b", 0, 0.005);
    static const double holes[] = {0.0, 0.002, 0.005};
    for (unsigned i = 0; i < 3; i++) for (unsigned r = 0; r < 3; r++) a_slider((const char *const[]){"traktor_a", "serato_2a", "traktor_mk2_a"}[r], holes[i]);
    static const double outs[] = {25.0, 12.0, 5.0, 2.0, 1.0};
    for (unsigned i = 0; i < sizeof outs / sizeof *outs; i++) for (unsigned r = 0; r < 3; r++) runs_out((const char *const[]){"traktor_a", "serato_2a", "traktor_mk2_a"}[r], holes[r], outs[i], 0.0);
    runs_out("traktor_a", 0.002, 8.0, 0.4); /* and a hand catches it on its way */
    printf(failed ? "test_dvs_tempo: %d FAILED\n" : "test_dvs_tempo: OK\n", failed);
    return failed != 0;
}
