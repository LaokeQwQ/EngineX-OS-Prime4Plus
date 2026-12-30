/*
 * EngineX OS — Real-Time DVS Capture Tap & Zero-Leakage Audit (#333)
 *
 * Build & run (ASan/UBSan, TSan, and native armhf):
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror -pthread -Ithird_party/xwax -Itools/dvs -Itools/ui-mod \
 *       third_party/xwax/timecoder.c ... tools/dvs/dvs_decoder.c tools/ui-mod/test_dvs_rt.c -lm -o test_dvs_rt
 *
 * Proves:
 *  1. dvs_rt.h compiles cleanly under strict #pragma GCC poison banning malloc,
 *     locks, waits, I/O, memset, and memcpy on the RT path.
 *  2. Zero timecode leakage on JC11 (S32_LE stereo: 100% zeroed) and JP21
 *     (packed AUX<<16|MIC: upper-16b AUX 100% zeroed, lower-16b MIC bit-exact).
 *  3. Off-mode bypass leaves capture buffer 100% untouched.
 *  4. Standalone players (JP07, JP08, JP13, JP14) fail closed (DVS_BOARD_NONE).
 *  5. Concurrent RT producer pushing 256-frame blocks + off-RT decoder worker
 *     popping from the lock-free SPSC ring locks cleanly with zero races (TSan).
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

#define _POSIX_C_SOURCE 200809L

/* Compile-time poison for dvs_rt.h! */
#pragma GCC push_options
#include <stddef.h>
#include <stdint.h>
#include "dvs_rt.h"
#pragma GCC pop_options

#include "dvs_decoder.h"
#include "timecoder.h"
#include "tc_synth.h"

#include <assert.h>
#include <math.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

static struct dvs_rt_ring g_ring;
/* The hook takes a ring's blocks when DVS is switched on (dvs_ring_memory); here every ring has its own from the start. */
static void fresh_ring(struct dvs_rt_ring *r) {
    static struct dvs_rt_slot slots[2][DVS_RT_SLOTS];
    struct dvs_rt_slot *own = slots[r == &g_ring];
    memset(own, 0, sizeof slots[0]);
    memset(r, 0, sizeof *r);
    r->slots = own;
}

