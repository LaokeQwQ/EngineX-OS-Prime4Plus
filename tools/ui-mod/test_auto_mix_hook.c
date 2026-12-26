/* Auto Mix (#578) in the hook: the setting, the file, and the gain on what a deck's render thread reads, with Key Lock (pieces) and without (one frame at a
 * time), on every build in the table.
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror -U_FORTIFY_SOURCE tools/ui-mod/test_auto_mix_hook.c -ldl -lpthread -lm -o /tmp/t && /tmp/t
 *   - without the setting: no file, no patched slot, no change of a single bit, whatever stands in an old file;
 *   - with it: the same as long as nobody asks; then the decks go where they are asked to, each by itself, and the answer stands in the file;
 *   - the echo of Stems FX is faded with its deck, and the gain is not taken twice (32 bit). */
#define ENGINE_UI_HOOK_TEST
#define SC_AM_DIR "/tmp/enginex-test-automix"
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>

#define N 225
static unsigned char sas[4][0x400];
static _Alignas(65536) uintptr_t vtable[65536 / sizeof(uintptr_t)];

static int stock_read(void *self, float *const *ch, uint32_t channels, int64_t at, uint32_t n) {
    (void)self;
    for (uint32_t c = 0; c < channels; c++) for (uint32_t i = 0; i < n; i++) ch[c][i] = sinf((float)(at + i) * (0.01f + 0.003f * (float)c));
    return 1;
}
static uint32_t stock_single(double at, void *self, uint32_t channels, float *out) {
    (void)self;
    for (uint32_t c = 0; c < channels; c++) out[c] = sinf((float)at * (0.01f + 0.003f * (float)c));
    return 1;
}

static float heard[4][2][N], plain[4][2][N];
static int64_t place;
/* What Engine does in a block: its decks are read from its own table. Decks 1 and 3 with Key Lock, 2 and 4 without. */
static uint32_t fake_master(void *h, void *c, int ni, const float *const *in, int no, float *const *out, int frames) {
    (void)h; (void)c; (void)ni; (void)in; (void)out;
    for (unsigned d = 0; d < 4; d++) {
        float *ch[2] = {heard[d][0], heard[d][1]}, *was[2] = {plain[d][0], plain[d][1]};
        const int64_t from = place + 100000 * (int64_t)d;
        stock_read(NULL, was, 2, from, (uint32_t)frames);
        if (d % 2 == 0) assert(((ls_stem_read_fn)vtable[2])(sas[d], ch, 2, from, (uint32_t)frames) == 1);
        else for (int i = 0; i < frames; i++) {
            float two[2];
            assert(((ls_single_fn)vtable[4])((double)(from + i), sas[d], 2, two) == 1);
            heard[d][0][i] = two[0], heard[d][1][i] = two[1];
        }
    }
    place += frames;
    return (uint32_t)no;
}
static void block(void) {
    static float buf[2][N];
    float *out[2] = {buf[0], buf[1]};
    assert(hook_master_output(NULL, NULL, 0, NULL, 2, out, N) == 2);
}
static void settings(const char *text) {
    static char path[] = "/tmp/enginex-test-automix-conf";
    static long stamp = 1700000000;
    FILE *f = fopen(path, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f));
    struct timespec t[2] = {{stamp, 0}, {stamp, 0}};
    stamp += 5;
    assert(!utimensat(AT_FDCWD, path, t, 0));
    four_deck_settings = path;
    lim_poll_once();
}
static uint32_t ask(unsigned d, uint32_t kind, uint32_t ms, uint32_t keep) { /* as pkg/webui/auto_mix.go writes it */
    int fd = open(SC_AM_PATH, O_RDWR);
    assert(fd >= 0);
    struct sc_am_want w;
    const off_t at = (off_t)(d * sizeof w);
    assert(pread(fd, &w, sizeof w, at) == (ssize_t)sizeof w);
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    w.seq |= 1u;
    assert(pwrite(fd, &w.seq, 4, at) == 4);
    w.serial++, w.kind = kind, w.ms = ms, w.keep_ms = keep, w.posted_ns = (uint64_t)t.tv_sec * 1000000000u + (uint64_t)t.tv_nsec;
    assert(pwrite(fd, (char *)&w + 4, sizeof w - 4, at + 4) == (ssize_t)sizeof w - 4);
    w.seq++;
    assert(pwrite(fd, &w.seq, 4, at) == 4);
    close(fd);
    return w.serial;
}
static struct sc_am_told answer(unsigned d) {
    struct sc_am_told t;
    int fd = open(SC_AM_PATH, O_RDONLY);
    assert(fd >= 0 && pread(fd, &t, sizeof t, (off_t)(offsetof(struct sc_am_feed, told) + d * sizeof t)) == (ssize_t)sizeof t);
    close(fd);
    return t;
}
static int same(unsigned d) { return !memcmp(heard[d], plain[d], sizeof heard[d]); }
static float gain(unsigned d) { /* at the end of the block */
    for (int i = N - 1; i >= 0; i--) if (fabsf(plain[d][0][i]) > 0.5f) return heard[d][0][i] / plain[d][0][i];
    return NAN;
}
static float run(unsigned d, unsigned ms) { /* the last gain that could be seen */
    float g = NAN;
    for (unsigned i = 0; i < ms / 5; i++) {
        block();
        if (gain(d) == gain(d)) g = gain(d);
        usleep(5000);
    }
    return g;
}

