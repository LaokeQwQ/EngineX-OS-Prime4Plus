/* EngineX's own Stems FX (#511), as plain DSP: when the echo of a part starts, how loud each repeat is, when it is over, that no edge of it
 * clicks, that it stays on the beat when the deck jumps, and that Engine's Stems reader is never sent back for it.
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_stem_fx.c -lm -o /tmp/t && /tmp/t
 *   arm-linux-gnueabihf-gcc -std=gnu11 -O2 -static ... (the deck's ABI) */
#include "stem_fx.h"
#include <assert.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define RATE 48000
#define BLOCK 558 /* what a deck reads at a time */

static double part_hz = 1400.0;
/* the part in the track: a steady tone whose period does not fit a beat, so a wrong seam is a jump */
static float part(int64_t t, int ch) { return t < 0 ? 0.0f : (ch ? 0.1f : 0.2f) * (float)sin(2 * M_PI * fmod(part_hz * (double)t / RATE, 1.0)); }

static int refuse; /* the Stems are not in memory */
static uint32_t copied; /* frames of part 0 that were asked for */
static int64_t furthest; /* and the first frame nobody asked for yet: the reader is never sent back */
static int back;
static unsigned from_track(void *from, int64_t at, uint32_t n, float *const to[8]) {
    assert(!from && n && n <= SC_SFX_PIECE && at > -1000000);
    back += at < furthest;
    furthest = at + n;
    if (to[0]) copied += n;
    if (refuse) return 0;
    for (unsigned c = 0; c < 8; c++) for (uint32_t i = 0; to[c] && i < n; i++) to[c][i] = c < 2 ? part(at + i, (int)c) : 0.0f;
    return 15;
}
static struct sc_sfx_tape tape;
static struct sc_sfx_part parts[SC_SFX_PARTS];
#define echo parts[0]
static void fresh(void) {
    static float *ring;
    if (!ring) ring = malloc(sc_sfx_bytes());
    memset(ring, 0x40, sc_sfx_bytes()); /* what an earlier track left, 3.0 in every frame: must never be heard */
    memset(&tape, 0, sizeof tape);
    memset(parts, 0, sizeof parts);
    for (unsigned c = 0; c < 8; c++) tape.side[c] = ring + c * SC_SFX_RING;
    sc_sfx_forget(&tape);
    furthest = INT64_MIN;
}
static void hear(int64_t at, uint32_t n) { sc_sfx_hear(&tape, parts, at, n, from_track, NULL); }
static void start(uint32_t beat, float gain) { sc_sfx_start(&echo, beat, gain, tape.total); }
/* One block of the deck, read from frame `at` of the track: the echo alone, to x. */
static void block(int64_t at, uint32_t n, float *x) {
    float l[8192] = {0}, r[8192] = {0};
    hear(at, n);
    sc_sfx_add(&echo, &tape, 0, tape.total - n, l, r, n);
    for (uint32_t j = 0; j < n; j++) { x[2 * j] = l[j]; x[2 * j + 1] = r[j]; }
}

/* The echo alone, from a pad pressed at frame `at` of the track, `n` frames long, rendered in blocks; cut_at: the part comes back there;
 * hole: so many frames before the press, 3000 long, the Stems were not in memory. */
static float *render(uint32_t beat, int64_t at, uint32_t n, uint32_t size, int64_t cut_at, float gain, uint32_t hole, uint32_t *ends) {
    float *x = calloc(n, 2 * sizeof *x);
    fresh();
    hear(at - 100000, 100000 - hole);
    refuse = hole > 0;
    if (hole) hear(at - hole, 3000);
    refuse = 0;
    if (hole) hear(at - hole + 3000, hole - 3000);
    start(beat, gain);
    *ends = 0;
    copied = 0;
    for (uint32_t i = 0; i < n; i += size) {
        uint32_t k = n - i < size ? n - i : size;
        if (cut_at >= 0 && (int64_t)i >= cut_at) sc_sfx_cut(&echo);
        block(at + i, k, x + 2 * (size_t)i);
        if (!echo.beat && !*ends) *ends = i + k;
    }
    return x;
}

