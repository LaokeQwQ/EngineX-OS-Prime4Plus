/* #465: true pre-echo, reverse reverb, reverse delay and echo on one bipolar control.
 *
 * LAB CODE. Nothing here is linked into engine_ui_hook.c, the firmware or a UI pack.
 * See tools/pre-echo-lab/README.md for the design, the measurements and what an
 * Engine integration still has to provide.
 *
 * One knob, -1 .. +1:
 *   left  (< 0)  pre-echo or reverse reverb, built from FUTURE audio that a provider
 *                hands us (the deck has already decoded it); nothing is delayed
 *   centre       exactly the dry signal, bit for bit
 *   right (> 0)  conventional echo or reverse delay, built from PAST audio
 *
 * The dry path is never delayed: out[i] = in[i] + wet[i] in the same block. Pre-echo is
 * not faked by holding the master back; when the provider cannot serve the future, the
 * left side fades out and the deck plays dry.
 *
 * Real-time rules (CONTRIBUTING.md, #237): px_process() and everything it calls allocate
 * nothing, take no lock, do no I/O and wait for nothing. Each loop runs once per frame of
 * the block, a fixed small number of times, or over at most PX_MAX_FADE frames. All state
 * lives in struct px, which the caller places in static storage (about 8.4 MB at 96 kHz).
 * px_init() is NOT real-time (it clears that storage); call it off the audio thread.
 *
 * Future audio comes from struct px_provider. Frames are numbered in OUTPUT time: frame f
 * is what the dry path will play f frames after its origin, already through the deck's
 * pitch/keylock, before the channel fader and FX. A generation number names the mapping
 * from output time to track content. Seek, cue, loop in/out, track load, scratch and
 * reverse change it; the engine notices at the next block, fades what it had already
 * rendered from the old generation out over PX_FADE (10 ms) and fades the new one in.
 */
#ifndef PX_PRE_ECHO_H
#define PX_PRE_ECHO_H
#include <math.h>
#include <stdint.h>
#include <string.h>

#ifndef PX_MAX_RATE
#define PX_MAX_RATE 96000
#endif

enum {
    PX_BLOCK = 1024,      /* px_process splits longer blocks */
    PX_RING = 8192,       /* left render-ahead ring, a power of two >= PX_BLOCK + PX_MAX_FADE */
    PX_MAX_TAPS = 8,      /* pre-echo taps */
    PX_READ_CHUNK = 256,  /* frames per provider read in the reverse reverb job */
    PX_FDN = 8,           /* reverse reverb feedback delay network size */
    PX_MAX_FADE = PX_MAX_RATE / 100 + 1,
};

#define PX_MAX_DELAY_SEC 4.0  /* echo: 4 beats at 60 BPM */
#define PX_MAX_RDELAY_SEC 2.0 /* reverse delay chunk; it reads up to two chunks back */
#define PX_MAX_SWELL_SEC 2.0  /* reverse reverb decay (T60) */
#define PX_MIN_SWELL_SEC 0.05
#define PX_RR_WINDOW 1.25     /* IR kept to 1.25 x T60: the cut-off part is below -75 dB */
#define PX_DEADZONE 0.03f     /* |control| below this is the exact dry signal */
#define PX_SMOOTH_SEC 0.015   /* control smoothing time constant */

/* sizes in integer arithmetic (array bounds); keep them in step with the seconds above */
#define PX_LINE (4 * PX_MAX_RATE + PX_BLOCK + 16)          /* PX_MAX_DELAY_SEC */
#define PX_RR_MAX_L (5 * PX_MAX_RATE / 2 + 16)             /* PX_RR_WINDOW x PX_MAX_SWELL_SEC */
#define PX_RR_MAX_S (PX_RR_MAX_L / 2 + 16)
#define PX_FDN_MAX_LINE (8 * PX_MAX_RATE / 100 + 16)       /* 80 ms */

enum px_left { PX_LEFT_OFF = 0, PX_LEFT_PRE_ECHO = 1, PX_LEFT_REVERSE_REVERB = 2 };
enum px_right { PX_RIGHT_OFF = 0, PX_RIGHT_ECHO = 1, PX_RIGHT_REVERSE_DELAY = 2 };

