#ifndef SC_WAVE_SHARE_H
#define SC_WAVE_SHARE_H

// Engine's own large waveform, for the players that show this one's decks. Engine has it two or three seconds after a load, long before its
// analysis of a new song is done, and nobody else can draw the same picture. When its job is through, the blocks go to a file that
// stream-sync hands on (pkg/webui/shadow_engine_wave.go): whole or not at all.
//
//   SC_WS_DIR/<number of the path>.wave      one song, the newest of its loads
//   SC_WS_DIR/<number of the path>-<n>.job   while a job works on it, so that nobody decodes the song a second time meanwhile
//   SC_WS_DIR/engine                         this Engine's process number: it shares its waveforms
//
// A .wave: "EXWAVE1\0", then 32-bit numbers (samples in a block, blocks in the song, blocks to one entry, entries, length of the path, blocks at
// the end that Engine never reached: the audio of an AAC file is a little shorter than its header says),
// two of 64 bits (size of the audio file and its time of change in ns, both 0 for a file that is not here), three floats (how loud each band's
// highest block is), the path, and the entries: three heights and three strengths of colour, a byte each. A .job: the process number, a line, the path.
//
// All of it runs on the thread of Engine's "Calculating track waveform" job, never on the sound's. Included once, by engine_ui_hook.c.

#ifndef SC_WS_DIR
#define SC_WS_DIR "/run/enginex/waves"
#endif
#define SC_WS_ENTRIES 160000        // the most a file holds (1 MB): 25 minutes, 8 in the RGB style. Longer songs get several blocks to an entry
#define SC_WS_FILES 6               // the newest songs are kept,
#define SC_WS_BYTES (4ll << 20) // and no more than this of them

static const char *sc_ws_dir = SC_WS_DIR;
static unsigned sc_ws_jobs;
static pthread_mutex_t sc_ws_lock = PTHREAD_MUTEX_INITIALIZER; // two decks may finish at once: one clears up at a time

static uint64_t sc_ws_number(const char *path) {
    uint64_t h = 14695981039346656037ull;
    for (; *path; path++) h = (h ^ (unsigned char)*path) * 1099511628211ull;
    return h;
}

static int sc_ws_write(int fd, const void *data, size_t n) {
    const char *at = data;
    while (n) {
        const ssize_t w = write(fd, at, n);
        if (w < 0 && errno == EINTR) continue;
        if (w <= 0) return 0;
        at += w, n -= (size_t)w;
    }
    return 1;
}

static int sc_ws_small_file(const char *name, const char *path) {
    char text[24];
    const int fd = open(name, O_WRONLY | O_CREAT | O_TRUNC | O_NOFOLLOW | O_CLOEXEC, 0644);
    if (fd < 0) return 0;
    const int n = snprintf(text, sizeof text, "%d\n", (int)getpid());
    const int ok = sc_ws_write(fd, text, (size_t)n) && (!path || sc_ws_write(fd, path, strlen(path)));
    close(fd);
    if (!ok) unlink(name);
    return ok;
}

// This Engine shares its waveforms. What a crashed one left half done is taken away.
static void sc_ws_open(void) {
    char name[PATH_MAX];
    const char *slash = strrchr(sc_ws_dir, '/');
    snprintf(name, sizeof name, "%.*s", (int)(slash - sc_ws_dir), sc_ws_dir);
    mkdir(name, 0755);
    if (mkdir(sc_ws_dir, 0755) && errno != EEXIST) return;
    DIR *d = opendir(sc_ws_dir);
    if (!d) return;
    for (struct dirent *e; (e = readdir(d));)
        if (strstr(e->d_name, ".job") || strstr(e->d_name, ".part")) unlinkat(dirfd(d), e->d_name, 0);
    closedir(d);
    snprintf(name, sizeof name, "%s/engine", sc_ws_dir);
    sc_ws_small_file(name, NULL);
}

// The oldest songs go until at most SC_WS_FILES and SC_WS_BYTES are left; the newest stays.
static void sc_ws_clear_up(void) {
    for (int guard = 0; guard < 64; guard++) {
        char oldest[NAME_MAX + 1] = "";
        struct timespec when = {0, 0};
        int files = 0;
        long long bytes = 0;
        DIR *d = opendir(sc_ws_dir);
        if (!d) return;
        for (struct dirent *e; (e = readdir(d));) {
            const size_t n = strlen(e->d_name);
            struct stat st;
            if (n < 5 || strcmp(e->d_name + n - 5, ".wave") || fstatat(dirfd(d), e->d_name, &st, AT_SYMLINK_NOFOLLOW)) continue;
            files++, bytes += st.st_size;
            if (!oldest[0] || st.st_mtim.tv_sec < when.tv_sec || (st.st_mtim.tv_sec == when.tv_sec && st.st_mtim.tv_nsec < when.tv_nsec))
                memcpy(oldest, e->d_name, n + 1), when = st.st_mtim;
        }
        const int over = files > SC_WS_FILES || (files > 1 && bytes > SC_WS_BYTES);
        if (over) unlinkat(dirfd(d), oldest, 0);
        closedir(d);
        if (!over) return;
    }
}

// The job on this song begins: job[] names its marker, or is empty.
static void sc_ws_begin(const char *path, char job[PATH_MAX]) {
    snprintf(job, PATH_MAX, "%s/%016llx-%u.job", sc_ws_dir, (unsigned long long)sc_ws_number(path), __atomic_add_fetch(&sc_ws_jobs, 1, __ATOMIC_RELAXED));
    if (!sc_ws_small_file(job, path)) job[0] = 0;
}

