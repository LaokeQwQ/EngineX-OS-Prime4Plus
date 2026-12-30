/*
 * EngineX OS — a timecode record is recognised however the session starts (#333).
 *
 * Every record of every maker is played through a modelled turntable (level follows the speed, channel gain and azimuth
 * errors, surface noise, rumble, hum) after each kind of start a DJ makes: DVS switched on while the record runs, the
 * needle put down by hand, the platter started with the needle on the record, a cable plugged in, music or hum first,
 * scratching first. Soon after the record runs at its normal speed the decoder must name the right record, run at 1.00
 * and know the position, and never say anything else again. The same after a change of record, without touching the settings.
 *
 *   test_dvs_start [record] [start]     a part of either name, for a closer look; -v prints every case
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#define _POSIX_C_SOURCE 200809L

#include "dvs_decoder.h"
#include "tc_synth.h"

#include <stdio.h>

enum { BLOCK = 225 };

struct start {
    const char *name;
    double before;  /* seconds until the record plays at its normal speed */
    int swapped;    /* left and right cable exchanged */
    double level;   /* peak at playing speed */
};

static const struct start starts[] = {
    {"running",            0.0, 0, 6000},  /* DVS switched on while the record plays */
    {"running, swapped",   0.0, 1, 6000},
    {"running, quiet",     0.0, 0, 700},
    {"platter starts",     0.7, 0, 6000},  /* direct drive, needle on the record */
    {"platter starts slowly", 3.0, 0, 6000},  /* belt drive */
    {"needle by hand",     0.6, 0, 6000},  /* knocks and scraping, then the groove */
    {"cable plugged in",   1.0, 0, 6000},
    {"hum first",          1.5, 0, 6000},
    {"music first",        2.0, 0, 6000},
    {"scratching first",   2.5, 0, 6000},
    {"scratching first, swapped", 2.5, 1, 6000},
};
enum { STARTS = sizeof starts / sizeof *starts };

static double noise01(uint32_t *g) { /* -1..1 */
    *g ^= *g << 13; *g ^= *g >> 17; *g ^= *g << 5;
    return (double)(*g & 0xffffffu) / 8388608.0 - 1.0;
}

/* The record's speed at second t of a start. */
static double speed_at(int s, double t) {
    const struct start *st = &starts[s];
    if (t >= st->before) return 1.0;
    if (!strncmp(st->name, "platter", 7)) return t / st->before;
    if (!strncmp(st->name, "scratch", 7)) return 2.0 * sin(2.0 * M_PI * 1.6 * t);
    return 0.0;
}

/* What the input carries before the record does. */
static double other_at(int s, double t, uint32_t *g) {
    const struct start *st = &starts[s];
    if (t >= st->before) return 0.0;
    if (!strncmp(st->name, "needle", 6)) { /* a few knocks that ring off, over scraping */
        double knock = fmod(t, 0.17);
        return 9000.0 * exp(-knock * 35.0) * sin(2.0 * M_PI * 90.0 * knock) + 1500.0 * noise01(g);
    }
    if (!strncmp(st->name, "cable", 5)) return (fmod(t, 0.23) < 0.05 ? 20000.0 : 0.0) + 2500.0 * noise01(g);
    if (!strncmp(st->name, "hum", 3)) return 2500.0 * sin(2.0 * M_PI * 50.0 * t) + 900.0 * sin(2.0 * M_PI * 150.0 * t) + 60.0 * noise01(g);
    if (!strncmp(st->name, "music", 5)) {
        double beat = fmod(t, 0.47);
        return 7000.0 * exp(-beat * 18.0) * sin(2.0 * M_PI * (55.0 + 90.0 * exp(-beat * 30.0)) * beat) + 1800.0 * sin(2.0 * M_PI * 440.0 * t)
               + 1400.0 * sin(2.0 * M_PI * 1318.5 * t) + 1100.0 * noise01(g) * (fmod(t, 0.235) < 0.03);
    }
    return 0.0;
}

struct outcome {
    double lock_s;    /* from the moment the record runs at its normal speed to a lock that never says anything wrong again */
    double err_ms;    /* largest position error from then on */
    double pitch_err;
    double away;      /* part of that time without a position: noise costs a few bits now and then */
    char profile[32];
    int swapped;
};

