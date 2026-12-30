/*
 * EngineX OS — what an input may do to a timecode record before a deck no longer follows it (SYSTEM ONE's microphone inputs)
 *
 * Every kind of record is played through an input with one fault that grows until the deck is lost: the two channels differ in level or in time, bass or
 * treble is missing, noise, hum, the other channel or the other deck's record is heard, the signal is too quiet or far too loud. A deck follows its record when
 * the record is recognised within 1.2 s, its movement is right within 2 % at 0.1 to 4 times the speed, forwards and backwards, and its place is right
 * within 20 ms after each of them, without a needle drop that was none. And it goes with it when the record runs backwards for four seconds.
 *
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror -Itools/dvs -Itools/ui-mod -Ithird_party/xwax tools/dvs/test_dvs_inputs.c tools/dvs/dvs_decoder.c \
 *       third_party/xwax/[a-z]*.c -lm -o test-dvs-inputs && ./test-dvs-inputs
 *   ./test-dvs-inputs -t [record ...]     the table of limits, a line for each record
 *   ./test-dvs-inputs -b [record record]  how much of a second two decoders need for a second of sound: a cartridge without a preamp on both
 *
 * Without -t: the microphone inputs of the SYSTEM ONE as its manual describes them (110 mV at most, -2.5 dB at 20 Hz, -5 dB at 20 kHz, 102 dB of range with
 * their fixed 25 dB of gain), with a cartridge on them directly, a DI box, a preamp that is far too loud, and cables that are wired the other way round.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#define _GNU_SOURCE
#include "dvs_curve.h"
#include "dvs_decoder.h"
#include "dvs_motion.h"
#include "tc_synth.h"

#include <stdio.h>
#include <time.h>
#include <unistd.h>

#define RATE 44100
#define FINE 88200         /* samples a second of the record, as it was cut */
#define FROM 15.0          /* s of the record that are laid out */
#define LONG 45.0

struct input {
    double level;          /* dBFS, the louder channel's peak at playing speed */
    double differ;         /* dB: the right one is quieter by this */
    double apart;          /* samples: the right one is later by this */
    double bass, treble;   /* Hz: corners of what it leaves out, 6 dB an octave, 0 = none */
    int steep;             /* the bass 12 dB an octave */
    double noise, hum;     /* dBFS: noise (rms) in each channel, hum (peak) of 50 Hz and its third harmonic in both */
    double cross;          /* dB: so much of each channel is heard in the other one */
    double other;          /* dB: and of a second record, against this one; 0 = none */
    int mic;               /* a microphone input: the deck is told so */
    int raw;               /* the cartridge without a phono preamp: no RIAA curve, and its level goes with the speed */
    double load;           /* Hz: the corner that its coil makes with the few kOhm of a microphone input; 0 = none */
    double slowest;        /* not moved slower than this */
    double first;          /* s: the record plays so long before a hand moves it */
    double from;           /* s: the needle is put down this much further in */
    int invert, swap;      /* one plug has its two wires exchanged; the plugs are in each other's sockets */
};

static float *cut[2][2], *second[2]; /* [as heard through a preamp, raw][left, right] */
static size_t cut_n;

static double gain(double db) { return pow(10.0, db / 20.0); }

static double sieve[64], smooth[33];
static void sieves(void) { /* windowed sinc: 20 kHz of 176.4, and what a cutter can put into a record, 20 kHz of 88.2 */
    double a = 0.0, b = 0.0;
    for (int i = 0; i < 64; i++) {
        const double x = (i - 31.5) * 2 * 20000.0 / (4 * RATE);
        a += sieve[i] = sin(M_PI * x) / (M_PI * x) * (0.5 - 0.5 * cos(2 * M_PI * (i + 0.5) / 64));
    }
    for (int i = 0; i < 33; i++) {
        const double x = (i - 16) * 2 * 20000.0 / FINE;
        b += smooth[i] = (i == 16 ? 1.0 : sin(M_PI * x) / (M_PI * x)) * (0.5 - 0.5 * cos(2 * M_PI * (i + 1) / 34));
    }
    for (int i = 0; i < 64; i++) sieve[i] /= a;
    for (int i = 0; i < 33; i++) smooth[i] /= b;
}

