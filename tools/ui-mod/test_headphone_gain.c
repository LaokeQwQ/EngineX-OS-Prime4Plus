/* #540 Headphone Gain in the hook: the headphone pair of the output by -10 to +10 dB, the limiter behind a boost, and nothing else touched.
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_headphone_gain.c -ldl -lpthread -lm -o /tmp/t && /tmp/t */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>

#define N 225
#define RATE 48000
static int failed;
#define CHECK(ok, what) do { int good_ = (ok); printf("%s: %s\n", good_ ? "ok" : "FAIL", what); failed += !good_; } while (0)

static void settings_of(const char *text, size_t length) {
    static char path[] = "/tmp/enginex-test-phones-conf";
    static long stamp = 1700000000;
    FILE *f = fopen(path, "w");
    assert(f && fwrite(text, 1, length, f) == length && !fclose(f));
    struct timespec t[2] = {{stamp, 0}, {stamp, 0}};
    stamp += 5;
    assert(!utimensat(AT_FDCWD, path, t, 0));
    four_deck_settings = path;
    lim_poll_once();
}
static void settings(const char *text) { settings_of(text, strlen(text)); }
static void board(const char *code) {
    static char path[] = "/tmp/enginex-test-phones-board";
    FILE *f = fopen(path, "w");
    assert(f && fputs(code, f) >= 0 && !fclose(f));
    product_code_path = path;
}

/* A song: a kick every 25,000 frames over a tone, each pair at its own level, so that a pair which takes another's place shows. */
static float level = 0.25f;
static unsigned at;
static float song(unsigned i, int ch) {
    const unsigned kick = i % 25000;
    return level * (1.0f - 0.05f * (float)ch) * (0.4f * sinf(6.2831853f * 220.0f * (float)(i % RATE) / RATE) + (kick < 6000 ? 0.6f * sinf(6.2831853f * 55.0f * (float)kick / RATE) * (1.0f - (float)kick / 6000) : 0));
}
static uint32_t fake_master(void *h, void *c, int ni, const float *const *in, int no, float *const *out, int frames) {
    (void)h; (void)c; (void)ni; (void)in;
    for (int i = 0; i < frames; i++, at++) for (int ch = 0; ch < no; ch++) out[ch][i] = song(at, ch);
    return (uint32_t)no;
}
static float buf[8][N];
static int channels = 8;
static unsigned block(void) { /* returns where in the song it began */
    float *out[8];
    const unsigned from = at;
    for (int i = 0; i < 8; i++) out[i] = buf[i];
    assert(hook_master_output(NULL, NULL, 0, NULL, channels, out, N) == (uint32_t)channels);
    return from;
}
struct heard {
    int exact[8];             /* the channel is the song to the bit */
    float peak, most, least;  /* the headphone pair: its loudest sample, and the largest and smallest gain where the song is not near zero */
    float step;               /* the largest change of the gain from one sample to the next */
};
static struct heard hear(int blocks, int phones) {
    struct heard h = {.peak = 0, .most = 0, .least = 1e9f};
    float last = -1;
    for (int c = 0; c < 8; c++) h.exact[c] = 1;
    for (int b = 0; b < blocks; b++) {
        const unsigned from = block();
        for (int i = 0; i < N; i++) {
            for (int c = 0; c < channels; c++) if (buf[c][i] != song(from + (unsigned)i, c)) h.exact[c] = 0;
            const float x = song(from + (unsigned)i, phones * 2), y = buf[phones * 2][i];
            h.peak = fmaxf(h.peak, fmaxf(fabsf(y), fabsf(buf[phones * 2 + 1][i])));
            if (fabsf(x) < 0.02f * level) { last = -1; continue; }
            const float g = y / x;
            h.most = fmaxf(h.most, g);
            h.least = fminf(h.least, g);
            if (last >= 0) h.step = fmaxf(h.step, fabsf(g - last));
            last = g;
        }
    }
    return h;
}
static int all_exact(const struct heard *h) { int n = 0; for (int c = 0; c < channels; c++) n += h->exact[c]; return n == channels; }
static int others_exact(const struct heard *h, int phones) {
    int n = 0;
    for (int c = 0; c < channels; c++) n += c / 2 == phones || h->exact[c];
    return n == channels;
}
static int near(float a, float b) { return fabsf(a - b) < 0.0005f * b; }

