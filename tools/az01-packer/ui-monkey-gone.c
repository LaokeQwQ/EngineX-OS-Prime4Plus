/* Sandbox only (ui-monkey.sh), never shipped: says which destroyed QObject a crash is about.
 *
 * Preloaded, it notes every QObject destroyed (address, class, time, a piece of the stack). When ui-monkey-log.c sees a crash,
 * /tmp/uimk-crash.txt gets the call stack, the destroyed object the crash reads, who destroyed it and how long before, and the
 * JavaScript line that asked for it.
 * UIMONKEY_POISON=1: the memory of a destroyed QObject is kept back and filled with a pointer to a page nobody may read, so every
 * late use faults, instead of depending on who got the memory next. Stock's screens stay up with it.
 *   <cc> -O2 -Wall -Wextra -Werror -shared -fPIC -fno-omit-frame-pointer -o ui-monkey-gone.so ui-monkey-gone.c -ldl -lpthread */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <malloc.h>
#include <pthread.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/syscall.h>
#include <sys/uio.h>
#include <time.h>
#include <ucontext.h>
#include <unistd.h>

#define RING 49152u
#define WORDS (1280 / sizeof(uintptr_t))
struct gone { uintptr_t at, vptr; uint32_t ms, tid; uintptr_t stack[WORDS]; };
static struct gone *ring;
static uint32_t ring_n;
static uintptr_t poison;
static uint32_t t0;

static uint32_t ms_now(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint32_t)((uint64_t)t.tv_sec * 1000u + (uint64_t)t.tv_nsec / 1000000u);
}

