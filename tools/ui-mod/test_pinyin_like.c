/* Comprehensive unit, SQLite integration, and performance tests for cjk_pinyin_like.h.
 * Build & run with ASan + UBSan:
 *   gcc -O2 -Wall -Wextra -Werror -fsanitize=address,undefined \
 *       tools/ui-mod/test_pinyin_like.c -lsqlite3 -o /tmp/test_pinyin_like
 *   /tmp/test_pinyin_like
 */
#define _POSIX_C_SOURCE 200809L
#include "cjk_pinyin_like.h"
#include <assert.h>
#include <sqlite3.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

static void bridge_result_int(void *ctx, int v) {
    sqlite3_result_int((sqlite3_context *)ctx, v);
}
static void bridge_result_null(void *ctx) {
    sqlite3_result_null((sqlite3_context *)ctx);
}
static int bridge_value_bytes(void *val) {
    return sqlite3_value_bytes((sqlite3_value *)val);
}
static const unsigned char *bridge_value_text(void *val) {
    return sqlite3_value_text((sqlite3_value *)val);
}
static int bridge_value_type(void *val) {
    return sqlite3_value_type((sqlite3_value *)val);
}

static const struct sc_pinyin_sqlite_api test_sq_api = {
    .result_int  = bridge_result_int,
    .result_null = bridge_result_null,
    .value_bytes = bridge_value_bytes,
    .value_text  = bridge_value_text,
    .value_type  = bridge_value_type,
};

static void test_sqlite_like_cb(sqlite3_context *ctx, int argc, sqlite3_value **argv) {
    sc_pinyin_like_sqlite_eval(ctx, argc, (void **)argv, &test_sq_api);
}

static void register_like(sqlite3 *db) {
    int rc2 = sqlite3_create_function_v2(db, "like", 2, SQLITE_UTF8 | SQLITE_DETERMINISTIC,
                                         NULL, test_sqlite_like_cb, NULL, NULL, NULL);
    int rc3 = sqlite3_create_function_v2(db, "like", 3, SQLITE_UTF8 | SQLITE_DETERMINISTIC,
                                         NULL, test_sqlite_like_cb, NULL, NULL, NULL);
    assert(rc2 == SQLITE_OK && rc3 == SQLITE_OK);
}

static int like_direct(const char *pat, const char *txt) {
    return sc_pinyin_like_match((const unsigned char *)pat, strlen(pat),
                                (const unsigned char *)txt, strlen(txt),
                                0, NULL, 0);
}

static int like_direct_esc(const char *pat, const char *txt, const char *esc) {
    return sc_pinyin_like_match((const unsigned char *)pat, strlen(pat),
                                (const unsigned char *)txt, strlen(txt),
                                1, (const unsigned char *)esc, strlen(esc));
}

static int query_single_int(sqlite3 *db, const char *sql, int *is_null_out) {
    sqlite3_stmt *stmt = NULL;
    assert(sqlite3_prepare_v2(db, sql, -1, &stmt, NULL) == SQLITE_OK);
    assert(sqlite3_step(stmt) == SQLITE_ROW);
    int t = sqlite3_column_type(stmt, 0);
    int val = 0;
    if (t == SQLITE_NULL) {
        if (is_null_out) *is_null_out = 1;
    } else {
        if (is_null_out) *is_null_out = 0;
        val = sqlite3_column_int(stmt, 0);
    }
    sqlite3_finalize(stmt);
    return val;
}

static int count_like_matches(sqlite3 *db, const char *pattern, const char *esc) {
    sqlite3_stmt *stmt = NULL;
    const char *sql = esc
        ? "SELECT COUNT(*) FROM Track WHERE title LIKE ?1 ESCAPE ?2"
        : "SELECT COUNT(*) FROM Track WHERE title LIKE ?1";
    assert(sqlite3_prepare_v2(db, sql, -1, &stmt, NULL) == SQLITE_OK);
    assert(sqlite3_bind_text(stmt, 1, pattern, -1, SQLITE_STATIC) == SQLITE_OK);
    if (esc) assert(sqlite3_bind_text(stmt, 2, esc, -1, SQLITE_STATIC) == SQLITE_OK);
    assert(sqlite3_step(stmt) == SQLITE_ROW);
    int count = sqlite3_column_int(stmt, 0);
    sqlite3_finalize(stmt);
    return count;
}

