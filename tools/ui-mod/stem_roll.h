/* Per-part momentary pads. One render thread owns each voice. Inputs are
 * the unmodified stereo part at the deck's current source position, before
 * pitch and key lock. The deck, the other parts and the Echo tape keep moving.
 * Only gain * (effect - current part) is added to the existing mix.
 *
 * Include stem_roll_control.h first. No allocation, locking, clock, libm
 * or source reads here. Everything in the past comes from local history. */
#ifndef SC_STEM_ROLL_H
#define SC_STEM_ROLL_H

#include <stdint.h>
#include <string.h>

#define SC_ROLL_MAX 96000u
#define SC_ROLL_HISTORY 32768u
#define SC_ROLL_PIECE 1024u
#define SC_ROLL_LATE (SC_ROLL_HISTORY - SC_ROLL_PIECE)
#define SC_ROLL_FADE 96u
#define SC_ROLL_ROOM 4096u /* up to 17 ms at 192 kHz, power of two */
#define SC_WORD_MAX 192000u
#define SC_WORD_HISTORY 262144u
_Static_assert(SC_WORD_HISTORY >= SC_WORD_MAX + SC_ROLL_HISTORY, "room for a late four-beat capture");

/* The settings thread prepares this extension only for Last Word. Vocal
 * history then uses the large ring instead of writing to two rings. */
struct sc_word_storage {
    float recent[2][SC_WORD_HISTORY];
    float tail[2][SC_WORD_MAX - SC_ROLL_MAX];
};
struct sc_roll_storage {
    float recent[2][SC_ROLL_HISTORY];
    float lead[2][SC_ROLL_FADE];
    float loop[2][SC_ROLL_MAX];
    float room[2][SC_ROLL_ROOM];
    struct sc_word_storage *word; /* NULL for Drums */
};

struct sc_roll_pitch {
    float phase, speed, target, step, cross;
    uint32_t span, glide;
};
struct sc_roll_space {
    float inv, pole, low[2];
    uint32_t written, early[2], late[2];
};
struct sc_roll_voice {
    int64_t next, first, repeat;
    uint32_t serial, div, history, period, copied, phase, wet;
    uint32_t seam, bridge, lead, scheduled;
    uint32_t cycle; /* playback length, not capacity: rounded per boundary */
    int32_t slip, carry;
    double build_beat;
    float seam_scale, last[2], edge[2];
    unsigned action, stage;
    int64_t change[4];
    uint32_t shorter[4];
    unsigned decay;
    float level;
    struct sc_roll_pitch pitch;
    struct sc_roll_space space;
};

/* Unison is a release on both the source and the output clock. */
static inline int sc_roll_unison(uint32_t div)
{
    return (div >> 12) == 3 && (div & 255u) == 12;
}

static inline void sc_roll_forget(struct sc_roll_voice *v, uint32_t serial)
{
    /* Also consume a still-held press. A zero command can mean a stale
     * heartbeat: don't forget the last serial in that case. */
    *v = (struct sc_roll_voice){.serial = serial ? serial : v->serial};
}

/* Unlike Echo, never fold a slow beat in half to fit. */
static inline uint32_t sc_roll_period(double bpm, double rate, uint32_t div)
{
    if (!div || div > 32 || (div & (div - 1)) ||
        !(bpm >= 20.0 && bpm <= 400.0 && rate >= 8000.0 && rate <= 192000.0)) return 0;
    double frames = (60.0 * rate) / (bpm * div);
    return frames <= SC_ROLL_MAX ? (uint32_t)(frames + 0.5) : 0;
}

static inline float sc_roll_curve(float t) { return t * t * (3.0f - 2.0f * t); }

static inline void sc_roll_seam(struct sc_roll_voice *v)
{
    v->seam = v->period / 8 < SC_ROLL_FADE ? v->period / 8 : SC_ROLL_FADE;
    v->seam_scale = 1.0f / (float)v->seam;
}

static inline float *sc_roll_ring(struct sc_roll_storage *m, unsigned c)
{
    return m->word ? m->word->recent[c] : m->recent[c];
}

