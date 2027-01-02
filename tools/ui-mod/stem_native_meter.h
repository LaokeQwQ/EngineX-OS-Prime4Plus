/* PRIME 4+ current vocal activity, not a prediction. The deck already read
 * these planes from its file Stems. Never ask for sound or retain PCM.
 * One render thread per deck, one settings writer, one ls_poll_thread. */
#ifndef SC_STEM_NATIVE_METER_H
#define SC_STEM_NATIVE_METER_H

#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <sys/stat.h>
#include <sys/vfs.h>
#include <time.h>
#include <unistd.h>

#define SC_NV_TTL_NS UINT64_C(360000000)
_Static_assert(__atomic_always_lock_free(4, 0), "meter needs lock-free 32-bit words");

struct sc_nv_window { /* render thread only */
    int64_t next;
    double rate;
    uint32_t epoch, loads, left, skip, samples;
    float power;
};
struct sc_nv_message {
    uint32_t seq, epoch, loads, position_ms, level;
};
static struct sc_nv_window sc_nv_windows[4];
static struct sc_nv_message sc_nv_latest[4];
static uint32_t sc_nv_epoch; /* odd while active; a quick off/on also invalidates the old windows */

static inline void sc_nv_enable(int active)
{
    const uint32_t e = __atomic_load_n(&sc_nv_epoch, __ATOMIC_RELAXED);
    if ((e & 1u) != (unsigned)!!active) __atomic_store_n(&sc_nv_epoch, e + 1, __ATOMIC_RELEASE);
}

static inline void sc_nv_publish(unsigned deck, uint32_t epoch, uint32_t loads, uint32_t position_ms, uint32_t level)
{
    struct sc_nv_message *p = &sc_nv_latest[deck];
    uint32_t seq = __atomic_load_n(&p->seq, __ATOMIC_RELAXED) + 2;
    if (!seq) seq = 2;
    __atomic_store_n(&p->seq, seq - 1, __ATOMIC_RELAXED);
    __atomic_thread_fence(__ATOMIC_RELEASE);
    __atomic_store_n(&p->epoch, epoch, __ATOMIC_RELAXED);
    __atomic_store_n(&p->loads, loads, __ATOMIC_RELAXED);
    __atomic_store_n(&p->position_ms, position_ms, __ATOMIC_RELAXED);
    __atomic_store_n(&p->level, level, __ATOMIC_RELAXED);
    __atomic_store_n(&p->seq, seq, __ATOMIC_RELEASE);
}

static inline void sc_nv_drop(unsigned deck)
{
    if (deck >= 4 || !sc_nv_windows[deck].epoch) return;
    sc_nv_windows[deck].epoch = 0;
    sc_nv_publish(deck, 0, 0, 0, 0);
}

/* Same amplitude ramp as the offline guide: stereo RMS .00316 .. .03162
 * (about -50 .. -30 dBFS) -> 0 .. 100. No source-share estimate: only
 * vocals are observed. Compare squared thresholds, seven steps, no libm. */
static inline uint32_t sc_nv_level(float power, uint32_t samples)
{
    if (!samples) return 0;
    uint32_t result = 0;
    for (unsigned bit = 64; bit; bit >>= 1) {
        const unsigned k = result + bit;
        const float edge = 0.00316f + ((float)k - 0.5f) * 0.0002846f;
        if (k <= 100 && power >= edge * edge * (float)(2 * samples)) result = k;
    }
    return result;
}

/* Source-frame clock. Nominal 100 ms bins survive arbitrary block splits.
 * A short 13..20 stride cycle avoids always sampling the same phase of
 * common test tones. Negative preroll, gaps and torn-down tracks never
 * contribute to the next window. No clock or system calls on this path. */
