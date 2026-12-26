// The job that saves a song's tempo waits for the ones that save the song and its cover (#584): track_turns.h and install_track_turns.
// Native (AArch64) and armhf, from the repository root:
//   gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_track_turns.c -ldl -lpthread -lm -o out/test_track_turns
//   arm-linux-gnueabihf-gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_track_turns.c -ldl -lpthread -lm -o out/test_track_turns32
#define ENGINE_UI_HOOK_TEST
#define SC_SAVE_LIMIT_NS 300000000ull // 0.3 s in here
int hook_test_engine = 1;
#include "engine_ui_hook.c"
#include <assert.h>

// ---- Engine's side: a library with one song, and the two jobs as Engine has them -------------------------------------------

struct row {
    double bpm;
    int analysed, key, cover;
};
static struct row library;
static pthread_mutex_t db = PTHREAD_MUTEX_INITIALIZER; // SQLite: one statement at a time, not one job at a time

static struct row row_read(void) {
    pthread_mutex_lock(&db);
    struct row r = library;
    pthread_mutex_unlock(&db);
    return r;
}

static void row_write(struct row r) {
    pthread_mutex_lock(&db);
    library = r;
    pthread_mutex_unlock(&db);
}

static void ms(int n) { nanosleep(&(struct timespec){n / 1000, n % 1000 * 1000000L}, NULL); }

static int bpm_has_read, bpm_done, save_started, save_done, other_ran;
static int save_takes, bpm_takes; // ms between a job's start and its write

// Every job works on a copy of its own. After a write Engine tells the other copies of the song, and they take over what they have not
// changed themselves. Seen in the real Engine: a deck's copy that is told of the row from before the analysis keeps its mark and loses the
// key. For every song the tempo job runs twice: about half a second before the analysis ends, and again when the save has begun.
static struct row deck, *bpm_copy, *cover_copy;
static pthread_mutex_t copies = PTHREAD_MUTEX_INITIALIZER;

// UpdateTrackBPMJob: reads the row, puts the deck's tempo in, writes all of it back.
static void engine_bpm_job(void *job) {
    (void)job;
    struct row mine = row_read();
    pthread_mutex_lock(&copies);
    bpm_copy = &mine;
    pthread_mutex_unlock(&copies);
    __atomic_store_n(&bpm_has_read, 1, __ATOMIC_RELEASE);
    ms(bpm_takes);
    pthread_mutex_lock(&copies);
    bpm_copy = NULL;
    mine.bpm = 128;
    row_write(mine);
    deck.key = mine.key;
    if (cover_copy) *cover_copy = mine; // so a cover that is just being made is gone
    pthread_mutex_unlock(&copies);
    __atomic_store_n(&bpm_done, 1, __ATOMIC_RELEASE);
}

// ReimportTrackMetadataJob, for a song that is new to the drive: makes the small picture of its cover and writes the row with it.
static int cover_begun, cover_takes;
static void *cover_self, *cover_thread;
static void engine_cover_job(void *job, void *self, void *thread) {
    (void)job;
    cover_self = self, cover_thread = thread;
    pthread_mutex_lock(&copies);
    struct row mine = row_read();
    mine.cover = 5;
    cover_copy = &mine;
    pthread_mutex_unlock(&copies);
    __atomic_store_n(&cover_begun, 1, __ATOMIC_RELEASE);
    ms(cover_takes);
    pthread_mutex_lock(&copies);
    cover_copy = NULL;
    row_write(mine);
    if (bpm_copy) bpm_copy->cover = mine.cover;
    pthread_mutex_unlock(&copies);
}

// A Task keeps the function it is made of in the object; Engine's run of every Task calls that.
struct task {
    unsigned char before[128];
    void (*function)(void);
};

static void saving_track(void) {
    __atomic_store_n(&save_started, 1, __ATOMIC_RELEASE);
    ms(save_takes); // another job has the library locked just then
    pthread_mutex_lock(&copies);
    row_write(deck);
    if (bpm_copy) *bpm_copy = deck;
    pthread_mutex_unlock(&copies);
    __atomic_store_n(&save_done, 1, __ATOMIC_RELEASE);
}

static void loading_artwork(void) { __atomic_store_n(&other_ran, 1, __ATOMIC_RELEASE); }

