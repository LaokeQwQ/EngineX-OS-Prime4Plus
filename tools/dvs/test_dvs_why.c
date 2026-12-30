/* Why a deck does not follow its record (dvs_why.h, #506), beside the decoder itself: a record with one side gone, one of another maker than the one chosen,
 * music, hum, a needle in the air; and what must never be called a fault: a record that plays, a hand on it, dust, a platter that starts and runs down.
 *
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror -Ithird_party/xwax -Itools/dvs -Itools/ui-mod tools/dvs/test_dvs_why.c tools/dvs/dvs_decoder.c third_party/xwax/[a-z]*.c -lm -o t && ./t
 */
#define _GNU_SOURCE
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "dvs_decoder.h"
#include "dvs_why.h"
#include "tc_synth.h"

enum { BLOCK = 256 };
static const char *const names[DVS_WHY_KINDS] = {"nothing", "left", "right", "record", "sound"};
static int failed;
static uint32_t dice = 7;
static double toss(void) { dice = dice * 1664525u + 1013904223u; return (double)(int32_t)dice / 2147483648.0; }

/* One input: the decoder, what is said about it, and the record on it. */
struct input {
    struct dvs_decoder *dec;
    struct dvs_why why;
    dvs_state_t st;
    struct tc_synth rec;
    double cyc, t;
    unsigned rate;
};
static void open_input(struct input *in, const char *record, dvs_mode_t mode, unsigned rate) {
    memset(in, 0, sizeof *in);
    in->rate = rate;
    in->dec = dvs_decoder_create(rate, mode, NULL, false, NULL);
    if (!in->dec || !tc_synth_open(&in->rec, record, 200.0)) { printf("FAIL: no decoder or no record %s\n", record); exit(1); }
    in->cyc = 20.0 * in->rec.def->resolution;
}
static void close_input(struct input *in) { dvs_decoder_destroy(in->dec); tc_synth_close(&in->rec); }

/* What is on the input for `seconds`: the record at a speed, how loud each side is, and what else there is. Returns when (s from the start of this piece) the word
 * was `wanted` for the first time, -1: never. *other: a word that was neither that nor nothing. */
struct piece {
    double seconds;
    double (*speed)(double t); /* NULL: 1.0 */
    double left, right;        /* 1 = as it is on the record; a side that is gone keeps what the other one's coil gives it, see cross */
    double cross;              /* of the other side */
    double noise, hum;         /* full scale 1 */
    double music;
    int clicks;                /* a second */
};
static double play(struct input *in, const struct piece *p, uint8_t wanted, uint8_t *other) {
    double at = -1.0, t = 0.0;
    int16_t pcm[BLOCK * 2];
    double pop = 0.0;
    while (t < p->seconds) {
        for (int i = 0; i < BLOCK; i++, t += 1.0 / in->rate) {
            const double v = p->speed ? p->speed(t) : 1.0;
            double l = 0.0, r = 0.0, a, b;
            if (p->left > 0.0 || p->right > 0.0) {
                tc_synth_sample(&in->rec, in->cyc, &a, &b);
                in->cyc += v * in->rec.def->resolution / in->rate;
                const double loud = 0.35 * fmin(fabs(v), 3.0); /* a coil gives as much as the groove is fast */
                l = loud * (p->left * a + p->cross * b);
                r = loud * (p->right * b + p->cross * a);
            }
            const double s = in->t + t;
            l += p->noise * toss() + p->hum * sin(2 * M_PI * 50 * s) + 0.4 * p->hum * sin(2 * M_PI * 150 * s + 1);
            r += p->noise * toss() + p->hum * sin(2 * M_PI * 50 * s + 1.57) + 0.4 * p->hum * sin(2 * M_PI * 150 * s + 2);
            if (p->music > 0.0) { /* four chords of two bars, a bass and a drum, wider on some notes than on others */
                static const double notes[4][3] = {{220.0, 261.6, 329.6}, {174.6, 220.0, 261.6}, {196.0, 246.9, 293.7}, {164.8, 207.7, 246.9}};
                const double *n = notes[(int)(s / 2.0) % 4], beat = fmod(s, 0.5);
                for (int k = 0; k < 3; k++) { /* each note somewhere between left and right, and its upper part from a chorus that goes round slowly */
                    const double low = p->music * 0.2 * sin(2 * M_PI * n[k] * 2 * s), wide = 2.0 * sin(2 * M_PI * (0.31 + 0.17 * k) * s);
                    l += (1.2 - 0.4 * k) * low + p->music * 0.1 * sin(2 * M_PI * n[k] * 6 * s + wide);
                    r += (0.4 + 0.4 * k) * low + p->music * 0.1 * sin(2 * M_PI * n[k] * 6 * s - wide);
                }
                const double drum = p->music * 0.8 * exp(-beat * 18) * sin(2 * M_PI * (50 + 90 * exp(-beat * 40)) * beat), hat = p->music * 0.2 * exp(-fmod(s + 0.25, 0.5) * 60) * toss();
                l += drum + hat;
                r += drum + 0.7 * hat;
            }
            if (p->clicks && fabs(toss()) < (double)p->clicks / in->rate) pop = 0.8 * toss();
            l += pop; r -= 0.7 * pop;
            pop *= 0.93;
            pcm[i * 2] = (int16_t)lrint(32767.0 * fmax(-1.0, fmin(1.0, l)));
            pcm[i * 2 + 1] = (int16_t)lrint(32767.0 * fmax(-1.0, fmin(1.0, r)));
        }
        dvs_decoder_process(in->dec, pcm, BLOCK, &in->st);
        (void)dvs_why_hear(&in->why, pcm, BLOCK, in->rate, in->st.locked, in->st.carrier_hz != 0);
        if (in->why.word == wanted && at < 0.0) at = t;
        else if (in->why.word != wanted && in->why.word != DVS_WHY_NOTHING && other) *other = in->why.word;
    }
    in->t += t;
    return at;
}

