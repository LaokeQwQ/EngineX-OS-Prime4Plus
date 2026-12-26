/* Auto Mix (#578): the gain of a deck, auto_mix.h.
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_auto_mix.c -lm -o /tmp/t && /tmp/t
 * A deck is read as Engine reads it: in pieces of any length and at any time within the output blocks (Key Lock), or one output frame after the other.
 *   - nothing asked: the sound is the same to the last bit;
 *   - a fade: no step anywhere, also not at the edge of a piece, at every block length; it ends at exactly 1 or 0, in the time it was given;
 *   - two songs together: on the same beat 1.5 dB at the most away from one alone, whether they are alike or not; beside each other as loud as one;
 *   - let go in the middle: back within 90 ms, without a step, and then at exactly 1;
 *   - nothing lasts for ever, a record that is being written is not taken, and one of an earlier Engine neither. */
#include <assert.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include "auto_mix.h"

#define MS 1000000ull
static struct sc_am_deck deck[SC_AM_DECKS];
static struct sc_am_feed feed;
static uint64_t now = 5000 * MS;
static const uint64_t epoch = 4000 * MS;

static uint32_t apart; /* the curve that is asked for */
static void ask(unsigned d, uint32_t kind, uint32_t ms, uint32_t keep)
{
    struct sc_am_want *w = &feed.want[d];
    w->seq |= 1u;
    w->serial++, w->kind = kind, w->ms = ms, w->keep_ms = keep, w->apart = apart, w->posted_ns = now;
    w->seq++;
}
static float told(unsigned d) { float g; memcpy(&g, &feed.told[d].gain_bits, sizeof g); return g; }
static void anew(void)
{
    memset(deck, 0, sizeof deck);
    memset(&feed, 0, sizeof feed);
    now = 5000 * MS;
}

/* One output block of `frames` at `rate`; the deck is read `how` times in it: in pieces (how > 0), in one piece every -how blocks, or by frames (0). */
struct ear { float last; float step, low, high; uint64_t frames; int begun; };
static void hear(struct ear *e, float g)
{
    assert(g >= 0.0f && g <= 1.0f);
    if (e->begun) { const float s = fabsf(g - e->last); if (s > e->step) e->step = s; }
    else e->low = e->high = g;
    e->begun = 1, e->last = g, e->frames++;
    if (g < e->low) e->low = g;
    if (g > e->high) e->high = g;
}
static unsigned blocks;
static void block(struct ear *e, unsigned d, unsigned frames, unsigned rate, int how)
{
    static float l[8192], r[8192];
    sc_am_block(deck, &feed, now, epoch);
    blocks++;
    if (how == 0)
        for (unsigned i = 0; i < frames; i++) {
            float x[2] = {1.0f, -1.0f};
            sc_am_frame(&deck[d], x, 2);
            assert(x[1] == -x[0]);
            hear(e, x[0]);
        }
    else if (how > 0 || blocks % (unsigned)-how == 0) {
        unsigned left = how > 0 ? frames : frames * (unsigned)-how, pieces = how > 0 ? (unsigned)how : 1;
        while (left) {
            unsigned n = pieces > 1 ? 1 + (unsigned)rand() % left : left;
            if (pieces > 1) pieces--;
            for (unsigned i = 0; i < n; i++) l[i] = 1.0f, r[i] = -1.0f;
            float *ch[3] = {l, r, NULL};
            sc_am_planar(&deck[d], ch, 3, n);
            for (unsigned i = 0; i < n; i++) { assert(r[i] == -l[i]); hear(e, l[i]); }
            left -= n;
        }
    }
    now += (uint64_t)frames * 1000000000ull / rate;
}

static void test_nothing_asked(void)
{
    anew();
    for (int with = 0; with < 2; with++)
        for (int n = 0; n < 50; n++) {
            float x[257], y[257], one[2], was[2];
            for (int i = 0; i < 257; i++) x[i] = y[i] = (float)rand() / (float)RAND_MAX * 2e-30f;
            float *ch[1] = {x};
            sc_am_block(deck, with ? &feed : NULL, now, epoch);
            sc_am_planar(&deck[1], ch, 1, 257);
            assert(!memcmp(x, y, sizeof x));
            one[0] = was[0] = x[3], one[1] = was[1] = NAN;
            sc_am_frame(&deck[1], one, 2);
            assert(!memcmp(one, was, sizeof one)); /* not even a multiplication by 1 */
            now += 5 * MS;
        }
    for (unsigned d = 0; d < 4; d++) assert(!feed.told[d].serial);
    puts("auto mix: nothing asked, nothing changed: PASS");
}

