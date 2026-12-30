/*
 * EngineX OS — DVS Timecode Decoder Wrapper (#333)
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

#include "dvs_decoder.h"
#include "dvs_curve.h"
#include "dvs_tempo.h"

#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "timecoder.h"
#include "timecoder_mk2.h"

#define DVS_MAX_DEFS 24
#define DVS_PREROLL_FRAMES 4096
#define DVS_SNIFF_STREAK_MIN 32
#define DVS_MK2_STREAK_MIN 110          /* a whole register of bits that each came as predicted */
#define DVS_LISTEN_AFTER_MS 25.0        /* a signal but no position for this long: listen for a record again */
#define DVS_MK2_LISTEN_AFTER_MS 60.0    /* the second generation costs more: after the others had their chance */
#define DVS_LISTEN_SPEED 0.2            /* of the known record's speed: below, a hand moves it. Another record is faster: 1000 Hz against 3000 at the most */
#define DVS_LISTEN_TOP 4.6              /* and above, a hand spins it (3000 Hz after 1000, at 45 rpm and +8 %: 4.4). Its bits, read at that speed, can be any record's, */
#define DVS_LISTEN_SPUN_MS 500u         /* also while it slows down from there */
#define DVS_ASK_AGAIN_MS 500.0          /* a known sequence, but outside of the record: ask again after this */
#define DVS_FORWARDS_MS 500.0           /* a platter that turns steadily for this long turns forwards, */
#define DVS_BACKWARDS_MS 2200.0         /* and one that seems to turn backwards for this long as well */
#define DVS_SIGNAL_FLOOR_DB (-45.0)
#define DVS_SILENCE_STOP_MS 15.0
#define DVS_CROSSING_STOP_MS 45.0
#define DVS_MIN_ACTIVE_PITCH 0.015
#define DVS_NEEDLE_JUMP_MS 150.0
#define DVS_NEEDLE_CONFIRM_TOL_MS 45.0
#define DVS_NEEDLE_UNSEEN 0.04          /* a hand may push a record along this fast without anybody hearing it move */
#define DVS_NEEDLE_UNSEEN_MAX_MS 1000.0
#define DVS_NEEDLE_LET_GO_MS 15.0       /* a record that a hand or a motor starts takes at least this long; one that turns under the needle is there at once */
#define DVS_NEEDLE_FLICK_MS 3.5         /* the fastest hand: a held record that is thrown into a scratch. Under a needle that comes down on a turning one it takes 1.5 ms at most */
#define DVS_NEEDLE_AIR_MS 200.0         /* nobody lifts a needle and puts it down again faster than this: it skipped */
#define DVS_NEEDLE_STALE_MS 100u        /* the old place can still be read once when a needle comes down: so long the time in the air still counts */
#define DVS_NEEDLE_SETTLE_MS 400.0      /* after it was put down */
#define DVS_SPUN_FITS 8u                /* readings in a row that fit the measured movement: the spin is over */
#define DVS_GROOVE_MS 1800.0            /* one turn of the record, at any speed */
#define DVS_GROOVE_TOL_MS 120.0
#define DVS_GROOVES_MAX 5.5             /* further off it was lifted */
#define DVS_CHUNK_MAX 512
#define DVS_LOUD_FORGET_MS 1000u        /* silent for so long: another record may come, and it may be a quiet one */
#define DVS_CURVE_LOOK_MS 120u          /* a record that plays is looked at for this long: which way does its tone turn more evenly? */
#define DVS_CURVE_OTHER_MS 600.0        /* one that turns evenly at an odd speed for so long, and has not been read since the needle came down, is another maker's */
#define DVS_CURVE_PROVEN_MS 1000.0      /* so long in a row no record is read with a wrong cable or curve */
#define DVS_CURVE_SURE_MS 50.0          /* and one that was placed for so long is none */
#define DVS_CURVE_SLIPS_MS 3000.0       /* and one that loses its place again and again in this time, */
#define DVS_CURVE_SLIPS 12.0            /* so often, may have a cable that is turned round and in the other socket as well */
#define DVS_DULL_LOOK_MS 100u           /* so long is listened to how much treble a second-generation Traktor record has lost: */
#define DVS_DULL_NONE 0.07              /* the power of its middle against that of its tone, with all of it (0.056 to 0.083 on a real one) */
#define DVS_DULL_QUIET 6000             /* louder than a cartridge can be on a microphone input (18 mV): a preamp stands between, and no coil loses anything */
#define DVS_CURVE_AFTER_MS 500.0        /* a record that turns and is not recognised for this long is listened to another way: one plug turned round, without the curve, both */

typedef struct {
    bool positive;
    bool swapped;
    double zero;
} sniff_axis_t;

typedef struct {
    sniff_axis_t left;
    sniff_axis_t right;
    double prev_l;
    double prev_r;
    double quad_ema;      /* >0 when right leads left (dphi > 0 for primary=right, secondary=left) */
    double ref_pos_l;
    double ref_neg_l;
    double ref_pos_r;
    double ref_neg_r;
    double hi_l, lo_l;
    double hi_r, lo_r;
    double mean_l, mean_r; /* mean level, for the threshold of the zero-crossings */
    double turn, turn_all; /* how far (left, right) turns, with its sign and without */
} sniff_orient_t;

typedef struct {
    unsigned int bitstream;
    unsigned int expected;
    unsigned int streak;
    uint64_t ask_at;      /* not asked before this sample where on the record it stands */
} sniff_cand_t;

/* Listens for a second-generation Traktor record: xwax's reader without a lookup table, which only counts how many bits in
 * a row came as the record's sequence predicts. */
typedef struct {
    bool on;
    struct timecode_def def;
    struct timecoder tc;
    uint64_t ask_at;
} mk2_ear_t;

/* How much treble a second-generation Traktor record has lost. */
typedef struct {
    unsigned int rate, n, turns;            /* so many samples in this block, and the steps between them changed their sign so often */
    unsigned int all, waves;                /* and since the tone has had that pitch in every block */
    float high, low;                        /* the band of the middle, 250 to 900 Hz, at this rate */
    float x[2], step[2], h[2][2], l[2][3];  /* by channel */
    double middle, tone, times;             /* the power of the middle and of the steps; the first against the second is so many times what it is with all the treble */
} treble_t;

struct dvs_decoder {
    unsigned int sample_rate;
    dvs_mode_t mode;
    char exact_profile[32];
    bool phono;             /* the cartridge may be on this input without a phono preamp */
    char lut_dir[256];

    /* What comes before everything else (prepare()). */
    float size;             /* what the signal is multiplied with */
    bool curve;             /* the curve of a phono preamp is put on here */
    bool turned;            /* one of the two plugs has its wires exchanged, which is easily done with XLR: the right channel is turned round here */
    double curve_ms;        /* a signal, and no record known, since that was last changed */
    double even_ms, even_at; /* the platter turns evenly for this long, at this speed, */
    double pace;            /* and now at this one, without what a block or two do */
    double still_ms;        /* no record turns for this long */
    double placed_ms;       /* its place is read for this long */
    double slips;           /* and lost so often in the last seconds */
    bool doubted;           /* the other way was tried for that */
    bool tried;             /* the last change was a guess, and no place since */
    bool seen;              /* since that the curve was put on or taken off because the tone turns more evenly so */
    bool right;             /* its place was read since the needle came down or the platter started: the cables are as they should be */
    bool proven;            /* and for so long in a row that they cannot be wrong */
    bool cut_off;           /* the last block was louder than the input takes */
    struct dvs_curve riaa;
    struct dvs_motion_coef even;     /* is that right? The record's tone turns evenly without it, or with it: */
    struct dvs_motion turns[2];
    double rough[2];                 /* so unevenly in the samples that were looked at */
    unsigned int looked;
    treble_t treble;                 /* and does a coil take treble from it? */
    float *room;            /* for so many frames of it, and behind them for the same number of 16-bit ones */
    size_t room_frames;

    /* Active xwax timecoder state (lazy, allocated only once profile is chosen). */
    bool tc_active;
    struct timecoder tc;
    struct timecode_def *active_def;
    bool swapped_lr;