/* The record as it was cut: RIAA the other way round, against the level at the tone itself. */
static void lay_out(const char *name, float *out[2][2], double shift) {
    struct tc_synth s;
    if (!tc_synth_open(&s, name, FROM + LONG + 60.0)) { fprintf(stderr, "no record %s\n", name); exit(2); }
    const double tone = s.def->resolution, dt = 1.0 / FINE, w = 2.0 * M_PI * tone;
    const double z1 = 3180e-6, p1 = 318e-6, z2 = 75e-6, p2 = 3.18e-6;
    const double at_tone = hypot(1, w * z1) * hypot(1, w * z2) / hypot(1, w * p1) / hypot(1, w * p2);
    for (int c = 0; c < 2; c++) {
        double x1 = 0, a = 0, x2 = 0, b = 0;
        for (size_t i = 0; i < cut_n; i++) {
            double l, r;
            tc_synth_sample(&s, (FROM + shift + (double)i * dt) * tone, &l, &r);
            const double x = c ? r : l;
            out[0][c][i] = (float)x;
            if (!out[1][c]) continue;
            const double k1 = 2 * z1 / dt, q1 = 2 * p1 / dt, k2 = 2 * z2 / dt, q2 = 2 * p2 / dt;
            const double y = ((1 + k1) * x + (1 - k1) * x1 - (1 - q1) * a) / (1 + q1);
            x1 = x; a = y;
            const double v = ((1 + k2) * y + (1 - k2) * x2 - (1 - q2) * b) / (1 + q2);
            x2 = y; b = v;
            out[1][c][i] = (float)(v / at_tone);
        }
        for (int raw = 0; raw < 2; raw++) { /* no cutter makes a corner */
            float *t = out[raw][c];
            double was[33] = {0};
            for (size_t i = 0; t && i < cut_n; i++) {
                was[i % 33] = t[i];
                double y = 0.0;
                for (size_t k = 0; k < 33 && k <= i; k++) y += smooth[k] * was[(i - k) % 33];
                if (i >= 16) t[i - 16] = (float)y;
            }
        }
    }
    tc_synth_close(&s);
}

static double read_at(const float *t, double x) {
    if (x < 2.0 || x > (double)cut_n - 4.0) return 0.0;
    const size_t i = (size_t)x;
    const double f = x - (double)i, a = t[i - 1], b = t[i], c = t[i + 1], d = t[i + 2];
    return b + 0.5 * f * (c - a + f * (2 * a - 5 * b + 4 * c - d + f * (3 * (b - c) + d - a)));
}

struct deck {
    struct dvs_decoder *dec;
    dvs_state_t st;
    struct dvs_motion m;
    struct dvs_motion_coef k;
    double at, v, t, moved, tone;
    double x1[2], y1[2], x2[2], y2[2], lp[2];
    uint32_t rng;
    int16_t block[512];
    unsigned fill;
    double hp, lpk;
    struct dvs_curve curve;
    double coil[2];
    double wide[2][64];    /* four times as often as the converter: what is above its range has to be gone before */
    unsigned w;
};

