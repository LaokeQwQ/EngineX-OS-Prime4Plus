// field_guard.h and its two sites in the official 5.4.0 programs.
//
// aarch64 (5.4.0-az04):  gcc -O2 -Wall -Wextra -Werror tools/ui-mod/test_field_guard.c -ldl -lpthread -lm -o /tmp/t && /tmp/t engine-5.4.0-az04
// armhf (the other two):  arm-linux-gnueabihf-gcc ... && /tmp/t engine-5.4.0-gen1 engine-5.4.0-sclive4
//
// Each Engine is mapped, the hook's patch is applied to it, and the official decoder's entry is called: its prologue runs for real and
// a spy stands where its body begins. A field that is as a program writes it arrives as it is; a damaged grid as the grid it still holds, else as an empty field.
#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"

#include <assert.h>
#include <elf.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

static struct {
    int calls;
    void *self;
    const void *bytes;
    ptrdiff_t size;
} spy;

static void spy_decode(void *self, const struct sc_fg_bytes *bytes) {
    spy.calls++;
    spy.self = self;
    spy.bytes = bytes->ptr;
    spy.size = bytes->size;
}

static void be64(unsigned char *p, uint64_t v) {
    for (int i = 0; i < 8; i++) p[i] = (unsigned char)(v >> (56 - 8 * i));
}

// A beatData of two grids of two markers and the 9 bytes Engine writes behind them.
static size_t beats(unsigned char *p, uint64_t first, uint64_t second) {
    memset(p, 0, 17 + 2 * (8 + 48) + 9);
    p[16] = 1;
    be64(p + 17, first);
    be64(p + 17 + 8 + 48, second);
    return 17 + 2 * (8 + 48) + 9;
}

static void test_counts(void) {
    unsigned char b[256];
    size_t n = beats(b, 2, 2);
    assert(n == 138 && sc_fg_beats_fit(b, (ptrdiff_t)n));
    // Two bytes too many in front of the first count, as found on 2026-12-23: the second count's upper half is not 0.
    unsigned char two[256] = {0};
    memcpy(two, b, 17);
    memcpy(two + 19, b + 17, n - 17);
    two[19 + 8 + 6] = 0x90, two[19 + 8 + 7] = 0xc0;
    assert(!sc_fg_beats_fit(two, (ptrdiff_t)n + 2));
    const uint64_t bad[] = {1000, 1u << 30, (UINT64_C(1) << 32) | 1, UINT64_C(1) << 32, UINT64_MAX, INT64_MAX, UINT64_MAX / 24 + 1, 6};
    for (unsigned i = 0; i < sizeof bad / sizeof *bad; i++) {
        beats(b, 2, bad[i]);
        assert(!sc_fg_beats_fit(b, (ptrdiff_t)n));
        beats(b, bad[i], 2);
        assert(!sc_fg_beats_fit(b, (ptrdiff_t)n));
    }
    // Every count that a program writes: inside the field. Cut behind the grids too: what is left of the trailer is Engine's business.
    beats(b, 0, 0);
    assert(sc_fg_beats_fit(b, 33) && sc_fg_beats_fit(b, 17) && sc_fg_beats_fit(b, 0) && sc_fg_beats_fit(b, 24));
    beats(b, 2, 2);
    assert(sc_fg_beats_fit(b, (ptrdiff_t)n - 7) && sc_fg_beats_fit(b, 129));
    assert(!sc_fg_beats_fit(b, 128) && !sc_fg_beats_fit(b, 25 + 30)); // cut inside a grid
    // No field ever lets a grid read past its end, whatever its bytes are.
    uint64_t seed = 1;
    for (int round = 0; round < 200000; round++) {
        for (unsigned i = 0; i < sizeof b; i++) seed = seed * 6364136223846793005u + 1442695040888963407u, b[i] = (unsigned char)(seed >> 56);
        const ptrdiff_t size = (ptrdiff_t)(seed % sizeof b);
        for (int i = 17; i < 23; i++) b[i] = 0;
        if (!sc_fg_beats_fit(b, size) || size < 25) continue;
        const uint64_t first = sc_fg_be64(b + 17);
        assert(first <= (uint64_t)(size - 25) / 24);
        if (size - 25 - (ptrdiff_t)first * 24 >= 8) assert(sc_fg_be64(b + 25 + first * 24) <= (uint64_t)(size - 33) / 24 - first);
    }

    unsigned char o[24 + 3 * 4 + 3] = {0};
    const ptrdiff_t full = sizeof o;
    be64(o, 4);
    be64(o + 8, 4);
    assert(sc_fg_overview_fits(o, full) && sc_fg_overview_fits(o, full - 3) && !sc_fg_overview_fits(o, full - 4) && !sc_fg_overview_fits(o, 16));
    assert(sc_fg_overview_fits(o, 0) && sc_fg_overview_fits(o, 7));
    for (unsigned i = 0; i < sizeof bad / sizeof *bad; i++) {
        be64(o, bad[i]);
        assert(!sc_fg_overview_fits(o, full));
    }
    be64(o, 0);
    assert(sc_fg_overview_fits(o, full) && sc_fg_overview_fits(o, 8));
}

