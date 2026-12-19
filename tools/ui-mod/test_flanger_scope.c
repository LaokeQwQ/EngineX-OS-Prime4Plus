/* Native armhf on the build host: preserve the old opaque third argument and makeup
 * for every build/board outside the verified PX scope. */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>

static float *const *expected_output;
static unsigned calls;
static void stock(void *self, float *const *in, float *const *out, uint32_t frames) {
    assert(self && out == expected_output);
    ++calls;
    for (unsigned i = 0; i < frames; ++i) { in[0][i] *= 0.25f; in[1][i] *= 0.25f; }
}

static void transition_original(void *handler, const void *event) { (void)handler; (void)event; }
static void *rate_handler;
static const void *rate_event;
static unsigned rate_calls;
static void rate_original(void *handler, const void *event) {
    assert(handler == rate_handler && event == rate_event);
    ++rate_calls;
}
static void rate_destroy(void *owner) { assert(owner); }
static void test_px_rate_events(void) {
    int owner[2], effect[2];
    unsigned char handler[24] = {0}, event[40] = {0}, saved[40];
    const char *name = "Flanger";
    unsigned length = 7, index = 2;
    uint32_t address = (uint32_t)(uintptr_t)&owner[0];
    memcpy(handler + 12, &address, 4);
    memcpy(event + 8, &name, 4); memcpy(event + 12, &length, 4);
    memcpy(event + 36, &index, 4);
    memset(px_rates, 0, sizeof px_rates);
    memset(sc_pfx_routes, 0, sizeof sc_pfx_routes);
    px_rate_original = (void *)rate_original;
    rate_handler = handler; rate_event = event; rate_calls = 0;
    fx_selector_supported = 1;
    hook_px_rate(handler, event); /* Arrives before the binding handshake. */
    assert(px_rate_value(&owner[0]) == 0.2f);
    for (unsigned u = 0; u < 2; ++u) {
        sc_pfx_select(u, u + 1); assert(sc_pfx_bind(u, &owner[u], &effect[u]));
        sc_pfx_control(&owner[u], 0, 0.7f); sc_pfx_control(&owner[u], 1, 0.4f);
        sc_pfx_control(&owner[u], 2, 0.6f);
    }
    for (index = 0; index <= 10; ++index) {
        memcpy(event + 36, &index, 4); memcpy(saved, event, sizeof saved);
        hook_px_rate(handler, event);
        assert(!memcmp(event, saved, sizeof event));
        assert(sc_pfx_float(sc_pfx_routes[0].time) == (float)index / 10.0f);
        assert(sc_pfx_float(sc_pfx_routes[1].time) == 0.6f);
        assert(sc_pfx_float(sc_pfx_routes[0].parameter) == 0.4f);
        assert(sc_pfx_float(sc_pfx_routes[0].mix) == 0.7f);
    }
    index = UINT32_MAX; memcpy(event + 36, &index, 4);
    hook_px_rate(handler, event);
    assert(sc_pfx_float(sc_pfx_routes[0].time) == 1.0f);
    name = "Reverb"; length = 6; index = 0;
    memcpy(event + 8, &name, 4); memcpy(event + 12, &length, 4);
    memcpy(event + 36, &index, 4);
    hook_px_rate(handler, event); /* Stock names are forwarded without a PX write. */
    assert(sc_pfx_float(sc_pfx_routes[0].time) == 1.0f);
    fx_selector_supported = 0;
    name = "Flanger"; length = 7;
    memcpy(event + 8, &name, 4); memcpy(event + 12, &length, 4);
    hook_px_rate(handler, event);
    assert(sc_pfx_float(sc_pfx_routes[0].time) == 1.0f && rate_calls == 15);
    px_destructor_original = (void *)rate_destroy;
    hook_px_destroy(&owner[0]);
    assert(px_rate_value(&owner[0]) == 0.5f && !sc_pfx_routes[0].bound);
    puts("test_px_rate_events PASS (11 indices, prebind, isolation, passthrough, destruction)");
}
static double render_px_rate(unsigned index) {
    int owner, effect;
    unsigned char handler[24] = {0}, event[40] = {0};
    const char *name = "Flanger";
    unsigned length = 7;
    uint32_t address = (uint32_t)(uintptr_t)&owner;
    memcpy(handler + 12, &address, 4);
    memcpy(event + 8, &name, 4); memcpy(event + 12, &length, 4);
    memcpy(event + 36, &index, 4);
    memset(px_rates, 0, sizeof px_rates);
    memset(sc_pfx_routes, 0, sizeof sc_pfx_routes);
    sc_pfx_select(0, SC_PFX_SPIRAL); assert(sc_pfx_bind(0, &owner, &effect));
    sc_pfx_control(&owner, 0, 0.7f); sc_pfx_control(&owner, 1, 0.4f);
    rate_handler = handler; rate_event = event;
    fx_selector_supported = 1;
    hook_px_rate(handler, event);
    struct sc_pfx_route *r = &sc_pfx_routes[0];
    sc_pfx_activate(r);
    double energy = 0;
    for (unsigned block = 0; block < 750; ++block) {
        float l[128], right[128]; float *in[] = {l, right};
        for (unsigned i = 0; i < 128; ++i)
            l[i] = right[i] = (float)((int)((block * 128 + i) % 1009) - 504) / 4096.0f;
        r->input_a = in;
        sc_pfx_instance_prepare(&r->dsp);
        if (pfx_time_ms) sc_ms_prepare(&r->dsp.ms);
        hook_flanger(&effect, in, (float *const *)2, 128);
        for (unsigned i = 0; i < 128; ++i) energy += (double)l[i] * l[i];
    }
    fx_selector_supported = 0;
    return energy;
}
static void test_px_ms_render(void) {
    pfx_time_ms = 10;
    double a = render_px_rate(1), b = render_px_rate(9);
    pfx_time_ms = 4000;
    double longer = render_px_rate(1), again = render_px_rate(9);
    printf("ms energies %.17g %.17g %.17g %.17g\n", a, b, longer, again);
    fflush(stdout);
    assert(a == b && longer == again && a != longer);
    pfx_time_ms = 0;
    puts("test_px_ms_render PASS (fixed ms independent of native Rate; 10/4000 ms)");
}
static void test_px_rate_render(void) {
    /* Fresh state and identical Parameter/input: a warmed delay must not make
     * an ignored Rate event appear to modulate the production process hook. */
    double a = render_px_rate(1), b = render_px_rate(9), again = render_px_rate(1);
    double difference = a - b;
    assert(a == again && difference * difference > 0.000001);
    puts("test_px_rate_render PASS (fresh-state production event-to-audio path)");
}
static void test_px_off_on_reset(void) {
    int owner, effect;
    unsigned char handler[24] = {0}, event[64] = {0};
    uint32_t address = (uint32_t)(uintptr_t)&owner;
    memcpy(handler + 12, &address, 4);
    memset(sc_pfx_routes, 0, sizeof sc_pfx_routes);
    sc_pfx_select(0, 1); assert(sc_pfx_bind(0, &owner, &effect));
    fx_selector_supported = 1;
    dsp_originals[DSP_TURN_OFF] = dsp_originals[DSP_TURN_ON] = dsp_originals[DSP_ENABLE] = (void *)transition_original;
    hook_fx_turn_off(handler, event); hook_fx_turn_on(handler, event); hook_fx_enable(handler, event);
    assert(sc_pfx_routes[0].reset_epoch == 2); /* ENABLE must preserve delay tails */
    fx_selector_supported = 0;
    puts("test_px_off_on_reset PASS");
}

