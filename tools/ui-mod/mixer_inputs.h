/* PRIME 4 / PRIME 4+ (JC11 / JC11S): two turntables for DVS, one on CH3 and one on CH4 (#333, #506).
 *
 * The mixer hardware of these units works in one of several ways, chosen by a MIDI message that Engine sends (JC11*_Mixer_Device.qml).
 *  - "Software mixer", what Engine plays with: Engine's eight output channels are the finished master, booth, headphones and zone, and of the
 *    unit's inputs only CH4 comes back, on capture 5/6.
 *  - "External USB", what Engine chooses when the unit becomes a computer's controller: CH3 comes back on capture 1/2 and CH4 on 3/4, as they
 *    are, wherever the LINE / USB switches stand, and the unit's own mix on 5/6 (put back to where the first way has it before anyone looks: mi_place). Output 1/2 is the master and 3/4 the headphones, both 20 dB
 *    lower than before; booth and zone play the master.
 * Everything else is the same in both: channels on LINE, microphones, volumes, lights and buttons (seen in the hardware's own program).
 *
 * A second turntable needs CH3. So while a deck other than Deck 4 is set to DVS, the unit works the second way with Engine playing, and the functions
 * here put Engine's channels where the hardware expects them, and the hardware's where Engine does.
 *
 * The master must never come out at the raised level while the hardware is not in the second way. What it does is seen in its own sound: capture 3/4
 * is silence in the first way and an input, which is never quite silent, in the second. So the change is made in silence, the sound comes back
 * only when capture 3/4 says that the hardware has followed, and it goes at once when that stops, when nothing is captured any more, and when Engine opens
 * its output anew. Nor must the decks go silent for it: when Engine plays
 * and the hardware's own mix stays digital silence, it is set back.
 *
 * And the way back is 10 dB up: with MASTER turned up for the quieter way, that is a blow to the speakers in the middle of a set (#506). So however the
 * second way ends, the speakers return quietly and come up by 10 dB in six seconds of music, every second alike. A CUE playing alone returns from its own headphone level. A deck that starts after a
 * break comes up as well: until then nobody has heard how loud it is.
 *
 * mi_play, mi_hear, mi_place and mi_sort run on Engine's audio threads: no allocation, no locks, no waits, no I/O, no libm.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later WITH EngineX-exception (see LICENSE-EXCEPTION)
 */
#ifndef ENGINEX_MIXER_INPUTS_H
#define ENGINEX_MIXER_INPUTS_H

#include <stdint.h>

#include "master_limiter.h"

enum {
    MI_CH = 8,       /* interleaved 32-bit channels, both ways */
    MI_CHUNK = 256,  /* frames sorted at a time */
    MI_SURE = 3,     /* blocks in a row that decide what the hardware does (17 ms) */
    MI_WAIT_MS = 500, /* for the hardware to follow; it takes one block of 8 samples, the messages and the streams about 30 ms on an idle unit */
    MI_TRIES = 2,
    MI_BACKS = 3,    /* times it is told to go back, one after the other. It is still heard in the second way: the decks play on there, and then */
    MI_BACK_MS = 30000, /* it is told once in this time, until it is seen to go */
    MI_LOSSES = 3,   /* times a minute it may go back by itself before DVS leaves it alone */
    MI_UNPLAYED = 350, /* blocks (2 s) Engine may play without anything of it in the hardware's mix */
    MI_STRAY = 50      /* blocks (0.3 s, longer than a change takes) before what is heard unasked counts for the journal */
};

/* The hardware takes 20 dB off, and full scale is the end. A song at full level comes out of Engine 15 dB below it (fader up, gain in the middle), two in a mix 7 to
 * 10 dB. The master gets 10 dB back: one song fits, and a mix lacks a dB or two, three at the most. That much is turned down as a whole and stays there (sc_room), and
 * the limiter only takes the first peaks. The same for a channel's gain at 2 o'clock, for which Engine alone has the room.
 * Until r10 it was 14 dB. One song just fitted, every mix was turned down by 4 to 7 dB and came up again after it, and a DJ heard that (#506). Now the level is
 * from the first song on where the mixes put it anyway. Microphones and channels on LINE do not come this way; they are that much louder beside the decks. */
