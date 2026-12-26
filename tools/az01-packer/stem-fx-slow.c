/* Sandbox only (stem-fx-sandbox.sh, case `slow`), never shipped: Engine's Stems files as on storage that is busy or slow. Every read of one waits as
 * many milliseconds as /tmp/slow.txt says at that moment; without the file, or with 0, nothing waits. */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <stdio.h>
#include <string.h>
#include <sys/types.h>
#include <sys/uio.h>
#include <unistd.h>

static __thread int inside;
static void wait_for(int fd) {
    if (inside) return;
    inside = 1;
    char link[64], path[512];
    int ms = 0;
    snprintf(link, sizeof link, "/proc/self/fd/%d", fd);
    ssize_t n = readlink(link, path, sizeof path - 1);
    if (n > 0) {
        path[n] = 0;
        if (strstr(path, ".stem") || strstr(path, "/Stems/") || strstr(path, "/stems")) {
            FILE *f = fopen("/tmp/slow.txt", "r");
            if (f) {
                if (fscanf(f, "%d", &ms) != 1) ms = 0;
                fclose(f);
            }
        }
    }
    inside = 0;
    if (ms > 0) usleep((useconds_t)ms * 1000);
}
#define ENGINES_OWN(name) static __typeof__(name) *own; if (!own) own = (__typeof__(own))dlsym(RTLD_NEXT, #name)
ssize_t read(int fd, void *b, size_t n) { ENGINES_OWN(read); wait_for(fd); return own(fd, b, n); }
ssize_t pread64(int fd, void *b, size_t n, off64_t at) { ENGINES_OWN(pread64); wait_for(fd); return own(fd, b, n, at); }
ssize_t readv(int fd, const struct iovec *v, int n) { ENGINES_OWN(readv); wait_for(fd); return own(fd, v, n); }
size_t fread(void *b, size_t size, size_t n, FILE *f) { ENGINES_OWN(fread); if (!inside) wait_for(fileno(f)); return own(b, size, n, f); }