/* Future audio. Both functions are called from the audio thread, once per block for
 * generation() and a bounded number of times per block for fetch(), so both must be
 * wait-free and must not allocate, lock, fault or do I/O: fetch() copies from memory the
 * deck has already decoded and rendered.
 *
 * fetch(ctx, gen, frame, n, l, r) copies up to n frames starting at output frame `frame`
 * and returns how many it copied: all n, or fewer (often 0) when `gen` is no longer
 * current or the frames are past what it has rendered. Frames past the end of the track
 * are real silence and are returned as zeros, not refused.
 *
 * horizon is how far past the frame being output fetch() serves in steady state. The
 * engine never asks further ahead than that, so pre-echo taps and reverse reverb
 * lengths that would need more are cut back, never left to starve. */
struct px_provider {
    uint32_t (*generation)(void *ctx);
    uint32_t (*fetch)(void *ctx, uint32_t gen, int64_t frame, uint32_t frames, float *l, float *r);
    void *ctx;
    uint32_t horizon;
};

struct px_params {
    float control;  /* -1 .. +1, smoothed per frame */
    float bpm;      /* tempo as heard (track BPM x pitch), 40 .. 300 */
    float beats;    /* division in beats, 1/16 .. 4 */
    float feedback; /* 0 .. 0.95: repeat level of echo, reverse delay and pre-echo taps */
    int left;       /* enum px_left */
    int right;      /* enum px_right */
};

struct px_fdn {
    float line[PX_FDN][PX_FDN_MAX_LINE];
    int len[PX_FDN], idx[PX_FDN], filled[PX_FDN];
    float gain[PX_FDN], lp[PX_FDN];
};

struct px {
    float fs, smooth;
    int fade;                 /* PX_FADE in frames: 10 ms */
    struct px_provider prov;
    struct px_params p;

    int64_t t;                /* frames output so far (internal clock) */
    int64_t off;              /* provider frame = t + off */
    uint32_t gen;
    int started;
    float x;                  /* smoothed control */

    /* left side: rendered PX_FADE ahead of the output into a ring, so a change of
     * generation can still fade out what was rendered from the old one */
    float ring_l[PX_RING], ring_r[PX_RING];
    int64_t rend;             /* internal frame rendered up to (exclusive) */
    float env;                /* render envelope 0 .. 1 */
    int lstyle;               /* latched left style */

    int pe_d, pe_k;           /* pre-echo tap spacing (frames) and taps in use */
    float pe_cur[PX_MAX_TAPS], pe_target[PX_MAX_TAPS];
    float tmp_l[PX_BLOCK], tmp_r[PX_BLOCK], acc_l[PX_BLOCK], acc_r[PX_BLOCK];

    float rr_t60, rr_norm;
    int rr_len, rr_seg;       /* L (IR window) and S (segment), frames */
    int64_t rr_base;          /* internal frame where segment 0 starts */
    int rr_job, rr_p, rr_have, rr_pos;
    int rr_ready[2];
    float rr_out_l[2][PX_RR_MAX_S], rr_out_r[2][PX_RR_MAX_S];
    float rr_in_l[PX_READ_CHUNK], rr_in_r[PX_READ_CHUNK];
    struct px_fdn fdn;

    /* right side, in output time */
    float echo_l[PX_LINE], echo_r[PX_LINE];
    int echo_w, echo_d, echo_next, echo_xf;
    float rev_l[PX_LINE], rev_r[PX_LINE];
    int rev_w;
    int rev_phase, rev_d, rev_next, rev_next_phase, rev_xf;
    int right_gain;
    float right_mix;          /* 0 echo .. 1 reverse delay */
    int right_last;

    /* counters for tests and the lab tools; not read by the DSP */
    uint32_t transitions, starvations, restarts;
};

static inline float px_clampf(float v, float lo, float hi)
{
    return v < lo ? lo : (v > hi ? hi : v);
}

/* NaN and infinities become silence; tiny values become exact zero so feedback paths
 * never run on denormals. */
