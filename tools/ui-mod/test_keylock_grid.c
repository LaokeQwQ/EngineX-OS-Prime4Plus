/* One grid for all decks with Key Lock (keylock_grid.h, hook_keylock_begin), on Engine's own reader and time stretcher out of each official program 5.4.0:
 * two decks play the same song at the same place, begun at different moments, as SYNC has them.
 *   - the official way they are strangers to each other, and a deck stands wherever its last start or bend left it, a sample and more off;
 *   - with the hook they make the same sound, at the same moment, and it stays where the song is, whatever the tempo did;
 *   - while the tempo moves a high tone trembles no more than it does without all this;
 *   - the first sound after a start is the song itself, without a click, and a song played from its very first sample does not tick;
 *   - a deck at 0 that is a hair too fast stays in its key, as with the official sound;
 *   - it is in tune at every tempo, to a five-hundredth of a cent, also with a shifted key and on a player; the official way is up to 3.4 cents flat (keylock_turns.h, #464);
 *   - `stock` is the official sound to the last bit. */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>
#include "test_engine_image.h"
#define SET(self, off, type) (*(type *)((char *)(self) + (off)))

double (*volatile engine_needs_fmod)(double, double) = fmod; /* keeps libm in this program: Engine's code calls it */
float (*volatile engine_needs_floorf)(float) = floorf;

enum { FRAMES = 48000 * 24, SOUND = 48000 * 20 };
static float song[2][FRAMES + 8], first[SOUND], second[SOUND];
static double song_rate = 44100;

/* The song as Engine's reader asks for it: a block, one frame at a place between two, its sample rate, its channels. */
static void block_of(void *self, float *const *to, uint32_t channels, int64_t at, uint32_t n) {
    (void)self;
    for (uint32_t c = 0; c < channels; c++)
        for (uint32_t i = 0; i < n; i++) to[c][i] = at + i >= 0 && at + i < FRAMES ? song[c][at + i] : 0;
}
static uint32_t frame_of(double at, void *self, uint32_t channels, float *out) {
    (void)self;
    for (uint32_t c = 0; c < channels; c++) out[c] = 0;
    if (!(at >= 1 && at < FRAMES - 3)) return 0;
    for (uint32_t c = 0; c < channels; c++) out[c] = sc_curve_four(song[c] + (int64_t)at, (float)(at - (double)(int64_t)at));
    return 1;
}
static double rate_of(void *self) { (void)self; return song_rate; }
static uint32_t channels_of(void *self) { (void)self; return 2; }
static uintptr_t source_slots[12];

/* What stands between when the song has another sample rate than the unit. With libswresample here: that one, begun anew as Engine's air::FFmpegResampler
 * does it (what is in it is thrown away, silence, its own delay). Without: a curve that begins at a whole frame of the song. */
enum { PIECE = 32 };
struct between {
    union {
        struct { uintptr_t *slots; struct between *self; };
        char is[320]; /* as Engine's object lies */
    };
    double place, way;
    void *swr, *outs[2], *silent[2];
    float out[2][PIECE + 512], silence[2][PIECE + 512], in[2][1024], drop[2][4096]; /* Engine's hold PIECE samples; behind them something else lies */
};
static void *(*swr_new)(void);
static int (*swr_go)(void *), (*opt_int)(void *, const char *, int64_t, int), (*opt_text)(void *, const char *, const char *, int), (*opt_format)(void *, const char *, int, int);
static int (*swr_in_out)(void *, void *, int, const void *, int);
static int64_t (*swr_delay)(void *, int64_t);
static void (*swr_end)(void **);
static void swr_find(void) {
    void *u = NULL, *l = NULL;
    static const char *const names[][2] = {{"libavutil.so.56", "libswresample.so.3"}, {"libavutil.so.59", "libswresample.so.5"}, {"libavutil.so.57", "libswresample.so.4"}};
    for (int i = 0; i < 3 && !l; i++) u = dlopen(names[i][0], RTLD_NOW | RTLD_GLOBAL), l = u ? dlopen(names[i][1], RTLD_NOW | RTLD_GLOBAL) : NULL;
    if (!l) return;
    swr_new = (void *(*)(void))dlsym(l, "swr_alloc");
    swr_go = (int (*)(void *))dlsym(l, "swr_init");
    swr_in_out = (int (*)(void *, void *, int, const void *, int))dlsym(l, "swr_convert");
    swr_delay = (int64_t (*)(void *, int64_t))dlsym(l, "swr_get_delay");
    swr_end = (void (*)(void **))dlsym(l, "swr_free");
    opt_int = (int (*)(void *, const char *, int64_t, int))dlsym(u, "av_opt_set_int");
    opt_text = (int (*)(void *, const char *, const char *, int))dlsym(u, "av_opt_set");
    opt_format = (int (*)(void *, const char *, int, int))dlsym(u, "av_opt_set_sample_fmt");
}
/* Memory that is asked for in a start: from the end of Engine's own clearing to the first frame of the song. */
static int starts, took;
#if !defined(__SANITIZE_ADDRESS__)
extern void *__libc_memalign(size_t, size_t);
int posix_memalign(void **to, size_t align, size_t size) {
    took += starts;
    *to = __libc_memalign(align, size);
    return *to ? 0 : ENOMEM;
}
#endif
static float way_of(struct between *r) { return (float)r->way; }
static void begin_of(struct between *r) {
    starts = 0;
    r->place = -1;
    if (!r->swr) return;
    for (int c = 0; c < 2; c++) for (int i = PIECE; i < PIECE + 512; i++) assert(r->out[c][i] == 7 && r->silence[c][i] == 7);
    while (swr_in_out(r->swr, r->outs, PIECE, NULL, 0) > 0);
    for (int late = (int)swr_delay(r->swr, (int64_t)song_rate); late > 0; late -= PIECE) swr_in_out(r->swr, r->outs, PIECE, r->silent, late < PIECE ? late : PIECE);
    while (swr_in_out(r->swr, r->outs, PIECE, NULL, 0) > 0);
    *(int *)(r->is + SWR_LATE) = (int)swr_delay(r->swr, (int64_t)song_rate);
    starts = 1;
}
static uintptr_t between_slots[12] = {[10] = (uintptr_t)way_of, [11] = (uintptr_t)begin_of};
static void between_make(struct between *r, double rate) {
    if (!r->swr && swr_new) {
        r->swr = swr_new();
        for (int i = 0; i < 2; i++) {
            const char *const side = i ? "out" : "in";
            char name[32];
            snprintf(name, sizeof name, "%s_chlayout", side);
            if (opt_text(r->swr, name, "stereo", 0) < 0) snprintf(name, sizeof name, "%s_channel_layout", side), opt_int(r->swr, name, 3, 0);
            snprintf(name, sizeof name, "%s_sample_rate", side);
            opt_int(r->swr, name, i ? (int64_t)rate : (int64_t)song_rate, 0);
            snprintf(name, sizeof name, "%s_sample_fmt", side);
            opt_format(r->swr, name, 8, 0);
        }
        assert(swr_go(r->swr) >= 0);
        for (int c = 0; c < 2; c++) {
            r->outs[c] = r->out[c], r->silent[c] = r->silence[c];
            for (int i = PIECE; i < PIECE + 512; i++) r->out[c][i] = r->silence[c][i] = 7;
        }
        *(void **)(r->is + SWR_CONTEXT) = r->swr;
    }
    r->slots = between_slots;
    r->self = r;
    r->place = -1;
    r->way = song_rate / rate;
}
static void between_of(struct between *r, float *const *to, int n);

