/* #502 regression (armhf, like test_flanger_scope.c): the native beat phase must never band-limit PX.
 *
 * ChannelDJFx derives from PhaseHandler; its setPhase(double) calls Effect::setParameter(5, phase) on the active
 * effect every audio block while a deck plays. The phase climbs by frames / (60 * rate / BPM) per block (512 / 22050
 * on a JP21 at 120 BPM) and passes 1.0. #342 read those writes as FX Bands, so the PX wet went through an 18 kHz
 * high-pass at 0.998458, the last phase <= 1: every PX effect silent (Spiral and Pitch Echo only ducked the dry).
 *
 * This drives the production entry points only (the stock MIX dispatcher hook for challenges, claim and activation,
 * the Effect::setParameter hook for the phase, the Flanger process hook for audio), on the verified armhf owner
 * layout, and requires the output after a phase ramp to 0.998458 (and past it) to be the output of the same run
 * without the ramp, which itself must differ clearly from the dry signal (the PX effect is there). It uses no entry point that differs between r2 and this fix, so the same file fails on r2.
 *
 *   arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -Wl,-z,max-page-size=4096 \
 *       tools/ui-mod/test_px_phase_bands.c -ldl -lpthread -lm -o test_px_phase_bands
 */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include "test_fx_memory.h"
#include <assert.h>
#include <math.h>

static float stock_mix;
static unsigned stock_mix_calls, stock_renders;
static void mix_original(void *handler, const void *event) {
    (void)handler;
    memcpy(&stock_mix, (const char *)event + 0x0c, 4);
    ++stock_mix_calls;
}
static void flanger_original(void *self, float *const *in, int channels, uint32_t frames) {
    (void)self; (void)in; (void)channels; (void)frames;
    ++stock_renders;
}
static void setp_original(void *obj, int id, float value) { (void)obj; (void)id; (void)value; }

static uint32_t owner_vtable[4], effect_vtable[4], collection[3], effect_slot;
static unsigned char owner[0x2a0] __attribute__((aligned(8))), effect[0x30] __attribute__((aligned(8)));
static unsigned char handler[24] __attribute__((aligned(8)));
static const char flanger[] = "Flanger";
static float buf_l[128], buf_r[128];

static void mix_event(float value) {
    unsigned char event[64] = {0};
    memcpy(event + 0x0c, &value, 4);
    hook_fx_mix(handler, event);
}
static void set_param(int id, float value) { hook_px_set_param(effect + 4, id, value); } /* obj = effect + 4 */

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
    assert(px_carrier(owner) == effect && px_is_carrier(owner));
    dsp_originals[DSP_MIX] = (void *)mix_original;
    dsp_originals[DSP_FLANGER] = (void *)flanger_original;
    px_set_param_original = (void *)setp_original;
}

/* PX `mode` selected on unit 6 the way the QML does it (request, challenges A and B, saved Wet 0.7), then the deck
 * plays for 600 blocks of 128 frames with a 440 Hz tone. With `ramp`, every block carries the native phase:
 * k * 512 / 22050 (the JP21 trace at 120 BPM: 0.023220 .. 0.998458 at k = 43, then past 1.0). Blocks 300..599 of the
 * output go to `out` (the dry input to `dry`); `*bands` is the route's FX Bands afterwards. */
enum { KEEP = 300 * 128 };
static float out_ref[KEEP], out_ramp[KEEP], dry_keep[KEEP];
static void play(unsigned mode, int ramp, float *out, float *bands) {
    static unsigned serial;
    const unsigned unit = 5;
    fresh_routes();
    fx_selector_supported = 1;
    ++serial;
    unsigned a = 0x35800000u | (serial << 3) | unit, b = 0x36000000u | (serial << 3) | unit;
    assert(!sc_pfx_arm(unit, mode, a, b));
    sc_pfx_instance_prepare(&sc_pfx_routes[unit].dsp);
    unsigned calls = stock_mix_calls;
    mix_event(sc_pfx_float(a));
    mix_event(sc_pfx_float(b));
    assert(stock_mix_calls == calls && sc_pfx_live(&sc_pfx_routes[unit])); /* consumed; claimed and bound */
    mix_event(0.7f);                                                     /* the saved Wet: activation */
    assert(stock_mix == 1.0f && sc_pfx_routes[unit].native_override == 1);
    set_param(1, 0.6f);                                                  /* Feedback (Parameter, id 1) */
    float **buffers = (float **)(void *)(owner + 0x30 + 0xf8);
    unsigned renders = stock_renders;
    unsigned long long sample = 0;
    for (unsigned block = 0; block < 600; ++block) {
        if (ramp) set_param(5, (float)((double)(block + 1) * 512.0 / 22050.0)); /* PhaseHandler::setPhase */
        float dry[128];
        for (unsigned i = 0; i < 128; ++i, ++sample) {
            dry[i] = 0.25f * sinf(2.0f * 3.14159265f * 440.0f * (float)sample / 48000.0f);
            buf_l[i] = buf_r[i] = dry[i];
        }
        sc_pfx_instance_prepare(&sc_pfx_routes[unit].dsp);                /* the poll worker's bank preparation */
        hook_flanger(effect, buffers, (float *const *)2, 128);
        if (block >= 300)
            for (unsigned i = 0; i < 128; ++i) {
                out[(block - 300) * 128 + i] = buf_l[i];
                dry_keep[(block - 300) * 128 + i] = dry[i];
            }
    }
    assert(stock_renders == renders); /* PX rendered every block, never the stock Flanger */
    *bands = sc_pfx_float(__atomic_load_n(&sc_pfx_routes[unit].bands, __ATOMIC_ACQUIRE));
    fx_selector_supported = 0;
    fresh_routes();
}

