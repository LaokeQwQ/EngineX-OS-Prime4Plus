/*
 * EngineX OS — test-only timecode synthesizer that can be read at any record position (#333).
 *
 * tc_synth_sample() gives the stereo signal of a timecode record at a fractional carrier cycle, so a test can play it at
 * any speed profile (steady, wow and flutter, scratches, stop and start) and knows the exact record position behind every
 * sample. Bits come from xwax's own definitions; the waveform matches test_dvs_decoder.c.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#ifndef ENGINEX_TC_SYNTH_H
#define ENGINEX_TC_SYNTH_H

#include "timecoder.h"
#include "timecoder_mk2.h"
#include "lut_mk2.h"

#include <math.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

struct tc_synth {
    const struct timecode_def *def;
    uint8_t *bits;
    size_t nbits;
};

static inline int tc_synth_open(struct tc_synth *s, const char *profile, double seconds) {
    memset(s, 0, sizeof *s);
    for (size_t i = 0; i < timecoder_definition_count(); i++) {
        const struct timecode_def *d = timecoder_definition_at(i);
        if (d && !strcmp(d->name, profile)) s->def = d;
    }
    if (!s->def) return 0;
    s->nbits = (size_t)(seconds * s->def->resolution) + 256u;
    if (!(s->bits = calloc(s->nbits, 1))) return 0;
    if (s->def->flags & TIMECODER_TRAKTOR_MK2) {
        struct timecode_def tmp = *s->def;
        mk2bits_t st = s->def->seed_mk2;
        for (size_t k = 0; k < s->nbits; k++) {
            s->bits[k] = (uint8_t)(u128_rshift(st, s->def->bits - 1).low & 1u);
            st = fwd_mk2(st, &tmp);
        }
        return 1;
    }
    unsigned st = s->def->seed;
    for (size_t k = 0; k < s->nbits; k++) {
        s->bits[k] = (uint8_t)((st >> (s->def->bits - 1)) & 1u);
        unsigned t = st & (s->def->taps | 1u), p = 0;
        for (; t; t >>= 1) p ^= t & 1u;
        st = (st >> 1) | (p << (s->def->bits - 1));
    }
    return 1;
}

static inline void tc_synth_close(struct tc_synth *s) { free(s->bits); s->bits = NULL; }

/* The record at `cyc` carrier cycles from its start, at full level 1.0. */
static inline void tc_synth_sample(const struct tc_synth *s, double cyc, double *l, double *r) {
    int f = s->def->flags;
    double ph = 2.0 * M_PI * cyc;
    if (f & TIMECODER_TRAKTOR_MK2) {
        double k = floor(cyc);
        size_t i = k < 0.0 ? 0u : (size_t)k < s->nbits ? (size_t)k : s->nbits - 1u;
        *l = (s->bits[i] ? 1.0 : 4500.0 / 23500.0) * sin(ph);
        *r = 14000.0 / 23500.0 * cos(ph);
        return;
    }
    double k = floor(cyc + 0.25);
    size_t i = k < 0.0 ? 0u : (size_t)k < s->nbits ? (size_t)k : s->nbits - 1u;
    double amp = s->bits[i] ? 1.0 : 7500.0 / 16000.0;
    if (f & TIMECODER_SWITCH_POLARITY) ph += M_PI;
    double prim = amp * cos(ph), sec = amp * sin(ph) * ((f & TIMECODER_SWITCH_PHASE) ? -1.0 : 1.0);
    *l = (f & TIMECODER_SWITCH_PRIMARY) ? prim : sec;
    *r = (f & TIMECODER_SWITCH_PRIMARY) ? sec : prim;
}

/* What the cartridge gave a phono preamp that made `pcm` of it, in place: the RIAA curve turned round (3180, 318 and 75 us; the preamp's own end at 3.18 us),
 * against the level at 1 kHz. */
