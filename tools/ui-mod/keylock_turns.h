/* Key Lock in tune at every tempo (#464).
 *
 * The time stretcher makes a whole number of samples of every block of 512 frames, and the length that a tempo asks for is no whole number: 501.96 at +2 %. Officially it is always cut
 * down, 501, and those are spread over the right length. So the time is right and the key is not: 0 to 0.2 % flat (3.4 cents), another amount at every tempo, and on a deck whose tempo
 * moves, one with a record above all, the key goes to and fro by that.
 *
 * Here the length takes turns, 501 and 502, so that they are 501.96 on the average, and the sound is read at exactly the step that the key asks for. What a block is short of is owed to
 * the next ones and never lost: between two turns the song is ahead or behind by 2.5 samples at the most, 0.06 ms.
 *
 * Two decks with the same song have to make the same sound (keylock_grid.h). So as long as the tempo stands, the length of a block hangs on its number in the song and on the tempo, and on
 * nothing that this deck did before. In groups of eight blocks the longer ones stand together, for a kick that falls on a change loses a little of its attack. While the tempo moves the
 * rest goes from block to block.
 *
 * Next to a tempo of 0 the song stays as it is, not taken apart at all; what that costs is less than a cent.
 *
 * Numbers only: no allocation, no lock, no library call. */
#ifndef SC_KEYLOCK_TURNS_H
#define SC_KEYLOCK_TURNS_H

#include <stdint.h>

#ifndef SC_TURNS_GROUP
#define SC_TURNS_GROUP 8 /* blocks */
#endif
#define SC_TURNS_NEAR 0.00055 /* so near to a stretch of 1 the song stays as it is: 0.95 cents */

struct sc_turns {
    double was;     /* what the block before was to give, below 0: a start */
    double number;  /* of the block that is at it, in the song */
    double rest;    /* so far beside the library's own places it stands when nothing is owed (keylock_curve.h, `aside`) */
    int length;     /* what the library shall make of it; 0: Engine's own way */
};

static inline double sc_turns_floor(double x) {
    const int64_t n = (int64_t)x;
    return (double)(n - (x < (double)n));
}
static inline double sc_turns_round(double x) { return sc_turns_floor(x + 0.5); }

/* So many samples are made of the song up to block `number` when one block is to give x of them. */
static inline double sc_turns_made(double number, double x) {
    const double group = sc_turns_floor(number / SC_TURNS_GROUP), in = number - group * SC_TURNS_GROUP;
    const double from = sc_turns_round(group * SC_TURNS_GROUP * x), all = sc_turns_round((group + 1) * SC_TURNS_GROUP * x) - from;
    const double low = sc_turns_floor(all / SC_TURNS_GROUP), longer = all - low * SC_TURNS_GROUP;
    /* the longer ones at the end of one group and at the beginning of the next */
    const double odd = group - 2 * sc_turns_floor(group / 2), before = odd > 0 ? (in < longer ? in : longer) : (in > SC_TURNS_GROUP - longer ? in - (SC_TURNS_GROUP - longer) : 0);
    return from + in * low + before;
}

/* The length of the block with that number. owed: samples that the song is behind. */
static inline int sc_turns_next(struct sc_turns *t, double x, double number, double owed) {
    const double low = sc_turns_floor(x);
    double length;
    if (t->was == x || t->was < 0) length = sc_turns_made(number + 1, x) - sc_turns_made(number, x);
    else {
        length = sc_turns_round(x + (owed > -8 && owed < 8 ? owed : 0));
        if (length < low) length = low;
        if (length > low + (x > low)) length = low + (x > low);
    }
    t->was = x;
    t->number = number;
    return (int)length;
}

/* How far the song is ahead of the exact time at the beginning of a block. */
static inline double sc_turns_wander(double number, double x) { return number * x - sc_turns_made(number, x); }

static inline int sc_turns_near(double stretch, float key) { return key == 1.0f && stretch > 1 - SC_TURNS_NEAR && stretch < 1 + SC_TURNS_NEAR; }

#endif
