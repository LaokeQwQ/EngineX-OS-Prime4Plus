/* #493 / #511 in the hook: the Mic FX on the mixer's input buffers and the Output EQ on the master pairs.
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_mic_fx_hook.c -ldl -lpthread -lm -o /tmp/t && /tmp/t
 *   arm-linux-gnueabihf-gcc ... && ./t <5.4.0-sclive4 Engine> <5.4.0 Engine>   (armhf also runs the installed sites against the real Engines) */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>

#define N 225
static float samples[0x52][N], heard[4][N];
static int native_calls, aux_seen;
static void *the_mixer; /* what mic_fx_process is handed; NULL: nothing is known about a second microphone */
static float *stock_io[0x52];

static int failed;
#define CHECK(ok, what) do { int good_ = (ok); printf("%s: %s\n", good_ ? "ok" : "FAIL", what); failed += !good_; } while (0)

static void native(void *mixer, void *buffers) {
    float **io = buffers;
    (void)mixer;
    native_calls++;
    for (int i = 0; i < 4; i++) memcpy(heard[i], io[0x2c + i], sizeof heard[i]);
    for (unsigned i = 0; i < 0x50; i++) if (i < 0x2c || i > 0x2f) assert(io[i] == stock_io[i]); /* nothing but the two microphones */
}
static void settings(const char *text) {
    static char path[] = "/tmp/enginex-test-micfx-conf";
    static long stamp = 1700000000;
    FILE *f = fopen(path, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f));
    struct timespec t[2] = {{stamp, 0}, {stamp, 0}};
    stamp += 5;
    assert(!utimensat(AT_FDCWD, path, t, 0));
    four_deck_settings = path;
    lim_poll_once();
}
static void board(const char *code) {
    static char path[] = "/tmp/enginex-test-micfx-board";
    FILE *f = fopen(path, "w");
    assert(f && fputs(code, f) >= 0 && !fclose(f));
    product_code_path = path;
}
static float **block(float level1, float level2) {
    static float *io[0x54];
    for (unsigned i = 0; i < 0x50; i++) {
        io[i] = samples[i];
        for (unsigned j = 0; j < N; j++) samples[i][j] = i == 0x2c || i == 0x2d ? level1 : i == 0x2e || i == 0x2f ? level2 : (float)i;
    }
    *(unsigned *)((char *)io + 0x140) = N;
    memcpy(stock_io, io, sizeof stock_io);
    return io;
}
static void run(float level1, float level2) {
    float **io = block(level1, level2), *saved[0x50];
    memcpy(saved, io, sizeof saved);
    int before = native_calls;
    mic_fx_process(the_mixer, io);
    assert(native_calls == before + 1 && !memcmp(saved, io, sizeof saved)); /* Engine runs once and gets its pointers back */
    for (unsigned j = 0; j < N; j++) assert(samples[0x2c][j] == level1 && samples[0x2e][j] == level2); /* the capture is only read */
}
static float loudest(int side) {
    float m = 0;
    for (int j = 0; j < N; j++) m = fmaxf(m, fabsf(heard[side][j]));
    return m;
}

