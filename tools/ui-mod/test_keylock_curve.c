/* The last step of Key Lock (keylock_curve.h and its functions in the hook), on the time stretcher of each official Engine 5.4.0: the program is put
 * into memory, one of its stretchers is made by its own function, and driven as Engine's deck drives it.
 *   - the official sound: a steady tone gets a second one beside it (the fault this repairs);
 *   - with the hook it is one tone at its full level, at every tempo, every sample rate, with a shifted key, in each of Engine's qualities;
 *   - it is the same sound at the same time: up to a few kHz, where the official curve is right, every sample that is given out is the official one, so two decks
 *     lie together as they did; and Engine finds the place it is told right, and corrects nothing;
 *   - a tempo that is as good as none, up to 0.1 % faster, leaves the song as it is, in its key (#464);
 *   - the choice can be changed in the middle of a song, and nothing but the treble changes; `stock` is the official sound to the last bit. */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>
#include "test_engine_image.h"

double (*volatile engine_needs_fmod)(double, double) = fmod; /* keeps libm in this program: Engine's code calls it */
float (*volatile engine_needs_floorf)(float) = floorf;

typedef int (*create_fn)(float rate, float least, void **out, int channels, int mode);
static create_fn create;
enum { SECONDS = 3, RATE_MOST = 192000, SOUND = RATE_MOST * SECONDS * 2 };
enum { PRO, EFFICIENT, MOBILE }; /* the library's own numbers for Engine's names */
static float song[2][SOUND], official[2][SOUND + 65536], heard[2][SOUND + 65536];

static uintptr_t slot(void *stretcher, unsigned n) { return (*(uintptr_t **)stretcher)[n]; }

/* What a deck asks for, */
struct deck {
    float rate;
    double tempo;
    float key;       /* 1: as it is */
    int mode, jump;  /* begins anew a second before the end */
    int to;          /* the choice from the middle on; -1: as it is */
    void *rooms;     /* the memory comes in the middle */
    int keep;        /* is not deleted */
};
/* and what it got: how far out and place ever were apart, how often Engine would have corrected. */
struct run { double drift; float pitch; int fixes, out, late; };

/* Engine's ElastiqueReader for one song. A start: begin anew, the stretch, how much do you need in front, here it is. Then again and again: where are you;
 * is that where it should be (from 4096 samples on, five samples of patience); the stretch, when it is another one or 4096 samples old; how much do you
 * need; here; give. */
