/* The samples of a song that is played with Key Lock off (#464).
 *
 * Without key lock a deck reads its song one output frame at a time, at a place between two frames of it. Engine draws a curve through the
 * four frames around the place (Catmull-Rom; ls_between in live_stems.h). That costs treble (-1.7 dB at 15 kHz, -4.4 dB at 20 kHz on the
 * average, -3.5 and -13 dB half way between two frames), leaves strong mirror images above it, and lets what does not fit folds back when a
 * song runs faster than the output.
 *
 * This header makes the same frame from 32 or 64 frames of the song (more above normal speed): a sinc under a Kaiser window, from tables.
 *  - Any place, any speed, forwards and backwards, standing still, a speed that changes with every frame. No delay: the song is there, so
 *    the frames behind the place are read as well as those before it.
 *  - The corner of the filter is the lower one of the song's and the output's upper limits. It comes down with the speed, in 32 steps for the
 *    first octave, and the filter grows with it up to twice its length, so that nothing folds back.
 *  - On a frame of the song, at normal speed or slower, the frame comes back bit for bit: the filter is zero on all others there.
 *
 * sr_frame and sr_play are for the audio thread: no allocation, no lock, no wait, no I/O, no library call. The work per frame has a limit that
 * does not depend on the speed (2 * taps products per channel) and the song is fetched SR_KEEP frames at a time at most. The tables are made by
 * sr_tables_make on any other thread, once; they are only read afterwards. Nothing here needs libm.
 *
 * One struct sr_reader per place that is read (a deck's song, a deck's Stems), used by one thread at a time. A few KB: never on the stack. */
#ifndef ENGINEX_SONG_READER_H
#define ENGINEX_SONG_READER_H

#include <stddef.h>
#include <stdint.h>

/* The decks' 32-bit programs are built without NEON, and every one of these units has it: these functions ask for it by themselves. */
#if defined(__aarch64__) || (defined(__arm__) && defined(__ARM_ARCH) && __ARM_ARCH >= 7 && defined(__ARM_PCS_VFP))
#include <arm_neon.h>
#define SR_HAVE_NEON 1
#else
#define SR_HAVE_NEON 0
#endif
#if SR_HAVE_NEON && defined(__arm__)
#define SR_NEON __attribute__((target("fpu=neon")))
#else
#define SR_NEON
#endif

enum {
    SR_CHANNELS = 8,                /* a song has two, its Stems have eight */
    SR_PHASES = 32,                 /* places between two frames that the tables hold; a cubic through four of them gives the rest (-113 dB at worst) */
    SR_ROWS = SR_PHASES + 3,
    SR_OCTAVE = 32,                 /* corners from normal to double speed, */
    SR_SETS = SR_OCTAVE + 16 + 1,   /* and from there to eight times */
    SR_TAPS_MAX = 128,
    SR_KEEP = 384,                  /* frames of the song that are kept; a multiple of 4 */
    SR_EARLY = 48,                  /* the next ones are fetched when this many are left: if the song cannot be read in that moment, there is time to try again */
    SR_BEHIND = 64,                 /* of them this many behind the deck, more than SR_EARLY: a hand that trembles must not fetch at every turn */
    SR_CALM = 32,                   /* frames at a lower speed before the corner goes up again */
    SR_FADE = 64,                   /* frames from Engine's curve to this and back */
    SR_AGAIN = 32,                  /* frames until a place that was not there is asked for again, */
    SR_SOON = 3,                    /* and while what is kept still lasts */
    SR_JUMP = 32,                   /* more than this from one frame to the next is a jump, not a speed */
    SR_FASTEST = 8,                 /* above this speed Engine's curve does: there is nothing left to hear, and the song would be fetched for nothing */
};

struct sr_tables {
    unsigned taps;                  /* 32 or 64 */
    unsigned neon;
    struct {
        float speed;                /* the highest one this set is for */
        uint32_t taps, at;
    } set[SR_SETS];
    _Alignas(16) float coef[];      /* set, phase -1 .. SR_PHASES + 1, tap */
};

/* Frames [at, at + frames) of the song, one pointer per channel. Before and behind the song: silence. 0: not there now, nothing is used. */
typedef int (*sr_fetch_fn)(void *from, int64_t at, uint32_t frames, uint32_t channels, float *const to[]);
/* Engine's own frame. */
typedef uint32_t (*sr_engine_fn)(double at, void *self, uint32_t channels, float *out);

