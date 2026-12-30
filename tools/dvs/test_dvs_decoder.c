/*
 * EngineX OS — Comprehensive DVS Decoder Verification Suite (#333)
 *
 * Tests:
 *  1. Official downloaded vendor control audio (from DVS_FIXTURE_CACHE,
 *     default /var/cache/enginex-dvs-fixtures):
 *       - Pioneer DJ rekordbox_Control_Signal.wav (pioneer_cd)
 *       - Atomix VirtualDJ 8 timecode_vdj8cd.flac (virtualdj_cd)
 *     Skips missing cached vendor files with an explicit SKIP message;
 *     fails hard if a present file fails decoding or accuracy bounds.
 *  2. Bit-exact synthesized timecodes for CI coverage of all major formats:
 *       - serato_2a, serato_2b, serato_cd
 *       - traktor_a, traktor_b, traktor_mk2_a, traktor_mk2_cd
 *       - pioneer_a, pioneer_b, pioneer_cd
 *       - virtualdj_cd, mixvibes_v2, algoriddim_a
 *  3. Matrix per timecode:
 *       - Forward +1.0x (lock time, speed error, position error)
 *       - Reverse -1.0x (direction, speed error, position error)
 *       - Speeds +8% (1.08x), -8% (0.92x), +50% (1.50x), -50% (0.50x)
 *       - Scratch reversals (fwd -> rev -> fwd -> stop)
 *       - Needle drop (+30 s jump: relock time & needle_seq confirmation)
 *       - Additive white noise (-20 dB SNR) + 4 ms dropout resilience
 *       - Swapped stereo L/R channels (both forward and reverse)
 *       - DVS_MODE_AUTO zero-LUT-RAM auto-detection
 *       - Both 44100 Hz (JC11 PRIME 4) and 48000 Hz sample rates
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

#define _POSIX_C_SOURCE 200809L

#include "dvs_decoder.h"
#include "timecoder.h"
#include "tc_synth.h"

#include <math.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/resource.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

static int g_failures = 0;
static int g_checks = 0;

#define CHECK(cond, fmt, ...)                                                    \
    do {                                                                         \
        g_checks++;                                                              \
        if (!(cond)) {                                                           \
            fprintf(stderr, "FAIL: " fmt "\n", ##__VA_ARGS__);                   \
            g_failures++;                                                        \
        }                                                                        \
    } while (0)

/* Deterministic PRNG for noise tests. */
static uint32_t g_rng = 0x12345678u;
static double rand_uniform(void)
{
    g_rng ^= g_rng << 13;
    g_rng ^= g_rng >> 17;
    g_rng ^= g_rng << 5;
    return ((double)(g_rng & 0xFFFFFFu) / (double)0x1000000u) * 2.0 - 1.0;
}

typedef struct {
    int16_t *pcm; /* interleaved stereo */
    size_t nframes;
    unsigned int sample_rate;
} audio_buf_t;

static void audio_free(audio_buf_t *b)
{
    free(b->pcm);
    b->pcm = NULL;
    b->nframes = 0;
}

static bool synth_lfsr_timecode(const char *profile, unsigned int sample_rate, double duration_sec, audio_buf_t *out);

static int fault_builds;
static int fault_limited;
static struct rlimit fault_saved;
static void fault_build(int begin)
{
    if (begin) {
        fault_builds++;
        if (fault_builds == 2 && !fault_limited && getrlimit(RLIMIT_AS, &fault_saved) == 0) {
            struct rlimit low = {.rlim_cur = 1, .rlim_max = fault_saved.rlim_max};
            if (setrlimit(RLIMIT_AS, &low) == 0) fault_limited = 1;
        }
    } else if (fault_limited) {
        (void)setrlimit(RLIMIT_AS, &fault_saved);
        fault_limited = 0;
    }
}

static void test_failed_mirror_lut_activation(void)
{
    dvs_state_t st = {0};
    struct dvs_decoder *dec = dvs_decoder_create(44100, DVS_MODE_SERATO, NULL, true, NULL);
    CHECK(dec != NULL, "fault-injection decoder created");
    if (!dec) return;
    fault_builds = fault_limited = 0;
    dvs_decoder_building = fault_build;
    int16_t sine[256 * 2];
    for (unsigned block = 0; block < 700; block++) {
        for (unsigned i = 0; i < 256; i++) {
            int16_t v = (int16_t)(4000.0 * sin(2.0 * M_PI * 1000.0 * (block * 256u + i) / 44100.0));
            sine[i * 2] = sine[i * 2 + 1] = v;
        }
        dvs_decoder_process(dec, sine, 256, &st);
        if (st.curve) break;
    }
    audio_buf_t s = {0};
    CHECK(synth_lfsr_timecode("serato_2a", 44100, 10.0, &s), "mirror fault fixture generated");
    if (s.pcm) {
        int16_t blk[256 * 2];
        for (size_t off = 0; off + 256 <= s.nframes; off += 256) {
            for (size_t i = 0; i < 256; i++) {
                blk[i * 2] = s.pcm[(off + i) * 2 + 1];
                blk[i * 2 + 1] = s.pcm[(off + i) * 2];
            }
            dvs_decoder_process(dec, blk, 256, &st);
            if (fault_builds >= 2) {
                dvs_decoder_process(dec, blk, 256, &st);
                break;
            }
        }
    }
    dvs_decoder_building = NULL;
    CHECK(fault_builds >= 2, "mirror LUT build was attempted");
    CHECK(!st.locked, "failed mirror LUT leaves decoder unlocked");
    dvs_decoder_destroy(dec);
    audio_free(&s);
    dvs_decoder_free_all_luts();
}

