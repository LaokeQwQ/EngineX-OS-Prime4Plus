// What rekordbox calculated for a track is never calculated again (rekordbox_file.h): the question OfflineAnalyzer asks
// before it analyses a file, against a stand-in for stream-sync. Included after engine_ui_hook.c by
// test_stems_feature.c (armhf) and test_az04_hook.c (64-bit), so both kinds of model run the same checks.
#ifndef TEST_REKORDBOX_FILE_H
#define TEST_REKORDBOX_FILE_H

#include <sys/socket.h>
#include <sys/un.h>

// --- stream-sync's side: one prepared answer a request, in order ---

struct rbw_answer {
    int status; // 0: close the connection without a word
    const unsigned char *body;
    size_t len;
    size_t sent; // 0: all of it
};
static struct rbw_answer rbw_answers[8];
static int rbw_listener = -1, rbw_asked;
static char rbw_request[4096], rbw_dir[64], rbw_drives[96];

static void *rbw_serve(void *unused) {
    (void)unused;
    for (int fd; (fd = accept(rbw_listener, NULL, NULL)) >= 0;) {
        size_t have = 0;
        const char *end = NULL;
        long need = -1;
        while (have < sizeof rbw_request - 1 && (need < 0 || (long)have < need)) {
            ssize_t n = read(fd, rbw_request + have, sizeof rbw_request - 1 - have);
            if (n <= 0) break;
            have += (size_t)n;
            rbw_request[have] = 0;
            const char *length = strstr(rbw_request, "Content-Length: ");
            if ((end = strstr(rbw_request, "\r\n\r\n")) && length) need = end + 4 - rbw_request + atol(length + 16);
        }
        assert(rbw_asked < 8);
        const struct rbw_answer *a = &rbw_answers[rbw_asked++];
        if (a->status) {
            char head[160];
            int n = snprintf(head, sizeof head, "HTTP/1.1 %d X\r\nContent-Type: application/octet-stream\r\ncontent-length: %zu\r\nConnection: close\r\n\r\n", a->status, a->len);
            assert(write(fd, head, (size_t)n) == n);
            const size_t sent = a->sent ? a->sent : a->len;
            assert(!sent || write(fd, a->body, sent) == (ssize_t)sent);
        }
        close(fd);
    }
    return NULL;
}

static void rbw_expect(const struct rbw_answer *a, int n) {
    memset(rbw_answers, 0, sizeof rbw_answers);
    memcpy(rbw_answers, a, (size_t)n * sizeof *a);
    rbw_asked = 0;
}

static void rbw_mkdirs(const char *rel) {
    char p[PATH_MAX];
    snprintf(p, sizeof p, "%s/%s", rbw_dir, rel);
    for (char *s = p + strlen(rbw_dir) + 1; *s; s++)
        if (*s == '/') {
            *s = 0;
            mkdir(p, 0700);
            *s = '/';
        }
    mkdir(p, 0700);
}

static void rbw_setup(void) {
    strcpy(rbw_dir, "/tmp/test-rbw-XXXXXX");
    assert(mkdtemp(rbw_dir));
    snprintf(rbw_drives, sizeof rbw_drives, "%s/media/", rbw_dir);
    rbw_mkdirs("media/EXPORT/PIONEER/rekordbox"); // an export, no library: a read-only drive
    rbw_mkdirs("media/LIBRARY/Engine Library/Database2");
    rbw_mkdirs("media/PLAIN/Music"); // no rekordbox drive
    char p[PATH_MAX];
    snprintf(p, sizeof p, "%s/media/LIBRARY/Engine Library/Database2/%s", rbw_dir, SC_RBS_SNAPSHOT);
    FILE *f = fopen(p, "w");
    assert(f && !fclose(f));
    static struct sockaddr_un at;
    at.sun_family = AF_UNIX;
    snprintf(at.sun_path, sizeof at.sun_path, "%s/sock", rbw_dir);
    rbw_listener = socket(AF_UNIX, SOCK_STREAM, 0);
    assert(rbw_listener >= 0 && !bind(rbw_listener, (struct sockaddr *)&at, sizeof at) && !listen(rbw_listener, 8));
    sc_rbx_drives = rbw_drives;
    sc_rbs_ondemand_sock = at.sun_path;
    sc_rbs_ondemand_env_init = 1;
    pthread_t server;
    assert(!pthread_create(&server, NULL, rbw_serve, NULL) && !pthread_detach(server));
}

