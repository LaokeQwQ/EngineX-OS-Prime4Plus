// Conformance harness: runs the Engine hook's REAL analyzer client (oa_bgx_request,
// oa_read_perf_buffer and helpers, cut verbatim out of tools/ui-mod/engine_ui_hook.c) against the
// Go analyzer service on a Unix socket. See tools/ui-mod/test_analyzer_conformance.sh.
//
// Build (on a build host; never on the laptop):
//   sh tools/ui-mod/test_analyzer_conformance.sh <engine_ui_hook.c from lane/analyzer-choice>
// which extracts the client part to $OUT/hook_client.inc and compiles:
//   gcc -O1 -Wall -D_GNU_SOURCE -DENGINE_UI_HOOK_TEST -DHOOK_CLIENT_INC='"hook_client.inc"'
//       -I$OUT -o $OUT/test_analyzer_client tools/ui-mod/test_analyzer_client.c
//
// Usage: test_analyzer_client <socket> <audio path> <out dir>
// Prints "OK bpm=<f> len=<a>,<b>,<c>" and a "FREE=ok|crash" line (does free(p.buf), as the hook does, survive?) and writes part0/1/2.bin (trackData, beatData, overview) on a
// 200 that the hook's own validator accepts, or "FAILOPEN" when the hook would run stock analysis.
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <poll.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <sys/un.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

typedef unsigned char uchar;
enum {
    OA_FINISHED = 0, OA_STARTED = 1, OA_DONE = 2, OA_STOPPED = 5, OA_PROGRESS_SIG = 6,
    OA_TRACK = 8, OA_BEATS = 9, OA_OVERVIEW = 10, OA_OVERVIEW_RGB = 11
};
#if defined(__aarch64__)
#define OA_PROGRESS 0xd0
#else
#define OA_PROGRESS 0x90
#endif

static void oa_emit(void *o, int signal, void *arg) {
    (void)o;
    (void)signal;
    (void)arg;
}

static void oa_emit_bytes(void *o, int signal, const char *data, uint32_t len) {
    (void)o;
    (void)signal;
    (void)data;
    (void)len;
}

static const char *oa_sock_path;
#define OA_BGX_SOCKET oa_sock_path
#define SC_UI_SETTINGS "/nonexistent/settings.conf"
#include HOOK_CLIENT_INC

int main(int argc, char **argv) {
    if (argc != 4) {
        fprintf(stderr, "usage: %s <socket> <audio path> <out dir>\n", argv[0]);
        return 2;
    }
    oa_sock_path = argv[1];
    static unsigned char stream_obj[256];
    oa_bgx_stream_obj = stream_obj;
    struct oa_perf p = {0};
    if (!oa_bgx_request(argv[2], &p)) {
        puts("FAILOPEN");
        return 0;
    }
    printf("OK bpm=%.9f len=%u,%u,%u\n", p.bpm, p.len[0], p.len[1], p.len[2]);
    for (int i = 0; i < 3; i++) {
        char path[PATH_MAX];
        snprintf(path, sizeof path, "%s/part%d.bin", argv[3], i);
        FILE *f = fopen(path, "wb");
        if (!f || fwrite(p.part[i], 1, p.len[i], f) != p.len[i]) return 3;
        fclose(f);
    }
    // oa_bgx_replay and its siblings call free(p.buf). Try exactly that in a child and report.
    fflush(stdout);
    pid_t pid = fork();
    if (pid == 0) {
        free(p.buf);
        _exit(0);
    }
    int st = 0;
    waitpid(pid, &st, 0);
    printf("FREE=%s\n", WIFEXITED(st) && WEXITSTATUS(st) == 0 ? "ok" : "crash");
    // Not freed here: the hook's oa_bgx_request sets p.buf to raw + header (an interior pointer into its
    // malloc'd buffer), so free(p.buf) would crash. oa_bgx_replay does call free(p.buf): a hook bug.
    return 0;
}
