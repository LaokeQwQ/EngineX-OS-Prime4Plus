/* song_reader.h: the song with Key Lock off (#464).
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_song_reader.c -lm -o song-reader && ./song-reader
 * Also with ASan / UBSan, and for the decks' 32-bit programs. The numbers for people are in tools/src-lab/song_reader_report.c. */
#include <assert.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "song_reader.h"

#define CHECK(ok, ...) do { checks++; if (!(ok)) { fails++; printf("FAIL %s:%d ", __func__, __LINE__); printf(__VA_ARGS__); puts(""); } } while (0)
static unsigned checks, fails;

enum { SONG = 1 << 18 };
struct song {
    float *ch[SR_CHANNELS];
    unsigned asks, frames, most;
    int gone;
};
static struct song song;
static struct sr_reader deck;
static struct sr_tables *tables[2]; /* 32 and 64 taps */

static int fetch(void *from, int64_t at, uint32_t n, uint32_t channels, float *const to[])
{
    struct song *s = from;
    s->asks++;
    s->frames += n;
    if (n > s->most) s->most = n;
    assert(n && n <= SR_KEEP);
    for (uint32_t c = 0; c < channels; c++)
        for (uint32_t i = 0; i < n; i++) to[c][i] = at + i >= 0 && at + i < SONG ? s->ch[c][at + i] : 0.0f;
    return !s->gone;
}

/* Engine's own curve, as in live_stems.h (ls_between). */
static uint32_t engine_calls;
static uint32_t engine(double at, void *self, uint32_t channels, float *out)
{
    struct song *s = self;
    int64_t p = (int64_t)floor(at);
    const float t = (float)(at - (double)p), u = t + 1.f;
    engine_calls++;
    if (p < 1 || p + 2 >= SONG) return 0;
    for (uint32_t k = 0; k < channels; k++) {
        const float *f = s->ch[k] + p, a = f[-1], b = f[0], c = f[1], d = f[2];
        const float x = (b + d) * 0.5f - c, y = (a + c) * 0.5f - b;
        out[k] = t * (b + t * t * x + t * ((c - b) - x)) + (1.f - t) * (a + y * u * u + ((b - a) - y) * u);
    }
    return 1;
}

static double noise(void)
{
    static uint64_t v = 88172645463325252ull;
    v ^= v << 13; v ^= v >> 7; v ^= v << 17;
    return (double)(v >> 11) / 4503599627370496.0 - 1.0;
}
static void song_noise(void)
{
    for (unsigned c = 0; c < SR_CHANNELS; c++) for (unsigned i = 0; i < SONG; i++) song.ch[c][i] = (float)(0.9 * noise());
}
static double tone_f; /* cycles per frame of the song */
static void song_tone(double f)
{
    tone_f = f;
    for (unsigned c = 0; c < 2; c++) { /* the tests with tones listen to two channels */
        const double turn = 2 * cos(2 * M_PI * f);
        for (unsigned k = 0; k < SONG; k += 256) {
            double a = 0.5 * sin(2 * M_PI * f * k + 0.7 * c), b = 0.5 * sin(2 * M_PI * f * (k + 1.0) + 0.7 * c);
            for (unsigned i = 0; i < 256; i++) {
                const double next = turn * b - a;
                song.ch[c][k + i] = (float)a;
                a = b;
                b = next;
            }
        }
    }
}
static double tone_at(double at, unsigned c) { return 0.5 * sin(2 * M_PI * tone_f * at + 0.7 * c); }
static void fresh(void)
{
    memset(&deck, 0, sizeof deck);
    song.asks = song.frames = song.most = 0;
    song.gone = 0;
    engine_calls = 0;
}

