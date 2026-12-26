/* EngineX Stems FX (#511): a Stems pad that takes one part (vocal, bass, drums or melody) out of a playing deck and leaves its echo ringing,
 * for the models without Engine's own.
 *
 * EngineX's own effect, off by default; Engine's own Stems effects are not used or touched. Header-only C11 for the audio callback: no
 * allocation, no lock, no libm. The memory (sc_sfx_bytes) comes from the settings thread, once, when the setting is first switched on.
 *
 * It works in the track's own time (before key lock and pitch): a repeat is one beat of the track and follows the deck's tempo by itself.
 * The tape keeps the last moments of all four parts, as they were heard. When a part goes out its tape stops, and the last beat on it is
 * repeated for SC_SFX_PASSES beats, each time quieter and darker.
 *
 * The parts are only ever read where the deck plays: Engine's reader keeps in memory what lies around the last read, so reading a beat back
 * made it drop what comes next, and the deck had a hole of one block twice a second.
 *
 * How the echo sounds depends only on its age, the heard frames since the part went out. Engine reads ahead of what is heard, and reads
 * some of it again after a jump; sc_sfx_unhear counts that back, and the echo goes back with it and stays on the beat. */
#ifndef SC_STEM_FX_H
#define SC_STEM_FX_H

#include <stddef.h>
#include <stdint.h>

#define SC_SFX_PARTS 4
#define SC_SFX_MAX_BEAT 48000u /* frames of the longest repeat: a beat at 60 BPM and 48 kHz */
#define SC_SFX_MIN_BEAT 6000u  /* and of the shortest, an eighth of a second */
#define SC_SFX_FADE 256u       /* every edge: about 5 ms */
#define SC_SFX_JOIN 64u        /* where the tape itself has a jump in it (a loop's seam) or a hole: the dip on either side */
#define SC_SFX_PASSES 12u      /* the last one is over 50 dB down */
#define SC_SFX_FIRST 0.80f     /* level of the first repeat */
#define SC_SFX_FEEDBACK 0.58f  /* of each following one */
#define SC_SFX_RING 65536u     /* frames of tape, a power of two: the longest beat, the fade after it, and what a deck reads ahead */
#define SC_SFX_PIECE 1024u     /* the most frames asked for at once */
#define SC_SFX_NOWHERE INT64_MIN /* no place in the track: nothing is played, or it runs backwards */

/* ---- one part's echo ---- */
struct sc_sfx_part {
    uint32_t beat; /* frames of one repeat; 0 = silent */
    int64_t begin; /* sc_sfx_tape.total when the part went out: the beat before that is repeated */
    int64_t next;  /* the age the next block should have */
    int there;     /* the last frame came from the tape */
    int cutting;
    uint32_t cut;    /* frames of the closing fade left */
    uint32_t splice; /* frames left of a crossfade from `edge` */
    float edge[2], out[2], lp[2];
    float gain; /* the level the part had */
};

/* ---- what the deck played of its parts ---- */
struct sc_sfx_tape {
    float *side[2 * SC_SFX_PARTS]; /* SC_SFX_RING frames each: the left and the right side of part 0, of part 1 ... */
    int64_t total;                 /* frames heard so far; frame i is at i % SC_SFX_RING */
    int64_t since[SC_SFX_PARTS];   /* the first frame a part's tape has */
    int64_t next;                  /* the frame of the track that would go on from the last one */
    uint32_t run[SC_SFX_PARTS];    /* frames since the last jump or hole, up to SC_SFX_JOIN */
    unsigned held;                 /* bit k: part k's tape stands still for its echo */
};

/* n frames of the track from frame `at` on: the parts' sides to to[0..7], NULL for a part that is not wanted. Returns the parts it had, one
 * bit each; one that is not in memory now is missing. */
typedef unsigned (*sc_sfx_fetch_fn)(void *from, int64_t at, uint32_t n, float *const to[2 * SC_SFX_PARTS]);

static inline size_t sc_sfx_bytes(void) { return (size_t)SC_SFX_RING * 2 * SC_SFX_PARTS * sizeof(float); } /* of one deck's tape */

/* One beat of the track in its own frames, halved or doubled until it fits; 0 when the tempo or the rate makes no sense. */
static inline uint32_t sc_sfx_beat(double bpm, double rate)
{
    if (!(bpm >= 20.0 && bpm <= 400.0) || !(rate >= 8000.0 && rate <= 192000.0)) return 0;
    double f = rate * 60.0 / bpm;
    while (f > SC_SFX_MAX_BEAT) f *= 0.5;
    while (f < SC_SFX_MIN_BEAT) f *= 2.0;
    return (uint32_t)(f + 0.5);
}

