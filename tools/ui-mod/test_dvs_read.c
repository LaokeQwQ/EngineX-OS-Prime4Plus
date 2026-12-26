/*
 * EngineX OS — the stretched sound of a deck that a record drives: how it is read (#333)
 *
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror -Itools/ui-mod tools/ui-mod/test_dvs_read.c -lm -o test_dvs_read && ./test_dvs_read
 *
 * A model of Engine's reader as its code has it: blocks of the stretcher's sound, a place per sample of the output, another count of places after every new speed,
 * a straight line between two samples. The record swings as a real one does. The sound is a tone, sine on the left and cosine on the right, so that each frame
 * says how loud the tone is and where in its turn: neither may move but with the record.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#include "dvs_read.h"

#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

static int failed;
#define CHECK(ok, ...) do { if (!(ok)) { failed++; printf("FAIL %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)

enum { BLOCK = 1024, MOST = 2 };
struct block { float ch[SR_CHANNELS][BLOCK]; const float *vec[3 * SR_CHANNELS]; double label; int count, skip; };
struct reader {
    struct block a, b, *now, *next;
    double stretch, asked, last, w;
    int64_t made;                    /* samples the stretcher has given */
    int late;                        /* the next block is there only so many samples before it is needed */
};

static void fill(struct reader *r, struct block *b, double label) {
    for (int i = 0; i < BLOCK; i++)
        for (int c = 0; c < SR_CHANNELS; c++) b->ch[c][i] = (float)((1.0 - 0.1 * (c / 2)) * (c & 1 ? cos(r->w * (double)(r->made + i)) : sin(r->w * (double)(r->made + i))));
    for (int c = 0; c < SR_CHANNELS; c++) b->vec[3 * c] = b->ch[c];
    b->label = label;
    b->count = BLOCK;
    b->skip = 0;
    r->made += BLOCK;
}
static void begin(struct reader *r, double pos, double speed, double hz, int late) {
    memset(r, 0, sizeof *r);
    r->w = 2.0 * M_PI * hz / 44100.0;
    r->stretch = r->asked = 1.0 / speed;
    r->now = &r->a;
    r->next = &r->b;
    r->late = late;
    r->last = pos * r->stretch;
    fill(r, r->now, r->last);
}
static void ready(struct reader *r) {
    const double end = trunc(r->now->label) + r->now->count;
    if (r->next->label < r->now->label || !r->next->count)
        if (r->last + r->late >= end) fill(r, r->next, end + (r->last - trunc(r->last)));
    if (r->next->count && r->next->label > r->now->label && trunc(r->last + 1.0) >= trunc(r->next->label)) {
        struct block *b = r->now;
        r->now = r->next;
        r->next = b;
    }
}
static void tempo(struct reader *r, double speed) {
    const double want = 1.0 / speed;
    if (fabs(want / r->asked - 1.0) < 1e-5) return;
    r->asked = want;
    const double last = r->last * (want / r->stretch), off = last - r->last;
    r->stretch = want;
    r->last = last;
    r->now->label = trunc(r->now->label + off) + (last - trunc(last));
    r->next->label = trunc(r->next->label + off) + (last - trunc(last));
}
static float sample(const struct reader *r, double place, int c) {
    const struct block *b[2] = {r->now, r->next};
    for (int i = 0; i < 2; i++) {
        const int k = (int)(trunc(place) - trunc(b[i]->label));
        if (k >= 0 && k < b[i]->count) return b[i]->ch[c][k];
    }
    return 0.0f;
}
static void read_one(struct reader *r, double pos, int channels, float *out) {
    ready(r);
    const double p = pos * r->stretch, part = p - trunc(p);
    if (p - r->last == 1.0) for (int c = 0; c < channels; c++) out[c] = sample(r, p, c);
    else {
        r->now->label = trunc(r->now->label) + part;
        r->next->label = trunc(r->next->label) + part;
        for (int c = 0; c < channels; c++) out[c] = (float)((1.0 - part) * sample(r, p, c) + part * sample(r, p + 1.0, c));
    }
    r->last = p;
}
static struct dvs_sound sound(const struct block *b) { return (struct dvs_sound){(const float *const *)b->vec, trunc(b->label) - b->skip, b->count}; }

struct heard { double level, turn; int not; }; /* the worst: the tone's level off 1; its turn from one frame to the next off the record's, in samples; frames that were not read */

/* The record plays at `speed` with its wow for so many seconds, and the stretcher is told its speed every `every` samples, rounded to `grain`. ours: read by dvs_read.h. */
static struct heard play(const struct sr_tables *t, double hz, double speed, double wow, int every, double grain, int channels, int late, int ours) {
    static struct reader r;
    struct dvs_read d = {0.0};
    struct heard h = {0};
    double pos = 1000.0, told = speed, was = 0;
    begin(&r, pos, told, hz, late);
    for (int i = 0; i < 44100 * 4; i++) {
        const double v = speed * (1.0 + wow * sin(2.0 * M_PI * i / 44100.0 / 1.8));
        if (every && i % every == 0) told = grain > 0 ? speed * (1.0 + grain * rint((v / speed - 1.0) / grain)) : v;
        pos += v;
        const struct block *b = r.now;
        const double from = r.last - trunc(b->label);
        tempo(&r, told);
        const double to = r.last - trunc(b->label);
        if (ours && to != from) dvs_read_told(&d, from, to);
        float out[SR_CHANNELS];
        read_one(&r, pos, channels, out);
        if (ours) {
            const struct dvs_sound now = sound(r.now), next = sound(r.next);
            if (!dvs_read_sound(&d, t, &now, &next, r.last, (uint32_t)channels, out)) h.not++;
        }
        for (int c = 2; c + 1 < channels; c += 2) {
            const double gain = 1.0 - 0.1 * (c / 2);
            CHECK(!ours || (fabs(out[c] - gain * out[0]) < 1e-4 && fabs(out[c + 1] - gain * out[1]) < 1e-4), "channel %d is another sound", c);
        }
        const double level = hypot(out[0], out[1]), now = atan2(out[0], out[1]);
        const double turn = remainder(now - was - r.w * v / told, 2.0 * M_PI) / r.w;
        was = now;
        if (i < 64) continue;        /* before the first block there is nothing */
        if (fabs(level - 1.0) > h.level) h.level = fabs(level - 1.0);
        if (fabs(turn) > h.turn) h.turn = fabs(turn);
    }
    return h;
}