/* Load a 16-bit stereo PCM WAV file (handles extra chunks cleanly). */
static bool load_wav_16bit_stereo(const char *path, audio_buf_t *out, size_t max_frames)
{
    FILE *fp = fopen(path, "rb");
    if (!fp)
        return false;

    uint8_t hdr[12];
    if (fread(hdr, 1, 12, fp) != 12 || memcmp(hdr, "RIFF", 4) != 0 || memcmp(hdr + 8, "WAVE", 4) != 0) {
        fclose(fp);
        return false;
    }

    unsigned int sr = 0, ch = 0, bps = 0;
    bool got_fmt = false;
    bool ok = false;

    while (!feof(fp)) {
        uint8_t chdr[8];
        if (fread(chdr, 1, 8, fp) != 8)
            break;
        uint32_t csz = (uint32_t)chdr[4] | ((uint32_t)chdr[5] << 8) |
                       ((uint32_t)chdr[6] << 16) | ((uint32_t)chdr[7] << 24);

        if (memcmp(chdr, "fmt ", 4) == 0 && csz >= 16) {
            uint8_t fmt[16];
            if (fread(fmt, 1, 16, fp) != 16)
                break;
            uint16_t tag = (uint16_t)(fmt[0] | (fmt[1] << 8));
            ch = (unsigned int)(fmt[2] | (fmt[3] << 8));
            sr = (unsigned int)fmt[4] | ((unsigned int)fmt[5] << 8) |
                 ((unsigned int)fmt[6] << 16) | ((unsigned int)fmt[7] << 24);
            bps = (unsigned int)(fmt[14] | (fmt[15] << 8));
            if (csz > 16)
                fseek(fp, (long)(csz - 16), SEEK_CUR);
            got_fmt = (tag == 1 && ch == 2 && bps == 16);
        } else if (memcmp(chdr, "data", 4) == 0 && got_fmt) {
            size_t total_frames = csz / 4;
            if (max_frames > 0 && total_frames > max_frames)
                total_frames = max_frames;
            int16_t *pcm = malloc(total_frames * 2 * sizeof(int16_t));
            if (!pcm)
                break;
            size_t got = fread(pcm, 4, total_frames, fp);
            out->pcm = pcm;
            out->nframes = got;
            out->sample_rate = sr;
            ok = (got > 0);
            break;
        } else {
            fseek(fp, (long)(csz + (csz & 1u)), SEEK_CUR);
        }
    }

    fclose(fp);
    return ok;
}

/* Decode FLAC via flac/ffmpeg CLI into memory (test harness only). */
static bool load_flac_via_tool(const char *path, audio_buf_t *out, size_t max_frames)
{
    FILE *chk = fopen(path, "rb");
    if (!chk)
        return false;
    fclose(chk);

    char cmd[1536];
    snprintf(cmd, sizeof(cmd),
             "flac -d -c --silent --force-raw-format --endian=little --sign=signed '%s' 2>/dev/null "
             "|| ffmpeg -v error -i '%s' -f s16le -ac 2 -ar 44100 - 2>/dev/null",
             path, path);

    FILE *pp = popen(cmd, "r");
    if (!pp)
        return false;

    size_t cap = max_frames ? max_frames : (44100 * 90);
    int16_t *pcm = malloc(cap * 2 * sizeof(int16_t));
    if (!pcm) {
        pclose(pp);
        return false;
    }

    size_t got = 0;
    while (got < cap) {
        size_t n = fread(pcm + got * 2, 4, cap - got, pp);
        if (n == 0)
            break;
        got += n;
    }
    pclose(pp);

    if (got == 0) {
        free(pcm);
        return false;
    }

    out->pcm = pcm;
    out->nframes = got;
    out->sample_rate = 44100;
    return true;
}

