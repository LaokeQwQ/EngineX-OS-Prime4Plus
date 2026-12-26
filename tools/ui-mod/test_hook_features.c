// Hook feature switches (hook_features.h): build option, hook-disable.conf,
// skipped Engine edits and the getConfig lines they leave stock.
// Built with zoom30 switched off at build time, as build.sh does it:
// arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -DENGINEX_HOOK_DISABLE='"zoom30"' -o test_hook_features test_hook_features.c -ldl -lpthread
// ./test_hook_features   (native armhf; elsewhere: qemu-arm -L /usr/arm-linux-gnueabihf ./test_hook_features)
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#if !defined(__arm__)
#error armhf test: the getConfig trampoline is A32 code
#endif

static char dir[] = "/tmp/hook-features-XXXXXX";
static char conf[sizeof dir + 32], board[sizeof dir + 32], state[sizeof dir + 32];

static void write_file(const char *path, const char *text) {
    FILE *f = fopen(path, "w");
    assert(f);
    fputs(text, f);
    fclose(f);
}

static void use_conf(const char *text) {
    if (text) write_file(conf, text);
    else unlink(conf);
    hf_path = conf;
    hf_reload();
}

static void test_parse(void) {
    unsigned unknown = 0;
    const char text[] = "gateway, stems\n# zoom30 is a comment\n  nope\tsqlite-tuning#tail\r\n";
    uint64_t mask = hf_parse(text, sizeof text - 1, &unknown);
    assert(mask == (UINT64_C(1) << HF_GATEWAY | UINT64_C(1) << HF_STEMS | UINT64_C(1) << HF_SQLITE_TUNING));
    assert(unknown == 1);
    for (int f = 1; f < HF_COUNT; f++) {
        unknown = 0;
        assert(hf_parse(hf_names[f], strlen(hf_names[f]), &unknown) == (UINT64_C(1) << f) && !unknown);
    }
    assert(hf_parse("stems-eqx stem", 14, &unknown) == 0); // whole names only
    // The services the console switches off are known names: the hook has nothing to
    // skip for them and logs no unknown feature.
    unknown = 0;
    const char services[] = "rb-bridge\ndeemixd # services\n";
    assert(hf_parse(services, sizeof services - 1, &unknown) == (UINT64_C(1) << HF_RB_BRIDGE | UINT64_C(1) << HF_DEEMIXD) && !unknown);
    puts("hook-disable names: separators, comments, whole names, unknown counted: PASS");
}

static void test_masks(void) {
    use_conf(NULL);
    assert(hf_on(HF_ALWAYS));
    assert(!hf_on(HF_ZOOM30)); // -DENGINEX_HOOK_DISABLE
    for (int f = 1; f < HF_COUNT; f++)
        if (f != HF_ZOOM30) assert(hf_on(f));
    char text[256];
    hf_describe(text, sizeof text);
    assert(!strcmp(text, "zoom30"));
    use_conf("stems\nsqlite-tuning # keep Engine's own pragmas\n");
    assert(!hf_on(HF_STEMS) && !hf_on(HF_SQLITE_TUNING) && !hf_on(HF_ZOOM30));
    assert(hf_on(HF_GATEWAY) && hf_on(HF_ALWAYS));
    hf_describe(text, sizeof text);
    assert(!strcmp(text, "stems,zoom30,sqlite-tuning"));
    use_conf(""); // an empty file switches nothing off; the build still does
    assert(hf_on(HF_STEMS) && !hf_on(HF_ZOOM30));
    use_conf("sso");
    assert(!hf_on(HF_SSO) && !hf_on(HF_GATEWAY));
    use_conf("dsp-guards");
    assert(!hf_on(HF_DSP_GUARDS));
    use_conf("");
    // A commented file longer than 4 KiB: the last name still counts (it once read 4 KiB only).
    static char big[20000];
    size_t used = 0;
    while (used < 16000) used += (size_t)snprintf(big + used, sizeof big - used, "# %s\n", "a long description line of a feature, as the template has it");
    snprintf(big + used, sizeof big - used, "ui-packs # last line\n");
    use_conf(big);
    assert(!hf_on(HF_UI_PACKS) && hf_on(HF_STEMS));
    // Larger than the read buffer: refused whole rather than read in part.
    static char huge[70000];
    memset(huge, '#', sizeof huge - 1);
    memcpy(huge, "stems\n", 6);
    use_conf(huge);
    assert(hf_on(HF_STEMS) && !hf_on(HF_ZOOM30));
    puts("build mask and hook-disable.conf combine; empty or missing file keeps the build: PASS");
}

static const struct engine_edit test_edits[] = {
    {0x10, "AAAA", "aaaa", 4, EDIT_ONE, HF_GATEWAY},
    {0x20, "BBBB", "bbbb", 4, EDIT_ONE, HF_ALWAYS},
    {0x30, "CCCC", "cccc", 4, EDIT_REC_STREAM, HF_REC_STREAMING},
    {0x40, "DDDD", "dddd", 4, EDIT_REC_STREAM, HF_REC_STREAMING},
    {0x50, "EEEE", "eeee", 4, EDIT_STEMS, HF_STEMS},
    {0x60, "FFFF", "ffff", 4, EDIT_STEMS, HF_ALWAYS},
};
static const struct engine_build test_build = {.name = "test", .edits = test_edits,
                                               .edit_count = sizeof test_edits / sizeof *test_edits};