/* What was played before belongs to nothing any more. */
static inline void sc_sfx_forget(struct sc_sfx_tape *t)
{
    t->next = SC_SFX_NOWHERE;
    for (unsigned k = 0; k < SC_SFX_PARTS; k++) {
        t->since[k] = t->total;
        t->run[k] = 0;
    }
}

/* The last n frames were read ahead and never heard. */
static inline void sc_sfx_unhear(struct sc_sfx_tape *t, struct sc_sfx_part p[SC_SFX_PARTS], uint32_t n)
{
    t->total -= n;
    if (t->next != SC_SFX_NOWHERE) t->next -= n;
    for (unsigned k = 0; k < SC_SFX_PARTS; k++) {
        if (t->since[k] > t->total) {
            t->since[k] = t->total;
            t->run[k] = 0;
        }
        if (p[k].beat && p[k].begin > t->total) p[k].begin = t->total; /* it goes out here */
    }
}

static inline void sc_sfx_break(struct sc_sfx_tape *t, unsigned k) /* the tape of part k does not go on from its last frame */
{
    for (uint32_t j = 0; j < SC_SFX_JOIN && t->total - 1 - j >= t->since[k]; j++) {
        const uint32_t i = (uint32_t)(t->total - 1 - j) & (SC_SFX_RING - 1);
        t->side[2 * k][i] *= (float)j * (1.0f / SC_SFX_JOIN);
        t->side[2 * k + 1][i] *= (float)j * (1.0f / SC_SFX_JOIN);
    }
    t->run[k] = 0;
}

/* The deck plays n frames from frame `at` of the track on; fetch NULL: it has no separated parts now. */
static inline void sc_sfx_hear(struct sc_sfx_tape *t, const struct sc_sfx_part p[SC_SFX_PARTS], int64_t at, uint32_t n, sc_sfx_fetch_fn fetch, void *from)
{
    const int jump = at != t->next;
    if (at == SC_SFX_NOWHERE) fetch = NULL;
    for (int first = 1; n; first = 0) {
        const uint32_t i = (uint32_t)t->total & (SC_SFX_RING - 1);
        uint32_t c = n < SC_SFX_PIECE ? n : SC_SFX_PIECE;
        unsigned wanted = 0;
        float *to[2 * SC_SFX_PARTS];
        if (c > SC_SFX_RING - i) c = SC_SFX_RING - i;
        for (unsigned k = 0; k < SC_SFX_PARTS; k++) {
            int64_t room = c;
            if (p[k].beat) { /* the beat before the part went out stays, and a little after it, for the seams */
                t->held |= 1u << k;
                room = p[k].begin + SC_SFX_FADE - t->total;
            } else if (t->held >> k & 1u) {
                t->held &= ~(1u << k);
                t->since[k] = t->total;
                t->run[k] = 0;
            }
            if (room > 0) wanted |= 1u << k;
            if (room > 0 && room < c) c = (uint32_t)room;
            to[2 * k] = room > 0 ? t->side[2 * k] + i : NULL;
            to[2 * k + 1] = room > 0 ? t->side[2 * k + 1] + i : NULL;
            if (room > 0 && first && jump) sc_sfx_break(t, k); /* Engine fades that, the tape dips */
        }
        const unsigned got = wanted && fetch ? fetch(from, at, c, to) : 0;
        for (unsigned k = 0; k < SC_SFX_PARTS; k++) {
            if (!(wanted >> k & 1u)) continue;
            if (got >> k & 1u) {
                for (uint32_t j = 0; j < c && t->run[k] < SC_SFX_JOIN; j++, t->run[k]++) {
                    to[2 * k][j] *= (float)t->run[k] * (1.0f / SC_SFX_JOIN);
                    to[2 * k + 1][j] *= (float)t->run[k] * (1.0f / SC_SFX_JOIN);
                }
            } else if (t->since[k] == t->total) t->since[k] += c; /* nothing there yet */
            else { /* a hole */
                if (t->run[k]) sc_sfx_break(t, k);
                for (uint32_t j = 0; j < c; j++) to[2 * k][j] = to[2 * k + 1][j] = 0.0f;
            }
        }
        t->total += c;
        if (at != SC_SFX_NOWHERE) at += c;
        n -= c;
    }
    t->next = at;
}

/* ---- the echo ---- */
static inline void sc_sfx_start(struct sc_sfx_part *p, uint32_t beat, float gain, int64_t begin)
{
    if (beat < SC_SFX_MIN_BEAT / 2 || beat > SC_SFX_MAX_BEAT) return;
    p->beat = beat;
    p->cut = p->splice = 0;
    p->there = p->cutting = 0;
    p->begin = begin;
    p->next = 0;
    p->gain = gain > 0.0f && gain <= 4.0f ? gain : 1.0f;
    p->edge[0] = p->edge[1] = p->out[0] = p->out[1] = p->lp[0] = p->lp[1] = 0.0f;
}