static double level(const float *x, uint32_t from, uint32_t n) {
    double e = 0;
    for (uint32_t i = from; i < from + n; i++) e += x[2 * i] * x[2 * i];
    return sqrt(e / n);
}
/* The largest step between two samples, over what the part itself does. */
static double step(const float *x, uint32_t from, uint32_t to) {
    double w = 0;
    for (uint32_t i = from ? from : 1; i < to; i++) {
        double d = fabs((double)x[2 * i] - x[2 * i - 2]);
        if (d > w) w = d;
    }
    return w;
}

static void test_beat(void) {
    assert(sc_sfx_beat(120, 48000) == 24000 && sc_sfx_beat(126.846405, 48000) == 22705 && sc_sfx_beat(120, 44100) == 22050);
    assert(sc_sfx_beat(50, 48000) == 28800 && sc_sfx_beat(174, 44100) == 15207); /* a long beat is halved */
    assert(sc_sfx_beat(300, 44100) == 8820 && sc_sfx_beat(390, 8000) == 9846);
    assert(!sc_sfx_beat(0, 48000) && !sc_sfx_beat(NAN, 48000) && !sc_sfx_beat(120, 0) && !sc_sfx_beat(1e9, 48000) && !sc_sfx_beat(-120, 48000) && !sc_sfx_beat(120, NAN));
}

static void test_tail(void) {
    const double five_beats_db = 20.0 * log10(1.0 / pow(SC_SFX_FEEDBACK, 5.0));
    assert(five_beats_db > 29.0 && five_beats_db < 31.0); /* five beats: about 30 dB down */
    assert(SC_SFX_PASSES == 10u); /* ten beats, with the last pass no louder than before */
    const uint32_t beat = 22704, n = beat * (SC_SFX_PASSES + 2);
    uint32_t ends;
    float *x = render(beat, 480000, n, BLOCK, -1, 1.0f, 0, &ends);
    double part_level = 0.2 / sqrt(2), last = part_level;
    for (uint32_t k = 0; k < SC_SFX_PASSES; k++) { /* each repeat: on the beat, and quieter than the one before */
        double v = level(x, k * beat + 1000, beat - 2000);
        double want = k ? last * SC_SFX_FEEDBACK : part_level * SC_SFX_FIRST;
        assert(v < want * 1.01 && v > want * 0.90); /* it gets a little darker too */
        last = v;
    }
    printf("tail: %u beats, last one %.1f dB below the part\n", SC_SFX_PASSES, 20 * log10(part_level / last));
    assert(20 * log10(part_level / last) > 50);
    assert(copied == SC_SFX_FADE + n - (ends + BLOCK - 1) / BLOCK * BLOCK); /* while it rings the tape stands still, but for the fade at the seams */
    /* over by itself, then nothing, and one side stays at its own level */
    assert(ends && ends <= beat * SC_SFX_PASSES + BLOCK);
    for (uint32_t i = beat * SC_SFX_PASSES; i < n; i++) assert(x[2 * i] == 0.0f && x[2 * i + 1] == 0.0f);
    for (uint32_t i = 0; i < n; i++) assert(fabsf(x[2 * i + 1] - x[2 * i] / 2) < 1e-6f);
    /* in time: the first repeat is the part exactly one beat later */
    for (uint32_t i = SC_SFX_FADE; i < beat; i++) assert(fabsf(x[2 * i] - SC_SFX_FIRST * part(480000 - beat + i, 0)) < 1e-6f);
    free(x);
    /* a part heard at half level echoes at half level */
    float *a = render(beat, 480000, beat, BLOCK, -1, 1.0f, 0, &ends), *b = render(beat, 480000, beat, BLOCK, -1, 0.5f, 0, &ends);
    for (uint32_t i = 0; i < 2 * beat; i++) assert(fabsf(b[i] - a[i] / 2) < 1e-6f);
    free(a);
    free(b);
}

