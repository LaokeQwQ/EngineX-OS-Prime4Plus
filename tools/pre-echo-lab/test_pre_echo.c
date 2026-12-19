/* #465 lab: behaviour of pre_echo.h.
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror tools/pre-echo-lab/test_pre_echo.c -lm -o /tmp/test_pre_echo && /tmp/test_pre_echo
 * Also run with -fsanitize=address,undefined (see tools/pre-echo-lab/run-tests.sh) and
 * as armhf (arm-linux-gnueabihf-gcc -static, run natively on the build host or in qemu-arm).
 *
 * What it checks: the centre is bit-exact dry; the dry path has zero added latency;
 * impulse responses of pre-echo, reverse reverb, echo and reverse delay at 44.1, 48 and
 * 96 kHz; identical output whatever the block size; no click (no step in the wet signal)
 * across seek, cue, loop, scratch, reverse, track load, missing future, division and
 * tempo changes and style switches; NaN containment; horizon limits. */
#define _POSIX_C_SOURCE 200809L
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "pre_echo.h"
#include "px_track.h"

static int failures;
#define CHECK(cond) do { if (!(cond)) { fprintf(stderr, "%s:%d: %s\n", __FILE__, __LINE__, #cond); failures++; } } while (0)

static struct px PX;

enum { MAXF = 96000 * 8 };
static float trk_l[MAXF], trk_r[MAXF], trk2_l[MAXF], trk2_r[MAXF];
static float dry_l[MAXF], dry_r[MAXF], out_l[MAXF], out_r[MAXF];

typedef void (*event_fn)(int64_t f, struct px_track *t, struct px_params *p, int64_t *pos, void *ud);

/* Plays `frames` output frames of track t through PX in blocks of `block`. Before each
 * block, `ev` may change the track mapping (seek, loop, blind) or the parameters. */
static void run(struct px_track *t, struct px_params p, float fs, uint32_t block, int64_t frames,
                event_fn ev, void *ud)
{
    struct px_provider prov = px_track_provider(t);
    px_init(&PX, fs, &prov);
    int64_t pos = 1000000; /* the provider's numbering need not start at 0 */
    t->start += pos;
    for (int64_t f = 0; f < frames; f += block) {
        uint32_t n = (uint32_t)(frames - f < block ? frames - f : block);
        if (ev) ev(f, t, &p, &pos, ud);
        t->now = pos;
        px_track_dry(t, pos, n, dry_l + f, dry_r + f);
        px_set_params(&PX, &p);
        px_process(&PX, pos, dry_l + f, dry_r + f, out_l + f, out_r + f, n);
        pos += n;
    }
}

static struct px_track track(const float *l, const float *r, int64_t len, float horizon_s, float fs)
{
    struct px_track t;
    memset(&t, 0, sizeof t);
    t.l = l;
    t.r = r;
    t.len = len;
    t.horizon = (uint32_t)(horizon_s * fs);
    return t;
}

static struct px_params params(float control, int left, int right)
{
    struct px_params p = {control, 120.0f, 1.0f, 0.5f, left, right};
    return p;
}

static void noise(float *l, float *r, int64_t n, unsigned seed)
{
    for (int64_t i = 0; i < n; i++) {
        seed = seed * 1664525u + 1013904223u;
        l[i] = ((float)(seed >> 8) / 16777216.0f - 0.5f) * 0.8f;
        seed = seed * 1664525u + 1013904223u;
        r[i] = ((float)(seed >> 8) / 16777216.0f - 0.5f) * 0.8f;
    }
}

static void silence(float *l, float *r, int64_t n)
{
    memset(l, 0, (size_t)n * sizeof *l);
    memset(r, 0, (size_t)n * sizeof *r);
}

/* ---- transparency and latency --------------------------------------------------- */

