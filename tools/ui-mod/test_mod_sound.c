/* #534 the sound of a Mod (mod_sound.h, mod_sound_reader.h): a real pipe, and a unit, a reader and a Mod in played time, so an hour takes seconds.
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_mod_sound.c -lm -o /tmp/t && /tmp/t          everything but the hour
 *   /tmp/t hour                                                                                      an hour of a live sound on two clocks */
#define _GNU_SOURCE
#include <assert.h>
#include <math.h>
#include <signal.h>
#include <stdlib.h>
#include <sys/ioctl.h>
#include <sys/wait.h>
#include "mod_sound_reader.h"

static int failed;
#define CHECK(ok, ...) do { int good_ = (ok); printf("%s: ", good_ ? "ok" : "FAIL"); printf(__VA_ARGS__); puts(""); failed += !good_; } while (0)

static char dir[] = "/tmp/mod-sound-XXXXXX";
static struct ms_sound s;

static void pipe_of(const char *id) {
    char p[300];
    snprintf(p, sizeof p, "%s/%s", dir, id);
    mkdir(p, 0700);
    snprintf(p, sizeof p, "%s/%s/pipe", dir, id);
    unlink(p);
    assert(!mkfifo(p, 0600));
}
static int mod_opens(const char *id) {
    char p[300];
    snprintf(p, sizeof p, "%s/%s/pipe", dir, id);
    return open(p, O_WRONLY | O_NONBLOCK | O_CLOEXEC);
}

/* What a Mod writes: a tone, or whatever the case puts there. */
static double tone_hz = 1000.0, tone_level = 0.25;
static int16_t tone(uint64_t n, int ch) {
    return (int16_t)lrint(32767.0 * tone_level * sin(2.0 * M_PI * (ch ? tone_hz * 1.5 : tone_hz) * (double)n / 48000.0));
}

/* The unit: blocks of `frames` at `rate`, its clock ppm beside the true time. heard(): each sample of the pair, as it goes out. */
struct unit {
    unsigned rate, frames;
    double ppm;
    float cue;
    int rest;
    float dj;             /* a tone of the DJ's own on the pair, this loud */
    uint64_t next, blocks, look;
    uint64_t turn;        /* when the reader's next turn is due */
    int fds[MS_MODS], count;
    double most;          /* ms: the most that lay between Mod and ear */
    uint64_t wrote;       /* frames the Mod has put into the pipe */
    uint64_t played;
};
static uint64_t now_ns;
static void (*heard)(struct unit *u, const float *l, const float *r, const float *l0, const float *r0);
static char list[400];

static void unit_new(struct unit *u, unsigned rate, unsigned frames) {
    for (int i = 0; i < MS_MODS; i++) if (s.mod[i].fd > 0) close(s.mod[i].fd);
    ms_init(&s);
    memset(u, 0, sizeof *u);
    u->rate = rate;
    u->frames = frames;
    u->cue = 1.0f;
    now_ns = 1000000000;
    u->next = u->turn = now_ns;
    heard = NULL;
}
static double drifts;
static unsigned long drift_n;
static void unit_block(struct unit *u) {
    static float l[4096], r[4096], l0[4096], r0[4096];
    for (unsigned i = 0; i < u->frames; i++) {
        l0[i] = l[i] = u->dj * (float)sin(0.031 * (double)(u->blocks * u->frames + i));
        r0[i] = r[i] = -l[i];
    }
    uint32_t before = s.mod[0].tail;
    ms_mix(&s, l, r, u->frames, u->rate, u->cue, u->rest);
    u->played += s.mod[0].tail - before;
    drifts += s.mod[0].drift;
    drift_n++;
    if (heard) heard(u, l, r, l0, r0);
    u->blocks++;
    u->next += (uint64_t)llround(1e9 * u->frames / u->rate / (1.0 + u->ppm * 1e-6));
}
static void unit_turn(struct unit *u) {
    if (now_ns >= u->look) {
        ms_allow(&s, list, strlen(list));
        for (int i = 0; i < MS_MODS; i++) if (s.mod[i].id[0] && s.mod[i].listed) ms_open(&s.mod[i], dir);
        u->look = now_ns + MS_LOOK_MS * 1000000ull;
    }
    u->turn = now_ns + (uint64_t)ms_turn(&s, now_ns, u->fds, &u->count) * 1000000ull;
}
/* Time goes on until `end`. mod(): the Mod has something to do; it returns when it wants to be asked again. */
static void run(struct unit *u, double seconds, uint64_t (*mod)(struct unit *u, uint64_t now), uint64_t *mod_next) {
    const uint64_t end = now_ns + (uint64_t)(seconds * 1e9);
    uint64_t at_once = now_ns;
    if (!mod_next) mod_next = &at_once;
    if (*mod_next < now_ns) *mod_next = now_ns;
    while (now_ns < end) {
        uint64_t t = u->next < u->turn ? u->next : u->turn;
        if (mod && *mod_next < t) t = *mod_next;
        now_ns = t;
        if (mod && t == *mod_next) {
            const uint64_t was = u->wrote;
            *mod_next = mod(u, now_ns);
            if (u->wrote != was && u->count) unit_turn(u); /* poll() returns */
        }
        if (now_ns >= u->next) unit_block(u);
        if (now_ns >= u->turn) unit_turn(u);
        int bytes = 0;
        if (s.mod[0].fd >= 0) ioctl(s.mod[0].fd, FIONREAD, &bytes);
        const double between = (bytes / 4 + (double)s.mod[0].have - s.mod[0].at) / 48.0 + 1000.0 * (s.mod[0].head - s.mod[0].tail) / u->rate;
        if (between > u->most) u->most = between;
    }
}

