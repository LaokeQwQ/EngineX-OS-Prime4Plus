/* #333, #506: which input a PRIME 4 DVS deck reads, Engine's scratch buffer, and the mmap single tap, through the hook's
 * own ALSA wrappers (snd_pcm_mmap_begin / snd_pcm_mmap_commit), dvs_refresh_deck_bindings and hook_scratch_fill, with a
 * fake ALSA and a fake scratch control underneath. No Engine or device.
 *
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Itools/ui-mod tools/ui-mod/test_dvs_route.c \
 *       -ldl -lpthread -lm -o test-dvs-route && ./test-dvs-route
 *   Also armhf: arm-linux-gnueabihf-gcc -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard.
 *
 * Proves:
 *  1. Every capture channel reports its own peak, and exactly the pair a deck reads is muted.
 *  2. Deck 4 reads CH4 (capture channels 5/6, #506) at once; a deck that hears no record goes to the pair that carries
 *     one, keeps it while its record is scratched or held, and never takes the unit's own mix or another deck's input.
 *  2b. hook_scratch_fill writes the record's speed into the platter buffer of the held deck, and only then: not in
 *     another jog mode, not for another deck, not before enginex-dvsd knows the record.
 *  2c. With Key Lock on, Engine's time stretcher is told that the record runs, nobody else is told anything, and the sound of that deck alone is
 *     read by dvs_read.h.
 *  2d. The player's second position (SLIP, loop rolls) goes with the record, and is told of a scratch only while a hand is on it (#506).
 *  3. Engine's mmap capture offering the same frames to two snd_pcm_mmap_begin
 *     calls (commit of fewer frames than begin offered) reaches the decoder once:
 *     no repeated timeline and no muted zeros (fails on the r2 hook, which fed
 *     1024 frames with 256 zeros for 768 captured).
 *
 * SPDX-License-Identifier: GPL-3.0-or-later WITH EngineX-exception (see LICENSE-EXCEPTION)
 */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
/* The settings change at any place inside a block, and the worker's turn comes right after the lock was given back. */
static void (*at_step)(int);
#define DVS_RT_STEP(n) do { if (at_step) at_step(n); } while (0)
#include <pthread.h>
static void (*after_unlock)(void);
static int step_unlock(pthread_mutex_t *m) {
    const int rc = pthread_mutex_unlock(m);
    void (*then)(void) = after_unlock;
    if (then) { after_unlock = NULL; then(); }
    return rc;
}
#define pthread_mutex_unlock step_unlock
#include "engine_ui_hook.c"

#include <assert.h>

enum { CH = 8, RING_FRAMES = 1024 };
static int32_t fake_hw[RING_FRAMES * CH];
static struct alsa_channel_area fake_areas[CH];
static unsigned long fake_appl;  /* frames Engine committed so far */
static unsigned long fake_offer; /* frames the next begin offers */
static int fake_pcm;

static int fake_mmap_begin(void *pcm, const void *areas, unsigned long *offset, unsigned long *frames) {
    (void)pcm;
    for (unsigned c = 0; c < CH; c++) {
        fake_areas[c].addr = fake_hw;
        fake_areas[c].first = c * 32u;
        fake_areas[c].step = CH * 32u;
    }
    *(const struct alsa_channel_area **)(uintptr_t)areas = fake_areas;
    *offset = fake_appl % RING_FRAMES;
    unsigned long room = RING_FRAMES - *offset;
    *frames = fake_offer < room ? fake_offer : room;
    return 0;
}

static long fake_mmap_commit(void *pcm, unsigned long offset, unsigned long frames) {
    (void)pcm;
    assert(offset == fake_appl % RING_FRAMES);
    fake_appl += frames;
    return (long)frames;
}

static void write_file(const char *path, const char *text) {
    FILE *f = fopen(path, "w");
    assert(f && fputs(text, f) >= 0 && fclose(f) == 0);
}

/* Channel c of frame i carries (c + 1) * 0x800 + i in its upper 16 bits. */
static int32_t marker(unsigned frame, unsigned channel) {
    return (int32_t)((uint32_t)(((channel + 1u) * 0x0800u + frame) & 0x7fffu) << 16);
}

static void fill_hw(void) {
    for (unsigned i = 0; i < RING_FRAMES; i++)
        for (unsigned c = 0; c < CH; c++) fake_hw[i * CH + c] = marker(i, c);
}

static void drain(void) {
    static int16_t s[4][DVS_RT_MAX_FRAMES * 2u];
    uint32_t nf, r;
    while (dvs_rt_pop_with_streams(&dvs_ring, s, &nf, &r, NULL)) {}
}

static void bind_jc11(const char *dir, int deck4_mode) {
    char product[256];
    snprintf(product, sizeof product, "%s/product-code", dir);
    write_file(product, "JC11\n");
    product_code_path = strdup(product);
    memset(dvs_requested_modes, 0, sizeof dvs_requested_modes);
    dvs_requested_modes[3] = deck4_mode;
    dvs_refresh_deck_bindings("JC11", 4u);
    dvs_pcm_record_capture(&fake_pcm, "hw:0", 48000u, CH, DVS_ALSA_FMT_S32_LE, 32u, 3, 0);
    assert(__atomic_load_n(&dvs_capture_pcm, __ATOMIC_ACQUIRE) == (uintptr_t)&fake_pcm);
}

static void test_channel_peaks_and_mute(const char *dir) {
    bind_jc11(dir, 3);
    assert(dvs_rt_deck_pair(&dvs_ring, 3) == 2u); /* CH4 is on capture channels 5/6 */
    assert(dvs_ring.active_mask == 0x8u);
    assert(dvs_required_capture_channels(DVS_BOARD_STEREO) == 6u);

    drain();
    fill_hw();
    int32_t block[64 * CH];
    for (unsigned i = 0; i < 64; i++)
        for (unsigned c = 0; c < CH; c++) block[i * CH + c] = marker(i, c);
    assert(dvs_rt_capture_tap_and_mute(&dvs_ring, block, 64, DVS_ALSA_FMT_S32_LE, CH, CH * 4u, 48000u) == 1);
    static int16_t s[4][DVS_RT_MAX_FRAMES * 2u];
    uint32_t nf = 0, rate = 0;
    uint16_t pairs[4], chans[DVS_RT_MAX_CHANNELS];
    assert(dvs_rt_pop_with_channels(&dvs_ring, s, &nf, &rate, pairs, chans) == 1 && nf == 64u);
    for (unsigned i = 0; i < 64; i++) {
        for (unsigned c = 0; c < CH; c++) {
            assert(s[c / 2u][i * 2 + (c & 1u)] == (int16_t)(marker(i, c) >> 16)); /* the worker hears every pair */
            if (c == 4u || c == 5u) assert(block[i * CH + c] == 0);
            else assert(block[i * CH + c] == marker(i, c)); /* only the deck's input is muted */
        }
    }
    for (unsigned c = 0; c < CH; c++) assert(chans[c] == (uint16_t)((c + 1u) * 0x0800u + 63u));
    for (unsigned p = 0; p < 4; p++) assert(pairs[p] == chans[p * 2u + 1u]);

    /* Fewer channels than the inputs need: no pair to read, and nothing out of range. */
    memset(dvs_requested_modes, 0, sizeof dvs_requested_modes);
    dvs_requested_modes[3] = 2;
    dvs_refresh_deck_bindings("JC11", 2u);
    assert(dvs_rt_deck_pair(&dvs_ring, 3) == DVS_RT_PAIR_INVALID);
    dvs_refresh_deck_bindings("JC11", 4u);
    assert(dvs_deck_modes[3] == 2 && !dvs_deck_refusal[3][0] && dvs_rt_deck_pair(&dvs_ring, 3) == 2u);

    /* SYSTEM ONE, one line input: Deck 1 on it (AUX, behind the microphones' pair), others refused as before. */
    dvs_requested_modes[0] = 2;
    dvs_refresh_deck_bindings("RMZ2", 3u);
    assert(dvs_ring.active_mask == 1u && dvs_rt_deck_pair(&dvs_ring, 0) == 1u && dvs_deck_refusal[3][0]);

    /* A board that captures its own mix (PRIME 2, PRIME GO): no deck gets it, so nothing is muted, and the page says why. */
    static const char *const mix[] = {"JC16", "JP11", "JP11S"};
    for (unsigned b = 0; b < 3u; b++) {
        dvs_refresh_deck_bindings(mix[b], 1u);
        assert(dvs_ring.active_mask == 0u && dvs_deck_modes[0] == 0 && dvs_deck_refusal[0][0] && dvs_deck_refusal[3][0]);
        int32_t mixed[2] = {0x12340000, 0x56780000};
        assert(dvs_rt_capture_tap_and_mute(&dvs_ring, mixed, 1, DVS_ALSA_FMT_S32_LE, 2, 8, 44100u) == 0);
        assert(mixed[0] == 0x12340000 && mixed[1] == 0x56780000);
    }

    /* PRIME 4 G2 has two turntable inputs, CH3 and CH4: every pair of decks gets one each, and pair 1 (the microphones) nobody. */
    for (uint32_t on = 1u; on < 16u; on++) {
        for (unsigned d = 0; d < 4u; d++) dvs_requested_modes[d] = on >> d & 1u ? 2 : 0;
        dvs_refresh_deck_bindings("JP24", 3u);
        assert(dvs_ring.active_mask == on);
        unsigned readers[2] = {0, 0}, decks = 0;
        for (unsigned d = 0; d < 4u; d++) {
            if (!(on >> d & 1u)) continue;
            const unsigned p = dvs_rt_deck_pair(&dvs_ring, d);
            assert(p != 0u && p != 3u && !dvs_deck_refusal[d][0]);
            decks++;
            if (p < 3u) readers[p - 1u]++;
        }
        assert(readers[0] <= 1u && readers[1] <= 1u && readers[0] + readers[1] == (decks < 2u ? decks : 2u));
        if (on >> 2 & 1u) assert(dvs_rt_deck_pair(&dvs_ring, 2) == 1u); /* Deck 3 on CH3 */
        if (on >> 3 & 1u) assert(dvs_rt_deck_pair(&dvs_ring, 3) == 2u); /* Deck 4 on CH4 */
    }
}

