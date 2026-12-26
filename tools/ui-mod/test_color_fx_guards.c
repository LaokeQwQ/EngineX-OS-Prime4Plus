/* Memory safety of the Pioneer / Color FX delay banks at every render rate, with rate changes in the middle of play
 * (5.4.0.3 lane colorfx, round 2). Every delay buffer is followed by a guard array (SC_PFX_GUARD_ARRAYS in pioneer_fx.h):
 * under ASan the guards are poisoned, so any read or write past the end of a ring, a Slip Roll slice or an allpass line is
 * reported at the access; without ASan their contents are compared with a pattern after every run. At 48 kHz and below the
 * ring in use is half the array: nothing may land in the unused half either.
 *   gcc -std=gnu11 -O1 -g -fsanitize=address,undefined -fno-omit-frame-pointer -Wall -Wextra -Werror tools/ui-mod/test_color_fx_guards.c -lm -o /tmp/test_color_fx_guards && /tmp/test_color_fx_guards
 *   (also plain -O2, and arm-linux-gnueabihf-gcc -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard)
 * -DR1_API compiles it against round 1 (27d5050e: no guard arrays, the smaller buffers), where the Spiral, Pitch Echo and
 * Slip Roll windows still assume 48 kHz: the run is then expected to trip the check on the unscaled buffers. */
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#ifndef R1_API
#define SC_PFX_GUARD_ARRAYS
#endif
#include "pioneer_fx.h"
#if defined(__SANITIZE_ADDRESS__)
#include <sanitizer/asan_interface.h>
#define POISON(p, n) ASAN_POISON_MEMORY_REGION(p, n)
#define UNPOISON(p, n) ASAN_UNPOISON_MEMORY_REGION(p, n)
#else
#define POISON(p, n) ((void)0)
#define UNPOISON(p, n) ((void)0)
#endif

#ifndef R1_API
#define GUARDS(b) { (b)->buf_l_guard, (b)->buf_r_guard, (b)->roll_buf_l_guard, (b)->roll_buf_r_guard, (b)->ap1_l_guard, (b)->ap1_r_guard, \
                    (b)->ap2_l_guard, (b)->ap2_r_guard, (b)->ap3_l_guard, (b)->ap3_r_guard }
#define NG 10
static const float PAT = 1234.5f;
static void arm(struct sc_pfx_instance *p)
{
    for (int i = 0; i < 2; ++i) {
        float *g[NG] = GUARDS(&p->bank[i]);
        for (int k = 0; k < NG; ++k) { for (int j = 0; j < SC_PFX_GUARD_LEN; ++j) g[k][j] = PAT; POISON(g[k], SC_PFX_GUARD_LEN * sizeof(float)); }
    }
}
static void unarm(struct sc_pfx_instance *p)
{
    for (int i = 0; i < 2; ++i) {
        float *g[NG] = GUARDS(&p->bank[i]);
        for (int k = 0; k < NG; ++k) { UNPOISON(g[k], SC_PFX_GUARD_LEN * sizeof(float)); (void)g[k]; }
    }
}
static int check(struct sc_pfx_instance *p, const char *tag, int half_ring_only)
{
    int bad = 0;
    for (int i = 0; i < 2; ++i) {
        struct sc_pioneer_fx *b = &p->bank[i];
        float *g[NG] = GUARDS(b);
        for (int k = 0; k < NG; ++k) {
            UNPOISON(g[k], SC_PFX_GUARD_LEN * sizeof(float));
            for (int j = 0; j < SC_PFX_GUARD_LEN; ++j)
                if (g[k][j] != PAT) { printf("FAIL guard hit %s bank %d guard %d [%d] = %g\n", tag, i, k, j, g[k][j]); bad = 1; break; }
            POISON(g[k], SC_PFX_GUARD_LEN * sizeof(float));
        }
        if (half_ring_only)
            for (unsigned j = SC_PFX_RING_SIZE / 2u; j < SC_PFX_RING_SIZE; ++j)
                if (b->buf_l[j] != 0.0f || b->buf_r[j] != 0.0f) { printf("FAIL %s bank %d wrote past the 48000-frame ring at %u\n", tag, i, j); bad = 1; break; }
    }
    return bad;
}
#else
/* Round 1: no guards. The Slip Roll slice and the rings are the 48 kHz ones, so a slice cut at 2x the length indexes past
 * roll_buf (the next member of the struct): detect it as a changed `roll_captured` bound instead. */
