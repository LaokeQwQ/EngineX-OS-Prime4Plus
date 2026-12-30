/* #333, #506: DVS on CH3 and CH4 of the PRIME 4s. The hook's own ALSA and sequencer wrappers and its DVS worker's tick, against a model of the mixer
 * hardware: two ways to work, with the delays and the queue a real one has. No Engine or device.
 *
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Itools/ui-mod tools/ui-mod/test_mixer_inputs.c -ldl -lpthread -lm -o test-mixer-inputs && ./test-mixer-inputs
 *   Also armhf: arm-linux-gnueabihf-gcc -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard.
 *
 * Proves, sample by sample at the hardware's outputs:
 *  1. The master is never louder than Engine made it: not while the hardware changes over, not when it does not follow, not when Engine sets it up anew;
 *     when it goes back by itself, for no longer than what was already on its way (25 ms).
 *  2. It fades instead of clicking, comes back after every change, and nothing is lost or played twice when the device takes part of a block.
 *  3. With a deck other than Deck 4 on DVS the hardware is asked for CH3 and CH4, the decks read them, Engine records the unit's mix as loud as before,
 *     and Engine's answer to that ("software mixer again") is not passed on. With DVS off, or on Deck 4 alone, everything is as Engine set it up.
 *  4. A hardware that does not follow, or follows and does not play Engine, is set back and left alone until DVS is switched off and on. Other units are
 *     never asked.
 *  5. All of that also when a channel that carries nothing is not exactly zero (steps far below 16 bits).
 *  7. Whichever way it goes back, the decks return as quiet as they were (10 dB down) and come up in six seconds of music, on every output alike.
 *  6. When Engine opens its output anew, or captures no more, nothing is played at the raised level before the hardware is heard again; and the decks do not
 *     stay silent for it.
 *  7. The message to go back is sent until the hardware is seen to have gone; until then the decks play as sorted for the way it works in.
 *  8. When Engine sets the hardware up while the hook is about to ask, Engine's words reach it, all of them.
 *  9. While Engine has Zone on, CH3 is not asked for, and given back; and the status says so.
 * 10. Auto-Gain does not press the raised master into the limiter.
 * 11. A deck keeps its record when CH3 comes for another deck, and when it goes.
 * 12. When CH3 is wanted and cannot be asked for, the status and the journal say why.
 * 13. A mix that is too loud for the second way is turned down as a whole and stays so from beat to beat: it is still the song, and it does not come back
 *     louder than it was.
 * 14. The Headphone Gain of the settings reaches as far as in Engine's way: at +10 a deck's CUE is as loud there as ever, never louder, and the master does not change for it.
 * 15. The journal says how the hardware is found, when it works another way or goes back without the hook, when Zone goes on and off, and what arrived on the inputs
 *     in each minute of DVS; nothing of that in an evening of ordinary changes. It only writes: nothing is said to the hardware or changed in what is played (#506).
 * 16. It says once whether capture 3/4 were silent to the last bit in the first minute of Engine's way, counting nothing while the hardware may work another way.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later WITH EngineX-exception (see LICENSE-EXCEPTION)
 */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"
#include "test_alsa_playback.h"

#include <assert.h>
#include <math.h>

enum { N = 256, FS = 44100, QUEUE = 2 /* blocks the output stream holds */ };
static const double TURN = 6.283185307179586;

/* ---- the mixer hardware ---- */
static struct {
    int way;              /* 1 external USB, 2 software mixer */
    int deaf;             /* does not follow */
    int lost;             /* so many messages do not reach it */
    int slow, next, wait; /* follows so many blocks later */
    long believed;        /* blocks in which the hook took it for way 1 and it was not */
    int mute;             /* does not play Engine in way 1 */
    int answers;          /* it told Engine about way 1, Engine has not said anything yet */
    int32_t queue[QUEUE + 1][N * MI_CH];
    int filled;           /* blocks in the queue */
    long played;          /* frames */
    double noise, tone3, tone4; /* levels of the two raw inputs */
    double hum;           /* capture 3/4 carries this in Engine's way */
    int dither;           /* the largest value of a channel that carries nothing, in steps of 32 bits */
} hw;

/* What came out since the last look. */
static struct {
    double top;           /* the largest master / Engine's master */
    long loud;            /* frames above 1 */
    double jump;          /* the largest change of that ratio from one frame to the next */
    double now;           /* the last ratio */
    long silent, longest; /* frames in a row without a master */
    double wrong;         /* anything in the headphones that is not Engine's headphones */
    double apart;         /* booth, headphones or zone at another level than the master, in Engine's way */
} out;

static double master_at(long t) { return .11 * sin(TURN * 97.0 * (double)t / FS) + .012; } /* never 0 for long; -18 dB, as one track is */
static int cue_only;
static double cue_level;
static int paused;            /* Engine plays nothing */
static double phones_at(long t) { return .08 * sin(TURN * 131.0 * (double)t / FS) + .01; }
static int32_t s32(double v) { return (int32_t)(v * 2147483647.0); }

static double before = 1.0;   /* the ratio of the frame before */
static void hw_play(const int32_t *b) {
    for (int i = 0; i < N; i++, b += MI_CH, hw.played++) {
        const double gain = hw.way == 1 ? hw.mute ? 0.0 : .1 : 1.0;
        const double main = gain * b[0] / 2147483647.0, phones = gain * b[hw.way == 1 ? 2 : 4] / 2147483647.0;
        const double m = master_at(hw.played), p = phones_at(hw.played);
        if (fabs(m) > .02) {
            const double r = main / m;
            if (fabs(r) > out.top) out.top = fabs(r);
            if (fabs(r) > 1.001) out.loud++;
            if (fabs(r - before) > out.jump) out.jump = fabs(r - before);
            before = out.now = r;
            if (fabs(r) < .001) { if (++out.silent > out.longest) out.longest = out.silent; } else out.silent = 0;
        } else {
            before = main / (m == 0 ? 1e-9 : m);
        }
        if (fabs(p) > .02) {
            const double r = phones / p;
            cue_level = r;
            if (r < -.001 || r > 1.001) out.wrong = fabs(r) > out.wrong ? fabs(r) : out.wrong;
            if (hw.way != 1 && fabs(m) > .02) {
                const double all[4] = {main / m, b[2] / 2147483647.0 / m, b[6] / 2147483647.0 / m, r};
                for (int c = 1; c < 4; c++) if (fabs(all[c] - all[0]) > out.apart) out.apart = fabs(all[c] - all[0]);
            }
        }
    }
}

static long capture_t;
static void hw_capture(int32_t *b) {
    static unsigned seed = 1;
    for (int i = 0; i < N; i++, b += MI_CH, capture_t++) {
        double ch[MI_CH] = {0};
        const double t = (double)capture_t / FS, l3 = hw.tone3 * sin(TURN * 1000.0 * t), r3 = hw.tone3 * cos(TURN * 1000.0 * t);
        seed = seed * 1103515245u + 12345u;
        const double n = hw.noise * ((double)(seed >> 16 & 255) - 127.5) / 127.5;
        const double l4 = hw.tone4 * sin(TURN * 1000.0 * t) + n, r4 = hw.tone4 * cos(TURN * 1000.0 * t) + n;
        const double mix = paused ? 0.0 : .7 * master_at(capture_t); /* the unit's mix, 3 dB below the master */
        if (hw.way == 3) { /* mixing by itself, as after a reset: CH3 and CH4 on 5/6 and 7/8 */
            ch[4] = l3; ch[5] = r3; ch[6] = l4; ch[7] = r4;
        } else if (hw.way == 1) {
            ch[0] = l3; ch[1] = r3; ch[2] = l4; ch[3] = r4;
            ch[4] = ch[5] = hw.mute ? 0.0 : mix * MI_LOW; /* made of Engine's raised master, 20 dB lower */
        } else {
            ch[0] = ch[1] = mix; ch[4] = l4; ch[5] = r4;
            ch[2] = ch[3] = hw.hum;
        }
        for (int c = 0; c < MI_CH; c++) b[c] = s32(ch[c]) + (hw.dither ? (int)((seed >> (c * 2) & 0xffff) % (unsigned)(2 * hw.dither + 1)) - hw.dither : 0);
    }
}

/* ---- ALSA ---- */
static int out_pcm, in_pcm;
static unsigned long takes = N; /* frames the device takes at a time */
static int32_t half[N * MI_CH];
static unsigned long half_n;
static const void *last_buffer;
static long fake_writei(void *pcm, const void *buffer, unsigned long size) {
    assert(pcm == (void *)&out_pcm);
    last_buffer = buffer;
    unsigned long n = size < takes ? size : takes;
    if (n > N - half_n) n = N - half_n;
    memcpy(half + half_n * MI_CH, buffer, n * MI_CH * 4u);
    if ((half_n += n) == N) {
        assert(hw.filled <= QUEUE);
        memcpy(hw.queue[hw.filled++], half, sizeof half);
        half_n = 0;
    }
    return (long)n;
}
static long fake_readi(void *pcm, void *buffer, unsigned long size) {
    assert(pcm == (void *)&in_pcm && size == N);
    hw_capture(buffer);
    return (long)size;
}
static int fake_state(void *pcm) { (void)pcm; return 3; }
static int fake_prepare(void *pcm) { (void)pcm; return 0; }

