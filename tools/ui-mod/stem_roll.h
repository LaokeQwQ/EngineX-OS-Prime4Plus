/* Momentary Vocal / Drum Roll. One render thread owns each voice. Inputs are
 * the unmodified stereo part at the deck's current source position, before
 * pitch and key lock. The deck, the other parts and the Echo tape keep moving.
 * Only gain * (repeated part - current part) is added to the existing mix.
 *
 * Include stem_roll_control.h first (the hook test supplies its own commands).
 * No allocation, locking, clock or source reads here. In particular, a late
 * grid event must never send the deck's reader backwards. */
#ifndef SC_STEM_ROLL_H
#define SC_STEM_ROLL_H

#include <stdint.h>
#include <string.h>

#define SC_ROLL_MAX 96000u
#define SC_ROLL_HISTORY 32768u
#define SC_ROLL_PIECE 1024u
#define SC_ROLL_LATE (SC_ROLL_HISTORY - SC_ROLL_PIECE)
#define SC_ROLL_FADE 96u

/* Settings thread: two per deck, only when a Roll pad is assigned. */
struct sc_roll_storage {
    float recent[2][SC_ROLL_HISTORY];
    float lead[2][SC_ROLL_FADE];
    float loop[2][SC_ROLL_MAX];
};

struct sc_roll_voice {
    int64_t next, first;
    uint32_t serial, div, history, period, copied, phase, wet;
    uint32_t seam, bridge, lead;
    float seam_scale, last[2], edge[2];
};

/* Reject a still-held press even after the source recovers. A zero command
 * can mean a stale heartbeat: don't forget the last serial in that case. */
