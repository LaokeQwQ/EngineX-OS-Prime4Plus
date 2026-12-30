#ifndef SC_STEMS_CARRY_H
#define SC_STEMS_CARRY_H

/* #470: what the DJ prepared on a streamed song comes to its copy with Stems.
 *
 * The copy is a row of its own, empty until Engine analyses it. Right before a deck loads it, stream-sync leaves in
 * sc_stems_carry_dir the statements that fill that row (pkg/webui/stems_carry.go), under a name the row's path gives.
 * When Engine reads the row, they run here, on Engine's own connection, "@ID" being the row. Each statement holds in its
 * WHERE what stream-sync read, so a row the DJ has touched since is left alone. A row that was filled is noted in
 * sc_stems_carried_dir.
 *
 * The other way round, after the Stems of a copy are deleted, the statements are for the streamed row (path
 * "streaming://..."), named "u-..." by its library and path. Engine reads it when the song is next loaded, which can be
 * after Turn Off: the folder is on /data. */

#include <dirent.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>
#include <utime.h>
#include "rekordbox_analysis.h" /* struct sc_rbx_sqlite */

/* Variables for the tests. */
static const char *sc_stems_carry_dir = "/data/enginex/state/stems-carry";
static const char *sc_stems_carried_dir = "/data/enginex/state/stems-carried";
static const long sc_stems_carry_ttl = 600;                  /* seconds, a copy's: a load that never came */
static const long sc_stems_carry_stream_ttl = 90L * 86400;   /* a streamed row's */

#define SC_STEMS_CARRY_NAME 19 /* "u-", 16 digits and the end */

static long sc_stems_carry_age(const char *name) {
    return strncmp(name, "u-", 2) ? sc_stems_carry_ttl : sc_stems_carry_stream_ttl;
}

/* Publication is statements first, flag last. A publisher that got in just before unlink
 * already left its statements, so restore the flag if the second look finds any. */
static int sc_stems_carry_clear(const char *any) {
    unlink(any);
    DIR *dir = opendir(sc_stems_carry_dir);
    int left = !dir;
    if (dir) {
        for (const struct dirent *e; !left && (e = readdir(dir));) left = e->d_name[0] != '.' && strcmp(e->d_name, "any");
        closedir(dir);
    }
    if (left) {
        int fd = open(any, O_WRONLY | O_CREAT | O_CLOEXEC | O_NOFOLLOW, 0600);
        if (fd >= 0) close(fd);
    }
    return left;
}

/* Whether any statement waits: the only thing done at a read while none does. Once "any" is older than a copy's statements
 * may be, the folder is looked through: what is too old goes, and "any" with it when nothing is left, so that a load that
 * never came does not cost a query at every read from then on. */
static int sc_stems_carry_waits(void) {
    char any[256], file[512];
    struct stat st;
    snprintf(any, sizeof any, "%s/any", sc_stems_carry_dir);
    if (stat(any, &st)) return 0;
    const time_t now = time(NULL);
    if (now - st.st_mtime <= sc_stems_carry_ttl) return 1;
    DIR *dir = opendir(sc_stems_carry_dir);
    if (!dir) return 0;
    int left = 0;
    for (const struct dirent *e; (e = readdir(dir));) {
        if (e->d_name[0] == '.' || !strcmp(e->d_name, "any")) continue;
        snprintf(file, sizeof file, "%s/%s", sc_stems_carry_dir, e->d_name);
        if (stat(file, &st)) continue;
        if (now - st.st_mtime > sc_stems_carry_age(e->d_name)) unlink(file);
        else left = 1;
    }
    closedir(dir);
    if (left) utime(any, NULL); /* looked through: not again for a while */
    else left = sc_stems_carry_clear(any);
    return left;
}

static uint64_t sc_stems_carry_hash(uint64_t h, const char *s) {
    for (; *s; s++) h = (h ^ (unsigned char)*s) * 1099511628211ULL;
    return h;
}