/* ---- Mods ---- */
static int fd = -1;
/* Writes as fast as it may: a player that knows no clock. */
static uint64_t greedy(struct unit *u, uint64_t now) {
    int16_t v[256][2];
    for (;;) {
        for (int i = 0; i < 256; i++) for (int c = 0; c < 2; c++) v[i][c] = tone(u->wrote + (uint64_t)i, c);
        if (write(fd, v, sizeof v) != (ssize_t)sizeof v) return now + 1000000; /* at the next room */
        u->wrote += 256;
    }
}
static uint64_t quiet_one(struct unit *u, uint64_t now) { /* the same, and there is nothing in it */
    static const int16_t v[256][2];
    while (write(fd, v, sizeof v) == (ssize_t)sizeof v) u->wrote += 256;
    return now + 1000000;
}
/* Sends a live sound: `live_ms` at a time, on its own clock, each up to live_late ms too late. */
static double live_ms = 20, live_ppm, live_late;
static uint64_t live_start, live_n, live_lost;
static uint64_t live(struct unit *u, uint64_t now) {
    static int16_t v[9600][2];
    const int n = (int)(48 * live_ms);
    if (!live_n) live_start = now;
    for (int i = 0; i < n; i++) for (int c = 0; c < 2; c++) v[i][c] = tone(u->wrote + (uint64_t)i, c);
    for (int at = 0; at < n * 4;) { /* 1 KB at a time, so that nothing of it is refused in part */
        const int k = n * 4 - at < 1024 ? n * 4 - at : 1024;
        if (write(fd, (char *)v + at, (size_t)k) != k) { live_lost++; break; }
        at += k;
        u->wrote += (uint64_t)k / 4;
    }
    live_n++;
    return live_start + (uint64_t)(1e6 * live_ms * (double)live_n / (1.0 + live_ppm * 1e-6)) + (uint64_t)(1e6 * live_late * (rand() / (double)RAND_MAX));
}

/* ---- ears ---- */
/* A steady tone goes on as a tone does: y[n] = 2 cos(w) y[n-1] - y[n-2]. What does not is a click. */
static struct { double worst, peak; float a, b; unsigned long n; uint64_t skip; unsigned long clicks; int untouched; double square; float last; } ear;
static void ear_new(void) { memset(&ear, 0, sizeof ear); ear.untouched = 1; }
static void ear_tone(struct unit *u, const float *l, const float *r, const float *l0, const float *r0) {
    const double k = 2.0 * cos(2.0 * M_PI * tone_hz / u->rate);
    for (unsigned i = 0; i < u->frames; i++) {
        if (memcmp(&l[i], &l0[i], 4) || memcmp(&r[i], &r0[i], 4)) ear.untouched = 0;
        const double y = l[i], e = fabs(y - k * ear.a + ear.b);
        if (ear.n >= ear.skip + 2) {
            if (e > ear.worst) ear.worst = e;
            if (e > 0.002 * tone_level) ear.clicks++;
        }
        if (fabs(y) > ear.peak) ear.peak = fabs(y);
        if (fabs((double)r[i]) > ear.peak) ear.peak = fabs((double)r[i]);
        ear.square += y * y;
        ear.b = ear.a;
        ear.a = l[i];
        ear.n++;
        ear.last = l[i];
    }
}

