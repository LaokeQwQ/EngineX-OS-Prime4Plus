/*
 * EngineX OS — the speed of a timecode record as a number to read (#537)
 *
 * The deck runs with the record sample by sample; a number that did would dance. This is the calm one for the screen: how far
 * the record moved (dvs_motion.h, exact) over one turn of the platter, which cancels wow and an off-centre hole, since both
 * repeat once a turn. Moving the turntable's pitch slider is seen by comparing with the same place of the turn before; the
 * mean begins anew where the slider stops. How the speed swings with the turn is learned while the record runs steadily and
 * taken out of every shorter mean, so the number is right a moment after the slider stops and does not wander for the rest of the
 * turn (#333). While the record is scratched, stopped by a hand or turned backwards the last steady number stays. A record
 * that runs out takes the number along, down to 0 (#333).
 *
 * Original EngineX code, no xwax/Mixxx in here.
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#ifndef ENGINEX_DVS_TEMPO_H
#define ENGINEX_DVS_TEMPO_H

#include "../ui-mod/dvs_motion.h"

#include <math.h>

#define DVS_TEMPO_TURN 1.8           /* one turn at 33 1/3 rpm: seconds of the record */
#define DVS_TEMPO_POINT 0.010        /* s: what is kept of the past */
#define DVS_TEMPO_POINTS 900u        /* three turns at two thirds of the speed */
#define DVS_TEMPO_SHORT 0.3          /* s: the speed right now */
#define DVS_TEMPO_FIRST 0.5          /* s of steady turning before there is a number */
#define DVS_TEMPO_STEADY 0.03        /* three tenths of a second within 3 %: nobody's hand is on the record */
#define DVS_TEMPO_MOVED 0.0025       /* another speed than one turn ago: the slider was moved, */
#define DVS_TEMPO_MOVING 0.0015      /* and still is */
#define DVS_TEMPO_AWAY 0.012         /* the same, without a steady turn to compare with: more than a badly centred record does */
#define DVS_TEMPO_KNOWN 0.001        /* the three above once the swing of the turn is known: what is left is no hole any more */
#define DVS_TEMPO_LEARN 0.03         /* a hundredth of a second counts for so much */
#define DVS_TEMPO_CALM 0.8           /* s of an even speed with a known swing are as good as a turn */
#define DVS_TEMPO_SURE 0.15          /* s: a hand on the record is far beyond 3 % by then, a slider is not */
#define DVS_TEMPO_SLOPE 0.008        /* in two tenths of a second */
#define DVS_TEMPO_LATE 0.1           /* s that are left out: a hand may just have come down on the record */
#define DVS_TEMPO_STILL 0.0003       /* the last digit stands still */
#define DVS_TEMPO_FINE 3.0           /* turns: then the number is set right once, to the last digit */
#define DVS_TEMPO_EVERY 0.1          /* s between two numbers */
#define DVS_TEMPO_OUT 0.25           /* in a tenth of a second: a record that runs out, or that its motor stops, loses no more. A hand does */
#define DVS_TEMPO_EVEN 2.5           /* and it loses about as much in every tenth */
#define DVS_TEMPO_STOOD 0.00001      /* the number of a record that ran out: "0.00", but not 0, which is no number */
#define DVS_TEMPO_BIT 64u            /* samples: the speed of a record that is just being let go */
#define DVS_TEMPO_STANDS 0.05
#define DVS_TEMPO_HUM 0.2            /* slower than this it may as well be the mains (50 to 150 Hz) in the lead of a record that stands, */
#define DVS_TEMPO_MAINS 0.04         /* s: over two of its cycles; within one it turns by fits and starts */

