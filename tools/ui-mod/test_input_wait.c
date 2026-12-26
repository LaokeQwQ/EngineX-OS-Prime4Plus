/* The start of the sound card on an all-in-one (ALSACombinedDevice::start), on Engine's own instructions.
 *
 * Stock starts the thread that reads the card's input and waits until that thread says "started". The thread sleeps five seconds first,
 * always, and everything that comes after the sound card at a start stands still for them. The hook lets the start go on. This test takes the
 * 31 instructions from the wait to the call that starts what does not run yet out of the real Engine file, runs them natively as they are and
 * as the hook writes them, with an input thread that comes late, and counts the waits and the lines for the log. Then the loop of that call:
 * it must not start the input five seconds before anybody reads it (a sound card's buffer overruns in a tenth of a second).
 *
 * Only PRIME 4, PRIME 4+, PRIME 2, PRIME GO and PRIME GO+ have the card's input as a device of its own, and only they are changed.
 *
 * armhf: arm-linux-gnueabihf-gcc -std=gnu11 -O1 -Wall -Wextra -Werror -o t32 tools/ui-mod/test_input_wait.c -ldl -lpthread \
 *            && ./t32 <5.4.0 gen1 Engine> <5.4.0-sclive4 Engine>
 */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>

enum { WORDS = 31, WAIT_AT = 6, LOOK_AT = 24, INPUT = 196, OUTPUT = 200, STARTED = 280 }; // state words and "started" of the device
enum { WAITING, LOG_ASK, LOG_ASK2, STARTED_CALL };                                             // the four calls of the block, in its order
static struct { unsigned char device[512]; int waits, late, told; } m;
static unsigned char log_settings[16];

static void cond_wait(void) { // the input thread has slept: it sets the flag and wakes the start
    assert(++m.waits <= m.late);
    if (m.waits == m.late) { m.device[STARTED] = 1; *(int *)(m.device + INPUT) = 1; }
}
static void *log_ask(void) { return log_settings; } // byte 10: warnings are written
static void *started_call(void *device) { assert(device == m.device); m.told++; return device; }

/* What the block did: 'S' it told the rest of Engine, else the number of the branch that left it. */
struct out { int waits, told, left; };
static struct out run(int (*code)(void *, void *), int has_input, int late, int input, int output) {
    static _Alignas(8) unsigned char frame[512];
    memset(&m, 0, sizeof m); memset(frame, 0, sizeof frame); log_settings[10] = 1;
    m.late = late;
    *(int *)(m.device + INPUT) = input; *(int *)(m.device + OUTPUT) = output;
    *(int *)(frame + sizeof frame - 360) = has_input; // [fp-360]: this card has an input
    int left = code(m.device, frame + sizeof frame);
    return (struct out){m.waits, m.told, left};
}
static int same(struct out a, int waits, int told, int left) { return a.waits == waits && a.told == told && a.left == left; }

static int is_bl(uint32_t w) { return w >> 24 == 0xeb; }
static int is_branch(uint32_t w) { return (w >> 24 & 15) == 10 && w >> 28 != 15; }
static int span(uint32_t w) { return ((int32_t)(w << 8) >> 8) + 2; } // in instructions, from the branch itself
static uint32_t jump(uint32_t w, int from, int to) { return (w & 0xff000000) | ((uint32_t)(to - from - 2) & 0xffffff); }

/* The block between a prologue and an epilogue: its calls go to the four stand-ins, a branch out of it ends the run with its number. */
static int (*build_block(const uint32_t *in, uint32_t *text, int *calls, int *exits))(void *, void *) {
    enum { LEAD = 4, BODY = LEAD, STUB = BODY + WORDS + 2, OUT = STUB + 8 };
    void (*wait)(void) = cond_wait; void *(*ask)(void) = log_ask; void *(*told)(void *) = started_call;
    memset(text, 0, 4096);
    const uint32_t lead[LEAD] = {0xe92d4ff8, 0xe1a04000, 0xe1a0b001, 0xe1a07000}; // push {r3-r11, lr}; mov r4, r0; mov fp, r1; mov r7, r0
    memcpy(text, lead, sizeof lead);
    memcpy(text + STUB + 1, &wait, 4); memcpy(text + STUB + 3, &ask, 4); memcpy(text + STUB + 5, &told, 4);
    text[STUB] = text[STUB + 2] = text[STUB + 4] = 0xe51ff004; // ldr pc, [pc, #-4]
    *calls = *exits = 0;
    for (int i = 0; i < WORDS; i++) {
        uint32_t w = in[i];
        if (is_bl(w)) {
            int c = (*calls)++;
            w = jump(w, BODY + i, c == WAITING ? STUB : c == STARTED_CALL ? STUB + 4 : STUB + 2);
        } else if (is_branch(w) && (i + span(w) < 0 || i + span(w) >= WORDS)) {
            int at = OUT + 2 * (*exits)++;
            text[at] = 0xe3a00000 | (uint32_t)*exits; // mov r0, #n
            text[at + 1] = 0xe8bd8ff8;                // pop {r3-r11, pc}
            w = jump(w, BODY + i, at);
        }
        text[BODY + i] = w;
    }
    text[BODY + WORDS] = 0xe3a00000; text[BODY + WORDS + 1] = 0xe8bd8ff8; // fell through: 0
    __builtin___clear_cache((char *)text, (char *)text + 4096);
    int (*code)(void *, void *); memcpy(&code, &text, sizeof code);
    return code;
}