struct sr_reader {
    _Alignas(16) float keep[SR_CHANNELS][SR_KEEP];
    int64_t from;                   /* the place of keep[c][0]; */
    int64_t first, last;            /* the frames from first up to last are there */
    uint32_t channels, set, calm, wait;
    int moves;                      /* the last frame was read: was and step are known */
    int back;                       /* which way */
    double was;
    float step;
    float wet;                      /* sr_play: 0 Engine's curve, 1 this */
    int64_t loop, loop_end;         /* sr_seam */
    int looped;
    const struct sr_tables *tables, *old; /* what it sounds like, and what it sounded like until a moment ago: a change is faded, */
    uint32_t cross;                 /* for so many more frames */
};

/* ---- the tables: any thread but the audio's ---- */

/* sin(pi x) */
static inline double sr_sin_pi(double x)
{
    int64_t n = (int64_t)(x < 0 ? x - 0.5 : x + 0.5);
    double r = (x - (double)n) * 3.14159265358979323846, q = r * r, term = r, sum = r;
    for (unsigned k = 1; k < 12; k++) {
        term *= -q / ((2.0 * k) * (2.0 * k + 1.0));
        sum += term;
    }
    return n & 1 ? -sum : sum;
}
/* The Kaiser window at r (-1 .. 1), without its 1 / I0(beta). The series needs no root and goes on smoothly past the ends. */
static inline double sr_window(double r, double beta)
{
    double q = beta * beta * 0.25 * (1.0 - r * r), term = 1.0, sum = 1.0;
    for (unsigned k = 1; k < 48; k++) {
        term *= q / ((double)k * k);
        sum += term;
    }
    return sum;
}
static inline double sr_sinc(double x)
{
    return x > -1e-9 && x < 1e-9 ? 1.0 : sr_sin_pi(x) / (3.14159265358979323846 * x);
}
static inline uint32_t sr_set_taps(unsigned taps, double speed)
{
    double want = taps * (speed < 1.0 ? 1.0 : speed > 2.0 ? 2.0 : speed);
    uint32_t n = ((uint32_t)want + 7u) & ~7u;
    return n > 2u * taps ? 2u * taps : n;
}
static inline double sr_set_speed(unsigned k) /* 2^(k / 32), from double speed on 2^(k / 8) */
{
    double v = 1.0;
    for (unsigned i = 0; i < k; i++) v *= i < SR_OCTAVE ? 1.0218971486541166 : 1.0905077326652577;
    return v;
}
static inline size_t sr_tables_bytes(unsigned taps)
{
    size_t n = 0;
    if (taps != 32 && taps != 64) return 0;
    for (unsigned k = 0; k < SR_SETS; k++) n += (size_t)SR_ROWS * sr_set_taps(taps, sr_set_speed(k));
    return offsetof(struct sr_tables, coef) + n * sizeof(float);
}
/* t: sr_tables_bytes(taps) bytes on a 16-byte boundary. About 0.1 s on a deck. */
static inline void sr_tables_make(struct sr_tables *t, unsigned taps)
{
    /* Mirror images: -90 dB with 64 taps, -65 dB with 32; what is audible of the song stays flat (song_reader's numbers in tools/src-lab). */
    const double beta = taps == 64 ? 9.0 : 6.5;
    uint32_t at = 0;
    t->taps = taps;
    t->neon = SR_HAVE_NEON;
    for (unsigned k = 0; k < SR_SETS; k++) {
        const double speed = sr_set_speed(k), corner = 1.0 / speed;
        const uint32_t n = sr_set_taps(taps, speed);
        const int half = (int)n / 2;
        t->set[k].speed = (float)speed;
        t->set[k].taps = n;
        t->set[k].at = at;
        for (int row = -1; row <= SR_PHASES + 1; row++, at += n) {
            double v[SR_TAPS_MAX], sum = 0.0;
            for (int i = 0; i < (int)n; i++) {
                const double x = i - half + 1 - (double)row / SR_PHASES;
                v[i] = sr_sinc(x * corner) * sr_window(x / half, beta);
                sum += v[i];
            }
            for (int i = 0; i < (int)n; i++) t->coef[at + (uint32_t)i] = (float)(v[i] / sum);
            if (k == 0 && (row == 0 || row == SR_PHASES)) /* on a frame: that frame, and not a trace of the others */
                for (int i = 0; i < (int)n; i++) t->coef[at + (uint32_t)i] = i == half - 1 + (row != 0) ? 1.0f : 0.0f;
        }
    }
}

/* ---- the audio thread ---- */

/* Another song, or what is kept is not the song any more. The way it sounds goes on. */
static inline void sr_forget(struct sr_reader *r)
{
    r->first = r->last = 0;
    r->wait = 0;
    r->moves = 0;
    r->loop = r->loop_end = 0;
    r->looped = 0;
}

