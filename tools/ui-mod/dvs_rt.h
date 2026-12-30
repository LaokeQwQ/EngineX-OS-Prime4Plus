/*
 * EngineX OS — Real-Time DVS Capture Tap & Zero-Leakage Mute (#333)
 *
 * Audio-thread safe header (zero allocation, zero locks, zero waits, zero I/O,
 * zero libc calls including memset/memcpy). Verified under #pragma GCC poison
 * in test_rt_budget.c and test_dvs_rt.c, and under linker wrapping in
 * test_rt_callback.c.
 *
 * Per-model stock ALSA capture layout:
 *  - Standalone players (JP07, JP08, JP13, JP14): no audio input -> DVS_BOARD_NONE.
 *  - JP21 (SC LIVE 4): hw:0 capture is 2ch S32_LE @ 44.1 kHz carrying packed
 *    upper-16b AUX L/R and lower-16b MIC1/MIC2. The upper halves are pair 1 and the lower ones pair 2; each is muted
 *    without a bit of the other changing. The chip behind its front panel takes four converter channels from two wires and
 *    puts them together so for every sample, whatever the switch MIC 2 / AUX on the back says: that is a message to Engine
 *    (note 42), which then plays one of the two. AUX is Deck 1's turntable, MIC 1 (left) and MIC 2 (right) are Deck 2's.
 *  - PRIME 4 / PRIME 4+ (JC11 / JC11S): the internal "PRIME 4 Audio" PCM is
 *    eight-channel S32_LE. Which stereo pair a deck reads is decided off the audio
 *    thread (dvs_pairs_choose) and published in ring->pair.
 *  - PRIME 4 G2 / SYSTEM ONE (JP24 / RMZ2): six channels, the unit's own inputs one by one (device tree:
 *    inmusic,capture-channels = 6), the two microphones on pair 1. Every active pair is extracted and muted in place,
 *    so timecode never reaches Engine's mixer or any output.
 *  - SYSTEM ONE has four sound inputs: MIC 1, MIC 2 and AUX left and right, the converters' own words. Channels 5 and 6 are no
 *    sound but the positions of its two motor platters (the control chip writes a count and a time stamp there for every sample;
 *    Engine's motorizedTimecodeInputChannels): whoever changed them would stop the platters. AUX is Deck 1's turntable, MIC 1
 *    (left) and MIC 2 (right) together are Deck 2's.
 *  - The others have no turntable input the software could hear apart: DVS_BOARD_NONE. PRIME GO, PRIME GO+ and PRIME 2 mix
 *    AUX and the microphones in after Engine, and what they capture is the finished mix, for the recorder
 *    (Config.audio.canRecordInput, without hasInputProcessing). A record on AUX is in the speakers before Engine sees it,
 *    and muting that stream silences the unit's own recordings. SC LIVE 2 captures its one microphone.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

#ifndef ENGINEX_DVS_RT_H
#define ENGINEX_DVS_RT_H

#include <stddef.h>
#include <stdint.h>

#include "dvs_curve.h"
#include "dvs_motion.h"

enum {
    DVS_BOARD_NONE = 0,
    DVS_BOARD_STEREO = 1,
    DVS_BOARD_PACKED_AUX_MIC = 2
};

enum {
    DVS_RT_SLOTS = 32u,
    DVS_RT_MAX_FRAMES = 512u,
    DVS_RT_PAIR_INVALID = 0xffu,
    DVS_RT_MAX_CHANNELS = 8u
};

/* Mirror of ALSA snd_pcm_format_t values used in phono_output.h. */
enum {
    DVS_ALSA_FMT_S16_LE = 2,
    DVS_ALSA_FMT_S24_LE = 6,
    DVS_ALSA_FMT_S32_LE = 10,
    DVS_ALSA_FMT_FLOAT_LE = 14,
    DVS_ALSA_FMT_S24_3LE = 32
};

#ifndef DVS_RT_STEP
#define DVS_RT_STEP(n) ((void)0) /* a test changes the settings here, in the middle of a block (test_dvs_route.c) */
#endif

struct dvs_rt_slot {
    uint32_t at;           /* captured frames before this block, lost ones included: shows a gap */
    uint32_t frames;
    uint32_t rate;
    int16_t pcm[4][DVS_RT_MAX_FRAMES * 2u]; /* by physical stereo pair */
    uint16_t pair_peak[4]; /* max absolute sample per physical stereo pair in this block */
    uint16_t chan_peak[DVS_RT_MAX_CHANNELS]; /* max absolute sample per physical capture channel */
};

struct dvs_rt_ring {
    struct dvs_rt_slot *slots; /* DVS_RT_SLOTS, the owner sets it before active_mask names a deck */
    uint32_t head;         /* producer advances (release) */
    uint32_t tail;         /* consumer advances (release) */
    uint32_t dropped;      /* overrun count (relaxed) */
    uint32_t captured;     /* producer: frames tapped so far */
    uint32_t popped_at;    /* consumer: `at` of the block popped last */
    uint32_t active_mask;  /* bit i = deck i+1 active (0..3); published by poller */
    uint32_t sample_rate;  /* most recent capture sample rate */
    int packed_aux_mic;    /* 1 on JP21 (upper 16b AUX | lower 16b MIC), else 0 */
    uint32_t hush;         /* bit p = pair p+1 is silent for Engine although no deck reads it (now). Published off-RT. */
    uint32_t sounds;       /* only the first so many channels carry sound; 0 = all */
    uint32_t mics;         /* this pair, counted from 1, is two microphone inputs: a record there is quiet, and may come without a preamp. 0 = none */
    uint32_t curve;        /* bit i = deck i+1's record comes without one (dvs_curve.h). Published off-RT. */
    uint32_t dull;         /* four bits for each deck: how much treble the coil of its cartridge loses there, 0 to 15 (dvs_curve_dull). Off-RT. */
    uint32_t pair[4];      /* deck i+1 reads this physical pair, counted from 1; 0 = pair i+1. Published off-RT. */
    int32_t carrier[4];    /* deck i+1's record: carrier Hz, negative when it turns backwards; 0 = not known. Off-RT. */
    int32_t rest[4];       /* the same without a look at the clock: carrier is 0 as well when the record has not turned for two seconds. Off-RT. */
    uint32_t dup_frames;   /* mmap frames already tapped by an earlier begin (relaxed) */
    /* Audio-thread motion (dvs_motion.h): the tap writes, the deck's scratch code reads queue[]. */
    struct dvs_motion motion[4];
    uint32_t input[4];     /* the pair that motion[] has heard, counted from 1; 0 = none: the deck is off, or has no input */
    struct dvs_motion_coef coef[4];
    struct dvs_motion_queue queue[4];
    struct dvs_curve curves[4];
};

