#ifndef SC_FILTER_ENDSTOP_H
#define SC_FILTER_ENDSTOP_H

#include <stddef.h>
#include <stdint.h>
#include <string.h>

struct sc_filter_endstop_layout {
    size_t bypass, wet_settled;
    size_t out_smoother, out_current, out_target, out_settled;
    size_t is_lpf, lpf_target, hpf_target, lpf_cutoff, hpf_cutoff, at_endstop, mode;
};

#define SC_FILTER_ENDSTOP_ARMHF {8, 36, 64, 72, 76, 84, 168, 180, 212, 240, 244, 248, 360}
#define SC_FILTER_ENDSTOP_ARM64 {12, 44, 72, 88, 92, 100, 200, 212, 244, 272, 276, 280, 392}

typedef void (*sc_smoother_set_target_fn)(void *, float);

static inline float sc_filter_endstop_float(const unsigned char *p, size_t offset) {
    float value;
    memcpy(&value, p + offset, sizeof value);
    return value;
}

static inline uint32_t sc_filter_endstop_u32(const unsigned char *p, size_t offset) {
    uint32_t value;
    memcpy(&value, p + offset, sizeof value);
    return value;
}

static inline int sc_filter_endstop_before(void *df, const struct sc_filter_endstop_layout *l,
                                           sc_smoother_set_target_fn set_target) {
    unsigned char *p = df;
    float target = sc_filter_endstop_float(p, l->out_target);
    if (p[l->bypass]) {
        if (target == 0.0f) {
            set_target(p + l->out_smoother, 1.0f);
            target = sc_filter_endstop_float(p, l->out_target);
        }
        // Once wet is zero, Engine copies dry and stops advancing the output
        // gain. Keep processing dry until that gain also reaches unity.
        if (p[l->wet_settled] && !p[l->out_settled] && target == 1.0f) {
            p[l->bypass] = 0;
            return 1;
        }
        return 0;
    }
    if (sc_filter_endstop_u32(p, l->mode) != 0) return 0;
    // The cutoff bin can lag a knob jump. A stale extreme bin alone must
    // not keep the output muted after the knob has left the stop.
    // Engine rounds 127 * position to index a 128-bin table. Only the
    // first (60 Hz) and last (20000 Hz) bins mute; HPF also has its own flag.
    const int endstop = p[l->is_lpf]
        ? sc_filter_endstop_float(p, l->lpf_target) < 0.5f / 127.0f && sc_filter_endstop_u32(p, l->lpf_cutoff) == 60u
        : p[l->at_endstop] || (sc_filter_endstop_float(p, l->hpf_target) >= 126.5f / 127.0f &&
                              sc_filter_endstop_u32(p, l->hpf_cutoff) == 20000u);
    if (endstop && target != 0.0f) set_target(p + l->out_smoother, 0.0f);
    else if (!endstop && target == 0.0f) set_target(p + l->out_smoother, 1.0f);
    return 0;
}

static inline void sc_filter_endstop_after(void *df, const struct sc_filter_endstop_layout *l, int restore_bypass) {
    if (restore_bypass) ((unsigned char *)df)[l->bypass] = 1;
}

#endif
