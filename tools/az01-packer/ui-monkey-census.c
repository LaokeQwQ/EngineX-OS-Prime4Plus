/* Sandbox only (browse-storm.sh with STORM_SOAK), never shipped: what grows in the real Engine while a DJ browses for an evening.
 *
 * Preloaded, it notes every QObject from its constructor to its destructor, and answers two lines of the probe (ui-monkey-log.c
 * hands every "UIMK MARK|..." over on the thread that said it, which is the GUI thread):
 *   MARK|t|<text>   t <wall us> <CPU us of the GUI thread> <CPU us of Engine> <collector us so far> <objects made so far> <text>
 *   MARK|c|<text>   one line "c" with the address space, the locked and the resident memory, malloc's own figures, live objects and
 *                   connections; "k" lines: live objects by class and parent's class; "s" lines: the senders with the most
 *                   connections, "e" the objects with the most QML handlers and bindings on their signals.
 * Every pass of the JavaScript collector is timed: g <wall us> <CPU us of the pass> <wall us of the pass>.
 * Every request of the screens: n <wall us> <GET or POST> <address>.
 * Lines go to UIMONKEY_MARKS. Nothing is kept back or filled, so memory is what it is on a deck.
 *   <cc> -O2 -Wall -Wextra -Werror -shared -fPIC -o census.so ui-monkey-census.c -ldl -lpthread */
#define _GNU_SOURCE
#include <sys/uio.h>
#include <unistd.h>
#include <dlfcn.h>
#include <malloc.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

/* ---- the live objects: open addressing, linear probing, no tombstones ---- */
#define SLOTS (1u << 20)
static uintptr_t *live;
static uint32_t live_n, made_n;
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
static FILE *out;

static uint32_t home(uintptr_t a) { return (uint32_t)((a >> 3) * 2654435761u) & (SLOTS - 1); }
static void born(uintptr_t a) {
    pthread_mutex_lock(&mu);
    made_n++;
    if (!live) live = calloc(SLOTS, sizeof *live);
    if (live && live_n < SLOTS / 2) {
        uint32_t i = home(a);
        while (live[i] && live[i] != a) i = (i + 1) & (SLOTS - 1);
        if (!live[i]) { live[i] = a; live_n++; }
    }
    pthread_mutex_unlock(&mu);
}
static void gone(uintptr_t a) {
    pthread_mutex_lock(&mu);
    if (live) {
        uint32_t i = home(a);
        while (live[i] && live[i] != a) i = (i + 1) & (SLOTS - 1);
        if (live[i]) {
            live_n--;
            for (uint32_t j = i;;) {
                live[i] = 0;
                uint32_t h;
                do {
                    j = (j + 1) & (SLOTS - 1);
                    if (!live[j]) goto done;
                    h = home(live[j]);
                } while (i <= j ? (i < h && h <= j) : (i < h || h <= j));
                live[i] = live[j];
                i = j;
            }
        }
    }
done:
    pthread_mutex_unlock(&mu);
}

#define REAL(f, name) do { if (!f) *(void **)&f = dlsym(RTLD_NEXT, name); } while (0)
void c2p(void *self, void *parent) __asm__("_ZN7QObjectC2EPS_");
void c2p(void *self, void *parent) { static void (*real)(void *, void *); REAL(real, "_ZN7QObjectC2EPS_"); real(self, parent); born((uintptr_t)self); }
void c1p(void *self, void *parent) __asm__("_ZN7QObjectC1EPS_");
void c1p(void *self, void *parent) { static void (*real)(void *, void *); REAL(real, "_ZN7QObjectC1EPS_"); real(self, parent); born((uintptr_t)self); }
void c2d(void *self, void *d, void *parent) __asm__("_ZN7QObjectC2ER14QObjectPrivatePS_");
void c2d(void *self, void *d, void *parent) { static void (*real)(void *, void *, void *); REAL(real, "_ZN7QObjectC2ER14QObjectPrivatePS_"); real(self, d, parent); born((uintptr_t)self); }
void c1d(void *self, void *d, void *parent) __asm__("_ZN7QObjectC1ER14QObjectPrivatePS_");
void c1d(void *self, void *d, void *parent) { static void (*real)(void *, void *, void *); REAL(real, "_ZN7QObjectC1ER14QObjectPrivatePS_"); real(self, d, parent); born((uintptr_t)self); }
void d2(void *self) __asm__("_ZN7QObjectD2Ev");
void d2(void *self) { static void (*real)(void *); REAL(real, "_ZN7QObjectD2Ev"); gone((uintptr_t)self); real(self); }
void d1(void *self) __asm__("_ZN7QObjectD1Ev");
void d1(void *self) { static void (*real)(void *); REAL(real, "_ZN7QObjectD1Ev"); gone((uintptr_t)self); real(self); }