static inline uint32_t sc_roll_capacity(const struct sc_roll_storage *m)
{
    return m->word ? SC_WORD_HISTORY : SC_ROLL_HISTORY;
}

static inline void sc_roll_copy(float *to, const float *ring, uint32_t i, uint32_t size, uint32_t n)
{
    const uint32_t a = n < size - i ? n : size - i;
    memcpy(to, ring + i, a * sizeof(float));
    if (a < n) memcpy(to + a, ring, (n - a) * sizeof(float));
}

static inline void sc_roll_remember(float *ring, uint32_t i, uint32_t size, const float *in, uint32_t n)
{
    const uint32_t a = n < size - i ? n : size - i;
    memcpy(ring + i, in, a * sizeof(float));
    if (a < n) memcpy(ring, in + a, (n - a) * sizeof(float));
}

/* Copy at most two blocks per call, never an entire previous phrase on
 * a press. Input advances by n, so uncopied samples remain in the ring. */
static inline void sc_roll_record(struct sc_roll_voice *v, struct sc_roll_storage *m, uint32_t n)
{
    const int64_t have = v->next - v->first;
    if (have <= v->copied || v->copied >= v->period) return;
    const uint32_t size = sc_roll_capacity(m);
    if (!v->copied && have + v->seam <= v->history) {
        /* The end crosses into the audio just before the downbeat. Keep
         * the attack intact, even after Auto Build Up shortens its loop. */
        v->lead = v->seam;
        const uint32_t before = ((uint32_t)v->first - v->lead) & (size - 1);
        for (unsigned c = 0; c < 2; ++c)
            sc_roll_copy(m->lead[c], sc_roll_ring(m, c), before, size, v->lead);
    }
    uint32_t count = (have < v->period ? (uint32_t)have : v->period) - v->copied;
    if (count > n * 2) count = n * 2;
    const uint32_t i = ((uint32_t)v->first + v->copied) & (size - 1);
    const uint32_t room = v->copied < SC_ROLL_MAX ? SC_ROLL_MAX - v->copied : 0;
    const uint32_t base = count < room ? count : room;
    for (unsigned c = 0; c < 2; c++) {
        const float *ring = sc_roll_ring(m, c);
        if (base) sc_roll_copy(m->loop[c] + v->copied, ring, i, size, base);
        if (count > base)
            sc_roll_copy(m->word->tail[c] + (v->copied + base - SC_ROLL_MAX),
                         ring, (i + base) & (size - 1), size, count - base);
    }
    v->copied += count;
}

struct sc_roll_pair { float l, r; };

static inline void sc_roll_land(const struct sc_roll_voice *v, const struct sc_roll_storage *m, uint32_t left, struct sc_roll_pair *p)
{
    if (left > v->seam) return;
    const float edge = sc_roll_curve((float)(v->seam + 1 - left) * v->seam_scale);
    p->l += ((v->lead ? m->lead[0][v->lead - left] : m->loop[0][0]) - p->l) * edge;
    p->r += ((v->lead ? m->lead[1][v->lead - left] : m->loop[1][0]) - p->r) * edge;
}

static inline struct sc_roll_pair sc_roll_play(const struct sc_roll_voice *v, const struct sc_roll_storage *m, uint32_t j)
{
    struct sc_roll_pair p;
    if (j >= v->copied) {
        const uint32_t i = ((uint32_t)v->first + j) & (sc_roll_capacity(m) - 1);
        p = m->word ? (struct sc_roll_pair){m->word->recent[0][i], m->word->recent[1][i]}
                    : (struct sc_roll_pair){m->recent[0][i], m->recent[1][i]};
    } else if (j < SC_ROLL_MAX) p = (struct sc_roll_pair){m->loop[0][j], m->loop[1][j]};
    else p = (struct sc_roll_pair){m->word->tail[0][j - SC_ROLL_MAX], m->word->tail[1][j - SC_ROLL_MAX]};
    sc_roll_land(v, m, v->period - j, &p);
    return p;
}

