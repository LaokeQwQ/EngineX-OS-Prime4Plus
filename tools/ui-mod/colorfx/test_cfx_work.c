#define _POSIX_C_SOURCE 200809L
/* Work per process() call, for all twelve effects (QA finding 1): no single process() call may clear, copy or build more
 * than 64 KB (65,536 bytes) of memory beyond what its own samples need, because one long audio block is a dropout on the
 * player. Whole-buffer clears belong in prepare() / reset() on a non-audio thread.
 *
 * The test wraps memset, memcpy and memmove (linker wraps) and counts the bytes they write while a process() call is
 * running (set_parameter / prepare / reset are not counted: they run on the control thread). Every effect is driven through
 *   - quiet entry: engage the effect with noise, put the knob back to the neutral centre, then feed silence of growing
 *     length (0.05 s .. 34 s) until every tail is gone, wake it again at each of those moments with noise (immediate wake),
 *     in one reset-free run;
 *   - every control change: all 24 parameter ids to several values, in noise and in silence, plus a control storm that sets
 *     random ids to random values before every call;
 *   - a long reset-free run with the colour swept slowly across the whole range, through the neutral centre, over bursts
 *     and pauses;
 * with 1-frame blocks, 225-frame blocks and irregular blocks (1 .. 225 frames), stereo and mono, at 44.1, 48 and 96 kHz,
 * and asserts at most 65,536 bytes per call. The worst call of every effect is printed. A call may legitimately copy its
 * own samples (the dry path of a pass-through is a memmove of the block) and the compiler may copy small local structs per
 * sample: both scale with the block, so blocks stay at or below 225 frames (the real block of the player), where they add at most
 * a few tens of KB and cannot hide or be mistaken for a bulk clear (which does not depend on the block length).
 *
 * Calls of exactly 4 or 8 bytes are not counted: with -fno-builtin-memcpy the compiler turns every float / double bit-pattern read
 * (the cfx_flush / absolute-value tricks, about a hundred per sample in the network effects) into a real 4-byte memcpy call; those are
 * neither clears nor buffer copies, and 64 KB of them would be sixteen thousand calls.
 *
 * With an argument N/M only every M-th effect runs, from the N-th on; the suite runner uses that.   run_tests parts: 7
 *
 * Build (the wraps need real calls, so -fno-builtin; run_tests.sh adds these flags for this test only):
 *   gcc -std=c99 -O2 -Wall -Wextra -Werror -pedantic -ffp-contract=off -fno-builtin-memset -fno-builtin-memcpy -fno-builtin-memmove \
 *     test_cfx_work.c -Wl,--wrap=memset,--wrap=memcpy,--wrap=memmove -lm -o /tmp/test_cfx_work
 * Sanitizer builds work with the same flags (the wraps are linked in front of the sanitizer's interceptors; the counts are the same). */
#include "cfx_test.h"

#define LIMIT 65536u

static volatile int audio;
static volatile size_t wbytes;
void *__real_memset(void *p, int v, size_t n);
void *__real_memcpy(void *d, const void *s, size_t n);
void *__real_memmove(void *d, const void *s, size_t n);
void *__wrap_memset(void *p, int v, size_t n) { if (audio && n != 4u && n != 8u) wbytes += n; return __real_memset(p, v, n); }
void *__wrap_memcpy(void *d, const void *s, size_t n) { if (audio && n != 4u && n != 8u) wbytes += n; return __real_memcpy(d, s, n); }
void *__wrap_memmove(void *d, const void *s, size_t n) { if (audio && n != 4u && n != 8u) wbytes += n; return __real_memmove(d, s, n); }

#define MAXB 256u
static float wi[2][MAXB], wo[2][MAXB];
static size_t worst[CFX_EFFECT_COUNT];
static char worst_what[CFX_EFFECT_COUNT][160];
static unsigned long calls[CFX_EFFECT_COUNT], over[CFX_EFFECT_COUNT];

static uint32_t rng = 20261212u;
static uint32_t rnd(void) { rng = rng * 1664525u + 1013904223u; return rng >> 8; }
static float rndf(void) { return (float)rnd() / 16777216.0f; }

struct run {
    int effect;
    struct cfx_processor *p;
    unsigned mode;       /* 0: 1 frame, 1: 225 frames, 2: irregular */
    unsigned pos;        /* position in the irregular pattern */
    unsigned channels;
    char what[96];
    uint64_t done;       /* frames processed */
};

