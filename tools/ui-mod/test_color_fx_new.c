/* The new Color FX engine (colorfx/) through the hook's real hook_cfx_value / hook_cfx_process, the worker (cfx_poll,
 * cfx_new_service) and the settings reader (lim_poll_once), around a stand-in for stock (a fixed gain, which the processors
 * never produce). Signal chain per channel as in Engine: main node (pre-fader) then spare node (post-fader).
 *   armhf:   arm-linux-gnueabihf-gcc -std=gnu11 -O2 -Wall -Wextra -Werror -fno-builtin-memset -fno-builtin-memcpy -fno-builtin-memmove tools/ui-mod/test_color_fx_new.c -Wl,--wrap=memset,--wrap=memcpy,--wrap=memmove -ldl -lpthread -lm -o /tmp/test_color_fx_new && /tmp/test_color_fx_new
 *   aarch64: gcc -std=gnu11 -O2 -ffp-contract=off -Wall -Wextra -Werror -fno-builtin-memset -fno-builtin-memcpy -fno-builtin-memmove tools/ui-mod/test_color_fx_new.c -Wl,--wrap=memset,--wrap=memcpy,--wrap=memmove -ldl -lpthread -lm -o /tmp/test_color_fx_new_a64 && /tmp/test_color_fx_new_a64
 *   ASan/UBSan native: gcc -std=gnu11 -O1 -g -fsanitize=address,undefined -fno-builtin-memset -fno-builtin-memcpy -fno-builtin-memmove tools/ui-mod/test_color_fx_new.c -Wl,--wrap=memset,--wrap=memcpy,--wrap=memmove -ldl -lpthread -lm -o /tmp/test_color_fx_new_asan && /tmp/test_color_fx_new_asan
 *   ASan/UBSan armhf: arm-linux-gnueabihf-gcc -std=gnu11 -O1 -g -fsanitize=address,undefined -fno-builtin-memset -fno-builtin-memcpy -fno-builtin-memmove tools/ui-mod/test_color_fx_new.c -Wl,--wrap=memset,--wrap=memcpy,--wrap=memmove -ldl -lpthread -lm -o /tmp/test_color_fx_new_asan_arm && LD_LIBRARY_PATH=/usr/arm-linux-gnueabihf/lib:/usr/lib/gcc-cross/arm-linux-gnueabihf/14 ASAN_OPTIONS=detect_leaks=0 /tmp/test_color_fx_new_asan_arm
 * -DBASE_API (with -Wno-unused-function -Wno-unused-const-variable) builds only the classic-engine section against a tree from
 * before the new engine (eab6bdad2) and prints the hashes pinned in classic_hash[] below (PRINT_HASHES=1 prints them on any
 * tree): the classic output must be bit for bit that of the base commit. -DCFXN_PRINT=1 prints the measured numbers of every section. */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
#include <stddef.h>
int hook_test_engine;
static int cfx_audio;
static size_t cfx_audio_copy_bytes;
static size_t cfx_audio_copy_worst;
static int cfx_audio_copy_over;
static void *cfx_audio_copy_ra;
static int cfx_bound_enabled;
#include "engine_ui_hook.c"
#ifndef BASE_API
#include "test_fx_memory.h"
#endif
#include <assert.h>
#include <math.h>
#include <sys/stat.h>

/* A base-tree fail-before run carries this test file without the shared hook fix.  Keep the old
 * worker value as the fallback so the regression fails at runtime instead of only at compile time. */
#ifndef CFXN_POLL_ACTIVE_MS
#define CFXN_POLL_ACTIVE_MS 80u
#endif

enum { N = 225, MAXB = 4096 };
/* Fail-before runs against an older hook: -DCFXN_OLD_HOOK drops the check that PREP_BLOCKS follows the hook's own bound, and
 * -DCFXN_NO_POLL_TIMEOUT leaves out test_poll_cadence for a hook without lim_poll_timeout() (bacd15828, 1e4926e27).
 * CFXN_ONLY=<name> runs one test alone (see main), so each fail-before shows its own assertion. */
enum { PREP_BLOCKS = 21 }; /* CFXN_PREPARE_MAX_MS (100 ms) of 225-frame blocks at 48 kHz: 21 whole blocks, the 22nd is over */
#ifndef CFXN_OLD_HOOK
_Static_assert(CFXN_PREPARE_MAX_MS * 48 / N == PREP_BLOCKS, "PREP_BLOCKS follows CFXN_PREPARE_MAX_MS");
#endif
static float stock_gain = 0.25f;
static unsigned stock_calls;
static float stored_knob;
static void stock_value(void *control, float v) { (void)control; stored_knob = v; }
static char nodes[8];
/* Stock's own effect, as a stand-in: transparent while the knob is in its centre band, a fixed gain off centre (a sound the
 * processors never produce), reached smoothly in 20 ms as stock's own smoothing would. The spare (post-fader) node is a plain
 * copy, as stock's idle spare is. */
static float sg[4] = {1.0f, 1.0f, 1.0f, 1.0f};
static int slot_of(const void *node) { /* the hook's own slot of a node (claimed in the order the knobs first moved), or -1 */
    for (int i = 0; i < 4; ++i)
        if (__atomic_load_n(&cfx_channels[i].node, __ATOMIC_ACQUIRE) == node || __atomic_load_n(&cfx_channels[i].spare, __ATOMIC_ACQUIRE) == node) return i;
    return -1;
}
static float stock_g_slot(int i) { /* where the stand-in settles for the knob of slot i */
    if (i < 0) return 1.0f;
    unsigned bits = __atomic_load_n(&cfx_knobs[i], __ATOMIC_ACQUIRE);
    float v;
    memcpy(&v, &bits, sizeof v);
    return cfx_amount(v) == 0.0f ? 1.0f : stock_gain;
}
/* The main node of the real software comes back with what it held when it was not asked for a while: a short burst that dies away (measured on
 * SC LIVE 4: 5.6 times the song's own step at Dub Echo's way back). Its spare node is a plain copy and has nothing to hold: there the same jump
 * is clean. Only where a test sets stock_holds; the plain stand-in has no memory. cycle_no counts the audio cycles. */
static int stock_holds;
static unsigned cycle_no, stock_bursts, asked_in[8], burst_at[8];
static void stock_process(void *node, int ins, float **in, int outs, float **out, int frames, void *a, void *b) {
    (void)a; (void)b;
    ++stock_calls;
    const long ni = (char *)node - nodes;
    const int k = slot_of(node);
    const float target = (ni & 1) ? 1.0f : stock_g_slot(k);
    if (cycle_no - asked_in[ni] > 1u) { burst_at[ni] = 0; stock_bursts += stock_holds && !(ni & 1); }
    asked_in[ni] = cycle_no;
    for (int i = 0; i < frames; ++i) {
        if (!(ni & 1) && k >= 0) {
            if (sg[k] < target) { sg[k] += 1.0f / 960.0f; if (sg[k] > target) sg[k] = target; }
            else if (sg[k] > target) { sg[k] -= 1.0f / 960.0f; if (sg[k] < target) sg[k] = target; }
        }
        const float g = (ni & 1) ? 1.0f : (k >= 0 ? sg[k] : 1.0f);
        const float held = stock_holds && !(ni & 1) && burst_at[ni] < 1000u ? 0.3f * expf(-(float)burst_at[ni]++ / 60.0f) : 0.0f;
        for (int ch = 0; ch < outs; ++ch) out[ch][i] = (ch < ins ? in[ch][i] : 0.0f) * g + held;
    }
}
#if defined(__aarch64__)
struct control { char head0[0x40]; const char *type_ptr; size_t type_len; char head1[0x10]; void *node, *spare; };
#else
struct control { char head0[0x20]; const char *type_ptr; uint32_t type_len; char head1[0x10]; void *node, *spare; };
#endif
static struct control ctl[4];
static void set_type(int k, const char *name) { ctl[k].type_ptr = name; ctl[k].type_len = name ? (uint32_t)strlen(name) : 0; }
static float stock_g(int k) { return stock_g_slot(slot_of(ctl[k].node)); } /* by control index */
static float *sg_of(int k) { int i = slot_of(ctl[k].node); static float one = 1.0f; return i < 0 ? &one : &sg[i]; }
static void knob(int k, float v) { hook_cfx_value(&ctl[k], v); assert(stored_knob == v); }

void *__real_memset(void *, int, size_t);
void *__real_memcpy(void *, const void *, size_t);
void *__real_memmove(void *, const void *, size_t);
/* Ignore scalar bit-casts in cfx_prim.h. The bound is for bulk state clears and copies. */
void *__wrap_memset(void *p, int c, size_t n) {
    if (cfx_audio && n >= 64u) { cfx_audio_copy_bytes += n; if (cfx_audio_copy_bytes > 65536u) { cfx_audio_copy_over = 1; if (!cfx_audio_copy_ra) cfx_audio_copy_ra = __builtin_return_address(0); } }
    return __real_memset(p, c, n);
}
void *__wrap_memcpy(void *d, const void *s, size_t n) {
    if (cfx_audio && n >= 64u) { cfx_audio_copy_bytes += n; if (cfx_audio_copy_bytes > 65536u) { cfx_audio_copy_over = 1; if (!cfx_audio_copy_ra) cfx_audio_copy_ra = __builtin_return_address(0); } }
    return __real_memcpy(d, s, n);
}
void *__wrap_memmove(void *d, const void *s, size_t n) {
    if (cfx_audio && n >= 64u) { cfx_audio_copy_bytes += n; if (cfx_audio_copy_bytes > 65536u) { cfx_audio_copy_over = 1; if (!cfx_audio_copy_ra) cfx_audio_copy_ra = __builtin_return_address(0); } }
    return __real_memmove(d, s, n);
}

/* ---- signal ---- */
static unsigned lcg = 1;
static float noise(void) { lcg = lcg * 1664525u + 1013904223u; return (float)((int)(lcg >> 8) % 65536 - 32768) / 32768.0f; }
static double ph1, ph2, ph3, ph4;
static int bright; /* 1: a bright, full-scale signal (9 kHz and 15 kHz partials, large steps of its own) instead of the music-like one */
static void gen(float *l, float *r, int n, float amp) {
    for (int i = 0; i < n; ++i) {
        ph1 += 2.0 * M_PI * 110.0 / 48000.0; ph2 += 2.0 * M_PI * 1330.0 / 48000.0; ph3 += 2.0 * M_PI * 61.0 / 48000.0;
        float s = 0.55f * (float)sin(ph1) + 0.25f * (float)sin(ph2) + 0.15f * (float)sin(ph3);
        if (bright) { ph4 += 2.0 * M_PI * 9000.0 / 48000.0; s = 0.35f * (float)sin(ph1) + 0.40f * (float)sin(ph4) + 0.25f * (float)sin(ph2 * 11.3); }
        l[i] = amp * (s + 0.02f * noise());
        r[i] = amp * (0.9f * s + 0.02f * noise());
    }
}
struct meter { float last[2]; int has; float maxstep, peak; double sum; unsigned n; unsigned at; };
static void meter_feed(struct meter *m, const float *l, const float *r, int n) {
    for (int i = 0; i < n; ++i) {
        float v[2] = {l[i], r[i]};
        for (int ch = 0; ch < 2; ++ch) {
            assert(isfinite(v[ch]) && v[ch] != 7.0f);
            assert(fabsf(v[ch]) <= 4.0f);
            if (m->has) { float d = fabsf(v[ch] - m->last[ch]); if (d > m->maxstep) { m->maxstep = d; m->at = m->n; } }
            m->last[ch] = v[ch];
            if (fabsf(v[ch]) > m->peak) m->peak = fabsf(v[ch]);
            m->sum += (double)v[ch] * v[ch];
        }
        m->has = 1;
        ++m->n;
    }
}
static double meter_rms(const struct meter *m) { return m->n ? sqrt(m->sum / (2.0 * m->n)) : 0.0; }

