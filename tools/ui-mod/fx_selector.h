/* Bounded, nonblocking selector routes. Control/event writers publish only
 * atomic words; an audio callback exclusively owns its DSP bank via one CAS.
 * An absent/ambiguous/stale binding always leaves the carrier untouched.
 *
 * Route state machine (docs/fx-selector.md has the full table). Every route
 * flag changes only in this header; engine_ui_hook.c supplies the native
 * operations through struct sc_pfx_native and forwards what these functions
 * decide. The rules, checked after every step by test_pioneer_selector.c's
 * transition matrix and by its two-thread interleaving explorer:
 *  R1 one owner, one route: at most one route names a native ChannelDJFx owner
 *     in `owner` or `native_owner`. Several units can expose one owner (shared
 *     carrier aliases, #502); the route whose challenge completed last owns it.
 *  R2 `native_override` is the truth about the stock Mix: 1 exactly while this
 *     route has put unity into its native owner's stock Mix and holds the
 *     user's Mix in `mix`. The duty moves with ownership; it is never dropped
 *     while the stock Mix still holds unity.
 *  R3 `restore_mix` asks the owner's audio callback to give the stock Mix back.
 *     It is set only for a route that left PX (stock, re-armed, unbound) while
 *     holding the override, and never stays set on a route bound to PX.
 *  R4 the audio callback renders PX only through the single bound route of
 *     its effect and buffers; otherwise it renders stock at the user's Mix.
 *
 * Handoff between the audio callback and the control hooks. Engine runs both
 * on its real-time render threads (JP21: hook_flanger and the Flanger
 * owner's Mix on AudioDuplex; Type change, Enable, Turn on/off also on
 * AudioRenderer2-4; all SCHED_RR 49), so no path of theirs waits, spins,
 * sleeps, locks, allocates or does I/O. One gate word serializes all
 * selector state (free, audio, or control); it is only ever *tried*.
 *  - Every write of a duty word (`native_override`, and `restore_mix` beyond
 *    the worker's mailbox bit), of the binding words a callback renders from,
 *    every stock Mix call for a carrier with routes, and every native lookup
 *    of an owner happen under the gate. Those transitions are the sequential
 *    state machine above.
 *  - Whoever takes the gate (one CAS) first applies the desired state left by
 *    those who found it busy (sc_pfx_drain), then does its own work, and
 *    applies it again before letting go; it re-takes the gate a bounded
 *    number of times if more was left meanwhile (sc_pfx_gate_release_drain).
 *    The audio callback takes it for its whole Flanger block; if it is busy
 *    the block is dry (never stock at unity).
 *  - A control hook that finds the gate busy records its operation as
 *    coalesced desired state and returns (no queue, nothing to overflow):
 *    per owner the latest user Mix and its latest PX intent (a claim with its
 *    generation, or left by a Type change); per unit the challenge stage.
 *    A Type change also gives the stock Mix back at once, lock-free and
 *    exactly once (the new stock effect must never render at unity).
 *  - An owner no route involves takes no gate at all: its events forward to
 *    stock unchanged, announced in `sc_pfx_bypass`, which the poll worker
 *    drains before any handshake can start.
 *  - Owner destruction runs on a non-real-time thread and may wait, briefly:
 *    it raises `sc_pfx_destroying`, so no one else takes the gate, waits for
 *    the one holder in flight and forgets the owner under the gate.
 * The poll worker (sc_pfx_arm) is the one writer outside the gate: it writes
 * the selection words, clears `owner`/`bound` (a re-armed route is never
 * live: its generation changed) and sets the `restore_mix` mailbox; it never
 * writes `native_override` nor calls stock Mix. */
#ifndef SC_FX_SELECTOR_H
#define SC_FX_SELECTOR_H
#include "pioneer_fx.h"
#define SC_PFX_UNITS 6
/* Low five bits encode the mode; the claim and handshake words reuse the
 * same generation, even for modes 8, 11, 16 and 17. */
#define SC_PFX_MODE_MASK 31u
#define SC_PFX_GEN_STEP  (SC_PFX_MODE_MASK + 1u)
_Static_assert(SC_PFX_MAX_MODE <= SC_PFX_MODE_MASK, "PX mode must fit below the generation bits");

/* The PRIME 4+ PX list predates the Color FX engine. Its 9/10 are not
 * Color FX Echo/Noise. Translate at the request boundary, never in the DSP. */
static inline unsigned sc_pfx_wire_mode(unsigned mode) {
    return mode == 9u ? SC_PFX_LOW_CUT_ECHO : mode == 10u ? SC_PFX_MOBIUS_SAW : mode;
}
static inline int sc_pfx_valid_beat_mode(unsigned mode) {
    return mode <= SC_PFX_FLANGER || sc_pfx_extended_mode(mode);
}

struct sc_pfx_route {
    unsigned route, bound, busy;
    void *owner, *effect;
    void *input_a, *input_b;
    void *challenge_owner;
    unsigned challenge_a, challenge_b, challenge_route;
    void *native_owner, *mix_handler;
    unsigned native_override, restore_mix;
    unsigned mix, parameter, time, bands, bands_set;
    void *audio_effect;
    unsigned reset_epoch, audio_reset;
    unsigned audio_epoch, render_epoch, render_override; /* audio owner only */
    struct sc_pfx_instance dsp;
};
/* Native operations, provided by the hook (or by a test double). */
struct sc_pfx_native {
    void *(*carrier)(void *owner);                 /* the owner's unique Flanger instance, or NULL */
    int (*carrier_active)(void *owner);            /* the owner's active effect is Flanger */
    void (*stock_mix)(void *handler, unsigned mix); /* original Mix target with float bits `mix` */
    void (*inputs)(void *owner, void **a, void **b); /* owner-embedded processor buffer arrays */
    float (*rate)(void *owner);                    /* last native Rate position, 0.5 before one */
    float (*bands)(void *owner);                   /* last native FilterCutoff, 0.5 before one */
};
enum { SC_PFX_MIX_STOCK = 0, SC_PFX_MIX_CONSUMED = 1, SC_PFX_MIX_UNITY = 2, SC_PFX_MIX_UNITY_HELD = 3,
       SC_PFX_MIX_STOCK_HELD = 4, SC_PFX_MIX_BYPASS = 5 };
enum { SC_PFX_FREE = 0, SC_PFX_AUDIO = 1, SC_PFX_CTRL = 2 };       /* gate holder */
enum { SC_PFX_RESTORE_PENDING = 1 };                                /* `restore_mix` mailbox */
#define SC_PFX_HOLDER(w) ((w) & 3u)
static struct sc_pfx_route sc_pfx_routes[SC_PFX_UNITS];
#define SC_PFX_HAS_WANTS 1
static unsigned sc_pfx_gate;                  /* SC_PFX_FREE, SC_PFX_AUDIO or SC_PFX_CTRL; only ever tried */
static unsigned sc_pfx_pending;               /* desired state was left that no holder has applied yet */
static unsigned sc_pfx_destroying;            /* owner destructions waiting for the gate */
static unsigned sc_pfx_bypass;                /* Mix events of uninvolved owners forwarding to stock now */
#define SC_PFX_DESTROY_SLOW_COUNTS 1
static unsigned sc_pfx_slow_destroys;         /* seconds a destruction waited for a stalled holder, expected 0 */
static unsigned sc_pfx_want_overflow;         /* desired-state slots exhausted, expected 0 (see SC_PFX_WANTS) */

/* Desired state left by a control hook that found the gate busy, coalesced.
 * Per owner: the latest user Mix and its handler, and the latest PX intent
 * (a claim of unit u in route generation g, or "left PX by a Type change";
 * the later one wins). One slot per owner that ever needed one, never reused
 * while the owner lives (freed by its destruction).
 * Bound: an owner gets a slot only while PX involves it, that is while a
 * unit's route or handshake names it, so the owners holding slots are live
 * ChannelDJFx objects a unit was mapped to. Engine creates one per FX mixer
 * slot and keeps it for the whole process (JP21: 3, destroyed only at quit;
 * FX reassignment creates none). SC_PFX_WANTS covers every unit naming a
 * different owner in its route and another in its handshake at the same time,
 * plus headroom; test_pioneer_selector.c checks that 2 x SC_PFX_UNITS distinct
 * owners fit and that one past SC_PFX_WANTS is counted, never silent (the
 * poll worker logs `sc_pfx_want_overflow`; its event then reaches stock
 * unchanged). */
