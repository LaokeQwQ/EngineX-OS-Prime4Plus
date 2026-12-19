/* Bluetooth output: while a speaker listens (the encoder runs), hook_master_output sends the pair bt_out= selects
 * (brought from the render rate to the A2DP stream rate) to the sender seen during that callback.
 * BluetoothSignalSender::audio otherwise gets silence. With nobody listening nothing runs.
 * arm-linux-gnueabihf-gcc -O2 -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard tools/ui-mod/test_bt_out.c -ldl -lpthread -lm -o /tmp/test_bt_out
 * Also native aarch64: gcc -O2 tools/ui-mod/test_bt_out.c -ldl -lpthread -lm. No Engine or rootfs needed.
 * The tests below the "regressions" line are written for the first versions of this feature too (-DBT_OUT_OLD with
 * 6e62523's engine_ui_hook.c for clip, blocks, rate and source; -DBT_OUT_FB with fb33354's for deck; the test name as the argument):
 * each must fail there. The callbacks run on a simulated clock (the hook measures their rate on it). */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>

/* Pair p of the device carries p+1 tenths on L and -(p+1) tenths on R, times level. With tone set, pair 0 is a continuous
 * sine (amplitude 0.5) at device_rate: tone Hz on L and, in antiphase, tone_r (default tone) Hz on R. wave 1 is a +-1
 * square, wave 2 a quiet signal with a NaN and both infinities in it. Wave 3 combines the square on L
 * with the tone_r sinusoid on R, to check clipping and foldback on the same mixed-size callback stream. */
static float level = 1.0f, tone, tone_r, device_rate;
static int wave, nested = 1;
static unsigned long long played;
static double sim_t, sim_noise, sim_stall; /* ns on the callbacks' clock; noise +-ns on each reading; a one-off stall */
#if !defined(BT_OUT_OLD) && !defined(BT_OUT_FB)
static unsigned long long sim_clock(void) {
    static unsigned x = 1;
    x = x * 1664525u + 1013904223u;
    return (unsigned long long)(sim_t + sim_noise * ((double)(x >> 8) / 8388608.0 - 1.0) + 2e6);
}
#endif

static const float *engine_feed[2];
static void *test_self; /* the sender object the hook is handed; NULL unless a test models the ring */
static float silence[2][4096];
static int stock_calls;

/* The original master callback; Engine calls the sender inside it, before its output exists. */
static uint32_t device(void *host, void *context, int ic, const float *const *in, int oc, float *const *out, int frames) {
    (void)host; (void)context; (void)ic; (void)in;
    sim_t += (double)frames * 1e9 / (double)device_rate + sim_stall;
    sim_stall = 0;
    if (nested) hook_bt_send(test_self, engine_feed, frames);
    for (int c = 0; c < oc; c++)
        for (int i = 0; i < frames; i++) {
            unsigned long long t = played + (unsigned long long)i;
            float v;
            if (wave == 1 || (wave == 3 && c == 0)) v = ((t / 32) & 1) ? 1.0f : -1.0f;
            else if (wave == 2) v = t == 200 ? NAN : t == 300 ? INFINITY : t == 400 ? -INFINITY : 0.1f;
            else if (tone && c < 2) v = 0.5f * (float)sin(2 * M_PI * (double)(c && tone_r ? tone_r : tone) * (double)t / (double)device_rate) * (c ? -1.0f : 1.0f);
            else v = (c % 2 ? -0.1f : 0.1f) * (float)(c / 2 + 1) * level;
            out[c][i] = v;
        }
    played += (unsigned long long)frames;
    return (uint32_t)oc;
}

static int rt_queue; /* the speaker's queue in the real-time test: frames the sender gave it and its encoder has not taken */
static float got[2][24576];
static int got_n, longest_call, collect = 1; /* collect: keep the samples; otherwise only count them */
static long long delivered; /* stream frames the sender was given */
/* Engine's sender, as the disassembly shows it (armhf BluetoothSignalSender::audio 0xf56034 / 0xf629b0, AZ04 0x102eb20): the ring
 * size and the write index are fields of the object, and the copy loop restarts its source at the head of the block for the
 * run after the ring's end (`mov r1, r8` / `mov x1, x22` inside the loop). The encoder then reads the ring in order. */
#if defined(__aarch64__)
enum { RING_SIZE_AT = 0x40, RING_WR_AT = 0x48 };
#else
enum { RING_SIZE_AT = 0x2c, RING_WR_AT = 0x34 };
#endif
enum { RING = 1024, STREAM_MAX = 262144 };
static unsigned char ring_self[0x80];
static float ring_buf[2][RING], ring_sent[2][STREAM_MAX], ring_read[2][STREAM_MAX];
static unsigned ring_rd;
static int ring_sent_n, ring_read_n;
static void ring_sender(const float *const *in, int frames) {
    unsigned wr, size = RING;
    memcpy(&wr, ring_self + RING_WR_AT, sizeof wr);
    for (int c = 0; c < 2; c++) memcpy(ring_sent[c] + ring_sent_n, in[c], (size_t)frames * sizeof(float));
    ring_sent_n += frames;
    for (unsigned left = (unsigned)frames; left;) {
        unsigned n = size - wr < left ? size - wr : left;
        for (int c = 0; c < 2; c++) memcpy(ring_buf[c] + wr, in[c], n * sizeof(float)); /* the bug: in[c], not in[c] + done */
        wr += n;
        if (wr >= size) wr = 0;
        left -= n;
    }
    memcpy(ring_self + RING_WR_AT, &wr, sizeof wr);
    while (ring_rd != wr) {
        for (int c = 0; c < 2; c++) ring_read[c][ring_read_n] = ring_buf[c][ring_rd];
        ring_read_n++;
        ring_rd = (ring_rd + 1) % size;
    }
}

