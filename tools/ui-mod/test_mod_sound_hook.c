/* #534 the sound of a Mod in the hook: on every model into the headphone pair and into nothing else, with the reader's thread and a real pipe.
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_mod_sound_hook.c -ldl -lpthread -lm -o /tmp/t && /tmp/t */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
/* A computer that has no room for another thread. Not with a memory limit: where 32-bit programs are emulated (qemu, GitHub's newer ARM machines) the
 * emulator leaves that limit away, and the thread starts all the same. */
#define _GNU_SOURCE /* as the hook says it, before the first header */
#include <errno.h>
#include <pthread.h>
static int no_thread;
#define pthread_create(...) (no_thread ? EAGAIN : (pthread_create)(__VA_ARGS__))
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>

#define N 225
#define RATE 48000
static int failed;
static char failures[32][240]; /* said once more at the end: a runner may show the last lines only */
#define CHECK(ok, ...) do { \
    int good_ = (ok); \
    char line_[240]; \
    snprintf(line_, sizeof line_, __VA_ARGS__); \
    printf("%s: %s\n", good_ ? "ok" : "FAIL", line_); \
    if (!good_ && failed < 32) memcpy(failures[failed], line_, sizeof line_); \
    failed += !good_; \
} while (0)

static char dir[] = "/tmp/mod-sound-hook-XXXXXX";
static void put_file(const char *name, const char *text) {
    char p[300], t[320];
    snprintf(p, sizeof p, "%s/%s", dir, name);
    snprintf(t, sizeof t, "%s.new", p);
    FILE *f = fopen(t, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f) && !rename(t, p));
}
static void board(const char *code) {
    static char path[300], conf[300];
    static long stamp = 1700000000;
    snprintf(path, sizeof path, "%s/board", dir);
    snprintf(conf, sizeof conf, "%s/settings.conf", dir);
    put_file("board", code);
    put_file("settings.conf", "lang=en\n");
    struct timespec t[2] = {{stamp, 0}, {stamp, 0}};
    stamp += 5;
    assert(!utimensat(AT_FDCWD, conf, t, 0));
    product_code_path = path;
    four_deck_settings = conf;
    lim_poll_once();
}

/* The song of the decks: every channel another one. The Mod: a tone of a quarter of full scale. */
static unsigned at;
static float dj = 0.3f;
static float song(unsigned i, int ch) { return dj * (1.0f - 0.05f * (float)ch) * sinf(6.2831853f * (200.0f + 10.0f * (float)ch) * (float)(i % RATE) / RATE); }
static uint32_t fake_master(void *h, void *c, int ni, const float *const *in, int no, float *const *out, int frames) {
    (void)h; (void)c; (void)ni; (void)in;
    for (int i = 0; i < frames; i++, at++) for (int ch = 0; ch < no; ch++) out[ch][i] = song(at, ch);
    return (uint32_t)no;
}
static float buf[8][N];
static int channels = 8, alias = -1;
static int host; /* the callback's host object */
static void block(void) {
    float *out[8];
    for (int i = 0; i < 8; i++) out[i] = buf[i];
    if (alias >= 0) out[alias] = buf[alias ^ 2];
    bt_key = &host;
    bt_render = RATE; /* what is measured on a unit. Not here: how fast this machine goes through the blocks says nothing about a sample rate */
    bt_m_ns = bt_last_ns = 0;
    bt_unknown = 0;
    assert(hook_master_output(&host, NULL, 0, NULL, channels, out, N) == (uint32_t)channels);
}