/* `wanted` comes between from and to, and no other word does. */
static void check(const char *what, struct input *in, struct piece p, uint8_t wanted, double from, double to) {
    uint8_t other = DVS_WHY_NOTHING;
    const double at = play(in, &p, wanted, &other);
    const int ok = wanted == DVS_WHY_NOTHING ? other == DVS_WHY_NOTHING && in->why.word == DVS_WHY_NOTHING : at >= from && at <= to && other == DVS_WHY_NOTHING && in->why.word == wanted;
    printf("%s %5u Hz %-14s %-78s %s after %.1f s, now %s (left %.0f dB, right %.0f dB)%s%s\n", ok ? "PASS" : "FAIL", in->rate, in->rec.def->name, what, names[wanted], at, names[in->why.word],
           (double)in->why.db[0], (double)in->why.db[1], other ? ", once: " : "", other ? names[other] : "");
    failed |= !ok;
}

static double scratch(double t) { return 3.2 * sin(t * 8.0) * (0.4 + 0.6 * fabs(sin(t * 0.7))); }
static double chirp(double t) { return 2.5 * sin(t * 17.0) + 0.3 * sin(t * 1.3); }
static double drag(double t) { return 0.22 + 0.2 * sin(t * 2.0); }       /* a hand that lets it creep along */
static double starts(double t) { return t < 1.2 ? t / 1.2 : 1.0; }
static double runs_down(double t) { return t < 8.0 ? 1.0 - t / 8.0 : 0.0; }
static double baby(double t) { return 1.4 * sin(t * 3.0); }

