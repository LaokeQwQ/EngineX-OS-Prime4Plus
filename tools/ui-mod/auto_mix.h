/* Auto Mix (#578): how loud a deck is while the unit goes from one song to the next by itself. The pure part.
 *
 * Who does what. The UI pack decides when and on which decks (scAm* in auto_mix.qml). stream-sync works the two places out from the library
 * (pkg/webui/auto_mix.go) and writes what each deck shall do into /run/enginex/auto-mix. The hook fades: a gain in the deck's own sound, where our
 * hook reads it anyway (hook_ls_stem_read, hook_ls_single). That is before Key Lock, before the channel and before the mixer chip of a PRIME 4, so no
 * fader, no EQ and no filter is moved, and it is the same on all 16 models, the two layers of a player included.
 *
 *  - The time runs here, by the clock of the output blocks. A screen that stands still for a second does not stop a fade.
 *  - Between two reads the gain goes in a straight line from where it was, whatever the length of a read: there is no step at the edge of a block.
 *  - A deck that nothing is asked of is not multiplied at all.
 *  - Nothing here lasts for ever: a deck that is held silent, or that has been faded out, comes back by itself when nobody asks for it any more.
 *
 * Two curves. Songs beside each other (another tempo, no grid) have nothing in common: equal power, -3 dB in the middle, and together they are as loud
 * as one alone. Songs on the same beat have their kicks in common, which would add up to 3 dB then: half way to equal level, -4.5 dB in the middle.
 *
 * A third way, Auto Mix Style "EQ" (auto_mix_eq.h), for songs on the same beat: mids and highs cross over one after the other, and the bass changes
 * hands at a bar line. Asked for with a record of its own behind the answers; without one everything here is as it was.
 *
 * For the audio threads: no allocation, no lock, no wait, no I/O, no libm. */
#ifndef ENGINEX_AUTO_MIX_H
#define ENGINEX_AUTO_MIX_H

#include <stdint.h>
#include <string.h>

#include "auto_mix_eq.h"

#ifndef SC_AM_DIR
#define SC_AM_DIR "/run/enginex"
#endif
#define SC_AM_PATH SC_AM_DIR "/auto-mix"
enum {
    SC_AM_DECKS = 4,
    SC_AM_LET_GO_MS = 60,   /* back to the full level, also when the DJ takes over */
    SC_AM_LONGEST_MS = 180000,
    SC_AM_STOOD = 24,       /* output blocks (about 0.2 s) without a read: the deck stood, and starts at the gain of the moment */
    SC_AM_EDGE = 96,        /* the whole way from 0 to 1 takes at least so many frames, however short a read is */
    SC_AM_BLOCK = 128,      /* frames of an output block until the first one has been counted; no way is shorter in a piece */
};
enum { SC_AM_FREE, SC_AM_SILENT, SC_AM_IN, SC_AM_OUT, SC_AM_KINDS };

/* What a deck shall do; written by stream-sync, one for each deck. seq is odd while it is written. posted_ns: CLOCK_MONOTONIC; /run outlives Engine, so
 * one from before this Engine started is not for it. ms: how long a fade takes. keep_ms: how long the deck stays silent (or faded out) unasked.
 * apart: 1 for two songs that are not on the same beat. */
struct sc_am_want {
    uint32_t seq, serial, kind, ms, keep_ms, apart;
    uint64_t posted_ns;
};
/* What the hook says about it, behind the four wants: which one it has taken, and the gain it is at. */
struct sc_am_told {
    uint32_t serial, kind;
    uint32_t gain_bits; /* a float */
    uint32_t blocks;
};
/* With an "in" or an "out" of the EQ style: written with the want whose serial it names. rate: frames a second of the deck's song, 0 for the plain
 * fade; swap: the frame of this song at which the basses have changed hands. light: "EQ Light", a volume fade with the bass of the song that does
 * not have it turned down. */
