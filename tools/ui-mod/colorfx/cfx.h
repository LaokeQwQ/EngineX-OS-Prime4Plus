/* ColorFX processors: the portable interface.
 *
 * C99, header-only, planar float32. No allocation, no lock, no I/O, no libm and no dependency on Engine or any UI:
 * the Engine hook (tools/ui-mod/engine_ui_hook.c) is the only Engine-facing glue and calls this module through
 * struct cfx_processor. The same headers build into the offline harness (colorfx/cfx_render.c) and the unit tests.
 *
 * Contract of every processor (the tests in cfx_test.h hold each effect to it):
 *
 *   prepare(rate, max_block, channels)  Fixed-size state only (the effect struct), so no heap. Recomputes every
 *                                       rate-dependent value and clears all state, as reset() does. Returns 0, or -1
 *                                       when the rate (CFX_MIN_RATE..CFX_MAX_RATE) or the channel count (1 or 2) is not
 *                                       supported; the processor then stays unprepared and process() passes audio through
 *                                       the same input guard the normal path uses (cfx_in_guard: NaN to 0, infinities and
 *                                       values beyond +-CFX_IN_LIMIT clamped, everything else bit for bit), in place too.
 *                                       A valid channel count (1 or 2) is remembered even when the rate is rejected, so the
 *                                       pass-through copies the layout the caller asked for (a mono request never reads or
 *                                       writes channel 1, a stereo request copies both). An invalid count leaves the layout
 *                                       as it was (one channel before the first valid request).
 *   reset()                             Back to the initial state: delay lines, filters, oscillator phases, envelopes,
 *                                       pitch buffers, smoothers. Parameters keep their last values; the first block after
 *                                       a reset takes them without smoothing (cfx_base_take_fresh()).
 *   set_parameter(id, value)            value is normalised 0..1 (NaN ignored, out of range clamped). CFX_P_PARAM is an
 *                                       8-bit control like COLOR: it is canonicalised to its code first (cfx_param_canon),
 *                                       so every value that rounds to the same code sounds the same; code 128 is exactly
 *                                       0.5, the default. Takes effect at the
 *                                       next sample processed; the effect smooths it with a fixed time in seconds, per
 *                                       sample, so the result does not depend on where the host splits its blocks.
 *   process(in, out, frames)            Any frame count. frames == 0 returns at once, before any state or pointer is
 *                                       touched (in and out may be NULL): it consumes nothing, not even the first-block
 *                                       "fresh" snap, so an empty call between prepare / reset and the first parameter
 *                                       update changes nothing. Any block boundary. Planar: in[ch][i], out[ch][i].
 *                                       in == out (per channel) is allowed and gives the same result as separate buffers;
 *                                       partial overlap is not. With channels == 1 only in[0] / out[0] are touched.
 *                                       Per frame an effect reads its inputs before it writes its outputs.
 *   get_latency_samples()               Whole samples between input and the same event at the output (0 for most).
 *
 * Block-size invariance: output must not depend on the block size the host used. Anything computed "per block" is
 * keyed to base.tick, the absolute sample counter since prepare/reset (CFX_COEF_BLOCK lattice), never to the start of a
 * block. The tests render the same input at 1, 7, 64, 128, 225, 512, 1024 and 2048 frames and compare.
 *
 * Controls: Color and Parameter are 8-bit in the reference control path with a neutral centre (127 or 128 depending
 * on the control). The module takes them as 0..1 floats; cfx_ctl8() and the helpers in cfx_prim.h map to and from the
 * 8-bit codes, and each effect documents its centre dead band in codes. Neutral means dry (or the stock path): do
 * not replace the curves with a linear mix.
 *
 * Memory: every effect is one struct, its first member `struct cfx_processor base`, sized for CFX_MAX_RATE. A caller
 * provides the memory (static, or a slot of union cfx_any in cfx_all.h) and calls cfx_<name>_create() or cfx_create().
 */
#ifndef CFX_H
#define CFX_H

#include <stddef.h>
#include <stdint.h>
#include <string.h>

#define CFX_MIN_RATE 22050u
#define CFX_MAX_RATE 96000u
#define CFX_MAX_CHANNELS 2u
/* Control-rate lattice for per-block work (coefficient refresh): do it when (base.tick & (CFX_COEF_BLOCK - 1)) == 0. */
#define CFX_COEF_BLOCK 16u