#define MI_MASTER 3.16228f /* 10 dB */
#define MI_LOW (MI_MASTER / 10.0f)
#define MI_RISE 0.19188f   /* 1/s: and the way back is 10 dB up in 6 s of music. Until r10 6 dB in 4 s, by as much of full scale every second: 1.9 dB in the first */
#define MI_GAIN 5.0f /* the headphones: 14 dB. And the recording, below */
enum { MI_RISING_MASTER = 1, MI_RISING_CUE = 2 };

/* The headphones get 14 dB back, for a CUE is one song. They are 6 dB quieter than without DVS, whatever their knob says, and the hardware's own Headphone Gain
 * (Settings, -10 to +10 dB) ends at +10. Up to +4 the DJ turns it up by those 6 dB and has them back, clean, for the hardware does it behind this way. Above that there
 * is nothing left to turn up, and in a loud room the headphones were too quiet (#506): each of the last six steps gives one dB more from here, so at +10 a deck's CUE
 * gets the whole 20 dB again, as loud as ever and never louder. A song at full level is then up to 5 dB more than fits in, as it is at that end of the ordinary way,
 * where the hardware cuts it off. Here a third of the step is the limiter's, 2 dB at the most (more is heard as dirt on a kick), and the rest is turned down as a
 * whole. The master has no part in this. */
enum { MI_PHONES_FROM = 4, MI_PHONES_MORE = 6 };
static const float mi_more[MI_PHONES_MORE + 1] = {1.0f, 1.12202f, 1.25893f, 1.41254f, 1.58489f, 1.77828f, 1.99526f}; /* dB */
static const float mi_bends[MI_PHONES_MORE + 1] = {1.0f, 1.03912f, 1.07978f, 1.12202f, 1.16591f, 1.21153f, 1.25893f}; /* a third as many */
#define MI_PHONES_HOLD 60.0f     /* s: a CUE that goes on and off is no mix. The headphones come back sooner, */
#define MI_PHONES_BACK 0.011513f /* 1/s: by 6 dB a minute */
static inline int mi_phones_more(int headphone_gain) {
    const int more = headphone_gain - MI_PHONES_FROM;
    return more < 0 ? 0 : more > MI_PHONES_MORE ? MI_PHONES_MORE : more;
}

enum mi_way { MI_UNSEEN, MI_AS_ENGINE, MI_AS_CARD, MI_AS_RESET }; /* what the captured sound says: mi_watch */

struct mi_journal { /* #506: only for the journal, and only its thread's */
    int seen;       /* enum mi_way: what mi_watch said last */
    int told;       /* the line about 3/4 is written */
    unsigned lines; /* mi_watch's, so far */
};

struct mixer_inputs {
    /* set off the audio threads */
    int armed;                 /* 0: nothing here runs */
    int want;                  /* what the output is to be sorted for: 1 = external USB */
    int sound;                 /* 0: fade out and stay silent */
    int anew;                  /* 1: Engine sets the hardware up */
    int phones;                /* so many dB more for the headphones (mi_phones_more) */
    int still;                 /* 1: count what capture 3/4 carry (mi_silent) */
    struct mi_journal journal;
    /* capture side */
    uint32_t second, first;    /* blocks in a row that show the second way, or the first */
    uint32_t unheard;          /* frames played since the last captured block: with none, nobody can say what the hardware does */
    uint32_t unplayed;         /* blocks since the hardware's mix was last heard, Engine playing */
    int seven;                 /* capture 7/8 carries something: the hardware mixes by itself, as it does after a reset */
    uint32_t still_frames;     /* counted while `still`, */
    uint32_t still_most;       /* and the largest sample 3/4 had in them */
    /* playback side */
    int now;                   /* what the output is sorted for */
    float level;               /* the fade, 0 to 1 */
    float rise;                /* Engine's way: the decks come back from the quieter way, MI_LOW (or what a loud mix was turned down to) to 1 */
    float cue_rise;            /* if CUE was heard alone at hand-back: its own gain; 0 follows the common gain */
    int rising;                /* MI_RISING_MASTER and MI_RISING_CUE, not yet back at full level */
    int lower;                 /* the second way has been heard since */
    uint32_t silent;           /* frames written since the fade ended */
    int loud;                  /* the last block had something to hear in it (above -48 dB) */
    struct sc_room room[2];    /* master, headphones */
    struct sc_lim lim[2];      /* of the same */
    float more;                /* the headphones' dB as a gain, on its way there; 0: not begun */
    float x[4][MI_CHUNK];
};