/* At normal speed, on the frames, the song comes back bit for bit: both ways, standing, and wherever a slower deck meets a frame. */
static void test_same_bits(void)
{
    song_noise();
    song.ch[0][5000] = -0.0f; song.ch[1][5001] = 1e-41f; song.ch[0][5002] = 1.9f;
    for (unsigned q = 0; q < 2; q++) {
        const struct sr_tables *t = tables[q];
        static const double step[] = {1, -1, 0.5, -0.25, 0, 0.125};
        for (unsigned s = 0; s < sizeof step / sizeof *step; s++)
            for (unsigned ch = 1; ch <= SR_CHANNELS; ch++) {
                unsigned wrong = 0, met = 0;
                fresh();
                for (unsigned i = 0; i < 4000; i++) {
                    const double at = 5000 + i * step[s];
                    float out[SR_CHANNELS];
                    CHECK(sr_frame(&deck, t, at, ch, fetch, &song, out), "no frame at %f", at);
                    if (at != floor(at)) continue;
                    met++;
                    for (unsigned c = 0; c < ch; c++) wrong += memcmp(&out[c], &song.ch[c][(int)at], 4) != 0;
                }
                CHECK(!wrong && met >= 500, "taps %u step %g channels %u: %u of %u frames changed", t->taps, step[s], ch, wrong, met);
            }
    }
}

/* I0(beta * sqrt(1 - r * r)), by its integral. */
static double cyl_bessel(double beta, double r)
{
    const double z = beta * sqrt(r * r < 1 ? 1 - r * r : 0);
    double sum = 0;
    for (int i = 0; i < 24; i++) sum += exp(z * cos(M_PI * (i + 0.5) / 24));
    return sum / 24;
}
/* Every place and speed against the same filter in double precision, without tables. */
static double exact(const struct sr_tables *t, unsigned set, double at, unsigned c)
{
    const int n = (int)t->set[set].taps, half = n / 2;
    const double corner = 1.0 / sr_set_speed(set), beta = t->taps == 64 ? 9.0 : 6.5;
    const int64_t p = (int64_t)floor(at);
    double y = 0, sum = 0;
    for (int i = 0; i < n; i++) {
        const double x = i - half + 1 - (at - (double)p), r = x / half, s = x * corner;
        const double h = (fabs(s) < 1e-12 ? 1 : sin(M_PI * s) / (M_PI * s)) * cyl_bessel(beta, r);
        y += h * song.ch[c][p - half + 1 + i];
        sum += h;
    }
    return y / sum;
}
static void test_tables(void)
{
    static const double step[] = {0.91875, 0.94, 1.0, 1.02, 1.06, 1.5, 2.1768707483, 5.3, 7.9, -0.97, -1.06, -3.1};
    song_noise();
    for (unsigned q = 0; q < 2; q++) {
        const struct sr_tables *t = tables[q];
        double most = 0;
        for (unsigned s = 0; s < sizeof step / sizeof *step; s++) {
            fresh();
            for (unsigned i = 0; i < 400; i++) {
                const double at = 100000.37 + i * step[s];
                float out[2];
                CHECK(sr_frame(&deck, t, at, 2, fetch, &song, out), "no frame");
                if (i < 2) continue;
                const double speed = fabs(step[s]);
                CHECK(t->set[deck.set].speed >= speed * 0.9997 && (deck.set == 0 || t->set[deck.set - 1].speed < speed), "speed %g is played with the filter for %g", speed, t->set[deck.set].speed);
                for (unsigned c = 0; c < 2; c++) most = fmax(most, fabs(out[c] - exact(t, deck.set, at, c)));
            }
        }
        CHECK(most < 6e-6, "taps %u: off by %g", t->taps, most);
        printf("tables: %u taps, %zu KB, at most %.1f dB from the exact filter (noise at full level)\n", t->taps, sr_tables_bytes(t->taps) >> 10, 20 * log10(most));
    }
    CHECK(sr_tables_bytes(48) == 0 && sr_tables_bytes(0) == 0, "only 32 and 64");
}