static void sender(void *self, const float *const *in, int frames) {
    if (in == engine_feed) {
        stock_calls++; /* Engine's own feed: counted, not collected */
        return;
    }
    if (self && self == ring_self) {
        ring_sender(in, frames);
        return;
    }
    if (frames > longest_call) longest_call = frames;
    delivered += frames;
    __atomic_add_fetch(&rt_queue, frames, __ATOMIC_RELAXED);
    if (!collect) return;
    assert(got_n + frames <= (int)(sizeof got[0] / sizeof got[0][0]));
    for (int c = 0; c < 2; c++) memcpy(got[c] + got_n, in[c], (size_t)frames * sizeof(float));
    got_n += frames;
}

static float b[10][4096];
static float *out[10];
static unsigned long sbc_fake[2];
static int listening = 1, last_frames;

static void set_stream(unsigned hz) {
    ((uint8_t *)sbc_fake)[sizeof(unsigned long)] = hz == 16000 ? 0 : hz == 32000 ? 1 : hz == 44100 ? 2 : hz == 48000 ? 3 : 200;
    stream_rate = hz < 44100 ? 0 : hz; /* low rates must come from the negotiated SBC frequency byte */
}

/* One master callback of `frames` while the speaker's encoder runs. */
static void block(int channels, int frames) {
    if (listening) sbc_encode(sbc_fake, NULL, 0, NULL, 0, NULL);
    last_frames = frames;
    assert(hook_master_output(NULL, NULL, 0, NULL, channels, out, frames) == (uint32_t)channels);
}

/* A call without outputs, which a player makes as often as one with. */
static void block0(int frames) {
    if (listening) sbc_encode(sbc_fake, NULL, 0, NULL, 0, NULL);
    assert(hook_master_output(NULL, NULL, 0, NULL, 0, NULL, frames) == 0);
}

/* The sender call Engine makes inside the next callback: it takes the last block. */
static void drain(void) {
    hook_bt_send(test_self, engine_feed, last_frames);
#ifdef BT_OUT_OLD
    bt_frames = -1; /* that version did not consume the block it sent */
#endif
}

static void fresh(void) {
#ifdef BT_OUT_OLD
    bt_phase = 0; bt_ip = -2; bt_rem = 0; bt_frames = -1;
    memset(bt_x, 0, sizeof bt_x); memset(bt_y, 0, sizeof bt_y);
#else
    bt_off();
#endif
}

/* A render at render_hz sent to a stream at stream_hz (0: none yet), from a clean start. */
static void reset(unsigned render_hz, unsigned stream_hz) {
    got_n = 0; delivered = 0; collect = 1; played = 0; longest_call = 0; stock_calls = 0; wave = 0; tone = tone_r = 0; level = 1.0f; listening = 1; nested = 1;
    device_rate = (float)render_hz;
    sim_t = sim_noise = sim_stall = 0;
#if defined(BT_OUT_OLD) || defined(BT_OUT_FB)
    render_rate[4] = render_rate[10] = render_hz;
#else
    bt_render = render_hz;
    /* The rate is forced here, not measured. The measurement starts over with it: a window that closes on the real clock in the
     * middle of a test (a few ms of audio over 0.5 s or more of wall time) has nothing to say about the forced value, and since
     * a published rate that stops being confirmed goes unknown (bt_measure) it would otherwise clear it. */
    bt_cand = 0; bt_cand_n = 0; bt_stale_n = 0; bt_unknown = 0; bt_m_ns = 0;
#endif
    bt_out_pair = 0;
    set_stream(stream_hz);
    fresh();
#ifndef BT_OUT_OLD
    bt_idle = BT_IDLE; bt_seen = bt_encodes;
#endif
}

/* Peak of the sine of freq Hz in the last 2000 stream frames, by correlation (handles any phase). */
static double amplitude(const float *x, int n, double freq, double rate) {
    double s = 0, c = 0;
    for (int i = n - 2000; i < n; i++) {
        s += x[i] * sin(2 * M_PI * freq * i / rate);
        c += x[i] * cos(2 * M_PI * freq * i / rate);
    }
    return 2 * sqrt(s * s + c * c) / 2000.0;
}

/* total render frames of a tone at tone_hz, in blocks of `cut`, to a stream at stream_hz; returns the stream frames */
static int run(unsigned render_hz, unsigned stream_hz, float tone_hz, int total, int cut) {
    reset(render_hz, stream_hz);
    tone = tone_hz;
    for (int done = 0; done < total; done += cut) block(4, cut);
    drain();
    tone = 0;
    return got_n;
}

static double max_step(const float *x, int from, int to) {
    double m = 0;
    for (int i = from + 1; i < to; i++) m = fmax(m, fabs((double)x[i] - (double)x[i - 1]));
    return m;
}

#ifndef BT_OUT_OLD
/* The sum of everything the pipeline keeps: it does not move while nobody listens. */
static double bt_sum(void) {
    double s = bt_pend;
    for (int c = 0; c < 2; c++) {
        for (unsigned i = 0; i < sizeof bt_x[0] / sizeof(float); i++) s += fabs(bt_x[c][i]);
        for (unsigned i = 0; i < sizeof bt_h[0] / sizeof(float); i++) s += fabs(bt_h[c][i]);
        for (unsigned i = 0; i < sizeof bt_y[0] / sizeof(float); i++) s += fabs(bt_y[c][i]);
        for (unsigned i = 0; i < sizeof bt_buf[0] / sizeof(float); i++) s += fabs(bt_buf[c][i]);
    }
    return s;
}
#endif

/* ---- regressions ---- */

