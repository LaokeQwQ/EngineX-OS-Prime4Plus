/* Color FX on each channel's filter knob (5.4.0 / 5.4.0-sclive4 / 5.4.0-az04 all-in-ones): the hook's
 * real setValue and ChannelSweepFx::process wrappers around a stand-in for stock.
 * armhf:   arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror tools/ui-mod/test_color_fx_hook.c -ldl -lpthread -lm -o /tmp/test_color_fx_hook && /tmp/test_color_fx_hook
 * aarch64: gcc -O2 -Wall -Wextra -Werror tools/ui-mod/test_color_fx_hook.c -ldl -lpthread -lm -o /tmp/test_color_fx_hook_a64 && /tmp/test_color_fx_hook_a64
 * The real Engine path (knob -> setValue -> node) is checked in the FX sandbox (test_colorfx_native.c). */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>
#include <sys/mman.h>
#include <sys/stat.h>

enum { FRAMES = 128 };
static unsigned stock_calls;
static float stored_knob;
static void stock_value(void *control, float v) { (void)control; stored_knob = v; }
/* Stand-in for stock: a fixed gain, which the style path never produces. */
static void stock_process(void *node, int ins, float **in, int outs, float **out, int frames, void *a, void *b) {
    (void)node; (void)a; (void)b;
    __atomic_add_fetch(&stock_calls, 1u, __ATOMIC_RELAXED);
    for (int ch = 0; ch < outs; ++ch)
        for (int i = 0; i < frames; ++i) out[ch][i] = (ch < ins ? in[ch][i] : 0.0f) * 0.25f;
}
#if UINTPTR_MAX == UINT64_MAX
struct control { char head0[0x40]; const char *type_ptr; size_t type_len; char head1[0x10]; void *node, *spare; };
#else
struct control { char head0[0x20]; const char *type_ptr; uint32_t type_len; char head1[0x10]; void *node, *spare; };
#endif
static struct control ctl[4];
static void set_ctrl_type(int k, const char *name) {
    ctl[k].type_ptr = name;
    ctl[k].type_len = name ? (uint32_t)strlen(name) : 0;
}
static char nodes[8];
static unsigned lcg = 1;
static float noise(void) { lcg = lcg * 1664525u + 1013904223u; return 0.25f * (float)((int)(lcg >> 8) % 65536 - 32768) / 65536.0f; }
static void knob(int k, float v) { hook_cfx_value(&ctl[k], v); assert(stored_knob == v); } /* stock always gets the real value */
static void prepare(void) { for (unsigned i = 0; i < CFX_CHANNELS; ++i) sc_pfx_instance_prepare(&cfx_channels[i].dsp); }

struct result { int stock; int changed; double off_dry; };
/* `blocks` of noise through a node. stock: every sample equals stock's and stock ran each block.
 * changed: the input or the sentinel-filled output was written. off_dry: rms distance from dry. */
static struct result run(void *node, unsigned blocks) {
    struct result r = {1, 0, 0};
    double sum = 0;
    for (unsigned b = 0; b < blocks; ++b) {
        float il[FRAMES], ir[FRAMES], ol[FRAMES], orr[FRAMES], kl[FRAMES], kr[FRAMES];
        float *in[2] = {il, ir}, *out[2] = {ol, orr};
        for (unsigned i = 0; i < FRAMES; ++i) { il[i] = kl[i] = noise(); ir[i] = kr[i] = noise(); ol[i] = orr[i] = 7.0f; }
        unsigned calls = __atomic_load_n(&stock_calls, __ATOMIC_RELAXED);
        hook_cfx_process(node, 2, in, 2, out, FRAMES, NULL, NULL);
        if (__atomic_load_n(&stock_calls, __ATOMIC_RELAXED) != calls + 1) r.stock = 0;
        for (unsigned i = 0; i < FRAMES; ++i) {
            float sl = kl[i] * 0.25f, sr = kr[i] * 0.25f;
            assert(isfinite(ol[i]) && isfinite(orr[i]));
            if (memcmp(&ol[i], &sl, 4) || memcmp(&orr[i], &sr, 4)) r.stock = 0;
            if (il[i] != kl[i] || ir[i] != kr[i] || ol[i] != 7.0f || orr[i] != 7.0f) r.changed = 1;
            sum += (double)(ol[i] - kl[i]) * (ol[i] - kl[i]) + (double)(orr[i] - kr[i]) * (orr[i] - kr[i]);
        }
    }
    r.off_dry = sqrt(sum / (blocks * FRAMES * 2.0));
    return r;
}
/* Back to stock: the style rings down over stock's output, then the bank is handed back. */
static void settles(int k) {
    struct result r = {0, 0, 0};
    for (unsigned b = 0; b < 60 && !(r.stock && !cfx_channels[k].dsp.current); ++b) {
        struct result rn = run(ctl[k].node, 1);
        struct result rs = ctl[k].spare ? run(ctl[k].spare, 1) : (struct result){1, 0, 0};
        r.stock = rn.stock && rs.stock;
    }
    assert(r.stock && !cfx_channels[k].dsp.current && !cfx_channels[k].dsp_post);
    assert(run(ctl[k].node, 20).stock && (!ctl[k].spare || run(ctl[k].spare, 20).stock));
}
static void copy_stock_process(void *node, int ins, float **in, int outs, float **out, int frames, void *a, void *b) {
    (void)node; (void)ins; (void)outs; (void)a; (void)b;
    for (int ch = 0; ch < 2; ++ch)
        if (out[ch] != in[ch]) memmove(out[ch], in[ch], (size_t)frames * sizeof(float));
}
/* Simulates 5.3.0 / 5.3.0-sclive4 stock ChannelSweepFx::process when the node name is not "None"
 * (e.g. "Filter"): primary passes dry in->out, while bypassed spare leaves out unwritten if out != in. */
static void noop_spare_stock_process(void *node, int ins, float **in, int outs, float **out, int frames, void *a, void *b) {
    (void)ins; (void)outs; (void)a; (void)b;
    for (int k = 0; k < 4; ++k)
        if (node == ctl[k].spare) return;
    for (int ch = 0; ch < 2; ++ch)
        if (out[ch] != in[ch]) memmove(out[ch], in[ch], (size_t)frames * sizeof(float));
}

/* install_cfx_scope on a fake Engine image (anonymous, sparse): the known prologues are written at the
 * known offsets, then the vtable slot is made to hold something else. The install must fail closed:
 * log one line, patch nothing, write no ready marker. A wrong prologue is a different branch (no slot line). */
