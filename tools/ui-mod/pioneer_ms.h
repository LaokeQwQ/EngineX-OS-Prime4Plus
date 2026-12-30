/* Optional PX delay timing (#162), at Engine's 96 kHz callback rate.
 * Separate state keeps the existing #88 rings and arithmetic unchanged OFF.
 * No allocation, clearing, locks or libm on the audio thread. */
#ifndef SC_PIONEER_MS_H
#define SC_PIONEER_MS_H
#include <stdint.h>
#include <stddef.h>
#include <string.h>
#include "hook_mem.h"

#define SC_MS_LOW_CUT_ECHO 16 /* same ID in the DSP and the Color FX engine */
#define SC_MS_DEFAULT_RATE 48000u
#define SC_MS_RING 393216u /* 4000 ms * 96 + pitch-window headroom */
#define SC_MS_FADE 1920u  /* 20 ms */
#define SC_MS_FIRST 192u  /* the recording of an echo begins with a fade of so many samples: it begins in the middle of a wave, and that edge came back as a click */
struct sc_pfx_ms {
    float *l, *r; /* SC_MS_RING samples each, one block; NULL until sc_ms_prepare. Read only while `ready` is 2 */
    unsigned pos, valid, fade;
    int mode;
    float delay, next_delay, blend, head, head2, lp_l, lp_r, hp_l, hp_r;
    unsigned ready;
    unsigned rate; /* optional FX-bus fallback, not the measured unit rate in samples */
    /* #342, the PX selector only; the audio owner writes them, sc_ms_prepare leaves them. */
    float samples;  /* > 0: the delay itself, in samples of the effect's own rate; 0: `ms` at 96 kHz (master output) */
    int beats;      /* 1: the delay is the deck's beat division: the levels and filters of the classic PX effects */
    unsigned roll_n, roll_len, roll_pos, roll_old_pos, roll_old_len, roll_fade; /* Slip Roll, in l / r */
    int roll_on;
};

#define SC_MS_SLACK 8.0f   /* a beat time that moves by less (0.2 ms: tempo jitter) starts no new crossfade */
#define SC_MS_ROLL_XF 64u
static inline unsigned sc_ms_fx_rate(unsigned rate) {
    if (!rate) return SC_MS_DEFAULT_RATE;
    if (rate > 48000u) rate /= 2u;
    if (rate < 8000u) rate = 8000u;
    if (rate > 48000u) rate = 48000u;
    return rate;
}

static inline void sc_ms_set_rate(struct sc_pfx_ms *s, unsigned rate) {
    if (!s) return;
    __atomic_store_n(&s->rate, sc_ms_fx_rate(rate), __ATOMIC_RELAXED);
}

static inline int sc_ms_effect(int mode) {
    return mode == 1 || mode == 2 || mode == 4 || mode == SC_MS_LOW_CUT_ECHO;
}
static inline unsigned sc_ms_clamp(unsigned ms) { return ms < 10 ? 10 : (ms > 4000 ? 4000 : ms); }

/* Digits only, with overflow rejection; in particular "ms" is never numeric. */
static inline int sc_ms_integer(const char *text, unsigned *value) {
    unsigned n = 0;
    if (!text || strlen(text) > 10 || *text < '0' || *text > '9') return 0;
    do {
        unsigned digit = (unsigned)(*text++ - '0');
        if (n > (UINT32_MAX - digit) / 10u) return 0;
        n = n * 10u + digit;
    } while (*text >= '0' && *text <= '9');
    if (*text) return 0;
    *value = n;
    return 1;
}

struct sc_ms_config { unsigned ms; int enabled; };
static inline int sc_ms_setting(struct sc_ms_config *c, const char *line) {
    line += strspn(line, " \t\r\n\v\f");
    size_t len = strlen(line);
    while (len && strchr(" \t\r\n\v\f", line[len - 1])) --len;
    if (len >= 13 && !memcmp(line, "fx_time_mode=", 13)) {
        c->enabled = len == 15 && !memcmp(line + 13, "ms", 2);
        return 1;
    }
    if (len >= 11 && !memcmp(line, "fx_time_ms=", 11)) {
        char value[11];
        unsigned n;
        size_t digits = len - 11;
        c->ms = 500;
        if (digits > 0 && digits <= 10) {
            memcpy(value, line + 11, digits); value[digits] = 0;
            if (sc_ms_integer(value, &n)) c->ms = sc_ms_clamp(n);
        }
        return 1;
    }
    return 0;
}

