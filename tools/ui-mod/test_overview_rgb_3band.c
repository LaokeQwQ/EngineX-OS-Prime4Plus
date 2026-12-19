// #480 regression test: RGB -> 3-Band overview preservation, recovery, and read-only fallback.
//
// Native (aarch64 / AZ04):
//   gcc -O2 -Wall -Wextra -o /tmp/test_overview_rgb_3band tools/ui-mod/test_overview_rgb_3band.c -ldl -lpthread
//   /tmp/test_overview_rgb_3band [/path/to/engine-5.4.0-az04]
//
// Cross (armhf / Gen-1 & Gen-2):
//   arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -o /tmp/test_overview_rgb_3band_arm tools/ui-mod/test_overview_rgb_3band.c -ldl -lpthread
//   qemu-arm -L /usr/arm-linux-gnueabihf /tmp/test_overview_rgb_3band_arm [/path/to/engine-5.4.0-gen1] [/path/to/engine-5.4.0-sclive4]
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>

// ---- Part A: OfflineAnalyzer prefs[12]==1 overview completion without touching grid/BPM/key ----

static struct {
    int started;
    int finished;
    int stopped;
    int progress;
    int track;
    int beats;
    int overview;
    int overview_rgb;
    int done;
    double done_bpm;
    int saw_orig_prefs8;
    int saw_orig_prefs12;
} oa_cap;

static void fake_qmeta_activate(void *sender, const void *meta, int signal, void **args) {
    (void)sender;
    (void)meta;
    switch (signal) {
    case OA_FINISHED: oa_cap.finished++; break;
    case OA_STARTED: oa_cap.started++; break;
    case OA_DONE:
        oa_cap.done++;
        oa_cap.done_bpm = (args && args[1]) ? *(const double *)args[1] : 0.0;
        break;
    case OA_STOPPED: oa_cap.stopped++; break;
    case OA_PROGRESS_SIG: oa_cap.progress++; break;
    case OA_TRACK: oa_cap.track++; break;
    case OA_BEATS: oa_cap.beats++; break;
    case OA_OVERVIEW: oa_cap.overview++; break;
    case OA_OVERVIEW_RGB: oa_cap.overview_rgb++; break;
    default: break;
    }
}

static void fake_oa_process_480(void *o, const struct oa_string *path, const uchar *prefs, int overview_size) {
    (void)path;
    (void)overview_size;
    oa_cap.saw_orig_prefs8 = prefs ? prefs[8] : -1;
    oa_cap.saw_orig_prefs12 = prefs ? prefs[12] : -1;

    typedef void (*act_fn)(void *, const void *, int, void **);
    act_fn emit = oa_stream_ov_slot ? oa_activate_stream_ov : oa_activate;
    struct oa_bytes dummy = {NULL, "bins", 4};
    void *bargs[2] = {NULL, &dummy};
    double prog = 1.0;
    void *pargs[2] = {NULL, &prog};

    emit(o, oa_meta, OA_STARTED, NULL);
    if (prefs && prefs[12]) {
        // Stock OfflineAnalyzer RGB-only pass: skips OA_TRACK, OA_BEATS, and OA_OVERVIEW!
        emit(o, oa_meta, OA_OVERVIEW_RGB, bargs);
        emit(o, oa_meta, OA_PROGRESS_SIG, pargs);
        double minus_one = -1.0;
        void *dargs[2] = {NULL, &minus_one};
        emit(o, oa_meta, OA_DONE, dargs);
    } else {
        // Stock OfflineAnalyzer full pass: emits track, beats, 3-Band overview, RGB overview, BPM.
        emit(o, oa_meta, OA_TRACK, bargs);
        emit(o, oa_meta, OA_BEATS, bargs);
        emit(o, oa_meta, OA_OVERVIEW, bargs);
        emit(o, oa_meta, OA_OVERVIEW_RGB, bargs);
        emit(o, oa_meta, OA_PROGRESS_SIG, pargs);
        double bpm = 143.0;
        void *dargs[2] = {NULL, &bpm};
        emit(o, oa_meta, OA_DONE, dargs);
    }
    emit(o, oa_meta, OA_FINISHED, NULL);
}