static void ev_touch_and_release(int64_t f, struct px_track *t, struct px_params *p, int64_t *pos, void *ud)
{
    (void)t; (void)pos; (void)ud;
    if (f == 48000) p->control = -1.0f;
    if (f == 72064) p->control = 0.0f;
}

static void test_centre_is_dry(void)
{
    const float fs = 48000;
    const int64_t n = 4 * 48000;
    noise(trk_l, trk_r, n, 1);
    int styles[2][2] = {{PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO}, {PX_LEFT_REVERSE_REVERB, PX_RIGHT_REVERSE_DELAY}};
    for (int s = 0; s < 2; s++) {
        struct px_track t = track(trk_l, trk_r, n, 5.0f, fs);
        run(&t, params(0.0f, styles[s][0], styles[s][1]), fs, 128, n, 0, 0);
        CHECK(memcmp(out_l, dry_l, (size_t)n * sizeof(float)) == 0);
        CHECK(memcmp(out_r, dry_r, (size_t)n * sizeof(float)) == 0);

        /* touch the left side for half a second, let go: dry again, bit for bit, once the
         * control has glided back inside the dead zone (well under 0.2 s) */
        t = track(trk_l, trk_r, n, 5.0f, fs);
        run(&t, params(0.0f, styles[s][0], styles[s][1]), fs, 128, n, ev_touch_and_release, 0);
        int64_t from = 72064 + 9600;
        CHECK(memcmp(out_l + from, dry_l + from, (size_t)(n - from) * sizeof(float)) == 0);
        CHECK(memcmp(out_l + 48000 + 9600, dry_l + 48000 + 9600, 9600 * sizeof(float)) != 0);
    }
}

static void test_zero_latency(void)
{
    const float fs = 48000;
    const int64_t n = 3 * 48000, at = 60000;
    silence(trk_l, trk_r, n);
    trk_l[at] = trk_r[at] = 1.0f;

    /* echo on full: the impulse leaves at the frame it came in, unchanged */
    struct px_track t = track(trk_l, trk_r, n, 5.0f, fs);
    run(&t, params(1.0f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO), fs, 128, n, 0, 0);
    CHECK(out_l[at] == 1.0f && out_r[at] == 1.0f);
    CHECK(out_l[at - 1] == 0.0f && out_l[at + 1] == 0.0f);

    /* pre-echo on full but the deck cannot see ahead: exactly dry */
    noise(trk_l, trk_r, n, 2);
    t = track(trk_l, trk_r, n, 5.0f, fs);
    t.blind = 1;
    run(&t, params(-1.0f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO), fs, 128, n, 0, 0);
    CHECK(memcmp(out_l, dry_l, (size_t)n * sizeof(float)) == 0);

    /* no provider at all, or a zero horizon */
    t = track(trk_l, trk_r, n, 0.0f, fs);
    run(&t, params(-1.0f, PX_LEFT_REVERSE_REVERB, PX_RIGHT_ECHO), fs, 128, n, 0, 0);
    CHECK(memcmp(out_r, dry_r, (size_t)n * sizeof(float)) == 0);
}

/* ---- impulse responses ---------------------------------------------------------- */

static int near(float a, float b, float tol) { return fabsf(a - b) <= tol; }

static void test_pre_echo_impulse(float fs)
{
    const int64_t n = (int64_t)(6 * fs), at = (int64_t)(5 * fs);
    silence(trk_l, trk_r, n);
    trk_l[at] = 1.0f;
    trk_r[at] = -1.0f;
    struct px_track t = track(trk_l, trk_r, n, 5.0f, fs);
    run(&t, params(-1.0f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO), fs, 256, n, 0, 0);
    const int64_t d = lrintf(0.5f * fs);
    CHECK(PX.pe_d == d && PX.pe_k == 7); /* 0.5^6 = -36 dB kept, 0.5^7 = -42 dB dropped */
    float g = 1.0f;
    int ok = 1;
    for (int k = 0; k < 7; k++) {
        int64_t f = at - (k + 1) * d;
        ok &= near(out_l[f], g, 1e-6f) && near(out_r[f], -g, 1e-6f);
        out_l[f] = out_r[f] = 0.0f;
        g *= 0.5f;
    }
    CHECK(ok);
    CHECK(out_l[at] == 1.0f && out_r[at] == -1.0f); /* the dry hit itself, after its echoes */
    out_l[at] = out_r[at] = 0.0f;
    float rest = 0.0f;
    for (int64_t i = 0; i < n; i++) rest = fmaxf(rest, fmaxf(fabsf(out_l[i]), fabsf(out_r[i])));
    CHECK(rest < 1e-6f);
    if (!ok || rest >= 1e-6f) fprintf(stderr, "pre-echo impulse at %.0f Hz: rest %g\n", fs, rest);
}