static inline void sc_nv_feed(unsigned deck, uint32_t loads, int64_t frame, double rate,
                              uint32_t n, const float *l, const float *r)
{
    const uint32_t e = __atomic_load_n(&sc_nv_epoch, __ATOMIC_ACQUIRE);
    if (!(e & 1u) || deck >= 4) return;
    if (!l || !r || !n || n > 19200 || !(rate >= 8000.0 && rate <= 192000.0) ||
        frame < 0 || frame > INT64_MAX - n) {
        sc_nv_drop(deck);
        return;
    }
    struct sc_nv_window *w = &sc_nv_windows[deck];
    if (w->epoch != e || w->loads != loads || w->next != frame || w->rate != rate) {
        sc_nv_drop(deck);
        *w = (struct sc_nv_window){.epoch = e, .loads = loads, .rate = rate, .next = frame};
    }
    while (n) {
        if (!w->left) {
            w->left = (uint32_t)(rate * 0.1 + 0.5);
            w->power = 0.0f;
            w->samples = w->skip = 0;
        }
        const uint32_t count = n < w->left ? n : w->left;
        uint32_t i = w->skip;
        while (i < count) {
            const float a = l[i], b = r[i];
            if (!(a >= -16.0f && a <= 16.0f && b >= -16.0f && b <= 16.0f)) {
                sc_nv_drop(deck);
                return;
            }
            w->power += a * a + b * b;
            i += 13 + (w->samples++ & 7u);
        }
        w->skip = i - count;
        w->next += count;
        w->left -= count;
        if (!w->left) {
            const double end_ms = (double)w->next * 1000.0 / rate + 0.5;
            if (end_ms > UINT32_MAX) { sc_nv_drop(deck); return; }
            sc_nv_publish(deck, e, loads, (uint32_t)end_ms, sc_nv_level(w->power, w->samples));
        }
        n -= count;
        l += count;
        r += count;
    }
}

/* The worker takes at most one snapshot per deck per poll. An overlapping
 * publish waits until next poll, not the deck. */
static inline int sc_nv_snapshot(const struct sc_nv_message *p, uint32_t seen, struct sc_nv_message *m)
{
    m->seq = __atomic_load_n(&p->seq, __ATOMIC_ACQUIRE);
    if (!m->seq || (m->seq & 1u) || m->seq == seen) return 0;
    m->epoch = __atomic_load_n(&p->epoch, __ATOMIC_RELAXED);
    m->loads = __atomic_load_n(&p->loads, __ATOMIC_RELAXED);
    m->position_ms = __atomic_load_n(&p->position_ms, __ATOMIC_RELAXED);
    m->level = __atomic_load_n(&p->level, __ATOMIC_RELAXED);
    __atomic_thread_fence(__ATOMIC_ACQUIRE);
    return m->seq == __atomic_load_n(&p->seq, __ATOMIC_RELAXED);
}

/* Little-endian, one 128-byte pwrite. All zeros means unavailable; a
 * measured silence has a valid sequence, stamp and zero activity. */
struct sc_nv_row {
    uint32_t seq;
    char magic[4];
    uint64_t stamp_ns;
    uint32_t position_ms, level, loads, end_seq;
};
_Static_assert(sizeof(struct sc_nv_row) == 32 && __BYTE_ORDER__ == __ORDER_LITTLE_ENDIAN__, "EXV1 ABI");
static struct {
    struct sc_nv_row rows[4];
    uint32_t seen[4], epoch;
    uint64_t last_ns;
    int fd, dirty;
} sc_nv_worker = {.fd = -1};

#ifdef ENGINE_UI_HOOK_TEST
static const char *sc_nv_test_path; /* opt in to a private fixture; never use the real path */
static unsigned sc_nv_test_writes;
#endif

