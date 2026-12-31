/* PRIME 4+ stem pads: Roll, Auto Build Up, Last Word and Vocal Key Play.
 *
 * Settings opens this once. The output block already has CLOCK_MONOTONIC; it reads the eight slots once, without
 * waiting for the writer, and publishes only changes. Each deck sees a command, never the mapped file. No file
 * operation, clock read, allocation or spin in the audio path. Only aligned 32-bit words cross threads on armhf. */
#ifndef SC_STEM_ROLL_CONTROL_H
#define SC_STEM_ROLL_CONTROL_H

#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#if defined(ENGINE_UI_HOOK_TEST) && !defined(SC_ROLL_DIR) && !defined(SC_ROLL_PATH)
/* The hook harnesses exercise settings too. No test without a private path may touch the deck's controls. */
#define SC_ROLL_SYNTHETIC_ONLY
#elif !defined(SC_ROLL_PATH)
#ifndef SC_ROLL_DIR
#define SC_ROLL_DIR "/run/enginex"
#endif
#define SC_ROLL_PATH SC_ROLL_DIR "/stem-roll"
#endif

#define SC_ROLL_TTL_NS UINT64_C(900000000)
#define SC_ROLL_SLOTS 8u
struct sc_roll_command { uint32_t serial, div, start; }; /* div=0: up. start=UINT32_MAX: do not quantise. */

/* Keep the 32-byte ABI. The old low values of div are unchanged. The high
 * nibble selects the new effect; the next nibble is a curve/pitch/glide
 * option, and the low byte the length or transposition. Never reinterpret
 * an unknown value or deliver an action to the wrong part. */
enum {
    SC_ROLL_FIXED = 1u, SC_ROLL_BUILD = 2u, SC_ROLL_WORD = 4u, SC_ROLL_KEY = 8u
};
static inline unsigned sc_roll_action(uint32_t div, unsigned drums)
{
    const uint32_t option = (div >> 8) & 15u, value = div & 255u;
    switch (div >> 12) {
    case 0: return div && div <= 32 && !(div & (div - 1)) ? SC_ROLL_FIXED : 0;
    case 1: /* slope, bit 3: space; beats to maximum speed */
        return drums && (option & 7u) <= 2 && (value == 4 || value == 8 || value == 16 || value == 32) ? SC_ROLL_BUILD : 0;
    case 2: /* 0/+12/-12/+7/-5, bit 3: decay; length in quarter beats */
        return !drums && (option & 7u) <= 4 &&
               (value == 1 || value == 2 || value == 4 || value == 8 || value == 12 || value == 16) ? SC_ROLL_WORD : 0;
    case 3: /* glide; signed semitones biased by twelve */
        return !drums && option <= 2 && value <= 24 ? SC_ROLL_KEY : 0;
    default: return 0;
    }
}

/* stream-sync's little-endian wire format. seq is odd during a write; a keep changes only seq and posted_ns. */
struct sc_roll_slot {
    uint32_t seq, serial, div, start;
    uint32_t time_lo, time_hi, id_lo, id_hi;
};
_Static_assert(sizeof(struct sc_roll_slot) == 32 && __BYTE_ORDER__ == __ORDER_LITTLE_ENDIAN__, "stem-roll slot ABI");
_Static_assert(__atomic_always_lock_free(4, 0), "stem-roll needs lock-free words");

struct sc_roll_message {
    uint32_t generation;
    struct sc_roll_command cmd;
};
struct sc_roll_publication {
    uint32_t revision;
    struct sc_roll_message bank[2];
};
struct sc_roll_history {
    struct sc_roll_slot last;
    int live;
};
static struct {
    const struct sc_roll_slot *feed; /* immutable after the first enable */
    uint32_t generation, epoch_lo, epoch_hi;
    uint32_t held_before[SC_ROLL_SLOTS];
    uint32_t next_generation; /* settings only */
    uint32_t writing, seen_generation;
    uint64_t last_clock; /* only the output thread that took this block touches this and the histories */
    struct sc_roll_history history[SC_ROLL_SLOTS];
    struct sc_roll_publication published[SC_ROLL_SLOTS];
} sc_roll_control;