static void test_echo_impulse(float fs)
{
    const int64_t n = (int64_t)(4 * fs), at = (int64_t)(0.5 * fs);
    silence(trk_l, trk_r, n);
    trk_l[at] = trk_r[at] = 1.0f;
    struct px_track t = track(trk_l, trk_r, n, 5.0f, fs);
    struct px_params p = params(1.0f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO);
    p.beats = 0.25f;
    run(&t, p, fs, 256, n, 0, 0);
    const int64_t d = lrintf(0.125f * fs);
    CHECK(PX.echo_d == d);
    CHECK(out_l[at] == 1.0f);
    out_l[at] = 0.0f;
    float g = 1.0f;
    int ok = 1;
    for (int k = 1; at + k * d < n; k++) {
        ok &= near(out_l[at + k * d], g, 1e-6f);
        out_l[at + k * d] = 0.0f;
        g *= 0.5f;
    }
    CHECK(ok);
    float rest = 0.0f;
    for (int64_t i = 0; i < n; i++) rest = fmaxf(rest, fabsf(out_l[i]));
    CHECK(rest < 1e-6f);
}

/* Head 0 starts its chunks at 0, D, 2D...; head 1 half a chunk earlier. A head plays the
 * chunk before its own backwards, so an impulse at F in chunk [c - D, c) comes out at
 * 2c - 1 - F with weight sin^2(pi (i + 0.5) / D), i = frames into the chunk. Two
 * impulses inside one chunk come out in reverse order. */
static void test_reverse_delay_impulse(void)
{
    const float fs = 48000;
    const int64_t D = 24000, n = 13 * D, f1 = 10 * D + 100, f2 = 10 * D + 300;
    silence(trk_l, trk_r, n);
    trk_l[f1] = trk_r[f1] = 1.0f;
    trk_l[f2] = trk_r[f2] = 0.5f;
    struct px_track t = track(trk_l, trk_r, n, 5.0f, fs);
    struct px_params p = params(1.0f, PX_LEFT_PRE_ECHO, PX_RIGHT_REVERSE_DELAY);
    p.feedback = 0.0f;
    run(&t, p, fs, 128, n, 0, 0);
    struct { int64_t c, f; float amp; } hits[] = {
        {11 * D, f1, 1.0f}, {11 * D, f2, 0.5f},           /* head 0, chunk [10D, 11D) */
        {10 * D + D / 2, f1, 1.0f}, {10 * D + D / 2, f2, 0.5f}, /* head 1, chunk [9.5D, 10.5D) */
    };
    out_l[f1] -= 1.0f;
    out_l[f2] -= 0.5f; /* the dry hits */
    int ok = 1;
    for (int h = 0; h < 4; h++) {
        int64_t at = 2 * hits[h].c - 1 - hits[h].f, i = at - hits[h].c;
        float s = sinf(3.14159265f * ((float)i + 0.5f) / (float)D);
        ok &= near(out_l[at], hits[h].amp * s * s, 1e-5f);
        out_l[at] = 0.0f;
    }
    CHECK(ok);
    CHECK(2 * 11 * D - 1 - f2 < 2 * 11 * D - 1 - f1); /* reversed */
    float rest = 0.0f;
    for (int64_t i = 0; i < n; i++) rest = fmaxf(rest, fabsf(out_l[i]));
    CHECK(rest < 1e-6f);
}

