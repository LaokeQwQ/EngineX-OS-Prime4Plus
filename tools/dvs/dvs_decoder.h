/*
 * EngineX OS — DVS Timecode Decoder Wrapper (#333)
 *
 * Wraps the vendored GPL-3.0 Mixxx/xwax timecoder (third_party/xwax/) with:
 * - Zero-LUT-RAM chiral LFSR auto-detection across Serato, Traktor (both generations),
 *   Pioneer, VirtualDJ, MixVibes, and Algoriddim timecodes, including automatic
 *   swapped-L/R channel disambiguation in both forward and reverse directions. It
 *   listens whenever there is a signal and no position, not only at the start;
 * - Lazy single-profile LUT instantiation (0 LUT RAM when off or idle);
 * - Fast stop / silence detection (< 20 ms on silence, < 45 ms on standstill);
 * - Confirmed needle-drop detection (absolute jump > 150 ms).
 *
 * Threading: NOT for the audio RT thread! Run in a dedicated off-RT worker
 * fed from a lock-free capture ring buffer (see tools/ui-mod/dvs_rt.h).
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

#ifndef ENGINEX_DVS_DECODER_H
#define ENGINEX_DVS_DECODER_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef enum {
    DVS_MODE_OFF = 0,
    DVS_MODE_AUTO,
    DVS_MODE_SERATO,
    DVS_MODE_TRAKTOR,
    DVS_MODE_PIONEER,
    DVS_MODE_EXACT, /* explicit xwax profile name (tests / diagnostics) */
} dvs_mode_t;

typedef struct {
    bool active;          /* mode != DVS_MODE_OFF */
    bool signal_present;  /* input level above -45 dBFS */
    bool locked;          /* valid absolute timecode position available */
    bool swapped_lr;      /* true if stereo input L/R was auto-swapped */
    bool stopped;         /* platter stopped or signal silent */
    double pitch;         /* signed speed multiplier (1.0 fwd, -1.0 rev, 0.0 stop) */
    double position_ms;   /* extrapolated absolute position in ms (-1.0 if unlocked) */
    double signal_dbfs;   /* RMS level of incoming stereo block in dBFS */
    uint32_t needle_seq;  /* increments on each confirmed needle-drop jump */
    double needle_ms;     /* target absolute position in ms of last needle drop */
    double needle_skip_ms; /* 0: it was lifted and put down there. Else it never left the record: it skipped, this far (a groove is 1.8 s) */
    double lead_ms;       /* lead-in of the record that is on: its first milliseconds, before the track begins; 0 on a CD */
    int carrier_hz;       /* the record's carrier at playing speed once it has locked, negative when the angle of
                           * (left, right) turns backwards on it (dvs_motion.h); 0 = not known */
    bool turned;          /* one channel comes upside down (a plug with its wires exchanged), and is turned round here */
    bool curve;           /* the record comes without a phono preamp: its curve is put on here (dvs_curve.h) */
    uint8_t dull;         /* and so much treble, which the coil of its cartridge has lost on this input: 0 = none, to 15 (dvs_curve_dull) */
    double speed;         /* the record's speed as a number to read (dvs_tempo.h): 1.0 = as it was cut, 0 = no number yet */
    char profile[32];     /* active xwax profile name ("" while detecting or off) */
} dvs_state_t;

struct dvs_decoder;

dvs_mode_t dvs_mode_from_string(const char *s);
const char *dvs_mode_to_string(dvs_mode_t mode);

/* Create a decoder instance. exact_profile is used only for DVS_MODE_EXACT.
 * phono: the record may come from a cartridge without a phono preamp; its curve is put on here when the record is not recognised without it.
 * lut_dir may be NULL (builds Traktor MK2 LUT in memory). */
struct dvs_decoder *dvs_decoder_create(unsigned int sample_rate,
                                       dvs_mode_t mode,
                                       const char *exact_profile,
                                       bool phono,
                                       const char *lut_dir);

void dvs_decoder_destroy(struct dvs_decoder *dec);

/* Reconfigure mode / sample rate / phono gain (off-RT). */
void dvs_decoder_set_mode(struct dvs_decoder *dec,
                          dvs_mode_t mode,
                          const char *exact_profile);
void dvs_decoder_set_sample_rate(struct dvs_decoder *dec, unsigned int sample_rate);
void dvs_decoder_set_phono(struct dvs_decoder *dec, bool phono);
void dvs_decoder_reset(struct dvs_decoder *dec);

/* Blocks were lost before the next one: where the record stands afterwards is no needle drop. */
void dvs_decoder_gap(struct dvs_decoder *dec);

/* Feed interleaved 16-bit stereo frames (nframes * 2 int16_t values). */
void dvs_decoder_process(struct dvs_decoder *dec,
                         const int16_t *stereo_pcm,
                         size_t nframes,
                         dvs_state_t *out_state);

/* Called with 1 before and 0 after a lookup table may be built (up to 43 MB and a good part of a second). */
extern void (*dvs_decoder_building)(int begin);

/* Release all cached xwax lookup tables (call when all decks turn DVS off). */
void dvs_decoder_free_all_luts(void);

#ifdef __cplusplus
}
#endif

#endif /* ENGINEX_DVS_DECODER_H */
