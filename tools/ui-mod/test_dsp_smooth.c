/* gcc -std=c11 -O2 -Wall -Wextra -Werror -pthread tools/ui-mod/test_dsp_smooth.c -lm -o /tmp/test_dsp_smooth && /tmp/test_dsp_smooth
 * Also run once with -fsanitize=address,undefined and once with -fsanitize=thread. */
#define _GNU_SOURCE
#include <pthread.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "dsp_smooth.h"
#include "master_limiter.h"
#include "pioneer_fx.h"
#include "test_fx_memory.h"
#include "color_fx_route.h"

static int failures;
#define CHECK(cond) do { if (!(cond)) { fprintf(stderr, "%s:%d: %s\n", __FILE__, __LINE__, #cond); failures++; } } while (0)

static void test_finite(void)
{
    CHECK(sc_dsp_finite_f32(0.0f) && sc_dsp_finite_f32(-1.5f) && sc_dsp_finite_f32(3.0e38f));
    CHECK(!sc_dsp_finite_f32(NAN) && !sc_dsp_finite_f32(INFINITY) && !sc_dsp_finite_f32(-INFINITY));
    CHECK(sc_dsp_finite_f64(0.0) && sc_dsp_finite_f64(-1e300));
    CHECK(!sc_dsp_finite_f64((double)NAN) && !sc_dsp_finite_f64((double)INFINITY) && !sc_dsp_finite_f64(-(double)INFINITY));

    unsigned char raw[24] = {0};
    float f = 0.75f, bad = NAN;
    double d = -2.5;
    memcpy(raw + 1, &f, sizeof f);   /* unaligned on purpose */
    memcpy(raw + 5, &bad, sizeof bad);
    memcpy(raw + 9, &d, sizeof d);
    CHECK(sc_dsp_read_f32(raw, 1) == 0.75f);
    CHECK(sc_dsp_read_f32(raw, 5) == 0.0f);
    CHECK(sc_dsp_read_f64(raw, 9) == -2.5);
    CHECK(sc_dsp_read_f32(NULL, 0) == 0.0f && sc_dsp_read_f64(NULL, 8) == 0.0);

    float m0[4] = {0.25f, NAN, INFINITY, -0.5f};
    float m1[4] = {-INFINITY, 1.0f, -1.0f, NAN};
    float *mout[2] = {m0, m1};
    CHECK(sc_dsp_sanitize_master_planar(mout, 2, 4) == 4);
    CHECK(m0[0] == 0.25f && m0[1] == 0.0f && m0[2] == 0.0f && m0[3] == -0.5f);
    CHECK(m1[0] == 0.0f && m1[1] == 1.0f && m1[2] == -1.0f && m1[3] == 0.0f);
    CHECK(sc_dsp_sanitize_master_planar(mout, 2, 4) == 0);
    CHECK(sc_dsp_sanitize_master_planar(NULL, 2, 4) == 0);
}

static float phase_of(const unsigned char *gate)
{
    float v;
    memcpy(&v, gate + SC_DSP_AUTOGATE_PHASE_OFFSET, sizeof v);
    return v;
}

static void set_phase(unsigned char *gate, float v)
{
    memcpy(gate + SC_DSP_AUTOGATE_PHASE_OFFSET, &v, sizeof v);
}

static void test_autogate(void)
{
    static unsigned char gate[0x300], other[0x300]; // phase offset: 0x1e8 armhf, 0x260 AArch64
    set_phase(gate, 0.7f);
    set_phase(other, 0.3f);
    sc_dsp_autogate_pre_process(gate, 450);   /* first sight: nothing to undo */
    sc_dsp_autogate_pre_process(gate, 450);
    CHECK(phase_of(gate) == 0.7f);

    sc_dsp_fx_mark_transition(gate, 99);      /* not a transition kind */
    sc_dsp_autogate_pre_process(gate, 450);
    CHECK(phase_of(gate) == 0.7f);

    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_SWITCH);
    sc_dsp_autogate_pre_process(gate, 450);
    CHECK(phase_of(gate) == 0.0f);
    set_phase(gate, 0.4f);                     /* the gate runs on */
    sc_dsp_autogate_pre_process(gate, 450);    /* idempotent: one clear per transition */
    CHECK(phase_of(gate) == 0.4f);

    /* A gate first seen after the transition keeps its phase. */
    sc_dsp_autogate_pre_process(other, 450);
    CHECK(phase_of(other) == 0.3f);

    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_CHANGE);
    sc_dsp_autogate_pre_process(gate, 450);
    sc_dsp_autogate_pre_process(other, 450);
    CHECK(phase_of(gate) == 0.0f && phase_of(other) == 0.0f);

    /* More instances than slots never write out of bounds or crash. */
    static unsigned char many[12][0x300];
    for (int i = 0; i < 12; i++)
        sc_dsp_autogate_pre_process(many[i], 1);
    sc_dsp_autogate_pre_process(NULL, 1);
}

/* One ChannelDJFx-style effect: enter its slot (as the hook does per block). */
static struct sc_dsp_chain *enter(void *common)
{
    struct sc_dsp_chain *c = sc_dsp_chain_enter(common);
    CHECK(c != NULL);
    return c;
}

/* enter -> post -> exit, as the hook does for one block. */
static void post_on(void *common, float *const *in, float *const *out, uint32_t frames, uint32_t valid)
{
    struct sc_dsp_chain *c = enter(common);
    sc_dsp_fx_common_post_process(c, in, out, frames, valid);
    sc_dsp_chain_exit(c);
}

static int32_t ramp_of(void *common)
{
    struct sc_dsp_chain *c = enter(common);
    int32_t r = c ? c->ramp_remaining : -1;
    sc_dsp_chain_exit(c);
    return r;
}

static void test_post_process(void)
{
    enum { N = 300 };
    static float in_l[N], in_r[N], out_l[N], out_r[N];
    static char fx[8];
    float *in[2] = {in_l, in_r}, *out[2] = {out_l, out_r};

    /* A common seen for the first time ramps (it is usually the effect just
     * turned on); spend that ramp, then it passes through. */
    struct sc_dsp_chain *c = enter(&fx[0]);
    CHECK(c && c->ramp_remaining == SC_DSP_RAMP_FRAMES);
    sc_dsp_fx_common_post_process(c, in, out, N, N);
    sc_dsp_chain_exit(c);
    CHECK(enter(&fx[0]) == c && c->ramp_remaining == 0);
    sc_dsp_chain_exit(c);

    /* Not armed: NaN/Inf are cleaned, everything else stays. */
    for (int i = 0; i < N; i++) {
        in_l[i] = in_r[i] = 0.25f;
        out_l[i] = out_r[i] = 1.0f;
    }
    out_l[3] = NAN;
    out_r[4] = INFINITY;
    in_r[4] = NAN;   /* no finite dry sample: silence */
    out_l[5] = -INFINITY;
    sc_dsp_fx_common_post_process(c, in, out, N, N);
    CHECK(out_l[3] == 0.25f && out_r[4] == 0.0f && out_l[5] == 0.25f && out_l[6] == 1.0f && out_r[0] == 1.0f);

    /* Armed: a step from dry 0 to wet 1 becomes a 128-frame ramp, across two calls. */
    for (int i = 0; i < N; i++) {
        in_l[i] = in_r[i] = 0.0f;
        out_l[i] = out_r[i] = 1.0f;
    }
    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_TURN_ON);
    post_on(&fx[0], in, out, 100, 100);
    float *in2[2] = {in_l + 100, in_r + 100}, *out2[2] = {out_l + 100, out_r + 100};
    post_on(&fx[0], in2, out2, N - 100, N - 100);
    CHECK(out_l[0] == 0.0f && out_r[0] == 0.0f);
    float max_step = out_l[0];
    for (int i = 1; i < N; i++) {
        float step = out_l[i] - out_l[i - 1];
        CHECK(step >= 0.0f);
        CHECK(out_l[i] == out_r[i]);
        if (step > max_step)
            max_step = step;
    }
    CHECK(max_step <= 1.0f / SC_DSP_RAMP_FRAMES + 1e-6f);
    CHECK(fabsf(out_l[SC_DSP_RAMP_FRAMES - 1] - (float)(SC_DSP_RAMP_FRAMES - 1) / SC_DSP_RAMP_FRAMES) < 1e-6f);
    CHECK(out_l[SC_DSP_RAMP_FRAMES] == 1.0f && out_l[N - 1] == 1.0f);

    /* The ramp is spent: the next block passes through. */
    for (int i = 0; i < N; i++)
        out_l[i] = out_r[i] = 1.0f;
    post_on(&fx[0], in, out, N, N);
    CHECK(out_l[0] == 1.0f);

    /* In-place processing has no dry copy: only sanitized, ramp left armed. */
    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_TURN_OFF);
    c = enter(&fx[0]);
    sc_dsp_fx_common_post_process(c, out, out, N, N);
    CHECK(out_l[0] == 1.0f && c->ramp_remaining == SC_DSP_RAMP_FRAMES);
    sc_dsp_chain_exit(c);
    post_on(&fx[0], in, out, N, N);
    CHECK(out_l[0] == 0.0f);

    /* Not a transition kind: nothing re-arms. */
    sc_dsp_fx_mark_transition(NULL, 99);
    CHECK(ramp_of(&fx[0]) == 0);

    /* No chain, no buffers: no crash, and a NULL chain never ramps. */
    CHECK(sc_dsp_chain_enter(NULL) == NULL);
    sc_dsp_fx_common_post_process(NULL, NULL, NULL, N, N);
    for (int i = 0; i < N; i++)
        out_l[i] = out_r[i] = 1.0f;
    sc_dsp_fx_common_post_process(NULL, in, out, N, N);
    CHECK(out_l[0] == 1.0f);

    /* The hook snapshots only the first 128 dry frames of a large aliased block:
     * the ramp covers them, a NaN inside them takes the dry sample, one beyond
     * them falls back to silence, and nothing reads past dry_valid_frames. */
    enum { BIG = 4096 };
    static float big_out_l[BIG], big_out_r[BIG];
    float dry_l[SC_DSP_RAMP_FRAMES], dry_r[SC_DSP_RAMP_FRAMES];
    float *dry_pair[2] = {dry_l, dry_r}, *big_out[2] = {big_out_l, big_out_r};
    for (int i = 0; i < SC_DSP_RAMP_FRAMES; i++)
        dry_l[i] = dry_r[i] = 0.5f;
    for (int i = 0; i < BIG; i++)
        big_out_l[i] = big_out_r[i] = 1.0f;
    big_out_l[SC_DSP_RAMP_FRAMES + 72] = NAN;
    big_out_r[SC_DSP_RAMP_FRAMES + 1] = INFINITY;
    big_out_l[7] = NAN;
    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_SWITCH);
    c = enter(&fx[1]);
    sc_dsp_fx_common_post_process(c, dry_pair, big_out, BIG, SC_DSP_RAMP_FRAMES);
    sc_dsp_chain_exit(c);
    CHECK(big_out_l[0] == 0.5f);                                  /* ramp starts at dry */
    CHECK(sc_dsp_finite_f32(big_out_l[7]));
    CHECK(fabsf(big_out_l[SC_DSP_RAMP_FRAMES - 1] - (0.5f + 0.5f * (SC_DSP_RAMP_FRAMES - 1) / SC_DSP_RAMP_FRAMES)) < 1e-6f);
    CHECK(big_out_l[SC_DSP_RAMP_FRAMES] == 1.0f && big_out_l[BIG - 1] == 1.0f);
    CHECK(big_out_l[SC_DSP_RAMP_FRAMES + 72] == 0.0f && big_out_r[SC_DSP_RAMP_FRAMES + 1] == 0.0f);
    CHECK(c->ramp_remaining == 0);

    /* NaN in the snapshot itself reads as silence for the ramp. */
    dry_l[2] = NAN;
    for (int i = 0; i < SC_DSP_RAMP_FRAMES; i++)
        big_out_l[i] = big_out_r[i] = 1.0f;
    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_TURN_ON);
    post_on(&fx[1], dry_pair, big_out, SC_DSP_RAMP_FRAMES, SC_DSP_RAMP_FRAMES);
    CHECK(sc_dsp_finite_f32(big_out_l[2]) && big_out_l[2] > 0.0f && big_out_l[2] < 1.0f);

    /* dry_valid_frames 0 with a ramp armed: nothing is read, the ramp stays armed. */
    dry_l[2] = 0.5f;
    for (int i = 0; i < N; i++) {
        in_l[i] = in_r[i] = 0.0f;
        out_l[i] = out_r[i] = 1.0f;
    }
    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_TURN_ON);
    c = enter(&fx[1]);
    sc_dsp_fx_common_post_process(c, in, out, N, 0);
    CHECK(out_l[0] == 1.0f && c->ramp_remaining == SC_DSP_RAMP_FRAMES);
    /* dry_valid_frames beyond frames is clamped. */
    sc_dsp_fx_common_post_process(c, in, out, N, N * 4);
    sc_dsp_chain_exit(c);
    CHECK(out_l[0] == 0.0f && out_l[SC_DSP_RAMP_FRAMES] == 1.0f);

    /* Re-armed mid-ramp: the new transition restarts from dry, not where the old one stopped. */
    for (int i = 0; i < N; i++)
        out_l[i] = out_r[i] = 1.0f;
    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_TURN_ON);
    post_on(&fx[1], in, out, 64, 64);
    CHECK(out_l[63] > 0.4f && out_l[63] < 0.6f);
    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_TURN_OFF);
    for (int i = 0; i < N; i++)
        out_l[i] = out_r[i] = 1.0f;
    post_on(&fx[1], in, out, 64, 64);
    CHECK(out_l[0] == 0.0f);
}

