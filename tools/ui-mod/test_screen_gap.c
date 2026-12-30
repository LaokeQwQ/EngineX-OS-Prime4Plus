/*
 * EngineX OS — the log says when the screen stood still, and why (#506)
 *
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_screen_gap.c -ldl -lpthread -lm -o test_screen_gap && ./test_screen_gap
 *
 * "Occasional display / waveform freeze", said the owner of a PRIME 4, and no log of theirs had a word about it. The hook itself is here, with a main thread that lets
 * the waveforms ask for pictures as Engine's does, a thread that draws them, and what can go wrong between the two: the main thread computes, or waits for a lock; the
 * drawing thread waits; somebody else has all cores. Each is one line with the right reason. And nothing is said about a page that was opened, a screen that has nothing to
 * draw, a list, one late picture; and never more than one line in ten seconds.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#define ENGINE_UI_HOOK_TEST 1
int hook_test_engine = 1;
#include "engine_ui_hook.c"

#include <assert.h>

static char heard[1 << 16];
static int log_read = -1;
static void log_begin(void) {
    int p[2];
    assert(pipe2(p, O_CLOEXEC | O_NONBLOCK) == 0 && dup2(p[1], STDERR_FILENO) == STDERR_FILENO);
    close(p[1]);
    log_read = p[0];
}
static const char *log_take(void) {
    size_t used = 0;
    ssize_t n;
    while ((n = read(log_read, heard + used, sizeof heard - 1 - used)) > 0) used += (size_t)n;
    heard[used] = 0;
    return heard;
}

/* First the rules alone, by times that are made up. */
static struct sc_screen s;
static uint64_t now = 1000000000u;
static void pictures(int n, int ask, uint64_t every) {
    for (int i = 0; i < n; i++) {
        if (ask) sc_screen_ask(&s, now + 1000000u);
        now += every;
        sc_screen_shown(&s, now);
    }
}
static enum sc_screen_say judged(int main) {
    const uint64_t at = now;
    pictures(12, 1, 18000000u);
    const enum sc_screen_say r = sc_screen_judge(&s, &s.gap, at + SC_SCREEN_AFTER + 1u, main);
    return r;
}
static void rules(void) {
    enum { FRAME = 18000000 };
    pictures(200, 1, FRAME);
    assert(s.gap.number == 0u);
    pictures(3, 1, 60000000u);                          /* three slow pictures are no gap */
    assert(s.gap.number == 0u);
    pictures(30, 1, FRAME);
    assert(!sc_screen_stands(&s, now + 30000000u) && sc_screen_stands(&s, now + 70000000u) && !sc_screen_stands(&s, now + UINT64_C(6000000000)));
    pictures(1, 1, 300000000u);                         /* asked at once, drawn 300 ms later */
    assert(s.gap.number == 1u && s.gap.to - s.gap.from == 300000000u && s.gap.asked && judged(0) == SC_SCREEN_DRAWING);
    pictures(30, 1, FRAME);
    now += 400000000u;                                  /* nobody asked for so long: the main thread was somewhere */
    pictures(1, 1, FRAME);
    assert(s.gap.number == 2u && sc_screen_judge(&s, &s.gap, now, 1) == SC_SCREEN_LATER && judged(1) == SC_SCREEN_MAIN);
    pictures(30, 1, FRAME);
    now += 400000000u;
    pictures(1, 1, FRAME);
    assert(s.gap.number == 3u && judged(0) == SC_SCREEN_NOTHING); /* it slept in its event loop: there was nothing to draw */
    pictures(30, 1, FRAME);                             /* the browser opens: the main thread builds it, and the waveforms ask no more */
    now += 400000000u;
    pictures(20, 0, FRAME);
    assert(s.gap.number == 4u && sc_screen_judge(&s, &s.gap, now, 1) == SC_SCREEN_NOTHING);
    pictures(3, 0, 900000000u);                         /* a list that rests, its clock goes on */
    assert(s.gap.number == 4u);
    pictures(5000, 1, FRAME);                           /* an hour of the deck view, then the browser is scrolled for a moment: from there on nothing is late there */
    assert(sc_screen_stands(&s, now + 70000000u));
    pictures(9, 0, FRAME);
    assert(!sc_screen_stands(&s, now + 70000000u));
    uint64_t v[2];
    assert(sc_screen_times("123456789 42 7\n", v) && v[0] == 123456789u && v[1] == 42u && !sc_screen_times("", v) && !sc_screen_times("x 1", v));
    struct sc_screen future = {.shown = 2000000000u, .run = SC_SCREEN_RUNS};
    sc_screen_shown(&future, 1000000000u);
    assert(future.gap.number == 0u);
    struct sc_screen_gap unknown = {.from = 1u, .to = 1000000000u, .asked = 0u};
    future.last = unknown.to;
    assert(sc_screen_judge(&future, &unknown, unknown.to + SC_SCREEN_AFTER + 1u, -1) == SC_SCREEN_MAIN && sc_screen_judge(&future, &unknown, unknown.to + SC_SCREEN_AFTER + 1u, 0) == SC_SCREEN_NOTHING);
    /* A waveform had just asked when the browser came over it: they do not ask again, no gap. Seen again after it, it is one. */
    struct sc_screen_gap covered = {.from = 1u, .to = 1000000000u, .asked = 850000001u};
    future.last = covered.asked;
    assert(sc_screen_judge(&future, &covered, covered.to + SC_SCREEN_AFTER + 1u, 1) == SC_SCREEN_NOTHING);
    future.last = covered.to + 1u;
    assert(sc_screen_judge(&future, &covered, covered.to + SC_SCREEN_AFTER + 1u, -1) == SC_SCREEN_DRAWING);
}