static void arm(struct sc_pfx_instance *p) { (void)p; }
static void unarm(struct sc_pfx_instance *p) { (void)p; }
static int check(struct sc_pfx_instance *p, const char *tag, int half) { (void)p; (void)tag; (void)half; return 0; }
#endif

#include "test_fx_memory.h"
static struct sc_pfx_instance fx;
static unsigned seed = 12345;
static float rnd(void) { seed = seed * 1664525u + 1013904223u; return (float)(seed >> 8) / 16777216.0f * 2.0f - 1.0f; }
static int fails;
static unsigned long ndone;
static unsigned cov_wp, cov_roll; /* the highest ring index and Slip Roll index the run reached (coverage: the guards must have been in reach) */

static int run_block(float *l, float *r, unsigned fr, int mode, float t, float par, const char *tag, unsigned rate, unsigned long b)
{
    sc_pfx_process(&fx, l, r, fr, mode, t, par, 1.0f);
    for (int k = 0; k < 2; ++k) {
        if (fx.bank[k].write_pos > cov_wp) cov_wp = fx.bank[k].write_pos;
        if (fx.bank[k].roll_captured > cov_roll) cov_roll = fx.bank[k].roll_captured;
        if (fx.bank[k].roll_play_pos > cov_roll) cov_roll = fx.bank[k].roll_play_pos;
    }
    for (unsigned i = 0; i < fr; ++i)
        if (!isfinite(l[i]) || !isfinite(r[i]) || fabsf(l[i]) > 4.0001f || fabsf(r[i]) > 4.0001f) {
            printf("FAIL bad output %s mode %d rate %u block %lu: %g %g\n", tag, mode, rate, b, l[i], r[i]);
            ++fails;
            return 1;
        }
    return 0;
}

static void run(const char *tag, int mode, const unsigned *rseq, int nr, int secs_per, int knobmode)
{
    unarm(&fx);
    fresh_instance(&fx);
    sc_pfx_instance_prepare(&fx);
    arm(&fx);
    cov_wp = cov_roll = 0;
    unsigned long n = 0;
    float l[300], r[300];
    double phase = 0;
    int low_only = 1;
    for (int si = 0; si < nr; ++si) {
        unsigned rate = rseq[si];
        if (rate > 48000u) low_only = 0;
        fx.rate = rate;
        unsigned long blocks = (unsigned long)(rate ? rate : 48000u) * secs_per / 225;
        for (unsigned long b = 0; b < blocks; ++b) {
            unsigned fr = (b % 7 == 3) ? 1 + (unsigned)(b % 224) : 225;
            float t;
            if (knobmode == 0) t = 0.5f + 0.5f * (float)sin(n * 2.0 * M_PI / ((rate ? rate : 48000u) * 1.3));
            else if (knobmode == 1) t = (b / 8) % 2 ? 0.0f : 1.0f; /* jumps between the ends: the longest Slip Roll slice and the longest delays */
            else t = (float)((rnd() + 1.0f) * 0.5f);
            float par = (float)((rnd() + 1.0f) * 0.5f);
            for (unsigned i = 0; i < fr; ++i) {
                phase += 2 * M_PI * 997.0 / (rate ? rate : 48000u);
                float x = 0.5f * (float)sin(phase) + 0.45f * rnd();
                l[i] = x;
                r[i] = 0.9f * x + 0.1f * rnd();
            }
            if (run_block(l, r, fr, mode, t, par, tag, rate, b)) goto done;
            n += fr;
        }
    }
done:
    ++ndone;
    if (check(&fx, tag, low_only)) ++fails;
}

