/* cfx_music: a deterministic, copyright-free, music-like stereo test signal (original material, synthesised here).
 *
 * House / techno at 124 BPM in A minor: kick, clap, closed and open hats, a rolling bass, chord stabs, a pad, a lead
 * arpeggio through a ping-pong delay, a noise riser, a sparse breakdown section. Sub bass (about 45 Hz) to hats above
 * 16 kHz, transients and sustained notes, stereo width on pads, hats, stabs and clap. After the mix the level is set so the
 * peak is -3 dBFS and the RMS about -14 dBFS (a soft limiter and a bisection on the pre-gain).
 *
 * Structure by clip length: up to 12 s, a 64-step cycle (4 bars, 7.7 s): full groove, then a sparse section of 24 steps
 * (2.9 s: pad, quiet hats, a few lead notes with delay tails, and a riser over its last 8 steps), then the groove returns
 * on a beat. Longer clips use a 128-step cycle (15.5 s) with a 48-step (5.8 s) breakdown. 16 steps = one bar.
 *
 * Determinism: float arithmetic with the module primitives (cfx_sin_turns, cfx_exp2f, xorshift noise, SVF, biquad) and
 * double only for step timing and the final level sums, no libm. Built with -ffp-contract=off the output is bit-identical on
 * armhf and arm64 (the harness test compares hashes). The signal depends on (rate, length, seed) only.
 *
 * Host code: the render allocates its delay buffers with malloc; the module headers stay allocation-free. */
#ifndef CFX_MUSIC_H
#define CFX_MUSIC_H

#include <stdlib.h>

#include "../cfx_prim.h"

#define CFX_MUSIC_BPM 124.0

struct cfx_m_env { float v, dec, up; int att; };
static inline float cfx_m_dec(float tau_s, float fr) { return cfx_exp2f(-1.4426950f / (tau_s * fr)); }
static inline void cfx_m_trig(struct cfx_m_env *e, float dec, float att_samples) {
    e->dec = dec;
    if (att_samples < 1.0f) { e->v = 1.0f; e->att = 0; }
    else { e->up = 1.0f / att_samples; e->att = 1; }
}
static inline float cfx_m_env_step(struct cfx_m_env *e) {
    if (e->att) {
        e->v += e->up;
        if (e->v >= 1.0f) { e->v = 1.0f; e->att = 0; }
    } else e->v = cfx_flush(e->v * e->dec);
    return e->v;
}
static inline float cfx_m_midi(float m) { return 440.0f * cfx_exp2f((m - 69.0f) * (1.0f / 12.0f)); }
/* sum over h = 1..nh of sin(2 pi h ph) / h */
static inline float cfx_m_saw(float ph, unsigned nh) {
    float s = 0.0f;
    for (unsigned h = 1; h <= nh; ++h) {
        float t = ph * (float)h;
        t -= (float)(int)t;
        s += cfx_sin_turns(t) / (float)h;
    }
    return s;
}
static inline unsigned cfx_m_nh(float f, unsigned rate, unsigned max) {
    unsigned h = (unsigned)(0.45f * (float)rate / f);
    return h < 1u ? 1u : (h > max ? max : h);
}
static inline size_t cfx_m_step_start(unsigned s, unsigned rate) {
    return (size_t)((double)s * (60.0 / CFX_MUSIC_BPM / 4.0) * (double)rate + 0.5);
}

static inline void cfx_music_normalise(float *l, float *r, size_t n) {
    double lo = -3.0, hi = 4.0; /* log2 of the pre-gain */
    float best = 1.0f;
    for (int it = 0; it < 18; ++it) {
        double mid = 0.5 * (lo + hi);
        float g = cfx_exp2f((float)mid);
        double sum = 0.0;
        float pk = 0.0f;
        for (size_t i = 0; i < n; ++i) {
            float a = 1.5f * cfx_softclip(g * l[i]), b = 1.5f * cfx_softclip(g * r[i]);
            sum += (double)a * (double)a + (double)b * (double)b;
            if (cfx_absf(a) > pk) pk = cfx_absf(a);
            if (cfx_absf(b) > pk) pk = cfx_absf(b);
        }
        if (pk <= 0.0f) return;
        double rms = (double)cfx_sqrtf((float)(sum / (2.0 * (double)n))) * (0.70794578 / (double)pk);
        best = g;
        if (rms < 0.19952623) lo = mid; else hi = mid;
    }
    float pk = 0.0f;
    for (size_t i = 0; i < n; ++i) {
        l[i] = 1.5f * cfx_softclip(best * l[i]);
        r[i] = 1.5f * cfx_softclip(best * r[i]);
        if (cfx_absf(l[i]) > pk) pk = cfx_absf(l[i]);
        if (cfx_absf(r[i]) > pk) pk = cfx_absf(r[i]);
    }
    if (pk > 0.0f) {
        float k = 0.70794578f / pk;
        for (size_t i = 0; i < n; ++i) { l[i] *= k; r[i] *= k; }
    }
}