struct sc_am_eq_want {
    uint32_t serial, rate, swap, light;
};
struct sc_am_feed {
    struct sc_am_want want[SC_AM_DECKS];
    struct sc_am_told told[SC_AM_DECKS];
    struct sc_am_eq_want eq[SC_AM_DECKS];
};
_Static_assert(sizeof(struct sc_am_want) == 32 && sizeof(struct sc_am_told) == 16 && sizeof(struct sc_am_eq_want) == 16 && sizeof(struct sc_am_feed) == 256,
               "pkg/webui/auto_mix.go writes these");

struct sc_am_deck {
    /* the output callback, before the decks are calculated */
    uint32_t serial, kind, ms, keep_ms, apart;
    uint64_t since;
    float from;             /* the gain when this kind began */
    /* from there to the deck's render thread: the gain at the end of this block */
    uint32_t to_bits, blocks;
    /* the render thread */
    float cur, step, goal;  /* goal: sc_am_to in the last block that was read */
    int rests;              /* it has not moved since */
    uint32_t seen, frames, last; /* the block of the last read; output frames counted in it, and in the one before */
    int known;
    /* EQ style: what the output callback takes from the want, */
    uint32_t eq_rate, eq_swap, eq_light;
    /* hands to the render thread with every block (rm, hs: the roots sc_am_eq_mix takes), */
    uint32_t way, rate_to, swap_to, light_to, rm_bits, hs_bits;
    /* and what the render thread is at */
    int engaged;
    float rm, rl, hs, rm_step, hs_step;
    struct sc_am_eq eq;
};

static inline float sc_am_sin(float x) /* sin(pi / 2 * x), 0 <= x <= 1 */
{
    const float q = x * x;
    return x * (1.5707963f - q * (0.6459641f - q * (0.0796926f - q * (0.0046818f - q * 0.0001604f))));
}
static inline float sc_am_curve(float x, uint32_t apart)
{
    if (!(x > 0.0f)) return 0.0f;
    if (x >= 1.0f) return 1.0f;
    const float g = apart ? sc_am_sin(x) : 0.46f * sc_am_sin(x) + 0.54f * x;
    return g < 1.0f ? g : 1.0f; /* the sine is a millionth too long at its end */
}

/* The gain of a kind, so long after it began; *over: it is through, and the deck is free. */
static inline float sc_am_at(uint32_t kind, float from, uint32_t ms, uint32_t keep_ms, uint32_t apart, uint64_t ns, int *over)
{
    const float gone = (float)(ns / 1000u) * 0.001f; /* ms */
    const float away = gone / (float)SC_AM_LET_GO_MS;
    *over = 0;
    switch (kind) {
    case SC_AM_SILENT:
        *over = gone >= (float)keep_ms;
        return away >= 1.0f ? 0.0f : from * (1.0f - away);
    case SC_AM_IN:
        *over = gone >= (float)ms;
        return *over ? 1.0f : from + (1.0f - from) * sc_am_curve(gone / (float)ms, apart);
    case SC_AM_OUT:
        *over = gone >= (float)ms + (float)keep_ms;
        return from * sc_am_curve(1.0f - gone / (float)ms, apart);
    default:
        return away >= 1.0f ? 1.0f : from + (1.0f - from) * away;
    }
}

/* The EQ style's gains of the mids and of the highs, so long after an "in" or an "out" began: the highs of the new song first, then its mids; the old
 * song's mids go out before its highs. Each pair crosses over near equal power. The bass is not here: it goes by its place in the song. */
