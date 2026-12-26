/* When the clean track sound (song_reader.h and keylock_curve.h, #464) has to do with less. No unit was there to try it on, so it looks after itself.
 *
 * Once per block, on the audio thread, with what the whole callback took: everything Engine and the hook compute for that block. The steps:
 * 0 the full filter, 1 the short one (32 taps), 2 Engine's own curve. Down when
 *  - the sound card reported a gap while a deck was read this way, or
 *  - SONG_GUARD_FULL / SONG_GUARD_HEAVY = 4 blocks close together took more than SONG_GUARD_PERCENT of the time they last: before they are late, not
 *    after (#506). Not much earlier: with four decks, their Stems and effects Engine itself takes about four fifths of a block on the oldest units
 *    (24 % on the bench, which is 3.2 times faster), and a lower limit would take the clean sound away from a unit that is well. A single late block
 *    says nothing: a load or a new page costs one now and then.
 * A deck without key lock is read in every block. One with key lock works for 10 to 25 ms at a time, in every fourth block or so: the blocks between two of
 * those are not counted, but what was seen before them is not forgotten, and a gap in one of them counts with the next.
 * After a step it waits SONG_GUARD_HOLD blocks (a third of a second), to see what that one brought.
 *
 * Up again only with a load, so that it does not go to and fro within a song, and not before it has stayed down for a good while: 30 seconds, 2 minutes
 * when it had to go down again soon after that, then 10 minutes each time. A PRIME 4 with two turntables went down and up again eight times in 24 seconds
 * (#506), because every load brought it back at once: a load says that the song is another one, not that the unit has less to do. A load during the wait
 * is not lost, it counts when the wait is over. The waits begin anew when the full filter was well for two minutes, and when no deck was read this way for
 * ten seconds the guard starts from the beginning. The reader fades every step (SR_FADE). */
#ifndef ENGINEX_SONG_GUARD_H
#define ENGINEX_SONG_GUARD_H

#include <stdint.h>

enum { SONG_GUARD_HEAVY = 4, SONG_GUARD_FULL = 16, SONG_GUARD_HOLD = 64, SONG_GUARD_LAST = 2, SONG_GUARD_NEAR = 16, SONG_GUARD_PERCENT = 85 };
enum { SONG_GUARD_WELL_S = 120, SONG_GUARD_IDLE_S = 10, SONG_GUARD_WAITS = 3 }; /* seconds of sound */
enum { SONG_GUARD_NO_REASON, SONG_GUARD_TIME, SONG_GUARD_GAP };

struct song_guard {
    unsigned step, heat, hold, loads, percent; /* percent: of its time that the block took which made the last step */
    int why;
    uint64_t gaps;
    unsigned near;       /* so many blocks more is the last one with the filter not long ago */
    int gapped;          /* a gap since then */
    unsigned tries;      /* how often it went down without having been well for long */
    int another;         /* a load since it went down */
    uint64_t wait, well, idle; /* ns of sound: until it may go up, at the full filter, without a deck that is read this way */
};

static inline void song_guard_up(struct song_guard *g)
{
    g->step = g->heat = g->hold = 0;
    g->another = 0;
    g->wait = g->well = 0;
    g->why = SONG_GUARD_NO_REASON;
}

/* used: a deck was read by the filter in this block. gaps, loads: counters. Returns the step for the next block. */
static inline unsigned song_guard_block(struct song_guard *g, int used, uint64_t took_ns, uint64_t block_ns, uint64_t gaps, unsigned loads)
{
    static const uint16_t waits[SONG_GUARD_WAITS] = {30, 120, 600};
    const uint64_t second = 1000000000u;
    const int gap = gaps != g->gaps;
    g->gaps = gaps;
    g->wait -= g->wait < block_ns ? g->wait : block_ns;
    if (loads != g->loads) { /* what was late until here was the load */
        g->loads = loads;
        g->heat = g->near = 0;
        g->gapped = 0;
        g->another = g->step != 0;
    }
    if (g->another && !g->wait) song_guard_up(g);
    g->idle = used ? 0 : g->idle < SONG_GUARD_IDLE_S * second ? g->idle + block_ns : g->idle;
    if (g->idle >= SONG_GUARD_IDLE_S * second) {
        song_guard_up(g);
        g->tries = 0;
    } else if (!g->step && g->tries && (g->well += block_ns) >= SONG_GUARD_WELL_S * second) g->tries = 0;
    if (used && block_ns) g->near = SONG_GUARD_NEAR;
    else if (g->near) g->near--;
    g->gapped = g->near ? g->gapped | gap : 0;
    if (!g->near) g->heat = 0;
    if (!used || !block_ns) return g->step;
    const int had = g->gapped;
    g->gapped = 0;
    if (took_ns > block_ns / 100 * SONG_GUARD_PERCENT) g->heat += SONG_GUARD_HEAVY;
    else if (g->heat) g->heat--;
    if (g->hold) {
        g->hold--;
        g->heat = 0;
        return g->step;
    }
    if ((had || g->heat >= SONG_GUARD_FULL) && g->step < SONG_GUARD_LAST) {
        const uint64_t percent = took_ns / (block_ns / 100 + 1);
        if (!g->step) {
            if (g->tries < SONG_GUARD_WAITS) g->tries++;
            g->another = 0;
        }
        g->wait = waits[g->tries - 1] * second;
        g->step++;
        g->heat = 0;
        g->hold = SONG_GUARD_HOLD;
        g->why = had ? SONG_GUARD_GAP : SONG_GUARD_TIME;
        g->percent = percent > 9999 ? 9999 : (unsigned)percent;
    }
    return g->step;
}

#endif
