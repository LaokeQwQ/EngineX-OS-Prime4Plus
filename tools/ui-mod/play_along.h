/* A song from the DJ's own server or account that is on the deck while it still comes in (libengine-ui-hook.so, feature play-along).
 *
 * Engine plays a streamed song after its last byte: it writes the download to /data/downloads/TIDAL/<40 letters>.<kind> and opens that file
 * then. stream-sync (pkg/webui/play_along.go) therefore ends the download early and puts another file under that name: the song as a WAV of
 * its whole length, which fills up while the line brings it. Engine takes it for a finished download. What is left to do here is small:
 *
 *   1. A read of a part that is not here waits for it (pal_ready, called by read() in engine_ui_hook.c), in Engine and in its
 *      OfflineAnalyzer. Engine reads songs with read() alone (no mmap, no pread), in threads of its own: Streamer1 to 4, TrackLoad<deck>,
 *      the job threads. The audio threads never touch a file, they play silence for what a Streamer has not brought, and go on in time.
 *      The Streamers do not wait, see 5.
 *   2. Engine makes no copy of such a song in /data/inMusicTempFiles (pal_no_copy): the thread that copies would hold the file while it
 *      waits. Engine plays a song without a copy when there is no room for one; that is the answer it gets here.
 *   3. Engine begins a download with O_TRUNC in the file of that name. Another deck can still play from it, without a copy: the name is
 *      taken away first, so the download gets a file of its own (pal_opening).
 *   4. What an Engine that was switched off in the middle has left of such songs goes away when the next one starts (pal_sweep).
 *   5. A deck has two Streamers (Engine's class AudioStreamingBuffer): one brings what the deck plays now, the other one the beginnings of the
 *      hot cues and of every jump. Were one of them to wait, it would not hear that the DJ has jumped back to a part that is here, and a few
 *      hot cues in the missing part would silence the deck. So they get silence at once. Engine keeps what they bring in regions of half a
 *      second, for good: a region with such silence in it is loaded again as soon as its part is here (pal_sleep), by the same thread, while
 *      it has nothing else to do.
 *      Songs come in only after two Streamers have been recognised (pal_look, page.streamers), and no thread waits before its class has been looked
 *      at (pal_may_wait): a Streamer that is not recognised, for whatever reason, does not wait either, and no more songs come in.
 *
 * The songs stand in a page of shared memory that Engine makes when it starts and stream-sync writes. No page, no such song: stream-sync
 * then gives Engine the whole song as before. A file is known by its number (device, inode), so nothing is followed from open to close.
 */
#ifndef ENGINEX_PLAY_ALONG_H
#define ENGINEX_PLAY_ALONG_H

#include <errno.h>
#include <fcntl.h>
#include <pthread.h>
#include <stddef.h>
#include <stdint.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/prctl.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <time.h>
#include <unistd.h>

#ifndef PAL_DIR
#define PAL_DIR "/data/downloads/TIDAL/"
#endif
#ifndef PAL_PAGE
#define PAL_PAGE "/run/enginex/play-along"
#endif
#define PAL_MAGIC 0x314c4150u /* "PAL1"; another layout gets another number */
#define PAL_SONGS 15
#define PAL_NAME 40
#ifndef PAL_LOST_MS
#define PAL_LOST_MS 15000u /* stream-sync says every 250 ms that it is there; so long without a word, and it will not bring the rest */
#endif

#ifndef PAL_LOOK_MS
#define PAL_LOOK_MS 50 /* so often a Streamer with silence in a region looks whether that part is here */
#endif

#define PAL_STRANGE 0x80000000u /* one of them is not what we take it for: no more songs until Engine starts again */

enum { PAL_FREE, PAL_COMES, PAL_WHOLE, PAL_BROKEN };