    /* Chiral zero-LUT-RAM sniffer state (2 stereo orientations x N definitions). */
    sniff_orient_t orient[2];
    sniff_cand_t cand[2][DVS_MAX_DEFS];
    mk2_ear_t mk2_ear[2][2]; /* normal and swapped L/R x vinyl and CD sequence */
    uint64_t now;            /* samples since the start */
    uint64_t listen_at;      /* not before this sample: there was no memory for the record's table, or a hand spins the record */
    unsigned int unlocked_signal_samples; /* with a signal and without a position, in a row */
    unsigned int same_again; /* the record of before was recognised this often, and still no position */

    /* Which way round the cable is, which stays when the record is changed: 0 = not known, 1 = normal, 2 = swapped. */
    int cable;
    double steady_samples;   /* the platter has turned at one of its two speeds for this long; negative: backwards */

    /* Rolling stereo PCM pre-roll for immediate lock upon profile detection. */
    int16_t preroll[DVS_PREROLL_FRAMES * 2];
    size_t preroll_head;
    size_t preroll_count;

    /* Stop & needle-drop tracking. */
    unsigned int silent_samples;
    bool had_lock;
    struct dvs_tempo tempo;     /* how far the record really moved, and its speed for the screen */
    unsigned int resync_samples; /* after a gap: take the position as it comes */
    double expected_pos_ms;
    double last_pos_ms;         /* the last position that was right */
    bool lifted;                /* the needle was up, and the known record has not been read since: this may be another one */
    bool spins;                 /* a hand spun the record when it was heard last: it may be out of hearing with the needle in the groove */
    double read_ms;             /* its place is read for this long */
    bool spun;                  /* spun by hand so fast that it was out of hearing, and how far is only known nearly: until its place has been read well */
    unsigned int spun_fits;
    uint32_t left;
    bool needle_pending;
    double needle_cand_ms;
    unsigned int needle_cand_hits;
    uint32_t needle_seq;
    double needle_ms;
    double needle_skip_ms;
    uint64_t needle_at;         /* dec->now then */
    uint64_t air_until;         /* until then the needle has only just been in the air, whatever tempo.hums says */

    dvs_state_t state;
};

static void look_again(struct dvs_decoder *dec);

static inline unsigned int lfsr_bit(unsigned int code, unsigned int taps)
{
    return (unsigned int)__builtin_parity(code & taps);
}

static inline unsigned int lfsr_fwd(unsigned int current, unsigned int taps, int bits)
{
    unsigned int l = lfsr_bit(current, taps | 1u);
    return (current >> 1) | (l << (bits - 1));
}

static inline unsigned int lfsr_rev(unsigned int current, unsigned int taps, int bits)
{
    unsigned int mask = (1u << bits) - 1u;
    unsigned int l = lfsr_bit(current, (taps >> 1) | (1u << (bits - 1)));
    return ((current << 1) & mask) | l;
}

/* Whether this code is on this side of the record. A side is a stretch of its maker's sequence, from its seed on, and the
 * two sides of a Traktor record are two stretches of the same one: only the way back to the seed tells them apart. Up to 2.1
 * million steps, some 10 ms, where the table that could also say it takes 17 MB. */
static bool on_record(const struct timecode_def *def, unsigned int code)
{
    for (unsigned int n = 0; n < def->length; n++) {
        if (code == def->seed)
            return true;
        code = lfsr_rev(code, def->taps, def->bits);
    }
    return false;
}

static bool on_record_mk2(const struct timecode_def *def, mk2bits_t code)
{
    const uint64_t taps_high = (def->taps_mk2.high >> 1) | (UINT64_C(1) << (def->bits - 65));
    const uint64_t taps_low = (def->taps_mk2.low >> 1) | (def->taps_mk2.high << 63);
    const uint64_t mask_high = (UINT64_C(1) << (def->bits - 64)) - 1u;
    for (unsigned int n = 0; n < def->length; n++) {
        if (u128_eq(code, def->seed_mk2))
            return true;
        uint64_t bit = (uint64_t)__builtin_parityll((code.high & taps_high) ^ (code.low & taps_low));
        code.high = ((code.high << 1) | (code.low >> 63)) & mask_high;
        code.low = (code.low << 1) | bit;
    }
    return false;
}

static bool def_allowed_for_mode(const struct timecode_def *def,
                                 dvs_mode_t mode,
                                 const char *exact_profile)
{
    if (!def || !def->name)
        return false;

    switch (mode) {
    case DVS_MODE_OFF:
        return false;
    case DVS_MODE_EXACT:
        return exact_profile && strcmp(def->name, exact_profile) == 0;
    case DVS_MODE_SERATO:
        return strncmp(def->name, "serato_", 7) == 0;
    case DVS_MODE_TRAKTOR:
        return strncmp(def->name, "traktor_", 8) == 0;
    case DVS_MODE_PIONEER:
        return strncmp(def->name, "pioneer_", 8) == 0;
    case DVS_MODE_AUTO:
        /* mixvibes_7inch is the first part of mixvibes_v2. */
        return strcmp(def->name, "mixvibes_7inch") != 0;
    default:
        return false;
    }
}

/* The two sides of a second-edition Serato record mirror each other: side A read backwards through a swapped cable has the
 * bits of side B. No other record has such a twin. */
static const char *mirror_of(const struct timecode_def *def)
{
    return strcmp(def->name, "serato_2a") == 0 ? "serato_2b" : strcmp(def->name, "serato_2b") == 0 ? "serato_2a" : NULL;
}

static void sniffer_reset(struct dvs_decoder *dec)
{
    memset(dec->orient, 0, sizeof(dec->orient));
    memset(dec->cand, 0, sizeof(dec->cand));
    for (int o = 0; o < 2; o++) {
        for (int f = 0; f < 2; f++) {
            if (dec->mk2_ear[o][f].on)
                timecoder_clear(&dec->mk2_ear[o][f].tc);
            dec->mk2_ear[o][f].on = false;
        }
    }
    dec->unlocked_signal_samples = 0;
}

static void preroll_reset(struct dvs_decoder *dec)
{
    dec->preroll_head = 0;
    dec->preroll_count = 0;
}

static void preroll_push(struct dvs_decoder *dec, const int16_t *pcm, size_t nframes)
{
    for (size_t i = 0; i < nframes; i++) {
        dec->preroll[dec->preroll_head * 2 + 0] = pcm[i * 2 + 0];
        dec->preroll[dec->preroll_head * 2 + 1] = pcm[i * 2 + 1];
        dec->preroll_head = (dec->preroll_head + 1) % DVS_PREROLL_FRAMES;
        if (dec->preroll_count < DVS_PREROLL_FRAMES)
            dec->preroll_count++;
    }
}

/* How far a signal must pass zero to count as a crossing: a part of its own level, so a quiet cartridge is read as a loud
 * one, and noise around zero is not taken for the carrier. In steps of 16-bit samples; xwax's fixed value is the ceiling. */
static double crossing_threshold(double level)
{
    const double t = level * 0.2;
    return t < 6.0 ? 6.0 : t > 128.0 ? 128.0 : t;
}

/* The same for xwax's reader. The second generation is read from the derivative of the signal, which is far smaller. */
static void adapt_threshold(struct timecoder *tc)
{
    int level = tc->secondary.rms_deriv;
    if (!(tc->def->flags & TIMECODER_TRAKTOR_MK2))
        level = tc->primary.rms < tc->secondary.rms ? tc->primary.rms : tc->secondary.rms;
    tc->threshold = (signed int)(crossing_threshold((double)level / 65536.0) * 65536.0);
}

/* A record that says its bits with the loudness of its tone bears a coil that takes the treble. One that says them with the middle of its tone does not (dvs_curve.h): a real one was
 * read for 85 % of the time with a coil that begins at 2 kHz, and for 57 % at 1 kHz. It also tells how much is missing, for its middle and its tone are as large on every one.
 * One sample of the signal behind the preamp's curve, before anything is put back. */
static void treble_sample(treble_t *t, unsigned int c, float x)
{
    const float step = x - t->x[c], h = t->high * (t->h[c][0] + step), h2 = t->high * (t->h[c][1] + h - t->h[c][0]);
    float *l = t->l[c];
    t->turns += step * t->step[c] < 0.0f;
    t->x[c] = x; t->step[c] = step; t->h[c][0] = h; t->h[c][1] = h2;
    l[0] += t->low * (h2 - l[0]); l[1] += t->low * (l[0] - l[1]); l[2] += t->low * (l[1] - l[2]);
    t->middle += (double)(l[2] * l[2]);
    t->tone += (double)(step * step);
    t->n += c;
}