struct dvs_tempo {
    struct dvs_motion motion;
    struct dvs_motion_coef coef;
    double block;                    /* how far the last block moved the record, in seconds of it */
    double rest;                     /* s without a movement that could be measured; the reader sets it back */
    double slow;                     /* s on the way from standing to turning, the last time: a needle put down on a turning platter has none */
    double sure;                     /* how far it moved in all, without what may be hum; the reader sets it back, */
    double hums;                     /* and the seconds of that */
    double air;                      /* s out of hearing in a spin, up to now */
    uint32_t left;                   /* dvs_motion.left, as far as it is counted: then the needle was in the air all that time */
    double bit, part;                /* the movement in the DVS_TEMPO_BIT samples and in the DVS_TEMPO_MAINS under way */
    double alone;                    /* one DVS_TEMPO_MAINS at a record's speed: noise can do that; counts once the next is as fast */
    unsigned bits, parts;
    int going;                       /* its direction */
    double way, time;                /* of the point under way: seconds of the record, seconds */
    double ways[DVS_TEMPO_POINTS], times[DVS_TEMPO_POINTS]; /* sums since the start, at every point */
    double coss[DVS_TEMPO_POINTS], sins[DVS_TEMPO_POINTS];  /* the time with the angle of the record, the same way */
    double hole[2];                  /* how the speed swings with that angle: an off-centre hole, and the platter's wow; 0 = not known */
    int coasts;                      /* it runs out, and the number goes along: */
    double coast;                    /* its speed in the last tenth of a second, */
    double coasted;                  /* and when that was */
    unsigned n;                      /* points so far */
    double since;                    /* the mean may begin here */
    double steady;                   /* seconds of steady turning in a row */
    double moved;                    /* the slider was, since then: show the new speed before a whole turn is through; 0 = not */
    double told;                     /* when `speed` changed last */
    int fine;                        /* `speed` is the mean of three turns */
    double speed;                    /* 1.0 = as it was cut; 0 = no number yet */
};

static inline void dvs_tempo_forget(struct dvs_tempo *t) {
    t->block = t->sure = t->hums = t->air = t->rest = t->slow = t->bit = t->part = t->alone = t->way = t->time = t->since = t->steady = t->told = t->speed = t->moved = 0.0;
    t->hole[0] = t->hole[1] = 0.0;
    t->fine = t->going = t->coasts = 0;
    t->n = t->bits = t->parts = 0u;
    dvs_motion_stand(&t->motion);
}

/* Blocks are missing here, or the needle came down somewhere else: what comes next owes nothing to what was before, and the angle of the record is another. The
 * number stays. */
static inline void dvs_tempo_gap(struct dvs_tempo *t) { t->steady = t->hole[0] = t->hole[1] = 0.0; }

static inline void dvs_tempo_moved(struct dvs_tempo *t, double way, unsigned rate) {
    t->bit += way;
    if (++t->bits == DVS_TEMPO_BIT) {
        const double v = fabs(t->bit) * (double)rate / (double)DVS_TEMPO_BIT;
        if (v < DVS_TEMPO_STANDS) t->slow = 0.0;
        else if (v >= 2.0 * DVS_TEMPO_STANDS && v < 0.75) t->slow += (double)DVS_TEMPO_BIT / (double)rate;
        t->bit = 0.0;
        t->bits = 0u;
    }
    t->part += way;
    if ((double)++t->parts >= DVS_TEMPO_MAINS * (double)rate) {
        if (fabs(t->part) < DVS_TEMPO_HUM * DVS_TEMPO_MAINS) {
            t->hums += DVS_TEMPO_MAINS;
            t->alone = 0.0;
            t->going = 0;
        } else if (t->going && t->part * t->going > 0.0) {
            t->sure += t->alone + t->part;
            t->alone = 0.0;
        } else {
            t->alone = t->part;
            t->going = t->part > 0.0 ? 1 : -1;
        }
        t->part = 0.0;
        t->parts = 0u;
    }
}

static inline const double *dvs_tempo_at(const double *v, const struct dvs_tempo *t, unsigned back) {
    return &v[(t->n - 1u - back) % DVS_TEMPO_POINTS];
}