static void one_mod(const char *id, int level) {
    snprintf(list, sizeof list, "%d %s\n", level, id);
    pipe_of(id);
}
static void starts(struct unit *u, const char *id) { /* the reader has opened the pipe, then the Mod does */
    run(u, 0.5, NULL, NULL);
    if (fd >= 0) close(fd);
    fd = mod_opens(id);
    assert(fd >= 0);
}

static void rates(void) {
    static const unsigned rate[] = {44100, 48000, 96000}, frames[] = {256, 225, 512};
    for (int i = 0; i < 3; i++) {
        struct unit u;
        unit_new(&u, rate[i], frames[i]);
        one_mod("player", 10);
        starts(&u, "player");
        ear_new();
        heard = ear_tone;
        run(&u, 0.2, greedy, NULL);
        const double first = ear.peak;
        ear_new();
        run(&u, 20.0, greedy, NULL);
        const double level = sqrt(2.0 * ear.square / (double)ear.n) / tone_level;
        CHECK(first > 0 && !ear.clicks && !s.mod[0].starved && fabs(level - 1.0) < 0.002, "%u Hz: a Mod that writes as fast as it may plays without a click (%lu, worst %.6f), at its level (%.4f)", rate[i], ear.clicks, ear.worst, level);
        CHECK(u.most < 90.0 && u.most > 20.0, "%u Hz: at most %.1f ms from the Mod to the output", rate[i], u.most);
        CHECK(fabs((double)u.wrote / 48000.0 - 20.2) < 0.15, "%u Hz: and it may write as much as is played (%.2f s in 20.2 s)", rate[i], (double)u.wrote / 48000.0);
        run(&u, 0.3, NULL, NULL);
    }
}

static uint64_t bits_at;
static unsigned long bits_wrong;
static int bits_on;
static void ear_bits(struct unit *u, const float *l, const float *r, const float *l0, const float *r0) {
    (void)l0; (void)r0;
    for (unsigned i = 0; i < u->frames; i++) {
        if (!bits_on) { /* find the place: the tones have no two frames alike within 48 */
            continue;
        }
        const float a = (float)tone(bits_at, 0) / 32768.0f, b = (float)tone(bits_at, 1) / 32768.0f;
        bits_wrong += l[i] != a || r[i] != b;
        bits_at++;
    }
}
static void same_bits(void) {
    struct unit u;
    unit_new(&u, 48000, 225);
    one_mod("player", 10);
    starts(&u, "player");
    run(&u, 1.0, greedy, NULL);
    /* the ring holds frame number tail of the Mod's sound next, less the filter's silence in front (one frame is the filter's centre) */
    bits_at = 0;
    bits_wrong = 0;
    struct ms_mod *m = &s.mod[0];
    const float next[2] = {m->ring[0][m->tail & (MS_RING - 1)], m->ring[1][m->tail & (MS_RING - 1)]};
    for (uint64_t k = u.played > 64 ? u.played - 64 : 0; k < u.played + 64; k++)
        if ((float)tone(k, 0) / 32768.0f == next[0] && (float)tone(k, 1) / 32768.0f == next[1]) { bits_at = k; bits_on = 1; }
    heard = ear_bits;
    run(&u, 5.0, greedy, NULL);
    CHECK(bits_on && bits_at > 200000 && !bits_wrong, "48 kHz: every frame comes out as it was written, to the bit (%lu frames differ)", bits_wrong);
    bits_on = 0;
}