#if !defined(BT_OUT_OLD) && !defined(BT_OUT_FB)
/* #403: real master callback + SBC frequency byte + sender boundary, before encoding. */
static void test_low_rate(unsigned only) {
    static const struct { unsigned render, rate, tone, alias; } cases[] = {
        {48000, 16000, 13000, 3000}, {48000, 32000, 18000, 14000},
        {48000, 16000, 8100, 7900}, {48000, 32000, 16200, 15800},
        {44100, 16000, 13000, 3000}, {44100, 32000, 18000, 14000},
        {96000, 16000, 13000, 3000}, {96000, 32000, 36000, 12000},
        {88200, 32000, 35100, 9000},
    };
    for (unsigned i = 0; i < sizeof cases / sizeof *cases; i++) {
        unsigned render = cases[i].render, rate = cases[i].rate;
        if (only && rate != only) continue;
        int total = 450 * 40;
        int n = run(render, rate, cases[i].tone, total, 450);
        assert(abs(n - (int)((long long)total * rate / render)) <= 2);
        double alias_l = amplitude(got[0], n, cases[i].alias, rate);
        double alias_r = amplitude(got[1], n, cases[i].alias, rate);
        fprintf(stderr, "SBC %u->%u: %u Hz folds to %u Hz, peaks %.7f/%.7f (%d frames)\n",
                render, rate, cases[i].tone, cases[i].alias, alias_l, alias_r, n);
        assert(alias_l < 0.0025 && alias_r < 0.0025);
        n = run(render, rate, 1000, total, 450);
        assert(abs(n - (int)((long long)total * rate / render)) <= 2);
        assert(fabs(amplitude(got[0], n, 1000, rate) - 0.5) < 0.005);
        assert(fabs(amplitude(got[1], n, 1000, rate) - 0.5) < 0.005);
        unsigned mid = rate == 16000 ? 4000 : 10000;
        n = run(render, rate, mid, total, 450);
        double pass = amplitude(got[0], n, mid, rate);
        fprintf(stderr, "  %u Hz passband: %.6f (source 0.5)\n", mid, pass);
        assert(pass > 0.46 && pass < 0.51);
        assert(fabs(pass - amplitude(got[1], n, mid, rate)) < 1e-4);
    }
}

/* A full input-rate switch changes the half-band path even when the effective
 * rate stays 48 kHz. Each switch must reset its history and restart the
 * existing short fade; this test does not force a source or SBC-rate change. */
static void test_render_switch(void) {
    reset(96000, 16000);
    for (int i = 0; i < 16; ++i) block(4, 450);
    assert(bt_fade == 0);
    const unsigned hz[] = {48000, 96000};
    for (unsigned i = 0; i < sizeof hz / sizeof *hz; ++i) {
        device_rate = (float)hz[i]; bt_render = hz[i];
        block(4, 96);
        fprintf(stderr, "SBC render switch -> %u (effective 48000): fade left %d\n", hz[i], bt_fade);
        assert(bt_fade > 0 && bt_fade < BT_FADE);
        for (int j = 0; j < 4; ++j) block(4, 450);
        assert(bt_fade == 0);
    }
}

/* Check exact stream samples, not just total frame count. Split inside both
 * decimator phases, including one-frame blocks. A full-scale square also
 * exercises the existing saturation at the end of the interpolator. */
static void test_low_rate_splits(void) {
    static float reference[2][8192];
    const unsigned rates[] = {16000, 32000};
    const int cuts[] = {1, 127, 2, 225, 3, 91};
    for (unsigned r = 0; r < sizeof rates / sizeof *rates; ++r) {
        int n = 0;
        for (int split = 0; split < 2; ++split) {
            reset(96000, rates[r]);
            wave = 3;
            tone = tone_r = rates[r] == 16000 ? 8100 : 36000;
            for (int left = 18000, j = 0; left; ++j) {
                int cut = split ? cuts[j % (sizeof cuts / sizeof *cuts)] : 450;
                if (cut > left) cut = left;
                block(4, cut);
                left -= cut;
            }
            drain();
            assert(got_n == (int)(18000 * rates[r] / 96000) && got_n <= 8192);
            if (!split) n = got_n;
            assert(n == got_n);
            for (int c = 0; c < 2; ++c) {
                for (int j = 0; j < n; ++j) assert(isfinite(got[c][j]) && fabsf(got[c][j]) <= 1.0f);
                if (!split) memcpy(reference[c], got[c], (size_t)n * sizeof(float));
                else assert(!memcmp(reference[c], got[c], (size_t)n * sizeof(float)));
            }
            if (split) {
                const unsigned folded = rates[r] == 16000 ? 7900 : 12000;
                double peak = amplitude(got[1], n, folded, rates[r]);
                fprintf(stderr, "irregular cuts: SBC 96000->%u, alias at %u Hz = %.7f\n",
                        rates[r], folded, peak);
                assert(peak < 0.0025);
            }
        }
    }
}

/* The sender runs before the render is ready. Hand it the finished block before returning
 * from that same callback, without an extra callback of queueing or a second copy on drain. */
static void test_latency(void) {
    reset(48000, 44100);
    block(4, 225);
    fprintf(stderr, "hook queue: %d frames (%.3f ms), delivered %lld\n",
            bt_pend, 1000.0 * bt_pend / 44100, delivered);
    assert(delivered > 200 && bt_pend == 0);
    long long before = delivered;
    block0(225);
    drain();
    assert(delivered == before);
    nested = 0;
    block(4, 225); // no sender in this callback: do not reuse an earlier sender object
    assert(delivered == before && bt_pend > 200);
    drain();
    assert(delivered > before && bt_pend == 0);
}

/* Use the shipped libsbc (argv[2]) to check the packet header and frame length,
 * including a sink capped below 32. BT_OUT_QUALITY_OLD exercises stock directly. */