/* A carrier of `hz` on `pair`, `speed` times as fast; everything else silent (or the unit's mix on pair 1). */
static double tone_at;
static void capture_block(unsigned pair, double hz, double speed, int mix) {
    static int32_t block[256 * CH];
    static double mt;
    for (unsigned i = 0; i < 256; i++) {
        double ph = 6.283185307179586 * hz * tone_at;
        for (unsigned c = 0; c < CH; c++) block[i * CH + c] = 0;
        if (mix) block[i * CH] = block[i * CH + 1] = (int32_t)(3e8 * __builtin_sin(6.283185307179586 * 220.0 * (mt += 1.0 / 44100.0)));
        block[i * CH + pair * 2u] = (int32_t)(2.6e8 * __builtin_sin(ph) * (speed != 0.0));
        block[i * CH + pair * 2u + 1u] = (int32_t)(2.6e8 * __builtin_cos(ph) * (speed != 0.0));
        tone_at += speed / 44100.0;
    }
    int placed = 0; /* a deck that is still looking for its input has none to mute */
    for (unsigned d = 0; d < 4; d++) placed |= (dvs_ring.active_mask >> d & 1u) && dvs_rt_deck_pair(&dvs_ring, d) < 4u;
    assert(dvs_rt_capture_tap_and_mute(&dvs_ring, block, 256, DVS_ALSA_FMT_S32_LE, CH, CH * 4u, 44100u) == placed);
}

static struct dvs_inputs inputs;
static uint64_t fake_ms = 1000u;
static void worker_turn(int32_t carrier) {
    static int16_t s[4][DVS_RT_MAX_FRAMES * 2u];
    uint32_t nf, r;
    while (dvs_rt_pop_with_streams(&dvs_ring, s, &nf, &r, NULL)) dvs_inputs_listen(&inputs, s, nf, 44100u, fake_ms);
    for (unsigned d = 0; d < 4; d++) { /* enginex-dvsd's answer about whatever pair the deck reads now */
        unsigned p = dvs_rt_deck_pair(&dvs_ring, d);
        inputs.reply[d] = carrier;
        inputs.reply_pair[d] = p < 4u ? (uint8_t)(p + 1u) : 0u;
    }
    dvs_inputs_publish(&inputs, fake_ms);
    fake_ms += 6u;
}

static void stopped_by_a_hand(unsigned pair) {
    for (int i = 0; i < 200; i++) { capture_block(pair, 1000.0, 1.0, 1); worker_turn(1000); }
    for (int i = 1; i <= 12; i++) { capture_block(pair, 1000.0, 1.0 - i / 13.0, 1); worker_turn(1000); }
    for (int i = 0; i < 60; i++) { capture_block(pair, 1000.0, 0.0, 1); worker_turn(1000); }
}

static void test_deck_finds_its_record(const char *dir) {
    bind_jc11(dir, 0);
    memset(&inputs, 0, sizeof inputs);
    dvs_requested_modes[0] = 2; /* Deck 1, turntable on CH4 */
    dvs_refresh_deck_bindings("JC11", 4u);
    drain();
    assert(dvs_rt_deck_pair(&dvs_ring, 0) != 2u);
    int blocks = 0;
    while (dvs_rt_deck_pair(&dvs_ring, 0) != 2u && blocks < 100) { capture_block(2, 1000.0, 1.0, 1); worker_turn(1000); blocks++; }
    assert(blocks < 25); /* 0.15 s */
    /* Scratching, then a 5 s stop, while another record starts on CH3: the deck keeps its own. */
    for (int i = 0; i < 400; i++) { capture_block(2, 1000.0, i / 10 % 2 ? -3.0 : 3.0, 1); worker_turn(1000); }
    assert(dvs_ring.carrier[0] == 1000);
    /* 4 s of the fastest scratch on a Traktor MK2 record (12.5 kHz), then of the slowest drag: still its record. */
    for (int i = 0; i < 690; i++) { capture_block(2, 2500.0, i / 17 % 2 ? -5.0 : 5.0, 1); worker_turn(2500); assert(i < 20 || dvs_ring.carrier[0] == 2500); }
    for (int i = 0; i < 690; i++) { capture_block(2, 1000.0, i / 100 % 2 ? -0.04 : 0.04, 1); worker_turn(1000); assert(i < 20 || dvs_ring.carrier[0] == 1000); }
    for (int i = 0; i < 860; i++) { capture_block(1, 1000.0, 1.0, 1); worker_turn(1000); assert(dvs_rt_deck_pair(&dvs_ring, 0) == 2u); }
    assert(dvs_ring.carrier[0] == 0); /* nothing heard for 2 s: the jog has the deck again */
    /* It had been dragged slower and slower, so the needle is still in its groove; then it is lifted from the turning record. Whoever loads a song meanwhile goes by that. */
    static const uint8_t want[4] = {2, 0, 0, 0};
    const uint16_t peaks[DVS_RT_MAX_CHANNELS] = {0};
    struct dvs_ipc_hdr h;
    dvs_fill_ipc_hdr(&h, 44100u, 1, want, peaks, peaks, &inputs, fake_ms);
    assert(h.rests == 1u && !h.heard);
    for (int i = 0; i < 200; i++) { capture_block(2, 1000.0, 1.0, 1); worker_turn(1000); }
    dvs_fill_ipc_hdr(&h, 44100u, 1, want, peaks, peaks, &inputs, fake_ms);
    assert(h.heard == 1u && h.rests == 1u);  /* it came from its rest, and it is known where it is */
    for (int i = 0; i < 60; i++) { capture_block(2, 1000.0, 0.0, 1); worker_turn(1000); }
    dvs_fill_ipc_hdr(&h, 44100u, 1, want, peaks, peaks, &inputs, fake_ms);
    assert(!h.heard && !h.rests);
    /* Deck 4 comes on: CH4 is its input, Deck 1 lets go. The record there rests, and that was said of it, not of what Deck 1 hears now. */
    stopped_by_a_hand(2);
    dvs_fill_ipc_hdr(&h, 44100u, 1, want, peaks, peaks, &inputs, fake_ms);
    assert(h.rests == 1u);
    dvs_requested_modes[3] = 2;
    dvs_refresh_deck_bindings("JC11", 4u);
    assert(dvs_rt_deck_pair(&dvs_ring, 3) == 2u && dvs_rt_deck_pair(&dvs_ring, 0) != 2u);
    static const uint8_t both[4] = {2, 0, 0, 2}, one[4] = {0, 0, 0, 2};
    capture_block(2, 1000.0, 0.0, 1); worker_turn(1000);
    dvs_fill_ipc_hdr(&h, 44100u, 1, both, peaks, peaks, &inputs, fake_ms);
    assert(!h.rests);
    /* DVS off and on again on the same input: another needle, another record, nobody knows. Off alone, and with another deck that goes on. */
    for (int alone = 0; alone < 2; alone++) {
        dvs_requested_modes[0] = alone ? 0 : 2; dvs_requested_modes[3] = 2;
        dvs_refresh_deck_bindings("JC11", 4u);
        stopped_by_a_hand(2);
        dvs_fill_ipc_hdr(&h, 44100u, 1, alone ? one : both, peaks, peaks, &inputs, fake_ms);
        assert(dvs_rt_deck_pair(&dvs_ring, 3) == 2u && h.rests == 8u);
        dvs_requested_modes[3] = 0;
        dvs_refresh_deck_bindings("JC11", 4u);
        assert(dvs_ring.active_mask == (alone ? 0u : 1u));
        capture_block(3, 1000.0, 0.0, 1); worker_turn(0);
        dvs_requested_modes[3] = 2;
        dvs_refresh_deck_bindings("JC11", 4u);
        capture_block(2, 1000.0, 0.0, 1); worker_turn(1000);
        dvs_fill_ipc_hdr(&h, 44100u, 1, alone ? one : both, peaks, peaks, &inputs, fake_ms);
        assert(dvs_rt_deck_pair(&dvs_ring, 3) == 2u && !h.rests);
    }
}

