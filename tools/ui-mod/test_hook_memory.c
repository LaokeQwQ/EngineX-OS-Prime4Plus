/* What the hook takes from the deck, and when. Engine locks every mapping, so memory that is only reserved is gone: a player
 * without a mixer must never pay for the mixer's effects, a console pays when an effect is first used, and an effect that finds
 * no memory stays off, says so once and leaves the sound to stock. Threads have a stack that fits them, not glibc's 8 MB.
 * (The size of the static tables themselves is checked where the hook is built: build.sh, check_static_memory.py.) */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
#include <stdlib.h>
#define UI_ROOT "/tmp/enginex-test-hook-memory"
int hook_test_engine = 1;
static size_t taken;    /* bytes asked for since the last look */
static unsigned blocks; /* and in how many pieces */
static int refuse;      /* 1: there is no memory */
static void *test_calloc(size_t bytes) {
    taken += bytes;
    ++blocks;
    return refuse ? NULL : calloc(1, bytes);
}
#define SC_MEM_CALLOC(bytes) test_calloc(bytes)
#include "engine_ui_hook.c"
#include <assert.h>

enum { FRAMES = 225 };
#define BOARD UI_ROOT "/product-code"
#define CONF UI_ROOT "/settings.conf"
static size_t asked(void) { size_t n = taken; taken = 0; blocks = 0; return n; }

static void write_file(const char *path, const char *text) {
    char tmp[PATH_MAX];
    snprintf(tmp, sizeof tmp, "%s.t", path);
    FILE *f = fopen(tmp, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f) && !rename(tmp, path));
}
static void settings(const char *text) {
    write_file(CONF, text);
    lim_poll_once();
}

/* ---- the mixer: four channels, stock plays a quarter of its input ---- */
#if defined(__aarch64__)
struct control { char a[0x40]; const char *name; size_t len; char b[0x10]; void *node, *spare; };
_Static_assert(offsetof(struct control, node) == 0x60 && offsetof(struct control, spare) == 0x68, "SweepFxControl");
#else
struct control { char a[0x20]; const char *name; uint32_t len; char b[0x10]; void *node, *spare; };
_Static_assert(offsetof(struct control, node) == 0x38 && offsetof(struct control, spare) == 0x3c, "SweepFxControl");
#endif
static struct control ctl[4];
static char nodes[8];
static void stock_value(void *control, float v) { (void)control; (void)v; }
static void stock_process(void *node, int ins, float **in, int outs, float **out, int frames, void *a, void *b) {
    (void)node; (void)ins; (void)outs; (void)a; (void)b;
    for (int c = 0; c < 2; ++c) for (int i = 0; i < frames; ++i) out[c][i] = 0.25f * in[c][i];
}
static void knob(int k, float v) { hook_cfx_value(&ctl[k], v); }
/* One block on channel k's main node: 1 = stock's own output, sample by sample. */
static int is_stock(int k) {
    float l[FRAMES], r[FRAMES], ol[FRAMES], or_[FRAMES], *in[2] = {l, r}, *out[2] = {ol, or_};
    for (int i = 0; i < FRAMES; ++i) { l[i] = 0.3f * (float)(i % 50) / 50.0f; r[i] = -l[i]; }
    hook_cfx_process(ctl[k].node, 2, in, 2, out, FRAMES, NULL, NULL);
    for (int i = 0; i < FRAMES; ++i) if (ol[i] != 0.25f * l[i] || or_[i] != 0.25f * r[i]) return 0;
    return 1;
}

/* What stderr got while fn ran. */
static char *logged(void (*fn)(void)) {
    static char out[4096];
    fflush(stderr);
    int saved = dup(2);
    FILE *t = tmpfile();
    assert(saved >= 0 && t && dup2(fileno(t), 2) == 2);
    fn();
    fflush(stderr);
    assert(dup2(saved, 2) == 2 && !close(saved));
    rewind(t);
    out[fread(out, 1, sizeof out - 1, t)] = 0;
    fclose(t);
    return out;
}
static unsigned count(const char *text, const char *what) {
    unsigned n = 0;
    for (const char *p = text; (p = strstr(p, what)); p += strlen(what)) ++n;
    return n;
}

/* ---- threads ---- */
static size_t stack_size, guard_size;
static int policy = -1;
static int probe_done;
static void *stack_probe(void *arg) {
    (void)arg;
    pthread_attr_t a;
    void *at;
    struct sched_param p;
    assert(!pthread_getattr_np(pthread_self(), &a) && !pthread_attr_getstack(&a, &at, &stack_size) && !pthread_attr_getguardsize(&a, &guard_size));
    pthread_attr_destroy(&a);
    assert(!pthread_getschedparam(pthread_self(), &policy, &p));
    /* the deepest path of our own threads is 62 KB on its own (gcc -fcallgraph-info); twice that must fit under it */
    volatile char deep[128 * 1024];
    for (size_t i = 0; i < sizeof deep; i += 512) deep[i] = 1;
    __atomic_store_n(&probe_done, 1 + deep[0] - 1, __ATOMIC_RELEASE);
    return NULL;
}
static void test_thread_stacks(void) {
    start_thread(stack_probe);
    for (int i = 0; i < 2000 && !__atomic_load_n(&probe_done, __ATOMIC_ACQUIRE); ++i) usleep(1000);
    assert(__atomic_load_n(&probe_done, __ATOMIC_ACQUIRE));
    printf("a thread of the hook: stack %zu KB, guard %zu KB, policy %d\n", stack_size / 1024, guard_size / 1024, policy);
    assert(stack_size >= 192 * 1024 && stack_size <= 512 * 1024);
    assert(guard_size >= 4096 && policy == SCHED_OTHER);
}