static void test_double_reset_dry(void) {
    int owner, effect;
    float l[128], right[128], dry_l[128], dry_r[128];
    float *in[] = {l, right};
    memset(sc_pfx_routes, 0, sizeof sc_pfx_routes);
    struct sc_pfx_route *r = &sc_pfx_routes[0];
    sc_pfx_select(0, 1); assert(sc_pfx_bind(0, &owner, &effect));
    r->input_a = in; r->mix = sc_pfx_bits(0.8f); r->parameter = sc_pfx_bits(0.5f);
    sc_pfx_activate(r); sc_pfx_instance_prepare(&r->dsp);
    fx_selector_supported = 1;
    unsigned before = calls;
    /* Initial render, then two resets in consecutive 128-frame blocks. No
     * prepare between them: both banks become DIRTY on the second reset. */
    for (unsigned block = 0; block < 4; ++block) {
        for (unsigned i = 0; i < 128; ++i) {
            l[i] = dry_l[i] = (float)((int)i - 64) / 512.0f;
            right[i] = dry_r[i] = (float)((int)i - 32) / 512.0f;
        }
        if (block == 1 || block == 2) sc_pfx_reset_owner(&owner);
        hook_flanger(&effect, in, (float *const *)2, 128);
        if (block >= 2) {
            assert(!memcmp(l, dry_l, sizeof l) && !memcmp(right, dry_r, sizeof right));
            assert(r->native_override && r->dsp.wet == 0);
            assert(r->dsp.bank_state[0] == SC_PFX_DIRTY && r->dsp.bank_state[1] == SC_PFX_DIRTY);
        }
    }
    assert(calls == before); /* never fall through to full-wet stock Flanger */
    sc_pfx_instance_prepare(&r->dsp);
    hook_flanger(&effect, in, (float *const *)2, 128);
    assert(r->dsp.current && calls == before);
    fx_selector_supported = 0;
    puts("test_double_reset_dry PASS");
}