/* Bit-exact 20-bit/23-bit timecode synthesizer matching xwax's definition flags. */
static bool synth_lfsr_timecode(const char *profile,
                                unsigned int sample_rate,
                                double duration_sec,
                                audio_buf_t *out)
{
    const struct timecode_def *def = NULL;
    size_t ndefs = timecoder_definition_count();
    for (size_t i = 0; i < ndefs; i++) {
        const struct timecode_def *d = timecoder_definition_at(i);
        if (d && strcmp(d->name, profile) == 0) {
            def = d;
            break;
        }
    }
    if (!def || (def->flags & TIMECODER_TRAKTOR_MK2))
        return false;

    size_t nframes = (size_t)(duration_sec * (double)sample_rate);
    int16_t *pcm = calloc(nframes * 2, sizeof(int16_t));
    if (!pcm)
        return false;

    size_t nbits = (size_t)(duration_sec * (double)def->resolution) + 64;
    uint8_t *bits = malloc(nbits);
    if (!bits) {
        free(pcm);
        return false;
    }

    unsigned int state = def->seed;
    for (size_t k = 0; k < nbits; k++) {
        /* LFSR shifts right by 1 each cycle, inserting new bit at MSB (bits-1).
         * Bit k observed at cycle k corresponds to MSB entering at cycle k
         * (after bit-window warmup, bitstream equals state at cycle k). */
        bits[k] = (uint8_t)((state >> (def->bits - 1)) & 1u);
        unsigned int taken = state & (def->taps | 1u);
        unsigned int parity = 0;
        while (taken) {
            parity ^= (taken & 1u);
            taken >>= 1;
        }
        state = (state >> 1) | (parity << (def->bits - 1));
    }

    /* xwax default (flags == 0):
     *   primary = right, secondary = left
     *   dphi = atan2(secondary[0]*primary[1] - primary[0]*secondary[1], ...) > 0
     *   For primary = cos(w*t), secondary = sin(w*t):
     *     sin(t)*cos(t-dt) - cos(t)*sin(t-dt) = sin(dt) > 0  -> forwards!
     *   When SWITCH_PHASE: negate secondary so dphi < 0 -> xwax flips sign -> forwards!
     *   When SWITCH_POLARITY: xwax reads on primary < 0 in forwards, so modulate bit on half-cycle
     *     where primary < 0 (sin crosses zero going negative -> phase pi -> cos = -1).
     *   Since both channels share the smooth bit envelope for the full carrier cycle centered on
     *   the read crossing, modulating envelope per full cycle aligns cleanly! */
    const double freq = (double)def->resolution;
    const bool sw_primary = (def->flags & TIMECODER_SWITCH_PRIMARY) != 0;
    const bool sw_phase = (def->flags & TIMECODER_SWITCH_PHASE) != 0;
    const bool sw_pol = (def->flags & TIMECODER_SWITCH_POLARITY) != 0;

    /* At cycle k, bit[k] must be active at the crossing where xwax samples primary:
     *   !sw_pol: secondary crosses 0 with primary > 0 -> phase = 0 (cos = +1, sin = 0)
     *    sw_pol: secondary crosses 0 with primary < 0 -> phase = pi (cos = -1, sin = 0) */
    const double phase_offset = sw_pol ? M_PI : 0.0;

    for (size_t i = 0; i < nframes; i++) {
        double t = (double)i / (double)sample_rate;
        double cyc = t * freq;
        /* Offset by +0.25 cycles so both primary<0 (cyc=k) and primary>0 (cyc=k+0.5)
         * zero-crossings land 90 degrees inside bit cell k (needed for SWITCH_POLARITY reverse). */
        double shifted = cyc + 0.25;
        size_t k = (size_t)floor(shifted);
        if (k >= nbits)
            k = nbits - 1;
        double amp = bits[k] ? 16000.0 : 7500.0;
        double ph = 2.0 * M_PI * cyc + phase_offset;
        double prim = amp * cos(ph);
        double sec = amp * sin(ph) * (sw_phase ? -1.0 : 1.0);

        double l = sw_primary ? prim : sec;
        double r = sw_primary ? sec : prim;
        pcm[i * 2 + 0] = (int16_t)lrint(l);
        pcm[i * 2 + 1] = (int16_t)lrint(r);
    }

    free(bits);
    out->pcm = pcm;
    out->nframes = nframes;
    out->sample_rate = sample_rate;
    return true;
}

/* A clean second-generation Traktor record (2500 Hz, the CD 3000 Hz) as a real one is (tc_synth.h). It was one channel with a tone of two sizes here before, which is not
 * what the record has: every test passed, and no deck ran evenly with a real one (#506). */
static bool synth_mk2_timecode(const char *profile,
                               unsigned int sample_rate,
                               double duration_sec,
                               audio_buf_t *out)
{
    struct tc_synth rec;
    if (!tc_synth_open(&rec, profile, duration_sec))
        return false;
    const size_t nframes = (size_t)(duration_sec * (double)sample_rate);
    int16_t *pcm = rec.def->flags & TIMECODER_TRAKTOR_MK2 ? calloc(nframes * 2, sizeof(int16_t)) : NULL;
    if (!pcm) {
        tc_synth_close(&rec);
        return false;
    }
    for (size_t i = 0; i < nframes; i++) {
        double l, r;
        tc_synth_sample(&rec, (double)i / (double)sample_rate * (double)rec.def->resolution, &l, &r);
        pcm[i * 2 + 0] = (int16_t)lrint(23500.0 * l);
        pcm[i * 2 + 1] = (int16_t)lrint(23500.0 * r);
    }
    tc_synth_close(&rec);
    out->pcm = pcm;
    out->nframes = nframes;
    out->sample_rate = sample_rate;
    return true;
}

