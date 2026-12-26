/* A synced deck lands on the beat after a jump of the master (sync_phase.h).
 *
 * Runs Engine's own code: TrackDeck's two handlers that ask for a phase reset, and the beat clock's functions that are told it and that step
 * the clock, and the handler of an Instant Double, from the three stock 5.4.0 Engines, first as shipped (the clock ends one block behind the master, a double one
 * sample behind the other deck), then after the hook's edits.
 *
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror -U_FORTIFY_SOURCE tools/ui-mod/test_sync_phase.c -ldl -lpthread -lm -o t && ./t <engine-5.4.0-az04>
 *   arm-linux-gnueabihf-gcc -std=gnu11 -O2 -Wall -Wextra -Werror -U_FORTIFY_SOURCE -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard \
 *       tools/ui-mod/test_sync_phase.c -ldl -lpthread -lm -o t && ./t <engine-5.4.0-gen1> <engine-5.4.0-sclive4>
 * What is heard is measured by tools/az01-packer/sync-land-driver.py in the real Engine. */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>
#include <sys/mman.h>
#include "test_engine_image.h"

#if defined(__aarch64__)
/* TrackDeck: the table of its phase setter; the setter's slot; where the event has its place; a SyncModifier's way back to its stack. */
enum { DECK_SETTER = 40, SETTER_SLOT = 12, EVENT_PLACE = 16, SYNC_STACK = 48 };
#else
enum { DECK_SETTER = 28, SETTER_SLOT = 12, EVENT_PLACE = 8, SYNC_STACK = 24 };
#endif

static char conf[] = "/tmp/sync-phase-XXXXXX";
double (*volatile engine_needs_fmod)(double, double) = fmod; /* keeps libm in this program: Engine's handlers call it */

enum { RECORD_BEATS = 32 };
/* One unit: two decks with their position stacks and sync sources, and the beat clock. */
struct one_deck { char deck[1024], stack[4096], slip[512], source[512]; };
static _Alignas(16) struct one_deck decks[2];
static _Alignas(16) char clock_obj[256], record[128], copy[128], event[64];
static uintptr_t setter[32];
static double asked;
static int asks;

static void put(char *at, unsigned off, double v) { memcpy(at + off, &v, sizeof v); }
static void ptr(char *at, unsigned off, const void *v) { memcpy(at + off, &v, sizeof v); }
static double get(const char *at, unsigned off) { double v; memcpy(&v, at + off, sizeof v); return v; }

/* Engine's own setter behind the handlers, without its weak pointers: the source of the deck it is called for. */
static void take(void *self, const double *place) {
    struct one_deck *d = (char *)self < (char *)&decks[1] ? &decks[0] : &decks[1];
    asked = *place;
    asks++;
    put(d->source, sp_at.source_place, *place);
}

static void unit(double bpm, double rate, double frames) {
    memset(decks, 0, sizeof decks); memset(clock_obj, 0, sizeof clock_obj); memset(record, 0, sizeof record); memset(copy, 0, sizeof copy); memset(event, 0, sizeof event);
    setter[SETTER_SLOT] = (uintptr_t)take;
    for (int i = 0; i < 2; i++) {
        ptr(decks[i].deck, DECK_SETTER, setter);
        ptr(decks[i].deck, sp_at.deck_source, decks[i].source);
        ptr(decks[i].deck, sp_at.deck_stack, decks[i].stack);
        ptr(decks[i].stack, sp_at.stack_sync + SYNC_STACK, decks[i].stack);
        ptr(decks[i].stack, sp_at.stack_slip, decks[i].slip);
    }
    ptr(clock_obj, sp_at.clock_record, record);
    put(record, 8, 4.0); put(record, 16, 4.0); put(copy, 8, 4.0); put(copy, 16, 4.0); /* four beats to the bar */
    put(record, sp_at.record_tempo, bpm);
    put(clock_obj, sp_at.clock_rate, rate);
    put(clock_obj, sp_at.clock_frames, frames);
}

typedef void (*ask_fn)(void *, const void *);
static uintptr_t base;
static const struct engine_build *b;