/* Polling worker only: take the optional ring (3 MB) and fault it in before publishing it. 0: no memory, the ring stays off. */
static inline int sc_ms_prepare(struct sc_pfx_ms *s) {
    static int said;
    unsigned zero = 0;
    if (!__atomic_compare_exchange_n(&s->ready, &zero, 1, 0, __ATOMIC_ACQUIRE, __ATOMIC_RELAXED)) return 1;
    float *ring = sc_mem_take(2u * SC_MS_RING * sizeof *ring, "the echo time of a PX effect", &said);
    if (!ring) {
        __atomic_store_n(&s->ready, 0, __ATOMIC_RELEASE);
        return 0;
    }
    memset(s, 0, offsetof(struct sc_pfx_ms, ready));
    s->l = ring;
    s->r = ring + SC_MS_RING;
    __atomic_store_n(&s->ready, 2, __ATOMIC_RELEASE);
    return 1;
}

static inline float sc_ms_clean(float x) {
    if (!(x >= -3e38f && x <= 3e38f)) return 0.0f;
    if (x > 4.0f) return 4.0f;
    if (x < -4.0f) return -4.0f;
    return x > -1e-20f && x < 1e-20f ? 0.0f : x;
}
static inline float sc_ms_sat(float x) { return x / (1.0f + (x < 0 ? -x : x)); }
static inline float sc_ms_read(const struct sc_pfx_ms *s, const float *buf, float delay) {
    unsigned d = (unsigned)delay;
    if (d > s->valid) return 0.0f;
    unsigned a = s->pos >= d ? s->pos - d : s->pos + SC_MS_RING - d;
    unsigned b = a ? a - 1 : SC_MS_RING - 1;
    float previous = d + 1 > s->valid ? 0.0f : buf[b];
    return buf[a] + (delay - (float)d) * (previous - buf[a]);
}
static inline float sc_ms_window(float delay, float maximum) {
    return delay * 0.5f < maximum ? delay * 0.5f : maximum;
}
static inline float sc_ms_shift(const struct sc_pfx_ms *s, const float *buf,
                                 float delay, float window, float a) {
    float b = a + 0.5f;
    if (b >= 1.0f) b -= 1.0f;
    float weight = 1.0f - 2.0f * (a < 0.5f ? 0.5f - a : a - 0.5f);
    return weight * sc_ms_read(s, buf, delay - a * window)
        + (1.0f - weight) * sc_ms_read(s, buf, delay - b * window);
}
static inline float sc_ms_tap(const struct sc_pfx_ms *s, const float *buf, float delay, int mode) {
    if (mode == 4 || mode == SC_MS_LOW_CUT_ECHO) return sc_ms_read(s, buf, delay);
    /* The pitch shifter reads up to one window ahead of `delay`, half of it on average: at a time one hears (a beat division, or PX
     * Delay Time in ms) its middle is the echo. */
    const float mid = s->beats || s->samples > 0.0f ? 0.5f : 0.0f;
    float w = sc_ms_window(delay, mode == 1 ? 4096.0f : 3072.0f);
    float a = sc_ms_shift(s, buf, delay + mid * w, w, s->head);
    if (mode == 1) return a;
    w = sc_ms_window(delay, 2048.0f);
    return 0.5f * a + 0.5f * sc_ms_shift(s, buf, delay + mid * w, w, s->head2);
}

/* 1 below 0.80, then a soft knee to 1.0: sc_pfx_soft_clip (pioneer_fx.h includes this file). */
static inline float sc_ms_clip(float x) {
    float a = x < 0.0f ? -x : x;
    if (a <= 0.80f) return x;
    float y = 0.80f + 0.20f * ((a - 0.80f) / (0.20f + (a - 0.80f)));
    return x < 0.0f ? -y : y;
}

/* Slip Roll on the beat (#342). It records what comes in from the first sound on, for as long as the buffer lasts, and
 * plays the first `samples` of it in a loop of exactly that length once they are there; until then the track goes through.
 * A shorter division takes a shorter piece at once, a longer one the longer piece, or the track again until it is recorded.
 * Every change of the read position is a 64-sample crossfade. */
