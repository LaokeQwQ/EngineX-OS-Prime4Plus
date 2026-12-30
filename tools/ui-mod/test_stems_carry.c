// cc -O2 -Wall -Wextra -Werror -fsanitize=address,undefined test_stems_carry.c -lsqlite3 -o test_stems_carry
// #470: the statements stream-sync leaves for a copy with Stems are run when Engine reads that row: only that row, once, never over
// what the DJ has set since, and nothing at all is read while none waits.
#define _GNU_SOURCE
#include <assert.h>
#include <sqlite3.h>
#include <utime.h>
#pragma GCC diagnostic push
#pragma GCC diagnostic ignored "-Wunused-function" /* rekordbox_analysis.h comes for its SQLite struct alone */
#include <unistd.h>
static int publish_on_unlink(const char *path);
#define unlink publish_on_unlink
#include "stems_carry.h"
#undef unlink
#pragma GCC diagnostic pop

static unsigned statements; /* calls of exec: what a read costs */
static int exec_sql(void *db, const char *sql, int (*row)(void *, int, char **, char **), void *arg, char **err) {
    statements++;
    return sqlite3_exec(db, sql, row, arg, err);
}
static const struct sc_rbx_sqlite api = {.exec = exec_sql};

#define COPY "../../../../enginex/Stream/Stems/official-tidal-7/Artist - L'ete.flac"

static sqlite3 *library(const char *file) {
    sqlite3 *db = NULL;
    unlink(file);
    assert(sqlite3_open(file, &db) == SQLITE_OK);
    assert(sqlite3_exec(db,
        "CREATE TABLE Information(uuid TEXT); INSERT INTO Information VALUES('u-1');"
        "CREATE TABLE Track(id INTEGER PRIMARY KEY, path TEXT, isAnalyzed INTEGER DEFAULT 0);"
        "CREATE TABLE PerformanceData(trackId INTEGER PRIMARY KEY, trackData BLOB, quickCues BLOB, loops BLOB);"
        "INSERT INTO Track(id,path) VALUES(1,\"" COPY "\"),(2,'../../../../enginex/Stream/Stems/official-tidal-8/Other.flac');"
        "INSERT INTO PerformanceData(trackId) VALUES(1),(2);",
        NULL, NULL, NULL) == SQLITE_OK);
    return db;
}

static long long number(sqlite3 *db, const char *sql) {
    sqlite3_stmt *s = NULL;
    assert(sqlite3_prepare_v2(db, sql, -1, &s, NULL) == SQLITE_OK && sqlite3_step(s) == SQLITE_ROW);
    const long long v = sqlite3_column_int64(s, 0);
    sqlite3_finalize(s);
    return v;
}

static char carry[64], carried[64], name[SC_STEMS_CARRY_NAME];

static void leave(const char *path, const char *text) {
    char file[160];
    sc_stems_carry_key("u-1", path, name);
    snprintf(file, sizeof file, "%s/%s", carry, name);
    FILE *f = fopen(file, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f));
    snprintf(file, sizeof file, "%s/any", carry);
    f = fopen(file, "w");
    assert(f && !fclose(f));
}

/* The service can publish between the last directory entry and removal of the flag. */
static int publish;
static int publish_on_unlink(const char *path) {
    if (publish && strstr(path, "/any")) {
        publish = 0;
        leave(COPY, "SELECT 1;");
    }
    return unlink(path);
}

static int there(const char *dir, const char *leaf) {
    char file[160];
    snprintf(file, sizeof file, "%s/%s", dir, leaf);
    return !access(file, F_OK);
}

static const char fill[] =
    "UPDATE PerformanceData SET trackData=X'01', quickCues=X'0203', loops=X'04' WHERE trackId=@ID AND coalesce(length(quickCues),0)=0;\n"
    "UPDATE Track SET isAnalyzed=1 WHERE id=@ID AND changes()>0;\n";