static void treble_forget(struct dvs_decoder *dec)
{
    memset(&dec->treble, 0, sizeof dec->treble);
    dec->state.dull = 0;
    dec->riaa.dull = 0u;
}

/* After each block. The pitch of the tone says whether it can be such a record, at about the speed it was cut for: nothing else does, for the speed on the screen rests while
 * a hand holds the record. It has to have it in every block: silence and a slow start together seem to have it as well, and to lack all their treble. */
static void treble_look(struct dvs_decoder *dec, int peak)
{
    treble_t *t = &dec->treble;
    const double here = 0.25 * t->turns / t->n * dec->sample_rate;
    t->all += t->n;
    t->waves += t->turns;
    t->n = t->turns = 0u;
    if (peak > DVS_DULL_QUIET || here < 2000.0 || here > 3000.0) {
        t->all = t->waves = 0u;
        t->middle = t->tone = 0.0;
    }
    if (t->all < dec->sample_rate / 1000u * DVS_DULL_LOOK_MS)
        return;
    const double pitch = 0.25 * t->waves / t->all * dec->sample_rate, step = 2.0 * sin(3.14159265 * pitch / dec->sample_rate);
    const double times = fmin(12.0, t->middle / t->tone * step * step / DVS_DULL_NONE);
    t->all = t->waves = 0u;
    t->middle = t->tone = 0.0;
    if (pitch < 2125.0 || pitch > 2875.0)
        return;
    t->times += (t->times == 0.0 || !dec->state.locked ? 1.0 : 0.4) * (times - t->times); /* as long as no place is read, what was believed before counts for nothing */
    /* A coil that begins at f lets 1 / (1 + (2500 / f)^2) of the tone through, and 1 / (1 + (550 / f)^2) of the middle: 2.4 times is 2000 Hz, 5.6 times 1000 Hz. */
    const double is = t->times < (dec->state.dull ? 1.2 : 1.35) ? 0.0 : sqrt((t->times - 1.0) / (2500.0 * 2500.0 - 550.0 * 550.0 * t->times)) / (2.0 * 3.14159265 * 20e-6);
    if (fabs(is - dec->state.dull) > 0.7 || is == 0.0)
        dec->state.dull = (uint8_t)fmin(15.0, is + 0.5);
    if (dec->state.dull != dec->riaa.dull)
        dvs_curve_dull(&dec->riaa, dec->state.dull);
}

static void submit_frames_to_tc(struct dvs_decoder *dec, const int16_t *pcm, size_t nframes)
{
    int16_t buf[DVS_CHUNK_MAX * 2];
    size_t offset = 0;

    while (offset < nframes) {
        size_t chunk = nframes - offset;
        if (chunk > DVS_CHUNK_MAX)
            chunk = DVS_CHUNK_MAX;

        if (dec->swapped_lr) {
            for (size_t i = 0; i < chunk; i++) {
                buf[i * 2 + 0] = pcm[(offset + i) * 2 + 1];
                buf[i * 2 + 1] = pcm[(offset + i) * 2 + 0];
            }
        } else {
            memcpy(buf, pcm + offset * 2, chunk * 2 * sizeof(int16_t));
        }

        adapt_threshold(&dec->tc);
        timecoder_submit(&dec->tc, buf, chunk);
        offset += chunk;
    }
}

static void replay_preroll(struct dvs_decoder *dec)
{
    if (dec->preroll_count == 0 || !dec->tc_active)
        return;

    size_t start = (dec->preroll_head + DVS_PREROLL_FRAMES - dec->preroll_count) % DVS_PREROLL_FRAMES;
    size_t first = DVS_PREROLL_FRAMES - start;
    if (first > dec->preroll_count)
        first = dec->preroll_count;

    submit_frames_to_tc(dec, dec->preroll + start * 2, first);
    if (dec->preroll_count > first)
        submit_frames_to_tc(dec, dec->preroll, dec->preroll_count - first);
}

/* A definition's lookup table belongs to every deck that plays that record: it goes only with its last user. */
static unsigned int def_users[DVS_MAX_DEFS];
void (*dvs_decoder_building)(int begin);

static unsigned int *users_of(const struct timecode_def *def)
{
    for (size_t i = 0; i < timecoder_definition_count() && i < DVS_MAX_DEFS; i++)
        if (timecoder_definition_at(i) == def)
            return &def_users[i];
    return NULL;
}

static void release_active_tc(struct dvs_decoder *dec, bool free_lut)
{
    if (dec->tc_active) {
        timecoder_clear(&dec->tc);
        dec->tc_active = false;
    }
    if (dec->active_def) {
        unsigned int *users = users_of(dec->active_def);
        if (users && *users > 0u)
            (*users)--;
        if (free_lut && (!users || *users == 0u))
            timecoder_free_definition_lookup(dec->active_def);
    }
    dec->active_def = NULL;
}

static void building(int begin)
{
    if (dvs_decoder_building)
        dvs_decoder_building(begin);
}

static bool activate_profile(struct dvs_decoder *dec,
                             const char *name,
                             bool swapped_lr,
                             bool replay)
{
    const char *lut_dir = dec->lut_dir[0] ? dec->lut_dir : NULL;
    bool other = dec->active_def && strcmp(dec->active_def->name, name) != 0;
    release_active_tc(dec, other); /* that record is gone, or never was there: its table takes up to 60 MB */

    building(1);
    struct timecode_def *def = timecoder_find_definition(name, lut_dir);
    building(0);
    if (!def) {
        dec->state.locked = false;
        dec->had_lock = false;
        dec->state.profile[0] = '\0';
        return false;
    }
    unsigned int *users = users_of(def);
    if (users)
        (*users)++;

    memset(&dec->tc, 0, sizeof(dec->tc)); /* timecoder_init() leaves the bits of the record before */
    timecoder_init(&dec->tc, def, 1.0, dec->sample_rate, dec->phono, false);
    dec->tc_active = true;
    dec->active_def = def;
    dec->swapped_lr = swapped_lr;
    dec->had_lock = false; /* its position owes nothing to the record before */
    look_again(dec);
    dec->needle_pending = false;
    dec->needle_cand_hits = 0;
    dec->steady_samples = 0.0;
    dec->spun = false;

    snprintf(dec->state.profile, sizeof(dec->state.profile), "%s", def->name);
    dec->state.swapped_lr = swapped_lr;

    /* Twice: the reader takes the first tenth of a second to settle on the level, and has the position after the second. */
    for (int i = 0; replay && i < 2; i++)
        replay_preroll(dec);

    return true;
}

/* Chiral LFSR sniffer across normal (orient 0) and swapped L/R (orient 1).
 * Returns true and fills out_name/out_swapped when the bits are a 20-bit or 23-bit record's, and on that record. */
