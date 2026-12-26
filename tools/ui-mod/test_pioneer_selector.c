/* Native build host: gcc -std=c11 -O2 -Wall -Wextra -Werror -pthread
 * tools/ui-mod/test_pioneer_selector.c -lm -o out/test_pioneer_selector
 * Repeat with -fsanitize=address,undefined and -fsanitize=thread. */
#define _GNU_SOURCE
#include <math.h>
#include <stddef.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sched.h>
#if !defined(__SANITIZE_THREAD__)
#include <ucontext.h>
#endif
/* Interleaving explorer: every atomic operation of the selector protocol is a
 * scheduling point (a no-op unless the explorer runs). */
static void (*tm_yield_hook)(const volatile void *addr);
static void (*tm_block_hook)(void) __attribute__((unused)); /* a control wait in a header without a deadline (e6ea0a58d) */
struct sc_pfx_wait;
static int (*tm_wait_hook)(struct sc_pfx_wait *w); /* one bounded-wait step; 1 = deadline passed */
#define SC_PFX_WAIT_STEP(w) (tm_wait_hook ? tm_wait_hook(w) : sc_pfx_wait_default(w))
#define SC_PFX_SPIN_PAUSE() (tm_block_hook ? tm_block_hook() : (void)0)          /* 16179bc94 */
#define SC_PFX_EVENT_WAIT(spins) ((void)(spins), tm_block_hook ? tm_block_hook() : sched_yield())
#define TM_YIELD(p) (tm_yield_hook ? tm_yield_hook((const volatile void *)(p)) : (void)0)
static void tm_trace_mix(const void *owner, unsigned bits); /* the selector accepted a user Mix value */
#define SC_PFX_TRACE_MIX(owner, bits) tm_trace_mix((owner), (bits))
static unsigned long tm_slow_logs; /* a destruction reported waiting for a stalled holder */
#define SC_PFX_DESTROY_SLOW(owner, seconds) ((void)(owner), (void)(seconds), ++tm_slow_logs)
#define __atomic_load_n(p, m) (TM_YIELD(p), __atomic_load_n(p, m))
#define __atomic_store_n(p, v, m) (TM_YIELD(p), __atomic_store_n(p, v, m))
#define __atomic_exchange_n(p, v, m) (TM_YIELD(p), __atomic_exchange_n(p, v, m))
#define __atomic_compare_exchange_n(p, e, d, w, s, f) (TM_YIELD(p), __atomic_compare_exchange_n(p, e, d, w, s, f))
#define __atomic_fetch_add(p, v, m) (TM_YIELD(p), __atomic_fetch_add(p, v, m))
#define __atomic_fetch_sub(p, v, m) (TM_YIELD(p), __atomic_fetch_sub(p, v, m))
#define __atomic_fetch_or(p, v, m) (TM_YIELD(p), __atomic_fetch_or(p, v, m))
#define __atomic_fetch_and(p, v, m) (TM_YIELD(p), __atomic_fetch_and(p, v, m))
#include "fx_selector.h"

static int failures;
#define CHECK(x) do { if (!(x)) { fprintf(stderr, "%d: %s\n", __LINE__, #x); ++failures; } } while (0)
#include "test_fx_memory.h"
static struct sc_pfx_instance fx[3];
static float fixture(unsigned n) { return 0.2f * sinf((float)n * 0.027f); }

/* Stand-in for the ordinary worker between callback blocks. */
static int prepared_process(struct sc_pfx_instance *s, float *l, float *r, unsigned frames,
                            int mode, float time, float param, float wet) {
    sc_pfx_instance_prepare(s);
    return sc_pfx_process(s, l, r, frames, mode, time, param, wet);
}

static double render(int mode, float time, float param, float wet) {
    fresh_instance(&fx[0]);
    double signature = 0;
    for (unsigned n = 0; n < 96000; n += 128) {
        float l[128], r[128], dl[128], dr[128];
        for (unsigned i = 0; i < 128; ++i) {
            dl[i] = l[i] = fixture(n + i);
            dr[i] = r[i] = fixture(n + i + 12);
        }
        prepared_process(&fx[0], l, r, 128, mode, time, param, wet);
        if (wet == 0) {
            CHECK(!memcmp(l, dl, sizeof l)); CHECK(!memcmp(r, dr, sizeof r));
        }
        for (unsigned i = 0; i < 128; ++i) {
            CHECK(isfinite(l[i]) && isfinite(r[i]));
            CHECK(fabsf(l[i]) <= 4 && fabsf(r[i]) <= 4);
            signature += (double)(l[i] * l[i] + r[i] * r[i]);
        }
    }
    return signature;
}

static void test_modes(void) {
    const float values[] = {0, 0.3f, 1};
    static const int beat_modes[] = {
        SC_PFX_SPIRAL, SC_PFX_PITCH_ECHO, SC_PFX_SLIP_ROLL, SC_PFX_DUB_ECHO,
        SC_PFX_SPACE, SC_PFX_FLANGER, SC_PFX_CRUSH, SC_PFX_LOW_CUT_ECHO,
        SC_PFX_MOBIUS_SAW, SC_PFX_PITCH
    };
    for (unsigned mi = 0; mi < sizeof beat_modes / sizeof *beat_modes; ++mi) {
        int mode = beat_modes[mi];
        for (unsigned t = 0; t < 3; ++t)
            for (unsigned p = 0; p < 3; ++p)
                for (unsigned w = 0; w < 3; ++w)
                    render(mode, values[t], values[p], values[w]);
        double a = render(mode, 0.1f, 0.2f, 1);
        double b = render(mode, 0.9f, 0.2f, 1);
        double c = render(mode, 0.1f, 0.8f, 1);
        CHECK(fabs(a - b) > 0.001);
        /* Slip Roll has no character/feedback parameter in the existing DSP. */
        if (mode != SC_PFX_SLIP_ROLL) CHECK(fabs(a - c) > 0.001);
        else CHECK(a == c);
    }
    /* Literal bypass includes signed zeros and invalid source samples. */
    fresh_instance(&fx[0]);
    float l[] = {-0.0f, NAN, INFINITY, -INFINITY}, r[4], original[4];
    memcpy(r, l, sizeof l); memcpy(original, l, sizeof l);
    prepared_process(&fx[0], l, r, 4, 3, NAN, INFINITY, 0);
    CHECK(!memcmp(l, original, sizeof l) && !memcmp(r, original, sizeof r));
}

/* #518: on a Beat FX unit (beat_fx) Space plays its wash alone; every other mode, and Space on a Color FX knob, keeps
 * its samples. Switching between modes stays free of steps with the flag on, and Wet 0 stays a literal bypass. */
static void test_space_beat_fx(void) {
    for (int mode = 1; mode <= SC_PFX_FLANGER; ++mode) {
        double track = 0, dry2 = 0;
        int same = 1;
        fresh_instance(&fx[0]); fresh_instance(&fx[1]);
        fx[1].beat_fx = 1;
        for (unsigned n = 0; n < 96000; n += 128) {
            float l[2][128], r[2][128];
            for (unsigned i = 0; i < 128; ++i) { l[0][i] = l[1][i] = fixture(n + i); r[0][i] = r[1][i] = fixture(n + i + 12); }
            for (unsigned k = 0; k < 2; ++k) prepared_process(&fx[k], l[k], r[k], 128, mode, 0.5f, 0.5f, 1);
            same &= !memcmp(l[0], l[1], sizeof l[0]) && !memcmp(r[0], r[1], sizeof r[0]);
            /* before the first tap (2160 samples) only the dry can be in the output */
            if (n >= 512 && n < 2048)
                for (unsigned i = 0; i < 128; ++i) { track += fabs(l[1][i]); dry2 += fabs(fixture(n + i)); }
            for (unsigned i = 0; i < 128; ++i) CHECK(isfinite(l[1][i]) && fabsf(l[1][i]) <= 1.5f);
        }
        CHECK(same == (mode != SC_PFX_SPACE));
        if (mode == SC_PFX_SPACE) CHECK(track < 0.12 * dry2); /* what is left is Wet's own 5 ms rise */
        sc_pfx_instance_reset(&fx[1]);
        CHECK(fx[1].beat_fx == 1);
    }
    fresh_instance(&fx[0]);
    fx[0].beat_fx = 1;
    float previous = 0;
    for (unsigned block = 0; block < 1500; ++block) { /* into, out of and through Space, one switch every 60 blocks */
        float l[128], r[128];
        for (unsigned i = 0; i < 128; ++i) l[i] = r[i] = 0.1f;
        prepared_process(&fx[0], l, r, 128, (block / 60) & 1 ? SC_PFX_SPACE : 1 + (int)((block / 120) % 4), 0.5f, 0.5f, 0.7f);
        if (block > 10) CHECK(fabsf(l[0] - previous) < 0.02f);
        for (unsigned i = 1; i < 128; ++i) if (block > 10) CHECK(fabsf(l[i] - l[i - 1]) < 0.02f);
        previous = l[127];
    }
    float l[128], r[128], keep[128];
    for (unsigned n = 0; n < 48000; n += 128) {
        for (unsigned i = 0; i < 128; ++i) keep[i] = l[i] = r[i] = fixture(n + i);
        prepared_process(&fx[0], l, r, 128, SC_PFX_SPACE, 0.5f, 0.5f, 0);
    }
    CHECK(!memcmp(l, keep, sizeof l) && !memcmp(r, keep, sizeof r));
}

static void test_switch(void) {
    fresh_instance(&fx[0]);
    float previous = 0;
    for (unsigned block = 0; block < 500; ++block) {
        float l[128], r[128];
        for (unsigned i = 0; i < 128; ++i) l[i] = r[i] = 0.1f;
        int mode = block < 200 ? 1 : 1 + (int)((block / 4) % 5);
        prepared_process(&fx[0], l, r, 128, mode, 0.3f, 0.5f, 0.7f);
        if (block > 10) CHECK(fabsf(l[0] - previous) < 0.02f);
        previous = l[127];
    }
}

static void test_roll_time_increase(void) {
    fresh_instance(&fx[0]);
    for (unsigned block = 0; block < 1000; ++block) {
        float l[128], r[128];
        for (unsigned i = 0; i < 128; ++i) l[i] = r[i] = 0.1f;
        prepared_process(&fx[0], l, r, 128, SC_PFX_SLIP_ROLL, block < 500 ? 0.1f : 1.0f, 0.5f, 1.0f);
        for (unsigned i = 0; i < 128; ++i) CHECK(l[i] > 0.09f && r[i] > 0.09f);
    }
    sc_pfx_instance_reset(&fx[0]);
    for (unsigned block = 0; block < 400; ++block) {
        float l[128] = {0}, r[128] = {0};
        prepared_process(&fx[0], l, r, 128, SC_PFX_SPACE, 0.5f, 0.5f, 1.0f);
        for (unsigned i = 0; i < 128; ++i) CHECK(l[i] == 0 && r[i] == 0);
    }
}

static void *independent(void *arg) {
    struct sc_pfx_instance *s = arg;
    static const int beat_modes[] = {
        SC_PFX_SPIRAL, SC_PFX_PITCH_ECHO, SC_PFX_SLIP_ROLL, SC_PFX_DUB_ECHO,
        SC_PFX_SPACE, SC_PFX_FLANGER, SC_PFX_CRUSH, SC_PFX_LOW_CUT_ECHO,
        SC_PFX_MOBIUS_SAW, SC_PFX_PITCH
    };
    for (unsigned n = 0; n < 1000; ++n) {
        float l[64] = {0.1f}, r[64] = {0.2f};
        prepared_process(s, l, r, 64, beat_modes[n % 10], 0.5f, 0.5f, 0.5f);
    }
    return NULL;
}

static void test_wet_zero_fade(void) {
    for (int mode = 1; mode <= SC_PFX_FLANGER; ++mode) {
        fresh_instance(&fx[0]);
        float previous = 0;
        for (unsigned n = 0; n < 120000; n += 128) {
            float l[128], r[128], dry[128];
            for (unsigned i = 0; i < 128; ++i) dry[i] = l[i] = r[i] = fixture(n + i);
            float wet = n < 96000 ? 0.8f : 0.0f;
            CHECK(prepared_process(&fx[0], l, r, 128, mode, 0.5f, 0.5f, wet));
            if (n >= 96000 && n < 100096) {
                for (unsigned i = 0; i < 128; ++i) {
                    /* Mobius Saw / Crush can have slightly higher normal sample slew at 48 kHz */
                    float limit = (mode == SC_PFX_MOBIUS_SAW || mode == SC_PFX_CRUSH) ? 0.15f : 0.025f;
                    CHECK(fabsf(l[i] - previous) < limit);
                    previous = l[i];
                }
            } else previous = l[127];
            if (n >= 100096) CHECK(!memcmp(l, dry, sizeof l));
        }
        CHECK(fx[0].wet == 0);
    }
    puts("test_wet_zero_fade PASS");
}

static void test_worker_banks(void) {
    fresh_instance(&fx[0]);
    float l[512] = {0}, r[512] = {0};
    CHECK(!sc_pfx_process(&fx[0], l, r, 512, 1, 0.5f, 0.5f, 1));
    sc_pfx_instance_prepare(&fx[0]);
    /* Poison an unused delay cell: rendering may not secretly clear it. */
    fx[0].bank[0].buf_l[SC_PFX_RING_SIZE - 1000] = 0.75f;
    CHECK(sc_pfx_process(&fx[0], l, r, 512, 1, 0.5f, 0.5f, 1));
    CHECK(fx[0].bank[0].buf_l[SC_PFX_RING_SIZE - 1000] == 0.75f);
    CHECK(sc_pfx_process(&fx[0], l, r, 512, 2, 0.5f, 0.5f, 1));
    CHECK(fx[0].mode == 2);
    /* No prepared spare yet: retain mode 2 without clearing on audio thread. */
    CHECK(sc_pfx_process(&fx[0], l, r, 512, 3, 0.5f, 0.5f, 1));
    CHECK(fx[0].mode == 2);
    sc_pfx_instance_prepare(&fx[0]);
    CHECK(fx[0].bank[0].buf_l[SC_PFX_RING_SIZE - 1000] == 0);
    CHECK(sc_pfx_process(&fx[0], l, r, 512, 3, 0.5f, 0.5f, 1));
    CHECK(fx[0].mode == 3);
    sc_pfx_instance_reset(&fx[0]);
    sc_pfx_instance_prepare(&fx[0]);
    memset(l, 0, sizeof l); memset(r, 0, sizeof r);
    CHECK(sc_pfx_process(&fx[0], l, r, 512, 3, 0.5f, 0.5f, 1));
    for (unsigned i = 0; i < 512; ++i) CHECK(l[i] == 0 && r[i] == 0);
    puts("test_worker_banks PASS");
}

