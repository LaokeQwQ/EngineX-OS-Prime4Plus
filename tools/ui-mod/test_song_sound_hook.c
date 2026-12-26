/* #464: the hook's part of the sound with Key Lock off (hook_song_frame), on a stand-in for Engine's DirectAccessSource that answers as the
 * real one was read to: the place function of the playback state, blocks that run backwards in reverse, a start that is no whole frame, the
 * source that is busy for a moment, pieces that are not decoded yet. With the programs as arguments: the functions and the fields are where
 * the hook expects them.
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_song_sound_hook.c -ldl -lpthread -lm -o song-hook && ./song-hook [Engine ...] */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
#include <stdlib.h>
#define UI_ROOT "/tmp/enginex-test-song-sound"
int hook_test_engine = 1;
static size_t taken;
static int refuse;
static void *test_calloc(size_t bytes) {
    taken += bytes;
    return refuse ? NULL : calloc(1, bytes);
}
#define SC_MEM_CALLOC(bytes) test_calloc(bytes)
#include "engine_ui_hook.c"
#include <assert.h>
#include <sys/wait.h>
#include <math.h>

#define COUNT(n) __atomic_fetch_add(&(n), 1, __ATOMIC_RELAXED) /* two decks play at once in test_parts */
#define CHECK(ok, ...) do { COUNT(checks); if (!(ok)) { fails++; printf("FAIL %s:%d ", __func__, __LINE__); printf(__VA_ARGS__); puts(""); } } while (0)
static unsigned checks, fails;

enum { SONG = 400000 };
#define PUT(self, off, type, v) (*(type *)((char *)(self) + (off)) = (v))
struct spot { _Alignas(8) char engine[64]; double key; }; /* the playback state: what Engine keeps there, and behind it what the place function needs */
struct source { _Alignas(8) char engine[256]; int busy, decoded; unsigned channels; float (*song)[SR_CHANNELS]; };
struct access { _Alignas(8) char engine[64]; };
static struct spot spots[2];
static struct source sources[2];
static struct access readers[2]; /* a deck's song and its Stems */
static float songs[2][SONG][SR_CHANNELS];
static double song_f; /* cycles per frame */
static unsigned asks, singles;

enum { SPOT_BACK = 5 * sizeof(void *) }; /* what slot 2 reads the way from; the hook asks the place function */
static double place_of(const struct spot *s, double at) { return SONG_FIELD(s, SPOT_BACK, int) ? s->key - at : s->key + at; }
static double place_plain(const void *s, double at) { return place_of(s, at); }
static const uintptr_t place_table[3] = {0, 0, (uintptr_t)place_plain};
static double spot_at(void *self, double at) { return place_of(SONG_FIELD(self, SONG_SPOT, const struct spot *), at); }

static int stock_read(void *self, float *const *ch, uint32_t channels, int64_t start, uint32_t n) { /* slot 2 */
    const struct source *s = SONG_FIELD(self, SONG_SOURCE, const struct source *);
    const int64_t frames = SONG_FIELD(self, SONG_FRAMES, int64_t);
    const int dir = SONG_FIELD(SONG_FIELD(self, SONG_SPOT, const char *), SPOT_BACK, int) ? -1 : 1;
    const int first = (int32_t)spot_at(self, (double)start) - (int32_t)SONG_FIELD(s, SOURCE_START, double), last = first + dir * (int)n - dir;
    int all = frames && !s->busy && ((first >= 0 && first <= frames) || (last >= 0 && last <= frames));
    const int none = !all;
    CHECK(first >= 0 && first < frames && last >= 0 && last < frames, "asked for [%d, %d] of %d", first, last, (int)frames);
    for (uint32_t i = 0; i < n; i++) {
        const int at = first + dir * (int)i;
        const int there = !none && at >= 0 && at < frames && at < s->decoded;
        if (!i) all &= there; /* only the first piece has a say: behind it Engine puts silence for one that is not there, and says yes (test_missing_piece) */
        for (uint32_t c = 0; c < channels; c++) ch[c][i] = there ? s->song[at][c] : 0.0f;
    }
    return all;
}
static uint32_t stock_frame(double at, void *self, uint32_t channels, float *out) { /* slot 4 */
    const struct source *s = SONG_FIELD(self, SONG_SOURCE, const struct source *);
    const int64_t frames = SONG_FIELD(self, SONG_FRAMES, int64_t);
    const double place = spot_at(self, at) - SONG_FIELD(s, SOURCE_START, double);
    COUNT(singles);
    for (uint32_t c = 0; c < channels; c++) out[c] = 0.0f;
    if (!frames || place < 0.0 || s->busy) return 0;
    const int p = (int)place;
    const float t = (float)(place - p);
    int all = 1;
    for (uint32_t c = 0; c < channels; c++) {
        float f[4];
        for (int k = 0; k < 4; k++) {
            const int i = p - 1 + k, there = i >= 0 && i < frames && i < s->decoded;
            if (t != 0.0f || k == 1) all &= there;
            f[k] = there ? s->song[i][c] : 0.0f;
        }
        out[c] = t == 0.0f ? f[1] : ls_between(f[0], f[1], f[2], f[3], t);
    }
    return (uint32_t)all;
}
static uint32_t stock_ask(double at, void *self, uint32_t channels, float *out) { /* the hook looks whether a frame is there: that is not heard */
    const uint32_t there = stock_frame(at, self, channels, out);
    __atomic_fetch_sub(&singles, 1, __ATOMIC_RELAXED);
    COUNT(asks);
    CHECK(place_of(SONG_FIELD(self, SONG_SPOT, const struct spot *), at) - SONG_FIELD(SONG_FIELD(self, SONG_SOURCE, const char *), SOURCE_START, double) > -1e-6, "asks before the song");
    return there;
}
static void *stock_attach(void *reader, void *source) {
    struct source *s = SONG_FIELD(reader, SONG_SOURCE, struct source *);
    if (source) s->song = source;
    return reader;
}
static _Alignas(4096) uintptr_t vtable[4096 / sizeof(uintptr_t)];