static void test_oa_rgb_only_completion(void) {
    static const uintptr_t fake_meta[4] = {0, 1, 2, 3};
    uchar fake_runner[256] = {0};
    uint16_t u16_path[] = {'/', 'm', 'e', 'd', 'i', 'a', '/', 's', 'd', '/', 't', '.', 'w', 'a', 'v', 0};
    struct oa_string s_path = {NULL, u16_path, 15};

    oa_meta = fake_meta;
    oa_activate = fake_qmeta_activate;
    oa_orig = fake_oa_process_480;
    oa_stream_ov_slot = (uintptr_t *)&oa_activate;

    // A1: RGB-only request (prefs[12]=1) must compute BOTH 3-Band and RGB overviews,
    // disable key detection (p2[8]=0), drop OA_TRACK/OA_BEATS, and emit OA_DONE(-1.0).
    uchar prefs_rgb[13] = {0x4e, 0, 0, 0, 0x9b, 0, 0, 0, 1, 1, 0, 1, 1};
    memset(&oa_cap, 0, sizeof oa_cap);
    oa_process(fake_runner, &s_path, prefs_rgb, 1024);
    assert(prefs_rgb[8] == 1 && prefs_rgb[12] == 1); // caller buffer untouched
    assert(oa_cap.saw_orig_prefs8 == 0 && oa_cap.saw_orig_prefs12 == 0);
    assert(oa_cap.started == 1 && oa_cap.finished == 1 && oa_cap.progress == 1);
    assert(oa_cap.overview == 1 && oa_cap.overview_rgb == 1);
    assert(oa_cap.track == 0 && oa_cap.beats == 0);
    assert(oa_cap.done == 1 && oa_cap.done_bpm == -1.0);

    // A2: Fail-closed when the QMetaObject::activate GOT slot is not hooked:
    // never clear prefs[12] if we cannot filter OA_TRACK/OA_BEATS/OA_DONE.
    oa_stream_ov_slot = NULL;
    memset(&oa_cap, 0, sizeof oa_cap);
    oa_process(fake_runner, &s_path, prefs_rgb, 1024);
    assert(oa_cap.saw_orig_prefs12 == 1);
    assert(oa_cap.track == 0 && oa_cap.beats == 0);
    assert(oa_cap.done == 1 && oa_cap.done_bpm == -1.0);

    // A3: Normal full analysis (prefs[12]=0) passes through unchanged.
    oa_stream_ov_slot = (uintptr_t *)&oa_activate;
    uchar prefs_full[13] = {0x4e, 0, 0, 0, 0x9b, 0, 0, 0, 1, 1, 0, 1, 0};
    memset(&oa_cap, 0, sizeof oa_cap);
    oa_process(fake_runner, &s_path, prefs_full, 1024);
    assert(oa_cap.saw_orig_prefs8 == 1 && oa_cap.saw_orig_prefs12 == 0);
    assert(oa_cap.track == 1 && oa_cap.beats == 1);
    assert(oa_cap.overview == 1 && oa_cap.overview_rgb == 1);
    assert(oa_cap.done == 1 && oa_cap.done_bpm == 143.0);

    oa_stream_ov_slot = NULL;
    oa_orig = NULL;
    oa_activate = NULL;
    oa_meta = NULL;
    puts("Part A (OfflineAnalyzer prefs[12]=1): emits 3-Band + RGB, drops grid/beats, rewrites OA_DONE(-1.0), fail-closed without GOT: PASS");
}

static void test_oa_build_id_guard(void) {
    static const uchar good[20] = {
#if defined(__aarch64__)
        0x62,0x9e,0xbf,0x66,0xea,0x66,0x16,0x87,0x35,0x05,0xa5,0xc1,0x51,0x37,0x6e,0x14,0x61,0x2e,0x34,0x77
#else
        0xc1,0xb5,0xf0,0xc1,0x39,0xa1,0x89,0x20,0xe3,0x85,0xaf,0xf2,0xc5,0x7a,0x07,0xd5,0x8d,0xb3,0x91,0x93
#endif
    };
    uchar bad[20];
    memcpy(bad, good, sizeof bad);
    assert(oa_build_id_ok(good));
    for (size_t i = 0; i < sizeof bad; i++) {
        bad[i] ^= 1;
        assert(!oa_build_id_ok(bad));
        bad[i] ^= 1;
    }
    assert(!oa_build_id_ok(NULL));
    puts("Part A2 (OfflineAnalyzer GNU Build ID guard): exact 20-byte match, any 1-byte mutation rejected: PASS");
}