static void *ready_writer(void *path) {
    for (unsigned i = 0; i < 200; ++i) assert(px_write_ready(path));
    return NULL;
}

static void test_px_product_scope(void) {
    /* Gen-1 5.4.0 DJFx consoles (#195, #342). */
    assert(px_selector_capable("5.4.0", "JC11"));
    assert(px_selector_capable("5.4.0", "JC16"));
    assert(px_selector_capable("5.4.0", "JP11"));
    /* Gen-2 5.4.0-sclive4 DJFx consoles (#342). */
    assert(px_selector_capable("5.4.0-sclive4", "JC11S"));
    assert(px_selector_capable("5.4.0-sclive4", "JP11S"));
    assert(px_selector_capable("5.4.0-sclive4", "JP20"));
    assert(px_selector_capable("5.4.0-sclive4", "JP21"));
    /* Players, Mixstream (hasNHFx only), unknown builds, and mismatched build/board pairs stay excluded. */
    assert(!px_selector_capable("5.4.0", "JP07"));
    assert(!px_selector_capable("5.4.0", "JP08"));
    assert(!px_selector_capable("5.4.0", "JP13"));
    assert(!px_selector_capable("5.4.0", "JP14"));
    assert(!px_selector_capable("5.4.0", "NH08"));
    assert(!px_selector_capable("5.4.0-sclive4", "NH08S"));
    assert(!px_selector_capable("5.4.0-sclive4", "NH10"));
    assert(!px_selector_capable("unknown", "JC11"));
    assert(!px_selector_capable("5.4.0-sclive4", "JC11"));
    assert(!px_selector_capable("5.4.0-sclive4", "JP11"));
    assert(!px_selector_capable("5.4.0", "JP11S"));
    assert(!px_selector_capable("5.4.0", "JC11S"));
    char dir[] = "/tmp/px-ready-XXXXXX", path[128];
    assert(mkdtemp(dir));
    snprintf(path, sizeof path, "%s/ready", dir);
    assert(px_write_ready(path));
    FILE *f = fopen(path, "r"); char text[64] = {0};
    assert(f && fgets(text, sizeof text, f) && !fclose(f));
    assert(!strcmp(text, "armhf-px-v2 JC11\n"));
    pthread_t writer;
    assert(!pthread_create(&writer, NULL, ready_writer, path));
    for (unsigned i = 0; i < 500; ++i) {
        f = fopen(path, "r");
        assert(f && fgets(text, sizeof text, f) && !fclose(f));
        assert(!strcmp(text, "armhf-px-v2 JC11\n"));
    }
    assert(!pthread_join(writer, NULL));
    assert(px_write_ready_product(path, "JP11"));
    f = fopen(path, "r");
    assert(f && fgets(text, sizeof text, f) && !fclose(f));
    assert(!strcmp(text, "armhf-px-v2 JP11\n"));
    assert(px_write_ready_product(path, "JP11S"));
    f = fopen(path, "r");
    assert(f && fgets(text, sizeof text, f) && !fclose(f));
    assert(!strcmp(text, "armhf-px-v2 JP11S\n"));
    assert(px_write_ready_product(path, "JC11"));
    assert(!unlink(path) && !rmdir(dir));
    assert(!px_write_ready(path)); /* unavailable /run: do not install/bypass */
    puts("test_px_product_scope PASS; test_px_ready_preflight PASS; test_atomic_ready PASS");
}

