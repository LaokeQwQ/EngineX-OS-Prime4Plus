/*
 * EngineX OS — SLIP and loop rolls on a deck that a record drives (#506)
 *
 * Engine has a part of its own for this (SlipModeModifier): a second position that goes on while a loop roll, a held cue or a scratch goes on, and to which the
 * deck returns afterwards. On a deck that follows a record it rests, for two reasons: PLAY is off, so for it the deck does not play; and the deck is held for as
 * long as the record turns, so for it one single scratch never ends. This header says what is true instead, block by block: how fast the song would go on, and
 * whether a hand is on the record.
 *
 *   no hand -> a hand    the record had run evenly, and is 7 % away from its speed over 1.5 ms, as in dvs_run.h: no slider and no finger that pushes the record along
 *                        to match two songs is that quick
 *   a hand -> no hand    the record is back at the speed it had and stays there, for 70 ms; or it runs evenly at another one for half a second
 *
 * Audio thread: no allocation, lock, wait, I/O or libc call. Original EngineX code.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#ifndef ENGINEX_DVS_SLIP_H
#define ENGINEX_DVS_SLIP_H

#include <stdint.h>
#include "dvs_run.h"

#define DVS_SLIP_NEAR 0.03            /* this near the old speed the record is back, */
#define DVS_SLIP_BACK 0.07            /* s of it, */
#define DVS_SLIP_CALM 0.006           /* in which it changes by no more than this: a slow stroke of the hand that is just as fast at its top is no record that runs */
#define DVS_SLIP_TURN 1.5             /* s: the mean speed over about a turn. No record runs evenly, and a scratch of some seconds has to end in time */
#define DVS_SLIP_MOVED 0.005          /* so far from the last quarter of a second that mean is old: the slider was moved */

struct dvs_slip {
    int ran, hand;                    /* the record has run evenly since the needle came down; a hand is on it */
    double fast, slow, mean;          /* its speed over 20 ms, 0.25 s and a turn; 1 = as it was cut. While a hand is on it slow and mean stand */
    double other, even, near, back;   /* a hand: its speed over 0.25 s. s for which it runs evenly, and is back; and the speed with which that began */
    double speed;                     /* how fast the song goes on underneath */
};

/* The deck is not on the record any more. */
static inline void dvs_slip_reset(struct dvs_slip *s) {
    s->ran = s->hand = 0;
    s->fast = s->slow = s->mean = s->other = s->even = s->near = s->back = s->speed = 0.0;
}

static inline double dvs_slip_size(double x) { return x < 0.0 ? -x : x; }

/* A block of n samples in which the record moved by v[], in platter degrees. Returns whether a hand is on it; s->speed: how fast the song goes on underneath. */
static inline int dvs_slip_block(struct dvs_slip *s, const double *v, uint32_t n, double rate) {
    const double dt = (double)n / rate, per = rate / 200.0; /* 200 degrees a second at 33 1/3 rpm */
    double moved = 0.0, bit = 0.0, off = 0.0;
    for (uint32_t i = 0u; i < n; i++) {
        moved += v[i];
        bit += v[i];
        if ((i + 1u) % DVS_RUN_BIT == 0u) {
            const double d = dvs_slip_size(bit * per / (double)DVS_RUN_BIT - s->slow);
            if (d > off) off = d;
            bit = 0.0;
        }
    }
    const double speed = moved * per / (double)n, quarter = dt / (dt + 0.25);
    s->fast += (speed - s->fast) * (dt / (dt + 0.02));
    if (s->ran && !s->hand && off > DVS_RUN_HAND) {
        s->hand = 1;
        s->other = s->fast;
        s->even = s->near = 0.0;
    }
    double *const at = s->hand ? &s->other : &s->slow;
    *at += (speed - *at) * quarter;
    if (dvs_slip_size(s->fast - *at) > 0.05) *at = s->fast; /* not even: begin anew */
    s->even = *at > DVS_RUN_SLOWEST && *at < DVS_RUN_FASTEST && dvs_slip_size(s->fast - *at) < DVS_RUN_EVEN * *at ? s->even + dt : 0.0;
    if (s->hand) {
        if (dvs_slip_size(s->fast - s->back) > DVS_SLIP_CALM * s->slow) {
            s->back = s->fast;
            s->near = 0.0;
        }
        s->near = dvs_slip_size(s->fast - s->slow) < DVS_SLIP_NEAR * s->slow ? s->near + dt : 0.0;
        if (s->even >= DVS_RUN_AFTER) { /* the slider was moved meanwhile */
            s->slow = s->mean = s->other;
            s->hand = 0;
        } else if (s->near >= DVS_SLIP_BACK) {
            s->hand = 0;
            s->even = DVS_RUN_AFTER;
        }
    } else {
        s->mean += (speed - s->mean) * (dt / (dt + DVS_SLIP_TURN));
        if (dvs_slip_size(s->mean - s->slow) > DVS_SLIP_MOVED * dvs_slip_size(s->slow)) s->mean = s->slow;
        if (s->even >= DVS_RUN_AFTER) s->ran = 1;
        if (s->slow < DVS_RUN_SLOWEST) s->ran = 0; /* the motor is off, the song stops with the record: nothing goes on underneath */
    }
    s->speed = s->hand ? s->mean : speed;
    return s->hand;
}

#endif /* ENGINEX_DVS_SLIP_H */
