// Fail-before / pass-after native C regression test for Streaming Stems
// import-only interception across all official 5.4.0 Engine ELFs.
//
// Build & run on an aarch64 Linux host (5.4.0-az04):
//   gcc -O2 -Wall -Wextra -Werror -Ideps tools/ui-mod/test_stems_import_only.c -ldl -lpthread -lm -o /tmp/test_stems_import_only_64
//   /tmp/test_stems_import_only_64 /path/to/engine-5.4.0-az04
//
// Build & run on armhf (5.4.0 gen1 + 5.4.0-sclive4):
//   arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -Ideps tools/ui-mod/test_stems_import_only.c -ldl -lpthread -lm -o /tmp/test_stems_import_only_32
//   /tmp/test_stems_import_only_32 /path/to/engine-5.4.0-gen1 /path/to/engine-5.4.0-sclive4

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"

#include <assert.h>
#include <elf.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

#if defined(__aarch64__)
static uint64_t g_got_x5;
static const uint64_t g_got_canary = 0xdeadbeefcafebabeULL;
#endif

static struct {
    int calls;
    void *self;
    const void *path;
    int deck;
    const void *uri;
    int64_t universal_id;
} g_spy;

static void reset_spy(void) {
    memset(&g_spy, 0, sizeof g_spy);
#if defined(__aarch64__)
    g_got_x5 = 0;
#endif
}

static void spy_load_track_to_deck(void *self, const void *path, int deck,
                                   const void *uri, int64_t universal_id) {
    g_spy.calls++;
    g_spy.self = self;
    g_spy.path = path;
    g_spy.deck = deck;
    g_spy.uri = uri;
    g_spy.universal_id = universal_id;
}

static struct qt6_qstring_view make_qstr(const char *ascii, uint16_t *buf, size_t cap) {
    size_t n = strlen(ascii);
    assert(n < cap);
    for (size_t i = 0; i < n; i++) buf[i] = (uint16_t)(unsigned char)ascii[i];
    buf[n] = 0;
    return (struct qt6_qstring_view){.d = NULL, .ptr = buf, .size = (intptr_t)n};
}

static void write_rx_bytes(void *dst, const void *src, size_t n, size_t page) {
    uintptr_t p = (uintptr_t)dst & ~(uintptr_t)(page - 1);
    size_t span = (((uintptr_t)dst + n) - p + page - 1) & ~(page - 1);
    assert(mprotect((void *)p, span, PROT_READ | PROT_WRITE | PROT_EXEC) == 0);
    memcpy(dst, src, n);
    __builtin___clear_cache((char *)dst, (char *)dst + n);
    assert(mprotect((void *)p, span, PROT_READ | PROT_EXEC) == 0);
}

/* Qt's QObject::setObjectName and objectName, and the screen behind them: it answers a number it knows within the call that sets the name (#536). */
static struct qt6_qstring_view screen_name;  /* the object's name now */
static int screen_keeps, screen_asks, screen_sets;
static uint16_t kept_buf[64], own_buf[64], asked_buf[64];
static void fake_set_name(void *object, const void *name) {
    (void)object;
    const struct qt6_qstring_view *n = name;
    screen_sets++;
    screen_name = *n;
    if (!qstring_says(n, "enginex-load")) return;
    screen_asks++;
    for (intptr_t i = 0; i <= n->size && i < 64; i++) asked_buf[i] = i < n->size ? n->ptr[i] : 0;
    if (screen_keeps) screen_name = make_qstr("enginex-kept=7", kept_buf, 64);
}
static struct qt6_qstring_view fake_get_name(const void *object) {
    (void)object;
    static struct { int count; } characters; /* where Qt counts who uses them */
    struct qt6_qstring_view n = screen_name;
    characters.count = 1000; /* the object's own use, and others */
    n.d = &characters;
    return n;
}
static void *ask_elsewhere(void *entry) {
    static uint16_t buf[64];
    const struct qt6_qstring_view load = make_qstr("enginex-load=7", buf, 64);
    ((load_track_to_deck_fn_t)entry)(entry, &load, 2, &load, 1);
    return NULL;
}
static size_t stub_offset(void) {
#if defined(__aarch64__)
    return 16; /* hook_load_track_to_deck jump overwrites +0..+15, tramp resumes at +16 */
#else
    return 8;  /* hook_load_track_to_deck jump overwrites +0..+7, tramp resumes at +8 */
#endif
}

