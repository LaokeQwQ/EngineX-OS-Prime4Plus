/* A song that plays while it still comes in: the hook's part (play_along.h and its places in engine_ui_hook.c).
 *   aarch64: gcc -O2 -Wall -Wextra -Werror tools/ui-mod/test_play_along.c -ldl -lpthread -lm -o /tmp/t && /tmp/t
 *   armhf:   arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror tools/ui-mod/test_play_along.c -ldl -lpthread -lm -o /tmp/t32 && /tmp/t32
 * The test plays stream-sync's part (pkg/webui/play_along.go): it writes the page and the songs. */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#define PAL_LOST_MS 1500u
#if defined(__LP64__)
#define ROOT "/tmp/enginex-test-play-along-64" /* both are run at once */
#else
#define ROOT "/tmp/enginex-test-play-along-32"
#endif
#define SC_DP_TEMP_DIR ROOT "/inMusicTempFiles"
static char stems_bundle_file[4096], stems_bin_file[4096];
#define STEMS_BUNDLE_PROCESSOR stems_bundle_file
#define STEMS_BUNDLE_BIN_PROCESSOR stems_bin_file
static char stems_no_enginex[1];
#define STEMS_ENGINEX_PROCESSOR stems_no_enginex
#define STEMS_ENGINEX_BIN_PROCESSOR stems_no_enginex
#include "engine_ui_hook.c"

#define DOWN ROOT "/downloads/TIDAL/"
#define SONG_A "00112233445566778899aabbccddeeff00112233"
#define SONG_B "ffeeddccbbaa99887766554433221100ffeeddcc"