static inline void sc_sfx_drop(struct sc_sfx_part *p) { p->beat = 0; } /* at once: the audio it belonged to is gone */

static inline void sc_sfx_cut(struct sc_sfx_part *p) /* within SC_SFX_FADE frames */
{
    if (p->beat && !p->cutting) {
        p->cutting = 1;
        p->cut = SC_SFX_FADE;
    }
}

static inline float sc_sfx_ok(float v)
{
    union { float f; uint32_t bits; } u = {v};
    return (u.bits & UINT32_C(0x7f800000)) == UINT32_C(0x7f800000) || v > 8.0f || v < -8.0f ? 0.0f : v;
}

/* Adds the echo of part k to l and r, for the n heard frames from `now` on. */
static inline void sc_sfx_add(struct sc_sfx_part *p, const struct sc_sfx_tape *t, unsigned k, int64_t now, float *l, float *r, uint32_t n)
{
    static const float dark[SC_SFX_PASSES] = {1.0f, 0.72f, 0.58f, 0.49f, 0.42f, 0.37f, 0.33f, 0.30f, 0.27f, 0.25f, 0.23f, 0.21f}; /* one-pole low-pass */
    const float step = 1.0f / SC_SFX_FADE, *ring_l = t->side[2 * k], *ring_r = t->side[2 * k + 1];
    if (!p->beat) return;
    if (t->since[k] >= p->begin) { /* none of it is on the tape */
        p->beat = 0;
        return;
    }
    const uint32_t beat = p->beat, tape = (uint32_t)(p->begin - beat);
    const int64_t age = now - p->begin, last = (int64_t)beat * SC_SFX_PASSES, missing = t->since[k] - (p->begin - (int64_t)beat);
    const uint32_t quiet = missing > 0 ? (uint32_t)missing : 0; /* the first frames of the beat, when nobody heard them */
    if (age != p->next && p->there) { /* the deck jumped */
        p->splice = SC_SFX_FADE;
        p->edge[0] = p->out[0];
        p->edge[1] = p->out[1];
    }
    p->next = age + n;
    for (uint32_t i = 0; i < n;) {
        const int64_t from = age + i;
        if (from >= last) {
            p->beat = 0;
            return;
        }
        uint32_t span = n - i, at = 0, pass = 0;
        int there = from >= 0;
        if (there) {
            pass = (uint32_t)(from / beat);
            at = (uint32_t)(from % beat);
            if (span > beat - at) span = beat - at;
            if (at < quiet) {
                there = 0;
                if (span > quiet - at) span = quiet - at;
            }
        } else if (span > -from) span = (uint32_t)-from;
        if (there != p->there) {
            p->there = there;
            p->splice = SC_SFX_FADE;
            p->edge[0] = p->out[0];
            p->edge[1] = p->out[1];
        }
        float level = SC_SFX_FIRST * p->gain;
        for (uint32_t j = 0; j < pass; j++) level *= SC_SFX_FEEDBACK;
        const float before = level * (1.0f / SC_SFX_FEEDBACK), c = dark[pass];
        for (uint32_t j = 0; j < span; j++) {
            float x = 0.0f, y = 0.0f;
            if (there) {
                const uint32_t q = at + j, m = (tape + q) & (SC_SFX_RING - 1);
                x = level * sc_sfx_ok(ring_l[m]);
                y = level * sc_sfx_ok(ring_r[m]);
                if (pass && q < SC_SFX_FADE) { /* a repeat grows out of the one before */
                    const uint32_t on = (m + beat) & (SC_SFX_RING - 1);
                    const float w = (float)(q + 1) * step;
                    x = x * w + before * (1.0f - w) * sc_sfx_ok(ring_l[on]);
                    y = y * w + before * (1.0f - w) * sc_sfx_ok(ring_r[on]);
                }
                p->lp[0] += c * (x - p->lp[0]);
                p->lp[1] += c * (y - p->lp[1]);
                x = p->lp[0];
                y = p->lp[1];
            }
            if (p->splice) {
                const float w = (float)--p->splice * step;
                x += (p->edge[0] - x) * w;
                y += (p->edge[1] - y) * w;
            }
            p->out[0] = x;
            p->out[1] = y;
            const int64_t rest = last - from - j - 1;
            if (rest < (int64_t)SC_SFX_FADE) { /* the last repeat closes by itself */
                x *= (float)rest * step;
                y *= (float)rest * step;
            }
            if (p->cutting) {
                if (p->cut) p->cut--;
                x *= (float)p->cut * step;
                y *= (float)p->cut * step;
            }
            l[i + j] += x;
            r[i + j] += y;
        }
        i += span;
        if (p->cutting && !p->cut) {
            p->beat = 0;
            return;
        }
    }
}

#endif
