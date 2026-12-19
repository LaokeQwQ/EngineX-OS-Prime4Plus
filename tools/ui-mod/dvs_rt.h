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
 *  - JP21 (SC LIVE 4): hw:0 capture is 2ch S32_LE @ 48 kHz carrying packed
 *    upper-16b AUX L/R and lower-16b MIC1/MIC2. Extract upper 16 bits for DVS
 *    and mask (sample & 0x0000FFFFu) to mute AUX while preserving MIC1/MIC2.
 *  - Other all-in-ones (JC11, JC11S, JC16, JP11, JP11S, JP20, NH08, NH08S,
 *    NH10, JP24, RMZ2): hw:<card>,0 stereo capture (S32_LE / S16_LE / S24_3LE).
 *    Extract int16 stereo and zero the capture buffer in place so timecode
 *    audio never reaches Engine's mixer, Master, Booth, Headphones, or Zone.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

#ifndef ENGINEX_DVS_RT_H
#define ENGINEX_DVS_RT_H

#include <stddef.h>
#include <stdint.h>

enum {
    DVS_BOARD_NONE = 0,
    DVS_BOARD_STEREO = 1,
    DVS_BOARD_PACKED_AUX_MIC = 2
};

enum {
    DVS_RT_SLOTS = 32u,
    DVS_RT_MAX_FRAMES = 512u
};

/* Mirror of ALSA snd_pcm_format_t values used in phono_output.h. */
enum {
    DVS_ALSA_FMT_S16_LE = 2,
    DVS_ALSA_FMT_S24_LE = 6,
    DVS_ALSA_FMT_S32_LE = 10,
    DVS_ALSA_FMT_FLOAT_LE = 14,
    DVS_ALSA_FMT_S24_3LE = 32
};

struct dvs_rt_slot {
    uint32_t frames;
    uint32_t rate;
    int16_t pcm[DVS_RT_MAX_FRAMES * 2u];
};

