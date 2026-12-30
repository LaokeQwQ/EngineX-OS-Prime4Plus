/* The last step of Key Lock, clean (#544).
 *
 * With Key Lock on, Engine's time stretcher (Elastique) gives back a whole number of samples for every block it takes. The length a tempo asks for is no
 * whole number: 501.96 for 512 at +2 %. So the library stretches to 501 and spreads those over 501.96, 0.998086 of a sample from one to the next. It
 * finds the values between two samples by a curve through four of them, and that costs treble and leaves a false tone beside every real one: at 15 kHz
 * 1.7 dB on the average, a tone 84 Hz beside it that is 14 dB lower, and a level that goes up and down by 3 dB. The official 5.0.4, 5.3.0 and 5.4.0 all
 * do this. A shifted key goes through the same curve, in longer steps.
 *
 * The library calls that curve through a table of its own. This is what stands there instead: the same places, one after the other, computed the same way
 * (they agree to the last bit), read by the 64-tap filter of song_reader.h. How the library stretches and where it is stays its own. Two decks with the
 * same song are as alike as before, a kick is where it was.
 *
 * The lengths are another matter since #464: cut down to a whole number each, they leave the song flat. They take turns now (keylock_turns.h), and a
 * block that took its turn is read at the very step the key asks for (`own`), so its places are not the library's but lie a little further with each
 * sample; `aside` holds what has added up, at most 48 samples either way.
 *
 * The filter needs 32 samples behind a place, the curve 2, so 30 of those the library thinks it gave are still to come at any time. Engine compares the
 * place in the song that the library tells with the number of samples it has got; sc_curve_place makes that right. Nothing is moved in time: the same
 * samples come, a little less long before they are needed.
 *
 * Audio thread: no allocation, no lock, no wait. One struct sc_curve per stretcher, used by one thread at a time. */
#ifndef SC_KEYLOCK_CURVE_H
#define SC_KEYLOCK_CURVE_H

#include <stdint.h>
#include <string.h>
#include "song_reader.h"
#include "keylock_grid.h"
#include "keylock_turns.h"

enum {
    SC_CURVE_STRETCHERS = 12, /* decks, previews: a handful is alive, and those that do not play do not matter */
    SC_CURVE_PAST = 192,      /* samples kept from before: half the longest filter behind a place that waits for the other half */
    SC_CURVE_WAITS = 256,     /* places that wait for the samples behind them, a power of two */
    SC_CURVE_BLOCK = 4400,    /* the longest block that comes and goes in the same memory, the first one of a song of 192 kHz at -7 % */
};

struct sc_curve_room {
    float song[2][SC_CURVE_PAST + SC_CURVE_BLOCK]; /* the past, and the block that is being read right behind it */
    struct { uint32_t at; float frac; } waits[SC_CURVE_WAITS];
};

struct sc_curve {
    void *of;                   /* the library's object that calls; NULL: free */
    unsigned tick;              /* the output block it was used in last */
    int known;                  /* where it is in its places, since its start */
    int front;                  /* the library makes the first 25 ms after a start, not stretched yet, and fades from them: it needs all of them at once */
    double at;                  /* the next place of the library, from the start of the next block; */
    double aside;               /* ours is so much behind it (keylock_grid.h) */
    float stretch;              /* what Engine asked for */
    double speed;               /* the deck's, while the reader has another stretch than it asks for (hook_keylock_tempo), */
    uint32_t look;              /* when that was seen last, */
    int stands;                 /* and for how long it has been that */
    double beside;              /* the stretch that hook_keylock_begin set beside the exact one */
    double under;               /* the one that hook_keylock_tempo set below the exact one, */
    float named;                /* and the last one that it named, not Engine */
    double beside_of, under_of; /* the exact ones that those two stand for */
    float key;                  /* what Engine asked for, and whether in step with its own clock */
    int sync;
    struct sc_turns turns;      /* the length of the block that is at it (keylock_turns.h) */
    uint32_t seen;              /* samples taken */
    uint32_t first, last;       /* the places that wait */
    uint32_t past;              /* samples of the past in room->song that are the song's, up to SC_CURVE_PAST */
    struct sc_curve_room *room; /* NULL: no memory yet, the library's curve */
    struct sc_grid grid;
};

