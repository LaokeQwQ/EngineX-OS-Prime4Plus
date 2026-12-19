/* Core state, Option A Akai LPD8 mapping, WAV/synth loader, and config for enginex-rmxd.
 * Kept self-contained (C11 + libc + libm) so unit tests exercise every code path directly. */
#ifndef ENGINEX_RMXD_CORE_H
#define ENGINEX_RMXD_CORE_H

#include <ctype.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "../ui-mod/rmx_shm.h"

#ifndef SC_RMX_PI
#define SC_RMX_PI 3.14159265358979323846f
#endif

#define RMX_DEFAULT_CONF_PATH "/data/enginex/rmx/config.json"
#define RMX_DEFAULT_BANK_DIR  "/data/enginex/rmx/banks"

enum {
    RMX_LEARN_NONE = 0,
    RMX_LEARN_KNOB,      /* idx 0..7 */
    RMX_LEARN_PAD_NOTE,  /* idx 0..7 */
    RMX_LEARN_PAD_CC     /* idx 0..7 */
};

struct rmx_ctrl {
    struct sc_rmx_shm *shm;

    /* Option A MIDI Learn overrides (-1 = factory dual MK1/MK2 defaults) */
    int knob_cc[8];
    int pad_note[8];
    int pad_cc[8];

    int active_bank;        /* 0..3 */
    uint32_t knob_preset;   /* 0 = Mixxx Auto (P1 CC0-7 / P2-4 CC1-8), 1 = CC 1-8 fijo, 2 = 7 Knobs (K2-K8 = CC1-7) */
    uint8_t pad_led[8];     /* desired LPD8 LED state (0 or 127) */

    /* FX Station Top Pad selection + Bottom Pad latched 1/2..1/16 roll */
    uint32_t latched_roll;    /* 0 = OFF, 2=1/2 .. 5=1/16 */
    uint64_t bot_pad_down_ms[4]; /* 25ms bounce guard */
    int main_playing;

    /* Long-press detection for CC selector pads */
    uint8_t cc_pad_held[8];
    uint8_t cc_pad_long_fired[8];
    uint64_t cc_pad_down_ms[8];

    /* Tap tempo state */
    uint64_t tap_times_ms[4];
    int tap_count;
    int manual_bpm_override;
    uint64_t manual_bpm_until_ms;

    /* MIDI Learn state */
    int learn_kind;
    int learn_idx;
    uint64_t learn_expires_ms;

    /* Device identity / connection telemetry */
    int midi_connected;
    int midi_client_id;
    int midi_port_id;
    char device_name[64];
    char clock_source[32];
    char last_event[64];
    char last_midi[64];
    char bank_dir[256];
    char conf_path[256];
    char sample_names[SC_RMX_SAMPLE_SLOTS][48];

    /* Callback hook (optional, set by daemon to trigger LED sync / bank reload) */
    int dirty_leds;
    int dirty_bank;
    int dirty_conf;
};

static inline float rmx_clampf(float x, float lo, float hi) {
    return x < lo ? lo : (x > hi ? hi : x);
}

static inline uint32_t rmx_read_le32(const uint8_t *p) {
    return (uint32_t)p[0] | ((uint32_t)p[1] << 8) | ((uint32_t)p[2] << 16) | ((uint32_t)p[3] << 24);
}

static inline uint16_t rmx_read_le16(const uint8_t *p) {
    return (uint16_t)p[0] | ((uint16_t)p[1] << 8);
}

static inline const char *rmx_json_escape(const char *src, char *dst, size_t cap) {
    if (!dst || cap == 0) return "";
    if (!src) {
        dst[0] = '\0';
        return dst;
    }
    size_t j = 0;
    for (size_t i = 0; src[i] != '\0' && j + 1 < cap; i++) {
        unsigned char c = (unsigned char)src[i];
        if (c == '"' || c == '\\') {
            if (j + 2 >= cap) break;
            dst[j++] = '\\';
            dst[j++] = (char)c;
        } else if (c < 0x20u) {
            continue;
        } else {
            dst[j++] = (char)c;
        }
    }
    dst[j] = '\0';
    return dst;
}

/* Exact MT19937 + synthesis from Mixxx FxStation (fxstationinstruments.cpp):
 * Kick (mt19937(1)), Snare (mt19937(2)), Clap (mt19937(3)), Hi-Hat (mt19937(4)) @ 48 kHz. */
struct rmx_mt19937 {
    uint32_t mt[624];
    int index;
};

static inline void rmx_mt_seed(struct rmx_mt19937 *m, uint32_t seed) {
    m->mt[0] = seed;
    for (int i = 1; i < 624; i++) {
        m->mt[i] = 1812433253u * (m->mt[i - 1] ^ (m->mt[i - 1] >> 30)) + (uint32_t)i;
    }
    m->index = 624;
}

static inline uint32_t rmx_mt_next(struct rmx_mt19937 *m) {
    if (m->index >= 624) {
        for (int kk = 0; kk < 624; kk++) {
            uint32_t y = (m->mt[kk] & 0x80000000u) | (m->mt[(kk + 1) % 624] & 0x7fffffffu);
            m->mt[kk] = m->mt[(kk + 397) % 624] ^ (y >> 1);
            if (y & 1u) m->mt[kk] ^= 0x9908b0dfu;
        }
        m->index = 0;
    }
    uint32_t y = m->mt[m->index++];
    y ^= (y >> 11);
    y ^= (y << 7) & 0x9d2c5680u;
    y ^= (y << 15) & 0xefc60000u;
    y ^= (y >> 18);
    return y;
}

static inline float rmx_mt_uniform(struct rmx_mt19937 *m) {
    /* Map [0, 2^32-1] -> [-1.0, 1.0] */
    return ((float)rmx_mt_next(m) * (2.0f / 4294967295.0f)) - 1.0f;
}

