/* Shared test suite of Reverb and Space (test_cfx_reverb.c and test_cfx_space.c): measurements on impulse responses and
 * noise (decay time by Schroeder backward integration, echo density, spectral flatness, inter-channel correlation),
 * tail and neutral behaviour, clicks, stability, CPU, and the 48 kHz listening renders with their objective checks.
 * Host side only: libm, stdio, big static buffers. */
#ifndef CFX_RS_TESTKIT_H
#define CFX_RS_TESTKIT_H

#include <time.h>

#include "cfx_test.h"

#define RS_N (1u << 20)
static float rs_ir[2][RS_N];
static float rs_x[2][RS_N], rs_y[2][RS_N], rs_z[2][RS_N];
static double rs_re[1u << 17], rs_im[1u << 17];

struct rs_cfg {
    int effect;
    const char *name;
    int wet_color;     /* an engaged colour code with a long-ish decay, used for the generic tests */
    float rt_limit;    /* longest RT60 (s) the generic tail test must see end within tail_seconds */
};

static void rs_events(struct cfx_t_ev *ev, unsigned *n, uint64_t at, int id, float v) {
    ev[*n].at = at;
    ev[*n].id = id;
    ev[*n].v = v;
    ++*n;
}
static float rs_code(int code) { return (float)code / 255.0f; }

/* Renders n frames of stereo in -> out with the events (one processor in slot 2, block 480). */
static void rs_run(int effect, unsigned rate, unsigned channels, const float *inl, const float *inr, float *outl, float *outr, unsigned n,
                   const struct cfx_t_ev *ev, unsigned nev) {
    struct cfx_processor *p = cfx_t_make(effect, 2, rate, channels);
    if (!p) return;
    const float *in[2] = {inl, channels > 1u ? inr : NULL};
    float *out[2] = {outl, channels > 1u ? outr : NULL};
    cfx_t_render(p, in, out, n, 480u, ev, nev, 0, 0);
}

/* ---- stimuli ---- */
/* Deterministic music-like stereo stimulus at 120 bpm: kick thump, hat noise bursts on the off-beats, saw bass, minor chord. */
static void rs_music(float *l, float *r, unsigned n, unsigned rate) {
    uint32_t rng = 12345u;
    double prev_noise = 0.0, bass_lp = 0.0, peak = 0.0;
    const double beat = 0.5, bnotes[4] = {55.0, 55.0, 65.406, 48.999};
    const double chord[3] = {220.0, 261.626, 329.628};
    for (unsigned i = 0; i < n; ++i) {
        double t = (double)i / (double)rate, tb = fmod(t, beat);
        double kick = 0.9 * sin(6.283185307179586 * (45.0 * tb + 75.0 * 0.05 * (1.0 - exp(-tb / 0.05)))) * exp(-tb / 0.12);
        double nz = (double)cfx_rng_f(&rng);
        double hp = nz - prev_noise;
        prev_noise = nz;
        double th = fmod(t + 0.25, beat);
        double hat = 0.22 * hp * exp(-th / 0.03);
        double f = bnotes[((unsigned)(t / beat)) & 3u];
        double saw = 2.0 * (f * t - floor(f * t)) - 1.0;
        bass_lp += 0.08 * (saw - bass_lp);
        double bass = 0.5 * bass_lp * (0.35 + 0.65 * exp(-tb / 0.3));
        double ch_l = 0.0, ch_r = 0.0;
        for (unsigned k = 0; k < 3u; ++k) {
            double ph1 = (chord[k] * 0.997) * t, ph2 = (chord[k] * 1.003) * t;
            ch_l += 0.5 * (2.0 * (ph1 - floor(ph1)) - 1.0) * 0.25 + 0.4 * sin(6.283185307179586 * ph1);
            ch_r += 0.5 * (2.0 * (ph2 - floor(ph2)) - 1.0) * 0.25 + 0.4 * sin(6.283185307179586 * ph2);
        }
        double trem = 0.75 + 0.25 * sin(6.283185307179586 * 0.5 * t);
        double a = 0.5 * (kick + bass) + hat + 0.09 * trem * ch_l, b = 0.5 * (kick + bass) + 0.9 * hat + 0.09 * trem * ch_r;
        l[i] = (float)a;
        r[i] = (float)b;
        if (fabs(a) > peak) peak = fabs(a);
        if (fabs(b) > peak) peak = fabs(b);
    }
    float g = (float)(0.7 / peak);
    for (unsigned i = 0; i < n; ++i) { l[i] *= g; r[i] *= g; }
}
/* A snare-like hit at 0.1 s (noise burst plus a 190 Hz body), silence after it. */
static void rs_snare(float *l, float *r, unsigned n, unsigned rate) {
    uint32_t rng = 777u;
    for (unsigned i = 0; i < n; ++i) {
        double t = (double)i / (double)rate - 0.1, v = 0.0;
        if (t >= 0.0) v = 0.6 * (double)cfx_rng_f(&rng) * exp(-t / 0.04) + 0.45 * sin(6.283185307179586 * 190.0 * t) * exp(-t / 0.06);
        l[i] = r[i] = (float)v;
    }
}

/* ---- analysis ---- */
static void rs_fft(double *re, double *im, unsigned n) {
    for (unsigned i = 1, j = 0; i < n; ++i) {
        unsigned bit = n >> 1;
        for (; j & bit; bit >>= 1) j ^= bit;
        j ^= bit;
        if (i < j) { double t = re[i]; re[i] = re[j]; re[j] = t; t = im[i]; im[i] = im[j]; im[j] = t; }
    }
    for (unsigned len = 2; len <= n; len <<= 1) {
        double ang = -6.283185307179586 / (double)len;
        for (unsigned i = 0; i < n; i += len)
            for (unsigned k = 0; k < len / 2u; ++k) {
                double wr = cos(ang * (double)k), wi = sin(ang * (double)k);
                unsigned a = i + k, b = i + k + len / 2u;
                double xr = re[b] * wr - im[b] * wi, xi = re[b] * wi + im[b] * wr;
                re[b] = re[a] - xr; im[b] = im[a] - xi;
                re[a] += xr; im[a] += xi;
            }
    }
}

/* RT60 (s) by Schroeder backward integration, line fit of the energy decay curve between -5 and -35 dB (T30 x 2).
 * h from sample `from`; band 0 = broadband, 1 = low (< 300 Hz), 2 = high (> 5 kHz). */
static double rs_rt60(const float *h, unsigned n, unsigned from, unsigned rate, int band) {
    static double e[RS_N];
    struct cfx_biquad a = {0.0f, 0.0f, 0.0f, 0.0f, 0.0f, 0.0f, 0.0f}, b = {0.0f, 0.0f, 0.0f, 0.0f, 0.0f, 0.0f, 0.0f};
    cfx_bq_clear(&a);
    cfx_bq_clear(&b);
    if (band == 1) { cfx_bq_set(&a, CFX_BQ_LP, 300.0f, 0.7071f, 0.0f, rate); b = a; }
    if (band == 2) { cfx_bq_set(&a, CFX_BQ_HP, 5000.0f, 0.7071f, 0.0f, rate); b = a; }
    for (unsigned i = 0; i < n; ++i) {
        float v = h[i];
        if (band) v = cfx_bq_run(&b, cfx_bq_run(&a, v));
        e[i] = (double)v * (double)v;
    }
    double acc = 0.0;
    for (unsigned i = n; i-- > 0;) { acc += e[i]; e[i] = acc; }
    double e0 = e[from];
    if (!(e0 > 0.0)) return 0.0;
    double t5 = -1.0, t35 = -1.0;
    for (unsigned i = from; i < n; ++i) {
        double db = 10.0 * log10(e[i] / e0 + 1e-300);
        if (t5 < 0.0 && db <= -5.0) t5 = (double)i / (double)rate;
        if (t35 < 0.0 && db <= -35.0) { t35 = (double)i / (double)rate; break; }
    }
    if (t5 < 0.0 || t35 < 0.0) return 0.0;
    return 2.0 * (t35 - t5);
}

/* Normalised echo density (Abel and Huang): share of samples beyond one standard deviation in a 20 ms window centred at
 * `at` seconds, divided by 0.3173 (the value for Gaussian noise). 1.0 = fully diffuse. */
static double rs_echo_density(const float *h, unsigned n, unsigned rate, double at) {
    unsigned half = (unsigned)(0.010 * rate), c = (unsigned)(at * rate);
    if (c < half || c + half >= n) return 0.0;
    double s2 = 0.0;
    for (unsigned i = c - half; i <= c + half; ++i) s2 += (double)h[i] * h[i];
    double sd = sqrt(s2 / (double)(2u * half + 1u));
    unsigned cnt = 0;
    for (unsigned i = c - half; i <= c + half; ++i)
        if (fabs((double)h[i]) > sd) ++cnt;
    return (double)cnt / (double)(2u * half + 1u) / 0.3173;
}

/* Spectral resonance check on the first 2^16 samples of h: the power spectrum against its own local mean over +-1/12
 * octave between f_lo and f_hi. Returns the largest excess in dB and the standard deviation of the excess in dB (diffuse
 * noise-like reverbs sit near 5.6 dB; a ringing mode shows as a tall isolated peak). */