/* Engine's reader, made of zeros and set up by its own functions. */
#if defined(__aarch64__)
enum { CHANNELS = 40, IN = 64, PITCH = 140, BETWEEN = 152, MODE = 268, POSITION = 280, FETCH = 8, SOUND_CHANNELS = 8, SOUND_ROOMS = 200, SOUND_OF = 240, WORDS = 48 };
#else
enum { CHANNELS = 24, IN = 48, PITCH = 116, BETWEEN = 124, MODE = 212, POSITION = 224, FETCH = 4, SOUND_CHANNELS = 4, SOUND_ROOMS = 100, SOUND_OF = 132, WORDS = 64 };
#endif
struct deck {
    _Alignas(16) char reader[512], sound[3][256], source[64];
    float *rooms[3][8], *between[8];
    float pairs[2][8];
    struct between between_rates;
    double at;   /* the place in the song, in frames of the unit's rate */
    double speed;
};
static uintptr_t fetch_between; /* the reader's own function for that case */
static uintptr_t slot(const void *o, unsigned n) { return (*(uintptr_t *const *)o)[n]; }

static struct deck *alive[16];
/* A deck's stretcher and buffers, ten megabytes and more. */
static void give_back(struct deck *d) {
    if (d->speed == 0) return;
    d->speed = 0;
    void *stretcher = SET(d->reader, READER_STRETCHER, void *);
    ((void (*)(void *))slot(stretcher, KEYLOCK_GONE))(stretcher);
    void (*const operator_delete)(void *) = (void (*)(void *))dlsym(RTLD_DEFAULT, "_ZdlPv");
    for (int i = 0; i < 3; i++) for (int c = 0; c < 2; c++) operator_delete(SET(d->sound[i], SOUND_CHANNELS + 3 * c * (int)sizeof(void *), void *));
    if (d->between_rates.swr) swr_end(&d->between_rates.swr);
}
static uintptr_t vtable;
static void make(struct deck *d, double rate, float key) {
    give_back(d);
    unsigned i = 0;
    while (alive[i] && alive[i] != d) i++;
    alive[i] = d;
    memset(d, 0, sizeof *d);
    SET(d->reader, 0, uintptr_t) = vtable;
    SET(d->source, 0, uintptr_t *) = source_slots;
    SET(d->reader, READER_SOURCE, void *) = d->source;
    SET(d->reader, CHANNELS, int) = 2;
    SET(d->reader, MODE, int) = 1; /* Efficient */
    SET(d->reader, READER_BEFORE, int) = 64;
    SET(d->reader, PITCH, float) = key;
    SET(d->reader, READER_STRETCH, double) = SET(d->reader, READER_STRETCH + 8, double) = SET(d->reader, READER_STRETCH + 16, double) = 1;
    for (int i = 0; i < 3; i++) {
        SET(d->reader, IN + i * (int)sizeof(void *), void *) = d->sound[i];
        SET(d->sound[i], SOUND_ROOMS, float **) = d->rooms[i];
        SET(d->sound[i], SOUND_OF, int) = 2;
    }
    d->between[0] = d->pairs[0];
    d->between[3] = d->pairs[1];
    SET(d->reader, BETWEEN, float **) = d->between;
    const double is = song_rate;
    song_rate = rate;
    ((void (*)(double, void *))slot(d->reader, 7))(rate, d->reader);
    song_rate = is;
    if (is == rate) return;
    between_make(&d->between_rates, rate);
    SET(d->reader, READER_RESAMPLER, void *) = &d->between_rates;
    SET(d->reader, FETCH, uintptr_t) = fetch_between;
}
/* The next n frames of the unit's rate. The preroll is what the reader wants to have thrown away. */
static void between_of(struct between *r, float *const *to, int n) {
    struct deck *d = (struct deck *)((char *)r - offsetof(struct deck, between_rates));
    starts = 0;
    if (r->swr) {
        int64_t *at = &SET(d->reader, POSITION, int64_t);
        for (int done = 0; done < n;) {
            const int late = *(int *)(r->is + SWR_LATE), m = late > 0 ? late : 512;
            const void *in[2] = {r->in[0], r->in[1]};
            block_of(NULL, (float *const[2]){r->in[0], r->in[1]}, 2, *at, (uint32_t)m);
            *at += m;
            void *out[2] = {late > 0 ? r->drop[0] : to[0] + done, late > 0 ? r->drop[1] : to[1] + done};
            const int got = swr_in_out(r->swr, out, late > 0 ? 4096 : n - done, in, m);
            assert(got >= 0);
            if (late > 0) *(int *)(r->is + SWR_LATE) = 0;
            else done += got;
        }
        return;
    }
    if (r->place < 0) r->place = (double)SET(d->reader, POSITION, int64_t);
    for (int i = 0; i < n; i++, r->place += r->way) {
        float out[2];
        frame_of(r->place, NULL, 2, out);
        to[0][i] = out[0];
        to[1][i] = out[1];
    }
}
static void begin(struct deck *d, double at) {
    d->at = at;
    ((void (*)(double, void *))slot(d->reader, 2))(at, d->reader);
}
static void tempo(struct deck *d, double percent) {
    d->speed = 1 + percent / 100;
    ((void (*)(double, void *))slot(d->reader, 3))(d->speed, d->reader);
}
static float next(struct deck *d) {
    float out[8];
    ((void (*)(double, void *, uint32_t, float *))slot(d->reader, 5))(d->at, d->reader, 2, out);
    d->at += d->speed;
    return out[0];
}

/* What two sounds have not in common, in dB under what they are, by the differences of neighbours: so the treble counts most. */
static double strange(const float *a, const float *b, int from, int to) {
    double apart = 0, all = 1e-12;
    for (int i = from + 1; i < to; i++) {
        const double x = a[i] - a[i - 1], y = b[i] - b[i - 1];
        apart += (x - y) * (x - y);
        all += x * x + y * y;
    }
    return 10 * log10(apart / all + 1e-12);
}

struct plan { double rate, song, tempo, to; double begin; int later; double off; float key; int fresh; };