static inline void rmx_synth_slot(int bank, int slot, float *dst_l, float *dst_r,
                                  uint32_t *out_frames, uint32_t *out_rate) {
    (void)bank;
    const uint32_t rate = 48000u;
    const float k_pi = 3.14159265358979f;
    uint32_t len = 21600u; /* Kick 0.45s */
    float target_peak = 0.9f;
    if (slot == 1) { len = 14400u; target_peak = 0.75f; }      /* Snare 0.30s */
    else if (slot == 2) { len = 15360u; target_peak = 0.70f; } /* Clap 0.32s */
    else if (slot == 3) { len = 5760u; target_peak = 0.50f; }  /* Hi-Hat 0.12s */
    if (len > SC_RMX_SAMPLE_MAX_FRAMES) len = SC_RMX_SAMPLE_MAX_FRAMES;

    struct rmx_mt19937 rng;
    rmx_mt_seed(&rng, (uint32_t)(slot + 1));

    float hpf_in1 = 0.0f, hpf_out1 = 0.0f;
    float hpf_in2 = 0.0f, hpf_out2 = 0.0f;
    float hpf_freq = (slot == 1) ? 1500.0f : (slot == 2 ? 900.0f : 6500.0f);
    float c1 = 1.0f / (1.0f + 2.0f * k_pi * hpf_freq / (float)rate);
    float phase = 0.0f;
    float max_abs = 1e-6f;

    for (uint32_t i = 0; i < len; i++) {
        float t = (float)i / (float)rate;
        float s = 0.0f;
        if (slot == 0) {
            float freq = 48.0f + 140.0f * expf(-t * 38.0f);
            phase += 2.0f * k_pi * freq / (float)rate;
            float body = sinf(phase) * expf(-t * 7.0f);
            float click = (t < 0.003f) ? (rmx_mt_uniform(&rng) * (1.0f - t / 0.003f) * 0.4f) : 0.0f;
            s = tanhf(1.6f * body) + click;
        } else if (slot == 1) {
            phase += 2.0f * k_pi * (185.0f + 60.0f * expf(-t * 60.0f)) / (float)rate;
            float tone = sinf(phase) * expf(-t * 28.0f) * 0.55f;
            float n = rmx_mt_uniform(&rng);
            hpf_out1 = c1 * (hpf_out1 + n - hpf_in1);
            hpf_in1 = n;
            s = tone + hpf_out1 * expf(-t * 16.0f);
        } else if (slot == 2) {
            static const float bursts[3] = {0.0f, 0.011f, 0.022f};
            float env = 0.0f;
            for (int b = 0; b < 3; b++) {
                float start = bursts[b];
                if (t >= start && t < start + 0.01f) {
                    float e = expf(-(t - start) * 220.0f);
                    if (e > env) env = e;
                }
            }
            if (t >= 0.033f) {
                float e = 0.7f * expf(-(t - 0.033f) * 17.0f);
                if (e > env) env = e;
            }
            float n = rmx_mt_uniform(&rng);
            hpf_out1 = c1 * (hpf_out1 + n - hpf_in1);
            hpf_in1 = n;
            s = hpf_out1 * env;
        } else {
            float n = rmx_mt_uniform(&rng);
            hpf_out1 = c1 * (hpf_out1 + n - hpf_in1);
            hpf_in1 = n;
            hpf_out2 = c1 * (hpf_out2 + hpf_out1 - hpf_in2);
            hpf_in2 = hpf_out1;
            s = hpf_out2 * expf(-t * 48.0f);
        }
        dst_l[i] = s;
        float a = fabsf(s);
        if (a > max_abs) max_abs = a;
    }

    float scale = target_peak / max_abs;
    for (uint32_t i = 0; i < len; i++) {
        float v = dst_l[i] * scale;
        dst_l[i] = v;
        dst_r[i] = v;
    }
    *out_frames = len;
    *out_rate = rate;
}

/* Loads a RIFF/WAVE file (16-bit PCM, 24-bit PCM, or 32-bit float; mono or stereo).
 * Returns 0 on success, -1 on error / unsupported format. */
static inline int rmx_load_wav_file(const char *path, float *dst_l, float *dst_r, uint32_t max_frames,
                                    uint32_t *out_frames, uint32_t *out_rate) {
    if (!path || !dst_l || !dst_r || !out_frames || !out_rate) return -1;
    FILE *f = fopen(path, "rb");
    if (!f) return -1;

    uint8_t riff[12];
    if (fread(riff, 1, 12, f) != 12 || memcmp(riff, "RIFF", 4) != 0 || memcmp(riff + 8, "WAVE", 4) != 0) {
        fclose(f);
        return -1;
    }

    uint16_t audio_fmt = 0, channels = 0, bits = 0;
    uint32_t sample_rate = 0, data_bytes = 0;
    long data_off = -1;

    while (1) {
        uint8_t chdr[8];
        if (fread(chdr, 1, 8, f) != 8) break;
        uint32_t csize = rmx_read_le32(chdr + 4);
        /* Reject corrupt >64 MiB chunks before casting csize to signed long on 32-bit targets. */
        if (csize > 64u * 1024u * 1024u) { fclose(f); return -1; }
        if (memcmp(chdr, "fmt ", 4) == 0 && csize >= 16) {
            uint8_t fmt[16];
            if (fread(fmt, 1, 16, f) != 16) { fclose(f); return -1; }
            audio_fmt = rmx_read_le16(fmt + 0);
            channels = rmx_read_le16(fmt + 2);
            sample_rate = rmx_read_le32(fmt + 4);
            bits = rmx_read_le16(fmt + 14);
            if (csize > 16) {
                if (fseek(f, (long)(csize - 16), SEEK_CUR) != 0) { fclose(f); return -1; }
            }
        } else if (memcmp(chdr, "data", 4) == 0) {
            data_off = ftell(f);
            data_bytes = csize;
            break;
        } else {
            if (fseek(f, (long)csize, SEEK_CUR) != 0) break;
        }
        if (csize & 1u) fseek(f, 1, SEEK_CUR);
    }

    if (data_off < 0 || (channels != 1 && channels != 2) ||
        sample_rate < 8000u || sample_rate > 192000u ||
        !((audio_fmt == 1 && (bits == 16 || bits == 24)) || (audio_fmt == 3 && bits == 32))) {
        fclose(f);
        return -1;
    }

    uint32_t bpf = (uint32_t)channels * (uint32_t)(bits / 8);
    if (bpf == 0) { fclose(f); return -1; }
    uint32_t frames = data_bytes / bpf;
    if (frames > max_frames) frames = max_frames;
    if (frames == 0) { fclose(f); return -1; }

    fseek(f, data_off, SEEK_SET);
    uint8_t buf[256 * 8];
    uint32_t done = 0;
    while (done < frames) {
        uint32_t chunk = frames - done;
        if (chunk > 256u) chunk = 256u;
        size_t need = (size_t)chunk * bpf;
        if (fread(buf, 1, need, f) != need) break;
        for (uint32_t i = 0; i < chunk; i++) {
            float ch_val[2] = {0.0f, 0.0f};
            for (uint16_t c = 0; c < channels; c++) {
                const uint8_t *p = buf + (size_t)i * bpf + (size_t)c * (bits / 8);
                float v = 0.0f;
                if (audio_fmt == 1 && bits == 16) {
                    int16_t s = (int16_t)((uint16_t)p[0] | ((uint16_t)p[1] << 8));
                    v = (float)s / 32768.0f;
                } else if (audio_fmt == 1 && bits == 24) {
                    int32_t s = ((int32_t)p[0] << 8) | ((int32_t)p[1] << 16) | ((int32_t)(int8_t)p[2] << 24);
                    v = (float)(s >> 8) / 8388608.0f;
                } else if (audio_fmt == 3 && bits == 32) {
                    uint32_t u = rmx_read_le32(p);
                    memcpy(&v, &u, sizeof(v));
                    if (!isfinite(v)) v = 0.0f;
                }
                ch_val[c] = rmx_clampf(v, -1.0f, 1.0f);
            }
            if (channels == 1) ch_val[1] = ch_val[0];
            uint32_t idx = done + i;
            dst_l[idx] = ch_val[0];
            dst_r[idx] = ch_val[1];
        }
        done += chunk;
    }
    fclose(f);
    *out_frames = done;
    *out_rate = sample_rate;
    return done > 0 ? 0 : -1;
}

