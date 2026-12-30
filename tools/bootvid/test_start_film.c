/* The start film of the 32-bit second-generation units (start_film.h, #475): run_start() as it is, with a stand-in for the decoder and a plain file
 * for the panel's memory.   gcc -O2 -Wall -Wextra tools/bootvid/test_start_film.c -lm -o t && ./t      (the same with arm-linux-gnueabihf-gcc) */
#define _GNU_SOURCE
#include <assert.h>
#include <errno.h>
#include <fcntl.h>
#include <linux/fb.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/resource.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

#include "bootvid_sentinel_png.h"
#include "bootvid_shm.h"

/* ---- what enginex-bootvid.c has around it */
static volatile sig_atomic_t g_stop;
static void on_signal(int sig) { (void)sig; g_stop = 1; }
static uint64_t now_ns(void) { struct timespec t; clock_gettime(CLOCK_MONOTONIC, &t); return (uint64_t)t.tv_sec * 1000000000ull + (uint64_t)t.tv_nsec; }
static void sleep_ns(uint64_t ns) { nanosleep(&(struct timespec){(time_t)(ns / 1000000000ull), (long)(ns % 1000000000ull)}, NULL); }
static int file_exists(const char *path) { return access(path, F_OK) == 0; }
static uint8_t clamp_u8(int v) { return (uint8_t)(v < 0 ? 0 : v > 255 ? 255 : v); }
static void tune_cpus(void) {}

enum { FRAMES = 120 }; /* 4 s at 30 a second */
typedef struct { int width, height; uint8_t *data[3]; int linesize[3]; } AVFrame;
static void av_frame_unref(AVFrame *f) { (void)f; }
static AVFrame *av_frame_alloc(void) { return calloc(1, sizeof(AVFrame)); }
static void av_frame_free(AVFrame **f) { free(*f); *f = NULL; }
static void av_frame_move_ref(AVFrame *to, AVFrame *from) { *to = *from; }
struct decoder_ctx { AVFrame *frame; uint32_t fps_num, fps_den, duration_ms; int n; };
static struct { int no_clip, breaks_at, ms, small; } film;
/* Picture n: bright marks on the start picture's black, at places that tell every turn from the others; from 1 on they wander. */
static void picture(int n, uint8_t *y, uint8_t *u, uint8_t *v) {
    memset(y, 25, 1280 * 800); memset(u, 128, 640 * 400); memset(v, 128, 640 * 400);
    for (int r = 100; r < 220; r++) memset(y + r * 1280 + 150 + n * 4, 235, 300);
    for (int r = 700; r < 740; r++) memset(y + r * 1280 + 1100, 120, 100);
    if (n) for (int r = 200; r < 260; r++) { memset(u + r * 640 + 40, 60 + n, 200); memset(v + r * 640 + 300, 200 - n, 200); }
}
static int decoder_open(struct decoder_ctx *d, const char *clip, int threads) {
    static AVFrame f;
    (void)threads;
    if (film.no_clip) { fprintf(stderr, "no %s\n", clip); return -1; }
    f = (AVFrame){film.small ? 960 : 1280, 800, {NULL}, {1280 + 32, 640 + 16, 640 + 16}}; /* lines with something behind them, as a decoder has them */
    *d = (struct decoder_ctx){&f, 30, 1, 4000, 0};
    return 0;
}
static void decoder_close(struct decoder_ctx *d) { (void)d; }
static int decoder_next_frame(struct decoder_ctx *d, int *flushing) {
    (void)flushing;
    if (d->n >= (film.breaks_at ? film.breaks_at : FRAMES)) return film.breaks_at ? -1 : 0;
    static uint8_t planes[8][(1280 + 32) * 1200], y[1280 * 800], u[640 * 400], v[640 * 400]; /* a kept picture stays as it is: at most five are left out in a row */
    AVFrame *f = d->frame;
    uint8_t *at = planes[d->n % 8];
    memset(at, 0xEE, sizeof planes[0]);
    picture(d->n++, y, u, v);
    f->data[0] = at; f->data[1] = at + f->linesize[0] * 800; f->data[2] = f->data[1] + f->linesize[1] * 400;
    for (int r = 0; r < 800; r++) memcpy(f->data[0] + r * f->linesize[0], y + r * 1280, 1280);
    for (int r = 0; r < 400; r++) { memcpy(f->data[1] + r * f->linesize[1], u + r * 640, 640); memcpy(f->data[2] + r * f->linesize[2], v + r * 640, 640); }
    if (film.ms) sleep_ns((uint64_t)film.ms * 1000000);
    return 1;
}
static uint64_t frame_pts_ns(const struct decoder_ctx *d, const AVFrame *f, uint64_t idx) { (void)d; (void)f; return idx * 1000000000ull / 30; }