/* The first deck plays from `begin` on, the second one joins it `later` samples after, `off` frames beside it. Half way both go to another tempo. */
static void pair(const struct plan *p, float *a, float *b) {
    static struct deck one, two;
    sfx_ticks += 1000; /* the stretchers of the pair before are old */
    song_rate = p->song;
    make(&one, p->rate, p->key);
    make(&two, p->rate, p->key);
    tempo(&one, p->tempo);
    tempo(&two, p->tempo);
    if (!p->fresh) { /* both play already when they jump there; else the first one has just been loaded */
        begin(&one, p->begin + 90001.3);
        for (int i = 0; i < 9001; i++) next(&one);
    }
    begin(&two, p->begin + 50001.7);
    for (int i = 0; i < 1234; i++) next(&two);
    begin(&one, p->begin);
    for (int i = 0; i < SOUND; i++) {
        if (i == SOUND / 2) tempo(&one, p->to);
        if (i == SOUND / 2 + 300) tempo(&two, p->to), two.at = one.at + p->off; /* the one that follows does so a block later */
        if (i == p->later) begin(&two, one.at + p->off);
        a[i] = next(&one);
        b[i] = i < p->later ? 0 : next(&two);
    }
}
static uint64_t sum_of(const float *a) {
    uint64_t h = 1469598103934665603ull;
    for (int i = 0; i < SOUND; i++) {
        uint32_t v;
        memcpy(&v, a + i, 4);
        h = (h ^ v) * 1099511628211ull;
    }
    return h;
}

/* A drum and a hat, each time a new noise, over a low tone. */
static void song_of_noise(void) {
    unsigned seed = 1;
    double low = 0;
    for (int i = 0; i < FRAMES; i++) {
        seed = seed * 1103515245u + 12345u;
        const double noise = (double)(seed >> 16 & 0x7fff) / 16384 - 1, beat = exp(-(i % 10337) / 1500.0) + 0.4 * exp(-(i % 5168) / 400.0);
        low += 0.3 * (noise - low);
        song[0][i] = song[1][i] = (float)(beat * (0.3 * low + 0.1 * noise) + 0.02 * low + 0.1 * sin(i * 0.01));
    }
}

/* Clicks: how many samples from its place a deck lets them be heard, on the average of the first and of the second half; and the furthest of all. named: the
 * tempo is named before every sample, as Engine does it, and comes there in three steps as SYNC does it, the last one too small for Engine's reader.
 * turns: the lengths take turns, so a click is ahead or behind by what the turns owe just there, the same for every deck; the furthest is reckoned from that place. */
static double turns_off(const struct plan *p, double speed, double frame) {
    const double block = p->rate < 64000 ? 512 : 1024, x = block / speed, off = -sc_turns_wander((frame * p->rate / p->song + 3 * block + 1) / block, x);
    if (sc_turns_near(1 / speed, 1)) return 0;
    assert(fabs(off) < 2.51);
    return off;
}
static double place_of_clicks(const struct plan *p, double slower, int named, int turns, double off[2]) {
    enum { GAP = 11025 };
    static struct deck d;
    unsigned seed = 7;
    for (int i = 0; i < FRAMES; i++) {
        seed = seed * 1103515245u + 12345u;
        const double from = (i + 200) % GAP - 200;
        song[0][i] = song[1][i] = (float)((from < 200 ? 0.5 * exp(-0.35 * from * from) : 0) + 1e-5 * ((double)(seed >> 16 & 0x7fff) / 16384 - 1));
    }
    sfx_ticks += 1000;
    song_rate = p->song;
    make(&d, p->rate, 1);
    tempo(&d, p->tempo);
    begin(&d, p->begin);
    if (!named) d.speed *= 1 - slower;
    static double places[SOUND];
    for (int i = 0; i < SOUND; i++) {
        if (i == SOUND / 2) tempo(&d, p->to), d.speed *= named ? 1 : 1 - slower;
        const int since = i % (SOUND / 2);
        if (named) ((void (*)(double, void *))slot(d.reader, 3))(d.speed * (1 + (since < 12000 ? 3 * slower : since < 24000 ? slower : 0)), d.reader);
        places[i] = d.at * p->song / p->rate;
        first[i] = next(&d);
    }
    int n[2] = {0, 0};
    double far = 0;
    off[0] = off[1] = 0;
    for (int j = 1, i = 0; i < SOUND; j++) {
        while (i < SOUND && places[i] < (double)j * GAP) i++;
        const int half = i > SOUND / 2;
        if (i < SOUND * (half ? 11 : 1) / 20 || i > SOUND - 2000 || (!half && i > SOUND / 2 - 2000)) continue;
        const double exact = i - (places[i] - (double)j * GAP) / (places[i] - places[i - 1]);
        double all = 0, at = 0;
        for (int k = i - 60; k < i + 60; k++) all += first[k] * first[k], at += first[k] * first[k] * (k - exact);
        const double owes = turns ? turns_off(p, 1 + (half ? p->to : p->tempo) / 100, (double)j * GAP) : 0;
        off[half] += at / all - owes;
        n[half]++;
        if (i % (SOUND / 2) > 24000 + 60000) far = fmax(far, fabs(at / all - owes)); /* a second and a quarter after the step */
    }
    assert(n[0] > 5 && n[1] > 5);
    off[0] /= n[0];
    off[1] /= n[1];
    return far;
}

/* A tempo that goes to and fro between two values too near to each other for Engine's reader, another one in every block: it moves, so it is left alone, however long
 * that lasts. When it stands the reader has it a tenth of a second later. */
static void to_and_fro(void) {
    static struct deck d;
    sfx_ticks += 1000;
    song_rate = 44100;
    make(&d, 44100, 1);
    tempo(&d, 1.5);
    begin(&d, 5000);
    const double one = d.speed, other = one * 1.000009;
    for (int i = 0; i < 100000; i++) {
        d.speed = i < 90000 && i / 225 % 2 == 0 ? one : other;
        ((void (*)(double, void *))slot(d.reader, 3))(d.speed, d.reader);
        next(&d);
        if (i == 89999 && SONG_FIELD(d.reader, READER_STRETCH, double) != 1 / one) {
            fprintf(stderr, "FAIL the reader was given another stretch while the tempo moved\n");
            exit(1);
        }
    }
    assert(fabs(SONG_FIELD(d.reader, READER_STRETCH, double) * other - 1) < 1e-12);
}

/* A low tone for ten seconds, its tempo named before every sample: how often one is left out or played twice, which is a corner in the tone. */
static int ticks(double begin_at, double percent, double rate) {
    static struct deck d;
    const double w = 2 * M_PI * 300 / 44100, own = 0.3 * w * w * (44100 / rate) * (44100 / rate);
    for (int i = 0; i < FRAMES; i++) song[0][i] = song[1][i] = (float)(0.3 * sin(i * w));
    sfx_ticks += 1000;
    song_rate = 44100;
    make(&d, rate, 1);
    tempo(&d, percent);
    begin(&d, begin_at);
    int n = 0, last = 0;
    float before[2] = {0, 0};
    for (int i = 0; i < 480000; i++) {
        tempo(&d, percent);
        const float now = next(&d);
        if (i > 4000 && fabs(now - 2 * before[1] + before[0]) > 8 * own && i - last > 8) n++, last = i;
        before[0] = before[1];
        before[1] = now;
    }
    return n;
}

