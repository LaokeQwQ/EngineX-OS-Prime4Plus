/* Two threads on the new Color FX engine's bank handover: the worker side (cfx_new_service, which creates and prepares banks)
 * and the audio side (hook_cfx_process, which takes a READY bank, plays it and gives it back), with the style, the render rate,
 * the knob and the spare (post-fader) node changing between and, through the test hooks, inside the audio side's find/take
 * window and just before its find. The audio thread's own processors are the real ones (every style), the stock effect is a copy.
 *
 * What it checks: (1) the sanitizers see no data race on the bank memory (the state word's release/acquire pairs are the only
 * thing that orders the worker's prepare against the audio thread's reads, and the audio thread's last read against the
 * worker's next prepare); (2) a bank the audio thread takes is the effect and rate it asked for, even when the worker prepares
 * the bank again between find and take (the hook does that on purpose, about one take in three); (3) a LIVE bank is never
 * touched by the worker (its effect and rate stay as taken); (4) every output sample is finite and bounded; (5) once the knob
 * is back at centre and the worker has stopped, every channel is handed back to stock and no bank is left half prepared.
 *
 * The test itself takes no ordering from the worker: every load of a bank's state, effect or rate on the audio side and the tick counter
 * the hooks wait on are relaxed, so the only thing that orders the worker's prepare before the audio thread's use of a bank (and the audio
 * thread's last use before the next prepare) is the engine's own release/acquire pairs on the state word, and the sanitizer sees a missing one.
 *
 * Build and run (the TSan build is the one that proves the memory orders; run it on the native host, TSan has no armhf here):
 *   TSan:   gcc -std=gnu11 -O1 -g -fsanitize=thread -Wall -Wextra -Werror tools/ui-mod/test_color_fx_threads.c -ldl -lpthread -lm -o /tmp/test_color_fx_threads_tsan && TSAN_OPTIONS=halt_on_error=1 /tmp/test_color_fx_threads_tsan
 *   native: gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_color_fx_threads.c -ldl -lpthread -lm -o /tmp/test_color_fx_threads && /tmp/test_color_fx_threads
 *   armhf:  arm-linux-gnueabihf-gcc -std=gnu11 -O2 -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard -Wall -Wextra -Werror tools/ui-mod/test_color_fx_threads.c -ldl -lpthread -lm -o /tmp/test_color_fx_threads_arm && /tmp/test_color_fx_threads_arm
 *   ASan:   gcc -std=gnu11 -O1 -g -fsanitize=address,undefined -Wall -Wextra -Werror tools/ui-mod/test_color_fx_threads.c -ldl -lpthread -lm -o /tmp/test_color_fx_threads_asan && ASAN_OPTIONS=detect_leaks=0 /tmp/test_color_fx_threads_asan
 * Arguments: [blocks [seed]] (default 2400 blocks of 225 frames, seed 1). A sanitizer or an assert failure is a non-zero exit. */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
#include <stddef.h>
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>
#include <pthread.h>
#include <sched.h>
#include <signal.h>
#include <stdlib.h>
#include <unistd.h>

enum { N = 225, NCH = 2 };
static void stock_value(void *control, float v) { (void)control; (void)v; }
static void stock_process(void *node, int ins, float **in, int outs, float **out, int frames, void *a, void *b) {
    (void)node; (void)a; (void)b;
    for (int ch = 0; ch < outs; ++ch)
        for (int i = 0; i < frames; ++i) out[ch][i] = ch < ins ? in[ch][i] : 0.0f;
}
#if defined(__aarch64__)
struct control { char head0[0x40]; const char *type_ptr; size_t type_len; char head1[0x10]; void *node, *spare; };
#else
struct control { char head0[0x20]; const char *type_ptr; uint32_t type_len; char head1[0x10]; void *node, *spare; };
#endif
static struct control ctl[NCH];
static char nodes[2 * NCH];

static const int STYLES[] = {SC_PFX_FILTER, SC_PFX_CRUSH, SC_PFX_ECHO, SC_PFX_DUB_ECHO, SC_PFX_NOISE, SC_PFX_PITCH, SC_PFX_REVERB,
                             SC_PFX_SPACE, SC_PFX_SWEEP, SC_PFX_FLANGER, SC_PFX_GATE_COMP, SC_PFX_AUTO_TUNE, SC_PFX_LOW_CUT_ECHO, SC_PFX_MOBIUS_SAW, 0};
