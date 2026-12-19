/* Auto Tune: pitch correction Color FX. A YIN pitch tracker on a decimated mono sum finds the pitch of the input, a note
 * chooser snaps it to the nearest note of the chosen scale, and the difference (the correction, in semitones) moves the
 * shared pitch shifter (cfx_pitchshift.h) through a smoother whose speed is the retune speed.
 * COLOR is the correction amount (neutral centre = dry, either direction raises it); PARAM is the retune speed (low =
 * slow and natural, high = instant "hard tune"); X0 the scale, X1 the key, X2 the reference tuning. See params/auto_tune.md.
 * Keep struct cfx_auto_tune (first member `base`), cfx_auto_tune_create() and the vtable. */
#ifndef CFX_AUTO_TUNE_H
#define CFX_AUTO_TUNE_H

#include "cfx_pitchshift.h"

#define CFX_AT_RING 512u /* decimated ring (doubled in memory so a window is contiguous) */
#define CFX_AT_MAXLAG 256u

/* Every tunable number of Auto Tune. */
static const struct cfx_at_cfg {
    int lo, hi;            /* neutral band of the 8-bit colour code */
    float amount_full;     /* |bipolar colour| at which the correction is complete */
    float amount_s;        /* smoothing of the amount */
    float retune_slow_s;   /* PARAM 0: retune time constant */
    float retune_oct;      /* octaves faster at PARAM 1 (time = slow * 2^-oct) */
    float release_min_s;   /* the correction fades to zero no faster than this */
    float dec_hz;          /* decimation low-pass cut-off */
    float dec_q1, dec_q2;  /* 4th-order Butterworth */
    float hop_s;           /* analysis interval */
    float f_low, f_high;   /* pitch range searched, Hz */
    float yin_thresh;      /* absolute threshold of the normalised difference function */
    float rms_gate;        /* window rms below this is unvoiced (silence) */
    unsigned stable_frames; /* consecutive consistent voiced frames before a correction is made */
    float stable_semi;     /* frame to frame consistency, semitones */
    float onset_semi;      /* a jump larger than this starts a new note: smoothing restarts */
    float pitch_follow;    /* per-frame smoothing of the pitch estimate */
    float hyst_semi;       /* the current note is kept until another is this much nearer */
    float hold_s;          /* the last correction is held through an unvoiced gap this long */
    float max_corr;        /* largest correction, semitones */
    float tune_cents;      /* X2 span: +- half of this */
} cfx_at_cfg = {127, 128, 0.7f, 0.02f, 0.4f, 7.06f, 0.08f, 2000.0f, 0.5412f, 1.3066f, 0.008f, 110.0f, 1100.0f, 0.08f, 0.004f, 5u, 0.35f, 1.2f, 0.8f, 0.2f, 0.12f, 1.5f, 100.0f};

/* Scales as bit masks over the 12 pitch classes above the key (bit 0 = the key). X0 picks one of the five, nearest wins, so the
 * default 0.5 is chromatic. */
static const unsigned cfx_at_scales[5] = {0xAB5u /* major */, 0x5ADu /* natural minor */, 0xFFFu /* chromatic */,
                                          0x295u /* major pentatonic */, 0x4A9u /* minor pentatonic */};

struct cfx_auto_tune {
    struct cfx_processor base;
    struct cfx_ps ps;
    struct cfx_sm amount, corr;
    struct cfx_biquad dlp[2];
    unsigned dec, fs_d, tmin, tmax, win, hop, dcount, hcount, filled, dw;
    float ds[CFX_AT_RING * 2u];
    float yin[CFX_AT_MAXLAG];
    /* tracker state */
    unsigned stable, unv_frames, have_note;
    int note;
    float m_prev, m_s;
    /* controls */
    unsigned scale, key;
    float tune_cents, retune_s;
};

static inline float cfx_at_amount(float colour) {
    float b = cfx_absf(cfx_bipolar(colour, cfx_at_cfg.lo, cfx_at_cfg.hi));
    return cfx_minf(1.0f, b / cfx_at_cfg.amount_full);
}
static inline float cfx_at_retune(float param) { return cfx_at_cfg.retune_slow_s * cfx_exp2f(-param * cfx_at_cfg.retune_oct); }

