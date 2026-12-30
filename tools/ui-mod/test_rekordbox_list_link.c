/* The small waveforms in the list of a rekordbox stick in a linked deck (rekordbox_browse.h, rekordbox_list_link.h),
 * against a stand-in for Engine's SQLite and for this deck's service.
 * Build on Linux (x86_64, arm64 or armhf):
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror -Wno-unused-function -pthread tools/ui-mod/test_rekordbox_list_link.c -o test_rekordbox_list_link
 */
#define _GNU_SOURCE
#include <assert.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <time.h>
#include <unistd.h>

#include "rekordbox_list_link.h"

#define NET "net://aaaa0001-1111-2222-3333-444455556666/RB STICK/Engine Library/Database2/m.db"

// ---- the service ----
enum { PICTURE, NONE, SILENT, REFUSED, LATER, SLOW };
static int mode, asked;
static char last_body[1024];
static uint8_t tone = 40; // the first byte of every entry of the next picture

static void *serve(void *arg) {
    const int ls = (int)(intptr_t)arg;
    for (;;) {
        const int c = accept(ls, NULL, NULL);
        if (c < 0) return NULL;
        char req[2048];
        size_t have = 0;
        char *body = NULL;
        while (have < sizeof req - 1) {
            const ssize_t n = read(c, req + have, sizeof req - 1 - have);
            if (n <= 0) break;
            have += (size_t)n;
            req[have] = 0;
            const char *len = strstr(req, "Content-Length: ");
            body = strstr(req, "\r\n\r\n");
            if (body && len && strlen(body + 4) >= (size_t)atoi(len + 16)) break;
        }
        assert(body && !strncmp(req, "POST /v1/enginex/rekordbox/list-waves ", 38));
        snprintf(last_body, sizeof last_body, "%s", body + 4);
        const int how = __atomic_load_n(&mode, __ATOMIC_SEQ_CST);
        __atomic_fetch_add(&asked, 1, __ATOMIC_SEQ_CST);
        if (how == SILENT) continue; // held open, never answered
        if (how == REFUSED || how == LATER) {
            const char *head = how == REFUSED ? "HTTP/1.1 404 Not Found\r\nContent-Length: 2\r\n\r\n{}" : "HTTP/1.1 429 Too Many Requests\r\nContent-Length: 2\r\n\r\n{}";
            (void)!write(c, head, strlen(head));
            close(c);
            continue;
        }
        if (how == SLOW) usleep(60000);
        const long long id = atoll(strstr(last_body, "\"ids\":[") + 7);
        static uint8_t out[6 + 9 + SC_RBB_RAW_LEN];
        size_t n = 6 + 9;
        memcpy(out, "RBLW1", 5);
        out[5] = 1;
        for (int i = 0; i < 8; i++) out[6 + i] = (uint8_t)((uint64_t)id >> (8 * i));
        out[14] = how == NONE ? 0 : 1;
        if (how != NONE) {
            memset(out + n, 0, SC_RBB_RAW_LEN);
            out[n + 6] = 4, out[n + 14] = 4; // 1024 entries
            for (int i = 0; i < 1024; i++) out[n + 24 + 3 * i] = tone, out[n + 25 + 3 * i] = (uint8_t)i;
            n += SC_RBB_RAW_LEN;
        }
        char head[128];
        const int h = snprintf(head, sizeof head, "HTTP/1.1 200 OK\r\nContent-Length: %zu\r\nConnection: close\r\n\r\n", n);
        (void)!write(c, head, (size_t)h);
        (void)!write(c, out, n);
        close(c);
    }
}