static bool sniffer_feed(struct dvs_decoder *dec,
                         const int16_t *pcm,
                         size_t nframes,
                         const char **out_name,
                         bool *out_swapped)
{
    const double dt = 1.0 / (double)dec->sample_rate;
    const double zero_alpha = dt / (0.001 + dt);
    const size_t ndefs = timecoder_definition_count();

    for (size_t i = 0; i < nframes; i++) {
        double raw_l = (double)pcm[i * 2 + 0];
        double raw_r = (double)pcm[i * 2 + 1];

        for (int o = 0; o < 2; o++) {
            sniff_orient_t *so = &dec->orient[o];
            double l = (o == 0) ? raw_l : raw_r;
            double r = (o == 0) ? raw_r : raw_l;

            /* Zero-crossing detection on left & right (matching xwax). */
            const double thresh_l = crossing_threshold(so->mean_l), thresh_r = crossing_threshold(so->mean_r);
            so->left.swapped = false;
            if (l > so->left.zero + thresh_l && !so->left.positive) {
                so->left.swapped = true;
                so->left.positive = true;
            } else if (l < so->left.zero - thresh_l && so->left.positive) {
                so->left.swapped = true;
                so->left.positive = false;
            }
            so->left.zero += zero_alpha * (l - so->left.zero);

            so->right.swapped = false;
            if (r > so->right.zero + thresh_r && !so->right.positive) {
                so->right.swapped = true;
                so->right.positive = true;
            } else if (r < so->right.zero - thresh_r && so->right.positive) {
                so->right.swapped = true;
                so->right.positive = false;
            }
            so->right.zero += zero_alpha * (r - so->right.zero);

            /* Instantaneous quadrature cross-product matching xwax phase_difference
             * for default primary=right, secondary=left:
             * dphi > 0 iff secondary[now]*primary[prev] - primary[now]*secondary[prev] > 0,
             * i.e. l*prev_r - r*prev_l > 0. */
            double dc_l = l - so->left.zero;
            double dc_r = r - so->right.zero;
            double cross = dc_l * so->prev_r - dc_r * so->prev_l;
            so->quad_ema += 0.02 * (cross - so->quad_ema);
            so->prev_l = dc_l;
            so->prev_r = dc_r;
            so->turn += 0.002 * (cross - so->turn);
            so->turn_all += 0.002 * (fabs(cross) - so->turn_all);
            so->mean_l += 0.002 * (fabs(dc_l) - so->mean_l);
            so->mean_r += 0.002 * (fabs(dc_r) - so->mean_r);

            if (!so->left.swapped && !so->right.swapped)
                continue;

            /* Compute current midpoint thresholds BEFORE updating peak trackers (matches xwax). */
            double thr_l = (so->hi_l > 0.0) ? 0.5 * (so->hi_l + so->lo_l) : 0.0;
            double thr_r = (so->hi_r > 0.0) ? 0.5 * (so->hi_r + so->lo_r) : 0.0;

            /* Feed candidate 20-bit / 23-bit definitions.
             * Prefer normal L/R (o == 0) over swapped L/R (o == 1) by +8 bits to
             * break tie on reciprocal polynomial pairs (serato_2a <-> serato_2b). */
            const unsigned int need_streak = (o == 0) ? DVS_SNIFF_STREAK_MIN : (DVS_SNIFF_STREAK_MIN + 8u);
            for (size_t d = 0; d < ndefs && d < DVS_MAX_DEFS; d++) {
                const struct timecode_def *def = timecoder_definition_at(d);
                if (!def || (def->flags & TIMECODER_TRAKTOR_MK2))
                    continue;
                if (!def_allowed_for_mode(def, dec->mode, dec->exact_profile))
                    continue;
                if (dec->cable && o != dec->cable - 1 && mirror_of(def))
                    continue;

                bool switch_primary = (def->flags & TIMECODER_SWITCH_PRIMARY) != 0;
                bool sec_swapped = switch_primary ? so->right.swapped : so->left.swapped;
                if (!sec_swapped)
                    continue;

                /* Compute direction exactly as xwax does for this definition. */
                double q = switch_primary ? -so->quad_ema : so->quad_ema;
                bool forwards = (q >= 0.0);
                if (def->flags & TIMECODER_SWITCH_PHASE)
                    forwards = !forwards;

                bool switch_polarity = ((def->flags & TIMECODER_SWITCH_POLARITY) != 0) && forwards;
                bool prim_pos = switch_primary ? so->left.positive : so->right.positive;
                if (prim_pos != !switch_polarity)
                    continue;

                double m = switch_primary ? fabs(l - so->left.zero) : fabs(r - so->right.zero);
                double ref = switch_primary ? thr_l : thr_r;
                if (ref <= 0.0)
                    continue;

                unsigned int bit = (m > ref) ? 1u : 0u;
                sniff_cand_t *c = &dec->cand[o][d];

                unsigned int mask = (1u << def->bits) - 1u;
                if (forwards) {
                    c->expected = lfsr_fwd(c->expected, def->taps, def->bits);
                    c->bitstream = (c->bitstream >> 1) | (bit << (def->bits - 1));
                } else {
                    c->expected = lfsr_rev(c->expected, def->taps, def->bits);
                    c->bitstream = ((c->bitstream << 1) & mask) | bit;
                }

                /* Reject both degenerate LFSR fixed points (all-zeros and all-ones). */
                if (c->expected == c->bitstream && c->bitstream != 0u && c->bitstream != mask) {
                    c->streak++;
                    /* A record's code is a good mix of ones and zeros; what music leaves behind mostly is not. */
                    const int ones = __builtin_popcount(c->bitstream);
                    if (c->streak >= need_streak && dec->now >= c->ask_at && ones >= 4 && ones <= def->bits - 4) {
                        building(1);
                        bool found = on_record(def, c->bitstream);
                        building(0);
                        if (found) {
                            *out_name = def->name;
                            *out_swapped = (o == 1);
                            return true;
                        }
                        c->ask_at = dec->now + (uint64_t)(DVS_ASK_AGAIN_MS * dec->sample_rate / 1000.0);
                    }
                } else {
                    c->expected = c->bitstream;
                    c->streak = 0;
                }
            }

            /* Update adaptive high/low peak trackers AFTER reading bits. */
            if (so->left.swapped) {
                double m = fabs(r - so->right.zero);
                if (so->hi_r <= 0.0) {
                    so->hi_r = m;
                    so->lo_r = m;
                } else {
                    if (m > so->hi_r) so->hi_r = m; else so->hi_r += (m - so->hi_r) * 0.005;
                    if (m < so->lo_r) so->lo_r = m; else so->lo_r += (m - so->lo_r) * 0.005;
                }
            }
            if (so->right.swapped) {
                double m = fabs(l - so->left.zero);
                if (so->hi_l <= 0.0) {
                    so->hi_l = m;
                    so->lo_l = m;
                } else {
                    if (m > so->hi_l) so->hi_l = m; else so->hi_l += (m - so->hi_l) * 0.005;
                    if (m < so->lo_l) so->lo_l = m; else so->lo_l += (m - so->lo_l) * 0.005;
                }
            }
        }
    }

    return false;
}

/* The same for the second-generation Traktor records. */
static bool mk2_ears_feed(struct dvs_decoder *dec,
                          const int16_t *pcm,
                          size_t nframes,
                          const char **out_name,
                          bool *out_swapped)
{
    static const char *const first[2] = {"traktor_mk2_a", "traktor_mk2_cd"}; /* one record of each sequence */
    int16_t buf[DVS_CHUNK_MAX * 2];

    for (int o = 0; o < 2; o++) {
        for (int f = 0; f < 2; f++) {
            mk2_ear_t *ear = &dec->mk2_ear[o][f];
            if (ear->on)
                continue;
            memset(ear, 0, sizeof(*ear));
            for (size_t d = 0; d < timecoder_definition_count(); d++)
                if (strcmp(timecoder_definition_at(d)->name, first[f]) == 0)
                    ear->def = *timecoder_definition_at(d);
            ear->def.lookup = true; /* timecoder_init() wants to see one; nothing here looks anything up */
            timecoder_init(&ear->tc, &ear->def, 1.0, dec->sample_rate, dec->phono, false);
            ear->on = true;
        }
    }
    for (size_t offset = 0; offset < nframes; offset += DVS_CHUNK_MAX) {
        size_t chunk = nframes - offset > DVS_CHUNK_MAX ? DVS_CHUNK_MAX : nframes - offset;
        for (int o = 0; o < 2; o++) {
            for (size_t i = 0; i < chunk * 2; i++)
                buf[i] = pcm[offset * 2 + (o ? i ^ 1u : i)];
            for (int f = 0; f < 2; f++) {
                adapt_threshold(&dec->mk2_ear[o][f].tc);
                timecoder_submit(&dec->mk2_ear[o][f].tc, buf, chunk);
            }
        }
    }
    for (int o = 0; o < 2; o++) {
        for (int f = 0; f < 2; f++) {
            mk2_ear_t *ear = &dec->mk2_ear[o][f];
            const struct mk2_subcode *bits = ear->tc.upper_bitstream.valid_counter > ear->tc.lower_bitstream.valid_counter
                                             ? &ear->tc.upper_bitstream : &ear->tc.lower_bitstream;
            const mk2bits_t code = bits->bitstream;
            if (bits->valid_counter < DVS_MK2_STREAK_MIN || dec->now < ear->ask_at)
                continue;
            /* A tone without a code reads as one bit for ever, and that is as predicted. */
            int ones = __builtin_popcountll(code.high) + __builtin_popcountll(code.low);
            if (ones < 20 || ones > ear->def.bits - 20)
                continue;
            for (size_t d = 0; d < timecoder_definition_count(); d++) {
                const struct timecode_def *def = timecoder_definition_at(d);
                if (!(def->flags & TIMECODER_TRAKTOR_MK2) || !u128_eq(def->taps_mk2, ear->def.taps_mk2) ||
                    !def_allowed_for_mode(def, dec->mode, dec->exact_profile))
                    continue;
                building(1);
                bool found = on_record_mk2(def, code);
                building(0);
                if (found) {
                    *out_name = def->name;
                    *out_swapped = (o == 1);
                    return true;
                }
            }
            ear->ask_at = dec->now + (uint64_t)(DVS_ASK_AGAIN_MS * dec->sample_rate / 1000.0);
        }
    }
    return false;
}