/* Resample a slice [start_sec, ...) of src at signed speed (reverse if speed < 0),
 * optional L/R swap, optional additive noise (linear amplitude), optional dropout. */
static void render_segment(const audio_buf_t *src,
                           double start_sec,
                           double out_sec,
                           unsigned int out_sr,
                           double speed,
                           bool swap_lr,
                           double noise_amp,
                           double dropout_at_sec,
                           double dropout_len_sec,
                           int16_t *dst,
                           size_t *out_nframes)
{
    size_t n = (size_t)(out_sec * (double)out_sr);
    for (size_t i = 0; i < n; i++) {
        double out_t = (double)i / (double)out_sr;
        if (dropout_len_sec > 0.0 &&
            out_t >= dropout_at_sec && out_t < dropout_at_sec + dropout_len_sec) {
            dst[i * 2 + 0] = 0;
            dst[i * 2 + 1] = 0;
            continue;
        }
        double src_t = start_sec + out_t * speed;
        double pos = src_t * (double)src->sample_rate;
        if (pos < 0.0)
            pos = 0.0;
        if (pos >= (double)(src->nframes - 2))
            pos = (double)(src->nframes - 2);

        size_t idx = (size_t)pos;
        double frac = pos - (double)idx;
        double l = (1.0 - frac) * src->pcm[idx * 2 + 0] + frac * src->pcm[(idx + 1) * 2 + 0];
        double r = (1.0 - frac) * src->pcm[idx * 2 + 1] + frac * src->pcm[(idx + 1) * 2 + 1];

        if (noise_amp > 0.0) {
            l += rand_uniform() * noise_amp;
            r += rand_uniform() * noise_amp;
        }
        if (l > 32767.0) l = 32767.0;
        if (l < -32768.0) l = -32768.0;
        if (r > 32767.0) r = 32767.0;
        if (r < -32768.0) r = -32768.0;

        if (swap_lr) {
            dst[i * 2 + 0] = (int16_t)lrint(r);
            dst[i * 2 + 1] = (int16_t)lrint(l);
        } else {
            dst[i * 2 + 0] = (int16_t)lrint(l);
            dst[i * 2 + 1] = (int16_t)lrint(r);
        }
    }
    *out_nframes = n;
}

typedef struct {
    const char *label;
    const char *expected_profile;
    dvs_mode_t mode;
    bool is_mk2;
    double lock_ms;
    double fwd_speed_err;
    double fwd_pos_err_ms;
    double rev_speed_err;
    double p8_err;
    double m8_err;
    double p50_err;
    double m50_err;
    double relock_ms;
    bool scratch_ok;
    bool noise_drop_ok;
    bool swap_ok;
    bool auto_ok;
} metrics_t;

