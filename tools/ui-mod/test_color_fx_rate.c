/* Color FX at the real render rate (Filter, Dub Echo, Space), 5.4.0.3 lane colorfx.
 * armhf:   arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror tools/ui-mod/test_color_fx_rate.c -ldl -lpthread -lm -o /tmp/test_color_fx_rate && /tmp/test_color_fx_rate
 * aarch64: gcc -O2 -Wall -Wextra -Werror tools/ui-mod/test_color_fx_rate.c -ldl -lpthread -lm -o /tmp/test_color_fx_rate_a64 && /tmp/test_color_fx_rate_a64
 * -DBASE_API compiles the same checks against the code before the rate work (no rate field, no cfx_render_rate), to show
 * they fail there. Every expectation is written here in Hz and ms, not taken from the header's own helpers.
 * Round 2 (colorfx): -DR1_API compiles against round 1 (27d5050e), where the new checks (Filter crossings, band edge, HP
 * engage, other styles at the measured rate, rate switches, bt_measure, the V2 resonance law) must fail. -DDUMP_BASE=1
 * built against 76834a23 (with -DBASE_API) prints the crossing table pinned in base_d1[] below.
 * Round 2 review fixes (Dot task 142 on 27d5050e): test_filter_fast_move, test_bt_stale and test_route_switch. All three fail
 * against round 1 (-DR1_API); each fails alone when only its fix is taken out (coefficients applied whole per block / a rate that
 * never goes unknown, or one that also clears the Bluetooth path's / no route handover, or a handover without the post_owner
 * guard). Sanitizer builds skip the pinned rate-0 hashes (they are for the default -O2 code generation).
 * Round-2 review, second pass (task 142 round 2): test_bt_gap (a pause over 1 s or a host takeover makes the rate unknown at the first
 * call, at both window phases and for both host identities) and test_bt_cadence (stalls, bursts and same-host duplicate calls do not
 * publish a wrong rate; jittered real cadences still do). -DR2_OLD_BT builds the same file against the hook before those fixes (the new
 * state variables are not reset then): the new checks fail there, and so does the old pinned "three stalled windows publish 44100".
 * test_color_fx_work.c has the render-rate change work bound. */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>

#ifdef BASE_API
#define SET_RATE(fx, r) ((void)(r))
#define SET_RENDER_RATE(r) ((void)(r))
#else
#define SET_RATE(fx, r) ((fx).rate = (r))
#define SET_RENDER_RATE(r) __atomic_store_n(&cfx_render_rate, (r), __ATOMIC_RELAXED)
#endif

#if defined(BASE_API) || defined(R1_API)
/* Before round 2 the master callback did this inline: bt_measure(frames) of any host, then the store (round 1 only). */
static unsigned cfx_publish_rate(const void *host, int frames)
{
    (void)host;
    unsigned r = bt_measure(frames);
#ifndef BASE_API
    if (r) __atomic_store_n(&cfx_render_rate, r, __ATOMIC_RELAXED);
#endif
    return r;
}
static unsigned bt_cand_n, bt_key_miss, bt_stale_n, bt_unknown;
static const void *bt_key;
#endif

static int failures;
#define CHECK(c, ...) do { if (!(c)) { ++failures; printf("FAIL %s:%d: ", __FILE__, __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

#include "test_fx_memory.h"
static struct sc_pfx_instance fx;
static void fresh(unsigned rate)
{
    fresh_instance(&fx);
    sc_pfx_instance_prepare(&fx);
    SET_RATE(fx, rate);
}
static void proc(int mode, float time, float param, float *l, float *r, unsigned n)
{
    for (unsigned i = 0; i < n; i += 128) {
        unsigned c = n - i < 128 ? n - i : 128;
        assert(sc_pfx_process(&fx, l + i, r + i, c, mode, time, param, 1.0f));
    }
}
static float buf_l[200000], buf_r[200000];

/* Gain in dB of a steady sine through the style, over the last quarter of the run. */
static double gain_db(unsigned rate, int mode, float time, float param, double hz, double amp)
{
    fresh(rate);
    unsigned n = rate / 2;
    for (unsigned i = 0; i < n; ++i) buf_l[i] = buf_r[i] = (float)(amp * sin(2.0 * M_PI * hz * i / rate));
    proc(mode, time, param, buf_l, buf_r, n);
    double si = 0, so = 0;
    for (unsigned i = n * 3 / 4; i < n; ++i) {
        double x = amp * sin(2.0 * M_PI * hz * i / rate);
        si += x * x;
        so += (double)buf_l[i] * buf_l[i];
    }
    return 10.0 * log10(so / si + 1e-30);
}

static double exp_amt(float t) { double a = fabs(t - 0.5) - 0.005; return a <= 0 ? 0 : (a / 0.495 > 1 ? 1 : a / 0.495); }
static double exp_fc(float t)
{
    double amt = exp_amt(t);
    return t < 0.5 ? 20000.0 * pow(45.0 / 20000.0, amt) : 20.0 * pow(9000.0 / 20.0, amt);
}

/* 1. The cutoff is in Hz. Far outside the passband a 4th-order filter falls 24 dB/oct whatever the resonance, so the
 * gain at 4x the cutoff (low-pass) or a quarter of it (high-pass) is about -48 dB. If the cutoff were off by 2x (a rate
 * mistaken for another) it would read -24 or -72 dB. */
static void test_filter_cutoff_hz(void)
{
    static const unsigned rates[] = {44100, 48000, 96000};
    static const float knobs[] = {0.25f, 0.10f, 0.75f, 0.90f};
    for (unsigned r = 0; r < 3; ++r)
        for (unsigned k = 0; k < 4; ++k) {
            float t = knobs[k];
            double fc = exp_fc(t), f = t < 0.5f ? 4.0 * fc : fc / 4.0;
            double g = gain_db(rates[r], SC_PFX_FILTER, t, 0.5f, f, 0.2);
            printf("filter %u Hz knob %.2f fc %.0f Hz: gain at %.0f Hz = %.1f dB\n", rates[r], t, fc, f, g);
            CHECK(g < -44.0 && g > -52.0, "rate %u knob %.2f: %.1f dB at %.0f Hz, want about -48 (cutoff %.0f Hz)", rates[r], t, g, f, fc);
        }
}

/* 2. Open at centre: with the knob just past the dead band the filter does nothing audible, so there is no step from
 * the stock path and no crossfade to phase. */
static void test_filter_open_at_centre(void)
{
    static const unsigned rates[] = {44100, 48000, 96000};
    for (unsigned r = 0; r < 3; ++r)
        for (int side = 0; side < 2; ++side) {
            float t = side ? 0.508f : 0.492f;
            double a = gain_db(rates[r], SC_PFX_FILTER, t, 0.5f, 200.0, 0.2);
            double b = gain_db(rates[r], SC_PFX_FILTER, t, 0.5f, 5000.0, 0.2);
            CHECK(fabs(a) < 0.5 && fabs(b) < 0.5, "rate %u knob %.3f: %.2f dB at 200 Hz, %.2f dB at 5 kHz", rates[r], t, a, b);
        }
}

/* 3. Resonance rises toward the extremes and stays bounded. Peak gain over a frequency sweep with a small signal. */
static double peak_gain_db(unsigned rate, float t, float param)
{
    double peak = -200;
    for (double f = 30; f < 0.4 * rate; f *= 1.06) {
        double g = gain_db(rate, SC_PFX_FILTER, t, param, f, 0.02);
        if (g > peak) peak = g;
    }
    return peak;
}
static void test_filter_resonance(void)
{
    for (unsigned rate = 44100; rate <= 96000; rate += 51900) {
        double mid = peak_gain_db(rate, 0.40f, 0.5f);   /* a fifth of the travel */
        double end_lp = peak_gain_db(rate, 0.0f, 0.5f);
        double end_hp = peak_gain_db(rate, 1.0f, 0.5f);
        double top = peak_gain_db(rate, 0.0f, 1.0f);    /* the most Parameter can ask for */
        printf("resonance %u Hz: mid %.1f dB, ends %.1f / %.1f dB, Parameter 1: %.1f dB\n", rate, mid, end_lp, end_hp, top);
        /* Round 2 (the lead's "V2 fast plateau"): the resonance reaches its end value over the first 15 % of the travel and
         * holds it, so a fifth of the travel (knob 0.40, 19 % in) already has the +6.5 dB peak. Round 1 rose with the square
         * of the travel and had about 0 dB there. A deliberate change of design, not a loosened test: see test_resonance_v2. */
        CHECK(mid > 6.0 && mid < 7.0, "%u: knob 0.40 peak %.1f dB, want 6.5", rate, mid);
        CHECK(end_lp > 3.0 && end_hp > 3.0, "%u: resonance rises toward the ends (%.1f, %.1f dB)", rate, end_lp, end_hp);
        CHECK(top < 10.5 && end_lp < 10.5 && end_hp < 10.5, "%u: bounded peak (%.1f dB)", rate, top);
    }
    /* Full-scale noise at every extreme and Parameter: finite, within the +-4 output clamp, and it dies when the input stops. */
    static const float knobs[] = {0.0f, 0.02f, 0.98f, 1.0f};
    static const float params[] = {0.0f, 0.5f, 1.0f};
    unsigned seed = 7;
    for (unsigned k = 0; k < 4; ++k)
        for (unsigned p = 0; p < 3; ++p) {
            fresh(48000);
            unsigned n = 48000;
            for (unsigned i = 0; i < n; ++i) {
                seed = seed * 1664525u + 1013904223u;
                buf_l[i] = buf_r[i] = (i < n / 2) ? (float)((int)(seed >> 8) % 65536 - 32768) / 32768.0f * 0.95f : 0.0f;
            }
            proc(SC_PFX_FILTER, knobs[k], params[p], buf_l, buf_r, n);
            float mx = 0, tail = 0;
            for (unsigned i = 0; i < n; ++i) {
                CHECK(isfinite(buf_l[i]) && fabsf(buf_l[i]) <= 4.0f, "non-finite or beyond clamp");
                if (fabsf(buf_l[i]) > mx) mx = fabsf(buf_l[i]);
                if (i >= n - 4800 && fabsf(buf_l[i]) > tail) tail = fabsf(buf_l[i]);
            }
            CHECK(tail < 1e-3f, "knob %.2f param %.1f rings on after the input stops: %g", knobs[k], params[p], tail);
        }
}

/* 4. No zipper: a knob swept across the travel, and one that jumps, give no step in the output. A 1 kHz tone of 0.3
 * has a second difference of at most 0.005; the resonance can double the level; 0.03 is a click. */
static double max_second_diff(unsigned rate, int jump)
{
    fresh(rate);
    unsigned n = rate;
    for (unsigned i = 0; i < n; ++i) buf_l[i] = buf_r[i] = (float)(0.3 * sin(2.0 * M_PI * 1000.0 * i / rate));
    for (unsigned i = 0; i < n; i += 64) {
        float t = jump ? (i < n / 2 ? 0.5f : 0.2f) : 0.45f - 0.40f * (float)i / (float)n;
        proc(SC_PFX_FILTER, t, 0.5f, buf_l + i, buf_r + i, 64);
    }
    double m = 0;
    for (unsigned i = n / 8 + 2; i < n; ++i) {
        double d = fabs((double)buf_l[i] - 2.0 * buf_l[i - 1] + buf_l[i - 2]);
        if (d > m) m = d;
    }
    return m;
}
static void test_filter_no_zipper(void)
{
    static const unsigned rates[] = {44100, 48000, 96000};
    for (unsigned r = 0; r < 3; ++r)
        for (int j = 0; j < 2; ++j) {
            double m = max_second_diff(rates[r], j);
            printf("zipper %u Hz %s: max second difference %.4f\n", rates[r], j ? "jump" : "sweep", m);
            CHECK(m < 0.03, "%u %s: step of %.4f", rates[r], j ? "jump" : "sweep", m);
        }
}