static inline int dvs_rt_ascii_eq_ci(const char *a, const char *b) {
    if (!a || !b) return 0;
    while (*a && *b) {
        unsigned char ca = (unsigned char)*a++;
        unsigned char cb = (unsigned char)*b++;
        if (ca >= 'A' && ca <= 'Z') ca = (unsigned char)(ca + ('a' - 'A'));
        if (cb >= 'A' && cb <= 'Z') cb = (unsigned char)(cb + ('a' - 'A'));
        if (ca != cb) return 0;
    }
    return *a == '\0' && *b == '\0';
}

/* Classify board product code for DVS capture. Fail closed on unknown boards
 * and standalone media players (no line/phono audio input). */
static inline int dvs_rt_board_mode(const char *board_code) {
    if (!board_code || !board_code[0]) return DVS_BOARD_NONE;
    if (dvs_rt_ascii_eq_ci(board_code, "JP21")) return DVS_BOARD_PACKED_AUX_MIC;
    static const char *const stereo_boards[] = {"JC11", "JC11S", "JP24", "RMZ2"};
    for (size_t i = 0; i < sizeof stereo_boards / sizeof *stereo_boards; i++) {
        if (dvs_rt_ascii_eq_ci(board_code, stereo_boards[i]))
            return DVS_BOARD_STEREO;
    }
    return DVS_BOARD_NONE;
}

/* Parse dvs_deckN= setting value to integer mode (matches dvs_mode_t 0..4). */
static inline int dvs_rt_parse_mode(const char *val) {
    if (!val) return 0;
    char buf[16];
    size_t n = 0;
    while (val[n] && val[n] != '\n' && val[n] != '\r' && val[n] != ' ' && val[n] != '\t' && n < sizeof buf - 1u) {
        buf[n] = val[n];
        n++;
    }
    buf[n] = '\0';
    if (dvs_rt_ascii_eq_ci(buf, "auto")) return 1;
    if (dvs_rt_ascii_eq_ci(buf, "serato")) return 2;
    if (dvs_rt_ascii_eq_ci(buf, "traktor")) return 3;
    if (dvs_rt_ascii_eq_ci(buf, "pioneer")) return 4;
    return 0;
}

/* The pair a ring without a published choice (dvs_rt_ring.pair 0) uses for a deck. */
static inline unsigned dvs_rt_capture_pair_for_deck(unsigned deck) {
    return deck >= 1u && deck <= 4u ? deck - 1u : 0u;
}

/* The pair that is MIC 1 (left) and MIC 2 (right) and takes a second turntable, Deck 2's. SYSTEM ONE and SC LIVE 4: both microphones have
 * converters of their own, sampled in one frame with AUX, and nothing between those and Engine changes them. */
static inline unsigned dvs_rt_mic_pair(const char *board_code) {
    if (dvs_rt_ascii_eq_ci(board_code, "RMZ2")) return 0u;
    return dvs_rt_ascii_eq_ci(board_code, "JP21") ? 1u : DVS_RT_PAIR_INVALID;
}

/* How many of the captured channels are sound (dvs_rt_ring.sounds). */
static inline unsigned dvs_rt_sound_channels(const char *board_code) {
    return board_code && dvs_rt_ascii_eq_ci(board_code, "RMZ2") ? 4u : 0u;
}

/* The pairs in a stream of so many channels; JP21 has two in every word. */
static inline unsigned dvs_rt_pairs_in(int board_mode, unsigned channels) {
    const unsigned pairs = board_mode == DVS_BOARD_PACKED_AUX_MIC ? channels : channels / 2u;
    return pairs > 4u ? 4u : pairs;
}

/* The physical pair a deck starts on. JC11 / JC11S (PRIME 4 / 4+) capture eight channels that the mixer hardware fills;
 * Engine itself plays none of them (SBX_TONES=1 dvs-sandbox.sh: a tone on every channel, no output has one, whichever
 * strip is on LINE). A PRIME 4 owner's logs (#506) and a PRIME 4+ owner's (#333) show the unit's own mix on pair 1, silent
 * whenever no deck moves, CH4 on pair 3 (channels 5/6), and digital silence on the pairs 2 and 4 with a record on CH3. That
 * is all the mixer hardware sends the way Engine sets it up. As a computer's sound card it sends LINE 3, LINE 4 and the mix
 * (VirtualDJ's manual, and its own program), so while a deck other than Deck 4 uses DVS it is set to that: mixer_inputs.h, and
 * dvs_rt_pairs_for_card below. Pair 2 is Deck 3's place, silent until then. Reading or
 * muting pair 1 would take the mix away from whoever records it. The contiguous Deck N -> pair N of the first releases sent CH4
 * to Deck 3 and gave Deck 4 nothing.
 * PRIME 4 G2 and SYSTEM ONE play their inputs themselves (SBX_BOARD=JP24|RMZ2 SBX_TONES=1 dvs-sandbox.sh). Channel 1 is MIC 1
 * and channel 2 MIC 2 on both: pair 1, which the first releases took for Deck 1, was the microphones. On the G2 Line In of CH3 is
 * pair 2 (channels 3/4) and Line In of CH4 pair 3 (5/6), as on the PRIME 4s; on SYSTEM ONE pair 2 is AUX, for Deck 1, and the
 * microphones are for Deck 2.
 * ALSACombinedDevice::start/allocateBuffers FUN_0178457c is the shared deinterleave path. */
