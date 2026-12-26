/* #390: verified internal Master capture feeds Live Stream without stealing
 * JP21's packed AUX|MIC2 capture or allowing a stalled handle to mute output.
 *
 * gcc -std=gnu11 -O2 -Wall -Wextra -Werror -pthread tools/ui-mod/test_mic_live.c \
 *     -ldl -lm -o /tmp/test_mic_live && /tmp/test_mic_live
 */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>

static unsigned char capture_bytes[128 * 8];
static long fake_readi_result;
static int fake_readi_block;
static volatile int fake_readi_started;
static volatile int fake_readi_release;

static long fake_readi(void *pcm, void *buffer, unsigned long frames) {
    (void)pcm;
    fake_readi_started = 1;
    while (fake_readi_block && !fake_readi_release) sched_yield();
    if (fake_readi_result < 0) return fake_readi_result;
    if (frames > 128u) frames = 128u;
    memcpy(buffer, capture_bytes, frames * 8u);
    return (long)frames;
}

static int fake_close(void *pcm) { (void)pcm; return 0; }
static int fake_hw_params(void *pcm, void *params) { (void)pcm; (void)params; return 0; }
static int fake_is_input = 1;
static const char *fake_pcm_name = "hw:JC11";
static unsigned fake_rate = 48000u;
static int fake_stream(void *pcm) { (void)pcm; return fake_is_input; }
static const char *fake_name(void *pcm) { (void)pcm; return fake_pcm_name; }
static int fake_get_rate(const void *params, unsigned *rate, int *dir) {
    (void)params; *rate = fake_rate; *dir = 0; return 0;
}
static int fake_get_fmt(const void *params, int *fmt) { (void)params; *fmt = SC_PHONO_FMT_S32_LE; return 0; }
static int fake_get_ch(const void *params, unsigned *ch) { (void)params; *ch = 2u; return 0; }
static int fake_get_access(const void *params, int *access) { (void)params; *access = 3; return 0; }
static int fake_fmt_width(int fmt) { (void)fmt; return 32; }

struct area {
    const void *addr;
    unsigned first;
    unsigned step;
};
static const struct area *mmap_areas;
static unsigned long mmap_frames;
static unsigned long mmap_offset;
static long mmap_commit_result;

static int fake_mmap_begin(void *pcm, const void *areas, unsigned long *offset, unsigned long *frames) {
    (void)pcm;
    *(const struct area **)areas = mmap_areas;
    *offset = mmap_offset;
    *frames = mmap_frames;
    return 0;
}
static long fake_mmap_commit(void *pcm, unsigned long offset, unsigned long frames) {
    (void)pcm; (void)offset;
    return mmap_commit_result >= 0 ? mmap_commit_result : (long)frames;
}

static uint32_t fake_master(void *host, void *context, int in_channels, const float *const *in,
                            int out_channels, float *const *out, int frames) {
    (void)host; (void)context; (void)in_channels; (void)in;
    for (int i = 0; i < frames; i++) {
        out[0][i] = 0.1f;
        if (out_channels > 1) out[1][i] = -0.1f;
    }
    return (uint32_t)out_channels;
}

static void set_product(const char *path, const char *code) {
    FILE *f = fopen(path, "w");
    assert(f && fputs(code, f) >= 0 && !fclose(f));
}

static void reset_tap(void) {
    free(live_tap.l);
    memset(&live_tap, 0, sizeof live_tap);
    live_tap.fd = -1;
    assert(sc_tap_memory(&live_tap));
    live_tap.on = 1;
    __atomic_store_n(&live_capture_active, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&live_capture_silent_blocks, 0u, __ATOMIC_RELEASE);
    __atomic_store_n(&live_capture_error_streak, 0u, __ATOMIC_RELEASE);
    __atomic_store_n(&live_capture_push_generation, 0u, __ATOMIC_RELEASE);
    __atomic_store_n(&live_capture_callback_generation, 0u, __ATOMIC_RELEASE);
    __atomic_store_n(&live_capture_last_push_generation, 0u, __ATOMIC_RELEASE);
}