enum { CLOCKS = 4 };
static void clocks(double seconds, unsigned from, unsigned to) {
    static const struct { double ppm, ms, late; unsigned rate, frames; } c[CLOCKS] = {{200, 20, 0, 44100, 256}, {-200, 20, 4, 44100, 512}, {100, 10, 10, 48000, 225}, {-300, 5, 14, 96000, 512}};
    for (unsigned i = from; i < to; i++) {
        struct unit u;
        uint64_t next = 0;
        unit_new(&u, c[i].rate, c[i].frames);
        one_mod("radio", 10);
        starts(&u, "radio");
        live_ms = c[i].ms;
        live_ppm = c[i].ppm;
        live_late = c[i].late;
        live_n = live_lost = 0;
        run(&u, 1.0, live, &next);
        ear_new();
        heard = ear_tone;
        run(&u, seconds / 3, live, &next);
        drifts = 0;
        drift_n = 0;
        run(&u, seconds * 2 / 3, live, &next);
        CHECK(!ear.clicks && !s.mod[0].starved && !live_lost, "%u Hz, a live sound whose clock is %+.0f ppm beside the unit's, %.0f ms at a time and up to %.0f ms late, for %.0f s: no click (%lu), never dry (%u), nothing refused (%lu)",
              c[i].rate, c[i].ppm, c[i].ms, c[i].late, seconds, ear.clicks, s.mod[0].starved, (unsigned long)live_lost);
        CHECK(fabs(drifts / (double)drift_n - c[i].ppm * 1e-6) < 60e-6 && u.most < 90.0, "  followed at %+.0f ppm on the average; at most %.1f ms behind the Mod", drifts / (double)drift_n * 1e6, u.most);
    }
}

static void ends(void) {
    struct unit u;
    unit_new(&u, 44100, 256);
    one_mod("player", 10);
    starts(&u, "player");
    u.dj = 0.3f;
    heard = ear_tone;
    ear_new();
    run(&u, 1.0, NULL, NULL);
    CHECK(ear.untouched && MS_GET(s.quiet), "a Mod that has the pipe open and writes nothing: the pair stays as it is, to the bit");
    u.dj = 0;
    run(&u, 1.0, greedy, NULL);
    ear_new();
    run(&u, 0.5, NULL, NULL); /* it hangs */
    /* the fade of 5 ms turns a tone of 0.25 off: its steps may be a little larger than the tone's, never a jump */
    CHECK(ear.worst < 0.02 * tone_level && ear.last == 0.0f && s.mod[0].starved == 1, "a Mod that hangs: a fade, then silence (largest step beside the tone %.5f)", ear.worst);
    u.dj = 0.3f;
    ear_new();
    run(&u, 1.0, NULL, NULL);
    CHECK(ear.untouched, "and from then on the pair is untouched, to the bit");
    u.dj = 0;
    ear_new();
    run(&u, 1.0, greedy, NULL);
    CHECK(ear.worst < 0.02 * tone_level && ear.peak > 0.24, "it goes on: a fade again (%.5f)", ear.worst);
    close(fd); /* it dies */
    fd = -1;
    ear_new();
    run(&u, 0.5, NULL, NULL);
    CHECK(ear.worst < 0.02 * tone_level && ear.last == 0.0f, "a Mod that dies: a fade, then silence (%.5f)", ear.worst);

    /* a click of a button: 8 ms, less than a beginning takes */
    fd = mod_opens("player");
    int16_t v[384][2];
    for (int i = 0; i < 384; i++) v[i][0] = v[i][1] = (int16_t)(8000.0 * sin(M_PI * i / 384.0));
    ear_new();
    assert(write(fd, v, sizeof v) == (ssize_t)sizeof v);
    u.wrote += 384;
    run(&u, 0.5, NULL, NULL);
    CHECK(ear.peak > 0.18, "a sound of 8 ms is heard as well, the fade of 5 ms in it (%.3f of 0.244)", ear.peak);

    /* what the filter had of a sound that ended is not heard in front of the next one */
    static const double pause[] = {0.1, 0.13, 0.2, 0.5, 2.0};
    double left = 0;
    for (unsigned i = 0; i < sizeof pause / sizeof *pause; i++) {
        run(&u, 0.313 + 0.0077 * i, greedy, NULL);
        close(fd);
        fd = -1;
        run(&u, pause[i], NULL, NULL);
        fd = mod_opens("player");
        assert(fd >= 0);
        ear_new();
        run(&u, 0.4, quiet_one, NULL);
        left = fmax(left, ear.peak);
    }
    CHECK(left == 0.0, "a Mod that begins with silence after another one's sound: silence (%.5f)", left);
}