int main(void)
{
    static const unsigned R[4] = {44100, 48000, 88200, 96000};
    static const unsigned seqs[][4] = {{0, 96000, 0, 0}, {48000, 96000, 0, 0}, {96000, 44100, 0, 0}, {44100, 96000, 0, 0},
                                       {96000, 88200, 0, 0}, {96000, 44100, 96000, 48000}, {44100, 96000, 44100, 96000}, {0, 48000, 0, 0}};
    static const int nseq[] = {2, 2, 2, 2, 2, 4, 4, 2};
    static const int modes[] = {1, 2, 3, 4, 5, 7, 6};
    for (int mi = 0; mi < 7; ++mi)
        for (int km = 0; km < 3; ++km) {
            for (int q = 0; q < 4; ++q) {
                unsigned rs[1] = {R[q]};
                run("fixed", modes[mi], rs, 1, 4, km);
                /* at 96 kHz the run really used the whole ring (a smaller one cannot be written that far) */
                if (q == 3 && modes[mi] != SC_PFX_SLIP_ROLL && modes[mi] != SC_PFX_FILTER && cov_wp < 95000u) { printf("FAIL mode %d at 96 kHz wrote only up to ring index %u of 96000\n", modes[mi], cov_wp); ++fails; }
            }
            { unsigned rs[1] = {0}; run("rate 0", modes[mi], rs, 1, 4, km); }
            for (int s = 0; s < 8; ++s) run("change", modes[mi], seqs[s], nseq[s], 1, km);
        }
    /* Slip Roll at its longest slice (knob at the end, 96 kHz): the whole 24000-frame buffer is captured and played (a 12000-frame
     * one cannot reach it) */
    {
        unarm(&fx);
        fresh_instance(&fx);
        sc_pfx_instance_prepare(&fx);
        arm(&fx);
        cov_wp = cov_roll = 0;
        fx.rate = 96000;
        float l[225], r[225];
        for (int blk = 0; blk < 1200; ++blk) {
            for (int i = 0; i < 225; ++i) l[i] = r[i] = 0.5f * rnd();
            if (run_block(l, r, 225, SC_PFX_SLIP_ROLL, 1.0f, 0.5f, "roll", 96000, (unsigned long)blk)) break;
        }
        ++ndone;
        if (check(&fx, "roll", 0)) ++fails;
        if (cov_roll < 23000u) { printf("FAIL slip roll at 96 kHz reached only %u of 24000 frames\n", cov_roll); ++fails; }
    }
    /* every style into every other, with the rate changing while the styles cross-fade */
    {
        static const unsigned rs[3] = {96000, 44100, 96000};
        for (int a = 1; a <= 7; ++a)
            for (int b = 1; b <= 7; ++b) {
                unarm(&fx);
                fresh_instance(&fx);
                sc_pfx_instance_prepare(&fx);
                arm(&fx);
                float l[225], r[225];
                double ph = 0;
                for (int blk = 0; blk < 600; ++blk) {
                    fx.rate = rs[(blk / 100) % 3];
                    for (int i = 0; i < 225; ++i) { ph += 0.13; l[i] = r[i] = 0.5f * (float)sin(ph) + 0.4f * rnd(); }
                    if (run_block(l, r, 225, (blk / 37) % 2 ? a : b, 0.5f + 0.5f * (float)sin(blk * 0.05), 0.5f, "switch", fx.rate, (unsigned long)blk)) break;
                }
                ++ndone;
                if (check(&fx, "switch", 0)) ++fails;
            }
    }
    printf("guards: %lu runs, struct sc_pioneer_fx %zu bytes, sc_pfx_instance %zu bytes\n", ndone, sizeof(struct sc_pioneer_fx), sizeof(struct sc_pfx_instance));
    printf(fails ? "FAIL (%d)\n" : "PASS\n", fails);
    return fails != 0;
}