static inline float sc_am_eq_curve(float x) { return x <= 0.0f ? 0.0f : x >= 1.0f ? 1.0f : 0.7f * sc_am_sin(x) + 0.3f * x; }
static inline void sc_am_eq_at(uint32_t kind, float from, uint32_t ms, uint64_t ns, float *mid, float *high)
{
    const float x = (float)(ns / 1000u) * 0.001f / (float)ms;
    const float m = sc_am_ramp(x, 0.2f, 0.5f, 0.9f), h = sc_am_ramp(x, 0.0f, 0.4f, 1.0f);
    if (kind == SC_AM_IN) {
        *mid = from + (1.0f - from) * sc_am_eq_curve(m);
        *high = from + (1.0f - from) * sc_am_eq_curve(h);
    } else {
        *mid = from * sc_am_eq_curve(1.0f - m);
        *high = from * sc_am_eq_curve(1.0f - h);
    }
}

/* The gain of a deck in the EQ style is that of its mids; *high: how far its highs stand over them (the root sc_am_eq_mix takes). Never inlined: the
 * plain fade's sums are then compiled as they were before there was an EQ, to the last bit also where the compiler joins a product and a sum. */
__attribute__((noinline, unused)) static float sc_am_eq_gain(uint32_t kind, float from, uint32_t ms, uint64_t ns, float *high)
{
    float mid, top;
    sc_am_eq_at(kind, from, ms, ns, &mid, &top);
    const float g = mid > top / SC_AM_HIGH_MOST ? mid : top / SC_AM_HIGH_MOST;
    *high = g > 0.0f ? sc_am_sqrt(top / g) : 1.0f;
    return g;
}

static inline void sc_am_put(uint32_t *at, float v)
{
    uint32_t bits;
    memcpy(&bits, &v, sizeof bits);
    __atomic_store_n(at, bits, __ATOMIC_RELAXED);
}
static inline float sc_am_get(const uint32_t *at)
{
    const uint32_t bits = __atomic_load_n(at, __ATOMIC_RELAXED);
    float v;
    memcpy(&v, &bits, sizeof v);
    return v;
}

static inline float sc_am_to(const struct sc_am_deck *d)
{
    const uint32_t bits = __atomic_load_n(&d->to_bits, __ATOMIC_RELAXED);
    float g;
    memcpy(&g, &bits, sizeof g);
    return d->known ? g : 1.0f;
}

static inline void sc_am_begin(struct sc_am_deck *d, uint32_t kind, uint32_t ms, uint32_t keep_ms, uint32_t apart, uint64_t now)
{
    d->from = sc_am_to(d);
    d->kind = kind;
    d->apart = apart;
    d->ms = ms < 1 ? 1 : ms > SC_AM_LONGEST_MS ? SC_AM_LONGEST_MS : ms;
    d->keep_ms = keep_ms > SC_AM_LONGEST_MS ? SC_AM_LONGEST_MS : keep_ms;
    d->since = now;
}

