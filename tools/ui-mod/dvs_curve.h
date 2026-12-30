/*
 * EngineX OS — the curve of a phono preamp, for a cartridge on an input that has none (SYSTEM ONE's microphone inputs)
 *
 * A record is cut with little bass and much treble (RIAA: 3180, 318 and 75 us), and a phono preamp turns that round. Without one two things go wrong with a
 * timecode record: its bits, a loud or a quiet turn of the carrier, have their edges elsewhere, so most records are not recognised; and its level falls
 * and rises with the speed, so a slowly moved record is lost. This is the same curve in numbers, 1.0 at 1 kHz. It lies in the decoder (enginex-dvsd) and in
 * front of the tracker on the audio thread, so both see what they see behind a preamp. No allocation, lock, wait, I/O or libc call.
 *
 * A preamp also loads the cartridge with 47 kOhm. A microphone input has a few kOhm, and with the coil of a DJ cartridge (0.45 to 0.85 H) the treble falls from
 * somewhere between 500 and 2000 Hz on. Most records bear that. A Traktor record of the second generation says its bits with the middle of its tone, far below the tone
 * itself: where the tone is only half or a quarter as loud, neither its bits nor its movement are read well (a real one, #506). The decoder hears how much is
 * missing, and dvs_curve_dull() puts it back.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#ifndef ENGINEX_DVS_CURVE_H
#define ENGINEX_DVS_CURVE_H

#include <stdint.h>

/* A microphone input takes a cartridge's few millivolts, but lies some 10 dB under what a phono input makes of them. */
#define DVS_CURVE_LIFT 3.0f

struct dvs_curve {
    unsigned rate;                              /* 0: not set up */
    unsigned dull;                              /* the coil takes the treble from here on: so many times 20 us, 4 = 2000 Hz, 8 = 1000 Hz, 15 = 530 Hz; 0 = nowhere */
    float gain, zero, pole, high, end;          /* y = gain * (x + zero * x1) - pole * y1 for the bass, z = high * (y + y1) - end * z1 for the treble, */
    float bright, from, to;                     /* w = bright * (z + from * z1) - to * w1 for what the coil took, up to 9 kHz */
    float x[2], y[2], z[2], w[2];               /* by channel */
};

static inline void dvs_curve_set(struct dvs_curve *k, unsigned rate) {
    const float two = 2.0f * (float)rate, a = two * 318e-6f, b = two * 3180e-6f, c = two * 75e-6f;
    k->rate = rate;
    k->zero = (1.0f - a) / (1.0f + a);
    k->pole = (1.0f - b) / (1.0f + b);
    k->gain = (1.0f + a) / (1.0f + b) * 9.8981f; /* 1 / what the curve is at 1 kHz */
    k->high = 1.0f / (1.0f + c);
    k->end = (1.0f - c) / (1.0f + c);
    k->dull = 0u;
    for (int i = 0; i < 2; i++) k->x[i] = k->y[i] = k->z[i] = k->w[i] = 0.0f;
}

static inline void dvs_curve_dull(struct dvs_curve *k, unsigned dull) {
    const float two = 2.0f * (float)k->rate, a = two * 20e-6f * (float)dull, b = two * 17.7e-6f;
    k->dull = dull;
    k->bright = (1.0f + a) / (1.0f + b);
    k->from = (1.0f - a) / (1.0f + a);
    k->to = (1.0f - b) / (1.0f + b);
}

static inline float dvs_curve_sample(struct dvs_curve *k, unsigned channel, float x) {
    const float y = k->gain * (x + k->zero * k->x[channel]) - k->pole * k->y[channel];
    const float z = k->high * (y + k->y[channel]) - k->end * k->z[channel];
    const float w = k->dull ? k->bright * (z + k->from * k->z[channel]) - k->to * k->w[channel] : z;
    k->x[channel] = x;
    k->y[channel] = y;
    k->z[channel] = z;
    k->w[channel] = w;
    return w;
}

#endif /* ENGINEX_DVS_CURVE_H */
