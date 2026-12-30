/* Regression and differential test of the same matcher used by the Engine hook. */
#include <assert.h>
#include <inttypes.h>
#include <sqlite3.h>
#define SQLITE_CORE 1 /* inspect the API struct without enabling extension macros */
#include <sqlite3ext.h>
#undef SQLITE_CORE
#include <stdio.h>
#include <stdlib.h>
#include "unicode_like.h"

#ifndef SC_TEST_DIFF_N
#define SC_TEST_DIFF_N 60000
#endif
#define SLOT(member, index) _Static_assert(offsetof(sqlite3_api_routines, member) == (index) * sizeof(void *), #member)
SLOT(finalize, 57); SLOT(result_error, 80); SLOT(result_int, 82); SLOT(value_bytes, 103);
SLOT(value_text, 109); SLOT(context_db_handle, 149); SLOT(limit, 151); SLOT(create_function_v2, 162);
#undef SLOT

static const struct sc_sqlite_like_api api = {
    sqlite3_result_error, sqlite3_result_int, sqlite3_value_bytes, sqlite3_value_text,
    sqlite3_context_db_handle, sqlite3_limit, sqlite3_create_function_v2, sqlite3_finalize,
};

typedef struct {
    unsigned char p[128];
    unsigned n;
    int type;
} Bytes;

enum { NO, YES, NIL, ESC_ERROR, LEN_ERROR };
static sqlite3_stmt *query[4];
static int stock_matches_blobs;
static uint32_t rng = 0xc341d29b;

static void candidate(sqlite3_context *ctx, int nargs, sqlite3_value **args) {
    assert(nargs == 3);
    sc_like3_eval(&api, ctx, args);
}

static void unicode_with_escape_for_test(sqlite3_context *ctx, int nargs, sqlite3_value **args) {
    assert(nargs == 3);
    sc_like3_eval_mode(&api, ctx, args, 1);
}

static uint32_t rnd(void) {
    rng ^= rng << 13;
    rng ^= rng >> 17;
    return rng ^= rng << 5;
}

static void put(Bytes *b, unsigned c) {
    assert(b->n + 1 < sizeof b->p);
    b->p[b->n++] = (unsigned char)c;
    b->p[b->n] = 0;
}

static void raw(Bytes *b, const unsigned char *p, const unsigned char *end) {
    while (p < end) put(b, *p++);
}

static Bytes bytes(const char *s) {
    Bytes b = { .type = SQLITE_TEXT };
    if (s) raw(&b, (const unsigned char *)s, (const unsigned char *)s + strlen(s));
    else b.type = SQLITE_NULL;
    return b;
}

static void utf8(Bytes *b, uint32_t c) {
    if (c < 0x80) put(b, c);
    else if (c < 0x800) { put(b, 0xc0 | (c >> 6)); put(b, 0x80 | (c & 63)); }
    else {
        assert(c <= 0xffff);
        put(b, 0xe0 | (c >> 12)); put(b, 0x80 | ((c >> 6) & 63)); put(b, 0x80 | (c & 63));
    }
}

static void bind(sqlite3_stmt *q, int i, const Bytes *b) {
    int rc;
    if (b->type == SQLITE_NULL) rc = sqlite3_bind_null(q, i);
    else if (b->type == SQLITE_BLOB) rc = sqlite3_bind_blob(q, i, b->p, (int)b->n, SQLITE_STATIC);
    else rc = sqlite3_bind_text(q, i, (const char *)b->p, (int)b->n, SQLITE_STATIC);
    assert(rc == SQLITE_OK);
}

static int evaluate(unsigned which, const Bytes *p, const Bytes *t, const Bytes *e) {
    sqlite3_stmt *q = query[which];
    bind(q, 1, p); bind(q, 2, t);
    if (sqlite3_bind_parameter_count(q) == 3) bind(q, 3, e);
    const int rc = sqlite3_step(q);
    int result;
    if (rc == SQLITE_ROW) result = sqlite3_column_type(q, 0) == SQLITE_NULL ? NIL : sqlite3_column_int(q, 0);
    else {
        const char *msg = sqlite3_errmsg(sqlite3_db_handle(q));
        assert(rc == SQLITE_ERROR);
        if (!strcmp(msg, "ESCAPE expression must be a single character")) result = ESC_ERROR;
        else {
            assert(!strcmp(msg, "LIKE or GLOB pattern too complex"));
            result = LEN_ERROR;
        }
    }
    sqlite3_reset(q);
    assert(sqlite3_clear_bindings(q) == SQLITE_OK);
    return result;
}