/* Once per output block, before Engine calculates the decks. epoch: when this Engine started. */
static inline void sc_am_block(struct sc_am_deck d[SC_AM_DECKS], struct sc_am_feed *feed, uint64_t now, uint64_t epoch)
{
    for (unsigned i = 0; i < SC_AM_DECKS; i++, d++) {
        if (feed) {
            const struct sc_am_want *w = &feed->want[i];
            const uint32_t seq = __atomic_load_n(&w->seq, __ATOMIC_ACQUIRE);
            if (seq && !(seq & 1u)) {
                struct sc_am_want got;
                struct sc_am_eq_want eq;
                memcpy(&got, w, sizeof got);
                memcpy(&eq, &feed->eq[i], sizeof eq);
                __atomic_thread_fence(__ATOMIC_ACQUIRE);
                /* one that is being written is taken in the next block */
                if (__atomic_load_n(&w->seq, __ATOMIC_ACQUIRE) == seq && got.serial != d->serial && got.posted_ns >= epoch && got.kind < SC_AM_KINDS) {
                    d->serial = got.serial;
                    d->eq_rate = eq.serial == got.serial && eq.rate >= 8000 && eq.rate <= 192000 && (got.kind == SC_AM_IN || got.kind == SC_AM_OUT) ? eq.rate : 0;
                    d->eq_swap = eq.swap;
                    d->eq_light = d->eq_rate && eq.light == 1;
                    if (got.kind != SC_AM_FREE || d->kind != SC_AM_FREE) sc_am_begin(d, got.kind, got.ms, got.keep_ms, got.apart, now);
                }
            }
        }
        int over;
        const uint64_t ns = now > d->since ? now - d->since : 0;
        /* EQ Light goes by equal power: the basses cannot add up, the reason for the lower curve of two songs on a beat is gone. */
        float g = sc_am_at(d->kind, d->from, d->ms, d->keep_ms, d->apart | d->eq_light, ns, &over), high = 1.0f;
        /* After the OUT fade there is only the silent hold. If Continue loads another song, its frame zero must not bring the bass back. */
        const uint32_t way = !d->eq_rate ? SC_AM_EQ_NONE : d->kind == SC_AM_IN ? SC_AM_EQ_IN
            : d->kind == SC_AM_OUT && ns < (uint64_t)d->ms * 1000000u ? SC_AM_EQ_OUT : SC_AM_EQ_NONE;
        if (way && !d->eq_light) g = sc_am_eq_gain(d->kind, d->from, d->ms, ns, &high); /* EQ Light: the volume is the plain fade's */
        uint32_t bits;
        memcpy(&bits, &g, sizeof bits);
        __atomic_store_n(&d->to_bits, bits, __ATOMIC_RELAXED);
        sc_am_put(&d->rm_bits, sc_am_sqrt(sc_am_sqrt(g)));
        sc_am_put(&d->hs_bits, high);
        __atomic_store_n(&d->rate_to, d->eq_rate, __ATOMIC_RELAXED);
        __atomic_store_n(&d->swap_to, d->eq_swap, __ATOMIC_RELAXED);
        __atomic_store_n(&d->light_to, d->eq_light, __ATOMIC_RELAXED);
        __atomic_store_n(&d->way, way, __ATOMIC_RELEASE); /* behind its rate and place: who reads it first has theirs */
        d->known = 1;
        __atomic_store_n(&d->blocks, d->blocks + 1, __ATOMIC_RELEASE);
        if (over) sc_am_begin(d, SC_AM_FREE, 1, 0, 0, now);
        if (feed && d->serial) {
            struct sc_am_told *t = &feed->told[i];
            __atomic_store_n(&t->kind, d->kind, __ATOMIC_RELAXED);
            __atomic_store_n(&t->gain_bits, bits, __ATOMIC_RELAXED);
            __atomic_store_n(&t->blocks, d->blocks, __ATOMIC_RELAXED);
            __atomic_store_n(&t->serial, d->serial, __ATOMIC_RELEASE);
        }
    }
}

/* The render thread is about to read `frames` frames in one piece (0: one at a time). 0: the sound stays as it is. */
static inline int sc_am_reads(struct sc_am_deck *d, uint32_t frames)
{
    const uint32_t block = __atomic_load_n(&d->blocks, __ATOMIC_ACQUIRE), gone = block - d->seen;
    if (!block) return 0;
    const float to = sc_am_to(d);
    if (gone > SC_AM_STOOD || !d->last) {
        d->cur = to; /* nothing was heard, there is nothing to go on from */
        d->step = 0.0f;
        if (!d->last) d->last = SC_AM_BLOCK;
    }
    if (gone) {
        d->last = d->frames ? d->frames : d->last;
        d->frames = 0;
        d->rests = d->goal == to;
        d->goal = to;
    }
    d->seen = block;
    /* The sum of the steps ends a rounding beside a goal that stands, and from there no step is large enough to change the number any more. -90 dB. */
    if (d->rests && d->cur - to < 3e-5f && to - d->cur < 3e-5f) d->cur = to;
    if (d->cur == to) {
        d->step = 0.0f;
        return to != 1.0f;
    }
    if (gone || frames || d->step == 0.0f) {
        const float most = 1.0f / (float)SC_AM_EDGE;
        const uint32_t way = !frames ? d->last : frames > SC_AM_BLOCK ? frames : SC_AM_BLOCK; /* a short piece goes a part of the way */
        d->step = (to - d->cur) / (float)way;
        if (d->step > most) d->step = most;
        if (d->step < -most) d->step = -most;
    }
    return 1;
}