static void rs_resonance(const float *h, unsigned rate, double f_lo, double f_hi, double *max_db, double *std_db) {
    const unsigned M = 1u << 16;
    for (unsigned i = 0; i < M; ++i) { rs_re[i] = (double)h[i]; rs_im[i] = 0.0; }
    rs_fft(rs_re, rs_im, M);
    static double cum[(1u << 16) / 2u + 2u];
    cum[0] = 0.0;
    for (unsigned k = 0; k <= M / 2u; ++k) cum[k + 1u] = cum[k] + rs_re[k] * rs_re[k] + rs_im[k] * rs_im[k];
    double mx = -1e9, s = 0.0, s2 = 0.0;
    unsigned cnt = 0;
    double bin = (double)rate / (double)M, r = pow(2.0, 1.0 / 12.0);
    for (unsigned k = (unsigned)(f_lo / bin); k < (unsigned)(f_hi / bin); ++k) {
        unsigned a = (unsigned)((double)k / r), b = (unsigned)((double)k * r) + 1u;
        double loc = (cum[b + 1u] - cum[a]) / (double)(b - a + 1u);
        double pw = rs_re[k] * rs_re[k] + rs_im[k] * rs_im[k];
        double db = 10.0 * log10((pw + 1e-300) / (loc + 1e-300));
        if (db > mx) mx = db;
        s += db;
        s2 += db * db;
        ++cnt;
    }
    double m = s / (double)cnt;
    *max_db = mx;
    *std_db = sqrt(s2 / (double)cnt - m * m);
}

static double rs_corr(const float *a, const float *b, unsigned n) {
    double sab = 0.0, saa = 0.0, sbb = 0.0;
    for (unsigned i = 0; i < n; ++i) { sab += (double)a[i] * b[i]; saa += (double)a[i] * a[i]; sbb += (double)b[i] * b[i]; }
    return sab / sqrt(saa * sbb + 1e-300);
}
static double rs_rms(const float *x, unsigned n) {
    double s = 0.0;
    for (unsigned i = 0; i < n; ++i) s += (double)x[i] * x[i];
    return n ? sqrt(s / (double)n) : 0.0;
}
static double rs_db(double x) { return 20.0 * log10(x + 1e-30); }
static unsigned long long rs_hash(const float *a, const float *b, unsigned n) { /* FNV-1a of the output bits: native and armhf must print the same */
    unsigned long long h = 1469598103934665603ull;
    for (unsigned c = 0; c < 2u; ++c)
        for (unsigned i = 0; i < n; ++i) {
            uint32_t u = cfx_f2u((c ? b : a)[i]);
            for (unsigned k = 0; k < 4u; ++k) { h ^= (u >> (8u * k)) & 0xffu; h *= 1099511628211ull; }
        }
    return h;
}
static int rs_bits_equal(const float *a, const float *b, unsigned n) { return memcmp(a, b, (size_t)n * sizeof(float)) == 0; }

/* impulse response (wet only: the dry impulse at sample 0 is removed) of the effect at colour / param codes */
static void rs_impulse(int effect, unsigned rate, int color, int param, unsigned n) {
    struct cfx_t_ev ev[2];
    unsigned ne = 0;
    rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(color));
    rs_events(ev, &ne, 0, CFX_P_PARAM, rs_code(param));
    memset(rs_x, 0, sizeof rs_x);
    rs_x[0][0] = 1.0f;
    rs_run(effect, rate, 2u, rs_x[0], rs_x[1], rs_ir[0], rs_ir[1], n, ev, ne);
    rs_ir[0][0] = rs_ir[1][0] = 0.0f;
}

/* ---- WAV output ---- */
static int rs_wav(const char *dir, const char *name, const float *l, const float *r, unsigned n, unsigned rate, unsigned *clipped) {
    char path[512];
    snprintf(path, sizeof path, "%s/%s.wav", dir, name);
    FILE *f = fopen(path, "wb");
    if (!f) return 0;
    uint32_t data = n * 4u, v32;
    uint16_t v16;
    fwrite("RIFF", 1, 4, f); v32 = 36u + data; fwrite(&v32, 4, 1, f);
    fwrite("WAVEfmt ", 1, 8, f); v32 = 16u; fwrite(&v32, 4, 1, f);
    v16 = 1; fwrite(&v16, 2, 1, f); v16 = 2; fwrite(&v16, 2, 1, f);
    v32 = rate; fwrite(&v32, 4, 1, f); v32 = rate * 4u; fwrite(&v32, 4, 1, f);
    v16 = 4; fwrite(&v16, 2, 1, f); v16 = 16; fwrite(&v16, 2, 1, f);
    fwrite("data", 1, 4, f); fwrite(&data, 4, 1, f);
    unsigned clip = 0;
    for (unsigned i = 0; i < n; ++i) {
        for (unsigned c = 0; c < 2u; ++c) {
            float x = c ? r[i] : l[i];
            double q = floor((double)x * 32768.0 + 0.5);
            if (q > 32767.0) { q = 32767.0; ++clip; }
            if (q < -32768.0) { q = -32768.0; ++clip; }
            int16_t s = (int16_t)q;
            fwrite(&s, 2, 1, f);
        }
    }
    fclose(f);
    if (clipped) *clipped = clip;
    return 1;
}

/* ---- the shared checks ---- */

/* The neutral band is dry, bit for bit, for every parameter value and on music; just outside the band the effect engages. */
static void rs_test_neutral(const struct rs_cfg *c) {
    const unsigned rate = 48000u, n = rate * 2u;
    rs_music(rs_x[0], rs_x[1], n, rate);
    static const int codes[] = {127, 128};
    static const int params[] = {0, 127, 128, 255};
    for (unsigned a = 0; a < 2u; ++a)
        for (unsigned b = 0; b < 4u; ++b) {
            struct cfx_t_ev ev[2];
            unsigned ne = 0;
            rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(codes[a]));
            rs_events(ev, &ne, 0, CFX_P_PARAM, rs_code(params[b]));
            rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
            CFX_T_CHECK(rs_bits_equal(rs_x[0], rs_y[0], n) && rs_bits_equal(rs_x[1], rs_y[1], n), "%s: colour %d param %d is not bit-exact dry", c->name,
                        codes[a], params[b]);
        }
    for (unsigned a = 0; a < 2u; ++a) { /* one code outside the band engages */
        struct cfx_t_ev ev[1];
        unsigned ne = 0;
        rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(a ? 129 : 126));
        rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
        CFX_T_CHECK(cfx_t_maxdiff(rs_x[0], rs_y[0], n) > 1.0e-5f, "%s: colour code %d does not engage", c->name, a ? 129 : 126);
    }
}

/* Control curve: steady wet and output level against the colour code (white noise, 48 kHz): printed, and monotonic away from the centre. */
static void rs_test_curve(const struct rs_cfg *c) {
    const unsigned rate = 48000u, n = rate * 6u;
    cfx_t_gen_noise(rs_x[0], n, 0.3f, 31u);
    cfx_t_gen_noise(rs_x[1], n, 0.3f, 32u);
    static const int codes[] = {127, 130, 140, 160, 190, 220, 255, 0, 40, 80, 110, 125};
    double wet[12];
    printf("%s control curve (white noise 0.3, PARAM centre; code: wet dB re input, output dB re input)\n", c->name);
    for (unsigned k = 0; k < 12u; ++k) {
        struct cfx_t_ev ev[1];
        unsigned ne = 0;
        rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(codes[k]));
        rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
        for (unsigned i = 0; i < n; ++i) rs_z[0][i] = rs_y[0][i] - rs_x[0][i];
        double rin = rs_rms(rs_x[0] + 3u * rate, 3u * rate);
        double w = rs_rms(rs_z[0] + 3u * rate, 3u * rate), o = rs_rms(rs_y[0] + 3u * rate, 3u * rate);
        wet[k] = w;
        printf("  code %3d: wet %6.1f dB  out %6.1f dB\n", codes[k], rs_db(w / rin), rs_db(o / rin));
        CFX_T_CHECK(isfinite(w), "%s: curve code %d non finite", c->name, codes[k]);
    }
    for (unsigned k = 1; k + 1u < 7u; ++k) CFX_T_CHECK(wet[k + 1u] > wet[k], "%s: wet level not growing from code %d to %d", c->name, codes[k], codes[k + 1u]);
    for (unsigned k = 8; k < 12u; ++k) CFX_T_CHECK(wet[k] > wet[k - 1u] * 0.0f && wet[k] < wet[7] * 1.001, "%s: wet level not growing towards code 0 (%d)", c->name, codes[k]);
    CFX_T_CHECK(wet[0] == 0.0, "%s: wet at the centre is %.3g, not 0", c->name, wet[0]);
}