static void test_edges(void) {
    /* With a tone that does not fit the beat, every seam that is not faded is a jump of up to twice the tone's height. */
    for (int i = 0; i < 6; i++) {
        part_hz = (const double[]){40, 101.3, 523.7, 1400, 3000.5, 5013}[i];
        const uint32_t beat = sc_sfx_beat(100 + 17.3 * i, RATE), n = beat * (SC_SFX_PASSES + 1), end = beat * SC_SFX_PASSES;
        const double own = 0.2 * 2 * sin(M_PI * part_hz / RATE), fade = 0.2 * 2 / SC_SFX_FADE; /* the tone's own steepest step, and a fade's */
        uint32_t ends, e2;
        float *x = render(beat, 480000 + 77 * i, n, BLOCK, -1, 1.0f, 0, &ends);
        assert(step(x, 0, n) <= own + fade);
        /* the last repeat closes instead of stopping: its final step is no larger than the ones it makes itself */
        assert(step(x, end - 4, end + 4) <= step(x, end - beat + 1000, end - 2 * SC_SFX_FADE) * 0.25);
        /* the block size changes nothing */
        for (uint32_t bs = 64; bs <= 1024; bs = bs * 2 + 1) {
            float *y = render(beat, 480000 + 77 * i, n, bs, -1, 1.0f, 0, &e2);
            for (uint32_t k = 0; k < 2 * n; k++) assert(fabsf(x[k] - y[k]) < 1e-6f);
            free(y);
        }
        free(x);
        /* the part comes back: the echo is gone within the fade, wherever that is */
        const uint32_t cuts[] = {0, BLOCK, 5 * BLOCK, beat - 10, beat + 100, 3 * beat + 4321};
        for (size_t c = 0; c < sizeof cuts / sizeof *cuts; c++) {
            uint32_t at = cuts[c] / BLOCK * BLOCK;
            x = render(beat, 480000, n, BLOCK, at, 1.0f, 0, &ends);
            assert(step(x, 0, n) <= own + fade);
            for (uint32_t k = at + SC_SFX_FADE; k < n; k++) assert(x[2 * k] == 0.0f);
            assert(ends == at + BLOCK);
            free(x);
        }
        /* a hole in the Stems before the press: silence there in every repeat, no click, and the rest is whole */
        const uint32_t hole = beat - 2000;
        x = render(beat, 480000, n, BLOCK, -1, 1.0f, hole, &ends);
        float *whole = render(beat, 480000, n, BLOCK, -1, 1.0f, 0, &e2);
        for (uint32_t k = 2000 + 10; k < 2000 + 3000; k++) assert(fabsf(x[2 * k]) < 1e-6f);
        for (uint32_t k = 2000 + 3000 + SC_SFX_JOIN; k < beat; k++) assert(fabsf(x[2 * k] - whole[2 * k]) < 1e-6f);
        assert(step(x, 0, n) <= own + fade + 0.2 / SC_SFX_JOIN);
        free(x);
        free(whole);
    }
    part_hz = 1400;
}