/* Little endian, the same on 32 and 64 bit; pkg/webui/play_along_page.go has the other side. */
struct pal_song {
    uint32_t state;        /* PAL_*; written last */
    uint32_t turn;         /* another song in this place: another number */
    uint64_t dev, ino;     /* the file */
    uint64_t size, here;   /* how long it is, how much of it is there from the start */
    char name[PAL_NAME];   /* what Engine calls it, without the kind */
    uint32_t waited;       /* the hook's: CLOCK_MONOTONIC in ms, 0 never: a deck played on to where the song is not here yet */
    uint32_t frame;        /* bytes of a sample of all channels */
    uint64_t tail;         /* from here on there is no sound, and it is there from the first moment: a reader of tags looks at a file's end */
    uint32_t sound;        /* where the sound begins */
    uint8_t rest[28];
};
struct pal_page {
    uint32_t magic, engine;  /* and the process number of the Engine that made it */
    uint32_t busy;           /* how many songs are coming or broken off: at 0 a read costs one look here */
    uint32_t beat;           /* CLOCK_MONOTONIC in ms, whenever stream-sync has looked */
    uint32_t streamers;      /* how many of the decks' Streamers have been recognised (5 above), or PAL_STRANGE; stream-sync begins no song before 2 */
    uint8_t rest[108];
    struct pal_song song[PAL_SONGS];
};
_Static_assert(sizeof(struct pal_song) == 128 && sizeof(struct pal_page) == 2048 && offsetof(struct pal_song, name) == 40, "the page as stream-sync writes it");

static const char *pal_path = PAL_PAGE, *pal_dir = PAL_DIR; /* tests point them elsewhere */
static struct pal_page *pal_page;
static int pal_mine;            /* this process is Engine, and made the page */
static __thread int pal_opened; /* this thread has just opened a song that is coming in */

static struct pal_page *pal_map(int fd, int prot) {
    void *p = mmap(NULL, sizeof(struct pal_page), prot, MAP_SHARED, fd, 0);
    if (p == MAP_FAILED) return NULL;
    if (((struct pal_page *)p)->magic != PAL_MAGIC) {
        munmap(p, sizeof(struct pal_page));
        return NULL;
    }
    return p;
}

struct pal_entry { uint64_t ino; int64_t off; uint16_t len; uint8_t kind; char name[]; }; /* linux_dirent64 */

/* What is left of such songs in Engine's folder: after a power cut, half a song under a name that Engine may take for a whole download, and
 * files that never got one. Nobody reads them any more when Engine starts. */
static void pal_sweep(void) {
    static const char mark[] = "enxs"; /* the WAV's chunk that says what it is (alongWAVHead in play_along.go) */
    const int dir = (int)syscall(SYS_openat, AT_FDCWD, pal_dir, O_RDONLY | O_DIRECTORY | O_CLOEXEC);
    if (dir < 0) return;
    char list[4096] __attribute__((aligned(8)));
    for (long n; (n = syscall(SYS_getdents64, dir, list, sizeof list)) > 0;)
        for (long at = 0; at < n;) {
            const struct pal_entry *e = (const struct pal_entry *)(list + at);
            const size_t len = strlen(e->name);
            at += e->len;
            int ours = len > 16 && !memcmp(e->name, ".enginex-", 9) && !strcmp(e->name + len - 7, ".coming");
            if (!ours && len > PAL_NAME && e->name[PAL_NAME] == '.') {
                char head[40] = {0};
                const int fd = (int)syscall(SYS_openat, dir, e->name, O_RDONLY | O_CLOEXEC | O_NOFOLLOW | O_NONBLOCK);
                if (fd < 0) continue;
                ours = syscall(SYS_read, fd, head, sizeof head) == (long)sizeof head && !memcmp(head, "RIFF", 4) && !memcmp(head + 8, "WAVEfmt ", 8) &&
                       !memcmp(head + 36, mark, 4);
                (void)syscall(SYS_close, fd);
            }
            if (ours) (void)syscall(SYS_unlinkat, dir, e->name, 0);
        }
    (void)syscall(SYS_close, dir);
}