/* A short two-head delay shifter. The two stereo heads glide together;
 * one crosses the wrap while its weight is zero. This is an effect, not
 * formant correction. The current voice alone supplies both the shifted
 * signal and its dry subtraction, never the deck's master or Echo. */
static inline void sc_roll_tune(struct sc_roll_pitch *p, int note, unsigned glide, double rate, uint32_t limit, int legato)
{
    static const float ratio[25] = {
        0.5f, 0.52973155f, 0.56123102f, 0.59460356f, 0.62996052f, 0.66741993f,
        0.70710678f, 0.74915354f, 0.79370053f, 0.84089642f, 0.89089872f, 0.94387431f,
        1.0f, 1.05946309f, 1.12246205f, 1.18920712f, 1.25992105f, 1.33483985f,
        1.41421356f, 1.49830708f, 1.58740105f, 1.68179283f, 1.78179744f, 1.88774863f, 2.0f
    };
    uint32_t span = (uint32_t)(rate * 0.032 + 0.5);
    if (span > limit) span = limit;
    span &= ~1u;
    if (!legato || span != p->span) {
        p->speed = 0.0f;
        p->phase = 0.5f * (float)span;
    }
    p->span = span;
    p->cross = 8.0f / (float)span;
    p->target = ratio[note + 12] - 1.0f;
    p->glide = glide ? (uint32_t)(rate * (glide == 1 ? 0.040 : 0.140) + 0.5) : 0;
    if (p->glide) p->step = (p->target - p->speed) / (float)p->glide;
    else p->speed = p->target;
}

static inline struct sc_roll_pair sc_roll_head(const struct sc_roll_voice *v, struct sc_roll_storage *m, uint32_t pos, float phase)
{
    const uint32_t off = (uint32_t)phase;
    const float t = phase - (float)off;
    struct sc_roll_pair a, b;
    if (v->action == SC_ROLL_KEY) {
        const uint32_t mask = sc_roll_capacity(m) - 1;
        const uint32_t x = (pos + off - v->pitch.span) & mask, y = (x + 1) & mask;
        const float *l = sc_roll_ring(m, 0), *r = sc_roll_ring(m, 1);
        a = (struct sc_roll_pair){l[x], r[x]};
        b = (struct sc_roll_pair){l[y], r[y]};
    } else {
        uint32_t j = pos + v->period + off - v->pitch.span;
        if (j >= v->period) j -= v->period;
        a = sc_roll_play(v, m, j);
        b = sc_roll_play(v, m, j + 1 == v->period ? 0 : j + 1);
    }
    a.l += (b.l - a.l) * t;
    a.r += (b.r - a.r) * t;
    return a;
}

static inline struct sc_roll_pair sc_roll_shift(struct sc_roll_voice *v, struct sc_roll_storage *m, uint32_t pos)
{
    struct sc_roll_pitch *p = &v->pitch;
    const float span = (float)p->span, half = 0.5f * span;
    const float a = p->phase;
    const float b = a >= half ? a - half : a + half;
    const float w = (a < half ? a : span - a) * p->cross;
    struct sc_roll_pair y = sc_roll_head(v, m, pos, a);
    if (w < 1.0f) {
        const struct sc_roll_pair z = sc_roll_head(v, m, pos, b);
        const float mix = sc_roll_curve(w);
        y.l = z.l + (y.l - z.l) * mix;
        y.r = z.r + (y.r - z.r) * mix;
    }
    if (p->glide) {
        p->speed += p->step;
        if (!--p->glide) p->speed = p->target;
    }
    p->phase += p->speed;
    if (p->phase < 0.0f) p->phase += span;
    if (p->phase >= span) p->phase -= span;
    return y;
}

/* Optional Build Space: light low-end cut, a tiny stereo room and a lift
 * from 0.8 to unity. Only the repeated drum passes here. Every stage is a
 * convex mix (including the inverted lowpass), with no positive makeup.
 * Count written frames instead of clearing a delay line in the callback. */