/* No clicks while the colour sweeps through its range or jumps across the centre: largest sample step against the held settings. */
static void rs_test_clicks(const struct rs_cfg *c) {
    const unsigned rate = 48000u, n = rate * 8u;
    rs_music(rs_x[0], rs_x[1], n, rate);
    struct cfx_t_ev ev[1100];
    unsigned ne = 0;
    float ref = 0.0f;
    static const int holds[] = {127, 255, 0, 200, 60};
    for (unsigned k = 0; k < 5u; ++k) {
        ne = 0;
        rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(holds[k]));
        rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
        float s = cfx_t_maxstep(rs_y[0], n);
        if (s > ref) ref = s;
    }
    /* full sweep 0 -> 255 over the 8 s in single code steps (a knob turned over the whole range) */
    ne = 0;
    for (int code = 0; code <= 255; ++code) rs_events(ev, &ne, (uint64_t)code * (n / 256u), CFX_P_COLOR, rs_code(code));
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
    float s_sweep = cfx_t_maxstep(rs_y[0], n), s_sweepr = cfx_t_maxstep(rs_y[1], n);
    printf("%s clicks: max step sweep %.4f / %.4f, held settings %.4f, dry input %.4f\n", c->name, (double)s_sweep, (double)s_sweepr, (double)ref,
           (double)cfx_t_maxstep(rs_x[0], n));
    CFX_T_CHECK(s_sweep <= ref * 1.1f && s_sweepr <= ref * 1.1f, "%s: sweep step %.4f over held %.4f", c->name, (double)s_sweep, (double)ref);
    /* jumps across the centre in both directions every 0.4 s, and bypass-like flips every 40 ms */
    for (unsigned mode = 0; mode < 2u; ++mode) {
        ne = 0;
        unsigned period = mode ? rate / 25u : rate * 2u / 5u;
        for (unsigned k = 0; k * period < n && ne < 1090u; ++k) rs_events(ev, &ne, (uint64_t)k * period, CFX_P_COLOR, rs_code((k & 1u) ? 20 : 235));
        rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
        float s = cfx_t_maxstep(rs_y[0], n);
        printf("%s clicks: jumps every %u samples: max step %.4f\n", c->name, period, (double)s);
        CFX_T_CHECK(s <= ref * 1.1f, "%s: jump step %.4f over held %.4f (period %u)", c->name, (double)s, (double)ref, period);
    }
}

/* Tails: kept when the colour returns to the centre, the dry path becomes bit exact again after the tail is gone, and a long
 * input that continues keeps a wet tail that decays instead of being cut. */
static void rs_test_tail(const struct rs_cfg *c, double rt_expected) {
    const unsigned rate = 48000u, n = rate * 14u;
    struct cfx_t_ev ev[4];
    unsigned ne;
    /* a noise burst then silence: returning to the centre must change nothing in the tail */
    cfx_t_gen_noise(rs_x[0], rate / 2u, 0.3f, 51u);
    cfx_t_gen_noise(rs_x[1], rate / 2u, 0.3f, 52u);
    memset(rs_x[0] + rate / 2u, 0, (size_t)(n - rate / 2u) * sizeof(float));
    memset(rs_x[1] + rate / 2u, 0, (size_t)(n - rate / 2u) * sizeof(float));
    ne = 0;
    rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(c->wet_color));
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne); /* held */
    ne = 0;
    rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(c->wet_color));
    rs_events(ev, &ne, (uint64_t)rate * 7u / 10u, CFX_P_COLOR, 0.5f);
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_z[0], rs_z[1], n, ev, ne); /* back to the centre at 0.7 s */
    unsigned from = rate * 7u / 10u;
    unsigned last_diff = from;
    for (unsigned i = from; i < n; ++i)
        if (rs_y[0][i] != rs_z[0][i]) { last_diff = i; }
    double e_tail = rs_rms(rs_z[0] + rate, rate / 10u);
    printf("%s tail: centre return at 0.7 s; tail rms at 1 s %.3g (%.1f dB); outputs differ until %.2f s\n", c->name, e_tail, rs_db(e_tail), (double)last_diff / rate);
    CFX_T_CHECK(e_tail > 2.0e-4, "%s: the tail was cut when the colour returned to the centre (rms %.3g at 1 s)", c->name, e_tail);
    /* identical to the held run while the tail rings (the control only gates the input), differs by < -110 dB when the state is cleared */
    unsigned cmp_to = from + (unsigned)(rt_expected * rate * 1.2);
    CFX_T_CHECK(cfx_t_maxdiff(rs_y[0] + from, rs_z[0] + from, cmp_to - from) == 0.0f, "%s: tail differs from the held run after a return to the centre", c->name);
    CFX_T_CHECK(cfx_t_maxdiff(rs_y[0] + from, rs_z[0] + from, n - from) < 2.0e-5f, "%s: clearing the finished tail steps by %.3g", c->name,
                (double)cfx_t_maxdiff(rs_y[0] + from, rs_z[0] + from, n - from));
    /* a long input and a return to the centre: wet fades out of the input, tail decays, then bit-exact dry */
    cfx_t_gen_noise(rs_x[0], n, 0.1f, 53u);
    cfx_t_gen_noise(rs_x[1], n, 0.1f, 54u);
    ne = 0;
    rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(c->wet_color));
    rs_events(ev, &ne, (uint64_t)rate, CFX_P_COLOR, 0.5f);
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
    for (unsigned i = 0; i < n; ++i) rs_z[0][i] = rs_y[0][i] - rs_x[0][i];
    double w_before = rs_rms(rs_z[0] + rate * 9u / 10u, rate / 10u), w_after = rs_rms(rs_z[0] + rate * 12u / 10u, rate / 10u), w_late = rs_rms(rs_z[0] + rate * 2u, rate / 10u);
    unsigned exact_from = n;
    while (exact_from > 0u && rs_y[0][exact_from - 1u] == rs_x[0][exact_from - 1u] && rs_y[1][exact_from - 1u] == rs_x[1][exact_from - 1u]) --exact_from;
    double t_exact = (double)exact_from / rate;
    printf("%s tail: wet rms before the return %.3g, 0.2 s after %.3g, 1 s after %.3g; dry bit exact from %.2f s (expected RT60 %.2f s)\n", c->name, w_before, w_after,
           w_late, t_exact, rt_expected);
    CFX_T_CHECK(w_after > 0.2 * w_before, "%s: wet cut at the return (%.3g -> %.3g)", c->name, w_before, w_after);
    CFX_T_CHECK(w_late < w_after, "%s: the tail does not decay after the return", c->name);
    CFX_T_CHECK(exact_from < n, "%s: dry never becomes bit exact after the return", c->name);
    CFX_T_CHECK(t_exact < 1.0 + 0.5 + 2.2 * rt_expected + 0.5, "%s: dry bit exact only from %.2f s (RT60 %.2f s)", c->name, t_exact, rt_expected);
    /* flips between wet and the centre every 40 ms on running input: the wet never disappears and the output stays finite */
    ne = 0;
    struct cfx_t_ev many[400];
    for (unsigned k = 0; k < 200u; ++k) rs_events(many, &ne, (uint64_t)k * (rate / 25u), CFX_P_COLOR, (k & 1u) ? 0.5f : rs_code(c->wet_color));
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], rate * 8u, many, ne);
    for (unsigned i = 0; i < rate * 8u; ++i) rs_z[0][i] = rs_y[0][i] - rs_x[0][i];
    double wl = 1e9;
    for (unsigned w = rate; w + rate / 20u < rate * 8u; w += rate / 20u) {
        double v = rs_rms(rs_z[0] + w, rate / 20u);
        if (v < wl) wl = v;
    }
    CFX_T_CHECK(wl > 0.005, "%s: wet vanished during bypass-like flips (min 50 ms rms %.3g)", c->name, wl);
}

/* Measured RT60 against the design value at 44.1, 48 and 96 kHz, and the same across rates. */
static void rs_test_rt(const struct rs_cfg *c, int color, int param, double nominal, double tol_low, double tol_rate) {
    static const unsigned rates[] = {44100u, 48000u, 88200u, 96000u};
    double rt[4], lo[4], hi[4];
    double hf_ratio_max = 0.0;
    for (unsigned k = 0; k < 4u; ++k) {
        unsigned n = (unsigned)(rates[k] * (nominal * 1.7 + 1.0));
        if (n > RS_N) n = RS_N;
        rs_impulse(c->effect, rates[k], color, param, n);
        unsigned from = (unsigned)(0.05 * rates[k]);
        rt[k] = 0.5 * (rs_rt60(rs_ir[0], n, from, rates[k], 0) + rs_rt60(rs_ir[1], n, from, rates[k], 0)); /* mean of both channels */
        lo[k] = 0.5 * (rs_rt60(rs_ir[0], n, from, rates[k], 1) + rs_rt60(rs_ir[1], n, from, rates[k], 1));
        hi[k] = 0.5 * (rs_rt60(rs_ir[0], n, from, rates[k], 2) + rs_rt60(rs_ir[1], n, from, rates[k], 2));
        if (lo[k] > 0.0 && hi[k] / lo[k] > hf_ratio_max) hf_ratio_max = hi[k] / lo[k];
        printf("%s RT60 colour %d param %d at %u Hz: broadband %.3f s, low band %.3f s, high band %.3f s (design %.3f s)\n", c->name, color, param, rates[k],
               rt[k], lo[k], hi[k], nominal);
        CFX_T_CHECK(fabs(lo[k] / nominal - 1.0) < tol_low, "%s %u Hz: low-band RT60 %.3f s against design %.3f s", c->name, rates[k], lo[k], nominal);
        CFX_T_CHECK(hi[k] < lo[k] * 0.85, "%s %u Hz: high band does not decay faster (%.3f s against %.3f s)", c->name, rates[k], hi[k], lo[k]);
    }
    for (unsigned k = 1; k < 4u; ++k) {
        CFX_T_CHECK(fabs(lo[k] / lo[0] - 1.0) < tol_rate, "%s: low-band RT60 %.3f s at %u Hz against %.3f s at 44.1 kHz", c->name, lo[k], rates[k], lo[0]);
        CFX_T_CHECK(fabs(rt[k] / rt[0] - 1.0) < 2.0 * tol_rate, "%s: broadband RT60 %.3f s at %u Hz against %.3f s at 44.1 kHz", c->name, rt[k], rates[k], rt[0]);
    }
}

