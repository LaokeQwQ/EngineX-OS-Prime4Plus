/*
 * EngineX OS — sandbox only, never shipped: which thread calls what of Engine's platters (#506).
 *
 *   <arm-linux-gnueabihf->gcc -shared -fPIC -O2 -Wall -Wextra -Werror -o platter-callers.so platter-callers.c -ldl -lpthread
 *   SBX_PRELOAD=platter-callers.so ... dvs-sandbox.sh ...      then <root>/tmp/platter-callers.txt, written anew every second, and once more at the end: <work dir>/platter-callers.txt
 *
 * Preloaded into the real Engine it puts an instruction that no processor knows at the entry of JogWheelScratchControl's functions: "put it and its deck together", "part them", "a
 * hand is on it", its state, its speeds for a block, its end. The signal says who came: thread, caller, object. Then the replaced instruction is done by hand and the function goes on.
 * Nothing waits and nothing is allocated in the signal, so it works on the sound threads as well. The addresses are those of 5.4.0; another program is left alone.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#define _GNU_SOURCE
#include <pthread.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/syscall.h>
#include <time.h>
#include <ucontext.h>
#include <unistd.h>

enum { JOIN, PART, IDLE, STATE, TOUCH, SPEEDS, PREPARE, END1, END0, BLOCK, ALL };
static const char *const NAMES[ALL] = {"join", "part", "part when idle", "state", "touch", "speeds", "prepare", "destroyed", "destroyed and freed", "a deck's block"};
#ifdef __aarch64__
static const uint32_t PROGRAMS[][ALL] = {{0xf851e0, 0xf853ac, 0x10a1624, 0xf857cc, 0x109f784, 0x10a1310, 0x10a10cc, 0x10ac940, 0x10acca0, 0xf765c4}};
#define UNKNOWN 0x00000000u             /* udf #0 */
enum { PLATTER = 0x38 };                /* a deck's word for the platter that is joined to it */
#else
static const uint32_t PROGRAMS[][ALL] = {{0xebe6e0, 0xebe8d8, 0, 0xebec2c, 0xfe3be0, 0xfe60ec, 0xfe5e2c, 0xff8930, 0xff8cd8, 0xea0b5c},
                                         {0xecbfd8, 0xecc1d0, 0, 0xecc524, 0xff4b20, 0xff70a4, 0xff6de8, 0x1009bd8, 0x1009f7c, 0xeb3bfc}};
#define UNKNOWN 0xe7f000f0u             /* udf #0 */
enum { PLATTER = 0x24 };
#endif

struct event { uint32_t what, tid, arg; uintptr_t from, object; double at; };
enum { EVENTS = 1 << 18, SPEEDS_MOST = 4000 };
static struct event events[EVENTS];
static uint32_t count, speeds_seen, decks_threads[32];   /* the threads that asked a platter for its speeds: sound threads */
static uintptr_t base, end, hook_from, hook_to;
static uint32_t *places[ALL], was[ALL];
static struct sigaction before;

/* A deck's blocks are far too many for the list: only when one comes with a platter and the last came without, or the other way round, or after a pause. */
static struct { uintptr_t object; double at; uint32_t with, blocks[2]; } decks[16];

static double now(void) { struct timespec t; clock_gettime(CLOCK_MONOTONIC, &t); return (double)t.tv_sec + 1e-9 * (double)t.tv_nsec; }

/* The one instruction that was replaced. Returns 0 if it is of a kind that is not known here. */
static int by_hand(uint32_t w, mcontext_t *m, int only_ask) {
#ifdef __aarch64__
    if (w != 0xd503233fu) return 0;     /* paciasp: nothing on a processor without it, and the sandbox hosts have none */
    if (!only_ask) m->pc += 4;
    return 1;
#else
    unsigned long *r = &m->arm_r0;
    if ((w & 0xfffff0f0u) == 0xe16d40f0u) {            /* strd r4, r5, [sp, #-n]! */
        if (only_ask) return 1;
        m->arm_sp -= (w >> 4 & 0xf0u) | (w & 15u);
        ((uint32_t *)m->arm_sp)[0] = r[4]; ((uint32_t *)m->arm_sp)[1] = r[5];
    } else if ((w & 0xffff0000u) == 0xe59f0000u) {     /* ldr rN, [pc, #n] */
        if (only_ask) return 1;
        r[w >> 12 & 15u] = *(const uint32_t *)(m->arm_pc + 8u + (w & 0xfffu));
    } else if ((w & 0xfffff000u) == 0xe52db000u) {     /* str fp, [sp, #-n]! */
        if (only_ask) return 1;
        m->arm_sp -= w & 0xfffu;
        *(uint32_t *)m->arm_sp = m->arm_fp;
    } else {
        return 0;
    }
    m->arm_pc += 4;
    return 1;
#endif
}