/* JogWheelScratchControl as hook_scratch_fill sees it. */
static unsigned char control[0x4400] __attribute__((aligned(16))), owner[0x100] __attribute__((aligned(16))), deck_object[0x100] __attribute__((aligned(16)));
static void stock_fill(void *self, uint32_t frames) {
    double *v = (double *)(void *)((unsigned char *)self + DVS_SC_SPEED);
    for (uint32_t i = 0; i < frames; i++) v[i] = 7.0;
}
static double fill(int mode, uint32_t deck, uint32_t frames, double *first) {
    *(unsigned char **)(void *)(control + DVS_SC_OWNER) = owner;
    *(unsigned char **)(void *)(owner + DVS_SC_DECK) = deck_object;
    *(uint32_t *)(void *)(deck_object + DVS_SC_INDEX) = deck;
    *(float *)(void *)(control + DVS_SC_RATE) = 44100.0f;
    *(int *)(void *)(control + DVS_SC_MODE) = mode;
    *(double *)(void *)(control + DVS_SC_ANGLE) = 100.0;
    *(double *)(void *)(control + DVS_SC_ANGLE_BEFORE) = 100.0;
    hook_scratch_fill(control, frames);
    double sum = 0.0, *v = (double *)(void *)(control + DVS_SC_SPEED);
    for (uint32_t i = 0; i < frames; i++) sum += v[i];
    *first = v[0];
    return sum;
}

static void test_scratch_buffer(const char *dir) {
    double first;
    bind_jc11(dir, 3); /* Deck 4 */
    memset(&inputs, 0, sizeof inputs);
    __atomic_store_n(&dvs_scratch_fill_orig, stock_fill, __ATOMIC_RELEASE);
    for (int i = 0; i < 60; i++) { capture_block(2, 1000.0, 1.0, 0); worker_turn(0); } /* record not recognised yet */
    assert(fill(6, 3, 256, &first) == 7.0 * 256);
    for (int i = 0; i < 60; i++) { capture_block(2, 1000.0, 1.0, 0); worker_turn(1000); fill(0, 3, 256, &first); }
    assert(first == 7.0);                            /* the DJ's jog, not held by the record */
    assert(fill(6, 0, 256, &first) == 7.0 * 256);    /* another deck */
    double one = 200.0 / 44100.0, sum;               /* 33 1/3 rpm */
    for (int i = 0; i < 40; i++) {
        capture_block(2, 1000.0, 1.0, 0); worker_turn(1000);
        sum = fill(6, 3, 256, &first);
        assert(__builtin_fabs(sum - 256 * one) < 1e-3 && __builtin_fabs(first - one) < one * 0.002);
        /* the rpm Engine reads from these: the record's own */
        double rpm = (*(double *)(void *)(control + DVS_SC_ANGLE) - *(double *)(void *)(control + DVS_SC_ANGLE_BEFORE)) / 256 * 44100.0 * 60 / 360;
        assert(__builtin_fabs(rpm - 100.0 / 3.0) < 0.1);
    }
    for (int i = 0; i < 40; i++) { capture_block(2, 1000.0, -0.5, 0); worker_turn(1000); sum = fill(6, 3, 256, &first); }
    assert(__builtin_fabs(first + 0.5 * one) < one * 0.002);
    for (int i = 0; i < 40; i++) { capture_block(2, 1000.0, 1.0, 0); worker_turn(-1000); sum = fill(6, 3, 256, &first); }
    assert(first < -0.99 * one);                     /* exchanged channels: the daemon knows */
    capture_block(2, 1000.0, 0.0, 0); worker_turn(1000);
    capture_block(2, 1000.0, 0.0, 0); worker_turn(1000);
    fill(6, 3, 256, &first); assert(fill(6, 3, 256, &first) == 0.0); /* the record stops, the deck stops */
    assert(dvs_scratch_decks == 0x8u);
    __atomic_store_n(&dvs_scratch_fill_orig, (dvs_scratch_fill_fn)0, __ATOMIC_RELEASE);
}

/* Key Lock on a deck that follows its record (#333): only the time stretcher is told, by its own handlers, and it has to be told right. The player around it is
 * filled with a pattern: not a byte of it may change, for that is what PLAY, CUE, the hot cues and LOAD go by. */
static unsigned char player[0x1000] __attribute__((aligned(16))), player_was[0x1000], owner_deck[0x100] __attribute__((aligned(16))), deck_plays[0x100] __attribute__((aligned(16)));
static char told[64];
static double told_speed;
static void note(char c) { size_t n = strlen(told); if (n + 1 < sizeof told) { told[n] = c; told[n + 1] = 0; } }
static unsigned char *const TS = player + DVS_IN_TS;
static void ts_start(void *ts, const void *event) { (void)event; assert(ts == TS); note('s'); TS[DVS_TS_HELD] = 1; }
static void ts_stop(void *ts, const void *event) { (void)event; assert(ts == TS && TS[DVS_TS_PLAYS] == 1); note('e'); TS[DVS_TS_HELD] = 0; } /* it only begins on a deck that plays */
static void ts_nudge(void *ts, const void *event) {
    assert(ts == TS);
    told_speed = ((const double *)event)[DVS_EV_RATIO] * *(double *)(void *)(TS + DVS_TS_TEMPO) * *(double *)(void *)(TS + DVS_TS_TRIM);
}

/* One block with the record at this speed; the position is moved by the record, to the last bit as without Key Lock. */
static void key_block(double speed, int lock) {
    static double plain[256];
    capture_block(2, 1000.0, speed, 0); worker_turn(1000);
    struct dvs_motion_queue before = dvs_ring.queue[3];
    memcpy(player_was, player, sizeof player);
    TS[DVS_TS_LOCK] = player_was[DVS_IN_TS + DVS_TS_LOCK] = (unsigned char)lock;
    hook_scratch_fill(control, 256);
    memcpy(plain, control + DVS_SC_SPEED, sizeof plain);
    dvs_ring.queue[3] = before; /* the same block once more, without a stretcher */
    void (*stop)(void *, const void *) = dvs_ts_stop;
    dvs_ts_stop = NULL; hook_scratch_fill(control, 256); dvs_ts_stop = stop;
    assert(!memcmp(plain, control + DVS_SC_SPEED, sizeof plain) && *(int *)(void *)(control + DVS_SC_MODE) == DVS_SCRATCH_HELD);
    for (size_t i = 0; i < sizeof player; i++) if (i != DVS_IN_TS + DVS_TS_HELD && i != DVS_IN_TS + DVS_TS_PLAYS) assert(player[i] == player_was[i]);
}

