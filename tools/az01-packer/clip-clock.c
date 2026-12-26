//go:build ignore

/* Sandbox only (clip-recorder.sh), never shipped: films the real Engine on a host that draws the screen in software.
 *
 * Preloaded into Engine (after the UI hook, before the stand-in sound card) and into enginex-dvsd. It changes one thing, the time:
 *   - every clock those programs read and every timed wait they make runs at the rate in the shared page CLIP_CLOCK (struct page below;
 *     the driver sets 1 while it prepares and 1/8, say, while it films). The stand-in sound card takes its pace from the same clock.
 *   - eglSwapBuffers waits for the next of 60 refreshes a second of that time, as a unit's screen does.
 * While page.rec is set, every refresh's picture goes to CLIP_VIDEO (RGBA, bottom line first, 60 a second: a refresh without a new
 * picture gets the last one again) and the master output to CLIP_AUDIO (int16 stereo at the card's rate). CLIP_LOG gets the refresh
 * number of the first picture, the time of the first sound, and one line for every refresh that came too late and every gap in the
 * sound: a film without such lines is one a unit would have shown.
 * How slow it has to be depends on the picture and on what else the host does, so the camera finds it: a refresh that comes too late makes
 * the time a quarter slower, long ease a little faster again, never faster than the driver set it.
 * CPU clocks are left alone, and so are kernel timeouts of sockets.
 *
 * build: <cc> -O2 -Wall -Wextra -Werror -shared -fPIC -o clip-clock.so clip-clock.c -ldl     (cc: arm-linux-gnueabihf-gcc or gcc)
 * test:  test_clip_clock.py
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <sys/mman.h>
#include <unistd.h>

#define SEC 1000000000ll
#define SLICE (200 * 1000000ll) /* the longest real wait in one piece: the rate can change meanwhile */

struct page {
    uint32_t seq;      /* odd while the driver writes */
    uint32_t num, den; /* shown time runs num/den as fast as real time; num 0: as it is */
    uint32_t rec;
    int64_t real0, shown0; /* CLOCK_MONOTONIC, ns, at the last change */
    int64_t date;          /* shown CLOCK_REALTIME - shown CLOCK_MONOTONIC */
};

/* struct timespec with 64-bit seconds; the same bytes on aarch64 and in armhf's time64 calls. ts32: armhf's older calls. */
struct ts64 { int64_t s; int32_t n, pad; };
struct ts32 { int32_t s, n; };
enum { MONO = 1, MONO_RAW = 4, MONO_COARSE = 6, BOOT = 7, REAL = 0, REAL_COARSE = 5 };

#if defined(__arm__)
#define T64(name) "__" name "64"
#define TIMERFD "__timerfd_settime64"
#define NANOSLEEP "__clock_nanosleep_time64"
#else
#define T64(name) name
#define TIMERFD "timerfd_settime"
#define NANOSLEEP "clock_nanosleep"
#endif
#define SYMBOL(ret, own, symbol, ...) ret own(__VA_ARGS__) __asm__(symbol) __attribute__((visibility("default"))); ret own(__VA_ARGS__)

static void *next(const char *name) {
    void *p = dlsym(RTLD_NEXT, name);
    if (!p) { fprintf(stderr, "clip-clock: no %s\n", name); abort(); }
    return p;
}
#define NEXT(type, name) ({ static __typeof__(type) fn_; __typeof__(type) f_ = __atomic_load_n(&fn_, __ATOMIC_ACQUIRE); \
    if (!f_) { f_ = (__typeof__(type))next(name); __atomic_store_n(&fn_, f_, __ATOMIC_RELEASE); } f_; })

/* ---- the clock ---- */
static const struct page *page_of(void) {
    static const struct page none, *page;
    const struct page *p = __atomic_load_n(&page, __ATOMIC_ACQUIRE);
    if (p) return p;
    const char *path = getenv("CLIP_CLOCK");
    int fd = path && *path ? open(path, O_RDONLY | O_CLOEXEC) : -1;
    p = &none;
    if (fd >= 0) {
        void *m = mmap(NULL, sizeof *p, PROT_READ, MAP_SHARED, fd, 0);
        if (m != MAP_FAILED) p = m;
        close(fd);
    }
    __atomic_store_n(&page, p, __ATOMIC_RELEASE);
    return p;
}

