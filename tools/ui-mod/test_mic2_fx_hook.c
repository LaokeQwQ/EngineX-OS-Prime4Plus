/* #493 in the hook: each microphone has its own Mic FX. Every output is compared bit for bit with the same effect (mic_fx.h) run
 * alone on the same input. Only the settings file, mic_fx_process and the effects' memory are used.
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_mic2_fx_hook.c -ldl -lpthread -lm -o /tmp/t && /tmp/t
 *   /tmp/t --dump FILE   writes what both microphones give Engine with no mic_fx_2 line, to compare two builds of the hook */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>

#define N 225
#define RATE 48000
#define SECOND (RATE / N)
static float samples[0x52][N], heard[4][N];

static void native(void *mixer, void *buffers) {
    float **io = buffers;
    (void)mixer;
    for (int i = 0; i < 4; i++) memcpy(heard[i], io[0x2c + i], sizeof heard[i]);
}
static void settings(const char *text) {
    static char path[] = "/tmp/enginex-test-mic2fx-conf";
    static long stamp = 1700000000;
    FILE *f = fopen(path, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f));
    struct timespec t[2] = {{stamp, 0}, {stamp, 0}};
    stamp += 5;
    assert(!utimensat(AT_FDCWD, path, t, 0));
    four_deck_settings = path;
    lim_poll_once();
}

/* A different noise on each microphone and side; the voice stops after `talk` blocks, so tails can be heard. */
static unsigned at_block, talk = 1u << 30;
static int quiet; /* nothing is said */
static float noise(unsigned ch, unsigned n) {
    unsigned x = (at_block * N + n) * 2654435761u + ch * 40503u + 12345u;
    x ^= x >> 13;
    x *= 1274126177u;
    x ^= x >> 16;
    return !quiet && at_block % talk < talk / 2 + 1 ? (float)(int)(x % 2001u - 1000u) / 4000.0f : 0.0f;
}
static void block(void) {
    static float *io[0x54];
    for (unsigned i = 0; i < 0x50; i++) io[i] = samples[i];
    for (unsigned ch = 0; ch < 4; ch++)
        for (unsigned n = 0; n < N; n++) samples[0x2c + ch][n] = noise(ch, n);
    *(unsigned *)((char *)io + 0x140) = N;
    mic_fx_process(NULL, io);
}

/* One effect on its own, fed what microphone m is fed. */
struct alone {
    struct sc_mfx s;
    size_t clear;
    unsigned m;
    float out[2][N];
};
static void alone_start(struct alone *a, unsigned m) {
    float *mem = a->s.mem;
    if (!mem) mem = malloc(sc_mfx_bytes());
    assert(mem);
    memset(mem, 0, sc_mfx_bytes());
    memset(a, 0, sizeof *a);
    a->s.mem = mem;
    a->m = m;
}
static void alone_block(struct alone *a, int type, float amount) { /* after block(): the same input */
    struct sc_mfx_params p = {type, amount, 0.2f}; /* 1/2 beat at 150 BPM */
    float in[2][N];
    for (unsigned side = 0; side < 2; side++)
        for (unsigned n = 0; n < N; n++) in[side][n] = noise(a->m * 2 + side, n);
    if (!sc_mfx_block(&a->s, &p, in[0], in[1], a->out[0], a->out[1], N, RATE, &a->clear)) memcpy(a->out, in, sizeof a->out);
}
static int same_as(const struct alone *a) { return !memcmp(heard[a->m * 2], a->out[0], sizeof a->out[0]) && !memcmp(heard[a->m * 2 + 1], a->out[1], sizeof a->out[1]); }
static int dry(unsigned m) { /* Engine got exactly what came in: the voice, unchanged and at once */
    for (unsigned side = 0; side < 2; side++)
        for (unsigned n = 0; n < N; n++)
            if (heard[m * 2 + side][n] != noise(m * 2 + side, n)) return 0;
    return 1;
}

static void fresh(void) { /* as after Engine's start */
    memset(mfx, 0, sizeof mfx);
    memset(mfx_clear, 0, sizeof mfx_clear);
    if (mfx_memory) memset(mfx_memory, 0, 2 * sc_mfx_bytes());
    at_block = 0;
    talk = 1u << 30;
    quiet = 0;
    aux_input_select = 0;
}

static int failed;
#define CHECK(ok, what) do { int good_ = (ok); printf("%s: %s\n", good_ ? "ok" : "FAIL", what); failed += !good_; } while (0)

static struct alone one, two;

/* Runs `blocks` blocks; returns in *first and *second how many of them did not match. */
static void both(int blocks, int type1, float amount1, int type2, float amount2, int *first, int *second) {
    for (int b = 0; b < blocks; b++, at_block++) {
        block();
        alone_block(&one, type1, amount1);
        alone_block(&two, type2, amount2);
        *first += !same_as(&one);
        *second += !same_as(&two);
    }
}

