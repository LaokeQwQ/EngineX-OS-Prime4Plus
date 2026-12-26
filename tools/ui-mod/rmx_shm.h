/* EngineX OS - Real-time RMX FX & Sampler Shared Memory Interface (v4: EngineX Pioneer FX + 3-Band EQ + X-Pad).
 *
 * Lock-free, zero-syscall, zero-allocation bridge between enginex-rmxd
 * (ALSA Sequencer LPD8 daemon + BPM sync + WAV loader + Web Studio UI) and Engine's audio
 * callback in engine_ui_hook.c (#237 RT-safe).
 */
#ifndef SC_RMX_SHM_H
#define SC_RMX_SHM_H

#include <stdint.h>

#define SC_RMX_SHM_NAME "/enginex_rmx"
#define SC_RMX_SHM_PATH "/dev/shm/enginex_rmx"
#define SC_RMX_SHM_MAGIC 0x524d5831u /* "RMX1" */
#define SC_RMX_SHM_VERSION 4u

#define SC_RMX_SAMPLE_SLOTS 4u
#define SC_RMX_SAMPLE_MAX_FRAMES 65536u /* ~1.36 s @ 48 kHz per percussive slot */

/* 7 built-in EngineX Pioneer FX (pioneer_fx.h SC_PFX_*) + dedicated RMX BPM-Synced Echo */
enum sc_rmx_scene_pfx {
    SC_RMX_SCENE_FILTER = 0,     /* SC_PFX_FILTER: Resonant 24dB LPF/HPF */
    SC_RMX_SCENE_ECHO = 1,       /* RMX BPM-Synced Stereo Echo (dedicated RT-safe delay) */
    SC_RMX_SCENE_DUB_ECHO = 2,   /* SC_PFX_DUB_ECHO: Resonant Band-Pass + Tape Echo */
    SC_RMX_SCENE_SPIRAL = 3,     /* SC_PFX_SPIRAL: Pitch-Rising Spiral Delay */
    SC_RMX_SCENE_PITCH_ECHO = 4, /* SC_PFX_PITCH_ECHO: Harmonic Octave/Fifth Echo */
    SC_RMX_SCENE_SPACE = 5,      /* SC_PFX_SPACE: 3-Stage Allpass Reverb */
    SC_RMX_SCENE_SLIP_ROLL = 6,  /* SC_PFX_SLIP_ROLL: Rhythmic Beat-Slice Loop Roll */
    SC_RMX_SCENE_FLANGER = 7,    /* SC_PFX_FLANGER: Swept Jet Flanger */
    SC_RMX_SCENE_COUNT = 8
};

/* X-Pad Beat Roll subdivisions (used when bottom pad latches 1/2 .. 1/16) */
enum sc_rmx_roll_div {
    SC_RMX_ROLL_OFF = 0,
    SC_RMX_ROLL_1_1 = 1,
    SC_RMX_ROLL_1_2 = 2,
    SC_RMX_ROLL_1_4 = 3,
    SC_RMX_ROLL_1_8 = 4,
    SC_RMX_ROLL_1_16 = 5,
    SC_RMX_ROLL_DIV_COUNT
};

struct sc_rmx_sample_slot {
    uint32_t ready;       /* 1 when PCM is valid and safe to read */
    uint32_t sample_rate; /* e.g. 44100 or 48000 */
    uint32_t frames;      /* <= SC_RMX_SAMPLE_MAX_FRAMES */
    float l[SC_RMX_SAMPLE_MAX_FRAMES];
    float r[SC_RMX_SAMPLE_MAX_FRAMES];
};

struct sc_rmx_shm {
    uint32_t magic;
    uint32_t version;
    uint32_t connected; /* 1 while daemon is active */
    uint32_t enabled;   /* 1 when master processing is enabled */
    uint32_t seq;

    /* Tempo & Grid Sync */
    float bpm;           /* 40.0 .. 240.0 */
    float beat_phase;    /* 0.0 .. 1.0 within current beat at sync instant */
    uint32_t beat_seq;
    uint32_t quantize;

    /* Scene FX: K1 Amount/Wet (0=OFF), K2 Time/Freq, K3 Param/Res, K4 Selector (0..6 -> SC_PFX_*) */
    uint32_t scene_type;      /* enum sc_rmx_scene_pfx (0..6) */
    float scene_knob;         /* K1: 0.0 (OFF) .. 1.0 (MAX) */
    float subparam_time;      /* K2: 0.0 .. 1.0 */
    float subparam_res;       /* K3: 0.0 .. 1.0 */
    uint32_t source_input;    /* 1 = Scene & Isolator process main mix */
    uint32_t source_xpad;     /* 1 = Scene & Isolator also process X-Pad */

    /* Clean 3-Band EQ Isolator (300Hz / 3kHz): K5 Low, K6 Mid, K7 High */
    float band_knob[3];       /* 0.0 (kill -inf) .. 0.5 (flat 0dB) .. 1.0 (boost +6dB) */

    /* X-Pad Micro-Sampler + Latched Beat Roll + Overdub (PAD 1..8, K8 Vol) */
    uint32_t xpad_instrument; /* 0=Kick, 1=Snare, 2=Clap, 3=Hi-Hat */
    uint32_t xpad_roll_div;   /* 0=OFF, 2=1/2, 3=1/4, 4=1/8, 5=1/16 */
    float sampler_pitch;      /* 0.5f .. 2.0f (1.0f = normal) */
    float sampler_level;      /* K8: 0.0f .. 1.5f */
    uint32_t active_bank;     /* 0..3 */
    uint32_t overdub_on;      /* 1 = record & loop 1-bar pattern */
    uint32_t overdub_clear_seq;
    uint32_t trig_seq[SC_RMX_SAMPLE_SLOTS];
    float trig_vel[SC_RMX_SAMPLE_SLOTS]; /* 0.0 .. 1.0 */

    /* Telemetry back to daemon / Web / QML HUD */
    float peak_in;
    float peak_out;
    uint32_t active_scene;    /* active SC_PFX_* mode, or 0 if wet==0 */
    uint32_t overdub_step;    /* 0..15 */
    uint32_t overdub_count;
    uint32_t dsp_rate;        /* active DSP rate observed in callback (e.g. 44100/48000) */

    struct sc_rmx_sample_slot slots[SC_RMX_SAMPLE_SLOTS];
};

#endif /* SC_RMX_SHM_H */