/* The library begins anew: silence before, the first place on the first sample. */
static inline void sc_curve_start(struct sc_curve *k) {
    k->known = 1;
    k->front = 0;
    k->at = k->aside = 0;
    k->turns = (struct sc_turns){.was = -1};
    k->seen = k->first = k->last = 0;
    k->past = SC_CURVE_PAST;
    for (unsigned c = 0; k->room && c < 2; c++) memset(k->room->song[c], 0, SC_CURVE_PAST * sizeof(float));
}

static inline uint32_t sc_curve_late(const struct sc_curve *k) { return k->last - k->first; }

/* The library's place in the song, less those that are still to come. */
static inline int64_t sc_curve_place(const struct sc_curve *k, int64_t says) {
    const uint32_t late = sc_curve_late(k);
    return late && k->stretch > 0.01f ? says - (int64_t)((float)late / k->stretch + 0.5f) : says;
}

/* The memory comes in the middle of a song: a block or two must go by before there is a past. */
static inline void sc_curve_lodge(struct sc_curve *k, struct sc_curve_room *room) {
    k->room = room;
    k->past = 0;
}

/* The next n samples, before the library's curve writes over them. One that is longer than the room only leaves its end: the past of the next. */
static inline void sc_curve_take_in(struct sc_curve *k, const float *const in[2], int n) {
    for (unsigned c = 0; c < 2; c++) {
        if (n <= SC_CURVE_BLOCK) memcpy(k->room->song[c] + SC_CURVE_PAST, in[c], (size_t)n * sizeof(float));
        else memcpy(k->room->song[c], in[c] + n - SC_CURVE_PAST, SC_CURVE_PAST * sizeof(float));
    }
}

/* The place of the next sample that will be given out, from the end of a block of n samples that comes now (below 0: in front of it). */
static inline double sc_curve_next(const struct sc_curve *k, int n) {
    if (k->first == k->last || !k->room) return k->at + k->aside - n;
    const uint32_t w = k->first & (SC_CURVE_WAITS - 1);
    return (double)(int32_t)(k->room->waits[w].at + 2 - k->seen) + (double)k->room->waits[w].frac - n;
}

/* The block of n samples that was taken in, every `step` samples a value to `out`. theirs: the library's curve has just been there and has written so many.
 * t: the filter, NULL for the library's curve. ahead: so many samples of the block's end the sound shall stand further on (or back) than it does.
 * own: the step the key asks for, when the length of the block took its turn (keylock_turns.h), 0: the library's.
 * How many there are now. */