/* Learns which way round the cable is. Most records say it themselves; for the two that mirror each other the platter does:
 * it turns steadily, and forwards. Until then they are taken for normal, so one put on through a swapped cable plays
 * backwards for a moment, once. */
static void learn_cable(struct dvs_decoder *dec, size_t nframes, double pitch)
{
    if (dec->cable || !dec->active_def)
        return;
    const char *mirror = mirror_of(dec->active_def);
    if (!mirror || dec->mode == DVS_MODE_EXACT) {
        dec->cable = dec->swapped_lr ? 2 : 1;
        return;
    }
    const double speed = fabs(pitch); /* 33 1/3 and 45 rpm, with 12 % pitch control */
    if (!((speed > 0.88 && speed < 1.12) || (speed > 1.19 && speed < 1.51)) || (pitch < 0.0) != (dec->steady_samples < 0.0))
        dec->steady_samples = 0.0;
    dec->steady_samples += pitch < 0.0 ? -(double)nframes : (double)nframes;
    if (dec->steady_samples >= DVS_FORWARDS_MS * dec->sample_rate / 1000.0)
        dec->cable = dec->swapped_lr ? 2 : 1;
    else if (dec->steady_samples <= -DVS_BACKWARDS_MS * dec->sample_rate / 1000.0)
        (void)activate_profile(dec, mirror, !dec->swapped_lr, true); /* turns forwards from now on, and is learned from that */
}

/* A signal and no position: which record is it? Runs for as long as that lasts, so a record is found however the session
 * started (a platter that comes up to speed, a needle put down by hand, music or hum before it) and after a change of
 * record. What is found replaces the record of before; the same one again only needs its next bits, or a fresh reader when
 * those do not help. */
static void listen_for_record(struct dvs_decoder *dec, const int16_t *pcm, size_t nframes)
{
    const char *name = NULL;
    bool swapped = false;
    if (dec->now < dec->listen_at)
        return;
    bool found = sniffer_feed(dec, pcm, nframes, &name, &swapped);
    /* Left and right of a record are a quarter turn apart and turn one way; no music does. Without that the second look,
     * which costs twenty times as much, is not worth taking. */
    if (!found && dec->mode != DVS_MODE_SERATO && dec->mode != DVS_MODE_PIONEER &&
        dec->unlocked_signal_samples >= (unsigned int)(DVS_MK2_LISTEN_AFTER_MS * dec->sample_rate / 1000.0) &&
        fabs(dec->orient[0].turn) > 0.6 * dec->orient[0].turn_all)
        found = mk2_ears_feed(dec, pcm, nframes, &name, &swapped);
    if (!found)
        return;
    const bool same = dec->tc_active && strcmp(dec->active_def->name, name) == 0 && dec->swapped_lr == swapped;
    if (same && ++dec->same_again < 4u) {
        sniffer_reset(dec);
        return;
    }
    dec->same_again = 0;
    if (!activate_profile(dec, name, swapped, true)) {
        dec->state.profile[0] = '\0';
        dec->listen_at = dec->now + 2u * dec->sample_rate;
    }
    sniffer_reset(dec);
}

static double block_rms_dbfs(const int16_t *pcm, size_t nframes)
{
    if (nframes == 0)
        return -120.0;
    double sum = 0.0;
    for (size_t i = 0; i < nframes * 2; i++) {
        double v = (double)pcm[i] / 32768.0;
        sum += v * v;
    }
    double rms = sqrt(sum / (double)(nframes * 2));
    if (rms <= 1e-6)
        return -120.0;
    return 20.0 * log10(rms);
}

dvs_mode_t dvs_mode_from_string(const char *s)
{
    if (!s || !s[0])
        return DVS_MODE_OFF;
    if (strcmp(s, "auto") == 0)
        return DVS_MODE_AUTO;
    if (strcmp(s, "serato") == 0)
        return DVS_MODE_SERATO;
    if (strcmp(s, "traktor") == 0)
        return DVS_MODE_TRAKTOR;
    if (strcmp(s, "pioneer") == 0)
        return DVS_MODE_PIONEER;
    return DVS_MODE_OFF;
}

const char *dvs_mode_to_string(dvs_mode_t mode)
{
    switch (mode) {
    case DVS_MODE_AUTO:    return "auto";
    case DVS_MODE_SERATO:  return "serato";
    case DVS_MODE_TRAKTOR: return "traktor";
    case DVS_MODE_PIONEER: return "pioneer";
    case DVS_MODE_EXACT:   return "exact";
    case DVS_MODE_OFF:
    default:               return "off";
    }
}

struct dvs_decoder *dvs_decoder_create(unsigned int sample_rate,
                                       dvs_mode_t mode,
                                       const char *exact_profile,
                                       bool phono,
                                       const char *lut_dir)
{
    struct dvs_decoder *dec = calloc(1, sizeof(*dec));
    if (!dec)
        return NULL;

    dec->sample_rate = (sample_rate >= 8000 && sample_rate <= 192000) ? sample_rate : 44100;
    dec->phono = phono;
    if (lut_dir && lut_dir[0])
        snprintf(dec->lut_dir, sizeof(dec->lut_dir), "%s", lut_dir);

    dvs_decoder_set_mode(dec, mode, exact_profile);
    return dec;
}

void dvs_decoder_destroy(struct dvs_decoder *dec)
{
    if (!dec)
        return;
    /* The table stays for the next decoder (a hook that reconnects builds one at once); dvs_decoder_free_all_luts()
     * returns the memory when DVS goes off. */
    release_active_tc(dec, false);
    sniffer_reset(dec);
    free(dec->room);
    free(dec);
}

void dvs_decoder_reset(struct dvs_decoder *dec)
{
    if (!dec)
        return;

    release_active_tc(dec, false);
    sniffer_reset(dec);
    preroll_reset(dec);

    dec->swapped_lr = false;
    /* An explicit reset means a new input, mode or rate: the old record's
     * spin backoff must not keep this record from being listened to. */
    dec->listen_at = 0;
    dec->silent_samples = 0;
    dec->same_again = 0;
    dec->cable = 0;
    dec->size = 0.0f;
    dec->curve = dec->phono; /* first as a cartridge gives it; what has been through a preamp is mostly read this way as well */
    dec->curve_ms = dec->even_ms = 0.0;
    dec->placed_ms = dec->slips = dec->pace = dec->even_at = dec->still_ms = 0.0;
    dec->right = dec->proven = dec->tried = dec->seen = dec->doubted = false;
    dec->turned = false;
    treble_forget(dec);
    dec->riaa.rate = 0;
    look_again(dec);
    dec->steady_samples = 0.0;
    dvs_tempo_forget(&dec->tempo);
    dec->had_lock = false;
    dec->resync_samples = 0;
    dec->expected_pos_ms = dec->last_pos_ms = 0.0;
    dec->needle_pending = false;
    dec->needle_cand_ms = 0.0;
    dec->needle_cand_hits = 0;
    dec->spun = false;

    memset(&dec->state, 0, sizeof(dec->state));
    dec->state.active = (dec->mode != DVS_MODE_OFF);
    dec->state.curve = dec->curve;
    dec->state.stopped = true;
    dec->state.position_ms = -1.0;
    dec->state.signal_dbfs = -120.0;
    dec->state.needle_seq = dec->needle_seq;
    dec->state.needle_ms = dec->needle_ms;
    dec->state.needle_skip_ms = dec->needle_skip_ms;

    /* For explicit Traktor MK2 profile in tests, activate immediately (no 20-bit LFSR). */
    if (dec->mode == DVS_MODE_EXACT && dec->exact_profile[0]) {
        const size_t ndefs = timecoder_definition_count();
        for (size_t i = 0; i < ndefs; i++) {
            const struct timecode_def *d = timecoder_definition_at(i);
            if (d && strcmp(d->name, dec->exact_profile) == 0 &&
                (d->flags & TIMECODER_TRAKTOR_MK2)) {
                (void)activate_profile(dec, dec->exact_profile, false, false);
                break;
            }
        }
    }
}