static inline float px_safe(float v)
{
    if (!(v > -1.0e4f && v < 1.0e4f)) return 0.0f;
    return (v > -1.0e-20f && v < 1.0e-20f) ? 0.0f : v;
}

static inline float px_beat_frames(const struct px *px)
{
    float bpm = px_clampf(px->p.bpm, 40.0f, 300.0f);
    float beats = px_clampf(px->p.beats, 1.0f / 16.0f, 4.0f);
    return beats * 60.0f / bpm * px->fs;
}

/* Frames the engine may ask for past the current output frame: the provider's horizon
 * less the render lead (PX_FADE) and one block. */
static inline int64_t px_reach(const struct px *px)
{
    int64_t r = (int64_t)px->prov.horizon - px->fade - PX_BLOCK;
    return r > 0 ? r : 0;
}

/* ---- pre-echo ------------------------------------------------------------------ */

static inline int px_pe_spacing(const struct px *px)
{
    int d = (int)lrintf(px_beat_frames(px));
    return d < 1 ? 1 : d;
}

/* Tap k (k = 0 nearest) repeats the audio (k + 1) divisions ahead at feedback^k, so a
 * sound is announced by repeats that grow towards it. Taps under -40 dB and taps the
 * provider cannot reach are dropped (their gain glides to 0). */
static inline void px_pe_targets(struct px *px)
{
    float fb = px_clampf(px->p.feedback, 0.0f, 0.95f), g = 1.0f;
    int64_t reach = px_reach(px);
    int k = 0;
    for (; k < PX_MAX_TAPS; k++) {
        if ((int64_t)(k + 1) * px->pe_d > reach || (k > 0 && g < 0.01f)) break;
        px->pe_target[k] = g;
        g *= fb;
    }
    px->pe_k = k;
    for (; k < PX_MAX_TAPS; k++) px->pe_target[k] = 0.0f;
}

/* ---- reverse reverb: an FDN run backwards over the future, segment by segment ----- */

static inline void px_fdn_setup(struct px *px, float t60)
{
    static const float ms[PX_FDN] = {31.3f, 37.9f, 41.9f, 47.3f, 53.1f, 59.3f, 67.1f, 73.7f};
    float scale = px_clampf(t60 / 0.8f, 0.25f, 1.0f);
    for (int i = 0; i < PX_FDN; i++) {
        int len = (int)(ms[i] * scale * px->fs / 1000.0f);
        if (len < 8) len = 8;
        if (len > PX_FDN_MAX_LINE) len = PX_FDN_MAX_LINE;
        px->fdn.len[i] = len;
        px->fdn.gain[i] = powf(10.0f, -3.0f * (float)len / (t60 * px->fs));
    }
}

/* O(1) reset: a line counts as empty until it has been written all the way round, so
 * nothing the size of the network is cleared on the audio thread. */
static inline void px_fdn_reset(struct px_fdn *f)
{
    for (int i = 0; i < PX_FDN; i++) {
        f->idx[i] = 0;
        f->filled[i] = 0;
        f->lp[i] = 0.0f;
    }
}

static inline void px_fdn_tick(struct px_fdn *f, float in_l, float in_r, float *out_l, float *out_r)
{
    float y[PX_FDN];
    for (int i = 0; i < PX_FDN; i++) {
        float v = f->filled[i] ? f->line[i][f->idx[i]] : 0.0f;
        f->lp[i] += 0.65f * (v - f->lp[i]); /* gentle high-frequency damping */
        y[i] = f->lp[i];
    }
    float ol = y[0] + y[1] - y[2] + y[3] - y[4] + y[5] + y[6] - y[7];
    float orr = y[0] - y[1] + y[2] + y[3] + y[4] - y[5] + y[6] - y[7];
    /* 8-point fast Walsh-Hadamard transform: a lossless mixing matrix */
    for (int h = 1; h < PX_FDN; h <<= 1)
        for (int i = 0; i < PX_FDN; i += h << 1)
            for (int j = i; j < i + h; j++) {
                float a = y[j], b = y[j + h];
                y[j] = a + b;
                y[j + h] = a - b;
            }
    for (int i = 0; i < PX_FDN; i++) {
        float in = i < PX_FDN / 2 ? in_l : in_r;
        f->line[i][f->idx[i]] = px_safe(in + y[i] * 0.35355339f * f->gain[i]);
        if (++f->idx[i] >= f->len[i]) {
            f->idx[i] = 0;
            f->filled[i] = 1;
        }
    }
    *out_l = ol;
    *out_r = orr;
}