/* One audio cycle of channel k: main node, then spare node on the main node's output (or none). */
static float in_l[MAXB], in_r[MAXB], mid_l[MAXB], mid_r[MAXB], out_l[MAXB], out_r[MAXB];
static void fill7(float *a, float *b, int n) { for (int i = 0; i < n; ++i) a[i] = b[i] = 7.0f; }
static void cycle_in(int k, int frames, int inplace) {
    float *in[2] = {in_l, in_r}, *mid[2] = {mid_l, mid_r}, *out[2] = {out_l, out_r};
    ++cycle_no;
    if (inplace) {
        cfx_audio = cfx_bound_enabled; cfx_audio_copy_bytes = 0; cfx_audio_copy_over = 0; cfx_audio_copy_ra = NULL;
        hook_cfx_process(ctl[k].node, 2, in, 2, in, frames, NULL, NULL);
        if (ctl[k].spare) hook_cfx_process(ctl[k].spare, 2, in, 2, in, frames, NULL, NULL);
        cfx_audio = 0;
        if (cfx_audio_copy_bytes > cfx_audio_copy_worst) cfx_audio_copy_worst = cfx_audio_copy_bytes;
        if (cfx_audio_copy_over) fprintf(stderr, "callback copy overflow inplace frames=%d bytes=%zu ra=%p\n", frames, cfx_audio_copy_bytes, cfx_audio_copy_ra);
        assert(!cfx_audio_copy_over && cfx_audio_copy_bytes <= 65536u);
        memcpy(out_l, in_l, (size_t)frames * 4); memcpy(out_r, in_r, (size_t)frames * 4);
        return;
    }
    fill7(mid_l, mid_r, frames);
    cfx_audio = cfx_bound_enabled; cfx_audio_copy_bytes = 0; cfx_audio_copy_over = 0; cfx_audio_copy_ra = NULL;
    hook_cfx_process(ctl[k].node, 2, in, 2, mid, frames, NULL, NULL);
    if (ctl[k].spare) {
        fill7(out_l, out_r, frames);
        hook_cfx_process(ctl[k].spare, 2, mid, 2, out, frames, NULL, NULL);
    } else { memcpy(out_l, mid_l, (size_t)frames * 4); memcpy(out_r, mid_r, (size_t)frames * 4); }
    cfx_audio = 0;
    if (cfx_audio_copy_bytes > cfx_audio_copy_worst) cfx_audio_copy_worst = cfx_audio_copy_bytes;
    if (cfx_audio_copy_over) fprintf(stderr, "callback copy overflow frames=%d bytes=%zu ra=%p\n", frames, cfx_audio_copy_bytes, cfx_audio_copy_ra);
    assert(!cfx_audio_copy_over && cfx_audio_copy_bytes <= 65536u);
}
static int auto_poll = 1;
static unsigned poll_cnt;
static void tick_worker(void) { if (auto_poll && ++poll_cnt % 17 == 0) cfx_poll(); } /* stand-in worker cadence: every 17 x 225-frame blocks */
/* `blocks` cycles of generated music-like input on channel k. */
static float amp_in = 0.3f;
static void run(int k, unsigned blocks, struct meter *m) {
    struct meter local = {{0, 0}, 0, 0, 0, 0, 0, 0};
    for (unsigned b = 0; b < blocks; ++b) {
        tick_worker();
        gen(in_l, in_r, N, amp_in);
        cycle_in(k, N, 0);
        meter_feed(m ? m : &local, out_l, out_r, N);
    }
}
/* `blocks` cycles, each bit-exactly the stock chain (alternately in place); 0 at the first block that is not. */
static int stock_blocks(int k, unsigned blocks) {
    for (int guard = 0; guard < 3 && *sg_of(k) != stock_g(k); ++guard) run(k, 6, NULL); /* stock's own smoothing settles first (20 ms) */
    for (unsigned b = 0; b < blocks; ++b) {
        tick_worker();
        gen(in_l, in_r, N, amp_in);
        float sl[N], sr[N];
        memcpy(sl, in_l, sizeof sl); memcpy(sr, in_r, sizeof sr);
        unsigned calls = stock_calls;
        cycle_in(k, N, (int)(b & 1));
        if (stock_calls == calls) return 0; /* stock itself must have run */
        for (int i = 0; i < N; ++i) {
            float el = sl[i] * stock_g(k), er = sr[i] * stock_g(k);
            if (memcmp(&out_l[i], &el, 4) || memcmp(&out_r[i], &er, 4)) return 0;
        }
    }
    return 1;
}

/* `blocks` cycles, each exactly the dry input (the stock effect skipped, no processor yet). */
__attribute__((unused)) static int dry_blocks(int k, unsigned blocks) {
    for (unsigned b = 0; b < blocks; ++b) {
        tick_worker();
        gen(in_l, in_r, N, amp_in);
        float sl[N], sr[N];
        memcpy(sl, in_l, sizeof sl); memcpy(sr, in_r, sizeof sr);
        cycle_in(k, N, (int)(b & 1));
        if (memcmp(sl, out_l, sizeof sl) || memcmp(sr, out_r, sizeof sr)) return 0;
    }
    return 1;
}

/* ---- settings and worker world ---- */
static const char *ready_file = "/tmp/cfxn-test.ready";
static void world_reset(void) {
#ifndef BASE_API
    fresh_cfxn();
    cfx_engine_new = 0; cfx_classic_armed = 0; cfxn_failed_any = 0; cfx_classic_off = 0;
    for (unsigned i = 0; i < CFX_CHANNELS; ++i) fresh_instance(&cfx_channels[i].dsp);
#endif
    memset(cfx_channels, 0, sizeof cfx_channels);
    for (unsigned i = 0; i < CFX_CHANNELS; ++i) { cfx_knobs[i] = 0x3f000000u; cfx_types[i] = 0; }
    cfx_style = 0; cfx_slot = CFX_SLOT_ALL; cfx_overrides = 0; cfx_render_rate = 0;
    cfx_ever_armed = 0; cfx_installed = 1;
    cfx_ready_path = ready_file;
    memset(&cfx_ready_state, 0, sizeof cfx_ready_state);
    for (int k = 0; k < 4; ++k) { ctl[k].node = &nodes[2 * k]; ctl[k].spare = &nodes[2 * k + 1]; set_type(k, "Filter"); }
    for (int k = 0; k < 4; ++k) sg[k] = 1.0f;
    stock_gain = 0.25f; poll_cnt = 0; auto_poll = 1; amp_in = 0.3f; bright = 0;
}
#ifndef BASE_API
/* What lim_poll_step does after reading settings.conf: prepare banks, then publish. */
static void publish(int engine, int style, int slot, unsigned overrides) {
    if (cfx_route_plays_engine(engine, style, slot, overrides)) {
        cfx_ever_armed = 1;
        if (cfx_classic_wanted(engine, style, slot, overrides))
            for (unsigned i = 0; i < CFX_CHANNELS; ++i) sc_pfx_instance_prepare(&cfx_channels[i].dsp);
        cfx_new_service(engine, style, slot, overrides);
    }
    __atomic_store_n(&cfx_engine_new, engine, __ATOMIC_RELEASE);
    __atomic_store_n(&cfx_overrides, overrides, __ATOMIC_RELEASE);
    __atomic_store_n(&cfx_slot, slot, __ATOMIC_RELEASE);
    __atomic_store_n(&cfx_style, style, __ATOMIC_RELEASE);
}
#endif
static void claim(int k) { knob(k, 0.5f); } /* hook_cfx_value claims the channel's node */

#ifndef BASE_API
static const struct { int style; const char *name; int effect; int post; } STY[CFX_EFFECT_COUNT] = {
    {SC_PFX_FILTER, "filter", CFX_FILTER, 0}, {SC_PFX_CRUSH, "crush", CFX_CRUSH, 0}, {SC_PFX_ECHO, "echo", CFX_ECHO, 1},
    {SC_PFX_DUB_ECHO, "dub_echo", CFX_DUB_ECHO, 1}, {SC_PFX_NOISE, "noise", CFX_NOISE, 0}, {SC_PFX_PITCH, "pitch", CFX_PITCH, 0},
    {SC_PFX_REVERB, "reverb", CFX_REVERB, 1}, {SC_PFX_SPACE, "space", CFX_SPACE, 1}, {SC_PFX_SWEEP, "sweep", CFX_SWEEP, 0},
    {SC_PFX_FLANGER, "jet", CFX_JET, 0}, {SC_PFX_GATE_COMP, "gate_comp", CFX_GATE_COMP, 0}, {SC_PFX_AUTO_TUNE, "auto_tune", CFX_AUTO_TUNE, 0},
    {SC_PFX_LOW_CUT_ECHO, "low_cut_echo", CFX_LOW_CUT_ECHO, 1}, {SC_PFX_MOBIUS_SAW, "mobius_saw", CFX_MOBIUS_SAW, 0},
};
static uint64_t cfx_test_ns(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec;
}
#endif
#ifdef CFXN_PRINT
#define PR(...) printf(__VA_ARGS__)
#else
#define PR(...) ((void)0)
#endif

/* ---- 1. the classic engine, bit for bit ---- */
static uint32_t fnv(uint32_t h, const float *p, int n) {
    for (int i = 0; i < n; ++i) { uint32_t u; memcpy(&u, &p[i], 4); for (int b = 0; b < 4; ++b) { h ^= (u >> (8 * b)) & 255u; h *= 16777619u; } }
    return h;
}
/* The same on this tree and on the base commit (-DBASE_API): hook_cfx_value and hook_cfx_process only. */
static uint32_t classic_run(int style, float knob_pos, unsigned rate) {
    world_reset();
    cfx_render_rate = rate;
    cfx_style = style;
    claim(0);
    for (unsigned i = 0; i < CFX_CHANNELS; ++i) sc_pfx_instance_prepare(&cfx_channels[i].dsp);
    lcg = 12345; ph1 = ph2 = ph3 = ph4 = 0;
    uint32_t h = 2166136261u;
    for (unsigned b = 0; b < 900; ++b) {
        float kv = b < 100 ? 0.5f : (b < 500 ? knob_pos : (b < 600 ? 0.5f + (knob_pos - 0.5f) * (float)(600 - b) / 100.0f : 0.5f));
        if (b == 100 || b == 500 || b % 97 == 0) knob(0, kv); else if (b > 500 && b < 600) knob(0, kv);
        gen(in_l, in_r, N, 0.3f);
        cycle_in(0, N, 0);
        h = fnv(h, out_l, N); h = fnv(h, out_r, N);
        for (unsigned i = 0; i < CFX_CHANNELS; ++i) sc_pfx_instance_prepare(&cfx_channels[i].dsp); /* the poll worker */
    }
    return h;
}
/* Pinned from the base commit (armhf, -O2); aarch64 fuses multiply-adds, so there the comparison is against a run of the base
 * (see the header). Index: [style 1,2,3,4,5,7][knob 0.8, 0.2][rate 0, 44100]. Slip Roll (3) again when its first round came to be faded in over the track. */
static const uint32_t classic_hash[6][2][2] __attribute__((unused)) = {
    {{0x084a36a2, 0x14f330eb}, {0x48e68946, 0x873f1152}},
    {{0xa1e5f901, 0xddf52d71}, {0x3258ea01, 0xe4b96be9}},
    {{0xa40c145f, 0x60321e66}, {0x443c3bae, 0x2c7749ef}},
    {{0xe8528c50, 0x5c9be5da}, {0x7fd128c6, 0x8fac2bc5}},
    {{0x035b6ac3, 0x934cbf7b}, {0x54479e9a, 0x60ae760b}},
    {{0x7332156e, 0x6f3a41b5}, {0x529c36c2, 0x4f75c8c3}},
};
static void test_classic_unchanged(void) {
    static const int styles[6] = {SC_PFX_SPIRAL, SC_PFX_PITCH_ECHO, SC_PFX_SLIP_ROLL, SC_PFX_DUB_ECHO, SC_PFX_SPACE, SC_PFX_FILTER};
    static const float knobs[2] = {0.8f, 0.2f};
    static const unsigned rates[2] = {0, 44100};
    const int print = getenv("PRINT_HASHES") != NULL;
    for (int s = 0; s < 6; ++s)
        for (int k = 0; k < 2; ++k)
            for (int r = 0; r < 2; ++r) {
                uint32_t h = classic_run(styles[s], knobs[k], rates[r]);
                if (print) printf("CLASSIC %d %d %u 0x%08x\n", styles[s], k, rates[r], h);
#if defined(__arm__) && !defined(__SANITIZE_ADDRESS__) && !defined(__SANITIZE_THREAD__) && !defined(BASE_API)
                if (!print) assert(h == classic_hash[s][k][r]);
#elif defined(__aarch64__) && !defined(__SANITIZE_ADDRESS__) && !defined(__SANITIZE_THREAD__) && !defined(BASE_API)
                static const uint32_t classic_hash_a64[6][2][2] = {
                    {{0x084a36a2, 0x14f330eb}, {0x48e68946, 0x873f1152}},
                    {{0xa1e5f901, 0xddf52d71}, {0x3258ea01, 0xe4b96be9}},
                    {{0xa40c145f, 0x60321e66}, {0x443c3bae, 0x2c7749ef}},
                    {{0xe8528c50, 0x5c9be5da}, {0x7fd128c6, 0x8fac2bc5}},
                    {{0x035b6ac3, 0x934cbf7b}, {0x54479e9a, 0x60ae760b}},
                    {{0x7332156e, 0x6f3a41b5}, {0x529c36c2, 0x4f75c8c3}},
                };
                if (!print) assert(h == classic_hash_a64[s][k][r]);
#endif
            }
}