static unsigned next_block(struct run *r) {
    static const unsigned irr[] = {1, 2, 3, 7, 13, 31, 64, 100, 225, 200, 129, 17, 5, 150, 2, 4, 16, 225, 33, 99};
    if (r->mode == 0) return 1u;
    if (r->mode == 1) return 225u;
    return irr[r->pos++ % (sizeof irr / sizeof irr[0])];
}

/* One counted process() call of n frames; kind 0 silence, 1 noise 0.3, 2 loud noise 0.9 */
static void one_call(struct run *r, unsigned n, int kind) {
    for (unsigned c = 0; c < 2u; ++c)
        for (unsigned i = 0; i < n; ++i) wi[c][i] = kind == 0 ? 0.0f : (2.0f * rndf() - 1.0f) * (kind == 1 ? 0.3f : 0.9f);
    const float *ip[2] = {wi[0], r->channels > 1u ? wi[1] : NULL};
    float *op[2] = {wo[0], r->channels > 1u ? wo[1] : NULL};
    wbytes = 0;
    audio = 1;
    cfx_process(r->p, ip, op, n);
    audio = 0;
    size_t b = wbytes;
    ++calls[r->effect];
    if (b > worst[r->effect]) {
        worst[r->effect] = b;
        snprintf(worst_what[r->effect], sizeof worst_what[r->effect], "%s, %u frames", r->what, n);
    }
    if (b > LIMIT) {
        ++over[r->effect];
        if (over[r->effect] <= 3)
            CFX_T_CHECK(0, "%s: one process() call of %u frames wrote %zu bytes (limit %u) in %s", cfx_effect_name(r->effect), n, b, LIMIT, r->what);
    }
    r->done += n;
}

/* Feeds `frames` frames of the given kind in blocks of the run's pattern; per_call(r) may set parameters before each call. */
typedef void (*per_call_fn)(struct run *r);
static void feed(struct run *r, uint64_t frames, int kind, per_call_fn per_call) {
    uint64_t left = frames;
    while (left) {
        unsigned n = next_block(r);
        if ((uint64_t)n > left) n = (unsigned)left;
        if (per_call) per_call(r);
        one_call(r, n, kind);
        left -= n;
    }
}

static void storm(struct run *r) {
    unsigned k = 1u + rnd() % 3u;
    for (unsigned i = 0; i < k; ++i) {
        int id = (int)(rnd() % CFX_P_COUNT);
        float v = rnd() % 4u == 0u ? (float)(rnd() % 256u) / 255.0f : rndf();
        if (rnd() % 16u == 0u) v = rnd() % 2u ? 0.0f : 1.0f;
        cfx_set_parameter(r->p, id, v);
    }
}
static void tri_color(struct run *r) {
    /* the colour sweeps across the whole range (and through the centre) in about 20 s, whatever the rate */
    double t = (double)r->done / ((double)r->p->rate * 20.0);
    double ph = t - (double)(long)t;
    double v = ph < 0.5 ? 2.0 * ph : 2.0 - 2.0 * ph;
    cfx_set_parameter(r->p, CFX_P_COLOR, (float)v);
}

static void scenario_quiet_entry(struct run *r) {
    static const float engage[][2] = {{0.9f, 0.5f}, {0.1f, 0.5f}, {0.75f, 0.0f}, {0.25f, 1.0f}, {1.0f, 0.5f}, {0.0f, 0.3f}};
    static const double grid[] = {0.05, 0.2, 0.5, 1.0, 2.0, 3.0, 5.0, 8.0, 12.0, 18.0, 26.0, 34.0};
    const unsigned rate = r->p->rate;
    for (unsigned k = 0; k < sizeof grid / sizeof grid[0]; ++k) {
        const float *e = engage[k % 6u];
        cfx_set_parameter(r->p, CFX_P_COLOR, e[0]);
        cfx_set_parameter(r->p, CFX_P_PARAM, e[1]);
        snprintf(r->what, sizeof r->what, "quiet entry, engage %u", k);
        feed(r, (uint64_t)(0.4 * rate), 1, NULL);
        cfx_set_parameter(r->p, CFX_P_COLOR, 0.5f); /* the knob back at the neutral centre */
        snprintf(r->what, sizeof r->what, "quiet entry, silence %.2f s", grid[k]);
        feed(r, (uint64_t)(grid[k] * rate), 0, NULL);
        cfx_set_parameter(r->p, CFX_P_COLOR, e[0] > 0.5f ? 0.95f : 0.05f); /* immediate wake */
        snprintf(r->what, sizeof r->what, "immediate wake after %.2f s", grid[k]);
        feed(r, (uint64_t)(0.3 * rate), 2, NULL);
    }
    /* wake from silence with silent input (a send ramp over nothing), then a burst */
    cfx_set_parameter(r->p, CFX_P_COLOR, 0.5f);
    feed(r, (uint64_t)(36.0 * rate), 0, NULL);
    cfx_set_parameter(r->p, CFX_P_COLOR, 0.9f);
    snprintf(r->what, sizeof r->what, "wake on silent input");
    feed(r, (uint64_t)(0.5 * rate), 0, NULL);
    feed(r, (uint64_t)(0.2 * rate), 1, NULL);
}

