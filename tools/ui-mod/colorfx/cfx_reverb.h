/* Reverb: a stereo feedback-delay-network reverb for the DJ Color FX slot.
 *
 * Structure (per sample): COLOR send gain -> DC/low cut -> pre-delay -> four input all-pass diffusers per channel ->
 * injection into an 8-line FDN (orthogonal Walsh-Hadamard feedback matrix, prime line lengths derived from seconds,
 * slowly modulated Hermite taps, per-line one-pole damping that makes the high frequencies decay faster than the lows,
 * line gains from the requested RT60 so the decay time in seconds is the same at every sample rate) -> two orthogonal
 * sign patterns read the lines as left and right (decorrelated stereo) -> tone filter -> sum with the ducked dry.
 *
 * COLOR: neutral band codes 127..128 is the dry mix (bit exact once the tail is gone); away from the centre the
 * reverb send grows and the dry ducks. Below the centre the wet is warmer (low-pass, 100 Hz low cut), above it brighter and leaner (low cut up to 600 Hz). PARAM: decay (room size), RT60 0.35 s .. 2 s (centre) .. 9 s.
 * Tail management: moving COLOR back to the centre only fades the wet INPUT (20 ms); the FDN keeps ringing with the
 * settings it had and decays naturally; when the send is zero and the lines are below -120 dB for 0.2 s the state is
 * cleared (logically, see below) and the process becomes a plain copy. The feedback is bounded for every setting (loop gain < 1 for each line
 * and an orthogonal matrix) and every recursive state goes through cfx_flush.
 * The quiet-entry clear never wipes a buffer inside process(): it resets the small states and restarts a fill counter, and reads
 * of positions not written since then return 0 (cfx_rs_tap in cfx_revspace.h): a wake-up sounds exactly like a fresh effect.
 * See params/reverb.md for the parameter table and the design notes. */
#ifndef CFX_REVERB_H
#define CFX_REVERB_H

#include "cfx_revspace.h"

#define CFX_RV_N 8u
#define CFX_RV_LINE 8192u /* 2^13: longest line 68.3 ms * 96 kHz = 6557 + modulation < 8190 */
#define CFX_RV_AP 4u
#define CFX_RV_APBUF 2048u
#define CFX_RV_PDBUF 2048u

/* ---- every tunable number of the effect ---- */
static const float cfx_rv_line_s[CFX_RV_N] = {0.0297f, 0.0371f, 0.0411f, 0.0437f, 0.0509f, 0.0563f, 0.0617f, 0.0683f};
static const float cfx_rv_lfo_hz[CFX_RV_N] = {0.19f, 0.27f, 0.34f, 0.41f, 0.52f, 0.61f, 0.73f, 0.89f};
static const float cfx_rv_mod_depth_s = 0.00025f; /* +-0.25 ms line modulation */
static const float cfx_rv_pre_delay_s = 0.012f;
static const float cfx_rv_ap_s[2][CFX_RV_AP] = {{0.0047f, 0.0036f, 0.0127f, 0.0093f}, {0.0051f, 0.0039f, 0.0121f, 0.0097f}};
static const float cfx_rv_ap_g[CFX_RV_AP] = {0.60f, 0.60f, 0.50f, 0.50f};
static const float cfx_rv_sign_l[CFX_RV_N] = {1.f, 1.f, 1.f, -1.f, 1.f, -1.f, -1.f, -1.f}; /* orthogonal to sign_r */
static const float cfx_rv_sign_r[CFX_RV_N] = {1.f, -1.f, 1.f, 1.f, -1.f, -1.f, 1.f, -1.f};
/* PARAM (0..1 from the 8-bit code) -> log2(RT60 seconds): 0.35 s, 2 s, 9 s */
static const float cfx_rv_rt_tab[] = {0.0f, -1.514573f, 0.5f, 1.0f, 1.0f, 3.169925f};
static const float cfx_rv_hf_ref_hz = 6000.0f; /* the damping is defined at this frequency, the same at every rate */
static const float cfx_rv_hf_ratio = 0.45f;  /* RT60 at 6 kHz relative to the low-frequency RT60 */
static const float cfx_rv_hf_min_s = 0.08f;  /* ... but never below this */
static const float cfx_rv_ref_line_s = 0.049f; /* mean line length: input normalisation sqrt(1 - g^2) */
static const float cfx_rv_send_tab[] = {0.0f, 0.0f, 0.125f, 0.10f, 0.5f, 0.72f, 1.0f, 1.55f}; /* |colour| -> wet send */
static const float cfx_rv_dry_tab[] = {0.0f, 1.0f, 0.125f, 0.98f, 0.5f, 0.80f, 1.0f, 0.55f};  /* |colour| -> dry gain */
static const float cfx_rv_lp_log2[2] = {14.135709f, 11.287712f}; /* left: wet low-pass 18 kHz -> 2.5 kHz (log2 Hz) */
static const float cfx_rv_hp_log2[2] = {6.643856f, 9.228819f};   /* wet low cut 100 Hz (left, centre) -> 600 Hz (right) */
static const float cfx_rv_side_gain[2] = {0.70f, 1.45f};          /* wet level at full left / full right (level matching of the tone) */
static const float cfx_rv_tau_send = 0.020f, cfx_rv_tau_dry = 0.020f, cfx_rv_tau_size = 0.120f, cfx_rv_tau_tone = 0.060f;
static const float cfx_rv_in_limit = 16.0f;  /* wet input clamp: huge inputs cannot drive the loop */
static const float cfx_rv_quiet_amp = 1.0e-6f; /* -120 dB */
static const float cfx_rv_quiet_s = 0.2f;