/* 5. Dub Echo time in ms. An impulse; the echo is the largest output after 40 ms. 5726 samples at 48 kHz is 119.3 ms,
 * and the counter-clockwise end adds 768 samples (135.3 ms). */
static double echo_ms(unsigned rate, int mode, float time, double from_ms, double to_ms)
{
    fresh(rate);
    unsigned n = rate / 2, at = 300;
    memset(buf_l, 0, n * sizeof(float));
    memset(buf_r, 0, n * sizeof(float));
    buf_l[at] = buf_r[at] = 0.5f;
    proc(mode, time, 0.5f, buf_l, buf_r, n);
    unsigned lo = at + (unsigned)(from_ms * rate / 1000.0), hi = at + (unsigned)(to_ms * rate / 1000.0), best = lo;
    for (unsigned i = lo; i < hi && i < n; ++i)
        if (fabsf(buf_l[i]) > fabsf(buf_l[best])) best = i;
    return (double)(best - at) * 1000.0 / rate;
}
static void test_dub_echo_ms(void)
{
    static const unsigned rates[] = {44100, 48000, 96000};
    for (unsigned r = 0; r < 3; ++r) {
        double a = echo_ms(rates[r], SC_PFX_DUB_ECHO, 0.5f, 40.0, 300.0);
        double b = echo_ms(rates[r], SC_PFX_DUB_ECHO, 0.0f, 40.0, 300.0);
        printf("dub echo %u Hz: %.1f ms at centre, %.1f ms fully counter-clockwise\n", rates[r], a, b);
        CHECK(fabs(a - 119.3) < 1.5, "%u: %.1f ms at centre, want 119.3", rates[r], a);
        CHECK(fabs(b - 135.3) < 1.5, "%u: %.1f ms at the counter-clockwise end, want 135.3", rates[r], b);
    }
}

/* 6. Space: the first reverb reflection arrives at the same ms. Onset = first output over 0.002 after 25 ms. */
static double space_onset_ms(unsigned rate)
{
    fresh(rate);
    unsigned n = rate / 2, at = 300;
    memset(buf_l, 0, n * sizeof(float));
    memset(buf_r, 0, n * sizeof(float));
    buf_l[at] = buf_r[at] = 0.5f;
    proc(SC_PFX_SPACE, 0.2f, 0.5f, buf_l, buf_r, n);
    for (unsigned i = at + (unsigned)(25.0 * rate / 1000.0); i < n; ++i)
        if (fabsf(buf_l[i]) > 0.002f) return (double)(i - at) * 1000.0 / rate;
    return -1;
}
static void test_space_ms(void)
{
    double ref = space_onset_ms(48000);
    for (unsigned rate = 44100; rate <= 96000; rate += 51900) {
        double o = space_onset_ms(rate);
        printf("space %u Hz: first reflection at %.1f ms (48 kHz: %.1f ms)\n", rate, o, ref);
        CHECK(ref > 30 && ref < 80 && fabs(o - ref) < 2.0, "%u: %.1f ms against %.1f ms at 48 kHz", rate, o, ref);
    }
}

/* 7. The default (rate 0) is 48 kHz, bit for bit: Beat FX routes and old callers keep their sound. */
static void test_default_is_48k(void)
{
    static float a[8000], b[8000];
    for (int mode = SC_PFX_DUB_ECHO; mode <= SC_PFX_FILTER; ++mode) {
        if (mode == SC_PFX_FLANGER) continue;
        for (unsigned i = 0; i < 8000; ++i) buf_l[i] = buf_r[i] = (float)(0.3 * sin(i * 0.05) + 0.1 * sin(i * 0.9));
        fresh(0);
        proc(mode, 0.3f, 0.5f, buf_l, buf_r, 8000);
        memcpy(a, buf_l, sizeof a);
        for (unsigned i = 0; i < 8000; ++i) buf_l[i] = buf_r[i] = (float)(0.3 * sin(i * 0.05) + 0.1 * sin(i * 0.9));
        fresh(48000);
        proc(mode, 0.3f, 0.5f, buf_l, buf_r, 8000);
        memcpy(b, buf_l, sizeof b);
        CHECK(!memcmp(a, b, sizeof a), "mode %d: rate 0 differs from rate 48000", mode);
    }
}

/* 8. Through the hook: the measured render rate reaches Color FX, and the Filter is fully wet from the first turn. */
static unsigned stock_calls;
static float stored_knob;
static void stock_value(void *control, float v) { (void)control; stored_knob = v; }
static void stock_process(void *node, int ins, float **in, int outs, float **out, int frames, void *a, void *b)
{
    (void)node; (void)a; (void)b;
    ++stock_calls;
    for (int ch = 0; ch < outs; ++ch)
        for (int i = 0; i < frames; ++i) out[ch][i] = (ch < ins ? in[ch][i] : 0.0f) * 0.25f;
}
#if defined(__aarch64__)
struct control { char head0[0x40]; const char *type_ptr; size_t type_len; char head1[0x10]; void *node, *spare; };
#else
struct control { char head0[0x20]; const char *type_ptr; uint32_t type_len; char head1[0x10]; void *node, *spare; };
#endif
static struct control ctl;
static char nodes[2];
static void hook_run(void *node, float *l, float *r, unsigned n)
{
    for (unsigned i = 0; i < n; i += 128) {
        float *in[2] = {l + i, r + i};
        hook_cfx_process(node, 2, in, 2, in, (int)(n - i < 128 ? n - i : 128), NULL, NULL);
    }
}
static void hook_setup(const char *type, int style)
{
    for (unsigned i = 0; i < CFX_CHANNELS; ++i) {
        cfx_channels[i].node = NULL;
        fresh_instance(&cfx_channels[i].dsp);
        sc_pfx_instance_prepare(&cfx_channels[i].dsp);
        cfx_knobs[i] = 0x3f000000u;
    }
    ctl.type_ptr = type;
    ctl.type_len = strlen(type);
    ctl.node = &nodes[0];
    ctl.spare = &nodes[1];
    cfx_style = style;
    cfx_slot = CFX_SLOT_ALL;
    cfx_overrides = 0;
}
static double hook_echo_ms(unsigned rate, float knob_v)
{
    SET_RENDER_RATE(rate);
    hook_setup("Dub Echo", SC_PFX_DUB_ECHO);
    hook_cfx_value(&ctl, knob_v);
    unsigned n = rate / 2, at = 300;
    memset(buf_l, 0, n * sizeof(float));
    memset(buf_r, 0, n * sizeof(float));
    buf_l[at] = buf_r[at] = 0.5f;
    hook_run(ctl.spare, buf_l, buf_r, n); /* Dub Echo plays on the post-fader node */
    unsigned lo = at + (unsigned)(40.0 * rate / 1000.0), hi = at + (unsigned)(300.0 * rate / 1000.0), best = lo;
    for (unsigned i = lo; i < hi && i < n; ++i)
        if (fabsf(buf_l[i]) > fabsf(buf_l[best])) best = i;
    return (double)(best - at) * 1000.0 / rate;
}
static void test_hook(void)
{
    cfx_value_original = (void *)stock_value;
    cfx_process_original = (void *)stock_process;
    static const unsigned rates[] = {44100, 48000, 96000};
    for (unsigned r = 0; r < 3; ++r) {
        double want = (5726.0 + 0.2 * 768.0) / 48.0; /* knob 0.4: 20 % counter-clockwise */
        double got = hook_echo_ms(rates[r], 0.4f);
        printf("hook dub echo, render rate %u Hz: %.1f ms (want %.1f)\n", rates[r], got, want);
        CHECK(fabs(got - want) < 1.5, "hook %u: %.1f ms, want %.1f", rates[r], got, want);
    }
    /* The master callback publishes the measured rate; until then Color FX keeps 48 kHz. */
    SET_RENDER_RATE(0);
    /* Filter: fully wet at the first turn. A 20 kHz tone at 48 kHz, knob 0.4752 (4 % of the travel): the cutoff is about
     * 15.7 kHz, so the tone drops to under 0.4. A 8 % dry/filtered crossfade left it near 0.66. */
    SET_RENDER_RATE(48000);
    hook_setup("Filter", SC_PFX_FILTER);
    hook_cfx_value(&ctl, 0.4752f);
    unsigned n = 9600;
    for (unsigned i = 0; i < n; ++i) buf_l[i] = buf_r[i] = (float)(0.2 * sin(2.0 * M_PI * 20000.0 * i / 48000.0));
    hook_run(ctl.node, buf_l, buf_r, n);
    double so = 0, si = 0;
    for (unsigned i = n / 2; i < n; ++i) {
        double x = 0.2 * sin(2.0 * M_PI * 20000.0 * i / 48000.0);
        si += x * x;
        so += (double)buf_l[i] * buf_l[i];
    }
    double ratio = sqrt(so / si);
    printf("hook filter 4%% of travel: 20 kHz tone x%.2f\n", ratio);
    CHECK(ratio < 0.4, "filter not fully wet: tone at x%.2f", ratio);
}


/* ================= Round 2 (colorfx): crossings, band edge, engage, other styles, rate switches, bt_measure, V2 law ================= */

#define BLK 225
#define MAXN 400000
static float sig[MAXN], res[MAXN], sl_[MAXN], sr_[MAXN];
typedef float (*knob_fn)(unsigned blk);
typedef unsigned (*rate_fn)(unsigned blk);

static void stock_pass(void *node, int ins, float **in, int outs, float **out, int frames, void *a, void *b)
{
    (void)node; (void)a; (void)b;
    for (int ch = 0; ch < outs; ++ch)
        for (int i = 0; i < frames; ++i) out[ch][i] = ch < ins ? in[ch][i] : 0.0f;
}

/* The real hook, as a deck calls it: a 225-frame block per render period, the knob set before each one, both nodes of the
 * channel called (the style plays on the one it belongs to). The result is in res[]. */
static void scene(const char *type, int style, unsigned n, knob_fn kf, rate_fn rf)
{
    cfx_value_original = (void *)stock_value;
    cfx_process_original = (void *)stock_pass;
    hook_setup(type, style);
    memcpy(sl_, sig, n * sizeof(float));
    memcpy(sr_, sig, n * sizeof(float));
    for (unsigned i = 0, b = 0; i < n; i += BLK, ++b) {
        unsigned c = n - i < BLK ? n - i : BLK;
        hook_cfx_value(&ctl, kf(b));
        SET_RENDER_RATE(rf(b));
        float *io[2] = {sl_ + i, sr_ + i};
        hook_cfx_process(ctl.node, 2, io, 2, io, (int)c, NULL, NULL);
        hook_cfx_process(ctl.spare, 2, io, 2, io, (int)c, NULL, NULL);
    }
    memcpy(res, sl_, n * sizeof(float));
}
static double g_phase;
static void make_sine(unsigned n, double hz, unsigned rate, double amp)
{
    for (unsigned i = 0; i < n; ++i) sig[i] = (float)(amp * sin(2.0 * M_PI * hz * i / rate + g_phase));
}
static void d12(const float *x, unsigned a, unsigned b, double *d1, double *d2)
{
    double m1 = 0, m2 = 0;
    for (unsigned i = a < 2 ? 2 : a; i < b; ++i) {
        double u = fabs((double)x[i] - x[i - 1]), v = fabs((double)x[i] - 2.0 * x[i - 1] + x[i - 2]);
        if (u > m1) m1 = u;
        if (v > m2) m2 = v;
    }
    *d1 = m1;
    *d2 = m2;
}