static int64_t real_now(int clock) {
    struct ts64 t = {0, 0, 0};
    NEXT(int (*)(int, struct ts64 *), T64("clock_gettime"))(clock, &t);
    return t.s * SEC + t.n;
}

static struct page page_now(void) {
    const struct page *p = page_of();
    struct page c;
    for (;;) {
        const uint32_t seq = __atomic_load_n(&p->seq, __ATOMIC_ACQUIRE);
        c = *p;
        __atomic_thread_fence(__ATOMIC_ACQUIRE);
        if (!(seq & 1u) && seq == __atomic_load_n(&p->seq, __ATOMIC_RELAXED)) return c;
    }
}

static int64_t shown_now(struct page *at) {
    *at = page_now();
    const int64_t real = real_now(MONO);
    return at->num ? at->shown0 + (real - at->real0) * (int64_t)at->num / (int64_t)at->den : real;
}

/* How long to wait in real time for `shown` ns of the shown time, one slice at most. */
static int64_t real_for(const struct page *p, int64_t shown) {
    const int64_t r = p->num ? (shown * (int64_t)p->den + (int64_t)p->num - 1) / (int64_t)p->num : shown;
    return r > SLICE ? SLICE : r;
}

static int clock_shown(int clock, int64_t *ns) { /* 0: not one of ours */
    struct page p;
    if (clock != MONO && clock != MONO_RAW && clock != MONO_COARSE && clock != BOOT && clock != REAL && clock != REAL_COARSE) return 0;
    if (!page_of()->num) return 0;
    *ns = shown_now(&p) + (clock == REAL || clock == REAL_COARSE ? p.date : 0);
    return 1;
}

/* An absolute time of the shown clocks as a time of shown CLOCK_MONOTONIC. The date is over a billion seconds, the time since the start is not. */
static int64_t deadline_of(int64_t abs) {
    if (abs <= 1000000000ll * SEC) return abs;
    const struct page p = page_now();
    return abs - (p.num ? p.date : real_now(REAL) - real_now(MONO));
}
static struct ts64 real_abs(int64_t abs, int64_t wait) { /* the same kind of clock, really */
    const int64_t t = real_now(abs > 1000000000ll * SEC ? REAL : MONO) + wait;
    return (struct ts64){t / SEC, (int32_t)(t % SEC), 0};
}

static int sleep_until(int64_t deadline) {
    for (;;) {
        struct page p;
        const int64_t left = deadline - shown_now(&p);
        if (left <= 0) return 0;
        const int64_t r = real_for(&p, left);
        struct ts64 t = {r / SEC, (int32_t)(r % SEC), 0};
        const int rc = NEXT(int (*)(int, int, const struct ts64 *, struct ts64 *), NANOSLEEP)(MONO, 0, &t, NULL);
        if (rc) return rc;
    }
}
static int64_t shown(void) { struct page p; return shown_now(&p); }