struct cfx_reverb {
    struct cfx_processor base;
    struct cfx_sm send, dry, size, tone;
    uint32_t idle, quiet_blocks, coef_valid, fill;
    float last_size, last_tone, blk_peak;
    float nrm_c, a_lp, a_hp, wet_g; /* injection scale, tone coefficients, wet level trim of the side */
    uint32_t len[CFX_RV_N];
    float depth, lfo_inc[CFX_RV_N], lfo_ph[CFX_RV_N];
    float g[CFX_RV_N], pole[CFX_RV_N], lp[CFX_RV_N];
    uint32_t w[CFX_RV_N];
    uint32_t pd_len, pd_w[2], ap_len[2][CFX_RV_AP], ap_w[2][CFX_RV_AP];
    float hp_s[2], lp_s[2];
    float pd[2][CFX_RV_PDBUF];
    float apb[2][CFX_RV_AP][CFX_RV_APBUF];
    float line[CFX_RV_N][CFX_RV_LINE];
};

/* RT60 in seconds of a PARAM value (0..1, quantised to its 8-bit code first). */
static inline float cfx_rv_rt60(float param) {
    return cfx_exp2f(cfx_pwl(cfx_rv_rt_tab, 3u, cfx_ctl8_norm(cfx_ctl8(param))));
}

/* The big buffers: prepare() and reset() only (never inside process(): 344 KB). */
static void cfx_rv_wipe(struct cfx_reverb *r) {
    memset(r->line, 0, sizeof r->line);
    memset(r->pd, 0, sizeof r->pd);
    memset(r->apb, 0, sizeof r->apb);
    r->fill = CFX_RS_FILLED; /* every buffer holds real zeros */
}
/* The small states (about 120 bytes): also the logical clear on quiet entry. The buffers keep their old contents; r->fill = 0
 * makes every read of an unwritten position return 0 (cfx_rs_tap), the same as a cleared buffer. */
static void cfx_rv_clear(struct cfx_reverb *r) {
    memset(r->lp, 0, sizeof r->lp);
    memset(r->w, 0, sizeof r->w);
    memset(r->pd_w, 0, sizeof r->pd_w);
    memset(r->ap_w, 0, sizeof r->ap_w);
    memset(r->hp_s, 0, sizeof r->hp_s);
    memset(r->lp_s, 0, sizeof r->lp_s);
    for (unsigned i = 0; i < CFX_RV_N; ++i) r->lfo_ph[i] = (float)i * (1.0f / (float)CFX_RV_N);
    r->quiet_blocks = 0u;
    r->blk_peak = 0.0f;
}