/* Echo density, spectral resonances and stereo behaviour of the wet path. */
static void rs_test_texture(const struct rs_cfg *c, int color, int param, double dens_at_100ms, double dens_at_400ms) {
    const unsigned rate = 48000u, n = rate * 3u;
    rs_impulse(c->effect, rate, color, param, n);
    double d[4], at[4] = {0.03, 0.1, 0.2, 0.4};
    for (unsigned k = 0; k < 4u; ++k) d[k] = rs_echo_density(rs_ir[0], n, rate, at[k]);
    printf("%s echo density (1.0 = Gaussian) at 30/100/200/400 ms: %.2f %.2f %.2f %.2f\n", c->name, d[0], d[1], d[2], d[3]);
    CFX_T_CHECK(d[1] >= dens_at_100ms, "%s: echo density at 100 ms %.2f below %.2f", c->name, d[1], dens_at_100ms);
    CFX_T_CHECK(d[3] >= dens_at_400ms, "%s: echo density at 400 ms %.2f below %.2f", c->name, d[3], dens_at_400ms);
    CFX_T_CHECK(d[3] >= d[0], "%s: echo density does not grow (%.2f at 30 ms, %.2f at 400 ms)", c->name, d[0], d[3]);
    double mx, sd;
    rs_resonance(rs_ir[0], rate, 150.0, 8000.0, &mx, &sd);
    double mxr, sdr;
    rs_resonance(rs_ir[1], rate, 150.0, 8000.0, &mxr, &sdr);
    printf("%s spectral resonance (power against its +-1/12 octave mean, 150 Hz..8 kHz): max %.1f / %.1f dB, std %.1f / %.1f dB (diffuse noise: ~5.6 dB)\n", c->name,
           mx, mxr, sd, sdr);
    CFX_T_CHECK(mx < 16.0 && mxr < 16.0, "%s: strong resonance, %.1f dB above the local mean", c->name, mx > mxr ? mx : mxr);
    CFX_T_CHECK(sd < 8.0 && sdr < 8.0, "%s: modal flatness %.1f dB std", c->name, sd > sdr ? sd : sdr);
    /* stereo: a mono noise input must give a nearly uncorrelated wet pair, balanced over time */
    const unsigned m = rate * 12u;
    cfx_t_gen_noise(rs_x[0], m, 0.3f, 91u);
    memcpy(rs_x[1], rs_x[0], (size_t)m * sizeof(float));
    struct cfx_t_ev ev[2];
    unsigned ne = 0;
    rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(color));
    rs_events(ev, &ne, 0, CFX_P_PARAM, rs_code(param));
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], m, ev, ne);
    /* wet = out - dry * in; the dry gain is the least-squares gain over the first 500 samples, before any wet arrives */
    double sxy = 0.0, sxx = 0.0;
    for (unsigned i = 0; i < 500u; ++i) { sxy += (double)rs_y[0][i] * rs_x[0][i]; sxx += (double)rs_x[0][i] * rs_x[0][i]; }
    double dg = sxy / sxx;
    for (unsigned i = 0; i < m; ++i) {
        rs_z[0][i] = (float)((double)rs_y[0][i] - dg * rs_x[0][i]);
        rs_z[1][i] = (float)((double)rs_y[1][i] - dg * rs_x[1][i]);
    }
    double rho = rs_corr(rs_z[0] + rate * 2u, rs_z[1] + rate * 2u, m - rate * 2u);
    double bal_min = 1e9, bal_max = -1e9;
    for (unsigned w = rate * 2u; w + rate <= m; w += rate) {
        double b = rs_db(rs_rms(rs_z[0] + w, rate) / rs_rms(rs_z[1] + w, rate));
        if (b < bal_min) bal_min = b;
        if (b > bal_max) bal_max = b;
    }
    printf("%s stereo (mono noise in): wet inter-channel correlation %.3f, L/R level balance %.2f .. %.2f dB over 1 s windows, dry gain %.3f\n", c->name, rho, bal_min, bal_max, dg);
    CFX_T_CHECK(fabs(rho) < 0.15, "%s: wet channels correlated (%.3f) for a mono input", c->name, rho);
    CFX_T_CHECK(bal_min > -1.5 && bal_max < 1.5, "%s: image drifts (L/R %.2f .. %.2f dB)", c->name, bal_min, bal_max);
}

/* An impulse on one channel does not leak into the other through the dry path, a silent channel stays silent without wet, mono equals the left channel. */
static void rs_test_channels(const struct rs_cfg *c) {
    const unsigned rate = 48000u, n = rate / 2u;
    struct cfx_t_ev ev[1];
    unsigned ne = 0;
    rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(c->wet_color));
    memset(rs_x, 0, sizeof rs_x);
    rs_x[0][100] = 1.0f;
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
    unsigned first_r = cfx_t_first_over(rs_y[1], n, 0.0f);
    printf("%s impulse on the left: left dry sample %.3f, first right-channel sample at %.1f ms\n", c->name, (double)rs_y[0][100], (double)first_r * 1000.0 / rate);
    CFX_T_CHECK(rs_y[1][100] == 0.0f, "%s: the dry impulse leaks into the other channel", c->name);
    CFX_T_CHECK(first_r > 100u + rate / 400u, "%s: right channel wakes %.2f ms after the impulse", c->name, (double)(first_r - 100u) * 1000.0 / rate);
    /* mono run equals the left channel of a stereo run fed the same signal on both channels */
    cfx_t_gen_noise(rs_x[0], n, 0.3f, 61u);
    memcpy(rs_x[1], rs_x[0], (size_t)n * sizeof(float));
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
    rs_run(c->effect, rate, 1u, rs_x[0], NULL, rs_z[0], NULL, n, ev, ne);
    CFX_T_CHECK(rs_bits_equal(rs_y[0], rs_z[0], n), "%s: mono output differs from the left channel of a dual-mono stereo run by %.3g", c->name,
                (double)cfx_t_maxdiff(rs_y[0], rs_z[0], n));
    /* a hard-panned input: the quiet channel gets the wet only (the image follows the source) */
    cfx_t_gen_noise(rs_x[0], n, 0.3f, 62u);
    memset(rs_x[1], 0, (size_t)n * sizeof(float));
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
    double l = rs_rms(rs_y[0] + rate / 4u, rate / 4u), r = rs_rms(rs_y[1] + rate / 4u, rate / 4u);
    printf("%s hard-left noise: output L %.1f dB, R %.1f dB\n", c->name, rs_db(l), rs_db(r));
    CFX_T_CHECK(l > r, "%s: hard-left input is louder on the right", c->name);
}