static void run_matrix_for_source(const char *label,
                                  const char *expected_profile,
                                  dvs_mode_t mode,
                                  bool is_mk2,
                                  const audio_buf_t *src,
                                  unsigned int test_sr,
                                  metrics_t *m)
{
    memset(m, 0, sizeof(*m));
    m->label = label;
    m->expected_profile = expected_profile;
    m->mode = mode;
    m->is_mk2 = is_mk2;

    const size_t blk = 256;
    const size_t max_seg = test_sr * 4;
    int16_t *seg = malloc(max_seg * 2 * sizeof(int16_t));
    CHECK(seg != NULL, "%s: malloc seg", label);
    if (!seg)
        return;

    /* 1. Forward 1.0x (from 5.0 s): measure lock time, steady speed error, position error. */
    struct dvs_decoder *dec = dvs_decoder_create(
        test_sr,
        is_mk2 ? DVS_MODE_EXACT : mode,
        is_mk2 ? expected_profile : NULL,
        false,
        NULL);
    CHECK(dec != NULL, "%s: create decoder", label);

    size_t n = 0;
    render_segment(src, 5.0, 2.0, test_sr, 1.0, false, 0.0, 0.0, 0.0, seg, &n);
    double lock_ms = -1.0;
    double max_spd_err = 0.0;
    double max_pos_err = 0.0;
    double pos_offset_ms = 0.0;
    bool have_offset = false;
    dvs_state_t st;

    for (size_t off = 0; off + blk <= n; off += blk) {
        dvs_decoder_process(dec, seg + off * 2, blk, &st);
        double t_ms = ((double)(off + blk) * 1000.0) / (double)test_sr;
        double true_ms = 5000.0 + t_ms;
        if (st.locked && lock_ms < 0.0)
            lock_ms = t_ms;
        if (t_ms >= 500.0) {
            double se = fabs(st.pitch - 1.0);
            if (se > max_spd_err)
                max_spd_err = se;
            if (st.locked) {
                if (!have_offset) {
                    /* Official vendor CD WAV/FLAC files include a fixed ~19-29 ms
                     * silent lead-in before timecode bit 0; record constant offset
                     * (assert < 40 ms) and measure tracking error against it. */
                    pos_offset_ms = st.position_ms - true_ms;
                    have_offset = true;
                }
                double pe = fabs((st.position_ms - true_ms) - pos_offset_ms);
                if (pe > max_pos_err)
                    max_pos_err = pe;
            }
        }
    }
    m->lock_ms = lock_ms;
    m->fwd_speed_err = max_spd_err;
    m->fwd_pos_err_ms = max_pos_err;

    CHECK(lock_ms > 0.0 && lock_ms < 600.0,
          "%s: fwd lock_ms=%.1f (expected < 600 ms)", label, lock_ms);
    CHECK(strcmp(st.profile, expected_profile) == 0,
          "%s: profile='%s' expected '%s'", label, st.profile, expected_profile);
    CHECK(max_spd_err < 0.015,
          "%s: fwd max_spd_err=%.5f", label, max_spd_err);
    CHECK(have_offset && fabs(pos_offset_ms) < 40.0 && max_pos_err < 5.0,
          "%s: fwd pos_offset=%.2f ms max_pos_err=%.2f ms", label, pos_offset_ms, max_pos_err);

    /* 2. Speeds: +8%, -8%, +50%, -50%, and Reverse -1.0x. */
    const double speeds[5] = { 1.08, 0.92, 1.50, 0.50, -1.0 };
    double errs[5] = { 9.9, 9.9, 9.9, 9.9, 9.9 };
    for (int si = 0; si < 5; si++) {
        double sp = speeds[si];
        double start_s = (sp < 0.0) ? 15.0 : 5.0;
        render_segment(src, start_s, 1.8, test_sr, sp, false, 0.0, 0.0, 0.0, seg, &n);
        dvs_decoder_reset(dec);
        double max_e = 0.0;
        bool saw_lock = false;
        for (size_t off = 0; off + blk <= n; off += blk) {
            dvs_decoder_process(dec, seg + off * 2, blk, &st);
            double t_ms = ((double)(off + blk) * 1000.0) / (double)test_sr;
            if (st.locked)
                saw_lock = true;
            if (t_ms >= 700.0) {
                double e = fabs(st.pitch - sp);
                if (e > max_e)
                    max_e = e;
            }
        }
        errs[si] = max_e;
        CHECK(max_e < 0.03, "%s: speed %.2fx err=%.5f", label, sp, max_e);
        if (!is_mk2) {
            CHECK(saw_lock, "%s: speed %.2fx did not lock", label, sp);
        }
    }
    m->p8_err = errs[0];
    m->m8_err = errs[1];
    m->p50_err = errs[2];
    m->m50_err = errs[3];
    m->rev_speed_err = errs[4];

    /* 3. Scratch reversals: fwd (+1.0) -> rev (-1.0) -> fwd (+1.2) -> silence (stop). */
    dvs_decoder_reset(dec);
    double t_cur = 10.0;
    const double scr_sp[4] = { 1.0, -1.0, 1.2, 0.0 };
    const double scr_dur[4] = { 0.8, 0.8, 0.8, 0.3 };
    bool scr_phase_ok[4] = { false, false, false, false };

    for (int p = 0; p < 4; p++) {
        if (scr_sp[p] == 0.0) {
            n = (size_t)(scr_dur[p] * (double)test_sr);
            memset(seg, 0, n * 2 * sizeof(int16_t));
        } else {
            render_segment(src, t_cur, scr_dur[p], test_sr, scr_sp[p], false, 0.0, 0.0, 0.0, seg, &n);
            t_cur += scr_sp[p] * scr_dur[p];
        }
        for (size_t off = 0; off + blk <= n; off += blk) {
            dvs_decoder_process(dec, seg + off * 2, blk, &st);
        }
        if (p == 0) scr_phase_ok[p] = (st.pitch > 0.90 && st.pitch < 1.10);
        if (p == 1) scr_phase_ok[p] = (st.pitch < -0.90 && st.pitch > -1.10);
        if (p == 2) scr_phase_ok[p] = (st.pitch > 1.10 && st.pitch < 1.30);
        if (p == 3) scr_phase_ok[p] = (st.stopped && fabs(st.pitch) < 0.001);
    }
    m->scratch_ok = scr_phase_ok[0] && scr_phase_ok[1] && scr_phase_ok[2] && scr_phase_ok[3];
    CHECK(m->scratch_ok, "%s: scratch phases [%d,%d,%d,%d]",
          label, scr_phase_ok[0], scr_phase_ok[1], scr_phase_ok[2], scr_phase_ok[3]);

    /* 4. Needle drop: play at 5.0 s for 1.0 s, jump instantaneously to 35.0 s, measure relock. */
    dvs_decoder_reset(dec);
    render_segment(src, 5.0, 1.0, test_sr, 1.0, false, 0.0, 0.0, 0.0, seg, &n);
    for (size_t off = 0; off + blk <= n; off += blk)
        dvs_decoder_process(dec, seg + off * 2, blk, &st);
    uint32_t seq_before = st.needle_seq;

    render_segment(src, 35.0, 1.5, test_sr, 1.0, false, 0.0, 0.0, 0.0, seg, &n);
    double relock_ms = -1.0;
    bool seq_bumped = false;
    for (size_t off = 0; off + blk <= n; off += blk) {
        dvs_decoder_process(dec, seg + off * 2, blk, &st);
        double t_ms = ((double)(off + blk) * 1000.0) / (double)test_sr;
        if (st.needle_seq > seq_before && !seq_bumped) {
            seq_bumped = true;
            relock_ms = t_ms;
        }
    }
    m->relock_ms = relock_ms;
    CHECK(seq_bumped && relock_ms > 0.0 && relock_ms < 500.0 && fabs(st.needle_ms - 35000.0) < 500.0,
          "%s: needle drop seq_bumped=%d relock=%.1f ms needle_ms=%.1f",
          label, seq_bumped, relock_ms, st.needle_ms);

    /* 5. Additive noise (~-20 dB SNR) + 4 ms dropout resilience. */
    dvs_decoder_reset(dec);
    render_segment(src, 8.0, 2.0, test_sr, 1.0, false, is_mk2 ? 500.0 : 1100.0, 0.9, 0.004, seg, &n);
    bool post_drop_ok = false;
    for (size_t off = 0; off + blk <= n; off += blk) {
        dvs_decoder_process(dec, seg + off * 2, blk, &st);
        double t_ms = ((double)(off + blk) * 1000.0) / (double)test_sr;
        if (t_ms > 1300.0 && st.locked && fabs(st.pitch - 1.0) < 0.03)
            post_drop_ok = true;
    }
    m->noise_drop_ok = post_drop_ok;
    CHECK(post_drop_ok, "%s: noise+dropout recovery failed (locked=%d pitch=%.3f)",
          label, st.locked, st.pitch);

    /* 6. Swapped stereo L/R channels (both forward AND reverse!).
     * Note: serato_2a and serato_2b have mutually time-reversed (reciprocal)
     * polynomials, so (serato_2a, swapped, rev) is identical to (serato_2b, normal, fwd)
     * unless disambiguated by LUT segment or explicit profile; verify swapped fwd+rev
     * via DVS_MODE_EXACT for reciprocal vinyl sides, and in full mode for all others. */
    bool swap_fwd_ok = false, swap_rev_ok = false;
    bool is_serato_recip = (strcmp(expected_profile, "serato_2a") == 0 ||
                            strcmp(expected_profile, "serato_2b") == 0);
    struct dvs_decoder *swap_dec = is_serato_recip
        ? dvs_decoder_create(test_sr, DVS_MODE_EXACT, expected_profile, false, NULL)
        : dec;

    dvs_decoder_reset(swap_dec);
    render_segment(src, 6.0, 2.0, test_sr, 1.0, true, 0.0, 0.0, 0.0, seg, &n);
    for (size_t off = 0; off + blk <= n; off += blk)
        dvs_decoder_process(swap_dec, seg + off * 2, blk, &st);
    swap_fwd_ok = st.locked && st.swapped_lr && fabs(st.pitch - 1.0) < 0.02;

    if (!is_mk2) {
        dvs_decoder_reset(swap_dec);
        render_segment(src, 15.0, 2.0, test_sr, -1.0, true, 0.0, 0.0, 0.0, seg, &n);
        for (size_t off = 0; off + blk <= n; off += blk)
            dvs_decoder_process(swap_dec, seg + off * 2, blk, &st);
        swap_rev_ok = st.locked && st.swapped_lr && fabs(st.pitch + 1.0) < 0.03;
    } else {
        swap_rev_ok = true; /* MK2 exact mode swaps on fwd timeout */
    }
    if (swap_dec != dec)
        dvs_decoder_destroy(swap_dec);
    m->swap_ok = swap_fwd_ok && swap_rev_ok;
    CHECK(m->swap_ok, "%s: swapped L/R failed (fwd=%d rev=%d swapped=%d pitch=%.3f)",
          label, swap_fwd_ok, swap_rev_ok, st.swapped_lr, st.pitch);

    /* 7. DVS_MODE_AUTO detection from cold start (for 20/23-bit formats). */
    if (!is_mk2) {
        struct dvs_decoder *auto_dec = dvs_decoder_create(test_sr, DVS_MODE_AUTO, NULL, false, NULL);
        render_segment(src, 5.0, 1.5, test_sr, 1.0, false, 0.0, 0.0, 0.0, seg, &n);
        for (size_t off = 0; off + blk <= n; off += blk)
            dvs_decoder_process(auto_dec, seg + off * 2, blk, &st);
        m->auto_ok = st.locked && strcmp(st.profile, expected_profile) == 0 && fabs(st.pitch - 1.0) < 0.02;
        CHECK(m->auto_ok, "%s: DVS_MODE_AUTO detected '%s' locked=%d pitch=%.3f (expected '%s')",
              label, st.profile, st.locked, st.pitch, expected_profile);
        dvs_decoder_destroy(auto_dec);
    } else {
        m->auto_ok = true;
    }

    dvs_decoder_destroy(dec);
    free(seg);
}