/* The reader of the stretcher's sound: found for the deck that keeps its key, for as long as it does; every other one gives Engine's own answer. */
static struct { _Alignas(16) char is[512], sound[2][256]; } readers[2];
static float slope[2][1024];
static const void *way[2][8];
#define AT(p, off, type) (*(type *)(void *)((char *)(p) + (off)))
static void engine_read(double at, void *reader, int channels, float *out) {
    AT(reader, READER_LAST, double) = at * AT(reader, READER_STRETCH, double);
    for (int c = 0; c < channels; c++) out[c] = -7.0f;
}
static void engine_tempo(double speed, void *reader) {
    const double last = AT(reader, READER_LAST, double), to = last / speed / AT(reader, READER_STRETCH, double);
    AT(reader, READER_STRETCH, double) = AT(reader, READER_STRETCH + 8, double) = 1 / speed;
    AT(reader, READER_LAST, double) = to;
    for (int b = 0; b < 2; b++) {
        double *label = &AT(readers[0].sound[b], SOUND_LABEL, double);
        *label = (double)(int)(*label + to - last) + to - (double)(int)to;
    }
}
static void engine_begin(void *reader) { (void)reader; }
static void test_key_reader(void) {
    static struct sr_tables *t, *less;
    static struct song_tables tables;
    t = aligned_alloc(16, (sr_tables_bytes(64) + 15) & ~(size_t)15);
    sr_tables_make(t, 64);
    less = aligned_alloc(16, (sr_tables_bytes(32) + 15) & ~(size_t)15);
    sr_tables_make(less, 32);
    tables = (struct song_tables){t, t, less};
    song_plays = &tables; song_on = 1; song_step = 0;
    keylock_read = engine_read; keylock_tempo = engine_tempo;
    dvs_reader_class = (uintptr_t)&slope;
    for (int i = 0; i < 1024; i++) { slope[0][i] = (float)i; slope[1][i] = (float)(1024 + i); }
    for (int r = 0; r < 2; r++) {
        AT(&readers[r], 0, uintptr_t) = dvs_reader_class;
        AT(&readers[r], READER_STRETCH, double) = AT(&readers[r], READER_STRETCH + 8, double) = 1;
        for (int b = 0; b < 2; b++) {
            AT(&readers[r], b ? READER_OTHER : READER_NOW, char *) = readers[r].sound[b];
            AT(readers[r].sound[b], SOUND_LABEL, double) = 5000 + 1024 * b;
            AT(readers[r].sound[b], SOUND_COUNT, int) = 1024;
            for (int c = 0; c < 8; c++) AT(readers[r].sound[b], SOUND_DATA + 3 * (int)sizeof(void *) * c, const float *) = slope[b];
        }
    }
    AT(TS, DVS_TS_STRETCHER, const void *) = way[0];
    way[0][4] = way[1]; way[1][1] = &readers[0];

    float out[8] = {0};
    hook_keylock_read(5100.25, &readers[0], 2, out);
    assert(out[0] == -7.0f);                         /* the deck keeps no key yet */
    dvs_key_hold(3, TS, 1.03);
    assert(dvs_read_of(&readers[0]) == &dvs_reads[3] && !dvs_read_of(&readers[1]));
    hook_keylock_read(5100.25, &readers[1], 2, out);
    assert(out[0] == -7.0f);                         /* another deck's */
    hook_keylock_read(5100.25, &readers[0], 8, out);
    for (int c = 0; c < 8; c++) assert(__builtin_fabsf(out[c] - 100.25f) < 0.01f); /* between two samples of the first block */
    hook_keylock_read(6023.5, &readers[0], 2, out);
    assert(__builtin_fabsf(out[1] - 1023.5f) < 0.01f); /* between the two blocks */
    hook_keylock_read(5100.25, &readers[0], 2, out);
    for (int i = 1; i < 8; i++) {                    /* another speed: the next sample is the next one, and not the next whole one */
        const double before = AT(&readers[0], READER_LAST, double) - (double)(int)AT(readers[0].sound[0], SOUND_LABEL, double), speed = 1 + 0.0037 * i;
        hook_keylock_tempo(speed, &readers[0]);
        hook_keylock_read((AT(&readers[0], READER_LAST, double) + 1) * speed, &readers[0], 2, out);
        assert(__builtin_fabsf(out[0] - (100.25f + (float)i)) < 0.02f && before < 1024);
    }
    /* A new song comes onto the reader that is there: what was made good for the last one is forgotten, and the deck keeps its reader. */
    static const void *core[2], *inner[3] = {NULL, NULL, core}, *stretcher[2] = {NULL, inner};
    AT(&readers[0], READER_STRETCHER, const void *) = AT(&readers[1], READER_STRETCHER, const void *) = stretcher;
    keylock_begin = engine_begin; dvs_reads[3].shift = 0.4;
    hook_keylock_begin(&readers[0]);
    assert(dvs_reads[3].shift == 0.0 && dvs_read_of(&readers[0]) == &dvs_reads[3]);
    dvs_reads[3].shift = 0.4; hook_keylock_begin(&readers[1]); assert(dvs_reads[3].shift == 0.4); dvs_reads[3].shift = 0.0; /* another deck's */
    /* Places beyond 13 hours of sound: Engine's own answer, and nothing is read beside a block. */
    hook_keylock_read(3e9, &readers[0], 2, out); assert(out[0] == -7.0f);
    /* The unit has too much to do (#506): the short filter, and the same places. Engine's answer would go on at a whole sample at each new speed. */
    const double here = (AT(readers[0].sound[0], SOUND_LABEL, double) + 300.5) / AT(&readers[0], READER_STRETCH, double);
    hook_keylock_read(here, &readers[0], 2, out);
    const float wanted = out[0];
    assert(wanted > 299.0f && wanted < 302.0f);
    for (song_step = 1; song_step <= SONG_GUARD_LAST; song_step++) {
        song_used = 0;
        hook_keylock_read(here, &readers[0], 2, out);
        assert(__builtin_fabsf(out[0] - wanted) < 0.01f && song_used);
    }
    song_step = SONG_GUARD_LAST;                     /* and another speed is made good there as well */
    for (int i = 1; i < 8; i++) {
        const double speed = 1.02 + 0.0037 * i;
        hook_keylock_tempo(speed, &readers[0]);
        hook_keylock_read((AT(&readers[0], READER_LAST, double) + 1) * speed, &readers[0], 2, out);
        assert(__builtin_fabsf(out[0] - (wanted + (float)i)) < 0.02f);
    }
    song_step = 0;
    /* The official sound is chosen: Engine's answer, and what its steps add up to is not made good all at once when the choice is another one again. */
    dvs_reads[3].shift = 7.5;
    song_on = 0; hook_keylock_read(5000, &readers[0], 2, out); assert(out[0] == -7.0f && dvs_reads[3].shift == 0.0); song_on = 1;

    way[1][1] = &readers[1]; dvs_reads[3].shift = 0.5; /* another song: another reader */
    dvs_key_hold(3, TS, 1.03);
    assert(!dvs_read_of(&readers[0]) && dvs_read_of(&readers[1]) == &dvs_reads[3] && dvs_reads[3].shift == 0.0);
    AT(&readers[1], 0, uintptr_t) = 1;               /* it is no such reader: left alone */
    dvs_key_hold(3, TS, 1.03);
    assert(!dvs_read_of(&readers[1]));
    way[1][1] = NULL; dvs_key_hold(3, TS, 1.03); way[0][4] = NULL; dvs_key_hold(3, TS, 1.03); AT(TS, DVS_TS_STRETCHER, const void *) = NULL; dvs_key_hold(3, TS, 1.03);
    AT(TS, DVS_TS_STRETCHER, const void *) = way[0]; way[0][4] = way[1]; way[1][1] = &readers[0];
    dvs_key_hold(3, TS, 1.03);
    assert(dvs_read_of(&readers[0]));
    dvs_key_rest(8u, player, 1);
    assert(!dvs_read_of(&readers[0]));
    AT(TS, DVS_TS_STRETCHER, const void *) = NULL;
    dvs_reader_class = 0; song_plays = NULL; song_on = 0; keylock_read = NULL; keylock_tempo = NULL; keylock_begin = NULL;
    free(t);
    free(less);
}

/* The player's second position (#506), with the rules that Engine's own code has: it follows the deck, and goes on by itself while a roll, or with SLIP on a scratch,
 * goes on; at the end the deck jumps to it. Here in seconds of a song of 100 BPM; Engine counts in beats. */
static struct { _Alignas(16) unsigned char is[512]; int roll, action, played, jumps; double at, step; } part;
static double deck_at;
#define SL(off) part.is[off]
static double *const SL_BPM = (double *)(void *)&part.is[DVS_SL_BPM], *const SL_NUDGE = (double *)(void *)&part.is[DVS_SL_NUDGE];
static double sl_ratio;
static void sl_step(void) { part.step = SL(DVS_SL_PLAYS) || part.played ? *SL_BPM / 100.0 * sl_ratio * *SL_NUDGE : 0.0; }
static void sl_update(void) {
    const int now = part.roll ? SL(DVS_SL_PLAYS) || (SL(DVS_SL_ON) && part.played) : !SL(DVS_SL_ON) ? 0 : SL(DVS_SL_PLAYS) ? SL(DVS_SL_SCRATCH) : part.played;
    if (part.action && !now) { if (__builtin_fabs(part.at - deck_at) > 1e-12) part.jumps++; deck_at = part.at; }
    part.action = now;
}
static void sl_speed(void *sl, const void *e) { assert(sl == part.is); sl_ratio = ((const double *)e)[DVS_EV_RATIO]; sl_step(); }
static void sl_plays(void *sl, const void *e) {
    assert(sl == part.is);
    if (SL(DVS_SL_PLAYS) == *(const unsigned char *)e) return;
    SL(DVS_SL_PLAYS) = *(const unsigned char *)e; sl_step(); if (SL(DVS_SL_PLAYS)) part.played = 1; sl_update();
}
static void sl_scratch(void *sl, const void *e) { assert(sl == part.is); SL(DVS_SL_SCRATCH) = *(const unsigned char *)e; sl_step(); sl_update(); }
static void sl_switch(void *sl, const void *e) {
    assert(sl == part.is);
    SL(DVS_SL_ON) = ((const unsigned char *)e)[DVS_EV_FLAG];
    if (!SL(DVS_SL_ON)) part.at = deck_at;
    const int played = SL(DVS_SL_PLAYS) && SL(DVS_SL_ON);
    if (part.played == played) return;
    part.played = played; sl_step(); sl_update();
}
static void sl_other(void *sl, const void *e) { (void)sl; (void)e; assert(!"a function of the second position that is not ours to call"); }
/* A block with the record at this speed, and what Engine does with it sample by sample. */
static void slip_block(double speed) {
    capture_block(2, 1000.0, speed, 0); worker_turn(1000);
    hook_scratch_fill(control, 256);
    const double *v = (const double *)(const void *)(control + DVS_SC_SPEED);
    for (int i = 0; i < 256; i++) {
        deck_at += v[i] / 200.0;
        part.at = part.action ? part.at + part.step / 44100.0 : deck_at;
    }
}
static void run_slip(double speed, double seconds) { for (int i = 0; i < seconds * 44100 / 256; i++) slip_block(speed); }

