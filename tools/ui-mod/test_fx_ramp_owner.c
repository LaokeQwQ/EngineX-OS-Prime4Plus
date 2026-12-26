/* BH-O55-6 (#316): an FX event of one deck must not re-run the de-click ramp (or reset the
 * AutoGate phase) of the other decks' effects. Drives the hook's real event and common-tail
 * functions with channels laid out like Engine's ChannelDJFx on this architecture.
 *   gcc -std=gnu11 -O2 tools/ui-mod/test_fx_ramp_owner.c -ldl -lpthread -lm -o fx-ramp && ./fx-ramp
 * Also armhf: arm-linux-gnueabihf-gcc -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard.
 * The same offsets against the stock Engines: test_fx_ramp_layout.py.
 * -DBEFORE_FIX builds it against the hook without the mapping, where it must fail. */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>

#if UINTPTR_MAX == UINT64_MAX
enum { CUR_NAME = 0x3a0, EVENT_NAME = 0x10, LANE = 0x398, LANE_EFFECTS = 0x28, EFFECT_NAME = 0x50,
       COMMON = 0xb8, BOUND = 24 };
#else
enum { CUR_NAME = 0x294, EVENT_NAME = 0x08, LANE = 0x290, LANE_EFFECTS = 0x14, EFFECT_NAME = 0x28,
       COMMON = 0x68, BOUND = 0x0c };
#endif

struct name { const char *data; size_t length; };
enum { ECHO, FLANGER, GATE, EFFECTS };
static const char *const names[EFFECTS] = {"Echo", "Flanger", "AutoGate"};

struct deck {
    _Alignas(16) unsigned char channel[0x400], lane[0x40], handler[64], effect[EFFECTS][0x400];
    struct { void *vtable; void **begin, **end; } collection;
    void *list[EFFECTS];
};
static struct deck deck[2];

static void put_ptr(void *at, const void *value) { memcpy(at, &value, sizeof value); }
static void put_name(void *at, const char *text) {
    struct name n = {text, strlen(text)};
    memcpy(at, &n, sizeof n);
}

static void stock_event(void *handler, const void *event) { (void)handler; (void)event; }
static void stock_common(void *self, float *const *in, float *const *out, uint32_t frames) {
    (void)self; (void)in;
    for (unsigned ch = 0; ch < 2; ch++)
        for (uint32_t i = 0; i < frames; i++) out[ch][i] = 1.0f; /* wet; the dry input is silent */
}
static void stock_gate(void *self, float *const *in, float *const *out, uint32_t frames) {
    (void)self; (void)in; (void)out; (void)frames;
}

static void deck_init(struct deck *d) {
    for (unsigned e = 0; e < EFFECTS; e++) {
        put_name(d->effect[e] + EFFECT_NAME, names[e]);
        d->list[e] = d->effect[e];
    }
    d->collection.begin = d->list;
    d->collection.end = d->list + EFFECTS;
    put_ptr(d->lane + LANE_EFFECTS, &d->collection);
    put_ptr(d->channel + LANE, d->lane);
    put_ptr(d->handler + BOUND, d->channel);
}

static void select_effect(struct deck *d, const char *name) { put_name(d->channel + CUR_NAME, name); }

typedef void (*hook_fn)(void *, const void *);
static void event(struct deck *d, hook_fn hook, const char *type) {
    _Alignas(16) static unsigned char raw[0x40];
    memset(raw, 0, sizeof raw);
    if (type) put_name(raw + EVENT_NAME, type);
    hook(d->handler, raw);
}

/* One audio block through the common tail; 1 when it was faded in from the dry signal. */
static int ramped(struct deck *d, unsigned e) {
    static float dry[2][256], wet[2][256];
    float *in[2] = {dry[0], dry[1]}, *out[2] = {wet[0], wet[1]};
    hook_fx_common_chain(d->effect[e] + COMMON, in, out, 256);
    assert(out[0][255] == 1.0f);
    return out[0][0] < 1.0f;
}

static float *phase(struct deck *d) { return (float *)(void *)(d->effect[GATE] + SC_DSP_AUTOGATE_PHASE_OFFSET); }
static int gate_reset(struct deck *d) { /* one block; 1 when the phase was cleared */
    hook_autogate_process(d->effect[GATE], NULL, NULL, 256);
    int reset = *phase(d) == 0.0f;
    *phase(d) = 0.5f; /* the gate runs on */
    return reset;
}

static void settle(void) {
    for (unsigned n = 0; n < 2; n++)
        for (unsigned e = 0; e < EFFECTS; e++) ramped(&deck[n], e);
    gate_reset(&deck[0]); gate_reset(&deck[1]);
    for (unsigned n = 0; n < 2; n++)
        for (unsigned e = 0; e < EFFECTS; e++) assert(!ramped(&deck[n], e));
}

