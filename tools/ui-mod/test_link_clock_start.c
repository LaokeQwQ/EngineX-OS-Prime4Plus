/* #360: the start of Engine Link's clock stream (enginesync ExchangeTimestamps), on Engine's own instructions.
 *
 * Stock starts the call, then asks for the first timestamp, then starts the first read. A call that fails at once
 * (the other unit's network dropped) is over and freed before that read, and the read runs on freed memory. The hook
 * moves StartCall() last. This test takes the ten instructions out of the real Engine file, runs them natively as they
 * are and as the hook writes them, and frees the stream (PROT_NONE) at the moment gRPC would.
 *
 * armhf: arm-linux-gnueabihf-gcc -std=gnu11 -O1 -Wall -Wextra -Werror -o t32 tools/ui-mod/test_link_clock_start.c \
 *            -ldl -lpthread && ./t32 <5.4.0 gen1 Engine> <5.4.0-sclive4 Engine>
 * arm64: gcc -std=gnu11 -O1 -Wall -Wextra -Werror -o t64 tools/ui-mod/test_link_clock_start.c -ldl -lpthread \
 *            && ./t64 <5.4.0-az04 Engine>
 */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <setjmp.h>

enum { WORDS = 10, BLOCK = WORDS * 4 };
#if defined(__aarch64__)
enum { STREAM_AT = 328, SLOT = 16, LEAD = 16 }; // handler->stream_, vtable[2], bytes of test prologue
static const uint32_t lead[] = {0xa9bd7bfd, 0xa90157f3, 0xaa0003f5, 0x910502b3}; // stp x29,x30,[sp,#-48]!; stp x19,x21,[sp,#16]; mov x21,x0; add x19,x21,#320
static const uint32_t tail[] = {0xa94157f3, 0xa8c37bfd, 0xd65f03c0};             // ldp x19,x21,[sp,#16]; ldp x29,x30,[sp],#48; ret
static int is_bl(uint32_t w) { return w >> 26 == 0x25; }
static int64_t bl_to(int64_t at, uint32_t w) { return at + ((int64_t)((int32_t)(w << 6) >> 6)) * 4; }
/* Where a branch at `at` goes, or -1: B/BL, B.cond/CBZ/CBNZ, TBZ/TBNZ. */
static int64_t branch_to(int64_t at, uint32_t w) {
    if ((w >> 26 & 0x1f) == 5) return bl_to(at, w);
    if (w >> 24 == 0x54 || (w >> 25 & 0x3f) == 0x1a) return at + (int64_t)((int32_t)(w << 8) >> 13) * 4;
    if ((w >> 25 & 0x3f) == 0x1b) return at + (int64_t)((int32_t)(w << 13) >> 18) * 4;
    return -1;
}
#else
enum { STREAM_AT = 196, SLOT = 8, LEAD = 8 };
static const uint32_t lead[] = {0xe92d4020, 0xe1a05000}; // push {r5, lr}; mov r5, r0
static const uint32_t tail[] = {0xe8bd8020};             // pop {r5, pc}
static int is_bl(uint32_t w) { return w >> 24 == 0xeb; }
static int64_t bl_to(int64_t at, uint32_t w) { return at + 8 + ((int32_t)(w << 8) >> 8) * 4; }
static int64_t branch_to(int64_t at, uint32_t w) { return (w >> 25 & 7) == 5 && w >> 28 != 15 ? bl_to(at, w) : -1; }
#endif

/* One stream as gRPC keeps it: it is freed when the call has ended, the hold is gone and nothing is pending. */
static struct {
    unsigned char *handler, *stream;
    size_t page;
    int call_fails, started, failed, hold, freed, wrote, reading;
    char order[8];
} m;
static sigjmp_buf fault;
static void *handler_vt[4], *stream_vt[4];

