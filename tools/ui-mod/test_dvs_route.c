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
    /* Deck 1 goes to the record that turns on CH3: nobody knows where the needle is there. */
    for (int i = 0; i < 100 && dvs_rt_deck_pair(&dvs_ring, 0) != 1u; i++) { capture_block(1, 1000.0, 1.0, 1); worker_turn(1000); }
    for (int i = 0; i < 20; i++) { capture_block(1, 1000.0, 1.0, 1); worker_turn(1000); }
    dvs_fill_ipc_hdr(&h, 44100u, 1, both, peaks, peaks, &inputs, fake_ms);
    assert(dvs_rt_deck_pair(&dvs_ring, 0) == 1u && (h.heard & 1u) && !(h.rests & 1u));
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
#define carrier_of_deck4() (dvs_ring.carrier[3] != 0)
static void sl_update(void) {
    const int now = part.roll ? SL(DVS_SL_PLAYS) || (SL(DVS_SL_ON) && part.played) : !SL(DVS_SL_ON) ? 0 : SL(DVS_SL_PLAYS) ? SL(DVS_SL_SCRATCH) : part.played;
    if (part.action && !now) { if (__builtin_fabs(part.at - deck_at) > 1e-12) part.jumps++; deck_at = part.at; }
    part.action = SL(DVS_SL_ACTION) = (unsigned char)(now != 0);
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

static const void *slip_table[24];
static void test_slip(void) {
    const void **const table = slip_table;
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

/* A record that a hand holds for longer than two seconds, and lets go (#506). Engine's own "a hand is on the platter" and "it lets go", as its code reads in all three
 * programs: nothing when it is told what it knows; a deck that is nudged or beside its tempo (3 to 5) hears nothing of it; the scratch begins, or ends where the platter stands.
 * And the deck has a platter only while somebody touches it: Engine parts them when the scratch is over, or 300 ms after the last touch, and asks for no speeds then. */
static unsigned touches, lets, joins;
static int other_platter;                               /* SYSTEM ONE's own platter has the deck */
static int on_the_decks_thread;                         /* there the hook may join them, and nowhere else (test_platter_join.py) */
#define JOINED (*(void **)(void *)(owner + DVS_OW_PLATTER))
static uint32_t engine_join(void *self) {
    assert(self == control && on_the_decks_thread);
    if (other_platter) return 0u;
    if (!JOINED) { JOINED = control; joins++; *(float *)(void *)(control + DVS_SC_IDLE) = 0.0f; }
    return 1u;
}
static int player_hears_scratch;                        /* what the parts of the player were told last */
static void engine_mode(int mode) {
    int *const now = (int *)(void *)(control + DVS_SC_MODE);
    if (*now == mode) return;
    *now = mode;
    player_hears_scratch = mode == DVS_SCRATCH_HELD;
    if (dvs_slip_class) sl_scratch(part.is, &(unsigned char){(unsigned char)player_hears_scratch});
    if (mode == DVS_SCRATCH_HELD) TS[DVS_TS_HELD] = 1;
    if (!mode) JOINED = NULL;
}
static void engine_touch(void *self, uint32_t on) {
    const int mode = *(int *)(void *)(control + DVS_SC_MODE);
    assert(self == control && on < 2u);
    if (control[DVS_SC_TOUCHED] == on || (mode >= 3 && mode <= 5)) return;
    control[DVS_SC_TOUCHED] = (unsigned char)on;
    *(float *)(void *)(control + DVS_SC_IDLE) = 0.0f;
    if (on) touches++; else lets++;
    engine_mode(on ? DVS_SCRATCH_HELD : 0);
}
/* What somebody else tells Engine in this block: its fill function hears of it before the hook does. 1 and 0: the page's or the DJ's hand; 2: both, a tap. */
static int page_says = -1;
static void engine_fill(void *self, uint32_t frames) {
    if (page_says >= 0) { engine_touch(self, page_says != 0); if (page_says == 2) engine_touch(self, 0); }
    page_says = -1;
    double *v = (double *)(void *)((unsigned char *)self + DVS_SC_SPEED);
    for (uint32_t i = 0; i < frames; i++) v[i] = 0.25; /* what the jog's own ticks would make of it */
}
static double hold_at;                                  /* how far the record moved the deck, s */
/* Engine's block: a touch has joined them on its own thread; the deck looks for its platter, and that one works; an idle platter is parted from its deck at the end. */
static int engine_worked;
static void engine_deck_block(void *self, void *block, uint32_t frames, double time) {
    float *const idle = (float *)(void *)(control + DVS_SC_IDLE);
    assert(self == owner + DVS_OW_BLOCK && block == player && frames == 256u && time == 0.5);
    if (other_platter) { assert(!JOINED); return; }
    if (!JOINED) { assert(page_says < 0); return; }
    hook_scratch_fill(control, 256);
    engine_worked = 1;
    *idle += 256 / 44.1f;
    if (*idle > 300.0f) {
        if (*(int *)(void *)(control + DVS_SC_MODE) == DVS_SCRATCH_HELD && !control[DVS_SC_TOUCHED]) engine_mode(0);
        if (*(int *)(void *)(control + DVS_SC_MODE) == 0) JOINED = NULL;
    }
}
static int engine_block(void) {
    engine_worked = 0; on_the_decks_thread = 1;
    if (page_says >= 0) (void)engine_join(control);
    hook_deck_block(owner + DVS_OW_BLOCK, player, 256u, 0.5);
    on_the_decks_thread = 0;
    return engine_worked;
}
/* One block. Returns whether the record moved the deck in it. */
static int hold_block(double speed) {
    capture_block(2, 1000.0, speed, 0); dvs_held_wake(256u, 44100u); worker_turn(1000);
    if (!engine_block()) return 0;
    const double *v = (const double *)(const void *)(control + DVS_SC_SPEED);
    const int ours = *(int *)(void *)(control + DVS_SC_MODE) == DVS_SCRATCH_HELD && v[0] != 0.25;
    if (ours) for (int i = 0; i < 256; i++) hold_at += v[i] / 200.0;
    return ours;
}
static int hold_run(double speed, double seconds) { int ours = 0; for (int i = 0; i < seconds * 44100 / 256; i++) ours += hold_block(speed); return ours; }
#define HELD (*(int *)(void *)(control + DVS_SC_MODE) == DVS_SCRATCH_HELD)
/* The page's part: the record has the deck, a hand stops it (or the needle is lifted), and after two seconds the page lets go. */
static void hold_begin(double before) {
    memset(dvs_helds, 0, sizeof dvs_helds); dvs_taken = dvs_waits = dvs_sleeps = dvs_asks = 0; page_says = 0;
    hold_run(1.0, 0.1);
    page_says = 1; hold_run(1.0, before);
    assert(HELD && control[DVS_SC_TOUCHED] == 1);
}
static void hold_let_go(int lift) {
    for (int i = 0; !lift && i < 7; i++) hold_block(1.0 - (i + 1) / 8.0); /* 40 ms */
    hold_run(0.0, 2.15);
    assert(HELD);
    page_says = 0; hold_block(0.0);
    assert(!HELD && !control[DVS_SC_TOUCHED]);
    hold_run(0.0, 1.0);
    assert(!HELD);
}
/* The hand lets go: up to speed in `up` s. Returns ms until the deck moves, and in *off by how much of its way it is wrong 20 ms after the record is up to speed, ms. */
static double hold_start(double up, double *off) {
    double t = 0.0, way = 0.0, moves = -1.0;
    hold_at = 0.0;
    while (t < up + 0.02) {
        const double v = t < up ? (t + 128 / 44100.0) / up : 1.0;
        if (hold_block(v) && moves < 0.0) moves = t * 1000.0;
        way += v * 256 / 44100.0;
        t += 256 / 44100.0;
    }
    *off = (way - hold_at) * 1000.0;
    return moves;
}

static void test_a_held_record(void) {
    double off, ms;
    const dvs_scratch_fill_fn was = dvs_scratch_fill_orig;
    __atomic_store_n(&dvs_scratch_fill_orig, engine_fill, __ATOMIC_RELEASE);
    dvs_touch = engine_touch; dvs_join = engine_join; dvs_deck_block_orig = engine_deck_block; JOINED = NULL;
    dvs_slip_class = 0; player[DVS_IN_PLAYS] = 0; TS[DVS_TS_LOCK] = 0;
    memset(control, 0, sizeof control);
    *(unsigned char **)(void *)(control + DVS_SC_OWNER) = owner; *(float *)(void *)(control + DVS_SC_RATE) = 44100.0f;

    /* The first beat whole: the deck is free while the record rests, and has all of its movement a moment after the hand lets go. */
    for (int n = 0; n < 4; n++) {
        const double up = (double[]){0.03, 0.08, 0.15, 0.3}[n];
        hold_begin(1.0); hold_let_go(0);
        touches = 0;
        ms = hold_start(up, &off);
        assert(ms >= 0.0 && ms < 12.0 + 130.0 * up && __builtin_fabs(off) < 0.6);
        assert(touches == 1 && dvs_taken == 8u && !control[DVS_SC_TOUCHED]); /* Engine was told once; the word for a hand is not ours */
        page_says = 1; hold_block(1.0);                 /* the page comes after */
        assert(HELD && control[DVS_SC_TOUCHED] && !dvs_taken && dvs_helds[3].was);
        assert(hold_run(1.0, 1.0) >= 172);              /* and nothing changes for the record */
    }
    /* Held again for less than two seconds: the page never let go. */
    hold_run(0.0, 1.0); touches = 0; ms = hold_start(0.15, &off); assert(!touches && __builtin_fabs(off) < 0.6);
    /* And for longer, but the page has not let go yet (it is late, or a small movement of the hand has just told it to wait): the same, for a record that rests. */
    for (int n = 0; n < 3; n++) {
        for (int i = 0; i < 7; i++) hold_block(1.0 - (i + 1) / 8.0);
        const double up = (double[]){0.03, 0.15, 0.3}[n];
        hold_run(0.0, 2.3 + 0.7 * n); assert(HELD && !dvs_taken); touches = 0; ms = hold_start(up, &off);
        assert(!touches && ms >= 0.0 && ms < 12.0 + 130.0 * up && __builtin_fabs(off) < 0.6); hold_run(1.0, 0.5);
    }

    /* A minute under the hand; and the page never comes (it is stuck, or gone): after two seconds the deck is let go of, and nothing takes it again before the record has it once more. */
    hold_begin(1.0); hold_let_go(0); hold_run(0.0, 57.0);
    ms = hold_start(0.15, &off); assert(ms >= 0.0 && ms < 32.0 && __builtin_fabs(off) < 0.6);
    lets = 0; hold_run(1.0, 1.5); assert(HELD); hold_run(1.0, 1.0); assert(!HELD && lets == 1 && !dvs_taken);
    hold_run(0.0, 3.0); hold_start(0.15, &off); assert(!HELD);

    /* A needle that is lifted from the turning record, and put down again on a turning one: the page's affair, as ever. */
    hold_begin(1.0); hold_let_go(1); touches = 0;
    assert(!hold_run(1.0, 1.0) && !touches && !HELD);
    /* The same put down on a record that stands, and started: the page has to look where it is first. */
    hold_begin(1.0); hold_let_go(1); touches = 0; hold_start(0.15, &off); assert(!touches && !HELD);
    /* The record rested; the needle is put down on a turning platter: that is no start. */
    hold_begin(1.0); hold_let_go(0); touches = 0; assert(!hold_run(1.0, 1.0) && !touches);

    /* "Track start": the page let go of the deck while the record turned. A hand stops the record in that time, for long, and lets it go: the track still waits. */
    hold_begin(1.0); page_says = 0; hold_run(1.0, 0.5); assert(!HELD);
    touches = 0; hold_run(0.0, 4.0); hold_start(0.15, &off); hold_run(1.0, 0.5); assert(!touches && !HELD);
    /* A resting record that then ran without the deck (the needle came down somewhere else, and the page has it wait): no right any more. */
    hold_begin(1.0); hold_let_go(0); hold_run(1.0, 0.5); hold_run(0.0, 3.0); touches = 0; hold_start(0.15, &off); assert(!touches && !HELD);

    /* The DJ's hands come first. PLAY: the deck plays, and a record that starts then is the page's affair. */
    hold_begin(1.0); hold_let_go(0); player[DVS_IN_PLAYS] = 1; hold_run(0.0, 0.5); touches = 0;
    hold_start(0.15, &off); assert(!touches && !HELD); player[DVS_IN_PLAYS] = 0;
    /* PLAY and off again, a cue: it waits for its record as before, wherever the song is now. */
    hold_begin(1.0); hold_let_go(0); player[DVS_IN_PLAYS] = 1; hold_run(0.0, 0.5); player[DVS_IN_PLAYS] = 0; hold_run(0.0, 0.5);
    ms = hold_start(0.15, &off); assert(ms >= 0.0 && ms < 32.0 && __builtin_fabs(off) < 0.6);
    /* PLAY while the hook has the deck, before the page is there: at once. */
    hold_begin(1.0); hold_let_go(0); hold_start(0.03, &off); assert(HELD && dvs_taken); lets = 0;
    player[DVS_IN_PLAYS] = 1; hold_block(1.0); assert(!HELD && lets == 1 && !dvs_taken && !control[DVS_SC_TOUCHED]); player[DVS_IN_PLAYS] = 0;
    /* A hand on the platter when the record starts: it has the deck, and what the platter does is Engine's own. */
    hold_begin(1.0); hold_let_go(0); page_says = 1; hold_block(0.0); touches = lets = 0;
    assert(!hold_start(0.03, &off) || carrier_of_deck4()); assert(!lets && !dvs_taken && HELD && control[DVS_SC_TOUCHED]);
    /* It comes in the very block in which the record is seen to start: it wins. */
    for (int early = 0; early < 9; early++) {
        hold_begin(1.0); hold_let_go(0); touches = 0;
        for (int i = 0; i < 9; i++) { if (i == early) page_says = 1; hold_block((i + 0.5) / 26.0); if (i == early) assert(!dvs_taken && control[DVS_SC_TOUCHED]); }
        assert(touches <= 2u && HELD && control[DVS_SC_TOUCHED] && !dvs_taken);
        page_says = 0; hold_block(0.4); assert(control[DVS_SC_TOUCHED] == 0);
    }
    /* It comes off before that, in that block or a moment later: the deck goes with the record, whole. (From some 30 ms on the record is heard by the page as well, which
     * then has the deck, hand or not, as ever.) */
    for (int late = 0; late < 5; late++) {
        double way = 0.0, v;
        hold_begin(1.0); hold_let_go(0); page_says = 1; hold_block(0.0); hold_at = 0.0; touches = 0;
        for (int i = 0; i < 34; i++) {
            if (i == late) page_says = 0;
            v = i < 26 ? (i + 0.5) / 26.0 : 1.0;
            const double before = hold_at; const int ours = hold_block(v);
            if (i < late && ours) hold_at = before;     /* under the hand: not looked at here */
            way += v * 256 / 44100.0;
        }
        assert(HELD && dvs_taken && __builtin_fabs(way - hold_at) < 0.0006 && touches == 1);
    }
    /* SYSTEM ONE: its other platter has the deck when the record starts, and is asked for its speeds. It is not the one that the record had, so it is left alone. */
    static unsigned char motor[sizeof control] __attribute__((aligned(16)));
    hold_begin(1.0); hold_let_go(0); memcpy(motor, control, sizeof motor); other_platter = 1; touches = 0;
    dvs_scratch_fill_orig = stock_fill;
    for (int i = 0; i < 34; i++) { capture_block(2, 1000.0, i < 26 ? (i + 0.5) / 26.0 : 1.0, 0); dvs_held_wake(256u, 44100u); worker_turn(1000); hook_scratch_fill(motor, 256); assert(!engine_block()); }
    assert(!touches && !dvs_taken && !HELD && *(int *)(void *)(motor + DVS_SC_MODE) == 0 && dvs_helds[3].control == control);
    dvs_scratch_fill_orig = engine_fill; other_platter = 0;
    /* Engine parts them by itself while the hook has the deck (another song), and no touch follows: a quarter of a second later the page is not told of it any more. */
    hold_begin(1.0); hold_let_go(0); hold_start(0.03, &off); assert(HELD && dvs_taken); *(int *)(void *)(control + DVS_SC_MODE) = 0; JOINED = NULL;
    hold_run(1.0, 0.2); assert(dvs_taken); hold_run(1.0, 0.1); assert(!dvs_taken && !HELD);
    /* A tap within one block: as if it had not been. */
    hold_begin(1.0); hold_let_go(0); page_says = 2; hold_block(0.0); ms = hold_start(0.15, &off); assert(ms >= 0.0 && __builtin_fabs(off) < 0.6);

    /* A twitch of the record: the deck goes with it, and is the DJ's again a quarter of a second later; it goes on waiting. */
    hold_begin(1.0); hold_let_go(0); lets = 0;
    hold_run(0.3, 0.03); assert(HELD && dvs_taken); for (int i = 1; i <= 3; i++) hold_block(0.3 * (1.0 - i / 4.0));
    hold_run(0.0, 0.22); assert(HELD); hold_run(0.0, 0.15); assert(!HELD && lets == 1 && !dvs_taken);
    ms = hold_start(0.15, &off); assert(ms >= 0.0 && ms < 32.0 && __builtin_fabs(off) < 0.6);
    /* The same, but the tone ends in full flight: the needle was lifted, and may come down anywhere. The deck is the page's affair then. */
    hold_begin(1.0); hold_let_go(0); lets = 0;
    hold_run(0.3, 0.1); hold_run(0.0, 0.5); assert(!HELD && lets == 1 && !dvs_taken);
    touches = 0; hold_start(0.15, &off); assert(!touches && !HELD);
    /* The page lets go of the deck around the very moment in which the record starts: two seconds are over just then. The deck goes on with it, whole and unhurried. */
    for (int at = -3; at < 12; at++) {
        hold_begin(1.0);
        for (int i = 0; i < 7; i++) hold_block(1.0 - (i + 1) / 8.0);
        hold_run(0.0, 2.2); assert(HELD);
        double way = 0.0, most = 0.0; hold_at = 0.0; ms = -1.0;
        for (int i = -4; i < 40; i++) {
            if (i == at) page_says = 0;
            const double v = i < 0 ? 0.0 : i < 26 ? (i + 0.5) / 26.0 : 1.0, before = hold_at;
            hold_block(v); way += v * 256 / 44100.0;
            const double fast = (hold_at - before) - v * 256 / 44100.0;
            if (fast > most) most = fast;
            if (ms < 0.0 && hold_at > 0.0001) ms = i * 256 / 44.1;
        }
        if (!(HELD && __builtin_fabs(way - hold_at) < 0.0015 && most < 0.003 && ms < 24.0)) fprintf(stderr, "let go in block %d: held %d, %.2f ms off, hurried by %.2f ms, moves after %.1f ms\n", at, HELD, (way - hold_at) * 1000.0, most * 1000.0, ms);
        assert(HELD && __builtin_fabs(way - hold_at) < 0.0015 && most < 0.003 && ms < 24.0);
        page_says = 1; hold_block(1.0); hold_run(1.0, 0.3);
    }
    /* A hand that trembles while it holds the record: a little forwards, slower than a start, and back again, faster. The deck did not hear of the first and went along with the second,
     * and the song came to lie further behind its record every time. What it did not go along with is made good when it goes along again. */
    for (int way_first = -1; way_first <= 1; way_first += 2) {
        hold_begin(1.0); hold_let_go(0); hold_at = 0.0; double lay = 0.0;
        for (int n = 0; n < 8; n++) {
            for (int i = 0; i < 24; i++) { const double v = way_first * 0.09 * __builtin_sin(3.14159265 * (i + 0.5) / 24); hold_block(v); lay += v * 256 / 44100.0; }
            hold_run(0.0, 0.5); assert(!HELD);
            for (int i = 0; i < 8; i++) { const double v = way_first * -0.27 * __builtin_sin(3.14159265 * (i + 0.5) / 8); hold_block(v); lay += v * 256 / 44100.0; }
            hold_run(0.0, 0.7); assert(!HELD);
        }
        assert(__builtin_fabs(lay) < 0.0005 && __builtin_fabs(hold_at - lay) < 0.002);
        ms = hold_start(0.15, &off); assert(ms >= 0.0 && ms < 32.0 && __builtin_fabs(off) < 2.0);
    }
    /* The platter is gone when the deck's thread is asked to join it (Engine has destroyed it), and a few blocks later there is one again: the capture asks in every block until the deck is
     * taken, so nothing is lost by the one that found nobody. */
    hold_begin(1.0); hold_let_go(0); touches = 0; dvs_helds[3].control = NULL;
    for (int i = 0; i < 34; i++) {
        if (i == 6) { assert(!touches && !HELD && !JOINED); dvs_helds[3].control = control; }
        hold_block(i < 26 ? (i + 0.5) / 26.0 : 1.0);
        if (i == 6) assert(touches == 1u && HELD && dvs_taken == 8u);
    }
    assert(touches == 1u && HELD);
    /* A platter that creeps: never. */
    for (int n = 1; n <= 5; n++) { hold_begin(1.0); hold_let_go(0); touches = 0; for (int i = 0; i < 60; i++) hold_block(0.02 * n * (i < 20 ? i / 20.0 : 1.0)); hold_run(0.0, 0.5); assert(!touches && !HELD); }

    /* No song, another state of the platter (it is nudged), DVS off, the record is not known any more. */
    hold_begin(1.0); hold_let_go(0); *(unsigned char **)(void *)(deck_plays + DVS_DE_PLAYER) = NULL; touches = 0; hold_start(0.15, &off); assert(!touches);
    *(unsigned char **)(void *)(deck_plays + DVS_DE_PLAYER) = player;
    hold_begin(1.0); hold_let_go(0); *(int *)(void *)(control + DVS_SC_MODE) = 2; touches = 0; hold_start(0.03, &off); assert(!touches); *(int *)(void *)(control + DVS_SC_MODE) = 0;
    hold_begin(1.0); hold_let_go(0); hold_start(0.03, &off); assert(HELD && dvs_taken); lets = 0;
    __atomic_store_n(&dvs_ring.active_mask, 0u, __ATOMIC_RELEASE); (void)engine_block(); assert(!HELD && lets == 1 && !dvs_taken); __atomic_store_n(&dvs_ring.active_mask, 8u, __ATOMIC_RELEASE);
    hold_begin(1.0); hold_let_go(0); dvs_helds[3].go = dvs_ring.queue[3].go; touches = 0;
    for (int i = 0; i < 12; i++) { capture_block(2, 1000.0, i / 12.0, 0); worker_turn(0); dvs_held_wake(256u, 44100u); (void)engine_block(); } assert(!touches && !HELD);

    /* SYSTEM ONE: its other platter has the deck, so it keeps it; and while the record rests that one can always have it. */
    hold_begin(1.0); hold_let_go(0); assert(!JOINED); joins = 0; hold_run(0.0, 5.0); assert(!JOINED && !joins);
    other_platter = 1; touches = 0; hold_start(0.15, &off); assert(!touches && !HELD); other_platter = 0;

    dvs_touch = NULL; dvs_join = NULL;
    memset(dvs_helds, 0, sizeof dvs_helds); dvs_taken = 0; page_says = -1;
    __atomic_store_n(&dvs_scratch_fill_orig, was, __ATOMIC_RELEASE);
}

/* SLIP under a hand that holds the record for as long as it likes (discussion 565): the song goes on underneath, and is there when the record runs again. */
static void slip_hold(double speed, double seconds) {
    for (int i = 0; i < seconds * 44100 / 256; i++) {
        const int ours = hold_block(speed); const double *v = (const double *)(const void *)(control + DVS_SC_SPEED);
        for (int k = 0; k < 256; k++) {
            if (ours) deck_at += v[k] / 200.0;
            part.at = part.action ? part.at + part.step / 44100.0 : deck_at;
        }
    }
}
static double slip_song;                                /* where it would be */
static void test_slip_part_again(void) {
    AT(part.is, 0, const void *) = slip_table; dvs_slip_class = (uintptr_t)slip_table; AT(player, DVS_IN_SLIP, const void *) = part.is;
    *(double *)(void *)(TS + DVS_TS_TEMPO) = 1.0; *(double *)(void *)(TS + DVS_TS_TRIM) = 1.0; *SL_BPM = 100.0; *SL_NUDGE = 1.0; part.roll = 0;
}
static void test_slip_under_a_held_record(void) {
    const dvs_scratch_fill_fn was = dvs_scratch_fill_orig;
    __atomic_store_n(&dvs_scratch_fill_orig, engine_fill, __ATOMIC_RELEASE);
    dvs_touch = engine_touch; dvs_join = engine_join; dvs_deck_block_orig = engine_deck_block; JOINED = NULL;
    for (int n = 0; n < 8; n++) {
        memset(dvs_slips, 0, sizeof dvs_slips); memset(dvs_helds, 0, sizeof dvs_helds); dvs_slipping = dvs_waits = dvs_sleeps = 0; player[DVS_IN_PLAYS] = 0;
        engine_touch(control, 0); JOINED = NULL; SL(DVS_SL_ON) = 1; part.jumps = 0; part.action = part.played = 0; SL(DVS_SL_PLAYS) = 0; sl_ratio = 1.0; sl_step(); sl_update();
        page_says = 1; slip_hold(1.03, 3.0);
        assert(!part.action && SL(DVS_SL_PLAYS) && !part.jumps);
        slip_song = deck_at;
        slip_hold(0.4, 0.02); slip_hold(0.0, 2.2); assert(part.action && !part.jumps && !SL(DVS_SL_PLAYS)); /* Engine's word for it: a pause */
        page_says = 0; slip_hold(0.0, 5.0);
        assert(!HELD && part.action && !part.jumps && !JOINED);    /* the deck is the DJ's, and the song goes on */
        slip_song += (0.02 + 7.2) * 1.03;
        if (n < 4) {                                    /* the record goes on: the song is where it would have been */
            slip_hold(0.5, 0.05); assert(HELD && dvs_taken && part.action); page_says = 1; slip_hold(1.03, 1.0);
            slip_song += 1.05 * 1.03;
            assert(!part.action && part.jumps == 1 && __builtin_fabs(deck_at - slip_song) < 0.06 && SL(DVS_SL_ON) == 1);
        } else if (n == 4) {                            /* PLAY instead: the same place, by Engine's own hand, and at its own speed from there */
            player[DVS_IN_PLAYS] = 1; sl_plays(part.is, &(unsigned char){1}); assert(!part.action && part.jumps == 1 && __builtin_fabs(deck_at - slip_song) < 0.06);
            slip_hold(0.0, 0.3); assert(!dvs_slipping && sl_ratio == 1.0 && SL(DVS_SL_PLAYS) && SL(DVS_SL_ON) == 1 && part.jumps == 1); player[DVS_IN_PLAYS] = 0;
        } else if (n == 5) {                            /* SLIP off: the deck stays where it is */
            const double at = deck_at; sl_switch(part.is, (unsigned char[32]){0}); slip_hold(0.0, 0.3); assert(!dvs_slipping && deck_at == at && !SL(DVS_SL_ON) && !SL(DVS_SL_PLAYS));
            slip_hold(0.5, 0.05); page_says = 1; slip_hold(1.03, 1.0); assert(__builtin_fabs(deck_at - at - 0.05 * 0.5 - 1.03) < 0.02);
        } else if (n == 6) {                            /* another song: Engine begins anew, and so does this */
            part.action = part.played = SL(DVS_SL_ACTION) = 0; part.at = deck_at = 0.0; sl_step(); slip_hold(0.0, 0.3); assert(!dvs_slipping && !dvs_slips[3].hand);
            slip_hold(0.5, 0.05); page_says = 1; slip_hold(1.03, 1.0); assert(!part.jumps && __builtin_fabs(deck_at - 0.05 * 0.5 - 1.03) < 0.02);
        } else {                                        /* DVS goes off meanwhile */
            assert(dvs_sleeps == 8u); __atomic_store_n(&dvs_ring.active_mask, 0u, __ATOMIC_RELEASE);
            for (int i = 0; i < 50; i++) { dvs_held_wake(256u, 44100u); (void)engine_block(); }
            assert(!dvs_slipping && !dvs_sleeps && !part.jumps && !HELD && !JOINED); __atomic_store_n(&dvs_ring.active_mask, 8u, __ATOMIC_RELEASE);
        }
    }
    /* A needle that is lifted from the turning record: after two seconds SLIP is over, and only then does the page let go of the deck. The song stays where the record left it.
     * (Kept until the page came, it jumped by as long as the needle had been up: dvs-slip-check.py.) */
    for (int late = 0; late < 3; late++) {
        memset(dvs_slips, 0, sizeof dvs_slips); memset(dvs_helds, 0, sizeof dvs_helds); dvs_slipping = dvs_waits = dvs_sleeps = dvs_taken = 0; player[DVS_IN_PLAYS] = 0;
        engine_touch(control, 0); JOINED = NULL; SL(DVS_SL_ON) = 1; part.jumps = 0; part.action = part.played = 0; SL(DVS_SL_PLAYS) = 0; sl_ratio = 1.0; sl_step(); sl_update();
        page_says = 1; slip_hold(1.03, 3.0);
        const double at = deck_at;
        slip_hold(0.0, 2.1 + 0.4 * late); assert(HELD && !dvs_slipping && !part.jumps);
        page_says = 0; slip_hold(0.0, 1.0);
        assert(!HELD && !dvs_sleeps && !dvs_waits && !part.action && !part.jumps && __builtin_fabs(deck_at - at) < 0.03 && SL(DVS_SL_ON) == 1);
    }
    dvs_touch = NULL; dvs_join = NULL;
    memset(dvs_helds, 0, sizeof dvs_helds); dvs_taken = 0; page_says = -1;
    __atomic_store_n(&dvs_scratch_fill_orig, was, __ATOMIC_RELEASE);
}

/* Engine destroys a platter, and its memory is gone for good: whoever touches it afterwards ends here. */
static unsigned char *doomed;
static size_t doomed_size;
static uint32_t in_the_hand, given_back, ended_at;
static unsigned doomed_joins;
static uint32_t doomed_join(void *self) {
    assert(self == doomed);
    __atomic_store_n(&in_the_hand, 1u, __ATOMIC_SEQ_CST);
    if (doomed_joins++) usleep(30000);                  /* the second time slowly */
    *(volatile uint32_t *)self += 1u;
    __atomic_store_n(&given_back, doomed_joins, __ATOMIC_SEQ_CST);
    return 1u;
}
static void *doomed_end(void *self) {
    ended_at = __atomic_load_n(&given_back, __ATOMIC_SEQ_CST);
    assert(!mprotect(self, doomed_size, PROT_NONE));
    return self;
}
static void quiet_block(void *self, void *block, uint32_t frames, double time) { (void)self; (void)block; (void)frames; (void)time; }
static void *deck_takes_it(void *unused) { __atomic_fetch_or(&dvs_asks, 8u, __ATOMIC_SEQ_CST); hook_deck_block(owner + DVS_OW_BLOCK, player, 256u, 0.5); return unused; }
static void test_a_platter_that_is_destroyed(void) {
    doomed_size = (size_t)sysconf(_SC_PAGESIZE) * 8u;
    doomed = mmap(NULL, doomed_size, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0); assert(doomed != MAP_FAILED);
    memset(dvs_helds, 0, sizeof dvs_helds); dvs_join = doomed_join; dvs_end_orig[0] = dvs_end_orig[1] = doomed_end; dvs_deck_block_orig = quiet_block; dvs_sleeps = dvs_taken = 0; JOINED = NULL;
    assert(dvs_player(owner) == player); player[DVS_IN_PLAYS] = 0;
    dvs_helds[3].control = doomed; dvs_helds[1].control = control; dvs_waits = 8u;     /* its record has started, and the deck joins it */
    (void)deck_takes_it(NULL); assert(doomed_joins == 1u && !dvs_asks);
    /* The end comes while the deck's thread has it in its hand: it waits for that, and only then the memory goes. */
    pthread_t deck; __atomic_store_n(&in_the_hand, 0u, __ATOMIC_SEQ_CST);
    assert(!pthread_create(&deck, NULL, deck_takes_it, NULL));
    while (!__atomic_load_n(&in_the_hand, __ATOMIC_SEQ_CST)) sched_yield();
    assert(hook_platter_free(doomed) == doomed); assert(ended_at == 2u);
    pthread_join(deck, NULL);
    /* And afterwards nobody goes there any more, however often it is asked for. Another deck's platter is left alone. */
    for (int i = 0; i < 20; i++) (void)deck_takes_it(NULL);
    assert(doomed_joins == 2u && !dvs_helds[3].control && dvs_helds[1].control == control);
    /* What was asked for and is not wanted any more, because the page has the deck again or the DJ plays: nothing. */
    dvs_helds[3].control = control; player[DVS_IN_PLAYS] = 1; (void)deck_takes_it(NULL); assert(doomed_joins == 2u && !dvs_asks); player[DVS_IN_PLAYS] = 0;
    dvs_helds[3].control = control; dvs_waits = 0u; (void)deck_takes_it(NULL); assert(doomed_joins == 2u && !dvs_asks);
    assert(hook_platter_end(doomed) == doomed);         /* one that nobody kept */
    munmap(doomed, doomed_size); memset(dvs_helds, 0, sizeof dvs_helds); dvs_join = NULL; dvs_deck_block_orig = NULL;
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

    /* What the log says of it (#506): one line, the next a minute later, and nothing when there was nothing. A jump of the record's tone that is over in a hundredth of a
     * second is a click, and the key is back before anybody hears another one; a hand is a hand. */
    char line[600];
    assert(dvs_key_tell(1000000, line, sizeof line) && strstr(line, " deck 4 let go of it for a hand 0, for a click 1, without its record 0; kept it over a click 0, over a scratch of Engine's 0"));
    told[0] = 0; /* the stop above was over after 17 ms */
    for (int i = 0; i < 2; i++) key_block(1.9, 1);
    late = 0;
    while (strcmp(told, "se")) { key_block(1.03, 1); assert(++late < 12); }
    assert(!dvs_key_tell(1059999, line, sizeof line) && dvs_key_tell(1060000, line, sizeof line) && strstr(line, " for a hand 0, for a click 1,") && !strstr(line, "deck 3"));
    for (int i = 0; i < 300; i++) key_block(1.03, 1);
    assert(!dvs_key_tell(1200000, line, sizeof line));
    told[0] = 0;
    for (int i = 0; i < 60; i++) key_block(0.0, 1);
    assert(!strcmp(told, "s"));
    for (int i = 0; i < 300; i++) key_block(1.03, 1);
    assert(!strcmp(told, "se") && dvs_key_tell(1210000, line, sizeof line) && strstr(line, " deck 4 let go of it for a hand 1, for a click 0, without its record 0;"));

    /* Engine tells it itself that a scratch starts anew (the page touches the platter again): once more from the beginning of the block. */
    TS[DVS_TS_HELD] = 1; told[0] = 0;
    key_block(1.03, 1);
    assert(!strcmp(told, "e") && !TS[DVS_TS_HELD]);
    assert(dvs_key_tell(1300000, line, sizeof line) && strstr(line, "over a scratch of Engine's 1"));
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
    test_a_held_record();
    test_slip_part_again();
    test_slip_under_a_held_record();
    dvs_slip_class = 0;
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

/* What enginex-dvsd says about a record's cable goes to the audio thread only for the deck that still reads that input (dvs_curve.h). */
static void test_what_the_daemon_says_of_a_cable(void) {
    struct dvs_inputs in;
    memset(&in, 0, sizeof in);
    const uint32_t was[2] = {dvs_ring.pair[0], dvs_ring.pair[1]};
    dvs_ring.pair[0] = 1u; dvs_ring.pair[1] = 2u;
    in.reply_pair[0] = 1u; in.reply_pair[1] = 2u;
    in.reply_curve = 3u; in.reply_dull = 0x84u;
    dvs_inputs_publish(&in, 1u);
    assert(dvs_ring.curve == 3u && dvs_ring.dull == 0x84u);
    in.reply_pair[1] = 1u; /* an answer about the input it was on before */
    dvs_inputs_publish(&in, 1u);
    assert(dvs_ring.curve == 1u && dvs_ring.dull == 4u);
    in.reply_pair[1] = 2u;
    in.reply_curve = 2u; /* Deck 1 has a preamp now: a coil says nothing there */
    dvs_inputs_publish(&in, 1u);
    assert(dvs_ring.curve == 2u && dvs_ring.dull == 0x80u);
    dvs_inputs_forget_daemon(&in);
    dvs_inputs_publish(&in, 1u);
    assert(dvs_ring.curve == 0u && dvs_ring.dull == 0u);
    dvs_ring.pair[0] = was[0]; dvs_ring.pair[1] = was[1];
}

int main(void) {
    char dir[] = "/tmp/test-dvs-route-XXXXXX";
    assert(mkdtemp(dir));
    char hf[300];
    snprintf(hf, sizeof hf, "%s/hook-disable.conf", dir);
    hf_path = strdup(hf);
    hf_reload();
    test_cursor_unit();
    test_what_the_daemon_says_of_a_cable();
    test_a_busy_daemon_holds_nobody_up();
    test_channel_peaks_and_mute(dir);
    test_deck_finds_its_record(dir);
    test_scratch_buffer(dir);
    test_key_lock(dir);
    test_a_platter_that_is_destroyed();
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