static inline void sc_roll_forget(struct sc_roll_voice *v, uint32_t serial)
{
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

static inline void sc_roll_remember(float *ring, uint32_t i, const float *in, uint32_t n)
{
    const uint32_t a = n < SC_ROLL_HISTORY - i ? n : SC_ROLL_HISTORY - i;
    memcpy(ring + i, in, a * sizeof(float));
    if (a < n) memcpy(ring, in + a, (n - a) * sizeof(float));
}

/* Copy at most two blocks' worth per call, not a whole beat on a late press.
 * The source advances by n, so the oldest uncopied sample only gets younger.
 * Until we catch up, any still-uncopied sample is in the recent ring. */
static inline void sc_roll_record(struct sc_roll_voice *v, struct sc_roll_storage *m, uint32_t n)
{
    const int64_t have = v->next - v->first;
    if (have <= v->copied || v->copied == v->period) return;
    if (!v->copied) {
        /* Crossfade the end into the audio just BEFORE the downbeat. The
         * transient on the downbeat then stays intact on every pass. */
        v->lead = have + v->seam <= v->history;
        if (v->lead) {
            const uint32_t before = (uint32_t)v->first - v->seam;
            for (uint32_t j = 0; j < v->seam; j++) {
                const uint32_t p = (before + j) & (SC_ROLL_HISTORY - 1);
                m->lead[0][j] = m->recent[0][p];
                m->lead[1][j] = m->recent[1][p];
            }
        }
    }
    uint32_t count = (have < v->period ? (uint32_t)have : v->period) - v->copied;
    if (count > n * 2) count = n * 2;
    const uint32_t i = ((uint32_t)v->first + v->copied) & (SC_ROLL_HISTORY - 1);
    const uint32_t a = count < SC_ROLL_HISTORY - i ? count : SC_ROLL_HISTORY - i;
    for (unsigned c = 0; c < 2; c++) {
        float *to = m->loop[c] + v->copied;
        memcpy(to, m->recent[c] + i, a * sizeof(float));
        if (a < count) memcpy(to + a, m->recent[c], (count - a) * sizeof(float));
    }
    v->copied += count;
}

static inline void sc_roll_render(struct sc_roll_voice *v, struct sc_roll_storage *m,
                                  struct sc_roll_command cmd, int64_t at, uint32_t n,
                                  double bpm, double rate, float gain, const float *l, const float *r,
                                  float *out_l, float *out_r)
{
    if (!n || n > SC_ROLL_PIECE || !m || !l || !r || !out_l || !out_r ||
        !(gain > 0.0f && gain <= 4.0f) || !(bpm >= 20.0 && bpm <= 400.0 && rate >= 8000.0 && rate <= 192000.0) ||
        at < 0 || at > INT64_MAX - SC_ROLL_MAX - SC_ROLL_PIECE || (v->history && at != v->next)) {
        sc_roll_forget(v, cmd.serial);
        return;
    }

    if (cmd.serial && cmd.div && cmd.serial != v->serial) {
        const uint32_t period = sc_roll_period(bpm, rate, cmd.div);
        const int64_t first = cmd.start == UINT32_MAX ? at : (int64_t)cmd.start;
        const int64_t late = at - first;
        if (!period || late > v->history || late < -(int64_t)(240.0 * rate / bpm + 1.0)) {
            sc_roll_forget(v, cmd.serial);
            return;
        }
        /* A different pad can replace a held roll without a release event.
         * Bridge from its final contribution; never reuse its captured PCM. */
        v->bridge = v->bridge || v->wet ? SC_ROLL_FADE : 0;
        v->edge[0] = v->last[0];
        v->edge[1] = v->last[1];
        v->serial = cmd.serial;
        v->div = cmd.div;
        v->first = first;
        v->period = period;
        v->phase = late >= period ? (uint32_t)late % period : 0;
        v->copied = v->wet = 0;
        v->seam = period / 8 < SC_ROLL_FADE ? period / 8 : SC_ROLL_FADE;
        v->seam_scale = 1.0f / (float)v->seam;
    }

    const uint32_t w = (uint32_t)at & (SC_ROLL_HISTORY - 1);
    sc_roll_remember(m->recent[0], w, l, n);
    sc_roll_remember(m->recent[1], w, r, n);
    v->next = at + n;
    v->history = v->history + n < SC_ROLL_LATE ? v->history + n : SC_ROLL_LATE;

    /* Once released (including timeout), that serial cannot become wet again. */
    if (!cmd.div || cmd.serial != v->serial || cmd.div != v->div) v->div = 0;
    if (!cmd.div && cmd.serial) v->serial = cmd.serial;
    if (!v->div && !v->wet) v->period = 0;
    if (!v->period && !v->bridge) return;
    if (v->period) sc_roll_record(v, m, n);
    const int64_t repeat = v->first + v->period;
    if (!v->bridge && v->next <= repeat) return; /* waiting, or first pass */

    for (uint32_t i = 0; i < n; i++) {
        float dl = 0.0f, dr = 0.0f;
        if (v->period && at + i >= repeat) {
            const uint32_t j = v->phase;
            if (++v->phase == v->period) v->phase = 0;
            float a, b;
            if (j < v->copied) {
                a = m->loop[0][j];
                b = m->loop[1][j];
            } else {
                const uint32_t p = ((uint32_t)v->first + j) & (SC_ROLL_HISTORY - 1);
                a = m->recent[0][p];
                b = m->recent[1][p];
            }
            /* Land on the exact downbeat without shortening the loop or
             * overwriting it. The same samples repeat at unity indefinitely. */
            const uint32_t left = v->period - j;
            if (left <= v->seam) {
                const float edge = sc_roll_curve((float)(v->seam + 1 - left) * v->seam_scale);
                const uint32_t lead = v->seam - left;
                a += ((v->lead ? m->lead[0][lead] : m->loop[0][0]) - a) * edge;
                b += ((v->lead ? m->lead[1][lead] : m->loop[1][0]) - b) * edge;
            }
            if (!(a >= -16.0f && a <= 16.0f && b >= -16.0f && b <= 16.0f &&
                  l[i] >= -16.0f && l[i] <= 16.0f && r[i] >= -16.0f && r[i] <= 16.0f)) {
                sc_roll_forget(v, cmd.serial);
                return;
            }
            if (v->div) {
                if (v->wet < SC_ROLL_FADE) ++v->wet;
            } else if (!--v->wet) v->period = 0;
            const float g = gain * sc_roll_curve((float)v->wet * (1.0f / SC_ROLL_FADE));
            dl = (a - l[i]) * g;
            dr = (b - r[i]) * g;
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
#endif