static inline void tc_without_preamp(double *pcm, size_t frames, double rate) {
    const double up = 1.0 / 9.8981, zero[2] = {2.0 * rate * 3180e-6, 2.0 * rate * 75e-6}, pole[2] = {2.0 * rate * 318e-6, 2.0 * rate * 3.18e-6};
    for (int c = 0; c < 2; c++)
        for (int k = 0; k < 2; k++) {
            double x1 = 0.0, y1 = 0.0;
            for (size_t i = 0; i < frames; i++) {
                const double x = pcm[i * 2 + (size_t)c], y = ((1.0 + zero[k]) * x + (1.0 - zero[k]) * x1 - (1.0 - pole[k]) * y1) / (1.0 + pole[k]);
                x1 = x; y1 = y;
                pcm[i * 2 + (size_t)c] = k ? y : y * up;
            }
        }
}

/* A turntable through a phono input: level follows the needle's speed (flat above half speed), channel gain and azimuth
 * errors, surface noise, turntable rumble and mains hum. `level` is the peak at playing speed. `input_hz`: the input's sampling
 * rate, for a record that is spun: the pickup falls off from 20 kHz on, and the converter's filter ends at half the rate, so the tone
 * gets lost there, and just above it is heard mirrored (#333). 0: an input without an end. */
struct tc_turntable {
    double level, gain_r, azimuth_cyc, noise, rumble, hum;
    uint32_t rng;
    double input_hz;
};

static inline double tc_input_level(double hz, double input_hz) {
    if (input_hz <= 0.0) return 1.0;
    const double x = hz / input_hz, pickup = 1.0 / sqrt(1.0 + pow(hz / 20000.0, 4.0)); /* 0.4535 and 0.5465: the usual half-band filter */
    return x >= 0.5465 ? 0.0 : x <= 0.4535 ? pickup : pickup * (0.5 + 0.5 * cos(M_PI * (x - 0.4535) / 0.093));
}

static inline double tc_synth_noise(uint32_t *g) {
    double a = 0.0;
    for (int i = 0; i < 6; i++) {
        *g ^= *g << 13; *g ^= *g >> 17; *g ^= *g << 5;
        a += (double)(*g & 0xffffffu) / 16777216.0 - 0.5;
    }
    return a * 1.41421356; /* sum of 6 uniforms: sigma 0.7071 */
}

static inline void tc_turntable_sample(const struct tc_synth *s, struct tc_turntable *t, double cyc, double speed,
                                       double time_s, int16_t out[2]) {
    double l, r, unused, a = fabs(speed) * 2.0, still = fabs(speed) < 1e-3 ? 0.0 : 1.0;
    if (a > 1.0) a = 1.0;
    a *= tc_input_level(fabs(speed) * s->def->resolution, t->input_hz);
    tc_synth_sample(s, cyc, &l, &unused);
    tc_synth_sample(s, cyc + t->azimuth_cyc, &unused, &r);
    double low = t->rumble * still * sin(2.0 * M_PI * 8.0 * time_s) + t->hum * sin(2.0 * M_PI * 50.0 * time_s);
    double v[2] = {l * t->level * a + low + t->noise * tc_synth_noise(&t->rng),
                   r * t->level * a * t->gain_r + low + t->noise * tc_synth_noise(&t->rng)};
    for (int c = 0; c < 2; c++) out[c] = (int16_t)lrint(v[c] > 32767.0 ? 32767.0 : v[c] < -32768.0 ? -32768.0 : v[c]);
}

/* A real needle in a fast spin, as a film of a PRIME 4+ with a Traktor record shows it (#333): its tip has a weight, and a tone from `hz` on is more than it can
 * follow. It hops: some milliseconds in the air, a moment in the groove, and a record that turns backwards pushes it outwards meanwhile, so it often lands a groove or
 * more further out. What is heard in the air: the arm that thumps, hiss, or next to nothing. */