static struct run play(const struct deck *d, float (*into)[SOUND + 65536]) {
    struct run r = {0};
    void *e = NULL;
    assert(!create(d->rate, 0.05f, &e, 2, d->mode) && e);
    const double ratio = 1 / (1 + d->tempo / 100);
    const int frames = (int)d->rate * SECONDS;
    double correction = 1;
    int pos = 0, since = 0, given = 0, start = 1, jumped = 0;
    float asked = 0;
    for (;;) {
        if (d->jump && !jumped && pos > frames - (int)d->rate) start = jumped = 1;
        if (start) {
            ((int (*)(void *))slot(e, KEYLOCK_START))(e);
            asked = (float)ratio;
            correction = 1;
            r.pitch = d->key;
            ((int (*)(float, void *, float *, int))slot(e, KEYLOCK_STRETCH))(asked, e, &r.pitch, 1);
            const int front = ((int (*)(void *))slot(e, 10))(e);
            float *in[2] = {song[0] + pos, song[1] + pos}, *out[2] = {into[0] + r.out, into[1] + r.out};
            given = r.out;
            r.out += ((int (*)(void *, float **, int, float **, int))slot(e, KEYLOCK_FRONT))(e, in, front, out, 0);
            pos += front;
            since = r.out - given;
            start = 0;
        }
        const int64_t place = ((int64_t (*)(void *))slot(e, KEYLOCK_PLACE))(e);
        if (place > 4095) {
            const double off = (r.out - given) - (double)place * ratio;
            if (fabs(off) > fabs(r.drift)) r.drift = off;
            correction = fabs(off) > 5.0 * d->rate / 44100 ? (512 + off * 0.1) / 512 : 1;
            r.fixes += correction != 1;
        }
        const float want = (float)(ratio / correction);
        if (want != asked || since > 4095) {
            r.pitch = d->key;
            ((int (*)(float, void *, float *, int))slot(e, KEYLOCK_STRETCH))(want, e, &r.pitch, 1);
            asked = want;
            since = 0;
        }
        if (pos > frames / 2) {
            if (d->to >= 0) song_on = d->to;
            if (d->rooms) keylock_rooms = d->rooms;
        }
        const int need = ((int (*)(void *))slot(e, 11))(e);
        if (pos + need > frames) break;
        float *in[2] = {song[0] + pos, song[1] + pos}, *out[2] = {into[0] + r.out, into[1] + r.out};
        ((int (*)(void *, float **, int))slot(e, 5))(e, in, need);
        pos += need;
        for (int i = ((int (*)(void *))slot(e, 8))(e); i > 0; i--) ((int (*)(void *))slot(e, 6))(e);
        const int got = ((int (*)(void *, float **))slot(e, 7))(e, out);
        r.out += got;
        since += got;
    }
    const void *core = keylock_core(e);
    struct sc_curve *k = keylock_gone ? keylock_of(core) : NULL;
    r.late = k ? (int)sc_curve_late(k) : 0;
    if (keylock_gone && !d->keep && !(k && k->known)) printf("%.0f Hz, %+.4g %%, mode %d: the places are lost\n", d->rate, d->tempo, d->mode), abort();
    if (!d->keep) {
        ((void (*)(void *))slot(e, KEYLOCK_GONE))(e);
        assert(!keylock_gone || !keylock_of(core)); // nothing of it is left behind for the next one at its address
    }
    return r;
}

/* How strong a tone is in half a second, through a window whose own traces are 90 dB down 12 Hz away. */
static double strength(const float *x, float rate, double hz) {
    const int n = (int)(rate / 2);
    const double w = 2 * M_PI * hz / rate, c = 2 * cos(w);
    double a = 0, b = 0;
    static double window[RATE_MOST / 2];
    static int of;
    for (int i = of == n ? n : 0; i < n; i++) window[i] = 0.35875 - 0.48829 * cos(2 * M_PI * i / n) + 0.14128 * cos(4 * M_PI * i / n) - 0.01168 * cos(6 * M_PI * i / n);
    of = n;
    for (int i = 0; i < n; i++) {
        const double v = x[i] * window[i] + c * a - b;
        b = a;
        a = v;
    }
    return sqrt(a * a + b * b - c * a * b) * 2 / (n * 0.35875);
}

/* The strongest false tone within 300 Hz of `hz`, in dB under it; and how far the tone itself is from full level. */
static double false_tone(const float *x, float rate, double hz, double *level) {
    const double tone = strength(x, rate, hz);
    double beside = 0;
    for (int d = -100; d <= 100; d++) {
        const double m = d && abs(d) < 4 ? 0 : d ? strength(x, rate, hz + d * 3.0) : 0;
        if (m > beside) beside = m;
    }
    if (level) *level = 20 * log10(tone / 0.5);
    return 20 * log10(beside / tone + 1e-9);
}

static void tone(float rate, double hz) {
    for (int i = 0; i < SOUND; i++) song[0][i] = song[1][i] = (float)(0.5 * sin(2 * M_PI * hz * i / rate));
}

/* The largest difference between the two sounds from sample `from` on. */
static double apart(int from, int to) {
    float most = 0;
    for (int c = 0; c < 2; c++)
        for (int i = from; i < to; i++) if (fabsf(heard[c][i] - official[c][i]) > most) most = fabsf(heard[c][i] - official[c][i]);
    return most;
}

