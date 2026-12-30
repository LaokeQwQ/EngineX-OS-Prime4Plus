/* #336 S13: master-bus NaN/Inf sanitization (even with limiter & auto-gain off)
 * and bounded ALSA snd_pcm_writei -EBADFD recovery.
 *
 * Build & run on build host (native AArch64 and armhf):
 *   gcc -std=gnu11 -O2 -Wall -Wextra -U_FORTIFY_SOURCE tools/ui-mod/test_s13_audio_guards.c -ldl -lpthread -lm -o /tmp/test_s13 && /tmp/test_s13
 */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"
#include "test_alsa_playback.h"
#include <assert.h>
#include <math.h>
#include <stdio.h>
#include <string.h>

static uint32_t fake_master_with_nonfinite(void *host, void *ctx, int in_ch, const float *const *in,
                                           int out_ch, float *const *out, int frames) {
    (void)host; (void)ctx; (void)in_ch; (void)in;
    for (int ch = 0; ch < out_ch; ch++) {
        for (int i = 0; i < frames; i++) out[ch][i] = 0.25f * (float)(ch + 1);
    }
    if (out_ch >= 2 && frames >= 8) {
        out[0][1] = NAN;
        out[0][2] = INFINITY;
        out[0][3] = -INFINITY;
        out[1][4] = NAN;
        out[1][5] = INFINITY;
    }
    if (out_ch >= 4 && frames >= 8) {
        out[2][0] = -INFINITY;
        out[3][7] = NAN;
    }
    return 0;
}

static void test_master_sanitizes_with_limiter_off(void) {
    dsp_originals[DSP_MASTER] = (void *)fake_master_with_nonfinite;
    four_deck_pad_on = 0;
    gain_enabled = 0;
    lim_enabled = 0;
    bt_send_orig = NULL;
    live_tap.on = 0;

    float b0[16], b1[16], b2[16], b3[16];
    float *out[4] = {b0, b1, b2, b3};
    assert(hook_master_output(NULL, NULL, 0, NULL, 4, out, 16) == 0);

    for (int ch = 0; ch < 4; ch++) {
        for (int i = 0; i < 16; i++) {
            assert(isfinite(out[ch][i]));
        }
    }
    assert(out[0][1] == 0.0f && out[0][2] == 0.0f && out[0][3] == 0.0f);
    assert(out[1][4] == 0.0f && out[1][5] == 0.0f);
    assert(out[2][0] == 0.0f && out[3][7] == 0.0f);
    /* Finite samples must remain bit-exact when limiter and auto-gain are off. */
    assert(out[0][0] == 0.25f && out[1][0] == 0.50f && out[2][1] == 0.75f && out[3][0] == 1.0f);
    puts("S13 master sanitizer (limiter/gain off): PASS");
}

static void test_master_sanitizes_before_gain_and_limiter(void) {
    dsp_originals[DSP_MASTER] = (void *)fake_master_with_nonfinite;
    gain_enabled = 1;
    lim_enabled = 1;
    memset(master_gain, 0, sizeof master_gain);
    memset(master_lim, 0, sizeof master_lim);

    float b0[16], b1[16];
    float *out[2] = {b0, b1};
    for (int block = 0; block < 4; block++) {
        assert(hook_master_output(NULL, NULL, 0, NULL, 2, out, 16) == 0);
        for (int ch = 0; ch < 2; ch++)
            for (int i = 0; i < 16; i++)
                assert(isfinite(out[ch][i]));
    }
    gain_enabled = 0;
    lim_enabled = 0;
    puts("S13 master sanitizer (before gain/limiter): PASS");
}

struct mock_pcm {
    int state;
    long first_rc;
    long retry_rc;
    int prepare_rc;
    int resume_rc;
    int write_calls;
    int prepare_calls;
    int resume_calls;
};