/* The calls that take a struct timespec: once per layout. */
#define TIMED_CALLS(TS, X, CLOCK_GETTIME, CLOCK_NANOSLEEP, NANO_SLEEP, COND_TIMEDWAIT, COND_CLOCKWAIT, MUTEX_TIMEDLOCK, MUTEX_CLOCKLOCK, SEM_TIMEDWAIT, SEM_CLOCKWAIT, PPOLL) \
SYMBOL(int, X##_clock_gettime, CLOCK_GETTIME, int clock, struct TS *t) { \
    int64_t ns; \
    if (!clock_shown(clock, &ns)) { \
        struct ts64 r = {0, 0, 0}; \
        const int rc = NEXT(int (*)(int, struct ts64 *), T64("clock_gettime"))(clock, &r); \
        if (!rc) *t = (struct TS){.s = r.s, .n = r.n}; \
        return rc; \
    } \
    *t = (struct TS){.s = ns / SEC, .n = (int32_t)(ns % SEC)}; \
    return 0; \
} \
SYMBOL(int, X##_clock_nanosleep, CLOCK_NANOSLEEP, int clock, int flags, const struct TS *t, struct TS *rem) { \
    (void)clock; \
    const int64_t ns = (int64_t)t->s * SEC + (int32_t)t->n, end = flags & 1 ? deadline_of(ns) : shown() + ns; \
    const int rc = sleep_until(end); \
    if (rc && rem && !(flags & 1)) { int64_t left = end - shown(); if (left < 0) left = 0; *rem = (struct TS){.s = left / SEC, .n = (int32_t)(left % SEC)}; } \
    return rc; \
} \
SYMBOL(int, X##_nanosleep, NANO_SLEEP, const struct TS *t, struct TS *rem) { \
    const int rc = X##_clock_nanosleep(MONO, 0, t, rem); \
    if (rc) { errno = rc; return -1; } \
    return 0; \
} \
SYMBOL(int, X##_cond_timedwait, COND_TIMEDWAIT, void *cond, void *mutex, const struct TS *t) { \
    return cond_wait(cond, mutex, (int64_t)t->s * SEC + (int32_t)t->n, -1); \
} \
SYMBOL(int, X##_cond_clockwait, COND_CLOCKWAIT, void *cond, void *mutex, int clock, const struct TS *t) { \
    return cond_wait(cond, mutex, (int64_t)t->s * SEC + (int32_t)t->n, clock); \
} \
SYMBOL(int, X##_mutex_timedlock, MUTEX_TIMEDLOCK, void *mutex, const struct TS *t) { \
    return abs_wait(NEXT(abs_fn, T64("pthread_mutex_clocklock")), mutex, (int64_t)t->s * SEC + (int32_t)t->n, 0); \
} \
SYMBOL(int, X##_mutex_clocklock, MUTEX_CLOCKLOCK, void *mutex, int clock, const struct TS *t) { \
    (void)clock; return abs_wait(NEXT(abs_fn, T64("pthread_mutex_clocklock")), mutex, (int64_t)t->s * SEC + (int32_t)t->n, 0); \
} \
SYMBOL(int, X##_sem_timedwait, SEM_TIMEDWAIT, void *sem, const struct TS *t) { \
    return abs_wait(NEXT(abs_fn, T64("sem_clockwait")), sem, (int64_t)t->s * SEC + (int32_t)t->n, 1); \
} \
SYMBOL(int, X##_sem_clockwait, SEM_CLOCKWAIT, void *sem, int clock, const struct TS *t) { \
    (void)clock; return abs_wait(NEXT(abs_fn, T64("sem_clockwait")), sem, (int64_t)t->s * SEC + (int32_t)t->n, 1); \
} \
SYMBOL(int, X##_ppoll, PPOLL, void *fds, unsigned long n, const struct TS *t, const void *mask) { \
    return ppoll_shown(fds, n, t ? (int64_t)t->s * SEC + (int32_t)t->n : -1, mask); \
}

static int cond_wait(void *cond, void *mutex, int64_t abs, int clock) {
    const int64_t end = deadline_of(abs);
    for (;;) {
        struct page p;
        const int64_t left = end - shown_now(&p);
        const struct ts64 t = real_abs(abs, left > 0 ? real_for(&p, left) : -SEC);
        const int rc = clock < 0 ? NEXT(int (*)(void *, void *, const struct ts64 *), T64("pthread_cond_timedwait"))(cond, mutex, &t)
                                 : NEXT(int (*)(void *, void *, int, const struct ts64 *), T64("pthread_cond_clockwait"))(cond, mutex, clock, &t);
        if (rc != ETIMEDOUT || shown() >= end) return rc;
    }
}