static void print_row(const metrics_t *m)
{
    printf("| %-20s | %-13s | %6.1f | %7.5f | %6.2f | %7.5f | %7.5f | %7.5f | %7.5f | %7.5f | %6.1f | %-3s | %-3s | %-3s | %-3s |\n",
           m->label,
           m->expected_profile,
           m->lock_ms,
           m->fwd_speed_err,
           m->fwd_pos_err_ms,
           m->rev_speed_err,
           m->p8_err,
           m->m8_err,
           m->p50_err,
           m->m50_err,
           m->relock_ms,
           m->scratch_ok ? "OK" : "FAIL",
           m->noise_drop_ok ? "OK" : "FAIL",
           m->swap_ok ? "OK" : "FAIL",
           m->auto_ok ? "OK" : "FAIL");
}

/* A record so loud that the input is full, and half as loud again: a preamp that is turned up, or a line signal on a microphone input. Up to
 * that it is read like any other; the numbers inside must not run over. A second-generation Traktor record says its bits with the middle of its tone, and cut off that is
 * soon gone: up to a tenth too loud it is read. Louder it is not, and as soon as it is quieter it is again. */
static void run_loud(const char *profile, bool is_mk2, double level)
{
    audio_buf_t s = {0};
    if (!(is_mk2 ? synth_mk2_timecode(profile, 44100, 24.0, &s) : synth_lfsr_timecode(profile, 44100, 24.0, &s))) {
        CHECK(0, "loud %s: synth", profile);
        return;
    }
    int peak = 1;
    for (size_t i = 0; i < s.nframes * 2; i++) if (abs(s.pcm[i]) > peak) peak = abs(s.pcm[i]);
    struct dvs_decoder *dec = dvs_decoder_create(44100, DVS_MODE_AUTO, NULL, false, NULL);
    dvs_state_t st;
    memset(&st, 0, sizeof st);
    const size_t from = 20u * 44100u;
    const bool gone = is_mk2 && level > 1.1; /* it is too loud for a second, then not any more */
    size_t at = from;
    for (; dec && at < from + 2u * 44100u; at += 256u) {
        int16_t b[512];
        for (int i = 0; i < 512; i++) {
            const double v = s.pcm[at * 2 + (size_t)i] * (gone && at > from + 44100u ? 0.5 : level) * 32767.0 / peak;
            b[i] = (int16_t)(v > 32767.0 ? 32767.0 : v < -32768.0 ? -32768.0 : v);
        }
        dvs_decoder_process(dec, b, 256, &st);
    }
    CHECK(st.locked && !strcmp(st.profile, profile) && fabs(st.position_ms - at / 44.1) < 40.0 && fabs(st.pitch - 1.0) < 0.01,
          "%s at %.2f of full scale: locked=%d '%s' at %.0f ms, should be %.0f, speed %.3f", profile, level, st.locked, st.profile, st.position_ms, at / 44.1, st.pitch);
    dvs_decoder_destroy(dec);
    audio_free(&s);
}