static unsigned g_rate, g_b0 = 20, g_len, g_r0, g_r1, g_swb;
static float g_k0, g_k1;
static float knob_ramp(unsigned b)
{
    if (b < g_b0) return g_k0;
    if (g_len == 0 || b >= g_b0 + g_len) return g_k1;
    return g_k0 + (g_k1 - g_k0) * (float)(b - g_b0) / (float)g_len;
}
static float knob_const(unsigned b) { (void)b; return g_k0; }
static unsigned rate_fixed(unsigned b) { (void)b; return g_rate; }
static unsigned rate_switch(unsigned b) { return b < g_swb ? g_r0 : g_r1; }

/* ---- 1. Filter crossing from LP through the centre to HP: no click ----
 * 200 Hz and 1 kHz sines at 0.5 (-6 dBFS), through the hook. The largest first difference (worst of eight sine phases) may not
 * exceed the code before the rate work (76834a23) on the same input by more than 25 %: round 1 had 0.317 (200 Hz, 0.40 -> 0.60
 * in 100 ms) against 0.080 and 0.48 against 0.067 (1 kHz, 1 s) at one phase, because the LP/HP flip ran on live state with the
 * output fully wet. */
static double crossing_d1(unsigned rate, double hz, float k0, float k1, double secs)
{
    g_rate = rate; g_k0 = k0; g_k1 = k1;
    g_len = (unsigned)(rate * secs / BLK + 0.5);
    unsigned n = (g_b0 + g_len + (unsigned)(rate * 0.4 / BLK) + 1) * BLK;
    double worst = 0;
    /* A click at the flip depends on where the sine is when it happens: eight phases, the worst one counts (the pinned base
     * numbers are the worst of the same eight) */
    for (int ph = 0; ph < 8; ++ph) {
        g_phase = 2.0 * M_PI * ph / 8.0;
        make_sine(n, hz, rate, 0.5);
        scene("Filter", SC_PFX_FILTER, n, knob_ramp, rate_fixed);
        double d1, d2;
        d12(res, g_b0 * BLK, n, &d1, &d2);
        if (d1 > worst) worst = d1;
    }
    g_phase = 0;
    return worst;
}
static const unsigned x_rates[3] = {44100, 48000, 96000};
static const double x_hz[2] = {200.0, 1000.0};
static const char *x_name[3] = {"0.40->0.60 in 1 s", "0.40->0.60 in 100 ms", "jump 0.2->0.8"};
static void x_scenario(int sc, unsigned rate, double hz, double *d1)
{
    *d1 = sc == 0 ? crossing_d1(rate, hz, 0.4f, 0.6f, 1.0) : sc == 1 ? crossing_d1(rate, hz, 0.4f, 0.6f, 0.1) : crossing_d1(rate, hz, 0.2f, 0.8f, 0.0);
}
/* Measured on 76834a23 (the code before the rate work) with -DBASE_API -DDUMP_BASE=1, same hook, same input. */
#ifdef DUMP_BASE
static const double base_d1[3][2][3] = {{{0}}};
#else
static const double base_d1[3][2][3] = {
    /* 44100 */ {{0.0169, 0.1185, 0.9581}, {0.0737, 0.1471, 0.9965}},
    /* 48000 */ {{0.0160, 0.1546, 0.9921}, {0.0673, 0.1587, 0.9839}},
    /* 96000 */ {{0.0138, 0.0373, 0.9970}, {0.0338, 0.0497, 0.9581}},
};
#endif
static void test_filter_crossing(void)
{
    for (unsigned r = 0; r < 3; ++r)
        for (int h = 0; h < 2; ++h)
            for (int sc = 0; sc < 3; ++sc) {
                double d1;
                x_scenario(sc, x_rates[r], x_hz[h], &d1);
                double lim = base_d1[r][h][sc] * 1.25 + 1e-4;
                printf("crossing %u Hz, %4.0f Hz sine, %-22s: d1 %.4f (base 76834a23 %.4f, limit %.4f)\n", x_rates[r], x_hz[h], x_name[sc], d1, base_d1[r][h][sc], lim);
                CHECK(d1 <= lim, "crossing %u Hz %.0f Hz %s: d1 %.4f over %.4f", x_rates[r], x_hz[h], x_name[sc], d1, lim);
            }
}

/* ---- 2. Band edge: just outside the stock dead band the Filter is flat to 18 kHz ----
 * Round 1 opened the low-pass at 0.4 x the rate: at 18 kHz it was down 2.8 dB at 48k, 7.7 dB at 44.1k and 4.0 dB at 96k,
 * and 0.5 to 1.9 dB at 15 kHz. */
static double gain_db_long(unsigned rate, int mode, float time, float param, double hz, double amp)
{
    fresh(rate);
    unsigned n = rate;
    for (unsigned i = 0; i < n; ++i) buf_l[i] = buf_r[i] = (float)(amp * sin(2.0 * M_PI * hz * i / rate));
    proc(mode, time, param, buf_l, buf_r, n);
    double si = 0, so = 0;
    for (unsigned i = n * 3 / 4; i < n; ++i) {
        double x = amp * sin(2.0 * M_PI * hz * i / rate);
        si += x * x;
        so += (double)buf_l[i] * buf_l[i];
    }
    return 10.0 * log10(so / si + 1e-30);
}
static void test_band_edge(void)
{
    static const double fs[] = {40, 100, 300, 1000, 3000, 6000, 10000, 14000, 16000, 18000};
    static const float knobs[] = {0.4949f, 0.5051f};
    for (unsigned r = 0; r < 3; ++r)
        for (int k = 0; k < 2; ++k) {
            double worst = 0;
            for (unsigned f = 0; f < sizeof fs / sizeof *fs; ++f) {
                double g = gain_db_long(x_rates[r], SC_PFX_FILTER, knobs[k], 0.5f, fs[f], 0.2);
                if (fabs(g) > fabs(worst)) worst = g;
                CHECK(fabs(g) <= 0.5, "band edge %u Hz knob %.4f: %.2f dB at %.0f Hz", x_rates[r], knobs[k], g, fs[f]);
            }
            printf("band edge %u Hz knob %.4f: worst gain %.2f dB over 40 Hz .. 18 kHz\n", x_rates[r], knobs[k], worst);
        }
}

/* ---- 3. HP (and LP) engage: the filter starts transparent, no thump ---- 200 Hz sine at 0.5, knob 0.50 -> 0.51 / 0.49. */
static void test_engage(void)
{
    static const float to[2] = {0.51f, 0.49f};
    for (unsigned r = 0; r < 3; ++r)
        for (int k = 0; k < 2; ++k) {
            unsigned rate = x_rates[r], n = 60 * BLK;
            g_rate = rate; g_k0 = 0.5f; g_k1 = to[k]; g_len = 0; g_b0 = 20;
            make_sine(n, 200.0, rate, 0.5);
            scene("Filter", SC_PFX_FILTER, n, knob_ramp, rate_fixed);
            double dev = 0;
            for (unsigned i = 20 * BLK; i < n; ++i) {
                double e = fabs((double)res[i] - sig[i]);
                if (e > dev) dev = e;
            }
            printf("engage %u Hz 0.50->%.2f: deviation from dry %.4f\n", rate, to[k], dev);
            CHECK(dev <= 0.03, "engage %u Hz 0.50->%.2f: deviation %.4f (limit 0.03; round 1 0.125 on the high-pass side)", rate, to[k], dev);
        }
}