static void test_boards(void) {
    static const char *const first[] = {"JC11", "JC16", "JP11"}, *const second[] = {"JC11S", "JP11S"};
    static const char *const others[] = {"JP07", "JP08", "JP13", "JP14", "NH08", "NH08S", "NH10", "JP20", "JP21", "JP24", "RMZ2", "JC11X", "", "jc11"};
    for (size_t i = 0; i < 3; i++) assert(own_input_board_for(first[i], "5.4.0") && !own_input_board_for(first[i], "5.4.0-sclive4"));
    for (size_t i = 0; i < 2; i++) assert(own_input_board_for(second[i], "5.4.0-sclive4") && !own_input_board_for(second[i], "5.4.0"));
    for (size_t i = 0; i < sizeof others / sizeof *others; i++) assert(!own_input_board_for(others[i], "5.4.0") && !own_input_board_for(others[i], "5.4.0-sclive4"));
}

/* The loop at the end of the start, which starts every device of the card, on two devices of ours. `from`: the address it returns to, as the
 * function keeps it in its frame. Gives output starts * 10 + input starts, and whether the card is said to run in *told. */
struct device { void **vtable; int started, works; };
struct node { struct node *next, *prev; struct device *device; };
static int device_start(struct device *d) { d->started++; return d->works; }
static int start_loop(const unsigned char *engine, uint32_t loop, uint32_t from, int hooked, int works, int *told) {
    enum { WORDS_OF_IT = 34, NOT_RUNNING = 11, BODY = 5, OUT = BODY + WORDS_OF_IT, TRAMPOLINE = 128 };
    uint32_t *text = mmap(NULL, 4096, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(text != MAP_FAILED);
    // push {r3-r11, lr}; mov r4, r0 (first node); mov r5, r1 (the list); mov r6, r2 (the card); mov fp, r3 (the frame)
    const uint32_t lead[BODY] = {0xe92d4ff8, 0xe1a04000, 0xe1a05001, 0xe1a06002, 0xe1a0b003};
    memcpy(text, lead, sizeof lead);
    memcpy(text + BODY, engine + loop, WORDS_OF_IT * 4);
    text[BODY + NOT_RUNNING] = 0xe3a00000; text[BODY + NOT_RUNNING + 1] = 0xe8bd8ff8; // the function's own way out: return 0
    text[OUT] = 0xe3a00001; text[OUT + 1] = 0xe8bd8ff8;                               // behind the loop, where the others are told: 1
    if (hooked) { // what prepare_input_wait wrote, with this copy's addresses instead of Engine's
        uint32_t *t = text + TRAMPOLINE, at = (uint32_t)(uintptr_t)engine + loop;
        memcpy(t, (const void *)(uintptr_t)input_wait_jump[1], 13 * 4);
        assert(t[11] == at + 16 && t[12] == at + 8);
        t[11] = (uint32_t)(uintptr_t)(text + BODY + 4); t[12] = (uint32_t)(uintptr_t)(text + BODY + 2);
        text[BODY] = input_wait_jump[0]; text[BODY + 1] = (uint32_t)(uintptr_t)t;
    }
    __builtin___clear_cache((char *)text, (char *)text + 4096);
    void *vtable[16] = {0}; int (*start)(struct device *) = device_start; memcpy(&vtable[15], &start, 4);
    struct device output = {vtable, 0, 1}, input = {vtable, 0, works};
    struct node list = {0}, a = {0, 0, &output}, b = {&list, 0, &input}; a.next = &b; list.next = &a;
    unsigned char runs[32] = {0}, card[256] = {0}; uint32_t frame = from;
    const void *p = runs; memcpy(card + 52, &p, 4); p = &input; memcpy(card + 172, &p, 4);
    runs[20] = 1;
    int (*code)(void *, void *, void *, void *); memcpy(&code, &text, sizeof code);
    *told = code(&a, &list, card, &frame);
    munmap(text, 4096);
    return output.started * 10 + input.started;
}

static void test_loop(const unsigned char *engine, const struct engine_edit *look, const struct engine_edit *loop) {
    const uint32_t behind = (uint32_t)(uintptr_t)engine + look->offset + 0x1c, elsewhere = behind + 0xb0c;
    int told;
    prepare_input_wait((uintptr_t)engine, (size_t)sysconf(_SC_PAGESIZE));
    assert(input_wait_jump[1] && edit_state((uintptr_t)engine, loop) == 1);
    // Stock asks both; both run by then. Without the third site the input would be started here, five seconds before its first reader.
    assert(start_loop(engine, loop->offset, behind, 0, 1, &told) == 11 && told);
    // Ours leaves the input to its thread, and the card is said to run, in this call only.
    assert(start_loop(engine, loop->offset, behind, 1, 1, &told) == 10 && told);
    assert(start_loop(engine, loop->offset, elsewhere, 1, 1, &told) == 11 && told);
    assert(start_loop(engine, loop->offset, elsewhere, 1, 0, &told) == 11 && !told);
    assert(start_loop(engine, loop->offset, behind, 0, 0, &told) == 11 && !told);
}

static void test_engine(const char *path) {
    int fd = open(path, O_RDONLY); assert(fd >= 0);
    struct stat st; assert(!fstat(fd, &st));
    unsigned char *engine = mmap(NULL, (size_t)st.st_size, PROT_READ | PROT_WRITE, MAP_PRIVATE, fd, 0);
    assert(engine != MAP_FAILED); close(fd);
    build = NULL;
    for (unsigned i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++)
        if (memmem(engine, 4096, engine_builds[i].id, 20)) build = &engine_builds[i];
    if (!build) { printf("%s: no Engine build the hook knows\n", path); exit(1); }

    const struct engine_edit *wait = NULL, *look = NULL, *loop = NULL;
    for (unsigned i = 0; i < build->edit_count; i++)
        if (build->edits[i].feature == HF_INPUT_WAIT) {
            assert(build->edits[i].group == EDIT_INPUT_WAIT);
            const struct engine_edit **into = !wait ? &wait : !look ? &look : &loop;
            assert(!*into); *into = &build->edits[i];
        }
    if (!wait || !look || !loop) { printf("%s: the start still waits for the sound input\n", build->name); exit(1); }
    assert(look->offset - wait->offset == (LOOK_AT - WAIT_AT) * 4 && wait->size == 4 && look->size == 4 && loop->size == 8);
    uint32_t was[WORDS], now[WORDS];
    const unsigned char *block = engine + wait->offset - WAIT_AT * 4;
    memcpy(was, block, sizeof was);
    assert(edit_state((uintptr_t)engine, wait) == 1 && edit_state((uintptr_t)engine, look) == 1);

    int calls, exits;
    uint32_t *text = mmap(NULL, 4096, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(text != MAP_FAILED);
    int (*code)(void *, void *) = build_block(was, text, &calls, &exits);
    assert(calls == 4 && exits == 4); // ways out: 1 start failed, 2 a line about the output, 3 no input here, 4 a line about the input
    // Stock: as many waits as the input takes, then on; an input that failed gets its line.
    assert(same(run(code, 1, 1, 0, 1), 1, 1, 0) && same(run(code, 1, 7, 0, 1), 7, 1, 0));

    memcpy(now, was, sizeof now);
    memcpy(&now[WAIT_AT], wait->replacement, 4); memcpy(&now[LOOK_AT], look->replacement, 4);
    code = build_block(now, text, &calls, &exits);
    assert(calls == 4 && exits == 4);
    // Ours: no wait, no word about an input that has not begun; whatever its state is by then.
    for (int input = 0; input <= 3; input++) assert(same(run(code, 1, 1, input, 1), 0, 1, 0));
    // The output's line and the way of a card without an input stay Engine's own.
    assert(same(run(code, 1, 1, 0, 2), 0, 0, 2) && same(run(code, 0, 1, 0, 1), 0, 0, 3));
    test_loop(engine, look, loop);
    // One of them alone is wrong: a line for the log at every start, or still the wait. The hook writes all or none.
    memcpy(&now[LOOK_AT], &was[LOOK_AT], 4);
    code = build_block(now, text, &calls, &exits);
    assert(same(run(code, 1, 1, 0, 1), 0, 0, 4));
    assert(edit_group_stock((uintptr_t)engine, EDIT_INPUT_WAIT));
    engine[look->offset] ^= 1;
    assert(!edit_group_stock((uintptr_t)engine, EDIT_INPUT_WAIT));
    munmap(text, 4096); munmap(engine, (size_t)st.st_size);
    printf("%s: the start goes on without the sound input's five seconds, the input keeps its own start: PASS\n", build->name);
}

int main(int argc, char **argv) {
    assert(argc > 1);
    test_boards();
    for (int i = 1; i < argc; i++) test_engine(argv[i]);
    return 0;
}