/* Two commons on different threads: each ramps its own 128 frames, neither
 * swallows the other's count. */
static void test_two_chains(void)
{
    static char a_id, b_id;
    static float in_l[256], in_r[256], a_l[256], a_r[256], b_l[256], b_r[256];
    float *in[2] = {in_l, in_r}, *a[2] = {a_l, a_r}, *b[2] = {b_l, b_r};
    for (int i = 0; i < 256; i++) {
        in_l[i] = in_r[i] = 0.0f;
        a_l[i] = a_r[i] = b_l[i] = b_r[i] = 1.0f;
    }
    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_SWITCH);
    struct sc_dsp_chain *ca = enter(&a_id);
    struct sc_dsp_chain *cb = enter(&b_id);
    CHECK(ca != cb);
    sc_dsp_fx_common_post_process(ca, in, a, 50, 50);          /* A: frames 0..49 */
    sc_dsp_chain_exit(ca);
    sc_dsp_fx_common_post_process(cb, in, b, 128, 128);        /* B: all 128 in one block */
    sc_dsp_chain_exit(cb);
    CHECK(b_l[0] == 0.0f && fabsf(b_l[127] - 127.0f / 128.0f) < 1e-6f && cb->ramp_remaining == 0);
    float *in2[2] = {in_l + 50, in_r + 50}, *a2[2] = {a_l + 50, a_r + 50};
    post_on(&a_id, in2, a2, 206, 206);  /* A continues at frame 50 */
    CHECK(fabsf(a_l[50] - 50.0f / 128.0f) < 1e-6f);             /* B's ramp did not use up A's */
    CHECK(fabsf(a_l[127] - 127.0f / 128.0f) < 1e-6f && a_l[128] == 1.0f && ca->ramp_remaining == 0);
    CHECK(enter(&b_id) == cb && cb->ramp_remaining == 0);       /* A finishing did not re-arm B */
    sc_dsp_chain_exit(cb);
}

static void reset_chains(void)
{
    memset(sc_dsp_state()->chain, 0, sizeof sc_dsp_state()->chain);
}

/* Enter and leave: the slot a common holds, or NULL. */
static struct sc_dsp_chain *slot_of(void *common)
{
    struct sc_dsp_chain *c = sc_dsp_chain_enter(common);
    sc_dsp_chain_exit(c);
    return c;
}

/* More live commons than slots: no eviction, no out-of-bounds write; the extra
 * one gets no chain and its block is only sanitized. */
static void test_chain_full(void)
{
    static char many[SC_DSP_CHAIN_SLOTS + 1];
    static float in_l[8], in_r[8], out_l[8], out_r[8];
    float *in[2] = {in_l, in_r}, *out[2] = {out_l, out_r};
    struct sc_dsp_chain *first = NULL;
    int taken = 0;
    reset_chains();                                               /* only this test's commons */
    for (size_t i = 0; i < sizeof many; i++) {
        struct sc_dsp_chain *c = slot_of(&many[i]);
        if (!i)
            first = c;
        taken += c != NULL;
    }
    CHECK(taken == SC_DSP_CHAIN_SLOTS);                           /* the extra one got none */
    CHECK(slot_of(&many[0]) == first);                            /* a known common keeps its slot */
    static char late;
    CHECK(slot_of(&late) == NULL);                                /* full: no slot, no eviction */
    /* A slot synced after the caller sampled gen is ahead, not stale (no unsigned wrap). */
    struct sc_dsp_chain *ahead = slot_of(&many[1]);
    uint32_t keep = sc_dsp_state()->generation;
    if (ahead)
        ahead->generation = keep + 1u;
    CHECK(slot_of(&late) == NULL);
    if (ahead)
        ahead->generation = keep;
    /* Fewer events than the threshold reclaim nothing; reaching it frees stale slots. */
    for (int i = 0; i < SC_DSP_CHAIN_STALE_GENERATIONS - 1; i++)
        sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_SWITCH);
    CHECK(slot_of(&many[0]) == first);
    CHECK(slot_of(&late) == NULL);
    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_SWITCH);
    CHECK(slot_of(&many[0]) == first);
    struct sc_dsp_chain *reclaimed = sc_dsp_chain_enter(&late);
    CHECK(reclaimed && reclaimed != first && reclaimed->ramp_remaining == SC_DSP_RAMP_FRAMES);
    CHECK(reclaimed && reclaimed->self == &late);
    sc_dsp_chain_exit(reclaimed);
    CHECK(slot_of(&many[0]) == first);                            /* the live one kept its slot */
    for (int i = 0; i < 8; i++) {
        in_l[i] = in_r[i] = 0.25f;
        out_l[i] = 1.0f;
        out_r[i] = i == 2 ? NAN : 1.0f;
    }
    sc_dsp_fx_common_post_process(NULL, in, out, 8, 8);
    CHECK(out_l[0] == 1.0f && out_r[2] == 0.25f);                 /* sanitized, not ramped */
}

/* A slot a call still holds is never taken over, however many FX events pass,
 * and the same common overlapping itself gets no chain (only sanitized). */
static void test_chain_busy(void)
{
    static char many[2 * SC_DSP_CHAIN_SLOTS];
    static float in_l[8], in_r[8], out_l[8], out_r[8];
    float *in[2] = {in_l, in_r}, *out[2] = {out_l, out_r};
    reset_chains();
    for (int i = 0; i < SC_DSP_CHAIN_SLOTS; i++)
        CHECK(slot_of(&many[i]) != NULL);
    struct sc_dsp_chain *held = sc_dsp_chain_enter(&many[0]);     /* in flight, not exited */
    CHECK(held && held->busy == 1);
    for (int i = 0; i < 3 * SC_DSP_CHAIN_STALE_GENERATIONS; i++)
        sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_SWITCH);
    /* Every other slot is now stale and gets reused; the held one must not be. */
    int refused = 0;
    for (int i = SC_DSP_CHAIN_SLOTS; i < 2 * SC_DSP_CHAIN_SLOTS; i++) {
        struct sc_dsp_chain *c = sc_dsp_chain_enter(&many[i]);
        CHECK(c != held);
        refused += c == NULL;
        sc_dsp_chain_exit(c);
    }
    CHECK(refused == 1 && held->self == &many[0] && held->busy == 1);
    /* Same common again while in flight: no chain, sanitize only. */
    CHECK(sc_dsp_chain_enter(&many[0]) == NULL);
    CHECK(held->busy == 1);                                       /* the failed try did not release it */
    for (int i = 0; i < 8; i++) {
        in_l[i] = in_r[i] = 0.25f;
        out_l[i] = 1.0f;
        out_r[i] = i == 3 ? INFINITY : 1.0f;
    }
    sc_dsp_fx_common_post_process(NULL, in, out, 8, 8);
    CHECK(out_l[0] == 1.0f && out_r[3] == 0.25f);
    sc_dsp_chain_exit(held);
    CHECK(held->busy == 0);
    /* Once released it is stale and free to reuse. */
    static char fresh;
    struct sc_dsp_chain *c = sc_dsp_chain_enter(&fresh);
    CHECK(c == held && c->self == &fresh && c->ramp_remaining == SC_DSP_RAMP_FRAMES);
    sc_dsp_chain_exit(c);
    sc_dsp_chain_exit(NULL);                                      /* NULL-safe */
}

/* Real threads: several "render" threads run enter/post/exit over a shared set
 * of commons (so some overlap on the same one) while another keeps firing FX
 * events. Under -fsanitize=thread this reports any unsynchronised slot access;
 * `inside` is deliberately plain, so a second owner of one slot would race. */
enum { THREADS = 4, COMMONS = 40, ITERS = 20000, BLOCK = 192 };
static char thread_commons[COMMONS];
static int inside[SC_DSP_CHAIN_SLOTS];
static volatile int stop_events;

static void *render_thread(void *arg)
{
    uintptr_t bad = 0;
    unsigned seed = (unsigned)(uintptr_t)arg * 2654435761u + 1;
    float in_l[BLOCK], in_r[BLOCK], out_l[BLOCK], out_r[BLOCK];
    float *in[2] = {in_l, in_r}, *out[2] = {out_l, out_r};
    for (int it = 0; it < ITERS; it++) {
        seed = seed * 1103515245u + 12345u;
        void *common = &thread_commons[(seed >> 16) % COMMONS];
        for (int i = 0; i < BLOCK; i++) {
            in_l[i] = in_r[i] = 0.0f;
            out_l[i] = out_r[i] = i == 5 ? NAN : 1.0f;
        }
        struct sc_dsp_chain *c = sc_dsp_chain_enter(common);
        if (c) {
            int idx = (int)(c - sc_dsp_state()->chain);
            if (++inside[idx] != 1) bad++;
            if (c->self != common || c->ramp_remaining < 0 || c->ramp_remaining > SC_DSP_RAMP_FRAMES) bad++;
        }
        sc_dsp_fx_common_post_process(c, in, out, BLOCK, BLOCK);
        if (c)
            inside[(int)(c - sc_dsp_state()->chain)]--;
        sc_dsp_chain_exit(c);
        for (int i = 0; i < BLOCK; i++)
            if (!sc_dsp_finite_f32(out_l[i]) || !sc_dsp_finite_f32(out_r[i]) ||
                out_l[i] < 0.0f || out_l[i] > 1.0f) {
                bad++;
                break;
            }
    }
    return (void *)bad;
}

static void *event_thread(void *arg)
{
    (void)arg;
    unsigned n = 0;
    while (!__atomic_load_n(&stop_events, __ATOMIC_ACQUIRE)) {
        sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_CHANGE);
        void *effect = &thread_commons[n++ % COMMONS]; /* a mark that names its chain, beside it */
        sc_dsp_fx_mark_effects(&effect, 1, 0, SC_DSP_FX_TRANSITION_SWITCH);
        sched_yield();
    }
    return NULL;
}

static void test_chain_threads(void)
{
    pthread_t render[THREADS], events;
    reset_chains();
    memset(inside, 0, sizeof inside);
    __atomic_store_n(&stop_events, 0, __ATOMIC_RELEASE);
    CHECK(pthread_create(&events, NULL, event_thread, NULL) == 0);
    for (uintptr_t t = 0; t < THREADS; t++)
        CHECK(pthread_create(&render[t], NULL, render_thread, (void *)(t + 1)) == 0);
    for (int t = 0; t < THREADS; t++) {
        void *bad = NULL;
        pthread_join(render[t], &bad);
        CHECK(bad == NULL);
    }
    __atomic_store_n(&stop_events, 1, __ATOMIC_RELEASE);
    pthread_join(events, NULL);
    for (int i = 0; i < SC_DSP_CHAIN_SLOTS; i++)
        CHECK(sc_dsp_state()->chain[i].busy == 0);                /* every try was paired with an exit */
}

static void test_fader(void)
{
    enum { FRAMES = 450, FLOATS = 2 * FRAMES };
    static float from[FLOATS], to[FLOATS], out[FLOATS], stock[FLOATS];
    for (int i = 0; i < FLOATS; i++) {
        from[i] = 0.0f;
        to[i] = 1.0f;
    }
    const double w0 = 0.2, w1 = 0.3, step = (w1 - w0) / FRAMES;
    sc_dsp_fader_smooth_block(from, to, out, FLOATS, w0, w1);
    for (int i = 0; i < FLOATS; i++)
        stock[i] = (float)w1;  /* stock: one weight for the whole period */
    CHECK(fabs(out[0] - (w0 + step)) < 1e-6);
    CHECK(fabs(out[FLOATS - 1] - w1) < 1e-6);          /* ends where the next block starts */
    double worst = 0.0;
    for (int f = 0; f < FRAMES; f++) {
        CHECK(out[2 * f] == out[2 * f + 1]);              /* L and R share a weight */
        if (f) {
            double d = fabs(out[2 * f] - out[2 * f - 2] - step);
            if (d > worst)
                worst = d;
        }
    }
    CHECK(worst < 1e-6);                                   /* no stair inside the block */
    CHECK(fabs(stock[0] - out[0]) > 0.09);                  /* the stock step it replaces */

    /* In place, odd length: the lone last sample is its own frame and reaches w_end. */
    float buf[5] = {0, 0, 0, 0, 0};
    float one[5] = {1, 1, 1, 1, 1};
    sc_dsp_fader_smooth_block(buf, one, buf, 5, 0.0, 0.9);
    CHECK(fabsf(buf[0] - 0.3f) < 1e-6f && buf[0] == buf[1] && fabsf(buf[4] - 0.9f) < 1e-6f);

    /* Clamped above 1. */
    sc_dsp_fader_smooth_block(from, to, out, 4, 0.5, 1.5);
    CHECK(out[3] == 1.0f);

    /* Invalid arguments leave out alone. */
    float keep[4] = {7, 7, 7, 7};
    sc_dsp_fader_smooth_block(from, to, keep, 4, 0.5, 0.5);
    sc_dsp_fader_smooth_block(from, to, keep, 4, 1.0, 1.2);
    sc_dsp_fader_smooth_block(from, to, keep, 4, -0.1, 0.5);
    sc_dsp_fader_smooth_block(from, to, keep, 4, (double)NAN, 0.5);
    sc_dsp_fader_smooth_block(from, to, keep, 1, 0.0, 0.5);
    sc_dsp_fader_smooth_block(NULL, to, keep, 4, 0.0, 0.5);
    CHECK(keep[0] == 7 && keep[3] == 7);
}