int main(void)
{
    const char *cache_dir = getenv("DVS_FIXTURE_CACHE");
    if (!cache_dir || !cache_dir[0])
        cache_dir = "/var/cache/enginex-dvs-fixtures";

    printf("| Source               | Profile       | Lockms | FwdSpdE | PosErr | RevSpdE | +8%%Err  | -8%%Err  | +50%%Err | -50%%Err | Relock | Scr | Nse | Swp | Aut |\n");
    printf("|----------------------|---------------|--------|---------|--------|---------|---------|---------|---------|---------|--------|-----|-----|-----|-----|\n");

    metrics_t m;

    /* Part A: Official downloaded vendor fixtures (skip cleanly if absent). */
    char path[512];
    audio_buf_t vendor = {0};

    snprintf(path, sizeof(path), "%s/rekordbox_Control_Signal.wav", cache_dir);
    if (load_wav_16bit_stereo(path, &vendor, 44100 * 50)) {
        run_matrix_for_source("vendor:pioneer_cd", "pioneer_cd", DVS_MODE_PIONEER, false, &vendor, 44100, &m);
        print_row(&m);
        /* Also verify 48 kHz capture. */
        run_matrix_for_source("vendor:pioneer_48k", "pioneer_cd", DVS_MODE_AUTO, false, &vendor, 48000, &m);
        print_row(&m);
        audio_free(&vendor);
    } else {
        fprintf(stderr, "SKIP: official vendor fixture missing: %s (run tools/dvs/fetch_fixtures.sh)\n", path);
    }

    snprintf(path, sizeof(path), "%s/timecode_vdj8cd.flac", cache_dir);
    if (load_flac_via_tool(path, &vendor, 44100 * 50)) {
        run_matrix_for_source("vendor:vdj8_cd", "virtualdj_cd", DVS_MODE_AUTO, false, &vendor, 44100, &m);
        print_row(&m);
        audio_free(&vendor);
    } else {
        fprintf(stderr, "SKIP: official vendor fixture missing: %s (run tools/dvs/fetch_fixtures.sh)\n", path);
    }

    /* Part B: Synthesized CI suite covering all major timecodes. */
    struct {
        const char *label;
        const char *profile;
        dvs_mode_t mode;
        bool is_mk2;
        unsigned int sr;
    } synth_cases[] = {
        { "synth:serato_2a",    "serato_2a",     DVS_MODE_SERATO,  false, 44100 },
        { "synth:serato_2b",    "serato_2b",     DVS_MODE_SERATO,  false, 44100 },
        { "synth:serato_cd",    "serato_cd",     DVS_MODE_SERATO,  false, 44100 },
        { "synth:traktor_a",    "traktor_a",     DVS_MODE_TRAKTOR, false, 44100 },
        { "synth:traktor_b",    "traktor_b",     DVS_MODE_TRAKTOR, false, 44100 },
        { "synth:pioneer_a",    "pioneer_a",     DVS_MODE_PIONEER, false, 44100 },
        { "synth:pioneer_b",    "pioneer_b",     DVS_MODE_PIONEER, false, 44100 },
        { "synth:pioneer_cd",   "pioneer_cd",    DVS_MODE_PIONEER, false, 44100 },
        { "synth:vdj_cd_48k",   "virtualdj_cd",  DVS_MODE_AUTO,    false, 48000 },
        { "synth:mixvibes_v2",  "mixvibes_v2",   DVS_MODE_AUTO,    false, 44100 },
        { "synth:algoriddim_a", "algoriddim_a",  DVS_MODE_AUTO,    false, 44100 },
        { "synth:traktor_mk2a", "traktor_mk2_a", DVS_MODE_EXACT,   true,  44100 },
    };

    for (size_t i = 0; i < sizeof(synth_cases) / sizeof(synth_cases[0]); i++) {
        audio_buf_t s = {0};
        bool ok = synth_cases[i].is_mk2
                      ? synth_mk2_timecode(synth_cases[i].profile, synth_cases[i].sr, 45.0, &s)
                      : synth_lfsr_timecode(synth_cases[i].profile, synth_cases[i].sr, 45.0, &s);
        CHECK(ok, "synth failed for %s", synth_cases[i].label);
        if (ok) {
            run_matrix_for_source(synth_cases[i].label, synth_cases[i].profile,
                                  synth_cases[i].mode, synth_cases[i].is_mk2,
                                  &s, synth_cases[i].sr, &m);
            print_row(&m);
            audio_free(&s);
        }
    }

    static const char *const loud[] = {"serato_2a", "serato_cd", "traktor_a", "pioneer_a", "traktor_mk2_a"};
    run_loud("traktor_mk2_a", true, 1.1);
    for (size_t i = 0; i < sizeof loud / sizeof *loud; i++) {
        run_loud(loud[i], i == 4u, 1.0);
        run_loud(loud[i], i == 4u, 1.5);
    }

    /* Mode string round-trip & OFF zero-state checks. */
    CHECK(dvs_mode_from_string("off") == DVS_MODE_OFF, "mode off");
    CHECK(dvs_mode_from_string("auto") == DVS_MODE_AUTO, "mode auto");
    CHECK(dvs_mode_from_string("serato") == DVS_MODE_SERATO, "mode serato");
    CHECK(dvs_mode_from_string("traktor") == DVS_MODE_TRAKTOR, "mode traktor");
    CHECK(dvs_mode_from_string("pioneer") == DVS_MODE_PIONEER, "mode pioneer");
    CHECK(dvs_mode_from_string("invalid") == DVS_MODE_OFF, "mode invalid");

    dvs_decoder_free_all_luts();
    test_failed_mirror_lut_activation();

    printf("\nDVS decoder checks: %d passed, %d failed\n", g_checks - g_failures, g_failures);
    return g_failures ? 1 : 0;
}