static void one(struct deck *d, const struct input *in, double v) {
    double s[2];
    const int raw = in->raw != 0;
    const double loud = gain(in->level) * (raw ? fabs(v) : fmin(1.0, 2.0 * fabs(v)));
    for (int k = 0; k < 4; k++) {
        d->at += v / RATE / 4;
        d->w = (d->w + 1u) & 63u;
        for (int c = 0; c < 2; c++) {
            double x = loud * read_at(cut[raw][c], (d->at - FROM - (c ? in->apart * v / RATE : 0.0)) * FINE);
            if (in->load > 0.0) x = d->coil[c] += (1.0 - exp(-2 * M_PI * in->load / (4 * RATE))) * (x - d->coil[c]);
            d->wide[c][d->w] = x;
        }
    }
    for (int c = 0; c < 2; c++) {
        s[c] = 0.0;
        for (unsigned i = 0; i < 64u; i++) s[c] += sieve[i] * d->wide[c][(d->w - i) & 63u];
        if (in->other != 0.0) s[c] += gain(in->level + in->other) * read_at(second[c], fmod(d->t, LONG - 1.0) * FINE + 100.0);
    }
    if (in->swap) { const double x = s[0]; s[0] = s[1]; s[1] = x; }
    if (in->invert) s[1] = -s[1];
    s[1] *= gain(-in->differ);
    if (in->cross != 0.0) { const double l = s[0], g = gain(in->cross); s[0] += g * s[1]; s[1] += g * l; }
    d->t += 1.0 / RATE;
    if (in->hum != 0.0) { const double h = gain(in->hum) * (0.8 * sin(2 * M_PI * 50 * d->t) + 0.2 * sin(2 * M_PI * 150 * d->t)); s[0] += h; s[1] += h; }
    int16_t out[2];
    float fine[2];
    if (d->st.curve && !d->curve.rate) dvs_curve_set(&d->curve, RATE);
    if (d->curve.rate && d->curve.dull != d->st.dull) dvs_curve_dull(&d->curve, d->st.dull);
    for (int c = 0; c < 2; c++) {
        if (in->bass > 0.0) {
            double y = d->hp * (d->y1[c] + s[c] - d->x1[c]); d->x1[c] = s[c]; d->y1[c] = y; s[c] = y;
            if (in->steep) { y = d->hp * (d->y2[c] + s[c] - d->x2[c]); d->x2[c] = s[c]; d->y2[c] = y; s[c] = y; }
        }
        if (in->treble > 0.0) { d->lp[c] += d->lpk * (s[c] - d->lp[c]); s[c] = d->lp[c]; }
        s[c] += gain(in->noise) * 1.41421356 * tc_synth_noise(&d->rng);
        const double q = 32768.0 * s[c];
        out[c] = (int16_t)floor(q > 32767.0 ? 32767.0 : q < -32768.0 ? -32768.0 : q); /* the hook keeps the upper 16 bits of the converter's 24 */
        d->block[d->fill * 2u + (unsigned)c] = out[c];
        fine[c] = in->mic ? DVS_CURVE_LIFT * (float)(floor((q > 32767.996 ? 32767.996 : q < -32768.0 ? -32768.0 : q) * 256.0) / 256.0) : (float)out[c]; /* as dvs_rt_capture_tap_and_mute */
        if (in->mic && d->st.carrier_hz && d->st.curve) fine[c] = dvs_curve_sample(&d->curve, (unsigned)c, fine[c]);
    }
    if (d->st.carrier_hz && d->k.carrier != d->st.carrier_hz) { dvs_motion_coef_set(&d->k, RATE, d->st.carrier_hz); dvs_motion_stand(&d->m); }
    d->moved += dvs_motion_sample(&d->m, &d->k, fine[0], fine[1]) * (d->st.carrier_hz < 0 ? -1.0 : 1.0);
    if (++d->fill == 256u) { dvs_decoder_process(d->dec, d->block, 256u, &d->st); d->fill = 0u; }
}

static void turn(struct deck *d, const struct input *in, double v, double ramp, double seconds) {
    const double from = d->v;
    for (long i = 0; i < (long)(seconds * RATE); i++) {
        const double t = i / (double)RATE;
        d->v = t >= ramp ? v : from + (v - from) * t / ramp;
        one(d, in, d->v);
    }
}

static double known; /* s until the record was recognised */
static int curve;    /* and what it was read with in the end */