enum cfx_effect_id {
    CFX_FILTER = 0,
    CFX_CRUSH,
    CFX_ECHO,
    CFX_DUB_ECHO,
    CFX_NOISE,
    CFX_PITCH,
    CFX_REVERB,
    CFX_SPACE,
    CFX_SWEEP,
    CFX_JET,
    CFX_GATE_COMP,
    CFX_AUTO_TUNE,
    CFX_LOW_CUT_ECHO,
    CFX_MOBIUS_SAW,
    CFX_EFFECT_COUNT
};

/* Parameter ids. COLOR and PARAM are the two performance controls every effect has (default 0.5). The others are
 * effect-defined; an id an effect does not use is ignored. The effect documents each one it uses at its set_parameter. */
enum cfx_param_id {
    CFX_P_COLOR = 0,    /* the colour knob; bipolar effects have their neutral centre at 0.5 */
    CFX_P_PARAM = 1,    /* the second control (Echo / Dub Echo / Reverb / Space ... "parameter"), default 0.5 */
    CFX_P_HOLD = 2,     /* hold switch: below 0.5 off, otherwise on */
    CFX_P_TIME = 3,     /* delay time / length, effect-defined scale */
    CFX_P_FEEDBACK = 4, /* feedback amount */
    CFX_P_LEVEL = 5,    /* input / output level */
    CFX_P_TYPE = 6,     /* variant selector: 0..1 spread over the effect's N variants, nearest wins */
    CFX_P_TONE = 7,     /* pre / post filter, high-frequency control */
    CFX_P_X0 = 8,       /* effect-specific extras X0..X7 */
    CFX_P_X1,
    CFX_P_X2,
    CFX_P_X3,
    CFX_P_X4,
    CFX_P_X5,
    CFX_P_X6,
    CFX_P_X7,
    CFX_P_COUNT
};

struct cfx_processor;

struct cfx_vtbl {
    int effect;       /* enum cfx_effect_id */
    const char *name; /* "filter", "crush", "echo", "dub_echo", "noise", "pitch", "reverb", "space", "sweep", "jet", "gate_comp", "auto_tune", "low_cut_echo", "mobius_saw" */
    size_t size;      /* sizeof the effect struct */
    int (*prepare)(struct cfx_processor *, unsigned rate, unsigned max_block, unsigned channels);
    void (*reset)(struct cfx_processor *);
    void (*set_parameter)(struct cfx_processor *, int id, float value);
    void (*process)(struct cfx_processor *, const float *const *in, float *const *out, unsigned frames);
    unsigned (*latency)(const struct cfx_processor *);
};

struct cfx_processor {
    const struct cfx_vtbl *vt;
    unsigned rate;      /* 0 until prepare() succeeded */
    unsigned channels;  /* 1 or 2 */
    unsigned max_block; /* as passed to prepare; informational, no effect needs a scratch buffer of that size */
    unsigned fresh;     /* set by prepare / reset; cleared by cfx_base_take_fresh() */
    uint64_t tick;      /* samples processed since prepare / reset */
    float param[CFX_P_COUNT]; /* last normalised value per id */
};

/* ---- caller side ---- */
static inline int cfx_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    return p->vt->prepare(p, rate, max_block, channels);
}
static inline void cfx_reset(struct cfx_processor *p) { p->vt->reset(p); }
static inline void cfx_set_parameter(struct cfx_processor *p, int id, float value) { p->vt->set_parameter(p, id, value); }
static inline void cfx_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    p->vt->process(p, in, out, frames);
}
static inline unsigned cfx_get_latency_samples(const struct cfx_processor *p) { return p->vt->latency(p); }

/* The 8-bit control code of a normalised value, 0..255. */
static inline int cfx_ctl8(float v) {
    if (!(v > 0.0f)) return 0;
    if (v >= 1.0f) return 255;
    return (int)(v * 255.0f + 0.5f);
}
static inline float cfx_ctl8_norm(int code) { return (float)(code < 0 ? 0 : (code > 255 ? 255 : code)) * (1.0f / 255.0f); }

/* The canonical value of the 8-bit PARAM control: every value that rounds to one code gives the same float. Code 128 is exactly 0.5 so
 * the nominal default (0.5) is the value of its code and no default is retuned. COLOR is quantised by each effect's own curve. */