/* ---- 4. Spiral, Pitch Echo, Slip Roll and the smoothing at the measured rate ---- */
static double echo_peak_ms(unsigned rate, int mode, float time, double from_ms, double to_ms)
{
    fresh(rate);
    unsigned n = rate, at = 300;
    memset(buf_l, 0, n * sizeof(float));
    memset(buf_r, 0, n * sizeof(float));
    buf_l[at] = buf_r[at] = 0.5f;
    proc(mode, time, 0.5f, buf_l, buf_r, n);
    /* The earliest echo that reaches a quarter of the strongest one: an impulse between two samples splits its height by its
     * fraction, so which echo is the highest changes with the rate, but when each arrives does not. */
    unsigned lo = at + (unsigned)(from_ms * rate / 1000.0), hi = at + (unsigned)(to_ms * rate / 1000.0);
    float mx = 0;
    for (unsigned i = lo; i < hi && i < n; ++i)
        if (fabsf(buf_l[i]) > mx) mx = fabsf(buf_l[i]);
    unsigned first = lo;
    for (unsigned i = lo; i < hi && i < n; ++i)
        if (fabsf(buf_l[i]) >= 0.25f * mx) { first = i; break; }
    return (double)(first - at) * 1000.0 / rate;
}
static void test_other_styles_ms(void)
{
    static const unsigned rates[] = {44100, 48000, 88200, 96000};
    for (int mode = SC_PFX_SPIRAL; mode <= SC_PFX_PITCH_ECHO; ++mode) {
        double ref = echo_peak_ms(48000, mode, 0.25f, 30.0, 600.0);
        for (unsigned r = 0; r < 4; ++r) {
            double ms = echo_peak_ms(rates[r], mode, 0.25f, 30.0, 600.0);
            printf("%s %u Hz: first echo at %.1f ms (48 kHz: %.1f ms)\n", mode == SC_PFX_SPIRAL ? "spiral" : "pitch echo", rates[r], ms, ref);
            CHECK(ref > 100.0 && fabs(ms - ref) < 1.5, "%s %u: echo at %.1f ms against %.1f ms at 48 kHz", mode == SC_PFX_SPIRAL ? "spiral" : "pitch echo", rates[r], ms, ref);
        }
    }
    /* Slip Roll: the slice repeats exactly every (12000 - 64) frames at 48 kHz, 248.7 ms, at any rate. */
    for (unsigned r = 0; r < 4; ++r) {
        unsigned rate = rates[r], n = rate * 3 / 2;
        fresh(rate);
        unsigned s2 = 1;
        for (unsigned i = 0; i < n; ++i) { s2 = s2 * 1664525u + 1013904223u; buf_l[i] = buf_r[i] = 0.5f * ((float)(s2 >> 8) / 8388608.0f - 1.0f); }
        proc(SC_PFX_SLIP_ROLL, 1.0f, 0.5f, buf_l, buf_r, n);
        unsigned from = rate * 3 / 4, found = 0;
        for (unsigned lag = rate / 10; lag < rate / 2 && !found; ++lag) {
            int same = 1;
            for (unsigned i = from; i < from + 1500 && same; ++i)
                if (fabsf(buf_l[i] - buf_l[i + lag]) > 1e-4f) same = 0; /* the wet gain settles a hair below 1.0 (float), so the dry leaks at about -90 dB */
            if (same) found = lag;
        }
        double ms = found ? found * 1000.0 / rate : -1;
        printf("slip roll %u Hz: slice repeats every %.2f ms\n", rate, ms);
        CHECK(fabs(ms - 248.67) < 0.3, "slip roll %u: repeats every %.2f ms, want 248.67", rate, ms);
    }
    /* Smoothing and fade lengths are times: the knob smoother reaches 63 % in 5.33 ms (256 samples at 48 kHz) and the style
     * cross-fade lasts 5.33 ms, at every rate. */
    for (unsigned r = 0; r < 4; ++r) {
        unsigned rate = rates[r];
        fresh(rate);
        float l = 0.1f, rr = 0.1f;
        assert(sc_pfx_process(&fx, &l, &rr, 1, SC_PFX_DUB_ECHO, 0.0f, 0.5f, 1.0f));
        unsigned fade_n = 1;
        while (fx.fade && fade_n < 5000) { l = rr = 0.1f; sc_pfx_process(&fx, &l, &rr, 1, SC_PFX_DUB_ECHO, 0.0f, 0.5f, 1.0f); ++fade_n; }
        unsigned t63 = 0;
        fx.time = 0.0f;
        while (fx.time < 0.632f && t63 < 5000) { l = rr = 0.1f; sc_pfx_process(&fx, &l, &rr, 1, SC_PFX_DUB_ECHO, 1.0f, 0.5f, 1.0f); ++t63; }
        double fms = fade_n * 1000.0 / rate, sms = t63 * 1000.0 / rate;
        printf("%u Hz: style cross-fade %.2f ms, knob smoothing to 63 %% in %.2f ms\n", rate, fms, sms);
        CHECK(fabs(fms - 5.33) < 0.2, "%u: style cross-fade %.2f ms, want 5.33", rate, fms);
        CHECK(fabs(sms - 5.33) < 0.2, "%u: knob smoothing %.2f ms, want 5.33", rate, sms);
    }
#if !defined(BASE_API) && !defined(R1_API)
    /* The Pitch Echo low-pass is 0.40 at 48 kHz: the same corner in Hz at every rate. */
    double pe_fc[4];
    for (unsigned r = 0; r < 4; ++r) {
        fresh(rates[r]);
        float l = 0.1f, rr = 0.1f;
        assert(sc_pfx_process(&fx, &l, &rr, 1, SC_PFX_PITCH_ECHO, 0.5f, 0.5f, 1.0f));
        double c = fx.bank[fx.current - 1].c_pe;
        pe_fc[r] = -log(1.0 - c) * rates[r] / (2.0 * M_PI);
        printf("pitch echo %u Hz: low-pass corner %.0f Hz\n", rates[r], pe_fc[r]);
    }
    for (unsigned r = 0; r < 4; ++r) CHECK(fabs(pe_fc[r] - pe_fc[1]) < 0.01 * pe_fc[1], "pitch echo corner %.0f Hz at %u (48 kHz: %.0f)", pe_fc[r], rates[r], pe_fc[1]);
#else
    CHECK(0, "the Pitch Echo low-pass is the fixed 0.40 per sample at any rate (corner moves with the rate)");
#endif
}

/* ---- 5. A rate change in the middle of play is inaudible ----
 * Sine 200 Hz at 0.5 through the hook; knob 0.3. d1 and d2 around the switch against the larger of the steady values before
 * and after it and the sine's own, doubled. Round 1: Space 48000->44100 gave d1 0.156 against 0.010, Dub Echo 0->96000 0.072
 * against 0.018. */
static void test_rate_switch(void)
{
    static const struct { int style; const char *name; } S[] = {{SC_PFX_FILTER, "Filter"}, {SC_PFX_DUB_ECHO, "Dub Echo"}, {SC_PFX_SPACE, "Space"},
                                                               {SC_PFX_SPIRAL, "Spiral"}, {SC_PFX_PITCH_ECHO, "Pitch Echo"}, {SC_PFX_SLIP_ROLL, "Slip Roll"}};
    static const unsigned P[][2] = {{0, 96000}, {48000, 96000}, {96000, 44100}, {44100, 96000}, {96000, 88200}, {48000, 44100}};
    for (unsigned s = 0; s < 6; ++s)
        for (unsigned p = 0; p < 6; ++p) {
            g_r0 = P[p][0]; g_r1 = P[p][1]; g_swb = 420; g_k0 = 0.3f;
            unsigned rate_for_sig = g_r1 ? g_r1 : 48000, n = 900 * BLK;
            if (n > MAXN) n = MAXN / BLK * BLK;
            make_sine(n, 200.0, 48000, 0.5); /* the same samples whatever the render rate: only the clock the DSP runs on changes */
            (void)rate_for_sig;
            scene("Dub Echo", S[s].style, n, knob_const, rate_switch);
            double b1, b2, a1, a2, w1, w2, y1, y2;
            d12(res, (g_swb - 150) * BLK, (g_swb - 5) * BLK, &b1, &b2);   /* steady before */
            d12(res, (g_swb + 300) * BLK, n, &a1, &a2);                   /* steady after */
            d12(res, g_swb * BLK - BLK, g_swb * BLK + 4000, &w1, &w2);    /* the switch */
            d12(sig, (g_swb - 150) * BLK, n, &y1, &y2);                   /* the sine's own */
            double r1_ = fmax(fmax(b1, a1), y1), r2_ = fmax(fmax(b2, a2), y2);
            printf("rate %5u -> %5u %-10s switch d1 %.4f d2 %.4f | steady d1 %.4f d2 %.4f\n", g_r0, g_r1, S[s].name, w1, w2, r1_, r2_);
            CHECK(w1 <= 2.0 * r1_ + 1e-4, "%s %u->%u: d1 %.4f at the switch, steady %.4f", S[s].name, g_r0, g_r1, w1, r1_);
            CHECK(w2 <= 2.0 * r2_ + 1e-4, "%s %u->%u: d2 %.4f at the switch, steady %.4f", S[s].name, g_r0, g_r1, w2, r2_);
        }
}

/* ---- 6. Rate 0 is the legacy 48 kHz bit for bit, and 0 -> 48000 is no change at all ---- */
static void test_rate_zero(void)
{
    /* FNV-1a over 2000 blocks of seeded noise, as measured on 76834a23 on each platform: Spiral, Pitch Echo, Slip Roll, Dub Echo, Space and Jet Flanger. Slip Roll again
     * when its first round came to be faded in over the track */
#if defined(__arm__)
    static const unsigned long long want[7] = {0, 0x07252456d748d101ull, 0x1520c21b7fc233ffull, 0x5d18e49f0fc4f6cdull, 0xac083022b97e2e51ull, 0x14c0a40d30edf9eeull, 0x756df84e15f82e71ull};
#elif defined(__aarch64__)
    static const unsigned long long want[7] = {0, 0x4904d811566ff8a7ull, 0x3cd095e369bbefa1ull, 0xf2a572dac4c892e5ull, 0x1e29d8637aaef251ull, 0x051aa8f78eb2ada4ull, 0xa40969d570827209ull};
#else
    static const unsigned long long want[7] = {0}; /* the hashes depend on the platform's floating point: pinned for armhf and aarch64 only */
#endif
#if defined(__SANITIZE_ADDRESS__) || defined(__SANITIZE_THREAD__)
    printf("rate 0 hashes: not compared in a sanitizer build (its code generation is not the -O2 one they were pinned on)\n");
#define HASH_SKIP 1
#else
#define HASH_SKIP 0
#endif
    for (int m = 1; m <= 6; ++m) {
        if (!want[m] || HASH_SKIP) continue;
        fresh(0);
        unsigned seed2 = 5;
        unsigned long long h = 1469598103934665603ull;
        float l[225], r[225];
        for (int b = 0; b < 2000; ++b) {
            for (int i = 0; i < 225; ++i) { seed2 = seed2 * 1664525u + 1013904223u; l[i] = r[i] = 0.7f * ((float)(seed2 >> 8) / 16777216.0f * 2.0f - 1.0f); }
            sc_pfx_process(&fx, l, r, 225, m, 0.5f + 0.5f * sinf(b * 0.01f), 0.5f, 1.0f);
            for (int i = 0; i < 225; ++i) { uint32_t u; memcpy(&u, &l[i], 4); h = (h ^ u) * 1099511628211ull; memcpy(&u, &r[i], 4); h = (h ^ u) * 1099511628211ull; }
        }
        CHECK(h == want[m], "mode %d at rate 0: hash %016llx, base %016llx", m, h, want[m]);
    }
    static float a[12000], b[12000];
    for (int mode = SC_PFX_SPIRAL; mode <= SC_PFX_FILTER; ++mode) {
        if (mode == SC_PFX_FLANGER) continue;
        for (int pass = 0; pass < 2; ++pass) {
            float *o = pass ? b : a;
            fresh(0);
            unsigned s2 = 9;
            for (unsigned i = 0; i < 12000; i += 100) {
                if (pass && i == 6000) SET_RATE(fx, 48000); /* the first measured rate is 48 kHz */
                for (unsigned k = 0; k < 100; ++k) { s2 = s2 * 1664525u + 1013904223u; buf_l[k] = buf_r[k] = 0.5f * ((float)(s2 >> 8) / 8388608.0f - 1.0f); }
                float t = 0.2f + 0.6f * (float)i / 12000.0f;
                assert(sc_pfx_process(&fx, buf_l, buf_r, 100, mode, t, 0.5f, 1.0f));
                memcpy(o + i, buf_l, 100 * sizeof(float));
            }
        }
        CHECK(!memcmp(a, b, sizeof a), "mode %d: rate 0 then 48000 differs from rate 0", mode);
    }
}

/* ---- 7. bt_measure: hysteresis, a real change, a doubled callback; through the path the master callback uses ---- */
static unsigned long long sim_ns;
static unsigned long long sim_clock(void) { return sim_ns; }
static void m_reset(void)
{
    bt_render = bt_cand = 0;
    bt_cand_n = bt_stale_n = bt_unknown = 0;
    bt_key = NULL;
    bt_key_miss = 0;
    bt_m_ns = bt_m_frames = 0;
#if !defined(BASE_API) && !defined(R1_API) && !defined(R2_OLD_BT)
    bt_last_ns = 0;
    bt_dirty_n = 0;
    bt_hist_n = 0;
#endif
    SET_RENDER_RATE(0);
    hook_test_clock = sim_clock;
    sim_ns = 5000000000ull;
}
static unsigned published(void)
{
#ifdef BASE_API
    return bt_render;
#else
    return __atomic_load_n(&cfx_render_rate, __ATOMIC_RELAXED);
#endif
}
/* seconds of periods of 225 frames at `rate`; a callback of the hosts in `hosts` each period (the first one counts); a stall of
 * stall_ms before the call at the times in stall_at (seconds from the start, 0-terminated). Returns the first time the published
 * rate equals `want` (or -1) and sets lo and hi to the lowest and highest rates published. */
