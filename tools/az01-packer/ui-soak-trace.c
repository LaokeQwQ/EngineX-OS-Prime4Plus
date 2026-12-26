/* Sandbox only (ui-monkey.sh, the soak arms), never shipped: what a running Engine holds, for "the longer it plays, the laggier it
 * gets". ui-monkey-log.c calls uimk_message() with every message; at "UIMK SNAP|<label>" this file appends to UIMONKEY_SNAP:
 *   P  <label> <VmSize kB> <VmLck> <VmRSS> <threads> <open files> <malloc in use kB> <malloc free kB> <malloc arena kB> <malloc mmapped kB> <objects> <connections> <uptime ms>
 *   M  <label> <kind of mapping> <count> <kB>          (Engine locks every mapping it makes: address space is memory on a deck)
 *   O  <label> <class> <live objects> <connections from them>
 *   C  <label> <thread name> <threads> <CPU ms since the start>
 *   G  <ms since the start> <thread name> <wall us> <CPU us> <JavaScript heap before, kB> <after>    (each run of the collector: the thread stands still)
 * At "UIMK TRIM|<label>" it also calls malloc_trim(0) and writes a P line before and after.
 * Objects are counted through Qt's own debugger hooks (qtHookData), nothing is replaced and nothing is slowed down but for one lock.
 *   <cc> -O2 -Wall -Wextra -Werror -shared -fPIC -o ui-soak-trace.so ui-soak-trace.c -ldl -lpthread */
#define _GNU_SOURCE
#include <ctype.h>
#include <dirent.h>
#include <dlfcn.h>
#include <malloc.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/uio.h>
#include <time.h>
#include <unistd.h>

#define SLOTS (1u << 20)
#define GONE ((void *)1)
static void **table;                   /* live QObjects, open addressing */
static uint32_t used, live;
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
static FILE *out;
static uint64_t t0;

static uint64_t now_ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint64_t)t.tv_sec * 1000u + (uint64_t)t.tv_nsec / 1000000u;
}
static uint32_t slot_of(const void *p) { return (uint32_t)(((uintptr_t)p >> 3) * 2654435761u) & (SLOTS - 1); }

static void put(void *p) {
    uint32_t i = slot_of(p), hole = SLOTS;
    for (;; i = (i + 1) & (SLOTS - 1)) {
        if (table[i] == p) return;
        if (table[i] == GONE && hole == SLOTS) hole = i;
        if (!table[i]) break;
    }
    if (hole == SLOTS) { hole = i; used++; }
    table[hole] = p;
    live++;
}
static void rebuild(void) {            /* throw away the tombstones */
    void **was = malloc(SLOTS * sizeof *was);
    if (!was) return;
    memcpy(was, table, SLOTS * sizeof *was);
    memset(table, 0, SLOTS * sizeof *table);
    used = live = 0;
    for (uint32_t i = 0; i < SLOTS; i++) if (was[i] && was[i] != GONE) put(was[i]);
    free(was);
}
static void made(void *o) {
    pthread_mutex_lock(&mu);
    if (used < SLOTS / 4 * 3) put(o);
    if (used > SLOTS / 2 && live < SLOTS / 4) rebuild();
    pthread_mutex_unlock(&mu);
}
static void ended(void *o) {
    pthread_mutex_lock(&mu);
    for (uint32_t i = slot_of(o); table[i]; i = (i + 1) & (SLOTS - 1)) if (table[i] == o) { table[i] = GONE; live--; break; }
    pthread_mutex_unlock(&mu);
}
__attribute__((constructor)) static void start(void) {
    const char *path = getenv("UIMONKEY_SNAP");
    uintptr_t *hook = dlsym(RTLD_DEFAULT, "qtHookData");
    t0 = now_ms();
    if (!path || !hook || !(table = calloc(SLOTS, sizeof *table))) return;
    out = fopen(path, "a");
    hook[3] = (uintptr_t)made;         /* QHooks::AddQObject */
    hook[4] = (uintptr_t)ended;        /* QHooks::RemoveQObject */
}

