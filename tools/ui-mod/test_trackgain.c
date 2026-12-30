/* Track Gain on Load (HF_TRACK_GAIN): the pure logic of trackgain.h, the hook's poll and register code with a
 * fake fader, the settings line, and (armhf) the BL stub itself. With the path of an Engine as argument (the SC LIVE 4's,
 * Build ID 1e672e73..., or the Gen-1 5.4.0's, cc223c87...; the build is picked by the Build ID in the file) it also
 * checks the build table's offsets and guard bytes against the real binary. Run it once per Engine.
 *
 *   native (aarch64 / x86):
 *     gcc -std=gnu11 -O2 -Wall -Wextra -Werror -fsanitize=address,undefined tools/ui-mod/test_trackgain.c -ldl -lpthread -lm -o test_trackgain
 *     ./test_trackgain
 *   armhf (on the build host; elsewhere run with qemu-arm -L /usr/arm-linux-gnueabihf):
 *     arm-linux-gnueabihf-gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_trackgain.c -ldl -lpthread -lm -o test_trackgain_arm
 *     ./test_trackgain_arm [path to the 5.4.0 SC LIVE 4 Engine, sha256 3e6342d9..., or to the Gen-1 5.4.0 Engine, sha256 a7f9b5ce...]
 */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#define SC_TG_APPLIED_PATH "/tmp/test-trackgain-applied"
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>

/* The same cases as TestTrackGainDB in pkg/analyzer/trackgain_test.go. */
static void test_gain_cases(void) {
    struct { int level; float lufs, peak; int known; int ok; float want; } c[] = {
        {0, -14, -6, 1, 1, 5}, {0, -14, -0.5f, 1, 1, 5}, {0, -20, -3, 1, 1, 9.1f}, {0, -6, 0, 1, 1, -3},
        {-6, -14, -6, 1, 1, -1}, {-3, -14, -6, 1, 1, 2}, {0, -25, 0, 0, 1, 6}, {0, -12, 0, 0, 1, 3},
        {0, 20, 0, 1, 1, -24},
        {SC_TG_OFF, -14, -6, 1, 0, 0},
    };
    for (unsigned i = 0; i < sizeof c / sizeof *c; i++) {
        struct sc_tg_record r = {.flags = SC_TG_VALID | (c[i].known ? SC_TG_PEAK_KNOWN : 0), .lufs = c[i].lufs, .peak_db = c[i].peak};
        float db = 99;
        int ok = sc_tg_gain_db(&r, c[i].level, 6.1f, &db);
        assert(ok == c[i].ok);
        if (ok) assert(fabsf(db - c[i].want) < 1e-4f);
    }
    struct sc_tg_record r = {.flags = SC_TG_VALID, .lufs = -14};
    float db;
    assert(sc_tg_gain_db(&r, 0, 6.1f, &db));
    r.flags |= SC_TG_LINE;
    assert(!sc_tg_gain_db(&r, 0, 6.1f, &db));           /* Line/Phono: no gain */
    r.flags = 0;
    assert(!sc_tg_gain_db(&r, 0, 6.1f, &db));           /* not analysed */
    r.flags = SC_TG_VALID;
    r.lufs = NAN;
    assert(!sc_tg_gain_db(&r, 0, 6.1f, &db));
    r.lufs = -300;
    assert(!sc_tg_gain_db(&r, 0, 6.1f, &db));
    r.lufs = -14; r.flags = SC_TG_VALID | SC_TG_PEAK_KNOWN; r.peak_db = -1000;
    assert(sc_tg_gain_db(&r, 0, 6.1f, &db) && db <= SC_TG_ABS_MAX_DB);  /* a damaged peak never lifts past +36 */
    r.peak_db = NAN;
    assert(sc_tg_gain_db(&r, 0, 6.1f, &db) && db == 5.0f);              /* an unusable peak counts as unknown: +6 cap, 5 wanted */
}

/* The record the hook publishes for the deck badge: the dB it applied, with the ceiling it held to. */
static void test_applied_make(void) {
    struct sc_tg_applied a;
    struct sc_tg_record r = {.flags = SC_TG_VALID | SC_TG_PEAK_KNOWN, .channel = 3, .serial = 41, .lufs = -14, .peak_db = -6};
    sc_tg_applied_make(2, &r, 0, 6.1f, &a);
    assert(a.flags == SC_TG_AP_ACTIVE && a.channel == 3 && a.serial == 41 && a.applied_db == 5.0f && a.lufs == -14 && fabsf(a.cap_db - 12.1f) < 1e-4f);
    r.peak_db = -0.5f;                                   /* the peak ceiling holds the wish: +5 wanted, 6.6 allowed -> not limited */
    sc_tg_applied_make(0, &r, 0, 6.1f, &a);
    assert(a.flags == SC_TG_AP_ACTIVE && a.applied_db == 5.0f);
    r.lufs = -20; r.peak_db = -3;                        /* wish +11, ceiling 6.1 + 3 = 9.1: limited, the applied value is 9.1 */
    sc_tg_applied_make(0, &r, 0, 6.1f, &a);
    assert(a.flags == (SC_TG_AP_ACTIVE | SC_TG_AP_LIMITED) && fabsf(a.applied_db - 9.1f) < 1e-4f && fabsf(a.cap_db - 9.1f) < 1e-4f);
    r.lufs = 20;                                         /* the floor: -24 dB */
    sc_tg_applied_make(0, &r, 0, 6.1f, &a);
    assert(a.flags == (SC_TG_AP_ACTIVE | SC_TG_AP_LIMITED) && a.applied_db == SC_TG_MIN_DB);
    r.lufs = -14; r.flags |= SC_TG_LINE;                 /* a line: no gain, but the serial says the hook saw this post */
    sc_tg_applied_make(0, &r, 0, 6.1f, &a);
    assert(a.flags == 0 && a.serial == 41 && a.applied_db == 0);
    r.flags = 0;                                         /* not analysed */
    sc_tg_applied_make(0, &r, 0, 6.1f, &a);
    assert(a.flags == 0 && a.serial == 41);
    r.flags = SC_TG_VALID;
    sc_tg_applied_make(0, &r, SC_TG_OFF, 6.1f, &a);      /* Off */
    assert(a.flags == 0 && a.serial == 0);
    sc_tg_applied_make(1, NULL, 0, 6.1f, &a);            /* no record */
    assert(a.flags == 0 && a.serial == 0 && a.channel == 2);
    struct sc_tg_applied b = a;
    assert(sc_tg_applied_same(&a, &b));
    b.seq = 99;                                          /* the sequence is the writer's */
    assert(sc_tg_applied_same(&a, &b));
    b.applied_db = 0.1f;
    assert(!sc_tg_applied_same(&a, &b));
    /* the same dB as sc_tg_gain_db, everywhere */
    for (float lufs = -40; lufs <= 10; lufs += 0.7f)
        for (int level = -6; level <= 0; level += 3)
            for (int known = 0; known < 2; known++) {
                struct sc_tg_record q = {.flags = SC_TG_VALID | (known ? SC_TG_PEAK_KNOWN : 0), .lufs = lufs, .peak_db = -2.0f};
                float db = 0;
                int ok = sc_tg_gain_db(&q, level, 6.1f, &db);
                sc_tg_applied_make(0, &q, level, 6.1f, &a);
                assert(ok == !!(a.flags & SC_TG_AP_ACTIVE) && (!ok || a.applied_db == db));
            }
}