static void scenario_controls(struct run *r) {
    static const float vals[] = {0.0f, 0.25f, 0.5f, 0.75f, 1.0f, 0.123f, 0.9f, 0.5f};
    const unsigned rate = r->p->rate;
    for (int id = 0; id < CFX_P_COUNT; ++id)
        for (unsigned v = 0; v < sizeof vals / sizeof vals[0]; ++v) {
            cfx_set_parameter(r->p, id, vals[v]);
            snprintf(r->what, sizeof r->what, "control %d = %.3f (noise)", id, (double)vals[v]);
            feed(r, (uint64_t)(0.08 * rate), 1, NULL);
            snprintf(r->what, sizeof r->what, "control %d = %.3f (silence)", id, (double)vals[v]);
            feed(r, (uint64_t)(0.05 * rate), 0, NULL);
        }
    snprintf(r->what, sizeof r->what, "control storm, noise");
    feed(r, (uint64_t)(4.0 * rate), 1, storm);
    snprintf(r->what, sizeof r->what, "control storm, silence");
    feed(r, (uint64_t)(4.0 * rate), 0, storm);
}

static void scenario_long(struct run *r) {
    const unsigned rate = r->p->rate;
    snprintf(r->what, sizeof r->what, "long reset-free run, colour sweep");
    for (unsigned k = 0; k < 12u; ++k) {
        feed(r, (uint64_t)(0.5 * rate), k % 3u == 2u ? 2 : 1, tri_color);
        feed(r, (uint64_t)((0.5 + (double)(k % 5u)) * rate), 0, tri_color);
    }
}

static void run_config(int effect, unsigned rate, unsigned mode, unsigned channels) {
    struct run r;
    memset(&r, 0, sizeof r);
    r.effect = effect;
    r.mode = mode;
    r.channels = channels;
    r.p = cfx_t_make(effect, 0, rate, channels);
    if (!r.p) return;
    snprintf(r.what, sizeof r.what, "start");
    scenario_quiet_entry(&r);
    scenario_controls(&r);
    scenario_long(&r);
}

int main(int argc, char **argv) {
    unsigned part = 1u, parts = 1u;
    if (argc > 1 && (sscanf(argv[1], "%u/%u", &part, &parts) != 2 || !part || part > parts)) {
        fprintf(stderr, "usage: %s [N/M]\n", argv[0]);
        return 2;
    }
    static const struct { unsigned rate, mode, channels; } cfgs[] = {
        {44100u, 0u, 2u}, {48000u, 1u, 2u}, {96000u, 2u, 2u}, {44100u, 2u, 1u}, {96000u, 1u, 1u}, {96000u, 0u, 2u}};
    for (int e = 0; e < CFX_EFFECT_COUNT; ++e) {
        if ((unsigned)e % parts != part - 1u) continue;
        rng = 20261212u + (unsigned)e; /* the same noise for an effect whatever runs before it */
        for (unsigned c = 0; c < sizeof cfgs / sizeof cfgs[0]; ++c) {
            if (cfgs[c].rate == 96000u && cfgs[c].mode == 0u && e != CFX_REVERB && e != CFX_SPACE) continue; /* the 96 kHz 1-frame case only for the two big ones */
            run_config(e, cfgs[c].rate, cfgs[c].mode, cfgs[c].channels);
        }
        printf("work %-10s worst call %7zu bytes (limit %u) over %lu calls, %lu over the limit; worst in: %s\n", cfx_effect_name(e), worst[e], LIMIT, calls[e], over[e],
               worst_what[e]);
        CFX_T_CHECK(over[e] == 0ul, "%s: %lu process() calls wrote more than %u bytes (worst %zu)", cfx_effect_name(e), over[e], LIMIT, worst[e]);
    }
    return cfx_t_done("test_cfx_work");
}
