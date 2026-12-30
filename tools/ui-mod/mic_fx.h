/* EngineX Mic FX (#493): Reverb or beat Echo on the microphone, for SC LIVE 2, SC LIVE 4 and the three Mixstreams (#589).
 *
 * EngineX's own effect, off by default; Engine's own Mic FX is not used or touched. The microphone's own signal always passes at
 * full level and without delay; the effect is added to it. Header-only C11 for the audio callback: no allocation, no lock, no
 * libm. The delay memory (sc_mfx_bytes) comes from the settings thread, once, when the effect is first switched on.
 *
 * Reverb: a mono Schroeder reverb with damped feedback (four combs, two all-passes, a second set of taps for the right side).
 * Echo: one delay of a chosen part of a beat with a darkened feedback; a new delay time is reached by a 60 ms cross-fade. */
#ifndef SC_MIC_FX_H
#define SC_MIC_FX_H

#include <stdint.h>
#include <stddef.h>

enum { SC_MFX_OFF, SC_MFX_REVERB, SC_MFX_ECHO };
#define SC_MFX_MAX_RATE 96000u
#define SC_MFX_ECHO_SECONDS 2u
#define SC_MFX_COMBS 4
#define SC_MFX_ALLPASS 2

/* Microseconds, mutually prime once turned into samples closely enough for speech. */
static const unsigned sc_mfx_comb_us[SC_MFX_COMBS] = {29700, 37100, 41100, 43700};
static const unsigned sc_mfx_allpass_us[SC_MFX_ALLPASS] = {5000, 1700};
#define SC_MFX_SPREAD_US 900u /* the right side reads the combs this much earlier */

struct sc_mfx {
    float *mem;       /* sc_mfx_bytes() of zeroed memory, or NULL: the block passes */
    unsigned rate;
    int type;         /* what the memory holds now */
    float wet;        /* the glide of the wet level */
    float feedback;   /* the glide of the feedback: a step in it would be written into the delay line and heard as a click */
    float send;       /* the glide of the input into the effect: 0 lets a switched-off effect ring out */
    unsigned pos;     /* echo write position */
    unsigned cpos[SC_MFX_COMBS], apos[SC_MFX_ALLPASS];
    float damp[SC_MFX_COMBS], tone;
    unsigned delay, next; /* echo delay in samples: current, and the one being faded in */
    float fade;       /* 0..1 from delay to next */
    float a_glide, a_damp;
    unsigned silent;  /* frames the effect has been quiet */
};

struct sc_mfx_params {
    int type;         /* SC_MFX_* */
    float amount;     /* 0..1 */
    float seconds;    /* echo time */
};

static inline size_t sc_mfx_samples(unsigned us, unsigned rate) { return (size_t)((uint64_t)us * rate / 1000000u) + 1; }
static inline size_t sc_mfx_echo_samples(void) { return (size_t)SC_MFX_ECHO_SECONDS * SC_MFX_MAX_RATE + 1; }
static inline size_t sc_mfx_comb_room(unsigned i) { return sc_mfx_samples(sc_mfx_comb_us[i], SC_MFX_MAX_RATE); }
static inline size_t sc_mfx_allpass_room(unsigned i) { return sc_mfx_samples(sc_mfx_allpass_us[i], SC_MFX_MAX_RATE); }
/* Reverb and echo share the memory; the echo is the larger one. */
static inline size_t sc_mfx_bytes(void)
{
    size_t reverb = 0;
    for (unsigned i = 0; i < SC_MFX_COMBS; i++) reverb += sc_mfx_comb_room(i);
    for (unsigned i = 0; i < SC_MFX_ALLPASS; i++) reverb += sc_mfx_allpass_room(i);
    size_t echo = sc_mfx_echo_samples();
    return (echo > reverb ? echo : reverb) * sizeof(float);
}

static inline float sc_mfx_flush(float v) { return v < 1e-15f && v > -1e-15f ? 0.0f : v; }
static inline float sc_mfx_soft(float v) /* the feedback path can never run away */
{
    if (!(v < 4.0f && v > -4.0f)) return v > 0.0f ? 1.0f : v < 0.0f ? -1.0f : 0.0f;
    if (v > 1.0f) return 1.0f;
    if (v < -1.0f) return -1.0f;
    return v;
}

