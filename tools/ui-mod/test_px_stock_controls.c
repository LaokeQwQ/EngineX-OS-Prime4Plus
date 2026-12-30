/* #342 on Engine 5.4.0 (armhf, like test_px_phase_bands.c): the deck's Beats, Feedback and Frequency reach every PX effect.
 *
 * Engine 5.4.0 sends no RateChange and no ParameterChange event. It writes the controls into the stock effect object, here the
 * Flanger PX borrows, at the offsets px_layout_sites proves. This drives the production entry points only (the stock MIX
 * dispatcher hook for the handshake, the Flanger process hook for audio) on a carrier with those words, the way the JP11 Engine
 * leaves them, moves the words as the controls do and measures the sound: echo times, tails, the Slip Roll loop, the sweep, the
 * bands, and that no change of beats, tempo or loop length clicks. On the base every number stays the same whatever moves.
 *
 *   arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -Wl,-z,max-page-size=4096 \
 *       tools/ui-mod/test_px_stock_controls.c -ldl -lpthread -lm -o test_px_stock_controls
 *   ./test_px_stock_controls [<stock 5.4.0 Engine> <stock 5.4.0-sclive4 Engine>]
 */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include "test_fx_memory.h"
#include <math.h>

#define RATE 44100 /* the all-in-ones' units */
#define BLOCK 512
static int failures;
#define CHECK(ok, ...) do { int ok_ = (ok); printf("%s ", ok_ ? "ok  " : "FAIL"); printf(__VA_ARGS__); putchar('\n'); fflush(stdout); failures += !ok_; } while (0)

static float stock_mix;
static void mix_original(void *handler, const void *event) { (void)handler; memcpy(&stock_mix, (const char *)event + 0x0c, 4); }
static void flanger_original(void *self, float *const *in, int channels, uint32_t frames) { (void)self; (void)in; (void)channels; (void)frames; }

static uint32_t owner_vtable[4], effect_vtable[4], collection[3], effect_slot;
static unsigned char owner[0x2a0] __attribute__((aligned(8))), effect[0x260] __attribute__((aligned(8)));
static unsigned char handler[24] __attribute__((aligned(8)));
static const char flanger[] = "Flanger";
static float buf_l[BLOCK], buf_r[BLOCK];
static struct sc_pfx_route *route;
static unsigned long long clock_frames;