static size_t stub_size(void) {
#if defined(__aarch64__)
    return 40;
#else
    return 12;
#endif
}

static void install_stub(uintptr_t site, size_t page) {
#if defined(__aarch64__)
    uint32_t stub[10] = {
        0x9102c3ffu, /* add sp, sp, #0xb0 */
        0xd50323bfu, /* autiasp */
        0x58000089u, /* ldr x9, [pc, #16] (&g_got_x5) */
        0xf9000125u, /* str x5, [x9] */
        0x58000090u, /* ldr x16, [pc, #16] (spy_load_track_to_deck) */
        0xd61f0200u, /* br x16 */
        0, 0, 0, 0
    };
    uint64_t got_out = (uint64_t)(uintptr_t)&g_got_x5;
    uint64_t fn_ptr = (uint64_t)(uintptr_t)&spy_load_track_to_deck;
    memcpy(&stub[6], &got_out, 8);
    memcpy(&stub[8], &fn_ptr, 8);
    write_rx_bytes((void *)(site + 16), stub, sizeof stub, page);
#else
    uint32_t stub[3] = {
        0xe28dd024u, /* add sp, sp, #36 */
        0xe51ff004u, /* ldr pc, [pc, #-4] */
        (uint32_t)(uintptr_t)&spy_load_track_to_deck,
    };
    write_rx_bytes((void *)(site + 8), stub, sizeof stub, page);
#endif
}