/* #518: Space selected from the list did nothing to the ear. Its mix was the Color FX one, which keeps the track in place
 * and only adds a wash around the knob's centre, and a Beat FX unit sits there (Rate 1 beat): at full Wet the output was
 * the dry track with the wash 11 dB under it. At every Rate the native dispatcher sends (0..10) and full Wet the track must be
 * gone from the output and the wash within 8 dB of it. Same entry points as above, so the same file fails on r3. */
static void space_audible(void) {
    static unsigned serial = 0x1000;
    const unsigned unit = 2;
    float **buffers = (float **)(void *)(owner + 0x30 + 0xf8);
    for (int rate = 0; rate <= 10; ++rate) {
        fresh_routes();
        fx_selector_supported = 1;
        ++serial;
        unsigned a = 0x35800000u | (serial << 3) | unit, b = 0x36000000u | (serial << 3) | unit;
        assert(!sc_pfx_arm(unit, SC_PFX_SPACE, a, b));
        mix_event(sc_pfx_float(a));
        mix_event(sc_pfx_float(b));
        mix_event(1.0f);
        set_param(1, 0.5f);
        set_param(3, (float)rate);
        uint32_t random = 1234567;
        float low = 0;
        double dd = 0, od = 0, oo = 0;
        for (unsigned block = 0; block < 600; ++block) {
            float dry[128];
            for (unsigned i = 0; i < 128; ++i) {
                random = random * 1664525u + 1013904223u;
                low += 0.15f * ((float)(int32_t)random / 2147483648.0f - low); /* noise with a music-like tilt */
                dry[i] = buf_l[i] = buf_r[i] = 0.8f * low;
            }
            sc_pfx_instance_prepare(&sc_pfx_routes[unit].dsp);
            hook_flanger(effect, buffers, (float *const *)2, 128);
            if (block >= 200)
                for (unsigned i = 0; i < 128; ++i) {
                    dd += (double)dry[i] * dry[i]; od += (double)buf_l[i] * dry[i]; oo += (double)buf_l[i] * buf_l[i];
                }
        }
        double track = od / dd, wash = 10 * log10((oo - od * track) / dd);
        printf("test_px_phase_bands Space full Wet, Rate %2d: track %.2f, wash %+5.1f dB (rel. dry)\n", rate, track, wash);
        fflush(stdout);
        assert(fabs(track) < 0.25);
        assert(wash > -8.0 && wash < 3.0);
    }
    fx_selector_supported = 0;
    fresh_routes();
}

int main(void) {
    setup();
    static const struct { unsigned mode; const char *name; } modes[] = {
        {SC_PFX_SPIRAL, "Spiral"}, {SC_PFX_PITCH_ECHO, "Pitch Echo"}, {SC_PFX_DUB_ECHO, "Dub Echo"}, {SC_PFX_SPACE, "Space"} };
    for (unsigned m = 0; m < sizeof modes / sizeof *modes; ++m) {
        float bands_ref = 0, bands_ramp = 0;
        play(modes[m].mode, 0, out_ref, &bands_ref);
        play(modes[m].mode, 1, out_ramp, &bands_ramp);
        double dry_e = 0, effect = 0, diff = 0;
        for (unsigned i = 0; i < KEEP; ++i) {
            dry_e += (double)dry_keep[i] * dry_keep[i];
            effect += ((double)out_ref[i] - dry_keep[i]) * ((double)out_ref[i] - dry_keep[i]);
            diff += ((double)out_ramp[i] - out_ref[i]) * ((double)out_ramp[i] - out_ref[i]);
        }
        printf("test_px_phase_bands %-10s effect(no phase)=%+6.1f dB  phase-ramp change=%+7.1f dB (rel. dry)  bands=%.6f\n",
               modes[m].name, 10 * log10(effect / dry_e), 10 * log10(diff / dry_e + 1e-30), bands_ramp);
        fflush(stdout);
        assert(effect > 0.01 * dry_e);   /* the PX effect is there to begin with (> -20 dB of the dry) */
        assert(bands_ramp == 0.5f);      /* the beat phase is not FX Bands: ALL BANDS */
        assert(diff < 1e-4 * effect);    /* and the phase leaves the PX output as it was */
    }
    space_audible();
    puts("test_px_phase_bands PASS (beat phase ramp to 0.998458 leaves PX at ALL BANDS; wet survives)");
    return 0;
}