static inline unsigned dvs_rt_capture_pair_for_board(const char *board_code, unsigned deck) {
    if (!board_code || deck < 1u || deck > 4u) return DVS_RT_PAIR_INVALID;
    if (dvs_rt_ascii_eq_ci(board_code, "JC11") || dvs_rt_ascii_eq_ci(board_code, "JC11S"))
        return deck == 4u ? 2u : deck == 3u ? 1u : DVS_RT_PAIR_INVALID; /* Deck 1 and 2 look for a turntable */
    if (dvs_rt_ascii_eq_ci(board_code, "JP24"))
        return deck >= 3u ? deck - 2u : DVS_RT_PAIR_INVALID; /* the same: CH3 is Deck 3's, CH4 Deck 4's */
    if (deck == 2u && dvs_rt_mic_pair(board_code) != DVS_RT_PAIR_INVALID) return dvs_rt_mic_pair(board_code);
    if (dvs_rt_ascii_eq_ci(board_code, "RMZ2"))
        return deck == 1u ? 1u : DVS_RT_PAIR_INVALID;
    if (dvs_rt_board_mode(board_code) != DVS_BOARD_NONE && deck == 1u)
        return 0u;
    return DVS_RT_PAIR_INVALID;
}

/* Where a deck starts (home) and where it may move when it hears no record there (order, best first; none on units with
 * one stereo input). Never pair 1 of the PRIME 4s: see dvs_rt_capture_pair_for_board. */
static inline void dvs_rt_pairs_for_board(const char *board_code, unsigned capacity, uint8_t home[4], uint8_t order[4]) {
    for (unsigned d = 0u; d < 4u; d++) {
        home[d] = (uint8_t)dvs_rt_capture_pair_for_board(board_code, d + 1u);
        order[d] = DVS_RT_PAIR_INVALID;
    }
    if (board_code && (dvs_rt_ascii_eq_ci(board_code, "JC11") || dvs_rt_ascii_eq_ci(board_code, "JC11S"))) {
        static const uint8_t prime4_order[4] = {2u, 1u, 3u, DVS_RT_PAIR_INVALID};
        for (unsigned k = 0u; k < 4u; k++) order[k] = prime4_order[k] < capacity ? prime4_order[k] : (uint8_t)DVS_RT_PAIR_INVALID;
    }
    if (board_code && dvs_rt_ascii_eq_ci(board_code, "JP24") && capacity >= 3u) { order[0] = 1u; order[1] = 2u; }
    for (unsigned d = 0u; d < 4u; d++) if (home[d] >= capacity) home[d] = DVS_RT_PAIR_INVALID;
}

/* On a unit that takes its second turntable on the microphones a deck stays on its own input, for the microphones must never go silent for
 * somebody who has not asked for it: two of them in one room that hear one steady note look like a record. Only Deck 2 alone, which has them
 * silenced anyway, takes AUX if the record is heard there first. */
static inline int dvs_rt_deck2_looks(const char *board_code, uint32_t asked, unsigned capacity, uint8_t order[4]) {
    const unsigned mics = dvs_rt_mic_pair(board_code), aux = dvs_rt_capture_pair_for_board(board_code, 1u);
    if (asked != 2u || mics >= capacity || aux >= capacity) return 0;
    order[0] = (uint8_t)mics;
    order[1] = (uint8_t)aux;
    return 1;
}

static inline int dvs_rt_is_prime4(const char *board_code) {
    return dvs_rt_ascii_eq_ci(board_code, "JC11") || dvs_rt_ascii_eq_ci(board_code, "JC11S");
}

/* The same while the PRIME 4s' mixer hardware works as a computer's sound card (mixer_inputs.h, which gives the inputs the places
 * they have otherwise), and always on PRIME 4 G2: pair 2 is CH3 and pair 3 is CH4. They are Deck 3's and Deck 4's; Deck 1 starts
 * on the left one and Deck 2 on the right one, or on what the other decks leave. active: the decks with DVS on, bit 0 = Deck 1. */
static inline void dvs_rt_pairs_for_card(uint32_t active, uint8_t home[4], uint8_t order[4]) {
    const uint32_t own = active >> 2 & 3u;
    for (unsigned d = 0u; d < 4u; d++) {
        home[d] = (uint8_t)(1u + (d & 1u));
        order[d] = d < 2u ? (uint8_t)(1u + d) : (uint8_t)DVS_RT_PAIR_INVALID;
    }
    for (unsigned d = 0u; d < 2u; d++) /* Deck 3 has the input of Deck 1, or Deck 4 the one of Deck 2 */
        if (own & (UINT32_C(1) << d)) home[d] = own == 3u || (active & (UINT32_C(2) >> d)) ? (uint8_t)DVS_RT_PAIR_INVALID : (uint8_t)(2u - d);
}