static int failures;
#define EXPECT(deck_, effect_, want) do { \
    int got = ramped(&deck[deck_], effect_); \
    if (got != (want)) { failures++; printf("line %d: deck %d %s ramped=%d, want %d\n", __LINE__, deck_ + 1, names[effect_], got, want); } \
} while (0)
#define EXPECT_GATE(deck_, want) do { \
    int got = gate_reset(&deck[deck_]); \
    if (got != (want)) { failures++; printf("line %d: deck %d gate reset=%d, want %d\n", __LINE__, deck_ + 1, got, want); } \
} while (0)

int main(void) {
    deck_init(&deck[0]); deck_init(&deck[1]);
    for (unsigned i = DSP_TURN_OFF; i <= DSP_ENABLE; i++) dsp_originals[i] = (void *)stock_event;
    dsp_originals[DSP_COMMON] = (void *)stock_common;
    dsp_originals[DSP_AUTOGATE] = (void *)stock_gate;
#ifndef BEFORE_FIX
    dsp_fx_mapped = 1; /* as after install_dsp_hooks on a verified Engine */
#endif
    settle(); /* first sight ramps every chain once */

    /* Deck 1 changes type, Echo to Flanger; deck 2 plays the same Echo and a gate. */
    select_effect(&deck[0], "Echo"); select_effect(&deck[1], "Echo");
    event(&deck[0], hook_fx_switch, "Flanger");
    EXPECT(0, ECHO, 1); EXPECT(0, FLANGER, 1);
    EXPECT(1, ECHO, 0); EXPECT(1, FLANGER, 0); EXPECT(1, GATE, 0);
    EXPECT_GATE(1, 0);
    EXPECT(0, ECHO, 0); EXPECT(0, FLANGER, 0); /* one ramp per event */

    settle();
    event(&deck[0], hook_fx_change, "Flanger");
    EXPECT(0, ECHO, 1); EXPECT(0, FLANGER, 1); EXPECT(1, ECHO, 0); EXPECT(1, FLANGER, 0);

    /* On, off and enable: only the effect selected on that deck. */
    static const hook_fn on_off[] = {hook_fx_turn_on, hook_fx_turn_off, hook_fx_enable};
    for (unsigned i = 0; i < 3; i++) {
        settle();
        event(&deck[1], on_off[i], NULL);
        EXPECT(1, ECHO, 1); EXPECT(1, FLANGER, 0); EXPECT(0, ECHO, 0); EXPECT(0, FLANGER, 0);
        EXPECT_GATE(0, 0); EXPECT_GATE(1, 0);
    }

    /* Selecting the gate resets its own deck's phase, and no other (LA-020 kept). */
    settle();
    event(&deck[1], hook_fx_switch, "AutoGate");
    EXPECT_GATE(1, 1); EXPECT_GATE(0, 0);
    EXPECT_GATE(1, 0);
    EXPECT(1, GATE, 1); EXPECT(0, GATE, 0);

    /* Nothing selected yet: only the type being selected. */
    settle();
    select_effect(&deck[0], "");
    event(&deck[0], hook_fx_switch, "Flanger");
    EXPECT(0, FLANGER, 1); EXPECT(0, ECHO, 0); EXPECT(1, FLANGER, 0);

    /* An event while another thread is inside that chain's block is not lost. */
    settle();
    select_effect(&deck[0], "Echo");
    struct sc_dsp_chain *held = sc_dsp_chain_enter(deck[0].effect[ECHO] + COMMON);
    assert(held);
    event(&deck[0], hook_fx_turn_on, NULL);
    sc_dsp_chain_exit(held);
    EXPECT(0, ECHO, 1);

    /* Effects that cannot be named: every chain ramps and every gate resets, as before, so the
     * click of an unknown effect cannot come back. */
    settle();
    event(&deck[0], hook_fx_switch, "No Such Effect");
    EXPECT(0, ECHO, 1); EXPECT(1, ECHO, 1); EXPECT(1, FLANGER, 1); EXPECT_GATE(0, 1); EXPECT_GATE(1, 1);
    settle();
    select_effect(&deck[0], "");
    event(&deck[0], hook_fx_turn_on, NULL);
    EXPECT(1, ECHO, 1);
    settle();
    select_effect(&deck[0], "Echo");
#ifndef BEFORE_FIX
    dsp_fx_mapped = 0; /* a layout the hook does not know */
    event(&deck[0], hook_fx_turn_on, NULL);
    EXPECT(0, ECHO, 1); EXPECT(1, ECHO, 1);
    dsp_fx_mapped = 1;
#endif

    if (failures) { printf("fx ramp owner: %d FAILED\n", failures); return 1; }
    puts("fx ramp owner: an event ramps only its own deck's chains: PASS");
    return 0;
}