/* The deck in the official sound and in ours. */
static void both(const char *name, const struct deck *d, double tone_hz) {
    double was, level, was_level, f;
    char what[96];
    snprintf(what, sizeof what, "%s, %s, %.0f Hz, %+.5g %%%s%s", name, d->mode == PRO ? "Pro" : d->mode == EFFICIENT ? "Efficient" : "Mobile", d->rate, d->tempo, d->key != 1 ? ", shifted key" : "", d->jump ? ", a jump" : "");
    // A low tone: the same samples, only the last few are still to come.
    tone(d->rate, 1000 * d->rate / 44100);
    song_on = 0;
    struct run a = play(d, official);
    song_on = 1;
    struct run b = play(d, heard);
    const double off = apart(0, b.out);
    printf("%s: %d samples, %d still to come, %.6f apart, place %.2f off (official %.2f)", what, b.out, b.late, off, b.drift, a.drift);
    fflush(stdout);
    assert(a.late == 0 && b.late < 72 && (d->jump ? b.out <= a.out - b.late && b.out > a.out - 160 : b.out == a.out - b.late));
    assert((d->jump || off < 6e-4) && !a.fixes && !b.fixes && fabs(b.drift - a.drift) < 1.6 && a.pitch == b.pitch);
    if (d->mode == MOBILE) { // this one cannot hold a high tone
        puts("");
        return;
    }
    // A high one: one tone, not two. With a shifted key the second one lies far away, where the sample rate folds it to.
    const int from = (int)d->rate / 2;
    double other = 0, other_was = 0;
    tone(d->rate, tone_hz);
    const double folded = d->rate - (d->rate - tone_hz) * a.pitch;
    song_on = 0;
    play(d, official);
    was = false_tone(official[0] + from, d->rate, tone_hz * a.pitch, &was_level);
    if (d->key != 1) other_was = 20 * log10(strength(official[0] + from, d->rate, folded) / 0.5);
    song_on = 1;
    play(d, heard);
    f = false_tone(heard[0] + from, d->rate, tone_hz * a.pitch, &level);
    if (d->key != 1) other = 20 * log10(strength(heard[0] + from, d->rate, folded) / 0.5 + 1e-9);
    printf("; false tone %.1f dB (official %.1f), level %+.3f dB", f, was, level);
    if (d->key != 1) printf(", at %.0f Hz %.1f dB (official %.1f)", folded, other, other_was);
    puts("");
    if (d->key != 1) assert(other < -75 && other_was > -45 && f < was + 3);
    else if (d->tempo > -40) assert(d->mode == EFFICIENT ? f < -80 && fabs(level) < 0.02 && f < was + 3 : f < -35 && fabs(level) < 0.2); // `Pro` adds a noise of its own
    else assert(fabs(f - was) < 0.1 && fabs(level - was_level) < 0.001); // 1024 samples for 512: there is nothing between two samples
}

/* A tempo that is as good as none (#464): from the first hair above 0 on the official way is 3.4 cents flat and takes the song apart. Ours gives it out as it went in, that much faster.
 * The song is a chord from a low tone to a very high one, and every sample is compared with the same chord, computed. */
static double chord(double at, float rate) {
    static const double tones[] = {210, 1000, 7000, 12000, 15000};
    double v = 0;
    for (unsigned t = 0; t < sizeof tones / sizeof *tones; t++) v += 0.1 * sin(2 * M_PI * tones[t] * at / rate);
    return v;
}
/* How far x is from the chord at the most, when it comes as much later as fits best. */
static double beside_chord(const float *x, int to, float rate, double tempo, double *later) {
    double least = 9;
    *later = 0;
    for (double step = 0.05; step > 0.0004; step /= 10) {
        const double from = step > 0.04 ? -8 : *later - step * 10, end = step > 0.04 ? 8 : *later + step * 10;
        for (double by = from; by <= end; by += step) {
            double worst = 0;
            for (int i = (int)rate / 2; i < to && worst < least; i += step > 0.04 ? 7 : 3) worst = fmax(worst, fabs(x[i] - chord((i - by) * (1 + tempo / 100), rate)));
            if (worst < least) least = worst, *later = by;
        }
    }
    return least;
}
static void as_it_is(const char *name, int mode, float rate, double tempo) {
    const struct deck d = {rate, tempo, 1, mode, 0, -1, NULL, 0};
    double later, was_later;
    for (int i = 0; i < SOUND; i++) song[0][i] = song[1][i] = (float)chord(i, rate);
    song_on = 0;
    const struct run a = play(&d, official);
    song_on = 1;
    const struct run b = play(&d, heard);
    const double was = beside_chord(official[0], a.out, rate, tempo, &was_later), is = beside_chord(heard[0], b.out, rate, tempo, &later);
    printf("%s, %s, %.0f Hz, %+.7f %%: the key is %.7f (official %.7f), beside the song by %.5f at the most (official %.5f), %.3f samples later, place %.2f off\n", name,
        mode == PRO ? "Pro" : mode == EFFICIENT ? "Efficient" : "Mobile", rate, tempo, b.pitch, a.pitch, is, was, later, b.drift);
    assert(fabs(b.pitch - (1 + tempo / 100)) < 4e-7 && a.pitch < 0.99905 && was > 0.1 && is < 0.003 && fabs(later) < 3 && !b.fixes && b.late < 72);
}

