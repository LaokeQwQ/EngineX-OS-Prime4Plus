/* What was late when the sound card ran dry (#506). A PRIME 4's logs said that there had been 47 gaps in three evenings and nothing about any of them: nothing was
 * loaded, nothing analysed, and the sound was computed in half of its time.
 *
 * The thread that computes the sound goes round: it computes a block, hands it to the card, and waits there until the card has room. So one of four things has
 * taken too long when the card says that it had nothing left, and they have different causes:
 *   card   the write before: the card itself was late (USB, its interrupt)
 *   wait   from there until the block was begun: somebody else had the processor, or Engine waited for something
 *   sound  the block itself. work is the part of that in which this thread computed: much less than sound means that it was pushed aside (aside: how often) or
 *          waited for another thread (paused: how often); about as much means that there was too much to do. pages: memory that was not there
 *   way    from there to the card
 * And beside them: the core, how long ago the last block of the input came and how often the input itself had a gap, how long ago the last gap was. Gaps come in
 * bursts, and the first one of a burst tells the most, so the last fifteen are kept.
 * speed: how fast the core ran at the end of the block, in percent of the fastest seen. A unit's clock follows the load, and work that has time to spare at the full
 * clock takes a third longer at the lowest: too much to do and too slow a clock look the same otherwise (an SC LIVE 4 with 11.4 of 11.6 ms in single blocks).
 *
 * Audio threads: no lock, no wait, no allocation. All times in microseconds, of one clock. */
#ifndef ENGINEX_SOUND_GAP_H
#define ENGINEX_SOUND_GAP_H

#include <stdint.h>

enum { SC_GAPS = 16 }; /* one of them may just be written over, so fifteen */
struct sc_gap_times {
    uint32_t card, wait, sound, work, way, lasts; /* lasts: how long such a block is heard */
    uint32_t aside, paused, pages, core;
    uint32_t input, inputs;                       /* since the last block of the input; its gaps so far */
    uint32_t before;                              /* since the gap before this one, 0: there was none */
    uint32_t speed;                               /* 0: not measured */
};
enum { SC_GAP_WORDS = sizeof(struct sc_gap_times) / sizeof(uint32_t) };
struct sc_gap_load { uint64_t work; uint32_t aside, paused, pages; }; /* this thread's, since it began: ns, and how often */
struct sc_gap {
    uint64_t began, done, written, last; /* ns */
    struct sc_gap_load load;             /* at the begin, then for the block */
    uint32_t card, lasts, core;
    uint32_t blocks, best, speed;        /* best: the quickest run of the steps below so far, ns */
    uint32_t ring[SC_GAPS][SC_GAP_WORDS];
    uint32_t count;                      /* gaps kept so far */
    uint64_t input;                      /* the input's thread: when its last block came, */
    uint32_t inputs;                     /* and how often it had a gap */
};

