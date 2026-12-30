/* Auto Mix (#578): the gain of a deck, auto_mix.h.
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_auto_mix.c -lm -o /tmp/t && /tmp/t
 * A deck is read as Engine reads it: in pieces of any length and at any time within the output blocks (Key Lock), or one output frame after the other.
 *   - nothing asked: the sound is the same to the last bit;
 *   - a fade: no step anywhere, also not at the edge of a piece, at every block length; it ends at exactly 1 or 0, in the time it was given;
 *   - two songs together: on the same beat 1.5 dB at the most away from one alone, whether they are alike or not; beside each other as loud as one;
 *   - let go in the middle: back within 90 ms, without a step, and then at exactly 1;
 *   - nothing lasts for ever, a record that is being written is not taken, and one of an earlier Engine neither.
 * Auto Mix Style "EQ" (auto_mix_eq.h), at 8 to 192 kHz:
 *   - an "out" that has just begun gives back its input to the last bit, and so does a deck again after it;
 *   - with the bass out, everything below 120 Hz is 30 dB and more down; the other bands are where the curves put them;
 *   - the basses change hands on the frame asked for, in either direction, and are never both above half;
 *   - two songs through a transition: the loudness of every bar within 1 dB of the songs alone, no sample more than 1 dB above the louder one;
 *   - taken over in the middle: the full sound of the deck after the 60 ms of the way back and two blocks of 6 ms, no click;
 *   - jumps, a loop, backwards, a deck that stands: nothing rings on, nothing grows, no number too small for the processor. */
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
static uint32_t eq_rate, eq_swap, eq_light; /* EQ style: what goes with the next "in" or "out" */
static int eq_plain; /* gain_at without the shelves */
static void ask(unsigned d, uint32_t kind, uint32_t ms, uint32_t keep)
{
    struct sc_am_want *w = &feed.want[d];
    w->seq |= 1u;
    w->serial++, w->kind = kind, w->ms = ms, w->keep_ms = keep, w->apart = apart, w->posted_ns = now;
    feed.eq[d] = (struct sc_am_eq_want){.serial = w->serial, .rate = eq_rate, .swap = eq_swap, .light = eq_light};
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

/* ---- the EQ style ---- */
enum { EQ_BLOCK = 256 };
/* One deck's sound, block by block, as with Key Lock (or frame by frame, without): in, its own samples from frame `pos` on. */
struct play { unsigned d; uint32_t rate; int single; double pos; };
static void play_block(struct play *p, const float *in, float *out, unsigned n)
{
    static float l[EQ_BLOCK], r[EQ_BLOCK];
    for (unsigned i = 0; i < n; i++) l[i] = r[i] = in[i];
    if (p->single)
        for (unsigned i = 0; i < n; i++) {
            float two[2] = {l[i], r[i]};
            sc_am_frame_at(&deck[p->d], two, 2, p->pos + i);
            l[i] = two[0], r[i] = two[1];
        }
    else {
        float *ch[2] = {l, r};
        sc_am_planar_at(&deck[p->d], ch, 2, n, p->pos);
    }
    for (unsigned i = 0; i < n; i++) { assert(l[i] == r[i] && isfinite(l[i])); out[i] = l[i]; }
    p->pos += n;
}
static void next_block(void) { sc_am_block(deck, &feed, now, epoch); }
static void on(uint32_t rate) { now += (uint64_t)EQ_BLOCK * 1000000000ull / rate; }

static const uint32_t rates[] = {8000, 44100, 48000, 96000, 192000};

/* The gain of a sine through the deck, over the second half of `seconds`, in the state the want left it in after `after` ms. */
static float gain_at(float hz, uint32_t rate, uint32_t kind, uint32_t ms, uint32_t swap, double after_ms)
{
    anew();
    struct play p = {.d = 0, .rate = rate};
    eq_rate = eq_plain ? 0 : rate, eq_swap = swap;
    float in[EQ_BLOCK], out[EQ_BLOCK];
    if (kind == SC_AM_IN) ask(0, SC_AM_SILENT, 1, 60000);
    for (int i = 0; i < 40; i++) next_block(), on(rate);
    ask(0, kind, ms, 60000);
    const uint64_t begin = now;
    /* to the moment that is wanted, and there the clock of the fade stands while the sine is measured */
    while ((double)(now - begin) / 1e6 < after_ms) {
        next_block();
        for (int i = 0; i < EQ_BLOCK; i++) in[i] = sinf((float)(2 * M_PI * hz * (p.pos + i) / rate));
        play_block(&p, in, out, EQ_BLOCK);
        on(rate);
    }
    double e_in = 0, e_out = 0;
    const int most = (int)(0.6 * rate / EQ_BLOCK) + 4;
    for (int k = 0; k < most; k++) {
        next_block();
        for (int i = 0; i < EQ_BLOCK; i++) in[i] = sinf((float)(2 * M_PI * hz * (p.pos + i) / rate));
        play_block(&p, in, out, EQ_BLOCK);
        if (k >= most / 2)
            for (int i = 0; i < EQ_BLOCK; i++) e_in += (double)in[i] * in[i], e_out += (double)out[i] * out[i];
    }
    eq_rate = 0;
    return (float)(10 * log10(e_out / e_in + 1e-30));
}

static void test_eq_rest(void)
{
    for (unsigned k = 0; k < sizeof rates / sizeof *rates; k++)
        for (int single = 0; single < 2; single++) {
            const uint32_t rate = rates[k];
            anew();
            struct play p = {.d = 1, .rate = rate, .single = single};
            float in[EQ_BLOCK], out[EQ_BLOCK];
            eq_rate = rate, eq_swap = 0x7fffffff;
            ask(1, SC_AM_OUT, 8000, 8000);
            next_block(); /* the first block of the transition: everything whole */
            for (int i = 0; i < EQ_BLOCK; i++) in[i] = (float)rand() / (float)RAND_MAX - 0.5f;
            play_block(&p, in, out, EQ_BLOCK);
            assert(!memcmp(in, out, sizeof in) && deck[1].engaged);
            for (int b = 0; b < (int)(2.0 * rate / EQ_BLOCK); b++) on(rate), next_block(), play_block(&p, in, out, EQ_BLOCK);
            assert(memcmp(in, out, sizeof in));
            eq_rate = 0;
            ask(1, SC_AM_FREE, 0, 0);
            for (int b = 0; b < (int)(0.09 * rate / EQ_BLOCK) + 2; b++) on(rate), next_block(), play_block(&p, in, out, EQ_BLOCK);
            assert(!memcmp(in, out, sizeof in) && !deck[1].engaged);
            /* EQ Light begins the same way: a song with its bass, at the start of its fade, is the input. */
            eq_rate = rate, eq_light = 1, eq_swap = 0x7fffffff;
            ask(1, SC_AM_OUT, 8000, 8000);
            next_block();
            play_block(&p, in, out, EQ_BLOCK);
            eq_rate = 0, eq_light = 0;
            assert(!memcmp(in, out, sizeof in) && deck[1].engaged);
        }
    puts("auto mix EQ: at rest the input, to the last bit: PASS");
}

static void test_eq_bands(void)
{
    static const float low[] = {20, 40, 60, 80, 100, 120};
    for (unsigned k = 0; k < sizeof rates / sizeof *rates; k++) {
        const uint32_t rate = rates[k];
        const uint32_t at = 100 * rate; /* far behind the test */
        float worst = -999, worst_in = -999;
        for (unsigned f = 0; f < sizeof low / sizeof *low; f++) {
            /* the old song after its bass has gone, a moment after it began: mids and highs still whole, so 30 dB under them */
            float g = gain_at(low[f], rate, SC_AM_OUT, 180000, 0, 100);
            if (g > worst) worst = g;
            g = gain_at(low[f], rate, SC_AM_IN, 180000, at, 100); /* the new song before its bass */
            if (g > worst_in) worst_in = g;
        }
        /* and its own bass is whole, the mids still to come */
        const float whole = gain_at(60, rate, SC_AM_OUT, 180000, at, 100), mids = gain_at(1000, rate, SC_AM_OUT, 180000, 0, 100);
        printf("auto mix EQ at %6u Hz: below 120 Hz at the most %.1f dB (going), %.1f dB (coming); 60 Hz whole %+.2f dB, 1 kHz %+.2f dB\n",
               (unsigned)rate, worst, worst_in, whole, mids);
        assert(worst <= -30.0f && worst_in <= -30.0f && fabsf(whole) < 0.3f && fabsf(mids) < 0.5f);
    }
    puts("auto mix EQ: the bass out is 30 dB and more down: PASS");
}

static void test_eq_swap(void)
{
    for (unsigned k = 0; k < sizeof rates / sizeof *rates; k++) {
        const uint32_t rate = rates[k];
        const double swap = 3.0 * rate, over = (double)SC_AM_SWAP_S * rate;
        const float per = (float)(1.0 / over);
        assert(sc_am_bass_at(SC_AM_EQ_IN, swap, swap, per) == 1.0f && sc_am_bass_at(SC_AM_EQ_IN, swap - over - 1, swap, per) == 0.0f);
        assert(sc_am_bass_at(SC_AM_EQ_OUT, swap, swap, per) == 0.0f && sc_am_bass_at(SC_AM_EQ_OUT, swap - over - 1, swap, per) == 1.0f);
        for (double pos = swap - 2 * over; pos < swap + over; pos += over / 97) {
            const float a = sc_am_bass_at(SC_AM_EQ_IN, pos, swap, per), b = sc_am_bass_at(SC_AM_EQ_OUT, pos, swap, per);
            const float ga = a * a * a * a, gb = b * b * b * b;
            assert(!(ga > 0.5f && gb > 0.5f));
        }
        /* In the sound: a 60 Hz tone on both decks, frame for frame, with and without Key Lock. Whole on the old one up to the place, whole on the new
         * one from it, whatever the clock and the pieces do. */
        for (int single = 0; single < 2; single++) {
            anew();
            struct play was = {.d = 0, .rate = rate, .single = single}, is = {.d = 1, .rate = rate, .single = single};
            static float a[5 * 192000 + EQ_BLOCK], b[5 * 192000 + EQ_BLOCK];
            float in[EQ_BLOCK];
            eq_rate = rate, eq_swap = (uint32_t)swap;
            ask(1, SC_AM_SILENT, 1, 60000);
            for (int i = 0; i < 40; i++) next_block(), on(rate);
            ask(0, SC_AM_OUT, 6000, 8000);
            ask(1, SC_AM_IN, 6000, 0);
            for (unsigned n = 0; n + EQ_BLOCK <= (unsigned)(5 * rate); n += EQ_BLOCK) {
                next_block();
                for (int i = 0; i < EQ_BLOCK; i++) in[i] = sinf((float)(2 * M_PI * 60.0 * (was.pos + i) / rate));
                play_block(&was, in, a + n, EQ_BLOCK);
                play_block(&is, in, b + n, EQ_BLOCK);
                on(rate);
            }
            eq_rate = 0;
            /* the loudest sample of a half-wave before and behind the place */
            const long p = (long)swap, half = (long)(rate / 120);
            float old_before = 0, old_after = 0, new_before = 0, new_after = 0;
            for (long i = p - (long)over - 2 * half; i < p - (long)over; i++) { if (fabsf(a[i]) > old_before) old_before = fabsf(a[i]); if (fabsf(b[i]) > new_before) new_before = fabsf(b[i]); }
            for (long i = p + half; i < p + 3 * half; i++) { if (fabsf(a[i]) > old_after) old_after = fabsf(a[i]); if (fabsf(b[i]) > new_after) new_after = fabsf(b[i]); }
            if (!(old_before > 0.9f && old_after < 0.06f && new_before < 0.06f && new_after > 0.9f)) {
                printf("swap at %u Hz, single %d: old %.3f then %.3f, new %.3f then %.3f\n", (unsigned)rate, single, old_before, old_after, new_before, new_after);
                assert(0);
            }
        }
    }
    puts("auto mix EQ: the basses change hands on their place: PASS");
}

/* Continue can put the next song on the faded-out deck while the page is stalled.
 * Its position goes back to zero, but the old fade's eight-second hold is still in force. */
static void test_out_hold_with_next_song(void)
{
    const unsigned rate = 48000;
    const uint64_t fade = 4000 * MS, hold = 8000 * MS;
    for (int style = 0; style < 3; style++) {
        for (int single = 0; single < 2; single++) {
            anew();
            struct play p = {.d = 0, .rate = rate, .single = single};
            float in[EQ_BLOCK], out[EQ_BLOCK], peak = 0.0f;
            int replaced = 0;
            eq_rate = style ? rate : 0, eq_swap = 2 * rate, eq_light = style == 2;
            ask(0, SC_AM_OUT, 4000, 8000);
            const uint64_t begin = now;
            while (now - begin < fade + hold + 100 * MS) {
                const uint64_t elapsed = now - begin;
                if (!replaced && elapsed >= fade + 500 * MS) {
                    p.pos = 0.0;
                    replaced = 1;
                }
                next_block();
                for (int i = 0; i < EQ_BLOCK; i++) in[i] = sinf((float)(2 * M_PI * 50.0 * (p.pos + i) / rate));
                play_block(&p, in, out, EQ_BLOCK);
                if (replaced && elapsed < fade + hold)
                    for (int i = 0; i < EQ_BLOCK; i++) peak = fmaxf(peak, fabsf(out[i]));
                on(rate);
            }
            printf("auto mix hold after load: style %d, single %d, peak %.6f\n", style, single, peak);
            assert(peak < 1e-6f);
            assert(memcmp(in, out, sizeof in) == 0); /* the normal release is not prolonged */
        }
    }
    eq_rate = eq_light = 0;
}

static void test_eq_let_go(void)
{
    for (unsigned at = 100; at < 8000; at += 530)
        for (uint32_t kind = SC_AM_IN; kind <= SC_AM_OUT; kind++)
            for (int single = 0; single < 2; single++) {
                const uint32_t rate = 44100;
                anew();
                struct play p = {.d = 2, .rate = rate, .single = single};
                float in[EQ_BLOCK], out[EQ_BLOCK], last = 0, step = 0;
                eq_rate = rate, eq_swap = 4 * rate;
                if (kind == SC_AM_IN) ask(2, SC_AM_SILENT, 1, 60000);
                for (int i = 0; i < 40; i++) next_block(), on(rate);
                ask(2, kind, 8000, 8000);
                const uint64_t begin = now;
                uint64_t from = 0;
                for (;;) {
                    if (!from && now - begin >= at * MS) { eq_rate = 0; ask(2, SC_AM_FREE, 0, 0); from = now; }
                    next_block();
                    for (int i = 0; i < EQ_BLOCK; i++) in[i] = 0.5f * sinf((float)(2 * M_PI * 70.0 * (p.pos + i) / rate)) + 0.3f * sinf((float)(2 * M_PI * 900.0 * (p.pos + i) / rate));
                    play_block(&p, in, out, EQ_BLOCK);
                    for (int i = 0; i < EQ_BLOCK; i++) {
                        if (from && fabsf(out[i] - last) > step) step = fabsf(out[i] - last);
                        last = out[i];
                    }
                    on(rate);
                    if (from && now - from >= 75 * MS) break; /* 60 ms on the way, and a block that the deck hears it late */
                }
                next_block();
                for (int i = 0; i < EQ_BLOCK; i++) in[i] = 0.5f * sinf((float)(2 * M_PI * 70.0 * (p.pos + i) / rate)) + 0.3f * sinf((float)(2 * M_PI * 900.0 * (p.pos + i) / rate));
                play_block(&p, in, out, EQ_BLOCK);
                /* then: the deck's own sound; on the way there no step steeper than the song's own (0.043 a sample) and a half */
                if (memcmp(in, out, sizeof in) || !(step < 0.066f) || deck[2].engaged) {
                    printf("let go at %u ms, kind %u, single %d: %s, step %g, engaged %d, %g for %g\n", at, (unsigned)kind, single, memcmp(in, out, sizeof in) ? "differs" : "same", step, deck[2].engaged, out[0], in[0]);
                    assert(0);
                }
            }
    eq_rate = 0;
    puts("auto mix EQ: taken over, the full sound again without a click: PASS");
}

static void test_eq_bad_places(void)
{
    for (unsigned k = 0; k < sizeof rates / sizeof *rates; k++) {
        const uint32_t rate = rates[k];
        anew();
        struct play p = {.d = 3, .rate = rate};
        float in[EQ_BLOCK], out[EQ_BLOCK], peak = 0;
        eq_rate = rate, eq_swap = rate;
        ask(3, SC_AM_OUT, 2000, 8000);
        for (int b = 0; b < (int)(1.5 * rate / EQ_BLOCK); b++) {
            if (b % 7 == 3) p.pos = rand() % (int)(3 * rate);        /* jumps and a loop, across the place and back */
            if (b % 11 == 5) p.pos = rate - 100;
            if (b % 13 == 7) p.pos -= 2 * EQ_BLOCK;                 /* backwards */
            if (b % 17 == 9) p.pos -= EQ_BLOCK;                     /* stands */
            next_block();
            for (int i = 0; i < EQ_BLOCK; i++) in[i] = (float)rand() / (float)RAND_MAX * 2 - 1;
            play_block(&p, in, out, EQ_BLOCK);
            for (int i = 0; i < EQ_BLOCK; i++) if (fabsf(out[i]) > peak) peak = fabsf(out[i]);
            on(rate);
        }
        assert(peak < 2.5f);
        /* silence: what rings is gone at once, and no number stays that is too small for the processor */
        memset(in, 0, sizeof in);
        for (int b = 0; b < (int)(0.2 * rate / EQ_BLOCK) + 2; b++) next_block(), play_block(&p, in, out, EQ_BLOCK), on(rate);
        for (int i = 0; i < EQ_BLOCK; i++) assert(fabsf(out[i]) < 1e-6f);
        const float *z = &deck[3].eq.z[0][0][0][0];
        for (unsigned i = 0; i < 12; i++) assert(z[i] == 0.0f || fabsf(z[i]) > 1e-30f);
    }
    eq_rate = 0;
    puts("auto mix EQ: jumps, loops, backwards, standing, silence: PASS");
}

/* Two songs on the same beat, 120 BPM at 44.1 kHz: a kick on every beat, a bass note between, a chord in the middle of the spectrum and hats. */
enum { BEAT = 22050, LEVEL_BARS = 24, LEVEL_FRAMES = LEVEL_BARS * 4 * BEAT };
static void level_song(float *x, int which)
{
    static const float roots[2][3] = {{330.0f, 415.3f, 494.0f}, {293.7f, 370.0f, 440.0f}};
    unsigned seed = which ? 991u : 13u;
    float was = 0;
    for (long i = 0; i < LEVEL_FRAMES; i++) {
        const long in_beat = i % BEAT, half = (i + BEAT / 2) % BEAT;
        const double t = (double)in_beat / 44100, u = (double)half / 44100, at = (double)i / 44100;
        seed = seed * 1103515245u + 12345u;
        const float noise = (float)(seed >> 16 & 0x7fff) / 16384.0f - 1.0f;
        float v = (float)(0.45 * sin(2 * M_PI * 55 * t) * exp(-18 * t));
        v += (float)(0.16 * sin(2 * M_PI * (which ? 98 : 82) * u) * exp(-7 * u) * (u < 0.2 ? 1 : 0));
        for (int k = 0; k < 3; k++) v += (float)(0.035 * sin(2 * M_PI * roots[which][k] * at));
        v += (float)((noise - was) * 0.06 * exp(-60 * u));
        was = noise;
        x[i] = v;
    }
}
static double bar_rms(const float *x, long at)
{
    double e = 0;
    for (long i = at; i < at + 4 * BEAT; i++) e += (double)x[i] * x[i];
    return sqrt(e / (4 * BEAT));
}
static float most_in(const float *x, long at, long n)
{
    float m = 0;
    for (long i = at; i < at + n; i++)
        if (fabsf(x[i]) > m) m = fabsf(x[i]);
    return m;
}

/* Two songs through 2 to 16 bars, in one style (0 EQ, 1 EQ Light, 2 the plain fade): a bar beside one alone, lowest and highest, and the loudest
 * sample beside the louder song. */
static void level_of(int style, double *low_, double *high_, double *loud_)
{
    static float a[LEVEL_FRAMES], b[LEVEL_FRAMES], mix[LEVEL_FRAMES];
    level_song(a, 0), level_song(b, 1);
    double lowest = 9, highest = -9, loudest = -9;
    for (int bars = 2; bars <= 16; bars *= 2)
        for (int late = 0; late <= bars; late += bars) { /* the basses on the middle, and at three quarters */
            const long from = 4 * 4 * BEAT, to = from + bars * 4 * BEAT;
            const uint32_t ms = (uint32_t)((to - from) * 1000 / 44100);
            anew();
            struct play was = {.d = 0, .rate = 44100}, is = {.d = 1, .rate = 44100};
            float in[EQ_BLOCK], out[EQ_BLOCK];
            eq_rate = 0;
            ask(1, SC_AM_SILENT, 1, 60000);
            for (int i = 0; i < 40; i++) next_block(), on(44100);
            /* The new song begins with the transition, at its first beat; the blocks begin with the old song's first sample. */
            is.pos = -(double)from;
            const long end = to + 4 * 4 * BEAT;
            for (long f = 0; f < end; f += EQ_BLOCK) {
                const unsigned n = end - f < EQ_BLOCK ? (unsigned)(end - f) : EQ_BLOCK;
                if (f <= from && from < f + EQ_BLOCK) {
                    eq_rate = style < 2 ? 44100 : 0;
                    eq_light = style == 1;
                    eq_swap = (uint32_t)(from + (bars * 2 + late) * BEAT);
                    ask(0, SC_AM_OUT, ms, 8000);
                    eq_swap = (uint32_t)((bars * 2 + late) * BEAT);
                    ask(1, SC_AM_IN, ms, 0);
                    eq_rate = 0, eq_light = 0;
                }
                next_block();
                play_block(&was, a + f, out, n);
                for (unsigned i = 0; i < n; i++) mix[f + i] = out[i];
                for (unsigned i = 0; i < n; i++) in[i] = is.pos + i >= 0 ? b[(long)is.pos + i] : 0.0f;
                play_block(&is, in, out, n);
                for (unsigned i = 0; i < n; i++) mix[f + i] += out[i];
                on(44100);
            }
            const double one = bar_rms(a, 0), two = bar_rms(b, 0);
            for (long k = from - 4 * BEAT + BEAT / 2; k < to; k += BEAT / 2) {
                const double r = bar_rms(mix, k), low = 20 * log10(r / (one < two ? one : two)), high = 20 * log10(r / (one > two ? one : two));
                if (low < lowest) lowest = low;
                if (high > highest) highest = high;
            }
            for (long k = from; k < to; k += BEAT) {
                const float alone = fmaxf(most_in(a, k, BEAT), most_in(b, k - from, BEAT));
                const double over = 20 * log10(most_in(mix, k, BEAT) / alone);
                if (over > loudest) loudest = over;
            }
        }
    *low_ = lowest, *high_ = highest, *loud_ = loudest;
}

static void test_eq_level(void)
{
    double lowest, highest, loudest;
    level_of(0, &lowest, &highest, &loudest);
    printf("auto mix EQ: two songs through 2 to 16 bars, a bar %+.2f to %+.2f dB beside one alone, the loudest sample %+.2f dB: ", lowest, highest, loudest);
    assert(lowest > -1.0 && highest < 1.0 && loudest < 1.0);
    puts("PASS");
}

/* EQ Light: beside a fade of equal power at the same moment, only the bass of the side that does not have it is down, and by 6 dB; so the two basses
 * do not add up, and a bar is within a decibel of a song alone. */
static float gain_of(int plain, float hz, uint32_t rate, uint32_t kind, uint32_t swap)
{
    eq_plain = plain, eq_light = !plain, apart = plain; /* the volume of EQ Light is the curve of equal power */
    const float g = gain_at(hz, rate, kind, 8000, swap, 4000);
    eq_plain = 0, eq_light = 0, apart = 0;
    return g;
}
static void test_light(void)
{
    static const uint32_t at_rate[] = {44100, 48000, 96000};
    for (unsigned k = 0; k < sizeof at_rate / sizeof *at_rate; k++) {
        const uint32_t rate = at_rate[k], never = 1000 * rate;
        for (int k2 = 0; k2 < 2; k2++) {
            const uint32_t kind = k2 ? SC_AM_OUT : SC_AM_IN, has = k2 ? never : 0, not = k2 ? 0 : never;
            const float down = gain_of(0, 60, rate, kind, not) - gain_of(1, 60, rate, kind, not), own = gain_of(0, 60, rate, kind, has) - gain_of(1, 60, rate, kind, has);
            const float mids = gain_of(0, 1000, rate, kind, not) - gain_of(1, 1000, rate, kind, not), highs = gain_of(0, 8000, rate, kind, not) - gain_of(1, 8000, rate, kind, not);
            printf("auto mix EQ Light at %6u Hz, %s: 60 Hz %+.2f dB beside the plain fade without the bass, %+.2f dB with it; 1 kHz %+.2f dB, 8 kHz %+.2f dB\n",
                   (unsigned)rate, k2 ? "going " : "coming", down, own, mids, highs);
            assert(down > -6.6f && down < -5.4f && fabsf(own) < 0.2f && fabsf(mids) < 0.6f && fabsf(highs) < 0.2f);
        }
    }
    double low, high, loud, fade_low, fade_high, fade_loud;
    level_of(1, &low, &high, &loud);
    level_of(2, &fade_low, &fade_high, &fade_loud);
    printf("auto mix EQ Light: a bar %+.2f to %+.2f dB beside one alone (the plain fade %+.2f to %+.2f), the loudest sample %+.2f dB (%+.2f)\n", low, high, fade_low, fade_high, loud, fade_loud);
    assert(low > -1.6 && high < 1.0 && loud < 1.0); /* lowest where the change comes late and the new song has bass all the same */
    puts("PASS");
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
    test_eq_rest();
    test_eq_bands();
    test_eq_swap();
    test_out_hold_with_next_song();
    test_eq_let_go();
    test_eq_bad_places();
    test_eq_level();
    test_light();
    return 0;
}