// ---- Engine's SQLite ----
struct row {
    const char *file;
    int64_t id, origin;
    const void *stored; // overviewWaveFormData in the library
    int stored_len;
};
static const char *const names[] = {"id", "isAnalyzed", "overviewWaveFormData", "pdbImportKey"};
static const void *col_blob(void *s, int c) { return c == 2 ? ((struct row *)s)->stored : NULL; }
static int col_bytes(void *s, int c) { return c == 2 ? ((struct row *)s)->stored_len : 0; }
static int col_int(void *s, int c) { return c == 0 ? (int)((struct row *)s)->id : c == 3 ? (int)((struct row *)s)->origin : 0; }
static long long col_int64(void *s, int c) { return col_int(s, c); }
static int col_type(void *s, int c) { return c == 2 ? (((struct row *)s)->stored ? 4 : 5) : 1; }
static int col_count(void *s) { (void)s; return 4; }
static const char *col_name(void *s, int c) { (void)s; return names[c]; }
static void *db_handle(void *s) { return (void *)((struct row *)s)->file; }
static const char *statement_sql(void *s) { (void)s; return "SELECT id, isAnalyzed, overviewWaveFormData, pdbImportKey FROM Track WHERE id = ?"; }
static const char *db_filename(void *db, const char *name) { (void)name; return db; }
static const char *library_uuid = "7f3c2a10-0000-4000-8000-000000000001";
static int queries;
static int reopen_during_uuid;
static int fake_exec(void *db, const char *sql, int (*cb)(void *, int, char **, char **), void *arg, char **err) {
    (void)db, (void)err;
    assert(!strcmp(sql, "SELECT uuid FROM Information LIMIT 1"));
    queries++;
    if (reopen_during_uuid) { reopen_during_uuid = 0; sc_rbb_link_opened(); }
    if (!library_uuid) return 0; // a missing library row
    char *v = (char *)library_uuid, *n = "uuid";
    return cb(arg, 1, &v, &n);
}

static int picture_during_reopen(const char *db, const char *uuid, uint64_t epoch, int64_t id, uint8_t raw[SC_RBB_RAW_LEN]) {
    (void)db; (void)uuid; (void)epoch; (void)id;
    memset(raw, 0, SC_RBB_RAW_LEN);
    sc_rbb_link_opened();
    return SC_RBB_ASK_PICTURE;
}

static long long ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return t.tv_sec * 1000LL + t.tv_nsec / 1000000;
}

// What Engine's list does with a row: isAnalyzed, then the overview's type, length and bytes. 1: it has its picture.
static int drawn(struct row *r, int want_tone) {
    const int analysed = sc_rbb_column_int_hook(r, 1);
    const long long analysed64 = sc_rbb_column_int64_hook(r, 1);
    const int type = sc_rbb_column_type_hook(r, 2);
    const int bytes = sc_rbb_column_bytes_hook(r, 2);
    const uint8_t *blob = sc_rbb_column_blob_hook(r, 2);
    if (!analysed) {
        assert(!analysed64);
        if (!r->stored) assert(type == 5 && !bytes && !blob);
        return 0;
    }
    assert(analysed64 == 1 && type == 4 && blob);
    if (r->stored) {
        assert(bytes == r->stored_len && blob == r->stored); // the library's own stays
    } else {
        assert(bytes == SC_RBB_BLOB_LEN);
        assert(blob[11 + 24] == (uint8_t)want_tone && blob[11 + 25 + 3 * 7] == 7);
    }
    return 1;
}

static void name_thread(const char *n) { assert(!prctl(PR_SET_NAME, n, 0, 0, 0)); }
static int count(void) { return __atomic_load_n(&asked, __ATOMIC_SEQ_CST); }
static void answer(int how) { __atomic_store_n(&mode, how, __ATOMIC_SEQ_CST); }

struct other {
    const char *thread;
    struct row row;
    int got;
};
static void *on_thread(void *arg) {
    struct other *o = arg;
    name_thread(o->thread);
    o->got = drawn(&o->row, tone);
    return NULL;
}
static int on(const char *thread, int64_t id, const char *file) {
    struct other o = {thread, {file, id, 1, NULL, 0}, -1};
    pthread_t t;
    assert(!pthread_create(&t, NULL, on_thread, &o) && !pthread_join(t, NULL));
    return o.got;
}

