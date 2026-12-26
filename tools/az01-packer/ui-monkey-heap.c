/* Sandbox only (browse-storm.sh with STORM_SOAK and STORM_SOAK_HEAP), never shipped: which memory of the real Engine grows, by its size,
 * and who asked for it. For growth that ui-monkey-census.c cannot name, because it is no QObject.
 *
 * Preloaded, it counts every block of malloc's by its usable size. At each count of the census:
 *   b <label> <size, the step's lower end> <live blocks> <live kB>                     sizes with 256 kB and more
 * STORM_SOAK_HEAP=<from>-<to> also keeps the callers of live blocks of these sizes:
 *   w <label> <live blocks> <live kB> <module+offset < module+offset < ...>
 *   <cc> -O2 -Wall -Wextra -Werror -shared -fPIC -o heap.so ui-monkey-heap.c -ldl -lpthread */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <errno.h>
#include <malloc.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unwind.h>

extern void *__libc_malloc(size_t), *__libc_calloc(size_t, size_t), *__libc_realloc(void *, size_t), *__libc_memalign(size_t, size_t);
extern void __libc_free(void *);

/* Exact up to 4 kB (steps of 8), then sixteen steps to every doubling. */
enum { FINE = 512, STEPS = 16, BUCKETS = FINE + 24 * STEPS };
static int64_t blocks[BUCKETS], bytes[BUCKETS];
static unsigned bucket(size_t n) {
    if (n < FINE * 8) return (unsigned)(n / 8);
    unsigned top = 31 - (unsigned)__builtin_clz((unsigned)n);
    unsigned i = FINE + (top - 12) * STEPS + (unsigned)((n >> (top - 4)) & 15);
    return i < BUCKETS ? i : BUCKETS - 1;
}

static size_t floor_of(unsigned i) { return i < FINE ? i * 8u : (size_t)(16 + (i - FINE) % STEPS) << ((i - FINE) / STEPS + 8); }

/* ---- the callers of one range of sizes ---- */
enum { DEPTH = 22, STACKS = 1 << 15, LIVE = 1 << 19 };
struct stack { uint32_t hash; int32_t n; int64_t bytes; uintptr_t at[DEPTH]; };
struct held { uintptr_t p; uint32_t stack; };
static struct stack *stacks;
static struct held *held;
static uint32_t held_n;
static size_t from, to;
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
static __thread int inside;

struct walk { uintptr_t *at; int n; };
static _Unwind_Reason_Code step(struct _Unwind_Context *c, void *arg) {
    struct walk *w = arg;
    if (w->n >= DEPTH) return _URC_END_OF_STACK;
    w->at[w->n++] = (uintptr_t)_Unwind_GetIP(c);
    return _URC_NO_REASON;
}
static uint32_t home(uintptr_t p) { return (uint32_t)((p >> 3) * 2654435761u) & (LIVE - 1); }
static void keep(void *p, size_t n, void *caller) {
    uintptr_t at[DEPTH] = {0};
    struct walk w = {at, 0};
    inside = 1;
    _Unwind_Backtrace(step, &w);
    if (!at[2]) at[2] = (uintptr_t)caller; /* a C library without unwind tables (SQLite): the direct caller at least */
    uint32_t h = 2166136261u;
    for (int i = 2; i < DEPTH; i++) h = (h ^ (uint32_t)at[i]) * 16777619u;
    pthread_mutex_lock(&mu);
    if (!stacks) { stacks = __libc_calloc(STACKS, sizeof *stacks); held = __libc_calloc(LIVE, sizeof *held); }
    if (stacks && held && held_n < LIVE / 2) {
        uint32_t s = h & (STACKS - 1), k = 0;
        while (stacks[s].hash && stacks[s].hash != (h ? h : 1) && k++ < 64) s = (s + 1) & (STACKS - 1);
        if (!stacks[s].hash) { stacks[s].hash = h ? h : 1; memcpy(stacks[s].at, at, sizeof at); }
        if (stacks[s].hash == (h ? h : 1)) {
            uint32_t i = home((uintptr_t)p);
            while (held[i].p) i = (i + 1) & (LIVE - 1);
            held[i].p = (uintptr_t)p; held[i].stack = s; held_n++;
            stacks[s].n++; stacks[s].bytes += (int64_t)n;
        }
    }
    pthread_mutex_unlock(&mu);
    inside = 0;
}
static void drop(void *p, size_t n) {
    pthread_mutex_lock(&mu);
    if (held) {
        uint32_t i = home((uintptr_t)p);
        while (held[i].p && held[i].p != (uintptr_t)p) i = (i + 1) & (LIVE - 1);
        if (held[i].p) {
            stacks[held[i].stack].n--; stacks[held[i].stack].bytes -= (int64_t)n;
            held_n--;
            for (uint32_t j = i;;) {
                held[i].p = 0;
                uint32_t h;
                do {
                    j = (j + 1) & (LIVE - 1);
                    if (!held[j].p) goto done;
                    h = home(held[j].p);
                } while (i <= j ? (i < h && h <= j) : (i < h || h <= j));
                held[i] = held[j];
                i = j;
            }
        }
    }
done:
    pthread_mutex_unlock(&mu);
}