static inline void rmx_load_bank(struct rmx_ctrl *ctx, int bank) {
    if (!ctx || !ctx->shm) return;
    if (bank < 0) bank = 0;
    if (bank > 3) bank = 3;
    ctx->active_bank = bank;
    __atomic_store_n(&ctx->shm->active_bank, (uint32_t)bank, __ATOMIC_RELEASE);
    static const char *const slot_labels[SC_RMX_SAMPLE_SLOTS] = {"Kick", "Snare", "Clap", "Hi-Hat"};

    /* Safe subset: no audio consumer is installed. Never publish mutable PCM
     * into shared memory; a future RT implementation must add generation
     * publication and reader acknowledgement before enabling this path. */
    for (uint32_t s = 0; s < SC_RMX_SAMPLE_SLOTS; s++) {
        struct sc_rmx_sample_slot *slot = &ctx->shm->slots[s];
        __atomic_store_n(&slot->ready, 0u, __ATOMIC_RELEASE);
        slot->frames = 0;
        slot->sample_rate = 0;
        snprintf(ctx->sample_names[s], sizeof(ctx->sample_names[s]), "%s (DSP disabled)", slot_labels[s]);
    }
    ctx->dirty_bank = 0;
}

static inline void rmx_shm_init_defaults(struct sc_rmx_shm *s) {
    memset(s, 0, sizeof(*s));
    s->magic = SC_RMX_SHM_MAGIC;
    s->version = SC_RMX_SHM_VERSION;
    s->enabled = 0;
    s->connected = 0;
    s->bpm = 128.0f;
    s->band_knob[0] = 0.5f;
    s->band_knob[1] = 0.5f;
    s->band_knob[2] = 0.5f;
    s->scene_knob = 0.0f; /* 0 = OFF */
    s->scene_type = SC_RMX_SCENE_FILTER; /* EngineX Pioneer Filter */
    s->xpad_instrument = 0u; /* Kick */
    s->xpad_roll_div = SC_RMX_ROLL_OFF;
    s->source_input = 1u;
    s->source_xpad = 0u;
    s->subparam_time = 0.5f;
    s->subparam_res = 0.5f;
    s->sampler_pitch = 1.0f;
    s->sampler_level = 0.8f;
    s->quantize = 1;
}

static inline void rmx_ctrl_init(struct rmx_ctrl *ctx, struct sc_rmx_shm *shm,
                                 const char *conf_path, const char *bank_dir) {
    memset(ctx, 0, sizeof(*ctx));
    ctx->shm = shm;
    for (int i = 0; i < 8; i++) {
        ctx->knob_cc[i] = -1;
        ctx->pad_note[i] = -1;
        ctx->pad_cc[i] = -1;
    }
    ctx->knob_preset = 0u; /* Default: Mixxx LPD8 Auto (P1 CC 0-7 / P2-4 CC 1-8 / MK2 CC 70-77) */
    snprintf(ctx->conf_path, sizeof(ctx->conf_path), "%s", conf_path ? conf_path : RMX_DEFAULT_CONF_PATH);
    snprintf(ctx->bank_dir, sizeof(ctx->bank_dir), "%s", bank_dir ? bank_dir : RMX_DEFAULT_BANK_DIR);
    snprintf(ctx->device_name, sizeof(ctx->device_name), "Waiting for Akai LPD8");
    snprintf(ctx->clock_source, sizeof(ctx->clock_source), "internal");
    snprintf(ctx->last_event, sizeof(ctx->last_event), "Ready");
    snprintf(ctx->last_midi, sizeof(ctx->last_midi), "None");
    rmx_shm_init_defaults(shm);
    rmx_load_bank(ctx, 0);
}

static inline void rmx_update_leds(struct rmx_ctrl *ctx) {
    if (!ctx || !ctx->shm) return;
    struct sc_rmx_shm *s = ctx->shm;
    /* Bottom Pads 1..4 light up for active latched Roll division (1/2, 1/4, 1/8, 1/16) or Overdub playhead */
    for (int i = 0; i < 4; i++) {
        uint8_t on = (ctx->latched_roll == (uint32_t)(i + 2)) ? 127 : 0;
        if (s->overdub_on && (s->overdub_step / 4) == (uint32_t)i) on = 127;
        ctx->pad_led[i] = on;
    }
    /* Top Pads 5..8 light up for currently selected Sample (Kick, Snare, Clap, Hi-Hat) */
    for (int i = 0; i < 4; i++) {
        ctx->pad_led[4 + i] = (s->xpad_instrument == (uint32_t)i) ? 127 : 0;
    }
    ctx->dirty_leds = 1;
}

