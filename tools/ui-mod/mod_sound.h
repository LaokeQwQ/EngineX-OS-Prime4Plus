/* The sound of a Mod in the headphones, and nowhere else (#534).
 *
 * A Mod that the DJ has allowed writes 48 kHz stereo, signed 16 bit, into a named pipe. One thread of the hook (never the audio thread) reads the pipes,
 * brings the sound to the rate the unit plays at, and keeps 25 to 55 ms of it in a ring per Mod. The audio thread adds what is in the rings to the
 * headphone pair, as the last thing that happens to that pair before the sound card.
 *
 *  - The pipe is a sound card for the Mod: who writes faster than it plays waits, or is told that there is no room (O_NONBLOCK). Nothing is skipped and
 *    nothing piles up: pipe, filter and ring hold 82 ms at the most.
 *  - Two clocks: a Mod that is paced by the pipe has none of its own. One that sends a live sound runs beside the unit's; the least that was in the ring
 *    in the last second says by how much, and the sound is played up to 0.1 % faster or slower (1.7 cents), so it neither runs dry nor over.
 *  - What does not come in time is silence, after a fade of 5 ms. Nothing is played twice, nobody waits.
 *  - Loudness: never above the DJ's own cue at full level. A full sample of the Mod is a full sample of a song in the cue, the headphone knob and the
 *    Headphone Gain act on both, noise and square waves are held at the loudness of a loud song, and a limiter holds the pair while a Mod sounds.
 *
 * This file is what both threads share and the audio thread's half: ms_mix. No allocation, no lock, no wait, no I/O, no library call, at most
 * MS_MODS * frames samples of work. While no Mod sounds it does not touch the pair, so every bit of it stays as it is. The reader is in
 * mod_sound_reader.h. Nothing in either needs libm.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later WITH EngineX-exception (see LICENSE-EXCEPTION)
 */
#ifndef ENGINEX_MOD_SOUND_H
#define ENGINEX_MOD_SOUND_H

#include <stdint.h>
#include <string.h>

#include "master_limiter.h"

enum {
    MS_MODS = 4,          /* Mods that may play at the same time; the service allows no more (maxSoundMods in pkg/mods/sound.go) */
    MS_RATE = 48000,      /* what they write */
    MS_RING = 8192,       /* frames, a power of two: more than MS_FULL at 96 kHz */
    MS_START = 40,        /* ms in the ring when a Mod begins to sound */
    MS_LOW = 25,          /* ms, the least that is kept of one with its own clock: a program that comes 14 ms late is not heard */
    MS_FULL = 55,         /* ms, more is not taken */
    MS_PIPE = 4096,       /* bytes in the pipe: 21 ms */
    MS_CHUNK = 256,       /* frames taken from the pipe at a time: 5 ms */
    MS_TAPS = 32,
    MS_PHASES = 128,
    MS_FADE = 240,        /* frames */
    MS_BLOCK = 256,       /* frames mixed at a time */
    MS_ID = 64,
    MS_LOOK_MS = 200,     /* how often the list of Mods is read again */
    MS_LEVELS = 10
};
#define MS_DRIFT 0.001    /* the most a live sound is played faster or slower */
#define MS_LOUD 0.16f     /* mean square of the loudest song: -8 dB below full scale */

/* The level of a Mod, 1 to 10 in the Web Console: 3 dB a step, 10 is as loud as a song in the cue. */
static const float ms_levels[MS_LEVELS + 1] = {0.0f, 0.0446684f, 0.0630957f, 0.0891251f, 0.1258925f, 0.1778279f, 0.2511886f, 0.3548134f, 0.5011872f, 0.7079458f, 1.0f};