/* NEON and the plain loop. */
static void test_neon(void)
{
    double most = 0;
    unsigned same = 0, all = 0;
    song_noise();
    for (unsigned q = 0; q < 2; q++)
        for (unsigned ch = 1; ch <= SR_CHANNELS; ch++) {
            static struct sr_reader other;
            struct sr_tables *t = tables[q];
            const unsigned neon = t->neon;
            fresh();
            memset(&other, 0, sizeof other);
            for (unsigned i = 0; i < 3000; i++) {
                const double at = 3000 + i * 1.2345 + (i > 1500 ? i * 0.7 : 0);
                float a[SR_CHANNELS], b[SR_CHANNELS];
                t->neon = 0;
                CHECK(sr_frame(&deck, t, at, ch, fetch, &song, a), "no frame");
                t->neon = neon;
                CHECK(sr_frame(&other, t, at, ch, fetch, &song, b), "no frame");
                for (unsigned c = 0; c < ch; c++, all++) {
                    same += !memcmp(&a[c], &b[c], 4);
                    most = fmax(most, fabs((double)a[c] - b[c]));
                }
            }
        }
    CHECK(most < 5e-7, "NEON differs by %g", most);
    printf("NEON %s: %u of %u values the same to the last bit, at most %.1f dB apart\n", tables[0]->neon ? "on" : "not here", same, all, 20 * log10(most + 1e-30));
}

/* The level of frequency f (cycles per output frame) in y, in units of a full sine. */
static double window[8192];
static double level(const float *y, unsigned n, double f)
{
    double re = 0, im = 0, sum = 0, c = 1, s = 0;
    const double dc = cos(2 * M_PI * f), ds = sin(2 * M_PI * f);
    assert(n == sizeof window / sizeof *window);
    for (unsigned k = 0; !window[n / 2] && k < n; k++) {
        const double x = 2 * M_PI * ((k + n / 2 + 1) % n) / n; /* the middle one last */
        window[(k + n / 2 + 1) % n] = 0.27105140069342 - 0.43329793923448 * cos(x) + 0.21812299954311 * cos(2 * x) - 0.06592544638803 * cos(3 * x) +
                                      0.01081174209837 * cos(4 * x) - 0.00077658482522 * cos(5 * x) + 0.00001388721735 * cos(6 * x);
    }
    for (unsigned i = 0; i < n; i++) {
        re += window[i] * y[i] * c;
        im += window[i] * y[i] * s;
        sum += window[i];
        const double turned = c * dc - s * ds;
        s = s * dc + c * ds;
        c = turned;
    }
    return 2 * hypot(re, im) / sum;
}
static double folded(double f) { f = fabs(f - round(f)); return f; }
static double db(double v) { return 20 * log10(v + 1e-12); }