int main(void) {
    for (unsigned b = 0; b < sizeof engine_builds / sizeof *engine_builds; b++) {
        build = &engine_builds[b];
        if (!build->ls_single_fn || (build->ls_sas_active_src_off > 0x300) || (sizeof(void *) == 8) != !!strstr(build->name, "az04")) continue;
        unlink(SC_AM_PATH);
        rmdir(SC_AM_DIR);
        am_ready = 0, am_feed = NULL;
        memset(am_decks, 0, sizeof am_decks);
        ls_stem_read_original = stock_read, ls_single_original = stock_single;
        vtable[2] = (uintptr_t)hook_ls_stem_read, vtable[4] = (uintptr_t)stock_single;
        ls_single_slot = &vtable[4];
        ls_hooks_installed = 1;
        for (unsigned d = 0; d < 4; d++) ls_hook_decks[d].sas = sas[d];
        dsp_originals[DSP_MASTER] = (void *)fake_master;

        settings("lang=en\nauto_mix=0\nauto_mix_bars=8\nauto_mix=10\n");
        for (int i = 0; i < 20; i++) { block(); for (unsigned d = 0; d < 4; d++) assert(same(d)); }
        assert(!am_ready && access(SC_AM_PATH, F_OK) && vtable[4] == (uintptr_t)stock_single);

        settings("lang=en\nauto_mix=1\n");
        struct stat st;
        assert(am_ready && !stat(SC_AM_PATH, &st) && st.st_size == 192 && vtable[4] == (uintptr_t)hook_ls_single);
        for (int i = 0; i < 20; i++) { block(); for (unsigned d = 0; d < 4; d++) assert(same(d)); }

        for (unsigned d = 0; d < 2; d++) { /* one with Key Lock, one without */
            const uint32_t serial = ask(d, SC_AM_OUT, 300, 60000);
            block();
            assert(answer(d).serial == serial && answer(d).kind == SC_AM_OUT);
            const float half = run(d, 150);
            assert(half > 0.2f && half < 0.95f);
            for (unsigned o = 0; o < 4; o++) assert(o == d || same(o));
            assert(run(d, 300) == 0.0f);
            const uint32_t free_again = ask(d, SC_AM_FREE, 0, 0);
            run(d, 120);
            assert(same(d) && answer(d).serial == free_again && answer(d).kind == SC_AM_FREE);
        }
        settings("lang=en\n"); /* switched off while nothing runs: nothing is touched, and what an old page asks is still heard */
        for (int i = 0; i < 20; i++) { block(); for (unsigned d = 0; d < 4; d++) assert(same(d)); }

#if !defined(__aarch64__)
        /* Stems FX pads on: its own read stands in the table. The gain is there once. */
        assert(!mprotect(vtable, sizeof vtable, PROT_READ | PROT_WRITE)); /* the hook has closed the page behind its slot */
        vtable[2] = (uintptr_t)hook_sfx_read;
        ask(0, SC_AM_OUT, 100000, 0);
        run(0, 250);
        uint32_t bits = answer(0).gain_bits;
        float told;
        memcpy(&told, &bits, sizeof told);
        const float now = run(0, 30);
        assert(told < 1.0f && fabsf(now - told) < 0.005f);
        ask(0, SC_AM_FREE, 0, 0);
        run(0, 120);
        assert(same(0));
#endif
        printf("auto mix in the hook, %s: PASS\n", build->name);
    }
    unlink(SC_AM_PATH);
    rmdir(SC_AM_DIR);
    return 0;
}