static void loudness(void) {
    struct unit u;
    unit_new(&u, 44100, 256);
    one_mod("noise", 10);
    starts(&u, "noise");
    u.dj = 0.95f;
    heard = ear_tone;
    int16_t v[256][2];
    ear_new();
    double square = 0, most = 0;
    unsigned long n = 0;
    for (int k = 0; k < 4000; k++) {
        for (int i = 0; i < 256; i++) for (int c = 0; c < 2; c++) v[i][c] = rand() & 1 ? 32767 : -32768;
        (void)!write(fd, v, sizeof v);
        run(&u, 0.002, NULL, NULL);
        if (k == 1000) {
            u.dj = 0;
            run(&u, 0.05, NULL, NULL);
            most = ear.peak;
            ear_new();
        }
        if (k > 1500) { square = ear.square; n = ear.n; }
    }
    CHECK(most <= (double)SC_LIM_CEIL, "square noise at full level on top of the DJ's own cue at full: never over the ceiling (%.4f)", most);
    CHECK(sqrt(square / (double)n) < 0.44, "and alone it is no louder than a loud song (%.3f of full scale, square noise is 1)", sqrt(square / (double)n));
    ear_new();
    u.dj = 0.6f;
    run(&u, 1.0, NULL, NULL);
    ear_new();
    run(&u, 1.0, NULL, NULL);
    CHECK(ear.untouched, "once it has ended the DJ's cue is untouched again, to the bit");

    /* the knob: the cue's own gain, block by block */
    u.dj = 0;
    tone_level = 0.25;
    u.cue = 0.1f;
    run(&u, 1.0, greedy, NULL);
    ear_new();
    run(&u, 1.0, greedy, NULL);
    CHECK(fabs(ear.peak - 0.025) < 0.0005, "the headphone knob at a tenth: a tenth (%.4f)", ear.peak);
    u.cue = 0.0f;
    run(&u, 0.1, greedy, NULL);
    ear_new();
    run(&u, 0.5, greedy, NULL);
    CHECK(ear.peak == 0.0, "the knob at zero: nothing");
    u.cue = (float)NAN;
    run(&u, 0.1, greedy, NULL);
    ear_new();
    run(&u, 0.1, greedy, NULL);
    CHECK(ear.peak == 0.0, "a knob that is no number: nothing");
    u.cue = 1.0f;
    static const float want[] = {0, 0.0112f, 0.25f};
    static const int level[] = {0, 1, 10};
    for (int i = 1; i < 3; i++) {
        snprintf(list, sizeof list, "%d noise\n", level[i]);
        ear_new();
        run(&u, 1.0, greedy, NULL);
        const double turn = ear.worst;
        ear_new();
        run(&u, 0.5, greedy, NULL);
        CHECK(fabs(ear.peak - (double)want[i]) < 0.002 * 0.25 && turn < 0.02 * tone_level, "level %d: %.4f, and no click in the change (%.5f)", level[i], ear.peak, turn);
    }
}

static void rests(void) {
    struct unit u;
    unit_new(&u, 44100, 256);
    one_mod("player", 10);
    starts(&u, "player");
    u.dj = 0.3f;
    run(&u, 1.0, greedy, NULL);
    u.rest = 1;
    run(&u, 0.2, greedy, NULL);
    heard = ear_tone;
    ear_new();
    const uint64_t before = u.wrote;
    run(&u, 2.0, greedy, NULL);
    CHECK(ear.untouched && MS_GET(s.quiet), "while it has to rest the pair is untouched, to the bit");
    CHECK(fabs((double)(u.wrote - before) / 48000.0 - 2.0) < 0.05, "and time goes on for the Mod (%.2f s in 2 s)", (double)(u.wrote - before) / 48000.0);
    u.rest = 0;
    u.dj = 0;
    ear_new();
    run(&u, 1.0, greedy, NULL);
    CHECK(ear.peak > 0.24 && ear.worst < 0.02 * tone_level, "then it is heard again, with a fade (%.5f)", ear.worst);
    /* another rate: Engine has opened its output anew */
    u.rate = 48000;
    ear_new();
    run(&u, 0.2, greedy, NULL);
    ear_new();
    run(&u, 2.0, greedy, NULL);
    CHECK(!ear.clicks && ear.peak > 0.24, "the unit plays at another rate from now on: the same tone (%lu clicks)", ear.clicks);
}