static inline int dvs_rt_is_prime4_capture_name(const char *board_code, const char *name) {
    if (!board_code || !name) return 0;
    if (!(dvs_rt_ascii_eq_ci(board_code, "JC11") || dvs_rt_ascii_eq_ci(board_code, "JC11S"))) return 0;
    return dvs_rt_ascii_eq_ci(name, "hw:0") || dvs_rt_ascii_eq_ci(name, "plughw:0") ||
           dvs_rt_ascii_eq_ci(name, "hw:0,0") || dvs_rt_ascii_eq_ci(name, "plughw:0,0") ||
           dvs_rt_ascii_eq_ci(name, "hw:PRIME 4 Audio") ||
           dvs_rt_ascii_eq_ci(name, "plughw:PRIME 4 Audio");
}

/* The physical pair (0..3) deck index 0..3 reads now. */
static inline unsigned dvs_rt_deck_pair(const struct dvs_rt_ring *ring, unsigned deck_index) {
    uint32_t p = __atomic_load_n(&ring->pair[deck_index], __ATOMIC_ACQUIRE);
    return p >= 1u && p <= 4u ? p - 1u : p == 0u ? deck_index : DVS_RT_PAIR_INVALID;
}

/* Engine's mmap capture can hand the same frames to snd_pcm_mmap_begin twice:
 * when it commits fewer frames than begin offered, or calls begin again before
 * committing. The tap runs at begin (it must mute before Engine reads), so
 * without this cursor the decoder received those frames a second time, already
 * muted to zero, and the timeline repeated (#333 lock loss hypothesis). The
 * cursor remembers the begin window that was tapped and not yet committed.
 * Audio-thread only; plain fields, no atomics needed. */
struct dvs_rt_mmap_cursor {
    uintptr_t pcm;
    unsigned long offset;   /* ring offset of the first tapped, uncommitted frame */
    unsigned long frames;   /* tapped frames not yet committed */
};

/* Returns how many leading frames of the begin window were already tapped. */
static inline unsigned long dvs_rt_mmap_begin_skip(struct dvs_rt_mmap_cursor *c, uintptr_t pcm,
                                                   unsigned long offset, unsigned long frames) {
    if (!c) return 0u;
    unsigned long skip = 0u;
    if (c->pcm == pcm && c->frames && c->offset == offset)
        skip = c->frames < frames ? c->frames : frames;
    c->pcm = pcm;
    c->offset = offset;
    c->frames = frames > skip ? frames : skip;
    return skip;
}

static inline void dvs_rt_mmap_commit(struct dvs_rt_mmap_cursor *c, uintptr_t pcm,
                                      unsigned long offset, unsigned long committed) {
    if (!c || c->pcm != pcm) return;
    if (offset != c->offset || committed >= c->frames) {
        c->frames = 0u;
        c->offset = 0u;
        return;
    }
    c->offset = offset + committed;
    c->frames -= committed;
}

static inline void dvs_rt_mmap_forget(struct dvs_rt_mmap_cursor *c) {
    if (!c) return;
    c->pcm = 0u;
    c->offset = 0u;
    c->frames = 0u;
}

static inline int16_t dvs_rt_extract_sample(const uint8_t *p, int format, int packed_aux_mic) {
    if (format == DVS_ALSA_FMT_S16_LE) {
        uint16_t u = (uint16_t)p[0] | ((uint16_t)p[1] << 8);
        return (int16_t)u;
    }
    if (format == DVS_ALSA_FMT_S32_LE) {
        /* Both standard S32_LE (left-aligned) and JP21 packed AUX<<16|MIC
         * store the 16-bit audio sample in the upper 16 bits. */
        (void)packed_aux_mic;
        uint32_t u = (uint32_t)p[0] | ((uint32_t)p[1] << 8) |
                     ((uint32_t)p[2] << 16) | ((uint32_t)p[3] << 24);
        return (int16_t)(u >> 16);
    }
    if (format == DVS_ALSA_FMT_S24_LE) {
        uint32_t u = (uint32_t)p[0] | ((uint32_t)p[1] << 8) | ((uint32_t)p[2] << 16);
        return (int16_t)(u >> 8);
    }
    if (format == DVS_ALSA_FMT_S24_3LE) {
        uint32_t u = (uint32_t)p[0] | ((uint32_t)p[1] << 8) | ((uint32_t)p[2] << 16);
        return (int16_t)(u >> 8);
    }
    if (format == DVS_ALSA_FMT_FLOAT_LE) {
        union { uint32_t u; float f; } cv;
        cv.u = (uint32_t)p[0] | ((uint32_t)p[1] << 8) |
               ((uint32_t)p[2] << 16) | ((uint32_t)p[3] << 24);
        float v = cv.f * 32767.0f;
        if (v > 32767.0f) v = 32767.0f;
        if (v < -32768.0f) v = -32768.0f;
        return (int16_t)v;
    }
    return 0;
}

/* Channel c of the frame at fp. JP21 has four in two words: AUX L and R in the upper halves, MIC 1 and MIC 2 in the lower ones. */
static inline int16_t dvs_rt_channel(const uint8_t *fp, unsigned c, unsigned bytes, int format, int halves) {
    if (halves && c >= 2u) {
        const uint8_t *p = fp + (size_t)(c - 2u) * bytes;
        return (int16_t)(uint16_t)((unsigned)p[0] | (unsigned)p[1] << 8);
    }
    return dvs_rt_extract_sample(fp + (size_t)c * bytes, format, halves);
}

/* The same with everything the converter gives, in the same steps: a slowly moved record on a microphone input lies below one of them. */
static inline float dvs_rt_fine(const uint8_t *fp, unsigned c, unsigned bytes, int format, int halves, int16_t rough) {
    if (halves || format != DVS_ALSA_FMT_S32_LE) return (float)rough;
    const uint8_t *p = fp + (size_t)c * bytes;
    return (float)(int32_t)((uint32_t)p[0] | (uint32_t)p[1] << 8 | (uint32_t)p[2] << 16 | (uint32_t)p[3] << 24) * (1.0f / 65536.0f);
}