static void tone(unsigned k, double f) {
    song_f = f;
    for (unsigned c = 0; c < SR_CHANNELS; c++) for (int i = 0; i < SONG; i++) songs[k][i][c] = (float)(0.5 * sin(2 * M_PI * f * i + c));
}
static double heard_at(double place, unsigned c) { return 0.5 * sin(2 * M_PI * song_f * place + c); }

static void deck(double start, int virtual_place) {
    memset(spots, 0, sizeof spots);
    memset(sources, 0, sizeof sources);
    for (unsigned k = 0; k < 2; k++) {
        PUT(&readers[k], 0, uintptr_t, (uintptr_t)vtable);
        PUT(&readers[k], SONG_SPOT, void *, &spots[k]);
        PUT(&readers[k], SONG_SOURCE, void *, &sources[k]);
        PUT(&readers[k], SONG_FRAMES, int64_t, SONG);
        PUT(&sources[k], SOURCE_START, double, start);
        sources[k].song = songs[k];
        sources[k].decoded = SONG;
        spots[k].key = start;
        PUT(&spots[k], 0, const void *, place_table); /* a member function that is virtual is found by its place in the table */
        PUT(&spots[k], SPOT_FN, uintptr_t, virtual_place ? 2 * sizeof(uintptr_t) : (uintptr_t)place_plain);
        PUT(&spots[k], SPOT_ADJUST, intptr_t, virtual_place ? 1 : 0);
    }
}
static uint32_t frame(unsigned k, double at, uint32_t channels, float *out) { return ((song_frame_fn)vtable[4])(at, &readers[k], channels, out); }
static void turn(unsigned k, double at) { /* the reverse button: the song goes on from where it is, the other way */
    const double here = place_of(&spots[k], at);
    const int back = !SONG_FIELD(&spots[k], SPOT_BACK, int);
    PUT(&spots[k], SPOT_BACK, int, back);
    spots[k].key = back ? here + at : here - at;
}
static void forget_all(void) { __atomic_fetch_add(&song_loads, 1, __ATOMIC_ACQ_REL); }

/* Stock from the start: Engine's table is as it was, and no memory is taken, whatever is played. Clean: the first deck without key lock brings the tables. */
static void test_switching(void) {
    float out[2], own[2];
    double at = 1000.25;
    deck(0, 0);
    tone(0, 15000 / 44100.0);
    song_sound_settings(song_sound_of("stock\n"));
    for (int i = 0; i < 500; i++, at += 0.92) frame(0, at, 2, out);
    song_sound_poll();
    CHECK(vtable[4] == (uintptr_t)stock_frame && vtable[2] == (uintptr_t)stock_read && vtable[11] == (uintptr_t)stock_attach && !taken, "stock changes something");
    song_sound_settings(song_sound_of("clean\n"));
    CHECK(vtable[4] == (uintptr_t)hook_song_frame && vtable[2] == (uintptr_t)stock_read && vtable[11] == (uintptr_t)hook_sfx_attach && !taken, "clean: not taken, or memory before a deck needs it");
    for (int i = 0; i < 500; i++, at += 0.92) {
        frame(0, at, 2, out);
        stock_frame(at, &readers[0], 2, own);
        CHECK(!memcmp(out, own, sizeof out), "without tables Engine plays");
    }
    refuse = 1;
    song_sound_poll();
    CHECK(!song_plays, "no memory: it goes on as it was");
    refuse = 0;
    taken = 0;
    song_sound_poll();
    printf("memory: %zu KB\n", taken >> 10);
    CHECK(song_plays && taken < (1400u << 10), "%zu KB", taken >> 10);
    double most = 0;
    for (int i = 0; i < 4000; i++, at += 0.92) {
        CHECK(frame(0, at, 2, out) == 1, "no frame");
        if (i == 100) singles = 0;
        if (i > 100) for (unsigned c = 0; c < 2; c++) most = fmax(most, fabs(out[c] - heard_at(at, c)));
    }
    CHECK(most < 1e-4 && !singles, "clean is off by %g, Engine was asked %u times", most, singles);
    /* stock: Engine's own frames after a short fade; and clean again, without new memory */
    song_sound_settings(0);
    for (int i = 0; i < 1000; i++, at += 0.92) {
        frame(0, at, 2, out);
        stock_frame(at, &readers[0], 2, own);
        if (i > SR_FADE) CHECK(!memcmp(out, own, sizeof out), "stock is not Engine's frame");
    }
    const size_t before = taken;
    song_sound_settings(1);
    song_sound_poll();
    CHECK(taken == before && song_on && song_plays == &song_made, "tables are made twice");
    static const struct { const char *text; int sound; } words[] = {{"clean", 1}, {"stock\r\n", 0}, {"stock", 0}, {"", 1}, {"stocks", 1}, {"warm", 1}, {"later\n", 1}};
    for (unsigned i = 0; i < sizeof words / sizeof *words; i++) CHECK(song_sound_of(words[i].text) == words[i].sound, "\"%s\"", words[i].text);
}

/* The place is Engine's to the last bit of a frame: a start and a turning point between two frames, both ways, a function that is virtual. */
static void test_places(void) {
    static const double starts[] = {0, 1105, 0.5, 57.3};
    static const double speeds[] = {0.91875, 1, 1.06, -0.7, 2.3};
    tone(0, 6000 / 44100.0);
    for (unsigned v = 0; v < 2; v++)
        for (unsigned s = 0; s < 4; s++)
            for (unsigned w = 0; w < 5; w++) {
                float out[2];
                double at = 200000.37, most = 0;
                unsigned jumps = 0;
                deck(starts[s], (int)v);
                forget_all();
                singles = 0;
                for (int i = 0; i < 6000; i++, at += speeds[w]) {
                    if (i == 2000 || i == 3111 || i == 4500) turn(0, at), jumps++;
                    CHECK(frame(0, at, 2, out) == 1, "no frame");
                    const double place = place_of(&spots[0], at) - starts[s];
                    for (unsigned c = 0; i > 70 && c < 2; c++) most = fmax(most, fabs(out[c] - heard_at(place, c)));
                }
                CHECK(most < 3e-4 && singles <= SR_FADE, "start %g speed %g: off by %g with %u turns, Engine asked %u times", starts[s], speeds[w], most, jumps, singles);
            }
}