#define CHECK(ok, ...) do { \
    if (!(ok)) { fprintf(stderr, "FAIL line %d: %s: ", __LINE__, #ok); fprintf(stderr, __VA_ARGS__); fputc('\n', stderr); exit(1); } \
} while (0)

/* QThread::currentThread: the object of the thread that runs. The C++ ABI has the type in front of the virtual functions. */
static const char *type_[2] = {NULL, "N14AudioStreaming6ThreadE"}, *other_[2] = {NULL, "11QThreadPool"};
static void *table[3] = {type_, NULL, NULL}, *other_table[3] = {other_, NULL, NULL}, *no_types[3];
static void **a_job[1] = {other_table + 1};
static __thread void *qthread;
static void *current(void) { return qthread ? qthread : a_job; }

static struct pal_page *writer; /* the page as stream-sync has it: writable */

static unsigned char at_place(size_t i) { return (unsigned char)(1 + (i * 2654435761u >> 24) % 255); } /* never 0 */

static void sleep_ms(int ms) {
    const struct timespec t = {ms / 1000, ms % 1000 * 1000000L};
    nanosleep(&t, NULL);
}

static double seconds(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (double)t.tv_sec + (double)t.tv_nsec / 1e9;
}

/* A file of the whole length, of which nothing is there yet, under a name of Engine's, in place i of the page. */
static int comes(int i, const char *letters, size_t size, char path[256]) {
    snprintf(path, 256, DOWN "%s.mp3", letters);
    const int fd = (int)syscall(SYS_openat, AT_FDCWD, path, O_RDWR | O_CREAT | O_EXCL, 0644);
    CHECK(fd >= 0 && !ftruncate(fd, (off_t)size), "%s: %s", path, strerror(errno));
    struct stat s;
    CHECK(!fstat(fd, &s), "fstat");
    struct pal_song *song = &writer->song[i];
    __atomic_add_fetch(&song->turn, 1, __ATOMIC_ACQ_REL);
    song->dev = (uint64_t)s.st_dev;
    song->ino = (uint64_t)s.st_ino;
    song->size = song->tail = size;
    song->frame = 4;
    song->sound = 0;
    __atomic_store_n(&song->here, 0, __ATOMIC_RELEASE);
    memcpy(song->name, letters, PAL_NAME);
    __atomic_store_n(&writer->beat, pal_now(), __ATOMIC_RELEASE);
    __atomic_store_n(&song->state, PAL_COMES, __ATOMIC_RELEASE);
    __atomic_add_fetch(&writer->busy, 1, __ATOMIC_ACQ_REL);
    return fd;
}

static void grows(int i, int fd, size_t from, size_t to) {
    unsigned char b[4096];
    for (size_t at = from; at < to;) {
        const size_t n = to - at < sizeof b ? to - at : sizeof b;
        for (size_t k = 0; k < n; k++) b[k] = at_place(at + k);
        CHECK(pwrite(fd, b, n, (off_t)at) == (ssize_t)n, "pwrite");
        at += n;
    }
    __atomic_store_n(&writer->song[i].here, to, __ATOMIC_RELEASE);
    __atomic_store_n(&writer->beat, pal_now(), __ATOMIC_RELEASE);
}

static void ends(int i, uint32_t state) {
    __atomic_store_n(&writer->song[i].state, state, __ATOMIC_RELEASE);
    if (state != PAL_BROKEN) __atomic_sub_fetch(&writer->busy, 1, __ATOMIC_ACQ_REL);
}

struct line { int i, fd; size_t size; };
static void *slow_line(void *arg) {
    const struct line *l = arg;
    for (size_t at = 0; at < l->size;) {
        const size_t to = at + 20000 < l->size ? at + 20000 : l->size;
        sleep_ms(4);
        grows(l->i, l->fd, at, to);
        at = to;
    }
    ends(l->i, PAL_WHOLE);
    return NULL;
}

/* A reader that is faster than the line gets every byte as it is, and none that is not there yet; from the start, and from the last part. */
static void test_a_read_waits(void) {
    char path[256];
    enum { SIZE = 1000003 };
    struct line l = {0, comes(0, SONG_A, SIZE, path), SIZE};
    pthread_t t;
    CHECK(!pthread_create(&t, NULL, slow_line, &l), "thread");
    const int end = open(path, O_RDONLY | O_CLOEXEC), start = open(path, O_RDONLY | O_CLOEXEC);
    CHECK(start >= 0 && end >= 0, "open");
    static unsigned char b[65536];
    size_t at = 0;
    for (ssize_t n; (n = read(start, b, sizeof b)) > 0; at += (size_t)n)
        for (ssize_t k = 0; k < n; k++) CHECK(b[k] == at_place(at + (size_t)k), "byte %zu is %d", at + (size_t)k, b[k]);
    CHECK(at == SIZE, "%zu bytes", at);
    CHECK(lseek64(end, SIZE - 100, SEEK_SET) == SIZE - 100 && read(end, b, sizeof b) == 100 && b[99] == at_place(SIZE - 1), "the end");
    CHECK(read(end, b, sizeof b) == 0, "behind the end");
    pthread_join(t, NULL);
    close(start); close(end); close(l.fd);
    unlink(path);
    puts("a read waits for what is not here: PASS");
}

/* The end is asked for first (a jump far ahead): it waits until that part is here, and says so then, not earlier. */
static void test_a_jump_waits(void) {
    char path[256];
    const int fd = comes(1, SONG_A, 300000, path), deck = open(path, O_RDONLY | O_CLOEXEC);
    struct line l = {1, fd, 300000};
    pthread_t t;
    lseek64(deck, 299990, SEEK_SET);
    const double from = seconds();
    CHECK(!pthread_create(&t, NULL, slow_line, &l), "thread");
    unsigned char b[64];
    CHECK(read(deck, b, sizeof b) == 10 && b[9] == at_place(299999), "the last ten bytes");
    CHECK(seconds() - from > 0.05, "it was there after %.3f s", seconds() - from);
    pthread_join(t, NULL);
    close(deck); close(fd);
    unlink(path);
    puts("a jump ahead waits: PASS");
}

/* The part behind the sound is there at once: whoever looks for tags at a file's end does not wait for the song. The sound's last piece does not
   wait for that part either. */
static void test_the_end_is_there(void) {
    char path[256];
    const int fd = comes(2, SONG_A, 104000, path), job = open(path, O_RDONLY | O_CLOEXEC);
    writer->song[2].tail = 100000;
    unsigned char b[8192];
    const double from = seconds();
    CHECK(lseek64(job, -128, SEEK_END) == 103872 && read(job, b, sizeof b) == 128, "the last 128 bytes");
    CHECK(lseek64(job, 100000, SEEK_SET) == 100000 && read(job, b, sizeof b) == 4000, "all of the end");
    CHECK(seconds() - from < 0.2, "the end took %.3f s", seconds() - from);
    pthread_t t;
    struct line l = {2, fd, 100000};
    lseek64(job, 99990, SEEK_SET);
    CHECK(!pthread_create(&t, NULL, slow_line, &l), "thread");
    CHECK(read(job, b, sizeof b) == 4010 && b[0] == at_place(99990) && b[9] == at_place(99999), "the sound's end");
    pthread_join(t, NULL);
    close(job); close(fd);
    unlink(path);
    puts("the end of the file is there at once: PASS");
}

/* Who waits without an end: everybody but the decks' Streamers. None of them says that a deck waits. */
static void *asks(void *name) {
    char path[256];
    prctl(PR_SET_NAME, name);
    snprintf(path, sizeof path, DOWN "%s.mp3", SONG_A);
    const int fd = open(path, O_RDONLY | O_CLOEXEC);
    unsigned char b[10];
    CHECK(read(fd, b, sizeof b) == 10 && b[0] == at_place(0) && b[9] == at_place(9), "%s got silence", (const char *)name);
    close(fd);
    return NULL;
}
static void test_who_waits(void) {
    static char names[2][16] = {"J:ReadingTrack", "Streamer9"}; /* a name says nothing */
    char path[256];
    const int fd = comes(7, SONG_A, 1000, path);
    writer->song[7].waited = 0;
    pthread_t t[2];
    for (int k = 0; k < 2; k++) CHECK(!pthread_create(&t[k], NULL, asks, names[k]), "thread");
    sleep_ms(1200);
    CHECK(!writer->song[7].waited, "the deck does not wait");
    grows(7, fd, 0, 1000);
    for (int k = 0; k < 2; k++) pthread_join(t[k], NULL);
    ends(7, PAL_FREE);
    close(fd);
    unlink(path);
    puts("who waits as long as it takes: PASS");
}

/* ---- A deck's two Streamers, as Engine has them: a buffer with two QThreads and their semaphores, a lock, a store of regions. The threads do with
 * them what Engine's do (AudioStreamingBuffer's two functions and the store's in 5.4.0). */
enum { LEN = 1000, REGIONS = 9, SOUND = 228 }; /* a region is 1000 frames of 4 bytes */
struct semaphore { pthread_mutex_t lock; pthread_cond_t cond; int n; };
static struct deck {
    char *buffer, *store, *regions;
    struct semaphore sem[2];
    int fd[2], stop, loads[REGIONS];
    pthread_t thread[2];
} deck;

static int looks; /* how often a Streamer has woken up by itself */
static _Bool in_time(void *of, int n, int ms) { /* QSemaphore::tryAcquire; the semaphore in the buffer is only a place */
    if (ms > 0) __atomic_add_fetch(&looks, 1, __ATOMIC_RELAXED);
    struct semaphore *s = PAL_AT(of, 0, struct semaphore *);
    struct timespec until;
    clock_gettime(CLOCK_REALTIME, &until);
    until.tv_sec += ms < 0 ? 3600 : ms / 1000;
    until.tv_nsec += (ms < 0 ? 0 : ms % 1000) * 1000000L;
    if (until.tv_nsec >= 1000000000L) { until.tv_sec++; until.tv_nsec -= 1000000000L; }
    pthread_mutex_lock(&s->lock);
    while (s->n < n && pthread_cond_timedwait(&s->cond, &s->lock, &until) != ETIMEDOUT) { }
    const int got = s->n >= n;
    if (got) s->n -= n;
    pthread_mutex_unlock(&s->lock);
    return got;
}
static void release(int k) {
    pthread_mutex_lock(&deck.sem[k].lock);
    deck.sem[k].n++;
    pthread_cond_signal(&deck.sem[k].cond);
    pthread_mutex_unlock(&deck.sem[k].lock);
}
static char *region(int i) { return deck.regions + i * PAL_R_SIZE; }
static uint8_t *state_of(int i) { return (uint8_t *)region(i) + PAL_R_STATE; }
static int loaded(int i) { return __atomic_load_n((uint8_t *)region(i) + PAL_R_LOADED, __ATOMIC_ACQUIRE); }
static int32_t first_of(int i) { return __atomic_load_n((int32_t *)(region(i) + PAL_R_START), __ATOMIC_ACQUIRE); }
static float sample(size_t byte) { /* of the file; a whole region of the song is silent */
    return byte >= SOUND + 21000 * 4 && byte < SOUND + 22000 * 4 ? 0 : (float)at_place(byte) / 256;
}

/* Engine's load of one region: from its first byte on, with the reads of its size; then it counts as loaded. */
static void load(int k, int i) {
    static unsigned char file[2][LEN * 4];
    float *data = PAL_AT(region(i), PAL_R_DATA, float *);
    if (loaded(i)) return;
    CHECK(lseek64(deck.fd[k], SOUND + (off64_t)first_of(i) * 4, SEEK_SET) >= 0, "lseek");
    size_t had = 0;
    for (ssize_t n; had < sizeof file[k] && (n = read(deck.fd[k], file[k] + had, sizeof file[k] - had > 1500 ? 1500 : sizeof file[k] - had)) > 0;) had += (size_t)n;
    CHECK(had == sizeof file[k], "region %d: %zu bytes, %s", i, had, strerror(errno));
    for (int f = 0; f < LEN; f++)
        for (int c = 0; c < 2; c++) { /* every channel's sample stands for its first byte */
            const size_t at = SOUND + ((size_t)first_of(i) + (size_t)f) * 4 + (size_t)c * 2;
            data[c * LEN + f] = file[k][(size_t)f * 4 + (size_t)c * 2] ? sample(at) : 0;
        }
    __atomic_add_fetch(&deck.loads[i], 1, __ATOMIC_RELAXED);
    __atomic_store_n((uint8_t *)region(i) + PAL_R_LOADED, 1, __ATOMIC_RELEASE);
}
static int moves(int i, uint8_t from, uint8_t to) { return __atomic_compare_exchange_n(state_of(i), &from, to, 0, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE); }
static int playing = -1; /* the region that the deck plays */
static void *streamer(void *second) {
    const int k = second != NULL;
    char *const thread = deck.buffer + (k ? PAL_B_SECOND : PAL_B_FIRST), *const sem = thread + PAL_T_SEM;
    qthread = thread;
    for (;;) {
        if (!pal_me.looked) pal_look(sem, 1);
        if (pal_me.looked != 2 || !pal_sleep(sem, 1, in_time)) (void)in_time(sem, 1, -1);
        if (__atomic_load_n(&deck.stop, __ATOMIC_ACQUIRE)) return NULL;
        pthread_rwlock_rdlock((pthread_rwlock_t *)(deck.buffer + PAL_B_LOCK));
        if (k) {
            for (int i = 0; i < REGIONS; i++) if (first_of(i) >= 0 && moves(i, PAL_R_ASKED, PAL_R_LOADS)) { load(k, i); moves(i, PAL_R_LOADS, PAL_R_IDLE); }
        } else {
            const int now = __atomic_load_n(&playing, __ATOMIC_ACQUIRE);
            for (int i = now; i >= 0 && i < REGIONS && i < now + 2; i++)
                if (first_of(i) >= 0 && !loaded(i) && moves(i, PAL_R_IDLE, PAL_R_LOADS)) { load(k, i); moves(i, PAL_R_LOADS, PAL_R_IDLE); }
        }
        pthread_rwlock_unlock((pthread_rwlock_t *)(deck.buffer + PAL_B_LOCK));
    }
}
static void deck_new(const char *path, void **type) {
    memset(&deck, 0, sizeof deck);
    playing = -1;
    deck.buffer = calloc(1, 0x178);
    deck.store = calloc(1, 0x68);
    deck.regions = calloc(REGIONS, PAL_R_SIZE);
    pthread_rwlock_init((pthread_rwlock_t *)(deck.buffer + PAL_B_LOCK), NULL);
    PAL_AT(deck.buffer, PAL_B_STORE, char *) = deck.store;
    PAL_AT(deck.store, PAL_S_FROM, char *) = deck.regions;
    PAL_AT(deck.store, PAL_S_TO, char *) = deck.regions + REGIONS * PAL_R_SIZE;
    PAL_AT(deck.store, PAL_S_LEN, size_t) = LEN;
    for (int i = 0; i < REGIONS; i++) {
        PAL_AT(region(i), PAL_R_DATA, float *) = calloc(2 * LEN, sizeof(float));
        PAL_AT(region(i), PAL_R_LEN, size_t) = LEN;
        PAL_AT(region(i), PAL_R_CHANNELS, uint8_t) = 2;
        PAL_AT(region(i), PAL_R_START, int32_t) = -1;
    }
    for (int k = 0; k < 2; k++) {
        char *thread = deck.buffer + (k ? PAL_B_SECOND : PAL_B_FIRST);
        pthread_mutex_init(&deck.sem[k].lock, NULL);
        pthread_cond_init(&deck.sem[k].cond, NULL);
        PAL_AT(thread, 0, void **) = type + 1;
        PAL_AT(thread, PAL_T_SEM, struct semaphore *) = &deck.sem[k];
        CHECK((deck.fd[k] = open(path, O_RDONLY | O_CLOEXEC)) >= 0, "open");
    }
    for (int k = 0; k < 2; k++) CHECK(!pthread_create(&deck.thread[k], NULL, streamer, k ? &deck : NULL), "thread");
}
static void deck_stop(void) { /* like Engine: both threads have ended before anything is freed */
    __atomic_store_n(&deck.stop, 1, __ATOMIC_RELEASE);
    for (int k = 0; k < 2; k++) { release(k); pthread_join(deck.thread[k], NULL); close(deck.fd[k]); }
}
static void deck_free(void) {
    for (int i = 0; i < REGIONS; i++) free(PAL_AT(region(i), PAL_R_DATA, float *));
    free(deck.regions); free(deck.store); free(deck.buffer);
}
static void deck_gone(void) { deck_stop(); deck_free(); }
static void ask(int i, int32_t first) { /* a hot cue, or where a jump goes to */
    __atomic_store_n((uint8_t *)region(i) + PAL_R_LOADED, 0, __ATOMIC_RELEASE);
    __atomic_store_n((int32_t *)(region(i) + PAL_R_START), first, __ATOMIC_RELEASE);
    __atomic_store_n(state_of(i), PAL_R_ASKED, __ATOMIC_RELEASE);
    release(1);
}
static void play(int i, int32_t first) {
    for (int k = i; k < i + 2; k++) {
        if (first_of(k) == first + (k - i) * LEN) continue;
        __atomic_store_n((uint8_t *)region(k) + PAL_R_LOADED, 0, __ATOMIC_RELEASE);
        __atomic_store_n((int32_t *)(region(k) + PAL_R_START), first + (k - i) * LEN, __ATOMIC_RELEASE);
    }
    __atomic_store_n(&playing, i, __ATOMIC_RELEASE);
    PAL_AT(deck.buffer, PAL_B_PLAYS, char *) = region(i);
    release(0);
}
/* The frames of a region that are the song's own sound. */
static int sounds(int i) {
    const float *data = PAL_AT(region(i), PAL_R_DATA, float *);
    int n = 0;
    for (int f = 0; f < LEN; f++) n += data[f] == sample(SOUND + ((size_t)first_of(i) + (size_t)f) * 4);
    return loaded(i) ? n : -1;
}
static int within(int ms, int i, int want) {
    for (const double until = seconds() + ms / 1000.0; seconds() < until; sleep_ms(2)) {
        __atomic_store_n(&writer->beat, pal_now(), __ATOMIC_RELEASE);
        if (sounds(i) == want) return 1;
    }
    return 0;
}

static uint32_t known(void) { return __atomic_load_n(&writer->streamers, __ATOMIC_ACQUIRE); }

static void test_a_decks_streamers(void) {
    char path[256];
    writer->streamers = 0;
    enum { SIZE = SOUND + 40000 * 4 };
    const int fd = comes(7, SONG_A, SIZE, path);
    struct pal_song *song = &writer->song[7];
    song->sound = SOUND;
    song->waited = 0;
    grows(7, fd, 0, SOUND + 10990 * 4); /* ten regions are here, and the next one but for 10 samples */
    deck_new(path, table);

    /* Three hot cues far ahead, more than there are Streamers, then what is played: nothing holds it. */
    ask(0, 20000); ask(1, 25000); ask(2, 30000); ask(4, 21000); /* the last one is where the song itself is silent */
    play(5, 2000);
    CHECK(within(300, 5, LEN) && within(300, 6, LEN), "the deck does not play: %d", sounds(5));
    CHECK(!song->waited, "nothing has waited");
    ask(3, 0); /* a jump back */
    CHECK(within(300, 3, LEN), "a jump back finds no Streamer");
    ask(3, 10000); /* and one to where the last read of a region gets a part of what it asks for */
    CHECK(within(300, 3, 990), "%d", sounds(3));
    /* The cues are silent now, and nobody has kept that for the truth. */
    CHECK(sounds(0) == 0 && sounds(1) == 0 && sounds(2) == 0, "%d %d %d", sounds(0), sounds(1), sounds(2));
    /* The part of the first two comes. Nobody asks for them, and they have their sound. */
    grows(7, fd, SOUND + 10990 * 4, SOUND + 27000 * 4);
    CHECK(within(1000, 0, LEN) && within(1000, 1, LEN) && within(1000, 3, LEN), "a hot cue keeps its silence: %d %d %d", sounds(0), sounds(1), sounds(3));
    CHECK(sounds(2) == 0, "too early");
    /* The song's own silence is not loaded for ever. */
    sleep_ms(200);
    const int before = deck.loads[4];
    sleep_ms(400);
    CHECK(before >= 2 && deck.loads[4] == before, "%d loads of a silent part, then %d", before, deck.loads[4]);

    /* The deck plays to the edge: the half that is here is heard, the other half when it is here. The screen says it. */
    play(7, 26000);
    CHECK(within(300, 7, LEN) && within(300, 8, 0), "%d %d", sounds(7), sounds(8));
    CHECK(!song->waited, "it plays what is here");
    play(7, 27000);
    CHECK(within(300, 8, 0), "%d", sounds(8));
    sleep_ms(200);
    CHECK(song->waited && !pal_past(song->waited, 200), "the deck plays silence, and nobody says so");
    grows(7, fd, SOUND + 27000 * 4, SOUND + 27600 * 4);
    sleep_ms(150);
    CHECK(sounds(7) <= 0, "a half is no whole");
    grows(7, fd, SOUND + 27600 * 4, SOUND + 28500 * 4);
    CHECK(within(1000, 7, LEN) && sounds(8) == 0, "the edge: %d %d", sounds(7), sounds(8));

    /* A region that somebody else has loaded by the time its part is here is not loaded once more. */
    ask(1, 35000);
    CHECK(within(300, 1, 0), "%d", sounds(1));
    sleep_ms(3 * PAL_LOOK_MS);
    const int once = deck.loads[1];
    for (int f = 0; f < LEN; f++) for (int c = 0; c < 2; c++) PAL_AT(region(1), PAL_R_DATA, float *)[c * LEN + f] = sample(SOUND + (35000 + (size_t)f) * 4 + (size_t)c * 2);

    grows(7, fd, SOUND + 28500 * 4, SIZE);
    ends(7, PAL_WHOLE);
    CHECK(within(1000, 2, LEN) && within(1000, 8, LEN), "the rest: %d %d", sounds(2), sounds(8));
    sleep_ms(3 * PAL_LOOK_MS);
    CHECK(deck.loads[1] == once && sounds(1) == LEN, "loaded again: %d, then %d", once, deck.loads[1]);
    int loads = 0, later = 0;
    for (int i = 0; i < REGIONS; i++) loads += deck.loads[i];
    const int looked = __atomic_load_n(&looks, __ATOMIC_RELAXED);
    sleep_ms(400);
    for (int i = 0; i < REGIONS; i++) later += deck.loads[i];
    CHECK(loads == later && looked == __atomic_load_n(&looks, __ATOMIC_RELAXED), "the Streamers do not come to rest: %d, %d; %d looks, then %d", loads, later, looked, looks);
    deck_gone();
    __atomic_store_n(&song->state, PAL_FREE, __ATOMIC_RELEASE);
    close(fd);
    unlink(path);
    CHECK(known() == 2, "%u Streamers", known());
    puts("a deck's two Streamers: PASS");
}

/* While the deck has silence from one song, another one takes its place in the page, and the deck another file: nothing of the old one is waited for. */
static void test_a_song_that_goes(void) {
    char path[256];
    enum { SIZE = SOUND + 40000 * 4 };
    const int fd = comes(7, SONG_A, SIZE, path);
    writer->song[7].sound = SOUND;
    grows(7, fd, 0, SOUND + 5000 * 4);
    deck_new(path, table);
    ask(0, 20000);
    CHECK(within(300, 0, 0), "%d", sounds(0));
    ends(7, PAL_FREE);
    __atomic_add_fetch(&writer->song[7].turn, 1, __ATOMIC_ACQ_REL);
    sleep_ms(200);
    CHECK(deck.loads[0] == 1, "%d loads", deck.loads[0]);
    ask(1, 1000);
    CHECK(within(300, 1, LEN), "the Streamer sleeps");
    deck_gone();
    close(fd);
    unlink(path);

    /* Another song on the deck while the first one goes on coming in: its own silence, at the same place, is not the first one's. */
    for (int way = 0; way < 2; way++) { /* Engine has another source; or the same address again, and another file */
        const int first = comes(7, SONG_A, SIZE, path);
        writer->song[7].sound = SOUND;
        grows(7, first, 0, SOUND + 5000 * 4);
        deck_new(path, table);
        ask(0, 21000);
        CHECK(within(300, 0, LEN) && deck.loads[0] == 1, "%d", sounds(0)); /* silent, like the song there */
        const int other = open(DOWN "other", O_RDWR | O_CREAT | O_TRUNC, 0644);
        CHECK(other >= 0 && !ftruncate(other, SIZE), "another file");
        pthread_rwlock_wrlock((pthread_rwlock_t *)(deck.buffer + PAL_B_LOCK));
        if (!way) PAL_AT(deck.store, PAL_S_SOURCE, void *) = &deck;
        CHECK(dup2(other, deck.fd[1]) >= 0, "dup2");
        pthread_rwlock_unlock((pthread_rwlock_t *)(deck.buffer + PAL_B_LOCK));
        ask(0, 21000); /* silent in the other song */
        sleep_ms(100);
        const int had = deck.loads[0];
        grows(7, first, SOUND + 5000 * 4, SOUND + 30000 * 4);
        sleep_ms(200);
        CHECK(had == 2 && deck.loads[0] == had, "the other song is loaded again: %d, %d", had, deck.loads[0]);
        ends(7, PAL_FREE);
        deck_gone();
        close(first); close(other);
        unlink(path); unlink(DOWN "other");
    }
    puts("a song that goes: PASS");
}

/* Every way on which a deck's reader stays unknown: it never waits, and says so, so that stream-sync gives whole songs. A job waits all the same. */
struct reader { char *object; int sleeps_at, in_time; ssize_t got; int err; double took; int told; };
static void *reads(void *arg) {
    struct reader *r = arg;
    char path[256];
    unsigned char b[1000];
    qthread = r->object;
    for (int i = 0; i < 100 && r->sleeps_at >= 0 && !pal_me.looked; i++) pal_look(r->object + r->sleeps_at, r->in_time);
    r->told = (int32_t)known() < 0;
    snprintf(path, sizeof path, DOWN "%s.mp3", SONG_A);
    const int fd = open(path, O_RDONLY | O_CLOEXEC);
    for (int part = 0; part < 2; part++) { /* a piece of which the beginning is here, and one that is missing */
        const double from = seconds();
        errno = 0;
        r->got = read(fd, b, sizeof b);
        r->err = errno;
        r->took = seconds() - from;
        if (!part && r->got != 700 && r->got != -1) r->took = 99;
        if (r->got == -1 || r->took > 0.5) break;
    }
    close(fd);
    return NULL;
}
static void test_streamers_that_are_not_known(void) {
    char path[256], *from;
    size_t len;
    const int fd = comes(7, SONG_A, 100000, path);
    pthread_t t;
    grows(7, fd, 0, 700);
    deck_new(path, table); /* for its shape */
    deck_stop();
    CHECK(pal_regions(deck.buffer, &from, &len) == REGIONS && len == LEN, "the store");
    PAL_AT(region(3), PAL_R_LEN, size_t) = LEN + 1;
    CHECK(!pal_regions(deck.buffer, &from, &len), "regions of two lengths");
    PAL_AT(region(3), PAL_R_LEN, size_t) = LEN;
    PAL_AT(deck.store, PAL_S_TO, char *) -= 1;
    CHECK(!pal_regions(deck.buffer, &from, &len), "an odd number of bytes");
    PAL_AT(deck.store, PAL_S_TO, char *) += 1;

    char *const first = deck.buffer + PAL_B_FIRST;
    static void **nameless[1] = {no_types + 1};
    const struct { const char *what; struct reader r; int blind; /* > 0: its class cannot be told */ } ways[] = {
        {"it reads before it has slept once", {first, -1, 1, 0, 0, 0, 0}, 0},
        {"it sleeps at another semaphore", {first, PAL_T_SEM + 64, 1, 0, 0, 0, 0}, 0},
        {"it cannot sleep for a time", {first, PAL_T_SEM, 0, 0, 0, 0, 0}, 0},
        {"its buffer has another shape", {first, PAL_T_SEM, 1, 0, 0, 0, 0}, -1},
        {"a class without a type", {(char *)nameless, PAL_T_SEM, 1, 0, 0, 0, 0}, 1},
        {"no currentThread", {first, PAL_T_SEM, 1, 0, 0, 0, 0}, 2},
    };
    for (size_t i = 0; i < sizeof ways / sizeof *ways; i++) {
        struct reader r = ways[i].r;
        writer->streamers = 2;
        if (ways[i].blind == 2) pal_thread = NULL;
        if (ways[i].blind < 0) PAL_AT(deck.store, PAL_S_TO, char *) -= 1;
        CHECK(!pthread_create(&t, NULL, reads, &r), "thread");
        for (int k = 0; k < 20; k++) { sleep_ms(20); __atomic_store_n(&writer->beat, pal_now(), __ATOMIC_RELEASE); }
        __atomic_store_n(&writer->song[7].here, 100000, __ATOMIC_RELEASE); /* one that waits comes back now */
        pthread_join(t, NULL);
        __atomic_store_n(&writer->song[7].here, 700, __ATOMIC_RELEASE);
        pal_thread = current;
        if (ways[i].blind < 0) PAL_AT(deck.store, PAL_S_TO, char *) += 1;
        const int early = r.object == first && ways[i].blind < 1 && r.sleeps_at == PAL_T_SEM;
        CHECK(r.told == early, "%s: songs come in until it reads", ways[i].what); /* at its own semaphore there is no doubt left */
        CHECK(r.took < 0.2, "%s: it waits, %.3f s", ways[i].what, r.took);
        if (ways[i].blind > 0) CHECK(r.got == -1 && r.err == EIO, "%s: %zd bytes, %s", ways[i].what, r.got, strerror(r.err)); /* a job would save silence */
        else CHECK(r.got == 1000, "%s: %zd bytes, %s", ways[i].what, r.got, strerror(r.err));
        CHECK((int32_t)known() < 0, "%s: more songs come in", ways[i].what);
    }
    __atomic_add_fetch(&writer->streamers, 1, __ATOMIC_ACQ_REL); /* another one is recognised after that */
    CHECK((int32_t)known() < 0, "forgotten");
    writer->streamers = 0;
    deck_free();

    /* Threads of another class are jobs for the hook. Then it has met no Streamer, and that is what the page says. */
    deck_new(path, other_table);
    sleep_ms(50);
    deck_gone();
    CHECK(!known(), "%u Streamers in an Engine that has none", known());
    ends(7, PAL_FREE);
    close(fd);
    unlink(path);
    puts("Streamers that are not known: PASS");
}

/* A song that broke off: what is here is read, the rest is an error at once, and no silence. */
static void test_a_song_that_breaks_off(void) {
    char path[256];
    const int fd = comes(2, SONG_A, 100000, path), deck = open(path, O_RDONLY | O_CLOEXEC);
    static unsigned char b[60000];
    grows(2, fd, 0, 50000);
    ends(2, PAL_BROKEN);
    CHECK(read(deck, b, 50000) == 50000 && b[49999] == at_place(49999), "the part that is here");
    const double from = seconds();
    errno = 0;
    CHECK(read(deck, b, 1000) == -1 && errno == EIO && seconds() - from < 0.1, "%s after %.3f s", strerror(errno), seconds() - from);
    __atomic_store_n(&writer->song[2].state, PAL_FREE, __ATOMIC_RELEASE);
    __atomic_sub_fetch(&writer->busy, 1, __ATOMIC_ACQ_REL);
    close(deck); close(fd);
    unlink(path);
    puts("a song that breaks off: PASS");
}

/* stream-sync is gone (nobody says that it is there): a reader does not wait for ever. While it says so, a line that stands still is waited for. */
static void *stands_still(void *arg) {
    for (int k = 0; k < 30; k++) {
        __atomic_store_n(&writer->beat, pal_now(), __ATOMIC_RELEASE);
        sleep_ms(30);
    }
    return arg;
}
static void test_a_service_that_is_gone(void) {
    char path[256];
    const int fd = comes(3, SONG_A, 100000, path), deck = open(path, O_RDONLY | O_CLOEXEC);
    unsigned char b[100];
    pthread_t t;
    CHECK(!pthread_create(&t, NULL, stands_still, NULL), "thread");
    const double from = seconds();
    errno = 0;
    CHECK(read(deck, b, sizeof b) == -1 && errno == EIO, "%s", strerror(errno));
    const double took = seconds() - from;
    CHECK(took > 0.85 + 1.3 && took < 10, "after %.3f s", took);
    pthread_join(t, NULL);
    ends(3, PAL_FREE);
    close(deck); close(fd);
    unlink(path);
    puts("a service that is gone, a line that stands still: PASS");
}

/* The service writes the time a moment after a reader has read the clock: that is no service that has been gone for weeks. */
static void test_a_time_that_is_ahead(void) {
    char path[256];
    const int fd = comes(3, SONG_A, 100000, path);
    __atomic_store_n(&writer->beat, pal_now() + 300, __ATOMIC_RELEASE);
    CHECK(!pal_past(pal_now() + 300, 0) && !pal_past(pal_now() + 300, 15000) && pal_past(pal_now() - 10, 10) && !pal_past(pal_now() - 10, 500), "a time");
    pthread_t t;
    static char name[16] = "J:ReadingTrack";
    CHECK(!pthread_create(&t, NULL, asks, name), "thread");
    sleep_ms(100);
    grows(3, fd, 0, 1000);
    pthread_join(t, NULL); /* asks says it when the read is broken off */
    ends(3, PAL_FREE);
    close(fd);
    unlink(path);
    puts("a time that is a moment ahead: PASS");
}

/* While a song comes in, every other read goes its way. */
static void test_other_files(void) {
    char path[256];
    const int fd = comes(4, SONG_A, 100000, path);
    int p[2];
    unsigned char b[16];
    CHECK(!pipe(p) && write(p[1], "abc", 3) == 3 && read(p[0], b, sizeof b) == 3 && !memcmp(b, "abc", 3), "a pipe");
    const int other = open(DOWN "other", O_RDWR | O_CREAT | O_TRUNC, 0644);
    CHECK(other >= 0 && write(other, "defg", 4) == 4 && lseek(other, 0, SEEK_SET) == 0 && read(other, b, sizeof b) == 4, "another file");
    errno = 0;
    CHECK(read(-1, b, 1) == -1 && errno == EBADF, "no file: %s", strerror(errno));
    CHECK(read(fd, b, 0) == 0, "nothing");
    close(p[0]); close(p[1]); close(other); close(fd);
    ends(4, PAL_FREE);
    unlink(DOWN "other");
    unlink(path);
    puts("other files: PASS");
}

/* No copy of a song that comes in: the thread that has just opened it is told that there is no room, once. */
static void test_no_copy(void) {
    char path[256], known[256];
    const int fd = comes(5, SONG_A, 100000, path);
    snprintf(known, sizeof known, DOWN "%s.mp3", SONG_B);
    close((int)syscall(SYS_openat, AT_FDCWD, known, O_WRONLY | O_CREAT, 0644));
    struct statvfs64 s;
    CHECK(!statvfs64(SC_DP_TEMP_DIR, &s) && s.f_bavail > 0, "room");
    close(open(path, O_RDONLY | O_CLOEXEC));
    CHECK(!statvfs64("/tmp", &s) && s.f_bavail > 0, "another place");
    CHECK(!statvfs64(SC_DP_TEMP_DIR, &s) && s.f_bavail == 0, "a coming song: %llu", (unsigned long long)s.f_bavail);
    CHECK(!statvfs64(SC_DP_TEMP_DIR, &s) && s.f_bavail > 0, "and once only");
    struct statvfs narrow;
    close(open(path, O_RDONLY | O_CLOEXEC));
    CHECK(!statvfs(SC_DP_TEMP_DIR, &narrow) && narrow.f_bavail == 0, "the other call");
    close(open(path, O_RDONLY | O_CLOEXEC));
    close(open(known, O_RDONLY | O_CLOEXEC));
    CHECK(!statvfs64(SC_DP_TEMP_DIR, &s) && s.f_bavail > 0, "a song that is whole is copied as always");
    close(fd);
    ends(5, PAL_WHOLE);
    close(open(path, O_RDONLY | O_CLOEXEC));
    CHECK(!statvfs64(SC_DP_TEMP_DIR, &s) && s.f_bavail > 0, "this one too, now");
    unlink(path);
    unlink(known);
    puts("no copy: PASS");
}

/* Engine downloads a song anew that another deck still plays: that deck keeps its file. */
static void test_a_download_of_its_own(void) {
    char path[256], check[sizeof path + 8];
    snprintf(path, sizeof path, DOWN "%s.flac", SONG_B);
    snprintf(check, sizeof check, "%s.check", path);
    int fd = open(path, O_WRONLY | O_CREAT | O_TRUNC, 0644);
    CHECK(fd >= 0 && write(fd, "the first", 9) == 9, "download");
    close(fd);
    fd = open(check, O_WRONLY | O_CREAT | O_TRUNC, 0644);
    CHECK(fd >= 0 && write(fd, "x", 1) == 1, "check");
    close(fd);
    struct stat before, after;
    CHECK(!fstatat(AT_FDCWD, check, &before, 0), "stat");
    const int deck = open(path, O_RDONLY | O_CLOEXEC);
    fd = open(path, O_WRONLY | O_CREAT | O_TRUNC, 0644);
    CHECK(fd >= 0 && write(fd, "again", 5) == 5, "again");
    close(fd);
    char b[32] = {0};
    CHECK(read(deck, b, sizeof b) == 9 && !strcmp(b, "the first"), "the deck reads '%s'", b);
    close(deck);
    fd = open(path, O_RDONLY | O_CLOEXEC);
    memset(b, 0, sizeof b);
    CHECK(read(fd, b, sizeof b) == 5 && !strcmp(b, "again"), "the new one is '%s'", b);
    close(fd);
    close(open(check, O_WRONLY | O_CREAT | O_TRUNC, 0644));
    CHECK(!fstatat(AT_FDCWD, check, &after, 0) && before.st_ino == after.st_ino && after.st_size == 0, "another file of Engine's is emptied as it is");
    unlink(path);
    unlink(check);
    puts("a download of its own: PASS");
}

static void file(const char *name, const void *b, size_t n) {
    char path[256];
    snprintf(path, sizeof path, DOWN "%s", name);
    const int fd = (int)syscall(SYS_openat, AT_FDCWD, path, O_WRONLY | O_CREAT | O_TRUNC, 0644);
    CHECK(fd >= 0 && write(fd, b, n) == (ssize_t)n, "%s", path);
    close(fd);
}
static int there(const char *name) {
    char path[256];
    snprintf(path, sizeof path, DOWN "%s", name);
    return syscall(SYS_faccessat, AT_FDCWD, path, F_OK) == 0;
}

/* Engine starts: a new page, and what a power cut has left of such songs is gone. Whole downloads stay. */
static void test_the_start(void) {
    unsigned char ours[76] = "RIFF....WAVEfmt ................";
    memcpy(ours + 36, "enxs", 4);
    file(SONG_A ".mp3", ours, sizeof ours);
    file(SONG_B ".flac", "fLaC and more than forty bytes, so that it is looked at", 54);
    file(".enginex-0123456789abcdef.coming", "x", 1);
    file("short", "x", 1);
    struct pal_page *old = pal_page;
    CHECK(pal_make() && pal_page != old, "no page");
    CHECK(!there(SONG_A ".mp3") && !there(".enginex-0123456789abcdef.coming"), "a half song is left");
    CHECK(there(SONG_B ".flac") && there("short"), "too much is gone");
    CHECK(pal_page->magic == PAL_MAGIC && pal_page->engine == (uint32_t)getpid() && !pal_page->busy, "the page");
    struct stat s;
    CHECK(!stat(pal_path, &s) && s.st_size == 2048 && (s.st_mode & 0777) == 0600, "its file: %lld", (long long)s.st_size);
    unlink(DOWN SONG_B ".flac");
    unlink(DOWN "short");
    puts("the start: PASS");
}

/* OfflineAnalyzer is a program of its own that opens the song by its name: the same page, the same wait. */
static void test_another_program(void) {
    char path[256];
    struct line l = {0, comes(0, SONG_A, 200000, path), 200000};
    const pid_t child = fork();
    if (!child) {
        pal_page = NULL;
        pal_mine = 0;
        pal_thread = NULL; /* there is no Qt */
        hook_test_engine = 0;
        if (!pal_join()) _exit(2);
        const int fd = open(path, O_RDONLY | O_CLOEXEC);
        static unsigned char b[4096];
        size_t at = 0;
        for (ssize_t n; (n = read(fd, b, sizeof b)) > 0; at += (size_t)n)
            for (ssize_t k = 0; k < n; k++)
                if (b[k] != at_place(at + (size_t)k)) _exit(3);
        _exit(at == 200000 ? 0 : 4);
    }
    pthread_t t;
    CHECK(!pthread_create(&t, NULL, slow_line, &l), "thread");
    int status = -1;
    CHECK(waitpid(child, &status, 0) == child && !status, "the other program ended with %d", WEXITSTATUS(status));
    pthread_join(t, NULL);
    close(l.fd);
    unlink(path);
    puts("another program: PASS");
}

static void test_the_layout(void) {
    CHECK(offsetof(struct pal_page, song) == 128 && offsetof(struct pal_page, busy) == 8 && offsetof(struct pal_page, beat) == 12 &&
          offsetof(struct pal_page, streamers) == 16, "the head");
    CHECK(offsetof(struct pal_song, turn) == 4 && offsetof(struct pal_song, dev) == 8 && offsetof(struct pal_song, ino) == 16 &&
          offsetof(struct pal_song, size) == 24 && offsetof(struct pal_song, here) == 32 && offsetof(struct pal_song, name) == 40 && offsetof(struct pal_song, waited) == 80 &&
          offsetof(struct pal_song, frame) == 84 && offsetof(struct pal_song, tail) == 88 && offsetof(struct pal_song, sound) == 96, "a song");
    CHECK(pal_download(DOWN SONG_A ".mp3") && !pal_download(DOWN "x.mp3") && !pal_download("/data/x") && !pal_download(NULL) && !pal_download(DOWN SONG_A), "names");
    puts("the layout: PASS");
}

/* No page (the feature is off, another program): nothing here has any effect. */
static void test_without_a_page(void) {
    struct pal_page *p = pal_page;
    char path[256];
    const int fd = comes(6, SONG_A, 1000, path);
    pal_page = NULL;
    unsigned char b[10];
    CHECK(read(fd, b, sizeof b) == 10 && !b[0], "read");
    struct stat before, after;
    CHECK(!fstat(fd, &before), "fstat");
    close(open(path, O_WRONLY | O_CREAT | O_TRUNC, 0644));
    CHECK(!fstat(fd, &after) && after.st_size == 0 && after.st_nlink == 1, "emptied as always");
    pal_page = p;
    ends(6, PAL_FREE);
    close(fd);
    unlink(path);
    puts("without a page: PASS");
}

int main(void) {
    alarm(120);
    mkdir(ROOT, 0700);
    mkdir(ROOT "/downloads", 0700);
    mkdir(DOWN, 0700);
    mkdir(SC_DP_TEMP_DIR, 0700);
    pal_dir = DOWN;
    pal_path = ROOT "/page";
    unlink(DOWN SONG_A ".mp3");
    pal_thread = current;
    CHECK(pal_make(), "no page: %s", strerror(errno));
    test_the_start();
    const int fd = (int)syscall(SYS_openat, AT_FDCWD, pal_path, O_RDWR);
    writer = mmap(NULL, sizeof *writer, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    CHECK(writer != MAP_FAILED, "the page");
    close(fd);
    test_the_layout();
    test_a_read_waits();
    test_a_jump_waits();
    test_the_end_is_there();
    test_who_waits();
    test_a_decks_streamers();
    test_a_song_that_goes();
    test_streamers_that_are_not_known();
    test_a_song_that_breaks_off();
    test_a_service_that_is_gone();
    test_a_time_that_is_ahead();
    test_other_files();
    test_no_copy();
    test_a_download_of_its_own();
    test_another_program();
    test_without_a_page();
    CHECK(!writer->busy, "busy %u", writer->busy);
    unlink(pal_path);
    return 0;
}
