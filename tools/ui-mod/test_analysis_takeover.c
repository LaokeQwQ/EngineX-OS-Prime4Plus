// Unit tests for the BeatGridX OfflineAnalyzer takeover contract.
// Build on an ARM host: gcc -O2 -Wall -Wextra -Werror -pthread -o out/test_analysis_takeover tools/ui-mod/test_analysis_takeover.c -ldl -lm
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
static char settings_file[4096];
static char socket_file[4096];
static char deck_state_file[4096];
#define SC_UI_SETTINGS settings_file
#define OA_BGX_SOCKET socket_file
#define OA_DECK_STATE deck_state_file
static int test_timeout_ms = 500; // the request deadline; the fake-clock tests that simulate a slow service raise it
#define OA_BGX_TIMEOUT_MS test_timeout_ms
static int test_idle_ms = 200; // a stream may be silent this long
#define OA_BGX_IDLE_MS test_idle_ms
#define OA_LOADER_MS 300
#define OA_EJECT_TRIES 3
static char eject_mark[64];
#define OA_EJECT_MARK eject_mark
#include "engine_ui_hook.c"
#include <assert.h>
#include <sys/socket.h>
#include <sys/un.h>

static long long fake_ms;

struct response_server {
    int fd;
    const char *body;
    size_t len;
    const char *headers;
    int drip;
    long long service_ms; // the service takes this long on the fake clock before it replies
    int per_record; // a v1.1 body sent the way the service sends it: one HTTP chunk per record, flushed one by one
    int split;      // with per_record: 0 = one write per chunk, 1 = the CR and the LF of every chunk's closing CRLF in
                    // separate writes, 2 = byte by byte
    int stop_after; // with per_record: the service dies after this many records (0 = it sends them all)
    int no_terminator; // with per_record: the service dies after the last record, before the closing 0-chunk
    int gap_ms;     // with per_record: the fake clock advances this much before each record (a slow decode)
    int stall_ms;   // with per_record and stop_after: after the last record sent the service goes silent this long
                    // on the fake clock and keeps the connection open
};

// One write, then a pause long enough for the client to read it on its own, so a split lands where the test puts it.
static void send_piece(int c, const char *data, size_t n, int pause_us) {
    (void)send(c, data, n, MSG_NOSIGNAL); // a client that gave up is the caller's assertion, not the server's
    if (pause_us) usleep((useconds_t)pause_us);
}

// A v1.1 body (length-prefixed records) as HTTP chunks: the service flushes after every record, and the client reads
// them in whatever pieces the socket hands over.
static void send_records_chunked(int c, const struct response_server *srv) {
    const char *body = srv->body;
    size_t len = srv->len;
    int split = srv->split, sent = 0;
    for (size_t off = 0; off + 4 <= len;) {
        if (srv->stop_after && sent == srv->stop_after) { // the service stops here
            if (srv->stall_ms) { // silent, connection open: the clock runs on, the client has to give up by itself
                usleep(30000);
                __atomic_add_fetch(&fake_ms, srv->stall_ms, __ATOMIC_ACQ_REL);
                usleep(400000);
            }
            return;
        }
        if (srv->gap_ms) { // a slow decode between records; the pause lets the client read the previous record first
            usleep(30000);
            __atomic_add_fetch(&fake_ms, srv->gap_ms, __ATOMIC_ACQ_REL);
        }
        uint32_t rl;
        memcpy(&rl, body + off, 4);
        size_t total = 4 + (size_t)rl;
        assert(off + total <= len);
        char line[32];
        int ln = snprintf(line, sizeof line, "%zx\r\n", total);
        assert(ln > 0);
        if (split == 0) { // the whole chunk in one write, as the service flushes it
            static char whole[8192];
            assert((size_t)ln + total + 2 <= sizeof whole);
            memcpy(whole, line, (size_t)ln);
            memcpy(whole + ln, body + off, total);
            memcpy(whole + ln + total, "\r\n", 2);
            send_piece(c, whole, (size_t)ln + total + 2, 0);
        } else if (split == 2) {
            for (int i = 0; i < ln; i++) send_piece(c, line + i, 1, 100);
            for (size_t i = 0; i < total; i++) send_piece(c, body + off + i, 1, 100);
            send_piece(c, "\r", 1, 100);
            send_piece(c, "\n", 1, 100);
        } else {
            send_piece(c, line, (size_t)ln, 0);
            send_piece(c, body + off, total, 0);
            send_piece(c, "\r", 1, 3000); // the read ends between the CR and the LF
            send_piece(c, "\n", 1, 3000);
        }
        off += total;
        sent++;
    }
    if (!srv->no_terminator) send_piece(c, "0\r\n\r\n", 5, 0);
}

static void *serve_response(void *arg) {
    struct response_server *srv = arg;
    int c = accept(srv->fd, NULL, NULL);
    assert(c >= 0);
    // The whole request, head and body: the client sends them in two writes, and closing after the head alone
    // would race the second one into EPIPE.
    char req[4096];
    size_t got = 0;
    for (;;) {
        ssize_t r = read(c, req + got, sizeof req - 1 - got);
        if (r <= 0) break;
        got += (size_t)r;
        req[got] = 0;
        char *sep = strstr(req, "\r\n\r\n");
        if (sep) {
            char *cl = strcasestr(req, "Content-Length:");
            size_t body = cl ? (size_t)strtoul(cl + 15, NULL, 10) : 0;
            if (got >= (size_t)(sep + 4 - req) + body) break;
        }
        if (got >= sizeof req - 1) break;
    }
    if (srv->service_ms) __atomic_add_fetch(&fake_ms, srv->service_ms, __ATOMIC_ACQ_REL);
    char head[256];
    int n = snprintf(head, sizeof head, "HTTP/1.1 200 OK\r\n%s\r\n", srv->headers);
    assert(n > 0 && write(c, head, (size_t)n) == n);
    if (srv->drip) {
        for (size_t i = 0; i < srv->len; i++) {
            usleep(110000);
            if (send(c, srv->body + i, 1, MSG_NOSIGNAL) != 1) break;
        }
    } else {
        if (srv->per_record) {
            send_records_chunked(c, srv);
        } else if (strstr(srv->headers, "Transfer-Encoding: chunked")) {
            // A client that rejects the reply (the Content-Length plus chunked case) closes before these writes: the
            // verdict is the client's, asserted by the caller, so a server write that finds the peer gone is no failure.
            char line[32];
            int ln = snprintf(line, sizeof line, "%zx\r\n", srv->len);
            assert(ln > 0);
            (void)send(c, line, (size_t)ln, MSG_NOSIGNAL);
            (void)send(c, srv->body, srv->len, MSG_NOSIGNAL);
            (void)send(c, "\r\n0\r\n\r\n", 7, MSG_NOSIGNAL);
        } else {
            (void)send(c, srv->body, srv->len, MSG_NOSIGNAL);
        }
    }
    close(c);
    return NULL;
}

static int run_request(int fd, const char *body, size_t len, const char *headers, int drip,
                       struct oa_perf *parsed) {
    pthread_t thread;
    struct response_server server = {.fd = fd, .body = body, .len = len, .headers = headers, .drip = drip};
    assert(!pthread_create(&thread, NULL, serve_response, &server));
    int result = oa_bgx_request("/media/USB/Music/song.wav", parsed);
    assert(!pthread_join(thread, NULL));
    return result;
}

// The replay's time is a fake clock: every wait of the hook advances it by exactly what it asked for, so the tests
// assert exact moments instead of wall-clock bounds that a loaded host can break.
static long long fake_now(void) { return __atomic_load_n(&fake_ms, __ATOMIC_ACQUIRE); }
static void *fake_stop_runner;
static long long fake_stop_at = -1;
static long long fake_load_at = -1;
static char fake_load_content[1024];

static void write_ds(const char *s) {
    FILE *f = fopen(deck_state_file, "w");
    assert(f);
    assert(fputs(s, f) >= 0);
    assert(fclose(f) == 0);
}

// (The request's own waits poll in real time while this clock stands still, so a fake-clock test must have its
// service answer; one that never replies would spin.)
static void fake_pause(useconds_t us) {
    __atomic_add_fetch(&fake_ms, (long long)(us / 1000), __ATOMIC_ACQ_REL);
    if (fake_load_at >= 0 && fake_now() >= fake_load_at && deck_state_file[0]) {
        fake_load_at = -1;
        FILE *f = fopen(deck_state_file, "w");
        assert(f);
        assert(fputs(fake_load_content, f) >= 0);
        assert(fclose(f) == 0);
    }
    // stopBeatDetection() comes at a chosen moment: it sets the byte under the runner's mutex
    if (fake_stop_runner && fake_stop_at >= 0 && fake_now() >= fake_stop_at)
        __atomic_store_n((uchar *)fake_stop_runner + OA_STOP, 1, __ATOMIC_RELEASE);
}

static void use_fake_clock(long long start_ms) {
    __atomic_store_n(&fake_ms, start_ms, __ATOMIC_RELEASE);
    fake_stop_runner = NULL;
    fake_stop_at = -1;
    fake_load_at = -1;
    oa_test_now = fake_now;
    oa_test_pause = fake_pause;
}

static void use_real_clock(void) {
    oa_test_now = NULL;
    oa_test_pause = NULL;
}