static const unsigned RATES[] = {0, 44100, 48000, 96000, 22050, 0, 48000};
static const float KNOBS[] = {0.5f, 0.2f, 0.85f, 0.0f, 1.0f, 0.497f, 0.7f, 0.5f, 0.5f, 0.35f};
#define NSTYLES ((int)(sizeof STYLES / sizeof STYLES[0]))
#define NRATES ((int)(sizeof RATES / sizeof RATES[0]))
#define NKNOBS ((int)(sizeof KNOBS / sizeof KNOBS[0]))

static unsigned lcg = 1;
static unsigned rnd(void) { lcg = lcg * 1664525u + 1013904223u; return lcg >> 8; }
/* The worker is told a style (worker_style) before the audio side reads it (cfx_style), as lim_poll_step publishes it: the worker
 * prepares first, the audio side learns of it at a block boundary. */
static int worker_style = SC_PFX_FILTER;
static void set_style(int s) { __atomic_store_n(&worker_style, s, __ATOMIC_RELEASE); __atomic_store_n(&cfx_style, s, __ATOMIC_RELEASE); }
static void set_rate(unsigned r) { __atomic_store_n(&cfx_render_rate, r, __ATOMIC_RELEASE); }
static void knob(int k, float v, int with_spare) { ctl[k].spare = with_spare ? &nodes[2 * k + 1] : NULL; hook_cfx_value(&ctl[k], v); }

static volatile int stop_worker;
static unsigned worker_ticks;
static void *worker(void *arg) {
    (void)arg;
    while (!__atomic_load_n(&stop_worker, __ATOMIC_ACQUIRE)) {
        cfx_new_service(1, __atomic_load_n(&worker_style, __ATOMIC_ACQUIRE), CFX_SLOT_ALL, 0u);
        __atomic_add_fetch(&worker_ticks, 1u, __ATOMIC_RELAXED); /* relaxed on purpose: the audio thread must get no ordering from the test itself */
        sched_yield();
    }
    return NULL;
}

/* Runs on the audio thread inside cfxn_take (between the find and the compare-exchange): tells the worker a new style and lets it
 * notice, which prepares the READY bank nobody wants any more into the new style, exactly the interleaving of the race. */
static unsigned hook_calls, hook_changed, window_switches;
static int window_on = 1;
static void window_hook(struct cfxn_chan *n, int b) {
    if (!window_on || ++hook_calls % 3u) return;
    const unsigned w0 = __atomic_load_n(&n->bank[b].state, __ATOMIC_RELAXED);
    int s = STYLES[rnd() % (unsigned)NSTYLES];
    if (s == __atomic_load_n(&worker_style, __ATOMIC_ACQUIRE)) s = STYLES[(rnd() + 1u) % (unsigned)(NSTYLES - 1)];
    __atomic_store_n(&worker_style, s, __ATOMIC_RELEASE);
    ++window_switches;
    const unsigned t0 = __atomic_load_n(&worker_ticks, __ATOMIC_RELAXED);
    for (unsigned spin = 0; spin < 200000u && __atomic_load_n(&worker_ticks, __ATOMIC_RELAXED) < t0 + 2u; ++spin)
        if (spin > 1000u) sched_yield();
    if (__atomic_load_n(&n->bank[b].state, __ATOMIC_RELAXED) != w0) ++hook_changed; /* the worker did act inside the window */
}

/* Runs on the audio thread at the top of cfxn_find_ready, after the block has already read the failure flag: when no READY bank of
 * what the block wants exists yet, waits for the worker to publish it. The publication then happens after the audio thread's last
 * acquire of anything else the worker wrote, so only the state word's own release/acquire orders the prepared bank for the audio
 * thread (a ThreadSanitizer run sees the missing edge when that release or acquire is weakened). */
static unsigned find_waits, find_published;
static void find_hook(const struct cfxn_chan *n, int effect, unsigned rate) {
    for (unsigned b = 0; b < 2; ++b)
        if (CFXN_STATE(__atomic_load_n(&n->bank[b].state, __ATOMIC_RELAXED)) == SC_PFX_READY &&
            __atomic_load_n(&n->bank[b].effect, __ATOMIC_RELAXED) == effect && __atomic_load_n(&n->bank[b].rate, __ATOMIC_RELAXED) == rate) return;
    if (!window_on || effect < 0) return;
    ++find_waits;
    const unsigned t0 = __atomic_load_n(&worker_ticks, __ATOMIC_RELAXED);
    for (unsigned spin = 0; spin < 200000u && __atomic_load_n(&worker_ticks, __ATOMIC_RELAXED) < t0 + 3u; ++spin)
        if (spin > 200u) sched_yield();
    for (unsigned b = 0; b < 2; ++b)
        if (CFXN_STATE(__atomic_load_n(&n->bank[b].state, __ATOMIC_RELAXED)) == SC_PFX_READY &&
            __atomic_load_n(&n->bank[b].effect, __ATOMIC_RELAXED) == effect) { ++find_published; break; }
}