#define MI_GET(field) __atomic_load_n(&(field), __ATOMIC_ACQUIRE)
#define MI_SET(field, value) __atomic_store_n(&(field), (value), __ATOMIC_RELEASE)

/* 0 for silence: less than an eighth of a 16-bit step. An open input is 4 to 10 whole steps in the logs of real units. Those logs end at whole steps, so
 * they do not prove exact zeros where the hardware sends nothing. */
static inline uint32_t mi_heard(int32_t v) { return ((uint32_t)v + 8192u) >> 14; }

/* Before anything else touches a captured block. Returns 1 when it comes from a hardware in the second way. */
static inline int mi_hear(struct mixer_inputs *m, const int32_t *in, uint32_t frames) {
    uint32_t any = 0, mix = 0, seven = 0;
    if (MI_GET(m->still) && !MI_GET(m->want)) { /* to the last bit, and never once the other way is asked for */
        uint32_t most = m->still_most;
        for (uint32_t i = 0; i < frames; i++)
            for (unsigned c = 2; c < 4; c++) {
                const uint32_t v = (uint32_t)in[i * MI_CH + c], size = v >> 31 ? 0u - v : v;
                if (size > most) most = size;
            }
        MI_SET(m->still_most, most);
        MI_SET(m->still_frames, m->still_frames + frames);
    }
    for (uint32_t i = 0; i < frames; i++, in += MI_CH) {
        any |= mi_heard(in[2]) | mi_heard(in[3]);
        mix |= mi_heard(in[4]) | mi_heard(in[5]);
        seven |= mi_heard(in[6]) | mi_heard(in[7]);
    }
    mix |= seven;
    MI_SET(m->seven, seven != 0);
    const uint32_t second = any ? m->second + (m->second < UINT32_MAX) : 0u;
    const uint32_t first = any ? 0u : m->first + (m->first < UINT32_MAX);
    MI_SET(m->second, second);
    MI_SET(m->first, first);
    MI_SET(m->unheard, 0u);
    if (!any || mix) MI_SET(m->unplayed, 0u);
    else if (MI_GET(m->loud)) MI_SET(m->unplayed, m->unplayed + 1u);
    return any != 0;
}

static inline int32_t mi_round(float v) { /* -1..1 to 32 bits */
    v *= 2147483648.0f;
    if (!(v < 2147483520.0f)) return v > 0.0f ? 2147483520 : 0; /* the largest float below 2^31; not a number: silence */
    return v > -2147483648.0f ? (int32_t)v : INT32_MIN;
}

/* A block of the second way, before the decks read their records: the mix on 1/2 and CH4 on 5/6, as in the first way, and CH3 on 3/4, where nothing is
 * then. So a deck's input keeps its number whatever way the hardware works in, and a record that plays is not lost when that changes. */
static inline void mi_place(int32_t *in, uint32_t frames) {
    for (uint32_t i = 0; i < frames; i++, in += MI_CH) {
        const int32_t ch3[2] = {in[0], in[1]}, ch4[2] = {in[2], in[3]};
        in[0] = in[4]; in[1] = in[5];
        in[2] = ch3[0]; in[3] = ch3[1];
        in[4] = ch4[0]; in[5] = ch4[1];
        in[6] = in[7] = 0;
    }
}