static void test_double_reset_no_prepare(void) {
    fresh_instance(&fx[0]);
    sc_pfx_instance_prepare(&fx[0]);
    float l[128], r[128], dry[128];
    for (unsigned i = 0; i < 128; ++i) l[i] = r[i] = dry[i] = fixture(i);
    CHECK(sc_pfx_process(&fx[0], l, r, 128, 1, 0.5f, 0.5f, 0.8f));
    sc_pfx_instance_reset(&fx[0]);
    CHECK(sc_pfx_process(&fx[0], l, r, 128, 1, 0.5f, 0.5f, 0.8f));
    sc_pfx_instance_reset(&fx[0]);
    memcpy(l, dry, sizeof l); memcpy(r, dry, sizeof r);
    CHECK(!sc_pfx_process(&fx[0], l, r, 128, 1, 0.5f, 0.5f, 0.8f));
    CHECK(!memcmp(l, dry, sizeof l) && !memcmp(r, dry, sizeof r));
    CHECK(fx[0].wet == 0);
    puts("test_double_reset_no_prepare PASS");
}

static void test_smoother_denormals(void) {
    fresh_instance(&fx[0]);
    sc_pfx_instance_prepare(&fx[0]);
    fx[0].time = fx[0].parameter = fx[0].wet = 1.0e-25f;
    float l = 0, r = 0;
    CHECK(sc_pfx_process(&fx[0], &l, &r, 1, 1, 0, 0, 0));
    CHECK(fx[0].time == 0 && fx[0].parameter == 0 && fx[0].wet == 0);
    puts("test_smoother_denormals PASS");
}

static void test_arm_arm(void) {
    int owner, effect;
    struct sc_pfx_route *r = &sc_pfx_routes[0];
    fresh_routes();
    sc_pfx_arm(0, 1, 0x35800000, 0x36000000);
    CHECK(sc_pfx_bind(0, &owner, &effect)); sc_pfx_activate(r);
    sc_pfx_arm(0, 0, 0, 0); /* FX off: no process/restore between selections */
    CHECK(__atomic_load_n(&r->restore_mix, __ATOMIC_ACQUIRE));
    sc_pfx_arm(0, 2, 0x35800000, 0x36000000);
    CHECK(sc_pfx_bind(0, &owner, &effect)); sc_pfx_activate(r);
    CHECK(!__atomic_load_n(&r->restore_mix, __ATOMIC_ACQUIRE));
    CHECK(__atomic_load_n(&r->native_override, __ATOMIC_ACQUIRE));
    sc_pfx_reset_owner(&owner);
    CHECK(__atomic_load_n(&r->reset_epoch, __ATOMIC_ACQUIRE) == 1);
    sc_pfx_forget_owner(&owner);
    puts("test_arm_arm PASS");
}

static void test_routes(void) {
    int owner[2], effect[2];
    unsigned mode = 0;
    CHECK(!sc_pfx_enter(&effect[0], &mode));
    sc_pfx_select(0, 1); sc_pfx_select(1, 2);
    CHECK(sc_pfx_bind(0, &owner[0], &effect[0]));
    CHECK(sc_pfx_bind(1, &owner[1], &effect[1]));
    sc_pfx_control(&owner[0], 0, 0.25f);
    sc_pfx_control(&owner[1], 0, 0.75f);
    struct sc_pfx_route *r = sc_pfx_enter(&effect[0], &mode);
    CHECK(r == &sc_pfx_routes[0] && mode == 1);
    CHECK(sc_pfx_float(__atomic_load_n(&r->mix, __ATOMIC_ACQUIRE)) == 0.25f);
    CHECK(!sc_pfx_enter(&effect[0], &mode)); /* contention never waits */
    sc_pfx_leave(r);
    int buffers[2];
    __atomic_store_n(&sc_pfx_routes[0].input_a, &buffers[0], __ATOMIC_RELEASE);
    CHECK(!sc_pfx_enter_input(&effect[0], &buffers[1], &mode));
    r = sc_pfx_enter_input(&effect[0], &buffers[0], &mode);
    CHECK(r == &sc_pfx_routes[0]); sc_pfx_leave(r);
    r = sc_pfx_enter(&effect[1], &mode);
    CHECK(r == &sc_pfx_routes[1] && mode == 2);
    CHECK(sc_pfx_float(__atomic_load_n(&r->mix, __ATOMIC_ACQUIRE)) == 0.75f);
    sc_pfx_leave(r);
    sc_pfx_select(0, 3);
    r = sc_pfx_enter(&effect[0], &mode);
    CHECK(r && mode == 3); /* same carrier switches without a stock gap */
    sc_pfx_leave(r);
    CHECK(sc_pfx_bind(0, &owner[0], &effect[0]));
    sc_pfx_unbind_owner(&owner[0]);
    CHECK(!sc_pfx_enter(&effect[0], &mode));
    sc_pfx_select(0, 0); /* stock Flanger must be available */
    CHECK(!sc_pfx_bind(0, &owner[0], &effect[0]));
    CHECK(!sc_pfx_enter(&effect[0], &mode));
    sc_pfx_select(0, 1);
    CHECK(sc_pfx_bind(0, &owner[0], &effect[1]));
    CHECK(!sc_pfx_enter(&effect[1], &mode)); /* ambiguous -> stock */
    sc_pfx_select(0, 0); sc_pfx_select(1, 0);
    unsigned a = 0x35812340, b = 0x36045670;
    CHECK(!sc_pfx_arm(0, 1, a, b));
    CHECK(sc_pfx_challenge(&owner[0], sc_pfx_float(a)));
    CHECK(sc_pfx_challenge(&owner[1], sc_pfx_float(b)));
    CHECK(!sc_pfx_bind_context(&owner[1], &effect[1]));
    CHECK(sc_pfx_challenge(&owner[0], sc_pfx_float(a)));
    CHECK(sc_pfx_challenge(&owner[0], sc_pfx_float(b)));
    CHECK(sc_pfx_bind_context(&owner[0], &effect[0]));
    CHECK(sc_pfx_arm(0, 2, a, b)); /* proven carrier can change mode atomically */
    r = sc_pfx_enter(&effect[0], &mode); CHECK(r && mode == 2); sc_pfx_leave(r);
    sc_pfx_unbind_owner(&owner[0]);
    CHECK(!sc_pfx_bind_context(&owner[0], &effect[0]));
    sc_pfx_arm(0, 3, a, b);
    sc_pfx_challenge(&owner[0], sc_pfx_float(a));
    sc_pfx_challenge(&owner[0], sc_pfx_float(b));
    CHECK(sc_pfx_bind_context(&owner[0], &effect[0]));
    __atomic_store_n(&sc_pfx_routes[0].native_owner, &owner[0], __ATOMIC_RELEASE);
    __atomic_store_n(&sc_pfx_routes[0].mix_handler, &owner[0], __ATOMIC_RELEASE);
    sc_pfx_forget_owner(&owner[0]);
    CHECK(!sc_pfx_enter(&effect[0], &mode));
    CHECK(!__atomic_load_n(&sc_pfx_routes[0].mix_handler, __ATOMIC_ACQUIRE));
    sc_pfx_select(0, 0);
}

static void mix_challenge_loop(unsigned unit, unsigned mode, void *owner, void *effect,
                               void *input_a, void *input_b) {
    unsigned a = 0x35800000u | unit, b = 0x36000000u | unit;
    CHECK(!sc_pfx_arm(unit, mode, a, b));
    CHECK(sc_pfx_challenge(owner, sc_pfx_float(a)));
    CHECK(sc_pfx_challenge(owner, sc_pfx_float(b)));
    /* This is the production MIX-challenge loop in engine_ui_hook.c. */
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (__atomic_load_n(&r->owner, __ATOMIC_ACQUIRE) != owner) continue;
        __atomic_store_n(&r->input_a, input_a, __ATOMIC_RELEASE);
        __atomic_store_n(&r->input_b, input_b, __ATOMIC_RELEASE);
        CHECK(sc_pfx_bind(i, owner, effect));
    }
}

static void check_only_route(unsigned keep, unsigned mode, void *owner, void *effect, void *input) {
    (void)owner;
    unsigned seen = 0;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        unsigned bound = __atomic_load_n(&sc_pfx_routes[i].bound, __ATOMIC_ACQUIRE);
        if (bound) {
            CHECK(i == keep && (bound & 7) == mode);
            ++seen;
        }
    }
    CHECK(seen == 1);
    unsigned got = 0;
    struct sc_pfx_route *r = sc_pfx_enter_input(effect, input, &got);
    CHECK(r == &sc_pfx_routes[keep] && got == mode);
    if (r) sc_pfx_leave(r);
    CHECK(!__atomic_load_n(&sc_pfx_routes[keep].restore_mix, __ATOMIC_ACQUIRE));
}

static void test_shared_carrier_aliases(void) {
    static const unsigned increasing[] = {0, 1, 2, 3, 4, 5};
    static const unsigned decreasing[] = {5, 4, 3, 2, 1, 0};
    static const unsigned reselect[] = {0, 2, 4, 1, 3, 5, 2};
    int owner, effect, buffers[2];
    const unsigned *orders[] = {increasing, decreasing, reselect};
    const unsigned lengths[] = {6, 6, 7};
    for (unsigned pass = 0; pass < 3; ++pass) {
        fresh_routes();
        for (unsigned n = 0; n < lengths[pass]; ++n) {
            unsigned unit = orders[pass][n], mode = (n % SC_PFX_FLANGER) + 1;
            if (n) {
                unsigned old = orders[pass][n - 1];
                __atomic_store_n(&sc_pfx_routes[old].native_override, 1, __ATOMIC_RELEASE);
                __atomic_store_n(&sc_pfx_routes[old].restore_mix, 1, __ATOMIC_RELEASE);
            }
            mix_challenge_loop(unit, mode, &owner, &effect, &buffers[0], &buffers[1]);
            check_only_route(unit, mode, &owner, &effect, &buffers[0]);
            for (unsigned i = 0; i < SC_PFX_UNITS; ++i) if (i != unit) {
                CHECK(!__atomic_load_n(&sc_pfx_routes[i].native_override, __ATOMIC_ACQUIRE));
                CHECK(!__atomic_load_n(&sc_pfx_routes[i].restore_mix, __ATOMIC_ACQUIRE));
            }
        }
    }
    /* A stock transition leaves native_owner/effect until the callback can
     * restore Mix.  A later alias on the same carrier must retire that stale
     * restoration before the MIX loop binds the new route. */
    fresh_routes();
    mix_challenge_loop(0, 1, &owner, &effect, &buffers[0], &buffers[1]);
    __atomic_store_n(&sc_pfx_routes[0].native_owner, &owner, __ATOMIC_RELEASE);
    __atomic_store_n(&sc_pfx_routes[0].native_override, 1, __ATOMIC_RELEASE);
    CHECK(!sc_pfx_arm(0, 0, 0, 0));
    CHECK(!__atomic_load_n(&sc_pfx_routes[0].owner, __ATOMIC_ACQUIRE));
    CHECK(!__atomic_load_n(&sc_pfx_routes[0].bound, __ATOMIC_ACQUIRE));
    CHECK(__atomic_load_n(&sc_pfx_routes[0].restore_mix, __ATOMIC_ACQUIRE));
    CHECK(__atomic_load_n(&sc_pfx_routes[0].native_owner, __ATOMIC_ACQUIRE) == &owner);
    CHECK(__atomic_load_n(&sc_pfx_routes[0].effect, __ATOMIC_ACQUIRE) == &effect);
    mix_challenge_loop(1, 2, &owner, &effect, &buffers[0], &buffers[1]);
    CHECK(!__atomic_load_n(&sc_pfx_routes[0].restore_mix, __ATOMIC_ACQUIRE));
    CHECK(!__atomic_load_n(&sc_pfx_routes[0].native_owner, __ATOMIC_ACQUIRE));
    CHECK(!__atomic_load_n(&sc_pfx_routes[0].effect, __ATOMIC_ACQUIRE));
    check_only_route(1, 2, &owner, &effect, &buffers[0]);
    puts("test_shared_carrier_aliases PASS (increasing,decreasing,reselect,mix-restore,stock-transition)");
}

/* ---------------------------------------------------------------------------
 * #502 route state machine: transition matrix. Test doubles of the hook's
 * native operations sit in front of a physical model of each ChannelDJFx owner
 * (the value its stock Mix holds, the user's Mix, whether Flanger is its active
 * effect, which object version is alive). Every event goes through the same
 * fx_selector.h entry points engine_ui_hook.c calls, in the same order. After
 * every step the rules R1-R4 of fx_selector.h are checked, and at every audio
 * callback also the route sc_pfx_enter_input() returns and what the deck plays:
 * PX only through the latest claim and with the stock Mix at unity, otherwise
 * stock at the user's Mix (no double wet/dry, no full-wet stock Flanger). The
 * matrix runs every sequence of TM_DEPTH events from several seed states.
 * ------------------------------------------------------------------------- */