static unsigned cut1_calls, cut2_calls, setp_calls;
static void cut1_original(void *self, double value) { assert(self); (void)value; ++cut1_calls; }
static void cut2_original(void *self, double value) { assert(self); (void)value; ++cut2_calls; }
static void setp_original(void *obj, int id, float value) { (void)id; (void)value; assert(obj); ++setp_calls; }
static void test_px_bands_and_set_param(void) {
    struct { unsigned char pad[0x20]; } owner[2];
    int effect[2];
    memset(px_bands, 0, sizeof px_bands);
    memset(sc_pfx_routes, 0, sizeof sc_pfx_routes);
    px_cut1_original = (void *)cut1_original;
    px_cut2_original = (void *)cut2_original;
    px_set_param_original = (void *)setp_original;
    px_destructor_original = (void *)rate_destroy;
    cut1_calls = cut2_calls = setp_calls = 0;
    fx_selector_supported = 1;

    /* Pre-bind FilterCutoff arrives via cut1 (owner) and cut2 (owner + 0x1c). */
    hook_px_cut1(&owner[0], 0.25);
    assert(px_bands_value(&owner[0]) == 0.25f);
    hook_px_cut2((char *)&owner[0] + 0x1c, 0.75);
    assert(px_bands_value(&owner[0]) == 0.75f);
    hook_px_cut1(&owner[0], -0.1);
    hook_px_cut2((char *)&owner[0] + 0x1c, 1.5);
    hook_px_cut1(&owner[0], 0.0 / 0.0);
    assert(px_bands_value(&owner[0]) == 0.75f);

    /* Binding picks up remembered bands for owner[0] and neutral 0.5 for owner[1]. */
    for (unsigned u = 0; u < 2; ++u) {
        sc_pfx_select(u, SC_PFX_SPIRAL);
        assert(sc_pfx_bind(u, &owner[u], &effect[u]));
    }
    sc_pfx_routes[0].bands = sc_pfx_bits(px_bands_value(&owner[0]));
    sc_pfx_routes[0].bands_set = 1;
    assert(sc_pfx_float(sc_pfx_routes[0].bands) == 0.75f);
    assert(sc_pfx_float(sc_pfx_routes[1].bands) == 0.5f);

    /* Direct Effect::setParameter path (obj = effect + 4): id 1=param, 3=time/10, 5=bands. */
    hook_px_set_param((char *)&effect[0] + 4, 1, 0.35f);
    hook_px_set_param((char *)&effect[0] + 4, 3, 7.0f);
    hook_px_set_param((char *)&effect[0] + 4, 5, 0.2f);
    assert(sc_pfx_float(sc_pfx_routes[0].parameter) == 0.35f);
    assert(sc_pfx_float(sc_pfx_routes[0].time) == 0.7f);
    assert(sc_pfx_float(sc_pfx_routes[0].bands) == 0.2f);
    assert(sc_pfx_float(sc_pfx_routes[1].bands) == 0.5f);

    /* Out-of-range, NaN, unknown ID, and unbound effect writes are ignored. */
    int other_effect[2] = {0};
    hook_px_set_param((char *)&effect[0] + 4, 1, 1.5f);
    hook_px_set_param((char *)&effect[0] + 4, 3, 11.0f);
    hook_px_set_param((char *)&effect[0] + 4, 5, -0.2f);
    hook_px_set_param((char *)&effect[0] + 4, 5, 0.0f / 0.0f);
    hook_px_set_param((char *)&effect[0] + 4, 2, 0.9f);
    hook_px_set_param((char *)&other_effect[0] + 4, 5, 0.9f);
    assert(sc_pfx_float(sc_pfx_routes[0].parameter) == 0.35f);
    assert(sc_pfx_float(sc_pfx_routes[0].time) == 0.7f);
    assert(sc_pfx_float(sc_pfx_routes[0].bands) == 0.2f);

    /* Destroy resets remembered bands and route bands_set. */
    hook_px_destroy(&owner[0]);
    assert(px_bands_value(&owner[0]) == 0.5f && !sc_pfx_routes[0].bands_set);
    assert(cut1_calls == 3 && cut2_calls == 2 && setp_calls == 9);
    fx_selector_supported = 0;
    puts("test_px_bands_and_set_param PASS");
}
static double render_px_bands(float bands, double freq_hz) {
    int owner, effect;
    memset(px_bands, 0, sizeof px_bands);
    memset(sc_pfx_routes, 0, sizeof sc_pfx_routes);
    sc_pfx_select(0, SC_PFX_SPIRAL);
    assert(sc_pfx_bind(0, &owner, &effect));
    sc_pfx_control(&owner, 0, 1.0f);
    sc_pfx_control(&owner, 1, 0.6f);
    sc_pfx_control(&owner, 2, 0.4f);
    sc_pfx_control(&owner, 3, bands);
    struct sc_pfx_route *r = &sc_pfx_routes[0];
    r->dsp.rate = 48000;
    sc_pfx_activate(r);
    fx_selector_supported = 1;
    double energy = 0;
    unsigned sample = 0;
    for (unsigned block = 0; block < 400; ++block) {
        float l[128], right[128];
        float *in[] = {l, right};
        for (unsigned i = 0; i < 128; ++i, ++sample) {
            float v = 0.25f * sinf(2.0f * 3.14159265f * (float)freq_hz * (float)sample / 48000.0f);
            l[i] = right[i] = v;
        }
        r->input_a = in;
        sc_pfx_instance_prepare(&r->dsp);
        hook_flanger(&effect, in, (float *const *)2, 128);
        if (block >= 250)
            for (unsigned i = 0; i < 128; ++i)
                energy += (double)l[i] * l[i];
    }
    fx_selector_supported = 0;
    return energy;
}
static void test_px_bands_render(void) {
    double lp_low = render_px_bands(0.0f, 50.0);
    double lp_high = render_px_bands(0.0f, 8000.0);
    double full_high = render_px_bands(0.5f, 8000.0);
    double hp_low = render_px_bands(1.0f, 50.0);
    double hp_high = render_px_bands(1.0f, 8000.0);
    assert(lp_low > lp_high * 5.0);
    assert(full_high > lp_high * 5.0);
    assert(hp_high > hp_low * 5.0);
    puts("test_px_bands_render PASS (LPF cuts highs, HPF cuts lows, 0.5 bypasses)");
}