static void put(uint32_t *at, uint32_t w) {
    __atomic_store_n(at, w, __ATOMIC_RELEASE);
    __builtin___clear_cache((char *)at, (char *)(at + 1));
}

static void on_signal(int sig, siginfo_t *info, void *context) {
    mcontext_t *m = &((ucontext_t *)context)->uc_mcontext;
#ifdef __aarch64__
    const uintptr_t pc = m->pc, from = m->regs[30], object = m->regs[0], arg = m->regs[1];
#else
    const uintptr_t pc = m->arm_pc, from = m->arm_lr, object = m->arm_r0, arg = m->arm_r1;
#endif
    for (unsigned i = 0u; i < ALL; i++) {
        if (!places[i] || pc != (uintptr_t)places[i]) continue;
        if (i == BLOCK) {
            const uint32_t with = *(void **)(object + PLATTER) != NULL; const double t = now(); unsigned d = 0u;
            for (; d < 16u; d++) { uintptr_t none = 0u; if (__atomic_compare_exchange_n(&decks[d].object, &none, object, 0, __ATOMIC_RELAXED, __ATOMIC_RELAXED) || none == object) break; }
            const int same = d < 16u && decks[d].at > 0.0 && decks[d].with == with && t - decks[d].at < 0.1;
            if (d < 16u) { decks[d].at = t; decks[d].with = with; decks[d].blocks[with]++; }
            if (same) { (void)by_hand(was[i], m, 0); return; }
        }
        const uint32_t n = __atomic_fetch_add(&count, 1u, __ATOMIC_RELAXED), tid = (uint32_t)syscall(SYS_gettid);
        uint32_t more = i == TOUCH ? (uint32_t)arg & 1u : i == BLOCK ? *(void **)(object + PLATTER) != NULL : 0u;
        for (unsigned k = 0u; i == SPEEDS && k < 32u; k++) {
            uint32_t none = 0u;
            if (__atomic_compare_exchange_n(&decks_threads[k], &none, tid, 0, __ATOMIC_RELAXED, __ATOMIC_RELAXED) || none == tid) break;
        }
        for (unsigned k = 0u; (i == END1 || i == END0) && k < 32u; k++) more += decks_threads[k] && !syscall(SYS_tgkill, getpid(), decks_threads[k], 0);
        if (n < EVENTS) events[n] = (struct event){i, tid, more, from, object, now()};
        (void)by_hand(was[i], m, 0);
        if (i == SPEEDS && __atomic_add_fetch(&speeds_seen, 1u, __ATOMIC_RELAXED) == SPEEDS_MOST) put(places[i], was[i]); /* every block of every deck: enough is enough */
        return;
    }
    if (before.sa_flags & SA_SIGINFO && before.sa_sigaction) before.sa_sigaction(sig, info, context);
    else { signal(sig, SIG_DFL); raise(sig); }
}

static const char *comm(uint32_t tid, char *b, size_t size) {
    static struct { uint32_t tid; char name[20]; } known[256];     /* a thread's name is known after its end, too */
    unsigned k = 0u;
    char p[64]; snprintf(p, sizeof p, "/proc/self/task/%u/comm", tid); b[0] = 0;
    FILE *f = fopen(p, "r");
    if (f) { if (fgets(b, (int)size, f)) b[strcspn(b, "\n")] = 0; fclose(f); }
    while (k < 255u && known[k].tid && known[k].tid != tid) k++;
    if (b[0]) { known[k].tid = tid; snprintf(known[k].name, sizeof known[k].name, "%.19s", b); return b; }
    return known[k].tid == tid ? known[k].name : "(ended)";
}

static void more(struct event e, char *b, size_t size) {
    b[0] = 0;
    if (e.what == TOUCH) snprintf(b, size, "%s", e.arg ? ", a hand comes" : ", it goes");
    if (e.what == BLOCK) snprintf(b, size, "%s", e.arg ? ", with a platter" : ", without a platter");
    if (e.what == END1 || e.what == END0) snprintf(b, size, ", %u sound threads are still there", e.arg);
}

static void where(uintptr_t a, char *b, size_t size) {
    if (a >= base && a < end) snprintf(b, size, "Engine+0x%lx", (unsigned long)(a - base));
    else snprintf(b, size, "%s", a >= hook_from && a < hook_to ? "OUR HOOK" : "a library");
}