#define TM_UNITS 3
#define TM_OWNERS 2
#define TM_VERSIONS 16
enum { TM_ARM, TM_HS, TM_MIX, TM_TYPE, TM_CB, TM_DESTROY, TM_REASSIGN, TM_CARRIER, TM_RESELECT };
struct tm_event { unsigned char kind, a, b; };
struct tm_model {
    unsigned ver[TM_OWNERS], stock[TM_OWNERS], user[TM_OWNERS];
    int flanger[TM_OWNERS], carrierless[TM_OWNERS], claim[TM_OWNERS];
    int dying[TM_OWNERS]; /* Engine took the owner out of its audio graph and runs its destructor */
    int map[TM_UNITS], open[TM_UNITS];
    unsigned sel[TM_UNITS], ca[TM_UNITS], cb[TM_UNITS];
    unsigned arms, mixes, stock_calls;
};
struct tm_snap {
    struct tm_model m;
    unsigned char routes[SC_PFX_UNITS][offsetof(struct sc_pfx_route, dsp)];
    unsigned g[8];
#ifdef SC_PFX_HAS_WANTS
    struct sc_pfx_want wants[SC_PFX_WANTS];
    unsigned ch_state[SC_PFX_UNITS];
    void *ch_owner[SC_PFX_UNITS];
#endif
};
static unsigned tm_no_global[8] __attribute__((unused));
#if defined(SC_PFX_HAS_WANTS)
#ifdef SC_PFX_DESTROY_SLOW_COUNTS
#define TM_SLOW_DESTROYS sc_pfx_slow_destroys
#else
#define TM_SLOW_DESTROYS sc_pfx_late_destroys /* e525f297e, for the fail-before run */
#endif
static unsigned *const tm_globals[8] = { &sc_pfx_gate, &sc_pfx_pending, &sc_pfx_destroying, &sc_pfx_bypass,
                                         &TM_SLOW_DESTROYS, &sc_pfx_want_overflow, &tm_no_global[0], &tm_no_global[1] };
#define TM_FAULT() 0
#elif defined(SC_PFX_HAS_TICKETS) /* e22ef030f, for the fail-before run */
static unsigned *const tm_globals[8] = { &sc_pfx_gate, &sc_pfx_next, &sc_pfx_serving, &sc_pfx_fault,
                                         &sc_pfx_timeouts, &sc_pfx_refused, &sc_pfx_used, &sc_pfx_bypass };
#define TM_FAULT() __atomic_load_n(&sc_pfx_fault, __ATOMIC_SEQ_CST)
#else
static unsigned *const tm_globals[8] = { &tm_no_global[0], &tm_no_global[1], &tm_no_global[2], &tm_no_global[3],
                                         &tm_no_global[4], &tm_no_global[5], &tm_no_global[6], &tm_no_global[7] };
#define TM_FAULT() 0
#endif
#if defined(SC_PFX_HAS_TICKETS) || defined(SC_PFX_HAS_WANTS)
#define TM_HAS_WAIT 1
#endif
#ifdef SC_PFX_HAS_WANTS
#define TM_HAS_DEFER 1
#else
#define TM_HAS_DEFER 0
#endif
static struct tm_model tm;
static char tm_owner_mem[TM_OWNERS][TM_VERSIONS], tm_effect_mem[TM_OWNERS][TM_VERSIONS];
static char tm_handler_mem[TM_OWNERS][TM_VERSIONS];
static void *tm_buf_mem[TM_OWNERS][TM_VERSIONS][2];
static struct tm_event tm_trace[256];
static unsigned tm_trace_n, tm_printed;
static unsigned long tm_nodes, tm_bad;

static void tm_print_trace(void) {
    static const char *mode[] = {"stock", "px1", "px2"};
    for (unsigned i = 0; i < tm_trace_n; ++i) {
        struct tm_event e = tm_trace[i];
        switch (e.kind) {
        case TM_ARM: fprintf(stderr, " arm(u%u,%s)", e.a, mode[e.b]); break;
        case TM_HS: fprintf(stderr, " handshake(u%u)", e.a); break;
        case TM_MIX: fprintf(stderr, " mix(%c)", 'A' + e.a); break;
        case TM_TYPE: fprintf(stderr, " type(%c,%s)", 'A' + e.a, e.b ? "Flanger" : "other"); break;
        case TM_CB: fprintf(stderr, " callback(%c)", 'A' + e.a); break;
        case TM_DESTROY: fprintf(stderr, " destroy(%c)", 'A' + e.a); break;
        case TM_REASSIGN: fprintf(stderr, " reassign(u%u)", e.a); break;
        case TM_RESELECT: fprintf(stderr, " arm(u%u,stock)+arm(u%u,%s)", e.a, e.a, mode[e.b]); break;
        default: fprintf(stderr, " carrier-lost(%c)", 'A' + e.a); break;
        }
    }
    fputc('\n', stderr);
}
/* One example sequence per failing check, then a count per check. */
static struct { int line; unsigned long count; } tm_lines[48];
static void tm_fail(int line, const char *what) {
    ++tm_bad;
    unsigned i = 0;
    while (i < tm_printed && tm_lines[i].line != line) ++i;
    if (i == tm_printed) {
        if (tm_printed == sizeof tm_lines / sizeof tm_lines[0]) return;
        tm_lines[tm_printed++].line = line;
        fprintf(stderr, "matrix %d: %s after", line, what);
        tm_print_trace();
    }
    ++tm_lines[i].count;
}
#define TM_CHECK(x) do { if (!(x)) tm_fail(__LINE__, #x); } while (0)
#define TM_LOAD(p) __atomic_load_n(&(p), __ATOMIC_ACQUIRE)
/* What the callback renders from after entering a route (hook_flanger). */
#ifndef SC_PFX_RENDER_OVERRIDE
#define SC_PFX_RENDER_OVERRIDE(r) ((r)->render_override)
#endif
static int tm_quiet; /* an interleaving test holds a callback half-way: check the rules afterwards */
static unsigned tm_typed_mask; /* owners whose Type changed in this explorer run */
static unsigned tm_owner_busy[2]; /* control events on each owner in flight (explorer) */
static void (*tm_switch_hook)(void); /* explorer: let another thread run */
/* Engine never runs a ChannelDJFx destructor while an event or render of that
 * object is in flight (round 9 evidence: at quit, event delivery and Flanger
 * renders stop about 0.7 s before the destructors). The model keeps that
 * order: an event on an owner being destroyed is delivered to the new object
 * after the destruction, and a destruction starts once the events on the old
 * one are done. */
static void tm_event_begin(int o) {
    while (tm.dying[o] && tm_switch_hook) tm_switch_hook();
    ++tm_owner_busy[o];
}
static void tm_event_end(int o) { --tm_owner_busy[o]; }
static int tm_stale_mailbox_ok; /* explorer: the poll worker races the gate holder */

static int tm_find(const void *p, char (*mem)[TM_VERSIONS], unsigned *ver) {
    for (int o = 0; o < TM_OWNERS; ++o)
        for (unsigned v = 0; v < TM_VERSIONS; ++v)
            if (p == &mem[o][v]) { *ver = v; return o; }
    return -1;
}
static void *tm_owner(int o) { return &tm_owner_mem[o][tm.ver[o]]; }
static __attribute__((unused)) void tm_trace_mix(const void *owner, unsigned bits) {
    unsigned v;
    int o = tm_find(owner, tm_owner_mem, &v);
    if (o >= 0 && v == tm.ver[o]) tm.user[o] = bits;
}
static void *tm_effect(int o) { return &tm_effect_mem[o][tm.ver[o]]; }
static void *tm_handler(int o) { return &tm_handler_mem[o][tm.ver[o]]; }
static void *tm_buffers(int o) { return &tm_buf_mem[o][tm.ver[o]][0]; }
static int tm_live(struct sc_pfx_route *r) {
    unsigned route = TM_LOAD(r->route), bound = TM_LOAD(r->bound);
    return (route & 7) && bound && !((bound ^ route) & ~7u);
}

/* Test doubles of px_carrier, px_is_carrier, px_stock_mix and px_inputs. */
static void *tm_carrier(void *owner) {
    unsigned v; int o = tm_find(owner, tm_owner_mem, &v);
    TM_CHECK(o >= 0 && v == tm.ver[o]); /* never a lookup in a destroyed owner */
    return o < 0 || tm.carrierless[o] ? NULL : &tm_effect_mem[o][v];
}
static int tm_carrier_active(void *owner) {
    unsigned v; int o = tm_find(owner, tm_owner_mem, &v);
    return o >= 0 && v == tm.ver[o] && tm.flanger[o];
}
static void tm_stock_mix(void *handler, unsigned mix) {
    unsigned v; int o = tm_find(handler, tm_handler_mem, &v);
    TM_CHECK(o >= 0 && v == tm.ver[o]); /* never into a destroyed owner */
    if (o >= 0 && v == tm.ver[o]) tm.stock[o] = mix;
    ++tm.stock_calls;
}
static void tm_inputs(void *owner, void **a, void **b) {
    unsigned v; int o = tm_find(owner, tm_owner_mem, &v);
    TM_CHECK(o >= 0 && v == tm.ver[o]); /* never a lookup in a destroyed owner */
    *a = o < 0 ? NULL : &tm_buf_mem[o][v][0];
    *b = o < 0 ? NULL : &tm_buf_mem[o][v][1];
}
static float tm_neutral(void *owner) { (void)owner; return 0.5f; }
static const struct sc_pfx_native tm_native = {
    tm_carrier, tm_carrier_active, tm_stock_mix, tm_inputs, tm_neutral, tm_neutral
};

/* engine_ui_hook.c dsp_finite_event(DSP_MIX): forward what the header decides. */
static int tm_mix_event(int o, float value, int challenge) {
    struct sc_pfx_route *live;
    unsigned version = tm.ver[o];
    int forward = sc_pfx_mix_dispatch(tm_owner(o), tm_handler(o), value, &tm_native, &live);
    (void)challenge;
    /* The user's Mix is recorded where the selector accepts the value
     * (SC_PFX_TRACE_MIX: under the gate, or when recorded with the gate
     * busy); stock's when it reaches stock (here, or tm_stock_mix). */
    if (forward == SC_PFX_MIX_CONSUMED) return forward;
    if (tm.ver[o] == version) { /* else Engine delivered it to the object being destroyed */
        if (!TM_HAS_DEFER || (forward != SC_PFX_MIX_UNITY_HELD && forward != SC_PFX_MIX_STOCK_HELD))
            tm.user[o] = sc_pfx_bits(value); /* (a header without the trace hook: here) */
        tm.stock[o] = forward == SC_PFX_MIX_UNITY || forward == SC_PFX_MIX_UNITY_HELD ? sc_pfx_bits(1.0f) : sc_pfx_bits(value);
    }
    sc_pfx_mix_forwarded(live, forward, &tm_native);
#ifdef TM_HAS_WAIT
    if (forward == SC_PFX_MIX_BYPASS) return SC_PFX_MIX_STOCK;
#endif
    return forward == SC_PFX_MIX_UNITY_HELD ? SC_PFX_MIX_UNITY : (forward == SC_PFX_MIX_STOCK_HELD ? SC_PFX_MIX_STOCK : forward);
}

static void tm_challenge(unsigned u, int second) {
    int o = tm.map[u];
    unsigned bits = second ? tm.cb[u] : tm.ca[u];
    int forward = tm_mix_event(o, sc_pfx_float(bits), tm.open[u]);
    if (!tm.open[u]) {
        /* Not a challenge: a knob value (tm_mix_event recorded it). */
        if (!tm_quiet) TM_CHECK(forward != SC_PFX_MIX_CONSUMED);
        return;
    }
    TM_CHECK(forward == SC_PFX_MIX_CONSUMED); /* an open handshake is never leaked to stock Mix */
    if (!second) return;
    for (int p = 0; p < TM_OWNERS; ++p) if (tm.claim[p] == (int)u) tm.claim[p] = -1;
    tm.claim[o] = tm.carrierless[o] ? -1 : (int)u; /* the latest completed challenge owns the owner */
    tm.open[u] = 0;
}

/* engine_ui_hook.c hook_flanger on the owner's carrier and first buffer array. */
static void tm_callback(int o) {
    if (!tm.flanger[o]) return; /* another stock effect: no Flanger process call */
    void *effect = tm_effect(o), *buffers = tm_buffers(o);
    unsigned mode = 0;
    int hold = 0;
    struct sc_pfx_route *r = sc_pfx_audio_begin(effect, buffers, &mode, &hold, &tm_native);
    if (TM_FAULT()) { TM_CHECK(hold && !r); return; } /* fault state: every gated block dry */
    TM_CHECK(!hold); /* whole sequential steps never meet the gate held */
    if (hold) return;
    unsigned candidates = 0;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *x = &sc_pfx_routes[i];
        if (tm_live(x) && TM_LOAD(x->effect) == effect &&
            (TM_LOAD(x->input_a) == buffers || TM_LOAD(x->input_b) == buffers)) ++candidates;
    }
    TM_CHECK(candidates <= 1); /* R4: never two bound routes for one carrier */
    int want = tm.claim[o];
    if (want >= 0) TM_CHECK(r == &sc_pfx_routes[want] && mode == tm.sel[want]); /* latest claim wins */
    else TM_CHECK(!r); /* no stale route renders */
    if (r && SC_PFX_RENDER_OVERRIDE(r)) {
        TM_CHECK(tm.stock[o] == sc_pfx_bits(1.0f)); /* PX renders: no second stock Wet/Dry */
        TM_CHECK(TM_LOAD(r->mix) == tm.user[o]);
    } else {
        TM_CHECK(tm.stock[o] == tm.user[o]); /* stock renders at the user's Mix, never full wet */
    }
    sc_pfx_audio_end(&tm_native);
}

static void tm_rules(void) {
    if (tm_quiet) return;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];

        void *own = TM_LOAD(r->owner), *nat = TM_LOAD(r->native_owner);
        unsigned v;
        int oo = tm_find(own, tm_owner_mem, &v);
        TM_CHECK(!own || (oo >= 0 && v == tm.ver[oo]));                 /* never names a destroyed owner */
        oo = tm_find(nat, tm_owner_mem, &v);
        TM_CHECK(!nat || (oo >= 0 && v == tm.ver[oo]));
        void *eff = TM_LOAD(r->effect), *mh = TM_LOAD(r->mix_handler);
        oo = tm_find(eff, tm_effect_mem, &v);
        TM_CHECK(!eff || (oo >= 0 && v == tm.ver[oo]));                 /* nor its carrier */
        oo = tm_find(mh, tm_handler_mem, &v);
        TM_CHECK(!mh || (oo >= 0 && v == tm.ver[oo]));                  /* nor its Mix handler */
        TM_CHECK(!own || nat == own); /* a claimed route names its native owner */
        for (unsigned j = 0; j < SC_PFX_UNITS; ++j) {
            if (j == i) continue;
            void *jo = TM_LOAD(sc_pfx_routes[j].owner), *jn = TM_LOAD(sc_pfx_routes[j].native_owner);
            TM_CHECK(!own || (jo != own && jn != own)); /* R1 */
            TM_CHECK(!nat || (jo != nat && jn != nat)); /* R1 */
        }
        int live = tm_live(r);
        unsigned override = TM_LOAD(r->native_override), restore = TM_LOAD(r->restore_mix);
        /* R3: never a restoration under a bound PX route. With the poll worker
         * racing a gate holder, a bit can be left after the override went back:
         * a stale mailbox bit, cleared by the next restore scan, which needs the
         * override and an unbound route to do anything. */
        TM_CHECK(!restore || (override && !live) || tm_stale_mailbox_ok);
        TM_CHECK(!override || live || restore || TM_FAULT()); /* R2/R3: unity is never left unscheduled
                                                                  (fault state: every block is dry) */
        if (override) {
            int found = 0;
            for (int o = 0; o < TM_OWNERS; ++o) if (nat == tm_owner(o)) found = 1;
            TM_CHECK(found); /* the override names a live owner */
        }
    }