static void put(unsigned at, float v) { memcpy(effect + at, &v, 4); }
static void beats(float v) { put(0x208, v); }
static void tempo(float v) { put(0x204, v); }
static void feedback(float v) { put(0x21c, v); }
static float px_word_of(unsigned at) { float v; memcpy(&v, effect + at, 4); return v; }
static void frequency(float v) { /* djfx::DualFilter as its low-pass / high-pass / off setters leave it */
    effect[0x70] = v >= 0.495f && v <= 0.505f;
    if (effect[0x70]) return;
    effect[0x110] = v < 0.5f;
    if (v < 0.5f) put(0x11c, 2 * v); else put(0x13c, 2 * (v - 0.5f));
}
static void mix_event(float value) {
    unsigned char event[64] = {0};
    memcpy(event + 0x0c, &value, 4);
    hook_fx_mix(handler, event);
}
static void setup(void) {
    uint32_t word; unsigned length = 7;
    px_engine_base = 0; px_vtable_rva = (uintptr_t)owner_vtable; px_flanger_rva = 0x1234;
    effect_vtable[2] = 0x1234;
    word = (uint32_t)(uintptr_t)owner_vtable; memcpy(owner, &word, 4);
    word = (uint32_t)(uintptr_t)collection; memcpy(owner + 0x28, &word, 4);
    word = (uint32_t)(uintptr_t)flanger; memcpy(owner + 0x294, &word, 4); memcpy(owner + 0x298, &length, 4);
    effect_slot = (uint32_t)(uintptr_t)effect;
    collection[1] = (uint32_t)(uintptr_t)&effect_slot; collection[2] = collection[1] + 4;
    word = (uint32_t)(uintptr_t)effect_vtable; memcpy(effect, &word, 4);
    word = (uint32_t)(uintptr_t)flanger; memcpy(effect + 0x28, &word, 4); memcpy(effect + 0x2c, &length, 4);
    word = (uint32_t)(uintptr_t)owner; memcpy(handler + 0x0c, &word, 4);
    float **buffers = (float **)(void *)(owner + 0x30 + 0xf8);
    buffers[0] = buf_l; buffers[1] = buf_r;
    dsp_originals[DSP_MIX] = (void *)mix_original;
    dsp_originals[DSP_FLANGER] = (void *)flanger_original;
#ifndef PX_BASE /* the base has no such switch: there the same file shows the fault */
    px_layout_known = 1;
#endif
    put(0x1e4, RATE);
}
/* A PX effect chosen from the list: request, both challenges, the saved Wet. */
static void choose(unsigned mode, float wet) {
    static unsigned serial;
    const unsigned unit = 2;
    fresh_routes();
    route = &sc_pfx_routes[unit];
    fx_selector_supported = 1;
    ++serial;
    unsigned a = 0x35800000u | (serial << 3) | unit, b = 0x36000000u | (serial << 3) | unit;
    sc_pfx_arm(unit, mode, a, b);
    sc_pfx_instance_prepare(&route->dsp);
    sc_ms_prepare(&route->dsp.ms); /* as fx_selector_poll_mode does when it arms the unit */
    mix_event(sc_pfx_float(a)); mix_event(sc_pfx_float(b)); mix_event(wet);
    tempo(120); beats(1); feedback(0.8f); frequency(0.5f);
}
/* Render n frames of `in(t)`, keep the left output. */
static float out[RATE * 12];
static unsigned play(float (*in)(unsigned long long), unsigned n, void (*at)(unsigned)) {
    unsigned done = 0;
    while (done + BLOCK <= n) {
        if (at) at(done);
        for (unsigned i = 0; i < BLOCK; ++i) buf_l[i] = buf_r[i] = in(clock_frames + i);
        sc_pfx_instance_prepare(&route->dsp);
        hook_flanger(effect, (float **)(void *)(owner + 0x30 + 0xf8), (float *const *)2, BLOCK);
        memcpy(out + done, buf_l, sizeof buf_l);
        done += BLOCK; clock_frames += BLOCK;
    }
    return done;
}
static float silence(unsigned long long t) { (void)t; return 0; }
static unsigned long long burst_at;
static float burst(unsigned long long t) { return t >= burst_at && t < burst_at + 64 ? 0.5f * sinf((float)(t - burst_at) * 0.35f) : 0; }
static float noise(unsigned long long t) {
    uint32_t x = (uint32_t)t * 2654435761u; x ^= x >> 15; x *= 2246822519u; x ^= x >> 13; x *= 3266489917u; x ^= x >> 16;
    return 0.3f * ((float)(int32_t)x / 2147483648.0f);
}
static float sine(unsigned long long t) { return 0.3f * sinf((float)(t % RATE) * (2.0f * 3.14159265f * 200.0f / RATE)); }
static double energy(double from_ms, double to_ms) {
    double e = 0;
    for (unsigned i = (unsigned)(from_ms * RATE / 1000); i < (unsigned)(to_ms * RATE / 1000); ++i) e += (double)out[i] * out[i];
    return e;
}
/* The middle of what sounds around `want` (a pitch shifter sounds a burst twice, up to 47 ms apart), amplitude weighted, in ms after the burst. */
static double repeat_ms(double want) {
    double m = 0, w = 0, half = 0.3 * want < 60 ? 0.3 * want : 60;
    for (unsigned i = (unsigned)((want - half) * RATE / 1000); i < (unsigned)((want + half) * RATE / 1000); ++i) {
        double a = fabs(out[i]); if (a < 0.002) continue;
        m += a * (i - 32); w += a;
    }
    return w ? m / w * 1000 / RATE : 0;
}
static void hear_burst(float seconds) {
    float was = px_word_of(0x21c);
    feedback(0); play(silence, RATE * 10, NULL); /* the repeats of the burst before are gone */
    feedback(was); play(silence, RATE / 4, NULL);
    burst_at = clock_frames;
    play(burst, (unsigned)(seconds * RATE), NULL);
}