struct heard { int touched[8]; float extra; }; /* channels that are not the song to the bit; the loudest that was added to the headphones */
static struct heard hear(int blocks, int pair) {
    struct heard h = {.extra = 0};
    for (int b = 0; b < blocks; b++) {
        const unsigned from = at;
        block();
        for (int i = 0; i < N; i++)
            for (int c = 0; c < channels; c++) {
                const float x = song(from + (unsigned)i, c);
                if (buf[c][i] != x) h.touched[c] = 1;
                if (c / 2 == pair) h.extra = fmaxf(h.extra, fabsf(buf[c][i] - x));
            }
        usleep(b % 4 ? 4000 : 4700); /* as fast as a unit */
    }
    return h;
}
/* Blocks until `done` is so, ten seconds at the most: how many a thread of its own takes depends on the machine. */
#define UNTIL(done) ({ int so_ = 0; for (int b_ = 0; b_ < 2200 && !(so_ = (done)); b_++) { block(); usleep(4500); } so_; })
static int sounds(void) { return mod_sound && MS_GET(mod_sound->mod[0].playing); }
static int rests(void) { return !mod_sound || MS_GET(mod_sound->quiet); }
/* The loudest in the headphones, looked for until `want` is there; the other channels as in hear(). */
static struct heard hear_until(float want, int pair) {
    struct heard all = {.extra = 0};
    for (int k = 0; k < 500; k++) {
        const struct heard h = hear(k ? 4 : 20, pair);
        for (int c = 0; c < 8; c++) all.touched[c] |= h.touched[c];
        all.extra = fmaxf(all.extra, h.extra);
        if (all.extra >= want) break;
    }
    return all;
}
static int only(const struct heard *h, int pair) { /* -1: nothing at all */
    for (int c = 0; c < channels; c++) if (h->touched[c] && c / 2 != pair) return 0;
    return 1;
}

/* Engine's headphone object, as its constructor leaves it (mod_sound_register) */
static const uintptr_t a_vtable = 0x1234;
static _Alignas(8) char control[0x400], volume[0x200], fader[0x100];
static void *plain_constructor(void *self, void *a, void *b, void *c) {
    assert(a == (void *)1 && b == (void *)2 && c == (void *)3);
    const char *v = volume, *f = fader;
    memcpy((char *)self + CUE_CONTROL_VOLUME, &v, sizeof v);
    memcpy(volume + CUE_VOLUME_FADER, &f, sizeof f);
    return self;
}
static void knob(float gain) {
    const float now = gain * 4.0f;
    memcpy(fader + CUE_FADER_NOW, &now, sizeof now);
}
static void fader_is(uintptr_t vtable, float extra) {
    memcpy(fader, &vtable, sizeof vtable);
    memcpy(fader + CUE_FADER_EXTRA, &extra, sizeof extra);
}

/* A Bluetooth speaker plays: the loudest of what `pair` sends it in 40 blocks, once the filters have come in. */
static void no_sender(void *self, const float *const *in, int frames) { (void)self; (void)in; (void)frames; }
static float bluetooth(int pair) {
    float loud = 0;
    UNTIL(sounds()); /* silence proves something only while the Mod is heard */
    __atomic_store_n(&stream_rate, 48000u, __ATOMIC_RELAXED);
    __atomic_store_n(&bt_out_pair, pair, __ATOMIC_RELAXED);
    bt_send_orig = no_sender;
    int sent = 0;
    float phones = 0;
    for (int b = 0; b < 60 || (b < 2200 && phones < 0.3f); b++) {
        __atomic_fetch_add(&bt_encodes, 1, __ATOMIC_RELAXED); /* the encoder runs */
        block();
        for (int i = 0; b >= 20 && i < bt_pend; i++, sent++) loud = fmaxf(loud, fmaxf(fabsf(bt_buf[0][i]), fabsf(bt_buf[1][i])));
        bt_pend = 0; /* the sender took them */
        for (int i = 0; b >= 20 && i < N; i++) phones = fmaxf(phones, fabsf(buf[4][i]));
        usleep(4500);
    }
    bt_send_orig = NULL;
    __atomic_store_n(&bt_out_pair, 0, __ATOMIC_RELAXED);
    return sent > 30 * N ? loud : -1.0f;
}