/* Copy untouched bytes unless folding introduced a leading byte that would
 * swallow the next lone continuation. Then encode that one token explicitly. */
static int token_bytes(Bytes *out, const unsigned char *start, const unsigned char *end,
                       uint32_t c, uint32_t folded, int previous_lead) {
    if (folded != c || (previous_lead && (*start & 0xc0) == 0x80)) {
        utf8(out, folded);
        return folded >= 0x80;
    }
    raw(out, start, end);
    return *start >= 0xc0;
}

static Bytes folded(const Bytes *b, const Bytes *e, int pattern) {
    if (b->type == SQLITE_NULL || e->type == SQLITE_NULL || sc_utf8_char_len(e->p) != 1) return *b;
    Bytes out = { .type = b->type };
    const unsigned char *p = b->p, *ep = e->p;
    const uint32_t esc = sc_utf8_read(&ep);
    int quoted = 0, lead = 0;
    while (*p) {
        const unsigned char *start = p;
        const uint32_t c = sc_utf8_read(&p);
        if (pattern && !quoted && c == esc) {
            lead = token_bytes(&out, start, p, c, c, lead);
            quoted = 1;
            continue;
        }
        const uint32_t f = sc_unicode_fold(c);
        if (pattern && !quoted && f == esc) lead = token_bytes(&out, e->p, ep, esc, esc, lead);
        lead = token_bytes(&out, start, p, c, f, lead);
        quoted = 0;
    }
    raw(&out, p, b->p + b->n); /* Keep embedded-NUL suffixes too. */
    return out;
}

static void dump(const char *name, const Bytes *b) {
    fprintf(stderr, "%s[%u,%d]=", name, b->n, b->type);
    for (unsigned i = 0; i < b->n; ++i) fprintf(stderr, "%02x", (unsigned)b->p[i]);
    fputc('\n', stderr);
}

static unsigned hits, widened;
static int ascii_only(const Bytes *b) {
    for (unsigned i = 0; i < b->n; ++i) if (b->p[i] >= 0x80) return 0;
    return 1;
}

static int pair(const Bytes *p, const Bytes *t, const Bytes *e) {
    const int stock = evaluate(0, p, t, e), ours = evaluate(1, p, t, e);
    const Bytes fp = folded(p, e, 1), ft = folded(t, e, 0);
    const int expected = evaluate(0, &fp, &ft, e);
    const int unchanged = evaluate(3, p, t, e);
    const Bytes noesc = bytes("\x01"), sentinel = bytes("\xee\x80\x80");
    const Bytes np = folded(p, &noesc, 1), nt = folded(t, &noesc, 0);
    const int unicode = evaluate(3, p, t, &sentinel);
    const int folded_two = evaluate(2, &np, &nt, NULL), stock_two = evaluate(2, p, t, NULL);
    if (unchanged != stock || unicode != folded_two || (stock_two == YES && unicode != YES) ||
        ((ascii_only(p) && ascii_only(t)) && unicode != stock_two)) {
        fprintf(stderr, "sentinel=%d folded_two=%d stock_two=%d stock=%d unchanged=%d seed=%08" PRIx32 "\n",
                unicode, folded_two, stock_two, stock, unchanged, rng);
        dump("pattern", p); dump("text", t); dump("escape", e);
        abort();
    }
    if ((stock == YES && ours != YES) || (stock != ours && ascii_only(p) && ascii_only(t)) ||
        ours != expected) {
        fprintf(stderr, "seed=%08" PRIx32 " stock=%d ours=%d folded_stock=%d\n", rng, stock, ours, expected);
        dump("pattern", p); dump("text", t); dump("escape", e); dump("fold pattern", &fp); dump("fold text", &ft);
        abort();
    }
    hits += stock == YES;
    widened += ours == YES && stock != YES;
    return ours;
}

