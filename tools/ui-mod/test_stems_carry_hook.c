// #470: Engine reads a copy with Stems by its path first, the deck's loader on a connection of its own, and only then by its number.
// The hook fills the row at the read by path already: a loader that saw it empty had Engine analyse the song and save its own beat
// grid over the DJ's. Build and run on the build host, natively and as armhf:
//   gcc -std=gnu11 -O2 -Wall -Wextra -o /tmp/tsch tools/ui-mod/test_stems_carry_hook.c -lsqlite3 -ldl -lpthread && /tmp/tsch
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <sqlite3.h>

#define COPY "../../../../enginex/Stream/Stems/official-tidal-7/Artist - L'ete.flac"

static sqlite3 *engine_db;
static const char *engine_sql;
static unsigned bound;

static void *statement_db(void *stmt) { (void)stmt; return engine_db; }
static const char *statement_sql(void *stmt) { (void)stmt; return engine_sql; }
static int bind_stock(void *stmt, int i, const char *text, int n, void (*dtor)(void *)) {
    (void)stmt, (void)i, (void)text, (void)n, (void)dtor;
    bound++;
    return 0;
}

static int number(const char *sql) {
    sqlite3_stmt *s = NULL;
    assert(sqlite3_prepare_v2(engine_db, sql, -1, &s, NULL) == SQLITE_OK && sqlite3_step(s) == SQLITE_ROW);
    const int v = sqlite3_column_int(s, 0);
    sqlite3_finalize(s);
    return v;
}

// The bridge for rekordbox sticks and the Stems each have a switch of their own (hook-disable.conf). The cues follow the song as long as
// the Stems are on, with the bridge switched off as well: No. 85 of the code check.
static void play(int bridge, int stems) {
    const int fills = bridge || stems;
    char dir[] = "/tmp/stems-carry-hook-XXXXXX", carry[64], carried[64], file[128], key[128], conf[64];
    assert(mkdtemp(dir));
    snprintf(carry, sizeof carry, "%s/carry", dir);
    snprintf(carried, sizeof carried, "%s/carried", dir);
    assert(!mkdir(carry, 0700));
    sc_stems_carry_dir = carry;
    sc_stems_carried_dir = carried;
    snprintf(file, sizeof file, "%s/m.db", dir);
    assert(sqlite3_open(file, &engine_db) == SQLITE_OK);
    assert(sqlite3_exec(engine_db,
        "CREATE TABLE Information(uuid TEXT); INSERT INTO Information VALUES('u-1');"
        "CREATE TABLE Track(id INTEGER PRIMARY KEY, path TEXT, isAnalyzed INTEGER DEFAULT 0);"
        "INSERT INTO Track(id,path) VALUES(1,\"" COPY "\"),(2,'Other.flac');", NULL, NULL, NULL) == SQLITE_OK);
    rbx_sqlite.exec = (sqlite_exec_fn)sqlite3_exec;
    rbx_sqlite.filename = (const char *(*)(void *, const char *))sqlite3_db_filename; // the stage asks whether it is a drive's
    rbx_statement_db = statement_db;
    rbx_statement_sql = statement_sql;
    rbx_bind_text_original = bind_stock;
    snprintf(conf, sizeof conf, "%s/hook-disable.conf", dir);
    FILE *off = fopen(conf, "w");
    assert(off && fprintf(off, "%s%s", bridge ? "" : "rb-bridge\n", stems ? "" : "stems\n") >= 0 && !fclose(off));
    hf_path = conf;
    hf_reload();
    assert(!!hf_on(HF_RB_BRIDGE) == bridge && !!hf_on(HF_STEMS) == stems);
    sc_rbs_enabled = bridge; // as install_rekordbox_analysis sets it
    // What stream-sync leaves for the copy, named by the last two parts of its path (stemsCarryKey): 64-bit FNV-1a.
    uint64_t h = 14695981039346656037ULL;
    for (const char *p = "official-tidal-7/Artist - L'ete.flac"; *p; p++) h = (h ^ (unsigned char)*p) * 1099511628211ULL;
    snprintf(key, sizeof key, "%s/%016llx", carry, (unsigned long long)h);
    FILE *f = fopen(key, "w");
    assert(f && fputs("UPDATE Track SET isAnalyzed=1 WHERE id=@ID AND isAnalyzed=0;\n", f) >= 0 && !fclose(f));
    snprintf(file, sizeof file, "%s/any", carry);
    f = fopen(file, "w");
    assert(f && !fclose(f));

    engine_sql = "SELECT t.id, t.playOrder, t.length, t.bpm, t.year, t.path, t.filename FROM Track AS t LEFT JOIN AlbumArt AS aa "
                 "ON aa.id = t.albumArtId WHERE t.path = ? OR t.path = ?";
    // Another song's read, and a path there is no row at: nothing is written.
    assert(!rbx_bind_text(&bound, 1, "Other.flac", -1, NULL) && !rbx_bind_text(&bound, 2, "Not there.flac", -1, NULL));
    assert(number("SELECT sum(isAnalyzed) FROM Track") == 0 && !access(key, F_OK));
    // The copy's read by path, the name not ended where the text is: filled before Engine steps the read.
    static const char text[] = COPY "tail";
    assert(!rbx_bind_text(&bound, 1, text, (int)sizeof COPY - 1, NULL));
    assert(number("SELECT isAnalyzed FROM Track WHERE id=1") == fills && number("SELECT isAnalyzed FROM Track WHERE id=2") == 0);
    assert(!access(key, F_OK) == !fills && bound == 3);
    sqlite3_close(engine_db);
    char rm[96];
    snprintf(rm, sizeof rm, "rm -rf %s", dir);
    assert(!system(rm));
}

int main(void) {
    static const int ways[][2] = {{1, 1}, {0, 1}, {1, 0}, {0, 0}};
    for (size_t i = 0; i < sizeof ways / sizeof *ways; i++) {
        fflush(NULL);
        const pid_t child = fork(); // what the hook keeps in mind starts anew
        assert(child >= 0);
        if (!child) {
            play(ways[i][0], ways[i][1]);
            exit(0);
        }
        int status;
        assert(waitpid(child, &status, 0) == child && WIFEXITED(status) && !WEXITSTATUS(status));
        printf("bridge %d, stems %d: ok\n", ways[i][0], ways[i][1]);
    }
    puts("test_stems_carry_hook: ok");
    return 0;
}