static struct outcome play(struct dvs_decoder *dec, const struct tc_synth *tc, double from_s, int s, unsigned rate) {
    const struct start *st = &starts[s];
    struct tc_turntable tt = {.level = st->level, .gain_r = 0.8, .azimuth_cyc = 0.02, .noise = st->level * 0.012, .rumble = st->level * 0.02,
                              .hum = st->level * 0.01, .rng = 0x1234567u};
    struct outcome o = {.lock_s = -1.0};
    uint32_t g = 0x7654321u;
    const double run = 5.0; /* seconds at the normal speed */
    double cyc = from_s * tc->def->resolution, t = 0.0;
    dvs_state_t state = {0};
    int16_t pcm[BLOCK * 2];
    unsigned since = 0, away = 0;
    for (size_t n = 0, end = (size_t)((st->before + run) * rate) / BLOCK; n < end; n++) {
        for (int i = 0; i < BLOCK; i++, t += 1.0 / rate) {
            double v = speed_at(s, t);
            int16_t x[2];
            tc_turntable_sample(tc, &tt, cyc, v, t, x);
            double other = other_at(s, t, &g);
            for (int c = 0; c < 2; c++) {
                double y = (double)x[c] + other * (c ? 0.9 : 1.0);
                pcm[i * 2 + (st->swapped ? !c : c)] = (int16_t)lrint(y > 32767.0 ? 32767.0 : y < -32768.0 ? -32768.0 : y);
            }
            cyc += v * tc->def->resolution / rate;
        }
        dvs_decoder_process(dec, pcm, BLOCK, &state);
        if (t < st->before) continue;
        double truth = cyc / tc->def->resolution * 1000.0;
        int right = !strcmp(state.profile, tc->def->name) && state.swapped_lr == (st->swapped != 0) && fabs(state.pitch - 1.0) < 0.02 &&
                    (!state.locked || fabs(state.position_ms - truth) < 25.0);
        if (!right || (o.lock_s < 0.0 && !state.locked)) {
            o = (struct outcome){.lock_s = -1.0};
            since = away = 0;
            continue;
        }
        if (o.lock_s < 0.0) o.lock_s = t - st->before;
        since++;
        if (!state.locked) away++;
        else if (fabs(state.position_ms - truth) > o.err_ms) o.err_ms = fabs(state.position_ms - truth);
        if (fabs(state.pitch - 1.0) > o.pitch_err) o.pitch_err = fabs(state.pitch - 1.0);
    }
    o.away = since ? (double)away / since : 1.0;
    snprintf(o.profile, sizeof o.profile, "%s", state.profile);
    o.swapped = state.swapped_lr;
    return o;
}

static int checks, failed, verbose;
static double slowest;

static void judge(const struct outcome *o, const struct tc_synth *tc, const char *what, dvs_mode_t mode, unsigned rate, double limit) {
    /* A table of up to 60 MB is built meanwhile, which costs no time here: the audio waits. */
    int ok = o->lock_s >= 0.0 && o->lock_s <= limit && o->away < 0.05;
    checks++;
    failed += !ok;
    if (o->lock_s > slowest) slowest = o->lock_s;
    if (!ok || verbose)
        printf("%s %-14s %-34s mode %-8s %u Hz: lock after %.2f s, ends as %s%s, position within %.1f ms (%.1f %% of the time none), pitch within %.4f\n",
               ok ? "ok  " : "FAIL", tc->def->name, what, dvs_mode_to_string(mode), rate, o->lock_s, o->profile[0] ? o->profile : "nothing",
               o->swapped ? " (swapped)" : "", o->err_ms, o->away * 100.0, o->pitch_err);
}

static dvs_mode_t brand_of(const char *name) {
    return !strncmp(name, "serato", 6) ? DVS_MODE_SERATO : !strncmp(name, "traktor", 7) ? DVS_MODE_TRAKTOR :
           !strncmp(name, "pioneer", 7) ? DVS_MODE_PIONEER : DVS_MODE_AUTO;
}