/* hz of a song at `rate`, played at `step` frames of the song per output frame: the level of the tone, and of the strongest thing that is not it. */
enum { LOOK = 8192 };
static double play_tone(const struct sr_tables *t, double hz, double rate, double step, double *wrong)
{
    static float y[LOOK];
    song_tone(hz / rate);
    fresh();
    for (int i = -64; i < LOOK; i++) {
        float out[2];
        const double at = 9000.41 + i * step;
        if (t) CHECK(sr_frame(&deck, t, at, 2, fetch, &song, out), "no frame");
        else engine(at, &song, 2, out);
        if (i >= 0) y[i] = out[0];
    }
    const double f = hz / rate * step;
    *wrong = 0;
    for (int m = 1; m <= 4; m++) /* where a tone's images around every multiple of the song's rate come out */
        for (int side = -1; side <= 1; side += 2) {
            const double image = folded(m * step + side * f);
            if (fabs(image - folded(f)) > 16.0 / LOOK) *wrong = fmax(*wrong, level(y, LOOK, image) / 0.5); /* not where the tone is itself */
        }
    if (f > 0.5) *wrong = fmax(*wrong, level(y, LOOK, folded(f)) / 0.5);
    return level(y, LOOK, folded(f)) / 0.5;
}
static void test_sound(void)
{
    static const struct { double rate, unit, tempo; } play[] = {
        {44100, 48000, 0}, {44100, 48000, 2}, {44100, 48000, -6}, {44100, 48000, 6}, {44100, 44100, 0.01}, {44100, 44100, 2}, {44100, 44100, -2},
        {44100, 44100, 6}, {44100, 44100, -6}, {44100, 44100, 49.3}, {44100, 44100, -49.3}, {48000, 44100, 0}, {96000, 44100, 0}, {96000, 48000, 6}, {88200, 44100, -6}};
    for (unsigned q = 0; q < 2; q++) {
        const double top = q ? 19500 : 18500, clean = q ? -85 : -60;
        for (unsigned p = 0; p < sizeof play / sizeof *play; p++) {
            const double step = play[p].rate / play[p].unit * (1 + play[p].tempo / 100);
            for (double hz = 1000; hz <= 20000; hz += hz < 14000 ? 4333 : 500) {
                const double heard = hz * (1 + play[p].tempo / 100);
                double wrong, out = play_tone(tables[q], hz, play[p].rate, step, &wrong);
                if (heard <= top && hz <= top) {
                    CHECK(fabs(db(out)) < 0.1, "%u taps, %g -> %g %+g %%: %g Hz comes out at %.2f dB", q ? 64 : 32, play[p].rate, play[p].unit, play[p].tempo, hz, db(out));
                    CHECK(db(wrong) < clean, "%u taps, %g -> %g %+g %%: %g Hz has something at %.1f dB beside it", q ? 64 : 32, play[p].rate, play[p].unit, play[p].tempo, hz, db(wrong));
                }
            }
        }
        /* What does not fit any more must not come back into the part one hears: 30 kHz of a 96 kHz song, 21 kHz at +50 % (31.5 kHz). */
        double wrong;
        play_tone(tables[q], 30000, 96000, 96.0 / 44.1, &wrong);
        CHECK(db(wrong) < clean, "30 kHz folds back at %.1f dB", db(wrong));
        play_tone(tables[q], 21000, 44100, 1.5, &wrong);
        CHECK(db(wrong) < clean, "21 kHz at +50 %% folds back at %.1f dB", db(wrong));
    }
    /* The same measurement of Engine's curve: this is what the user of #464 saw. */
    double wrong, out = db(play_tone(NULL, 19000, 44100, 44.1 / 48, &wrong));
    CHECK(out < -3 && db(wrong) > -12, "Engine's curve: %.1f dB, image %.1f dB", out, db(wrong));
}

/* Whatever the hand does, what comes out is the song at that place. */
static void test_hands(void)
{
    static const char *const what[] = {"bend", "motor", "scratch", "backspin", "jog tremble", "through zero"};
    for (unsigned q = 0; q < 2; q++)
        for (unsigned w = 0; w < 6; w++) {
            double at = 120000.2, v = 1, most = 0;
            song_tone((w == 2 || w == 3 ? 2000 : 15000) / 44100.0);
            fresh();
            for (unsigned i = 0; i < 48000; i++) {
                const double s = i / 48000.0;
                switch (w) {
                case 0: v = 1 + 0.08 * sin(2 * M_PI * 3 * s); break;
                case 1: v = s < 0.5 ? 1 - 2 * s : 2 * s - 1; break; /* stops, and starts again */
                case 2: v = 5 * sin(2 * M_PI * 4 * s); break;
                case 3: v = s < 0.3 ? 1 : -7 * (1 - s); break;
                case 4: v = 1 + 0.03 * noise(); break;
                case 5: v = 0.05 * sin(2 * M_PI * 40 * s); break;
                }
                at += v;
                float out[2];
                CHECK(sr_frame(&deck, tables[q], at, 2, fetch, &song, out), "no frame");
                for (unsigned c = 0; c < 2; c++) most = fmax(most, fabs(out[c] - tone_at(at, c)));
            }
            CHECK(most < (q ? 2e-4 : 2e-3), "%s, %u taps: off by %.1f dB", what[w], q ? 64 : 32, db(most / 0.5));
            CHECK(song.most <= SR_KEEP && song.frames < 48000 * 9 + SR_KEEP, "%s: %u frames of the song in %u goes", what[w], song.frames, song.asks);
        }
}