/* Executes selector pad action (CC Pad 0..7) */
static inline void rmx_exec_selector(struct rmx_ctrl *ctx, int pad_idx, int is_long, uint64_t now_ms) {
    if (!ctx || !ctx->shm || pad_idx < 0 || pad_idx > 7) return;
    struct sc_rmx_shm *s = ctx->shm;
    switch (pad_idx) {
    case 0: /* CC Pad 1: Overdub Toggle / Clear */
        if (is_long) {
            __atomic_add_fetch(&s->overdub_clear_seq, 1u, __ATOMIC_RELEASE);
            snprintf(ctx->last_event, sizeof(ctx->last_event), "Overdub Loop Cleared");
        } else {
            s->overdub_on = s->overdub_on ? 0u : 1u;
            snprintf(ctx->last_event, sizeof(ctx->last_event), "Overdub %s", s->overdub_on ? "ON" : "OFF");
        }
        break;
    case 1: /* CC Pad 2: Toggle FX Source Input */
        s->source_input = s->source_input ? 0u : 1u;
        snprintf(ctx->last_event, sizeof(ctx->last_event), "FX Source Input: %s", s->source_input ? "ON" : "OFF");
        break;
    case 2: /* CC Pad 3: Toggle FX Source X-Pad */
        s->source_xpad = s->source_xpad ? 0u : 1u;
        snprintf(ctx->last_event, sizeof(ctx->last_event), "FX Source X-Pad: %s", s->source_xpad ? "ON" : "OFF");
        break;
    case 3: /* CC Pad 4: Tap Tempo / Quantize */
        if (is_long) {
            s->quantize = s->quantize ? 0u : 1u;
            ctx->manual_bpm_override = 0;
            snprintf(ctx->last_event, sizeof(ctx->last_event), "Quantize %s (Auto BPM)", s->quantize ? "ON" : "OFF");
        } else {
            if (ctx->tap_count > 0 && (now_ms - ctx->tap_times_ms[(ctx->tap_count - 1) & 3]) > 2000ULL) {
                ctx->tap_count = 0;
            }
            ctx->tap_times_ms[ctx->tap_count & 3] = now_ms;
            ctx->tap_count++;
            if (ctx->tap_count >= 2) {
                int n = ctx->tap_count < 4 ? ctx->tap_count : 4;
                uint64_t oldest = ctx->tap_times_ms[(ctx->tap_count - n) & 3];
                uint64_t span = now_ms - oldest;
                if (span > 250ULL) {
                    float bpm = (float)(n - 1) * 60000.0f / (float)span;
                    if (bpm >= 50.0f && bpm <= 220.0f) {
                        s->bpm = bpm;
                        ctx->manual_bpm_override = 1;
                        ctx->manual_bpm_until_ms = now_ms + 8000ULL;
                    }
                }
            }
            s->beat_phase = 0.0f;
            __atomic_add_fetch(&s->beat_seq, 1u, __ATOMIC_RELEASE);
            snprintf(ctx->last_event, sizeof(ctx->last_event), "TAP %.1f BPM", s->bpm);
        }
        break;
    case 4: /* CC Pad 5: Cycle Bank 1..4 */
        rmx_load_bank(ctx, (ctx->active_bank + 1) & 3);
        snprintf(ctx->last_event, sizeof(ctx->last_event), "Bank %d", ctx->active_bank + 1);
        break;
    case 5: /* CC Pad 6: Prev EngineX Pioneer FX */
        s->scene_type = (s->scene_type == 0u) ? (SC_RMX_SCENE_COUNT - 1u) : (s->scene_type - 1u);
        snprintf(ctx->last_event, sizeof(ctx->last_event), "Scene FX -> #%u", s->scene_type);
        break;
    case 6: /* CC Pad 7: Next EngineX Pioneer FX */
        s->scene_type = (s->scene_type + 1u) % SC_RMX_SCENE_COUNT;
        snprintf(ctx->last_event, sizeof(ctx->last_event), "Scene FX -> #%u", s->scene_type);
        break;
    case 7: /* CC Pad 8: Stop Latched Roll */
        ctx->latched_roll = 0u;
        s->xpad_roll_div = 0u;
        snprintf(ctx->last_event, sizeof(ctx->last_event), "X-Pad Roll OFF");
        break;
    }
    ctx->dirty_conf = 1;
    rmx_update_leds(ctx);
}

static inline void rmx_recompute_xpad_roll(struct rmx_ctrl *ctx) {
    struct sc_rmx_shm *s = ctx->shm;
    s->xpad_roll_div = ctx->latched_roll;
}

static inline void rmx_fxstation_pad(struct rmx_ctrl *ctx, int pad, int vel, int pressed,
                                     int is_prog_chg, uint64_t now_ms) {
    struct sc_rmx_shm *s = ctx->shm;
    if (pad < 0 || pad > 7) return;
    if (pad >= 4) {
        int inst = pad - 4;
        if (!pressed) return;
        /* Top pads 5..8: select instrument + fire clean velocity hit (keeps any active bottom roll running with new sound!) */
        s->xpad_instrument = (uint32_t)inst;
        float vgain = is_prog_chg ? 1.0f : (0.5f + 0.5f * ((float)vel / 127.0f));
        s->trig_vel[inst] = rmx_clampf(vgain, 0.1f, 1.0f);
        __atomic_add_fetch(&s->trig_seq[inst], 1u, __ATOMIC_RELEASE);
        snprintf(ctx->last_event, sizeof(ctx->last_event), "Sample -> %s%s",
                 ctx->sample_names[inst], ctx->latched_roll ? " (Roll)" : "");
        rmx_update_leds(ctx);
        return;
    }

    /* Bottom pads 1..4 (1/2, 1/4, 1/8, 1/16): latch ON on press, toggle OFF if same pad pressed again, switch speed if another pad pressed */
    if (!pressed) return;
    if (!is_prog_chg && ctx->bot_pad_down_ms[pad] > 0 && now_ms > ctx->bot_pad_down_ms[pad] &&
        (now_ms - ctx->bot_pad_down_ms[pad]) < 25ULL) {
        return; /* hardware contact bounce guard */
    }
    ctx->bot_pad_down_ms[pad] = now_ms;

    uint32_t roll = (uint32_t)(pad + 2);
    uint32_t stop = (ctx->latched_roll == roll);
    ctx->latched_roll = stop ? 0u : roll;
    rmx_recompute_xpad_roll(ctx);
    snprintf(ctx->last_event, sizeof(ctx->last_event), "Roll 1/%u %s (%s)",
             1u << (roll - 1u), stop ? "OFF" : "ON", ctx->sample_names[s->xpad_instrument & 3u]);
    rmx_update_leds(ctx);
}