/* What went wrong first, or NULL. */
static const char *follows(const char *name, double tone, const struct input *in) {
    const double late = 31.5 / (4 * RATE); /* the sieve's */
    static const double speeds[] = {0.5, 0.1, 2.0, 0.25, 4.0, -1.0, -0.1, -2.0, -0.5, -4.0};
    static char said[200];
    struct deck d;
    memset(&d, 0, sizeof d);
    d.dec = dvs_decoder_create(RATE, DVS_MODE_AUTO, NULL, in->mic != 0, NULL);
    d.at = 30.0 + in->from; d.v = 1.0; d.rng = 9u; d.tone = tone;
    d.hp = 1.0 / (1.0 + 2 * M_PI * in->bass / RATE);
    d.lpk = in->treble > 0.0 ? 1.0 - exp(-2 * M_PI * in->treble / RATE) : 1.0;
    dvs_motion_coef_set(&d.k, RATE, 0);
    known = 0.0;
    for (int since = 0, i = 1; since < 20 && i <= 140; i++) { /* known, and it stays known for 0.2 s */
        turn(&d, in, 1.0, 0, 0.01);
        since = d.st.locked ? since + 1 : 0;
        if (!since) known = i / 100.0;
    }
    turn(&d, in, 1.0, 0, in->first);
    said[0] = 0;
    if (!d.st.locked) snprintf(said, sizeof said, "not recognised");
    else if (strcmp(d.st.profile, name) && (strncmp(name, "mixvibes", 8) || strncmp(d.st.profile, "mixvibes", 8))) snprintf(said, sizeof said, "taken for %s", d.st.profile);
    const uint32_t drops = d.st.needle_seq;
    for (unsigned i = 0; !said[0] && i < sizeof speeds / sizeof *speeds; i++) {
        if (fabs(speeds[i]) < in->slowest) continue;
        turn(&d, in, speeds[i], 0.06, 0.12);
        const double at = d.at, moved = d.moved;
        turn(&d, in, speeds[i], 0, 0.5);
        const double was = (d.at - at) * tone, went = d.moved - moved;
        if (fabs(went - was) > 0.02 * fabs(was) + 1.0) { snprintf(said, sizeof said, "speed %.3f at %.2f", went / was * speeds[i], speeds[i]); break; }
        turn(&d, in, 1.0, 0.06, 0.6);
        if (!d.st.locked || fabs(d.st.position_ms - (d.at - late * d.v) * 1000.0) > 20.0) snprintf(said, sizeof said, "after %.2f its place is %+.0f ms off", speeds[i], d.st.position_ms - (d.at - late * d.v) * 1000.0);
        else if (d.st.needle_seq != drops) snprintf(said, sizeof said, "a needle drop at %.2f", speeds[i]);
    }
    if (!said[0]) { /* the platter stands for two seconds, and is started again */
        turn(&d, in, 0.0, 0.3, 0.4);
        const double at = d.at, moved = d.moved;
        turn(&d, in, 0.0, 0, 2.0);
        if (fabs((d.moved - moved) / tone - (d.at - at)) > 0.05) snprintf(said, sizeof said, "it stands, and the deck moves by %+.3f s", (d.moved - moved) / tone);
        turn(&d, in, 1.0, 0.4, 1.0);
        if (!said[0] && (!d.st.locked || fabs(d.st.position_ms - (d.at - late * d.v) * 1000.0) > 20.0 || d.st.needle_seq != drops))
            snprintf(said, sizeof said, "started again: %+.0f ms off, %u needle drops", d.st.position_ms - (d.at - late * d.v) * 1000.0, d.st.needle_seq - drops);
    }
    if (!said[0]) { /* it stands again, and then runs backwards for long enough to doubt the cables */
        turn(&d, in, 0.0, 0.3, 1.6);
        turn(&d, in, -1.0, 0.1, 0.2);
        const double at = d.at, moved = d.moved;
        turn(&d, in, -1.0, 0, 4.0);
        const double off = (d.moved - moved) / tone - (d.at - at);
        turn(&d, in, 1.0, 0.1, 1.0);
        for (int i = 0; i < 30 && !d.st.locked; i++) turn(&d, in, 1.0, 0, 0.01); /* a turned plug may be found out just now */
        if (fabs(off) > 0.05) snprintf(said, sizeof said, "four seconds backwards: the deck is %+.2f s off", off);
        else if (!d.st.locked || fabs(d.st.position_ms - (d.at - late * d.v) * 1000.0) > 20.0 || d.st.needle_seq != drops)
            snprintf(said, sizeof said, "after four seconds backwards %+.0f ms off, %u needle drops", d.st.position_ms - (d.at - late * d.v) * 1000.0, d.st.needle_seq - drops);
    }
    curve = d.st.curve;
    dvs_decoder_destroy(d.dec);
    return said[0] ? said : NULL;
}

