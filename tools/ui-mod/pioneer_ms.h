/* Optional PX delay timing (#162), scaled to runtime FX callback rate (default 48 kHz).
 * Separate state keeps the existing #88 rings and arithmetic unchanged OFF.
 * No allocation, clearing, locks or libm on the audio thread. */
#ifndef SC_PIONEER_MS_H
#define SC_PIONEER_MS_H
#include <stdint.h>
#include <stddef.h>
#include <string.h>
#if defined(__ARM_NEON)
#include <arm_neon.h>
#endif

#define SC_MS_DEFAULT_RATE 48000u
#define SC_MS_RING 196608u /* 4000 ms * 48 + 4608 pitch-window headroom */
#define SC_MS_FADE 960u    /* 20 ms @ 48 kHz */
struct sc_pfx_ms {
    float l[SC_MS_RING], r[SC_MS_RING];
    unsigned pos, valid, fade;
    int mode;
    float delay, next_delay, blend, head, head2, lp_l, lp_r, hp_l, hp_r;
    unsigned ready;
    unsigned rate; /* runtime FX bus rate in Hz (0 => SC_MS_DEFAULT_RATE); kept after ready so prepare preserves it */
};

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

static inline int sc_ms_effect(int mode) { return mode == 1 || mode == 2 || mode == 4 || mode == 9; }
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

/* Polling worker only: fault in the optional ring before publishing it. */
static inline void sc_ms_prepare(struct sc_pfx_ms *s) {
    unsigned zero = 0;
    if (!__atomic_compare_exchange_n(&s->ready, &zero, 1, 0, __ATOMIC_ACQUIRE, __ATOMIC_RELAXED)) return;
    memset(s, 0, offsetof(struct sc_pfx_ms, ready));
    __atomic_store_n(&s->ready, 2, __ATOMIC_RELEASE);
}

/* Branchless IEEE-754 bit-range flush + +-4.0f clamp (0x1e3ce508 = 1e-20f, 0x40800000 = 4.0f, 0x7f61b1e6 = 3e38f). */
static inline float sc_ms_clean(float x) {
    uint32_t bits;
    memcpy(&bits, &x, sizeof bits);
    uint32_t a = bits & 0x7fffffffu;
    if (a < 0x1e3ce508u || a > 0x7f61b1e6u) return 0.0f;
    if (a <= 0x40800000u) return x;
    return (bits & 0x80000000u) ? -4.0f : 4.0f;
}

static inline float sc_ms_sat(float x) {
    float a = x < 0.0f ? -x : x;
#if defined(__ARM_NEON)
    float32x2_t vd = vdup_n_f32(1.0f + a);
    float32x2_t vr = vrecpe_f32(vd);
    vr = vmul_f32(vr, vrecps_f32(vd, vr));
    return x * vget_lane_f32(vr, 0);
#else
    return x / (1.0f + a);
#endif
}

static inline void sc_ms_read_stereo(const struct sc_pfx_ms *s, float delay, float *ol, float *or_) {
    unsigned d = (unsigned)delay;
    if (d > s->valid) { *ol = 0.0f; *or_ = 0.0f; return; }
    unsigned a = s->pos >= d ? s->pos - d : s->pos + SC_MS_RING - d;
    unsigned b = a ? a - 1u : SC_MS_RING - 1u;
    float frac = delay - (float)d;
    if (d + 1u > s->valid) {
        *ol = s->l[a] * (1.0f - frac);
        *or_ = s->r[a] * (1.0f - frac);
    } else {
        float la = s->l[a], ra = s->r[a];
        *ol = la + frac * (s->l[b] - la);
        *or_ = ra + frac * (s->r[b] - ra);
    }
}

static inline float sc_ms_window(float delay, float maximum) {
    return delay * 0.5f < maximum ? delay * 0.5f : maximum;
}

static inline void sc_ms_shift_stereo(const struct sc_pfx_ms *s, float delay, float window, float a,
                                      float *ol, float *or_) {
    float b = a + 0.5f;
    if (b >= 1.0f) b -= 1.0f;
    float weight = 1.0f - 2.0f * (a < 0.5f ? 0.5f - a : a - 0.5f);
    float al, ar, bl, br;
    sc_ms_read_stereo(s, delay - a * window, &al, &ar);
    sc_ms_read_stereo(s, delay - b * window, &bl, &br);
    float wb = 1.0f - weight;
    *ol = weight * al + wb * bl;
    *or_ = weight * ar + wb * br;
}