static void note(char c) { size_t n = strlen(m.order); assert(n + 1 < sizeof m.order); m.order[n] = c; }
/* The operations of a started call that cannot be sent fail; Engine's handler then gives up its hold. */
static void settle(void) {
    if (!m.started || !m.call_fails || m.freed || !(m.wrote || m.reading)) return;
    m.failed = 1; m.hold = 0; m.wrote = m.reading = 0; m.freed = 1;
    assert(!mprotect(m.stream, m.page, PROT_NONE));
}
static void touch_stream(void) { *(volatile unsigned char *)m.stream; }
static void start_call(void *stream) { assert(stream == m.stream); note('S'); touch_stream(); m.started = 1; settle(); }
static void request(void *handler) { // Engine's own request path: nothing is sent once the handler has seen an error
    assert(handler == m.handler); note('Q');
    if (m.failed) return;
    touch_stream(); m.wrote = 1; settle();
}
static void start_read(void *handler) { assert(handler == m.handler); note('R'); touch_stream(); m.reading = 1; settle(); }
static void on_fault(int sig) { (void)sig; siglongjmp(fault, 1); }

/* Runs the block at `code` for one stream; 1 when it touched the freed stream. */
static int run(void (*code)(void *), int call_fails) {
    memset(m.order, 0, sizeof m.order);
    m.call_fails = call_fails; m.hold = 1;
    m.started = m.failed = m.freed = m.wrote = m.reading = 0;
    assert(!mprotect(m.stream, m.page, PROT_READ | PROT_WRITE));
    *(void **)m.handler = handler_vt; *(void **)(m.handler + STREAM_AT) = m.stream; *(void **)m.stream = stream_vt;
    if (sigsetjmp(fault, 1)) return 1;
    code(m.handler);
    return 0;
}