/* The deck plays in the loop [start, end): the frames behind its end are those from its start, and once it went round, those before its start are
 * the ones from its end, as they are heard. To be said once the deck is in the loop, and 0, 0 when it leaves. Without it the seam is a plain
 * cut, as with Engine's curve. */
static inline void sr_seam(struct sr_reader *r, int64_t start, int64_t end)
{
    if (end - start < 2 * SR_JUMP) start = end = 0;
    if (start == r->loop && end == r->loop_end) return;
    r->loop = start;
    r->loop_end = end;
    r->looped = 0;
    r->first = r->last = 0;
}

/* out[c] = sum over i of x[c][i] * (the cubic through the four rows at i) */
static inline void sr_sum_plain(const float *row, unsigned n, const float w[4], const float *const x[], unsigned channels, float *out)
{
    float coef[SR_TAPS_MAX];
    for (unsigned i = 0; i < n; i++) coef[i] = w[0] * row[i] + w[1] * row[n + i] + w[2] * row[2 * n + i] + w[3] * row[3 * n + i];
    for (unsigned c = 0; c < channels; c++) {
        float a0 = 0, a1 = 0, a2 = 0, a3 = 0;
        const float *v = x[c];
        for (unsigned i = 0; i < n; i += 4) {
            a0 += coef[i] * v[i];
            a1 += coef[i + 1] * v[i + 1];
            a2 += coef[i + 2] * v[i + 2];
            a3 += coef[i + 3] * v[i + 3];
        }
        out[c] = (a0 + a2) + (a1 + a3);
    }
}
#if SR_HAVE_NEON
SR_NEON static inline float sr_across(float32x4_t v)
{
    float32x2_t two = vadd_f32(vget_low_f32(v), vget_high_f32(v));
    return vget_lane_f32(vpadd_f32(two, two), 0);
}
SR_NEON static __attribute__((noinline)) void sr_sum_neon(const float *row, unsigned n, const float w[4], const float *const x[], unsigned channels, float *out)
{
    _Alignas(16) float coef[SR_TAPS_MAX];
    const float32x4_t w0 = vdupq_n_f32(w[0]), w1 = vdupq_n_f32(w[1]), w2 = vdupq_n_f32(w[2]), w3 = vdupq_n_f32(w[3]);
    const float *r1 = row + n, *r2 = r1 + n, *r3 = r2 + n;
    unsigned c = 0;
    if (channels == 2) { /* a song: in one go */
        const float *l = x[0], *r = x[1];
        float32x4_t a = vdupq_n_f32(0.0f), b = a;
        for (unsigned i = 0; i < n; i += 4) {
            float32x4_t k = vmulq_f32(w0, vld1q_f32(row + i));
            k = vmlaq_f32(k, w1, vld1q_f32(r1 + i));
            k = vmlaq_f32(k, w2, vld1q_f32(r2 + i));
            k = vmlaq_f32(k, w3, vld1q_f32(r3 + i));
            a = vmlaq_f32(a, k, vld1q_f32(l + i));
            b = vmlaq_f32(b, k, vld1q_f32(r + i));
        }
        out[0] = sr_across(a);
        out[1] = sr_across(b);
        return;
    }
    for (unsigned i = 0; i < n; i += 4) {
        float32x4_t k = vmulq_f32(w0, vld1q_f32(row + i));
        k = vmlaq_f32(k, w1, vld1q_f32(r1 + i));
        k = vmlaq_f32(k, w2, vld1q_f32(r2 + i));
        k = vmlaq_f32(k, w3, vld1q_f32(r3 + i));
        vst1q_f32(coef + i, k);
    }
    for (; c + 4 <= channels; c += 4) {
        const float *p = x[c], *q = x[c + 1], *r = x[c + 2], *s = x[c + 3];
        float32x4_t a = vdupq_n_f32(0.0f), b = a, d = a, e = a;
        for (unsigned i = 0; i < n; i += 4) {
            const float32x4_t k = vld1q_f32(coef + i);
            a = vmlaq_f32(a, k, vld1q_f32(p + i));
            b = vmlaq_f32(b, k, vld1q_f32(q + i));
            d = vmlaq_f32(d, k, vld1q_f32(r + i));
            e = vmlaq_f32(e, k, vld1q_f32(s + i));
        }
        out[c] = sr_across(a);
        out[c + 1] = sr_across(b);
        out[c + 2] = sr_across(d);
        out[c + 3] = sr_across(e);
    }
    for (; c < channels; c++) {
        const float *p = x[c];
        float32x4_t a = vdupq_n_f32(0.0f);
        for (unsigned i = 0; i < n; i += 4) a = vmlaq_f32(a, vld1q_f32(coef + i), vld1q_f32(p + i));
        out[c] = sr_across(a);
    }
}
#endif