static void test_slip(void) {
    static const void *table[24];
    for (int i = 0; i < 24; i++) table[i] = (const void *)(uintptr_t)sl_other;
    table[SLIP_SPEED] = (const void *)(uintptr_t)sl_speed; table[SLIP_PLAYS] = (const void *)(uintptr_t)sl_plays;
    table[SLIP_SCRATCH] = (const void *)(uintptr_t)sl_scratch; table[SLIP_SWITCH] = (const void *)(uintptr_t)sl_switch;
    memset(&part, 0, sizeof part); memset(dvs_slips, 0, sizeof dvs_slips); dvs_slipping = 0;
    AT(part.is, 0, const void *) = table;
    dvs_slip_class = (uintptr_t)table;
    AT(player, DVS_IN_SLIP, const void *) = part.is;
    const double fader = *(double *)(void *)(TS + DVS_TS_TEMPO);
    *(double *)(void *)(TS + DVS_TS_TEMPO) = 1.06; *SL_BPM = 106.0; *SL_NUDGE = 1.0; sl_ratio = 1.0; /* the fader stands at +6 %: the record counts */
    SL(DVS_SL_SCRATCH) = 1;                             /* the page has taken hold of the platter */
    player[DVS_IN_PLAYS] = 0; TS[DVS_TS_LOCK] = 0;
    *(int *)(void *)(control + DVS_SC_MODE) = DVS_SCRATCH_HELD;
    run_slip(1.03, 3.0);
    assert(dvs_slipping == 8u && SL(DVS_SL_PLAYS) && !SL(DVS_SL_SCRATCH) && !part.action && !part.jumps && !player[DVS_IN_PLAYS]);

    /* A loop roll, SLIP off: the deck goes round half a second, and is afterwards where the record nobody rolled is, to the sample. */
    double apart = deck_at;
    part.roll = 1; sl_update(); assert(part.action);
    for (int i = 0; i < 300; i++) { slip_block(1.03); if (deck_at > apart + 0.5) deck_at -= 0.5; }
    part.roll = 0; sl_update();
    assert(part.jumps == 1 && __builtin_fabs(deck_at - apart - 300 * 256 / 44100.0 * 1.03) < 2e-4);
    /* SLIP off, a scratch: as it always was, the song is where the hand left it. */
    part.jumps = 0; run_slip(0.0, 1.0); assert(!part.action); run_slip(-1.0, 0.5); run_slip(1.03, 2.0);
    assert(!part.jumps);
    /* SLIP on: a hand that stops the record for a second and pulls it back; when it runs again the song is where it would have been. */
    SL(DVS_SL_ON) = 1; sl_update(); assert(!part.action);
    run_slip(1.03, 3.0); assert(!part.action && !part.jumps);
    apart = deck_at;
    slip_block(0.0); slip_block(0.0); assert(part.action && SL(DVS_SL_SCRATCH));
    run_slip(0.0, 1.0); run_slip(-2.0, 0.3); run_slip(1.03, 1.0);
    assert(!part.action && part.jumps == 1 && !SL(DVS_SL_SCRATCH));
    const int blocks = 2 + (int)__builtin_ceil(44100 / 256.0) + (int)__builtin_ceil(0.3 * 44100 / 256) + (int)__builtin_ceil(44100 / 256.0);
    assert(__builtin_fabs(deck_at - apart - blocks * 256 / 44100.0 * 1.03) < 0.012);
    /* The record goes away under the hand, SLIP on: the deck stays where it is, nothing goes on underneath, and SLIP stays on. */
    part.jumps = 0; run_slip(0.0, 0.5); assert(part.action);
    apart = deck_at;
    *(int *)(void *)(control + DVS_SC_MODE) = 0;
    hook_scratch_fill(control, 256);
    assert(!dvs_slipping && !part.action && !part.jumps && deck_at == apart && !SL(DVS_SL_PLAYS) && !part.played && !SL(DVS_SL_SCRATCH) && SL(DVS_SL_ON) == 1 && sl_ratio == 1.0 && part.step == 0.0);
    /* The same while the DJ's own PLAY is on: it plays on, and SLIP goes on being ready. */
    *(int *)(void *)(control + DVS_SC_MODE) = DVS_SCRATCH_HELD; player[DVS_IN_PLAYS] = 1;
    run_slip(1.03, 2.0);
    *(int *)(void *)(control + DVS_SC_MODE) = 0;
    hook_scratch_fill(control, 256);
    assert(!part.action && !part.jumps && SL(DVS_SL_PLAYS) && part.played && SL(DVS_SL_ON) == 1);
    /* Another part where this one is looked for, or none: left alone. */
    *(int *)(void *)(control + DVS_SC_MODE) = DVS_SCRATCH_HELD; player[DVS_IN_PLAYS] = 0;
    AT(part.is, 0, const void *) = NULL; SL(DVS_SL_PLAYS) = 0; run_slip(1.03, 1.0); assert(!dvs_slipping && !SL(DVS_SL_PLAYS));
    AT(player, DVS_IN_SLIP, const void *) = NULL; run_slip(1.03, 0.1); assert(!dvs_slipping);
    dvs_slip_class = 0;
    *(double *)(void *)(TS + DVS_TS_TEMPO) = fader;
}

static void test_key_lock(const char *dir) {
    bind_jc11(dir, 3); /* Deck 4 */
    memset(&inputs, 0, sizeof inputs);
    memset(control, 0, sizeof control);
    memset(dvs_runs, 0, sizeof dvs_runs);
    for (size_t i = 0; i < sizeof player; i++) player[i] = (unsigned char)(i * 37 + 11);
    *(double *)(void *)(TS + DVS_TS_TEMPO) = 1.06; /* the deck's fader stands at +6 % */
    *(double *)(void *)(TS + DVS_TS_TRIM) = 1.0;
    TS[DVS_TS_LOCK] = 0; TS[DVS_TS_HELD] = 1; TS[DVS_TS_PLAYS] = 0; player[DVS_IN_PLAYS] = 0;
    *(unsigned char **)(void *)(control + DVS_SC_OWNER) = owner;
    *(unsigned char **)(void *)(owner + DVS_SC_DECK) = deck_object;
    *(unsigned char **)(void *)(owner + DVS_OW_DECK) = owner_deck;
    *(unsigned char **)(void *)(owner_deck + DVS_DE_PLAYS) = deck_plays;
    *(unsigned char **)(void *)(deck_plays + DVS_DE_PLAYER) = player;
    *(uint32_t *)(void *)(deck_object + DVS_SC_INDEX) = 3u;
    *(float *)(void *)(control + DVS_SC_RATE) = 44100.0f;
    *(int *)(void *)(control + DVS_SC_MODE) = DVS_SCRATCH_HELD;
    __atomic_store_n(&dvs_scratch_fill_orig, stock_fill, __ATOMIC_RELEASE);
    dvs_ts_start = ts_start; dvs_ts_stop = ts_stop; dvs_ts_nudge = ts_nudge;
    AT(TS, DVS_TS_STRETCHER, const void *) = NULL;
    test_key_reader();
    AT(player, DVS_IN_SLIP, const void *) = NULL;
    told[0] = 0; TS[DVS_TS_HELD] = 1; TS[DVS_TS_PLAYS] = 0;

    for (int i = 0; i < 300; i++) key_block(1.03, 0);
    assert(!told[0] && !dvs_keys && !TS[DVS_TS_PLAYS]); /* Key Lock off: nobody is told anything */
    key_block(1.03, 1);
    assert(!strcmp(told, "e") && dvs_keys == 8u && !TS[DVS_TS_HELD]);
    for (int i = 0; i < 400; i++) { key_block(1.03, 1); assert(__builtin_fabs(told_speed - 1.03) < 0.001); }
    *(double *)(void *)(TS + DVS_TS_TEMPO) = 0.94; /* the fader moves: the record counts */
    for (int i = 0; i < 40; i++) { key_block(1.03, 1); assert(__builtin_fabs(told_speed - 1.03) < 0.001); }
    assert(!strcmp(told, "e"));
    player[DVS_IN_PLAYS] = 1; /* PLAY, and off again: the DJ's, and nothing to it */
    for (int i = 0; i < 40; i++) key_block(1.03, 1);
    player[DVS_IN_PLAYS] = 0; TS[DVS_TS_PLAYS] = 0;
    for (int i = 0; i < 40; i++) key_block(1.03, 1);
    assert(!strcmp(told, "e") && TS[DVS_TS_PLAYS] == 1 && player[DVS_IN_PLAYS] == 0);

    told[0] = 0;
    int late = 0;
    while (!told[0]) { key_block(0.0, 1); assert(++late < 4); } /* a hand stops it: at once */
    assert(!strcmp(told, "s") && !dvs_keys && TS[DVS_TS_HELD] && !TS[DVS_TS_PLAYS] && __builtin_fabs(told_speed - 0.94) < 1e-9); /* as if nothing had been */
    told[0] = 0;
    for (int i = 0; i < 300; i++) key_block(1.03, 1);
    assert(!strcmp(told, "e"));

    /* Engine tells it itself that a scratch starts anew (the page touches the platter again): once more from the beginning of the block. */
    TS[DVS_TS_HELD] = 1; told[0] = 0;
    key_block(1.03, 1);
    assert(!strcmp(told, "e") && !TS[DVS_TS_HELD]);
    /* Key Lock goes off while the record runs. */
    told[0] = 0;
    key_block(1.03, 0);
    assert(!strcmp(told, "s") && !dvs_keys);
    for (int i = 0; i < 300; i++) key_block(1.03, 1);
    /* The deck is let go of by Engine itself (the record has gone, the platter is the DJ's): it has told the stretcher; the rest is put back. */
    told[0] = 0;
    *(int *)(void *)(control + DVS_SC_MODE) = 0;
    hook_scratch_fill(control, 256);
    assert(!told[0] && !dvs_keys && !TS[DVS_TS_PLAYS] && __builtin_fabs(told_speed - 0.94) < 1e-9);
    *(int *)(void *)(control + DVS_SC_MODE) = DVS_SCRATCH_HELD; TS[DVS_TS_HELD] = 1;
    for (int i = 0; i < 300; i++) key_block(1.03, 1);
    /* DVS is switched off while the record runs. */
    told[0] = 0;
    __atomic_store_n(&dvs_ring.active_mask, 0u, __ATOMIC_RELEASE);
    hook_scratch_fill(control, 256);
    assert(!strcmp(told, "s") && !dvs_keys && !TS[DVS_TS_PLAYS]);
    told[0] = 0;
    hook_scratch_fill(control, 256);
    assert(!told[0]);
    /* A deck without a player: nothing to tell, and it follows its record. */
    bind_jc11(dir, 3);
    *(unsigned char **)(void *)(deck_plays + DVS_DE_PLAYER) = NULL;
    for (int i = 0; i < 300; i++) { capture_block(2, 1000.0, 1.03, 0); worker_turn(1000); hook_scratch_fill(control, 256); }
    assert(!told[0] && !dvs_keys);
    *(unsigned char **)(void *)(deck_plays + DVS_DE_PLAYER) = player;
    test_slip();
    dvs_ts_start = dvs_ts_stop = dvs_ts_nudge = NULL;
    memset(control, 0, sizeof control);
    __atomic_store_n(&dvs_scratch_fill_orig, (dvs_scratch_fill_fn)0, __ATOMIC_RELEASE);
}

