/* Color FX: the work one audio callback does at a render-rate change (5.4.0.3, round-2 review fix, finding P2).
 * Round 2 emptied about 786 KB of delay lines (eight memsets) inside one callback when the rate changed. Now the banks are
 * emptied in steps of SC_PFX_CLEAR_BUDGET floats per callback while the wet path is silent, and the banks take the new
 * rate when they are empty. This test wraps memset, memcpy and memmove and counts the bytes written inside each
 * sc_pfx_process call (one callback of one channel): for all seven styles, with two banks live in a style fade, over rate
 * sequences 0 -> 48000 -> 96000 -> 44100 -> 48000 -> 96000, at 1, 128, 225 and 4096 frames, with four channels. A call
 * must write under 64 KB; four channels together in one audio cycle must too. It also checks that the work still gets
 * done (the bank takes the new rate, the lines are empty when it does) and prints the worst bytes and block time.
 *
 * Build (x86 or aarch64 host, or armhf with the same flags; -fno-builtin so the compiler emits calls the linker can wrap):
 *   gcc -O2 -Wall -Wextra -Werror -fno-builtin-memset -fno-builtin-memcpy -fno-builtin-memmove \
 *     tools/ui-mod/test_color_fx_work.c -Wl,--wrap=memset,--wrap=memcpy,--wrap=memmove -ldl -lpthread -lm -o /tmp/test_color_fx_work && /tmp/test_color_fx_work
 * armhf: arm-linux-gnueabihf-gcc -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard with the same flags.
 * Sanitizer builds: add -O1 -g -fsanitize=address,undefined (the wraps still work; byte counts are the same).
 * Against the round-2 header (the one-shot clear) the byte checks fail; that is the fail-before run. */
#define main upstream_tests
#include "test_color_fx_rate.c"
#undef main
#include <time.h>

/* -DCLEAR_ONESHOT compiles the checks against the round-2 header (no incremental clear, so no such fields): the byte checks
 * must fail there. */
#ifdef CLEAR_ONESHOT
#define CLEARING(i) 0
#define PRE_CLEARED(b) 0
#else
#define CLEARING(i) ((i)->clearing)
#define PRE_CLEARED(b) ((b)->pre_cleared)
#endif

static volatile int audio;
static volatile size_t wbytes;
void *__real_memset(void *p, int v, size_t n);
void *__real_memcpy(void *d, const void *s, size_t n);
void *__real_memmove(void *d, const void *s, size_t n);
void *__wrap_memset(void *p, int v, size_t n) { if (audio) wbytes += n; return __real_memset(p, v, n); }
void *__wrap_memcpy(void *d, const void *s, size_t n) { if (audio) wbytes += n; return __real_memcpy(d, s, n); }
void *__wrap_memmove(void *d, const void *s, size_t n) { if (audio) wbytes += n; return __real_memmove(d, s, n); }

#define LIMIT 65536u
#define NCH 4
#include "test_fx_memory.h"
static struct sc_pfx_instance chan[NCH];
static float wl[NCH][4096], wr[NCH][4096];
static size_t worst_call, worst_cycle;
static double worst_ns, worst_ns_blk[4]; /* worst call time overall, and at 1 / 128 / 225 / 4096 frames */
static unsigned long calls_over;

static double now_ns(void)
{
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (double)t.tv_sec * 1e9 + (double)t.tv_nsec;
}

static void noise(unsigned n)
{
    static unsigned seed = 12345u;
    for (unsigned c = 0; c < NCH; ++c)
        for (unsigned i = 0; i < n; ++i) {
            seed = seed * 1664525u + 1013904223u;
            wl[c][i] = ((float)(seed >> 8) / 8388608.0f - 1.0f) * 0.3f;
            wr[c][i] = ((float)((seed * 7u) >> 8) / 8388608.0f - 1.0f) * 0.3f;
        }
}