static void engine_task(void *job) { ((struct task *)job)->function(); }

// ---- its two tables, on pages of their own --------------------------------------------------------------------------------

static union {
    uintptr_t slot[8];
    char pages[2][65536];
} tables __attribute__((aligned(65536)));
#define BPM_SLOT 3
#define TASK_SLOT (65536 / sizeof(uintptr_t) + 5)
#define COVER_SLOT 6

extern const char __executable_start[];
static struct engine_build fake;
static size_t page;

static uint32_t at(const void *p) { return (uint32_t)((uintptr_t)p - (uintptr_t)__executable_start); }

static void stock_tables(void) {
    assert(!mprotect(&tables, sizeof tables, PROT_READ | PROT_WRITE));
    ((uintptr_t *)&tables)[BPM_SLOT] = (uintptr_t)engine_bpm_job;
    ((uintptr_t *)&tables)[TASK_SLOT] = (uintptr_t)engine_task;
    ((uintptr_t *)&tables)[COVER_SLOT] = (uintptr_t)engine_cover_job;
    fake = (struct engine_build){.name = "test",
                                 .tt_bpm_slot = at((uintptr_t *)&tables + BPM_SLOT), .tt_bpm_fn = at((void *)engine_bpm_job),
                                 .tt_task_slot = at((uintptr_t *)&tables + TASK_SLOT), .tt_task_fn = at((void *)engine_task),
                                 .tt_save = {at((void *)saving_track)}, .tt_invoker = offsetof(struct task, function),
                                 .tt_cover_slot = at((uintptr_t *)&tables + COVER_SLOT), .tt_cover_fn = at((void *)engine_cover_job)};
    build = &fake;
}

static int bpm_replaced(void) { return ((uintptr_t *)&tables)[BPM_SLOT] != (uintptr_t)engine_bpm_job; }
static int cover_replaced(void) { return ((uintptr_t *)&tables)[COVER_SLOT] != (uintptr_t)engine_cover_job; }
static int task_replaced(void) { return ((uintptr_t *)&tables)[TASK_SLOT] != (uintptr_t)engine_task; }

// Engine starts a job through the table of its class.
static void *run_bpm(void *unused) {
    ((void (*)(void *))((uintptr_t *)&tables)[BPM_SLOT])(NULL);
    return unused;
}
static void *run_task(void *function) {
    struct task t = {.function = (void (*)(void))function};
    ((void (*)(void *))((uintptr_t *)&tables)[TASK_SLOT])(&t);
    return NULL;
}

static void *run_cover(void *unused) {
    ((void (*)(void *, void *, void *))((uintptr_t *)&tables)[COVER_SLOT])(NULL, &cover_self, &cover_thread);
    return unused;
}

// A new song: its cover is made, and its tempo is written `after` ms later (before 0: the tempo is first). Returns the row they leave.
static struct row new_song(int after) {
    row_write((struct row){.bpm = 0, .analysed = 0, .key = -1, .cover = 1});
    cover_begun = bpm_has_read = 0;
    pthread_t bpm, cover;
    if (after < 0) {
        assert(!pthread_create(&bpm, NULL, run_bpm, NULL));
        while (!__atomic_load_n(&bpm_has_read, __ATOMIC_ACQUIRE)) sched_yield();
        assert(!pthread_create(&cover, NULL, run_cover, NULL));
    } else {
        assert(!pthread_create(&cover, NULL, run_cover, NULL));
        if (after) {
            while (!__atomic_load_n(&cover_begun, __ATOMIC_ACQUIRE)) sched_yield();
            ms(after - 1);
        }
        assert(!pthread_create(&bpm, NULL, run_bpm, NULL));
    }
    pthread_join(bpm, NULL);
    pthread_join(cover, NULL);
    assert(cover_self == &cover_self && cover_thread == &cover_thread);
    return row_read();
}

// The analysis is over: the deck's copy has what it found, and the job that saves it starts.
static void start_save(pthread_t *save) {
    pthread_mutex_lock(&copies);
    deck = (struct row){.bpm = 128, .analysed = 1, .key = 7};
    pthread_mutex_unlock(&copies);
    assert(!pthread_create(save, NULL, run_task, (void *)saving_track));
}