static void test_boards(void) {
    /* Every enabled board with its own ceiling: (PK - 1) - trim at the "0" mark (or -1.0 dBFS digital ceiling on players). */
    struct { const char *code; float ceiling; } rows_gen2[] = {
        {"JP21", 6.1f}, {"JP20", 6.1f}, {"JC11S", 11.57f}, {"JP11S", 5.94f}, {"NH08S", 3.94f}, {"NH10", 3.94f},
    };
    struct { const char *code; float ceiling; } rows_gen1[] = {
        {"JC11", 10.005f}, {"JC16", 5.375f}, {"JP11", 4.375f}, {"NH08", 2.375f},
    };
    struct { const char *code; float ceiling; } rows_az04[] = {
        {"JP24", 3.375f}, {"RMZ2", 6.075f},
    };
    struct { const char *code; float ceiling; } rows_players[] = {
        {"JP07", -1.0f}, {"JP08", -1.0f}, {"JP13", -1.0f}, {"JP14", -1.0f},
    };
    for (unsigned i = 0; i < sizeof rows_gen2 / sizeof *rows_gen2; i++) {
        const struct sc_tg_board *b = sc_tg_board_find(rows_gen2[i].code);
        assert(b && fabsf(sc_tg_board_ceiling(b) - rows_gen2[i].ceiling) < 1e-4f);
    }
    assert(sizeof sc_tg_boards / sizeof *sc_tg_boards == sizeof rows_gen2 / sizeof *rows_gen2);
    /* Gen-1 (5.4.0 Engine), AZ04 (5.4.0-az04 Engine), and standalone players (5.4.0 Engine) are all enabled (16 boards total). */
    assert(SC_TG_GEN1_ENABLED == 1);
    assert(sizeof sc_tg_boards_gen1 / sizeof *sc_tg_boards_gen1 == sizeof rows_gen1 / sizeof *rows_gen1);
    for (unsigned i = 0; i < sizeof rows_gen1 / sizeof *rows_gen1; i++) {
        const struct sc_tg_board *b = sc_tg_board_find(rows_gen1[i].code);
        assert(b && fabsf(sc_tg_board_ceiling(b) - rows_gen1[i].ceiling) < 1e-4f);
        assert(sc_tg_table_find(sc_tg_boards_gen1, 4, rows_gen1[i].code) == b);
        assert(!sc_tg_table_find(sc_tg_boards, sizeof sc_tg_boards / sizeof *sc_tg_boards, rows_gen1[i].code));
    }
    assert(sizeof sc_tg_boards_az04 / sizeof *sc_tg_boards_az04 == sizeof rows_az04 / sizeof *rows_az04);
    for (unsigned i = 0; i < sizeof rows_az04 / sizeof *rows_az04; i++) {
        const struct sc_tg_board *b = sc_tg_board_find(rows_az04[i].code);
        assert(b && fabsf(sc_tg_board_ceiling(b) - rows_az04[i].ceiling) < 1e-4f);
        assert(sc_tg_table_find(sc_tg_boards_az04, 2, rows_az04[i].code) == b);
    }
    assert(sizeof sc_tg_boards_players / sizeof *sc_tg_boards_players == sizeof rows_players / sizeof *rows_players);
    for (unsigned i = 0; i < sizeof rows_players / sizeof *rows_players; i++) {
        const struct sc_tg_board *b = sc_tg_board_find(rows_players[i].code);
        assert(b && fabsf(sc_tg_board_ceiling(b) - rows_players[i].ceiling) < 1e-4f);
        assert(sc_tg_table_find(sc_tg_boards_players, 4, rows_players[i].code) == b);
    }
    /* The Gen-1 mixer rows: a deduced mark at 1 o'clock never lets the ceiling above its Gen-2 sibling's (12 o'clock). */
    const struct sc_tg_board *j11 = sc_tg_table_find(sc_tg_boards_gen1, 4, "JC11");
    assert(fabsf(j11->trim_zero_db - (1.625f - 6.9f - 8.0f)) < 1e-3f && fabsf(sc_tg_board_ceiling(j11) - 10.005f) < 1e-4f);
    for (const char *g1[] = {"JC16", "JP11", "NH08"}, **g = g1; g < g1 + 3; g++)
        assert(fabsf(sc_tg_table_find(sc_tg_boards_gen1, 4, *g)->trim_zero_db - (1.625f - 8.0f)) < 1e-3f);
    assert(sc_tg_board_ceiling(j11) < sc_tg_board_ceiling(sc_tg_board_find("JC11S")));
    assert(sc_tg_board_ceiling(sc_tg_table_find(sc_tg_boards_gen1, 4, "JP11")) < sc_tg_board_ceiling(sc_tg_board_find("JP11S")));
    assert(sc_tg_board_ceiling(sc_tg_table_find(sc_tg_boards_gen1, 4, "NH08")) < sc_tg_board_ceiling(sc_tg_board_find("NH08S")));
    /* Standalone players limit -14 LUFS / -0.5 dBTP track cleanly with the -1.0 dBFS ceiling. */
    {
        struct sc_tg_record p = {.flags = SC_TG_VALID | SC_TG_PEAK_KNOWN, .lufs = -14.0f, .peak_db = -0.5f};
        float db = 0.0f;
        assert(sc_tg_gain_db(&p, 0, -1.0f, &db) && fabsf(db - (-0.5f)) < 1e-5f); /* +5 wanted, capped at -1.0 - (-0.5) = -0.5 dB */
    }
    /* Look-alikes and unknown board codes remain off. */
    for (const char *other[] = {"JP13X", "JC20", "JS03", "JP21X", "jp21", "JP2", "", "JP21 ", "NH08SX", "NH09", "JP22", "JP23", "unknown99"}, **o = other; o < other + 13; o++)
        assert(!sc_tg_board_find(*o));
    assert(!sc_tg_board_find(NULL));
    /* A board with a lower ceiling caps an unknown peak lower than +6 dB and a known one by its own ceiling. */
    struct sc_tg_record r = {.flags = SC_TG_VALID, .lufs = -25};
    float db;
    assert(sc_tg_gain_db(&r, 0, 3.94f, &db) && fabsf(db - 3.94f) < 1e-5f);
    assert(sc_tg_gain_db(&r, 0, 11.57f, &db) && fabsf(db - 6.0f) < 1e-5f);   /* no peak: never above +6 */
    r.flags |= SC_TG_PEAK_KNOWN; r.peak_db = -2;
    assert(sc_tg_gain_db(&r, 0, 3.94f, &db) && fabsf(db - 5.94f) < 1e-5f);
    assert(sc_tg_gain_db(&r, 0, 11.57f, &db) && fabsf(db - 13.57f) < 1e-4f);  /* -25 LUFS wants +16, the ceiling gives 13.57 */
}

static void test_db_to_lin(void) {
    double worst = 0;
    for (float db = -48; db <= 48; db += 0.01f) {
        double want = pow(10.0, db / 20.0), got = sc_tg_db_to_lin(db);
        double e = fabs(got / want - 1);
        if (e > worst) worst = e;
    }
    assert(worst < 5e-6);
    assert(sc_tg_db_to_lin(0) == 1.0f);
    assert(fabsf(sc_tg_db_to_lin(6.0206f) - 2.0f) < 1e-4f);
    assert(fabsf(sc_tg_db_to_lin(-20) - 0.1f) < 1e-6f);
    assert(sc_tg_db_to_lin(NAN) == 1.0f && sc_tg_db_to_lin(1e9f) < 300.0f && sc_tg_db_to_lin(-1e9f) > 0.0f);
}

static void test_setting_line(void) {
    int level = 7;
    assert(!sc_tg_setting_line("auto_gain=1\n", &level) && level == 7);
    assert(sc_tg_setting_line("track_gain=0\n", &level) && level == 0);
    assert(sc_tg_setting_line("track_gain=-3\n", &level) && level == -3);
    assert(sc_tg_setting_line("track_gain=-6", &level) && level == -6);
    assert(sc_tg_setting_line("track_gain=-6\r\n", &level) && level == -6);
    for (const char *bad[] = {"track_gain=off\n", "track_gain=\n", "track_gain=-9\n", "track_gain=3\n", "track_gain=-3dB\n", "track_gain=00\n", "track_gain=-30\n"}, **b = bad; b < bad + 7; b++) {
        level = 0;
        assert(sc_tg_setting_line(*b, &level) && level == SC_TG_OFF);
    }
}

static void test_bl_target(void) {
    /* The real instruction at 0xde6a8c of the SC LIVE 4 Engine: bl 0x1cddaa8. */
    assert(sc_tg_bl_target(0xeb3bdc05u, 0xde6a8c) == 0x1cddaa8);
    /* The Gen-1 5.4.0 Engine's: bl 0x1c5002c at 0xe010dc. */
    assert(sc_tg_bl_target(0xeb393bd2u, 0xe010dc) == 0x1c5002c);
    assert(sc_tg_bl_target(0xea3bdc05u, 0xde6a8c) == 0);        /* b, not bl */
    assert(sc_tg_bl_target(0xe51b30acu, 0xde6a90) == 0);
    assert(sc_tg_bl_target(0xebfffffeu, 0x1000) == 0x1000);      /* bl . */
    assert(sc_tg_bl_target(0xebffffffu, 0x1000) == 0x1004);
}

static void test_seqlock(void) {
    static struct sc_tg_record feed[SC_TG_CHANNELS];
    struct sc_tg_record out;
    assert(!sc_tg_read(feed, 0, &out));                        /* never written */
    feed[1] = (struct sc_tg_record){.seq = 4, .flags = SC_TG_VALID, .channel = 2, .serial = 9, .lufs = -12};
    assert(sc_tg_read(feed, 1, &out) && out.lufs == -12 && out.serial == 9);
    feed[1].seq = 5;                                           /* the writer is in it */
    assert(!sc_tg_read(feed, 1, &out));
    feed[1].seq = 6; feed[1].channel = 1;                      /* a record that belongs to another channel */
    assert(!sc_tg_read(feed, 1, &out));
    assert(!sc_tg_read(feed, SC_TG_CHANNELS, &out));
}

static void test_chan_update(void) {
    struct sc_tg_chan c = {0};
    int f1, f2;
    assert(!sc_tg_chan_update(&c, NULL, 2.0f));                /* no fader yet */
    assert(!sc_tg_chan_update(&c, &f1, 1.0f));                 /* a new fader is at 1.0: nothing to write */
    assert(sc_tg_chan_update(&c, &f1, 2.0f));
    assert(!sc_tg_chan_update(&c, &f1, 2.0f));                 /* once per change */
    assert(sc_tg_chan_update(&c, &f1, 1.0f));                  /* Off: back to 1.0 */
    assert(sc_tg_chan_update(&c, &f1, 0.5f));
    assert(!sc_tg_chan_update(&c, &f2, 1.0f) && c.applied == 1.0f); /* Engine rebuilt the channel */
}