/* The name a row gives its statements: a file's by the last two parts of its path, "<song>/<file>"; a streamed row's by its
 * library and its path. FNV-1a, as in pkg/webui. */
static void sc_stems_carry_key(const char *uuid, const char *path, char out[SC_STEMS_CARRY_NAME]) {
    uint64_t h = 14695981039346656037ULL;
    if (!strncmp(path, "streaming://", 12)) {
        h = sc_stems_carry_hash(sc_stems_carry_hash(sc_stems_carry_hash(h, uuid), " "), path);
        snprintf(out, SC_STEMS_CARRY_NAME, "u-%016llx", (unsigned long long)h);
        return;
    }
    const char *p = path + strlen(path);
    for (int slashes = 0; p > path && (p[-1] != '/' || ++slashes < 2);) p--;
    snprintf(out, SC_STEMS_CARRY_NAME, "%016llx", (unsigned long long)sc_stems_carry_hash(h, p));
}

struct sc_stems_carry_row {
    char path[1024], uuid[64];
    long long changes[2];
    int rows;
};

static int sc_stems_carry_path(void *arg, int n, char **v, char **names) {
    struct sc_stems_carry_row *row = arg;
    (void)names;
    if (n == 2 && v[0] && strlen(v[0]) < sizeof row->path) {
        snprintf(row->path, sizeof row->path, "%s", v[0]);
        snprintf(row->uuid, sizeof row->uuid, "%s", v[1] ? v[1] : "");
        row->rows = 1;
    }
    return 0;
}

/* total_changes() before and after. */
static int sc_stems_carry_count(void *arg, int n, char **v, char **names) {
    struct sc_stems_carry_row *row = arg;
    (void)names;
    if (n == 1 && v[0] && row->rows < 2) row->changes[row->rows++] = atoll(v[0]);
    return 0;
}

/* The statements in file with the row's number for every "@ID", between the two counts; NULL when there is no such file. */
static char *sc_stems_carry_sql(const char *file, long long track, long ttl) {
    static const char head[] = "SAVEPOINT sc_stems_carry; SELECT total_changes();\n";
    static const char tail[] = "SELECT total_changes(); RELEASE sc_stems_carry";
    char *raw = NULL, *sql = NULL;
    struct stat st;
    int fd = open(file, O_RDONLY | O_CLOEXEC | O_NOFOLLOW);
    if (fd < 0) return NULL;
    if (!fstat(fd, &st) && S_ISREG(st.st_mode) && st.st_size > 0 && st.st_size < (4 << 20) &&
        time(NULL) - st.st_mtime <= ttl && (raw = malloc((size_t)st.st_size + 1)) &&
        read(fd, raw, (size_t)st.st_size) == (ssize_t)st.st_size) {
        raw[st.st_size] = 0;
        char number[24];
        const size_t digits = (size_t)snprintf(number, sizeof number, "%lld", track);
        size_t marks = 0;
        for (const char *p = raw; (p = strstr(p, "@ID")); p += 3) marks++;
        sql = malloc(sizeof head + sizeof tail + (size_t)st.st_size + marks * digits);
        if (sql) {
            char *out = sql + sprintf(sql, "%s", head);
            const char *from = raw, *mark;
            while ((mark = strstr(from, "@ID"))) {
                memcpy(out, from, (size_t)(mark - from));
                out += mark - from;
                memcpy(out, number, digits);
                out += digits;
                from = mark + 3;
            }
            out += sprintf(out, "%s", from);
            sprintf(out, "%s", tail);
        }
    }
    free(raw);
    close(fd);
    return sql;
}

/* Removes "any" when nothing else is left. */
static void sc_stems_carry_tidy(void) {
    DIR *dir = opendir(sc_stems_carry_dir);
    if (!dir) return;
    int left = 0;
    for (const struct dirent *e; !left && (e = readdir(dir));) left = e->d_name[0] != '.' && strcmp(e->d_name, "any");
    closedir(dir);
    if (!left) {
        char any[256];
        snprintf(any, sizeof any, "%s/any", sc_stems_carry_dir);
        sc_stems_carry_clear(any);
    }
}