// Stand-ins for Qt: every signal the replay emits is recorded with its time and, for a QByteArray, its bytes.
struct rec {
    int sig;
    long long at;
    uint32_t len;
    uchar *data;
    double val;
};
static struct rec recs[4096];
static int nrecs;
static char qt_meta;

static void stub_make_bytes(struct oa_bytes *b, const char *data, ssize_t n) {
    int *d = malloc(sizeof(int) + (size_t)n);
    assert(d);
    *d = 1;
    memcpy(d + 1, data, (size_t)n);
    b->d = d;
    b->ptr = (char *)(d + 1);
    b->size = n;
}

static void stub_activate(void *o, const void *meta, int signal, void **args) {
    (void)o;
    assert(meta == &qt_meta && nrecs < 4096);
    struct rec *r = &recs[nrecs++];
    r->sig = signal;
    r->at = oa_bgx_now_ms();
    if (args && (signal == OA_TRACK || signal == OA_BEATS || signal == OA_OVERVIEW || signal == OA_OVERVIEW_RGB)) {
        const struct oa_bytes *b = args[1];
        r->len = (uint32_t)b->size;
        r->data = malloc(r->len);
        assert(r->data);
        memcpy(r->data, b->ptr, r->len);
    } else if (args && (signal == OA_PROGRESS_SIG || signal == OA_DONE)) {
        memcpy(&r->val, args[1], sizeof r->val);
    }
}

static void clear_recs(void) {
    for (int i = 0; i < nrecs; i++) free(recs[i].data);
    memset(recs, 0, sizeof recs);
    nrecs = 0;
}

static int count_sig(int sig) {
    int n = 0;
    for (int i = 0; i < nrecs; i++) n += recs[i].sig == sig;
    return n;
}

static int first_sig(int sig) {
    for (int i = 0; i < nrecs; i++) if (recs[i].sig == sig) return i;
    return -1;
}

// An overview of the given number of bins in the stored format: >q bins, >q bins, >d, 3 bytes per bin, the 3 band maxima.
#define TEST_BINS 1024
#define TEST_OV_LEN (24 + 3 * TEST_BINS + 3)
static void make_overview_n(uchar *ov, int bins) {
    memset(ov, 0, (size_t)(24 + 3 * bins + 3));
    for (int i = 0; i < 8; i++) ov[i] = ov[8 + i] = (uchar)((uint64_t)bins >> (56 - 8 * i));
    static const uchar third[8] = {0x40, 0xbe, 0x47, 0xf4, 0, 0, 0, 0};
    memcpy(ov + 16, third, 8);
    uchar mx[3] = {0, 0, 0};
    for (int b = 0; b < bins; b++)
        for (int k = 0; k < 3; k++) {
            uchar v = (uchar)((b * 7 + k * 13 + (b >> 3) * 5) % 251);
            ov[24 + 3 * b + k] = v;
            if (v > mx[k]) mx[k] = v;
        }
    memcpy(ov + 24 + 3 * bins, mx, 3);
}

static void make_overview(uchar *ov) { make_overview_n(ov, TEST_BINS); }

// trackData of the given length at 44100 Hz: the loader wait is OA_LOADER_MS + seconds / 40.
static void make_track_secs(uchar *t, int seconds) {
    memset(t, 0, 68);
    double rate = 44100.0;
    uint64_t bits, samples = 44100ull * (uint64_t)seconds;
    memcpy(&bits, &rate, 8);
    for (int i = 0; i < 8; i++) {
        t[i] = (uchar)(bits >> (56 - 8 * i));
        t[8 + i] = (uchar)(samples >> (56 - 8 * i));
    }
}

static void make_track(uchar *t) { make_track_secs(t, 40); }

// A native beat blob of the size the service sends: the >ddB header (sample rate, samples, 1), then bytes.
#define TEST_BEATS_LEN 130
static void make_beats(uchar *b) {
    for (int i = 0; i < TEST_BEATS_LEN; i++) b[i] = (uchar)(0xa0 + i);
    double rate = 44100.0;
    uint64_t bits;
    memcpy(&bits, &rate, 8);
    for (int i = 0; i < 8; i++) b[i] = (uchar)(bits >> (56 - 8 * i));
    b[16] = 1;
}

// An EXPF reply: "EXPF", 1, the BPM, then the three parts.
static size_t make_reply(char *out, double bpm, const uchar *track, const uchar *beats, size_t beats_len, const uchar *ov) {
    size_t at = 0;
    memcpy(out, "EXPF", 4); at += 4;
    uint32_t one = 1;
    memcpy(out + at, &one, 4); at += 4;
    memcpy(out + at, &bpm, 8); at += 8;
    uint32_t plen[3] = {68, (uint32_t)beats_len, TEST_OV_LEN};
    const uchar *pdata[3] = {track, beats, ov};
    for (int i = 0; i < 3; i++) {
        memcpy(out + at, &plen[i], 4); at += 4;
        memcpy(out + at, pdata[i], plen[i]); at += plen[i];
    }
    return at;
}

static size_t make_stream_reply(char *out, double bpm, const uchar *track, const uchar *beats, size_t beats_len,
                                const uchar *ov) {
    size_t at = 0;
    for (uint64_t available = TEST_BINS / 2; available <= TEST_BINS; available += TEST_BINS / 2) {
        uint64_t previous = available - TEST_BINS / 2;
        uint32_t payload_len = (uint32_t)(24 + 3 * (available - previous) + 3);
        uint32_t record_len = payload_len + 1;
        memcpy(out + at, &record_len, 4); at += 4;
        out[at++] = 1;
        memset(out + at, 0, payload_len);
        for (int k = 0; k < 8; k++) {
            out[at + k] = (uchar)((available - previous) >> (56 - 8 * k));
            out[at + 8 + k] = (uchar)((uint64_t)TEST_BINS >> (56 - 8 * k));
        }
        memcpy(out + at + 16, ov + 16, 8);
        memcpy(out + at + 24, ov + 24 + 3 * previous, 3 * (available - previous));
        memcpy(out + at + payload_len - 3, available == TEST_BINS ? ov + 24 + 3 * TEST_BINS : ov + 24 + 3 * TEST_BINS, 3);
        at += payload_len;
    }
    char final[8192];
    size_t final_len = make_reply(final, bpm, track, beats, beats_len, ov);
    uint32_t record_len = (uint32_t)final_len + 1;
    memcpy(out + at, &record_len, 4); at += 4;
    out[at++] = 2;
    memcpy(out + at, final, final_len);
    return at + final_len;
}

// A stream whose early pieces stop short of the whole strip (the decoder's length hint was off, or the decode ended
// between two bins): one block with the first early_bins bins, then the final record.
static size_t make_partial_stream_reply(char *out, double bpm, const uchar *track, const uchar *beats, size_t beats_len,
                                        const uchar *ov, uint64_t early_bins) {
    size_t at = 0;
    uint32_t payload_len = (uint32_t)(24 + 3 * early_bins + 3), record_len = payload_len + 1;
    memcpy(out + at, &record_len, 4); at += 4;
    out[at++] = 1;
    memset(out + at, 0, payload_len);
    for (int k = 0; k < 8; k++) {
        out[at + k] = (uchar)(early_bins >> (56 - 8 * k));
        out[at + 8 + k] = (uchar)((uint64_t)TEST_BINS >> (56 - 8 * k));
    }
    memcpy(out + at + 16, ov + 16, 8);
    memcpy(out + at + 24, ov + 24, 3 * early_bins);
    uchar mx[3] = {0, 0, 0};
    for (uint64_t i = 0; i < early_bins; i++)
        for (int k = 0; k < 3; k++)
            if (ov[24 + 3 * i + k] > mx[k]) mx[k] = ov[24 + 3 * i + k];
    memcpy(out + at + payload_len - 3, mx, 3);
    at += payload_len;
    char final[8192];
    size_t final_len = make_reply(final, bpm, track, beats, beats_len, ov);
    record_len = (uint32_t)final_len + 1;
    memcpy(out + at, &record_len, 4); at += 4;
    out[at++] = 2;
    memcpy(out + at, final, final_len);
    return at + final_len;
}

// The stock overview in blocks: contiguous bins of the stored blob, a trailer that is the running band maxima
// (the blob's own at the end), the same block as the RGB overview, progress that only rises, the grid first.
static void check_blocks_range(const uchar *ov, const uchar *beats, uint32_t beats_len, int min_blocks, int max_blocks) {
    int blocks = count_sig(OA_OVERVIEW);
    assert(blocks >= min_blocks && blocks <= max_blocks && count_sig(OA_OVERVIEW_RGB) == blocks && count_sig(OA_PROGRESS_SIG) == blocks);
    uint64_t next = 0;
    uchar mx[3] = {0, 0, 0};
    double last = 0;
    int seen = 0, grids = 0;
    for (int i = 0; i < nrecs; i++) {
        const struct rec *r = &recs[i];
        if (r->sig == OA_PROGRESS_SIG) {
            assert(r->val >= last && r->val <= 1.0);
            last = r->val;
        }
        if (r->sig == OA_BEATS) {
            assert(r->len == beats_len && !memcmp(r->data, beats, beats_len));
            assert(grids == seen); // one grid per block, before its overview
            grids++;
        }
        if (r->sig != OA_OVERVIEW) continue;
        uint64_t n = 0, total = 0;
        for (int k = 0; k < 8; k++) {
            n = n << 8 | r->data[k];
            total = total << 8 | r->data[8 + k];
        }
        assert(total == TEST_BINS && n >= 2 && r->len == 24 + 3 * n + 3 && next + n <= TEST_BINS);
        assert(!memcmp(r->data + 16, ov + 16, 8));
        assert(!memcmp(r->data + 24, ov + 24 + 3 * next, 3 * n));
        for (uint64_t b = 0; b < n; b++)
            for (int k = 0; k < 3; k++)
                if (ov[24 + 3 * (next + b) + k] > mx[k]) mx[k] = ov[24 + 3 * (next + b) + k];
        next += n;
        assert(!memcmp(r->data + 24 + 3 * n, next == TEST_BINS ? ov + 24 + 3 * TEST_BINS : (const uchar *)mx, 3));
        assert(i + 1 < nrecs && recs[i + 1].sig == OA_OVERVIEW_RGB && recs[i + 1].len == r->len &&
               !memcmp(recs[i + 1].data, r->data, r->len));
        seen++;
    }
    assert(next == TEST_BINS && last == 1.0 && grids == seen);
}