/* --- the hook's side, with a fake fader ----------------------------------------------------------------------- */
#define F_VALUE 56
#define F_EXTRA 64
#define F_TARGET 20
static struct { char b[104]; } fake_fader[SC_TG_CHANNELS];
static struct { float target; int calls; void *smoother; } smoother_log[SC_TG_CHANNELS];
static void fake_set_target(void *smoother, float target) {
    for (int i = 0; i < SC_TG_CHANNELS; i++)
        if (smoother == fake_fader[i].b + 8) { smoother_log[i].target = target; smoother_log[i].calls++; smoother_log[i].smoother = smoother; memcpy(fake_fader[i].b + F_TARGET, &target, 4); return; }
    assert(!"set_target on something that is not a fader's smoother");
}
static float fextra(int i) { float v; memcpy(&v, fake_fader[i].b + F_EXTRA, 4); return v; }
static void fset_value(int i, float v) { memcpy(fake_fader[i].b + F_VALUE, &v, 4); }
/* Engine's setPosition: stores the value and sets the target from the extra gain it reads. */
static void fknob(int i, float v) { fset_value(i, v); float e = fextra(i), t = v * e; memcpy(fake_fader[i].b + F_TARGET, &t, 4); }
static float ftarget(int i) { float t; memcpy(&t, fake_fader[i].b + F_TARGET, 4); return t; }
static struct sc_tg_record mapped[SC_TG_CHANNELS];

static uint64_t post_clock = 2000;                              /* the writer's CLOCK_MONOTONIC, after tg_epoch_ns (1000) */
static void publish(unsigned ch, unsigned flags, float lufs, float peak) {
    struct sc_tg_record *r = &mapped[ch];
    uint32_t seq = r->seq + 1;
    __atomic_store_n(&r->seq, seq | 1u, __ATOMIC_RELEASE);
    r->flags = flags; r->channel = ch + 1; r->serial++; r->lufs = lufs; r->peak_db = peak; r->posted_ns = ++post_clock;
    __atomic_store_n(&r->seq, (seq | 1u) + 1, __ATOMIC_RELEASE);
}

/* One record of the applied-gain file, as the console reads it: whole (even sequence), or 0. */
static int rd_applied(unsigned ch, struct sc_tg_applied *o) {
    int fd = open(SC_TG_APPLIED_PATH, O_RDONLY);
    if (fd < 0) return 0;
    ssize_t n = pread(fd, o, sizeof *o, (off_t)ch * SC_TG_RECORD_SIZE);
    close(fd);
    return n == (ssize_t)sizeof *o && o->seq && !(o->seq & 1u) && o->channel == ch + 1;
}

static void settings(const char *text) {
    static char path[] = "/tmp/trackgain-XXXXXX";
    static int made;
    if (!made) { int fd = mkstemp(path); assert(fd >= 0); close(fd); made = 1; }
    FILE *f = fopen(path, "w");
    assert(f);
    fputs(text, f);
    fclose(f);
    four_deck_settings = path;
    lim_poll_once();
}