int main(void) {
    char dir[] = "/tmp/stems-carry-XXXXXX", file[64];
    assert(mkdtemp(dir));
    snprintf(carry, sizeof carry, "%s/carry", dir);
    snprintf(carried, sizeof carried, "%s/carried", dir);
    snprintf(file, sizeof file, "%s/m.db", dir);
    assert(!mkdir(carry, 0700));
    sc_stems_carry_dir = carry;
    sc_stems_carried_dir = carried;

    // The key is that of pkg/webui (stemsCarryKey): FNV-1a of the last two parts, whatever stands before them, in any library.
    char a[SC_STEMS_CARRY_NAME], b[SC_STEMS_CARRY_NAME];
    sc_stems_carry_key("u-1", COPY, a);
    sc_stems_carry_key("u-2", "/data/enginex/Stream/Stems/official-tidal-7/Artist - L'ete.flac", b);
    assert(!strcmp(a, b));
    sc_stems_carry_key("", "official-tidal-7/Artist - L'ete.flac", b);
    assert(!strcmp(a, b));
    // A streamed row's (stemsCarryStreamKey): by its library and its whole path. The value is pinned in the Go test too.
    sc_stems_carry_key("uuid-stick", "streaming://TIDAL/Track/77640617", a);
    assert(!strcmp(a, "u-ba73239410a69116"));
    sc_stems_carry_key("uuid-own", "streaming://TIDAL/Track/77640617", b);
    assert(strcmp(a, b));

    // Nothing waits: not one statement.
    sqlite3 *db = library(file);
    statements = 0;
    assert(!sc_stems_carry_waits());
    assert(!sc_stems_carry_fill(&api, db, 1) && statements == 0);

    // Another song's read while one waits: the row's path is asked, nothing is written.
    leave(COPY, fill);
    assert(!sc_stems_carry_fill(&api, db, 2) && statements == 1);
    assert(number(db, "SELECT count(*) FROM PerformanceData WHERE quickCues IS NOT NULL") == 0);

    // Its own row: filled, "@ID" being it, once; noted with the library; nothing waits afterwards.
    assert(!strcmp(sc_stems_carry_fill(&api, db, 1), "filled"));
    assert(number(db, "SELECT isAnalyzed FROM Track WHERE id=1") == 1);
    assert(number(db, "SELECT count(*) FROM PerformanceData WHERE trackId=1 AND quickCues=X'0203' AND loops=X'04' AND trackData=X'01'") == 1);
    assert(number(db, "SELECT count(*) FROM PerformanceData WHERE trackId=2 AND quickCues IS NULL") == 1);
    assert(sqlite3_get_autocommit(db));
    assert(!there(carry, name) && !there(carry, "any") && there(carried, name));
    char text[64] = "", note[160];
    snprintf(note, sizeof note, "%s/%s", carried, name);
    FILE *f = fopen(note, "r");
    assert(f && fgets(text, sizeof text, f) && !fclose(f) && !strcmp(text, "u-1 1\n"));
    statements = 0;
    assert(!sc_stems_carry_fill(&api, db, 1) && statements == 0);

    // The DJ has set something since it was read: the WHERE does not hold, the row stays, nothing is noted.
    assert(!unlink(note));
    assert(sqlite3_exec(db, "UPDATE PerformanceData SET quickCues=X'ff' WHERE trackId=1; UPDATE Track SET isAnalyzed=0 WHERE id=1", NULL, NULL, NULL) == SQLITE_OK);
    leave(COPY, fill);
    assert(!strcmp(sc_stems_carry_fill(&api, db, 1), "left alone (the row has changed)"));
    assert(number(db, "SELECT count(*) FROM PerformanceData WHERE trackId=1 AND quickCues=X'ff'") == 1);
    assert(number(db, "SELECT isAnalyzed FROM Track WHERE id=1") == 0 && !there(carried, name));
    sqlite3_close(db);

    // Inside a transaction of Engine's: ours is a savepoint in it.
    db = library(file);
    leave(COPY, fill);
    assert(sqlite3_exec(db, "BEGIN", NULL, NULL, NULL) == SQLITE_OK);
    assert(!strcmp(sc_stems_carry_fill(&api, db, 1), "filled"));
    assert(!sqlite3_get_autocommit(db) && sqlite3_exec(db, "COMMIT", NULL, NULL, NULL) == SQLITE_OK);
    assert(number(db, "SELECT isAnalyzed FROM Track WHERE id=1") == 1);
    sqlite3_close(db);

    // A statement that fails leaves nothing half done and the connection as it was.
    db = library(file);
    leave(COPY, "UPDATE PerformanceData SET quickCues=X'02' WHERE trackId=@ID;\nUPDATE NoSuchTable SET x=1;\n");
    assert(!strcmp(sc_stems_carry_fill(&api, db, 1), "failed"));
    assert(sqlite3_get_autocommit(db) && number(db, "SELECT count(*) FROM PerformanceData WHERE quickCues IS NOT NULL") == 0);
    sqlite3_close(db);

    // A streamed row: its statements are its library's own, and wait for days.
    char stale[160];
    sc_stems_carry_key("u-1", COPY, name);
    snprintf(stale, sizeof stale, "%s/%s", carry, name);
    unlink(stale); /* what the failed one above left */
    db = library(file);
    assert(sqlite3_exec(db, "INSERT INTO Track(id,path) VALUES(7,'streaming://TIDAL/Track/7'); INSERT INTO PerformanceData(trackId) VALUES(7)",
                        NULL, NULL, NULL) == SQLITE_OK);
    leave("streaming://TIDAL/Track/7", fill);
    assert(!strncmp(name, "u-", 2));
    char waiting[160], everything[160];
    snprintf(waiting, sizeof waiting, "%s/%s", carry, name);
    snprintf(everything, sizeof everything, "%s/any", carry);
    const struct utimbuf days = {time(NULL) - 5 * 86400, time(NULL) - 5 * 86400};
    assert(!utime(waiting, &days) && !utime(everything, &days));
    // Looked through once: it stays, and "any" is new again.
    struct stat st;
    assert(sc_stems_carry_waits() && there(carry, name) && !stat(everything, &st) && time(NULL) - st.st_mtime < 60);
    assert(!strcmp(sc_stems_carry_fill(&api, db, 7), "filled"));
    assert(number(db, "SELECT count(*) FROM PerformanceData WHERE trackId=7 AND quickCues=X'0203'") == 1);
    assert(!there(carry, name) && !there(carry, "any") && there(carried, name));
    // A streamed row the DJ has touched since it was read: left alone, and not tried again however the row reads later.
    leave("streaming://TIDAL/Track/7", fill);
    assert(!strcmp(sc_stems_carry_fill(&api, db, 7), "left alone (the row has changed)"));
    assert(!there(carry, name) && !there(carry, "any"));
    assert(sqlite3_exec(db, "UPDATE PerformanceData SET quickCues=NULL WHERE trackId=7", NULL, NULL, NULL) == SQLITE_OK);
    assert(!sc_stems_carry_fill(&api, db, 7));
    // Too old even for a streamed row.
    leave("streaming://TIDAL/Track/7", fill);
    const struct utimbuf year = {time(NULL) - 365 * 86400, time(NULL) - 365 * 86400};
    assert(!utime(waiting, &year) && !utime(everything, &year));
    assert(!sc_stems_carry_waits() && !there(carry, name) && !there(carry, "any"));
    sqlite3_close(db);

    // A load that never came: after sc_stems_carry_ttl the statement is not run.
    db = library(file);
    leave(COPY, fill);
    char old[160];
    snprintf(old, sizeof old, "%s/%s", carry, name);
    const struct utimbuf past = {time(NULL) - 3600, time(NULL) - 3600};
    assert(!utime(old, &past));
    assert(!sc_stems_carry_fill(&api, db, 1));
    assert(number(db, "SELECT count(*) FROM PerformanceData WHERE quickCues IS NOT NULL") == 0);
    // And "any" of that age goes: no query at any read from then on.
    snprintf(old, sizeof old, "%s/any", carry);
    assert(!utime(old, &past));
    statements = 0;
    assert(!sc_stems_carry_fill(&api, db, 1) && statements == 0 && !there(carry, "any"));
    sqlite3_close(db);

    int failures = 0;
    db = library(file);
    leave(COPY, fill);
    unlink(note);
    assert(sqlite3_exec(db, "BEGIN", NULL, NULL, NULL) == SQLITE_OK);
    assert(!strcmp(sc_stems_carry_fill(&api, db, 1), "filled"));
    assert(sqlite3_exec(db, "ROLLBACK", NULL, NULL, NULL) == SQLITE_OK);
    /* Engine can undo the row after the hook left its receipt. The next handover
     * is covered by TestStemsCarryKeepsTheOriginalWork. */
    if (there(carry, name) || !there(carried, name) ||
        number(db, "SELECT isAnalyzed FROM Track WHERE id=1")) {
        fprintf(stderr, "expected only a receipt after rollback\n");
        failures++;
    }
    sqlite3_close(db);
    for (int expired = 0; expired <= 1; expired++) {
        leave(COPY, fill);
        assert(!unlink(stale));
        publish = 1;
        if (expired) {
            assert(!utime(everything, &past));
            (void)sc_stems_carry_waits();
        } else sc_stems_carry_tidy();
        if (publish || !there(carry, name) || !sc_stems_carry_waits()) {
            fprintf(stderr, "publication lost during %s\n", expired ? "expiry" : "cleanup");
            failures++;
        }
    }
    assert(!failures);

    char rm[96];
    snprintf(rm, sizeof rm, "rm -rf %s", dir);
    assert(!system(rm));
    puts("test_stems_carry: ok");
    return 0;
}