static long mock_writei(void *pcm, const void *buf, unsigned long size) {
    (void)buf; (void)size;
    struct mock_pcm *m = (struct mock_pcm *)pcm;
    m->write_calls++;
    return m->write_calls == 1 ? m->first_rc : m->retry_rc;
}
static int mock_state(void *pcm) { return ((struct mock_pcm *)pcm)->state; }
static int mock_prepare(void *pcm) {
    struct mock_pcm *m = (struct mock_pcm *)pcm;
    m->prepare_calls++;
    if (m->prepare_rc >= 0) m->state = 2; /* PREPARED */
    return m->prepare_rc;
}

static void test_alsa_ebadfd_recovery(void) {
    /* 1. SETUP (st == 1) + -EBADFD -> prepare once, retry once, succeeds. */
    {
        struct mock_pcm m = {.state = 1, .first_rc = -EBADFD, .retry_rc = 256, .prepare_rc = 0};
        alsa_recov_reset(&m);
        long rc = alsa_writei_recover(&m, "x", 256, mock_writei, mock_state, mock_prepare);
        assert(rc == 256 && m.prepare_calls == 1 && m.write_calls == 2);
    }
    /* 2. Consecutive SETUP recovery cap (max 3 without a normal healthy write):
     *    prevents reviving an intentionally stopped stream during shutdown/standby/switch. */
    {
        struct mock_pcm m = {.state = 1, .first_rc = -EBADFD, .retry_rc = 256, .prepare_rc = 0};
        alsa_recov_reset(&m);
        for (int i = 0; i < ALSA_RECOV_MAX_STREAK; i++) {
            m.state = 1;
            m.write_calls = 0;
            long rc = alsa_writei_recover(&m, "x", 256, mock_writei, mock_state, mock_prepare);
            assert(rc == 256 && m.prepare_calls == i + 1 && m.write_calls == 2);
        }
        /* 4th consecutive SETUP -EBADFD hits the cap: must NOT call prepare or retry. */
        m.state = 1;
        m.write_calls = 0;
        long rc = alsa_writei_recover(&m, "x", 256, mock_writei, mock_state, mock_prepare);
        assert(rc == -EBADFD && m.prepare_calls == ALSA_RECOV_MAX_STREAK && m.write_calls == 1);

        /* One normal healthy write resets the streak so future transient glitches recover. */
        m.state = 3;
        m.first_rc = 256;
        m.write_calls = 0;
        assert(alsa_writei_recover(&m, "x", 256, mock_writei, mock_state, mock_prepare) == 256);
        m.state = 1;
        m.first_rc = -EBADFD;
        m.write_calls = 0;
        rc = alsa_writei_recover(&m, "x", 256, mock_writei, mock_state, mock_prepare);
        assert(rc == 256 && m.prepare_calls == ALSA_RECOV_MAX_STREAK + 1 && m.write_calls == 2);
    }
    /* 3. Non-SETUP states (OPEN=0, XRUN=4, DRAINING=5, PAUSED=6, SUSPENDED=7, DISCONNECTED=8)
     *    with -EBADFD -> never prepare, never retry. */
    int untouched[] = {0, 4, 5, 6, 7, 8};
    for (unsigned i = 0; i < sizeof untouched / sizeof *untouched; i++) {
        struct mock_pcm m = {.state = untouched[i], .first_rc = -EBADFD, .retry_rc = 256};
        alsa_recov_reset(&m);
        long rc = alsa_writei_recover(&m, "x", 256, mock_writei, mock_state, mock_prepare);
        assert(rc == -EBADFD && m.prepare_calls == 0 && m.write_calls == 1);
    }
    /* 4. Persistent prepare failure -> single attempt, no loop. */
    {
        struct mock_pcm m = {.state = 1, .first_rc = -EBADFD, .prepare_rc = -EIO};
        alsa_recov_reset(&m);
        long rc = alsa_writei_recover(&m, "x", 256, mock_writei, mock_state, mock_prepare);
        assert(rc == -EBADFD && m.prepare_calls == 1 && m.write_calls == 1);
    }
    /* 5. Normal write and -EPIPE pass straight through untouched. */
    {
        struct mock_pcm ok = {.state = 3, .first_rc = 256};
        assert(alsa_writei_recover(&ok, "x", 256, mock_writei, mock_state, mock_prepare) == 256);
        assert(ok.write_calls == 1 && ok.prepare_calls == 0);
        struct mock_pcm ep = {.state = 4, .first_rc = -EPIPE};
        assert(alsa_writei_recover(&ep, "x", 256, mock_writei, mock_state, mock_prepare) == -EPIPE);
        assert(ep.write_calls == 1 && ep.prepare_calls == 0);
    }
    puts("S13 ALSA -EBADFD recovery (SETUP-only + consecutive cap): PASS");
}