static inline void sc_roll_room_start(struct sc_roll_space *s, double rate, uint32_t frames)
{
    *s = (struct sc_roll_space){
        .inv = 1.0f / (float)frames, .pole = (float)(1036.0 / (rate + 1036.0)),
        .early = {(uint32_t)(rate * 0.0053), (uint32_t)(rate * 0.0071)},
        .late = {(uint32_t)(rate * 0.0127), (uint32_t)(rate * 0.0169)}
    };
}

static inline struct sc_roll_pair sc_roll_room(struct sc_roll_space *s, struct sc_roll_storage *m,
                                               uint32_t elapsed, struct sc_roll_pair p)
{
    const float progress = (float)elapsed * s->inv;
    const float lift = 0.80f + 0.20f * sc_roll_curve(progress);
    const float shape = 4.0f * progress * (1.0f - progress);
    const uint32_t mask = SC_ROLL_ROOM - 1, i = s->written;
    float a[2] = {p.l, p.r};
    for (unsigned c = 0; c < 2; ++c) {
        s->low[c] += s->pole * (a[c] - s->low[c]);
        const float dry = a[c] - 0.12f * shape * (a[c] + s->low[c]);
        const float early = i >= s->early[c] ? m->room[c][(i - s->early[c]) & mask] : 0.0f;
        const float late = i >= s->late[c] ? m->room[c][(i - s->late[c]) & mask] : 0.0f;
        const float reflected = 0.60f * early + 0.40f * late;
        m->room[c][i & mask] = 0.80f * dry + 0.20f * late;
        a[c] = lift * (dry + 0.14f * shape * (reflected - dry));
    }
    ++s->written;
    return (struct sc_roll_pair){a[0], a[1]};
}

/* Don't lose a fraction of a source frame on every wrap. For example at
 * 44.1 kHz, 128 BPM a 1/32 beat is 645.996... frames. Other tempi can
 * lose almost half a frame per wrap. Keep the captured period unchanged
 * and occasionally shorten/extend the seam by one sample. No division,
 * floating point or clock query on the per-wrap path. */
#define SC_ROLL_UNIT 1048576
static inline void sc_roll_next_cycle(struct sc_roll_voice *v)
{
    const int32_t half = SC_ROLL_UNIT / 2;
    v->cycle = v->period;
    v->carry += v->slip;
    if (v->carry >= half) { v->carry -= SC_ROLL_UNIT; ++v->cycle; }
    else if (v->carry < -half) { v->carry += SC_ROLL_UNIT; --v->cycle; }
}

static inline void sc_roll_align(struct sc_roll_voice *v, double exact, uint32_t elapsed)
{
    const double offset = (exact - v->period) * SC_ROLL_UNIT;
    v->slip = (int32_t)(offset + (offset < 0.0 ? -0.5 : 0.5));
    if (!v->slip) {
        v->cycle = v->period;
        v->carry = 0;
        v->phase = elapsed % v->period;
        return;
    }
    /* Locate the last rounded boundary, including a command a few blocks
     * late. A floor at an exact half-frame belongs to the earlier cycle. */
    uint32_t turns = (uint32_t)(((double)elapsed + 0.5) / exact);
    double pos = (double)turns * exact;
    if (turns && pos + 0.5 >= (double)elapsed + 1.0) pos = (double)--turns * exact;
    const uint32_t rounded = (uint32_t)(pos + 0.5);
    v->phase = elapsed - rounded;
    v->carry = (int32_t)((pos - rounded) * SC_ROLL_UNIT);
    sc_roll_next_cycle(v);
    if (v->phase >= v->cycle) v->phase = v->cycle - 1;
}

/* One shot per serial. No work proportional to the requested beat length.
 * The anchor is an absolute source frame. Quantised Last Word ends there,
 * whereas a fixed Roll and a Build begin recording there. */