static void check(const char *p, const char *t, const char *e, int expected) {
    const Bytes p0 = bytes(p), t0 = bytes(t), e0 = bytes(e);
    assert(pair(&p0, &t0, &e0) == expected);
}

static void token(Bytes *b, unsigned choice, int ascii) {
    static const char *const tokens[] = {"a", "A", "s", "S", "z", "0", " ", "%", "_", "\\", "[", "&",
        "á", "É", "Ü", "Б", "Я", "ε", "Σ", "ς", "Ց", "ﬀ", "İ", "ſ", "ẞ", "Ｆ", "․",
        "\xc0\x80", "\xed\xa0\x80", "\xef\xbf\xbf", "\x80", "\xbf", "\xff", "\xe2", "\xc1\x8d"};
    const unsigned ascii_count = 12;
    if (!ascii && (choice & 7) == 0) {
        const unsigned i = rnd() % (sizeof sc_unicode_folds / sizeof sc_unicode_folds[0]);
        utf8(b, (choice & 8) ? sc_unicode_folds[i].from : sc_unicode_folds[i].to);
    } else {
        const unsigned count = ascii ? ascii_count : sizeof tokens / sizeof tokens[0];
        const char *s = tokens[(choice >> 3) % count];
        raw(b, (const unsigned char *)s, (const unsigned char *)s + strlen(s));
    }
}

static void differential(void) {
    static const char *const escapes[] = {"\\", "%", "_", "é", "É", "Σ", "ς", "ẞ", "\xed\xa0\x80", "\x80", "", "aa", NULL};
    const unsigned trials = SC_TEST_DIFF_N;
    for (unsigned k = 0; k < trials; ++k) {
        const int ascii = k % 5 == 0;
        Bytes p = { .type = SQLITE_TEXT }, t = { .type = SQLITE_TEXT };
        Bytes e = bytes(escapes[rnd() % (sizeof escapes / sizeof escapes[0])]);
        const unsigned m = rnd() % 12, n = rnd() % 12;
        for (unsigned i = 0; i < n; ++i) token(&t, rnd(), ascii);
        if (k % 4 == 0) {
            const unsigned char *begin = t.p + rnd() % (t.n + 1);
            const unsigned char *end = begin + rnd() % (t.p + t.n - begin + 1);
            put(&p, '%'); raw(&p, begin, end); put(&p, '%');
        } else if (k % 4 == 1) {
            p = folded(&t, &e, 1);
            if (rnd() & 1) put(&p, '%');
        } else for (unsigned i = 0; i < m; ++i) token(&p, rnd(), ascii);
        if (stock_matches_blobs && k % 17 == 0) t.type = SQLITE_BLOB;
        if (stock_matches_blobs && k % 31 == 0) p.type = SQLITE_BLOB;
        if (k % 107 == 0) p.type = SQLITE_NULL;
        if (k % 281 == 0) t.type = SQLITE_NULL;
        if (k % 137 == 0 && e.type != SQLITE_NULL) e.type = SQLITE_BLOB;
        pair(&p, &t, &e);
    }
    printf("Differential: %u triples, %u existing matches, %u additional matches\n", trials, hits, widened);
    assert(hits > 1000 && widened > 100);
}

static void execute(sqlite3 *db, const char *sql) {
    char *msg = NULL;
    if (sqlite3_exec(db, sql, NULL, NULL, &msg) != SQLITE_OK) {
        fprintf(stderr, "%s: %s\n", sql, msg ? msg : sqlite3_errmsg(db));
        sqlite3_free(msg);
        abort();
    }
}

static int scalar(sqlite3 *db, const char *sql, const char *arg) {
    sqlite3_stmt *q = NULL;
    assert(sqlite3_prepare_v2(db, sql, -1, &q, NULL) == SQLITE_OK);
    if (arg) assert(sqlite3_bind_text(q, 1, arg, -1, SQLITE_STATIC) == SQLITE_OK);
    const int rc = sqlite3_step(q);
    assert(rc == SQLITE_ROW || rc == SQLITE_DONE);
    const int result = rc == SQLITE_ROW ? sqlite3_column_int(q, 0) : sqlite3_changes(db);
    assert(sqlite3_finalize(q) == SQLITE_OK);
    return result;
}