/* ---- the sequencer ---- */
static int engine_seq, engine_panel, own_seq, own_open, told_way[64], told;
static int lit, light[16]; /* messages to the panel, and the FX select lights (12-15) */
static void hw_changes(void) { /* it dims the FX select lights each time */
    if (hw.way != hw.next) for (int n = 12; n < 16; n++) light[n] = 1;
    hw.way = hw.next;
}
static int fake_client(void *seq) { return seq == (void *)&engine_seq ? 128 : 129; }
static int fake_open(void **seq, const char *name, int streams, int mode) { assert(!strcmp(name, "default") && streams == 1 && mode == 1); own_open++; *seq = &own_seq; return 0; }
struct query { uchar root[2], addr[2]; int type, index; };
static struct query one_query;
static int fake_q_malloc(void **q) { *q = &one_query; return 0; }
static void fake_q_free(void *q) { (void)q; }
static void fake_q_root(void *q, const uchar *a) { memcpy(((struct query *)q)->root, a, 2); }
static void fake_q_type(void *q, int t) { ((struct query *)q)->type = t; }
static void fake_q_index(void *q, int i) { ((struct query *)q)->index = i; }
static void (*meanwhile)(void); /* what Engine does while the hook is about to say something */
static int fake_q_ask(void *seq, void *q) {
    struct query *x = q;
    if (meanwhile) { void (*f)(void) = meanwhile; meanwhile = NULL; f(); }
    assert(seq == (void *)&own_seq && x->type == 0);
    if (x->root[0] != 128 || x->root[1] != 7 || x->index) return -2; /* Engine's port 7 has one reader, the mixer hardware */
    x->addr[0] = 20; x->addr[1] = 0;
    return 0;
}
static const uchar *fake_q_addr(const void *q) { return ((const struct query *)q)->addr; }

/* What reaches the mixer hardware, from Engine or from the hook. */
static int fake_send(void *seq, void *event) {
    const uchar *e = event;
    struct sc_seq_ext ext;
    memcpy(&ext, e + 16, sizeof ext);
    if (seq == (void *)&engine_panel) {
        lit++;
        if (e[0] == 6 && e[16] == 15) light[e[17] & 15] = e[18];
        return SEQ_EV_SIZE;
    }
    if (seq == (void *)&own_seq) assert(e[0] == SEQ_SYSEX && e[1] == 4 && e[3] == 253 && e[14] == 20 && e[15] == 0);
    else assert(e[14] == 254 && e[13] == 7);
    if (e[0] != SEQ_SYSEX) return SEQ_EV_SIZE;
    const uchar *b = ext.ptr;
    assert(b[0] == 0xF0 && b[ext.len - 1] == 0xF7);
    if (b[6] != 0x63) return SEQ_EV_SIZE;
    told_way[told++ & 63] = b[9];
    if (hw.deaf || (hw.lost && hw.lost--)) return SEQ_EV_SIZE;
    hw.next = b[9] == 1 ? 1 : 2; /* 0 captures as 2 does */
    hw.wait = hw.slow;
    if (!hw.wait) hw_changes();
    if (b[9] == 1) hw.answers = 1;
    return SEQ_EV_SIZE;
}
static void engine_lights(int channel, int note, int velocity) {
    uchar e[SEQ_EV_SIZE] = {6};
    e[13] = 1; e[14] = 254; e[15] = 253; e[16] = (uchar)channel; e[17] = (uchar)note; e[18] = (uchar)velocity;
    assert(snd_seq_event_output_direct(&engine_panel, e) == SEQ_EV_SIZE);
}
static void engine_zone(int on) { /* zoneOutActivated of JC11*_Mixer_Assignments.qml */
    uchar e[SEQ_EV_SIZE] = {10};
    const uint32_t cc[2] = {0x65, on ? 4 : 0};
    e[13] = 7; e[14] = 254; e[15] = 253; e[16] = 15;
    memcpy(e + 20, cc, sizeof cc);
    assert(snd_seq_event_output_direct(&engine_seq, e) == SEQ_EV_SIZE);
}
static void engine_phones(int gain) { /* headphoneGain of JC11*_Mixer_Assignments.qml: -10 to +10 dB */
    uchar e[SEQ_EV_SIZE] = {10};
    const uint32_t cc[2] = {0x5f, (uint32_t)(gain + 10)};
    e[13] = 7; e[14] = 254; e[15] = 253; e[16] = 15;
    memcpy(e + 20, cc, sizeof cc);
    assert(snd_seq_event_output_direct(&engine_seq, e) == SEQ_EV_SIZE);
}
static int engine_says(int way) {
    uchar b[11] = {0xF0, 0x00, 0x02, 0x0B, 0x00, 0x08, 0x63, 0x00, 0x01, (uchar)way, 0xF7}, e[SEQ_EV_SIZE] = {SEQ_SYSEX, 4, 0, 253};
    struct sc_seq_ext ext = {sizeof b, b};
    e[13] = 7; e[14] = 254; e[15] = 253;
    memcpy(e + 16, &ext, sizeof ext);
    return snd_seq_event_output_direct(&engine_seq, e);
}

/* ---- time ---- */
static uint64_t clock_ms;
static long engine_t;           /* the frame Engine makes next */
static double heard_mix;        /* Engine's captured mix against the usual one, largest and smallest */
static int engine_hears_input;  /* a raw input came through to Engine */
static int check_capture = 1;
static int no_capture;          /* Engine does not capture for so many blocks (-1: ever) */
static int no_ticks;            /* the worker does not come to look */
static int no_journal;          /* nor the settings poll */
static unsigned blocks;
static int peak[4];             /* what reached the decoder, by pair */
static void block(void) {
    static int32_t in[N * MI_CH], made[N * MI_CH];
    if (hw.wait && !--hw.wait) hw_changes();
    if (hw.filled) { /* the hardware plays the oldest block */
        hw_play(hw.queue[0]);
        memmove(hw.queue[0], hw.queue[1], sizeof hw.queue[0] * (size_t)--hw.filled);
    }
    const long t0 = capture_t;
    const int captured = !no_capture;
    if (no_capture > 0) no_capture--;
    if (captured) assert(snd_pcm_readi(&in_pcm, in, N) == N);
    for (int i = 0; i < N && check_capture && captured; i++) {
        const double usual = .7 * master_at(t0 + i);
        if (fabs(usual) > .02) heard_mix = in[i * MI_CH] / 2147483647.0 / usual;
        for (int c = 2; c < MI_CH; c++) if (hw.way == 1 && in[i * MI_CH + c]) engine_hears_input = 1;
    }
    for (int i = 0; i < N; i++, engine_t++) {
        int32_t *f = made + i * MI_CH;
        f[0] = f[1] = f[2] = f[3] = f[6] = f[7] = s32(master_at(engine_t));
        f[4] = f[5] = s32(phones_at(engine_t));
        if (paused) memset(f, 0, 4u * MI_CH);
        if (cue_only) f[0] = f[1] = f[2] = f[3] = f[6] = f[7] = 0;
    }
    for (unsigned long done = 0; done < N;) {
        const long n = snd_pcm_writei(&out_pcm, made + done * MI_CH, N - done);
        assert(n > 0);
        done += (unsigned long)n;
    }
    static int16_t s[4][DVS_RT_MAX_FRAMES * 2u];
    uint32_t nf = 0, r = 0;
    while (dvs_ring.slots && dvs_rt_pop_with_streams(&dvs_ring, s, &nf, &r, NULL))
        for (unsigned p = 0; p < 4; p++) for (unsigned i = 0; i < nf * 2; i++) if (abs(s[p][i]) > peak[p]) peak[p] = abs(s[p][i]);
    for (int k = 0; k < 2; k++) { /* 5.8 ms a block; the worker looks every 3 ms or so */
        clock_ms += 3;
        if (!no_ticks) mi_tick(clock_ms);
    }
    if (++blocks % 170u == 0u && !no_journal) mi_journal(clock_ms); /* the settings poll: once a second or so */
    if (mi_card && hw.way != 1) hw.believed++;
    if (hw.answers) { /* JC11_Mixer_Device.qml: any answer but "0" and it says 2 again */
        hw.answers = 0;
        assert(engine_says(2) == SEQ_EV_SIZE);
        if (mi_engine.ms > clock_ms) mi_engine.ms = clock_ms; /* the clock of this test */
    }
}
static void run(int ms) { for (long long i = 0; i < (long long)ms * FS / 1000 / N + 1; i++) block(); } /* a minute and more */
static void look(void) { memset(&out, 0, sizeof out); }

static void engine_sets_up(void) { /* as mixerModeDelayedSetup does */
    assert(engine_says(0) == SEQ_EV_SIZE && engine_says(2) == SEQ_EV_SIZE);
    mi_engine.ms = clock_ms;
}
static void dvs_on(unsigned decks) {
    for (unsigned d = 0; d < 4; d++) dvs_requested_modes[d] = decks >> d & 1u ? 2 : 0;
    dvs_refresh_deck_bindings("JC11", 4u);
}
static int asked(int way) { return told && told_way[(told - 1) & 63] == way; }

static void write_file(const char *path, const char *text) {
    FILE *f = fopen(path, "w");
    assert(f && fputs(text, f) >= 0 && fclose(f) == 0);
}