#ifndef SC_PFX_LEGACY
    TM_CHECK(TM_LOAD(sc_pfx_gate) == 0); /* gate free, nothing queued or stranded */
#endif
    for (int o = 0; o < TM_OWNERS; ++o) {
        unsigned holders = 0;
        for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
            struct sc_pfx_route *r = &sc_pfx_routes[i];
            if (!TM_LOAD(r->native_override) || TM_LOAD(r->native_owner) != tm_owner(o)) continue;
            ++holders;
            TM_CHECK(TM_LOAD(r->mix) == tm.user[o]);
            TM_CHECK(TM_LOAD(r->effect) == tm_effect(o)); /* the callback can find it */
            TM_CHECK(TM_LOAD(r->mix_handler) == tm_handler(o));
        }
        TM_CHECK(holders <= 1);
        TM_CHECK(tm.stock[o] == (holders ? sc_pfx_bits(1.0f) : tm.user[o])); /* R2 */
        TM_CHECK(tm.flanger[o] || !holders); /* another stock effect never runs at unity */
    }
}

static void tm_step(struct tm_event e) {
    tm_trace[tm_trace_n++] = e;
    switch (e.kind) {
    case TM_ARM: {
        unsigned u = e.a, m = e.b;
        int bound = 0;
        for (int o = 0; o < TM_OWNERS; ++o) if (tm.claim[o] == (int)u) bound = 1;
        int fast = m && tm.sel[u] && bound;
        ++tm.arms;
        unsigned a = 0x35800000u | ((tm.arms & 0xffffu) << 3) | u;
        unsigned b = 0x36000000u | ((tm.arms & 0xffffu) << 3) | u;
        int reused = sc_pfx_arm(u, m, a, b);
        if (!tm_quiet) TM_CHECK(reused == fast);
        else fast = reused; /* a claim queued behind a block is not bound yet: QML follows the ack */
        tm.sel[u] = m;
        if (!fast) {
            for (int o = 0; o < TM_OWNERS; ++o) if (tm.claim[o] == (int)u) tm.claim[o] = -1;
            tm.open[u] = m != 0;
            tm.ca[u] = a; tm.cb[u] = b;
        }
        break;
    }
    case TM_HS: {
        int o = tm.map[e.a];
        tm_event_begin(o);
        tm_challenge(e.a, 0); tm_challenge(e.a, 1);
        tm_event_end(o);
        break;
    }
    case TM_MIX: {
        float value = 0.2f * (float)(1 + tm.mixes++ % 4);
        int want = tm.claim[e.a] >= 0 && tm.flanger[e.a] ? SC_PFX_MIX_UNITY : SC_PFX_MIX_STOCK;
        tm_event_begin(e.a);
        int got = tm_mix_event(e.a, value, 0);
        tm_event_end(e.a);
        if (!tm_quiet) TM_CHECK(got == want);
        break;
    }
    case TM_TYPE: /* engine_ui_hook.c dsp_transition(DSP_CHANGE / DSP_SWITCH) */
        tm_typed_mask |= 1u << e.a;
        tm_event_begin(e.a);
        sc_pfx_type_change(tm_owner(e.a), &tm_native);
        tm_event_end(e.a);
        tm.flanger[e.a] = e.b;
        tm.claim[e.a] = -1;
        break;
    case TM_CB: tm_callback(e.a); break;
    case TM_DESTROY: /* engine_ui_hook.c hook_px_destroy, then a new owner object */
        tm.dying[e.a] = 1; /* no new block renders its carrier; one in flight finishes */
        while (tm_owner_busy[e.a] && tm_switch_hook) tm_switch_hook();
        sc_pfx_forget_owner(tm_owner(e.a));
        tm.dying[e.a] = 0;
        tm.ver[e.a] = (tm.ver[e.a] + 1) % TM_VERSIONS;
        tm.stock[e.a] = tm.user[e.a];
        tm.flanger[e.a] = 1;
        tm.carrierless[e.a] = 0;
        tm.claim[e.a] = -1;
        break;
    case TM_REASSIGN: tm.map[e.a] ^= 1; break;
    case TM_RESELECT:
        --tm_trace_n; /* traced as one event */
        tm_step((struct tm_event){ TM_ARM, e.a, 0 });
        tm_trace_n -= 1;
        tm_step((struct tm_event){ TM_ARM, e.a, e.b });
        tm_trace[tm_trace_n - 1] = e;
        return;
    default: tm.carrierless[e.a] ^= 1; break;
    }
    tm_rules();
}

static void tm_reset(void) {
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) memset(&sc_pfx_routes[i], 0, offsetof(struct sc_pfx_route, dsp));
    memset(&tm, 0, sizeof tm);
    tm.map[0] = 0; tm.map[1] = 0; tm.map[2] = 1; /* units 0 and 1 are aliases of owner A */
    for (int o = 0; o < TM_OWNERS; ++o) {
        tm.flanger[o] = 1;
        tm.stock[o] = tm.user[o] = sc_pfx_bits(0.5f);
        tm.claim[o] = -1;
    }
    tm_trace_n = 0;
    for (unsigned i = 0; i < 8; ++i) *tm_globals[i] = 0;
#ifdef SC_PFX_HAS_WANTS
    memset(sc_pfx_wants, 0, sizeof sc_pfx_wants);
    memset(sc_pfx_ch_state, 0, sizeof sc_pfx_ch_state);
    memset(sc_pfx_ch_owner, 0, sizeof sc_pfx_ch_owner);
#endif
}
static void tm_save(struct tm_snap *s) {
    s->m = tm;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) memcpy(s->routes[i], &sc_pfx_routes[i], sizeof s->routes[i]);
    for (unsigned i = 0; i < 8; ++i) s->g[i] = *tm_globals[i];
#ifdef SC_PFX_HAS_WANTS
    memcpy(s->wants, sc_pfx_wants, sizeof s->wants);
    memcpy(s->ch_state, sc_pfx_ch_state, sizeof s->ch_state);
    memcpy(s->ch_owner, sc_pfx_ch_owner, sizeof s->ch_owner);
#endif
}
static void tm_load(const struct tm_snap *s) {
    tm = s->m;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) memcpy(&sc_pfx_routes[i], s->routes[i], sizeof s->routes[i]);
    for (unsigned i = 0; i < 8; ++i) *tm_globals[i] = s->g[i];
#ifdef SC_PFX_HAS_WANTS
    memcpy(sc_pfx_wants, s->wants, sizeof s->wants);
    memcpy(sc_pfx_ch_state, s->ch_state, sizeof s->ch_state);
    memcpy(sc_pfx_ch_owner, s->ch_owner, sizeof s->ch_owner);
#endif
}

#define EV(k, x, y) ((struct tm_event){ (unsigned char)(k), (unsigned char)(x), (unsigned char)(y) })
static const struct tm_event *tm_alphabet;
static unsigned tm_alphabet_n;
static void tm_dfs(unsigned depth) {
    struct tm_snap snap;
    unsigned trace = tm_trace_n;
    tm_save(&snap);
    for (unsigned e = 0; e < tm_alphabet_n; ++e) {
        tm_step(tm_alphabet[e]);
        ++tm_nodes;
        if (depth > 1) tm_dfs(depth - 1);
        tm_load(&snap);
        tm_trace_n = trace;
    }
}
static void tm_run(const struct tm_event *ev, unsigned n) { for (unsigned i = 0; i < n; ++i) tm_step(ev[i]); }
#define TM_RUN(...) do { const struct tm_event ev_[] = { __VA_ARGS__ }; tm_run(ev_, sizeof ev_ / sizeof ev_[0]); } while (0)
#define ARM(u, m) EV(TM_ARM, u, m)
#define HS(u) EV(TM_HS, u, 0)
#define MIX(o) EV(TM_MIX, o, 0)
#define TYPE(o, f) EV(TM_TYPE, o, f)
#define CB(o) EV(TM_CB, o, 0)
#define DESTROY(o) EV(TM_DESTROY, o, 0)
#define REASSIGN(u) EV(TM_REASSIGN, u, 0)
#define CARRIER(o) EV(TM_CARRIER, o, 0)

static void test_route_state_matrix(void) {
    enum { A = 0, B = 1, STOCK = 0, PX1 = 1, PX2 = 2 };
    struct sc_pfx_route *r0 = &sc_pfx_routes[0], *r1 = &sc_pfx_routes[1];
    unsigned calls;
    /* Same unit, PX -> stock Flanger -> PX before any callback: the new route
     * keeps the unity carrier; nothing restores stock Mix underneath it. */
    tm_reset();
    TM_RUN(ARM(0, PX1), HS(0), MIX(A), ARM(0, STOCK));
    TM_CHECK(TM_LOAD(r0->restore_mix) && TM_LOAD(r0->native_override)); /* PX -> stock keeps its restoration */
    TM_RUN(ARM(0, PX2), HS(0));
    TM_CHECK(tm_live(r0) && !TM_LOAD(r0->restore_mix) && TM_LOAD(r0->native_override));
    calls = tm.stock_calls;
    TM_RUN(CB(A));
    TM_CHECK(tm.stock_calls == calls);
    TM_RUN(MIX(A), CB(A));
    /* PX -> stock Flanger: the callback still restores the stock Mix. */
    tm_reset();
    TM_RUN(ARM(0, PX1), HS(0), MIX(A), ARM(0, STOCK), CB(A));
    TM_CHECK(!TM_LOAD(r0->restore_mix) && !TM_LOAD(r0->native_override) && tm.stock[A] == tm.user[A]);
    /* Rapid PX -> stock -> PX -> stock before any callback: still restored. */
    tm_reset();
    TM_RUN(ARM(0, PX1), HS(0), MIX(A), ARM(0, STOCK), ARM(0, PX2), HS(0), ARM(0, STOCK));
    TM_CHECK(TM_LOAD(r0->restore_mix) && TM_LOAD(r0->native_override));
    TM_RUN(CB(A));
    TM_CHECK(tm.stock[A] == tm.user[A]);
    /* Another unit on the same owner, activation Mix late (#502): the old alias
     * is retired and its unity duty moves; no full-wet stock Flanger burst. */
    tm_reset();
    TM_RUN(ARM(0, PX1), HS(0), MIX(A), ARM(1, PX2), HS(1));
    TM_CHECK(!TM_LOAD(r0->owner) && !TM_LOAD(r0->native_owner) && !TM_LOAD(r0->effect) && !TM_LOAD(r0->bound));
    TM_CHECK(!TM_LOAD(r0->native_override) && !TM_LOAD(r0->restore_mix));
    TM_CHECK(tm_live(r1) && TM_LOAD(r1->native_override) && !TM_LOAD(r1->restore_mix));
    TM_RUN(CB(A), MIX(A), CB(A));
    /* Another unit after a stock transition: the pending restoration moves too. */
    tm_reset();
    TM_RUN(ARM(0, PX1), HS(0), MIX(A), ARM(0, STOCK), ARM(1, PX2), HS(1), CB(A));
    TM_CHECK(!TM_LOAD(r0->restore_mix) && !TM_LOAD(r0->native_owner));
    /* Late normal Mix after the unit went back to stock. */
    tm_reset();
    TM_RUN(ARM(0, PX1), HS(0), ARM(0, STOCK), MIX(A), CB(A), ARM(0, PX1), HS(0), ARM(1, PX2), HS(1), MIX(A), CB(A));
    /* Unit reassigned to another owner: the old owner gets its Mix back now. */
    tm_reset();
    TM_RUN(ARM(0, PX1), HS(0), MIX(A), REASSIGN(0), ARM(0, STOCK), ARM(0, PX2), HS(0));
    TM_CHECK(tm.stock[A] == tm.user[A] && TM_LOAD(r0->owner) == tm_owner(B));
    TM_RUN(CB(A), CB(B), MIX(B), CB(B));
    /* Owner destroyed with a restoration pending: nothing reaches the dead owner. */
    tm_reset();
    TM_RUN(ARM(0, PX1), HS(0), MIX(A), ARM(0, STOCK), DESTROY(A), CB(A), ARM(0, PX1), HS(0), MIX(A), CB(A));
    /* Carrier type change: restored at the event, a later PX selection is fresh. */
    tm_reset();
    TM_RUN(ARM(0, PX1), HS(0), MIX(A), TYPE(A, 0), ARM(0, STOCK), TYPE(A, 1), ARM(0, PX2), HS(0), CB(A), MIX(A), CB(A));
    /* A claim without a unique carrier gives the moved unity back at once. */
    tm_reset();
    TM_RUN(ARM(0, PX1), HS(0), MIX(A), CARRIER(A), ARM(1, PX2), HS(1));
    TM_CHECK(!tm_live(r1) && !TM_LOAD(r1->native_override) && tm.stock[A] == tm.user[A]);
    TM_RUN(CB(A));
    /* A newer selection still open on an alias is not cancelled by a claim:
     * its handshake is consumed (never leaked to stock Mix) and wins. */
    tm_reset();
    TM_RUN(ARM(1, PX1), HS(1), MIX(A), ARM(1, STOCK), CB(A), ARM(1, PX2), ARM(0, PX1), HS(0), HS(1), CB(A));
    TM_CHECK(tm_live(r1) && !TM_LOAD(r0->bound));

    /* Exhaustive orders from seed states. */
    const struct tm_event alphabet[] = {
        ARM(0, STOCK), ARM(0, PX1), ARM(0, PX2), ARM(1, STOCK), ARM(1, PX1), ARM(1, PX2),
        ARM(2, STOCK), ARM(2, PX1), ARM(2, PX2), HS(0), HS(1), HS(2), MIX(A), MIX(B),
        TYPE(A, 0), TYPE(A, 1), TYPE(B, 0), TYPE(B, 1), CB(A), CB(B), DESTROY(A), DESTROY(B),
        REASSIGN(0), REASSIGN(1), REASSIGN(2), CARRIER(A), CARRIER(B)
    };
#if defined(__SANITIZE_THREAD__)
    const unsigned depth = 3;
#else
    const unsigned depth = 4;
#endif
    tm_alphabet = alphabet;
    tm_alphabet_n = sizeof alphabet / sizeof alphabet[0];
    unsigned seeds = 0;
    for (unsigned seed = 0; seed < 8; ++seed, ++seeds) {
        tm_reset();
        switch (seed) {
        case 0: break;                                                   /* nothing selected */
        case 1: TM_RUN(ARM(0, PX1), HS(0), MIX(A)); break;               /* PX live on unit 0 */
        case 2: TM_RUN(ARM(0, PX1), HS(0), MIX(A), ARM(0, STOCK)); break; /* restoration pending */
        case 3: TM_RUN(ARM(0, PX1), HS(0), MIX(A), ARM(1, PX2), HS(1)); break; /* alias claimed, Mix late */
        case 4: TM_RUN(ARM(0, PX1), HS(0), MIX(A), ARM(2, PX2), HS(2), MIX(B)); break; /* two owners live */
        case 5: TM_RUN(ARM(0, PX1), HS(0), MIX(A), REASSIGN(0)); break;  /* unit moved, route on A */
        case 6: TM_RUN(ARM(0, PX1), HS(0), MIX(A), ARM(0, STOCK), ARM(0, PX2)); break; /* re-armed, pending */
        default: TM_RUN(ARM(0, PX1), ARM(1, PX2)); break;                /* two open handshakes */
        }
        tm_dfs(depth);
    }
    tm_reset();
    for (unsigned i = 0; i < tm_printed; ++i)
        fprintf(stderr, "matrix check line %d failed %lu times\n", tm_lines[i].line, tm_lines[i].count);
    if (tm_bad) failures += tm_bad > 100000 ? 100000 : (int)tm_bad;
    printf("test_route_state_matrix %s (scenarios=13 seeds=%u depth=%u events=%u nodes=%lu failed_checks=%lu)\n",
           tm_bad ? "FAIL" : "PASS", seeds, depth, tm_alphabet_n, tm_nodes, tm_bad);
}
#ifndef SC_PFX_LEGACY
/* Threaded stress of the handoff protocol (data races under TSan, no stuck
 * token or request): a control thread claims, activates, returns to stock and
 * changes the type on one shared owner while an audio thread runs the
 * callback steps of hook_flanger on its carrier. */