static double energy(const float *x, int64_t a, int64_t b)
{
    double e = 0;
    for (int64_t i = a; i < b; i++) e += (double)x[i] * x[i];
    return e;
}

static void test_reverse_reverb_impulse(float fs)
{
    const int64_t n = (int64_t)(5 * fs), at = (int64_t)(4 * fs);
    silence(trk_l, trk_r, n);
    trk_l[at] = trk_r[at] = 1.0f;
    struct px_track t = track(trk_l, trk_r, n, 5.0f, fs);
    run(&t, params(-1.0f, PX_LEFT_REVERSE_REVERB, PX_RIGHT_ECHO), fs, 256, n, 0, 0);
    out_l[at] -= 1.0f;
    out_r[at] -= 1.0f;
    CHECK(near(PX.rr_t60, 0.5f, 1e-6f));
    const int64_t q = (int64_t)(0.125 * fs), L = PX.rr_len, S = PX.rr_seg;
    double e1 = energy(out_l, at - q, at), e2 = energy(out_l, at - 2 * q, at - q);
    double e3 = energy(out_l, at - 3 * q, at - 2 * q), e4 = energy(out_l, at - 4 * q, at - 3 * q);
    double total = energy(out_l, 0, n);
    /* a swell: every eighth of a second closer to the hit is louder (the decay is 60 dB
     * over 0.5 s, so about 15 dB per step; ask for 10) */
    CHECK(e1 > 10.0 * e2 && e2 > 10.0 * e3 && e3 > 10.0 * e4);
    CHECK(energy(out_l, at, n) == 0.0 && energy(out_r, at, n) == 0.0); /* nothing after the hit */
    CHECK(energy(out_l, 0, at - S - L - 1) == 0.0);                 /* nothing the window cannot see */
    CHECK(energy(out_l, at - S - L - 1, at - L) < 1e-6 * total);    /* the cut-off tail */
    CHECK(energy(out_r, at - q, at) > 0.5 * e1 && energy(out_r, at - q, at) < 2.0 * e1);
    /* left and right are decorrelated, not copies */
    double cross = 0;
    for (int64_t i = at - 4 * q; i < at; i++) cross += (double)out_l[i] * out_r[i];
    CHECK(fabs(cross) < 0.5 * sqrt(energy(out_l, at - 4 * q, at) * energy(out_r, at - 4 * q, at)));
    float peak = 0;
    for (int64_t i = 0; i < n; i++) peak = fmaxf(peak, fabsf(out_l[i]));
    printf("reverse reverb %.0f Hz: T60 %.3f s, window %lld, segment %lld, peak %.3f, last 1/8 s %.1f dB over the one before\n",
           fs, PX.rr_t60, (long long)L, (long long)S, peak, 10 * log10(e1 / e2));
}

/* steady noise through a full reverse reverb: the swell sits a few dB under the dry
 * level (pre_echo.h rr_norm), at every rate and division */
static void test_reverse_reverb_level(void)
{
    const float rates[] = {44100, 48000, 96000}, beats[] = {0.25f, 1.0f, 4.0f};
    for (int r = 0; r < 3; r++)
        for (int b = 0; b < 3; b++) {
            const float fs = rates[r];
            const int64_t n = (int64_t)(7 * fs);
            noise(trk_l, trk_r, n, 6);
            struct px_track t = track(trk_l, trk_r, n, 6.0f, fs);
            struct px_params p = params(-1.0f, PX_LEFT_REVERSE_REVERB, PX_RIGHT_ECHO);
            p.beats = beats[b];
            run(&t, p, fs, 512, n, 0, 0);
            double wet = 0, dry = 0;
            for (int64_t i = (int64_t)(3 * fs); i < (int64_t)(5 * fs); i++) {
                double w = (double)out_l[i] - dry_l[i];
                wet += w * w;
                dry += (double)dry_l[i] * dry_l[i];
            }
            double db = 10 * log10(wet / dry);
            CHECK(db > -6.0 && db < 0.0);
            if (b == 1) printf("reverse reverb level %.0f Hz: %.1f dB under dry (T60 %.3f s)\n", fs, -db, PX.rr_t60);
        }
}