/* A record that is known, and then either somebody changes a cable, and the new one has a plug with its wires exchanged: in the end the deck goes forwards again.
 * Or it was far too loud all the time and runs backwards: the deck goes with it. */
static const char *later(double tone, struct input in, int cable) {
    static char said[100];
    struct deck d;
    memset(&d, 0, sizeof d);
    d.dec = dvs_decoder_create(RATE, DVS_MODE_AUTO, NULL, 1, NULL);
    d.at = 30.0; d.v = 1.0; d.rng = 9u; d.tone = tone;
    d.hp = 1.0 / (1.0 + 2 * M_PI * in.bass / RATE); d.lpk = 1.0 - exp(-2 * M_PI * in.treble / RATE);
    dvs_motion_coef_set(&d.k, RATE, 0);
    turn(&d, &in, 1.0, 0, 5.0);
    turn(&d, &in, 0.0, 0.1, 1.5);
    in.invert = cable;
    if (cable) turn(&d, &in, 1.0, 0.1, 10.0);
    else turn(&d, &in, -1.0, 0.1, 0.2);
    const double at = d.at, moved = d.moved;
    turn(&d, &in, d.v, 0, 4.0);
    const double went = (d.moved - moved) / tone / (d.at - at);
    said[0] = 0;
    if ((cable ? !d.st.locked : d.st.turned) || fabs(went - 1.0) > 0.02) snprintf(said, sizeof said, "locked %d, turned %d, the deck goes %.2f times as fast as its record", d.st.locked, d.st.turned, went);
    dvs_decoder_destroy(d.dec);
    return said[0] ? said : NULL;
}

static double tone_of(const char *name) {
    for (size_t i = 0; i < timecoder_definition_count(); i++) {
        const struct timecode_def *d = timecoder_definition_at(i);
        if (d && !strcmp(d->name, name)) return d->resolution;
    }
    return 0.0;
}

/* The largest (or smallest) value of one fault that the deck still bears. */
static double limit(const char *name, double tone, const struct input *in, double *what, double good, double bad, double step) {
    *what = bad;
    if (!follows(name, tone, in)) return bad;
    *what = good;
    if (follows(name, tone, in)) return NAN;
    while (fabs(good - bad) > step) {
        const double mid = 0.5 * (good + bad);
        *what = mid;
        if (follows(name, tone, in)) bad = mid; else good = mid;
    }
    return good;
}

/* What the manual says of a microphone input: 110 mV rms is full scale. */
static double millivolts(double mv) { return 20.0 * log10(mv / 110.0); }
static struct input microphones(double mv) {
    return (struct input){.mic = 1, .level = millivolts(mv), .bass = 17.6, .treble = 13600.0, .noise = -102.0, .differ = 1.0, .hum = millivolts(0.03), .cross = -60.0};
}

/* Two records at once, a minute of them: playing, scratched, spun back, standing. Straight from the cartridge, or through a preamp on an ordinary input. The
 * thread's own time counts, not the clock on the wall. */