static int st_owner, st_effect, st_handler;
static void *st_buffers[2];
static unsigned st_stock;
static void *st_carrier(void *owner) { return owner == &st_owner ? &st_effect : NULL; }
static int st_active(void *owner) { return owner == &st_owner; }
static void st_stock_mix(void *handler, unsigned mix) { (void)handler; __atomic_store_n(&st_stock, mix, __ATOMIC_RELAXED); }
static void st_inputs(void *owner, void **a, void **b) { (void)owner; *a = &st_buffers[0]; *b = &st_buffers[1]; }
static const struct sc_pfx_native st_native = { st_carrier, st_active, st_stock_mix, st_inputs, tm_neutral, tm_neutral };
static pthread_barrier_t st_start;
static int st_done;
static void st_mix(float value) {
    struct sc_pfx_route *live;
    int forward = sc_pfx_mix_dispatch(&st_owner, &st_handler, value, &st_native, &live);
    if (forward == SC_PFX_MIX_CONSUMED) return; /* a challenge */
    st_stock_mix(&st_handler, forward == SC_PFX_MIX_UNITY || forward == SC_PFX_MIX_UNITY_HELD ? sc_pfx_bits(1.0f) : sc_pfx_bits(value));
    sc_pfx_mix_forwarded(live, forward, &st_native);
}
static void *st_control(void *unused) {
    (void)unused; pthread_barrier_wait(&st_start);
    for (unsigned n = 0; n < 4000; ++n) {
        unsigned unit = n % 2, a = 0x35800000u | ((n & 0xfff) << 3) | unit, b = 0x36000000u | ((n & 0xfff) << 3) | unit;
        sc_pfx_arm(unit, 1 + n % 5, a, b);
        st_mix(sc_pfx_float(a)); st_mix(sc_pfx_float(b));
        if (n % 3) st_mix(0.25f + (float)(n % 3) * 0.25f);
        if (!(n % 7)) sc_pfx_arm(unit, 0, 0, 0);
        if (!(n % 11)) sc_pfx_type_change(&st_owner, &st_native);
        if (!(n % 13)) sc_pfx_forget_owner(&st_owner);
    }
    __atomic_store_n(&st_done, 1, __ATOMIC_RELEASE);
    return NULL;
}
/* REVIEW-GPT-6: a second control thread (another MIDI or UI input thread)
 * moving the knob, changing the type and destroying the owner meanwhile. */
static void *st_control2(void *unused) {
    (void)unused; pthread_barrier_wait(&st_start);
    for (unsigned n = 0; !__atomic_load_n(&st_done, __ATOMIC_ACQUIRE); ++n) {
        st_mix(0.2f + (float)(n % 4) * 0.2f);
        if (!(n % 5)) sc_pfx_type_change(&st_owner, &st_native);
        if (!(n % 9)) sc_pfx_forget_owner(&st_owner);
        sched_yield();
    }
    return NULL;
}
static void *st_audio(void *unused) {
    (void)unused; pthread_barrier_wait(&st_start);
    while (!__atomic_load_n(&st_done, __ATOMIC_ACQUIRE)) {
        unsigned mode; int hold;
        struct sc_pfx_route *r = sc_pfx_audio_begin(&st_effect, &st_buffers[0], &mode, &hold, &st_native);
        if (hold) continue;
        if (r) CHECK(mode >= 1 && mode <= SC_PFX_FLANGER);
        sc_pfx_audio_end(&st_native);
        sched_yield(); /* the rest of an audio period: the gate is free between blocks */
    }
    return NULL;
}
static void test_route_handoff_stress(void) {
    tm_reset();
    __atomic_store_n(&st_done, 0, __ATOMIC_RELEASE);
    pthread_t c, c2, a;
    CHECK(!pthread_barrier_init(&st_start, NULL, 3));
    CHECK(!pthread_create(&c, NULL, st_control, NULL));
    CHECK(!pthread_create(&c2, NULL, st_control2, NULL));
    CHECK(!pthread_create(&a, NULL, st_audio, NULL));
    CHECK(!pthread_join(c, NULL)); CHECK(!pthread_join(c2, NULL)); CHECK(!pthread_join(a, NULL));
    CHECK(!pthread_barrier_destroy(&st_start));
    CHECK(__atomic_load_n(&sc_pfx_gate, __ATOMIC_ACQUIRE) == 0); /* gate free, nothing stranded */
#if defined(SC_PFX_HAS_WANTS)
    CHECK(!sc_pfx_destroying && !sc_pfx_bypass && !TM_SLOW_DESTROYS && !sc_pfx_want_overflow);
#elif defined(SC_PFX_HAS_TICKETS)
    CHECK(sc_pfx_next == sc_pfx_serving && !sc_pfx_fault && !sc_pfx_bypass); /* every caller served in time */
#endif
    tm_reset();
    puts("test_route_handoff_stress PASS (two control threads, one audio thread)");
}
#else
static void test_route_handoff_stress(void) {}
#endif


#ifdef SC_PFX_HAS_WANTS
/* REVIEW-GPT-7 probe: a live PX route holds the stock Mix at unity, the gate
 * is busy, a Mix is recorded, then a Type change: exactly one stock call (the
 * give-back, with the latest Mix); the next holder makes none more. Without
 * an override the recorded Mix stays recorded and the next holder makes the
 * one call. */
static int bt_owner, bt_effect, bt_handler;
static unsigned bt_calls, bt_last;
static void bt_stock_mix(void *h, unsigned mix) { (void)h; ++bt_calls; bt_last = mix; }
static void *bt_carrier(void *o) { return o == &bt_owner ? &bt_effect : NULL; }
static int bt_active(void *o) { return o == &bt_owner; }
static void bt_inputs(void *o, void **a, void **b) { (void)o; *a = *b = NULL; }
static const struct sc_pfx_native bt_native = { bt_carrier, bt_active, bt_stock_mix, bt_inputs, tm_neutral, tm_neutral };
static void test_busy_type_one_stock_call(void) {
    for (int held = 1; held >= 0; --held) {
        tm_reset();
        struct sc_pfx_route *r = &sc_pfx_routes[0], *live;
        sc_pfx_select(0, SC_PFX_FLANGER);
        CHECK(sc_pfx_bind(0, &bt_owner, &bt_effect));
        __atomic_store_n(&r->native_owner, (void *)&bt_owner, __ATOMIC_RELEASE);
        __atomic_store_n(&r->mix_handler, (void *)&bt_handler, __ATOMIC_RELEASE);
        __atomic_store_n(&r->mix, sc_pfx_bits(0.5f), __ATOMIC_RELEASE);
        __atomic_store_n(&r->native_override, (unsigned)held, __ATOMIC_RELEASE);
        bt_calls = 0;
        __atomic_store_n(&sc_pfx_gate, SC_PFX_AUDIO, __ATOMIC_SEQ_CST); /* another thread's block */
        CHECK(sc_pfx_mix_dispatch(&bt_owner, &bt_handler, 0.4f, &bt_native, &live) == SC_PFX_MIX_CONSUMED);
        CHECK(bt_calls == 0);
        sc_pfx_type_change(&bt_owner, &bt_native);
        CHECK(bt_calls == (unsigned)held);                              /* one give-back, or none */
        if (held) CHECK(bt_last == sc_pfx_bits(0.4f));                  /* with the latest Mix */
        CHECK(!__atomic_load_n(&r->native_override, __ATOMIC_SEQ_CST)); /* never left at unity */
        __atomic_store_n(&sc_pfx_gate, SC_PFX_FREE, __ATOMIC_SEQ_CST);
        unsigned mode; int hold;
        sc_pfx_audio_begin(&bt_effect, NULL, &mode, &hold, &bt_native); /* the next holder */
        if (!hold) sc_pfx_audio_end(&bt_native);
        CHECK(bt_calls == 1 && bt_last == sc_pfx_bits(0.4f)); /* exactly one stock call in all, the latest Mix */
        CHECK(!__atomic_load_n(&sc_pfx_pending, __ATOMIC_SEQ_CST));
    }
    tm_reset();
    printf("test_busy_type_one_stock_call %s (override held: 1 call at the Type change; none: 1 call by the next holder)\n",
           failures ? "FAIL" : "PASS");
}
/* SC_PFX_WANTS: every unit naming one owner in its route and another in its
 * handshake fits; one owner past SC_PFX_WANTS is counted (never silent) and
 * its Mix reaches stock unchanged. */
static void test_want_slots_bound(void) {
    static int owners[SC_PFX_WANTS + 1];
    int bad = failures;
    tm_reset();
    for (unsigned i = 0; i < 2 * SC_PFX_UNITS; ++i) CHECK(sc_pfx_post_mix(&owners[i], &bt_handler, sc_pfx_bits(0.5f)));
    CHECK(!sc_pfx_want_overflow);
    for (unsigned i = 2 * SC_PFX_UNITS; i < SC_PFX_WANTS; ++i) CHECK(sc_pfx_post_mix(&owners[i], &bt_handler, sc_pfx_bits(0.5f)));
    CHECK(!sc_pfx_want_overflow);
    CHECK(!sc_pfx_post_mix(&owners[SC_PFX_WANTS], &bt_handler, sc_pfx_bits(0.5f)) && sc_pfx_want_overflow == 1);
    tm_reset();
    printf("test_want_slots_bound %s (slots=%u: %u owners of %u units fit, one past the table is counted)\n",
           failures == bad ? "PASS" : "FAIL", (unsigned)SC_PFX_WANTS, 2u * SC_PFX_UNITS, (unsigned)SC_PFX_UNITS);
}
#else
static void test_busy_type_one_stock_call(void) {}
static void test_want_slots_bound(void) {}
#endif

static void test_route_interleavings(void);
static void test_null_owner(void) {
    int owner, effect;
    unsigned mode = 0;
    unsigned a = 0x35812340, b = 0x36045670;
    fresh_routes();
    CHECK(!sc_pfx_arm(0, 1, a, b));
    CHECK(!sc_pfx_challenge(NULL, sc_pfx_float(a)));
    CHECK(!sc_pfx_challenge(NULL, sc_pfx_float(b)));
    CHECK(!sc_pfx_bind_context(NULL, &effect));
    CHECK(!sc_pfx_enter(NULL, &mode));
    CHECK(sc_pfx_challenge(&owner, sc_pfx_float(a)));
    CHECK(sc_pfx_challenge(&owner, sc_pfx_float(b)));
    CHECK(sc_pfx_bind_context(&owner, &effect));
    sc_pfx_control(&owner, 0, 0.42f);
    sc_pfx_control(NULL, 0, 0.99f);
    sc_pfx_unbind_owner(NULL);
    sc_pfx_forget_owner(NULL);
    struct sc_pfx_route *r = sc_pfx_enter(&effect, &mode);
    CHECK(r == &sc_pfx_routes[0] && mode == 1);
    CHECK(sc_pfx_float(__atomic_load_n(&r->mix, __ATOMIC_ACQUIRE)) == 0.42f);
    if (r) sc_pfx_leave(r);
    sc_pfx_forget_owner(&owner);
    sc_pfx_select(0, 0);
}