/* #54: one Flanger-like block, dry level measured before, dipped in place. */
static void flanger_block(void *self, float *l, float *r, uint32_t n, float dip, uint32_t *t)
{
    float *buf[2] = {l, r};
    for (uint32_t i = 0; i < n; i++, (*t)++)
        l[i] = r[i] = 0.25f * sinf((float)*t * 0.01f);
    float dry = sc_dsp_block_energy(buf, n);
    for (uint32_t i = 0; i < n; i++) { l[i] *= dip; r[i] *= dip; }
    sc_dsp_makeup_apply(self, buf, n, dry);
}

static void test_flanger_makeup(void)
{
    enum { B = 128 };
    static float l[B], r[B];
    float *buf[2] = {l, r};
    static char fx[4];
    uint32_t t = 0;
    memset(sc_dsp_state(), 0, sizeof *sc_dsp_state());
    /* A 0.6x dip converges back to the dry level within a few hundred ms. */
    for (int i = 0; i < 2000; i++) flanger_block(&fx[0], l, r, B, 0.6f, &t);
    float in = 0.0f, out = 0.0f;
    for (int i = 0; i < 100; i++) {
        uint32_t t0 = t;
        flanger_block(&fx[0], l, r, B, 0.6f, &t);
        out += sc_dsp_block_energy(buf, B);
        t = t0;
        for (uint32_t k = 0; k < B; k++, t++) l[k] = r[k] = 0.25f * sinf((float)t * 0.01f);
        in += sc_dsp_block_energy(buf, B);
    }
    CHECK(fabsf(sqrtf(out / in) - 1.0f) < 0.02f);
    /* No dip, or a louder block: bit-exact passthrough, never attenuated. */
    for (float dip = 1.0f; dip <= 1.5f; dip += 0.5f) {
        flanger_block(&fx[1], l, r, B, dip, &t);
        float want = 0.25f * sinf((float)(t - 1) * 0.01f) * dip;
        CHECK(l[B - 1] == want && r[B - 1] == want);
    }
    /* A deep dip is capped at +6 dB; silence and non-finite input change nothing. */
    for (int i = 0; i < 2000; i++) flanger_block(&fx[2], l, r, B, 0.1f, &t);
    CHECK(sc_dsp_state()->makeup[2].gain <= SC_DSP_MAKEUP_MAX && sc_dsp_state()->makeup[2].gain > 1.9f);
    memset(l, 0, sizeof l); memset(r, 0, sizeof r);
    sc_dsp_makeup_apply(&fx[3], buf, B, 0.0f);
    sc_dsp_makeup_apply(&fx[3], buf, B, NAN);
    sc_dsp_makeup_apply(NULL, buf, B, 1.0f);
    sc_dsp_makeup_apply(&fx[3], NULL, B, 1.0f);
    CHECK(l[0] == 0.0f && r[B - 1] == 0.0f);
    /* The gain moves linearly within a block: no step at a block boundary. */
    flanger_block(&fx[0], l, r, B, 0.6f, &t);
    CHECK(sc_dsp_state()->makeup[0].gain > 1.6f && sc_dsp_state()->makeup[0].gain < 1.72f);
    /* A finite wet spike can still overflow the float energy sum. The next
     * good block must be able to resume following a different dip. */
    l[0] = 1.0e20f;
    sc_dsp_makeup_apply(&fx[0], buf, B, 0.01f);
    CHECK(fabsf(l[0]) <= SC_DSP_SWEEP_SAMPLE_LIMIT);
    for (int i = 0; i < 2000; i++) flanger_block(&fx[0], l, r, B, 1.0f, &t);
    CHECK(isfinite(sc_dsp_state()->makeup[0].wet));
    CHECK(fabsf(sc_dsp_state()->makeup[0].gain - 1.0f) < 0.01f);

    /* More instances than slots: the table recycles, nothing breaks. */
    static char many[SC_DSP_MAKEUP_SLOTS * 2];
    for (unsigned i = 0; i < sizeof many; i++) flanger_block(&many[i], l, r, B, 0.5f, &t);
    for (uint32_t k = 0; k < B; k++) CHECK(sc_dsp_finite_f32(l[k]) && fabsf(l[k]) <= 0.5f);
}

static void *flanger_thread(void *arg)
{
    float l[64], r[64];
    uint32_t t = 0;
    for (int i = 0; i < 20000; i++) flanger_block(arg, l, r, 64, 0.7f, &t);
    return NULL;
}

static void test_flanger_threads(void)
{
    /* Each render thread its own instance, plus two sharing one (busy slot skipped). */
    static char fx[3];
    pthread_t th[4];
    void *who[4] = {&fx[0], &fx[1], &fx[2], &fx[2]};
    memset(sc_dsp_state(), 0, sizeof *sc_dsp_state());
    for (int i = 0; i < 4; i++) CHECK(!pthread_create(&th[i], NULL, flanger_thread, who[i]));
    for (int i = 0; i < 4; i++) CHECK(!pthread_join(th[i], NULL));
    for (int i = 0; i < SC_DSP_MAKEUP_SLOTS; i++) {
        const struct sc_dsp_makeup *m = &sc_dsp_state()->makeup[i];
        CHECK(!m->busy && (!m->self || (m->gain >= 1.0f && m->gain <= SC_DSP_MAKEUP_MAX)));
    }
}

/* #58 master soft clipper / peak limiter. */
static void test_master_limiter(void)
{
    /* Curve: bit-exact up to the knee, C1 at the knee, monotonic, flat into the ceiling. */
    for (float x = 0.0f; x <= SC_LIM_KNEE; x += 0.001f)
        CHECK(sc_lim_clip(x) == x && sc_lim_clip(-x) == -x);
    const float h = 1e-4f;
    CHECK(fabsf((sc_lim_clip(SC_LIM_KNEE + h) - SC_LIM_KNEE) / h - 1.0f) < 0.01f);
    CHECK((sc_lim_clip(SC_LIM_SAT) - sc_lim_clip(SC_LIM_SAT - h)) / h < 0.01f);
    float prev = 0.0f, max_slope = 0.0f, max_bend = 0.0f, prev_slope = 1.0f;
    for (int i = 1; i <= 20000; i++) {
        float x = 2.0f * (float)i / 20000.0f, y = sc_lim_clip(x), slope = (y - prev) / (2.0f / 20000.0f);
        CHECK(y >= prev - 1e-6f && y <= SC_LIM_CEIL); /* 1 ulp of rounding on the flat top */
        if (slope > max_slope) max_slope = slope;
        if (fabsf(slope - prev_slope) > max_bend) max_bend = fabsf(slope - prev_slope);
        prev = y, prev_slope = slope;
    }
    CHECK(max_slope < 1.01f);
    CHECK(max_bend < 0.01f); /* no slope jump anywhere: a hard clip jumps by 1 */
    CHECK(sc_lim_clip(NAN) == 0.0f && sc_lim_clip(INFINITY) == 0.0f && sc_lim_clip(-INFINITY) == 0.0f);

    /* +6 dB overdriven sine: peaks stay at or below -0.1 dBFS and finite, and the
     * harsh high harmonics (7th..21st) are far below a hard clip at the same
     * ceiling. 9600 frames hold exactly 100 periods of 1 kHz at 96 kHz. */
    enum { N = 9600 };
    static float l[N], r[N], hard[N];
    struct sc_lim s = {0};
    float peak = 0.0f;
    for (int i = 0; i < N; i++) {
        float x = 2.0f * sinf(2.0f * 3.14159265f * 1000.0f * (float)i / 96000.0f);
        l[i] = x, r[i] = 0.5f * x;
        hard[i] = x > SC_LIM_CEIL ? SC_LIM_CEIL : x < -SC_LIM_CEIL ? -SC_LIM_CEIL : x;
    }
    sc_lim_planar(&s, l, r, N);
    for (int i = 0; i < N; i++) {
        CHECK(isfinite(l[i]) && isfinite(r[i]));
        if (fabsf(l[i]) > peak) peak = fabsf(l[i]);
        CHECK(fabsf(r[i]) <= SC_LIM_KNEE); /* linked: the quieter side is only turned down */
    }
    CHECK(peak <= SC_LIM_CEIL && peak > 0.95f);
    double soft_hi = 0.0, hard_hi = 0.0;
    for (int k = 7; k <= 21; k += 2) {
        double sr = 0, si = 0, hr = 0, hi = 0;
        for (int i = 0; i < N; i++) {
            double w = 2.0 * 3.14159265358979 * 100.0 * k * i / N;
            sr += l[i] * cos(w), si += l[i] * sin(w);
            hr += hard[i] * cos(w), hi += hard[i] * sin(w);
        }
        soft_hi += sr * sr + si * si, hard_hi += hr * hr + hi * hi;
    }
    CHECK(soft_hi < 0.25 * hard_hi); /* measured 9.9 dB less high-order energy; require 6 */

    /* After the overdrive stops, the envelope releases back to unity. */
    for (int i = 0; i < N; i++) l[i] = r[i] = 0.5f;
    sc_lim_planar(&s, l, r, N);
    CHECK(s.env == 0.0f && l[N - 1] == 0.5f && r[N - 1] == 0.5f);

    /* Below the knee nothing is touched, bit for bit; a lone channel works too. */
    float quiet[256], copy[256];
    for (int i = 0; i < 256; i++) quiet[i] = copy[i] = 0.84f * sinf((float)i * 0.37f);
    struct sc_lim d = {0};
    sc_lim_planar(&d, quiet, NULL, 256);
    CHECK(!memcmp(quiet, copy, sizeof quiet));
    sc_lim_planar(NULL, quiet, NULL, 256);
    sc_lim_planar(&d, NULL, quiet, 256);
    CHECK(!memcmp(quiet, copy, sizeof quiet));

    /* NaN/Inf become silence and do not poison the envelope. */
    float bl[3] = {NAN, INFINITY, 0.5f}, br[3] = {-INFINITY, 0.25f, NAN};
    struct sc_lim e = {0};
    sc_lim_planar(&e, bl, br, 3);
    CHECK(bl[0] == 0.0f && bl[1] == 0.0f && bl[2] == 0.5f && br[0] == 0.0f && br[1] == 0.25f && br[2] == 0.0f);
    CHECK(e.env == 0.0f);
}

/* #64 Auto-Gain into the #58 limiter, the way hook_master_output runs them. */
/* Numbers next to 0 become 0, as in many programs' audio threads. Returns what was set before. */
static unsigned long flush_to_zero(int on, unsigned long before)
{
    unsigned long was = 0;
#if defined(__aarch64__)
    __asm__ volatile("mrs %0, fpcr" : "=r"(was));
    __asm__ volatile("msr fpcr, %0" : : "r"(on ? was | 1ul << 24 : before));
#elif defined(__arm__)
    __asm__ volatile("vmrs %0, fpscr" : "=r"(was));
    __asm__ volatile("vmsr fpscr, %0" : : "r"(on ? was | 1ul << 24 : before));
#elif defined(__SSE__)
    unsigned v;
    __asm__ volatile("stmxcsr %0" : "=m"(v));
    was = v;
    v = on ? v | 0x8040u : (unsigned)before;
    __asm__ volatile("ldmxcsr %0" : : "m"(v));
#endif
    return was;
}

/* #506, second reader: one broken sample, as great as a number can be. The gain went to 0, which read as "not started": full level at once. Or it stayed next
 * to 0 and took six minutes to come back. */
static void test_room_broken_sample(void)
{
    enum { B = 225 };
    static float l[B], r[B];
    static const unsigned rates[] = {44100, 48000, 96000};
    static const float broken[] = {3.0e38f, -3.0e38f, 1.0e20f, 11.0f};
    for (unsigned k = 0; k < 3 * 4 * 2; k++) {
        const unsigned rate = rates[k % 3], second = rate / B;
        const unsigned long was = k >= 12 ? flush_to_zero(1, 0) : 0;
        struct sc_room s = {0};
        float last = 1.0f;
        const float step = 1.0f + 1.05f * SC_ROOM_UP * (float)B / (float)rate; /* 2 dB a second, for one block; a float's own steps are 2 % of it */
        for (unsigned b = 0; b < 17u * second; b++) {
            for (unsigned i = 0; i < B; i++) l[i] = r[i] = 0.9f;
            if (b == second) l[100] = broken[k / 3 % 4];
            sc_room_planar(&s, l, r, B, rate);
            const float g = r[B - 1] / 0.9f;
            CHECK(s.gain >= SC_ROOM_LEAST && sc_room_gain(&s) == s.gain && g <= last * step);
            for (unsigned i = 0; i < B; i++) CHECK(r[i] <= 0.9f && (l[i] == r[i] || (b == second && i == 100)));
            if (b == second + second / 10u) CHECK(g < 0.105f); /* 0.1 s later it is down */
            if (b == 4u * second) CHECK(g < 0.105f);           /* and stays there, with nothing but music since */
            if (b == 17u * second - 1u) CHECK(g > 0.84f); /* 1.5 dB at the most: it is no mix (test_room_mixes) */
            last = g;
        }
        for (unsigned b = 0; b < 450u * second; b++) { /* and those come back in some minutes */
            for (unsigned i = 0; i < B; i++) l[i] = r[i] = 0.9f;
            sc_room_planar(&s, l, r, B, rate);
            CHECK(s.gain <= last * step);
            last = s.gain;
        }
        CHECK(s.gain == 1.0f && r[B - 1] == 0.9f);
        if (k >= 12) flush_to_zero(0, was);
    }
}