static void check_blocks(const uchar *ov, const uchar *beats, uint32_t beats_len) {
    check_blocks_range(ov, beats, beats_len, 101, 512);
}

// A service that takes the request, then stopBeatDetection() comes (the runner's stop byte is set) and no reply follows.
// It waits up to 3 s for the hook to close the connection and records whether it had to give up on it.
struct stalled_server {
    int fd;
    void *runner;
    int hook_hung_on; // set when the hook was still on the connection after 3 s
};

static void *serve_stalled(void *arg) {
    struct stalled_server *srv = arg;
    int c = accept(srv->fd, NULL, NULL);
    assert(c >= 0);
    char req[4096];
    size_t got = 0;
    for (;;) { // the whole request, head and body
        ssize_t r = read(c, req + got, sizeof req - 1 - got);
        if (r <= 0) break;
        got += (size_t)r;
        req[got] = 0;
        char *sep = strstr(req, "\r\n\r\n");
        if (sep) {
            char *cl = strcasestr(req, "Content-Length:");
            size_t body = cl ? (size_t)strtoul(cl + 15, NULL, 10) : 0;
            if (got >= (size_t)(sep + 4 - req) + body) break;
        }
    }
    __atomic_store_n((uchar *)srv->runner + OA_STOP, 1, __ATOMIC_RELEASE);
    struct pollfd pfd = {.fd = c, .events = POLLIN};
    int rc = poll(&pfd, 1, 3000); // the hook's close is a readable end of file
    char probe;
    if (rc <= 0 || read(c, &probe, 1) > 0) srv->hook_hung_on = 1;
    close(c);
    return NULL;
}

// 1 when the hook's reply parser accepts a reply with these parts (lengths and bytes as given) and this BPM.
static int accepts(const uchar *track, size_t track_len, const uchar *beats, size_t beats_len, const uchar *ov,
                   size_t ov_len, double bpm) {
    static char buf[16384];
    size_t at = 0;
    memcpy(buf, "EXPF", 4); at += 4;
    uint32_t one = 1;
    memcpy(buf + at, &one, 4); at += 4;
    memcpy(buf + at, &bpm, 8); at += 8;
    const uchar *data[3] = {track, beats, ov};
    size_t lens[3] = {track_len, beats_len, ov_len};
    for (int i = 0; i < 3; i++) {
        uint32_t l = (uint32_t)lens[i];
        memcpy(buf + at, &l, 4); at += 4;
        if (l) memcpy(buf + at, data[i], l);
        at += l;
    }
    char *copy = malloc(at);
    assert(copy);
    memcpy(copy, buf, at);
    struct oa_perf parsed = {0};
    int ok = oa_read_perf_buffer(copy, at, &parsed);
    free(copy);
    return ok;
}

static void write_setting(const char *value) {
    FILE *f = fopen(settings_file, "w");
    assert(f);
    assert(fprintf(f, "analysis_engine=%s\n", value) > 0);
    assert(!fclose(f));
}

// --- how fast an analysis has to be: the song a deck holds as on the official software (nice -5), a whole drive in the background (nice 10)
#ifndef OA_ENTRY
#define OA_ENTRY oa_process_song /* what the analyzer's own process() is led to */
#endif
static struct { pid_t helper; int at_once, helpers, later, after_ms; const char *write_later; } nice_seen;

static void *nice_helper(void *stop) { // the analyzer's main thread, which hands the results to Engine
    __atomic_store_n(&nice_seen.helper, (pid_t)syscall(SYS_gettid), __ATOMIC_RELEASE);
    while (!__atomic_load_n((int *)stop, __ATOMIC_ACQUIRE)) usleep(2000);
    return NULL;
}

static void nice_job(void *o, const struct oa_string *path, const uchar *prefs, int overview_size) {
    (void)o, (void)path, (void)prefs, (void)overview_size;
    nice_seen.at_once = getpriority(PRIO_PROCESS, 0);
    nice_seen.helpers = getpriority(PRIO_PROCESS, (id_t)nice_seen.helper);
    if (nice_seen.write_later) write_ds(nice_seen.write_later);
    nice_seen.later = nice_seen.at_once;
    for (nice_seen.after_ms = 0; nice_seen.after_ms < 1200; nice_seen.after_ms += 10) {
        nice_seen.later = getpriority(PRIO_PROCESS, 0);
        if (nice_seen.later != nice_seen.at_once) break;
        usleep(10000);
    }
}

static void nice_song(const char *file, const char *state, const char *later) {
    uint16_t text[512];
    size_t n = strlen(file);
    for (size_t i = 0; i <= n; i++) text[i] = (uchar)file[i];
    struct oa_string path = {NULL, text, (ssize_t)n};
    static uchar runner[512], prefs[16];
    if (state) write_ds(state); else unlink(deck_state_file);
    nice_seen.write_later = later;
    OA_ENTRY(runner, &path, prefs, 1024);
}

static int tasks_now(void) {
    DIR *d = opendir("/proc/self/task");
    int n = 0;
    for (struct dirent *e; (e = readdir(d));) n += e->d_name[0] != '.';
    closedir(d);
    return n;
}

static void test_analysis_priority(void) {
    int stop = 0;
    pthread_t helper;
    if (geteuid()) { puts("analysis priority: skipped, only root may raise one"); return; }
    write_setting("engine");
    snprintf(deck_state_file, sizeof deck_state_file, "/tmp/test-deck-state-nice-%d", (int)getpid());
    assert(!pthread_create(&helper, NULL, nice_helper, &stop));
    while (!__atomic_load_n(&nice_seen.helper, __ATOMIC_ACQUIRE)) usleep(1000);
    int threads = tasks_now();
    oa_process_fn was = oa_orig;
    oa_orig = nice_job;
    assert(!setpriority(PRIO_PROCESS, 0, 10) && !setpriority(PRIO_PROCESS, (id_t)nice_seen.helper, 10)); // as the constructor leaves them

    // The song a deck is loading, and the one it has loaded: Engine's own priority from the start, on every thread, to the end.
    nice_song("/media/USB/Music/New One.mp3", "ts=5\n1 loading 5 New One.mp3\n2 loaded 3 Other.mp3\n", NULL);
    assert(nice_seen.at_once == -5 && nice_seen.helpers == -5 && nice_seen.later == -5);
    nice_song("/media/USB/Music/New One.mp3", "ts=5\n3 loaded 5 New One.mp3\n", NULL);
    assert(nice_seen.at_once == -5 && nice_seen.later == -5);
    // A song that no deck holds, right after one that had to be fast: in the background, whatever the decks do besides.
    nice_song("/media/USB/Music/Whole Drive.mp3", "ts=5\n1 loading 5 New One.mp3\n2 loading 5 \n", NULL);
    assert(nice_seen.at_once == 10 && nice_seen.helpers == 10 && nice_seen.later == 10);
    // The screen's file comes after the analysis has begun; and a DJ loads a song that the background works on just then.
    nice_song("/media/USB/Music/Late.mp3", "ts=5\n1 loaded 5 New One.mp3\n", "ts=6\n1 loading 6 Late.mp3\n");
    assert(nice_seen.at_once == 10 && nice_seen.later == -5 && nice_seen.after_ms < 900);
    // Something else goes on that deck: no hurry any more.
    nice_song("/media/USB/Music/Late.mp3", "ts=6\n1 loading 6 Late.mp3\n", "ts=7\n1 loading 7 Next.mp3\n");
    assert(nice_seen.at_once == -5 && nice_seen.later == 10);
    // Nobody writes what the decks do (the service is not there), or it is no such file: as Engine does it.
    nice_song("/media/USB/Music/New One.mp3", NULL, NULL);
    assert(nice_seen.at_once == -5 && nice_seen.later == -5);
    nice_song("/media/USB/Music/New One.mp3", "garbage\n", NULL);
    assert(nice_seen.at_once == -5);
    // Between two songs nothing is watched and nothing changed; one watch serves them all.
    write_ds("ts=8\n1 loading 8 Next.mp3\n");
    usleep(3 * OA_PRIORITY_MS * 1000);
    assert(getpriority(PRIO_PROCESS, 0) == -5);
    assert(tasks_now() == threads + 1);

    oa_orig = was;
    __atomic_store_n(&stop, 1, __ATOMIC_RELEASE);
    pthread_join(helper, NULL);
    unlink(deck_state_file);
    deck_state_file[0] = 0;
    setpriority(PRIO_PROCESS, 0, 0);
    puts("analysis priority: the song on a deck at Engine's own nice -5, everything else in the background: PASS");
}

