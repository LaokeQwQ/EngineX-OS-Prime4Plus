#include "../legacy_names.h"
// Native armhf on the build host (no qemu):
// arm-linux-gnueabihf-gcc -O2 -o test_mixstream_hook test_mixstream_hook.c -ldl -lpthread
// ./test_mixstream_hook <5.4.0>/usr/Engine/Engine <5.4.0-sclive4>/usr/Engine/Engine
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
static char stems_settings_file[4096];
#define STEMS_SETTINGS_PATH stems_settings_file
#include "engine_ui_hook.c"
#include <assert.h>

#if !defined(__arm__)
#error Run this test as native armhf: it executes the actual A32 config trampoline.
#endif

static uint32_t word(const void *p) { uint32_t v; memcpy(&v, p, sizeof v); return v; }

static void test_mixstream_board_gate(void) {
    // Exactly one model per Engine profile: NH08 on 5.4.0, NH08S and NH10 on 5.4.0-sclive4.
    assert(mixstream_board_for("NH08", "5.4.0"));
    assert(mixstream_board_for("NH08S", "5.4.0-sclive4"));
    assert(mixstream_board_for("NH10", "5.4.0-sclive4"));
    // A swapped model and profile applies nothing.
    assert(!mixstream_board_for("NH08", "5.4.0-sclive4"));
    assert(!mixstream_board_for("NH08S", "5.4.0"));
    assert(!mixstream_board_for("NH10", "5.4.0"));
    // Look-alikes (a prefix test accepted all of these), other cases, trailing text and empty codes.
    static const char *const lookalike[] = {"NH08X", "NH08SX", "NH10X", "NH0", "NH08S1", "NH080", "nh08", "Nh08s", "nh10", "NH08 ", " NH08", "NH08\n", "NH08\r", ""};
    for (size_t i = 0; i < sizeof lookalike / sizeof *lookalike; i++) {
        assert(!mixstream_board_for(lookalike[i], "5.4.0"));
        assert(!mixstream_board_for(lookalike[i], "5.4.0-sclive4"));
    }
    // Every other model, on either 32-bit profile.
    static const char *const other[] = {"JP07", "JP08", "JP13", "JP14", "JP21", "JC11", "JC16", "JP11", "JP20", "JC11S", "JP11S", "JP24", "RMZ2"};
    for (size_t i = 0; i < sizeof other / sizeof *other; i++) {
        assert(!mixstream_board_for(other[i], "5.4.0"));
        assert(!mixstream_board_for(other[i], "5.4.0-sclive4"));
    }
    // An unknown profile (the 64-bit AZ04 table, a typo) and missing arguments apply nothing.
    assert(!mixstream_board_for("NH08", "5.4.0-az04") && !mixstream_board_for("NH08S", "5.4.0-az04") && !mixstream_board_for("NH10", ""));
    assert(!mixstream_board_for(NULL, "5.4.0") && !mixstream_board_for("NH08", NULL));
    puts("MIXSTREAM board gate: exact NH08 + 5.4.0, NH08S / NH10 + 5.4.0-sclive4, look-alikes and swapped profiles refused: PASS");
}

// The same gate through the real product-code reader: the code as a devicetree string (NUL), with a newline, with trailing blanks.
static void test_mixstream_board_file(void) {
    char path[64];
    assert(snprintf(path, sizeof path, "/tmp/mixstream-product-code-%ld", (long)getpid()) > 0);
    const char *saved = product_code_path;
    product_code_path = path;
    const int sclive = !strcmp(build->name, "5.4.0-sclive4");
    // gen1: the 5.4.0 profile (NH08 only); gen2: the 5.4.0-sclive4 profile (NH08S and NH10 only).
    static const struct { const char *text; size_t len; int gen1, gen2; } cases[] = {
        {"NH08", 4, 1, 0}, {"NH08\0", 5, 1, 0}, {"NH08\n", 5, 1, 0}, {"NH08\r\n", 6, 1, 0}, {"NH08  \n", 7, 1, 0},
        {"NH08S", 5, 0, 1}, {"NH08S\0", 6, 0, 1}, {"NH08S\n", 6, 0, 1},
        {"NH10", 4, 0, 1}, {"NH10\0", 5, 0, 1}, {"NH10\n", 5, 0, 1},
        {"NH08X", 5, 0, 0}, {"NH08SX\n", 7, 0, 0}, {"NH10X\0", 6, 0, 0}, {"nh08", 4, 0, 0}, {"NH08S1", 6, 0, 0},
        {"NH08XXXXXXXXXXXXXXXXXXXX", 24, 0, 0},   // longer than the reader's buffer: still a different code
        {"NH08\0X", 6, 1, 0},                     // the reader stops at the first NUL, as a C string does
        {"JP07", 4, 0, 0}, {"JP21", 4, 0, 0}, {"", 0, 0, 0}};
    for (size_t i = 0; i < sizeof cases / sizeof *cases; i++) {
        FILE *f = fopen(path, "wb");
        assert(f && (!cases[i].len || fwrite(cases[i].text, 1, cases[i].len, f) == cases[i].len) && !fclose(f));
        assert(mixstream_board() == (sclive ? cases[i].gen2 : cases[i].gen1));
    }
    assert(unlink(path) == 0);
    assert(!mixstream_board()); // no product-code file: fail closed
    product_code_path = saved;
    printf("%s: product-code file read (NUL, newline, blanks, look-alikes, missing file) through the profile's gate: PASS\n", build->name);
}