/* And after they have, for Engine: only the unit's mix, which Engine records. */
static inline void mi_sort(int32_t *in, uint32_t frames) {
    const float back = 10.0f / MI_GAIN / 2147483648.0f; /* the decks as loud as in a mix until r10. Not the whole 10 dB: a loud channel on LINE would be cut off */
    for (uint32_t i = 0; i < frames; i++, in += MI_CH) {
        in[0] = mi_round((float)in[0] * back);
        in[1] = mi_round((float)in[1] * back);
        for (unsigned c = 2; c < MI_CH; c++) in[c] = 0;
    }
}

/* Master, Booth and Zone have the same return gain; the CUE uses lanes 4/5. */
static inline unsigned mi_playing_outputs(const int32_t *in, uint32_t frames, unsigned outputs) {
    unsigned heard = 0;
    for (uint32_t i = 0; i < frames * MI_CH && heard != outputs; i++)
        if (in[i] > 1 << 23 || in[i] < -(1 << 23))
            heard |= outputs & ((i & 6u) == 4u ? MI_RISING_CUE : MI_RISING_MASTER);
    return heard;
}

/* Engine's block for the hardware. `out` may not be `in`: Engine's own buffer stays as it is. */
static inline void mi_play(struct mixer_inputs *m, const int32_t *in, int32_t *out, uint32_t frames, unsigned rate) {
    if (!rate) rate = 44100u;
    const int want = MI_GET(m->want);
    const uint32_t before = MI_GET(m->unheard), unheard = before + frames < before ? UINT32_MAX : before + frames;
    MI_SET(m->unheard, unheard);
    const int lost = m->now && (MI_GET(m->first) || MI_GET(m->anew) || unheard > rate / 20u); /* the hardware is no longer (known to be) in the second way: too loud now */
    const int on = MI_GET(m->sound) && want == m->now && !lost;
    const float step = (on ? 1.0f : lost ? -10.0f : -1.0f) / (0.01f * (float)rate); /* 10 ms, 1 ms when it must be quick */
    const float to_master = MI_MASTER / 2147483648.0f, to_phones = MI_GAIN / 2147483648.0f;
    uint32_t silent = MI_GET(m->silent);
    int loud = 0, rising = m->rising;
    float rise = m->rise > 0.0f ? m->rise : MI_LOW, cue_rise = m->cue_rise;
    const unsigned both = MI_RISING_MASTER | MI_RISING_CUE;
    const unsigned returning = m->now && !want ? mi_playing_outputs(in, frames, both) : 0;
    const unsigned heard = rising && !m->now ? mi_playing_outputs(in, frames, rising & MI_RISING_CUE ? both : MI_RISING_MASTER) : 0;
    const float faster = heard ? 1.0f + MI_RISE / (float)rate : 1.0f;
    const float up = heard & MI_RISING_MASTER ? faster : 1.0f;
    const int phones = MI_GET(m->phones) & 7;
    const float more = mi_more[phones > MI_PHONES_MORE ? MI_PHONES_MORE : phones], glide = 10.0f / (float)rate; /* 6 dB in a tenth of a second */
    m->room[1].may = mi_bends[phones > MI_PHONES_MORE ? MI_PHONES_MORE : phones];
    m->room[1].hold = MI_PHONES_HOLD;
    m->room[1].back = MI_PHONES_BACK;
    if (!(m->more >= 1.0f) || !m->now) m->more = more;
    while (frames) {
        const uint32_t n = frames < MI_CHUNK ? frames : MI_CHUNK;
        if (m->now) {
            float loud_as = m->more;
            for (uint32_t i = 0; i < n; i++) {
                const int32_t *f = in + i * MI_CH;
                if (loud_as != more) loud_as = loud_as < more ? (loud_as + glide < more ? loud_as + glide : more) : loud_as - glide > more ? loud_as - glide : more;
                const float cue = to_phones * loud_as;
                m->x[0][i] = (float)f[0] * to_master; m->x[1][i] = (float)f[1] * to_master;
                m->x[2][i] = (float)f[4] * cue; m->x[3][i] = (float)f[5] * cue; /* headphones */
            }
            m->more = loud_as;
            for (unsigned k = 0; k < 2; k++) {
                sc_room_planar(&m->room[k], m->x[2 * k], m->x[2 * k + 1], n, rate);
                sc_lim_set_rate(&m->lim[k], rate);
                sc_lim_planar(&m->lim[k], m->x[2 * k], m->x[2 * k + 1], n);
            }
        }
        float level = m->level;
        for (uint32_t i = 0; i < n; i++) {
            const int32_t *f = in + i * MI_CH;
            int32_t *o = out + i * MI_CH;
            level += step;
            if (level > 1.0f) level = 1.0f;
            if (level < 0.0f) level = 0.0f;
            silent = level > 0.0f ? 0u : silent + (silent < UINT32_MAX);
            if (m->now) {
                for (unsigned c = 0; c < 4; c++) o[c] = mi_round(m->x[c][i] * level);
                for (unsigned c = 4; c < MI_CH; c++) o[c] = 0;
                loud |= o[0] > 1 << 23 || o[0] < -(1 << 23) || o[1] > 1 << 23 || o[1] < -(1 << 23);
            } else if (level == 1.0f && !rising) {
                for (unsigned c = 0; c < MI_CH; c++) o[c] = f[c];
            } else {
                if (rising & MI_RISING_MASTER) {
                    rise *= up;
                    if (rise >= 1.0f) rising &= ~MI_RISING_MASTER;
                }
                const float gain = (rising & MI_RISING_MASTER ? level * rise : level) / 2147483648.0f;
                for (unsigned c = 0; c < MI_CH; c++) o[c] = mi_round((float)f[c] * gain);
                if (cue_rise > 0.0f) {
                    if (rising & MI_RISING_CUE) {
                        cue_rise *= faster;
                        if (cue_rise >= 1.0f) { cue_rise = 1.0f; rising &= ~MI_RISING_CUE; }
                    }
                    const float cue = level * cue_rise / 2147483648.0f;
                    o[4] = mi_round((float)f[4] * cue);
                    o[5] = mi_round((float)f[5] * cue);
                }
            }
        }
        m->level = level;
        in += n * MI_CH;
        out += n * MI_CH;
        frames -= n;
    }
    if (m->now) {
        if (m->level > 0.0f) MI_SET(m->lower, 1);
    } else {
        m->rise = rise;
        m->cue_rise = rising ? cue_rise : 0.0f;
        MI_SET(m->rising, rising);
    }
    if (m->level <= 0.0f && m->now != want) { /* in silence only */
        const float master = MI_LOW * sc_room_gain(&m->room[0]), phones = MI_GAIN / 10.0f * sc_room_gain(&m->room[1]);
        m->lim[0].env = m->lim[1].env = 0.0f;
        m->room[0] = m->room[1] = (struct sc_room){0};
        if (m->lower && !want) {
            int back = MI_RISING_MASTER;
            if (!(returning & MI_RISING_MASTER)) {
                /* Nothing comes out of a speaker: CUE alone, or silence, and CUE may be all that is heard next. Start it where the hardware last played it, not
                 * 10 dB down. The speakers come up only when something is heard there. */
                const float cue = phones * m->more;
                m->cue_rise = cue < 1.0f ? cue : 1.0f;
                m->rise = master;
                if (cue < 1.0f) back |= MI_RISING_CUE;
            } else {
                m->cue_rise = 0.0f;
                m->rise = master < phones ? master : phones;
            }
            MI_SET(m->rising, back);
            MI_SET(m->lower, 0);
        }
        MI_SET(m->now, want);
    }
    MI_SET(m->silent, silent);
    MI_SET(m->loud, loud);
}