/* And for a quarter of an hour, without the sound. A deck's place is a sum of beats, one step for every sample, and Engine takes the whole part of place times stretch, less that
 * of the count of all it has given out: how often that does not go on by one, with the stretch and the part of that count that the reader has after a start at `begin_at`. */
static int ticks_of_minutes(double begin_at, double percent, double rate, double bpm) {
    static struct deck d;
    sfx_ticks += 1000;
    song_rate = rate;
    make(&d, rate, 1);
    tempo(&d, percent);
    begin(&d, begin_at);
    for (int i = 0; i < 3000; i++) next(&d);
    const double stretch = SONG_FIELD(d.reader, READER_STRETCH + sizeof(double), double), frames = rate * 60 / bpm, step = bpm * (1 + percent / 100) / (rate * 60);
    int n = 0, last = 0;
    double beats = begin_at / frames, count = SONG_FIELD(SONG_FIELD(d.reader, READER_NOW, const char *), SOUND_LABEL, double);
    int64_t before = (int64_t)(beats * frames * stretch), counted = (int64_t)count;
    for (int i = 1; i < 900 * (int)rate; i++) {
        beats += step;
        const int64_t now = (int64_t)(beats * frames * stretch);
        if (now != before + 1 && i > 4000 && i - last > 40) n++, last = i;
        before = now;
        if (i % 512) continue;
        count += 512;
        counted += 512;
        if ((int64_t)count != counted) n++, counted = (int64_t)count;
    }
    const double most = 1 << 30; /* and the count of a deck that plays for hours: a part just below a whole number is rounded up some day */
    return n + ((int64_t)(count + most) != counted + (int64_t)most);
}
static void minutes(int stage, const char *name) {
    static const double by[] = {-8, -5, -3, -0.5, 0.7, 1.5, 2, 6};
    int all = 0, starts = 0;
    for (int i = 0; i < 32; i++, starts++) {
        const double percent = by[i % 8], rate = i & 8 ? 44100 : 48000, bpm = i % 3 ? 174 : 120;
        const int n = ticks_of_minutes(i & 16 ? 2 * (1 + percent / 100) : 0, percent, rate, bpm); /* and two samples later, where rounding leaves it just below the whole number */
        if (stage == 1 && n) printf("%s: %+.1f %%, %.0f Hz, %.0f BPM, from the first sample on: %d ticks in a quarter of an hour\n", name, percent, rate, bpm, n);
        all += n;
    }
    printf("%s, %s: %d songs from their first sample on for a quarter of an hour: %d ticks\n", name, stage ? "clean" : "official", starts, all);
    assert(stage ? !all : all > starts);
}

/* One start on a low tone: the furthest it is from the song, and its sharpest corner over that of the tone. */
static void one_start(double begin_at, double percent, double rate, double *apart, double *corner) {
    static struct deck d;
    const double w = 2 * M_PI * 300 / 44100;
    for (int i = 0; i < FRAMES; i++) song[0][i] = song[1][i] = (float)(0.3 * sin(i * w));
    sfx_ticks += 1000;
    song_rate = 44100;
    make(&d, rate, 1);
    tempo(&d, percent);
    begin(&d, begin_at);
    *apart = *corner = 0;
    for (int i = 0; i < 900; i++) {
        const double at = d.at * 44100 / rate, is = at > 0 ? 0.3 * sin(at * w) : 0;
        first[i] = next(&d);
        if (i > 1 && at > 4 && fabs(first[i] - is) > *apart) *apart = fabs(first[i] - is);
        if (i > 3 && at > 8) *corner = fmax(*corner, fabs(first[i] - 2 * first[i - 1] + first[i - 2]) / (0.3 * w * w));
    }
}

/* A high tone while the tempo goes up and down by `by` % in a second: how much its pitch jumps from one 5 ms to the next, in dB (its phase, twice
 * differentiated; the stretcher's own pitch goes a little up and down with the tempo). */
static double tremble(double hz, double by, int grid) {
    enum { PIECE = 220 };
    static struct deck d;
    for (int i = 0; i < FRAMES; i++) song[0][i] = song[1][i] = (float)(0.4 * sin(2 * M_PI * hz * i / 44100));
    sfx_ticks += 1000;
    song_rate = 44100;
    make(&d, 44100, 1);
    tempo(&d, 1.5);
    begin(&d, 5000.4);
    if (!grid) keylock_of(keylock_core(SONG_FIELD(d.reader, READER_STRETCHER, void *)))->grid.reader = NULL; /* as if it was not there */
    double all = 0, rest = 0, before = 0, went = 0;
    for (int i = 0; i < SOUND / 4; i++) {
        if (i % 512 == 0) tempo(&d, 1.5 + by * sin(2 * M_PI * i / 44100));
        first[i] = next(&d);
    }
    for (int from = 20000; from + PIECE < SOUND / 4; from += PIECE) {
        double c = 0, q = 0;
        for (int i = 0; i < PIECE; i++) c += first[from + i] * cos(2 * M_PI * hz * (from + i) / 44100), q += first[from + i] * sin(2 * M_PI * hz * (from + i) / 44100);
        const double phase = atan2(q, c);
        const double goes = phase - before - 2 * M_PI * floor((phase - before) / (2 * M_PI) + 0.5), jump = goes - went - 2 * M_PI * floor((goes - went) / (2 * M_PI) + 0.5);
        if (from > 20000 + PIECE) rest += jump * jump, all++;
        before = phase;
        went = goes;
    }
    return 10 * log10(rest / all + 1e-12);
}

/* Every pair of rates there is, a deck that was just loaded and one that has played for any time: the stretcher always begins on the same place of the grid, to a
 * hundred-thousandth of a frame, and nothing is written or read behind Engine's small buffers (begin_of looks at what lies there). */