#define SEARCH "SELECT Track.id, (SELECT uuid FROM main.Information LIMIT 1) as databaseUuid FROM main.Track WHERE ("
#define SEARCH_NL "SELECT Track.id, \n(SELECT uuid FROM main.Information LIMIT 1) as databaseUuid\n FROM main.Track\n WHERE \n( \n"
#define SEARCH_ORDER " ORDER BY CAST(bpmAnalyzed + 0.5 AS int) ASC"

static unsigned prepare_calls, register_calls, finalized;
static int reject_registration, reject_rewrite, bad_tail;
static const char *original_sql, *want_rewrite;
static int original_n;

static int mock_register(sqlite3 *db, const char *name, int argc, int flags, void *cookie,
                         sc_like_callback func, sc_like_callback step, void (*end)(sqlite3_context *), void (*destroy)(void *)) {
    assert(db && !strcmp(name, "like") && argc == 3 && flags == (SQLITE_UTF8 | SQLITE_DETERMINISTIC));
    assert(func == candidate && !cookie && !step && !end && !destroy);
    ++register_calls;
    return reject_registration ? SQLITE_BUSY : SQLITE_OK;
}

static int mock_finalize(sqlite3_stmt *stmt) {
    assert(stmt == (sqlite3_stmt *)&finalized);
    ++finalized;
    return SQLITE_OK;
}

static int mock_prepare(void *db, const char *sql, int n, unsigned flags, void *old, void **stmt, const char **tail) {
    assert(db && flags == 128);
    ++prepare_calls;
    if (sql != original_sql) {
        assert(!old && want_rewrite && !strcmp(sql, want_rewrite) && (size_t)n == strlen(sql) + 1);
        if (reject_rewrite) return SQLITE_ERROR;
        if (stmt) *stmt = &finalized;
    } else {
        assert(n == original_n);
    }
    if (tail) {
        const char *semi = strchr(sql, ';');
        *tail = bad_tail && sql != original_sql ? sql : semi ? semi + 1 : sql + strlen(sql);
    }
    return SQLITE_OK;
}

static void mock_case(void *db, const struct sc_sqlite_like_api *local, const char *sql, int n,
                      const char *expected, unsigned calls, void *old) {
    original_sql = sql; original_n = n; want_rewrite = expected;
    prepare_calls = 0;
    const char *tail = NULL;
    void *stmt = NULL;
    assert(sc_unicode_search_prepare(db, sql, n, 128, old, &stmt, &tail,
                                     mock_prepare, local, candidate) == SQLITE_OK);
    assert(prepare_calls == calls);
    const char *semi = strchr(sql, ';');
    assert(tail == (semi ? semi + 1 : sql + strlen(sql)));
    assert((stmt != NULL) == !!(expected && !reject_rewrite && !bad_tail));
}