/* Nearest note (MIDI number) of the scale to pitch m, ties to the lower one. */
static inline int cfx_at_snap(float m, unsigned key, unsigned scale_mask) {
    int base = (int)cfx_floorf(m);
    int best = base;
    float bd = 1.0e9f;
    for (int n = base - 2; n <= base + 3; ++n) {
        int pc = (n - (int)key) % 12;
        if (pc < 0) pc += 12;
        if (!((scale_mask >> pc) & 1u)) continue;
        float d = cfx_absf(m - (float)n);
        if (d < bd) { bd = d; best = n; }
    }
    return best;
}
static inline int cfx_at_in_scale(int n, unsigned key, unsigned scale_mask) {
    int pc = (n - (int)key) % 12;
    if (pc < 0) pc += 12;
    return (int)((scale_mask >> pc) & 1u);
}

/* One analysis frame over the newest `need` decimated samples. Returns 1 and the pitch in MIDI units when voiced. */
static inline int cfx_at_yin(struct cfx_auto_tune *a, float *midi) {
    const unsigned W = a->win, tmax = a->tmax, need = W + tmax;
    const float *x = a->ds + ((a->dw - need) & (CFX_AT_RING - 1u));
    const float *xw = x + tmax; /* the newest W samples; xw[k - tau] is the lagged copy */
    float e0 = 0.0f;
    for (unsigned k = 0; k < W; ++k) e0 += xw[k] * xw[k];
    if (cfx_sqrtf(e0 / (float)W) < cfx_at_cfg.rms_gate) return 0;
    float run = 0.0f;
    a->yin[0] = 1.0f;
    for (unsigned t = 1; t < tmax; ++t) {
        float d = 0.0f;
        const float *xl = xw - t;
        for (unsigned k = 0; k < W; ++k) {
            float df = xw[k] - xl[k];
            d += df * df;
        }
        run += d;
        a->yin[t] = run > 1.0e-12f ? d * (float)t / run : 1.0f;
    }
    unsigned tau = 0;
    for (unsigned t = a->tmin < 2u ? 2u : a->tmin; t + 1u < tmax; ++t) {
        if (a->yin[t] < cfx_at_cfg.yin_thresh) {
            while (t + 2u < tmax && a->yin[t + 1u] < a->yin[t]) ++t;
            tau = t;
            break;
        }
    }
    /* A minimum at the edge has no right-hand support and is usually a subharmonic or a mixed partial. */
    if (tau == 0u || tau + 4u >= tmax) return 0;
    float ta = (float)tau;
    float y0 = a->yin[tau - 1u], y1 = a->yin[tau], y2 = a->yin[tau + 1u];
    float den = y0 - 2.0f * y1 + y2;
    if (den > 1.0e-9f) ta += cfx_clampf(0.5f * (y0 - y2) / den, -1.0f, 1.0f);
    float f = (float)a->fs_d / ta;
    *midi = 69.0f + 12.0f * (cfx_log2f(f * (1.0f / 440.0f)) - a->tune_cents * (1.0f / 1200.0f));
    return 1;
}