enum tc_air { TC_THUMPS, TC_HISS, TC_QUIET, TC_AIRS };
struct tc_hops {
    double hz;                       /* 0 = a needle that never leaves its groove */
    enum tc_air air;
    double grooves;                  /* so many a second, while it hops */
    uint32_t rng;
    double left, thump, pitch, tilt; /* s until it lands or takes off again; the arm */
    int up;
    double out;                      /* s of the record that it is further in than the groove it began in; negative = further out */
};

static inline double tc_hops_draw(struct tc_hops *h, double low, double high) {
    h->rng ^= h->rng << 13; h->rng ^= h->rng >> 17; h->rng ^= h->rng << 5;
    return low + (high - low) * (double)(h->rng & 0xffffffu) / 16777216.0;
}

/* One sample. tone: the record's frequency now, with its direction. Returns how much of the groove is heard, 0 to 1, and adds what the arm does to v. */
static inline double tc_hops_sample(struct tc_hops *h, double tone, double rate, double level, double v[2]) {
    if (h->hz <= 0.0 || (fabs(tone) < h->hz && !h->up)) return 1.0;
    h->left -= 1.0 / rate;
    if (h->left <= 0.0) {
        h->up = !h->up && fabs(tone) >= h->hz;
        h->left = h->up ? tc_hops_draw(h, 0.003, 0.015) : tc_hops_draw(h, 0.001, 0.004);
        if (h->up) {
            h->thump = level * tc_hops_draw(h, 0.7, 2.5);
            h->pitch = tc_hops_draw(h, 60.0, 300.0);
            h->tilt = tc_hops_draw(h, 0.3, 2.8);
        } else {
            h->out += (tone < 0.0 ? -1.8 : 1.8) * floor(h->grooves * 0.0115 + tc_hops_draw(h, 0.0, 1.0)); /* one hop and the moment before it: 11.5 ms, as a mean */
        }
    }
    if (!h->up) return 1.0;
    h->thump *= 1.0 - 60.0 / rate;
    const double at = 2.0 * M_PI * h->pitch * h->left;
    for (int c = 0; c < 2; c++) v[c] += h->air == TC_THUMPS ? h->thump * sin(at + c * h->tilt) : h->air == TC_HISS ? 0.5 * level * tc_synth_noise(&h->rng) : 0.0;
    return h->air == TC_QUIET ? 0.0 : 0.02;
}

/* The speed of a turntable session, 31 s: the platter starts with the needle on the record (0.7 s to full speed), steady,
 * wow and flutter, slow and fast scratches, a hand stop with a release, and a stop longer than the 2 s after which a deck
 * goes back to the DJ. */
static inline double tc_feel_ramp(double t, double at, double len, double a, double b) {
    double x = (t - at) / len;
    return x <= 0.0 ? a : x >= 1.0 ? b : a + (b - a) * (0.5 - 0.5 * cos(M_PI * x));
}
#define TC_FEEL_SECONDS 31.0
static inline double tc_feel_speed(double t) {
    if (t < 5.0) return t < 0.3 ? 0.0 : t < 1.0 ? (t - 0.3) / 0.7 : 1.0;
    if (t < 11.0) return 1.0 + 0.001 * sin(2.0 * M_PI * 0.5556 * t) + 0.0006 * sin(2.0 * M_PI * 6.3 * t) + 0.0003 * sin(2.0 * M_PI * 22.0 * t);
    if (t < 16.0) return 2.5 * sin(2.0 * M_PI * 2.5 * (t - 11.0));
    if (t < 18.0) return 5.0 * sin(2.0 * M_PI * 5.0 * (t - 16.0));
    if (t < 19.0) return 0.0;
    if (t < 23.0) return tc_feel_ramp(t, 19.0, 0.06, 0.0, 1.0);
    if (t < 26.5) return tc_feel_ramp(t, 23.0, 0.04, 1.0, 0.0);
    return tc_feel_ramp(t, 26.5, 0.06, 0.0, 1.0);
}

#endif