static void test_mic(void) {
    static char bpm[] = "/tmp/enginex-test-micfx-bpm";
    FILE *f = fopen(bpm, "w");
    assert(f && fputs("150.00\n", f) >= 0 && !fclose(f));
    mic_fx_tempo_path = bpm;
    cfx_render_rate = 48000;
    aux_input_select = 0;
    /* not this board: the setting does nothing and takes no memory */
    micfx_next = NULL;
    settings("mic_fx=echo\n");
    assert(mfx_type[0] == SC_MFX_OFF && mfx_type[1] == SC_MFX_OFF && !mfx_memory);
    micfx_next = native;
    settings("lang=en\n");
    assert(!mfx_memory);
    run(0.25f, 0.5f);
    assert(heard[0][0] == 0.25f && heard[2][0] == 0.5f);
    /* echo on the lead deck's beat: 1/2 beat at 150 BPM = 0.2 s, and only then */
    settings("mic_fx=echo\nmic_fx_amount=100\nmic_fx_beats=0.5\n");
    float sec;
    memcpy(&sec, &mfx_seconds_bits, sizeof sec);
    assert(mfx_type[0] == SC_MFX_ECHO && mfx_type[1] == SC_MFX_ECHO && mfx_memory && fabsf(sec - 0.2f) < 1e-5f && lim_poll_timeout(1) <= 250);
    for (int b = 0; b < 48000 / N; b++) run(0, 0);
    run(0.5f, 0);
    assert(heard[0][0] == 0.5f && heard[1][N - 1] == 0.5f);
    int first = -1;
    for (int b = 1; b < 60; b++) { run(0, 0); if (first < 0 && loudest(0) > 0.2f) first = b; assert(loudest(2) == 0); }
    assert(first == 9600 / N);
    /* the second microphone has its own; it is left alone while its input is AUX, or is being switched */
    for (int sel = 0; sel >= -2; sel = sel == 0 ? 1 : sel == 1 ? -2 : -3) {
        aux_input_select = sel;
        for (int b = 0; b < 3 * 48000 / N; b++) run(0, 0);
        run(0, 0.5f);
        float later = 0;
        for (int b = 0; b < 60; b++) { run(0, 0); later = fmaxf(later, loudest(2)); }
        assert(sel ? later == 0 : later > 0.2f);
        aux_seen++;
    }
    aux_input_select = 0;
    /* a block we have no room for, and a rate not measured yet: Engine's own buffers */
    float **io = block(0.25f, 0.5f);
    *(unsigned *)((char *)io + 0x140) = MFX_FRAMES + 1;
    void (*real)(void *, void *) = micfx_next;
    mic_fx_process(NULL, (*(unsigned *)((char *)io + 0x140) = N, cfx_render_rate = 0, io));
    assert(heard[0][0] == 0.25f && heard[2][0] == 0.5f && micfx_next == real);
    cfx_render_rate = 48000;
    /* reverb, then off: a tail, then nothing of ours is left in the way */
    settings("mic_fx=reverb\nmic_fx_amount=70\n");
    for (int b = 0; b < 48000 / N; b++) run(0.3f, 0);
    settings("mic_fx=off\n");
    run(0, 0);
    assert(loudest(0) > 0.001f);
    for (int b = 0; b < 20 * 48000 / N; b++) run(0, 0);
    run(0.25f, 0.5f);
    for (int j = 0; j < N; j++) assert(heard[0][j] == 0.25f && heard[2][j] == 0.5f);
    assert(mfx[0].type == SC_MFX_OFF && !mfx_clear[0]);
    puts("Mic FX: Engine called once with its own pointers back, capture read-only, echo on the beat, AUX left alone, off = untouched: PASS");
}

/* #589: a Mixstream's mixer (and SC LIVE 2's) has no object for Mic 2 at +0x9c, though the buffers for it are there. Engine never
 * reads them, so no effect may run for it: on the Mixstream Pro's processor that would be a second effect for nobody. */
static void test_one_microphone(void) {
    static char mixer[0x100];
    void *object = mixer;
    micfx_next = native;
    cfx_render_rate = 48000;
    aux_input_select = 0;
    memset(mixer, 0, sizeof mixer);
    the_mixer = mixer;
    settings("mic_fx=reverb\nmic_fx_amount=100\n");
    float second = 0;
    for (int b = 0; b < 2 * 48000 / N; b++) run(0.3f, b < 48000 / N ? 0.5f : 0);
    second = loudest(2);
    CHECK(mfx[0].type == SC_MFX_REVERB && loudest(0) > 0.3f, "one microphone: Mic 1 has its reverb");
    CHECK(mfx[1].type == SC_MFX_OFF && second == 0, "one microphone: no effect runs for a Mic 2 that Engine does not read");
    memcpy(mixer + 0x9c, &object, sizeof object); /* a unit with two: SC LIVE 4 */
    for (int b = 0; b < 48000 / N; b++) run(0, 0.5f);
    CHECK(mfx[1].type == SC_MFX_REVERB && loudest(2) > 0.5f, "two microphones: Mic 2 has its reverb");
    the_mixer = NULL;
    settings("mic_fx=off\n");
    for (int b = 0; b < 30 * 48000 / N; b++) run(0, 0);
}