/* After an analysis frame: voicing logic, note choice, correction target. */
static inline void cfx_at_frame(struct cfx_auto_tune *a) {
    const struct cfx_at_cfg *c = &cfx_at_cfg;
    float m = 0.0f;
    int voiced = cfx_at_yin(a, &m);
    unsigned hold_frames = (unsigned)(c->hold_s / c->hop_s + 0.5f);
    if (voiced) {
        const int stable_frame = a->stable > 0u && cfx_absf(m - a->m_prev) < c->stable_semi;
        if (stable_frame) ++a->stable;
        else a->stable = 1u;
        if (stable_frame && a->stable >= c->stable_frames) a->unv_frames = 0u;
        a->m_prev = m;
        if (a->stable >= c->stable_frames) {
            if (!a->have_note || cfx_absf(m - a->m_s) > c->onset_semi) {
                a->m_s = m;
                a->have_note = 1u;
            } else {
                a->m_s += c->pitch_follow * (m - a->m_s);
            }
            const unsigned mask = cfx_at_scales[a->scale];
            int nn = cfx_at_snap(a->m_s, a->key, mask);
            if (a->note > 0 && cfx_at_in_scale(a->note, a->key, mask) &&
                cfx_absf(a->m_s - (float)a->note) <= cfx_absf(a->m_s - (float)nn) + c->hyst_semi)
                nn = a->note;
            a->note = nn;
            float corr = cfx_clampf((float)nn - a->m_s, -c->max_corr, c->max_corr);
            cfx_sm_time(&a->corr, a->retune_s, a->base.rate);
            cfx_sm_set(&a->corr, corr);
        }
    } else {
        a->stable = 0u;
        if (a->unv_frames < 1000000u) ++a->unv_frames;
        if (a->unv_frames == hold_frames + 1u) {
            /* the gap outlasted the hold: let the correction go, slowly, and forget the note */
            cfx_sm_time(&a->corr, cfx_maxf(a->retune_s, c->release_min_s), a->base.rate);
            cfx_sm_set(&a->corr, 0.0f);
            a->have_note = 0u;
            a->note = 0;
        }
    }
}

static inline void cfx_at_state_clear(struct cfx_auto_tune *a) {
    a->dw = a->dcount = a->hcount = a->filled = 0u;
    /* The ring and YIN scratch are overwritten before they can be read after a reset. Keeping the fill count at zero
     * avoids adding more than the pitch shifter's 64 KiB reset budget on the audio thread. */
    cfx_bq_clear(&a->dlp[0]);
    cfx_bq_clear(&a->dlp[1]);
    a->stable = a->unv_frames = a->have_note = 0u;
    a->note = 0;
    a->m_prev = a->m_s = 0.0f;
}
static inline void cfx_at_controls(struct cfx_auto_tune *a) {
    struct cfx_processor *p = &a->base;
    a->scale = (unsigned)cfx_roundf(p->param[CFX_P_X0] * 4.0f);
    if (a->scale > 4u) a->scale = 4u;
    a->key = ((unsigned)cfx_roundf(p->param[CFX_P_X1] * 11.0f) + 6u) % 12u;
    a->tune_cents = (p->param[CFX_P_X2] - 0.5f) * cfx_at_cfg.tune_cents;
    a->retune_s = cfx_at_retune(p->param[CFX_P_PARAM]);
}
static inline void cfx_at_setup(struct cfx_auto_tune *a) {
    struct cfx_processor *p = &a->base;
    const struct cfx_at_cfg *c = &cfx_at_cfg;
    const unsigned rate = p->rate;
    cfx_ps_prepare(&a->ps, rate, p->channels);
    a->dec = rate >= 66000u ? 8u : 4u;
    a->fs_d = rate / a->dec;
    a->tmax = (unsigned)((float)a->fs_d / c->f_low) + 1u;
    if (a->tmax > CFX_AT_MAXLAG - 1u) a->tmax = CFX_AT_MAXLAG - 1u;
    a->tmin = (unsigned)((float)a->fs_d / c->f_high);
    /* Two lag ranges are needed for reliable YIN minima on low notes and mixed material. */
    a->win = 2u * a->tmax;
    a->hop = (unsigned)(c->hop_s * (float)a->fs_d + 0.5f);
    cfx_bq_set(&a->dlp[0], CFX_BQ_LP, c->dec_hz, c->dec_q1, 0.0f, rate);
    cfx_bq_set(&a->dlp[1], CFX_BQ_LP, c->dec_hz, c->dec_q2, 0.0f, rate);
    cfx_at_state_clear(a);
    cfx_at_controls(a);
    cfx_sm_init(&a->amount, cfx_at_amount(p->param[CFX_P_COLOR]), c->amount_s, rate);
    cfx_sm_init(&a->corr, 0.0f, a->retune_s, rate);
}