static void test_divisions(void)
{
    const float fs = 48000;
    const float beats[] = {1.0f / 16, 1.0f / 8, 1.0f / 4, 1.0f / 2, 1.0f, 2.0f, 4.0f, 8.0f, 1.0f / 64};
    const float want[] = {1.0f / 16, 1.0f / 8, 1.0f / 4, 1.0f / 2, 1.0f, 2.0f, 4.0f, 4.0f, 1.0f / 16};
    struct px_track t = track(trk_l, trk_r, 1000, 10.0f, fs);
    struct px_provider prov = px_track_provider(&t);
    for (unsigned i = 0; i < sizeof beats / sizeof *beats; i++) {
        px_init(&PX, fs, &prov);
        PX.p.beats = beats[i];
        PX.p.bpm = 120.0f;
        CHECK(px_pe_spacing(&PX) == lrintf(want[i] * 0.5f * fs));
        CHECK(px_echo_spacing(&PX) == lrintf(want[i] * 0.5f * fs));
    }
    PX.p.beats = 4.0f;
    PX.p.bpm = 40.0f; /* 6 s: the echo line holds 4 */
    CHECK(px_echo_spacing(&PX) == (int)(4.0 * fs));
    CHECK(px_rev_spacing(&PX) == (int)(2.0 * fs));
}

/* ---- block size ----------------------------------------------------------------- */

static float ref_l[MAXF], ref_r[MAXF];

static void test_block_size(void)
{
    const float fs = 48000;
    const int64_t n = 3 * 48000;
    noise(trk_l, trk_r, n, 3);
    const struct px_params cfg[] = {
        params(-0.7f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO),
        params(-0.9f, PX_LEFT_REVERSE_REVERB, PX_RIGHT_ECHO),
        {-1, 120, 0.0625f, 0.5f, PX_LEFT_REVERSE_REVERB, PX_RIGHT_ECHO},
        params(0.8f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO),
        params(0.6f, PX_LEFT_PRE_ECHO, PX_RIGHT_REVERSE_DELAY),
    };
    const uint32_t blocks[] = {1, 7, 512, 1000, 1024, 4096};
    for (unsigned c = 0; c < sizeof cfg / sizeof *cfg; c++) {
        struct px_track t = track(trk_l, trk_r, n, 5.0f, fs);
        run(&t, cfg[c], fs, 128, n, 0, 0);
        memcpy(ref_l, out_l, (size_t)n * sizeof(float));
        memcpy(ref_r, out_r, (size_t)n * sizeof(float));
        for (unsigned b = 0; b < sizeof blocks / sizeof *blocks; b++) {
            t = track(trk_l, trk_r, n, 5.0f, fs);
            run(&t, cfg[c], fs, blocks[b], n, 0, 0);
            CHECK(PX.starvations == 0);
            int same = memcmp(out_l, ref_l, (size_t)n * sizeof(float)) == 0 &&
                       memcmp(out_r, ref_r, (size_t)n * sizeof(float)) == 0;
            CHECK(same);
            if (!same) fprintf(stderr, "config %u block %u differs from block 128\n", c, blocks[b]);
        }
    }
}

/* ---- continuity: no click across any transition --------------------------------- */

struct story {
    const char *name;
    struct px_params p;
    int64_t at; /* output frame of the event */
    int kind;
};

enum { SEEK, BLIND, LOOP, LOAD, DIVISION, NUDGE, TEMPO, ECHO_DIV, RIGHT_STYLE, SWEEP, LEFT_STYLE, JUMP, REVERSE };