#ifndef BASE_API
/* ---- helpers for the new engine ---- */
static int live(int k) { return cfxn[k].live; }
static int eng_new(void) { return cfx_engine_new; }
static unsigned bstate(int k, int b) { return CFXN_STATE(__atomic_load_n(&cfxn[k].bank[b].state, __ATOMIC_ACQUIRE)); } /* the state of a bank, without its generation */
/* Cycles until channel k has a live new bank (or `limit` blocks); returns the blocks used or -1. */
static int until_live(int k, unsigned limit, struct meter *m) {
    for (unsigned b = 0; b < limit; ++b) { if (live(k)) return (int)b; run(k, 1, m); }
    return live(k) ? (int)limit : -1;
}
/* Back to the centre band: runs until the processor is handed back (the bank released); returns the blocks it took or -1. */
static int until_handed_back(int k, unsigned limit, struct meter *m) {
    for (unsigned b = 0; b < limit; ++b) { if (!live(k)) return (int)b; run(k, 1, m); }
    return -1;
}
static void test_prepare_costs(void) {
    /* Time exactly the worker operation requested by the round-2 brief: cfx_create
     * followed by cfx_prepare on a fresh DIRTY bank.  No audio callback runs here. */
    for (unsigned i = 0; i < sizeof STY / sizeof *STY; ++i) {
        world_reset();
        claim(0);
        uint64_t t0 = cfx_test_ns();
        cfxn_service_channel(0, STY[i].effect, 48000u);
        double us = (double)(cfx_test_ns() - t0) / 1000.0;
        assert(bstate(0, 0) == SC_PFX_READY || bstate(0, 1) == SC_PFX_READY);
        printf("CFXN PREPARE|style=%s|create_prepare_us=%.3f|ready=1|rate=48000|\n", STY[i].name, us);
    }
    /* The configured style is prepared before it is published, so the first knob
     * move sees READY.  A style change follows the same worker-before-publish path. */
    world_reset();
    claim(0);
    publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0);
    assert(bstate(0, 0) == SC_PFX_READY || bstate(0, 1) == SC_PFX_READY);
    printf("CFXN READY|case=first_use_after_boot|before_knob=1|state=%u|\n", bstate(0, 0) == SC_PFX_READY ? bstate(0, 0) : bstate(0, 1));
    knob(0, 0.85f);
    assert(until_live(0, 100, NULL) >= 0);
    knob(0, 0.5f);
    assert(until_handed_back(0, 100, NULL) >= 0);
    publish(1, SC_PFX_REVERB, CFX_SLOT_ALL, 0);
    assert(bstate(0, 0) == SC_PFX_READY || bstate(0, 1) == SC_PFX_READY);
    printf("CFXN READY|case=after_style_change|before_knob=1|style=reverb|state=%u|\n", bstate(0, 0) == SC_PFX_READY ? bstate(0, 0) : bstate(0, 1));
    /* Reverb's intentional tail is seconds long; use a short Filter bank for
     * the DIRTY-after-fade check so this evidence isolates bank ownership. */
    world_reset();
    claim(0);
    publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0);
    knob(0, 0.85f);
    assert(until_live(0, 100, NULL) >= 0);
    cfxn_service_channel(0, CFX_FILTER, 48000u);
    int standby_ready = bstate(0, 0) == SC_PFX_READY || bstate(0, 1) == SC_PFX_READY;
    assert(standby_ready);
    knob(0, 0.5f);
    assert(until_handed_back(0, 100, NULL) >= 0);
    int dirty = bstate(0, 0) == SC_PFX_DIRTY || bstate(0, 1) == SC_PFX_DIRTY;
    int ready_after_fade = bstate(0, 0) == SC_PFX_READY || bstate(0, 1) == SC_PFX_READY;
    assert(dirty && ready_after_fade);
    printf("CFXN READY|case=quick_reengage_after_fade|after_fade_dirty=%d|standby_ready=%d|\n", dirty, ready_after_fade);
}
/* The largest step of the dry input itself (a transition to or from a bright signal can step that much on its own). */
static float dry_step(void) {
    static float v = -1.0f;
    if (v < 0.0f) {
        unsigned save = lcg; double a = ph1, b = ph2, c = ph3;
        float prev = 0.0f, mx = 0.0f; gen(in_l, in_r, 1, 0.3f); prev = in_l[0];
        for (int j = 0; j < 4000; ++j) { gen(in_l, in_r, 1, 0.3f); float d = fabsf(in_l[0] - prev); if (d > mx) mx = d; prev = in_l[0]; }
        v = mx; lcg = save; ph1 = a; ph2 = b; ph3 = c;
    }
    return v;
}
static void bound_steps(const char *what, const struct meter *trans, float steady_max, float slack) {
    if (dry_step() > steady_max) steady_max = dry_step();
    PR("  %-34s max step %.5f (reference %.5f)\n", what, trans->maxstep, steady_max);
    if (!(trans->maxstep <= 1.5f * steady_max + slack)) {
        fprintf(stderr, "FAIL %s: transition step %.5f (at sample %u of the run) > 1.5 x steady %.5f + %.4f\n", what, trans->maxstep, trans->at, steady_max, slack);
        abort();
    }
}

static void test_sizes_and_map(void) {
    assert(sizeof((struct cfxn_memory *)0)->bank[0] == sizeof(union cfx_any));
    for (int e = 0; e < CFX_EFFECT_COUNT; ++e) assert(cfx_effect_size(e) <= sizeof(union cfx_any) && cfx_effect_size(e) > 0);
    int seen = 0;
    for (unsigned i = 0; i < CFX_EFFECT_COUNT; ++i) { assert(cfxn_effect_of(STY[i].style) == STY[i].effect); seen |= 1 << STY[i].effect; assert(cfxn_is_post(STY[i].effect) == STY[i].post); }
    assert(seen == (1 << CFX_EFFECT_COUNT) - 1);
    assert(cfxn_effect_of(SC_PFX_OFF) < 0 && cfxn_effect_of(SC_PFX_SPIRAL) < 0 && cfxn_effect_of(SC_PFX_PITCH_ECHO) < 0 && cfxn_effect_of(SC_PFX_SLIP_ROLL) < 0 && cfxn_effect_of(18) < 0);
    assert(SC_PFX_AUTO_TUNE == 15 && SC_PFX_LOW_CUT_ECHO == 16 && SC_PFX_MOBIUS_SAW == 17);
    printf("sizes: union cfx_any %zu bytes, new-engine memory %zu bytes a channel in use (2 banks + scratch), .bss %zu bytes for %u channels, classic banks %zu bytes a channel in use\n",
           sizeof(union cfx_any), sizeof(struct cfxn_memory), sizeof cfxn, CFX_CHANNELS, 2 * sizeof(struct sc_pioneer_fx));
}

/* ---- 3. knob centre = stock, bit for bit; classic engine plays no new-only style ---- */
static void test_centre_is_stock(void) {
    for (unsigned i = 0; i < CFX_EFFECT_COUNT; ++i) {
        world_reset();
        claim(0);
        publish(1, STY[i].style, CFX_SLOT_ALL, 0);
        static const float centre[] = {0.5f, 0.495f, 0.505f, 0.4951f, 0.5049f};
        for (unsigned c = 0; c < 5; ++c) { knob(0, centre[c]); assert(stock_blocks(0, 30) && !live(0)); }
        /* classic engine: a new-only style is stock at every knob position (Jet too) */
        if (sc_cfx_style_is_classic(STY[i].style)) continue; /* Filter, Dub Echo and Space are played by the classic engine */
        publish(0, STY[i].style, CFX_SLOT_ALL, 0);
        for (float v = 0.0f; v <= 1.0f; v += 0.25f) { knob(0, v); assert(stock_blocks(0, 6) && !live(0) && !cfx_channels[0].dsp.current); }
    }
    PR("centre band and classic engine: stock bit for bit for all 14 styles\n");
}

/* ---- 2/4/5. every style: engage with the knob already off centre, steady play, tail, hand-back ---- */
static void test_every_style(void) {
    for (unsigned i = 0; i < CFX_EFFECT_COUNT; ++i) {
        for (int side = 0; side < 2; ++side) {
            const float kv = side ? 0.93f : 0.07f;
            world_reset();
            claim(0);
            publish(1, STY[i].style, CFX_SLOT_ALL, 0);
            run(0, 40, NULL); /* the style is selected, the knob is at centre: stock, nothing live */
            assert(stock_blocks(0, 5) && !live(0));
            /* engage with the knob already far off centre */
            unsigned stock0 = stock_calls;
            knob(0, kv);
            struct meter eng = {{0, 0}, 0, 0, 0, 0, 0, 0};
            int took = until_live(0, 200, &eng);
            assert(took >= 0 && live(0));
            run(0, 60, &eng); /* 280 ms: the 20 ms fade-in is long over */
            assert(cfxn[0].post == STY[i].post && cfxn[0].g == 1.0f);
            assert(cfxn[0].bank[live(0) - 1].effect == STY[i].effect && cfxn[0].bank[live(0) - 1].rate == 48000u);
            (void)stock0;
            /* the other side of the fader plays no stock either: the node that does not own the style passes through */
            {
                unsigned calls = stock_calls;
                gen(in_l, in_r, N, amp_in);
                float *in[2] = {in_l, in_r}, *out[2] = {mid_l, mid_r};
                fill7(mid_l, mid_r, N);
                hook_cfx_process(STY[i].post ? ctl[0].node : ctl[0].spare, 2, in, 2, out, N, NULL, NULL);
                assert(stock_calls == calls && !memcmp(mid_l, in_l, sizeof(float) * N) && !memcmp(mid_r, in_r, sizeof(float) * N));
            }
            struct meter steady = {{0, 0}, 0, 0, 0, 0, 0, 0};
            run(0, 120, &steady);
            /* the engage transition: from stock to the processor on a fresh channel, steps no bigger than steady play */
            world_reset();
            claim(0);
            publish(1, STY[i].style, CFX_SLOT_ALL, 0);
            run(0, 40, NULL);
            struct meter pre = {{0, 0}, 0, 0, 0, 0, 0, 0};
            run(0, 20, &pre);
            knob(0, kv);
            struct meter trans = {{0, 0}, 0, 0, 0, 0, 0, 0};
            trans = pre; /* continue the step measurement across the knob move */
            trans.maxstep = 0;
            run(0, 20, &trans); /* ~94 ms across engage */
            char what[64];
            snprintf(what, sizeof what, "engage %s knob %.2f", STY[i].name, kv);
            bound_steps(what, &trans, steady.maxstep, 0.004f);
            run(0, 80, NULL);
            /* back to the centre band: tail rings out, then hand-back (stock bit for bit, bank released: zero CPU) */
            knob(0, 0.5f);
            struct meter tail = {{0, 0}, 0, 0, 0, 0, 0, 0};
            int back = until_handed_back(0, 8000, &tail); /* up to 37 s of audio */
            if (back < 0) {
                fprintf(stderr, "FAIL %s: not handed back after 37 s (idle=%u live=%d g=%.3f latency=%u)\n", STY[i].name, cfxn[0].idle, cfxn[0].live, cfxn[0].g,
                        cfxn[0].live ? cfx_get_latency_samples(cfxn_proc(0, cfxn[0].live - 1)) : 0u);
                abort();
            }
            PR("  %-10s side %d: engage after %d blocks, hand-back %.2f s after the knob returned (%.5f steady step)\n", STY[i].name, side, took, back * N / 48000.0, steady.maxstep);
            assert(stock_blocks(0, 20));
            assert(bstate(0, 0) != SC_PFX_LIVE && bstate(0, 1) != SC_PFX_LIVE);
            snprintf(what, sizeof what, "tail/hand-back %s", STY[i].name);
            bound_steps(what, &tail, steady.maxstep, 0.004f);
            /* and it comes back: the worker prepared a fresh bank, the knob engages it again */
            run(0, 30, NULL);
            knob(0, kv);
            assert(until_live(0, 60, NULL) >= 0);
        }
    }
}