#include "start_film.h"

/* ---- */
static char dir[64], names[8][96];
static const char *in(int slot, const char *name) { snprintf(names[slot], sizeof names[slot], "%s/%s", dir, name); return names[slot]; }
static void nap(int ms) { sleep_ns((uint64_t)ms * 1000000); }
static uint32_t want[1280 * 800], got[1280 * 800];

/* The film's picture n on a panel turned by rot, pixel by pixel from the rule in words: 270: the film's right edge is the panel's top line. */
static void turned(int n, int rot, uint32_t *out) {
    static uint8_t y[1280 * 800], u[640 * 400], v[640 * 400];
    static uint32_t rgb[1280 * 800];
    picture(n, y, u, v);
    for (int r = 0; r < 800; r++) start_line_plain(rgb + r * 1280, y + r * 1280, u + (r / 2) * 640, v + (r / 2) * 640, 1280);
    for (int ly = 0; ly < 800; ly++)
        for (int lx = 0; lx < 1280; lx++) {
            const int px = rot == 0 ? lx : rot == 180 ? 1279 - lx : rot == 270 ? ly : 799 - ly;
            const int py = rot == 0 ? ly : rot == 180 ? 799 - ly : rot == 270 ? 1279 - lx : lx;
            out[py * (rot % 180 ? 800 : 1280) + px] = rgb[ly * 1280 + lx];
        }
}
static void save(const char *path, const void *data, size_t n) {
    const int fd = open(path, O_WRONLY | O_CREAT | O_TRUNC, 0600);
    assert(fd >= 0 && write(fd, data, n) == (ssize_t)n && close(fd) == 0);
}
static void load(const char *path) {
    const int fd = open(path, O_RDONLY);
    assert(fd >= 0 && read(fd, got, sizeof got) == (ssize_t)sizeof got && close(fd) == 0);
}
/* Which picture of the film the panel shows, -1: none of them. The bright mark tells which it could be, then every pixel is compared. */
static int shows_once(int rot) {
    load(in(0, "fb"));
    for (int lx = 150; lx < 150 + 4 * FRAMES; lx++) {
        const int px = rot == 0 ? lx : rot == 180 ? 1279 - lx : rot == 270 ? 150 : 799 - 150;
        const int py = rot == 0 ? 150 : rot == 180 ? 799 - 150 : rot == 270 ? 1279 - lx : lx;
        if ((got[py * (rot % 180 ? 800 : 1280) + px] & 0xFF) < 200) continue;
        turned((lx - 150) / 4, rot, want);
        return memcmp(want, got, sizeof got) ? -1 : (lx - 150) / 4;
    }
    return -1;
}

static int shows(int rot) { /* a look can fall into the few ms in which a picture is written: then once more */
    int n = -1;
    for (int i = 0; i < 8 && n < 0; i++) { n = shows_once(rot); if (n < 0) nap(7); }
    return n;
}