static void at_beat(int d, double beats) { put(decks[d].stack, sp_at.stack_beats, beats); }
static void ask(int d, int own, double named) {
    put(event, EVENT_PLACE, named);
    asks = 0;
    ((ask_fn)(base + (own ? b->sync_ask_own_fn : b->sync_ask_fn)))(decks[d].deck, event);
    assert(asks == 1);
}
static void play(double on) { /* both decks play a block */
    for (int d = 0; d < 2; d++) {
        at_beat(d, get(decks[d].stack, sp_at.stack_beats) + on);
        put(decks[d].slip, sp_at.slip_beats, get(decks[d].slip, sp_at.slip_beats) + on);
    }
}
static void tell(int d) { /* the audio loop, for a source whose deck has asked */
    ((void (**)(void *, const void *))(base + b->sync_step_slot))[1](clock_obj, decks[d].source + sp_at.source_place);
    assert(clock_obj[sp_at.clock_waits] == 1);
}
static void step(void) { /* the clock's step at the start of a block */
    void *out[2] = {copy, NULL};
    ((void (**)(void *, void *))(base + b->sync_step_slot))[0](clock_obj, out);
    assert(!clock_obj[sp_at.clock_waits]);
}

/* The deck asks in this block and is moved on by `on` beats; the clock is told at the start of the next one: the place it gets. */
static double land(int own, double named, double on) {
    ask(0, own, named);
    play(on);
    clock_obj[sp_at.clock_waits] = 0;
    tell(0);
    return get(clock_obj, sp_at.clock_place);
}

static int near(double a, double v) { return fabs(a - v) < 1e-9; }

/* What Engine's code reads as the distance from the clock, in beats, below which a synced deck is left where it is. */
static double held_within(void) {
    const uintptr_t at = base + b->sync_near_at;
    double v;
#if defined(__aarch64__)
    const uint32_t adrp = ((const uint32_t *)at)[-2], ldr = *(const uint32_t *)at;
    int64_t pages = (int64_t)((((adrp >> 5) & 0x7ffffu) << 2) | ((adrp >> 29) & 3u));
    if (pages & (1LL << 20)) pages -= 1LL << 21;
    assert((adrp & 0x9f00001fu) == 0x90000000u && (ldr & 0xffc003ffu) == 0xfd400001u);
    memcpy(&v, (const char *)((at - 8) & ~(uintptr_t)0xfff) + pages * 4096 + ((ldr >> 10) & 0xfffu) * 8u, sizeof v);
#else
    memcpy(&v, (const void *)at, sizeof v);
#endif
    return v;
}

/* An Instant Double: the handler of the deck that gets the song, with ours in the place of Engine's jump. What it is told to go, in samples of the deck. */
static struct { double beats; const void *stack, *modifier; int times; } told;
static void jumps(double beats, void *stack, void *modifier) { told.beats = beats; told.stack = stack; told.modifier = modifier; told.times++; }
static void stand_in(size_t page) { /* where the handler's last instruction goes: `jumps` */
#if defined(__aarch64__)
    const uint32_t *b_ = (const uint32_t *)(base + b->double_fn) + 7;
    const uintptr_t at = (uintptr_t)b_ + (uintptr_t)(intptr_t)((int32_t)(*b_ << 6) >> 4);
    uint32_t code[4] = {0x58000050u, 0xd61f0200u};
    const uint64_t to = (uintptr_t)jumps;
    memcpy(&code[2], &to, 8);
#else
    const uint32_t *b_ = (const uint32_t *)(base + b->double_fn) + 10;
    const uintptr_t at = (uintptr_t)b_ + 8 + (uintptr_t)(intptr_t)((int32_t)(*b_ << 8) >> 6);
    const uint32_t code[2] = {0xe51ff004u, (uint32_t)(uintptr_t)jumps};
#endif
    assert(!mprotect((void *)(at & ~(page - 1)), 2 * page, PROT_READ | PROT_WRITE | PROT_EXEC));
    memcpy((void *)at, code, sizeof code);
    __builtin___clear_cache((char *)at, (char *)at + sizeof code);
}
static double doubled(double named, double own, double bpm, double rate) {
    static _Alignas(16) char modifier[128];
    unit(128, 48000, 450);
    memset(modifier, 0, sizeof modifier);
    ptr(modifier, sp_at.double_stack, decks[1].stack);
    at_beat(1, own);
    put(decks[1].stack, sp_at.stack_rate, rate);
    put(decks[1].stack, sp_at.stack_tempo, bpm);
    put(event, sp_at.double_place, named);
    told.times = 0;
    ((void (*)(void *, const void *))(base + b->double_fn))(modifier, event);
    assert(told.times == 1 && told.stack == decks[1].stack && told.modifier == modifier);
    return (own + told.beats - named) * rate * 60 / bpm;
}

