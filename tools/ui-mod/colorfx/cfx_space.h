/* Space: a lush, large all-pass / comb network (Schroeder / Moorer family) for the DJ Color FX slot.
 *
 * Structure (per sample and channel): SPACE send gain -> low cut -> 8 parallel damped feedback combs with prime lengths
 * from 18 ms to 70 ms (the right channel uses a different, spread set) -> 4 series all-passes (the last two slowly
 * modulated) -> sum with the ducked dry. The comb and all-pass lengths come from a static per-rate table (44.1, 48,
 * 88.2 and 96 kHz; other rates scale the nearest base table), so the network sounds the same at every rate. Comb gains and
 * damping are designed from seconds (cfx_rs_loop_design), so RT60 is the same at every rate too.
 *
 * SPACE (the colour control, 8 bit, neutral band codes 127..128 = dry): the distance from the centre is the size of the
 * space: small room (short combs dominate, RT60 0.45 s) up to a vast diffuse hall (long combs dominate, RT60 14 s) with a
 * growing wet level, a darker tail, and a dry path that ducks as the wet grows. Which combs are heard is set by smoothed
 * gains on the comb INPUTS, never by changing a length, so a control move cannot zipper or click. Below the centre the
 * tail is darker (dub-like), above it airier.
 * PARAM: tail brightness (damping), centre = nominal.
 * Tail management: returning to the centre fades only the wet input (20 ms); the combs keep ringing with the size they had
 * and decay naturally; below -120 dB for 0.2 s the state is cleared (logically: the buffers are never wiped inside process(), reads of positions not
 * written since then return 0, see cfx_revspace.h) and process() becomes a plain copy.
 * See params/space.md. */
#ifndef CFX_SPACE_H
#define CFX_SPACE_H

#include "cfx_revspace.h"

#define CFX_SP_COMBS 8u
#define CFX_SP_AP 4u
#define CFX_SP_APBUF 2048u
#define CFX_SP_POOL 64512u /* >= the largest table (96 kHz: 64040 comb samples for both channels) */

/* ---- per-rate coefficient tables: delay lengths in samples (distinct primes), left set then right set ---- */
struct cfx_sp_table {
    unsigned rate;
    uint16_t comb[2][CFX_SP_COMBS];
    uint16_t ap[2][CFX_SP_AP];
};
static const struct cfx_sp_table cfx_sp_tables[4] = {
    {44100u, {{797, 1031, 1277, 1511, 1867, 2267, 2671, 3079}, {839, 1091, 1319, 1571, 1931, 2333, 2729, 3163}}, {{223, 347, 499, 659}, {251, 367, 479, 683}}},
    {48000u, {{859, 1123, 1381, 1637, 2039, 2459, 2909, 3347}, {919, 1187, 1439, 1709, 2099, 2521, 2963, 3433}}, {{241, 373, 547, 719}, {269, 397, 521, 743}}},
    {88200u, {{1579, 2063, 2531, 3011, 3733, 4507, 5347, 6151}, {1693, 2179, 2647, 3163, 3847, 4637, 5441, 6287}}, {{449, 683, 1009, 1319}, {487, 727, 953, 1361}}},
    {96000u, {{1721, 2237, 2767, 3299, 4073, 4909, 5813, 6691}, {1831, 2371, 2879, 3433, 4201, 5051, 5923, 6841}}, {{487, 739, 1087, 1429}, {541, 787, 1039, 1481}}},
};
/* ---- every other tunable number ---- */
static const float cfx_sp_ap_g[CFX_SP_AP] = {0.70f, 0.66f, 0.60f, 0.55f};
static const float cfx_sp_mod_depth_s = 0.0003f; /* modulation of all-passes 3 and 4: +-0.3 ms */
static const float cfx_sp_mod_hz[2][2] = {{0.31f, 0.43f}, {0.37f, 0.53f}};
/* size position 0..1 -> log2(RT60 seconds): 0.45 s, 3 s, 14 s */
static const float cfx_sp_rt_tab[] = {0.0f, -1.152003f, 0.5f, 1.584963f, 1.0f, 3.807355f};
static const float cfx_sp_hf_ref_hz = 6000.0f; /* damping is defined at this frequency, the same at every rate */
static const float cfx_sp_hf_near = 0.60f, cfx_sp_hf_far = 0.22f; /* RT60 at 6 kHz relative to the low RT60 */
static const float cfx_sp_bright_oct = 1.5f; /* PARAM: +-1.5 octaves of that ratio (as a power of two) */
static const float cfx_sp_tilt_oct = 0.6f;   /* colour side: darker below the centre, airier above */
static const float cfx_sp_hf_lo = 0.04f, cfx_sp_hf_hi = 0.9f, cfx_sp_hf_min_s = 0.08f;
static const float cfx_sp_w_floor = 0.12f, cfx_sp_w_slope = 2.2f; /* comb input weights across the size position */
static const float cfx_sp_cross = 0.30f;       /* share of the other channel in each side's comb input */
static const float cfx_sp_hp_hz[2] = {60.0f, 220.0f}; /* wet low cut: small room .. vast space (keeps the bass from washing out) */
static const float cfx_sp_send_tab[] = {0.0f, 0.0f, 0.1f, 0.12f, 0.5f, 0.75f, 1.0f, 1.3f}; /* |colour| -> wet send */
static const float cfx_sp_dry_tab[] = {0.0f, 1.0f, 0.1f, 0.98f, 0.5f, 0.72f, 1.0f, 0.45f};  /* |colour| -> dry gain */
static const float cfx_sp_tau_send = 0.020f, cfx_sp_tau_dry = 0.020f, cfx_sp_tau_size = 0.100f, cfx_sp_tau_misc = 0.060f;
static const float cfx_sp_in_limit = 16.0f;
static const float cfx_sp_quiet_amp = 1.0e-6f;
static const float cfx_sp_quiet_s = 0.2f;

