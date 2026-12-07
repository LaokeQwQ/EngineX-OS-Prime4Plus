/* Bounded, nonblocking selector routes. Control/event writers publish only
 * atomic words; an audio callback exclusively owns its DSP bank via one CAS.
 * An absent/ambiguous/stale binding always leaves the carrier untouched. */
#ifndef SC_FX_SELECTOR_H
#define SC_FX_SELECTOR_H
#include "pioneer_fx.h"
#define SC_PFX_UNITS 2
struct sc_pfx_route {
    unsigned route, bound, busy;
    void *owner, *effect;
    void *input_a, *input_b;
    void *challenge_owner;
    unsigned challenge_a, challenge_b, challenge_route;
    void *native_owner, *mix_handler;
    unsigned native_override, restore_mix;
    unsigned mix, parameter, time;
    void *audio_effect;
    unsigned reset_epoch, audio_reset;
    unsigned audio_epoch, render_epoch; /* audio owner only */
    struct sc_pfx_instance dsp;
    struct sc_pfx_ms ms;
};
#ifdef SC_PFX_ROUTES_DYNAMIC
static struct sc_pfx_route *sc_pfx_routes;
static inline struct sc_pfx_route *sc_pfx_routes_ptr(void) {
    return __atomic_load_n(&sc_pfx_routes, __ATOMIC_ACQUIRE);
}
#else
static struct sc_pfx_route sc_pfx_routes[SC_PFX_UNITS];
static inline struct sc_pfx_route *sc_pfx_routes_ptr(void) { return sc_pfx_routes; }
#endif
static inline int sc_pfx_bind(unsigned unit, void *owner, void *effect);
static inline unsigned sc_pfx_bits(float f) { unsigned n; memcpy(&n, &f, 4); return n; }
static inline float sc_pfx_float(unsigned n) { float f; memcpy(&f, &n, 4); return f; }

#define SC_PFX_MODE_MASK 15u
#define SC_PFX_GEN_STEP  16u
static inline int sc_pfx_valid_beat_mode(unsigned mode) {
    return mode <= (unsigned)SC_PFX_MAX_MODE && mode != (unsigned)SC_PFX_FILTER;
}

static inline void sc_pfx_select(unsigned unit, unsigned mode) {
    struct sc_pfx_route *routes = sc_pfx_routes_ptr();
    if (!routes || unit >= SC_PFX_UNITS || !sc_pfx_valid_beat_mode(mode)) return;
    struct sc_pfx_route *r = &routes[unit];
    unsigned old = __atomic_load_n(&r->route, __ATOMIC_RELAXED);
    unsigned bound = __atomic_load_n(&r->bound, __ATOMIC_ACQUIRE);
    if ((old & SC_PFX_MODE_MASK) && mode && bound && ((bound ^ old) & ~SC_PFX_MODE_MASK) == 0) {
        __atomic_store_n(&r->route, (old & ~SC_PFX_MODE_MASK) | mode, __ATOMIC_RELEASE);
        return; /* Same proven carrier: one atomic mode change, no stock gap. */
    }
    unsigned next = ((old + SC_PFX_GEN_STEP) & ~SC_PFX_MODE_MASK) | mode;
    __atomic_store_n(&r->route, next, __ATOMIC_RELEASE);
}

static inline int sc_pfx_arm(unsigned unit, unsigned mode, unsigned a, unsigned b) {
    struct sc_pfx_route *routes = sc_pfx_routes_ptr();
    if (!routes || unit >= SC_PFX_UNITS || !sc_pfx_valid_beat_mode(mode)) return 0;
    struct sc_pfx_route *r = &routes[unit];
    unsigned old = __atomic_load_n(&r->route, __ATOMIC_ACQUIRE);
    unsigned bound = __atomic_load_n(&r->bound, __ATOMIC_ACQUIRE);
    if (mode && (old & SC_PFX_MODE_MASK) && bound && ((bound ^ old) & ~SC_PFX_MODE_MASK) == 0) {
        sc_pfx_select(unit, mode);
        return 1;
    }
    if (__atomic_load_n(&r->native_override, __ATOMIC_ACQUIRE))
        __atomic_store_n(&r->restore_mix, 1, __ATOMIC_RELEASE);
    __atomic_store_n(&r->challenge_route, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&r->owner, NULL, __ATOMIC_RELEASE);
    __atomic_store_n(&r->bound, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&r->challenge_a, a, __ATOMIC_RELAXED);
    __atomic_store_n(&r->challenge_b, b, __ATOMIC_RELAXED);
    __atomic_store_n(&r->challenge_owner, NULL, __ATOMIC_RELAXED);
    sc_pfx_select(unit, mode);
    if (mode) __atomic_store_n(&r->challenge_route, __atomic_load_n(&r->route, __ATOMIC_ACQUIRE), __ATOMIC_RELEASE);
    return 0;
}

/* Two exact float challenges below a MIDI detent identify a unit's native
 * ChannelDJFx owner. Both must arrive on the same owner in the same generation.
 * Consumed messages never reach stock Mix, so the handshake cannot duck audio. */