static void test_echo(unsigned mode, const char *name) {
    static const struct { float bpm, beats; } set[] = { {120, 0.5f}, {120, 1}, {120, 2}, {140, 0.75f}, {90, 0.25f}, {174, 4} };
    choose(mode, 1.0f); play(silence, RATE / 4, NULL);
    for (unsigned i = 0; i < sizeof set / sizeof *set; ++i) {
        tempo(set[i].bpm); beats(set[i].beats);
        double want = set[i].beats * 60000.0 / set[i].bpm;
        hear_burst((float)(want / 1000 * 1.4 + 0.2));
        double got = repeat_ms(want);
        CHECK(fabs(got - want) < 4.0 + 0.005 * want, "%s: %.4g beats at %.0f BPM = %.0f ms, first repeat at %.0f ms", name, set[i].beats, set[i].bpm, want, got);
    }
    tempo(120); beats(0.5f);
    double tail[2];
    for (int k = 0; k < 2; ++k) {
        feedback(k ? 0.0f : 0.8f);
        play(silence, RATE * 3, NULL);
        hear_burst(1.6f);
        tail[k] = 10 * log10(energy(890, 1110) / energy(180, 320) + 1e-12);
    }
    CHECK(tail[1] < tail[0] - 6, "%s: the fourth repeat against the first: %.0f dB at Feedback 80 %%, %.0f dB at 0 %%", name, tail[0], tail[1]);
}
/* Time in milliseconds (Settings): the echo comes after that many, at the unit's own rate and whatever Beats says. */
static void test_fixed_ms(void) {
    choose(SC_PFX_DUB_ECHO, 1.0f);
    __atomic_store_n(&pfx_time_ms, 300, __ATOMIC_RELEASE);
    static const float moved[2] = { 1, 0.25f };
    for (int k = 0; k < 2; ++k) {
        beats(moved[k]);
        hear_burst(1.0f);
        double got = repeat_ms(300);
        CHECK(fabs(got - 300) < 5, "Dub Echo at a fixed 300 ms, Beats %.4g: first repeat at %.0f ms", moved[k], got);
    }
    __atomic_store_n(&pfx_time_ms, 0, __ATOMIC_RELEASE);
}
/* The same for the two echoes that shift the pitch: their reader is half a window ahead on average, which a time in ms has to take back as a beat does. */
static void test_fixed_ms_pitch(void) {
    static const struct { unsigned mode; const char *name; } echoes[] = { {SC_PFX_SPIRAL, "Spiral"}, {SC_PFX_PITCH_ECHO, "Pitch Echo"} };
    static const unsigned times[] = { 300, 700 };
    for (int e = 0; e < 2; ++e) {
        choose(echoes[e].mode, 1.0f); play(silence, RATE / 4, NULL);
        for (int k = 0; k < 2; ++k) {
            __atomic_store_n(&pfx_time_ms, times[k], __ATOMIC_RELEASE);
            tempo(120); beats(1);
            hear_burst((float)times[k] / 1000 * 1.4f + 0.2f);
            double got = repeat_ms(times[k]);
            CHECK(fabs(got - times[k]) < 4.0 + 0.005 * times[k], "%s at a fixed %u ms: first repeat at %.0f ms", echoes[e].name, times[k], got);
        }
    }
    __atomic_store_n(&pfx_time_ms, 0, __ATOMIC_RELEASE);
}
static double loop_ms(void) { /* the first strong return of the noise to itself in the last 3 s */
    const unsigned from = RATE, n = RATE;
    double e = 0; for (unsigned i = 0; i < n; ++i) e += (double)out[from + i] * out[from + i];
    for (unsigned lag = RATE / 50; lag < 2 * RATE; ++lag) {
        double c = 0;
        for (unsigned i = 0; i < n; i += 7) c += (double)out[from + i] * out[from + i + lag];
        if (c * 7 > 0.8 * e) return 1000.0 * lag / RATE;
    }
    return 0;
}
static void test_roll(void) {
    static const struct { float bpm, beats; } set[] = { {120, 0.25f}, {120, 1}, {120, 0.5f}, {128, 2}, {128, 0.0625f} };
    choose(SC_PFX_SLIP_ROLL, 1.0f);
    for (unsigned i = 0; i < sizeof set / sizeof *set; ++i) {
        tempo(set[i].bpm); beats(set[i].beats);
        double want = set[i].beats * 60000.0 / set[i].bpm;
        play(noise, RATE * 2, NULL); /* a longer piece is recorded first */
        play(noise, RATE * 4, NULL);
        double got = loop_ms();
        CHECK(fabs(got - want) < 0.05, "Slip Roll: %.4g beats at %.0f BPM = %.2f ms, loop %.2f ms", set[i].beats, set[i].bpm, want, got);
    }
}
static void test_sweep(void) {
    static const struct { float bpm, beats; } set[] = { {120, 1}, {120, 4}, {150, 0.5f} };
    choose(SC_PFX_FLANGER, 1.0f);
    for (unsigned i = 0; i < sizeof set / sizeof *set; ++i) {
        tempo(set[i].bpm); beats(set[i].beats);
        play(noise, BLOCK, NULL);
        double want = set[i].beats * 60000.0 / set[i].bpm;
        unsigned blocks = (unsigned)(want * RATE / 1000 / 16 / BLOCK) + 1; /* well under a sweep */
        float before = route->dsp.bank[route->dsp.current - 1].fl_phase;
        for (unsigned k = 0; k < blocks; ++k) play(noise, BLOCK, NULL);
        float moved = route->dsp.bank[route->dsp.current - 1].fl_phase - before;
        if (moved < 0) moved += 1;
        double got = blocks * BLOCK * 1000.0 / RATE / moved;
        CHECK(fabs(got - want) < 0.01 * want, "Jet Flanger: %.4g beats at %.0f BPM = %.0f ms, one sweep %.0f ms", set[i].beats, set[i].bpm, want, got);
    }
}
static double band(double hz) { /* Goertzel over the last second */
    double w = 2 * 3.14159265358979 * hz / RATE, c = 2 * cos(w), a = 0, b = 0;
    for (unsigned i = RATE; i < 2 * RATE; ++i) { /* Hann: the loud lows must not leak into a band that is 40 dB down */
        double t = out[i] * (0.5 - 0.5 * cos(2 * 3.14159265358979 * (i - RATE) / RATE)) + c * a - b; b = a; a = t;
    }
    return a * a + b * b - c * a * b;
}
static double level(double hz) { double e = 0; for (int k = -20; k <= 20; ++k) e += band(hz * (1 + k * 0.01)); return 10 * log10(e); }
static void test_bands(unsigned mode, const char *name) {
    choose(mode, 1.0f);
    beats(0.5f);
    static const double at[4] = { 150, 700, 2500, 9000 };
    double all[4], low[4], high[4];
    frequency(0.5f); play(noise, RATE, NULL); play(noise, RATE * 2, NULL); for (int k = 0; k < 4; ++k) all[k] = level(at[k]);
    frequency(0.2f); play(noise, RATE, NULL); play(noise, RATE * 2, NULL); for (int k = 0; k < 4; ++k) low[k] = level(at[k]);
    frequency(0.8f); play(noise, RATE, NULL); play(noise, RATE * 2, NULL); for (int k = 0; k < 4; ++k) high[k] = level(at[k]);
    /* stock's 2-pole corners, as the deck names them: "< 664 Hz" and "> 1.8 kHz" */
    CHECK(fabs(low[0] - all[0]) < 4 && low[2] - all[2] < -17 && low[3] - all[3] < -35, "%s: Frequency < 664 Hz: %+.0f %+.0f %+.0f %+.0f dB", name,
          low[0] - all[0], low[1] - all[1], low[2] - all[2], low[3] - all[3]);
    CHECK(high[0] - all[0] < -30 && high[1] - all[1] < -10 && fabs(high[3] - all[3]) < 4, "%s: Frequency > 1.8 kHz: %+.0f %+.0f %+.0f %+.0f dB", name,
          high[0] - all[0], high[1] - all[1], high[2] - all[2], high[3] - all[3]);
}
/* What the deck starts with (Feedback 80 %, full Wet, each effect's own beats) and Feedback at its end: about as loud as the track. */
static float music(unsigned long long t) { static float low; low += 0.15f * (noise(t) / 0.3f - low); return 0.8f * low; }
static void test_level(unsigned mode, const char *name, float start_beats) {
    double level[2];
    for (int k = 0; k < 2; ++k) {
        choose(mode, 1.0f);
        beats(start_beats); feedback(k ? 1.0f : 0.8f);
        play(music, RATE * 4, NULL);
        unsigned n = play(music, RATE * 3, NULL);
        double e = 0, d = 0; unsigned long long from = clock_frames - n;
        for (unsigned i = 0; i < n; ++i) { e += (double)out[i] * out[i]; float x = music(from + i); d += (double)x * x; }
        level[k] = 10 * log10(e / d);
    }
    CHECK(level[0] > -6 && level[0] < 4 && level[1] < 6, "%s at full Wet: %+.1f dB against the track at Feedback 80 %%, %+.1f dB at 100 %%", name, level[0], level[1]);
}
/* Beats, tempo and Feedback moved while a 200 Hz tone goes through: no step larger than the tone itself could make. */
static void moves(unsigned done) {
    static const float list[8] = { 1, 0.25f, 2, 0.5f, 0.0625f, 4, 0.75f, 1 };
    unsigned k = done / (RATE / 2);
    beats(list[k & 7]);
    tempo(120.0f + 6.0f * sinf((float)done / RATE)); /* a pitch fader on the move */
    feedback(0.8f);
}
static void test_clicks(unsigned mode, const char *name, float limit) {
    choose(mode, 1.0f);
    play(sine, RATE * 2, NULL);
    unsigned n = play(sine, RATE * 8, moves);
    float worst = 0, bend = 0; unsigned where = 0;
    for (unsigned i = 2; i < n; ++i) {
        float step = fabsf(out[i] - out[i - 1]), b = fabsf(out[i] - 2 * out[i - 1] + out[i - 2]);
        if (step > worst) { worst = step; where = i; }
        if (b > bend) bend = b;
    }
    CHECK(worst < limit, "%s: beats and tempo on the move: largest step %.4f at %.2f s (limit %.3f), bend %.4f", name, worst, (double)where / RATE, limit, bend);
}
#ifndef PX_BASE
/* Row 782: a word that moves by itself (the beat phase and what it drives) never becomes a control. */
static void test_own_motion(void) {
    choose(SC_PFX_DUB_ECHO, 1.0f);
    struct px_controls a, b;
    px_stock_controls(effect, &a);
    for (unsigned at = 0x118; at <= 0x1cc; at += 4) if (at != 0x11c && at != 0x13c) put(at, 0.77f); /* the filter's states and smoothers */
    for (unsigned at = 0x1e8; at <= 0x200; at += 4) put(at, 0.77f);                                 /* sweep phase, delay lengths */
    put(0x218, 0.77f);                                                                              /* Feedback's smoother */
    px_stock_controls(effect, &b);
    CHECK(!memcmp(&a, &b, sizeof a), "nothing that moves by itself is read as a control");
    put(0x204, NAN); put(0x21c, NAN); effect[0x70] = 0; put(0x11c, NAN); put(0x13c, INFINITY);
    int known = px_stock_controls(effect, &b);
    CHECK(known && b.beat_ms > 0 && b.beat_ms < 1e6f && b.parameter >= 0 && b.parameter <= 1 && b.bands >= 0 && b.bands <= 1, "values that are not numbers give usable controls");
    put(0x208, NAN); CHECK(!px_stock_controls(effect, &b), "no beats: not read");
}
#endif