/* #506 sc_room: a mix that is too loud is turned down as a whole. */
static void test_room(void)
{
    enum { B = 225 };
    static float l[B], r[B];
    static const unsigned rates[] = {44100, 48000, 96000};
    for (unsigned k = 0; k < 3; k++) {
        const unsigned rate = rates[k], second = rate / B;
        struct sc_room s = {0};
        /* As loud as may be: bit-exact. */
        for (unsigned b = 0; b < second; b++) {
            for (unsigned i = 0; i < B; i++) { l[i] = SC_ROOM_TOP * (i % 2 ? 1.0f : -1.0f); r[i] = 0.3f; }
            sc_room_planar(&s, l, r, B, rate);
            for (unsigned i = 0; i < B; i++) CHECK(l[i] == SC_ROOM_TOP * (i % 2 ? 1.0f : -1.0f) && r[i] == 0.3f);
        }
        /* A peak of three times that on every half second (one side only): 15 ms later both sides are turned down, and that is all that ever moves. */
        float low = 9.0f, high = 0.0f, last = 1.0f;
        for (unsigned b = 0; b < 12u * second; b++) {
            const int beat = b % (second / 2u) < second / 50u + 1u;
            for (unsigned i = 0; i < B; i++) { l[i] = beat && i % 2 ? 3.0f * SC_ROOM_TOP : 0.1f; r[i] = 0.1f; }
            sc_room_planar(&s, l, r, B, rate);
            const float g = r[B - 1] / 0.1f;
            CHECK(l[0] == r[0]);
            if (b < second / 2u) CHECK(g <= last + 1e-6f);
            last = g;
            if (b == second / 50u + 1u) CHECK(g < 0.36f && g > 0.333f); /* some 20 ms */
            if (b > second / 2u) { if (g < low) low = g; if (g > high) high = g; }
        }
        CHECK(low > 0.333f && high < 0.3334f);
        /* Quiet again: nothing for four seconds, then 2 dB a second to the 4.5 dB that it has learnt meanwhile, for they may have been a mix; there it stays for six minutes and comes
         * up by 1 dB a minute; and at full level it is bit-exact again. */
        unsigned waited = 0, rises = 0, stays = 0, creeps = 0;
        for (unsigned b = 0; b < 700u * second; b++) {
            for (unsigned i = 0; i < B; i++) l[i] = r[i] = 0.1f;
            sc_room_planar(&s, l, r, B, rate);
            const float g = r[B - 1] / 0.1f;
            CHECK(g < 1.00001f && g > 0.333f && (b < 20u * second || g < last * 1.0001f)); /* never a step */
            if (g < 0.334f) waited++; else if (b < 15u * second && g > last * 1.0001f) rises++; else if (s.gain < 1.0f && (b < 20u * second || g < last * 1.0000001f) && !creeps) stays++; else if (s.gain < 1.0f) creeps++;
            last = g;
        }
        const double w = (double)waited * B / rate, up = (double)rises * B / rate, still = (double)stays * B / rate, slow = (double)creeps * B / rate;
        CHECK(w > 3.0 && w < 4.1 && up > 2.4 && up < 2.9 && still > 350.0 && still < 375.0 && slow > 250.0 && slow < 285.0); /* 9.54 dB, 4.5 of them slowly */
        CHECK(l[0] == 0.1f && s.gain == 1.0f);
        /* Not a number and infinite do not move it, and neither do no buffers. */
        for (unsigned i = 0; i < B; i++) l[i] = r[i] = 0.1f;
        l[3] = NAN; r[4] = INFINITY; l[5] = -INFINITY;
        sc_room_planar(&s, l, r, B, rate);
        CHECK(s.gain == 1.0f && l[9] == 0.1f && r[9] == 0.1f);
        sc_room_planar(NULL, l, r, B, rate); sc_room_planar(&s, NULL, r, B, rate); sc_room_planar(&s, l, NULL, B, rate); sc_room_planar(&s, l, r, B, 0);
        CHECK(s.gain == 1.0f);
    }
}

/* #506 "Audio level seems to decrease when I'm mixing and goes back when the mix is done": until r10 the song that played went down by 4 to 5 dB in every mix and came up again
 * after it. Two songs whose kicks add up, three mixes one after the other, 32 bars each; then a knob that is turned up by mistake; and a DJ who mixes no more. */
static float room_db(const struct sc_room *s) { return 20.0f * log10f(sc_room_gain(s)); }
static float room_play(struct sc_room *s, float peak, float faded, double seconds, unsigned rate, float *most, float *lowest)
{
    enum { B = 256 };
    static float l[B], r[B];
    const unsigned second = rate / B, half = second / 2u;
    float was[256], out = 0.0f;
    CHECK(half <= 256u);
    for (unsigned k = 0; k < half; k++) was[k] = room_db(s);
    for (unsigned b = 0; b < (unsigned)(seconds * second); b++) {
        const double t = (double)b / second, beat = fmod(t, 0.484), kick = exp(-beat * 12.0), in = faded > 0.0f && t < faded ? t / faded : 1.0;
        for (unsigned i = 0; i < B; i++) {
            const double x = sin(2.0 * M_PI * 55.0 * ((double)b * B + i) / rate);
            l[i] = r[i] = (float)((0.55 + (peak - 0.55) * in) * kick * x);
        }
        sc_room_planar(s, l, r, B, rate);
        for (unsigned i = 0; i < B; i++) if (l[i] > out) out = l[i];
        const float db = room_db(s), step = fabsf(db - was[b % half]); /* against half a second ago */
        if (step > *most) *most = step;
        if (db < *lowest) *lowest = db;
        was[b % half] = db;
    }
    return out;
}
static void test_room_mixes(void)
{
    static const unsigned rates[] = {44100, 48000, 96000};
    for (unsigned k = 0; k < 3; k++) {
        const unsigned rate = rates[k];
        struct sc_room s = {0};
        float most = 0.0f, low = 0.0f, after[3];
        (void)room_play(&s, 0.8f, 0.0f, 60.0, rate, &most, &low);
        CHECK(s.gain == 1.0f && most == 0.0f); /* one song has its room */
        for (unsigned mix = 0; mix < 3; mix++) {
            const float top = room_play(&s, 1.32f, 8.0f, 62.0, rate, &most, &low); /* the second one comes in over 8 s: 2.4 dB too much */
            (void)room_play(&s, 0.8f, 0.0f, 180.0, rate, &most, &low); /* three minutes of the next song alone */
            after[mix] = room_db(&s);
            CHECK(top < 1.4125f); /* what is left for the limiter meanwhile: never more than the 3 dB it is given */
        }
        CHECK(most < 0.65f && after[0] < -2.2f && after[0] > -2.6f && fabsf(after[1] - after[0]) < 0.1f && fabsf(after[2] - after[0]) < 0.1f);
        /* A channel's gain by mistake 10 dB up for five seconds: at once down, and up again to 4 dB from there; the evening is not 10 dB quieter. */
        most = 0.0f; low = 0.0f;
        const float top = room_play(&s, 4.2f, 0.0f, 5.0, rate, &most, &low);
        CHECK(low < -12.0f && low > -12.6f && top < 4.2f * 0.8f);
        (void)room_play(&s, 0.8f, 0.0f, 20.0, rate, &most, &low);
        CHECK(room_db(&s) > -6.0f && room_db(&s) < -2.4f);
        /* A gain that was up by 10 dB for a whole minute and is turned down: two minutes later the level comes up by 6 dB a minute, to 5 dB, and only the rest takes its time. */
        struct sc_room long_up = s;
        (void)room_play(&long_up, 4.2f, 0.0f, 60.0, rate, &most, &low);
        CHECK(room_db(&long_up) < -12.0f);
        (void)room_play(&long_up, 0.8f, 0.0f, 115.0, rate, &most, &low);
        CHECK(room_db(&long_up) < -12.0f);
        most = 0.0f;
        (void)room_play(&long_up, 0.8f, 0.0f, 90.0, rate, &most, &low);
        CHECK(most < 0.07f && room_db(&long_up) > -5.2f && room_db(&long_up) < -4.8f);
        /* and somebody who mixes no more has it all back, so slowly that nobody hears it. */
        most = 0.0f;
        (void)room_play(&s, 0.8f, 0.0f, 800.0, rate, &most, &low);
        CHECK(s.gain == 1.0f && most < 0.02f);
    }
}

/* "A hard beat or vocal peak will drop the level and in the breakdown of a track, the level gradually increases again, but then as soon as the beat kicks in again, that level is
 * pulled back down again. The music no longer has any dynamic range" (#506). A beat that is `over` of full scale; every 11 s one stroke of a voice over it by `voice`, now and then
 * across the border of two half seconds; from the second minute on a breakdown of 32 bars in every three minutes. */
static void test_room_dynamics(void)
{
    enum { B = 256 };
    static const struct { float over, voice; } plays[] = {{0.6f, 1.26f}, {0.75f, 1.259f}, {1.0f, 1.259f}, {1.0f, 1.39f}, {1.5f, 1.259f}, {2.0f, 1.39f}, {3.0f, 1.259f}};
    static const unsigned rates[] = {44100, 48000, 96000};
    static float l[B], r[B];
    for (unsigned k = 0; k < 3; k++)
        for (unsigned p = 0; p < sizeof plays / sizeof *plays; p++) {
            const unsigned rate = rates[k];
            struct sc_room s = {0};
            float low = 9.0f, high = -99.0f, out = 0.0f;
            for (unsigned b = 0; b < 420u * (rate / B); b++) {
                const double t = (double)b * B / rate, beat = fmod(t, 0.484), slot = fmod(t, 11.0) - 3.0 - 0.037 * floor(t / 11.0);
                const int quiet = fmod(t, 180.0) > 60.0 && fmod(t, 180.0) < 122.0, voice = !quiet && slot > 0.0 && slot < 0.04;
                const float peak = quiet ? 0.1f : voice ? plays[p].over * plays[p].voice : plays[p].over * (float)exp(-beat * 9.0);
                for (unsigned i = 0; i < B; i++) l[i] = r[i] = i % 2 ? peak : -peak;
                sc_room_planar(&s, l, r, B, rate);
                if (l[1] > out && t > 45.0) out = l[1];
                const float db = room_db(&s);
                if (t < 45.0) continue; /* it has found its level: a third of a dB a second is learnt */
                if (db < low) low = db;
                if (db > high) high = db;
            }
            const float should = plays[p].over > 1.0f ? -20.0f * log10f(plays[p].over) : 0.0f;
            CHECK(high - low < 0.05f && fabsf(low - should) < 0.1f); /* it stands: through the voices, the breakdowns and the beats that come back */
            CHECK(out < 1.4125f);
        }
}

static float gain_run(struct sc_gain *g, struct sc_lim *lim, unsigned rate, float amp, int blocks, float *peak_out)
{
    enum { B = 512 };
    float l[B], r[B], peak = 0.0f;
    sc_gain_set_rate(g, rate);
    sc_lim_set_rate(lim, rate);
    for (int b = 0; b < blocks; b++) {
        for (int i = 0; i < B; i++)
            l[i] = r[i] = amp * sinf(2.0f * 3.14159265f * 1000.0f * (float)(b * B + i) / (float)rate);
        sc_gain_planar(g, l, r, B);
        sc_lim_planar(lim, l, r, B);
        for (int i = 0; i < B; i++) {
            CHECK(isfinite(l[i]) && fabsf(l[i]) <= SC_LIM_CEIL && fabsf(r[i]) <= SC_LIM_CEIL);
            if (b >= blocks - 20 && fabsf(l[i]) > peak) peak = fabsf(l[i]);
        }
    }
    *peak_out = peak;
    return g->gain;
}

static void test_auto_gain(void)
{
    float peak;
    /* A -12 dBFS sine is brought up to the -4.4 dBFS target within 10 s, below the knee. */
    struct sc_gain g = {0};
    struct sc_lim lim = {0};
    float gain = gain_run(&g, &lim, 96000, 0.25118864f, 1875, &peak);
    CHECK(gain > 2.3f && gain <= SC_GAIN_MAX && peak > 0.55f);
    CHECK(peak < SC_LIM_KNEE && lim.env == 0.0f);
    /* Then a loud 1.8 passage: gain returns to unity, the limiter holds the ceiling. */
    gain = gain_run(&g, &lim, 96000, 1.8f, 500, &peak);
    CHECK(gain == 1.0f && peak <= SC_LIM_CEIL);

    /* Under the -42 dBFS gate nothing is boosted, from a fresh start or after music. */
    struct sc_gain q = {0};
    struct sc_lim ql = {0};
    gain = gain_run(&q, &ql, 96000, 0.007f, 1875, &peak);
    CHECK(q.gain == 1.0f && q.level == 0.0f && peak < 0.0071f);
    struct sc_gain m = {0};
    struct sc_lim ml = {0};
    gain_run(&m, &ml, 96000, 0.5f, 1875, &peak);
    float held = m.gain;
    gain_run(&m, &ml, 96000, 0.002f, 1875, &peak);
    CHECK(m.gain == held && peak < 0.002f * held + 1e-4f); /* frozen, not raised further */

    /* Per-sample ramp: no step larger than the block's gain change. */
    struct sc_gain z = {.level = 0.2f, .gain = 1.0f};
    float l[512], r[512];
    for (int i = 0; i < 512; i++) l[i] = r[i] = 0.2f;
    sc_gain_planar(&z, l, r, 512);
    CHECK(z.gain > 1.0f && l[511] == 0.2f * z.gain);
    for (int i = 1; i < 512; i++) CHECK(l[i] >= l[i - 1] && l[i] - l[i - 1] < 1e-4f);

    /* NaN/Inf do not drive the level; NULL is safe. */
    float bl[3] = {NAN, INFINITY, 0.5f};
    struct sc_gain n = {0};
    sc_gain_planar(&n, bl, NULL, 3);
    CHECK(isfinite(n.level) && n.level == 0.5f);
    sc_gain_planar(NULL, bl, NULL, 3);
    sc_gain_planar(&n, NULL, NULL, 3);

    /* At unity (fresh, or gated) the block is left bit for bit; the hook's off path skips it entirely. */
    float quiet[256], copy[256];
    for (int i = 0; i < 256; i++) quiet[i] = copy[i] = 0.0079f * sinf((float)i * 0.37f);
    struct sc_gain u = {0};
    sc_gain_planar(&u, quiet, quiet, 256);
    CHECK(!memcmp(quiet, copy, sizeof quiet));
}