static int how_long(const char *const names[2], int raw_too) {
    enum { SECONDS = 60, BLOCK = 256 };
    static int16_t pcm[2][SECONDS * RATE * 2];
    static const double moves[][2] = {{1.0, 8.0}, {-1.0, 1.0}, {2.0, 1.0}, {0.1, 2.0}, {-6.0, 1.0}, {1.0, 5.0}, {0.0, 2.0}};
    struct dvs_decoder *dec[2];
    dvs_state_t st[2];
    for (int d = 0; d < 2; d++) {
        struct input raw = microphones(6.0 + d);
        struct deck cuts;
        raw.raw = raw.mic = raw_too;
        if (!raw_too) raw.level = -12.0;
        lay_out(names[d], cut, 0.0);
        memset(&cuts, 0, sizeof cuts);
        cuts.dec = dvs_decoder_create(RATE, DVS_MODE_AUTO, NULL, raw_too != 0, NULL); /* only to make the sound: one() plays it to a deck */
        cuts.at = 30.0; cuts.rng = 9u; cuts.hp = 1.0 / (1.0 + 2 * M_PI * raw.bass / RATE); cuts.lpk = 1.0 - exp(-2 * M_PI * raw.treble / RATE);
        dvs_motion_coef_set(&cuts.k, RATE, 0);
        size_t n = 0;
        for (size_t m = 0; n < SECONDS * RATE; m = (m + 1u) % (sizeof moves / sizeof *moves))
            for (int i = 0; i < (int)(moves[m][1] * RATE) && n < SECONDS * RATE; i++, n++) {
                const unsigned k = cuts.fill;
                cuts.v += (moves[m][0] - cuts.v) * 0.001;
                if (cuts.at > 55.0) cuts.at = 25.0;
                one(&cuts, &raw, cuts.v);
                memcpy(pcm[d] + n * 2, cuts.block + k * 2u, 4);
            }
        dvs_decoder_destroy(cuts.dec);
        dec[d] = dvs_decoder_create(RATE, DVS_MODE_AUTO, NULL, raw_too != 0, NULL);
    }
    double all = 0.0, worst = 0.0, known[2] = {0.0, 0.0};
    int curved[2] = {0, 0};
    for (size_t at = 0; at + BLOCK <= SECONDS * RATE; at += BLOCK) {
        struct timespec a, b;
        clock_gettime(CLOCK_THREAD_CPUTIME_ID, &a);
        for (int d = 0; d < 2; d++) dvs_decoder_process(dec[d], pcm[d] + at * 2, BLOCK, &st[d]);
        clock_gettime(CLOCK_THREAD_CPUTIME_ID, &b);
        const double ms = (double)(b.tv_sec - a.tv_sec) * 1e3 + (double)(b.tv_nsec - a.tv_nsec) / 1e6;
        all += ms;
        if (ms > worst && at > RATE) worst = ms; /* in the first second each record's table is built */
        for (int d = 0; d < 2; d++) { known[d] += st[d].locked; curved[d] = st[d].curve; }
    }
    const double blocks = (double)(SECONDS * RATE / BLOCK);
    printf("%s and %s, %s (curve %d %d, place known in %.0f %% and %.0f %% of the blocks): %.2f ms for a second of sound, the longest block %.3f of its %.2f ms\n",
           names[0], names[1], raw_too ? "straight from the cartridge" : "through a preamp, ordinary inputs", curved[0], curved[1], 100.0 * known[0] / blocks, 100.0 * known[1] / blocks, all / SECONDS, worst, 1000.0 * BLOCK / RATE);
    return curved[0] != raw_too || curved[1] != raw_too;
}