static inline int sc_nv_open(void)
{
    const int flags = O_WRONLY | O_CREAT | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC | O_NOCTTY;
#ifdef ENGINE_UI_HOOK_TEST
    if (!sc_nv_test_path) return -1;
    const int fd = open(sc_nv_test_path, flags, 0600);
#else
    const long tmpfs = 0x01021994;
    struct statfs fs;
    if (mkdir("/run/enginex", 0755) && errno != EEXIST) return -1;
    const int dir = open("/run/enginex", O_DIRECTORY | O_RDONLY | O_CLOEXEC | O_NOFOLLOW | O_NONBLOCK);
    if (dir < 0) return -1;
    const int fd = !fstatfs(dir, &fs) && fs.f_type == tmpfs ? openat(dir, "stem-meter", flags, 0644) : -1;
    close(dir);
#endif
    if (fd < 0) return -1;
    struct stat st;
    if (!fstat(fd, &st) && S_ISREG(st.st_mode) && st.st_nlink == 1 && st.st_uid == geteuid() &&
        (st.st_size == 0 || st.st_size == (off_t)sizeof sc_nv_worker.rows)
#ifndef ENGINE_UI_HOOK_TEST
        && !fstatfs(fd, &fs) && fs.f_type == tmpfs
#endif
       ) return fd;
    close(fd);
    return -1;
}

static inline void sc_nv_poll_at(const uint32_t loads[4], uint64_t now)
{
    const uint32_t e = __atomic_load_n(&sc_nv_epoch, __ATOMIC_ACQUIRE);
    const int enabled = (e & 1u) && loads && now;
    const uint64_t last = sc_nv_worker.last_ns;
    /* A delayed worker must not give old samples a fresh timestamp. */
    const int stalled = last && (now < last || now - last >= SC_NV_TTL_NS);
    int any = 0;
    for (unsigned d = 0; d < 4; d++) {
        struct sc_nv_row *r = &sc_nv_worker.rows[d];
        struct sc_nv_message m;
        const int fresh = sc_nv_snapshot(&sc_nv_latest[d], sc_nv_worker.seen[d], &m);
        if (fresh) sc_nv_worker.seen[d] = m.seq;
        if (enabled && !stalled && fresh && m.epoch == e && m.loads == loads[d]) {
            *r = (struct sc_nv_row){m.seq, {'E','X','V','1'}, now, m.position_ms, m.level, m.loads, m.seq};
            sc_nv_worker.dirty = 1;
        } else if (r->seq && (!enabled || fresh || sc_nv_worker.epoch != e || r->loads != loads[d] ||
                              now < r->stamp_ns || now - r->stamp_ns >= SC_NV_TTL_NS)) {
            *r = (struct sc_nv_row){0};
            sc_nv_worker.dirty = 1;
        }
        if (r->seq) any = 1;
    }
    sc_nv_worker.last_ns = enabled ? now : 0;
    sc_nv_worker.epoch = e;
    if (sc_nv_worker.dirty) {
        if (sc_nv_worker.fd < 0 && any) sc_nv_worker.fd = sc_nv_open();
        if (sc_nv_worker.fd >= 0) {
            const ssize_t n = pwrite(sc_nv_worker.fd, sc_nv_worker.rows, sizeof sc_nv_worker.rows, 0);
            if (n == (ssize_t)sizeof sc_nv_worker.rows) {
                sc_nv_worker.dirty = 0;
#ifdef ENGINE_UI_HOOK_TEST
                ++sc_nv_test_writes;
#endif
            }
        } else if (!any) sc_nv_worker.dirty = 0;
    }
    if (!enabled && sc_nv_worker.fd >= 0) {
        close(sc_nv_worker.fd);
        sc_nv_worker.fd = -1;
    }
}

static inline void sc_nv_poll(const uint32_t loads[4])
{
    const uint32_t e = __atomic_load_n(&sc_nv_epoch, __ATOMIC_ACQUIRE);
    if (!(e & 1u) && sc_nv_worker.epoch == e) return;
    struct timespec t;
    const uint64_t now = clock_gettime(CLOCK_MONOTONIC, &t) ? 0 :
                         (uint64_t)t.tv_sec * UINT64_C(1000000000) + (uint64_t)t.tv_nsec;
    sc_nv_poll_at(loads, now);
}
#endif
