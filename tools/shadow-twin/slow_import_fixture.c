/* Twin only, never shipped (check_locked_deck.py, #536): a song on a slow stick. The first time a thread of Engine other than the main one opens a
 * file with "slow<ms>" in its name, that takes so many milliseconds. It is the import, between our load command and the deck.
 *
 * gcc (or arm-linux-gnueabihf-gcc) -O2 -shared -fPIC -Wall -Wextra tools/shadow-twin/slow_import_fixture.c -o slow-import-fixture.so -ldl
 */
#define _GNU_SOURCE
#undef _FILE_OFFSET_BITS /* or open and open64 are one name in a 32-bit build */
#undef _TIME_BITS
#include <dlfcn.h>
#include <fcntl.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/syscall.h>
#include <unistd.h>

static void wait_for(const char *path) {
    static char seen[64][64];
    static int count;
    const char *name = path ? strrchr(path, '/') : NULL, *slow = name ? strstr(name, "slow") : NULL;
    if (!slow || atoi(slow + 4) <= 0 || syscall(SYS_gettid) == getpid()) return;
    for (int i = 0; i < count && i < 64; i++) if (!strncmp(seen[i], name, sizeof seen[i] - 1)) return;
    int i = __atomic_fetch_add(&count, 1, __ATOMIC_ACQ_REL);
    if (i < 64) strncpy(seen[i], name, sizeof seen[i] - 1);
    usleep((useconds_t)atoi(slow + 4) * 1000);
}
#define ENGINES_OWN(name) static __typeof__(name) *own; if (!own) own = (__typeof__(own))dlsym(RTLD_NEXT, #name)
#define MODE int mode = 0; if (flags & (O_CREAT | O_TMPFILE)) { va_list more; va_start(more, flags); mode = va_arg(more, int); va_end(more); }
#undef open
#undef open64
#undef openat
#undef openat64
#undef fopen
#undef fopen64
int open(const char *path, int flags, ...) { ENGINES_OWN(open); MODE wait_for(path); return own(path, flags, mode); }
int open64(const char *path, int flags, ...) { ENGINES_OWN(open64); MODE wait_for(path); return own(path, flags, mode); }
int openat(int at, const char *path, int flags, ...) { ENGINES_OWN(openat); MODE wait_for(path); return own(at, path, flags, mode); }
int openat64(int at, const char *path, int flags, ...) { ENGINES_OWN(openat64); MODE wait_for(path); return own(at, path, flags, mode); }
FILE *fopen(const char *path, const char *how) { ENGINES_OWN(fopen); wait_for(path); return own(path, how); }
FILE *fopen64(const char *path, const char *how) { ENGINES_OWN(fopen64); wait_for(path); return own(path, how); }