static void start(const char *dir, const char *board) {
    static char code[300], path[300];
    snprintf(code, sizeof code, "%s/product-code", dir);
    write_file(code, board);
    product_code_path = code;
    snprintf(path, sizeof path, "%s/card0", dir); (void)mkdir(path, 0700);
    snprintf(path, sizeof path, "%s/card0/id", dir); write_file(path, "Audio\n"); /* what a real PRIME 4 calls it */
    alsa_sysfs_sound_root = dir;
    memset(&mi, 0, sizeof mi); memset(&mi_change, 0, sizeof mi_change); memset(&hw, 0, sizeof hw); memset(&mi_engine, 0, sizeof mi_engine);
    mi_holds = mi_card = mi_wanted = told = 0; mi_out = 0;
    hw.way = 2; hw.noise = 2e-5; engine_t = hw.played = capture_t = 0; half_n = 0; heard_mix = 1; engine_hears_input = 0; clock_ms += 100000;
    memset(dvs_requested_modes, 0, sizeof dvs_requested_modes);
    dvs_refresh_deck_bindings(board, 4u);
    dvs_pcm_record_capture(&in_pcm, "hw:0", FS, MI_CH, DVS_ALSA_FMT_S32_LE, 32u, 3, 0);
    assert(test_playback_setup(&out_pcm, FS, MI_CH) == 0);
    assert(__atomic_load_n(&alsa_writei_guards_on, __ATOMIC_ACQUIRE));
    look();
}
static void stop(void) { dvs_pcm_forget_capture(&in_pcm); mi_out = 0; }

static void no_harm(const char *what, double jump) {
    if (out.loud || out.top > 1.001 || out.wrong > 0 || out.jump > jump)
        printf("%s: master %.3f x, %ld frames too loud, headphones %.3f, jump %.4f\n", what, out.top, out.loud, out.wrong, out.jump);
    assert(!out.loud && out.wrong == 0 && out.jump <= jump);
}
static const double FADE = 1.05 / (.01 * FS); /* 10 ms */

/* The hardware has been told to go back, or went: Engine's sound returns 10 dB down and comes up in 6 s, on every output alike, no second steeper than the steepest until r10. */
static void comes_up(const char *what) {
    int i = 0;
    while ((hw.way != 2 || !out.silent) && i++ < 1200) block(); /* 7 s: silence, in Engine's way */
    assert(hw.way == 2 && out.silent);
    look(); before = 0.0;
    for (i = 0; i < 400 && out.now < .25; i++) block();
    run(20);
    const double low = out.now;
    if (low < .3155 || low > .35) printf("%s: the decks return at %.3f\n", what, low);
    assert(low > .3155 && low < .35);
    double was = low, tenth[60] = {low};
    for (int k = 1; k < 60; k++) { /* tenths of a second */
        run(94);
        const double should = low * pow(10, k / 120.0); /* 10 dB in 60 of them */
        if (out.now < was || fabs(out.now - should) > .03) printf("%s: after %.1f s at %.3f, should be %.3f\n", what, k * .1, out.now, should);
        assert(out.now >= was && fabs(out.now - should) < .03);
        was = tenth[k] = out.now;
        if (k >= 10) assert(20 * log10(tenth[k] / tenth[k - 10]) < 1.94); /* .5 to .625 */
    }
    run(400);
    if (out.apart > .002) printf("%s: an output is %.3f apart from the master\n", what, out.apart);
    assert(out.now > .999 && out.apart < .002 && !out.loud && out.jump <= FADE);
    look(); run(500);
    assert(out.top < 1.001 && out.now > .999 && out.longest == 0);
}

static void test_two_turntables(const char *dir, unsigned long part) {
    takes = part;
    start(dir, "JC11");
    engine_sets_up();
    run(300);
    dvs_on(8); /* Deck 4 alone reads CH4 as Engine left it */
    run(4000);
    assert(!mi.armed && told == 2 && dvs_rt_deck_pair(&dvs_ring, 3) == 2u && out.now > .999 && out.longest == 0);
    if (part == N) { const void *own = last_buffer; block(); assert(own == last_buffer); } /* Engine's own buffer goes to the device */

    for (int n = 12; n < 16; n++) engine_lights(15, n, n == 13 ? 127 : 1); /* the second effect is chosen */
    look();
    dvs_on(12); /* Deck 3 as well */
    run(1000);
    assert(hw.way == 1 && asked(1) && told == 3 && mi_card && mi_change.state == MI_SECOND);
    assert(dvs_rt_deck_pair(&dvs_ring, 2) == 1u && dvs_rt_deck_pair(&dvs_ring, 3) == 2u);
    memset(light, 0, sizeof light); lit = 0; /* the hardware has dimmed them all */
    engine_lights(0, 10, 40);
    assert(lit == 5 && light[13] == 127 && light[12] == 1 && light[14] == 1 && light[15] == 1); /* back with Engine's next message, */
    engine_lights(0, 10, 41);
    assert(lit == 6); /* once */
    no_harm("on", FADE);
    assert(fabs(out.now - MI_LOW) < .006 && out.longest > 0 && out.longest < FS / 6); /* 10 dB less, after a sixth of a second at most */
    engine_hears_input = 0; hw.tone3 = .2; hw.tone4 = .1; look();
    memset(peak, 0, sizeof peak);
    run(500);
    assert(!engine_hears_input && fabs(heard_mix - .632) < .007); /* the recording is 4 dB quieter than ever, as any mix was until r10, and has no timecode */
    assert(told == 3 && hw.way == 1); /* Engine said "software mixer" to the answer: not passed on */
    assert(peak[1] > 6000 && peak[1] < 6700 && peak[2] > 3000 && peak[2] < 3400); /* both records reach the decks as they are */
    no_harm("both records", FADE); assert(out.longest == 0);
    paused = 1; run(5000); paused = 0; run(200); /* no deck plays for a while: nothing changes */
    assert(mi_change.state == MI_SECOND && told == 3 && fabs(out.now - MI_LOW) < .006);

    look();
    dvs_on(0);
    for (int k = 0; k < 170; k++) { block(); engine_lights(0, 10, 40 + k % 2); } /* 1 s, in which Engine's meters go on */
    assert(light[13] == 127 && light[12] == 1); /* and the lights are right afterwards as well */
    assert(hw.way == 2 && asked(2) && told == 4 && !mi_card);
    no_harm("off", FADE);
    assert(out.now > .33 && out.now < .42 && out.longest > 0 && out.longest < FS / 6); /* on its way up, */
    run(5600);
    assert(!mi.armed && out.now > .999); /* and then Engine's blocks go out untouched again */
    no_harm("off, and up", FADE);
    assert(own_open == 1);
    stop();
    takes = N;
}

static void test_does_not_follow(const char *dir) {
    start(dir, "JC11S");
    engine_sets_up();
    hw.deaf = 1;
    run(300);
    dvs_on(1);
    run(6000);
    assert(mi_change.state == MI_REFUSED && !hw.believed && out.now > .999);
    no_harm("does not follow", FADE);
    assert(out.longest < FS * 6 / 5 && !strcmp(mi_change.why, "does not follow"));
    const int asks = told;
    look(); run(8000);
    assert(told == asks && out.longest == 0 && out.now > .999); /* left alone */
    hw.deaf = 0;
    dvs_on(0); run(500); dvs_on(1); run(4000);
    assert(mi_change.state == MI_SECOND && hw.way == 1); /* off and on: asked again */
    no_harm("follows later", FADE);
    hw.way = 2; hw.deaf = 1; /* it goes back and is deaf again, */
    run(8000);
    assert(mi_change.state == MI_REFUSED && out.now > .999);
    hw.deaf = 0;
    engine_sets_up(); /* until it is set up anew, as after a restart of its own */
    look(); run(4000);
    assert(mi_change.state == MI_SECOND && hw.way == 1);
    no_harm("follows when set up anew", FADE);
    stop();
}

static void test_follows_slowly(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    hw.slow = 60; /* 0.35 s */
    dvs_on(5);
    run(4000);
    assert(mi_change.state == MI_SECOND && hw.way == 1 && !hw.believed && fabs(out.now - MI_LOW) < .006);
    dvs_on(0);
    run(7300);
    assert(mi_change.state == MI_FIRST && hw.way == 2 && out.now > .999);
    no_harm("follows slowly", FADE);
    stop();
}

/* DVS is on at the start, and Engine's sound begins later than its mixer set-up. */
static void test_sound_starts_late(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    dvs_on(12);
    for (int i = 0; i < 2000; i++) mi_tick(clock_ms += 4); /* 8 s without a block */
    assert(told == 2 && mi_change.state == MI_QUIET);
    run(1000);
    assert(mi_change.state == MI_SECOND && told == 3 && fabs(out.now - MI_LOW) < .006);
    no_harm("sound starts late", FADE);
    dvs_on(0);
    for (int i = 0; i < 400; i++) mi_tick(clock_ms += 4); /* and it stops before DVS goes off: the hardware is told all the same */
    assert(mi_change.state == MI_FIRST && hw.way == 2 && told == 4); /* once: what was captured before that says nothing about what came of it */
    stop();
}

static void test_does_not_play_engine(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    hw.mute = 1;
    dvs_on(3);
    run(3500);
    assert(mi_change.state == MI_SECOND); /* it follows, and the decks are silent, */
    run(8000);
    assert(mi_change.state == MI_REFUSED && hw.way == 2 && out.now > .999 && out.longest < FS * 5 / 2 && !strcmp(mi_change.why, "does not play the decks")); /* for no more than two seconds and a half */
    no_harm("does not play Engine", FADE);
    stop();
}