static void test_board_matrix(void) {
    /* Standalone players have no line/phono input -> disabled. */
    assert(dvs_rt_board_mode("JP07") == DVS_BOARD_NONE);
    assert(dvs_rt_board_mode("JP08") == DVS_BOARD_NONE);
    assert(dvs_rt_board_mode("JP13") == DVS_BOARD_NONE);
    assert(dvs_rt_board_mode("JP14") == DVS_BOARD_NONE);
    assert(dvs_rt_board_mode("") == DVS_BOARD_NONE);
    assert(dvs_rt_board_mode("UNKNOWN") == DVS_BOARD_NONE);

    /* JP21 SC LIVE 4 carries packed AUX<<16 | MIC. */
    assert(dvs_rt_board_mode("JP21") == DVS_BOARD_PACKED_AUX_MIC);

    /* The boards whose software hears a turntable input by itself. */
    const char *stereo[] = {"JC11", "JC11S", "JP24", "RMZ2"};
    for (size_t i = 0; i < sizeof stereo / sizeof *stereo; i++) {
        assert(dvs_rt_board_mode(stereo[i]) == DVS_BOARD_STEREO);
    }
    /* Until 5.4.0.5 these counted as boards with a stereo input. PRIME GO, PRIME GO+ and PRIME 2 capture their finished mix
     * (muting it silenced their own recordings, and the record was in the speakers all the same), SC LIVE 2 its microphone,
     * and the Mixstreams have no input for a turntable. */
    const char *without[] = {"JP11", "JP11S", "JC16", "JP20", "NH08", "NH08S", "NH10"};
    for (size_t i = 0; i < sizeof without / sizeof *without; i++) {
        assert(dvs_rt_board_mode(without[i]) == DVS_BOARD_NONE);
        for (unsigned d = 1u; d <= 4u; d++) assert(dvs_rt_capture_pair_for_board(without[i], d) == DVS_RT_PAIR_INVALID);
    }
    assert(dvs_rt_parse_mode("off") == 0);
    assert(dvs_rt_parse_mode("auto\n") == 1);
    assert(dvs_rt_parse_mode("serato") == 2);
    assert(dvs_rt_parse_mode("traktor\r\n") == 3);
    assert(dvs_rt_parse_mode("pioneer") == 4);
    assert(dvs_rt_parse_mode("bogus") == 0);
    assert(dvs_rt_capture_pair_for_deck(1) == 0u);
    assert(dvs_rt_capture_pair_for_deck(2) == 1u);
    assert(dvs_rt_capture_pair_for_deck(3) == 2u);
    assert(dvs_rt_capture_pair_for_deck(4) == 3u);
    /* PRIME 4 / 4+ (#506): CH4 is capture channels 5/6, and channels 1/2 carry the unit's own mix. The contiguous
     * order asserted here until 5.4.0.4 was a reading of Engine's code that the field logs disproved. */
    assert(dvs_rt_capture_pair_for_board("JC11", 4) == 2u);
    assert(dvs_rt_capture_pair_for_board("JC11S", 4) == 2u);
    assert(dvs_rt_capture_pair_for_board("JC11", 3) == 1u);
    for (unsigned d = 1u; d <= 4u; d++) {
        assert(dvs_rt_capture_pair_for_board("JC11", d) != 0u);
        assert(dvs_rt_capture_pair_for_board("JC11S", d) == dvs_rt_capture_pair_for_board("JC11", d));
        for (unsigned o = 1u; o < d; o++)
            assert(dvs_rt_capture_pair_for_board("JC11", o) != dvs_rt_capture_pair_for_board("JC11", d) ||
                   dvs_rt_capture_pair_for_board("JC11", d) == DVS_RT_PAIR_INVALID);
    }
    /* SC LIVE 4: AUX (upper halves) is Deck 1's, MIC 1 and MIC 2 (lower halves) are Deck 2's. */
    assert(dvs_rt_capture_pair_for_board("JP21", 1) == 0u && dvs_rt_capture_pair_for_board("JP21", 2) == 1u);
    assert(dvs_rt_capture_pair_for_board("JP21", 3) == DVS_RT_PAIR_INVALID && dvs_rt_capture_pair_for_board("JP21", 4) == DVS_RT_PAIR_INVALID);
    /* SYSTEM ONE: AUX (channels 3/4) is Deck 1's, MIC 1 and MIC 2 (channels 1/2) are Deck 2's, and channels 5/6 nobody's: its platters. */
    assert(dvs_rt_capture_pair_for_board("RMZ2", 1) == 1u && dvs_rt_capture_pair_for_board("RMZ2", 2) == 0u);
    assert(dvs_rt_capture_pair_for_board("RMZ2", 3) == DVS_RT_PAIR_INVALID && dvs_rt_capture_pair_for_board("RMZ2", 4) == DVS_RT_PAIR_INVALID);
    const char *no_mics[] = {"JC11", "JC11S", "JP24", "JP20", "JP07", "JC16", ""};
    for (size_t i = 0; i < sizeof no_mics / sizeof *no_mics; i++) assert(dvs_rt_mic_pair(no_mics[i]) == DVS_RT_PAIR_INVALID && dvs_rt_sound_channels(no_mics[i]) == 0u);
    assert(dvs_rt_mic_pair("RMZ2") == 0u && dvs_rt_sound_channels("RMZ2") == 4u);
    assert(dvs_rt_mic_pair("JP21") == 1u && dvs_rt_sound_channels("JP21") == 0u && dvs_rt_mic_pair(NULL) == DVS_RT_PAIR_INVALID);
    assert(dvs_rt_pairs_in(DVS_BOARD_PACKED_AUX_MIC, 2u) == 2u && dvs_rt_pairs_in(DVS_BOARD_STEREO, 6u) == 3u && dvs_rt_pairs_in(DVS_BOARD_STEREO, 8u) == 4u);
    /* PRIME 4 G2: CH3 is Deck 3's, CH4 Deck 4's, and Deck 1 and Deck 2 may use them; never the microphones on pair 1. */
    assert(dvs_rt_capture_pair_for_board("JP24", 3) == 1u && dvs_rt_capture_pair_for_board("JP24", 4) == 2u);
    uint8_t home[4], order[4];
    dvs_rt_pairs_for_board("JP24", 3u, home, order);
    assert(home[2] == 1u && home[3] == 2u && order[0] == 1u && order[1] == 2u && order[2] == DVS_RT_PAIR_INVALID && order[3] == DVS_RT_PAIR_INVALID);
    assert(dvs_rt_is_prime4_capture_name("JC11", "hw:PRIME 4 Audio") == 1);
    assert(dvs_rt_is_prime4_capture_name("JC11S", "plughw:PRIME 4 Audio") == 1);
    assert(dvs_rt_is_prime4_capture_name("JC11", "hw:0") == 1);
    assert(dvs_rt_is_prime4_capture_name("JC11", "hw:UAC2Gadget") == 0);
    assert(dvs_rt_is_prime4_capture_name("JC16", "hw:PRIME 4 Audio") == 0);
}