static void ev_story(int64_t f, struct px_track *t, struct px_params *p, int64_t *pos, void *ud)
{
    const struct story *s = ud;
#define HIT(x) ((x) >= f && (x) < f + 128) /* the continuity runs use 128-frame blocks */
    if (HIT(s->at)) {
        switch (s->kind) {
        case SEEK: /* hot cue: same track, 1.37 s further on */
            t->seek_to = px_track_frame(t, *pos) + 65760;
            t->start = *pos;
            t->gen++;
            break;
        case BLIND: /* scratch: the deck cannot know what comes */
            t->blind = 1;
            break;
        case LOOP: /* loop in: a 1-beat loop starting here */
            t->loop_in = px_track_frame(t, *pos);
            t->loop_out = t->loop_in + 24000;
            t->gen++;
            break;
        case LOAD: /* another track */
            t->seek_to = px_track_frame(t, *pos);
            t->start = *pos;
            t->l = trk2_l;
            t->r = trk2_r;
            t->gen++;
            break;
        case DIVISION: p->beats = 0.5f; break;
        case NUDGE: p->bpm = 120.4f; break;
        case TEMPO: p->bpm = 126.0f; break;
        case ECHO_DIV: p->beats = 0.75f; break;
        case RIGHT_STYLE: p->right = PX_RIGHT_REVERSE_DELAY; break;
        case SWEEP: p->control = -p->control; break;
        case LEFT_STYLE: p->left = p->left == PX_LEFT_PRE_ECHO ? PX_LEFT_REVERSE_REVERB : PX_LEFT_PRE_ECHO; break;
        case JUMP: *pos += 12345; t->start += 12345; break; /* the host's clock skips; content does not */
        case REVERSE: /* reverse play: the deck runs backwards from here; future unknown */
            t->blind = 1;
            break;
        }
    }
    if (HIT(s->at + 24000)) {
        if (s->kind == BLIND) { /* the platter is let go somewhere else */
            t->blind = 0;
            t->seek_to = px_track_frame(t, *pos) + 30000;
            t->start = *pos;
            t->gen++;
        }
        if (s->kind == LOOP) { /* loop out */
            t->seek_to = px_track_frame(t, *pos);
            t->start = *pos;
            t->loop_in = t->loop_out = 0;
            t->gen++;
        }
    }
    if (HIT(s->at + 48000) && s->kind == REVERSE) { /* forward again from where it got to */
        t->blind = 0;
        t->gen++;
    }
}

static float max_step(const float *a, const float *b, int64_t from, int64_t to)
{
    float m = 0, prev = a[from - 1] - b[from - 1];
    for (int64_t i = from; i < to; i++) {
        float w = a[i] - b[i], s = fabsf(w - prev);
        if (s > m) m = s;
        prev = w;
    }
    return m;
}

static void tone(float *l, float *r, int64_t n, float hz, float fs)
{
    for (int64_t i = 0; i < n; i++) {
        l[i] = 0.5f * sinf(6.2831853f * hz * (float)i / fs);
        r[i] = 0.5f * sinf(6.2831853f * hz * (float)i / fs + 1.0f);
    }
}

