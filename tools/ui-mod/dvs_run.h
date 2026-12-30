/*
 * EngineX OS — Key Lock on a deck that a record drives (#333)
 *
 * A deck that follows a record is a deck whose platter a hand holds: the hook moves it sample by sample, and like any scratch it sounds as fast as it goes. That
 * stays so. Engine's time stretcher sits behind that movement and could hold the key all the same, but it is told, like every part of the player, that a
 * scratch is going on, and rests. While Key Lock is on and the record runs forwards at an even speed, it is told that the scratch is over, and how fast the record
 * runs; the moment the record does anything else it is told that a scratch goes on, in the same block. Nobody else is told anything: for
 * PLAY, CUE, hot cues, LOAD, loops and all the rest it is a held deck, as without Key Lock, and where it is on its record is not touched.
 *
 *   rests -> holds the key    0.5 s of even running, between half and 1.8 times the speed; and a motor that is off or on changes the speed evenly as well
 *   holds the key -> rests    a hand: the record is 7 % away from the speed it had, looked at over 1.5 ms, and stays away: for 7 ms, or until it is 2.4 ms of the record
 *                             from where it would be. No slider and no finger that pushes the record along to match two songs is that quick
 *
 * Dust, a pop or a lost block of sound is no hand (#506). It makes the tone's angle jump, by one or two periods of the tone as a rule, and the deck jumps after it: twice the
 * speed, but only for 3 to 6 ms, and then it runs as before. Until r10 that was taken for a hand, and the key was gone for half a second. A pop that goes on for longer is still
 * let through, but no hand comes, goes and leaves the record at its old speed within a tenth of a second: then the key is back at once. What a click does to the
 * speed is kept out of the means as well, or the stretcher would be told a wrong speed for a while.
 * With its motor off a record runs down evenly, 12 s from full speed to a stand, and keeps its key until half the speed (#333). "Its old speed" is then the one it would have
 * by now. Until r10 one pop on the way took the key for the rest of it: a record that becomes slower did not count as one that runs evenly.
 *
 * Audio thread: no allocation, lock, wait, I/O or libc call. Original EngineX code.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#ifndef ENGINEX_DVS_RUN_H
#define ENGINEX_DVS_RUN_H

#include <stdint.h>

#define DVS_RUN_EVEN 0.01            /* the speed over 20 ms against that over a quarter of a second */
#define DVS_RUN_AFTER 0.5            /* s of it */
#define DVS_RUN_SLOWEST 0.5
#define DVS_RUN_FASTEST 1.8
#define DVS_RUN_HAND 0.07
#define DVS_RUN_BIT 64u              /* samples: 1.5 ms */
#define DVS_RUN_STAYS 0.007          /* s: a hand is still there, a click is over */
#define DVS_RUN_WAY 0.0024           /* s of the record: two periods of a Serato record's tone are 2.0 */
#define DVS_RUN_SOON 0.1             /* s: so soon after it was let go the key may come back at once, */
#define DVS_RUN_SAME 0.015           /* when the record runs as before, to this much, */
#define DVS_RUN_AGAIN 0.012          /* for so long, s */
#define DVS_RUN_COAST 0.16           /* 1/s: a motor that is off or on takes 6 s and more. A hand that brakes as slowly is not known as one either: it is less than 7 % within 0.25 s */
#define DVS_RUN_NEAR 0.003           /* the stretcher is told a new speed when the record is this far from the last one, 5 cents, */
#define DVS_RUN_CALM 1.0             /* and goes along until it has been near its mean for so long, s */

#define DVS_RUN_COUNT(n) __atomic_store_n(&(n), (n) + 1u, __ATOMIC_RELAXED) /* the audio thread counts, the log reads */

/* Is a hand on the record? */
struct dvs_hand {
    double bit;                      /* the movement since the last look, */
    uint32_t at;                     /* and the samples of it */
    double away, way;                /* 7 % off for so long, s, and by so much of the record, s */
    double lead;                     /* and by so much in that sound block before it was 7 % */
    uint32_t clicks;                 /* how often it was over before it was a hand */
};

struct dvs_run {
    int free;                        /* the record runs, and its deck keeps the key */
    double fast, slow;               /* the record's speed over 20 ms and over 0.25 s; 1 = as it was cut */
    double even;                     /* s for which the two agree */
    double key;                      /* and over 60 ms */
    double told, calm;               /* the speed by which the stretcher corrects the key, and for how long it has been right, s */
    double coast, rate;              /* by how much the speed changes in a second, as a mean; and as it was before a hand */
    double had, since, near;         /* a hand: the speed before it, s since then, and s for which that speed is back, or the one the record would have by now */
    struct dvs_hand hand;
    uint32_t hands, wrong, gone;     /* how often the key was let go of for one; how often that was none; and how often the deck was off its record */
};

/* How fast the speed changes, from its means over 20 ms and 0.25 s: when it changes evenly they are 0.23 s apart. */
static inline double dvs_run_coasts(double coast, double apart, double dt) { return coast + (apart / 0.23 - coast) * (dt / (dt + 0.25)); }
static inline double dvs_run_motor(double coast) { return coast < DVS_RUN_COAST && coast > -DVS_RUN_COAST ? coast : 0.0; }
static inline int dvs_run_even(double coast, double apart, double speed) {
    const double beside = apart - 0.23 * dvs_run_motor(coast), few = DVS_RUN_EVEN * speed;
    return beside < few && beside > -few;
}

static inline void dvs_hand_reset(struct dvs_hand *h) {
    h->bit = h->away = h->way = h->lead = 0.0;
    h->at = 0u;
}