void dvs_decoder_set_mode(struct dvs_decoder *dec,
                          dvs_mode_t mode,
                          const char *exact_profile)
{
    if (!dec)
        return;
    dec->mode = mode;
    if (exact_profile && exact_profile[0])
        snprintf(dec->exact_profile, sizeof(dec->exact_profile), "%s", exact_profile);
    else
        dec->exact_profile[0] = '\0';

    release_active_tc(dec, true);
    dvs_decoder_reset(dec);
}

void dvs_decoder_set_sample_rate(struct dvs_decoder *dec, unsigned int sample_rate)
{
    if (!dec || sample_rate < 8000 || sample_rate > 192000)
        return;
    if (dec->sample_rate == sample_rate)
        return;
    dec->sample_rate = sample_rate;
    dvs_decoder_reset(dec);
}

/* Records whose secondary channel runs the other way, or whose channels are exchanged, turn backwards. */
static int carrier_hz(const struct dvs_decoder *dec)
{
    if (!dec->active_def)
        return 0;
    bool back = (dec->active_def->flags & TIMECODER_SWITCH_PHASE) != 0;
    if (dec->active_def->flags & TIMECODER_SWITCH_PRIMARY)
        back = !back;
    if (dec->swapped_lr)
        back = !back;
    return back ? -dec->active_def->resolution : dec->active_def->resolution;
}

/* The record stands where it should. */
static void place_is(struct dvs_decoder *dec, double pos_ms)
{
    if (dec->tempo.hums * 1000.0 >= DVS_NEEDLE_AIR_MS)
        dec->air_until = dec->now + dec->sample_rate / 1000u * DVS_NEEDLE_STALE_MS;
    dec->expected_pos_ms = dec->last_pos_ms = pos_ms;
    dec->tempo.rest = dec->tempo.sure = dec->tempo.hums = 0.0;
    dec->needle_pending = false;
    dec->needle_cand_hits = 0;
}

/* Nothing was heard until a moment ago: the needle was in the air, or the record stood. */
static bool was_silent(const struct dvs_decoder *dec) { return dec->tempo.hums * 1000.0 >= DVS_NEEDLE_AIR_MS || dec->now < dec->air_until; }

/* The needle is `by` ms from where the record should be. Was it on the record all the time? */
static bool skipped(const struct dvs_decoder *dec, double by)
{
    /* It hops when it is put down: that is where it was put. */
    if (dec->needle_seq > 1u && dec->needle_skip_ms == 0.0 && dec->now - dec->needle_at < dec->sample_rate * (uint64_t)DVS_NEEDLE_SETTLE_MS / 1000u)
        return false;
    if (!was_silent(dec))
        return true;
    /* A hand held the record still, and let it go or threw it into the next scratch: the needle jumped over whole grooves. Put down by a hand it is seldom right there. */
    const double grooves = by / DVS_GROOVE_MS;
    return dec->tempo.slow * 1000.0 >= DVS_NEEDLE_FLICK_MS && fabs(grooves) > 0.5 && fabs(grooves) < DVS_GROOVES_MAX && fabs(grooves - rint(grooves)) * DVS_GROOVE_MS < DVS_GROOVE_TOL_MS;
}

/* The first groove of a record is at its very edge, where nobody can put a needle down with care, and the first beat of a track has to be scrubbed (#506).
 * So a track begins this far into every vinyl. Position 0 is the first bit of the code (its seed), on all of them at the start of the
 * recorded groove: a PRIME 4 owner reads 1 s at the outermost place of a Serato record that a needle holds. Position 0 of a CD is reached with a button. */
#define DVS_LEAD_IN_MS 10000.0
static double lead_ms(const struct timecode_def *def)
{
    const size_t n = def ? strlen(def->name) : 0;
    return n < 3 || strcmp(def->name + n - 3, "_cd") == 0 ? 0.0 : DVS_LEAD_IN_MS;
}

void dvs_decoder_gap(struct dvs_decoder *dec)
{
    if (!dec)
        return;
    dec->resync_samples = dec->sample_rate / 4; /* the old position can still be read for a few blocks */
    dvs_tempo_gap(&dec->tempo);
}

static void look_again(struct dvs_decoder *dec)
{
    dec->looked = 0;
    dec->even.rate = 0;
    memset(dec->turns, 0, sizeof dec->turns);
    memset(dec->rough, 0, sizeof dec->rough);
}

/* One sample of the signal without the curve (way 0) or with it. */
static void look_at(struct dvs_decoder *dec, int way, float l, float r)
{
    (void)dvs_motion_sample(&dec->turns[way], &dec->even, l, r);
    dec->rough[way] += dec->turns[way].rough;
}

/* Is the record read the wrong way? */
static bool wrong_way(const struct dvs_decoder *dec) { return dec->rough[!dec->curve] < 0.9 * dec->rough[dec->curve]; }

/* The signal as everything after this reads it. From a microphone input it comes some 10 dB lifted, unless it is loud there as well, and with the curve of a
 * phono preamp when the record is not recognised without it (dvs_curve.h). A step down in level stays until the record has been silent for a second. */
static const int16_t *prepare(struct dvs_decoder *dec, const int16_t *pcm, size_t nframes)
{
    if (!dec->phono)
        return pcm;
    if (dec->size == 0.0f || dec->silent_samples > dec->sample_rate / 1000u * DVS_LOUD_FORGET_MS)
        dec->size = DVS_CURVE_LIFT;
    if (dec->room_frames < nframes) {
        float *room = realloc(dec->room, nframes * 2 * (sizeof *room + sizeof(int16_t)));
        if (!room)
            return pcm;
        dec->room = room;
        dec->room_frames = nframes;
    }
    float peak = 0.0f;
    int loudest = 0;
    for (size_t i = 0; i < nframes * 2; i++)
        if (abs(pcm[i]) > loudest)
            loudest = abs(pcm[i]);
    dec->cut_off = loudest >= 32760;
    const int32_t tone = dec->state.locked ? carrier_hz(dec) : 0;
    /* Not a second-generation Traktor record: the middle of its tone moves with every bit, so it never turns evenly, whatever the curve. Whether that is right is told by its
     * place, which is read or not (try_the_other_way). */
    const bool look = tone && dec->active_def && !(dec->active_def->flags & TIMECODER_TRAKTOR_MK2) && dec->looked < dec->sample_rate / 1000u * DVS_CURVE_LOOK_MS &&
                      dec->state.pitch > 0.7 && dec->state.pitch < 1.4;
    if (dec->riaa.rate != dec->sample_rate)
        dvs_curve_set(&dec->riaa, dec->sample_rate);
    const bool treble = dec->curve && !(dec->state.locked && dec->active_def && !(dec->active_def->flags & TIMECODER_TRAKTOR_MK2)); /* not while another maker's record is read */
    if (!treble && dec->state.dull)
        treble_forget(dec);
    if (treble && dec->treble.rate != dec->sample_rate) {
        dec->treble.rate = dec->sample_rate;
        dec->treble.high = expf(-6.2831853f * 250.0f / (float)dec->sample_rate);
        dec->treble.low = 1.0f - expf(-6.2831853f * 900.0f / (float)dec->sample_rate);
    }
    if (look && (dec->even.rate != dec->sample_rate || dec->even.carrier != tone)) {
        look_again(dec);
        dvs_motion_coef_set(&dec->even, dec->sample_rate, tone);
    }
    for (size_t i = 0; i < nframes; i++) {
        /* The upper 16 bits of a sample are always the next lower whole number, and the curve makes ten times as much of the half that is missing. */
        const float l = (float)pcm[i * 2] + 0.5f, r = dec->turned ? -(float)pcm[i * 2 + 1] - 0.5f : (float)pcm[i * 2 + 1] + 0.5f;
        const float cl = dvs_curve_sample(&dec->riaa, 0u, l), cr = dvs_curve_sample(&dec->riaa, 1u, r);
        if (look) {
            look_at(dec, 0, l * DVS_CURVE_LIFT, r * DVS_CURVE_LIFT);
            look_at(dec, 1, cl * DVS_CURVE_LIFT, cr * DVS_CURVE_LIFT);
        }
        if (treble) {
            treble_sample(&dec->treble, 0u, dec->riaa.z[0]);
            treble_sample(&dec->treble, 1u, dec->riaa.z[1]);
        }
        dec->room[i * 2] = dec->curve ? cl : l;
        dec->room[i * 2 + 1] = dec->curve ? cr : r;
    }
    if (look && (dec->looked += (unsigned int)nframes) >= dec->sample_rate / 1000u * DVS_CURVE_LOOK_MS && wrong_way(dec)) {
        dec->state.curve = dec->curve = !dec->curve; /* from the next block on: it is read either way */
        dec->seen = true;
        treble_forget(dec);
    }
    if (treble)
        treble_look(dec, loudest);
    for (size_t i = 0; i < nframes * 2; i++)
        peak = fmaxf(peak, fabsf(dec->room[i]));
    if (peak * dec->size > 32767.0f)
        dec->size = 1.0f;
    int16_t *out = (int16_t *)(void *)(dec->room + nframes * 2);
    for (size_t i = 0; i < nframes * 2; i++) {
        const float v = dec->room[i] * dec->size;
        out[i] = (int16_t)(v > 32767.0f ? 32767.0f : v < -32768.0f ? -32768.0f : v);
    }
    return out;
}