static void test_hook_side(void) {
    memset(&tg, 0, sizeof tg);
    memset(tg_fader, 0, sizeof tg_fader);
    memset(tg_chan, 0, sizeof tg_chan);
    tg_feed = mapped;
    tg_epoch_ns = 1000;
    tg.installed = 1;
    tg.fader_vtable = 0x1234500;
    tg.mcc_index = 0xe8; tg.trim_fader = 0x50; tg.fader_smoother = 8; tg.fader_value = F_VALUE; tg.fader_extra = F_EXTRA; tg.fader_target = F_TARGET;
    tg.set_target = fake_set_target;
    tg.ceiling_db = 6.1f;
    for (int i = 0; i < SC_TG_CHANNELS; i++) {
        float one = 1.0f;
        memcpy(fake_fader[i].b + F_EXTRA, &one, 4);
        *(uintptr_t *)fake_fader[i].b = tg.fader_vtable;
        fknob(i, 0.5f);
    }

    /* register: right object, wrong vtable, bad index, null. */
    char mcc[0x100] = {0}, trim[0x60] = {0};
    *(uint32_t *)(mcc + 0xe8) = 1;
    *(void **)(trim + 0x50) = fake_fader[1].b;
    track_gain_register(trim, mcc);
    assert(tg_fader[1] == fake_fader[1].b && !tg_fader[0]);
    *(uint32_t *)(mcc + 0xe8) = 0;
    *(void **)(trim + 0x50) = fake_fader[0].b;
    *(uintptr_t *)fake_fader[0].b = 0xdead;                     /* not a Fader<TrimCurveProvider> */
    track_gain_register(trim, mcc);
    assert(!tg_fader[0]);
    *(uintptr_t *)fake_fader[0].b = tg.fader_vtable;
    *(uint32_t *)(mcc + 0xe8) = 4;                              /* channel 5 does not exist */
    track_gain_register(trim, mcc);
    assert(!tg_fader[0] && !tg_fader[2] && !tg_fader[3]);
    track_gain_register(NULL, mcc);
    track_gain_register(trim, NULL);
    *(uint32_t *)(mcc + 0xe8) = 0;
    track_gain_register(trim, mcc);
    assert(tg_fader[0] == fake_fader[0].b);

    /* Off (the default): nothing is written to any channel. */
    settings("master_limiter=1\n");
    assert(tg_level == SC_TG_OFF && smoother_log[0].calls == 0 && fextra(0) == 1.0f);
    assert(track_gain_wake_ms() == 0);

    /* On at 0 dB, no record yet: still 1.0. */
    settings("track_gain=0\n");
    assert(tg_level == 0 && track_gain_wake_ms() == 250);
    assert(smoother_log[0].calls == 0);
    unlink(SC_TG_APPLIED_PATH);
    track_gain_poll();
    assert(access(SC_TG_APPLIED_PATH, F_OK) != 0);              /* nothing applied, nothing published: no file yet */

    /* A feed that outlives Engine: records posted before this process started (posted_ns before the epoch, or none)
     * are a past session's tracks. They must not reach the faders, nor the badge, until stream-sync posts again. */
    for (int i = 0; i < 3; i++) {
        publish(0, SC_TG_VALID | SC_TG_PEAK_KNOWN, -14, -6);
        mapped[0].posted_ns = i == 0 ? 999 : i == 1 ? 0 : 1;    /* before the epoch; no time at all; long before */
        track_gain_poll();
        assert(fextra(0) == 1.0f && smoother_log[0].calls == 0);
        assert(access(SC_TG_APPLIED_PATH, F_OK) != 0);          /* and the badge hears nothing either */
    }
    memset(&mapped[0], 0, sizeof mapped[0]);                    /* the console's first post of this session replaces it */

    /* A record for channel 1: -14 LUFS, peak -6: +5 dB. The knob value 0.5 times the gain is the new target. */
    publish(0, SC_TG_VALID | SC_TG_PEAK_KNOWN, -14, -6);
    track_gain_poll();
    float lin = sc_tg_db_to_lin(5.0f);
    assert(fabsf(fextra(0) - lin) < 1e-6f && smoother_log[0].calls == 1 && fabsf(smoother_log[0].target - 0.5f * lin) < 1e-6f);
    track_gain_poll();
    assert(smoother_log[0].calls == 1);                         /* no change, no call */
    assert(smoother_log[1].calls == 0 && fextra(1) == 1.0f);    /* channel 2 has no record */
    /* The badge's record: the dB the hook applied (+5), the feed record's serial, written once. */
    struct sc_tg_applied ap, ap2;
    assert(rd_applied(0, &ap) && ap.flags == SC_TG_AP_ACTIVE && ap.applied_db == 5.0f && ap.serial == mapped[0].serial && ap.lufs == -14);
    track_gain_poll();
    assert(rd_applied(0, &ap2) && ap2.seq == ap.seq);           /* no change, no write */
    assert(!rd_applied(1, &ap2));                               /* channel 2 never had a record */

    /* The knob moves: Engine stores the new value and sets its own target from extra; a re-poll leaves it. */
    fknob(0, 0.25f);
    track_gain_poll();
    assert(smoother_log[0].calls == 1);

    /* The race: the knob moves at the instant the hook applies. Engine read the old extra (1.0), we stored the new
     * one, and Engine set its target after our set_target: the target carries the old gain. The next poll
     * re-targets (once), and a poll after that leaves it. */
    {
        float e = fextra(0), v = 0.4f;
        fset_value(0, v);
        memcpy(fake_fader[0].b + F_TARGET, &(float){v * 1.0f}, 4); /* old gain: no extra */
        assert(fabsf(ftarget(0) - v * e) > 0.01f);
        track_gain_poll();
        assert(smoother_log[0].calls == 2 && fabsf(ftarget(0) - v * e) < 1e-6f && fabsf(smoother_log[0].target - v * e) < 1e-6f);
        track_gain_poll();
        assert(smoother_log[0].calls == 2);
        /* a target that is not a number is also put right; a tolerance-sized difference is not */
        float nan_ = __builtin_nanf("");
        memcpy(fake_fader[0].b + F_TARGET, &nan_, 4);
        track_gain_poll();
        assert(smoother_log[0].calls == 3 && fabsf(ftarget(0) - v * e) < 1e-6f);
        float near = v * e * (1 + 5e-5f);
        memcpy(fake_fader[0].b + F_TARGET, &near, 4);
        track_gain_poll();
        assert(smoother_log[0].calls == 3);
        fknob(0, 0.25f);
        smoother_log[0].calls = 1;                                  /* back to the state the test continues from */
    }

    /* A level change reaches the faders at once (lim_poll_step ends with a poll): -6 lowers the gain by 6 dB. */
    settings("track_gain=-6\n");
    assert(fabsf(fextra(0) - sc_tg_db_to_lin(-1.0f)) < 1e-6f && smoother_log[0].calls == 2 &&
           fabsf(smoother_log[0].target - 0.25f * sc_tg_db_to_lin(-1.0f)) < 1e-6f);
    assert(rd_applied(0, &ap2) && ap2.applied_db == -1.0f && ap2.seq == ap.seq + 2 && ap2.serial == ap.serial);

    /* Line/Phono: back to 1.0; then the load's gain returns. */
    publish(0, SC_TG_VALID | SC_TG_PEAK_KNOWN | SC_TG_LINE, -14, -6);
    track_gain_poll();
    assert(fextra(0) == 1.0f && smoother_log[0].calls == 3);
    assert(rd_applied(0, &ap2) && ap2.flags == 0 && ap2.serial == mapped[0].serial);   /* the hook answered: no gain on a line */
    publish(0, SC_TG_VALID | SC_TG_PEAK_KNOWN, -14, -6);
    track_gain_poll();
    assert(fabsf(fextra(0) - sc_tg_db_to_lin(-1.0f)) < 1e-6f);

    /* Two channels are independent: channel 2 is a loud track with no peak, attenuated. */
    publish(1, SC_TG_VALID, -6, 0);
    track_gain_poll();
    assert(fabsf(fextra(1) - sc_tg_db_to_lin(-9.0f)) < 1e-6f && fabsf(smoother_log[1].target - 0.5f * sc_tg_db_to_lin(-9.0f)) < 1e-6f);
    assert(rd_applied(1, &ap2) && ap2.applied_db == -9.0f && !(ap2.flags & SC_TG_AP_LIMITED));
    /* A quiet track with a hot peak on channel 3: the ceiling holds the +15 dB wish at 6.1 + 0, and the badge says so. */
    *(uint32_t *)(mcc + 0xe8) = 2;
    *(void **)(trim + 0x50) = fake_fader[2].b;
    track_gain_register(trim, mcc);
    assert(tg_fader[2] == fake_fader[2].b);
    publish(2, SC_TG_VALID | SC_TG_PEAK_KNOWN, -30, 0);
    track_gain_poll();
    assert(rd_applied(2, &ap2) && ap2.flags == (SC_TG_AP_ACTIVE | SC_TG_AP_LIMITED) && fabsf(ap2.applied_db - 6.1f) < 1e-4f);
    /* A record the writer is in (seq odd): the last published record stays. */
    mapped[2].seq |= 1u;
    track_gain_poll();
    assert(rd_applied(2, &ap2) && fabsf(ap2.applied_db - 6.1f) < 1e-4f);
    mapped[2].seq++;

    /* Engine quits and its mixer is deleted: channel 3's fader is another object's memory now. Nothing is written there. */
    {
        unsigned char before[sizeof fake_fader[2].b];
        *(uintptr_t *)fake_fader[2].b = 0xdead;
        memcpy(before, fake_fader[2].b, sizeof before);
        const int calls = smoother_log[2].calls;
        publish(2, SC_TG_VALID | SC_TG_PEAK_KNOWN, -12, -9);
        track_gain_poll();
        assert(!memcmp(before, fake_fader[2].b, sizeof before) && smoother_log[2].calls == calls && !tg_fader[2]);
        *(uintptr_t *)fake_fader[2].b = tg.fader_vtable;            /* a new channel registers its own */
        track_gain_register(trim, mcc);
        track_gain_poll();
        assert(tg_fader[2] == fake_fader[2].b && smoother_log[2].calls == calls + 1);
    }

    /* Off puts every channel back to 1.0, at once. */
    settings("auto_gain=1\n");
    assert(tg_level == SC_TG_OFF && fextra(0) == 1.0f && fextra(1) == 1.0f && track_gain_wake_ms() == 0);
    assert(rd_applied(0, &ap2) && ap2.flags == 0 && ap2.serial == 0);   /* Off is published too: the badge hides */
    assert(rd_applied(2, &ap2) && ap2.flags == 0);
    unlink(SC_TG_APPLIED_PATH);
    assert(fabsf(smoother_log[0].target - 0.25f) < 1e-6f);      /* the target is the plain knob value again */

    /* The feature switched off by hook-disable (hf_on false) leaves the setting ignored. */
    tg.installed = 0;
    settings("track_gain=0\n");
    track_gain_poll();
    assert(tg_level == 0 && track_gain_wake_ms() == 0);        /* not installed: nothing to wake for */
    tg.installed = 1;
    settings("track_gain=off\n");
    assert(tg_level == SC_TG_OFF);
}

static uint32_t tg_test_master_const(void *host, void *context, int in_ch, const float *const *in,
                                      int out_ch, float *const *out, int frames) {
    (void)host; (void)context; (void)in_ch; (void)in;
    for (int ch = 0; ch < out_ch; ch++)
        for (int i = 0; i < frames; i++) out[ch][i] = (ch < 2) ? 0.4f : (ch < 4) ? 0.2f : 0.3f;
    return (uint32_t)out_ch;
}

static uint32_t tg_test_master_low(void *host, void *context, int in_ch, const float *const *in,
                                    int out_ch, float *const *out, int frames) {
    (void)host; (void)context; (void)in_ch; (void)in;
    for (int ch = 0; ch < out_ch; ch++)
        for (int i = 0; i < frames; i++) out[ch][i] = 0.05f;
    return (uint32_t)out_ch;
}