static inline float cfx_param_canon(float v) {
    int code = cfx_ctl8(v);
    return code == 128 ? 0.5f : cfx_ctl8_norm(code);
}

/* ---- effect side: the common parts of the five calls ---- */
static inline void cfx_base_defaults(struct cfx_processor *p) {
    for (unsigned i = 0; i < CFX_P_COUNT; ++i) p->param[i] = 0.5f;
    p->param[CFX_P_HOLD] = 0.0f;
}
static inline void cfx_base_attach(struct cfx_processor *p, const struct cfx_vtbl *vt) {
    memset(p, 0, sizeof *p);
    p->vt = vt;
    cfx_base_defaults(p);
}
static inline int cfx_base_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    p->rate = 0;
    p->tick = 0;
    if (channels >= 1u && channels <= CFX_MAX_CHANNELS) p->channels = channels; /* the layout asked for, even if the rate is rejected */
    if (rate < CFX_MIN_RATE || rate > CFX_MAX_RATE || channels < 1u || channels > CFX_MAX_CHANNELS) return -1;
    p->rate = rate;
    p->max_block = max_block;
    p->fresh = 1u;
    return 0;
}
static inline void cfx_base_reset(struct cfx_processor *p) {
    p->tick = 0;
    p->fresh = 1u;
}
/* True once after prepare / reset: the effect snaps its smoothers to their targets before the first sample. */
static inline int cfx_base_take_fresh(struct cfx_processor *p) {
    unsigned f = p->fresh;
    p->fresh = 0u;
    return f != 0u;
}
/* What an effect that repeats its input (an echo, a reverb) takes in during its first 2 ms after prepare / reset, up to 1. It begins in the middle of a
 * wave: recorded at full level from the first sample on, that edge came back as a click with every repeat. `tick` is the sample's own. */
static inline float cfx_first_ms(uint64_t tick, unsigned rate) {
    const unsigned n = rate / 500u;
    return tick < n ? (float)((unsigned)tick + 1u) / (float)(n + 1u) : 1.0f;
}
/* Stores a parameter (clamped to 0..1, NaN ignored). Returns 1 when stored, so the effect knows to react. */
static inline int cfx_base_set(struct cfx_processor *p, int id, float v) {
    if (id < 0 || id >= CFX_P_COUNT) return 0;
    if (!(v == v)) return 0;
    v = v < 0.0f ? 0.0f : (v > 1.0f ? 1.0f : v);
    p->param[id] = id == CFX_P_PARAM ? cfx_param_canon(v) : v;
    return 1;
}
/* Input guard (apply to every input sample before it is used, and use the guarded value for the dry and neutral paths too):
 * finite samples with |x| <= CFX_IN_LIMIT pass bit for bit, NaN becomes 0, infinities and absurd finite values are clamped to
 * +-CFX_IN_LIMIT (+36 dBFS, far above any real mix). One host glitch then cannot poison a feedback loop or leave the processor
 * as a NaN or unbounded source. Lives here (cfx_prim.h re-exports it through its include) so the pass-through below uses it too. */
#define CFX_IN_LIMIT 64.0f
static inline float cfx_in_guard(float x) {
    if (x > CFX_IN_LIMIT) return CFX_IN_LIMIT;
    if (x < -CFX_IN_LIMIT) return -CFX_IN_LIMIT;
    return x == x ? x : 0.0f;
}
/* process() of an unprepared processor (never prepared, or its last prepare was rejected), and the building block of passthrough
 * stubs: out = cfx_in_guard(in), in-place safe. The guard is the same one every effect applies on its normal path, so a rejected
 * prepare never lets NaN, infinities or huge values through: |x| <= CFX_IN_LIMIT is copied bit for bit. A channel whose in or out
 * pointer is NULL is skipped, as before. */
static inline void cfx_copy_through(const struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    unsigned chans = p->channels >= 1u && p->channels <= CFX_MAX_CHANNELS ? p->channels : 1u;
    if (!frames) return;
    for (unsigned ch = 0; ch < chans; ++ch) {
        const float *x = in[ch];
        float *y = out[ch];
        if (!x || !y) continue; /* a NULL channel is never touched (the memmove this replaced skipped in == out == NULL too) */
        for (unsigned i = 0; i < frames; ++i) y[i] = cfx_in_guard(x[i]); /* per frame: read, then write (in == out allowed) */
    }
}

#endif /* CFX_H */