/* Then the hook, its watcher and real threads. */
static pthread_mutex_t held = PTHREAD_MUTEX_INITIALIZER;
static int stop, main_does, draw_does; /* 1: computes for 300 ms, 2: waits for a lock so long, 3: asks no more */
static uint64_t ms(void) { return sound_gap_now() / 1000000u; }
static void computes(uint64_t for_ms) { for (const uint64_t end = ms() + for_ms; ms() < end;) {} }
static void nap(int n) { struct pollfd none = {.fd = -1}; (void)poll(&none, 1, n); } /* as an event loop does */
static void *engine_main(void *arg) {
    (void)arg;
    prctl(PR_SET_NAME, "EMain", 0, 0, 0);
    while (!__atomic_load_n(&stop, __ATOMIC_RELAXED)) {
        const int does = __atomic_load_n(&main_does, __ATOMIC_ACQUIRE);
        if (does == 1) computes(300);
        if (does == 2) { pthread_mutex_lock(&held); pthread_mutex_unlock(&held); }
        if (does == 1 || does == 2) __atomic_store_n(&main_does, 0, __ATOMIC_RELEASE);
        if (does != 3) screen_asked();
        nap(16);
    }
    return NULL;
}
static void *drawing(void *arg) {
    (void)arg;
    prctl(PR_SET_NAME, "SceneGraph", 0, 0, 0);
    while (!__atomic_load_n(&stop, __ATOMIC_RELAXED)) {
        const int does = __atomic_load_n(&draw_does, __ATOMIC_ACQUIRE);
        if (does == 1) computes(300);
        if (does == 2) usleep(300000);
        if (does) __atomic_store_n(&draw_does, 0, __ATOMIC_RELEASE);
        if (__atomic_load_n(&screen_gap.first, __ATOMIC_RELAXED)) screen_shown();
        usleep(16000);
    }
    return NULL;
}
static void *analyses(void *arg) {
    (void)arg;
    prctl(PR_SET_NAME, "OfflineAnalyzer", 0, 0, 0);
    while (!__atomic_load_n(&stop, __ATOMIC_RELAXED)) computes(5);
    return NULL;
}