static char m_host[4]; /* the hosts of the simulated master callback; m_host[0] is the one that counts */
static unsigned m_ret;  /* what the master callback hands the Bluetooth capture on the last call of host 0: the last confirmed rate */
static double m_run(unsigned rate, double secs, int hosts, const double *stall_at, double stall_ms, unsigned want, unsigned *lo, unsigned *hi)
{
    double t = 0, first = -1, period = 225.0 / rate;
    unsigned si = 0;
    for (; t < secs; t += period) {
        if (stall_at && stall_at[si] > 0 && t >= stall_at[si]) { sim_ns += (unsigned long long)(stall_ms * 1e6); ++si; }
        sim_ns += (unsigned long long)(period * 1e9);
        for (int h = 0; h < hosts; ++h) {
            unsigned rv = cfx_publish_rate(&m_host[h], 225);
            if (!h) m_ret = rv;
            sim_ns += 10000; /* the second host calls a moment later, in the same render period */
        }
        unsigned p = published();
        if (p) {
            if (p < *lo || !*lo) *lo = p;
            if (p > *hi) *hi = p;
        }
        if (first < 0 && p == want) first = t;
    }
    return first;
}
static void test_bt_measure(void)
{
    unsigned lo, hi;
    /* a. one host: published within the first 1.2 s as before */
    m_reset(); lo = hi = 0;
    double first = m_run(48000, 3.0, 1, NULL, 0, 48000, &lo, &hi);
    printf("bt_measure: 48 kHz published after %.2f s, %u..%u\n", first, lo, hi);
    CHECK(first >= 0 && first < 1.3 && lo == 48000 && hi == 48000, "single host: published %u..%u after %.2f s", lo, hi, first);
    /* b. a stall of 45 ms in each of two consecutive windows (0.5 s apart) changes nothing: it used to publish 44100 for ~1 s */
    {
        double stalls[3] = {0.25, 0.75, 0};
        lo = hi = 0;
        m_run(48000, 4.0, 1, stalls, 45.0, 0, &lo, &hi);
        printf("bt_measure: two stalled windows: published %u..%u\n", lo, hi);
        CHECK(lo == 48000 && hi == 48000, "two windows with a 45 ms stall published %u..%u (want 48000 only)", lo, hi);
        /* Round-2 review fix (finding P3, cadence): a stall in each of three windows in a row used to read as 44.1 kHz in all three
         * (frames over a longer time), which is what a real change needs to publish: the old expectation here pinned that as a known
         * limit (44100 for a while, then 48000). The window's own callbacks now show the stall (a gap and a burst), the window is
         * rejected and counts for nothing: only 48000 is ever published. test_bt_cadence has the other patterns. */
        double stalls3[4] = {0.25, 0.75, 1.25, 0};
        lo = hi = 0;
        m_run(48000, 5.0, 1, stalls3, 45.0, 0, &lo, &hi);
        printf("bt_measure: three stalled windows: published %u..%u, at the end %u\n", lo, hi, published());
        CHECK(lo == 48000 && hi == 48000 && published() == 48000, "three stalled windows: published %u..%u, end %u (want 48000 only)", lo, hi, published());
    }
    /* c. a real change 48 -> 96 kHz republishes within about 2 s */
    lo = hi = 0;
    double t96 = m_run(96000, 3.0, 1, NULL, 0, 96000, &lo, &hi);
    printf("bt_measure: 48 -> 96 kHz republished after %.2f s\n", t96);
    CHECK(t96 >= 0 && t96 <= 2.05, "48 -> 96 kHz change published after %.2f s (want within 2 s)", t96);
    lo = hi = 0;
    double t48 = m_run(48000, 3.0, 1, NULL, 0, 48000, &lo, &hi);
    printf("bt_measure: 96 -> 48 kHz republished after %.2f s\n", t48);
    CHECK(t48 >= 0 && t48 <= 2.05, "96 -> 48 kHz change published after %.2f s (want within 2 s)", t48);
    /* d. a master callback that runs twice per render period (a second output host) reads 48 kHz, not 96 kHz */
    m_reset(); lo = hi = 0;
    m_run(48000, 5.0, 2, NULL, 0, 48000, &lo, &hi);
    printf("bt_measure: two hosts per period: published %u..%u\n", lo, hi);
    CHECK(lo == 48000 && hi == 48000, "doubled callback: published %u..%u (want 48000 only)", lo, hi);
    m_reset(); lo = hi = 0;
    m_run(44100, 5.0, 3, NULL, 0, 44100, &lo, &hi);
    CHECK(lo == 44100 && hi == 44100, "tripled callback at 44.1 kHz: published %u..%u", lo, hi);
    hook_test_clock = NULL;
    bt_render = bt_cand = 0;
    SET_RENDER_RATE(0);
}

/* ---- 8. The resonance law (the lead's "V2 fast plateau") ----
 * Peak gain of the real filter from its impulse response (a DFT of what sc_pfx_process puts out), at Parameter 0.5 unless noted.
 * Targets: knob 0.25 and 0.75 +6.5 dB; the high-pass sub-bass bump at most +0.2 dB at 2 % of the travel and +1.7 dB at 5 %;
 * Parameter 1 about +9.3 dB. */
static float ir[70000];
static double peak_db(unsigned rate, float knob, float param, double f_lo)
{
    fresh(rate);
    unsigned pre = 12000, N = 49152;
    memset(buf_l, 0, (pre + N) * sizeof(float));
    memset(buf_r, 0, (pre + N) * sizeof(float));
    buf_l[pre] = buf_r[pre] = 0.1f;
    proc(SC_PFX_FILTER, knob, param, buf_l, buf_r, pre + N);
    for (unsigned i = 0; i < N; ++i) ir[i] = buf_l[pre + i];
    double peak = -200;
    for (double f = f_lo; f < 0.42 * rate; f *= 1.05) {
        double re = 0, im = 0, w = 2.0 * M_PI * f / rate, cw = cos(w), sw = sin(w), c = 1.0, sn = 0.0;
        for (unsigned i = 0; i < N; ++i) {
            re += ir[i] * c;
            im -= ir[i] * sn;
            double c2 = c * cw - sn * sw;
            sn = sn * cw + c * sw;
            c = c2;
        }
        double g = 20.0 * log10(sqrt(re * re + im * im) / 0.1 + 1e-30);
        if (g > peak) peak = g;
    }
    return peak;
}
static void test_resonance_v2(void)
{
    static const unsigned rates[] = {48000, 96000};
    for (unsigned r = 0; r < 2; ++r) {
        double lp25 = peak_db(rates[r], 0.25f, 0.5f, 30.0), hp75 = peak_db(rates[r], 0.75f, 0.5f, 3.0);
        double hp2 = peak_db(rates[r], 0.505f + 0.02f * 0.495f, 0.5f, 1.0), hp5 = peak_db(rates[r], 0.505f + 0.05f * 0.495f, 0.5f, 1.0);
        double lp2 = peak_db(rates[r], 0.495f - 0.02f * 0.495f, 0.5f, 30.0), top = peak_db(rates[r], 0.25f, 1.0f, 30.0);
        printf("V2 %u Hz: knob 0.25 %.2f dB, knob 0.75 %.2f dB, HP bump at 2%% %.2f dB, at 5%% %.2f dB, LP at 2%% %.2f dB, Parameter 1 %.2f dB\n", rates[r], lp25, hp75, hp2, hp5, lp2, top);
        CHECK(fabs(lp25 - 6.5) < 0.5, "%u: knob 0.25 peak %.2f dB, want 6.5", rates[r], lp25);
        CHECK(fabs(hp75 - 6.5) < 0.5, "%u: knob 0.75 peak %.2f dB, want 6.5", rates[r], hp75);
        CHECK(hp2 <= 0.25, "%u: HP bump at 2 %% of travel %.2f dB, want at most 0.2", rates[r], hp2);
        CHECK(hp5 <= 1.8, "%u: HP bump at 5 %% of travel %.2f dB, want at most 1.7", rates[r], hp5);
        CHECK(lp2 <= 0.25, "%u: LP peak at 2 %% of travel %.2f dB", rates[r], lp2);
        CHECK(top > 8.8 && top < 9.8, "%u: Parameter 1 peak %.2f dB, want about 9.3", rates[r], top);
    }
}

/* ---- 9. A fast Filter move leaves no coefficient edges (Dot review of 27d5050e, finding P2 "fast move steps") ----
 * A tone through the Filter, the knob settled, then moved a long way at once (the instance's 5.3 ms smoother turns that into a
 * fast sweep of the cutoff through the tone). The output is compared with an ideal Filter written here in double precision:
 * the same law and smoother, but with the coefficients computed for every sample. The comparison is on the output waveform,
 * so it cannot mistake the input's own shape for an edge: the code before the fix refreshed its coefficients every 16 samples
 * and applied each set whole, and its output differs from the ideal by 0.14 to 0.65 FS (a step at every block boundary and a
 * 16-sample lag on the cutoff). The fix evaluates the law one block ahead and moves the live coefficients in a straight line
 * to it, so they are the law's at every block boundary and a block's worth of change is never applied at once. */