static float master_in = 0.25f;
static uint32_t fake_master(void *h, void *c, int ni, const float *const *in, int no, float *const *out, int frames) {
    (void)h; (void)c; (void)ni; (void)in;
    for (int ch = 0; ch < no; ch++) for (int i = 0; i < frames; i++) out[ch][i] = master_in;
    return (uint32_t)no;
}
static float master_dc(int channels, int ch, int blocks) { /* a constant signal is all Low band */
    static float buf[8][N];
    float *out[8];
    for (int i = 0; i < 8; i++) out[i] = buf[i];
    for (int b = 0; b < blocks; b++) hook_master_output(NULL, NULL, 0, NULL, channels, out, N);
    return buf[ch][N - 1];
}
static void test_eq(void) {
    dsp_originals[DSP_MASTER] = (void *)fake_master;
    master_rate = 96000;
    board("JC11\n");
    settings("lang=en\n");
    for (int ch = 0; ch < 8; ch++) assert(master_dc(8, ch, 3) == master_in);
    settings("output_eq=1\noutput_eq_low=6\n"); /* Main only, then Booth as well; headphones and Zone never */
    assert(fabsf(master_dc(8, 0, 900) / master_in - 1.9953f) < 0.01f && master_dc(8, 2, 1) == master_in && master_dc(8, 4, 1) == master_in);
    settings("output_eq=1\noutput_eq_low=6\noutput_eq_booth=1\n");
    assert(fabsf(master_dc(8, 3, 900) / master_in - 1.9953f) < 0.01f && master_dc(8, 4, 1) == master_in && master_dc(8, 7, 1) == master_in);
    master_in = 0.9f; /* a boost ends in the limiter even with the soft clipper switched off; other pairs stay exact */
    assert(master_dc(8, 0, 900) <= SC_LIM_CEIL && master_dc(8, 4, 1) == 0.9f && !lim_enabled);
    settings("output_eq=0\noutput_eq_low=6\noutput_eq_booth=1\n");
    master_dc(8, 0, 2000);
    assert(master_dc(8, 0, 1) == 0.9f && !master_oeq[0].running); /* off: not run, bit-exact */
    board("JP07\n"); /* a player feeds a mixer: no Output EQ, whatever the file says */
    settings("output_eq=1\noutput_eq_low=6\n");
    assert(!oeq_pairs && master_dc(4, 0, 5) == 0.9f);
    puts("Output EQ: Main or Main+Booth only, boost held by the limiter, off = bit-exact, never on a player: PASS");
}

/* Review of the r3 hook changes: what the checks above do not see. Each prints its own result, so one run shows all of them. */
static float square_level, peak_seen;
static unsigned square_at;
static uint32_t square_master(void *h, void *c, int ni, const float *const *in, int no, float *const *out, int frames) {
    (void)h; (void)c; (void)ni; (void)in;
    for (int i = 0; i < frames; i++, square_at++)
        for (int ch = 0; ch < no; ch++) out[ch][i] = (square_at / 480) & 1 ? -square_level : square_level;
    return (uint32_t)no;
}
static float loudest_master(int ch, int blocks) {
    static float buf[8][N];
    float *out[8], m = 0;
    for (int i = 0; i < 8; i++) out[i] = buf[i];
    for (int b = 0; b < blocks; b++) {
        hook_master_output(NULL, NULL, 0, NULL, 8, out, N);
        for (int i = 0; i < N; i++) m = fmaxf(m, fabsf(buf[ch][i]));
    }
    return m;
}
static void test_eq_headroom(void) {
    dsp_originals[DSP_MASTER] = (void *)fake_master;
    board("JC11\n");
    master_in = 0.3f;
    settings("output_eq=1\noutput_eq_low=12\n");
    master_dc(8, 0, 900);
    settings("output_eq=1\n"); /* the boosted band goes back to 0 dB */
    peak_seen = loudest_master(0, 100);
    CHECK(peak_seen <= SC_LIM_CEIL, "a boost taken back glides down inside the limiter");
    settings("output_eq=1\noutput_eq_low=12\n");
    master_dc(8, 0, 900);
    settings("output_eq=0\noutput_eq_low=12\n"); /* and the whole EQ switched off */
    peak_seen = loudest_master(0, 100);
    CHECK(peak_seen <= SC_LIM_CEIL, "switching a boosted EQ off glides down inside the limiter");
    master_dc(8, 0, 2000);
    CHECK(master_dc(8, 0, 1) == 0.3f && !master_oeq[0].running, "then off again: bit-exact");

    dsp_originals[DSP_MASTER] = (void *)square_master;
    square_level = 0.9f;
    settings("output_eq=1\noutput_eq_low=-12\n"); /* a room with too much bass: cut only, on a loud master */
    peak_seen = loudest_master(0, 900);
    CHECK(peak_seen <= SC_LIM_CEIL, "a cut raises peaks (the low band no longer cancels): the limiter holds them");
    CHECK(loudest_master(4, 10) == 0.9f, "headphones stay exact under a cut");
    settings("output_eq=0\n");
    loudest_master(0, 2000);
    CHECK(loudest_master(0, 3) == 0.9f, "off after a cut: bit-exact");

    dsp_originals[DSP_MASTER] = (void *)fake_master;
    master_in = 0.25f;
    board("JC16\n"); /* PRIME 2: the second pair is the headphones, whatever a copied or hand-written file asks */
    settings("output_eq=1\noutput_eq_low=6\noutput_eq_booth=1\n");
    CHECK(master_dc(4, 2, 900) == master_in && master_dc(4, 0, 1) > 0.4f, "Booth is only the PRIME 4's second pair");
    settings("output_eq=0\n");
    master_dc(4, 0, 2000);

    /* a rate that goes unknown for a moment keeps the last measured one, not the sound card's (twice it on a first-generation deck) */
    board("JC11\n");
    settings("output_eq=1\noutput_eq_low=6\n");
    cfx_render_rate = 48000;
    master_dc(8, 0, 1);
    cfx_render_rate = 0;
    master_dc(8, 0, 1);
    CHECK(master_oeq[0].rate == 48000, "the EQ keeps its render rate while the measurement is unsure");
    settings("output_eq=0\n");
    master_dc(8, 0, 2000);
}