static void read_xrun_state(const char *path, char *buf, size_t cap) {
    FILE *f = fopen(path, "r");
    assert(f != NULL);
    size_t n = fread(buf, 1, cap - 1, f);
    buf[n] = 0;
    assert(n > 0);
    fclose(f);
}

static void test_alsa_xrun_counter_and_publish(void) {
    char dir[] = "/tmp/test-s13-xrun-XXXXXX";
    assert(mkdtemp(dir) != NULL);
    static char state[256], tmp[272], conf[256];
    snprintf(state, sizeof state, "%s/audio-xruns", dir);
    snprintf(tmp, sizeof tmp, "%s.tmp", state);
    snprintf(conf, sizeof conf, "%s/hook-disable.conf", dir);

    const char *old_xrun_path = alsa_xrun_path;
    const char *old_hf_path = hf_path;
    unsigned old_rate = __atomic_load_n(&master_rate, __ATOMIC_ACQUIRE);

    unlink(conf);
    hf_path = conf;
    hf_reload();
    alsa_xrun_path = state;
    alsa_xrun_reset_for_test();
    __atomic_store_n(&master_rate, 48000u, __ATOMIC_RELEASE);

    /* Healthy write leaves counters at zero. */
    struct mock_pcm ok = {.state = 3, .first_rc = 256};
    assert(alsa_writei_recover(&ok, "x", 256, mock_writei, mock_state, mock_prepare) == 256);
    assert(__atomic_load_n(&alsa_xrun_count, __ATOMIC_RELAXED) == 0);
    assert(__atomic_load_n(&alsa_ebadfd_count, __ATOMIC_RELAXED) == 0);

    /* -EPIPE increments alsa_xrun_count without invoking get_state or do_prepare. */
    struct mock_pcm ep = {.state = 4, .first_rc = -EPIPE};
    assert(alsa_writei_recover(&ep, "x", 256, mock_writei, mock_state, mock_prepare) == -EPIPE);
    assert(ep.write_calls == 1 && ep.prepare_calls == 0);
    assert(__atomic_load_n(&alsa_xrun_count, __ATOMIC_RELAXED) == 1);

    /* -EBADFD SETUP recovery whose retry also hits -EPIPE increments both counters. */
    struct mock_pcm rec = {.state = 1, .first_rc = -EBADFD, .retry_rc = -EPIPE, .prepare_rc = 0};
    alsa_recov_reset(&rec);
    assert(alsa_writei_recover(&rec, "x", 256, mock_writei, mock_state, mock_prepare) == -EPIPE);
    assert(rec.prepare_calls == 1 && rec.write_calls == 2);
    assert(__atomic_load_n(&alsa_ebadfd_count, __ATOMIC_RELAXED) == 1);
    assert(__atomic_load_n(&alsa_xrun_count, __ATOMIC_RELAXED) == 2);

    xrun_publish_once();
    assert(access(tmp, F_OK) != 0);
    char text[512];
    read_xrun_state(state, text, sizeof text);
    char want_prefix[128];
    snprintf(want_prefix, sizeof want_prefix, "pid=%d\nxruns=2\nebadfd_recoveries=1\n", (int)getpid());
    assert(strncmp(text, want_prefix, strlen(want_prefix)) == 0);
    assert(strstr(text, "\nlast_xrun_at=0\n") == NULL);
    assert(strstr(text, "\nrate=48000\n") != NULL);

    /* Unchanged state does not rewrite the file on idle polls. */
    assert(unlink(state) == 0);
    xrun_publish_once();
    assert(access(state, F_OK) != 0);

    /* Another -EPIPE updates both counters and publishes atomically again. */
    struct mock_pcm ep2 = {.state = 4, .first_rc = -EPIPE};
    assert(alsa_writei_recover(&ep2, "x", 256, mock_writei, mock_state, mock_prepare) == -EPIPE);
    xrun_publish_once();
    read_xrun_state(state, text, sizeof text);
    assert(strstr(text, "\nxruns=3\nebadfd_recoveries=1\n") != NULL);
    assert(unlink(state) == 0);

    /* With dsp-guards disabled, snd_pcm_writei passes through and xrun_publish_once skips writing. */
    FILE *cf = fopen(conf, "w");
    assert(cf != NULL);
    fputs("dsp-guards\n", cf);
    fclose(cf);
    hf_reload();
    alsa_xrun_reset_for_test();
    struct mock_pcm bypass = {.state = 4, .first_rc = -EPIPE};
    alsa_writei_cache = (void *)mock_writei;
    assert(test_playback_setup(&bypass, 48000u, 2u) == 0);
    assert(!__atomic_load_n(&alsa_writei_guards_on, __ATOMIC_ACQUIRE));
    assert(snd_pcm_writei(&bypass, "x", 256) == -EPIPE && bypass.write_calls == 1);
    assert(!__atomic_load_n(&alsa_xrun_count, __ATOMIC_RELAXED));
    alsa_writei_cache = NULL;
    xrun_publish_once();
    assert(access(state, F_OK) != 0);

    unlink(conf);
    unlink(state);
    rmdir(dir);
    hf_path = old_hf_path;
    hf_reload();
    alsa_xrun_path = old_xrun_path;
    alsa_xrun_reset_for_test();
    __atomic_store_n(&master_rate, old_rate, __ATOMIC_RELEASE);
    puts("S13 ALSA xrun counter and off-RT state publish: PASS");
}