static int has_title_match(sqlite3 *db, const char *pattern, const char *esc, const char *want_title) {
    sqlite3_stmt *stmt = NULL;
    const char *sql = esc
        ? "SELECT 1 FROM Track WHERE title = ?3 AND title LIKE ?1 ESCAPE ?2"
        : "SELECT 1 FROM Track WHERE title = ?2 AND title LIKE ?1";
    assert(sqlite3_prepare_v2(db, sql, -1, &stmt, NULL) == SQLITE_OK);
    assert(sqlite3_bind_text(stmt, 1, pattern, -1, SQLITE_STATIC) == SQLITE_OK);
    if (esc) {
        assert(sqlite3_bind_text(stmt, 2, esc, -1, SQLITE_STATIC) == SQLITE_OK);
        assert(sqlite3_bind_text(stmt, 3, want_title, -1, SQLITE_STATIC) == SQLITE_OK);
    } else {
        assert(sqlite3_bind_text(stmt, 2, want_title, -1, SQLITE_STATIC) == SQLITE_OK);
    }
    int found = (sqlite3_step(stmt) == SQLITE_ROW);
    sqlite3_finalize(stmt);
    return found;
}

static void test_sqlite_like_compat(void) {
    sqlite3 *db = NULL;
    assert(sqlite3_open(":memory:", &db) == SQLITE_OK);
    register_like(db);

    int is_null = 0;
    /* NULL propagation */
    query_single_int(db, "SELECT 'abc' LIKE NULL", &is_null);
    assert(is_null == 1);
    query_single_int(db, "SELECT NULL LIKE 'a%'", &is_null);
    assert(is_null == 1);
    query_single_int(db, "SELECT 'abc' LIKE 'a%' ESCAPE NULL", &is_null);
    assert(is_null == 1);
    query_single_int(db, "SELECT NULL LIKE NULL", &is_null);
    assert(is_null == 1);

    /* ASCII case-insensitivity & exact non-ASCII UTF-8 */
    assert(query_single_int(db, "SELECT 'Hello World' LIKE 'hello%'", &is_null) == 1 && !is_null);
    assert(query_single_int(db, "SELECT 'Daft Punk' LIKE '%DAFT%'", &is_null) == 1 && !is_null);
    assert(query_single_int(db, "SELECT 'é' LIKE 'É'", &is_null) == 0 && !is_null);
    assert(query_single_int(db, "SELECT 'é' LIKE '_'", &is_null) == 1 && !is_null);
    assert(query_single_int(db, "SELECT '中' LIKE '_'", &is_null) == 1 && !is_null);
    assert(query_single_int(db, "SELECT '中文' LIKE '__'", &is_null) == 1 && !is_null);
    assert(query_single_int(db, "SELECT '中文' LIKE '_'", &is_null) == 0 && !is_null);

    /* Empty strings, %, _, backtracking */
    assert(query_single_int(db, "SELECT '' LIKE ''", &is_null) == 1);
    assert(query_single_int(db, "SELECT '' LIKE '%'", &is_null) == 1);
    assert(query_single_int(db, "SELECT '' LIKE '_'", &is_null) == 0);
    assert(query_single_int(db, "SELECT 'abc' LIKE ''", &is_null) == 0);
    assert(query_single_int(db, "SELECT 'axbxb' LIKE 'a%b'", &is_null) == 1);
    assert(query_single_int(db, "SELECT 'ab' LIKE '%a'", &is_null) == 0);
    assert(query_single_int(db, "SELECT 12345 LIKE '12%'", &is_null) == 1);

    /* ESCAPE semantics (case-sensitive escape, trailing escape, multi-byte escape, '%' as escape) */
    assert(query_single_int(db, "SELECT 'a%b' LIKE 'a\\%b' ESCAPE '\\'", &is_null) == 1);
    assert(query_single_int(db, "SELECT 'aXXb' LIKE 'a\\%b' ESCAPE '\\'", &is_null) == 0);
    assert(query_single_int(db, "SELECT 'a_b' LIKE 'a\\_b' ESCAPE '\\'", &is_null) == 1);
    assert(query_single_int(db, "SELECT 'aXb' LIKE 'a\\_b' ESCAPE '\\'", &is_null) == 0);
    assert(query_single_int(db, "SELECT 'a\\b' LIKE 'a\\\\b' ESCAPE '\\'", &is_null) == 1);
    assert(query_single_int(db, "SELECT 'abc\\' LIKE 'abc\\' ESCAPE '\\'", &is_null) == 0);
    assert(query_single_int(db, "SELECT 'abc' LIKE 'abc\\' ESCAPE '\\'", &is_null) == 0);
    assert(query_single_int(db, "SELECT 'a%b' LIKE 'a!%b' ESCAPE '!'", &is_null) == 1);
    assert(query_single_int(db, "SELECT 'a%b' LIKE 'a中%b' ESCAPE '中'", &is_null) == 1);
    assert(query_single_int(db, "SELECT 'a%b' LIKE 'a%%b' ESCAPE '%'", &is_null) == 1);
    assert(query_single_int(db, "SELECT 'a' LIKE 'A' ESCAPE 'a'", &is_null) == 1);
    assert(query_single_int(db, "SELECT 'a' LIKE 'A' ESCAPE 'A'", &is_null) == 0);

    /* Pathological wildcard backtracking must stay fast O(N*M) */
    char long_a[129];
    memset(long_a, 'a', 128);
    long_a[128] = '\0';
    assert(like_direct("%a%a%a%a%a%a%a%a%a%a%a%a%a%a%a%b", long_a) == 0);
    assert(like_direct("%%%%%a%%%%%a%%%%%", long_a) == 1);

    /* Invalid ESCAPE & malformed UTF-8 do not crash or trigger UB */
    assert(like_direct_esc("%a%", "abc", "") == 0);
    assert(like_direct_esc("%a%", "abc", "ab") == 0);
    const unsigned char bad_utf8[5] = {0xFF, 0xFE, 0xE4, 0x20, 0x80};
    assert(sc_pinyin_like_match((const unsigned char *)"%zjl%", 5, bad_utf8, sizeof bad_utf8, 0, NULL, 0) == 0);
    assert(sc_pinyin_like_match(bad_utf8, sizeof bad_utf8, bad_utf8, sizeof bad_utf8, 0, NULL, 0) == 1);

    sqlite3_close(db);
    puts("stock SQLite LIKE compatibility (NULL, ASCII fold, UTF-8, %, _, ESCAPE, backtracking): PASS");
}