static inline uint32_t sc_gap_us(uint64_t from, uint64_t to) {
    const uint64_t us = to > from ? (to - from) / 1000u : 0u;
    return us > 99999999u ? 99999999u : (uint32_t)us;
}
static inline void sc_gap_begin(struct sc_gap *g, uint64_t now, struct sc_gap_load load) {
    g->began = now;
    g->load = load;
}
/* So many steps always take the same number of cycles: what a run of them takes says how fast the core runs just now. */
enum { SC_GAP_STEPS = 600 };
static inline void sc_gap_steps(uint32_t n) {
#if defined(__arm__)
    __asm__ volatile("1: subs %0, %0, #1\n\tbne 1b" : "+r"(n) : : "cc");
#elif defined(__aarch64__)
    __asm__ volatile("1: subs %w0, %w0, #1\n\tb.ne 1b" : "+r"(n) : : "cc");
#else
    for (; n; n--) __asm__ volatile("" : "+r"(n));
#endif
}
/* Is it worth measuring behind this block? One that took more than half its time, and every 256th, to know what the full speed is. */
static inline int sc_gap_due(struct sc_gap *g, uint64_t now, uint32_t lasts_us) {
    return (++g->blocks & 255u) == 0u || (lasts_us && sc_gap_us(g->began, now) > lasts_us / 2u);
}
/* quick: the quickest of a few runs of the steps, in ns; 0: not measured. */
static inline void sc_gap_done(struct sc_gap *g, uint64_t now, struct sc_gap_load load, uint32_t lasts_us, uint32_t core, uint32_t quick) {
    if (quick && (!g->best || quick < g->best)) g->best = quick;
    g->speed = quick ? g->best * 100u / quick : 0u;
    g->done = now;
    g->load.work = load.work > g->load.work ? load.work - g->load.work : 0u;
    g->load.aside = load.aside - g->load.aside;
    g->load.paused = load.paused - g->load.paused;
    g->load.pages = load.pages - g->load.pages;
    g->lasts = lasts_us;
    g->core = core;
}
/* A write that went in at `in` and came back at `out`. gap: the card had run dry before it. */
static inline void sc_gap_write(struct sc_gap *g, uint64_t in, uint64_t out, int gap) {
    if (gap && g->written && g->began >= g->written && g->done >= g->began && in >= g->done) {
        const uint64_t input = __atomic_load_n(&g->input, __ATOMIC_RELAXED);
        union { struct sc_gap_times t; uint32_t word[SC_GAP_WORDS]; } u = {{
            .card = g->card, .wait = sc_gap_us(g->written, g->began), .sound = sc_gap_us(g->began, g->done), .work = (uint32_t)(g->load.work / 1000u),
            .way = sc_gap_us(g->done, in), .lasts = g->lasts, .aside = g->load.aside, .paused = g->load.paused, .pages = g->load.pages, .core = g->core,
            .input = input ? sc_gap_us(input, in) : 0u, .inputs = __atomic_load_n(&g->inputs, __ATOMIC_RELAXED), .before = g->last ? sc_gap_us(g->last, in) : 0u, .speed = g->speed}};
        const uint32_t n = __atomic_load_n(&g->count, __ATOMIC_RELAXED);
        for (unsigned w = 0; w < SC_GAP_WORDS; w++) __atomic_store_n(&g->ring[n % SC_GAPS][w], u.word[w], __ATOMIC_RELAXED);
        __atomic_store_n(&g->count, n + 1u, __ATOMIC_RELEASE);
    }
    if (gap) g->last = in;
    g->card = sc_gap_us(in, out);
    g->written = out;
}
/* The input's thread: a block came at `now`, or (gap) the card had more than it could keep. */
static inline void sc_gap_heard(struct sc_gap *g, uint64_t now, int gap) {
    if (gap) __atomic_fetch_add(&g->inputs, 1u, __ATOMIC_RELAXED);
    else __atomic_store_n(&g->input, now, __ATOMIC_RELAXED);
}
/* The oldest gap after the first `*told` that is still there, for one other thread. 0: none. */
static inline int sc_gap_read(struct sc_gap *g, uint32_t *told, struct sc_gap_times *t) {
    for (;;) {
        const uint32_t n = __atomic_load_n(&g->count, __ATOMIC_ACQUIRE);
        if (n - *told > SC_GAPS) *told = n - SC_GAPS;
        if (n == *told) return 0;
        union { struct sc_gap_times t; uint32_t word[SC_GAP_WORDS]; } u;
        for (unsigned w = 0; w < SC_GAP_WORDS; w++) u.word[w] = __atomic_load_n(&g->ring[*told % SC_GAPS][w], __ATOMIC_RELAXED);
        __atomic_thread_fence(__ATOMIC_ACQUIRE);
        if (__atomic_load_n(&g->count, __ATOMIC_RELAXED) - *told >= SC_GAPS) { /* it may just be written over */
            (*told)++;
            continue;
        }
        (*told)++;
        *t = u.t;
        return 1;
    }
}

#endif