static inline unsigned dvs_rt_sample_bytes(int format) {
    switch (format) {
    case DVS_ALSA_FMT_S16_LE:   return 2u;
    case DVS_ALSA_FMT_S24_3LE:  return 3u;
    case DVS_ALSA_FMT_S24_LE:
    case DVS_ALSA_FMT_S32_LE:
    case DVS_ALSA_FMT_FLOAT_LE: return 4u;
    default:                    return 0u;
    }
}

static inline uint16_t dvs_rt_abs_sample(int16_t v) {
    int32_t x = v;
    if (x < 0) x = -x;
    return (uint16_t)(x > 65535 ? 65535 : x);
}

static inline void dvs_rt_input(struct dvs_rt_ring *ring, unsigned d, uint32_t input) {
    if (ring->input[d] == input) return;
    ring->input[d] = input;
    dvs_motion_other(&ring->motion[d]);
}

/* Push every stereo pair into the SPSC ring, follow the active decks' records (dvs_motion.h) and mute their input in
 * place, and every pair in ring->hush. Returns 1 if the input of every active deck that has one was muted, 0 if DVS is off or
 * nothing was.
 * STRICT RT: no allocations, locks, waits, I/O, or libc calls. */
static inline int dvs_rt_capture_tap_and_mute(struct dvs_rt_ring *ring,
                                              void *buffer,
                                              uint32_t frames,
                                              int format,
                                              unsigned channels,
                                              unsigned frame_bytes,
                                              unsigned rate) {
    if (!ring || !buffer || !frames) return 0;
    /* Read before and after the decks, and once more after their pairs: whoever changes them raises it first and lowers it last, so no block falls in between. */
    uint32_t hush = __atomic_load_n(&ring->hush, __ATOMIC_ACQUIRE);
    DVS_RT_STEP(1);
    uint32_t active = __atomic_load_n(&ring->active_mask, __ATOMIC_ACQUIRE);
    DVS_RT_STEP(2);
    hush |= __atomic_load_n(&ring->hush, __ATOMIC_ACQUIRE);
    DVS_RT_STEP(3);
    if (!(active | hush)) {
        for (unsigned d = 0u; d < 4u; d++) dvs_rt_input(ring, d, 0u);
        return 0;
    }

    unsigned bps = dvs_rt_sample_bytes(format);
    const int packed = __atomic_load_n(&ring->packed_aux_mic, __ATOMIC_RELAXED) && format == DVS_ALSA_FMT_S32_LE && channels == 2u && frame_bytes == 8u;
    uint32_t quiet = hush;
    unsigned ch_l[4], ch_r[4];
    uint32_t placed = 0u; /* decks that have an input: the others have nothing to mute */
    for (unsigned d = 0u; d < 4u; d++) {
        unsigned p = dvs_rt_deck_pair(ring, d);
        ch_l[d] = p * 2u;
        ch_r[d] = ch_l[d] + 1u;
        dvs_rt_input(ring, d, p < 4u && (active & (UINT32_C(1) << d)) ? p + 1u : 0u);
        if (p >= 4u || !(active & (UINT32_C(1) << d))) continue;
        placed |= UINT32_C(1) << d;
        quiet |= UINT32_C(1) << p;
        DVS_RT_STEP(4);
    }
    quiet |= __atomic_load_n(&ring->hush, __ATOMIC_ACQUIRE); /* a deck that was just sent to another input left its old one silent */
    unsigned nch = packed ? 4u : channels < DVS_RT_MAX_CHANNELS ? channels : DVS_RT_MAX_CHANNELS;
    const unsigned sounds = __atomic_load_n(&ring->sounds, __ATOMIC_RELAXED);
    if (sounds && sounds < nch) nch = sounds;

    if (bps > 0u && channels >= 2u && frame_bytes >= bps * channels) {
        if (rate) __atomic_store_n(&ring->sample_rate, rate, __ATOMIC_RELAXED);
        uint32_t turn[4];
        const unsigned mics = __atomic_load_n(&ring->mics, __ATOMIC_RELAXED);
        const uint32_t curve = __atomic_load_n(&ring->curve, __ATOMIC_ACQUIRE), dull = __atomic_load_n(&ring->dull, __ATOMIC_RELAXED);
        for (unsigned d = 0u; d < 4u; d++) {
            /* Not put on in this block, for the deck is off, on another input, or its record has a preamp: the next time it begins anew, without the sound of now. */
            if (!(curve & active & (UINT32_C(1) << d)) || !mics || ch_l[d] != (mics - 1u) * 2u) ring->curves[d].rate = 0u;
            else if (rate && ring->curves[d].rate != rate) dvs_curve_set(&ring->curves[d], rate);
            if (ring->curves[d].rate && ring->curves[d].dull != (dull >> 4u * d & 15u)) dvs_curve_dull(&ring->curves[d], dull >> 4u * d & 15u);
            turn[d] = __atomic_load_n(&ring->queue[d].w, __ATOMIC_RELAXED);
            int carrier = (int)__atomic_load_n(&ring->carrier[d], __ATOMIC_RELAXED);
            /* 0: the record rests, or is not known yet. The tracker runs on, so its start is whole when the deck comes back. */
            if (ring->coef[d].box == 0u || (carrier && ring->coef[d].carrier != carrier) || (rate && ring->coef[d].rate != rate)) {
                dvs_motion_coef_set(&ring->coef[d], rate, carrier);
                dvs_motion_stand(&ring->motion[d]);
            }
        }
        const uint8_t *src = (const uint8_t *)buffer;
        uint32_t done = 0u;
        while (done < frames) {
            uint32_t chunk = frames - done;
            if (chunk > DVS_RT_MAX_FRAMES) chunk = DVS_RT_MAX_FRAMES;

            uint32_t head = __atomic_load_n(&ring->head, __ATOMIC_RELAXED);
            uint32_t tail = __atomic_load_n(&ring->tail, __ATOMIC_ACQUIRE);
            struct dvs_rt_slot *slot = NULL;
            if (ring->slots && (uint32_t)(head - tail) < DVS_RT_SLOTS) {
                slot = &ring->slots[head & (DVS_RT_SLOTS - 1u)];
                slot->at = ring->captured;
                slot->frames = chunk;
                slot->rate = rate;
                for (unsigned p = 0u; p < 4u; p++) slot->pair_peak[p] = 0u;
                for (unsigned c = 0u; c < DVS_RT_MAX_CHANNELS; c++) slot->chan_peak[c] = 0u;
            } else {
                __atomic_fetch_add(&ring->dropped, 1u, __ATOMIC_RELAXED);
            }
            for (uint32_t i = 0u; i < chunk; i++) {
                const uint8_t *fp = src + (size_t)(done + i) * frame_bytes;
                int16_t v[DVS_RT_MAX_CHANNELS];
                for (unsigned c = 0u; c < DVS_RT_MAX_CHANNELS; c++) {
                    v[c] = c < nch ? dvs_rt_channel(fp, c, bps, format, packed) : (int16_t)0;
                    if (!slot) continue;
                    slot->pcm[c / 2u][i * 2u + (c & 1u)] = v[c];
                    uint16_t pk = dvs_rt_abs_sample(v[c]);
                    if (pk > slot->chan_peak[c]) slot->chan_peak[c] = pk;
                }
                /* A full ring only costs the decoder a block; the platter's motion never skips. */
                for (unsigned d = 0u; d < 4u; d++) {
                    if ((active & (UINT32_C(1) << d)) == 0u || ch_r[d] >= nch) continue;
                    float l = (float)v[ch_l[d]], r = (float)v[ch_r[d]];
                    if (mics && ch_l[d] == (mics - 1u) * 2u) {
                        l = DVS_CURVE_LIFT * dvs_rt_fine(fp, ch_l[d], bps, format, packed, v[ch_l[d]]);
                        r = DVS_CURVE_LIFT * dvs_rt_fine(fp, ch_r[d], bps, format, packed, v[ch_r[d]]);
                        if ((curve & (UINT32_C(1) << d)) && ring->curves[d].rate) {
                            l = dvs_curve_sample(&ring->curves[d], 0u, l);
                            r = dvs_curve_sample(&ring->curves[d], 1u, r);
                        }
                    }
                    dvs_motion_push(&ring->queue[d], &turn[d], dvs_motion_sample(&ring->motion[d], &ring->coef[d], l, r));
                }
            }
            if (slot) {
                for (unsigned p = 0u; p < 4u; p++) {
                    uint16_t a = slot->chan_peak[p * 2u], b = slot->chan_peak[p * 2u + 1u];
                    slot->pair_peak[p] = a > b ? a : b;
                }
                __atomic_store_n(&ring->head, head + 1u, __ATOMIC_RELEASE);
            }
            ring->captured += chunk;
            done += chunk;
        }
        for (unsigned d = 0u; d < 4u; d++) {
            __atomic_store_n(&ring->queue[d].w, turn[d], __ATOMIC_RELEASE);
            if (active & (UINT32_C(1) << d)) dvs_motion_watch(&ring->queue[d], &ring->motion[d], &ring->coef[d], turn[d]);
        }
    }

    /* Mute timecode in place before Engine reads the buffer (explicit volatile
     * stores avoid plt-bound memset on the RT audio thread). */
    uint32_t silent = 0u; /* pairs */
    if (packed) {
        volatile uint8_t *b = (volatile uint8_t *)buffer; /* little-endian words: a microphone in the first two bytes, AUX in the other two */
        silent = quiet & 3u;
        for (uint32_t i = 0u; silent && i < frames * 2u; i++) {
            if (silent & 2u) b[i * 4u] = b[i * 4u + 1u] = 0u;
            if (silent & 1u) b[i * 4u + 2u] = b[i * 4u + 3u] = 0u;
        }
    } else if (frame_bytes > 0u && bps > 0u && frame_bytes >= bps * channels) {
        volatile uint8_t *b = (volatile uint8_t *)buffer;
        for (unsigned p = 0u; p < 4u; p++)
            if ((quiet & (UINT32_C(1) << p)) && p * 2u + 2u <= nch) silent |= UINT32_C(1) << p;
        for (uint32_t i = 0u; i < frames; i++) {
            volatile uint8_t *fp = b + (size_t)i * frame_bytes;
            for (unsigned p = 0u; p < 4u; p++) {
                if (!(silent & (UINT32_C(1) << p))) continue;
                volatile uint8_t *ch = fp + (size_t)(p * 2u) * bps;
                for (unsigned j = 0u; j < 2u * bps; j++) ch[j] = 0u;
            }
        }
    }
    uint32_t zeroed = 0u;
    for (unsigned d = 0u; d < 4u; d++) {
        const unsigned p = ch_l[d] / 2u;
        if ((placed & (UINT32_C(1) << d)) && (silent & (UINT32_C(1) << p))) zeroed |= UINT32_C(1) << d;
    }

    return placed != 0u && zeroed == placed;
}