static void test_two_effects(void) {
    const struct {
        const char *conf;
        int type1, type2;
        float amount1, amount2;
        const char *what;
    } want[] = {
        {"mic_fx=reverb\nmic_fx_amount=80\nmic_fx_2=echo\nmic_fx_2_amount=40\nmic_fx_beats=0.5\n", SC_MFX_REVERB, SC_MFX_ECHO, 0.8f, 0.4f, "Mic 1 reverb, Mic 2 echo at the same time, each as if alone"},
        {"mic_fx=echo\nmic_fx_amount=90\nmic_fx_2=reverb\nmic_fx_2_amount=20\nmic_fx_beats=0.5\n", SC_MFX_ECHO, SC_MFX_REVERB, 0.9f, 0.2f, "Mic 1 echo, Mic 2 reverb"},
        {"mic_fx=reverb\nmic_fx_amount=80\nmic_fx_2=reverb\nmic_fx_2_amount=15\n", SC_MFX_REVERB, SC_MFX_REVERB, 0.8f, 0.15f, "both reverb, each with its own amount"},
        {"mic_fx=reverb\nmic_fx_amount=80\nmic_fx_2=reverb\n", SC_MFX_REVERB, SC_MFX_REVERB, 0.8f, 0.5f, "Mic 2 without an amount of its own yet: 50 %, not Mic 1's"},
        {"mic_fx=reverb\nmic_fx_amount=80\nmic_fx_2=off\nmic_fx_2_amount=100\n", SC_MFX_REVERB, SC_MFX_OFF, 0.8f, 1.0f, "Mic 1 reverb, Mic 2 off"},
        {"mic_fx_2=echo\nmic_fx_2_amount=70\n", SC_MFX_OFF, SC_MFX_ECHO, 0.5f, 0.7f, "Mic 1 off, Mic 2 echo on its own"},
        {"mic_fx=reverb\nmic_fx_amount=80\n", SC_MFX_REVERB, SC_MFX_REVERB, 0.8f, 0.8f, "no mic_fx_2 line: Mic 2 as Mic 1"},
        {"mic_fx=echo\nmic_fx_amount=80\nmic_fx_2=same\nmic_fx_2_amount=5\n", SC_MFX_ECHO, SC_MFX_ECHO, 0.8f, 0.8f, "Same as Mic 1 follows Mic 1's amount, whatever Mic 2's own was"},
    };
    for (unsigned i = 0; i < sizeof want / sizeof *want; i++) {
        fresh();
        settings(want[i].conf);
        alone_start(&one, 0);
        alone_start(&two, 1);
        int first = 0, second = 0;
        talk = 2 * SECOND;
        both(4 * SECOND, want[i].type1, want[i].amount1, want[i].type2, want[i].amount2, &first, &second);
        if (first || second) printf("  blocks that differ: Mic 1 %d, Mic 2 %d\n", first, second);
        CHECK(!first && !second, want[i].what);
    }
    fresh();
    settings("mic_fx=reverb\nmic_fx_amount=80\nmic_fx_2=off\n");
    int voice = 1;
    for (int b = 0; b < SECOND; b++, at_block++) {
        block();
        voice &= dry(1);
    }
    CHECK(voice && mfx[1].type == SC_MFX_OFF, "Mic 2 Off is Engine's own signal from the first block, bit for bit");
}