// --- Engine's side: the runner's signals ---

static int rbw_seen[24], rbw_count;
static uint32_t rbw_len[24];
static double rbw_double[24];
static float rbw_runner[128];
static void rbw_activate(void *o, const void *meta, int signal, void **args) {
    (void)meta;
    assert(o == (void *)rbw_runner && rbw_count < 24);
    if (args && (signal == OA_PROGRESS_SIG || signal == OA_DONE)) rbw_double[rbw_count] = *(double *)args[1];
    else if (args) {
        rbw_len[rbw_count] = (uint32_t)((const struct oa_bytes *)args[1])->size;
    }
    rbw_seen[rbw_count++] = signal;
}
#if defined(__aarch64__)
static void rbw_make_bytes(struct oa_bytes *b, const char *data, ssize_t len) {
#else
static void rbw_make_bytes(struct oa_bytes *b, const char *data, int len) {
#endif
    b->d = malloc(16 + (size_t)len);
    b->d[0] = 1;
    b->ptr = (char *)b->d + 16;
    b->size = len;
    memcpy(b->ptr, data, (size_t)len);
}

static int rbw_replay(const char *rel, int rgb_only) {
    static uint16_t wide[PATH_MAX];
    char path[PATH_MAX];
    uchar prefs[16] = {0};
    const int n = snprintf(path, sizeof path, "%s/media/%s", rbw_dir, rel);
    for (int i = 0; i < n; i++) wide[i] = (uchar)path[i];
    struct oa_string s = {NULL, wide, n};
    prefs[12] = (uchar)rgb_only;
    rbw_count = 0;
    return oa_replay(rbw_runner, &s, prefs);
}

static void rbw_be64(unsigned char *p, uint64_t v) {
    for (int i = 0; i < 8; i++) p[i] = (unsigned char)(v >> (56 - 8 * i));
}

// An answer as pkg/webui/rekordbox_file.go writes it.
static size_t rbw_analysis(unsigned char *out, int with_rgb) {
    static unsigned char expf[8192], overview[24 + 3 * OA_BGX_BINS + 3];
    unsigned char track[OA_BGX_TRACK_LEN] = {0}, beats[64] = {0};
    double rate = 44100, bpm = 128;
    uint64_t bits;
    memcpy(&bits, &rate, 8);
    rbw_be64(track, bits);
    rbw_be64(track + 8, 44100);
    rbw_be64(beats, bits);
    rbw_be64(overview, OA_BGX_BINS);
    rbw_be64(overview + 8, OA_BGX_BINS);
    memset(overview + 24, 9, 3 * OA_BGX_BINS + 3);
    const void *part[3] = {track, beats, overview};
    const uint32_t len[3] = {sizeof track, sizeof beats, sizeof overview}, one = 1;
    size_t n = 16;
    memcpy(expf, "EXPF", 4), memcpy(expf + 4, &one, 4), memcpy(expf + 8, &bpm, 8);
    for (int i = 0; i < 3; i++) {
        memcpy(expf + n, &len[i], 4), memcpy(expf + n + 4, part[i], len[i]);
        n += 4 + len[i];
    }
    const uint32_t expf_len = (uint32_t)n, rgb_len = with_rgb ? sizeof overview : 0;
    size_t at = 5;
    memcpy(out, "RBXP1", 5);
    memcpy(out + at, &expf_len, 4), memcpy(out + at + 4, expf, expf_len);
    at += 4 + expf_len;
    memcpy(out + at, &rgb_len, 4);
    if (with_rgb) memcpy(out + at + 4, overview, rgb_len); // the same shape
    return at + 4 + rgb_len;
}

static void test_rekordbox_guard(void) {
    static unsigned char reply[16384], bare[16384];
    const size_t n = rbw_analysis(reply, 1), plain = rbw_analysis(bare, 0);
    oa_activate = rbw_activate;
    oa_make_bytes = rbw_make_bytes;
    oa_meta = (void *)&rbw_seen;
    static const int whole[] = {OA_STARTED, OA_TRACK, OA_BEATS, OA_OVERVIEW, OA_OVERVIEW_RGB, OA_TRACK, OA_BEATS, OA_PROGRESS_SIG, OA_DONE, OA_FINISHED};

    // Engine is about to analyse a rekordbox track, on a drive with the bridge's library and on one without: it gets
    // rekordbox's grid, track data and both overviews, and analyses nothing.
    for (int i = 0; i < 2; i++) {
        rbw_expect(&(struct rbw_answer){200, reply, n, 0}, 1);
        assert(rbw_replay(i ? "EXPORT/Contents/a \"b\".mp3" : "LIBRARY/Contents/a.mp3", 0) == 1 && rbw_asked == 1);
        assert(rbw_count == 10 && !memcmp(rbw_seen, whole, sizeof whole));
        assert(rbw_len[1] == OA_BGX_TRACK_LEN && rbw_len[3] == 24 + 3 * OA_BGX_BINS + 3 && rbw_len[4] == rbw_len[3]);
        assert(rbw_double[7] == 1.0 && rbw_double[8] == 128.0);
        assert(!strncmp(rbw_request, "POST /v1/enginex/rekordbox/track-analysis HTTP/1.1\r\n", 52));
        assert(strstr(rbw_request, i ? "/media/EXPORT/Contents/a \\\"b\\\".mp3\"}" : "/media/LIBRARY/Contents/a.mp3\"}"));
    }
    // The stick has no colour overview: the plain one stands in, as in every replay.
    rbw_expect(&(struct rbw_answer){200, bare, plain, 0}, 1);
    assert(rbw_replay("LIBRARY/Contents/a.mp3", 0) == 1 && rbw_count == 10 && rbw_len[4] == rbw_len[3]);

    // "Not now", no answer and half an answer are asked for again: a stick that is slow for a moment is read, not
    // calculated.
    {
        const struct rbw_answer slow[] = {{503, NULL, 0, 0}, {504, NULL, 0, 0}, {0, NULL, 0, 0}, {200, reply, n, n / 2}, {200, reply, n, 0}};
        rbw_expect(slow, 5);
        assert(rbw_replay("LIBRARY/Contents/a.mp3", 0) == 1 && rbw_asked == 5 && rbw_count == 10);
    }
    // rekordbox never analysed the track, or its files are damaged (422, 404): Engine analyses, at once.
    for (int i = 0; i < 2; i++) {
        rbw_expect(&(struct rbw_answer){(int[]){422, 404}[i], (const unsigned char *)"{}", 2, 0}, 1);
        assert(!rbw_replay("LIBRARY/Contents/a.mp3", 0) && rbw_asked == 1 && !rbw_count);
    }
    // An answer that is not an analysis is not given to Engine.
    rbw_expect(&(struct rbw_answer){200, reply, n - 1, 0}, 1);
    assert(!rbw_replay("LIBRARY/Contents/a.mp3", 0) && !rbw_count);
    // Only the colour overview is missing in the row (prefs[12]): it alone is given, or Engine makes it.
    {
        static const int rgb[] = {OA_STARTED, OA_OVERVIEW, OA_OVERVIEW_RGB, OA_PROGRESS_SIG, OA_DONE, OA_FINISHED};
        rbw_expect(&(struct rbw_answer){200, reply, n, 0}, 1);
        assert(rbw_replay("LIBRARY/Contents/a.mp3", 1) == 1 && rbw_count == 6 && !memcmp(rbw_seen, rgb, sizeof rgb) && rbw_double[4] == -1.0);
        assert(strstr(rbw_request, "\"rgb\":true}")); // that load has the row's cues: none are owed
        rbw_expect(&(struct rbw_answer){200, bare, plain, 0}, 1);
        assert(!rbw_replay("LIBRARY/Contents/a.mp3", 1) && !rbw_count);
    }
    // Any other file is Engine's to analyse, without a question.
    rbw_expect(rbw_answers, 0);
    assert(!rbw_replay("PLAIN/Music/a.mp3", 0) && !rbw_replay("a.mp3", 0) && !rbw_replay("../elsewhere.mp3", 0) && !rbw_asked && !rbw_count);
    puts("rekordbox tracks are never analysed again: rekordbox's analysis replaces Engine's, every other file is left alone: PASS");
}

#endif