static inline void rmx_apply_knob(struct rmx_ctrl *ctx, int k, int val) {
    struct sc_rmx_shm *s = ctx->shm;
    float norm = rmx_clampf((float)val / 127.0f, 0.0f, 1.0f);
    static const char *const st_names[SC_RMX_SCENE_COUNT] = {
        "Filter", "Echo (BPM)", "Dub Echo", "Spiral", "Pitch Echo", "Space", "Slip Roll", "Jet Flanger"
    };
    switch (k) {
    case 0:
        s->scene_knob = (val == 0) ? 0.0f : norm;
        snprintf(ctx->last_event, sizeof(ctx->last_event), "Scene %s %d%%",
                 st_names[s->scene_type % SC_RMX_SCENE_COUNT], (int)(s->scene_knob * 100.0f));
        break;
    case 1:
        s->subparam_time = norm;
        snprintf(ctx->last_event, sizeof(ctx->last_event), "Scene Time: %d%%", (int)(norm * 100.0f));
        break;
    case 2:
        s->subparam_res = norm;
        snprintf(ctx->last_event, sizeof(ctx->last_event), "Scene Param: %d%%", (int)(norm * 100.0f));
        break;
    case 3: {
        int st = (val * (int)SC_RMX_SCENE_COUNT) / 128;
        if (st < 0) st = 0;
        if (st >= (int)SC_RMX_SCENE_COUNT) st = (int)SC_RMX_SCENE_COUNT - 1;
        s->scene_type = (uint32_t)st;
        snprintf(ctx->last_event, sizeof(ctx->last_event), "Scene FX -> %s", st_names[st]);
        break;
    }
    case 4: case 5: case 6: {
        static const char *const bnames[3] = {"LOW", "MID", "HIGH"};
        int dead = (val >= 62 && val <= 66);
        s->band_knob[k - 4] = dead ? 0.5f : norm;
        snprintf(ctx->last_event, sizeof(ctx->last_event), "Isolator %s: %.0f%%",
                 bnames[k - 4], (s->band_knob[k - 4] - 0.5f) * 200.0f);
        break;
    }
    case 7:
        s->sampler_level = norm;
        snprintf(ctx->last_event, sizeof(ctx->last_event), "X-Pad Vol: %d%%", (int)(norm * 100.0f));
        break;
    default: break;
    }
}

static inline void rmx_tick_long_presses(struct rmx_ctrl *ctx, uint64_t now_ms) {
    if (!ctx || !ctx->shm) return;
    if (ctx->learn_kind != RMX_LEARN_NONE && ctx->learn_expires_ms > 0 && now_ms > ctx->learn_expires_ms) {
        ctx->learn_kind = RMX_LEARN_NONE;
    }
    if (ctx->manual_bpm_override && now_ms > ctx->manual_bpm_until_ms) {
        ctx->manual_bpm_override = 0;
    }
    for (int i = 0; i < 8; i++) {
        if (ctx->cc_pad_held[i] && !ctx->cc_pad_long_fired[i] &&
            (now_ms - ctx->cc_pad_down_ms[i]) >= 650ULL) {
            ctx->cc_pad_long_fired[i] = 1;
            rmx_exec_selector(ctx, i, 1, now_ms);
        }
    }
}

static inline void rmx_on_usb_disconnect(struct rmx_ctrl *ctx) {
    if (!ctx || !ctx->shm) return;
    ctx->midi_connected = 0;
    ctx->midi_client_id = -1;
    ctx->midi_port_id = -1;
    snprintf(ctx->device_name, sizeof(ctx->device_name), "Waiting for Akai LPD8");
    ctx->shm->xpad_roll_div = 0;
    __atomic_store_n(&ctx->shm->connected, 0u, __ATOMIC_RELEASE);
    ctx->latched_roll = 0;
    memset(ctx->cc_pad_held, 0, sizeof(ctx->cc_pad_held));
    memset(ctx->cc_pad_long_fired, 0, sizeof(ctx->cc_pad_long_fired));
    snprintf(ctx->last_event, sizeof(ctx->last_event), "LPD8 disconnected (holds cleared)");
}