// ---- Part C: pick_overview_for_paint (pure read-only in-memory display fallback) ----

struct mock_ov {
    size_t length;
    double samples_per_bin;
    const uchar *bins_begin;
    const uchar *bins_end;
    uchar pad[16];
};
_Static_assert(offsetof(struct mock_ov, length) == 0, "m_length at +0");
_Static_assert(offsetof(struct mock_ov, bins_begin) == 16, "m_bins_begin at +16");
_Static_assert(offsetof(struct mock_ov, bins_end) == 16 + sizeof(void *), "m_bins_end at +16+ptr");

struct mock_track_data {
    void **vtable;
    struct mock_ov ov;
    struct mock_ov rgb;
};

static void *mock_get_ov(void *self) { return &((struct mock_track_data *)self)->ov; }
static void *mock_get_rgb(void *self) { return &((struct mock_track_data *)self)->rgb; }

static void test_pick_overview_for_paint(void) {
    static void *vt[48];
    vt[39] = (void *)mock_get_ov;
    vt[40] = (void *)mock_get_rgb;

    uchar ov_buf[3076], rgb_buf[3072];
    memset(ov_buf, 0x44, sizeof ov_buf);
    memset(rgb_buf, 0x88, sizeof rgb_buf);

    struct mock_track_data td;
    memset(&td, 0, sizeof td);
    td.vtable = vt;

    // 1. NULL track_data -> NULL
    assert(pick_overview_for_paint(NULL, 0) == NULL);
    assert(pick_overview_for_paint(NULL, 1) == NULL);

    // 2. Both empty (genuinely unanalyzed track) -> returns &ov (empty) in 3-Band, &rgb in RGB
    assert(pick_overview_for_paint(&td, 0) == &td.ov);
    assert(pick_overview_for_paint(&td, 1) == &td.rgb);

    // 3. Broken 5.4.0.3 state: m_overview empty, m_rgbOverview valid (1024 bins).
    //    3-Band falls back to m_rgbOverview WITHOUT mutating m_overview; RGB unchanged.
    td.rgb.length = 1024;
    td.rgb.samples_per_bin = 1024.0;
    td.rgb.bins_begin = rgb_buf;
    td.rgb.bins_end = rgb_buf + 3072;
    assert(pick_overview_for_paint(&td, 0) == &td.rgb);
    assert(td.ov.length == 0 && td.ov.bins_begin == NULL); // zero mutation / read-only safe!
    assert(pick_overview_for_paint(&td, 1) == &td.rgb);

    // 4. Corrupt m_overview (non-zero length but zero/oversized bin span) -> falls back to valid RGB
    td.ov.length = 1024;
    td.ov.bins_begin = ov_buf;
    td.ov.bins_end = ov_buf; // 0 bytes
    assert(pick_overview_for_paint(&td, 0) == &td.rgb);
    td.ov.bins_end = ov_buf + 3075; // > 3072 bytes
    assert(pick_overview_for_paint(&td, 0) == &td.rgb);

    // 5. Healthy / healed track: both valid -> 3-Band returns m_overview, RGB returns m_rgbOverview.
    td.ov.bins_end = ov_buf + 3072;
    assert(pick_overview_for_paint(&td, 0) == &td.ov);
    assert(pick_overview_for_paint(&td, 1) == &td.rgb);

    // 6. RGB empty, 3-Band valid -> 3-Band returns m_overview, RGB returns m_rgbOverview (stock).
    td.rgb.length = 0;
    td.rgb.bins_begin = NULL;
    td.rgb.bins_end = NULL;
    assert(pick_overview_for_paint(&td, 0) == &td.ov);
    assert(pick_overview_for_paint(&td, 1) == &td.rgb);

    puts("Part C (pick_overview_for_paint): 3-Band fallback, zero mutation, RGB & unanalyzed unchanged: PASS");
}

// ---- Part B & C: live machine-code stub execution + real Engine ELF verification ----

