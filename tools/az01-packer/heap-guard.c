/* Sandbox only, never shipped: says who damages the memory of the real Engine, not who stumbles over it.
 *
 * Preloaded, every block of malloc's (operator new, Qt, SQLite, our library) gets 16 marked bytes before and behind it, and is
 * listed with its size, thread, time and the top of the caller's stack. A freed block is filled with 0xDB and kept back for a while.
 * Reported to stderr and /tmp/heap-guard.txt, with the call chain of whoever asked for the block (and freed it):
 *   WROTE PAST    bytes before or behind a live block were changed (found at its free, at a look over all blocks every 2 s, at a crash)
 *   WROTE FREED   a block was changed after its free
 *   NOT A BLOCK   free() or realloc() of something that is no live block (twice freed, never allocated, inside another block)
 * After a report the program goes on, up to HEAP_GUARD_MAX (12) reports. HEAP_GUARD_OUT names another file.
 * HEAP_GUARD_FENCE=<size>@<offset in Engine, hex>: blocks of this size asked for there end at a page nobody may touch, so the write past
 * one is a crash at the very instruction (with ui-monkey-log.c preloaded too, the file then has its stack).
 * Always run the official software beside ours, on the same drive. The first find (2026-12-23) was a test drive whose beat data had two
 * bytes too many before its marker count: Engine copies as much as is there into a block for the count it read (Engine+0x18db84c).
 * HEAP_GUARD_FENCE=<size>@<offset in Engine, hex>: blocks of that size asked for at that place end at a page nobody may touch, so the
 * instruction that writes past one crashes there and then (ui-monkey-log.c names it).
 *   <cc> -O2 -Wall -Wextra -shared -fPIC -fno-omit-frame-pointer -o heap-guard.so heap-guard.c -ldl -lpthread */
#define _GNU_SOURCE
#include <errno.h>
#include <pthread.h>
#include <signal.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/syscall.h>
#include <time.h>
#include <unistd.h>

extern void *__libc_malloc(size_t), *__libc_memalign(size_t, size_t);
extern void __libc_free(void *);

enum { EDGE = 16, WORDS = 56, FWORDS = 40, POOL = 2200000, SLOTS = 1 << 22, KEEP = 1 << 15 };
#define KEEP_BYTES (48u << 20)
struct ent { uintptr_t p; uint32_t size, off, tid, ms; uint32_t next; uintptr_t at[WORDS]; };
struct kept { uintptr_t p; uint32_t size, off, tid, ms, ftid, fms; uintptr_t at[WORDS], fat[FWORDS]; };
static struct ent *pool;
static uint32_t *slot; /* index + 1 into pool */
static uint32_t pool_n, free_list; /* index + 1 */
static struct kept *kept;
static uint32_t kept_a, kept_z;
static size_t kept_bytes;
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
static int reports, reports_max = 12, ready;
static uint32_t t0;
static FILE *out_file;
static __thread int busy;

static FILE *open_out(void) { const char *p = getenv("HEAP_GUARD_OUT"); return fopen(p ? p : "/tmp/heap-guard.txt", "a"); }

static uint32_t ms_now(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint32_t)((uint64_t)t.tv_sec * 1000u + (uint64_t)t.tv_nsec / 1000000u) - t0;
}
static uint32_t home(uintptr_t p) { return (uint32_t)((p >> 3) * 2654435761u) >> 10; }

