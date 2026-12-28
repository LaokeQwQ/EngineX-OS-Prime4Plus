/* Live Stream tap (#50): the master pair that hook_master_output leaves for the DAC,
 * as 48 kHz s16le stereo on a FIFO that stream-sync's broadcaster reads.
 *
 * Audio thread (sc_tap_push): one load while nobody listens; otherwise two
 * memcpy into planar ring halves and one release store. Never a lock, an allocation,
 * a syscall or a wait. The ring overruns harmlessly: the drain thread notices and skips.
 *
 * Drain thread (sc_tap_drain_once, SCHED_OTHER): opens the FIFO with O_NONBLOCK only
 * when a reader exists (ENXIO otherwise, so the tap stays off), measures the device
 * rate from the ring's frame counter, converts to 48 kHz s16le and writes without
 * blocking. A full pipe drops audio; a closed reader (EPIPE, SIGPIPE blocked in this
 * thread) turns the tap off again. */
#ifndef SC_LIVE_TAP_H
#define SC_LIVE_TAP_H

#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <math.h>
#include <stdint.h>
#include <string.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>
#include "hook_mem.h"

#define SC_TAP_FRAMES 65536u /* power of two; 0.68 s at 96 kHz */
#define SC_TAP_OUT_RATE 48000u
/* Output frames per write: 4096 bytes = PIPE_BUF, so an O_NONBLOCK FIFO write is
 * atomic (all of it, or EAGAIN) and can never end inside a frame. */
#ifndef PIPE_BUF
#define PIPE_BUF 4096 /* Linux */
#endif
#define SC_TAP_CHUNK 1024u
_Static_assert(SC_TAP_CHUNK * 4 <= PIPE_BUF, "a live tap write must be atomic");

struct sc_tap {
    float *l, *r;   /* SC_TAP_FRAMES each, one block, taken for the first listener; there whenever `on` is 1 */
    uint32_t head;  /* frames ever pushed (wraps); audio thread writes, release */
    int on;         /* a reader is connected; drain thread writes */
    int writer;     /* one lock-free producer at a time (master or ALSA capture) */
    /* Drain thread only. */
    uint32_t tail;          /* published (release) so the audio thread's overwrites follow the reads */
    int fd;
    uint32_t rate;          /* snapped device rate, 0 until measured */
    uint32_t source_rate;   /* producer-published source rate, 0 while unknown */
    uint32_t probe_head;    /* rate measurement start */
    uint64_t probe_ns;
    double phase;           /* resampler position in source frames, relative to tail */
    uint64_t dropped;       /* frames dropped (overrun or full pipe) */
};

static inline int sc_tap_writer_enter(struct sc_tap *t) {
    int expected = 0;
    return __atomic_compare_exchange_n(&t->writer, &expected, 1, 0,
                                       __ATOMIC_ACQUIRE, __ATOMIC_RELAXED);
}

static inline void sc_tap_writer_leave(struct sc_tap *t) {
    __atomic_store_n(&t->writer, 0, __ATOMIC_RELEASE);
}

static inline void sc_tap_set_source_rate(struct sc_tap *t, unsigned rate) {
    __atomic_store_n(&t->source_rate, rate, __ATOMIC_RELEASE);
}

static inline int sc_tap_push_rate(struct sc_tap *t, const float *l, const float *r,
                                   uint32_t frames, unsigned rate) {
    if (!__atomic_load_n(&t->on, __ATOMIC_ACQUIRE) || !l || !frames) return 0;
    sc_tap_set_source_rate(t, rate);
    if (!sc_tap_writer_enter(t)) return 0;
    if (!r) r = l;
    if (frames > SC_TAP_FRAMES) { l += frames - SC_TAP_FRAMES; r += frames - SC_TAP_FRAMES; frames = SC_TAP_FRAMES; }
    uint32_t h = __atomic_load_n(&t->head, __ATOMIC_RELAXED);
    /* Never waits on the reader: this acquire only orders its earlier reads before our overwrite. */
    (void)__atomic_load_n(&t->tail, __ATOMIC_ACQUIRE);
    uint32_t at = h & (SC_TAP_FRAMES - 1), first = SC_TAP_FRAMES - at;
    if (first > frames) first = frames;
    memcpy(t->l + at, l, first * sizeof(float));
    memcpy(t->r + at, r, first * sizeof(float));
    if (frames > first) {
        memcpy(t->l, l + first, (frames - first) * sizeof(float));
        memcpy(t->r, r + first, (frames - first) * sizeof(float));
    }
    __atomic_store_n(&t->head, h + frames, __ATOMIC_RELEASE);
    sc_tap_writer_leave(t);
    return 1;
}

static inline int sc_tap_push(struct sc_tap *t, const float *l, const float *r, uint32_t frames) {
    return sc_tap_push_rate(t, l, r, frames, 0u);
}