/* Processes a decoded MIDI event with MIDI channel (ch: 0..15, kind: 0=NoteOn, 1=NoteOff, 2=CC, 3=ProgChg). */
static inline void rmx_process_midi_msg_ch(struct rmx_ctrl *ctx, int ch, int kind, int num, int val, uint64_t now_ms) {
    if (!ctx || !ctx->shm) return;
    struct sc_rmx_shm *s = ctx->shm;
    __atomic_store_n(&s->connected, 1u, __ATOMIC_RELEASE);

    if (kind == 0 || kind == 1)
        snprintf(ctx->last_midi, sizeof(ctx->last_midi), "Ch%d Note %d (vel %d)", ch + 1, num, val);
    else if (kind == 2)
        snprintf(ctx->last_midi, sizeof(ctx->last_midi), "Ch%d CC %d = %d", ch + 1, num, val);
    else if (kind == 3)
        snprintf(ctx->last_midi, sizeof(ctx->last_midi), "Ch%d PROG %d", ch + 1, num + 1);

    /* MIDI Learn intercept */
    if (ctx->learn_kind != RMX_LEARN_NONE) {
        int idx = ctx->learn_idx & 7;
        if (ctx->learn_kind == RMX_LEARN_KNOB && kind == 2) {
            ctx->knob_cc[idx] = num;
            ctx->learn_kind = RMX_LEARN_NONE;
            ctx->dirty_conf = 1;
            snprintf(ctx->last_event, sizeof(ctx->last_event), "Learned K%d <- CC %d", idx + 1, num);
            return;
        }
        if (ctx->learn_kind == RMX_LEARN_PAD_NOTE && kind == 0 && val > 0) {
            ctx->pad_note[idx] = num;
            ctx->learn_kind = RMX_LEARN_NONE;
            ctx->dirty_conf = 1;
            snprintf(ctx->last_event, sizeof(ctx->last_event), "Learned PAD%d <- Note %d", idx + 1, num);
            return;
        }
        if (ctx->learn_kind == RMX_LEARN_PAD_CC && kind == 2 && val > 0) {
            ctx->pad_cc[idx] = num;
            ctx->learn_kind = RMX_LEARN_NONE;
            ctx->dirty_conf = 1;
            snprintf(ctx->last_event, sizeof(ctx->last_event), "Learned CC-PAD%d <- CC %d", idx + 1, num);
            return;
        }
    }

    if (kind == 3) {
        if (num >= 0 && num <= 7) {
            rmx_fxstation_pad(ctx, num, 127, 1, 1, now_ms);
        }
        return;
    }

    if (kind == 0 || kind == 1) {
        int down = (kind == 0 && val > 0);
        int pad = -1;
        for (int i = 0; i < 8; i++) {
            if (ctx->pad_note[i] == num) { pad = i; break; }
        }
        if (pad < 0) {
            /* Exact LPD8 MK1 4-program note table from Akai-FX-Station-scripts.js */
            static const int lpd8_notes[4][8] = {
                {36, 37, 38, 39, 40, 41, 42, 43},
                {35, 36, 42, 39, 37, 38, 46, 44},
                {60, 62, 64, 65, 67, 69, 71, 72},
                {36, 38, 40, 41, 43, 45, 47, 48}
            };
            int row = (ch >= 0 && ch < 4) ? ch : 0;
            for (int i = 0; i < 8; i++) {
                if (lpd8_notes[row][i] == num && ctx->pad_note[i] < 0) { pad = i; break; }
            }
            if (pad < 0 && num >= 36 && num <= 43 && ctx->pad_note[num - 36] < 0) {
                pad = num - 36;
            }
        }
        if (pad >= 0) {
            rmx_fxstation_pad(ctx, pad, val, down, 0, now_ms);
        } else if (down) {
            snprintf(ctx->last_event, sizeof(ctx->last_event), "Note %d vel %d", num, val);
        }
        return;
    }

    if (kind == 2) {
        /* 1) Learned knobs first, then preset mapping:
         * preset 0 = Mixxx Auto (Ch1 P1 CC 0..7, Ch2-4 P2-4 CC 1..8, MK2 CC 70..77)
         * preset 1 = CC 1..8 fijo (or CC 70..77)
         * preset 2 = 7 Knobs sin K1 (CC 1..7 on K2..K8 -> Scene, P1, P2, Iso L/M/H, X-Pad Vol) */
        int knob = -1;
        for (int i = 0; i < 8; i++) {
            if (ctx->knob_cc[i] == num) { knob = i; break; }
        }
        if (knob < 0) {
            if (ctx->knob_preset == 2) {
                static const int k7_map[7] = {0, 1, 2, 4, 5, 6, 7};
                if (num >= 1 && num <= 7) {
                    int tk = k7_map[num - 1];
                    if (ctx->knob_cc[tk] < 0) knob = tk;
                } else if (num == 0 && ctx->knob_cc[3] < 0) {
                    knob = 3; /* If K1 wakes up on CC 0, use it for Scene Type */
                }
            } else if (ctx->knob_preset == 1) {
                if (num >= 1 && num <= 8 && ctx->knob_cc[num - 1] < 0) knob = num - 1;
                else if (num >= 70 && num <= 77 && ctx->knob_cc[num - 70] < 0) knob = num - 70;
            } else {
                if (ch == 0 && num >= 0 && num <= 7 && ctx->knob_cc[num] < 0) knob = num;
                else if (ch != 0 && num >= 1 && num <= 8 && ctx->knob_cc[num - 1] < 0) knob = num - 1;
                else if (num >= 70 && num <= 77 && ctx->knob_cc[num - 70] < 0) knob = num - 70;
            }
        }
        if (knob >= 0) {
            rmx_apply_knob(ctx, knob, val);
            return;
        }

        /* 2) Check CC selector pads: learned first, then MK1 (12..19 / 20..27) or MK2 (36..43) */
        int cpad = -1;
        for (int i = 0; i < 8; i++) {
            if (ctx->pad_cc[i] == num) { cpad = i; break; }
        }
        if (cpad < 0) {
            int cand = -1;
            if (num >= 12 && num <= 19) cand = num - 12;
            else if (num >= 20 && num <= 27) cand = num - 20;
            else if (num >= 36 && num <= 43) cand = num - 36;
            if (cand >= 0 && ctx->pad_cc[cand] < 0) cpad = cand;
        }
        if (cpad >= 0) {
            if (val > 0) {
                if (!ctx->cc_pad_held[cpad]) {
                    ctx->cc_pad_held[cpad] = 1;
                    ctx->cc_pad_long_fired[cpad] = 0;
                    ctx->cc_pad_down_ms[cpad] = now_ms;
                }
            } else {
                if (ctx->cc_pad_held[cpad] && !ctx->cc_pad_long_fired[cpad]) {
                    rmx_exec_selector(ctx, cpad, 0, now_ms);
                }
                ctx->cc_pad_held[cpad] = 0;
                ctx->cc_pad_long_fired[cpad] = 0;
            }
        }
    }
}

static inline void rmx_process_midi_msg(struct rmx_ctrl *ctx, int kind, int num, int val, uint64_t now_ms) {
    rmx_process_midi_msg_ch(ctx, 0, kind, num, val, now_ms);
}