static inline int sc_roll_ready(void)
{
    return __atomic_load_n(&sc_roll_control.generation, __ATOMIC_ACQUIRE) != 0;
}

static inline uint64_t sc_roll_ns(const struct timespec *t)
{
    return (uint64_t)t->tv_sec * UINT64_C(1000000000) + (uint64_t)t->tv_nsec;
}

/* Settings thread only. Reserve the page even when stream-sync has not started. Never truncate, replace or
 * unmap a file that may be in use. A failure stays silent and the next settings pass can try again. */
static inline void sc_roll_settings(int on)
{
    if (!on) {
        __atomic_store_n(&sc_roll_control.generation, 0, __ATOMIC_RELEASE);
        return;
    }
    if (sc_roll_ready()) return;
    if (!sc_roll_control.feed) {
#ifdef SC_ROLL_SYNTHETIC_ONLY
        return;
#else
#ifdef SC_ROLL_DIR
        if (mkdir(SC_ROLL_DIR, 0755) && errno != EEXIST) return;
#endif
        const int fd = open(SC_ROLL_PATH, O_CREAT | O_RDWR | O_CLOEXEC | O_NOFOLLOW | O_NONBLOCK, 0644);
        if (fd < 0) return;
        struct stat st;
        const off_t bytes = (off_t)(SC_ROLL_SLOTS * sizeof(struct sc_roll_slot));
        void *map = MAP_FAILED;
        if (!fstat(fd, &st) && S_ISREG(st.st_mode) && st.st_size <= bytes &&
            ((st.st_size == bytes && st.st_blocks) || !posix_fallocate(fd, 0, bytes)))
            map = mmap(NULL, (size_t)bytes, PROT_READ, MAP_SHARED | MAP_POPULATE, fd, 0);
        close(fd);
        if (map == MAP_FAILED) return;
        (void)mlock(map, (size_t)bytes); /* already locked on Engine; a single populated tmpfs page */
        sc_roll_control.feed = map;
#endif
    }
    /* A keep from a pad held through disable/enable is not a new press, even with a fresh timestamp. */
    for (unsigned i = 0; i < SC_ROLL_SLOTS; ++i) {
        const uint32_t serial = __atomic_load_n(&sc_roll_control.feed[i].serial, __ATOMIC_RELAXED);
        __atomic_store_n(&sc_roll_control.held_before[i], serial, __ATOMIC_RELAXED);
    }
    struct timespec t;
    if (clock_gettime(CLOCK_MONOTONIC, &t)) return;
    const uint64_t epoch = sc_roll_ns(&t);
    __atomic_store_n(&sc_roll_control.epoch_lo, (uint32_t)epoch, __ATOMIC_RELAXED);
    __atomic_store_n(&sc_roll_control.epoch_hi, (uint32_t)(epoch >> 32), __ATOMIC_RELAXED);
    if (!++sc_roll_control.next_generation) ++sc_roll_control.next_generation;
    __atomic_store_n(&sc_roll_control.generation, sc_roll_control.next_generation, __ATOMIC_RELEASE);
}

/* Keep the previous bank readable across a publication. If two publications overtook the reader it has one
 * more look, never an unbounded seqlock loop. A generation change also silences the old bank immediately. */