static unsigned lim_release_frames(unsigned rate)
{
    float zero = 0.0f;
    float *p = &zero;
    struct sc_lim s = {.env = 10.0f};
    sc_lim_set_rate(&s, rate);
    unsigned frames = 0;
    while (s.env > 10.0f * 0.36787944f && frames < rate) {
        sc_lim_planar(&s, p, NULL, 1);
        frames++;
    }
    return frames;
}

static void test_master_limiter_rate(void)
{
    CHECK(sc_dsp_rate_from_output(96000, 1) == 48000); /* Gen-1 ALSACombinedDevice is 2x DSP_MASTER */
    CHECK(sc_dsp_rate_from_output(88200, 1) == 44100);
    CHECK(sc_dsp_rate_from_output(48000, 1) == 48000); /* #464: a player with its outputs at 48 kHz renders at 48 kHz, not 24 */
    CHECK(sc_dsp_rate_from_output(44100, 0) == 44100); /* all-in-one */
    CHECK(sc_dsp_rate_from_output(48000, 0) == 48000); /* AZ04 / native-rate path */
    const unsigned rates[] = {44100, 48000, 96000};
    unsigned reference = 0;
    for (unsigned i = 0; i < sizeof rates / sizeof *rates; i++) {
        struct sc_lim attack = {0};
        float burst = 2.0f;
        sc_lim_set_rate(&attack, rates[i]);
        sc_lim_planar(&attack, &burst, NULL, 1);
        CHECK(attack.env == 2.0f); /* instant attack at every opened rate */
        unsigned frames = lim_release_frames(rates[i]);
        unsigned ms = frames * 1000u / rates[i];
        CHECK(ms >= 95 && ms <= 105);
        if (!reference) reference = ms;
        CHECK(ms >= reference - 2 && ms <= reference + 2);
        struct sc_gain gain = {0};
        sc_gain_set_rate(&gain, rates[i]);
        CHECK(fabsf(gain.fall / (float)rates[i] - SC_GAIN_FALL / SC_DSP_DEFAULT_RATE) < 1e-5f);
        CHECK(fabsf(gain.down / (float)rates[i] - SC_GAIN_DOWN / SC_DSP_DEFAULT_RATE) < 1e-5f);
        CHECK(fabsf(gain.up / (float)rates[i] - SC_GAIN_UP / SC_DSP_DEFAULT_RATE) < 1e-5f);
    }
}

static float hat_amplitude(const float *samples, unsigned frames, unsigned rate)
{
    double re = 0.0, im = 0.0;
    for (unsigned i = 0; i < frames; i++) {
        double phase = 2.0 * 3.141592653589793 * 12000.0 * (double)i / (double)rate;
        re += samples[i] * cos(phase);
        im += samples[i] * sin(phase);
    }
    return (float)(2.0 * hypot(re, im) / (double)frames);
}

/* #64 A song that fades out is not brought back up, and what is left behind it neither. A passage that stays quiet still is. */
struct fade_run {
    struct sc_gain g;
    struct sc_lim lim;
    unsigned long long t;
    float most; /* the largest gain since it was last set to 0 */
};
/* `seconds` of a beat (a 55 Hz kick twice a second over a tone), its level gliding from `from` dB to `to` dB under 0.9 */
static void fade_play(struct fade_run *f, double seconds, float from, float to)
{
    enum { RATE = 44100, B = 225 };
    float l[B], r[B];
    const int blocks = (int)(seconds * RATE / B);
    for (int b = 0; b < blocks; b++) {
        const float amp = 0.9f * powf(10.0f, (from + (to - from) * (float)b / (float)blocks) / 20.0f);
        for (int i = 0; i < B; i++, f->t++) {
            const unsigned beat = (unsigned)(f->t % (RATE / 2));
            const float kick = beat < RATE / 8 ? sinf(6.2831853f * 55.0f * (float)beat / RATE) * (1.0f - (float)beat / (RATE / 8)) : 0.0f;
            l[i] = r[i] = amp * (0.65f * kick + 0.35f * sinf(6.2831853f * 220.0f * (float)(f->t % RATE) / RATE));
        }
        sc_gain_set_rate(&f->g, RATE);
        sc_lim_set_rate(&f->lim, RATE);
        sc_gain_planar(&f->g, l, r, B);
        sc_lim_planar(&f->lim, l, r, B);
        if (f->g.gain > f->most) f->most = f->g.gain;
    }
}

static void test_auto_gain_fade(void)
{
    static const float fade_seconds[] = { 8.0f, 15.0f, 30.0f, 60.0f };
    for (unsigned k = 0; k < sizeof fade_seconds / sizeof *fade_seconds; k++) {
        struct fade_run f = {0};
        fade_play(&f, 20.0, 0.0f, 0.0f);
        CHECK(f.g.gain < 1.01f); /* a loud song stays as it is */
        f.most = 0.0f;
        fade_play(&f, fade_seconds[k], 0.0f, -60.0f);
        CHECK(f.most < 1.06f); /* not even half a dB, however long it takes */
        fade_play(&f, 10.0, -60.0f, -60.0f);
        CHECK(f.g.gain < 1.06f); /* and nothing of it stays for what is left */
    }
    /* A passage that stays 10 dB down is brought up as before, a few seconds later. */
    struct fade_run q = {0};
    fade_play(&q, 20.0, 0.0f, 0.0f);
    fade_play(&q, 25.0, -10.0f, -10.0f);
    CHECK(q.g.gain > 1.7f);
    /* A song that begins quiet and grows: brought up, and down again as it grows. */
    struct fade_run up = {0};
    fade_play(&up, 15.0, -20.0f, -20.0f);
    CHECK(up.g.gain > 2.5f);
    fade_play(&up, 15.0, -20.0f, 0.0f);
    CHECK(up.g.gain < 1.3f);
}

static void test_auto_gain_pumping(void)
{
    enum { RATE = 44100, B = 882 };
    float l[B], r[B], baseline[B], with_kick[B];
    struct sc_gain g = {0};
    struct sc_lim lim = {0};
    sc_gain_set_rate(&g, RATE);
    sc_lim_set_rate(&lim, RATE);
    for (int b = 0; b < 700; b++) {
        for (unsigned i = 0; i < B; i++) {
            l[i] = r[i] = 0.25f * sinf(2.0f * 3.14159265f * 1000.0f * (float)(b * B + i) / RATE);
        }
        sc_gain_planar(&g, l, r, B);
        sc_lim_planar(&lim, l, r, B);
    }
    for (unsigned i = 0; i < B; i++)
        l[i] = r[i] = 0.05f * sinf(2.0f * 3.14159265f * 12000.0f * (float)i / RATE);
    sc_gain_planar(&g, l, r, B);
    sc_lim_planar(&lim, l, r, B);
    memcpy(baseline, r, sizeof baseline);

    g.level = 0.0f; g.gain = 0.0f; lim.env = 0.0f;
    sc_gain_set_rate(&g, RATE);
    sc_lim_set_rate(&lim, RATE);
    for (int b = 0; b < 700; b++) {
        for (unsigned i = 0; i < B; i++)
            l[i] = r[i] = 0.25f * sinf(2.0f * 3.14159265f * 1000.0f * (float)(b * B + i) / RATE);
        sc_gain_planar(&g, l, r, B);
        sc_lim_planar(&lim, l, r, B);
    }
    for (unsigned i = 0; i < B; i++) {
        float kick = 0.45f * sinf(2.0f * 3.14159265f * 50.0f * (float)i / RATE);
        float hat = 0.05f * sinf(2.0f * 3.14159265f * 12000.0f * (float)i / RATE);
        l[i] = kick;
        r[i] = hat;
    }
    sc_gain_planar(&g, l, r, B);
    sc_lim_planar(&lim, l, r, B);
    memcpy(with_kick, r, sizeof with_kick);
    CHECK(20.0f * log10f(hat_amplitude(with_kick, B, RATE) / hat_amplitude(baseline, B, RATE)) > -1.0f);
}

/* The Slip Roll loop must not jump back 63 samples when it wraps. */
static void test_slip_roll_seam(void)
{
    static struct sc_pioneer_fx fx;
    static float l[SC_PFX_ROLL_FRAMES], r[SC_PFX_ROLL_FRAMES], o[2 * SC_PFX_ROLL_FRAMES];
    memset(&fx, 0, sizeof fx);
    for (unsigned i = 0; i < SC_PFX_ROLL_FRAMES; i++)
        l[i] = r[i] = 1.0e-4f * (float)(i + 1);
    sc_pioneer_fx_planar(&fx, l, r, SC_PFX_ROLL_FRAMES, SC_PFX_SLIP_ROLL);
    CHECK(fx.roll_active == 1);
    memset(o, 0, sizeof o);
    sc_pioneer_fx_planar(&fx, o, NULL, 2 * SC_PFX_ROLL_FRAMES, SC_PFX_SLIP_ROLL);
    unsigned w = SC_PFX_ROLL_FRAMES - SC_PFX_ROLL_XFADE; /* first sample of the second pass */
    CHECK(fabsf(o[w] - o[w - 1]) < 5.0e-4f);
}