static double fm_soft_clip(double x)
{
    double a = fabs(x);
    if (a <= 0.8) return x;
    double e = a - 0.8, y = 0.8 + 0.2 * (e / (0.2 + e));
    return x < 0 ? -y : y;
}
/* One side of the Filter (hp: the right half of the knob), per-sample coefficients; `kn` is the knob target at each block start. */
static void fm_oracle(int hp, const float *in, double *out, unsigned n, double k0, double k1, unsigned move_at, double rate)
{
    double ts = k0, k = 1.0 - pow(255.0 / 256.0, 48000.0 / rate), ic1[2] = {0, 0}, ic2[2] = {0, 0};
    for (unsigned i = 0; i < n; ++i) {
        ts += ((i >= move_at ? k1 : k0) - ts) * k;
        double a = fabs(ts - 0.5) - 0.005;
        a = a <= 0 ? 0 : a / 0.495;
        if (a > 1) a = 1;
        double fc = hp ? 20.0 * pow(2.0, 8.8138 * a) : 20000.0 * pow(2.0, -8.7959 * a);
        if (!hp && fc > 0.49 * rate) fc = 0.49 * rate;
        double u = a / 0.15;
        if (u > 1) u = 1;
        double q = 0.70710678 + 2.1 * (u * u * (3 - 2 * u)); /* Parameter 0.5: 0.7071 -> 2.8071 */
        double g = tan(M_PI * fc / rate), ks[2] = {1.41421356, 1.0 / q}, x = in[i], y = 0;
        for (int st = 0; st < 2; ++st) {
            double a1 = 1.0 / (1.0 + g * (g + ks[st])), a2 = g * a1, a3 = g * a2;
            double v3 = x - ic2[st], v1 = a1 * ic1[st] + a2 * v3, v2 = ic2[st] + a2 * ic1[st] + a3 * v3;
            ic1[st] = 2 * v1 - ic1[st];
            ic2[st] = 2 * v2 - ic2[st];
            y = hp ? x - ks[st] * v1 - v2 : v2;
            x = fm_soft_clip(y);
        }
        out[i] = fm_soft_clip(y);
    }
}
static double fm_ref[MAXN];
static void test_filter_fast_move(void)
{
    static const struct { unsigned rate; int hp; double hz, k0, k1, lim, dlim; } C[] = {
        {48000, 0, 5000.0, 0.44, 0.08, 0.06, 0.03},  /* Dot's repro: both sides of the move are low-pass, outside the centre band */
        {48000, 0, 1000.0, 0.44, 0.08, 0.02, 0.005},
        {48000, 0, 8000.0, 0.40, 0.20, 0.04, 0.03},
        {96000, 0, 5000.0, 0.44, 0.08, 0.06, 0.03},
        {44100, 0, 4000.0, 0.44, 0.10, 0.06, 0.03},
        {48000, 1, 2000.0, 0.56, 0.92, 0.06, 0.03},  /* high-pass only moves show the cadence too */
        {96000, 1, 3000.0, 0.56, 0.90, 0.06, 0.03},
    };
    for (unsigned c = 0; c < sizeof C / sizeof *C; ++c) {
        unsigned rate = C[c].rate, n = rate / 2, mv = ((rate / 10 + 127) / 128) * 128;
        make_sine(n, C[c].hz, rate, 0.45);
        memcpy(sl_, sig, n * sizeof(float));
        memcpy(sr_, sig, n * sizeof(float));
        fresh(rate);
        for (unsigned i = 0; i < n; i += 128) {
            unsigned b = n - i < 128 ? n - i : 128;
            assert(sc_pfx_process(&fx, sl_ + i, sr_ + i, b, SC_PFX_FILTER, (float)(i >= mv ? C[c].k1 : C[c].k0), 0.5f, 1.0f));
        }
        fm_oracle(C[c].hp, sig, fm_ref, n, C[c].k0, C[c].k1, mv, rate);
        double worst = 0, worst_d = 0, pre = 0;
        for (unsigned i = mv - 400; i < mv; ++i) { double e = fabs((double)sl_[i] - fm_ref[i]); if (e > pre) pre = e; }
        for (unsigned i = mv; i < mv + rate / 16; ++i) {
            double e = (double)sl_[i] - fm_ref[i], pe = (double)sl_[i - 1] - fm_ref[i - 1];
            if (fabs(e) > worst) worst = fabs(e);
            if (fabs(e - pe) > worst_d) worst_d = fabs(e - pe);
        }
        printf("fast move %u Hz %s %.0f Hz knob %.2f -> %.2f: output against the ideal filter: settled %.5f, max %.4f, max step of the difference %.4f\n",
               rate, C[c].hp ? "HP" : "LP", C[c].hz, C[c].k0, C[c].k1, pre, worst, worst_d);
        CHECK(pre < 0.001, "fast move %u %s: differs from the ideal filter by %.5f before the move", rate, C[c].hp ? "HP" : "LP", pre);
        CHECK(worst <= C[c].lim, "fast move %u %s %.0f Hz: %.4f FS from the ideal filter (limit %.3f)", rate, C[c].hp ? "HP" : "LP", C[c].hz, worst, C[c].lim);
        CHECK(worst_d <= C[c].dlim, "fast move %u %s %.0f Hz: a step of %.4f FS in the difference (limit %.3f)", rate, C[c].hp ? "HP" : "LP", C[c].hz, worst_d, C[c].dlim);
    }
}

/* ---- 10. A rate that stops being measured becomes unknown (Dot review, finding P3 "stale rate") ----
 * Round 1 and the first round-2 code kept the last published rate for ever: a cadence that matched no supported rate left 96 kHz in
 * cfx_render_rate with no candidate. Now four windows (two seconds) in a row that do not agree with the published value make it
 * unknown (0, published as 0: Color FX is back on its 48 kHz tuning), and so does a callback that was away for over 1.5 s (the
 * render path restarted); two clean windows in a row measure it again. A single stalled window still changes nothing (test_bt_measure). */
static void test_bt_stale(void)
{
    unsigned lo, hi;
    m_reset(); lo = hi = 0;
    double t = m_run(96000, 3.0, 1, NULL, 0, 96000, &lo, &hi);
    printf("bt_stale: 96 kHz locked after %.2f s\n", t);
    CHECK(t >= 0 && published() == 96000, "96 kHz not locked (published %u)", published());
    /* 72 kHz of callbacks matches no rate Engine renders at: 2.0 s of windows that do not agree, then unknown */
    lo = hi = 0;
    double gone = m_run(72000, 4.0, 1, NULL, 0, 0, &lo, &hi);
    printf("bt_stale: unmatched cadence: published 0 after %.2f s, at the end %u (Bluetooth path %u)\n", gone, published(), m_ret);
    CHECK(gone >= 0 && gone <= 2.6, "unmatched cadence: still published %u..%u, 0 after %.2f s (want 0 within 2.6 s)", lo, hi, gone);
    CHECK(published() == 0 && bt_unknown, "unmatched cadence for 4 s left %u published, unknown flag %u (want 0 and 1)", published(), bt_unknown);
    /* the Bluetooth capture is not told: it keeps the last confirmed rate, so a speaker is not cut off and the same rate coming
     * back is no rate change for it */
    CHECK(m_ret == 96000 && bt_render == 96000, "the Bluetooth path lost its rate with Color FX's: got %u (render %u), want 96000", m_ret, bt_render);
    /* clean 48 kHz blocks again: two windows */
    lo = hi = 0;
    double back = m_run(48000, 3.0, 1, NULL, 0, 48000, &lo, &hi);
    printf("bt_stale: clean 48 kHz again: published after %.2f s\n", back);
    CHECK(back >= 0 && back <= 1.3 && published() == 48000, "after the unknown, 48 kHz published after %.2f s (end %u)", back, published());
    /* a 45 ms stall in one window keeps the value (hysteresis intact) */
    {
        double stalls[2] = {0.7, 0};
        lo = hi = 0;
        m_run(48000, 3.0, 1, stalls, 45.0, 0, &lo, &hi);
        CHECK(lo == 48000 && hi == 48000, "one stalled window moved the published rate to %u..%u", lo, hi);
    }
    /* the render path stops for 3 s and restarts (a different rate this time) */
    m_reset(); lo = hi = 0;
    m_run(48000, 2.0, 1, NULL, 0, 48000, &lo, &hi);
    CHECK(published() == 48000, "48 kHz not locked before the pause");
    sim_ns += 3000000000ull;
    m_ret = cfx_publish_rate(&m_host[0], 225);
    printf("bt_stale: first call after a 3 s pause publishes %u\n", published());
    CHECK(published() == 0, "after a 3 s pause the first block still publishes %u (want unknown)", published());
    CHECK(m_ret == 48000 && bt_render == 48000, "after a 3 s pause the Bluetooth path got %u (render %u), want the last confirmed 48000", m_ret, bt_render);
    lo = hi = 0;
    double relock = m_run(96000, 3.0, 1, NULL, 0, 96000, &lo, &hi);
    printf("bt_stale: restarted at 96 kHz, published after %.2f s\n", relock);
    CHECK(relock >= 0 && relock <= 1.3, "restart at 96 kHz published after %.2f s (want within 1.3 s, two windows)", relock);
    hook_test_clock = NULL;
    bt_render = bt_cand = 0;
    SET_RENDER_RATE(0);
}

/* ---- 10b. A long gap in the callbacks, and a host that takes over (Dot review round 2, finding P3 "gap") ----
 * After a window closes (bt_m_ns is 0) the old code reused the published rate for any pause: 3 s of silence still published the old
 * rate on the first block and took 1.5 s to publish a new one; with a replacement host it kept the old rate on the first call
 * and after the 65th call, when that host takes over. The time of the last accepted callback is now tracked on its own (bt_last_ns):
 * a pause over BT_GAP_NS (1 s, ten times the longest legitimate period, a 4096-frame callback at 44.1 kHz) and a host takeover
 * make the rate unknown at the first call, at either window phase. The Bluetooth capture keeps its last confirmed rate. */
static double h_run(int h, unsigned rate, double secs, unsigned *lo, unsigned *hi, unsigned want)
{
    double t = 0, first = -1, period = 225.0 / rate;
    for (; t < secs; t += period) {
        sim_ns += (unsigned long long)(period * 1e9);
        m_ret = cfx_publish_rate(&m_host[h], 225);
        unsigned p = published();
        if (p) { if (p < *lo || !*lo) *lo = p; if (p > *hi) *hi = p; }
        if (first < 0 && p == want) first = t;
    }
    return first;
}
/* phase 0: until the window has just closed (bt_m_ns == 0); phase 1: until the window is 0.2 s old */
static void settle(int phase, int h, unsigned rate)
{
    double period = 225.0 / rate;
    for (int i = 0; i < 100000; ++i) {
        if (phase == 0 && !bt_m_ns) return;
        if (phase == 1 && bt_m_ns && sim_ns - bt_m_ns >= 200000000ull) return;
        sim_ns += (unsigned long long)(period * 1e9);
        m_ret = cfx_publish_rate(&m_host[h], 225);
    }
    CHECK(0, "settle(%d) never reached its phase", phase);
}
static void test_bt_gap(void)
{
    for (int phase = 0; phase < 2; ++phase)
        for (int other = 0; other < 2; ++other) {
            unsigned lo = 0, hi = 0;
            m_reset();
            h_run(0, 96000, 3.0, &lo, &hi, 96000);
            CHECK(published() == 96000, "gap phase %d: 96 kHz not locked (%u)", phase, published());
            settle(phase, 0, 96000);
            CHECK(published() == 96000 && (phase == 0) == !bt_m_ns, "gap phase %d: wrong window phase (bt_m_ns %llu)", phase, bt_m_ns);
            /* a pause under the threshold changes nothing at the first call (the window it falls in is rejected) */
            if (!other) {
                sim_ns += 800000000ull;
                m_ret = cfx_publish_rate(&m_host[0], 225);
                CHECK(published() == 96000, "gap phase %d: a 0.8 s pause dropped the rate (%u)", phase, published());
                h_run(0, 96000, 3.0, &lo, &hi, 96000);
                settle(phase, 0, 96000);
            }
            sim_ns += 3000000000ull;
            m_ret = cfx_publish_rate(&m_host[other], 225);
            printf("bt_gap: phase %d, %s host, first call after a 3 s pause: published %u, Bluetooth path %u\n", phase, other ? "replacement" : "same", published(), m_ret);
            CHECK(published() == 0, "gap phase %d (%s host): the first call after 3 s still published %u (want unknown)", phase, other ? "replacement" : "same", published());
            CHECK(m_ret == 96000 && bt_render == 96000, "gap phase %d: the Bluetooth path got %u (render %u), want the last confirmed 96000", phase, m_ret, bt_render);
            /* the stream comes back at 44.1 kHz: never the old rate, and the new one within two windows (1.3 s) */
            lo = hi = 0;
            double t = h_run(other, 44100, 3.0, &lo, &hi, 44100);
            printf("bt_gap: phase %d, %s host: 44.1 kHz published after %.2f s, published %u..%u\n", phase, other ? "replacement" : "same", t, lo, hi);
            CHECK(t >= 0 && t <= 1.4, "gap phase %d (%s host): 44.1 kHz published after %.2f s (want within 1.4 s)", phase, other ? "replacement" : "same", t);
            CHECK(hi == 44100 && lo == 44100, "gap phase %d (%s host): published %u..%u after the gap (the old 96000 must not come back)", phase, other ? "replacement" : "same", lo, hi);
        }
    /* A replacement host that calls after a short pause, while the first one is still the counted host: 64 calls of it in between
     * return the last rate (the old host may come back), the 65th takes over and measures from scratch. */
    {
        unsigned lo = 0, hi = 0;
        m_reset();
        h_run(0, 96000, 3.0, &lo, &hi, 96000);
        settle(0, 0, 96000);
        sim_ns += 3000000000ull;
        lo = hi = 0;
        for (int i = 0; i < 70; ++i) {
            sim_ns += 2343750;
            cfx_publish_rate(&m_host[1], 225);
            unsigned p = published();
            CHECK(p == 0, "gap: replacement host call %d publishes %u (want unknown until it measures)", i + 1, p);
            if (p) break;
        }
    }
    hook_test_clock = NULL;
    bt_render = bt_cand = 0;
    SET_RENDER_RATE(0);
}