static void test_continuity(void)
{
    const float fs = 48000;
    const int64_t n = 8 * 48000, at = 3 * 48000 + 64 * 37; /* mid-block: events land on the next block start */
    tone(trk_l, trk_r, 2 * n, 110.0f, fs); /* longer than the run: no track end in view */
    tone(trk2_l, trk2_r, 2 * n, 220.0f, fs);
    const struct px_params pe = params(-1.0f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO);
    const struct px_params rv = params(-1.0f, PX_LEFT_REVERSE_REVERB, PX_RIGHT_ECHO);
    const struct px_params ec = params(1.0f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO);
    const struct story stories[] = {
        {"pre-echo seek / cue", pe, at, SEEK},
        {"pre-echo scratch then release elsewhere", pe, at, BLIND},
        {"pre-echo loop in, loop out", pe, at, LOOP},
        {"pre-echo track load", pe, at, LOAD},
        {"pre-echo division 1 -> 1/2", pe, at, DIVISION},
        {"pre-echo tempo nudge (no relatch)", pe, at, NUDGE},
        {"pre-echo tempo 120 -> 126", pe, at, TEMPO},
        {"pre-echo reverse play", pe, at, REVERSE},
        {"pre-echo host clock jump", pe, at, JUMP},
        {"reverse reverb seek", rv, at, SEEK},
        {"reverse reverb scratch", rv, at, BLIND},
        {"reverse reverb loop", rv, at, LOOP},
        {"reverse reverb track load", rv, at, LOAD},
        {"reverse reverb division", rv, at, DIVISION},
        {"echo division 1 -> 3/4", ec, at, ECHO_DIV},
        {"echo -> reverse delay", ec, at, RIGHT_STYLE},
        {"full left -> full right", pe, at, SWEEP},
        {"full right -> full left", ec, at, SWEEP},
        {"pre-echo -> reverse reverb", pe, at, LEFT_STYLE},
        {"reverse reverb -> pre-echo", rv, at, LEFT_STYLE},
    };
    for (unsigned s = 0; s < sizeof stories / sizeof *stories; s++) {
        struct px_track t = track(trk_l, trk_r, 2 * n, 5.0f, fs);
        run(&t, stories[s].p, fs, 128, n, ev_story, (void *)&stories[s]);
        /* the steady wet signal on either side of the event sets the bar: a 110 Hz (or
         * 220 Hz) sine moves at most ~0.015 per frame per unit of level; any cut or step
         * would move by a sizeable part of the whole level in one frame */
        float before = max_step(out_l, dry_l, at - 48000, at - 1000);
        float after = max_step(out_l, dry_l, at + 3 * 48000, n);
        float bar = fmaxf(before, after) * 1.3f + 1e-4f;
        float worst = fmaxf(max_step(out_l, dry_l, at - 1000, at + 3 * 48000),
                            max_step(out_r, dry_r, at - 1000, at + 3 * 48000));
        int ok = worst <= bar && before > 0.001f;
        CHECK(ok);
        printf("%-42s steady step %.4f / %.4f  worst %.4f  %s (transitions %u, starvations %u)\n",
               stories[s].name, before, after, worst, ok ? "ok" : "CLICK", PX.transitions, PX.starvations);
        if (stories[s].kind == NUDGE) CHECK(PX.transitions == 0);
        if (stories[s].kind == SEEK || stories[s].kind == LOAD) CHECK(PX.transitions == 1);
    }
}

/* ---- robustness ----------------------------------------------------------------- */

static void test_nan(void)
{
    const float fs = 48000;
    const int64_t n = 3 * 48000, a = 48000, b = 48100;
    noise(trk_l, trk_r, n, 4);
    for (int64_t i = a; i < b; i++) trk_l[i] = trk_r[i] = (i & 1) ? NAN : INFINITY;
    const struct px_params cfg[] = {
        params(-1.0f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO),
        params(-1.0f, PX_LEFT_REVERSE_REVERB, PX_RIGHT_ECHO),
        params(1.0f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO),
        params(1.0f, PX_LEFT_PRE_ECHO, PX_RIGHT_REVERSE_DELAY),
    };
    for (unsigned c = 0; c < sizeof cfg / sizeof *cfg; c++) {
        struct px_track t = track(trk_l, trk_r, n, 5.0f, fs);
        run(&t, cfg[c], fs, 128, n, 0, 0);
        int finite = 1;
        for (int64_t i = 0; i < n; i++)
            if (i < a || i >= b) finite &= isfinite(out_l[i]) && isfinite(out_r[i]);
        CHECK(finite); /* only the frames that were not numbers in the dry stay so */
    }
}

