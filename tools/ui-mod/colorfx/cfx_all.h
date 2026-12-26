/* Registry of all fourteen ColorFX processors: one include, one factory.
 *
 * union cfx_any is a slot big enough for any effect (one bank of a channel, taken when it first plays a style). Its size is the
 * largest effect struct, so growing one effect grows every slot: keep delay lines no longer than the effect needs. */
#ifndef CFX_ALL_H
#define CFX_ALL_H

#include "cfx_filter.h"
#include "cfx_crush.h"
#include "cfx_echo.h"
#include "cfx_dub_echo.h"
#include "cfx_noise.h"
#include "cfx_pitch.h"
#include "cfx_reverb.h"
#include "cfx_space.h"
#include "cfx_sweep.h"
#include "cfx_jet.h"
#include "cfx_gate_comp.h"
#include "cfx_auto_tune.h"
#include "cfx_low_cut_echo.h"
#include "cfx_mobius_saw.h"

union cfx_any {
    struct cfx_filter filter;
    struct cfx_crush crush;
    struct cfx_echo echo;
    struct cfx_dub_echo dub_echo;
    struct cfx_noise noise;
    struct cfx_pitch pitch;
    struct cfx_reverb reverb;
    struct cfx_space space;
    struct cfx_sweep sweep;
    struct cfx_jet jet;
    struct cfx_gate_comp gate_comp;
    struct cfx_auto_tune auto_tune;
    struct cfx_low_cut_echo low_cut_echo;
    struct cfx_mobius_saw mobius_saw;
    double align_d;
    void *align_p;
};

/* Largest latency-backed processor storage. The hook's idle detector derives its history ring from
 * the pitch shifter's prepared dry-line capacity instead of duplicating a numeric limit. */
#define CFX_MAX_LATENCY_SAMPLES (CFX_PS_DBUF - 1u)

static inline const struct cfx_vtbl *cfx_vtbl_of(int effect) {
    switch (effect) {
    case CFX_FILTER: return &cfx_filter_vtbl;
    case CFX_CRUSH: return &cfx_crush_vtbl;
    case CFX_ECHO: return &cfx_echo_vtbl;
    case CFX_DUB_ECHO: return &cfx_dub_echo_vtbl;
    case CFX_NOISE: return &cfx_noise_vtbl;
    case CFX_PITCH: return &cfx_pitch_vtbl;
    case CFX_REVERB: return &cfx_reverb_vtbl;
    case CFX_SPACE: return &cfx_space_vtbl;
    case CFX_SWEEP: return &cfx_sweep_vtbl;
    case CFX_JET: return &cfx_jet_vtbl;
    case CFX_GATE_COMP: return &cfx_gate_comp_vtbl;
    case CFX_AUTO_TUNE: return &cfx_auto_tune_vtbl;
    case CFX_LOW_CUT_ECHO: return &cfx_low_cut_echo_vtbl;
    case CFX_MOBIUS_SAW: return &cfx_mobius_saw_vtbl;
    default: return NULL;
    }
}
static inline const char *cfx_effect_name(int effect) {
    const struct cfx_vtbl *v = cfx_vtbl_of(effect);
    return v ? v->name : "";
}
static inline size_t cfx_effect_size(int effect) {
    const struct cfx_vtbl *v = cfx_vtbl_of(effect);
    return v ? v->size : 0u;
}
/* -1 when the name is unknown. */
static inline int cfx_effect_from_name(const char *name) {
    for (int i = 0; i < CFX_EFFECT_COUNT; ++i)
        if (name && !strcmp(name, cfx_effect_name(i))) return i;
    return -1;
}
/* Placement create: NULL when the effect is unknown or mem_size is too small. The processor is not prepared yet. */
static inline struct cfx_processor *cfx_create(int effect, void *mem, size_t mem_size) {
    switch (effect) {
    case CFX_FILTER: return cfx_filter_create(mem, mem_size);
    case CFX_CRUSH: return cfx_crush_create(mem, mem_size);
    case CFX_ECHO: return cfx_echo_create(mem, mem_size);
    case CFX_DUB_ECHO: return cfx_dub_echo_create(mem, mem_size);
    case CFX_NOISE: return cfx_noise_create(mem, mem_size);
    case CFX_PITCH: return cfx_pitch_create(mem, mem_size);
    case CFX_REVERB: return cfx_reverb_create(mem, mem_size);
    case CFX_SPACE: return cfx_space_create(mem, mem_size);
    case CFX_SWEEP: return cfx_sweep_create(mem, mem_size);
    case CFX_JET: return cfx_jet_create(mem, mem_size);
    case CFX_GATE_COMP: return cfx_gate_comp_create(mem, mem_size);
    case CFX_AUTO_TUNE: return cfx_auto_tune_create(mem, mem_size);
    case CFX_LOW_CUT_ECHO: return cfx_low_cut_echo_create(mem, mem_size);
    case CFX_MOBIUS_SAW: return cfx_mobius_saw_create(mem, mem_size);
    default: return NULL;
    }
}

#endif /* CFX_ALL_H */