/* ---- 10c. Cadence mistaken for a supported rate (Dot review round 2, finding P3 "cadence") ----
 * Three 45 ms stalls in three successive windows made a real 48 kHz stream publish 44.1 kHz; two calls per render period of the
 * same host (so the host filter does not apply) published 96 kHz. A window is now judged by its own callbacks (bt_window_dirty):
 * a gap, a burst or duplicate calls reject it; a rejected window changes nothing and counts for nothing. What this does not
 * catch is printed, not asserted: duplicates spaced half a period apart are indistinguishable from a real 2x render rate. The
 * same-key duplicate topology was only simulated, never seen on a deck. */
static void test_bt_cadence(void)
{
    unsigned lo, hi;
    /* 1. stalls: three windows in a row, and one in each of ten windows (a persistent hiccup): only the true rate or unknown */
    m_reset(); lo = hi = 0;
    m_run(48000, 3.0, 1, NULL, 0, 48000, &lo, &hi);
    double st3[4] = {0.25, 0.75, 1.25, 0};
    lo = hi = 0;
    m_run(48000, 4.0, 1, st3, 45.0, 0, &lo, &hi);
    printf("bt_cadence: three 45 ms stalls in three windows: published %u..%u\n", lo, hi);
    CHECK(lo == 48000 && hi == 48000, "three stalled windows published %u..%u", lo, hi);
    double st10[12];
    for (int i = 0; i < 10; ++i) st10[i] = 0.25 + 0.5 * i;
    st10[10] = 0;
    lo = hi = 0;
    m_run(48000, 6.0, 1, st10, 45.0, 0, &lo, &hi);
    printf("bt_cadence: a stall in every window for 6 s: published %u..%u, at the end %u, unknown %u\n", lo, hi, published(), bt_unknown);
    CHECK(lo == hi && (lo == 48000 || lo == 0) && (published() == 48000 || published() == 0), "stalls in every window published %u..%u", lo, hi);
    /* ... and a stream that has never been measured does not publish 44.1 kHz from stalled windows either */
    m_reset(); lo = hi = 0;
    m_run(48000, 5.0, 1, st10, 45.0, 0, &lo, &hi);
    CHECK(hi == 0 || (lo == 48000 && hi == 48000), "stalled windows from the start published %u..%u (want nothing or 48000)", lo, hi);
    /* 2. a stall followed by the callbacks that catch up (nine back to back), at 48 kHz locked */
    m_reset(); lo = hi = 0;
    m_run(48000, 3.0, 1, NULL, 0, 48000, &lo, &hi);
    lo = hi = 0;
    for (int w = 0; w < 6; ++w) {
        double period = 225.0 / 48000;
        for (double t = 0; t < 0.5; t += period) {
            if (t < period) { sim_ns += 45000000ull; for (int b = 0; b < 9; ++b) { sim_ns += 10000; cfx_publish_rate(&m_host[0], 225); } }
            sim_ns += (unsigned long long)(period * 1e9);
            cfx_publish_rate(&m_host[0], 225);
            unsigned p = published();
            if (p) { if (p < lo || !lo) lo = p; if (p > hi) hi = p; }
        }
    }
    printf("bt_cadence: stall then burst in every window: published %u..%u\n", lo, hi);
    CHECK(lo == hi && (lo == 48000 || lo == 0), "stall and burst published %u..%u", lo, hi);
    /* 3. the same host called twice per render period: never 96 kHz, from unknown and from 48 kHz locked */
    for (int locked = 0; locked < 2; ++locked) {
        m_reset(); lo = hi = 0;
        if (locked) m_run(48000, 3.0, 1, NULL, 0, 48000, &lo, &hi);
        lo = hi = 0;
        for (int i = 0; i < 1800; ++i) {
            sim_ns += 4677500;
            cfx_publish_rate(&m_host[0], 225);
            sim_ns += 10000;
            cfx_publish_rate(&m_host[0], 225);
            unsigned p = published();
            if (p) { if (p < lo || !lo) lo = p; if (p > hi) hi = p; }
        }
        printf("bt_cadence: same host twice per period (%s): published %u..%u, at the end %u\n", locked ? "48 kHz locked first" : "from unknown", lo, hi, published());
        CHECK(hi != 96000 && hi != 88200, "same-key duplicate calls published %u..%u", lo, hi);
        if (!locked) CHECK(published() == 0, "same-key duplicates from unknown published %u", published());
    }
    /* 4. three calls of the same host per period */
    m_reset(); lo = hi = 0;
    for (int i = 0; i < 1800; ++i) {
        sim_ns += 4677500;
        for (int k = 0; k < 3; ++k) { cfx_publish_rate(&m_host[0], 225); sim_ns += 10000; }
        unsigned p = published();
        if (p) { if (p < lo || !lo) lo = p; if (p > hi) hi = p; }
    }
    CHECK(hi == 0, "three same-host calls per period published %u..%u", lo, hi);
    /* 5. no false rejections: a real stream whose callbacks arrive with +-10 % of a period of jitter (deterministic) still
     * publishes its rate within two windows, at every supported rate, and keeps it */
    static const unsigned rates[] = {44100, 48000, 88200, 96000};
    for (unsigned r = 0; r < 4; ++r) {
        m_reset(); lo = hi = 0;
        double period = 225.0 / rates[r];
        unsigned long long base = sim_ns, seed = 777 + r;
        double first = -1;
        for (unsigned k = 1; k < (unsigned)(4.0 / period); ++k) {
            seed = seed * 6364136223846793005ull + 1442695040888963407ull;
            double jit = ((double)(seed >> 40) / 16777216.0 - 0.5) * 0.2 * period; /* +-10 % */
            sim_ns = base + (unsigned long long)((k * period + jit) * 1e9);
            cfx_publish_rate(&m_host[0], 225);
            unsigned p = published();
            if (p) { if (p < lo || !lo) lo = p; if (p > hi) hi = p; }
            if (first < 0 && p == rates[r]) first = k * period;
        }
        printf("bt_cadence: %u Hz with +-10 %% jitter: published after %.2f s, %u..%u\n", rates[r], first, lo, hi);
        CHECK(first >= 0 && first <= 1.4 && lo == rates[r] && hi == rates[r], "jittered %u Hz: published %u..%u after %.2f s", rates[r], lo, hi, first);
    }
    /* Not asserted: a second call half a period after each call looks like twice the render rate. */
    m_reset(); lo = hi = 0;
    for (int i = 0; i < 1800; ++i) {
        sim_ns += 2338750; cfx_publish_rate(&m_host[0], 225);
        sim_ns += 2338750; cfx_publish_rate(&m_host[0], 225);
    }
    printf("bt_cadence: (not a defence) evenly spaced duplicates at 48 kHz publish %u\n", published());
    hook_test_clock = NULL;
    bt_render = bt_cand = 0;
    SET_RENDER_RATE(0);
}

/* ---- 11. A style that changes side of the fader does not carry its audio across it (Dot review, finding P2 "route burst") ----
 * Through the hook, both nodes of a channel called in the order of the channel strip: the pre-fader node (ctl.node) and the
 * post-fader node (ctl.spare), 128 frames at 48 kHz. A 500 Hz sine at 0.55 FS goes to the pre-fader node; the fader is closed, so
 * the post-fader node hears silence. Filter (pre-fader) plays at knob 0.30; then the style is switched to Space (post-fader)
 * without moving the knob. The post-fader node must stay silent: its output is downstream of the closed fader. 27d5050e put 0.386 FS
 * through it in the first block (the old Filter bank's last sample and its recursion, crossfaded into the new node). The pre-fader
 * node, which the Filter leaves, hands the signal back to dry smoothly instead of stepping. */
