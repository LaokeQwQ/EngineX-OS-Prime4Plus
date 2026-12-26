/* The start of a second-generation unit (#475): the official Engine waits in our ALSA hook until boot-activate.sh has answered, and makes room at once.
 * The hook's own function runs in a child here, with stand-ins for boot-activate.sh; the real scripts and Engines: gen2-start-sandbox.sh.
 *   gcc -O2 -Wall -Wextra tools/ui-mod/test_gen2_start.c -ldl -lpthread -lm -o t && ./t        (the same with arm-linux-gnueabihf-gcc) */
#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"
#include <assert.h>

static char dir[64], path[128];
static const char *in(const char *name) { snprintf(path, sizeof path, "%s/%s", dir, name); return path; }
static void put(const char *name, const char *text) {
    FILE *f = fopen(in(name), "w");
    assert(f && fputs(text, f) >= 0 && fclose(f) == 0);
}
static struct { int code, signal; unsigned ms; char said[2048]; } seen;
/* "Engine" reads its ALSA files: how that ended, how long it took and what it logged. 42: it went on. */
static void start(const char *activate, const char *limit) {
    unlink(in("enginex-alsa-reexec.once"));
    unlink(in("ended")); unlink(in("asked"));
    put("bundle/boot-activate.sh", activate);
    if (limit) setenv("ENGINEX_START_WAIT_MS", limit, 1); else unsetenv("ENGINEX_START_WAIT_MS");
    int p[2], status;
    assert(pipe(p) == 0);
    const uint64_t t = mono_ms_now();
    const pid_t engine = fork();
    if (!engine) {
        dup2(p[1], 2); close(p[0]); close(p[1]);
        g_hook_initialized = 0; /* no LD_PRELOAD: ALSA has loaded the library */
        void *dst = &dst;
        enginex_alsa_boot_hook(NULL, NULL, &dst, NULL);
        _exit(dst ? 43 : 42);
    }
    close(p[1]);
    assert(waitpid(engine, &status, 0) == engine);
    seen.ms = (unsigned)(mono_ms_now() - t);
    seen.code = WIFEXITED(status) ? WEXITSTATUS(status) : -1;
    seen.signal = WIFSIGNALED(status) ? WTERMSIG(status) : 0;
    memset(seen.said, 0, sizeof seen.said);
    for (ssize_t n, at = 0; at < (ssize_t)sizeof seen.said - 1 && (n = read(p[0], seen.said + at, sizeof seen.said - 1 - (size_t)at)) > 0; at += n) {}
    close(p[0]);
}
#define ANSWER(word) "echo " word " > \"$ENGINEX_RUN_DIR/enginex-start-answer.new\"; mv \"$ENGINEX_RUN_DIR/enginex-start-answer.new\" \"$ENGINEX_RUN_DIR/enginex-start-answer\"\n"
#define SAYS(text) (strstr(seen.said, text) != NULL)