static void init(void) {
    static pthread_mutex_t once = PTHREAD_MUTEX_INITIALIZER;
    pthread_mutex_lock(&once);
    if (!ready) {
        t0 = 0; t0 = ms_now();
        pool = mmap(NULL, (size_t)POOL * sizeof *pool, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
        slot = mmap(NULL, (size_t)SLOTS * sizeof *slot, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
        kept = mmap(NULL, (size_t)KEEP * sizeof *kept, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
        if (pool == MAP_FAILED || slot == MAP_FAILED || kept == MAP_FAILED) { static const char m[] = "heap-guard: no memory\n"; (void)!write(2, m, sizeof m - 1); _exit(97); }
        __atomic_store_n(&ready, 1, __ATOMIC_RELEASE);
    }
    pthread_mutex_unlock(&once);
}

/* ---- reports ---- */
struct mod { uintptr_t a, z, base; char name[56]; };
static struct mod mods[400];
static int mods_n;
static void read_mods(void) {
    char line[512], prev[256] = "";
    uintptr_t base = 0;
    mods_n = 0;
    FILE *f = fopen("/proc/self/maps", "r");
    if (!f) return;
    while (fgets(line, sizeof line, f) && mods_n < 400) {
        unsigned long a, z, o;
        char perm[8], path[256] = "";
        if (sscanf(line, "%lx-%lx %7s %lx %*s %*s %255s", &a, &z, perm, &o, path) < 4 || path[0] != '/') continue;
        if (strcmp(path, prev)) { base = a - o; snprintf(prev, sizeof prev, "%s", path); }
        if (!strchr(perm, 'x')) continue;
        const char *n = strrchr(path, '/') + 1;
        mods[mods_n].a = a; mods[mods_n].z = z; mods[mods_n].base = base;
        snprintf(mods[mods_n++].name, sizeof mods[0].name, "%s", n);
    }
    fclose(f);
}
static void say(const char *fmt, ...) {
    va_list ap;
    char b[1024];
    va_start(ap, fmt); vsnprintf(b, sizeof b, fmt, ap); va_end(ap);
    fputs(b, stderr);
    if (out_file) fputs(b, out_file);
}
static void chain(const char *what, const uintptr_t *at, int n) {
    say("  %s:", what);
    int said = 0;
    for (int i = 0; i < n && said < 18; i++)
        for (int m = 0; m < mods_n; m++)
            if (at[i] >= mods[m].a && at[i] < mods[m].z) { say(" %s+0x%lx", mods[m].name, (unsigned long)(at[i] - mods[m].base)); said++; break; }
    say("\n");
}
static void bytes(const char *what, const unsigned char *b, int n) {
    say("  %s:", what);
    for (int i = 0; i < n; i++) say("%s%02x", i % 4 ? "" : " ", b[i]);
    say("  \"");
    for (int i = 0; i < n; i++) say("%c", b[i] >= 32 && b[i] < 127 ? b[i] : '.');
    say("\"\n");
}
static int start_report(void) {
    if (reports >= reports_max) return 0;
    reports++;
    if (!out_file) out_file = open_out();
    read_mods();
    return 1;
}
#define HERE(name) uintptr_t name[FWORDS]; memcpy(name, __builtin_frame_address(0), sizeof name)

static void edges(unsigned char *p, uint32_t size) { memset(p - EDGE, 0xA7, EDGE); memset(p + size, 0x7A, EDGE); }
static int edges_ok(const unsigned char *p, uint32_t size) {
    for (int i = 0; i < EDGE; i++) if (p[i - EDGE] != 0xA7 || p[size + i] != 0x7A) return 0;
    return 1;
}
/* lock held, busy set */
static void past(struct ent *e, const char *when, const uintptr_t *now, int n) {
    unsigned char *p = (unsigned char *)e->p;
    if (start_report()) {
        say("HEAP-GUARD WROTE PAST a block of %u bytes at %p, made at %u ms by thread %u; found %s at %u ms by thread %ld\n",
            e->size, (void *)p, e->ms, e->tid, when, ms_now(), syscall(SYS_gettid));
        bytes("before", p - EDGE, EDGE); bytes("behind", p + e->size, EDGE);
        bytes("its start", p, e->size < 48 ? (int)e->size : 48);
        chain("asked for by", e->at, WORDS);
        if (now) chain("found in", now, n);
        if (out_file) fflush(out_file);
    }
    edges(p, e->size);
}
static void look_over_all(const char *when) {
    for (uint32_t i = 0; i < pool_n; i++) if (pool[i].p && pool[i].off != UINT32_MAX && !edges_ok((unsigned char *)pool[i].p, pool[i].size)) past(&pool[i], when, NULL, 0);
}
static void look_kept(struct kept *k) {
    const unsigned char *p = (const unsigned char *)k->p;
    uint32_t n = k->size;
    for (uint32_t i = 0; i < n; i++) {
        if (p[i] == 0xDB) continue;
        if (start_report()) {
            say("HEAP-GUARD WROTE FREED block of %u bytes at %p, made at %u ms by thread %u, freed at %u ms by thread %u; changed at +%u, found at %u ms\n",
                n, (const void *)p, k->ms, k->tid, k->fms, k->ftid, i, ms_now());
            uint32_t from = i & ~3u;
            bytes("changed", p + from, (int)(n - from < 32 ? n - from : 32));
            chain("asked for by", k->at, WORDS); chain("freed by", k->fat, FWORDS);
            if (out_file) fflush(out_file);
        }
        return;
    }
}
static void not_a_block(const char *who, uintptr_t p, const uintptr_t *now) {
    if (!start_report()) return;
    say("HEAP-GUARD NOT A BLOCK %s(%p) at %u ms by thread %ld\n", who, (void *)p, ms_now(), syscall(SYS_gettid));
    for (uint32_t i = kept_a; i != kept_z; i++) {
        struct kept *k = &kept[i % KEEP];
        if (p >= k->p && p < k->p + (k->size ? k->size : 1)) {
            say("  it is +%lu in a block of %u bytes made at %u ms by thread %u and freed at %u ms by thread %u\n", (unsigned long)(p - k->p), k->size, k->ms, k->tid, k->fms, k->ftid);
            chain("asked for by", k->at, WORDS); chain("freed by", k->fat, FWORDS);
        }
    }
    for (uint32_t i = 0; i < pool_n; i++)
        if (pool[i].p && p >= pool[i].p - EDGE && p < pool[i].p + pool[i].size + EDGE) {
            say("  it is %+ld in a live block of %u bytes made at %u ms by thread %u\n", (long)(p - pool[i].p), pool[i].size, pool[i].ms, pool[i].tid);
            bytes("that block", (const unsigned char *)pool[i].p, pool[i].size < 64 ? (int)pool[i].size : 64);
            chain("asked for by", pool[i].at, WORDS);
        }
    chain("now", now, FWORDS);
    if (out_file) fflush(out_file);
    look_over_all("after that");
}

/* ---- the list of live blocks ---- */
static struct ent *find(uintptr_t p) {
    for (uint32_t h = home(p) & (SLOTS - 1), i = 0; i < SLOTS; i++, h = (h + 1) & (SLOTS - 1)) {
        if (!slot[h]) return NULL;
        if (slot[h] != UINT32_MAX && pool[slot[h] - 1].p == p) return &pool[slot[h] - 1];
    }
    return NULL;
}
static void enter(uintptr_t p, uint32_t size, uint32_t off, const uintptr_t *sp) {
    uint32_t i;
    if (free_list) { i = free_list - 1; free_list = pool[i].next; }
    else if (pool_n < POOL) i = pool_n++;
    else { static const char m[] = "heap-guard: too many blocks\n"; (void)!write(2, m, sizeof m - 1); _exit(97); }
    struct ent *e = &pool[i];
    e->p = p; e->size = size; e->off = off; e->tid = (uint32_t)syscall(SYS_gettid); e->ms = ms_now();
    memcpy(e->at, sp, sizeof e->at);
    uint32_t h = home(p) & (SLOTS - 1);
    while (slot[h] && slot[h] != UINT32_MAX) h = (h + 1) & (SLOTS - 1);
    slot[h] = i + 1;
}
static void leave(struct ent *e) {
    uint32_t i = (uint32_t)(e - pool);
    for (uint32_t h = home(e->p) & (SLOTS - 1);; h = (h + 1) & (SLOTS - 1))
        if (slot[h] == i + 1) { slot[h] = slot[(h + 1) & (SLOTS - 1)] ? UINT32_MAX : 0; break; }
    e->p = 0; e->next = free_list; free_list = i + 1;
}

static uint32_t fence_size, fences;
static uintptr_t fence_at;
enum { PAGE = 4096 };
static int wants_fence(size_t n, const uintptr_t *sp) {
    if (!fence_at || n != fence_size || fences > 20000) return 0;
    for (int i = 0; i < 24; i++) if (sp[i] == fence_at) return 1;
    return 0;
}
static __attribute__((noinline)) void *take(size_t n, size_t align, const uintptr_t *sp) {
    if (!__atomic_load_n(&ready, __ATOMIC_ACQUIRE)) init();
    if (n > 0x70000000u) { errno = ENOMEM; return NULL; }
    if (wants_fence(n, sp)) {
        unsigned char *two = mmap(NULL, 2 * PAGE, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
        if (two != MAP_FAILED) {
            mprotect(two + PAGE, PAGE, PROT_NONE);
            unsigned char *q = two + PAGE - n;
            pthread_mutex_lock(&mu);
            fences++;
            enter((uintptr_t)q, (uint32_t)n, UINT32_MAX, sp);
            pthread_mutex_unlock(&mu);
            return q;
        }
    }
    uint32_t off = align > EDGE ? (uint32_t)align : EDGE;
    unsigned char *base = align > 8 ? __libc_memalign(align, n + off + EDGE) : __libc_malloc(n + off + EDGE);
    if (!base) return NULL;
    unsigned char *p = base + off;
    edges(p, (uint32_t)n);
    pthread_mutex_lock(&mu);
    enter((uintptr_t)p, (uint32_t)n, off, sp);
    pthread_mutex_unlock(&mu);
    return p;
}
static __attribute__((noinline)) void give(void *ptr, const uintptr_t *sp, const char *who) {
    if (!ptr) return;
    int saved = errno;
    if (!__atomic_load_n(&ready, __ATOMIC_ACQUIRE)) init();
    pthread_mutex_lock(&mu);
    busy = 1;
    struct ent *e = find((uintptr_t)ptr);
    if (!e) { not_a_block(who, (uintptr_t)ptr, sp); busy = 0; pthread_mutex_unlock(&mu); errno = saved; return; }
    if (e->off == UINT32_MAX) { /* a fenced one: nobody may touch it again */
        void *two = (void *)((uintptr_t)ptr & ~(uintptr_t)(PAGE - 1));
        leave(e); fences--; busy = 0;
        pthread_mutex_unlock(&mu);
        munmap(two, 2 * PAGE);
        errno = saved;
        return;
    }
    if (!edges_ok(ptr, e->size)) past(e, "at its free", sp, FWORDS);
    uint32_t size = e->size;
    void *drop[64];
    int drops = 0;
    if (size <= 1u << 20) {
        memset(ptr, 0xDB, size);
        struct kept *k = &kept[kept_z % KEEP];
        k->p = e->p; k->size = size; k->off = e->off; k->tid = e->tid; k->ms = e->ms; k->ftid = (uint32_t)syscall(SYS_gettid); k->fms = ms_now();
        memcpy(k->at, e->at, sizeof k->at); memcpy(k->fat, sp, sizeof k->fat);
        kept_z++; kept_bytes += size + 64;
        while (drops < 64 && (kept_z - kept_a >= KEEP - 1 || kept_bytes > KEEP_BYTES)) {
            struct kept *o = &kept[kept_a % KEEP];
            look_kept(o);
            kept_bytes -= o->size + 64; kept_a++;
            drop[drops++] = (void *)(o->p - o->off);
        }
    } else drop[drops++] = (unsigned char *)ptr - e->off;
    leave(e);
    busy = 0;
    pthread_mutex_unlock(&mu);
    for (int i = 0; i < drops; i++) __libc_free(drop[i]);
    errno = saved;
}

#define TOP ((const uintptr_t *)__builtin_frame_address(0))
__attribute__((visibility("default"))) void *malloc(size_t n) { return busy ? __libc_malloc(n) : take(n, 8, TOP); }
__attribute__((visibility("default"))) void *calloc(size_t a, size_t b) {
    size_t n;
    if (__builtin_mul_overflow(a, b, &n)) { errno = ENOMEM; return NULL; }
    void *p = busy ? __libc_malloc(n) : take(n, 8, TOP);
    return p ? memset(p, 0, n) : NULL;
}
__attribute__((visibility("default"))) void free(void *p) { if (busy) return; give(p, TOP, "free"); } /* what a report itself allocates is not given back */
__attribute__((visibility("default"))) void *realloc(void *p, size_t n) {
    if (!p) return take(n, 8, TOP);
    if (!n) { give(p, TOP, "realloc"); return NULL; }
    pthread_mutex_lock(&mu);
    struct ent *e = find((uintptr_t)p);
    uint32_t old = e ? e->size : 0;
    pthread_mutex_unlock(&mu);
    if (!e) { give(p, TOP, "realloc"); return take(n, 8, TOP); }
    void *q = take(n, 8, TOP);
    if (!q) return NULL;
    memcpy(q, p, old < n ? old : n);
    give(p, TOP, "realloc");
    return q;
}
__attribute__((visibility("default"))) void *memalign(size_t a, size_t n) { return take(n, a, TOP); }
__attribute__((visibility("default"))) void *aligned_alloc(size_t a, size_t n) { return take(n, a, TOP); }
__attribute__((visibility("default"))) void *valloc(size_t n) { return take(n, 4096, TOP); }
__attribute__((visibility("default"))) int posix_memalign(void **p, size_t a, size_t n) { void *q = take(n, a, TOP); if (!q) return ENOMEM; *p = q; return 0; }
__attribute__((visibility("default"))) size_t malloc_usable_size(void *p) {
    if (!p) return 0;
    pthread_mutex_lock(&mu);
    struct ent *e = find((uintptr_t)p);
    size_t n = e ? e->size : 0;
    pthread_mutex_unlock(&mu);
    return n;
}

/* ui-monkey-log.c calls this at a crash */
__attribute__((visibility("default"))) void uimk_crash_more(FILE *to, int sig, siginfo_t *info, void *context) {
    (void)context;
    busy = 1;
    uintptr_t now[400];
    memcpy(now, __builtin_frame_address(0), sizeof now);
    int got = pthread_mutex_trylock(&mu) == 0;
    read_mods();
    if (!out_file) out_file = open_out();
    say("HEAP-GUARD CRASH signal %d address %p at %u ms, %u blocks\n", sig, info ? info->si_addr : NULL, ms_now(), pool_n);
    const mcontext_t *c = &((ucontext_t *)context)->uc_mcontext;
#if defined(__aarch64__)
    uintptr_t *frame = (uintptr_t *)c->sp, code[2] = {c->pc, c->regs[30]};
    for (int i = 0; i < 31; i += 4) say("  x%d %llx %llx %llx %llx\n", i, c->regs[i], c->regs[i + 1], c->regs[i + 2], i + 3 < 31 ? c->regs[i + 3] : c->sp);
#else
    uintptr_t *frame = (uintptr_t *)c->arm_sp, code[2] = {c->arm_pc, c->arm_lr};
    say("  r0 %lx r1 %lx r2 %lx r3 %lx r4 %lx r5 %lx r6 %lx r7 %lx r8 %lx r9 %lx r10 %lx fp %lx ip %lx sp %lx lr %lx pc %lx\n", c->arm_r0, c->arm_r1, c->arm_r2, c->arm_r3, c->arm_r4,
        c->arm_r5, c->arm_r6, c->arm_r7, c->arm_r8, c->arm_r9, c->arm_r10, c->arm_fp, c->arm_ip, c->arm_sp, c->arm_lr, c->arm_pc);
#endif
    chain("pc and lr", code, 2);
    chain("stack", frame, 400);
    if (got) { look_over_all("at the crash"); for (uint32_t i = kept_a; i != kept_z; i++) look_kept(&kept[i % KEEP]); }
    if (out_file) fflush(out_file);
    fprintf(to, "see heap-guard.txt\n");
    if (got) pthread_mutex_unlock(&mu);
    busy = 0;
}

static void *watch(void *arg) {
    (void)arg;
    for (;;) {
        usleep(2000000);
        pthread_mutex_lock(&mu);
        busy = 1;
        look_over_all("at a look over all");
        busy = 0;
        pthread_mutex_unlock(&mu);
    }
    return NULL;
}
__attribute__((constructor)) static void begin(void) {
    const char *m = getenv("HEAP_GUARD_MAX"), *f = getenv("HEAP_GUARD_FENCE");
    if (f && strchr(f, '@')) {
        busy = 1; read_mods(); busy = 0;
        for (int i = 0; i < mods_n; i++) if (!strcmp(mods[i].name, "Engine")) { fence_size = (uint32_t)atoi(f); fence_at = mods[i].base + strtoul(strchr(f, '@') + 1, NULL, 16); }
        fprintf(stderr, "heap-guard: fence behind blocks of %u asked for at %p\n", fence_size, (void *)fence_at);
    }
    if (m) reports_max = atoi(m);
    if (!strstr(program_invocation_name, "Engine")) return;
    pthread_t t;
    pthread_create(&t, NULL, watch, NULL);
    pthread_detach(t);
}