static char *capture_stderr(int (*fn)(uintptr_t, size_t, const char *), uintptr_t base, const char *version, int *rc) {
    static char out[512];
    fflush(stderr);
    int saved = dup(2);
    FILE *t = tmpfile();
    assert(saved >= 0 && t);
    assert(dup2(fileno(t), 2) == 2);
    *rc = fn(base, 4096, version);
    fflush(stderr);
    assert(dup2(saved, 2) == 2);
    close(saved);
    rewind(t);
    size_t n = fread(out, 1, sizeof out - 1, t);
    out[n] = 0;
    fclose(t);
    return out;
}
static void test_install_scope_mismatch(void) {
#if defined(__aarch64__)
    static const struct { const char *version; uintptr_t value, slot, process; } sites[] = {
        {"5.4.0-az04", 0xf22fc0, 0x2e211c8, 0x10504e0},
    };
    static const uint32_t value_prefix[4] = {0xd503233f, 0xa9bd7bfd, 0x910003fd, 0xa90153f3};
    static const uint32_t process_prefix[4] = {0xd503233f, 0xa9bc7bfd, 0x910003fd, 0xa90153f3};
    enum { PFX_BYTES = 16 };
    const size_t len = 0x2f00000;
#else
    static const struct { const char *version; uintptr_t value, slot, process; } sites[] = {
        {"5.4.0", 0xe53d64, 0x2c8921c, 0xfa87e8},
        {"5.4.0-sclive4", 0xe632dc, 0x2d0a97c, 0xfb83a4},
    };
    static const uint32_t value_prefix[] = {0xe52d400c, 0xe98d4800};
    static const uint32_t process_prefix[] = {0xe16d42f4, 0xe1cd60f8};
    enum { PFX_BYTES = 8 };
    const size_t len = 0x2e00000;
#endif
    const char *saved_board = product_code_path;
    product_code_path = "/nonexistent-product-code"; /* an all-in-one: not a player */
    struct stat before;
    int had_marker = !stat(CFX_READY, &before);
    for (unsigned i = 0; i < sizeof sites / sizeof *sites; ++i) {
        char *img = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
        assert(img != MAP_FAILED);
        memcpy(img + sites[i].value, value_prefix, PFX_BYTES);
        memcpy(img + sites[i].process, process_prefix, PFX_BYTES);
        uintptr_t other = (uintptr_t)img + sites[i].value + 4; /* a slot that does not hold `value` */
        memcpy(img + sites[i].slot, &other, sizeof other);
        char value_bytes[PFX_BYTES], process_bytes[PFX_BYTES];
        memcpy(value_bytes, img + sites[i].value, PFX_BYTES);
        memcpy(process_bytes, img + sites[i].process, PFX_BYTES);
        int rc = -1;
        const char *log = capture_stderr(install_cfx_scope, (uintptr_t)img, sites[i].version, &rc);
        assert(rc == 0);
        assert(!strcmp(log, "engine-ui-hook: Color FX slot 4 mismatch, not installed\n"));
        assert(!memcmp(img + sites[i].value, value_bytes, PFX_BYTES) && !memcmp(img + sites[i].process, process_bytes, PFX_BYTES));
        uintptr_t held;
        memcpy(&held, img + sites[i].slot, sizeof held);
        assert(held == other);
        struct stat after;
        assert((stat(CFX_READY, &after) == 0) == (had_marker != 0)); /* no marker written by this call */
        if (had_marker) assert(before.st_mtime == after.st_mtime && before.st_ino == after.st_ino);

        /* The slot is right but the prologue is not: fail closed too, and say nothing about the slot. */
        memcpy(img + sites[i].slot, &(uintptr_t){(uintptr_t)img + sites[i].value}, sizeof(uintptr_t));
        memset(img + sites[i].value, 0, PFX_BYTES);
        log = capture_stderr(install_cfx_scope, (uintptr_t)img, sites[i].version, &rc);
        assert(rc == 0 && !strstr(log, "slot 4"));
        /* Matching prologue + matching 4-byte-aligned slot: patches slot cleanly with no UBSan misalignment. */
        memcpy(img + sites[i].value, value_prefix, PFX_BYTES);
        char ready_dir[] = "/tmp/cfx-scope-XXXXXX";
        assert(mkdtemp(ready_dir));
        char ready_tmp[PATH_MAX];
        snprintf(ready_tmp, sizeof ready_tmp, "%s/cfx.ready", ready_dir);
        const char *saved_ready = cfx_ready_path;
        void *saved_val_orig = cfx_value_original, *saved_proc_orig = cfx_process_original;
        cfx_ready_path = ready_tmp;
        log = capture_stderr(install_cfx_scope, (uintptr_t)img, sites[i].version, &rc);
        assert(rc == 1 && strstr(log, "Color FX channel knobs installed"));
        memcpy(&held, img + sites[i].slot, sizeof held);
        assert(held == (uintptr_t)hook_cfx_value);
        cfx_ready_path = saved_ready;
        cfx_value_original = saved_val_orig;
        cfx_process_original = saved_proc_orig;
        unlink(ready_tmp);
        rmdir(ready_dir);
        munmap(img, len);
    }
    int rc = -1;
    assert(!*capture_stderr(install_cfx_scope, 0, "unknown", &rc) && rc == 0); /* unknown build: silent */
    product_code_path = saved_board;
}

static int cfx_race_stop;
static void *cfx_race_worker(void *arg) {
    void *n = arg;
    float l[64], r[64];
    float *io[2] = {l, r};
    for (int iter = 0; iter < 800 && !__atomic_load_n(&cfx_race_stop, __ATOMIC_ACQUIRE); iter++) {
        for (int i = 0; i < 64; i++) l[i] = r[i] = 0.25f * sinf((float)(iter * 64 + i) * 0.05f);
        hook_cfx_process(n, 2, io, 2, io, 64, NULL, NULL);
        for (int i = 0; i < 64; i++) assert(isfinite(l[i]) && isfinite(r[i]));
    }
    return NULL;
}

/* Exercise both render calls before starting the settings worker. A render
 * colliding with another owner must pass the input through, even on the spare. */
static void test_cfx_concurrency(void) {
    float il[2] = {0.25f, -0.5f}, ir[2] = {0.75f, 0.5f}, ol[2], orr[2];
    float *in[2] = {il, ir}, *out[2] = {ol, orr};
    __atomic_store_n(&cfx_channels[0].busy, 1u, __ATOMIC_RELEASE);
    for (int spare = 0; spare < 2; ++spare) {
        ol[0] = ol[1] = orr[0] = orr[1] = 7;
        hook_cfx_process(spare ? ctl[0].spare : ctl[0].node, 2, in, 2, out, 2, NULL, NULL);
        assert(!memcmp(ol, il, sizeof il) && !memcmp(orr, ir, sizeof ir));
        assert(__atomic_load_n(&cfx_channels[0].busy, __ATOMIC_ACQUIRE) == 1u);
    }
    __atomic_store_n(&cfx_channels[0].busy, 0u, __ATOMIC_RELEASE);
    __atomic_store_n(&cfx_race_stop, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&cfx_slot, CFX_SLOT_ALL, __ATOMIC_RELEASE);
    set_ctrl_type(0, "Dub Echo");
    knob(0, 0.90f);
    sc_pfx_instance_prepare(&cfx_channels[0].dsp);
    pthread_t t_pre, t_post;
    assert(pthread_create(&t_pre, NULL, cfx_race_worker, ctl[0].node) == 0);
    assert(pthread_create(&t_post, NULL, cfx_race_worker, ctl[0].spare) == 0);
    for (int s = 0; s < 200; s++) {
        static const int seq[4] = {SC_PFX_DUB_ECHO, SC_PFX_FILTER, SC_PFX_SPACE, SC_PFX_SPIRAL};
        __atomic_store_n(&cfx_style, seq[s & 3], __ATOMIC_RELEASE);
        sc_pfx_instance_prepare(&cfx_channels[0].dsp);
        usleep(100);
    }
    __atomic_store_n(&cfx_race_stop, 1, __ATOMIC_RELEASE);
    assert(pthread_join(t_pre, NULL) == 0);
    assert(pthread_join(t_post, NULL) == 0);
    assert(__atomic_load_n(&cfx_channels[0].busy, __ATOMIC_ACQUIRE) == 0);
    __atomic_store_n(&cfx_style, 0, __ATOMIC_RELEASE);
    knob(0, 0.50f); settles(0); prepare();
}

/* Legacy PRIME 4+ CSV and the current Per Sweep FX settings must select
 * the same processors. The worker publishes one override word for the
 * whole matrix; exercise it through real pre/post-fader calls. */