/* Engine, once, before it opens anything: a new page, under its name only when it is complete. 0: the feature is not there. */
static int pal_make(void) {
    char next[256];
    const size_t n = strlen(pal_path);
    if (n + 5 > sizeof next) return 0;
    memcpy(next, pal_path, n);
    memcpy(next + n, ".new", 5);
    (void)syscall(SYS_unlinkat, AT_FDCWD, next, 0);
    const int fd = (int)syscall(SYS_openat, AT_FDCWD, next, O_RDWR | O_CREAT | O_EXCL | O_CLOEXEC, 0600);
    if (fd < 0) return 0;
    struct pal_page first;
    memset(&first, 0, sizeof first);
    first.magic = PAL_MAGIC;
    first.engine = (uint32_t)getpid();
    struct pal_page *page = NULL;
    if (syscall(SYS_write, fd, &first, sizeof first) == (long)sizeof first) page = pal_map(fd, PROT_READ | PROT_WRITE);
    (void)syscall(SYS_close, fd);
    if (page && syscall(SYS_renameat2, AT_FDCWD, next, AT_FDCWD, pal_path, 0)) {
        munmap(page, sizeof *page);
        page = NULL;
    }
    if (!page) {
        (void)syscall(SYS_unlinkat, AT_FDCWD, next, 0);
        return 0;
    }
    pal_sweep();
    pal_mine = 1;
    __atomic_store_n(&pal_page, page, __ATOMIC_RELEASE);
    return 1;
}

/* A child of Engine (OfflineAnalyzer), once at its start: the page of the Engine that runs. */
static int pal_join(void) {
    const int fd = (int)syscall(SYS_openat, AT_FDCWD, pal_path, O_RDONLY | O_CLOEXEC);
    if (fd < 0) return 0;
    struct stat s;
    struct pal_page *page = !fstat(fd, &s) && s.st_size >= (off_t)sizeof *page ? pal_map(fd, PROT_READ) : NULL;
    (void)syscall(SYS_close, fd);
    if (page) __atomic_store_n(&pal_page, page, __ATOMIC_RELEASE);
    return page != NULL;
}

static uint32_t pal_now(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint32_t)((uint64_t)t.tv_sec * 1000u + (uint64_t)t.tv_nsec / 1000000u);
}

/* Whether ms have gone by since then. What another thread or process wrote can be a moment ahead of the time read here: that is not long ago. */
static int pal_past(uint32_t then, uint32_t ms) { return (int32_t)(pal_now() - then - ms) >= 0; }

static inline struct pal_page *pal_busy(void) {
    struct pal_page *p = __atomic_load_n(&pal_page, __ATOMIC_ACQUIRE);
    return p && __atomic_load_n(&p->busy, __ATOMIC_ACQUIRE) ? p : NULL;
}

/* ---- The Streamers. Engine's AudioStreamingBuffer has two objects of its class AudioStreaming::Thread (a QThread, then a semaphore to sleep on)
 * and a store of regions: a list of { samples as floats, channel after channel; state; first frame; loaded }. Regions begin at multiples of their
 * length, in frames of the file. A thread loads what is asked for and not loaded, then sleeps. The same in all three builds of 5.4.0 but for the
 * size of a pointer; pal_worker_is looks whether it is what we take it for. */
#if defined(__LP64__)
enum { PAL_B_FIRST = 0x30, PAL_B_SECOND = 0x78, PAL_B_PLAYS = 8, PAL_B_STORE = 0xf0, PAL_B_LOCK = 0x130, PAL_T_SEM = 0x18, PAL_S_SOURCE = 8, PAL_S_LEN = 0x10, PAL_S_FROM = 0x28,
       PAL_S_TO = 0x30, PAL_R_SIZE = 0x48, PAL_R_DATA = 8, PAL_R_STATE = 0x10, PAL_R_LEN = 0x18, PAL_R_CHANNELS = 0x20, PAL_R_START = 0x24, PAL_R_LOADED = 0x30 };
#else
enum { PAL_B_FIRST = 0x18, PAL_B_SECOND = 0x48, PAL_B_PLAYS = 4, PAL_B_STORE = 0x94, PAL_B_LOCK = 0xb4, PAL_T_SEM = 0x10, PAL_S_SOURCE = 4, PAL_S_LEN = 8, PAL_S_FROM = 0x18,
       PAL_S_TO = 0x1c, PAL_R_SIZE = 0x38, PAL_R_DATA = 4, PAL_R_STATE = 8, PAL_R_LEN = 0xc, PAL_R_CHANNELS = 0x10, PAL_R_START = 0x14, PAL_R_LOADED = 0x20 };