/* One audio cycle: every channel is called once with n frames. Returns the bytes the cycle wrote. */
static size_t cycle(int mode, unsigned n, const char *what)
{
    size_t total = 0;
    noise(n);
    for (unsigned c = 0; c < NCH; ++c) {
        sc_pfx_instance_prepare(&chan[c]); /* the settings worker: re-zeroes a released bank, outside the audio thread */
        wbytes = 0;
        audio = 1;
        double t0 = now_ns();
        int ok = sc_pfx_process(&chan[c], wl[c], wr[c], n, mode, 0.8f, 0.5f, 1.0f);
        double dt = now_ns() - t0;
        audio = 0;
        (void)ok;
        if (wbytes > worst_call) worst_call = wbytes;
        if (dt > worst_ns) worst_ns = dt;
        { unsigned bi = n == 1 ? 0 : n == 128 ? 1 : n == 225 ? 2 : 3; if (dt > worst_ns_blk[bi]) worst_ns_blk[bi] = dt; }
        if (wbytes >= LIMIT) {
            ++calls_over;
            if (calls_over <= 12) CHECK(0, "%s: one callback of channel %u wrote %zu bytes (limit %u)", what, c, wbytes, LIMIT);
        }
        total += wbytes;
    }
    if (total > worst_cycle) worst_cycle = total;
    if (total >= LIMIT) {
        ++calls_over;
        if (calls_over <= 12) CHECK(0, "%s: four channels in one cycle wrote %zu bytes (limit %u)", what, total, LIMIT);
    }
    return total;
}

static void setup(unsigned rate)
{
    for (unsigned c = 0; c < NCH; ++c) {
        fresh_instance(&chan[c]);
        sc_pfx_instance_prepare(&chan[c]);
        chan[c].rate = rate;
    }
}
static void set_rate(unsigned rate)
{
    for (unsigned c = 0; c < NCH; ++c) chan[c].rate = rate;
}
static int all_took(unsigned rate)
{
    for (unsigned c = 0; c < NCH; ++c) {
        if ((chan[c].rate_use ? chan[c].rate_use : 48000u) != (rate ? rate : 48000u) || CLEARING(&chan[c]) || chan[c].duck > 0.0f) return 0;
    }
    return 1;
}

/* Run cycles of n frames until every channel runs at `rate` with its wet path back, or `limit_s` seconds have passed.
 * Returns the seconds it took (-1 if never). */
static double run_until(int mode, unsigned n, unsigned srate, unsigned rate, double limit_s, const char *what)
{
    double secs = 0;
    for (unsigned i = 0; secs < limit_s; ++i) {
        cycle(mode, n, what);
        secs += (double)n / (double)(srate ? srate : 48000u);
        if (all_took(rate)) return secs;
    }
    return -1;
}

static const char *style_name[8] = {"off", "Spiral", "Pitch Echo", "Slip Roll", "Dub Echo", "Space", "Jet Flanger", "Filter"};

/* Rate sequences at every style and block size. */
static void test_sequences(void)
{
    static const unsigned seq[] = {0, 48000, 96000, 44100, 48000, 96000, 48000, 88200, 44100};
    static const unsigned blocks[] = {1, 128, 225, 4096};
    char what[96];
    for (int mode = 1; mode <= 7; ++mode)
        for (unsigned b = 0; b < 4; ++b) {
            unsigned n = blocks[b];
            setup(seq[0]);
            snprintf(what, sizeof what, "%s %u frames start", style_name[mode], n);
            /* start the style and let the lines fill */
            for (unsigned i = 0; i < (n == 1 ? 3000u : (48000u / n) + 4u); ++i) cycle(mode, n, what);
            for (unsigned k = 1; k < sizeof seq / sizeof seq[0]; ++k) {
                set_rate(seq[k]);
                snprintf(what, sizeof what, "%s %u frames, rate %u -> %u", style_name[mode], n, seq[k - 1], seq[k]);
                double t = run_until(mode, n, seq[k - 1], seq[k], 8.0, what);
                CHECK(t > 0, "%s: the banks never took the new rate within 8 s", what);
                /* keep the lines busy before the next change */
                for (unsigned i = 0; i < (n == 1 ? 3000u : (24000u / n) + 2u); ++i) cycle(mode, n, what);
            }
        }
}