int main(void) {
    struct sr_tables *t[2];
    for (int i = 0; i < 2; i++) {
        t[i] = aligned_alloc(16, (sr_tables_bytes(i ? 64 : 32) + 15) & ~(size_t)15);
        sr_tables_make(t[i], i ? 64 : 32);
    }
    static const struct { double speed, wow; int every; double grain; const char *what; } records[] = {
        {1.04, 0.002, 0, 0, "a usual record, one speed told"}, {1.04, 0.002, 225, 0, "another speed for every block"}, {0.97, 0.006, 225, 0.003, "off its centre, steps of 0.3 %"},
        {1.0, 0.0, 0, 0, "exactly at the speed"}};
    for (unsigned k = 0; k < sizeof records / sizeof *records; k++)
        for (int hz = 440; hz < 12000; hz += hz < 5000 ? 4560 : 5000)
            for (int i = 0; i < 2; i++)
                for (int channels = 2; channels <= 8; channels += 6) {
                    const struct heard h = play(t[i], hz, records[k].speed, records[k].wow, records[k].every, records[k].grain, channels, 200, 1);
                    CHECK(h.level < 0.004, "%s, %d Hz, %d taps: the tone's level moves by %.2f %%", records[k].what, hz, t[i]->taps, h.level * 100.0);
                    CHECK(h.turn < 0.01, "%s, %d Hz, %d taps: a step of %.3f samples", records[k].what, hz, t[i]->taps, h.turn);
                    CHECK(h.not < (int)t[i]->taps / 2, "%s: %d frames were not read", records[k].what, h.not); /* only the first ones: nothing stands before them */
                }
    /* Engine's own way, or this test proves nothing. */
    struct heard h = play(t[1], 5000, 1.04, 0.002, 0, 0, 2, 200, 0);
    CHECK(h.level > 0.05, "a straight line between two samples: level %.3f", h.level);
    h = play(t[1], 440, 1.04, 0.002, 225, 0, 2, 200, 0);
    CHECK(h.turn > 0.5, "another speed: a step of %.3f samples", h.turn);

    /* The next block comes too late for the filter: those frames stay Engine's, and nothing is read past the end. */
    h = play(t[1], 440, 1.04, 0.002, 0, 0, 2, 10, 1);
    CHECK(h.not > 20 * 44100 * 4 / BLOCK / 2 && h.not < 33 * (44100 * 4 / BLOCK + 2), "late blocks: %d frames were Engine's", h.not);

    /* Words that are no sound, and places that are none of the block's. */
    static struct block b;
    for (int c = 0; c < SR_CHANNELS; c++) b.vec[3 * c] = b.ch[c];
    for (int i = 0; i < BLOCK; i++) b.ch[0][i] = b.ch[1][i] = 1.0f;
    b.count = BLOCK;
    struct dvs_sound now = sound(&b), none = {NULL, 0.0, 0};
    struct dvs_read d = {0.0};
    float out[SR_CHANNELS] = {7.0f, 7.0f};
    static const double places[] = {-1.0, 30.5, BLOCK - 31.5, BLOCK - 0.5, BLOCK + 3.0, 1e12, -1e12, NAN, INFINITY};
    for (unsigned i = 0; i < sizeof places / sizeof *places; i++) CHECK(!dvs_read_sound(&d, t[1], &now, &none, places[i], 2, out) && out[0] == 7.0f, "place %g was read", places[i]);
    CHECK(dvs_read_sound(&d, t[1], &now, &none, 31.0, 2, out) && out[0] == 1.0f && out[1] == 1.0f, "the first place of a block that can be read");
    CHECK(dvs_read_sound(&d, t[1], &now, &none, BLOCK - 32.5, 2, out) && fabsf(out[0] - 1.0f) < 1e-5f, "and the last");
    out[0] = 7.0f;
    CHECK(!dvs_read_sound(&d, t[1], &none, &now, 40.0, 2, out) && !dvs_read_sound(&d, t[1], &now, &none, 40.0, 0, out) && !dvs_read_sound(&d, t[1], &now, &none, 40.0, 9, out) && out[0] == 7.0f, "no block, no channel, too many");
    struct dvs_sound far = now;
    far.start = 5000.0; /* a block of another place in the song */
    CHECK(!dvs_read_sound(&d, t[1], &now, &far, BLOCK - 10.0, 2, out), "a block that does not go on from this one");
    dvs_read_told(&d, 40.0, 39.25);
    CHECK(d.shift == 0.75, "shift %f", d.shift);
    dvs_read_told(&d, 40.0, 900.0);
    CHECK(d.shift == 0.0, "a jump is no shift: %f", d.shift);
    dvs_read_told(&d, 40.0, NAN);
    CHECK(d.shift == 0.0, "nor is this: %f", d.shift);

    free(t[0]);
    free(t[1]);
    printf(failed ? "test_dvs_read: %d FAILED\n" : "test_dvs_read: OK\n", failed);
    return failed != 0;
}