static void test_fades(void)
{
    static const struct { unsigned frames, rate; int how; } reads[] = {
        {225, 48000, 0}, {450, 48000, 0}, {256, 44100, 0}, {128, 44100, 0}, {512, 44100, 1}, {225, 48000, -4}, {128, 44100, -4}, {256, 44100, 3}, {256, 44100, 7}};
    for (unsigned k = 0; k < sizeof reads / sizeof *reads; k++)
        for (unsigned ms = 2000; ms <= 32000; ms *= 4) {
            apart = ms == 8000 || k % 2; /* both curves with every kind of read */
            const unsigned f = reads[k].frames, rate = reads[k].rate;
            const int how = reads[k].how;
            const double b = 1000.0 * f / rate;
            anew();
            struct ear in = {0}, out = {0};
            ask(0, SC_AM_SILENT, 1, 15000);
            block(&in, 0, f, rate, 0 * how); /* it stands: one look, nothing is heard of it */
            for (int i = 0; i < (int)(150 / b) + 1; i++) sc_am_block(deck, &feed, now, epoch), now += (uint64_t)(b * MS);
            assert(told(0) == 0.0f && feed.told[0].serial == 1);
            for (int i = 0; i < 40; i++) sc_am_block(deck, &feed, now, epoch), now += (uint64_t)(b * MS); /* it stood for longer than SC_AM_STOOD */
            memset(&in, 0, sizeof in);
            block(&in, 0, f, rate, how), block(&in, 0, f, rate, how), block(&in, 0, f, rate, how), block(&in, 0, f, rate, how);
            assert(in.begun && in.high == 0.0f); /* the first sample it plays is silent */
            ask(0, SC_AM_IN, ms, 0);
            const uint64_t begin = now;
            while (now - begin < (uint64_t)ms * MS / 2) block(&in, 0, f, rate, how);
            assert(fabsf(told(0) - sc_am_curve(0.5f, apart)) < 0.01f);
            while (now - begin < (uint64_t)ms * MS + (uint64_t)(12 * b * MS)) block(&in, 0, f, rate, how);
            /* the steepest part of the curve is 1.27 / length (1.58 for the other one); a step from one sample to the next is no more than four times that (reads come in bursts),
             * and -90 dB where a sum of steps is set on its goal */
            const float steep = (apart ? 1.58f : 1.27f) / ((float)ms * 0.001f * (float)rate);
            if (!(in.step < 5.5f * steep + 3e-5f)) { printf("frames %u how %d ms %u: a step of %g, steep %g\n", f, how, ms, in.step, steep); assert(0); }
            assert(in.last == 1.0f);

            memset(&out, 0, sizeof out);
            ask(0, SC_AM_OUT, ms, 3000);
            const uint64_t from = now;
            while (now - from < (uint64_t)ms * MS + (uint64_t)(12 * b * MS)) block(&out, 0, f, rate, how);
            if (out.last != 0.0f || !(out.step < 5.5f * steep + 3e-5f)) { printf("frames %u how %d ms %u: out to %.9g, a step of %g, steep %g\n", f, how, ms, out.last, out.step, steep); assert(0); }
            while (now - from < (uint64_t)(ms + 2800) * MS) block(&out, 0, f, rate, how);
            assert(out.last == 0.0f);
            while (now - from < (uint64_t)(ms + 3200) * MS) block(&out, 0, f, rate, how);
            if (out.last != 1.0f) { printf("frames %u how %d ms %u: still at %.9g, to %.9g\n", f, how, ms, out.last, sc_am_to(&deck[0])); assert(0); } /* nobody asked for it any more */
        }
    puts("auto mix: fades without a step, to the end: PASS");
}