static inline float px_rr_t60(const struct px *px)
{
    float t60 = px_clampf(px_beat_frames(px) / px->fs, (float)PX_MIN_SWELL_SEC, (float)PX_MAX_SWELL_SEC);
    /* a job looks about 2 x PX_RR_WINDOW x T60 past the output; stay inside the horizon */
    float most = (float)px_reach(px) / (px->fs * 2.0f * (float)PX_RR_WINDOW + 1.0f);
    return t60 < most ? t60 : most;
}

static inline void px_rr_restart(struct px *px, int64_t from)
{
    int warm = (px->rr_seg + px->rr_len) / 12 + PX_BLOCK;
    px->rr_base = from + warm;
    px->rr_job = 0;
    px->rr_p = 0;
    px->rr_have = 0;
    px->rr_ready[0] = px->rr_ready[1] = -1;
    px_fdn_reset(&px->fdn);
    px->restarts++;
}

static inline void px_rr_latch(struct px *px)
{
    float t60 = px_rr_t60(px);
    px->rr_t60 = t60;
    if (t60 < (float)PX_MIN_SWELL_SEC * 0.5f) { /* horizon too short: no reverse reverb */
        px->rr_len = px->rr_seg = 0;
        return;
    }
    px->rr_len = (int)(PX_RR_WINDOW * t60 * px->fs);
    if (px->rr_len > PX_RR_MAX_L - 16) px->rr_len = PX_RR_MAX_L - 16;
    px->rr_seg = px->rr_len / 2;
    if (px->rr_seg < 64) px->rr_seg = 64;
    px_fdn_setup(px, t60);
    /* the network keeps its energy, so its impulse response holds about 5.4 (4.6 to 7.5
     * across 0.125 .. 2 s and 44.1 .. 96 kHz) whatever T60 and rate; 0.3 puts the swell of
     * steady noise at about -3 dB under the dry level (test_reverse_reverb_level) */
    px->rr_norm = 0.30f;
    px_rr_restart(px, px->rend);
}

/* Advance the job by at most `budget` frames of backward FDN work. Job J fills slot J & 1
 * with segment J: output frames [base + J*S, base + (J+1)*S), computed from input frames
 * up to L past the segment, read from the provider newest first. */
static inline void px_rr_work(struct px *px, int budget)
{
    const int S = px->rr_seg, L = px->rr_len;
    if (S <= 0) return;
    while (budget > 0) {
        const int J = px->rr_job, slot = J & 1;
        /* slot J & 1 still holds segment J - 2 until it has been rendered */
        if (J >= 2 && px->rend < px->rr_base + (int64_t)(J - 1) * S) return;
        const int64_t lowest = px->rr_base + (int64_t)J * S;
        const int64_t top = lowest + S + L - 1;
        while (budget > 0 && px->rr_p < S + L) {
            if (px->rr_have == 0) {
                int64_t hi = top - px->rr_p, lo = hi - (PX_READ_CHUNK - 1);
                if (lo < lowest) lo = lowest;
                uint32_t n = (uint32_t)(hi - lo + 1);
                uint32_t got = px->prov.fetch(px->prov.ctx, px->gen, lo + px->off, n, px->rr_in_l, px->rr_in_r);
                if (got < n) return; /* not there yet: try again next block */
                px->rr_have = (int)n;
                px->rr_pos = (int)n - 1;
            }
            float yl, yr;
            px_fdn_tick(&px->fdn, px_safe(px->rr_in_l[px->rr_pos]), px_safe(px->rr_in_r[px->rr_pos]), &yl, &yr);
            px->rr_pos--;
            px->rr_have--;
            if (px->rr_p >= L) {
                int i = (int)(top - px->rr_p - lowest);
                px->rr_out_l[slot][i] = yl * px->rr_norm;
                px->rr_out_r[slot][i] = yr * px->rr_norm;
            }
            px->rr_p++;
            budget--;
        }
        if (px->rr_p < S + L) return;
        px->rr_ready[slot] = J;
        px->rr_job = J + 1;
        px->rr_p = 0;
        px->rr_have = 0;
        px_fdn_reset(&px->fdn);
    }
}