static inline struct sc_roll_command sc_roll_command_for(unsigned deck, unsigned k)
{
    const struct sc_roll_command off = {0, 0, 0};
    if (deck >= 4 || (k != 0 && k != 2)) return off; /* audio order: vocal, bass, drums, melody */
    const uint32_t generation = __atomic_load_n(&sc_roll_control.generation, __ATOMIC_ACQUIRE);
    if (!generation) return off;
    const struct sc_roll_publication *pub = &sc_roll_control.published[2 * deck + k / 2];
    for (unsigned attempt = 0; attempt < 2; ++attempt) {
        const uint32_t rev = __atomic_load_n(&pub->revision, __ATOMIC_ACQUIRE);
        const struct sc_roll_message *m = &pub->bank[rev & 1u];
        const uint32_t gen = __atomic_load_n(&m->generation, __ATOMIC_RELAXED);
        const struct sc_roll_command cmd = {
            __atomic_load_n(&m->cmd.serial, __ATOMIC_RELAXED),
            __atomic_load_n(&m->cmd.div, __ATOMIC_RELAXED),
            __atomic_load_n(&m->cmd.start, __ATOMIC_RELAXED)
        };
        __atomic_thread_fence(__ATOMIC_ACQUIRE);
        if (rev == __atomic_load_n(&pub->revision, __ATOMIC_RELAXED))
            return generation == gen && generation == __atomic_load_n(&sc_roll_control.generation, __ATOMIC_ACQUIRE) ? cmd : off;
    }
    return off;
}

static inline void sc_roll_publish(unsigned i, uint32_t generation, struct sc_roll_command cmd)
{
    struct sc_roll_publication *pub = &sc_roll_control.published[i];
    const uint32_t rev = __atomic_load_n(&pub->revision, __ATOMIC_RELAXED) + 1;
    struct sc_roll_message *m = &pub->bank[rev & 1u];
    __atomic_thread_fence(__ATOMIC_RELEASE); /* the previous revision is visible before reusing its old bank */
    __atomic_store_n(&m->generation, generation, __ATOMIC_RELAXED);
    __atomic_store_n(&m->cmd.serial, cmd.serial, __ATOMIC_RELAXED);
    __atomic_store_n(&m->cmd.div, cmd.div, __ATOMIC_RELAXED);
    __atomic_store_n(&m->cmd.start, cmd.start, __ATOMIC_RELAXED);
    __atomic_store_n(&pub->revision, rev, __ATOMIC_RELEASE);
}

static inline uint64_t sc_roll_posted(const struct sc_roll_slot *s)
{
    return ((uint64_t)s->time_hi << 32) | s->time_lo;
}

static inline uint64_t sc_roll_id(const struct sc_roll_slot *s)
{
    return ((uint64_t)s->id_hi << 32) | s->id_lo;
}

/* Return 0 when unchanged or busy. On ARM the acquire fence before the second sequence read matters:
 * neither half of a time or id may come from the following write. */
static inline int sc_roll_read(const struct sc_roll_slot *src, uint32_t known, struct sc_roll_slot *s)
{
    const uint32_t seq = __atomic_load_n(&src->seq, __ATOMIC_ACQUIRE);
    if ((seq & 1u) || seq == known) return 0;
    s->seq = seq;
    s->serial = __atomic_load_n(&src->serial, __ATOMIC_RELAXED);
    s->div = __atomic_load_n(&src->div, __ATOMIC_RELAXED);
    s->start = __atomic_load_n(&src->start, __ATOMIC_RELAXED);
    s->time_lo = __atomic_load_n(&src->time_lo, __ATOMIC_RELAXED);
    s->time_hi = __atomic_load_n(&src->time_hi, __ATOMIC_RELAXED);
    s->id_lo = __atomic_load_n(&src->id_lo, __ATOMIC_RELAXED);
    s->id_hi = __atomic_load_n(&src->id_hi, __ATOMIC_RELAXED);
    __atomic_thread_fence(__ATOMIC_ACQUIRE);
    return seq == __atomic_load_n(&src->seq, __ATOMIC_RELAXED);
}