static void test_engine(const char *path) {
    int fd = open(path, O_RDONLY); assert(fd >= 0);
    struct stat st; assert(!fstat(fd, &st));
    const unsigned char *engine = mmap(NULL, (size_t)st.st_size, PROT_READ, MAP_PRIVATE, fd, 0);
    assert(engine != MAP_FAILED); close(fd);
    build = NULL;
    for (unsigned i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++)
        if (memmem(engine, 4096, engine_builds[i].id, 20)) build = &engine_builds[i];
    if (!build) { printf("%s: no Engine build the hook knows\n", path); exit(1); }

    const struct engine_edit *e = NULL;
    for (unsigned i = 0; i < build->edit_count; i++) // the one edit that is a block of ten and belongs to link-tcp
        if (build->edits[i].feature == HF_LINK_TCP) { assert(!e); e = &build->edits[i]; }
    if (!e) { printf("%s: Engine still starts the clock stream's first read after StartCall() (#360)\n", build->name); exit(1); }
    assert(e->size == BLOCK && e->group == EDIT_ONE && !(e->offset & 3));
    const int64_t site = e->offset;
    uint32_t was[WORDS], now[WORDS];
    memcpy(was, engine + site, BLOCK); memcpy(now, e->replacement, BLOCK);
    assert(!memcmp(was, e->expected, BLOCK)); // exact stock bytes in this very Engine

    // The same instructions, StartCall()'s four moved behind the other six; the BL still reaches the same function.
    for (int i = 0; i < WORDS; i++) {
        if (is_bl(was[(i + 4) % WORDS])) assert(is_bl(now[i]) && bl_to(site + 4 * i, now[i]) == bl_to(site + 4 * ((i + 4) % WORDS), was[(i + 4) % WORDS]));
        else assert(now[i] == was[(i + 4) % WORDS]);
    }
    assert(is_bl(was[5]) && is_bl(now[1]));
    // Nothing in Engine jumps into the middle of the block.
    for (int64_t at = site - 0x20000; at < site + 0x20000; at += 4) {
        uint32_t w; memcpy(&w, engine + at, 4);
        int64_t to = branch_to(at, w);
        assert(to <= site || to >= site + BLOCK);
    }
    // Another byte anywhere in the block: this Engine is left alone.
    unsigned char copy[BLOCK];
    for (int i = 0; i < BLOCK; i++) {
        memcpy(copy, was, BLOCK); copy[i] ^= 1;
        assert(!edit_state((uintptr_t)copy - (uintptr_t)site, e));
    }

    // Engine's block at its own distance from the request function, with a small prologue and epilogue around it.
    const int64_t ask = bl_to(site + 20, was[5]);
    const int64_t low = (ask < site ? ask : site) - 4096, high = (ask > site ? ask : site) + 4096;
    const int64_t first = low - low % (int64_t)m.page;
    unsigned char *text = mmap(NULL, (size_t)(high - first), PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(text != MAP_FAILED);
#define AT(va) (text + ((va) - first))
    memcpy(AT(site - LEAD), lead, sizeof lead);
    memcpy(AT(site), was, BLOCK);
    memcpy(AT(site + BLOCK), tail, sizeof tail);
#if defined(__aarch64__)
    const uint32_t jump[] = {0x58000050, 0xd61f0200}; // ldr x16, .+8; br x16
#else
    const uint32_t jump[] = {0xe51ff004}; // ldr pc, [pc, #-4]
#endif
    void (*to)(void *) = request;
    memcpy(AT(ask), jump, sizeof jump); memcpy(AT(ask) + sizeof jump, &to, sizeof to);
    assert(!mprotect(text, (size_t)(high - first), PROT_READ | PROT_EXEC));
    __builtin___clear_cache((char *)text, (char *)text + (high - first));
    void (*code)(void *);
    void *entry = AT(site - LEAD); memcpy(&code, &entry, sizeof code);

    // Stock: fine while the other unit answers, a read on a freed stream when the call fails at once.
    assert(!run(code, 0) && !strcmp(m.order, "SQR") && m.wrote && m.reading && m.hold);
    assert(run(code, 1) && !strcmp(m.order, "SQR") && m.freed);
    // As the hook writes it: the same three steps, once each; the failed call ends after the block has let go of it.
    assert(!mprotect(text, (size_t)(high - first), PROT_READ | PROT_WRITE));
    assert(edit_state((uintptr_t)text - (uintptr_t)first, e) == 1);
    memcpy(AT(site), e->replacement, BLOCK);
    assert(edit_state((uintptr_t)text - (uintptr_t)first, e) == 2);
    assert(!mprotect(text, (size_t)(high - first), PROT_READ | PROT_EXEC));
    __builtin___clear_cache((char *)text, (char *)text + (high - first));
    assert(!run(code, 0) && !strcmp(m.order, "QRS") && m.wrote && m.reading && m.hold);
    assert(!run(code, 1) && !strcmp(m.order, "QRS") && m.freed);
#undef AT
    munmap(text, (size_t)(high - first)); munmap((void *)(uintptr_t)engine, (size_t)st.st_size);
    printf("%s: clock stream at 0x%llx: stock reads a freed stream when the call fails at once, StartCall() last does not: PASS\n",
           build->name, (long long)site);
}

int main(int argc, char **argv) {
    assert(argc > 1);
    m.page = (size_t)sysconf(_SC_PAGESIZE);
    m.handler = mmap(NULL, m.page, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    m.stream = mmap(NULL, m.page, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(m.handler != MAP_FAILED && m.stream != MAP_FAILED);
    void (*fn)(void *) = start_read; memcpy(&handler_vt[2], &fn, sizeof fn);
    fn = start_call; memcpy(&stream_vt[2], &fn, sizeof fn);
    _Static_assert(SLOT == 2 * sizeof(void *), "both calls go through vtable[2]");
    struct sigaction sa = {.sa_handler = on_fault};
    assert(!sigaction(SIGSEGV, &sa, NULL) && !sigaction(SIGBUS, &sa, NULL));
    for (int i = 1; i < argc; i++) test_engine(argv[i]);
    return 0;
}