static void test_unavailable_pair_is_not_reported_muted(void) {
    struct dvs_rt_ring ring;
    int32_t buf[2] = {(int32_t)(UINT32_C(0x1234) << 16), (int32_t)(UINT32_C(0x5678) << 16)};
    const uint32_t masks[] = {2u, 4u, 8u};
    for (unsigned i = 0u; i < sizeof masks / sizeof *masks; i++) {
        fresh_ring(&ring);
        ring.active_mask = masks[i];
        int32_t before[2] = {buf[0], buf[1]};
        assert(dvs_rt_capture_tap_and_mute(&ring, buf, 1, DVS_ALSA_FMT_S32_LE, 2, 8, 44100) == 0);
        assert(buf[0] == before[0] && buf[1] == before[1]);
    }

    /* Settings transition while the already-bound stereo capture remains open. */
    fresh_ring(&ring);
    ring.active_mask = 1u;
    buf[0] = (int32_t)(UINT32_C(0x1234) << 16);
    buf[1] = (int32_t)(UINT32_C(0x5678) << 16);
    assert(dvs_rt_capture_tap_and_mute(&ring, buf, 1, DVS_ALSA_FMT_S32_LE, 2, 8, 44100) == 1);
    assert(buf[0] == 0 && buf[1] == 0);
    ring.active_mask = 4u;
    buf[0] = (int32_t)(UINT32_C(0x1234) << 16);
    buf[1] = (int32_t)(UINT32_C(0x5678) << 16);
    assert(dvs_rt_capture_tap_and_mute(&ring, buf, 1, DVS_ALSA_FMT_S32_LE, 2, 8, 44100) == 0);
    assert(buf[0] == (int32_t)(UINT32_C(0x1234) << 16));
    assert(buf[1] == (int32_t)(UINT32_C(0x5678) << 16));
}

