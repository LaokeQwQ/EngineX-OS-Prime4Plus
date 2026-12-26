/* A synced deck lands on the beat after the master jumps (feature sync-phase).
 *
 * Engine 5.4.0 keeps one beat clock for all synced decks; every deck in Sync is held on that clock, not on the master itself. The clock is
 * laid on the master's place when a deck asks for a phase reset: SYNC, MASTER, a jump of the master (hot cue, beat jump, the ends of a
 * loop). A place is only right for the block of sound it was taken in, and Engine uses it one block later in three cases:
 *  - a jump: the deck names its place before it plays that block; the clock takes it at the start of the next one, in place of its own step;
 *  - two resets in one block (SYNC and MASTER close together, two decks): the second waits, and is taken after the next block's step;
 *  - a new leader: another thread reads its place, some 30 ms after SYNC or MASTER, and leaves it with the clock as a reset that waits. Whether
 *    that is late is chance: about one SYNC in fifteen.
 * Every synced deck then plays one block late from there on: 9.4 ms on the players (450 frames at 48 kHz), 11.6 ms on the Mixstreams (512 at
 * 44.1 kHz). The official software has it too.
 *
 * So the clock gets the place the asking deck has at the moment the clock takes it.
 *
 * And between two resets nobody looks whether it still stands on the master: after its tempo has been moved it is up to a few samples beside it,
 * and two decks with the same song have holes in the treble until the next reset. So when tempo and distance have stood for a quarter of a second, a
 * rest of less than a millisecond is taken out with a reset of our own; the synced decks glide there as after any other. A larger one is a wish: the
 * master's platter was touched. A master that is paused, scratched or bent does not stand.
 *
 * Runs on Engine's audio thread: no allocation, no lock, no wait, no I/O, no libm. Only sp_told() also runs on the other thread, which writes
 * nothing but `waits`; Engine itself guards the clock's two fields no better, and sp_now() lets no wrong deck through. */
#ifndef ENGINEX_SYNC_PHASE_H
#define ENGINEX_SYNC_PHASE_H

#include <stdint.h>
#include <string.h>

/* Offsets into Engine's objects. */
struct sp_layout {
    uint16_t clock_record, clock_rate, clock_frames, record_tempo, record_beats; /* the clock: its place record (with the tempo and the place), sample rate, frames of a block */
    uint16_t clock_waits, clock_place;                             /* a reset waits (one byte), and its place */
    uint16_t deck_source, source_place;                            /* TrackDeck -> its sync source, and the place in that which the clock is told */
    uint16_t deck_stack, stack_sync, sync_mirror, sync_leads;      /* TrackDeck -> its PositionModifierStack; the SyncModifier in that, its word that is 1 when the bar counts mirrored, its byte that says this deck is the master */
    uint16_t stack_beats, stack_slip, slip_on, slip_beats;         /* the deck's place in beats; while it slips, the place it would have */
    uint16_t stack_rate, stack_tempo, double_stack, double_place;  /* samples a second, and the deck's tempo; a modifier's stack, and the place in the event of an Instant Double */
};

static const struct sp_layout sp_at =
#if defined(__aarch64__)
    {.clock_record = 48, .clock_rate = 96, .clock_frames = 120, .record_tempo = 24, .record_beats = 32, .clock_waits = 104, .clock_place = 112,
     .deck_source = 48, .source_place = 192, .deck_stack = 200, .stack_sync = 616, .sync_mirror = 224, .sync_leads = 144,
     .stack_beats = 80, .stack_slip = 448, .slip_on = 152, .slip_beats = 136, .stack_rate = 96, .stack_tempo = 392, .double_stack = 48, .double_place = 16};
#else
    {.clock_record = 28, .clock_rate = 56, .clock_frames = 80, .record_tempo = 24, .record_beats = 32, .clock_waits = 64, .clock_place = 72,
     .deck_source = 32, .source_place = 104, .deck_stack = 120, .stack_sync = 416, .sync_mirror = 144, .sync_leads = 80,
     .stack_beats = 40, .stack_slip = 288, .slip_on = 120, .slip_beats = 104, .stack_rate = 56, .stack_tempo = 232, .double_stack = 24, .double_place = 8};
#endif

static inline double sp_f64(const char *p, unsigned at) { double v; memcpy(&v, p + at, sizeof v); return v; }
static inline const char *sp_ptr(const char *p, unsigned at) { const char *v; memcpy(&v, p + at, sizeof v); return v; }

/* How many beats one block is; 0 when the clock's numbers make no sense. */
static inline double sp_block(const struct sp_layout *at, const char *clock) {
    const char *record = sp_ptr(clock, at->clock_record);
    if (!record) return 0;
    const double tempo = sp_f64(record, at->record_tempo), rate = sp_f64(clock, at->clock_rate), frames = sp_f64(clock, at->clock_frames);
    if (!(tempo > 1 && tempo < 2000 && rate > 1000 && rate < 1e6 && frames > 0 && frames < 65536)) return 0;
    return tempo * frames / (rate * 60);
}

/* A deck's place in beats as Engine's sync reads it (TrackDeck's own request for a lead phase reset does it in these steps). */
static inline double sp_place(const struct sp_layout *at, const char *stack) {
    const char *slip = sp_ptr(stack, at->stack_slip);
    int32_t mirror;
    double beats = slip && slip[at->slip_on] ? sp_f64(slip, at->slip_beats) : sp_f64(stack, at->stack_beats);
    memcpy(&mirror, stack + at->stack_sync + at->sync_mirror, sizeof mirror);
    if (mirror == 1 && beats > -1e8 && beats < 1e8) {
        const double in_bar = beats - 4.0 * (int32_t)(beats / 4);
        beats = beats - in_bar + 4 - in_bar;
    }
    return beats;
}

