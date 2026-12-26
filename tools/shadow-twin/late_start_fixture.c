/* Twin only, never shipped (#360): shows the start of Engine Link's clock stream and holds it for a moment.
 *
 * Engine opens the stream on its sync thread: StartCall(), first timestamp request, first StartRead(). The request asks
 * std::chrono::steady_clock for the time, so an own steady_clock::now() sees every start. When a call has failed, that
 * request's write fails too and Engine lets go of the stream there: the gap that matters is between that write and the
 * read. The request ends with protobuf's ArenaStringPtr::Destroy(), so LATE_START_MS=<n> keeps the sync thread in it for
 * n ms, which is what a busy deck does when the audio threads take the core; it changes no other behaviour. Without it
 * the fixture only counts the starts.
 * On a crash it logs where: offsets in Engine and the thread's name, then lets the process die as it would have.
 *
 * arm-linux-gnueabihf-gcc -O2 -shared -fPIC -Wall -Wextra tools/shadow-twin/late_start_fixture.c -o late-start-fixture.so -ldl
 */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <link.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/syscall.h>
#include <time.h>
#include <ucontext.h>
#include <unistd.h>

/* The BL to the request function in the stream's start, and the addresses after its clock call and after its last
 * Destroy() call, behind the write. Stock and the hook's
 * order have the BL at different places of the same ten instructions. */
static const struct { unsigned char id[4]; uint32_t start_stock, start_hook, clock_ret, sent_ret; } engines[] = {
    {{0xcc, 0x22, 0x3c, 0x87}, 0x17e4ae4, 0x17e4ad4, 0x181f328, 0x181f3e4}, /* 5.4.0 gen1 */
};
static uintptr_t base, limit, clock_ret, sent_ret, start_stock, start_hook;
static long late_ms;
static unsigned starts;
static __thread int starting;

static int find_engine(struct dl_phdr_info *info, size_t size, void *arg) {
    (void)size; (void)arg;
    for (int i = 0; i < info->dlpi_phnum; i++) {
        const ElfW(Phdr) *p = &info->dlpi_phdr[i];
        if (p->p_type == PT_LOAD && !p->p_offset) limit = info->dlpi_addr + p->p_memsz;
        if (p->p_type != PT_NOTE) continue;
        for (size_t k = 0; k < sizeof engines / sizeof *engines; k++)
            if (memmem((void *)(info->dlpi_addr + p->p_vaddr), p->p_memsz, engines[k].id, 4)) {
                base = info->dlpi_addr;
                clock_ret = base + engines[k].clock_ret;
                sent_ret = base + engines[k].sent_ret;
                start_stock = base + engines[k].start_stock;
                start_hook = base + engines[k].start_hook;
            }
    }
    return 1; /* the program itself is the first object */
}

static void say(const char *text, int n) { if (n > 0) syscall(SYS_write, 2, text, (size_t)n); }

static void crashed(int sig, siginfo_t *info, void *context) {
    const ucontext_t *u = context;
    char name[16] = "", line[160];
    prctl(PR_GET_NAME, name);
    const uintptr_t pc = u->uc_mcontext.arm_pc, lr = u->uc_mcontext.arm_lr;
    say(line, snprintf(line, sizeof line, "late-start: signal %d in %s at %s%#lx, called from %s%#lx, address %p\n", sig, name,
                       pc >= base && pc < limit ? "Engine+" : "", (unsigned long)(pc >= base && pc < limit ? pc - base : pc),
                       lr >= base && lr < limit ? "Engine+" : "", (unsigned long)(lr >= base && lr < limit ? lr - base : lr), info->si_addr));
    const uint32_t *sp = (const uint32_t *)u->uc_mcontext.arm_sp; /* code addresses on the stack: the way there */
    for (int i = 0, shown = 0; i < 256 && shown < 14; i++)
        if (sp[i] >= base + 0x100000 && sp[i] < limit)
            say(line, snprintf(line, sizeof line, "late-start:   stack Engine+%#lx\n", (unsigned long)(sp[i] - base))), shown++;
    signal(sig, SIG_DFL);
}

struct time_point { long long ns; };
struct time_point _ZNSt6chrono3_V212steady_clock3nowEv(void);
struct time_point _ZNSt6chrono3_V212steady_clock3nowEv(void) {
    if (base && (uintptr_t)__builtin_return_address(0) == clock_ret) {
        const uintptr_t *sp = __builtin_frame_address(0);
        int start = 0;
        for (int i = 0; i < 96 && !start; i++) start = sp[i] == start_stock ? 1 : sp[i] == start_hook ? 2 : 0;
        if (start) {
            char line[96];
            struct timespec at;
            clock_gettime(CLOCK_REALTIME, &at);
            if (__atomic_add_fetch(&starts, 1, __ATOMIC_RELAXED) == 1) {
                struct sigaction sa = {.sa_sigaction = crashed, .sa_flags = SA_SIGINFO};
                sigaction(SIGSEGV, &sa, NULL); sigaction(SIGBUS, &sa, NULL); sigaction(SIGABRT, &sa, NULL); sigaction(SIGILL, &sa, NULL);
            }
            say(line, snprintf(line, sizeof line, "late-start: clock stream start %u (%s order) at %02ld:%02ld:%02ld.%03ld\n", starts, start == 1 ? "stock" : "hook",
                               (long)at.tv_sec / 3600 % 24, (long)at.tv_sec / 60 % 60, (long)at.tv_sec % 60, at.tv_nsec / 1000000));
            starting = 1;
        }
    }
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (struct time_point){t.tv_sec * 1000000000ll + t.tv_nsec};
}

/* The request keeps Engine's stream handler in r5. */
void _ZN6google8protobuf8internal14ArenaStringPtr7DestroyEv(void *self);
__attribute__((naked)) void _ZN6google8protobuf8internal14ArenaStringPtr7DestroyEv(void *self) {
    (void)self;
    __asm__("mov r1, r5\n\tb late_start_destroy");
}

__attribute__((used)) void late_start_destroy(void *self, const unsigned char *handler);
void late_start_destroy(void *self, const unsigned char *handler) {
    static void (*real)(void *);
    if (!real) *(void **)&real = dlsym(RTLD_NEXT, "_ZN6google8protobuf8internal14ArenaStringPtr7DestroyEv");
    real(self);
    if (starting && (uintptr_t)__builtin_return_address(0) == sent_ret) {
        starting = 0;
        if (late_ms) nanosleep(&(struct timespec){late_ms / 1000, late_ms % 1000 * 1000000}, NULL);
        /* handler: write failed (+0x44), hold given up (+200); stream (+196): gRPC's count of what is outstanding */
        const unsigned char *stream = *(unsigned char *const *)(handler + 196);
        char line[128];
        say(line, snprintf(line, sizeof line, "late-start: held %ld ms: write failed %d, let go %d, outstanding %d, call started %d\n",
                           late_ms, handler[0x44], handler[200], *(const int *)(stream + 0x51c), stream[0x520]));
    }
}

__attribute__((constructor)) static void init(void) {
    const char *ms = getenv("LATE_START_MS");
    late_ms = ms ? strtol(ms, NULL, 10) : 0;
    dl_iterate_phdr(find_engine, NULL);
}