static void test_quality(const char *path) {
    void *lib = dlopen(path, RTLD_NOW | RTLD_GLOBAL);
    if (!lib) fprintf(stderr, "%s\n", dlerror());
    assert(lib);
    int (*init)(void *, unsigned long) = dlsym(lib, "sbc_init");
    void (*finish)(void *) = dlsym(lib, "sbc_finish");
    size_t (*length)(void *) = dlsym(lib, "sbc_get_frame_length");
    int (*reinit)(void *, unsigned long, const void *, size_t) = sbc_reinit_a2dp;
#ifdef BT_OUT_QUALITY_OLD
    reinit = dlsym(lib, "sbc_reinit_a2dp");
#endif
    assert(init && finish && length && reinit);
    unsigned long sbc[16] = {0};
    int16_t pcm[256] = {0};
    uint8_t packet[1024], config[] = {0x22, 0x15, 2, 53};
    assert(init(sbc, 0) == 0);
    static const uint8_t caps[] = {53, 31, 2, 53};
    for (unsigned i = 0; i < sizeof caps; i++) {
        config[3] = caps[i];
        assert(reinit(sbc, 0, config, sizeof config) == 0);
        ssize_t written = 0;
        size_t frame = length(sbc);
        assert(sbc_encode(sbc, pcm, sizeof pcm, packet, sizeof packet, &written) == sizeof pcm);
        fprintf(stderr, "SBC cap %u: packet bitpool %u, frame %zu bytes\n", caps[i], packet[2], frame);
        assert(packet[0] == 0x9c && packet[2] == caps[i] && written == (ssize_t)frame);
    }
    /* A sink that offers more than the phone-stack default gets the default (53 up to 44.1 kHz, 51 at 48 kHz, 31 / 29
     * in mono and dual channel); a lower maximum is kept, and a minimum above the default is honoured. */
    static const struct { uint8_t mode, min, max, want; } hq[] = {
        {0x22, 2, 250, 53}, {0x22, 2, 64, 53}, {0x12, 2, 250, 51}, {0x12, 2, 53, 51}, {0x12, 2, 40, 40}, {0x22, 60, 100, 60},
        {0x82, 2, 250, 53}, {0x42, 2, 250, 53}, {0x28, 2, 250, 31}, {0x14, 2, 250, 29}, {0x24, 2, 250, 31}, {0x18, 2, 250, 29},
    };
    for (unsigned i = 0; i < sizeof hq / sizeof *hq; i++) {
        config[0] = hq[i].mode; config[2] = hq[i].min; config[3] = hq[i].max;
        assert(reinit(sbc, 0, config, sizeof config) == 0);
        ssize_t written = 0;
        assert(sbc_encode(sbc, pcm, sizeof pcm, packet, sizeof packet, &written) > 0);
        fprintf(stderr, "SBC mode %02x %u..%u: packet bitpool %u\n", hq[i].mode, hq[i].min, hq[i].max, packet[2]);
        assert(packet[2] == hq[i].want && written == (ssize_t)length(sbc));
    }
    config[0] = 0x22; config[2] = 2; config[3] = 53;
    hook_test_engine = 0;
    assert(reinit(sbc, 0, config, sizeof config) == 0);
    assert(((uint8_t *)sbc)[sizeof(unsigned long) + 5] == 32);
    hook_test_engine = 1;
    assert(reinit(sbc, 0, config, 3) < 0);
    config[2] = 0;
    assert(reinit(sbc, 0, config, sizeof config) == -EINVAL);
    config[2] = 54;
    assert(reinit(sbc, 0, config, sizeof config) == -EINVAL);
    config[2] = 2; config[3] = 251;
    assert(reinit(sbc, 0, config, sizeof config) == -EINVAL);
    config[0] = 0x28; config[1] = 0x19; config[3] = 100; // mono, 4 subbands: the default (31) is far below the legal ceiling 64
    assert(reinit(sbc, 0, config, sizeof config) == 0);
    ssize_t written = 0;
    assert(sbc_encode(sbc, pcm, 128, packet, sizeof packet, &written) == 128);
    assert(packet[2] == 31 && written == (ssize_t)length(sbc));
    config[2] = 65;
    assert(reinit(sbc, 0, config, sizeof config) == -EINVAL);
    finish(sbc);
}
#endif

/* The filters overshoot a +-1 signal (1.08 at 96 -> 48 kHz, 1.15 at 48 -> 44.1 kHz) and the sender wraps what is past
 * full scale into the opposite polarity: nothing past +-1 may reach it, and a signal that is not a number is silence. */
static void test_clip(void) {
    static const unsigned rates[][2] = {{96000, 48000}, {48000, 44100}, {96000, 44100}};
    for (unsigned r = 0; r < 3; r++) {
        reset(rates[r][0], rates[r][1]);
        wave = 1;
        for (int i = 0; i < 10; i++) block(4, 480);
        drain();
        float peak = 0;
        for (int i = 0; i < got_n; i++) peak = fmaxf(peak, fabsf(got[0][i]));
        assert(got_n > 0 && peak <= 1.0f && peak > 0.9f); /* saturated, not attenuated */
    }
    reset(96000, 44100);
    wave = 2;
    for (int i = 0; i < 4; i++) block(4, 480);
    drain();
    for (int i = 0; i < got_n; i++) assert(isfinite(got[0][i]) && isfinite(got[1][i]) && fabsf(got[0][i]) <= 1.0f);
    /* and does not stay: the last bad frame (400) is out of every filter 43 frames later, the rest is the steady 0.1 */
    assert(got_n > 600);
    for (int i = 260; i < got_n; i++) assert(fabsf(got[0][i] - 0.1f) < 0.002f && fabsf(got[1][i] - 0.1f) < 0.002f);
}

/* Different callback lengths never fall back to Engine's own feed, and lose and repeat nothing. */
static void test_blocks(void) {
    static const int cuts[] = {450, 451, 449, 450, 451, 449, 450, 450, 451, 449, 450, 451, 449, 450, 451, 449};
    reset(96000, 44100);
    tone = 1000;
    int total = 0, calls_after_warmup;
    for (unsigned i = 0; i < sizeof cuts / sizeof *cuts; i++) {
        if (i == 1) stock_calls = 0;
        block(4, cuts[i]);
        total += cuts[i];
    }
    calls_after_warmup = stock_calls;
    drain();
    tone = 0;
    assert(calls_after_warmup == 0 && stock_calls == 0);
    assert(abs(got_n - (int)((long long)total * 44100 / 96000)) <= 2);
    assert(fabs(amplitude(got[0], got_n, 1000, 44100) - 0.5) < 0.005);
}