/* Consumer pop for the off-RT DVS decoder worker thread.
 * Returns 1 if a block was popped, 0 if the ring is empty. */
static inline int dvs_rt_pop_with_channels(struct dvs_rt_ring *ring,
                                           int16_t out_pcm[4][DVS_RT_MAX_FRAMES * 2u],
                                           uint32_t *out_frames,
                                           uint32_t *out_rate,
                                           uint16_t out_peaks[4],
                                           uint16_t out_chan_peaks[DVS_RT_MAX_CHANNELS]) {
    if (!ring || !out_pcm || !out_frames) return 0;
    uint32_t tail = __atomic_load_n(&ring->tail, __ATOMIC_RELAXED);
    uint32_t head = __atomic_load_n(&ring->head, __ATOMIC_ACQUIRE);
    if (tail == head) return 0;

    const struct dvs_rt_slot *slot = &ring->slots[tail & (DVS_RT_SLOTS - 1u)];
    uint32_t nf = slot->frames;
    if (nf > DVS_RT_MAX_FRAMES) nf = DVS_RT_MAX_FRAMES;
    for (unsigned p = 0u; p < 4u; p++) {
        for (uint32_t i = 0u; i < nf * 2u; i++) {
            out_pcm[p][i] = slot->pcm[p][i];
        }
    }
    ring->popped_at = slot->at;
    *out_frames = nf;
    if (out_rate) *out_rate = slot->rate;
    if (out_peaks) {
        for (unsigned p = 0u; p < 4u; p++) out_peaks[p] = slot->pair_peak[p];
    }
    if (out_chan_peaks) {
        for (unsigned c = 0u; c < DVS_RT_MAX_CHANNELS; c++) out_chan_peaks[c] = slot->chan_peak[c];
    }
    __atomic_store_n(&ring->tail, tail + 1u, __ATOMIC_RELEASE);
    return 1;
}