static void test_mic_input_return(void) {
    micfx_next = native;
    cfx_render_rate = 48000;
    aux_input_select = 0;
    settings("mic_fx=echo\nmic_fx_amount=100\nmic_fx_beats=0.5\n");
    for (int b = 0; b < 3 * 48000 / N; b++) run(0, 0);
    run(0, 0.5f); /* said into Mic 2, then its input goes to AUX for a while and comes back */
    aux_input_select = 1;
    for (int b = 0; b < 100; b++) run(0, 0.25f);
    aux_input_select = 0;
    float later = 0;
    for (int b = 0; b < 200; b++) { run(0, 0); later = fmaxf(later, loudest(2)); }
    CHECK(later == 0, "what was said before Mic 2 went to AUX does not come back with it");
    for (int b = 0; b < 100; b++) run(0, 0);
    run(0, 0.5f);
    later = 0;
    for (int b = 0; b < 60; b++) { run(0, 0); later = fmaxf(later, loudest(2)); }
    CHECK(later > 0.2f, "Mic 2 has its echo again afterwards");
    settings("mic_fx=off\n");
}

/* A rate that goes unsure for a moment (bt_render keeps the last confirmed one, cfx_render_rate reads 0) must not cut the tail off
 * and bring it back later: the effect runs on at the last measured rate. Never measured stays as test_mic has it. */
static void test_mic_rate_unsure(void) {
    micfx_next = native;
    aux_input_select = 0;
    cfx_render_rate = 48000;
    settings("mic_fx=echo\nmic_fx_amount=100\nmic_fx_beats=0.5\n"); /* 150 BPM file from test_mic: 0.2 s */
    for (int b = 0; b < 8 * 48000 / N; b++) run(0, 0);
    run(0.5f, 0);
    bt_render = 48000;
    cfx_render_rate = 0;
    int first = -1;
    for (int b = 1; b < 60; b++) { run(0, 0); if (first < 0 && loudest(0) > 0.2f) first = b; }
    CHECK(first == 9600 / N, "the echo still comes back on time while the rate is unsure");
    cfx_render_rate = 48000;
    bt_render = 0;
    settings("mic_fx=off\n");
    for (int b = 0; b < 20 * 48000 / N; b++) run(0, 0);
}