static void all_rates(const char *name) {
    static const double rates[] = {8000, 11025, 16000, 22050, 24000, 32000, 44100, 48000, 88200, 96000, 176400, 192000}, units[] = {44100, 48000};
    static struct deck d;
    unsigned seed = 5;
    for (unsigned u = 0; u < 2; u++)
        for (unsigned r = 0; r < sizeof rates / sizeof *rates; r++) {
            double same = -1;
            for (int deck = 0; deck < 2; deck++) {
                sfx_ticks += 1000;
                song_rate = rates[r];
                make(&d, units[u], 1);
                starts = took = 0;
                tempo(&d, 1.5);
                for (int start = 0; start < 12; start++) {
                    seed = seed * 1103515245u + 12345u;
                    begin(&d, 100 + (seed >> 8) % 400000 * 0.73);
                    const struct sc_grid *g = &keylock_of(keylock_core(SONG_FIELD(d.reader, READER_STRETCHER, void *)))->grid;
                    assert(g->reader && !g->begins);
                    /* The first 32 frames a resampler ever gets make it take its memory, four times, in this very start: Engine's own or our silence, a moment earlier. */
                    if (took <= 4 && !start) took = 0;
                    if (took) {
                        fprintf(stderr, "FAIL %s, a song of %.0f Hz on a unit of %.0f: start %d of deck %d takes memory %d times\n", name, rates[r], units[u], start, deck, took);
                        exit(1);
                    }
                    const double on = g->begun + 512 - 512 * floor((g->begun + 256) / 512); /* 512: right on it */
                    if (same < 0) same = on;
                    if (fabs(on - same) > 1e-5 || fabs(on - 512) > 2.5) {
                        fprintf(stderr, "FAIL %s, a song of %.0f Hz on a unit of %.0f: start %d of deck %d begins at %.6f, another one at %.6f\n", name, rates[r], units[u], start, deck, on - 512, same - 512);
                        exit(1);
                    }
                    for (int i = 0, n = (int)((seed >> 4) % 9000); i < n; i++) next(&d);
                }
            }
        }
    printf("%s: every start on the same place of the grid, 24 pairs of rates\n", name);
}

/* The frequency of a tone, by its phase in two pieces that are further and further apart. */
static void phase_of(const float *x, int from, int to, double hz, double rate, double *re, double *im) {
    const double a = 2 * M_PI * hz / rate, w = 2 * M_PI / (to - from), ca = cos(a), sa = sin(a);
    double c = 0, s = 0, all = 0, cr = 0, sr = 0;
    for (int i = from; i < to; i++) {
        if ((i - from) % 1024 == 0) cr = cos(a * i), sr = sin(a * i);
        const double h = 0.5 - 0.5 * cos(w * (i - from)), next_cr = cr * ca - sr * sa;
        c += h * x[i] * cr;
        s += h * x[i] * sr;
        all += h;
        sr = sr * ca + cr * sa;
        cr = next_cr;
    }
    *re = 2 * c / all;
    *im = 2 * s / all;
}
static double pitch_of(const float *x, int from, int to, double hz, double rate) {
    for (int span = 441; span < (to - from) / 2; span *= 3) {
        double a, b, c, d;
        phase_of(x, from, from + span, hz, rate, &a, &b);
        phase_of(x, from + span, from + 2 * span, hz, rate, &c, &d);
        hz += atan2(b * c - a * d, a * c + b * d) / (2 * M_PI) * rate / span;
    }
    return hz;
}
/* A chord at every tempo a DJ uses: how far each tone is from its key, and what is there beside them, in dB under them. The official way is flat by another amount at every tempo, and
 * the curve through four samples leaves its false tones; the clean one was as flat until the lengths took turns. */
static void in_tune(const char *name, int clean) {
    static const struct { double rate, tempo; float key; } tries[] = {{44100, 0.1, 1}, {44100, -0.1, 1}, {44100, 0.5, 1}, {44100, -0.5, 1}, {44100, 1, 1}, {44100, -1, 1}, {44100, 2, 1}, {44100, -2, 1},
        {44100, 4, 1}, {44100, -4, 1}, {44100, 8, 1}, {44100, -8, 1}, {44100, 33, 1}, {44100, -33, 1}, {48000, 2, 1}, {48000, -6, 1}, {44100, 1, 1.0594631f}, {44100, -3, 0.8908987f}};
    static const double tones[] = {210, 1000, 7000, 11030};
    enum { N = 4, LONG = 44100 * 4, FROM = 26460 };
    static struct deck d;
    static double rest[LONG];
    double worst = 0, least = 99;
    song_rate = 44100;
    for (int i = 0; i < FRAMES; i++) {
        double v = 0;
        for (int t = 0; t < N; t++) v += 0.18 * sin(2 * M_PI * tones[t] * i / 44100 + t);
        song[0][i] = song[1][i] = (float)v;
    }
    for (unsigned k = 0; k < sizeof tries / sizeof *tries; k++) {
        sfx_ticks += 1000;
        make(&d, tries[k].rate, tries[k].key);
        tempo(&d, tries[k].tempo);
        begin(&d, 1000.25);
        for (int i = 0; i < LONG; i++) rest[i] = first[i] = next(&d);
        double cents = 0, all = 0, left = 0;
        for (int t = 0; t < N; t++) {
            const double should = tones[t] * tries[k].key, is = pitch_of(first, FROM, LONG, should, tries[k].rate), off = 1200 * log2(is / should);
            double re, im;
            if (fabs(off) > fabs(cents)) cents = off;
            phase_of(first, FROM, LONG, is, tries[k].rate, &re, &im);
            for (int i = FROM; i < LONG; i++) rest[i] -= re * cos(2 * M_PI * is * i / tries[k].rate) + im * sin(2 * M_PI * is * i / tries[k].rate);
            all += (re * re + im * im) / 2;
        }
        for (int i = FROM + 9000; i < LONG - 9000; i++) left += rest[i] * rest[i];
        const double beside = 10 * log10(left / (LONG - FROM - 18000) / all + 1e-14);
        printf("%s, %s, %.0f Hz, %+.1f %%%s: %+.4f cents beside its key, all that is not the chord %.1f dB under it\n", name, clean ? "clean" : "official", tries[k].rate, tries[k].tempo, tries[k].key != 1 ? ", shifted key" : "", cents, beside);
        if (clean) assert(fabs(cents) < 0.002 && (beside < -58 || (tries[k].rate != 44100 && !swr_new))); /* without the real resampler a rough curve stands in for it */
        worst = fmax(worst, fabs(cents));
        least = fmin(least, fabs(cents));
    }
    printf("%s, %s: at most %.4f cents beside the key\n", name, clean ? "clean" : "official", worst);
    if (!clean) assert(worst > 3 && least > 0.2);
}

/* A song that starts again at a tempo where every block has the same whole length: 640 samples at -20 %, 500 at +2.4 % (a song of 125 BPM at 128), 1024 at -50 %. Right after a start the
 * stretcher takes no request, and where the length never changes nobody asked again: after every start, jump and hot cue the song stayed as flat as officially until its tempo moved. The
 * speed is a rounding above the even one, as it can be in the running Engine: officially a whole sample of such a length is cut off. */