#define SC_PFX_WANTS 16
_Static_assert(SC_PFX_WANTS >= 2 * SC_PFX_UNITS + 4, "one route owner and one handshake owner per unit, plus headroom");
enum { SC_PFX_WANT_MIX = 1, SC_PFX_WANT_INTENT = 2 };
enum { SC_PFX_INTENT_LEFT = 7 };              /* else (generation & ~SC_PFX_MODE_MASK) | (unit + 1): a claim */
struct sc_pfx_want { void *owner, *handler; unsigned mix, intent, flags, applying; };
static struct sc_pfx_want sc_pfx_wants[SC_PFX_WANTS];
_Static_assert(SC_PFX_UNITS < SC_PFX_INTENT_LEFT, "unit claims must not alias the leave intent");
/* Per unit, the handshake stage a busy gate left: (generation & ~SC_PFX_MODE_MASK) | stage,
 * for the owner in `sc_pfx_ch_owner`. */
enum { SC_PFX_CH_A = 1, SC_PFX_CH_CANCEL = 2, SC_PFX_CH_DONE = 3 };
static unsigned sc_pfx_ch_state[SC_PFX_UNITS];
static void *sc_pfx_ch_owner[SC_PFX_UNITS];

/* Non-real-time callers only (owner destruction, the poll worker), never a
 * hook on a render thread: one step of a wait. Spin briefly, then sleep 20 us
 * per step. Returns 1 once SC_PFX_DEADLINE_NS have passed since the first
 * sleep (a holder stalled inside its bounded section): the caller reports
 * it, and resets the step to measure the next interval. */
#ifndef SC_PFX_DEADLINE_NS
#define SC_PFX_DEADLINE_NS 1000000000LL
#endif
#include <time.h>
struct sc_pfx_wait { unsigned spins; long long start; };
static inline long long sc_pfx_now_ns(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (long long)t.tv_sec * 1000000000LL + t.tv_nsec;
}
static inline int sc_pfx_wait_default(struct sc_pfx_wait *w) {
    if (++w->spins <= 256) return 0;
    long long now = sc_pfx_now_ns();
    if (w->spins == 257) w->start = now;
    else if (now - w->start > SC_PFX_DEADLINE_NS) return 1;
    struct timespec pause = { 0, 20000 };
    nanosleep(&pause, NULL);
    return 0;
}
#ifndef SC_PFX_WAIT_STEP
#define SC_PFX_WAIT_STEP(w) sc_pfx_wait_default(w)
#endif
/* Test hook: the moment the selector accepts a user Mix value of an owner. */
#ifndef SC_PFX_TRACE_MIX
#define SC_PFX_TRACE_MIX(owner, bits) ((void)0)
#endif
/* A destruction still waiting for a stalled holder, once per SC_PFX_DEADLINE_NS
 * (Engine's main thread, not a render thread: it may log). */
#ifndef SC_PFX_DESTROY_SLOW
#include <stdio.h>
#define SC_PFX_DESTROY_SLOW(owner, seconds) \
    fprintf(stderr, "engine-ui-hook: PX destruction of %p still waits for the selector gate (%u s)\n", (owner), (seconds))
#endif
static inline int sc_pfx_bind(unsigned unit, void *owner, void *effect);
static inline unsigned sc_pfx_bits(float f) { unsigned n; memcpy(&n, &f, 4); return n; }
static inline float sc_pfx_float(unsigned n) { float f; memcpy(&f, &n, 4); return f; }

/* The route is bound to its current PX selection (the enter predicate). */
static inline int sc_pfx_live(const struct sc_pfx_route *r) {
    unsigned route = __atomic_load_n(&r->route, __ATOMIC_ACQUIRE);
    unsigned bound = __atomic_load_n(&r->bound, __ATOMIC_ACQUIRE);
    return (route & SC_PFX_MODE_MASK) && bound && !((bound ^ route) & ~SC_PFX_MODE_MASK);
}

static inline void sc_pfx_select(unsigned unit, unsigned mode) {
    if (unit >= SC_PFX_UNITS || !sc_pfx_valid_beat_mode(mode)) return;
    struct sc_pfx_route *r = &sc_pfx_routes[unit];
    unsigned old = __atomic_load_n(&r->route, __ATOMIC_RELAXED);
    unsigned bound = __atomic_load_n(&r->bound, __ATOMIC_ACQUIRE);
    if ((old & SC_PFX_MODE_MASK) && mode && bound && ((bound ^ old) & ~SC_PFX_MODE_MASK) == 0) {
        __atomic_store_n(&r->route, (old & ~SC_PFX_MODE_MASK) | mode, __ATOMIC_RELEASE);
        return; /* Same proven carrier: one atomic mode change, no stock gap. */
    }
    unsigned next = ((old + SC_PFX_GEN_STEP) & ~SC_PFX_MODE_MASK) | mode;
    __atomic_store_n(&r->route, next, __ATOMIC_RELEASE);
}

/* Polling worker. Leaving PX while holding the override schedules the stock
 * Mix restoration (mailbox bit); a claim that completes first takes it back.
 * Unbound first: a gate holder that activates this route sees it unbound in
 * its post-check, and a callback never restores under a route still bound. */
static inline int sc_pfx_arm(unsigned unit, unsigned mode, unsigned a, unsigned b) {
    if (unit >= SC_PFX_UNITS || !sc_pfx_valid_beat_mode(mode)) return 0;
    struct sc_pfx_route *r = &sc_pfx_routes[unit];
    unsigned old = __atomic_load_n(&r->route, __ATOMIC_ACQUIRE);
    unsigned bound = __atomic_load_n(&r->bound, __ATOMIC_ACQUIRE);
    if (mode && (old & SC_PFX_MODE_MASK) && bound && ((bound ^ old) & ~SC_PFX_MODE_MASK) == 0) {
        sc_pfx_select(unit, mode);
        return 1;
    }
    __atomic_store_n(&r->challenge_route, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&r->owner, NULL, __ATOMIC_RELEASE);
    __atomic_store_n(&r->bound, 0, __ATOMIC_SEQ_CST);
    __atomic_store_n(&r->challenge_a, a, __ATOMIC_RELAXED);
    __atomic_store_n(&r->challenge_b, b, __ATOMIC_RELAXED);
    __atomic_store_n(&r->challenge_owner, NULL, __ATOMIC_RELAXED);
    sc_pfx_select(unit, mode);
    if (mode) {
        __atomic_store_n(&r->challenge_route, __atomic_load_n(&r->route, __ATOMIC_ACQUIRE), __ATOMIC_SEQ_CST);
        /* A handshake is open: from now on every Mix event takes the gate
         * path. One that took the stock path before may still be forwarding;
         * let it finish (this is the poll worker), so none lands after the
         * claim. The challenges follow the acknowledgement written after this. */
        struct sc_pfx_wait w = { 0, 0 };
        while (__atomic_load_n(&sc_pfx_bypass, __ATOMIC_SEQ_CST) && !SC_PFX_WAIT_STEP(&w)) {}
    }
    if (__atomic_load_n(&r->native_override, __ATOMIC_SEQ_CST)) {
        unsigned idle = 0;
        __atomic_compare_exchange_n(&r->restore_mix, &idle, SC_PFX_RESTORE_PENDING, 0,
                                    __ATOMIC_SEQ_CST, __ATOMIC_SEQ_CST);
    }
    return 0;
}

/* Give the stock Mix back: whoever moves `native_override` from 1 to 2
 * applies the recorded Mix, exactly once, and clears it only after the stock
 * call: until then the route still owes the Mix, so the owner's Mix events
 * keep to the gated path and none of them lands before this older value.
 * Without a native restorer (unit tests of the legacy entry points) only the
 * flags change. */
enum { SC_PFX_RESTORING = 2 };                    /* `native_override`: the stock call is under way */
static inline int sc_pfx_restore(struct sc_pfx_route *r, const struct sc_pfx_native *n) {
    unsigned held = 1;
    if (!__atomic_compare_exchange_n(&r->native_override, &held, SC_PFX_RESTORING, 0, __ATOMIC_SEQ_CST, __ATOMIC_SEQ_CST))
        return 0;
    void *h = __atomic_load_n(&r->mix_handler, __ATOMIC_ACQUIRE);
    if (h && n && n->stock_mix) n->stock_mix(h, __atomic_load_n(&r->mix, __ATOMIC_ACQUIRE));
    __atomic_store_n(&r->native_override, 0, __ATOMIC_SEQ_CST);
    __atomic_store_n(&r->restore_mix, 0, __ATOMIC_RELEASE);
    return 1;
}