/* ---- 5b. the knob jumps back to the middle: the official effect was not asked while the style played, and comes back with what it held then. It is
 * transparent in the middle, but what it held must not be heard as a click: not at the first way back, not when the knob jumps to and fro at once, and
 * not when the style hands the sound back at its end. */
static void test_way_back_in_one_jump(void) {
    static const unsigned waits[] = {40, 3, 2, 40, 1, 7, 5, 60, 9, 12, 25, 40}; /* blocks in the middle, off centre, in the middle, ... */
    int failed = 0;
    for (unsigned i = 0; i < CFX_EFFECT_COUNT; ++i)
        for (int side = 0; side < 2; ++side) {
            const float kv = side ? 0.93f : 0.07f;
            world_reset();
            claim(0);
            publish(1, STY[i].style, CFX_SLOT_ALL, 0);
            run(0, 40, NULL);
            knob(0, kv);
            assert(until_live(0, 200, NULL) >= 0);
            run(0, 60, NULL);
            struct meter steady = {{0, 0}, 0, 0, 0, 0, 0, 0};
            run(0, 120, &steady);
            stock_holds = 1;
            const unsigned bursts = stock_bursts;
            struct meter back = steady; /* the step from the last sample of steady play counts too */
            back.maxstep = 0;
            back.n = 0;
            for (unsigned w = 0; w < sizeof waits / sizeof *waits; ++w) {
                knob(0, w & 1 ? kv : 0.5f);
                run(0, waits[w], &back);
            }
            knob(0, 0.5f);
            assert(until_handed_back(0, 8000, &back) >= 0);
            run(0, 20, &back);
            stock_holds = 0;
            assert(stock_bursts > bursts); /* it really was asked again after a rest, and really held something */
            const float ref = steady.maxstep > dry_step() ? steady.maxstep : dry_step();
            PR("  back in one jump: %-12s knob %.2f max step %.5f (reference %.5f), %u times\n", STY[i].name, kv, back.maxstep, ref, stock_bursts - bursts);
            if (!(back.maxstep <= 1.5f * ref + 0.004f)) {
                ++failed;
                fprintf(stderr, "FAIL back in one jump %s knob %.2f: step %.5f (at sample %u) > 1.5 x steady %.5f + 0.004\n", STY[i].name, kv, back.maxstep, back.at, ref);
            }
        }
    assert(!failed);
}

/* ---- 6. style changes: crossfade on the same side, hand-over across the fader, to a classic style and to off ---- */
static float steady_step(int style, float kv) {
    world_reset();
    claim(0);
    publish(1, style, CFX_SLOT_ALL, 0);
    knob(0, kv);
    run(0, 120, NULL);
    struct meter m = {{0, 0}, 0, 0, 0, 0, 0, 0};
    run(0, 120, &m);
    return m.maxstep;
}
static void test_style_changes(void) {
    static const struct { int from, to; } pairs[] = {
        {SC_PFX_ECHO, SC_PFX_LOW_CUT_ECHO}, {SC_PFX_LOW_CUT_ECHO, SC_PFX_MOBIUS_SAW}, {SC_PFX_MOBIUS_SAW, SC_PFX_NOISE},
        {SC_PFX_FILTER, SC_PFX_CRUSH}, {SC_PFX_FILTER, SC_PFX_FLANGER}, {SC_PFX_CRUSH, SC_PFX_NOISE},     /* pre -> pre */
        {SC_PFX_ECHO, SC_PFX_REVERB}, {SC_PFX_DUB_ECHO, SC_PFX_SPACE}, {SC_PFX_REVERB, SC_PFX_ECHO},        /* post -> post */
        {SC_PFX_FILTER, SC_PFX_ECHO}, {SC_PFX_SPACE, SC_PFX_FILTER}, {SC_PFX_NOISE, SC_PFX_REVERB},         /* across the fader */
        {SC_PFX_FILTER, SC_PFX_SPIRAL}, {SC_PFX_REVERB, SC_PFX_SLIP_ROLL}, {SC_PFX_SPIRAL, SC_PFX_CRUSH},   /* to / from a classic-only style */
        {SC_PFX_FILTER, SC_PFX_OFF}, {SC_PFX_ECHO, SC_PFX_OFF}, {SC_PFX_PITCH, SC_PFX_GATE_COMP},
    };
    for (unsigned p = 0; p < sizeof pairs / sizeof *pairs; ++p) {
        for (int side = 0; side < 2; ++side) {
            const float kv = side ? 0.85f : 0.15f;
            float sa = steady_step(pairs[p].from, kv), sb = pairs[p].to ? steady_step(pairs[p].to, kv) : 0.0f;
            float steady = sa > sb ? sa : sb;
            world_reset();
            claim(0);
            publish(1, pairs[p].from, CFX_SLOT_ALL, 0);
            knob(0, kv);
            run(0, 150, NULL);
            struct meter m = {{0, 0}, 0, 0, 0, 0, 0, 0};
            run(0, 2, &m); m.maxstep = 0;
            publish(1, pairs[p].to, CFX_SLOT_ALL, 0); /* the settings change: the worker prepares the new bank before publishing */
            /* never silent: every 10 ms of the change carries signal */
            double floor_rms = 1e9;
            for (unsigned b = 0; b < 100; ++b) {
                struct meter tenms = {{0, 0}, 0, 0, 0, 0, 0, 0};
                tenms.has = m.has; tenms.last[0] = m.last[0]; tenms.last[1] = m.last[1];
                run(0, 2, &tenms);
                if (b < 12 && tenms.maxstep > m.maxstep) m.maxstep = tenms.maxstep; /* the first 110 ms: the change itself (a classic Spiral has bursts of its own later) */
                m.last[0] = tenms.last[0]; m.last[1] = tenms.last[1];
                double r = meter_rms(&tenms);
                if (r < floor_rms) floor_rms = r;
            }
            char what[96];
            snprintf(what, sizeof what, "%d -> %d knob %.2f", pairs[p].from, pairs[p].to, kv);
            bound_steps(what, &m, steady, 0.01f);
            if (!(floor_rms > 5e-4)) { fprintf(stderr, "FAIL %s: a 9 ms stretch of the change is silent (rms %.6f)\n", what, floor_rms); abort(); }
            /* settled on the target */
            run(0, 40, NULL);
            int e = cfxn_effect_of(pairs[p].to);
            if (e >= 0) assert(live(0) && cfxn[0].bank[live(0) - 1].effect == e && !cfxn[0].xf && !cfx_channels[0].dsp.current);
            else if (pairs[p].to == SC_PFX_OFF) assert(!live(0));
            else assert(!live(0) && cfx_channels[0].dsp.current);
        }
    }
    PR("style changes: %zu pairs x 2 sides, steps bounded, never silent\n", sizeof pairs / sizeof *pairs);
}

/* The style-change crossfade lasts the stated 30 ms (a zero-latency effect: nothing is held back by a warm-up). From the block that takes the
 * new bank to the block that gives the old one back: 30 ms at 48 kHz is 1440 samples, so 7 blocks of 225; not shorter (a click), not longer (a smear). */
static void test_crossfade_length(void) {
    static const struct { int from, to; } pairs[] = {{SC_PFX_FILTER, SC_PFX_CRUSH}, {SC_PFX_CRUSH, SC_PFX_NOISE}, {SC_PFX_ECHO, SC_PFX_DUB_ECHO}};
    for (unsigned p = 0; p < sizeof pairs / sizeof *pairs; ++p) {
        world_reset();
        claim(0);
        publish(1, pairs[p].from, CFX_SLOT_ALL, 0);
        knob(0, 0.85f);
        run(0, 150, NULL);
        assert(live(0) && cfxn[0].g == 1.0f && !cfxn[0].xf);
        publish(1, pairs[p].to, CFX_SLOT_ALL, 0);
        int taken = -1, done = -1;
        for (int b = 0; b < 100 && done < 0; ++b) {
            run(0, 1, NULL);
            if (taken < 0 && cfxn[0].xf) taken = b;
            if (taken >= 0 && !cfxn[0].xf) done = b;
        }
        PR("crossfade %d -> %d: taken at block %d, released at block %d (%d blocks)\n", pairs[p].from, pairs[p].to, taken, done, done - taken + 1);
        assert(taken >= 0 && done >= 0);
        assert(done - taken + 1 >= 6 && done - taken + 1 <= 8); /* 7 blocks = 1575 samples for 1440 */
    }
}

/* HOLD (a loop the processor keeps playing) is never handed back while it is on, however quiet the output looks: silent input, knob at centre. */
static void test_hold_is_not_handed_back(void) {
    world_reset();
    claim(0);
    amp_in = 0.0f; /* silence in from the start: the held loop is empty, so output and input are equally quiet, which on its own looks idle */
    publish(1, SC_PFX_ECHO, CFX_SLOT_ALL, 0);
    knob(0, 0.85f);
    run(0, 120, NULL);
    assert(live(0) && cfxn[0].g == 1.0f);
    const int lb = live(0) - 1;
    cfxn_proc(0, lb)->param[CFX_P_HOLD] = 1.0f; /* the glue only writes COLOR: HOLD stays as set */
    knob(0, 0.5f);
    run(0, 8 * 48000 / N, NULL);
    assert(live(0) == lb + 1 && cfxn[0].idle == 0u); /* still there after eight seconds, never counted idle */
    cfxn_proc(0, lb)->param[CFX_P_HOLD] = 0.0f;
    assert(until_handed_back(0, 8000, NULL) >= 0); /* released the moment the hold is off and the tail is gone */
}

/* Pending: a style selected before the worker has made its bank plays stock, and the style in use stays until the bank is there. */
static void test_pending_and_retain(void) {
    world_reset();
    claim(0);
    auto_poll = 0;
    publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0);
    knob(0, 0.9f);
    run(0, 60, NULL);
    assert(live(0));
    __atomic_store_n(&cfx_style, SC_PFX_REVERB, __ATOMIC_RELEASE); /* published without the worker: no READY reverb bank */
    struct meter m = {{0, 0}, 0, 0, 0, 0, 0, 0};
    run(0, 40, &m);
    assert(live(0) && cfxn[0].bank[live(0) - 1].effect == CFX_FILTER && !cfxn[0].xf); /* retained, not dropped to stock */
    cfx_new_service(1, SC_PFX_REVERB, CFX_SLOT_ALL, 0); /* the worker catches up */
    run(0, 60, &m);
    assert(live(0) && cfxn[0].bank[live(0) - 1].effect == CFX_REVERB && cfxn[0].post);
    /* nothing live and no bank yet, the knob just left the centre band: the dry input for at most CFXN_PREPARE_MAX_MS of audio
     * (5404: it was stock's own effect, the Sweep FX that Color FX replaces), then stock if the worker never comes */
    world_reset();
    claim(0);
    auto_poll = 0;
    __atomic_store_n(&cfx_engine_new, 1, __ATOMIC_RELEASE);
    __atomic_store_n(&cfx_style, SC_PFX_CRUSH, __ATOMIC_RELEASE);
    knob(0, 0.9f);
    assert(dry_blocks(0, PREP_BLOCKS) && !live(0));
    assert(stock_blocks(0, 20) && !live(0));
    cfx_new_service(1, SC_PFX_CRUSH, CFX_SLOT_ALL, 0);
    run(0, 10, NULL);
    assert(live(0));
    knob(0, 0.5f);
    assert(until_handed_back(0, 8000, NULL) >= 0 && stock_blocks(0, 10));
}

/* 5404, the conflict: the knob leaves the centre band on a style whose bank the worker has not made yet. Color FX owns the
 * knob at once: the dry input, never stock's own effect, and the processor then fades in from the dry input without a step. */
