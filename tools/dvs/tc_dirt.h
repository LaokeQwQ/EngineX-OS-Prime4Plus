/*
 * EngineX OS — test-only: what a real record gives besides its tone (#506).
 *
 * tc_synth.h is a clean record on a turntable with noise, rumble and hum. This adds what a needle meets in a club: grains of dust, pops, a small scratch across the
 * surface that comes again with every turn, dirt that sits on the needle for some milliseconds, the bass of the speakers that shakes the turntable, and the wow of
 * a record whose hole is not in the middle. All of it is added to the sound of the input, as it is there: never to the record's movement.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#ifndef ENGINEX_TC_DIRT_H
#define ENGINEX_TC_DIRT_H

#include "tc_synth.h"

enum tc_dirt_kind { TC_CLEAN, TC_GRAINS, TC_POPS, TC_BURSTS, TC_SCRATCHED, TC_FLUFF, TC_BASS, TC_DIRTS };
static const char *const tc_dirt_name[TC_DIRTS] = {"clean", "grains of dust", "pops", "bursts of 5 to 10 ms", "a scratch, once a turn", "fluff on the needle", "bass of the speakers"};

struct tc_dirt {
    enum tc_dirt_kind kind;
    double size;                     /* against the record's level */
    double every;                    /* s between two of them, as a mean */
    uint32_t rng;
    double next, since, length, hz, fade, amp[2], turn; /* the one that sounds now; and where the record is in its turn */
    unsigned count;
};

static inline double tc_dirt_draw(struct tc_dirt *d, double low, double high) {
    d->rng ^= d->rng << 13; d->rng ^= d->rng >> 17; d->rng ^= d->rng << 5;
    return low + (high - low) * (double)(d->rng & 0xffffffu) / 16777216.0;
}

static inline void tc_dirt_open(struct tc_dirt *d, enum tc_dirt_kind kind, double size, double every, uint32_t seed) {
    *d = (struct tc_dirt){.kind = kind, .size = size, .every = every, .rng = seed * 2654435761u | 1u, .since = 1e9};
    for (int i = 0; i < 8; i++) (void)tc_dirt_draw(d, 0.0, 1.0);
    d->next = kind == TC_SCRATCHED ? 0.9 : tc_dirt_draw(d, 0.5, 1.5) * every;
}

/* One sample: adds to v (in steps of 16 bits; level: the record's peak) and returns how much of the record's tone is heard, 0 to 1. speed: 1 = playing. */
static inline double tc_dirt_sample(struct tc_dirt *d, double speed, double rate, double level, double time_s, double v[2]) {
    const double dt = 1.0 / rate;
    if (d->kind == TC_CLEAN) return 1.0;
    if (d->kind == TC_BASS) {        /* a kick at 124 beats a minute, and the turntable stands on the same floor */
        const double beat = fmod(time_s, 60.0 / 124.0), hz = 48.0 + 60.0 * exp(-beat * 40.0);
        const double s = d->size * level * exp(-beat * 9.0) * (1.0 - exp(-beat * 400.0)) * sin(2.0 * M_PI * hz * beat);
        v[0] += s; v[1] += 0.8 * s;
        d->count += beat < dt;
        return 1.0;
    }
    int begins = 0;
    if (d->kind == TC_SCRATCHED) {   /* where it is on the record, not when */
        const double was = d->turn;
        d->turn += speed * dt / 1.8;
        begins = floor(d->turn) != floor(was);
    } else if ((d->next -= fabs(speed) * dt) <= 0.0) {
        d->next = d->every * tc_dirt_draw(d, 0.3, 1.7);
        begins = 1;
    }
    if (begins) {
        const double tilt = tc_dirt_draw(d, 0.0, 2.0 * M_PI), size = d->size * level * (d->kind == TC_SCRATCHED ? tc_dirt_draw(d, 0.8, 1.2) : tc_dirt_draw(d, 0.4, 1.6));
        d->amp[0] = size * cos(tilt);
        d->amp[1] = size * sin(tilt);
        d->since = 0.0;
        d->count++;
        switch (d->kind) {
        case TC_GRAINS: d->hz = tc_dirt_draw(d, 1500.0, 7000.0); d->fade = tc_dirt_draw(d, 0.00008, 0.0004); d->length = 0.004; break;
        case TC_POPS: d->hz = tc_dirt_draw(d, 200.0, 1200.0); d->fade = tc_dirt_draw(d, 0.0006, 0.0025); d->length = 0.02; break;
        case TC_SCRATCHED: d->hz = tc_dirt_draw(d, 700.0, 2000.0); d->fade = 0.0005; d->length = 0.006; break;
        case TC_BURSTS: d->length = tc_dirt_draw(d, 0.005, 0.010); break;
        default: d->length = tc_dirt_draw(d, 0.002, 0.020); break;
        }
    }
    d->since += dt;
    if (d->since >= d->length) return 1.0;
    if (d->kind == TC_FLUFF) {       /* it lifts the needle a little: the tone is quieter, and it hisses */
        for (int c = 0; c < 2; c++) v[c] += 0.05 * level * tc_synth_noise(&d->rng);
        const double x = d->since / d->length;
        return 1.0 - (1.0 - d->size) * sin(M_PI * x);
    }
    if (d->kind == TC_BURSTS) {
        for (int c = 0; c < 2; c++) v[c] += d->size * level * tc_dirt_draw(d, -1.0, 1.0);
        return 1.0;
    }
    const double s = exp(-d->since / d->fade) * sin(2.0 * M_PI * d->hz * d->since);
    v[0] += d->amp[0] * s;
    v[1] += d->amp[1] * s;
    return 1.0;
}

#endif /* ENGINEX_TC_DIRT_H */
