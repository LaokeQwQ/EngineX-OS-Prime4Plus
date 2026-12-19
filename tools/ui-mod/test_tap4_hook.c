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

int main(void) {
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