/* A deck's Stems, eight channels, beside its song, with threads of their own; and more readers than there are places. */
static void *play_parts(void *of) {
    const unsigned k = (unsigned)(uintptr_t)of;
    static __thread float out[SR_CHANNELS];
    double at = 5000.1, most = 0;
    for (int i = 0; i < 60000; i++, at += 1.02) {
        frame(k, at, k ? 8 : 2, out);
        for (unsigned c = 0; i > 70 && c < (k ? 8u : 2u); c++) most = fmax(most, fabs(out[c] - heard_at(at, c)));
    }
    return (void *)(uintptr_t)(most < 1e-3);
}
static void test_parts(void) {
    pthread_t t[2];
    void *ok;
    deck(0, 0);
    tone(0, 7000 / 44100.0);
    tone(1, 7000 / 44100.0);
    forget_all();
    for (uintptr_t k = 0; k < 2; k++) assert(!pthread_create(&t[k], NULL, play_parts, (void *)k));
    for (unsigned k = 0; k < 2; k++) {
        assert(!pthread_join(t[k], &ok));
        CHECK(ok, "%s is not clean", k ? "the Stems" : "the song");
    }
    /* More readers than places: Engine's curve for those, until a place was not used for two seconds. A place that another thread is in: the same. */
    float out[2], own[2];
    static struct access more[SONG_DECKS + 3];
    for (unsigned i = 0; i < SONG_DECKS + 3; i++) {
        more[i] = readers[0];
        for (int n = 0; n < 100; n++) hook_song_frame(7000.5 + n, &more[i], 2, out);
        stock_frame(7099.5, &more[i], 2, own);
        const int same = !memcmp(out, own, sizeof out);
        CHECK(i < SONG_DECKS - 2 ? !same && fabs(out[0] - heard_at(7099.5, 0)) < 1e-4 : same, "reader %u", i);
    }
    song_sound_poll();
    sfx_ticks += SONG_IDLE / 2;
    frame(0, 100, 2, out);
    sfx_ticks += SONG_IDLE / 2 + 5; /* the deck was read in between, the others were not */
    for (int n = 0; n < 100; n++) hook_song_frame(7000.5 + n, &more[SONG_DECKS + 2], 2, out);
    CHECK(fabs(out[0] - heard_at(7099.5, 0)) < 1e-4, "a place is not given back");
    unsigned kept = 0, once = 0;
    for (unsigned i = 0; i < SONG_DECKS; i++) kept += song_decks[i].self == &readers[0], once += song_decks[i].self == &more[SONG_DECKS + 2];
    CHECK(kept == 1 && once == 1, "the wrong place was given away: %u %u", kept, once);
    /* and nothing of what the one before had played is heard: the same length, the same provider, silence */
    static float silence[SONG][SR_CHANNELS];
    static struct source quiet;
    quiet = sources[0];
    quiet.song = silence;
    static struct access newer;
    newer = readers[0];
    PUT(&newer, SONG_SOURCE, void *, &quiet);
    for (unsigned i = 0; i < SONG_DECKS; i++) if (song_decks[i].self == &more[SONG_DECKS + 2]) hook_song_frame(7100.5, &more[SONG_DECKS + 2], 2, out);
    sfx_ticks += SONG_IDLE + 5;
    for (unsigned i = 0; i < SONG_DECKS; i++) if (song_decks[i].self != &more[SONG_DECKS + 2]) song_decks[i].tick = sfx_ticks; /* that one is the oldest */
    hook_song_frame(7100.5, &newer, 2, out);
    CHECK(out[0] == 0.0f && out[1] == 0.0f, "a new reader hears the one before it: %g", out[0]);
    for (unsigned i = 0; i < SONG_DECKS; i++) if (song_decks[i].self == &readers[0]) song_decks[i].busy = 1;
    frame(0, 7099.5, 2, out);
    CHECK(!memcmp(out, own, sizeof out), "two threads in one place");
    for (unsigned i = 0; i < SONG_DECKS; i++) song_decks[i].busy = 0, song_decks[i].self = NULL;
}

/* Another song in the same reader: nothing of the old one. A piece that is not decoded, a source that is busy: Engine's frame, and then clean again. */
static void test_loads(void) {
    float out[2], own[2];
    static float other[SONG][SR_CHANNELS]; /* silence */
    deck(0, 0);
    tone(0, 5000 / 44100.0);
    forget_all();
    double at = 30000.3;
    for (int i = 0; i < 500; i++, at += 1.01) frame(0, at, 2, out);
    CHECK(fabs(out[0]) + fabs(out[1]) > 0.01, "plays");
    ((void *(*)(void *, void *))vtable[11])(&readers[0], other);
    frame(0, at, 2, out);
    CHECK(out[0] == 0.0f && out[1] == 0.0f, "the old song is heard after a load: %g", out[0]);
    sources[0].song = songs[0];
    forget_all();
    sources[0].decoded = 50000;
    at = 49000.3;
    unsigned clean = 0;
    for (int i = 0; i < 1500; i++, at += 1) {
        const uint32_t got = frame(0, at, 2, out);
        const uint32_t engine_got = stock_frame(at, &readers[0], 2, own);
        if (at < 49700) CHECK(got && fabs(out[0] - heard_at(at, 0)) < (i > 70 ? 1e-4 : 0.1), "clean before the end of what is decoded");
        if (at > 50010) CHECK(got == engine_got && !memcmp(out, own, sizeof out), "Engine's answer where nothing is decoded");
    }
    sources[0].decoded = SONG;
    for (int i = 0; i < 1500; i++, at += 1) {
        frame(0, at, 2, out);
        clean += fabs(out[0] - heard_at(at, 0)) < 1e-4;
    }
    CHECK(clean > 1500 - SR_AGAIN - SR_FADE - 5, "clean again after the piece came: %u", clean);
    sources[0].busy = 1;
    asks = 0;
    for (int i = 0; i < 640; i++, at += 1) frame(0, at, 2, out);
    CHECK(asks <= 640 / SR_AGAIN + 12, "asked %u times while it was busy", asks);
    /* Another thread takes the source's lock for a tenth of the time: Engine's own way has a hole each time, this has none. */
    unsigned holes = 0, own_holes = 0;
    for (int i = 0; i < 40000; i++, at += 1.01) {
        sources[0].busy = i > 500 && i % 97 < 10;
        frame(0, at, 2, out);
        own_holes += !stock_frame(at, &readers[0], 2, own);
        if (i > 200) holes += fabs(out[0] - heard_at(at, 0)) > 1e-3;
    }
    CHECK(!holes && own_holes > 3000, "%u frames are not clean while another thread reads, %u of Engine's", holes, own_holes);
    sources[0].busy = 0;
}