/* Audio callback of `effect`, before rendering: apply its pending restorations
 * on the original DSP thread, never the polling worker. */
static inline void sc_pfx_restore_pending(void *effect, const struct sc_pfx_native *n) {
    if (!effect) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (__atomic_load_n(&r->effect, __ATOMIC_ACQUIRE) == effect &&
            __atomic_exchange_n(&r->restore_mix, 0, __ATOMIC_ACQ_REL) && !sc_pfx_live(r)) sc_pfx_restore(r, n);
    }
}

/* Native Type change/switch on `owner`: the stock effect gets its Mix back now. */
static inline void sc_pfx_restore_owner(void *owner, const struct sc_pfx_native *n) {
    if (!owner) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i)
        if (__atomic_load_n(&sc_pfx_routes[i].native_owner, __ATOMIC_ACQUIRE) == owner)
            sc_pfx_restore(&sc_pfx_routes[i], n);
}

/* R1/R2: every other route that names `owner` gives it up. One that still
 * holds the stock Mix at unity hands that duty and the user's Mix to `keep`:
 * the carrier stays at unity and nothing restores stock Mix underneath the
 * new route. A pending challenge on the alias is a newer selection of that
 * unit and stays open (if it completes, that unit becomes the owner). */
static inline void sc_pfx_retire_owner_aliases(unsigned keep, void *owner) {
    if (!owner || keep >= SC_PFX_UNITS) return;
    struct sc_pfx_route *k = &sc_pfx_routes[keep];
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        if (i == keep) continue;
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        void *route_owner = __atomic_load_n(&r->owner, __ATOMIC_ACQUIRE);
        void *route_native = __atomic_load_n(&r->native_owner, __ATOMIC_ACQUIRE);
        if (route_owner != owner && route_native != owner) continue;
        __atomic_store_n(&r->bound, 0, __ATOMIC_RELEASE);
        __atomic_store_n(&r->owner, NULL, __ATOMIC_RELEASE);
        __atomic_exchange_n(&r->restore_mix, 0, __ATOMIC_ACQ_REL);
        if (__atomic_exchange_n(&r->native_override, 0, __ATOMIC_ACQ_REL) && route_native == owner) {
            __atomic_store_n(&k->mix, __atomic_load_n(&r->mix, __ATOMIC_ACQUIRE), __ATOMIC_RELEASE);
            if (route_owner == owner)
                __atomic_store_n(&k->parameter, __atomic_load_n(&r->parameter, __ATOMIC_ACQUIRE), __ATOMIC_RELEASE);
            if (!__atomic_load_n(&k->mix_handler, __ATOMIC_ACQUIRE))
                __atomic_store_n(&k->mix_handler, __atomic_load_n(&r->mix_handler, __ATOMIC_ACQUIRE), __ATOMIC_RELEASE);
            if (!__atomic_load_n(&k->native_owner, __ATOMIC_ACQUIRE))
                __atomic_store_n(&k->native_owner, owner, __ATOMIC_RELEASE);
            __atomic_store_n(&k->native_override, 1, __ATOMIC_RELEASE);
        }
        __atomic_store_n(&r->native_owner, NULL, __ATOMIC_RELEASE);
        __atomic_store_n(&r->effect, NULL, __ATOMIC_RELEASE);
        __atomic_store_n(&r->input_a, NULL, __ATOMIC_RELEASE);
        __atomic_store_n(&r->input_b, NULL, __ATOMIC_RELEASE);
        __atomic_store_n(&r->mix_handler, NULL, __ATOMIC_RELEASE);
    }
}

/* A completed challenge makes `unit` the owner's only route (R1). If the unit
 * last drove another native owner, that owner gets its stock Mix back first.
 * Its own pending restoration is cancelled: the new PX route keeps the unity
 * carrier (R3), and the duty of any alias moves here (R2). */
static inline void sc_pfx_take_owner(unsigned unit, void *owner, void *handler,
                                     const struct sc_pfx_native *n) {
    if (unit >= SC_PFX_UNITS || !owner) return;
    struct sc_pfx_route *r = &sc_pfx_routes[unit];
    void *previous = __atomic_load_n(&r->native_owner, __ATOMIC_ACQUIRE);
    if (previous && previous != owner) {
        sc_pfx_restore(r, n);
        __atomic_store_n(&r->native_override, 0, __ATOMIC_RELEASE);
        __atomic_store_n(&r->restore_mix, 0, __ATOMIC_RELEASE);
        __atomic_store_n(&r->effect, NULL, __ATOMIC_RELEASE);
        __atomic_store_n(&r->input_a, NULL, __ATOMIC_RELEASE);
        __atomic_store_n(&r->input_b, NULL, __ATOMIC_RELEASE);
        __atomic_store_n(&r->mix_handler, NULL, __ATOMIC_RELEASE);
        __atomic_store_n(&r->native_owner, NULL, __ATOMIC_RELEASE);
    }
    if (handler) __atomic_store_n(&r->mix_handler, handler, __ATOMIC_RELEASE);
    if (previous == owner || handler) __atomic_store_n(&r->native_owner, owner, __ATOMIC_RELEASE);
    __atomic_exchange_n(&r->restore_mix, 0, __ATOMIC_ACQ_REL);
    sc_pfx_retire_owner_aliases(unit, owner);
    __atomic_store_n(&r->owner, owner, __ATOMIC_RELEASE);
}

/* Two exact float challenges below a MIDI detent identify a unit's native
 * ChannelDJFx owner. Both must arrive on the same owner in the same generation.
 * Consumed messages never reach stock Mix, so the handshake cannot duck audio.
 * Returns 1 for a consumed challenge; `*claimed` is the unit whose challenge
 * completed, else SC_PFX_UNITS. */
static inline int sc_pfx_challenge_match(void *owner, float value, unsigned *claimed) {
    *claimed = SC_PFX_UNITS;
    if (!owner) return 0;
    unsigned bits = sc_pfx_bits(value);
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        unsigned generation = __atomic_load_n(&r->challenge_route, __ATOMIC_ACQUIRE);
        if (!generation || generation != __atomic_load_n(&r->route, __ATOMIC_ACQUIRE)) continue;
        if (bits == __atomic_load_n(&r->challenge_a, __ATOMIC_RELAXED)) {
            __atomic_store_n(&r->challenge_owner, owner, __ATOMIC_RELEASE);
            return 1;
        }
        if (bits == __atomic_load_n(&r->challenge_b, __ATOMIC_RELAXED)) {
            void *first = __atomic_load_n(&r->challenge_owner, __ATOMIC_ACQUIRE);
            if (first == owner) {
                __atomic_store_n(&r->challenge_route, 0, __ATOMIC_RELEASE);
                *claimed = i;
            }
            return 1; /* An out-of-order challenge also must not touch stock Mix. */
        }
        if (__atomic_load_n(&r->challenge_owner, __ATOMIC_ACQUIRE) == owner)
            __atomic_store_n(&r->challenge_owner, NULL, __ATOMIC_RELEASE);
    }
    return 0;
}

/* Unit tests of the identification step alone (no handler, no native ops). */
static inline int sc_pfx_challenge(void *owner, float value) {
    unsigned claimed;
    int consumed = sc_pfx_challenge_match(owner, value, &claimed);
    if (claimed < SC_PFX_UNITS) sc_pfx_take_owner(claimed, owner, NULL, NULL);
    return consumed;
}

static inline void sc_pfx_unbind_owner(void *owner) {
    if (!owner) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i)
        if (__atomic_load_n(&sc_pfx_routes[i].owner, __ATOMIC_ACQUIRE) == owner) {
            __atomic_store_n(&sc_pfx_routes[i].bound, 0, __ATOMIC_RELEASE);
            __atomic_store_n(&sc_pfx_routes[i].owner, NULL, __ATOMIC_RELEASE);
        }
}

/* Under the gate, after the challenge of `unit` completed on `owner` through
 * the Mix handler `handler`: bind the unit to the owner's carrier. The native
 * lookups (`carrier`, buffers, Rate, FilterCutoff) were made by the event
 * thread while the owner was alive. Without a unique carrier the unit stays
 * stock and the stock Mix is given back now. */