static inline int sc_roll_press(struct sc_roll_voice *v, struct sc_roll_storage *m, struct sc_roll_command cmd,
                                int64_t at, double bpm, double rate)
{
    const unsigned action = sc_roll_action(cmd.div, (cmd.div >> 12) == 1);
    const uint32_t value = cmd.div & 255u, option = (cmd.div >> 8) & 15u;
    const double beat = rate * 60.0 / bpm;
    const int64_t grid = cmd.start == UINT32_MAX ? at : (int64_t)cmd.start;
    if (!action || at - grid > SC_ROLL_LATE || grid - at > (int64_t)(4.0 * beat + 1.0)) return 0;
    const int legato = action == SC_ROLL_KEY && v->action == action && v->wet && grid <= at;
    int64_t first = grid, repeat = grid;
    uint32_t period = 1, reuse = 0, old_lead = v->lead;
    const int changing = action == SC_ROLL_FIXED && v->action == SC_ROLL_FIXED &&
                         v->div && v->wet && grid <= at;
    v->stage = v->lead = v->decay = 0;
    v->space.inv = 0.0f;
    v->level = 1.0f;
    if (!legato) v->pitch = (struct sc_roll_pitch){0};
    if (action == SC_ROLL_KEY) {
        sc_roll_tune(&v->pitch, (int)value - 12, option, rate, SC_ROLL_HISTORY, legato);
        /* Immediately after a load, keep the input dry until the shifter's
         * two read heads can both be filled without reading old memory. */
        const int64_t warm = at - v->history + v->pitch.span;
        if (repeat < warm) repeat = warm;
    } else if (action == SC_ROLL_WORD) {
        const double length = beat * (double)value * 0.25;
        if (!m->word || length > SC_WORD_MAX) return 0;
        period = (uint32_t)(length + 0.5);
        first -= period;
        if (first < 0 || at - first > v->history) return 0; /* never a partial phrase */
        const unsigned octave = option & 7u;
        if (octave) {
            static const int interval[] = {0, 12, -12, 7, -5};
            sc_roll_tune(&v->pitch, interval[octave], 0, rate, period, 0);
        }
        if (option & 8) {
            const unsigned skipped = at > grid ? (uint32_t)(at - grid) / period : 0;
            if (skipped >= 6) return 0;
            v->decay = 6 - skipped;
            v->level = 1.0f / (float)(1u << skipped);
        }
    } else {
        period = sc_roll_period(bpm, rate, action == SC_ROLL_BUILD ? 2 : value);
        if (!period || at - grid > v->history) return 0;
        if (changing && v->copied >= period) {
            // A shorter subdivision of the same held phrase: keep its
            // attack, even when it has long since left the history ring.
            reuse = v->copied;
        } else if (changing && grid >= period && at - grid + period <= v->history) {
            // The longer period wasn't captured. Its complete previous
            // cycle is still in the ring. Record it incrementally in place.
            first -= period;
        } else repeat += period; // a fresh Roll starts on the selected sound
        if (action == SC_ROLL_BUILD) {
            v->build_beat = beat;
            /* Eighths of total duration. The final stage is held until up. */
            static const unsigned change[][4] = {{2, 4, 6, 8}, {4, 6, 7, 8}, {1, 2, 4, 8}};
            for (unsigned i = 0; i < 4; ++i) {
                v->change[i] = grid + (int64_t)(beat * value * change[option & 7u][i] * 0.125 + 0.5);
                v->shorter[i] = (uint32_t)(beat / (double)(4u << i) + 0.5);
            }
            if (option & 8u) sc_roll_room_start(&v->space, rate, (uint32_t)(v->change[3] - repeat));
        }
    }
    if (!legato) {
        /* The new pad takes over without a second trigger or a hard cut. */
        v->bridge = v->bridge || v->wet ? SC_ROLL_FADE : 0;
        v->edge[0] = v->last[0];
        v->edge[1] = v->last[1];
        v->wet = 0;
    }
    v->serial = cmd.serial;
    v->div = cmd.div;
    v->action = action;
    v->first = first;
    v->repeat = repeat;
    v->period = period;
    v->phase = at > repeat ? (uint32_t)(at - repeat) % period : 0;
    v->copied = reuse;
    v->cycle = period;
    v->scheduled = v->slip = v->carry = 0;
    if (action != SC_ROLL_KEY) sc_roll_seam(v);
    if (reuse && old_lead >= v->seam) v->lead = old_lead;
    if (action == SC_ROLL_FIXED || action == SC_ROLL_BUILD) {
        const uint32_t age = at > repeat ? (uint32_t)(at - repeat) : 0;
        sc_roll_align(v, beat / (action == SC_ROLL_BUILD ? 2 : value),
                      age + (repeat > grid ? period : 0));
    }
    return 1;
}