static void test_player_smoother_and_master_hook(void) {
    struct sc_tg_player_smoother sm = {0};
    float l[512], r[512];
    for (int i = 0; i < 512; i++) l[i] = r[i] = 0.5f;
    sc_tg_player_apply_planar(&sm, l, r, 512, 1.0f, 48000u);
    assert(sm.init == 1 && sm.cur == 1.0f && l[0] == 0.5f && r[511] == 0.5f);
    sc_tg_player_apply_planar(&sm, l, NULL, 0, 0.5f, 48000u);
    sc_tg_player_apply_planar(&sm, l, r, 64, NAN, 48000u);
    sc_tg_player_apply_planar(&sm, l, r, 64, -2.0f, 48000u);
    assert(sm.cur == 1.0f && l[0] == 0.5f);

    /* Ramp 1.0 -> 0.5 over 10 ms (480 samples at 48 kHz) then settle over 16 time constants. */
    sc_tg_player_apply_planar(&sm, l, r, 480, 0.5f, 48000u);
    assert(sm.cur < 0.72f && sm.cur > 0.65f && l[479] < 0.36f && fabsf(l[479] - r[479]) < 1e-6f);
    for (int b = 0; b < 16; b++) {
        for (int i = 0; i < 480; i++) l[i] = r[i] = 1.0f;
        sc_tg_player_apply_planar(&sm, l, r, 480, 0.5f, 48000u);
    }
    assert(fabs(sm.cur - 0.5) < 1e-6 && fabsf(l[479] - 0.5f) < 1e-6f);

    /* Player-mode Track Gain via track_gain_poll + hook_master_output + automatic Master Auto-Gain bypass. */
    void *saved_master = dsp_originals[DSP_MASTER];
    memset(&tg, 0, sizeof tg);
    if (tg_status_fd >= 0) { close(tg_status_fd); tg_status_fd = -1; }
    memset(tg_status, 0, sizeof tg_status);
    tg_applied_stale_gone = 0;
    memset(tg_player_smooth, 0, sizeof tg_player_smooth);
    for (unsigned i = 0; i < SC_TG_CHANNELS; i++) __atomic_store_n(&tg_player_target_bits[i], 0x3f800000u, __ATOMIC_RELAXED);
    memset(master_gain, 0, sizeof master_gain);
    memset(master_lim, 0, sizeof master_lim);
    tg.installed = 1;
    tg.player_mode = 1;
    tg.ceiling_db = -1.0f;
    tg_feed = mapped;
    tg_epoch_ns = 1000;
    tg_level = 0;
    four_deck_pad_on = 0;
    four_deck_route[0] = 0; four_deck_route[1] = 1;
    gain_enabled = 1;
    lim_enabled = 0;
    __atomic_store_n(&master_rate, 48000u, __ATOMIC_RELAXED);
    dsp_originals[DSP_MASTER] = (void *)tg_test_master_const;

    /* Ch 1 wants -6.02 dB (0.5x), Ch 2 wants -12.04 dB (0.25x), Ch 3 wants 0 dB (1.0x). */
    publish(0, SC_TG_VALID | SC_TG_PEAK_KNOWN, -9.0f + 6.0206f, -3.0f);
    publish(1, SC_TG_VALID | SC_TG_PEAK_KNOWN, -9.0f + 12.0412f, -3.0f);
    publish(2, SC_TG_VALID | SC_TG_PEAK_KNOWN, -9.0f, -6.0f);
    track_gain_poll();
    struct sc_tg_applied ap;
    assert(rd_applied(0, &ap) && (ap.flags & SC_TG_AP_ACTIVE) && fabsf(ap.applied_db - (-6.0206f)) < 1e-2f);
    assert(rd_applied(1, &ap) && (ap.flags & SC_TG_AP_ACTIVE) && fabsf(ap.applied_db - (-12.0412f)) < 1e-2f);

    static float m0[256], m1[256], m2[256], m3[256];
    float *out[4] = {m0, m1, m2, m3};
    for (int i = 0; i < 30; i++) hook_master_output(NULL, NULL, 0, NULL, 4, out, 256);
    assert(fabsf(m0[255] - 0.2f) < 1e-3f && fabsf(m1[255] - 0.2f) < 1e-3f);
    assert(fabsf(m2[255] - 0.05f) < 1e-3f && fabsf(m3[255] - 0.05f) < 1e-3f);

    /* Four-deck routing sends Deck 3 (ch 2, 1.0x) to Layer A (out[0..1]). */
    four_deck_pad_on = 1;
    four_deck_route[0] = 2; four_deck_route[1] = 1;
    for (int i = 0; i < 30; i++) hook_master_output(NULL, NULL, 0, NULL, 4, out, 256);
    assert(fabsf(m0[255] - 0.3f) < 1e-3f && fabsf(m2[255] - 0.05f) < 1e-3f);
    four_deck_pad_on = 0;

    /* Dynamic Master Auto-Gain bypass check in mixer mode: active Track Gain suppresses master_gain boost; Off restores it. */
    tg.player_mode = 0;
    dsp_originals[DSP_MASTER] = (void *)tg_test_master_low;
    memset(master_gain, 0, sizeof master_gain);
    tg_level = 0; gain_enabled = 1; lim_enabled = 0;
    for (int i = 0; i < 40; i++) hook_master_output(NULL, NULL, 0, NULL, 2, out, 256);
    assert(fabsf(m0[255] - 0.05f) < 1e-6f);
    tg_level = SC_TG_OFF;
    for (int i = 0; i < 200; i++) hook_master_output(NULL, NULL, 0, NULL, 2, out, 256);
    assert(m0[255] > 0.08f);
    /* Track Gain switched on in the middle of a song: Auto-Gain's boost goes back without a step (it was gone from one sample to the next), and then nothing of it is left. */
    float last = m0[255];
    tg_level = 0;
    for (int i = 0; i < 400; i++) {
        hook_master_output(NULL, NULL, 0, NULL, 2, out, 256);
        assert(fabsf(m0[0] - last) < 0.002f);
        last = m0[255];
    }
    assert(fabsf(m0[255] - 0.05f) < 1e-6f);
    /* The same with a song Track Gain has a gain for, 12 dB, and it comes 50 ms after the setting (a unit's own thread brings it): at no moment is the song louder than
     * it is to be. Both gains stood on it for a moment, 6 dB too much. With no gain for any song the boost goes slowly, as above. */
    tg.player_mode = 1;
    for (int late = 0; late <= 1; late++) {
        const int comes = late ? 9 : 0; /* blocks of 256 at 48 kHz */
        tg_level = SC_TG_OFF;
        publish(0, SC_TG_VALID | SC_TG_PEAK_KNOWN, -9.0f - 12.0412f, -26.0f);
        track_gain_poll();
        memset(master_gain, 0, sizeof master_gain);
        memset(gain_heard, 0, sizeof gain_heard);
        for (int i = 0; i < 3000; i++) hook_master_output(NULL, NULL, 0, NULL, 2, out, 256);
        assert(m0[255] > 0.14f && m0[255] < 0.142f); /* +9 dB */
        last = m0[255];
        tg_level = 0;
        float most = 0.0f;
        for (int i = 0; i < 400; i++) {
            if (i == comes) track_gain_poll();
            hook_master_output(NULL, NULL, 0, NULL, 2, out, 256);
            for (int k = 0; k < 256; k++) {
                assert(fabsf(m0[k] - last) < 0.002f);
                last = m0[k];
                if (i >= comes && last > most) most = last;
            }
        }
        assert(fabsf(last - 0.2f) < 1e-3f && most < 0.2f * 1.005f);
    }

    if (tg_status_fd >= 0) { close(tg_status_fd); tg_status_fd = -1; }
    unlink(SC_TG_APPLIED_PATH);
    dsp_originals[DSP_MASTER] = saved_master;
    memset(&tg, 0, sizeof tg);
    gain_enabled = 0; lim_enabled = 0;
    puts("player smoother + master output + auto-gain bypass ok");
}

#if defined(__arm__)
/* The BL stub with a fake constructor: it must run the constructor with the BL's arguments, call
 * track_gain_register(trim, mcc), return the constructor's value in r0 and run the displaced ldr r3,[r11,#-0xac]. */
static void *ctor_trim, *ctor_mcc;
static int ctor_r3;
static void *fake_ctor(void *trim, void *mcc, void *x, int one) {
    (void)x;
    ctor_trim = trim; ctor_mcc = mcc; ctor_r3 = one;
    return (char *)trim + 1; /* distinct from this: the stub must hand it back unchanged */
}
volatile uintptr_t obs_r0, obs_r3;
__attribute__((naked, noinline)) static void harness_resume(void) {
    __asm__ volatile(
        "ldr r2, =obs_r0\n"
        "str r0, [r2]\n"
        "ldr r2, =obs_r3\n"
        "str r3, [r2]\n"
        "add sp, sp, #256\n"
        "pop {r4-r11, pc}\n"
        ".ltorg\n");
}
__attribute__((naked, noinline)) static void harness(__attribute__((unused)) void *trim, __attribute__((unused)) void *mcc, __attribute__((unused)) void (*stub)(void)) {
    __asm__ volatile(
        "push {r4-r11, lr}\n"
        "sub sp, sp, #256\n"
        "add r11, sp, #200\n"
        "ldr r3, =0x4d4d\n"
        "str r3, [r11, #-0xac]\n"
        "mov r3, #1\n"
        "mov ip, r2\n"
        "mov r2, #0\n"
        "mov r4, #44\n"
        "mov r5, #55\n"
        "mov r6, #66\n"
        "bx ip\n"
        ".ltorg\n");
}
static void test_stub(void) {
    memset(&tg, 0, sizeof tg);
    memset(tg_fader, 0, sizeof tg_fader);
    tg.installed = 1;
    tg.fader_vtable = 0x1234500;
    tg.mcc_index = 0xe8; tg.trim_fader = 0x50;
    char mcc[0x100] = {0}, trim[0x60] = {0};
    *(uint32_t *)(mcc + 0xe8) = 2;
    *(void **)(trim + 0x50) = fake_fader[2].b;
    *(uintptr_t *)fake_fader[2].b = tg.fader_vtable;
    tg_stub_ctor = (uintptr_t)fake_ctor;
    tg_stub_return = (uintptr_t)harness_resume;
    harness(trim, mcc, track_gain_stub);
    assert(ctor_trim == trim && ctor_mcc == mcc && ctor_r3 == 1);
    assert(obs_r0 == (uintptr_t)trim + 1);
    assert(obs_r3 == 0x4d4d);
    assert(tg_fader[2] == fake_fader[2].b);
}
#endif

#if defined(__aarch64__)
static void set_board_az04(const char *code) {
    static char path[] = "/tmp/trackgain-board-az04-XXXXXX";
    static int made;
    if (!made) { int fd = mkstemp(path); assert(fd >= 0); close(fd); made = 1; }
    FILE *f = fopen(path, "w");
    assert(f);
    fprintf(f, "%s\n", code);
    fclose(f);
    product_code_path = path;
}

static void set_conf_az04(const char *text) {
    static char path[] = "/tmp/trackgain-conf-az04-XXXXXX";
    static int made;
    if (!made) { int fd = mkstemp(path); assert(fd >= 0); close(fd); made = 1; }
    if (!text) { unlink(path); four_deck_settings = path; return; }
    FILE *f = fopen(path, "w");
    assert(f);
    fputs(text, f);
    fclose(f);
    four_deck_settings = path;
}
#endif