/* ---- time ---- */
static uint64_t us(clockid_t c) {
    struct timespec t;
    clock_gettime(c, &t);
    return (uint64_t)t.tv_sec * 1000000u + (uint64_t)t.tv_nsec / 1000u;
}
static uint64_t gc_us;
void run_gc(void *self) __asm__("_ZN3QV413MemoryManager5runGCEv");
void run_gc(void *self) {
    static void (*real)(void *);
    static __thread int inside;
    REAL(real, "_ZN3QV413MemoryManager5runGCEv");
    if (inside) { real(self); return; }
    uint64_t w = us(CLOCK_MONOTONIC), c = us(CLOCK_THREAD_CPUTIME_ID);
    inside = 1;
    real(self);
    inside = 0;
    c = us(CLOCK_THREAD_CPUTIME_ID) - c;
    __atomic_fetch_add(&gc_us, c, __ATOMIC_RELAXED);
    if (out) { fprintf(out, "g\t%llu\t%llu\t%llu\n", (unsigned long long)w, (unsigned long long)c, (unsigned long long)(us(CLOCK_MONOTONIC) - w)); fflush(out); }
}

/* ---- the screens' web requests (QML's XMLHttpRequest goes through these two) ---- */
struct big { uintptr_t w[4]; }; /* returned through a hidden pointer, as QUrl and QString are */
static void asked(const char *how, const void *request) {
    static struct big (*url)(const void *);
    static struct big (*text)(const void *, unsigned);
    static void (*drop)(void *);
    REAL(url, "_ZNK15QNetworkRequest3urlEv");
    REAL(text, "_ZNK4QUrl8toStringE12QUrlTwoFlagsINS_19UrlFormattingOptionENS_25ComponentFormattingOptionEE");
    REAL(drop, "_ZN4QUrlD1Ev");
    if (!out || !url || !text || !drop) return;
    struct big u = url(request), t = text(&u, 0); /* the few bytes of the text are not given back: sandbox only */
    const uint16_t *c = (const uint16_t *)t.w[1];
    char line[200];
    size_t n = 0;
    for (; c && n < (size_t)t.w[2] && n < sizeof line - 1; n++) line[n] = c[n] >= 0x20 && c[n] < 0x7F ? (char)c[n] : '?';
    line[n] = 0;
    drop(&u);
    fprintf(out, "n\t%llu\t%s\t%s\n", (unsigned long long)us(CLOCK_MONOTONIC), how, line);
    fflush(out);
}
void *net_get(void *self, const void *request) __asm__("_ZN21QNetworkAccessManager3getERK15QNetworkRequest");
void *net_get(void *self, const void *request) {
    static void *(*real)(void *, const void *);
    REAL(real, "_ZN21QNetworkAccessManager3getERK15QNetworkRequest");
    asked("GET", request);
    return real(self, request);
}
void *net_post(void *self, const void *request, const void *body) __asm__("_ZN21QNetworkAccessManager4postERK15QNetworkRequestRK10QByteArray");
void *net_post(void *self, const void *request, const void *body) {
    static void *(*real)(void *, const void *, const void *);
    REAL(real, "_ZN21QNetworkAccessManager4postERK15QNetworkRequestRK10QByteArray");
    asked("POST", request);
    return real(self, request, body);
}