/* One microphone's setting changes while the other one rings: the other one's output is what it would have been. */
static void test_tails(void) {
    static const char *const changes[] = {
        "mic_fx=reverb\nmic_fx_amount=90\nmic_fx_2=echo\n",
        "mic_fx=reverb\nmic_fx_amount=90\nmic_fx_2=off\n",
        "mic_fx=reverb\nmic_fx_amount=90\nmic_fx_2=reverb\nmic_fx_2_amount=100\n",
        "mic_fx=reverb\nmic_fx_amount=90\n", /* back to Same as Mic 1 */
        "mic_fx=reverb\nmic_fx_amount=90\nmic_fx_2=echo\nmic_fx_2_amount=10\n",
    };
    fresh();
    settings("mic_fx=reverb\nmic_fx_amount=90\nmic_fx_2=reverb\nmic_fx_2_amount=30\n");
    alone_start(&one, 0);
    int wrong = 0, unused = 0;
    talk = SECOND;
    both(SECOND, SC_MFX_REVERB, 0.9f, SC_MFX_OFF, 0.0f, &wrong, &unused);
    for (unsigned i = 0; i < sizeof changes / sizeof *changes; i++) {
        settings(changes[i]);
        both(SECOND, SC_MFX_REVERB, 0.9f, SC_MFX_OFF, 0.0f, &wrong, &unused);
    }
    CHECK(!wrong, "Mic 1's reverb runs on untouched while Mic 2 goes echo, off, reverb, same, echo");

    static const char *const other[] = {
        "mic_fx=off\nmic_fx_2=echo\nmic_fx_2_amount=60\n",
        "mic_fx=reverb\nmic_fx_amount=100\nmic_fx_2=echo\nmic_fx_2_amount=60\n",
        "mic_fx=echo\nmic_fx_amount=20\nmic_fx_2=echo\nmic_fx_2_amount=60\n",
        "mic_fx_2=echo\nmic_fx_2_amount=60\n",
    };
    fresh();
    settings("mic_fx=reverb\nmic_fx_2=echo\nmic_fx_2_amount=60\n");
    alone_start(&two, 1);
    wrong = unused = 0;
    talk = SECOND;
    both(SECOND, SC_MFX_OFF, 0.0f, SC_MFX_ECHO, 0.6f, &unused, &wrong);
    for (unsigned i = 0; i < sizeof other / sizeof *other; i++) {
        settings(other[i]);
        both(SECOND, SC_MFX_OFF, 0.0f, SC_MFX_ECHO, 0.6f, &unused, &wrong);
    }
    CHECK(!wrong, "Mic 2's echo runs on untouched while Mic 1 goes off, reverb, echo, off");
}

/* SC LIVE 4: the second input on AUX. Mic 2's own effect stays off there, and forgets what it had. */
static void test_aux(void) {
    fresh();
    settings("mic_fx_2=echo\nmic_fx_2_amount=100\n");
    talk = 1u << 30;
    for (int b = 0; b < SECOND; b++, at_block++) block();
    int on_before = !dry(1);
    aux_input_select = 1;
    int voice = 1;
    for (int b = 0; b < SECOND; b++, at_block++) {
        block();
        voice &= dry(1);
    }
    aux_input_select = 0;
    quiet = 1; /* silence from now on: nothing said before may come back */
    float later = 0;
    for (int b = 0; b < SECOND; b++) {
        block();
        for (unsigned n = 0; n < N; n++) later = fmaxf(later, fabsf(heard[2][n]));
    }
    CHECK(on_before && voice && later == 0, "with the second input on AUX, Mic 2's own echo is off and forgotten");
}

/* The echo's time follows the lead deck for Mic 2 alone as well. */
static void test_tempo(void) {
    fresh();
    settings("mic_fx=off\nmic_fx_beats=1\n");
    settings("mic_fx=off\nmic_fx_2=echo\nmic_fx_beats=1\n");
    float sec;
    memcpy(&sec, &mfx_seconds_bits, sizeof sec);
    CHECK(fabsf(sec - 0.4f) < 1e-5f && lim_poll_timeout(1) <= 250, "Mic 2's echo alone follows the lead deck's tempo, looked at four times a second");
}

/* What Engine gets from both microphones with no mic_fx_2 line, over every effect of Mic 1 and a change between them. */
static void dump(const char *path) {
    static const char *const run[] = {
        "mic_fx=reverb\nmic_fx_amount=80\n", "mic_fx=echo\nmic_fx_amount=80\nmic_fx_beats=0.5\n", "mic_fx=echo\nmic_fx_amount=30\nmic_fx_beats=1\n",
        "mic_fx=off\n", "mic_fx=reverb\n",
    };
    FILE *f = fopen(path, "w");
    assert(f);
    fresh();
    talk = SECOND;
    for (unsigned i = 0; i < sizeof run / sizeof *run; i++) {
        settings(run[i]);
        for (int b = 0; b < 3 * SECOND; b++, at_block++) {
            block();
            assert(fwrite(heard, sizeof heard, 1, f) == 1);
        }
    }
    assert(!fclose(f));
}

int main(int argc, char **argv) {
    static char bpm[] = "/tmp/enginex-test-mic2fx-bpm";
    FILE *f = fopen(bpm, "w");
    assert(f && fputs("150.00\n", f) >= 0 && !fclose(f));
    mic_fx_tempo_path = bpm;
    hook_test_engine = 1;
    micfx_next = native;
    cfx_render_rate = RATE;
    if (argc > 2 && !strcmp(argv[1], "--dump")) {
        dump(argv[2]);
        return 0;
    }
    test_two_effects();
    test_tails();
    test_aux();
    test_tempo();
    if (failed) printf("%d check(s) FAILED\n", failed);
    else puts("Mic FX: each microphone its own effect and amount, same as Mic 1 by default: PASS");
    return failed != 0;
}
