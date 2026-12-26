/* #547, the official microphone echo of PRIME 4 G2 and SYSTEM ONE on the lead deck's beat (mic_echo_beat.h and its functions in the hook).
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_mic_echo_beat.c -ldl -lpthread -lm -o /tmp/t && /tmp/t [5.4.0-az04 Engine]
 * With that Engine (64 bit only) its own microphone echo is made by its own constructor and driven as the mixer drives it, with a click and with a voice:
 *   - the official speeds are 1000, 500 and 250 ms whatever plays (the fault): beats of 120 BPM, which nobody ever changes;
 *   - with a part of a beat chosen the repeats come on the beat of the lead deck, at every part and tempo;
 *   - nothing chosen, or chosen and taken back: the sound is the official one to the last bit;
 *   - another tempo in the middle makes no step in the sound that the official change does not make. */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>
#include <time.h>

static void write_file(const char *path, const char *text) {
    FILE *f = fopen(path, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f));
}
static void settings(const char *text) {
    static char path[] = "/tmp/enginex-test-mic-echo-conf";
    static long stamp = 1700000000;
    write_file(path, text);
    struct timespec t[2] = {{stamp, 0}, {stamp, 0}};
    stamp += 5;
    assert(!utimensat(AT_FDCWD, path, t, 0));
    four_deck_settings = path;
    lim_poll_once();
}
static char lead_path[] = "/tmp/enginex-test-mic-echo-bpm";
static void lead(double bpm) { /* what stream-sync writes when the lead deck's tempo has settled */
    char text[32];
    snprintf(text, sizeof text, "%.2f\n", bpm);
    write_file(lead_path, text);
    mic_echo_tempo_poll();
}
static float chosen(void) { float v; memcpy(&v, &meb_beats_bits, sizeof v); return v; }
static float tempo(void) { float v; memcpy(&v, &meb_bpm_bits, sizeof v); return v; }

static void test_numbers(void) {
    struct sc_meb_ring ring = {192100};
    struct sc_meb_delay d = {.ring = &ring, .rate = 44100, .want = 22050, .ms = 500, .bpm = 120, .beats = 1}, was = d;
    sc_meb_block(&d, 0, 128, 1); /* an official speed, never anything else: nothing is written */
    assert(!memcmp(&d, &was, sizeof d));
    static const float parts[] = {0.25f, 0.5f, 0.75f, 1}, tempos[] = {30, 60, 90, 128, 133.37f, 174, 300}, rates[] = {44100, 48000, 96000};
    for (unsigned p = 0; p < 4; p++) for (unsigned t = 0; t < 7; t++) for (unsigned r = 0; r < 3; r++) {
        d.rate = rates[r];
        sc_meb_block(&d, parts[p], tempos[t], 2);
        const double seconds = parts[p] * 60.0 / tempos[t];
        assert(fabs(d.want - seconds * rates[r]) <= 1 && fabs(d.ms - seconds * 1000) < 0.01 && d.bpm == tempos[t] && d.beats == parts[p] && (uint64_t)d.want < ring.room);
    }
    ring.room = 30000; /* a memory that is too short for the time: half of it */
    d.rate = 44100;
    sc_meb_block(&d, 1, 60, 2);
    assert(d.want == 22050 && d.beats == 0.5f && d.ms == 500);
    ring.room = 192100;
    d.want = 7, d.ms = 1; /* Engine begins anew: the next block has the beat again */
    sc_meb_block(&d, 0.5f, 125, 2);
    assert(d.want == 10584 && fabsf(d.ms - 240) < 0.001f);
    sc_meb_block(&d, 0, 125, 2); /* taken back: the official speed that is chosen, at the tempo it always had */
    assert(d.want == 44100 && d.ms == 1000 && d.bpm == 120 && d.beats == 2);
    d.want = 5;
    sc_meb_block(&d, 0, 125, 2); /* and from then on nothing is written again */
    assert(d.want == 5);
    puts("mic echo: the numbers: PASS");
}