/* t [n]: only the first n makers, for a machine that imitates a 32-bit processor */
int main(int argc, char **argv) {
    static const struct { const char *record, *foreign; dvs_mode_t mode; } of[] = {
        {"serato_2b", "traktor_a", DVS_MODE_SERATO}, {"serato_2a", "traktor_mk2_a", DVS_MODE_SERATO}, {"traktor_a", "serato_2a", DVS_MODE_TRAKTOR}, {"pioneer_a", "serato_2b", DVS_MODE_PIONEER}};
    const size_t makers = argc > 1 && atoi(argv[1]) > 0 ? (size_t)atoi(argv[1]) : sizeof of / sizeof *of;
    for (size_t k = 0; k < sizeof of / sizeof *of && k < makers; k++) {
        const unsigned rate = k == 1 ? 48000u : 44100u;
        struct input in;
        const struct piece plays = {.seconds = 12, .left = 1, .right = 1, .cross = 0.03, .noise = 0.002}, up = {.seconds = 5, .noise = 0.0005, .hum = 0.01};
        struct piece p;

        /* the fault of a real evening: the record turns, and one side of it never arrives */
        open_input(&in, of[k].record, of[k].mode, rate);
        p = plays; p.right = 0; check("the right side is gone from the first moment", &in, p, DVS_WHY_LEFT, 1.9, 2.7);
        check("the needle is up for five seconds: the DJ still reads why", &in, up, DVS_WHY_LEFT, 0, 0.1);
        p = up; p.seconds = 8; (void)play(&in, &p, DVS_WHY_LEFT, NULL);
        check("and later not any more", &in, up, DVS_WHY_NOTHING, 0, 0);
        p = plays; (void)play(&in, &(struct piece){.seconds = 0.6, .left = 1, .right = 1, .noise = 0.002}, DVS_WHY_NOTHING, NULL);
        check("both sides: it plays", &in, p, DVS_WHY_NOTHING, 0, 0);
        if (!in.st.locked) { printf("FAIL: %s is not read\n", of[k].record); failed = 1; }
        p = plays; p.left = 0; check("the left side goes in the middle of a song", &in, p, DVS_WHY_RIGHT, 1.9, 2.7);
        (void)play(&in, &(struct piece){.seconds = 1.1, .left = 1, .right = 1, .noise = 0.002}, DVS_WHY_NOTHING, NULL);
        check("and comes back", &in, plays, DVS_WHY_NOTHING, 0, 0);

        /* what a DJ does with a record that is known */
        p = plays; p.seconds = 40; p.speed = scratch; check("forty seconds of scratching", &in, p, DVS_WHY_NOTHING, 0, 0);
        p.speed = chirp; check("quick little ones", &in, p, DVS_WHY_NOTHING, 0, 0);
        p.speed = baby; check("slow ones", &in, p, DVS_WHY_NOTHING, 0, 0);
        p.speed = drag; p.seconds = 15; check("a hand that drags it", &in, p, DVS_WHY_NOTHING, 0, 0);
        p.speed = runs_down; p.seconds = 12; check("the platter runs down", &in, p, DVS_WHY_NOTHING, 0, 0);
        p.speed = starts; check("and starts", &in, p, DVS_WHY_NOTHING, 0, 0);
        p = plays; p.seconds = 30; p.clicks = 6; check("dust, six clicks a second", &in, p, DVS_WHY_NOTHING, 0, 0);
        close_input(&in);

        /* the first record of an evening, and the DJ's hand is on it before it is known */
        open_input(&in, of[k].record, of[k].mode, rate);
        p = plays; p.speed = starts; check("the first record of an evening", &in, p, DVS_WHY_NOTHING, 0, 0);
        close_input(&in);

        /* nothing that a deck could follow */
        open_input(&in, of[k].foreign, of[k].mode, rate);
        check("another maker's record", &in, plays, DVS_WHY_RECORD, 3.9, 4.8);
        close_input(&in);
        open_input(&in, of[k].record, of[k].mode, rate);
        p = (struct piece){.seconds = 20, .music = 0.6, .noise = 0.002}; check("music", &in, p, DVS_WHY_SOUND, 3.9, 5.3);
        close_input(&in);
        open_input(&in, of[k].record, of[k].mode, rate);
        p = (struct piece){.seconds = 60, .noise = 0.003, .hum = 0.05}; check("a needle in the air: hum of a tenth of a record's level", &in, p, DVS_WHY_NOTHING, 0, 0);
        close_input(&in);
    }

    /* Auto knows the foreign one, so there is nothing to say; and a record that was known does not hide that somebody else's is on now. */
    struct input in;
    open_input(&in, "traktor_a", DVS_MODE_AUTO, 44100u);
    const struct piece plays = {.seconds = 12, .left = 1, .right = 1, .cross = 0.03, .noise = 0.002};
    check("another maker's record, and DVS on Auto", &in, plays, DVS_WHY_NOTHING, 0, 0);
    close_input(&in);
    open_input(&in, "serato_2a", DVS_MODE_SERATO, 44100u);
    check("a record of the maker chosen", &in, plays, DVS_WHY_NOTHING, 0, 0);
    tc_synth_close(&in.rec);
    if (!tc_synth_open(&in.rec, "traktor_a", 200.0)) return 1;
    (void)play(&in, &(struct piece){.seconds = 2, .noise = 0.0005}, DVS_WHY_NOTHING, NULL);
    check("and then one of another", &in, plays, DVS_WHY_RECORD, 7.4, 9.0);
    close_input(&in);
    open_input(&in, "traktor_a", DVS_MODE_SERATO, 44100u);
    struct piece long_rec = plays;
    long_rec.seconds = 140;
    (void)play(&in, &long_rec, DVS_WHY_KINDS, NULL);
    if (in.why.word != DVS_WHY_RECORD) { printf("FAIL: saturated control record was %d\n", in.why.word); failed = 1; }
    struct piece long_music = {.seconds = 60, .music = 0.6, .noise = 0.002};
    (void)play(&in, &long_music, DVS_WHY_KINDS, NULL);
    if (in.why.word != DVS_WHY_SOUND) { printf("FAIL: music after saturated record stayed %d\n", in.why.word); failed = 1; }
    close_input(&in);
    dvs_decoder_free_all_luts();
    printf(failed ? "FAIL: test_dvs_why\n" : "PASS: test_dvs_why\n");
    return failed;
}