typedef int (*abs_fn)(void *, int, const struct ts64 *);
static int abs_wait(abs_fn fn, void *what, int64_t abs, int sets_errno) {
    const int64_t end = deadline_of(abs);
    for (;;) {
        struct page p;
        const int64_t left = end - shown_now(&p);
        const struct ts64 t = real_abs(0, left > 0 ? real_for(&p, left) : -SEC);
        const int rc = fn(what, MONO, &t), e = sets_errno ? (rc ? errno : 0) : rc;
        if (e != ETIMEDOUT || shown() >= end) return rc;
    }
}

static int ppoll_shown(void *fds, unsigned long n, int64_t timeout, const void *mask) {
    typedef int (*fn)(void *, unsigned long, const struct ts64 *, const void *);
    const fn real = NEXT(fn, T64("ppoll"));
    if (timeout < 0) return real(fds, n, NULL, mask);
    const int64_t end = timeout ? shown() + timeout : 0;
    for (;;) {
        struct page p;
        int64_t left = timeout ? end - shown_now(&p) : 0;
        const int64_t r = left > 0 ? real_for(&p, left) : 0;
        const struct ts64 t = {r / SEC, (int32_t)(r % SEC), 0};
        const int rc = real(fds, n, &t, mask);
        if (rc || !timeout || shown() >= end) return rc;
    }
}

#if defined(__arm__)
TIMED_CALLS(ts64, new, "__clock_gettime64", "__clock_nanosleep_time64", "__nanosleep64", "__pthread_cond_timedwait64", "__pthread_cond_clockwait64",
            "__pthread_mutex_timedlock64", "__pthread_mutex_clocklock64", "__sem_timedwait64", "__sem_clockwait64", "__ppoll64")
TIMED_CALLS(ts32, old, "clock_gettime", "clock_nanosleep", "nanosleep", "pthread_cond_timedwait", "pthread_cond_clockwait",
            "pthread_mutex_timedlock", "pthread_mutex_clocklock", "sem_timedwait", "sem_clockwait", "ppoll")
#else
TIMED_CALLS(ts64, new, "clock_gettime", "clock_nanosleep", "nanosleep", "pthread_cond_timedwait", "pthread_cond_clockwait",
            "pthread_mutex_timedlock", "pthread_mutex_clocklock", "sem_timedwait", "sem_clockwait", "ppoll")
#endif

SYMBOL(int, own_poll, "poll", void *fds, unsigned long n, int ms) { return ppoll_shown(fds, n, ms < 0 ? -1 : ms * 1000000ll, NULL); }
SYMBOL(int, own_poll_chk, "__poll_chk", void *fds, unsigned long n, int ms, size_t size) { (void)size; return own_poll(fds, n, ms); }
SYMBOL(int, own_usleep, "usleep", unsigned us) { return sleep_until(shown() + us * 1000ll) ? -1 : 0; }
SYMBOL(unsigned, own_sleep, "sleep", unsigned s) { return sleep_until(shown() + s * SEC) ? 1u : 0u; }

SYMBOL(int, own_epoll_pwait, "epoll_pwait", int fd, void *ev, int max, int ms, const void *mask) {
    typedef int (*fn)(int, void *, int, int, const void *);
    const fn real = NEXT(fn, "epoll_pwait");
    if (ms <= 0) return real(fd, ev, max, ms, mask);
    const int64_t end = shown() + ms * 1000000ll;
    for (;;) {
        struct page p;
        const int64_t left = end - shown_now(&p);
        const int rc = real(fd, ev, max, left > 0 ? (int)((real_for(&p, left) + 999999) / 1000000) : 0, mask);
        if (rc || shown() >= end) return rc;
    }
}
SYMBOL(int, own_epoll_wait, "epoll_wait", int fd, void *ev, int max, int ms) { return own_epoll_pwait(fd, ev, max, ms, NULL); }