static inline void sc_ms_roll_reset(struct sc_pfx_ms *s) {
    s->roll_n = s->roll_len = s->roll_pos = s->roll_old_pos = s->roll_old_len = s->roll_fade = 0;
    s->roll_on = 0;
}
static inline float sc_ms_roll_at(const float *buf, unsigned pos, unsigned len) {
    if (pos >= SC_MS_ROLL_XF) return buf[pos];
    float a = (float)pos * (1.0f / SC_MS_ROLL_XF); /* the loop's start comes in over what followed its end */
    return a * buf[pos] + (1.0f - a) * buf[len + pos];
}
static inline void sc_ms_roll(struct sc_pfx_ms *s, float dl, float dr, float *l, float *r) {
    dl = sc_ms_clean(dl); dr = sc_ms_clean(dr);
    float mag = (dl < 0.0f ? -dl : dl) + (dr < 0.0f ? -dr : dr);
    if ((s->roll_n || mag > 1.0e-4f) && s->roll_n < SC_MS_RING) { s->l[s->roll_n] = dl; s->r[s->roll_n++] = dr; }
    float want = s->samples;
    if (!(want >= 4.0f * SC_MS_ROLL_XF)) want = 4.0f * SC_MS_ROLL_XF;
    if (want > (float)(SC_MS_RING - SC_MS_ROLL_XF)) want = (float)(SC_MS_RING - SC_MS_ROLL_XF);
    unsigned len = (unsigned)(want + 0.5f);
    int have = s->roll_n >= len + SC_MS_ROLL_XF;
    if (!s->roll_fade) {
        if (!s->roll_on && have) { /* from the track into the loop */
            s->roll_on = 1; s->roll_len = len; s->roll_old_len = 0; s->roll_fade = SC_MS_ROLL_XF;
            s->roll_pos = (s->roll_n - 1) % len; /* in time with the recording, also when it is older than the piece */
        } else if (s->roll_on && len != s->roll_len) {
            unsigned moved = len > s->roll_len ? len - s->roll_len : s->roll_len - len;
            /* A tempo that drifts waits for the end of the loop; another division acts now. */
            if (!have || moved * 16u > s->roll_len || s->roll_pos == 0) {
                s->roll_old_len = s->roll_len; s->roll_old_pos = s->roll_pos; s->roll_fade = SC_MS_ROLL_XF;
                s->roll_on = have;
                if (have) { s->roll_len = len; s->roll_pos %= len; }
            }
        }
    }
    float wl = dl, wr = dr;
    if (s->roll_on) {
        wl = sc_ms_roll_at(s->l, s->roll_pos, s->roll_len); wr = sc_ms_roll_at(s->r, s->roll_pos, s->roll_len);
        if (++s->roll_pos >= s->roll_len) s->roll_pos = 0;
    }
    if (s->roll_fade) {
        float a = (float)s->roll_fade * (1.0f / SC_MS_ROLL_XF), ol = dl, or_ = dr;
        if (s->roll_old_len) {
            ol = sc_ms_roll_at(s->l, s->roll_old_pos, s->roll_old_len); or_ = sc_ms_roll_at(s->r, s->roll_old_pos, s->roll_old_len);
            if (++s->roll_old_pos >= s->roll_old_len) s->roll_old_pos = 0;
        }
        wl += a * (ol - wl); wr += a * (or_ - wr);
        --s->roll_fade;
    }
    *l = wl; *r = wr;
}

/* baseline is wet-only for selector instances, and full output on the master.
 * Turning OFF after ON drains a bounded crossfade; default OFF never writes state. */
