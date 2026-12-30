#ifndef SC_REKORDBOX_LIST_LINK_H
#define SC_REKORDBOX_LIST_LINK_H

// The questions rekordbox_browse.h has about the list of a rekordbox stick in a linked deck: the library's own id, read
// on Engine's connection, and one row's small waveform, asked of this deck's service on the local socket of
// rekordbox_stage.h (pkg/webui/rekordbox_list_wave.go), which asks the deck with the stick.
//
// Both are asked on Engine's browse thread only, and the second never waits longer than SC_RBB_LINK_WAIT_MS.
//
// Included once, by engine_ui_hook.c.

#include "rekordbox_browse.h"
#include "rekordbox_file.h"

#define SC_RBB_LIST_ROUTE "/v1/enginex/rekordbox/list-waves"

// sqlite3_exec, for the one query of a library's id. Set by the hook's install.
static int (*sc_rbb_link_exec)(void *db, const char *sql, int (*cb)(void *, int, char **, char **), void *arg, char **err);

static int sc_rbb_link_uuid_row(void *arg, int n, char **values, char **names) {
    (void)names;
    const char *u = n > 0 ? values[0] : NULL;
    if (u && strlen(u) < 64 && sc_rbs_uuid_ok(u)) memcpy(arg, u, strlen(u) + 1);
    return 0;
}

static int sc_rbb_link_query_uuid(void *db, char uuid[64]) {
    uuid[0] = 0;
    if (!sc_rbb_link_exec || sc_rbb_link_exec(db, "SELECT uuid FROM Information LIMIT 1", sc_rbb_link_uuid_row, uuid, NULL)) return 0;
    return uuid[0] != 0;
}

// "RBLW1", a count, then each row: its id (64-bit, little-endian), its state, and the overview when it has one.
static int sc_rbb_link_parse(const unsigned char *b, size_t n, int64_t id, uint8_t raw[SC_RBB_RAW_LEN]) {
    if (n < 6 || memcmp(b, "RBLW1", 5)) return SC_RBB_ASK_SILENT;
    size_t at = 6;
    for (unsigned i = 0; i < b[5]; i++) {
        if (n - at < 9) break;
        const int64_t row = (int64_t)((uint64_t)sc_rbw_le32(b + at) | (uint64_t)sc_rbw_le32(b + at + 4) << 32);
        const unsigned state = b[at + 8];
        at += 9;
        if (state == 1 && n - at < SC_RBB_RAW_LEN) break;
        if (row == id) {
            if (state == 1) memcpy(raw, b + at, SC_RBB_RAW_LEN);
            return state == 1 ? SC_RBB_ASK_PICTURE : state == 0 ? SC_RBB_ASK_NONE : SC_RBB_ASK_LATER;
        }
        if (state == 1) at += SC_RBB_RAW_LEN;
    }
    return SC_RBB_ASK_SILENT;
}

static int sc_rbb_link_ask_service(const char *db, const char *uuid, uint64_t epoch, int64_t id, uint8_t raw[SC_RBB_RAW_LEN]) {
    char *json = NULL;
    size_t json_len = 0, len = 0;
    FILE *f = open_memstream(&json, &json_len);
    if (!f) return SC_RBB_ASK_LATER;
    fputs("{\"db\":", f);
    sc_rbs_json_text(f, db);
    fputs(",\"uuid\":", f);
    sc_rbs_json_text(f, uuid);
    // The epoch is this Engine's own and the library's: a new one tells the service to forget what it kept.
    fprintf(f, ",\"epoch\":\"%ld-%llu\",\"ids\":[%lld]}", (long)getpid(), (unsigned long long)epoch, (long long)id);
    if (fclose(f)) {
        free(json);
        return SC_RBB_ASK_LATER;
    }
    int status = 0;
    const long long t0 = sc_rbs_mono_ns();
    unsigned char *b = sc_rbw_post(SC_RBB_LIST_ROUTE, json, json_len, SC_RBB_LINK_WAIT_MS, &len, &status);
    free(json);
    const int said = b ? sc_rbb_link_parse(b, len, id, raw)
                     : status == 404 || status == 400 ? SC_RBB_ASK_REFUSED
                     : status == 429 ? SC_RBB_ASK_LATER
                     : SC_RBB_ASK_SILENT;
    free(b);
    if (sc_rbx_verbose) // /run/enginex-rbx-analysis-trace
        fprintf(stderr, "engine-ui-hook: linked list row %lld: %s (status %d, %.1f ms)\n", (long long)id,
                said == SC_RBB_ASK_PICTURE ? "picture" : said == SC_RBB_ASK_NONE ? "none" : said == SC_RBB_ASK_LATER ? "later"
                : said == SC_RBB_ASK_REFUSED ? "refused" : "no answer", status, (double)(sc_rbs_mono_ns() - t0) / 1e6);
    return said;
}

// Turns the linked libraries' rows on. exec: sqlite3_exec.
static void sc_rbb_link_install(int (*exec)(void *, const char *, int (*)(void *, int, char **, char **), void *, char **)) {
    sc_rbb_link_exec = exec;
    sc_rbb_link_uuid = sc_rbb_link_query_uuid;
    sc_rbb_link_ask = sc_rbb_link_ask_service;
}

#endif
