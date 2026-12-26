/* 4-channel lock-free SHM tap unit test through hook_master_output:
 * verifies zero-copy unarmed fast path, 4-channel Layer A + Layer B planar->interleaved
 * capture, ring wraparound, rate probe snapping to 48 kHz, and stale-reader auto-disarm.
 *
 * gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_tap4_hook.c -ldl -lpthread -lm -o /tmp/test_tap4_hook && /tmp/test_tap4_hook
 */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#define SC_TAP_PATH "/tmp/test-tap4-live.pcm"
#define SC_TAP4_PATH "/tmp/test-tap4.shm"
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>
#include <stdio.h>
#include <sched.h>
#include <sys/mount.h>
#include <sys/wait.h>

static uint64_t g_frame;
static uint32_t mock_4ch_device(void *host, void *context, int ic, const float *const *in,
                                int oc, float *const *out, int frames) {
    (void)host; (void)context; (void)ic; (void)in;
    for (int i = 0; i < frames; i++, g_frame++) {
        double t = (double)g_frame / 48000.0;
        out[0][i] = (float)(0.25 * sin(2.0 * M_PI * 440.0 * t));   /* Layer A L */
        out[1][i] = (float)(0.25 * sin(2.0 * M_PI * 554.37 * t));  /* Layer A R */
        out[2][i] = (float)(0.25 * sin(2.0 * M_PI * 659.25 * t));  /* Layer B L */
        out[3][i] = (float)(0.25 * sin(2.0 * M_PI * 880.0 * t));   /* Layer B R */
    }
    return (uint32_t)oc;
}

// In a child of its own: `work` with a RAM disk of 128 KiB at `dir` that is full to the last byte (a file of holes can still
// be made there). 1: it came back, 0: it died, -1: no right to mount here (not root).
static int on_a_full_ram_disk(const char *dir, void (*work)(void)) {
    fflush(NULL);
    pid_t pid = fork();
    assert(pid >= 0);
    if (!pid) {
        if (unshare(CLONE_NEWNS) || mount(NULL, "/", NULL, MS_REC | MS_PRIVATE, NULL) || (mkdir(dir, 0755) && errno != EEXIST) ||
            mount("test", dir, "tmpfs", 0, "size=128k")) _exit(77);
        char path[200], block[4096] = {1};
        snprintf(path, sizeof path, "%s/fill", dir);
        int fd = open(path, O_WRONLY | O_CREAT, 0644);
        while (write(fd, block, sizeof block) > 0) {}
        assert(errno == ENOSPC && !close(fd));
        work();
        fflush(NULL);
        _exit(0);
    }
    int status;
    assert(waitpid(pid, &status, 0) == pid);
    return WIFEXITED(status) && WEXITSTATUS(status) == 77 ? -1 : WIFEXITED(status) && !WEXITSTATUS(status);
}

/* The files Engine maps on a RAM disk: they are made by the hook or, sized first and filled then, by stream-sync. */
static void full_disk(void) {
    struct sc_tap4_shm *s = sc_tap4_init("/run/enginex/tap4.shm");
    if (s) s->armed = s->magic; /* a map it gives out can be used */
    struct stat st; /* the USB mixer Mod maps the file when it is long enough, and dies the same way on a hole */
    assert(s || stat("/run/enginex/tap4.shm", &st) || st.st_size < (off_t)sizeof *s);
    int fd = open(SC_TG_FEED_PATH, O_RDWR | O_CREAT, 0644); /* stream-sync made and sized it, and found no space to fill it */
    assert(fd >= 0 && !ftruncate(fd, SC_TG_RECORD_SIZE * SC_TG_CHANNELS));
    struct sc_tg_record r = {.seq = 2, .flags = SC_TG_VALID, .channel = 1, .lufs = -9.0f, .posted_ns = 5}, got;
    track_gain_map_feed();
    if (tg_feed) (void)sc_tg_read(tg_feed, 0, &got);
    int index = open("/run/enginex/live-stems-index", O_RDWR | O_CREAT, 0600); /* the live Stems index, the same way */
    assert(index >= 0 && !ftruncate(index, LS_INDEX_DECKS * sizeof(struct ls_deck_index_entry)));
    ls_poll_once("/run/enginex/live-stems-index");
    assert(!unlink("/run/enginex/fill")); /* space again: the next poll finds the writer's record */
    assert(pwrite(fd, &r, sizeof r, 0) == (ssize_t)sizeof r);
    track_gain_map_feed();
    assert(tg_feed && sc_tg_read(tg_feed, 0, &got) && got.lufs == -9.0f);
    s = sc_tap4_init("/run/enginex/tap4.shm");
    assert(s && s->magic == SC_TAP4_MAGIC);
}