static int select_shown(int n, void *r, void *w, void *e, int64_t timeout) {
    typedef int (*fn)(int, void *, void *, void *, const struct ts64 *, const void *);
    const fn real = NEXT(fn, T64("pselect"));
    char keep[3][128];
    void *set[3] = {r, w, e};
    if (timeout < 0) return real(n, r, w, e, NULL, NULL);
    for (int i = 0; i < 3; i++) if (set[i]) memcpy(keep[i], set[i], sizeof keep[i]);
    const int64_t end = shown() + timeout;
    for (;;) {
        struct page p;
        const int64_t left = end - shown_now(&p), ns = left > 0 ? real_for(&p, left) : 0;
        const struct ts64 t = {ns / SEC, (int32_t)(ns % SEC), 0};
        for (int i = 0; i < 3; i++) if (set[i]) memcpy(set[i], keep[i], sizeof keep[i]);
        const int rc = real(n, r, w, e, &t, NULL);
        if (rc || shown() >= end) return rc;
    }
}
/* Engine's network code waits on a timer file: set for the rate of that moment. struct itimerspec: the interval, then the first time. */
typedef int (*timerfd_fn)(int, int, const struct ts64 *, struct ts64 *);
SYMBOL(int, own_timerfd, TIMERFD, int fd, int flags, const struct ts64 *t, struct ts64 *old) {
    const struct page p = page_now();
    struct ts64 r[2] = {t[0], t[1]};
    if (p.num) for (int i = 0; i < 2; i++) {
        int64_t ns = t[i].s * SEC + t[i].n;
        if (!ns) continue;
        if (i == 1 && flags & 1) ns = deadline_of(ns) - shown();
        ns = ns > 0 ? ns * (int64_t)p.den / (int64_t)p.num : 1;
        if (ns < 1) ns = 1;
        r[i] = (struct ts64){ns / SEC, (int32_t)(ns % SEC), 0};
    }
    return NEXT(timerfd_fn, TIMERFD)(fd, p.num ? 0 : flags, r, old);
}

/* struct timeval: 64-bit seconds and microseconds, or two 32-bit numbers in armhf's older calls */
struct tv64 { int64_t s, us; };
struct tv32 { int32_t s, us; };
#define TIMEVAL_CALLS(TV, X, SELECT, GETTIMEOFDAY, TIME, TIME_T) \
SYMBOL(int, X##_select, SELECT, int n, void *r, void *w, void *e, struct TV *t) { \
    return select_shown(n, r, w, e, t ? (int64_t)t->s * SEC + (int64_t)t->us * 1000 : -1); \
} \
SYMBOL(int, X##_gettimeofday, GETTIMEOFDAY, struct TV *t, void *zone) { \
    int64_t ns; \
    (void)zone; \
    if (!clock_shown(REAL, &ns)) ns = real_now(REAL); \
    if (t) *t = (struct TV){.s = ns / SEC, .us = (int32_t)(ns % SEC / 1000)}; \
    return 0; \
} \
SYMBOL(TIME_T, X##_time, TIME, TIME_T *t) { \
    int64_t ns; \
    if (!clock_shown(REAL, &ns)) ns = real_now(REAL); \
    if (t) *t = (TIME_T)(ns / SEC); \
    return (TIME_T)(ns / SEC); \
}
/* enginex-dvsd works in slices of such a timer: they are as long in the shown time as on a unit. struct itimerval: the interval, then the first time. */
#define ITIMER_CALL(TV, X, SETITIMER) \
SYMBOL(int, X##_setitimer, SETITIMER, int which, const struct TV *t, struct TV *old) { \
    const struct page p = page_now(); \
    struct tv64 r[2] = {{0, 0}, {0, 0}}; \
    for (int i = 0; t && i < 2; i++) { \
        int64_t us = (int64_t)t[i].s * 1000000 + (int64_t)t[i].us; \
        if (p.num && which == 0) us = (us * (int64_t)p.den + (int64_t)p.num - 1) / (int64_t)p.num; \
        r[i] = (struct tv64){us / 1000000, us % 1000000}; \
    } \
    if (old) memset(old, 0, 2 * sizeof *old); /* nobody here asks what was left */ \
    return NEXT(int (*)(int, const struct tv64 *, void *), T64("setitimer"))(which, t ? r : NULL, NULL); \
}
#if defined(__arm__)
ITIMER_CALL(tv64, new, "__setitimer64")
ITIMER_CALL(tv32, old, "setitimer")
TIMEVAL_CALLS(tv64, new, "__select64", "__gettimeofday64", "__time64", int64_t)
TIMEVAL_CALLS(tv32, old, "select", "gettimeofday", "time", int32_t)
#else
ITIMER_CALL(tv64, new, "setitimer")
TIMEVAL_CALLS(tv64, new, "select", "gettimeofday", "time", int64_t)
#endif