static void test_goes_back_by_itself(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    dvs_on(6);
    run(4000);
    assert(mi_change.state == MI_SECOND);
    for (int k = 0; k < 5; k++) {
        look(); hw.way = 2;
        run(k < 3 ? 3500 : 7500);
        assert(out.loud < FS / 40 && out.wrong < 5.01); /* what was on its way */
        if (k < 3) assert(mi_change.state == MI_SECOND && hw.way == 1 && fabs(out.now - MI_LOW) < .006);
        else { assert(mi_change.state == MI_REFUSED && out.now > .999 && !strcmp(mi_change.why, "goes back by itself")); break; } /* it does not hold: as Engine set it up */
    }
    stop();
}

static void *engine_thread(void *arg) { (void)arg; assert(engine_says(0) == SEQ_EV_SIZE); return NULL; }
static void test_engine_sets_up_anew(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    dvs_on(4);
    run(4000);
    assert(mi_change.state == MI_SECOND);
    for (int k = 0; k < 6; k++) {
        look();
        pthread_t t;
        const int before = told;
        assert(!pthread_create(&t, NULL, engine_thread, NULL)); /* waits until the raised level is gone */
        for (int i = 0; i < 400 && __atomic_load_n(&told, __ATOMIC_ACQUIRE) == before; i++) { block(); usleep(300); }
        assert(!pthread_join(t, NULL));
        assert(told > before && engine_says(2) == SEQ_EV_SIZE);
        mi_engine.ms = clock_ms;
        run(1500);
        assert(hw.way == 2 && out.now > .34 && out.now < .46); /* as Engine set it up, */
        no_harm("set up anew", 10 * FADE);
        look(); run(3000);
        assert(hw.way == 1 && mi_change.state == MI_SECOND); /* and CH3 again when it has finished */
        no_harm("after that", FADE);
    }
    assert(engine_says(1) == SEQ_EV_SIZE && asked(1)); /* controller mode: Engine's last word is passed on, */
    hw.answers = 0; /* it quits and does not listen any more */
    dvs_on(0); run(1000);
    assert(hw.way == 1 && !mi_card); /* and the hook says nothing after it */
    stop();
}

/* What the hook writes into the journal from listen_in() on. */
static char journal[65536];
static FILE *journal_file;
static int journal_to;
static void listen_in(void) {
    fflush(stderr);
    journal_file = tmpfile();
    journal_to = dup(2);
    assert(journal_file && journal_to >= 0 && dup2(fileno(journal_file), 2) == 2);
}
static void listen_out(void) {
    fflush(stderr);
    assert(dup2(journal_to, 2) == 2 && !close(journal_to));
    rewind(journal_file);
    journal[fread(journal, 1, sizeof journal - 1, journal_file)] = 0;
    assert(!fclose(journal_file));
    fputs(journal, stderr);
}
static int said(const char *what) {
    int n = 0;
    for (const char *at = journal; (at = strstr(at, what)) != NULL; at++) n++;
    return n;
}

static const char found[] = "is found working", changed[] = "and the hook did not change it", itself[] = "went back to Engine's way by itself",
                  three[] = "capture 3/4 in the first", silent[] = "s of Engine's way: exactly silent";

/* #506: the hardware's way is what it is, whatever the hook holds it for. */
static void test_how_it_is_found(const char *dir) {
    start(dir, "JC11"); /* a restart that leaves the hardware as the session before had it */
    hw.way = hw.next = 1;
    listen_in();
    run(2500);
    listen_out();
    assert(said("is found working as a computer's sound card (Engine has not yet spoken to it)") == 1);
    listen_in();
    engine_sets_up();
    run(2500);
    listen_out();
    assert(hw.way == 2 && told == 2 && said("now works in Engine's way") == 1);
    stop();

    start(dir, "JC11"); /* and one that resets it */
    hw.way = hw.next = 3;
    listen_in();
    run(2500);
    listen_out();
    assert(said("is found working mixing by itself, as after a reset") == 1);
    listen_in();
    engine_sets_up();
    run(2500);
    listen_out();
    assert(said("now works in Engine's way") == 1);
    hw.way = hw.next = 3; /* reset while the unit is on */
    listen_in();
    run(2500);
    listen_out();
    assert(said("now works mixing by itself, as after a reset, and the hook did not change it") == 1 && told == 2);
    stop();
}

/* Left working as a computer's sound card with DVS off: the journal says so, and that is all. */
static void test_only_written(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    run(3000);
    hw.way = hw.next = 1;
    run(100);
    look();
    listen_in();
    run(5000);
    listen_out();
    assert(said("now works as a computer's sound card, and the hook did not change it") == 1);
    assert(hw.way == 1 && told == 2 && !mi.armed && out.now > .099 && out.now < .101 && out.jump < .001);
    stop();
}

static void test_the_journal(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    listen_in();
    run(2500);
    listen_out();
    assert(said("is found working in Engine's way (Engine has spoken to it)") == 1);
    listen_in(); /* an evening of changes: CH3 comes and goes, Engine sets the hardware up anew */
    for (int k = 0; k < 3; k++) {
        dvs_on(12); run(2500);
        assert(mi_change.state == MI_SECOND);
        dvs_on(8); run(8000);
        assert(mi_change.state == MI_FIRST && hw.way == 2);
    }
    dvs_on(12); run(2500);
    engine_sets_up(); run(8000);
    assert(mi_change.state == MI_SECOND);
    dvs_on(0); run(8000);
    listen_out();
    assert(!said(changed) && !said(itself) && !said(found));

    dvs_on(12); run(4000);
    listen_in();
    hw.way = hw.next = 2; /* gone, unasked */
    run(4000);
    listen_out();
    assert(said(itself) == 1 && mi_change.state == MI_SECOND);

    listen_in();
    engine_zone(0); engine_zone(1); engine_zone(1); run(8000); engine_zone(0); run(4000);
    listen_out();
    assert(said("Zone is on: the ZONE socket plays CH4 before its fader") == 1 && said("Zone is off: the ZONE socket plays the main mix") == 1);

    dvs_on(8); run(8000);
    listen_in(); /* a hardware that will not stay one way does not fill the journal */
    for (int k = 0; k < 20; k++) {
        hw.way = hw.next = 1; run(2500);
        hw.way = hw.next = 3; run(2500);
    }
    listen_out();
    assert(said(changed) <= 12 && said(changed) >= 6);
    stop();
}

/* What a real unit's log has to show before anything may act on 3/4: silent to the last bit in Engine's way, or how far from it. */
static void test_three_and_four(const char *dir) {
    start(dir, "JC11"); /* DVS off; the hardware left in the other way until Engine speaks: none of that is counted */
    hw.way = hw.next = 1;
    listen_in();
    run(3000);
    listen_out();
    assert(!said(three));
    listen_in();
    engine_sets_up();
    run(50000);
    listen_out();
    assert(!said(three)); /* not before a minute */
    listen_in();
    run(15000);
    listen_out();
    assert(said("capture 3/4 in the first 60 s of Engine's way: exactly silent") == 1);
    listen_in();
    run(70000);
    listen_out();
    assert(!said(three)); /* once */
    stop();

    start(dir, "JC11"); /* far below what the hook takes for silence, and said all the same */
    hw.hum = 3e-6;
    engine_sets_up();
    listen_in();
    run(65000);
    listen_out();
    assert(said("in the first 60 s of Engine's way: not silent, up to 6442 of 2147483647 (the hook takes up to 8192 for silence)") == 1 && !said("as a computer's"));
    stop();

    start(dir, "JC11"); /* CH3 is asked for soon: what there was is written, with nothing of the other way */
    engine_sets_up();
    listen_in();
    run(4000);
    dvs_on(4);
    run(5000);
    listen_out();
    assert(mi_change.state == MI_SECOND && said(three) == 1 && said(silent) == 1);
    stop();

    start(dir, "JC11"); /* and so when Engine hands the unit to a computer */
    engine_sets_up();
    listen_in();
    run(4000);
    assert(engine_says(1) == SEQ_EV_SIZE);
    hw.answers = 0; /* it quits and does not listen any more */
    run(5000);
    listen_out();
    assert(hw.way == 1 && said(three) == 1 && said(silent) == 1);
    stop();
}

static void test_levels_by_the_minute(void) {
    char line[96] = "";
    const uint16_t chan[DVS_RT_MAX_CHANNELS] = {100, 90, 0, 0, 20000, 19000, 0, 0}, quiet[DVS_RT_MAX_CHANNELS] = {0};
    uint64_t t = 5000000;
    int n = 0;
    for (int i = 0; i < 1000; i++, t += 100) n += dvs_levels_tell(t, i % 50 ? quiet : chan, line, sizeof line); /* 100 s */
    assert(n == 1 && !strcmp(line, "1/2 100/90, 3/4 0/0, 5/6 20000/19000, 7/8 0/0"));
    t += 90000; /* DVS was off: a minute begins anew, with nothing of before */
    assert(!dvs_levels_tell(t, quiet, line, sizeof line));
    for (n = 0; n == 0; t += 100) n = dvs_levels_tell(t, quiet, line, sizeof line);
    assert(!strcmp(line, "1/2 0/0, 3/4 0/0, 5/6 0/0, 7/8 0/0"));
}

/* The settings poll writes it, with DVS off, and no worker is started for that. */
static void test_written_by_the_settings_poll(const char *dir) {
    static char conf[300];
    snprintf(conf, sizeof conf, "%s/settings.conf", dir);
    write_file(conf, "led_brightness=100\n");
    start(dir, "JC11");
    four_deck_settings = conf;
    engine_sets_up();
    no_journal = 1;
    run(1000);
    listen_in();
    lim_poll_step(1, 0);
    listen_out();
    no_journal = 0;
    assert(said("is found working in Engine's way") == 1);
    assert(!__atomic_load_n(&dvs_worker_started, __ATOMIC_ACQUIRE));
    stop();
}