static float in_l[N], in_r[N], mid_l[N], mid_r[N], out_l[N], out_r[N];
static double ph1, ph2;
static void gen(void) {
    for (int i = 0; i < N; ++i) {
        ph1 += 2.0 * M_PI * 110.0 / 48000.0; ph2 += 2.0 * M_PI * 1330.0 / 48000.0;
        float s = 0.4f * (float)sin(ph1) + 0.25f * (float)sin(ph2) + 0.01f * ((float)(rnd() % 2001) - 1000.0f) / 1000.0f;
        in_l[i] = s; in_r[i] = 0.9f * s;
    }
}
static void cycle(int k) {
    float *in[2] = {in_l, in_r}, *mid[2] = {mid_l, mid_r}, *out[2] = {out_l, out_r};
    hook_cfx_process(ctl[k].node, 2, in, 2, mid, N, NULL, NULL);
    if (ctl[k].spare) hook_cfx_process(ctl[k].spare, 2, mid, 2, out, N, NULL, NULL);
    else { memcpy(out_l, mid_l, sizeof out_l); memcpy(out_r, mid_r, sizeof out_r); }
    for (int i = 0; i < N; ++i) {
        assert(isfinite(out_l[i]) && isfinite(out_r[i]));
        assert(fabsf(out_l[i]) <= 4.0f && fabsf(out_r[i]) <= 4.0f);
    }
}

struct seen { int live_effect; unsigned live_rate, gen; };
static unsigned takes, rate_switches, style_switches;

/* A run that does not finish in CFXT_WATCHDOG_S seconds (default 150; the longest clean run takes about 10 s) fails: a ThreadSanitizer that
 * has hit a data race on the 8 MB bank memory can crash inside its own report and then hang on its internal lock, which must not count as a pass. */
static void watchdog(int sig) { (void)sig; static const char m[] = "test_color_fx_threads: WATCHDOG, the run did not finish\n"; (void)!write(2, m, sizeof m - 1); _exit(70); }