int main(void) {
    int self;
    dsp_originals[DSP_FLANGER] = (void *)stock;
    fx_selector_supported = 0;
    const uintptr_t opaque[] = {0, 1, 2, 4, 0x12345678};
    for (unsigned v = 0; v < sizeof opaque / sizeof *opaque; ++v) {
        float l[128], r[128], a[128], b[128];
        for (unsigned i = 0; i < 128; ++i) l[i] = r[i] = a[i] = b[i] = 0.2f;
        float *in[] = {l, r}, *reference[] = {a, b};
        expected_output = (float *const *)opaque[v];
        memset(sc_dsp_state(), 0, sizeof *sc_dsp_state());
        float dry = sc_dsp_block_energy(reference, 128);
        stock(&self, reference, expected_output, 128);
        sc_dsp_makeup_apply(&self, reference, 128, dry);
        memset(sc_dsp_state(), 0, sizeof *sc_dsp_state());
        hook_flanger(&self, in, expected_output, 128);
        assert(!memcmp(l, a, sizeof l) && !memcmp(r, b, sizeof r));
        assert(l[127] > 0.05f); /* makeup also runs for third arguments other than 2 */
    }
    assert(calls == 10);
    assert(!px_carrier(NULL) && !px_is_carrier(NULL));
    test_double_reset_dry();
    test_px_product_scope();
    test_px_off_on_reset();
    test_px_rate_events();
    test_px_rate_render();
    test_px_ms_render();
    test_px_bands_and_set_param();
    test_px_bands_render();
    puts("test_flanger_scope PASS; test_px_null_owner PASS");
    return 0;
}