static void test_other_units(const char *dir) {
    static const char *const boards[] = {"JC16", "JP24", "JP21", "NH08"};
    for (unsigned k = 0; k < 4; k++) {
        start(dir, boards[k]);
        assert(!mi_out); /* never a stream to sort */
        engine_sets_up();
        for (unsigned d = 0; d < 4; d++) dvs_requested_modes[d] = 2;
        dvs_refresh_deck_bindings(boards[k], 1u);
        check_capture = 0;
        run(4000);
        check_capture = 1;
        assert(!mi_wanted && !mi.armed && told == 2 && out.longest == 0);
        stop();
    }
    start(dir, "JC11");
    mi_note_output(&out_pcm, "hw:1", FS, 2, 2, 3, 1); /* the stream is set up again as something else */
    assert(!mi_out);
    stop();
}

/* Channels that carry nothing are not quite zero: less than a tenth of a 16-bit step, which no log of a real unit would show. */
static void test_right_channel_alone_counts_as_loud(void) {
    int32_t in[MI_CH] = {0}, out[MI_CH] = {0};
    in[1] = 1 << 24; /* right side of the master pair only */
    struct mixer_inputs m = {0};
    m.now = m.want = 1; m.level = 1.0f;
    mi_play(&m, in, out, 1, FS);
    assert(MI_GET(m.loud));
}

static void test_silence_is_not_zero(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    hw.dither = 6000;
    hw.deaf = 1;
    dvs_on(1);
    run(6000);
    assert(mi_change.state == MI_REFUSED && !hw.believed && out.now > .999);
    no_harm("does not follow, not quite silent", FADE);
    hw.deaf = 0; hw.mute = 1;
    dvs_on(0); run(500); dvs_on(1); run(7500);
    assert(mi_change.state == MI_REFUSED && hw.way == 2 && !strcmp(mi_change.why, "does not play the decks"));
    run(4500);
    hw.mute = 0;
    dvs_on(0); run(500); dvs_on(1); run(4000);
    assert(mi_change.state == MI_SECOND && hw.way == 1 && fabs(out.now - MI_LOW) < .006);
    no_harm("follows later, not quite silent", FADE);
    look(); hw.way = 2;
    run(3500);
    assert(out.loud < FS / 40 && mi_change.state == MI_SECOND && hw.way == 1); /* seen when it goes back by itself */
    look();
    dvs_on(0); run(7000);
    assert(mi_change.state == MI_FIRST && hw.way == 2 && out.now > .999 && out.longest < FS / 6);
    no_harm("off, not quite silent", FADE);
    stop();
}

/* The sound card is lost and comes back: Engine opens its output anew, and its capture some blocks later. */
static void opened_again(int later) {
    assert(MI_GET(mi_out) == (uintptr_t)&out_pcm);
    mi_out = 0;
    hw.filled = 0; half_n = 0; hw.played = engine_t;
    mi_note_output(&out_pcm, "hw:0", FS, MI_CH, DVS_ALSA_FMT_S32_LE, 3, 1);
    no_capture = later;
    look(); before = 0.0;
}
static void test_opened_again(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    dvs_on(4);
    run(4000);
    assert(mi_change.state == MI_SECOND && out.now < .323);
    opened_again(12); /* the hardware is as it was: the sound returns as soon as it is heard, and nothing is asked */
    const int asks = told;
    run(60);
    assert(out.silent > 0 && out.top < .001);
    run(200);
    assert(mi_change.state == MI_SECOND && told == asks && fabs(out.now - MI_LOW) < .006);
    no_harm("opened again", FADE);

    hw.way = 2; /* it has started anew and works as Engine will set it up: never a raised block */
    opened_again(12);
    run(4000);
    assert(mi_change.state == MI_SECOND && hw.way == 1 && fabs(out.now - MI_LOW) < .006 && out.longest < FS / 2);
    no_harm("opened again, the hardware anew", FADE);

    opened_again(-1); /* Engine plays and does not capture any more: the decks must not stay silent */
    run(8200);
    assert(hw.way == 2 && mi_change.state == MI_REFUSED && !strcmp(mi_change.why, "cannot be heard") && out.now > .999 && out.longest < 2 * FS);
    no_harm("no capture", FADE);
    no_capture = 0; run(1000); /* and when it does: asked again */
    assert(mi_change.state == MI_SECOND && hw.way == 1 && fabs(out.now - MI_LOW) < .006);
    no_harm("captures again", FADE);
    stop();

    start(dir, "JC11"); /* the capture alone stops, and then the hardware goes back */
    engine_sets_up();
    dvs_on(4);
    run(4000);
    no_capture = 40;
    run(100); look();
    hw.way = 2; run(100);
    no_harm("the capture stops", FADE);
    run(4000);
    assert(mi_change.state == MI_SECOND && hw.way == 1 && fabs(out.now - MI_LOW) < .006);
    stop();
}

/* The message to go back is lost, once or for long. */
static void test_told_again(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    dvs_on(4);
    run(4000);
    assert(mi_change.state == MI_SECOND);
    look(); hw.lost = 1;
    dvs_on(0); run(7800);
    assert(mi_change.state == MI_FIRST && hw.way == 2 && out.now > .999 && !mi.armed && out.longest < FS);
    no_harm("told again", FADE);

    dvs_on(4); run(1000);
    assert(mi_change.state == MI_SECOND);
    look(); hw.deaf = 1;
    dvs_on(0); run(3000);
    assert(hw.way == 1 && fabs(out.now - MI_LOW) < .006 && out.longest < 2 * FS); /* it stays: the decks are heard, at the right places and as sorted for it */
    const int asks = told;
    run(20000);
    assert(told == asks);
    hw.deaf = 0;
    run(16000);
    assert(mi_change.state == MI_FIRST && hw.way == 2 && out.now > .999 && !mi.armed);
    no_harm("goes back later", FADE);
    hw.deaf = 1; dvs_on(4); run(1000); hw.deaf = 0; run(3000); /* and none of that is left over when CH3 is wanted again */
    dvs_on(0); run(500); dvs_on(4); run(1500);
    assert(mi_change.state == MI_SECOND && mi_card);
    stop();
}

/* A deck that plays from its record on CH4 goes on when CH3 comes for another deck, and when it goes: the decoder starts anew whenever the number of a
 * deck's input changes, and the deck stands still until the record is known again. */
static double turned(unsigned d) { return dvs_ring.motion[d].turned; }
static void test_a_playing_deck_goes_on(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    hw.tone4 = .1;
    dvs_on(8);
    run(4000);
    assert(dvs_rt_deck_pair(&dvs_ring, 3) == 2u && turned(3) > 0);
    for (int k = 0; k < 2; k++) { /* DVS of Deck 3 on and off */
        dvs_on(k ? 8 : 12);
        long still = 0, most = 0;
        double was = turned(3);
        for (int i = 0; i < 300; i++) {
            block();
            assert(dvs_rt_deck_pair(&dvs_ring, 3) == 2u);
            still = turned(3) == was ? still + 1 : 0;
            if (still > most) most = still;
            was = turned(3);
        }
        assert(hw.way == (k ? 2 : 1) && most <= 2); /* the hardware changes over in the middle of a block */
    }
    /* Deck 1 has found the one record, on CH4. Zone goes on and off: it stays with it. */
    dvs_on(1); run(3000);
    assert(mi_change.state == MI_SECOND);
    pthread_mutex_lock(&dvs_pair_mu); dvs_pair_now[0] = 3u; dvs_pairs_publish(); pthread_mutex_unlock(&dvs_pair_mu); /* what the worker does when it hears it */
    hw.tone3 = .2; engine_hears_input = 0; run(200);
    assert(!engine_hears_input); /* the other input, which no deck reads, does not get to Engine either */
    engine_zone(1); run(1000);
    assert(hw.way == 2 && dvs_rt_deck_pair(&dvs_ring, 0) == 2u);
    engine_zone(0); run(1000);
    assert(hw.way == 1 && dvs_rt_deck_pair(&dvs_ring, 0) == 2u);
    dvs_on(9); /* and Deck 4's own input goes to Deck 4 when that wants it */
    assert(dvs_rt_deck_pair(&dvs_ring, 0) == 1u && dvs_rt_deck_pair(&dvs_ring, 3) == 2u);
    stop();
}

/* CH3 is wanted and cannot be asked for: the page and the journal say why, once. */
static void test_says_why(const char *dir) {
    char path[300], text[4096];
    snprintf(path, sizeof path, "%s/journal", dir);
    const int err = dup(2);
    assert(err >= 0 && freopen(path, "w", stderr));
    start(dir, "JC11"); /* Engine has not said anything to the hardware, */
    stop();
    dvs_on(1);
    for (int i = 0; i < 7500; i++) mi_tick(clock_ms += 4); /* and for half a minute it has no sound: it starts */
    fflush(stderr);
    struct stat journal;
    const int quiet = stat(path, &journal) == 0 && journal.st_size == 0;
    dvs_pcm_record_capture(&in_pcm, "hw:0", FS, MI_CH, DVS_ALSA_FMT_S32_LE, 32u, 3, 0);
    mi_note_output(&out_pcm, "hw:0", FS, MI_CH, DVS_ALSA_FMT_S32_LE, 3, 1);
    run(2000);
    const int early = mi_ch3;
    run(18000);
    engine_sets_up();
    run(4000);
    const int then = mi_ch3, state = mi_change.state;
    stop();
    start(dir, "JC11");
    engine_sets_up();
    mi_note_output(&out_pcm, "hw:0", FS, MI_CH, 32 /* S24_3LE */, 3, 1);
    dvs_on(1);
    run(20000);
    const int form = mi_ch3;
    dvs_on(8); run(100);
    const int alone = mi_ch3;
    stop();
    fflush(stderr);
    assert(dup2(err, 2) == 2 && !close(err));
    FILE *f = fopen(path, "r");
    assert(f);
    text[fread(text, 1, sizeof text - 1, f)] = 0;
    fclose(f);
    assert(quiet && early == DVS_CH3_SETUP && then == DVS_CH3_USED && state == MI_SECOND && form == DVS_CH3_FORMAT && alone == DVS_CH3_USED);
    const char *a = strstr(text, "has not set the mixer hardware up"), *b = strstr(text, "another form (output 8 channels, format 32");
    assert(a && !strstr(a + 1, "has not set the mixer hardware up") && b && !strstr(b + 1, "another form"));
}