static void test_unprepared_knob_is_dry(void) {
    const float steady = steady_step(SC_PFX_FILTER, 0.9f);
    world_reset();
    auto_poll = 0;
    publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0); /* the channel is not claimed yet: the worker made no bank for it */
    knob(0, 0.5f);
    run(0, 8, NULL);
    knob(0, 0.9f);
    unsigned before = stock_calls;
    assert(dry_blocks(0, 3) && !live(0) && cfxn[0].base_dry);
    assert(stock_calls == before); /* stock's Sweep FX never ran on the way */
    cfx_new_service(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0); /* the worker's next wake */
    struct meter t = {{out_l[N - 1], out_r[N - 1]}, 1, 0, 0, 0, 0, 0}; /* from the last dry sample */
    run(0, 2, &t);
    assert(live(0) && !cfxn[0].from_stock);
    run(0, 20, &t);
    assert(cfxn[0].g == 1.0f && stock_calls == before);
    bound_steps("dry to Color FX after a late bank", &t, steady, 0.004f);
}

/* Review P2 (the dry cut): stock's Sweep FX is already audible (style Off, knob off centre) when a style is chosen before its
 * bank is ready. Stock goes on, bit for bit, until the bank starts and fades in from it: no cut to the dry input. */
static void test_held_stock_not_cut(void) {
    const float steady = steady_step(SC_PFX_FILTER, 0.9f);
    world_reset();
    auto_poll = 0;
    publish(1, SC_PFX_OFF, CFX_SLOT_ALL, 0);
    knob(0, 0.9f);
    assert(stock_blocks(0, 12));
    struct meter t = {{0, 0}, 0, 0, 0, 0, 0, 0};
    run(0, 1, &t);
    t.maxstep = 0.0f;
    __atomic_store_n(&cfx_style, SC_PFX_FILTER, __ATOMIC_RELEASE); /* published, the worker one wake behind */
    assert(stock_blocks(0, 8) && !live(0) && !cfxn[0].base_dry);
    t.last[0] = out_l[N - 1]; t.last[1] = out_r[N - 1];
    cfx_new_service(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0);
    run(0, 2, &t);
    assert(live(0) && cfxn[0].from_stock); /* the fade starts from stock's own output */
    run(0, 20, &t);
    assert(cfxn[0].g == 1.0f);
    bound_steps("held stock Sweep FX to Color FX", &t, steady, 0.004f);
}

/* Review P2 (no way back): a worker that never makes the bank. The dry input lasts CFXN_PREPARE_MAX_MS of audio, counted once
 * per block (both nodes of the channel run every block), then stock has the knob again and keeps it until a bank is READY. */
static void test_stalled_worker_returns_stock(void) {
    world_reset();
    auto_poll = 0;
    __atomic_store_n(&cfx_engine_new, 1, __ATOMIC_RELEASE);
    __atomic_store_n(&cfx_style, SC_PFX_FILTER, __ATOMIC_RELEASE);
    knob(0, 0.5f);
    knob(0, 0.9f);
    assert(dry_blocks(0, PREP_BLOCKS) && !live(0));
    unsigned before = stock_calls;
    run(0, 1, NULL);
    assert(stock_calls > before && !cfxn[0].base_dry && !live(0)); /* the bound is over: stock again */
    assert(stock_blocks(0, 400) && !live(0)); /* about 2 s: stock stays, no dry flicker */
    cfx_new_service(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0);
    run(0, 2, NULL);
    assert(live(0) && cfxn[0].from_stock);
}

/* A classic bank rings down over the dry input before the new engine starts (defer). If stock's Sweep FX had played off
 * centre before the classic bank, the start after the ring-down still waits on the dry input, not on stock's effect. */
static void test_classic_defer_stays_dry(void) {
    world_reset();
    auto_poll = 0;
    claim(0);
    publish(1, SC_PFX_OFF, CFX_SLOT_ALL, 0);
    knob(0, 0.9f);
    assert(stock_blocks(0, 8)); /* stock's own effect, off centre */
    cfx_render_rate = 11025; /* the new engine cannot run at this rate: Filter's classic twin plays */
    publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0);
    run(0, 80, NULL);
    assert(!live(0) && cfx_channels[0].dsp.current);
    cfx_render_rate = 48000; /* the new engine can run again; the worker has not made its bank yet */
    for (unsigned b = 0; b < 400 && cfx_channels[0].dsp.current; ++b) run(0, 1, NULL);
    assert(!cfx_channels[0].dsp.current && !live(0));
    assert(dry_blocks(0, 4) && !live(0)); /* not a step to stock's effect */
    cfx_new_service(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0);
    run(0, 2, NULL);
    assert(live(0) && !cfxn[0].from_stock);
}

/* The worker wake budget is part of the user-visible start path: one or two 225-frame
 * blocks at 48 kHz is 4.7--9.4 ms.  Keep the bound in the same test binary as the
 * pending-knob conflict check so a regression cannot silently restore the old 80 ms poll. */
static void test_start_wake_budget(void) {
    assert(CFXN_POLL_ACTIVE_MS <= 10u);
    assert(CFXN_POLL_ACTIVE_MS >= 1u);
    PR("Color FX active worker wake budget: %u ms\n", (unsigned)CFXN_POLL_ACTIVE_MS);
}
#ifndef CFXN_NO_POLL_TIMEOUT
/* The worker's wake: CFXN_POLL_ACTIVE_MS only while Color FX has work (a knob engaged on a style the new engine plays, or a
 * channel without a READY bank); 80 ms for a configured style at rest and for PX FX units, as before 5404; 900 ms otherwise. */
static void test_poll_cadence(void) {
    world_reset();
    assert(lim_poll_timeout(1) == 900); /* installed, nothing configured */
    assert(lim_poll_timeout(0) == 250); /* no inotify */
    claim(0);
    publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0);
    assert(bstate(0, 0) == SC_PFX_READY || bstate(0, 1) == SC_PFX_READY);
    assert(lim_poll_timeout(1) == 80); /* configured, centred, bank READY: the wake before 5404 */
    knob(0, 0.9f);
    assert(lim_poll_timeout(1) == CFXN_POLL_ACTIVE_MS); /* engaged */
    assert(until_live(0, 4, NULL) >= 0);
    assert(lim_poll_timeout(1) == CFXN_POLL_ACTIVE_MS);
    knob(0, 0.5f);
    assert(until_handed_back(0, 8000, NULL) >= 0);
    cfx_poll(); /* the worker makes the next bank */
    assert(lim_poll_timeout(1) == 80);
    /* per Sweep FX button: Filter plays Filter (its bank READY), Noise plays Crush (no bank yet) */
    publish(1, SC_PFX_OFF, CFX_SLOT_PER_SWEEP, cfx_override_set(cfx_override_set(0u, CFX_TYPE_FILTER, SC_PFX_FILTER), CFX_TYPE_NOISE, SC_PFX_CRUSH));
    assert(lim_poll_timeout(1) == 80);
    set_type(0, "Noise");
    knob(0, 0.5f); /* the button change reaches the hook through setValue, centred */
    assert(lim_poll_timeout(1) == CFXN_POLL_ACTIVE_MS); /* Crush has no READY bank */
    cfx_poll();
    assert(lim_poll_timeout(1) == 80);
    /* a knob off centre with nothing for Color FX to play is not Color FX work */
    publish(1, SC_PFX_OFF, CFX_SLOT_ALL, 0);
    knob(0, 0.9f);
    assert(lim_poll_timeout(1) == 900);
    knob(0, 0.5f);
#if !defined(__aarch64__)
    /* PX FX units keep the 80 ms wake they had before 5404 */
    fx_selector_supported = 1;
    __atomic_store_n(&sc_pfx_routes[0].route, 1u, __ATOMIC_RELEASE);
    assert(lim_poll_timeout(1) == 80);
    __atomic_store_n(&sc_pfx_routes[0].route, 0u, __ATOMIC_RELEASE);
    memset(px_unit_ever_armed, 0, sizeof px_unit_ever_armed);
    fx_selector_supported = 0;
#endif
    PR("poll cadence: idle=900 ms, configured=80 ms, engaged or no READY bank=%u ms\n", (unsigned)CFXN_POLL_ACTIVE_MS);
}
#endif

/* ---- 7. render rate changes ---- */
static void test_rate_changes(void) {
    for (unsigned i = 0; i < CFX_EFFECT_COUNT; ++i) {
        world_reset();
        claim(0);
        publish(1, STY[i].style, CFX_SLOT_ALL, 0);
        knob(0, 0.8f);
        run(0, 120, NULL);
        assert(live(0));
        float steady = steady_step(STY[i].style, 0.8f);
        world_reset(); claim(0); publish(1, STY[i].style, CFX_SLOT_ALL, 0); knob(0, 0.8f); run(0, 120, NULL);
        const unsigned seq[] = {48000, 96000, 44100, 88200, 0, 48000};
        int bank_before = live(0);
        for (unsigned s = 0; s < sizeof seq / sizeof *seq; ++s) {
            struct meter m = {{0, 0}, 0, 0, 0, 0, 0, 0};
            run(0, 1, &m); m.maxstep = 0;
            __atomic_store_n(&cfx_render_rate, seq[s], __ATOMIC_RELAXED);
            unsigned want = seq[s] ? seq[s] : 48000u;
            unsigned cur = cfxn[0].bank[live(0) - 1].rate;
            if (want == cur) {
                /* 0 <-> 48000 and a repeat: no change at all, the same bank keeps playing at full wet */
                run(0, 60, &m);
                assert(live(0) == bank_before && cfxn[0].g == 1.0f);
            } else {
                int dipped = 0;
                for (unsigned b = 0; b < 200; ++b) { run(0, 1, &m); if (cfxn[0].g < 1.0f) dipped = 1; if (live(0) && cfxn[0].bank[live(0) - 1].rate == want && cfxn[0].g == 1.0f && dipped) break; }
                assert(dipped && live(0) && cfxn[0].bank[live(0) - 1].rate == want && cfxn[0].g == 1.0f);
                bank_before = live(0);
            }
            char what[80];
            snprintf(what, sizeof what, "rate %s -> %u", STY[i].name, want);
            bound_steps(what, &m, steady, 0.012f);
        }
    }
    /* the wet path is out in about 10 ms: after 700 samples at 48 kHz the gain is 0 (stock plays meanwhile) */
    world_reset(); claim(0); publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0); knob(0, 0.8f); run(0, 120, NULL);
    auto_poll = 0;
    __atomic_store_n(&cfx_render_rate, 96000u, __ATOMIC_RELAXED);
    run(0, 3, NULL); /* 675 samples */
    assert(cfxn[0].g == 0.0f || !live(0));
    PR("rate changes 0/48000/96000/44100/88200: fade 10 ms, re-prepare, no step\n");
}

