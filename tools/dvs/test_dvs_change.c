/*
 * EngineX OS — a control record at a microphone input is never lost for good, whatever the decoder believed before (SYSTEM ONE, SC LIVE 4)
 *
 * There the decoder finds out from the record whether a preamp is missing and whether a cable is wired the wrong way round. Such a belief can be wrong, and then
 * the deck was lost until DVS was switched off and on: in a dusty second-generation Traktor or MixVibes record, and in the next maker's record after a Traktor
 * MK2, which can be read with the RIAA curve and without it. Straight from a cartridge of 6 mV:
 *   dust     clicks of 5 to 10 ms every half to one and a half seconds, 80 times 26 s of Traktor MK2 and 80 of the others: known at the end, never the wrong way
 *   belief   every wrong belief about curve and wires, and every record known before: read again within some seconds
 *   change   350 changes between Traktor MK2 and each of four other kinds with the needle up for a second or more: known at its right place within 1.5 s
 *   power    a turntable that is switched off while its record plays (it stands after 3, 8 or 20 s) and on again, 78 rpm, a platter held at 0.3 or drawn back
 *            evenly for six seconds: nothing of that is another record, and the deck follows this one all the time
 *   hand     a record that is held is silent as well: let go, drawn back or pushed on, it has its place again at once
 *
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror -Itools/dvs -Itools/ui-mod -Ithird_party/xwax tools/dvs/test_dvs_change.c third_party/xwax/[a-z]*.c -lm \
 *       -o test-dvs-change && ./test-dvs-change
 *   ./test-dvs-change <changes> <seed> [-v]      -DDECODER='"file.c"': another decoder
 * With fewer than 200 changes it is the short run, for a machine that only imitates a 32-bit program, ten times slower: Serato, MixVibes and Algoriddim
 * beside Traktor MK2, and a part of every kind of trouble.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#define _GNU_SOURCE
#ifndef DECODER
#define DECODER "dvs_decoder.c"
#endif
#include DECODER
#define main inputs_main
#include "test_dvs_inputs.c"
#undef main
#include <sys/wait.h>

#define BLOCK 256
#define PLAYS 26.0          /* s of each record at its own speed */
#define HANDS 5

/* What the converter gives for a record that is turned in some way, with its true place at the end of every block. */
struct sound { int16_t *pcm; double *at; int blocks, free; /* block from which on it turns by itself again */ };
struct record { const char *name; struct sound plays, hand[HANDS]; };

static int says;
static uint32_t dice;
static double chance(void) { dice = dice * 1103515245u + 12345u; return (double)(dice >> 16 & 4095u) / 4096.0; }

static void cut_it(struct sound *s, struct deck *d, const struct input *in, const double (*way)[2], int n) {
    double all = 0.0;
    for (int i = 0; i < n; i++) all += way[i][1];
    s->pcm = malloc((size_t)(all * RATE + 2 * BLOCK) * 4u);
    s->at = malloc((size_t)(all * RATE / BLOCK + 2) * sizeof(double));
    s->blocks = 0;
    if (!s->pcm || !s->at) exit(2);
    for (int i = 0; i < n; i++) {
        const long steps = (long)(way[i][1] * RATE);
        if (i == n - 1) s->free = s->blocks + 1;
        for (long k = 0; k < steps; k++) {
            const unsigned at = d->fill;
            d->v += (way[i][0] - d->v) * 0.0008; /* a hand: there within some hundredths of a second */
            one(d, in, d->v);
            memcpy(s->pcm + ((size_t)s->blocks * BLOCK + at) * 2u, d->block + at * 2u, 4u);
            if (!d->fill) s->at[s->blocks++] = d->at * 1000.0;
        }
    }
}

