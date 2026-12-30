// Simulate expiry while adding up the generations eligible for HFS cache reclamation.
// No mounts or device needed. Only the temporary directory below is touched.
// cc -O2 -ffunction-sections -Wl,--gc-sections tools/edisksd-hook/test_cache_budget.c -ldl -pthread -o /tmp/cache-budget && /tmp/cache-budget
#define _GNU_SOURCE
#include <assert.h>
#include <dirent.h>
#include <limits.h>
#include <string.h>
#include <sys/statvfs.h>
#include <time.h>
#include <unistd.h>
static char cache[PATH_MAX], runtime[PATH_MAX], old[PATH_MAX];
static int expire, expired;
static struct dirent *read_entry(DIR *d) {
    struct dirent *e = readdir(d);
    if (e && expire && !strcmp(e->d_name, "old.db")) expired = 1;
    return e;
}
static int fixture_time(clockid_t id, struct timespec *t) {
    if (id != CLOCK_MONOTONIC) return clock_gettime(id, t);
    *t = (struct timespec){.tv_sec = expired ? 2 : 1};
    return 0;
}
static int fixture_space(const char *path, struct statvfs *v) {
    if (strcmp(path, cache)) return statvfs(path, v);
    *v = (struct statvfs){.f_frsize = 1, .f_bavail = access(old, F_OK) ? 8 : 0};
    return 0;
}
#define LIB_ROOT cache
#define LEGACY_LIB_ROOT ""
#define RUN_ROOT runtime
#define HFS_CACHE_RESERVE 4
#define HOOK_READDIR read_entry
#define clock_gettime fixture_time
#define statvfs(path,v) fixture_space(path,v)
#include "edisksd_hook.c"

int main(void) {
    char root[] = "/tmp/edisk-budget-XXXXXX", stick[PATH_MAX], dst[PATH_MAX], gen[PATH_MAX];
    assert(mkdtemp(root));
    assert(!path_join(cache, sizeof cache, root, "cache"));
    assert(!path_join(runtime, sizeof runtime, root, "runtime"));
    assert(!path_join(stick, sizeof stick, root, "stick") && !mkdir(stick, 0700));
    assert(!path_join(gen, sizeof gen, cache, "other/library-0000000000000001"));
    assert(!make_dirs(gen) && !path_join(old, sizeof old, gen, "old.db"));
    int fd = open(old, O_CREAT|O_WRONLY|O_EXCL, 0600);
    assert(fd >= 0 && write(fd, "metadata", 8) == 8 && !close(fd));

    expire = 1;
    int rc = seed_library(stick, "new", dst, 2000), err = errno;
    fprintf(stderr, "expired=%d, rc=%d, timeout=%d, cached generation present=%d\n",
            expired, rc, err == ETIMEDOUT, !access(old, F_OK));
    assert(expired && rc == -1 && err == ETIMEDOUT && !access(old, F_OK));
    expire = expired = 0;
    assert(!seed_library(stick, "new", dst, 2000));
    assert(!access(dst, F_OK) && access(old, F_OK) && errno == ENOENT);
    puts("cache deadline: preserve the prior generation on expiry; valid retry reclaims it");

    // An ejected full drive's only library is not disposable cache space.
    const char *name = "library-0000000000000001";
    char drive[PATH_MAX], kept[PATH_MAX], found[PATH_MAX], data[PATH_MAX];
    assert(!path_join(drive, sizeof drive, cache, "driveA"));
    assert(!path_join(kept, sizeof kept, drive, name));
    assert(!path_join(data, sizeof data, kept, "Database2"));
    assert(!make_dirs(data) && !path_join(old, sizeof old, data, "m.db"));
    fd = open(old, O_CREAT|O_WRONLY|O_EXCL, 0600);
    assert(fd >= 0 && write(fd, "library!", 8) == 8 && !close(fd));
    mark_full("driveA", name);
    assert(!kept_library(drive, found) && !strcmp(found, kept));
    rc = seed_library(stick, "driveB", dst, 2000); err = errno;
    int present = !access(old, F_OK), marked = !kept_library(drive, found);
    fprintf(stderr, "kept library under pressure: seed=%d, no space=%d, database present=%d, still marked=%d\n",
            rc, err == ENOSPC, present, marked);
    int kept_ok = rc == -1 && err == ENOSPC && present && marked;
    if (kept_ok) {
        assert(!path_join(gen, sizeof gen, drive, "library-0000000000000000"));
        assert(!make_dirs(gen) && !path_join(old, sizeof old, gen, "old.db"));
        fd = open(old, O_CREAT|O_WRONLY|O_EXCL, 0600);
        assert(fd >= 0 && write(fd, "old data", 8) == 8 && !close(fd));
        assert(!seed_library(stick, "driveB", dst, 2000));
        assert(access(old, F_OK) && errno == ENOENT);
        assert(!kept_library(drive, found) && !strcmp(found, kept));
        puts("cache pressure: reclaim an unkept generation beside the kept library");
    }

    int tmp = open("/tmp", O_RDONLY|O_DIRECTORY);
    assert(tmp >= 0);
    remove_tree(tmp, strrchr(root, '/') + 1);
    close(tmp);
    assert(kept_ok);
    return 0;
}