static void starts_again(const char *name, int clean) {
    static const double at[] = {-20, -50, 2.4, 60, 100, -33};
    enum { BEFORE = 30000, MOVED = 13000, HEARD = 66150 };
    static struct deck d;
    double worst = 0;
    song_rate = 44100;
    for (int i = 0; i < FRAMES; i++) song[0][i] = song[1][i] = (float)(0.4 * sin(2 * M_PI * 1000 * i / 44100));
    for (unsigned k = 0; k < sizeof at / sizeof *at; k++) {
        sfx_ticks += 1000;
        make(&d, 44100, 1);
        tempo(&d, 20);
        begin(&d, 20000.25);
        for (int i = 0; i < BEFORE + MOVED + HEARD; i++) {
            if (i == BEFORE) d.speed = (1 + at[k] / 100) * (1 + 1e-7);
            if (i == BEFORE + MOVED) begin(&d, 1000.25);
            ((void (*)(double, void *))slot(d.reader, 3))(d.speed, d.reader); /* Engine names it before every sample */
            const float v = next(&d);
            if (i >= BEFORE + MOVED) first[i - BEFORE - MOVED] = v;
        }
        const double off = 1200 * log2(pitch_of(first, HEARD / 3, HEARD, 1000, 44100) / 1000);
        printf("%s, %s, started again at %+.1f %%: %+.4f cents beside its key\n", name, clean ? "clean" : "official", at[k], off);
        if (clean) assert(fabs(off) < 0.01);
        worst = fmax(worst, fabs(off));
    }
    if (!clean) assert(worst > 3);
}

/* The sound in front of the grid never reads in front of what it was given. A deck that starts before its song through a resampler can have begun behind the place that was asked for:
 * `part` is then below 0, by more than a sample for a song of 8 kHz. */
static void gap_at_its_edge(void) {
    float held[2][64], out[2][64], *const in[2] = {held[0] + 16, held[1] + 16}, *const to[2] = {out[0], out[1]};
    for (unsigned c = 0; c < 2; c++)
        for (int i = 0; i < 64; i++) held[c][i] = i < 16 ? 1e9f : 0.25f;
    for (unsigned k = 0; k < 24; k++) {
        const struct sc_grid g = {.part = -0.25f * (float)k};
        const int gap = 2 + (int)(k % 5) * 3, n = sc_grid_gap(&g, gap, k & 1 ? 1.02f : 0.94f, in, to);
        assert(n > 0 && n < 64);
        for (int i = 0; i < n; i++) assert(fabsf(out[0][i] - 0.25f) < 1e-6f && fabsf(out[1][i] - 0.25f) < 1e-6f);
    }
    puts("the gap in front of the grid: OK");
}

/* A deck at 0 whose speed is a hair beside 1, less than Engine's reader listens to (#464: a real SC5000M; a bench without a platter stands at exactly 1). Officially nothing happens, every block goes
 * through whole. The clean sound has the reader told all the same (hook_keylock_tempo), and from the first hair above 1 on that was 511 of 512: 3.4 cents flat, where `stock` was right. */
static void a_hair_beside(const char *name, int stage) {
    static const double hairs[] = {0, 3e-7, 3e-6, 9e-6, -3e-7, -9e-6};
    static struct deck d;
    song_rate = 48000;
    for (int i = 0; i < FRAMES; i++) song[0][i] = song[1][i] = (float)(0.5 * sin(2 * M_PI * 1000 * i / 48000));
    for (unsigned k = 0; k < sizeof hairs / sizeof *hairs; k++) {
        sfx_ticks += 1000;
        make(&d, 48000, 1);
        tempo(&d, 0);
        begin(&d, 1000.25);
        for (int i = 0; i < 48000 * 4; i++) {
            if (i == 48000) d.speed = 1 + hairs[k];
            ((void (*)(double, void *))slot(d.reader, 3))(d.speed, d.reader); /* Engine names it before every sample */
            first[i] = next(&d);
        }
        const double hz = pitch_of(first, 48000 * 2, 48000 * 4, 1000, 48000);
        printf("%s, %s, a speed %+.1e beside 1: 1 kHz is %.4f Hz\n", name, stage ? stage == 1 ? "clean" : "stock" : "official", hairs[k], hz);
        assert(fabs(hz - 1000) < (stage == 1 ? 0.02 : 0.05)); /* officially a sample is left out now and then instead (row 1164), that is no pitch */
    }
}

/* The turns by themselves: every block one of the two whole lengths beside the exact one, never more than 2.5 samples owed, and the same for every deck. */
static void turns_alone(void) {
    unsigned seed = 3;
    for (int i = 0; i < 4000; i++) {
        seed = seed * 1103515245u + 12345u;
        const double x = 300 + (seed >> 8) / 16777216.0 * 1500, first_block = (seed >> 5) % 200000;
        struct sc_turns one = {.was = -1}, other = {.was = x};
        double sum = 0, owed = 0;
        for (int b = 0; b < 40; b++) {
            const int length = sc_turns_next(&one, x, first_block + b, 0);
            assert(length == (int)x || length == (int)x + 1);
            sum += length;
            assert(fabs(sc_turns_wander(first_block + b, x)) < 2.51);
            if (b > 20) assert(sc_turns_next(&other, x, first_block + b, 7) == length);
            assert(sc_turns_made(first_block + b + 0.5, x) > sc_turns_made(first_block + b, x));
        }
        assert(sum == sc_turns_made(first_block + 40, x) - sc_turns_made(first_block, x));
        struct sc_turns moves = {.was = 1}; /* another tempo in every block: the rest goes on, and stays below one sample */
        for (int b = 0; b < 200; b++) {
            const double now = x * (1 + 0.002 * sin(b * 0.7)) + b * 1e-7;
            owed += now - sc_turns_next(&moves, now, first_block + b, owed);
            assert(fabs(owed) < 1.01);
        }
    }
    struct sc_turns whole = {.was = -1};
    for (int b = 0; b < 100; b++) assert(sc_turns_next(&whole, 512, b, 0) == 512); /* a whole length stays */
    assert(sc_turns_near(1.0005, 1) && !sc_turns_near(1.0006, 1) && !sc_turns_near(1, 1.0594631f));
    puts("the turns by themselves: OK");
}

/* Keys that are further away than the stretcher goes, with a tempo that moves all the time: it makes the length that the turn asks for and steps through it in its own way. What is added to
 * its places must not grow by the difference, or the samples that are read lie further back than what is kept of the song (194 of 192 at a key of 2.6 before this was looked at). */
static void beyond_the_key(const char *name) {
    static struct deck d;
    double most = 0;
    song_rate = 44100;
    song_of_noise();
    for (unsigned k = 0; k < 12; k++) {
        const float key = (const float[]){0.25f, 0.45f, 2.6f, 4}[k / 3];
        sfx_ticks += 1000;
        make(&d, (const double[]){44100, 48000, 96000}[k % 3], key);
        tempo(&d, 0.3);
        begin(&d, 20000.25); /* and then somewhere else altogether with the tempo */
        const struct sc_curve *c = keylock_of(keylock_core(SET(d.reader, READER_STRETCHER, void *)));
        assert(c);
        for (int i = 0; i < 44100 * 3; i++) {
            if (i % 7 == 0) tempo(&d, 10.7 + 1.5 * sin(i * 0.002));
            const float v = next(&d);
            assert(isfinite(v) && fabsf(v) < 4);
            if (i % 16 == 0) most = fmax(most, fabs(c->aside));
            assert(fabs(c->aside) <= 48);
        }
    }
    printf("%s, keys from 0.25 to 4 while the tempo moves: what is added to the library's places stays within %.2f samples\n", name, most);
}