static void test_cfx_matrix(const char *conf) {
    int parsed[4];
    assert(cfx_parse_slots("", parsed) == 0);
    assert(cfx_parse_slots("   # comment\n", parsed) == 0);
    assert(cfx_parse_slots("filter, dub_echo, SPACE, stock\n", parsed) == 1);
    assert(parsed[0] == SC_PFX_FILTER && parsed[1] == SC_PFX_DUB_ECHO &&
           parsed[2] == SC_PFX_SPACE && parsed[3] == SC_PFX_OFF);
    // Legacy "flanger" token stays rejected; "jet" and the 4 new Pioneer DJM/rekordbox FX parse cleanly.
    assert(cfx_parse_slots("flanger,spiral,pitch_echo,slip_roll", parsed) == 1);
    assert(parsed[0] == SC_PFX_OFF && parsed[1] == SC_PFX_SPIRAL &&
           parsed[2] == SC_PFX_PITCH_ECHO && parsed[3] == SC_PFX_SLIP_ROLL);
    assert(cfx_parse_slots("jet,crush,low_cut_echo,mobius_saw", parsed) == 1);
    assert(parsed[0] == SC_PFX_FLANGER && parsed[1] == SC_PFX_CRUSH &&
           parsed[2] == SC_PFX_LOW_CUT_ECHO && parsed[3] == SC_PFX_MOBIUS_SAW);
    assert(cfx_parse_slots("pitch,stock,jet,crush", parsed) == 1);
    assert(parsed[0] == SC_PFX_PITCH && parsed[1] == SC_PFX_OFF &&
           parsed[2] == SC_PFX_FLANGER && parsed[3] == SC_PFX_CRUSH);
    FILE *f = fopen(conf, "w");
    assert(f);
    fputs("pioneer_fx=off\ncfx_slots=filter,dub_echo,space,stock\n"
          "pioneer_fx_filter=jet\ncolor_fx_slot=echo\npioneer_fx_reverb=sweep\n", f);
    assert(!fclose(f));
    cfx_installed = 1;
    cfx_ever_armed = 0;
    set_ctrl_type(0, "Filter"); knob(0, 0.85f);
    lim_poll_once();
    assert(cfx_ever_armed && cfx_engine_new && cfx_slot == CFX_SLOT_PER_SWEEP);
    assert(cfx_override_get(cfx_overrides, CFX_TYPE_FILTER) == SC_PFX_FILTER);
    assert(cfx_override_get(cfx_overrides, CFX_TYPE_ECHO) == SC_PFX_DUB_ECHO);
    assert(cfx_override_get(cfx_overrides, CFX_TYPE_WASH) == SC_PFX_SPACE);
    assert(cfx_override_get(cfx_overrides, CFX_TYPE_NOISE) == SC_PFX_OFF);
    assert(cfx_override_get(cfx_overrides, CFX_TYPE_REVERB) == SC_PFX_SWEEP);
    assert(CFXN_STATE(cfxn[0].bank[0].state) == SC_PFX_READY && cfxn[0].bank[0].effect == CFX_FILTER);
    static const char *const seq[] = {"Filter", "Dub Echo", "Wash", "Noise", "None"};
    const int effects[] = {CFX_FILTER, CFX_DUB_ECHO, CFX_SPACE, -1, -1};
    cfx_process_original = (void *)copy_stock_process;
    float prev = 0.0f, max_peak = 0.0f, max_step = 0.0f;
    unsigned t = 0;
    for (unsigned seg = 0; seg < sizeof seq / sizeof *seq; ++seg) {
        set_ctrl_type(0, seq[seg]); knob(0, 0.85f);
        cfx_new_service(1, cfx_style, cfx_slot, cfx_overrides);
        for (unsigned b = 0; b < 60; ++b) {
            float il[FRAMES], ir[FRAMES], ml[FRAMES], mr[FRAMES], ol[FRAMES], orr[FRAMES];
            float *in[2] = {il, ir}, *mid[2] = {ml, mr}, *out[2] = {ol, orr};
            for (unsigned i = 0; i < FRAMES; ++i, ++t)
                il[i] = ir[i] = 0.5f * sinf((float)t * 0.04f);
            hook_cfx_process(ctl[0].node, 2, in, 2, mid, FRAMES, NULL, NULL);
            hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
            for (unsigned i = 0; i < FRAMES; ++i) {
                assert(isfinite(ol[i]) && isfinite(orr[i]));
                if (fabsf(ol[i]) > max_peak) max_peak = fabsf(ol[i]);
                if (fabsf(orr[i]) > max_peak) max_peak = fabsf(orr[i]);
                if (fabsf(ol[i] - prev) > max_step) max_step = fabsf(ol[i] - prev);
                prev = ol[i];
            }
        }
        if (effects[seg] < 0) assert(!cfxn[0].live);
        else {
            assert(cfxn[0].live && cfxn[0].bank[cfxn[0].live - 1].effect == effects[seg]);
            assert(cfxn[0].post == cfxn_is_post(effects[seg]));
        }
    }
    assert(max_peak <= 1.0f && max_step < 0.08f);
    cfx_process_original = (void *)stock_process;
    set_ctrl_type(1, "Noise"); knob(1, 0.90f);
    /* A configured button on channel 0 must not steal channel 1's stock path. */
    static const int extra[] = {SC_PFX_FLANGER, SC_PFX_CRUSH, SC_PFX_LOW_CUT_ECHO, SC_PFX_MOBIUS_SAW, SC_PFX_PITCH};
    for (unsigned i = 0; i < sizeof extra / sizeof *extra; ++i) {
        cfx_overrides = cfx_override_set(cfx_overrides, CFX_TYPE_FILTER, extra[i]);
        set_ctrl_type(0, "Filter"); knob(0, 0.85f);
        cfx_new_service(1, cfx_style, cfx_slot, cfx_overrides);
        for (unsigned block = 0; block < 80; ++block) {
            run(ctl[0].node, 1);
            run(ctl[0].spare, 1);
        }
        assert(cfxn[0].live && cfxn[0].bank[cfxn[0].live - 1].effect == cfxn_effect_of(extra[i]));
        assert(cfxn[0].post == (extra[i] == SC_PFX_LOW_CUT_ECHO));
        assert(run(ctl[1].node, 8).stock && run(ctl[1].spare, 8).stock && !cfxn[1].live);
        set_ctrl_type(0, "None"); knob(0, 0.50f); settles(0);
        assert(!cfxn[0].live);
    }
    set_ctrl_type(1, "None"); knob(1, 0.50f); settles(1);
    f = fopen(conf, "w");
    assert(f);
    fputs("pioneer_fx=dub_echo\ncolor_fx_slot=echo\n", f);
    assert(!fclose(f));
    lim_poll_once();
    assert(!cfx_overrides && cfx_slot == CFX_SLOT_ECHO && cfx_style == SC_PFX_DUB_ECHO);
    cfx_installed = 0;
}