static void cfx_rv_targets(struct cfx_reverb *r) {
    const float *pr = r->base.param;
    int code = cfx_ctl8(pr[CFX_P_COLOR]);
    float b = cfx_bipolar8(code, 127, 128), a = cfx_absf(b);
    cfx_sm_set(&r->send, cfx_pwl(cfx_rv_send_tab, 4u, a));
    cfx_sm_set(&r->dry, cfx_pwl(cfx_rv_dry_tab, 4u, a));
    if (b != 0.0f) cfx_sm_set(&r->tone, b); /* at the centre the tail keeps the tone it had */
    cfx_sm_set(&r->size, cfx_ctl8_norm(cfx_ctl8(pr[CFX_P_PARAM])));
}

/* Control-rate work: line gains / damping from the (smoothed) decay, tone filters. Only when an input moved. */
static void cfx_rv_coefs(struct cfx_reverb *r) {
    if (r->coef_valid && r->size.y == r->last_size && r->tone.y == r->last_tone) return;
    r->coef_valid = 1u;
    r->last_size = r->size.y;
    r->last_tone = r->tone.y;
    float rate = (float)r->base.rate;
    float rt = cfx_exp2f(cfx_pwl(cfx_rv_rt_tab, 3u, r->size.y));
    float rt_hf = cfx_maxf(rt * cfx_rv_hf_ratio, cfx_rv_hf_min_s);
    for (unsigned i = 0; i < CFX_RV_N; ++i) {
        float p;
        cfx_rs_loop_design((float)r->len[i] / rate, rt, rt_hf, r->base.rate, cfx_rv_hf_ref_hz, &r->g[i], &p);
        r->pole[i] = p;
    }
    float gref = cfx_exp2f(-9.9657843f * cfx_rv_ref_line_s / rt);
    r->nrm_c = 0.25f * cfx_sqrtf(1.0f - gref * gref);
    float t = r->tone.y, lo = 0.0f, hi = 0.0f;
    if (t < 0.0f) lo = cfx_minf(-t, 1.0f);
    else hi = cfx_minf(t, 1.0f);
    float fc_lp = cfx_exp2f(cfx_lerp(cfx_rv_lp_log2[0], cfx_rv_lp_log2[1], lo));
    float fc_hp = cfx_exp2f(cfx_lerp(cfx_rv_hp_log2[0], cfx_rv_hp_log2[1], hi));
    float nyq = 0.45f * rate;
    r->a_lp = cfx_op_coef(cfx_minf(fc_lp, nyq), r->base.rate);
    r->a_hp = cfx_op_coef(fc_hp, r->base.rate);
    r->wet_g = 1.0f + (cfx_rv_side_gain[1] - 1.0f) * hi + (cfx_rv_side_gain[0] - 1.0f) * lo;
}