struct dvs_rt_ring {
    struct dvs_rt_slot slots[DVS_RT_SLOTS];
    uint32_t head;         /* producer advances (release) */
    uint32_t tail;         /* consumer advances (release) */
    uint32_t dropped;      /* overrun count (relaxed) */
    uint32_t active_mask;  /* bit i = deck i+1 active (0..3); published by poller */
    uint32_t sample_rate;  /* most recent capture sample rate */
    int packed_aux_mic;    /* 1 on JP21 (upper 16b AUX | lower 16b MIC), else 0 */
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
    static const char *const stereo_boards[] = {
        "JC11", "JC11S", "JC16", "JP11", "JP11S", "JP20",
        "NH08", "NH08S", "NH10", "JP24", "RMZ2"
    };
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

/* Push stereo frames into the SPSC ring and mute the timecode input in place.
 * Returns 1 if DVS is active (and muted the capture buffer), 0 if DVS is off.
 * STRICT RT: no allocations, locks, waits, I/O, or libc calls. */
static inline int dvs_rt_capture_tap_and_mute(struct dvs_rt_ring *ring,
                                              void *buffer,
                                              uint32_t frames,
                                              int format,
                                              unsigned channels,
                                              unsigned frame_bytes,
                                              unsigned rate) {
    if (!ring || !buffer || !frames) return 0;
    if (!__atomic_load_n(&ring->active_mask, __ATOMIC_ACQUIRE)) return 0;

    unsigned bps = dvs_rt_sample_bytes(format);
    int packed = __atomic_load_n(&ring->packed_aux_mic, __ATOMIC_RELAXED);

    if (bps > 0u && channels >= 2u && frame_bytes >= bps * 2u) {
        if (rate) __atomic_store_n(&ring->sample_rate, rate, __ATOMIC_RELAXED);
        const uint8_t *src = (const uint8_t *)buffer;
        uint32_t done = 0u;
        while (done < frames) {
            uint32_t chunk = frames - done;
            if (chunk > DVS_RT_MAX_FRAMES) chunk = DVS_RT_MAX_FRAMES;

            uint32_t head = __atomic_load_n(&ring->head, __ATOMIC_RELAXED);
            uint32_t tail = __atomic_load_n(&ring->tail, __ATOMIC_ACQUIRE);
            if ((uint32_t)(head - tail) < DVS_RT_SLOTS) {
                struct dvs_rt_slot *slot = &ring->slots[head & (DVS_RT_SLOTS - 1u)];
                slot->frames = chunk;
                slot->rate = rate;
                for (uint32_t i = 0u; i < chunk; i++) {
                    const uint8_t *fp = src + (size_t)(done + i) * frame_bytes;
                    slot->pcm[i * 2u + 0u] = dvs_rt_extract_sample(fp, format, packed);
                    slot->pcm[i * 2u + 1u] = dvs_rt_extract_sample(fp + bps, format, packed);
                }
                __atomic_store_n(&ring->head, head + 1u, __ATOMIC_RELEASE);
            } else {
                __atomic_fetch_add(&ring->dropped, 1u, __ATOMIC_RELAXED);
            }
            done += chunk;
        }
    }

    /* Mute timecode in place before Engine reads the buffer (explicit volatile
     * stores avoid plt-bound memset on the RT audio thread). */
    if (packed && format == DVS_ALSA_FMT_S32_LE && channels == 2u && frame_bytes == 8u &&
        (((uintptr_t)buffer) & 3u) == 0u) {
        volatile uint32_t *w = (volatile uint32_t *)buffer;
        uint32_t total_words = frames * 2u;
        for (uint32_t i = 0u; i < total_words; i++) {
            w[i] = w[i] & 0x0000FFFFu; /* silence upper-16b AUX, preserve lower-16b MIC */
        }
    } else if (frame_bytes > 0u) {
        size_t total_bytes = (size_t)frames * (size_t)frame_bytes;
        if ((((uintptr_t)buffer) & 3u) == 0u && (total_bytes & 3u) == 0u) {
            volatile uint32_t *w = (volatile uint32_t *)buffer;
            size_t nwords = total_bytes >> 2;
            for (size_t i = 0; i < nwords; i++) w[i] = 0u;
        } else {
            volatile uint8_t *b = (volatile uint8_t *)buffer;
            for (size_t i = 0; i < total_bytes; i++) b[i] = 0u;
        }
    }

    return 1;
}

/* Consumer pop for the off-RT DVS decoder worker thread.
 * Returns 1 if a block was popped, 0 if the ring is empty. */
static inline int dvs_rt_pop(struct dvs_rt_ring *ring,
                             int16_t *out_pcm,
                             uint32_t *out_frames,
                             uint32_t *out_rate) {
    if (!ring || !out_pcm || !out_frames) return 0;
    uint32_t tail = __atomic_load_n(&ring->tail, __ATOMIC_RELAXED);
    uint32_t head = __atomic_load_n(&ring->head, __ATOMIC_ACQUIRE);
    if (tail == head) return 0;

    const struct dvs_rt_slot *slot = &ring->slots[tail & (DVS_RT_SLOTS - 1u)];
    uint32_t nf = slot->frames;
    if (nf > DVS_RT_MAX_FRAMES) nf = DVS_RT_MAX_FRAMES;
    for (uint32_t i = 0u; i < nf * 2u; i++) {
        out_pcm[i] = slot->pcm[i];
    }
    *out_frames = nf;
    if (out_rate) *out_rate = slot->rate;
    __atomic_store_n(&ring->tail, tail + 1u, __ATOMIC_RELEASE);
    return 1;
}


/* Wire header for streaming captured stereo frames from libengine-ui-hook.so's
 * off-RT feeder thread to the standalone GPL-3.0 enginex-dvsd process (#333). */
#define DVS_IPC_MAGIC              UINT32_C(0x44565331) /* "DVS1" */
#define DVS_IPC_FLAG_CAPTURE_BOUND UINT16_C(1)
#define DVS_IPC_SOCK_PATH          "/run/enginex-dvs.sock"
#define DVS_IPC_MAX_FRAMES         512u

struct dvs_ipc_hdr {
    uint32_t magic;
    uint32_t rate;
    uint16_t frames;
    uint16_t flags;
    uint8_t  modes[4];
};

#endif /* ENGINEX_DVS_RT_H */