static inline void sc_ms_mix(struct sc_pfx_ms *s, float dl, float dr, float *l, float *r,
                             int mode, unsigned ms, float param, int master) {
    int enabled = ms && sc_ms_effect(mode);
    if (__atomic_load_n(&s->ready, __ATOMIC_ACQUIRE) != 2 || (!enabled && s->blend == 0.0f)) return;
    if (enabled) s->mode = mode;
    else mode = s->mode; /* Keep the sounding algorithm until its fade reaches zero. */
    dl = sc_ms_clean(dl); dr = sc_ms_clean(dr);
    *l = sc_ms_clean(*l); *r = sc_ms_clean(*r);
    /* The selector normally supplies the unit's own measured delay. A
     * master with no explicit bus rate retains its original 96 kHz timing. */
    float target = s->samples;
    if (!(target > 0.0f)) {
        unsigned rate = __atomic_load_n(&s->rate, __ATOMIC_RELAXED);
        target = (float)sc_ms_clamp(ms) * (rate ? (float)rate * 0.001f : 96.0f);
    }
    if (!enabled) target = s->next_delay;
    if (s->blend == 0.0f) {
        s->pos = s->valid = s->fade = 0;
        s->delay = s->next_delay = target;
        s->head = s->head2 = s->lp_l = s->lp_r = s->hp_l = s->hp_r = 0;
    }
    const int classic = s->beats && !master;
    const float side = classic && mode == 4 ? 24.0f : 0.0f; /* Dub Echo's right side comes 0.5 ms later */
    float moved = target - s->delay;
    if (!s->fade && moved != 0.0f && (!classic || moved >= SC_MS_SLACK || moved <= -SC_MS_SLACK)) { s->next_delay = target; s->fade = SC_MS_FADE; }
    float tl = sc_ms_tap(s, s->l, s->delay, mode), tr = sc_ms_tap(s, s->r, s->delay + side, mode);
    if (s->fade) {
        float a = (float)(SC_MS_FADE - s->fade) / (float)SC_MS_FADE;
        tl += a * (sc_ms_tap(s, s->l, s->next_delay, mode) - tl);
        tr += a * (sc_ms_tap(s, s->r, s->next_delay + side, mode) - tr);
        if (!--s->fade) s->delay = s->next_delay;
    }
    float window = sc_ms_window(s->delay, mode == 2 ? 3072.0f : 4096.0f);
    s->head += (mode == 2 ? 0.5f : (master ? 0.05f : 0.005f + param * 0.15f)) / window;
    if (s->head >= 1.0f) s->head -= 1.0f;
    s->head2 += 1.0f / sc_ms_window(s->delay, 2048.0f);
    if (s->head2 >= 1.0f) s->head2 -= 1.0f;
    if (mode == 4 || mode == SC_MS_LOW_CUT_ECHO) {
        const float low = mode == SC_MS_LOW_CUT_ECHO ? 0.08f + param * 0.16f : (classic ? 0.014f : 0.06f);
        s->hp_l = sc_ms_clean(s->hp_l + low * (tl - s->hp_l));
        s->hp_r = sc_ms_clean(s->hp_r + low * (tr - s->hp_r));
        tl -= s->hp_l; tr -= s->hp_r;
    }
    if (mode != 1) {
        float cutoff = mode == 4 ? (classic ? 0.62f : 0.28f) : (mode == SC_MS_LOW_CUT_ECHO ? 0.72f : 0.40f);
        s->lp_l = sc_ms_clean(s->lp_l + cutoff * (tl - s->lp_l));
        s->lp_r = sc_ms_clean(s->lp_r + cutoff * (tr - s->lp_r));
        tl = s->lp_l; tr = s->lp_r;
    }
    float feedback = master ? (mode == 2 ? 0.65f : 0.68f) : 0.15f + param * 0.70f;
    float fb_l, fb_r, send = 1.0f;
    if (classic) { /* the formulas of sc_pioneer_fx_planar at its centre (time 0.5) */
        if (mode == 4) {
            /* Its own 0.70 .. 0.86 is a knob one cannot hear: from one repeat at 0 through its value at the deck's 80 % to 0.89. */
            feedback = 0.15f + param * 0.8475f;
            if (feedback > 0.89f) feedback = 0.89f;
            send = 0.92f; tl = sc_ms_clip(tl); tr = sc_ms_clip(tr);
        }
        fb_l = mode == 4 ? tl * feedback : sc_ms_clip(tl * feedback);
        fb_r = mode == 4 ? tr * feedback : sc_ms_clip(tr * feedback);
    } else {
        fb_l = mode == 4 ? sc_ms_sat(tl * 1.35f) * feedback : sc_ms_sat(tl * feedback);
        fb_r = mode == 4 ? sc_ms_sat(tr * 1.35f) * feedback : sc_ms_sat(tr * feedback);
    }
    if (s->valid < SC_MS_FIRST) send *= (float)(s->valid + 1u) * (1.0f / (float)(SC_MS_FIRST + 1u));
    s->l[s->pos] = sc_ms_clean(dl * send + fb_l);
    s->r[s->pos] = sc_ms_clean(dr * send + fb_r);
    if (++s->pos == SC_MS_RING) s->pos = 0;
    if (s->valid < SC_MS_RING) ++s->valid;
    s->blend += enabled ? 1.0f / SC_MS_FADE : -1.0f / SC_MS_FADE;
    if (s->blend > 1.0f) s->blend = 1.0f;
    if (s->blend < 0.0f) s->blend = 0.0f;
    float gain = mode == 2 ? 0.65f : (mode == SC_MS_LOW_CUT_ECHO ? 0.78f : 0.70f);
    float wet_l, wet_r;
    if (classic) { /* Dub Echo puts out the track and the echo (sc_pfx_replaces_dry): here the part it adds to the track */
        wet_l = mode == 4 ? sc_ms_clip(dl + tl * 0.48f) - dl : sc_ms_clip(tl);
        wet_r = mode == 4 ? sc_ms_clip(dr + tr * 0.48f) - dr : sc_ms_clip(tr);
    } else {
        wet_l = sc_ms_clean((master ? dl : 0.0f) + tl * gain);
        wet_r = sc_ms_clean((master ? dr : 0.0f) + tr * gain);
    }
    if (s->blend == 1.0f) { *l = wet_l; *r = wet_r; }
    else { *l += s->blend * (wet_l - *l); *r += s->blend * (wet_r - *r); }
}
#endif