/* ---- left render-ahead ring ------------------------------------------------------ */

/* Fade out what is rendered but not yet played, ending at px->rend. Used on a change of
 * generation, style or spacing and when the future runs out: nothing is cut mid-wave. */
static inline void px_fade_rendered(struct px *px)
{
    int64_t a = px->rend - px->fade;
    if (a < px->t) a = px->t;
    float span = (float)(px->rend - a + 1);
    for (int64_t f = a; f < px->rend; f++) {
        float w = (float)(px->rend - f) / span;
        px->ring_l[f & (PX_RING - 1)] *= w;
        px->ring_r[f & (PX_RING - 1)] *= w;
    }
    px->env = 0.0f;
}

static inline void px_put(struct px *px, int64_t f, float l, float r)
{
    float step = 1.0f / (float)px->fade;
    px->env = px->env + step < 1.0f ? px->env + step : 1.0f;
    px->ring_l[f & (PX_RING - 1)] = px_safe(l) * px->env;
    px->ring_r[f & (PX_RING - 1)] = px_safe(r) * px->env;
}

static inline void px_put_silence(struct px *px, int64_t from, int64_t to)
{
    for (int64_t f = from; f < to; f++) {
        px->ring_l[f & (PX_RING - 1)] = 0.0f;
        px->ring_r[f & (PX_RING - 1)] = 0.0f;
    }
}

static inline void px_starve(struct px *px, int64_t at)
{
    px->rend = at;
    px_fade_rendered(px);
    px->starvations++;
}

static inline void px_render_pre_echo(struct px *px, int64_t a, uint32_t m)
{
    uint32_t got_min = m;
    for (uint32_t i = 0; i < m; i++) px->acc_l[i] = px->acc_r[i] = 0.0f;
    for (int k = 0; k < PX_MAX_TAPS; k++) {
        float g0 = px->pe_cur[k], g1 = px->pe_target[k];
        if (g0 == 0.0f && g1 == 0.0f) continue;
        int64_t src = a + px->off + (int64_t)(k + 1) * px->pe_d;
        uint32_t got = px->prov.fetch(px->prov.ctx, px->gen, src, m, px->tmp_l, px->tmp_r);
        if (got < got_min) got_min = got;
        float step = (g1 - g0) / (float)m;
        for (uint32_t i = 0; i < got; i++) {
            float g = g0 + step * (float)i;
            px->acc_l[i] += g * px->tmp_l[i];
            px->acc_r[i] += g * px->tmp_r[i];
        }
        px->pe_cur[k] = g1;
    }
    for (uint32_t i = 0; i < got_min; i++) px_put(px, a + (int64_t)i, px->acc_l[i], px->acc_r[i]);
    if (got_min < m) {
        if (px->env > 0.0f || got_min > 0) px_starve(px, a + got_min);
        px_put_silence(px, a + got_min, a + m);
    }
    px->rend = a + m;
}

static inline void px_render_reverse_reverb(struct px *px, int64_t a, uint32_t m)
{
    const int S = px->rr_seg;
    for (uint32_t i = 0; i < m; i++) {
        int64_t f = a + (int64_t)i;
        if (S <= 0 || f < px->rr_base) {
            px->ring_l[f & (PX_RING - 1)] = px->ring_r[f & (PX_RING - 1)] = 0.0f;
            continue;
        }
        int64_t j = (f - px->rr_base) / S;
        int slot = (int)(j & 1);
        if (px->rr_ready[slot] != (int)j) { /* the job fell behind the future */
            px_starve(px, f);
            px_rr_restart(px, f);
            px->ring_l[f & (PX_RING - 1)] = px->ring_r[f & (PX_RING - 1)] = 0.0f;
            continue;
        }
        int idx = (int)(f - px->rr_base - j * S);
        px_put(px, f, px->rr_out_l[slot][idx], px->rr_out_r[slot][idx]);
    }
    px->rend = a + m;
}