static inline float sc_am_next(struct sc_am_deck *d, float to)
{
    if (d->cur != to) {
        d->cur += d->step;
        if (d->step >= 0.0f ? d->cur > to : d->cur < to) d->cur = to;
    }
    return d->cur;
}

static inline float sc_am_step(float from, float to, float way, float most)
{
    const float step = (to - from) / way;
    return step > most ? most : step < -most ? -most : step;
}
static inline float sc_am_go(float at, float to, float step)
{
    if (at == to) return to;
    at += step;
    /* A sum of steps ends a rounding beside its goal, and from there no step is large enough to change the number any more: set on it. */
    return step == 0.0f || (step > 0.0f ? to - at < 3e-5f : at - to < 3e-5f) ? to : at;
}

/* The deck's sound through the shelves. pos: the frame of the song that the first one is; piece: the length of a read, 0 for one frame at a time.
 * gone: blocks since the last read; stood: it was not heard, so there is nothing to go on from. */
SC_AM_SIMD static inline void sc_am_eq_play(struct sc_am_deck *d, float *const *ch, uint32_t channels, uint32_t frames, uint32_t piece, double pos,
                                            uint32_t gone, int stood)
{
    uint32_t way = __atomic_load_n(&d->way, __ATOMIC_ACQUIRE);
    const uint32_t rate = __atomic_load_n(&d->rate_to, __ATOMIC_RELAXED), swap = __atomic_load_n(&d->swap_to, __ATOMIC_RELAXED);
    const uint32_t light = __atomic_load_n(&d->light_to, __ATOMIC_RELAXED);
    if (!rate) way = SC_AM_EQ_NONE; /* the block after this one is being written: its "no rate" with this one's "way" */
    const float rm_to = sc_am_get(&d->rm_bits), hs_to = sc_am_get(&d->hs_bits);
    const int begins = !d->engaged || (way && rate != d->eq.rate);
    if (begins) {
        if (!way) return;
        sc_am_eq_start(&d->eq, rate);
        /* a plain gain so far: both shelves' steps at the same root are that gain, and nothing is heard of them coming */
        d->rm = d->rl = sc_am_sqrt(sc_am_sqrt(d->cur > 0.0f ? d->cur : 0.0f));
        d->hs = 1.0f;
        d->rm_step = d->hs_step = 0.0f;
        d->engaged = 1;
    }
    if (channels > SC_AM_CHANNELS) channels = SC_AM_CHANNELS;
    if (stood) { /* there is nothing to go on from */
        if (!begins) sc_am_eq_start(&d->eq, d->eq.rate);
        d->rm = rm_to;
        d->hs = hs_to;
        d->rl = way ? sc_am_bass_of(way, pos, (double)swap, d->eq.per, light, rm_to) : rm_to;
    }
    if (gone || piece || begins) {
        const float over = (float)(!piece ? d->last : piece > SC_AM_BLOCK ? piece : SC_AM_BLOCK);
        d->rm_step = sc_am_step(d->rm, rm_to, over, 1.0f / (float)SC_AM_EDGE);
        d->hs_step = sc_am_step(d->hs, hs_to, over, 3.0f / (float)SC_AM_EDGE);
    }
    /* the bass goes by its place; taken over by the DJ, it comes back beside the rest */
    const float most = way ? 4.0f * d->eq.per : d->eq.per;
    float mix[SC_AM_CHUNK][6], none[SC_AM_CHUNK]; /* none: stands in for a channel that is not there */
    for (uint32_t done = 0; done < frames;) {
        const uint32_t n = frames - done < SC_AM_CHUNK ? frames - done : SC_AM_CHUNK;
        for (uint32_t i = 0; i < n; i++) {
            d->rm = sc_am_go(d->rm, rm_to, d->rm_step);
            d->hs = sc_am_go(d->hs, hs_to, d->hs_step);
            const float want = way ? sc_am_bass_of(way, pos + (double)(done + i), (double)swap, d->eq.per, light, d->rm) : d->rm, by = want - d->rl;
            d->rl = by > most ? d->rl + most : by < -most ? d->rl - most : want;
            sc_am_eq_mix(d->rm, d->rl, d->hs, mix[i]);
        }
        for (uint32_t p = 0; p * 2 < channels; p++) {
            float *l = ch[2 * p], *r = 2 * p + 1 < channels ? ch[2 * p + 1] : NULL;
            if (!l || !r)
                for (uint32_t i = 0; i < n; i++) none[i] = 0.0f;
            sc_am_eq_pair(&d->eq, p, l ? l + done : none, r ? r + done : none, n, mix);
        }
        done += n;
    }
    const float gain = d->rm * d->rm;
    d->cur = gain * gain;
    d->step = 0.0f;
    if (!way && d->rm == rm_to && d->rl == d->rm && d->hs == 1.0f) d->engaged = 0; /* the shelves give back what comes in: they can go */
    if (gone) sc_am_eq_quiet(&d->eq, channels);
}