static void check(const char *path) {
    static const struct { uint32_t vtable, create; } known[] = {{0x2cb25e8, 0x1fb553c + 1}, {0x2d33ee8, 0x2023ddc + 1}, {0x2e73b50, 0x1db79a0}};
    const struct engine_build *b;
    const uintptr_t base = load_engine(path, &b);
    const size_t page = (size_t)sysconf(_SC_PAGESIZE);
    build = b;
    create = NULL;
    for (unsigned i = 0; i < 3; i++) if (known[i].vtable == b->keylock_vtable) create = (create_fn)(base + known[i].create);
    assert(create);
    keylock_gone = NULL;
    memset(keylocks, 0, sizeof keylocks);
    song_frame_original = (song_frame_fn)(uintptr_t)1; // the other half of Track Sound is there
    song_on = 1;

    // The official software: a false tone 14 dB beside the real one.
    const struct deck two = {.rate = 44100, .tempo = 2, .key = 1, .mode = EFFICIENT, .to = -1};
    tone(44100, 15000);
    struct run r = play(&two, official);
    double level, f = false_tone(official[0] + 44100, 44100, 15000 * r.pitch, &level);
    printf("%s, the official sound at +2 %%: false tone %.1f dB, place %.2f off\n", b->name, f, r.drift);
    assert(f > -16 && f < -12 && !r.fixes);

    // Something else in the curve's place: hands off.
    uintptr_t *outer = (uintptr_t *)(base + b->keylock_vtable), *core = (uintptr_t *)(base + b->keylock_core_vtable[1]), was[17];
    memcpy(was, outer, sizeof was);
    core[KEYLOCK_CURVE] += 64;
    install_keylock(base, page);
    assert(!memcmp(was, outer, sizeof was) && !keylock_gone);
    core[KEYLOCK_CURVE] -= 64;
    install_keylock(base, page);
    assert(keylock_gone && outer[KEYLOCK_START] != was[KEYLOCK_START] && core[KEYLOCK_CURVE] != base + b->keylock_curve_fn[1]);

    // No memory yet: the official sound. A deck asks for it, the settings thread brings it.
    keylock_rooms = NULL;
    song_plays = NULL;
    song_asked = 0;
    r = play(&two, heard);
    assert(r.late == 0 && !memcmp(heard[0], official[0], (size_t)r.out * sizeof(float)) && song_asked);
    song_sound_poll();
    assert(song_plays && keylock_rooms);

    // `stock`: the official sound to the last bit.
    song_on = 0;
    r = play(&two, heard);
    assert(!memcmp(heard[0], official[0], (size_t)r.out * sizeof(float)) && !memcmp(heard[1], official[1], (size_t)r.out * sizeof(float)) && r.late == 0);

    // Every tempo, every quality, a jump, a shifted key, every rate a song can have.
    static const double tempos[] = {2, -6, 0.1, 0.2, -0.02, 1.2825587, -2, 6, 8, -8, 16, -16, 50, -50, 0};
    for (unsigned t = 0; t < sizeof tempos / sizeof *tempos; t++) both(b->name, &(struct deck){44100, tempos[t], 1, EFFICIENT, 0, -1, NULL, 0}, 15000);
    static const float rates[] = {22050, 32000, 48000, 88200, 96000, 192000};
    for (unsigned t = 0; t < sizeof rates / sizeof *rates; t++)
        for (int s = 0; s < 2; s++) both(b->name, &(struct deck){rates[t], s ? -6 : 2, 1, EFFICIENT, 0, -1, NULL, 0}, rates[t] < 40000 ? rates[t] / 3 : 15000);
    for (int mode = PRO; mode <= MOBILE; mode++) {
        if (mode != EFFICIENT) both(b->name, &(struct deck){44100, 2, 1, mode, 0, -1, NULL, 0}, 15000);
        if (mode != EFFICIENT) both(b->name, &(struct deck){48000, -6, 1, mode, 0, -1, NULL, 0}, 15000);
        both(b->name, &(struct deck){44100, 2, 1, mode, 1, -1, NULL, 0}, 15000);
        both(b->name, &(struct deck){44100, 2, 1.0594631f, mode, 0, -1, NULL, 0}, 12000);
        both(b->name, &(struct deck){44100, -6, 0.8908987f, mode, 0, -1, NULL, 0}, 15000);
    }

    static const double nothing[] = {6e-6, 0.0004885, 0.02, 0.0976};
    for (unsigned t = 0; t < sizeof nothing / sizeof *nothing; t++) as_it_is(b->name, EFFICIENT, 44100, nothing[t]);
    as_it_is(b->name, EFFICIENT, 48000, 0.0004885);
    as_it_is(b->name, PRO, 44100, 0.0004885);
    as_it_is(b->name, MOBILE, 44100, 0.0004885);

    // The choice is changed in the middle of the song, or the memory comes there: the low tone goes on sample for sample, and the high one has its full level.
    for (int to = 0; to < 3; to++) {
        struct deck d = {44100, 2, 1, EFFICIENT, 0, to < 2 ? to : -1, NULL, 0};
        void *rooms = keylock_rooms;
        tone(44100, 1000);
        song_on = 0;
        play(&two, official);
        song_on = to != 1;
        if (to == 2) d.rooms = rooms, keylock_rooms = NULL, memset(keylocks, 0, sizeof keylocks);
        r = play(&d, heard);
        const double off = apart(0, r.out);
        tone(44100, 15000);
        song_on = to != 1;
        if (to == 2) keylock_rooms = NULL, memset(keylocks, 0, sizeof keylocks);
        play(&d, heard);
        f = false_tone(heard[0] + 44100 * 2, 44100, 15000 * r.pitch, &level);
        printf("%s, %s in the middle: %.6f apart, %d still to come, then false tone %.1f dB, level %+.3f dB\n", b->name, to == 0 ? "to stock" : to == 1 ? "to clean" : "the memory", off, r.late, f, level);
        assert(off < 6e-4 && !r.fixes && (to ? f < -80 && fabs(level) < 0.02 && r.late > 20 : f > -16 && r.late == 0));
    }

    // More stretchers than places, all at the same moment: the last ones keep the official curve. Later the oldest give way.
    song_on = 1;
    for (int i = 0; i < SC_CURVE_STRETCHERS + 2; i++) {
        struct deck d = two;
        d.keep = 1;
        tone(44100, 15000);
        r = play(&d, heard);
        assert(!r.fixes && (r.late > 20) == (i < SC_CURVE_STRETCHERS));
    }
    sfx_ticks += 1000;
    r = play(&two, heard);
    assert(r.late > 20);
    memset(keylocks, 0, sizeof keylocks);
}

int main(int argc, char **argv) {
    assert(argc > 1);
    setvbuf(stdout, NULL, _IOLBF, 0);
    assert(dlopen("libgcc_s.so.1", RTLD_NOW | RTLD_GLOBAL) && dlopen("libstdc++.so.6", RTLD_NOW | RTLD_GLOBAL)); // what the stretcher takes from them
    for (int i = 1; i < argc; i++) check(argv[i]);
    puts("keylock curve: OK");
    return 0;
}