static void load(struct record *r, const char *name, const struct input *in) {
    static const double plays[1][2] = {{1.0, PLAYS}};
    static const double hands[HANDS][4][2] = {
        {{1.0, 3.0}, {0.0, 1.6}, {1.0, 1.5}, {1.0, 0.0}},   /* held, and let go */
        {{1.0, 3.0}, {0.0, 1.4}, {-1.6, 0.4}, {1.0, 1.5}},  /* held, and drawn back */
        {{1.0, 3.0}, {0.0, 1.3}, {-0.8, 0.7}, {1.0, 1.5}},  /* the same, slowly */
        {{1.0, 3.0}, {0.0, 1.5}, {0.45, 0.5}, {1.0, 1.5}},  /* pushed on slowly */
        {{1.0, 3.0}, {0.0, 2.4}, {-6.0, 0.3}, {1.0, 1.5}},  /* spun back */
    };
    lay_out(name, cut, 0.0);
    r->name = name;
    for (int h = -1; h < HANDS; h++) {
        struct deck d;
        memset(&d, 0, sizeof d);
        d.dec = dvs_decoder_create(RATE, DVS_MODE_OFF, NULL, 1, NULL); /* only one()'s sound is wanted */
        d.at = h < 0 ? 20.0 : 26.0 + 2.3 * h; d.v = 1.0; d.rng = 9u;
        d.hp = 1.0 / (1.0 + 2 * M_PI * in->bass / RATE); d.lpk = 1.0 - exp(-2 * M_PI * in->treble / RATE);
        dvs_motion_coef_set(&d.k, RATE, 0);
        if (h < 0) cut_it(&r->plays, &d, in, plays, 1);
        else cut_it(&r->hand[h], &d, in, hands[h], h ? 4 : 3);
        dvs_decoder_destroy(d.dec);
    }
}

static void silence(struct dvs_decoder *dec, dvs_state_t *st, double seconds) {
    static int16_t none[BLOCK * 2];
    for (int b = 0; b < (int)(seconds * RATE / BLOCK); b++) {
        for (int i = 0; i < BLOCK * 2; i++) none[i] = (int16_t)(chance() * 3.0 - 1.0);
        dvs_decoder_process(dec, none, BLOCK, st);
    }
}

static int enough; /* and then no more of it is played */
/* When the place is right for a tenth of a second, in s after block `from`; -1: not at all. */
static double hear(struct dvs_decoder *dec, dvs_state_t *st, const struct record *r, const struct sound *s, int first, int blocks, int from) {
    int right = 0;
    double when = -1.0;
    for (int b = first; b < first + blocks && b < s->blocks; b++) {
        dvs_decoder_process(dec, s->pcm + (size_t)b * BLOCK * 2u, BLOCK, st);
        if (b < from) continue;
        right = st->locked && fabs(st->position_ms - s->at[b]) < 30.0 && !strcmp(st->profile, r->name) ? right + 1 : 0;
        if (right == 17 && when < 0.0) when = (double)(b - 16 - from) * BLOCK / RATE;
        if (enough && right == 60) break;
    }
    return when;
}