/* A loop is heard without a seam: a tone that fits the loop inside it, noise outside. */
static void test_seam(void)
{
    static const int lens[] = {100, 441, 22050};
    for (unsigned l = 0; l < 3; l++)
        for (int way = 1; way >= -1; way -= 2)
            for (unsigned known = 0; known < 2; known++) {
                const int64_t start = 60000, end = start + lens[l];
                const double f = 10.0 * (lens[l] / 100) / lens[l], v = way * 0.91875; /* a whole number of waves */
                double at = way > 0 ? start + 3.3 : end - 3.3, most = 0, inside = 0;
                unsigned rounds = 0;
                song_noise();
                for (int64_t i = start; i < end; i++) for (unsigned c = 0; c < 2; c++) song.ch[c][i] = (float)(0.5 * sin(2 * M_PI * f * (double)(i - start)));
                fresh();
                for (unsigned i = 0; i < 100000 && rounds < 4; i++) {
                    float out[2];
                    if (known) sr_seam(&deck, start, end);
                    CHECK(sr_frame(&deck, tables[1], at, 2, fetch, &song, out), "no frame");
                    const double off = fabs(out[0] - 0.5 * sin(2 * M_PI * f * (at - (double)start)));
                    if (rounds) most = fmax(most, off); /* the first time in, noise lies before the start */
                    if (rounds && at > (double)start + 40 && at < (double)end - 40) inside = fmax(inside, off);
                    at += v;
                    if (at >= (double)end) at -= lens[l], rounds++;
                    if (at < (double)start) at += lens[l], rounds++;
                }
                CHECK(rounds == 4 && inside < 2e-4, "loop of %d: %u rounds, off by %g inside", lens[l], rounds, inside);
                if (known) CHECK(most < 2e-4, "loop of %d, way %d: off by %g at the seam", lens[l], way, most);
                else CHECK(most > 1e-2, "the test sees no seam where there is one");
            }
    fresh();
    sr_seam(&deck, 1000, 1010);
    CHECK(deck.loop_end == 0, "a loop of ten frames is none");
}

/* A jump is no speed: the treble stays. */
static void test_jump(void)
{
    song_noise();
    for (unsigned w = 0; w < 2; w++) {
        fresh();
        double at = 50000.5;
        for (unsigned i = 0; i < 2000; i++, at += w ? 1.06 : 1) {
            float out[2];
            if (i % 300 == 299) at += i % 600 == 299 ? 30000 : -20011.7;
            if (i % 300 == 150) at += 9.5; /* sync moves it a little */
            CHECK(sr_frame(&deck, tables[1], at, 2, fetch, &song, out), "no frame");
            const unsigned want = w ? 3 : 0;
            if (i > 2) CHECK(deck.set == want, "after a jump the filter is %u, not %u", deck.set, want);
        }
        CHECK(song.frames < 2000 * 3 + 14 * SR_KEEP, "%u frames fetched", song.frames);
    }
}

