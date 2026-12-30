/* #64 Auto-Gain on a unit whose mixer takes the output far under full scale (PRIME 4: 14.8 dB). Measured against full scale every song there was a quiet
 * one and got all +9 dB, so two songs 10 dB apart stayed 10 dB apart. Now the levels count against where a full-level song comes out on that output:
 * a full-level song stays as it is, a quieter one is brought up towards it, and nothing comes out louder than a full-level song of the official software.
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_auto_gain_headroom.c -ldl -lpthread -lm -o /tmp/t && /tmp/t */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>

#define N 225
#define RATE 48000
static int failed;
#define CHECK(ok, ...) do { int good_ = (ok); printf("%s: ", good_ ? "ok" : "FAIL"); printf(__VA_ARGS__); printf("\n"); failed += !good_; } while (0)

static void settings(const char *text) {
    static char path[] = "/tmp/enginex-test-headroom-conf";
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
    static char path[] = "/tmp/enginex-test-headroom-board";
    FILE *f = fopen(path, "w");
    assert(f && fputs(code, f) >= 0 && !fclose(f));
    product_code_path = path;
    memset(master_gain, 0, sizeof master_gain);
    memset(master_lim, 0, sizeof master_lim);
    settings("lang=en\n");
    settings("auto_gain=1\n");
}

static float level;
static float knob_gain[4] = {1.0f, 1.0f, 1.0f, 1.0f}; /* what Engine's level knobs do to each pair */
static unsigned at;
static float song(unsigned i) { return level * sinf(6.2831853f * 997.0f * (float)(i % RATE) / RATE); }
static uint32_t fake_master(void *h, void *c, int ni, const float *const *in, int no, float *const *out, int frames) {
    (void)h; (void)c; (void)ni; (void)in;
    for (int i = 0; i < frames; i++, at++) for (int ch = 0; ch < no; ch++) out[ch][i] = song(at) * knob_gain[ch / 2];
    return (uint32_t)no;
}
/* Engine's headphone volume as the hook knows it (Mod sound): its fader, whose gain is 4 with the knob at its top. */
static char knob_object[128];
static void knob(float open, int pair) {
    const uintptr_t vt = 0x1234560;
    const float extra = CUE_FULL, now = open * CUE_FULL;
    memcpy(knob_object, &vt, sizeof vt);
    memcpy(knob_object + CUE_FADER_EXTRA, &extra, sizeof extra);
    memcpy(knob_object + CUE_FADER_NOW, &now, sizeof now);
    cue_volume_vtable = vt;
    cue_volume = knob_object;
    knob_gain[pair] = open;
}
/* Engine's mixer as the hook walks it for MASTER, Booth and the built-in speakers: channel control, its volume, its fader, each with the class expected there. The offsets are
 * the two layouts' (32 and 64 bit). */
static char fake_mixer[0x200], fake_out[0x100], fake_booth[0x100], fake_out_volume[0x100], fake_booth_volume[0x100], fake_out_fader[0x80], fake_booth_fader[0x80];
static char fake_speaker[0x100], fake_speaker_volume[0x100], fake_speaker_fader[0x80];
static const struct ag_site fake_site = {"test", 0, 0x100, 0x200, 0x300, 0x400, 0x500, {0},
    sizeof(void *) == 8 ? 0xd8 : 0x7c, sizeof(void *) == 8 ? 0xe0 : 0x80, sizeof(void *) == 8 ? 0xb0 : 0x60, sizeof(void *) == 8 ? 0xc0 : 0x68,
    sizeof(void *) == 8 ? 0x90 : 0x50, 0x600, sizeof(void *) == 8 ? 0xf0 : 0x74, sizeof(void *) == 8 ? 0xd0 : 0x9c};