#if defined(__arm__)
/* Copies the Engine's PT_LOAD segments to anonymous memory (a stand-in for the loaded Engine) and runs
 * install_track_gain on it. */
static uintptr_t load_image(const unsigned char *d, uint32_t phoff, unsigned phentsize, unsigned phnum, size_t *span) {
    uint32_t top = 0;
    for (unsigned k = 0; k < phnum; k++) {
        const uint32_t *ph = (const uint32_t *)(d + phoff + k * phentsize);
        if (ph[0] == 1 && ph[2] + ph[5] > top) top = ph[2] + ph[5];
    }
    *span = (top + 0xfffu) & ~0xfffu;
    void *m = mmap(NULL, *span, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(m != MAP_FAILED);
    for (unsigned k = 0; k < phnum; k++) {
        const uint32_t *ph = (const uint32_t *)(d + phoff + k * phentsize);
        if (ph[0] == 1) memcpy((char *)m + ph[2], d + ph[1], ph[4]);
    }
    return (uintptr_t)m;
}

static void set_board(const char *code) {
    static char path[] = "/tmp/trackgain-board-XXXXXX";
    static int made;
    if (!made) { int fd = mkstemp(path); assert(fd >= 0); close(fd); made = 1; }
    FILE *f = fopen(path, "w");
    assert(f);
    fprintf(f, "%s\n", code);
    fclose(f);
    product_code_path = path;
}

/* settings.conf for install_track_gain, which reads it once at Engine start (NULL: no file). */
static void set_conf(const char *text) {
    static char path[] = "/tmp/trackgain-conf-XXXXXX";
    static int made;
    if (!made) { int fd = mkstemp(path); assert(fd >= 0); close(fd); made = 1; }
    if (!text) { unlink(path); four_deck_settings = path; return; }
    FILE *f = fopen(path, "w");
    assert(f);
    fputs(text, f);
    fclose(f);
    four_deck_settings = path;
}

/* Everything install_track_gain may write: the bytes it patches, the hook's own state, the files under /run. */
static int stderr_has(const char *log, const char *needle) {
    FILE *f = fopen(log, "r");
    char buf[8192];
    size_t n = f ? fread(buf, 1, sizeof buf - 1, f) : 0;
    if (f) fclose(f);
    buf[n] = 0;
    return strstr(buf, needle) != NULL;
}

static void test_install_on_image(const unsigned char *d, uint32_t phoff, unsigned phentsize, unsigned phnum, const struct engine_build *b) {
    /* Every enabled armhf board installs on an Engine with verified sites: Gen-2 mixers, Gen-1 mixers, and standalone
     * players (digital per-deck smoother in hook_master_output); look-alikes and corrupted guards leave the Engine stock. */
    struct { const char *board; int corrupt; int want; int player; float ceiling; } cases[] = {
        {"JP21", 0, 1, 0, 6.1f}, {"JP20", 0, 1, 0, 6.1f}, {"JC11S", 0, 1, 0, 11.57f}, {"JP11S", 0, 1, 0, 5.94f}, {"NH08S", 0, 1, 0, 3.94f}, {"NH10", 0, 1, 0, 3.94f},
        {"JC11", 0, 1, 0, 10.005f}, {"JC16", 0, 1, 0, 5.375f}, {"JP11", 0, 1, 0, 4.375f}, {"NH08", 0, 1, 0, 2.375f},
        {"JP07", 0, 1, 1, -1.0f}, {"JP08", 0, 1, 1, -1.0f}, {"JP13", 0, 1, 1, -1.0f}, {"JP14", 0, 1, 1, -1.0f},
        {"JP21X", 0, 0, 0, 0}, {"NH09", 0, 0, 0, 0}, {"unknown99", 0, 0, 0, 0},
        {"JP07", 8, 0, 1, 0},
        {"JP21", 1, 0, 0, 0}, {"JP21", 2, 0, 0, 0}, {"JP21", 3, 0, 0, 0}, {"JP21", 4, 0, 0, 0}, {"JP21", 5, 0, 0, 0}, {"JP21", 6, 0, 0, 0}, {"JP21", 7, 0, 0, 0},
    };
    char log[] = "/tmp/trackgain-log-XXXXXX";
    { int lfd = mkstemp(log); assert(lfd >= 0); close(lfd); }
    for (unsigned i = 0; i < sizeof cases / sizeof *cases; i++) {
        size_t span;
        uintptr_t base = load_image(d, phoff, phentsize, phnum, &span);
        /* corrupt one guard at a time: (1..7) mixer trim guards, (8) player DSP_MASTER prologue */
        switch (cases[i].corrupt) {
        case 1: *(uint8_t *)(base + b->tg_bl_site + 3) ^= 1; break;
        case 2: *(uint8_t *)(base + b->tg_bl_site - 0x10) ^= 1; break;
        case 3: *(uint8_t *)(base + b->tg_bl_site + 4) ^= 1; break;
        case 4: *(uint8_t *)(base + b->tg_ctor_fn) ^= 1; break;
        case 5: *(uint8_t *)(base + b->tg_setpos_fn + 11) ^= 1; break;
        case 6: *(uint8_t *)(base + b->tg_settarget_fn + 5) ^= 1; break;
        case 7: *(uintptr_t *)(base + b->tg_fader_vtable) ^= 4; break; /* slot 0 no longer setPosition (before the relocation below) */
        case 8: *(uint8_t *)(base + b->dsp[DSP_MASTER]) ^= 1; break;
        }
        *(uintptr_t *)(base + b->tg_fader_vtable) += base; /* the one relocation the dynamic loader makes that matters here */
        uint32_t before[2];
        memcpy(before, (void *)(base + b->tg_bl_site), 8);
        memset(&tg, 0, sizeof tg);
        hf_reload();
        select_build(b);
        set_board(cases[i].board);
        set_conf("track_gain=0\n");
        fflush(stderr);
        int saved = dup(2);
        assert(freopen(log, "w", stderr));
        int r = install_track_gain(base, 4096);
        fflush(stderr);
        dup2(saved, 2);
        close(saved);
        uint32_t after[2];
        memcpy(after, (void *)(base + b->tg_bl_site), 8);
        assert(!stderr_has(log, "applied 0x")); /* the release gate counts those lines: this feature adds none */
        if (cases[i].want && !cases[i].player) {
            assert(r == TG_INSTALLED && tg.installed && !tg.player_mode && fabsf(tg.ceiling_db - cases[i].ceiling) < 1e-4f && tg.set_target == (void (*)(void *, float))(base + b->tg_settarget_fn));
            assert(after[0] == 0xe51ff004u && after[1] == (uint32_t)(uintptr_t)track_gain_stub);
            assert(tg_stub_return == base + b->tg_bl_site + 8 && tg_stub_ctor == base + b->tg_ctor_fn);
            assert(hf_live_mask == UINT64_C(1) << HF_TRACK_GAIN);
        } else if (cases[i].want && cases[i].player) {
            assert(r == TG_INSTALLED && tg.installed && tg.player_mode && fabsf(tg.ceiling_db - cases[i].ceiling) < 1e-4f);
            assert(!memcmp(before, after, 8));
            assert(hf_live_mask == UINT64_C(1) << HF_TRACK_GAIN);
        } else {
            assert(r == TG_NOT_AVAILABLE && !tg.installed && !memcmp(before, after, 8) && !hf_live_mask);
        }
        munmap((void *)base, span);
    }
    /* Off on a standalone player returns TG_WAITING without touching the image. */
    {
        size_t span;
        uintptr_t base = load_image(d, phoff, phentsize, phnum, &span);
        *(uintptr_t *)(base + b->tg_fader_vtable) += base;
        memset(&tg, 0, sizeof tg);
        hf_reload();
        select_build(b);
        set_board("JP07");
        set_conf("track_gain=off\n");
        assert(install_track_gain(base, 4096) == TG_WAITING && !tg.installed && !hf_live_mask);
        munmap((void *)base, span);
    }
    unlink(log);
    /* Off when Engine starts: nothing is installed, nothing is written, and the feature is still "available" (the console and
     * the deck offer a restart when the setting is turned on). The last track_gain= line wins, as in lim_poll_step. */
    struct { const char *conf; int on; } offs[] = {
        {NULL, 0}, {"", 0}, {"master_limiter=1\n", 0}, {"track_gain=off\n", 0}, {"track_gain=\n", 0}, {"track_gain=-9\n", 0},
        {"track_gain=0\ntrack_gain=off\n", 0}, {"track_gain=-3\n", 1}, {"track_gain=-6\r\n", 1}, {"track_gain=0", 1},
        {"track_gain=off\ntrack_gain=-6\n", 1}, {"master_limiter=1\ntrack_gain=0\nauto_gain=1\n", 1},
    };
    for (unsigned i = 0; i < sizeof offs / sizeof *offs; i++) {
        size_t span;
        uintptr_t base = load_image(d, phoff, phentsize, phnum, &span);
        *(uintptr_t *)(base + b->tg_fader_vtable) += base;
        uint8_t *snap = malloc(span);
        assert(snap);
        memcpy(snap, (void *)base, span);                /* the whole image, to prove nothing in it changed */
        memset(&tg, 0, sizeof tg);
        memset(tg_fader, 0, sizeof tg_fader);
        tg_feed = NULL;
        hf_reload();
        build = b;
        set_board(i & 1 ? "JC11S" : "JP21");              /* two Gen-2 boards */
        set_conf(offs[i].conf);
        unlink(SC_TG_APPLIED_PATH);
        int r = install_track_gain(base, 4096);
        if (offs[i].on) {
            assert(r == TG_INSTALLED && tg.installed && hf_live_mask);
        } else {
            assert(r == TG_WAITING && !tg.installed && !hf_live_mask && !tg.set_target);
            assert(!memcmp(snap, (void *)base, span));  /* no patch, no trampoline */
            /* the poll thread has nothing to do and touches no file */
            int fd = open(SC_TG_APPLIED_PATH, O_CREAT | O_WRONLY, 0644);
            assert(fd >= 0);
            close(fd);
            tg_applied_stale_gone = 0;
            tg_level = 0;
            track_gain_poll();
            assert(access(SC_TG_APPLIED_PATH, F_OK) == 0 && !tg_applied_stale_gone && !tg_feed && track_gain_wake_ms() == 0);
            unlink(SC_TG_APPLIED_PATH);
            tg_level = SC_TG_OFF;
        }
        free(snap);
        munmap((void *)base, span);
    }
    /* What the hook publishes: live=track-gain only when it patched the Engine. */
    {
        char state[] = "/tmp/trackgain-state-XXXXXX";
        int fd = mkstemp(state);
        assert(fd >= 0);
        close(fd);
        hf_state_path = state;
        size_t span;
        uintptr_t base = load_image(d, phoff, phentsize, phnum, &span);
        *(uintptr_t *)(base + b->tg_fader_vtable) += base;
        for (int on = 0; on < 2; on++) {
            memset(&tg, 0, sizeof tg);
            hf_reload();
            build = b;
            set_board("JP21");
            set_conf(on ? "track_gain=0\n" : "track_gain=off\n");
            assert(install_track_gain(base, 4096) == (on ? TG_INSTALLED : TG_WAITING));
            hf_publish();
            char text[512] = "";
            FILE *f = fopen(state, "r");
            assert(f);
            size_t n = fread(text, 1, sizeof text - 1, f);
            text[n] = 0;
            fclose(f);
            assert(!strstr(text, "track-gain,") && !strstr(text, "=track-gain\noff") && !strstr(text, "off=track-gain"));
            assert((strstr(text, "live=track-gain\n") != NULL) == on);
        }
        unlink(state);
        hf_state_path = HOOK_FEATURES_STATE_PATH;
        munmap((void *)base, span);
    }
    memset(&tg, 0, sizeof tg);
    hf_reload();
    product_code_path = "/sys/firmware/devicetree/base/inmusic,product-code";
    puts("install: every enabled board patched; Off at start, AZ04 boards, players and every corrupted guard left stock");
}
#endif

/* --- the real Engine ------------------------------------------------------------------------------------------ */
/* The Build ID of an Engine file (the 20 bytes of its NT_GNU_BUILD_ID note), or NULL. */
static const unsigned char *elf_build_id(const unsigned char *d, long size) {
    static const unsigned char head[16] = {4, 0, 0, 0, 20, 0, 0, 0, 3, 0, 0, 0, 'G', 'N', 'U', 0};
    for (long i = 0; i + 36 <= size && i < 4096; i += 4)
        if (!memcmp(d + i, head, sizeof head)) return d + i + 16;
    return NULL;
}

static void check_engine(const char *path) {
    FILE *f = fopen(path, "rb");
    assert(f);
    fseek(f, 0, SEEK_END);
    long size = ftell(f);
    rewind(f);
    unsigned char *d = malloc((size_t)size);
    assert(d && fread(d, 1, (size_t)size, f) == (size_t)size);
    fclose(f);
#if defined(__aarch64__)
    assert(!memcmp(d, "\x7f""ELF\x02", 5));
    uint64_t shoff = *(uint64_t *)(d + 0x28);
    unsigned shentsize = *(uint16_t *)(d + 0x3a), shnum = *(uint16_t *)(d + 0x3c);
    uint64_t phoff = *(uint64_t *)(d + 0x20);
    unsigned phentsize = *(uint16_t *)(d + 0x36), phnum = *(uint16_t *)(d + 0x38);
    const unsigned char *id = elf_build_id(d, size);
    assert(id);
    const struct engine_build *b = NULL;
    for (unsigned i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++)
        if (!memcmp(engine_builds[i].id, id, 20)) b = &engine_builds[i];
    assert(b && b->tg_bl_site && !strcmp(b->name, "5.4.0-az04"));
#define VA64(va) ({ const unsigned char *p_ = NULL; for (unsigned k = 0; k < phnum; k++) { \
        const uint64_t *ph = (const uint64_t *)(d + phoff + k * phentsize); \
        uint32_t pt = *(const uint32_t *)ph; \
        if (pt == 1 && (va) >= ph[2] && (va) < ph[2] + ph[4]) p_ = d + ph[1] + ((va) - ph[2]); } assert(p_); p_; })
    assert(!memcmp(VA64(b->tg_bl_site - 4), b->tg_site_words, sizeof b->tg_site_words));
    assert(!memcmp(VA64(b->tg_ctor_fn), b->tg_ctor_prefix16, sizeof b->tg_ctor_prefix16));
    assert(!memcmp(VA64(b->tg_setpos_fn), b->tg_setpos_prefix, sizeof b->tg_setpos_prefix));
    assert(!memcmp(VA64(b->tg_settarget_fn), b->tg_settarget_prefix, sizeof b->tg_settarget_prefix));
    assert(sc_tg_a64_bl_target(*(const uint32_t *)VA64(b->tg_bl_site), b->tg_bl_site) == b->tg_ctor_fn);
    assert(*(const uint32_t *)VA64(b->tg_bl_site - 4) == 0x52800023u); /* mov w3, #1 */
    uint64_t rel_addend = 0; int rel_found = 0;
    for (unsigned i = 0; i < shnum && !rel_found; i++) {
        const unsigned char *sh = d + shoff + i * shentsize;
        uint32_t shtype = *(const uint32_t *)(sh + 4);
        if (shtype != 4 /* SHT_RELA */) continue;
        uint64_t roff = *(const uint64_t *)(sh + 24), rsz = *(const uint64_t *)(sh + 32);
        uint64_t rent = *(const uint64_t *)(sh + 56);
        if (rent != 24) continue;
        for (uint64_t off = 0; off + 24 <= rsz; off += 24) {
            uint64_t r_offset = *(const uint64_t *)(d + roff + off);
            uint64_t r_info = *(const uint64_t *)(d + roff + off + 8);
            int64_t r_addend = *(const int64_t *)(d + roff + off + 16);
            if (r_offset == b->tg_fader_vtable && (uint32_t)r_info == 1027 /* R_AARCH64_RELATIVE */) {
                rel_addend = (uint64_t)r_addend; rel_found = 1; break;
            }
        }
    }
    assert(rel_found && rel_addend == b->tg_setpos_fn);