static inline int sc_pfx_challenge(void *owner, float value) {
    struct sc_pfx_route *routes = sc_pfx_routes_ptr();
    if (!routes || !owner) return 0;
    unsigned bits = sc_pfx_bits(value);
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &routes[i];
        unsigned generation = __atomic_load_n(&r->challenge_route, __ATOMIC_ACQUIRE);
        if (!generation || generation != __atomic_load_n(&r->route, __ATOMIC_ACQUIRE)) continue;
        if (bits == __atomic_load_n(&r->challenge_a, __ATOMIC_RELAXED)) {
            __atomic_store_n(&r->challenge_owner, owner, __ATOMIC_RELEASE);
            return 1;
        }
        if (bits == __atomic_load_n(&r->challenge_b, __ATOMIC_RELAXED)) {
            void *first = __atomic_load_n(&r->challenge_owner, __ATOMIC_ACQUIRE);
            if (first == owner) {
                __atomic_store_n(&r->owner, owner, __ATOMIC_RELEASE);
                __atomic_store_n(&r->challenge_route, 0, __ATOMIC_RELEASE);
            }
            return 1; /* An out-of-order challenge also must not touch stock Mix. */
        }
        if (__atomic_load_n(&r->challenge_owner, __ATOMIC_ACQUIRE) == owner)
            __atomic_store_n(&r->challenge_owner, NULL, __ATOMIC_RELEASE);
    }
    return 0;
}

static inline int sc_pfx_bind_context(void *owner, void *effect) {
    struct sc_pfx_route *routes = sc_pfx_routes_ptr();
    if (!routes || !owner || !effect) return 0;
    unsigned found = SC_PFX_UNITS;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &routes[i];
        if (__atomic_load_n(&r->owner, __ATOMIC_ACQUIRE) != owner ||
            !(__atomic_load_n(&r->route, __ATOMIC_ACQUIRE) & SC_PFX_MODE_MASK)) continue;
        if (found != SC_PFX_UNITS) return 0;
        found = i;
    }
    return found != SC_PFX_UNITS && sc_pfx_bind(found, owner, effect);
}

static inline int sc_pfx_bind(unsigned unit, void *owner, void *effect) {
    struct sc_pfx_route *routes = sc_pfx_routes_ptr();
    if (!routes || unit >= SC_PFX_UNITS || !owner || !effect) return 0;
    struct sc_pfx_route *r = &routes[unit];
    unsigned route = __atomic_load_n(&r->route, __ATOMIC_ACQUIRE);
    if (!(route & SC_PFX_MODE_MASK)) return 0;
    unsigned bound = __atomic_load_n(&r->bound, __ATOMIC_ACQUIRE);
    if (bound && !((bound ^ route) & ~SC_PFX_MODE_MASK) &&
        __atomic_load_n(&r->owner, __ATOMIC_ACQUIRE) == owner &&
        __atomic_load_n(&r->effect, __ATOMIC_ACQUIRE) == effect) return 1;
    __atomic_store_n(&r->bound, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&r->owner, owner, __ATOMIC_RELAXED);
    __atomic_store_n(&r->effect, effect, __ATOMIC_RELAXED);
    __atomic_store_n(&r->bound, route, __ATOMIC_RELEASE);
    return 1;
}

static inline void sc_pfx_unbind_owner(void *owner) {
    struct sc_pfx_route *routes = sc_pfx_routes_ptr();
    if (!routes || !owner) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i)
        if (__atomic_load_n(&routes[i].owner, __ATOMIC_ACQUIRE) == owner) {
            __atomic_store_n(&routes[i].bound, 0, __ATOMIC_RELEASE);
            __atomic_store_n(&routes[i].owner, NULL, __ATOMIC_RELEASE);
        }
}

static inline void sc_pfx_forget_owner(void *owner) {
    struct sc_pfx_route *routes = sc_pfx_routes_ptr();
    if (!routes || !owner) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &routes[i];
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
            __atomic_store_n(&r->challenge_route, 0, __ATOMIC_RELEASE);
        }
        if (__atomic_load_n(&r->challenge_owner, __ATOMIC_ACQUIRE) == owner)
            __atomic_store_n(&r->challenge_owner, NULL, __ATOMIC_RELEASE);
    }
}

/* Event thread: a later render starts with fresh delay/roll state after off/on. */
static inline void sc_pfx_reset_owner(void *owner) {
    struct sc_pfx_route *routes = sc_pfx_routes_ptr();
    if (!routes || !owner) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i)
        if (__atomic_load_n(&routes[i].owner, __ATOMIC_ACQUIRE) == owner)
            __atomic_fetch_add(&routes[i].reset_epoch, 1, __ATOMIC_RELEASE);
}

static inline void sc_pfx_activate(struct sc_pfx_route *r) {
    __atomic_store_n(&r->restore_mix, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&r->native_override, 1, __ATOMIC_RELEASE);
}

static inline void sc_pfx_control(void *owner, unsigned kind, float value) {
    struct sc_pfx_route *routes = sc_pfx_routes_ptr();
    if (!routes || !owner || !(value >= 0 && value <= 1)) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &routes[i];
        if (__atomic_load_n(&r->owner, __ATOMIC_ACQUIRE) != owner) continue;
        unsigned *p = kind == 0 ? &r->mix : (kind == 1 ? &r->parameter : &r->time);
        __atomic_store_n(p, sc_pfx_bits(value), __ATOMIC_RELEASE);
    }
}

static inline struct sc_pfx_route *sc_pfx_enter_input(void *effect, void *buffers, unsigned *mode) {
    struct sc_pfx_route *routes = sc_pfx_routes_ptr();
    if (!routes || !effect) return NULL;
    struct sc_pfx_route *found = NULL;
    unsigned generation = 0;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &routes[i];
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
#endif
