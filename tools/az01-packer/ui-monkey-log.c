/* Sandbox only (ui-monkey.sh), never shipped: writes every Qt message of the real Engine to a file, whole.
 *
 * Engine installs its own Qt message handler, which cuts a message at about 120 characters and folds repeats
 * ("repeated 2 times"), so a QML warning loses its end and its count. Preloaded, this file stands in front of
 * qInstallMessageHandler: Engine's handler still gets every message, and each one is also appended to UIMONKEY_LOG as
 *   <ms since start> TAB <type: D I W C F> TAB <thread name> TAB <category> TAB <message, \n \t \\ escaped>
 * A segfault also leaves "UIMK CRASH|<signal>|pc=<module>+0x<offset>|lr=<module>+0x<offset>|<thread>", so a crash is
 * pinned on Engine, the hook or a library before anyone replays it; the fault then happens again and ends Engine as before.
 * With ui-monkey-gone.c preloaded too, /tmp/uimk-crash.txt says more about it.
 *   <cc> -O2 -Wall -Wextra -Werror -shared -fPIC -o ui-monkey-log.so ui-monkey-log.c -ldl -lpthread */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <pthread.h>
#include <signal.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <time.h>
#include <ucontext.h>

/* Qt 6 (6.7.2 in Engine 5.4.0): QMessageLogContext and QString (QArrayDataPointer<char16_t>). */
struct context { int version, line; const char *file, *function, *category; };
struct qstring { void *d; const uint16_t *ptr; ptrdiff_t size; };
typedef void (*handler)(int type, const struct context *c, const struct qstring *s);

handler install(handler h) __asm__("_Z22qInstallMessageHandlerPFv9QtMsgTypeRK18QMessageLogContextRK7QStringE");

static handler engine_handler;
static FILE *out;
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;

static uint64_t now_ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint64_t)t.tv_sec * 1000u + (uint64_t)t.tv_nsec / 1000000u;
}

static void put(uint32_t c) {
    if (c == '\n') { fputs("\\n", out); return; }
    if (c == '\t') { fputs("\\t", out); return; }
    if (c == '\\') { fputs("\\\\", out); return; }
    if (c < 0x20) return;
    if (c < 0x80) { fputc((int)c, out); return; }
    if (c < 0x800) { fputc((int)(0xC0 | c >> 6), out); }
    else {
        if (c < 0x10000) fputc((int)(0xE0 | c >> 12), out);
        else { fputc((int)(0xF0 | c >> 18), out); fputc((int)(0x80 | (c >> 12 & 0x3F)), out); }
        fputc((int)(0x80 | (c >> 6 & 0x3F)), out);
    }
    fputc((int)(0x80 | (c & 0x3F)), out);
}

/* Not async-signal-safe (stdio); the process is lost anyway and this runs once. */
static void where(FILE *to, const char *name, uintptr_t at) {
    char line[512];
    FILE *maps = fopen("/proc/self/maps", "r");
    while (maps && fgets(line, sizeof line, maps)) {
        unsigned long long from, end, off;
        char path[384] = "";
        if (sscanf(line, "%llx-%llx %*s %llx %*s %*s %383s", &from, &end, &off, path) < 3 || at < from || at >= end) continue;
        const char *base = strrchr(path, '/');
        fprintf(to, "|%s=%s+0x%llx", name, path[0] ? (base ? base + 1 : path) : "anonymous", (unsigned long long)(at - from + off));
        fclose(maps);
        return;
    }
    if (maps) fclose(maps);
    fprintf(to, "|%s=0x%llx", name, (unsigned long long)at);
}

/* ui-monkey-gone.c or qobject-poison.c, when one of them is preloaded too. */
extern void uimk_crash_more(FILE *to, int sig, siginfo_t *info, void *context) __attribute__((weak));