static void object(char *at_, uintptr_t vtable) { memcpy(at_, &vtable, sizeof vtable); }
static void member(char *in, size_t offset, const char *is) { memcpy(in + offset, &is, sizeof is); }
static int has_mixer(const char *code, uintptr_t mixer_is) {
    memset(&ag_main, 0, sizeof ag_main);
    memset(&ag_booth, 0, sizeof ag_booth);
    memset(&ag_speaker, 0, sizeof ag_speaker);
    ag_seen = ag_looked = NULL;
    ag_booth_pair = ag_speaker_pair = 0;
    ag_site = NULL;
    if (!ag_board(code)) return 0;
    object(fake_mixer, mixer_is);
    object(fake_out, fake_site.output_vt);
    object(fake_booth, fake_site.booth_vt);
    object(fake_out_volume, fake_site.volume_vt);
    object(fake_booth_volume, fake_site.volume_vt);
    object(fake_out_fader, fake_site.fader_vt);
    object(fake_booth_fader, fake_site.fader_vt);
    member(fake_mixer, fake_site.output, fake_out);
    member(fake_mixer, fake_site.booth, fake_booth);
    member(fake_out, fake_site.output_volume, fake_out_volume);
    member(fake_booth, fake_site.booth_volume, fake_booth_volume);
    member(fake_out_volume, fake_site.fader, fake_out_fader);
    member(fake_booth_volume, fake_site.fader, fake_booth_fader);
    object(fake_speaker, fake_site.speaker_vt);
    object(fake_speaker_volume, fake_site.volume_vt);
    object(fake_speaker_fader, fake_site.fader_vt);
    member(fake_mixer, fake_site.speaker, fake_speaker);
    member(fake_speaker, fake_site.speaker_volume, fake_speaker_volume);
    member(fake_speaker_volume, fake_site.fader, fake_speaker_fader);
    ag_site = &fake_site;
    ag_base = 0;
    ag_mixer = fake_mixer;
    sfx_ticks = 200;
    ag_knobs_look();
    assert(!ag_main.fader); /* not in the round it first sees the mixer: its constructor may still run */
    ag_knobs_look();
    return 1;
}
/* A turn of MASTER (which == 0), Booth (1) or the speakers' level (2): Engine's fader and what Engine does to that pair. */
static void turn(int which, int pair, float open) {
    const float now = open * (which == 2 ? ag_speaker.top : which ? ag_booth.top : ag_main.top);
    memcpy((which == 2 ? fake_speaker_fader : which ? fake_booth_fader : fake_out_fader) + CUE_FADER_NOW, &now, sizeof now);
    knob_gain[pair] = open;
}

static float buf[8][N];
static void block(void) {
    float *out[8];
    for (int i = 0; i < 8; i++) out[i] = buf[i];
    assert(hook_master_output(NULL, NULL, 0, NULL, 8, out, N) == 8);
}
static void play(float amplitude, double seconds) {
    level = amplitude;
    for (int b = 0; b < (int)(seconds * RATE / N); b++) block();
}
/* The loudest sample of a pair over the next second, and whether it is the song to the bit. */
static float peak_of(int pair, int *exact) {
    float peak = 0;
    if (exact) *exact = 1;
    for (int b = 0; b < RATE / N; b++) {
        const unsigned from = at;
        block();
        for (int i = 0; i < N; i++) {
            peak = fmaxf(peak, fmaxf(fabsf(buf[pair * 2][i]), fabsf(buf[pair * 2 + 1][i])));
            if (exact && buf[pair * 2][i] != song(from + (unsigned)i)) *exact = 0;
        }
    }
    return peak;
}
/* Auto-Gain switched on or off in the middle of a song: the largest step of the gain from one sample to the next over two seconds, and the gain of the first sample. */
static float largest_step(int pair, float *first) {
    float step = 0, last = 0;
    for (int b = 0; b < 2 * RATE / N; b++) {
        const unsigned from = at;
        block();
        for (int i = 0; i < N; i++) {
            const float plain = song(from + (unsigned)i);
            if (fabsf(plain) < level / 2) continue; /* near its zero the song says nothing about the gain */
            const float now = buf[pair * 2][i] / plain;
            if (last > 0) step = fmaxf(step, fabsf(now - last));
            else if (first) *first = now;
            last = now;
        }
    }
    return step;
}
static float db(float v) { return 20.0f * log10f(v); }
static float lin(float v) { return powf(10.0f, v / 20.0f); }