/* Switching to another speaker's stream rate drops the old state: from the second the new stream starts, it is the
 * same as one that had begun there, and the join is a smooth fade, not a step. */
static void test_rate(void) {
    enum { M = 12, BLK = 450 };
    static float a[4096], fresh_run[4096];
    reset(96000, 44100);
    tone = 1000;
    for (int i = 0; i < M; i++) block(4, BLK);
    drain();
    unsigned long long at = played;
    int before = got_n;
    set_stream(48000);
    for (int i = 0; i < M; i++) block(4, BLK);
    drain();
    int n = got_n - before;
    assert(n > 2000 && n < 4096 && before > 1000);
    memcpy(a, got[0] + before, (size_t)n * sizeof(float));
    /* a new stream beginning at the same place in the music */
    int split = got_n;
    played = at;
    fresh();
    for (int i = 0; i < M; i++) block(4, BLK);
    drain();
    int n2 = got_n - split;
    memcpy(fresh_run, got[0] + split, (size_t)n2 * sizeof(float));
    assert(abs(n - n2) <= 1);
    for (int i = 200; i < n && i < n2; i++) assert(fabsf(a[i] - fresh_run[i]) < 1e-6f);
    /* the join: no step beyond the tone's own (0.5 * 2 pi * 1 kHz / 44.1 kHz = 0.071 per frame) */
    assert(max_step(got[0], before - 50, before + 400) < 0.09);
}

/* A new source (another pair) is faded in from where the last one ended, not switched or smeared through the old history. */
static void test_source(void) {
    reset(96000, 44100);
    for (int i = 0; i < 8; i++) block(4, 450); /* pair 0: +0.1 */
    drain();
    int at = got_n;
    bt_out_pair = 1; /* +0.2 */
    for (int i = 0; i < 8; i++) block(4, 450);
    drain();
    assert(fabsf(got[0][at - 1] - 0.1f) < 0.001f && fabsf(got[0][got_n - 1] - 0.2f) < 0.001f);
    assert(max_step(got[0], at - 20, got_n) < 0.003); /* 0.1 over 128 frames is 0.0008 a frame */
}

/* Engine's sender copies into a 1024-frame ring, and a block that wraps past its end gets the head of the block again for the
 * part after the end. Blocks of 206 or 207 frames (225 at 48 kHz to 44.1 kHz) wrap three times in four laps, so the stream the
 * encoder reads must still be exactly the stream that was sent: the hook never hands over more than fits before the end. */
static void ring_case(unsigned render, unsigned stream, int block_frames, int blocks, unsigned wr0) {
    reset(render, stream);
    memset(ring_self, 0, sizeof ring_self);
    unsigned size = RING;
    memcpy(ring_self + RING_SIZE_AT, &size, sizeof size);
    memcpy(ring_self + RING_WR_AT, &wr0, sizeof wr0);
    ring_rd = wr0; ring_sent_n = ring_read_n = 0;
    test_self = ring_self;
    collect = 0;
    tone = 1000; tone_r = 3000;
    for (int i = 0; i < blocks; i++) block(4, block_frames);
    drain();
    test_self = NULL;
    assert(ring_sent_n > 50 * RING && ring_sent_n < STREAM_MAX && ring_read_n == ring_sent_n);
    for (int c = 0; c < 2; c++) assert(!memcmp(ring_read[c], ring_sent[c], (size_t)ring_sent_n * sizeof(float)));
}
static void test_ring(void) {
#ifndef BT_OUT_NORING /* -DBT_OUT_NORING: the same test against a hook without bt_ring_room (8a57316 and before) */
    /* an object that is not a ring is left alone: no split, whatever the other fields say */
    unsigned char obj[0x80];
    static const unsigned sizes[] = {0, 1, 63, 64, 1024, 65536, 65537, 0xffffffffu}, wrs[] = {0, 5, 1023, 1024, 70000};
    for (unsigned a = 0; a < sizeof sizes / sizeof *sizes; a++)
        for (unsigned b = 0; b < sizeof wrs / sizeof *wrs; b++) {
            memset(obj, 0, sizeof obj);
            memcpy(obj + RING_SIZE_AT, &sizes[a], sizeof sizes[a]);
            memcpy(obj + RING_WR_AT, &wrs[b], sizeof wrs[b]);
            int known = sizes[a] >= 64 && sizes[a] <= 65536 && wrs[b] < sizes[a];
            assert(bt_ring_room(obj) == (known ? (int)(sizes[a] - wrs[b]) : 0));
        }
    assert(bt_ring_room(NULL) == 0);
#endif
    ring_case(48000, 44100, 225, 600, 479);   /* a Gen-1 deck */
    ring_case(96000, 44100, 450, 300, 0);
    ring_case(48000, 48000, 4000, 40, 1000);  /* long blocks come in pieces of up to 512 */
    ring_case(48000, 44100, 225, 600, 1023);
}

/* The shape of a Gen-1 player: the callback is 225 frames 213 times a second (48 kHz) while ALSA, which the first version
 * read the render rate from, says 96 kHz. A second of it must make a second of the stream (44.1 kHz), the same tone. */
static void test_deck(void) {
    reset(48000, 44100);
#if defined(BT_OUT_OLD) || defined(BT_OUT_FB)
    render_rate[4] = 96000;
#else
    bt_render = 0; /* not measured yet */
#endif
    tone = 1000;
    collect = 0;
    for (int i = 0; i < 213 * 3; i++) block(4, 225);
    long long before = delivered;
    for (int i = 0; i < 213; i++) block(4, 225);
    drain();
    assert(llabs((delivered - before) - 44100) < 441); /* a second, within 1 % */
    collect = 1;
    got_n = 0;
    for (int i = 0; i < 53; i++) block(4, 225);
    drain();
    tone = 0;
    assert(fabs(amplitude(got[0], got_n, 1000, 44100) - 0.5) < 0.01 && amplitude(got[0], got_n, 2000, 44100) < 0.01);
}