static uchar *fresh_engine(size_t page) {
    uchar *m = mmap(NULL, page, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(m != MAP_FAILED);
    for (unsigned i = 0; i < test_build.edit_count; i++) memcpy(m + test_edits[i].offset, test_edits[i].expected, 4);
    return m;
}

static void test_edits_skip(void) {
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    const struct engine_build *saved = build;
    build = &test_build;
    use_conf("gateway rec-streaming stems");
    uchar *m = fresh_engine(page);
    apply_engine_edits((uintptr_t)m, page);
    assert(!memcmp(m + 0x10, "AAAA", 4)); // gateway off
    assert(!memcmp(m + 0x20, "bbbb", 4)); // HF_ALWAYS
    assert(!memcmp(m + 0x30, "CCCC", 4) && !memcmp(m + 0x40, "DDDD", 4)); // whole group stays stock
    assert(!memcmp(m + 0x50, "EEEE", 4)); // stems off
    assert(!memcmp(m + 0x60, "ffff", 4)); // its group's getConfig-like site still applies
    munmap(m, page);
    use_conf(NULL);
    m = fresh_engine(page);
    apply_engine_edits((uintptr_t)m, page);
    for (unsigned i = 0; i < test_build.edit_count; i++)
        assert(!memcmp(m + test_edits[i].offset, test_edits[i].replacement, 4));
    munmap(m, page);
    build = saved;
    puts("switched-off features leave their Engine sites stock, the rest is applied: PASS");
}

// #207's longer Reverb tail is a switch of its own: every Reverb decay site carries it,
// so switching it off leaves Engine's own decay formula (applied as one group).
static void test_reverb_tail_switch(void) {
    unsigned sites = 0;
    for (unsigned b = 0; b < sizeof engine_builds / sizeof *engine_builds; b++)
        for (unsigned i = 0; i < engine_builds[b].edit_count; i++) {
            const struct engine_edit *e = &engine_builds[b].edits[i];
            if (e->group != EDIT_REVERB) continue;
            assert(e->feature == HF_REVERB_TAIL);
            sites++;
        }
    assert(sites == 1); // 5.4.0-sclive4 (PRIME 4+)
    assert(!strcmp(hf_names[HF_REVERB_TAIL], "reverb-tail"));
    puts("the longer Reverb tail (#207) has its own switch on PRIME 4+: PASS");
}

// #360: the start order of Engine Link's clock stream belongs to link-tcp, one site on every build.
static void test_link_clock_switch(void) {
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    const struct engine_build *saved = build;
    for (unsigned b = 0; b < sizeof engine_builds / sizeof *engine_builds; b++) {
        const struct engine_edit *site = NULL;
        for (unsigned i = 0; i < engine_builds[b].edit_count; i++)
            if (engine_builds[b].edits[i].feature == HF_LINK_TCP) { assert(!site); site = &engine_builds[b].edits[i]; }
        assert(site && site->group == EDIT_ONE && site->size == 40);
        struct engine_edit one = *site;
        one.offset = 0x40;
        const struct engine_build only = {.name = "test", .edits = &one, .edit_count = 1};
        build = &only;
        for (int off = 0; off < 2; off++) {
            use_conf(off ? "link-tcp" : NULL);
            uchar *m = mmap(NULL, page, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
            assert(m != MAP_FAILED);
            memcpy(m + one.offset, one.expected, one.size);
            apply_engine_edits((uintptr_t)m, page);
            assert(!memcmp(m + one.offset, off ? one.expected : one.replacement, one.size));
            munmap(m, page);
        }
    }
    build = saved;
    use_conf(NULL);
    puts("the Engine Link clock stream order (#360) follows link-tcp on every build: PASS");
}

static void test_instant_double_switch(void) {
    unsigned sites = 0;
    for (unsigned b = 0; b < sizeof engine_builds / sizeof *engine_builds; b++)
        for (unsigned i = 0; i < engine_builds[b].edit_count; i++)
            if (engine_builds[b].edits[i].feature == HF_INSTANT_DOUBLE) sites++;
    assert(sites == 2); // 2 sites on 5.4.0-sclive4 (PRIME 4+)
    assert(!strcmp(hf_names[HF_INSTANT_DOUBLE], "instant-double"));
    puts("InstantDouble remote TrackLength fix (#336 S17) has its own switch on PRIME 4+: PASS");
}

static uint32_t noop_master_cb(void *host, void *ctx, int ic, const float *const *in, int oc, float *const *out, int frames) {
    (void)host; (void)ctx; (void)ic; (void)in; (void)oc; (void)out; (void)frames;
    return 0;
}

static void test_legacy_hifi_setting_ignored(void) {
    float l[512], r[512], ref[512];
    float *outs[2] = {l, r};
    for (int i = 0; i < 512; i++) ref[i] = l[i] = r[i] = (i % 3 == 0) ? 0.25f : -0.125f;
    void *saved_orig = dsp_originals[DSP_MASTER];
    const char *saved_settings = four_deck_settings;
    char settings[sizeof dir + 32];
    snprintf(settings, sizeof settings, "%s/legacy-settings.conf", dir);
    four_deck_settings = settings;
    dsp_originals[DSP_MASTER] = (void *)noop_master_cb;

    // 5.4.0 uses Engine's native 32-tap Kaiser Sinc resampler; legacy hifi_output=1 from
    // upgraded settings.conf must be silently ignored and leave master audio bit-identical.
    use_conf("");
    write_file(settings, "hifi_output=1\n");
    lim_poll_once();
    hook_master_output(NULL, NULL, 0, NULL, 2, outs, 512);
    assert(memcmp(l, ref, sizeof l) == 0);
    assert(memcmp(r, ref, sizeof r) == 0);

    unlink(settings);
    lim_poll_once();
    four_deck_settings = saved_settings;
    dsp_originals[DSP_MASTER] = saved_orig;
    puts("legacy hifi_output=1 in settings.conf is silently ignored on 5.4.0: PASS");
}

// Addendum #1 (#37): Pad LED Brightness C hook fixes:
// startup sync read, 32-slot handle capacity + eviction, snd_seq_close cleanup, smooth perceptual curve.
static int fake_seq_calls;
static uchar fake_seq_last_rgb[3];
static int fake_seq_direct(void *handle, void *ev) {
    (void)handle;
    struct sc_seq_ext ext;
    memcpy(&ext, (const uchar *)ev + 16, sizeof ext);
    if (ext.ptr && ext.len == 15) {
        const uchar *b = (const uchar *)ext.ptr;
        fake_seq_last_rgb[0] = b[11];
        fake_seq_last_rgb[1] = b[12];
        fake_seq_last_rgb[2] = b[13];
    }
    fake_seq_calls++;
    return 0;
}
static int fake_seq_close(void *handle) { (void)handle; return 0; }

static void test_led_brightness_fixes(void) {
    // 1. Smooth perceptual curve anchors & monotonicity across pct = 10..100
    static const uchar raw127[15] = {0xF0, 0x00, 0x02, 0x0B, 0x00, 0x00, 0x03, 0x00, 0x05, 0x00, 0x10, 127, 64, 0, 0xF7};
    static const uchar raw16[15]  = {0xF0, 0x00, 0x02, 0x0B, 0x00, 0x00, 0x03, 0x00, 0x05, 0x00, 0x11, 16, 8, 0, 0xF7};
    static const uchar raw3[15]   = {0xF0, 0x00, 0x02, 0x0B, 0x00, 0x00, 0x03, 0x00, 0x05, 0x00, 0x12, 3, 2, 0, 0xF7};
    static const uchar raw0[15]   = {0xF0, 0x00, 0x02, 0x0B, 0x00, 0x00, 0x03, 0x00, 0x05, 0x00, 0x13, 0, 0, 0, 0xF7};
    uchar out[15];
    // Exact anchor points on PRIME 4+ gamma=3.5 LEDs
    static const struct { int pct; uchar r127; uchar r16; } anchors[] = {
        {100, 127, 16}, {80, 56, 10}, {60, 24, 6}, {40, 10, 3}, {20, 3, 2}, {10, 2, 2}
    };
    for (unsigned i = 0; i < sizeof anchors / sizeof *anchors; i++) {
        led_scaled_sysex(raw127, 15, 11, anchors[i].pct, out);
        assert(out[11] == anchors[i].r127 && out[13] == 0);
        if (anchors[i].pct < 100) assert(out[12] >= 1 && out[12] <= out[11]); // hue preserved
        led_scaled_sysex(raw16, 15, 11, anchors[i].pct, out);
        assert(out[11] == anchors[i].r16 && out[13] == 0);
    }
    // Monotonicity across every integer percentage 10..100, and distinct 0/dim/active bands
    uchar prev127 = 0, prev16 = 0;
    for (int pct = 10; pct <= 100; pct++) {
        led_scaled_sysex(raw127, 15, 11, pct, out);
        assert(out[11] >= 2 && out[11] >= prev127);
        prev127 = out[11];
        led_scaled_sysex(raw16, 15, 11, pct, out);
        assert(out[11] >= 2 && out[11] >= prev16);
        prev16 = out[11];
        led_scaled_sysex(raw3, 15, 11, pct, out);
        assert(out[11] == (pct == 100 ? 3 : 1)); // dim never becomes 0
        led_scaled_sysex(raw0, 15, 11, pct, out);
        assert(out[11] == 0 && out[12] == 0 && out[13] == 0);
    }

    // 2. Startup sync read before first snd_seq_event_output_direct
    const char *saved_settings = four_deck_settings;
    char settings[sizeof dir + 32];
    snprintf(settings, sizeof settings, "%s/led-init.conf", dir);
    write_file(settings, "led_brightness=40\n");
    four_deck_settings = settings;
    __atomic_store_n(&led_init_done, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&led_pct, 100, __ATOMIC_RELEASE);
    __atomic_store_n(&led_gen, 0, __ATOMIC_RELEASE);
    memset(led_seen, 0, sizeof led_seen);
    memset(led_slots, 0, sizeof led_slots);
    void *saved_direct = seq_direct_cache, *saved_close = seq_close_cache;
    __atomic_store_n(&seq_direct_cache, (void *)fake_seq_direct, __ATOMIC_RELEASE);
    __atomic_store_n(&seq_close_cache, (void *)fake_seq_close, __ATOMIC_RELEASE);
    hook_test_engine = 1;
    use_conf("");

    uchar ev[SEQ_EV_SIZE] __attribute__((aligned(8)));
    memset(ev, 0, sizeof ev);
    ev[0] = SEQ_SYSEX;
    ev[1] = 0x04;
    struct sc_seq_ext ext = {15, (void *)raw127};
    memcpy(ev + 16, &ext, sizeof ext);
    fake_seq_calls = 0;
    void *h0 = (void *)(uintptr_t)0x1000;
    assert(snd_seq_event_output_direct(h0, ev) == 0);
    assert(__atomic_load_n(&led_init_done, __ATOMIC_ACQUIRE) == 1);
    assert(__atomic_load_n(&led_pct, __ATOMIC_ACQUIRE) == 40);
    assert(fake_seq_last_rgb[0] == 10); // 40% applied on VERY FIRST send (no boot race!)

    // 3. snd_seq_close clears led_seen[] and led_slots[][] so handle reuse works cleanly
    led_replay(80);
    assert(snd_seq_event_output_direct(h0, ev) == 0); // catches up + sends
    assert(fake_seq_last_rgb[0] == 56);
    assert(snd_seq_close(h0) == 0);
    for (int k = 0; k < LED_SEEN_CAP; k++) assert(led_seen[k].handle != h0);
    assert(led_slots[0][0x10].handle == NULL && led_slots[0][0x10].len == 0);

    // 4. >8 handles (40 distinct handles) exceed old 8-slot limit and exercise 32-slot table + eviction
    led_replay(60);
    for (uintptr_t i = 0; i < 40; i++) {
        void *hi = (void *)(uintptr_t)(0x2000 + i * 16);
        int before = fake_seq_calls;
        assert(snd_seq_event_output_direct(hi, ev) == 0);
        assert(fake_seq_calls == before + 1 && fake_seq_last_rgb[0] == 24);
    }
    // Change brightness again: every handle (even beyond 32) replays its cached LEDs cleanly
    led_replay(20);
    void *h39 = (void *)(uintptr_t)(0x2000 + 39 * 16);
    int before = fake_seq_calls;
    assert(snd_seq_event_output_direct(h39, ev) == 0);
    assert(fake_seq_calls >= before + 2 && fake_seq_last_rgb[0] == 3);
    for (uintptr_t i = 0; i < 40; i++) assert(snd_seq_close((void *)(uintptr_t)(0x2000 + i * 16)) == 0);

    // 5. TOCTOU guard: led_read_initial_settings() must never clobber a newer led_replay() once led_init_done == 1.
    led_replay(80);
    led_read_initial_settings(); // settings still has led_brightness=40
    assert(__atomic_load_n(&led_pct, __ATOMIC_ACQUIRE) == 80);

    // 6. Unified 10..100 clamp in lim_poll_once(): out-of-range values clamp instead of reverting to 100.
    write_file(settings, "led_brightness=5\n");
    lim_poll_once();
    assert(__atomic_load_n(&led_pct, __ATOMIC_ACQUIRE) == 10);
    write_file(settings, "led_brightness=150\n");
    lim_poll_once();
    assert(__atomic_load_n(&led_pct, __ATOMIC_ACQUIRE) == 100);

    __atomic_store_n(&seq_direct_cache, saved_direct, __ATOMIC_RELEASE);
    __atomic_store_n(&seq_close_cache, saved_close, __ATOMIC_RELEASE);
    hook_test_engine = 0;
    unlink(settings);
    four_deck_settings = saved_settings;
    puts("Pad LED Brightness fixes (startup sync, TOCTOU guard, 10..100 clamp, snd_seq_close, >32 handles, smooth curve): PASS");
}

static void read_text_file(const char *path, char *buf, size_t cap) {
    FILE *f = fopen(path, "r");
    assert(f);
    size_t n = fread(buf, 1, cap - 1, f);
    buf[n] = 0;
    fclose(f);
}

// Addendum #2 (#38) + R2 P1 #4: Non-RT malloc_trim(0) reclamation via trim-request + opt-in auto_gc=1
// gated strictly on !audio_busy, plus lock-free audio-activity heartbeat file for mem_reclaim.go.
static void test_non_rt_malloc_trim(void) {
    const char *saved_trim = trim_request_path;
    const char *saved_act = audio_activity_path;
    const char *saved_settings = four_deck_settings;
    void *saved_orig = dsp_originals[DSP_MASTER];
    char tpath[sizeof dir + 32], apath[sizeof dir + 32], spath[sizeof dir + 32];
    snprintf(tpath, sizeof tpath, "%s/trim-request", dir);
    snprintf(apath, sizeof apath, "%s/audio-activity", dir);
    snprintf(spath, sizeof spath, "%s/auto-gc.conf", dir);
    trim_request_path = tpath;
    audio_activity_path = apath;
    four_deck_settings = spath;
    dsp_originals[DSP_MASTER] = (void *)noop_master_cb;

    // Reset audio-activity & trim state (earlier tests may have called hook_master_output).
    unlink(apath);
    trim_last_ms = 0;
    trim_baseline_ms = 0;
    trim_last_stat_ms = 0;
    trim_prev_valid = 0;
    trim_last_path[0] = 0;
    __atomic_store_n(&sc_audio_activity_seq, 0u, __ATOMIC_RELEASE);
    __atomic_store_n(&sc_master_audio_observed, 0, __ATOMIC_RELEASE);
    audio_activity_last_seq = 0;
    last_audio_active_mono_ms = 0;
    audio_activity_pub_valid = 0;
    audio_activity_pub_busy = 0;
    audio_activity_pub_mono_ms = 0;
    audio_activity_last_path[0] = 0;
    __atomic_store_n(&trim_call_count, 0u, __ATOMIC_RELEASE);

    // Default auto_gc_enabled is 0 (opt-in only), and missing auto_gc= in settings.conf keeps it 0.
    assert(__atomic_load_n(&auto_gc_enabled, __ATOMIC_RELAXED) == 0);
    write_file(spath, "led_brightness=100\n");
    lim_poll_once();
    assert(__atomic_load_n(&auto_gc_enabled, __ATOMIC_RELAXED) == 0);
    write_file(spath, "led_brightness=100\nauto_gc=1\n");
    lim_poll_once();
    assert(__atomic_load_n(&auto_gc_enabled, __ATOMIC_RELAXED) == 1);
    trim_baseline_ms = 0;
    trim_last_ms = 0;
    trim_last_stat_ms = 0;
    trim_prev_valid = 0;
    __atomic_store_n(&trim_call_count, 0u, __ATOMIC_RELEASE);

    // Before hook_master_output has ever been observed, audio-activity is NOT published (fail-closed).
    assert(audio_activity_publish_at(1000ULL, 0) == 0);
    assert(access(apath, F_OK) != 0);

    // Silent master callback sets sc_master_audio_observed without bumping sc_audio_activity_seq -> busy=0.
    float sl[64] = {0}, sr[64] = {0};
    sl[0] = 5e-4f;
    sr[0] = -5e-4f;
    float *souts[2] = {sl, sr};
    hook_master_output(NULL, NULL, 0, NULL, 2, souts, 64);
    assert(__atomic_load_n(&sc_master_audio_observed, __ATOMIC_RELAXED) == 1);
    assert(__atomic_load_n(&sc_audio_activity_seq, __ATOMIC_RELAXED) == 0u);
    assert(audio_activity_update(1000ULL) == 0);
    assert(audio_activity_publish_at(1000ULL, 0) == 1);
    char abuf[32];
    read_text_file(apath, abuf, sizeof abuf);
    assert(strcmp(abuf, "busy=0\n") == 0);
    // Heartbeat throttled until +4000ms when state is unchanged.
    assert(audio_activity_publish_at(4999ULL, 0) == 0);
    assert(audio_activity_publish_at(5000ULL, 0) == 1);

    // No trim-request file yet at t=1000ms -> sets baseline, no trim.
    assert(trim_check_at(1000ULL, 1) == 0);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 0u);

    // Explicit trim-request at t=2000ms -> trims immediately.
    write_file(tpath, "1\n");
    assert(trim_check_at(2000ULL, 1) == 1);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 1u);

    // Second request within 30s (t=12000ms) -> rate-limited, no trim.
    write_file(tpath, "22\n");
    assert(trim_check_at(12000ULL, 1) == 0);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 1u);

    // Request after 30s (t=33000ms) -> trims again.
    write_file(tpath, "333\n");
    assert(trim_check_at(33000ULL, 1) == 1);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 2u);

    // Active audio (|x| > 1e-3f) marks audio_busy=1, publishes busy=1 immediately, and BLOCKS
    // periodic auto_gc=1 malloc_trim(0) even past +300s!
    sl[10] = 0.05f;
    hook_master_output(NULL, NULL, 0, NULL, 2, souts, 64);
    assert(__atomic_load_n(&sc_audio_activity_seq, __ATOMIC_RELAXED) == 1u);
    assert(audio_activity_update(332000ULL) == 1);
    assert(audio_activity_publish_at(332000ULL, 1) == 1);
    read_text_file(apath, abuf, sizeof abuf);
    assert(strcmp(abuf, "busy=1\n") == 0);
    // At t=333000ms (+300s since last trim, only 1s since audio active) -> BLOCKED!
    assert(trim_check_at(333000ULL, 0) == 0);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 2u);
    // At t=336999ms (4999ms since audio active) -> still busy, still BLOCKED!
    assert(trim_check_at(336999ULL, 0) == 0);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 2u);
    // At t=337000ms (5000ms since last audio active) -> idle! Publishes busy=0 and runs periodic auto_gc!
    assert(audio_activity_update(337000ULL) == 0);
    assert(audio_activity_publish_at(337000ULL, 0) == 1);
    read_text_file(apath, abuf, sizeof abuf);
    assert(strcmp(abuf, "busy=0\n") == 0);
    assert(trim_check_at(337000ULL, 0) == 1);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 3u);

    // auto_gc=0 disables periodic 300s trim while explicit trim-request still works.
    __atomic_store_n(&auto_gc_enabled, 0, __ATOMIC_RELEASE);
    assert(trim_check_at(900000ULL, 0) == 0);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 3u);
    write_file(tpath, "4444\n");
    assert(trim_check_at(900001ULL, 1) == 1);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 4u);

    unlink(tpath);
    unlink(apath);
    unlink(spath);
    __atomic_store_n(&auto_gc_enabled, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&sc_master_audio_observed, 0, __ATOMIC_RELEASE);
    trim_request_path = saved_trim;
    audio_activity_path = saved_act;
    four_deck_settings = saved_settings;
    dsp_originals[DSP_MASTER] = saved_orig;
    puts("non-RT malloc_trim(0) opt-in auto_gc + audio-activity !busy gate + atomic heartbeat: PASS");
}