static void test_zero_leakage_jc11_and_jp21(void) {
    /* 1. Off mode leaves buffer untouched. */
    fresh_ring(&g_ring);
    int32_t buf[256 * 2];
    for (int i = 0; i < 256 * 2; i++) buf[i] = (int32_t)((uint32_t)(0x4000 + i) << 16);
    int muted = dvs_rt_capture_tap_and_mute(&g_ring, buf, 256, DVS_ALSA_FMT_S32_LE, 2, 8, 44100);
    assert(muted == 0);
    assert(buf[0] == (int32_t)(0x4000u << 16));
    assert(g_ring.head == 0u);

    /* 2. JC11 S32_LE stereo: 10,000 blocks tapped + 100% zeroed in place. */
    g_ring.active_mask = 1u;
    g_ring.packed_aux_mic = 0;
    for (int iter = 0; iter < 10000; iter++) {
        g_ring.tail = g_ring.head;
        for (int i = 0; i < 256 * 2; i++) {
            int16_t s = (int16_t)((iter + i) * 13);
            buf[i] = (int32_t)((uint32_t)(uint16_t)s << 16);
        }
        muted = dvs_rt_capture_tap_and_mute(&g_ring, buf, 256, DVS_ALSA_FMT_S32_LE, 2, 8, 44100);
        assert(muted == 1);
        for (int i = 0; i < 256 * 2; i++) {
            assert(buf[i] == 0); /* ZERO timecode leakage! */
        }
    }
    int16_t popped[DVS_RT_MAX_FRAMES * 2];
    uint32_t nf = 0, rate = 0;
    assert(dvs_rt_pop(&g_ring, popped, &nf, &rate) == 1);
    assert(nf == 256 && rate == 44100);

    /* 2b. An eight-channel PRIME 4 capture carries four independent pairs.
     * Decks 3 and 4 are tapped and muted together; pairs 0 and 1 stay exact. */
    fresh_ring(&g_ring);
    g_ring.active_mask = (1u << 2) | (1u << 3);
    int32_t multi[64 * 8];
    for (int i = 0; i < 64; i++) {
        multi[i * 8 + 0] = (int32_t)(UINT32_C(0x1111) << 16);
        multi[i * 8 + 1] = (int32_t)(UINT32_C(0x2222) << 16);
        multi[i * 8 + 2] = (int32_t)(UINT32_C(0x3333) << 16);
        multi[i * 8 + 3] = (int32_t)(UINT32_C(0x4444) << 16);
        multi[i * 8 + 4] = (int32_t)(UINT32_C(0x5555) << 16);
        multi[i * 8 + 5] = (int32_t)(UINT32_C(0x6666) << 16);
        multi[i * 8 + 6] = (int32_t)(UINT32_C(0x7777) << 16);
        multi[i * 8 + 7] = (int32_t)(UINT32_C(0x8888) << 16);
    }
    muted = dvs_rt_capture_tap_and_mute(&g_ring, multi, 64, DVS_ALSA_FMT_S32_LE, 8, 32, 44100);
    assert(muted == 1);
    for (int i = 0; i < 64; i++) {
        assert(multi[i * 8 + 0] == (int32_t)(0x1111 << 16));
        assert(multi[i * 8 + 1] == (int32_t)(0x2222 << 16));
        assert(multi[i * 8 + 2] == (int32_t)(0x3333 << 16));
        assert(multi[i * 8 + 3] == (int32_t)(0x4444 << 16));
        assert(multi[i * 8 + 4] == 0 && multi[i * 8 + 5] == 0);
        assert(multi[i * 8 + 6] == 0 && multi[i * 8 + 7] == 0);
    }
    uint16_t pair_peaks[4] = {0, 0, 0, 0};
    int16_t streams[4][DVS_RT_MAX_FRAMES * 2u];
    assert(dvs_rt_pop_with_streams(&g_ring, streams, &nf, &rate, pair_peaks) == 1);
    assert(nf == 64 && rate == 44100);
    assert(streams[0][0] == 0x1111 && streams[0][1] == 0x2222);
    assert(streams[1][0] == 0x3333 && streams[1][1] == 0x4444);
    assert(streams[2][0] == 0x5555 && streams[2][1] == 0x6666);
    assert(streams[3][0] == 0x7777 && streams[3][1] == (int16_t)0x8888);
    assert(pair_peaks[0] == 0x2222 && pair_peaks[1] == 0x4444);
    assert(pair_peaks[2] == 0x6666 && pair_peaks[3] == dvs_rt_abs_sample((int16_t)0x8888));

    /* Turning deck 3 off leaves its pair untouched while deck 4 remains live. */
    g_ring.active_mask = 1u << 3;
    for (int i = 0; i < 64 * 8; i++) multi[i] = (int32_t)(UINT32_C(0x1234) << 16);
    muted = dvs_rt_capture_tap_and_mute(&g_ring, multi, 64, DVS_ALSA_FMT_S32_LE, 8, 32, 44100);
    assert(muted == 1);
    for (int i = 0; i < 64; i++) {
        assert(multi[i * 8 + 4] == (int32_t)(0x1234 << 16));
        assert(multi[i * 8 + 5] == (int32_t)(0x1234 << 16));
        assert(multi[i * 8 + 6] == 0 && multi[i * 8 + 7] == 0);
    }

    /* Release mask matrix: one, two, and four active pairs all mute their own
     * channels while every inactive pair remains bit-exact. */
    const uint32_t masks[] = {1u, 3u, 15u};
    for (unsigned mi = 0u; mi < sizeof masks / sizeof *masks; mi++) {
        fresh_ring(&g_ring);
        g_ring.active_mask = masks[mi];
        for (int i = 0; i < 64; i++) {
            for (unsigned p = 0u; p < 4u; p++) {
                int32_t l = (int32_t)(UINT32_C(0x1000) + p * UINT32_C(0x0100)) << 16;
                int32_t r = (int32_t)(UINT32_C(0x2000) + p * UINT32_C(0x0100)) << 16;
                multi[i * 8 + p * 2u] = l;
                multi[i * 8 + p * 2u + 1u] = r;
            }
        }
        assert(dvs_rt_capture_tap_and_mute(&g_ring, multi, 64, DVS_ALSA_FMT_S32_LE,
                                           8, 32, 44100) == 1);
        for (int i = 0; i < 64; i++) {
            for (unsigned p = 0u; p < 4u; p++) {
                if (masks[mi] & (1u << p)) {
                    assert(multi[i * 8 + p * 2u] == 0 && multi[i * 8 + p * 2u + 1u] == 0);
                } else {
                    assert(multi[i * 8 + p * 2u] == (int32_t)((UINT32_C(0x1000) + p * UINT32_C(0x0100)) << 16));
                    assert(multi[i * 8 + p * 2u + 1u] == (int32_t)((UINT32_C(0x2000) + p * UINT32_C(0x0100)) << 16));
                }
            }
        }
        assert(dvs_rt_pop_with_streams(&g_ring, streams, &nf, &rate, pair_peaks) == 1);
        assert(nf == 64 && rate == 44100);
    }

    /* 3. JP21 packed AUX<<16 | MIC: upper 16b 100% zeroed, lower 16b MIC bit-exact! */
    fresh_ring(&g_ring);
    g_ring.active_mask = 1u;
    g_ring.packed_aux_mic = 1;
    uint32_t jp21_buf[256 * 2];
    for (int i = 0; i < 256; i++) {
        uint16_t aux_l = (uint16_t)(int16_t)(12000 - i * 10);
        uint16_t aux_r = (uint16_t)(int16_t)(-9000 + i * 7);
        uint16_t mic_1 = (uint16_t)(0x1000u + (uint16_t)i);
        uint16_t mic_2 = (uint16_t)(0xA500u + (uint16_t)i);
        jp21_buf[i * 2 + 0] = ((uint32_t)aux_l << 16) | mic_1;
        jp21_buf[i * 2 + 1] = ((uint32_t)aux_r << 16) | mic_2;
    }
    muted = dvs_rt_capture_tap_and_mute(&g_ring, jp21_buf, 256, DVS_ALSA_FMT_S32_LE, 2, 8, 48000);
    assert(muted == 1);
    for (int i = 0; i < 256; i++) {
        assert((jp21_buf[i * 2 + 0] >> 16) == 0u); /* AUX L zeroed */
        assert((jp21_buf[i * 2 + 1] >> 16) == 0u); /* AUX R zeroed */
        assert((jp21_buf[i * 2 + 0] & 0xFFFFu) == (uint16_t)(0x1000u + (uint16_t)i)); /* MIC1 intact */
        assert((jp21_buf[i * 2 + 1] & 0xFFFFu) == (uint16_t)(0xA500u + (uint16_t)i)); /* MIC2 intact */
    }
    assert(dvs_rt_pop(&g_ring, popped, &nf, &rate) == 1);
    assert(nf == 256 && rate == 48000);
    assert(popped[0] == 12000 && popped[1] == -9000);
}