struct cfx_space {
    struct cfx_processor base;
    struct cfx_sm send, dry, size, tilt, bright;
    uint32_t idle, quiet_blocks, coef_valid, fill;
    float last_size, last_tilt, last_bright, blk_peak, a_hp;
    uint32_t clen[2][CFX_SP_COMBS], coff[2][CFX_SP_COMBS], cidx[2][CFX_SP_COMBS];
    float cg[2][CFX_SP_COMBS], cpole[2][CFX_SP_COMBS], cin[2][CFX_SP_COMBS], clp[2][CFX_SP_COMBS];
    uint32_t apl[2][CFX_SP_AP], apw[2][CFX_SP_AP];
    float depth, mod_inc[2][2], mod_ph[2][2], hp_s[2];
    float apb[2][CFX_SP_AP][CFX_SP_APBUF];
    float pool[CFX_SP_POOL];
};

static inline float cfx_sp_rt60(float size) { return cfx_exp2f(cfx_pwl(cfx_sp_rt_tab, 3u, size)); }

/* The big buffers: prepare() and reset() only (never inside process(): 324 KB). */
static void cfx_sp_wipe(struct cfx_space *s) {
    memset(s->pool, 0, sizeof s->pool);
    memset(s->apb, 0, sizeof s->apb);
    s->fill = CFX_RS_FILLED;
}
/* The small states: also the logical clear on quiet entry (fill = 0: reads of unwritten positions return 0). */
static void cfx_sp_clear(struct cfx_space *s) {
    memset(s->cidx, 0, sizeof s->cidx);
    memset(s->clp, 0, sizeof s->clp);
    memset(s->apw, 0, sizeof s->apw);
    memset(s->hp_s, 0, sizeof s->hp_s);
    for (unsigned c = 0; c < 2u; ++c)
        for (unsigned k = 0; k < 2u; ++k) s->mod_ph[c][k] = 0.25f * (float)(2u * c + k);
    s->quiet_blocks = 0u;
    s->blk_peak = 0.0f;
}