// --- a drive that is being ejected while its song is analysed (discussion 554)
static struct { int tries, stopped_ms, tries_then; } eject_seen;
static char eject_file[96];

static void eject_try(void) { // edisksd_hook.c: made anew at every try
    int fd = open(eject_file, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0600);
    assert(fd >= 0 && !close(fd));
}

static void eject_job(void *o, const struct oa_string *path, const uchar *prefs, int overview_size) {
    (void)path, (void)prefs, (void)overview_size;
    int left = eject_seen.tries, tries = 0;
    eject_seen.stopped_ms = eject_seen.tries_then = -1;
    for (int ms = 0; ms < 1800; ms += 10) {
        if (ms % 400 == 50 && left) eject_try(), left--, tries++;
        if (__atomic_load_n((uchar *)o + OA_STOP, __ATOMIC_ACQUIRE)) {
            eject_seen.stopped_ms = ms, eject_seen.tries_then = tries;
            return;
        }
        usleep(10000);
    }
}

static int eject_song(const char *file, int tries) { // 1: the analysis was stopped
    uint16_t text[512];
    size_t n = strlen(file);
    for (size_t i = 0; i <= n; i++) text[i] = (uchar)file[i];
    struct oa_string path = {NULL, text, (ssize_t)n};
    static uchar runner[512], prefs[16];
    memset(runner, 0, sizeof runner);
    eject_seen.tries = tries;
    OA_ENTRY(runner, &path, prefs, 1024);
    return eject_seen.stopped_ms >= 0;
}

static void test_an_eject_stops_a_long_analysis(void) {
    write_setting("engine");
    snprintf(eject_mark, sizeof eject_mark, "/tmp/test-ejecting-%d-%%016llx", (int)getpid());
    snprintf(eject_file, sizeof eject_file, "/tmp/test-ejecting-%d-2531a9d305fa8897", (int)getpid()); // /media/REKORDBOX: pkg/prolink pins the same
    oa_process_fn was = oa_orig;
    oa_orig = eject_job;
    assert(!eject_song("/media/REKORDBOX/Music/Long.mp3", 0)); // nobody ejects anything
    eject_try();                                              // what an Eject that failed left behind
    assert(!eject_song("/media/REKORDBOX/Music/Long.mp3", 0));
    assert(!eject_song("/media/OTHER/Music/Long.mp3", 4)); // another drive goes
    assert(!eject_song("/data/enginex/Long.mp3", 4));
    usleep(4200 * 1000);
    assert(!eject_song("/media/REKORDBOX/Music/Short.mp3", 2)); // it has some time to finish
    // The next song of the same Eject has only what is left of it.
    assert(eject_song("/media/REKORDBOX/Music/Long.mp3", 4) && eject_seen.tries_then <= 2);
    usleep(4200 * 1000);
    assert(eject_song("/media/REKORDBOX/Music/Long.mp3", 4) && eject_seen.tries_then >= 4); // another Eject counts from the start
    oa_orig = was;
    unlink(eject_file);
    puts("a long analysis is stopped when its drive is being ejected: PASS");
}

