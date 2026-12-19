/*
 * EngineX OS — DVS Timecode Decoder Wrapper (#333)
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

#include "dvs_decoder.h"

#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "timecoder.h"

#define DVS_MAX_DEFS 24
#define DVS_PREROLL_FRAMES 4096
#define DVS_SNIFF_STREAK_MIN 26
#define DVS_SIGNAL_FLOOR_DB (-45.0)
#define DVS_SILENCE_STOP_MS 15.0
#define DVS_CROSSING_STOP_MS 45.0
#define DVS_MIN_ACTIVE_PITCH 0.015
#define DVS_NEEDLE_JUMP_MS 150.0
#define DVS_NEEDLE_CONFIRM_TOL_MS 45.0
#define DVS_MK2_FALLBACK_MS 180.0
#define DVS_REDETECT_UNLOCKED_MS 400.0
#define DVS_CHUNK_MAX 512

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
    double cross_period;  /* EMA of samples between left zero-crossings (half-cycle) */
    unsigned int cross_ticker;
    double ref_pos_l;
    double ref_neg_l;
    double ref_pos_r;
    double ref_neg_r;
    double hi_l, lo_l;
    double hi_r, lo_r;
} sniff_orient_t;

typedef struct {
    unsigned int bitstream;
    unsigned int expected;
    unsigned int streak;
    bool last_fwd;
} sniff_cand_t;

struct dvs_decoder {
    unsigned int sample_rate;
    dvs_mode_t mode;
    char exact_profile[32];
    bool phono;
    char lut_dir[256];

    /* Active xwax timecoder state (lazy, allocated only once profile is chosen). */
    bool tc_active;
    struct timecoder tc;
    struct timecode_def *active_def;
    bool swapped_lr;

    /* Chiral zero-LUT-RAM sniffer state (2 stereo orientations x N definitions). */
    sniff_orient_t orient[2];
    sniff_cand_t cand[2][DVS_MAX_DEFS];
    unsigned int sniff_signal_samples;
    unsigned int unlocked_signal_samples;
    unsigned int mk2_attempt;
    unsigned int mk2_swap_tried;
    unsigned int traktor_b_checked;
    unsigned int serato_recip_checked;

    /* Rolling stereo PCM pre-roll for immediate lock upon profile detection. */
    int16_t preroll[DVS_PREROLL_FRAMES * 2];
    size_t preroll_head;
    size_t preroll_count;

    /* Stop & needle-drop tracking. */
    unsigned int silent_samples;
    bool had_lock;
    double expected_pos_ms;
    bool needle_pending;
    double needle_cand_ms;
    unsigned int needle_cand_hits;
    uint32_t needle_seq;
    double needle_ms;

    dvs_state_t state;
};

static inline unsigned int lfsr_bit(unsigned int code, unsigned int taps)
{
    unsigned int taken = code & taps;
    unsigned int xrs = 0;
    while (taken != 0u) {
        xrs ^= (taken & 1u);
        taken >>= 1;
    }
    return xrs;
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
        /* Skip duplicate-prefix mixvibes_7inch (covered by mixvibes_v2) and
         * traktor_b (same polynomial as traktor_a; handled by side-B fallback). */
        if (strcmp(def->name, "mixvibes_7inch") == 0)
            return false;
        if (strcmp(def->name, "traktor_b") == 0)
            return false;
        return true;
    default:
        return false;
    }
}