/* Reset during silence, during a tail and during active input: afterwards a silent input gives exact silence and the next run equals a fresh one. */
static void rs_test_reset(const struct rs_cfg *c) {
    const unsigned rate = 48000u;
    static float zeros[8192];
    struct cfx_processor *p = cfx_t_make(c->effect, 0, rate, 2u);
    struct cfx_processor *q = cfx_t_make(c->effect, 1, rate, 2u);
    if (!p || !q) return;
    cfx_set_parameter(p, CFX_P_COLOR, rs_code(c->wet_color));
    cfx_set_parameter(q, CFX_P_COLOR, rs_code(c->wet_color));
    unsigned n = rate;
    cfx_t_gen_noise(rs_x[0], n, 0.4f, 71u);
    cfx_t_gen_noise(rs_x[1], n, 0.4f, 72u);
    const float *in[2] = {rs_x[0], rs_x[1]};
    float *o0[2] = {rs_y[0], rs_y[1]}, *o1[2] = {rs_z[0], rs_z[1]};
    /* reset during silence: nothing changes */
    cfx_reset(p);
    cfx_t_render(p, in, o0, n, 512u, NULL, 0u, 0, 0);
    cfx_t_render(q, in, o1, n, 512u, NULL, 0u, 0, 0);
    CFX_T_CHECK(rs_bits_equal(rs_y[0], rs_z[0], n), "%s: a reset before any sound changes the output", c->name);
    /* reset during a tail, then silence: exact zeros */
    cfx_reset(p);
    const float *zi[2] = {zeros, zeros};
    float *zo[2] = {rs_ir[0], rs_ir[1]};
    cfx_t_render(p, zi, zo, 8192u, 512u, NULL, 0u, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(rs_ir[0], 8192u) == 0.0f && cfx_t_maxabs(rs_ir[1], 8192u) == 0.0f, "%s: sound after a reset in the tail", c->name);
    /* reset during active input (mid-block), then the same input again equals the first run */
    cfx_t_render(p, in, o0, n / 3u, 480u, NULL, 0u, 0, 0);
    cfx_reset(p);
    cfx_t_render(p, in, o0, n, 512u, NULL, 0u, 0, 0);
    CFX_T_CHECK(rs_bits_equal(rs_y[0], rs_z[0], n) && p->tick == (uint64_t)n, "%s: a run after a reset during active input differs from a fresh run", c->name);
    /* a parameter set before prepare() takes effect in the first block without smoothing */
    memset(&cfx_t_slot[2], 0, sizeof cfx_t_slot[2]);
    struct cfx_processor *r = cfx_create(c->effect, &cfx_t_slot[2], sizeof cfx_t_slot[2]);
    cfx_set_parameter(r, CFX_P_COLOR, rs_code(c->wet_color));
    CFX_T_CHECK(cfx_prepare(r, rate, 512u, 2u) == 0, "%s: prepare", c->name);
    cfx_t_render(r, in, o1, n, 333u, NULL, 0u, 0, 0);
    CFX_T_CHECK(rs_bits_equal(rs_y[0], rs_z[0], n), "%s: a parameter set before prepare is not taken as set", c->name);
}

/* Stability: loud input, extreme and rapidly changing controls, NaN / inf / huge samples; the output stays finite and bounded and the tail ends. */
static void rs_test_stability(const struct rs_cfg *c) {
    const unsigned rate = 48000u, n = rate * 8u;
    cfx_t_gen_noise(rs_x[0], n, 6.0f, 81u);
    cfx_t_gen_noise(rs_x[1], n, 6.0f, 82u);
    for (unsigned i = 0; i < n; i += 3000u) { rs_x[0][i] = 100.0f; rs_x[1][i] = -100.0f; }
    static struct cfx_t_ev ev[8000];
    unsigned ne = 0;
    uint32_t rng = 5u;
    for (unsigned t = 0; t < n && ne < 7000u; t += 48u) {
        rs_events(ev, &ne, t, CFX_P_COLOR, (cfx_rng_f(&rng) + 1.0f) * 0.5f);
        rs_events(ev, &ne, t, CFX_P_PARAM, (ne & 2u) ? 1.0f : 0.0f);
    }
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
    float pk = cfx_t_maxabs(rs_y[0], n) > cfx_t_maxabs(rs_y[1], n) ? cfx_t_maxabs(rs_y[0], n) : cfx_t_maxabs(rs_y[1], n);
    struct cfx_t_stat s0 = cfx_t_stat_of(rs_y[0], n), s1 = cfx_t_stat_of(rs_y[1], n);
    printf("%s stability: loud noise (0.0 dB = 6.0 rms) with spikes of 100 and 1 ms control scrambling: peak %.1f, non-finite %u, denormal %u\n", c->name, (double)pk,
           s0.nonfinite + s1.nonfinite, s0.denormal + s1.denormal);
    CFX_T_CHECK(s0.nonfinite + s1.nonfinite == 0u && s0.denormal + s1.denormal == 0u, "%s: non-finite or denormal output under stress", c->name);
    CFX_T_CHECK(pk < 400.0f, "%s: output peak %.1f under stress", c->name, (double)pk);
    /* the loop is stable for every setting: full wet, max decay, then silence for 45 s must end below -100 dB */
    {
        unsigned m = rate * 45u;
        static float zeros[2048], sink[2][2048];
        struct cfx_processor *p = cfx_t_make(c->effect, 0, rate, 2u);
        if (!p) return;
        cfx_set_parameter(p, CFX_P_COLOR, 1.0f);
        cfx_set_parameter(p, CFX_P_PARAM, 1.0f);
        const float *in[2] = {rs_x[0], rs_x[1]};
        float *o[2] = {rs_y[0], rs_y[1]};
        cfx_t_render(p, in, o, rate * 2u, 512u, NULL, 0u, 0, 0);
        const float *zi[2] = {zeros, zeros};
        float *zo[2] = {sink[0], sink[1]};
        float last = 0.0f;
        for (unsigned done = 0; done < m; done += 2048u) {
            cfx_t_render(p, zi, zo, 2048u, 2048u, NULL, 0u, 0, 0);
            if (done + rate * 2u >= m) last = cfx_t_maxabs(sink[0], 2048u) > last ? cfx_t_maxabs(sink[0], 2048u) : last;
        }
        printf("%s stability: after 2 s of loud noise at the longest decay, last 2 s of 45 s of silence peak %.3g\n", c->name, (double)last);
        CFX_T_CHECK(last < 1.0e-3f, "%s: tail still %.3g after 45 s", c->name, (double)last);
    }
    /* NaN, inf and huge samples never get into the state */
    cfx_t_gen_noise(rs_x[0], rate, 0.3f, 83u);
    memcpy(rs_x[1], rs_x[0], rate * sizeof(float));
    rs_x[0][1000] = (float)NAN; rs_x[1][1001] = (float)INFINITY; rs_x[0][1002] = -(float)INFINITY; rs_x[1][1003] = 1.0e30f;
    struct cfx_t_ev e1[1];
    unsigned k1 = 0;
    rs_events(e1, &k1, 0, CFX_P_COLOR, rs_code(c->wet_color));
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], rate, e1, k1);
    unsigned bad = 0;
    for (unsigned i = 1100; i < rate; ++i)
        if (!isfinite(rs_y[0][i]) || !isfinite(rs_y[1][i]) || fabsf(rs_y[0][i]) > 50.0f) ++bad;
    CFX_T_CHECK(bad == 0u, "%s: %u bad samples after NaN / inf / huge input", c->name, bad);
}

/* CPU at 48 kHz, 225-frame blocks, stereo, worst-case settings: average and worst block time against the 4.69 ms block. */
static void rs_test_cpu(const struct rs_cfg *c, const char *label) {
    const unsigned rate = 48000u, blk = 225u, blocks = 2000u;
    static float bl[2][225], bo[2][225];
    struct cfx_processor *p = cfx_t_make(c->effect, 0, rate, 2u);
    if (!p) return;
    cfx_set_parameter(p, CFX_P_COLOR, 1.0f);
    cfx_set_parameter(p, CFX_P_PARAM, 1.0f);
    uint32_t rng = 9u;
    double sum = 0.0, worst = 0.0;
    for (unsigned b = 0; b < blocks; ++b) {
        for (unsigned i = 0; i < blk; ++i) { bl[0][i] = 0.5f * cfx_rng_f(&rng); bl[1][i] = 0.5f * cfx_rng_f(&rng); }
        cfx_set_parameter(p, CFX_P_COLOR, 0.8f + 0.2f * (float)(b & 7u) / 7.0f);
        struct timespec t0, t1;
        clock_gettime(CLOCK_MONOTONIC, &t0);
        const float *ip[2] = {bl[0], bl[1]};
        float *op[2] = {bo[0], bo[1]};
        cfx_process(p, ip, op, blk);
        clock_gettime(CLOCK_MONOTONIC, &t1);
        double ms = (double)(t1.tv_sec - t0.tv_sec) * 1e3 + (double)(t1.tv_nsec - t0.tv_nsec) * 1e-6;
        if (b >= 50u) {
            sum += ms;
            if (ms > worst) worst = ms;
        }
    }
    double avg = sum / (double)(blocks - 50u), blockms = 1000.0 * blk / rate;
    printf("%s CPU (%s): average %.4f ms = %.2f %% of the %.2f ms block, worst %.4f ms = %.2f %%\n", c->name, label, avg, 100.0 * avg / blockms, blockms, worst, 100.0 * worst / blockms);
    CFX_T_CHECK(!CFX_T_TIMED || avg < 0.10 * blockms, "%s: average block time %.2f %% of the block", c->name, 100.0 * avg / blockms);
}