/* One record, the needle up for a second, then the other one, or the other side: nobody touches the settings. */
static void change(const char *a, const char *b, unsigned rate) {
    struct tc_synth one, two;
    if (!tc_synth_open(&one, a, 60.0) || !tc_synth_open(&two, b, 60.0)) { failed++; return; }
    dvs_mode_t mode = brand_of(a) == brand_of(b) ? brand_of(a) : DVS_MODE_AUTO;
    struct dvs_decoder *dec = dvs_decoder_create(rate, mode, NULL, false, NULL);
    int16_t quiet[BLOCK * 2] = {0};
    char what[64];
    struct outcome o = play(dec, &one, 20.0, 0, rate);
    judge(&o, &one, "before the change", mode, rate, 0.6);
    for (unsigned n = 0; n < rate / BLOCK; n++) dvs_decoder_process(dec, quiet, BLOCK, NULL);
    o = play(dec, &two, 41.0, 5, rate); /* the needle put down by hand */
    snprintf(what, sizeof what, "after %s", a);
    judge(&o, &two, what, mode, rate, 0.6);
    dvs_decoder_destroy(dec);
    tc_synth_close(&one);
    tc_synth_close(&two);
    dvs_decoder_free_all_luts();
}

/* The two sides of a Serato record mirror each other when the cable is swapped. The running platter tells them apart
 * within three seconds, and the next record on the same cable is right from the start. */
static void mirrored(unsigned rate) {
    static const struct { const char *side; double from_s; } on[] = {{"serato_2a", 300.0}, {"serato_2b", 540.0}, {"serato_2a", 180.0}, {"serato_2b", 30.0}};
    struct dvs_decoder *dec = dvs_decoder_create(rate, DVS_MODE_SERATO, NULL, false, NULL);
    int16_t quiet[BLOCK * 2] = {0};
    for (size_t i = 0; i < sizeof on / sizeof *on; i++) {
        struct tc_synth tc;
        char what[64];
        if (!tc_synth_open(&tc, on[i].side, on[i].from_s + 30.0)) { failed++; return; }
        struct outcome o = play(dec, &tc, on[i].from_s, 1, rate);
        snprintf(what, sizeof what, "swapped, from %.0f s, record %zu", on[i].from_s, i + 1u);
        judge(&o, &tc, what, DVS_MODE_SERATO, rate, i ? 0.6 : 2.6);
        for (unsigned n = 0; n < rate / BLOCK; n++) dvs_decoder_process(dec, quiet, BLOCK, NULL);
        tc_synth_close(&tc);
    }
    dvs_decoder_destroy(dec);
    dvs_decoder_free_all_luts();
}

/* The input pair can change while its old control record spins back. The
 * newly selected record must be listened to immediately, as on a fresh deck. */
static void reset_packet(struct tc_synth *s, unsigned rate, double *cyc, double speed, int16_t pcm[BLOCK * 2]) {
    for (int i = 0; i < BLOCK; i++) {
        double l, r;
        *cyc += speed * s->def->resolution / rate;
        tc_synth_sample(s, *cyc, &l, &r);
        pcm[2 * i] = (int16_t)lrint(14000.0 * l);
        pcm[2 * i + 1] = (int16_t)lrint(14000.0 * r);
    }
}