int main(void) {
    char setting_template[] = "/tmp/enginex-analysis-setting-XXXXXX";
    int setting_fd = mkstemp(setting_template);
    assert(setting_fd >= 0);
    close(setting_fd);
    snprintf(settings_file, sizeof settings_file, "%s", setting_template);
    assert(!oa_bgx_enabled());
    write_setting("engine");
    assert(!oa_bgx_enabled());
    write_setting("beatgridx");
    assert(oa_bgx_enabled());
    write_setting("invalid");
    assert(!oa_bgx_enabled());

    // The reply the hook accepts is what INTERFACE.md says: 68-byte trackData, a native beat blob and an overview of
    // 1024 bins in the stored format. The parser used to take any trackData of 20 bytes or more, any overview of 27
    // bytes or more and any beatData, including none.
    static uchar track[80], beats[TEST_BEATS_LEN], overview[TEST_OV_LEN]; // 80: the wrong lengths below read past 68
    make_track(track);
    make_beats(beats);
    make_overview(overview);
    static char body[8192];
    size_t off = make_reply(body, 128.0, track, beats, sizeof beats, overview);
    struct oa_perf parsed = {0};
    char *owned = malloc(off);
    assert(owned);
    memcpy(owned, body, off);
    assert(oa_read_perf_buffer(owned, off, &parsed));
    assert(parsed.bpm == 128.0 && parsed.len[0] == 68 && parsed.len[1] == sizeof beats && parsed.len[2] == sizeof overview);
    free(owned);
    {
        static uchar bad_ov[24 + 3 * 2048 + 3], bad_beats[TEST_BEATS_LEN];
        assert(accepts(track, 68, beats, sizeof beats, overview, sizeof overview, 128.0));
        assert(accepts(track, 68, beats, 25, overview, sizeof overview, 128.0)); // the header and a grid's count: the least
        // trackData is 68 bytes
        static const size_t wrong_track_lens[] = {0, 1, 19, 20, 21, 36, 67, 69, 80};
        for (size_t i = 0; i < sizeof wrong_track_lens / sizeof wrong_track_lens[0]; i++)
            assert(!accepts(track, wrong_track_lens[i], beats, sizeof beats, overview, sizeof overview, 128.0));
        // a native beat blob, not nothing and not a stub
        assert(!accepts(track, 68, beats, 0, overview, sizeof overview, 128.0));
        assert(!accepts(track, 68, beats, 4, overview, sizeof overview, 128.0));
        assert(!accepts(track, 68, beats, 24, overview, sizeof overview, 128.0));
        memcpy(bad_beats, beats, sizeof beats);
        memset(bad_beats, 0, 8); // a sample rate of 0
        assert(!accepts(track, 68, bad_beats, sizeof bad_beats, overview, sizeof overview, 128.0));
        memcpy(bad_beats, beats, sizeof beats);
        bad_beats[0] = 0xff; // a NaN sample rate
        bad_beats[1] = 0xf8;
        assert(!accepts(track, 68, bad_beats, sizeof bad_beats, overview, sizeof overview, 128.0));
        // an overview of 1024 bins whose header and length agree
        assert(!accepts(track, 68, beats, sizeof beats, overview, 27, 128.0));
        assert(!accepts(track, 68, beats, sizeof beats, overview, sizeof overview - 1, 128.0)); // short of its trailer
        make_overview_n(bad_ov, 1023);
        assert(!accepts(track, 68, beats, sizeof beats, bad_ov, 24 + 3 * 1023 + 3, 128.0)); // consistent, but not 1024
        make_overview_n(bad_ov, 2048);
        assert(!accepts(track, 68, beats, sizeof beats, bad_ov, 24 + 3 * 2048 + 3, 128.0));
        make_overview_n(bad_ov, 0);
        assert(!accepts(track, 68, beats, sizeof beats, bad_ov, 27, 128.0));
        memcpy(bad_ov, overview, sizeof overview);
        bad_ov[15] ^= 1; // the two bin counts disagree
        assert(!accepts(track, 68, beats, sizeof beats, bad_ov, sizeof overview, 128.0));
        // a header count that only equals the length after 24 + 3 * n + 3 wraps modulo 2^64 (3 is invertible there)
        {
            uint64_t wrapped = 3073ull * 0xaaaaaaaaaaaaaaabull; // 3 * wrapped == 3073 (mod 2^64); 3073 is not a multiple of 3
            uchar odd_ov[3100];
            memset(odd_ov, 0, sizeof odd_ov);
            for (int k = 0; k < 8; k++) odd_ov[k] = odd_ov[8 + k] = (uchar)(wrapped >> (56 - 8 * k));
            assert(24 + 3 * wrapped + 3 == 3100); // the sum does wrap to the length
            uint64_t bins_out = 0;
            assert(!oa_bgx_overview_bins((const char *)odd_ov, sizeof odd_ov, &bins_out));
            assert(!accepts(track, 68, beats, sizeof beats, odd_ov, sizeof odd_ov, 128.0));
            assert(oa_bgx_overview_bins((const char *)overview, sizeof overview, &bins_out) && bins_out == 1024);
        }
        // the BPM
        assert(!accepts(track, 68, beats, sizeof beats, overview, sizeof overview, 0.0));
        assert(!accepts(track, 68, beats, sizeof beats, overview, sizeof overview, -1.0));
        assert(!accepts(track, 68, beats, sizeof beats, overview, sizeof overview, 1000.0));
        assert(!accepts(track, 68, beats, sizeof beats, overview, sizeof overview, NAN));
    }

    char socket_template[] = "/tmp/enginex-analysis-sock-XXXXXX";
    int tmp = mkstemp(socket_template);
    assert(tmp >= 0);
    close(tmp);
    unlink(socket_template);
    snprintf(socket_file, sizeof socket_file, "%s", socket_template);
    int listener = socket(AF_UNIX, SOCK_STREAM | SOCK_CLOEXEC, 0);
    assert(listener >= 0);
    struct sockaddr_un addr = {.sun_family = AF_UNIX};
    assert(strlen(socket_file) < sizeof addr.sun_path);
    strcpy(addr.sun_path, socket_file);
    assert(!bind(listener, (struct sockaddr *)&addr, sizeof addr));
    assert(!listen(listener, 1));
    char headers[128];
    snprintf(headers, sizeof headers, "Content-Length: %zu\r\n", off);
    assert(run_request(listener, body, off, headers, 0, &parsed));
    assert(parsed.bpm == 128.0 && parsed.len[1] == sizeof beats);
    free(parsed.buf); // The successful HTTP reply must retain its allocation base.

    assert(!run_request(listener, body, off, "", 0, &parsed));
    assert(!run_request(listener, body, off - 1, headers, 0, &parsed));
    snprintf(headers, sizeof headers, "Content-Length: %zu\r\nTransfer-Encoding: chunked\r\n", off);
    assert(!run_request(listener, body, off, headers, 0, &parsed));

    // v1.1 streams contiguous overview blocks before the unchanged final EXPF.
    {
        static char streamed[16384], stream_runner[512];
        size_t streamed_len = make_stream_reply(streamed, 128.0, track, beats, sizeof beats, overview);
        struct response_server srv = {.fd = listener, .body = streamed, .len = streamed_len,
                                      .headers = "Content-Type: application/x-enginex-expf-stream\r\nTransfer-Encoding: chunked\r\n"};
        uchar prefs[16] = {0};
        write_setting("beatgridx");
        oa_activate = stub_activate;
        oa_make_bytes = stub_make_bytes;
        oa_meta = &qt_meta;
        oa_log_path = "/dev/null";
        use_fake_clock(150000);
        clear_recs();
        pthread_t stream_thread;
        assert(!pthread_create(&stream_thread, NULL, serve_response, &srv));
        assert(oa_bgx_replay(stream_runner, "/media/USB/Music/song.wav", prefs));
        assert(!pthread_join(stream_thread, NULL));
        assert(count_sig(OA_STARTED) == 1 && count_sig(OA_OVERVIEW) == 2 && count_sig(OA_OVERVIEW_RGB) == 2);
        assert(first_sig(OA_STARTED) > first_sig(OA_OVERVIEW_RGB));
        // The early pieces cannot complete or advance the analysis: no progress value (stock never reaches 1.0 before
        // its final trackData either), no trackData and no grid before the loader settle point.
        assert(count_sig(OA_PROGRESS_SIG) == 0 && first_sig(OA_TRACK) > first_sig(OA_STARTED) &&
               first_sig(OA_BEATS) > first_sig(OA_STARTED) && first_sig(OA_TRACK) < first_sig(OA_BEATS) &&
               recs[nrecs - 3].sig == OA_TRACK);
        assert(count_sig(OA_DONE) == 1 && recs[nrecs - 2].sig == OA_DONE && recs[nrecs - 2].val == 128.0);
        assert(recs[first_sig(OA_OVERVIEW)].at == 150000);
        use_real_clock();
    }

    // The same stream sent the way the service sends it, one HTTP chunk per record flushed one by one, and read in
    // whatever pieces the socket hands over: reads that end between a chunk's CR and LF, and byte by byte. The hook
    // takes the whole stream each time; a reader that wants the CRLF in one read gives up in the middle and lets
    // stock Engine analyse a track whose strip was already half drawn from the service.
    for (int split = 1; split <= 2; split++) {
        static char pieces[16384], pieces_runner[512];
        size_t pieces_len = make_stream_reply(pieces, 128.0, track, beats, sizeof beats, overview);
        struct response_server srv = {.fd = listener, .body = pieces, .len = pieces_len,
                                      .headers = "Content-Type: application/x-enginex-expf-stream\r\nTransfer-Encoding: chunked\r\n",
                                      .per_record = 1, .split = split};
        uchar prefs[16] = {0};
        write_setting("beatgridx");
        oa_activate = stub_activate;
        oa_make_bytes = stub_make_bytes;
        oa_meta = &qt_meta;
        oa_log_path = "/dev/null";
        use_fake_clock(150000);
        clear_recs();
        pthread_t piece_thread;
        assert(!pthread_create(&piece_thread, NULL, serve_response, &srv));
        assert(oa_bgx_replay(pieces_runner, "/media/USB/Music/song.wav", prefs));
        assert(!pthread_join(piece_thread, NULL));
        assert(count_sig(OA_OVERVIEW) == 2 && count_sig(OA_OVERVIEW_RGB) == 2);
        assert(count_sig(OA_STARTED) == 1 && count_sig(OA_DONE) == 1 && recs[nrecs - 2].sig == OA_DONE &&
               recs[nrecs - 2].val == 128.0);
        use_real_clock();
    }

    // One time budget with the service. A long track takes longer than the request's own deadline (the service allows
    // 380 s for an hour, the deck used to stop at 120 s whatever came in): while records keep arriving the stream
    // lives, however long it has run. Here the decode runs 3 x 180 ms on the fake clock against a deadline of 500 ms
    // and a stall limit of 200 ms. A stream that goes silent for longer than the stall limit is given up, with the
    // connection still open: the strip pieces are all that went out and stock takes the track.
    for (int stall = 0; stall < 2; stall++) {
        static char slow[16384], slow_runner[512];
        size_t slow_len = make_stream_reply(slow, 128.0, track, beats, sizeof beats, overview);
        struct response_server srv = {.fd = listener, .body = slow, .len = slow_len,
                                      .headers = "Content-Type: application/x-enginex-expf-stream\r\nTransfer-Encoding: chunked\r\n",
                                      .per_record = 1, .split = 1, .gap_ms = 180,
                                      .stop_after = stall ? 1 : 0, .stall_ms = stall ? 1000 : 0};
        uchar prefs[16] = {0};
        write_setting("beatgridx");
        oa_activate = stub_activate;
        oa_make_bytes = stub_make_bytes;
        oa_meta = &qt_meta;
        oa_log_path = "/dev/null";
        use_fake_clock(150000);
        clear_recs();
        pthread_t slow_thread;
        assert(!pthread_create(&slow_thread, NULL, serve_response, &srv));
        int taken = oa_bgx_replay(slow_runner, "/media/USB/Music/song.wav", prefs);
        assert(!pthread_join(slow_thread, NULL));
        assert(fake_now() >= 150000 + (stall ? 180 + 1000 : 3 * 180) && 3 * 180 > test_timeout_ms);
        if (stall) {
            assert(!taken && nrecs == count_sig(OA_OVERVIEW) + count_sig(OA_OVERVIEW_RGB));
        } else {
            assert(taken && count_sig(OA_DONE) == 1 && recs[nrecs - 2].val == 128.0);
        }
        use_real_clock();
    }

    // Every bin goes to Engine once. Early pieces that stop short of the whole strip leave the rest to the hook, which
    // sends the bins after them, not the strip again from its first bin (Engine would hold 1,024 plus the early bins).
    for (int early = 256; early <= 1000; early += 744) {
        static char part[16384], part_runner[512];
        size_t part_len = make_partial_stream_reply(part, 128.0, track, beats, sizeof beats, overview, (uint64_t)early);
        struct response_server srv = {.fd = listener, .body = part, .len = part_len,
                                      .headers = "Content-Type: application/x-enginex-expf-stream\r\nTransfer-Encoding: chunked\r\n",
                                      .per_record = 1, .split = 0};
        uchar prefs[16] = {0};
        write_setting("beatgridx");
        oa_activate = stub_activate;
        oa_make_bytes = stub_make_bytes;
        oa_meta = &qt_meta;
        oa_log_path = "/dev/null";
        use_fake_clock(150000);
        clear_recs();
        pthread_t part_thread;
        assert(!pthread_create(&part_thread, NULL, serve_response, &srv));
        assert(oa_bgx_replay(part_runner, "/media/USB/Music/song.wav", prefs));
        assert(!pthread_join(part_thread, NULL));
        static uchar got[3 * TEST_BINS + 3 * 8];
        size_t ngot = 0;
        for (int i = 0; i < nrecs; i++) {
            if (recs[i].sig != OA_OVERVIEW) continue;
            uint64_t n = 0;
            for (int k = 0; k < 8; k++) n = n << 8 | recs[i].data[k];
            assert(n && recs[i].len == 24 + 3 * n + 3 && ngot + 3 * n <= sizeof got);
            memcpy(got + ngot, recs[i].data + 24, 3 * n);
            ngot += 3 * n;
        }
        assert(ngot == 3 * TEST_BINS && !memcmp(got, overview + 24, 3 * TEST_BINS)); // each bin once, in order
        assert(count_sig(OA_DONE) == 1 && recs[nrecs - 2].sig == OA_DONE && recs[nrecs - 2].val == 128.0);
        use_real_clock();
    }

    // A stream that dies after some overview pieces, or after its final record but before the closing chunk, leaves
    // stock Engine to analyse the track (the request fails). What the early pieces already told Engine must leave it
    // free to do that: only strip pieces went out, no start, no progress, no result, no end. And no payload leaks.
    for (int mode = 0; mode < 2; mode++) {
        static char dying[16384], dying_runner[512];
        size_t dying_len = make_stream_reply(dying, 128.0, track, beats, sizeof beats, overview);
        struct response_server srv = {.fd = listener, .body = dying, .len = dying_len,
                                      .headers = "Content-Type: application/x-enginex-expf-stream\r\nTransfer-Encoding: chunked\r\n",
                                      .per_record = 1, .split = 0, .stop_after = mode == 0 ? 1 : 0, .no_terminator = mode == 1};
        uchar prefs[16] = {0};
        write_setting("beatgridx");
        oa_activate = stub_activate;
        oa_make_bytes = stub_make_bytes;
        oa_meta = &qt_meta;
        oa_log_path = "/dev/null";
        use_fake_clock(150000);
        clear_recs();
        pthread_t dying_thread;
        assert(!pthread_create(&dying_thread, NULL, serve_response, &srv));
        assert(!oa_bgx_replay(dying_runner, "/media/USB/Music/song.wav", prefs)); // stock takes the track
        assert(!pthread_join(dying_thread, NULL));
        assert(count_sig(OA_OVERVIEW) == (mode == 0 ? 1 : 2) && count_sig(OA_OVERVIEW_RGB) == count_sig(OA_OVERVIEW));
        assert(nrecs == count_sig(OA_OVERVIEW) + count_sig(OA_OVERVIEW_RGB)); // nothing else was emitted
        use_real_clock();
    }

    // The peer stays active every 110 ms, but the request expires at 500 ms.
    snprintf(headers, sizeof headers, "Content-Length: %zu\r\n", off);
    assert(!run_request(listener, body, off, headers, 1, &parsed));
    // The replayed overview grows block by block like Engine's own (the maintainer saw an empty bar for the whole
    // loader wait, then the finished strip at once): the first block comes at once, the strip is built over the
    // time left until the loader's end, a late result still takes a visible minimum, and stop ends the build.
    {
        static char runner[512];
        static uchar track[68], ov[TEST_OV_LEN], beats[TEST_BEATS_LEN];
        make_track(track);
        make_overview(ov);
        make_beats(beats);
        struct oa_perf p = {.bpm = 128.0, .part = {(char *)track, (char *)beats, (char *)ov},
                            .len = {sizeof track, sizeof beats, sizeof ov}};
        oa_activate = stub_activate;
        oa_make_bytes = stub_make_bytes;
        oa_meta = &qt_meta;
        oa_log_path = "/dev/null";

        // A fresh replay: nothing was streamed yet (oa_bgx_replay resets these; the tests above left their own values).
        oa_bgx_stream_bins = 0;
        oa_bgx_stream_seen = 0;
        // 512 blocks spread evenly over the 800 ms left: block b at 800 * b / 512, the first at once.
        use_fake_clock(100000);
        clear_recs();
        long long t = fake_now();
        assert(oa_bgx_emit_overview(runner, &p, t + 800));
        int b = 0;
        for (int i = 0; i < nrecs; i++)
            if (recs[i].sig == OA_OVERVIEW) {
                assert(recs[i].at == t + 800 * b / 512);
                b++;
            }
        assert(b == 512 && fake_now() == t + 800 * 511 / 512);
        check_blocks(ov, beats, sizeof beats);
        assert(*(float *)(runner + OA_PROGRESS) == 1.0f);

        // stopBeatDetection() 200 ms in: the build ends there, with the blocks that were due before it.
        clear_recs();
        t = fake_now();
        fake_stop_runner = runner;
        fake_stop_at = t + 200;
        assert(!oa_bgx_emit_overview(runner, &p, t + 800));
        assert(count_sig(OA_OVERVIEW) == 128 && fake_now() == t + 200); // blocks 0..127 are due before 200 ms
        runner[OA_STOP] = 0;
        fake_stop_runner = NULL;

        // Not in the stored format: one whole block, as before.
        clear_recs();
        struct oa_perf odd = p;
        odd.len[2] = 27;
        assert(oa_bgx_emit_overview(runner, &odd, fake_now() + 800));
        assert(count_sig(OA_OVERVIEW) == 1 && recs[first_sig(OA_OVERVIEW)].len == 27 && count_sig(OA_OVERVIEW_RGB) == 1);
        use_real_clock();
    }

    // The whole takeover through a real socket: started, trackData, the growing strip, and nothing finishes
    // before the loader's end (the loader resets an analysis that finished earlier).
    {
        static char runner[512];
        static uchar track[68], ov[TEST_OV_LEN], beats[TEST_BEATS_LEN];
        static char big[4096];
        make_track(track);
        make_overview(ov);
        make_beats(beats);
        size_t at = make_reply(big, 128.0, track, beats, sizeof beats, ov);
        char hdr[128];
        snprintf(hdr, sizeof hdr, "Content-Length: %zu\r\n", at);
        write_setting("beatgridx");
        uchar prefs[16] = {0};

        // On the fake clock: the service answers at once. The strip starts at once and fills the loader wait
        // (40 s of audio: OA_LOADER_MS + 1000 ms); nothing finishes before the loader does.
        oa_activate = stub_activate;
        oa_make_bytes = stub_make_bytes;
        oa_meta = &qt_meta;
        oa_log_path = "/dev/null";
        use_fake_clock(200000);
        clear_recs();
        pthread_t server;
        struct response_server srv = {.fd = listener, .body = big, .len = at, .headers = hdr, .drip = 0};
        assert(!pthread_create(&server, NULL, serve_response, &srv));
        long long t = fake_now();
        assert(oa_bgx_replay(runner, "/media/USB/Music/song.wav", prefs));
        assert(!pthread_join(server, NULL));
        assert(recs[0].sig == OA_STARTED && recs[1].sig == OA_TRACK);
        assert(nrecs > 100 && recs[nrecs - 1].sig == OA_FINISHED && recs[nrecs - 2].sig == OA_DONE && recs[nrecs - 3].sig == OA_TRACK);
        assert(recs[nrecs - 2].val == 128.0 && count_sig(OA_STARTED) == 1 && count_sig(OA_DONE) == 1 && count_sig(OA_STOPPED) == 0);
        assert(recs[first_sig(OA_OVERVIEW)].at == t); // the strip is growing from the first moment ...
        assert(recs[nrecs - 2].at == t + OA_LOADER_MS + 1000 && recs[nrecs - 1].at == recs[nrecs - 2].at); // ... and nothing finishes before the loader does
        assert(first_sig(OA_BEATS) < first_sig(OA_OVERVIEW));
        check_blocks(ov, beats, sizeof beats);

        // stopBeatDetection() 600 ms in, during the build: stopped and finished, never done.
        use_fake_clock(300000);
        clear_recs();
        fake_stop_runner = runner;
        fake_stop_at = fake_now() + 600;
        assert(!pthread_create(&server, NULL, serve_response, &srv));
        assert(oa_bgx_replay(runner, "/media/USB/Music/song.wav", prefs));
        assert(!pthread_join(server, NULL));
        assert(recs[nrecs - 1].sig == OA_FINISHED && recs[nrecs - 2].sig == OA_STOPPED);
        assert(count_sig(OA_DONE) == 0 && count_sig(OA_OVERVIEW) > 100 && count_sig(OA_OVERVIEW) < 512);
        runner[OA_STOP] = 0;
        clear_recs();

        // A late reply. The loader runs beside the request, but nothing says it is over when the service ends: the
        // replay keeps a margin after the reply and finishes at max(start + wait, reply + min(wait, 1500 ms)). The
        // strip is built over all of that time, so it grows however late the reply is.
        test_timeout_ms = 60000; // the simulated service time below is far longer than the request's budget
        struct { int seconds; long long service_ms, finish; const char *what; } late[] = {
            {40, 0, 1300, "a reply at once: the loader's end (1300 ms)"},
            {40, 500, 1800, "a reply 500 ms in: a margin of the whole 1300 ms wait after it"},
            {40, 1300, 2600, "a reply exactly at the loader's end: a margin after it"},
            {40, 5000, 6300, "a slow service: the margin after the reply, not the instant it ends"},
            {80, 0, 2300, "a longer track, a reply at once: its loader's end (2300 ms)"},
            {80, 2000, 3500, "the margin is capped at 1500 ms"},
            {80, 3000, 4500, "a reply after the loader's end: still 1500 ms"},
        };
        for (size_t i = 0; i < sizeof late / sizeof late[0]; i++) {
            static uchar track_late[68];
            static char reply_late[4096];
            make_track_secs(track_late, late[i].seconds);
            size_t reply_len = make_reply(reply_late, 128.0, track_late, beats, sizeof beats, ov);
            char hdr_late[128];
            snprintf(hdr_late, sizeof hdr_late, "Content-Length: %zu\r\n", reply_len);
            struct response_server srv_late = {.fd = listener, .body = reply_late, .len = reply_len, .headers = hdr_late,
                                               .drip = 0, .service_ms = late[i].service_ms};
            use_fake_clock(400000);
            clear_recs();
            assert(!pthread_create(&server, NULL, serve_response, &srv_late));
            long long t0 = fake_now();
            assert(oa_bgx_replay(runner, "/media/USB/Music/song.wav", prefs));
            assert(!pthread_join(server, NULL));
            long long begin = t0 + late[i].service_ms, span = late[i].finish - late[i].service_ms;
            if (recs[nrecs - 2].sig != OA_DONE || recs[nrecs - 2].at != t0 + late[i].finish ||
                recs[first_sig(OA_OVERVIEW)].at != begin) {
                fprintf(stderr, "%s: done at %lld, first block at %lld; want %lld and %lld\n", late[i].what,
                        recs[nrecs - 2].at - t0, recs[first_sig(OA_OVERVIEW)].at - t0, late[i].finish, late[i].service_ms);
                assert(0);
            }
            int blk = 0;
            for (int k = 0; k < nrecs; k++)
                if (recs[k].sig == OA_OVERVIEW) {
                    assert(recs[k].at == begin + span * blk / 512); // the strip fills the whole time
                    blk++;
                }
            assert(blk == 512);
        }
        // Same 80 s track as the late v1 control above. Only a fully painted v1.1 strip gets the
        // short margin; even one missing bin keeps the v1 margin. Never beat the loader's deadline.
        const struct { int bins; long long service_ms, finish; } streams[] = {
            {TEST_BINS,     5000, 5150},
            {TEST_BINS,      500, OA_LOADER_MS + 2000},
            {TEST_BINS,     2250, 2400}, // reply just before the 2300 ms deadline: keep all 150 ms
            {TEST_BINS - 1, 5000, 6500},
        };
        static uchar stream_track[68];
        static char stream_body[16384];
        make_track_secs(stream_track, 80);
        for (size_t i = 0; i < sizeof streams / sizeof streams[0]; i++) {
            size_t len = streams[i].bins == TEST_BINS
                ? make_stream_reply(stream_body, 128.0, stream_track, beats, sizeof beats, ov)
                : make_partial_stream_reply(stream_body, 128.0, stream_track, beats, sizeof beats, ov, streams[i].bins);
            struct response_server stream = {
                .fd = listener, .body = stream_body, .len = len, .per_record = 1, .service_ms = streams[i].service_ms,
                .headers = "Content-Type: application/x-enginex-expf-stream\r\nTransfer-Encoding: chunked\r\n"
            };
            use_fake_clock(400000);
            clear_recs();
            long long t0 = fake_now();
            assert(!pthread_create(&server, NULL, serve_response, &stream));
            assert(oa_bgx_replay(runner, "/media/USB/Music/song.wav", prefs));
            assert(!pthread_join(server, NULL));
            assert(count_sig(OA_DONE) == 1 && recs[nrecs - 2].sig == OA_DONE);
            long long done = recs[nrecs - 2].at - t0;
            if (done != streams[i].finish)
                fprintf(stderr, "%d streamed bins, reply at %lld: done at %lld, want %lld\n",
                        streams[i].bins, streams[i].service_ms, done, streams[i].finish);
            assert(done == streams[i].finish);
        }
        test_timeout_ms = 500;
        clear_recs();

        // stopBeatDetection() while the request is out (the real clock: this is about sockets). The request has up to
        // OA_BGX_TIMEOUT_MS (120 s in production); a stopped load must not sit it out. The hook gives the connection up
        // within its 50 ms step and falls back to stock, which sees the stop.
        {
            use_real_clock();
            test_timeout_ms = 60000;
            clear_recs();
            struct stalled_server stalled = {.fd = listener, .runner = runner};
            pthread_t stalled_thread;
            assert(!pthread_create(&stalled_thread, NULL, serve_stalled, &stalled));
            assert(!oa_bgx_replay(runner, "/media/USB/Music/song.wav", prefs));
            assert(!pthread_join(stalled_thread, NULL));
            assert(!stalled.hook_hung_on); // it closed the connection after the stop, it did not wait for a reply
            assert(nrecs == 0);            // nothing emitted: stock takes the load and finds the stop
            test_timeout_ms = 500;
            runner[OA_STOP] = 0;
        }

        // The same on the real clock, lower bounds only: the replay does wait for the loader's end.
        use_real_clock();
        assert(!pthread_create(&server, NULL, serve_response, &srv));
        long long real0 = oa_bgx_now_ms();
        assert(oa_bgx_replay(runner, "/media/USB/Music/song.wav", prefs));
        assert(!pthread_join(server, NULL));
        assert(oa_bgx_now_ms() - real0 >= OA_LOADER_MS + 1000 && recs[nrecs - 2].sig == OA_DONE && recs[nrecs - 1].sig == OA_FINISHED);
        clear_recs();
    }

    // Loader-state gating via deck-load-state: once QML confirms SongLoaded has settled (+150 ms margin),
    // BeatGridX emits BPM/DONE immediately instead of sitting out the legacy fixed duration timer.
    {
        static char runner[512];
        static uchar track[68], ov[TEST_OV_LEN], beats[TEST_BEATS_LEN];
        static char v1_body[4096], stream_body[16384];
        make_track_secs(track, 320); // legacy oa_settle_deadline would force 8300 ms
        make_overview(ov);
        make_beats(beats);
        size_t v1_len = make_reply(v1_body, 128.0, track, beats, sizeof beats, ov);
        char v1_hdr[128];
        snprintf(v1_hdr, sizeof v1_hdr, "Content-Length: %zu\r\n", v1_len);
        size_t st_len = make_stream_reply(stream_body, 128.0, track, beats, sizeof beats, ov);
        uchar prefs[16] = {0};
        oa_activate = stub_activate;
        oa_make_bytes = stub_make_bytes;
        oa_meta = &qt_meta;
        oa_log_path = "/dev/null";
        write_setting("beatgridx");

        snprintf(deck_state_file, sizeof deck_state_file, "/tmp/test-deck-state-%d", (int)getpid());

        // 1. OA_LOADER_LOADED with loaded_ms + 150 <= reply_ms -> immediate DONE at reply_ms (both v1 and stream v1.1).
        test_timeout_ms = 60000;
        {
            use_fake_clock(500000);
            long long t0 = fake_now();
            char ds[512];
            snprintf(ds, sizeof ds, "ts=%lld\n1 loaded %lld Track One (Mix).flac\n", t0 + 300, t0 + 300);
            write_ds(ds);
            struct response_server srv = {.fd = listener, .body = v1_body, .len = v1_len, .headers = v1_hdr, .service_ms = 600};
            pthread_t server;
            clear_recs();
            assert(!pthread_create(&server, NULL, serve_response, &srv));
            assert(oa_bgx_replay(runner, "/media/USB/Music/Track One (Mix).flac", prefs));
            assert(!pthread_join(server, NULL));
            assert(count_sig(OA_DONE) == 1 && recs[nrecs - 2].sig == OA_DONE);
            assert(recs[nrecs - 2].at == t0 + 600);
            assert(count_sig(OA_OVERVIEW) == 1); // collapsed single block on immediate fast path
            check_blocks_range(ov, beats, sizeof beats, 1, 1);
            clear_recs();
        }
        {
            use_fake_clock(520000);
            long long t0 = fake_now();
            char ds[512];
            snprintf(ds, sizeof ds, "ts=%lld\n2 loaded %lld song.wav\n", t0 + 200, t0 + 200);
            write_ds(ds);
            struct response_server srv = {
                .fd = listener, .body = stream_body, .len = st_len, .per_record = 1, .service_ms = 500,
                .headers = "Content-Type: application/x-enginex-expf-stream\r\nTransfer-Encoding: chunked\r\n"
            };
            pthread_t server;
            clear_recs();
            assert(!pthread_create(&server, NULL, serve_response, &srv));
            assert(oa_bgx_replay(runner, "/media/USB/Music/song.wav", prefs));
            assert(!pthread_join(server, NULL));
            assert(count_sig(OA_DONE) == 1 && recs[nrecs - 2].sig == OA_DONE);
            assert(recs[nrecs - 2].at == t0 + 500);
            clear_recs();
        }

        // 2. OA_LOADER_LOADED with loaded_ms + 150 > reply_ms -> DONE waits until exact loaded_ms + 150.
        {
            use_fake_clock(540000);
            long long t0 = fake_now();
            char ds[512];
            snprintf(ds, sizeof ds, "ts=%lld\n1 loaded %lld song.wav\n", t0 + 200, t0 + 200);
            write_ds(ds);
            struct response_server srv = {.fd = listener, .body = v1_body, .len = v1_len, .headers = v1_hdr, .service_ms = 250};
            pthread_t server;
            clear_recs();
            assert(!pthread_create(&server, NULL, serve_response, &srv));
            assert(oa_bgx_replay(runner, "/media/USB/Music/song.wav", prefs));
            assert(!pthread_join(server, NULL));
            assert(count_sig(OA_DONE) == 1 && recs[nrecs - 2].sig == OA_DONE);
            assert(recs[nrecs - 2].at == t0 + 350);
            clear_recs();
        }

        // 3. OA_LOADER_LOADING transitioning to OA_LOADER_LOADED mid-wait -> DONE at loaded_ms + 150.
        {
            use_fake_clock(560000);
            long long t0 = fake_now();
            char ds[512];
            snprintf(ds, sizeof ds, "ts=%lld\n1 loading %lld song.wav\n", t0, t0);
            write_ds(ds);
            snprintf(fake_load_content, sizeof fake_load_content, "ts=%lld\n1 loaded %lld song.wav\n", t0 + 350, t0 + 350);
            fake_load_at = t0 + 350;
            struct response_server srv = {.fd = listener, .body = v1_body, .len = v1_len, .headers = v1_hdr, .service_ms = 200};
            pthread_t server;
            clear_recs();
            assert(!pthread_create(&server, NULL, serve_response, &srv));
            assert(oa_bgx_replay(runner, "/media/USB/Music/song.wav", prefs));
            assert(!pthread_join(server, NULL));
            assert(count_sig(OA_DONE) == 1 && recs[nrecs - 2].sig == OA_DONE);
            assert(recs[nrecs - 2].at == t0 + 500);
            clear_recs();
        }

        // 4. OA_STOP during OA_LOADER_LOADING wait -> stops within <= 50 ms, emits STOPPED + FINISHED, zero DONE.
        {
            use_fake_clock(580000);
            long long t0 = fake_now();
            char ds[512];
            snprintf(ds, sizeof ds, "ts=%lld\n1 loading %lld song.wav\n", t0, t0);
            write_ds(ds);
            fake_stop_runner = runner;
            fake_stop_at = t0 + 120;
            struct response_server srv = {.fd = listener, .body = v1_body, .len = v1_len, .headers = v1_hdr, .service_ms = 50};
            pthread_t server;
            clear_recs();
            assert(!pthread_create(&server, NULL, serve_response, &srv));
            assert(oa_bgx_replay(runner, "/media/USB/Music/song.wav", prefs));
            assert(!pthread_join(server, NULL));
            assert(count_sig(OA_DONE) == 0);
            assert(recs[nrecs - 1].sig == OA_FINISHED && recs[nrecs - 2].sig == OA_STOPPED);
            assert(recs[nrecs - 1].at - (t0 + 120) <= 50);
            runner[OA_STOP] = 0;
            fake_stop_runner = NULL;
            clear_recs();
        }

        // 5. OA_LOADER_NONDECK: waits up to started_ms + 250 when reply is fast, or emits immediately when >= 250.
        {
            use_fake_clock(600000);
            long long t0 = fake_now();
            char ds[512];
            snprintf(ds, sizeof ds, "ts=%lld\n", t0);
            write_ds(ds);
            struct response_server srv = {.fd = listener, .body = v1_body, .len = v1_len, .headers = v1_hdr, .service_ms = 50};
            pthread_t server;
            clear_recs();
            assert(!pthread_create(&server, NULL, serve_response, &srv));
            assert(oa_bgx_replay(runner, "/media/USB/Music/batch_preview.wav", prefs));
            assert(!pthread_join(server, NULL));
            assert(count_sig(OA_DONE) == 1 && recs[nrecs - 2].at == t0 + 250);
            clear_recs();
        }
        {
            use_fake_clock(620000);
            long long t0 = fake_now();
            char ds[512];
            snprintf(ds, sizeof ds, "ts=%lld\n1 loaded %lld other.wav\n", t0, t0);
            write_ds(ds);
            struct response_server srv = {.fd = listener, .body = v1_body, .len = v1_len, .headers = v1_hdr, .service_ms = 400};
            pthread_t server;
            clear_recs();
            assert(!pthread_create(&server, NULL, serve_response, &srv));
            assert(oa_bgx_replay(runner, "/media/USB/Music/batch_preview.wav", prefs));
            assert(!pthread_join(server, NULL));
            assert(count_sig(OA_DONE) == 1 && recs[nrecs - 2].at == t0 + 400);
            clear_recs();
        }

        // 6. OA_LOADER_LOADING that never finishes -> caps cleanly at legacy fallback instead of hanging.
        {
            use_fake_clock(640000);
            long long t0 = fake_now();
            static uchar track40[68];
            make_track_secs(track40, 40); // deadline = t0 + OA_LOADER_MS + 1000 = t0 + 1300
            size_t t40_len = make_reply(v1_body, 128.0, track40, beats, sizeof beats, ov);
            char t40_hdr[128];
            snprintf(t40_hdr, sizeof t40_hdr, "Content-Length: %zu\r\n", t40_len);
            char ds[512];
            snprintf(ds, sizeof ds, "ts=%lld\n1 loading %lld song40.wav\n", t0, t0);
            write_ds(ds);
            struct response_server srv = {.fd = listener, .body = v1_body, .len = t40_len, .headers = t40_hdr, .service_ms = 100};
            pthread_t server;
            clear_recs();
            assert(!pthread_create(&server, NULL, serve_response, &srv));
            assert(oa_bgx_replay(runner, "/media/USB/Music/song40.wav", prefs));
            assert(!pthread_join(server, NULL));
            assert(count_sig(OA_DONE) == 1 && recs[nrecs - 2].at == t0 + 100 + OA_LOADER_MS + 1000);
            clear_recs();
        }

        test_timeout_ms = 500;
        unlink(deck_state_file);
        deck_state_file[0] = '\0';
        use_real_clock();
    }
    close(listener);
    unlink(socket_file);
    unlink(settings_file);

    // The loader settle is counted from the start of the request, not from its reply: the loader runs beside
    // the request, so a service that took longer than the wait has already outlasted the loader and must not
    // wait a second time (the first-load takeover used to take the service time plus the whole wait).
    // On the fake clock every wait is exact.
    {
        static char runner[512]; // the BeatDetectionRunner object: OA_STOP is one byte of it
        uchar short_track[16] = {0x40, 0xe5, 0x88, 0x80, 0, 0, 0, 0}; // 44100 Hz, 0 samples: the wait is OA_LOADER_MS
        use_fake_clock(500000);
        long long t = fake_now();
        assert(oa_settle_since(runner, (const char *)short_track, 16, t - 5000)); // started long ago: no wait
        assert(fake_now() == t);
        assert(oa_settle_since(runner, (const char *)short_track, 16, t - 200)); // 200 of 300 ms already passed
        assert(fake_now() == t + 100);
        t = fake_now();
        assert(oa_settle(runner, (const char *)short_track, 16)); // the plain call still waits the whole time
        assert(fake_now() == t + OA_LOADER_MS);
        runner[OA_STOP] = 1; // stopBeatDetection(): the replay gives way to stock at once
        t = fake_now();
        assert(!oa_settle_since(runner, (const char *)short_track, 16, t));
        assert(fake_now() == t);
        runner[OA_STOP] = 0;
        // stopBeatDetection() 120 ms into the wait: it is seen at the next 50 ms step, 150 ms in, not at the end
        fake_stop_runner = runner;
        fake_stop_at = t + 120;
        assert(!oa_settle(runner, (const char *)short_track, 16));
        assert(fake_now() == t + 150);
        runner[OA_STOP] = 0;
        fake_stop_runner = NULL;

        // The real clock sleeps at least what was asked (a lower bound holds on any host).
        use_real_clock();
        t = oa_bgx_now_ms();
        assert(oa_settle(runner, (const char *)short_track, 16));
        assert(oa_bgx_now_ms() - t >= OA_LOADER_MS - 2);
    }
    // A damaged trackData header (an infinite or NaN length, a sample count beyond any file) must neither
    // overflow nor wrap the loader wait: it is clamped as a double before it becomes an integer, then capped at 90 s.
    {
        struct { double rate; uint64_t samples; long long want; const char *what; } cases[] = {
            {44100.0, 44100ull * 40, OA_LOADER_MS + 1000, "40 s"},
            {44100.0, 0, OA_LOADER_MS, "no samples"},
            {44100.0, 44100ull * 14400, 90000, "four hours: the 90 s cap"},
            {44100.0, 44100ull * 100000000, 90000, "beyond 32 bits of milliseconds (wrapped negative on armhf)"},
            {1.0, UINT64_MAX, 90000, "every bit set"},
            {5e-324, 1, 90000, "a rate so small the length is infinite"},
            {0.0, 44100ull * 40, OA_LOADER_MS, "rate zero"},
            {-44100.0, 44100ull * 40, OA_LOADER_MS, "negative rate"},
            {NAN, 44100ull * 40, OA_LOADER_MS, "NaN rate"},
            {INFINITY, 44100ull * 40, OA_LOADER_MS, "infinite rate"},
        };
        for (size_t i = 0; i < sizeof cases / sizeof cases[0]; i++) {
            uchar head[16];
            uint64_t bits;
            memcpy(&bits, &cases[i].rate, 8);
            for (int k = 0; k < 8; k++) {
                head[k] = (uchar)(bits >> (56 - 8 * k));
                head[8 + k] = (uchar)(cases[i].samples >> (56 - 8 * k));
            }
            long long got = oa_settle_deadline((const char *)head, 16, 1000) - 1000;
            if (got != cases[i].want) {
                fprintf(stderr, "settle wait for %s: %lld ms, want %lld\n", cases[i].what, got, cases[i].want);
                assert(0);
            }
        }
        assert(oa_settle_deadline("", 0, 1000) == 1000 + OA_LOADER_MS); // no header at all
    }
    // Issue #460: oa_deck_loader_state must match extensionless stems and inMusicTempFiles
    // <id>_<name> copies so deck-state gating never misses a live load and falls back to the 6s timer.
    {
        snprintf(deck_state_file, sizeof deck_state_file, "/tmp/test-deck-state-460-%d", (int)getpid());
        long long lms = 0;
        write_ds("ts=1000\n1 loaded 1000 f-124-180s\n");
        assert(oa_deck_loader_state("/media/USB/Music/f-124-180s.wav", 900, 1050, &lms) == OA_LOADER_LOADED);
        assert(lms == 1000);
        write_ds("ts=1200\n2 loaded 1200 Track Name.mp3\n");
        assert(oa_deck_loader_state("/data/inMusicTempFiles/42_Track Name.mp3", 1100, 1250, &lms) == OA_LOADER_LOADED);
        assert(lms == 1200);
        unlink(deck_state_file);
        deck_state_file[0] = '\0';
    }
    test_analysis_priority();
    test_an_eject_stops_a_long_analysis();
    puts("analysis takeover contract: PASS");
    return 0;
}