/* Frames [at, at + n) as the deck plays them: round the loop's seam. */
static inline int sr_fetch(struct sr_reader *r, int64_t at, uint32_t n, uint32_t to, sr_fetch_fn fetch, void *from)
{
    const int64_t len = r->loop_end - r->loop;
    while (n) {
        int64_t place = at;
        uint32_t run = n;
        if (len) {
            if (at >= r->loop_end) place = r->loop + (at - r->loop) % len;
            else if (at < r->loop && r->looped) place = r->loop_end - 1 - (r->loop_end - 1 - at) % len;
            int64_t till = place < r->loop ? r->loop - place : r->loop_end - place; /* before the loop: up to its start, for the places after it count anew */
            if (till < (int64_t)run) run = (uint32_t)till;
        }
        float *part[SR_CHANNELS];
        for (uint32_t c = 0; c < r->channels; c++) part[c] = r->keep[c] + to;
        if (!fetch(from, place, run, r->channels, part)) return 0;
        at += run;
        to += run;
        n -= run;
    }
    return 1;
}

/* What is kept begins at `start` afterwards. 0: not all of it is there; what was kept of it before still is. */
static inline int sr_cover(struct sr_reader *r, int64_t start, sr_fetch_fn fetch, void *from)
{
    const int64_t end = start + SR_KEEP;
    int64_t first = r->first > start ? r->first : start, last = r->last < end ? r->last : end;
    if (first >= last) first = last = start;
    const uint32_t n = (uint32_t)(last - first), old = (uint32_t)(first - r->from), at = (uint32_t)(first - start);
    for (uint32_t c = 0; n && old != at && c < r->channels; c++) {
        if (old > at) for (uint32_t i = 0; i < n; i++) r->keep[c][at + i] = r->keep[c][old + i];
        else for (uint32_t i = n; i-- > 0;) r->keep[c][at + i] = r->keep[c][old + i];
    }
    r->from = start;
    r->first = first;
    r->last = last;
    if (first > start) {
        if (!sr_fetch(r, start, at, 0, fetch, from)) return 0;
        r->first = start;
    }
    if (last < end) {
        if (!sr_fetch(r, last, (uint32_t)(end - last), (uint32_t)(last - start), fetch, from)) return 0;
        r->last = end;
    }
    return 1;
}

/* One frame, frac behind at[c][0], from one of the sets. */
static inline void sr_give(const struct sr_tables *t, uint32_t k, float frac, const float *const at[], uint32_t channels, float *out)
{
    const uint32_t n = t->set[k].taps;
    const float *x[SR_CHANNELS];
    for (uint32_t c = 0; c < channels; c++) x[c] = at[c] - n / 2 + 1;
    const float *coef = t->coef + t->set[k].at;
    const float p = frac * SR_PHASES;
    uint32_t row = (uint32_t)p; /* frac may have been rounded up to 1 */
    if (row > SR_PHASES - 1) row = SR_PHASES - 1;
    const float f = p - (float)row;
    if (f == 0.0f && coef[n + n / 2 - 1] == 1.0f && row == 0) { /* on a frame, and the filter is that frame */
        for (uint32_t c = 0; c < channels; c++) out[c] = at[c][0];
        return;
    }
    const float a = f + 1.0f, b = f - 1.0f, d = f - 2.0f;
    const float w[4] = {f * b * d * (-1.0f / 6.0f), a * b * d * 0.5f, a * f * d * -0.5f, a * f * b * (1.0f / 6.0f)};
#if SR_HAVE_NEON
    if (t->neon) sr_sum_neon(coef + row * n, n, w, x, channels, out);
    else
#endif
        sr_sum_plain(coef + row * n, n, w, x, channels, out);
}