// The two jobs of one analysed song: the second starts when the first is at it. Returns the row they leave.
static struct row analysed_song(int save_first) {
    row_write((struct row){.bpm = 0, .analysed = 0, .key = -1});
    deck = (struct row){.bpm = 128, .analysed = 0, .key = -1};
    bpm_has_read = bpm_done = save_started = save_done = 0;
    pthread_t bpm, save;
    if (save_first) {
        start_save(&save);
        while (!__atomic_load_n(&save_started, __ATOMIC_ACQUIRE)) sched_yield();
        assert(!pthread_create(&bpm, NULL, run_bpm, NULL));
    } else {
        assert(!pthread_create(&bpm, NULL, run_bpm, NULL));
        while (!__atomic_load_n(&bpm_has_read, __ATOMIC_ACQUIRE)) sched_yield();
        start_save(&save);
    }
    pthread_join(bpm, NULL);
    pthread_join(save, NULL);
    return row_read();
}

static void write_file(const char *path, const char *text) {
    FILE *f = fopen(path, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f));
}

int main(void) {
    const uintptr_t base = (uintptr_t)__executable_start;
    page = (size_t)sysconf(_SC_PAGESIZE);
    char conf[] = "/tmp/track-turns-XXXXXX";
    assert(mkstemp(conf) >= 0);
    hf_path = conf;
    hf_reload();

    // Engine alone: the tempo job reads the row while the save is held up, and tells the deck's copy of the old key before the save writes.
    // When it is half way as the save comes, its own copy is told, and nothing is lost.
    stock_tables();
    save_takes = 60, bpm_takes = 5;
    struct row left = analysed_song(1);
    assert(left.bpm == 128 && left.key == -1);
    save_takes = 5, bpm_takes = 60;
    left = analysed_song(0);
    assert(left.bpm == 128 && left.analysed && left.key == 7);

    // A cover that is being made while the tempo is written is lost (#584).
    cover_takes = 40, bpm_takes = 1;
    left = new_song(1);
    assert(left.bpm == 128 && left.cover == 1);
    left = new_song(20);
    assert(left.bpm == 128 && left.cover == 1);
    cover_takes = 1, bpm_takes = 40; // and one that is made between the tempo's look and its writing keeps: that job is told
    left = new_song(-1);
    assert(left.bpm == 128 && left.cover == 5);

    // An Engine without verified places, one with something else in either place, and the switched-off feature: nothing is changed.
    fake.tt_bpm_slot = 0;
    install_track_turns(base, page);
    assert(!bpm_replaced() && !task_replaced());
    stock_tables();
    fake.tt_task_fn += 8;
    install_track_turns(base, page);
    assert(!bpm_replaced() && !task_replaced());
    stock_tables();
    fake.tt_bpm_fn += 8;
    install_track_turns(base, page);
    assert(!bpm_replaced() && !task_replaced());
    stock_tables();
    write_file(conf, "sqlite-tuning\n");
    hf_reload();
    install_track_turns(base, page);
    assert(!bpm_replaced() && !task_replaced());
    write_file(conf, "");
    hf_reload();

    // With the hook the song keeps its analysis: a tempo job that comes later waits, one that is half way as the save begins is told by it.
    stock_tables();
    install_track_turns(base, page);
    assert(bpm_replaced() && task_replaced());
    for (int i = 0; i < 24; i++) {
        save_takes = i & 2 ? 40 : 1, bpm_takes = i & 4 ? 40 : 1;
        if (i & 1) save_takes = 1, bpm_takes = 60;
        left = analysed_song(!(i & 1));
        assert(left.bpm == 128 && left.analysed && left.key == 7);
        for (int k = 0; k < SC_SAVES; k++) assert(!tt_saves.began[k]);
        assert(!tt_saves.waiting);
    }

    // And its cover, whichever of the two begins first, or both at once.
    assert(cover_replaced());
    for (int i = 0; i < 60; i++) {
        static const int after[] = {-1, 0, 1, 5, 20};
        cover_takes = i & 1 ? 30 : 2, bpm_takes = i & 2 ? 20 : 0;
        left = new_song(after[i % 5]);
        assert(left.bpm == 128 && left.cover == 5);
        assert(!sc_save_busy(&tt_saves) && !sc_save_busy(&tt_tempos) && !tt_saves.waiting);
    }
    // A tempo job that never ends keeps no cover waiting for longer than the limit.
    uint64_t lost;
    const int hung = sc_save_begin(&tt_tempos, &lost);
    cover_takes = 0;
    uint64_t begun = sc_save_now();
    run_cover(NULL);
    begun = sc_save_now() - begun;
    assert(begun >= SC_TEMPO_LIMIT_NS && begun < SC_TEMPO_LIMIT_NS + 100000000u);
    // Three wait already, tempo jobs and cover jobs together: the next cover goes on at once, and a tempo that comes later still sees it.
    sc_save_end(&tt_tempos, hung, lost);
    assert(sc_save_begin(&tt_tempos, &lost) == hung);
    tt_saves.waiting = SC_SAVE_WAITING;
    uint64_t fourth, came = sc_save_now();
    const int its = sc_cover_begin(&tt_saves, &tt_tempos, &fourth);
    came = sc_save_now() - came;
    assert(came < SC_TEMPO_LIMIT_NS / 2 && tt_saves.waiting == SC_SAVE_WAITING);
    assert(its >= 0 && tt_saves.began[its] == fourth && sc_save_busy(&tt_saves));
    sc_save_end(&tt_saves, its, fourth);
    tt_saves.waiting = 0;
    sc_save_end(&tt_tempos, hung, lost);
    // An Engine whose cover job is not the one we know: only the save is waited for, as before.
    stock_tables();
    fake.tt_cover_fn += 8;
    install_track_turns(base, page);
    assert(bpm_replaced() && task_replaced() && !cover_replaced());

    // Only the tempo waits. While a save is stuck at its drive every other job goes on, another save too.
    save_takes = 0, bpm_takes = 0;
    uint64_t mine;
    const int stuck = sc_save_begin(&tt_saves, &mine);
    assert(stuck >= 0);
    save_done = 0;
    uint64_t start = sc_save_now();
    run_task((void *)loading_artwork);
    run_task((void *)saving_track);
    assert(other_ran && save_done && sc_save_now() - start < 50000000u);

    // Quick loads bring more and more tempo jobs: three wait, the next one goes on at once, so Engine's eight threads never all wait here.
    pthread_t crowd[SC_SAVE_WAITING];
    for (int i = 0; i < SC_SAVE_WAITING; i++) assert(!pthread_create(&crowd[i], NULL, run_bpm, NULL));
    while (__atomic_load_n(&tt_saves.waiting, __ATOMIC_ACQUIRE) < SC_SAVE_WAITING) ms(1);
    __atomic_store_n(&bpm_done, 0, __ATOMIC_RELEASE);
    start = sc_save_now();
    run_bpm(NULL);
    assert(__atomic_load_n(&bpm_done, __ATOMIC_ACQUIRE) && sc_save_now() - start < 50000000u);

    // A save that never ends (an exception went through) is waited for to the limit, no longer, and its late end frees nobody else's place.
    for (int i = 0; i < SC_SAVE_WAITING; i++) pthread_join(crowd[i], NULL);
    const uint64_t waited = sc_save_now() - mine;
    assert(waited >= SC_SAVE_LIMIT_NS && waited < 3000000000u && !tt_saves.waiting);
    start = sc_save_now();
    run_bpm(NULL);
    assert(sc_save_now() - start < 50000000u);
    uint64_t next;
    assert(sc_save_begin(&tt_saves, &next) == stuck);
    sc_save_end(&tt_saves, stuck, mine);
    assert(tt_saves.began[stuck] == next);
    sc_save_end(&tt_saves, stuck, next);
    assert(!tt_saves.began[stuck]);

    // More songs saved at a time than there are places: the next one is saved all the same.
    uint64_t each[SC_SAVES + 1];
    for (int i = 0; i < SC_SAVES; i++) assert(sc_save_begin(&tt_saves, &each[i]) == i);
    assert(sc_save_begin(&tt_saves, &each[SC_SAVES]) == -1);
    sc_save_end(&tt_saves, -1, each[SC_SAVES]);
    for (int i = 0; i < SC_SAVES; i++) sc_save_end(&tt_saves, i, each[i]);

    unlink(conf);
    puts("a song's tempo waits until the song and its cover are saved: PASS");
}