static void test_settings(void) {
    mic_fx_tempo_path = lead_path;
    lead(125);
    mic_echo_ready = 0;
    settings("mic_echo_beats=0.5\n"); /* not the Engine this was made for */
    assert(chosen() == 0 && !mic_echo_follows());
    mic_echo_ready = 1;
    settings("lang=en\n");
    assert(chosen() == 0 && lim_poll_timeout(1) > 250);
    static const char *const good[] = {"0.25", "0.5", "0.75", "1"};
    for (unsigned i = 0; i < 4; i++) {
        char line[64];
        snprintf(line, sizeof line, "lang=en\nmic_echo_beats=%s\nmic_fx_beats=0.75\n", good[i]);
        settings(line);
        assert(chosen() == (float)atof(good[i]) && tempo() == 125 && lim_poll_timeout(1) <= 250);
    }
    static const char *const bad[] = {"off", "", "-1", "nan", "inf", "64", "0.01"};
    for (unsigned i = 0; i < 7; i++) {
        char line[64];
        snprintf(line, sizeof line, "mic_echo_beats=%s\n", bad[i]);
        settings(line);
        assert(chosen() == 0);
    }
    settings("mic_echo_beats=1\n");
    lead(90);
    assert(tempo() == 90);
    write_file(lead_path, "0\n"); /* a tempo that cannot be, and none yet: no number is made up */
    mic_echo_tempo_poll();
    assert(tempo() == 0);
    unlink(lead_path);
    mic_echo_tempo_poll();
    assert(tempo() == 0 && mic_fx_bpm() == 120); /* the SC LIVE's own echo has no other speed to go on with */
    settings("mic_echo_beats=off\n");
    puts("mic echo: the setting: PASS");
}

#if defined(__aarch64__)
#include "test_engine_image.h"

double (*volatile engine_needs_fmod)(double, double) = fmod; /* keeps libm in this program: Engine's code calls it */

enum { RATE = 44100, SECONDS = 12, LENGTH = RATE * SECONDS, BLOCK = 225, LIST = 0xd8, SLOW = 0, MED = 1, FAST = 2 };
static uintptr_t base;
static float heard[2][LENGTH], official[2][LENGTH], said[LENGTH];

struct ring { char engine[64]; };
/* Engine makes it: MicFxCollection (0xf3b4a0) has one memory of 192100 samples and gives it to the echo. */
static char *make_echo(struct ring *r, float rate) {
    memset(r, 0, sizeof *r);
    ((void (*)(void *, uint64_t))(base + 0x18617a8))(r, 0x2ee64);
    char *echo = calloc(1, 0xe0);
    ((void (*)(void *, void *))(base + 0x10b65e0))(echo, r);
    assert(*(uintptr_t *)echo == base + build->mic_echo_vtable);
    (*(void (***)(void *, float))echo)[5](echo, rate); /* the sound card's rate */
    ((void (*)(void *, float))(base + 0x18624ec))((char *)(**(char ***)(echo + 0xb0)) + 0x278, 0.5f); /* its feedback, as the row Echo Feedback sets it */
    return echo;
}
static void speed(char *echo, uint64_t n) { /* a tap on Slow, Med or Fast: the audio thread takes it before its next block */
    void *list = *(void **)(echo + LIST);
    (*(void (***)(void *, uint64_t))list)[5](list, n);
}
static struct sc_meb_delay *delay_of(char *echo) { return (struct sc_meb_delay *)(**(char ***)(echo + 0xb0) + 0x258); }

struct change { int at, speed; double bpm; const char *conf; int anew; }; /* at a sample: a tap, another tempo, a setting, the sound card opened again */
static void play(char *echo, float out[2][LENGTH], int length, const struct change *c, int changes) {
    for (int at = 0; at < length; at += BLOCK) {
        const int n = length - at < BLOCK ? length - at : BLOCK;
        for (int i = 0; i < changes; i++) if (c[i].at >= at && c[i].at < at + n) {
            if (c[i].speed >= 0) speed(echo, (uint64_t)c[i].speed);
            if (c[i].bpm > 0) lead(c[i].bpm);
            if (c[i].conf) settings(c[i].conf);
            if (c[i].anew) (*(void (***)(void *, float))echo)[5](echo, RATE);
        }
        for (int s = 0; s < 2; s++) memcpy(out[s] + at, said + at, (size_t)n * sizeof(float));
        float *sides[2] = {out[0] + at, out[1] + at};
        void (**f)(void *, ...) = *(void (***)(void *, ...))echo;
        for (int k = 0; k < 2; k++) ((void (*)(void *, int))f[8])(echo, 0); /* what was tapped arrives: at the echo, and at the part inside it */
        ((mic_echo_fn)f[2])(echo, sides, sides, (size_t)n);
    }
}
static void click(int at) {
    memset(said, 0, sizeof said);
    for (int i = 0; i < 16; i++) said[at + i] = (float)(0.9 * sin(M_PI * (i + 0.5) / 16));
}
static void voice(void) { /* spoken-like: a tone with its overtones that comes and goes in syllables */
    for (int i = 0; i < LENGTH; i++) {
        const double t = (double)i / RATE, e = 0.5 - 0.5 * cos(2 * M_PI * 3.1 * t);
        said[i] = (float)(0.25 * e * (sin(2 * M_PI * 170 * t) + 0.5 * sin(2 * M_PI * 340 * t + 1) + 0.3 * sin(2 * M_PI * 1020 * t + 2)));
    }
}
/* Where the click comes again: the loudest sample of each stretch of sound. This part of Engine gives out the repeats only; the microphone itself is
 * mixed to them behind it. */