static void test_mmap_single_tap(const char *dir) {
    bind_jc11(dir, 3); /* Deck 4 on channels 5,6 */
    alsa_mmap_begin_cache = (void *)fake_mmap_begin;
    alsa_mmap_commit_cache = (void *)fake_mmap_commit;
    fill_hw();
    drain();
    uint32_t dup_before = __atomic_load_n(&dvs_ring.dup_frames, __ATOMIC_RELAXED);
    fake_appl = 0;

    /* Engine pattern: begin offers 512, commits 256, begins again at 256. */
    const void *areas = NULL;
    unsigned long off = 0, frames = 0;
    fake_offer = 512;
    assert(snd_pcm_mmap_begin(&fake_pcm, &areas, &off, &frames) == 0 && off == 0 && frames == 512);
    assert(snd_pcm_mmap_commit(&fake_pcm, off, 256) == 256);
    assert(snd_pcm_mmap_begin(&fake_pcm, &areas, &off, &frames) == 0 && off == 256 && frames == 512);
    assert(snd_pcm_mmap_commit(&fake_pcm, off, 512) == 512);
    /* A begin that re-offers a window nothing has committed yet taps nothing new. */
    assert(snd_pcm_mmap_begin(&fake_pcm, &areas, &off, &frames) == 0 && off == 768 && frames == 256);
    assert(snd_pcm_mmap_begin(&fake_pcm, &areas, &off, &frames) == 0 && off == 768 && frames == 256);
    assert(snd_pcm_mmap_commit(&fake_pcm, off, 256) == 256);

    static int16_t s[4][DVS_RT_MAX_FRAMES * 2u];
    uint32_t nf = 0, rate = 0;
    unsigned got = 0;
    while (dvs_rt_pop_with_streams(&dvs_ring, s, &nf, &rate, NULL)) {
        for (uint32_t i = 0; i < nf; i++, got++) {
            assert(got < RING_FRAMES);
            /* The decoder sees every captured frame once, in order, never a muted zero. */
            assert(s[2][i * 2] == (int16_t)(marker(got, 4) >> 16));
            assert(s[2][i * 2 + 1] == (int16_t)(marker(got, 5) >> 16));
        }
    }
    assert(got == RING_FRAMES);
    assert(__atomic_load_n(&dvs_ring.dup_frames, __ATOMIC_RELAXED) - dup_before == 256u + 256u);
    for (unsigned i = 0; i < RING_FRAMES; i++) {
        assert(fake_hw[i * CH + 4] == 0 && fake_hw[i * CH + 5] == 0);  /* Deck 4 timecode muted */
        assert(fake_hw[i * CH + 6] == marker(i, 6) && fake_hw[i * CH] == marker(i, 0)); /* the rest untouched */
    }

    /* A new capture epoch (Engine reopened the device) forgets the cursor. */
    fill_hw();
    fake_appl = 0;
    fake_offer = 128;
    assert(snd_pcm_mmap_begin(&fake_pcm, &areas, &off, &frames) == 0 && off == 0);
    __atomic_add_fetch(&dvs_capture_epoch, 1u, __ATOMIC_RELEASE);
    drain();
    uint32_t dup_reset = __atomic_load_n(&dvs_ring.dup_frames, __ATOMIC_RELAXED);
    assert(snd_pcm_mmap_begin(&fake_pcm, &areas, &off, &frames) == 0 && off == 0 && frames == 128);
    assert(dvs_rt_pop_with_streams(&dvs_ring, s, &nf, &rate, NULL) == 1 && nf == 128u);
    assert(__atomic_load_n(&dvs_ring.dup_frames, __ATOMIC_RELAXED) == dup_reset);
}

/* enginex-dvsd stops reading for a while (it builds a table): the worker is never held up, and nothing is torn. */
static void test_a_busy_daemon_holds_nobody_up(void) {
    static int16_t pcm[4][DVS_RT_MAX_FRAMES * 2u];
    struct dvs_ipc_hdr h, got;
    int fd[2], buf = 262144;
    memset(&h, 0, sizeof h);
    h.magic = DVS_IPC_MAGIC;
    h.frames = 256;
    h.pair[3] = 3;
    assert(socketpair(AF_UNIX, SOCK_STREAM, 0, fd) == 0);
    assert(setsockopt(fd[0], SOL_SOCKET, SO_SNDBUF, &buf, sizeof buf) == 0);
    uint64_t t0 = mono_ms_now();
    for (int i = 0; i < 1000; i++) assert(dvs_ipc_send_packet(fd[0], &h, pcm) == 0); /* 5.8 s of audio */
    assert(mono_ms_now() - t0 < 1000u);
    size_t whole = 0, need = 256u * 4u * 4u;
    static char skip[256 * 16];
    while (recv(fd[1], &got, sizeof got, MSG_DONTWAIT) == (ssize_t)sizeof got) {
        assert(got.magic == DVS_IPC_MAGIC && got.pair[3] == 3);
        assert(recv(fd[1], skip, need, MSG_WAITALL) == (ssize_t)need);
        whole++;
    }
    assert(whole > 5 && whole < 1000);
    assert(dvs_ipc_send_packet(fd[0], &h, pcm) == 0);
    close(fd[1]);
    assert(dvs_ipc_send_packet(fd[0], &h, pcm) == -1); /* gone: reconnect */
    close(fd[0]);
}

static void test_cursor_unit(void) {
    struct dvs_rt_mmap_cursor c = {0};
    assert(dvs_rt_mmap_begin_skip(&c, 1, 0, 512) == 0);
    dvs_rt_mmap_commit(&c, 1, 0, 512);
    assert(c.frames == 0);
    assert(dvs_rt_mmap_begin_skip(&c, 1, 512, 300) == 0);
    dvs_rt_mmap_commit(&c, 1, 512, 100);
    assert(dvs_rt_mmap_begin_skip(&c, 1, 612, 400) == 200);
    dvs_rt_mmap_commit(&c, 1, 999, 10); /* commit at an unexpected offset: start over */
    assert(dvs_rt_mmap_begin_skip(&c, 1, 612, 400) == 0);
    assert(dvs_rt_mmap_begin_skip(&c, 2, 612, 400) == 0); /* another device never skips */
}

/* SYSTEM ONE: AUX (channels 3/4) is Deck 1's turntable, MIC 1 and MIC 2 (channels 1/2) are Deck 2's, and Engine plays both itself. A record turns on both all
 * the time, so whatever is not silent is heard by everybody in the room. Channels 5/6 are the platters' words.
 * SC LIVE 4: the same with two words a frame, AUX in the upper halves (pair 1), the microphones in the lower ones (pair 2). */