static void test_pioneer_fx(void)
{
    /* 1. Test parsing of all 6 modes, including aliases, numbers, whitespace, and invalid strings */
    CHECK(sc_pioneer_fx_parse("off") == SC_PFX_OFF);
    CHECK(sc_pioneer_fx_parse("spiral") == SC_PFX_SPIRAL);
    CHECK(sc_pioneer_fx_parse("pitch_echo") == SC_PFX_PITCH_ECHO);
    CHECK(sc_pioneer_fx_parse("slip_roll") == SC_PFX_SLIP_ROLL);
    CHECK(sc_pioneer_fx_parse("dub_echo") == SC_PFX_DUB_ECHO);
    CHECK(sc_pioneer_fx_parse("space") == SC_PFX_SPACE);

    CHECK(sc_pioneer_fx_parse("  spiral\r\n") == SC_PFX_SPIRAL);
    CHECK(sc_pioneer_fx_parse("pitch_echo\n") == SC_PFX_PITCH_ECHO);
    CHECK(sc_pioneer_fx_parse("slip_roll ") == SC_PFX_SLIP_ROLL);
    CHECK(sc_pioneer_fx_parse("dub_echo\r\n") == SC_PFX_DUB_ECHO);
    CHECK(sc_pioneer_fx_parse("space\n") == SC_PFX_SPACE);

    CHECK(sc_pioneer_fx_parse(NULL) == SC_PFX_OFF);
    CHECK(sc_pioneer_fx_parse("") == SC_PFX_OFF);
    CHECK(sc_pioneer_fx_parse("   ") == SC_PFX_OFF);
    CHECK(sc_pioneer_fx_parse("unknown_fx") == SC_PFX_OFF);

    /* 2. Test SC_PFX_OFF: output must be 100% bit-exact identical to input */
    static struct sc_pioneer_fx fx;
    memset(&fx, 0, sizeof(fx));
    float in_l[512], in_r[512], orig_l[512], orig_r[512];
    for (int i = 0; i < 512; i++) {
        in_l[i] = orig_l[i] = (float)sin(i * 0.1);
        in_r[i] = orig_r[i] = (float)cos(i * 0.1);
    }
    sc_pioneer_fx_planar(&fx, in_l, in_r, 512, SC_PFX_OFF);
    CHECK(!memcmp(in_l, orig_l, sizeof(orig_l)));
    CHECK(!memcmp(in_r, orig_r, sizeof(orig_r)));

    /* NULL / zero frame safety */
    sc_pioneer_fx_planar(NULL, in_l, in_r, 512, SC_PFX_SPIRAL);
    sc_pioneer_fx_planar(&fx, NULL, in_r, 512, SC_PFX_SPIRAL);
    sc_pioneer_fx_planar(&fx, in_l, in_r, 0, SC_PFX_SPIRAL);
    sc_pioneer_fx_planar(&fx, in_l, NULL, 64, SC_PFX_OFF);

    /* 3. Test each active mode: SPIRAL, PITCH_ECHO, SLIP_ROLL, DUB_ECHO, SPACE */
    const int modes[5] = {
        SC_PFX_SPIRAL,
        SC_PFX_PITCH_ECHO,
        SC_PFX_SLIP_ROLL,
        SC_PFX_DUB_ECHO,
        SC_PFX_SPACE
    };

    for (int m = 0; m < 5; m++) {
        int mode = modes[m];
        memset(&fx, 0, sizeof(fx));

        /* Feed a sine pulse of 1000 frames */
        float block_l[512], block_r[512];
        float pulse_energy = 0.0f;
        for (int b = 0; b < 2; b++) {
            for (int i = 0; i < 512; i++) {
                block_l[i] = 0.6f * (float)sin((b * 512 + i) * 0.05);
                block_r[i] = 0.6f * (float)cos((b * 512 + i) * 0.05);
            }
            sc_pioneer_fx_planar(&fx, block_l, block_r, 512, mode);
            for (int i = 0; i < 512; i++) {
                CHECK(isfinite(block_l[i]) && isfinite(block_r[i]));
                CHECK(block_l[i] >= -4.0f && block_l[i] <= 4.0f);
                CHECK(block_r[i] >= -4.0f && block_r[i] <= 4.0f);
                pulse_energy += block_l[i] * block_l[i] + block_r[i] * block_r[i];
            }
        }
        CHECK(pulse_energy > 0.1f);

        /* Mode-specific tail / replay generation verification */
        if (mode == SC_PFX_SLIP_ROLL) {
            /* Feed additional frames to reach the 12000-frame slice capture requirement */
            for (int b = 2; b < 24; b++) {
                for (int i = 0; i < 512; i++) {
                    block_l[i] = 0.6f * (float)sin((b * 512 + i) * 0.05);
                    block_r[i] = 0.6f * (float)cos((b * 512 + i) * 0.05);
                }
                sc_pioneer_fx_planar(&fx, block_l, block_r, 512, mode);
            }
            CHECK(fx.roll_active == 1);

            /* Now feed silence on the input, check that Slip Roll repeats the captured slice */
            float roll_replay_energy = 0.0f;
            for (int b = 0; b < 10; b++) {
                memset(block_l, 0, sizeof(block_l));
                memset(block_r, 0, sizeof(block_r));
                sc_pioneer_fx_planar(&fx, block_l, block_r, 512, mode);
                for (int i = 0; i < 512; i++) {
                    CHECK(isfinite(block_l[i]) && isfinite(block_r[i]));
                    CHECK(block_l[i] >= -4.0f && block_l[i] <= 4.0f);
                    CHECK(block_r[i] >= -4.0f && block_r[i] <= 4.0f);
                    roll_replay_energy += block_l[i] * block_l[i] + block_r[i] * block_r[i];
                }
            }
            CHECK(roll_replay_energy > 1.0f);
        } else {
            /* For delay/reverb modes, feed blocks of silence to wait for delay taps / diffusion tail */
            float tail_energy = 0.0f;
            for (int b = 0; b < 60; b++) {
                memset(block_l, 0, sizeof(block_l));
                memset(block_r, 0, sizeof(block_r));
                sc_pioneer_fx_planar(&fx, block_l, block_r, 512, mode);
                for (int i = 0; i < 512; i++) {
                    CHECK(isfinite(block_l[i]) && isfinite(block_r[i]));
                    CHECK(block_l[i] >= -4.0f && block_l[i] <= 4.0f);
                    CHECK(block_r[i] >= -4.0f && block_r[i] <= 4.0f);
                    tail_energy += block_l[i] * block_l[i] + block_r[i] * block_r[i];
                }
            }
            CHECK(tail_energy > 0.01f);
        }

        /* Test immunity to NaN / Infinity and extreme values */
        union { uint32_t u; float f; } pun_nan = { .u = 0x7fc00000u };
        union { uint32_t u; float f; } pun_inf = { .u = 0x7f800000u };
        union { uint32_t u; float f; } pun_ninf = { .u = 0xff800000u };
        float bad_l[128], bad_r[128];
        bad_l[0] = pun_nan.f;
        bad_l[1] = pun_inf.f;
        bad_l[2] = pun_ninf.f;
        bad_l[3] = 3.4e38f;
        bad_l[4] = -3.4e38f;
        bad_r[0] = pun_inf.f;
        bad_r[1] = pun_nan.f;
        bad_r[2] = 3.4e38f;
        bad_r[3] = pun_ninf.f;
        bad_r[4] = -3.4e38f;
        for (int i = 5; i < 128; i++) {
            bad_l[i] = 0.5f;
            bad_r[i] = -0.5f;
        }
        sc_pioneer_fx_planar(&fx, bad_l, bad_r, 128, mode);
        for (int i = 0; i < 128; i++) {
            CHECK(isfinite(bad_l[i]));
            CHECK(isfinite(bad_r[i]));
            CHECK(bad_l[i] >= -4.0f && bad_l[i] <= 4.0f);
            CHECK(bad_r[i] >= -4.0f && bad_r[i] <= 4.0f);
        }

        /* Verify subsequent block remains completely healthy and finite */
        float normal_l[128], normal_r[128];
        for (int i = 0; i < 128; i++) {
            normal_l[i] = 0.3f;
            normal_r[i] = 0.3f;
        }
        sc_pioneer_fx_planar(&fx, normal_l, normal_r, 128, mode);
        for (int i = 0; i < 128; i++) {
            CHECK(isfinite(normal_l[i]) && isfinite(normal_r[i]));
        }

        /* Mono processing (r == NULL) safety check */
        float mono_l[64];
        for (int i = 0; i < 64; i++) mono_l[i] = 0.2f;
        sc_pioneer_fx_planar(&fx, mono_l, NULL, 64, mode);
        for (int i = 0; i < 64; i++) {
            CHECK(isfinite(mono_l[i]));
        }
    }
}

/* Color FX Button = Per Sweep FX (color_fx_slot=per_sweep, pioneer_fx_<type>=, color_fx_route.h). */

/* The routing before Per Sweep FX, kept verbatim as the reference: with any Color FX Button but per_sweep the
 * new routing must give the same answer for every style, slot, Sweep FX type and per-button word. */
static int old_cfx_parse_slot(const char *s)
{
    if (!s) return CFX_SLOT_ALL;
    while (*s == ' ' || *s == '\t') ++s;
    size_t n = strcspn(s, " \t\r\n");
    if (n == 4 && !memcmp(s, "echo", 4)) return CFX_SLOT_ECHO;
    if (n == 4 && !memcmp(s, "wash", 4)) return CFX_SLOT_WASH;
    if (n == 5 && !memcmp(s, "noise", 5)) return CFX_SLOT_NOISE;
    if (n == 6 && !memcmp(s, "filter", 6)) return CFX_SLOT_FILTER;
    if (n == 6 && !memcmp(s, "reverb", 6)) return CFX_SLOT_REVERB;
    if (n == 3 && !memcmp(s, "all", 3)) return CFX_SLOT_ALL;
    return CFX_SLOT_ALL;
}
static int old_cfx_slot_matches(int slot, int type)
{
    if (type == CFX_TYPE_NONE) return 0;
    if (type == CFX_TYPE_UNKNOWN) return 1;
    switch (slot) {
        case CFX_SLOT_ECHO:   return type == CFX_TYPE_ECHO;
        case CFX_SLOT_WASH:   return type == CFX_TYPE_WASH;
        case CFX_SLOT_NOISE:  return type == CFX_TYPE_NOISE;
        case CFX_SLOT_FILTER: return type == CFX_TYPE_FILTER;
        case CFX_SLOT_REVERB: return type == CFX_TYPE_REVERB;
        case CFX_SLOT_ALL:
        default:              return 1;
    }
}