int main(void) {
    test_install_scope_mismatch();
    cfx_value_original = (void *)stock_value;
    cfx_process_original = (void *)stock_process;
    for (int k = 0; k < 4; ++k) ctl[k].node = &nodes[2 * k], ctl[k].spare = &nodes[2 * k + 1];
    prepare();

    // First claim: hook_cfx_value claims a channel (CAS on node) and stores the knob after it. In that gap the
    // audio thread sees a claimed node whose knob was never stored: it must read centre (stock), not full wet.
    for (unsigned i = 0; i < CFX_CHANNELS; ++i) {
        unsigned bits = cfx_knobs[i];
        float v;
        memcpy(&v, &bits, sizeof v);
        assert(v == 0.5f && cfx_amount(v) == 0);
    }
    static char claimed_not_stored;
    cfx_style = SC_PFX_SPIRAL;
    __atomic_store_n(&cfx_channels[CFX_CHANNELS - 1].node, (void *)&claimed_not_stored, __ATOMIC_RELEASE);
    assert(run(&claimed_not_stored, 8).stock && !cfx_channels[CFX_CHANNELS - 1].dsp.current);
    __atomic_store_n(&cfx_channels[CFX_CHANNELS - 1].node, NULL, __ATOMIC_RELEASE);
    cfx_style = 0;

    assert(cfx_amount(0.5f) == 0 && cfx_amount(0.495f) == 0 && cfx_amount(0.505f) == 0 && cfx_amount(NAN) == 0);
    assert(cfx_amount(0.0f) == 1 && cfx_amount(1.0f) == 1 && cfx_amount(0.6f) > 0 && cfx_amount(0.4f) > 0);
    assert(fabsf(cfx_amount(0.25f) - cfx_amount(0.75f)) < 1e-6f); /* the same turn either way */

    // A channel whose knob never moved is stock, style or not, on both node and spare.
    cfx_style = SC_PFX_SPIRAL;
    assert(run(ctl[0].node, 4).stock && run(ctl[0].spare, 4).stock);

    // 1. Centre band with a style picked: stock, bit for bit, on both node and spare.
    static const float centre[] = {0.5f, 0.495f, 0.505f};
    for (unsigned i = 0; i < 3; ++i) {
        knob(0, centre[i]);
        assert(run(ctl[0].node, 8).stock && run(ctl[0].spare, 8).stock);
    }

    // 2. Either way off centre: stock is skipped and the style plays, more the further the knob goes.
    static const int styles[] = {SC_PFX_SPIRAL, SC_PFX_PITCH_ECHO, SC_PFX_SLIP_ROLL, SC_PFX_DUB_ECHO, SC_PFX_SPACE};
    for (unsigned s = 0; s < 5; ++s) {
        cfx_style = styles[s];
        int post = cfx_is_post(styles[s]);
        static const float sides[] = {0.05f, 0.95f};
        for (unsigned side = 0; side < 2; ++side) {
            knob(0, side ? 0.6f : 0.4f);
            void *active_node = post ? ctl[0].spare : ctl[0].node;
            void *idle_node = post ? ctl[0].node : ctl[0].spare;
            struct result small = run(active_node, 60);
            knob(0, sides[side]);
            struct result full = run(active_node, 60);
            assert(!small.stock && !full.stock && full.changed && full.off_dry > small.off_dry && full.off_dry > 1e-3);
            // The inactive node skips stock and always passes dry through when out != in (armhf and aarch64).
            unsigned calls = stock_calls;
            struct result other = run(idle_node, 4);
            assert(stock_calls == calls && other.changed && other.off_dry < 1e-6);
            // 3. Channels are independent: channel 2 at centre is stock while channel 1 plays.
            knob(1, 0.5f);
            assert(run(ctl[1].node, 8).stock && run(ctl[1].spare, 8).stock && !cfx_channels[1].dsp.current);
            knob(0, 0.5f);
            settles(0);
            prepare(); /* the poll worker clears the handed-back bank */
            printf("style %d %s: centre stock, off-dry %.4f -> %.4f\n", styles[s], side ? "right" : "left", small.off_dry, full.off_dry);
        }
    }

    // 4. Style Off is stock at every knob position, including a knob left turned while it plays.
    knob(0, 0.1f);
    assert(!run(cfx_is_post(cfx_style) ? ctl[0].spare : ctl[0].node, 30).stock);
    cfx_style = 0;
    settles(0);
    static const float anywhere[] = {0.0f, 0.3f, 0.5f, 0.7f, 1.0f};
    for (unsigned i = 0; i < 5; ++i) { knob(0, anywhere[i]); assert(run(ctl[0].node, 8).stock); assert(run(ctl[0].spare, 2).stock); }
    prepare();

    // 5. Not stereo: stock, untouched.
    cfx_style = SC_PFX_SPACE;
    knob(0, 0.9f);
    float l[FRAMES] = {0}, *mono[1] = {l};
    unsigned calls = stock_calls;
    float r[FRAMES] = {0}, *pair[2] = {l, r};
    hook_cfx_process(ctl[0].node, 1, mono, 2, pair, FRAMES, NULL, NULL);
    assert(stock_calls == calls + 1);

    // 5b. All 4 channels are independent, and sweeping knobs/styles introduces no clipping or hard jumps.
    for (unsigned s = 0; s < 5; ++s) {
        cfx_style = styles[s];
        for (int active = 0; active < 4; ++active) {
            for (int k = 0; k < 4; ++k) knob(k, k == active ? 0.90f : 0.50f);
            for (int k = 0; k < 4; ++k) {
                void *tn = cfx_is_post(styles[s]) ? ctl[k].spare : ctl[k].node;
                struct result rk = run(tn, 60);
                if (k == active) assert(!rk.stock && rk.changed && rk.off_dry > 1e-3);
                else assert(rk.stock && !cfx_channels[k].dsp.current);
            }
            knob(active, 0.50f);
            settles(active);
            prepare();
        }
    }
    // 5c. Post-fader tail decay on both armhf and aarch64: Dub Echo and Space keep ringing out on slot 12
    //     (spare) after the channel fader drops to zero, preserve dsp_time on knob return, and fall back to
    //     node when spare == NULL.
    static const int post_styles[2] = {SC_PFX_DUB_ECHO, SC_PFX_SPACE};
    for (unsigned p = 0; p < 2; ++p) {
        cfx_style = post_styles[p];
        knob(0, 0.05f);
        for (int k = 1; k < 4; ++k) knob(k, 0.50f);
        float il[FRAMES], ir[FRAMES], ml[FRAMES], mr[FRAMES], ol[FRAMES], orr[FRAMES];
        float *in[2] = {il, ir}, *mid[2] = {ml, mr}, *out[2] = {ol, orr};
        for (unsigned b = 0; b < 220; ++b) {
            for (unsigned i = 0; i < FRAMES; ++i) {
                float x = 0.5f * sinf((float)(b * FRAMES + i) * 0.05f);
                il[i] = x; ir[i] = -x; ml[i] = mr[i] = ol[i] = orr[i] = 7.0f;
            }
            hook_cfx_process(ctl[0].node, 2, in, 2, mid, FRAMES, NULL, NULL);
            assert(!memcmp(ml, il, sizeof ml) && !memcmp(mr, ir, sizeof mr)); /* pre-fader node passes dry through */
            hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
        }
        assert(cfx_channels[0].dsp_post == 1 && fabsf(cfx_channels[0].dsp_time - 0.05f) < 1e-5f);
        // Drop channel 0 fader to zero: spare receives silence and must emit a decaying tail.
        double tail_e = 0.0;
        for (unsigned b = 0; b < 200; ++b) {
            memset(ml, 0, sizeof ml); memset(mr, 0, sizeof mr);
            for (unsigned i = 0; i < FRAMES; ++i) { ol[i] = orr[i] = 7.0f; }
            hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
            for (unsigned i = 0; i < FRAMES; ++i) {
                assert(isfinite(ol[i]) && isfinite(orr[i]) && fabsf(ol[i]) <= 1.0f && fabsf(orr[i]) <= 1.0f);
                tail_e += (double)ol[i] * ol[i] + (double)orr[i] * orr[i];
            }
        }
        assert(sqrt(tail_e / (200.0 * FRAMES * 2.0)) > 1e-3);
        for (int k = 1; k < 4; ++k) assert(run(ctl[k].node, 4).stock && run(ctl[k].spare, 4).stock);
        // Return knob to center: ring-down preserves dsp_time (~0.05f) until settled.
        knob(0, 0.50f);
        assert(!run(ctl[0].spare, 1).stock && cfx_channels[0].dsp.current);
        assert(fabsf(cfx_channels[0].dsp_time - 0.05f) < 1e-5f);
        settles(0);
        prepare();
    }
    // Fallback when spare == NULL: post-fader styles transparently run on node.
    ctl[3].spare = NULL;
    cfx_style = SC_PFX_DUB_ECHO;
    knob(3, 0.90f);
    assert(!run(ctl[3].node, 40).stock && !cfx_channels[3].dsp_post);
    knob(3, 0.50f);
    settles(3);
    ctl[3].spare = &nodes[7];
    knob(3, 0.50f);
    prepare();

    // 5d. Mid-turn pre/post style switch (knob held at 0.85f) and CCW vs CW spectral tilt + dry presence.
    cfx_process_original = (void *)copy_stock_process;
    {
        static const int seq[] = {SC_PFX_SPIRAL, SC_PFX_DUB_ECHO, SC_PFX_PITCH_ECHO, SC_PFX_SPACE, SC_PFX_SPIRAL, 0};
        knob(0, 0.85f);
        float prev = 0.0f, max_peak = 0.0f, max_step = 0.0f;
        for (unsigned seg = 0; seg < sizeof seq / sizeof *seq; ++seg) {
            cfx_style = seq[seg];
            for (unsigned b = 0; b < 40; ++b) {
                float il[FRAMES], ir[FRAMES], ml[FRAMES], mr[FRAMES], ol[FRAMES], orr[FRAMES];
                float *in[2] = {il, ir}, *mid[2] = {ml, mr}, *out[2] = {ol, orr};
                for (unsigned i = 0; i < FRAMES; ++i) {
                    float x = 0.45f * sinf((float)((seg * 40 + b) * FRAMES + i) * 0.04f);
                    il[i] = x; ir[i] = -x; ml[i] = mr[i] = ol[i] = orr[i] = 7.0f;
                }
                hook_cfx_process(ctl[0].node, 2, in, 2, mid, FRAMES, NULL, NULL);
                hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
                for (unsigned i = 0; i < FRAMES; ++i) {
                    assert(isfinite(ol[i]) && isfinite(orr[i]));
                    if (fabsf(ol[i]) > max_peak) max_peak = fabsf(ol[i]);
                    if (fabsf(orr[i]) > max_peak) max_peak = fabsf(orr[i]);
                    if (seg > 0 || b > 0 || i > 0) {
                        float st = fabsf(ol[i] - prev);
                        if (st > max_step) max_step = st;
                    }
                    prev = ol[i];
                }
                prepare();
            }
        }
        assert(max_peak <= 1.0f && max_step < 0.08f && !cfx_channels[0].dsp.current && !cfx_channels[0].dsp_post);
        knob(0, 0.50f);
        prepare();
    }
    for (unsigned p = 0; p < 2; ++p) {
        cfx_style = post_styles[p];
        // Dry presence check on initial transient block (well before delay taps arrive).
        knob(0, 0.95f);
        {
            float il[FRAMES], ir[FRAMES], ml[FRAMES], mr[FRAMES], ol[FRAMES], orr[FRAMES];
            float *in[2] = {il, ir}, *mid[2] = {ml, mr}, *out[2] = {ol, orr};
            for (unsigned b = 0; b < 8; ++b) {
                for (unsigned i = 0; i < FRAMES; ++i) {
                    float x = 0.4f * sinf((float)(b * FRAMES + i) * 0.09f);
                    il[i] = x; ir[i] = x; ml[i] = mr[i] = ol[i] = orr[i] = 7.0f;
                }
                hook_cfx_process(ctl[0].node, 2, in, 2, mid, FRAMES, NULL, NULL);
                hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
                if (b == 7) {
                    double dot = 0.0, norm = 0.0;
                    for (unsigned i = 0; i < FRAMES; ++i) {
                        assert(fabsf(ol[i]) <= 1.0f && fabsf(orr[i]) <= 1.0f);
                        dot += (double)ol[i] * il[i];
                        norm += (double)il[i] * il[i];
                    }
                    double dry_corr = dot / norm;
                    assert(dry_corr > 0.60 && dry_corr < 1.05);
                }
            }
            knob(0, 0.50f);
            for (unsigned b = 0; b < 40; ++b) {
                float z[FRAMES] = {0}, *zp[2] = {z, z};
                hook_cfx_process(ctl[0].node, 2, zp, 2, zp, FRAMES, NULL, NULL);
                hook_cfx_process(ctl[0].spare, 2, zp, 2, zp, FRAMES, NULL, NULL);
            }
            prepare();
        }
        // CCW (0.05, warm/dark) vs CW (0.95, bright) spectral tilt on broadband noise tail.
        double hf_ratio[2] = {0.0, 0.0};
        for (unsigned side = 0; side < 2; ++side) {
            knob(0, side ? 0.95f : 0.05f);
            float il[FRAMES], ir[FRAMES], ml[FRAMES], mr[FRAMES], ol[FRAMES], orr[FRAMES];
            float *in[2] = {il, ir}, *mid[2] = {ml, mr}, *out[2] = {ol, orr};
            for (unsigned b = 0; b < 320; ++b) {
                for (unsigned i = 0; i < FRAMES; ++i) {
                    il[i] = 1.6f * noise(); ir[i] = 1.6f * noise();
                    ml[i] = mr[i] = ol[i] = orr[i] = 7.0f;
                }
                hook_cfx_process(ctl[0].node, 2, in, 2, mid, FRAMES, NULL, NULL);
                hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
                for (unsigned i = 0; i < FRAMES; ++i) assert(fabsf(ol[i]) <= 1.0f && fabsf(orr[i]) <= 1.0f);
            }
            double e = 0.0, diff_e = 0.0;
            for (unsigned b = 0; b < 160; ++b) {
                memset(ml, 0, sizeof ml); memset(mr, 0, sizeof mr);
                for (unsigned i = 0; i < FRAMES; ++i) { ol[i] = orr[i] = 7.0f; }
                hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
                for (unsigned i = 0; i < FRAMES; ++i) {
                    assert(isfinite(ol[i]) && isfinite(orr[i]) && fabsf(ol[i]) <= 1.0f && fabsf(orr[i]) <= 1.0f);
                    e += (double)ol[i] * ol[i];
                    if (i > 0) diff_e += (double)(ol[i] - ol[i - 1]) * (ol[i] - ol[i - 1]);
                }
            }
            assert(e > 1e-4);
            hf_ratio[side] = diff_e / e;
            knob(0, 0.50f);
            for (unsigned b = 0; b < 40; ++b) {
                float z[FRAMES] = {0}, *zp[2] = {z, z};
                hook_cfx_process(ctl[0].node, 2, zp, 2, zp, FRAMES, NULL, NULL);
                hook_cfx_process(ctl[0].spare, 2, zp, 2, zp, FRAMES, NULL, NULL);
            }
            prepare();
        }
        printf("post style %d spectral tilt: CCW hf=%.4f CW hf=%.4f\n", post_styles[p], hf_ratio[0], hf_ratio[1]);
        assert(hf_ratio[1] > 2.0 * hf_ratio[0]);
    }
    cfx_style = 0;

    // Smooth sine sweep with unity-gain stock stand-in: verify no clipping (<= 1.0) and no level jumps across
    // knob moves, pre/post style switches, and return to centre/Off.
    for (unsigned s = 0; s < 5; ++s) {
        cfx_style = styles[s];
        float prev = 0.0f, max_peak = 0.0f, max_step = 0.0f, max_trans_step = 0.0f;
        for (unsigned b = 0; b < 240; ++b) {
            if (b == 0) knob(0, 0.50f);
            else if (b == 20) knob(0, 0.15f);
            else if (b == 80) knob(0, 0.85f);
            else if (b == 140) knob(0, 0.50f);
            else if (b == 180) { knob(0, 0.90f); cfx_style = styles[(s + 1) % 5]; }
            else if (b == 210) cfx_style = 0;
            float il[FRAMES], ir[FRAMES], ml[FRAMES], mr[FRAMES], ol[FRAMES], orr[FRAMES];
            float *in[2] = {il, ir}, *mid[2] = {ml, mr}, *out[2] = {ol, orr};
            for (unsigned i = 0; i < FRAMES; ++i) {
                float x = 0.5f * sinf((float)(b * FRAMES + i) * 0.04f);
                il[i] = x; ir[i] = -x;
            }
            hook_cfx_process(ctl[0].node, 2, in, 2, mid, FRAMES, NULL, NULL);
            hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
            int near_change = (b >= 19 && b <= 24) || (b >= 79 && b <= 84) ||
                              (b >= 139 && b <= 144) || (b >= 179 && b <= 184) || (b >= 209 && b <= 214);
            for (unsigned i = 0; i < FRAMES; ++i) {
                assert(isfinite(ol[i]) && isfinite(orr[i]));
                if (fabsf(ol[i]) > max_peak) max_peak = fabsf(ol[i]);
                if (fabsf(orr[i]) > max_peak) max_peak = fabsf(orr[i]);
                if (b > 0 || i > 0) {
                    float st = fabsf(ol[i] - prev);
                    if (st > max_step) max_step = st;
                    if (near_change && st > max_trans_step) max_trans_step = st;
                }
                prev = ol[i];
            }
            prepare();
        }
        assert(max_peak <= 1.0f && max_trans_step < 0.08f);
        if (styles[s] != SC_PFX_SLIP_ROLL) assert(max_step < 0.08f);
        knob(0, 0.50f);
        cfx_style = 0;
        for (unsigned b = 0; b < 40; ++b) {
            float z[FRAMES] = {0}, *zp[2] = {z, z};
            hook_cfx_process(ctl[0].node, 2, zp, 2, zp, FRAMES, NULL, NULL);
            hook_cfx_process(ctl[0].spare, 2, zp, 2, zp, FRAMES, NULL, NULL);
        }
        prepare();
    }
    // 5e. Post-fader Dub Echo & Space ring-down with real 5.3.0-like bypassed spare stock behavior
    //     (out != in left unwritten by stock on spare): pre-copy keeps every ring-down block finite
    //     (never stale 7.0f sentinel) and settles to bit-exact dry passthrough on spare.
    cfx_process_original = (void *)noop_spare_stock_process;
    for (unsigned p = 0; p < 2; ++p) {
        cfx_style = post_styles[p];
        knob(0, 0.90f);
        float il[FRAMES], ir[FRAMES], ml[FRAMES], mr[FRAMES], ol[FRAMES], orr[FRAMES];
        float *in[2] = {il, ir}, *mid[2] = {ml, mr}, *out[2] = {ol, orr};
        for (unsigned b = 0; b < 120; ++b) {
            for (unsigned i = 0; i < FRAMES; ++i) {
                float x = 0.45f * sinf((float)(b * FRAMES + i) * 0.05f);
                il[i] = x; ir[i] = -x; ml[i] = mr[i] = ol[i] = orr[i] = 7.0f;
            }
            hook_cfx_process(ctl[0].node, 2, in, 2, mid, FRAMES, NULL, NULL);
            assert(!memcmp(ml, il, sizeof ml) && !memcmp(mr, ir, sizeof mr));
            hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
            for (unsigned i = 0; i < FRAMES; ++i) assert(isfinite(ol[i]) && isfinite(orr[i]) && fabsf(ol[i]) <= 1.0f);
        }
        knob(0, 0.50f);
        int settled = 0;
        unsigned settled_blocks = 0;
        for (unsigned b = 0; b < 200; ++b) {
            for (unsigned i = 0; i < FRAMES; ++i) {
                il[i] = noise(); ir[i] = noise();
                ml[i] = mr[i] = ol[i] = orr[i] = 7.0f;
            }
            hook_cfx_process(ctl[0].node, 2, in, 2, mid, FRAMES, NULL, NULL);
            assert(!memcmp(ml, il, sizeof ml) && !memcmp(mr, ir, sizeof mr));
            int was_settled = settled;
            hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
            for (unsigned i = 0; i < FRAMES; ++i)
                assert(isfinite(ol[i]) && isfinite(orr[i]) && fabsf(ol[i]) <= 1.0f && fabsf(orr[i]) <= 1.0f);
            if (!cfx_channels[0].dsp.current && !cfx_channels[0].dsp_post) settled = 1;
            if (was_settled) {
                assert(!memcmp(ol, ml, sizeof ol) && !memcmp(orr, mr, sizeof orr));
                ++settled_blocks;
            }
        }
        assert(settled && settled_blocks > 0);
        prepare();
    }
    cfx_style = 0;
    cfx_process_original = (void *)stock_process;

    // 5f. Post-fader tail handoff when spare disappears mid-tail: main drains ring-down and resets bank.
    for (unsigned p = 0; p < 2; ++p) {
        cfx_style = post_styles[p];
        knob(0, 0.90f);
        assert(!run(ctl[0].spare, 40).stock && cfx_channels[0].dsp_post == 1 && cfx_channels[0].dsp.current);
        ctl[0].spare = NULL;
        knob(0, 0.50f);
        assert(!run(ctl[0].node, 1).stock && cfx_channels[0].dsp.current && !cfx_channels[0].dsp_post);
        settles(0);
        ctl[0].spare = &nodes[1];
        prepare();

        knob(0, 0.90f);
        assert(!run(ctl[0].spare, 40).stock && cfx_channels[0].dsp_post == 1 && cfx_channels[0].dsp.current);
        ctl[0].spare = NULL;
        knob(0, 0.90f);
        cfx_style = 0;
        assert(!run(ctl[0].node, 1).stock && cfx_channels[0].dsp.current && !cfx_channels[0].dsp_post);
        settles(0);
        ctl[0].spare = &nodes[1];
        knob(0, 0.50f);
        prepare();
    }

    // 5g. Sweep FX button slot isolation: default slot=all works immediately on any active Sweep FX button
    //     (Filter, Dub Echo, Wash, Reverb, Noise) while keeping "None" (Bypass) 100% stock; explicit single-button
    //     slots isolate ONLY that button (including distinct Wash vs Reverb for PRIME 4 G2).
    cfx_style = SC_PFX_DUB_ECHO;
    cfx_slot = CFX_SLOT_ALL;
    static const char *const active_types[] = {"Filter", "Filter Roll", "Dub Echo", "Wash", "Reverb", "Noise"};
    for (unsigned t = 0; t < sizeof active_types / sizeof *active_types; ++t) {
        set_ctrl_type(0, active_types[t]);
        knob(0, 0.90f);
        assert(!run(ctl[0].spare, 30).stock && cfx_channels[0].dsp_post == 1 && cfx_channels[0].dsp.current);
        set_ctrl_type(0, "None"); knob(0, 0.50f); settles(0); prepare();
    }
    set_ctrl_type(0, "None"); knob(0, 0.90f);
    assert(run(ctl[0].node, 16).stock && run(ctl[0].spare, 16).stock && !cfx_channels[0].dsp.current);
    prepare();
    cfx_slot = CFX_SLOT_ECHO;
    static const char *const non_echo_types[] = {"None", "Filter", "Filter Roll", "Wash", "Reverb", "Noise"};
    for (unsigned t = 0; t < sizeof non_echo_types / sizeof *non_echo_types; ++t) {
        set_ctrl_type(0, non_echo_types[t]);
        knob(0, 0.05f);
        assert(run(ctl[0].node, 16).stock && run(ctl[0].spare, 16).stock && !cfx_channels[0].dsp.current);
        knob(0, 0.95f);
        assert(run(ctl[0].node, 16).stock && run(ctl[0].spare, 16).stock && !cfx_channels[0].dsp.current);
    }
    // "Dub Echo" triggers Color FX Style on spare (+0x3c/+0x68), then switching to "Filter" mid-tail
    // while knob stays off-center runs stock Filter and smoothly rings down the echo tail.
    set_ctrl_type(0, "Dub Echo");
    knob(0, 0.90f);
    assert(!run(ctl[0].spare, 40).stock && cfx_channels[0].dsp_post == 1 && cfx_channels[0].dsp.current);
    set_ctrl_type(0, "Filter");
    knob(0, 0.90f);
    assert(!run(ctl[0].spare, 1).stock && cfx_channels[0].dsp.current);
    settles(0);
    assert(run(ctl[0].node, 16).stock && run(ctl[0].spare, 16).stock);
    prepare();
    // Each selectable slot targets ONLY its own button (Wash and Reverb are distinct for PRIME 4 G2).
    cfx_slot = CFX_SLOT_WASH;
    set_ctrl_type(0, "Reverb"); knob(0, 0.90f);
    assert(run(ctl[0].node, 8).stock && run(ctl[0].spare, 8).stock);
    set_ctrl_type(0, "Wash"); knob(0, 0.90f);
    assert(!run(ctl[0].spare, 30).stock);
    set_ctrl_type(0, "None"); knob(0, 0.90f); settles(0); prepare();
    cfx_slot = CFX_SLOT_REVERB;
    set_ctrl_type(0, "Wash"); knob(0, 0.90f);
    assert(run(ctl[0].node, 8).stock && run(ctl[0].spare, 8).stock);
    set_ctrl_type(0, "Reverb"); knob(0, 0.90f);
    assert(!run(ctl[0].spare, 30).stock);
    set_ctrl_type(0, "None"); knob(0, 0.90f); settles(0); prepare();
    cfx_slot = CFX_SLOT_NOISE;
    set_ctrl_type(0, "Filter"); knob(0, 0.90f);
    assert(run(ctl[0].node, 8).stock && run(ctl[0].spare, 8).stock);
    set_ctrl_type(0, "Noise"); knob(0, 0.90f);
    assert(!run(ctl[0].spare, 30).stock);
    set_ctrl_type(0, "None"); knob(0, 0.90f); settles(0); prepare();
    cfx_slot = CFX_SLOT_FILTER;
    set_ctrl_type(0, "Dub Echo"); knob(0, 0.90f);
    assert(run(ctl[0].node, 8).stock && run(ctl[0].spare, 8).stock);
    set_ctrl_type(0, "Filter"); knob(0, 0.90f);
    assert(!run(ctl[0].spare, 30).stock);
    set_ctrl_type(0, "None"); knob(0, 0.50f); settles(0); prepare();
    set_ctrl_type(0, NULL);
    cfx_slot = CFX_SLOT_ALL;
    cfx_style = 0;

    // 5h. SC_PFX_FILTER: Pioneer DJM 24 dB/oct resonant bipolar LPF (CCW) / HPF (CW) on pre-fader node.
    cfx_style = SC_PFX_FILTER;
    cfx_slot = CFX_SLOT_FILTER;
    set_ctrl_type(0, "Filter");
    knob(0, 0.50f);
    assert(run(ctl[0].node, 8).stock && !cfx_channels[0].dsp.current);
    // Test CCW (0.15 -> ~340 Hz LPF) on 120 Hz vs 6000 Hz sine, and CW (0.85 -> ~3.4 kHz HPF) on 120 Hz vs 6000 Hz.
    {
        const double two_pi = 6.283185307179586;
        double rms_ccw_lo = 0, rms_ccw_hi = 0, rms_cw_lo = 0, rms_cw_hi = 0;
        for (int side = 0; side < 2; ++side) {
            knob(0, side == 0 ? 0.15f : 0.85f);
            for (int fidx = 0; fidx < 2; ++fidx) {
                double freq = fidx == 0 ? 120.0 : 6000.0;
                double sum2 = 0.0;
                unsigned total = 0;
                for (unsigned blk = 0; blk < 40; ++blk) {
                    float il[64], ir[64], ol[64], orr[64];
                    float *inp[2] = {il, ir}, *outp[2] = {ol, orr};
                    for (unsigned i = 0; i < 64; ++i) {
                        float s = 0.5f * (float)sin(two_pi * freq * (double)(blk * 64 + i) / 48000.0);
                        il[i] = ir[i] = s;
                    }
                    hook_cfx_process(ctl[0].node, 2, inp, 2, outp, 64, NULL, NULL);
                    for (unsigned i = 0; i < 64; ++i) {
                        assert(isfinite(ol[i]) && isfinite(orr[i]) && fabsf(ol[i]) <= 1.2f && fabsf(orr[i]) <= 1.2f);
                        if (blk >= 20) { sum2 += (double)ol[i] * ol[i]; total++; }
                    }
                }
                double rms = sqrt(sum2 / (double)total);
                if (side == 0 && fidx == 0) rms_ccw_lo = rms;
                if (side == 0 && fidx == 1) rms_ccw_hi = rms;
                if (side == 1 && fidx == 0) rms_cw_lo = rms;
                if (side == 1 && fidx == 1) rms_cw_hi = rms;
            }
            knob(0, 0.50f);
            settles(0);
            prepare();
        }
        // CCW LPF passes 120 Hz and cuts 6000 Hz by >20 dB (ratio > 10x).
        assert(rms_ccw_lo > 0.25 && rms_ccw_hi < rms_ccw_lo * 0.08);
        // CW HPF passes 6000 Hz and cuts 120 Hz by >20 dB (ratio > 10x).
        assert(rms_cw_hi > 0.25 && rms_cw_lo < rms_cw_hi * 0.08);
    }
    set_ctrl_type(0, NULL);
    cfx_slot = CFX_SLOT_ALL;
    cfx_style = 0;

    // 5i. Club-level Color FX wet strength regression (0.70 amplitude burst at half-knob 0.75/0.25):
    //     Dub Echo and Space must not suffer amt^2 double-attenuation or soft_sat feedback collapse,
    //     and Spiral / Pitch Echo must deliver strong wet presence without clipping (>1.0).
    cfx_process_original = (void *)copy_stock_process;
    {
        static const struct { int style; double min_tail_ratio; } strength_cases[] = {
            {SC_PFX_DUB_ECHO, 0.22},
            {SC_PFX_SPACE, 0.16},
            {SC_PFX_SPIRAL, 0.25},
            {SC_PFX_PITCH_ECHO, 0.22},
        };
        const double two_pi = 6.283185307179586;
        for (unsigned cidx = 0; cidx < sizeof strength_cases / sizeof *strength_cases; ++cidx) {
            int st = strength_cases[cidx].style;
            cfx_style = st;
            int post = cfx_is_post(st);
            static const float half_knobs[2] = {0.25f, 0.75f};
            for (unsigned side = 0; side < 2; ++side) {
                knob(0, half_knobs[side]);
                double burst_e = 0.0, tail_e = 0.0;
                unsigned burst_n = 0, tail_n = 0;
                // Feed 640 ms club-level 1 kHz burst (240 blocks * 128 @ 48 kHz = 30720 samples > 24000 delay),
                // then measure the first 256 ms of decaying tail after silence.
                for (unsigned b = 0; b < 340; ++b) {
                    float il[FRAMES], ir[FRAMES], ml[FRAMES], mr[FRAMES], ol[FRAMES], orr[FRAMES];
                    float *in[2] = {il, ir}, *mid[2] = {ml, mr}, *out[2] = {ol, orr};
                    int active = b < 240;
                    for (unsigned i = 0; i < FRAMES; ++i) {
                        float x = active ? 0.70f * (float)sin(two_pi * 1000.0 * (double)(b * FRAMES + i) / 48000.0) : 0.0f;
                        il[i] = x; ir[i] = x;
                        ml[i] = mr[i] = ol[i] = orr[i] = 0.0f;
                    }
                    hook_cfx_process(ctl[0].node, 2, in, 2, mid, FRAMES, NULL, NULL);
                    hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
                    for (unsigned i = 0; i < FRAMES; ++i) {
                        assert(isfinite(ol[i]) && isfinite(orr[i]) && fabsf(ol[i]) <= 1.0f && fabsf(orr[i]) <= 1.0f);
                        if (active) { burst_e += (double)il[i] * il[i]; burst_n++; }
                        else { tail_e += (double)ol[i] * ol[i]; tail_n++; }
                    }
                }
                double ratio = sqrt((tail_e / (double)tail_n) / (burst_e / (double)burst_n));
                printf("5i style %d (%s, v=%.2f): club tail/dry=%.3f (min %.3f)\n",
                       st, post ? "post" : "pre", half_knobs[side], ratio, strength_cases[cidx].min_tail_ratio);
                assert(ratio >= strength_cases[cidx].min_tail_ratio);
                knob(0, 0.50f);
                for (unsigned b = 0; b < 40; ++b) {
                    float z[FRAMES] = {0}, *zp[2] = {z, z};
                    hook_cfx_process(ctl[0].node, 2, zp, 2, zp, FRAMES, NULL, NULL);
                    hook_cfx_process(ctl[0].spare, 2, zp, 2, zp, FRAMES, NULL, NULL);
                }
                prepare();
            }
        }
    }
    cfx_process_original = (void *)stock_process;
    cfx_slot = CFX_SLOT_ECHO;
    cfx_style = 0;

    // 5j. Color FX Button = Per Sweep FX (color_fx_slot=per_sweep, pioneer_fx_<type>=): each channel plays the style
    //     of the Sweep FX button it has active. Channel 1 on Filter plays Filter (pre-fader node), channel 2 on
    //     Dub Echo plays Dub Echo (post-fader spare) at the same time; the global style is ignored; a button with
    //     no style of its own (unset) or off stays stock; a button change while the knob is turned crossfades.
    {
        cfx_process_original = (void *)stock_process;
        cfx_style = 0;
        cfx_slot = CFX_SLOT_PER_SWEEP;
        unsigned w = 0;
        w = cfx_override_line(w, "pioneer_fx_filter=filter\n");
        w = cfx_override_line(w, "pioneer_fx_echo=dub_echo\n");
        w = cfx_override_line(w, "pioneer_fx_wash=space\n");
        w = cfx_override_line(w, "pioneer_fx_noise=off\n");
        __atomic_store_n(&cfx_overrides, w, __ATOMIC_RELEASE);
        set_ctrl_type(0, "Filter");
        set_ctrl_type(1, "Dub Echo");
        knob(0, 0.85f);
        knob(1, 0.85f);
        for (unsigned b = 0; b < 40; ++b) { /* interleaved, as Engine runs the channel strips */
            struct result r0 = run(ctl[0].node, 1), r0s = run(ctl[0].spare, 1);
            struct result r1 = run(ctl[1].node, 1), r1s = run(ctl[1].spare, 1);
            assert(!r0.stock && !r0s.stock && r0s.off_dry < 1e-6); /* ch1: Filter on the node, spare passes dry */
            assert(!r1.stock && r1.off_dry < 1e-6 && !r1s.stock);  /* ch2: node passes dry, Dub Echo on the spare */
            prepare();
        }
        assert(cfx_channels[0].dsp.mode == SC_PFX_FILTER && !cfx_channels[0].dsp_post);
        assert(cfx_channels[1].dsp.mode == SC_PFX_DUB_ECHO && cfx_channels[1].dsp_post == 1);
        // No pioneer_fx_<type>= line at all (word 0): every button off, both channels stock again.
        __atomic_store_n(&cfx_overrides, 0u, __ATOMIC_RELEASE);
        settles(0); settles(1); prepare();
        __atomic_store_n(&cfx_overrides, w, __ATOMIC_RELEASE);
        // Noise = off, Reverb unset: stock with a global style on, the knob anywhere (per_sweep ignores pioneer_fx=).
        cfx_style = SC_PFX_SPIRAL;
        static const char *const stock_types[] = {"Noise", "Reverb", "None"};
        for (unsigned k = 0; k < 3; ++k) {
            set_ctrl_type(1, stock_types[k]);
            for (unsigned i = 0; i < 5; ++i) {
                knob(1, anywhere[i]);
                assert(run(ctl[1].node, 8).stock && run(ctl[1].spare, 8).stock && !cfx_channels[1].dsp.current);
            }
        }
        // Any other Color FX Button: the original routing, the per-button styles ignored. All: the global Spiral on
        // Reverb and on Filter (whose own style is Filter); Echo: Filter stays stock.
        cfx_slot = CFX_SLOT_ALL;
        set_ctrl_type(1, "Reverb");
        knob(1, 0.90f);
        assert(!run(ctl[1].node, 30).stock && cfx_channels[1].dsp.mode == SC_PFX_SPIRAL);
        set_ctrl_type(1, "Filter");
        knob(1, 0.90f);
        assert(!run(ctl[1].node, 30).stock && cfx_channels[1].dsp.mode == SC_PFX_SPIRAL);
        cfx_slot = CFX_SLOT_ECHO;
        settles(1); prepare();
        assert(run(ctl[1].node, 8).stock && !cfx_channels[1].dsp.current);
        set_ctrl_type(1, "None"); knob(1, 0.50f); settles(1); prepare();
        cfx_style = 0;
        cfx_slot = CFX_SLOT_PER_SWEEP;
        // Button change mid-turn on one channel: Filter -> Dub Echo -> Wash -> Noise (off) -> Filter -> None.
        cfx_process_original = (void *)copy_stock_process;
        static const char *const seq[] = {"Filter", "Dub Echo", "Wash", "Noise", "Filter", "None"};
        static const int want[] = {SC_PFX_FILTER, SC_PFX_DUB_ECHO, SC_PFX_SPACE, 0, SC_PFX_FILTER, 0};
        float prev = 0.0f, max_peak = 0.0f, max_step = 0.0f;
        unsigned t = 0;
        for (unsigned seg = 0; seg < sizeof seq / sizeof *seq; ++seg) {
            set_ctrl_type(0, seq[seg]);
            knob(0, 0.85f); /* setType calls setValue: the hook sees the new button with the same knob */
            for (unsigned b = 0; b < 60; ++b) {
                float il[FRAMES], ir[FRAMES], ml[FRAMES], mr[FRAMES], ol[FRAMES], orr[FRAMES];
                float *in[2] = {il, ir}, *mid[2] = {ml, mr}, *out[2] = {ol, orr};
                for (unsigned i = 0; i < FRAMES; ++i, ++t) {
                    float x = 0.45f * sinf((float)t * 0.04f);
                    il[i] = x; ir[i] = -x; ml[i] = mr[i] = ol[i] = orr[i] = 7.0f;
                }
                hook_cfx_process(ctl[0].node, 2, in, 2, mid, FRAMES, NULL, NULL);
                hook_cfx_process(ctl[0].spare, 2, mid, 2, out, FRAMES, NULL, NULL);
                for (unsigned i = 0; i < FRAMES; ++i) {
                    assert(isfinite(ol[i]) && isfinite(orr[i]));
                    if (fabsf(ol[i]) > max_peak) max_peak = fabsf(ol[i]);
                    if (t > FRAMES || i > 0) { float st = fabsf(ol[i] - prev); if (st > max_step) max_step = st; }
                    prev = ol[i];
                }
                prepare();
            }
            if (want[seg]) assert(cfx_channels[0].dsp.mode == want[seg]);
        }
        printf("5j per-button styles: type switch max step %.4f, peak %.3f\n", max_step, max_peak);
        assert(max_peak <= 1.0f && max_step < 0.08f && !cfx_channels[0].dsp.current && !cfx_channels[0].dsp_post);
        cfx_process_original = (void *)stock_process;
        knob(0, 0.50f); settles(0);
        set_ctrl_type(0, NULL); set_ctrl_type(1, NULL);
        knob(1, 0.50f); settles(1);
        __atomic_store_n(&cfx_overrides, 0u, __ATOMIC_RELEASE);
        prepare();
    }
    cfx_slot = CFX_SLOT_ECHO;
    cfx_style = 0;

    test_cfx_concurrency();

    // 6. settings.conf: pioneer_fx= drives the channel knobs only, never the master output; players keep it Off.
    char dir[] = "/tmp/cfx-hook-XXXXXX";
    assert(mkdtemp(dir));
    static char board[PATH_MAX], conf[PATH_MAX];
    snprintf(board, sizeof board, "%s/product-code", dir);
    snprintf(conf, sizeof conf, "%s/settings.conf", dir);
    product_code_path = board;
    four_deck_settings = conf;
    FILE *prime = fopen(board, "w");
    assert(prime && fputs("JC11S\n", prime) >= 0 && !fclose(prime));
    char ready[PATH_MAX];
    snprintf(ready, sizeof ready, "%s/cfx.ready", dir);
    const char *saved_ready = cfx_ready_path;
    cfx_ready_path = ready;
    test_cfx_matrix(conf);
    cfx_ready_path = saved_ready;
    unlink(ready);
#if defined(__aarch64__)
    FILE *f = fopen(board, "w"); fputs("JP24\n", f); fclose(f);
#else
    FILE *f = fopen(board, "w"); fputs("JC16\n", f); fclose(f);
#endif
    f = fopen(conf, "w"); fputs("pioneer_fx=dub_echo\n", f); fclose(f);
    cfx_style = 0;
    cfx_slot = CFX_SLOT_ECHO;
    lim_start_poll();
    usleep(250000);
    assert(__atomic_load_n(&cfx_style, __ATOMIC_RELAXED) == SC_PFX_DUB_ECHO);
    assert(__atomic_load_n(&cfx_slot, __ATOMIC_RELAXED) == CFX_SLOT_ALL);
    f = fopen(conf, "w"); fputs("pioneer_fx=dub_echo\ncolor_fx_slot=echo\n", f); fclose(f);
    usleep(250000);
    assert(__atomic_load_n(&cfx_slot, __ATOMIC_RELAXED) == CFX_SLOT_ECHO);
    f = fopen(conf, "w"); fputs("pioneer_fx=dub_echo\ncolor_fx_slot=wash\n", f); fclose(f);
    usleep(250000);
    assert(__atomic_load_n(&cfx_slot, __ATOMIC_RELAXED) == CFX_SLOT_WASH);
    f = fopen(conf, "w"); fputs("pioneer_fx=dub_echo\ncolor_fx_slot=reverb\n", f); fclose(f);
    usleep(250000);
    assert(__atomic_load_n(&cfx_slot, __ATOMIC_RELAXED) == CFX_SLOT_REVERB);
    f = fopen(conf, "w"); fputs("pioneer_fx=dub_echo\ncolor_fx_slot=noise\n", f); fclose(f);
    usleep(250000);
    assert(__atomic_load_n(&cfx_slot, __ATOMIC_RELAXED) == CFX_SLOT_NOISE);
    f = fopen(conf, "w"); fputs("pioneer_fx=dub_echo\ncolor_fx_slot=all\n", f); fclose(f);
    usleep(250000);
    assert(__atomic_load_n(&cfx_slot, __ATOMIC_RELAXED) == CFX_SLOT_ALL);
    f = fopen(conf, "w"); fputs("pioneer_fx=filter\ncolor_fx_slot=filter\n", f); fclose(f);
    usleep(250000);
    assert(__atomic_load_n(&cfx_style, __ATOMIC_RELAXED) == SC_PFX_FILTER);
    assert(__atomic_load_n(&cfx_slot, __ATOMIC_RELAXED) == CFX_SLOT_FILTER);
    assert(__atomic_load_n(&cfx_overrides, __ATOMIC_RELAXED) == 0u); /* no pioneer_fx_<type>= line: every button off */
    // color_fx_slot=per_sweep and pioneer_fx_<type>= reach the audio thread (one word for the styles); pioneer_fx= is
    // still read and kept (the hook ignores it in per_sweep), the old "global" value is off
    // (banks prepared before publishing: test_perf_optimizations.c).
    f = fopen(conf, "w");
    fputs("pioneer_fx=spiral\ncolor_fx_slot=per_sweep\npioneer_fx_filter=filter\npioneer_fx_echo=dub_echo\npioneer_fx_noise=off\n"
          "pioneer_fx_wash=global\n", f);
    fclose(f);
    usleep(250000);
    {
        unsigned want = cfx_override_line(cfx_override_line(0u, "pioneer_fx_filter=filter"), "pioneer_fx_echo=dub_echo");
        assert(__atomic_load_n(&cfx_overrides, __ATOMIC_RELAXED) == want);
        assert(__atomic_load_n(&cfx_slot, __ATOMIC_RELAXED) == CFX_SLOT_PER_SWEEP);
        assert(__atomic_load_n(&cfx_style, __ATOMIC_RELAXED) == SC_PFX_SPIRAL);
        assert(cfx_type_style(__atomic_load_n(&cfx_style, __ATOMIC_ACQUIRE),
                              __atomic_load_n(&cfx_slot, __ATOMIC_ACQUIRE),
                              __atomic_load_n(&cfx_overrides, __ATOMIC_ACQUIRE), CFX_TYPE_WASH) == SC_PFX_OFF);
        assert(cfx_type_style(__atomic_load_n(&cfx_style, __ATOMIC_ACQUIRE),
                              __atomic_load_n(&cfx_slot, __ATOMIC_ACQUIRE),
                              __atomic_load_n(&cfx_overrides, __ATOMIC_ACQUIRE), CFX_TYPE_ECHO) == SC_PFX_DUB_ECHO);
    }
    // Back to All: the same file's per-button lines stay, the global Spiral plays again on every button.
    f = fopen(conf, "w"); fputs("pioneer_fx=spiral\npioneer_fx_filter=filter\npioneer_fx_echo=dub_echo\n", f); fclose(f);
    usleep(250000);
    assert(__atomic_load_n(&cfx_slot, __ATOMIC_RELAXED) == CFX_SLOT_ALL);
    assert(cfx_type_style(__atomic_load_n(&cfx_style, __ATOMIC_ACQUIRE),
                          __atomic_load_n(&cfx_slot, __ATOMIC_ACQUIRE),
                          __atomic_load_n(&cfx_overrides, __ATOMIC_ACQUIRE), CFX_TYPE_ECHO) == SC_PFX_SPIRAL);
    assert(cfx_type_style(__atomic_load_n(&cfx_style, __ATOMIC_ACQUIRE),
                          __atomic_load_n(&cfx_slot, __ATOMIC_ACQUIRE),
                          __atomic_load_n(&cfx_overrides, __ATOMIC_ACQUIRE), CFX_TYPE_FILTER) == SC_PFX_SPIRAL);
#if defined(__aarch64__)
    f = fopen(board, "w"); fputs("RMZ2\n", f); fclose(f);
    f = fopen(conf, "w"); fputs("pioneer_fx=space\n", f); fclose(f);
    usleep(250000);
    assert(__atomic_load_n(&cfx_style, __ATOMIC_RELAXED) == SC_PFX_SPACE);
#endif
    f = fopen(board, "w"); fputs("JP07\n", f); fclose(f);
    f = fopen(conf, "w"); fputs("pioneer_fx=space\nlang=en\ncolor_fx_slot=per_sweep\npioneer_fx_filter=spiral\n", f); fclose(f);
    usleep(250000);
    assert(__atomic_load_n(&cfx_style, __ATOMIC_RELAXED) == 0);
    assert(__atomic_load_n(&cfx_overrides, __ATOMIC_RELAXED) == 0u); /* players: no channel knob, overrides off too */
    unlink(board); unlink(conf); rmdir(dir);

    puts("test_color_fx_hook PASS");
    return 0;
}