/* After a step of the tempo Engine corrects the place for some tenths of a second: the library then runs at another stretch than the one Engine counts in. What is added to the library's
 * places must not be moved by that: it stays within what the turns and Engine's own five samples of patience ask for, also far into a song, where a thousandth of a stretch is much. */
static void after_a_step(const char *name) {
    static struct deck d;
    double most = 0;
    song_rate = 44100;
    song_of_noise();
    for (unsigned k = 0; k < 8; k++) {
        const double step = (const double[]){2, -2, 0.5, -0.5}[k / 2], unit = k % 2 ? 48000 : 44100;
        sfx_ticks += 1000;
        make(&d, unit, 1);
        tempo(&d, 0);
        begin(&d, 600000.25);
        const struct sc_curve *c = keylock_of(keylock_core(SET(d.reader, READER_STRETCHER, void *)));
        assert(c);
        double here = 0;
        for (int i = 0; i < (int)unit * 5 / 2; i++) {
            if (i == (int)unit) tempo(&d, step);
            ((void (*)(double, void *))slot(d.reader, 3))(d.speed, d.reader); /* Engine names the speed before every sample */
            const float v = next(&d);
            assert(isfinite(v) && fabsf(v) < 4);
            if (i > (int)unit && i % 64 == 0) here = fmax(here, fabs(c->aside));
        }
        printf("%s, %.0f Hz, a step of %+g %%: what is added to the library's places goes to %.2f samples at the most\n", name, unit, step, here);
        most = fmax(most, here);
    }
    assert(most < 16);
}

/* Right below 0 the official stretcher takes every block whole, too: nothing for two decks to be strangers in (hook_keylock_stretch). */
static int as_it_is(double tempo) { return tempo <= 0 && tempo > -0.195; }