/* Clears at most `room` samples a call: a type change clears the memory over a few blocks instead of in one. */
#define SC_MFX_CLEAR 4096u

static inline void sc_mfx_restart(struct sc_mfx *s, int type)
{
    s->type = type;
    s->pos = 0;
    for (unsigned i = 0; i < SC_MFX_COMBS; i++) { s->cpos[i] = 0; s->damp[i] = 0.0f; }
    for (unsigned i = 0; i < SC_MFX_ALLPASS; i++) s->apos[i] = 0;
    s->tone = 0.0f;
    s->wet = s->send = s->feedback = 0.0f;
    s->delay = s->next = 0;
    s->fade = 0.0f;
    s->silent = 0;
}

/* Mixes the effect of the microphone pair (in) into out, which may not be in; both are planar, frames long. Returns 0 when there was
 * nothing to do and out was not written (the caller keeps Engine's own pointers), 1 when out holds the block. *clear is the cursor
 * of the memory still to be cleared after a type change (samples). */
static inline int sc_mfx_block(struct sc_mfx *s, const struct sc_mfx_params *p, const float *inl, const float *inr, float *outl, float *outr,
                               unsigned frames, unsigned rate, size_t *clear)
{
    if (!s || !s->mem || !inl || !inr || !outl || !outr || !frames) return 0;
    if (!rate || rate > SC_MFX_MAX_RATE) return 0;
    if (*clear) { /* a new effect starts in empty memory */
        size_t n = *clear < SC_MFX_CLEAR ? *clear : SC_MFX_CLEAR;
        volatile float *m = s->mem + (*clear - n);
        for (size_t i = 0; i < n; i++) m[i] = 0.0f;
        *clear -= n;
        return 0;
    }
    if (s->rate != rate) {
        s->rate = rate;
        /* 1 - exp(-x) for small x */
        float x = 6.2831853f * 12.0f / (float)rate;
        s->a_glide = x / (1.0f + 0.5f * x);
        x = 6.2831853f * 4500.0f / (float)rate;
        s->a_damp = x / (1.0f + 0.5f * x);
        if (s->a_damp > 0.9f) s->a_damp = 0.9f;
        if (s->type != SC_MFX_OFF) { sc_mfx_restart(s, SC_MFX_OFF); *clear = sc_mfx_bytes() / sizeof(float); return 0; }
    }
    int want = p->type == SC_MFX_REVERB || p->type == SC_MFX_ECHO ? p->type : SC_MFX_OFF;
    if (s->type == SC_MFX_OFF) {
        if (want == SC_MFX_OFF) return 0;
        sc_mfx_restart(s, want);
    }
    const int on = want == s->type;
    float amount = p->amount < 0.0f ? 0.0f : p->amount > 1.0f ? 1.0f : p->amount;
    const float send_to = on ? 1.0f : 0.0f, wet_to = want != SC_MFX_OFF && !on ? 0.0f : s->type == SC_MFX_REVERB ? 0.9f * amount : 0.8f * amount;
    const float ag = s->a_glide, ad = s->a_damp;
    float wet = s->wet, send = s->send, fb = s->feedback, peak = 0.0f;
    if (s->type == SC_MFX_REVERB) {
        float *buf[SC_MFX_COMBS], *ap[SC_MFX_ALLPASS], *m = s->mem;
        unsigned len[SC_MFX_COMBS], alen[SC_MFX_ALLPASS], spread = (unsigned)sc_mfx_samples(SC_MFX_SPREAD_US, rate);
        for (unsigned i = 0; i < SC_MFX_COMBS; i++) { buf[i] = m; m += sc_mfx_comb_room(i); len[i] = (unsigned)sc_mfx_samples(sc_mfx_comb_us[i], rate); }
        for (unsigned i = 0; i < SC_MFX_ALLPASS; i++) { ap[i] = m; m += sc_mfx_allpass_room(i); alen[i] = (unsigned)sc_mfx_samples(sc_mfx_allpass_us[i], rate); }
        const float fb_to = 0.70f + 0.16f * amount; /* about 0.8 s to 2 s */
        for (unsigned n = 0; n < frames; n++) {
            wet += ag * (wet_to - wet);
            send += ag * (send_to - send);
            fb += ag * (fb_to - fb);
            float x = (inl[n] + inr[n]) * 0.5f * send * 0.25f, l = 0.0f, r = 0.0f;
            for (unsigned i = 0; i < SC_MFX_COMBS; i++) {
                unsigned q = s->cpos[i], q2 = q + spread >= len[i] ? q + spread - len[i] : q + spread;
                float v = buf[i][q];
                l += v;
                r += buf[i][q2];
                s->damp[i] += ad * (v - s->damp[i]);
                buf[i][q] = sc_mfx_flush(sc_mfx_soft(x + fb * s->damp[i]));
                s->cpos[i] = q + 1 >= len[i] ? 0 : q + 1;
            }
            for (unsigned i = 0; i < SC_MFX_ALLPASS; i++) { /* diffuses both sides' sum; the side difference stays */
                unsigned q = s->apos[i];
                float mid = 0.5f * (l + r), side = 0.5f * (l - r), d = ap[i][q], v = mid + 0.5f * d;
                ap[i][q] = sc_mfx_flush(v);
                mid = d - 0.5f * v;
                l = mid + side;
                r = mid - side;
                s->apos[i] = q + 1 >= alen[i] ? 0 : q + 1;
            }
            float a = l < 0.0f ? -l : l;
            if (a > peak) peak = a;
            outl[n] = inl[n] + wet * l;
            outr[n] = inr[n] + wet * r;
        }
    } else {
        const unsigned size = (unsigned)sc_mfx_echo_samples();
        float sec = p->seconds > 0.02f ? p->seconds : 0.02f;
        while (sec > (float)SC_MFX_ECHO_SECONDS) sec *= 0.5f; /* a slow tempo: half the time keeps the beat */
        unsigned want_delay = (unsigned)(sec * (float)rate);
        if (want_delay >= size) want_delay = size - 1;
        if (!s->delay) s->delay = s->next = want_delay;
        if (s->fade == 0.0f) {
            unsigned d = want_delay > s->next ? want_delay - s->next : s->next - want_delay;
            if (d > rate / 1000u) { s->next = want_delay; s->fade = 1e-6f; } /* 1 ms of tempo drift is left alone */
        }
        const float fb_to = 0.25f + 0.40f * amount, step = 1.0f / (0.060f * (float)rate);
        float *b = s->mem;
        for (unsigned n = 0; n < frames; n++) {
            wet += ag * (wet_to - wet);
            send += ag * (send_to - send);
            fb += ag * (fb_to - fb);
            float v = b[s->pos >= s->delay ? s->pos - s->delay : s->pos + size - s->delay];
            if (s->fade > 0.0f) {
                float w = b[s->pos >= s->next ? s->pos - s->next : s->pos + size - s->next];
                v += s->fade * (w - v);
                s->fade += step;
                if (s->fade >= 1.0f) { s->delay = s->next; s->fade = 0.0f; }
            }
            s->tone += ad * (v - s->tone);
            b[s->pos] = sc_mfx_flush(sc_mfx_soft((inl[n] + inr[n]) * 0.5f * send + fb * s->tone));
            if (++s->pos >= size) s->pos = 0;
            float a = v < 0.0f ? -v : v;
            if (a > peak) peak = a;
            outl[n] = inl[n] + wet * v;
            outr[n] = inr[n] + wet * v;
        }
    }
    s->wet = sc_mfx_flush(wet);
    s->send = sc_mfx_flush(send);
    s->feedback = fb;
    /* Switched off or to the other type: over once the tail (or, for another type, the wet level) has gone. */
    if (!on) {
        s->silent = peak * wet < 1e-5f ? s->silent + frames : 0;
        unsigned hold = s->type == SC_MFX_ECHO ? s->delay + rate / 10u : rate / 5u;
        if (s->silent > hold || (want != SC_MFX_OFF && wet < 1e-4f)) {
            sc_mfx_restart(s, SC_MFX_OFF);
            *clear = sc_mfx_bytes() / sizeof(float);
        }
    } else {
        s->silent = 0;
    }
    return 1;
}

#endif