/* A place that is not there: Engine's frame, no hammering, and a fade when it comes. The setting fades as well, and off is Engine alone. */
static void test_engine_beside(void)
{
    const struct sr_tables *t = tables[1];
    float out[2], own[2];
    song_tone(18000 / 44100.0);
    fresh();
    song.gone = 1;
    double at = 70000.5;
    for (unsigned i = 0; i < 1000; i++, at++) {
        CHECK(sr_play(&deck, t, 1, at, 2, fetch, &song, engine, at, &song, out) == 1, "no frame");
        engine(at, &song, 2, own);
        CHECK(!memcmp(out, own, sizeof out), "not Engine's frame");
    }
    CHECK(song.asks <= 1000 / SR_AGAIN + 1, "asked %u times", song.asks);
    song.gone = 0;
    for (unsigned i = 0; i < 2000; i++, at++) {
        const int on = i < 1000;
        engine_calls = 0;
        CHECK(sr_play(&deck, t, on, at, 2, fetch, &song, engine, at, &song, out) == 1, "no frame");
        const unsigned own_calls = engine_calls;
        if (i == 900) CHECK(own_calls == 0 && fabs(out[0] - tone_at(at, 0)) < 1e-4, "still asks Engine, or it is not the clean song");
        engine(at, &song, 2, own);
        if (i > 1100) CHECK(!memcmp(out, own, sizeof out), "off is not Engine's frame");
        const double clean = tone_at(at, 0), way = fabs(clean - own[0]);
        CHECK(way < 1e-3 || ((out[0] - own[0]) / (clean - own[0]) > -0.01 && (out[0] - own[0]) / (clean - own[0]) < 1.01), "outside of the two at %u", i);
    }
    CHECK(deck.wet == 0.0f, "faded out");
    /* no tables yet, or a place that is none */
    fresh();
    CHECK(sr_play(&deck, NULL, 1, 70000.5, 2, fetch, &song, engine, 70000.5, &song, out) == 1 && engine_calls == 1 && !song.asks, "no tables: Engine");
    CHECK(!sr_frame(&deck, t, NAN, 2, fetch, &song, out) && !sr_frame(&deck, t, INFINITY, 2, fetch, &song, out) && !sr_frame(&deck, t, -1e300, 2, fetch, &song, out), "no place");
    CHECK(!sr_frame(&deck, t, 1, 0, fetch, &song, out) && !sr_frame(&deck, t, 1, SR_CHANNELS + 1, fetch, &song, out), "channels");
    /* search at a hundred times the speed: not fetched for nothing */
    fresh();
    for (unsigned i = 0; i < 1000; i++) sr_play(&deck, t, 1, 1000 + i * 100.0, 2, fetch, &song, engine, 1000 + i * 100.0, &song, out);
    CHECK(song.asks <= 4, "%u fetches at 100 times the speed", song.asks);
}

/* The song cannot be read in every fourth moment (its lock is taken): nobody hears that, because the next frames are fetched in time. */
static int fetch_busy(void *from, int64_t at, uint32_t n, uint32_t channels, float *const to[])
{
    static unsigned tries;
    if (++tries % 4 == 0 || (tries / 5) % 3 == 0) { /* and sometimes five in a row */
        for (uint32_t c = 0; c < channels; c++) for (uint32_t i = 0; i < n; i++) to[c][i] = 9;
        return 0;
    }
    return fetch(from, at, n, channels, to);
}
static void test_busy(void)
{
    static const double steps[] = {0.92, 1.0088, -0.92, 1.5};
    for (unsigned s = 0; s < 4; s++) {
        double at = 130000.3, most = 0;
        unsigned lost = 0;
        song_tone(4000 / 44100.0);
        fresh();
        for (unsigned i = 0; i < 40000; i++, at += steps[s]) {
            float out[2];
            if (!sr_frame(&deck, tables[1], at, 2, i < 200 ? fetch : fetch_busy, &song, out)) lost++;
            else most = fmax(most, fabs(out[0] - tone_at(at, 0)));
        }
        CHECK(!lost && most < 1e-4, "speed %g: %u frames lost, off by %g", steps[s], lost, most);
    }
    /* a hand that holds the record and trembles: the song is not fetched at every turn */
    fresh();
    for (unsigned i = 0; i < 48000; i++) {
        float out[2];
        CHECK(sr_frame(&deck, tables[1], 70000 + 6 * sin(i * 0.05) + noise(), 2, fetch, &song, out), "no frame");
    }
    CHECK(song.asks < 10, "%u fetches while the record is held", song.asks);
}