static int concurrent_owner, concurrent_effect;
static pthread_barrier_t route_start;
static void *route_writer(void *unused) {
    (void)unused; pthread_barrier_wait(&route_start);
    for (unsigned n = 0; n < 20000; ++n) {
        if (!(n % 5)) sc_pfx_unbind_owner(&concurrent_owner);
        sc_pfx_arm(0, 1 + n % 5, 0x35800000, 0x36000000);
        sc_pfx_challenge(&concurrent_owner, sc_pfx_float(0x35800000));
        sc_pfx_challenge(&concurrent_owner, sc_pfx_float(0x36000000));
        sc_pfx_bind_context(&concurrent_owner, &concurrent_effect);
        sc_pfx_instance_prepare(&sc_pfx_routes[0].dsp);
        sc_pfx_control(&concurrent_owner, 0, 0.5f);
        sc_pfx_control(&concurrent_owner, 1, (float)(n % 100) / 100.0f);
    }
    return NULL;
}
static void *route_audio(void *unused) {
    (void)unused; pthread_barrier_wait(&route_start);
    for (unsigned n = 0; n < 2000; ++n) {
        unsigned mode;
        struct sc_pfx_route *r = sc_pfx_enter(&concurrent_effect, &mode);
        if (!r) continue;
        float l[64] = {0.1f}, right[64] = {0.2f};
        float mix = sc_pfx_float(__atomic_load_n(&r->mix, __ATOMIC_ACQUIRE));
        float param = sc_pfx_float(__atomic_load_n(&r->parameter, __ATOMIC_ACQUIRE));
        sc_pfx_process(&r->dsp, l, right, 64, mode, param, param, mix);
        for (unsigned i = 0; i < 64; ++i) if (!isfinite(l[i]) || !isfinite(right[i])) __atomic_fetch_add(&failures, 1, __ATOMIC_RELAXED);
        sc_pfx_leave(r);
    }
    return NULL;
}

static void test_concurrent_routes(void) {
    pthread_t writer, a, b;
    CHECK(!pthread_barrier_init(&route_start, NULL, 3));
    CHECK(!pthread_create(&writer, NULL, route_writer, NULL));
    CHECK(!pthread_create(&a, NULL, route_audio, NULL));
    CHECK(!pthread_create(&b, NULL, route_audio, NULL));
    CHECK(!pthread_join(writer, NULL)); CHECK(!pthread_join(a, NULL)); CHECK(!pthread_join(b, NULL));
    CHECK(!pthread_barrier_destroy(&route_start));
    sc_pfx_forget_owner(&concurrent_owner);
}

static struct sc_pfx_ms fx_ms;
static void test_dub_echo_ms_preserves_dry(void) {
    static const float wets[] = {0.0f, 0.5f, 1.0f};
    for (unsigned wi = 0; wi < 3; ++wi) {
        fresh_instance(&fx[0]);
        fx[0].time_ms = 500;
        sc_ms_prepare(&fx_ms);
        unsigned rng = 0x12345678u;
        double dot = 0.0, norm = 0.0, out_e = 0.0;
        for (unsigned n = 0; n < 25600; ++n) {
            rng = rng * 1664525u + 1013904223u;
            float dl = 0.25f * (float)((int)(rng >> 8) % 65536 - 32768) / 32768.0f;
            float l = dl, r = -dl;
            CHECK(prepared_process(&fx[0], &l, &r, 1, SC_PFX_DUB_ECHO, 0.5f, 0.5f, wets[wi]));
            CHECK(isfinite(l) && isfinite(r) && fabsf(l) <= 4.0f && fabsf(r) <= 4.0f);
            if (n >= 4096) {
                dot += (double)l * dl;
                norm += (double)dl * dl;
                out_e += (double)l * l;
            }
        }
        double dry_corr = dot / norm;
        double rms_ratio = sqrt(out_e / norm);
        CHECK(dry_corr > 0.95 && dry_corr < 1.05 && rms_ratio > 0.95 && rms_ratio < 1.05);
    }

    double tail_e[2] = {0.0, 0.0};
    static const float params[2] = {0.2f, 0.8f};
    for (unsigned pi = 0; pi < 2; ++pi) {
        fresh_instance(&fx[0]);
        fx[0].time_ms = 500;
        sc_ms_prepare(&fx_ms);
        unsigned rng = 0x9e3779b9u;
        double dot = 0.0, norm = 0.0, diff_e = 0.0;
        for (unsigned n = 0; n < 144000; ++n) {
            rng = rng * 1664525u + 1013904223u;
            float dl = 0.20f * (float)((int)(rng >> 8) % 65536 - 32768) / 32768.0f;
            float l = dl, r = -dl;
            CHECK(prepared_process(&fx[0], &l, &r, 1, SC_PFX_DUB_ECHO, 0.5f, params[pi], 1.0f));
            CHECK(isfinite(l) && isfinite(r) && fabsf(l) <= 4.0f && fabsf(r) <= 4.0f);
            if (n >= 98000) {
                dot += (double)l * dl;
                norm += (double)dl * dl;
                diff_e += (double)(l - dl) * (l - dl);
            }
        }
        double dry_corr = dot / norm;
        double off_dry_rms = sqrt(diff_e / 46000.0);
        CHECK(dry_corr > 0.80 && off_dry_rms > 0.01);
        tail_e[pi] = off_dry_rms;
    }
    CHECK(tail_e[1] > tail_e[0] + 0.001);

    fresh_instance(&fx[0]);
    fx[0].time_ms = 0;
    sc_ms_prepare(&fx_ms);
    unsigned rng = 0x55aa33ccu;
    float prev = 0.0f, max_step = 0.0f;
    double dot = 0.0, norm = 0.0;
    for (unsigned n = 0; n < 48000; ++n) {
        fx[0].time_ms = n < 8000 ? 0u : (n < 32000 ? 500u : 0u);
        float s = 0.2f * sinf((float)n * 0.02f);
        float l = s, r = -s;
        CHECK(prepared_process(&fx[0], &l, &r, 1, SC_PFX_DUB_ECHO, 0.25f, 0.5f, 1.0f));
        CHECK(isfinite(l) && isfinite(r) && fabsf(l) <= 4.0f && fabsf(r) <= 4.0f);
        if (n > 0) {
            float st = fabsf(l - prev);
            if (st > max_step) max_step = st;
        }
        prev = l;
    }
    CHECK(max_step < 0.08f);
    for (unsigned n = 0; n < 64000; ++n) {
        rng = rng * 1664525u + 1013904223u;
        float dl = 0.2f * (float)((int)(rng >> 8) % 65536 - 32768) / 32768.0f;
        float l = dl, r = -dl;
        fx[0].time_ms = n < 16000 ? 500u : (n < 40000 ? 0u : 500u);
        int mode = n < 48000 ? SC_PFX_DUB_ECHO : SC_PFX_SPACE;
        CHECK(prepared_process(&fx[0], &l, &r, 1, mode, 0.5f, 0.5f, 1.0f));
        CHECK(isfinite(l) && isfinite(r) && fabsf(l) <= 4.0f && fabsf(r) <= 4.0f);
        if (n >= 50560) {
            dot += (double)l * dl;
            norm += (double)dl * dl;
        }
    }
    CHECK(fx_ms.blend == 0.0f && (dot / norm) > 0.60);
    puts("test_dub_echo_ms_preserves_dry PASS");
}

/* ---------------------------------------------------------------------------
 * Two-thread interleaving explorer (REVIEW-GPT-4). An audio thread runs one
 * hook_flanger block on a carrier; a control thread runs one control event or
 * a pair of them. Each is a coroutine, and every atomic operation of the
 * protocol (the macros above), plus the block's render points, is a
 * scheduling point. From every seed state of the matrix, every schedule with
 * at most X bound preemptions is run (stateless DFS over the choice points;
 * switching at a thread's end is free), both threads starting first. Checked:
 * the block renders PX only over the unity carrier and stock only off unity,
 * and the carrier's stock Mix does not change while the block is in flight;
 * nothing calls a destroyed owner; at the end nothing is left queued with the
 * gate free; then sequential callbacks and the rules R1-R4 plus the stock-Mix
 * model of the matrix. The release-window run uses only the gate words as
 * scheduling points, with up to six preemptions.
 * ------------------------------------------------------------------------- */
#if !defined(__SANITIZE_THREAD__)
/* Interleaving explorer: thread 0 is the audio callback (hook_flanger blocks),
 * threads 1 and 2 are control threads running event programs. Every atomic
 * operation is a scheduling point; a stateless DFS runs every schedule with
 * at most `x_bound` preemptions. A control caller's wait step is a free
 * switch to the next thread (round robin), not a preemption. */
enum { X_POINTS = 2048, X_STACK = 256 * 1024, X_THREADS = 3 };
static ucontext_t x_main, x_ctx[X_THREADS];
static unsigned char x_stack[X_THREADS][X_STACK] __attribute__((aligned(16)));
static int x_cur, x_done[X_THREADS], x_nthreads = 2, x_active, x_carrier, x_render_token;
static unsigned char x_prefix[X_POINTS], x_taken[X_POINTS];
static unsigned x_plen, x_k, x_switches, x_bound, x_branch[X_POINTS * 2], x_nbranch, x_dry;
static const volatile void *x_filter[8];
static unsigned x_nfilter;
static const struct tm_event *x_progs[2];
static unsigned x_progs_n[2];
static unsigned long x_runs, x_bad_runs;
static struct tm_snap x_seed;
#ifndef SC_PFX_LEGACY
static unsigned x_seed_gate;
#endif
#ifdef SC_PFX_HAS_QUEUE
static unsigned x_seed_head, x_seed_tail;
#endif

static void x_swap(int from, int to) {
    x_cur = to;
    swapcontext(&x_ctx[from], &x_ctx[to]);
}
static unsigned x_audio_steps, x_in_block, x_force_render, x_blocks = 1;
static unsigned long x_stall, x_stalled; /* stall mode: control waits never run the audio thread */
static int x_stall_after_preempt;       /* the stall starts at the first preemption */
static unsigned x_waits[X_THREADS], x_wait_open[X_THREADS], x_passes[X_THREADS];
static const volatile void *x_last_addr[X_THREADS];
static int x_sneak_valid, x_audio_first_only;
static unsigned x_sneak_serving __attribute__((unused));
static unsigned char x_kind[X_THREADS];
static unsigned x_audio_max;
static unsigned long x_leftover_runs;
enum { X_AUDIO_STEPS = 8192, /* atomic steps one block may take, whatever the control threads do:
                              * SC_PFX_RELEASE_ROUNDS drains over SC_PFX_UNITS stages and SC_PFX_WANTS slots */
       X_DEADLINE = 32 };    /* wait steps a control caller may take before its deadline */