static void cfx_sp_targets(struct cfx_space *s) {
    const float *pr = s->base.param;
    int code = cfx_ctl8(pr[CFX_P_COLOR]);
    float b = cfx_bipolar8(code, 127, 128), a = cfx_absf(b);
    cfx_sm_set(&s->send, cfx_pwl(cfx_sp_send_tab, 4u, a));
    cfx_sm_set(&s->dry, cfx_pwl(cfx_sp_dry_tab, 4u, a));
    if (b != 0.0f) { /* at the centre the tail keeps the size and tone it had */
        cfx_sm_set(&s->size, a);
        cfx_sm_set(&s->tilt, b < 0.0f ? -1.0f : 1.0f);
    }
    cfx_sm_set(&s->bright, cfx_bipolar8(cfx_ctl8(pr[CFX_P_PARAM]), 127, 128));
}

static void cfx_sp_coefs(struct cfx_space *s) {
    if (s->coef_valid && s->size.y == s->last_size && s->tilt.y == s->last_tilt && s->bright.y == s->last_bright) return;
    s->coef_valid = 1u;
    s->last_size = s->size.y;
    s->last_tilt = s->tilt.y;
    s->last_bright = s->bright.y;
    float rate = (float)s->base.rate, x = cfx_clampf(s->size.y, 0.0f, 1.0f);
    float rt = cfx_sp_rt60(x);
    float hr = cfx_lerp(cfx_sp_hf_near, cfx_sp_hf_far, x) * cfx_exp2f(cfx_sp_bright_oct * s->bright.y + cfx_sp_tilt_oct * s->tilt.y);
    hr = cfx_clampf(hr, cfx_sp_hf_lo, cfx_sp_hf_hi);
    float rt_hf = cfx_maxf(rt * hr, cfx_sp_hf_min_s);
    float w[CFX_SP_COMBS], norm = 0.0f;
    for (unsigned i = 0; i < CFX_SP_COMBS; ++i) {
        float t = 1.0f - cfx_sp_w_slope * cfx_absf(x - (float)i * (1.0f / (float)(CFX_SP_COMBS - 1u)));
        w[i] = cfx_sp_w_floor + (t > 0.0f ? t : 0.0f);
        norm += w[i] * w[i];
    }
    norm = 1.0f / cfx_sqrtf(norm);
    s->a_hp = cfx_op_coef(cfx_lerp(cfx_sp_hp_hz[0], cfx_sp_hp_hz[1], x), s->base.rate);
    for (unsigned c = 0; c < 2u; ++c)
        for (unsigned i = 0; i < CFX_SP_COMBS; ++i) {
            float g, p;
            cfx_rs_loop_design((float)s->clen[c][i] / rate, rt, rt_hf, s->base.rate, cfx_sp_hf_ref_hz, &g, &p);
            s->cg[c][i] = g;
            s->cpole[c][i] = p;
            s->cin[c][i] = w[i] * norm * cfx_sqrtf(1.0f - g * g);
        }
}