/* Engine sets the hardware up at the very moment the hook asks for CH3: its own words count, and they are never cut in half. */
static void test_engine_and_hook_at_once(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    run(4000);
    dvs_on(4);
    mi_tick(clock_ms);
    no_ticks = 1; run(100); no_ticks = 0;
    assert(mi_change.state == MI_QUIET && MI_GET(mi.now) && MI_GET(mi.silent) >= FS / 16u); /* silent: the next tick asks */
    const int asks = told;
    mi_engine.ms = clock_ms + 1; /* Engine has begun: "0" is on its way out, and it has not come as far as saying that it is new */
    mi_tick(clock_ms);
    assert(told == asks && !mi_holds);
    assert(engine_says(0) == SEQ_EV_SIZE && engine_says(2) == SEQ_EV_SIZE && told == asks + 2 && asked(2)); /* and "2" reaches the hardware */
    mi_engine.ms = clock_ms;
    run(1500);
    assert(hw.way == 2 && out.now > .999);
    run(3000);
    assert(mi_change.state == MI_SECOND && hw.way == 1);
    no_harm("at once", FADE);

    dvs_on(0); run(7000);
    mi_engine.ms = clock_ms + 100; /* it has spoken after this tick has looked at the clock */
    dvs_on(4);
    mi_tick(clock_ms);
    assert(mi_change.state == MI_FIRST);
    mi_engine.ms = clock_ms;
    run(200);
    assert(mi_change.state == MI_FIRST && out.now > .999);

    look();
    meanwhile = engine_sets_up; /* all of Engine's words between the hook's decision and its message: way 1 is the hardware's last, and Engine's counts */
    run(6500);
    assert(!meanwhile && mi_change.state == MI_SECOND && hw.way == 1 && fabs(out.now - MI_LOW) < .006);
    no_harm("in between", FADE);
    stop();
}

/* With Zone on, Engine plays Deck 4 on the Zone channels, which only Engine's way of the hardware plays: CH3 has to wait, and is given back. */
static void test_zone(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    engine_zone(1);
    dvs_on(1);
    run(5000);
    assert(told == 2 && !mi.armed && out.longest == 0 && out.now > .999 && mi_ch3 == DVS_CH3_ZONE);
    engine_zone(0);
    run(1000);
    assert(mi_change.state == MI_SECOND && hw.way == 1 && mi_ch3 == DVS_CH3_USED);
    engine_zone(1);
    run(7000);
    assert(mi_change.state == MI_FIRST && hw.way == 2 && out.now > .999 && mi_ch3 == DVS_CH3_ZONE);
    no_harm("zone", FADE);
    dvs_on(8); run(100);
    assert(mi_ch3 == DVS_CH3_USED); /* Deck 4 alone does not need CH3 */
    engine_zone(0);
    stop();
}

/* A PRIME 4 owner (#506): MASTER is turned up while DVS makes the decks quieter, and whatever ends that makes everything 10 dB louder at once. */
static void in_second(const char *dir) {
    start(dir, "JC11");
    engine_sets_up();
    dvs_on(4);
    run(4000);
    assert(mi_change.state == MI_SECOND && fabs(out.now - MI_LOW) < .006);
}
static void test_comes_up_slowly(const char *dir) {
    in_second(dir); dvs_on(0); comes_up("DVS off"); assert(!mi.armed); stop();
    in_second(dir); dvs_on(8); comes_up("DVS on Deck 4 alone"); assert(!mi.armed); stop();
    in_second(dir); engine_zone(1); comes_up("Zone on"); engine_zone(0); stop();
    in_second(dir); hw.way = 2; hw.deaf = 1; comes_up("the hardware goes back and stays there"); stop();
    in_second(dir); hw.mute = 1; comes_up("the hardware does not play the decks any more"); stop();
    in_second(dir); no_capture = -1; comes_up("nothing is captured any more"); no_capture = 0; stop();
    in_second(dir); hw.way = 2; hw.deaf = 1; opened_again(12); comes_up("the sound card comes back"); stop();
    in_second(dir); hw.lost = 1; dvs_on(0); comes_up("told twice"); stop();
    in_second(dir); /* Engine sets the hardware up, as after a loose plug of the panel, and DVS goes off meanwhile */
    pthread_t t;
    const int was = told;
    assert(!pthread_create(&t, NULL, engine_thread, NULL));
    for (int i = 0; i < 400 && __atomic_load_n(&told, __ATOMIC_ACQUIRE) == was; i++) { block(); usleep(300); }
    assert(!pthread_join(t, NULL) && engine_says(2) == SEQ_EV_SIZE);
    mi_engine.ms = clock_ms;
    dvs_on(0); comes_up("set up anew"); stop();

    in_second(dir); /* DVS off in a break: the next track must not begin 10 dB louder either */
    paused = 1; run(500); dvs_on(0); run(20000);
    assert(mi_change.state == MI_FIRST && mi.rising);
    paused = 0; look(); before = 0.0;
    run(300);
    assert(out.top < .40 && out.now > .316);
    run(6000);
    assert(out.now > .999 && !mi.armed);
    stop();

    in_second(dir); /* on again before it is up: from where it is, and quiet the next time as well */
    dvs_on(0); run(2000);
    assert(out.now > .42 && out.now < .51);
    look(); dvs_on(4); run(2000);
    assert(mi_change.state == MI_SECOND && fabs(out.now - MI_LOW) < .006 && out.top < .51);
    no_harm("on again on the way up", FADE);
    dvs_on(0); comes_up("off again"); stop();

    start(dir, "JC11"); /* a hardware that does not follow was never quieter: full level at once, as before the attempt */
    engine_sets_up();
    hw.deaf = 1;
    dvs_on(4); run(4500);
    assert(mi_change.state == MI_REFUSED && !mi.rising && out.now > .999);
    stop();
}

/* Auto-Gain brings the master up to -4.4 dBFS. On top of that the raised level would sit in the limiter all the time. */
static double two_decks = .4; /* -8 dBFS: together 2 dB more than there is room for in the second way */
static uint32_t quiet_master(void *host, void *context, int ic, const float *const *in, int oc, float *const *o, int frames) {
    static long t;
    (void)host; (void)context; (void)ic; (void)in;
    for (int i = 0; i < frames; i++, t++) for (int c = 0; c < oc; c++) o[c][i] = (float)(two_decks * sin(TURN * 97.0 * (double)t / FS));
    return (uint32_t)oc;
}
static void test_auto_gain(const char *dir) {
    static float ch[MI_CH][N];
    float *o[MI_CH];
    static int32_t made[N * MI_CH], sent[N * MI_CH];
    for (int c = 0; c < MI_CH; c++) o[c] = ch[c];
    start(dir, "JC11");
    dsp_originals[DSP_MASTER] = (void *)quiet_master;
    gain_enabled = 1;
    for (int way = 1; way <= 4; way++) { /* Engine's way, with CH3, and back; and with CH3 what fits in there */
        two_decks = way == 4 ? .3 : .4;
        const double room = way == 2 ? SC_ROOM_TOP / (.4 * MI_MASTER) : 1.0; /* what does not fit is turned down as a whole, by this and no more */
        mi.armed = 1; mi.sound = 1; mi.want = mi.now = way % 2 == 0; mi.level = 1.0f; mi.first = 0;
        mi.room[0] = mi.room[1] = (struct sc_room){0}; /* as at every change of the way: what the last one had to turn down is not for this one (test_dsp_smooth.c has a mix that goes on) */
        double top = 0, limited = 0, straight = 0;
        for (int k = 0; k < 1500; k++) {
            assert(hook_master_output(NULL, NULL, 0, NULL, MI_CH, o, N) == MI_CH);
            for (int i = 0; i < N; i++) for (int c = 0; c < MI_CH; c++) made[i * MI_CH + c] = s32(ch[c][i]);
            mi.unheard = 0;
            mi_play(&mi, made, sent, N, FS);
            for (int i = 0; i < N && k > 1400; i++) {
                if (fabs(ch[0][i]) > top) top = fabs(ch[0][i]);
                const double should = way % 2 == 0 ? ch[0][i] * MI_MASTER * room : ch[0][i], is = sent[i * MI_CH] / 2147483647.0;
                if (fabs(should) < .5) { if (fabs(is - should) > limited) limited = fabs(is - should); straight++; }
            }
        }
        assert(straight > 1000);
        if (way % 2 == 0) assert(top < two_decks + .0001 && limited < .001); /* the DJ's own level, and below the limiter's knee nothing is bent or turned down */
        else assert(top > .55 && top < .65);
    }
    gain_enabled = 0;
    two_decks = .4;
    stop();
}