static void test_color_fx_route(void)
{
    /* per-button words to try: none, one style, all buttons on, and every nibble at its maximum */
    unsigned words[4] = {0u, 0u, 0u, 0xffffffffu};
    words[1] = cfx_override_line(0u, "pioneer_fx_echo=space\n");
    static const char *const all_on[] = {"pioneer_fx_filter=spiral\n", "pioneer_fx_echo=dub_echo\n",
                                         "pioneer_fx_wash=space\n", "pioneer_fx_noise=filter\n", "pioneer_fx_reverb=slip_roll\n"};
    for (unsigned i = 0; i < 5; i++) words[2] = cfx_override_line(words[2], all_on[i]);

    /* 1. every Color FX Button but per_sweep = the old pioneer_fx= + color_fx_slot= exactly, whatever the per-button
     *    styles say; the slots the old parser produced, and out-of-range values */
    static const int slots[] = {CFX_SLOT_ALL, CFX_SLOT_ECHO, CFX_SLOT_WASH, CFX_SLOT_NOISE, CFX_SLOT_FILTER, CFX_SLOT_REVERB, 7, -1};
    for (int style = SC_PFX_OFF; style <= SC_PFX_FILTER; style++)
        for (unsigned si = 0; si < sizeof slots / sizeof *slots; si++)
            for (int type = CFX_TYPE_UNKNOWN; type <= CFX_TYPE_REVERB + 1; type++)
                for (unsigned wi = 0; wi < 4; wi++) {
                    int old = (!style || !old_cfx_slot_matches(slots[si], type)) ? SC_PFX_OFF : style;
                    CHECK(cfx_type_style(style, slots[si], words[wi], type) == old);
                }
    /* and color_fx_slot= parses as before for every old value; only per_sweep is new */
    static const char *const slot_text[] = {"all", "echo", "wash", "noise", "filter", "reverb", "", " echo\r\n", "Echo",
                                            "bogus", "per_sweepx", "per", NULL};
    for (unsigned i = 0; i < sizeof slot_text / sizeof *slot_text; i++)
        CHECK(cfx_parse_slot(slot_text[i]) == old_cfx_parse_slot(slot_text[i]));
    CHECK(cfx_parse_slot("per_sweep") == CFX_SLOT_PER_SWEEP && cfx_parse_slot(" per_sweep\n") == CFX_SLOT_PER_SWEEP);
    CHECK(old_cfx_parse_slot("per_sweep") == CFX_SLOT_ALL); /* an older hook reads it as All */

    /* a settings file without any pioneer_fx_<type>= line leaves the word at 0 */
    unsigned w = 0;
    static const char *const unrelated[] = {"pioneer_fx=spiral\n", "color_fx_slot=echo\n", "pioneer_fx_\n",
                                            "pioneer_fx_none=spiral\n", "pioneer_fx_filter\n", "lang=en\n",
                                            "pioneer_fx_filterx=space\n", "pioneer_fx_flanger=space\n"};
    for (unsigned i = 0; i < sizeof unrelated / sizeof *unrelated; i++) w = cfx_override_line(w, unrelated[i]);
    CHECK(w == 0u && !cfx_overrides_play(w));

    /* 2. parsing: off and the six styles; anything else is off, the old "global" value included */
    CHECK(cfx_parse_override("global") == SC_PFX_OFF);
    CHECK(cfx_parse_override("") == SC_PFX_OFF && cfx_parse_override(NULL) == SC_PFX_OFF);
    CHECK(cfx_parse_override("bogus") == SC_PFX_OFF);
    CHECK(cfx_parse_override("off") == SC_PFX_OFF && cfx_parse_override(" off\r\n") == SC_PFX_OFF);
    CHECK(cfx_parse_override("spiral") == SC_PFX_SPIRAL);
    CHECK(cfx_parse_override("pitch_echo") == SC_PFX_PITCH_ECHO);
    CHECK(cfx_parse_override("slip_roll") == SC_PFX_SLIP_ROLL);
    CHECK(cfx_parse_override("dub_echo\n") == SC_PFX_DUB_ECHO);
    CHECK(cfx_parse_override("space") == SC_PFX_SPACE);
    CHECK(cfx_parse_override("filter") == SC_PFX_FILTER);
    CHECK(cfx_parse_override("6") == SC_PFX_OFF && cfx_parse_override("jet_flanger") == SC_PFX_OFF); /* selector-only */
    w = 0;
    w = cfx_override_line(w, "pioneer_fx_filter=filter\n");
    w = cfx_override_line(w, "pioneer_fx_echo=dub_echo\n");
    w = cfx_override_line(w, "pioneer_fx_wash=space\r\n");
    w = cfx_override_line(w, "pioneer_fx_noise=off\n");
    w = cfx_override_line(w, "pioneer_fx_reverb=global\n");
    CHECK(cfx_override_get(w, CFX_TYPE_FILTER) == SC_PFX_FILTER);
    CHECK(cfx_override_get(w, CFX_TYPE_ECHO) == SC_PFX_DUB_ECHO);
    CHECK(cfx_override_get(w, CFX_TYPE_WASH) == SC_PFX_SPACE);
    CHECK(cfx_override_get(w, CFX_TYPE_NOISE) == SC_PFX_OFF);
    CHECK(cfx_override_get(w, CFX_TYPE_REVERB) == SC_PFX_OFF);
    CHECK(cfx_override_get(w, CFX_TYPE_NONE) == SC_PFX_OFF && cfx_override_get(w, CFX_TYPE_UNKNOWN) == SC_PFX_OFF);
    CHECK(cfx_overrides_play(w));
    CHECK(!cfx_overrides_play(cfx_override_line(0u, "pioneer_fx_noise=off\n"))); /* off alone plays nothing */
    /* the last line for a key wins; the old global clears it */
    CHECK(cfx_override_line(w, "pioneer_fx_filter=global\n") == cfx_override_set(w, CFX_TYPE_FILTER, 0u));
    CHECK(cfx_override_set(w, CFX_TYPE_NONE, 3u) == w && cfx_override_set(w, CFX_TYPE_FILTER, 99u) == w);
    CHECK(sc_cfx_style_parse("low_cut_echo") == 16 && sc_cfx_style_parse("mobius_saw") == 17);
    CHECK(sc_pioneer_fx_parse("low_cut_echo") == 0 && sc_pioneer_fx_parse("mobius_saw") == 0);
    CHECK(sc_cfx_style_parse("echo") == 9 && sc_cfx_style_parse("noise") == 10);
    for (int t = 2; t <= 6; ++t) {
        unsigned prev = 0x0fedc900u;
        for (unsigned v = 0; v <= 17; ++v) {
            unsigned next = cfx_override_set(prev, t, v);
            CHECK(cfx_override_get(next, t) == v);
            for (int k = 2; k <= 6; ++k)
                if (k != t) CHECK(cfx_override_get(next, k) == ((prev >> (4 * k)) & 15u));
            CHECK(cfx_override_set(next, t, (prev >> (4 * t)) & 15u) == prev);
            CHECK(cfx_engine_style(1, (int)v) == (int)v);
            if (v >= 8) CHECK(cfx_engine_style(0, (int)v) == 0);
        }
    }
    /* Jet (6, the selector's Jet Flanger) and 8..17 are accepted now,
     * anything past the last one is not; the selector and the master output keep rejecting 6 (sc_pioneer_fx_parse). */
    CHECK(cfx_override_get(cfx_override_set(w, CFX_TYPE_FILTER, SC_PFX_FLANGER), CFX_TYPE_FILTER) == SC_PFX_FLANGER);
    CHECK(cfx_override_get(cfx_override_set(w, CFX_TYPE_ECHO, SC_PFX_AUTO_TUNE), CFX_TYPE_ECHO) == SC_PFX_AUTO_TUNE);
    CHECK(cfx_override_set(w, CFX_TYPE_FILTER, 18u) == w && cfx_override_set(w, CFX_TYPE_FILTER, 32u) == w);
    CHECK(sc_pioneer_fx_parse("jet") == SC_PFX_OFF && sc_pioneer_fx_parse("reverb") == SC_PFX_OFF);
    CHECK(sc_cfx_style_parse("jet") == SC_PFX_FLANGER && sc_cfx_style_parse("crush") == SC_PFX_CRUSH &&
          sc_cfx_style_parse("echo\n") == SC_PFX_ECHO && sc_cfx_style_parse("noise") == SC_PFX_NOISE &&
          sc_cfx_style_parse("pitch") == SC_PFX_PITCH && sc_cfx_style_parse("reverb") == SC_PFX_REVERB &&
          sc_cfx_style_parse("sweep") == SC_PFX_SWEEP && sc_cfx_style_parse("gate_comp") == SC_PFX_GATE_COMP &&
          sc_cfx_style_parse("auto_tune") == SC_PFX_AUTO_TUNE && sc_cfx_style_parse("filter") == SC_PFX_FILTER &&
          sc_cfx_style_parse("6") == SC_PFX_OFF && sc_cfx_style_parse("bogus") == SC_PFX_OFF && sc_cfx_style_parse(NULL) == SC_PFX_OFF);
    /* the classic engine never plays a new-only style, and a stored one prepares nothing */
    CHECK(cfx_engine_style(0, SC_PFX_REVERB) == SC_PFX_OFF && cfx_engine_style(0, SC_PFX_FLANGER) == SC_PFX_OFF &&
          cfx_engine_style(0, SC_PFX_FILTER) == SC_PFX_FILTER && cfx_engine_style(1, SC_PFX_REVERB) == SC_PFX_REVERB &&
          cfx_engine_style(1, 18) == SC_PFX_OFF && cfx_engine_style(1, -1) == SC_PFX_OFF);
    CHECK(!cfx_route_plays_engine(0, SC_PFX_REVERB, CFX_SLOT_ALL, 0u) && cfx_route_plays_engine(1, SC_PFX_REVERB, CFX_SLOT_ALL, 0u));
    CHECK(!cfx_route_plays_engine(0, 0, CFX_SLOT_PER_SWEEP, cfx_override_set(0u, CFX_TYPE_ECHO, SC_PFX_CRUSH)) &&
          cfx_route_plays_engine(1, 0, CFX_SLOT_PER_SWEEP, cfx_override_set(0u, CFX_TYPE_ECHO, SC_PFX_CRUSH)));
    CHECK(!cfx_route_needs_classic(1, 0, SC_PFX_REVERB, CFX_SLOT_ALL, 0u) && !cfx_route_needs_classic(1, 0, SC_PFX_FILTER, CFX_SLOT_ALL, 0u) &&
          cfx_route_needs_classic(1, 1, SC_PFX_FILTER, CFX_SLOT_ALL, 0u) && cfx_route_needs_classic(1, 0, SC_PFX_SPIRAL, CFX_SLOT_ALL, 0u) &&
          cfx_route_needs_classic(0, 0, SC_PFX_FILTER, CFX_SLOT_ALL, 0u) && !cfx_route_needs_classic(0, 0, 0, CFX_SLOT_ALL, 0u));

    /* 3. per_sweep: each button its own style, the global style ignored, unset = off, None and unknown stock */
    for (int style = SC_PFX_OFF; style <= SC_PFX_FILTER; style++) {
        CHECK(cfx_type_style(style, CFX_SLOT_PER_SWEEP, w, CFX_TYPE_FILTER) == SC_PFX_FILTER);
        CHECK(cfx_type_style(style, CFX_SLOT_PER_SWEEP, w, CFX_TYPE_ECHO) == SC_PFX_DUB_ECHO);
        CHECK(cfx_type_style(style, CFX_SLOT_PER_SWEEP, w, CFX_TYPE_WASH) == SC_PFX_SPACE);
        CHECK(cfx_type_style(style, CFX_SLOT_PER_SWEEP, w, CFX_TYPE_NOISE) == SC_PFX_OFF);   /* off */
        CHECK(cfx_type_style(style, CFX_SLOT_PER_SWEEP, w, CFX_TYPE_REVERB) == SC_PFX_OFF);  /* "global" -> off */
        CHECK(cfx_type_style(style, CFX_SLOT_PER_SWEEP, w, CFX_TYPE_NONE) == SC_PFX_OFF);    /* None stays bypassed */
        CHECK(cfx_type_style(style, CFX_SLOT_PER_SWEEP, w, CFX_TYPE_UNKNOWN) == SC_PFX_OFF);
        for (int type = CFX_TYPE_UNKNOWN; type <= CFX_TYPE_REVERB + 1; type++)
            CHECK(cfx_type_style(style, CFX_SLOT_PER_SWEEP, 0u, type) == SC_PFX_OFF); /* nothing set: all stock */
        /* the worker prepares banks for what will play */
        CHECK(cfx_route_plays(style, CFX_SLOT_PER_SWEEP, w) == 1 && cfx_route_plays(style, CFX_SLOT_PER_SWEEP, 0u) == 0);
        CHECK(cfx_route_plays(style, CFX_SLOT_ALL, 0u) == (style != SC_PFX_OFF));
        CHECK(cfx_route_plays(style, CFX_SLOT_ECHO, w) == (style != SC_PFX_OFF));
    }
    /* the same word with another Color FX Button: ignored (the example of the feature: Spiral on All) */
    CHECK(cfx_type_style(SC_PFX_SPIRAL, CFX_SLOT_ALL, w, CFX_TYPE_FILTER) == SC_PFX_SPIRAL);
    CHECK(cfx_type_style(SC_PFX_SPIRAL, CFX_SLOT_ALL, w, CFX_TYPE_NOISE) == SC_PFX_SPIRAL);
    CHECK(cfx_type_style(SC_PFX_OFF, CFX_SLOT_ALL, w, CFX_TYPE_WASH) == SC_PFX_OFF);
    CHECK(cfx_type_style(SC_PFX_SPIRAL, CFX_SLOT_ECHO, w, CFX_TYPE_FILTER) == SC_PFX_OFF);
}

/* What hook_cfx_process does with one channel's bank for one block (the DSP part, knob held at 0.85). */
struct cfx_sim { struct sc_pfx_instance dsp; };
static void cfx_sim_block(struct cfx_sim *c, float *l, float *r, unsigned frames, int style)
{
    if (!style) { /* stock (here: dry) with the old style ringing down over it */
        if (c->dsp.current) {
            (void)sc_pfx_process(&c->dsp, l, r, frames, c->dsp.mode, 0.85f, 0.5f, 0.0f);
            if (c->dsp.wet == 0.0f && !c->dsp.fade) sc_pfx_instance_reset(&c->dsp);
        }
        return;
    }
    float param = (style == SC_PFX_FILTER || style == SC_PFX_DUB_ECHO || style == SC_PFX_SPACE) ? 0.5f : 0.72f + 0.24f * 0.7f;
    (void)sc_pfx_process(&c->dsp, l, r, frames, style, 0.85f, param, 1.0f);
}

static struct cfx_sim cfx_ch[3];

static void test_color_fx_two_channels(void)
{
    /* Per Sweep FX, channel 1 on Filter, channel 2 on Dub Echo, at the same time: filter=filter, echo=dub_echo
     * (the global Spiral is ignored). */
    unsigned w = cfx_override_line(cfx_override_line(0u, "pioneer_fx_filter=filter\n"), "pioneer_fx_echo=dub_echo\n");
    int s1 = cfx_type_style(SC_PFX_SPIRAL, CFX_SLOT_PER_SWEEP, w, CFX_TYPE_FILTER);
    int s2 = cfx_type_style(SC_PFX_SPIRAL, CFX_SLOT_PER_SWEEP, w, CFX_TYPE_ECHO);
    CHECK(s1 == SC_PFX_FILTER && s2 == SC_PFX_DUB_ECHO);
    for (unsigned k = 0; k < 3; k++) { fresh_instance(&cfx_ch[k].dsp); sc_pfx_instance_prepare(&cfx_ch[k].dsp); }
    enum { N = 64, BLOCKS = 600 };
    double diff12 = 0, energy2 = 0;
    int same_as_alone = 1;
    for (unsigned b = 0; b < BLOCKS; b++) {
        float l1[N], r1[N], l2[N], r2[N], l3[N], r3[N];
        for (unsigned i = 0; i < N; i++) {
            float x = 0.4f * sinf((float)(b * N + i) * 0.05f) + 0.2f * sinf((float)(b * N + i) * 0.9f);
            l1[i] = r1[i] = l2[i] = r2[i] = l3[i] = r3[i] = x;
        }
        cfx_sim_block(&cfx_ch[0], l1, r1, N, s1);
        cfx_sim_block(&cfx_ch[1], l2, r2, N, s2);
        cfx_sim_block(&cfx_ch[2], l3, r3, N, s2); /* channel 2's style on a bank of its own, alone */
        for (unsigned i = 0; i < N; i++) {
            CHECK(isfinite(l1[i]) && isfinite(l2[i]));
            if (memcmp(&l2[i], &l3[i], sizeof(float)) || memcmp(&r2[i], &r3[i], sizeof(float))) same_as_alone = 0;
            diff12 += (double)(l1[i] - l2[i]) * (l1[i] - l2[i]);
            energy2 += (double)l2[i] * l2[i];
        }
        for (unsigned k = 0; k < 3; k++) sc_pfx_instance_prepare(&cfx_ch[k].dsp);
    }
    CHECK(cfx_ch[0].dsp.mode == SC_PFX_FILTER && cfx_ch[1].dsp.mode == SC_PFX_DUB_ECHO);
    CHECK(same_as_alone);                 /* channel 1 does not leak into channel 2 */
    CHECK(energy2 > 0 && diff12 > 0.05 * energy2); /* and the two channels really play different styles */
}

/* Per Sweep FX: a channel's Sweep FX button changes while its knob is turned: the style it plays follows, with the
 * bank crossfade and ring-down of a style change, and no click. Filter -> Echo -> Wash -> Noise(off) -> Filter -> None. */
static void test_color_fx_type_switch(void)
{
    unsigned w = 0;
    w = cfx_override_line(w, "pioneer_fx_filter=filter\n");
    w = cfx_override_line(w, "pioneer_fx_echo=dub_echo\n");
    w = cfx_override_line(w, "pioneer_fx_wash=space\n");
    w = cfx_override_line(w, "pioneer_fx_noise=off\n");
    static const int seq[] = {CFX_TYPE_FILTER, CFX_TYPE_ECHO, CFX_TYPE_WASH, CFX_TYPE_NOISE, CFX_TYPE_FILTER, CFX_TYPE_NONE};
    struct cfx_sim *c = &cfx_ch[0];
    fresh_instance(&c->dsp);
    sc_pfx_instance_prepare(&c->dsp);
    enum { N = 64 };
    float prev = 0.0f, max_step = 0.0f, max_peak = 0.0f;
    unsigned t = 0;
    for (unsigned seg = 0; seg < sizeof seq / sizeof *seq; seg++) {
        int style = cfx_type_style(SC_PFX_SPIRAL, CFX_SLOT_PER_SWEEP, w, seq[seg]);
        for (unsigned b = 0; b < 120; b++) {
            float l[N], r[N];
            for (unsigned i = 0; i < N; i++, t++) l[i] = r[i] = 0.45f * sinf((float)t * 0.04f);
            cfx_sim_block(c, l, r, N, style);
            for (unsigned i = 0; i < N; i++) {
                CHECK(isfinite(l[i]) && isfinite(r[i]));
                float a = fabsf(l[i]);
                if (a > max_peak) max_peak = a;
                if (t > N || i > 0) { float st = fabsf(l[i] - prev); if (st > max_step) max_step = st; }
                prev = l[i];
            }
            sc_pfx_instance_prepare(&c->dsp); /* the worker, between blocks */
        }
        if (style) CHECK(c->dsp.mode == style); /* the new button's style took over */
    }
    CHECK(!c->dsp.current);                 /* back on None: bank handed back */
    CHECK(max_peak <= 1.0f);
    /* the sine alone moves 0.018 per sample; without the bank crossfade a switch jumps by about 0.22 */
    CHECK(max_step < 0.05f);
    if (max_step >= 0.05f) fprintf(stderr, "type switch max step %.4f\n", max_step);
}