enum { ONE = 6 };
static int live4;                   /* which of the two */
static unsigned one_mics, one_aux = 1u; /* their pairs, from 0 */
static uint32_t one_words[256 * 2]; /* what SC LIVE 4 captures */
static uint64_t one_clock(void) { return fake_ms; }
static double one_at[2];
static int32_t one_block[256 * ONE];
static void one_play(double aux, double mics, int voice) { /* speeds; voice: somebody speaks into the microphones instead */
    for (unsigned i = 0; i < 256; i++) {
        const double a = 6.283185307179586 * 1000.0 * one_at[1], m = 6.283185307179586 * 1000.0 * one_at[0];
        one_block[i * ONE] = voice ? (int32_t)(1e8 * __builtin_sin(m * 0.21) * __builtin_sin(m * 0.013)) : (int32_t)(4e7 * __builtin_sin(m) * (mics != 0.0));
        one_block[i * ONE + 1] = voice ? one_block[i * ONE] / 3 : (int32_t)(4e7 * __builtin_cos(m) * (mics != 0.0));
        one_block[i * ONE + 2] = (int32_t)(2.6e8 * __builtin_sin(a) * (aux != 0.0));
        one_block[i * ONE + 3] = (int32_t)(2.6e8 * __builtin_cos(a) * (aux != 0.0));
        one_block[i * ONE + 4] = (int32_t)(0xA0000000u | i << 8); one_block[i * ONE + 5] = (int32_t)(0x30000000u | i << 8);
        one_at[0] += (voice ? 1.0 : mics) / 44100.0; one_at[1] += aux / 44100.0;
    }
    if (live4) { /* as its panel chip does it, and back again */
        for (unsigned i = 0; i < 256; i++)
            for (unsigned c = 0; c < 2u; c++) one_words[i * 2u + c] = ((uint32_t)one_block[i * ONE + 2u + c] & 0xffff0000u) | (uint32_t)one_block[i * ONE + c] >> 16;
        (void)dvs_rt_capture_tap_and_mute(&dvs_ring, one_words, 256, DVS_ALSA_FMT_S32_LE, 2u, 8u, 44100u);
        for (unsigned i = 0; i < 256; i++)
            for (unsigned c = 0; c < 2u; c++) {
                one_block[i * ONE + 2u + c] = (int32_t)(one_words[i * 2u + c] & 0xffff0000u);
                one_block[i * ONE + c] = (int32_t)(one_words[i * 2u + c] << 16);
            }
        return;
    }
    (void)dvs_rt_capture_tap_and_mute(&dvs_ring, one_block, 256, DVS_ALSA_FMT_S32_LE, ONE, ONE * 4u, 44100u);
    for (unsigned i = 0; i < 256; i++) assert(one_block[i * ONE + 4] == (int32_t)(0xA0000000u | i << 8) && one_block[i * ONE + 5] == (int32_t)(0x30000000u | i << 8));
}
static uint32_t one_heard(void) { /* bit 0: the microphones reached Engine, bit 1: AUX */
    uint32_t h = 0u;
    for (unsigned i = 0; i < 256 * ONE; i++) if (i % ONE < 4u && one_block[i]) h |= i % ONE < 2u ? 1u : 2u;
    return h;
}
/* The worker's turn, with enginex-dvsd's answer about the pair that Deck 2 reads: it knows the record when one turns there. */
static void one_turn(uint32_t records) {
    static int16_t s[4][DVS_RT_MAX_FRAMES * 2u];
    uint32_t nf, r;
    const int any = dvs_ring.active_mask != 0u;
    while (dvs_rt_pop_with_streams(&dvs_ring, s, &nf, &r, NULL)) {
        if (any) dvs_inputs_listen(&inputs, s, nf, 44100u, fake_ms);
        else dvs_hush_tick(dvs_inputs_tone(&inputs, s, nf, 44100u), fake_ms);
    }
    for (unsigned d = 0; d < 4; d++) {
        const unsigned p = dvs_rt_deck_pair(&dvs_ring, d);
        inputs.reply[d] = p < 4u && (records >> p & 1u) ? 1000 : 0;
        inputs.reply_pair[d] = p < 4u ? (uint8_t)(p + 1u) : 0u;
    }
    dvs_inputs_publish(&inputs, fake_ms);
    if (inputs.reply[1] && dvs_turned_within(&inputs, 1u, fake_ms, DVS_HEARD_MS)) dvs_deck2_settle(inputs.reply_pair[1], fake_ms);
    if (!any && !dvs_ring.hush) dvs_inputs_forget(&inputs);
    fake_ms += 6u;
}
static void one_decks(uint32_t on) {
    for (unsigned d = 0; d < 4u; d++) dvs_requested_modes[d] = on >> d & 1u ? 1 : 0;
    dvs_refresh_deck_bindings(live4 ? "JP21" : "RMZ2", live4 ? 2u : 3u);
}
static void one_run(int blocks, double aux, double mics, int voice, uint32_t allowed) { /* allowed: what may be heard in every one of these blocks */
    for (int i = 0; i < blocks; i++) {
        one_play(aux, mics, voice);
        assert((one_heard() & ~allowed) == 0u);
        one_turn((aux != 0.0 ? 1u << one_aux : 0u) | (mics != 0.0 && !voice ? 1u << one_mics : 0u));
    }
}

static void test_system_one(int sc_live4) {
    live4 = sc_live4;
    one_mics = live4 ? 1u : 0u;
    one_aux = live4 ? 0u : 1u;
    __atomic_store_n(&dvs_ring.packed_aux_mic, live4, __ATOMIC_RELEASE);
    dvs_clock = one_clock;
    one_decks(0u); drain(); dvs_inputs_forget(&inputs);
    assert(!(dvs_ring.hush & ~3u)); /* whatever was before: the platters' words are never silenced */
    for (int i = 0; i < 400; i++) { one_play(0.0, 0.0, 0); one_turn(0u); }
    one_play(1.0, 1.0, 0); assert(one_heard() == 3u); /* DVS off: all of it is the unit's own */
    for (unsigned d = 2u; d < 4u; d++) { one_decks(1u << d); assert(dvs_ring.active_mask == 0u && dvs_deck_refusal[d][0]); }

    /* Two records at once, each deck on its own one, and neither is heard from the first block on. */
    one_decks(3u);
    assert(dvs_ring.active_mask == 3u && dvs_rt_deck_pair(&dvs_ring, 0) == one_aux && dvs_rt_deck_pair(&dvs_ring, 1) == one_mics);
    one_run(400, 1.0, 1.0, 0, 0u);
    assert(dvs_ring.carrier[0] == 1000 && dvs_ring.carrier[1] == 1000);
    one_run(200, 1.0, 0.0, 0, 0u); one_run(200, 0.0, 1.0, 0, 0u); /* one stands, the other turns: nobody changes places */
    assert(dvs_rt_deck_pair(&dvs_ring, 0) == one_aux && dvs_rt_deck_pair(&dvs_ring, 1) == one_mics);

    /* Deck 1 alone: the microphones are microphones, also when both of them hear one steady note like a record's. */
    one_decks(0u); one_run(400, 0.0, 0.0, 0, 3u);
    assert(!dvs_ring.hush);
    one_decks(1u);
    one_run(400, 1.0, 1.0, 0, 1u); one_play(1.0, 1.0, 1); assert(one_heard() == 1u); one_turn(1u << one_aux);
    assert(dvs_rt_deck_pair(&dvs_ring, 0) == one_aux);
    one_run(400, 0.0, 1.0, 0, 1u); assert(dvs_rt_deck_pair(&dvs_ring, 0) == one_aux); /* and its record has stopped */

    /* DVS off while the records turn: they stay unheard; they stop, and a second later somebody can speak. */
    one_decks(3u); one_run(200, 1.0, 1.0, 0, 0u);
    one_decks(0u); one_run(1000, 1.0, 1.0, 0, 0u);
    int silent = 0;
    for (; silent < 400; silent++) { one_play(0.0, 0.0, 1); if (one_heard()) break; one_turn(0u); }
    assert(silent > 150 && silent < 230);
    one_run(100, 0.0, 0.0, 1, 1u); assert(!dvs_ring.hush);

    /* Deck 2 alone looks for its record on both inputs, and both are silent until it is known. Then the other one is the DJ's again, for good. */
    for (int aux = 0; aux < 2; aux++) {
        one_decks(2u);
        assert(dvs_ring.hush == 3u);
        one_run(1000, 0.0, 0.0, 1, 0u);
        const double a = aux ? 1.0 : 0.0, m = aux ? 0.0 : 1.0;
        one_run(170, a, m, 0, 0u);
        const unsigned on = aux ? one_aux : one_mics;
        assert(dvs_rt_deck_pair(&dvs_ring, 1) == on && dvs_deck2_on == on + 1u);
        one_run(200, a, m, 0, 0u); assert(dvs_ring.hush == 0u && dvs_ring.carrier[1] == 1000);
        one_decks(2u); /* some other setting is changed */
        if (aux) { one_run(4000, 0.0, 0.0, 1, 1u); one_play(1.0, 1.0, 0); assert(one_heard() == 1u); one_turn(3u); }
        else { one_run(4000, 0.0, 0.0, 0, 0u); one_play(1.0, 1.0, 0); assert(one_heard() == 2u); one_turn(3u); }
        assert(dvs_rt_deck_pair(&dvs_ring, 1) == on);
        one_decks(0u); one_run(500, 0.0, 0.0, 0, 3u);
    }

    /* Whatever is switched, at any moment, with both records turning: an input that was silent stays so. */
    one_decks(3u); one_run(50, 1.0, 1.0, 0, 0u);
    unsigned seed = 3u;
    for (int k = 0; k < 400; k++) {
        seed = seed * 1103515245u + 12345u;
        const uint32_t on = seed >> 16 & 3u;
        one_decks(on);
        one_run((int)(seed >> 20 & 63u), 1.0, 1.0, 0, 0u);
        if (on == 2u) assert(dvs_ring.active_mask == 2u);
    }
    one_decks(0u); one_run(500, 0.0, 0.0, 0, 3u); assert(!dvs_ring.hush);
    dvs_clock = mono_ms_now;
}

/* Every change of the decks at every place inside a block, long after the last one, when a deck keeps its input silent by itself. */
static uint32_t step_to;
static double step_mics; /* 0: Deck 2 alone has its record on AUX, and the microphones are the DJ's */
static int step_at;
static void step_change(int n) {
    if (n != step_at) return;
    at_step = NULL;
    one_decks(step_to);
}
static void step_worker(void) { /* the settings thread stands still for two seconds, the worker does not */
    fake_ms += 2000u;
    dvs_hush_tick(3u, fake_ms);
    one_play(1.0, step_mics, 0); assert(!one_heard());
}
static void test_no_block_between(void) {
    dvs_clock = one_clock;
    for (int on_aux = 0; on_aux < 2; on_aux++)
        for (uint32_t from = 0u; from < 4u; from++)
            for (uint32_t to = 0u; to < 4u; to++)
                for (int step = 1; step <= 4; step++) {
                    if (on_aux && from != 2u) continue;
                    step_mics = on_aux ? 0.0 : 1.0;
                    if (!on_aux) { one_decks(3u); one_run(400, 1.0, 1.0, 0, 0u); }
                    else { one_decks(0u); one_run(500, 0.0, 0.0, 0, 3u); }
                    one_decks(from); one_run(400, 1.0, step_mics, 0, 0u);
                    if (on_aux) assert(dvs_rt_deck_pair(&dvs_ring, 1) == one_aux && !dvs_ring.hush);
                    step_to = to; step_at = step; at_step = step_change;
                    one_play(1.0, step_mics, 0); assert(!one_heard()); one_turn(3u);
                    at_step = NULL;
                    one_run(20, 1.0, step_mics, 0, 0u);
                    one_decks(on_aux ? 0u : 3u); one_run(400, 1.0, step_mics, 0, 0u);
                    after_unlock = step_worker;
                    one_decks(to); one_run(20, 1.0, step_mics, 0, 0u);
                    after_unlock = NULL;
                }
    one_decks(0u); one_run(500, 0.0, 0.0, 0, 3u); assert(!dvs_ring.hush);
    dvs_clock = mono_ms_now;
}