static void test_formats(void) {
    uint32_t u;
    float f;
    int32_t s32;
    int16_t s16;
    s16 = INT16_MAX; assert(fabsf(sc_tap_capture_sample((const unsigned char *)&s16, SC_PHONO_FMT_S16_LE) - 0.9999695f) < 1e-6f);
    s16 = INT16_MIN; assert(sc_tap_capture_sample((const unsigned char *)&s16, SC_PHONO_FMT_S16_LE) == -1.0f);
    u = 0xff7fffffu; assert(fabsf(sc_tap_capture_sample((const unsigned char *)&u, SC_PHONO_FMT_S24_LE) - 0.9999999f) < 2e-6f);
    u = 0x00800000u; assert(sc_tap_capture_sample((const unsigned char *)&u, SC_PHONO_FMT_S24_LE) == -1.0f);
    u = 0xff800001u; assert(sc_tap_capture_sample((const unsigned char *)&u, SC_PHONO_FMT_S24_LE) < -0.999999f);
    s32 = INT32_MIN; assert(sc_tap_capture_sample((const unsigned char *)&s32, SC_PHONO_FMT_S32_LE) == -1.0f);
    s32 = INT32_MAX; assert(sc_tap_capture_sample((const unsigned char *)&s32, SC_PHONO_FMT_S32_LE) > 0.999999f);
    f = 0.25f; assert(sc_tap_capture_sample((const unsigned char *)&f, SC_PHONO_FMT_FLOAT_LE) == f);
    f = NAN; assert(sc_tap_capture_sample((const unsigned char *)&f, SC_PHONO_FMT_FLOAT_LE) == 0.0f);
    f = INFINITY; assert(sc_tap_capture_sample((const unsigned char *)&f, SC_PHONO_FMT_FLOAT_LE) == 0.0f);
    f = -INFINITY; assert(sc_tap_capture_sample((const unsigned char *)&f, SC_PHONO_FMT_FLOAT_LE) == 0.0f);
    float quiet = 1.0e-5f, loud = 2.0e-4f;
    float stereo[4] = {quiet, quiet, loud, 0.0f};
    assert(sc_tap_capture_has_signal(stereo, 1, 8u, SC_PHONO_FMT_FLOAT_LE) == 0);
    assert(sc_tap_capture_has_signal(stereo + 2, 1, 8u, SC_PHONO_FMT_FLOAT_LE) == 1);
}

static void test_hw_params_and_board_gate(const char *product) {
    static int pcm, second;
    product_code_path = product;
    alsa_hw_cache = (void *)fake_hw_params;
    alsa_stream_cache = (void *)fake_stream;
    alsa_name_cache = (void *)fake_name;
    alsa_hw_rate_cache = (void *)fake_get_rate;
    alsa_hw_fmt_cache = (void *)fake_get_fmt;
    alsa_hw_ch_cache = (void *)fake_get_ch;
    alsa_hw_access_cache = (void *)fake_get_access;
    alsa_fmt_width_cache = (void *)fake_fmt_width;
    assert(snd_pcm_hw_params(&pcm, NULL) == 0);
    assert(__atomic_load_n(&alsa_capture_pcm, __ATOMIC_ACQUIRE) == (uintptr_t)&pcm);
    alsa_pcm_record_capture(&second, "hw:JC11", 48000u, 2u, SC_PHONO_FMT_S32_LE, 32u, 3, 0);
    assert(__atomic_load_n(&alsa_capture_pcm, __ATOMIC_ACQUIRE) == (uintptr_t)&pcm);
    set_product(product, "JP21\n");
    assert(!alsa_pcm_is_capture_name("hw:0"));
    alsa_pcm_record_capture(&second, "hw:0", 48000u, 2u, SC_PHONO_FMT_S32_LE, 32u, 3, 0);
    assert(__atomic_load_n(&alsa_capture_pcm, __ATOMIC_ACQUIRE) == (uintptr_t)&pcm);
    set_product(product, "\n");
    assert(!alsa_pcm_is_capture_name("hw:0"));
    product_code_path = "/tmp/no-such-product-code-390";
    assert(!alsa_pcm_is_capture_name("hw:0"));
    product_code_path = product;
    set_product(product, "JC11\n");
    static const char *const allowed[] = {
        "JC11", "JC16", "JP11", "JC11S", "JP11S"
    };
    for (size_t i = 0; i < sizeof allowed / sizeof *allowed; i++) {
        char code[16];
        snprintf(code, sizeof code, "%s\n", allowed[i]);
        set_product(product, code);
        assert(alsa_pcm_is_capture_name("hw:0"));
    }
    /* From JP20 on, Engine mixes the inputs itself: the stream is a microphone or a line input, never the mix (#390). */
    static const char *const rejected[] = {"JP07", "JP08", "JP13", "JP14", "JP20", "JP21", "NH08", "NH08S", "NH10", "JP24", "RMZ2", "UNKNOWN", ""};
    for (size_t i = 0; i < sizeof rejected / sizeof *rejected; i++) {
        char code[16];
        snprintf(code, sizeof code, "%s\n", rejected[i]);
        set_product(product, code);
        assert(!alsa_pcm_is_capture_name("hw:0"));
    }
    set_product(product, "JC11\n");
    alsa_pcm_forget_capture(NULL);
}