/* ---- the count (Qt 6.7.2's QObjectPrivate, in words; the same order on 32 and 64 bit) ---- */
enum { D_PARENT = 2, D_CONNECTIONS = sizeof(void *) == 4 ? 13 : 12, D_DECLARATIVE = sizeof(void *) == 4 ? 14 : 13, C_VECTOR = sizeof(void *) == 4 ? 2 : 1 };
struct row { char name[160]; uint32_t n; };
struct table { struct row *rows; uint32_t n, room; };
static void count(struct table *t, const char *name, uint32_t by) {
    uint32_t h = 2166136261u;
    for (const char *p = name; *p; p++) h = (h ^ (unsigned char)*p) * 16777619u;
    if (!t->rows) { t->room = 16384; t->rows = calloc(t->room, sizeof *t->rows); if (!t->rows) return; }
    for (uint32_t i = h & (t->room - 1), k = 0; k < t->room; i = (i + 1) & (t->room - 1), k++) {
        if (!t->rows[i].n) { snprintf(t->rows[i].name, sizeof t->rows[i].name, "%s", name); t->rows[i].n = by; t->n++; return; }
        if (!strncmp(t->rows[i].name, name, sizeof t->rows[i].name - 1)) { t->rows[i].n += by; return; }
    }
}
static int most(const void *a, const void *b) { return (int)(((const struct row *)b)->n > ((const struct row *)a)->n) - (int)(((const struct row *)b)->n < ((const struct row *)a)->n); }
static void show(struct table *t, char kind, const char *label, uint32_t limit) {
    if (t->rows) qsort(t->rows, t->room, sizeof *t->rows, most);
    for (uint32_t i = 0; t->rows && i < limit && i < t->room && t->rows[i].n; i++) fprintf(out, "%c\t%s\t%u\t%s\n", kind, label, t->rows[i].n, t->rows[i].name);
    free(t->rows);
}
static const char *(*class_name)(const void *);
static void name_of(uintptr_t object, char *to, size_t n) { /* "HierarchyFilterModel_QML_123" is HierarchyFilterModel */
    const void *meta = (*(const void *(***)(void *))object)[0]((void *)object);
    const char *name = meta ? class_name(meta) : "?", *end = strstr(name, "_QML");
    size_t l = end ? (size_t)(end - name) : strlen(name);
    if (l >= n) l = n - 1;
    memcpy(to, name, l);
    to[l] = 0;
}
static uint32_t receivers(const uintptr_t *d) {
    const uintptr_t *data = (const uintptr_t *)d[D_CONNECTIONS], *v = data ? (const uintptr_t *)data[C_VECTOR] : NULL;
    uint32_t n = 0;
    for (uintptr_t i = 0; v && i <= v[1] && v[1] < 4096; i++)
        for (const uintptr_t *c = (const uintptr_t *)v[2 + 2 * i]; c && n < 1000000; c = (const uintptr_t *)c[2]) n += c[5] != 0;
    return n;
}
/* Whether a QObject stands at this address: its private data points back at it. An object that ended inside Qt itself is never
 * taken off the list, and its memory may be something else by now; reading that as an object ended the whole run. */