/* From `a` seconds ago to `b` seconds ago: how far it moved, how long that was, and that time with the angle of the record. */
static inline int dvs_tempo_span(const struct dvs_tempo *t, double a, double b, double out[4]) {
    const double now = t->n ? *dvs_tempo_at(t->times, t, 0u) : 0.0;
    const double want[2] = {b, a};
    unsigned back = 0u, have = t->n < DVS_TEMPO_POINTS ? t->n : DVS_TEMPO_POINTS;
    for (int k = 0; k < 2; k++) {
        while (back < have && now - *dvs_tempo_at(t->times, t, back) < want[k] - 1e-9) back++;
        if (back >= have) return 0;
        const double v[4] = {*dvs_tempo_at(t->ways, t, back), *dvs_tempo_at(t->times, t, back), *dvs_tempo_at(t->coss, t, back), *dvs_tempo_at(t->sins, t, back)};
        for (int i = 0; i < 4; i++) out[i] = k ? out[i] - v[i] : v[i];
    }
    return out[1] > 1e-6;
}

/* The mean speed in that time, without the swing of the turn; 0 when it is not known (any more). */
static inline double dvs_tempo_mean(const struct dvs_tempo *t, double a, double b) {
    double v[4];
    return dvs_tempo_span(t, a, b, v) ? v[0] / (v[1] + t->hole[0] * v[2] + t->hole[1] * v[3]) : 0.0;
}

/* How the speed swung in the last turn: the record spends less time where it is faster. Exactly one turn by its own angle, or the ends would count for more; and
 * only when it runs as fast as at the same place of the turn before, so nobody moved the slider in between. */
static inline void dvs_tempo_learn(struct dvs_tempo *t, double turn) {
    double is[4], was[4];
    if (t->steady < turn + 2.0 * DVS_TEMPO_SHORT || !dvs_tempo_span(t, DVS_TEMPO_SHORT, 0.0, is) || !dvs_tempo_span(t, turn + DVS_TEMPO_SHORT, turn, was) ||
        fabs(is[0] / is[1] / (was[0] / was[1]) - 1.0) > DVS_TEMPO_KNOWN) return;
    const unsigned late = (unsigned)(DVS_TEMPO_LATE / DVS_TEMPO_POINT), have = t->n < DVS_TEMPO_POINTS ? t->n : DVS_TEMPO_POINTS;
    const double from = *dvs_tempo_at(t->ways, t, late) - DVS_TEMPO_TURN;
    unsigned back = late + 1u;
    while (back < have && *dvs_tempo_at(t->ways, t, back) > from) back++;
    if (back >= have) return;
    const double a = *dvs_tempo_at(t->ways, t, back), b = *dvs_tempo_at(t->ways, t, back - 1u), part = (from - a) / (b - a); /* b > from >= a */
    const double *const sums[] = {t->times, t->coss, t->sins};
    double v[3];
    for (int i = 0; i < 3; i++) v[i] = *dvs_tempo_at(sums[i], t, late) - (1.0 - part) * *dvs_tempo_at(sums[i], t, back) - part * *dvs_tempo_at(sums[i], t, back - 1u);
    const double some = t->hole[0] == 0.0 && t->hole[1] == 0.0 ? 1.0 : DVS_TEMPO_LEARN;
    for (int k = 0; k < 2; k++) t->hole[k] += some * (-2.0 * v[k + 1] / v[0] - t->hole[k]);
}

/* Runs out, or its motor stops it: it has lost speed in each of the last tenths of a second, about as much in one as in the other, from what the number says
 * on. A hand that takes the record is much quicker, and what it does then is no speed to read. */