static int cfx_auto_tune_prepare(struct cfx_processor *p, unsigned rate, unsigned max_block, unsigned channels) {
    struct cfx_auto_tune *e = (struct cfx_auto_tune *)p;
    if (cfx_base_prepare(p, rate, max_block, channels) != 0) return -1;
    cfx_at_setup(e);
    return 0;
}
static void cfx_auto_tune_reset(struct cfx_processor *p) {
    struct cfx_auto_tune *e = (struct cfx_auto_tune *)p;
    if (p->rate == 0u) return;
    cfx_base_reset(p);
    cfx_ps_reset(&e->ps);
    cfx_at_state_clear(e);
    cfx_at_controls(e);
    cfx_sm_init(&e->amount, cfx_at_amount(p->param[CFX_P_COLOR]), cfx_at_cfg.amount_s, p->rate);
    cfx_sm_init(&e->corr, 0.0f, e->retune_s, p->rate);
}
static void cfx_auto_tune_set_parameter(struct cfx_processor *p, int id, float v) {
    struct cfx_auto_tune *e = (struct cfx_auto_tune *)p;
    if (!cfx_base_set(p, id, v)) return;
    if (p->rate == 0u) return;
    if (id == CFX_P_COLOR) cfx_sm_set(&e->amount, cfx_at_amount(p->param[CFX_P_COLOR]));
    else if (id == CFX_P_PARAM || id == CFX_P_X0 || id == CFX_P_X1 || id == CFX_P_X2) cfx_at_controls(e);
}
static void cfx_auto_tune_process(struct cfx_processor *p, const float *const *in, float *const *out, unsigned frames) {
    struct cfx_auto_tune *e = (struct cfx_auto_tune *)p;
    if (p->rate == 0u) {
        cfx_copy_through(p, in, out, frames);
        return;
    }
    if (frames == 0u) return;
    if (cfx_base_take_fresh(p)) {
        cfx_sm_snap(&e->amount);
        cfx_sm_snap(&e->corr);
    }
    const unsigned nch = p->channels, need = e->win + e->tmax;
    for (unsigned i = 0; i < frames; ++i) {
        float l = cfx_ps_clean(in[0][i]), r = nch > 1u ? cfx_ps_clean(in[1][i]) : 0.0f, ol, orr = 0.0f;
        /* tracker feed: mono sum, low-passed, every dec-th sample into the ring */
        float s = l;
        if (nch > 1u) s = 0.5f * (s + r);
        s = cfx_bq_run(&e->dlp[1], cfx_bq_run(&e->dlp[0], s));
        if (++e->dcount >= e->dec) {
            e->dcount = 0u;
            unsigned k = e->dw & (CFX_AT_RING - 1u);
            e->ds[k] = s;
            e->ds[k + CFX_AT_RING] = s;
            ++e->dw;
            if (e->filled < need) ++e->filled;
            if (++e->hcount >= e->hop) {
                e->hcount = 0u;
                if (e->filled >= need) cfx_at_frame(e);
            }
        }
        float amount = cfx_sm_step(&e->amount);
        float corr = cfx_sm_step(&e->corr);
        cfx_ps_run_guarded(&e->ps, l, r, amount * corr, &ol, &orr);
        out[0][i] = ol;
        if (nch > 1u) out[1][i] = orr;
    }
    p->tick += frames;
}
static unsigned cfx_auto_tune_latency(const struct cfx_processor *p) {
    const struct cfx_auto_tune *e = (const struct cfx_auto_tune *)p;
    return p->rate ? cfx_ps_latency(&e->ps) : 0u;
}
static const struct cfx_vtbl cfx_auto_tune_vtbl = {CFX_AUTO_TUNE, "auto_tune", sizeof(struct cfx_auto_tune), cfx_auto_tune_prepare, cfx_auto_tune_reset,
                                          cfx_auto_tune_set_parameter, cfx_auto_tune_process, cfx_auto_tune_latency};

static inline struct cfx_processor *cfx_auto_tune_create(void *mem, size_t mem_size) {
    if (!mem || mem_size < sizeof(struct cfx_auto_tune)) return NULL;
    struct cfx_auto_tune *e = (struct cfx_auto_tune *)mem;
    cfx_base_attach(&e->base, &cfx_auto_tune_vtbl);
    return &e->base;
}

#endif /* CFX_AUTO_TUNE_H */