#ifndef PX_BASE
/* The offsets are Engine's own: every store px_layout_sites names is there, in the build whose column it is. */
static void test_layout(const char *path, unsigned column) {
    FILE *f = fopen(path, "rb");
    if (!f) { CHECK(0, "%s: cannot be read", path); return; }
    fseek(f, 0, SEEK_END); long size = ftell(f); rewind(f);
    unsigned char *b = malloc((size_t)size);
    unsigned good = 0, rows = sizeof px_layout_sites / sizeof *px_layout_sites;
    if (b && fread(b, 1, (size_t)size, f) == (size_t)size) {
        const ElfW(Ehdr) *e = (const void *)b;
        for (unsigned i = 0; i < rows; ++i)
            for (unsigned k = 0; k < e->e_phnum; ++k) {
                const ElfW(Phdr) *p = (const void *)(b + e->e_phoff + k * e->e_phentsize);
                uint32_t at = px_layout_sites[i][column];
                if (p->p_type == PT_LOAD && at >= p->p_vaddr && at + 4 <= p->p_vaddr + p->p_filesz)
                    good += !memcmp(b + p->p_offset + (at - p->p_vaddr), &px_layout_sites[i][2], 4);
            }
    }
    CHECK(good == rows, "%s: %u of %u layout stores", path, good, rows);
    free(b); fclose(f);
}
#endif