static inline void dvs_tempo_coast(struct dvs_tempo *t, double now) {
    const double last = dvs_tempo_mean(t, 0.1, 0.0);
    if (!t->coasts) {
        double v = last, low = 1e9, high = 0.0;
        for (int k = 1; k < 4; k++) {
            const double before = dvs_tempo_mean(t, 0.1 * (k + 1), 0.1 * k), lost = before - v;
            if (lost < low) low = lost;
            if (lost > high) high = lost;
            v = before;
        }
        if (!(t->speed > DVS_TEMPO_STOOD) || low < 0.0015 || high > DVS_TEMPO_OUT || high > DVS_TEMPO_EVEN * low + 0.005 || t->speed < last || t->speed > v + 0.1) return;
        t->coasts = 1;
    } else {
        if (now - t->coasted < DVS_TEMPO_EVERY - 1e-9) return;
        if (last < 0.0 || last > t->coast + DVS_TEMPO_OUT) {
            t->coasts = 0;
            return;
        }
    }
    t->coast = last;
    t->coasted = t->told = now;
    t->speed = last;
    if (last < DVS_TEMPO_STANDS / 2.0) { /* it stands, and what moves it now is a hand, or its motor again */
        t->speed = DVS_TEMPO_STOOD;
        t->coasts = 0;
    }
    t->fine = 0;
}

static inline void dvs_tempo_point(struct dvs_tempo *t, double step) {
    const double now = *dvs_tempo_at(t->times, t, 0u), third = DVS_TEMPO_SHORT / 3.0;
    const double v = dvs_tempo_mean(t, DVS_TEMPO_SHORT, 0.0);
    double low = v, high = v, newest = 0.0, part = 0.0;
    for (int k = 0; k < 3; k++) {
        part = dvs_tempo_mean(t, third * (k + 1), third * k);
        if (k == 0) newest = part;
        if (part < low) low = part;
        if (part > high) high = part;
    }
    if (!(v > 0.3 && v < 3.0) || high - low > DVS_TEMPO_STEADY * v) {
        t->steady = 0.0;
        dvs_tempo_coast(t, now);
        return;
    }
    if (t->coasts && t->steady >= DVS_TEMPO_FIRST) t->coasts = 0;
    if (t->coasts) dvs_tempo_coast(t, now);
    if (t->steady == 0.0) {
        t->since = now - third; /* three tenths were steady, the first of them less so */
        t->steady = DVS_TEMPO_SHORT;
        t->moved = 0.0;
    }
    t->steady += step;
    dvs_tempo_learn(t, DVS_TEMPO_TURN / v);
    const int known = t->hole[0] != 0.0 || t->hole[1] != 0.0;
    const double turn = DVS_TEMPO_TURN / v, before = !known && t->steady >= turn + 2.0 * DVS_TEMPO_SHORT ? dvs_tempo_mean(t, turn + DVS_TEMPO_SHORT, turn) : 0.0;
    if (before > 0.0) {
        const double now_to_then = v / before, past = dvs_tempo_mean(t, 2.0 * DVS_TEMPO_SHORT, DVS_TEMPO_SHORT),
                     past_then = dvs_tempo_mean(t, turn + 2.0 * DVS_TEMPO_SHORT, turn + DVS_TEMPO_SHORT);
        if (fabs(now_to_then - 1.0) > DVS_TEMPO_MOVED && past > 0.0 && past_then > 0.0 && fabs(now_to_then * past_then / past - 1.0) > DVS_TEMPO_MOVING) {
            t->since = now - DVS_TEMPO_SHORT;
            if (t->moved == 0.0) t->moved = now;
        }
    }
    else if (fabs(newest / part - 1.0) > (known ? 2.0 * DVS_TEMPO_KNOWN : DVS_TEMPO_SLOPE)) t->since = now - DVS_TEMPO_SHORT; /* still on its way to its new speed */
    double span = now - t->since, mean = dvs_tempo_mean(t, span < turn + DVS_TEMPO_LATE ? span : turn + DVS_TEMPO_LATE, DVS_TEMPO_LATE);
    if (mean <= 0.0 || (before <= 0.0 && fabs(v / mean - 1.0) > (known ? DVS_TEMPO_KNOWN : DVS_TEMPO_AWAY))) {
        t->since = now - DVS_TEMPO_SHORT;
        span = DVS_TEMPO_SHORT;
        mean = dvs_tempo_mean(t, DVS_TEMPO_SHORT, DVS_TEMPO_LATE);
    }
    if (mean <= 0.0 || t->steady < DVS_TEMPO_FIRST || (t->speed > 0.0 && now - t->told < DVS_TEMPO_EVERY)) return;
    const int whole = span >= turn + DVS_TEMPO_LATE;
    if (whole) t->moved = 0.0;
    if (!t->fine && span >= (DVS_TEMPO_FINE + 1.0) * turn) { /* the first turn may still hold the end of the change */
        const double all = dvs_tempo_mean(t, DVS_TEMPO_FINE * turn + DVS_TEMPO_LATE, DVS_TEMPO_LATE);
        t->fine = 1;
        if (all > 0.0 && fabs(all / mean - 1.0) < DVS_TEMPO_MOVED) t->speed = all;
        return;
    }
    if (t->speed > 0.0 && fabs(mean / t->speed - 1.0) < (whole || (known && span > DVS_TEMPO_CALM) ? DVS_TEMPO_STILL : t->moved > 0.0 && now - t->moved > DVS_TEMPO_SURE ? 0.001 : known ? DVS_TEMPO_KNOWN : DVS_TEMPO_AWAY)) return;
    t->speed = mean;
    t->told = now;
    t->fine = 0;
}