static void sniffer_reset(struct dvs_decoder *dec)
{
    memset(dec->orient, 0, sizeof(dec->orient));
    memset(dec->cand, 0, sizeof(dec->cand));
    dec->sniff_signal_samples = 0;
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

static void release_active_tc(struct dvs_decoder *dec, bool free_mk2_lut)
{
    if (dec->tc_active) {
        timecoder_clear(&dec->tc);
        dec->tc_active = false;
    }
    if (free_mk2_lut && dec->active_def && (dec->active_def->flags & TIMECODER_TRAKTOR_MK2)) {
        timecoder_free_definition_lookup(dec->active_def);
    }
    dec->active_def = NULL;
}

static bool activate_profile(struct dvs_decoder *dec,
                             const char *name,
                             bool swapped_lr,
                             bool replay)
{
    const char *lut_dir = dec->lut_dir[0] ? dec->lut_dir : NULL;
    bool free_old_mk2 = dec->active_def && strcmp(dec->active_def->name, name) != 0;
    release_active_tc(dec, free_old_mk2);

    struct timecode_def *def = timecoder_find_definition(name, lut_dir);
    if (!def)
        return false;

    timecoder_init(&dec->tc, def, 1.0, dec->sample_rate, dec->phono, false);
    dec->tc_active = true;
    dec->active_def = def;
    dec->swapped_lr = swapped_lr;
    dec->unlocked_signal_samples = 0;

    snprintf(dec->state.profile, sizeof(dec->state.profile), "%s", def->name);
    dec->state.swapped_lr = swapped_lr;

    if (replay)
        replay_preroll(dec);

    return true;
}

/* Chiral LFSR sniffer across normal (orient 0) and swapped L/R (orient 1).
 * Returns true and fills out_name/out_swapped if a 20-bit or 23-bit profile locks. */
static bool sniffer_feed(struct dvs_decoder *dec,
                         const int16_t *pcm,
                         size_t nframes,
                         const char **out_name,
                         bool *out_swapped)
{
    const double dt = 1.0 / (double)dec->sample_rate;
    const double zero_alpha = dt / (0.001 + dt);
    const double thresh = dec->phono ? 8.0 : 128.0;
    const size_t ndefs = timecoder_definition_count();

    for (size_t i = 0; i < nframes; i++) {
        double raw_l = (double)pcm[i * 2 + 0];
        double raw_r = (double)pcm[i * 2 + 1];

        for (int o = 0; o < 2; o++) {
            sniff_orient_t *so = &dec->orient[o];
            double l = (o == 0) ? raw_l : raw_r;
            double r = (o == 0) ? raw_r : raw_l;

            /* Zero-crossing detection on left & right (matching xwax). */
            so->left.swapped = false;
            if (l > so->left.zero + thresh && !so->left.positive) {
                so->left.swapped = true;
                so->left.positive = true;
            } else if (l < so->left.zero - thresh && so->left.positive) {
                so->left.swapped = true;
                so->left.positive = false;
            }
            so->left.zero += zero_alpha * (l - so->left.zero);

            so->right.swapped = false;
            if (r > so->right.zero + thresh && !so->right.positive) {
                so->right.swapped = true;
                so->right.positive = true;
            } else if (r < so->right.zero - thresh && so->right.positive) {
                so->right.swapped = true;
                so->right.positive = false;
            }
            so->right.zero += zero_alpha * (r - so->right.zero);

            so->cross_ticker++;
            if (so->left.swapped) {
                if (so->cross_ticker > 1 && so->cross_ticker < dec->sample_rate / 4) {
                    if (so->cross_period <= 0.0)
                        so->cross_period = (double)so->cross_ticker;
                    else
                        so->cross_period += 0.05 * ((double)so->cross_ticker - so->cross_period);
                }
                so->cross_ticker = 0;
            }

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
                    if (c->streak >= need_streak) {
                        *out_name = def->name;
                        *out_swapped = (o == 1);
                        return true;
                    }
                } else {
                    c->expected = c->bitstream;
                    c->streak = 0;
                }
                c->last_fwd = forwards;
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

static double sniffer_est_freq_hz(const struct dvs_decoder *dec)
{
    double p = dec->orient[0].cross_period;
    if (p <= 1.0)
        return 0.0;
    /* Half-cycle period -> full wave frequency is sr / (2 * p). */
    return (double)dec->sample_rate / (2.0 * p);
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
    release_active_tc(dec, true);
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
    dec->silent_samples = 0;
    dec->unlocked_signal_samples = 0;
    dec->mk2_attempt = 0;
    dec->mk2_swap_tried = 0;
    dec->traktor_b_checked = 0;
    dec->serato_recip_checked = 0;
    dec->had_lock = false;
    dec->expected_pos_ms = 0.0;
    dec->needle_pending = false;
    dec->needle_cand_ms = 0.0;
    dec->needle_cand_hits = 0;

    memset(&dec->state, 0, sizeof(dec->state));
    dec->state.active = (dec->mode != DVS_MODE_OFF);
    dec->state.stopped = true;
    dec->state.position_ms = -1.0;
    dec->state.signal_dbfs = -120.0;
    dec->state.needle_seq = dec->needle_seq;
    dec->state.needle_ms = dec->needle_ms;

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

static bool try_mk2_fallback(struct dvs_decoder *dec)
{
    if (dec->mode != DVS_MODE_AUTO && dec->mode != DVS_MODE_TRAKTOR)
        return false;

    double est_hz = sniffer_est_freq_hz(dec);
    if (dec->mode == DVS_MODE_AUTO && (est_hz < 1300.0 || est_hz > 5000.0))
        return false;

    /* Order MK2 candidates by estimated carrier frequency (3000 Hz CD vs 2500 Hz vinyl). */
    const char *order_cd[3] = { "traktor_mk2_cd", "traktor_mk2_a", "traktor_mk2_b" };
    const char *order_vn[3] = { "traktor_mk2_a", "traktor_mk2_b", "traktor_mk2_cd" };
    const char **order = (est_hz >= 2750.0) ? order_cd : order_vn;

    /* 6 attempts: 3 profiles x 2 stereo orientations. */
    unsigned int idx = dec->mk2_attempt % 6;
    const char *name = order[idx / 2];
    bool swapped = (idx % 2) == 1;
    dec->mk2_attempt++;

    return activate_profile(dec, name, swapped, true);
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
    const double dbfs = block_rms_dbfs(stereo_pcm, nframes);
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

    preroll_push(dec, stereo_pcm, nframes);

    /* Phase 1: Profile detection (zero LUT RAM until matched). */
    if (!dec->tc_active) {
        if (!is_silent) {
            dec->sniff_signal_samples += (unsigned int)nframes;
            const char *matched_name = NULL;
            bool matched_swapped = false;
            if (sniffer_feed(dec, stereo_pcm, nframes, &matched_name, &matched_swapped)) {
                (void)activate_profile(dec, matched_name, matched_swapped, true);
            } else {
                unsigned int mk2_wait =
                    (unsigned int)((DVS_MK2_FALLBACK_MS * (double)dec->sample_rate) / 1000.0);
                if (dec->sniff_signal_samples >= mk2_wait) {
                    (void)try_mk2_fallback(dec);
                }
            }
        }
        if (!dec->tc_active) {
            dec->state.locked = false;
            dec->state.stopped = true;
            dec->state.pitch = 0.0;
            dec->state.position_ms = -1.0;
            if (out_state)
                *out_state = dec->state;
            return;
        }
    } else {
        submit_frames_to_tc(dec, stereo_pcm, nframes);
    }

    /* Handle same-polynomial (traktor_a <-> traktor_b) and reciprocal-polynomial
     * (serato_2a <-> serato_2b) disambiguation when a non-degenerate bitstream
     * matches the polynomial (valid_counter >= 32) but misses this side's LUT. */
    if (dec->tc_active && dec->active_def &&
        !(dec->active_def->flags & TIMECODER_TRAKTOR_MK2) &&
        dec->mode != DVS_MODE_EXACT &&
        dec->tc.valid_counter >= 32) {
        unsigned int mask = (1u << dec->active_def->bits) - 1u;
        if (dec->tc.bitstream != 0u && dec->tc.bitstream != mask) {
            double when_tmp = 0.0;
            if (timecoder_get_position(&dec->tc, &when_tmp) < 0) {
                if (strcmp(dec->active_def->name, "traktor_a") == 0 && !dec->traktor_b_checked) {
                    dec->traktor_b_checked = 1;
                    (void)activate_profile(dec, "traktor_b", dec->swapped_lr, true);
                } else if (strcmp(dec->active_def->name, "serato_2a") == 0 && !dec->serato_recip_checked) {
                    dec->serato_recip_checked = 1;
                    (void)activate_profile(dec, "serato_2b", !dec->swapped_lr, true);
                } else if (strcmp(dec->active_def->name, "serato_2b") == 0 && !dec->serato_recip_checked) {
                    dec->serato_recip_checked = 1;
                    (void)activate_profile(dec, "serato_2a", !dec->swapped_lr, true);
                }
            }
        }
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

    /* If we have strong signal for a sustained window BEFORE initial lock
     * (e.g. swapped cable on MK2, or wrong candidate), fall back to re-detect.
     * Never flip cable orientation once a profile has already locked (had_lock). */
    if (!is_silent && raw_pos < 0 && !dec->had_lock) {
        dec->unlocked_signal_samples += (unsigned int)nframes;
        unsigned int redetect_samples = (unsigned int)(
            ((dec->mk2_swap_tried == 1 ? 200.0 : DVS_REDETECT_UNLOCKED_MS) *
             (double)dec->sample_rate) / 1000.0);
        if (dec->unlocked_signal_samples >= redetect_samples) {
            dec->unlocked_signal_samples = 0;
            if (dec->active_def && (dec->active_def->flags & TIMECODER_TRAKTOR_MK2)) {
                if (dec->mode == DVS_MODE_EXACT) {
                    /* Probe swapped L/R once; if that still fails to lock, revert to normal L/R
                     * so cold-start reverse playback preserves its true negative pitch. */
                    if (dec->mk2_swap_tried == 0) {
                        dec->mk2_swap_tried = 1;
                        (void)activate_profile(dec, dec->exact_profile, true, true);
                    } else if (dec->mk2_swap_tried == 1) {
                        dec->mk2_swap_tried = 2;
                        (void)activate_profile(dec, dec->exact_profile, false, true);
                    }
                } else {
                    (void)try_mk2_fallback(dec);
                }
            } else {
                /* Re-run cheap chiral sniffer (e.g. cable swapped or different record). */
                const char *matched_name = NULL;
                bool matched_swapped = false;
                if (sniffer_feed(dec, stereo_pcm, nframes, &matched_name, &matched_swapped)) {
                    if (!dec->active_def ||
                        strcmp(dec->active_def->name, matched_name) != 0 ||
                        dec->swapped_lr != matched_swapped) {
                        dec->traktor_b_checked = 0;
                        (void)activate_profile(dec, matched_name, matched_swapped, true);
                    }
                }
            }
            /* Re-read after any switch. */
            if (dec->tc_active) {
                raw_pos = timecoder_get_position(&dec->tc, &when);
                pitch = stopped ? 0.0 : timecoder_get_pitch(&dec->tc);
            }
        }
    } else if (raw_pos >= 0) {
        dec->unlocked_signal_samples = 0;
    }

    /* Extrapolate absolute position and detect confirmed needle drops. */
    if (dec->had_lock) {
        dec->expected_pos_ms += dt_ms * pitch;
        if (dec->expected_pos_ms < 0.0)
            dec->expected_pos_ms = 0.0;
    }

    bool locked = (raw_pos >= 0) && !is_silent;
    double pos_ms = -1.0;

    if (locked) {
        pos_ms = (double)raw_pos + (stopped ? 0.0 : (when * 1000.0 * pitch));
        if (pos_ms < 0.0)
            pos_ms = 0.0;

        if (!dec->had_lock) {
            dec->had_lock = true;
            dec->expected_pos_ms = pos_ms;
            dec->needle_pending = false;
            dec->needle_cand_hits = 0;
        } else {
            double err = fabs(pos_ms - dec->expected_pos_ms);
            if (err > DVS_NEEDLE_JUMP_MS) {
                if (dec->needle_pending &&
                    fabs(pos_ms - (dec->needle_cand_ms + dt_ms * pitch)) < DVS_NEEDLE_CONFIRM_TOL_MS) {
                    dec->needle_cand_hits++;
                    dec->needle_cand_ms = pos_ms;
                    if (dec->needle_cand_hits >= 2) {
                        dec->needle_seq++;
                        dec->needle_ms = pos_ms;
                        dec->expected_pos_ms = pos_ms;
                        dec->needle_pending = false;
                        dec->needle_cand_hits = 0;
                    }
                } else {
                    dec->needle_pending = true;
                    dec->needle_cand_ms = pos_ms;
                    dec->needle_cand_hits = 1;
                }
            } else {
                dec->expected_pos_ms = pos_ms;
                dec->needle_pending = false;
                dec->needle_cand_hits = 0;
            }
        }
    } else {
        dec->needle_pending = false;
        dec->needle_cand_hits = 0;
    }

    dec->state.locked = locked;
    dec->state.stopped = stopped;
    dec->state.pitch = pitch;
    dec->state.position_ms = pos_ms;
    dec->state.swapped_lr = dec->swapped_lr;
    dec->state.needle_seq = dec->needle_seq;
    dec->state.needle_ms = dec->needle_ms;

    if (out_state)
        *out_state = dec->state;
}

void dvs_decoder_free_all_luts(void)
{
    timecoder_free_lookup();
}