static int stock_processor;
static int fake_access(const char *path, int mode) {
    assert(mode == X_OK);
    return !strcmp(path, LEGACY_BUNDLE_BIN_PROCESSOR) ||
           (stock_processor && !strcmp(path, "/usr/local/bin/stems-processor")) ? 0 : -1;
}

static void write_stems_target(const char *target) {
    FILE *f = fopen(stems_settings_file, "w");
    assert(f);
    if (target) assert(fprintf(f, "stems_target=%s\n", target) > 0);
    assert(!fclose(f));
}

static void test_processor_delivery(void) {
    assert(snprintf(stems_settings_file, sizeof stems_settings_file, "/tmp/stems-mixstream-settings-%ld", (long)getpid()) > 0);
    access_cache = (void *)fake_access;
    write_stems_target(NULL);
    stock_processor = 0;
    assert(!strcmp(stems_processor_path("/usr/local/bin/stems-processor"),
                   LEGACY_BUNDLE_BIN_PROCESSOR));
    stock_processor = 1;
    assert(!strcmp(stems_processor_path("/usr/local/bin/stems-processor"), "/usr/local/bin/stems-processor"));
    static const char *const targets[] = {"official", "lan", "auto", "server", "local"};
    for (size_t i = 0; i < sizeof targets / sizeof *targets; i++) {
        write_stems_target(targets[i]);
        if (!strcmp(targets[i], "official"))
            assert(!strcmp(stems_processor_path("/usr/local/bin/stems-processor"), "/usr/local/bin/stems-processor"));
        else
            assert(!strcmp(stems_processor_path("/usr/local/bin/stems-processor"), LEGACY_BUNDLE_BIN_PROCESSOR));
    }
    assert(!strcmp(stems_processor_path("/usr/bin/other"), "/usr/bin/other"));
    access_cache = NULL;
    unlink(stems_settings_file);
    puts("Gen-2 Stems: absent stock processor redirects to executable bundle wrapper; stock retained: PASS");
}