/* The same against the clock: the sound card's thread takes block after block while the settings change over in others. */
static int race_over;
static void *race_worker(void *arg) {
    (void)arg;
    static int16_t s[4][DVS_RT_MAX_FRAMES * 2u];
    uint32_t nf, r;
    while (!__atomic_load_n(&race_over, __ATOMIC_ACQUIRE)) {
        while (dvs_rt_pop_with_streams(&dvs_ring, s, &nf, &r, NULL)) dvs_hush_tick(3u, mono_ms_now()); /* both records turn */
        usleep(200);
    }
    return NULL;
}
static void *race_settings(void *arg) {
    (void)arg;
    unsigned seed = 11u;
    while (!__atomic_load_n(&race_over, __ATOMIC_ACQUIRE)) {
        seed = seed * 1103515245u + 12345u;
        one_decks(seed >> 16 & 3u);
        if (seed >> 24 & 1u) dvs_deck2_settle(seed >> 20 & 1u ? 1u : 2u, mono_ms_now());
        if (!(seed >> 25 & 15u)) usleep(100);
    }
    return NULL;
}
static void test_system_one_race(void) {
    pthread_t w, set;
    race_over = 0;
    one_decks(3u);
    assert(!pthread_create(&w, NULL, race_worker, NULL) && !pthread_create(&set, NULL, race_settings, NULL));
    int32_t block[32 * ONE];
    const uint64_t end = mono_ms_now() + 3000u;
    unsigned long blocks = 0;
    while (mono_ms_now() < end) {
        for (unsigned i = 0; i < 32 * ONE; i++) block[i] = 0x12345678;
        (void)dvs_rt_capture_tap_and_mute(&dvs_ring, block, 32, DVS_ALSA_FMT_S32_LE, live4 ? 2u : ONE, live4 ? 8u : ONE * 4u, 44100u);
        for (unsigned i = 0; i < 32 * (live4 ? 2u : ONE); i++) assert(block[i] == (live4 || i % ONE < 4u ? 0 : 0x12345678));
        blocks++;
    }
    __atomic_store_n(&race_over, 1, __ATOMIC_RELEASE);
    pthread_join(w, NULL); pthread_join(set, NULL);
    assert(blocks > 1000u);
    memset(dvs_requested_modes, 0, sizeof dvs_requested_modes);
}

/* SC LIVE 4's switch (#333): the worker hears the right inputs, what it learns about the switch is kept in a file, and the next start begins with that. */
static void switch_run(int seconds, int rear, uint16_t mic1, uint16_t mic2, uint16_t aux) {
    __atomic_store_n(&aux_input_select, rear == DVS_REAR_AUX, __ATOMIC_RELEASE);
    const uint16_t chan[DVS_RT_MAX_CHANNELS] = {live4 ? aux : mic1, live4 ? 0 : mic2, live4 ? mic1 : aux, live4 ? mic2 : 0};
    for (int i = 0; i < seconds * 100; i++) dvs_missing_listen(chan, 441u, 44100u);
}
static void switch_forgets(void) { memset(&dvs_miss, 0, sizeof dvs_miss); dvs_miss_loaded = 0; }
static void switch_says(const char *path, const char *want) {
    char line[48] = "";
    assert(alsa_read_trimmed_line(path, line, sizeof line) == (*want != 0) && !strcmp(line, want));
}
static void test_rear_switch(const char *dir) {
    char path[300];
    snprintf(path, sizeof path, "%s/dvs-switch", dir);
    dvs_switch_path = path;
    aux_ready = live4;
    one_decks(3u);
    switch_forgets();
    if (!live4) { /* SYSTEM ONE has no such switch: only a cable can be the reason */
        switch_run(3, DVS_REAR_MIC2, 9000, 9000, 0); assert(dvs_missing_now == DVS_MISSING_NOTHING);
        switch_run(3, DVS_REAR_MIC2, 9000, 0, 9000); assert(dvs_missing_now == DVS_MISSING_MIC2);
        switch_run(3, DVS_REAR_AUX, 0, 9000, 9000); assert(dvs_missing_now == DVS_MISSING_MIC1);
        switch_says(path, "");
        return;
    }
    /* The unit starts with the switch at AUX and its record turning. Engine takes it for MIC 2 until the panel has spoken: that is no proof of anything. */
    aux_input_told = 0; dvs_rear_from = 0;
    switch_run(5, DVS_REAR_MIC2, 9000, 0, 9000); assert(dvs_miss.rear == DVS_REAR_NONE && !dvs_miss.cut && !dvs_miss.through);
    aux_input_told = 1;
    switch_run(5, DVS_REAR_AUX, 9000, 0, 9000); assert(dvs_missing_now == DVS_MISSING_SWITCH && !dvs_miss.cut && !dvs_miss.through);
    switch_says(path, "");
    switch_forgets();
    aux_input_told = 0; dvs_rear_from = mono_ms_now() - DVS_REAR_WAIT_MS; /* a minute without a word: it stands at MIC 2 */
    switch_run(3, DVS_REAR_MIC2, 9000, 9000, 0); assert(dvs_miss.rear == DVS_REAR_MIC2);
    aux_input_told = 1;
    switch_forgets();
    switch_run(3, DVS_REAR_MIC2, 9000, 9000, 0); assert(dvs_missing_now == DVS_MISSING_AUX);
    switch_says(path, "");
    __atomic_store_n(&aux_input_select, -2, __ATOMIC_RELEASE); /* Engine is changing over: the switch stands where it stood */
    dvs_missing_listen((const uint16_t[DVS_RT_MAX_CHANNELS]){0, 0, 9000, 9000}, 441u, 44100u); assert(dvs_miss.rear == DVS_REAR_MIC2);
    switch_run(3, DVS_REAR_AUX, 9000, 0, 9000); assert(dvs_missing_now == DVS_MISSING_ONE);
    switch_says(path, "cut=3 through=0");
    one_decks(1u);
    switch_run(3, DVS_REAR_AUX, 9000, 0, 9000); assert(dvs_missing_now == DVS_MISSING_NOTHING); /* nobody's turntable is on the microphones */
    switch_run(3, DVS_REAR_MIC2, 9000, 9000, 0); assert(dvs_missing_now == DVS_MISSING_AUX_CUT);
    /* The next start knows it, and says so before the switch has moved once. */
    switch_forgets();
    switch_run(3, DVS_REAR_MIC2, 9000, 9000, 0); assert(dvs_missing_now == DVS_MISSING_AUX_CUT);
    /* A unit that lets all four through is known by the first sound, whatever a file says; and what is known is not written again. */
    switch_run(3, DVS_REAR_MIC2, 9000, 9000, 9000); assert(dvs_missing_now == DVS_MISSING_NOTHING);
    switch_run(3, DVS_REAR_AUX, 9000, 9000, 9000);
    switch_says(path, "cut=0 through=3");
    assert(!unlink(path));
    switch_run(3, DVS_REAR_MIC2, 9000, 9000, 0); assert(dvs_missing_now == DVS_MISSING_NOTHING); /* its record stands: nothing is wrong */
    switch_says(path, "");
    /* A file that says nonsense. */
    FILE *f = fopen(path, "w");
    assert(f && fputs("cut=255 through=258\n", f) >= 0 && !fclose(f));
    switch_forgets();
    switch_run(1, DVS_REAR_MIC2, 0, 0, 0);
    assert(dvs_miss.through == 2u && dvs_miss.cut == 1u);
    aux_ready = 0;
}

int main(void) {
    char dir[] = "/tmp/test-dvs-route-XXXXXX";
    assert(mkdtemp(dir));
    char hf[300];
    snprintf(hf, sizeof hf, "%s/hook-disable.conf", dir);
    hf_path = strdup(hf);
    hf_reload();
    test_cursor_unit();
    test_a_busy_daemon_holds_nobody_up();
    test_channel_peaks_and_mute(dir);
    test_deck_finds_its_record(dir);
    test_scratch_buffer(dir);
    test_key_lock(dir);
    test_mmap_single_tap(dir);
    for (int k = 0; k < 2; k++) {
        test_system_one(k);
        test_no_block_between();
        test_system_one_race();
        test_rear_switch(dir);
        one_decks(0u);
        __atomic_store_n(&dvs_ring.hush, 0u, __ATOMIC_RELEASE);
    }
    char cmd[400];
    snprintf(cmd, sizeof cmd, "rm -rf -- '%s'", dir);
    assert(system(cmd) == 0);
    printf("PASS: test_dvs_route (per-channel peaks, JC11 inputs, scratch buffer, mmap single tap)\n");
    return 0;
}
