/* #545: Stems made on the unit survive the computer's sync. The hook's own file functions, on a drive in /tmp.
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_stems_home.c -ldl -lpthread -lm -o /tmp/t && /tmp/t */
#define ENGINE_UI_HOOK_TEST
#define SC_STEMS_DRIVES "/tmp/enginex-test-stems-home/"
#define UI_ROOT "/tmp/enginex-test-stems-ui"
#define SC_STEMS_AGAIN "/tmp/enginex-test-stems-ui/stems-again"
int hook_test_engine;
#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <fcntl.h>
#include <string.h>
#include <unistd.h>
#include <sys/stat.h>
static char order[64]; // what has gone to the drive (f: a file, d: a folder), in this order
static int noted_fsync(int fd) {
    struct stat s;
    if (!fstat(fd, &s) && strlen(order) < sizeof order - 1) strcat(order, S_ISDIR(s.st_mode) ? "d" : "f");
    return fsync(fd);
}
#define fsync noted_fsync
static int asked; // how often the hook looks a name up in a folder
static int counted_fstatat(int dir, const char *name, struct stat *s, int flags) { asked++; return fstatat(dir, name, s, flags); }
#define fstatat counted_fstatat
#include "engine_ui_hook.c"
#undef fstatat
#include <assert.h>

#define DRIVE SC_STEMS_DRIVES "STICK"
#define LIB DRIVE "/Engine Library"
#define UUID "2710bc48-1761-4edf-b72a-fb0d1b14c835"
#define ENGINES LIB "/Stems/7 " UUID ".stems"
#define OURS LIB "/.enginex/stems/7 " UUID ".stems"
#define TEMP LIB "/Stems/7 " UUID ".stems_temp"
#define STATE "/tmp/enginex-test-stems-state"
static int failed;
#define CHECK(ok, what) do { int good_ = (ok); printf("%s: %s\n", good_ ? "ok" : "FAIL", what); failed += !good_; } while (0)

static void put(const char *path, const char *text) {
    hook_test_engine = 0; // as another program would
    FILE *f = fopen(path, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f));
    hook_test_engine = 1;
}
static const char *get(const char *path) {
    static char b[64];
    int fd = open(path, O_RDONLY | O_CLOEXEC);
    if (fd < 0) return NULL;
    ssize_t n = read(fd, b, sizeof b - 1);
    close(fd);
    b[n < 0 ? 0 : n] = 0;
    return b;
}
static int is(const char *path, const char *text) { const char *t = get(path); return t && !strcmp(t, text); }
static int there(const char *path) { // every way Engine asks
    struct statx x;
    struct stat s;
    const int a = !access(path, R_OK), b = !statx(AT_FDCWD, path, 0, STATX_BASIC_STATS, &x) && S_ISREG(x.stx_mode), c = !stat(path, &s) && S_ISREG(s.st_mode);
    return a == b && b == c ? a : -1;
}

static void test_the_name(void) {
    char out[PATH_MAX];
    CHECK(sc_stems_ours(ENGINES, out, sizeof out) && !strcmp(out, OURS), "Engine's name leads to ours, on the same drive");
    static const char *const others[] = {
        "", "/", LIB, LIB "/Stems", LIB "/Stems/", LIB "/Stems/7 " UUID ".stems_temp", LIB "/Stems/a.stems", LIB "/Stems/sub/7 x.stems", LIB "/Music/7 x.stems",
        DRIVE "/Stems/7 " UUID ".stems", SC_STEMS_DRIVES "/Engine Library/Stems/7 x.stems", "/data/AppDataUser/AIR Music Technology/Engine/Engine Library/Stems/7 " UUID ".stems",
        LIB "/.enginex/stems/7 " UUID ".stems", "Engine Library/Stems/7 " UUID ".stems",
    };
    for (size_t i = 0; i < sizeof others / sizeof *others; i++)
        if (sc_stems_ours(others[i], out, sizeof out)) { printf("FAIL: %s has a place with us\n", others[i]); failed++; }
    char small[40];
    CHECK(!sc_stems_ours(NULL, out, sizeof out) && !sc_stems_ours(ENGINES, small, sizeof small), "no path and no room: no answer");
}