static void switches(void) {
    struct unit u;
    unit_new(&u, 44100, 256);
    one_mod("player", 10);
    starts(&u, "player");
    heard = ear_tone;
    run(&u, 1.0, greedy, NULL);
    ear_new();
    list[0] = 0; /* the DJ switches it off */
    run(&u, 0.5, NULL, NULL);
    CHECK(ear.worst < 0.02 * tone_level && ear.last == 0.0f && s.mod[0].fd < 0 && ms_empty(&s), "switched off: a fade, silence, and nothing is left (%.5f)", ear.worst);
    signal(SIGPIPE, SIG_IGN);
    int16_t v[2] = {0, 0};
    CHECK(write(fd, v, 4) < 0 && errno == EPIPE, "the Mod is told: broken pipe");

    /* two Mods, then one of them is replaced by an update: another pipe in its place */
    snprintf(list, sizeof list, "10 a.1\n10 b-2\n");
    pipe_of("a.1");
    pipe_of("b-2");
    run(&u, 0.5, NULL, NULL);
    const int a = mod_opens("a.1"), b = mod_opens("b-2");
    CHECK(a >= 0 && b >= 0 && !strcmp(s.mod[0].id, "a.1") && !strcmp(s.mod[1].id, "b-2"), "two Mods at the same time");
    close(fd);
    fd = a;
    ear_new();
    run(&u, 0.5, greedy, NULL);
    CHECK(ear.peak > 0.24, "the first is heard");
    pipe_of("a.1");
    run(&u, 0.5, NULL, NULL);
    CHECK(write(a, v, 4) < 0 && errno == EPIPE, "its pipe was replaced: the old program is told");
    close(a);
    fd = mod_opens("a.1");
    ear_new();
    if (fd >= 0) run(&u, 0.5, greedy, NULL);
    CHECK(fd >= 0 && ear.peak > 0.24, "and the new one is heard");
    close(b);
    /* something that is no pipe */
    list[0] = 0;
    run(&u, 0.5, NULL, NULL);
    char p[300];
    snprintf(p, sizeof p, "%s/a.1/pipe", dir);
    unlink(p);
    FILE *f = fopen(p, "w");
    assert(f && !fclose(f));
    snprintf(list, sizeof list, "10 a.1\n");
    run(&u, 0.5, NULL, NULL);
    CHECK(s.mod[0].fd < 0, "a file in the place of the pipe is not opened");
    unlink(p);
    assert(!symlink("/dev/zero", p));
    run(&u, 0.5, NULL, NULL);
    CHECK(s.mod[0].fd < 0, "nor what a link leads to");
    unlink(p);
}

static void bytes(void) {
    struct unit u;
    unit_new(&u, 48000, 256);
    one_mod("odd", 10);
    starts(&u, "odd");
    char half[1001];
    memset(half, 0x55, sizeof half);
    assert(write(fd, half, 1001) == 1001);
    close(fd);
    run(&u, 0.3, NULL, NULL);
    fd = mod_opens("odd");
    u.wrote = 0;
    run(&u, 0.5, greedy, NULL);
    heard = ear_tone;
    ear_new();
    run(&u, 1.0, greedy, NULL);
    CHECK(!ear.clicks && ear.peak > 0.24, "after a Mod that ended in the middle of a frame the next one is heard as it is (%lu clicks)", ear.clicks);
    /* the pipe open twice, both writing: every write is whole frames, so it is a mixture of two sounds, and no louder than one */
    const int second = mod_opens("odd");
    ear_new();
    double most = 0;
    for (int k = 0; k < 1000; k++) {
        int16_t v[128][2];
        for (int i = 0; i < 128; i++) v[i][0] = v[i][1] = (int16_t)(k & 1 ? 8000 : -8000);
        (void)!write(second, v, sizeof v);
        run(&u, 0.002, greedy, NULL);
        most = ear.peak > most ? ear.peak : most;
    }
    CHECK(most < 0.31, "two programs in one pipe: no louder than one of them (%.3f)", most);
    close(second);
    run(&u, 0.5, greedy, NULL);
    ear_new();
    run(&u, 1.0, greedy, NULL);
    CHECK(!ear.clicks, "and when one is gone the other is heard as it is (%lu clicks)", ear.clicks);
}