int main(void) {
    rules();
    log_begin();
    pthread_t t[3];
    assert(!pthread_create(&t[0], NULL, engine_main, NULL) && !pthread_create(&t[1], NULL, drawing, NULL) && !pthread_create(&t[2], NULL, analyses, NULL));
    static struct screen_look w = {.main = -1};
    static const struct { int main, draw, holds; const char *has, *has2, *why; } events[] = {
        {0, 0, 0, NULL, NULL, "all is well"},
        {1, 0, 0, "Engine's main thread did not ask for a picture; drawing: ", " OfflineAnalyzer/", "the main thread computes"},
        {2, 0, 1, "Engine's main thread did not ask for a picture; drawing: ", " OfflineAnalyzer/", "the main thread waits for a lock"},
        {0, 1, 0, "a picture was asked for after ", " SceneGraph/", "the drawing thread computes"},
        {0, 2, 0, "a picture was asked for after ", " OfflineAnalyzer/", "the drawing thread waits"},
        {3, 0, 0, NULL, NULL, "the deck view is hidden"},
    };
    for (unsigned e = 0; e < sizeof events / sizeof *events; e++) {
        int right = 0;
        for (int turn = 0; turn < 8 && !right; turn++) { /* a busy host makes gaps of its own */
            w.said = 0; /* the ten seconds are over */
            for (const uint64_t end = ms() + 700; ms() < end;) { usleep(50000); (void)screen_look(&w, sound_gap_now()); }
            (void)log_take();
            w.said = w.searched = 0;
            if (events[e].holds) pthread_mutex_lock(&held);
            __atomic_store_n(&main_does, events[e].main, __ATOMIC_RELEASE);
            __atomic_store_n(&draw_does, events[e].draw, __ATOMIC_RELEASE);
            int lines = 0, let = 0;
            for (const uint64_t begin = ms(), end = begin + 1200; ms() < end;) {
                usleep(50000);
                if (events[e].holds && !let && ms() - begin > 300) { let = 1; pthread_mutex_unlock(&held); }
                lines += screen_look(&w, sound_gap_now());
            }
            const char *said = log_take(), *at = strstr(said, "the screen stood still for "), *work = strstr(said, "main thread: ");
            printf("%-32s %s", events[e].why, *said ? said : "nothing\n");
            if (!events[e].has) {
                right = !lines && !at;
            } else if (lines == 1 && at && work && strstr(said, events[e].has) && strstr(said, events[e].has2)) {
                const long lasted = strtol(at + strlen("the screen stood still for "), NULL, 10), worked = strtol(work + strlen("main thread: "), NULL, 10);
                right = lasted >= 250 && lasted < 900 && (events[e].main == 1 ? worked > 60 : worked < 60);
            }
            __atomic_store_n(&main_does, 0, __ATOMIC_RELEASE);
        }
        if (!right) { printf("FAIL: %s\n", events[e].why); return 1; }
    }
    __atomic_store_n(&main_does, 0, __ATOMIC_RELEASE);
    /* A screen that hangs again and again: one line in ten seconds, with how many there were. */
    w.said = sound_gap_now();
    w.omitted = 0;
    int lines = 0;
    for (int k = 0; k < 3; k++) {
        for (const uint64_t end = ms() + 500; ms() < end;) { usleep(50000); lines += screen_look(&w, sound_gap_now()); }
        __atomic_store_n(&draw_does, 2, __ATOMIC_RELEASE);
        for (const uint64_t end = ms() + 700; ms() < end;) { usleep(50000); lines += screen_look(&w, sound_gap_now()); }
    }
    const uint32_t omitted = w.omitted;
    if (lines || omitted < 3u) { printf("FAIL: %d lines within ten seconds, %u left out\n", lines, omitted); return 1; }
    w.said = 1;
    w.searched = 0;
    __atomic_store_n(&draw_does, 2, __ATOMIC_RELEASE);
    for (const uint64_t end = ms() + 900; ms() < end;) { usleep(50000); lines += screen_look(&w, sound_gap_now()); }
    if (lines != 1 || !strstr(log_take(), " more since the last line, up to ")) { puts("FAIL: the next line does not say how many there were"); return 1; }
    __atomic_store_n(&stop, 1, __ATOMIC_RELAXED);
    for (int i = 0; i < 3; i++) pthread_join(t[i], NULL);
    puts("test_screen_gap: when the screen stood still, who held it up, and nothing else: PASS");
    return 0;
}
