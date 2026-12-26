/*
 * EngineX OS — what a sound input may do to a timecode record before a deck stops following it (#333).
 *
 * A turntable can stand on an input that was made for something else: a pair of microphone sockets has other levels, two amplifiers that are
 * not quite alike, a high-pass, 16 bits. This plays a record through an input with one such fault at a time and says how much of it the
 * decoder and the deck's motion bear. A measuring tool, not a test: it prints a table and is always content.
 *
 *   measure_dvs_input record [rate]
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#define _POSIX_C_SOURCE 200809L
#include "dvs_decoder.h"
#include "../ui-mod/dvs_motion.h"
#include "tc_synth.h"

#include <stdio.h>

enum { BLOCK = 256 };

struct input {
    double level;               /* peak of the tone, 1.0 = full scale. Above 1 the input clips */
    double right_db, late;      /* the right channel: its gain, and how many samples it is behind the left */
    double corner; int order;   /* high-pass, Hz, 1st or 2nd order */
    double noise_db, hum_db;    /* below the tone, rms; hum: 50 Hz with its 3rd and 5th */
    double cross_db;            /* another record that comes through from the other input */
    int flip;                   /* one channel upside down */
};

struct rig {
    struct tc_synth s, other;
    struct dvs_decoder *dec;
    dvs_state_t st;
    struct dvs_motion m;
    struct dvs_motion_coef k;
    struct input in;
    double rate, at, time, v, deck, over;
    double hx[2][2], hy[2][2];
    uint32_t rng;
    int16_t pcm[BLOCK * 2];
    int fill;
};

static double highpass(struct rig *g, int c, double x) {
    if (g->in.corner <= 0.0) return x;
    const double a = 1.0 / (1.0 + 2.0 * M_PI * g->in.corner / g->rate);
    for (int o = 0; o < g->in.order; o++) {
        const double y = a * (g->hy[c][o] + x - g->hx[c][o]);
        g->hx[c][o] = x; g->hy[c][o] = y; x = y;
    }
    return x;
}

static void sample(struct rig *g) {
    const double turn = g->s.def->resolution, level = g->in.level * 32767.0, rms = level * 0.6;
    double a = fabs(g->v) * 2.0, l, r, none, v[2];
    if (a > 1.0) a = 1.0; /* a pickup gives less from half the speed down */
    a *= tc_input_level(fabs(g->v) * turn, g->rate) * level;
    tc_synth_sample(&g->s, g->at * turn, &l, &none);
    tc_synth_sample(&g->s, (g->at - g->in.late * g->v / g->rate) * turn, &none, &r);
    v[0] = l * a;
    v[1] = r * a * pow(10.0, g->in.right_db / 20.0) * (g->in.flip ? -1.0 : 1.0);
    if (g->in.cross_db < 0.0) {
        double x[2];
        tc_synth_sample(&g->other, g->over * g->other.def->resolution, &x[0], &x[1]);
        for (int c = 0; c < 2; c++) v[c] += x[c] * level * pow(10.0, g->in.cross_db / 20.0);
        g->over += 1.31 / g->rate;
    }
    const double hum = g->in.hum_db < 900.0 ? 1.4142 * rms * pow(10.0, -g->in.hum_db / 20.0) : 0.0, w = 2.0 * M_PI * 50.0 * g->time;
    for (int c = 0; c < 2; c++) {
        v[c] += hum * (sin(w) + 0.4 * sin(3.0 * w) + 0.2 * sin(5.0 * w));
        if (g->in.noise_db < 900.0) v[c] += rms * pow(10.0, -g->in.noise_db / 20.0) * tc_synth_noise(&g->rng) / 0.7071;
        v[c] = highpass(g, c, v[c]);
        v[c] = floor(v[c]); /* cut to 16 bits, not rounded */
        g->pcm[g->fill * 2 + c] = (int16_t)(v[c] > 32767.0 ? 32767.0 : v[c] < -32768.0 ? -32768.0 : v[c]);
    }
    g->at += g->v / g->rate;
    g->time += 1.0 / g->rate;
    if (++g->fill < BLOCK) return;
    g->fill = 0;
    if (g->k.carrier) for (int i = 0; i < BLOCK; i++) g->deck += (double)dvs_motion_sample(&g->m, &g->k, g->pcm[i * 2], g->pcm[i * 2 + 1]) / g->k.carrier;
    dvs_decoder_process(g->dec, g->pcm, BLOCK, &g->st);
    if (g->st.carrier_hz && g->st.carrier_hz != g->k.carrier) {
        dvs_motion_coef_set(&g->k, (unsigned)g->rate, g->st.carrier_hz);
        dvs_motion_stand(&g->m);
    }
}