/* Qt and libstdc++ wait on futexes by themselves. */
#if defined(__arm__)
enum { NR_FUTEX = 240, NR_FUTEX64 = 422, NR_CLOCK = 263, NR_CLOCK64 = 403 };
#else
enum { NR_FUTEX = -1, NR_FUTEX64 = 98, NR_CLOCK = -1, NR_CLOCK64 = 113 };
#endif
SYMBOL(long, own_syscall, "syscall", long nr, ...) {
    typedef long (*fn)(long, ...);
    const fn real = NEXT(fn, "syscall");
    long v[6];
    va_list ap;
    va_start(ap, nr);
    for (int i = 0; i < 6; i++) v[i] = va_arg(ap, long);
    va_end(ap);
    if (nr == NR_CLOCK || nr == NR_CLOCK64) {
        int64_t ns;
        if (!clock_shown((int)v[0], &ns)) return real(nr, v[0], v[1], v[2], v[3], v[4], v[5]);
        if (nr == NR_CLOCK) *(struct ts32 *)v[1] = (struct ts32){(int32_t)(ns / SEC), (int32_t)(ns % SEC)};
        else *(struct ts64 *)v[1] = (struct ts64){ns / SEC, (int32_t)(ns % SEC), 0};
        return 0;
    }
    const int op = (int)v[1] & 127; /* without FUTEX_PRIVATE_FLAG and FUTEX_CLOCK_REALTIME */
    if ((nr != NR_FUTEX && nr != NR_FUTEX64) || !v[3] || (op != 0 && op != 9)) return real(nr, v[0], v[1], v[2], v[3], v[4], v[5]);
    int64_t ns;
    if (nr == NR_FUTEX) { const struct ts32 *t = (const struct ts32 *)v[3]; ns = (int64_t)t->s * SEC + t->n; }
    else { const struct ts64 *t = (const struct ts64 *)v[3]; ns = t->s * SEC + t->n; }
    const int64_t end = op == 9 ? deadline_of(ns) : shown() + ns; /* FUTEX_WAIT_BITSET: a time; FUTEX_WAIT: a duration */
    for (;;) {
        struct page p;
        const int64_t left = end - shown_now(&p), r = left > 0 ? real_for(&p, left) : 0;
        const struct ts64 t = op == 9 ? real_abs(ns, left > 0 ? r : -SEC) : (struct ts64){r / SEC, (int32_t)(r % SEC), 0};
        const long rc = real(NR_FUTEX64, v[0], v[1], v[2], &t, v[4], v[5]);
        if (rc != -1 || errno != ETIMEDOUT) return rc;
        if (shown() >= end) { errno = ETIMEDOUT; return -1; }
    }
}

/* ---- the picture ---- */
static FILE *note_file(void) {
    static FILE *f;
    if (!f) {
        const char *path = getenv("CLIP_LOG");
        f = fopen(path && *path ? path : "/dev/null", "a");
        if (f) setvbuf(f, NULL, _IOLBF, 0);
    }
    return f ? f : stderr;
}
static int out_file(const char *var) {
    const char *path = getenv(var);
    return path && *path ? open(path, O_WRONLY | O_CLOEXEC | O_CREAT | O_TRUNC, 0644) : -1;
}
static int put(int fd, const void *data, size_t n) {
    for (const char *p = data; n;) {
        const ssize_t w = write(fd, p, n);
        if (w < 0 && errno == EINTR) continue;
        if (w <= 0) return 0;
        p += w;
        n -= (size_t)w;
    }
    return 1;
}