static inline int dvs_rt_pop_with_streams(struct dvs_rt_ring *ring,
                                        int16_t out_pcm[4][DVS_RT_MAX_FRAMES * 2u],
                                        uint32_t *out_frames,
                                        uint32_t *out_rate,
                                        uint16_t out_peaks[4]) {
    return dvs_rt_pop_with_channels(ring, out_pcm, out_frames, out_rate, out_peaks, NULL);
}

static inline int dvs_rt_pop(struct dvs_rt_ring *ring,
                             int16_t *out_pcm,
                             uint32_t *out_frames,
                             uint32_t *out_rate) {
    int16_t streams[4][DVS_RT_MAX_FRAMES * 2u];
    int rc = dvs_rt_pop_with_streams(ring, streams, out_frames, out_rate, NULL);
    if (rc && out_pcm) {
        for (uint32_t i = 0u; i < *out_frames * 2u; i++) out_pcm[i] = streams[0][i];
    }
    return rc;
}


/* Which stereo pair each deck reads on the eight-channel units (#333, #506), decided off the audio thread.
 *
 * A timecode record is a tone whose left and right are a quarter turn apart, always turning the same way while it plays;
 * no music does that. dvs_pair_listen() keeps a score of it per pair: about 0.1 s of a playing record makes `tone`. */
struct dvs_pair_ear {
    float sl, sr;        /* sum of the samples of the current point */
    float l[2], r[2];    /* the last two points */
    float dl, dr;        /* last difference */
    unsigned n;
    int score, way;
    int tone;            /* a timecode record is playing on this pair */
};

static inline int dvs_pair_listen(struct dvs_pair_ear *e, const int16_t *pcm, uint32_t frames, unsigned rate) {
    /* Points of 0.09 ms (4 samples at 44.1 kHz, averaged: needle noise), compared over two of them: far enough
     * apart for a 1 kHz carrier to turn visibly, close enough for a 3 kHz one at playing speed. */
    unsigned per = rate >= 80000u ? 8u : 4u;
    float turn = 0.0f, all = 0.0f, pl = 0.0f, pr = 0.0f, points = 0.0f;
    if (!frames) return e->tone;
    for (uint32_t i = 0u; i < frames; i++) {
        e->sl += (float)pcm[i * 2u];
        e->sr += (float)pcm[i * 2u + 1u];
        if (++e->n < per) continue;
        float l = e->sl / (float)per, r = e->sr / (float)per, dl = l - e->l[1], dr = r - e->r[1];
        float c = dl * e->dr - dr * e->dl;
        turn += c;
        all += c < 0.0f ? -c : c;
        pl += dl * dl;
        pr += dr * dr;
        points += 1.0f;
        e->l[1] = e->l[0]; e->r[1] = e->r[0];
        e->l[0] = l; e->r[0] = r;
        e->dl = dl; e->dr = dr;
        e->sl = e->sr = 0.0f;
        e->n = 0u;
    }
    /* Loud enough (a 1 kHz carrier of about 130 of 32768 steps), both channels alive, one steady turning direction. */
    float mag = turn < 0.0f ? -turn : turn;
    int good = pl + pr > 20000.0f * points && pl > 0.03f * pr && pr > 0.03f * pl && mag > 0.7f * all;
    int way = turn < 0.0f ? -1 : 1, step = (int)frames;
    if (good && way == e->way) e->score += step;
    else if (good) { e->way = way; e->score = step; }
    else e->score -= 2 * step;
    if (e->score > 8820) e->score = 8820;
    if (e->score < 0) e->score = 0;
    if (e->score >= 4410) e->tone = 1;
    else if (e->score == 0) e->tone = 0;
    return e->tone;
}

/* home[d]: the pair deck d+1 has by default. order[]: the pairs a deck may move to, best first (255 = none). tone: pairs
 * that carry a record now. keep: decks whose record was heard on their pair not long ago; they never move. Only a deck
 * that hears nothing goes to a pair that carries a record and belongs to no other deck with DVS on. `start` puts every
 * deck back on its own pair (the set of DVS decks changed). Returns 1 when something changed. */