/* Concurrent AutoGate registration: 8 threads claim distinct slots without clobbering each other. */
struct autogate_thr_arg {
    unsigned char gate[0x300];
    pthread_barrier_t *bar;
};
static void *autogate_worker(void *p)
{
    struct autogate_thr_arg *a = (struct autogate_thr_arg *)p;
    set_phase(a->gate, 0.75f);
    pthread_barrier_wait(a->bar);
    sc_dsp_autogate_pre_process(a->gate, 128);
    return NULL;
}
static void test_autogate_threads(void)
{
    static struct autogate_thr_arg args[SC_DSP_AUTOGATE_SLOTS];
    pthread_t th[SC_DSP_AUTOGATE_SLOTS];
    pthread_barrier_t bar;
    for (int round = 0; round < 16; round++) {
        memset(sc_dsp_state(), 0, sizeof *sc_dsp_state());
        CHECK(pthread_barrier_init(&bar, NULL, SC_DSP_AUTOGATE_SLOTS) == 0);
        for (int i = 0; i < SC_DSP_AUTOGATE_SLOTS; i++) {
            args[i].bar = &bar;
            CHECK(pthread_create(&th[i], NULL, autogate_worker, &args[i]) == 0);
        }
        for (int i = 0; i < SC_DSP_AUTOGATE_SLOTS; i++)
            CHECK(pthread_join(th[i], NULL) == 0);
        CHECK(pthread_barrier_destroy(&bar) == 0);
        /* Every single instance must keep its phase on first sight and be tracked in a unique slot. */
        sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_SWITCH);
        for (int i = 0; i < SC_DSP_AUTOGATE_SLOTS; i++) {
            CHECK(phase_of(args[i].gate) == 0.75f);
            sc_dsp_autogate_pre_process(args[i].gate, 128);
            CHECK(phase_of(args[i].gate) == 0.0f);
        }
    }
}

/* Flanger makeup must never latch +Inf/NaN into m->wet when a finite huge sample overflows x*x. */
static void test_flanger_makeup_nan_latch(void)
{
    enum { B = 128 };
    static float l[B], r[B];
    float *buf[2] = {l, r};
    static char fx;
    uint32_t t = 0;
    memset(sc_dsp_state(), 0, sizeof *sc_dsp_state());
    /* Inject a finite extreme block (1e20f -> x*x == +Inf in sc_dsp_block_energy). */
    for (uint32_t i = 0; i < B; i++) l[i] = r[i] = 1.0e20f;
    sc_dsp_makeup_apply(&fx, buf, B, 0.05f);
    for (uint32_t i = 0; i < B; i++) {
        CHECK(sc_dsp_finite_f32(l[i]) && fabsf(l[i]) <= SC_DSP_SWEEP_SAMPLE_LIMIT);
        CHECK(sc_dsp_finite_f32(r[i]) && fabsf(r[i]) <= SC_DSP_SWEEP_SAMPLE_LIMIT);
    }
    CHECK(sc_dsp_finite_f32(sc_dsp_state()->makeup[0].wet));
    CHECK(sc_dsp_finite_f32(sc_dsp_state()->makeup[0].dry));
    CHECK(sc_dsp_finite_f32(sc_dsp_state()->makeup[0].gain));
    /* Bad energy must not update the detector or bypass the audio ceiling. */
    l[0] = 2.0f * SC_DSP_SWEEP_SAMPLE_LIMIT;
    r[B - 1] = -l[0];
    sc_dsp_makeup_apply(&fx, buf, B, -1.0f);
    CHECK(l[0] == SC_DSP_SWEEP_SAMPLE_LIMIT && r[B - 1] == -SC_DSP_SWEEP_SAMPLE_LIMIT);
    CHECK(sc_dsp_state()->makeup[0].dry == 0.0f && sc_dsp_state()->makeup[0].wet == 0.0f);
    /* Normal dipped audio afterwards must still converge makeup gain (not permanently frozen at 1.0). */
    for (int k = 0; k < 1500; k++) flanger_block(&fx, l, r, B, 0.6f, &t);
    CHECK(sc_dsp_finite_f32(sc_dsp_state()->makeup[0].wet) && sc_dsp_state()->makeup[0].wet > 0.0f);
    CHECK(sc_dsp_state()->makeup[0].gain > 1.55f && sc_dsp_state()->makeup[0].gain <= SC_DSP_MAKEUP_MAX);
}

/* Cached SC_PFX_FILTER coefficients stay accurate across stationary knobs, sweeps, and LPF<->HPF flips. */
static void test_pioneer_filter_cache(void)
{
    static struct sc_pioneer_fx fx;
    memset(&fx, 0, sizeof fx);
    fx.controlled = 1;
    fx.parameter = fx.param_ahead = 0.5f;
    /* LPF (time = 0.1) passes 100 Hz, attenuates 8 kHz. */
    fx.time = fx.time_ahead = 0.1f;
    double low_e = 0.0, high_e = 0.0;
    for (unsigned n = 0; n < 4096; n++) {
        float l = 0.3f * sinf(6.2831853f * 100.0f * (float)n / 48000.0f), r = l;
        sc_pioneer_fx_planar(&fx, &l, &r, 1, SC_PFX_FILTER);
        if (n >= 1024) low_e += (double)l * l;
    }
    memset(&fx, 0, sizeof fx);
    fx.controlled = 1; fx.parameter = fx.param_ahead = 0.5f; fx.time = fx.time_ahead = 0.1f;
    for (unsigned n = 0; n < 4096; n++) {
        float l = 0.3f * sinf(6.2831853f * 8000.0f * (float)n / 48000.0f), r = l;
        sc_pioneer_fx_planar(&fx, &l, &r, 1, SC_PFX_FILTER);
        if (n >= 1024) high_e += (double)l * l;
    }
    CHECK(low_e > high_e * 20.0);
    /* The next coefficient block follows an LPF -> HPF flip on the same instance. */
    fx.time = fx.time_ahead = 0.9f;
    double hp_low_e = 0.0, hp_high_e = 0.0;
    for (unsigned n = 0; n < 4096; n++) {
        float l = 0.3f * sinf(6.2831853f * 100.0f * (float)n / 48000.0f), r = l;
        sc_pioneer_fx_planar(&fx, &l, &r, 1, SC_PFX_FILTER);
        if (n >= 1024) hp_low_e += (double)l * l;
    }
    for (unsigned n = 0; n < 4096; n++) {
        float l = 0.3f * sinf(6.2831853f * 8000.0f * (float)n / 48000.0f), r = l;
        sc_pioneer_fx_planar(&fx, &l, &r, 1, SC_PFX_FILTER);
        if (n >= 1024) hp_high_e += (double)l * l;
    }
    CHECK(hp_high_e > hp_low_e * 20.0);
}

/* Crush, Low Cut Echo, Mobius Saw, and Pitch parsing, audio character, NaN immunity, and mono safety. */
static void test_pioneer_extended_fx(void)
{
    CHECK(sc_cfx_style_parse("jet") == SC_PFX_FLANGER);
    CHECK(sc_cfx_style_parse("crush") == SC_PFX_CRUSH);
    CHECK(sc_cfx_style_parse("low_cut_echo") == SC_PFX_LOW_CUT_ECHO);
    CHECK(sc_cfx_style_parse("mobius_saw") == SC_PFX_MOBIUS_SAW);
    CHECK(sc_cfx_style_parse("pitch") == SC_PFX_PITCH);
    CHECK(sc_cfx_style_parse("flanger") == SC_PFX_OFF);

    static struct sc_pioneer_fx fx;
    static const int ext_modes[] = { SC_PFX_CRUSH, SC_PFX_LOW_CUT_ECHO, SC_PFX_MOBIUS_SAW, SC_PFX_PITCH };
    for (unsigned mi = 0; mi < 4; ++mi) {
        int mode = ext_modes[mi];
        memset(&fx, 0, sizeof fx);
        fx.controlled = 1;
        fx.time = 0.8f;
        fx.parameter = 0.6f;
        float bl[256], br[256];
        double energy = 0.0;
        for (int b = 0; b < 16; ++b) {
            for (int i = 0; i < 256; ++i) {
                float s = 0.4f * sinf(6.2831853f * 440.0f * (float)(b * 256 + i) / 48000.0f);
                bl[i] = s; br[i] = -s;
            }
            sc_pioneer_fx_planar(&fx, bl, br, 256, mode);
            for (int i = 0; i < 256; ++i) {
                CHECK(isfinite(bl[i]) && isfinite(br[i]));
                CHECK(fabsf(bl[i]) <= 4.0f && fabsf(br[i]) <= 4.0f);
                energy += (double)(bl[i] * bl[i] + br[i] * br[i]);
            }
        }
        CHECK(energy > 0.5);
        /* NaN/Inf immunity and mono NULL r safety */
        bl[0] = NAN; bl[1] = INFINITY; bl[2] = -INFINITY; bl[3] = 3.0e38f;
        br[0] = -INFINITY; br[1] = NAN; br[2] = 3.0e38f; br[3] = INFINITY;
        sc_pioneer_fx_planar(&fx, bl, br, 256, mode);
        for (int i = 0; i < 256; ++i) CHECK(isfinite(bl[i]) && isfinite(br[i]));
        for (int i = 0; i < 64; ++i) bl[i] = 0.25f;
        sc_pioneer_fx_planar(&fx, bl, NULL, 64, mode);
        for (int i = 0; i < 64; ++i) CHECK(isfinite(bl[i]));
    }

    /* Low Cut Echo: echo tail must strongly attenuate 60 Hz bass compared to 2000 Hz treble. */
    double lce_bass = 0.0, lce_high = 0.0;
    for (int test_hi = 0; test_hi < 2; ++test_hi) {
        memset(&fx, 0, sizeof fx);
        fx.controlled = 1; fx.time = 0.2f; fx.parameter = 0.7f;
        float hz = test_hi ? 2000.0f : 60.0f;
        for (unsigned n = 0; n < 48000; ++n) {
            float l = (n < 12000) ? 0.5f * sinf(6.2831853f * hz * (float)n / 48000.0f) : 0.0f;
            float r = l;
            sc_pioneer_fx_planar(&fx, &l, &r, 1, SC_PFX_LOW_CUT_ECHO);
            if (n >= 14000) {
                if (test_hi) lce_high += (double)l * l;
                else lce_bass += (double)l * l;
            }
        }
    }
    CHECK(lce_high > lce_bass * 8.0);

    /* Mobius Saw: self-oscillating Shepard-Risset sawtooth generates audible signal even on silence. */
    memset(&fx, 0, sizeof fx);
    fx.controlled = 1; fx.time = 0.5f; fx.parameter = 0.7f;
    double mob_e = 0.0;
    for (unsigned n = 0; n < 4096; ++n) {
        float l = 0.0f, r = 0.0f;
        sc_pioneer_fx_planar(&fx, &l, &r, 1, SC_PFX_MOBIUS_SAW);
        mob_e += (double)(l * l + r * r);
    }
    CHECK(mob_e > 1.0);

    /* Pitch: shifting a 440 Hz tone up (+12 st, time=1.0) raises zero-crossing rate significantly vs -12 st (time=0.0). */
    unsigned zc_down = 0, zc_up = 0;
    for (int up = 0; up < 2; ++up) {
        memset(&fx, 0, sizeof fx);
        fx.controlled = 1; fx.time = up ? 1.0f : 0.0f; fx.parameter = fx.param_ahead = 0.5f;
        float prev = 0.0f;
        for (unsigned n = 0; n < 24000; ++n) {
            float l = 0.5f * sinf(6.2831853f * 440.0f * (float)n / 48000.0f), r = l;
            sc_pioneer_fx_planar(&fx, &l, &r, 1, SC_PFX_PITCH);
            if (n >= 4000 && ((prev <= 0.0f && l > 0.0f) || (prev >= 0.0f && l < 0.0f))) {
                if (up) ++zc_up; else ++zc_down;
            }
            prev = l;
        }
    }
    CHECK(zc_up > zc_down * 3);
}

int main(void)
{
    test_finite();
    test_autogate();
    test_autogate_threads();
    test_post_process();
    test_two_chains();
    test_chain_full();
    test_chain_busy();
    test_chain_threads();
    test_fader();
    test_flanger_makeup();
    test_flanger_makeup_nan_latch();
    test_flanger_threads();
    test_master_limiter();
    test_master_limiter_rate();
    test_room();
    test_room_mixes();
    test_room_dynamics();
    test_room_broken_sample();
    test_auto_gain();
    test_auto_gain_pumping();
    test_auto_gain_fade();
    test_pioneer_fx();
    test_pioneer_filter_cache();
    test_pioneer_extended_fx();
    test_slip_roll_seam();
    test_color_fx_route();
    test_color_fx_two_channels();
    test_color_fx_type_switch();
    if (failures) {
        fprintf(stderr, "%d check(s) failed\n", failures);
        return EXIT_FAILURE;
    }
    puts("dsp_smooth: all checks passed");
    return EXIT_SUCCESS;
}