int main(void) {
    snprintf(dir, sizeof dir, "/tmp/gen2-start-%d", (int)getpid());
    assert(mkdir(dir, 0755) == 0 && mkdir(in("bundle"), 0755) == 0);
    setenv("ENGINEX_RUN_DIR", dir, 1);
    setenv("ENGINEX_CUSTOM", dir, 1);

    /* The activation has asked systemd: this Engine is gone at once, by itself, with a code the official script does not take for "power off". */
    start("sleep 0.3\n" ANSWER("restart") "sleep 0.1; : > \"$ENGINEX_RUN_DIR/asked\"\n", NULL);
    assert(seen.code == START_LEAVES && seen.code != 0 && seen.code != 7 && seen.code < 128);
    assert(access(in("asked"), F_OK) == 0); /* not before systemd has been asked */
    assert(seen.ms >= 400 && seen.ms < 1500 && SAYS("makes room"));

    /* systemd ends everything of engine.service at once, the activation too: the same. */
    start(ANSWER("restart") "kill -TERM $$\nsleep 5\n", NULL);
    assert(seen.code == START_LEAVES && seen.ms < 1500);

    /* The answer is there and the activation hangs on systemd: the official Engine does not wait for ever. */
    start(ANSWER("restart") "sleep 6\n", NULL);
    assert(seen.code == START_LEAVES && seen.ms >= 2000 && seen.ms < 3500);

    /* Safe mode, another Engine: said at the start of the script, and the rest of it runs beside the official Engine. */
    start(ANSWER("stay") "sleep 1; : > \"$ENGINEX_RUN_DIR/ended\"\n", NULL);
    assert(seen.code == 42 && seen.ms < 600 && SAYS("goes on"));
    usleep(1300000);
    assert(access(in("ended"), F_OK) == 0);

    /* An activation that knows no answers, one that fails, one that is not there, and an answer of an earlier start. */
    start("exit 0\n", NULL);
    assert(seen.code == 42 && seen.ms < 600 && SAYS("no answer"));
    start("exit 1\n", NULL);
    assert(seen.code == 42 && SAYS("no answer"));
    put("enginex-start-answer", "restart\n");
    start("sleep 0.2; exit 0\n", NULL);
    assert(seen.code == 42 && SAYS("no answer"));

    /* One that takes too long: Engine goes on, and an answer that comes later does nothing to it here (systemd's SIGTERM will). */
    start("sleep 1\n" ANSWER("restart"), "300");
    assert(seen.code == 42 && seen.ms >= 300 && seen.ms < 900 && SAYS("too long"));

    /* The start film (bootvid_hook.h): on while EngineX is on its way; the official Engine goes on only after its picture is back. */
    char mk[192];
    snprintf(mk, sizeof mk, "mkdir -p %s/ui/icons/splash/1280x800 && : > %s/ui/icons/splash/1280x800/start.mp4 && : > %s/fb0", dir, dir, dir);
    assert(system(mk) == 0);
    put("player", "#!/bin/sh\ntrap 'sleep 0.2; echo back > \"$ENGINEX_RUN_DIR/film\"; exit 0' USR1\necho on > \"$ENGINEX_RUN_DIR/film\"\nfor i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do sleep 0.2; done\n");
    assert(chmod(in("player"), 0755) == 0);
    setenv("ENGINEX_START_FILM", "1", 1);
    setenv("ENGINEX_START_FILM_FB", in("fb0"), 1);
    setenv("ENGINEX_START_FILM_SHM", in("shm"), 1);
    setenv("ENGINEX_BOOTVID_BIN", in("player"), 1);
    for (int stays = 0; stays < 2; stays++) {
        unlink(in("film"));
        start(stays ? "sleep 0.5\n" ANSWER("stay") : "sleep 0.5\n" ANSWER("restart"), NULL);
        assert(seen.code == (stays ? 42 : START_LEAVES) && SAYS("our start film"));
        char film[8] = "";
        FILE *f = fopen(in("film"), "r");
        assert(f && fscanf(f, "%7s", film) == 1 && fclose(f) == 0);
        assert(!strcmp(film, stays ? "back" : "on"));
    }
    unsetenv("ENGINEX_START_FILM");

    /* The second time ALSA's files are read, or in our own Engine, nothing is waited for. */
    put("enginex-alsa-reexec.once", "");
    int p = fork(), status;
    if (!p) {
        void *dst = &dst;
        g_hook_initialized = 0;
        const uint64_t t = mono_ms_now();
        _exit(enginex_alsa_boot_hook(NULL, NULL, &dst, NULL) != 0 || dst || mono_ms_now() - t > 100);
    }
    assert(waitpid(p, &status, 0) == p && status == 0);

    char cmd[96];
    snprintf(cmd, sizeof cmd, "rm -rf %s", dir);
    assert(system(cmd) == 0);
    puts("PASS the official Engine waits for the activation and makes room at once, or goes on");
    return 0;
}