#if !defined(BT_OUT_OLD) && !defined(BT_OUT_FB)
/* Real time, on the wall clock (opt-in, a few seconds: `test_bt_out realtime`): Engine's master callback of `frames` frames at
 * `hz` on this thread, and the speaker's encoder on another, taking 128 frames at the 44.1 kHz stream rate and calling
 * sbc_encode each time. The hook finds the callback's rate by itself, the encoder does not starve and the queue does not grow. */
static int rt_count;
static unsigned rt_periods, rt_starved;
static volatile int rt_stop;
static void add_ns(struct timespec *t, long long ns) {
    long long n = t->tv_nsec + ns;
    t->tv_sec += (time_t)(n / 1000000000ll);
    t->tv_nsec = (long)(n % 1000000000ll);
}
static void *rt_encoder(void *arg) {
    (void)arg;
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    while (!rt_stop) {
        add_ns(&t, 128ll * 1000000000ll / 44100);
        clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &t, NULL);
        sbc_encode(sbc_fake, NULL, 0, NULL, 0, NULL);
        int have = __atomic_load_n(&rt_queue, __ATOMIC_RELAXED), counting = __atomic_load_n(&rt_count, __ATOMIC_RELAXED);
        if (counting) rt_periods++;
        if (have >= 128) __atomic_sub_fetch(&rt_queue, 128, __ATOMIC_RELAXED);
        else if (counting) rt_starved++;
    }
    return NULL;
}
static void test_realtime(unsigned hz, int frames) {
    reset(hz, 44100);
    bt_render = 0; /* not measured yet */
    collect = 0;
    rt_queue = 0; rt_count = 0; rt_periods = rt_starved = 0; rt_stop = 0;
    hook_test_clock = NULL;
    pthread_t th;
    assert(pthread_create(&th, NULL, rt_encoder, NULL) == 0);
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    long long period = (long long)frames * 1000000000ll / hz;
    for (long i = 0; i * period < 5500000000ll; i++) {
        if (i * period >= 2000000000ll) __atomic_store_n(&rt_count, 1, __ATOMIC_RELAXED); /* after the rate is found */
        add_ns(&t, period);
        clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &t, NULL);
        assert(hook_master_output(NULL, NULL, 0, NULL, 4, out, frames) == 4);
    }
    rt_stop = 1;
    pthread_join(th, NULL);
    hook_test_clock = sim_clock;
    int queued = __atomic_load_n(&rt_queue, __ATOMIC_RELAXED);
    fprintf(stderr, "realtime %u Hz x %d: bt_render %u, encoder periods %u starved %u, queue %d, delivered %lld\n", hz, frames, bt_render, rt_periods, rt_starved, queued, delivered);
    assert(bt_render == hz);
    assert(rt_periods > 1000 && rt_starved * 50 < rt_periods); /* under 2 % */
    assert(queued < 3 * 4096);
}
#endif