/* #506: what was late when the card ran dry. One thread computes and writes, as Engine's does. The times are only looked at from below, so that a busy computer
 * does not change what is found. */
static int gap_pcm;
static unsigned gap_sleep_us, gap_spin_us, gap_write_us;
static long gap_write_rc;
static void gap_spin(unsigned us) {
    struct timespec t;
    uint64_t end;
    clock_gettime(CLOCK_THREAD_CPUTIME_ID, &t);
    end = (uint64_t)t.tv_sec * 1000000000u + (uint64_t)t.tv_nsec + us * 1000ull;
    do clock_gettime(CLOCK_THREAD_CPUTIME_ID, &t); while ((uint64_t)t.tv_sec * 1000000000u + (uint64_t)t.tv_nsec < end);
}
static uint32_t gap_master(void *host, void *ctx, int in_ch, const float *const *in, int out_ch, float *const *out, int frames) {
    (void)host; (void)ctx; (void)in_ch; (void)in;
    for (int ch = 0; ch < out_ch; ch++) memset(out[ch], 0, (size_t)frames * sizeof(float));
    if (gap_sleep_us) usleep(gap_sleep_us);
    if (gap_spin_us) gap_spin(gap_spin_us);
    return 0;
}
static long gap_writei(void *pcm, const void *buffer, unsigned long size) {
    (void)pcm; (void)buffer; (void)size;
    if (gap_write_us) usleep(gap_write_us);
    return gap_write_rc;
}
static int gap_state(void *pcm) { (void)pcm; return 3; }
static void *gap_other_thread(void *arg) {
    static int pcm;
    gap_write_rc = -EPIPE;
    snd_pcm_writei(&pcm, arg, 256);
    return NULL;
}
static void gap_round(unsigned before_us, unsigned sleep_us, unsigned spin_us, unsigned write_us, long rc) {
    static float side[2][441];
    static int32_t pcm_buffer[512];
    static int first; /* first: Engine's output, which has an address of its own */
    float *out[2] = {side[0], side[1]};
    if (before_us) usleep(before_us);
    gap_sleep_us = sleep_us;
    gap_spin_us = spin_us;
    hook_master_output(&first, NULL, 0, NULL, 2, out, 441);
    gap_write_us = write_us;
    gap_write_rc = rc;
    assert(snd_pcm_writei(&gap_pcm, pcm_buffer, 256) == rc);
}
static void *gap_new_thread(void *arg) { /* Engine has begun its sound anew */
    (void)arg;
    gap_round(0, 0, 0, 0, 256);
    gap_round(0, 0, 0, 0, 256);
    gap_round(0, 20000, 0, 0, -EPIPE);
    return NULL;
}
/* The clock at the end of a late block: the same steps take a third longer at 1.2 GHz than at 1.6. */
static void test_how_fast_it_ran(void) {
    static struct sc_gap g;
    struct sc_gap_times t;
    uint32_t told = 0;
    uint64_t now = 1000000000u;
    const struct { uint32_t took_us, quick, speed; } blocks[] = {{2000, 375, 100}, {11900, 500, 75}, {11900, 375, 100}, {11900, 0, 0}, {11900, 750, 50}};
    int due = 0;
    for (unsigned i = 0; i < sizeof blocks / sizeof *blocks; i++) {
        sc_gap_write(&g, now, now, 0);
        sc_gap_begin(&g, now, (struct sc_gap_load){0});
        now += blocks[i].took_us * 1000u;
        due += sc_gap_due(&g, now, 11610) != 0;
        sc_gap_done(&g, now, (struct sc_gap_load){0}, 11610, 3, blocks[i].quick);
        sc_gap_write(&g, now, now, 1);
        assert(sc_gap_read(&g, &told, &t) && t.speed == blocks[i].speed && t.core == 3 && t.lasts == 11610);
    }
    assert(due == 4);                                          /* a block with time to spare is not worth it, */
    for (int i = 0; i < 1024; i++) {
        sc_gap_begin(&g, now, (struct sc_gap_load){0});
        due += sc_gap_due(&g, now + 2000000u, 11610) != 0;
        now += 11610000u;
    }
    assert(due == 8);                                          /* but every 256th */
    const uint32_t quick = sound_gap_quick();
    assert(quick >= 50 && quick < 20000);                      /* 600 steps: 0.1 to 0.4 us here, 0.4 to 0.8 on a unit */
}