/* One record that nobody touches, with clicks on it: the deck's own movement, as the hook takes it from the signal, and its place at the end. */
static int dusty(const struct record *r, int times) {
    int lost = 0, wrong = 0, away = 0, blocks = 0;
    for (int run = 0; run < times; run++) {
        struct dvs_decoder *dec = dvs_decoder_create(RATE, DVS_MODE_AUTO, NULL, 1, NULL);
        struct dvs_motion m;
        struct dvs_motion_coef k;
        struct dvs_curve cv;
        dvs_state_t st;
        memset(&m, 0, sizeof m); memset(&k, 0, sizeof k); memset(&cv, 0, sizeof cv); memset(&st, 0, sizeof st);
        dvs_motion_coef_set(&k, RATE, 0); dvs_curve_set(&cv, RATE);
        const int first = (int)(chance() * 300), last = r->plays.blocks - RATE / BLOCK / 2; /* the last half second is clean */
        long next = (long)(RATE * (1.5 + chance())), left = 0;
        double went = 0.0, was = 0.0;
        int since = 0, right = 0, peak = 0;
        for (int i = 0; i < 20000; i++) if (abs(r->plays.pcm[i]) > peak) peak = abs(r->plays.pcm[i]);
        for (int b = first; b < r->plays.blocks; b++) {
            int16_t x[BLOCK * 2];
            memcpy(x, r->plays.pcm + (size_t)b * BLOCK * 2u, sizeof x);
            if (cv.dull != st.dull) dvs_curve_dull(&cv, st.dull);
            for (int i = 0; i < BLOCK; i++) {
                if (--next <= 0) { left = (long)(RATE * (0.005 + 0.005 * chance())); next = left + (long)(RATE * (0.5 + chance())); }
                float f[2];
                for (unsigned c = 0; c < 2; c++) {
                    if (left > 0 && b < last) x[i * 2 + (int)c] = (int16_t)((chance() - 0.5) * 3.0 * peak);
                    f[c] = DVS_CURVE_LIFT * x[i * 2 + (int)c];
                    if (st.carrier_hz && st.curve) f[c] = dvs_curve_sample(&cv, c, f[c]);
                }
                left -= left > 0;
                if (st.carrier_hz && k.carrier != st.carrier_hz) { dvs_motion_coef_set(&k, RATE, st.carrier_hz); dvs_motion_stand(&m); }
                went += dvs_motion_sample(&m, &k, f[0], f[1]) * (st.carrier_hz < 0 ? -1.0 : 1.0);
            }
            dvs_decoder_process(dec, x, BLOCK, &st);
            right = st.locked && fabs(st.position_ms - r->plays.at[b]) < 30.0 && !strcmp(st.profile, r->name);
            if (b - first < RATE / BLOCK) { was = went; continue; }
            away += !right; blocks++;
            if (++since == 43) { wrong += (went - was) / tone_of(r->name) < 0.5 * 43 * BLOCK / RATE; was = went; since = 0; } /* a quarter of a second: half of the way at least */
        }
        lost += !right;
        if (says && !right) printf("  %s with dust, run %d: lost at the end (curve %d turned %d)\n", r->name, run, st.curve, st.turned);
        dvs_decoder_destroy(dec);
    }
    printf("%s with clicks: lost at the end %d of %d times; place known in %.1f %% of the time; %d quarters of a second not forwards\n", r->name, lost, times, 100.0 - 100.0 * away / blocks, wrong);
    return lost || wrong;
}