static void test_live_stubs(void) {
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    const struct engine_build *saved_build = build;

    // Allocate a mock executable Engine region holding the exact stock words at Site 1 and Site 2,
    // plus tiny landing pads at skip_target / le_target / cont_target / resume so we can actually
    // execute both patched sites in-process on the real CPU (or qemu-arm)!
#if defined(__aarch64__)
    const uint32_t s1_off = 0x100u;
    const uint32_t s1_le_off = 0x180u;
    const uint32_t s1_skip_off = 0x190u;
    const uint32_t s2_off = 0x200u;
    static const uint32_t s1_stock[4] = {0x7100001fu, 0x5400400du, 0xf9409660u, 0xb5003fe0u};
    static const uint32_t s2_stock[6] = {0x3943ea80u, 0x36002840u, 0xf9401280u, 0xf9400001u, 0xf940a021u, 0xd63f0020u};
    struct engine_build mb = {0};
    mb.name = "mock-az04";
    mb.analyze_skip_site = s1_off;
    mb.analyze_skip_target = s1_skip_off;
    mb.analyze_le_target = s1_le_off;
    mb.ov_paint_site = s2_off;
    build = &mb;

    uchar *img = mmap(NULL, page, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(img != MAP_FAILED);
    memcpy(img + s1_off, s1_stock, sizeof s1_stock);
    memcpy(img + s2_off, s2_stock, sizeof s2_stock);

    // Fail-closed: corrupting 1 byte at either site must refuse patching and leave bytes intact.
    img[s1_off + 3] ^= 1;
    assert(!install_overview_analyze_fix((uintptr_t)img, page));
    assert(img[s1_off + 3] == (uchar)(((s1_stock[0] >> 24) & 0xff) ^ 1));
    img[s1_off + 3] ^= 1;

    img[s2_off + 3] ^= 1;
    assert(!install_overview_paint_fix((uintptr_t)img, page));
    assert(img[s2_off + 3] == (uchar)(((s2_stock[0] >> 24) & 0xff) ^ 1));
    img[s2_off + 3] ^= 1;

    // Landing pads: cont at s1_off+16 returns 3, le at s1_le_off returns 2, skip at s1_skip_off returns 1.
    // All 3 restore {x19, x29, x30} pushed by s1_caller.
    uint32_t pad_cont[4] = {0x52800060u, 0xf9400bf3u, 0xa8c27bfdu, 0xd65f03c0u}; // mov w0,#3; ldr x19,[sp,#16]; ldp x29,x30,[sp],#32; ret
    uint32_t pad_le[4]   = {0x52800040u, 0xf9400bf3u, 0xa8c27bfdu, 0xd65f03c0u}; // mov w0,#2; ...
    uint32_t pad_skip[4] = {0x52800020u, 0xf9400bf3u, 0xa8c27bfdu, 0xd65f03c0u}; // mov w0,#1; ...
    uint32_t pad_s2_resume[3] = {0xf9400bf4u, 0xa8c27bfdu, 0xd65f03c0u}; // ldr x20,[sp,#16]; ldp x29,x30,[sp],#32; ret
    memcpy(img + s1_off + 16, pad_cont, sizeof pad_cont);
    memcpy(img + s1_le_off, pad_le, sizeof pad_le);
    memcpy(img + s1_skip_off, pad_skip, sizeof pad_skip);
    memcpy(img + s2_off + 24, pad_s2_resume, sizeof pad_s2_resume);

    assert(install_overview_analyze_fix((uintptr_t)img, page));
    assert(install_overview_paint_fix((uintptr_t)img, page));
    assert(mprotect(img, page, PROT_READ | PROT_EXEC) == 0);
    __builtin___clear_cache((char *)img, (char *)img + page);

    // Normal C-callable wrapper: int s1_caller(int state_in_w0, void *ltd_in_x1)
    uint32_t s1_call_full[8] = {
        0xa9be7bfdu, /* stp x29, x30, [sp, #-32]! */
        0xf9000bf3u, /* str x19, [sp, #16] */
        0xaa0103f3u, /* mov x19, x1 */
        0x58000070u, /* ldr x16, +12 -> word 6 */
        0xd61f0200u, /* br x16 */
        0xd503201fu, /* nop */
        0, 0,        /* s1_entry */
    };
    uint64_t s1_entry = (uintptr_t)(img + s1_off);
    memcpy(&s1_call_full[6], &s1_entry, 8);
    typedef int (*s1_fn_t)(int, void *);
    s1_fn_t s1_caller = (s1_fn_t)rx_code(s1_call_full, sizeof s1_call_full, page);
    assert(s1_caller);

    // Execute Site 1 patched code across all 5 states!
    uchar fake_ltd[512];
    const struct { int state; uint64_t rgb; uint64_t ov; int want; } cases[] = {
        {0, 1024, 1024, 2}, // analysisState <= 0 -> le_target
        {2,    0,    0, 3}, // both empty -> cont (analyze)
        {2,    0, 1024, 3}, // rgb missing -> cont (analyze)
        {2, 1024,    0, 3}, // broken 5.4.0.3 (rgb ok, ov empty) -> cont (HEAL!)
        {2, 1024, 1024, 1}, // both present -> skip!
    };
    for (size_t i = 0; i < sizeof cases / sizeof *cases; i++) {
        memset(fake_ltd, 0, sizeof fake_ltd);
        memcpy(fake_ltd + 0xf8, &cases[i].ov, 8);
        memcpy(fake_ltd + 0x128, &cases[i].rgb, 8);
        assert(s1_caller(cases[i].state, fake_ltd) == cases[i].want);
    }
    munmap((void *)s1_caller, page);

    // Execute Site 2 patched code via a tiny caller prologue that saves x29,x30 on stack matching pad_s2_resume!
    static void *vt[48];
    vt[39] = (void *)mock_get_ov;
    vt[40] = (void *)mock_get_rgb;
    uchar rgb_buf[3072];
    memset(rgb_buf, 0x55, sizeof rgb_buf);
    struct mock_track_data td = {0};
    td.vtable = vt;
    td.rgb.length = 1024;
    td.rgb.bins_begin = rgb_buf;
    td.rgb.bins_end = rgb_buf + 3072;

    uchar fake_wov[300];
    memset(fake_wov, 0, sizeof fake_wov);
    void *td_ptr = &td;
    memcpy(fake_wov + 32, &td_ptr, 8);

    // Normal C-callable wrapper: stp x29,x30,[sp,#-32]!; str x20,[sp,#16]; mov x20,x0; ldr x16,+12; br x16; nop; .quad s2_entry
    uint32_t s2_call_full[8] = {
        0xa9be7bfdu, /* stp x29, x30, [sp, #-32]! */
        0xf9000bf4u, /* str x20, [sp, #16] */
        0xaa0003f4u, /* mov x20, x0 */
        0x58000070u, /* ldr x16, +12 -> word 6 */
        0xd61f0200u, /* br x16 */
        0xd503201fu, /* nop */
        0, 0,        /* s2_entry */
    };
    uint64_t s2_entry = (uintptr_t)(img + s2_off);
    memcpy(&s2_call_full[6], &s2_entry, 8);
    typedef void *(*s2_fn_t)(void *);
    s2_fn_t s2_caller = (s2_fn_t)rx_code(s2_call_full, sizeof s2_call_full, page);
    assert(s2_caller);

    for (int mode = 0; mode <= 1; mode++) {
        fake_wov[250] = (uchar)mode;
        assert(s2_caller(fake_wov) == &td.rgb); // 3-Band fell back to rgb; RGB returned rgb!
    }
    munmap((void *)s2_caller, page);
    munmap(img, page);
#else
    const uint32_t s1_skip_off = 0x100u;
    const uint32_t s1_off = 0x16cu; // skip_target = site - 0x6c
    const uint32_t s2_off = 0x200u;
    static const uint32_t s1_stock[3] = {0xe59430a0u, 0xe3530000u, 0x1affffe1u};
    static const uint32_t s2_stock[7] = {0xe5d430b6u, 0xe5940010u, 0xe3530000u, 0xe5903000u, 0x0a00019du, 0xe59330a0u, 0xe12fff33u};
    struct engine_build mb = {0};
    mb.name = "mock-armhf";
    mb.analyze_skip_site = s1_off;
    mb.ov_paint_site = s2_off;
    mb.ov_paint_beq_word = 0x0a00019du;
    build = &mb;

    uchar *img = mmap(NULL, page, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(img != MAP_FAILED);
    memcpy(img + s1_off, s1_stock, sizeof s1_stock);
    memcpy(img + s2_off, s2_stock, sizeof s2_stock);

    // Fail-closed on 1-byte mismatch
    img[s1_off + 2] ^= 1;
    assert(!install_overview_analyze_fix((uintptr_t)img, page));
    img[s1_off + 2] ^= 1;

    img[s2_off + 2] ^= 1;
    assert(!install_overview_paint_fix((uintptr_t)img, page));
    img[s2_off + 2] ^= 1;

    // Landing pads: skip returns 1, cont (s1_off+12) returns 3, s2 resume (s2_off+28) pops {r4, pc}
    uint32_t pad_skip[2] = {0xe3a00001u, 0xe8bd8010u}; // mov r0, #1; pop {r4, pc}
    uint32_t pad_cont[2] = {0xe3a00003u, 0xe8bd8010u}; // mov r0, #3; pop {r4, pc}
    uint32_t pad_s2_resume[1] = {0xe8bd8010u};         // pop {r4, pc}
    memcpy(img + s1_skip_off, pad_skip, sizeof pad_skip);
    memcpy(img + s1_off + 12, pad_cont, sizeof pad_cont);
    memcpy(img + s2_off + 28, pad_s2_resume, sizeof pad_s2_resume);

    assert(install_overview_analyze_fix((uintptr_t)img, page));
    assert(install_overview_paint_fix((uintptr_t)img, page));
    assert(mprotect(img, page, PROT_READ | PROT_EXEC) == 0);
    __builtin___clear_cache((char *)img, (char *)img + page);

    uint32_t s1_caller_code[4] = {0xe92d4010u, 0xe1a04000u, 0xe51ff004u, (uint32_t)(uintptr_t)(img + s1_off)};
    typedef int (*s1_fn_t)(void *);
    s1_fn_t s1_caller = (s1_fn_t)rx_code(s1_caller_code, sizeof s1_caller_code, page);
    assert(s1_caller);

    uchar fake_ltd[256];
    const struct { uint32_t rgb; uint32_t ov; int want; } cases[] = {
        {   0,    0, 3},
        {   0, 1024, 3},
        {1024,    0, 3}, // broken 5.4.0.3 (rgb ok, ov empty) -> cont (HEAL!)
        {1024, 1024, 1}, // both present -> skip!
    };
    for (size_t i = 0; i < sizeof cases / sizeof *cases; i++) {
        memset(fake_ltd, 0, sizeof fake_ltd);
        memcpy(fake_ltd + 0x80, &cases[i].ov, 4);
        memcpy(fake_ltd + 0xa0, &cases[i].rgb, 4);
        assert(s1_caller(fake_ltd) == cases[i].want);
    }
    munmap((void *)s1_caller, page);

    static void *vt[48];
    vt[39] = (void *)mock_get_ov;
    vt[40] = (void *)mock_get_rgb;
    uchar rgb_buf[3072];
    memset(rgb_buf, 0x55, sizeof rgb_buf);
    struct mock_track_data td = {0};
    td.vtable = vt;
    td.rgb.length = 1024;
    td.rgb.bins_begin = rgb_buf;
    td.rgb.bins_end = rgb_buf + 3072;

    uchar fake_wov[256];
    memset(fake_wov, 0, sizeof fake_wov);
    void *td_ptr = &td;
    memcpy(fake_wov + 16, &td_ptr, 4);

    // Tiny caller: push {r4, lr}; mov r4, r0; ldr pc, [pc, #-4]; .word s2_off
    uint32_t s2_caller_code[4] = {0xe92d4010u, 0xe1a04000u, 0xe51ff004u, (uint32_t)(uintptr_t)(img + s2_off)};
    typedef void *(*s2_fn_t)(void *);
    s2_fn_t s2_caller = (s2_fn_t)rx_code(s2_caller_code, sizeof s2_caller_code, page);
    assert(s2_caller);

    for (int mode = 0; mode <= 1; mode++) {
        fake_wov[0xb6] = (uchar)mode;
        assert(s2_caller(fake_wov) == &td.rgb);
    }
    munmap((void *)s2_caller, page);
    munmap(img, page);
#endif
    build = saved_build;
    puts("Parts B & C (live machine-code stubs): Site 1 skip/heal + Site 2 fallback + fail-closed: PASS");
}

static void test_real_engine_binary(const char *filename) {
    FILE *f = fopen(filename, "rb");
    assert(f);
    assert(!fseek(f, 0, SEEK_END));
    size_t size = (size_t)ftell(f);
    rewind(f);
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    size_t len = (size + page - 1) / page * page;
    uchar *img = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(img != MAP_FAILED && fread(img, 1, size, f) == size);
    fclose(f);

    ElfW(Ehdr) *hdr = (void *)img;
    struct dl_phdr_info info = {
        .dlpi_addr = (uintptr_t)img,
        .dlpi_phdr = (void *)(img + hdr->e_phoff),
        .dlpi_phnum = hdr->e_phnum,
    };
    uintptr_t found = 0;
    build = NULL;
    engine_base(&info, sizeof info, &found);
    assert(found == (uintptr_t)img && build != NULL);
    assert(build->analyze_skip_site != 0 && build->ov_paint_site != 0);

    // Fail-closed check on 1-byte mutation at each real site.
    img[build->analyze_skip_site] ^= 1;
    assert(!install_overview_analyze_fix((uintptr_t)img, page));
    img[build->analyze_skip_site] ^= 1;

    img[build->ov_paint_site] ^= 1;
    assert(!install_overview_paint_fix((uintptr_t)img, page));
    img[build->ov_paint_site] ^= 1;

    // Clean install on real stock Engine image.
    assert(install_overview_analyze_fix((uintptr_t)img, page));
    assert(install_overview_paint_fix((uintptr_t)img, page));

    printf("Real Engine %s (%s): Site 1 (0x%x) & Site 2 (0x%x) verified and patched cleanly: PASS\n",
           filename, build->name, build->analyze_skip_site, build->ov_paint_site);
    munmap(img, len);
}

static void test_real_oa_binary(const char *filename) {
    FILE *f = fopen(filename, "rb");
    assert(f);
    assert(!fseek(f, 0, SEEK_END));
    size_t size = (size_t)ftell(f);
    rewind(f);
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    size_t len = (size + page - 1) / page * page;
    uchar *img = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(img != MAP_FAILED && fread(img, 1, size, f) == size);
    fclose(f);

    ElfW(Ehdr) *hdr = (void *)img;
    struct dl_phdr_info info = {
        .dlpi_addr = (uintptr_t)img,
        .dlpi_phdr = (void *)(img + hdr->e_phoff),
        .dlpi_phnum = hdr->e_phnum,
    };
    struct oa_image_info oa_img = {0};
    oa_main_bias(&info, sizeof info, &oa_img);
    assert(oa_img.has_id);
    assert(oa_build_id_ok(oa_img.id));
    oa_img.id[17] ^= 1;
    assert(!oa_build_id_ok(oa_img.id));
    oa_img.id[17] ^= 1;

    int matched = 0;
    for (size_t i = 0; i < sizeof oa_builds / sizeof *oa_builds; i++) {
        if (!memcmp(oa_img.id, oa_builds[i].id, 20) &&
            oa_builds[i].process_fn + sizeof oa_builds[i].prefix <= size &&
            !memcmp(img + oa_builds[i].process_fn, oa_builds[i].prefix, sizeof oa_builds[i].prefix)) {
            matched = 1;
            break;
        }
    }
    assert(matched);
    printf("Real OfflineAnalyzer %s: GNU Build ID + process() prologue verified: PASS\n", filename);
    munmap(img, len);
}

int main(int argc, char **argv) {
    test_oa_rgb_only_completion();
    test_oa_build_id_guard();
    test_pick_overview_for_paint();
    test_live_stubs();
    for (int i = 1; i < argc; i++) {
        if (!strcmp(argv[i], "--oa") && i + 1 < argc) {
            test_real_oa_binary(argv[++i]);
        } else {
            test_real_engine_binary(argv[i]);
        }
    }
    return 0;
}