static int cfx_reverb_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_reverb *r = (struct cfx_reverb *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    float fr = (float)rate;
    for (unsigned i = 0; i < CFX_RV_N; ++i) {
        r->len[i] = cfx_rs_next_prime((uint32_t)(cfx_rv_line_s[i] * fr + 0.5f));
        r->lfo_inc[i] = cfx_rv_lfo_hz[i] / fr;
    }
    r->depth = cfx_rv_mod_depth_s * fr;
    r->pd_len = (uint32_t)(cfx_rv_pre_delay_s * fr + 0.5f);
    for (unsigned c = 0; c < 2u; ++c)
        for (unsigned k = 0; k < CFX_RV_AP; ++k) r->ap_len[c][k] = cfx_rs_next_prime((uint32_t)(cfx_rv_ap_s[c][k] * fr + 0.5f));
    cfx_sm_init(&r->send, 0.0f, cfx_rv_tau_send, rate);
    cfx_sm_init(&r->dry, 1.0f, cfx_rv_tau_dry, rate);
    cfx_sm_init(&r->size, 0.5f, cfx_rv_tau_size, rate);
    cfx_sm_init(&r->tone, 0.0f, cfx_rv_tau_tone, rate);
    cfx_rv_targets(r);
    cfx_sm_snap(&r->send);
    cfx_sm_snap(&r->dry);
    cfx_sm_snap(&r->size);
    cfx_sm_snap(&r->tone);
    cfx_rv_wipe(r);
    cfx_rv_clear(r);
    r->idle = 1u;
    r->coef_valid = 0u;
    return 0;
}
static void cfx_reverb_reset(struct cfx_processor *p) {
    struct cfx_reverb *r = (struct cfx_reverb *)p;
    cfx_base_reset(p);
    if (!p->rate) return;
    cfx_rv_wipe(r);
    cfx_rv_clear(r);
    r->idle = 1u;
    r->coef_valid = 0u;
}
static void cfx_reverb_set_parameter(struct cfx_processor *p, int id, float v) {
    if (!cfx_base_set(p, id, v) || !p->rate) return;
    if (id == CFX_P_COLOR || id == CFX_P_PARAM) cfx_rv_targets((struct cfx_reverb *)p);
}