/* Both banks live at the clear (a style fade overlapping the rate change). */
static void test_two_banks(void)
{
    static const unsigned seq[] = {48000, 96000, 44100, 48000, 96000};
    unsigned two_live_clears = 0;
    char what[96];
    for (int a = 1; a <= 7; ++a)
        for (int b = 1; b <= 7; ++b) {
            if (a == b) continue;
            int playing = a, next = b;
            setup(seq[0]);
            snprintf(what, sizeof what, "two banks %s -> %s", style_name[a], style_name[b]);
            for (unsigned i = 0; i < 400; ++i) cycle(playing, 128, what);
            for (unsigned k = 1; k < sizeof seq / sizeof seq[0]; ++k) {
                set_rate(seq[k]);
                /* small blocks until the wet path is nearly silent, then the style changes: the new bank goes live a few frames
                 * before the clear starts, so both banks are live and have run */
                unsigned guard = 0;
                while (chan[0].duck < 0.97f && guard++ < 4000) cycle(playing, 4, what);
                cycle(next, 4, what);
                for (unsigned g2 = 0; g2 < 40 && !CLEARING(&chan[0]); ++g2) cycle(next, 4, what);
                for (unsigned c = 0; c < NCH; ++c)
                    if (CLEARING(&chan[c]) && chan[c].bank_state[0] == SC_PFX_LIVE && chan[c].bank_state[1] == SC_PFX_LIVE) { ++two_live_clears; break; }
                int t2 = playing; playing = next; next = t2;
                double t = run_until(playing, 128, seq[k - 1], seq[k], 4.0, what);
                CHECK(t > 0, "%s: the banks never took rate %u within 4 s", what, seq[k]);
                for (unsigned i = 0; i < 300; ++i) cycle(playing, 128, what);
            }
        }
    printf("two live banks at the start of a clear: %u times\n", two_live_clears);
    CHECK(two_live_clears > 20, "the scenario did not reach two live banks while clearing (%u)", two_live_clears);
}

/* The work still happens: after the callback in which a bank takes the new rate its lines hold (almost) nothing from the old
 * rate, and a bank that clears says so (pre_cleared is consumed). Callbacks of one frame find the exact one. */
static unsigned nonzero(const float *p, unsigned n)
{
    unsigned c = 0;
    for (unsigned i = 0; i < n; ++i) c += p[i] != 0.0f;
    return c;
}
static void test_lines_empty(void)
{
    static const unsigned to[] = {96000, 44100};
    for (int mode = 4; mode <= 5; ++mode)
        for (unsigned t = 0; t < 2; ++t) {
            setup(48000);
            for (unsigned i = 0; i < 400; ++i) cycle(mode, 128, "fill");
            unsigned before = nonzero(chan[0].bank[chan[0].current - 1].buf_l, 48000);
            CHECK(before > 20000, "%s: the ring was not filled before the change (%u floats)", style_name[mode], before);
            set_rate(to[t]);
            struct sc_pioneer_fx *bk = &chan[0].bank[chan[0].current - 1];
            float old_sc = bk->rate_sc;
            unsigned n = 0;
            while (bk->rate_sc == old_sc && n < 400000) {
                wl[0][0] = wr[0][0] = 0.25f;
                sc_pfx_process(&chan[0], wl[0], wr[0], 1, mode, 0.8f, 0.5f, 1.0f);
                ++n;
            }
            CHECK(bk->rate_sc != old_sc, "%s -> %u: the bank never took the new rate", style_name[mode], to[t]);
            unsigned left = nonzero(bk->buf_l, 96000) + nonzero(bk->buf_r, 96000);
            unsigned apl = nonzero(bk->ap1_l, 298) + nonzero(bk->ap2_l, 746) + nonzero(bk->ap3_l, 1082);
            printf("%s -> %u: bank took the new rate after %u frames; non-zero floats in the rings %u (was %u), allpass %u, pre_cleared %d\n",
                   style_name[mode], to[t], n, left, before, apl, PRE_CLEARED(bk));
            /* the lines up to the new length are empty but for the frame or two that ran after the swap (ring beyond the new
             * length is not used and keeps old data until a larger ring is wanted: it is cleared when that is) */
            unsigned nl = to[t] > 48000 ? 96000 : 48000;
            unsigned in_use = nonzero(bk->buf_l, nl) + nonzero(bk->buf_r, nl);
            CHECK(in_use <= 8, "%s -> %u: %u non-zero floats left in the ring in use", style_name[mode], to[t], in_use);
            CHECK(apl <= 8, "%s -> %u: %u non-zero floats left in the allpass lines", style_name[mode], to[t], apl);
            CHECK(!PRE_CLEARED(bk), "%s -> %u: pre_cleared was not consumed", style_name[mode], to[t]);
        }
}