static void test_level(void)
{
    float low = 9, high = 0;
    for (int i = 0; i <= 1000; i++) {
        const float x = (float)i / 1000, a = sc_am_curve(x, 0), b = sc_am_curve(1 - x, 0), c = sc_am_curve(x, 1), d = sc_am_curve(1 - x, 1);
        const float strange = sqrtf(a * a + b * b), alike = a + b;
        if (strange < low) low = strange;
        if (alike > high) high = alike;
        assert(fabsf(sqrtf(c * c + d * d) - 1.0f) < 1e-4f); /* songs that are not on the same beat: no hole at all */
        if (i) assert(i < 990 ? c > sc_am_curve((float)(i - 1) / 1000, 1) : c >= sc_am_curve((float)(i - 1) / 1000, 1)); /* a sine is flat at its top */
        assert(fabsf(sc_am_sin(x) - sinf((float)M_PI / 2 * x)) < 1e-5f);
        if (i) assert(a > sc_am_curve((float)(i - 1) / 1000, 0));
    }
    printf("auto mix: two songs with nothing in common %.2f dB, two equal ones %+.2f dB: ", 20 * log10f(low), 20 * log10f(high));
    assert(20 * log10f(low) > -1.55f && 20 * log10f(high) < 1.55f);
    puts("PASS");
}

static void test_let_go(void)
{
    static const int hows[] = {0, 1, -4, 5};
    for (unsigned k = 0; k < 4; k++)
        for (unsigned at = 100; at < 8000; at += 790)
            for (uint32_t kind = SC_AM_IN; kind <= SC_AM_OUT; kind++) {
                anew();
                struct ear e = {0};
                if (kind == SC_AM_IN) ask(2, SC_AM_SILENT, 1, 9000);
                for (int i = 0; i < 60; i++) block(&e, 2, 256, 44100, hows[k]);
                ask(2, kind, 8000, 8000);
                const uint64_t begin = now;
                while (now - begin < at * MS) block(&e, 2, 256, 44100, hows[k]);
                memset(&e, 0, sizeof e);
                block(&e, 2, 256, 44100, hows[k]);
                ask(2, SC_AM_FREE, 0, 0);
                const uint64_t from = now;
                while (now - from < 90 * MS) block(&e, 2, 256, 44100, hows[k]);
                assert(e.last > 0.99f);
                while (now - from < 150 * MS) block(&e, 2, 256, 44100, hows[k]);
                assert(e.last == 1.0f);
                assert(e.step <= 1.0f / SC_AM_EDGE + 1e-6f && e.step < 0.0035f); /* -49 dB at the most from one sample to the next */
            }
    puts("auto mix: let go in the middle: PASS");
}

static void test_records(void)
{
    anew();
    struct ear e = {0};
    ask(3, SC_AM_OUT, 1000, 0);
    feed.want[3].posted_ns = epoch - 1; /* for an earlier Engine */
    block(&e, 3, 256, 44100, 1);
    assert(!feed.told[3].serial && deck[3].kind == SC_AM_FREE);
    ask(3, SC_AM_OUT, 1000, 0);
    feed.want[3].seq |= 1u; /* being written */
    block(&e, 3, 256, 44100, 1);
    assert(!feed.told[3].serial);
    feed.want[3].seq++;
    block(&e, 3, 256, 44100, 1);
    assert(feed.told[3].serial == feed.want[3].serial && deck[3].kind == SC_AM_OUT);
    ask(3, 99, 1000, 0); /* a kind nobody knows */
    block(&e, 3, 256, 44100, 1);
    assert(feed.told[3].serial != feed.want[3].serial && deck[3].kind == SC_AM_OUT);
    ask(3, SC_AM_OUT, 0xffffffffu, 0xffffffffu); /* no time is longer than three minutes */
    block(&e, 3, 256, 44100, 1);
    assert(deck[3].ms == SC_AM_LONGEST_MS && deck[3].keep_ms == SC_AM_LONGEST_MS);
    for (unsigned d = 0; d < 3; d++) assert(!feed.told[d].serial);
    ask(3, SC_AM_IN, 0, 0);
    for (int i = 0; i < 40; i++) block(&e, 3, 256, 44100, 1);
    assert(e.last == 1.0f);
    anew(); /* a deck that stands while it is asked, and plays much later: no blip of the level it had before */
    for (int i = 0; i < 5; i++) block(&e, 1, 256, 44100, 0);
    ask(1, SC_AM_SILENT, 1, 60000);
    for (int i = 0; i < 100; i++) sc_am_block(deck, &feed, now, epoch), now += 6 * MS;
    memset(&e, 0, sizeof e);
    block(&e, 1, 256, 44100, 0);
    assert(e.high == 0.0f);
    puts("auto mix: records: PASS");
}

int main(void)
{
    srand(578);
    setvbuf(stdout, NULL, _IOLBF, 0);
    test_nothing_asked();
    test_fades();
    test_level();
    test_let_go();
    test_records();
    return 0;
}