static inline int dvs_pairs_choose(const uint8_t home[4], const uint8_t order[4], uint32_t active, uint32_t tone,
                                   uint32_t keep, int start, uint32_t pair[4]) {
    int changed = 0;
    if (start) {
        for (unsigned d = 0u; d < 4u; d++) {
            uint32_t want = home[d] == DVS_RT_PAIR_INVALID ? DVS_RT_PAIR_INVALID : home[d] + 1u;
            if (pair[d] != want) { pair[d] = want; changed = 1; }
        }
    }
    for (unsigned d = 0u; d < 4u; d++) {
        if ((active & (UINT32_C(1) << d)) == 0u || (keep & (UINT32_C(1) << d))) continue;
        uint32_t own = pair[d];
        if (own >= 1u && own <= 4u && (tone & (UINT32_C(1) << (own - 1u)))) continue;
        for (unsigned k = 0u; k < 4u; k++) {
            unsigned p = order[k];
            if (p > 3u || (tone & (UINT32_C(1) << p)) == 0u) continue;
            int taken = 0;
            for (unsigned o = 0u; o < 4u; o++)
                if (o != d && (active & (UINT32_C(1) << o)) && pair[o] == p + 1u) taken = 1;
            if (taken) continue;
            pair[d] = p + 1u;
            changed = 1;
            break;
        }
    }
    return changed;
}

/* The inputs come or go while the same decks have DVS on: a deck stays on the input it has, except on one that is another deck's own. */
static inline void dvs_pairs_keep(const uint8_t home[4], uint32_t active, uint32_t pair[4]) {
    uint32_t next[4];
    for (unsigned d = 0u; d < 4u; d++) {
        const uint32_t own = home[d] == DVS_RT_PAIR_INVALID ? (uint32_t)DVS_RT_PAIR_INVALID : home[d] + 1u;
        int keep = (active & (UINT32_C(1) << d)) != 0u && pair[d] >= 1u && pair[d] <= 4u;
        for (unsigned o = 0u; o < 4u; o++) if (o != d && (active & (UINT32_C(1) << o)) && home[o] + 1u == pair[d]) keep = 0;
        next[d] = keep ? pair[d] : own;
    }
    for (unsigned d = 0u; d < 4u; d++) pair[d] = next[d];
}

/* Wire header for streaming captured stereo frames from libengine-ui-hook.so's
 * off-RT feeder thread to the standalone GPL-3.0 enginex-dvsd process (#333). */
/* "DVS3": per-channel peaks, the pair each deck reads, ring counters, and an answer from the daemon (#333, #506). The
 * hook and enginex-dvsd ship in the same image; a reader drops other magics. */
#define DVS_IPC_MAGIC              UINT32_C(0x44565333) /* "DVS3" */
#define DVS_IPC_REPLY_MAGIC        UINT32_C(0x44565233) /* "DVR3" */
#define DVS_IPC_FLAG_CAPTURE_BOUND UINT16_C(1)
#define DVS_IPC_SOCK_PATH          "/run/enginex-dvs.sock"
#define DVS_IPC_MAX_FRAMES         512u

enum { DVS_CH3_USED = 0 /* or nobody needs it */, DVS_CH3_ZONE, DVS_CH3_REFUSED,
       DVS_CH3_SETUP /* Engine has not set the mixer hardware up, or its sound streams are not open */, DVS_CH3_FORMAT /* they are, in a form nobody knows here */ };

struct dvs_ipc_hdr {
    uint32_t magic;
    uint32_t rate;
    uint16_t frames;
    uint16_t flags;
    uint8_t  modes[4];
    uint16_t pair_peak[4];
    uint16_t chan_peak[DVS_RT_MAX_CHANNELS];
    uint8_t  pair[4];         /* physical pair per deck, 1..4; 0 = none */
    uint8_t  drive;           /* bit i: the hook has moved deck i+1 itself, the UI need not send it ticks; bit i+4: it has taken it back itself, and the UI has not
                               * touched the platter yet (hook_scratch_fill) */
    uint8_t  heard;           /* bit i: deck i+1's record turned within the last 0.15 s */
    uint8_t  ch3;             /* PRIME 4 / PRIME 4+: why the turntable on CH3 is not used although a deck needs it, DVS_CH3_* */
    uint8_t  missing;         /* what the input of a deck with DVS lacks, DVS_MISSING_* (dvs_missing.h) */
    uint32_t at;              /* frames captured before this packet's; a jump means blocks were lost, not a needle drop */
    uint32_t dropped;         /* ring overruns since the hook loaded */
    uint32_t dup_frames;      /* mmap frames skipped as already tapped */
    uint8_t  phono;           /* bit i: deck i+1's record is on a microphone input: quiet, and perhaps from a cartridge without a preamp */
    uint8_t  rests;           /* bit i: when deck i+1's record was silent last it had run down to a stop, so the needle is still in its groove (dvs_motion.h) */
    uint8_t  pad2[2];
};

/* From enginex-dvsd, on the same connection, whenever it changes: which record each deck reads. */
struct dvs_ipc_reply {
    uint32_t magic;
    int32_t  carrier[4];      /* Hz at 33 1/3 rpm, negative when the record turns the other way; 0 = not recognised */
    uint8_t  pair[4];         /* the pair this was heard on (dvs_ipc_hdr.pair): an answer about another pair is stale */
    uint8_t  curve;           /* bit i: deck i+1's record comes without a preamp (dvs_curve.h) */
    uint8_t  pad;
    uint16_t dull;            /* four bits for each deck: and the coil of its cartridge loses so much treble there (dvs_curve_dull) */
};

#endif /* ENGINEX_DVS_RT_H */