/* ---- 7b. a bank taken between find and take: the generation number ---- */
static int race_fired, race_same;
static int race_to;
static void race_hook(struct cfxn_chan *n, int b) { /* the worker acts between the audio thread's find and its take */
    if (race_fired) return;
    race_fired = 1;
    if (race_same) { /* prepared again for the very same effect and rate: only the generation tells it apart */
        unsigned w = __atomic_load_n(&n->bank[b].state, __ATOMIC_ACQUIRE);
        assert(__atomic_compare_exchange_n(&n->bank[b].state, &w, CFXN_WORD(CFXN_GEN(w), SC_PFX_PREPARING), 0, __ATOMIC_ACQUIRE, __ATOMIC_RELAXED));
        __atomic_store_n(&n->bank[b].state, CFXN_WORD(CFXN_GEN(w) + 1u, SC_PFX_READY), __ATOMIC_RELEASE);
    } else {
        cfxn_service_channel(0, race_to, 48000u); /* the other bank is busy: the READY one nobody wants is taken back */
    }
}
static void test_take_race(void) {
    /* direct: the READY bank is re-prepared into another effect after find_ready read it */
    world_reset();
    claim(0);
    cfxn_service_channel(0, CFX_FILTER, 48000u);
    assert(bstate(0, 0) == SC_PFX_READY && CFXN_GEN(cfxn[0].bank[0].state) == 1u);
    __atomic_store_n(&cfxn[0].bank[1].state, CFXN_WORD(0u, SC_PFX_LIVE), __ATOMIC_RELEASE); /* busy: the worker has only bank 0 to take back */
    unsigned word = 0;
    assert(cfxn_find_ready(&cfxn[0], CFX_FILTER, 48000u, &word) == 0);
    race_fired = 0; race_same = 0; race_to = CFX_CRUSH;
    cfxn_test_before_take = race_hook;
    assert(!cfxn_take(&cfxn[0], 0, word));
    cfxn_test_before_take = NULL;
    assert(race_fired && bstate(0, 0) == SC_PFX_READY && cfxn[0].bank[0].effect == CFX_CRUSH); /* the new bank is kept for its own style */
    assert(CFXN_GEN(cfxn[0].bank[0].state) == 2u);
    assert(cfxn_find_ready(&cfxn[0], CFX_FILTER, 48000u, NULL) < 0 && cfxn_find_ready(&cfxn[0], CFX_CRUSH, 48000u, &word) == 0);
    assert(cfxn_take(&cfxn[0], 0, word) && bstate(0, 0) == SC_PFX_LIVE);
    /* the same effect and rate prepared again in between: the old word is refused, the next find takes it */
    world_reset();
    claim(0);
    cfxn_service_channel(0, CFX_FILTER, 48000u);
    assert(cfxn_find_ready(&cfxn[0], CFX_FILTER, 48000u, &word) == 0);
    race_fired = 0; race_same = 1;
    cfxn_test_before_take = race_hook;
    assert(!cfxn_take(&cfxn[0], 0, word));
    cfxn_test_before_take = NULL;
    assert(bstate(0, 0) == SC_PFX_READY && CFXN_GEN(cfxn[0].bank[0].state) == CFXN_GEN(word) + 1u);
    assert(cfxn_find_ready(&cfxn[0], CFX_FILTER, 48000u, &word) == 0 && cfxn_take(&cfxn[0], 0, word));
    /* through the audio path: a Filter style, the race flips the READY bank to Crush; what plays is never the wrong processor */
    world_reset();
    claim(0);
    auto_poll = 0;
    publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0);
    __atomic_store_n(&cfxn[0].bank[1].state, CFXN_WORD(0u, SC_PFX_LIVE), __ATOMIC_RELEASE);
    race_fired = 0; race_same = 0; race_to = CFX_CRUSH;
    cfxn_test_before_take = race_hook;
    knob(0, 0.85f);
    for (unsigned b = 0; b < 400; ++b) {
        if (b == 20) { auto_poll = 1; poll_cnt = 0; } /* the worker catches up: Filter again in the bank it took back */
        run(0, 1, NULL);
        if (live(0)) assert(cfxn[0].bank[live(0) - 1].effect == CFX_FILTER);
    }
    cfxn_test_before_take = NULL;
    assert(race_fired && live(0) && cfxn[0].bank[live(0) - 1].effect == CFX_FILTER && cfxn[0].g == 1.0f);
}

/* ---- 7c. the failure flags are cleared when a bank can be made again ---- */
static void test_fail_flags(void) {
    world_reset();
    claim(0);
    cfxn_service_channel(0, 99, 48000u); /* cfx_create fails for an unknown effect */
    assert(cfxn[0].fail == cfxn_fail_word(99, 48000u) && cfxn_failed_any == 1u);
    cfxn_service_channel(0, CFX_FILTER, 48000u); /* the next bank is made: no failure is left */
    assert(cfxn[0].fail == 0u && cfxn_failed_any == 0u && bstate(0, 0) == SC_PFX_READY);
    /* another channel's failure keeps the flag */
    world_reset();
    claim(0);
    cfxn[1].fail = cfxn_fail_word(CFX_REVERB, 48000u);
    cfxn_failed_any = 1u;
    cfxn_service_channel(0, CFX_FILTER, 48000u);
    assert(cfxn[0].fail == 0u && cfxn_failed_any == 1u);
    cfxn[1].fail = 0u;
    cfxn_service_channel(0, CFX_CRUSH, 48000u);
    assert(cfxn_failed_any == 0u);
    /* a failed channel falls back (twin or stock); once the failure is gone through a re-prepare it plays the new bank again */
    world_reset();
    claim(0);
    cfxn[0].fail = cfxn_fail_word(CFX_FILTER, 48000u);
    cfxn_failed_any = 1u;
    publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0);
    knob(0, 0.85f);
    run(0, 60, NULL);
    assert(!live(0));
    cfxn_reset_failures(); /* what a switch of engine does */
    cfxn_service_channel(0, CFX_FILTER, 48000u);
    run(0, 60, NULL);
    assert(live(0) && cfxn_failed_any == 0u);
}

/* ---- 7d. hand-back of latency effects (real Pitch and Auto Tune), a zero-latency effect and a long tail (Reverb) ---- */
static float signal_step(float amp) { /* the largest sample step of the generator's own signal (state restored) */
    unsigned save = lcg; double a = ph1, b = ph2, c = ph3, d = ph4;
    float prev, mx = 0.0f;
    gen(in_l, in_r, 1, amp); prev = in_l[0];
    for (int j = 0; j < 4000; ++j) { gen(in_l, in_r, 1, amp); float dd = fabsf(in_l[0] - prev); if (dd > mx) mx = dd; prev = in_l[0]; }
    lcg = save; ph1 = a; ph2 = b; ph3 = c; ph4 = d;
    return mx;
}
static void test_handback_latency(void) {
    /* max_s: the stated hand-back time after the knob is back at centre. The idle wait (250 ms) and the 30 ms fade are a floor of
     * 0.28 s; Pitch (0.70 s measured) and Jet-like release ramps add their own, a Reverb its tail (2.6 s measured). */
    static const struct { int style; int effect; const char *name; int latency; int tail; double max_s; } E[] = {
        {SC_PFX_PITCH, CFX_PITCH, "pitch", 1, 0, 1.0}, {SC_PFX_AUTO_TUNE, CFX_AUTO_TUNE, "auto_tune", 1, 0, 1.0},
        {SC_PFX_FILTER, CFX_FILTER, "filter", 0, 0, 0.5}, {SC_PFX_REVERB, CFX_REVERB, "reverb", 0, 1, 6.0},
    };
    for (unsigned e = 0; e < sizeof E / sizeof *E; ++e)
        for (int side = 0; side < 2; ++side) {
            world_reset();
            claim(0);
            publish(1, E[e].style, CFX_SLOT_ALL, 0);
            run(0, 40, NULL);
            knob(0, side ? 0.93f : 0.07f);
            assert(until_live(0, 200, NULL) >= 0);
            run(0, 100, NULL);
            assert(live(0) && cfxn[0].g == 1.0f);
            const unsigned lat = cfx_get_latency_samples(cfxn_proc(0, live(0) - 1));
            assert(E[e].latency ? (lat >= 600u && lat <= CFX_MAX_LATENCY_SAMPLES) : lat == 0u); /* the real Pitch / Auto Tune report theirs */
            /* back to centre: the dry input is the reference (stock is transparent there, once its 20 ms smoothing has settled) */
            knob(0, 0.5f);
            struct meter tail = {{0, 0}, 0, 0, 0, 0, 0, 0};
            static float dev_hist[8000], tl_in[8000 * N];
            int back = -1, last_loud = -1;
            for (unsigned b = 0; b < 8000 && back < 0; ++b) {
                tick_worker();
                gen(in_l, in_r, N, amp_in);
                memcpy(tl_in + (size_t)b * N, in_l, sizeof(float) * N);
                cycle_in(0, N, 0);
                meter_feed(&tail, out_l, out_r, N);
                /* the reference is the dry input delayed by the effect's own latency (stock is transparent there once its 20 ms
                 * smoothing has settled): what the processor leaves of a tail is the difference */
                float dv = 0.0f;
                for (int i = 0; i < N; ++i) {
                    const long at = (long)b * N + i - (long)lat;
                    const float ref = at < 0 ? 0.0f : tl_in[at];
                    float d1 = fabsf(out_l[i] - ref);
                    if (d1 > dv) dv = d1;
                }
                dev_hist[b] = dv;
                if (!live(0)) back = (int)b;
            }
            assert(back >= 0);
            const double secs = back * N / 48000.0;
            assert(secs <= E[e].max_s);
            assert(secs >= 0.250); /* never earlier than the idle wait */
            /* the tail is never cut: the output is within -80 dBFS of the dry input for the last blocks before the hand-back, and
             * the last audible (-60 dBFS) stretch is over before it started */
            /* The hand-back starts only after 250 ms of silence under -90 dBFS (53 blocks), and the processors' last 30 ms are a
             * crossfade (a latency effect's moves the audio by its latency, stock's own effect eases in under it: those blocks are judged by the step bound only): the
             * last audible (-60 dBFS) stretch ends before that, and the output was within -80 dBFS of the reference until then. */
            const int fade_blocks = 8;
            for (int b = 8 + (int)lat / N + 1; b <= (back - fade_blocks); ++b)
                if (dev_hist[b] > 1.0e-3f) last_loud = b; /* -60 dBFS from the reference */
            if (!(last_loud <= back - 60)) { fprintf(stderr, "FAIL %s side %d: audible tail at block %d, hand-back at %d\n", E[e].name, side, last_loud, back); abort(); }
            for (int b = back - 60 > 9 + (int)lat / N ? back - 60 : 9 + (int)lat / N; b <= (back - fade_blocks); ++b)
                if (!(dev_hist[b] < 1.0e-4f)) { fprintf(stderr, "FAIL %s side %d: tail cut, deviation %.6f at block %d of %d\n", E[e].name, side, dev_hist[b], b, back); abort(); }
            /* handover step against the signal's own largest step */
            const float ds = signal_step(amp_in);
            PR("  hand-back %-9s side %d: %.3f s, latency %u samples, max step %.5f (dry signal %.5f)\n", E[e].name, side, secs, lat, tail.maxstep, ds);
            if (!(tail.maxstep <= 1.5f * ds + 0.004f)) {
                fprintf(stderr, "FAIL hand-back %s side %d: step %.5f > 1.5 x %.5f + 0.004\n", E[e].name, side, tail.maxstep, ds);
                abort();
            }
            /* idle: no bank live or crossfading, no history, stock bit for bit, the processors no longer called */
            assert(!cfxn[0].xf && cfxn[0].idle == 0u && cfxn[0].hist_valid == 0u && bstate(0, 0) != SC_PFX_LIVE && bstate(0, 1) != SC_PFX_LIVE);
            assert(stock_blocks(0, 20));
            /* and it engages again */
            knob(0, side ? 0.93f : 0.07f);
            assert(until_live(0, 200, NULL) >= 0);
        }
    PR("hand-back: real Pitch / Auto Tune, Filter and Reverb return to stock, tails intact\n");
}

/* ---- 7e. handovers on a bright, full-scale signal: engage, back to centre, to Off; every style, both sides ---- */
static void test_bright_handovers(void) {
    float worst_ratio = 0.0f;
    for (unsigned i = 0; i < CFX_EFFECT_COUNT; ++i)
        for (int side = 0; side < 2; ++side)
            for (int how = 0; how < 3; ++how) { /* 0 engage, 1 back to centre, 2 style Off with the knob left off centre */
                world_reset();
                bright = 1;
                amp_in = 0.95f;
                const float kv = side ? 0.93f : 0.07f;
                claim(0);
                publish(1, STY[i].style, CFX_SLOT_ALL, 0);
                run(0, 40, NULL);
                struct meter m = {{0, 0}, 0, 0, 0, 0, 0, 0};
                if (how == 0) {
                    run(0, 20, &m); m.maxstep = 0;
                    knob(0, kv);
                    run(0, 30, &m);
                } else {
                    knob(0, kv);
                    assert(until_live(0, 200, NULL) >= 0);
                    run(0, 120, &m); m.maxstep = 0;
                    if (how == 1) knob(0, 0.5f); else publish(1, SC_PFX_OFF, CFX_SLOT_ALL, 0);
                    for (unsigned b = 0; b < (how == 1 ? 8000u : 300u); ++b) {
                        run(0, 1, &m);
                        if (how == 1 && !live(0)) break;
                    }
                }
                const float ds = signal_step(amp_in);
                const float ratio = m.maxstep / ds;
                if (ratio > worst_ratio) worst_ratio = ratio;
                PR("  bright %-9s side %d %s: max step %.4f (dry %.4f, x%.2f)\n", STY[i].name, side, how == 0 ? "engage" : (how == 1 ? "to centre" : "to Off"), m.maxstep, ds, ratio);
                if (!(m.maxstep <= 3.0f * ds)) {
                    fprintf(stderr, "FAIL bright %s side %d %s: step %.4f > 3 x dry step %.4f\n", STY[i].name, side, how == 0 ? "engage" : (how == 1 ? "to centre" : "to Off"), m.maxstep, ds);
                    abort();
                }
            }
    PR("bright full-scale handovers: all 14 styles within 3 x the dry signal's step (worst x%.2f)\n", worst_ratio);
    (void)worst_ratio;
}