static int cfx_space_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_space *s = (struct cfx_space *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    /* the table of the rate, or the nearest base table scaled to it (44.1 kHz below 66.15 kHz, else 88.2 kHz) */
    const struct cfx_sp_table *t = &cfx_sp_tables[rate >= 66150u ? 2 : 0];
    for (unsigned i = 0; i < 4u; ++i)
        if (cfx_sp_tables[i].rate == rate) t = &cfx_sp_tables[i];
    float sc = (float)rate / (float)t->rate;
    uint32_t off = 0u;
    for (unsigned c = 0; c < 2u; ++c) {
        for (unsigned i = 0; i < CFX_SP_COMBS; ++i) {
            uint32_t l = t->rate == rate ? t->comb[c][i] : cfx_rs_next_prime((uint32_t)((float)t->comb[c][i] * sc + 0.5f));
            s->clen[c][i] = l;
            s->coff[c][i] = off;
            off += l;
        }
        for (unsigned k = 0; k < CFX_SP_AP; ++k)
            s->apl[c][k] = t->rate == rate ? t->ap[c][k] : cfx_rs_next_prime((uint32_t)((float)t->ap[c][k] * sc + 0.5f));
    }
    if (off > CFX_SP_POOL) {
        p->rate = 0;
        return -1;
    }
    s->depth = cfx_sp_mod_depth_s * (float)rate;
    for (unsigned c = 0; c < 2u; ++c)
        for (unsigned k = 0; k < 2u; ++k) s->mod_inc[c][k] = cfx_sp_mod_hz[c][k] / (float)rate;
    cfx_sm_init(&s->send, 0.0f, cfx_sp_tau_send, rate);
    cfx_sm_init(&s->dry, 1.0f, cfx_sp_tau_dry, rate);
    cfx_sm_init(&s->size, 0.5f, cfx_sp_tau_size, rate);
    cfx_sm_init(&s->tilt, 0.0f, cfx_sp_tau_misc, rate);
    cfx_sm_init(&s->bright, 0.0f, cfx_sp_tau_misc, rate);
    cfx_sp_targets(s);
    cfx_sm_snap(&s->send);
    cfx_sm_snap(&s->dry);
    cfx_sm_snap(&s->size);
    cfx_sm_snap(&s->tilt);
    cfx_sm_snap(&s->bright);
    cfx_sp_wipe(s);
    cfx_sp_clear(s);
    s->idle = 1u;
    s->coef_valid = 0u;
    return 0;
}
static void cfx_space_reset(struct cfx_processor *p) {
    struct cfx_space *s = (struct cfx_space *)p;
    cfx_base_reset(p);
    if (!p->rate) return;
    cfx_sp_wipe(s);
    cfx_sp_clear(s);
    s->idle = 1u;
    s->coef_valid = 0u;
}
static void cfx_space_set_parameter(struct cfx_processor *p, int id, float v) {
    if (!cfx_base_set(p, id, v) || !p->rate) return;
    if (id == CFX_P_COLOR || id == CFX_P_PARAM) cfx_sp_targets((struct cfx_space *)p);
}

