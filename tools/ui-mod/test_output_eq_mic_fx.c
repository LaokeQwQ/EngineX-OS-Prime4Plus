/* EngineX's own Output EQ (#511) and Mic FX (#493), as plain DSP.
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_output_eq_mic_fx.c -lm -o /tmp/t && /tmp/t
 *   arm-linux-gnueabihf-gcc -std=gnu11 -O2 -static ... (the deck's ABI) */
#include "output_eq.h"
#include "mic_fx.h"
#include <assert.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#define BLOCK 225
static float l[BLOCK], r[BLOCK], ol[BLOCK], or_[BLOCK];
static float db(float v) { return powf(10.0f, v / 20.0f); }

/* level of a sine through the EQ after it settled, in dB */
static float eq_db(float hz, const float t[3], unsigned rate) {
    struct sc_oeq s = {0};
    double in = 0, out = 0;
    unsigned long n = 0;
    for (int b = 0; b < (int)(rate / BLOCK); b++) {
        for (int i = 0; i < BLOCK; i++, n++) l[i] = r[i] = 0.25f * sinf((float)(2 * M_PI * fmod((double)n * hz / rate, 1.0)));
        float x[BLOCK];
        memcpy(x, l, sizeof x);
        sc_oeq_planar(&s, l, r, BLOCK, t, rate);
        for (int i = 0; i < BLOCK; i++) assert(l[i] == r[i]);
        if (b > (int)(rate / BLOCK) / 2) for (int i = 0; i < BLOCK; i++) { in += x[i] * x[i]; out += l[i] * l[i]; }
    }
    return (float)(10 * log10(out / in));
}

static void test_eq(void) {
    for (int d = -20; d <= 20; d++) {
        float want = db((float)(d > 12 ? 12 : d < -12 ? -12 : d));
        assert(fabsf(sc_oeq_db(d) / want - 1) < 1e-4f);
    }
    assert(sc_oeq_db(0) == 1.0f);
    const float flat[3] = {1, 1, 1}, low[3] = {db(6), 1, 1}, high[3] = {1, 1, db(-12)}, mid[3] = {1, db(6), 1};
    /* flat: not run, bit-exact */
    struct sc_oeq s = {0};
    float x[BLOCK];
    for (int i = 0; i < BLOCK; i++) x[i] = l[i] = r[i] = sinf(i * 0.3f);
    sc_oeq_planar(&s, l, r, BLOCK, flat, 48000);
    assert(!memcmp(l, x, sizeof x) && !memcmp(r, x, sizeof x) && !s.running);
    for (unsigned rate = 44100; rate <= 96000; rate = rate == 44100 ? 48000 : rate * 2) {
        assert(fabsf(eq_db(30, low, rate) - 6) < 0.3f && fabsf(eq_db(10000, low, rate)) < 0.3f);
        assert(eq_db(16000, high, rate) < -8 && fabsf(eq_db(60, high, rate)) < 0.3f);
        assert(eq_db(1000, mid, rate) > 4 && fabsf(eq_db(25, mid, rate)) < 0.4f);
    }
    /* no click: turning a band by 24 dB, and switching off, moves no faster than the signal does */
    memset(&s, 0, sizeof s);
    float prev = 0, worst = 0;
    const float up[3] = {db(12), 1, 1}, down[3] = {db(-12), 1, 1};
    for (int b = 0; b < 2000; b++) {
        const float *t = b < 400 ? flat : b < 800 ? up : b < 1200 ? down : flat;
        for (int i = 0; i < BLOCK; i++) l[i] = 0.2f * sinf((float)(2 * M_PI * 60 * ((double)b * BLOCK + i) / 48000));
        sc_oeq_planar(&s, l, NULL, BLOCK, t, 48000);
        for (int i = 0; i < BLOCK; i++) { float d = fabsf(l[i] - prev); if (d > worst) worst = d; prev = l[i]; }
    }
    assert(worst < 0.2f * 4 * 2 * M_PI * 60 / 48000 * 1.3f);
    assert(!s.running); /* flat again: back to doing nothing */
    puts("Output EQ: flat bit-exact, bands within 0.3 dB, no click: PASS");
}