/* ---- 8. fallbacks ---- */
static void test_fallbacks(void) {
    test_take_race();

    /* unsupported render rate (outside 22.05..96 kHz): the classic twin of Filter / Dub Echo / Space, stock for the rest */
    for (unsigned i = 0; i < CFX_EFFECT_COUNT; ++i) {
        world_reset();
        claim(0);
        cfx_render_rate = 11025;
        publish(1, STY[i].style, CFX_SLOT_ALL, 0);
        knob(0, 0.85f);
        run(0, 80, NULL);
        int twin = STY[i].style == SC_PFX_FILTER || STY[i].style == SC_PFX_DUB_ECHO || STY[i].style == SC_PFX_SPACE;
        assert(!live(0));
        assert(!!cfx_channels[0].dsp.current == twin);
        if (!twin) { knob(0, 0.85f); assert(stock_blocks(0, 20)); }
        PR("  rate 11025 %-10s -> %s\n", STY[i].name, twin ? "classic twin" : "stock");
    }
    /* a bank that could not be made: the worker records it, the audio thread falls back, retries only for another configuration */
    world_reset();
    claim(0);
    cfxn_service_channel(0, 99, 48000); /* cfx_create fails for an unknown effect */
    assert(cfxn[0].fail == cfxn_fail_word(99, 48000) && cfxn_failed_any == 1);
    assert(bstate(0, 0) == SC_PFX_DIRTY && bstate(0, 1) == SC_PFX_DIRTY);
    for (unsigned i = 0; i < CFX_EFFECT_COUNT; ++i) {
        world_reset();
        claim(0);
        cfxn[0].fail = cfxn_fail_word(STY[i].effect, 48000);
        cfxn_failed_any = 1;
        publish(1, STY[i].style, CFX_SLOT_ALL, 0); /* the failure word stops the worker retrying this bank */
        assert(bstate(0, 0) == SC_PFX_DIRTY);
        knob(0, 0.85f);
        run(0, 80, NULL);
        int twin = STY[i].style == SC_PFX_FILTER || STY[i].style == SC_PFX_DUB_ECHO || STY[i].style == SC_PFX_SPACE;
        assert(!live(0) && !!cfx_channels[0].dsp.current == twin);
        if (!twin) assert(stock_blocks(0, 10));
    }
    /* the classic banks are not prepared for the new engine until they are wanted */
    world_reset();
    claim(0);
    publish(1, SC_PFX_REVERB, CFX_SLOT_ALL, 0);
    assert(__atomic_load_n(&cfx_channels[0].dsp.bank_state[0], __ATOMIC_ACQUIRE) == SC_PFX_DIRTY && !cfx_classic_armed);
    publish(1, SC_PFX_SPIRAL, CFX_SLOT_ALL, 0);
    assert(__atomic_load_n(&cfx_channels[0].dsp.bank_state[0], __ATOMIC_ACQUIRE) == SC_PFX_READY && cfx_classic_armed);
    /* engine new + Spiral: the classic banks play it, no new bank is live */
    knob(0, 0.9f);
    run(0, 80, NULL);
    assert(!live(0) && cfx_channels[0].dsp.current);
    /* NULL post-fader node: the post styles play on the main node */
    for (unsigned i = 0; i < CFX_EFFECT_COUNT; ++i) {
        if (!STY[i].post) continue;
        world_reset();
        ctl[0].spare = NULL;
        claim(0);
        publish(1, STY[i].style, CFX_SLOT_ALL, 0);
        knob(0, 0.85f);
        assert(until_live(0, 200, NULL) >= 0 && !cfxn[0].post);
        struct meter m = {{0, 0}, 0, 0, 0, 0, 0, 0};
        run(0, 100, &m);
        assert(m.peak > 0.0f);
        knob(0, 0.5f);
        assert(until_handed_back(0, 8000, NULL) >= 0);
        assert(stock_blocks(0, 10));
    }
    /* the spare goes away while a post style plays: faded out on the main node, no click and no hang */
    world_reset(); claim(0); publish(1, SC_PFX_REVERB, CFX_SLOT_ALL, 0); knob(0, 0.85f); run(0, 100, NULL);
    assert(live(0) && cfxn[0].post);
    __atomic_store_n(&cfx_channels[0].spare, NULL, __ATOMIC_RELEASE);
    ctl[0].spare = NULL;
    struct meter gone = {{0, 0}, 0, 0, 0, 0, 0, 0};
    run(0, 200, &gone);
    assert(live(0) && !cfxn[0].post && gone.peak > 0.0f); /* faded out, started again on the main node */
    /* not stereo, or a block longer than the scratch: stock, untouched */
    world_reset(); claim(0); publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0); knob(0, 0.85f); run(0, 80, NULL);
    assert(live(0));
    {
        float l[N] = {0}, r[N] = {0}, *mono[1] = {l}, *pair[2] = {l, r};
        unsigned calls = stock_calls;
        hook_cfx_process(ctl[0].node, 1, mono, 2, pair, N, NULL, NULL);
        assert(stock_calls == calls + 1);
        static float big[2][MAXB * 2], *bp[2] = {big[0], big[1]};
        for (int i = 0; i < MAXB * 2; ++i) big[0][i] = big[1][i] = 0.1f;
        hook_cfx_process(ctl[0].node, 2, bp, 2, bp, MAXB * 2, NULL, NULL);
        for (int i = 0; i < MAXB * 2; ++i) assert(isfinite(big[0][i]) && fabsf(big[0][i]) <= 4.0f);
        run(0, 40, NULL); /* the channel goes on */
    }
    /* a failed bank for the style in use while it plays: fade out, then the twin / stock */
    world_reset(); claim(0); publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0); knob(0, 0.85f); run(0, 80, NULL);
    assert(live(0));
    cfxn[0].fail = cfxn_fail_word(CFX_FILTER, 48000);
    run(0, 80, NULL);
    assert(!live(0));
}

/* ---- 9. four channels, four different styles at once; each is independent of the others ---- */
static const char *const four_types[4] = {"Filter", "Noise", "Dub Echo", "Wash"};
static const int four_styles[4] = {SC_PFX_CRUSH, SC_PFX_REVERB, SC_PFX_FLANGER, SC_PFX_SPACE};
static unsigned four_overrides(void) {
    unsigned ovr = 0;
    ovr = cfx_override_set(ovr, CFX_TYPE_FILTER, SC_PFX_CRUSH);
    ovr = cfx_override_set(ovr, CFX_TYPE_NOISE, SC_PFX_REVERB);
    ovr = cfx_override_set(ovr, CFX_TYPE_ECHO, SC_PFX_FLANGER);
    ovr = cfx_override_set(ovr, CFX_TYPE_WASH, SC_PFX_SPACE);
    return ovr;
}
enum { FOURB = 160 };
/* Runs FOURB blocks. `only` < 0: all four channels (channel 3's knob stays at centre); else just channel `only`.
 * out[k] gets channel k's left output. */
static void four_run(int only, float (*out)[FOURB * N]) {
    world_reset();
    for (int k = 0; k < 4; ++k) set_type(k, four_types[k]);
    for (int k = 0; k < 4; ++k) if (only < 0 || k == only) claim(k);
    publish(1, SC_PFX_SPIRAL, CFX_SLOT_PER_SWEEP, four_overrides());
    auto_poll = 0;
    for (int k = 0; k < 3; ++k) if (only < 0 || k == only) knob(k, k == 0 ? 0.2f : (k == 1 ? 0.75f : 0.9f));
    lcg = 777; ph1 = ph2 = ph3 = 0;
    for (unsigned b = 0; b < FOURB; ++b) {
        if (b % 17 == 0) cfx_poll();
        gen(in_l, in_r, N, 0.3f);
        float il[N], ir[N];
        memcpy(il, in_l, sizeof il); memcpy(ir, in_r, sizeof ir);
        for (int k = 0; k < 4; ++k) {
            if (only >= 0 && k != only) continue;
            memcpy(in_l, il, sizeof il); memcpy(in_r, ir, sizeof ir);
            cycle_in(k, N, 0);
            memcpy(out[k] + b * N, out_l, sizeof(float) * N);
            if (k == 3) for (int i = 0; i < N; ++i) { float e = il[i] * 1.0f; assert(!memcmp(&out_l[i], &e, 4)); }
        }
    }
}
static void test_four_channels(void) {
    static float together[4][FOURB * N], alone[4][FOURB * N];
    four_run(-1, together);
    for (int k = 0; k < 3; ++k) {
        assert(live(k) && cfxn[k].bank[live(k) - 1].effect == cfxn_effect_of(four_styles[k]));
        assert(cfxn[k].post == cfxn_is_post(cfxn[k].bank[live(k) - 1].effect));
    }
    assert(!live(3));
    /* four different outputs */
    for (int a = 0; a < 3; ++a)
        for (int b = a + 1; b < 3; ++b) {
            double d = 0;
            for (unsigned i = 100 * N; i < FOURB * N; ++i) d += fabs((double)together[a][i] - together[b][i]);
            assert(d > 1.0);
        }
    /* channel k alone, same input: bit for bit the same output (no shared state, no cross talk) */
    for (int k = 0; k < 3; ++k) {
        four_run(k, alone);
        for (unsigned i = 0; i < FOURB * N; ++i)
            if (memcmp(&alone[k][i], &together[k][i], 4)) { fprintf(stderr, "channel %d (style %d) differs at sample %u: alone %.6f together %.6f\n", k, four_styles[k], i, alone[k][i], together[k][i]); abort(); }
    }
    PR("four channels, four styles: independent, bit for bit the same as each channel alone\n");
}

/* ---- 10. classic <-> new while audio runs ---- */
static void test_engine_switch(void) {
    static const int styles[] = {SC_PFX_FILTER, SC_PFX_DUB_ECHO, SC_PFX_SPACE, SC_PFX_REVERB, SC_PFX_SPIRAL};
    for (unsigned s = 0; s < sizeof styles / sizeof *styles; ++s) {
        for (float kv = 0.1f; kv < 1.0f; kv += 0.8f) {
            world_reset();
            claim(0);
            publish(0, styles[s], CFX_SLOT_ALL, 0);
            knob(0, kv);
            run(0, 80, NULL);
            struct meter hist = {{0, 0}, 0, 0, 0, 0, 0, 0};
            float ref = 0;
            { struct meter m = {{0, 0}, 0, 0, 0, 0, 0, 0}; run(0, 100, &m); ref = m.maxstep; }
            run(0, 1, &hist); hist.maxstep = 0;
            double floor_rms = 1e9;
            for (unsigned flip = 0; flip < 8; ++flip) {
                publish((int)(flip & 1) ^ 1, styles[s], CFX_SLOT_ALL, 0);
                for (unsigned b = 0; b < 120; ++b) {
                    struct meter tenms = {{0, 0}, 0, 0, 0, 0, 0, 0};
                    tenms.has = hist.has; tenms.last[0] = hist.last[0]; tenms.last[1] = hist.last[1];
                    run(0, 2, &tenms);
                    if (tenms.maxstep > hist.maxstep) hist.maxstep = tenms.maxstep;
                    if (getenv("CFXN_DBG") && tenms.maxstep > 0.1f) fprintf(stderr, "  dbg style %d flip %u b %u eng %d live %d g %.3f dsp %d step %.3f at %u\n", styles[s], flip, b, eng_new(), live(0), cfxn[0].g, cfx_channels[0].dsp.current, tenms.maxstep, tenms.at);
                    hist.last[0] = tenms.last[0]; hist.last[1] = tenms.last[1];
                    double r = meter_rms(&tenms);
                    if (b > 2 && r < floor_rms) floor_rms = r;
                }
            }
            char what[80];
            snprintf(what, sizeof what, "classic<->new style %d knob %.1f", styles[s], kv);
            /* a classic bank is a different sound from a new one: the bound is on the steps, with room for the change of level */
            bound_steps(what, &hist, ref > 0.02f ? ref : 0.02f, 0.03f);
            if (!(floor_rms > 5e-4)) { fprintf(stderr, "FAIL %s: silent stretch (rms %.6f)\n", what, floor_rms); abort(); }
            /* ends on the engine it was switched to, never with both playing */
            run(0, 80, NULL);
            assert(!(live(0) && cfx_channels[0].dsp.current));
            assert(eng_new() ? (live(0) || cfx_channels[0].dsp.current) : (!live(0)));
        }
    }
    PR("classic <-> new switched 8 times per style, no step beyond the bound, never silent\n");
}