static void test_readi_and_fallback(void) {
    static int pcm;
    alsa_readi_cache = (void *)fake_readi;
    memset(capture_bytes, 0, sizeof capture_bytes);
    int32_t *samples = (int32_t *)(void *)capture_bytes;
    for (unsigned i = 0; i < 16u; i++) { samples[2u * i] = INT32_MAX / 4; samples[2u * i + 1u] = -INT32_MAX / 4; }
    alsa_pcm_record_capture(&pcm, "hw:JC11", 44100u, 2u, SC_PHONO_FMT_S32_LE, 32u, 3, 0);
    fake_readi_result = 16;
    assert(snd_pcm_readi(&pcm, capture_bytes, 16u) == 16);
    assert(__atomic_load_n(&live_capture_active, __ATOMIC_ACQUIRE) == 1);
    assert(live_tap.head == 16u && live_tap.source_rate == 44100u);
    alsa_pcm_record_capture(&pcm, "hw:JC11", 48000u, 2u, SC_PHONO_FMT_S32_LE, 32u, 3, 0);
    assert(snd_pcm_readi(&pcm, capture_bytes, 4u) == 4);
    assert(live_tap.source_rate == 48000u);
    fake_readi_result = -EIO;
    for (unsigned i = 0; i < LIVE_CAPTURE_MAX_ERRORS; i++) assert(snd_pcm_readi(&pcm, capture_bytes, 4u) == -EIO);
    assert(__atomic_load_n(&live_capture_active, __ATOMIC_ACQUIRE) == 0);
    fake_readi_result = 16;
    alsa_pcm_forget_capture(NULL);
}