/* The next piece of the song comes late: it is there when the deck gets to it, but was not yet when the filter wanted to read ahead. Engine plays on
 * without a hole, and so does this. Both ways, and for a deck's parts as well. */
static void test_late_piece(void) {
    for (unsigned k = 0; k < 2; k++)
        for (unsigned back = 0; back < 2; back++) {
            float out[SR_CHANNELS];
            double most = 0, at = back ? 60400.3 : 59600.3;
            deck(0, 0);
            tone(k, 300 / 44100.0);
            forget_all();
            if (back) turn(k, at);
            /* forwards the songs ends at 60000 until the deck is 40 frames before it; backwards the other half is not there: not a case of this stand-in */
            if (!back) sources[k].decoded = 60000;
            for (int i = 0; i < 800; i++, at += 1.0) {
                if (at > 59960) sources[k].decoded = SONG;
                frame(k, at, k ? 8 : 2, out);
                const double place = place_of(&spots[k], at);
                for (unsigned c = 0; i > 70 && c < 2; c++) most = fmax(most, fabs(out[c] - heard_at(place, c)));
            }
            CHECK(most < 0.01, "%s %s: off by %g", k ? "the parts" : "the song", back ? "backwards" : "forwards", most);
        }
}

/* Before the song, behind it, no song at all: Engine's own answers. And its first and last frames are clean. */
static void test_ends(void) {
    float out[2], own[2];
    deck(12.25, 0);
    tone(0, 3000 / 44100.0);
    forget_all();
    for (double at = -200; at < 300; at += 0.9) {
        const uint32_t got = frame(0, at, 2, out), engine_got = stock_frame(at, &readers[0], 2, own);
        if (at < 0) CHECK(got == engine_got && !memcmp(out, own, sizeof out), "before the song");
        else if (at > 60) CHECK(fabs(out[0] - heard_at(at, 0)) < 1e-3, "the start of the song: %g, %g at %g", out[0], heard_at(at, 0), at);
    }
    for (double at = SONG - 400; at < SONG + 200; at += 0.9) {
        const uint32_t got = frame(0, at, 2, out), engine_got = stock_frame(at, &readers[0], 2, own);
        if (at < SONG - 40) CHECK(got && fabs(out[0] - heard_at(at, 0)) < 0.03, "the end of the song at %g: %g, %g", at, out[0], heard_at(at, 0));
        if (at > SONG) CHECK(got == engine_got && !memcmp(out, own, sizeof out), "behind the song");
    }
    PUT(&readers[0], SONG_FRAMES, int64_t, 0);
    CHECK(frame(0, 100.5, 2, out) == 0 && out[0] == 0.0f, "no song");
    PUT(&readers[0], SONG_FRAMES, int64_t, SONG);
    CHECK(frame(0, NAN, 2, out) == stock_frame(NAN, &readers[0], 2, own), "no place");
}

