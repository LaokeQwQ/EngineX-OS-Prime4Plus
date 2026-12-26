/* 4-channel lock-free shared-memory master tap for external USB 4-track mixers.
 *
 * Exposes Engine's post-limiter, pre-PHONO 4-channel planar float32 master bus
 * (on SC5000/SC6000: ch 0/1 = Layer A L/R, ch 2/3 = Layer B L/R at native 48 kHz)
 * directly to a userspace consumer via /dev/shm/enginex-tap4.shm.
 *
 * Audio thread (sc_tap4_push):
 *   - Idle (armed == 0): one relaxed load + frame counter update (~1 ns).
 *   - Active (armed != 0): single-pass interleave into pre-faulted ring +
 *     release store of write_pos. Never a lock, allocation, syscall, or wait.
 *
 * Housekeep thread (sc_tap4_init / sc_tap4_housekeep, SCHED_OTHER):
 *   - Creates and pre-faults the 65,600-byte shm file before publishing tap4_shm.
 *   - Probes the true callback sample rate (snapped to 44.1/48/88.2/96 kHz)
 *     even while unarmed, so a reader gets the exact rate immediately on attach.
 *   - Disarms automatically if a reader disappears for > SC_TAP4_STALE_MS. */
#ifndef SC_TAP4_H
#define SC_TAP4_H

#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#define SC_TAP4_MAGIC    0x34504154u /* "TAP4" little-endian */
#define SC_TAP4_VERSION  1u
#define SC_TAP4_FRAMES   4096u       /* power of two: 85.3 ms @ 48 kHz */
#define SC_TAP4_CHANS    4u          /* Layer A L/R, Layer B L/R */
#define SC_TAP4_STALE_MS 5000u

struct sc_tap4_shm {
    uint32_t magic;        /* +0:  SC_TAP4_MAGIC */
    uint32_t version;      /* +4:  SC_TAP4_VERSION */
    uint32_t ring_frames;  /* +8:  SC_TAP4_FRAMES */
    uint32_t channels;     /* +12: SC_TAP4_CHANS */
    uint32_t sample_rate;  /* +16: snapped callback rate (Hz), 0 until measured */
    uint32_t active_chans; /* +20: out_channels observed in hook_master_output */
    uint32_t write_pos;    /* +24: monotonic frames pushed while armed (release) */
    uint32_t armed;        /* +28: 1 = reader attached, 0 = idle */
    uint32_t reader_hb_ms; /* +32: reader CLOCK_MONOTONIC ms heartbeat */
    uint32_t writer_hb_ms; /* +36: writer CLOCK_MONOTONIC ms heartbeat */
    uint32_t writer_pid;   /* +40: Engine PID */
    uint32_t callbacks;    /* +44: callbacks pushed while armed */
    uint32_t total_frames; /* +48: monotonic frames seen (rate probe) */
    uint32_t reserved[3];  /* +52..63: pad header to exact 64 bytes */
    float    samples[SC_TAP4_FRAMES * SC_TAP4_CHANS]; /* +64: interleaved [ch0..3] */
};

_Static_assert(sizeof(struct sc_tap4_shm) == 64u + SC_TAP4_FRAMES * SC_TAP4_CHANS * sizeof(float),
               "sc_tap4_shm layout must stay exact across armhf, arm64, and Go");

struct sc_tap4_probe {
    uint32_t last_frames;
    uint64_t last_ns;
};

static inline void sc_tap4_push(struct sc_tap4_shm *s, int out_channels,
                                float *const *out, uint32_t frames) {
    if (!s || !out || !frames) return;
    uint32_t tot = __atomic_load_n(&s->total_frames, __ATOMIC_RELAXED);
    __atomic_store_n(&s->total_frames, tot + frames, __ATOMIC_RELAXED);
    uint32_t ch = out_channels > 0 ? (uint32_t)out_channels : 0u;
    if (__atomic_load_n(&s->active_chans, __ATOMIC_RELAXED) != ch)
        __atomic_store_n(&s->active_chans, ch, __ATOMIC_RELAXED);
    if (!__atomic_load_n(&s->armed, __ATOMIC_RELAXED)) return;

    uint32_t skip = 0u;
    if (frames > SC_TAP4_FRAMES) {
        skip = frames - SC_TAP4_FRAMES;
        frames = SC_TAP4_FRAMES;
    }
    const float *c0 = (out_channels > 0 && out[0]) ? out[0] + skip : NULL;
    const float *c1 = (out_channels > 1 && out[1]) ? out[1] + skip : NULL;
    const float *c2 = (out_channels > 2 && out[2]) ? out[2] + skip : NULL;
    const float *c3 = (out_channels > 3 && out[3]) ? out[3] + skip : NULL;

    uint32_t h = __atomic_load_n(&s->write_pos, __ATOMIC_RELAXED);
    uint32_t at = h & (SC_TAP4_FRAMES - 1u);
    uint32_t first = SC_TAP4_FRAMES - at;
    if (first > frames) first = frames;

    float *dst = s->samples + at * SC_TAP4_CHANS;
    for (uint32_t i = 0; i < first; i++, dst += SC_TAP4_CHANS) {
        dst[0] = c0 ? c0[i] : 0.0f;
        dst[1] = c1 ? c1[i] : 0.0f;
        dst[2] = c2 ? c2[i] : 0.0f;
        dst[3] = c3 ? c3[i] : 0.0f;
    }
    if (frames > first) {
        dst = s->samples;
        for (uint32_t i = first; i < frames; i++, dst += SC_TAP4_CHANS) {
            dst[0] = c0 ? c0[i] : 0.0f;
            dst[1] = c1 ? c1[i] : 0.0f;
            dst[2] = c2 ? c2[i] : 0.0f;
            dst[3] = c3 ? c3[i] : 0.0f;
        }
    }
    uint32_t cb = __atomic_load_n(&s->callbacks, __ATOMIC_RELAXED);
    __atomic_store_n(&s->callbacks, cb + 1u, __ATOMIC_RELAXED);
    __atomic_store_n(&s->write_pos, h + frames, __ATOMIC_RELEASE);
}