static void check(const char *path) {
    static const uint32_t vtables[] = {0x2c8c75c, 0x2d0de48, 0x2e2fc38}, fetches[] = {0x184df08, 0x1899a20, 0x18c9228};
    static const struct plan plans[] = {
        {44100, 44100, 1.5, 1.5, 20000.25, 33333, 0, 1, 1},
        {44100, 44100, -6, -6, 70000.5, 40001, 0, 1, 0},
        {44100, 44100, 1.5, 4.2, 5000, 50000, 0, 1, 0},
        {44100, 44100, 7.9, 3, 300, 71234, 0, 1, 0},
        {44100, 44100, 1.5, 3, 5000, 33334, 0, 1.0594631f, 0}, /* a shifted key */
        {48000, 44100, 1.5, 1.5, 20000, 33333, 0, 1, 0},       /* a player with a song of 44.1 kHz */
        {44100, 48000, -6, -4, 20000, 33333, 0, 1, 0},
        {48000, 44100, 1.5, 1.5, 20000, 33333, 0, 1, 1},
        {44100, 48000, 1.5, 2, 20000, 33333, 0, 1, 1},
        {96000, 96000, 1.5, 1.5, 20000, 33333, 0, 1, 0},
        {44100, 44100, 0.0007, 0.05, 20000.25, 33333, 0, 1, 0}, /* a tempo that is as good as none (#464) */
        {48000, 44100, 0.0007, 2, 20000, 33333, 0, 1, 1},
        {44100, 44100, -0.0007, 0.09, 20000.25, 33333, 0, 1, 0},
        {48000, 48000, 1.5, 0.0007, 20000, 33333, 0, 1, 0},
    };
    enum { PLANS = sizeof plans / sizeof *plans };
    static uint64_t was[PLANS][2];
    const struct engine_build *b;
    const uintptr_t base = load_engine(path, &b);
    const size_t page = (size_t)sysconf(_SC_PAGESIZE);
    build = b;
    vtable = 0;
    for (unsigned i = 0; i < 3; i++) if (vtables[i] == b->keylock_reader_vtable) vtable = base + vtables[i], fetch_between = base + fetches[i];
    assert(vtable);
    keylock_gone = NULL;
    memset(keylocks, 0, sizeof keylocks);
    between_slots[5] = (uintptr_t)between_of;
    between_slots[KEYLOCK_ANEW] = (uintptr_t)begin_of;
    source_slots[2] = (uintptr_t)block_of;
    source_slots[5] = (uintptr_t)rate_of;
    source_slots[8] = (uintptr_t)channels_of;
    song_frame_original = song_ask = frame_of;

    // Something else where a start should be: hands off.
    uintptr_t *slots = (uintptr_t *)vtable, *outer = (uintptr_t *)(base + b->keylock_vtable);
    const uintptr_t start = slots[KEYLOCK_BEGIN];
    slots[KEYLOCK_BEGIN] += 64;
    install_keylock(base, page);
    assert(!keylock_gone && outer[KEYLOCK_START] != (uintptr_t)hook_keylock_start);
    slots[KEYLOCK_BEGIN] = start;

    for (int stage = 0; stage < 3; stage++) { // the official program, the clean sound, and `stock` with the hook
        song_on = stage == 1;
        if (stage == 1) {
            install_keylock(base, page);
            assert(keylock_gone && slots[KEYLOCK_BEGIN] == (uintptr_t)hook_keylock_begin);
            if (swr_new) {
                assert(((uintptr_t *)(base + b->keylock_resampler_vtable))[KEYLOCK_ANEW] == (uintptr_t)hook_keylock_anew);
                keylock_anew = (void (*)(void *))begin_of;
                between_slots[KEYLOCK_ANEW] = (uintptr_t)hook_keylock_anew;
            }
            song_asked = 1;
            song_sound_poll();
            assert(song_plays && keylock_rooms);
        }
        if (stage == 1) all_rates(b->name), to_and_fro(), beyond_the_key(b->name), after_a_step(b->name);
        if (stage < 2) minutes(stage, b->name);
        for (unsigned i = 0; i < PLANS && !getenv("RATES_ONLY"); i++) {
            const struct plan *p = &plans[i];
            song_of_noise();
            pair(p, first, second);
            const double before = strange(first, second, SOUND / 4, SOUND / 2), after = strange(first, second, SOUND * 3 / 4, SOUND);
            printf("%s, %s, %.0f Hz (song %.0f), %+.1f then %+.1f %%%s: not in common %.1f dB, after the bend %.1f dB", b->name, stage ? stage == 1 ? "clean" : "stock" : "official", p->rate, p->song, p->tempo, p->to,
                   p->key != 1 ? ", shifted key" : p->fresh ? ", one just loaded" : "", before, after);
            if (stage == 1) assert(before < -28 && after < -28);
            else assert((before > -10 || as_it_is(p->tempo - 0.001)) && (after > -10 || as_it_is(p->to))); /* from rest the reader does not listen to 0.001 % */
            if (!stage) was[i][0] = sum_of(first), was[i][1] = sum_of(second);
            if (stage == 2) assert(was[i][0] == sum_of(first) && was[i][1] == sum_of(second));
            if (p->key == 1) {
                double off[2];
                place_of_clicks(p, 0, 0, stage == 1, off);
                printf("; heard %+.2f and %+.2f samples beside the place", off[0], off[1]);
                if (stage == 1) assert(fabs(off[0]) < 0.25 && fabs(off[1]) < 0.25);
            }
            puts("");
        }
        for (int i = 0; stage && i < 2; i++) { /* a tempo so near the one the reader knows that it is not told: every few seconds a sample is left out or played twice */
            double off[2];
            place_of_clicks(&(struct plan){44100, 44100, 1.5, 3, 5000, 0, 0, 1, 0}, i ? 0.000008 : -0.000008, 0, stage == 1, off);
            printf("%s, %s, a tempo 0.0008 %% beside: heard %+.2f and %+.2f samples beside the place\n", b->name, stage == 1 ? "clean" : "stock", off[0], off[1]);
            if (stage == 1) assert(fabs(off[0]) < 0.25 && fabs(off[1]) < 0.25);
        }
        for (int i = 0; i < 4; i++) { /* the last step of SYNC or of a tempo fader is as small as that, and then the deck plays on: it is held right on its place, not only on the average */
            const struct plan p = {i < 2 ? 44100 : 48000, 44100, 100 * (512.0 / 504 - 1), 100 * (512.0 / 496 - 1), 5000, 0, 0, 1, 0}; /* whole lengths: no turns that would blur it */
            static uint64_t was_step[4];
            double off[2];
            const double far = place_of_clicks(&p, i % 2 ? 0.0000085 : -0.0000085, 1, stage == 1, off);
            printf("%s, %s, %.0f Hz, a last step of the tempo of %+.5f %%: a click is at most %.2f samples beside its place, %+.2f and %+.2f on the average\n", b->name, stage ? stage == 1 ? "clean" : "stock" : "official", p.rate,
                   i % 2 ? -0.00085 : 0.00085, far, off[0], off[1]);
            if (!stage) was_step[i] = sum_of(first);
            if (stage == 1) {
                assert(far < 0.2);
                const double blurred = place_of_clicks(&(struct plan){p.rate, 44100, 1.5, 3, 5000, 0, 0, 1, 0}, i % 2 ? 0.0000085 : -0.0000085, 1, 1, off);
                printf("%s, clean, %.0f Hz, and at a length that is no whole number: %.2f samples beside where the turns have it, %+.2f and %+.2f on the average\n", b->name, p.rate, blurred, off[0], off[1]);
                assert(blurred < 1 && fabs(off[0]) < 0.25 && fabs(off[1]) < 0.25); /* a click that falls on a change stands a little beside */
            }
            if (stage == 2) assert(was_step[i] == sum_of(first));
        }
        for (int i = 0; stage == 1 && i < 4; i++) {
            const double by = (const double[]){0.02, 0.15, 1, 4}[i], with = tremble(15000, by, 1), without = tremble(15000, by, 0);
            printf("%s, 15 kHz while the tempo moves by +-%.2f %%: its pitch jumps by %.1f dB, without the grid %.1f dB\n", b->name, by, with, without);
            assert(with < without + 1.5);
        }
        for (int i = 0; stage == 1 && i < 3; i++) { /* the tempo of a record: the key no longer goes to and fro between two whole lengths */
            const double by = (const double[]){0.05, 0.15, 0.5}[i], with = tremble(3000, by, 1), without = tremble(3000, by, 0);
            printf("%s, 3 kHz while the tempo moves by +-%.2f %%: its pitch jumps by %.1f dB, without the turns %.1f dB\n", b->name, by, with, without);
            assert(with < without - 8);
        }
        if (stage < 2) in_tune(b->name, stage), starts_again(b->name, stage);
        a_hair_beside(b->name, stage);
        static int official_ticks[12]; /* a song played from its very first sample; from another one, where nothing ever ticks; and from the first at a tempo that the reader is told late */
        for (int i = 0, all = 0; i < 12; i++) {
            const double at = i < 6 || i > 7 ? 0 : 44100, by = (const double[]){1.5, 2, -3, 0.7, 1.5, -3, 1.5, 0.7, 0.0007, -0.0007, 0.0007, -0.0005}[i], rate = i == 4 || i == 5 || i > 9 ? 48000 : 44100;
            const int n = ticks(at, by, rate);
            printf("%s, %s, from sample %.0f on, %+.5g %%, %.0f Hz: %d ticks in ten seconds\n", b->name, stage ? stage == 1 ? "clean" : "stock" : "official", at, by, rate, n);
            all += n;
            if (!stage) official_ticks[i] = n;
            assert(stage != 0 || i != 5 || all > 8);
            assert(stage != 1 || !n);
            assert(stage != 2 || n == official_ticks[i]);
        }
        static const struct { double begin, tempo, rate; } starts[] = {{20000.25, 2, 44100}, {20479.9, -6, 44100}, {20480.5, 7.9, 44100}, {0, 2, 44100}, {1.5, -50, 44100}, {30000.6, 2, 48000}, {2, 8, 48000}, {70000, 40, 44100}};
        static double official[sizeof starts / sizeof *starts];
        for (unsigned i = 0; i < sizeof starts / sizeof *starts; i++) {
            double apart, corner;
            one_start(starts[i].begin, starts[i].tempo, starts[i].rate, &apart, &corner);
            printf("%s, %s, a start at %.2f, %+.1f %%, %.0f Hz: %.4f from the song, its sharpest corner %.1f times that of the tone\n", b->name, stage == 1 ? "clean" : "stock", starts[i].begin, starts[i].tempo, starts[i].rate, apart, corner);
            if (!stage) official[i] = corner; /* a song that begins with a corner has it either way */
            if (stage == 1) assert(corner < fmax(4, official[i] * 1.2));
        }
    }
    for (unsigned i = 0; alive[i]; i++) give_back(alive[i]); /* while this program's functions are the ones that are called */
}

int main(int argc, char **argv) {
    assert(argc > 1);
    setvbuf(stdout, NULL, _IOLBF, 0);
    assert(dlopen("libgcc_s.so.1", RTLD_NOW | RTLD_GLOBAL) && dlopen("libstdc++.so.6", RTLD_NOW | RTLD_GLOBAL)); // what the stretcher takes from them
    turns_alone();
    gap_at_its_edge();
    swr_find();
    printf("the resampler of these runs: %s\n", swr_new ? "libswresample" : "a curve, no libswresample here");
    for (int i = 1; i < argc; i++) check(argv[i]);
    puts("keylock grid: OK");
    return 0;
}