/* A PRIME 4 owner (#506): with the channel's gain at 2 o'clock, two turntables distort at the master and in the headphones. A song with a kick on every beat,
 * its peaks `db` above a song at full level, for 20 s. At the sockets: how much of it is not the song, and how much its loudness moves within a beat. */
static double beat_at(long t) {
    const double s = (double)t / FS, at = fmod(s, .484);
    return .178 * tanh(2.2 * (sin(TURN * (48 * at + 5 * (1 - exp(-at * 45)))) * exp(-at * 9) + .3 * sin(TURN * 110 * s) + .2 * sin(TURN * 1320 * s))) / .985;
}
static int32_t plug[1024 * MI_CH];
static unsigned long plug_n, plug_takes;
static long to_plug(void *pcm, const void *b, unsigned long n) {
    (void)pcm;
    if (n > plug_takes) n = plug_takes;
    assert(plug_n + n <= 1024);
    memcpy(plug + plug_n * MI_CH, b, n * MI_CH * 4u);
    plug_n += n;
    return (long)n;
}
struct heard { double bent, moves, loud, top; };
static struct heard play_beats(double db, double seconds, long *t, int skip) { /* channel 0 is the master, 2 the headphones in the second way */
    static int32_t made[N * MI_CH];
    const double gain = pow(10.0, db / 20.0);
    const int hop = FS * 484 / 1000 / N; /* blocks a beat */
    struct heard h = {0};
    double xy = 0, xx = 0, yy = 0, low = 1e9, high = 0, all_xx = 0, all_yy = 0, left = 0;
    for (int k = 0; k < (int)(seconds * FS / N); k++) {
        double x[N];
        for (int i = 0; i < N; i++, ++*t) {
            x[i] = gain * beat_at(*t);
            for (int c = 0; c < MI_CH; c++) made[i * MI_CH + c] = s32(x[i]);
        }
        mi.unheard = 0; mi.first = 0; plug_n = 0;
        for (unsigned long done = 0; done < N;) done += (unsigned long)mi_writei(&out_pcm, made + done * MI_CH, N - done, FS, to_plug, fake_state, fake_prepare);
        if (k < skip) continue;
        double bxy = 0, bxx = 0, byy = 0;
        for (int i = 0; i < N; i++) {
            const double y = plug[i * MI_CH] / 2147483647.0 * (mi.now ? .1 : 1.0);
            if (mi.now) assert(plug[i * MI_CH + 1] == plug[i * MI_CH] && plug[i * MI_CH + 3] == plug[i * MI_CH + 2]);
            if (fabs(plug[i * MI_CH] / 2147483647.0) > h.top) h.top = fabs(plug[i * MI_CH] / 2147483647.0);
            bxy += x[i] * y; bxx += x[i] * x[i]; byy += y * y;
        }
        const double g = bxy / bxx;
        left += byy - g * bxy; /* what is left when the song is taken away, with this block's own loudness */
        xy += bxy; xx += bxx; yy += byy; all_xx += bxx; all_yy += byy;
        if (g < low) low = g;
        if (g > high) high = g;
        if ((k - skip) % hop == hop - 1) { if (high / low > h.moves) h.moves = high / low; low = 1e9; high = 0; }
    }
    h.bent = 10 * log10(left / all_yy + 1e-15);
    h.moves = 20 * log10(h.moves);
    h.loud = 10 * log10(all_yy / all_xx);
    return h;
}
static void test_loud_mix(const char *dir) {
    long t = 0;
    for (int part = 0; part < 2; part++) {
        plug_takes = part ? 100 : 1024; /* the device takes part of every block: nothing is turned down twice */
        for (int db = 0; db <= 12; db += 3) {
            start(dir, "JC11");
            mi.armed = 1; mi.sound = 1; mi.want = mi.now = 1; mi.level = 1.0f;
            const struct heard h = play_beats(db, 12.0, &t, 600); /* after the first beats, 3.5 s: up to 3 dB are the limiter's until a beat has come again (test_dsp_smooth.c) */
            printf("a song at %+3d dB, the device takes %4lu: not the song %6.1f dB, moves %.2f dB in a beat, %5.1f dB against Engine's, top %.3f\n", db, plug_takes, h.bent, h.moves, h.loud, h.top);
            assert(h.bent < -40 && h.moves < .3 && h.top < .9881);
            if (db <= 3) assert(fabs(h.loud + 10.0) < .1); /* a song, and a usual mix, fit */
            else assert(h.loud < -10.4 && h.loud > -10.0 - db); /* quieter, and never quieter than the song at its usual level */
        }
        /* the gain is turned back: in some seconds it is back to 5 dB, for it may have been a mix; and in 12 minutes without one as loud as ever, to the last bit */
        (void)play_beats(0, 4.5 + 5.0, &t, 0);
        const double back = play_beats(0, 2.0, &t, 0).loud;
        assert(back > -10.0 - 5.1 && back < -10.0 + .1);
        static int32_t in[N * MI_CH], o[N * MI_CH];
        for (int i = 0; i < N * MI_CH; i++) in[i] = s32(.15 * sin(i));
        for (int k = 0; k < 720 * FS / N; k++) { mi.unheard = 0; mi_play(&mi, in, o, N, FS); }
        for (int i = 0; i < N; i++) assert(o[i * MI_CH] == mi_round((float)in[i * MI_CH] * (MI_MASTER / 2147483648.0f)) && o[i * MI_CH + 2] == mi_round((float)in[i * MI_CH + 4] * (MI_GAIN / 2147483648.0f)));
        /* and DVS off in the middle of a loud mix: the decks return as quiet as they were, not 10 dB down from their full level */
        const struct heard was = play_beats(12, 6.0, &t, 200);
        mi.want = 0; mi.sound = 0;
        (void)play_beats(12, .05, &t, 0);
        assert(!mi.now && mi.rising);
        mi.sound = 1;
        const struct heard is = play_beats(12, .1, &t, 4);
        printf("DVS off: %.1f dB, then %.1f dB\n", was.loud, is.loud);
        assert(is.loud < was.loud + 1.0 && is.loud > was.loud - 1.0);
        (void)play_beats(12, 13.0, &t, 0);
        assert(!mi.rising && fabs(play_beats(12, 1.0, &t, 0).loud) < .001);
        stop();
    }
}

/* Who reads which turntable, for every choice of decks. */
/* "The headphone level is very low, with the Headphone gain in the settings turned up to 10" (#506). The CUE of one deck, `db` above a song at full level, as loud as Engine sends
 * it to the master with the fader up. At the sockets, before the hardware's own Headphone Gain and its knob: how loud against Engine's way, how much is not the song. */
struct cue { double loud, bent, top, step; };
static struct cue play_cue(int gain, double db, double seconds, int32_t *master, int blocks) {
    static int32_t made[N * MI_CH], sent[N * MI_CH];
    const double level = .1811 / .178 * pow(10.0, db / 20.0); /* measured in the real 5.4.0 */
    struct cue c = {0};
    double xx = 0, yy = 0, left = 0, was = 0;
    long t = 0;
    engine_phones(gain);
    for (int k = 0; k < (int)(seconds * FS / N); k++) {
        double x[N], bxy = 0, bxx = 1e-12, byy = 0;
        for (int i = 0; i < N; i++, t++) {
            x[i] = level * beat_at(t);
            for (int ch = 0; ch < MI_CH; ch++) made[i * MI_CH + ch] = s32(ch == 4 || ch == 5 ? x[i] : ch < 2 ? .5 * x[i] : 0);
        }
        mi.unheard = 0; mi.first = 0;
        mi_play(&mi, made, sent, N, FS);
        if (master && k < blocks) for (int i = 0; i < N; i++) {
            if (gain == 0) master[k * N + i] = sent[i * MI_CH];
            else assert(master[k * N + i] == sent[i * MI_CH]);
        }
        for (int i = 0; i < N; i++) {
            const double y = sent[i * MI_CH + 2] / 2147483647.0;
            assert(sent[i * MI_CH + 2] == sent[i * MI_CH + 3]);
            if (fabs(y) > c.top) c.top = fabs(y);
            bxy += x[i] * y; bxx += x[i] * x[i]; byy += y * y;
        }
        const double g = bxy / bxx;
        if (k && fabs(g / was - 1) > c.step) c.step = fabs(g / was - 1);
        was = g;
        if (k < 6 * FS / N) continue;
        left += byy - g * bxy; xx += bxx; yy += byy;
    }
    c.loud = 10 * log10(yy / xx) - 20.0; /* the hardware takes 20 dB off */
    c.bent = 10 * log10(left / yy + 1e-15);
    return c;
}
static void test_phones(const char *dir) {
    enum { BLOCKS = 8 * FS / N };
    static int32_t master[BLOCKS * N];
    static const int gains[] = {0, -10, 4, 5, 7, 10};
    static const double songs[] = {-12, -6, 0, 3};
    for (unsigned s = 0; s < sizeof songs / sizeof *songs; s++)
        for (unsigned g = 0; g < sizeof gains / sizeof *gains; g++) {
            start(dir, "JC11");
            mi.armed = 1; mi.sound = 1; mi.want = mi.now = 1; mi.level = 1.0f;
            const struct cue c = play_cue(gains[g], songs[s], 12.0, master, BLOCKS);
            const double all = gains[g] <= 4 ? -6.0 : gains[g] - 10; /* what the hardware's own gain cannot give any more is ours */
            printf("a CUE at %+3.0f dB, Headphone Gain %+3d: %5.1f dB against Engine's way, not the song %6.1f dB, top %.3f\n", songs[s], gains[g], c.loud, c.bent, c.top);
            assert(c.loud < all + .05 && c.top < .9881); /* as loud as ever, never louder */
            if (songs[s] < -5) assert(c.loud > all - .05 && c.bent < -60); /* it fits: exactly, and nothing is bent */
            if (songs[s] <= 0 && gains[g] == 10) assert(c.loud > -4.4 && c.bent < -25); /* a bare kick at full level: 1.7 dB of the 6 and more */
        }
    /* The DJ moves the setting while a deck is on CUE: it goes there within a tenth of a second, without a step. */
    start(dir, "JC11");
    mi.armed = 1; mi.sound = 1; mi.want = mi.now = 1; mi.level = 1.0f;
    (void)play_cue(4, -12, 1.0, NULL, 0);
    engine_phones(10);
    const struct cue c = play_cue(10, -12, 8.0, NULL, 0);
    assert(c.loud > -.05 && c.loud < .05 && c.step < .08 && mi.more > 1.995f && mi.phones == MI_PHONES_MORE);
    /* What is no such setting changes nothing. */
    uchar e[SEQ_EV_SIZE] = {10};
    const uint32_t odd[][2] = {{0x5f, 21}, {0x5f, 0xffffffffu}, {0x5e, 3}, {0x15f, 3}};
    for (unsigned i = 0; i < sizeof odd / sizeof *odd; i++) {
        e[13] = 7; e[14] = 254; e[15] = 253; e[16] = 15;
        memcpy(e + 20, odd[i], sizeof odd[i]);
        assert(snd_seq_event_output_direct(&engine_seq, e) == SEQ_EV_SIZE && mi.phones == MI_PHONES_MORE);
    }
    stop();
}