static int peek(uintptr_t a, void *to, size_t n) {
    struct iovec l = { to, n }, r = { (void *)a, n };
    return process_vm_readv(getpid(), &l, 1, &r, 1, 0) == (ssize_t)n;
}

/* ---- counts by name ---- */
struct count { char name[80]; long n; long more; };
static struct count *counts;
static int counts_n;
#define COUNTS 8192
static void add(const char *name, long n, long more) {
    int i;
    uint32_t h = 5381;
    for (const char *c = name; *c; c++) h = h * 33 + (unsigned char)*c;
    static int index[COUNTS * 2];
    if (!counts_n) memset(index, 0, sizeof index);
    for (h %= COUNTS * 2; (i = index[h]); h = (h + 1) % (COUNTS * 2)) if (!strncmp(counts[i - 1].name, name, sizeof counts[0].name - 1)) break;
    if (!i) {
        if (counts_n == COUNTS) return;
        i = index[h] = ++counts_n;
        snprintf(counts[i - 1].name, sizeof counts[0].name, "%s", name);
        counts[i - 1].n = counts[i - 1].more = 0;
    }
    counts[i - 1].n += n;
    counts[i - 1].more += more;
}
static int by_n(const void *a, const void *b) { long x = ((const struct count *)a)->n, y = ((const struct count *)b)->n; return x < y ? 1 : x > y ? -1 : 0; }
static void write_counts(char what, const char *label) {
    qsort(counts, (size_t)counts_n, sizeof *counts, by_n);
    for (int i = 0; i < counts_n; i++) fprintf(out, "%c\t%s\t%s\t%ld\t%ld\n", what, label, counts[i].name, counts[i].n, counts[i].more);
    counts_n = 0;
}

/* The connections an object sends to (Qt 6.7: QObjectPrivate::connections, ConnectionData, SignalVector). */
static long connections_of(void *o) {
    const size_t W = sizeof(uintptr_t);
    uintptr_t d, data, vector, allocated, c;
    /* QObjectData: vptr, q, parent, children[3], flags, postedEvents, metaObject, binding[2], extraData, threadData */
    size_t at = 6 * W + 8 + 3 * W + 2 * W;
    long n = 0;
    if (!peek((uintptr_t)o + W, &d, W) || !d || !peek(d + at, &data, W) || !data) return 0;
    if (!peek(data + 8, &vector, W) || !vector || !peek(vector + W, &allocated, W) || allocated > 4096) return 0;
    for (uintptr_t s = 0; s <= allocated; s++) {
        if (!peek(vector + 2 * W + s * 2 * W, &c, W)) break;
        for (int guard = 0; c && guard < 20000; guard++) {
            uintptr_t sender;
            if (!peek(c + 4 * W, &sender, W) || sender != (uintptr_t)o) return n;
            n++;
            if (!peek(c + 2 * W, &c, W)) break;
        }
    }
    return n;
}

