// No mounts or hardware. Simulate delayed write errors on a private cover copy.
// cc -O2 -ffunction-sections -Wl,--gc-sections tools/edisksd-hook/test_mirror_sync.c -ldl -pthread -o /tmp/mirror-sync && /tmp/mirror-sync
#define _GNU_SOURCE
#include <assert.h>
#include <unistd.h>
#include <errno.h>
static int fail_file, fail_dir, global_sync;
static int mock_sync(int fail) {
    if (!fail) return 0;
    errno = EIO;
    return -1;
}
#define fdatasync(fd) ((void)(fd), mock_sync(fail_file))
#define fsync(fd) ((void)(fd), mock_sync(fail_dir))
#define syncfs(fd) ((void)(fd), ++global_sync, mock_sync(fail_file || fail_dir))
#define HFS_CACHE_RESERVE 0
#include "edisksd_hook.c"

int main(void) {
    char root[] = "/tmp/edisk-cover-XXXXXX", src[PATH_MAX], lib[PATH_MAX];
    assert(mkdtemp(root));
    assert(!path_join(src, sizeof src, root, "stick") && !mkdir(src, 0700));
    assert(!path_join(lib, sizeof lib, root, "cache") && !mkdir(lib, 0700));
    int source = open(src, O_RDONLY|O_DIRECTORY);
    int cache = open(lib, O_RDONLY|O_DIRECTORY);
    assert(source >= 0 && cache >= 0);
    int cover = openat(source, "test.jpg", O_WRONLY|O_CREAT|O_EXCL, 0600);
    assert(cover >= 0 && write(cover, "cover", 5) == 5 && !close(cover));

    private_ns = 1;
    fail_file = 1;
    int rc = mirror_artwork(cache, lib, src, deadline_from(now_ms()));
    fprintf(stderr, "writeback failed: incomplete=%d, name visible=%d, syncfs calls=%d\n",
            rc, same_size(cache, "Artwork/test.jpg", 5), global_sync);
    assert(rc == 1 && !same_size(cache, "Artwork/test.jpg", 5));
    assert(faccessat(cache, "Artwork/.mirror.tmp", F_OK, 0) && errno == ENOENT);
    fail_file = 0;
    assert(!mirror_artwork(cache, lib, src, deadline_from(now_ms())));
    assert(same_size(cache, "Artwork/test.jpg", 5));

    assert(!unlinkat(cache, "Artwork/test.jpg", 0));
    fail_dir = 1;
    assert(mirror_artwork(cache, lib, src, deadline_from(now_ms())) == 1);
    assert(!global_sync);
    close(source);
    close(cache);
    int tmp = open("/tmp", O_RDONLY|O_DIRECTORY);
    assert(tmp >= 0);
    remove_tree(tmp, strrchr(root, '/') + 1);
    close(tmp);
    puts("cover mirror: delayed write errors, clean retry and directory sync error: PASS");
    return 0;
}