/* From one filter to the other without a step. */
static void test_change(void)
{
    static const double steps[] = {0.92, 1.3};
    for (unsigned s = 0; s < 2; s++) {
        double at = 50000.3, most = 0;
        song_tone(15000 / 44100.0);
        fresh();
        for (unsigned i = 0; i < 3000; i++, at += steps[s]) {
            float out[2], one[2], other[2];
            static struct sr_reader r[2];
            if (!i) memset(r, 0, sizeof r);
            const struct sr_tables *now = i / 500 % 2 ? tables[0] : tables[1];
            CHECK(sr_frame(&deck, now, at, 2, fetch, &song, out) && sr_frame(&r[0], tables[1], at, 2, fetch, &song, one) && sr_frame(&r[1], tables[0], at, 2, fetch, &song, other), "no frame");
            const unsigned since = i % 500 + 1;
            const double part = i < 500 || since > SR_FADE ? 1 : (double)since / (SR_FADE + 1);
            for (unsigned c = 0; c < 2; c++) {
                const double to = i / 500 % 2 ? other[c] : one[c], from = i / 500 % 2 ? one[c] : other[c];
                most = fmax(most, fabs(out[c] - (from + (to - from) * part)));
            }
        }
        CHECK(most < 1e-5, "a change at speed %g is off by %g", steps[s], most);
    }
}

/* The start and the end of the song; and another song. */
static void test_ends(void)
{
    float out[2];
    song_tone(1000 / 44100.0);
    fresh();
    for (double at = -300; at < 300; at += 0.7) {
        CHECK(sr_frame(&deck, tables[1], at, 2, fetch, &song, out) && isfinite(out[0]), "no frame");
        if (at < -33) CHECK(out[0] == 0.0f && out[1] == 0.0f, "something before the song");
    }
    for (double at = SONG - 300; at < SONG + 300; at += 0.7) CHECK(sr_frame(&deck, tables[1], at, 2, fetch, &song, out) && isfinite(out[0]), "no frame");
    CHECK(out[0] == 0.0f, "something behind the song");
    fresh();
    for (unsigned c = 0; c < 2; c++) memset(song.ch[c], 0, SONG * sizeof(float));
    CHECK(sr_frame(&deck, tables[1], 500, 2, fetch, &song, out) && out[0] == 0.0f, "silence");
    song_tone(1000 / 44100.0);
    sr_forget(&deck);
    CHECK(sr_frame(&deck, tables[1], 510, 2, fetch, &song, out) && out[0] != 0.0f, "sr_forget");
    memset(song.ch[0], 0, SONG * sizeof(float));
    sr_forget(&deck);
    CHECK(sr_frame(&deck, tables[1], 510, 2, fetch, &song, out) && out[0] == 0.0f, "sr_forget");
}

/* Nothing is written past what was asked for. */
static void test_room(void)
{
    song_noise();
    for (unsigned ch = 1; ch <= SR_CHANNELS; ch++) {
        float out[SR_CHANNELS + 1];
        for (unsigned i = 0; i <= SR_CHANNELS; i++) out[i] = 7;
        fresh();
        for (double at = 400; at < 900; at += 1.3) CHECK(sr_frame(&deck, tables[0], at, ch, fetch, &song, out), "no frame");
        for (unsigned i = ch; i <= SR_CHANNELS; i++) CHECK(out[i] == 7, "channel %u of %u", i, ch);
    }
}

int main(void)
{
    setvbuf(stdout, NULL, _IOLBF, 0);
    for (unsigned c = 0; c < SR_CHANNELS; c++) assert((song.ch[c] = malloc(SONG * sizeof(float))));
    for (unsigned q = 0; q < 2; q++) {
        assert(!posix_memalign((void **)&tables[q], 16, sr_tables_bytes(q ? 64 : 32)));
        sr_tables_make(tables[q], q ? 64 : 32);
    }
    test_same_bits();
    test_tables();
    test_neon();
    test_sound();
    test_hands();
    test_seam();
    test_jump();
    test_engine_beside();
    test_busy();
    test_change();
    test_ends();
    test_room();
    printf("song reader: %u checks, %u failed\n", checks, fails);
    return fails != 0;
}