static inline float sc_tap_capture_sample(const unsigned char *p, int format) {
    if (format == 10) {
        int32_t v;
        memcpy(&v, p, sizeof v);
        return (float)v / 2147483648.0f;
    }
    if (format == 6) {
        int32_t v;
        memcpy(&v, p, sizeof v);
        v = (int32_t)((uint32_t)v << 8) >> 8;
        return (float)v / 8388608.0f;
    }
    if (format == 2) {
        int16_t v;
        memcpy(&v, p, sizeof v);
        return (float)v / 32768.0f;
    }
    if (format == 14) {
        float v;
        memcpy(&v, p, sizeof v);
        return isfinite(v) ? v : 0.0f;
    }
    return 0.0f;
}

/* Interleaved capture is the post-codec stereo master on affected all-in-ones.
 * The caller has already verified the PCM metadata off the audio thread. */
static inline int sc_tap_capture_has_signal(const void *buffer, uint32_t frames,
                                            unsigned frame_bytes, int format) {
    if (!buffer || frame_bytes < 2u || frames == 0u) return 0;
    const unsigned char *p = buffer;
    for (uint32_t i = 0; i < frames; i++, p += frame_bytes) {
        float l = sc_tap_capture_sample(p, format);
        float r = sc_tap_capture_sample(p + frame_bytes / 2u, format);
        if (fabsf(l) >= 1.2e-4f || fabsf(r) >= 1.2e-4f) return 1;
    }
    return 0;
}

static inline int sc_tap_push_capture(struct sc_tap *t, const void *buffer, uint32_t frames,
                                      unsigned frame_bytes, int format) {
    if (!__atomic_load_n(&t->on, __ATOMIC_ACQUIRE) || !buffer || !frames || frame_bytes < 2u)
        return 0;
    if (!sc_tap_writer_enter(t)) return 0;
    if (frames > SC_TAP_FRAMES) {
        size_t skip = (size_t)(frames - SC_TAP_FRAMES) * frame_bytes;
        buffer = (const unsigned char *)buffer + skip;
        frames = SC_TAP_FRAMES;
    }
    uint32_t h = __atomic_load_n(&t->head, __ATOMIC_RELAXED);
    (void)__atomic_load_n(&t->tail, __ATOMIC_ACQUIRE);
    const unsigned char *p = buffer;
    for (uint32_t i = 0; i < frames; i++, p += frame_bytes) {
        uint32_t at = (h + i) & (SC_TAP_FRAMES - 1u);
        t->l[at] = sc_tap_capture_sample(p, format);
        t->r[at] = sc_tap_capture_sample(p + frame_bytes / 2u, format);
    }
    __atomic_store_n(&t->head, h + frames, __ATOMIC_RELEASE);
    sc_tap_writer_leave(t);
    return 1;
}

static inline int sc_tap_push_capture_rate(struct sc_tap *t, const void *buffer, uint32_t frames,
                                           unsigned frame_bytes, int format, unsigned rate) {
    sc_tap_set_source_rate(t, rate);
    return sc_tap_push_capture(t, buffer, frames, frame_bytes, format);
}

static inline uint64_t sc_tap_now_ns(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000000000u + (uint64_t)ts.tv_nsec;
}

/* Snap a measured rate to the device rates Engine uses; 0 while unsure. */
static inline uint32_t sc_tap_snap_rate(double measured) {
    static const uint32_t rates[] = {44100, 48000, 88200, 96000};
    for (unsigned i = 0; i < sizeof rates / sizeof *rates; i++)
    {
        double d = measured - rates[i];
        if ((d < 0 ? -d : d) <= rates[i] * 0.02) return rates[i];
    }
    return 0;
}

static inline int16_t sc_tap_s16(float x) {
    if (!(x == x)) return 0; /* NaN */
    if (x >= 1.0f) return 32767;
    if (x <= -1.0f) return -32767;
    float y = x * 32767.0f; /* round half away from zero, symmetric, no libm */
    return (int16_t)(y >= 0.0f ? y + 0.5f : y - 0.5f);
}

static inline void sc_tap_off(struct sc_tap *t) {
    __atomic_store_n(&t->on, 0, __ATOMIC_RELAXED);
    if (t->fd >= 0) close(t->fd);
    t->fd = -1;
}

/* Drain thread, before `on`: 0 = no memory, the tap stays off. */
static inline int sc_tap_memory(struct sc_tap *t) {
    static int said;
    if (t->l) return 1;
    float *ring = sc_mem_take(2u * SC_TAP_FRAMES * sizeof *ring, "the Live Stream tap", &said);
    if (!ring) return 0;
    t->l = ring;
    t->r = ring + SC_TAP_FRAMES;
    return 1;
}