static inline uint64_t sc_tap4_now_ns(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec;
}

static inline uint32_t sc_tap4_snap_rate(double measured) {
    static const uint32_t rates[] = {44100u, 48000u, 88200u, 96000u};
    for (unsigned i = 0; i < sizeof rates / sizeof *rates; i++) {
        double d = measured - (double)rates[i];
        if ((d < 0.0 ? -d : d) <= (double)rates[i] * 0.02) return rates[i];
    }
    return 0u;
}

/* Maps `bytes` of a RAM-disk file for reading and writing. The space is reserved, never only sized: ftruncate gives a file
 * of holes, and on a full RAM disk the first touch of a hole ends the process with SIGBUS. NULL: no space, nothing mapped,
 * and the file is as short as it was: another process that maps it by its size (the USB mixer Mod) leaves it alone. */
static inline void *sc_shm_map(int fd, size_t bytes) {
    int rc = posix_fallocate(fd, 0, (off_t)bytes);
    if (rc) {
        errno = rc;
        return NULL;
    }
    void *mem = mmap(NULL, bytes, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    return mem == MAP_FAILED ? NULL : mem;
}

/* Non-RT init: create/size/pre-fault shm file before publishing pointer to RT thread. */
static inline struct sc_tap4_shm *sc_tap4_init(const char *path) {
    if (!path || !*path) return NULL;
    struct stat st;
    if (lstat(path, &st) == 0 && !S_ISREG(st.st_mode)) return NULL;
    int fd = open(path, O_RDWR | O_CREAT | O_NOFOLLOW | O_CLOEXEC, 0644);
    if (fd < 0) return NULL;
    if (fstat(fd, &st) != 0 || !S_ISREG(st.st_mode)) {
        close(fd);
        return NULL;
    }
    void *mem = sc_shm_map(fd, sizeof(struct sc_tap4_shm));
    close(fd);
    if (!mem) return NULL;
    /* Touch every page on this SCHED_OTHER thread so RT callbacks never page-fault. */
    memset(mem, 0, sizeof(struct sc_tap4_shm));
    struct sc_tap4_shm *s = (struct sc_tap4_shm *)mem;
    s->version = SC_TAP4_VERSION;
    s->ring_frames = SC_TAP4_FRAMES;
    s->channels = SC_TAP4_CHANS;
    s->writer_pid = (uint32_t)getpid();
    s->writer_hb_ms = (uint32_t)(sc_tap4_now_ns() / 1000000ull);
    __atomic_store_n(&s->magic, SC_TAP4_MAGIC, __ATOMIC_RELEASE);
    return s;
}

/* Non-RT periodic housekeeping: rate probe + stale-reader auto-disarm. */
static inline void sc_tap4_housekeep(struct sc_tap4_shm *s, struct sc_tap4_probe *p) {
    if (!s || !p) return;
    uint64_t now_ns = sc_tap4_now_ns();
    uint32_t now_ms = (uint32_t)(now_ns / 1000000ull);
    __atomic_store_n(&s->writer_hb_ms, now_ms, __ATOMIC_RELAXED);

    uint32_t tot = __atomic_load_n(&s->total_frames, __ATOMIC_RELAXED);
    if (p->last_ns == 0u) {
        p->last_ns = now_ns;
        p->last_frames = tot;
    } else if (now_ns - p->last_ns >= 800000000ull) {
        uint32_t df = tot - p->last_frames;
        if (df > 0u) {
            double hz = (double)df * 1e9 / (double)(now_ns - p->last_ns);
            uint32_t snapped = sc_tap4_snap_rate(hz);
            if (snapped) __atomic_store_n(&s->sample_rate, snapped, __ATOMIC_RELEASE);
        }
        p->last_ns = now_ns;
        p->last_frames = tot;
    }

    if (__atomic_load_n(&s->armed, __ATOMIC_RELAXED)) {
        uint32_t hb = __atomic_load_n(&s->reader_hb_ms, __ATOMIC_ACQUIRE);
        if ((uint32_t)(now_ms - hb) > SC_TAP4_STALE_MS) {
            __atomic_store_n(&s->armed, 0u, __ATOMIC_RELEASE);
        }
    }
}

#endif