static void tell(double since) {
    static struct { struct event e; uint32_t n; } rows[512];
    static uintptr_t objects[64];
    unsigned have = 0u, things = 0u; char name[64], from[64], and[64];
    const uint32_t n = __atomic_load_n(&count, __ATOMIC_ACQUIRE), top = n < EVENTS ? n : EVENTS;
    for (uint32_t k = 0u; k < top; k++) {
        const struct event e = events[k]; unsigned i = 0u, o = 0u;
        while (i < have && !(rows[i].e.what == e.what && rows[i].e.tid == e.tid && rows[i].e.from == e.from && rows[i].e.arg == e.arg)) i++;
        if (i == have && have < 512u) { rows[have].e = e; rows[have++].n = 0u; }
        if (i < 512u) rows[i].n++;
        while (o < things && objects[o] != e.object) o++;
        if (o == things && things < 64u) objects[things++] = e.object;
    }
    FILE *f = fopen("/tmp/platter-callers.new", "w");
    if (!f) return;
    fprintf(f, "%.0f s, %u calls%s, %u platters:", now() - since, n, n > EVENTS ? " (the list is full)" : "", things);
    for (unsigned o = 0u; o < things; o++) fprintf(f, " %c=%lx", 'A' + (char)(o % 26u), (unsigned long)objects[o]);
    fputc('\n', f);
    for (unsigned w = 0u; w < ALL; w++)
        for (unsigned i = 0u; i < have; i++)
            if (rows[i].e.what == w) {
                where(rows[i].e.from, from, sizeof from); more(rows[i].e, and, sizeof and);
                fprintf(f, "%-20s %6u times by thread %u %-16s from %s%s\n", NAMES[w], rows[i].n, rows[i].e.tid, comm(rows[i].e.tid, name, sizeof name), from, and);
            }
    for (unsigned d = 0u; d < 16u && decks[d].object; d++) fprintf(f, "deck %lx: %u blocks with a platter, %u without\n", (unsigned long)decks[d].object, decks[d].blocks[1], decks[d].blocks[0]);
    fprintf(f, "\n");
    for (uint32_t k = 0u, shown = 0u; k < top && shown < 4000u; k++) {
        const struct event e = events[k]; unsigned o = 0u;
        if (e.what == SPEEDS) continue;
        while (o < things && objects[o] != e.object) o++;
        where(e.from, from, sizeof from); more(e, and, sizeof and); shown++;
        fprintf(f, "%9.4f %-20s %c %-16s from %s%s\n", e.at - since, NAMES[e.what], 'A' + (char)(o % 26u), comm(e.tid, name, sizeof name), from, and);
    }
    fclose(f);
    rename("/tmp/platter-callers.new", "/tmp/platter-callers.txt");
}

static double begun;
static void *work(void *unused) {
    (void)unused;
    const double since = begun = now();
    sleep(6);
    char line[512]; FILE *f = fopen("/proc/self/maps", "r");
    while (f && fgets(line, sizeof line, f)) {
        unsigned long a, b;
        if (sscanf(line, "%lx-%lx", &a, &b) != 2) continue;
        if (strstr(line, "/usr/Engine/Engine")) { if (!base) base = a; end = b; }
        if (strstr(line, "libengine-ui-hook.so")) { if (!hook_from) hook_from = a; hook_to = b; }
    }
    if (f) fclose(f);
    const uint32_t *p = NULL;
    for (unsigned i = 0u; base && i < sizeof PROGRAMS / sizeof *PROGRAMS; i++) {
        unsigned good = 0u, all = 0u;
        for (unsigned k = 0u; k < ALL; k++)
            if (PROGRAMS[i][k]) { all++; if (base + PROGRAMS[i][k] < end && by_hand(*(const uint32_t *)(base + PROGRAMS[i][k]), NULL, 1)) good++; }
        if (good == all) { p = PROGRAMS[i]; break; }
    }
    if (!p) { fprintf(stderr, "platter-callers: not a program it knows\n"); return NULL; }
    struct sigaction s = {.sa_flags = SA_SIGINFO | SA_NODEFER};
    s.sa_sigaction = on_signal;
    sigaction(SIGILL, &s, &before);
    const uintptr_t page = (uintptr_t)sysconf(_SC_PAGESIZE);
    for (unsigned k = 0u; k < ALL; k++) {
        if (!p[k]) continue;
        uint32_t *at = (uint32_t *)(base + p[k]);
        if (mprotect((void *)((uintptr_t)at & ~(page - 1u)), page, PROT_READ | PROT_WRITE | PROT_EXEC)) continue;
        was[k] = *at; places[k] = at;
        __atomic_thread_fence(__ATOMIC_SEQ_CST);
        put(at, UNKNOWN);
    }
    fprintf(stderr, "platter-callers: it listens\n");
    for (;;) { sleep(1); tell(since); }
}

__attribute__((destructor)) static void last(void) { if (count) tell(begun); } /* the ends of the platters are Engine's own end */

__attribute__((constructor)) static void start(void) {
    char exe[256]; const ssize_t n = readlink("/proc/self/exe", exe, sizeof exe - 1u);
    if (n < 18 || strncmp(exe + n - 18, "/usr/Engine/Engine", 18)) return;
    pthread_t t;
    if (!pthread_create(&t, NULL, work, NULL)) pthread_detach(t);
}