static void reset_after_spin(unsigned rate) {
    struct tc_synth old, next;
    if (!tc_synth_open(&old, "serato_2a", 60.0)) { failed++; return; }
    if (!tc_synth_open(&next, "pioneer_a", 60.0)) { tc_synth_close(&old); failed++; return; }
    struct dvs_decoder *dec = dvs_decoder_create(rate, DVS_MODE_AUTO, NULL, false, NULL);
    struct dvs_decoder *fresh = dvs_decoder_create(rate, DVS_MODE_AUTO, NULL, false, NULL);
    int16_t pcm[BLOCK * 2];
    dvs_state_t st = {0}, control = {0};
    double cyc = 25.0 * old.def->resolution;
    int first = -1, fresh_first = -1;
    checks++;
    if (!dec || !fresh) { failed++; goto done; }
    for (unsigned b = 0; b < 3u * rate / BLOCK; b++) {
        reset_packet(&old, rate, &cyc, 1.0, pcm);
        dvs_decoder_process(dec, pcm, BLOCK, &st);
    }
    if (!st.locked || strcmp(st.profile, old.def->name)) { failed++; printf("FAIL reset: initial record not recognised\n"); goto done; }
    for (unsigned b = 0; b < rate / 5u / BLOCK; b++) {
        reset_packet(&old, rate, &cyc, -8.0, pcm);
        dvs_decoder_process(dec, pcm, BLOCK, &st);
    }
    dvs_decoder_reset(dec); /* the daemon calls this when a deck switches its capture pair */
    cyc = 15.0 * next.def->resolution;
    for (unsigned b = 0; b < 2u * rate / BLOCK; b++) {
        reset_packet(&next, rate, &cyc, 1.0, pcm);
        dvs_decoder_process(dec, pcm, BLOCK, &st);
        dvs_decoder_process(fresh, pcm, BLOCK, &control);
        if (first < 0 && st.locked && !strcmp(st.profile, next.def->name)) first = (int)b;
        if (fresh_first < 0 && control.locked && !strcmp(control.profile, next.def->name)) fresh_first = (int)b;
    }
    {
        const int ok = first >= 0 && fresh_first >= 0 && first <= fresh_first + 2;
        failed += !ok;
        if (!ok || verbose)
            printf("%s reset after spin %u Hz: first lock after %d frames, fresh %d frames\n",
                   ok ? "ok  " : "FAIL", rate, first * BLOCK, fresh_first * BLOCK);
    }
done:
    dvs_decoder_destroy(dec);
    dvs_decoder_destroy(fresh);
    tc_synth_close(&old);
    tc_synth_close(&next);
    dvs_decoder_free_all_luts();
}

int main(int argc, char **argv) {
    const char *want[2] = {"", ""};
    for (int i = 1, n = 0; i < argc; i++) {
        if (!strcmp(argv[i], "-v")) verbose = 1;
        else if (n < 2) want[n++] = argv[i];
    }
    freopen("/dev/null", "w", stderr); /* xwax tells of every table it builds */
    for (size_t d = 0; d < timecoder_definition_count(); d++) {
        const char *name = timecoder_definition_at(d)->name;
        struct tc_synth tc;
        if (!strcmp(name, "mixvibes_7inch")) continue; /* the first five minutes of mixvibes_v2 */
        if (!strstr(name, want[0]) || !tc_synth_open(&tc, name, 60.0)) continue;
        for (int s = 0; s < STARTS; s++) {
            if (!strstr(starts[s].name, want[1])) continue;
            for (int k = brand_of(name) == DVS_MODE_AUTO; k < 2; k++) {
                dvs_mode_t mode = k ? DVS_MODE_AUTO : brand_of(name);
                unsigned rate = (s + (int)d + k) & 1 ? 48000u : 44100u;
                struct dvs_decoder *dec = dvs_decoder_create(rate, mode, NULL, false, NULL);
                struct outcome o = play(dec, &tc, 30.0, s, rate);
                judge(&o, &tc, starts[s].name, mode, rate, 0.6);
                dvs_decoder_destroy(dec);
            }
        }
        tc_synth_close(&tc);
        dvs_decoder_free_all_luts();
    }
    if (!want[0][0] || !strcmp(want[0], "change")) {
        change("traktor_a", "traktor_b", 44100u);
        change("traktor_b", "traktor_a", 48000u);
        change("traktor_mk2_a", "traktor_mk2_b", 44100u);
        change("traktor_b", "traktor_mk2_b", 44100u);
        change("traktor_mk2_a", "traktor_b", 48000u);
        change("serato_2a", "serato_2b", 44100u);
        change("serato_cd", "serato_2a", 48000u);
        change("pioneer_a", "pioneer_b", 48000u);
        change("serato_2b", "traktor_a", 44100u);
        change("traktor_mk2_cd", "pioneer_cd", 48000u);
        mirrored(44100u);
        mirrored(48000u);
    }
    if (!want[0][0] || !strcmp(want[0], "reset")) {
        reset_after_spin(44100u);
        reset_after_spin(48000u);
    }
    printf("%s: %d of %d recognised, slowest lock %.2f s after the record runs\n", failed ? "FAIL" : "OK", checks - failed, checks, slowest);
    return failed || !checks;
}