static inline int sc_pfx_claim_with(unsigned unit, void *owner, void *handler, void *carrier,
                                    void *a, void *b, unsigned time, unsigned bands,
                                    const struct sc_pfx_native *n) {
    if (unit >= SC_PFX_UNITS || !owner) return 0;
    struct sc_pfx_route *r = &sc_pfx_routes[unit];
    sc_pfx_take_owner(unit, owner, handler, n);
    int ok = 0;
    if (carrier) {
        __atomic_store_n(&r->input_a, a, __ATOMIC_RELEASE);
        __atomic_store_n(&r->input_b, b, __ATOMIC_RELEASE);
        __atomic_store_n(&r->time, time, __ATOMIC_RELEASE);
        __atomic_store_n(&r->bands, bands, __ATOMIC_RELEASE);
        __atomic_store_n(&r->bands_set, 1, __ATOMIC_RELEASE);
        ok = sc_pfx_bind(unit, owner, carrier);
    }
    if (!ok) {
        sc_pfx_restore(r, n);
        sc_pfx_unbind_owner(owner);
        return 0;
    }
    /* A newer arm of this unit raced the claim: never keep unity unscheduled. */
    if (!sc_pfx_live(r) && __atomic_load_n(&r->native_override, __ATOMIC_SEQ_CST)) {
        unsigned idle = 0;
        __atomic_compare_exchange_n(&r->restore_mix, &idle, SC_PFX_RESTORE_PENDING, 0,
                                    __ATOMIC_SEQ_CST, __ATOMIC_SEQ_CST);
    }
    return 1;
}

static inline int sc_pfx_bind_context(void *owner, void *effect) {
    if (!owner || !effect) return 0;
    unsigned found = SC_PFX_UNITS;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (__atomic_load_n(&r->owner, __ATOMIC_ACQUIRE) != owner ||
            !(__atomic_load_n(&r->route, __ATOMIC_ACQUIRE) & SC_PFX_MODE_MASK)) continue;
        if (found != SC_PFX_UNITS) return 0;
        found = i;
    }
    return found != SC_PFX_UNITS && sc_pfx_bind(found, owner, effect);
}

/* A shared-single mixer can expose several unit aliases for one native
 * ChannelDJFx owner. They carry the same Flanger instance and the same input
 * buffers, so keeping more than one bound route would leave the audio callback
 * with an ambiguous mode. A direct bind retires the older alias like a claim
 * does; the replacement route keeps ownership of the stock carrier. */
static inline void sc_pfx_drop_shared_aliases(unsigned unit, void *owner, void *effect,
                                              void *input_a, void *input_b) {
    if (!input_a || !input_b) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        if (i == unit) continue;
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (__atomic_load_n(&r->owner, __ATOMIC_ACQUIRE) != owner ||
            __atomic_load_n(&r->effect, __ATOMIC_ACQUIRE) != effect ||
            __atomic_load_n(&r->input_a, __ATOMIC_ACQUIRE) != input_a ||
            __atomic_load_n(&r->input_b, __ATOMIC_ACQUIRE) != input_b) continue;
        sc_pfx_retire_owner_aliases(unit, owner);
        return;
    }
}

static inline int sc_pfx_bind(unsigned unit, void *owner, void *effect) {
    if (unit >= SC_PFX_UNITS || !owner || !effect) return 0;
    struct sc_pfx_route *r = &sc_pfx_routes[unit];
    unsigned route = __atomic_load_n(&r->route, __ATOMIC_ACQUIRE);
    if (!(route & SC_PFX_MODE_MASK)) return 0;
    sc_pfx_drop_shared_aliases(unit, owner, effect,
                               __atomic_load_n(&r->input_a, __ATOMIC_ACQUIRE),
                               __atomic_load_n(&r->input_b, __ATOMIC_ACQUIRE));
    unsigned bound = __atomic_load_n(&r->bound, __ATOMIC_ACQUIRE);
    if (bound && !((bound ^ route) & ~SC_PFX_MODE_MASK) &&
        __atomic_load_n(&r->owner, __ATOMIC_ACQUIRE) == owner &&
        __atomic_load_n(&r->effect, __ATOMIC_ACQUIRE) == effect) return 1;
    __atomic_store_n(&r->bound, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&r->owner, owner, __ATOMIC_RELAXED);
    __atomic_store_n(&r->effect, effect, __ATOMIC_RELAXED);
    if (!__atomic_load_n(&r->bands_set, __ATOMIC_RELAXED)) {
        __atomic_store_n(&r->bands, sc_pfx_bits(0.5f), __ATOMIC_RELAXED);
        __atomic_store_n(&r->bands_set, 1, __ATOMIC_RELEASE);
    }
    __atomic_store_n(&r->bound, route, __ATOMIC_RELEASE);
    return 1;
}

/* Under the gate, owner destruction: the stock object is gone, nothing is restored. An
 * open challenge of a unit stays open (its next owner may complete it). */
static inline void sc_pfx_forget_seq(void *owner) {
    if (!owner) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (__atomic_load_n(&r->owner, __ATOMIC_ACQUIRE) == owner ||
            __atomic_load_n(&r->native_owner, __ATOMIC_ACQUIRE) == owner) {
            __atomic_store_n(&r->bound, 0, __ATOMIC_RELEASE);
            __atomic_store_n(&r->owner, NULL, __ATOMIC_RELEASE);
            __atomic_store_n(&r->native_owner, NULL, __ATOMIC_RELEASE);
            __atomic_store_n(&r->effect, NULL, __ATOMIC_RELEASE);
            __atomic_store_n(&r->input_a, NULL, __ATOMIC_RELEASE);
            __atomic_store_n(&r->input_b, NULL, __ATOMIC_RELEASE);
            __atomic_store_n(&r->mix_handler, NULL, __ATOMIC_RELEASE);
            __atomic_store_n(&r->restore_mix, 0, __ATOMIC_RELEASE);
            __atomic_store_n(&r->native_override, 0, __ATOMIC_RELEASE);
            __atomic_store_n(&r->bands_set, 0, __ATOMIC_RELEASE);
            __atomic_store_n(&r->bands, sc_pfx_bits(0.5f), __ATOMIC_RELEASE);
        }
        if (__atomic_load_n(&r->challenge_owner, __ATOMIC_ACQUIRE) == owner)
            __atomic_store_n(&r->challenge_owner, NULL, __ATOMIC_RELEASE);
    }
}

/* Event thread: a later render starts with fresh delay/roll state after off/on. */
static inline void sc_pfx_reset_owner(void *owner) {
    if (!owner) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i)
        if (__atomic_load_n(&sc_pfx_routes[i].owner, __ATOMIC_ACQUIRE) == owner)
            __atomic_fetch_add(&sc_pfx_routes[i].reset_epoch, 1, __ATOMIC_RELEASE);
}

static inline void sc_pfx_activate(struct sc_pfx_route *r) {
    __atomic_store_n(&r->restore_mix, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&r->native_override, 1, __ATOMIC_RELEASE);
}

static inline void sc_pfx_control(void *owner, unsigned kind, float value) {
    if (!owner || !(value >= 0 && value <= 1) || kind > 3) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (__atomic_load_n(&r->owner, __ATOMIC_ACQUIRE) != owner) continue;
        unsigned *p = kind == 0 ? &r->mix : (kind == 1 ? &r->parameter : (kind == 2 ? &r->time : &r->bands));
        __atomic_store_n(p, sc_pfx_bits(value), __ATOMIC_RELEASE);
        if (kind == 3) __atomic_store_n(&r->bands_set, 1, __ATOMIC_RELEASE);
    }
}

/* Under the gate: a normal (non-challenge) Mix event on `owner`. The owner's
 * live PX route, when its carrier is the active effect (`active`, looked up
 * by the event thread), records the value and keeps the stock Mix at unity
 * (returned): our DSP owns Wet/Dry. Otherwise the value reaches the stock Mix
 * unchanged and every route that named the owner drops its override, because
 * stock now holds the user's Mix (NULL). */