static void x_yield(const volatile void *addr) {
    if (!x_active) return;
    if (x_cur == 0 && x_in_block) ++x_audio_steps;
#ifndef SC_PFX_LEGACY
    if (x_cur > 0) { /* a control thread past its wait loop (it touches route words): its wait is over */
        x_last_addr[x_cur] = addr;
        int wait_word = addr == &sc_pfx_gate;
#if defined(SC_PFX_HAS_TICKETS)
        wait_word |= addr == &sc_pfx_next || addr == &sc_pfx_serving || addr == &sc_pfx_fault || addr == &sc_pfx_bypass;
#elif defined(SC_PFX_HAS_WANTS)
        wait_word |= addr == &sc_pfx_bypass || addr == &sc_pfx_destroying;
#endif
        if (!wait_word) x_wait_open[x_cur] = 0;
    }
#endif
    if (x_nfilter) {
        unsigned hit = 0;
        for (unsigned i = 0; i < x_nfilter; ++i) hit |= x_filter[i] == addr;
        if (!hit) return;
    }
    int others = 0;
    for (int t = 0; t < x_nthreads; ++t) others += t != x_cur && !x_done[t];
    if (!others || x_k >= X_POINTS) return;
    unsigned k = x_k++;
    unsigned char d = 0;
    if (k < x_plen) d = x_prefix[k];
    else if (x_switches < x_bound)
        for (int dd = 1; dd < x_nthreads; ++dd)
            if (!x_done[(x_cur + dd) % x_nthreads]) x_branch[x_nbranch++] = k | (unsigned)dd << 16;
    x_taken[k] = d;
    if (d) {
        int to = (x_cur + d) % x_nthreads;
        if (!x_done[to]) { ++x_switches; x_swap(x_cur, to); }
    }
}
static int x_owner_has_routes(int o) {
    void *owner = tm_owner(o), *effect = tm_effect(o);
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) {
        struct sc_pfx_route *r = &sc_pfx_routes[i];
        if (__atomic_load_n(&r->owner, __ATOMIC_RELAXED) != owner &&
            __atomic_load_n(&r->native_owner, __ATOMIC_RELAXED) != owner &&
            __atomic_load_n(&r->effect, __ATOMIC_RELAXED) != effect) continue;
#ifdef SC_PFX_HAS_WANTS
        /* A route that neither renders nor holds or owes the stock Mix leaves
         * the carrier to stock Engine (its Mix events take the stock path). */
        if (!tm_live(r) && !__atomic_load_n(&r->native_override, __ATOMIC_RELAXED) &&
            !__atomic_load_n(&r->restore_mix, __ATOMIC_RELAXED)) continue;
#endif
        return 1;
    }
    return 0;
}
static void x_next(void) { /* free switch to the next runnable thread, round robin */
    if (!x_active) return;
    for (int dd = 1; dd < x_nthreads; ++dd) {
        int to = (x_cur + dd) % x_nthreads;
        if (x_done[to]) continue;
        if (to == 0 && x_cur != 0 && x_stalled < x_stall && (!x_stall_after_preempt || x_switches)) {
            ++x_stalled; continue; /* audio stalled in its block */
        }
        x_swap(x_cur, to);
        return;
    }
}
static void x_note_wait(void) {
    if (!x_active || x_cur == 0) return;
    ++x_waits[x_cur];
    /* Engine runs the Mix, Type and challenge hooks on its real-time render
     * threads: only owner destruction and the poll worker (arm) may wait. */
    TM_CHECK(x_kind[x_cur] == TM_DESTROY || x_kind[x_cur] == TM_ARM || x_kind[x_cur] == TM_RESELECT);
    /* and that wait is bounded by one holder's section unless the holder stalls */
    if (!x_stall) TM_CHECK(x_waits[x_cur] != X_DEADLINE + 2);
#ifdef TM_HAS_WAIT
    if (x_last_addr[x_cur] == &sc_pfx_bypass) return; /* the poll worker waiting for a stock-path Mix */
#endif
    x_wait_open[x_cur] = 1;
}
static void x_block(void) { x_note_wait(); x_next(); } /* the wait of a header without a deadline */
#ifdef TM_HAS_WAIT
static int x_wait(struct sc_pfx_wait *w) {
    ++w->spins;
    x_note_wait();
    x_next();
    return w->spins > X_DEADLINE;
}
#endif
static void x_finish(int me) {
    x_done[me] = 1;
    for (int dd = 1; dd < x_nthreads; ++dd) {
        int to = (me + dd) % x_nthreads;
        if (!x_done[to]) { x_swap(me, to); return; }
    }
}
static void x_audio(void) {
    int o = x_carrier;
    for (unsigned blk = 0; blk < x_blocks; ++blk) {
        if (blk) x_next(); /* the rest of an audio period: the control threads run */
        if (tm.dying[o]) continue; /* Engine no longer renders a carrier it destroys */
        void *effect = tm_effect(o), *buffers = tm_buffers(o);
        unsigned mode;
        int hold;
        unsigned version = tm.ver[o];
        x_audio_steps = 0;
        x_in_block = 1;
        struct sc_pfx_route *r = sc_pfx_audio_begin(effect, buffers, &mode, &hold, &tm_native);
        if (hold) {
            x_in_block = 0;
            if (x_audio_steps > x_audio_max) x_audio_max = x_audio_steps;
            TM_CHECK(x_audio_steps <= X_AUDIO_STEPS);
            ++x_dry;
            continue; /* dry block: always safe */
        }
        /* At most one block may pass a waiting control caller: the one whose
         * gate check raced its ticket. */
        for (int t = 1; t < x_nthreads; ++t)
            if (x_wait_open[t] && !x_done[t]) { ++x_passes[t]; TM_CHECK(x_passes[t] <= 1); }
#ifdef SC_PFX_HAS_TICKETS
        if (sc_pfx_next != sc_pfx_serving) {
            TM_CHECK(!x_sneak_valid || x_sneak_serving != sc_pfx_serving); /* the head caller is passed once */
            x_sneak_valid = 1; x_sneak_serving = sc_pfx_serving;
        }
#endif
        int px = r && SC_PFX_RENDER_OVERRIDE(r);
        int involved = px || r || x_owner_has_routes(o);
        unsigned stock = tm.stock[o];
        /* (Engine never renders a carrier it destroys, and delivers an owner's
         * Type change between its blocks: the explorer exempts both overlaps.) */
        if (tm.ver[o] == version && !tm.dying[o] && !((tm_typed_mask >> o) & 1)) {
            if (px) TM_CHECK(stock == sc_pfx_bits(1.0f));   /* PX over the unity carrier: no double Wet/Dry */
            else TM_CHECK(stock != sc_pfx_bits(1.0f));      /* stock never at the unity Mix (full-wet Jet) */
        }
        for (unsigned step = 0; step < 3; ++step) {         /* the block renders */
            if (!step && !blk && x_force_render && !x_done[1]) x_swap(0, 1); /* named cases: a control thread runs here */
            x_yield(&x_render_token);
            /* Nothing changes the stock Mix of a PX-involved carrier in flight (a
             * carrier no route ever named keeps stock Engine behaviour). The one
             * exception is the policy: a block stalled past the deadline finishes
             * with what it read, while the fault state acts as stock does. */
            /* (A Type change gives the Mix back at once; Engine delivers it
             * between this owner's blocks, on its render thread.) */
            if (involved && tm.ver[o] == version && !tm.dying[o] && !TM_FAULT() && !((tm_typed_mask >> o) & 1))
                TM_CHECK(tm.stock[o] == stock);
        }
        sc_pfx_audio_end(&tm_native);
        x_in_block = 0;
        if (x_audio_steps > x_audio_max) x_audio_max = x_audio_steps;
        TM_CHECK(x_audio_steps <= X_AUDIO_STEPS); /* bounded, whatever the control threads do */
    }
    x_finish(0);
}
static void x_control(void) {
    int me = x_cur;
    for (unsigned i = 0; i < x_progs_n[me - 1]; ++i) {
        x_waits[me] = 0;
        x_kind[me] = x_progs[me - 1][i].kind;
        tm_step(x_progs[me - 1][i]);
        x_wait_open[me] = 0; x_passes[me] = 0;
    }
    x_finish(me);
}
static void x_restore_seed(void) {
    tm_load(&x_seed);
#ifndef SC_PFX_LEGACY
    __atomic_store_n(&sc_pfx_gate, x_seed_gate, __ATOMIC_SEQ_CST);
#endif
#ifdef SC_PFX_HAS_QUEUE
    __atomic_store_n(&sc_pfx_head, x_seed_head, __ATOMIC_SEQ_CST);
    sc_pfx_tail = x_seed_tail;
#endif
}
static int x_stranded(void) {
#ifndef SC_PFX_LEGACY
    int left = __atomic_load_n(&sc_pfx_gate, __ATOMIC_SEQ_CST) != 0; /* held after every thread ended */
#if defined(SC_PFX_HAS_TICKETS)
    left |= !TM_FAULT() && sc_pfx_next != sc_pfx_serving; /* a ticket nobody serves */
    left |= sc_pfx_bypass != 0;
#elif defined(SC_PFX_HAS_WANTS)
    left |= sc_pfx_bypass != 0 || sc_pfx_destroying != 0;
    /* Desired state left after every thread ended (its poster found the gate
     * busy after the last holder's last look): the next holder applies it,
     * here the sequential callbacks below, before they render. */
    if (__atomic_load_n(&sc_pfx_pending, __ATOMIC_SEQ_CST)) ++x_leftover_runs;
#endif
    return left;
#else
    unsigned left = 0;
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i)
        left += __atomic_load_n(&sc_pfx_routes[i].busy, __ATOMIC_SEQ_CST) || __atomic_load_n(&sc_pfx_routes[i].req, __ATOMIC_SEQ_CST);
    return left != 0;
#endif
}
/* Concurrent control programs (or a stall) leave which claim completed to
 * the schedule: take the outcome from the routes, the checks stay. */
static void x_sync_claims(void) {
    for (int o = 0; o < TM_OWNERS; ++o) {
        tm.claim[o] = -1;
        for (unsigned i = 0; i < SC_PFX_UNITS; ++i)
            if (TM_LOAD(sc_pfx_routes[i].owner) == tm_owner(o) && tm_live(&sc_pfx_routes[i])) tm.claim[o] = (int)i;
    }
}
static unsigned x_seed_id, x_labels, x_scenario_id;
static void x_label(int start) {
    if (x_labels >= 20000) return;
    ++x_labels;
    fprintf(stderr, "explorer-fail seed=%u carrier=%c start=%d threads=%d switches=%u programs:", x_seed_id, 'A' + x_carrier,
            start, x_nthreads, x_switches);
    unsigned trace = tm_trace_n;
    for (int t = 0; t + 1 < x_nthreads; ++t) {
        tm_trace_n = 0;
        for (unsigned i = 0; i < x_progs_n[t]; ++i) tm_trace[tm_trace_n++] = x_progs[t][i];
        if (t) fputs(" ||", stderr);
        tm_print_trace();
    }
    tm_trace_n = trace;
}
static void x_run(int start) {
    unsigned long before = tm_bad;
    x_restore_seed();
    unsigned trace = tm_trace_n;
    x_k = x_switches = x_nbranch = 0;
    x_stalled = 0;
    x_sneak_valid = 0;
    tm_typed_mask = 0;
    for (int t = 0; t < X_THREADS; ++t) {
        x_done[t] = t >= x_nthreads; x_waits[t] = x_wait_open[t] = x_passes[t] = 0; x_last_addr[t] = NULL;
    }
    for (int t = 0; t < x_nthreads; ++t) {
        getcontext(&x_ctx[t]);
        x_ctx[t].uc_stack.ss_sp = x_stack[t];
        x_ctx[t].uc_stack.ss_size = X_STACK;
        x_ctx[t].uc_link = &x_main;
        makecontext(&x_ctx[t], t ? x_control : x_audio, 0);
    }
    tm_quiet = 1;
    tm_stale_mailbox_ok = 1;
    x_active = 1;
    tm_yield_hook = x_yield;
    tm_block_hook = x_block;
    tm_switch_hook = x_next;
    tm_owner_busy[0] = tm_owner_busy[1] = 0;
#ifdef TM_HAS_WAIT
    tm_wait_hook = x_wait;
#endif
    x_cur = start;
    swapcontext(&x_main, &x_ctx[start]);
    tm_yield_hook = NULL;
    tm_block_hook = NULL;
    tm_wait_hook = NULL;
    tm_switch_hook = NULL;
    x_active = 0;
    TM_CHECK(!x_stranded()); /* nothing left held or waiting with nobody to carry it out */
    if (!x_stall) TM_CHECK(!TM_FAULT()); /* without a stalled holder no caller reaches its deadline */
#ifdef SC_PFX_HAS_WANTS
    if (!x_stall) TM_CHECK(!TM_SLOW_DESTROYS); /* a destruction waits only for a stalled holder */
    TM_CHECK(!sc_pfx_want_overflow);
#endif
    tm_quiet = 0;
    /* A claim recorded while the gate was busy makes its lookups when it is
     * applied; the outcome is read from the routes (all checks stay). */
    if (x_nthreads > 2 || x_stall || TM_HAS_DEFER) x_sync_claims();
    tm_callback(0); tm_callback(1);
    tm_rules();
    tm_stale_mailbox_ok = 0;
    tm_trace_n = trace;
    ++x_runs;
    if (tm_bad != before) {
        static unsigned last_scenario = ~0u;
        if (last_scenario != x_scenario_id) x_label(start);
        last_scenario = x_scenario_id;
        ++x_bad_runs;
    }
}
static void x_dfs(int start, const unsigned char *prefix, unsigned plen) {
    if (plen) memcpy(x_prefix, prefix, plen);
    x_plen = plen;
    x_run(start);
    unsigned n = x_nbranch;
    static unsigned branch_stack[64][X_POINTS * 2];
    static unsigned depth;
    unsigned *branch = branch_stack[depth];
    unsigned char taken[X_POINTS];
    memcpy(branch, x_branch, n * sizeof branch[0]);
    memcpy(taken, x_taken, sizeof taken);
    ++depth;
    for (unsigned i = 0; i < n; ++i) {
        unsigned k = branch[i] & 0xffffu;
        taken[k] = (unsigned char)(branch[i] >> 16);
        x_dfs(start, taken, k + 1);
        taken[k] = 0;
    }
    --depth;
}
static void x_scenario_n(const struct tm_event *seed, unsigned seed_n, const struct tm_event *prog, unsigned prog_n,
                         const struct tm_event *prog2, unsigned prog2_n, int carrier, unsigned bound, unsigned seed_id) {
    x_seed_id = seed_id;
    ++x_scenario_id;
    tm_reset();
    tm_run(seed, seed_n);
    tm_save(&x_seed);
#ifndef SC_PFX_LEGACY
    x_seed_gate = sc_pfx_gate;
#endif
#ifdef SC_PFX_HAS_QUEUE
    x_seed_head = sc_pfx_head; x_seed_tail = sc_pfx_tail;
#endif
    x_progs[0] = prog; x_progs_n[0] = prog_n;
    x_progs[1] = prog2; x_progs_n[1] = prog2_n;
    x_nthreads = prog2 ? 3 : 2;
    x_carrier = carrier; x_bound = bound;
    for (int start = 0; start < (x_audio_first_only ? 1 : x_nthreads); ++start) x_dfs(start, NULL, 0);
    x_nthreads = 2;
}
static void x_scenario(const struct tm_event *seed, unsigned seed_n, const struct tm_event *prog, unsigned prog_n,
                       int carrier, unsigned bound, unsigned seed_id) {
    x_scenario_n(seed, seed_n, prog, prog_n, NULL, 0, carrier, bound, seed_id);
}
/* Named control events during a block (REVIEW-GPT-3/4/5 cases): the block
 * starts, lets the control thread run at its first render point; it waits
 * for the gate (so nothing changes under the block) and runs its events once
 * the block ended. */
static void x_named(const struct tm_event *seed, unsigned seed_n, const struct tm_event *prog, unsigned prog_n) {
    x_force_render = 1;
    x_nfilter = 0;
    x_scenario(seed, seed_n, prog, prog_n, 0, 0, 100);
    x_force_render = 0;
}
static void test_route_interleavings(void) {
    enum { A = 0, B = 1, STOCK = 0, PX1 = 1, PX2 = 2 };
    struct sc_pfx_route *r0 = &sc_pfx_routes[0], *r1 = &sc_pfx_routes[1];
    unsigned long before = tm_bad;
    const struct tm_event live_a[] = {ARM(0, PX1), HS(0), MIX(A)};
    const struct tm_event pending[] = {ARM(0, PX1), HS(0), MIX(A), ARM(0, STOCK)};
    const struct tm_event claimed[] = {ARM(0, PX1), HS(0)};
    const struct tm_event moved[] = {ARM(0, PX1), HS(0), MIX(A), REASSIGN(0)};
    const struct tm_event p1[] = {ARM(0, PX2), HS(0)}, p2[] = {ARM(1, PX2), HS(1)}, p3[] = {DESTROY(A)};
    const struct tm_event p4[] = {TYPE(A, 0)}, p5[] = {MIX(A)}, p6[] = {ARM(0, STOCK), MIX(A)};
    const struct tm_event p7[] = {EV(TM_RESELECT, 0, PX2), HS(0)};
    x_named(pending, 4, p1, 2); TM_CHECK(tm_live(r0));                       /* claim after the block's restoration */
    x_named(live_a, 3, p2, 2); TM_CHECK(tm_live(r1) && TM_LOAD(r1->native_override) && !TM_LOAD(r0->native_owner));
    x_named(live_a, 3, p3, 1);                                              /* nothing calls the dead owner */
    x_named(live_a, 3, p4, 1); TM_CHECK(tm.stock[A] == tm.user[A]);        /* Type change after the block */
    x_named(claimed, 2, p5, 1); TM_CHECK(TM_LOAD(r0->native_override));    /* activation after the stock block */
    x_named(live_a, 3, p6, 2);                                              /* REVIEW-GPT-4 finding 3 */
    x_named(moved, 4, p7, 2); TM_CHECK(TM_LOAD(r0->owner) == tm_owner(B) && tm.stock[A] == tm.user[A]); /* finding 1 */
    tm_reset();
    printf("test_route_interleavings %s (claim, alias claim, destroy, type, activation, stock+mix, unit move; failed_checks=%lu)\n",
           tm_bad == before ? "PASS" : "FAIL", tm_bad - before);
    if (tm_bad != before) failures += (int)(tm_bad - before);
}