/* A record turns, and nobody knows it: with the curve, or without it, or with one channel turned round, it may. Whatever was believed until now, one after the
 * other is tried until a place is read: nothing in here may wait for something that a wrong belief keeps from happening. Exchanged plugs of which one is turned
 * as well are a quarter of a wave: the record is known, and its place is lost six times a second. Dust makes a record lose it once in a while, and that says
 * nothing about the cables. */
static void try_the_other_way(struct dvs_decoder *dec, double dt_ms)
{
    if (!dec->phono)
        return;
    const double speed = dec->tempo.block * 1000.0 / dt_ms;
    const bool placed = dec->state.signal_present && dec->tc_active && timecoder_get_position(&dec->tc, NULL) >= 0; /* in silence the last place stays */
    /* Another record comes only when the needle was up: a quarter of a second of silence, or a second of a lead that hums. (Or this one was held.) */
    dec->still_ms = dec->state.signal_present && (!dec->had_lock || fabs(speed) > 0.25) ? 0.0 : dec->still_ms + dt_ms; /* no speed without a known record */
    if (dec->still_ms > 1000.0 || dec->silent_samples > dec->sample_rate / 4u) {
        dec->doubted = dec->right = dec->proven = false;
        dec->curve_ms = dec->slips = 0.0;
    }
    /* Evenly is what a platter does that turns: within 3 % of one speed all the while. Not a hand, nor one that starts or runs down, however slowly. */
    dec->pace += 0.2 * (speed - dec->pace);
    dec->even_ms += dt_ms;
    if (!dec->had_lock || fabs(dec->pace - dec->even_at) > 0.03 * fabs(dec->even_at)) {
        dec->even_ms = 0.0;
        dec->even_at = dec->pace;
    }
    dec->slips *= 1.0 - dt_ms / DVS_CURVE_SLIPS_MS;
    if (dec->placed_ms > 0.0 && !placed && !dec->cut_off && dec->even_ms > 300.0 && speed > 0.6 && speed < 1.6)
        dec->slips += 1.0;
    dec->placed_ms = placed ? dec->placed_ms + dt_ms : 0.0;
    const bool doubt = dec->slips > DVS_CURVE_SLIPS && !dec->doubted && !dec->proven;
    if (placed && !doubt) {
        dec->curve_ms = 0.0;
        if (dec->placed_ms > DVS_CURVE_SURE_MS) { /* not only what was left of the record before */
            dec->right = true;
            dec->tried = false;
        }
        dec->proven |= dec->placed_ms > DVS_CURVE_PROVEN_MS;
        return;
    }
    /* The second guess in a row: then nothing of the last record holds. As long as that one counts, the ears for another begin later, and the next guess may
     * come before they have heard enough. */
    bool forget = dec->tried;
    if (doubt) {
        dec->doubted = true;
        dec->turned = !dec->turned;
    } else if (!dec->state.signal_present || dec->proven) {
        return; /* no record, or one that was read like this for a second since the needle came down: it is dust, a hand, or far too quiet, and not the cables */
    } else if (dec->had_lock && (fabs(speed) < 0.6 || fabs(speed) > 1.6)) {
        /* A hand is on the record, or its platter runs down. But what goes on evenly at such a speed, and has not been read since the needle came down, is
         * another maker's, whose tone of 1000 to 3000 Hz is still counted as the last one's. That one could be read as well with the curve as without it, or
         * this one would be read by now. Unevenly it takes eight seconds, as below. */
        if (dec->right || fabs(speed) < 0.25 || fabs(speed) > 3.3)
            return;
        if (dec->even_ms < DVS_CURVE_OTHER_MS && (dec->curve_ms += dt_ms / 16) < DVS_CURVE_AFTER_MS)
            return;
        dec->state.curve = dec->curve = !dec->curve;
        forget = true;
    } else {
        /* Nor does it say anything about the cables that a known record cannot be placed which is far too loud, or which runs backwards: never while the needle
         * stays in the groove, and after a lift not for eight seconds: by hand for a while, or for good because somebody has changed a cable. But a way that
         * is only being tried is wrong then. */
        const bool odd = dec->had_lock && (dec->cut_off || speed < 0.0);
        if (odd && dec->right)
            return;
        dec->curve_ms += odd && !dec->tried ? dt_ms / 16 : dt_ms;
        if (dec->curve_ms < DVS_CURVE_AFTER_MS)
            return;
        /* A second-generation Traktor record is only read with the wires as they should be, but with either curve: after one it is the curve. And when that was only
         * just seen to be right it is the wires alone. */
        const bool mk2 = dec->had_lock && !dec->tried && dec->active_def && (dec->active_def->flags & TIMECODER_TRAKTOR_MK2);
        if (!mk2)
            dec->turned = !dec->turned;
        if (mk2 || (!dec->turned && !dec->seen))
            dec->state.curve = dec->curve = !dec->curve;
        forget |= mk2;
    }
    if (forget && dec->had_lock) { /* from here on it is as after the switch-on: every way in turn, until a record is recognised */
        release_active_tc(dec, true); /* its table takes up to 60 MB */
        dec->had_lock = false;
        dec->listen_at = 0;
        dec->state.carrier_hz = 0;
        dvs_tempo_forget(&dec->tempo);
    }
    dec->curve_ms = dec->even_ms = dec->placed_ms = dec->slips = 0.0;
    dec->right = dec->seen = dec->proven = false;
    dec->tried = true;
    treble_forget(dec); /* heard with the other curve */
    dec->cable = 0; /* learned from the other one */
    dec->steady_samples = 0.0;
    look_again(dec);
    sniffer_reset(dec);
    preroll_reset(dec);
}

void dvs_decoder_set_phono(struct dvs_decoder *dec, bool phono)
{
    if (!dec || dec->phono == phono)
        return;
    dec->phono = phono;
    dvs_decoder_reset(dec);
}