/* ---- a player: everything is switched on, nothing is taken ---- */
static void test_player_takes_nothing(void) {
    static const char *const players[] = {"JP07\n", "JP08\n", "JP13\n", "JP14\n"};
    for (unsigned i = 0; i < sizeof players / sizeof *players; ++i) {
        write_file(BOARD, players[i]);
        assert(player_board());
        for (int k = 0; k < 4; ++k) knob(k, 0.8f); /* it has no such knobs; if it had, still nothing */
        settings("pioneer_fx=space\n");
        settings("pioneer_fx=spiral\nfx_time_mode=ms\nfx_time_ms=500\n");
        settings("color_fx_slot=per_sweep\npioneer_fx_filter=dub_echo\npioneer_fx_echo=pitch_echo\ndvs_deck1=auto\ndvs_deck2=auto\n");
        for (int n = 0; n < 5; ++n) { cfx_poll(); lim_poll_once(); assert(is_stock(0)); }
        settings("");
    }
    assert(!blocks && !asked());
    memset(cfx_channels, 0, sizeof cfx_channels);
}

/* ---- Color FX on a console ---- */
static void refused_style(void) {
    /* two wakes of the worker (16 ms): the new engine finds nothing, then its classic twin; the track passes dry meanwhile */
    cfx_poll();
    cfx_poll();
    for (int n = 0; n < 50; ++n) { cfx_poll(); assert(is_stock(1)); }
}
static void test_color_fx(void) {
    write_file(BOARD, "JC11\n");
    knob(0, 0.5f);
    settings("");
    settings("pioneer_fx=off\n");
    assert(!asked()); /* a console without a style pays nothing either */
    settings("pioneer_fx=space\n");
    assert(blocks == 1 && asked() == sizeof(struct cfxn_memory)); /* the one channel whose knob is known */
    for (int n = 0; n < 20; ++n) cfx_poll();
    assert(!asked());
    knob(0, 0.9f);
    int plays = 0;
    for (int n = 0; n < 200; ++n) { cfx_poll(); plays += !is_stock(0); }
    assert(plays > 100 && !asked()); /* and it really plays */

    /* the second channel finds no memory: its knob is stock's, the log says so once, and the worker does not run hot */
    refuse = 1;
    knob(1, 0.9f);
    const char *log = logged(refused_style);
    assert(count(log, "no memory for") == 2 && strstr(log, "a Color FX style") && strstr(log, "a PX or Color FX effect")); /* the new engine, then its classic twin */
    assert(!cfxn[1].mem && !cfx_channels[1].dsp.bank && cfx_classic_off && !cfx_any_dirty());
    asked();
    for (int n = 0; n < 50; ++n) cfx_poll();
    assert(!asked()); /* no attempt per wake */
    refuse = 0;
    for (int n = 0; n < 50; ++n) cfx_poll();
    assert(!asked() && is_stock(1));
    settings("pioneer_fx=space\n\n"); /* the DJ picks it again */
    for (int n = 0; n < 5; ++n) cfx_poll();
    assert(asked() == sizeof(struct cfxn_memory) && cfxn[1].mem && !cfx_classic_off);
    plays = 0;
    for (int n = 0; n < 200; ++n) { cfx_poll(); plays += !is_stock(1); }
    assert(plays > 100);

    /* a style only the classic engine has */
    settings("pioneer_fx=spiral\n");
    assert(asked() == CFX_CHANNELS * 2 * sizeof(struct sc_pioneer_fx));
    for (int n = 0; n < 20; ++n) cfx_poll();
    settings("pioneer_fx=off\n");
    settings("pioneer_fx=spiral\n");
    assert(!asked()); /* what was taken stays */
    settings("pioneer_fx=off\n");
}