static uint64_t ntp_test_mono;
static int64_t ntp_test_wall;
static uint64_t ntp_get_mono(void) { return ntp_test_mono; }
static int64_t ntp_get_wall(void) { return ntp_test_wall; }

// R2 P0 #2 + P2 #10: Sticky signed NTP jump window in fx_selector_poll_mode (uncapped forward +2h,
// backward -1h, surviving idle check_req==0 ticks, expiring after 5000ms monotonic) and drift-based wall_stepped.
static void test_fx_selector_ntp_jumps_and_wall_stepped(void) {
    const char *saved_cfx_ready = cfx_ready_path;
    const char *saved_px_ready = px_ready_path;
    const char *saved_px_req = px_req_path;
    const char *saved_px_ack = px_ack_path;
    int saved_cfx_inst = __atomic_load_n(&cfx_installed, __ATOMIC_RELAXED);
    int saved_px_supp = __atomic_load_n(&fx_selector_supported, __ATOMIC_RELAXED);

    char cfx_r[sizeof dir + 32], px_r[sizeof dir + 32], px_q[sizeof dir + 32], px_a[sizeof dir + 32];
    snprintf(cfx_r, sizeof cfx_r, "%s/cfx.ready", dir);
    snprintf(px_r, sizeof px_r, "%s/px.ready", dir);
    snprintf(px_q, sizeof px_q, "%s/fx-selector.request", dir);
    snprintf(px_a, sizeof px_a, "%s/fx-selector.ack", dir);

    assert(sc_pfx_routes_init());
    cfx_ready_path = cfx_r;
    px_ready_path = px_r;
    px_req_path = px_q;
    px_ack_path = px_a;
    __atomic_store_n(&cfx_installed, 1, __ATOMIC_RELAXED);
    __atomic_store_n(&fx_selector_supported, 1, __ATOMIC_RELAXED);
    memset(&cfx_ready_state, 0, sizeof cfx_ready_state);
    memset(&px_ready_state, 0, sizeof px_ready_state);
    px_last_request = 0;
    px_prev_mono_ms = 0;
    px_prev_wall_ms = 0;
    wall_jump_until_mono = 0;
    wall_jump_delta_ms = 0;
    hook_test_mono_ms = ntp_get_mono;
    hook_test_wall_ms = ntp_get_wall;

    // 1. Prime baselines at mono=10000, wall=1000000000.
    ntp_test_mono = 10000ULL;
    ntp_test_wall = 1000000000LL;
    cfx_poll();
    fx_selector_poll_mode(0);
    assert(cfx_ready_state.written == 1 && cfx_ready_state.hb_ms == 10000ULL);
    assert(px_ready_state.written == 1 && px_ready_state.hb_ms == 10000ULL);

    // 2. Normal 400ms advance (drift == 0) must NOT trigger wall_stepped.
    ntp_test_mono = 10400ULL;
    ntp_test_wall = 1000000400LL;
    cfx_poll();
    fx_selector_poll_mode(0);
    assert(cfx_ready_state.hb_ms == 10000ULL);
    assert(px_ready_state.hb_ms == 10000ULL);

    // 3. Large forward NTP jump (+2h = +7,200,000 ms) with an idle check_req==0 tick BEFORE check_req==1.
    //    Request was generated pre-jump with expires = pre_wall + 2000.
    char req[128], ack[128];
    unsigned long long pre_exp_fwd = (unsigned long long)(1000000400LL + 2000LL);
    snprintf(req, sizeof req, "1 2 101 %u %u %llu\n", 0x35800000u, 0x36000000u, pre_exp_fwd);
    write_file(px_q, req);
    ntp_test_mono = 10500ULL;
    ntp_test_wall = 1000000500LL + 7200000LL; // +2h jump!
    cfx_poll();
    assert(cfx_ready_state.hb_ms == 10500ULL); // wall_stepped triggered immediately (< 850ms mono)!
    fx_selector_poll_mode(0); // idle tick observes jump & arms sticky 5000ms monotonic window
    assert(px_ready_state.hb_ms == 10500ULL); // wall_stepped triggered immediately!
    assert(access(px_a, F_OK) != 0);          // check_req==0 did not consume request yet

    // Next tick: check_req==1 arrives 200ms later (dwall - dmono == 0 on THIS tick!).
    ntp_test_mono = 10700ULL;
    ntp_test_wall = 1000000700LL + 7200000LL;
    fx_selector_poll_mode(1);
    assert(px_last_request == 101ULL);
    read_text_file(px_a, ack, sizeof ack);
    assert(strncmp(ack, "1 2 101 ", 8) == 0);
    unlink(px_a);

    // Post-jump request (using new wall clock) also accepted while sticky window is armed!
    unsigned long long post_exp_fwd = (unsigned long long)(ntp_test_wall + 2000LL);
    snprintf(req, sizeof req, "1 3 102 %u %u %llu\n", 0x35800000u, 0x36000000u, post_exp_fwd);
    write_file(px_q, req);
    ntp_test_mono = 10800ULL;
    ntp_test_wall += 100LL;
    fx_selector_poll_mode(1);
    assert(px_last_request == 102ULL);
    unlink(px_a);

    // Once the 5000ms monotonic window expires (mono=15500 >= 10500+5000), a stale pre-jump request is rejected.
    snprintf(req, sizeof req, "1 4 103 %u %u %llu\n", 0x35800000u, 0x36000000u, pre_exp_fwd);
    write_file(px_q, req);
    ntp_test_mono = 15600ULL;
    ntp_test_wall += 4800LL;
    fx_selector_poll_mode(1);
    assert(px_last_request == 102ULL);
    assert(access(px_a, F_OK) != 0);

    // 4. Large backward NTP jump (-1h = -3,600,000 ms) with an idle check_req==0 tick BEFORE check_req==1.
    unsigned long long pre_exp_bwd = (unsigned long long)(ntp_test_wall + 2000LL);
    snprintf(req, sizeof req, "1 1 104 %u %u %llu\n", 0x35800000u, 0x36000000u, pre_exp_bwd);
    write_file(px_q, req);
    ntp_test_mono = 15700ULL;
    ntp_test_wall = ntp_test_wall + 100LL - 3600000LL; // -1h jump!
    cfx_poll();
    assert(cfx_ready_state.hb_ms == 15700ULL); // backward drift (-3.6M < -500) triggers wall_stepped!
    fx_selector_poll_mode(0);                  // idle tick arms sticky backward jump window
    assert(px_ready_state.hb_ms == 15700ULL);
    assert(access(px_a, F_OK) != 0);

    ntp_test_mono = 15900ULL;
    ntp_test_wall += 200LL;
    fx_selector_poll_mode(1);
    assert(px_last_request == 104ULL);
    read_text_file(px_a, ack, sizeof ack);
    assert(strncmp(ack, "1 1 104 ", 8) == 0);

    // 5. Small negative drift (-600ms < -500ms) after 100ms mono triggers wall_stepped (old code missed > -1000ms!).
    ntp_test_mono = 16000ULL;
    ntp_test_wall = ntp_test_wall + 100LL - 600LL;
    cfx_poll();
    assert(cfx_ready_state.hb_ms == 16000ULL);

    hook_test_mono_ms = NULL;
    hook_test_wall_ms = NULL;
    unlink(cfx_r);
    unlink(px_r);
    unlink(px_q);
    unlink(px_a);
    cfx_ready_path = saved_cfx_ready;
    px_ready_path = saved_px_ready;
    px_req_path = saved_px_req;
    px_ack_path = saved_px_ack;
    __atomic_store_n(&cfx_installed, saved_cfx_inst, __ATOMIC_RELAXED);
    __atomic_store_n(&fx_selector_supported, saved_px_supp, __ATOMIC_RELAXED);
    memset(&cfx_ready_state, 0, sizeof cfx_ready_state);
    memset(&px_ready_state, 0, sizeof px_ready_state);
    px_prev_mono_ms = 0;
    px_prev_wall_ms = 0;
    wall_jump_until_mono = 0;
    wall_jump_delta_ms = 0;
    puts("fx_selector_poll_mode sticky NTP jump (+2h/-1h + idle check_req==0) & wall_stepped drift: PASS");
}