static inline struct sc_pfx_route *sc_pfx_mix_event(void *owner, void *handler, float value, int active) {
    if (!owner) return NULL;
    unsigned bits = sc_pfx_bits(value);
    SC_PFX_TRACE_MIX(owner, bits);
    struct sc_pfx_route *live = NULL;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (__atomic_load_n(&r->owner, __ATOMIC_ACQUIRE) != owner || !sc_pfx_live(r)) continue;
        if (active) live = r;
        break;
    }
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (r == live) continue;
        if (__atomic_load_n(&r->owner, __ATOMIC_ACQUIRE) != owner &&
            __atomic_load_n(&r->native_owner, __ATOMIC_ACQUIRE) != owner) continue;
        __atomic_store_n(&r->mix, bits, __ATOMIC_RELEASE);
        __atomic_store_n(&r->native_override, 0, __ATOMIC_SEQ_CST);
        __atomic_store_n(&r->restore_mix, 0, __ATOMIC_SEQ_CST);
    }
    if (live) {
        __atomic_store_n(&live->mix, bits, __ATOMIC_RELEASE);
        __atomic_store_n(&live->mix_handler, handler, __ATOMIC_RELEASE);
        __atomic_store_n(&live->native_owner, owner, __ATOMIC_RELEASE);
        sc_pfx_activate(live);
    }
    return live;
}

/* After the stock Mix received unity for `live`, under the gate (on a render
 * thread, never the poll worker): if the route was unbound meanwhile (a
 * re-arm by the poll worker, or a Type change that found the gate busy and
 * already gave the Mix back), the unity must not stay: give the user's Mix
 * back now. A second restore writes the same value. */
static inline void sc_pfx_unity_check(struct sc_pfx_route *live, const struct sc_pfx_native *n) {
    if (!live || sc_pfx_live(live)) return;
    __atomic_store_n(&live->native_override, 0, __ATOMIC_SEQ_CST);
    __atomic_store_n(&live->restore_mix, 0, __ATOMIC_SEQ_CST);
    void *h = __atomic_load_n(&live->mix_handler, __ATOMIC_ACQUIRE);
    if (h && n && n->stock_mix) n->stock_mix(h, __atomic_load_n(&live->mix, __ATOMIC_ACQUIRE));
}

/* #342: control- or event-thread Effect::setParameter path (catches direct
 * setters such as 0xe664e4 / 0xe6720c as well as ChannelDJFx handlers). */
static inline void sc_pfx_control_effect(void *effect, unsigned kind, float value) {
    if (!effect || !(value >= 0 && value <= 1) || kind > 3) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (!__atomic_load_n(&r->bound, __ATOMIC_ACQUIRE)) continue;
        if (__atomic_load_n(&r->effect, __ATOMIC_ACQUIRE) != effect) continue;
        unsigned *p = kind == 0 ? &r->mix : (kind == 1 ? &r->parameter : (kind == 2 ? &r->time : &r->bands));
        __atomic_store_n(p, sc_pfx_bits(value), __ATOMIC_RELEASE);
        if (kind == 3) __atomic_store_n(&r->bands_set, 1, __ATOMIC_RELEASE);
    }
}

static inline struct sc_pfx_route *sc_pfx_enter_input(void *effect, void *buffers, unsigned *mode) {
    if (!effect) return NULL;
    struct sc_pfx_route *found = NULL;
    unsigned generation = 0;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        unsigned route = __atomic_load_n(&r->route, __ATOMIC_ACQUIRE);
        unsigned bound = __atomic_load_n(&r->bound, __ATOMIC_ACQUIRE);
        if (!(route & SC_PFX_MODE_MASK) || !bound || ((bound ^ route) & ~SC_PFX_MODE_MASK) ||
            __atomic_load_n(&r->effect, __ATOMIC_ACQUIRE) != effect) continue;
        if (buffers && __atomic_load_n(&r->input_a, __ATOMIC_ACQUIRE) != buffers &&
            __atomic_load_n(&r->input_b, __ATOMIC_ACQUIRE) != buffers) continue;
        if (found) return NULL; /* Never guess between duplicate bindings. */
        found = r; generation = route;
    }
    if (!found || __atomic_exchange_n(&found->busy, 1, __ATOMIC_ACQUIRE)) return NULL;
    if (__atomic_load_n(&found->route, __ATOMIC_ACQUIRE) != generation ||
        !__atomic_load_n(&found->bound, __ATOMIC_ACQUIRE) ||
        ((__atomic_load_n(&found->bound, __ATOMIC_ACQUIRE) ^ generation) & ~SC_PFX_MODE_MASK) ||
        __atomic_load_n(&found->effect, __ATOMIC_ACQUIRE) != effect ||
        (buffers && __atomic_load_n(&found->input_a, __ATOMIC_ACQUIRE) != buffers &&
         __atomic_load_n(&found->input_b, __ATOMIC_ACQUIRE) != buffers)) {
        __atomic_store_n(&found->busy, 0, __ATOMIC_RELEASE);
        return NULL;
    }
    *mode = generation & SC_PFX_MODE_MASK;
    found->render_epoch = generation & ~SC_PFX_MODE_MASK;
    return found;
}
static inline struct sc_pfx_route *sc_pfx_enter(void *effect, unsigned *mode) { return sc_pfx_enter_input(effect, NULL, mode); }
static inline void sc_pfx_leave(struct sc_pfx_route *r) { __atomic_store_n(&r->busy, 0, __ATOMIC_RELEASE); }

/* ---- Gate between the audio callback and the control hooks --------------- */
static const struct sc_pfx_native *sc_pfx_ops;   /* native operations for callers without them */

static inline const struct sc_pfx_native *sc_pfx_native_for(const struct sc_pfx_native *n) {
    if (n) {
        if (__atomic_load_n(&sc_pfx_ops, __ATOMIC_ACQUIRE) != n) __atomic_store_n(&sc_pfx_ops, n, __ATOMIC_RELEASE);
        return n;
    }
    return __atomic_load_n(&sc_pfx_ops, __ATOMIC_ACQUIRE);
}

/* One attempt to take the free gate (one CAS; no loop, never a wait). A
 * destruction waiting for the gate has it next. */
static inline int sc_pfx_gate_take(unsigned who) {
    if (who != SC_PFX_CTRL + 1 && __atomic_load_n(&sc_pfx_destroying, __ATOMIC_SEQ_CST)) return 0;
    unsigned free_ = SC_PFX_FREE;
    return __atomic_compare_exchange_n(&sc_pfx_gate, &free_, who == SC_PFX_CTRL + 1 ? SC_PFX_CTRL : who, 0,
                                       __ATOMIC_SEQ_CST, __ATOMIC_SEQ_CST);
}
enum { SC_PFX_DESTROYER = SC_PFX_CTRL + 1 };      /* gate_take() caller: the waiting destruction */

static inline int sc_pfx_names_any(void *owner) {
    if (!owner) return 0;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i)
        if (__atomic_load_n(&sc_pfx_routes[i].owner, __ATOMIC_SEQ_CST) == owner ||
            __atomic_load_n(&sc_pfx_routes[i].native_owner, __ATOMIC_SEQ_CST) == owner) return 1;
    return 0;
}
static inline struct sc_pfx_want *sc_pfx_want_find(void *owner) {
    for (unsigned i = 0; i < SC_PFX_WANTS; ++i)
        if (__atomic_load_n(&sc_pfx_wants[i].owner, __ATOMIC_ACQUIRE) == owner) return &sc_pfx_wants[i];
    return NULL;
}

/* Does PX involve `owner` (pointer compares only; nothing is looked up in the
 * owner)? A handshake open on any unit, a route naming it that is bound or
 * holds or owes the stock Mix, or desired state left for it. An owner PX does
 * not involve can only become involved through a claim, which needs an open
 * handshake, and sc_pfx_arm drains `sc_pfx_bypass` after opening one. */