static inline int sc_curve_run(struct sc_curve *k, float step, double own, int n, float *const out[2], int theirs, const struct sr_tables *t, double ahead) {
    struct sc_curve_room *r = k->room;
    const uint32_t begin = k->seen;
    double at = k->at, aside = k->aside;
    int places = 0, given = 0;
    if (k->past < SC_CURVE_PAST) {
        k->past = r && n < SC_CURVE_PAST ? k->past + (uint32_t)n : r ? SC_CURVE_PAST : 0;
        t = NULL;
    }
    k->seen = begin + (uint32_t)n;
    const double go = t && own > 0 ? own - (double)step : 0; /* so much further than the library's goes every place */
    ahead = t ? aside + ahead : 0; /* where `aside` shall be, */
    if (!(ahead < 48)) ahead = ahead >= 48 ? 48 : 0; /* not a number: 0 */
    if (ahead < -48) ahead = -48;
    const double far = ahead > aside ? ahead - aside : aside - ahead, most = (t ? far * (1.0 / 8192) + 1.0 / 16384 : 1.0 / 128) * (double)step; /* and how fast */
    if (!r || n > SC_CURVE_BLOCK || (!t && k->first == k->last && aside == 0)) { /* all theirs; only keep up with them */
        for (; (int)at < n; at += (double)step) places++;
        if (k->first != k->last || aside != 0) places = -1; /* a block that has no room, with places that wait */
        given = theirs;
    } else {
        uint32_t set = 0;
        if (t) while (set < SR_SETS - 1 && (go != 0 ? (float)own : step) * (1.0f - 1.0f / 4096.0f) > t->set[set].speed) set++;
        const uint32_t behind = t ? t->set[set].taps / 2 : 2; /* samples behind the one in front of a place that are needed */
        for (;;) {
            while (k->first != k->last && (t || given < theirs + 2)) { /* in the way back no more than a few at a time */
                const uint32_t w = k->first & (SC_CURVE_WAITS - 1), back = k->seen - r->waits[w].at; /* 1: the newest sample */
                if (back <= behind) break;
                const float *x[2] = {r->song[0] + SC_CURVE_PAST + n - back, r->song[1] + SC_CURVE_PAST + n - back};
                float v[2];
                if (t) sr_give(t, set, r->waits[w].frac, x, 2, v);
                else v[0] = sc_curve_four(x[0], r->waits[w].frac), v[1] = sc_curve_four(x[1], r->waits[w].frac);
                out[0][given] = v[0];
                out[1][given++] = v[1];
                k->first++;
            }
            if ((int)at >= n || sc_curve_late(k) == SC_CURVE_WAITS) break;
            aside = ahead > aside + most ? aside + most : ahead < aside - most ? aside - most : ahead;
            const double place = at + aside;
            const int whole = (int)(place + 64) - 64;
            r->waits[k->last & (SC_CURVE_WAITS - 1)].at = begin + (uint32_t)whole - 2; /* the library's curve lies between the third and the second last of its four */
            r->waits[k->last & (SC_CURVE_WAITS - 1)].frac = (float)(place - whole);
            k->last++;
            at += (double)step;
            aside += go;
            aside = aside > 48 ? 48 : aside < -48 ? -48 : aside; /* never further than what is kept of the song reaches */
            ahead += go;
            places++;
        }
    }
    k->at = at - n;
    k->aside = aside;
    if (places != theirs) k->known = 0, k->aside = 0, k->first = k->last; /* not the places we know: the library's curve until the next start */
    for (unsigned c = 0; r && n <= SC_CURVE_BLOCK && c < 2; c++) memmove(r->song[c], r->song[c] + n, SC_CURVE_PAST * sizeof(float));
    return given;
}

/* The state of a stretcher, NULL: not one of ours. */
static inline struct sc_curve *sc_curve_find(struct sc_curve *all, const void *of, unsigned tick) {
    for (int i = 0; of && i < SC_CURVE_STRETCHERS; i++)
        if (__atomic_load_n(&all[i].of, __ATOMIC_ACQUIRE) == of) {
            __atomic_store_n(&all[i].tick, tick, __ATOMIC_RELAXED);
            return &all[i];
        }
    return NULL;
}
/* The same, and a place for a new one: a free one, or that of the stretcher that was not used for longest. */
static inline struct sc_curve *sc_curve_take(struct sc_curve *all, void *of, unsigned tick) {
    for (int tries = 0; tries < 3; tries++) {
        struct sc_curve *k = sc_curve_find(all, of, tick), *old = &all[0];
        if (k) return k;
        for (int i = 0; i < SC_CURVE_STRETCHERS && old->of; i++)
            if (!all[i].of || tick - __atomic_load_n(&all[i].tick, __ATOMIC_RELAXED) > tick - __atomic_load_n(&old->tick, __ATOMIC_RELAXED)) old = &all[i];
        void *before = __atomic_load_n(&old->of, __ATOMIC_RELAXED);
        if (before && tick - __atomic_load_n(&old->tick, __ATOMIC_RELAXED) < 400) return NULL; /* all of them play: this one keeps the library's curve */
        if (!__atomic_compare_exchange_n(&old->of, &before, of, 0, __ATOMIC_ACQ_REL, __ATOMIC_RELAXED)) continue; /* another deck was quicker */
        __atomic_store_n(&old->tick, tick, __ATOMIC_RELAXED);
        old->known = 0;
        old->stretch = 0;
        old->under = old->named = 0;
        old->stands = 0;
        old->grid.reader = NULL;
        return old;
    }
    return NULL;
}

#endif