int main(void) {
    dsp_originals[DSP_MASTER] = (void *)fake_master;
    master_rate = RATE;
    struct heard h;

    board("JP11\n");
    settings("lang=en\n");
    h = hear(400, 1);
    CHECK(all_exact(&h) && !hp_limit, "no setting: every output to the bit");
    settings("headphone_gain=0\n");
    h = hear(400, 1);
    CHECK(all_exact(&h) && !hp_limit, "0 dB: every output to the bit");

    static const struct { const char *text; float gain; } steps[] = {{"headphone_gain=6\n", 1.99526f}, {"headphone_gain=10\n", 3.16228f}, {"headphone_gain=1\n", 1.12202f},
        {"headphone_gain=-10\n", 0.316228f}, {"headphone_gain=-1\n", 0.891251f}, {"headphone_gain=-6 \r\n", 0.501187f},
        /* what the service does not take for a gain is 0 dB on both screens, so it is here: never louder than what the DJ reads */
        {"headphone_gain=99\n", 1.0f}, {"headphone_gain=11\n", 1.0f}, {"headphone_gain=-99\n", 1.0f}, {"headphone_gain=10dB\n", 1.0f}, {"headphone_gain=9.5\n", 1.0f}, {"headphone_gain=loud\n", 1.0f}, {"headphone_gain=\n", 1.0f}};
    level = 0.2f; /* +10 dB stays below the limiter's knee */
    for (unsigned i = 0; i < sizeof steps / sizeof *steps; i++) {
        settings(steps[i].text);
        h = hear(60, 1); /* the turn itself */
        const float turn = h.step;
        const int quiet = others_exact(&h, 1);
        h = hear(600, 1);
        char what[160];
        snprintf(what, sizeof what, "%.*s: x%.4f to x%.4f, the others to the bit, no jump in the turn (%.4f a sample)", (int)strcspn(steps[i].text, "\n"), steps[i].text, (double)h.least, (double)h.most, (double)turn);
        CHECK(near(h.most, steps[i].gain) && near(h.least, steps[i].gain) && quiet && others_exact(&h, 1) && turn < 0.01f, what);
    }

    /* every line settings.conf can have about it: what the service makes of it, and so both screens (headphone_gain_test.go reads the same list) */
    static const struct { const char *text; size_t length; int db; } lines[] = {
#define LINE(text, db) {text, sizeof text - 1, db},
#include "headphone_gain_lines.h"
#undef LINE
    };
    int wrong = 0;
    for (unsigned i = 0; i < sizeof lines / sizeof *lines; i++) {
        float gain;
        settings_of(lines[i].text, lines[i].length);
        memcpy(&gain, &hp_gain_bits, sizeof gain);
        if (near(gain, powf(10.0f, (float)lines[i].db / 20))) continue;
        printf("     %.*s: %+.1f dB, the screens say %+d dB\n", (int)strcspn(lines[i].text, "\n"), lines[i].text, 20 * log10((double)gain), lines[i].db);
        wrong++;
    }
    CHECK(!wrong, "every line of the list: the headphones do what both screens say");

    /* a file that is not there, or opens and cannot be read (a directory does that): quieter headphones stay quiet, and no boost outlives the file */
    static const char *const gone[] = {"/nonexistent/settings.conf", "/tmp"};
    for (int i = 0; i < 4; i++) {
        settings(i & 1 ? "headphone_gain=10\n" : "headphone_gain=-10\n");
        hear(60, 1);
        four_deck_settings = gone[i / 2];
        lim_poll_once();
        hear(60, 1);
        h = hear(300, 1);
        const float want = i & 1 ? 1.0f : 0.316228f;
        char what[120];
        snprintf(what, sizeof what, "settings.conf %s: %s", i / 2 ? "cannot be read" : "is not there", i & 1 ? "+10 dB ends" : "-10 dB stays");
        CHECK(near(h.most, want) && near(h.least, want), what);
    }
    settings("lang=en\n");
    hear(60, 1);
    h = hear(300, 1);
    CHECK(all_exact(&h), "a file without the setting: 0 dB again");

    /* a loud song: a boost ends in the limiter, also while it is taken back; the limiter of the other outputs stays off */
    level = 0.95f;
    settings("headphone_gain=10\n");
    h = hear(900, 1);
    CHECK(h.peak <= SC_LIM_CEIL && h.peak > 0.9f && others_exact(&h, 1) && !lim_enabled, "+10 dB on a loud song: never over the ceiling, the other outputs to the bit");
    settings("headphone_gain=0\n");
    h = hear(400, 1);
    CHECK(h.peak <= SC_LIM_CEIL && others_exact(&h, 1), "taken back on a loud song: the glide down stays under the ceiling");
    h = hear(600, 1);
    CHECK(all_exact(&h) && !hp_limit, "and at 0 dB every output is to the bit again");
    settings("headphone_gain=-6\n");
    hear(60, 1);
    h = hear(900, 1);
    CHECK(near(h.most, 0.501187f) && near(h.least, 0.501187f) && !hp_limit && master_lim[1].env == 0.0f, "-6 dB: quieter only, no limiter in the way");

    /* with the limiter and Auto-Gain on for everything, the gain comes before the limiter */
    settings("headphone_gain=10\nmaster_limiter=1\nauto_gain=1\n");
    h = hear(2000, 1);
    CHECK(h.peak <= SC_LIM_CEIL, "with Auto-Gain on as well: never over the ceiling");
    settings("headphone_gain=0\n");
    hear(4000, 1);
    level = 0.25f;

    /* models without headphones of Engine's own: nothing, whatever a copied file says */
    static const char *const none[] = {"JC11\n", "JC11S\n", "JP07\n", "JP08\n", "JP13\n", "JP14\n", "XX99\n", ""};
    for (unsigned i = 0; i < sizeof none / sizeof *none; i++) {
        board(none[i]);
        settings("headphone_gain=10\n");
        h = hear(100, 1);
        char what[80];
        snprintf(what, sizeof what, "%.*s: not touched", (int)strcspn(none[i], "\n"), *none[i] ? none[i] : "no board code");
        CHECK(all_exact(&h) && !hp_pair, what);
    }
    /* an output that has no such pair */
    board("JP11\n");
    settings("headphone_gain=10\n");
    channels = 2;
    h = hear(100, 0);
    CHECK(all_exact(&h), "an output of two channels: Main stays to the bit");
    channels = 8;
    puts(failed ? "FAILED" : "PASS");
    return failed != 0;
}