static void run(struct rig *g, double to, double ramp, double seconds) {
    const double from = g->v;
    const long n = lrint(seconds * g->rate / BLOCK) * BLOCK; /* whole blocks: the deck and the record are compared at the same moment */
    for (long i = 0; i < n; i++) {
        g->v = from + (to - from) * (i < ramp * g->rate ? 0.5 - 0.5 * cos(M_PI * (double)i / (ramp * g->rate)) : 1.0);
        sample(g);
    }
}

/* How far from the truth the deck runs at this speed, as a part of it. */
static double follows(struct rig *g, double v) {
    run(g, v, 0.1, 0.4);
    const double deck = g->deck, at = g->at;
    run(g, v, 0.0, 0.8);
    return fabs((g->deck - deck) / (g->at - at) - 1.0);
}

struct result { int known, placed; double lock_s, play, slow, worst; };

static struct result play(const char *name, struct input in, double rate) {
    static const double speeds[] = {0.25, 0.5, 2.0, 4.0, -1.0, -0.5};
    struct result r = {0, 0, 9.0, 1.0, 1.0, 0.0};
    struct rig *g = calloc(1, sizeof *g);
    if (!g || !tc_synth_open(&g->s, name, 120.0) || !tc_synth_open(&g->other, strcmp(name, "serato_2b") ? "serato_2b" : "traktor_a", 120.0)) exit(2);
    g->in = in; g->rate = rate; g->rng = 77u; g->at = 40.0; g->v = 1.0; g->over = 25.0;
    g->dec = dvs_decoder_create((unsigned)rate, DVS_MODE_AUTO, NULL, false, NULL);
    for (int i = 0; i < 80 && !g->st.locked; i++) { run(g, 1.0, 0.0, 0.05); r.lock_s = g->time; }
    r.known = g->st.locked && !strcmp(g->st.profile, name);
    if (r.known) {
        r.play = follows(g, 1.0);
        for (size_t i = 0; i < sizeof speeds / sizeof *speeds; i++) { const double e = follows(g, speeds[i]); if (e > r.worst) r.worst = e; }
        r.slow = follows(g, 0.1);
        run(g, 1.0, 0.1, 3.0);
        r.placed = g->st.locked && !strcmp(g->st.profile, name) && fabs(g->st.position_ms / 1000.0 - g->at) < 0.03;
    }
    dvs_decoder_destroy(g->dec);
    tc_synth_close(&g->s); tc_synth_close(&g->other);
    free(g);
    return r;
}

static const struct input clean = {.level = 0.2, .order = 1, .noise_db = 999.0, .hum_db = 999.0};

/* One row: the values of one fault, best first, and how the record does at each. */
#define ROW(what, field, ...) do { \
    static const double row[] = {__VA_ARGS__}; \
    printf("%s | %s |", name, what); \
    for (size_t i = 0; i < sizeof row / sizeof *row; i++) { \
        struct input in = base; in.field = row[i]; \
        const struct result r = play(name, in, rate); \
        if (!r.known) { printf(" %g: not known;", row[i]); continue; } \
        printf(" %g: %s%s play %.2f%% others %.1f%% slowest %.0f%%;", row[i], r.placed && r.play < 0.002 && r.worst < 0.02 && r.slow < 0.1 ? "GOOD" : r.placed && r.play < 0.01 ? "plays" : "BAD", \
               r.placed ? "" : " place lost", r.play * 100.0, r.worst * 100.0, r.slow * 100.0); \
    } \
    printf("\n"); fflush(stdout); } while (0)

int main(int argc, char **argv) {
    if (argc < 2) return 2;
    const char *name = argv[1];
    const double rate = argc > 2 ? atof(argv[2]) : 44100.0;
    struct input base = clean;
    ROW("level, part of full scale", level, 0.5, 0.1, 0.032, 0.02, 0.01, 0.0063, 0.0032, 0.0016);
    ROW("clipping, times full scale", level, 0.7, 0.8, 0.9, 0.99, 1.0, 1.41, 2.0, 4.0, 8.0, 16.0);
    ROW("right quieter than left, dB", right_db, -1.0, -3.0, -6.0, -10.0, -14.0, -20.0);
    ROW("right louder than left, dB", right_db, 1.0, 3.0, 6.0, 10.0);
    ROW("right later than left, samples", late, 0.5, 1.0, 2.0, 4.0, 6.0, 8.0);
    ROW("high-pass 1st order, Hz", corner, 5.0, 20.0, 80.0, 150.0, 300.0, 600.0);
    base.order = 2;
    ROW("high-pass 2nd order, Hz", corner, 20.0, 80.0, 150.0, 300.0);
    base = clean;
    ROW("noise, dB below the tone", noise_db, 50.0, 40.0, 30.0, 25.0, 20.0, 15.0);
    ROW("hum, dB below the tone", hum_db, 40.0, 30.0, 20.0, 10.0, 6.0, 0.0);
    ROW("another record comes through, dB", cross_db, -60.0, -40.0, -30.0, -20.0, -14.0, -10.0);
    ROW("one channel upside down", flip, 1);
    return 0;
}