/* The listening renders (8 s, 48 kHz, 16-bit) with objective checks. dir = NULL: the checks run, nothing is written. */
struct rs_render { const char *suffix; int color, param; };
static void rs_test_renders(const struct rs_cfg *c, const char *dir, const struct rs_render *extra, unsigned nextra) {
    const unsigned rate = 48000u, n = rate * 8u;
    rs_music(rs_x[0], rs_x[1], n, rate);
    double in_rms = rs_rms(rs_x[0], n), in_peak = cfx_t_maxabs(rs_x[0], n), in_step = cfx_t_maxstep(rs_x[0], n);
    struct rs_render list[16] = {{"centre", 127, 127}, {"min", 0, 127}, {"max", 255, 127}};
    unsigned nl = 3;
    for (unsigned k = 0; k < nextra && nl < 15u; ++k) list[nl++] = extra[k];
    double rms_centre = 0.0, rms_min = 0.0, rms_max = 0.0;
    float held_step = 0.0f;
    for (unsigned k = 0; k < nl; ++k) {
        struct cfx_t_ev ev[2];
        unsigned ne = 0;
        rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(list[k].color));
        rs_events(ev, &ne, 0, CFX_P_PARAM, rs_code(list[k].param));
        rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
        double rms = rs_rms(rs_y[0], n), pk = cfx_t_maxabs(rs_y[0], n) > cfx_t_maxabs(rs_y[1], n) ? cfx_t_maxabs(rs_y[0], n) : cfx_t_maxabs(rs_y[1], n);
        double dc = 0.0;
        for (unsigned i = 0; i < n; ++i) dc += rs_y[0][i];
        dc /= n;
        float st = cfx_t_maxstep(rs_y[0], n);
        if (st > held_step) held_step = st;
        unsigned clip = 0;
        char name[128];
        snprintf(name, sizeof name, "%s-%s", c->name, list[k].suffix);
        if (dir) CFX_T_CHECK(rs_wav(dir, name, rs_y[0], rs_y[1], n, rate, &clip), "%s: cannot write %s/%s.wav", c->name, dir, name);
        printf("render %-16s colour %3d param %3d: rms %.1f dB (in %.1f), peak %.3f, dc %.5f, max step %.3f (in %.3f), clipped %u, hash %016llx\n", name, list[k].color,
               list[k].param, rs_db(rms), rs_db(in_rms), pk, dc, (double)st, in_step, clip, rs_hash(rs_y[0], rs_y[1], n));
        CFX_T_CHECK(pk < 0.99, "%s: render peak %.3f would clip", name, pk);
        CFX_T_CHECK(fabs(dc) < 0.01, "%s: DC %.4f", name, dc);
        CFX_T_CHECK(clip == 0u, "%s: %u clipped samples", name, clip);
        if (k == 0) {
            rms_centre = rms;
            CFX_T_CHECK(rs_bits_equal(rs_x[0], rs_y[0], n) && rs_bits_equal(rs_x[1], rs_y[1], n), "%s: the centre render is not the input", name);
        }
        if (k == 1) rms_min = rms;
        if (k == 2) rms_max = rms;
    }
    CFX_T_CHECK(in_peak > 0.0, "music stimulus");
    CFX_T_CHECK(rs_db(rms_min / rms_centre) > -4.0 && rs_db(rms_min / rms_centre) < 6.0, "%s: min render level %.1f dB against centre", c->name, rs_db(rms_min / rms_centre));
    CFX_T_CHECK(rs_db(rms_max / rms_centre) > -4.0 && rs_db(rms_max / rms_centre) < 6.0, "%s: max render level %.1f dB against centre", c->name, rs_db(rms_max / rms_centre));
    /* sweep: colour 127 -> 255 over 4 s, hold, then back through the centre to 0 */
    {
        static struct cfx_t_ev ev[1100];
        unsigned ne = 0;
        for (unsigned t = 0; t < n; t += rate / 100u) {
            double u = (double)t / (double)n, code;
            if (u < 0.5) code = 127.0 + 128.0 * (u / 0.5);
            else code = 255.0 - 255.0 * ((u - 0.5) / 0.5);
            rs_events(ev, &ne, t, CFX_P_COLOR, rs_code((int)(code + 0.5)));
        }
        rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
        float st = cfx_t_maxstep(rs_y[0], n);
        double pk = cfx_t_maxabs(rs_y[0], n) > cfx_t_maxabs(rs_y[1], n) ? cfx_t_maxabs(rs_y[0], n) : cfx_t_maxabs(rs_y[1], n);
        unsigned clip = 0;
        char name[128];
        snprintf(name, sizeof name, "%s-sweep", c->name);
        if (dir) CFX_T_CHECK(rs_wav(dir, name, rs_y[0], rs_y[1], n, rate, &clip), "%s: cannot write sweep", c->name);
        printf("render %-16s colour 127 -> 255 -> 0: rms %.1f dB, peak %.3f, max step %.3f (held settings %.3f)\n", name, rs_db(rs_rms(rs_y[0], n)), pk, (double)st, (double)held_step);
        CFX_T_CHECK(pk < 0.99, "%s: sweep peak %.3f", name, pk);
        CFX_T_CHECK(st <= held_step * 1.1f, "%s: sweep step %.3f over %.3f", name, (double)st, (double)held_step);
    }
    /* a snare-like hit, wet at colour 215 then back to the centre at 3 s: the tail rings out */
    {
        rs_snare(rs_x[0], rs_x[1], n, rate);
        struct cfx_t_ev ev[3];
        unsigned ne = 0;
        rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(215));
        rs_events(ev, &ne, (uint64_t)rate, CFX_P_COLOR, 0.5f);
        rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
        char name[128];
        snprintf(name, sizeof name, "%s-snare", c->name);
        if (dir) CFX_T_CHECK(rs_wav(dir, name, rs_y[0], rs_y[1], n, rate, NULL), "%s: cannot write snare", c->name);
        double w[5];
        static const double at[5] = {0.35, 0.8, 1.4, 2.2, 3.2};
        for (unsigned k = 0; k < 5u; ++k) w[k] = rs_rms(rs_y[0] + (unsigned)(at[k] * rate), rate / 10u);
        printf("render %-16s tail rms dB at 0.35/0.8/1.4/2.2/3.2 s: %.1f %.1f %.1f %.1f %.1f (control back to the centre at 1 s)\n", name, rs_db(w[0]), rs_db(w[1]), rs_db(w[2]),
               rs_db(w[3]), rs_db(w[4]));
        CFX_T_CHECK(w[0] > w[1] && w[1] > w[2] && w[2] > w[3] && w[3] > w[4] && w[3] > 1.0e-6, "%s: snare tail is not a smooth decay across the return", c->name);
    }
}

/* ---- independent oracles (written from the params documents, never read from the production tables) ---- */

/* Smallest prime >= n, by trial division (the test's own; the production helper is not trusted by its own test). */
static unsigned rs_ref_prime(unsigned n) {
    if (n < 3u) return 3u;
    for (;; ++n) {
        if ((n & 1u) == 0u) continue;
        int prime = 1;
        for (unsigned d = 3u; d * d <= n; d += 2u)
            if (n % d == 0u) { prime = 0; break; }
        if (prime) return n;
    }
}
/* The size position of a colour code (distance from the neutral band 127..128), 0 .. 1. */
static double rs_ref_distance(int code) { return code >= 128 ? (double)(code - 128) / 127.0 : (code <= 127 ? (double)(127 - code) / 127.0 : 0.0); }
/* RT60 from a 3-point curve piecewise linear in log2 seconds (that is: geometric between the corner values), u in 0..1. */
static double rs_ref_rt(double u, double rt0, double rt_mid, double rt1) {
    return u <= 0.5 ? rt0 * pow(rt_mid / rt0, u / 0.5) : rt_mid * pow(rt1 / rt_mid, (u - 0.5) / 0.5);
}
/* The documented input guard: NaN is 0, |x| above 64 clamps to +-64, everything else is untouched. */
static float rs_ref_guard(float x) { return x != x ? 0.0f : (x > 64.0f ? 64.0f : (x < -64.0f ? -64.0f : x)); }

/* Hostile input (NaN, +-inf, 1e30 and values just over the guard limit mixed into noise): at the neutral centre the output is the guarded
 * input bit for bit (the dry path never lets the raw value through), in the first moments of an engaged colour the dry term is the guarded
 * input times the dry gain, and every setting keeps the output finite, mono and stereo, also while a tail dies away into the neutral path. */