#undef VA64
    free(d);
    printf("engine build table matches %s (%s)\n", path, b->name);
#else
    assert(!memcmp(d, "\x7f""ELF\x01", 5));
    uint32_t phoff = *(uint32_t *)(d + 0x1c);
    unsigned phentsize = *(uint16_t *)(d + 0x2a), phnum = *(uint16_t *)(d + 0x2c);
    const unsigned char *id = elf_build_id(d, size);
    assert(id);
    const struct engine_build *b = NULL;
    for (unsigned i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++)
        if (!memcmp(engine_builds[i].id, id, 20)) b = &engine_builds[i];
    /* Only these two Engines have sites; the table must name each of them. */
    assert(b && b->tg_bl_site && (!strcmp(b->name, "5.4.0-sclive4") || !strcmp(b->name, "5.4.0")));
    /* Where the constructor stores 1.0f at fader+0x40, per Engine: `str rN,[rM,#64]` with rN = 1.0f. */
    const uint32_t one_site = !strcmp(b->name, "5.4.0") ? 0x1c50170u : 0x1cddc04u;
    const unsigned char one_insn[2][4] = {{0x40, 0xa0, 0x84, 0xe5} /* str r10,[r4,#64] */, {0x40, 0x90, 0x87, 0xe5} /* str r9,[r7,#64] */};