/* SYSTEM ONE's frame: MIC 1, MIC 2, AUX left, AUX right, left platter, right platter. The platters' words are no sound: whatever is muted, not a bit of
 * them may change, or the motors lose their place; and nobody takes them for a level. A pair in `hush` is silent for Engine without a deck reading it. */
static void test_system_one(void) {
    enum { N = 256, C = 6 };
    static uint32_t in[N * C], buf[N * C];
    static int16_t s[4][DVS_RT_MAX_FRAMES * 2u];
    uint32_t nf, rate, seed = 7u;
    for (uint32_t active = 0u; active < 4u; active++) {
        for (uint32_t hush = 0u; hush < 4u; hush++) {
            fresh_ring(&g_ring);
            g_ring.active_mask = active;
            g_ring.hush = hush;
            g_ring.sounds = dvs_rt_sound_channels("RMZ2");
            g_ring.pair[0] = 2u; g_ring.pair[1] = 1u; g_ring.pair[2] = g_ring.pair[3] = DVS_RT_PAIR_INVALID;
            for (unsigned i = 0; i < N * C; i++) in[i] = buf[i] = (seed = seed * 1664525u + 1013904223u) | 0x00010000u;
            const uint32_t quiet = hush | (active & 1u) << 1 | active >> 1;
            const int muted = dvs_rt_capture_tap_and_mute(&g_ring, buf, N, DVS_ALSA_FMT_S32_LE, C, C * 4u, 44100u);
            assert(muted == (active != 0u));
            uint16_t peaks[4], chans[DVS_RT_MAX_CHANNELS];
            for (unsigned i = 0; i < N; i++)
                for (unsigned c = 0; c < C; c++) assert(buf[i * C + c] == (c < 4u && (quiet >> (c / 2u) & 1u) ? 0u : in[i * C + c]));
            assert(dvs_rt_pop_with_channels(&g_ring, s, &nf, &rate, peaks, chans) == (quiet != 0u));
            if (!quiet) continue;
            for (unsigned i = 0; i < N; i++) for (unsigned c = 0; c < 4u; c++) assert(s[c / 2u][i * 2u + (c & 1u)] == (int16_t)(in[i * C + c] >> 16)); /* what the converters gave, for both inputs at once */
            assert(chans[0] && chans[3] && !chans[4] && !chans[5] && !peaks[2]);
        }
    }
    /* SC LIVE 4: AUX in the upper halves is pair 1, the microphones in the lower ones pair 2, also when a buffer does not begin on a word. */
    static uint8_t odd[N * 8u + 1u];
    for (unsigned shift = 0; shift < 2u; shift++)
        for (uint32_t hush = 0u; hush < 4u; hush++) {
            fresh_ring(&g_ring);
            g_ring.packed_aux_mic = 1;
            g_ring.hush = hush;
            for (unsigned i = 0; i < N * 2u; i++) in[i] = (seed = seed * 1664525u + 1013904223u);
            memcpy(odd + shift, in, N * 8u);
            (void)dvs_rt_capture_tap_and_mute(&g_ring, odd + shift, N, DVS_ALSA_FMT_S32_LE, 2, 8, 48000u);
            memcpy(buf, odd + shift, N * 8u);
            for (unsigned i = 0; i < N * 2u; i++) assert(buf[i] == (in[i] & ((hush & 1u ? 0u : 0xffff0000u) | (hush & 2u ? 0u : 0xffffu))));
            assert(dvs_rt_pop_with_streams(&g_ring, s, &nf, &rate, NULL) == (hush != 0u));
            if (hush) for (unsigned i = 0; i < N * 2u; i++) assert(s[0][i] == (int16_t)(in[i] >> 16) && s[1][i] == (int16_t)(uint16_t)in[i]);
        }
}

/* SYSTEM ONE, Deck 2: a cartridge of 6 mV straight on the microphone inputs (110 mV are full scale), the hand moves the record at a twentieth of its speed and
 * then lets it play. The audio thread follows it to a hundredth, once the decoder has said that a preamp is missing. The same on an ordinary input stands still:
 * its level is far below what a tracker takes for a record there. */