/* ---- the PX list of the Beat FX units (32-bit consoles) ---- */
#if !defined(__aarch64__)
static unsigned long long serial = 77;
static int px_request(unsigned unit, unsigned mode) { /* 1: answered */
    struct timespec now;
    clock_gettime(CLOCK_REALTIME, &now);
    char line[200], ack[200] = "";
    ++serial;
    snprintf(line, sizeof line, "%u %u %llu %u %u %llu", unit, mode, serial, 0x35800000u | (unsigned)(serial << 3) | (unit - 1), 0x36000000u | (unsigned)(serial << 3) | (unit - 1),
             (unsigned long long)now.tv_sec * 1000 + now.tv_nsec / 1000000 + 900);
    unlink(UI_ROOT "/fx-selector.ack");
    write_file(UI_ROOT "/fx-selector.request", line);
    fx_selector_poll();
    FILE *f = fopen(UI_ROOT "/fx-selector.ack", "r");
    if (!f) return 0;
    assert(fgets(ack, sizeof ack, f) && !fclose(f));
    return !strncmp(ack, line, strlen(line));
}
static void refused_unit(void) { for (int n = 0; n < 3; ++n) assert(!px_request(3, SC_PFX_SPACE)); }
static void test_px_units(void) {
    fx_selector_supported = 1;
    asked();
    for (int n = 0; n < 5; ++n) fx_selector_poll();
    assert(!asked() && !px_any_active());
    const size_t unit = 2 * sizeof(struct sc_pioneer_fx) + 2u * SC_MS_RING * sizeof(float); /* the banks, and the ring for the beats */
    assert(px_request(2, SC_PFX_DUB_ECHO) && blocks == 2 && asked() == unit);
    assert(px_request(2, SC_PFX_SPIRAL) && !asked()); /* once per unit */
    assert(px_request(2, 0));
    refuse = 1;
    assert(count(logged(refused_unit), "no memory for") == 0); /* already said for Color FX, once is enough */
    assert(!(sc_pfx_routes[2].route & 7) && !px_unit_ever_armed[2] && !sc_pfx_routes[2].dsp.bank);
    refuse = 0;
    asked();
    assert(px_request(3, SC_PFX_SPACE) && asked() == unit && (sc_pfx_routes[2].route & 7) == SC_PFX_SPACE);
    settings("fx_time_mode=ms\nfx_time_ms=500\n"); /* nothing more, and nothing for the units that were not used */
    assert(!asked() && sc_pfx_routes[1].dsp.ms.ready == 2 && !sc_pfx_routes[0].dsp.ms.l);
    settings("");
    fx_selector_supported = 0;
}
#endif

/* ---- the other tables that wait for their first use ---- */
static void test_dvs_ring(void) {
    asked();
    memset(dvs_requested_modes, 0, sizeof dvs_requested_modes);
    dvs_refresh_deck_bindings("JC11", 4u);
    assert(!asked() && !dvs_ring.slots);
    dvs_requested_modes[1] = 1;
    refuse = 1;
    dvs_refresh_deck_bindings("JC11", 4u);
    assert(!dvs_ring.active_mask && !dvs_deck_modes[1] && strstr(dvs_deck_refusal[1], "no-memory")); /* off, stock's input */
    refuse = 0;
    asked();
    dvs_refresh_deck_bindings("JC11", 4u);
    assert(dvs_ring.active_mask == 2u && dvs_deck_modes[1] == 1 && !dvs_deck_refusal[1][0]);
    assert(asked() == DVS_RT_SLOTS * sizeof(struct dvs_rt_slot));
    dvs_requested_modes[1] = 0;
    dvs_refresh_deck_bindings("JC11", 4u);
    assert(!dvs_ring.active_mask && !asked());
}
static void test_nothing_at_start(void) {
    assert(!live_tap.l && !sc_rbb_cache && !dvs_ring.slots);
    for (unsigned d = 0; d < LS_INDEX_DECKS; ++d) assert(!ls_hook_decks[d].rt.scratch && !ls_hook_decks[d].mono_scratch);
    for (unsigned c = 0; c < CFX_CHANNELS; ++c) assert(!cfxn[c].mem && !cfx_channels[c].dsp.bank);
    refuse = 1;
    assert(!sc_tap_memory(&live_tap) && !live_tap.l && !ls_deck_memory(&ls_hook_decks[0]) && !ls_hook_decks[0].rt.scratch);
    refuse = 0;
    asked();
}

int main(void) {
    setvbuf(stdout, NULL, _IONBF, 0);
    mkdir(UI_ROOT, 0755);
    unlink(UI_ROOT "/fx-selector.request");
    static const char *const names[4] = {"Filter", "Filter", "Echo", "Noise"};
    for (int k = 0; k < 4; ++k) { ctl[k].name = names[k]; ctl[k].len = (unsigned)strlen(names[k]); ctl[k].node = &nodes[2 * k]; }
    product_code_path = BOARD;
    four_deck_settings = CONF;
    cfx_ready_path = UI_ROOT "/colorfx.ready";
    alsa_xrun_path = UI_ROOT "/xruns";
    cfx_value_original = (void *)stock_value;
    cfx_process_original = (void *)stock_process;
    cfx_installed = 1;
    test_nothing_at_start();
    test_thread_stacks();
    test_player_takes_nothing();
    test_color_fx();
#if !defined(__aarch64__)
    test_px_units();
#endif
    test_dvs_ring();
    puts("test_hook_memory PASS");
    return 0;
}