static inline int sc_roll_in_order(const struct sc_roll_slot *s, const struct sc_roll_history *h)
{
    const struct sc_roll_slot *old = &h->last;
    if (!s->seq || (s->div && !s->serial) ||
        !sc_roll_id(s) || sc_roll_id(s) > UINT64_C(9007199254740991)) return 0;
    if (!old->seq) return 1;
    if (s->seq - old->seq >= UINT32_C(0x80000000) || sc_roll_posted(s) < sc_roll_posted(old)) return 0;
    /* As in stream-sync, only a session idle for five seconds can restart the controller id lower. */
    if (sc_roll_id(s) < sc_roll_id(old) && sc_roll_posted(s) - sc_roll_posted(old) < UINT64_C(5000000000)) return 0;
    /* A heartbeat never changes the action and cannot revive a released or expired press. A new press gets
     * another serial, even when stream-sync reused a lower id after the old session timed out. */
    if (s->serial == old->serial)
        return !s->div || (h->live && s->div == old->div && s->start == old->start && sc_roll_id(s) == sc_roll_id(old));
    return s->serial - old->serial < UINT32_C(0x80000000) && (!s->div || sc_roll_id(s) != sc_roll_id(old));
}

static inline void sc_roll_step(unsigned i, uint32_t generation, uint64_t epoch, uint64_t now)
{
    struct sc_roll_history *h = &sc_roll_control.history[i];
    struct sc_roll_slot next;
    if (sc_roll_read(&sc_roll_control.feed[i], h->last.seq, &next)) {
        const uint64_t posted = sc_roll_posted(&next);
        if (posted >= epoch && posted && (!next.div || h->last.seq || next.serial != __atomic_load_n(&sc_roll_control.held_before[i], __ATOMIC_RELAXED)) &&
            (!next.div || sc_roll_action(next.div, i & 1u)) && sc_roll_in_order(&next, h)) {
            if (posted <= now && now - posted < SC_ROLL_TTL_NS) {
                if (!h->live || next.serial != h->last.serial || next.div != h->last.div)
                    sc_roll_publish(i, generation, (struct sc_roll_command){next.serial, next.div, next.start});
                h->last = next;
                h->live = 1;
                return;
            }
            /* A heartbeat can fall between the start of this block and our read. Do not accept a future
             * stamp, but let the preceding command live out its own lease until the next block. */
            if (posted > now && h->live && next.serial == h->last.serial && next.div &&
                now - sc_roll_posted(&h->last) < SC_ROLL_TTL_NS) return;
        }
    } else if (!h->live || now - sc_roll_posted(&h->last) < SC_ROLL_TTL_NS) {
        return; /* unchanged, or one collision with a write; an odd seq cannot hold the pad forever */
    }
    if (h->live) sc_roll_publish(i, generation, (struct sc_roll_command){0, 0, 0});
    h->live = 0;
}

static inline void sc_roll_clock(const struct timespec *began)
{
    const uint32_t generation = __atomic_load_n(&sc_roll_control.generation, __ATOMIC_ACQUIRE);
    if (!generation) return;
    /* A second output device may have a callback at the same time. One weak attempt; never wait on it. */
    uint32_t idle = 0;
    if (!__atomic_compare_exchange_n(&sc_roll_control.writing, &idle, 1, 1, __ATOMIC_ACQUIRE, __ATOMIC_RELAXED)) return;
    const uint64_t now = sc_roll_ns(began);
    const uint32_t lo = __atomic_load_n(&sc_roll_control.epoch_lo, __ATOMIC_RELAXED);
    const uint32_t hi = __atomic_load_n(&sc_roll_control.epoch_hi, __ATOMIC_RELAXED);
    const uint64_t epoch = ((uint64_t)hi << 32) | lo;
    if (generation == __atomic_load_n(&sc_roll_control.generation, __ATOMIC_ACQUIRE) && now >= epoch) {
        if (generation != sc_roll_control.seen_generation) {
            sc_roll_control.seen_generation = generation;
            sc_roll_control.last_clock = 0;
            for (unsigned i = 0; i < SC_ROLL_SLOTS; ++i) {
                sc_roll_control.history[i].last.seq = 0;
                sc_roll_control.history[i].live = 0;
            }
        }
        if (now >= sc_roll_control.last_clock) {
            sc_roll_control.last_clock = now;
            for (unsigned i = 0; i < SC_ROLL_SLOTS; ++i) sc_roll_step(i, generation, epoch, now);
        }
    }
    __atomic_store_n(&sc_roll_control.writing, 0, __ATOMIC_RELEASE);
}

#endif