// PRIME 4+ internal 2.5" SATA bay (ff500000.usb / port 1-1.4 / JMicron JMS578 152d:0578)
// enables SQLite mmap_size > 0 while external USB sticks remain mmap_size = 0.
static void test_p4p_sata_sqlite_mmap(void) {
    char root[sizeof dir + 32], sys[sizeof dir + 32];
    snprintf(root, sizeof root, "%s/fsroot", dir);
    snprintf(sys, sizeof sys, "%s/sysroot", dir);
    assert(mkdir(root, 0755) == 0 && mkdir(sys, 0755) == 0);
    char media_dir[PATH_MAX], ssd_dir[PATH_MAX], db_path[PATH_MAX];
    snprintf(media_dir, sizeof media_dir, "%s/media", root);
    snprintf(ssd_dir, sizeof ssd_dir, "%s/media/MY_SSD", root);
    snprintf(db_path, sizeof db_path, "%s/media/MY_SSD/m.db", root);
    assert(mkdir(media_dir, 0755) == 0 && mkdir(ssd_dir, 0755) == 0);
    write_file(db_path, "sqlite");

    // Build mock sysfs tree for:
    // 8:1 -> internal SATA bay (ff500000.usb/usb1/1-1/1-1.4/.../block/sda/sda1, removable=0, 152d:0578)
    // 8:17 -> external USB stick on another port (ff500000.usb/usb1/1-1/1-1.2/.../block/sdb/sdb1, removable=1)
    // 8:33 -> external USB-SATA dock on another host (ff540000.usb/usb2/2-1/.../block/sdc/sdc1, removable=0, 152d:0578)
    // 8:49 -> external USB-SATA JMS578 enclosure on ff500000.usb/usb1/1-1/1-1.2 (removable=0, 152d:0578)
    char p[PATH_MAX];
    const char *dirs[] = {
        "dev", "dev/block",
        "devices", "devices/platform",
        "devices/platform/ff500000.usb", "devices/platform/ff500000.usb/usb1",
        "devices/platform/ff500000.usb/usb1/1-1",
        "devices/platform/ff500000.usb/usb1/1-1/1-1.4",
        "devices/platform/ff500000.usb/usb1/1-1/1-1.4/block",
        "devices/platform/ff500000.usb/usb1/1-1/1-1.4/block/sda",
        "devices/platform/ff500000.usb/usb1/1-1/1-1.4/block/sda/sda1",
        "devices/platform/ff500000.usb/usb1/1-1/1-1.2",
        "devices/platform/ff500000.usb/usb1/1-1/1-1.2/block",
        "devices/platform/ff500000.usb/usb1/1-1/1-1.2/block/sdb",
        "devices/platform/ff500000.usb/usb1/1-1/1-1.2/block/sdb/sdb1",
        "devices/platform/ff500000.usb/usb1/1-1/1-1.2/block/sdd",
        "devices/platform/ff500000.usb/usb1/1-1/1-1.2/block/sdd/sdd1",
        "devices/platform/ff540000.usb", "devices/platform/ff540000.usb/usb2",
        "devices/platform/ff540000.usb/usb2/2-1",
        "devices/platform/ff540000.usb/usb2/2-1/block",
        "devices/platform/ff540000.usb/usb2/2-1/block/sdc",
        "devices/platform/ff540000.usb/usb2/2-1/block/sdc/sdc1",
    };
    for (unsigned i = 0; i < sizeof dirs / sizeof *dirs; i++) {
        snprintf(p, sizeof p, "%s/%s", sys, dirs[i]);
        assert(mkdir(p, 0755) == 0);
    }
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.4/idVendor", sys); write_file(p, "152d\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.4/idProduct", sys); write_file(p, "0578\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.4/block/sda/removable", sys); write_file(p, "0\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.4/block/sda/sda1/partition", sys); write_file(p, "1\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.2/block/sdb/removable", sys); write_file(p, "1\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.2/block/sdb/sdb1/partition", sys); write_file(p, "1\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.2/block/sdd/removable", sys); write_file(p, "0\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.2/block/sdd/sdd1/partition", sys); write_file(p, "1\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff540000.usb/usb2/2-1/idVendor", sys); write_file(p, "152d\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff540000.usb/usb2/2-1/idProduct", sys); write_file(p, "0578\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff540000.usb/usb2/2-1/block/sdc/removable", sys); write_file(p, "0\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff540000.usb/usb2/2-1/block/sdc/sdc1/partition", sys); write_file(p, "1\n");

    char target[PATH_MAX], linkp[PATH_MAX];
    snprintf(target, sizeof target, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.4/block/sda/sda1", sys);
    snprintf(linkp, sizeof linkp, "%s/dev/block/8:1", sys);
    assert(symlink(target, linkp) == 0);
    snprintf(target, sizeof target, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.2/block/sdb/sdb1", sys);
    snprintf(linkp, sizeof linkp, "%s/dev/block/8:17", sys);
    assert(symlink(target, linkp) == 0);
    snprintf(target, sizeof target, "%s/devices/platform/ff540000.usb/usb2/2-1/block/sdc/sdc1", sys);
    snprintf(linkp, sizeof linkp, "%s/dev/block/8:33", sys);
    assert(symlink(target, linkp) == 0);
    snprintf(target, sizeof target, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.2/block/sdd/sdd1", sys);
    snprintf(linkp, sizeof linkp, "%s/dev/block/8:49", sys);
    assert(symlink(target, linkp) == 0);

    sqlite_internal_root_override = root;
    sqlite_sys_root_override = sys;
    sqlite_test_dev_override_set = 1;
    // Internal SATA bay: ALLOWED!
    sqlite_test_dev_major = 8; sqlite_test_dev_minor = 1;
    assert(sqlite_is_verified_internal_path(db_path) == 1);
    // External USB stick on another port: REJECTED!
    sqlite_test_dev_major = 8; sqlite_test_dev_minor = 17;
    assert(sqlite_is_verified_internal_path(db_path) == 0);
    // External USB-SATA dock on another USB host: REJECTED!
    sqlite_test_dev_major = 8; sqlite_test_dev_minor = 33;
    assert(sqlite_is_verified_internal_path(db_path) == 0);
    // External removable=0 JMS578 (152d:0578) enclosure on ff500000.usb/usb1/1-1/1-1.2: REJECTED!
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.2/idVendor", sys); write_file(p, "152d\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.2/idProduct", sys); write_file(p, "0578\n");
    sqlite_test_dev_major = 8; sqlite_test_dev_minor = 49;
    assert(sqlite_is_verified_internal_path(db_path) == 0);
    // Non-JMS578 removable=0 device on port 1-1.4: REJECTED!
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.4/idVendor", sys); write_file(p, "0781\n");
    snprintf(p, sizeof p, "%s/devices/platform/ff500000.usb/usb1/1-1/1-1.4/idProduct", sys); write_file(p, "5583\n");
    sqlite_test_dev_major = 8; sqlite_test_dev_minor = 1;
    assert(sqlite_is_verified_internal_path(db_path) == 0);

    sqlite_test_dev_override_set = 0;
    sqlite_internal_root_override = NULL;
    sqlite_sys_root_override = NULL;
    // Clean up mock trees
    char rmcmd[PATH_MAX + 32];
    snprintf(rmcmd, sizeof rmcmd, "rm -rf '%s' '%s'", root, sys);
    assert(system(rmcmd) == 0);
    puts("PRIME 4+ internal 2.5\" SATA bay SQLite mmap_size allowlist + USB reject: PASS");
}

static const uint32_t *config_code(size_t page) {
    // prepare_config reads only the two literal words at config_r2 / config_r3.
    size_t span = ((size_t)build->config_r3 + 8 + page - 1) / page * page;
    uchar *m = mmap(NULL, span, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(m != MAP_FAILED);
    prepare_config((uintptr_t)m, page);
    munmap(m, span);
    return (const uint32_t *)(uintptr_t)config_jump[1];
}

static void test_config_lines(void) {
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    const struct engine_build *saved = build;
    build = &engine_builds[0];
    assert(!strcmp(build->name, "5.4.0-sclive4"));
    const uint32_t nop = 0xe320f000;
    use_conf(NULL);
    const uint32_t *code = config_code(page);
    assert(code[1] != nop && code[2] != nop && code[3] != nop && code[4] != nop); // stems, bluetooth
    assert(code[6] == 0xe5c02054);                  // #152 stems-eq
    assert(code[8] != nop);                         // disableHfsPlus = 0
    assert(code[15] == nop && code[16] == nop);     // zoom30 off in this build
    assert(code[17] == 0xe5d0212e);                 // #166 sweep-fx
    assert(code[26] == 0xe5d0212e && code[29] == 0x15c0212d); // NH Touch FX board limit clear
    use_conf("stems bluetooth filesystems stems-eq sweep-fx");
    code = config_code(page);
    for (unsigned i = 1; i <= 8; i++) if (i != 7) assert(code[i] == nop);
    assert(code[7] == 0xe3a02000);                  // mov r2,#0 stays, nothing stores it
    for (unsigned i = 9; i <= 23; i++) assert(code[i] == nop);
    assert(code[24] == nop && code[25] == nop);    // no Bluetooth output site on this build
    for (unsigned i = 26; i <= 29; i++) assert(code[i] == nop); // Touch FX remains stock when sweep-fx is off
    assert(code[30] == 0xe59f2004 && code[32] == 0xe59ff004); // displaced loads and return remain
    use_conf(NULL);
    build = saved;
    puts("getConfig & Feature trampoline (Stems + OutputEQ) keep Engine's values for switched-off features: PASS");
}

static void test_runtime_hooks(void) {
    hook_test_engine = 1;
    use_conf(NULL);
    assert(analytics_db("/data/x/analytics/posthog.db") && crashpad("/usr/Engine/crashpad_handler"));
    struct addrinfo *res = (void *)1;
    assert(getaddrinfo("autoupdate.airmusictech.com", "443", NULL, &res) == EAI_NONAME && !res);
    use_conf("telemetry-block");
    assert(!analytics_db("/data/x/analytics/posthog.db") && !crashpad("/usr/Engine/crashpad_handler"));
    char mapped[PATH_MAX];
    const char *events = "/data/x/analytics/events.db";
    assert(volatile_path(AT_FDCWD, events, mapped) == events); // no redirect into /tmp
    use_conf(NULL);
    hook_test_engine = 0;
    puts("telemetry-block and vendor-update-block gate their runtime hooks: PASS");
}

static void read_state(char *text, size_t size) {
    FILE *f = fopen(state, "r");
    assert(f);
    size_t n = fread(text, 1, size - 1, f);
    fclose(f);
    text[n] = 0;
}

static void test_publish(void) {
    char text[256], want[256], tmp[sizeof state + 8];
    hf_state_path = state;
    use_conf("stems\n");
    hf_publish();
    read_state(text, sizeof text);
    snprintf(want, sizeof want, "pid=%d\nbuild=zoom30\noff=stems,zoom30\non=shadow-paused-follow\n", (int)getpid());
    assert(!strcmp(text, want));
    snprintf(tmp, sizeof tmp, "%s.tmp", state);
    assert(access(tmp, F_OK) != 0);
    use_conf(NULL);
    hf_publish();
    read_state(text, sizeof text);
    snprintf(want, sizeof want, "pid=%d\nbuild=zoom30\noff=zoom30\non=shadow-paused-follow\n", (int)getpid());
    assert(!strcmp(text, want));
    hf_runtime_off(HF_SHADOW_PAUSED_FOLLOW);
    assert(!hf_on(HF_SHADOW_PAUSED_FOLLOW) && hf_on(HF_STEMS));
    hf_publish();
    read_state(text, sizeof text);
    snprintf(want, sizeof want, "pid=%d\nbuild=zoom30,shadow-paused-follow\noff=zoom30,shadow-paused-follow\n", (int)getpid());
    assert(!strcmp(text, want));
    use_conf(NULL);
    assert(hf_on(HF_SHADOW_PAUSED_FOLLOW));
    hf_await(HF_SHADOW_PAUSED_FOLLOW);
    hf_publish();
    read_state(text, sizeof text);
    snprintf(want, sizeof want, "pid=%d\nbuild=zoom30\noff=zoom30\n", (int)getpid());
    assert(!strcmp(text, want) && hf_on(HF_SHADOW_PAUSED_FOLLOW));
    hf_proven(HF_SHADOW_PAUSED_FOLLOW);
    read_state(text, sizeof text);
    snprintf(want, sizeof want, "pid=%d\nbuild=zoom30\noff=zoom30\non=shadow-paused-follow\n", (int)getpid());
    assert(!strcmp(text, want));
    unlink(state);
    hf_proven(HF_SHADOW_PAUSED_FOLLOW); // only the first time publishes
    assert(access(state, F_OK) != 0);
    puts("the running Engine's feature state is published whole for stream-sync: PASS");
}

static void test_ui_poll_without_dsp(void) {
    static char settings[sizeof dir + 32];
    snprintf(settings, sizeof settings, "%s/settings.conf", dir);
    write_file(settings, "led_brightness=37\n");
    four_deck_settings = settings;
    use_conf("dsp-guards");
    start_feature_workers(0);
    for (unsigned i = 0; i < 150 && __atomic_load_n(&led_pct, __ATOMIC_RELAXED) != 37; i++) usleep(10000);
    assert(__atomic_load_n(&led_pct, __ATOMIC_RELAXED) == 37);
    unlink(settings);
    puts("UI LED brightness still follows settings with DSP guards off: PASS");
}

static void test_perf_modes(void) {
    char pset[sizeof dir + 32], leg[sizeof dir + 32];
    snprintf(pset, sizeof pset, "%s/perf-settings.conf", dir);
    snprintf(leg, sizeof leg, "%s/paused.json", dir);
    hf_perf_settings_path = pset;
    hf_legacy_club_path = leg;

    // Default (no files): Standard
    unlink(pset); unlink(leg);
    use_conf(NULL);
    assert(hf_perf_mode_get() == HF_PERF_STANDARD);
    assert(hf_on(HF_GATEWAY) && hf_on(HF_FOUR_DECK) && hf_on(HF_BLUETOOTH));

    // Legacy paused.json migrates to Club when settings.conf lacks performance_mode=
    write_file(leg, "{\"active\":true,\"phase\":\"active\"}\n");
    write_file(pset, "lang=en\n");
    use_conf(NULL);
    assert(hf_perf_mode_get() == HF_PERF_CLUB);
    assert(!hf_on(HF_GATEWAY) && !hf_on(HF_STEMS) && !hf_on(HF_DEEMIXD));
    assert(hf_on(HF_FOUR_DECK) && hf_on(HF_BLUETOOTH) && hf_on(HF_DRIVE_PROTECT));

    // Explicit performance_mode=standard overrides legacy paused.json
    write_file(pset, "lang=en\nperformance_mode=standard\n");
    use_conf(NULL);
    assert(hf_perf_mode_get() == HF_PERF_STANDARD);
    assert(hf_on(HF_GATEWAY) && hf_on(HF_STEMS));

    // Minimal disables visual/extra hook features, keeps essential fixes
    write_file(pset, "performance_mode=minimal\n");
    use_conf(NULL);
    assert(hf_perf_mode_get() == HF_PERF_MINIMAL);
    assert(!hf_on(HF_GATEWAY) && !hf_on(HF_FOUR_DECK) && !hf_on(HF_TRACK_GAIN) && !hf_on(HF_STEMS_EQ));
    assert(hf_on(HF_BLUETOOTH) && hf_on(HF_UI_PACKS) && hf_on(HF_DRIVE_PROTECT) && hf_on(HF_DSP_GUARDS));
    assert(minimal_skip_qml("/Skins/Embedded/Views/Common/Waveform/Waveform.qml"));
    assert(minimal_skip_qml("/Skins/Embedded/Views/ControlCenter/Tabs/ControlCenterTab.qml"));
    assert(!minimal_skip_qml("/Skins/Embedded/EmbeddedMain.qml"));
    assert(!minimal_skip_qml("/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/DeviceTabContent.qml"));

    // Ultra disables non-essential features while preserving essential EngineX fixes
    write_file(pset, "performance_mode=ultra\n");
    use_conf(NULL);
    assert(hf_perf_mode_get() == HF_PERF_ULTRA);
    assert(!hf_on(HF_GATEWAY) && !hf_on(HF_FOUR_DECK) && !hf_on(HF_BLUETOOTH) && !hf_on(HF_SWEEP_FX) && !hf_on(HF_PHONO_OUT));
    assert(hf_on(HF_UI_PACKS) && hf_on(HF_DRIVE_PROTECT) && hf_on(HF_FILESYSTEMS) && hf_on(HF_DSP_GUARDS) &&
           hf_on(HF_ALSA_TIMESTAMP) && hf_on(HF_SQLITE_TUNING) && hf_on(HF_THREAD_TUNING) &&
           hf_on(HF_TELEMETRY_BLOCK) && hf_on(HF_VENDOR_UPDATE_BLOCK) && hf_on(HF_LINK_TCP) && hf_on(HF_RB_BRIDGE));

    unlink(pset); unlink(leg);
    hf_perf_settings_path = HOOK_PERF_SETTINGS_PATH;
    hf_legacy_club_path = HOOK_LEGACY_CLUB_PATH;
    use_conf(NULL);
    puts("performance mode hook gating (Standard/Club/Minimal/Ultra + legacy migration): PASS");
}

int main(void) {
    assert(mkdtemp(dir));
    snprintf(conf, sizeof conf, "%s/hook-disable.conf", dir);
    snprintf(board, sizeof board, "%s/product-code", dir);
    snprintf(state, sizeof state, "%s/hook-features", dir);
    write_file(board, "JC11S");
    product_code_path = board;
    test_parse();
    test_masks();
    test_perf_modes();
    test_edits_skip();
    test_config_lines();
    test_reverb_tail_switch();
    test_instant_double_switch();
    test_link_clock_switch();
    test_legacy_hifi_setting_ignored();
    test_led_brightness_fixes();
    test_non_rt_malloc_trim();
    test_fx_selector_ntp_jumps_and_wall_stepped();
    test_p4p_sata_sqlite_mmap();
    test_pinyin_search_switch();
    test_runtime_hooks();
    test_publish();
    test_concurrent_runtime_off_and_publish();
    test_ui_poll_without_dsp();
    unlink(state);
    unlink(conf);
    unlink(board);
    rmdir(dir);
    return 0;
}