/* A piece of the deck's sound, all channels. pos: the frame of the song that the first one is. */
static inline void sc_am_planar_at(struct sc_am_deck *d, float *const *ch, uint32_t channels, uint32_t frames, double pos)
{
    if (!frames) return;
    const uint32_t gone = __atomic_load_n(&d->blocks, __ATOMIC_ACQUIRE) - d->seen;
    const int stood = gone > SC_AM_STOOD || !d->last;
    const int on = sc_am_reads(d, frames);
    if (d->engaged || __atomic_load_n(&d->way, __ATOMIC_RELAXED)) {
        sc_am_eq_play(d, ch, channels, frames, frames, pos, gone, stood);
        return;
    }
    if (!on) return;
    const float to = sc_am_to(d);
    for (uint32_t i = 0; i < frames; i++) {
        const float g = sc_am_next(d, to);
        for (uint32_t c = 0; c < channels; c++)
            if (ch[c]) ch[c][i] *= g;
    }
    /* What the sum of the steps is beside the end of the way. */
    const float rest = to - d->cur;
    if ((rest < 0.0f ? -rest : rest) <= (d->step < 0.0f ? -d->step : d->step)) d->cur = to;
}
static inline void sc_am_planar(struct sc_am_deck *d, float *const *ch, uint32_t channels, uint32_t frames) { sc_am_planar_at(d, ch, channels, frames, 0.0); }

/* One output frame of it. */
static inline void sc_am_frame_at(struct sc_am_deck *d, float *out, uint32_t channels, double pos)
{
    const uint32_t gone = __atomic_load_n(&d->blocks, __ATOMIC_ACQUIRE) - d->seen;
    const int stood = gone > SC_AM_STOOD || !d->last;
    const int on = sc_am_reads(d, 0);
    d->frames++;
    if (d->engaged || __atomic_load_n(&d->way, __ATOMIC_RELAXED)) {
        float *one[SC_AM_CHANNELS];
        const uint32_t n = channels < SC_AM_CHANNELS ? channels : SC_AM_CHANNELS;
        for (uint32_t c = 0; c < n; c++) one[c] = out + c;
        sc_am_eq_play(d, one, n, 1, 0, pos, gone, stood);
        return;
    }
    if (!on) return;
    const float g = sc_am_next(d, sc_am_to(d));
    for (uint32_t c = 0; c < channels; c++) out[c] *= g;
}
static inline void sc_am_frame(struct sc_am_deck *d, float *out, uint32_t channels) { sc_am_frame_at(d, out, channels, 0.0); }

#endif