/* Arguments: the stock 5.4.0 Engine of the first generation and the 5.4.0-sclive4 one (optional together). */
int main(int argc, char **argv) {
    (void)argc; (void)argv;
#ifndef PX_BASE
    if (argc > 2) { test_layout(argv[1], 0); test_layout(argv[2], 1); }
#endif
    setup();
    test_echo(SC_PFX_SPIRAL, "Spiral");
    test_echo(SC_PFX_PITCH_ECHO, "Pitch Echo");
    test_echo(SC_PFX_DUB_ECHO, "Dub Echo");
    test_fixed_ms();
    test_roll();
    test_sweep();
    test_bands(SC_PFX_SPIRAL, "Spiral");
    test_bands(SC_PFX_SPACE, "Space");
    test_level(SC_PFX_SPIRAL, "Spiral", 1);
    test_level(SC_PFX_PITCH_ECHO, "Pitch Echo", 1);
    test_level(SC_PFX_SLIP_ROLL, "Slip Roll", 0.25f);
    test_level(SC_PFX_DUB_ECHO, "Dub Echo", 0.25f);
    test_level(SC_PFX_SPACE, "Space", 1);
    test_level(SC_PFX_FLANGER, "Jet Flanger", 4);
    test_clicks(SC_PFX_SPIRAL, "Spiral", 0.06f);
    test_clicks(SC_PFX_PITCH_ECHO, "Pitch Echo", 0.06f);
    test_clicks(SC_PFX_DUB_ECHO, "Dub Echo", 0.06f);
    test_clicks(SC_PFX_SLIP_ROLL, "Slip Roll", 0.06f);
    test_clicks(SC_PFX_FLANGER, "Jet Flanger", 0.12f);
    test_clicks(SC_PFX_SPACE, "Space", 0.06f);
#ifndef PX_BASE
    test_own_motion();
#endif
    test_fixed_ms_pitch(); /* last: the tests above play what they played before */
    printf("test_px_stock_controls %s (%d failures)\n", failures ? "FAIL" : "PASS", failures);
    return failures != 0;
}