/* Simple deterministic JSON persistence for /data/enginex/rmx/config.json */
static inline int rmx_config_save(const struct rmx_ctrl *ctx) {
    if (!ctx || !ctx->shm || !ctx->conf_path[0]) return -1;
    char tmp[320];
    snprintf(tmp, sizeof(tmp), "%s.tmp", ctx->conf_path);
    FILE *f = fopen(tmp, "w");
    if (!f) return -1;
    const struct sc_rmx_shm *s = ctx->shm;
    fprintf(f,
            "{\n"
            "  \"enabled\": %u,\n"
            "  \"knob_preset\": %u,\n"
            "  \"scene_type\": %u,\n"
            "  \"xpad_instrument\": %u,\n"
            "  \"source_input\": %u,\n"
            "  \"source_xpad\": %u,\n"
            "  \"active_bank\": %d,\n"
            "  \"quantize\": %u,\n"
            "  \"knob_cc\": [%d,%d,%d,%d,%d,%d,%d,%d],\n"
            "  \"pad_note\": [%d,%d,%d,%d,%d,%d,%d,%d],\n"
            "  \"pad_cc\": [%d,%d,%d,%d,%d,%d,%d,%d]\n"
            "}\n",
            s->enabled, ctx->knob_preset,
            s->scene_type, s->xpad_instrument, s->source_input, s->source_xpad,
            ctx->active_bank, s->quantize,
            ctx->knob_cc[0], ctx->knob_cc[1], ctx->knob_cc[2], ctx->knob_cc[3],
            ctx->knob_cc[4], ctx->knob_cc[5], ctx->knob_cc[6], ctx->knob_cc[7],
            ctx->pad_note[0], ctx->pad_note[1], ctx->pad_note[2], ctx->pad_note[3],
            ctx->pad_note[4], ctx->pad_note[5], ctx->pad_note[6], ctx->pad_note[7],
            ctx->pad_cc[0], ctx->pad_cc[1], ctx->pad_cc[2], ctx->pad_cc[3],
            ctx->pad_cc[4], ctx->pad_cc[5], ctx->pad_cc[6], ctx->pad_cc[7]);
    fclose(f);
    if (rename(tmp, ctx->conf_path) != 0) {
        remove(tmp);
        return -1;
    }
    return 0;
}

static inline int rmx_parse_int_field(const char *buf, const char *key, int *out) {
    char pat[64];
    snprintf(pat, sizeof(pat), "\"%s\"", key);
    const char *p = strstr(buf, pat);
    if (!p) return -1;
    p = strchr(p + strlen(pat), ':');
    if (!p) return -1;
    *out = atoi(p + 1);
    return 0;
}

static inline int rmx_parse_int_array8(const char *buf, const char *key, int out[8]) {
    char pat[64];
    snprintf(pat, sizeof(pat), "\"%s\"", key);
    const char *p = strstr(buf, pat);
    if (!p) return -1;
    p = strchr(p + strlen(pat), '[');
    if (!p) return -1;
    p++;
    for (int i = 0; i < 8; i++) {
        while (*p && (*p == ' ' || *p == ',' || *p == '\n' || *p == '\r' || *p == '\t')) p++;
        if (!*p || *p == ']') return -1;
        char *end = NULL;
        out[i] = (int)strtol(p, &end, 10);
        if (end == p) return -1;
        p = end;
    }
    return 0;
}

static inline int rmx_config_load(struct rmx_ctrl *ctx) {
    if (!ctx || !ctx->shm || !ctx->conf_path[0]) return -1;
    FILE *f = fopen(ctx->conf_path, "r");
    if (!f) return -1;
    char buf[4096];
    size_t n = fread(buf, 1, sizeof(buf) - 1, f);
    fclose(f);
    buf[n] = '\0';

    int v = 0;
    struct sc_rmx_shm *s = ctx->shm;
    if (rmx_parse_int_field(buf, "enabled", &v) == 0) s->enabled = (v != 0) ? 1u : 0u;
    if (rmx_parse_int_field(buf, "knob_preset", &v) == 0 && v >= 0 && v <= 2) ctx->knob_preset = (uint32_t)v;
    if (rmx_parse_int_field(buf, "scene_type", &v) == 0 && v >= 0 && v < (int)SC_RMX_SCENE_COUNT) s->scene_type = (uint32_t)v;
    if (rmx_parse_int_field(buf, "xpad_instrument", &v) == 0 && v >= 0 && v < 4) s->xpad_instrument = (uint32_t)v;
    if (rmx_parse_int_field(buf, "source_input", &v) == 0) s->source_input = v ? 1u : 0u;
    if (rmx_parse_int_field(buf, "source_xpad", &v) == 0) s->source_xpad = v ? 1u : 0u;
    if (rmx_parse_int_field(buf, "active_bank", &v) == 0 && v >= 0 && v <= 3) rmx_load_bank(ctx, v);
    if (rmx_parse_int_field(buf, "quantize", &v) == 0) s->quantize = (v != 0) ? 1u : 0u;
    rmx_parse_int_array8(buf, "knob_cc", ctx->knob_cc);
    rmx_parse_int_array8(buf, "pad_note", ctx->pad_note);
    rmx_parse_int_array8(buf, "pad_cc", ctx->pad_cc);
    return 0;
}

/* Parses /v1/enginex/clock JSON array/object to extract Main/Playing deck BPM & beat phase.
 * Returns 1 if valid BPM found, 0 otherwise; optionally reports whether deck is actively playing. */