static void cfx_reverb_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    struct cfx_reverb *r = (struct cfx_reverb *)p;
    if (frames == 0u) return; /* an empty call touches nothing (not even the first-block snap or the pointers) */
    if (!p->rate) {
        cfx_copy_through(p, in, out, frames);
        return;
    }
    if (cfx_base_take_fresh(p)) {
        cfx_rv_targets(r);
        cfx_sm_snap(&r->send);
        cfx_sm_snap(&r->dry);
        cfx_sm_snap(&r->size);
        cfx_sm_snap(&r->tone);
    }
    const unsigned stereo = p->channels > 1u;
    const uint32_t lmask = CFX_RV_LINE - 1u, amask = CFX_RV_APBUF - 1u, pmask = CFX_RV_PDBUF - 1u;
    const uint32_t quiet_need = (uint32_t)(cfx_rv_quiet_s * (float)p->rate / (float)CFX_COEF_BLOCK) + 1u;
    for (unsigned n = 0; n < frames; ++n) {
        /* every input sample is guarded exactly once (|x| <= 64 passes bit for bit, NaN is 0, infinities clamp): the dry path,
         * the neutral path and the wet send all use the guarded value */
        float xl = cfx_in_guard(in[0][n]), xr = stereo ? cfx_in_guard(in[1][n]) : xl;
        float send = cfx_sm_step(&r->send), dry = cfx_sm_step(&r->dry);
        cfx_sm_step(&r->size);
        cfx_sm_step(&r->tone);
        if ((p->tick & (CFX_COEF_BLOCK - 1u)) == 0u) {
            cfx_rv_coefs(r);
            if (r->idle == 0u) {
                if (send == 0.0f && r->send.t == 0.0f && r->blk_peak < cfx_rv_quiet_amp) {
                    if (++r->quiet_blocks >= quiet_need) {
                        cfx_rv_clear(r); /* small states only; the buffers are cleared logically */
                        r->fill = 0u;
                        r->idle = 1u;
                    }
                } else {
                    r->quiet_blocks = 0u;
                }
                r->blk_peak = 0.0f;
            }
        }
        if (r->idle) {
            /* nothing rings, so there is no tail to protect: decay time and tone follow their targets at once, which makes the
             * state on leaving idle a function of the control values alone (not of how they were approached) */
            cfx_sm_snap(&r->size);
            cfx_sm_snap(&r->tone);
            if (r->send.t == 0.0f && send == 0.0f) { /* nothing to add: the dry path only */
                out[0][n] = dry == 1.0f ? xl : xl * dry;
                if (stereo) out[1][n] = dry == 1.0f ? xr : xr * dry;
                ++p->tick;
                continue;
            }
            r->idle = 0u; /* the state is clear: starting from it is the same as having run silent */
            r->quiet_blocks = 0u;
            r->coef_valid = 0u;
            cfx_rv_coefs(r);
        }
        /* wet input: send gain, low cut, pre-delay, diffusion */
        send *= cfx_first_ms(p->tick, p->rate);
        float wl = cfx_clampf(cfx_san(xl), -cfx_rv_in_limit, cfx_rv_in_limit) * send;
        float wr = cfx_clampf(cfx_san(xr), -cfx_rv_in_limit, cfx_rv_in_limit) * send;
        float wv[2] = {wl, wr};
        for (unsigned c = 0; c < 2u; ++c) {
            float x = wv[c];
            r->hp_s[c] = cfx_flush(r->hp_s[c] + r->a_hp * (x - r->hp_s[c]));
            x -= r->hp_s[c];
            float d = cfx_rs_tap(r->pd[c], pmask, r->pd_w[c], r->pd_len, r->fill);
            cfx_dl_put(r->pd[c], pmask, &r->pd_w[c], x);
            x = d;
            for (unsigned k = 0; k < CFX_RV_AP; ++k) x = cfx_rs_allpass(r->apb[c][k], amask, &r->ap_w[c][k], r->ap_len[c][k], cfx_rv_ap_g[k], x, r->fill);
            wv[c] = x;
        }
        /* the network */
        float yy[CFX_RV_N], ol = 0.0f, orr = 0.0f, pk = 0.0f;
        for (unsigned i = 0; i < CFX_RV_N; ++i) {
            float ph = r->lfo_ph[i];
            float d = (float)r->len[i] + r->depth * cfx_rs_para(ph);
            r->lfo_ph[i] = cfx_phase_step(ph, r->lfo_inc[i]);
            float y = cfx_rs_tap_herm(r->line[i], lmask, r->w[i], d, r->fill);
            r->lp[i] = cfx_flush(y + r->pole[i] * (r->lp[i] - y)); /* (1 - p) y + p lp */
            float v = r->g[i] * r->lp[i];
            yy[i] = v;
            ol += cfx_rv_sign_l[i] * v;
            orr += cfx_rv_sign_r[i] * v;
            pk += cfx_absf(v);
        }
        if (pk > r->blk_peak) r->blk_peak = pk;
        cfx_rs_hadamard8(yy);
        for (unsigned i = 0; i < CFX_RV_N; ++i) {
            float inj = r->nrm_c * (wv[0] * cfx_rv_sign_l[i] + wv[1] * cfx_rv_sign_r[i]);
            cfx_dl_put(r->line[i], lmask, &r->w[i], cfx_flush(0.35355339f * yy[i] + inj));
        }
        r->lp_s[0] = cfx_flush(r->lp_s[0] + r->a_lp * (ol - r->lp_s[0]));
        out[0][n] = xl * dry + r->wet_g * r->lp_s[0];
        if (stereo) {
            r->lp_s[1] = cfx_flush(r->lp_s[1] + r->a_lp * (orr - r->lp_s[1]));
            out[1][n] = xr * dry + r->wet_g * r->lp_s[1];
        }
        cfx_rs_fill_step(&r->fill);
        ++p->tick;
    }
}
static unsigned cfx_reverb_latency(const struct cfx_processor *p) {
    (void)p;
    return 0u;
}
static const struct cfx_vtbl cfx_reverb_vtbl = {CFX_REVERB, "reverb", sizeof(struct cfx_reverb), cfx_reverb_prepare, cfx_reverb_reset,
                                          cfx_reverb_set_parameter, cfx_reverb_process, cfx_reverb_latency};

static inline struct cfx_processor *cfx_reverb_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_reverb)) return NULL;
    struct cfx_reverb *e = (struct cfx_reverb *)mem;
    cfx_base_attach(&e->base, &cfx_reverb_vtbl);
    return &e->base;
}

#endif /* CFX_REVERB_H */