/* What a turntable does, from one speed to the next in a straight line. `other`: a Traktor MK2 is read without the curve. */
static int powered(const struct record *r, const struct input *in, int other) {
    static const struct { const char *what; int n; double way[5][2]; } ways[] = {
        {"off, stands after 3 s", 5, {{1, 3}, {0, 3}, {0, 1.5}, {1, 1}, {1, 2}}},
        {"off, stands after 8 s", 5, {{1, 3}, {0, 8}, {0, 0.5}, {1, 3}, {1, 2}}},
        {"off, stands after 20 s", 5, {{1, 3}, {0, 20}, {0, 3}, {1, 8}, {1, 2}}},
        {"78 rpm", 5, {{1, 3}, {2.34, 0.5}, {2.34, 4}, {1, 0.5}, {1, 2}}},
        {"held at 0.3", 5, {{1, 3}, {0.3, 0.2}, {0.3, 5}, {1, 0.2}, {1, 2}}},
        {"drawn back at 0.5", 5, {{1, 3}, {-0.5, 0.3}, {-0.5, 6}, {1, 0.3}, {1, 2}}},
    };
    int bad = 0;
    lay_out(r->name, cut, 0.0);
    for (unsigned w = 0; w < sizeof ways / sizeof *ways; w++) {
        struct deck d;
        dvs_state_t st;
        struct dvs_decoder *dec = dvs_decoder_create(RATE, DVS_MODE_AUTO, NULL, 1, NULL);
        memset(&d, 0, sizeof d); memset(&st, 0, sizeof st);
        d.dec = dvs_decoder_create(RATE, DVS_MODE_OFF, NULL, 1, NULL); /* only one()'s sound is wanted */
        d.at = 20.0; d.v = 1.0; d.rng = 9u;
        d.hp = 1.0 / (1.0 + 2 * M_PI * in->bass / RATE); d.lpk = 1.0 - exp(-2 * M_PI * in->treble / RATE);
        dvs_motion_coef_set(&d.k, RATE, 0);
        int blocks = 0, gone = 0, changed = 0, turned = 0, cv = 0;
        for (int i = 0; i < ways[w].n; i++) {
            const long steps = (long)(ways[w].way[i][1] * RATE);
            const double from = d.v;
            for (long k = 0; k < steps; k++) {
                d.v = from + (ways[w].way[i][0] - from) * (double)k / (double)steps;
                one(&d, in, d.v);
                if (d.fill) continue;
                if (++blocks == RATE / BLOCK && other) dec->state.curve = dec->curve = false;
                dvs_decoder_process(dec, d.block, BLOCK, &st);
                if (blocks < 2 * RATE / BLOCK) { turned = st.turned; cv = st.curve; continue; }
                gone += !st.carrier_hz;
                changed += st.turned != turned || st.curve != cv;
                turned = st.turned; cv = st.curve;
            }
        }
        const int right = st.locked && fabs(st.position_ms - d.at * 1000.0) < 30.0 && !strcmp(st.profile, r->name);
        if (gone || changed || !right) {
            bad++;
            printf("  %s%s, %s: gone for %d blocks, listened to in another way %d times, at the end %s\n", r->name, other ? " without the curve" : "", ways[w].what, gone, changed, right ? "right" : "not placed");
        }
        dvs_decoder_destroy(d.dec); dvs_decoder_destroy(dec);
    }
    printf("%s%s, a turntable switched off, 78 rpm, held, drawn back: %d of %d times not followed all the way\n", r->name, other ? " without the curve" : "", bad, (int)(sizeof ways / sizeof *ways));
    return bad;
}

/* Every belief there is, and then the needle comes down on each record. */
static int beliefs(const struct record *r, int records, int every) {
    int late = 0, all = 0, never = 0, long_ = 0, coils = 0;
    double longest = 0.0, sum = 0.0;
    for (int before = 0; before < records; before++) for (int now = 0; now < records; now++) for (int belief = 0; belief < 8; belief++) {
        if ((before + now + belief) % every) continue;
        struct dvs_decoder *dec = dvs_decoder_create(RATE, DVS_MODE_AUTO, NULL, 1, NULL);
        dvs_state_t st;
        hear(dec, &st, &r[before], &r[before].plays, 200, 500, 200);
        dec->state.curve = dec->curve = belief & 1; dec->turned = belief >> 1 & 1; dec->swapped_lr ^= belief >> 2 & 1;
        dec->treble.times = belief & 2 ? 12.0 : 0.0; dec->state.dull = belief & 2 ? 15 : 0; dvs_curve_dull(&dec->riaa, dec->state.dull); /* and a coil that takes most of the treble */
        look_again(dec);
        silence(dec, &st, 1.2);
        enough = 1;
        const double when = hear(dec, &st, &r[now], &r[now].plays, 400 + 37 * belief, 2400, 400 + 37 * belief);
        enough = 0;
        all++;
        never += when < 0.0;
        long_ += when > 4.0;
        late += when < 0.0 || when > 11.5; /* what seems to run backwards, or unevenly, is given eight seconds: a hand may do that */
        if (when >= 0.0) {
            hear(dec, &st, &r[now], &r[now].plays, 900, 60, 900);
            coils += st.dull != 0; /* none of these records lacks any treble */
        }
        if (when > longest) longest = when;
        sum += when < 0.0 ? 14.0 : when;
        if (says && (when < 0.0 || when > 2.0)) printf("  %s after %s, believed curve %d turned %d exchanged %d: %.2f s\n", r[now].name, r[before].name, belief & 1, belief >> 1 & 1, belief >> 2 & 1, when);
        dvs_decoder_destroy(dec);
    }
    printf("%s and the others, every wrong belief, %d times: %d not read again in 14 s, %d after more than 4 s, %.2f s on average, %.2f s at most\n",
           r[2].name, all, never, long_, sum / all, longest);
    if (coils) printf("FAIL: %d times it is still believed that a coil takes the treble\n", coils);
    return late + coils;
}