static inline void sc_ms_tap_stereo(const struct sc_pfx_ms *s, float delay, int mode, float *ol, float *or_) {
    if (mode == 4 || mode == 9) {
        sc_ms_read_stereo(s, delay, ol, or_);
        return;
    }
    if (mode == 1) {
        sc_ms_shift_stereo(s, delay, sc_ms_window(delay, 4096.0f), s->head, ol, or_);
        return;
    }
    float l1, r1, l2, r2;
    sc_ms_shift_stereo(s, delay, sc_ms_window(delay, 3072.0f), s->head, &l1, &r1);
    sc_ms_shift_stereo(s, delay, sc_ms_window(delay, 2048.0f), s->head2, &l2, &r2);
    *ol = 0.5f * (l1 + l2);
    *or_ = 0.5f * (r1 + r2);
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
    unsigned rate = __atomic_load_n(&s->rate, __ATOMIC_RELAXED);
    if (!rate) rate = SC_MS_DEFAULT_RATE;
    const float spms = (float)rate * (1.0f / 1000.0f);
    const float max_delay = (float)(SC_MS_RING - 2u);
    if (s->blend == 0.0f) {
        s->pos = s->valid = s->fade = 0;
        float d0 = (float)sc_ms_clamp(ms) * spms;
        if (d0 > max_delay) d0 = max_delay;
        s->delay = s->next_delay = d0;
        s->head = s->head2 = s->lp_l = s->lp_r = s->hp_l = s->hp_r = 0;
    }
    float target = s->next_delay;
    if (enabled) {
        target = (float)sc_ms_clamp(ms) * spms;
        if (target > max_delay) target = max_delay;
    }
    if (!s->fade && target != s->delay) { s->next_delay = target; s->fade = SC_MS_FADE; }
    float tl, tr;
    sc_ms_tap_stereo(s, s->delay, mode, &tl, &tr);
    const float inv_fade = 1.0f / (float)SC_MS_FADE;
    if (s->fade) {
        float nl2, nr2;
        sc_ms_tap_stereo(s, s->next_delay, mode, &nl2, &nr2);
        float a = (float)(SC_MS_FADE - s->fade) * inv_fade;
        tl += a * (nl2 - tl);
        tr += a * (nr2 - tr);
        if (!--s->fade) s->delay = s->next_delay;
    }
    if (mode != 4 && mode != 9) {
        float window = sc_ms_window(s->delay, mode == 2 ? 3072.0f : 4096.0f);
        s->head += (mode == 2 ? 0.5f : (master ? 0.05f : 0.005f + param * 0.15f)) / window;
        if (s->head >= 1.0f) s->head -= 1.0f;
        if (mode == 2) {
            s->head2 += 1.0f / sc_ms_window(s->delay, 2048.0f);
            if (s->head2 >= 1.0f) s->head2 -= 1.0f;
        }
    }
    if (mode == 4 || mode == 9) {
        float hc = mode == 9 ? (0.08f + param * 0.16f) : 0.06f;
        s->hp_l = sc_ms_clean(s->hp_l + hc * (tl - s->hp_l));
        s->hp_r = sc_ms_clean(s->hp_r + hc * (tr - s->hp_r));
        tl -= s->hp_l; tr -= s->hp_r;
    }
    if (mode != 1) {
        float cutoff = mode == 4 ? 0.28f : (mode == 9 ? 0.72f : 0.40f);
        s->lp_l = sc_ms_clean(s->lp_l + cutoff * (tl - s->lp_l));
        s->lp_r = sc_ms_clean(s->lp_r + cutoff * (tr - s->lp_r));
        tl = s->lp_l; tr = s->lp_r;
    }
    float feedback = master ? (mode == 2 ? 0.65f : 0.68f) : 0.15f + param * 0.70f;
    float fb_l = mode == 4 ? sc_ms_sat(tl * 1.35f) * feedback : sc_ms_sat(tl * feedback);
    float fb_r = mode == 4 ? sc_ms_sat(tr * 1.35f) * feedback : sc_ms_sat(tr * feedback);
    s->l[s->pos] = sc_ms_clean(dl + fb_l);
    s->r[s->pos] = sc_ms_clean(dr + fb_r);
    if (++s->pos == SC_MS_RING) s->pos = 0;
    if (s->valid < SC_MS_RING) ++s->valid;
    s->blend += enabled ? inv_fade : -inv_fade;
    if (s->blend > 1.0f) s->blend = 1.0f;
    if (s->blend < 0.0f) s->blend = 0.0f;
    float gain = mode == 2 ? 0.65f : (mode == 9 ? 0.78f : 0.70f);
    float wet_l = sc_ms_clean((master ? dl : 0.0f) + tl * gain);
    float wet_r = sc_ms_clean((master ? dr : 0.0f) + tr * gain);
    if (s->blend == 1.0f) { *l = wet_l; *r = wet_r; }
    else { *l += s->blend * (wet_l - *l); *r += s->blend * (wet_r - *r); }
}
#endif