static int stands(uintptr_t object) {
    uintptr_t head[2], back[2];
    struct iovec to = {head, sizeof head}, from = {(void *)object, sizeof head};
    if (process_vm_readv(getpid(), &to, 1, &from, 1, 0) != (ssize_t)sizeof head) return 0;
    to = (struct iovec){back, sizeof back}, from = (struct iovec){(void *)head[1], sizeof back};
    return process_vm_readv(getpid(), &to, 1, &from, 1, 0) == (ssize_t)sizeof back && back[1] == object;
}
static uint64_t status_kb(const char *key) {
    char line[256];
    unsigned long long v = 0;
    FILE *f = fopen("/proc/self/status", "r");
    while (f && fgets(line, sizeof line, f)) if (!strncmp(line, key, strlen(key))) { sscanf(line + strlen(key), ": %llu", &v); break; }
    if (f) fclose(f);
    return v;
}
extern void uimk_heap(FILE *to, const char *label) __attribute__((weak)); /* ui-monkey-heap.c, when it is preloaded too */
static void census(const char *label) {
    static const void *(*thread_of)(const void *);
    static const void *(*current_thread)(void);
    static int (*endpoints)(void *, int);
    REAL(class_name, "_ZNK11QMetaObject9classNameEv");
    REAL(thread_of, "_ZNK7QObject6threadEv");
    REAL(current_thread, "_ZN7QThread13currentThreadEv");
    REAL(endpoints, "_ZN8QQmlData13endpointCountEi");
    if (!class_name || !thread_of || !current_thread || !live) return;
    struct table kinds = {0}, senders = {0}, handled = {0};
    uint32_t mine = 0, connections = 0, handlers = 0, stale = 0, orphans = 0;
    const void *me = current_thread();
    /* The list is copied: an object may be made while a meta object is asked for. Nothing on this thread ends an object meanwhile. */
    pthread_mutex_lock(&mu);
    uint32_t n = 0, total = live_n;
    uintptr_t *all = malloc((live_n + 1) * sizeof *all);
    for (uint32_t i = 0; all && i < SLOTS; i++) if (live[i] && thread_of((void *)live[i]) == me) all[n++] = live[i];
    pthread_mutex_unlock(&mu);
    for (uint32_t i = 0; i < n; i++) {
        if (!stands(all[i])) { stale++; continue; }
        const uintptr_t *d = (const uintptr_t *)((const uintptr_t *)all[i])[1];
        char own[80], up[72] = "-", name[160];
        name_of(all[i], own, sizeof own);
        if (d[D_PARENT] && stands(d[D_PARENT])) name_of(d[D_PARENT], up, sizeof up);
        else if (d[D_PARENT]) orphans++, fprintf(out, "x\t%s\t%s\n", label, own); /* its parent's memory is something else */
        snprintf(name, sizeof name, "%s < %s", own, up);
        count(&kinds, name, 1);
        mine++;
        uint32_t r = receivers(d), e = 0;
        connections += r;
        for (int s = 0; endpoints && d[D_DECLARATIVE] && s < 160; s++) e += (uint32_t)endpoints((void *)d[D_DECLARATIVE], s);
        handlers += e;
        if (r > 40 || e > 40) {
            snprintf(name, sizeof name, "%s < %s @%llx", own, up, (unsigned long long)all[i]);
            if (r > 40) count(&senders, name, r);
            if (e > 40) count(&handled, name, e);
        }
    }
    free(all);
    struct mallinfo2 m = mallinfo2();
    fprintf(out, "c\t%s\tms=%llu\tvmsize=%llu\tvmlck=%llu\trss=%llu\tused=%llu\theld=%llu\tobjects=%u\tgui=%u\tconnections=%u\thandlers=%u\tstale=%u\torphans=%u\n", label,
            (unsigned long long)(us(CLOCK_MONOTONIC) / 1000u), (unsigned long long)status_kb("VmSize"), (unsigned long long)status_kb("VmLck"), (unsigned long long)status_kb("VmRSS"),
            (unsigned long long)((m.uordblks + m.hblkhd) / 1024), (unsigned long long)((m.arena + m.hblkhd) / 1024), total, mine, connections, handlers, stale, orphans);
    show(&kinds, 'k', label, 400);
    show(&senders, 's', label, 25);
    show(&handled, 'e', label, 25);
    if (uimk_heap) uimk_heap(out, label);
}

/* Called by ui-monkey-log.c with the probe's text after "UIMK MARK|". */
void uimk_mark(const char *text);
void uimk_mark(const char *text) {
    if (!out && getenv("UIMONKEY_MARKS")) out = fopen(getenv("UIMONKEY_MARKS"), "a");
    if (!out || strlen(text) < 2) return;
    if (text[0] == 'c') census(text + 2);
    else
        fprintf(out, "t\t%llu\t%llu\t%llu\t%llu\t%u\t%s\n", (unsigned long long)us(CLOCK_MONOTONIC), (unsigned long long)us(CLOCK_THREAD_CPUTIME_ID),
                (unsigned long long)us(CLOCK_PROCESS_CPUTIME_ID), (unsigned long long)__atomic_load_n(&gc_us, __ATOMIC_RELAXED), __atomic_load_n(&made_n, __ATOMIC_RELAXED), text + 2);
    fflush(out);
}
