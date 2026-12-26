/*
 * EngineX OS — Key Lock on a deck that a record drives (#333)
 *
 * A deck that follows a record is a deck whose platter a hand holds: the hook moves it sample by sample, and like any scratch it sounds as fast as it goes. That
 * stays so. Engine's time stretcher sits behind that movement and could hold the key all the same, but it is told, like every part of the player, that a
 * scratch is going on, and rests. While Key Lock is on and the record runs forwards at an even speed, it is told that the scratch is over, and how fast the record
 * runs; the moment the record does anything else it is told that a scratch goes on, in the same block. Nobody else is told anything: for
 * PLAY, CUE, hot cues, LOAD, loops and all the rest it is a held deck, as without Key Lock, and where it is on its record is not touched.
 *
 *   rests -> holds the key    0.5 s of even running, between half and 1.8 times the speed
 *   holds the key -> rests    the record is 7 % away from the speed it had, over 1.5 ms: no slider and no finger that pushes the record along to match two
 *                             songs is that quick, and a hand that takes it is there after some 10 ms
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
#define DVS_RUN_NEAR 0.003           /* the stretcher is told a new speed when the record is this far from the last one, 5 cents, */
#define DVS_RUN_CALM 1.0             /* and goes along until it has been near its mean for so long, s */

struct dvs_run {
    int free;                        /* the record runs, and its deck keeps the key */
    double fast, slow;               /* the record's speed over 20 ms and over 0.25 s; 1 = as it was cut */
    double even;                     /* s for which the two agree */
    double key;                      /* and over 60 ms */
    double told, calm;               /* the speed by which the stretcher corrects the key, and for how long it has been right, s */
};

/* The deck is not on the record any more. */
static inline void dvs_run_reset(struct dvs_run *r) {
    r->free = 0;
    r->fast = r->slow = r->even = r->key = r->told = r->calm = 0.0;
}

/* A block of n samples in which the record moved by v[], in platter degrees. may: Key Lock is on. Returns whether the deck keeps the key in this block. */
static inline int dvs_run_block(struct dvs_run *r, const double *v, uint32_t n, double rate, int may) {
    const double dt = (double)n / rate, per = rate / 200.0; /* 200 degrees a second at 33 1/3 rpm */
    double moved = 0.0, bit = 0.0, off = 0.0;
    for (uint32_t i = 0u; i < n; i++) {
        moved += v[i];
        bit += v[i];
        if ((i + 1u) % DVS_RUN_BIT == 0u) {
            double d = bit * per / (double)DVS_RUN_BIT - r->slow;
            if (d < 0.0) d = -d;
            if (d > off) off = d;
            bit = 0.0;
        }
    }
    const double speed = moved * per / (double)n;
    r->fast += (speed - r->fast) * (dt / (dt + 0.02));
    r->slow += (speed - r->slow) * (dt / (dt + 0.25));
    r->key += (speed - r->key) * (dt / (dt + 0.06));
    const double apart = r->fast - r->slow, few = DVS_RUN_EVEN * r->slow;
    const int within = r->slow > DVS_RUN_SLOWEST && r->slow < DVS_RUN_FASTEST;
    r->even = within && apart < few && apart > -few ? r->even + dt : 0.0;
    if (r->free) {
        if (!may || !within || off > DVS_RUN_HAND) {
            r->free = 0;
            r->even = 0.0;
        }
    } else {
        if (apart > 0.05 || apart < -0.05) r->slow = r->fast; /* a hand: begin anew */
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