/* A block of n samples in which the record moved by v[], in platter degrees; it had the speed `mean`. Returns whether a hand is on it. *speed: its speed in this block
 * without what may be a click; *before: s of the record by which it was away from where it would be when this block began. */
static inline int dvs_hand_block(struct dvs_hand *h, const double *v, uint32_t n, double rate, double mean, double *speed, double *before) {
    const double per = rate / 200.0, dt = (double)DVS_RUN_BIT / rate; /* 200 degrees a second at 33 1/3 rpm */
    double moved = 0.0, slight = 0.0;
    int hand = 0;
    *before = h->way + h->lead + h->bit / 200.0 - mean * (double)h->at / rate;
    for (uint32_t i = 0u; i < n; i++) {
        moved += v[i];
        h->bit += v[i];
        if (++h->at < DVS_RUN_BIT) continue;
        const double d = h->bit * per / (double)DVS_RUN_BIT - mean;
        h->bit = 0.0;
        h->at = 0u;
        if ((d <= DVS_RUN_HAND && d >= -DVS_RUN_HAND) || (d < 0.0 ? h->way > 0.0 : h->way < 0.0)) {
            if (h->away > 0.0 && !hand) DVS_RUN_COUNT(h->clicks);
            h->away = h->way = h->lead = 0.0;
        }
        if (d <= DVS_RUN_HAND && d >= -DVS_RUN_HAND) {
            slight += d * dt;
            continue;
        }
        if (h->away == 0.0 && !hand) {
            h->lead = slight;
            if (i >= DVS_RUN_BIT) *before = 0.0; /* it begins in this block */
        }
        moved -= d * (double)DVS_RUN_BIT / per;
        h->away += dt;
        h->way += d * dt;
        if (h->away > DVS_RUN_STAYS || h->way > DVS_RUN_WAY || h->way < -DVS_RUN_WAY) hand = 1;
    }
    *speed = moved * per / (double)n;
    return hand;
}

/* The deck is not on the record any more. */
static inline void dvs_run_reset(struct dvs_run *r) {
    if (r->free) DVS_RUN_COUNT(r->gone);
    r->free = 0;
    r->fast = r->slow = r->even = r->key = r->told = r->calm = r->coast = r->rate = 0.0;
    r->had = r->since = r->near = 0.0;
    dvs_hand_reset(&r->hand);
}

/* A block of n samples in which the record moved by v[], in platter degrees. may: Key Lock is on. Returns whether the deck keeps the key in this block. */
static inline int dvs_run_block(struct dvs_run *r, const double *v, uint32_t n, double rate, int may) {
    const double dt = (double)n / rate;
    double speed = 0.0, before;
    int hand = 0;
    if (r->free) {
        hand = dvs_hand_block(&r->hand, v, n, rate, r->slow, &speed, &before);
    } else {
        for (uint32_t i = 0u; i < n; i++) speed += v[i];
        speed *= rate / 200.0 / (double)n; /* 200 degrees a second at 33 1/3 rpm */
    }
    r->fast += (speed - r->fast) * (dt / (dt + 0.02));
    r->slow += (speed - r->slow) * (dt / (dt + 0.25));
    r->key += (speed - r->key) * (dt / (dt + 0.06));
    const double apart = r->fast - r->slow;
    r->coast = dvs_run_coasts(r->coast, apart, dt);
    const int within = r->slow > DVS_RUN_SLOWEST && r->slow < DVS_RUN_FASTEST;
    r->even = within && dvs_run_even(r->coast, apart, r->slow) ? r->even + dt : 0.0;
    if (r->free) {
        if (!may || !within || hand) {
            r->free = 0;
            r->even = 0.0;
            r->rate = dvs_run_motor(r->coast);
            r->had = may && within ? r->slow : 0.0;
            r->since = r->near = 0.0;
            if (hand) DVS_RUN_COUNT(r->hands);
            dvs_hand_reset(&r->hand);
        }
    } else {
        if (apart > 0.05 || apart < -0.05) { /* a hand: begin anew */
            r->slow = r->fast;
            r->coast = 0.0;
        }
        if (r->had > 0.0) {
            r->since += dt;
            const double off = speed - r->had, by_now = off - r->rate * (0.25 + r->since);
            const int same = off < DVS_RUN_SAME && off > -DVS_RUN_SAME;
            r->near = same || (by_now < DVS_RUN_SAME && by_now > -DVS_RUN_SAME) ? r->near + dt : 0.0;
            if (r->near >= DVS_RUN_AGAIN) { /* it was no hand: as if nothing had been */
                r->even = DVS_RUN_AFTER;
                r->coast = same ? 0.0 : r->rate;
                r->slow = r->had + r->coast * r->since;
                r->fast = r->slow + 0.23 * r->coast;
                r->key = r->slow + 0.19 * r->coast;
                DVS_RUN_COUNT(r->wrong);
            }
            if (r->near >= DVS_RUN_AGAIN || r->since >= DVS_RUN_SOON) r->had = 0.0;
        }
        if (may && r->even >= DVS_RUN_AFTER) {
            r->free = 1;
            r->told = r->slow;
            r->calm = DVS_RUN_CALM;
        }
    }
    if (r->free) {                   /* the stretcher sounds best with a speed that stands, and no record's does: it swings with every turn */
        const double from = r->calm < DVS_RUN_CALM ? r->slow : r->told, beside = r->key - from;
        r->calm = beside < DVS_RUN_NEAR && beside > -DVS_RUN_NEAR ? r->calm + dt : 0.0;
        if (r->calm < DVS_RUN_CALM) r->told = r->key;
        else if (r->calm - dt < DVS_RUN_CALM) r->told = r->slow;
    }
    return r->free;
}

#endif /* ENGINEX_DVS_RUN_H */