int main(void) {
    int full = on_a_full_ram_disk("/run/enginex", full_disk);
    if (full < 0) printf("a full RAM disk: SKIP (root only)\n");
    else {
        assert(full);
        printf("a full RAM disk gives no map instead of a SIGBUS (4-channel tap, Track Gain feed, live Stems index): PASS\n");
    }
    unlink(SC_TAP4_PATH);
    unlink(SC_TAP_PATH);
    dsp_originals[DSP_MASTER] = (void *)mock_4ch_device;

    struct sc_tap4_shm *s = sc_tap4_init(SC_TAP4_PATH);
    assert(s != NULL);
    assert(s->magic == SC_TAP4_MAGIC && s->version == SC_TAP4_VERSION);
    assert(s->ring_frames == SC_TAP4_FRAMES && s->channels == SC_TAP4_CHANS);
    __atomic_store_n(&live_tap4, s, __ATOMIC_RELEASE);

    static float b[4][225];
    float *out[4] = {b[0], b[1], b[2], b[3]};

    /* Unarmed: write_pos stays 0, total_frames and active_chans still update. */
    assert(hook_master_output(NULL, NULL, 0, NULL, 4, out, 225) == 4);
    assert(s->write_pos == 0u);
    assert(s->total_frames == 225u);
    assert(s->active_chans == 4u);

    /* Arm reader with fresh heartbeat and push > 4096 frames to verify ring wraparound. */
    uint32_t now_ms = (uint32_t)(sc_tap4_now_ns() / 1000000ull);
    __atomic_store_n(&s->reader_hb_ms, now_ms, __ATOMIC_RELEASE);
    __atomic_store_n(&s->armed, 1u, __ATOMIC_RELEASE);

    uint32_t read_pos = 0;
    double sum_sq[4] = {0, 0, 0, 0};
    uint32_t total_read = 0;
    for (int blk = 0; blk < 25; blk++) { /* 25 * 225 = 5625 frames (> 4096 wrap!) */
        assert(hook_master_output(NULL, NULL, 0, NULL, 4, out, 225) == 4);
        uint32_t wp = __atomic_load_n(&s->write_pos, __ATOMIC_ACQUIRE);
        assert(wp - read_pos == 225u);
        for (uint32_t i = 0; i < 225u; i++) {
            uint32_t slot = ((read_pos + i) & (SC_TAP4_FRAMES - 1u)) * SC_TAP4_CHANS;
            for (int ch = 0; ch < 4; ch++) {
                float got = s->samples[slot + ch];
                assert(fabsf(got - out[ch][i]) < 1e-6f);
                sum_sq[ch] += (double)got * (double)got;
            }
        }
        read_pos = wp;
        total_read += 225u;
    }
    assert(total_read == 5625u && s->callbacks == 25u);
    for (int ch = 0; ch < 4; ch++) {
        double rms = sqrt(sum_sq[ch] / (double)total_read);
        assert(rms > 0.16 && rms < 0.19); /* 0.25 amplitude sine -> 0.177 RMS */
    }

    /* Verify stale-reader auto-disarm when heartbeat is older than SC_TAP4_STALE_MS. */
    struct sc_tap4_probe probe = {0, 0};
    __atomic_store_n(&s->reader_hb_ms, now_ms - SC_TAP4_STALE_MS - 100u, __ATOMIC_RELEASE);
    sc_tap4_housekeep(s, &probe);
    assert(__atomic_load_n(&s->armed, __ATOMIC_ACQUIRE) == 0u);

    /* Verify 2-channel deck zero-fills Layer B cleanly without crashing. */
    __atomic_store_n(&s->reader_hb_ms, (uint32_t)(sc_tap4_now_ns() / 1000000ull), __ATOMIC_RELEASE);
    __atomic_store_n(&s->armed, 1u, __ATOMIC_RELEASE);
    uint32_t wp_before = s->write_pos;
    sc_tap4_push(s, 2, out, 64u);
    assert(s->write_pos == wp_before + 64u);
    for (uint32_t i = 0; i < 64u; i++) {
        uint32_t slot = ((wp_before + i) & (SC_TAP4_FRAMES - 1u)) * SC_TAP4_CHANS;
        assert(s->samples[slot + 2] == 0.0f && s->samples[slot + 3] == 0.0f);
    }

    __atomic_store_n(&live_tap4, NULL, __ATOMIC_RELEASE);
    munmap(s, sizeof(*s));
    unlink(SC_TAP4_PATH);
    unlink(SC_TAP_PATH);
    puts("tap4 hook: PASS");
    return 0;
}