static inline void sc_roll_piece(struct sc_roll_voice *v, struct sc_roll_storage *m,
                                  struct sc_roll_command cmd, int64_t at, uint32_t n,
                                  double bpm, double rate, float gain, const float *l, const float *r,
                                  float *out_l, float *out_r)
{
    if (!n || n > SC_ROLL_PIECE || !m || !l || !r || !out_l || !out_r ||
        !(gain > 0.0f && gain <= 4.0f) || !(bpm >= 20.0 && bpm <= 400.0 && rate >= 8000.0 && rate <= 192000.0) ||
        at < 0 || at > INT64_MAX - SC_ROLL_PIECE - 3000000 || (v->history && at != v->next)) {
        sc_roll_forget(v, cmd.serial);
        return;
    }

    /* A zero key means original tuning: retire any current correction, no
     * latency and no dry doubling. Keep this serial consumed until up. */
    if (sc_roll_unison(cmd.div)) cmd.div = 0;
    if (cmd.serial && cmd.div && cmd.serial != v->serial && !sc_roll_press(v, m, cmd, at, bpm, rate)) {
        // A too-long Last Word consumes this press, not the valid history
        // a fresh, shorter pad may need on the very next block.
        const uint32_t history = v->history;
        sc_roll_forget(v, cmd.serial);
        v->history = history;
    }

    const uint32_t size = sc_roll_capacity(m), w = (uint32_t)at & (size - 1);
    sc_roll_remember(sc_roll_ring(m, 0), w, size, l, n);
    sc_roll_remember(sc_roll_ring(m, 1), w, size, r, n);
    v->next = at + n;
    const uint32_t cap = size - SC_ROLL_PIECE;
    v->history = v->history + n < cap ? v->history + n : cap;

    /* Once released (including timeout), that serial cannot become wet again. */
    if (!cmd.div || cmd.serial != v->serial || cmd.div != v->div) v->div = 0;
    if (!cmd.div && cmd.serial) v->serial = cmd.serial;
    if (!v->div && !v->wet) v->period = 0;
    if (!v->period && !v->bridge) return;
    if (v->period && v->action != SC_ROLL_KEY) sc_roll_record(v, m, n);
    if (!v->bridge && v->next <= v->repeat) return;

    for (uint32_t i = 0; i < n; i++) {
        float dl = 0.0f, dr = 0.0f;
        if (v->period && at + i >= v->repeat) {
            struct sc_roll_pair p;
            float level = v->level;
            if (v->action == SC_ROLL_KEY) {
                p = sc_roll_shift(v, m, (uint32_t)at + i);
            } else {
                if (v->action == SC_ROLL_BUILD) {
                    /* At most four changes even if the command arrived late.
                     * Never halve rounded periods; each is grid-derived. */
                    while (v->stage < 4 && at + i >= v->change[v->stage]) {
                        v->period = v->shorter[v->stage];
                        sc_roll_align(v, v->build_beat / (double)(4u << v->stage),
                                      (uint32_t)(at + i - v->change[v->stage]));
                        ++v->stage;
                        sc_roll_seam(v);
                    }
                }
                if (v->pitch.span) {
                    // A frozen phrase has the whole first grain available:
                    // compensate the shifter's delay so its first consonant
                    // lands on the grid. Reset both heads at every repeat.
                    uint32_t j = v->phase + v->pitch.span / 2;
                    if (j >= v->period) j -= v->period;
                    p = sc_roll_shift(v, m, j);
                    const uint32_t left = v->period - v->phase;
                    sc_roll_land(v, m, left, &p);
                    if (left == 1) v->pitch.phase = 0.5f * (float)v->pitch.span;
                } else p = sc_roll_play(v, m, v->phase < v->period ? v->phase : v->period - 1);
                if (v->space.inv > 0.0f) {
                    if (v->stage == 4) v->space.inv = 0.0f; /* back at unity for the final hold */
                    else p = sc_roll_room(&v->space, m, (uint32_t)(at + i - v->repeat), p);
                }
                if (v->decay && v->period - v->phase <= v->seam) {
                    const float edge = sc_roll_curve((float)(v->seam + 1 - (v->period - v->phase)) * v->seam_scale);
                    level *= 1.0f - edge * (v->decay == 1 ? 1.0f : 0.5f);
                }
                if (++v->phase == v->cycle) {
                    v->phase = 0;
                    if (v->slip) sc_roll_next_cycle(v);
                    if (v->decay) {
                        v->level *= 0.5f;
                        if (!--v->decay) v->period = v->div = v->wet = 0;
                    }
                }
            }
            if (!(p.l >= -16.0f && p.l <= 16.0f && p.r >= -16.0f && p.r <= 16.0f &&
                  l[i] >= -16.0f && l[i] <= 16.0f && r[i] >= -16.0f && r[i] <= 16.0f)) {
                sc_roll_forget(v, cmd.serial);
                return;
            }
            if (v->div) {
                if (v->wet < SC_ROLL_FADE) ++v->wet;
            } else if (v->wet && !--v->wet) v->period = 0;
            const float g = gain * level * sc_roll_curve((float)v->wet * (1.0f / SC_ROLL_FADE));
            dl = (p.l - l[i]) * g;
            dr = (p.r - r[i]) * g;
        }
        if (v->bridge) {
            const float old = sc_roll_curve((float)--v->bridge * (1.0f / SC_ROLL_FADE));
            dl += (v->edge[0] - dl) * old;
            dr += (v->edge[1] - dr) * old;
        }
        v->last[0] = dl;
        v->last[1] = dr;
        out_l[i] += dl;
        out_r[i] += dr;
        if (!v->period && !v->bridge) break;
    }
}