static inline void px_render(struct px *px, int64_t to)
{
    while (px->rend < to) {
        int64_t a = px->rend;
        uint32_t m = (uint32_t)(to - a < PX_BLOCK ? to - a : PX_BLOCK);
        if (px->lstyle == PX_LEFT_PRE_ECHO && px->pe_k > 0)
            px_render_pre_echo(px, a, m);
        else if (px->lstyle == PX_LEFT_REVERSE_REVERB)
            px_render_reverse_reverb(px, a, m);
        else {
            px_put_silence(px, a, a + m);
            px->rend = a + m;
        }
    }
}

static inline void px_left_latch(struct px *px, int style)
{
    px->lstyle = style;
    px->pe_d = px_pe_spacing(px);
    px_pe_targets(px);
    for (int k = 0; k < PX_MAX_TAPS; k++) px->pe_cur[k] = px->pe_target[k];
    if (style == PX_LEFT_REVERSE_REVERB) px_rr_latch(px);
}

/* ---- right side: echo and reverse delay, both always running ------------------- */

static inline float px_line_at(const float *line, int w, int d)
{
    int i = w - d;
    if (i < 0) i += PX_LINE;
    return line[i];
}

static inline int px_echo_spacing(const struct px *px)
{
    int d = (int)lrintf(px_beat_frames(px));
    int most = (int)(PX_MAX_DELAY_SEC * px->fs);
    return d < 1 ? 1 : (d > most ? most : d);
}

static inline int px_rev_spacing(const struct px *px)
{
    int d = (int)lrintf(px_beat_frames(px));
    int most = (int)(PX_MAX_RDELAY_SEC * px->fs);
    return d < 64 ? 64 : (d > most ? most : d);
}

/* One clock for both heads. Their complementary windows cannot drift
 * together when the tempo or division changes, even at an odd period. */
static inline void px_rev_pair(const struct px *px, int *phase, int period, float *l, float *r)
{
    int i = *phase, j = i + period / 2;
    if (j >= period) j -= period;
    float w = sinf(3.14159265f * ((float)i + 0.5f) / (float)period);
    w *= w;
    int a = 2 * i + 1, b = 2 * j + 1;
    *l = w * px_line_at(px->rev_l, px->rev_w, a) + (1 - w) * px_line_at(px->rev_l, px->rev_w, b);
    *r = w * px_line_at(px->rev_r, px->rev_w, a) + (1 - w) * px_line_at(px->rev_r, px->rev_w, b);
    *phase = i + 1 == period ? 0 : i + 1;
}

static inline void px_right_frame(struct px *px, float in_l, float in_r, float *wet_l, float *wet_r)
{
    const float fb = px_clampf(px->p.feedback, 0.0f, 0.95f);

    /* echo: one read head, or two crossfading over PX_FADE while the spacing moves */
    float el = px_line_at(px->echo_l, px->echo_w, px->echo_d);
    float er = px_line_at(px->echo_r, px->echo_w, px->echo_d);
    if (px->echo_xf > 0) {
        float w = 1.0f - (float)px->echo_xf / (float)px->fade;
        float nl = px_line_at(px->echo_l, px->echo_w, px->echo_next);
        float nr = px_line_at(px->echo_r, px->echo_w, px->echo_next);
        el += w * (nl - el);
        er += w * (nr - er);
        if (--px->echo_xf == 0) px->echo_d = px->echo_next;
    }
    px->echo_l[px->echo_w] = px_safe(in_l + fb * el);
    px->echo_r[px->echo_w] = px_safe(in_r + fb * er);
    if (++px->echo_w >= PX_LINE) px->echo_w = 0;

    /* reverse delay: two heads half a chunk apart, each playing the chunk before its own
     * backwards under a sin^2 window; the windows add up to 1 and are 0 at every splice */
    float rl, rr;
    px_rev_pair(px, &px->rev_phase, px->rev_d, &rl, &rr);
    if (px->rev_xf) {
        float nl, nr;
        px_rev_pair(px, &px->rev_next_phase, px->rev_next, &nl, &nr);
        float w = 1.0f - (float)px->rev_xf / px->fade;
        rl += w * (nl - rl);
        rr += w * (nr - rr);
        if (!--px->rev_xf) {
            px->rev_phase = px->rev_next_phase;
            px->rev_d = px->rev_next;
        }
    }
    px->rev_l[px->rev_w] = px_safe(in_l + fb * rl);
    px->rev_r[px->rev_w] = px_safe(in_r + fb * rr);
    if (++px->rev_w >= PX_LINE) px->rev_w = 0;

    float target = px->p.right == PX_RIGHT_REVERSE_DELAY ? 1.0f : 0.0f;
    if (px->p.right != PX_RIGHT_OFF) px->right_last = px->p.right;
    else target = px->right_last == PX_RIGHT_REVERSE_DELAY ? 1.0f : 0.0f;
    float step = 1.0f / (float)px->fade;
    if (px->right_mix < target) px->right_mix = px->right_mix + step < target ? px->right_mix + step : target;
    else if (px->right_mix > target) px->right_mix = px->right_mix - step > target ? px->right_mix - step : target;

    *wet_l = el + px->right_mix * (rl - el);
    *wet_r = er + px->right_mix * (rr - er);
}