// Markers as a program writes them: a rising place, a rising beat.
static void markers(unsigned char *p, unsigned count, double from) {
    for (unsigned i = 0; i < count; i++) {
        const double at = from + 22050.0 * i;
        const int64_t beat = 4 * (int64_t)i - 4;
        memset(p + 24 * i, 0, 24);
        memcpy(p + 24 * i, &at, 8);
        memcpy(p + 24 * i + 8, &beat, 8);
    }
}

// Engine's own grid at 0, the DJ's at 1000 samples.
static size_t song(unsigned char *p, uint64_t first, uint64_t second) {
    const size_t n = beats(p, first, second);
    markers(p + 25, 2, 0.0);
    markers(p + 25 + 48 + 8, 2, 1000.0);
    memset(p + n - 9, 0x5a, 9);
    return n;
}

// What Engine is given instead: one grid of the field, twice, and the trailer when it is known where it was.
static void kept(const unsigned char *field, size_t n, double from, size_t expect) {
    struct sc_fg_grid g;
    assert(!sc_fg_beats_fit(field, (ptrdiff_t)n));
    if (!expect) {
        assert(!sc_fg_beats_find(field, (ptrdiff_t)n, &g));
        return;
    }
    assert(sc_fg_beats_find(field, (ptrdiff_t)n, &g) && g.count == 2 && sc_fg_beats_size(&g) == expect);
    unsigned char *out = malloc(expect), one[48];
    assert(out);
    sc_fg_beats_write(field, (ptrdiff_t)n, &g, out);
    markers(one, 2, from);
    assert(!memcmp(out, field, 17) && sc_fg_be64(out + 17) == 2 && sc_fg_be64(out + 73) == 2);
    assert(!memcmp(out + 25, one, 48) && !memcmp(out + 81, one, 48) && sc_fg_beats_fit(out, (ptrdiff_t)expect));
    if (expect == 138) assert(out[129] == 0x5a && out[137] == 0x5a);
    free(out);
}