/* The unit has too much to do: the short filter, then Engine's curve, and all of it back with a load after the wait. No step is heard. */
static double master_at;
static unsigned master_spin; /* microseconds the block takes at least */
static int master_most = 1 << 30; /* frames of a block that are read; the rest is silence and costs nothing */
static uint32_t slow_master(void *host, void *context, int in_channels, const float *const *in, int out_channels, float *const *out, int frames) {
    (void)host; (void)context; (void)in_channels; (void)in; (void)out_channels;
    struct timespec a, b;
    clock_gettime(CLOCK_MONOTONIC, &a);
    for (int i = 0; i < frames; i++, master_at += 0.91875) {
        float f[2] = {0, 0};
        if (i < master_most) frame(0, master_at, 2, f);
        out[0][i] = f[0];
        out[1][i] = f[1];
    }
    do clock_gettime(CLOCK_MONOTONIC, &b); while ((b.tv_sec - a.tv_sec) * 1000000 + (b.tv_nsec - a.tv_nsec) / 1000 < (long)master_spin);
    return 2;
}
/* #506: how long it stays down. Everything in seconds of sound. */
enum { GUARD_BLOCK = 5102041 }; /* 225 frames at 44.1 kHz */
struct guard_day { struct song_guard g; unsigned loads, downs, ups; double at; };
static void guard_runs(struct guard_day *d, double seconds, unsigned percent, int used, double load_every) {
    double next = d->at + load_every;
    for (double end = d->at + seconds; d->at < end; d->at += GUARD_BLOCK * 1e-9) {
        if (load_every > 0 && d->at >= next) d->loads++, next += load_every;
        const unsigned was = d->g.step;
        /* the filter is what makes it too much: with Engine's curve the block has room again */
        const unsigned step = song_guard_block(&d->g, used, (uint64_t)GUARD_BLOCK / 100 * (was ? 60 : percent), GUARD_BLOCK, 0, d->loads);
        d->downs += step > was;
        d->ups += step < was;
    }
}
static void test_guard_waits(void) {
    struct guard_day d = {.loads = 0};
    /* what the log showed: too much to do, and a load every two seconds or so. Once down, and it stays there for half a minute. */
    guard_runs(&d, 24, 110, 1, 2.2);
    CHECK(d.downs == 1 && !d.ups && d.g.step == 1, "to and fro: %u times down, %u up", d.downs, d.ups);
    guard_runs(&d, 8, 110, 1, 2.2); /* 32 s: it tried again, was too much at once, and now it waits for two minutes */
    CHECK(d.downs == 2 && d.ups == 1 && d.g.step == 1, "after half a minute: %u down, %u up", d.downs, d.ups);
    guard_runs(&d, 110, 110, 1, 2.2);
    CHECK(d.downs == 2 && d.ups == 1, "within the two minutes: %u down, %u up", d.downs, d.ups);
    guard_runs(&d, 20, 110, 1, 2.2);
    CHECK(d.downs == 3 && d.ups == 2 && d.g.step == 1, "after them: %u down, %u up", d.downs, d.ups);
    guard_runs(&d, 3600, 110, 1, 2.2);
    CHECK(d.downs >= 8 && d.downs <= 9 && d.g.step == 1, "ten minutes each from then on: %u down in an hour", d.downs);
    /* a load during the wait is not lost, and without one nothing changes within the song */
    memset(&d, 0, sizeof d);
    guard_runs(&d, 1, 110, 1, 0);
    d.loads++;
    guard_runs(&d, 27, 40, 1, 0);
    CHECK(d.g.step == 1, "the load brought it back within the wait");
    guard_runs(&d, 4, 40, 1, 0);
    CHECK(d.g.step == 0, "the load was forgotten");
    guard_runs(&d, 1, 110, 1, 0);
    guard_runs(&d, 3000, 40, 1, 0);
    CHECK(d.g.step == 1 && d.downs == 2, "it came back within a song");
    /* well for two minutes: the next wait is a short one again */
    d.loads++;
    guard_runs(&d, 125, 40, 1, 0);
    CHECK(d.g.step == 0 && !d.g.tries, "well for two minutes, and %u tries are remembered", d.g.tries);
    guard_runs(&d, 1, 110, 1, 0);
    d.loads++;
    guard_runs(&d, 31, 40, 1, 0);
    CHECK(d.g.step == 0, "the wait was not a short one");
    /* nobody plays that way for ten seconds: from the beginning, without a load */
    guard_runs(&d, 1, 110, 1, 0);
    CHECK(d.g.step == 1, "down once more");
    guard_runs(&d, 9, 110, 0, 0);
    CHECK(d.g.step == 1, "nine seconds are a pause of the DJ");
    guard_runs(&d, 2, 110, 0, 0);
    CHECK(d.g.step == 0 && !d.g.tries, "ten seconds without such a deck: step %u, tries %u", d.g.step, d.g.tries);
}
static void test_guard(void) {
    enum { MS = 1000000, BLOCK = 4687500 }; /* 225 frames at 48 kHz */
    struct song_guard g = {0};
    unsigned step = 0;
    /* a quiet unit; a late block now and then; a late one every eighth: nothing. A unit that is busy without such a deck: nothing. */
    for (unsigned i = 0; i < 5000; i++) step |= song_guard_block(&g, 1, i % 50 ? MS : 40 * MS, BLOCK, 0, 0);
    for (unsigned i = 0; i < 5000; i++) step |= song_guard_block(&g, 1, i % 8 ? 3 * MS : 5 * MS, BLOCK, 0, 0);
    for (unsigned i = 0; i < 5000; i++) step |= song_guard_block(&g, 0, 5 * MS, BLOCK, i / 100, 0);
    CHECK(!step, "steps down without a reason: %u", step);
    for (unsigned i = 0; i < 5000; i++) step |= song_guard_block(&g, 1, BLOCK / 100 * 84, BLOCK, 49, 0);
    CHECK(!step, "a unit that needs four fifths of its time is well: %u", step);
    for (unsigned i = 0; i < 4; i++) step = song_guard_block(&g, 1, BLOCK / 100 * 86, BLOCK, 49, 0);
    CHECK(step == 1 && g.why == SONG_GUARD_TIME && g.percent > 80 && g.percent < 90, "it steps down before a block is late (#506): %u, %u %%", step, g.percent);
    g = (struct song_guard){0};
    /* later than they last, block after block: 1 with the fourth, 2 a third of a second later, and no further */
    unsigned first = 0, second = 0;
    for (unsigned i = 1; i <= 1000; i++) {
        step = song_guard_block(&g, 1, 5 * MS, BLOCK, 0, 0);
        if (step == 1 && !first) first = i;
        if (step == 2 && !second) second = i;
    }
    CHECK(first == 4 && second == 4 + SONG_GUARD_HOLD + 4 && step == 2 && g.why == SONG_GUARD_TIME && g.percent > 104 && g.percent < 108, "steps at %u and %u, now %u, %u %%", first, second, step, g.percent);
    for (unsigned i = 0; i < 100000; i++) step = song_guard_block(&g, 1, MS, BLOCK, 0, 0);
    CHECK(step == 2, "it comes back within the song");
    CHECK(song_guard_block(&g, 1, MS, BLOCK, 0, 1) == 0 && g.why == SONG_GUARD_NO_REASON, "the next load brings it back");
    CHECK(song_guard_block(&g, 1, MS, BLOCK, 50, 1) == 1 && g.why == SONG_GUARD_GAP, "a gap");
    CHECK(song_guard_block(&g, 1, MS, BLOCK, 51, 1) == 1, "the second gap comes too soon to say anything");
    for (unsigned i = 0; i < SONG_GUARD_HOLD; i++) song_guard_block(&g, 1, MS, BLOCK, 51, 1);
    CHECK(song_guard_block(&g, 1, MS, BLOCK, 52, 1) == 2, "another gap later");

    /* A deck with key lock has its turn in every fifth block. The unit is late all the time, or in those: it steps down as well. Late in the others only: that is
     * not the filter. And a gap is told in whatever block it comes. */
    for (unsigned all = 0; all < 3; all++) {
        g = (struct song_guard){0};
        for (unsigned i = first = second = 0; i <= 1000; i++) {
            step = song_guard_block(&g, i % 5 == 0, (all == 2 ? i % 5 != 0 : all || i % 5 == 0) ? 5 * MS : MS, BLOCK, 0, 0);
            if (step == 1 && !first) first = i;
            if (step == 2 && !second) second = i;
        }
        CHECK(all == 2 ? !step : first == 15 && second == 15 + 5 * (SONG_GUARD_HOLD + 4) && step == 2, "key lock, case %u: steps at %u and %u, now %u", all, first, second, step);
    }
    g = (struct song_guard){0};
    for (unsigned i = 0; i < 10; i++) step = song_guard_block(&g, i % 5 == 0, MS, BLOCK, i >= 7, 0);
    CHECK(!step && song_guard_block(&g, 1, MS, BLOCK, 1, 0) == 1 && g.why == SONG_GUARD_GAP, "a gap between two turns of a deck with key lock");
    g = (struct song_guard){0};
    song_guard_block(&g, 1, MS, BLOCK, 0, 0);
    for (unsigned i = 0; i < 100; i++) song_guard_block(&g, 0, 5 * MS, BLOCK, i > 50, 0);
    CHECK(!song_guard_block(&g, 1, MS, BLOCK, 1, 0), "a gap long after the last deck that was read this way");

    test_guard_waits();

    /* The same in the hook, and what is heard. */
    static float side[2][225];
    float *out[2] = {side[0], side[1]};
    deck(0, 0);
    tone(0, 9000 / 44100.0);
    forget_all();
    memset(&song_guard, 0, sizeof song_guard);
    song_step = 0;
    dsp_originals[DSP_MASTER] = (void *)slow_master;
    master_rate = 48000;
    master_at = 20000.3;
    double most = 0;
    for (unsigned i = 0; i < 160; i++) {
        const double from = master_at;
        master_spin = i < 20 ? 0 : 4900;
        if (i < 20) song_guard.heat = 0; /* the host may be busy itself */
        hook_master_output(NULL, NULL, 0, NULL, 2, out, 225);
        if (i == 19) CHECK(!song_step, "a quiet block steps down");
        for (unsigned n = 0; n < 225; n++) {
            const double at = from + n * 0.91875, clean = heard_at(at, 0), heard = side[0][n];
            float own[2];
            stock_frame(at, &readers[0], 2, own);
            if (i && !song_step) most = fmax(most, fabs(heard - clean));
            if (song_step == 1) most = fmax(most, fabs(heard - clean));
            if (song_step == 2) { /* on its way from one curve to the other, or there: never outside of the two */
                const double lo = fmin(clean, own[0]) - 1e-3, hi = fmax(clean, own[0]) + 1e-3;
                CHECK(heard >= lo && heard <= hi, "block %u frame %u: %g is not between %g and %g", i, n, heard, lo, hi);
            }
        }
    }
    CHECK(most < 1e-3, "the short filter is heard: %g", most);
    CHECK(song_step == 2 && singles, "the hook stepped to %u", song_step);
    song_sound_poll();
    ((void *(*)(void *, void *))vtable[11])(&readers[0], NULL);
    master_spin = 0;
    hook_master_output(NULL, NULL, 0, NULL, 2, out, 225);
    CHECK(song_step == 2 && song_guard.wait > 20000000000u, "the next load brought it back at once: step %u, %.1f s to go", song_step, (double)song_guard.wait * 1e-9);
    song_guard.wait = 0;
    hook_master_output(NULL, NULL, 0, NULL, 2, out, 225);
    CHECK(song_step == 0, "the next load, when the wait is over");
    song_sound_poll();
    alsa_xrun_count++;
    hook_master_output(NULL, NULL, 0, NULL, 2, out, 225);
    CHECK(song_step == 1, "the sound card had a gap");
    song_sound_poll();
    forget_all();
    hook_master_output(NULL, NULL, 0, NULL, 2, out, 225);
    song_sound_poll();

    /* #506: a PRIME 4, whose sound card's rate the hook did not know: it said 96 kHz, and the unit runs at 44.1. Four tenths of a block's time are well;
     * at 96 kHz they would be nine. Long blocks, a tenth of a second each, of which only the beginning is read: what else this computer has to do, and the
     * address checker, with which the filter for a whole one took 86 ms, do not make it late. */
    enum { LONG = 4410 };
    static float longer[2][LONG];
    float *to[2] = {longer[0], longer[1]};
    forget_all();
    memset(&song_guard, 0, sizeof song_guard);
    song_guard.gaps = alsa_xrun_count;
    song_guard.loads = song_loads;
    song_step = 0;
    master_rate = 96000;
    master_spin = 42000;
    master_most = 225;
    master_at = 20000.3;
    for (unsigned i = 0; i < 8; i++) {
        bt_render = 44100; /* as it is measured on a unit; here the blocks come one after the other */
        bt_m_ns = bt_last_ns = 0;
        bt_unknown = 0;
        hook_master_output(NULL, NULL, 0, NULL, 2, to, LONG);
    }
    CHECK(!song_step && song_guard.near, "a block with time to spare was late, %u %%", song_guard.percent);
    bt_render = 0;
    bt_m_ns = bt_last_ns = 0;
    master_rate = 48000;
    master_spin = 0;
    master_most = 1 << 30;
}