static void test_mmap_split_and_interference(void) {
    static int pcm, playback;
    static int32_t mmap_pcm[16 * 2];
    for (unsigned i = 0; i < 16u; i++) { mmap_pcm[2u * i] = INT32_MAX / 8; mmap_pcm[2u * i + 1u] = -INT32_MAX / 8; }
    static const struct area areas[2] = {{mmap_pcm, 0u, 64u}, {mmap_pcm, 32u, 64u}};
    mmap_areas = areas; mmap_offset = 4u; mmap_frames = 8u;
    mmap_commit_result = 2;
    alsa_mmap_begin_cache = (void *)fake_mmap_begin;
    alsa_mmap_commit_cache = (void *)fake_mmap_commit;
    alsa_pcm_record_capture(&pcm, "hw:JC11", 48000u, 2u, SC_PHONO_FMT_S32_LE, 32u, 3, 0);
    const struct area *returned = NULL;
    unsigned long offset = 0, frames = 0;
    assert(snd_pcm_mmap_begin(&pcm, &returned, &offset, &frames) == 0 && returned == areas);
    mmap_offset = 100u; mmap_frames = 4u;
    assert(snd_pcm_mmap_begin(&playback, &returned, &offset, &frames) == 0);
    assert(snd_pcm_mmap_commit(&pcm, 4u, 4u) == 2);
    assert(live_tap.head == 2u);
    mmap_commit_result = 6;
    assert(snd_pcm_mmap_commit(&pcm, 6u, 6u) == 6);
    assert(live_tap.head == 8u);
    static const struct area misaligned[2] = {{mmap_pcm, 1u, 64u}, {mmap_pcm, 33u, 64u}};
    mmap_areas = misaligned; mmap_offset = 0; mmap_frames = 4;
    assert(snd_pcm_mmap_begin(&pcm, &returned, &offset, &frames) == 0);
    assert(alsa_mmap_pending.pcm == NULL);
    mmap_areas = areas; mmap_offset = 0; mmap_frames = 4; mmap_commit_result = 4;
    assert(snd_pcm_mmap_begin(&pcm, &returned, &offset, &frames) == 0);
    unsigned before = live_tap.head;
    alsa_pcm_forget_capture(&pcm);
    assert(snd_pcm_mmap_commit(&pcm, offset, frames) == 4);
    assert(live_tap.head == before);
    alsa_pcm_forget_capture(NULL);
}

static void *read_thread(void *arg) {
    int *pcm = arg;
    (void)snd_pcm_readi(pcm, capture_bytes, 8u);
    return NULL;
}

static void *close_thread(void *arg) {
    (void)snd_pcm_close(arg);
    return NULL;
}

static void test_close_race(void) {
    static int pcm;
    alsa_close_cache = (void *)fake_close;
    alsa_pcm_record_capture(&pcm, "hw:JC11", 48000u, 2u, SC_PHONO_FMT_S32_LE, 32u, 3, 0);
    fake_readi_result = 8;
    fake_readi_block = 1; fake_readi_started = 0; fake_readi_release = 0;
    pthread_t reader, closer;
    assert(!pthread_create(&reader, NULL, read_thread, &pcm));
    while (!fake_readi_started) sched_yield();
    assert(!pthread_create(&closer, NULL, close_thread, &pcm));
    for (unsigned i = 0; i < 100000u && __atomic_load_n(&alsa_capture_pcm, __ATOMIC_ACQUIRE) != 0; i++) sched_yield();
    assert(__atomic_load_n(&alsa_capture_pcm, __ATOMIC_ACQUIRE) == 0);
    fake_readi_release = 1;
    pthread_join(reader, NULL); pthread_join(closer, NULL);
    fake_readi_block = 0;
    assert(__atomic_load_n(&capture_in_use, __ATOMIC_ACQUIRE) == 0);
    assert(__atomic_load_n(&live_capture_active, __ATOMIC_ACQUIRE) == 0);
}

static void test_stale_master_fallback(void) {
    static float out_l[8], out_r[8];
    float *out[2] = {out_l, out_r};
    dsp_originals[DSP_MASTER] = (void *)fake_master;
    reset_tap();
    __atomic_store_n(&live_capture_active, 1, __ATOMIC_RELEASE);
    __atomic_store_n(&live_capture_last_push_generation, 0u, __ATOMIC_RELEASE);
    __atomic_store_n(&live_capture_callback_generation, LIVE_CAPTURE_STALE_CALLBACKS + 1u, __ATOMIC_RELEASE);
    unsigned before = live_tap.head;
    assert(hook_master_output(NULL, NULL, 0, NULL, 2, out, 8) == 2);
    assert(__atomic_load_n(&live_capture_active, __ATOMIC_ACQUIRE) == 0);
    assert(live_tap.head == before + 8u);
}