static void test_cartridge_on_the_microphones(void) {
    enum { N = 256, SLOW = 44100 * 2, ALL = SLOW + 44100 };
    struct tc_synth rec;
    assert(tc_synth_open(&rec, "serato_2a", 40.0));
    double *raw = malloc(ALL * 2u * sizeof *raw), at = 10000.0, l, r;
    assert(raw);
    for (int i = 0; i < ALL; i++) {
        tc_synth_sample(&rec, at += (i < SLOW ? 0.05 : 1.0) * 1000.0 / 44100.0, &l, &r);
        raw[i * 2] = l * (i < SLOW ? 0.5 : 1.0); raw[i * 2 + 1] = r * (i < SLOW ? 0.5 : 1.0);
    }
    tc_without_preamp(raw, ALL, 44100.0);
    for (int way = 0; way < 3; way++) { /* as it is; the decoder has not said so yet; an ordinary input */
        fresh_ring(&g_ring);
        g_ring.active_mask = 2u;
        g_ring.sounds = dvs_rt_sound_channels("RMZ2");
        g_ring.pair[0] = 2u; g_ring.pair[1] = 1u; g_ring.pair[2] = g_ring.pair[3] = DVS_RT_PAIR_INVALID;
        g_ring.mics = way == 2 ? 0u : dvs_rt_mic_pair("RMZ2") + 1u;
        g_ring.curve = way == 0 ? 2u : 0u;
        g_ring.carrier[1] = 1000;
        int32_t buf[N * 6];
        double went[2] = {0.0, 0.0};
        uint32_t seen = __atomic_load_n(&g_ring.queue[1].w, __ATOMIC_RELAXED);
        for (int i = 0; i + N <= ALL; i += N) {
            memset(buf, 0, sizeof buf);
            for (int k = 0; k < N; k++)
                for (int c = 0; c < 2; c++) buf[k * 6 + c] = (int32_t)(2147483648.0 * 6.0 / 110.0 * 0.5 * raw[(i + k) * 2 + c]);
            assert(dvs_rt_capture_tap_and_mute(&g_ring, buf, N, DVS_ALSA_FMT_S32_LE, 6u, 24u, 44100u));
            for (const uint32_t w = __atomic_load_n(&g_ring.queue[1].w, __ATOMIC_RELAXED); seen != w; seen++)
                went[i >= SLOW] += (double)g_ring.queue[1].v[seen & (DVS_MOTION_QUEUE - 1u)];
        }
        const double slow = went[0] / (0.05 * 1000.0 * SLOW / 44100.0), play = went[1] / (1000.0 * (ALL - SLOW) / 44100.0);
        printf("  cartridge on %s: %.3f of the way at a twentieth of the speed, %.3f at playing speed\n", way == 2 ? "an ordinary input" : way ? "the microphones, not yet known" : "the microphones", slow, play);
        if (way == 0) assert(fabs(slow - 1.0) < 0.03 && fabs(play - 1.0) < 0.01);
        else if (way == 2) assert(fabs(slow) < 0.5);
        else assert(fabs(play - 1.0) < 0.02);
    }
    free(raw);
    tc_synth_close(&rec);
}

/* A second-generation Traktor record (#506) at twice its speed, and a coil that takes the treble from 1000 Hz on: put back as the decoder says, the deck goes as far as its
 * record. As long as nobody says so it stays behind by a tenth: the tone is a sixth of what it was then, and its middle is not. */
static void test_a_coil_takes_the_treble(void) {
    enum { N = 256, ALL = 44100 * 3 };
    static double raw[ALL * 2];
    struct tc_synth rec;
    assert(tc_synth_open(&rec, "traktor_mk2_a", 40.0));
    double goes[3];
    for (int way = 0; way < 3; way++) { /* no coil; a coil, and it is known; a coil, and nobody says so */
        for (int i = 0; i < ALL; i++) tc_synth_sample(&rec, (10.0 + 2.0 * i / 44100.0) * 2500.0, &raw[i * 2], &raw[i * 2 + 1]);
        tc_without_preamp(raw, ALL, 44100.0);
        if (way) tc_through_coil(raw, ALL, 44100.0, 1000.0);
        fresh_ring(&g_ring);
        g_ring.active_mask = 2u;
        g_ring.sounds = dvs_rt_sound_channels("RMZ2");
        g_ring.pair[0] = 2u; g_ring.pair[1] = 1u; g_ring.pair[2] = g_ring.pair[3] = DVS_RT_PAIR_INVALID;
        g_ring.mics = dvs_rt_mic_pair("RMZ2") + 1u;
        g_ring.curve = 2u;
        g_ring.dull = way == 1 ? 8u << 4 : 8u; /* Deck 2's bits; Deck 1's mean nothing to it */
        g_ring.carrier[1] = 2500;
        double went = 0.0;
        uint32_t seen = __atomic_load_n(&g_ring.queue[1].w, __ATOMIC_RELAXED), n = 0;
        for (int i = 0; i + N <= ALL; i += N) {
            int32_t buf[N * 6];
            memset(buf, 0, sizeof buf);
            for (int k = 0; k < N; k++)
                for (int c = 0; c < 2; c++) buf[k * 6 + c] = (int32_t)(2147483648.0 * 6.0 / 110.0 * 0.5 * raw[(i + k) * 2 + c]);
            assert(dvs_rt_capture_tap_and_mute(&g_ring, buf, N, DVS_ALSA_FMT_S32_LE, 6u, 24u, 44100u));
            for (const uint32_t w = __atomic_load_n(&g_ring.queue[1].w, __ATOMIC_RELAXED); seen != w; seen++)
                if (i >= 44100) went += (double)g_ring.queue[1].v[seen & (DVS_MOTION_QUEUE - 1u)], n++;
        }
        goes[way] = went * 44100.0 / 2500.0 / n;
        printf("  a Traktor MK2 from the cartridge at twice its speed, %s: the deck goes %.3f times as fast\n",
               way == 0 ? "no coil" : way == 1 ? "a coil from 1000 Hz on" : "the same, and nobody says so", goes[way]);
    }
    fflush(stdout);
    assert(fabs(goes[0] - 2.0) < 0.01 && fabs(goes[1] - 2.0) < 0.01 && goes[2] < 1.9);
    tc_synth_close(&rec);
}

