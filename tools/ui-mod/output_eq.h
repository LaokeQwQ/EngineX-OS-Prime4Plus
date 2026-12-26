/* EngineX Output EQ (#511): Low / Mid / High tone control of a mixer's Main output (and Booth), for rooms and speakers.
 *
 * EngineX's own effect, off by default; Engine's own Output Equalizer is not used or touched. Header-only C11 for the audio
 * callback: no allocation, no lock, no libm, no lookahead (zero latency).
 *
 * Two first-order low-passes (bilinear, so a band keeps its full gain up to the top of the range) split the signal into three bands that add up to the input again:
 *   low = lp(250 Hz),  high = x - lp(3 kHz),  mid = the rest.
 * So flat gains give the input back, turning a band never clicks (each gain glides, about 20 ms), and a flat or switched-off EQ is
 * not run at all: the block stays bit-exact. */
#ifndef SC_OUTPUT_EQ_H
#define SC_OUTPUT_EQ_H

#include <stdint.h>

#define SC_OEQ_BANDS 3
#define SC_OEQ_MAX_DB 12
#define SC_OEQ_LOW_HZ 250.0f
#define SC_OEQ_HIGH_HZ 3000.0f
#define SC_OEQ_GLIDE_HZ 8.0f /* gain smoother: one pole, about 20 ms */

struct sc_oeq {
    float gain[SC_OEQ_BANDS]; /* where the glide is now; 1 = flat */
    float low[2], high[2];    /* the two low-passes' states, left and right */
    float a_low, a_high, a_gain;
    unsigned rate;
    int running;
};

/* g / (1 + g) with g = tan(pi hz / rate), by a Pade approximant (error below 1e-4 for every frequency used here). */
static inline float sc_oeq_pole(float hz, unsigned rate)
{
    float x = 3.14159265f * hz / (float)rate;
    if (x > 1.0f) x = 1.0f;
    float g = x * (15.0f - x * x) / (15.0f - 6.0f * x * x);
    return g / (1.0f + g);
}

/* A whole number of dB as a linear gain, limited to +-SC_OEQ_MAX_DB; 0 is exactly 1 (flat). The hook links no libm. */
static inline float sc_oeq_db(int db)
{
    float g = 1.0f;
    if (db > SC_OEQ_MAX_DB) db = SC_OEQ_MAX_DB;
    if (db < -SC_OEQ_MAX_DB) db = -SC_OEQ_MAX_DB;
    for (int i = 0; i < (db < 0 ? -db : db); i++) g *= 1.12201845f;
    return db < 0 ? 1.0f / g : g;
}

/* What the filters are fed, at most 36 dB over full scale: a runaway effect can reach values whose sums overflow, and a
 * filter that once held an infinity would never play again. */
#define SC_OEQ_MAX_IN 64.0f
static inline float sc_oeq_bound(float v) { return v > SC_OEQ_MAX_IN ? SC_OEQ_MAX_IN : v < -SC_OEQ_MAX_IN ? -SC_OEQ_MAX_IN : v; }

static inline float sc_oeq_flush(float v) { return v < 1e-18f && v > -1e-18f ? 0.0f : v; }

/* One stereo pair in place (r may be NULL); target: the three linear gains. */
static inline void sc_oeq_planar(struct sc_oeq *s, float *l, float *r, unsigned frames, const float target[SC_OEQ_BANDS], unsigned rate)
{
    if (!s || !l || !frames) return;
    int flat = 1;
    for (int b = 0; b < SC_OEQ_BANDS; b++) if (target[b] != 1.0f) flat = 0;
    if (!s->running) {
        if (flat) return;
        for (int b = 0; b < SC_OEQ_BANDS; b++) s->gain[b] = 1.0f;
        for (int c = 0; c < 2; c++) s->low[c] = s->high[c] = 0.0f;
        s->running = 1;
    }
    if (!rate) rate = 48000;
    if (s->rate != rate) {
        s->rate = rate;
        s->a_low = sc_oeq_pole(SC_OEQ_LOW_HZ, rate);
        s->a_high = sc_oeq_pole(SC_OEQ_HIGH_HZ, rate);
        s->a_gain = 6.2831853f * SC_OEQ_GLIDE_HZ / (float)rate;
    }
    float g0 = s->gain[0], g1 = s->gain[1], g2 = s->gain[2];
    const float al = s->a_low, ah = s->a_high, ag = s->a_gain;
    float ll = s->low[0], lh = s->high[0], rl = s->low[1], rh = s->high[1];
    for (unsigned i = 0; i < frames; i++) {
        g0 += ag * (target[0] - g0);
        g1 += ag * (target[1] - g1);
        g2 += ag * (target[2] - g2);
        float x = sc_oeq_bound(l[i]), v = al * (x - ll), w = ah * (x - lh), lo = v + ll, hi = w + lh; /* lo, hi: the low-passed signals */
        ll = lo + v;
        lh = hi + w;
        l[i] = g0 * lo + g1 * (hi - lo) + g2 * (x - hi);
        if (r) {
            x = sc_oeq_bound(r[i]);
            v = al * (x - rl);
            w = ah * (x - rh);
            lo = v + rl;
            hi = w + rh;
            rl = lo + v;
            rh = hi + w;
            r[i] = g0 * lo + g1 * (hi - lo) + g2 * (x - hi);
        }
    }
    s->low[0] = sc_oeq_flush(ll); s->high[0] = sc_oeq_flush(lh);
    s->low[1] = sc_oeq_flush(rl); s->high[1] = sc_oeq_flush(rh);
    s->gain[0] = g0; s->gain[1] = g1; s->gain[2] = g2;
    if (flat) { /* within 0.005 dB: done. The glide itself stalls about 1e-4 away, at float precision */
        const float e = 5e-4f;
        if (g0 > 1 - e && g0 < 1 + e && g1 > 1 - e && g1 < 1 + e && g2 > 1 - e && g2 < 1 + e) s->running = 0;
    }
}

#endif