static void test_reading(void) {
    CHECK(there(ENGINES) == 0 && !get(ENGINES) && errno == ENOENT, "no file anywhere: Engine hears that there is none");
    put(OURS, "ours");
    CHECK(there(ENGINES) == 1 && is(ENGINES, "ours"), "only ours: Engine finds it under its own name");
    put(ENGINES, "computer's");
    CHECK(there(ENGINES) == 1 && is(ENGINES, "computer's"), "the library's own file comes first");
    hook_test_engine = 0;
    (void)unlink(ENGINES);
    CHECK(there(ENGINES) == 0 && !get(ENGINES), "another program sees the drive as it is");
    hook_test_engine = 1;
}

static void setting(const char *line) { put(UI_ROOT "/settings.conf", line); }
static int raw(const char *path) { return raw_access(path, F_OK) == 0; }
static void clean(void) {
    hook_test_engine = 0;
    assert(!system("rm -rf " SC_STEMS_DRIVES " " STATE " && mkdir -p '" LIB "/Stems' " UI_ROOT " " STATE));
    hook_test_engine = 1;
}
static const char *logged(void) { // the last line of the list the service reads
    static char last[PATH_MAX + 96];
    last[0] = 0;
    FILE *f = fopen(STATE "/stems-rendered.log", "r");
    for (char line[PATH_MAX + 96]; f && fgets(line, sizeof line, f);) strcpy(last, line);
    if (f) fclose(f);
    return last;
}

/* Engine's last step, as traced in the real one: renameat2(<name>.stems_temp, <name>.stems, RENAME_NOREPLACE). */
static void test_finishing(void) {
    clean();
    setting("lang=en\n");
    put(TEMP, "made here");
    CHECK(!renameat2(AT_FDCWD, TEMP, AT_FDCWD, ENGINES, 1) && raw(ENGINES) && !raw(OURS), "as delivered: Engine's own folder");
    clean();
    setting("lang=en\nstems_home=enginex\nbpm_decimals=2\n");
    put(TEMP, "made here");
    CHECK(!renameat2(AT_FDCWD, TEMP, AT_FDCWD, ENGINES, 1) && !raw(ENGINES) && !raw(TEMP) && raw(OURS), "with the setting: our folder, and nothing is left in Engine's");
    CHECK(there(ENGINES) == 1 && is(ENGINES, "made here"), "Engine finds what it has just made");
    CHECK(strstr(logged(), "\t9\t") && strstr(logged(), LIB "/7 " UUID "\n"), "the service hears of it under the library's name, with its size");
    put(TEMP, "made again");
    CHECK(!renameat2(AT_FDCWD, TEMP, AT_FDCWD, ENGINES, 1) && is(ENGINES, "made again"), "made again: the new one takes the old one's place");
    put(ENGINES, "computer's");
    put(TEMP, "made a third time");
    CHECK(!renameat(AT_FDCWD, TEMP, AT_FDCWD, ENGINES) && is(ENGINES, "made a third time") && raw(OURS) && !raw(TEMP), "a name the library has stays in the library");
    hook_test_engine = 0;
    put(TEMP, "another program");
    hook_test_engine = 0;
    (void)unlink(ENGINES);
    CHECK(!rename(TEMP, ENGINES) && raw(ENGINES), "another program's file goes where it says");
    hook_test_engine = 1;
    clean();
    put(LIB "/.enginex", "a file where the folder should be");
    put(TEMP, "made here");
    CHECK(!renameat2(AT_FDCWD, TEMP, AT_FDCWD, ENGINES, 1) && raw(ENGINES) && !raw(TEMP), "no folder to be had: Engine's own, nothing is lost");
    setting("stems_home=enginex2\n");
    CHECK(!stems_home_wanted(), "only the one word counts");
    setting("stems_home=enginex\nstems_home=library\n");
    CHECK(!stems_home_wanted(), "the last line counts");
}