/* One captured block of the deck's input. carrier: the record's tone in Hz, negative when it turns the other way; 0 = no record is known. */
static inline double dvs_tempo_feed(struct dvs_tempo *t, const int16_t *pcm, uint32_t frames, unsigned rate, int carrier) {
    t->block = 0.0;
    if (!carrier) {
        if (t->n || t->speed > 0.0) dvs_tempo_forget(t);
        return 0.0;
    }
    if (t->coef.box == 0u || t->coef.carrier != carrier || t->coef.rate != rate) {
        dvs_motion_coef_set(&t->coef, rate, carrier);
        dvs_tempo_forget(t);
    }
    for (uint32_t i = 0u; i < frames; i++) {
        const double way = (double)dvs_motion_sample(&t->motion, &t->coef, (float)pcm[i * 2u], (float)pcm[i * 2u + 1u]) / (double)carrier;
        t->way += way;
        t->block += way;
        const double hums = t->hums;
        dvs_tempo_moved(t, way, rate);
        if (t->motion.blind) {       /* a spin that nobody hears: neither hum nor a needle that comes down on a turning record */
            t->hums = hums;
            t->slow = 1.0;
        }
        if (!t->motion.moving) t->rest += 1.0 / (double)rate;
        if (t->motion.blind) t->air += 1.0 / (double)rate;
        else if (t->air > 0.0) {
            if (t->motion.left != t->left) t->hums += t->air;
            t->air = 0.0;
        }
        t->left = t->motion.left;
        t->time += 1.0 / (double)rate;
        if (t->time < DVS_TEMPO_POINT) continue;
        const double step = t->time;
        const double w = t->n ? *dvs_tempo_at(t->ways, t, 0u) : 0.0, s = t->n ? *dvs_tempo_at(t->times, t, 0u) : 0.0;
        const double angle = 6.283185307179586 / DVS_TEMPO_TURN * (w + 0.5 * t->way), c = t->n ? *dvs_tempo_at(t->coss, t, 0u) : 0.0, z = t->n ? *dvs_tempo_at(t->sins, t, 0u) : 0.0;
        t->ways[t->n % DVS_TEMPO_POINTS] = w + t->way;
        t->times[t->n % DVS_TEMPO_POINTS] = s + step;
        t->coss[t->n % DVS_TEMPO_POINTS] = c + cos(angle) * step;
        t->sins[t->n % DVS_TEMPO_POINTS] = z + sin(angle) * step;
        t->n++;
        t->way = t->time = 0.0;
        dvs_tempo_point(t, step);
    }
    return t->speed;
}

#endif /* ENGINEX_DVS_TEMPO_H */
