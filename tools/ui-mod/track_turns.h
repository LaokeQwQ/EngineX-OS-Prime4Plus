/* The job that saves a song's tempo waits for the one that saves the song.
 *
 * Engine writes a row of its Track table whole. After an analysis two of its background jobs do that to the same row at about the same
 * time. "Saving track" writes the deck's song: key, beat grid, overview and the "analysed" mark. "Updating track BPM", which the deck's
 * new tempo starts, reads the row, puts the tempo in and writes all of it back. When it reads while the first one is still at it, the row
 * from before the analysis comes back: the song counts as never analysed, its key is missing in every list, and the next load analyses it
 * again. The official Engine 5.4.0 loses 2 to 4 of 100 newly analysed songs like that.
 *
 * So the tempo waits while a song is being saved. Never the other way round. For every song the tempo job runs twice: about half a second
 * before the analysis ends, and again when the save has begun. When the drive is so slow that the first one is still at it and the save
 * waits for it, the deck's copy is told of the old row as that one ends: the save then writes the mark and no key, and a song with the
 * mark is not analysed again. (0.9 s held on purpose in the real Engine: 12 of 48 keys gone with a save that waits, 2 of 48 in the
 * official way.) A save that goes on at once tells the tempo job's copy instead, as in the official Engine.
 *
 * A save notes when it began, 0 when it is over. One older than SC_SAVE_LIMIT_NS does not count: a job left by a C++ exception never says
 * that it is over, and no wait may be without an end. A job that waits keeps one of the eight threads all of Engine's jobs share, and a
 * load is a job too, so SC_SAVE_WAITING wait at most; one more goes on at once, as in the official Engine. */
#ifndef SC_TRACK_TURNS_H
#define SC_TRACK_TURNS_H

#include <stdint.h>
#include <time.h>

#ifndef SC_SAVE_LIMIT_NS
#define SC_SAVE_LIMIT_NS 10000000000ull
#endif
#define SC_SAVE_WAITING 3
#define SC_SAVES 4              /* songs saved at a time that are waited for, one for each deck */
#define SC_SAVE_PAUSE_NS 2000000 /* between two looks; a row takes a few ms to write, and nobody waits for the tempo job */

struct sc_saves {
    uint64_t began[SC_SAVES];
    int waiting;
};

static uint64_t sc_save_now(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint64_t)t.tv_sec * 1000000000u + (uint64_t)t.tv_nsec;
}

// Notes that a save begins, without a wait. Returns its place, -1 when there is none; *mine is for sc_save_end.
static int sc_save_begin(struct sc_saves *s, uint64_t *mine) {
    for (int i = 0; i < SC_SAVES; i++) {
        uint64_t began = __atomic_load_n(&s->began[i], __ATOMIC_ACQUIRE);
        *mine = sc_save_now(); // after the look, so a save is never newer than this
        if ((!began || *mine - began > SC_SAVE_LIMIT_NS) &&
            __atomic_compare_exchange_n(&s->began[i], &began, *mine, 0, __ATOMIC_ACQ_REL, __ATOMIC_RELAXED))
            return i;
    }
    return -1;
}

// Over, unless the place was given to another save in the meantime.
static void sc_save_end(struct sc_saves *s, int place, uint64_t mine) {
    if (place >= 0) __atomic_compare_exchange_n(&s->began[place], &mine, 0, 0, __ATOMIC_RELEASE, __ATOMIC_RELAXED);
}

// Until no save is at it that had begun before. Only the wait is counted: an exception in the job itself cannot leave a count behind.
static void sc_save_wait(struct sc_saves *s) {
    if (__atomic_fetch_add(&s->waiting, 1, __ATOMIC_ACQ_REL) < SC_SAVE_WAITING)
        for (int i = 0; i < SC_SAVES; i++) {
            const uint64_t began = __atomic_load_n(&s->began[i], __ATOMIC_ACQUIRE);
            while (began && __atomic_load_n(&s->began[i], __ATOMIC_ACQUIRE) == began && sc_save_now() - began <= SC_SAVE_LIMIT_NS)
                nanosleep(&(struct timespec){0, SC_SAVE_PAUSE_NS}, NULL);
        }
    __atomic_fetch_sub(&s->waiting, 1, __ATOMIC_ACQ_REL);
}

#endif
