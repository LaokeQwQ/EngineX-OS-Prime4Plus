// LD_PRELOAD behind libengine-ui-hook.so in a sandbox (pack-tree-sandbox.sh): one line per file of every resource tree Engine
// registers, as Qt gets it after the hook: path, flags, size, time stamp and a sum of the bytes. Never installed on a unit.
// $QRC_LIST: the file to write. QRC_LIST_STOP=1: the process ends where main() would begin; the trees are registered by then.
// Build: <cross>gcc -O2 -shared -fPIC -o qrc_list.so qrc_list.c -ldl
#define _GNU_SOURCE
#include <dlfcn.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>

typedef unsigned char uchar;
static uint32_t be32(const uchar *p) { return (uint32_t)p[0] << 24 | p[1] << 16 | p[2] << 8 | p[3]; }
static uint16_t be16(const uchar *p) { return (uint16_t)(p[0] << 8 | p[1]); }

static void walk(FILE *f, int nr, const uchar *tree, const uchar *names, const uchar *data, size_t node, uint32_t n, const char *prefix, int depth) {
    const uchar *e = tree + n * node;
    char path[1024];
    int at = snprintf(path, sizeof path, "%s", prefix);
    if (n) {
        const uchar *s = names + be32(e);
        at += snprintf(path + at, sizeof path - (size_t)at, "/");
        for (int i = 0; i < be16(s) && at < (int)sizeof path - 8; i++) {
            uint16_t c = be16(s + 6 + 2 * i);
            at += snprintf(path + at, sizeof path - (size_t)at, c < 127 ? "%c" : "\\u%04x", c);
        }
    }
    uint16_t flags = be16(e + 4);
    if (flags & 2) {
        if (depth < 64) for (uint32_t i = 0; i < be32(e + 6); i++) walk(f, nr, tree, names, data, node, be32(e + 10) + i, path, depth + 1);
        return;
    }
    const uchar *b = (const uchar *)((uintptr_t)data + (uintptr_t)(intptr_t)(int32_t)be32(e + 10)); // as Qt adds it
    uint64_t h = 0xcbf29ce484222325ULL;
    uint32_t size = be32(b);
    for (uint32_t i = 0; i < size; i++) h = (h ^ b[4 + i]) * 0x100000001b3ULL;
    fprintf(f, "%d %s %x %u %08x%08x %016llx\n", nr, path, flags, size, node >= 22 ? be32(e + 14) : 0, node >= 22 ? be32(e + 18) : 0,
            (unsigned long long)h);
}

int _Z21qRegisterResourceDataiPKhS0_S0_(int version, const uchar *tree, const uchar *names, const uchar *data) {
    static int count;
    int (*real)(int, const uchar *, const uchar *, const uchar *) =
        (int (*)(int, const uchar *, const uchar *, const uchar *))dlsym(RTLD_NEXT, "_Z21qRegisterResourceDataiPKhS0_S0_");
    const char *out = getenv("QRC_LIST");
    FILE *f = out ? fopen(out, "a") : NULL;
    if (f) {
        walk(f, count++, tree, names, data, version >= 2 ? 22 : 14, 0, "", 0);
        fclose(f);
    }
    return real ? real(version, tree, names, data) : 0;
}

static int stop_here(int argc, char **argv, char **env) { (void)argc; (void)argv; (void)env; _exit(0); }
typedef int (*main_fn)(int, char **, char **);
int __libc_start_main(main_fn entry, int argc, char **argv, void (*init)(void), void (*fini)(void), void (*rtld_fini)(void), void *stack) {
    int (*real)(main_fn, int, char **, void (*)(void), void (*)(void), void (*)(void), void *) =
        (int (*)(main_fn, int, char **, void (*)(void), void (*)(void), void (*)(void), void *))dlsym(RTLD_NEXT, "__libc_start_main");
    return real(getenv("QRC_LIST_STOP") ? stop_here : entry, argc, argv, init, fini, rtld_fini, stack);
}