static void test_pinyin_track_search_sql(void) {
    char db_path[] = "/tmp/test-pinyin-like-XXXXXX";
    int fd = mkstemp(db_path);
    assert(fd >= 0);
    close(fd);

    sqlite3 *db = NULL;
    assert(sqlite3_open(db_path, &db) == SQLITE_OK);
    const char *schema =
        "CREATE TABLE Track (id INTEGER PRIMARY KEY, title TEXT, path TEXT);"
        "INSERT INTO Track(title, path) VALUES"
        " ('周杰伦 - 青花瓷', '/media/SSD/周杰伦 - 青花瓷.flac'),"
        " ('周 杰 伦 - 稻香 (Live)', '/media/SSD/周 杰 伦 - 稻香.mp3'),"
        " ('电子音乐节 (2025 Remix)', '/media/USB/电子音乐节.wav'),"
        " ('一路向北', '/media/SD/一路向北.mp3'),"
        " ('反方向的钟', '/media/SSD/反方向的钟.flac'),"
        " ('起风了', '/media/SSD/起风了.mp3'),"
        " ('双截棍', '/media/SSD/双截棍.mp3'),"
        " ('抖音热歌 - 车载串烧', '/media/USB/抖音热歌.mp3'),"
        " ('越南鼓 - 劲爆舞曲', '/media/USB/越南鼓.mp3'),"
        " ('原乡鼓', '/media/USB/原乡鼓.mp3'),"
        " ('独家舞曲 (司凤)', '/media/USB/独家舞曲.mp3'),"
        " ('南京 - 人民广场', '/media/SD/南京.mp3'),"
        " ('绿光 - 钢琴曲', '/media/SD/绿光.flac'),"
        " ('西安 - 响亮', '/media/SD/西安.mp3'),"
        " ('先声夺人', '/media/SD/先声夺人.mp3'),"
        " ('知音难觅', '/media/SSD/知音难觅.flac'),"
        " ('重庆森林 - 长大', '/media/SSD/重庆森林.mp3'),"
        " ('01.美拍3.wav', '/media/USB/01.美拍3.wav'),"
        " ('Daft Punk - One More Time', '/media/SSD/daft.flac'),"
        " ('Fred again.. - Delilah', '/media/SSD/fred.mp3');";
    assert(sqlite3_exec(db, schema, NULL, NULL, NULL) == SQLITE_OK);
    sqlite3_close(db);

    /* Reopen READONLY (matches read-only HFS+/USB sticks!) and register custom LIKE. */
    assert(sqlite3_open_v2(db_path, &db, SQLITE_OPEN_READONLY, NULL) == SQLITE_OK);
    register_like(db);

    /* 1. Initials (简拼) including spaced titles & DJ booth terms */
    assert(has_title_match(db, "%zjl%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%ZJL%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%zjl%", NULL, "周 杰 伦 - 稻香 (Live)"));
    assert(has_title_match(db, "%qhc%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%ylxb%", NULL, "一路向北"));
    assert(has_title_match(db, "%zynm%", NULL, "知音难觅"));
    assert(has_title_match(db, "%yng%", NULL, "越南鼓 - 劲爆舞曲"));
    assert(has_title_match(db, "%yxg%", NULL, "原乡鼓"));
    assert(has_title_match(db, "%dyrg%", NULL, "抖音热歌 - 车载串烧"));
    assert(has_title_match(db, "%czcs%", NULL, "抖音热歌 - 车载串烧"));
    assert(has_title_match(db, "%sf%", NULL, "独家舞曲 (司凤)"));
    assert(has_title_match(db, "%zjlqhc%", NULL, "周杰伦 - 青花瓷"));

    /* 2. Full Pinyin */
    assert(has_title_match(db, "%zhoujielun%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%qinghuaci%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%yiluxiangbei%", NULL, "一路向北"));
    assert(has_title_match(db, "%zhiyinnanmi%", NULL, "知音难觅"));
    assert(has_title_match(db, "%fanfangxiangdezhong%", NULL, "反方向的钟"));

    /* 3. Mixed full + initial, retroflex zh/ch/sh, and mixed CJK + Pinyin */
    assert(has_title_match(db, "%zhoujl%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%zhjl%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%zhiynm%", NULL, "知音难觅"));
    assert(has_title_match(db, "%一路xb%", NULL, "一路向北"));
    assert(has_title_match(db, "%知音nm%", NULL, "知音难觅"));
    assert(has_title_match(db, "%周杰伦qhc%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%dy热歌%", NULL, "抖音热歌 - 车载串烧"));

    /* 4. Multi-token space and '%' queries (both 2-arg and 3-arg ESCAPE) */
    assert(has_title_match(db, "%zjl qhc%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%zjl%qhc%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%qhc zjl%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%zjl qhc%", "\\", "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%zjl%qhc%", "\\", "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%dzyyj remix%", NULL, "电子音乐节 (2025 Remix)"));
    assert(has_title_match(db, "%zjl live%", NULL, "周 杰 伦 - 稻香 (Live)"));
    assert(has_title_match(db, "%dyrg czcs%", NULL, "抖音热歌 - 车载串烧"));
    assert(has_title_match(db, "%yng jbwq%", NULL, "越南鼓 - 劲爆舞曲"));
    assert(count_like_matches(db, "%zjl qhc%", NULL) == 1);

    /* 5. Polyphones: 乐 (yue/le), 重 (chong/zhong), 长 (chang/zhang) */
    assert(has_title_match(db, "%yyj%", NULL, "电子音乐节 (2025 Remix)"));
    assert(has_title_match(db, "%ylj%", NULL, "电子音乐节 (2025 Remix)"));
    assert(has_title_match(db, "%yinyuejie%", NULL, "电子音乐节 (2025 Remix)"));
    assert(has_title_match(db, "%yinlej%", NULL, "电子音乐节 (2025 Remix)"));
    assert(has_title_match(db, "%cqsl%", NULL, "重庆森林 - 长大"));
    assert(has_title_match(db, "%zqsl%", NULL, "重庆森林 - 长大"));
    assert(has_title_match(db, "%chongqing%", NULL, "重庆森林 - 长大"));
    assert(has_title_match(db, "%zhangda%", NULL, "重庆森林 - 长大"));
    assert(has_title_match(db, "%changda%", NULL, "重庆森林 - 长大"));

    /* 6. Live incremental typing prefix at end of query (exact + fuzzy) */
    const char *live_exact[] = {"%z%", "%zh%", "%zho%", "%zhou%", "%zhouj%",
                                "%zhouji%", "%zhoujie%", "%zhoujiel%", "%zhoujielu%", "%zhoujielun%"};
    for (size_t i = 0; i < sizeof live_exact / sizeof *live_exact; i++) {
        assert(has_title_match(db, live_exact[i], NULL, "周杰伦 - 青花瓷"));
    }
    const char *live_fuzzy[] = {"%z%", "%zo%", "%zou%", "%zouj%", "%zouji%", "%zoujielun%"};
    for (size_t i = 0; i < sizeof live_fuzzy / sizeof *live_fuzzy; i++) {
        assert(has_title_match(db, live_fuzzy[i], NULL, "周杰伦 - 青花瓷"));
    }
    assert(has_title_match(db, "%zhiy%", NULL, "知音难觅"));
    assert(has_title_match(db, "%zhiyi%", NULL, "知音难觅"));
    assert(has_title_match(db, "%qinghu%", NULL, "周杰伦 - 青花瓷"));
    assert(has_title_match(db, "%qinghuach%", NULL, "周杰伦 - 青花瓷"));

    /* 7. Fuzzy Pinyin (all 12 pairs, k >= 2) */
    assert(has_title_match(db, "%ziyinnanmi%", NULL, "知音难觅"));              /* zh <-> z */
    assert(has_title_match(db, "%qinghuachi%", NULL, "周杰伦 - 青花瓷"));        /* ch <-> c */
    assert(has_title_match(db, "%cezaichuanshao%", NULL, "抖音热歌 - 车载串烧")); /* ch <-> c */
    assert(has_title_match(db, "%suangjiegun%", NULL, "双截棍"));               /* sh <-> s */
    assert(has_title_match(db, "%lanjing%", NULL, "南京 - 人民广场"));           /* n <-> l */
    assert(has_title_match(db, "%hanfangxiangdezhong%", NULL, "反方向的钟"));    /* f <-> h */
    assert(has_title_match(db, "%lenmin%", NULL, "南京 - 人民广场"));            /* r <-> l */
    assert(has_title_match(db, "%yingyuejie%", NULL, "电子音乐节 (2025 Remix)")); /* in <-> ing */
    assert(has_title_match(db, "%nanjin%", NULL, "南京 - 人民广场"));            /* in <-> ing */
    assert(has_title_match(db, "%qifenle%", NULL, "起风了"));                   /* en <-> eng */
    assert(has_title_match(db, "%ganqinqu%", NULL, "绿光 - 钢琴曲"));            /* an <-> ang */
    assert(has_title_match(db, "%xianlian%", NULL, "西安 - 响亮"));              /* ian <-> iang */
    assert(has_title_match(db, "%suanjiegun%", NULL, "双截棍"));                /* sh<->s + uan<->uang */
    assert(has_title_match(db, "%lvguang%", NULL, "绿光 - 钢琴曲"));             /* v */
    assert(has_title_match(db, "%luguang%", NULL, "绿光 - 钢琴曲"));             /* v <-> u */
    assert(has_title_match(db, "%gangqinqv%", NULL, "绿光 - 钢琴曲"));           /* u <-> v */

    /* Crisp 1-letter initials: fuzzy must NOT blur single-letter initials */
    assert(!has_title_match(db, "%lj%", NULL, "南京 - 人民广场"));
    assert(!has_title_match(db, "%lm%", NULL, "南京 - 人民广场"));
    assert(!has_title_match(db, "%qhl%", NULL, "起风了"));

    /* 8. Apostrophe syllable separator */
    assert(has_title_match(db, "%xi'an%", NULL, "西安 - 响亮"));
    assert(!has_title_match(db, "%xi'an%", NULL, "先声夺人"));
    assert(has_title_match(db, "%zhou'jie'lun%", NULL, "周杰伦 - 青花瓷"));

    /* 9. Negative tests & path/SQL/extension guardrails */
    assert(count_like_matches(db, "%abc%", NULL) == 0);
    assert(!has_title_match(db, "%zy%", NULL, "周杰伦 - 青花瓷"));
    assert(!has_title_match(db, "%zjl nonexistent%", NULL, "周杰伦 - 青花瓷"));
    assert(count_like_matches(db, "%/media/usb/%", NULL) == 0);
    assert(count_like_matches(db, "file://%", NULL) == 0);
    assert(count_like_matches(db, "sqlite_%", NULL) == 0);
    assert(!has_title_match(db, "%.mp3", NULL, "01.美拍3.wav"));

    /* Path column LIKE still works identically to stock SQLite */
    sqlite3_stmt *ps = NULL;
    assert(sqlite3_prepare_v2(db, "SELECT COUNT(*) FROM Track WHERE path LIKE '%/media/USB/%'", -1, &ps, NULL) == SQLITE_OK);
    assert(sqlite3_step(ps) == SQLITE_ROW && sqlite3_column_int(ps, 0) == 6);
    sqlite3_finalize(ps);

    /* Non-CJK rows still match normally and do not false-match */
    assert(has_title_match(db, "%daft%", NULL, "Daft Punk - One More Time"));
    assert(!has_title_match(db, "%zjl%", NULL, "Daft Punk - One More Time"));

    /* Boundary stress: >64-byte query and >300-codepoint CJK haystack */
    char long_pat[100];
    long_pat[0] = '%';
    memset(long_pat + 1, 'a', 80);
    long_pat[81] = '%';
    long_pat[82] = '\0';
    assert(like_direct(long_pat, "周杰伦 - 青花瓷") == 0);

    char long_cjk[1024];
    size_t off = 0;
    for (int i = 0; i < 310; i++) {
        memcpy(long_cjk + off, "乐", 3);
        off += 3;
    }
    long_cjk[off] = '\0';
    assert(like_direct("%yyy%", long_cjk) == 1);
    assert(like_direct("%abc%", long_cjk) == 0);

    /* Dynamic algorithmic coverage for arbitrary 5-char Mandarin & DJ titles */
    assert(like_direct("%yngcs%", "越南鼓串烧") == 1);
    assert(like_direct("%yuenanguchuanshao%", "越南鼓串烧") == 1);
    assert(like_direct("%yuenangcs%", "越南鼓串烧") == 1);
    assert(like_direct("%越南gcs%", "越南鼓串烧") == 1);
    assert(like_direct("%yuelangucuanshao%", "越南鼓串烧") == 1); /* fuzzy n↔l, ch↔c */
    assert(like_direct("%yxgwq%", "原乡鼓舞曲") == 1);
    assert(like_direct("%ffxdz%", "反方向的钟") == 1);
    assert(like_direct("%fanfangx%", "反方向的钟") == 1);
    assert(like_direct("%abc%", "越南鼓串烧") == 0);

    sqlite3_close(db);
    unlink(db_path);
    puts("SQLite Pinyin LIKE search (initials, full, mixed, multi-token, polyphone, fuzzy, prefix, RO DB, guards): PASS");
}