/* The rate of the sound is that of Engine's own output, whatever kind of card it is (#506). */
static void test_rate_of_the_output(const char *product) {
    static int pcm;
    static const struct { const char *board, *id, *kind, *name; int input; unsigned rate, want; } cases[] = {
        {"JC11", "Audio", "../../../1-1.1:1.0", "hw:0", 0, 44100, 44100},           /* PRIME 4: "PRIME 4 Audio", a USB card inside */
        {"JC11S", "Audio", "../../../1-1.1:1.0", "hw:0", 0, 44100, 44100},          /* PRIME 4+ */
        {"JC11", "Audio", "../../../1-1.1:1.0", "hw:0,0", 0, 44100, 44100},
        {"JP21", "JP21", "../../../sound", "hw:0", 0, 44100, 44100},
        {"JC11", "Audio", "../../../1-1.1:1.0", "hw:0", 1, 44100, 0},               /* what comes in says nothing about it */
        {"JC11", "Audio", "../../../1-1.1:1.0", "hw:1", 0, 48000, 0},               /* a sound card at the USB socket */
        {"JC11", "Audio", "../../../1-1.1:1.0", "hw:UAC2Gadget", 0, 48000, 0},      /* towards a computer */
        {"JP07", "Controller", "../../../1-1.1:1.0", "hw:0", 0, 44100, 0},          /* a player's panel is card 0 there */
        {"JP07", "JP07", "../../../sound", "hw:0", 0, 96000, 48000},                /* and its DAC runs at twice the sound's rate */
    };
    char dir[] = "/tmp/enginex-test-cards-XXXXXX", path[96], code[16];
    assert(mkdtemp(dir));
    const char *old_root = alsa_sysfs_sound_root;
    const unsigned old_rate = master_rate;
    alsa_sysfs_sound_root = dir;
    snprintf(path, sizeof path, "%s/card0", dir);
    assert(!mkdir(path, 0700));
    for (size_t i = 0; i < sizeof cases / sizeof *cases; i++) {
        snprintf(code, sizeof code, "%s\n", cases[i].board);
        set_product(product, code);
        snprintf(path, sizeof path, "%s/card0/id", dir);
        set_product(path, cases[i].id);
        snprintf(path, sizeof path, "%s/card0/device", dir);
        (void)unlink(path);
        assert(!symlink(cases[i].kind, path));
        fake_is_input = cases[i].input;
        fake_pcm_name = cases[i].name;
        fake_rate = cases[i].rate;
        master_rate = 12345u;
        assert(snd_pcm_hw_params(&pcm, NULL) == 0);
        if (master_rate != (cases[i].want ? cases[i].want : 12345u)) printf("case %zu (%s %s): %u\n", i, cases[i].board, cases[i].name, master_rate);
        assert(master_rate == (cases[i].want ? cases[i].want : 12345u));
        assert(snd_pcm_close(&pcm) == 0);
    }
    (void)unlink(path);
    snprintf(path, sizeof path, "%s/card0/id", dir); (void)unlink(path);
    snprintf(path, sizeof path, "%s/card0", dir); (void)rmdir(path);
    (void)rmdir(dir);
    alsa_sysfs_sound_root = old_root;
    master_rate = old_rate;
    fake_is_input = 1;
    fake_pcm_name = "hw:JC11";
    fake_rate = 48000u;
    set_product(product, "JC11\n");
}

int main(void) {
    static char product[] = "/tmp/enginex-test-product-390";
    hook_test_engine = 1;
    /* The board gate reads /sys/class/sound/card<N>/id. Point it at a directory that does not exist, so the checks
     * below take the "no sysfs card entry" path and do not depend on the build host's own sound cards (a host
     * with snd-aloop has card 0 "Loopback", which the gate rightly rejects). */
    alsa_sysfs_sound_root = "/tmp/enginex-test-no-sysfs-sound-390";
    reset_tap();
    set_product(product, "JC11\n");
    product_code_path = product;
    test_formats();
    test_hw_params_and_board_gate(product);
    reset_tap();
    test_readi_and_fallback();
    reset_tap();
    test_mmap_split_and_interference();
    reset_tap();
    test_close_race();
    test_stale_master_fallback();
    test_rate_of_the_output(product);
    alsa_pcm_forget_capture(NULL);
    remove(product);
    puts("mic live capture, formats, races, board gate, fallback and the output's rate: PASS");
    return 0;
}