static int repeats(float out[2][LENGTH], int from, int length, int *at, int most) {
    float top = 0;
    for (int i = from; i < length; i++) top = fmaxf(top, fabsf(out[0][i]));
    int found = 0;
    for (int i = from; i < length && found < most; i++) if (fabsf(out[0][i]) > top * 0.05f) {
        int best = i;
        for (int j = i; j < i + 500 && j < length; j++) if (fabsf(out[0][j]) > fabsf(out[0][best])) best = j;
        at[found++] = best;
        i += 1500;
    }
    return found;
}
static double steepest(const float *out, int from, int to) { /* the biggest change of the change from sample to sample: a click stands out of a voice */
    double most = 0;
    for (int i = from; i < to; i++) most = fmax(most, fabs((double)out[i + 1] - 2.0 * out[i] + out[i - 1]));
    return most;
}

static void on_the_beat(char *echo, double seconds, const char *what) {
    enum { AT = 4500 };
    click(AT);
    play(echo, heard, LENGTH, NULL, 0);
    int at[4], n = repeats(heard, 0, AT + 1000 + (int)(3.4 * seconds * RATE), at, 4);
    const int first = AT + 7; /* the middle of the click */
    printf("%s: repeats after", what);
    double worst = 0;
    for (int i = 0; i < n; i++) {
        const double ms = (at[i] - first) * 1000.0 / RATE;
        printf(" %.2f", ms);
        worst = fmax(worst, fabs(ms - (i + 1) * seconds * 1000));
    }
    printf(" ms, at most %.2f ms beside %.2f\n", worst, seconds * 1000);
    assert(n >= 2 && worst < 5);
    memset(said, 0, sizeof said); /* what is left of it rings out */
    play(echo, heard, LENGTH, NULL, 0);
}