static long total_connections;
static void objects(const char *label) {
    const char *(*className)(const void *) = NULL;
    void *(*threadOf)(const void *) = NULL, *(*currentThread)(void) = NULL;
    *(void **)&className = dlsym(RTLD_DEFAULT, "_ZNK11QMetaObject9classNameEv");
    *(void **)&threadOf = dlsym(RTLD_DEFAULT, "_ZNK7QObject6threadEv");
    *(void **)&currentThread = dlsym(RTLD_DEFAULT, "_ZN7QThread13currentThreadEv");
    if (!className || !threadOf || !currentThread) return;
    void *mine = currentThread();
    char name[80];
    total_connections = 0;
    pthread_mutex_lock(&mu);           /* an object of another thread cannot finish dying meanwhile */
    for (uint32_t i = 0; i < SLOTS; i++) {
        void *o = table[i];
        if (!o || o == GONE) continue;
        uintptr_t vptr = 0, info = 0, text = 0;
        if (!peek((uintptr_t)o, &vptr, sizeof vptr) || !vptr) continue;
        if (threadOf(o) == mine) {
            const void *(*meta)(const void *) = *(const void *(**)(const void *))vptr;
            const char *s = className(meta(o));
            snprintf(name, sizeof name, "%s", s ? s : "?");
            /* Foo_QMLTYPE_12, Foo_QML_34: the number changes from run to run. */
            for (char *q = strstr(name, "_QML"); q; q = NULL) { char *e = q + strlen(q); while (e > q && isdigit((unsigned char)e[-1])) e--; *e = 0; }
        } else {
            snprintf(name, sizeof name, "other-thread:?");
            if (peek(vptr - sizeof(uintptr_t), &info, sizeof info) && info && peek(info + sizeof(uintptr_t), &text, sizeof text) && text) {
                char raw[60] = "";
                for (size_t k = 0; k + 1 < sizeof raw && peek(text + k, raw + k, 1) && raw[k]; k++) raw[k + 1] = 0;
                snprintf(name, sizeof name, "other-thread:%s", raw);
            }
        }
        long c = connections_of(o);
        total_connections += c;
        add(name, 1, c);
    }
    pthread_mutex_unlock(&mu);
    write_counts('O', label);
}

static void maps(const char *label) {
    char line[700];
    FILE *f = fopen("/proc/self/maps", "r");
    int guard = 0;
    while (f && fgets(line, sizeof line, f)) {
        unsigned long long from, to;
        char perm[8] = "", path[400] = "", kind[80];
        if (sscanf(line, "%llx-%llx %7s %*s %*s %*s %399s", &from, &to, perm, path) < 3) continue;
        long kb = (long)((to - from) / 1024);
        const char *base = strrchr(path, '/');
        if (!path[0]) {
            if (perm[0] == '-') { snprintf(kind, sizeof kind, kb <= 64 ? "guard page" : "anonymous, no access"); }
            else if (guard && kb >= 64 && kb <= 10240) snprintf(kind, sizeof kind, "thread stack %ld kB", kb);
            else if (perm[2] == 'x') snprintf(kind, sizeof kind, "anonymous code (JIT)");
            else snprintf(kind, sizeof kind, "anonymous %s", kb >= 65536 ? "64 MB and more" : kb >= 16384 ? "16-64 MB" : kb >= 4096 ? "4-16 MB" : kb >= 1024 ? "1-4 MB" : "under 1 MB");
        } else if (strstr(path, ".so") || strstr(path, "/Engine/Engine")) snprintf(kind, sizeof kind, "programs and libraries");
        else if (path[0] == '[') snprintf(kind, sizeof kind, "%s", path);
        else if (strstr(path, ".qmlc")) snprintf(kind, sizeof kind, "QML cache files");
        else if (strstr(path, ".ttf") || strstr(path, ".otf")) snprintf(kind, sizeof kind, "fonts");
        else snprintf(kind, sizeof kind, "file %s", base ? base + 1 : path);
        guard = !path[0] && perm[0] == '-' && kb <= 64;
        add(kind, 1, kb);
    }
    if (f) fclose(f);
    write_counts('M', label);
}

static void threads(const char *label) {
    DIR *d = opendir("/proc/self/task");
    struct dirent *e;
    long hz = sysconf(_SC_CLK_TCK);
    while (d && (e = readdir(d))) {
        char path[320], line[600], name[32];
        unsigned long user = 0, sys = 0;
        if (e->d_name[0] == '.') continue;
        snprintf(path, sizeof path, "/proc/self/task/%s/stat", e->d_name);
        FILE *f = fopen(path, "r");
        if (!f) continue;
        char *open = fgets(line, sizeof line, f) ? strchr(line, '(') : NULL, *close = open ? strrchr(line, ')') : NULL;
        fclose(f);
        if (!close || sscanf(close + 2, "%*c %*d %*d %*d %*d %*d %*u %*u %*u %*u %*u %lu %lu", &user, &sys) != 2) continue;
        *close = 0;
        snprintf(name, sizeof name, "%.20s", open + 1);
        add(name, 1, (long)((user + sys) * 1000 / (unsigned long)hz));
    }
    if (d) closedir(d);
    write_counts('C', label);
}