static inline int sc_pfx_involved(void *owner) {
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (__atomic_load_n(&r->challenge_route, __ATOMIC_SEQ_CST)) return 1;
        if (__atomic_load_n(&r->owner, __ATOMIC_SEQ_CST) != owner &&
            __atomic_load_n(&r->native_owner, __ATOMIC_SEQ_CST) != owner) continue;
        if (sc_pfx_live(r) || __atomic_load_n(&r->native_override, __ATOMIC_SEQ_CST) ||
            __atomic_load_n(&r->restore_mix, __ATOMIC_SEQ_CST)) return 1;
    }
    struct sc_pfx_want *w = sc_pfx_want_find(owner);
    /* `applying` covers a holder between taking the flags and the last stock
     * call they cause: a stock-path forward then waits for none of it and
     * lands after it. */
    if (w && (__atomic_load_n(&w->flags, __ATOMIC_SEQ_CST) || __atomic_load_n(&w->applying, __ATOMIC_SEQ_CST))) return 1;
    for (unsigned u = 0; u < SC_PFX_UNITS; ++u)
        if (__atomic_load_n(&sc_pfx_ch_owner[u], __ATOMIC_SEQ_CST) == owner &&
            __atomic_load_n(&sc_pfx_ch_state[u], __ATOMIC_SEQ_CST)) return 1;
    return 0;
}

/* Which open handshake a Mix value completes, read-only (the gate is busy):
 * 1 its first challenge, 2 its second, 0 none; `*gen` the route generation. */
static inline int sc_pfx_challenge_kind(unsigned bits, unsigned *unit, unsigned *gen) {
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        unsigned g = __atomic_load_n(&r->challenge_route, __ATOMIC_ACQUIRE);
        if (!g || g != __atomic_load_n(&r->route, __ATOMIC_ACQUIRE)) continue;
        /* Its second challenge already completed it (recorded, not yet applied): closed. */
        if (__atomic_load_n(&sc_pfx_ch_state[i], __ATOMIC_SEQ_CST) == ((g & ~SC_PFX_MODE_MASK) | SC_PFX_CH_DONE)) continue;
        *unit = i; *gen = g & ~SC_PFX_MODE_MASK;
        if (bits == __atomic_load_n(&r->challenge_a, __ATOMIC_RELAXED)) return 1;
        if (bits == __atomic_load_n(&r->challenge_b, __ATOMIC_RELAXED)) return 2;
    }
    return 0;
}

/* ---- Desired state: posting (the gate is busy; never waits) -------------- */
static inline struct sc_pfx_want *sc_pfx_want_slot(void *owner) {
    struct sc_pfx_want *w = sc_pfx_want_find(owner);
    for (unsigned i = 0; !w && i < SC_PFX_WANTS; ++i) {
        void *none = NULL;
        if (__atomic_compare_exchange_n(&sc_pfx_wants[i].owner, &none, owner, 0, __ATOMIC_SEQ_CST, __ATOMIC_SEQ_CST))
            w = &sc_pfx_wants[i];
        else if (none == owner) w = &sc_pfx_wants[i]; /* another hook of this owner took it */
    }
    if (!w) __atomic_fetch_add(&sc_pfx_want_overflow, 1, __ATOMIC_SEQ_CST);
    return w;
}
static inline void sc_pfx_posted(void) { __atomic_store_n(&sc_pfx_pending, 1, __ATOMIC_SEQ_CST); }
/* The latest user Mix of `owner`: later values replace it (only the latest
 * reaches stock or the route; the ones before it are superseded). */
static inline int sc_pfx_post_mix(void *owner, void *handler, unsigned bits) {
    struct sc_pfx_want *w = sc_pfx_want_slot(owner);
    if (!w) return 0;
    __atomic_store_n(&w->handler, handler, __ATOMIC_SEQ_CST);
    __atomic_store_n(&w->mix, bits, __ATOMIC_SEQ_CST);
    SC_PFX_TRACE_MIX(owner, bits);
    __atomic_fetch_or(&w->flags, SC_PFX_WANT_MIX, __ATOMIC_SEQ_CST);
    sc_pfx_posted();
    return 1;
}
/* The latest PX intent of `owner`: a claim (unit, generation) or LEFT. */
static inline int sc_pfx_post_intent(void *owner, void *handler, unsigned intent) {
    struct sc_pfx_want *w = sc_pfx_want_slot(owner);
    if (!w) return 0;
    if (handler) __atomic_store_n(&w->handler, handler, __ATOMIC_SEQ_CST);
    __atomic_store_n(&w->intent, intent, __ATOMIC_SEQ_CST);
    __atomic_fetch_or(&w->flags, SC_PFX_WANT_INTENT, __ATOMIC_SEQ_CST);
    sc_pfx_posted();
    return 1;
}
static inline void sc_pfx_post_stage(unsigned unit, void *owner, unsigned gen, unsigned stage) {
    __atomic_store_n(&sc_pfx_ch_owner[unit], owner, __ATOMIC_SEQ_CST);
    __atomic_store_n(&sc_pfx_ch_state[unit], (gen & ~SC_PFX_MODE_MASK) | stage, __ATOMIC_SEQ_CST);
    sc_pfx_posted();
}
/* A Mix event while the gate is busy. A challenge records its stage: the
 * first one; the second one only after a first one of the same owner and
 * generation (an out-of-order one completes nothing, as under the gate), and
 * it records the claim with its generation. A normal value cancels this
 * owner's half-done handshakes (as under the gate) and records the latest
 * Mix. Returns 0 only if no slot was left (never expected). */
static inline int sc_pfx_defer_mix(void *owner, void *handler, unsigned bits) {
    unsigned unit = 0, gen = 0;
    int kind = sc_pfx_challenge_kind(bits, &unit, &gen);
    if (kind == 1) { sc_pfx_post_stage(unit, owner, gen, SC_PFX_CH_A); return 1; }
    if (kind == 2) {
        unsigned st = __atomic_load_n(&sc_pfx_ch_state[unit], __ATOMIC_SEQ_CST);
        int first = (st == (gen | SC_PFX_CH_A) && __atomic_load_n(&sc_pfx_ch_owner[unit], __ATOMIC_SEQ_CST) == owner) ||
                    (__atomic_load_n(&sc_pfx_routes[unit].challenge_owner, __ATOMIC_SEQ_CST) == owner &&
                     st != (gen | SC_PFX_CH_CANCEL));
        if (!first) return 1;
        sc_pfx_post_stage(unit, owner, gen, SC_PFX_CH_DONE);
        return sc_pfx_post_intent(owner, handler, gen | (unit + 1));
    }
    for (unsigned u = 0; u < SC_PFX_UNITS; ++u) {
        unsigned g = __atomic_load_n(&sc_pfx_routes[u].challenge_route, __ATOMIC_SEQ_CST) & ~SC_PFX_MODE_MASK;
        unsigned st = __atomic_load_n(&sc_pfx_ch_state[u], __ATOMIC_SEQ_CST);
        if (!g) continue;
        if ((st == (g | SC_PFX_CH_A) && __atomic_load_n(&sc_pfx_ch_owner[u], __ATOMIC_SEQ_CST) == owner) ||
            __atomic_load_n(&sc_pfx_routes[u].challenge_owner, __ATOMIC_SEQ_CST) == owner)
            sc_pfx_post_stage(u, owner, g, SC_PFX_CH_CANCEL);
    }
    return sc_pfx_post_mix(owner, handler, bits);
}

/* ---- Desired state: applying (under the gate) ---------------------------- */
static inline void sc_pfx_apply_mix(void *owner, void *handler, unsigned bits, const struct sc_pfx_native *n) {
    struct sc_pfx_route *live = NULL;
    if (sc_pfx_names_any(owner)) {
        int active = n && n->carrier_active && n->carrier_active(owner);
        live = sc_pfx_mix_event(owner, handler, sc_pfx_float(bits), active);
    }
    if (handler && n && n->stock_mix) n->stock_mix(handler, live ? sc_pfx_bits(1.0f) : bits);
    sc_pfx_unity_check(live, n);
}
static inline void sc_pfx_apply_claim(void *owner, void *handler, unsigned unit, unsigned gen,
                                      const struct sc_pfx_native *n) {
    struct sc_pfx_route *r = &sc_pfx_routes[unit];
    if ((__atomic_load_n(&r->route, __ATOMIC_ACQUIRE) & ~SC_PFX_MODE_MASK) != gen) return; /* re-armed: void */
    void *carrier = n && n->carrier ? n->carrier(owner) : NULL, *a = NULL, *b = NULL;
    if (carrier && n->inputs) n->inputs(owner, &a, &b);
    unsigned time = sc_pfx_bits(n && n->rate ? n->rate(owner) : 0.5f);
    unsigned bands = sc_pfx_bits(n && n->bands ? n->bands(owner) : 0.5f);
    sc_pfx_claim_with(unit, owner, handler, carrier, a, b, time, bands, n);
}
/* Apply everything left: handshake stages, then per owner its intent and its
 * latest Mix (in that order, which reproduces every order they can have
 * arrived in: a claim is followed by its activation Mix, a Type change gives
 * the stock Mix back before the latest Mix reaches stock). Bounded: one pass
 * over SC_PFX_UNITS stages and SC_PFX_WANTS slots. */