struct ms_mod {
    /* Between the two threads. order: odd = play, even = stop; the reader adds one. done: the last order the audio thread has carried out; for a stop
     * that is after the fade, with the ring empty. The reader changes the rest only while order is even and done says the same. */
    uint32_t order, done;
    uint32_t level;       /* float */
    uint32_t head, tail;  /* frames ever written and played */
    uint32_t playing;     /* the audio thread: 1 between two fades */
    uint32_t starved;     /* times it ran dry */
    /* audio thread */
    float fade, gain;
    /* reader */
    char id[MS_ID + 1];   /* "": free */
    int listed;           /* the DJ allows it now */
    int fd;               /* -1: no pipe yet */
    uint64_t dev, ino;    /* which pipe that is */
    unsigned rate;        /* what the ring is filled for */
    unsigned part;        /* bytes of a frame that is not complete */
    unsigned have;        /* frames in `in` */
    double at;            /* the first frame of the filter's window for the next frame that goes out */
    double drift;
    float low, least;     /* ms in the ring at the least: in the last second, and in this one so far */
    uint64_t second;      /* ns: when this one began */
    uint64_t heard, late, fed; /* ns: sound came, the Mod was waited for, ms_feed ran */
    int empty;            /* ms_feed left the pipe empty */
    int nobody;           /* no program has the pipe open */
    uint8_t raw[MS_CHUNK * 4];
    float in[2][MS_CHUNK + 2 * MS_TAPS];
    float ring[2][MS_RING];
};

struct ms_sound {
    unsigned rate;        /* the audio thread: what the unit plays at; 0 not known yet */
    uint32_t quiet;       /* the audio thread: nothing sounds and the limiter has let go */
    struct sc_lim lim;
    float cue;            /* the knob in the last block */
    float loud, duck;     /* mean square of the Mods' sound, and the gain that keeps it at MS_LOUD */
    float bus[2][MS_BLOCK];
    unsigned table_rate;
    float table[MS_PHASES + 1][MS_TAPS];
    struct ms_mod mod[MS_MODS];
};

#define MS_GET(field) __atomic_load_n(&(field), __ATOMIC_ACQUIRE)
#define MS_SET(field, value) __atomic_store_n(&(field), (value), __ATOMIC_RELEASE)

static inline void ms_init(struct ms_sound *s) {
    memset(s, 0, sizeof *s);
    s->duck = 1.0f;
    s->quiet = 1;
    for (int i = 0; i < MS_MODS; i++) s->mod[i].fd = -1;
}

/* n frames (at most MS_BLOCK) of one Mod for the bus: added to what is there, or, with `first`, written over whatever was left there. rest: it is not to be
 * heard now, but time goes on. Returns 0 when the bus was not touched. */
static inline int ms_take(struct ms_mod *m, float bus[2][MS_BLOCK], uint32_t n, unsigned rate, int rest, int first) {
    const uint32_t order = MS_GET(m->order), avail = MS_GET(m->head) - m->tail;
    const int want = order & 1;
    int playing = (int)m->playing, sounds = 0;
    uint32_t used = 0;
    if (!playing && want && avail >= rate / 1000u * MS_START) {
        playing = 1;
        m->fade = 0.0f;
    }
    if (playing) {
        const int last = !want || avail < n + MS_FADE; /* what is there is the end of it, for now */
        const uint32_t take = avail < n ? avail : n, fall = last ? (take < MS_FADE ? take : MS_FADE) : 0u, down = take - fall;
        const uint32_t bits = __atomic_load_n(&m->level, __ATOMIC_RELAXED);
        float level;
        memcpy(&level, &bits, sizeof level);
        const float up = (rest ? -1.0f : 1.0f) / (float)MS_FADE, turn = take ? (level - m->gain) / (float)take : 0.0f;
        float fade = m->fade, gain = m->gain, drop = 0.0f;
        sounds = !rest || fade > 0.0f;
        for (uint32_t i = 0; sounds && i < take; i++) {
            const uint32_t k = (m->tail + i) & (MS_RING - 1u);
            if (i >= down) {
                if (i == down) drop = fade / (float)fall;
                fade -= drop;
            } else {
                fade += up;
            }
            if (fade > 1.0f) fade = 1.0f;
            if (fade < 0.0f) fade = 0.0f;
            gain += turn;
            const float l = m->ring[0][k] * fade * gain, r = m->ring[1][k] * fade * gain;
            bus[0][i] = first ? l : bus[0][i] + l;
            bus[1][i] = first ? r : bus[1][i] + r;
        }
        for (uint32_t i = take; sounds && first && i < n; i++) bus[0][i] = bus[1][i] = 0.0f;
        if (take) m->gain = level;
        m->fade = fade;
        used = last ? avail : take; /* after a fade the few frames behind it are not worth a new beginning */
        if (last) {
            playing = 0;
            if (want) __atomic_store_n(&m->starved, m->starved + 1u, __ATOMIC_RELAXED);
        }
    } else if (!want) {
        used = avail;
    }
    MS_SET(m->tail, m->tail + used);
    __atomic_store_n(&m->playing, (uint32_t)playing, __ATOMIC_RELAXED);
    if (want || !playing) MS_SET(m->done, order);
    return sounds;
}