/* ---- public API ---------------------------------------------------------------- */

/* Not real-time: clears the whole instance (megabytes). */
static inline int px_rate_supported(float fs)
{
    return fs <= PX_MAX_RATE && (fs == 44100 || fs == 48000 || fs == 96000);
}

static inline int px_init(struct px *px, float fs, const struct px_provider *prov)
{
    memset(px, 0, sizeof *px);
    if (!px_rate_supported(fs)) return -1;
    px->fs = fs;
    px->fade = (int)lrintf(fs / 100.0f);
    if (px->fade < 16) px->fade = 16;
    if (px->fade > PX_MAX_FADE) px->fade = PX_MAX_FADE;
    px->smooth = 1.0f - expf(-1.0f / (float)(PX_SMOOTH_SEC * fs));
    if (prov) px->prov = *prov;
    px->p.bpm = 120.0f;
    px->p.beats = 1.0f;
    px->p.feedback = 0.5f;
    px->p.left = PX_LEFT_PRE_ECHO;
    px->p.right = PX_RIGHT_ECHO;
    px->right_last = PX_RIGHT_ECHO;
    px->echo_d = px->echo_next = px_echo_spacing(px);
    px->rev_d = px_rev_spacing(px);
    return 0;
}

/* Real-time. Copies a few words; call it on the audio thread between blocks (an
 * integration hands parameters over with one atomic word, as sc_pfx_instance_prepare). */
static inline void px_set_params(struct px *px, const struct px_params *p)
{
    /* Keep the last good value independently for each malformed control. */
    if (isfinite(p->control)) px->p.control = px_clampf(p->control, -1, 1);
    if (isfinite(p->beats)) px->p.beats = px_clampf(p->beats, 0.0625f, 4);
    if (isfinite(p->feedback)) px->p.feedback = px_clampf(p->feedback, 0, 0.95f);
    if (isfinite(p->bpm)) px->p.bpm = px_clampf(p->bpm, 40, 300);
    px->p.left = p->left;
    px->p.right = p->right;
}