#endif
enum { PAL_R_IDLE, PAL_R_LOADS, PAL_R_ASKED, PAL_R_TAKEN }; /* a region's state; the second thread loads what is ASKED */
#define PAL_REGIONS 128
#define PAL_AT(p, o, type) (*(type *)((char *)(p) + (o)))

struct pal_worker {
    int looked;                /* 1: this thread is none that we know, 2: it is one */
    int job;                   /* it is none, and may wait */
    int second;
    char *buffer;
    void *source;              /* what the buffer plays */
    struct pal_song *song;     /* the song that it got silence for, in these bytes of the file */
    uint32_t turn;
    uint64_t from, to;
    int waits;                 /* how many regions have such silence in them */
    int32_t wait[PAL_REGIONS]; /* their first frame + 1 */
    int32_t fine[PAL_REGIONS]; /* the first frame + 1 of a region that has none */
};
static __thread struct pal_worker pal_me;

/* The regions of a buffer; 0: this is not what we take it for. */
static int pal_regions(const char *buffer, char **from, size_t *len) {
    const char *store = PAL_AT(buffer, PAL_B_STORE, char *);
    if (!store) return 0;
    *from = PAL_AT(store, PAL_S_FROM, char *);
    *len = PAL_AT(store, PAL_S_LEN, size_t);
    const ptrdiff_t bytes = PAL_AT(store, PAL_S_TO, char *) - *from;
    const ptrdiff_t n = bytes / PAL_R_SIZE;
    if (!*from || n < 3 || n > PAL_REGIONS || bytes % PAL_R_SIZE || *len < 64 || *len > 1u << 20) return 0;
    for (ptrdiff_t i = 0; i < n; i++) {
        const char *r = *from + i * PAL_R_SIZE;
        const int channels = PAL_AT(r, PAL_R_CHANNELS, uint8_t), state = PAL_AT(r, PAL_R_STATE, uint8_t), loaded = PAL_AT(r, PAL_R_LOADED, uint8_t);
        if (!PAL_AT(r, PAL_R_DATA, char *) || PAL_AT(r, PAL_R_LEN, size_t) != *len || channels < 1 || channels > 8 || state > PAL_R_TAKEN || loaded > 1) return 0;
    }
    return (int)n;
}

static void *(*pal_thread)(void); /* QThread::currentThread; NULL: not found, and then no Streamer is ever recognised */

/* Whether the thread that runs is of Engine's class for the two: 1, 0, or -1 when there is no telling. Its name says nothing for sure (a thread gets it
 * late, and another one can have the same); its type is there before it runs and stays. The C++ ABI has the type in front of the table of virtual
 * functions, 0 in a library without types. A thread that Qt has not made gets an object of Qt's own class. */
static int pal_streams(char **thread) {
    *thread = pal_thread ? pal_thread() : NULL;
    void **const type = *thread ? PAL_AT(*thread, 0, void **) : NULL;
    const char *name = type && type[-1] ? ((const char **)type[-1])[1] : NULL;
    return name ? !strcmp(name + (*name == '*'), "N14AudioStreaming6ThreadE") : -1;
}

/* The Streamer that runs is one of the two of a buffer that has the shape we know. Nothing here can vanish or move meanwhile (read in all three
 * builds of 5.4.0, seen in the running Engine with freed pages locked):
 *   - The page exists only in an Engine whose build ID is in the hook's table (engine_base): the numbers above are that program's.
 *   - The buffer, its store and the list of regions with their samples are made before the two threads start. Whoever deletes a buffer stops and
 *     joins both threads first and frees the store after that; this is one of the two threads.
 *   - Another song on the deck, none, or an Instant Double (Engine's setSource, on the thread that loads): under the buffer's write lock it changes
 *     the store's source and sets the regions' numbers back; it allocates and frees nothing. The samples keep their place.
 * The lock is Engine's own, and Engine's two threads hold it for reading while they work, too. */