static void test_binary(const char *path, size_t page) {
    FILE *f = fopen(path, "rb");
    assert(f != NULL);
    assert(fseek(f, 0, SEEK_END) == 0);
    long fsize = ftell(f);
    assert(fsize > 0);
    rewind(f);
    uint8_t *file = malloc((size_t)fsize);
    assert(file != NULL);
    assert(fread(file, 1, (size_t)fsize, f) == (size_t)fsize);
    fclose(f);

    ElfW(Ehdr) *eh = (ElfW(Ehdr) *)file;
    assert(eh->e_ident[EI_CLASS] == (sizeof(void *) == 8 ? ELFCLASS64 : ELFCLASS32));
    ElfW(Phdr) *ph = (ElfW(Phdr) *)(file + eh->e_phoff);
    size_t len = 0;
    for (unsigned i = 0; i < eh->e_phnum; i++) {
        if (ph[i].p_type == PT_LOAD && ph[i].p_vaddr + ph[i].p_memsz > len)
            len = ph[i].p_vaddr + ph[i].p_memsz;
    }
    len = (len + page - 1) & ~(page - 1);
    uint8_t *image = mmap(NULL, len, PROT_READ | PROT_WRITE | PROT_EXEC,
                          MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(image != MAP_FAILED);
    for (unsigned i = 0; i < eh->e_phnum; i++) {
        if (ph[i].p_type == PT_LOAD || ph[i].p_type == PT_NOTE)
            memcpy(image + ph[i].p_vaddr, file + ph[i].p_offset, ph[i].p_filesz);
    }

    uintptr_t base = (uintptr_t)image;
    build = NULL;
    load_track_to_deck_original = NULL;
    uintptr_t found = 0;
    struct dl_phdr_info info = {
        .dlpi_addr = base, .dlpi_phdr = ph, .dlpi_phnum = eh->e_phnum
    };
    engine_base(&info, sizeof info, &found);
    assert(found == base && build != NULL);
    assert(build->load_track_to_deck_fn != 0);

    uintptr_t site = base + build->load_track_to_deck_fn;
#if defined(__aarch64__)
    const uint32_t *insns = (const uint32_t *)site;
    int64_t imm21 = (int64_t)((((insns[2] >> 5) & 0x7ffffu) << 2) | ((insns[2] >> 29) & 3u));
    if (imm21 & (1LL << 20)) imm21 |= ~((1LL << 21) - 1);
    uintptr_t got_addr = (((site + 8) & ~(uintptr_t)0xfffu) + (uintptr_t)(imm21 << 12)) +
                         (uintptr_t)(((insns[3] >> 10) & 0xfffu) * 8u);
    assert(got_addr - base == 0x2f28710u);
    *(uint64_t *)got_addr = g_got_canary;
#endif

    uint8_t saved_prologue[64];
    size_t saved_len = stub_offset() + stub_size();
    assert(saved_len <= sizeof saved_prologue);
    memcpy(saved_prologue, (const void *)site, saved_len);

    uint16_t ubuf[128], pbuf[128];
    struct qt6_qstring_view path_qs = make_qstr("/media/USB/EngineX/stems/track.flac", pbuf, 128);
    struct qt6_qstring_view normal_qs = make_qstr("streaming://TIDAL/Track/42", ubuf, 128);
    uint16_t ibuf[128];
    struct qt6_qstring_view import_qs = make_qstr("enginex-import-only=1", ibuf, 128);
    int dummy_self = 0x1234;
    const int64_t test_id = 0x0123456789abcdefLL;
    load_track_to_deck_fn_t entry = (load_track_to_deck_fn_t)site;

    /* 1. Fail-before: stock binary forwards BOTH normal and import-only URIs onto the deck. */
    install_stub(site, page);
    reset_spy();
    entry(&dummy_self, &path_qs, 1, &normal_qs, test_id);
    assert(g_spy.calls == 1 && g_spy.self == &dummy_self && g_spy.path == &path_qs &&
           g_spy.deck == 1 && g_spy.uri == &normal_qs && g_spy.universal_id == test_id);
#if defined(__aarch64__)
    assert(g_got_x5 == g_got_canary);
#endif

    reset_spy();
    entry(&dummy_self, &path_qs, 1, &import_qs, 99);
    assert(g_spy.calls == 1 && g_spy.deck == 1 && g_spy.universal_id == 99);

    write_rx_bytes((void *)site, saved_prologue, saved_len, page);

    /* 2. Respect HF_GATEWAY disable flag: leave stock bytes & behavior intact. */
    char dis_file[] = "/tmp/stems-imp-disable-XXXXXX";
    int dfd = mkstemp(dis_file);
    assert(dfd >= 0);
    assert(write(dfd, "gateway\n", 8) == 8);
    close(dfd);
    hf_path = dis_file;
    hf_reload();
    apply_engine_edits(base, page);
    assert(memcmp((const void *)site, saved_prologue, 16) == 0);
    install_stub(site, page);
    reset_spy();
    entry(&dummy_self, &path_qs, 1, &import_qs, 7);
    assert(g_spy.calls == 1);
    unlink(dis_file);
    hf_path = "/nonexistent-stems-import-only-disable";
    hf_reload();
    write_rx_bytes((void *)site, saved_prologue, saved_len, page);

    /* 3. Byte-mismatch safety: unexpected byte at +12 prevents patching. */
    uint8_t corrupted = saved_prologue[12] ^ 0x01u;
    write_rx_bytes((void *)(site + 12), &corrupted, 1, page);
    apply_engine_edits(base, page);
    assert(memcmp((const void *)site, saved_prologue, 12) == 0);
    write_rx_bytes((void *)site, saved_prologue, saved_len, page);

    /* 4. Production patch + idempotency across two apply_engine_edits() calls. */
    apply_engine_edits(base, page);
    uint8_t patched_head[16];
    memcpy(patched_head, (const void *)site, sizeof patched_head);
    assert(memcmp(patched_head, saved_prologue, 8) != 0);
    apply_engine_edits(base, page);
    assert(memcmp(patched_head, (const void *)site, sizeof patched_head) == 0);
    install_stub(site, page);

    /* 5. Pass-after: import-only variants MUST be suppressed (0 deck calls). */
    const char *suppressed[] = {
        "enginex-import-only=1",
        "enginex-import-only=42",
        "enginex-import-only",
    };
    for (size_t i = 0; i < sizeof suppressed / sizeof *suppressed; i++) {
        uint16_t sbuf[64];
        struct qt6_qstring_view q = make_qstr(suppressed[i], sbuf, 64);
        reset_spy();
        entry(&dummy_self, &path_qs, 1, &q, (int64_t)(i + 1));
        assert(g_spy.calls == 0);
    }

    /* 6. Legitimate loads (normal streaming, local, short/empty/NULL URIs) MUST pass through. */
    const char *allowed[] = {
        "",
        "enginex-import-onl",
        "xenginex-import-only=1",
        "streaming://TIDAL/Track/42",
        "file:///media/USB/song.flac",
    };
    for (size_t i = 0; i < sizeof allowed / sizeof *allowed; i++) {
        uint16_t abuf[128];
        struct qt6_qstring_view q = make_qstr(allowed[i], abuf, 128);
        reset_spy();
        entry(&dummy_self, &path_qs, 2 + (int)(i & 1), &q, test_id + (int64_t)i);
        assert(g_spy.calls == 1);
        assert(g_spy.self == &dummy_self);
        assert(g_spy.path == &path_qs);
        assert(g_spy.deck == (2 + (int)(i & 1)));
        assert(g_spy.uri == &q);
        assert(g_spy.universal_id == test_id + (int64_t)i);
#if defined(__aarch64__)
        assert(g_got_x5 == g_got_canary);
#endif
    }

    struct qt6_qstring_view empty_null_ptr = {.d = NULL, .ptr = NULL, .size = 0};
    reset_spy();
    entry(&dummy_self, &path_qs, 1, &empty_null_ptr, -1LL);
    assert(g_spy.calls == 1 && g_spy.uri == &empty_null_ptr && g_spy.universal_id == -1LL);

    reset_spy();
    entry(&dummy_self, &path_qs, 4, NULL, 12345LL);
    assert(g_spy.calls == 1 && g_spy.deck == 4 && g_spy.uri == NULL && g_spy.universal_id == 12345LL);

    /* 7. A load of ours is asked about before the deck is touched, and only that one (#536). */
    uint16_t lbuf[64];
    struct qt6_qstring_view load_qs = make_qstr("enginex-load=7", lbuf, 64);
    screen_name = make_qstr("the object's own name", own_buf, 64);
    object_name.set = fake_set_name;
    object_name.get = fake_get_name;
    screen_asks = screen_sets = 0;
    screen_keeps = 1;
    reset_spy();
    entry(&dummy_self, &path_qs, 1, &load_qs, 5);
    assert(g_spy.calls == 0 && screen_asks == 1 && asked_buf[13] == '7' && asked_buf[14] == 0); /* the deck keeps its song */
    assert(screen_name.ptr == own_buf); /* and the object its name */
    screen_keeps = 0;
    entry(&dummy_self, &path_qs, 1, &load_qs, 5);
    assert(g_spy.calls == 1 && g_spy.deck == 1 && g_spy.path == &path_qs && g_spy.universal_id == 5 && screen_asks == 2);
    assert(g_spy.uri != &load_qs && ((const struct qt6_qstring_view *)g_spy.uri)->size == 0 && !((const struct qt6_qstring_view *)g_spy.uri)->ptr); /* a file has no address */
    assert(screen_name.ptr == own_buf);
    screen_keeps = 1; /* a load of the DJ's own, an import: nobody is asked */
    entry(&dummy_self, &path_qs, 1, &normal_qs, 5);
    entry(&dummy_self, &path_qs, 1, &empty_null_ptr, 5);
    assert(g_spy.calls == 3 && screen_asks == 2);
    entry(&dummy_self, &path_qs, 1, &import_qs, 5);
    assert(g_spy.calls == 3 && screen_asks == 2);
    struct qt6_qstring_view almost = make_qstr("enginex-loading", lbuf, 64);
    entry(&dummy_self, &path_qs, 1, &almost, 5);
    assert(g_spy.calls == 4 && g_spy.uri == &almost && screen_asks == 2);
    pthread_t other; /* not the screen's thread: it cannot answer, the load goes on */
    assert(pthread_create(&other, NULL, ask_elsewhere, (void *)entry) == 0 && pthread_join(other, NULL) == 0);
    assert(g_spy.calls == 5 && g_spy.deck == 2 && screen_asks == 2);
    object_name.set = NULL; /* no Qt that we know: the same */
    load_qs = make_qstr("enginex-load=7", lbuf, 64);
    entry(&dummy_self, &path_qs, 1, &load_qs, 5);
    assert(g_spy.calls == 6 && g_spy.uri != &load_qs && screen_asks == 2);

    munmap(image, len);
    free(file);
    printf("PASS %s (%s): stems import-only hook verified, a load of ours is asked about\n", build->name, path);
}

int main(int argc, char **argv) {
    assert(argc >= 2);
    for (size_t i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++)
        assert(engine_builds[i].load_track_to_deck_fn != 0);
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    for (int i = 1; i < argc; i++) test_binary(argv[i], page);
    return 0;
}