/* Engine opens its output (anew): silent in the second way until a captured block shows that the hardware is still in it. */
static inline void mi_opened(struct mixer_inputs *m) {
    m->level = 0.0f;
    MI_SET(m->second, 0u);
    MI_SET(m->first, 1u);
}

/* ---- when to change over: a few times a second, on a thread that may wait ---- */

enum mi_state {
    MI_FIRST,     /* as Engine left it */
    MI_QUIET,     /* fading out, to change over */
    MI_ASKED,     /* the hardware was told; not heard yet */
    MI_SECOND,    /* external USB, Engine playing */
    MI_QUIET2,    /* fading out, to go back */
    MI_ASKED2,    /* told to go back */
    MI_REFUSED    /* it did not follow; asked again when DVS is switched off and on, or Engine sets it up or opens its streams anew */
};
enum { MI_TELL_NONE, MI_TELL_SECOND, MI_TELL_FIRST };

struct mi_change {
    enum mi_state state;
    int tries, losses, unseen; /* unseen: refused because nothing was captured */
    int stays;            /* times in a row it was told to go back and did not */
    int left;             /* it went back by itself, and that is not written yet */
    unsigned odd;         /* lines the journal has had about that */
    uint64_t since, lost; /* ms */
    const char *why;      /* MI_REFUSED: what the hardware did */
};