void dvs_decoder_process(struct dvs_decoder *dec,
                         const int16_t *stereo_pcm,
                         size_t nframes,
                         dvs_state_t *out_state)
{
    if (!dec)
        return;

    if (dec->mode == DVS_MODE_OFF || nframes == 0 || !stereo_pcm) {
        dec->state.active = (dec->mode != DVS_MODE_OFF);
        dec->state.stopped = true;
        dec->state.pitch = 0.0;
        if (out_state)
            *out_state = dec->state;
        return;
    }

    const double dt_ms = ((double)nframes * 1000.0) / (double)dec->sample_rate;
    stereo_pcm = prepare(dec, stereo_pcm, nframes);
    const double dbfs = block_rms_dbfs(stereo_pcm, nframes) ;
    dec->state.active = true;
    dec->state.signal_dbfs = dbfs;

    if (dbfs < DVS_SIGNAL_FLOOR_DB) {
        dec->silent_samples += (unsigned int)nframes;
    } else {
        dec->silent_samples = 0;
    }

    const unsigned int silence_stop_samples =
        (unsigned int)((DVS_SILENCE_STOP_MS * (double)dec->sample_rate) / 1000.0);
    const bool is_silent = (dec->silent_samples >= silence_stop_samples);
    dec->state.signal_present = !is_silent;

    try_the_other_way(dec, dt_ms);
    preroll_push(dec, stereo_pcm, nframes);

    dec->now += nframes;
    if (dec->tc_active)
        submit_frames_to_tc(dec, stereo_pcm, nframes);

    /* No position for the signal (zero LUT RAM until a record is recognised). A record that is known and creeps under a hand has none either, and its bits,
     * read at a tenth of their speed, look like any other maker's: the deck lost its record at a cue and stood still until it was recognised again.
     * Another record is put on with the platter turning. */
    const double was = fabs(dec->tempo.block) * 1000.0 / dt_ms; /* the speed in the block before this one */
    const bool creeps = dec->had_lock && was < DVS_LISTEN_SPEED;
    /* A record spun back at ten times its speed was taken for its other side, and the deck ran forwards (#333). A needle that hops is no better. But a spin begins with
     * the needle in the groove. After it was up it may be another maker's record that plays, whose tone, counted as the last one's, seems to be spun: a Traktor of the second
     * generation after a MixVibes, for one, which was then not listened to for seconds. */
    const bool placed = dec->state.signal_present && dec->tc_active && timecoder_get_position(&dec->tc, NULL) >= 0;
    dec->read_ms = placed ? dec->read_ms + dt_ms : 0.0;
    if (dec->silent_samples == 0u)
        dec->spins = was > DVS_LISTEN_TOP || dec->tempo.motion.blind || dec->tempo.motion.after;
    if (dec->silent_samples > dec->sample_rate / 4u && !dec->spins && !dec->tempo.motion.rests)
        dec->lifted = true;
    else if (dec->read_ms > DVS_NEEDLE_STALE_MS)
        dec->lifted = false;
    if (dec->had_lock && !dec->lifted && (was > DVS_LISTEN_TOP || dec->tempo.motion.blind || dec->tempo.motion.after))
        dec->listen_at = dec->now + (uint64_t)DVS_LISTEN_SPUN_MS * dec->sample_rate / 1000u;
    if (is_silent || creeps || (dec->tc_active && timecoder_get_position(&dec->tc, NULL) >= 0)) {
        if (dec->unlocked_signal_samples)
            sniffer_reset(dec);
        dec->same_again = 0;
    } else {
        dec->unlocked_signal_samples += (unsigned int)nframes;
        if (!dec->tc_active ||
            dec->unlocked_signal_samples >= (unsigned int)(DVS_LISTEN_AFTER_MS * dec->sample_rate / 1000.0))
            listen_for_record(dec, stereo_pcm, nframes);
    }
    dec->state.speed = dvs_tempo_feed(&dec->tempo, stereo_pcm, (uint32_t)nframes, dec->sample_rate, dec->had_lock ? carrier_hz(dec) : 0);
    if (dec->tempo.motion.blind || dec->tempo.motion.after) {
        dec->spun = true;
        dec->spun_fits = 0;
    }
    if (dec->tempo.motion.left != dec->left)
        dec->spun = false; /* the needle was lifted out of it */
    dec->left = dec->tempo.motion.left;
    if (!dec->tc_active) {
        dec->state.locked = false;
        dec->state.stopped = true;
        dec->state.pitch = 0.0;
        dec->state.position_ms = -1.0;
        if (out_state)
            *out_state = dec->state;
        return;
    }

    /* Extract pitch, zero-crossing activity, and absolute position from xwax. */
    double when = 0.0;
    signed int raw_pos = timecoder_get_position(&dec->tc, &when);
    double pitch = timecoder_get_pitch(&dec->tc);

    unsigned int min_crossing = dec->tc.primary.crossing_ticker;
    if (dec->tc.secondary.crossing_ticker < min_crossing)
        min_crossing = dec->tc.secondary.crossing_ticker;

    const unsigned int crossing_stop_samples =
        (unsigned int)((DVS_CROSSING_STOP_MS * (double)dec->sample_rate) / 1000.0);

    bool stopped = is_silent ||
                   (min_crossing > crossing_stop_samples) ||
                   (fabs(pitch) < DVS_MIN_ACTIVE_PITCH);

    if (stopped) {
        pitch = 0.0;
    }

    /* Extrapolate absolute position and detect confirmed needle drops. */
    if (dec->had_lock) {
        dec->expected_pos_ms += dec->tempo.block * 1000.0; /* exact, where the estimated pitch is far off in a spin back or a slow push */
        if (dec->expected_pos_ms < 0.0)
            dec->expected_pos_ms = 0.0;
    }

    bool locked = (raw_pos >= 0) && !is_silent;
    double pos_ms = -1.0;

    if (locked) {
        pos_ms = (double)raw_pos + (stopped ? 0.0 : (when * 1000.0 * pitch));
        if (pos_ms < 0.0)
            pos_ms = 0.0;

        if (!dec->had_lock || dec->resync_samples) {
            dec->had_lock = true;
            place_is(dec, pos_ms);
        } else {
            /* Three things are no needle drop: a record that went on as measured; one that stood while its lead hummed; and one that crept
             * along unheard until it was let go. A needle put down on a turning platter is at full speed at once: that one may be close by. */
            const double went = pos_ms - dec->expected_pos_ms, stood = pos_ms - dec->last_pos_ms - dec->tempo.sure * 1000.0;
            const double crept = dec->tempo.slow * 1000.0 < DVS_NEEDLE_LET_GO_MS ? 0.0 : dec->tempo.rest * 1000.0 * DVS_NEEDLE_UNSEEN;
            /* Nor is one that a hand spun: the needle never left the groove, and the track goes on from where the hand let go (#333). Unless it stood, or was in
             * the air, for a while and turns all at once now: that is a needle put down. */
            if (dec->spun) {
                dec->spun_fits = fabs(went) < DVS_NEEDLE_CONFIRM_TOL_MS ? dec->spun_fits + 1u : 0u;
                if (!dec->spun_fits)
                    dvs_tempo_gap(&dec->tempo);
                if (dec->spun_fits >= DVS_SPUN_FITS || (was_silent(dec) && dec->tempo.slow * 1000.0 < DVS_NEEDLE_LET_GO_MS))
                    dec->spun = false;
            }
            if (dec->spun) {
                place_is(dec, pos_ms);
            } else if (fmin(fabs(went), fabs(stood)) > DVS_NEEDLE_JUMP_MS + (crept < DVS_NEEDLE_UNSEEN_MAX_MS ? crept : DVS_NEEDLE_UNSEEN_MAX_MS)) {
                /* Three readings in a row are one and the same bit while the record creeps: they prove nothing. */
                if (fabs(dec->tempo.block) * 1000.0 < DVS_LISTEN_SPEED * dt_ms) {
                    dec->needle_pending = false;
                    dec->needle_cand_hits = 0;
                } else if (dec->needle_pending &&
                    fabs(pos_ms - (dec->needle_cand_ms + dt_ms * pitch)) < DVS_NEEDLE_CONFIRM_TOL_MS) {
                    dec->needle_cand_hits++;
                    dec->needle_cand_ms = pos_ms;
                    if (dec->needle_cand_hits >= 2) {
                        dec->needle_seq++;
                        dec->needle_ms = pos_ms;
                        dec->needle_skip_ms = skipped(dec, went) ? went : 0.0;
                        dec->needle_at = dec->now;
                        dvs_tempo_gap(&dec->tempo);
                        place_is(dec, pos_ms);
                    }
                } else {
                    dec->needle_pending = true;
                    dec->needle_cand_ms = pos_ms;
                    dec->needle_cand_hits = 1;
                }
            } else {
                place_is(dec, pos_ms);
            }
        }
    } else {
        dec->needle_pending = false;
        dec->needle_cand_hits = 0;
    }

    dec->resync_samples -= dec->resync_samples < nframes ? dec->resync_samples : (unsigned int)nframes;

    dec->state.locked = locked;
    dec->state.stopped = stopped;
    dec->state.pitch = pitch;
    dec->state.position_ms = pos_ms;
    dec->state.swapped_lr = dec->swapped_lr;
    dec->state.needle_seq = dec->needle_seq;
    dec->state.needle_ms = dec->needle_ms;
    dec->state.needle_skip_ms = dec->needle_skip_ms;
    dec->state.carrier_hz = dec->had_lock ? (dec->turned ? -carrier_hz(dec) : carrier_hz(dec)) : 0; /* for whoever follows the signal as it comes */
    dec->state.turned = dec->turned;
    dec->state.lead_ms = lead_ms(dec->active_def);

    if (out_state)
        *out_state = dec->state;
    if (locked)
        learn_cable(dec, nframes, pitch); /* last: it may put another reader in place */
}

void dvs_decoder_free_all_luts(void)
{
    timecoder_free_lookup();
}