static void test_rewrite(void) {
    struct sc_sqlite_like_api local = api;
    local.create_function_v2 = mock_register;
    local.finalize = mock_finalize;
    int a = 0, b = 0;
    const char *single = SEARCH "(title LIKE ?1))" SEARCH_ORDER;
    const char *single_after = SEARCH "(title LIKE ?1" SC_UNICODE_LIKE_NOESC_SQL "))" SEARCH_ORDER;
    const char *two = SEARCH_NL "(title LIKE ?1 OR artist LIKE ?1)) AND Track.Id IN (8, 9, 500)" SEARCH_ORDER ";   ";
    const char *two_after = SEARCH_NL "(title LIKE ?1" SC_UNICODE_LIKE_NOESC_SQL " OR artist LIKE ?1"
        SC_UNICODE_LIKE_NOESC_SQL ")) AND Track.Id IN (8, 9, 500)" SEARCH_ORDER ";   ";
    sc_unicode_like_reset_cache();
    reject_registration = 1;
    mock_case(&a, &local, single, -1, NULL, 1, NULL);
    assert(register_calls == 1);
    reject_registration = 0;
    mock_case(&a, &local, single, (int)strlen(single), single_after, 1, NULL);
    mock_case(&a, &local, two, -1, two_after, 1, NULL);
    assert(register_calls == 2);
    mock_case(&b, &local, two, -1, two_after, 1, NULL);
    assert(register_calls == 3);
    sc_unicode_like_forget((sqlite3 *)&a);
    mock_case(&a, &local, single, -1, single_after, 1, NULL);
    assert(register_calls == 4);
    reject_rewrite = 1;
    mock_case(&a, &local, single, -1, single_after, 2, NULL);
    reject_rewrite = 0;
    bad_tail = 1;
    mock_case(&a, &local, single, -1, single_after, 2, NULL);
    bad_tail = 0;
    assert(finalized == 1);
    mock_case(&a, &local, single, -1, NULL, 1, &a);
    mock_case(&a, &local, single, (int)(strstr(single, " LIKE") - single), NULL, 1, NULL);
    static const char *const unchanged[] = {
        "DELETE FROM Track WHERE path LIKE ?", "DELETE FROM Smartlist WHERE parentPlaylistPath LIKE ?",
        "SELECT id FROM Track WHERE title LIKE ?1", SEARCH "' LIKE ?1' = ' LIKE ?1')",
        SEARCH "\" LIKE ?1\" = [ LIKE ?1] OR ` LIKE ?1` = 1)",
        SEARCH "1 /* LIKE ?1 */ AND 1 -- LIKE ?1\n)",
        SEARCH "title LIKE ?1 ESCAPE '\\')", SEARCH "title LIKE ?1 /* keep */ escape '\\')",
        SEARCH "title LIKE ?1); DELETE FROM Track WHERE path LIKE ?2",
    };
    for (size_t i = 0; i < sizeof unchanged / sizeof unchanged[0]; ++i)
        mock_case(&a, &local, unchanged[i], -1, NULL, 1, NULL);
    char *heap = NULL;
    size_t n, original, last;
    char tiny[1];
    assert(sc_unicode_search_rewrite(two, -1, tiny, sizeof tiny, &heap, &n, &original, &last) == 1);
    assert(n == strlen(two_after) && original == strlen(two) && last < n && !strcmp(heap, two_after));
    free(heap);
    sc_unicode_like_reset_cache();
    puts("Prepare rewrite, short buffers, heap copy, registration, fallback, and caller-owned tail: PASS");
}

static int sqlite_prepare_adapter(void *db, const char *sql, int n, unsigned flags, void *old, void **stmt, const char **tail) {
    (void)flags;
    assert(!old);
    sqlite3_stmt *out = NULL;
    const int rc = sqlite3_prepare_v2(db, sql, n, &out, tail);
    *stmt = out;
    return rc;
}

static unsigned search_rows(sqlite3 *db, const char *sql, const char *pattern, int rewritten) {
    void *p = NULL;
    assert((rewritten ? sc_unicode_search_prepare(db, sql, -1, 128, NULL, &p, NULL,
                                                  sqlite_prepare_adapter, &api, candidate)
                      : sqlite_prepare_adapter(db, sql, -1, 128, NULL, &p, NULL)) == SQLITE_OK);
    sqlite3_stmt *q = p;
    assert(sqlite3_bind_text(q, 1, pattern, -1, SQLITE_STATIC) == SQLITE_OK);
    unsigned rows = 0;
    int rc;
    while ((rc = sqlite3_step(q)) == SQLITE_ROW) ++rows;
    assert(rc == SQLITE_DONE && sqlite3_finalize(q) == SQLITE_OK);
    return rows;
}