int main(int argc, char **argv) {
    { const char *w = getenv("CFXT_WATCHDOG_S"); signal(SIGALRM, watchdog); alarm(w ? (unsigned)atoi(w) : 150u); }
    const unsigned blocks = argc > 1 ? (unsigned)atoi(argv[1]) : 2400u;
    lcg = argc > 2 ? (unsigned)atoi(argv[2]) : 1u;
    cfx_value_original = (void *)stock_value;
    cfx_process_original = (void *)stock_process;
    for (int k = 0; k < NCH; ++k) {
        ctl[k].node = &nodes[2 * k]; ctl[k].spare = &nodes[2 * k + 1];
        ctl[k].type_ptr = "Filter"; ctl[k].type_len = 6;
    }
    cfx_installed = 1;
    set_style(SC_PFX_FILTER);
    __atomic_store_n(&cfx_slot, CFX_SLOT_ALL, __ATOMIC_RELEASE);
    __atomic_store_n(&cfx_overrides, 0u, __ATOMIC_RELEASE);
    __atomic_store_n(&cfx_engine_new, 1, __ATOMIC_RELEASE);
    for (int k = 0; k < NCH; ++k) knob(k, 0.5f, 1);
    cfxn_test_before_take = window_hook;
    cfxn_test_before_find = find_hook;

    pthread_t th;
    assert(pthread_create(&th, NULL, worker, NULL) == 0);
    struct seen seen[NCH];
    memset(seen, 0, sizeof seen);
    unsigned next_style = 8, next_rate = 40, next_knob[NCH] = {3, 11};
    for (unsigned b = 0; b < blocks; ++b) {
        if (__atomic_load_n(&worker_style, __ATOMIC_ACQUIRE) != __atomic_load_n(&cfx_style, __ATOMIC_ACQUIRE) && rnd() % 3u) __atomic_store_n(&cfx_style, __atomic_load_n(&worker_style, __ATOMIC_ACQUIRE), __ATOMIC_RELEASE); /* the audio side catches up */
        if (b == next_style) { set_style(STYLES[rnd() % (unsigned)NSTYLES]); ++style_switches; next_style = b + 4u + rnd() % 70u; }
        if (b == next_rate) { set_rate(RATES[rnd() % (unsigned)NRATES]); ++rate_switches; next_rate = b + 60u + rnd() % 200u; }
        for (int k = 0; k < NCH; ++k) {
            if (b == next_knob[k]) { knob(k, KNOBS[rnd() % (unsigned)NKNOBS], rnd() % 7u != 0u); next_knob[k] = b + 2u + rnd() % 40u; }
            /* what this block asks for, read before the block (the audio thread is the only writer, the test hook included) */
            const int want_style = cfx_engine_style(1, cfx_type_style(__atomic_load_n(&cfx_style, __ATOMIC_ACQUIRE), CFX_SLOT_ALL, 0u, CFX_TYPE_FILTER));
            const int want_effect = cfxn_effect_of(want_style);
            unsigned want_rate = cfxn_rate_want();
            struct cfxn_chan *n = &cfxn[k];
            const int live0 = n->live;
            gen();
            cycle(k);
            /* the style is read once at the top of the audio call; the hook may have moved it since, which only matters for the NEXT block */
            /* a bank was taken in this cycle (a bank index change, or the same bank dropped and taken again: its generation is newer) */
            const unsigned gen_now = n->live ? CFXN_GEN(__atomic_load_n(&n->bank[n->live - 1].state, __ATOMIC_RELAXED)) : 0u;
            if (n->live && (n->live != live0 || gen_now != seen[k].gen)) { /* it is the one this block's style and rate asked for */
                ++takes;
                const int lb = n->live - 1;
                const int e = __atomic_load_n(&n->bank[lb].effect, __ATOMIC_RELAXED);
                const unsigned r = __atomic_load_n(&n->bank[lb].rate, __ATOMIC_RELAXED);
                if (!(e == want_effect && r == want_rate)) {
                    fprintf(stderr, "block %u ch %d: took bank %d effect %d rate %u, asked for effect %d rate %u\n", b, k, lb, e, r, want_effect, want_rate);
                    abort();
                }
                seen[k].live_effect = e; seen[k].live_rate = r; seen[k].gen = gen_now;
            }
            if (n->live) { /* a LIVE bank is the audio thread's alone: the worker never prepares it again */
                const int lb = n->live - 1;
                assert(CFXN_STATE(__atomic_load_n(&n->bank[lb].state, __ATOMIC_RELAXED)) == SC_PFX_LIVE);
                assert(__atomic_load_n(&n->bank[lb].effect, __ATOMIC_RELAXED) == seen[k].live_effect);
                assert(__atomic_load_n(&n->bank[lb].rate, __ATOMIC_RELAXED) == seen[k].live_rate);
            } else { seen[k].live_effect = -1; seen[k].live_rate = 0; seen[k].gen = 0; }
            if (n->xf) assert(CFXN_STATE(__atomic_load_n(&n->bank[n->xf - 1].state, __ATOMIC_RELAXED)) == SC_PFX_LIVE);
        }
    }
    /* back to centre on a plain style, no more switching: every channel must be handed back to stock */
    window_on = 0;
    set_style(SC_PFX_FILTER);
    set_rate(48000u);
    for (int k = 0; k < NCH; ++k) knob(k, 0.5f, 1);
    for (unsigned b = 0; b < 2400u; ++b)
        for (int k = 0; k < NCH; ++k) { gen(); cycle(k); }
    __atomic_store_n(&stop_worker, 1, __ATOMIC_RELEASE);
    pthread_join(th, NULL);
    for (int k = 0; k < NCH; ++k) {
        assert(!cfxn[k].live && !cfxn[k].xf);
        for (int b = 0; b < 2; ++b) {
            const unsigned st = CFXN_STATE(__atomic_load_n(&cfxn[k].bank[b].state, __ATOMIC_RELAXED));
            assert(st == SC_PFX_DIRTY || st == SC_PFX_READY);
        }
    }
    printf("takes %u, style switches %u rate switches %u; test-hook windows: %u calls, %u style changes inside the window, %u in which the worker acted; look-up waits %u, banks published inside them %u\n",
           takes, style_switches, rate_switches, hook_calls, window_switches, hook_changed, find_waits, find_published);
    assert(takes >= 20u);          /* the engine really handed banks over */
    assert(hook_changed >= 3u);
    assert(find_published >= 5u);  /* the worker really published a bank while the audio thread was inside its look-up */    /* the worker really prepared again between find and take */
    printf("test_color_fx_threads PASS\n");
    return 0;
}