// The picture the hook makes from a stick's ANLZ files and the one the service makes for a linked deck
// (pkg/bridge/listwave.go, whose test reads the same files) are one. Run from the repository's root.
static void same_picture_as_the_service(void) {
    static const struct { const char *name, *dur; uint32_t sr; } cases[] = {
        {"bands", "200.123", 44100}, {"colour", "361.700", 48000}, {"fine", "95.001", 44100},
        {"detail", "412.345", 96000}, {"mono", "0.000", 44100}, {"short", "12.5", 22050}};
    for (unsigned i = 0; i < sizeof cases / sizeof *cases; i++) {
        uint8_t blob[SC_RBB_BLOB_LEN], want[SC_RBB_RAW_LEN], mono;
        char ap[64], file[128];
        int ok;
        const double dur = sc_rbb_parse_nonneg_double(cases[i].dur, &ok);
        snprintf(ap, sizeof ap, "/%s.DAT", cases[i].name);
        snprintf(file, sizeof file, "tools/ui-mod/testdata/listwave/%s.overview", cases[i].name);
        FILE *f = fopen(file, "rb");
        assert(ok && f && fread(want, 1, sizeof want, f) == sizeof want && !fclose(f));
        assert(sc_rbb_build_from_anlz("tools/ui-mod/testdata/listwave", ap, dur, cases[i].sr, blob, &mono));
        assert(!memcmp(blob + 11, want, sizeof want));
    }
    printf("list-link: the hook's picture and the service's are held to the same files: PASS\n");
}

static int starts_ahead;
static int begin_ahead(void) {
    if (++starts_ahead == 1) return 0; // first pthread_create would fail
    pthread_t t;
    assert(!pthread_create(&t, NULL, sc_rbb_ahead_run, NULL) && !pthread_detach(t));
    return 1;
}

// The screen thread's read of a row: answered from memory only. 1: it has its picture.
struct screen_read {
    int64_t id;
    const char *file;
    int got;
    long long ms;
};
static void *screen_thread(void *arg) {
    struct screen_read *s = arg;
    name_thread("EMain");
    struct row r = {s->file, s->id, 1, NULL, 0};
    const long long t0 = ms();
    s->got = drawn(&r, tone);
    s->ms = ms() - t0;
    return NULL;
}
static struct screen_read on_screen(int64_t id, const char *file) {
    struct screen_read s = {id, file, -1, 0};
    pthread_t t;
    assert(!pthread_create(&t, NULL, screen_thread, &s) && !pthread_join(t, NULL));
    return s;
}