static void test_search_integration(sqlite3 *db) {
    execute(db, "CREATE TABLE Information(uuid TEXT); INSERT INTO Information VALUES('test');"
                "CREATE TABLE Track(id INTEGER PRIMARY KEY, title TEXT, artist TEXT, bpmAnalyzed REAL);"
                "INSERT INTO Track(title, artist, bpmAnalyzed) VALUES ('Кино Группа крови','',128),"
                "('кино ночь','',129),('КИНО УТРО','',130),('Über den Wolken','',131),"
                "('Café Del Mar','',132),('CAFÉ NOIR','',133),('Σίγμα Ωμέγα','',134),"
                "('σίγμα βήτα','',135),('a\\b','',136),('a_b','',137),('Name','Кино',138);");
    const char *sql = SEARCH_NL "(title LIKE ?1 OR artist LIKE ?1))" SEARCH_ORDER;
    assert(search_rows(db, sql, "%über%", 0) == 0);
    static const struct { const char *pattern; unsigned n; } terms[] = {
        {"%Кино%", 4}, {"%кино%", 4}, {"%КИНО%", 4}, {"%über%", 1}, {"%Über%", 1},
        {"%café%", 2}, {"%CAFÉ%", 2}, {"%Σίγμα%", 2}, {"%σίγμα%", 2},
        {"%über%%", 1}, {"%café_%", 2}, {"%a\\b%", 1},
    };
    for (size_t i = 0; i < sizeof terms / sizeof terms[0]; ++i)
        assert(search_rows(db, sql, terms[i].pattern, 1) == terms[i].n);
    assert(search_rows(db, SEARCH_NL "(title LIKE ?1))" SEARCH_ORDER, "%кино%", 1) == 3);
    assert(scalar(db, "SELECT 'Über' LIKE 'über' ESCAPE '\\'", NULL) == 0);
    assert(scalar(db, "SELECT 'beatsource%20LINK/Track/x' LIKE 'beatsource\\%20LINK/Track/%' ESCAPE '\\'", NULL) == 1);
    assert(scalar(db, "SELECT 'sqlite_autoindex' LIKE 'sqliteX_%' ESCAPE 'X'", NULL) == 1);
    puts("Stock search misses über; rewritten search, Smartlist, wildcards and ordinary escapes: PASS");
}