static int mod_fd = -1, mod_stop;
static void *mod_program(void *arg) { /* writes as fast as it may, until it is told that nobody listens */
    (void)arg;
    unsigned n = 0;
    int16_t v[256][2];
    while (!__atomic_load_n(&mod_stop, __ATOMIC_ACQUIRE)) {
        for (int i = 0; i < 256; i++, n++) v[i][0] = v[i][1] = (int16_t)(8192.0f * sinf(6.2831853f * 1000.0f * (float)(n % 48) / 48000.0f));
        if (write(mod_fd, v, sizeof v) < 0) break;
    }
    close(mod_fd);
    return NULL;
}
static int threads_named(const char *name) {
    int n = 0;
    DIR *d = opendir("/proc/self/task");
    for (struct dirent *e; d && (e = readdir(d));) {
        char p[300], comm[32] = "";
        snprintf(p, sizeof p, "/proc/self/task/%s/comm", e->d_name);
        FILE *f = fopen(p, "r");
        if (f) { if (fgets(comm, sizeof comm, f)) n += !strncmp(comm, name, strlen(name)); fclose(f); }
    }
    if (d) closedir(d);
    return n;
}

int main(void) {
    assert(mkdtemp(dir));
    signal(SIGPIPE, SIG_IGN);
    mod_sound_dir = dir;
    dsp_originals[DSP_MASTER] = (void *)fake_master;
    master_rate = RATE;
    char p[300];
    snprintf(p, sizeof p, "%s/player", dir);
    assert(!mkdir(p, 0700));
    snprintf(p, sizeof p, "%s/player/pipe", dir);
    assert(!mkfifo(p, 0600));

    /* the constructor of Engine's headphone object goes on as it is, and the fader in it is found */
    cue_volume_vtable = a_vtable;
    cue_control_original = plain_constructor;
    fader_is(0x4321, 4.0f);
    assert(hook_cue_control(control, (void *)1, (void *)2, (void *)3) == control);
    CHECK(!cue_volume, "another object where the volume should be: not taken");
    fader_is(a_vtable, 1.0f);
    hook_cue_control(control, (void *)1, (void *)2, (void *)3);
    CHECK(!cue_volume, "a volume that is not Engine's: not taken");
    fader_is(a_vtable, 4.0f);
    knob(1.0f);
    hook_cue_control(control, (void *)1, (void *)2, (void *)3);
    CHECK(cue_volume == fader, "Engine's own headphone volume is found");

    static const struct { const char *code; int pair, outputs; float full; } boards[] = {
        {"JP11", 1, 8, 1.603f}, {"JP11S", 1, 8, 1.603f}, {"JC16", 1, 8, 0.4007f}, {"NH08", 1, 4, 1.603f}, {"NH08S", 1, 4, 1.603f}, {"NH10", 1, 8, 1.603f},
        {"JP20", 2, 8, 1.445f}, {"JP21", 2, 8, 1.445f}, {"JP24", 1, 8, 1.603f}, {"RMZ2", 1, 8, 1.4143f}, {"JC11", 2, 8, 0.1811f}, {"JC11S", 2, 8, 0.1811f},
        {"JP07", 0, 4, 0}, {"JP08", 0, 4, 0}, {"JP13", 0, 4, 0}, {"JP14", 0, 4, 0}, {"XX99", 0, 8, 0}, {"", 0, 8, 0},
    };
    /* nobody is allowed: nothing is there */
    board("JP21");
    struct heard h = hear(40, 2);
    CHECK(only(&h, -1) && !mod_sound && !mod_sound_memory && !threads_named("enginex-modsnd"), "no Mod is allowed: every output to the bit, no reader, no memory");

    /* a thread that cannot be started is tried again */
    static struct ms_sound memory;
    ms_init(&memory);
    mod_sound_memory = &memory;
    board("JP21");
    put_file(".list", "10 player\n");
    no_thread = 1;
    mod_sound_poll();
    const int refused = !threads_named("enginex-modsnd") && !mod_sound;
    no_thread = 0;
    mod_sound_poll();
    CHECK(refused && UNTIL(threads_named("enginex-modsnd") == 1), "a reader that could not be started is there a second later");
    put_file(".list", "");
    CHECK(UNTIL(!threads_named("enginex-modsnd") && !mod_sound), "and ends when nobody is allowed any more");
    mod_sound_memory = NULL;

    for (unsigned i = 0; i < sizeof boards / sizeof *boards; i++) {
        put_file(".list", "");
        board(boards[i].code);
        channels = boards[i].outputs;
        put_file(".list", "10 player\n");
        lim_poll_once(); /* once a second on a unit */
        if (boards[i].pair) UNTIL((mod_fd = open(p, O_WRONLY | O_NONBLOCK)) >= 0); /* somebody reads */
        else hear(60, 0), errno = 0, mod_fd = open(p, O_WRONLY | O_NONBLOCK);
        const int why = errno;
        const int there = threads_named("enginex-modsnd");
        if (!boards[i].pair) {
            h = hear(20, 0);
            CHECK(!there && mod_fd < 0 && why == ENXIO && only(&h, -1), "%s: no headphones, nobody listens, every output to the bit", *boards[i].code ? boards[i].code : "no board code");
            continue;
        }
        assert(mod_fd >= 0);
        fcntl(mod_fd, F_SETFL, 0);
        pthread_t t;
        mod_stop = 0;
        dj = 0.3f;
        pthread_create(&t, NULL, mod_program, NULL);
        UNTIL(sounds());
        dj = 0.0f; /* the decks are silent: what is in the headphones is the Mod */
        block();
        const float want = 0.25f * boards[i].full;
        h = hear_until(0.99f * want, boards[i].pair);
        const int level = fabsf(h.extra - want) < 0.01f * want;
        dj = 0.3f;
        block();
        UNTIL(sounds());
        const struct heard song_on = hear(20, boards[i].pair);
        CHECK(there == 1 && level && only(&h, boards[i].pair) && only(&song_on, boards[i].pair) && song_on.touched[boards[i].pair * 2],
              "%s: heard in pair %d (%.4f, a song in the cue: %.4f), the others to the bit", boards[i].code, boards[i].pair, (double)h.extra, (double)want);
        if (i == 7) { /* SC LIVE 4: the rest of it once */
            const int pair = 2;
            /* what others listen to does not have it: Live Stream, the tap for a USB mixer */
            static float tap_l[SC_TAP_FRAMES], tap_r[SC_TAP_FRAMES];
            static struct sc_tap4_shm four;
            live_tap.l = tap_l;
            live_tap.r = tap_r;
            live_tap.on = 1;
            four.armed = 1;
            live_tap4 = &four;
            int same = 1;
            const uint32_t head = live_tap.head, pos = four.write_pos;
            const unsigned from = at;
            for (int b = 0; b < 40; b++) { block(); usleep(4500); }
            for (unsigned k = 0; k < 40 * N; k++) {
                same &= tap_l[(head + k) % SC_TAP_FRAMES] == song(from + k, 0) && tap_r[(head + k) % SC_TAP_FRAMES] == song(from + k, 1);
                if (k >= 40 * N - SC_TAP4_FRAMES) for (int c = 0; c < 4; c++) same &= four.samples[((pos + k) % SC_TAP4_FRAMES) * SC_TAP4_CHANS + (unsigned)c] == song(from + k, c);
            }
            CHECK(same, "Live Stream and the tap for a USB mixer: the decks' sound to the bit");
            live_tap.on = 0;
            live_tap4 = NULL;

            /* the headphone pair is one of the four of that tap on eight models */
            board("JP11");
            hear_until(0.2f, 1);
            live_tap4 = &four;
            const uint32_t pos2 = four.write_pos;
            const unsigned from2 = at;
            float heard = 0;
            for (int b = 0; b < 18; b++) { const unsigned f0 = at; block(); for (int k = 0; k < N; k++) heard = fmaxf(heard, fabsf(buf[2][k] - song(f0 + (unsigned)k, 2))); usleep(4500); }
            same = 1;
            for (unsigned k = 18 * N - SC_TAP4_FRAMES + SC_TAP4_FRAMES / 2; k < 18 * N; k++) for (int c = 0; c < 4; c++) same &= four.samples[((pos2 + k) % SC_TAP4_FRAMES) * SC_TAP4_CHANS + (unsigned)c] == song(from2 + k, c);
            live_tap4 = NULL;
            CHECK(same && heard > 0.2f, "PRIME GO: that tap has the headphone pair without the Mod (%.3f in the headphones)", (double)heard);
            board("JP21");
            hear_until(0.2f, pair);

            /* the knob is Engine's own volume, and an object that is not that any more silences the Mod */
            dj = 0.0f;
            knob(0.1f);
            hear(4, pair);
            h = hear_until(0.0985f * want, pair);
            CHECK(fabsf(h.extra - 0.1f * want) < 0.002f * want, "the knob at a tenth: a tenth (%.4f)", (double)h.extra);
            knob(1.0f);
            hear(4, pair);

            /* a Bluetooth speaker plays one pair: Main and Booth do not have the Mod, the headphones do */
            const float bt_main = bluetooth(0), bt_booth = bluetooth(1), bt_phones = bluetooth(pair);
            CHECK(bt_main == 0.0f && bt_booth == 0.0f && bt_phones > 0.9f * want && bt_phones < 1.1f * want,
                  "Bluetooth: with Main %.4f, with Booth %.4f, with the headphones %.4f of %.4f", (double)bt_main, (double)bt_booth, (double)bt_phones, (double)want);

            fader_is(0, 4.0f);
            hear(4, pair);
            h = hear(20, pair);
            CHECK(only(&h, -1), "the volume object is gone: nothing, rather than too loud");
            fader_is(a_vtable, 4.0f);
            knob(NAN);
            hear(4, pair);
            h = hear(20, pair);
            CHECK(only(&h, -1), "a gain that is no number: nothing");
            knob(1.0f);
            hear(4, pair);

            /* a PRIME 4 that hands CH3 over plays the pairs in other places */
            mi.armed = 1;
            UNTIL(rests());
            h = hear(20, pair);
            CHECK(only(&h, -1), "while the mixer hardware is asked for CH3 the Mod rests, to the bit");
            mi.armed = 0;
            hear(4, pair);
            h = hear_until(0.9f * want, pair);
            CHECK(h.extra > 0.9f * want, "and is heard again after it");

            /* one buffer for two outputs, an output less */
            alias = 5; /* the right headphone channel writes into Zone's */
            hear(4, pair);
            float *out[8];
            for (int c = 0; c < 8; c++) out[c] = buf[c];
            out[5] = buf[7];
            memset(buf, 0, sizeof buf);
            hook_master_output(&host, NULL, 0, NULL, 8, out, N);
            int zero = 1;
            for (int c = 0; c < 8; c++) for (int k = 0; k < N; k++) zero &= buf[c][k] == 0.0f;
            alias = -1;
            CHECK(zero, "a buffer that another output has as well: nothing");
            channels = 4;
            hear(4, 1);
            h = hear(20, 1);
            CHECK(only(&h, -1), "an output without that pair: nothing");
            channels = 8;
            hear(8, pair);

            /* another host's callback */
            int other;
            bt_key = &host;
            for (int c = 0; c < 8; c++) out[c] = buf[c];
            hook_master_output(&other, NULL, 0, NULL, 8, out, N);
            zero = 1;
            for (int c = 0; c < 8; c++) for (int k = 0; k < N; k++) zero &= buf[c][k] == 0.0f;
            CHECK(zero, "a second output of Engine's: nothing");
            dj = 0.3f;
        }
        /* the DJ switches it off */
        put_file(".list", "");
        const int gone = UNTIL(!threads_named("enginex-modsnd") && !mod_sound);
        h = hear(20, boards[i].pair);
        mod_stop = 1;
        pthread_join(t, NULL);
        if (!gone || !only(&h, -1)) CHECK(0, "%s: switched off, and the reader %s, the headphones are %s", boards[i].code, gone ? "ended" : "is still there", only(&h, -1) ? "untouched" : "not as they were");
    }

    /* a feature that is switched off */
    hf_reload();
    char conf[300];
    snprintf(conf, sizeof conf, "%s/disable", dir);
    put_file("disable", "mod-sound\n");
    hf_path = conf;
    put_file(".list", "10 player\n");
    board("JP21");
    h = hear(20, 2);
    CHECK(!mod_sound && !threads_named("enginex-modsnd") && only(&h, -1), "mod-sound in hook-disable.conf: nobody listens");

    char cmd[100];
    snprintf(cmd, sizeof cmd, "rm -rf %s", dir);
    if (system(cmd)) return 1;
    for (int i = 0; i < failed && i < 32; i++) printf("FAIL: %s\n", failures[i]);
    puts(failed ? "FAILED" : "PASS");
    return failed != 0;
}
