#ifndef SC_REKORDBOX_FILE_H
#define SC_REKORDBOX_FILE_H

// What rekordbox calculated for a track is read from its stick, never calculated again. The hook asks stream-sync by the
// file's path, on the local socket of rekordbox_stage.h, and gets the answer from the one track's ANLZ files at the
// moment Engine needs it (pkg/webui/rekordbox_file.go):
//
//   sc_rbw_ask(SC_RBW_ANALYSIS)  the analysis (grid, track data, overviews), asked in OfflineAnalyzer before it would
//                                analyse a stick's track: the one place every analysis goes through, on every model.
//
// Included once, by engine_ui_hook.c.

#include "rekordbox_stage.h"

#define SC_RBW_ANALYSIS "/v1/enginex/rekordbox/track-analysis"
#define SC_RBW_MAX_BODY (8u << 20)
#define SC_RBW_MAX_HEAD (16u << 10)

// A file on a drive that has a rekordbox export ("/media/<volume>/PIONEER/rekordbox", hidden on some Mac drives) or a
// library the bridge made. Any other file costs a compare, or up to three looks at the drive. The export alone counts:
// a drive that cannot be written, or that was not read yet, has no library of the bridge's.
// "net://<deck>/<volume>/..." is a file on a drive in another deck (Engine Link). Only that deck can say what its drive is;
// this one's stream-sync asks it. A deck's internal library, the volume "(Unknown)", has nothing of rekordbox's.
static int sc_rbw_on_stick(const char *file) {
    static const char *const marks[] = {"Engine Library/Database2/" SC_RBS_SNAPSHOT, "PIONEER/rekordbox", ".PIONEER/rekordbox"};
    const size_t n = strlen(sc_rbx_drives);
    if (file && !strncmp(file, "net://", 6)) {
        const char *volume = strchr(file + 6, '/');
        return volume && volume > file + 6 && strncmp(volume, "/(Unknown)/", 11) && strchr(volume + 1, '/') > volume + 1;
    }
    if (!file || strncmp(file, sc_rbx_drives, n)) return 0;
    const char *slash = strchr(file + n, '/');
    if (!slash || slash == file + n) return 0;
    for (size_t i = 0; i < sizeof marks / sizeof *marks; i++) {
        char mark[PATH_MAX];
        if (snprintf(mark, sizeof mark, "%.*s/%s", (int)(slash - file), file, marks[i]) < (int)sizeof mark && !access(mark, F_OK)) return 1;
    }
    return 0;
}

// Sends the JSON body to route and returns the reply's body (malloc) with its length, or NULL with *status set: the HTTP
// status, or 0 when nobody answered in time.
static unsigned char *sc_rbw_post(const char *route, const char *json, size_t json_len, int timeout_ms, size_t *len, int *status) {
    *status = 0;
    pthread_mutex_lock(&sc_rbs_mu);
    sc_rbs_ondemand_load_env_locked();
    pthread_mutex_unlock(&sc_rbs_mu);
    const long long deadline = sc_rbs_mono_ns() + (long long)timeout_ms * 1000000LL;
    char *request = NULL;
    size_t request_len = 0;
    FILE *f = open_memstream(&request, &request_len);
    if (!f) return NULL;
    fprintf(f, "POST %s HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Type: application/json\r\nContent-Length: %zu\r\nConnection: close\r\n\r\n", route, json_len);
    (void)!fwrite(json, 1, json_len, f);
    const int bad = fclose(f);
    const char *unused;
    int fd = bad ? -1 : sc_rbs_ondemand_connect(deadline, route, &unused);
    if (fd < 0 || sc_rbs_send_all(fd, request, request_len, deadline)) {
        if (fd >= 0) close(fd);
        free(request);
        return NULL;
    }
    free(request);
    // The server closes the connection after its reply: read to the end, then look at it once.
    size_t cap = 64u << 10, have = 0;
    unsigned char *b = malloc(cap);
    int whole = 0;
    while (b && !whole) {
        if (have == cap) {
            unsigned char *more = cap < SC_RBW_MAX_BODY + SC_RBW_MAX_HEAD ? realloc(b, cap * 2) : NULL;
            if (!more) break;
            b = more;
            cap *= 2;
        }
        ssize_t n = recv(fd, b + have, cap - have, 0);
        if (n > 0) have += (size_t)n;
        else if (!n) whole = 1;
        else if (errno == EAGAIN || errno == EWOULDBLOCK) {
            if (sc_rbs_poll_fd(fd, POLLIN, deadline) <= 0) break;
        } else if (errno != EINTR) break;
    }
    close(fd);
    size_t head = 0;
    for (size_t i = 0; whole && i + 4 <= have && i < SC_RBW_MAX_HEAD; i++)
        if (!memcmp(b + i, "\r\n\r\n", 4)) { head = i + 4; break; }
    const unsigned char *space = head > 12 ? memchr(b, ' ', 12) : NULL;
    if (space) *status = atoi((const char *)space + 1);
    long long length = -1;
    for (const char *p = (const char *)b, *end = p + head; head && p < end;) {
        const char *nl = memchr(p, '\n', (size_t)(end - p));
        char value[24];
        if (!nl) break;
        if (sc_rbs_hdr_match(p, (size_t)(nl - p), "Content-Length", value, sizeof value)) length = atoll(value);
        p = nl + 1;
    }
    if (*status != 200 || length < 5 || (size_t)length != have - head) {
        if (*status == 200) *status = 0; // cut short
        free(b);
        return NULL;
    }
    memmove(b, b + head, (size_t)length);
    *len = (size_t)length;
    return b;
}

// Asks route for file: the reply as sc_rbw_post returns it.
static unsigned char *sc_rbw_ask(const char *route, const char *file, int rgb, int timeout_ms, size_t *len, int *status) {
    *status = 0;
    char *json = NULL;
    size_t json_len = 0;
    FILE *f = open_memstream(&json, &json_len);
    if (!f) return NULL;
    fputs("{\"file\":", f);
    sc_rbs_json_text(f, file);
    fputs(rgb ? ",\"rgb\":true}" : "}", f);
    if (fclose(f)) {
        free(json);
        return NULL;
    }
    unsigned char *b = sc_rbw_post(route, json, json_len, timeout_ms, len, status);
    free(json);
    return b;
}

static uint32_t sc_rbw_le32(const unsigned char *b) {
    return (uint32_t)b[0] | (uint32_t)b[1] << 8 | (uint32_t)b[2] << 16 | (uint32_t)b[3] << 24;
}

// The two parts of an SC_RBW_ANALYSIS reply: "RBXP1", then the EXPF body and the RGB overview, each after its length.
static int sc_rbw_parse_analysis(unsigned char *b, size_t n, unsigned char *part[2], uint32_t len[2]) {
    size_t at = 5;
    if (n < 13 || memcmp(b, "RBXP1", 5)) return 0;
    for (int i = 0; i < 2; i++) {
        if (n - at < 4) return 0;
        len[i] = sc_rbw_le32(b + at);
        at += 4;
        if (len[i] > n - at) return 0;
        part[i] = b + at;
        at += len[i];
    }
    return at == n && len[0] > 0;
}

#endif