static void lines(void) {
    static const struct { const char *text; int level; const char *id; } l[] = {
        {"1 web-browser", 1, "web-browser"}, {"10 a", 10, "a"}, {"5 A.b_c-9", 5, "A.b_c-9"},
        {"0 a", 0, NULL}, {"11 a", 0, NULL}, {"100 a", 0, NULL}, {"-1 a", 0, NULL}, {" 1 a", 0, NULL}, {"1  a", 0, NULL}, {"1 ", 0, NULL}, {"1", 0, NULL}, {"", 0, NULL},
        {"3 ../a", 0, NULL}, {"3 .list", 0, NULL}, {"3 a/b", 0, NULL}, {"3 a b", 0, NULL}, {"3 a\r", 0, NULL}, {"3 -a", 0, NULL},
        {"2 a123456789012345678901234567890123456789012345678901234567890123", 2, "a123456789012345678901234567890123456789012345678901234567890123"},
        {"2 a1234567890123456789012345678901234567890123456789012345678901234", 0, NULL},
    };
    int wrong = 0;
    for (unsigned i = 0; i < sizeof l / sizeof *l; i++) {
        char id[MS_ID + 1];
        int level = 0, got = ms_line(l[i].text, strlen(l[i].text), &level, id);
        if (got != (l[i].id != NULL) || (got && (level != l[i].level || strcmp(id, l[i].id)))) { printf("     \"%s\"\n", l[i].text); wrong++; }
    }
    CHECK(!wrong, "every line of the list is read as it is meant, or not at all");
    ms_init(&s);
    static const char many[] = "1 a\n2 b\n3 c\n4 d\n5 e\n6 f\n";
    ms_allow(&s, many, strlen(many));
    CHECK(!strcmp(s.mod[3].id, "d") && s.mod[3].listed, "more Mods than there is room for: the first %d", MS_MODS);
    ms_init(&s);
    ms_allow(&s, "1 a\n2 b", 7);
    CHECK(s.mod[0].listed && !s.mod[1].id[0], "a line without its end is not read yet");
}

int main(int argc, char **argv) {
    assert(mkdtemp(dir));
    srand(534);
    if (argc > 1 && !strcmp(argv[1], "hour")) {
        /* a process for each pair of clocks */
        pid_t child[CLOCKS];
        fflush(stdout);
        for (unsigned i = 0; i < CLOCKS; i++)
            if (!(child[i] = fork())) {
                snprintf(dir, sizeof dir, "/tmp/mod-sound-XXXXXX");
                assert(mkdtemp(dir));
                clocks(argc > 2 ? atof(argv[2]) : 3600, i, i + 1);
                fflush(stdout);
                char cmd[100];
                snprintf(cmd, sizeof cmd, "rm -rf %s", dir);
                _exit(system(cmd) || failed);
            }
        for (unsigned i = 0; i < CLOCKS; i++) {
            int status = 1;
            assert(child[i] > 0 && waitpid(child[i], &status, 0) == child[i]);
            failed += status != 0;
        }
    } else {
        rates();
        same_bits();
        clocks(60, 0, CLOCKS);
        ends();
        loudness();
        rests();
        switches();
        bytes();
        lines();
    }
    char cmd[100];
    snprintf(cmd, sizeof cmd, "rm -rf %s", dir);
    if (system(cmd)) return 1;
    puts(failed ? "FAILED" : "PASS");
    return failed != 0;
}