/* Opens the FIFO if a reader waits. Creates it when missing; never replaces another file. */
static inline int sc_tap_connect(struct sc_tap *t, const char *path) {
    struct stat st;
    if (lstat(path, &st)) {
        if (errno != ENOENT || mkfifo(path, 0644)) return 0;
    } else if (!S_ISFIFO(st.st_mode)) {
        return 0;
    }
    int fd;
    while ((fd = open(path, O_WRONLY | O_NONBLOCK | O_CLOEXEC | O_NOFOLLOW)) < 0 &&
           errno == EINTR) {}
    if (fd < 0) return 0; /* ENXIO: no reader yet */
    if (fstat(fd, &st) || !S_ISFIFO(st.st_mode) || !sc_tap_memory(t)) { close(fd); return 0; } /* swapped since lstat, or no memory */
    t->fd = fd;
    t->rate = 0;
    t->phase = 0;
    t->probe_head = __atomic_load_n(&t->head, __ATOMIC_ACQUIRE);
    __atomic_store_n(&t->tail, t->probe_head, __ATOMIC_RELEASE);
    t->probe_ns = sc_tap_now_ns();
    __atomic_store_n(&t->on, 1, __ATOMIC_RELEASE); /* the ring is there */
    return 1;
}

/* One drain pass: returns the number of 48 kHz frames written. */
static inline uint32_t sc_tap_drain_once(struct sc_tap *t, const char *path) {
    if (t->fd < 0 && !sc_tap_connect(t, path)) return 0;
    uint32_t head = __atomic_load_n(&t->head, __ATOMIC_ACQUIRE);
    uint32_t source_rate = __atomic_load_n(&t->source_rate, __ATOMIC_ACQUIRE);
    if (source_rate && source_rate != t->rate) {
        t->rate = source_rate;
        t->probe_head = head;
        t->probe_ns = sc_tap_now_ns();
        t->phase = 0;
        __atomic_store_n(&t->tail, head, __ATOMIC_RELEASE);
    }
    if (!t->rate) {
        uint64_t ns = sc_tap_now_ns() - t->probe_ns;
        if (ns < 1000000000u) return 0; /* 1 s: block-size jitter stays well under the 2% snap */
        t->rate = sc_tap_snap_rate((double)(uint32_t)(head - t->probe_head) * 1e9 / (double)ns);
        if (!t->rate) { t->probe_head = head; t->probe_ns = sc_tap_now_ns(); return 0; }
        __atomic_store_n(&t->tail, head, __ATOMIC_RELEASE); /* start live */
        t->phase = 0;
    }
    if ((uint32_t)(head - t->tail) > SC_TAP_FRAMES - 4096) { /* overrun: jump to the present */
        t->dropped += head - t->tail;
        __atomic_store_n(&t->tail, head, __ATOMIC_RELEASE);
        t->phase = 0;
    }
    double step = (double)t->rate / SC_TAP_OUT_RATE;
    int16_t out[SC_TAP_CHUNK * 2];
    uint32_t written = 0;
    for (;;) {
        uint32_t avail = head - t->tail, n = 0;
        while (n < SC_TAP_CHUNK && t->phase + 1.0 < (double)avail) {
            uint32_t i = (uint32_t)t->phase;
            float f = (float)(t->phase - i);
            uint32_t a = (t->tail + i) & (SC_TAP_FRAMES - 1), b = (t->tail + i + 1) & (SC_TAP_FRAMES - 1);
            float l, r;
            if (step == 2.0) { l = 0.5f * (t->l[a] + t->l[b]); r = 0.5f * (t->r[a] + t->r[b]); }
            else { l = t->l[a] + f * (t->l[b] - t->l[a]); r = t->r[a] + f * (t->r[b] - t->r[a]); }
            out[2 * n] = sc_tap_s16(l);
            out[2 * n + 1] = sc_tap_s16(r);
            n++;
            t->phase += step;
        }
        uint32_t used = (uint32_t)t->phase;
        /* The audio thread may have lapped what was just read: discard it.
         * Acquire fence orders the ring payload loads above before the verification head load on ARM. */
#if !defined(__SANITIZE_THREAD__)
        __atomic_thread_fence(__ATOMIC_ACQUIRE);
#endif
        uint32_t head2 = __atomic_load_n(&t->head, __ATOMIC_ACQUIRE);
        if ((uint32_t)(head2 - t->tail) > SC_TAP_FRAMES) {
            t->dropped += used;
            __atomic_store_n(&t->tail, head2, __ATOMIC_RELEASE);
            t->phase = 0;
            return written;
        }
        __atomic_store_n(&t->tail, t->tail + used, __ATOMIC_RELEASE);
        t->phase -= used;
        if (!n) return written;
        /* Interrupted before transfer: the reader is still present and the
         * ring tail has advanced. Retry this exact chunk on the drain worker. */
        ssize_t w;
        while ((w = write(t->fd, out, (size_t)n * 4)) < 0 && errno == EINTR) {}
        if (w < 0) {
            if (errno == EAGAIN) { t->dropped += n; return written; } /* reader is slow: drop */
            sc_tap_off(t); /* EPIPE: reader gone */
            return written;
        }
        if ((size_t)w != (size_t)n * 4) { sc_tap_off(t); return written; } /* never a split frame */
        written += n;
        if (n < SC_TAP_CHUNK) return written;
    }
}

#endif