int main(void) {
    same_picture_as_the_service();
    char dir[] = "/tmp/rbllXXXXXX", sock[64];
    assert(mkdtemp(dir));
    snprintf(sock, sizeof sock, "%s/s", dir);
    struct sockaddr_un a = {.sun_family = AF_UNIX};
    snprintf(a.sun_path, sizeof a.sun_path, "%s", sock);
    const int ls = socket(AF_UNIX, SOCK_STREAM, 0);
    assert(ls >= 0 && !bind(ls, (struct sockaddr *)&a, sizeof a) && !listen(ls, 16));
    pthread_t server;
    assert(!pthread_create(&server, NULL, serve, (void *)(intptr_t)ls));
    sc_rbs_ondemand_env_init = 1;
    sc_rbs_ondemand_sock = sock;

    sc_rbb_sq = (struct sc_rbb_sqlite_api){col_blob, col_bytes, col_int, col_int64, col_type, col_count, col_name, db_handle, statement_sql, db_filename};
    name_thread("Thread (pooled)");
    static const char net[] = NET;
    struct row r = {net, 10, 1, NULL, 0};

    // Before the hook has seen a linked library opened, and without a drive of its own, nothing is looked at.
    sc_rbb_link_install(fake_exec);
    assert(!drawn(&r, 0) && count() == 0 && queries == 0);
    sc_rbb_link_opened();

    // A row the other deck has a picture for: one question for all of Engine's column reads.
    answer(PICTURE);
    assert(drawn(&r, 40) && count() == 1 && queries == 1);
    assert(strstr(last_body, "\"db\":\"" NET "\"") && strstr(last_body, "\"uuid\":\"7f3c2a10-0000-4000-8000-000000000001\"") && strstr(last_body, "\"ids\":[10]"));
    assert(drawn(&r, 40) && count() == 1);
    printf("list-link: a linked rekordbox row gets the other deck's overview, asked for once: PASS\n");

    // No picture there: the row stays as it is, and is not asked for again and again.
    answer(NONE);
    struct row none = {net, 11, 1, NULL, 0};
    assert(!drawn(&none, 0) && count() == 2);
    assert(!drawn(&none, 0) && count() == 2);
    // A row rekordbox did not make is never asked for.
    answer(PICTURE);
    struct row own = {net, 12, 0, NULL, 0};
    assert(!drawn(&own, 0) && count() == 2);
    // A row the library already has an overview for keeps it, and is shown.
    static const uint8_t stored[20] = {1, 2, 3};
    struct row filled = {net, 13, 1, stored, sizeof stored};
    assert(drawn(&filled, 0) && count() == 3);
    printf("list-link: no picture, not rekordbox's, or filled already: nothing is made up: PASS\n");

    // Only the list's thread. A LOAD sees the row as it is.
    assert(!on("TrackLoad", 14, net) && !on("J:Importingtrac", 14, net) && count() == 3);
    // The other deck's internal library has nothing of rekordbox's.
    static const char unknown[] = "net://aaaa0001-1111-2222-3333-444455556666/(Unknown)/Engine Library/Database2/m.db";
    struct row internal = {unknown, 14, 1, NULL, 0};
    assert(!drawn(&internal, 0) && count() == 3);
    printf("list-link: LOAD and import threads and internal libraries are left alone: PASS\n");

    // Two threads read one row at once: one question, and both have the answer.
    answer(SLOW);
    struct other two = {"Thread (pooled)", {net, 15, 1, NULL, 0}, -1};
    pthread_t t;
    assert(!pthread_create(&t, NULL, on_thread, &two));
    usleep(20000);
    struct row same = {net, 15, 1, NULL, 0};
    assert(drawn(&same, 40));
    assert(!pthread_join(t, NULL) && two.got == 1 && count() == 4);
    printf("list-link: one question a row, whoever else reads it: PASS\n");

    // Engine's screen thread gets to a row first: it is answered at once from memory, the row is fetched by a thread of
    // ours, and the screen's next read has it. A row the list's thread fetched is the screen's too, without a question.
    sc_rbb_ahead_begin = begin_ahead;
    uint64_t start_gen = 0;
    const int start_slot = sc_rbb_link_known(net, &start_gen);
    uint8_t start_blob[SC_RBB_BLOB_LEN];
    assert(start_slot >= 0 && !sc_rbb_peek_link(start_slot, start_gen, 16, start_blob));
    if (starts_ahead != 1 || sc_rbb_ahead_thread || sc_rbb_ahead_in != sc_rbb_ahead_out) {
        fprintf(stderr, "a failed worker start marked the queue ready: calls=%d started=%d queued=%u\n",
                starts_ahead, sc_rbb_ahead_thread, sc_rbb_ahead_in - sc_rbb_ahead_out);
        return 1;
    }
    answer(SLOW);
    struct screen_read first = on_screen(16, net);
    assert(!first.got && first.ms < 30);
    assert(!on_screen(16, net).got); // queued once, however often the screen reads it
    for (int i = 0; i < 100 && !on_screen(16, net).got; i++) usleep(5000);
    assert(on_screen(16, net).got && count() == 5 && starts_ahead == 2);
    answer(PICTURE);
    assert(on_screen(15, net).got && on_screen(10, net).got && count() == 5);
    // The newer models read rows on the drawing thread: it has what the screen thread has, from memory.
    assert(on("SceneGraph", 15, net) && on("SceneGraph", 16, net) && count() == 5);
    // Rows rekordbox did not make, and libraries the list's thread has not been in, are not asked from the screen.
    static const char elsewhere[] = "net://cccc0001-1111-2222-3333-444455556666/OTHER/Engine Library/Database2/m.db";
    assert(!on_screen(17, elsewhere).got && !on_screen(17, unknown).got);
    usleep(50000);
    assert(count() == 5 && queries == 1);
    printf("list-link: the screen thread never waits, and has the row at its next read: PASS\n");

    // A deck that does not answer: two rows wait their 250 ms, then the list is as fast as without it.
    answer(SILENT);
    for (int64_t id = 20; id < 22; id++) {
        struct row s = {net, id, 1, NULL, 0};
        const long long t0 = ms();
        assert(!drawn(&s, 0));
        const long long took = ms() - t0;
        assert(took >= 230 && took < 900);
    }
    assert(count() == 7);
    const long long t0 = ms();
    for (int64_t id = 22; id < 222; id++) {
        struct row s = {net, id, 1, NULL, 0};
        assert(!drawn(&s, 0));
    }
    assert(ms() - t0 < 200 && count() == 7);
    // What is known already is still shown.
    assert(drawn(&r, 40));
    printf("list-link: a silent deck costs two rows 250 ms and is then left alone: PASS\n");

    // The library opened again (the stick may have been to a computer): everything is asked anew.
    sc_rbb_link_opened();
    uint64_t reopened_gen = 0;
    if (sc_rbb_link_known(net, &reopened_gen) >= 0) {
        fputs("reopened library still returned the old UUID to the screen\n", stderr);
        return 1;
    }
    reopen_during_uuid = 1;
    if (sc_rbb_link_of((void *)net, net, &reopened_gen) >= 0) {
        fputs("a UUID read that overlapped the reopen was accepted\n", stderr);
        return 1;
    }
    const int reopened_slot = sc_rbb_link_of((void *)net, net, &reopened_gen);
    assert(reopened_slot >= 0);
    int (*old_ask)(const char *, const char *, uint64_t, int64_t, uint8_t *) = sc_rbb_link_ask;
    sc_rbb_link_ask = picture_during_reopen;
    uint8_t reopened_picture[SC_RBB_BLOB_LEN];
    const int got_old = sc_rbb_fetch_link(reopened_slot, reopened_gen, 88888, reopened_picture);
    sc_rbb_link_ask = old_ask;
    assert(!got_old && !sc_rbb_peek_link(reopened_slot, reopened_gen, 88888, reopened_picture));

    answer(PICTURE);
    tone = 90;
    assert(drawn(&r, 90) && count() == 8);
    // Another stick in its place, under the same name and on a connection at the same address: never the old picture.
    sc_rbb_link_opened();
    library_uuid = "7f3c2a10-0000-4000-8000-000000000002";
    tone = 120;
    assert(drawn(&r, 120) && count() == 9 && strstr(last_body, "000000000002"));
    printf("list-link: a library opened again, or another stick, never shows the old pictures: PASS\n");

    // Refused (an older EngineX, or no rekordbox library there): left alone at once.
    answer(REFUSED);
    struct row x = {net, 300, 1, NULL, 0}, y = {net, 301, 1, NULL, 0};
    assert(!drawn(&x, 0) && !drawn(&y, 0) && count() == 10);
    // "Not yet" is not held against the deck.
    sc_rbb_link_opened();
    answer(LATER);
    assert(!drawn(&x, 0) && !drawn(&y, 0) && count() == 12);
    answer(PICTURE);
    struct row z = {net, 302, 1, NULL, 0};
    assert(drawn(&z, 120) && count() == 13);
    // Slow at first only (it is being looked for): the pictures come, and nothing has been paused.
    struct sc_rbb_link *link = NULL;
    for (int i = 0; i < SC_RBB_LINKS; i++)
        if (!strcmp(sc_rbb_links[i].db, net)) link = &sc_rbb_links[i];
    assert(link && !link->quiet_until && !link->strikes);
    // A deck that never answers is "later" to the service after every pause, and silent from then on. "Later" takes
    // nothing back, so the next pause is twice as long.
    answer(SILENT);
    for (int64_t id = 400; id < 402; id++) {
        struct row s = {net, id, 1, NULL, 0};
        assert(!drawn(&s, 0));
    }
    assert(count() == 15 && link->strikes == 1);
    link->quiet_until = 0; // the first pause is over
    answer(LATER);
    struct row l1 = {net, 402, 1, NULL, 0}, l2 = {net, 403, 1, NULL, 0};
    assert(!drawn(&l1, 0) && !drawn(&l2, 0) && count() == 17 && !link->quiet_until);
    answer(SILENT);
    struct row again = {net, 404, 1, NULL, 0};
    assert(!drawn(&again, 0) && count() == 18);
    assert(link->strikes == 2 && link->quiet_until - sc_rbb_mono_sec() >= 2 * SC_RBB_LINK_QUIET_SECS - 1);
    answer(PICTURE);
    // The service gone altogether: no wait, no crash.
    sc_rbb_link_opened();
    sc_rbs_ondemand_sock = "/nonexistent/socket";
    const long long t1 = ms();
    struct row w = {net, 303, 1, NULL, 0};
    assert(!drawn(&w, 0) && ms() - t1 < 100 && count() == 18);
    printf("list-link: refused, busy, never answering and absent are each taken as they are: PASS\n");

    unlink(sock);
    rmdir(dir);
    printf("test_rekordbox_list_link: PASS\n");
    /* An unavailable identity must not be queried separately for every column of the same row. */
    const char *saved_uuid = library_uuid;
    library_uuid = NULL;
    sc_rbb_link_opened();
    struct row lost = {net, 98765, 1, NULL, 0};
    int asks_before = queries;
    assert(!drawn(&lost, 0));
    if (queries - asks_before != 1) {
        fprintf(stderr, "the missing library was read %d times for one row\n", queries - asks_before);
        return 1;
    }
    uint64_t returned_gen = 0;
    library_uuid = saved_uuid;
    sc_rbb_link_opened();
    assert(sc_rbb_link_of((void *)net, net, &returned_gen) >= 0 && queries == asks_before + 2);
    puts("list-link: one missing-UUID query per backoff, immediately retried on reopen: PASS");

    // A known UUID remains usable while another thread renews it, and during a failed renewal's backoff.
    struct sc_rbb_link *known = NULL;
    for (int i = 0; i < SC_RBB_LINKS; i++)
        if (!strcmp(sc_rbb_links[i].db, net)) known = &sc_rbb_links[i];
    assert(known);
    known->read_at = 0;
    known->uuid_inflight = 1;
    uint64_t gen2 = 0;
    int q = queries;
    assert(sc_rbb_link_of((void *)net, net, &gen2) >= 0 && gen2 == returned_gen && queries == q);
    known->uuid_inflight = 0;
    library_uuid = NULL;
    known->read_at = 0;
    q = queries;
    assert(sc_rbb_link_of((void *)net, net, &gen2) >= 0 && gen2 == returned_gen && queries == q + 1);
    assert(sc_rbb_link_of((void *)net, net, &gen2) >= 0 && gen2 == returned_gen && queries == q + 1);
    library_uuid = saved_uuid;
    puts("list-link: known UUID survives an in-flight and failed renewal: PASS");
    return 0;
}