static float rs_pre[MAXN], rs_post[MAXN], rs_inl[MAXN], rs_inr[MAXN], rs_pol[MAXN], rs_por[MAXN];
static unsigned rs_back_at, rs_null_at; /* extra scenario controls (0 = off): the sample at which the knob returns to centre / the post-fader node goes away */
static void rs_post_call(unsigned i, unsigned c, int open)
{
    for (unsigned k = 0; k < c; ++k) { rs_pol[i + k] = open ? rs_pre[i + k] : 0.0f; rs_por[i + k] = open ? rs_pre[i + k] : 0.0f; }
    float *post[2] = {rs_pol + i, rs_por + i};
    if (ctl.spare) hook_cfx_process(ctl.spare, 2, post, 2, post, (int)c, NULL, NULL);
    for (unsigned k = 0; k < c; ++k) rs_post[i + k] = rs_pol[i + k];
}
/* post_first: the post-fader node is called before the main node in the period (closed fader only: it needs no data from it) */
static void rs_run(int from, int to, float knob, int open, double hz, double amp, unsigned n_a, unsigned n_b, int post_first)
{
    cfx_value_original = (void *)stock_value;
    cfx_process_original = (void *)stock_pass;
    SET_RENDER_RATE(48000);
    hook_setup("Filter", from);
    unsigned n = n_a + n_b;
    for (unsigned i = 0; i < n; i += 128) {
        if (i == n_a) cfx_style = to;
        unsigned c = n - i < 128 ? n - i : 128;
        for (unsigned k = 0; k < 4; ++k) sc_pfx_instance_prepare(&cfx_channels[k].dsp); /* the poll worker */
        if (rs_null_at && i >= rs_null_at) ctl.spare = NULL;
        hook_cfx_value(&ctl, rs_back_at && i >= rs_back_at ? 0.5f : knob);
        if (post_first && !open) rs_post_call(i, c, 0);
        for (unsigned k = 0; k < c; ++k) rs_inl[i + k] = rs_inr[i + k] = (float)(amp * sin(2.0 * M_PI * hz * (i + k) / 48000.0));
        float *pre[2] = {rs_inl + i, rs_inr + i};
        hook_cfx_process(ctl.node, 2, pre, 2, pre, (int)c, NULL, NULL);
        for (unsigned k = 0; k < c; ++k) rs_pre[i + k] = rs_inl[i + k];
        if (!(post_first && !open)) rs_post_call(i, c, open);
    }
}
static double peak_of(const float *x, unsigned a, unsigned b)
{
    double m = 0;
    for (unsigned i = a; i < b; ++i) if (fabs(x[i]) > m) m = fabs(x[i]);
    return m;
}
static double rms_of(const float *x, const float *y, unsigned a, unsigned b)
{
    double e = 0;
    for (unsigned i = a; i < b; ++i) { double d = (double)x[i] - (y ? y[i] : 0.0); e += d * d; }
    return sqrt(e / (b - a));
}
static double d1_of(const float *x, unsigned a, unsigned b)
{
    double m = 0;
    for (unsigned i = a < 1 ? 1 : a; i < b; ++i) { double d = fabs((double)x[i] - x[i - 1]); if (d > m) m = d; }
    return m;
}
static void test_route_switch(void)
{
    const unsigned n_a = 128 * 190, n_b = 128 * 190; /* 0.5 s settled, 0.5 s after the switch */
    /* a. Dot's repro: closed fader, Filter (pre) -> Space (post), at knob 0.30 and 0.4752 */
    static const float knobs[2] = {0.30f, 0.4752f};
    for (int k = 0; k < 2; ++k) {
        rs_run(SC_PFX_FILTER, SC_PFX_SPACE, knobs[k], 0, 500.0, 0.55, n_a, n_b, 0);
        double leak = peak_of(rs_post, n_a, n_a + n_b), before = peak_of(rs_post, 0, n_a);
        double steady = d1_of(rs_pre, n_a - 4000, n_a), across = d1_of(rs_pre, n_a - 128, n_a + 6000);
        printf("route switch Filter -> Space, closed fader, knob %.4f: post-fader peak %.5f after the switch (%.5f before); pre-fader d1 %.4f across it (%.4f steady)\n",
               knobs[k], leak, before, across, steady);
        CHECK(before == 0.0, "knob %.4f: the post-fader node was not silent before the switch (%.5f)", knobs[k], before);
        CHECK(leak < 1e-6, "knob %.4f: %.5f FS came out of the post-fader node of a closed fader after Filter -> Space (want 0)", knobs[k], leak);
        CHECK(across <= 1.5 * steady + 1e-3, "knob %.4f: the pre-fader node stepped by %.4f when its style left (steady %.4f)", knobs[k], across, steady);
    }
    /* b. the other way: Space (post) -> Filter (pre), fader closed: nothing on the post-fader node, and the pre-fader Filter takes over */
    rs_run(SC_PFX_SPACE, SC_PFX_FILTER, 0.30f, 0, 8000.0, 0.55, n_a, n_b, 0);
    {
        double leak = peak_of(rs_post, 0, n_a + n_b), dry = rms_of(rs_inl, NULL, 0, 1), eng = rms_of(rs_pre, NULL, n_a + n_b - 4000, n_a + n_b);
        (void)dry;
        printf("route switch Space -> Filter, closed fader: post-fader peak %.5f; pre-fader 8 kHz tone %.4f rms at the end (dry %.4f)\n", leak, eng, 0.55 / sqrt(2.0));
        CHECK(leak < 1e-6, "Space -> Filter: %.5f FS out of the post-fader node of a closed fader", leak);
        CHECK(eng < 0.05, "Space -> Filter: the Filter never took over on the pre-fader node (8 kHz tone at %.4f rms)", eng);
    }
    /* c. open fader: the new style still plays, from a clean bank, on its own side */
    rs_run(SC_PFX_FILTER, SC_PFX_SPACE, 0.30f, 1, 500.0, 0.55, n_a, n_b, 0);
    {
        double wash = rms_of(rs_post, rs_pre, n_a + n_b - 4000, n_a + n_b);
        printf("route switch Filter -> Space, open fader: Space adds %.4f rms to the dry signal after the switch\n", wash);
        CHECK(wash > 0.02, "Filter -> Space with the fader open: Space never started (adds %.4f rms)", wash);
    }
    /* e. the post-fader node called before the main node in the period, and Spiral (pre-fader) to Dub Echo (post-fader) */
    rs_run(SC_PFX_FILTER, SC_PFX_SPACE, 0.30f, 0, 500.0, 0.55, n_a, n_b, 1);
    {
        double leak = peak_of(rs_post, 0, n_a + n_b), steady = d1_of(rs_pre, n_a - 4000, n_a), across = d1_of(rs_pre, n_a - 128, n_a + 6000);
        printf("route switch Filter -> Space, closed fader, post-fader node called first: post-fader peak %.5f, pre-fader d1 %.4f across (%.4f steady)\n", leak, across, steady);
        CHECK(leak < 1e-6, "post node called first: %.5f FS out of the post-fader node of a closed fader", leak);
        CHECK(across <= 1.5 * steady + 1e-3, "post node called first: the pre-fader node stepped by %.4f (steady %.4f)", across, steady);
    }
    rs_run(SC_PFX_SPIRAL, SC_PFX_DUB_ECHO, 0.30f, 0, 500.0, 0.55, n_a, n_b, 0);
    {
        double leak = peak_of(rs_post, 0, n_a + n_b);
        printf("route switch Spiral -> Dub Echo, closed fader: post-fader peak %.5f\n", leak);
        CHECK(leak < 1e-6, "Spiral -> Dub Echo: %.5f FS out of the post-fader node of a closed fader", leak);
    }
    /* f. the knob returns to centre while the old bank is still ringing out: it is handed back, both nodes are dry, nothing stuck */
    rs_back_at = n_a + 128 * 10;
    rs_run(SC_PFX_FILTER, SC_PFX_SPACE, 0.30f, 1, 500.0, 0.55, n_a, n_b, 0);
    rs_back_at = 0;
    {
        double dev_post = 0, e1 = 0, e2 = 0;
        for (unsigned i = n_a + n_b - 4000; i < n_a + n_b; ++i) {
            double d = 0.55 * sin(2.0 * M_PI * 500.0 * i / 48000.0);
            e1 += ((double)rs_pre[i] - d) * ((double)rs_pre[i] - d);
            e2 += ((double)rs_post[i] - d) * ((double)rs_post[i] - d);
        }
        dev_post = sqrt(e2 / 4000.0);
        printf("route switch, knob back to centre during the handover: pre-fader %.5f rms from dry, post-fader %.5f, bank %s\n", sqrt(e1 / 4000.0), dev_post, cfx_channels[0].dsp.current ? "still live" : "handed back");
        CHECK(sqrt(e1 / 4000.0) < 0.002 && dev_post < 0.002, "knob back to centre mid-handover: the output is not dry (%.5f, %.5f rms)", sqrt(e1 / 4000.0), dev_post);
        CHECK(cfx_channels[0].dsp.current == 0, "knob back to centre mid-handover: the bank was not handed back");
    }
    /* g. the post-fader node pointer goes away while a post-fader bank is live: the main node rings it out and the new
     * (pre-fader) style starts there, instead of the bank staying for ever */
    rs_null_at = n_a;
    rs_run(SC_PFX_SPACE, SC_PFX_FILTER, 0.30f, 1, 8000.0, 0.55, n_a, n_b, 0);
    rs_null_at = 0;
    {
        double eng = rms_of(rs_pre, NULL, n_a + n_b - 4000, n_a + n_b);
        printf("route switch with the post-fader node gone: 8 kHz tone %.4f rms at the end (dry %.4f), bank mode %d\n", eng, 0.55 / sqrt(2.0), cfx_channels[0].dsp.mode);
        CHECK(eng < 0.05, "post-fader node gone: the Filter never took over on the main node (8 kHz tone at %.4f rms)", eng);
    }
    /* d. nothing changes on the post-fader node itself: a Dub Echo tail rings on after the input stops (a legitimate post-fader
     * tail), and a switch to another post-fader style (same side: no handover) makes no step in a steady tone */
    for (int part = 0; part < 2; ++part) {
        cfx_value_original = (void *)stock_value;
        cfx_process_original = (void *)stock_pass;
        SET_RENDER_RATE(48000);
        hook_setup("Dub Echo", SC_PFX_DUB_ECHO);
        unsigned n = 128 * 300, sw = 128 * 150, s2 = 11;
        double tail = 0, steady = 0, across = 0;
        float prev = 0;
        for (unsigned i = 0; i < n; i += 128) {
            if (part && i == sw) cfx_style = SC_PFX_SPACE;
            for (unsigned k = 0; k < 4; ++k) sc_pfx_instance_prepare(&cfx_channels[k].dsp);
            hook_cfx_value(&ctl, 0.3f);
            memset(rs_inl, 0, 128 * sizeof(float)); memset(rs_inr, 0, 128 * sizeof(float));
            float *pre[2] = {rs_inl, rs_inr};
            hook_cfx_process(ctl.node, 2, pre, 2, pre, 128, NULL, NULL);
            for (unsigned k = 0; k < 128; ++k) {
                s2 = s2 * 1664525u + 1013904223u;
                float x = part ? (float)(0.4 * sin(2.0 * M_PI * 300.0 * (i + k) / 48000.0))
                               : (i < 128 * 100 ? 0.4f * ((float)(s2 >> 8) / 8388608.0f - 1.0f) : 0.0f);
                rs_pol[k] = rs_por[k] = x;
            }
            float *post[2] = {rs_pol, rs_por};
            hook_cfx_process(ctl.spare, 2, post, 2, post, 128, NULL, NULL);
            double e = 0;
            for (unsigned k = 0; k < 128; ++k) {
                e += (double)rs_pol[k] * rs_pol[k];
                double d = fabs((double)rs_pol[k] - prev);
                prev = rs_pol[k];
                if (part && i >= 128 * 100 && i < sw && d > steady) steady = d;
                if (part && i >= sw - 128 && i < sw + 128 * 12 && d > across) across = d;
            }
            if (!part && i >= 128 * 100 && i < 128 * 160) tail += sqrt(e / 128);
        }
        if (!part) {
            printf("post-fader tail: Dub Echo rings on after the input stops: %.3f (summed rms over 60 blocks)\n", tail);
            CHECK(tail > 0.5, "the post-fader Dub Echo tail does not ring after the input stops (%.3f)", tail);
        } else {
            printf("same-side switch Dub Echo -> Space on the post-fader node: d1 %.4f across it, %.4f steady\n", across, steady);
            CHECK(across <= 1.5 * steady + 1e-3, "a post-fader to post-fader switch stepped by %.4f (steady %.4f)", across, steady);
        }
    }
}

#ifdef DUMP_BASE
static void dump_base(void)
{
    printf("static const double base_d1[3][2][3] = {\n");
    for (unsigned r = 0; r < 3; ++r) {
        printf("    /* %u */ {", x_rates[r]);
        for (int h = 0; h < 2; ++h) {
            printf("%s{", h ? ", " : "");
            for (int sc = 0; sc < 3; ++sc) { double d1; x_scenario(sc, x_rates[r], x_hz[h], &d1); printf("%s%.4f", sc ? ", " : "", d1); }
            printf("}");
        }
        printf("},\n");
    }
    printf("};\n");
}
#endif

int main(void)
{
#ifdef DUMP_BASE
    dump_base();
    return 0;
#endif
    test_filter_cutoff_hz();
    test_filter_open_at_centre();
    test_filter_resonance();
    test_filter_no_zipper();
    test_dub_echo_ms();
    test_space_ms();
    test_default_is_48k();
    test_hook();
    test_filter_crossing();
    test_band_edge();
    test_engage();
    test_other_styles_ms();
    test_rate_switch();
    test_rate_zero();
    test_bt_measure();
    test_resonance_v2();
    test_filter_fast_move();
    test_bt_stale();
    test_bt_gap();
    test_bt_cadence();
    test_route_switch();
    printf("memory: struct sc_pioneer_fx %zu bytes, sc_pfx_instance %zu bytes, %u Color FX channels\n", sizeof(struct sc_pioneer_fx), sizeof(struct sc_pfx_instance), (unsigned)CFX_CHANNELS);
    if (failures) { printf("%d FAILED\n", failures); return 1; }
    printf("PASS\n");
    return 0;
}