static void test_kept(void) {
    unsigned char b[256], two[256];
    const uint64_t high = UINT64_C(1) << 32;
    size_t n = song(b, 2, high | 2); // the lower half of the DJ's count still is right: nothing is lost
    kept(b, n, 1000.0, 138);
    n = song(b, 2, high | 1); // it is not: Engine's own grid
    kept(b, n, 0.0, 129);
    n = song(b, 2, 1u << 30);
    kept(b, n, 0.0, 129);
    n = song(b, high, 2); // Engine's own count is damaged: the DJ's grid is found from the end
    kept(b, n, 1000.0, 138);
    n = song(b, UINT64_MAX, 2);
    kept(b, n, 1000.0, 138);
    n = song(b, 2, 2); // two bytes too many in front of the first count
    memcpy(two, b, 17);
    memset(two + 17, 0, 2);
    memcpy(two + 19, b + 17, n - 17);
    kept(two, n + 2, 1000.0, 138);
    n = song(b, 2, 2); // cut inside the DJ's grid, and inside Engine's own
    kept(b, 17 + 56 + 8 + 30, 0.0, 129);
    kept(b, 17 + 8 + 30, 0.0, 0);
    n = song(b, high | 7, high | 7); // no count says anything
    kept(b, n, 0.0, 0);
    // Whatever the bytes are, what is found lies inside the field and what is written is a field Engine can read.
    uint64_t seed = 7;
    unsigned found = 0;
    for (int round = 0; round < 200000; round++) {
        n = song(b, 2, 2);
        for (int k = 0; k < 4; k++) {
            seed = seed * 6364136223846793005u + 1442695040888963407u;
            b[17 + (seed >> 40) % (n - 17)] = (unsigned char)(seed >> 56);
        }
        const size_t size = 17 + (seed >> 8) % (n - 16);
        unsigned char *exact = malloc(size);
        assert(exact);
        memcpy(exact, b, size);
        struct sc_fg_grid g;
        if (sc_fg_beats_find(exact, (ptrdiff_t)size, &g)) {
            assert(g.count >= 2 && g.at >= 25 && g.at + 24 * (ptrdiff_t)g.count + g.trailer <= (ptrdiff_t)size);
            unsigned char *out = malloc(sc_fg_beats_size(&g));
            assert(out);
            sc_fg_beats_write(exact, (ptrdiff_t)size, &g, out);
            assert(sc_fg_beats_fit(out, (ptrdiff_t)sc_fg_beats_size(&g)));
            free(out);
            found++;
        }
        free(exact);
    }
    assert(found > 1000);
}

static void write_code(uintptr_t at, const void *code, size_t n, size_t page) {
    uintptr_t from = at & ~(uintptr_t)(page - 1);
    size_t span = (at + n - from + page - 1) & ~(page - 1);
    assert(mprotect((void *)from, span, PROT_READ | PROT_WRITE | PROT_EXEC) == 0);
    memcpy((void *)at, code, n);
    __builtin___clear_cache((char *)at, (char *)at + n);
    assert(mprotect((void *)from, span, PROT_READ | PROT_EXEC) == 0);
}

// Where the decoder's body begins (behind what the trampoline runs): drop its frame and go to the spy.
static void stand_in(uintptr_t fn, int overview, size_t page) {
#if defined(__aarch64__)
    uint32_t code[6] = {overview ? 0x9102c3ffu : 0x910283ffu, // add sp, sp, #0xb0 / #0xa0
                        0xd50323bfu,                          // autiasp
                        0x58000050u, 0xd61f0200u, 0, 0};      // ldr x16, #8; br x16
    const uint64_t to = (uintptr_t)spy_decode;
    memcpy(&code[4], &to, 8);
    write_code(fn + 16, code, sizeof code, page);
#else
    (void)overview;
    const uint32_t code[3] = {0xe28dd024u, 0xe51ff004u, (uint32_t)(uintptr_t)spy_decode}; // add sp, sp, #36; ldr pc, [pc, #-4]
    write_code(fn + 16, code, sizeof code, page);
#endif
}