static void test_pairs(void) {
    for (uint32_t on = 1; on < 16; on++) {
        uint8_t home[4], order[4];
        uint32_t pair[4] = {0};
        dvs_rt_pairs_for_card(on, home, order);
        assert(home[2] == 1u && home[3] == 2u && order[0] == 1u && order[1] == 2u && order[2] == DVS_RT_PAIR_INVALID);
        (void)dvs_pairs_choose(home, order, on, 0u, 0u, 1, pair);
        int used = 0, decks = 0, readers[2] = {0};
        for (unsigned d = 0; d < 4; d++) {
            if (!(on >> d & 1u)) continue;
            decks++;
            if (pair[d] >= 2u && pair[d] <= 3u) readers[pair[d] - 2u]++;
        }
        used = (readers[0] > 0) + (readers[1] > 0);
        assert(readers[0] <= 1 && readers[1] <= 1 && used == (decks < 2 ? 1 : 2));
        if ((on & 0xcu) == 0u && (on & 1u)) assert(pair[0] == 2u); /* left deck, left input */
        if ((on & 0xcu) == 0u && (on & 2u)) assert(pair[1] == 3u);
        for (uint32_t other = 0; other < 256; other++) { /* wherever they were when the inputs came or went: never two on one input */
            uint32_t q[4];
            int twice = 0;
            for (unsigned d = 0; d < 4; d++) q[d] = other >> (2u * d) & 3u ? (other >> (2u * d) & 3u) + 1u : (uint32_t)DVS_RT_PAIR_INVALID;
            for (unsigned d = 0; d < 4; d++) for (unsigned o = 0; o < d; o++) if ((on >> d & 1u) && (on >> o & 1u) && q[d] == q[o] && q[d] <= 4u) twice = 1;
            if (twice) continue; /* not a state the decks can be in */
            dvs_pairs_keep(home, on, q);
            for (unsigned d = 0; d < 4; d++) for (unsigned o = 0; o < d; o++) assert(!(on >> d & 1u) || !(on >> o & 1u) || q[d] != q[o] || q[d] > 4u);
        }
        if (decks == 1) { /* one record: found on either input */
            for (uint32_t p = 1; p < 3; p++) {
                uint32_t q[4];
                memcpy(q, pair, sizeof q);
                (void)dvs_pairs_choose(home, order, on, 1u << p, 0u, 0, q);
                for (unsigned d = 0; d < 4; d++) if (on >> d & 1u) assert(q[d] == p + 1u);
            }
        }
    }
}

/* The CUE comes back with the fader down, even if no speaker plays for several seconds. */
static void test_cue_only_hand_back(const char *dir) {
    int ok = 1;
    for (int gain = 0; gain <= 10; gain += 10) {
        for (unsigned long part = 100; part <= N; part += N - 100) {
            takes = part;
            in_second(dir);
            engine_phones(gain);
            cue_only = 1;
            run(1500);
            assert(hw.way == 1);
            const double old_cue = cue_level;
            dvs_on(0);
            run(1000);
            assert(hw.way == 2 && mi_change.state == MI_FIRST);
            const double returned_cue = cue_level;
            run(7000);
            const double settled_cue = cue_level;
            cue_only = 0;
            look(); before = 0.0;
            run(240);
            const double speakers = out.top;
            const double cue_with_speakers = cue_level;
            run(6500);
            assert(out.now > .999 && !mi.armed);
            printf("CUE +%d, write %lu: before %.6f, returned %.6f, settled %.6f, first speaker peak %.6f, CUE with speakers %.6f\n",
                   gain, part, old_cue, returned_cue, settled_cue, speakers, cue_with_speakers);
            ok &= old_cue > (gain ? .990 : .495) && old_cue < (gain ? 1.001 : .505);
            ok &= returned_cue >= old_cue * .995 && returned_cue < (gain ? 1.001 : .65);
            ok &= settled_cue > .999 && settled_cue < 1.001;
            ok &= speakers > .310 && speakers < .400 && cue_with_speakers > .999 && cue_with_speakers < 1.001;
            stop();
        }
    }
    takes = N;
    fflush(stdout);
    assert(ok);
}

/* DVS is switched off while nothing plays at all, and the DJ goes on in the headphones: the CUE waited for a sound at a speaker, 10 dB down. */
static void test_cue_after_a_silent_hand_back(const char *dir) {
    int ok = 1;
    for (int gain = 0; gain <= 10; gain += 10) {
        in_second(dir);
        engine_phones(gain);
        cue_only = 1;
        run(1500);
        const double old_cue = cue_level;
        paused = 1;
        run(500);
        dvs_on(0);
        run(5000);
        assert(hw.way == 2 && mi_change.state == MI_FIRST);
        paused = 0;
        look(); before = 0.0;
        run(100);
        const double first_cue = cue_level;
        run(7900);
        const double settled_cue = cue_level;
        cue_only = 0;
        look(); before = 0.0;
        run(240);
        const double speakers = out.top;
        run(6500);
        printf("CUE +%d after silence: before %.6f, first %.6f, settled %.6f, first speaker peak %.6f, speakers %.6f\n", gain, old_cue, first_cue, settled_cue, speakers, out.now);
        ok &= first_cue >= old_cue * .995 && first_cue < 1.001 && settled_cue > .999 && settled_cue < 1.001 && speakers > .310 && speakers < .400 && out.now > .999;
        stop();
    }
    fflush(stdout);
    assert(ok);
}

int main(void) {
    char dir[] = "/tmp/mixer-inputs-XXXXXX";
    assert(mkdtemp(dir));
    alsa_writei_cache = (void *)fake_writei; alsa_readi_cache = (void *)fake_readi; alsa_state_cache = (void *)fake_state; alsa_prepare_cache = (void *)fake_prepare;
    seq_direct_cache = (void *)fake_send;
    mi_seq_fn[0] = (void *)fake_client; mi_seq_fn[1] = (void *)fake_open; mi_seq_fn[3] = (void *)fake_q_malloc; mi_seq_fn[4] = (void *)fake_q_free;
    mi_seq_fn[5] = (void *)fake_q_root; mi_seq_fn[6] = (void *)fake_q_type; mi_seq_fn[7] = (void *)fake_q_index; mi_seq_fn[8] = (void *)fake_q_ask; mi_seq_fn[9] = (void *)fake_q_addr;
    test_pairs();
    test_two_turntables(dir, N);
    test_two_turntables(dir, 100); /* the device takes part of every block */
    test_does_not_follow(dir);
    test_follows_slowly(dir);
    test_sound_starts_late(dir);
    test_does_not_play_engine(dir);
    test_goes_back_by_itself(dir);
    test_engine_sets_up_anew(dir);
    test_right_channel_alone_counts_as_loud();
    test_silence_is_not_zero(dir);
    test_opened_again(dir);
    test_told_again(dir);
    test_engine_and_hook_at_once(dir);
    test_zone(dir);
    test_a_playing_deck_goes_on(dir);
    test_comes_up_slowly(dir);
    test_says_why(dir);
    test_auto_gain(dir);
    test_loud_mix(dir);
    test_phones(dir);
    test_cue_only_hand_back(dir);
    test_cue_after_a_silent_hand_back(dir);
    test_how_it_is_found(dir);
    test_only_written(dir);
    test_the_journal(dir);
    test_three_and_four(dir);
    test_levels_by_the_minute();
    test_written_by_the_settings_poll(dir);
    test_other_units(dir);
    puts("PRIME 4 / PRIME 4+: CH3 and CH4 for DVS, never too loud, no click, always back, other units untouched: PASS");
    return 0;
}