static void test_horizon(void)
{
    const float fs = 48000;
    const int64_t n = 4 * 48000;
    noise(trk_l, trk_r, n, 5);
    struct px_track t = track(trk_l, trk_r, n, 1.0f, fs); /* the deck renders 1 s ahead */
    run(&t, params(-1.0f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO), fs, 128, n, 0, 0);
    CHECK(PX.pe_k == 1 && PX.starvations == 0); /* the second tap (1 s ahead) is out of reach */
    t = track(trk_l, trk_r, n, 1.0f, fs);
    struct px_params p = params(-1.0f, PX_LEFT_REVERSE_REVERB, PX_RIGHT_ECHO);
    p.beats = 4.0f; /* asks for a 2 s swell */
    run(&t, p, fs, 128, n, 0, 0);
    CHECK(PX.rr_t60 < 0.4f && PX.rr_t60 > 0.3f && PX.starvations == 0);
    double e = energy(out_l, 2 * 48000, n) - energy(dry_l, 2 * 48000, n);
    CHECK(fabs(e) > 1.0); /* and it does play */
}

static void test_recovery(void)
{
    CHECK(px_init(&PX, 192000, NULL) != 0);
    CHECK(px_init(&PX, NAN, NULL) != 0);
    trk_l[0] = 0.125f;
    px_process(&PX, 0, trk_l, trk_r, out_l, out_r, 1);
    CHECK(out_l[0] == trk_l[0]);
    for (int i = 0; i < MAXF; ++i) trk_l[i] = trk_r[i] = 0.25f;
    for (int side = -1; side <= 1; side += 2) {
        struct px_track t = track(trk_l, trk_r, MAXF, 6, 48000);
        struct px_params p = params(side, PX_LEFT_PRE_ECHO, PX_RIGHT_REVERSE_DELAY);
        p.feedback = 0;
        run(&t, p, 48000, 128, 96000, NULL, NULL);
        p.beats = 0.5f;
        px_set_params(&PX, &p);
        px_process(&PX, 1096000, trk_l, trk_r, out_l, out_r, 48000);
        if (side > 0) {
            float error = 0;
            for (int i = 0; i < 48000; ++i) error = fmaxf(error, fabsf(out_l[i] - 0.5f));
            CHECK(error < 1e-5f);
        }
        float last = out_l[47999];
        CHECK(last > 0.4f);
        p.left = p.right = 0;
        px_set_params(&PX, &p);
        px_process(&PX, 1144000, trk_l, trk_r, out_l, out_r, 1024);
        CHECK(fabsf(out_l[0] - last) < 0.005f && out_l[1023] == 0.25f);
        p.control = p.beats = p.bpm = p.feedback = NAN;
        px_set_params(&PX, &p);
        px_process(&PX, 1145024, trk_l, trk_r, out_l, out_r, 128);
        p = params(-side, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO);
        px_set_params(&PX, &p);
        px_process(&PX, 1145152, trk_l, trk_r, out_l, out_r, 48000);
        CHECK(isfinite(PX.x) && fabsf(PX.x + side) < 1e-4f && out_l[47999] > 0.4f);
    }
}

int main(void)
{
    test_centre_is_dry();
    test_zero_latency();
    const float rates[] = {44100, 48000, 96000};
    for (int r = 0; r < 3; r++) {
        test_pre_echo_impulse(rates[r]);
        test_echo_impulse(rates[r]);
        test_reverse_reverb_impulse(rates[r]);
    }
    test_reverse_reverb_level();
    test_reverse_delay_impulse();
    test_divisions();
    test_block_size();
    test_continuity();
    test_nan();
    test_horizon();
    test_recovery();
    if (failures) {
        fprintf(stderr, "test_pre_echo: %d failure(s)\n", failures);
        return 1;
    }
    printf("test_pre_echo: all passed\n");
    return 0;
}
