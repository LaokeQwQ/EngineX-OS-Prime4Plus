// A library under /media is made only where a drive is mounted. For a file on a drive that is not there, the official Engine makes one in the
// unit's own memory, and the drive then does not show at its next plug. Real mounts, in a mount namespace of a child of its own, so nothing of
// the host changes. refused(path): whether the hook answered "no library" for that database root. Needs root; says so when it has to skip.
#include <sys/mount.h>
#include <sys/wait.h>

static void check_no_drive_library(int (*refused)(const char *path)) {
    fflush(NULL);
    const pid_t child = fork();
    assert(child >= 0);
    if (!child) {
        if (unshare(CLONE_NEWNS) || mount("none", "/", NULL, MS_REC | MS_PRIVATE, NULL) || mount("media", "/media", "tmpfs", 0, NULL))
            _exit(77);
        static const char *const folders[] = {"/media/STICK",        "/media/PULLED", "/media/PULLED/Engine Library", "/media/.internal",
                                              "/media/az01-internal", "/media/NAS",    "/media/NAS/share"};
        for (size_t i = 0; i < sizeof folders / sizeof *folders; i++) assert(!mkdir(folders[i], 0755));
        assert(!mount("stick", "/media/STICK", "tmpfs", 0, NULL));
        assert(!mkdir("/media/STICK/Engine Library", 0755));
        // The internal drive is a bind mount, here of the very file system /media is.
        assert(!mount("/media/.internal", "/media/az01-internal", NULL, MS_BIND, NULL));
        assert(!mount("share", "/media/NAS/share", "tmpfs", 0, NULL));
        static const char *const there[] = {"/media/STICK", "/media/STICK/", "/media/STICK/Engine Library", "/media/STICK/Engine Library/Database2",
                                            "/media/az01-internal/Engine Library", "/media/NAS/share/Engine Library",
                                            // not on a drive at all: the unit's own library, and a linked player's
                                            "/", "/data/AppDataUser", "net://peer/STICK"};
        static const char *const gone[] = {"/media/PULLED", "/media/PULLED/Engine Library", "/media/GONE", "/media/GONE/Engine Library", "/media/NAS"};
        int wrong = 0;
        for (size_t i = 0; i < sizeof there / sizeof *there; i++)
            if (refused(there[i])) wrong += fprintf(stderr, "no library for a drive that is there: %s\n", there[i]) > 0;
        for (size_t i = 0; i < sizeof gone / sizeof *gone; i++)
            if (!refused(gone[i])) wrong += fprintf(stderr, "a library where no drive is mounted: %s\n", gone[i]) > 0;
        fflush(NULL);
        _exit(wrong ? 1 : 0);
    }
    int status = 0;
    assert(waitpid(child, &status, 0) == child && WIFEXITED(status));
    if (WEXITSTATUS(status) == 77) {
        puts("No drive mounted, no library: SKIP (no mount namespace, not root)");
        return;
    }
    assert(WEXITSTATUS(status) == 0);
    puts("No drive mounted, no library (stick, internal drive, share; pulled and missing drives): PASS");
}