int main(int argc, char **argv) {
    if (argc > 1 && !strcmp(argv[1], "-b")) {
        cut_n = (size_t)(LONG * FINE);
        for (int c = 0; c < 2; c++) if (!(cut[0][c] = malloc(cut_n * sizeof(float))) || !(cut[1][c] = malloc(cut_n * sizeof(float)))) return 2;
        sieves();
        const char *const names[2] = {argc > 3 ? argv[2] : "serato_2a", argc > 3 ? argv[3] : "traktor_mk2_a"};
        const int plain = how_long(names, 0);
        return how_long(names, 1) || plain;
    }
    const int table = argc > 1 && !strcmp(argv[1], "-t");
    cut_n = (size_t)(LONG * FINE);
    for (int c = 0; c < 2; c++) {
        cut[0][c] = malloc(cut_n * sizeof(float)); cut[1][c] = malloc(cut_n * sizeof(float)); second[c] = malloc(cut_n * sizeof(float));
        if (!cut[0][c] || !cut[1][c] || !second[c]) return 2;
    }
    int bad = 0, runs = 0;
    sieves();
    if (argc > 2 && !strcmp(argv[1], "-w")) { /* why: -w <record> [name=value ...] , ... */
        float *also[2][2] = {{second[0], second[1]}, {NULL, NULL}};
        lay_out(argv[2], cut, 0.0); lay_out("traktor_a", also, 7.0);
        struct input in = {.level = -20.0, .noise = -102.0, .mic = 1};
        const struct input plain = in;
        for (int a = 3; a <= argc; a++) {
            char *v = a < argc ? strchr(argv[a], '=') : NULL;
            if (v) {
                const double x = atof(v + 1);
                #define SET(name) if (!strncmp(argv[a], #name "=", sizeof #name)) in.name = x
                SET(level); SET(differ); SET(apart); SET(bass); SET(treble); SET(steep); SET(noise); SET(hum); SET(cross); SET(other); SET(mic); SET(raw); SET(load); SET(from); SET(first); SET(invert); SET(swap);
                continue;
            }
            const char *why = follows(argv[2], tone_of(argv[2]), &in);
            printf("%-14s mic=%d raw=%d %6.1f dBFS load %4.0f differ %.0f %s%s: %s (known after %.2f s, curve %d)\n", argv[2], in.mic, in.raw, in.level, in.load, in.differ, in.invert ? "one plug turned " : "", in.swap ? "plugs exchanged " : "",
                   why ? why : "ok", known, curve);
            in = plain;
        }
        return 0;
    }
    if (table) printf("%-15s %6s %6s %6s %6s %6s %6s %6s %6s %6s %6s %6s %8s %8s %8s %8s\n", "record", "differ", "apart", "HP 6", "HP 12", "treble", "noise", "hum", "cross", "other", "quiet", "loud", "micquiet", "micloud", "rawquiet", "rawloud");
    for (size_t i = 0; i < timecoder_definition_count(); i++) {
        const char *name = timecoder_definition_at(i)->name;
        int asked = argc <= (table ? 2 : 1);
        for (int a = table ? 2 : 1; a < argc; a++) asked |= !strcmp(argv[a], name);
        if (!asked) continue;
        const double tone = tone_of(name);
        float *also[2][2] = {{second[0], second[1]}, {NULL, NULL}};
        lay_out(name, cut, 0.0);
        lay_out(!strcmp(name, "serato_2a") ? "traktor_a" : "serato_2a", also, 7.0);
        if (table) {
            struct input in = {.level = -12.0, .noise = -90.0};
            const char *clean = follows(name, tone, &in);
            if (clean) { printf("%-15s even a clean input: %s\n", name, clean); bad++; continue; }
            printf("%-15s", name);
            const double noise = in.noise;
            printf(" %6.1f", limit(name, tone, &in, &in.differ, 0, 40, 0.5)); in.differ = 0;
            printf(" %6.1f", limit(name, tone, &in, &in.apart, 0, 24, 0.25)); in.apart = 0;
            printf(" %6.0f", limit(name, tone, &in, &in.bass, 0.1, 4000, 20)); in.bass = 0;
            in.steep = 1; printf(" %6.0f", limit(name, tone, &in, &in.bass, 0.1, 4000, 20)); in.bass = 0; in.steep = 0;
            printf(" %6.0f", limit(name, tone, &in, &in.treble, 20000, 100, 50)); in.treble = 0;
            printf(" %6.1f", limit(name, tone, &in, &in.noise, -90, 0, 0.5) - in.level); in.noise = noise;
            printf(" %6.1f", limit(name, tone, &in, &in.hum, -90, 0, 0.5) - in.level); in.hum = 0;
            printf(" %6.1f", limit(name, tone, &in, &in.cross, -80, -0.5, 0.5)); in.cross = 0;
            printf(" %6.1f", limit(name, tone, &in, &in.other, -80, -0.5, 0.5)); in.other = 0;
            in.noise = -102; printf(" %6.1f", limit(name, tone, &in, &in.level, -12, -80, 0.5)); in.level = -12;
            printf(" %6.1f", limit(name, tone, &in, &in.level, -12, 40, 0.5)); in.level = -12;
            in.noise = -102; in.mic = 1;
            for (in.raw = 0; in.raw < 2; in.raw++) {
                in.level = -20; printf(" %8.1f", limit(name, tone, &in, &in.level, -20, -80, 0.5));
                in.level = -20; printf(" %8.1f", limit(name, tone, &in, &in.level, -20, 40, 0.5));
            }
            printf("\n");
            fflush(stdout);
            continue;
        }
        struct { const char *what; struct input in; } cases[16] = {
            {"a cartridge of 3 mV", microphones(3.0)}, {"a cartridge of 6 mV", microphones(6.0)}, {"a cartridge of 10 mV", microphones(10.0)},
            {"plugs exchanged", microphones(6.0)}, {"one plug wired the other way round", microphones(6.0)},
            {"30 mV from a DI box", microphones(30.0)}, {"channels 3 dB apart", microphones(6.0)}, {"the other record at -40 dB", microphones(6.0)}, {"0.1 mV of hum", microphones(6.0)},
            {"a preamp, one plug wired the other way round", microphones(60.0)}, {"the same, and the plugs exchanged", microphones(60.0)},
            {"a coil that takes the treble from 2 kHz on", microphones(5.0)}, {"a coil that takes the treble from 1 kHz on", microphones(5.0)}, {"the same, channels 3 dB apart and one plug turned", microphones(5.0)},
        };
        const size_t n = strlen(name);
        const int cd = n > 3 && !strcmp(name + n - 3, "_cd"); /* a CD player has no cartridge */
        for (int k = 0; k < 14; k++) cases[k].in.raw = !cd && k != 5 && k != 9 && k != 10;
        cases[9].in.invert = 1; cases[10].in.swap = cases[10].in.invert = 1; cases[10].in.first = 9.0;
        cases[11].in.load = cd ? 0.0 : 2000.0; cases[12].in.load = cases[13].in.load = cd ? 0.0 : 1000.0;
        cases[13].in.differ = 3.0; cases[13].in.invert = 1;
        cases[3].in.swap = 1; cases[4].in.invert = 1; cases[6].in.differ = 3.0; cases[7].in.other = -40.0; cases[8].in.hum = millivolts(0.1); cases[8].in.slowest = 0.5; cases[0].in.slowest = 0.2; /* there a hand that creeps is not followed well: behind a preamp neither */
        for (int k = 0; k < 14; k++) {
            const char *wrong = follows(name, tone, &cases[k].in);
            runs++;
            if (wrong) { printf("FAIL %s, %s: %s\n", name, cases[k].what, wrong); bad++; }
        }
        if (!strncmp(name, "traktor", 7) && !cd) { /* the others are not known at 300 mV, or bear it anyway */
            const char *wrong = later(tone, microphones(300.0), 0);
            runs++;
            if (wrong) { printf("FAIL %s, a preamp of 300 mV, backwards: %s\n", name, wrong); bad++; }
        }
        if (!cd && strncmp(name, "traktor_mk2", 11)) { /* that one's place is not read backwards at all: DVS off and on again */
            const char *wrong = later(tone, cases[1].in, 1);
            runs++;
            if (wrong) { printf("FAIL %s, a cable changed for a wrong one: %s\n", name, wrong); bad++; }
        }
    }
    if (!table) printf(bad ? "FAIL: %d of %d\n" : "PASS: test_dvs_inputs (%d inputs like SYSTEM ONE's microphones: %d followed)\n", bad ? bad : runs, runs);
    return bad != 0;
}