static void test_engine(const char *path, size_t page) {
    FILE *f = fopen(path, "rb");
    assert(f && !fseek(f, 0, SEEK_END));
    const long size = ftell(f);
    assert(size > 0);
    rewind(f);
    uint8_t *file = malloc((size_t)size);
    assert(file && fread(file, 1, (size_t)size, f) == (size_t)size);
    fclose(f);
    ElfW(Ehdr) *eh = (ElfW(Ehdr) *)file;
    assert(eh->e_ident[EI_CLASS] == (sizeof(void *) == 8 ? ELFCLASS64 : ELFCLASS32));
    ElfW(Phdr) *ph = (ElfW(Phdr) *)(file + eh->e_phoff);
    size_t len = 0;
    for (unsigned i = 0; i < eh->e_phnum; i++)
        if (ph[i].p_type == PT_LOAD && ph[i].p_vaddr + ph[i].p_memsz > len) len = ph[i].p_vaddr + ph[i].p_memsz;
    len = (len + page - 1) & ~(page - 1);
    uint8_t *image = mmap(NULL, len, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(image != MAP_FAILED);
    for (unsigned i = 0; i < eh->e_phnum; i++)
        if (ph[i].p_type == PT_LOAD || ph[i].p_type == PT_NOTE) memcpy(image + ph[i].p_vaddr, file + ph[i].p_offset, ph[i].p_filesz);
    const uintptr_t base = (uintptr_t)image;
    build = NULL;
    uintptr_t found = 0;
    struct dl_phdr_info info = {.dlpi_addr = base, .dlpi_phdr = ph, .dlpi_phnum = eh->e_phnum};
    engine_base(&info, sizeof info, &found);
    assert(found == base && build && build->beat_decode_fn && build->overview_decode_fn);

    const uintptr_t fn[2] = {base + build->beat_decode_fn, base + build->overview_decode_fn};
    uint8_t stock[2][16];
    for (int i = 0; i < 2; i++) memcpy(stock[i], (const void *)fn[i], 16);

    // Switched off, or a program whose bytes are not the ones known: nothing is changed.
    char off[] = "/tmp/field-guard-off-XXXXXX";
    const int fd = mkstemp(off);
    assert(fd >= 0 && write(fd, "field-guard\n", 12) == 12);
    close(fd);
    hf_path = off;
    hf_reload();
    install_field_guard(base, page);
    for (int i = 0; i < 2; i++) assert(!memcmp(stock[i], (const void *)fn[i], 16));
    unlink(off);
    hf_path = "/nonexistent-field-guard-off";
    hf_reload();
    for (int i = 0; i < 2; i++) {
        const uint8_t other = stock[i][12] ^ 1;
        write_code(fn[i] + 12, &other, 1, page);
        install_field_guard(base, page);
        for (int k = 0; k < 2; k++) assert(k == i || !memcmp(stock[k], (const void *)fn[k], 16));
        assert(!memcmp(stock[i], (const void *)fn[i], 12));
        write_code(fn[i], stock[i], 16, page);
    }

    install_field_guard(base, page);
    for (int i = 0; i < 2; i++) assert(memcmp(stock[i], (const void *)fn[i], 16));
    for (int i = 0; i < 2; i++) stand_in(fn[i], i, page);

    unsigned char good[2][256], bad[2][256];
    size_t n[2] = {beats(good[0], 2, 2), 24 + 3 * 4 + 3};
    memset(good[1], 0, n[1]);
    be64(good[1], 4);
    be64(good[1] + 8, 4);
    markers(good[0] + 25, 2, 0.0);
    markers(good[0] + 25 + 48 + 8, 2, 0.0);
    for (int i = 0; i < 2; i++) memcpy(bad[i], good[i], n[i]);
    be64(bad[0] + 17 + 8 + 48, (UINT64_C(1) << 32) | 1);
    be64(bad[1], UINT64_C(1) << 30);
    for (int i = 0; i < 2; i++) {
        void (*decode)(void *, const struct sc_fg_bytes *) = (void (*)(void *, const struct sc_fg_bytes *))fn[i];
        int self = 7;
        const struct sc_fg_bytes whole = {NULL, good[i], (ptrdiff_t)n[i]}, broken = {NULL, bad[i], (ptrdiff_t)n[i]};
        memset(&spy, 0, sizeof spy);
        decode(&self, &whole);
        assert(spy.calls == 1 && spy.self == &self && spy.bytes == good[i] && spy.size == (ptrdiff_t)n[i]);
        decode(&self, &broken);
        assert(spy.calls == 2 && spy.self == &self);
        // The beat grid: the one that is still whole, twice. The overview, and a field with no whole grid: nothing.
        if (i == 0) assert(spy.bytes && spy.bytes != bad[i] && spy.size == 129);
        else assert(!spy.bytes && !spy.size);
        if (i == 0) {
            const struct sc_fg_bytes lost = {NULL, bad[0], 17 + 8 + 30};
            decode(&self, &lost);
            assert(spy.calls == 3 && !spy.bytes && !spy.size);
        }
    }
    printf("%s: both decoders guarded\n", path);
    free(file);
}

int main(int argc, char **argv) {
    test_counts();
    test_kept();
    const size_t page = (size_t)sysconf(_SC_PAGESIZE);
    for (int i = 1; i < argc; i++) test_engine(argv[i], page);
    puts("test_field_guard: PASS");
    return 0;
}