static int pal_worker_is(char *thread) {
    void **const type = PAL_AT(thread, 0, void **);
    const int second = PAL_AT(thread, PAL_B_SECOND - PAL_B_FIRST, void **) != type;
    if (second && PAL_AT(thread, PAL_B_FIRST - PAL_B_SECOND, void **) != type) return 0;
    char *const buffer = thread - (second ? PAL_B_SECOND : PAL_B_FIRST), *from;
    pthread_rwlock_t *const lock = (pthread_rwlock_t *)(buffer + PAL_B_LOCK);
    size_t len;
    if (pthread_rwlock_rdlock(lock)) return 0;
    const int n = pal_regions(buffer, &from, &len);
    pthread_rwlock_unlock(lock);
    if (!n) return 0;
    pal_me.buffer = buffer;
    pal_me.second = second;
    pal_me.looked = 2;
    return 1;
}

/* A Streamer that is not what we take it for: songs come whole from now on. */
static void pal_give_up(struct pal_page *p) {
    pal_me.looked = 1;
    if (__atomic_exchange_n(&p->streamers, PAL_STRANGE, __ATOMIC_ACQ_REL) & PAL_STRANGE) return;
    static const char line[] = "engine-ui-hook: play-along: this Engine's Streamers are not known; songs come whole\n";
    (void)!syscall(SYS_write, 2, line, sizeof line - 1);
}

/* Before a thread of Engine sleeps on a semaphore for the first time: is it one of the two? */
static void pal_look(void *semaphore, int in_time) {
    struct pal_page *const p = __atomic_load_n(&pal_page, __ATOMIC_ACQUIRE);
    char *here;
    if (!p || !pal_mine || pal_streams(&here) != 1) { pal_me.looked = 1; return; }
    if ((char *)semaphore != here + PAL_T_SEM) return; /* it has not come to its own semaphore yet */
    if (in_time && pal_worker_is(here)) __atomic_add_fetch(&p->streamers, 1, __ATOMIC_ACQ_REL);
    else pal_give_up(p);
}

/* A thread that is not known as a Streamer is about to wait for a missing part. 1: it may. 0: it is a Streamer that has not been recognised, whatever
 * the reason: it gets silence, and no more songs come in. -1: there is no telling: an error, which does no harm to either of them; a job fails and
 * saves nothing, a deck is silent there. */
static int pal_may_wait(struct pal_page *p) {
    char *here;
    if (pal_me.job || !pal_mine) return 1; /* OfflineAnalyzer has no decks */
    const int streams = pal_streams(&here);
    if (!streams) return pal_me.job = 1;
    pal_give_up(p);
    return streams == 1 ? 0 : -1;
}

static void *pal_source(const struct pal_worker *me) { return PAL_AT(PAL_AT(me->buffer, PAL_B_STORE, char *), PAL_S_SOURCE, void *); }

/* The deck has another song, or this one will not go on: nothing is waited for. */
static void pal_forget(struct pal_worker *me) {
    memset(me->wait, 0, sizeof me->wait);
    me->waits = 0;
    me->song = NULL;
}

/* This thread gets silence for these bytes. What it had looked at can have come from the same piece of the file. */
static void pal_gap(struct pal_song *song, uint32_t turn, uint64_t at, uint64_t to) {
    struct pal_worker *me = &pal_me;
    if (me->song != song || me->turn != turn || me->source != pal_source(me)) {
        pal_forget(me);
        me->source = pal_source(me);
        me->song = song;
        me->turn = turn;
        me->from = at;
        me->to = to;
    }
    if (at < me->from) me->from = at;
    if (to > me->to) me->to = to;
    memset(me->fine, 0, sizeof me->fine);
}

/* A thread that has had such silence reads a file. */
static void pal_reads(int fd) {
    struct stat s;
    if (!fstat(fd, &s) && (pal_me.song->ino != (uint64_t)s.st_ino || pal_me.song->dev != (uint64_t)s.st_dev)) pal_forget(&pal_me);
}

/* Whether the frames from a to z of a region have a hole in them: silence at the beginning or at the end, or 64 samples of it anywhere. Where the
 * song itself is silent it is loaded once more than needed. */
static int pal_silent(const char *region, size_t len, size_t a, size_t z) {
    const float *data = PAL_AT(region, PAL_R_DATA, const float *);
    const int channels = PAL_AT(region, PAL_R_CHANNELS, uint8_t);
    size_t run = 0;
    for (size_t i = a; i < z; i++) {
        int c = 0;
        while (c < channels && data[(size_t)c * len + i] == 0) c++;
        if (c == channels) run++;
        else if (run > 3 && run == i - a) return 1;
        else run = 0;
        if (run >= 64) return 1;
    }
    return run > 0;
}