int main(int argc, char **argv) {
    const char *only = argc > 1 ? argv[1] : NULL;
    for (int c = 0; c < 10; c++) out[c] = b[c];
    engine_feed[0] = silence[0]; engine_feed[1] = silence[1];
    hook_test_engine = 1;
#if !defined(BT_OUT_OLD) && !defined(BT_OUT_FB)
    hook_test_clock = sim_clock;
#endif
    dsp_originals[DSP_MASTER] = (void *)device;
    bt_send_orig = sender;

    if (only) {
        if (!strcmp(only, "clip")) test_clip();
        else if (!strcmp(only, "blocks")) test_blocks();
        else if (!strcmp(only, "rate")) test_rate();
        else if (!strcmp(only, "source")) test_source();
        else if (!strcmp(only, "deck")) test_deck();
        else if (!strcmp(only, "ring")) test_ring();
#if !defined(BT_OUT_OLD) && !defined(BT_OUT_FB)
        else if (!strcmp(only, "latency")) test_latency();
        else if (!strcmp(only, "render-change")) test_render_switch();
        else if (!strcmp(only, "low-splits")) test_low_rate_splits();
        else if (!strcmp(only, "low16")) test_low_rate(16000);
        else if (!strcmp(only, "low32")) test_low_rate(32000);
        else if (!strcmp(only, "quality")) { assert(argc == 3); test_quality(argv[2]); }
        else if (!strcmp(only, "realtime")) { test_realtime(48000, 225); test_realtime(96000, 450); test_realtime(44100, 225); }
#endif
        else return 2;
        printf("bt out %s: PASS\n", only);
        return 0;
    }
#if defined(BT_OUT_OLD) || defined(BT_OUT_FB)
    return 2;
#else
    /* The stream's sample rate is the encoder's, read from the sbc_t Engine passes to sbc_encode: frequency 2 is 44.1 kHz,
     * 3 is 48 kHz, others are none. Through the real interposer, and only for Engine. */
    for (unsigned f = 0; f < 5; f++) {
        unsigned long sbc[2] = {0, 0};
        ((uint8_t *)sbc)[sizeof(unsigned long)] = (uint8_t)(f == 4 ? 200 : f);
        unsigned counted = bt_encodes;
        stream_rate = 1;
        sbc_encode(sbc, NULL, 0, NULL, 0, NULL);
        assert(bt_encodes == counted + (f == 4 ? 0 : 1)); /* a rate libsbc does not have is not a heartbeat */
        assert(stream_rate == (f == 2 ? 44100u : f == 3 ? 48000u : f == 0 ? 16000u : f == 1 ? 32000u : 1u));
        hook_test_engine = 0;
        stream_rate = 1;
        sbc_encode(sbc, NULL, 0, NULL, 0, NULL);
        assert(bt_encodes == counted + (f == 4 ? 0 : 1) && stream_rate == 1); /* not Engine: untouched */
        hook_test_engine = 1;
    }

    /* Nobody listening (no encoder call): Engine's own feed goes through, and nothing is processed or kept. */
    reset(96000, 44100);
    double before_idle = bt_sum();
    listening = 0;
    for (int i = 0; i < BT_IDLE + 8; i++) block(4, 450);
    assert(stock_calls == BT_IDLE + 8 && bt_pend == 0 && bt_rate == 0 && bt_sum() == before_idle);
    /* a build without the sender hook processes nothing either, and a speaker that has just connected is heard at the next block */
    listening = 1;
    {
        void (*installed)(void *, const float *const *, int) = bt_send_orig;
        int was = nested;
        bt_send_orig = NULL; nested = 0;
        block(4, 450);
        assert(bt_pend == 0 && bt_rate == 0);
        bt_send_orig = installed; nested = was;
    }
    block(4, 450);
    assert(bt_pend == 0 && delivered > 0 && stock_calls == BT_IDLE + 8);
    /* the speaker goes away: after BT_IDLE callbacks without the encoder it is Engine's feed again, and what waited is gone */
    listening = 0;
    for (int i = 0; i < BT_IDLE; i++) block(4, 450);
    stock_calls = 0;
    block(4, 450);
    assert(stock_calls == 1 && bt_pend == 0);

    /* An output pair of the device, as it is (render and stream rate equal): the default is the first pair,
     * not off. Players are 4 channels, a PRIME 4 has 10. Interpolation adds two frames of history. */
    for (int channels = 4; channels <= 10; channels += 6)
        for (int pair = 0; pair < channels / 2; pair++) {
            reset(48000, 48000);
            bt_out_pair = pair;
            for (int i = 0; i < 2; i++) block(channels, 480);
            drain();
            assert(stock_calls == 0 && got_n == 960 && got[0][959] == 0.1f * (float)(pair + 1) && got[1][959] == -0.1f * (float)(pair + 1));
        }

    /* A pair the output does not have is the first pair (lim_poll never stores a negative one). */
    reset(48000, 48000);
    bt_out_pair = 2;
    for (int i = 0; i < 2; i++) block(4, 480);
    drain();
    assert(stock_calls == 0 && got_n == 960 && got[0][959] == 0.1f && got[1][959] == -0.1f);
    /* A hand-edited bt_out=1073741829 or 2147483647: pair * 2 wrapped negative and indexed out[] far below the array. */
    for (int i = 0; i < 2; i++) {
        reset(48000, 48000);
        bt_out_pair = i ? 0x7fffffff : 0x40000005;
        for (int j = 0; j < 2; j++) block(4, 480);
        drain();
        assert(stock_calls == 0 && got_n == 960 && got[0][959] == 0.1f && got[1][959] == -0.1f);
    }

    /* A stream whose rate libsbc does not have is no speaker: Engine's own feed goes through. */
    reset(48000, 48000);
    set_stream(0);
    for (int i = 0; i < BT_IDLE + 8; i++) block(4, 450);
    assert(stock_calls == BT_IDLE + 8 && bt_pend == 0 && bt_rate == 0);

    /* The longest block at the highest ratio (44.1 kHz render to a 48 kHz stream) fits and leaves the position in range. */
    reset(44100, 48000);
    block(4, BT_BLOCK);
    assert(bt_ip >= -2 && bt_pend == 0 && delivered > BT_BLOCK && delivered < BT_OUT);

    /* A call without outputs (a player makes them too) between the kept block and the sender changes nothing: the block
     * goes once, whoever's sender call takes it. */
    reset(48000, 48000);
    bt_out_pair = 1;
    block(4, 480);
    unsigned kept_rate = bt_rate;
    block0(480);
    assert(bt_rate == kept_rate && bt_rate != 0); /* nothing restarts */
    block(4, 480);
    block0(480);
    drain();
    assert(got_n == 960 && got[0][959] == 0.2f && got[1][959] == -0.2f && stock_calls == 0);

    /* The sender wraps what is past full scale: whatever the pair carries is clipped to +-1. */
    reset(48000, 48000);
    level = 20.0f;
    for (int i = 0; i < 2; i++) block(4, 480);
    drain();
    assert(got[0][959] == 1.0f && got[1][959] == -1.0f);

    /* The sender takes 512 frames a call: a long block arrives in pieces, whole. */
    reset(48000, 48000);
    block(4, 4000);
    drain();
    assert(got_n == 4000 && longest_call == 512);

    /* The stream rate is not the render rate. Every pair of rates: the tone keeps its pitch and level on its own channel
     * (L and R carry different pitches), and the stream has render frames * stream rate / render rate frames. 1 kHz at
     * 96 kHz / 44.1 kHz is the Gen-1 case. */
    static const unsigned rates[][2] = {{96000, 44100}, {96000, 48000}, {48000, 44100}, {44100, 48000}, {48000, 48000}, {88200, 44100}};
    for (unsigned r = 0; r < sizeof rates / sizeof *rates; r++) {
        unsigned render = rates[r][0], stream = rates[r][1];
        int total = 450 * 40;
        reset(render, stream);
        tone = 1000; tone_r = 3000;
        for (int done = 0; done < total; done += 450) block(4, 450);
        drain();
        int n = got_n;
        assert(abs(n - (int)((long long)total * stream / render)) <= 2);
        assert(fabs(amplitude(got[0], n, 1000, stream) - 0.5) < 0.005 && amplitude(got[0], n, 3000, stream) < 0.005);
        assert(fabs(amplitude(got[1], n, 3000, stream) - 0.5) < 0.005 && amplitude(got[1], n, 1000, stream) < 0.005);
        n = run(render, stream, 10000, total, 450);
        assert(amplitude(got[0], n, 10000, stream) > 0.45); /* top of the band keeps its level to a dB */
    }

    /* The result does not depend on how the render was cut into blocks (odd lengths too). */
    static float whole[16384];
    int one = run(96000, 44100, 1000, 12000, 4000), cuts_total = 0;
    memcpy(whole, got[0], (size_t)one * sizeof(float));
    static const int cuts[] = {450, 451, 449, 1, 2, 3, 450, 777, 4000, 4000, 1};
    reset(96000, 44100);
    tone = 1000;
    for (unsigned i = 0; i < sizeof cuts / sizeof *cuts; i++) { block(4, cuts[i]); cuts_total += cuts[i]; }
    drain();
    assert(got_n > 0 && abs(got_n - (int)((long long)cuts_total * 44100 / 96000)) <= 2);
    for (int i = 20; i < got_n - 20 && i < one - 20; i++) assert(fabs(got[0][i] - whole[i]) < 1e-5);
    tone = 0;

    /* A 40 kHz tone folds to 8 kHz when every second sample is kept and to 4.1 kHz when a 44.1 kHz stream takes samples
     * of the render as they come; the half-band leaves nothing of it, wherever it would fold. */
    int n = run(96000, 44100, 40000, 450 * 40, 450);
    double energy = 0;
    for (int i = n - 2000; i < n; i++) energy += (double)got[0][i] * got[0][i];
    assert(sqrt(energy / 2000) < 0.001);

    /* A 44.1 kHz stream cannot carry what is above 22.05 kHz: it folds to 44.1 kHz minus its frequency, up in the
     * ultrasound at 21.1 kHz for a tone at 23 kHz. The low-pass leaves of it under 0.1 % (it was 27 % from a 48 kHz
     * render and 15 % from 96 kHz), and the band below it keeps its level. */
    static const struct { float hz, limit; } sweep[] = {{22300, 0.02f}, {22600, 0.007f}, {23000, 0.001f}, {23500, 0.001f}, {23900, 0.001f}};
    for (unsigned s = 0; s < sizeof sweep / sizeof *sweep; s++)
        for (unsigned render = 48000; render <= 96000; render *= 2) {
            n = run(render, 44100, sweep[s].hz, 450 * 40, 450);
            assert(amplitude(got[0], n, 44100.0 - (double)sweep[s].hz, 44100) < (double)sweep[s].limit);
        }
    for (unsigned render = 48000; render <= 96000; render *= 2) {
        n = run(render, 44100, 16000, 450 * 40, 450);
        assert(amplitude(got[0], n, 16000, 44100) > 0.35); /* the low-pass leaves the band alone */
    }

    /* Nobody listens, then somebody does: the stream comes in from silence, not from the first sample's level. */
    reset(96000, 44100);
    for (int i = 0; i < 4; i++) block(4, 450);
    drain();
    assert(got[0][0] == 0.0f && max_step(got[0], 0, got_n) < 0.1f / BT_FADE * 1.5f);

    /* The callback's rate is measured on the wall clock from its own frames, whatever the device says: every rate Engine uses,
     * in 225 and 450 frame blocks, with the clock reading a little off each time. It settles within two windows (1 s),
     * from the 48 kHz it starts at, and a stream second is then 44100 frames. */
    for (unsigned r = 0; r < 4; r++)
        for (int blk = 225; blk <= 450; blk += 225) {
            static const unsigned real[] = {44100, 48000, 88200, 96000};
            reset(real[r], 44100);
            bt_render = 0;
            sim_noise = 300e3;
            tone = 1000;
            collect = 0;
            int settle = 0, calls = (int)(real[r] / (unsigned)blk) * 3;
            for (int i = 0; i < calls; i++) {
                block(4, blk);
                if (!settle && bt_render) settle = i;
            }
            drain();
            assert(bt_render == real[r] && settle * blk * 1e9 / real[r] < 1.2e9);
            long long before = delivered;
            for (int i = 0; i < (int)(real[r] / (unsigned)blk); i++) block(4, blk);
            drain();
            tone = 0;
            assert(llabs((delivered - before) - 44100) < 441);
        }
    /* A callback that stalls, once, in a window (44 ms: 48 kHz reads as 44.1 kHz) changes nothing. */
    reset(48000, 44100);
    bt_render = 0;
    collect = 0;
    for (int i = 0; i < 213 * 6; i++) {
        if (i == 213 * 2 + 107) sim_stall = 44e6;
        block(4, 225);
        if (i > 213 * 2) assert(bt_render == 48000);
    }
    /* A stalled window, a window that fits no rate, and another stalled window are not "twice in a row" either. */
    static const double stalls[3] = {44e6, 400e6, 44e6};
    for (int w = 0; w < 3; w++) {
        while (bt_m_ns) block(4, 225); /* to the end of the window under way */
        for (int i = 0; i < 20; i++) block(4, 225);
        sim_stall = stalls[w];
        block(4, 225);
        while (bt_m_ns) block(4, 225);
        assert(bt_render == 48000);
    }
    /* The rate is found whether or not a speaker listens (the first one is then heard from its first block), nothing is kept
     * for nobody, and until it is known a speaker that does listen gets nothing, not a guess. */
    reset(96000, 44100);
    bt_render = 0;
    listening = 0;
    for (int i = 0; i < 213 * 3; i++) block(4, 450);
    assert(bt_render == 96000 && bt_pend == 0 && bt_rate == 0);
    reset(96000, 44100);
    bt_render = 0;
    block(4, 450);
    assert(bt_pend == 0 && bt_rate == 0 && stock_calls == 0);
    drain();
    assert(got_n == 0);

    /* regressions, above */
    test_ring();
    test_latency();
    test_deck();
    test_clip();
    test_blocks();
    test_rate();
    test_source();

    test_low_rate(0);
    test_render_switch();
    test_low_rate_splits();

    puts("bt out: PASS");
    return 0;
#endif
}