static inline void sc_pfx_drain(const struct sc_pfx_native *n) {
    if (!__atomic_exchange_n(&sc_pfx_pending, 0, __ATOMIC_SEQ_CST)) return;
    for (unsigned u = 0; u < SC_PFX_UNITS; ++u) {
        unsigned st = __atomic_load_n(&sc_pfx_ch_state[u], __ATOMIC_SEQ_CST);
        if (!st) continue;
        void *owner = __atomic_load_n(&sc_pfx_ch_owner[u], __ATOMIC_SEQ_CST);
        struct sc_pfx_route *r = &sc_pfx_routes[u];
        unsigned cr = __atomic_load_n(&r->challenge_route, __ATOMIC_SEQ_CST);
        int open = cr && cr == __atomic_load_n(&r->route, __ATOMIC_ACQUIRE) && (cr & ~SC_PFX_MODE_MASK) == (st & ~SC_PFX_MODE_MASK);
        if ((st & SC_PFX_MODE_MASK) == SC_PFX_CH_A && open) __atomic_store_n(&r->challenge_owner, owner, __ATOMIC_RELEASE);
        else if ((st & SC_PFX_MODE_MASK) == SC_PFX_CH_CANCEL && __atomic_load_n(&r->challenge_owner, __ATOMIC_ACQUIRE) == owner)
            __atomic_store_n(&r->challenge_owner, NULL, __ATOMIC_RELEASE);
        else if ((st & SC_PFX_MODE_MASK) == SC_PFX_CH_DONE && open) __atomic_store_n(&r->challenge_route, 0, __ATOMIC_RELEASE);
        __atomic_compare_exchange_n(&sc_pfx_ch_state[u], &st, 0, 0, __ATOMIC_SEQ_CST, __ATOMIC_SEQ_CST);
    }
    for (unsigned i = 0; i < SC_PFX_WANTS; ++i) {
        struct sc_pfx_want *w = &sc_pfx_wants[i];
        void *owner = __atomic_load_n(&w->owner, __ATOMIC_ACQUIRE);
        if (!owner || !__atomic_load_n(&w->flags, __ATOMIC_SEQ_CST)) continue;
        __atomic_store_n(&w->applying, 1, __ATOMIC_SEQ_CST);
        unsigned f = __atomic_exchange_n(&w->flags, 0, __ATOMIC_SEQ_CST);
        void *handler = __atomic_load_n(&w->handler, __ATOMIC_SEQ_CST);
        if (f & SC_PFX_WANT_INTENT) {
            unsigned it = __atomic_load_n(&w->intent, __ATOMIC_SEQ_CST);
            if (it == SC_PFX_INTENT_LEFT) {
                sc_pfx_restore_owner(owner, n);
                sc_pfx_unbind_owner(owner);
            } else if ((it & SC_PFX_MODE_MASK) && (it & SC_PFX_MODE_MASK) <= SC_PFX_UNITS) {
                sc_pfx_apply_claim(owner, handler, (it & SC_PFX_MODE_MASK) - 1, it & ~SC_PFX_MODE_MASK, n);
            }
        }
        if (f & SC_PFX_WANT_MIX) sc_pfx_apply_mix(owner, handler, __atomic_load_n(&w->mix, __ATOMIC_SEQ_CST), n);
        __atomic_store_n(&w->applying, 0, __ATOMIC_SEQ_CST);
    }
}
/* Let the gate go, applying what was left first; if more was left meanwhile
 * (its poster found the gate busy), take it again and apply it, at most
 * SC_PFX_RELEASE_ROUNDS times. What is left after that waits, `sc_pfx_pending`
 * set, for the next holder, which applies it before it renders or acts. */
#define SC_PFX_RELEASE_ROUNDS 4
static inline void sc_pfx_gate_release_drain(unsigned who, const struct sc_pfx_native *n) {
    for (unsigned round = 1;; ++round) {
        sc_pfx_drain(n);
        __atomic_store_n(&sc_pfx_gate, SC_PFX_FREE, __ATOMIC_SEQ_CST);
        if (round >= SC_PFX_RELEASE_ROUNDS || !__atomic_load_n(&sc_pfx_pending, __ATOMIC_SEQ_CST) ||
            !sc_pfx_gate_take(who)) return;
    }
}
static inline void sc_pfx_gate_release(void) {
    __atomic_store_n(&sc_pfx_gate, SC_PFX_FREE, __ATOMIC_SEQ_CST);
}
/* After recording: one more try. Either it succeeds and applies what was
 * recorded now, or the gate is held, and its holder looks at `sc_pfx_pending`
 * after letting go (sequentially consistent: the record precedes this try,
 * the holder's release precedes its look), so nothing is left behind unless
 * that holder has used its SC_PFX_RELEASE_ROUNDS. */
static inline void sc_pfx_posted_try(const struct sc_pfx_native *n) {
    if (sc_pfx_gate_take(SC_PFX_CTRL)) sc_pfx_gate_release_drain(SC_PFX_CTRL, n);
}

/* Control hook, the stock MIX dispatcher. Never waits. Returns:
 *  SC_PFX_MIX_CONSUMED   drop the event: a challenge, or the gate was busy and
 *                        the value is recorded (the next holder applies it);
 *  SC_PFX_MIX_STOCK      forward unchanged (no owner; no desired-state slot);
 *  SC_PFX_MIX_BYPASS     forward unchanged, then sc_pfx_mix_forwarded (PX does
 *                        not involve the owner: the announced stock path);
 *  SC_PFX_MIX_UNITY_HELD / SC_PFX_MIX_STOCK_HELD  forward unity / unchanged
 *                        under the gate, then sc_pfx_mix_forwarded.
 * Every lookup of the owner happens under the gate. */
static inline int sc_pfx_mix_dispatch(void *owner, void *handler, float value,
                                      const struct sc_pfx_native *n, struct sc_pfx_route **live) {
    *live = NULL;
    if (!owner) return SC_PFX_MIX_STOCK;
    n = sc_pfx_native_for(n);
    __atomic_fetch_add(&sc_pfx_bypass, 1, __ATOMIC_SEQ_CST);
    if (!sc_pfx_involved(owner)) return SC_PFX_MIX_BYPASS;
    __atomic_fetch_sub(&sc_pfx_bypass, 1, __ATOMIC_SEQ_CST);
    if (!sc_pfx_gate_take(SC_PFX_CTRL)) {
        if (!sc_pfx_defer_mix(owner, handler, sc_pfx_bits(value))) return SC_PFX_MIX_STOCK;
        sc_pfx_posted_try(n);
        return SC_PFX_MIX_CONSUMED;
    }
    sc_pfx_drain(n);
    unsigned claimed;
    if (sc_pfx_challenge_match(owner, value, &claimed)) {
        if (claimed < SC_PFX_UNITS) {
            unsigned gen = __atomic_load_n(&sc_pfx_routes[claimed].route, __ATOMIC_ACQUIRE) & ~SC_PFX_MODE_MASK;
            sc_pfx_apply_claim(owner, handler, claimed, gen, n);
        }
        sc_pfx_gate_release_drain(SC_PFX_CTRL, n);
        return SC_PFX_MIX_CONSUMED;
    }
    /* No route names the owner: forwarded under the gate all the same, so a
     * claim of this owner on another thread cannot slip in before it lands. */
    if (!sc_pfx_names_any(owner)) { SC_PFX_TRACE_MIX(owner, sc_pfx_bits(value)); return SC_PFX_MIX_STOCK_HELD; }
    int active = n && n->carrier_active && n->carrier_active(owner);
    *live = sc_pfx_mix_event(owner, handler, value, active);
    return *live ? SC_PFX_MIX_UNITY_HELD : SC_PFX_MIX_STOCK_HELD;
}
/* After forwarding a *_HELD or BYPASS decision: post-check, let go. */
static inline void sc_pfx_mix_forwarded(struct sc_pfx_route *live, int forward, const struct sc_pfx_native *n) {
    if (forward == SC_PFX_MIX_BYPASS) { __atomic_fetch_sub(&sc_pfx_bypass, 1, __ATOMIC_SEQ_CST); return; }
    if (forward != SC_PFX_MIX_UNITY_HELD && forward != SC_PFX_MIX_STOCK_HELD) return;
    n = sc_pfx_native_for(n);
    sc_pfx_unity_check(live, n);
    sc_pfx_gate_release_drain(SC_PFX_CTRL, n);
}