static void cfx_space_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    struct cfx_space *s = (struct cfx_space *)p;
    if (frames == 0u) return; /* an empty call touches nothing (not even the first-block snap or the pointers) */
    if (!p->rate) {
        cfx_copy_through(p, in, out, frames);
        return;
    }
    if (cfx_base_take_fresh(p)) {
        cfx_sp_targets(s);
        cfx_sm_snap(&s->send);
        cfx_sm_snap(&s->dry);
        cfx_sm_snap(&s->size);
        cfx_sm_snap(&s->tilt);
        cfx_sm_snap(&s->bright);
    }
    const unsigned stereo = p->channels > 1u;
    const uint32_t amask = CFX_SP_APBUF - 1u;
    const uint32_t quiet_need = (uint32_t)(cfx_sp_quiet_s * (float)p->rate / (float)CFX_COEF_BLOCK) + 1u;
    for (unsigned n = 0; n < frames; ++n) {
        /* every input sample is guarded exactly once (|x| <= 64 passes bit for bit, NaN is 0, infinities clamp): the dry path,
         * the neutral path and the wet send all use the guarded value */
        float xl = cfx_in_guard(in[0][n]), xr = stereo ? cfx_in_guard(in[1][n]) : xl;
        float send = cfx_sm_step(&s->send), dry = cfx_sm_step(&s->dry);
        cfx_sm_step(&s->size);
        cfx_sm_step(&s->tilt);
        cfx_sm_step(&s->bright);
        if ((p->tick & (CFX_COEF_BLOCK - 1u)) == 0u) {
            cfx_sp_coefs(s);
            if (s->idle == 0u) {
                if (send == 0.0f && s->send.t == 0.0f && s->blk_peak < cfx_sp_quiet_amp) {
                    if (++s->quiet_blocks >= quiet_need) {
                        cfx_sp_clear(s); /* small states only; the buffers are cleared logically */
                        s->fill = 0u;
                        s->idle = 1u;
                    }
                } else {
                    s->quiet_blocks = 0u;
                }
                s->blk_peak = 0.0f;
            }
        }
        if (s->idle) {
            cfx_sm_snap(&s->size); /* nothing rings: the state on leaving idle depends on the control values only */
            cfx_sm_snap(&s->tilt);
            cfx_sm_snap(&s->bright);
            if (s->send.t == 0.0f && send == 0.0f) {
                out[0][n] = dry == 1.0f ? xl : xl * dry;
                if (stereo) out[1][n] = dry == 1.0f ? xr : xr * dry;
                ++p->tick;
                continue;
            }
            s->idle = 0u;
            s->quiet_blocks = 0u;
            s->coef_valid = 0u;
            cfx_sp_coefs(s);
        }
        send *= cfx_first_ms(p->tick, p->rate);
        float wl = cfx_clampf(cfx_san(xl), -cfx_sp_in_limit, cfx_sp_in_limit) * send;
        float wr = cfx_clampf(cfx_san(xr), -cfx_sp_in_limit, cfx_sp_in_limit) * send;
        float wv[2];
        wv[0] = wl * (1.0f - cfx_sp_cross) + wr * cfx_sp_cross;
        wv[1] = wr * (1.0f - cfx_sp_cross) + wl * cfx_sp_cross;
        float res[2] = {0.0f, 0.0f}, pk = 0.0f;
        for (unsigned c = 0; c < (stereo ? 2u : 1u); ++c) {
            float x = wv[c];
            s->hp_s[c] = cfx_flush(s->hp_s[c] + s->a_hp * (x - s->hp_s[c]));
            x -= s->hp_s[c];
            float sum = 0.0f;
            for (unsigned i = 0; i < CFX_SP_COMBS; ++i) {
                float *buf = s->pool + s->coff[c][i];
                uint32_t ix = s->cidx[c][i];
                float y = s->fill >= s->clen[c][i] ? buf[ix] : 0.0f; /* lap 0 after a logical clear: nothing written here yet */
                s->clp[c][i] = cfx_flush(y + s->cpole[c][i] * (s->clp[c][i] - y));
                buf[ix] = cfx_flush(x * s->cin[c][i] + s->cg[c][i] * s->clp[c][i]);
                if (++ix >= s->clen[c][i]) ix = 0u;
                s->cidx[c][i] = ix;
                sum += y;
                pk += cfx_absf(y);
            }
            for (unsigned k = 0; k < CFX_SP_AP; ++k) {
                float d_len = (float)s->apl[c][k];
                if (k >= 2u) {
                    float ph = s->mod_ph[c][k - 2u];
                    d_len += s->depth * cfx_rs_para(ph);
                    s->mod_ph[c][k - 2u] = cfx_phase_step(ph, s->mod_inc[c][k - 2u]);
                }
                float d = cfx_rs_tap_herm(s->apb[c][k], amask, s->apw[c][k], d_len, s->fill);
                float v = cfx_flush(sum + cfx_sp_ap_g[k] * d);
                cfx_dl_put(s->apb[c][k], amask, &s->apw[c][k], v);
                sum = d - cfx_sp_ap_g[k] * v;
            }
            res[c] = sum;
        }
        if (pk > s->blk_peak) s->blk_peak = pk;
        out[0][n] = xl * dry + res[0];
        if (stereo) out[1][n] = xr * dry + res[1];
        cfx_rs_fill_step(&s->fill);
        ++p->tick;
    }
}
static unsigned cfx_space_latency(const struct cfx_processor *p) {
    (void)p;
    return 0u;
}
static const struct cfx_vtbl cfx_space_vtbl = {CFX_SPACE, "space", sizeof(struct cfx_space), cfx_space_prepare, cfx_space_reset,
                                         cfx_space_set_parameter, cfx_space_process, cfx_space_latency};

static inline struct cfx_processor *cfx_space_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_space)) return NULL;
    struct cfx_space *e = (struct cfx_space *)mem;
    cfx_base_attach(&e->base, &cfx_space_vtbl);
    return &e->base;
}

#endif /* CFX_SPACE_H */
