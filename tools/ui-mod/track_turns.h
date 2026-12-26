/* The job that saves a song's tempo waits for the ones that save the song and its cover.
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
 * The same tempo job loses covers (#584). A song that is new to a drive is loaded with what its file says; then "Re-importing track
 * metadata" reads the row, makes the small picture of the cover, which takes the longer the larger the cover is, and writes the row with
 * it. When the tempo is written in between, Engine tells that job's copy of the row without a cover, and the job writes the song without
 * one. The deck still shows it, taken from the file; at the next load it is gone, on the deck and on the jog wheel, and no later load brings
 * it back. Official Engine 5.4.0 with covers of 3000 x 3000: 6 of 12 lost, always and only when the tempo was written in between.
 * So the tempo waits for this job, too. It starts by itself, about when the song is on the deck, so it can also begin while a tempo is being
 * written: then it lets that one end first, for SC_TEMPO_LIMIT_NS at most. It works in the background: no load waits here.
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
#define SC_SAVES 8              /* songs saved and covers made at a time that are waited for, one of each for each deck */
#define SC_TEMPO_LIMIT_NS 200000000ull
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

// Is one at it now?
static int sc_save_busy(struct sc_saves *s) {
    __atomic_thread_fence(__ATOMIC_SEQ_CST); // after our own note: of two that begin at once, one sees the other
    for (int i = 0; i < SC_SAVES; i++) {
        const uint64_t began = __atomic_load_n(&s->began[i], __ATOMIC_ACQUIRE);
        if (began && sc_save_now() - began <= SC_SAVE_LIMIT_NS) return 1;
    }
    return 0;
}

// The tempo job's turn: after everything in `saves`, and noted in `tempos` while it writes. A cover that begins in that moment goes first.
static int sc_tempo_begin(struct sc_saves *saves, struct sc_saves *tempos, uint64_t *mine) {
    for (int look = 0;; look++) {
        sc_save_wait(saves);
        const int place = sc_save_begin(tempos, mine);
        if (look == 2 || !sc_save_busy(saves)) return place;
        sc_save_end(tempos, place, *mine);
    }
}

// The cover job's turn: noted at once, then a tempo that is being written may end. Counted with the tempo jobs that wait.
static int sc_cover_begin(struct sc_saves *saves, struct sc_saves *tempos, uint64_t *mine) {
    const int place = sc_save_begin(saves, mine);
    if (__atomic_fetch_add(&saves->waiting, 1, __ATOMIC_ACQ_REL) < SC_SAVE_WAITING)
        for (const uint64_t from = sc_save_now(); sc_save_busy(tempos) && sc_save_now() - from < SC_TEMPO_LIMIT_NS;)
            nanosleep(&(struct timespec){0, SC_SAVE_PAUSE_NS}, NULL);
    __atomic_fetch_sub(&saves->waiting, 1, __ATOMIC_ACQ_REL);
    return place;
}

#endif