/* REVIEW-GPT-5: a control thread that keeps operating during blocks, and an
 * audio thread stalled inside a block while 66 events arrive. Round 9: none
 * of them waits; each is recorded and applied when the block lets the gate
 * go: every knob move (the last value) and the Type change, the claim; a
 * destruction waits (non-real-time) and, past its deadline, forgets the
 * owner without the gate. */
static unsigned long test_px_flood(void) {
    enum { A = 0, B = 1, STOCK = 0, PX1 = 1, PX2 = 2 };
    unsigned long runs = x_runs;
    const struct tm_event live_a[] = {ARM(0, PX1), HS(0), MIX(A)};
    const struct tm_event open0[] = {ARM(0, PX1)};
    const struct tm_event busy[3][8] = {
        {HS(0), MIX(A), TYPE(A, 0), TYPE(A, 1), ARM(1, PX2), HS(1), MIX(A), DESTROY(A)},
        {MIX(A), MIX(A), MIX(A), MIX(A), MIX(A), MIX(A), MIX(A), MIX(A)},
        {ARM(0, STOCK), ARM(0, PX2), HS(0), MIX(A), ARM(0, STOCK), MIX(A), ARM(0, PX1), HS(0)},
    };
    x_nfilter = 0;
    for (unsigned p = 0; p < 3; ++p) x_scenario(live_a, 3, busy[p], 8, 0, 1, 200 + p);
    struct tm_event flood[66]; /* 65 knob moves then a Type change: a lost one shows as the wrong stock Mix */
    for (unsigned i = 0; i < 65; ++i) flood[i] = MIX(A);
    flood[65] = TYPE(A, 0);
    const struct tm_event hs0[] = {HS(0)}, destroy_a[] = {DESTROY(A)}, mix_a[] = {MIX(A)}, type_a[] = {TYPE(A, 0)};
    x_stall = (1ul << 22) + 8; /* longer than any bounded wait: the holder never returns in time */
    x_audio_first_only = 1;    /* the block holds the gate first, then stalls */
    x_named(live_a, 3, flood, 66);
#ifdef SC_PFX_HAS_WANTS
    TM_CHECK(tm.stock[A] == tm.user[A] && !TM_SLOW_DESTROYS); /* the last knob value and the Type change landed */
#endif
    x_named(open0, 1, hs0, 1);                   /* a claim behind a stalled block binds when it ends */
#ifdef SC_PFX_HAS_WANTS
    TM_CHECK(tm_live(&sc_pfx_routes[0]));
#endif
    x_named(live_a, 3, destroy_a, 1);            /* a destruction behind it waits until the block has left */
#ifdef SC_PFX_DESTROY_SLOW_COUNTS
    TM_CHECK(sc_pfx_slow_destroys >= 1 && !sc_pfx_destroying);
#endif
    x_force_render = 1;                          /* two control callers behind the stalled block */
    x_scenario_n(live_a, 3, mix_a, 1, type_a, 1, 0, 0, 101);
#ifdef SC_PFX_HAS_WANTS
    TM_CHECK(tm.stock[A] == tm.user[A]);
#endif
    x_force_render = 0;
    x_audio_first_only = 0;
    x_stall = 0;
    /* REVIEW-GPT-7: a holder (owner B's block) stalls past the old 1 s deadline
     * while it applies owner A's recorded Mix, and A is destroyed on another
     * thread meanwhile. The destruction waits until the holder has left: the
     * holder's stock call reaches a live owner, never a freed one. */
    const struct tm_event live_ab[] = {ARM(0, PX1), HS(0), MIX(A), ARM(2, PX2), HS(2), MIX(B)};
    unsigned long slow_before = tm_slow_logs;
    x_stall = 4u * X_DEADLINE;   /* past the old deadline (X_DEADLINE steps) */
    x_stall_after_preempt = 1;
    x_force_render = 1;
    x_audio_first_only = 1;
    x_scenario_n(live_ab, 6, mix_a, 1, destroy_a, 1, B, 1, 102);
    x_audio_first_only = 0;
    x_force_render = 0;
    x_stall_after_preempt = 0;
    x_stall = 0;
#ifdef SC_PFX_DESTROY_SLOW_COUNTS
    TM_CHECK(tm_slow_logs > slow_before); /* it reported while it waited */
#else
    (void)slow_before;
#endif
    return x_runs - runs;
}

/* REVIEW-GPT-6: the control wait is bounded and fair, and every lookup and
 * change happens under the gate even with two control threads. */
static unsigned long test_px_two_callers(unsigned long *reacquire_runs) {
    enum { A = 0, B = 1, STOCK = 0, PX1 = 1, PX2 = 2 };
    unsigned long runs = x_runs;
    const struct tm_event live_a[] = {ARM(0, PX1), HS(0), MIX(A)};
    const struct tm_event live_ab[] = {ARM(0, PX1), HS(0), MIX(A), ARM(2, PX2), HS(2), MIX(B)};
    const struct tm_event open0[] = {ARM(0, PX1)};
    const struct tm_event mix_a[] = {MIX(A)}, mix_b[] = {MIX(B)}, type_a[] = {TYPE(A, 0)}, destroy_a[] = {DESTROY(A)};
    const struct tm_event hs0[] = {HS(0)}, hs0_mix[] = {HS(0), MIX(A)}, hs1[] = {ARM(1, PX2), HS(1)};
    const struct tm_event first[] = {ARM(0, PX1), HS(0), MIX(A)};
    /* A waiter against an audio thread that keeps taking the gate: four
     * blocks, up to three preemptions at the gate words. */
    x_blocks = 4;
    x_filter[0] = &sc_pfx_gate; x_nfilter = 1;
#if defined(SC_PFX_HAS_TICKETS)
    x_filter[1] = &sc_pfx_next; x_filter[2] = &sc_pfx_serving; x_nfilter = 3;
#elif defined(SC_PFX_HAS_WANTS)
    x_filter[1] = &sc_pfx_pending; x_filter[2] = &sc_pfx_destroying; x_nfilter = 3;
#endif
    x_scenario(live_a, 3, mix_a, 1, A, 3, 300);
    x_scenario(live_a, 3, type_a, 1, A, 3, 301);
    x_scenario(live_a, 3, destroy_a, 1, A, 3, 302);
    x_scenario_n(live_a, 3, mix_a, 1, type_a, 1, A, 3, 303);
    x_nfilter = 0;
    *reacquire_runs = x_runs - runs;
    /* Two control threads, every atomic operation a scheduling point. */
    x_blocks = 2;
    x_scenario_n(open0, 1, hs0, 1, destroy_a, 1, A, 1, 310);      /* claim against a destroy (finding 2) */
    x_scenario_n(open0, 1, hs0_mix, 2, destroy_a, 1, A, 1, 311);  /* claim + activation against a destroy */
    x_scenario_n(live_a, 3, mix_a, 1, destroy_a, 1, A, 1, 312);   /* Mix against a destroy */
    x_scenario_n(live_a, 3, type_a, 1, destroy_a, 1, A, 1, 313);  /* Type change against a destroy */
    x_scenario_n(open0, 1, hs0, 1, mix_a, 1, A, 1, 314);          /* claim against a knob on another thread */
    x_scenario_n(live_a, 3, mix_a, 1, mix_a, 1, A, 1, 315);       /* two waiters, one owner */
    x_scenario_n(live_a, 3, mix_a, 1, type_a, 1, A, 1, 316);
    x_scenario_n(live_ab, 6, mix_a, 1, mix_b, 1, B, 1, 317);      /* two owners */
    x_scenario_n(live_a, 3, hs1, 2, destroy_a, 1, A, 1, 318);     /* alias claim against a destroy */
    x_scenario_n(NULL, 0, first, 3, mix_a, 1, A, 1, 319);         /* first PX selection against a stock-path Mix */
    x_blocks = 1;
    return x_runs - runs - *reacquire_runs;
}

static void test_px_interleave(void) {
    enum { A = 0, B = 1, STOCK = 0, PX1 = 1, PX2 = 2 };
    static const struct tm_event seeds[8][8] = {
        {{0}},
        {ARM(0, PX1), HS(0), MIX(A)},
        {ARM(0, PX1), HS(0), MIX(A), ARM(0, STOCK)},
        {ARM(0, PX1), HS(0), MIX(A), ARM(1, PX2), HS(1)},
        {ARM(0, PX1), HS(0), MIX(A), ARM(2, PX2), HS(2), MIX(B)},
        {ARM(0, PX1), HS(0), MIX(A), REASSIGN(0)},
        {ARM(0, PX1), HS(0), MIX(A), ARM(0, STOCK), ARM(0, PX2)},
        {ARM(0, PX1), ARM(1, PX2)},
    };
    static const unsigned seed_n[8] = {0, 3, 4, 5, 6, 4, 5, 2};
    const struct tm_event events[] = {
        ARM(0, STOCK), ARM(0, PX1), ARM(0, PX2), ARM(1, STOCK), ARM(1, PX2), ARM(2, PX2),
        HS(0), HS(1), HS(2), MIX(A), MIX(B), TYPE(A, 0), TYPE(A, 1), TYPE(B, 0),
        DESTROY(A), DESTROY(B), REASSIGN(0), REASSIGN(1), CARRIER(A),
        EV(TM_RESELECT, 0, PX2), EV(TM_RESELECT, 1, PX2), EV(TM_RESELECT, 2, PX1)
    };
    const unsigned events_n = sizeof events / sizeof events[0];
    unsigned long start_bad = tm_bad, singles = 0, pairs = 0;
    x_nfilter = 0;
    for (unsigned sd = 0; sd < 8; ++sd)
        for (int carrier = 0; carrier < 2; ++carrier) {
            if (carrier && sd != 4 && sd != 5) continue;
            for (unsigned e = 0; e < events_n; ++e) { x_scenario(seeds[sd], seed_n[sd], &events[e], 1, carrier, 1, sd); ++singles; }
            for (unsigned e = 0; e < events_n; ++e)
                for (unsigned f = 0; f < events_n; ++f) {
                    struct tm_event pair[2] = { events[e], events[f] };
                    x_scenario(seeds[sd], seed_n[sd], pair, 2, carrier, 1, sd); ++pairs;
                }
        }
    unsigned long bound1_runs = x_runs;
    /* Release window: only the gate words are scheduling points; three
     * operations against one block's release, up to six preemptions. */
    static const struct tm_event floods[3][3] = {
        {TYPE(A, 0), TYPE(A, 1), TYPE(A, 0)},
        {MIX(A), MIX(A), MIX(A)},
        {ARM(1, PX2), HS(1), MIX(A)},
    };
#ifndef SC_PFX_LEGACY
    x_filter[0] = &sc_pfx_gate; x_nfilter = 1;
#ifdef SC_PFX_HAS_QUEUE
    x_filter[1] = &sc_pfx_head; x_nfilter = 2;
#endif
#if defined(SC_PFX_HAS_TICKETS)
    x_filter[1] = &sc_pfx_next; x_filter[2] = &sc_pfx_serving; x_nfilter = 3;
#elif defined(SC_PFX_HAS_WANTS)
    x_filter[1] = &sc_pfx_pending; x_filter[2] = &sc_pfx_destroying; x_nfilter = 3;
#endif
#else
    for (unsigned i = 0; i < 2; ++i) { x_filter[2 * i] = &sc_pfx_routes[i].busy; x_filter[2 * i + 1] = &sc_pfx_routes[i].req; }
    x_nfilter = 4;
#endif
    for (unsigned f = 0; f < 3; ++f) x_scenario(seeds[1], seed_n[1], floods[f], 3, A, 6, 1);
    x_nfilter = 0;
    unsigned long window_runs = x_runs - bound1_runs;
    unsigned long flood_runs = test_px_flood();
    unsigned long reacquire_runs = 0, two_runs = test_px_two_callers(&reacquire_runs);
    tm_reset();
    printf("test_px_interleave %s (seeds=8 singles=%lu pairs=%lu bound=1 runs=%lu; release window bound=6 runs=%lu; "
           "busy control thread + stalled blocks runs=%lu; events vs 4 audio blocks bound=3 runs=%lu; "
           "two control threads bound=1 runs=%lu; no wait on a render-thread hook, destruction waits <= %u steps; "
           "audio steps/block max=%u (bound %u); runs with state left for the next holder=%lu; dry_blocks=%u; "
           "failed_runs=%lu failed_checks=%lu)\n",
           tm_bad == start_bad ? "PASS" : "FAIL", singles, pairs, bound1_runs, window_runs, flood_runs, reacquire_runs,
           two_runs, (unsigned)X_DEADLINE + 1, x_audio_max, (unsigned)X_AUDIO_STEPS, x_leftover_runs, x_dry,
           x_bad_runs, tm_bad - start_bad);
    if (tm_bad != start_bad) failures += tm_bad - start_bad > 100000 ? 100000 : (int)(tm_bad - start_bad);
}
#else
static void test_px_interleave(void) { puts("test_px_interleave SKIP under TSan (coroutines; test_route_handoff_stress runs real threads)"); }
static void test_route_interleavings(void) { puts("test_route_interleavings SKIP under TSan (coroutines)"); }
#endif
#undef ARM
#undef HS
#undef MIX
#undef TYPE
#undef CB
#undef DESTROY
#undef REASSIGN
#undef CARRIER

int main(void) {
    test_wet_zero_fade(); test_worker_banks(); test_double_reset_no_prepare(); test_smoother_denormals(); test_arm_arm();
    test_modes(); test_space_beat_fx(); test_switch(); test_roll_time_increase(); test_routes(); test_shared_carrier_aliases(); test_route_state_matrix(); test_route_interleavings(); test_route_handoff_stress(); test_px_interleave(); test_busy_type_one_stock_call(); test_want_slots_bound(); test_null_owner(); test_concurrent_routes();
    test_dub_echo_ms_preserves_dry();
    pthread_t a, b;
    CHECK(!pthread_create(&a, NULL, independent, &fx[1]));
    CHECK(!pthread_create(&b, NULL, independent, &fx[2]));
    CHECK(!pthread_join(a, NULL)); CHECK(!pthread_join(b, NULL));
    printf("pioneer selector: %s (%d failures)\n", failures ? "FAIL" : "PASS", failures);
    return failures ? 1 : 0;
}