struct sc_ws_wave {
    const uint16_t *blocks; // six to a block
    int frames, count;
    float peaks[3];
};

static int sc_ws_untouched(const uint16_t *b) { return (b[0] & b[1] & b[2] & b[3] & b[4] & b[5]) == 0xffff; }

// One entry: the mean of its blocks. A picture that has several blocks to a dot of the screen shows their mean too. A block that was never
// filled (all ones) is silence.
static void sc_ws_entry(const struct sc_ws_wave *w, int first, int step, unsigned char out[6]) {
    const int end = first + step < w->count ? first + step : w->count;
    uint64_t sum[6] = {0};
    for (int i = first; i < end; i++) {
        const uint16_t *b = w->blocks + 6 * (size_t)i;
        if (sc_ws_untouched(b)) continue;
        for (int c = 0; c < 6; c++) sum[c] += b[c];
    }
    const uint64_t all = (uint64_t)(end - first) * 257;
    for (int c = 0; c < 6; c++) out[c] = (unsigned char)((sum[c] + all / 2) / all);
}

// The job is over: its waveform (NULL: it was broken off) in the place of the song's older one, and the marker goes.
static int sc_ws_end(const char *path, const char *job, const struct sc_ws_wave *w) {
    int ok = 0;
    if (w && w->blocks && w->count > 0 && w->frames > 0) {
        char part[PATH_MAX], name[PATH_MAX];
        const int step = (w->count + SC_WS_ENTRIES - 1) / SC_WS_ENTRIES;
        int rest = 0;
        while (rest < w->count && sc_ws_untouched(w->blocks + 6 * (size_t)(w->count - 1 - rest))) rest++;
        const int32_t head[6] = {w->frames, w->count, step, (w->count + step - 1) / step, (int32_t)strlen(path), rest};
        struct stat st = {0};
        int64_t file[2] = {0, 0};
        if (!stat(path, &st)) file[0] = (int64_t)st.st_size, file[1] = (int64_t)st.st_mtim.tv_sec * 1000000000 + st.st_mtim.tv_nsec;
        const unsigned long long number = sc_ws_number(path);
        snprintf(name, sizeof name, "%s/%016llx.wave", sc_ws_dir, number);
        snprintf(part, sizeof part, "%s/%016llx-%d-%lx.part", sc_ws_dir, number, (int)getpid(), (unsigned long)pthread_self());
        const int fd = open(part, O_WRONLY | O_CREAT | O_TRUNC | O_NOFOLLOW | O_CLOEXEC, 0644);
        if (fd >= 0) {
            ok = sc_ws_write(fd, "EXWAVE1", 8) && sc_ws_write(fd, head, sizeof head) && sc_ws_write(fd, file, sizeof file) &&
                 sc_ws_write(fd, w->peaks, sizeof w->peaks) && sc_ws_write(fd, path, strlen(path));
            unsigned char some[6 * 1024];
            size_t have = 0;
            for (int i = 0; ok && i < w->count; i += step) {
                sc_ws_entry(w, i, step, some + have);
                if ((have += 6) == sizeof some || i + step >= w->count) ok = sc_ws_write(fd, some, have), have = 0;
            }
            close(fd);
            pthread_mutex_lock(&sc_ws_lock);
            ok = ok && !rename(part, name);
            if (ok) sc_ws_clear_up();
            else unlink(part);
            pthread_mutex_unlock(&sc_ws_lock);
        }
    }
    if (job[0]) unlink(job); // after the file: who looks in between finds one of the two
    return ok;
}

// A shadow deck's copy has the same music as the song on the other player: its blocks are the picture here too, and Engine need not read the copy
// for them. The file comes with the copy (SC_RBW_COPY, pkg/webui/shadow_wave.go). The entries, *step blocks to each, or NULL: made in another
// style, of another length, with more than two blocks to an entry (a song of an hour; of a quarter of one in the RGB style), or not one of these files.
static const unsigned char *sc_ws_entries(const unsigned char *file, size_t size, int frames, int count, int *step, int *rest) {
    int32_t head[6];
    if (size < 60 || memcmp(file, "EXWAVE1", 8)) return NULL;
    memcpy(head, file + 8, sizeof head);
    if (head[0] != frames || head[1] != count || head[2] < 1 || head[2] > 2 || count < 1 || head[3] != (count - 1) / head[2] + 1 ||
        head[4] < 0 || head[4] > PATH_MAX || head[5] < 0 || head[5] > count || size != 60 + (size_t)head[4] + 6 * (size_t)head[3])
        return NULL;
    *step = head[2];
    *rest = head[5];
    return file + 60 + head[4];
}

// How loud each band's highest block is, as the source's Engine had it for these blocks: the file's three floats. 0: not usable.
static int sc_ws_peaks(const unsigned char *file, float peaks[3]) {
    memcpy(peaks, file + 48, 3 * sizeof *peaks);
    for (int c = 0; c < 3; c++)
        if (!(peaks[c] >= 0.f && peaks[c] <= 1.5f)) return 0;
    return peaks[0] + peaks[1] + peaks[2] > 0.f;
}

static void sc_ws_block(const unsigned char e[6], uint16_t block[6]) {
    for (int c = 0; c < 6; c++) block[c] = (uint16_t)(257 * e[c]);
    if (sc_ws_untouched(block)) block[5]--; // all ones is a block nobody has done
}

#endif