int main(void) {
    test_rewrite();
    sqlite3 *fixture = NULL;
    assert(sqlite3_open(":memory:", &fixture) == SQLITE_OK);
    test_search_integration(fixture);
    sc_unicode_like_forget(fixture);
    assert(sqlite3_close(fixture) == SQLITE_OK);
    sqlite3 *db[2] = {NULL, NULL};
    printf("SQLite %s (%s)\n", sqlite3_libversion(), sqlite3_sourceid());
    stock_matches_blobs = !sqlite3_compileoption_used("LIKE_DOESNT_MATCH_BLOBS");
#ifdef REQUIRE_SQLITE_35301
    assert(sqlite3_libversion_number() == 3053001 && stock_matches_blobs);
#endif
    if (!stock_matches_blobs) puts("System SQLite excludes BLOBs: only Engine's BLOB contract is checked in this run");
    for (unsigned i = 0; i < 2; ++i) assert(sqlite3_open(":memory:", &db[i]) == SQLITE_OK);
    assert(api.create_function_v2(db[1], "like", 3, SQLITE_UTF8 | SQLITE_DETERMINISTIC,
                                  NULL, candidate, NULL, NULL, NULL) == SQLITE_OK);
    assert(api.create_function_v2(db[1], "fold_for_test", 3, SQLITE_UTF8 | SQLITE_DETERMINISTIC,
                                  NULL, unicode_with_escape_for_test, NULL, NULL, NULL) == SQLITE_OK);
    assert(sqlite3_prepare_v2(db[0], "SELECT ?2 LIKE ?1 ESCAPE ?3", -1, &query[0], NULL) == SQLITE_OK);
    assert(sqlite3_prepare_v2(db[1], "SELECT fold_for_test(?1, ?2, ?3)", -1, &query[1], NULL) == SQLITE_OK);
    assert(sqlite3_prepare_v2(db[0], "SELECT ?2 LIKE ?1", -1, &query[2], NULL) == SQLITE_OK);
    assert(sqlite3_prepare_v2(db[1], "SELECT ?2 LIKE ?1 ESCAPE ?3", -1, &query[3], NULL) == SQLITE_OK);

    check("%über%", "Well, Über den Wolken", "\\", YES);
    check("%КИНО%", "Люблю Кино", "\\", YES);
    check("%σίγμα%", "ΣΊΓΜΑ", "\\", YES);
    check("Σ", "ς", "\\", YES);
    check("Ἀ", "ἀ", "\\", YES);
    check("Ց", "ց", "\\", YES);
    check("Ḇẞ", "ḇß", "\\", YES);
    check("Ａ", "ａ", "\\", YES);
    check("ţƂ", "Ţƃ", "\\", YES);
    check("ß", "SS", "\\", NO);
    check("ſ", "s", "\\", NO);
    check("İ", "i", "\\", NO);
    check("É_", "éx", "é", YES);
    check("é_", "éx", "é", NO);
    check("Éx", "éX", "é", YES);
    check("éé", "É", "é", YES);
    check("%X", "x", "%", YES);
    check("_X", "x", "_", YES);
    check("\\_", "_", "\\", YES);
    check("%\\", "x", "\\", NO);
    check("%", "x", "", ESC_ERROR);
    check("%", "x", "xy", ESC_ERROR);
    check("%", "x", NULL, NIL);
    check(NULL, "x", "\\", NIL);
    check("%", NULL, "\\", NIL);
    check(NULL, NULL, "invalid", ESC_ERROR);
    check("_", "\xc0\x80", "\\", YES);
    check("\xef\xbf\xbd", "\xed\xa0\x80", "\\", YES);
    check("\x80", "\x80", "\\", YES);
    check("\x80", "\xbf", "\\", NO);
    check("\xc2\xb5", "\xb5", "\\", YES);
    check("%μ%", "\xb5\x81", "\\", YES);
    check("_", "\xe2\x82", "\\", YES);
    const Bytes blob_p = {.p = "a%", .n = 2, .type = SQLITE_BLOB};
    const Bytes blob_t = {.p = {'a', 0, 'z'}, .n = 3, .type = SQLITE_BLOB};
    const Bytes esc = bytes("\\");
    assert((stock_matches_blobs ? pair(&blob_p, &blob_t, &esc) : evaluate(1, &blob_p, &blob_t, &esc)) == YES);
    for (unsigned i = 0; i < 2; ++i) sqlite3_limit(db[i], SQLITE_LIMIT_LIKE_PATTERN_LENGTH, 4);
    check("%%%%", "a", "\\", YES);
    check("%%%%%", "a", "\\", LEN_ERROR);
    check("%%%%%", "a", NULL, LEN_ERROR);
    for (unsigned i = 0; i < 2; ++i) sqlite3_limit(db[i], SQLITE_LIMIT_LIKE_PATTERN_LENGTH, 50000);

    differential();
    assert(scalar(db[0], "SELECT 'Über' LIKE 'über' ESCAPE '\\'", NULL) == 0);
    assert(scalar(db[1], "SELECT 'Über' LIKE 'über'", NULL) == 0);
    assert(scalar(db[1], "SELECT 'Über' LIKE 'über'" SC_UNICODE_LIKE_NOESC_SQL, NULL) == 1);
    execute(db[1], "CREATE TABLE Smartlist(parentPlaylistPath TEXT); CREATE TABLE Track(path TEXT);"
                   "INSERT INTO Smartlist VALUES ('Über/x'), ('über/x'); INSERT INTO Track SELECT * FROM Smartlist;");
    assert(scalar(db[1], "DELETE FROM Smartlist WHERE parentPlaylistPath LIKE ?", "Über/%") == 1);
    assert(scalar(db[1], "DELETE FROM Track WHERE path LIKE ?", "Über/%") == 1);
    assert(scalar(db[1], "SELECT count(*) FROM Smartlist WHERE parentPlaylistPath='über/x'", NULL) == 1);
    assert(scalar(db[1], "SELECT count(*) FROM Track WHERE path='über/x'", NULL) == 1);
    puts("Default/off SQLite and two-argument track/Smartlist DELETE: PASS");
    for (unsigned i = 0; i < 4; ++i) assert(sqlite3_finalize(query[i]) == SQLITE_OK);
    for (unsigned i = 0; i < 2; ++i) assert(sqlite3_close(db[i]) == SQLITE_OK);
    return 0;
}