/* Renders n frames of the stereo mix at `rate` into l and r (caller-owned, n floats each). 0 on success, -1 on no memory. */
static inline int cfx_music_render(float *l, float *r, size_t n, unsigned rate, uint32_t seed) {
    const float fr = (float)rate;
    const unsigned cyc = ((double)n / (double)rate <= 12.0) ? 64u : 128u;
    const unsigned sp_a = cyc / 2u, sp_b = cyc / 8u * 7u; /* sparse section [sp_a, sp_b) */
    const size_t dlen = (size_t)(3.0 * (60.0 / CFX_MUSIC_BPM / 4.0) * (double)rate + 0.5);
    float *dlL = (float *)calloc(dlen, sizeof(float)), *dlR = (float *)calloc(dlen, sizeof(float));
    if (!dlL || !dlR) { free(dlL); free(dlR); return -1; }
    size_t dw = 0;
    uint32_t rng[8];
    for (unsigned i = 0; i < 8u; ++i) { rng[i] = (seed ^ 0x9e3779b9u) * (2u * i + 1u) + 0x1234567u * (i + 1u); if (!rng[i]) rng[i] = 1u; }

    /* voices */
    struct cfx_m_env kick = {0, 0, 0, 0}, duck = {0, 0, 0, 0}, clap = {0, 0, 0, 0}, chh = {0, 0, 0, 0}, ohh = {0, 0, 0, 0};
    struct cfx_m_env bass = {0, 0, 0, 0}, stab = {0, 0, 0, 0}, lead = {0, 0, 0, 0};
    float kph = 0.0f, kpe = 0.0f, kclick = 0.0f;
    const float kpe_dec = cfx_m_dec(0.035f, fr), kclick_dec = cfx_m_dec(0.002f, fr), duck_dec = cfx_m_dec(0.20f, fr);
    unsigned clap_age = 1u << 30;
    float chh_amp = 0.0f, chh_pan = 0.35f;
    struct cfx_biquad hpc, hpoL, hpoR;
    cfx_bq_set(&hpc, CFX_BQ_HP, 7000.0f, 0.7f, 0.0f, rate); cfx_bq_clear(&hpc);
    cfx_bq_set(&hpoL, CFX_BQ_HP, 6000.0f, 0.7f, 0.0f, rate); cfx_bq_clear(&hpoL);
    cfx_bq_set(&hpoR, CFX_BQ_HP, 6000.0f, 0.7f, 0.0f, rate); cfx_bq_clear(&hpoR);
    struct cfx_svf clapL, clapR, risL, risR;
    cfx_svf_set(&clapL, 1300.0f, 1.2f, rate); cfx_svf_clear(&clapL);
    cfx_svf_set(&clapR, 1500.0f, 1.2f, rate); cfx_svf_clear(&clapR);
    cfx_svf_set(&risL, 500.0f, 1.5f, rate); cfx_svf_clear(&risL);
    cfx_svf_set(&risR, 500.0f, 1.5f, rate); cfx_svf_clear(&risR);
    float bph = 0.0f, binc = 0.0f;
    float stab_inc[4], stab_ph[4][2];
    unsigned stab_nh[4];
    float lph = 0.0f, linc = 0.0f, lpan = 0.5f;
    unsigned lnh = 1u;
    float pad_ph[2][4][2], pad_inc[2][4], pad_g[2] = {1.0f, 0.0f}, pad_amp = 0.6f, pad_lfo = 0.0f;
    for (unsigned c = 0; c < 2u; ++c)
        for (unsigned k = 0; k < 4u; ++k) { pad_ph[c][k][0] = 0.13f * (float)(k + 1u); pad_ph[c][k][1] = 0.31f * (float)(k + 1u); }
    memset(stab_ph, 0, sizeof stab_ph);
    for (unsigned k = 0; k < 4u; ++k) { stab_inc[k] = 0.0f; stab_nh[k] = 1u; }
    const float det_up = cfx_exp2f(7.0f / 1200.0f), det_dn = cfx_exp2f(-7.0f / 1200.0f);
    const float pad_k = 1.0f - cfx_sm_coef(0.3f, rate);
    const float chords[2][4] = {{57.0f, 60.0f, 64.0f, 67.0f}, {53.0f, 57.0f, 60.0f, 64.0f}};
    const float arp[8] = {0.0f, 3.0f, 7.0f, 10.0f, 12.0f, 10.0f, 7.0f, 3.0f};
    const float dec_kick = cfx_m_dec(0.11f, fr), dec_clap = cfx_m_dec(0.07f, fr), dec_chh = cfx_m_dec(0.02f, fr);
    const float dec_ohh = cfx_m_dec(0.12f, fr), dec_bass = cfx_m_dec(0.10f, fr), dec_stab = cfx_m_dec(0.16f, fr), dec_lead = cfx_m_dec(0.10f, fr);
    unsigned step = 0u;
    size_t next = 0u, ris_a = 0u, ris_b = 0u;
    int in_riser = 0;
    unsigned cur_chord = 0u;
    int full = 1, sparse = 0;

    for (size_t i = 0; i < n; ++i) {
        while (i >= next) { /* a new 16th step starts at sample `next` */
            unsigned s = step++;
            next = cfx_m_step_start(step, rate);
            unsigned p16 = s % 16u, bar = s / 16u, cp = s % cyc;
            sparse = cp >= sp_a && cp < sp_b;
            full = !sparse;
            cur_chord = (bar / 2u) % 2u;
            if (cp == sp_b - 8u) { in_riser = 1; ris_a = cfx_m_step_start(s, rate); ris_b = cfx_m_step_start(s + 8u, rate); }
            if (cp == sp_b) in_riser = 0;
            float rootm = (bar % 4u) < 2u ? 33.0f : 29.0f;
            if (full) {
                if (p16 % 4u == 0u) { kick.v = 1.0f; kick.att = 0; kph = 0.0f; kpe = 1.0f; kclick = 1.0f; duck.v = 1.0f; duck.att = 0; }
                if (p16 == 4u || p16 == 12u) { clap_age = 0u; }
                if (p16 % 4u == 2u) { cfx_m_trig(&ohh, dec_ohh, 2.0f); }
                else { chh_amp = (p16 % 4u == 1u) ? 0.55f : ((p16 % 4u == 3u) ? 0.8f : 0.35f); chh_pan = chh_pan > 0.5f ? 0.3f : 0.7f; cfx_m_trig(&chh, dec_chh, 2.0f); }
                if (p16 == 2u || p16 == 3u || p16 == 6u || p16 == 10u || p16 == 11u || p16 == 14u) {
                    float m = rootm + ((p16 == 3u || p16 == 11u) ? 12.0f : 0.0f) + (p16 == 14u ? 7.0f : 0.0f);
                    binc = cfx_m_midi(m) / fr;
                    cfx_m_trig(&bass, dec_bass, 0.003f * fr);
                }
                if (p16 == 3u || p16 == 6u || p16 == 11u) {
                    for (unsigned k = 0; k < 4u; ++k) { float f = 2.0f * cfx_m_midi(chords[cur_chord][k]); stab_inc[k] = f / fr; stab_nh[k] = cfx_m_nh(f, rate, 6u); }
                    cfx_m_trig(&stab, dec_stab, 0.002f * fr);
                }
                if (cp >= 16u && p16 % 2u == 0u) {
                    float m = 69.0f + arp[(s / 2u) % 8u] - (cur_chord ? 4.0f : 0.0f);
                    float f = cfx_m_midi(m);
                    linc = f / fr; lnh = cfx_m_nh(f, rate, 8u);
                    lpan = ((s / 2u) % 2u) ? 0.7f : 0.3f;
                    cfx_m_trig(&lead, dec_lead, 0.002f * fr);
                }
            } else {
                if (p16 % 4u == 2u) { chh_amp = 0.3f; chh_pan = chh_pan > 0.5f ? 0.35f : 0.65f; cfx_m_trig(&chh, dec_chh, 2.0f); }
                if (p16 % 8u == 0u) {
                    float m = 69.0f + arp[(s / 4u) % 8u] - (cur_chord ? 4.0f : 0.0f);
                    float f = cfx_m_midi(m);
                    linc = f / fr; lnh = cfx_m_nh(f, rate, 8u); lpan = 0.5f;
                    cfx_m_trig(&lead, dec_lead, 0.002f * fr);
                }
            }
            /* pad frequencies of both chords */
            for (unsigned c = 0; c < 2u; ++c)
                for (unsigned k = 0; k < 4u; ++k) pad_inc[c][k] = cfx_m_midi(chords[c][k] - 12.0f) / fr;
        }

        /* ---- per sample ---- */
        float ol = 0.0f, orr = 0.0f;
        /* kick */
        {
            float kenv = kick.v;
            kick.v = cfx_flush(kick.v * dec_kick);
            float fk = 46.0f + 120.0f * kpe;
            kph = cfx_phase_step(kph, fk / fr);
            kpe = cfx_flush(kpe * kpe_dec);
            kclick = cfx_flush(kclick * kclick_dec);
            float k = (cfx_sin_turns(kph) * kenv + 0.25f * kclick * cfx_rng_f(&rng[0])) * 0.95f;
            ol += k; orr += k;
        }
        float duckv = 1.0f - 0.7f * duck.v;
        duck.v = cfx_flush(duck.v * duck_dec);
        /* clap */
        {
            if (clap_age == 0u || clap_age == (unsigned)(0.009f * fr) || clap_age == (unsigned)(0.018f * fr)) clap.v = 1.0f;
            if (clap_age < (1u << 30)) ++clap_age;
            clap.v = cfx_flush(clap.v * dec_clap);
            float lp, bp, hp, nl = cfx_rng_f(&rng[1]), nr = cfx_rng_f(&rng[2]);
            cfx_svf_run(&clapL, nl, &lp, &bp, &hp);
            float cl = bp * clap.v * 0.9f;
            cfx_svf_run(&clapR, nr, &lp, &bp, &hp);
            float cr = bp * clap.v * 0.9f;
            ol += 0.45f * cl + 0.2f * cr; orr += 0.45f * cr + 0.2f * cl;
        }
        /* hats */
        {
            float he = cfx_m_env_step(&chh);
            float hn = cfx_bq_run(&hpc, cfx_rng_f(&rng[3])) * he * chh_amp * 0.35f;
            ol += hn * (1.0f - chh_pan); orr += hn * chh_pan;
            float oe = cfx_m_env_step(&ohh);
            float oL = cfx_bq_run(&hpoL, cfx_rng_f(&rng[4])) * oe * 0.22f, oR = cfx_bq_run(&hpoR, cfx_rng_f(&rng[5])) * oe * 0.22f;
            ol += oL; orr += oR;
        }
        /* bass (sub plus a few harmonics, ducked by the kick) */
        {
            float be = cfx_m_env_step(&bass);
            bph = cfx_phase_step(bph, binc);
            float h2 = bph * 2.0f; h2 -= (float)(int)h2;
            float h3 = bph * 3.0f; h3 -= (float)(int)h3;
            float b = (cfx_sin_turns(bph) + 0.45f * cfx_sin_turns(h2) + 0.2f * cfx_sin_turns(h3)) * be * duckv * 0.55f;
            b = cfx_softclip(b) * 1.5f;
            ol += b; orr += b;
        }
        /* stabs: four notes, left and right detuned, six harmonics */
        {
            float se = cfx_m_env_step(&stab);
            if (se > 1.0e-4f) {
                float sl = 0.0f, sr = 0.0f;
                for (unsigned k = 0; k < 4u; ++k) {
                    stab_ph[k][0] = cfx_phase_step(stab_ph[k][0], stab_inc[k] * det_dn);
                    stab_ph[k][1] = cfx_phase_step(stab_ph[k][1], stab_inc[k] * det_up);
                    sl += cfx_m_saw(stab_ph[k][0], stab_nh[k]);
                    sr += cfx_m_saw(stab_ph[k][1], stab_nh[k]);
                }
                float g = se * duckv * 0.075f;
                ol += sl * g; orr += sr * g;
            }
        }
        /* pad: two chords crossfaded, slow tremolo, detuned left and right */
        {
            pad_lfo = cfx_phase_step(pad_lfo, 0.15f / fr);
            float target = sparse ? 1.0f : 0.55f;
            pad_amp += (target - pad_amp) * (1.0f - pad_k);
            float pl = 0.0f, pr = 0.0f;
            float want[2] = {cur_chord == 0u ? 1.0f : 0.0f, cur_chord == 0u ? 0.0f : 1.0f};
            for (unsigned c = 0; c < 2u; ++c) {
                pad_g[c] = pad_g[c] + (want[c] - pad_g[c]) * (1.0f - pad_k);
            }
            for (unsigned c = 0; c < 2u; ++c) {
                if (pad_g[c] < 1.0e-4f) continue;
                float cl = 0.0f, cr = 0.0f;
                for (unsigned k = 0; k < 4u; ++k) {
                    pad_ph[c][k][0] = cfx_phase_step(pad_ph[c][k][0], pad_inc[c][k] * det_dn);
                    pad_ph[c][k][1] = cfx_phase_step(pad_ph[c][k][1], pad_inc[c][k] * det_up);
                    for (unsigned h = 1; h <= 3u; ++h) {
                        float a = (h == 1u) ? 1.0f : (h == 2u ? 0.45f : 0.2f);
                        float t0 = pad_ph[c][k][0] * (float)h, t1 = pad_ph[c][k][1] * (float)h;
                        t0 -= (float)(int)t0; t1 -= (float)(int)t1;
                        cl += a * cfx_sin_turns(t0); cr += a * cfx_sin_turns(t1);
                    }
                }
                pl += cl * pad_g[c]; pr += cr * pad_g[c];
            }
            float trem = 0.85f + 0.15f * cfx_sin_turns(pad_lfo);
            float g = pad_amp * trem * duckv * 0.035f;
            ol += pl * g; orr += pr * g;
        }
        /* lead: saw-like pluck into a ping-pong delay */
        {
            float le = cfx_m_env_step(&lead);
            float ls = 0.0f;
            if (le > 1.0e-4f) {
                lph = cfx_phase_step(lph, linc);
                ls = cfx_m_saw(lph, lnh) * le * 0.16f;
            } else lph = cfx_phase_step(lph, linc);
            float dL = dlL[dw], dR = dlR[dw];
            dlL[dw] = ls * (1.0f - lpan) * 2.0f + 0.42f * dR;
            dlR[dw] = ls * lpan * 2.0f + 0.42f * dL;
            if (++dw >= dlen) dw = 0u;
            ol += ls * (1.0f - lpan) * 2.0f * 0.7f + 0.55f * dL;
            orr += ls * lpan * 2.0f * 0.7f + 0.55f * dR;
        }
        /* riser */
        if (in_riser && i >= ris_a) {
            float prog = (float)(i - ris_a) / (float)(ris_b - ris_a);
            if (prog > 1.0f) prog = 1.0f;
            if (((i - ris_a) & 15u) == 0u) {
                float fc = 400.0f * cfx_exp2f(4.4f * prog);
                cfx_svf_set(&risL, fc, 1.5f, rate);
                cfx_svf_set(&risR, fc * 1.06f, 1.5f, rate);
            }
            float lp, bp, hp;
            cfx_svf_run(&risL, cfx_rng_f(&rng[6]), &lp, &bp, &hp);
            float rl = bp;
            cfx_svf_run(&risR, cfx_rng_f(&rng[7]), &lp, &bp, &hp);
            float g = prog * prog * 0.9f;
            ol += rl * g; orr += bp * g;
        }
        l[i] = ol;
        r[i] = orr;
    }
    free(dlL);
    free(dlR);
    cfx_music_normalise(l, r, n);
    return 0;
}

#endif /* CFX_MUSIC_H */