static pid_t player;
static int said;
static char text[8192];
static const char *more[5]; /* what a first-generation deck's service says as well */
static void start(int rot, int still, const char *quick) {
    player = 0;
    unlink(in(1, "stop")); unlink(in(2, "shm")); unlink(in(3, "sentinel"));
    save(in(4, "group"), "", 0);
    int p[2];
    assert(pipe(p) == 0);
    player = fork();
    if (!player) {
        dup2(p[1], 2); close(p[0]); close(p[1]);
        char *argv[24] = {"t", "start", "clip", "--fb", (char *)in(0, "fb"), "--fb-size", rot % 180 ? "800x1280" : "1280x800", "--shm", names[2], "--sentinel", names[3],
                          "--stop-file", names[1], "--group", names[4], "--quick", (char *)quick, "--max-sec", "20"};
        int n = 19;
        if (still) argv[n++] = "--still";
        for (int i = 0; more[i]; i++) argv[n++] = (char *)more[i];
        signal(SIGTERM, on_signal);
        _exit(run_start(n, argv));
    }
    close(p[1]);
    said = p[0];
}
static int end(void) {
    int status, n = 0;
    assert(waitpid(player, &status, 0) == player);
    memset(text, 0, sizeof text);
    for (ssize_t r; n < (int)sizeof text - 1 && (r = read(said, text + n, sizeof text - 1 - (size_t)n)) > 0;) n += (int)r;
    close(said);
    return WIFEXITED(status) ? WEXITSTATUS(status) : -WTERMSIG(status);
}
enum { SHARED_BYTES = 4096 + 2 * START_SLOT }; /* a page for the header, then two pictures; the player makes the file */
static struct bootvid_shm_hdr *shared(void) {
    const int fd = open(in(2, "shm"), O_RDWR);
    struct stat st;
    if (fd < 0) return NULL;
    if (fstat(fd, &st) || st.st_size < SHARED_BYTES) { close(fd); return NULL; } /* the player has just made it */
    void *m = mmap(NULL, SHARED_BYTES, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    close(fd);
    assert(m != MAP_FAILED);
    return m;
}
#define UNTIL(ms, what) do { const uint64_t from = now_ns(); while (!(what)) { assert(now_ns() - from < (ms) * 1000000ull); nap(5); } } while (0)
#define SAYS(what) (strstr(text, what) || (fprintf(stderr, "missing: %s\nin: %s\n", what, text), 0))

/* The picture in the shared memory is the one of its time. */
static int gives_its_time(const struct bootvid_shm_hdr *h) {
    static uint8_t y[1280 * 800], u[640 * 400], v[640 * 400];
    for (int k = 0; k < 20; k++) {
        const uint32_t at = h->seq, slot = h->active_slot;
        picture((int)((h->pts_ms * 30 + 500) / 1000), y, u, v);
        const uint8_t *s = (const uint8_t *)h + (slot ? h->slot1_off : h->slot0_off);
        if (!memcmp(s, y, sizeof y) && !memcmp(s + 1280 * 800, u, 640) && !memcmp(s + 1280 * 800 + 640, v, 640) && h->seq == at) return 1;
    }
    return 0;
}

static void touch(const char *path) { save(path, "", 0); }

/* What Engine's splash reads: how wide the small picture is. The film has as many tenths of a second to go, and one more. 0: no picture. */
static int left_says(const char *path) {
    char b[300] = "";
    int w = 0, h = 0, n = 0;
    const int fd = open(path, O_RDONLY);
    if (fd < 0) return 0;
    const ssize_t size = read(fd, b, sizeof b - 1);
    close(fd);
    assert(sscanf(b, "P4\n%d %d%n", &w, &h, &n) == 2 && b[n] == '\n' && h == 1 && w > 0 && size == n + 1 + (w + 7) / 8); /* never half a file */
    return w;
}

int main(void) {
    snprintf(dir, sizeof dir, "%s/start-film-%d", access("/dev/shm", W_OK) == 0 ? "/dev/shm" : "/tmp", (int)getpid()); /* memory, as a panel's: no disk to wait for */
    assert(mkdir(dir, 0700) == 0);
    for (int i = 0; i < 8; i++) in(i, i == 0 ? "fb" : i == 1 ? "stop" : i == 2 ? "shm" : i == 3 ? "sentinel" : i == 4 ? "group" : i == 7 ? "left" : "x");
    static uint32_t before[1280 * 800];

    { /* A picture due within the next moments: the wait ends, also when its time passes while it is looked at. (Seen: a player asleep for good.) */
        const uint64_t from = now_ns();
        signal(SIGALRM, SIG_DFL);
        alarm(30);
        for (int i = 0; i < 40000; i++) start_until(now_ns() + (uint64_t)(i % 400));
        alarm(0);
        assert(now_ns() - from < 25000000000ull);
    }
    { /* Both ways of computing a line are the same for every luma beside every pair of colours. */
        static uint8_t y[512], u[256], v[256];
        static uint32_t a[512], b[512];
        for (int i = 0; i < 512; i++) y[i] = (uint8_t)(i / 2 + (i & 1));
        for (int cu = 0; cu < 256; cu++)
            for (int cv = 0; cv < 256; cv += 3) {
                memset(u, cu, sizeof u); memset(v, cv, sizeof v);
                start_line(a, y, u, v, 512); start_line_plain(b, y, u, v, 512);
                assert(!memcmp(a, b, sizeof a));
            }
        y[0] = 25; u[0] = v[0] = 128; start_line_plain(a, y, u, v, 1);
        assert(a[0] == 0xFF0A0A0Au); /* the black of the official start picture */
    }

    { /* One dot, anywhere, in any of the three planes: exactly the strip it lies in. */
        static uint8_t a[START_SLOT], b[START_SLOT], strip[START_STRIPS];
        const struct start_pic pa = start_slot_pic(a), pb = start_slot_pic(b);
        for (int i = 0; i < 4; i++) {
            const int rot = (const int[]){270, 90, 0, 180}[i], lines = rot % 180 ? 1280 : 800;
            assert(start_changes(strip, &pa, &pb, rot, lines) == 0);
            for (size_t at = 0; at < START_SLOT; at += 1 + at % 977) {
                const int y = (int)(at / 1280), x = (int)(at % 1280), chroma = y >= 800;
                const int lx = chroma ? x % 640 * 2 : x, ly = chroma ? (y - 800) * 2 : y;
                b[at] = 1;
                assert(start_changes(strip, &pa, &pb, rot, lines) == 1);
                assert(strip[(rot == 270 ? 1279 - lx : rot == 90 ? lx : rot ? 799 - ly : ly) / 16]);
                b[at] = 0;
            }
            memset(b, 1, sizeof b);
            assert(start_changes(strip, &pa, &pb, rot, lines) == lines / 16);
            memset(b, 0, sizeof b);
        }
    }

    /* On each of the four panels: the film runs in its own time, Engine draws, the film goes on in the shared memory alone, Engine is done. */
    for (int i = 0; i < 4; i++) {
        const int rot = (const int[]){270, 90, 0, 180}[i];
        turned(0, rot, want);
        save(names[0], want, sizeof want);
        const uint64_t began = now_ns();
        start(rot, 0, "1");
        struct bootvid_shm_hdr *h;
        UNTIL(5000, (h = shared()) && h->magic == BOOTVID_SHM_MAGIC && h->pts_ms > 500);
        const int a = shows(rot);
        { /* A strip in which nothing changes is not written again: what somebody puts there stays, while the rest of the picture moves on. */
            const off_t still = rot == 270 || rot == 180 ? 0 : (off_t)sizeof got - 800 * 4;
            const int fd = open(names[0], O_RDWR);
            const uint32_t mark = 0xFF123456u, seen = h->pts_ms;
            uint32_t was, is;
            assert(fd >= 0 && pread(fd, &was, 4, still) == 4 && pwrite(fd, &mark, 4, still) == 4);
            UNTIL(5000, h->pts_ms > seen + 100);
            assert(pread(fd, &is, 4, still) == 4);
            assert(is == mark);
            assert(pwrite(fd, &was, 4, still) == 4);
            close(fd);
        }
        UNTIL(5000, h->pts_ms > 1000);
        const int b = shows(rot);
        { char g = 0; const int fd = open(names[4], O_RDONLY); assert(read(fd, &g, 1) == 1 && g == '0'); close(fd); } /* out of engine.service's group */
        assert(h->width == 1280 && h->height == 800 && h->tex_h == 1200 && (pid_t)h->reserved[0] == player);
        assert(h->state == BOOTVID_STATE_PLAYING && file_exists(names[3]));
        { /* its clock is the wall's, however busy the host: behind by what it has yet to catch up at most, never ahead */
            const double at = h->pts_ms / 1000.0, wall = (double)(now_ns() - began) / 1e9;
            if (at > wall + 0.05 || at < wall - 2) {
                kill(player, SIGTERM);
                (void)end();
                fprintf(stderr, "%.2f s after the start the film is at %.2f s\n%s", wall, at, text);
                return 1;
            }
        }
        /* Nobody looks at the shared memory yet: no picture is copied into it. Then Engine is about to draw: it has the one on the screen in a moment. */
        { const uint32_t seq = h->seq, fresh = h->reserved[BOOTVID_FRESH]; assert(h->pts_ms >= 2000 || (seq == 1 && !fresh)); }
        h->reserved[BOOTVID_ASKS] = 1;
        UNTIL(400, h->reserved[BOOTVID_FRESH] && h->seq > 1);
        assert(gives_its_time(h));
        touch(names[1]);
        nap(150);
        const int c = shows(rot);
        const uint32_t seq = h->seq;
        UNTIL(3000, h->seq > seq + 2);
        const int d = shows(rot);
        if (a < 0 || b <= a || c < b || d != c) {
            fprintf(stderr, "turned %d: pictures %d, %d, then Engine draws: %d, %d\n", rot, a, b, c, d);
            return 1;
        }
        assert(gives_its_time(h));
        h->display_started = 1; /* Engine's splash has it */
        UNTIL(9000, h->state == BOOTVID_STATE_EOS);
        nap(200);
        assert(kill(player, 0) == 0); /* it waits: Engine shows the last picture */
        h->stop_req = 1;
        assert(end() == 0 && !file_exists(names[2]) && !file_exists(names[3]));
        assert(shows(rot) == 66); /* "engine x" stays behind Engine: what the kernel shows when Engine closes */
        assert(SAYS("the start picture is on the screen") && SAYS("our film is on the screen") && SAYS("Engine draws, the film is at") && SAYS("Engine is done with the film"));
        assert(!strstr(text, "still in the group"));
        munmap(h, SHARED_BYTES);
    }

    /* A unit's kernel: the frame buffer reads as black, the device tree knows the panel. Unknown, or not for this panel: left alone. */
    for (int i = 0; i < 6; i++) {
        static const struct { const char *tree; int rot, plays; } unit[] = {{"270", 270, 1}, {"90", 90, 1}, {"0", 0, 1}, {"", 270, 0}, {"45", 270, 0}, {"0", 270, 0}};
        memset(before, 0, sizeof before);
        save(names[0], before, sizeof before);
        setenv("ENGINEX_BOOTVID_DTB_ROTATION", unit[i].tree, 1);
        start(unit[i].rot, 0, "1");
        if (unit[i].plays) {
            UNTIL(5000, shows(unit[i].rot) > 3);
            kill(player, SIGUSR1); /* what comes back is the film's first picture: the official start picture */
            assert(end() == 0 && SAYS("cannot be read here (as expected)") && SAYS("its picture is back") && shows(unit[i].rot) == 0);
        } else {
            assert(end() == 3 && SAYS("left alone"));
            load(names[0]);
            assert(!memcmp(got, before, sizeof got));
        }
    }
    unsetenv("ENGINEX_BOOTVID_DTB_ROTATION");

    /* A first-generation deck: the boot loader's picture is ours, "engine x" as it stands in the film at 2.2 s. The film goes on from there at once, and says all the time how
     * much of it is left, down to its end, for the splash that lets it come to its end. */
    memset(before, 0, sizeof before);
    save(names[0], before, sizeof before);
    setenv("ENGINEX_BOOTVID_DTB_ROTATION", "270", 1);
    more[0] = "--from-ms"; more[1] = "2200"; more[2] = "--left"; more[3] = names[7];
    assert(left_says(in(7, "left")) == 0);
    {
        const uint64_t began = now_ns();
        start(270, 0, "1");
        struct bootvid_shm_hdr *h;
        UNTIL(1500, (h = shared()) && h->magic == BOOTVID_SHM_MAGIC && file_exists(names[3])); /* not after the 2.2 s that are left out */
        assert(h->pts_ms >= 2200 && left_says(names[7]) > 1);
        int n = -1;
        UNTIL(1500, (n = shows_once(270)) >= 0);
        assert(n >= 66);
        for (int i = 0; i < 5; i++, nap(150)) {
            const int w = left_says(names[7]), at = (int)h->pts_ms, now = left_says(names[7]);
            assert(w * 100 >= 4000 - at - 100 && now * 100 <= 4000 - at + 300 && now <= w);
        }
        const double at = h->pts_ms / 1000.0, wall = (double)(now_ns() - began) / 1e9;
        assert(at < 2.2 + wall + 0.05 && at > 2.2 + wall - 1.5);
        touch(names[1]);
        h->display_started = 1;
        UNTIL(9000, h->state == BOOTVID_STATE_EOS);
        assert(left_says(names[7]) == 1); /* over */
        UNTIL(9000, shows(270) == 66); /* "engine x" again, behind Engine */
        h->stop_req = 1;
        assert(end() == 0 && !file_exists(names[7]) && !file_exists(names[2]));
        munmap(h, SHARED_BYTES);
    }
    /* Just switched on: the screen's device comes a moment after the film's service. One that never comes: no film, and nobody has waited for it. */
    unlink(names[0]);
    start(270, 0, "1");
    nap(400);
    save(in(5, "coming"), before, sizeof before);
    assert(rename(names[5], names[0]) == 0);
    UNTIL(3000, shows_once(270) >= 66);
    kill(player, SIGTERM);
    assert(end() == 0 && SAYS("our film is on the screen"));
    unlink(names[0]);
    {
        const uint64_t from = now_ns();
        start(270, 0, "1");
        assert(end() == 3 && SAYS("No such file") && now_ns() - from < 6000000000ull && !file_exists(names[2]));
    }
    save(names[0], before, sizeof before);
    memset(more, 0, sizeof more);
    unsetenv("ENGINEX_BOOTVID_DTB_ROTATION");

    /* From here on SC LIVE 4's panel, and a mark in the official picture that no film has: is it touched? */
    turned(0, 270, before);
    before[12345] ^= 0x00010203;

    /* The official Engine goes on: its picture is back, every byte. */
    save(names[0], before, sizeof before);
    start(270, 0, "1");
    UNTIL(5000, shows(270) > 0);
    kill(player, SIGUSR1);
    assert(end() == 0 && SAYS("its picture is back"));
    load(names[0]);
    assert(!memcmp(got, before, sizeof got) && !file_exists(names[2]) && !file_exists(names[3]));

    /* Film off: our still picture, at once and alone. */
    save(names[0], before, sizeof before);
    start(270, 1, "1");
    UNTIL(5000, shows(270) == 66);
    assert(!file_exists(names[2]) && !file_exists(names[3]));
    touch(names[1]);
    assert(end() == 0 && shows(270) == 66 && SAYS("our start picture is on the screen"));

    /* Another picture, none at all, another panel, no clip, one that is not ours: the screen is left alone. */
    for (int i = 0; i < 5; i++) {
        film.no_clip = i == 3; film.small = i == 4;
        if (i == 0) turned(40, 270, want); else if (i == 1) memset(want, 0, sizeof want); else memcpy(want, before, sizeof want);
        static uint32_t was[1280 * 800];
        memcpy(was, want, sizeof was);
        save(names[0], was, sizeof was);
        if (i == 2) { /* 1024 x 1000 */
            char *argv[] = {"t", "start", "clip", "--fb", names[0], "--fb-size", "1024x1000", "--group", names[4], NULL};
            int p = fork(), status;
            if (!p) { dup2(open("/dev/null", O_WRONLY), 2); _exit(run_start(9, argv)); }
            assert(waitpid(p, &status, 0) == p && WIFEXITED(status) && WEXITSTATUS(status) == 3);
        } else {
            start(270, 0, "1");
            assert(end() == (i < 3 ? 3 : 1));
        }
        load(names[0]);
        assert(!memcmp(got, was, sizeof got) && !file_exists(names[2]));
        film.no_clip = film.small = 0;
    }

    /* Engine draws, but nobody shows the film there (the Ultra mode): it does not run on unseen beside a DJ who plays. This film lasts 20 s. */
    save(names[0], before, sizeof before);
    start(270, 0, "0.2");
    UNTIL(8000, shows(270) > 2);
    touch(names[1]);
    {
        const uint64_t drawn = now_ns();
        assert(end() == 0 && now_ns() - drawn < 8000000000ull && SAYS("does not show the film") && !file_exists(names[2]) && !file_exists(names[3]));
    }

    /* The clip breaks off: its last picture stays, and Engine's splash still gets it. */
    film.breaks_at = 20;
    save(names[0], before, sizeof before);
    start(270, 0, "1");
    UNTIL(6000, shows(270) == 19);
    nap(300);
    assert(shows(270) == 19 && file_exists(names[2]));
    kill(player, SIGTERM);
    assert(end() == 0 && SAYS("the film breaks off") && !file_exists(names[2]));
    film.breaks_at = 0;

    /* A unit that is too slow: pictures are left out, some of them always come. */
    film.ms = 45;
    save(names[0], before, sizeof before);
    start(270, 0, "1");
    UNTIL(6000, shows(270) > 6);
    UNTIL(12000, shows(270) == FRAMES - 1); /* and the last one, which stays */
    kill(player, SIGTERM);
    assert(end() == 0 && !strstr(text, " 0 left out"));
    film.ms = 0;

    /* PRIME 4 G2: the buffer of the picture on the screen, handed over as descriptor 3, with lines longer than the picture. It can be read, so it must be
     * the film's first picture; black is not, whatever the device tree says. */
    for (int way = 0; way < 2; way++) {
        enum { LINE = 3328 };
        static uint8_t wide[1280 * LINE], now[1280 * LINE];
        turned(0, 270, want);
        memset(wide, 0x5A, sizeof wide);
        for (int y = 0; y < 1280; y++) { if (way) memset(wide + y * LINE, 0, 3200); else memcpy(wide + y * LINE, want + y * 800, 3200); }
        save(names[5], wide, sizeof wide);
        setenv("ENGINEX_BOOTVID_DTB_ROTATION", "270", 1);
        char *argv[] = {"t", "start", "clip", "--dmabuf", "3", "--fb-size", "800x1280", "--stride", "3328", "--group", names[4], "--stop-file", names[1], NULL};
        unlink(names[1]);
        const int p = fork();
        int status, n = -1;
        if (!p) {
            dup2(open("/dev/null", O_WRONLY), 2);
            const int fd = open(names[5], O_RDWR);
            if (fd != 3) { dup2(fd, 3); close(fd); }
            _exit(run_start(13, argv));
        }
        if (way) assert(waitpid(p, &status, 0) == p && WEXITSTATUS(status) == 3);
        else {
            for (int k = 0; k < 400 && n < 5; k++, nap(10)) {
                const int fd = open(names[5], O_RDONLY);
                assert(read(fd, now, sizeof now) == (ssize_t)sizeof now && close(fd) == 0);
                for (int lx = 150, i = 0; i < FRAMES; i++, lx += 4) if (now[(1279 - lx) * LINE + 150 * 4] > 200) { n = i; break; }
            }
            assert(n >= 5);
            for (int y = 0; y < 1280; y++) assert(now[y * LINE + 3200] == 0x5A && now[y * LINE + LINE - 1] == 0x5A); /* what lies beside the picture is not ours */
            kill(p, SIGUSR1);
            assert(waitpid(p, &status, 0) == p && status == 0);
        }
        const int fd = open(names[5], O_RDONLY);
        assert(read(fd, now, sizeof now) == (ssize_t)sizeof now && close(fd) == 0 && !memcmp(now, wide, sizeof now));
        unsetenv("ENGINEX_BOOTVID_DTB_ROTATION");
    }

    /* No room for the shared memory (a folder that is not there): the film plays, and ends when Engine draws. */
    save(names[0], before, sizeof before);
    {
        char *argv[] = {"t", "start", "clip", "--fb", names[0], "--fb-size", "800x1280", "--group", names[4], "--stop-file", names[1], "--shm", "/no/such/place", "--sentinel", names[3], NULL};
        unlink(names[1]);
        const int p = fork();
        int status;
        if (!p) { dup2(open("/dev/null", O_WRONLY), 2); _exit(run_start(15, argv)); }
        UNTIL(6000, shows(270) > 6);
        assert(!file_exists(names[3])); /* Engine's splash must not wait for a film it cannot get */
        touch(names[1]);
        assert(waitpid(p, &status, 0) == p && WIFEXITED(status) && WEXITSTATUS(status) == 0);
    }

    /* The version: laid over the film at its times; a damaged file changes nothing. */
    {
        uint8_t file[12 + 32 + 2 * 4 * 2] = "EXSTART1\1";
        const uint32_t n[8] = {1210, 700, 4, 2, 1350, 1850, 2600, 3050};
        for (int i = 0; i < 32; i++) file[12 + i] = (uint8_t)(n[i / 4] >> 8 * (i % 4));
        for (int i = 0; i < 8; i++) { file[44 + 2 * i] = 125; file[45 + 2 * i] = i ? 255 : 0; }
        save(names[5], file, sizeof file);
        assert(start_over_load(names[5]) == 0 && start_over.n == 1);
        static uint8_t slot[START_SLOT];
        const struct { uint32_t t; int low, high; } at[] = {{0, 25, 25}, {1340, 25, 25}, {1600, 60, 90}, {1900, 124, 125}, {2599, 124, 125}, {2825, 60, 90}, {3100, 25, 25}, {18000, 25, 25}};
        for (unsigned i = 0; i < sizeof at / sizeof *at; i++) {
            memset(slot, 25, START_W * START_H); memset(slot + START_W * START_H, 200, START_SLOT - START_W * START_H);
            start_lay(slot, at[i].t);
            const int px = slot[700 * START_W + 1211], first = slot[700 * START_W + 1210], under = slot[702 * START_W + 1211];
            if (px < at[i].low || px > at[i].high || first != 25 || under != 25) { fprintf(stderr, "version at %u ms: %d %d %d\n", at[i].t, px, first, under); return 1; }
        }
        for (int bad = 0; bad < 3; bad++) {
            uint8_t b[sizeof file];
            memcpy(b, file, sizeof b);
            if (bad == 0) b[3] = '?'; else if (bad == 1) b[12] = 0xFF; /* 1279: does not fit */
            save(names[5], b, bad == 2 ? sizeof b - 3 : sizeof b);
            start_over.n = 0;
            assert(start_over_load(names[5]) < 0 && start_over.n == 0);
        }
        assert(start_over_load(in(6, "none")) < 0 && !start_over.file);
    }

    { /* for the log: what one picture costs */
        struct start_fb f = {.fd = -1, .w = 800, .h = 1280, .stride = 3200, .size = 4096000, .px = malloc(4096000), .was = NULL};
        static uint8_t slot[START_SLOT];
        const struct start_pic p = start_slot_pic(slot);
        const uint64_t a = now_ns();
        for (int i = 0; i < 50; i++) start_turn(&f, 270, &p, NULL, 0);
        free(f.px);
        printf("a picture for the panel: %.2f ms\n", (double)(now_ns() - a) / 50e6);
    }
    char cmd[96];
    snprintf(cmd, sizeof cmd, "rm -rf %s", dir);
    assert(system(cmd) == 0);
    puts("PASS the start film: four panels, the official picture back, left alone when unsure, on in Engine's splash");
    return 0;
}