/* Control hook, native Type change/switch on `owner`, before stock switches
 * the effect: the stock effect gets its Mix back and the owner's routes are
 * unbound. Never waits. With the gate busy, the part that cannot wait is done
 * at once, lock-free: the owner's routes are unbound (no holder makes them
 * live again: one applying this owner's Mix sees them unbound, or its
 * post-check gives the Mix back), and the stock Mix is given back exactly
 * once, by whoever wins `native_override` 1 -> 2, with the owner's latest Mix
 * if one is still recorded. The new stock effect never renders at unity. No
 * other stock call is made here: a recorded Mix that no give-back carried
 * stays recorded (stock is not at unity then), and the unbinding of every
 * alias is recorded as the owner's intent. */
static inline void sc_pfx_type_change(void *owner, const struct sc_pfx_native *n) {
    if (!owner || !sc_pfx_involved(owner)) return;
    n = sc_pfx_native_for(n);
    if (sc_pfx_gate_take(SC_PFX_CTRL)) {
        sc_pfx_drain(n);
        sc_pfx_restore_owner(owner, n);
        sc_pfx_unbind_owner(owner);
        sc_pfx_gate_release_drain(SC_PFX_CTRL, n);
        return;
    }
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i)
        if (__atomic_load_n(&sc_pfx_routes[i].owner, __ATOMIC_SEQ_CST) == owner)
            __atomic_store_n(&sc_pfx_routes[i].bound, 0, __ATOMIC_SEQ_CST);
    struct sc_pfx_want *w = sc_pfx_want_find(owner);
    int pending_mix = w && (__atomic_fetch_and(&w->flags, ~(unsigned)SC_PFX_WANT_MIX, __ATOMIC_SEQ_CST) & SC_PFX_WANT_MIX);
    unsigned latest = pending_mix ? __atomic_load_n(&w->mix, __ATOMIC_SEQ_CST) : 0;
    int gave_back = 0;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (__atomic_load_n(&r->native_owner, __ATOMIC_SEQ_CST) != owner) continue;
        if (pending_mix) __atomic_store_n(&r->mix, latest, __ATOMIC_SEQ_CST);
        gave_back |= sc_pfx_restore(r, n);
    }
    /* Not carried by a give-back: record it again for the next holder. */
    if (pending_mix && !gave_back) sc_pfx_post_mix(owner, __atomic_load_n(&w->handler, __ATOMIC_SEQ_CST), latest);
    sc_pfx_post_intent(owner, NULL, SC_PFX_INTENT_LEFT);
    sc_pfx_posted_try(n);
}

/* Owner destruction, on a non-real-time thread (it may wait; the render
 * threads never run it): nothing is restored (the stock object is gone). It
 * raises `sc_pfx_destroying`, so no hook or block takes the gate meanwhile,
 * waits for the one holder in flight, applies what was left, and forgets the
 * owner's routes, challenge words, handshake stages and desired-state slot
 * under the gate before it returns: no block, hook or later claim can still
 * use the owner, because none holds the gate and none takes it before it
 * returns. There is no deadline: if a holder stalls inside its bounded
 * section, this waits until it has left, reporting once per
 * SC_PFX_DEADLINE_NS (`sc_pfx_slow_destroys`); Engine frees the owner only
 * after it returns. Engine runs it on its main thread at quit (sandbox
 * evidence), never on a render thread. */
static inline void sc_pfx_forget_slots(void *owner) {
    for (unsigned u = 0; u < SC_PFX_UNITS; ++u)
        if (__atomic_load_n(&sc_pfx_ch_owner[u], __ATOMIC_SEQ_CST) == owner) {
            __atomic_store_n(&sc_pfx_ch_state[u], 0, __ATOMIC_SEQ_CST);
            __atomic_store_n(&sc_pfx_ch_owner[u], NULL, __ATOMIC_SEQ_CST);
        }
    struct sc_pfx_want *w = sc_pfx_want_find(owner);
    if (w) {
        __atomic_store_n(&w->flags, 0, __ATOMIC_SEQ_CST);
        __atomic_store_n(&w->handler, NULL, __ATOMIC_SEQ_CST);
        __atomic_store_n(&w->owner, NULL, __ATOMIC_SEQ_CST);
    }
}
static inline void sc_pfx_forget_owner(void *owner) {
    if (!owner) return;
    const struct sc_pfx_native *n = sc_pfx_native_for(NULL);
    __atomic_fetch_add(&sc_pfx_destroying, 1, __ATOMIC_SEQ_CST);
    struct sc_pfx_wait wait = { 0, 0 };
    unsigned seconds = 0;
    while (!sc_pfx_gate_take(SC_PFX_DESTROYER))
        if (SC_PFX_WAIT_STEP(&wait)) {
            __atomic_fetch_add(&sc_pfx_slow_destroys, 1, __ATOMIC_SEQ_CST);
            SC_PFX_DESTROY_SLOW(owner, ++seconds);
            wait.spins = 256; /* the next step starts the next interval */
        }
    sc_pfx_drain(n);
    sc_pfx_forget_seq(owner);
    sc_pfx_forget_slots(owner);
    __atomic_fetch_sub(&sc_pfx_destroying, 1, __ATOMIC_SEQ_CST);
    sc_pfx_gate_release_drain(SC_PFX_CTRL, n);
}

/* Audio callback of `effect`, start of a block: try the gate once (never
 * wait), apply what was left, give back pending stock Mix restorations of
 * this carrier, and decide. The returned route renders PX when
 * `render_override` is 1, stock at the user's Mix when 0; NULL without
 * *hold: stock. In all three the gate stays held until sc_pfx_audio_end().
 * NULL with *hold: the gate is busy, a destruction waits for it, or the state
 * is ambiguous; the gate is not held, leave the block dry (never stock at
 * unity). */
static inline struct sc_pfx_route *sc_pfx_audio_begin(void *effect, void *buffers, unsigned *mode, int *hold,
                                                      const struct sc_pfx_native *n) {
    *hold = 0;
    *mode = 0;
    if (!sc_pfx_gate_take(SC_PFX_AUDIO)) { *hold = 1; return NULL; }
    n = sc_pfx_native_for(n);
    sc_pfx_drain(n);
    sc_pfx_restore_pending(effect, n);
    struct sc_pfx_route *found = NULL;
    unsigned generation = 0, candidates = 0, unity = 0, found_unity = 0;
    for (unsigned i = 0; effect && i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (__atomic_load_n(&r->effect, __ATOMIC_ACQUIRE) != effect) continue;
        unsigned held = __atomic_load_n(&r->native_override, __ATOMIC_ACQUIRE);
        unity += held;
        /* Live, decided from one load of the route word: the poll worker may
         * re-arm it at any time; the mode rendered is the one tested. */
        unsigned route = __atomic_load_n(&r->route, __ATOMIC_ACQUIRE);
        unsigned bound = __atomic_load_n(&r->bound, __ATOMIC_ACQUIRE);
        if (!(route & SC_PFX_MODE_MASK) || !bound || ((bound ^ route) & ~SC_PFX_MODE_MASK)) continue;
        if (buffers && __atomic_load_n(&r->input_a, __ATOMIC_ACQUIRE) != buffers &&
            __atomic_load_n(&r->input_b, __ATOMIC_ACQUIRE) != buffers) continue;
        ++candidates; found = r; found_unity = held;
        generation = route;
    }
    if (candidates > 1 || (!found && unity) || (found && !found_unity && unity)) {
        sc_pfx_gate_release_drain(SC_PFX_AUDIO, n);
        *hold = 1;
        return NULL;
    }
    if (found) {
        found->render_override = found_unity;
        *mode = generation & SC_PFX_MODE_MASK;
        found->render_epoch = generation & ~SC_PFX_MODE_MASK;
    }
    return found;
}
static inline void sc_pfx_audio_end(const struct sc_pfx_native *n) {
    sc_pfx_gate_release_drain(SC_PFX_AUDIO, sc_pfx_native_for(n));
}
#endif