/* wanted: a deck needs CH3. ready: Engine has set the hardware up and both sound streams are the known ones. Returns what to tell the hardware now. */
static inline int mi_step(struct mi_change *c, struct mixer_inputs *m, int wanted, int ready, unsigned rate, uint64_t now) {
    const int quiet = MI_GET(m->silent) >= rate / 16u; /* 62 ms: what was written before has been played */
    const int second = MI_GET(m->second) >= MI_SURE, first = MI_GET(m->first) >= MI_SURE;
    if (MI_GET(m->anew)) { /* silent until that is done, and a fresh start */
        MI_SET(m->sound, 0);
        MI_SET(m->anew, 0);
        c->tries = c->losses = 0;
        if (c->state == MI_REFUSED) {
            c->state = MI_FIRST;
        } else if (c->state != MI_FIRST) {
            c->since = now;
            c->state = MI_ASKED2;
            MI_SET(m->second, 0u);
        }
    }
    switch (c->state) {
    case MI_REFUSED:
        /* streams that are opened again are a new start as well, and so is a capture that goes on */
        if (!wanted || !ready || (c->unseen && MI_GET(m->unheard) <= rate / 20u)) c->state = MI_FIRST;
        return MI_TELL_NONE;
    case MI_FIRST:
        if (MI_GET(m->armed) && (MI_GET(m->want) || !MI_GET(m->sound))) { /* back from a change: the sound returns, sorted as Engine sent it */
            MI_SET(m->want, 0);
            MI_SET(m->sound, 1);
        }
        if (!wanted || !ready) {
            if (MI_GET(m->armed) && !MI_GET(m->now) && !MI_GET(m->rising) && now - c->since > 400u) MI_SET(m->armed, 0);
            return MI_TELL_NONE;
        }
        c->tries = c->unseen = 0;
        MI_SET(m->silent, 0u);
        MI_SET(m->second, 0u);
        MI_SET(m->first, 0u);
        MI_SET(m->unplayed, 0u);
        MI_SET(m->unheard, 0u);
        if (!MI_GET(m->armed)) m->level = 1.0f;
        MI_SET(m->sound, 0);
        MI_SET(m->want, 1);
        MI_SET(m->armed, 1);
        c->since = now;
        c->state = MI_QUIET;
        return MI_TELL_NONE;
    case MI_QUIET: /* for as long as the output stream takes to run */
        if (!quiet || !MI_GET(m->now)) return MI_TELL_NONE;
        c->since = now;
        c->state = MI_ASKED;
        return MI_TELL_SECOND;
    case MI_ASKED:
        if (second && MI_GET(m->now)) {
            MI_SET(m->sound, 1);
            c->stays = 0;
            c->state = MI_SECOND;
            return MI_TELL_NONE;
        }
        if (now - c->since < MI_WAIT_MS) return MI_TELL_NONE;
        c->since = now;
        if (wanted && ++c->tries < MI_TRIES) return MI_TELL_SECOND;
        c->why = "does not follow";
        c->state = MI_ASKED2; /* as before, and MI_REFUSED from there */
        MI_SET(m->second, 0u);
        return MI_TELL_FIRST;
    case MI_SECOND:
        c->tries = 0;
        if (first) { /* it went back by itself: Engine's sorting at once, and then again */
            if (now - c->lost > 60000u) c->losses = 0;
            c->lost = c->since = now;
            c->left = 1;
            if (++c->losses > MI_LOSSES) {
                c->tries = MI_TRIES;
                c->why = "goes back by itself";
            }
            c->state = c->losses > MI_LOSSES ? MI_ASKED2 : MI_FIRST;
            return c->losses > MI_LOSSES ? MI_TELL_FIRST : MI_TELL_NONE;
        }
        if (MI_GET(m->unplayed) > MI_UNPLAYED) { /* nobody hears the decks: back, and MI_REFUSED from there */
            c->tries = MI_TRIES;
            c->why = "does not play the decks";
        } else if (MI_GET(m->unheard) > rate) { /* Engine plays and captures nothing, so the decks would stay silent: back */
            c->tries = MI_TRIES;
            c->unseen = 1;
            c->why = "cannot be heard";
        } else if (wanted) {
            c->stays = 0;
            return MI_TELL_NONE;
        } else if (c->stays && now - c->since < MI_BACK_MS) {
            return MI_TELL_NONE;
        }
        MI_SET(m->silent, 0u);
        MI_SET(m->sound, 0);
        c->since = now;
        c->state = MI_QUIET2;
        return MI_TELL_NONE;
    case MI_QUIET2:
        if (!quiet && now - c->since < 400u) return MI_TELL_NONE; /* a stream that has stopped is silent as well */
        c->since = now;
        c->state = MI_ASKED2;
        MI_SET(m->second, 0u); /* only what is captured from now on counts; perhaps nothing is */
        return MI_TELL_FIRST;
    case MI_ASKED2:
        if (!first && now - c->since < MI_WAIT_MS) return MI_TELL_NONE;
        if (!first && second && MI_GET(m->want)) { /* a message can be lost. Sorted as Engine sent it, the decks would be 20 dB too quiet and in the wrong places. */
            c->since = now;
            MI_SET(m->second, 0u);
            if (++c->stays < MI_BACKS) return MI_TELL_FIRST;
            MI_SET(m->sound, 1);
            c->state = MI_SECOND;
            return MI_TELL_NONE;
        }
        c->stays = 0;
        MI_SET(m->want, 0);
        MI_SET(m->sound, 1);
        c->since = now;
        c->state = c->tries >= MI_TRIES ? MI_REFUSED : MI_FIRST;
        return MI_TELL_NONE;
    }
    return MI_TELL_NONE;
}