/* A deck that reads on `ahead` frames before the sound, and reads that again after a jump. */
static void test_jumps(void) {
    const uint32_t beat = 22704;
    static float x[2 * 400000], y[2 * 100000];
    /* a loop of one and a half beats, pressed in its second round: the sound never stops for the echo, and it repeats what was heard */
    fresh();
    const int64_t in = 480000, len = beat * 3 / 2;
    enum { AGAIN = 6000 };
    uint32_t out = 0;
    hear(in - 60000, 60000);
    for (int64_t t = 0; t < len; t += BLOCK) hear(in + t, BLOCK);
    hear(in + len / BLOCK * BLOCK + BLOCK, AGAIN); /* ... ahead */
    for (int round = 0; round < 11; round++) {
        sc_sfx_unhear(&tape, parts, AGAIN);
        const int64_t before = tape.total;
        for (int64_t t = 0; t < len + AGAIN; t += BLOCK) {
            if (round == 1 && t == 20 * BLOCK) start(beat, 1.0f);
            const uint32_t n = (uint32_t)(len + AGAIN - t < BLOCK ? len + AGAIN - t : BLOCK);
            block(in + t, n, x);
            if (echo.beat) assert(step(x, 0, n) < 0.06); /* no jump inside, and out of nowhere nothing louder than the part */
            out += n;
        }
        assert(tape.total - before == len + AGAIN);
    }
    assert(!echo.beat && out > 11 * len); /* ten beats of heard time: over, although the deck read much more */
    /* after a jump the echo goes on at the age that is heard, faded, not from where the reading ahead had been */
    fresh();
    hear(380000, 100000);
    start(beat, 1.0f);
    for (int i = 0; i < 60; i++) block(480000 + i * BLOCK, BLOCK, x + 2 * i * BLOCK);
    const int64_t age = echo.next;
    float was = echo.out[0];
    sc_sfx_unhear(&tape, parts, 5000);
    block(200000, BLOCK, x);
    assert(echo.next == age - 5000 + BLOCK && fabsf(x[0] - was) < 0.05f);
    float *plain; uint32_t ends;
    plain = render(beat, 480000, 70 * BLOCK, BLOCK, -1, 1.0f, 0, &ends);
    for (uint32_t k = SC_SFX_FADE; k < BLOCK; k++) assert(fabsf(x[2 * k] - plain[2 * (age - 5000 + k)]) < 2e-3f);
    free(plain);
    /* pressed ahead of a jump that is heard first: the part goes out at the jump, and the beat before that is what rings */
    fresh();
    hear(400000, 80000);
    start(beat, 1.0f);
    block(480000, 2000, x);
    sc_sfx_unhear(&tape, parts, 5000); /* 3000 of them from before the press */
    for (uint32_t i = 0; i < 2 * BLOCK; i += BLOCK) block(300000 + i, BLOCK, y + 2 * (size_t)i);
    assert(echo.begin == tape.total - 2 * BLOCK);
    for (uint32_t k = SC_SFX_FADE; k < 2 * BLOCK; k++) assert(fabsf(y[2 * k] - SC_SFX_FIRST * part(477000 - beat + k, 0)) < 1e-6f);
    /* pressed right after a jump: the tape has a seam, which is not a click in every repeat */
    fresh();
    hear(100000, 60000);
    hear(480017, beat / 2);
    start(beat, 1.0f);
    for (uint32_t i = 0; i + BLOCK < 3 * beat; i += BLOCK) block(480017 + beat / 2 + i, BLOCK, y + 2 * (size_t)i);
    assert(step(y, 0, 3 * beat - BLOCK) < 0.2 * 2 * sin(M_PI * part_hz / RATE) + 0.2 / SC_SFX_JOIN + 1e-3);
    assert(level(y, beat / 4, 2000) > 0.1 && level(y, 3 * beat / 4, 2000) > 0.1);
    /* pressed a quarter beat after the deck started: silence where nobody heard anything, in every repeat, and nothing written there */
    fresh();
    hear(480000, beat / 4);
    start(beat, 1.0f);
    for (uint32_t i = 0; i + BLOCK < 3 * beat; i += BLOCK) block(480000 + beat / 4 + i, BLOCK, y + 2 * (size_t)i);
    assert(level(y, 0, beat * 3 / 4) == 0 && level(y, beat + 1000, beat / 2) == 0);
    assert(level(y, beat * 3 / 4 + 1000, beat / 4 - 1000) > 0.1 && level(y, beat * 7 / 4 + 1000, beat / 4 - 1000) > 0.05);
    assert(step(y, 0, 3 * beat - BLOCK) < 0.2 * 2 * sin(M_PI * part_hz / RATE) + 0.2 * 2 / SC_SFX_FADE);
    for (uint32_t i = beat / 4 + SC_SFX_FADE; i < SC_SFX_RING; i++) assert(tape.side[0][i] > 3.0f); /* still what an earlier track left */
    /* the part came back and goes out again half a beat later: only that half is repeated, not what the tape held before */
    fresh();
    hear(400000, 80000);
    start(beat, 1.0f);
    for (uint32_t i = 0; i < 10; i++) block(480000 + i * BLOCK, BLOCK, y);
    sc_sfx_cut(&echo);
    block(480000 + 10 * BLOCK, BLOCK, y);
    assert(!echo.beat);
    hear(480000 + 11 * BLOCK, beat / 2);
    start(beat, 1.0f);
    for (uint32_t i = 0; i + BLOCK < beat; i += BLOCK) block(480000 + 11 * BLOCK + beat / 2 + i, BLOCK, y + 2 * (size_t)i);
    assert(level(y, 0, beat / 2 - 1) == 0 && level(y, beat / 2 + 1000, 3000) > 0.1);
    /* the reader is only ever asked for what the deck plays: never for something further back */
    fresh();
    back = 0;
    for (int64_t t = 0; t < 14 * beat; t += BLOCK) {
        if (t == 90 * BLOCK) start(beat, 1.0f);
        block(480000 + t, BLOCK, y);
    }
    assert(!back);
    /* undoing more than there is */
    fresh();
    hear(1000, 500);
    sc_sfx_unhear(&tape, parts, 5000);
    for (unsigned k = 0; k < SC_SFX_PARTS; k++) assert(tape.since[k] == tape.total);
    hear(90000, 6000); /* over the end of the ring, too */
    for (int i = 0; i < 40; i++) hear(96000 + i * 5000, 5000);
    start(beat, 1.0f);
    block(296000, BLOCK, y);
    for (uint32_t k = SC_SFX_FADE; k < BLOCK; k++) assert(fabsf(y[2 * k] - SC_SFX_FIRST * part(296000 - beat + k, 0)) < 1e-6f);
}