/* 200 Hz into Mic 1; returns the largest step between two output samples over the blocks. */
static float sine_steps(int blocks) {
    static unsigned long at;
    static float prev;
    float worst = 0;
    for (int b = 0; b < blocks; b++) {
        float **io = block(0, 0);
        for (int j = 0; j < N; j++, at++) samples[0x2c][j] = samples[0x2d][j] = 0.2f * sinf((float)(2 * M_PI * (double)(at % 240) / 240));
        mic_fx_process(NULL, io);
        for (int j = 0; j < N; j++) { worst = fmaxf(worst, fabsf(heard[0][j] - prev)); prev = heard[0][j]; }
    }
    return worst;
}
static void test_mic_amount_click(void) {
    micfx_next = native;
    cfx_render_rate = 48000;
    settings("mic_fx=echo\nmic_fx_amount=50\nmic_fx_beats=0.5\n");
    sine_steps(16 * 100);
    float before = sine_steps(16 * 20 + 12); /* ends where the echo is at its peak at the next block's start */
    settings("mic_fx=echo\nmic_fx_amount=100\nmic_fx_beats=0.5\n");
    float turning = sine_steps(16 * 20), after = sine_steps(16 * 100);
    printf("Mic FX Amount 50 -> 100: largest step %.4f while it turns, %.4f before, %.4f after\n", turning, before, after);
    CHECK(turning < 1.3f * fmaxf(before, after), "turning Mic FX Amount adds no click to the echo");
    settings("mic_fx=off\n");
    for (int b = 0; b < 30 * 48000 / N; b++) run(0, 0);
}

/* A sample far over full scale (a runaway effect before it reaches infinity, which the sanitizer does catch) must not
 * leave the EQ's filters broken: the Main output comes back. */
static void test_eq_runaway(void) {
    dsp_originals[DSP_MASTER] = (void *)fake_master;
    master_rate = 96000;
    master_in = 0.25f;
    board("JC11\n");
    settings("output_eq=1\noutput_eq_low=6\n");
    master_dc(8, 0, 900);
    master_in = 3e38f;
    master_dc(8, 0, 2);
    master_in = 0.25f;
    float back = master_dc(8, 0, 900);
    CHECK(fabsf(back / master_in - 1.9953f) < 0.01f, "Main plays again after a runaway block");
    settings("output_eq=0\n");
    master_dc(8, 0, 2000);
    CHECK(master_dc(8, 0, 1) == master_in && !master_oeq[0].running, "and is bit-exact again with the EQ off");
}

/* The Web Console hides the Mic 2 rows while this file is there: exactly while the SC LIVE 4's second input is AUX. */
static void test_aux_marker(void) {
    static char marker[] = "/tmp/enginex-test-micfx-aux";
    mic_fx_aux_path = marker;
    micfx_next = native;
    unlink(marker);
    FILE *f = fopen(marker, "w"); /* left by an Engine before this one */
    assert(f && !fclose(f));
    mfx_aux_told = -1; /* as at Engine's start */
    aux_input_select = 0;
    lim_poll_once();
    CHECK(access(marker, F_OK), "no AUX: no marker, a stale one goes");
    aux_input_select = 1;
    lim_poll_once();
    CHECK(!access(marker, F_OK), "the second input on AUX: the marker is there");
    aux_input_select = -2; /* the selector is being switched */
    lim_poll_once();
    CHECK(!access(marker, F_OK), "while the selector moves, the marker stays as it was");
    aux_input_select = 0;
    lim_poll_once();
    CHECK(access(marker, F_OK), "back to the microphone: the marker goes");
}

