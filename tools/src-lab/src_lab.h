/* src-lab (#464): selectable sample-rate conversion for 44.1 / 48 / 88.2 / 96 kHz.
 *
 * Non-real-time half: design the filter tables and allocate the state. Call
 * srcl_init() and srcl_free() from a worker thread, never from an audio
 * callback; srcl_process() (src_lab_rt.h) and srcl_reset() are the only
 * calls meant for the audio thread.
 *
 * This is a lab library. Nothing in the hook or the firmware uses it yet.
 */
#ifndef SRC_LAB_H
#define SRC_LAB_H

#include "src_lab_rt.h"

#ifdef __cplusplus
extern "C" {
#endif

enum srcl_kind {
    SRCL_CUBIC = 0,       /* 4-point Catmull-Rom spline, no anti-alias filter */
    SRCL_SINC = 1,        /* Kaiser-windowed sinc, linear phase */
    SRCL_SINC_MINPHASE = 2/* same magnitude response, minimum phase */
};

struct srcl_config {
    unsigned in_rate, out_rate; /* 44100, 48000, 88200 or 96000 */
    enum srcl_kind kind;
    /* Taps per phase at the input rate (sinc kinds): 32, 64 or 128 are the
     * presets, any multiple of 4 from 8 to 512 is accepted. When downsampling
     * the filter is widened by in/out so the transition band keeps its width
     * relative to the output rate. 0 selects 32. Ignored for SRCL_CUBIC. */
    unsigned taps;
    /* Corner of the anti-alias/anti-image filter as a fraction of the lower
     * of the two Nyquist frequencies. 0 selects 0.97. */
    double cutoff;
    /* Kaiser window beta. 0 selects 9.0. */
    double kaiser_beta;
    /* Gain applied in the table, for example -6.0 for a headroom pad. */
    double gain_db;
    /* Use the portable loop even where NEON is available (tests, comparison). */
    int force_scalar;
};

/* Fills defaults for zero fields and checks the config. Returns 0 or a
 * negative error. */
int srcl_config_normalise(struct srcl_config *cfg);

/* Allocates and designs. Returns 0 on success, a negative value on a bad
 * config or out of memory. */
int srcl_init(struct srcl *s, const struct srcl_config *cfg);
void srcl_free(struct srcl *s);

/* srcl_reset() is in src_lab_rt.h: it is safe on the audio thread. */

/* Input frames of silence that push the last real input through the filter. */
unsigned srcl_flush_frames(const struct srcl *s);

const char *srcl_kind_name(enum srcl_kind k);

#ifdef __cplusplus
}
#endif
#endif /* SRC_LAB_H */
