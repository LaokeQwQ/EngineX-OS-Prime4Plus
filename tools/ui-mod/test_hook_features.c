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

    __atomic_store_n(&seq_direct_cache, saved_direct, __ATOMIC_RELEASE);
    __atomic_store_n(&seq_close_cache, saved_close, __ATOMIC_RELEASE);
    hook_test_engine = 0;
    unlink(settings);
    four_deck_settings = saved_settings;
    puts("Pad LED Brightness fixes (startup sync, snd_seq_close, >32 handles, smooth curve): PASS");
}

// Addendum #2 (#38): Non-RT malloc_trim(0) reclamation via trim-request + auto_gc=1.
static void test_non_rt_malloc_trim(void) {
    const char *saved_trim = trim_request_path;
    char tpath[sizeof dir + 32];
    snprintf(tpath, sizeof tpath, "%s/trim-request", dir);
    trim_request_path = tpath;
    trim_last_ms = 0;
    trim_baseline_ms = 0;
    trim_last_stat_ms = 0;
    trim_prev_valid = 0;
    trim_last_path[0] = 0;
    __atomic_store_n(&trim_call_count, 0u, __ATOMIC_RELEASE);
    __atomic_store_n(&auto_gc_enabled, 1, __ATOMIC_RELEASE);

    // No file yet at t=1000ms -> sets baseline, no trim.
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

    // Auto-GC periodic trim at +300s (t=333000ms) with auto_gc=1.
    assert(trim_check_at(332999ULL, 0) == 0);
    assert(trim_check_at(333000ULL, 0) == 1);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 3u);

    // auto_gc=0 disables periodic 300s trim while explicit trim-request still works.
    __atomic_store_n(&auto_gc_enabled, 0, __ATOMIC_RELEASE);
    assert(trim_check_at(900000ULL, 0) == 0);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 3u);
    write_file(tpath, "4444\n");
    assert(trim_check_at(900001ULL, 1) == 1);
    assert(__atomic_load_n(&trim_call_count, __ATOMIC_RELAXED) == 4u);

    unlink(tpath);
    __atomic_store_n(&auto_gc_enabled, 1, __ATOMIC_RELEASE);
    trim_request_path = saved_trim;
    puts("non-RT malloc_trim(0) via trim-request (30s rate limit) + auto_gc (300s): PASS");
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
    assert(code[5] == 0xe5c02054);                  // #152 stems-eq
    assert(code[7] != nop);                         // disableHfsPlus = 0
    assert(code[8] == nop && code[9] == nop);       // zoom30 off in this build
    use_conf("stems bluetooth filesystems stems-eq");
    code = config_code(page);
    for (unsigned i = 1; i <= 7; i++) if (i != 6) assert(code[i] == nop);
    assert(code[6] == 0xe3a02000);                  // mov r2,#0 stays, nothing stores it
    assert(code[8] == nop && code[9] == nop);
    assert(code[10] == nop && code[11] == nop);     // bluetooth off
    assert(code[12] == 0xe59f2004 && code[14] == 0xe59ff004); // the displaced loads and return remain
    use_conf(NULL);
    build = saved;
    puts("getConfig keeps Engine's values for switched-off features, the return path stays: PASS");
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

struct hf_race_arg {
    pthread_barrier_t *bar;
    int role;
};
static void *hf_race_worker(void *p) {
    struct hf_race_arg *a = (struct hf_race_arg *)p;
    pthread_barrier_wait(a->bar);
    if (a->role == 0) {
        for (int i = 0; i < 40; i++) (void)hf_disabled();
    } else if (a->role == 1) {
        hf_runtime_off(HF_SHADOW_PAUSED_FOLLOW);
        hf_publish();
    } else {
        for (int i = 0; i < 8; i++) hf_publish();
    }
    return NULL;
}

static void test_concurrent_runtime_off_and_publish(void) {
    hf_state_path = state;
    write_file(conf, "stems\n");
    hf_path = conf;
    for (int iter = 0; iter < 16; iter++) {
        hf_reload();
        pthread_barrier_t bar;
        assert(pthread_barrier_init(&bar, NULL, 4) == 0);
        struct hf_race_arg args[4] = {{&bar, 0}, {&bar, 1}, {&bar, 2}, {&bar, 2}};
        pthread_t th[4];
        for (int i = 0; i < 4; i++) assert(pthread_create(&th[i], NULL, hf_race_worker, &args[i]) == 0);
        for (int i = 0; i < 4; i++) assert(pthread_join(th[i], NULL) == 0);
        assert(pthread_barrier_destroy(&bar) == 0);
        /* Neither hook-disable.conf nor hf_runtime_off() may be lost across races. */
        assert(!hf_on(HF_STEMS));
        assert(!hf_on(HF_ZOOM30));
        assert(!hf_on(HF_SHADOW_PAUSED_FOLLOW));
        assert(hf_on(HF_GATEWAY));
        hf_publish();
        char text[256];
        read_state(text, sizeof text);
        assert(strstr(text, "build=zoom30,shadow-paused-follow\n") != NULL);
        assert(strstr(text, "off=stems,zoom30,shadow-paused-follow\n") != NULL);
    }
    /* No leftover PID/TID temp files remain in dir. */
    DIR *d = opendir(dir);
    assert(d);
    for (struct dirent *e; (e = readdir(d)) != NULL;)
        assert(strstr(e->d_name, ".tmp.") == NULL);
    closedir(d);
    use_conf(NULL);
    puts("concurrent hf_disabled/hf_runtime_off/hf_publish loses no bits or tmp files: PASS");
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
    test_edits_skip();
    test_config_lines();
    test_reverb_tail_switch();
    test_instant_double_switch();
    test_legacy_hifi_setting_ignored();
    test_led_brightness_fixes();
    test_non_rt_malloc_trim();
    test_p4p_sata_sqlite_mmap();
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