static inline int rmx_parse_clock_json_ex(const char *json, float *out_bpm, float *out_phase,
                                          int *out_playing, char *out_src, size_t src_cap) {
    if (!json || !out_bpm || !out_phase) return 0;
    const char *p = json;
    int best_score = -1;
    int best_playing = 0;
    float best_bpm = 0.0f, best_phase = 0.0f;
    char best_src[32] = "internal";

    while ((p = strchr(p, '{')) != NULL) {
        const char *end = strchr(p, '}');
        if (!end) break;
        /* Skip outer wrapper braces (e.g. {"clockApi":true,"decks":[{...}]}) to isolate each deck object */
        const char *inner = strchr(p + 1, '{');
        if (inner && inner < end) {
            p = inner;
        }
        size_t len = (size_t)(end - p + 1);
        char obj[1024];
        if (len >= sizeof(obj)) len = sizeof(obj) - 1;
        memcpy(obj, p, len);
        obj[len] = '\0';

        int stale = (strstr(obj, "\"stale\":true") != NULL);
        int playing = (strstr(obj, "\"playing\":true") != NULL);
        int master = (strstr(obj, "\"master\":true") != NULL);
        int lead = (strstr(obj, "\"lead\":true") != NULL);

        double cur_bpm = 0.0, base_bpm = 0.0, pitch = 0.0, beat = 0.0;
        const char *f;
        if ((f = strstr(obj, "\"currentBpm\":")) != NULL) cur_bpm = atof(f + 13);
        if ((f = strstr(obj, "\"bpm\":")) != NULL) base_bpm = atof(f + 6);
        if ((f = strstr(obj, "\"pitch\":")) != NULL) pitch = atof(f + 8);
        if ((f = strstr(obj, "\"beat\":")) != NULL) beat = atof(f + 7);

        double eff = (cur_bpm > 10.0) ? cur_bpm : (base_bpm > 10.0 ? base_bpm * (1.0 + pitch / 100.0) : 0.0);
        if (!stale && eff >= 40.0 && eff <= 240.0) {
            int src_rank = 1;
            char src_buf[32] = "prolink";
            if (strstr(obj, "\"source\":\"local\"")) { src_rank = 3; snprintf(src_buf, sizeof(src_buf), "local"); }
            else if (strstr(obj, "\"source\":\"peer\"")) { src_rank = 2; snprintf(src_buf, sizeof(src_buf), "peer"); }

            /* Priority: actively playing Main deck > Master/Lead idle deck > Local > Peer > ProLink */
            int score = src_rank + ((master || lead) ? 500 : 0) + (playing ? 2000 : 0);
            if (score > best_score) {
                best_score = score;
                best_playing = playing;
                best_bpm = (float)eff;
                double frac = beat - floor(beat);
                if (frac < 0.0) frac += 1.0;
                best_phase = (float)frac;
                snprintf(best_src, sizeof(best_src), "%s", src_buf);
            }
        }
        p = end + 1;
    }

    if (best_score >= 0) {
        *out_bpm = best_bpm;
        *out_phase = best_phase;
        if (out_playing) *out_playing = best_playing;
        if (out_src && src_cap > 0) snprintf(out_src, src_cap, "%s", best_src);
        return 1;
    }
    return 0;
}

static inline int rmx_parse_clock_json(const char *json, float *out_bpm, float *out_phase, char *out_src, size_t src_cap) {
    return rmx_parse_clock_json_ex(json, out_bpm, out_phase, NULL, out_src, src_cap);
}

static inline size_t rmx_format_state_json(const struct rmx_ctrl *ctx, char *out, size_t cap) {
    if (!ctx || !ctx->shm || !out || cap == 0) return 0u;
    const struct sc_rmx_shm *s = ctx->shm;
    char esc_dev[160], esc_clk[80], esc_evt[160], esc_midi[160], esc_smp[SC_RMX_SAMPLE_SLOTS][112];
    int n = snprintf(
        out, cap,
        "{"
        "\"enabled\":%u,"
        "\"connected\":%u,"
        "\"midiConnected\":%d,"
        "\"deviceName\":\"%s\","
        "\"clockSource\":\"%s\","
        "\"lastEvent\":\"%s\","
        "\"lastMidi\":\"%s\","
        "\"knobPreset\":%u,"
        "\"knobCc\":[%d,%d,%d,%d,%d,%d,%d,%d],"
        "\"bpm\":%.2f,"
        "\"beatPhase\":%.3f,"
        "\"mainPlaying\":%d,"
        "\"activeBank\":%d,"
        "\"samples\":[\"%s\",\"%s\",\"%s\",\"%s\"],"
        "\"bandKnob\":[%.3f,%.3f,%.3f],"
        "\"sceneKnob\":%.3f,"
        "\"sceneType\":%u,"
        "\"subparamTime\":%.3f,"
        "\"subparamRes\":%.3f,"
        "\"sourceInput\":%u,"
        "\"sourceXPad\":%u,"
        "\"xpadInstrument\":%u,"
        "\"xpadRollDiv\":%u,"
        "\"samplerPitch\":%.3f,"
        "\"samplerLevel\":%.3f,"
        "\"overdubOn\":%u,"
        "\"quantize\":%u,"
        "\"overdubStep\":%u,"
        "\"overdubCount\":%u,"
        "\"dspRate\":%u,"
        "\"activeScene\":%u,"
        "\"inPeak\":%.3f,"
        "\"outPeak\":%.3f,"
        "\"learnKind\":%d,"
        "\"learnIdx\":%d"
        "}",
        s->enabled, s->connected, ctx->midi_connected,
        rmx_json_escape(ctx->device_name, esc_dev, sizeof(esc_dev)),
        rmx_json_escape(ctx->clock_source, esc_clk, sizeof(esc_clk)),
        rmx_json_escape(ctx->last_event, esc_evt, sizeof(esc_evt)),
        rmx_json_escape(ctx->last_midi, esc_midi, sizeof(esc_midi)),
        ctx->knob_preset,
        ctx->knob_cc[0], ctx->knob_cc[1], ctx->knob_cc[2], ctx->knob_cc[3],
        ctx->knob_cc[4], ctx->knob_cc[5], ctx->knob_cc[6], ctx->knob_cc[7],
        s->bpm, s->beat_phase, ctx->main_playing, ctx->active_bank + 1,
        rmx_json_escape(ctx->sample_names[0], esc_smp[0], sizeof(esc_smp[0])),
        rmx_json_escape(ctx->sample_names[1], esc_smp[1], sizeof(esc_smp[1])),
        rmx_json_escape(ctx->sample_names[2], esc_smp[2], sizeof(esc_smp[2])),
        rmx_json_escape(ctx->sample_names[3], esc_smp[3], sizeof(esc_smp[3])),
        s->band_knob[0], s->band_knob[1], s->band_knob[2],
        s->scene_knob, s->scene_type, s->subparam_time, s->subparam_res,
        s->source_input, s->source_xpad,
        s->xpad_instrument, s->xpad_roll_div,
        s->sampler_pitch, s->sampler_level,
        s->overdub_on, s->quantize,
        s->overdub_step, s->overdub_count, s->dsp_rate, s->active_scene,
        s->peak_in, s->peak_out,
        ctx->learn_kind, ctx->learn_idx);
    if (n <= 0) return 0u;
    return (size_t)n >= cap ? cap - 1u : (size_t)n;
}

#endif /* ENGINEX_RMXD_CORE_H */
