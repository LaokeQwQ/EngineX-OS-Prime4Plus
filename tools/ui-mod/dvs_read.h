/*
 * EngineX OS — the stretched sound of a deck that a record drives (#333)
 *
 * With Key Lock on, Engine's stretcher hands over its sound in blocks, and Engine's reader takes one sample of them for each sample of the output. As long as the
 * deck runs exactly at the speed the stretcher was told, that is the next sample every time. No record runs that evenly: the place is nearly always between two
 * samples, and there Engine draws a straight line from one to the other. Half way between them that takes 6 % of a tone of 5 kHz and a quarter of one of 10 kHz,
 * and as the place wanders, the treble comes and goes. And each time the stretcher is told another speed, the reader goes on at a whole
 * sample: a step of up to one sample, many times a second.
 *
 * This reads the same blocks at the same places as hook_song_frame reads a song without Key Lock: with the filters of song_reader.h. The step at another speed
 * is made good, and forgotten little by little, so that what is read stays where Engine takes it to be.
 *
 * Audio thread: no allocation, lock, wait, I/O or libc call. Original EngineX code.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#ifndef ENGINEX_DVS_READ_H
#define ENGINEX_DVS_READ_H

#include <stdint.h>
#include "song_reader.h"

#define DVS_READ_FORGET (1.0 / 8192.0)   /* of the shift, per sample: a tenth of a second to get over half a sample */
#define DVS_READ_MOST 12.0               /* samples; more than that is no step from one speed to another */

/* A block of the stretcher's sound: sample i belongs to the place start + i. */
struct dvs_sound {
    const float *const *data;            /* one pointer in three: they are the first words of Engine's vectors, a channel each */
    double start;                        /* a whole number */
    int32_t count;
};

/* How far beside Engine's place a deck is read. */
struct dvs_read { double shift; };

/* The reader has been told another speed: it was at `from` samples of a block, and now it says it is at `to` of the same one. */
static inline void dvs_read_told(struct dvs_read *r, double from, double to) {
    r->shift += from - to;
    if (!(r->shift < DVS_READ_MOST && r->shift > -DVS_READ_MOST)) r->shift = 0.0;
}

/* The sound at `place`, one value per channel. now: the block it is in, other: the one before or behind it. 1: out is written; 0: not all that it takes is there. */
static inline int dvs_read_sound(struct dvs_read *r, const struct sr_tables *t, const struct dvs_sound *now, const struct dvs_sound *other, double place,
                                 uint32_t channels, float *out) {
    const double at = place - now->start + r->shift;
    r->shift -= r->shift * DVS_READ_FORGET;
    if (!channels || channels > SR_CHANNELS || !(at > -1e6 && at < 1e6) || now->count <= 0) return 0;
    int32_t i = (int32_t)at;
    i -= at < (double)i;
    const int32_t taps = (int32_t)t->set[0].taps, lo = i - taps / 2 + 1, hi = lo + taps;
    const float *x[SR_CHANNELS];
    float both[SR_CHANNELS][SR_TAPS_MAX];
    if (lo >= 0 && hi <= now->count) {
        for (uint32_t c = 0u; c < channels; c++) x[c] = now->data[3u * c] + i;
    } else {
        const double gap = other->start - now->start;
        const int behind = gap == (double)now->count, before = gap == -(double)other->count;
        if (other->count <= 0 || (!behind && !before)) return 0;
        const int32_t o = (int32_t)gap;                   /* its sample k is sample k + o of this block */
        if (lo < (before ? o : 0) || hi > (behind ? o + other->count : now->count)) return 0;
        for (uint32_t c = 0u; c < channels; c++) {
            const float *a = now->data[3u * c], *b = other->data[3u * c];
            for (int32_t k = 0; k < taps; k++) both[c][k] = lo + k >= 0 && lo + k < now->count ? a[lo + k] : b[lo + k - o];
            x[c] = both[c] + taps / 2 - 1;
        }
    }
    sr_give(t, 0u, (float)(at - (double)i), x, channels, out);
    return 1;
}

#endif /* ENGINEX_DVS_READ_H */