/* The gain that takes a mean square down to MS_LOUD: the root by Newton, from the last one. */
static inline float ms_duck(float loud, float was) {
    if (!(loud > MS_LOUD)) return 1.0f;
    const float x = MS_LOUD / loud;
    float g = was > 0.05f ? was : 0.05f;
    for (int i = 0; i < 4; i++) g = 0.5f * (g + x / g);
    return g < 1.0f ? g : 1.0f;
}

/* The Mods into the headphone pair l, r, after everything else. cue: what the knob and the Headphone Gain do to the DJ's own cue in this block, times the
 * level a full song has there. */
static inline void ms_mix(struct ms_sound *s, float *l, float *r, uint32_t frames, unsigned rate, float cue, int rest) {
    __atomic_store_n(&s->rate, rate, __ATOMIC_RELAXED);
    if (!rate || !frames) return;
    if (!(cue >= 0.0f)) cue = 0.0f; /* and not a number */
    if (cue > 4.0f) cue = 4.0f;
    const float glide = (cue - s->cue) / (float)frames;
    float knob = s->cue;
    int all = 0;
    while (frames) {
        const uint32_t n = frames < MS_BLOCK ? frames : MS_BLOCK;
        int any = 0;
        for (int i = 0; i < MS_MODS; i++) any |= ms_take(&s->mod[i], s->bus, n, rate, rest, !any);
        if (any) {
            float sum[2] = {0.0f, 0.0f};
            for (uint32_t i = 0; i < n; i++) {
                sum[0] += s->bus[0][i] * s->bus[0][i];
                sum[1] += s->bus[1][i] * s->bus[1][i];
            }
            const float now = (sum[0] > sum[1] ? sum[0] : sum[1]) / (float)n;
            float k = (float)n / ((float)rate * (now > s->loud ? 0.03f : 0.4f));
            if (k > 1.0f) k = 1.0f;
            s->loud += (now - s->loud) * k;
            const float duck = ms_duck(s->loud, s->duck), turn = (duck - s->duck) / (float)n;
            float d = s->duck;
            for (uint32_t i = 0; i < n; i++) {
                d += turn;
                knob += glide;
                l[i] += s->bus[0][i] * d * knob;
                r[i] += s->bus[1][i] * d * knob;
            }
            s->duck = duck;
        } else {
            knob += glide * (float)n;
            s->loud = 0.0f;
            s->duck = 1.0f;
        }
        if (any || s->lim.env > 0.0f) {
            sc_lim_set_rate(&s->lim, rate);
            sc_lim_planar(&s->lim, l, r, n);
        }
        all |= any;
        l += n;
        r += n;
        frames -= n;
    }
    s->cue = cue;
    MS_SET(s->quiet, (uint32_t)(!all && !(s->lim.env > 0.0f)));
}

#endif