static void test_refusals(void) {
    float l[64] = {0}, r[64] = {0}, y[2 * BLOCK];
    fresh();
    start(SC_SFX_MAX_BEAT + 1, 1.0f);
    assert(!echo.beat);
    start(0, 1.0f);
    assert(!echo.beat);
    sc_sfx_add(&echo, &tape, 0, 0, l, r, 64); /* silent: not touched */
    for (int i = 0; i < 64; i++) assert(l[i] == 0.0f && r[i] == 0.0f);
    /* Stems that never were there: a plain mute, and it gives up at once */
    fresh();
    refuse = 1;
    hear(400000, 80000);
    start(24000, 1.0f);
    block(480000, BLOCK, y);
    refuse = 0;
    assert(!echo.beat && level(y, 0, BLOCK) == 0);
    /* backwards, or no Stems at all: nothing of that is repeated */
    for (int way = 0; way < 2; way++) {
        fresh();
        hear(400000, 80000);
        sc_sfx_hear(&tape, parts, way ? 480000 : SC_SFX_NOWHERE, 30000, way ? NULL : from_track, NULL);
        start(24000, 1.0f);
        block(way ? 510000 : 450000, BLOCK, y);
        assert(level(y, 0, BLOCK) == 0);
    }
    /* Stems that go away while it rings: it does not need them */
    fresh();
    hear(380000, 100000);
    start(24000, 1.0f);
    block(480000, BLOCK, y);
    refuse = 1;
    block(480000 + BLOCK, BLOCK, y);
    for (uint32_t i = 0; i < BLOCK; i++) assert(fabsf(y[2 * i] - SC_SFX_FIRST * part(480000 - 24000 + BLOCK + i, 0)) < 1e-6f);
    refuse = 0;
    /* dropped: at once */
    sc_sfx_drop(&echo);
    block(480000 + 2 * BLOCK, BLOCK, y);
    assert(level(y, 0, BLOCK) == 0);
    /* rubbish in the Stems never reaches the deck */
    fresh();
    hear(0, 100000);
    start(24000, 1.0f);
    block(100000, BLOCK, y);
    for (uint32_t i = 0; i < SC_SFX_RING; i += 3) tape.side[0][i] = i % 2 ? NAN : 1e30f;
    for (int b = 1; b < 60; b++) {
        block(100000 + b * BLOCK, BLOCK, y);
        for (int i = 0; i < 2 * BLOCK; i++) assert(isfinite(y[i]) && fabsf(y[i]) < 1.0f);
    }
}

/* Parts that go out together ring as one (#582). The same deck twice: once with one echo of their sum, once with an echo for each part; it has to sound
 * the same, for an echo of a sum is the sum of the echoes. */