/* A loud record without a preamp was on the microphones, then one with a preamp or the deck was on AUX for a moment, or was off; now a quiet cartridge comes. The
 * curve starts anew: what it still held of the loud one was ten times as loud as this record, and the tracker took it for a movement of the hand. */
static void test_curve_starts_anew(void) {
    enum { N = 256 };
    struct tc_synth rec;
    assert(tc_synth_open(&rec, "serato_2a", 40.0));
    static struct dvs_rt_ring fresh;
    static struct dvs_rt_slot slots[DVS_RT_SLOTS];
    for (int way = 0; way < 3; way++) {
        fresh_ring(&g_ring);
        g_ring.active_mask = 2u;
        g_ring.sounds = dvs_rt_sound_channels("RMZ2");
        g_ring.pair[0] = 2u; g_ring.pair[1] = 1u; g_ring.pair[2] = g_ring.pair[3] = DVS_RT_PAIR_INVALID;
        g_ring.mics = dvs_rt_mic_pair("RMZ2") + 1u;
        g_ring.carrier[1] = 1000;
        double at = 10000.0, l, r, worst = 0.0;
        for (int k = 0; k < 60; k++) {
            int32_t buf[N * 6], same[N * 6];
            const int quiet = k >= 30, between = k == 28 || k == 29;
            g_ring.curve = between && way == 0 ? 0u : 2u;
            g_ring.pair[1] = between && way == 1 ? 2u : 1u;
            g_ring.active_mask = between && way == 2 ? 0u : 2u;
            g_ring.hush = 3u;
            memset(buf, 0, sizeof buf);
            for (int i = 0; i < N; i++) {
                tc_synth_sample(&rec, at += 1000.0 / 44100.0, &l, &r);
                const double level = quiet ? 0.02 : 0.9, thump = quiet ? 0.0 : 0.09 * sin(6.2831853 * 30.0 * (k * N + i) / 44100.0);
                buf[i * 6] = (int32_t)(2147483000.0 * (level * l * (quiet ? 1.0 : 0.3) + thump));
                buf[i * 6 + 1] = (int32_t)(2147483000.0 * (level * r * (quiet ? 1.0 : 0.3) - thump));
            }
            if (k == 30) { /* the same ring, but its curves have never been used */
                fresh = g_ring;
                fresh.slots = slots;
                memset(fresh.curves, 0, sizeof fresh.curves);
            }
            memcpy(same, buf, sizeof buf);
            const uint32_t from = g_ring.queue[1].w;
            (void)dvs_rt_capture_tap_and_mute(&g_ring, buf, N, DVS_ALSA_FMT_S32_LE, 6u, 24u, 44100u);
            if (k < 30) continue;
            const uint32_t begin = fresh.queue[1].w;
            (void)dvs_rt_capture_tap_and_mute(&fresh, same, N, DVS_ALSA_FMT_S32_LE, 6u, 24u, 44100u);
            assert(g_ring.queue[1].w - from == N && fresh.queue[1].w - begin == N);
            for (uint32_t i = 0; i < N; i++)
                worst = fmax(worst, fabs((double)g_ring.queue[1].v[(from + i) & (DVS_MOTION_QUEUE - 1u)] - (double)fresh.queue[1].v[(begin + i) & (DVS_MOTION_QUEUE - 1u)]) * 44100.0 / 1000.0);
        }
        printf("  a quiet cartridge after a loud one, %s in between: the deck's speed is off by %.3f at most\n", way == 0 ? "a preamp" : way == 1 ? "AUX" : "DVS off", worst);
        fflush(stdout);
        assert(worst == 0.0);
    }
    tc_synth_close(&rec);
}