static void check(const char *path) {
    base = load_engine(path, &b);
    const size_t page = (size_t)getpagesize();
    const double block = 128.0 * 450 / (48000 * 60), jumped = 214.53869; /* beats a block has at 128 BPM on a player: the traced jump */
    assert(b->sync_step_slot && b->sync_ask_fn && b->sync_ask_own_fn);
    assert(held_within() == 0.0002); /* five samples at 120 BPM: two decks with the same song are up to ten apart */

    /* As shipped: the master has jumped and played one block more, the clock gets the place from before that block. */
    unit(128, 48000, 450);
    at_beat(0, jumped);
    assert(near(land(0, jumped + 0.00005, block), jumped + 0.00005));
    at_beat(0, jumped);
    assert(near(land(1, 0, block), jumped));
    /* And the second of two resets in one block, taken after the next block's step. */
    unit(128, 48000, 450);
    at_beat(0, 201.84985);
    ask(0, 0, 201.84985); tell(0); play(block); step();
    assert(near(get(record, RECORD_BEATS), 201.84985) && near(get(copy, RECORD_BEATS), 201.84985));
    step(); /* without one it is the step alone */
    assert(near(get(record, RECORD_BEATS), 201.84985 + block));

    /* As shipped: a double goes to the place that the other deck has just played. */
    stand_in(page);
    assert(near(doubled(11.613333143, 0, 128, 48000), 0) && near(doubled(27.2, 3.4, 174, 44100), 0));

    /* Switched off: the same bytes, the same places. */
    select_build(b);
    FILE *f = fopen(conf, "w"); assert(f); fputs("sync-phase\n", f); fclose(f);
    hf_path = conf; hf_reload();
    const uintptr_t slot = *(uintptr_t *)(base + b->sync_step_slot);
    install_sync_phase(base, page);
    assert(*(uintptr_t *)(base + b->sync_step_slot) == slot && held_within() == 0.0002);
    at_beat(0, jumped);
    assert(near(land(0, jumped, block), jumped));
    assert(near(doubled(11.613333143, 0, 128, 48000), 0));

    unlink(conf); hf_reload();
    install_sync_phase(base, page);
    if (*(uintptr_t *)(base + b->sync_step_slot) == slot) { fprintf(stderr, "FAIL %s: not installed\n", b->name); exit(1); }
    if (held_within() != 0.000002) { fprintf(stderr, "FAIL %s: a synced deck is left %g beats beside the clock\n", b->name, held_within()); exit(1); }

    /* A double goes one sample further, at any tempo and rate; and to the named place itself when a deck's numbers make no sense. */
    static const struct { double named, own, bpm, rate; } twice[] = {{11.613333143, 0, 128, 48000}, {27.232866247, 0.020254889, 129.92, 48000}, {301.75, 12.5, 124.16, 44100}, {0.0, 8.0, 60, 44100}, {-3.5, 0, 240, 96000}};
    for (unsigned i = 0; i < sizeof twice / sizeof *twice; i++) {
        const double on = doubled(twice[i].named, twice[i].own, twice[i].bpm, twice[i].rate);
        if (fabs(on - 1) > 1e-6) { fprintf(stderr, "FAIL %s: a double lands %.6f samples behind the other deck's next one\n", b->name, 1 - on); exit(1); }
    }
    assert(doubled(5, 1, NAN, 48000) != doubled(5, 1, 128, 48000) && told.beats == 4.0 + 128.0 / (48000 * 60.0));
    doubled(5, 1, NAN, 48000); assert(told.beats == 4);
    doubled(5, 1, 0, 48000); assert(told.beats == 4);
    doubled(5, 1, 128, 0); assert(told.beats == 4);
    doubled(5, 1, -128, 48000); assert(told.beats == 4);

    /* A jump: asked before the block's step. Both handlers. */
    at_beat(0, jumped);
    double at = land(0, jumped + 0.00005, block);
    if (!near(at, jumped + block)) { fprintf(stderr, "FAIL %s: the clock lands %.5f beats beside the master\n", b->name, at - jumped - block); exit(1); }
    at_beat(0, jumped);
    assert(near(land(1, 0, block), jumped + block));
    /* SYNC, MASTER, the end of a loop: the event has the step in it already. No second one. */
    at_beat(0, 80.0);
    assert(near(land(0, 80.0 + block, block), 80.0 + block));
    /* The same on a console's rate and block, and backwards. */
    unit(174, 44100, 512);
    at_beat(0, 33.25);
    assert(near(land(0, 33.25, 174.0 * 512 / (44100 * 60)), 33.25 + 174.0 * 512 / (44100 * 60)));
    at_beat(0, 33.25);
    assert(near(land(0, 33.25, -174.0 * 512 / (44100 * 60)), 33.25 - 174.0 * 512 / (44100 * 60)));

    /* Slip: the place the deck would have is the one that counts. */
    unit(128, 48000, 450);
    decks[0].slip[sp_at.slip_on] = 1;
    at_beat(0, 5.0);
    put(decks[0].slip, sp_at.slip_beats, 41.5);
    assert(near(land(0, 41.5, block), 41.5 + block));
    /* The bar mirrored (Engine counts so for a deck that plays backwards): as Engine's own handler has it, of the new place. */
    unit(128, 48000, 450);
    const int32_t one = 1;
    memcpy(decks[0].stack + sp_at.stack_sync + sp_at.sync_mirror, &one, sizeof one);
    at_beat(0, 21.25);
    at = land(1, 0, block);
    assert(near(asked, 22.75) && near(at, 22.75 - block)); /* bar 5, 1.25 in: 20 + 4 - 1.25 */

    /* Anything else is not this reset: one more jump before the clock took it, a clock without sense, a reset nobody of ours asked for. */
    unit(128, 48000, 450);
    at_beat(0, 100.0);
    assert(near(land(0, 100.0, 8.0), 100.0));
    at_beat(0, 100.0);
    assert(near(land(0, 100.0, 2 * block), 100.0));
    unit(0, 48000, 450); at_beat(0, 100.0); assert(near(land(0, 100.0, block), 100.0));
    unit(NAN, 48000, 450); at_beat(0, 100.0); assert(near(land(0, 100.0, block), 100.0));
    /* The second of two resets in one block, whichever deck it is from, and then block after block: the clock stays on its deck. */
    for (int second = 0; second < 2; second++) {
        unit(128, 48000, 450);
        at_beat(0, 201.84985); at_beat(1, 110.05);
        ask(0, 0, 201.84985); ask(1, 0, 110.05);
        tell(!second); tell(second); play(block); step();
        at = get(record, RECORD_BEATS);
        const double want = second ? 110.05 : 201.84985;
        if (!near(at, want + block)) { fprintf(stderr, "FAIL %s: a waiting reset lands %.5f beats beside its deck\n", b->name, at - want - block); exit(1); }
        assert(near(get(copy, RECORD_BEATS), want + block));
        for (int k = 2; k < 200; k++) { play(block); step(); assert(fabs(get(record, RECORD_BEATS) - want - k * block) < 1e-8); }
    }
    /* The other thread: a new leader's place in a copy of its own, told between two blocks. The deck that stands there is found by its place,
     * also when the second deck plays the same song close beside it. */
    for (int close = 0; close < 2; close++) {
        unit(128, 48000, 450);
        at_beat(0, 237.18989); at_beat(1, close ? 237.18989 + block / 3 : 145.19);
        ask(0, 0, 237.18989); ask(1, 0, 145.19); tell(1); tell(0); play(block); step();
        const double mine = get(decks[0].stack, sp_at.stack_beats);
        ((void (**)(void *, const double *))(base + b->sync_step_slot))[1](clock_obj, &mine);
        play(block); step();
        if (!near(get(record, RECORD_BEATS), mine + block)) { fprintf(stderr, "FAIL %s: a new leader's place lands %.5f beats beside it\n", b->name, get(record, RECORD_BEATS) - mine - block); exit(1); }
    }
    /* After its tempo has been moved the master is a few samples beside the clock. When the tempo stands, the clock is laid on it again; on nobody else,
     * not over a bar, not when the distance is one that a hand has made, and not on a master that is paused, scratched or bent. */
    static const struct { double beside; int leads, moves, laid; } rests[] = {{0.00017, 1, 0, 1}, {-0.0004, 1, 0, 1}, {8.0003, 1, 0, 1}, {0.004, 1, 0, 0}, {0.0003, 0, 0, 0}, {0.0003, 1, 1, 0}, {0.0003, 1, 2, 0}, {0.0003, 1, 3, 0}, {0.0003, 1, 4, 0}};
    for (unsigned i = 0; i < sizeof rests / sizeof *rests; i++) {
        unit(128, 48000, 450);
        at_beat(0, 50.0 + rests[i].beside); at_beat(1, 50.0);
        ask(0, 0, 50.0); ask(1, 0, 50.0);
        put(record, RECORD_BEATS, 50.0);
        decks[!rests[i].leads].stack[sp_at.stack_sync + sp_at.sync_leads] = 1;
        sync_phase.stood = 0;
        double now = 0, clock_goes = 50;
        for (int k = 0; k < 400; k++) { // moves: 1 the tempo, 2 paused, 3 scratched, 4 bent by a twentieth of a percent
            const double tempo = rests[i].moves == 1 ? 128 + 0.001 * k : 128, on = tempo * 450 / (48000 * 60);
            put(record, sp_at.record_tempo, tempo);
            clock_goes += on;
            play(on);
            if (rests[i].moves > 1) at_beat(0, 50 + rests[i].beside + (rests[i].moves == 2 ? 0 : rests[i].moves == 3 ? 0.3 * sin(k * 0.1) : (k + 1) * on * 1.0005));
            step();
            now = get(decks[0].stack, sp_at.stack_beats) - get(record, RECORD_BEATS);
            if (k < 20 && rests[i].laid) assert(near(now, rests[i].beside));
            if (!rests[i].laid && !near(get(record, RECORD_BEATS), clock_goes)) { fprintf(stderr, "FAIL %s: the clock is pulled about by a master that does not stand (%d)\n", b->name, rests[i].moves); exit(1); }
        }
        if (rests[i].laid && !near(now, rests[i].beside > 1 ? 8 : 0)) { fprintf(stderr, "FAIL %s: the clock is %.6f beats beside the master, which was %.6f beside it\n", b->name, now, rests[i].beside); exit(1); }
    }
    /* The deck has got another position object since it asked; the old one is gone. */
    unit(128, 48000, 450);
    at_beat(0, 60.0);
    ask(0, 0, 60.0); tell(0); play(block);
    static _Alignas(16) char fresh[sizeof decks[0].stack];
    memcpy(fresh, decks[0].stack, sizeof fresh);
    memset(decks[0].stack, 0x5a, sizeof decks[0].stack);
    ptr(decks[0].deck, sp_at.deck_stack, fresh);
    step();
    assert(near(get(record, RECORD_BEATS), 60.0 + block));
    /* A reset from a source that is no deck of ours keeps its place. */
    unit(128, 48000, 450);
    at_beat(0, 7.0);
    const double foreign = 7.0 - 5 * block;
    ((void (**)(void *, const double *))(base + b->sync_step_slot))[1](clock_obj, &foreign);
    assert(near(get(clock_obj, sp_at.clock_place), foreign));
    play(block); step();
    assert(near(get(record, RECORD_BEATS), foreign));
    printf("PASS %s\n", b->name);
}

int main(int argc, char **argv) {
    assert(argc > 1);
    int fd = mkstemp(conf);
    assert(fd >= 0);
    close(fd);
    for (int i = 1; i < argc; i++) check(argv[i]);
    unlink(conf);
    return 0;
}