/* The place of `deck` now, for the one it named when it asked. Since then it has gone on by one block or by none; anything else is one more
 * jump, and the named place stays. */
static inline double sp_now(const struct sp_layout *at, const char *deck, const char *clock, double named) {
    const char *stack = deck ? sp_ptr(deck, at->deck_stack) : NULL;
    const double block = sp_block(at, clock);
    if (!stack || !(block > 0)) return named;
    const double now = sp_place(at, stack), on = now - named;
    return on > -1.5 * block && on < 1.5 * block ? now : named;
}

/* An Instant Double sends a deck to the place where another one stands, in beats. That one has given the sample of this place and goes on with the next, but a deck
 * that has jumped begins with the sample of the place itself: it is one sample behind from then on. SYNC takes that out; without SYNC it stays, and the highest notes of the two
 * together are up to 4 dB too quiet. The way to go, in beats, with that sample. It never leads out of a loop: Engine waits with a double until the place is more than
 * a block of sound away from both ends. */
static inline double sp_double(const struct sp_layout *at, const char *stack, const char *event) {
    const double tempo = sp_f64(stack, at->stack_tempo), rate = sp_f64(stack, at->stack_rate);
    const double sample = tempo > 1 && tempo < 2000 && rate > 1000 && rate < 1e6 ? tempo / (rate * 60) : 0;
    return sp_f64(event, at->double_place) - sp_f64(stack, at->stack_beats) + sample;
}

enum {
    SP_DECKS = 8,  /* more than any unit has */
    SP_STOOD = 24, /* blocks for which the master has to stand on one distance from the clock before the clock is laid on it again */
};

/* Decks live as long as Engine; what hangs on them (sync source, position stack) is looked up each time. */
struct sync_phase {
    const char *asked[SP_DECKS]; /* the decks that have ever asked for a reset */
    const char *waits;           /* the deck behind the reset the clock was told last */
    double tempo, rest;          /* the clock's tempo in the last block, and how far the master was from it; */
    int stood;                   /* for how many blocks both have been that */
};

/* A deck asks for a phase reset. */
static inline void sp_ask(struct sync_phase *s, const char *deck) {
    unsigned i = 0;
    while (i < SP_DECKS - 1 && s->asked[i] && s->asked[i] != deck) i++;
    __atomic_store_n(&s->asked[i], deck, __ATOMIC_RELEASE);
}

/* The clock is told a reset (it may take it in this block, or in the next one): the place it is told instead. A deck's own request comes with
 * its source's address; the other thread's with a copy of its own, and then it is the deck that stands at that place. */
static inline double sp_told(const struct sp_layout *at, struct sync_phase *s, const char *clock, const void *place) {
    const double block = sp_block(at, clock);
    const char *from = NULL;
    double named, nearest = 1.5 * block;
    memcpy(&named, place, sizeof named);
    for (unsigned i = 0; i < SP_DECKS; i++) {
        const char *deck = __atomic_load_n(&s->asked[i], __ATOMIC_ACQUIRE);
        if (!deck) break;
        const char *source = sp_ptr(deck, at->deck_source), *stack = sp_ptr(deck, at->deck_stack);
        if (source && source + at->source_place == place) { from = deck; break; }
        if (!stack) continue;
        const double off = sp_place(at, stack) - named, far = off < 0 ? -off : off;
        if (far < nearest) nearest = far, from = deck;
    }
    __atomic_store_n(&s->waits, from, __ATOMIC_RELEASE);
    return sp_now(at, from, clock, named);
}

/* No reset waits: does the clock still stand on the master? */
static inline void sp_lay(const struct sp_layout *at, struct sync_phase *s, char *clock) {
    const char *record = sp_ptr(clock, at->clock_record), *lead = NULL;
    const double block = sp_block(at, clock);
    if (!(block > 0)) return;
    for (unsigned i = 0; i < SP_DECKS && !lead; i++) {
        const char *deck = __atomic_load_n(&s->asked[i], __ATOMIC_ACQUIRE), *stack = deck ? sp_ptr(deck, at->deck_stack) : NULL;
        if (!deck) return;
        if (stack && stack[at->stack_sync + at->sync_leads]) lead = stack;
    }
    if (!lead) return;
    const double tempo = sp_f64(record, at->record_tempo), next = sp_f64(record, at->record_beats) + block, off = sp_place(at, lead) - next; /* where the clock's own step takes it */
    if (!(off > -1e6 && off < 1e6)) return;
    const double rest = off - (double)(int64_t)(off + (off < 0 ? -0.5 : 0.5)), moved = rest - s->rest, far = rest < 0 ? -rest : rest, place = next + rest;
    if (tempo != s->tempo || !(moved > -0.000001 && moved < 0.000001)) s->stood = 0;
    s->tempo = tempo;
    s->rest = rest;
    if (++s->stood < SP_STOOD || !(far > 0.000002 && far < 0.002)) return;
    memcpy(clock + at->clock_place, &place, sizeof place);
    clock[at->clock_waits] = 1;
    s->stood = 0;
}

/* A new block, before the clock's step: a reset still waiting is from the block before. */
static inline void sp_block_starts(const struct sp_layout *at, struct sync_phase *s, char *clock) {
    if (!clock[at->clock_waits]) {
        sp_lay(at, s, clock);
        return;
    }
    const double place = sp_now(at, __atomic_load_n(&s->waits, __ATOMIC_ACQUIRE), clock, sp_f64(clock, at->clock_place));
    memcpy(clock + at->clock_place, &place, sizeof place);
}

#endif