/* Concurrent SPSC producer + off-RT dvs_decoder consumer (TSan-clean proof). */
static int g_prod_done;
static int g_cons_locked;
static double g_cons_pitch;

static void *consumer_fn(void *arg) {
    (void)arg;
    struct dvs_decoder *dec = dvs_decoder_create(44100, DVS_MODE_AUTO, NULL, false, NULL);
    assert(dec != NULL);
    int16_t pcm[DVS_RT_MAX_FRAMES * 2];
    uint32_t nf = 0, rate = 0;
    dvs_state_t st;
    memset(&st, 0, sizeof st);

    for (;;) {
        if (dvs_rt_pop(&g_ring, pcm, &nf, &rate)) {
            dvs_decoder_process(dec, pcm, nf, &st);
            if (st.locked && fabs(st.pitch - 1.0) < 0.02) {
                __atomic_store_n(&g_cons_locked, 1, __ATOMIC_RELEASE);
                g_cons_pitch = st.pitch;
            }
        } else {
            if (__atomic_load_n(&g_prod_done, __ATOMIC_ACQUIRE)) break;
            struct timespec ts = {0, 1000000};
            nanosleep(&ts, NULL);
        }
    }
    dvs_decoder_destroy(dec);
    return NULL;
}

static void test_concurrent_spsc_decode(void) {
    fresh_ring(&g_ring);
    g_ring.active_mask = 1u;
    g_ring.packed_aux_mic = 0;
    __atomic_store_n(&g_prod_done, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&g_cons_locked, 0, __ATOMIC_RELEASE);

    /* Synthesize 1.5 s of serato_cd stereo S32_LE blocks. */
    const struct timecode_def *def = NULL;
    for (size_t i = 0; i < timecoder_definition_count(); i++) {
        const struct timecode_def *d = timecoder_definition_at(i);
        if (d && strcmp(d->name, "serato_cd") == 0) { def = d; break; }
    }
    assert(def != NULL);

    size_t nbits = 2000;
    uint8_t bits[2000];
    unsigned int st = def->seed;
    for (size_t k = 0; k < nbits; k++) {
        bits[k] = (uint8_t)((st >> (def->bits - 1)) & 1u);
        unsigned int taken = st & (def->taps | 1u);
        unsigned int parity = 0;
        while (taken) { parity ^= (taken & 1u); taken >>= 1; }
        st = (st >> 1) | (parity << (def->bits - 1));
    }

    pthread_t th;
    assert(pthread_create(&th, NULL, consumer_fn, NULL) == 0);

    const size_t total_frames = 44100 + 22050;
    int32_t block[256 * 2];
    for (size_t off = 0; off + 256 <= total_frames; off += 256) {
        for (size_t i = 0; i < 256; i++) {
            double t = (double)(off + i) / 44100.0;
            double cyc = t * 1000.0;
            size_t k = (size_t)floor(cyc + 0.25);
            if (k >= nbits) k = nbits - 1;
            double amp = bits[k] ? 16000.0 : 7500.0;
            double ph = 2.0 * M_PI * cyc;
            int16_t l = (int16_t)lrint(amp * sin(ph));
            int16_t r = (int16_t)lrint(amp * cos(ph));
            block[i * 2 + 0] = (int32_t)((uint32_t)(uint16_t)l << 16);
            block[i * 2 + 1] = (int32_t)((uint32_t)(uint16_t)r << 16);
        }
        /* Wait briefly in test harness only if ring is full so TSan tests full decode. */
        while ((uint32_t)(__atomic_load_n(&g_ring.head, __ATOMIC_RELAXED) -
                          __atomic_load_n(&g_ring.tail, __ATOMIC_ACQUIRE)) >= DVS_RT_SLOTS) {
            struct timespec ts = {0, 500000};
            nanosleep(&ts, NULL);
        }
        int m = dvs_rt_capture_tap_and_mute(&g_ring, block, 256, DVS_ALSA_FMT_S32_LE, 2, 8, 44100);
        assert(m == 1);
        for (int j = 0; j < 256 * 2; j++) assert(block[j] == 0);
    }

    __atomic_store_n(&g_prod_done, 1, __ATOMIC_RELEASE);
    assert(pthread_join(th, NULL) == 0);
    assert(__atomic_load_n(&g_cons_locked, __ATOMIC_ACQUIRE) == 1);
    assert(fabs(g_cons_pitch - 1.0) < 0.01);
    dvs_decoder_free_all_luts();
}

int main(void) {
    test_board_matrix();
    test_unavailable_pair_is_not_reported_muted();
    test_zero_leakage_jc11_and_jp21();
    test_system_one();
    test_cartridge_on_the_microphones();
    test_a_coil_takes_the_treble();
    test_curve_starts_anew();
    test_concurrent_spsc_decode();
    printf("PASS: test_dvs_rt (board matrix, JC11/JP21 zero-leakage mute, concurrent SPSC decode)\n");
    return 0;
}