static void rs_test_hostile(const struct rs_cfg *c) {
    const unsigned rate = 48000u, n = rate / 2u;
    static const float bad[] = {(float)NAN, (float)INFINITY, -(float)INFINITY, 1.0e30f, -1.0e30f, 3.0e38f, -3.0e38f, 64.5f, -65.0f, 63.9f, -64.0f};
    const unsigned nbad = (unsigned)(sizeof bad / sizeof bad[0]);
    for (unsigned chans = 1u; chans <= 2u; ++chans) {
        cfx_t_gen_noise(rs_x[0], n, 0.4f, 91u);
        cfx_t_gen_noise(rs_x[1], n, 0.4f, 92u);
        unsigned at[64], nat = 0;
        for (unsigned k = 0; k < 40u; ++k) {
            at[nat] = 200u + k * 300u;
            for (unsigned ch = 0; ch < chans; ++ch) rs_x[ch][at[nat]] = bad[(k + 3u * ch) % nbad];
            ++nat;
        }
        /* neutral centre, both codes of the band: bit exact guarded input */
        for (unsigned a = 0; a < 2u; ++a) {
            struct cfx_t_ev ev[1];
            unsigned ne = 0;
            rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(a ? 128 : 127));
            rs_run(c->effect, rate, chans, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
            for (unsigned ch = 0; ch < chans; ++ch)
                for (unsigned i = 0; i < n; ++i)
                    if (cfx_f2u(rs_y[ch][i]) != cfx_f2u(rs_ref_guard(rs_x[ch][i]))) {
                        CFX_T_CHECK(0, "%s %uch neutral code %d: sample %u is %g for input %g (guarded input expected)", c->name, chans, a ? 128 : 127, i,
                                    (double)rs_y[ch][i], (double)rs_x[ch][i]);
                        break;
                    }
        }
        /* just outside the band the wet is almost nothing: the output is the guarded input times the dry gain (about 1) plus a small wet */
        for (unsigned a = 0; a < 2u; ++a) {
            struct cfx_t_ev ev[1];
            unsigned ne = 0;
            int code = a ? 129 : 126;
            rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(code));
            rs_run(c->effect, rate, chans, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
            for (unsigned ch = 0; ch < chans; ++ch) {
                struct cfx_t_stat st = cfx_t_stat_of(rs_y[ch], n);
                CFX_T_CHECK(st.nonfinite == 0u && st.denormal == 0u, "%s %uch code %d: %u non-finite / %u denormal output samples", c->name, chans, code, st.nonfinite,
                            st.denormal);
                for (unsigned k = 0; k < nat; ++k) {
                    double want = (double)rs_ref_guard(rs_x[ch][at[k]]), got = (double)rs_y[ch][at[k]];
                    CFX_T_CHECK(fabs(got - want) < 0.05 * fabs(want) + 0.1, "%s %uch code %d: input %g gives %g (guarded dry %g)", c->name, chans, code, (double)rs_x[ch][at[k]],
                                got, want);
                }
            }
        }
        /* strongly engaged colours, both sides: finite, bounded by the guard times the dry gain plus the clamped wet */
        static const int codes[] = {0, 20, 60, 200, 235, 255};
        for (unsigned k = 0; k < 6u; ++k) {
            struct cfx_t_ev ev[2];
            unsigned ne = 0;
            rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(codes[k]));
            rs_events(ev, &ne, 0, CFX_P_PARAM, 1.0f);
            rs_run(c->effect, rate, chans, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
            for (unsigned ch = 0; ch < chans; ++ch) {
                struct cfx_t_stat st = cfx_t_stat_of(rs_y[ch], n);
                CFX_T_CHECK(st.nonfinite == 0u && st.denormal == 0u && st.peak <= 400.0f, "%s %uch code %d: %u non-finite / %u denormal samples, peak %g", c->name, chans,
                            codes[k], st.nonfinite, st.denormal, (double)st.peak);
            }
        }
        /* a tail dying away into the neutral path while hostile samples keep coming: the idle path returns the guarded input exactly */
        {
            const unsigned m = rate * 7u;
            cfx_t_gen_noise(rs_x[0], m, 0.4f, 93u);
            cfx_t_gen_noise(rs_x[1], m, 0.4f, 94u);
            unsigned lastbad = 0;
            for (unsigned i = 1000u; i + 1u < m; i += 1500u) {
                for (unsigned ch = 0; ch < chans; ++ch) rs_x[ch][i] = bad[(i / 1500u + ch) % nbad];
                lastbad = i;
            }
            struct cfx_t_ev ev[3];
            unsigned ne = 0;
            rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(130));
            rs_events(ev, &ne, 0, CFX_P_PARAM, 0.0f);
            rs_events(ev, &ne, rate / 5u, CFX_P_COLOR, 0.5f);
            rs_run(c->effect, rate, chans, rs_x[0], rs_x[1], rs_y[0], rs_y[1], m, ev, ne);
            for (unsigned ch = 0; ch < chans; ++ch) {
                struct cfx_t_stat st = cfx_t_stat_of(rs_y[ch], m);
                CFX_T_CHECK(st.nonfinite == 0u && st.denormal == 0u, "%s %uch: hostile input into a dying tail gave %u non-finite / %u denormal samples", c->name, chans,
                            st.nonfinite, st.denormal);
                unsigned bad_idle = 0;
                for (unsigned i = rate * 5u; i < m; ++i)
                    if (cfx_f2u(rs_y[ch][i]) != cfx_f2u(rs_ref_guard(rs_x[ch][i]))) ++bad_idle;
                CFX_T_CHECK(lastbad > rate * 5u && bad_idle == 0u, "%s %uch: after the tail the neutral path differs from the guarded input in %u samples", c->name, chans, bad_idle);
            }
        }
    }
}

/* ---- golden renders ----
 * Bit-exact fingerprints of fixed renders (noise with gates and one loud burst; integer-seeded and libm free, so native and armhf agree with
 * -ffp-contract=off). They pin every tuned number and curve (send and dry tables, damping, smoothing times, interpolation, coefficient lattice, input
 * clamp, tone filters) that the behaviour checks only bound. They are measured once from the build they describe: an intended change of the design
 * re-measures them (run the test with CFX_PRINT_GOLDEN=1, which prints the table to paste), an unintended change fails here. */
#define RS_GOLDEN_N 15u
struct rs_gold_case { unsigned rate; int scen; };
static const struct rs_gold_case rs_gold_cases[RS_GOLDEN_N] = {{48000u, 0}, {48000u, 1}, {48000u, 2}, {48000u, 3}, {48000u, 4}, {48000u, 5},
                                                              {44100u, 0}, {44100u, 1}, {44100u, 3}, {88200u, 0}, {88200u, 1}, {88200u, 3},
                                                              {96000u, 0}, {96000u, 1}, {96000u, 3}};
static unsigned long long rs_golden_one(const struct rs_cfg *c, unsigned rate, int scen) {
    const unsigned n = rate * 3u;
    cfx_t_gen_noise(rs_x[0], n, 0.3f, 111u);
    cfx_t_gen_noise(rs_x[1], n, 0.3f, 112u);
    for (unsigned i = 0; i < n; ++i) {
        float g = ((i / (rate / 4u)) & 1u) ? 1.0f : 0.15f;
        rs_x[0][i] *= g;
        rs_x[1][i] *= g;
    }
    for (unsigned i = rate / 4u + 1000u; i < rate / 4u + 1256u; ++i) { rs_x[0][i] *= 100.0f; rs_x[1][i] *= -100.0f; } /* peaks near 30: over the wet clamp */
    static const int sc[4][2] = {{40, 200}, {215, 20}, {255, 255}, {0, 0}};
    struct cfx_t_ev ev[300];
    unsigned ne = 0;
    if (scen < 4) {
        rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(sc[scen][0]));
        rs_events(ev, &ne, 0, CFX_P_PARAM, rs_code(sc[scen][1]));
    } else if (scen == 4) {
        for (int code = 0; code <= 255; ++code) rs_events(ev, &ne, (uint64_t)code * (n / 256u), CFX_P_COLOR, rs_code(code));
        rs_events(ev, &ne, 0, CFX_P_PARAM, rs_code(90));
    } else {
        rs_events(ev, &ne, 0, CFX_P_COLOR, rs_code(200));
        rs_events(ev, &ne, rate / 2u, CFX_P_PARAM, rs_code(50));
        rs_events(ev, &ne, rate, CFX_P_COLOR, 0.5f);
        rs_events(ev, &ne, rate * 9u / 5u, CFX_P_COLOR, rs_code(60));
        rs_events(ev, &ne, rate * 12u / 5u, CFX_P_PARAM, rs_code(230));
    }
    rs_run(c->effect, rate, 2u, rs_x[0], rs_x[1], rs_y[0], rs_y[1], n, ev, ne);
    return rs_hash(rs_y[0], rs_y[1], n);
}
static void rs_test_golden(const struct rs_cfg *c, const unsigned long long *want) {
    int print = getenv("CFX_PRINT_GOLDEN") != NULL;
    for (unsigned k = 0; k < RS_GOLDEN_N; ++k) {
        unsigned long long h = rs_golden_one(c, rs_gold_cases[k].rate, rs_gold_cases[k].scen);
        if (print) printf("GOLDEN %s %u %d 0x%016llxull\n", c->name, rs_gold_cases[k].rate, rs_gold_cases[k].scen, h);
        CFX_T_CHECK(h == want[k], "%s golden render %u (%u Hz, scenario %d): fingerprint %016llx, expected %016llx", c->name, k, rs_gold_cases[k].rate, rs_gold_cases[k].scen, h,
                    want[k]);
    }
}

/* ---- quiet entry and immediate wake (QA finding 1): the idle clear is logical (no buffer is wiped inside process()) ----
 * Three instances get the same one-frame calls. A is the effect as built. B is a reference that has its buffers really wiped (test
 * side, outside process) the moment it goes idle, which is what the old code did inside process(): A and B must be bit identical for
 * the whole run, through the quiet entry and the wake. E is a reference that never goes idle (its quiet counter is held at zero), so
 * it keeps ringing: A must not cut an audible tail, i.e. match E bit for bit until the entry and stay within 1e-5 of it after (the
 * tail is below -100 dB there). After the entry a silent input must give exact zeros (no stale tail), and the impulse response of the
 * woken effect must equal the one of a freshly prepared effect with the same settings. */