#define VA(va) ({ const unsigned char *p_ = NULL; for (unsigned k = 0; k < phnum; k++) { const uint32_t *ph = (const uint32_t *)(d + phoff + k * phentsize); \
        if (ph[0] == 1 && (va) >= ph[2] && (va) < ph[2] + ph[4]) p_ = d + ph[1] + ((va) - ph[2]); } assert(p_); p_; })
    assert(!memcmp(VA(b->tg_bl_site - 0x10), b->tg_site_words, 4));
    assert(!memcmp(VA(b->tg_bl_site), b->tg_site_words + 4, 8));
    assert(!memcmp(VA(b->tg_ctor_fn), b->tg_ctor_prefix, 8));
    assert(!memcmp(VA(b->tg_setpos_fn), b->tg_setpos_prefix, 12));
    assert(!memcmp(VA(b->tg_settarget_fn), b->tg_settarget_prefix, 12));
    assert(sc_tg_bl_target(*(const uint32_t *)VA(b->tg_bl_site), b->tg_bl_site) == b->tg_ctor_fn);
    assert(*(const uint32_t *)VA(b->tg_fader_vtable) == b->tg_setpos_fn); /* slot 0 of the vtable: setPosition */
    /* setPosition is the same code on both Engines, up to the literal pool address and the branch to setTarget (the last
     * word): it reads the extra gain with `vldr s0,[r3,#64]`, stores the value with `vstr s15,[r3,#56]` and multiplies
     * (`vmul.f32 s0,s15,s0`), then tail-calls setTarget with r0 = fader + 8. */
    {
        static const uint32_t want[] = {0xe5d02044, 0xe52db004, 0xedd07a0f, 0xe28db000, 0xe1a03000, 0xe3520000, 0x0a00000d,
                                        0xe59f2048, 0xe261107f, 0xe6ef1071, 0xe08f2002, 0xe0822101, 0xed927a00, 0xee677a87,
                                        0xed930a10, 0xe2830008, 0xedc37a0e, 0xee270a80, 0xe28bd000, 0xe49db004};
        assert(!memcmp(VA(b->tg_setpos_fn), want, sizeof want));
        assert(sc_tg_bl_target(0xeb000000u | (*(const uint32_t *)VA(b->tg_setpos_fn + 80) & 0xffffff), b->tg_setpos_fn + 80) == b->tg_settarget_fn);
        assert((*(const uint32_t *)VA(b->tg_setpos_fn + 80) >> 24) == 0xea); /* b setTarget */
    }
    /* The extra gain is 1.0f and written by the constructor only: `str r,[r,#0x40]` with r = 1.0f. */
    assert(!memcmp(VA(one_site), one_insn[!strcmp(b->name, "5.4.0") ? 0 : 1], 4));
    /* The BL is the one whose r3 is 1: the only other TrimControl construction, the sampler's, passes r3 = 5. */
    assert(*(const uint32_t *)VA(b->tg_bl_site - 0x10) == 0xe3a03001u);
#if defined(__arm__)
    test_install_on_image(d, phoff, phentsize, phnum, b);
#endif
    free(d);
    printf("engine build table matches %s (%s)\n", path, b->name);
#endif
}

#if defined(__aarch64__)
static void test_az04_install(void) {
    /* Verify A64 BL decoder and full AZ04 install_track_gain lifecycle on JP24 and RMZ2 against a sparse 5.4.0-az04 image. */
    const struct engine_build *b = &engine_builds[0];
    assert(!strcmp(b->name, "5.4.0-az04"));
    assert(sc_tg_a64_bl_target(0x940194dbu, b->tg_bl_site) == b->tg_ctor_fn);
    assert(sc_tg_a64_bl_target(0x140194dbu, b->tg_bl_site) == 0); /* B, not BL */

    const size_t img_len = 0x2f00000;
    uchar *img = mmap(NULL, img_len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(img != MAP_FAILED);
    uintptr_t base = (uintptr_t)img;
    struct { const char *board; int corrupt; int off; int want; float ceil; } cases[] = {
        {"JP24", 0, 1, TG_WAITING, 0},
        {"JP24", 0, 0, TG_INSTALLED, 3.375f},
        {"RMZ2", 0, 0, TG_INSTALLED, 6.075f},
        {"JP07", 0, 0, TG_NOT_AVAILABLE, 0},
        {"unknown99", 0, 0, TG_NOT_AVAILABLE, 0},
        {"JP24", 1, 0, TG_NOT_AVAILABLE, 0},
        {"JP24", 2, 0, TG_NOT_AVAILABLE, 0},
        {"JP24", 3, 0, TG_NOT_AVAILABLE, 0},
        {"JP24", 4, 0, TG_NOT_AVAILABLE, 0},
        {"JP24", 5, 0, TG_NOT_AVAILABLE, 0},
    };
    for (unsigned i = 0; i < sizeof cases / sizeof *cases; i++) {
        memcpy(img + b->tg_bl_site - 4, b->tg_site_words, sizeof b->tg_site_words);
        memcpy(img + b->tg_ctor_fn, b->tg_ctor_prefix16, sizeof b->tg_ctor_prefix16);
        memcpy(img + b->tg_setpos_fn, b->tg_setpos_prefix, sizeof b->tg_setpos_prefix);
        memcpy(img + b->tg_settarget_fn, b->tg_settarget_prefix, sizeof b->tg_settarget_prefix);
        uintptr_t vtable_slot = base + b->tg_setpos_fn;
        memcpy(img + b->tg_fader_vtable, &vtable_slot, sizeof vtable_slot);
        switch (cases[i].corrupt) {
        case 1: img[b->tg_bl_site - 4] ^= 1; break;
        case 2: img[b->tg_ctor_fn] ^= 1; break;
        case 3: img[b->tg_setpos_fn] ^= 1; break;
        case 4: img[b->tg_settarget_fn] ^= 1; break;
        case 5: { uintptr_t bad = vtable_slot + 4; memcpy(img + b->tg_fader_vtable, &bad, sizeof bad); } break;
        }
        memset(&tg, 0, sizeof tg);
        tg_ctor_az04_original = NULL;
        hf_reload();
        select_build(b);
        set_board_az04(cases[i].board);
        set_conf_az04(cases[i].off ? "track_gain=off\n" : "track_gain=0\n");
        int r = install_track_gain(base, 4096);
        assert(r == cases[i].want);
        if (cases[i].want == TG_INSTALLED) {
            assert(tg.installed && !tg.player_mode && fabsf(tg.ceiling_db - cases[i].ceil) < 1e-4f);
            assert(tg_ctor_az04_original != NULL);
            const uint32_t *pat = (const uint32_t *)(img + b->tg_ctor_fn);
            uint64_t target = 0; memcpy(&target, &pat[2], 8);
            assert(pat[0] == 0x58000050u && pat[1] == 0xd61f0200u && target == (uint64_t)(uintptr_t)hook_tg_ctor_az04);
            assert(hf_live_mask == UINT64_C(1) << HF_TRACK_GAIN);
        } else {
            assert(!tg.installed && !hf_live_mask);
        }
        mprotect(img, img_len, PROT_READ | PROT_WRITE);
    }
    /* Exercise hook_tg_ctor_az04 filtering (kind=1 registers, kind=5 ignored) without calling into unmapped body. */
    memset(&tg, 0, sizeof tg);
    memset(tg_fader, 0, sizeof tg_fader);
    tg.installed = 1;
    tg.fader_vtable = base + b->tg_fader_vtable;
    tg.mcc_index = b->tg_mcc_index;
    tg.trim_fader = b->tg_trim_fader;
    tg_ctor_az04_original = NULL;
    char mcc0[0x200] = {0}, mcc1[0x200] = {0}, trim0[0xa0] = {0}, trim1[0xa0] = {0};
    uintptr_t vptr = tg.fader_vtable;
    static char fake_f0[104], fake_f1[104];
    memcpy(fake_f0, &vptr, sizeof vptr);
    memcpy(fake_f1, &vptr, sizeof vptr);
    *(uint32_t *)(mcc0 + b->tg_mcc_index) = 0;
    *(void **)(trim0 + b->tg_trim_fader) = fake_f0;
    *(uint32_t *)(mcc1 + b->tg_mcc_index) = 1;
    *(void **)(trim1 + b->tg_trim_fader) = fake_f1;
    hook_tg_ctor_az04(trim0, mcc0, NULL, 1u, 0.0f);
    hook_tg_ctor_az04(trim1, mcc1, NULL, 5u, 0.0f); /* sampler kind=5 must be ignored */
    assert(tg_fader[0] == fake_f0 && tg_fader[1] == NULL);
    munmap(img, img_len);
    puts("az04: Track Gain on Load verified on JP24/RMZ2 (trampoline + kind filter)");
}
#endif

int main(int argc, char **argv) {
    test_gain_cases();
    test_applied_make();
    test_boards();
    test_db_to_lin();
    test_setting_line();
    test_bl_target();
    test_seqlock();
    test_chan_update();
    test_hook_side();
    test_player_smoother_and_master_hook();
#if defined(__aarch64__)
    test_az04_install();
#endif
#if defined(__arm__)
    test_stub();
    puts("stub ok");
#endif
    if (argc > 1) check_engine(argv[1]);
    puts("test_trackgain: ok");
    return 0;
}
