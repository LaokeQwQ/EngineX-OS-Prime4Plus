/*
 * EngineX OS — why a deck does not follow its record although something arrives on its input (#506)
 *
 * A PRIME 4 owner's Deck 4 stood for nine minutes beside a turning control record, and neither the unit nor its log could say why. A record is read from both
 * sides of the groove: with one side gone (the contact of a needle, a headshell or a plug) it is a tone like any other. Here is what a deck's input is like for as
 * long as no place is read from it: one side is silent, a control record that is not recognised, or sound that is none.
 *
 * Off the audio thread, in enginex-dvsd. No I/O in here.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#ifndef ENGINEX_DVS_WHY_H
#define ENGINEX_DVS_WHY_H

#include <math.h>
#include <stdbool.h>
#include <stdint.h>
#include <string.h>

enum {
    DVS_WHY_NOTHING = 0,
    DVS_WHY_LEFT,   /* only the left side of the record arrives */
    DVS_WHY_RIGHT,
    DVS_WHY_RECORD, /* a control record, and it is not recognised: another maker's than the one chosen, a worn one, a dirty needle */
    DVS_WHY_SOUND,  /* sound, and no control record in it */
    DVS_WHY_KINDS
};

#define DVS_WHY_SIDE 4u    /* half seconds in a row with one side silent, */
#define DVS_WHY_BOTH 8u    /* with both and a record nobody knows, */
#define DVS_WHY_KNOWN 16u  /* or one that is known and cannot be read: dust takes it for a moment only */
#define DVS_WHY_HAND 40u   /* and so many of sound that is none, after a record that is known: a hand on it is read less, but never so long */
#define DVS_WHY_KEEP 20u   /* and so many of silence before the last word is taken back: the needle is up, and the DJ looks at the screen */

struct dvs_why {
    float sl, sr, l[2], r[2], dl, dr; /* points of 0.09 ms, compared over two of them (dvs_pair_listen, dvs_rt.h): hum and rumble count for little */
    unsigned n;
    float turn, all, pl, pr, points;
    double ql, qr;                    /* and the plain level, for the log */
    uint32_t frames, read;            /* of this half second, and those of them in which the place was read */
    uint8_t side, one, both, steady, quiet; /* half seconds in a row: which side alone (DVS_WHY_LEFT, _RIGHT) and how many; with both; of these with a record's steady turn */
    uint8_t word;                     /* DVS_WHY_* */
    float db[2];                      /* left and right in the last one that was heard */
};

/* One block of the deck's input. locked: its place is read; known: a record has been recognised there. Returns 1 when the word is another one now. */
static inline int dvs_why_hear(struct dvs_why *w, const int16_t *pcm, uint32_t frames, unsigned rate, bool locked, bool known) {
    const unsigned per = rate >= 80000u ? 8u : 4u;
    const uint8_t before = w->word;
    if (!frames || !rate) return 0;
    for (uint32_t i = 0u; i < frames; i++) {
        const float a = (float)pcm[i * 2u], b = (float)pcm[i * 2u + 1u];
        w->ql += (double)a * a;
        w->qr += (double)b * b;
        w->sl += a;
        w->sr += b;
        if (++w->n < per) continue;
        const float l = w->sl / (float)per, r = w->sr / (float)per, dl = l - w->l[1], dr = r - w->r[1], c = dl * w->dr - dr * w->dl;
        w->turn += c;
        w->all += c < 0.0f ? -c : c;
        w->pl += dl * dl;
        w->pr += dr * dr;
        w->points += 1.0f;
        w->l[1] = w->l[0]; w->r[1] = w->r[0];
        w->l[0] = l; w->r[0] = r;
        w->dl = dl; w->dr = dr;
        w->sl = w->sr = 0.0f;
        w->n = 0u;
    }
    w->frames += frames;
    if (locked) w->read += frames;
    if (w->frames < rate / 2u) return 0;
    const bool loud = w->pl + w->pr > 60000.0f * w->points; /* a tone of 1 kHz with 230 of 32768 steps, 320 when it is on one side only: a needle gives thousands, one on a
                                                              * microphone input hundreds. Mains hum has to be a sixth of a record to count as much */
    if (w->read * 4u >= w->frames) {
        w->one = w->both = w->steady = w->quiet = 0u;
        w->word = DVS_WHY_NOTHING;
    } else if (!loud) {
        w->one = w->both = w->steady = 0u;
        if (w->quiet < DVS_WHY_KEEP && ++w->quiet == DVS_WHY_KEEP) w->word = DVS_WHY_NOTHING;
    } else {
        const uint8_t alone = w->pr <= 0.03f * w->pl ? DVS_WHY_LEFT : w->pl <= 0.03f * w->pr ? DVS_WHY_RIGHT : DVS_WHY_NOTHING; /* 15 dB */
        w->quiet = 0u;
        w->db[0] = 4.3429448f * logf((float)(w->ql / w->frames / (32768.0 * 32768.0)) + 1e-9f); /* decibels, 10 log10; not log10f: a new glibc has a new one, */
        w->db[1] = 4.3429448f * logf((float)(w->qr / w->frames / (32768.0 * 32768.0)) + 1e-9f); /* which the units' older glibc does not know */
        if (alone) {
            w->both = w->steady = 0u;
            w->one = alone == w->side && w->one ? (uint8_t)(w->one + (w->one < 255u)) : 1u;
            w->side = alone;
            if (w->one >= DVS_WHY_SIDE) w->word = alone;
        } else {
            const float turn = w->turn < 0.0f ? -w->turn : w->turn;
            w->one = 0u;
            if (w->both >= 80u) { w->both /= 2u; w->steady /= 2u; }
            w->both++;
            if (turn > 0.7f * w->all) w->steady++;
            if (w->word == DVS_WHY_LEFT || w->word == DVS_WHY_RIGHT) w->word = DVS_WHY_NOTHING; /* the other side is back */
            if (w->steady * 2u > w->both) {
                if (w->both >= (known ? DVS_WHY_KNOWN : DVS_WHY_BOTH)) w->word = DVS_WHY_RECORD;
            } else if (w->both >= (known ? DVS_WHY_HAND : DVS_WHY_BOTH)) {
                w->word = DVS_WHY_SOUND;
            }
        }
    }
    w->turn = w->all = w->pl = w->pr = w->points = 0.0f;
    w->ql = w->qr = 0.0;
    w->frames = w->read = 0u;
    return w->word != before;
}

#endif /* ENGINEX_DVS_WHY_H */