int main(void) {
    dsp_originals[DSP_MASTER] = (void *)fake_master;
    master_rate = RATE;
    int exact;

    /* The units that take the output down: the code, the pair, and where a full-level song comes out there (measured in their real 5.4.0 Engines). */
    static const struct { const char *code; int pair; float full; const char *name; } headroom[] = {
        {"JC11\n", 0, 0.1810f, "PRIME 4 Main"}, {"JC11\n", 2, 0.1810f, "PRIME 4 headphones"}, {"JC11S\n", 0, 0.1810f, "PRIME 4+ Main"},
        {"JC16\n", 0, 0.4006f, "PRIME 2 Main"}, {"JC16\n", 1, 0.4006f, "PRIME 2 headphones"}, {"JP11\n", 0, 0.4006f, "PRIME GO Main"},
        {"JP11S\n", 0, 0.4006f, "PRIME GO+ Main"}, {"RMZ2\n", 0, 0.5000f, "SYSTEM ONE Main"},
        {"NH10\n", 2, 0.4006f, "Mixstream Pro Go speakers"},
    };
    for (unsigned k = 0; k < sizeof headroom / sizeof *headroom; k++) {
        const float full = headroom[k].full;
        const char *who = headroom[k].name;
        const int p = headroom[k].pair;
        board(headroom[k].code);
        play(full, 12);
        float got = peak_of(p, &exact);
        CHECK(exact, "%s: a full-level song stays as it is, to the bit (%+.2f dB)", who, db(got / full));
        play(full * lin(-10), 30); /* the follower takes the loud part's level with it for a while */
        got = peak_of(p, NULL) / (full * lin(-10));
        CHECK(fabsf(db(got) - 5.56f) < 0.1f, "%s: a song 10 dB quieter is brought up by %.2f dB, to 4.4 dB under a full-level one", who, db(got));
        /* and straight into a full-level part, while the gain is still up */
        level = full;
        float most = 0;
        for (int i = 0; i < 4; i++) most = fmaxf(most, peak_of(p, NULL));
        CHECK(most <= full * 1.001f, "%s: the full-level part behind it is never louder than the official software plays it (%+.2f dB)", who, db(most / full));
        CHECK(peak_of(p, &exact) <= full * 1.001f && exact, "%s: and soon it is the song to the bit again", who);
        play(full * lin(-30), 14);
        got = peak_of(p, NULL) / (full * lin(-30));
        CHECK(fabsf(got - SC_GAIN_MAX) < 0.01f, "%s: a very quiet song gets all of +9 dB (%.2f)", who, got);
    }

    /* Its switch in the middle of a quiet song. The boost came and went from one sample to the next: up to 9 dB, a click (#606). */
    static const struct { const char *code; float quiet; const char *name; } switched[] = {{"JC11\n", 0.0181f, "PRIME 4"}, {"JP21\n", 0.05f, "SC LIVE 4"}, {"RMZ2\n", 0.02f, "SYSTEM ONE"}};
    for (unsigned k = 0; k < sizeof switched / sizeof *switched; k++) {
        const char *who = switched[k].name;
        float first = 0;
        board(switched[k].code);
        play(switched[k].quiet, 14);
        const float up = peak_of(0, NULL) / level;
        CHECK(up > 2.7f, "%s: a quiet song is up by %.2f", who, up);
        settings("lang=en\n");
        float step = largest_step(0, &first);
        CHECK(step < 0.01f && fabsf(first - up) < 0.05f, "%s: switched off, the gain goes back from %.2f in steps of %.4f at most", who, first, step);
        CHECK(peak_of(0, &exact) <= level * 1.0001f && exact, "%s: and after it the song is the song to the bit", who);
        play(0.9f * switched[k].quiet, 20);
        settings("auto_gain=1\n");
        first = 0;
        step = largest_step(0, &first);
        CHECK(step < 0.01f && fabsf(first - 1.0f) < 0.01f, "%s: switched on again, it begins at %.2f and rises in steps of %.4f at most", who, first, step);
        play(switched[k].quiet, 14);
        CHECK(peak_of(0, NULL) / level > 2.7f, "%s: and comes up as before", who);
        /* off and on again while it goes back: from where it is */
        settings("lang=en\n");
        for (int b = 0; b < 20; b++) block();
        const float half = master_gain[0].gain;
        settings("auto_gain=1\n");
        first = 0;
        step = largest_step(0, &first);
        CHECK(half > 1.2f && half < 2.6f && step < 0.01f && fabsf(first - half) < 0.05f, "%s: switched on while it goes back, it goes on from %.2f (%.2f)", who, half, first);
    }

    /* The gate moved with the headroom: -35 dB under a full-level song is music there, 50 dB under it is not. */
    board("JC11\n");
    play(0.1810f * lin(-35), 14);
    float got = peak_of(0, NULL) / (0.1810f * lin(-35));
    CHECK(fabsf(got - SC_GAIN_MAX) < 0.01f, "PRIME 4: a passage 35 dB under a full-level song is brought up (%.2f)", got);
    board("JC11\n");
    play(0.1810f * lin(-50), 14);
    got = peak_of(0, &exact);
    CHECK(exact, "PRIME 4: 50 dB under a full-level song nothing is pulled up");

    /* The headphone knob is Engine's own volume, ahead of Auto-Gain: what is full level goes with it. */
    static const struct { const char *code; int pair; const char *name; } knobs[] = {
        {"JP11\n", 1, "PRIME GO"}, {"JP21\n", 2, "SC LIVE 4"}, {"NH08\n", 1, "Mixstream Pro"}, {"JP24\n", 1, "PRIME 4 G2"}, {"RMZ2\n", 1, "SYSTEM ONE"},
    };
    for (unsigned k = 0; k < sizeof knobs / sizeof *knobs; k++) {
        const char *who = knobs[k].name;
        const int p = knobs[k].pair;
        static const float turns[] = {1.0f, 0.5f, 0.25f, 0.19f, 0.03f};
        for (unsigned t = 0; t < sizeof turns / sizeof *turns; t++) {
            const float open = turns[t];
            board(knobs[k].code);
            knob(open, p);
            play(0.9f, 14);
            const float most = peak_of(p, &exact) / (0.9f * open);
            /* a full-level song stays, but for the ceiling of the limiter at full scale */
            CHECK(fabsf(db(most)) < 0.1f, "%s headphones, knob at %.2f: a full-level song is as loud as with Auto-Gain off (%+.2f dB)", who, open, db(most));
            board(knobs[k].code);
            knob(open, p);
            play(0.9f * lin(-10), 30);
            const float up = db(peak_of(p, NULL) / (0.9f * lin(-10) * open));
            CHECK(fabsf(up - db(0.6f / (0.9f * lin(-10)))) < 0.1f, "%s headphones, knob at %.2f: a song 10 dB down comes up as with the knob at its top (%+.2f dB)", who, open, up);
        }
        /* a quick turn down and up: the gain goes on as it was */
        board(knobs[k].code);
        knob(1.0f, p);
        play(0.9f * lin(-10), 30);
        const float before = peak_of(p, NULL) / (0.9f * lin(-10));
        float least = 9.0f, most = 0.0f;
        for (int b = 0; b < 1200; b++) { /* down to -20 dB within 20 blocks, stay, and up again */
            const float open = b < 20 ? powf(10.0f, -(float)b / 20.0f) : b < 500 ? 0.1f : b < 520 ? powf(10.0f, -(float)(520 - b) / 20.0f) : 1.0f;
            knob(open, p);
            level = 0.9f * lin(-10);
            const unsigned from = at;
            block();
            float top = 0, plain = 0;
            for (int i = 0; i < N; i++) {
                top = fmaxf(top, fabsf(buf[p * 2][i]));
                plain = fmaxf(plain, fabsf(song(from + (unsigned)i)) * open);
            }
            least = fminf(least, top / plain / before);
            most = fmaxf(most, top / plain / before);
        }
        CHECK(db(least) > -0.3f && db(most) < 0.3f, "%s headphones: a quick turn down and up leaves the gain where it was (%+.2f to %+.2f dB)", who, db(least), db(most));
        board(knobs[k].code);
        knob(0.0f, p);
        play(0.0005f, 10);
        CHECK(isfinite(peak_of(p, NULL)) && master_gain[p].gain <= 1.0001f, "%s headphones: a shut knob divides by nothing and pulls nothing up (gain %.3f)", who, master_gain[p].gain);
        knob_gain[p] = 1.0f;
        cue_volume = NULL;
    }
    /* The knob of the PRIME 2 and of the PRIME 4s is not in the software: nothing goes with it. */
    board("JC11\n");
    knob(0.25f, 2);
    knob_gain[2] = 1.0f;
    play(0.1810f, 14);
    CHECK(fabsf(db(peak_of(2, &exact) / 0.1810f)) < 0.01f && exact, "PRIME 4: its headphone knob is not in the software, and nothing goes with that volume");
    cue_volume = NULL;

    /* MASTER, Booth and the speakers' level where they are in the software: the same there. full: where a full-level song comes out with the knob at its top. */
    static const struct { const char *code, *file; int which, pair; float full, song; const char *name; } masters[] = {
        {"JP21", "JP21\n", 0, 0, 1.0f, 0.9f, "SC LIVE 4 MASTER"}, {"JP21", "JP21\n", 1, 1, 1.0f, 0.9f, "SC LIVE 4 Booth"},
        {"JP20", "JP20\n", 0, 0, 1.0f, 0.9f, "SC LIVE 2 MASTER"}, {"NH08", "NH08\n", 0, 0, 1.0f, 0.9f, "Mixstream Pro MASTER"},
        {"NH08S", "NH08S\n", 0, 0, 1.0f, 0.9f, "Mixstream Pro+ MASTER"}, {"NH10", "NH10\n", 0, 0, 1.0f, 0.9f, "Mixstream Pro Go MASTER"},
        {"JP24", "JP24\n", 0, 0, 1.0f, 0.9f, "PRIME 4 G2 MASTER"}, {"JP24", "JP24\n", 1, 2, 1.0f, 0.9f, "PRIME 4 G2 Booth"},
        {"RMZ2", "RMZ2\n", 0, 0, 0.5000f, 0.5000f, "SYSTEM ONE MASTER"}, {"RMZ2", "RMZ2\n", 1, 2, 0.5000f, 0.5000f, "SYSTEM ONE Booth"},
        {"JP21", "JP21\n", 2, 3, 1.0f, 0.9f, "SC LIVE 4 speakers"}, {"JP20", "JP20\n", 2, 3, 1.0f, 0.9f, "SC LIVE 2 speakers"},
    };
    for (unsigned k = 0; k < sizeof masters / sizeof *masters; k++) {
        const char *who = masters[k].name;
        const int p = masters[k].pair, which = masters[k].which;
        const float ref = masters[k].song, quiet = ref * lin(-10);
        static const float turns[] = {1.0f, 0.5f, 0.25f, 0.03f};
        for (unsigned t = 0; t < sizeof turns / sizeof *turns; t++) {
            const float open = turns[t];
            board(masters[k].file);
            assert(has_mixer(masters[k].code, fake_site.mixer_vt));
            turn(which, p, open);
            play(ref, 14);
            const float most = peak_of(p, &exact) / (ref * open);
            CHECK(fabsf(db(most)) < 0.1f, "%s at %.2f: a full-level song is as loud as with Auto-Gain off (%+.2f dB)", who, open, db(most));
            board(masters[k].file);
            turn(which, p, open);
            play(quiet, 30);
            const float up = db(peak_of(p, NULL) / (quiet * open));
            CHECK(fabsf(up - db(0.6f * masters[k].full / quiet)) < 0.1f, "%s at %.2f: a song 10 dB down comes up as with the knob at its top (%+.2f dB)", who, open, up);
        }
        board(masters[k].file);
        turn(which, p, 1.0f);
        play(quiet, 30);
        const float before = peak_of(p, NULL) / quiet;
        float least = 9.0f, most = 0.0f;
        for (int b = 0; b < 1200; b++) {
            const float open = b < 20 ? powf(10.0f, -(float)b / 20.0f) : b < 500 ? 0.1f : b < 520 ? powf(10.0f, -(float)(520 - b) / 20.0f) : 1.0f;
            turn(which, p, open);
            level = quiet;
            const unsigned from = at;
            block();
            float top = 0, plain = 0;
            for (int i = 0; i < N; i++) {
                top = fmaxf(top, fabsf(buf[p * 2][i]));
                plain = fmaxf(plain, fabsf(song(from + (unsigned)i)) * open);
            }
            least = fminf(least, top / plain / before);
            most = fmaxf(most, top / plain / before);
        }
        CHECK(db(least) > -0.3f && db(most) < 0.3f, "%s: a quick turn down and up leaves the gain where it was (%+.2f to %+.2f dB)", who, db(least), db(most));
        board(masters[k].file);
        turn(which, p, 0.0f);
        play(0.0005f, 10);
        CHECK(isfinite(peak_of(p, NULL)) && master_gain[p].gain <= 1.0001f, "%s: a shut knob divides by nothing and pulls nothing up (gain %.3f)", who, master_gain[p].gain);
        knob_gain[p] = 1.0f;
    }
    /* What it was before: with the speakers' level not followed, a mastered song on them at a quarter came out 9 dB louder with Auto-Gain on. */
    board("JP21\n");
    assert(has_mixer("JP21", fake_site.mixer_vt));
    turn(2, 3, 0.25f);
    ag_speaker.fader = NULL;
    play(0.9f, 30);
    got = db(peak_of(3, NULL) / (0.9f * 0.25f));
    CHECK(got > 8.0f, "SC LIVE 4 speakers at 0.25, their level not followed: this test hears the old fault (%+.2f dB)", got);
    knob_gain[3] = 1.0f;
    /* A knob turns only its own output: MASTER far down, the headphones and Booth stay as they were. */
    board("JP21\n");
    assert(has_mixer("JP21", fake_site.mixer_vt));
    turn(0, 0, 0.1f);
    turn(1, 1, 1.0f);
    play(0.75f, 14); /* under the limiter's knee, so that "as it was" is to the bit */
    int booth_exact;
    const float phones_at = db(peak_of(2, &exact) / 0.75f), booth_at = db(peak_of(1, &booth_exact) / 0.75f);
    CHECK(fabsf(phones_at) < 0.01f && exact && fabsf(booth_at) < 0.01f && booth_exact,
          "SC LIVE 4: MASTER down changes neither headphones (%+.3f dB, %s) nor Booth (%+.3f dB, %s)", phones_at, exact ? "to the bit" : "changed",
          booth_at, booth_exact ? "to the bit" : "changed");
    knob_gain[0] = 1.0f;
    /* Not the mixer this was made for: nothing of it is read. */
    board("JP21\n");
    assert(has_mixer("JP21", 0x999));
    CHECK(!ag_main.fader && !ag_booth.fader && !ag_speaker.fader, "a mixer of another class is left alone");
    /* The speakers' control is not where it was, or of another class: MASTER and Booth are followed all the same. */
    assert(has_mixer("JP21", fake_site.mixer_vt));
    CHECK(ag_main.fader && ag_booth.fader && ag_speaker.fader, "SC LIVE 4: MASTER, Booth and speakers are found");
    object(fake_speaker, 0x998);
    ag_seen = ag_looked = NULL;
    ag_knobs_look();
    ag_knobs_look();
    CHECK(ag_main.fader && ag_booth.fader && !ag_speaker.fader, "SC LIVE 4: speakers of another class are left alone, MASTER and Booth are not");
    CHECK(has_mixer("NH08", fake_site.mixer_vt) && ag_main.fader && !ag_speaker.fader, "Mixstream Pro: its speaker knob is not in the software");
    /* and the units whose MASTER is not in the software have none to look for */
    CHECK(!has_mixer("JC11", fake_site.mixer_vt) && !has_mixer("JP11", fake_site.mixer_vt), "PRIME 4 and PRIME GO: no MASTER knob to follow");
    ag_site = NULL;
    memset(&ag_main, 0, sizeof ag_main);
    memset(&ag_booth, 0, sizeof ag_booth);
    memset(&ag_speaker, 0, sizeof ag_speaker);

    /* PRIME GO and SYSTEM ONE take Main down and not the headphones. */
    board("JP11\n");
    play(0.4006f, 14);
    got = peak_of(1, NULL) / 0.4006f;
    CHECK(fabsf(got - 0.6f / 0.4006f) < 0.01f, "PRIME GO headphones: against full scale, as before (%.3f)", got);
    board("RMZ2\n");
    play(0.5000f, 14);
    got = peak_of(1, NULL) / 0.5000f;
    CHECK(fabsf(got - 0.6f / 0.5000f) < 0.01f, "SYSTEM ONE headphones: against full scale, as before (%.3f)", got);

    /* The units with nothing to spare are as before. */
    static const char *const flat[] = {"JP21\n", "JP20\n", "NH08\n", "NH08S\n", "NH10\n", "JP24\n"};
    for (unsigned k = 0; k < sizeof flat / sizeof *flat; k++) {
        board(flat[k]);
        play(0.25f, 14);
        const float low = peak_of(0, NULL) / 0.25f;
        play(0.94f, 14);
        const float top = peak_of(0, &exact);
        play(0.007f, 14);
        CHECK(fabsf(low - 2.4f) < 0.01f && top <= SC_LIM_CEIL && fabsf(peak_of(0, NULL) / 0.007f - 1.0f) < 1e-3f,
              "%.*s: as before (%.3f at -12 dB, top %.3f, nothing under -42 dBFS)", (int)strlen(flat[k]) - 1, flat[k], low, top);
    }

    unlink("/tmp/enginex-test-headroom-conf");
    unlink("/tmp/enginex-test-headroom-board");
    puts(failed ? "Auto-Gain headroom: FAIL" : "Auto-Gain against each unit's own full level: PASS");
    return failed != 0;
}