static inline void px_block(struct px *px, int64_t pos, const float *in_l, const float *in_r,
                            float *out_l, float *out_r, uint32_t n)
{
    int have_future = px->prov.fetch != 0 && px->prov.horizon > 0;
    uint32_t gen = px->prov.generation ? px->prov.generation(px->prov.ctx) : 0;
    int want = have_future ? px->p.left : PX_LEFT_OFF;
    if (want != PX_LEFT_PRE_ECHO && want != PX_LEFT_REVERSE_REVERB) want = PX_LEFT_OFF;

    if (!px->started) {
        px->started = 1;
        px->off = pos - px->t;
        px->gen = gen;
        px->rend = px->t;
        px->env = 0.0f;
        px_left_latch(px, want);
    } else {
        int jump = 0;
        if (pos != px->t + px->off) {
            px->off = pos - px->t;
            jump = 1;
        }
        if (gen != px->gen) {
            px->gen = gen;
            jump = 1;
        }
        int relatch = jump || want != px->lstyle;
        if (!relatch && want == PX_LEFT_PRE_ECHO) {
            int d = px_pe_spacing(px), tol = px->pe_d / 200 > 2 ? px->pe_d / 200 : 2;
            relatch = d - px->pe_d > tol || px->pe_d - d > tol; /* a tempo nudge is not a jump */
        }
        if (!relatch && want == PX_LEFT_REVERSE_REVERB)
            relatch = fabsf(px_rr_t60(px) - px->rr_t60) > 0.05f * px->rr_t60;
        if (relatch) {
            px_fade_rendered(px);
            px_left_latch(px, want);
            px->transitions++;
        } else if (want == PX_LEFT_PRE_ECHO) {
            px_pe_targets(px); /* feedback moves: tap gains glide over the next render */
        }
    }

    int rev = px_rev_spacing(px);
    if (!px->t) px->rev_d = rev;
    if (rev != px->rev_d && !px->rev_xf) {
        px->rev_next = rev;
        px->rev_next_phase = 0;
        px->rev_xf = px->fade;
    }
    int d = px_echo_spacing(px);
    if (d != px->echo_d && px->echo_xf == 0) {
        px->echo_next = d;
        px->echo_xf = px->fade;
    }

    if (px->lstyle == PX_LEFT_REVERSE_REVERB) {
        int rate = px->rend < px->rr_base ? 12 : 4; /* warm up fast, then 3 units/frame + slack */
        px_rr_work(px, rate * (int)n);
    }
    px_render(px, px->t + (int64_t)n + px->fade);

    const float dz = PX_DEADZONE, c = px->smooth;
    for (uint32_t i = 0; i < n; i++) {
        float target = px_clampf(px->p.control, -1.0f, 1.0f);
        float nx = px->x + c * (target - px->x);
        px->x = (nx == px->x || fabsf(target - nx) < 1.0e-6f) ? target : nx; /* lands exactly */
        float al = px->x < -dz ? (-px->x - dz) / (1.0f - dz) : 0.0f;
        float ar = px->x > dz ? (px->x - dz) / (1.0f - dz) : 0.0f;
        /* The rendered left ring already holds the final fade on OFF. */
        if (px->p.right == PX_RIGHT_OFF) {
            if (px->right_gain) --px->right_gain;
        } else if (px->right_gain < px->fade) ++px->right_gain;
        ar *= (float)px->right_gain / px->fade;

        float dl = in_l[i], dr = in_r[i], wl, wr;
        px_right_frame(px, dl, dr, &wl, &wr);
        if (al == 0.0f && ar == 0.0f) {
            out_l[i] = dl;
            out_r[i] = dr;
        } else {
            int64_t f = px->t & (PX_RING - 1);
            out_l[i] = dl + al * px->ring_l[f] + ar * wl;
            out_r[i] = dr + al * px->ring_r[f] + ar * wr;
        }
        px->t++;
    }
}

/* Real-time. pos is the provider (output-time) frame of in[0]; it advances by `frames`
 * each call unless the host jumps. in and out may be the same buffers. */
static inline void px_process(struct px *px, int64_t pos, const float *in_l, const float *in_r,
                              float *out_l, float *out_r, uint32_t frames)
{
    if (!px->fs) {
        for (uint32_t i = 0; i < frames; ++i) {
            out_l[i] = in_l[i];
            out_r[i] = in_r[i];
        }
        return;
    }
    uint32_t done = 0;
    while (done < frames) {
        uint32_t n = frames - done < PX_BLOCK ? frames - done : PX_BLOCK;
        /* The worker can reuse a segment only after the renderer consumes
         * it. Subdivide to leave at least 3/4 of a segment for 3S work at
         * 4 ticks/frame, even at minimum decay and short horizons. */
        if (px->p.left == PX_LEFT_REVERSE_REVERB && n > 128) n = 128;
        px_block(px, pos + done, in_l + done, in_r + done, out_l + done, out_r + done, n);
        done += n;
    }
}

#endif