static double now_ms(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (double)ts.tv_sec * 1000.0 + (double)ts.tv_nsec / 1e6;
}

static void test_performance_benchmark(void) {
    sqlite3 *db = NULL;
    assert(sqlite3_open(":memory:", &db) == SQLITE_OK);
    register_like(db);
    assert(sqlite3_exec(db, "CREATE TABLE Track (id INTEGER PRIMARY KEY, title TEXT);", NULL, NULL, NULL) == SQLITE_OK);
    assert(sqlite3_exec(db, "BEGIN;", NULL, NULL, NULL) == SQLITE_OK);

    sqlite3_stmt *ins = NULL;
    assert(sqlite3_prepare_v2(db, "INSERT INTO Track(title) VALUES(?1)", -1, &ins, NULL) == SQLITE_OK);

    /* 10,000 non-CJK rows */
    char buf[128];
    for (int i = 0; i < 10000; i++) {
        snprintf(buf, sizeof buf, "Artist %04d - Club Track Remix %04d (Extended Mix)", i, i);
        sqlite3_reset(ins);
        sqlite3_bind_text(ins, 1, buf, -1, SQLITE_TRANSIENT);
        assert(sqlite3_step(ins) == SQLITE_DONE);
    }

    /* 5,000 CJK rows */
    static const char *cjk_pool[] = {
        "电子音乐节 现场混音",
        "一路向北 吉他版",
        "反方向的钟 慢摇",
        "起风了 车载串烧",
        "抖音热歌 劲爆舞曲",
        "越南鼓 独家版",
        "原乡鼓 重低音",
        "海阔天空 经典现场",
        "南京 人民广场 夜色",
        "绿光 钢琴曲 伴奏",
    };
    for (int i = 0; i < 4999; i++) {
        snprintf(buf, sizeof buf, "%s %04d", cjk_pool[i % 10], i);
        sqlite3_reset(ins);
        sqlite3_bind_text(ins, 1, buf, -1, SQLITE_TRANSIENT);
        assert(sqlite3_step(ins) == SQLITE_DONE);
    }
    sqlite3_reset(ins);
    sqlite3_bind_text(ins, 1, "周杰伦 - 青花瓷", -1, SQLITE_STATIC);
    assert(sqlite3_step(ins) == SQLITE_DONE);
    sqlite3_finalize(ins);
    assert(sqlite3_exec(db, "COMMIT;", NULL, NULL, NULL) == SQLITE_OK);

    double t0 = now_ms();
    int hits1 = count_like_matches(db, "%zjl qhc%", NULL);
    double dt1 = now_ms() - t0;
    assert(hits1 == 1);

    double t1 = now_ms();
    int hits2 = count_like_matches(db, "%dzyyj%", NULL);
    double dt2 = now_ms() - t1;
    assert(hits2 == 500);

    double t2 = now_ms();
    int hits3 = count_like_matches(db, "%nomatchxyz%", NULL);
    double dt3 = now_ms() - t2;
    assert(hits3 == 0);

    printf("benchmark (10,000 non-CJK + 5,000 CJK rows): zjl qhc=%.2f ms (hits=%d), dzyyj=%.2f ms (hits=%d), miss=%.2f ms: PASS\n",
           dt1, hits1, dt2, hits2, dt3);
    /* Generous upper bound even under ASan+UBSan instrumentation. */
    assert(dt1 < 1000.0 && dt2 < 1000.0 && dt3 < 1000.0);

    sqlite3_close(db);
}

int main(void) {
    test_sqlite_like_compat();
    test_pinyin_track_search_sql();
    test_performance_benchmark();
    puts("ALL test_pinyin_like TESTS PASSED");
    return 0;
}