/* Under Engine's own lock on the buffer. 1: a region is to be loaded again now. */
static int pal_again(struct pal_worker *me) {
    char *from;
    size_t len;
    const struct pal_song *song = me->song;
    const int n = pal_regions(me->buffer, &from, &len);
    const uint64_t frame = song->frame, state = __atomic_load_n(&song->state, __ATOMIC_ACQUIRE), here = __atomic_load_n(&song->here, __ATOMIC_ACQUIRE);
    int due = 0;
    if (!n || !frame || state == PAL_BROKEN || __atomic_load_n(&song->turn, __ATOMIC_ACQUIRE) != me->turn || me->source != pal_source(me)) {
        pal_forget(me);
        return 0;
    }
    for (int i = 0; i < n; i++) {
        char *const r = from + i * PAL_R_SIZE;
        uint8_t *const status = (uint8_t *)r + PAL_R_STATE, *const loaded = (uint8_t *)r + PAL_R_LOADED;
        const int32_t start = __atomic_load_n((int32_t *)(r + PAL_R_START), __ATOMIC_ACQUIRE);
        if (me->wait[i] && me->wait[i] != start + 1) { me->wait[i] = 0; me->waits--; } /* another part by now */
        if (start < 0) continue;
        const uint64_t lo = song->sound + (uint64_t)start * frame, end = lo + len * frame, hi = end < song->tail ? end : song->tail;
        const uint64_t a = lo > me->from ? lo : me->from, z = hi < me->to ? hi : me->to;
        if (!me->wait[i]) {
            if (me->fine[i] == start + 1 || !__atomic_load_n(loaded, __ATOMIC_ACQUIRE)) continue;
            if (a >= z || !pal_silent(r, len, (size_t)((a - lo) / frame), (size_t)((z - lo) / frame))) { me->fine[i] = start + 1; continue; }
            me->wait[i] = start + 1;
            me->waits++;
        }
        if (state == PAL_COMES && here < hi) continue;
        if (__atomic_load_n(loaded, __ATOMIC_ACQUIRE) && !pal_silent(r, len, (size_t)((a - lo) / frame), (size_t)((z - lo) / frame))) {
            me->wait[i] = 0; /* the other thread was faster */
            me->waits--;
            continue;
        }
        uint8_t idle = PAL_R_IDLE;
        if (!__atomic_compare_exchange_n(status, &idle, PAL_R_TAKEN, 0, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)) continue; /* being loaded: at the next look */
        me->wait[i] = 0;
        me->waits--;
        if (__atomic_load_n((int32_t *)(r + PAL_R_START), __ATOMIC_ACQUIRE) == start) {
            me->fine[i] = start + 1; /* what is silent in it after this is the song's own silence */
            __atomic_store_n(loaded, 0, __ATOMIC_RELEASE);
            due = 1;
            __atomic_store_n(status, me->second ? PAL_R_ASKED : PAL_R_IDLE, __ATOMIC_RELEASE);
        } else __atomic_store_n(status, PAL_R_IDLE, __ATOMIC_RELEASE);
    }
    /* The region that the deck plays has silence in it: so the screen says it. */
    const char *plays = PAL_AT(me->buffer, PAL_B_PLAYS, char *);
    if (!me->second && plays >= from && plays < from + n * PAL_R_SIZE && me->wait[(plays - from) / PAL_R_SIZE])
        __atomic_store_n(&me->song->waited, pal_now() | 1u, __ATOMIC_RELEASE);
    return due;
}

/* A Streamer has done what it was asked for and goes to sleep on its semaphore. 1: go on, there is something to do; 0: sleep as ever. */
static int pal_sleep(void *semaphore, int n, _Bool (*in_time)(void *, int, int)) {
    struct pal_worker *me = &pal_me;
    while (me->looked == 2 && me->song) {
        pthread_rwlock_t *const lock = (pthread_rwlock_t *)(me->buffer + PAL_B_LOCK);
        if (!pthread_rwlock_tryrdlock(lock)) {
            const int due = pal_again(me);
            pthread_rwlock_unlock(lock);
            if (due) return 1;
            if (!me->waits) return 0;
        }
        if (in_time(semaphore, n, PAL_LOOK_MS)) return 1;
    }
    return 0;
}