static void crashed(int sig, siginfo_t *info, void *context) {
    const ucontext_t *u = context;
    char thread[17] = "";
    signal(sig, SIG_DFL);
    /* A fault happens again when the handler returns; a signal somebody sent (raise, abort) must be sent again. */
    if (info->si_code <= 0) raise(sig);
    prctl(PR_GET_NAME, thread);
    if (!out) return;
    fprintf(out, "0\tF\t%s\tdefault\tUIMK CRASH|%d", thread, sig);
#if defined(__aarch64__)
    where(out, "pc", (uintptr_t)u->uc_mcontext.pc);
    where(out, "lr", (uintptr_t)u->uc_mcontext.regs[30]);
#elif defined(__arm__)
    where(out, "pc", (uintptr_t)u->uc_mcontext.arm_pc);
    where(out, "lr", (uintptr_t)u->uc_mcontext.arm_lr);
#else
    (void)u;
#endif
    fprintf(out, "|%s\n", thread);
    fflush(out);
    const char *more = getenv("UIMONKEY_CRASH");
    FILE *to = uimk_crash_more ? fopen(more ? more : "/tmp/uimk-crash.txt", "a") : NULL;
    if (to) { uimk_crash_more(to, sig, info, context); fclose(to); }
}

/* Set up at the first message of the probe, after whatever handler Engine set for itself at its start. */
static void watch_crashes(void) {
    struct sigaction a;
    memset(&a, 0, sizeof a);
    a.sa_sigaction = crashed;
    a.sa_flags = SA_SIGINFO;
    sigaction(SIGSEGV, &a, NULL);
    sigaction(SIGBUS, &a, NULL);
    sigaction(SIGABRT, &a, NULL);
}

/* ui-soak-trace.c, when it is preloaded too: takes its measure when the probe asks for one. */
__attribute__((weak)) void uimk_message(const uint16_t *text, size_t length);

/* ui-monkey-census.c, when it is preloaded too: "UIMK MARK|<text>" goes there instead, on the thread that said it. */
extern void uimk_mark(const char *text) __attribute__((weak));
static int marked(const struct qstring *s) {
    static const char head[] = "UIMK MARK|";
    char text[256];
    ptrdiff_t n = 0;
    if (!uimk_mark || !s || s->size < 10) return 0;
    for (; n < 10; n++) if (s->ptr[n] != (unsigned char)head[n]) return 0;
    for (; n < s->size && n - 10 < 255; n++) text[n - 10] = s->ptr[n] < 0x80 ? (char)s->ptr[n] : '?';
    text[n - 10] = 0;
    uimk_mark(text);
    return 1;
}

static void tee(int type, const struct context *c, const struct qstring *s) {
    static uint64_t t0;
    char thread[17] = "";
    if (marked(s)) return;
    prctl(PR_GET_NAME, thread);
    pthread_mutex_lock(&mu);
    static int watching;
    if (out && !watching && s && s->size > 5 && s->ptr[0] == 'U' && s->ptr[1] == 'I' && s->ptr[2] == 'M' && s->ptr[3] == 'K') {
        watching = 1;
        watch_crashes();
    }
    if (out) {
        if (!t0) t0 = now_ms();
        fprintf(out, "%llu\t%c\t%s\t%s\t", (unsigned long long)(now_ms() - t0), type >= 0 && type <= 4 ? "DWCFI"[type] : '?',
                thread, c && c->category ? c->category : "");
        for (ptrdiff_t i = 0; s && i < s->size; i++) {
            uint32_t u = s->ptr[i];
            if (u >= 0xD800 && u < 0xDC00 && i + 1 < s->size && s->ptr[i + 1] >= 0xDC00 && s->ptr[i + 1] < 0xE000)
                u = 0x10000 + ((u - 0xD800) << 10) + (s->ptr[++i] - 0xDC00u);
            put(u);
        }
        fputc('\n', out);
        fflush(out);
    }
    pthread_mutex_unlock(&mu);
    if (uimk_message && s && s->size > 0) uimk_message(s->ptr, (size_t)s->size);
    if (engine_handler) engine_handler(type, c, s);
}

handler install(handler h) {
    static handler (*real)(handler);
    if (!real) *(void **)&real = dlsym(RTLD_NEXT, "_Z22qInstallMessageHandlerPFv9QtMsgTypeRK18QMessageLogContextRK7QStringE");
    if (!out && getenv("UIMONKEY_LOG")) out = fopen(getenv("UIMONKEY_LOG"), "a");
    handler was = engine_handler;
    engine_handler = h;
    if (real) real(tee);
    return was;
}