/* The time runs at `slow` hundredths of a second for one from now on. The driver writes the page too: whoever writes holds the file's lock. */
static void set_slow(uint32_t slow) {
    static struct page *page;
    static int fd = -1;
    if (!page) {
        const char *path = getenv("CLIP_CLOCK");
        fd = path ? open(path, O_RDWR | O_CLOEXEC) : -1;
        void *m = fd >= 0 ? mmap(NULL, sizeof *page, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0) : MAP_FAILED;
        if (m == MAP_FAILED) return;
        page = m;
    }
    if (flock(fd, LOCK_EX)) return;
    if (page->rec) {
        const int64_t real = real_now(MONO), now = page->shown0 + (real - page->real0) * (int64_t)page->num / (int64_t)page->den;
        __atomic_fetch_add(&page->seq, 1, __ATOMIC_SEQ_CST);
        page->real0 = real;
        page->shown0 = now;
        page->num = 100;
        page->den = slow;
        __atomic_fetch_add(&page->seq, 1, __ATOMIC_SEQ_CST);
    }
    flock(fd, LOCK_UN);
}

/* late: refreshes this picture missed; ease: how much of the time to its refresh was left, in hundredths. */
static void find_slow(const struct page *p, int64_t late, int64_t ease) {
    static uint32_t least;
    static int calm, since;
    since++;
    if (!least || p->den < least) least = p->den;
    if (late > 0 && late < 5 && p->den < 100u * 100u) { /* more: something else held the picture up, or nothing moved */
        if (since > 8) { set_slow(p->den + p->den / 4u); since = 0; } /* the next few were begun before */
        calm = 0;
    } else if (ease < 40) {
        calm = 0;
    } else if (++calm == 30) {
        const uint32_t next = p->den - p->den / 12u;
        calm = 0;
        if (next >= least && next != p->den) set_slow(next);
    }
}

/* 60 refreshes a second of the shown time; refresh k is at k / 60 s of it. */
static int64_t refresh_at(int64_t k) { return k * SEC / 60; }

SYMBOL(unsigned, own_swap, "eglSwapBuffers", void *dpy, void *surface) {
    static int fd = -1;
    static uint8_t *now, *last;
    static size_t size;
    static int64_t shown_refresh, filmed; /* the refresh of the newest picture, and the last one written */
    struct page p;
    int64_t t = shown_now(&p);
    if (!p.num) return NEXT(unsigned (*)(void *, void *), "eglSwapBuffers")(dpy, surface);
    if (p.rec) {
        int w = 0, h = 0;
        unsigned (*query)(void *, void *, int, int *) = (unsigned (*)(void *, void *, int, int *))dlsym(RTLD_DEFAULT, "eglQuerySurface");
        void (*pixels)(int, int, int, int, unsigned, unsigned, void *) =
            (void (*)(int, int, int, int, unsigned, unsigned, void *))dlsym(RTLD_DEFAULT, "glReadPixels");
        if (!pixels) {
            void *(*gpa)(const char *) = (void *(*)(const char *))dlsym(RTLD_DEFAULT, "eglGetProcAddress");
            if (gpa) pixels = (void (*)(int, int, int, int, unsigned, unsigned, void *))gpa("glReadPixels");
        }
        query(dpy, surface, 0x3057, &w);
        query(dpy, surface, 0x3056, &h);
        const size_t n = (size_t)w * (size_t)h * 4u;
        if (n != size) { free(now); free(last); now = malloc(n); last = malloc(n); size = n; }
        pixels(0, 0, w, h, 0x1908 /* GL_RGBA */, 0x1401 /* GL_UNSIGNED_BYTE */, now);
        t = shown_now(&p);
    }
    int64_t k = t * 60 / SEC + 1; /* the first refresh after the picture is done */
    if (k <= shown_refresh) k = shown_refresh + 1;
    if (p.rec) {
        const int first = fd < 0;
        if (first) {
            fd = out_file("CLIP_VIDEO");
            filmed = k - 1;
            fprintf(note_file(), "VIDEO first refresh %lld at %lld ns, %zu bytes a picture\n", (long long)k, (long long)refresh_at(k), size);
        } else if (k != shown_refresh + 1 && k - shown_refresh < 30) { /* longer: nothing moved, and nothing was drawn */
            fprintf(note_file(), "VIDEO late refresh %lld by %lld\n", (long long)k, (long long)(k - shown_refresh - 1));
        }
        int ok = 1;
        while (ok && ++filmed < k) ok = put(fd, last, size);
        filmed = k;
        find_slow(&p, first ? 0 : k - shown_refresh - 1, (refresh_at(k) - t) * 6000 / SEC);
        if (ok) ok = put(fd, now, size);
        if (!ok) fprintf(note_file(), "VIDEO write failed at %lld\n", (long long)k);
        uint8_t *x = last; last = now; now = x;
    } else if (fd >= 0) {
        fprintf(note_file(), "VIDEO last refresh %lld\n", (long long)filmed);
        close(fd);
        fd = -1;
    }
    shown_refresh = k;
    const unsigned rc = NEXT(unsigned (*)(void *, void *), "eglSwapBuffers")(dpy, surface);
    sleep_until(refresh_at(k));
    return rc;
}