static float *mem;
struct run { struct sc_mfx s; size_t clear; struct sc_mfx_params p; };
static int step(struct run *q, unsigned rate) { /* l/r -> ol/or_, the hook's way: 0 keeps the input */
    int did = sc_mfx_block(&q->s, &q->p, l, r, ol, or_, BLOCK, rate, &q->clear);
    if (!did) { memcpy(ol, l, sizeof ol); memcpy(or_, r, sizeof or_); }
    for (int i = 0; i < BLOCK; i++) assert(isfinite(ol[i]) && isfinite(or_[i]) && fabsf(ol[i]) < 8);
    return did;
}
static void quiet(void) { memset(l, 0, sizeof l); memset(r, 0, sizeof r); }

static void test_mic(unsigned rate) {
    struct run q = {.s = {.mem = mem}, .p = {SC_MFX_OFF, 1.0f, 0.25f}};
    memset(mem, 0, sc_mfx_bytes());
    /* off: the block is not touched */
    for (int i = 0; i < BLOCK; i++) l[i] = r[i] = sinf(i * 0.2f) * 0.3f;
    assert(step(&q, rate) == 0);
    /* echo: a click comes back after exactly the chosen time, and again, quieter; the click itself passes at once and unchanged */
    q.p.type = SC_MFX_ECHO; q.p.seconds = 0.25f;
    quiet();
    for (int b = 0; b < (int)(rate / BLOCK); b++) step(&q, rate); /* glides settle */
    unsigned long n = 0, hits[3] = {0};
    float peaks[3] = {0};
    unsigned want = rate / 4;
    for (int b = 0; b < (int)(rate * 0.9 / BLOCK); b++, n += BLOCK) {
        quiet();
        if (!b) l[0] = r[0] = 1.0f;
        step(&q, rate);
        if (!b) assert(ol[0] == 1.0f && or_[0] == 1.0f);
        for (int i = 0; i < BLOCK; i++) {
            unsigned long t = n + (unsigned long)i;
            for (int k = 1; k <= 3; k++) if (t + 400 > (unsigned long)want * k && t < (unsigned long)want * k + 400 && fabsf(ol[i]) > peaks[k - 1]) { peaks[k - 1] = fabsf(ol[i]); hits[k - 1] = t; }
        }
    }
    assert(hits[0] == want && peaks[0] > 0.7f && peaks[1] < peaks[0] && peaks[2] < peaks[1] && peaks[2] > 0.005f);
    /* another tempo while it sounds: no jump larger than the signal's own */
    float prev = 0, worst = 0;
    for (int b = 0; b < (int)(2 * rate / BLOCK); b++) {
        q.p.seconds = b < (int)(rate / BLOCK) ? 0.25f : 0.375f;
        for (int i = 0; i < BLOCK; i++) l[i] = r[i] = 0.2f * sinf((float)(2 * M_PI * 200 * ((double)b * BLOCK + i) / rate));
        step(&q, rate);
        for (int i = 0; i < BLOCK; i++) { if (b > 200) { float d = fabsf(ol[i] - prev); if (d > worst) worst = d; } prev = ol[i]; }
    }
    assert(worst < 0.2f * 2 * M_PI * 200 / rate * 3.2f);
    /* a tempo too slow for the memory still lands on the beat (half of it) */
    q.p.seconds = 3.0f; step(&q, rate); assert(q.s.next == (unsigned)(1.5f * rate));
    /* off: the tail rings out, then the effect stops and the block is untouched again */
    q.p.type = SC_MFX_OFF;
    int did = 1, blocks = 0;
    float first = 0;
    for (; blocks < (int)(60 * rate / BLOCK) && did; blocks++) { quiet(); did = step(&q, rate); if (blocks < 40) for (int i = 0; i < BLOCK; i++) first = fmaxf(first, fabsf(ol[i])); }
    assert(!did && first > 0.005f && blocks > 20);
    /* reverb: starts in empty memory, decays by 60 dB within 4 s, both sides differ, never runs away at full amount and level */
    q.p.type = SC_MFX_REVERB;
    for (int b = 0; b < (int)(2 * rate / BLOCK); b++) { quiet(); step(&q, rate); for (int i = 0; i < BLOCK; i++) assert(ol[i] == 0.0f); }
    assert(q.clear == 0 && q.s.type == SC_MFX_REVERB);
    unsigned seed = 1;
    double early = 0, late = 0, differ = 0;
    for (int b = 0; b < (int)(6 * rate / BLOCK); b++) {
        double t = (double)b * BLOCK / rate;
        for (int i = 0; i < BLOCK; i++) { seed = seed * 1103515245u + 12345u; l[i] = r[i] = t < 1 ? ((int)(seed >> 16 & 0x7fff) - 16384) / 16384.0f : 0.0f; }
        float x[BLOCK]; memcpy(x, l, sizeof x);
        step(&q, rate);
        for (int i = 0; i < BLOCK; i++) {
            double w = ol[i] - x[i];
            if (t > 1.05 && t < 1.2) { early += w * w; differ += (ol[i] - or_[i]) * (ol[i] - or_[i]); }
            if (t > 5 && t < 5.15) late += w * w;
        }
    }
    assert(early > 0.5 && differ > early * 0.05 && 10 * log10(late / early + 1e-30) < -55);
    /* from one effect straight to the other: a click-free hand-over in empty memory */
    q.p.type = SC_MFX_ECHO; q.p.seconds = 0.5f;
    for (int b = 0; b < (int)(3 * rate / BLOCK); b++) { quiet(); step(&q, rate); }
    assert(q.s.type == SC_MFX_ECHO);
    /* bad input never poisons the memory */
    quiet(); l[3] = 1e30f; r[3] = 1e30f; sc_mfx_block(&q.s, &q.p, l, r, ol, or_, BLOCK, rate, &q.clear);
    for (int b = 0; b < (int)(3 * rate / BLOCK); b++) { quiet(); step(&q, rate); }
    /* no memory yet, or a rate the memory is not made for: Engine's own signal */
    struct run e = {.p = {SC_MFX_ECHO, 1, 0.5f}};
    assert(step(&e, rate) == 0); e.s.mem = mem; assert(sc_mfx_block(&e.s, &e.p, l, r, ol, or_, BLOCK, 192000, &e.clear) == 0);
    printf("Mic FX at %u: dry untouched, echo on time, tempo change and off click-free, reverb decays: PASS\n", rate);
}