/* ---- malloc and its friends ---- */
static void got(void *p, void *caller) {
    if (!p) return;
    size_t n = malloc_usable_size(p);
    unsigned b = bucket(n);
    __atomic_fetch_add(&blocks[b], 1, __ATOMIC_RELAXED);
    __atomic_fetch_add(&bytes[b], (int64_t)n, __ATOMIC_RELAXED);
    if (to && n >= from && n <= to && !inside) keep(p, n, caller);
}
static void lost(void *p) {
    if (!p) return;
    size_t n = malloc_usable_size(p);
    unsigned b = bucket(n);
    __atomic_fetch_sub(&blocks[b], 1, __ATOMIC_RELAXED);
    __atomic_fetch_sub(&bytes[b], (int64_t)n, __ATOMIC_RELAXED);
    if (to && n >= from && n <= to) drop(p, n);
}
void *malloc(size_t n) { void *p = __libc_malloc(n); got(p, __builtin_return_address(0)); return p; }
void *calloc(size_t a, size_t b) { void *p = __libc_calloc(a, b); got(p, __builtin_return_address(0)); return p; }
void free(void *p) { int e = errno; lost(p); __libc_free(p); errno = e; }
void *realloc(void *p, size_t n) {
    lost(p);
    void *q = __libc_realloc(p, n);
    if (q) got(q, __builtin_return_address(0));
    else if (p && n) got(p, __builtin_return_address(0)); /* the old block is still there */
    return q;
}
void *memalign(size_t a, size_t n) { void *p = __libc_memalign(a, n); got(p, __builtin_return_address(0)); return p; }
void *aligned_alloc(size_t a, size_t n) { return memalign(a, n); }
int posix_memalign(void **to_, size_t a, size_t n) { void *p = memalign(a, n); if (!p) return ENOMEM; *to_ = p; return 0; }

__attribute__((constructor)) static void start(void) {
    const char *r = getenv("UIMONKEY_HEAP");
    unsigned long a = 0, b = 0;
    if (r && sscanf(r, "%lu-%lu", &a, &b) == 2 && b >= a) { from = a; to = b; }
}

/* ---- at a count (ui-monkey-census.c, on the GUI thread) ---- */
static void place(FILE *out, uintptr_t at) {
    Dl_info d;
    if (!at) return;
    if (dladdr((void *)at, &d) && d.dli_fname) {
        const char *base = strrchr(d.dli_fname, '/');
        fprintf(out, " < %s+0x%lx", base ? base + 1 : d.dli_fname, (unsigned long)(at - (uintptr_t)d.dli_fbase));
        if (d.dli_sname) fprintf(out, "(%.60s)", d.dli_sname);
    } else fprintf(out, " < jit");
}
void uimk_heap(FILE *out, const char *label);
void uimk_heap(FILE *out, const char *label) {
    for (unsigned i = 0; i < BUCKETS; i++) {
        int64_t n = __atomic_load_n(&blocks[i], __ATOMIC_RELAXED), all = __atomic_load_n(&bytes[i], __ATOMIC_RELAXED);
        if (all >= 256 * 1024 && n > 0) fprintf(out, "b\t%s\t%lld\t%lld\t%lld\n", label, (long long)floor_of(i), (long long)n, (long long)(all / 1024));
    }
    if (!to || !stacks) return;
    pthread_mutex_lock(&mu);
    static struct stack top[40];
    memset(top, 0, sizeof top);
    for (uint32_t s = 0; s < STACKS; s++) {
        if (stacks[s].n <= 0 || stacks[s].bytes <= top[39].bytes) continue;
        int k = 39;
        while (k > 0 && top[k - 1].bytes < stacks[s].bytes) { top[k] = top[k - 1]; k--; }
        top[k] = stacks[s];
    }
    pthread_mutex_unlock(&mu);
    for (int k = 0; k < 40 && top[k].n > 0; k++) {
        fprintf(out, "w\t%s\t%d\t%lld\t", label, top[k].n, (long long)(top[k].bytes / 1024));
        for (int i = 2; i < DEPTH; i++) place(out, top[k].at[i]);
        fputc('\n', out);
    }
}