/* ---- the real programs ---- */
#if !defined(__aarch64__)
/* Why the hook reads single frames: Engine's own two functions on a song of two pieces, the second of which is not loaded. A block that begins in the
 * first one is answered with yes, and its end is silence; the single frame says no. The hook must not take that silence for the song. */
static void load_ahead(void *self, int n) { (void)self, (void)n; } /* QSemaphore::release */
__attribute__((pcs("aapcs"))) static double to_double(int64_t v) { return (double)v; }
static void *of_another_library(void *from, const char *name) {
    return !strcmp(name, "_ZN10QSemaphore7releaseEi") ? (void *)load_ahead : !strcmp(name, "__aeabi_l2d") ? (void *)to_double : (dlsym)(from, name);
}
#define dlsym(from, name) of_another_library(from, name)
#include "test_engine_image.h"
#undef dlsym
struct piece { _Alignas(8) char engine[64]; };
static struct piece pieces[2];
static float piece_data[2][8192];
static void piece_of(void **give, void *provider, int at) {
    (void)provider;
    *give = &pieces[at >= 4096];
    PUT(*give, 24, int, 1000);
}
static void test_missing_piece(const char *file) {
    const struct engine_build *b;
    const uintptr_t base = load_engine(file, &b);
    static const uintptr_t give[3] = {0, 0, (uintptr_t)piece_of};
    static _Alignas(8) char provider[64], source[256], reader[64];
    static float frames[4][SR_CHANNELS];
    static struct { float *from, *to, *room; } four[4];
    PUT(provider, 0, const void *, give);
    PUT(provider, 16, int64_t, 8000);
    for (int k = 0; k < 2; k++) {
        for (int i = 0; i < 8192; i++) piece_data[k][i] = 0.25f;
        PUT(&pieces[k], 4, const void *, piece_data[k]);
        PUT(&pieces[k], 12, int, 4096);
        PUT(&pieces[k], 20, int, k * 4096);
        PUT(&pieces[k], 28, int, k ? 0 : 4096); /* how much of it is filled, */
        PUT(&pieces[k], 32, char, !k); /* and whether it is */
    }
    for (int i = 0; i < 4; i++) four[i].from = frames[i], four[i].to = four[i].room = frames[i] + SR_CHANNELS;
    PUT(source, 120, char, 2);
    PUT(source, 124, const void *, four);
    PUT(source, SOURCE_PROVIDER, const void *, provider);
    deck(0, 0);
    PUT(reader, 0, uintptr_t, base + b->sfx_reader_vtable);
    PUT(reader, SONG_SPOT, const void *, &spots[0]);
    PUT(reader, SONG_SOURCE, const void *, source);
    PUT(reader, SONG_FRAMES, int64_t, 8000);
    const ls_stem_read_fn block = (ls_stem_read_fn)(base + b->sfx_reader_fn);
    const song_frame_fn one = (song_frame_fn)(base + b->song_frame_fn);
    float l[384], r[384], *const to[2] = {l, r}, out[SR_CHANNELS];
    CHECK(block(reader, to, 2, 3000, 384) == 1 && l[383] == 0.25f, "%s: a block that is there", b->name);
    CHECK(block(reader, to, 2, 4000, 384) == 1 && l[95] == 0.25f && l[96] == 0.0f && r[383] == 0.0f, "%s: a block whose end is not loaded: not as it was read", b->name);
    CHECK(!one(4383, reader, 2, out) && one(4000, reader, 2, out), "%s: a frame that is not loaded", b->name);
    const song_frame_fn frame_was = song_frame_original, ask_was = song_ask;
    song_ask = song_frame_original = one;
    struct song_from from = {reader, 4000};
    CHECK(song_fetch(&from, 3700, 384, 2, to) == 1 && l[383] == 0.25f, "%s: the hook takes what is there", b->name);
    CHECK(!song_fetch(&from, 4000, 384, 2, to), "%s: the hook keeps silence for the song", b->name);
    PUT(&pieces[1], 28, int, 4096);
    PUT(&pieces[1], 32, char, 1);
    CHECK(song_fetch(&from, 4000, 384, 2, to) == 1 && l[383] == 0.25f, "%s: and takes it when it is there", b->name);
    /* The song ends earlier than its file says: the last piece has 1000 frames, and the length says 3904. Engine's block runs wild there. */
    PUT(&pieces[1], 28, int, 1000);
    fflush(stdout);
    for (int hook = 0; hook < 2; hook++) {
        int how = 0;
        const pid_t child = fork();
        if (!child) {
            alarm(3);
            if (hook) {
                struct song_from late = {reader, 6000};
                _exit(song_fetch(&late, 6000, 384, 2, to) ? 1 : 0);
            }
            block(reader, to, 2, 6000, 384);
            _exit(0);
        }
        assert(waitpid(child, &how, 0) == child);
        if (hook) CHECK(WIFEXITED(how) && !WEXITSTATUS(how), "%s: the hook, behind the end of a song that is shorter than it says: %s %d", b->name, WIFSIGNALED(how) ? "signal" : "exit", WIFSIGNALED(how) ? WTERMSIG(how) : WEXITSTATUS(how));
        else printf("%s: Engine's block there: %s %d\n", b->name, WIFSIGNALED(how) ? "signal" : "exit", WIFSIGNALED(how) ? WTERMSIG(how) : WEXITSTATUS(how));
    }
    /* A piece in the middle has less in it than it should (a damaged file), and the next one is whole: both ends of a block are there. */
    PUT(&pieces[0], 28, int, 4000);
    PUT(&pieces[1], 28, int, 4096);
    struct song_from middle = {reader, 3900};
    CHECK(!song_fetch(&middle, 3900, 384, 2, to) && !song_fetch(&middle, 4010, 384, 2, to) && song_fetch(&middle, 3600, 384, 2, to) == 1, "%s: a short piece in the middle", b->name);
    PUT(&pieces[0], 28, int, 4096);
    /* What Engine takes for one frame of the song, and for one of its curve. */
    double ns[2] = {1e9, 1e9};
    for (int run = 0; run < 20; run++)
        for (int k = 0; k < 2; k++) {
            struct timespec t0, t1;
            clock_gettime(CLOCK_MONOTONIC, &t0);
            for (int i = 0; i < 5000; i++) one(1000 + i % 2000 + 0.5 * k, reader, 2, out);
            clock_gettime(CLOCK_MONOTONIC, &t1);
            ns[k] = fmin(ns[k], ((double)(t1.tv_sec - t0.tv_sec) * 1e9 + (double)(t1.tv_nsec - t0.tv_nsec)) / 5000);
        }
    printf("%s: one frame of the song %.0f ns, one of Engine's curve %.0f ns\n", b->name, ns[0], ns[1]);
    CHECK(ns[0] < ns[1], "%s: a frame costs as much as the curve", b->name);
    song_frame_original = frame_was;
    song_ask = ask_was;
    printf("a piece that is not loaded, %s: done\n", b->name);
}
#endif
static void words(const char *what, const char *name, const uint32_t *code, const uint32_t (*want)[2], unsigned n) {
    for (unsigned i = 0; i < n; i++) CHECK(code[want[i][0] / 4] == want[i][1], "%s, %s: +0x%x is %08x, not %08x", name, what, want[i][0], code[want[i][0] / 4], want[i][1]);
}
static void test_program(const char *file) {
#if defined(__aarch64__)
    typedef Elf64_Ehdr header; typedef Elf64_Phdr part;
    static const uint32_t one[][2] = {{0x18, 0xf9401800}, {0x2c, 0xf9400663}, {0x30, 0xa9418462}, {0x44, 0xf9401273}, {0x48, 0xfd407261}}; /* length +48; spot +8; its function +24, +32; source +32; start +224 */
    static const uint32_t block[][2] = {{0xa8, 0xf94006a1}, {0xb0, 0xf94012a0}, {0xb4, 0xb9402821}, {0xc0, 0xfd407000}, {0x160, 0xf9407807}}; /* the last: provider +240 */
#else
    typedef Elf32_Ehdr header; typedef Elf32_Phdr part;
    static const uint32_t one[][2] = {{0x04, 0xe5903020}, {0x38, 0xe5953004}, {0x3c, 0xe5932010}, {0x40, 0xe593100c}, {0x58, 0xe5955010}, {0x5c, 0xedd50b22}};
    static const uint32_t block[][2] = {{0xb8, 0xe5960010}, {0xbc, 0xe5963004}, {0xc8, 0xe5933014}, {0xec, 0xedd00b22}, {0x1a8, 0xe5903094}}; /* the last: provider +148 */
#endif
    int fd = open(file, O_RDONLY);
    struct stat st;
    assert(fd >= 0 && !fstat(fd, &st));
    const char *img = mmap(NULL, (size_t)st.st_size, PROT_READ, MAP_PRIVATE, fd, 0);
    assert(img != MAP_FAILED);
    close(fd);
    const header *h = (const header *)img;
    const part *ph = (const part *)(img + h->e_phoff);
    size_t room = 0;
    for (int i = 0; i < h->e_phnum; i++) if (ph[i].p_type == PT_LOAD && ph[i].p_vaddr + ph[i].p_memsz > room) room = ph[i].p_vaddr + ph[i].p_memsz;
    char *m = mmap(NULL, room, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(m != MAP_FAILED);
    for (int i = 0; i < h->e_phnum; i++) if (ph[i].p_type == PT_LOAD) memcpy(m + ph[i].p_vaddr, img + ph[i].p_offset, ph[i].p_filesz);
    unsigned found = 0;
    for (unsigned i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++) {
        const struct engine_build *b = &engine_builds[i];
        if (!b->song_frame_fn || !b->sfx_reader_vtable || b->sfx_reader_vtable + 16 * sizeof(uintptr_t) > room || b->song_frame_fn + 0x100 > room) continue;
        uintptr_t *slots = (uintptr_t *)(m + b->sfx_reader_vtable);
        const uintptr_t zero = slots[4] == b->song_frame_fn ? 0 : (uintptr_t)-1; /* the addends are in place in these programs */
        if (zero || slots[11] != b->sfx_attach_fn) continue;
        found++;
        words("one frame", b->name, (const uint32_t *)(m + b->song_frame_fn), one, sizeof one / sizeof *one);
        words("a block", b->name, (const uint32_t *)(m + slots[2]), block, sizeof block / sizeof *block);
        for (unsigned k = 0; k < 16; k++) slots[k] += (uintptr_t)m;
        const struct engine_build *was = build;
        build = b;
        song_frame_original = NULL;
        install_song_sound((uintptr_t)m, 4096);
        CHECK(!song_frame_original, "%s: installed without the guard", b->name);
        dsp_originals[DSP_MASTER] = (void *)slow_master;
        for (unsigned bad = 0; bad < 3; bad++) { /* another function in one of the two places: hands off */
            static const unsigned at[3] = {4, 11, 0};
            song_frame_original = NULL;
            if (bad < 2) slots[at[bad]] ^= 0x1000;
            install_song_sound((uintptr_t)m, 4096);
            CHECK(bad < 2 ? !song_frame_original : song_frame_original == (song_frame_fn)(m + b->song_frame_fn), "%s: installed %d", b->name, bad);
            if (bad < 2) slots[at[bad]] ^= 0x1000;
        }
        build = was;
        dsp_originals[DSP_MASTER] = NULL;
        printf("site of %s: PASS\n", b->name);
    }
    CHECK(found == 1, "%s: %u builds match", file, found);
}

int main(int argc, char **argv) {
    setvbuf(stdout, NULL, _IOLBF, 0);
    vtable[2] = (uintptr_t)stock_read;
    vtable[4] = (uintptr_t)stock_frame;
    vtable[11] = (uintptr_t)stock_attach;
    song_sound_settings(1); /* not this Engine: nothing happens */
    CHECK(!taken && !song_on && vtable[4] == (uintptr_t)stock_frame, "an Engine that is not known");
    static struct engine_build known;
    build = &known;
    song_slots = vtable;
    song_page = 4096;
    song_frame_original = stock_frame;
    song_ask = stock_ask;
    test_switching();
    test_places();
    test_parts();
    test_loads();
    test_late_piece();
    test_ends();
    test_guard();
    dsp_originals[DSP_MASTER] = NULL;
    for (int i = 1; i < argc; i++) test_program(argv[i]);
#if !defined(__aarch64__)
    for (int i = 1; i < argc; i++) test_missing_piece(argv[i]);
#endif
    printf("song sound in the hook: %u checks, %u failed\n", checks, fails);
    return fails != 0;
}