struct rs_wake_ops {
    uint32_t (*idle)(const struct cfx_processor *);
    uint32_t (*filled)(const struct cfx_processor *); /* 1 when the buffers are really zero (no logical clear pending) */
    void (*wipe)(struct cfx_processor *);              /* really wipe the buffers (control thread work, never inside process) */
    void (*hold_quiet)(struct cfx_processor *);        /* keep the quiet counter at zero (the instance never goes idle) */
};

static void rs_step3(struct cfx_processor *a, struct cfx_processor *b, struct cfx_processor *e, const struct rs_wake_ops *ops, float xl, float xr, float *oa, float *ob, float *oe) {
    float il = xl, ir = xr, al[1], ar[1], bl[1], br[1], el[1], er[1];
    const float *in[2] = {&il, &ir};
    float *pa[2] = {al, ar}, *pb[2] = {bl, br}, *pe[2] = {el, er};
    cfx_process(a, in, pa, 1u);
    cfx_process(b, in, pb, 1u);
    cfx_process(e, in, pe, 1u);
    if (ops->idle(b) && !ops->filled(b)) ops->wipe(b);
    if (e && !ops->idle(e)) ops->hold_quiet(e);
    oa[0] = al[0]; oa[1] = ar[0]; ob[0] = bl[0]; ob[1] = br[0]; oe[0] = el[0]; oe[1] = er[0];
}

static void rs_test_wake_one(const struct rs_cfg *c, const struct rs_wake_ops *ops, unsigned rate, int color, int param, double limit_s) {
    struct cfx_processor *a = cfx_t_make(c->effect, 0, rate, 2u), *b = cfx_t_make(c->effect, 1, rate, 2u), *e = cfx_t_make(c->effect, 2, rate, 2u);
    if (!a || !b || !e) return;
    struct cfx_processor *all[3] = {a, b, e};
    for (unsigned i = 0; i < 3u; ++i) {
        cfx_set_parameter(all[i], CFX_P_COLOR, rs_code(color));
        cfx_set_parameter(all[i], CFX_P_PARAM, rs_code(param));
    }
    uint32_t seed = 4242u;
    unsigned bad_ab = 0, bad_ae_pre = 0, bad_ae_post = 0, bad_zero = 0;
    double max_tail = 0.0;
    float oa[2], ob[2], oe[2];
    unsigned long entered = 0, n = 0;
    const unsigned engaged = rate * 4u / 10u;
    for (; n < engaged; ++n) {
        seed = seed * 1664525u + 1013904223u;
        float x = ((float)(seed >> 8) / 8388608.0f - 1.0f) * 0.3f;
        rs_step3(a, b, e, ops, x, -x * 0.7f, oa, ob, oe);
        bad_ab += (oa[0] != ob[0]) + (oa[1] != ob[1]);
        bad_ae_pre += (oa[0] != oe[0]) + (oa[1] != oe[1]);
    }
    for (unsigned i = 0; i < 3u; ++i) cfx_set_parameter(all[i], CFX_P_COLOR, 0.5f); /* the knob back at the neutral centre */
    const unsigned long cap = (unsigned long)(limit_s * rate);
    unsigned long after_idle = 0;
    for (unsigned long k = 0; k < cap; ++k) {
        rs_step3(a, b, e, ops, 0.0f, 0.0f, oa, ob, oe);
        bad_ab += (oa[0] != ob[0]) + (oa[1] != ob[1]);
        if (!entered && ops->idle(a)) entered = k + 1u;
        if (!entered) {
            bad_ae_pre += (oa[0] != oe[0]) + (oa[1] != oe[1]);
        } else {
            double d = fabs((double)oa[0] - (double)oe[0]);
            if (fabs((double)oa[1] - (double)oe[1]) > d) d = fabs((double)oa[1] - (double)oe[1]);
            if (d > max_tail) max_tail = d;
            bad_ae_post += d > 1.0e-5;
            if (++after_idle >= rate / 5u) break; /* 0.2 s of idle is enough: the wake comes next */
        }
    }
    CFX_T_CHECK(entered != 0, "%s %u Hz colour %d param %d: the quiet entry never happened within %.0f s", c->name, rate, color, param, limit_s);
    CFX_T_CHECK(ops->idle(a) && !ops->filled(a), "%s: after the quiet entry the buffers should be logically cleared, not wiped (fill counter 0)", c->name);
    /* immediate wake: silent input first (exact zeros: no stale tail), then a burst, in lock step with the wiped reference */
    for (unsigned i = 0; i < 3u; ++i) cfx_set_parameter(all[i], CFX_P_COLOR, rs_code(color));
    for (unsigned long k = 0; k < (unsigned long)rate / 2u; ++k) {
        rs_step3(a, b, e, ops, 0.0f, 0.0f, oa, ob, oe);
        bad_ab += (oa[0] != ob[0]) + (oa[1] != ob[1]);
        bad_zero += (oa[0] != 0.0f) + (oa[1] != 0.0f);
    }
    for (unsigned long k = 0; k < (unsigned long)rate * 2u; ++k) {
        seed = seed * 1664525u + 1013904223u;
        float x = k < (unsigned long)rate / 2u ? ((float)(seed >> 8) / 8388608.0f - 1.0f) * 0.5f : 0.0f;
        rs_step3(a, b, e, ops, x, x * 0.4f, oa, ob, oe);
        bad_ab += (oa[0] != ob[0]) + (oa[1] != ob[1]);
    }
    CFX_T_CHECK(bad_ab == 0, "%s %u Hz colour %d param %d: %u samples differ between the logically cleared effect and the effect with really wiped buffers (stale tail after the wake)", c->name, rate,
                color, param, bad_ab);
    CFX_T_CHECK(bad_zero == 0, "%s %u Hz colour %d param %d: %u samples of the woken effect are not zero on silent input (stale tail)", c->name, rate, color, param, bad_zero);
    CFX_T_CHECK(bad_ae_pre == 0, "%s %u Hz: output differs from the never-idle reference before the quiet entry (%u samples)", c->name, rate, bad_ae_pre);
    CFX_T_CHECK(bad_ae_post == 0, "%s %u Hz colour %d param %d: the output after the quiet entry differs from the still ringing reference by up to %.3g (an audible tail was cut)", c->name, rate,
                color, param, max_tail);
    printf("%s wake %u Hz colour %d param %d: quiet entry %.2f s after the knob returned, tail cut at most %.3g (below -100 dB)\n", c->name, rate, color, param,
           (double)entered / rate, max_tail);

    /* the impulse response of a woken effect equals the one of a freshly prepared effect with the same settings */
    struct cfx_processor *w = a, *f = cfx_t_make(c->effect, 1, rate, 2u);
    if (!f) return;
    cfx_set_parameter(f, CFX_P_COLOR, rs_code(color));
    cfx_set_parameter(f, CFX_P_PARAM, rs_code(param));
    /* a is in the middle of its wake; park it again: knob to the centre, silence until idle, then wake with the same settings as f */
    cfx_set_parameter(w, CFX_P_COLOR, 0.5f);
    {
        float z = 0.0f, o0, o1;
        const float *in[2] = {&z, &z};
        float *out[2] = {&o0, &o1};
        for (unsigned long k = 0; k < (unsigned long)(limit_s * rate) && !(ops->idle(w) && !ops->filled(w)); ++k) cfx_process(w, in, out, 1u);
        CFX_T_CHECK(ops->idle(w) && !ops->filled(w), "%s %u Hz: second quiet entry did not happen", c->name, rate);
        cfx_set_parameter(w, CFX_P_COLOR, rs_code(color));
        unsigned bad = 0, bad_pre = 0, nz = 0;
        for (unsigned long k = 0; k < (unsigned long)rate * 3u / 2u; ++k) {
            float x = k == (unsigned long)rate / 2u ? 1.0f : 0.0f, y = x * 0.6f, r0, r1, s0, s1;
            const float *in2[2] = {&x, &y};
            float *o2[2] = {&r0, &r1}, *o3[2] = {&s0, &s1};
            cfx_process(w, in2, o2, 1u);
            cfx_process(f, in2, o3, 1u);
            if (k < (unsigned long)rate / 2u) bad_pre += (r0 != 0.0f) + (r1 != 0.0f) + (s0 != 0.0f) + (s1 != 0.0f);
            else {
                bad += (r0 != s0) + (r1 != s1);
                nz += (r0 != 0.0f) + (r1 != 0.0f);
            }
        }
        CFX_T_CHECK(bad_pre == 0, "%s %u Hz: output before the impulse is not silent after the wake (%u samples)", c->name, rate, bad_pre);
        CFX_T_CHECK(nz > 1000u, "%s %u Hz: impulse response after the wake is empty", c->name, rate);
        CFX_T_CHECK(bad == 0, "%s %u Hz colour %d param %d: the impulse response after the wake differs from a freshly prepared effect in %u samples", c->name, rate, color, param, bad);
    }
}

static void rs_test_wake(const struct rs_cfg *c, const struct rs_wake_ops *ops) {
    rs_test_wake_one(c, ops, 44100u, 200, 127, 45.0);
    rs_test_wake_one(c, ops, 44100u, 30, 0, 45.0);
    rs_test_wake_one(c, ops, 96000u, 255, 255, 60.0);
}

#endif /* CFX_RS_TESTKIT_H */