/* Before a read of *n bytes from fd: 1, read *n bytes; 0, that part will never come. Waits meanwhile, but not on a Streamer. */
__attribute__((noinline)) static int pal_ready(struct pal_page *p, int fd, size_t *n) {
    struct stat s;
    if (!*n || fstat(fd, &s) || !S_ISREG(s.st_mode)) return 1;
    for (int i = 0; i < PAL_SONGS; i++) {
        struct pal_song *song = &p->song[i];
        const uint32_t turn = __atomic_load_n(&song->turn, __ATOMIC_ACQUIRE);
        uint32_t state = __atomic_load_n(&song->state, __ATOMIC_ACQUIRE);
        if ((state != PAL_COMES && state != PAL_BROKEN) || song->ino != (uint64_t)s.st_ino || song->dev != (uint64_t)s.st_dev) continue;
        const uint64_t tail = song->tail;
        const off64_t at = lseek64(fd, 0, SEEK_CUR);
        if (at < 0 || (uint64_t)at >= tail) return 1;
        const uint64_t want = tail - (uint64_t)at < *n ? tail : (uint64_t)at + *n;
        for (;;) {
            const uint64_t here = __atomic_load_n(&song->here, __ATOMIC_ACQUIRE);
            if (here >= want || __atomic_load_n(&song->turn, __ATOMIC_ACQUIRE) != turn) return 1;
            state = __atomic_load_n(&song->state, __ATOMIC_ACQUIRE);
            if (state == PAL_BROKEN || (state == PAL_COMES && pal_past(__atomic_load_n(&p->beat, __ATOMIC_ACQUIRE), PAL_LOST_MS))) return 0;
            if (state != PAL_COMES) return 1;
            const int waits = pal_me.looked == 2 ? 0 : pal_may_wait(p);
            if (waits < 0) return 0;
            if (!waits) {
                if (here > (uint64_t)at) *n = (size_t)(here - (uint64_t)at); /* as much as there is */
                else if (pal_me.looked == 2) pal_gap(song, turn, (uint64_t)at, want); /* the file has zeros there */
                return 1;
            }
            const struct timespec nap = {0, 5000000};
            nanosleep(&nap, NULL);
        }
    }
    return 1;
}

/* The 40 letters of Engine's download that path names, or NULL. */
static const char *pal_download(const char *path) {
    const size_t n = strlen(pal_dir);
    if (!path || strncmp(path, pal_dir, n)) return NULL;
    path += n;
    for (int i = 0; i < PAL_NAME; i++)
        if (!((path[i] >= '0' && path[i] <= '9') || (path[i] >= 'a' && path[i] <= 'f'))) return NULL;
    return path[PAL_NAME] == '.' && !strchr(path, '/') ? path : NULL;
}

/* Before Engine opens path. */
static void pal_opening(const char *path, int flags) {
    pal_opened = 0;
    struct pal_page *p = __atomic_load_n(&pal_page, __ATOMIC_ACQUIRE);
    const char *name = p ? pal_download(path) : NULL;
    if (!name || strstr(name, ".check")) return;
    if (flags & O_ACCMODE) {
        if (flags & O_TRUNC && flags & O_CREAT) {
            const int why = errno;
            (void)syscall(SYS_unlinkat, AT_FDCWD, path, 0);
            errno = why;
        }
        return;
    }
    if (!pal_busy()) return;
    for (int i = 0; i < PAL_SONGS; i++) {
        const uint32_t state = __atomic_load_n(&p->song[i].state, __ATOMIC_ACQUIRE);
        if ((state == PAL_COMES || state == PAL_BROKEN) && !memcmp(p->song[i].name, name, PAL_NAME)) pal_opened = 1;
    }
}

/* Engine asks for the room for a copy, right after it opened the song, on the same thread. 1: there is to be none. */
static int pal_no_copy(void) {
    const int coming = pal_opened;
    pal_opened = 0;
    return coming;
}

#endif