/* ---- the journal (#506): nothing below changes what is played or says anything to the hardware ---- */

/* How the hardware works while the hook does not have it changed: the way, once when it is another than the last time, else MI_UNSEEN. The first is how it
 * was found. */
static inline enum mi_way mi_watch(struct mi_journal *j, const struct mixer_inputs *m) {
    if (MI_GET(m->want)) { /* asked for: coming back from there is no news */
        if (j->seen) j->seen = MI_AS_ENGINE;
        return MI_UNSEEN;
    }
    const int way = MI_GET(m->second) >= MI_STRAY ? MI_AS_CARD : MI_GET(m->first) < MI_STRAY ? MI_UNSEEN : MI_GET(m->seven) ? MI_AS_RESET : MI_AS_ENGINE;
    if (way == MI_UNSEEN || way == j->seen) return MI_UNSEEN;
    j->seen = way;
    return (enum mi_way)way;
}

/* Are capture 3/4 silent in Engine's way on a real unit? The first minute of it, from the samples as they come. engines: Engine's word for its own way is the
 * last it said, some time ago, and the hook does not ask for the other. 1, once: still_frames and still_most are to be written. */
static inline int mi_silent(struct mi_journal *j, struct mixer_inputs *m, int engines, unsigned rate) {
    const uint32_t frames = MI_GET(m->still_frames);
    if (j->told) return 0;
    if (engines && frames < 60u * rate) {
        MI_SET(m->still, 1);
        return 0;
    }
    MI_SET(m->still, 0);
    if (frames < rate) return 0; /* less than a second says nothing: it goes on when the hardware is Engine's again */
    j->told = 1;
    return 1;
}

#endif
