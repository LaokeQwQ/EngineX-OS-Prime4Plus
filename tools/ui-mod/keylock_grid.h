/* Two decks with the same song and Key Lock play the same samples (#544).
 *
 * The time stretcher works on blocks of 512 frames of the song (256 to 2048 by its rate). What it makes of a place depends on where its blocks lie, and
 * officially they lie wherever a deck was begun: two decks with the same song are strangers above a few kHz, and their sum has holes that wander. It has
 * no other memory that lasts. So every deck is begun on one grid of the song, the next multiple of a block; the frames in front of it, 11 ms at most, are
 * played without the stretcher, as with Key Lock off. (The library plays the first 22 ms of its own like that, too.)
 *
 * Then both make the same sound, but not at the same time: Engine takes a deck's place in what was made as a whole sample, names what it has anew at every
 * step of SYNC, and lets the library be up to 5 samples off before it corrects anything. Every start and every bend leaves another rest, up to 0.2 ms. So the
 * place in the song of every sample that is given out is reckoned here: the library takes 512 frames and makes a whole number of samples of them, and
 * where those stand is known. What differs from the place Engine reads it at is made up for by the places of the curve (keylock_curve.h). Slowly, and not
 * while the tempo moves: Engine names what it has anew at every step of that, and to go after each of them would be heard as a trembling of high tones.
 *
 * All numbers: `frame` is one of the song as Engine's reader counts it, `sample` one of the output. No allocation, no lock, no library call. */
#ifndef SC_KEYLOCK_GRID_H
#define SC_KEYLOCK_GRID_H

#include <stdint.h>

enum {
    SC_GRID_LENGTHS = 8,
    SC_GRID_FIRST = 6,  /* blocks after a start until all that is reckoned from is there */
    SC_GRID_STOOD = 24, /* blocks for which a tempo has to stand still, a quarter of a second */
};

struct sc_grid {
    char *reader;                    /* Engine's; NULL: this one was begun the official way */
    double begun;                    /* the frame the library began at */
    double fed;                      /* frames it took since */
    double start;                    /* a start: the place that was asked for, */
    int gap;                         /* so many frames come before the grid, */
    float part;                      /* and the place itself lies so far behind the first of them */
    int begins;                      /* it is being started, with a resampler in front: */
    int song, whole, units;          /* the song's rate; so many of its frames are so many of the unit's */
    int block, tail, blocks;         /* frames in a block; from the newest frame it took to the one the newest sample is made for; blocks since the start */
    int stood;                       /* blocks since the tempo has moved last */
    double stretch;                  /* and what it was */
    float length[SC_GRID_LENGTHS];   /* samples made of the last blocks, the newest first, before the curve */
};

/* The official curve through four samples, between the two in the middle: for the gap in front of the grid, and in keylock_curve.h for the few places that still wait
 * when the choice goes back to `stock`. */
static inline float sc_curve_four(const float *x, float f) {
    const float c = 0.5f * (x[1] - x[-1]), b = x[-1] - 2.5f * x[0] + 2.0f * x[1] - 0.5f * x[2], a = 0.5f * (x[2] - x[-1]) + 1.5f * (x[0] - x[1]);
    return ((a * f + b) * f + c) * f + x[0];
}

/* Whole part and rest downwards, without the C library. */
static inline double sc_grid_floor(double x) {
    const int64_t n = (int64_t)x;
    return (double)(n - (x < (double)n));
}
/* The next place of the grid. */
static inline double sc_grid_next(double frame, int block) { return -sc_grid_floor(-frame / block) * block; }

/* A song's rate over the unit's: how many of its frames make a whole number of the unit's. */
static inline int sc_grid_whole(int song, int rate) {
    int a = song, b = rate;
    while (b > 0) {
        const int rest = a % b;
        a = b;
        b = rest;
    }
    return a > 0 ? song / a : 1;
}

static inline void sc_grid_begin(struct sc_grid *g, double begun, int block, int tail) {
    g->begun = begun;
    g->fed = 0;
    g->block = block;
    g->tail = tail;
    g->blocks = 0;
    g->stretch = 0;
    for (int i = 0; i < SC_GRID_LENGTHS; i++) g->length[i] = 0;
}

/* The sound between the place and the grid: the song, at the speed that the tempo asks for, up to the frame the library begins with, through the curve of a deck
 * without Key Lock. How many samples. */
static inline int sc_grid_gap(const struct sc_grid *g, int gap, float stretch, float *const *in, float *const *out) {
    const int n = gap > 0 ? (int)(((float)gap - g->part) * stretch) : 0;
    for (int i = 0; i < n; i++) {
        // Never in front of what was given: a deck that starts before its song, through a resampler, can have begun a few frames behind the place that was asked for.
        const float back = (float)gap - (float)(n - i) / stretch, at = back > 0 ? back : 0;
        const int whole = (int)at;
        for (unsigned c = 0; c < 2; c++) {
            const float four[4] = {in[c][whole > 0 ? whole - 1 : 0], in[c][whole], in[c][whole + 1], in[c][whole + 2]};
            out[c][i] = sc_curve_four(four + 1, at - (float)whole);
        }
    }
    return n > 0 ? n : 0;
}

/* The library made n samples of what it took last: of how many blocks, and how long is each. step: the curve's, stretch: what Engine asked for. */
static inline int sc_grid_made(struct sc_grid *g, int n, float step, float stretch) {
    const float one = stretch * step * (float)g->block;
    int blocks = one > 1.0f ? (int)((float)n / one + 0.5f) : 1;
    if (blocks < 1) blocks = 1;
    for (int b = 0; b < blocks && b < SC_GRID_LENGTHS; b++) {
        for (int i = SC_GRID_LENGTHS - 1; i > 0; i--) g->length[i] = g->length[i - 1];
        g->length[0] = (float)n / (float)blocks;
    }
    g->blocks += blocks;
    return blocks;
}

/* Can the place be reckoned, and is it time to do so? Every block the library took has to be one that it made. stretch: Engine's own. */
static inline int sc_grid_rests(struct sc_grid *g, double stretch) {
    if (stretch != g->stretch) {
        g->stood = g->stretch != 0 ? 0 : SC_GRID_STOOD; /* a start: it has not moved */
        g->stretch = stretch;
    }
    if (g->stood < SC_GRID_STOOD) g->stood++;
    return g->stood >= SC_GRID_STOOD && g->blocks >= SC_GRID_FIRST && g->fed == (double)(g->blocks + 4) * g->block;
}

/* The frame that a sample stands for, `back` samples (before the curve) in front of the end of what was made. */
static inline double sc_grid_frame(const struct sc_grid *g, double back) {
    double frame = g->begun + g->fed - g->tail;
    int i = 0;
    back += 4.0 * g->block + 1;      /* so many are still in the library: half of a window */
    for (; i < SC_GRID_LENGTHS - 1 && g->length[i + 1] > 0 && back > g->length[i]; i++) {
        back -= g->length[i];
        frame -= g->block;
    }
    return g->length[i] > 0 ? frame - back * g->block / g->length[i] : frame;
}

#endif