/* Before Engine reads row track on db. Returns what was done, NULL when this row has nothing waiting. */
static const char *sc_stems_carry_fill(const struct sc_rbx_sqlite *q, void *db, long long track) {
    if (track <= 0 || !sc_stems_carry_waits()) return NULL;
    struct sc_stems_carry_row row = {.rows = 0};
    char query[128], key[SC_STEMS_CARRY_NAME], file[256];
    snprintf(query, sizeof query, "SELECT coalesce(path,''), (SELECT uuid FROM Information) FROM Track WHERE id=%lld", track);
    if (q->exec(db, query, sc_stems_carry_path, &row, NULL) || !row.rows) return NULL;
    sc_stems_carry_key(row.uuid, row.path, key);
    snprintf(file, sizeof file, "%s/%s", sc_stems_carry_dir, key);
    char *sql = sc_stems_carry_sql(file, track, sc_stems_carry_age(key));
    if (!sql) return NULL;
    int rc;
    /* Another connection of Engine's may be writing: wait a moment, as the other fills do. */
    for (int tries = 0;; tries++) {
        row.rows = 0;
        rc = q->exec(db, sql, sc_stems_carry_count, &row, NULL);
        if (!rc) break;
        q->exec(db, "ROLLBACK TO sc_stems_carry; RELEASE sc_stems_carry", NULL, NULL, NULL);
        if ((rc & 0xff) != 5 /* SQLITE_BUSY */ || tries >= 40) break;
        const struct timespec pause = {0, 5 * 1000 * 1000};
        nanosleep(&pause, NULL);
    }
    free(sql);
    if (rc) return "failed";
    if (row.rows != 2 || row.changes[1] == row.changes[0]) {
        /* A streamed row that is no longer as it was read: these statements are never run again. (A copy's stay: Engine
         * may not have made the row's data yet, and they are gone in minutes.) */
        if (!strncmp(key, "u-", 2)) {
            unlink(file);
            sc_stems_carry_tidy();
        }
        return "left alone (the row has changed)";
    }
    mkdir(sc_stems_carried_dir, 0755);
    char note[256], text[96];
    snprintf(note, sizeof note, "%s/%s", sc_stems_carried_dir, key);
    const int n = snprintf(text, sizeof text, "%s %lld\n", row.uuid, track);
    const int fd = open(note, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC | O_NOFOLLOW, 0644);
    if (fd >= 0) {
        if (write(fd, text, (size_t)n) != n) unlink(note);
        close(fd);
    }
    unlink(file);
    sc_stems_carry_tidy();
    return "filled";
}

static int sc_stems_carry_id(void *arg, int n, char **v, char **names) {
    (void)names;
    if (n == 1 && v[0]) *(long long *)arg = atoll(v[0]);
    return 0;
}

/* The number of db's row at path (n bytes of it, n < 0: all), 0 when there is none. Engine reads a row by its path before
 * it reads it by its number, the deck's loader on a connection of its own: the row is filled at that read already, or the
 * loader can see it empty, and Engine analyses it and saves its own grid over the DJ's. */
static long long sc_stems_carry_at(const struct sc_rbx_sqlite *q, void *db, const char *path, int n) {
    static const char head[] = "SELECT id FROM Track WHERE path='";
    char query[sizeof head + 2 * 1024 + 2], *out = query + sprintf(query, "%s", head);
    const size_t len = n < 0 ? strlen(path) : strnlen(path, (size_t)n);
    if (!len || len >= 1024) return 0;
    for (size_t i = 0; i < len; i++) {
        if (path[i] == '\'') *out++ = '\'';
        *out++ = path[i];
    }
    strcpy(out, "'");
    long long id = 0;
    return q->exec(db, query, sc_stems_carry_id, &id, NULL) ? 0 : id;
}

#endif