#if defined(__arm__)
struct site_case { const char *code; int aux, alone, next; };
/* One of the two real 32-bit Engines: where its Mixer::process takes the microphones, and which units get the effect there (#589: the Mixstreams). */
static void test_site(const char *engine, const char *profile, uint32_t site, const struct site_case *want, unsigned cases) {
    FILE *f = fopen(engine, "rb");
    assert(f && !fseek(f, 0, SEEK_END));
    long size = ftell(f);
    rewind(f);
    size_t page = (size_t)sysconf(_SC_PAGESIZE), room = 0xd74000;
    assert((long)room < size);
    char *image = mmap(NULL, room, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(image != MAP_FAILED && fread(image, 1, room, f) == room && !fclose(f));
    const struct engine_build *saved = build;
    static struct engine_build copy;
    for (unsigned i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++) if (!strcmp(engine_builds[i].name, profile)) copy = engine_builds[i];
    build = &copy;
    assert(!memcmp(image + site, "\xf4\x42\x6d\xe1\xf8\x60\xcd\xe1", 8));
    /* ldr r3,[r6,#0xb0] Mic 1, [r6,#0xb8] Mic 2: the same places in the function in both programs */
    assert(!memcmp(image + site + 0x70, "\xb0\x30\x96\xe5", 4) && !memcmp(image + site + 0xcc, "\xb8\x30\x96\xe5", 4));
    char stock[8];
    memcpy(stock, image + site, sizeof stock);
    uintptr_t at = (uintptr_t)image + site;
    /* aux: the AUX input feature already has the site; alone: the site is patched here */
    for (unsigned i = 0; i < cases; i++) {
        board(want[i].code);
        aux_ready = want[i].aux;
        aux_process_jump[1] = want[i].aux ? (uint32_t)(uintptr_t)sclive_aux_process : 0;
        prepare_mic_fx((uintptr_t)image, page);
        if (!!micfx_next != want[i].next) { printf("FAIL: %s on %s: Mic FX %s\n", want[i].code, profile, micfx_next ? "installed" : "not installed"); fflush(stdout); assert(0); }
        const uint32_t jump[2] = {0xe51ff004, (uint32_t)(uintptr_t)mic_fx_process};
        assert(!memcmp((void *)at, want[i].alone ? (const void *)jump : stock, 8));
        assert(!mprotect((void *)(at - at % page), page, PROT_READ | PROT_WRITE));
        memcpy((void *)at, stock, sizeof stock);
        if (want[i].aux) assert(micfx_next == sclive_aux_process && aux_process_jump[1] == (uint32_t)(uintptr_t)mic_fx_process);
    }
    image[site] ^= 1; /* another Engine: never installed */
    board(want[0].code);
    aux_ready = 0;
    prepare_mic_fx((uintptr_t)image, page);
    assert(!micfx_next && (unsigned char)image[site] == ((unsigned char)stock[0] ^ 1));
    build = saved;
    assert(!munmap(image, room));
    printf("Mic FX site in %s: exactly the units that shall have it, refused on other code: PASS\n", profile);
}
static void test_sites(const char *sclive, const char *gen1) {
    const struct site_case on_sclive[] = {{"JP20\n", 0, 1, 1}, {"JP21\n", 0, 1, 1}, {"JP21\n", 1, 0, 1}, {"NH08S\n", 0, 1, 1}, {"NH10\n", 0, 1, 1},
                                          {"JC11S\n", 0, 0, 0}, {"JP11S\n", 0, 0, 0}, {"NH08\n", 0, 0, 0}, {"NH08SX\n", 0, 0, 0}};
    test_site(sclive, "5.4.0-sclive4", 0xd7334cu, on_sclive, sizeof on_sclive / sizeof *on_sclive);
    if (!gen1) { puts("no first-generation Engine given: the Mixstream Pro's site test skipped"); return; }
    /* The first-generation program runs PRIME 4, PRIME 2, PRIME GO and the players too: none of them may get a byte changed. */
    const struct site_case on_gen1[] = {{"NH08\n", 0, 1, 1}, {"JC11\n", 0, 0, 0}, {"JC16\n", 0, 0, 0}, {"JP11\n", 0, 0, 0}, {"JP07\n", 0, 0, 0},
                                        {"JP13\n", 0, 0, 0}, {"NH08S\n", 0, 0, 0}, {"NH10\n", 0, 0, 0}, {"JP20\n", 0, 0, 0}, {"JP21\n", 0, 0, 0}, {"NH08X\n", 0, 0, 0}};
    test_site(gen1, "5.4.0", 0xd6d9fcu, on_gen1, sizeof on_gen1 / sizeof *on_gen1);
}
#endif

int main(int argc, char **argv) {
    hook_test_engine = 1;
    test_mic();
    test_eq();
    test_one_microphone();
    test_mic_input_return();
    test_eq_headroom();
    test_mic_rate_unsure();
    test_mic_amount_click();
    test_eq_runaway();
    test_aux_marker();
#if defined(__arm__)
    if (argc > 1) test_sites(argv[1], argc > 2 ? argv[2] : NULL);
    else puts("no Engine given: site test skipped");
#else
    (void)argc; (void)argv;
#endif
    if (failed) printf("%d review check(s) FAILED\n", failed);
    return failed != 0;
}