static void test_deleting(void) {
    static int (*const way[])(const char *) = {unlink, remove};
    for (int i = 0; i < 3; i++) {
        clean();
        assert(!system("mkdir -p '" LIB "/.enginex/stems'"));
        put(OURS, "ours");
        put(ENGINES, "computer's");
        const int rc = i < 2 ? way[i](ENGINES) : unlinkat(AT_FDCWD, ENGINES, 0);
        CHECK(!rc && !raw(ENGINES) && !raw(OURS) && there(ENGINES) == 0, "Engine deletes a song's Stems: gone from both places");
        put(OURS, "ours");
        CHECK(!(i < 2 ? way[i](ENGINES) : unlinkat(AT_FDCWD, ENGINES, 0)) && !raw(OURS), "only ours was there: Engine hears that it is gone");
        errno = 0;
        CHECK((i < 2 ? way[i](ENGINES) : unlinkat(AT_FDCWD, ENGINES, 0)) == -1 && errno == ENOENT, "nothing there: Engine hears that as well");
        put(OURS, "ours");
        put(TEMP, "x");
        CHECK(!(i < 2 ? way[i](TEMP) : unlinkat(AT_FDCWD, TEMP, 0)) && raw(OURS), "another file of Engine's takes nothing of ours with it");
        hook_test_engine = 0;
        (void)(i < 2 ? way[i](ENGINES) : unlinkat(AT_FDCWD, ENGINES, 0));
        CHECK(raw(OURS), "another program deletes only what it names");
        hook_test_engine = 1;
    }
    CHECK(unlinkat(AT_FDCWD, LIB "/.enginex/stems", AT_REMOVEDIR) == -1 && raw(OURS), "folders are not our business");
}

/* Engine lists the Stems folder when a drive comes in (std::filesystem: openat, fdopendir, readdir64) and makes the drive's Stems list of it. */
static int compare(const void *a, const void *b) { return strcmp(*(char *const *)a, *(char *const *)b); }
static const char *listed(DIR *d) {
    static char all[512];
    char *name[16];
    int n = 0;
    all[0] = 0;
    for (struct dirent64 *e; d && (e = readdir64(d)) && n < 16;)
        if (e->d_name[0] != '.') name[n++] = strdup(e->d_name);
    qsort(name, (size_t)n, sizeof *name, compare);
    for (int i = 0; i < n; i++) { strcat(strcat(all, name[i]), "|"); free(name[i]); }
    if (d) closedir(d);
    return d ? all : "no folder";
}
static DIR *as_engine(const char *path) {
    const int fd = open(path, O_RDONLY | O_DIRECTORY | O_CLOEXEC);
    return fd < 0 ? NULL : fdopendir(fd);
}
static void test_listing(void) {
    clean();
    assert(!system("mkdir -p '" LIB "/.enginex/stems'"));
    put(LIB "/Stems/2 a.stems", "x"); put(LIB "/Stems/5 b.stems", "x"); put(LIB "/Stems/other.txt", "x");
    CHECK(!strcmp(listed(as_engine(LIB "/Stems")), "2 a.stems|5 b.stems|other.txt|"), "nothing of ours: the folder as it is");
    put(LIB "/.enginex/stems/2 a.stems", "x"); put(LIB "/.enginex/stems/7 c.stems", "x"); put(LIB "/.enginex/stems/9 d.stems", "x"); put(LIB "/.enginex/stems/note.txt", "x");
    static const char want[] = "2 a.stems|5 b.stems|7 c.stems|9 d.stems|other.txt|";
    CHECK(!strcmp(listed(as_engine(LIB "/Stems")), want), "ours follow, each name once, and only Stems");
    CHECK(!strcmp(listed(as_engine(LIB "/Stems/")), want) && !strcmp(listed(opendir(LIB "/Stems")), want), "every way a program lists a folder");
    CHECK(!strcmp(listed(as_engine(LIB)), "Stems|") && !strcmp(listed(as_engine(LIB "/.enginex/stems")), "2 a.stems|7 c.stems|9 d.stems|note.txt|"), "other folders as they are");
    /* A drive that comes in is read once; each of ours must not read the library's folder once more (FAT has no index). */
    for (int i = 100; i < 700; i++) {
        char name[PATH_MAX];
        snprintf(name, sizeof name, LIB "/%s/%d e.stems", i < 400 ? "Stems" : ".enginex/stems", i);
        put(name, "x");
        if (i < 110) { snprintf(name, sizeof name, LIB "/.enginex/stems/%d e.stems", i); put(name, "x"); }
    }
    asked = 0;
    int all = 0;
    DIR *big = as_engine(LIB "/Stems");
    for (struct dirent64 *e; (e = readdir64(big));) all += e->d_name[0] != '.';
    CHECK(all == 605 && !closedir(big), "300 of the library, 10 of them ours too, and 300 of ours alone: each once");
    CHECK(!asked, "and the drive was not asked for one of them");
    assert(!system("rm -f '" LIB "'/Stems/???\\ e.stems '" LIB "'/.enginex/stems/???\\ e.stems"));
    DIR *many[10];
    int right = 0;
    for (int i = 0; i < 10; i++) many[i] = as_engine(LIB "/Stems");
    for (int i = 0; i < 10; i++) right += !strcmp(listed(many[i]), want);
    CHECK(right == 8 && !stems_dirs_open, "ten at once: eight whole ones, two as they are, and nothing stays open");
    CHECK(!strcmp(listed(as_engine(LIB "/Stems")), want), "and the next one is whole again");
    hook_test_engine = 0;
    CHECK(!strcmp(listed(as_engine(LIB "/Stems")), "2 a.stems|5 b.stems|other.txt|"), "another program sees the folder as it is");
    assert(!system("rm -rf '" LIB "/Stems'"));
    CHECK(!strcmp(listed(as_engine(LIB "/Stems")), "no folder"), "another program sees that it is gone");
    hook_test_engine = 1;
    CHECK(!strcmp(listed(as_engine(LIB "/Stems")), "2 a.stems|7 c.stems|9 d.stems|note.txt|") && !strcmp(listed(opendir(LIB "/Stems")), "2 a.stems|7 c.stems|9 d.stems|note.txt|"),
          "the computer has taken the folder away: ours in its place");
}