static void test_engine(const char *filename) {
    FILE *f = fopen(filename, "rb"); assert(f);
    assert(!fseek(f, 0, SEEK_END)); long size = ftell(f); assert(size > 0); rewind(f);
    size_t page = (size_t)sysconf(_SC_PAGESIZE), len = ((size_t)size + page - 1) / page * page;
    uchar *image = mmap(NULL, len, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(image != MAP_FAILED && fread(image, 1, (size_t)size, f) == (size_t)size); fclose(f);
    ElfW(Ehdr) *header = (void *)image;
    assert(header->e_machine == EM_ARM && header->e_ident[EI_CLASS] == ELFCLASS32);
    struct dl_phdr_info info = {.dlpi_addr = (uintptr_t)image,
        .dlpi_phdr = (void *)(image + header->e_phoff), .dlpi_phnum = header->e_phnum};
    uintptr_t found = 0;
    engine_base(&info, sizeof info, &found);
    assert(found == (uintptr_t)image && build->config_zoom == 0x55cu);
    uchar *id = memmem(image, (size_t)size, build->id, 20); assert(id);
    *id ^= 1; found = 0; engine_base(&info, sizeof info, &found); assert(!found); *id ^= 1;

    const struct engine_edit *sweep = NULL, *mfx = NULL, *rev = NULL;
    const uint32_t want_mfx = !strcmp(build->name, "5.4.0-sclive4") ? 0xe76364u : 0xe658d8u;
    const uint32_t want_rev = !strcmp(build->name, "5.4.0-sclive4") ? 0xe0e194u : 0xdfe9f0u;
    for (unsigned i = 0; i < build->edit_count; i++) {
        const struct engine_edit *e = &build->edits[i];
        assert(e->offset + e->size <= (size_t)size && edit_state((uintptr_t)image, e) == 1);
        if (e->feature == HF_SWEEP_FX) sweep = e;
        if (e->feature == HF_SWEEP_FX && e->group == EDIT_MIXSTREAM_FX) {
            if (e->offset == want_rev) rev = e;
            else mfx = e;
        }
    }
    assert(sweep && sweep->group == EDIT_STEMS && sweep->size == 4);
    assert(mfx && mfx->offset == want_mfx && mfx->size == 4);
    assert(rev && rev->offset == want_rev && rev->size == 4);
    assert(word(image + sweep->offset - 8) == 0xe5d0312e); // ldrb r3, [r0, #hasNHFx]
    assert(word(image + sweep->offset - 4) == 0xe3530000); // cmp r3, #0
    const uint32_t want_br = !strcmp(build->name, "5.4.0-sclive4") ? 0x0a0003b3u : 0x0a0003bbu;
    assert(word(sweep->expected) == want_br && word(sweep->replacement) == (want_br | 0xe0000000u));
    assert(word(mfx->replacement) == 0xe320f000u);
    assert(word(rev->expected) == 0x0a00000du && word(rev->replacement) == 0xe320f000u);
    assert(word(image + rev->offset - 4) == 0xe3500000u); // cmp r0, #0
    assert(word(image + rev->offset + 4) == 0xe3a00e86u); // mov r0, #2144 (ReverbSweepFx size)
    memcpy(image + sweep->offset, sweep->replacement, 4);
    assert(edit_state((uintptr_t)image, sweep) == 2);
    image[sweep->offset] ^= 1; assert(!edit_state((uintptr_t)image, sweep));
    memcpy(image + sweep->offset, sweep->expected, 4);
    assert(edit_group_stock((uintptr_t)image, EDIT_MIXSTREAM_FX));
    image[rev->offset] ^= 1;
    assert(!edit_group_stock((uintptr_t)image, EDIT_MIXSTREAM_FX));
    image[rev->offset] ^= 1;
    printf("%s: BuildID refusal, stock bytes, SweepFX 0x%x, MixstreamFX 0x%x, FilterReverb 0x%x, mismatch skip: PASS\n",
           build->name, sweep->offset, mfx->offset, rev->offset);
    test_mixstream_board_file();

    prepare_config((uintptr_t)image, page);
    // Return to the test caller after the displaced loads, rather than executing Engine.
    uint32_t ret = 0xe12fff1e; // bx lr
    memcpy(image + build->config_site + 8, &ret, sizeof ret);
    __builtin___clear_cache((char *)image, (char *)image + len);
    void (*configure)(void *) = (void (*)(void *))(uintptr_t)config_jump[1];
    for (unsigned nh = 0; nh <= 1; nh++) {
        for (unsigned seed = 0; seed < 4; seed++) {
            uchar config[0x600], expected[sizeof config];
            for (unsigned i = 0; i < sizeof config; i++) config[i] = (uchar)(i * 31 + seed * 73);
            config[0x12e] = (uchar)nh;
            // Include the important non-NH case where Beat Jump was deliberately disabled.
            config[0xe1] = (uchar)(seed & 1);
            memcpy(expected, config, sizeof config);
            for (unsigned i = 0; i < 5; i++) expected[build->config_field[i]] = i == 4 ? 0 : 1;
            if (!strcmp(build->name, "5.4.0"))
                expected[0x2b8] = 1; // gen1 only: hasStemsProcessorFactoryInstalled
            expected[0x54] = 1; // existing #152
            if (build->bt_send) expected[3] = 1; // Config.audio.hasBluetoothOutput: Engine's own A2DP source
            uint32_t zoom = 30; memcpy(expected + build->config_zoom, &zoom, sizeof zoom);
            if (nh) {
                expected[0x12d] = 0; // NH Touch FX uses the full stock list
                expected[0xe1] = expected[0x19c] = expected[0x19d] = expected[0x4fd] = 1;
            }
            configure(config);
            assert(!memcmp(config, expected, sizeof config));
            assert(config[0x12e] == nh); // Main FX remains NH
            assert(config[0x12d] == (nh ? 0 : expected[0x12d])); // board-only Touch FX limit
            assert(config[0x12a] == expected[0x12a]); // hasDJFx stays untouched
        }
    }
    munmap((void *)(uintptr_t)config_jump[1], page);
    munmap(image, len);
    printf("%s: real A32 config trampoline, NH flags, entire non-NH config byte equality: PASS\n", build->name);
}

int main(int argc, char **argv) {
    assert(argc >= 3);
    test_mixstream_board_gate();
    test_processor_delivery();
    for (int i = 1; i < argc; i++) test_engine(argv[i]);
    return 0;
}