static double cost(int what, unsigned rate) { /* share of real time on this machine */
    struct run q = {.s = {.mem = mem}, .p = {what, 0.8f, 0.4f}};
    struct sc_oeq e[2];
    memset(e, 0, sizeof e);
    const float t[3] = {1.5f, 0.8f, 1.3f};
    memset(mem, 0, sc_mfx_bytes());
    struct timespec a, b;
    clock_gettime(CLOCK_MONOTONIC, &a);
    int blocks = (int)(8 * rate / BLOCK);
    for (int k = 0; k < blocks; k++) {
        for (int i = 0; i < BLOCK; i++) l[i] = r[i] = (float)((k * 7 + i * 13) % 100) * 0.002f;
        if (what) sc_mfx_block(&q.s, &q.p, l, r, ol, or_, BLOCK, rate, &q.clear);
        else for (int p = 0; p < 2; p++) sc_oeq_planar(&e[p], l, r, BLOCK, t, rate);
    }
    clock_gettime(CLOCK_MONOTONIC, &b);
    return ((double)(b.tv_sec - a.tv_sec) + (double)(b.tv_nsec - a.tv_nsec) / 1e9) / 8;
}

int main(void) {
    mem = malloc(sc_mfx_bytes());
    assert(mem && sc_mfx_bytes() < 900 * 1024);
    test_eq();
    test_mic(48000);
    test_mic(96000);
    printf("cost at 96 kHz, share of one core here: Output EQ (Main+Booth) %.2f %%, Reverb %.2f %%, Echo %.2f %%\n",
           100 * cost(0, 96000), 100 * cost(SC_MFX_REVERB, 96000), 100 * cost(SC_MFX_ECHO, 96000));
    free(mem);
    return 0;
}