/* The wanted rate going back or changing again during a clear: the clear finishes or restarts, and the banks end up at the
 * last wanted rate with the lines empty. */
static void test_rate_flips(void)
{
    setup(48000);
    for (unsigned i = 0; i < 400; ++i) cycle(SC_PFX_SPACE, 128, "flip fill");
    set_rate(96000);
    unsigned g = 0;
    while (!CLEARING(&chan[0]) && g++ < 4000 && chan[0].duck < 1.0f) cycle(SC_PFX_SPACE, 128, "flip");
#ifndef CLEAR_ONESHOT
    CHECK(CLEARING(&chan[0]), "flip: the clear never started");
#endif
    for (unsigned i = 0; i < 5; ++i) cycle(SC_PFX_SPACE, 128, "flip");
    set_rate(44100); /* a different rate while clearing: restarts */
    for (unsigned i = 0; i < 5; ++i) cycle(SC_PFX_SPACE, 128, "flip");
    set_rate(48000); /* and back to the rate the banks still have */
    double t = run_until(SC_PFX_SPACE, 128, 48000, 48000, 3.0, "flip");
    CHECK(t > 0, "flip: the banks never came back to 48000");
    for (unsigned c = 0; c < NCH; ++c) {
        CHECK(chan[c].bank[chan[c].current - 1].rate_sc == 1.0f, "flip: bank scale %.3f", chan[c].bank[chan[c].current - 1].rate_sc);
        CHECK(!PRE_CLEARED(&chan[c].bank[chan[c].current - 1]), "flip: pre_cleared left set");
    }
    /* and a later real change still clears and takes effect */
    set_rate(96000);
    t = run_until(SC_PFX_SPACE, 128, 48000, 96000, 3.0, "flip again");
    CHECK(t > 0, "flip: the next change never completed");
    printf("rate flips during a clear: ok\n");
}

int main(void)
{
    test_sequences();
    test_two_banks();
    test_lines_empty();
    test_rate_flips();
    printf("worst bytes written in one channel callback: %zu (limit %u)\n", worst_call, LIMIT);
    printf("worst bytes written by four channels in one cycle: %zu (limit %u)\n", worst_cycle, LIMIT);
    printf("worst sc_pfx_process time: %.1f us (1 frame %.1f, 128 frames %.1f, 225 frames %.1f, 4096 frames %.1f; a 225-frame block is 4688 us at 48 kHz)\n",
           worst_ns / 1000.0, worst_ns_blk[0] / 1000.0, worst_ns_blk[1] / 1000.0, worst_ns_blk[2] / 1000.0, worst_ns_blk[3] / 1000.0);
    if (failures) { printf("%d FAILED\n", failures); return 1; }
    printf("PASS\n");
    return 0;
}