static int of_two_makers(const char *const names[4], int changes, uint32_t seed) {
    struct record r[4];
    struct input in = microphones(6.0);
    in.raw = 1;
    memset(r, 0, sizeof r);
    cut_n = (size_t)(LONG * FINE);
    for (int c = 0; c < 2; c++) if (!(cut[0][c] = malloc(cut_n * sizeof(float))) || !(cut[1][c] = malloc(cut_n * sizeof(float)))) return 2;
    sieves();
    for (int i = 0; i < 4; i++) load(&r[i], names[i], &in);
    dice = seed;
    struct dvs_decoder *dec = dvs_decoder_create(RATE, DVS_MODE_AUTO, NULL, 1, NULL);
    dvs_state_t st;
    for (int i = 0; i < 4; i++) /* one more deck for each record: its table then stays, and is not built again for every change */
        if (hear(dvs_decoder_create(RATE, DVS_MODE_EXACT, names[i], 1, NULL), &st, &r[i], &r[i].plays, 0, 300, 0) < 0.0) {
            printf("%s: not read\n", names[i]);
            return 2;
        }
    int lost = 0, stays = 0, without = 0;
    double longest = 0.0;
    const double sec = (double)RATE / BLOCK;
    for (int n = 0; n <= changes; n++) {
        const struct record *now = &r[(n & 1) * 2 + (chance() < 0.5)];
        const double plays = n & 1 ? 1.7 : 2.5 + 2.5 * chance();
        const int first = (int)((PLAYS - plays - 0.1) * chance() * sec);
        const double when = hear(dec, &st, now, &now->plays, first, (int)(plays * sec), first);
        if (n && (when < 0.0 || when > 1.5)) {
            lost++;
            silence(dec, &st, 1.5);
            const double again = hear(dec, &st, now, &now->plays, 100, (int)(5.0 * sec), 100);
            if (says) printf("  change %d, %s: %.2f s, and with the needle put down again %.2f s (curve %d turned %d swapped %d)\n", n, now->name, when, again, st.curve, st.turned, st.swapped_lr);
            if (again < 0.0) { stays++; dvs_decoder_reset(dec); }
        } else if (n && when > longest) longest = when;
        without += !(n & 1) && !st.curve;
        silence(dec, &st, 1.1 + 2.0 * chance());
    }
    printf("%s %s and %s %s: %d of %d changes not known within 1.5 s (%d of them not at all), the others within %.2f s; Traktor read without the curve %d times\n",
           names[0], names[1], names[2], names[3], lost, changes, stays, longest, without);
    /* A quick hand: the needle is up for a third of a second only, or little more. */
    int quick = 0;
    longest = 0.0;
    for (int n = 0; n < changes / 3; n++) {
        const struct record *now = &r[(n & 1) * 2 + (chance() < 0.5)];
        const double plays = 2.0 + 2.0 * chance();
        const int first = (int)((PLAYS - plays - 0.1) * chance() * sec);
        const double when = hear(dec, &st, now, &now->plays, first, (int)(plays * sec), first);
        if (n && (when < 0.0 || when > 1.5)) {
            quick++;
            if (says) printf("  quick change %d, %s: %.2f s (curve %d turned %d swapped %d)\n", n, now->name, when, st.curve, st.turned, st.swapped_lr);
        } else if (n && when > longest) longest = when;
        silence(dec, &st, 0.3 + 0.3 * chance());
    }
    printf("%s and %s, the needle up for 0.3 to 0.6 s: %d of %d not known within 1.5 s, the others within %.2f s\n", names[0], names[2], quick, changes / 3, longest);
    int late = 0, all = 0;
    without = 0;
    double worst[HANDS] = {0}, sum = 0.0;
    dvs_decoder_reset(dec);
    for (int k = 0; k < 4; k++)
        for (int n = 0; n < changes / 7; n++) {
            if (!n) dvs_decoder_reset(dec); /* one maker's records here */
            const int h = n % HANDS;
            const struct sound *s = &r[k ^ (n / HANDS % 3 == 2)].hand[h]; /* side B now and then */
            const struct record *now = &r[k ^ (n / HANDS % 3 == 2)];
            if (now->name[8] == 'm' && n / HANDS % 2 == 0) { /* a Traktor MK2 can be read without the curve as well, and may be believed to come from a preamp */
                dvs_decoder_reset(dec);
                hear(dec, &st, now, &now->plays, (int)((PLAYS - 3.0) * chance() * sec), (int)(1.0 * sec), 0);
                dec->state.curve = dec->curve = false;
                hear(dec, &st, now, &now->plays, (int)((PLAYS - 3.0) * chance() * sec), (int)(0.5 * sec), 0);
            }
            without += !st.curve;
            const double when = hear(dec, &st, now, s, 0, s->blocks, s->free);
            all++;
            sum += when < 0.0 ? 1.5 : when;
            if ((when < 0.0 ? 9.0 : when) > worst[h]) worst[h] = when < 0.0 ? 9.0 : when;
            if (when < 0.0 || when > 0.35) { late++; if (says) printf("  %s, hand %d: %.2f s after it was let go (curve %d turned %d)\n", now->name, h, when, st.curve, st.turned); }
            silence(dec, &st, 0.4 + 1.5 * chance());
        }
    const bool brief = changes < 200;
    int bad = 0;
    for (int i = 0; i < 4; i++) if (!brief || i % 2 == 0) bad |= dusty(&r[i], brief ? 1 : 10);
    bad |= beliefs(r, 4, brief ? 8 : 1);
    const int side = (int)(seed % 4u); /* one maker's Traktor MK2 is enough of them */
    for (int i = 0; i < 4; i++) if ((i > 1 && !brief) || i == side) bad |= powered(&r[i], &in, 0);
    if (side < 2) bad |= powered(&r[side], &in, 1);
    printf("%s and %s held by a hand: %d of %d late (%d without the curve), %.3f s on average, at most let go %.2f, drawn back %.2f, slowly %.2f, pushed %.2f, spun back %.2f s\n",
           names[0], names[2], late, all, without, sum / all, worst[0], worst[1], worst[2], worst[3], worst[4]);
    fflush(stdout);
    return lost || quick || late || bad;
}

int main(int argc, char **argv) {
    static const char *const names[4][4] = {{"traktor_mk2_a", "traktor_mk2_b", "serato_2a", "serato_2b"},
        {"traktor_mk2_a", "traktor_mk2_b", "pioneer_a", "pioneer_b"}, {"traktor_mk2_a", "traktor_mk2_b", "traktor_a", "traktor_b"},
        {"traktor_mk2_a", "traktor_mk2_b", "mixvibes_v2", "algoriddim_a"}};
    const int changes = argc > 1 ? atoi(argv[1]) : 350;
    const uint32_t seed = argc > 2 ? (uint32_t)atoi(argv[2]) : 1u;
    int bad = 0, how;
    says = argc > 3;
    int runs = 0;
    for (int i = 0; i < 4; i++)
        if (changes >= 200 || i % 3 == 0) {
            runs++;
            if (!fork()) exit(of_two_makers(names[i], changes, seed + (uint32_t)i));
        }
    for (int i = 0; i < runs; i++) bad += wait(&how) < 0 || how != 0;
    printf(bad ? "FAIL: test_dvs_change (%d changes)\n" : "PASS: test_dvs_change (%d changes of record)\n", runs * changes);
    return bad != 0;
}