/* ---- 11. hostile input: never NaN or inf, never past the clamp ---- */
static void test_hostile_input(void) {
    static const float poison[] = {NAN, INFINITY, -INFINITY, 1.0e30f, -1.0e30f, 3.0e38f, 65536.0f, 0.0f};
    for (unsigned i = 0; i < CFX_EFFECT_COUNT; ++i) {
        world_reset();
        claim(0);
        publish(1, STY[i].style, CFX_SLOT_ALL, 0);
        knob(0, 0.85f);
        run(0, 80, NULL);
        for (unsigned p = 0; p < sizeof poison / sizeof *poison; ++p) {
            for (unsigned b = 0; b < 4; ++b) {
                gen(in_l, in_r, N, 0.3f);
                for (int j = 0; j < N; j += 17) { in_l[j] = poison[p]; in_r[(j + 5) % N] = poison[(p + 3) % (sizeof poison / sizeof *poison)]; }
                cycle_in(0, N, 0);
                for (int j = 0; j < N; ++j) assert(isfinite(out_l[j]) && isfinite(out_r[j]) && fabsf(out_l[j]) <= 4.0f && fabsf(out_r[j]) <= 4.0f);
            }
            run(0, 40, NULL);
        }
        /* and the processors are still alive after it */
        struct meter m = {{0, 0}, 0, 0, 0, 0, 0, 0};
        run(0, 60, &m);
        assert(m.peak > 1e-4f || STY[i].effect == CFX_GATE_COMP);
    }
    PR("hostile input (NaN, inf, 1e30): all 14 styles stay finite and inside the clamp\n");
}

/* ---- 12. hand-back is a sum-to-one fade: with a transparent stock (gain 1) the output never swells ---- */
static void test_no_swell(void) {
    /* the fade law itself, on the hook's own ramp: engaged -> centre with y == x gives out == x (constant amplitude) */
    world_reset();
    stock_gain = 1.0f;
    claim(0);
    publish(1, SC_PFX_FILTER, CFX_SLOT_ALL, 0);
    knob(0, 0.9f);
    run(0, 100, NULL);
    knob(0, 0.5f);
    run(0, 60, NULL); /* the filter has opened; y == x within the smoother */
    struct meter m = {{0, 0}, 0, 0, 0, 0, 0, 0};
    float ratio_max = 0;
    for (unsigned b = 0; b < 400 && live(0); ++b) {
        tick_worker();
        gen(in_l, in_r, N, 0.3f);
        cycle_in(0, N, 0);
        meter_feed(&m, out_l, out_r, N);
        for (int j = 0; j < N; ++j) { float a = fabsf(in_l[j]), o = fabsf(out_l[j]); if (a > 0.05f && o / a > ratio_max) ratio_max = o / a; }
    }
    assert(!live(0));
    PR("hand-back with transparent stock: out/in at most %.4f (equal power would give 1.41)\n", ratio_max);
    assert(ratio_max < 1.03f);
}

/* ---- 13. settings.conf -> the published state (lim_poll_step), players and defaults ---- */
static void write_conf(const char *path, const char *text) {
    char tmp[PATH_MAX];
    snprintf(tmp, sizeof tmp, "%s.tmp", path);
    FILE *f = fopen(tmp, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f) && !rename(tmp, path));
}
static void test_settings(void) {
    char dir[] = "/tmp/cfxn-settings-XXXXXX";
    assert(mkdtemp(dir));
    char board[PATH_MAX], conf[PATH_MAX];
    snprintf(board, sizeof board, "%s/product-code", dir);
    snprintf(conf, sizeof conf, "%s/settings.conf", dir);
    const char *saved_board = product_code_path, *saved_conf = four_deck_settings;
    product_code_path = board;
    four_deck_settings = conf;
    write_conf(board, "JC11\n");
    struct { const char *text; int engine, style, slot; } cases[] = {
        {"pioneer_fx=reverb\ncolor_fx_engine=new\n", 1, SC_PFX_REVERB, CFX_SLOT_ALL},
        {"pioneer_fx=reverb\n", 1, SC_PFX_REVERB, CFX_SLOT_ALL},
        {"color_fx_engine=classic\npioneer_fx=crush\n", 1, SC_PFX_CRUSH, CFX_SLOT_ALL},
        {"color_fx_engine=NEW\npioneer_fx=echo\n", 1, SC_PFX_ECHO, CFX_SLOT_ALL},
        {"color_fx_engine=turbo\n", 1, 0, CFX_SLOT_ALL},
        {"color_fx_engine=\n", 1, 0, CFX_SLOT_ALL},
        {"color_fx_engine=new\n", 1, 0, CFX_SLOT_ALL},
        {"color_fx_engine=new\npioneer_fx=jet\n", 1, SC_PFX_FLANGER, CFX_SLOT_ALL},
        {"color_fx_engine=new\npioneer_fx=6\n", 1, 0, CFX_SLOT_ALL},
        {"color_fx_engine=new\npioneer_fx=jet_flanger\n", 1, 0, CFX_SLOT_ALL},
        {"color_fx_engine=new\npioneer_fx=auto_tune\ncolor_fx_slot=filter\n", 1, SC_PFX_AUTO_TUNE, CFX_SLOT_FILTER},
        {"color_fx_engine=new\npioneer_fx=gate_comp\n", 1, SC_PFX_GATE_COMP, CFX_SLOT_ALL},
        {"color_fx_engine=new\npioneer_fx=sweep\n", 1, SC_PFX_SWEEP, CFX_SLOT_ALL},
        {"color_fx_engine=new\npioneer_fx=pitch\n", 1, SC_PFX_PITCH, CFX_SLOT_ALL},
        {"color_fx_engine=new\npioneer_fx=noise\n", 1, SC_PFX_NOISE, CFX_SLOT_ALL},
        {"pioneer_fx=dub_echo\n", 1, SC_PFX_DUB_ECHO, CFX_SLOT_ALL},
    };
    for (unsigned i = 0; i < sizeof cases / sizeof *cases; ++i) {
        world_reset();
        cfx_installed = 1;
        write_conf(conf, cases[i].text);
        lim_poll_once();
        assert(cfx_engine_new == cases[i].engine && cfx_style == cases[i].style && cfx_slot == cases[i].slot);
    }
    /* per-button styles and the new styles in them */
    world_reset();
    write_conf(conf, "color_fx_engine=new\ncolor_fx_slot=per_sweep\npioneer_fx_echo=auto_tune\npioneer_fx_wash=gate_comp\npioneer_fx_filter=jet\npioneer_fx_noise=bogus\npioneer_fx_reverb=sweep\n");
    lim_poll_once();
    assert(cfx_engine_new == 1 && cfx_slot == CFX_SLOT_PER_SWEEP);
    assert(cfx_override_get(cfx_overrides, CFX_TYPE_ECHO) == SC_PFX_AUTO_TUNE && cfx_override_get(cfx_overrides, CFX_TYPE_WASH) == SC_PFX_GATE_COMP &&
           cfx_override_get(cfx_overrides, CFX_TYPE_FILTER) == SC_PFX_FLANGER && cfx_override_get(cfx_overrides, CFX_TYPE_NOISE) == SC_PFX_OFF &&
           cfx_override_get(cfx_overrides, CFX_TYPE_REVERB) == SC_PFX_SWEEP);
    /* Switching engines clears stale prepare-failure state so a later worker retry can recover. */
    cfx_engine_new = 0;
    cfxn_failed_any = 1;
    cfxn[0].fail = cfxn_fail_word(CFX_FILTER, 48000u);
    cfx_classic_armed = 1;
    write_conf(conf, "color_fx_engine=new\npioneer_fx=filter\n");
    lim_poll_once();
    assert(cfx_engine_new == 1 && cfxn_failed_any == 0 && cfxn[0].fail == 0 && !cfx_classic_armed);

    /* Adding or removing the legacy key must not tear down an active effect. */
    world_reset();
    claim(0);
    write_conf(conf, "pioneer_fx=reverb\ncolor_fx_engine=new\nled_brightness=90\n");
    lim_poll_once();
    assert(cfx_engine_new == 1 && bstate(0, 0) == SC_PFX_READY && cfxn[0].bank[0].effect == CFX_REVERB);
    knob(0, 0.9f);
    assert(until_live(0, 200, NULL) >= 0);
    int bank = live(0);
    write_conf(conf, "pioneer_fx=reverb\nled_brightness=91\n");
    lim_poll_once();
    assert(cfx_engine_new && cfx_style == SC_PFX_REVERB && cfx_any_style());
    write_conf(conf, "color_fx_engine=classic\npioneer_fx=reverb\nled_brightness=92\n");
    lim_poll_once();
    run(0, 20, NULL);
    assert(cfx_engine_new && bank == live(0) && cfxn[0].bank[bank-1].effect == CFX_REVERB);
    /* Players have no channel knob. */
    write_conf(board, "JP07\n");
    write_conf(conf, "pioneer_fx=reverb\ncolor_fx_engine=new\nled_brightness=92\n");
    lim_poll_once();
    assert(cfx_engine_new == 0 && cfx_style == 0 && cfx_overrides == 0);
    write_conf(board, "JC11\n");
    unlink(board); unlink(conf); rmdir(dir);
    product_code_path = saved_board;
    four_deck_settings = saved_conf;
    PR("settings.conf: %zu cases, per-button new styles, players classic\n", sizeof cases / sizeof *cases);
}
#endif /* !BASE_API */

int main(void) {
    setvbuf(stdout, NULL, _IOLBF, 0);
    cfx_value_original = (void *)stock_value;
    cfx_process_original = (void *)stock_process;
#ifndef BASE_API
    const char *only = getenv("CFXN_ONLY");
    if (only) {
        cfx_bound_enabled = 1;
        static const struct { const char *name; void (*fn)(void); } one[] = {
            {"pending_and_retain", test_pending_and_retain}, {"unprepared_knob_is_dry", test_unprepared_knob_is_dry},
            {"held_stock_not_cut", test_held_stock_not_cut}, {"stalled_worker_returns_stock", test_stalled_worker_returns_stock},
            {"classic_defer_stays_dry", test_classic_defer_stays_dry}, {"way_back_in_one_jump", test_way_back_in_one_jump},
#ifndef CFXN_NO_POLL_TIMEOUT
            {"poll_cadence", test_poll_cadence},
#endif
        };
        for (unsigned i = 0; i < sizeof one / sizeof *one; ++i)
            if (!strcmp(only, one[i].name)) { one[i].fn(); printf("test_color_fx_new %s PASS\n", only); return 0; }
        fprintf(stderr, "unknown CFXN_ONLY=%s\n", only);
        return 2;
    }
#endif
    test_classic_unchanged();
#ifndef BASE_API
    cfx_bound_enabled = 1;
    test_sizes_and_map();
    test_centre_is_stock();
    test_every_style();
    test_way_back_in_one_jump();
    test_style_changes();
    test_crossfade_length();
    test_hold_is_not_handed_back();
    test_pending_and_retain();
    test_unprepared_knob_is_dry();
    test_held_stock_not_cut();
    test_stalled_worker_returns_stock();
    test_classic_defer_stays_dry();
#ifndef CFXN_NO_POLL_TIMEOUT
    test_poll_cadence();
#endif
    test_start_wake_budget();
    test_prepare_costs();
    test_rate_changes();
    test_handback_latency();
    test_bright_handovers();
    test_fail_flags();
    test_fallbacks();
    test_four_channels();
    test_engine_switch();
    test_hostile_input();
    test_no_swell();
    test_settings();
#endif
    unlink(ready_file);
    printf("test_color_fx_new PASS (worst callback bulk copy %zu bytes)\n", cfx_audio_copy_worst);
    return 0;
}