/* The output clock may see a new pad before the source renderer does.
 * Use one admission rule for the cached and freshly rendered frames. */
static inline int sc_roll_future_fixed(const struct sc_roll_voice *v, struct sc_roll_command cmd,
                                       int64_t at, double bpm, double rate)
{
    return v->wet && v->div && v->action == SC_ROLL_FIXED && cmd.serial && cmd.serial != v->serial &&
           cmd.start != UINT32_MAX && at >= 0 && cmd.start > at && sc_roll_action(cmd.div, 0) == SC_ROLL_FIXED &&
           bpm >= 20.0 && bpm <= 400.0 && rate >= 8000.0 && rate <= 192000.0 &&
           cmd.start - at <= (int64_t)(240.0 * rate / bpm + 1.0);
}

/* A second pad for the same part owns the lease immediately, but not the
 * sound before its grid point. Split at that point once, never per sample.
 * Releasing the new pad beforehand releases the old sound instead. */
static inline void sc_roll_render(struct sc_roll_voice *v, struct sc_roll_storage *m,
                                  struct sc_roll_command cmd, int64_t at, uint32_t n,
                                  double bpm, double rate, float gain, const float *l, const float *r,
                                  float *out_l, float *out_r)
{
    if (n && n <= SC_ROLL_PIECE && sc_roll_future_fixed(v, cmd, at, bpm, rate)) {
        const uint32_t wait = (uint32_t)(cmd.start - at), count = wait < n ? wait : n;
        const struct sc_roll_command old = {v->serial, v->div, UINT32_MAX};
        const uint32_t owner = v->serial;
        v->scheduled = cmd.serial;
        sc_roll_piece(v, m, old, at, count, bpm, rate, gain, l, r, out_l, out_r);
        if (v->serial != owner || !v->scheduled) {
            sc_roll_forget(v, cmd.serial);
            return;
        }
        if (count == n) return;
        at += count;
        n -= count;
        l += count; r += count;
        out_l += count; out_r += count;
    }
    if (v->scheduled && !cmd.div) v->serial = v->scheduled;
    v->scheduled = 0;
    sc_roll_piece(v, m, cmd, at, n, bpm, rate, gain, l, r, out_l, out_r);
}
#endif