/* ---- the sound: what the master output gives. CLIP_CHANNELS: the card's outputs (8 on an all-in-one, 4 on a player); 1 and 2 are the master ---- */
SYMBOL(long, own_writei, "snd_pcm_writei", void *pcm, const void *data, unsigned long frames) {
    static int fd = -1;
    static void *card;
    static unsigned channels;
    static int64_t started, sent;
    static int (*way)(void);
    typedef long (*fn)(void *, const void *, unsigned long);
    const fn real = NEXT(fn, "snd_pcm_writei");
    struct page p;
    const int64_t t = shown_now(&p);
    const char *v;
    if (!channels) {
        channels = (v = getenv("CLIP_CHANNELS")) && *v ? (unsigned)atoi(v) : 8u;
        way = (int (*)(void))dlsym(RTLD_DEFAULT, "enginex_sbx_mixer_way"); /* PRIME 4: the mixer hardware takes 20 dB off while it works as a computer's card */
    }
    if (p.num && p.rec && data && (!card || card == pcm)) {
        const long long rate = (v = getenv("SBX_CLOCK_HZ")) && *v ? atoll(v) : 44100ll;
        if (fd < 0) {
            card = pcm;
            fd = out_file("CLIP_AUDIO");
            started = t;
            sent = 0;
            fprintf(note_file(), "AUDIO first sound at %lld ns, rate %lld\n", (long long)t, rate);
        } else {
            const int64_t due = started + sent * SEC / rate, off = t - due;
            if (off > 20000000ll) { fprintf(note_file(), "AUDIO gap of %lld us at %lld ns\n", (long long)(off / 1000), (long long)t); started += off; }
        }
        int16_t out[4096][2];
        const double gain = way && way() == 1 ? .1 / 65536.0 : 1.0 / 65536.0;
        const int32_t *in = data;
        for (unsigned long i = 0; i < frames;) {
            unsigned n = 0;
            for (; n < 4096u && i < frames; n++, i++) for (unsigned c = 0; c < 2u; c++) out[n][c] = (int16_t)(gain * in[i * channels + c]);
            put(fd, out, n * sizeof out[0]);
        }
        sent += (int64_t)frames;
    } else if (!p.rec && fd >= 0 && card == pcm) {
        fprintf(note_file(), "AUDIO last sound at %lld ns, %lld frames\n", (long long)t, (long long)sent);
        close(fd);
        fd = -1;
    }
    return real(pcm, data, frames);
}