/* The song at `at` (in its frames), one value per channel. 1: out is written. 0: the song is not there; out is as it was. */
static inline int sr_frame(struct sr_reader *r, const struct sr_tables *t, double at, uint32_t channels, sr_fetch_fn fetch, void *from, float *out)
{
    if (!(at > -2e9 && at < 2e9) || !channels || channels > SR_CHANNELS) return 0;
    if (r->channels != channels) {
        r->channels = channels;
        r->first = r->last = 0;
    }
    int32_t place = (int32_t)at; /* 64 bits would be done by the C library on the 32-bit units, and longer than the filter */
    place -= at < (double)place;
    const float frac = (float)(at - (double)place);

    /* The speed is the smaller one of the last two steps: a jump is one long step, and no speed. */
    double way = r->moves ? at - r->was : 0.0;
    float step = (float)(way < 0.0 ? -way : way);
    if (step > 0.0f && step <= SR_JUMP) r->back = way < 0.0; /* a jump says nothing about the way the deck goes */
    if (r->loop_end && step > SR_JUMP) { /* round the loop: what is kept goes on */
        const int64_t len = r->loop_end - r->loop;
        const double rest = step - (double)len;
        if (rest > -SR_JUMP && rest < SR_JUMP) {
            r->from += way < 0.0 ? -len : len;
            r->first += way < 0.0 ? -len : len;
            r->last += way < 0.0 ? -len : len;
            if (!r->looped && way > 0.0) r->first = r->last; /* backwards over the start: what stood before it was the song, and now it has to be the loop's end */
            r->looped = 1;
            step = r->step;
        }
    }
    const float speed = !r->moves ? 0.0f : step < r->step ? step : r->step;
    r->step = step;
    r->was = at;
    r->moves = 1;

    /* The corner comes down at once and goes up when the speed stays lower. A speed over the last set's stays there. */
    if (speed > SR_FASTEST) return 0;
    const float eased = speed * (1.0f - 1.0f / 4096.0f);
    uint32_t k = r->set < SR_SETS ? r->set : 0;
    if (eased > t->set[k].speed) {
        while (k < SR_SETS - 1 && eased > t->set[k].speed) k++;
        r->calm = 0;
    } else if (k && eased <= t->set[k - 1].speed) {
        if (++r->calm >= SR_CALM) {
            while (k && eased <= t->set[k - 1].speed) k--;
            r->calm = 0;
        }
    } else r->calm = 0;
    r->set = k;

    if (r->tables != t) {
        r->old = r->tables;
        r->cross = r->tables && r->last > r->first ? SR_FADE : 0;
        r->tables = t;
    }
    uint32_t n = t->set[k].taps; /* the set for a speed is the same one in all tables */
    if (r->cross && r->old->set[k].taps > n) n = r->old->set[k].taps;
    const int64_t lo = (int64_t)place - (int64_t)(n / 2) + 1, hi = lo + n;
    if (r->wait) r->wait--;
    else if (lo < r->first || hi > r->last || (r->back ? lo - r->first : r->last - hi) < SR_EARLY) {
        if (!sr_cover(r, r->back ? hi + SR_BEHIND - SR_KEEP : lo - SR_BEHIND, fetch, from)) r->wait = lo < r->first || hi > r->last ? SR_AGAIN : SR_SOON;
    }
    if (lo < r->first || hi > r->last) return 0;
    const float *x[SR_CHANNELS];
    for (uint32_t c = 0; c < channels; c++) x[c] = r->keep[c] + ((int64_t)place - r->from);
    sr_give(t, k, frac, x, channels, out);
    if (r->cross) {
        float was[SR_CHANNELS];
        const float part = (float)r->cross-- * (1.0f / (SR_FADE + 1));
        sr_give(r->old, k, frac, x, channels, was);
        for (uint32_t c = 0; c < channels; c++) out[c] += (was[c] - out[c]) * part;
    }
    return 1;
}
/* What stands in for Engine's function. on: this is wanted, 0: Engine's own curve; t NULL: there are no tables (yet). Where this cannot say what the
 * song is, Engine answers; between the two it fades. Engine's function is called only for frames in which it is heard; engine_at is the place as it
 * counts it. */
static inline uint32_t sr_play(struct sr_reader *r, const struct sr_tables *t, int on, double at, uint32_t channels, sr_fetch_fn fetch, void *from,
                               sr_engine_fn engine, double engine_at, void *self, float *out)
{
    float mine[SR_CHANNELS];
    if (!t || (!on && r->wet == 0.0f) || !sr_frame(r, t, at, channels, fetch, from, mine)) {
        r->wet = 0.0f;
        return engine(engine_at, self, channels, out);
    }
    r->wet += on ? 1.0f / SR_FADE : -1.0f / SR_FADE;
    if (r->wet > 1.0f) r->wet = 1.0f;
    if (r->wet < 0.0f) r->wet = 0.0f;
    if (r->wet == 1.0f || !engine(engine_at, self, channels, out)) {
        for (uint32_t c = 0; c < channels; c++) out[c] = mine[c];
        return 1;
    }
    for (uint32_t c = 0; c < channels; c++) out[c] += (mine[c] - out[c]) * r->wet;
    return 1;
}

#endif