static float tone(unsigned k, int64_t t, unsigned ch) {
    static const double hz[4] = {1403.0, 97.0, 5011.0, 523.7};
    return t < 0 ? 0.0f : (ch ? 0.05f : 0.1f) * (float)sin(2 * M_PI * fmod(hz[k] * (double)t / RATE, 1.0));
}
static unsigned from_song(void *from, int64_t at, uint32_t n, float *const to[8]) {
    assert(!from);
    for (unsigned c = 0; c < 8; c++) for (uint32_t i = 0; to[c] && i < n; i++) to[c][i] = tone(c / 2, at + i, c & 1);
    return 15;
}
static struct one_deck { struct sc_sfx_tape tape; struct sc_sfx_part part[4], sum; float *ring; } decks[2]; /* 0: as one, 1: each its own */
static void decks_start(void) {
    for (int d = 0; d < 2; d++) {
        float *ring = decks[d].ring ? decks[d].ring : malloc(sc_sfx_bytes());
        memset(&decks[d], 0, sizeof decks[d]);
        memset(ring, 0x40, sc_sfx_bytes());
        decks[d].ring = ring;
        for (unsigned c = 0; c < 8; c++) decks[d].tape.side[c] = ring + c * SC_SFX_RING;
        sc_sfx_forget(&decks[d].tape);
    }
}
static void decks_hear(int64_t at, uint32_t n) { for (int d = 0; d < 2; d++) sc_sfx_hear(&decks[d].tape, decks[d].part, at, n, from_song, NULL); }
static void decks_unhear(uint32_t n) { for (int d = 0; d < 2; d++) sc_sfx_unhear(&decks[d].tape, decks[d].part, n); }
static void decks_out(unsigned parts, uint32_t beat) {
    for (int d = 0; d < 2; d++) for (unsigned k = 0; k < 4; k++) if (parts >> k & 1u) sc_sfx_start(&decks[d].part[k], beat, k == 2 ? 0.5f : 1.0f, decks[d].tape.total);
    sc_sfx_together(&decks[0].sum, decks[0].part, parts);
}
static void decks_back(unsigned parts) { for (int d = 0; d < 2; d++) for (unsigned k = 0; k < 4; k++) if (parts >> k & 1u) sc_sfx_cut(&decks[d].part[k]); }
static float worst, loudest, edge[2][2], steepest[2]; /* of the difference, of the echo, and its steps */
static void decks_play(int64_t at, uint32_t n, uint32_t size) {
    static float l[2][8192], r[2][8192];
    for (uint32_t i = 0, m; i < n; i += m) {
        m = n - i < size ? n - i : size;
        decks_hear(at + i, m);
        for (int d = 0; d < 2; d++) {
            struct one_deck *o = &decks[d];
            memset(l[d], 0, sizeof l[d]);
            memset(r[d], 0, sizeof r[d]);
            for (unsigned k = 0; k < 4; k++) sc_sfx_add(&o->part[k], &o->tape, k, o->tape.total - m, l[d], r[d], m);
            sc_sfx_add_sum(&o->sum, o->part, &o->tape, o->tape.total - m, l[d], r[d], m);
            for (uint32_t j = 0; j < m; j++) {
                steepest[d] = fmaxf(steepest[d], fmaxf(fabsf(l[d][j] - edge[d][0]), fabsf(r[d][j] - edge[d][1])));
                edge[d][0] = l[d][j];
                edge[d][1] = r[d][j];
            }
        }
        for (uint32_t j = 0; j < m; j++) {
            worst = fmaxf(worst, fmaxf(fabsf(l[0][j] - l[1][j]), fabsf(r[0][j] - r[1][j])));
            loudest = fmaxf(loudest, fabsf(l[0][j]));
        }
    }
}
static void look(void) { worst = loudest = steepest[0] = steepest[1] = 0; }
static unsigned ringing(int d) { unsigned m = 0; for (unsigned k = 0; k < 4; k++) m |= (unsigned)(decks[d].part[k].beat != 0) << k; return m; }
static void test_together(void) {
    const uint32_t beat = 22704, sizes[] = {BLOCK, 64, 225, 1024, 7001};
    for (unsigned parts = 1; parts < 16; parts++) for (unsigned b = 0; b < (parts == 14 ? 5 : 1); b++) {
        decks_start();
        decks_hear(400000, 80000);
        decks_out(parts, beat);
        const int one = parts & (parts - 1) ? 1 : 0;
        for (unsigned k = 0; k < 4; k++) if (parts >> k & 1u) assert(decks[0].part[k].joined == one && !decks[1].part[k].joined);
        assert((decks[0].sum.beat != 0) == one);
        look();
        decks_play(480000, beat, sizes[b]);
        assert(worst < 2e-6f && loudest > 0.03f); /* the drums alone, at half their level: 0.04 */
        look();
        decks_play(480000 + beat, 11 * beat, sizes[b]);
        assert(worst < 2e-6f && ringing(0) == ringing(1));
        look();
        decks_play(480000 + 12 * beat, 8192, sizes[b]); /* over by itself, and every tape runs again */
        assert(!worst && !loudest && !ringing(0) && !decks[0].sum.beat);
    }
    /* A part that plays again leaves the sum, the rest rings on; then the others. */
    for (unsigned first = 2; first < 16; first += 2) {
        decks_start();
        decks_hear(400000, 80000);
        decks_out(14, beat);
        decks_play(480000, 40 * BLOCK, BLOCK);
        look();
        decks_play(480000 + 40 * BLOCK, 20 * BLOCK, BLOCK);
        const float before = steepest[1];
        decks_back(first);
        look();
        decks_play(480000 + 60 * BLOCK, SC_SFX_FADE + 100, SC_SFX_FADE + 100); /* its fade lies before the filter in one and behind it in the other */
        assert(worst < (first == 14 ? 0.05f : 0.001f) && steepest[0] < before + 0.3f / SC_SFX_FADE); /* all of them at once fade with the sum, too */
        assert(ringing(0) == (14u & ~first) && ringing(1) == ringing(0) && (decks[0].sum.beat != 0) == (first != 14));
        look();
        decks_play(480000 + 60 * BLOCK + SC_SFX_FADE + 100, 3 * beat, BLOCK);
        assert(worst < 2e-6f && (loudest > 0.001f) == (first != 14));
        decks_back(14);
        decks_play(480000 + 60 * BLOCK + SC_SFX_FADE + 100 + 3 * beat, 2 * SC_SFX_FADE, BLOCK);
        look();
        decks_play(480000 + 60 * BLOCK + SC_SFX_FADE * 3 + 100 + 3 * beat, BLOCK, BLOCK);
        assert(!loudest && !ringing(0));
    }
    /* The deck jumps, reads again what it had read ahead, and the press lies in that part. */
    for (uint32_t ahead = 0; ahead <= 6000; ahead += 3000) {
        decks_start();
        decks_hear(400000, 80000);
        decks_out(14, beat);
        decks_play(480000, 4500, 500);
        decks_unhear(ahead);
        look();
        decks_play(300000, 6 * beat, BLOCK);
        assert(worst < 2e-6f && loudest > 0.05f);
    }
    /* One of them came back a moment ago: it has less on its tape than the others, and is silent there while they are not. */
    decks_start();
    decks_hear(400000, 80000);
    decks_out(4, beat);
    decks_play(480000, 5 * BLOCK, BLOCK);
    decks_back(4);
    decks_play(480000 + 5 * BLOCK, BLOCK, BLOCK);
    decks_hear(480000 + 6 * BLOCK, beat / 2);
    decks_out(14, beat);
    look();
    for (uint32_t i = 0; i < 3 * beat; i += beat / 2) { /* the edges of its hole aside: alone it fades there, in the sum its tape does */
        const int64_t at = 480000 + 6 * BLOCK + beat / 2 + i;
        const float w = worst;
        decks_play(at, 1000, 100);
        assert(worst < 0.06f);
        worst = w;
        decks_play(at + 1000, beat / 2 - 1000, 100);
    }
    assert(worst < 2e-6f && loudest > 0.05f && steepest[0] < 0.2f);
    /* While a sum rings, parts that go out next ring on their own. The deck's stop drops all of them at once. */
    decks_start();
    decks_hear(400000, 80000);
    decks_out(6, beat);
    decks_play(480000, 9 * BLOCK, BLOCK);
    decks_out(9, beat);
    assert(decks[0].part[1].joined && decks[0].part[2].joined && !decks[0].part[0].joined && !decks[0].part[3].joined);
    look();
    decks_play(480000 + 9 * BLOCK, 13 * beat, BLOCK);
    assert(worst < 2e-6f && !ringing(0));
    decks_out(14, beat);
    decks_play(700000, BLOCK, BLOCK);
    for (int d = 0; d < 2; d++) for (unsigned k = 0; k < 4; k++) sc_sfx_drop(&decks[d].part[k]);
    look();
    decks_play(700000 + BLOCK, BLOCK, BLOCK);
    assert(!loudest && !decks[0].sum.beat);
    /* no tempo: plain mutes */
    decks_out(14, 0);
    assert(!ringing(0) && !decks[0].sum.beat);
    puts("parts that go out together: one echo, the same sound as one for each");
}

int main(void) {
    test_beat();
    test_tail();
    test_edges();
    test_jumps();
    test_refusals();
    test_together();
    puts("stem fx: PASS");
    return 0;
}
