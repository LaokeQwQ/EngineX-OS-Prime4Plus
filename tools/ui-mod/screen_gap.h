/* When the screen stood still, and what went on meanwhile (#506: "occasional display / waveform freeze, this no longer affects the audio"). No log said anything about it.
 *
 * While the deck view is seen, its waveforms ask for a new picture all the time, and the drawing thread hands one over some fifty times a second. So a moment without a
 * new picture is one of two things:
 *   asked, not drawn   a waveform had asked, and the drawing thread did not get it done
 *   not even asked     Engine's main thread, which asks, was busy or waited for something. If it only slept in its event loop, nothing was to be drawn: no gap
 * Neither counts when the waveforms were not asking before and after it: another page was opened, or closed.
 *
 * The drawing thread and the main thread only note times. A thread of its own looks twenty times a second how the two are doing, which costs it two small reads, and at
 * all others only when a picture is late, once in ten seconds at the most. All times in ns of one clock.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later WITH EngineX-exception (see LICENSE-EXCEPTION) */
#ifndef ENGINEX_SCREEN_GAP_H
#define ENGINEX_SCREEN_GAP_H

#include <stdint.h>

#define SC_SCREEN_LONG 120000000u  /* ns: seven pictures. A DJ sees a waveform hang from about there on */
#define SC_SCREEN_AFTER 150000000u /* and this long after it the waveforms have to ask again */
enum { SC_SCREEN_RUNS = 10, SC_SCREEN_SURE = 50 }; /* so many pictures in a row, each asked for: the deck view is seen; and no more than so many are counted, */
enum { SC_SCREEN_OTHER = 5 };      /* for each picture that nobody asked for, another page's, a clock's, takes so many away */

struct sc_screen_gap { uint64_t from, to, asked; uint32_t number; }; /* asked: the first time after `from`; 0: never */
struct sc_screen {
    uint64_t shown;                /* drawing thread: the last picture was handed over */
    uint32_t run, gaps;
    uint64_t first, last;          /* main thread: a waveform that is seen asked, the first time since that picture and the last time at all */
    struct sc_screen_gap gap;      /* the last one; number is written last */
};

/* Main thread: a waveform that is seen asks for a picture. */
static inline void sc_screen_ask(struct sc_screen *s, uint64_t now) {
    uint64_t none = 0u;
    __atomic_store_n(&s->last, now, __ATOMIC_RELAXED);
    if (!__atomic_load_n(&s->first, __ATOMIC_RELAXED)) (void)__atomic_compare_exchange_n(&s->first, &none, now, 0, __ATOMIC_RELAXED, __ATOMIC_RELAXED);
}

/* Drawing thread: a picture has been handed over. */
static inline void sc_screen_shown(struct sc_screen *s, uint64_t now) {
    const uint64_t from = __atomic_load_n(&s->shown, __ATOMIC_RELAXED), asked = __atomic_exchange_n(&s->first, 0u, __ATOMIC_RELAXED);
    const uint64_t a = asked > now ? 0u : (asked > from ? asked : 0u);
    if (asked > now) { uint64_t none = 0u; (void)__atomic_compare_exchange_n(&s->first, &none, asked, 0, __ATOMIC_RELAXED, __ATOMIC_RELAXED); }
    __atomic_store_n(&s->shown, now, __ATOMIC_RELEASE);
    const uint32_t run = __atomic_load_n(&s->run, __ATOMIC_RELAXED);
    if (from && now >= from && now - from >= SC_SCREEN_LONG) {
        if (run >= SC_SCREEN_RUNS) {
            const uint32_t n = __atomic_load_n(&s->gap.number, __ATOMIC_RELAXED);
            __atomic_store_n(&s->gap.from, from, __ATOMIC_RELAXED);
            __atomic_store_n(&s->gap.to, now, __ATOMIC_RELAXED);
            __atomic_store_n(&s->gap.asked, a, __ATOMIC_RELAXED);
            __atomic_store_n(&s->gap.number, n + 1u, __ATOMIC_RELEASE);
        }
        __atomic_store_n(&s->run, 0u, __ATOMIC_RELAXED);
    } else {
        __atomic_store_n(&s->run, asked ? run + (run < SC_SCREEN_SURE) : run > SC_SCREEN_OTHER ? run - SC_SCREEN_OTHER : 0u, __ATOMIC_RELAXED);
    }
}

enum sc_screen_say { SC_SCREEN_NOTHING, SC_SCREEN_LATER, SC_SCREEN_DRAWING, SC_SCREEN_MAIN };
/* The watcher, about a gap that is over. main: did Engine's main thread do or wait for anything but its event loop in it? 1, 0, or -1: nobody has looked. */
static inline enum sc_screen_say sc_screen_judge(const struct sc_screen *s, const struct sc_screen_gap *g, uint64_t now, int main) {
    const uint64_t last = __atomic_load_n(&s->last, __ATOMIC_RELAXED);
    if (now < g->to || now - g->to < SC_SCREEN_AFTER) return SC_SCREEN_LATER;
    if (last + 20000000u < g->to) return SC_SCREEN_NOTHING;
    if (g->asked && g->to >= g->asked && g->to - g->asked >= SC_SCREEN_LONG / 2u) return SC_SCREEN_DRAWING;
    return main ? SC_SCREEN_MAIN : SC_SCREEN_NOTHING; /* they ask again; -1: nobody has looked, and it is said all the same */
}

/* Is the picture late at this moment? */
static inline int sc_screen_stands(const struct sc_screen *s, uint64_t now) {
    const uint64_t shown = __atomic_load_n(&s->shown, __ATOMIC_ACQUIRE);
    return shown && now > shown && now - shown >= SC_SCREEN_LONG / 2u && now - shown < UINT64_C(5000000000) && __atomic_load_n(&s->run, __ATOMIC_RELAXED) >= SC_SCREEN_RUNS;
}

/* "ran waited turns" of /proc/<pid>/task/<tid>/schedstat: ns on a core, and ready for one that others had. */
static inline int sc_screen_times(const char *text, uint64_t v[2]) {
    for (int k = 0; k < 2; k++) {
        if (*text < '0' || *text > '9') return 0;
        for (v[k] = 0u; *text >= '0' && *text <= '9'; text++) v[k] = v[k] * 10u + (uint64_t)(*text - '0');
        while (*text == ' ') text++;
    }
    return 1;
}

#endif