/* #549: Stems that are made again. The service has named the file; Engine deletes it, and the new one comes later or never. */
#define OLD LIB "/.enginex/stems-old/7 " UUID ".stems"
#define OWN STATE "/Engine Library" // the unit's own library
static void test_again(void) {
    static int (*const way[])(const char *) = {unlink, remove};
    for (int i = 0; i < 3; i++) {
        clean();
        setting("stems_home=library\n");
        put(SC_STEMS_AGAIN, "/media/OTHER/Engine Library/Stems/7 " UUID ".stems\n" ENGINES "\n");
        put(ENGINES, "old");
        put(LIB "/Stems/8 " UUID ".stems", "another song");
        errno = 7;
        CHECK(!(i < 2 ? way[i](ENGINES) : unlinkat(AT_FDCWD, ENGINES, 0)) && errno == 7 && there(ENGINES) == 0 && !get(ENGINES) && raw(OLD),
              "a song that is made again: Engine finds no Stems, and the old ones wait");
        errno = 0;
        CHECK((i < 2 ? way[i](ENGINES) : unlinkat(AT_FDCWD, ENGINES, 0)) == -1 && errno == ENOENT && raw(OLD), "deleted a second time: Engine hears that there is nothing");
        CHECK(!(i < 2 ? way[i](LIB "/Stems/8 " UUID ".stems") : unlinkat(AT_FDCWD, LIB "/Stems/8 " UUID ".stems", 0)) && !raw(LIB "/Stems/8 " UUID ".stems") &&
              !raw(LIB "/.enginex/stems-old/8 " UUID ".stems"), "a song that is not named is deleted for good");
        put(TEMP, "new");
        order[0] = 0;
        CHECK(!renameat2(AT_FDCWD, TEMP, AT_FDCWD, ENGINES, 1) && is(ENGINES, "new") && !raw(OLD), "the new ones are there: the old ones go");
        CHECK(!strcmp(order, "fd"), "and only when the drive has the new ones");
        put(TEMP, "x");
        CHECK(!renameat2(AT_FDCWD, TEMP, AT_FDCWD, ENGINES, 1) && !strcmp(order, "fd"), "a song without old ones waits for no drive");
    }
    clean();
    setting("stems_home=library\n");
    put(ENGINES, "old, come back");
    put(TEMP, "new");
    CHECK(!renameat2(AT_FDCWD, TEMP, AT_FDCWD, ENGINES, 1) && is(ENGINES, "new") && !raw(TEMP), "old ones that came back, and Engine makes new ones after all: they take their place");
    put(LIB "/Stems/other", "x"); put(LIB "/Stems/third", "y");
    CHECK(renameat2(AT_FDCWD, LIB "/Stems/other", AT_FDCWD, LIB "/Stems/third", 1) == -1 && errno == EEXIST && is(LIB "/Stems/third", "y"), "any other file is replaced only when Engine says so");
    CHECK(renameat2(AT_FDCWD, LIB "/Stems/other", AT_FDCWD, ENGINES, 1) == -1 && errno == EEXIST && is(ENGINES, "new"), "nor does a stranger replace a song's Stems");
    clean();
    setting("stems_home=enginex\n");
    assert(!system("mkdir -p '" LIB "/.enginex/stems'"));
    put(SC_STEMS_AGAIN, ENGINES "\n");
    put(OURS, "old");
    CHECK(!unlink(ENGINES) && !raw(OURS) && raw(OLD ".enginex") && !raw(OLD) && there(ENGINES) == 0, "one of our folder waits as one of our folder");
    put(TEMP, "new");
    CHECK(!renameat2(AT_FDCWD, TEMP, AT_FDCWD, ENGINES, 1) && is(ENGINES, "new") && raw(OURS) && !raw(OLD ".enginex"), "and goes when the new one lies there");
    put(ENGINES, "computer's");
    CHECK(!unlink(ENGINES) && !raw(ENGINES) && !raw(OURS) && there(ENGINES) == 0 && raw(OLD) && !raw(OLD ".enginex"), "both places had one: the one that the song had waits");
    hook_test_engine = 0;
    put(ENGINES, "x");
    hook_test_engine = 0;
    CHECK(!unlink(ENGINES) && !raw(ENGINES), "another program deletes what it names");
    hook_test_engine = 1;
    clean();
    put(SC_STEMS_AGAIN, ENGINES "\n");
    put(LIB "/.enginex", "a file where the folder should be");
    put(ENGINES, "old");
    CHECK(!unlink(ENGINES) && !raw(ENGINES), "nowhere to wait: deleted, as always");
    clean();
    put(SC_STEMS_AGAIN, OWN "/Stems/7 " UUID ".stems\n");
    assert(!system("mkdir -p '" OWN "/Stems'"));
    put(OWN "/Stems/7 " UUID ".stems", "old");
    CHECK(!unlink(OWN "/Stems/7 " UUID ".stems") && raw(OWN "/.enginex/stems-old/7 " UUID ".stems"), "the unit's own library as well");
    CHECK(!sc_stems_again("") && !sc_stems_again(OWN "/Stems/7 " UUID ".stem") && sc_stems_again(OWN "/Stems/7 " UUID ".stems"), "only the whole name counts");
    char out[PATH_MAX];
    CHECK(!sc_stems_old(NULL, 0, out, sizeof out) && !sc_stems_old("/x.stems", 0, out, sizeof out) && !sc_stems_old(TEMP, 0, out, sizeof out) &&
          !sc_stems_old("Engine Library/Stems/7 a.stems", 0, out, sizeof out) && !sc_stems_old(LIB "/Stems/sub/7 a.stems", 0, out, sizeof out) && !sc_stems_old(ENGINES, 0, out, 40),
          "nothing else has a place there");

    /* the unit went off in the middle */
    clean();
    assert(!system("mkdir -p '" LIB "/.enginex/stems-old' '" OWN "/Stems' '" OWN "/.enginex/stems-old'"));
    put(LIB "/.enginex/stems-old/5 a.stems", "old"); put(LIB "/.enginex/stems-old/6 b.stems.enginex", "old"); put(LIB "/.enginex/stems-old/7 c.stems", "old");
    put(LIB "/Stems/7 c.stems", "new"); put(LIB "/.enginex/stems-old/note.txt", "x"); put(OWN "/.enginex/stems-old/9 d.stems", "old");
    put(LIB "/Stems/1 x.stems", "x"); put(SC_STEMS_AGAIN, LIB "/Stems/1 x.stems\n"); // songs of another drive are in Engine's queue when this one comes in
    CHECK(!unlink(LIB "/Stems/1 x.stems") && !unlink(LIB "/.enginex/stems-old/1 x.stems"), "a song is made again");
    assert(!system("mkdir -p '" LIB "/.enginex/stems'"));
    CHECK(!strcmp(listed(as_engine(LIB "/Stems")), "5 a.stems|6 b.stems|7 c.stems|"), "after a start every song has its Stems, and Engine's list too");
    CHECK(is(LIB "/Stems/5 a.stems", "old") && raw(LIB "/.enginex/stems/6 b.stems") && !raw(LIB "/Stems/6 b.stems") && is(LIB "/Stems/7 c.stems", "new"), "each where it was, the new ones untouched");
    CHECK(!strcmp(listed(as_engine(LIB "/.enginex/stems-old")), "note.txt|"), "nothing waits any more");
    put(LIB "/.enginex/stems-old/5 a.stems", "old"); put(LIB "/.enginex/stems-old/6 b.stems.enginex", "old");
    put(LIB "/Stems/5 a.stems", ""); put(LIB "/Stems/6 b.stems", ""); put(LIB "/.enginex/stems/6 b.stems", "");
    CHECK(!strcmp(listed(as_engine(LIB "/Stems")), "5 a.stems|6 b.stems|7 c.stems|") && is(LIB "/Stems/5 a.stems", "old") && is(LIB "/Stems/6 b.stems", "old") && !raw(LIB "/Stems/6 b.stems"),
          "switched off while the new ones were written: an empty file does not take the old ones' place");
    CHECK(!strcmp(listed(opendir(OWN "/Stems")), "9 d.stems|"), "the unit's own library as well");

    /* #593: Engine reads the folder a moment after it has deleted the file (its Stems list is on the screen) */
    for (int i = 0; i < 2; i++) {
        clean();
        setting("stems_home=library\n");
        if (i) assert(!system("mkdir -p '" LIB "/.enginex/stems'"));
        put(SC_STEMS_AGAIN, ENGINES "\n");
        put(i ? OURS : ENGINES, "old");
        CHECK(!unlink(ENGINES) && (i ? raw(OLD ".enginex") : raw(OLD)), "made again: the old ones wait");
        CHECK(!strcmp(listed(as_engine(LIB "/Stems")), "") && !strcmp(listed(as_engine(LIB "/Stems")), "") && !raw(ENGINES) && !raw(OURS) && (i ? raw(OLD ".enginex") : raw(OLD)),
              "the folder is read again while this Engine waits: the old ones stay aside, so the removal is seen");
        /* a drive that was out comes back: its files are other files to the kernel */
        const char *aside = i ? OLD ".enginex" : OLD;
        (void)syscall(SYS_unlinkat, AT_FDCWD, aside, 0); // the file of the drive that was out
        put(aside, "old");
        CHECK(!strcmp(listed(as_engine(LIB "/Stems")), "7 " UUID ".stems|") && is(i ? OURS : ENGINES, "old") && !raw(aside), "the drive was out: they go back");
    }
}

int main(void) {
    assert(!setenv("ENGINEX_STEMS_STATE_DIR", STATE, 1));
    clean();
    assert(!system("mkdir -p '" LIB "/.enginex/stems'"));
    hook_test_engine = 1;
    test_the_name();
    test_reading();
    test_finishing();
    test_deleting();
    test_listing();
    test_again();
    assert(!system("rm -rf " SC_STEMS_DRIVES " " STATE " " UI_ROOT));
    printf("%s\n", failed ? "FAILED" : "stems home: ok");
    return failed != 0;
}