static void process(const char *label) {
    char line[300];
    long size = 0, locked = 0, rss = 0, n = 0, fds = 0;
    FILE *f = fopen("/proc/self/status", "r");
    while (f && fgets(line, sizeof line, f)) {
        sscanf(line, "VmSize: %ld", &size); sscanf(line, "VmLck: %ld", &locked); sscanf(line, "VmRSS: %ld", &rss); sscanf(line, "Threads: %ld", &n);
    }
    if (f) fclose(f);
    DIR *d = opendir("/proc/self/fd");
    while (d && readdir(d)) fds++;
    if (d) closedir(d);
    struct { size_t arena, ordblks, smblks, hblks, hblkhd, usmblks, fsmblks, uordblks, fordblks, keepcost; } m = {0};
    __typeof__(m) (*info)(void) = NULL;
    *(void **)&info = dlsym(RTLD_DEFAULT, "mallinfo2");
    if (info) m = info();
    fprintf(out, "P\t%s\t%ld\t%ld\t%ld\t%ld\t%ld\t%zu\t%zu\t%zu\t%zu\t%u\t%ld\t%llu\n", label, size, locked, rss, n, fds - 3, (m.uordblks + m.hblkhd) / 1024, m.fordblks / 1024, m.arena / 1024,
            m.hblkhd / 1024, live, total_connections, (unsigned long long)(now_ms() - t0));
}

/* The collector of Qt's JavaScript engine (QV4::MemoryManager::runGC): Qt calls it through its jump table. */
static uint64_t us_of(clockid_t clock) {
    struct timespec t;
    clock_gettime(clock, &t);
    return (uint64_t)t.tv_sec * 1000000u + (uint64_t)t.tv_nsec / 1000u;
}
void run_gc(void *manager) __asm__("_ZN3QV413MemoryManager5runGCEv");
void run_gc(void *manager) {
    static void (*real)(void *);
    static size_t (*used)(const void *);
    if (!real) {
        *(void **)&used = dlsym(RTLD_DEFAULT, "_ZNK3QV413MemoryManager10getUsedMemEv");
        *(void **)&real = dlsym(RTLD_NEXT, "_ZN3QV413MemoryManager5runGCEv");
    }
    size_t before = used ? used(manager) : 0;
    uint64_t wall = us_of(CLOCK_MONOTONIC), cpu = us_of(CLOCK_THREAD_CPUTIME_ID);
    real(manager);
    wall = us_of(CLOCK_MONOTONIC) - wall;
    cpu = us_of(CLOCK_THREAD_CPUTIME_ID) - cpu;
    char name[17] = "";
    prctl(PR_GET_NAME, name);
    if (out) {
        fprintf(out, "G\t%llu\t%s\t%llu\t%llu\t%zu\t%zu\n", (unsigned long long)(now_ms() - t0), name, (unsigned long long)wall, (unsigned long long)cpu, before / 1024,
                (used ? used(manager) : 0) / 1024);
        fflush(out);
    }
}

/* On the thread that wrote the message (the GUI thread, for the probe). */
void uimk_message(const uint16_t *s, size_t n);
void uimk_message(const uint16_t *s, size_t n) {
    char text[80];
    size_t i = 0;
    if (!out || n < 11) return;
    for (; i < n && i + 1 < sizeof text; i++) text[i] = s[i] < 0x7F && s[i] >= 0x20 ? (char)s[i] : '_';
    text[i] = 0;
    int trim = !strncmp(text, "UIMK TRIM|", 10);
    if (!trim && strncmp(text, "UIMK SNAP|", 10)) return;
    char *label = text + 10;
    if (!counts && !(counts = calloc(COUNTS, sizeof *counts))) return;
    if (trim) {
        process(label);
        malloc_trim(0);
        strcat(label, "+");
        process(label);
    } else {
        objects(label);
        process(label);
        maps(label);
        threads(label);
    }
    fflush(out);
}