static void test_what_was_late(void) {
    struct sc_gap_times t;
    uint32_t turn = 0;
    unsigned old_rate = master_rate;
    dsp_originals[DSP_MASTER] = (void *)gap_master;
    alsa_writei_cache = (void *)gap_writei;
    alsa_state_cache = (void *)gap_state;
    assert(test_playback_setup(&gap_pcm, 44100u, 2u) == 0);
    assert(__atomic_load_n(&alsa_writei_guards_on, __ATOMIC_ACQUIRE) && master_rate == 44100u);
    memset(&sound_gap, 0, sizeof sound_gap);
    sound_gap_on = 0;
    gap_round(0, 0, 0, 0, -EPIPE);
    assert(!sc_gap_read(&sound_gap, &turn, &t));               /* the first write of all: nothing to compare with */
    gap_round(0, 0, 1000, 1000, 256);
    gap_round(0, 0, 1000, 1000, 256);
    assert(!sc_gap_read(&sound_gap, &turn, &t));               /* no gap */
    gap_round(0, 30000, 1100, 0, -EPIPE);                      /* the block waited for somebody; 100 us more than asked for below: getrusage cuts to whole us, twice */
    assert(sc_gap_read(&sound_gap, &turn, &t) && t.sound >= 31000 && t.work >= 1000 && t.work < 15000 && t.card >= 1000 && t.lasts == 10000);
    assert(!sc_gap_read(&sound_gap, &turn, &t));               /* told once */
    gap_round(0, 0, 0, 0, 256);
    gap_round(0, 0, 30100, 0, -EPIPE);                         /* too much to do */
    assert(sc_gap_read(&sound_gap, &turn, &t) && t.sound >= 30000 && t.work >= 30000);
    gap_round(0, 0, 0, 0, 256);
    gap_round(25000, 0, 0, 0, -EPIPE);                         /* it was not let on, or Engine waited */
    assert(sc_gap_read(&sound_gap, &turn, &t) && t.wait >= 25000 && t.work < 15000);
    gap_round(0, 0, 0, 25000, 256);                            /* the card came back late */
    gap_round(0, 0, 0, 0, -EPIPE);
    assert(sc_gap_read(&sound_gap, &turn, &t) && t.card >= 25000);
    pthread_t other;
    static int32_t buffer[512];
    assert(!pthread_create(&other, NULL, gap_other_thread, buffer) && !pthread_join(other, NULL));
    assert(!sc_gap_read(&sound_gap, &turn, &t));               /* another device's thread (a USB mixer's, a computer's) says nothing about it */
    /* A burst: each of them is told, the first one first, and how long after the one before it came. Of more than fifteen the last fifteen. */
    gap_round(0, 0, 0, 0, 256);
    while (sc_gap_read(&sound_gap, &turn, &t)) {}
    gap_round(0, 20000, 0, 0, -EPIPE);
    for (int i = 0; i < 3; i++) gap_round(0, 2000, 0, 0, -EPIPE);
    assert(sc_gap_read(&sound_gap, &turn, &t) && t.sound >= 20000 && t.paused >= 1);
    for (int i = 0; i < 3; i++) assert(sc_gap_read(&sound_gap, &turn, &t) && t.before >= 2000 && t.before < 20000000);
    assert(!sc_gap_read(&sound_gap, &turn, &t));
    gap_round(0, 20000, 0, 0, -EPIPE);
    for (int i = 0; i < SC_GAPS; i++) gap_round(0, 0, 0, 0, -EPIPE);
    int kept = 0;
    while (sc_gap_read(&sound_gap, &turn, &t)) kept++;
    assert(kept == SC_GAPS - 1 && !t.inputs);
    /* the input beside it: its last block 15 ms ago, and one gap of its own */
    sc_gap_heard(&sound_gap, sound_gap_now(), 0);
    sc_gap_heard(&sound_gap, sound_gap_now(), 1);
    gap_round(0, 0, 0, 0, 256);
    gap_round(0, 15000, 0, 0, -EPIPE);
    assert(sc_gap_read(&sound_gap, &turn, &t) && t.input >= 15000 && t.inputs == 1);

    static float side[2][441];
    float *out[2] = {side[0], side[1]};
    static int second;
    gap_round(0, 0, 0, 0, 256);
    gap_sleep_us = 1000;
    hook_master_output(&second, NULL, 0, NULL, 2, out, 441);   /* a second output's block, in between */
    gap_round(0, 20000, 0, 0, -EPIPE);
    assert(sc_gap_read(&sound_gap, &turn, &t) && t.sound >= 20000);
    assert(!pthread_create(&other, NULL, gap_new_thread, NULL) && !pthread_join(other, NULL));
    assert(sc_gap_read(&sound_gap, &turn, &t) && t.sound >= 20000);
    gap_round(0, 0, 0, 0, 256);                                /* and back */
    /* and what the log says of it */
    char said[] = "/tmp/test-s13-said-XXXXXX", state[64], text[16384] = "";
    const int file = mkstemp(said), err = dup(2);
    const char *old_path = alsa_xrun_path;
    assert(file >= 0 && err >= 0);
    snprintf(state, sizeof state, "%s.state", said);
    alsa_xrun_path = state;
    char clocks[128], name[220];                               /* a unit's own files about its clock */
    snprintf(clocks, sizeof clocks, "%s.cpu", said);
    assert(!mkdir(clocks, 0700));
    for (int core = 0; core < 256; core++) {
        const char *const files[3] = {"scaling_min_freq", "scaling_max_freq", "scaling_governor"}, *const values[3] = {"1200000\n", "1608000\n", "ondemand\n"};
        snprintf(name, sizeof name, "%s/cpu%d", clocks, core);
        assert(!mkdir(name, 0700));
        strcat(name, "/cpufreq");
        assert(!mkdir(name, 0700));
        for (int i = 0; i < 3; i++) {
            snprintf(name, sizeof name, "%s/cpu%d/cpufreq/%s", clocks, core, files[i]);
            FILE *f = fopen(name, "w");
            assert(f && fputs(values[i], f) >= 0 && !fclose(f));
        }
    }
    const char *old_clocks = cpu_clock_dir;
    cpu_clock_dir = clocks;
    gap_round(0, 0, 0, 0, 256);
    gap_round(0, 30000, 1000, 0, -EPIPE);
    fflush(stderr);
    dup2(file, 2);
    xrun_publish_once();
    fflush(stderr);
    dup2(err, 2);
    assert(pread(file, text, sizeof text - 1, 0) > 0);
    assert(strstr(text, "engine-ui-hook: audio xruns=") && strstr(text, "engine-ui-hook: that gap: the card took ") && strstr(text, " ms of work, pushed aside ") && strstr(text, "a block lasts 10.0 ms; core ") &&
           strstr(text, "the last input came ") && strstr(text, " ms after the one before\n"));
    assert(strstr(text, " % of its speed; its clock: 1200 to 1608 MHz, ondemand; the last input came "));
    cpu_clock_dir = "/nowhere";                                /* a system without them: the line is as it was */
    char none[96] = "x";
    cpu_clock_says(0, none, sizeof none);
    assert(!*none);
    cpu_clock_dir = old_clocks;
    for (int core = 0; core < 256; core++) {
        const char *const files[3] = {"cpufreq/scaling_min_freq", "cpufreq/scaling_max_freq", "cpufreq/scaling_governor"};
        for (int i = 0; i < 3; i++) { snprintf(name, sizeof name, "%s/cpu%d/%s", clocks, core, files[i]); unlink(name); }
        snprintf(name, sizeof name, "%s/cpu%d/cpufreq", clocks, core); rmdir(name);
        snprintf(name, sizeof name, "%s/cpu%d", clocks, core); rmdir(name);
    }
    assert(!rmdir(clocks));
    /* a card that fails at every block does not fill the log: two hundred of them are told, then only how many there were */
    fflush(stderr);
    dup2(file, 2);
    for (int look = 0; look < 20; look++) {
        for (int i = 0; i < SC_GAPS; i++) gap_round(0, 0, 0, 0, -EPIPE);
        xrun_publish_once();
    }
    fflush(stderr);
    dup2(err, 2);
    int lines = 0, counts = 0;
    char line[512];
    FILE *log = fopen(said, "r");
    assert(log);
    while (fgets(line, sizeof line, log)) {
        lines += !!strstr(line, "engine-ui-hook: that gap: ");
        counts += !!strstr(line, "engine-ui-hook: audio xruns=");
    }
    fclose(log);
    assert(lines == 200 && counts == 21);
    alsa_xrun_path = old_path;
    unlink(state);
    unlink(said);
    close(file);
    close(err);
    alsa_xrun_reset_for_test();
    master_rate = old_rate;
    dsp_originals[DSP_MASTER] = NULL;
    alsa_writei_cache = alsa_state_cache = NULL;
    puts("what was late when the card ran dry: PASS");
}

int main(void) {
    test_master_sanitizes_with_limiter_off();
    test_master_sanitizes_before_gain_and_limiter();
    test_alsa_ebadfd_recovery();
    test_alsa_xrun_counter_and_publish();
    test_how_fast_it_ran();
    test_what_was_late();
    puts("test_s13_audio_guards: all passed");
    return 0;
}