static void test_engine(const char *path) {
    const struct engine_build *b;
    base = load_engine(path, &b);
    build = b;
    if (!b->mic_echo_vtable) { printf("mic echo: %s has no such echo\n", b->name); return; }
    static const uint64_t parts[12][2] = {{1, 32}, {1, 16}, {1, 8}, {1, 4}, {1, 3}, {1, 2}, {3, 4}, {1, 1}, {3, 2}, {2, 1}, {3, 1}, {4, 1}}; /* Engine fills this list when it starts */
    uintptr_t *list = (uintptr_t *)(base + 0x3071a60);
    list[0] = (uintptr_t)parts, list[1] = list[2] = (uintptr_t)(parts + 12);
    *(void **)(base + 0x3053950) = calloc(1, 8192); /* the unit's description: the echo's filter asks it for its kind */
    mic_fx_tempo_path = lead_path;
    mic_echo_ready = 0;
    settings("lang=en\n");
    lead(128);

    /* The official software: 128 BPM on the lead deck, and the echo does not know. */
    struct ring r;
    char *echo = make_echo(&r, RATE);
    static const char *const names[] = {"the official Slow", "the official Med", "the official Fast"};
    static const double official_seconds[] = {1, 0.5, 0.25};
    for (unsigned s = 0; s < 3; s++) {
        speed(echo, s);
        on_the_beat(echo, official_seconds[s], names[s]);
        assert(delay_of(echo)->bpm == 120 && delay_of(echo)->beats == 2.0f / (float)(1 << s));
    }
    voice();
    const struct change tap[] = {{2 * RATE, FAST, 0, NULL, 0}, {4 * RATE, MED, 0, NULL, 0}, {6 * RATE, SLOW, 0, NULL, 0}};
    char *plain = make_echo(&(struct ring){{0}}, RATE);
    play(plain, official, LENGTH, tap, 3);

    /* Another function in one of the two places: hands off. */
    uintptr_t *slots = (uintptr_t *)(base + b->mic_echo_vtable), was[10];
    const size_t page = (size_t)sysconf(_SC_PAGESIZE);
    slots[3] += 4;
    memcpy(was, slots, sizeof was);
    install_mic_echo(base, page);
    assert(!memcmp(was, slots, sizeof was) && !mic_echo_ready);
    assert(!mprotect((void *)((uintptr_t)slots & ~(page - 1)), page, PROT_READ | PROT_WRITE));
    slots[3] -= 4;
    memcpy(was, slots, sizeof was);
    install_mic_echo(base, page);
    assert(mic_echo_ready && slots[2] == (uintptr_t)hook_mic_echo_on && slots[3] == (uintptr_t)hook_mic_echo_off);
    for (int i = 0; i < 10; i++) assert(i == 2 || i == 3 || slots[i] == was[i]);

    /* Nothing chosen: the official sound to the last bit, whatever the lead deck does. */
    const struct change quiet[] = {tap[0], tap[1], tap[2], {RATE, -1, 174, NULL, 0}, {5 * RATE, -1, 90, "mic_echo_beats=off\n", 0}};
    char *same = make_echo(&(struct ring){{0}}, RATE);
    play(same, heard, LENGTH, quiet, 5);
    assert(!memcmp(heard, official, sizeof heard));

    /* On the beat: every part, every tempo, and with each of the official speeds under it. */
    static const struct { const char *conf; double beats; } choices[] = {{"mic_echo_beats=0.25\n", 0.25}, {"mic_echo_beats=0.5\n", 0.5}, {"mic_echo_beats=0.75\n", 0.75}, {"mic_echo_beats=1\n", 1}};
    static const double tempos[] = {90, 128, 174};
    for (unsigned t = 0; t < 3; t++) for (unsigned c = 0; c < 4; c++) {
        char what[64];
        snprintf(what, sizeof what, "%s of a beat at %.0f BPM", choices[c].conf + 15, tempos[t]);
        what[strcspn(what, "\n")] = ' ';
        lead(tempos[t]);
        settings(choices[c].conf);
        speed(echo, (t + c) % 3);
        on_the_beat(echo, choices[c].beats * 60 / tempos[t], what);
    }

    /* The first choice after the start: until the lead deck's tempo is there, the official speed goes on, then the beat. */
    unlink(lead_path);
    settings("mic_echo_beats=0.25\n");
    speed(echo, SLOW);
    on_the_beat(echo, 1, "a quarter chosen, no tempo known yet, the official Slow");
    lead(128);
    on_the_beat(echo, 0.25 * 60 / 128, "and once it is");
    lead(174);

    /* Two echoes: each is set back by itself when the beat is taken back. */
    char *two[2] = {make_echo(&(struct ring){{0}}, RATE), make_echo(&(struct ring){{0}}, RATE)};
    settings("mic_echo_beats=0.5\n");
    for (int i = 0; i < 2; i++) speed(two[i], SLOW), play(two[i], heard, BLOCK * 2, NULL, 0), assert(delay_of(two[i])->bpm == 174 && delay_of(two[i])->beats == 0.5f);
    settings("lang=en\n");
    for (int i = 0; i < 2; i++) play(two[i], heard, BLOCK * 2, NULL, 0), assert(delay_of(two[i])->bpm == 120 && delay_of(two[i])->beats == 2 && delay_of(two[i])->want == 2 * 22050);

    /* The sound card is opened again in the middle: on the beat again from the next block on. */
    settings("mic_echo_beats=0.5\n");
    lead(128);
    memset(said, 0, sizeof said);
    play(echo, heard, RATE, &(struct change){RATE / 2, -1, 0, NULL, 1}, 1);
    assert(abs(delay_of(echo)->want - (int)(0.5 * 60 / 128 * RATE + 0.5)) <= 1 && delay_of(echo)->now == delay_of(echo)->want);

    /* Taken back: the official speed that is chosen now, tapped before or while ours was on. */
    speed(echo, FAST);
    play(echo, heard, RATE, NULL, 0);
    assert(delay_of(echo)->bpm == 128);
    settings("lang=en\n");
    play(echo, heard, RATE, NULL, 0);
    assert(delay_of(echo)->bpm == 120 && delay_of(echo)->beats == 0.5f && delay_of(echo)->want == 11025 && delay_of(echo)->ms == 250 && delay_of(echo)->now == 11025);

    /* Another tempo while somebody speaks. */
    voice();
    char *lively = make_echo(&(struct ring){{0}}, RATE);
    settings("mic_echo_beats=0.5\n");
    lead(128);
    const struct change moves[] = {{2 * RATE, -1, 129.5, NULL, 0}, {4 * RATE, -1, 90, NULL, 0}, {6 * RATE, -1, 174, NULL, 0}};
    play(lively, heard, LENGTH, moves, 3);
    const double ours = steepest(heard[0], RATE, 8 * RATE), theirs = steepest(official[0], RATE, 8 * RATE), alone = steepest(said, RATE, 8 * RATE);
    printf("another tempo while it speaks: steepest bend %.5f, the official change of speed %.5f, the voice alone %.5f\n", ours, theirs, alone);
    assert(ours < theirs * 1.1);
    settings("lang=en\n");
}
#endif

int main(int argc, char **argv) {
    setvbuf(stdout, NULL, _IOLBF, 0);
    test_numbers();
    test_settings();
    (void)argc, (void)argv;
#if defined(__aarch64__)
    if (argc > 1) assert(dlopen("libgcc_s.so.1", RTLD_NOW | RTLD_GLOBAL) && dlopen("libstdc++.so.6", RTLD_NOW | RTLD_GLOBAL)); // what the echo takes from them
    for (int i = 1; i < argc; i++) test_engine(argv[i]);
#endif
    puts("mic echo on the beat: OK");
    return 0;
}