__attribute__((constructor)) static void start(void) {
    t0 = ms_now();
    ring = mmap(NULL, RING * sizeof *ring, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    if (ring == MAP_FAILED) ring = NULL;
    if (getenv("UIMONKEY_POISON")) {
        void *p = mmap(NULL, 1 << 20, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
        if (p != MAP_FAILED) poison = (uintptr_t)p + (1 << 19);
    }
}

/* ---- destroyed objects ---- */
static __thread uintptr_t pending[64];
static __thread unsigned pending_n;
static __thread uintptr_t stack_top;

static uintptr_t top_of_stack(void) {
    pthread_attr_t a;
    void *base = NULL;
    size_t size = 0;
    if (!stack_top) {
        if (pthread_getattr_np(pthread_self(), &a) == 0) { pthread_attr_getstack(&a, &base, &size); pthread_attr_destroy(&a); }
        stack_top = (uintptr_t)base + size;
    }
    return stack_top;
}

void object_gone(void *self) __asm__("_ZN7QObjectD2Ev");
void object_gone(void *self) {
    static void (*real)(void *);
    if (!real) *(void **)&real = dlsym(RTLD_NEXT, "_ZN7QObjectD2Ev");
    if (ring) {
        struct gone *g = &ring[__atomic_fetch_add(&ring_n, 1, __ATOMIC_RELAXED) % RING];
        uintptr_t sp = (uintptr_t)__builtin_frame_address(0) & ~(sizeof(uintptr_t) - 1), top = top_of_stack();
        size_t n = top > sp ? (top - sp) / sizeof(uintptr_t) : 0;
        if (n > WORDS) n = WORDS;
        g->at = (uintptr_t)self;
        g->vptr = *(uintptr_t *)self;
        g->ms = ms_now() - t0;
        g->tid = (uint32_t)syscall(SYS_gettid);
        memcpy(g->stack, (void *)sp, n * sizeof(uintptr_t));
        if (n < WORDS) memset(g->stack + n, 0, (WORDS - n) * sizeof(uintptr_t));
    }
    real(self);
    if (poison) {
        ((uintptr_t *)self)[1] = poison;
        pending[pending_n++ % 64] = (uintptr_t)self;
    }
}

#define KEPT 65536u
static void *kept[KEPT];
static uint32_t kept_n;
static pthread_mutex_t kept_mu = PTHREAD_MUTEX_INITIALIZER;
static void give_back(void *p) {
    static __thread int inside;
    if (p && poison && pending_n && !inside) {
        size_t size = malloc_usable_size(p);
        int hit = 0;
        for (unsigned i = 0; i < 64; i++)
            if (pending[i] >= (uintptr_t)p && pending[i] < (uintptr_t)p + size) { pending[i] = 0; hit = 1; }
        if (hit) {
            inside = 1;
            for (size_t i = 0; i < size / sizeof(uintptr_t); i++) ((uintptr_t *)p)[i] = poison;
            pthread_mutex_lock(&kept_mu);
            void *old = kept[kept_n % KEPT];
            kept[kept_n++ % KEPT] = p;
            pthread_mutex_unlock(&kept_mu);
            free(old);
            inside = 0;
            return;
        }
    }
    free(p);
}
void del1(void *p) __asm__("_ZdlPv");
void del1(void *p) { give_back(p); }
#if defined(__aarch64__)
void del2(void *p, size_t n) __asm__("_ZdlPvm");
#else
void del2(void *p, size_t n) __asm__("_ZdlPvj");
#endif
void del2(void *p, size_t n) { (void)n; give_back(p); }

/* ---- the crash ---- */
struct map { uintptr_t from, to, off; int exec; char name[48]; };
static struct map maps[4096];
static int maps_n;

static void read_maps(void) {
    char line[600];
    FILE *f = fopen("/proc/self/maps", "r");
    while (f && maps_n < 4096 && fgets(line, sizeof line, f)) {
        unsigned long long from, to, off;
        char perm[8] = "", path[400] = "";
        if (sscanf(line, "%llx-%llx %7s %llx %*s %*s %399s", &from, &to, perm, &off, path) < 4) continue;
        struct map *m = &maps[maps_n++];
        m->from = (uintptr_t)from; m->to = (uintptr_t)to; m->off = (uintptr_t)off; m->exec = perm[2] == 'x';
        const char *b = strrchr(path, '/');
        snprintf(m->name, sizeof m->name, "%s", path[0] ? (b ? b + 1 : path) : "jit");
    }
    if (f) fclose(f);
}
static const struct map *map_of(uintptr_t a) {
    for (int i = 0; i < maps_n; i++) if (a >= maps[i].from && a < maps[i].to) return &maps[i];
    return NULL;
}
static int peek(uintptr_t a, void *to, size_t n) {
    struct iovec l = { to, n }, r = { (void *)a, n };
    return process_vm_readv(getpid(), &l, 1, &r, 1, 0) == (ssize_t)n;
}
static void text_at(uintptr_t a, char *to, size_t n) {
    size_t i = 0;
    for (; i + 1 < n && peek(a + i, to + i, 1) && to[i]; i++) if ((unsigned char)to[i] < 0x20) to[i] = '?';
    to[i] = 0;
}
static void class_of(uintptr_t vptr, char *to, size_t n) {
    uintptr_t info = 0, name = 0;
    snprintf(to, n, "?");
    if (peek(vptr - sizeof(uintptr_t), &info, sizeof info) && info && peek(info + sizeof(uintptr_t), &name, sizeof name) && name) text_at(name, to, n);
}
static int is_return(uintptr_t w) {
    uint32_t insn;
#if defined(__aarch64__)
    if ((w & 3) || !peek(w - 4, &insn, 4)) return 0;
    return insn >> 26 == 0x25 || (insn & 0xFFFFFC1Fu) == 0xD63F0000u;
#else
    if (w & 1) {
        uint16_t half[2];
        if (!peek((w & ~1u) - 4, half, 4)) return 0;
        return ((half[0] & 0xF800) == 0xF000 && (half[1] & 0xC000) == 0xC000) || (half[1] & 0xFF87) == 0x4780;
    }
    if ((w & 3) || !peek(w - 4, &insn, 4)) return 0;
    return (insn & 0x0F000000u) == 0x0B000000u || (insn & 0x0FFFFFF0u) == 0x012FFF30u || insn >> 25 == 0x7D;
#endif
}
static void name_of(FILE *to, uintptr_t w) {
    const struct map *m = map_of(w);
    Dl_info d;
    if (!m) { fprintf(to, "0x%llx", (unsigned long long)w); return; }
    fprintf(to, "%s+0x%llx", m->name, (unsigned long long)(w - m->from + m->off));
    if (strcmp(m->name, "jit") && dladdr((void *)w, &d) && d.dli_sname) fprintf(to, " %s+0x%llx", d.dli_sname, (unsigned long long)(w - (uintptr_t)d.dli_saddr));
}
static void frames(FILE *to, const uintptr_t *words, size_t n, int limit) {
    for (size_t i = 0; i < n && limit > 0; i++) {
        const struct map *m = map_of(words[i]);
        if (!m || !m->exec || !is_return(words[i])) continue;
        fprintf(to, "GONE   #%zu ", i);
        name_of(to, words[i]);
        fputc('\n', to);
        limit--;
    }
}
static void about(FILE *to, uintptr_t dead, int most) {
    uint32_t last = ring_n, first = last > RING ? last - RING : 0, now = ms_now() - t0;
    char cls[256];
    fprintf(to, "GONE OBJECT 0x%llx: destroyed objects noted %u, looking at the last %u\n", (unsigned long long)dead, last, last - first);
    for (uint32_t i = last; i > first && most > 0; i--) {
        struct gone *g = &ring[(i - 1) % RING];
        if (g->at != dead) continue;
        class_of(g->vptr, cls, sizeof cls);
        fprintf(to, "GONE DESTROYED 0x%llx class=%s %u ms before (at %u ms, #%u from the end) tid=%u\n", (unsigned long long)dead, cls, now - g->ms, g->ms, last - i, g->tid);
        frames(to, g->stack, WORDS, 60);
        most--;
    }
}

/* Called by ui-monkey-log.c's handler when it is there (weak); also usable from gdb. */
void uimk_crash_more(FILE *to, int sig, siginfo_t *info, void *context);
void uimk_crash_more(FILE *to, int sig, siginfo_t *info, void *context) {
    const ucontext_t *u = context;
    static uintptr_t words[8192];
    uintptr_t reg[31] = {0}, sp, pc, wrap;
    int regs;
    read_maps();
#if defined(__aarch64__)
    regs = 31;
    for (int i = 0; i < regs; i++) reg[i] = u->uc_mcontext.regs[i];
    sp = u->uc_mcontext.sp; pc = u->uc_mcontext.pc;
#else
    regs = 16;
    memcpy(reg, &u->uc_mcontext.arm_r0, 16 * sizeof reg[0]);
    sp = u->uc_mcontext.arm_sp; pc = u->uc_mcontext.arm_pc;
#endif
    fprintf(to, "GONE CRASH signal %d at address %p, %u ms after the start, pc ", sig, info->si_addr, ms_now() - t0);
    name_of(to, pc);
    fprintf(to, "\nGONE REGS");
    for (int i = 0; i < regs; i++) fprintf(to, " r%d=%llx", i, (unsigned long long)reg[i]);
    fprintf(to, "\n");
    fflush(to);
    size_t n = 0;
    while (n < 8192 && peek(sp + n * sizeof(uintptr_t), &words[n], sizeof(uintptr_t))) n++;
    fprintf(to, "GONE STACK %zu words\n", n);
    frames(to, words, n, 160);
    fflush(to);
    wrap = (uintptr_t)dlsym(RTLD_DEFAULT, "_ZN3QV414QObjectWrapper4wrapEPNS_15ExecutionEngineEP7QObject");
    if (wrap && pc >= wrap && pc < wrap + 0x90) {
#if defined(__aarch64__)
        uintptr_t engine = reg[0], object = reg[1];
#else
        uintptr_t engine = reg[12], object = reg[2];
        /* loadProperty() keeps the object it reads from in r6 and the QQmlPropertyData in r4 (5.4.0's libQt6Qml, armhf). */
        uintptr_t vptr = 0;
        int16_t core = -1;
        char cls[256] = "";
        if (peek(reg[6], &vptr, sizeof vptr)) class_of(vptr, cls, sizeof cls);
        peek(reg[4] + 4, &core, sizeof core);
        fprintf(to, "GONE READ FROM 0x%llx class=%s property index %d\n", (unsigned long long)reg[6], cls, core);
        fflush(to);
#endif
        about(to, object, 3);
        fflush(to);
        const char *(*trace)(void *) = (const char *(*)(void *))dlsym(RTLD_DEFAULT, "qt_v4StackTraceForEngine");
        if (trace) { const char *t = trace((void *)engine); fprintf(to, "GONE JS %s\n", t ? t : "none"); }
        fflush(to);
#if !defined(__aarch64__)
        if (vptr && core >= 0) {
            const void *meta = (*(const void *(**)(void *))vptr)((void *)reg[6]);
            const char *(*cname)(const void *) = (const char *(*)(const void *))dlsym(RTLD_DEFAULT, "_ZNK11QMetaObject9classNameEv");
            void (*prop)(void *, const void *, int) = (void (*)(void *, const void *, int))dlsym(RTLD_DEFAULT, "_ZNK11QMetaObject8propertyEi");
            const char *(*pname)(const void *) = (const char *(*)(const void *))dlsym(RTLD_DEFAULT, "_ZNK13QMetaProperty4nameEv");
            uintptr_t p[16] = {0};
            if (meta && cname && prop && pname) { prop(p, meta, core); fprintf(to, "GONE PROPERTY %s.%s\n", cname(meta), pname(p)); }
            fflush(to);
        }
#endif
    } else {
        /* Any other crash: every register that is the address of a destroyed object. */
        for (int i = 0; i < regs; i++) {
            uint32_t last = ring_n, first = last > RING ? last - RING : 0;
            for (uint32_t k = last; reg[i] && k > first; k--) if (ring[(k - 1) % RING].at == reg[i]) { fprintf(to, "GONE r%d is a destroyed object\n", i); about(to, reg[i], 1); break; }
        }
    }
    fflush(to);
}
