// AArch64 (AZ04: PRIME 4 G2, SYSTEM ONE) checks for engine_ui_hook.c, native on an arm64 host:
//   gcc -O2 -o test_az04_hook test_az04_hook.c -ldl -lpthread && ./test_az04_hook <AZ04 rootfs>/usr/Engine/Engine
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
static char stems_bundle_file[4096], stems_bin_file[4096];
#define STEMS_BUNDLE_PROCESSOR stems_bundle_file
#define STEMS_BUNDLE_BIN_PROCESSOR stems_bin_file
// Never the build host's /data/enginex (BH-GF4-4 looks there first).
static char stems_no_enginex[1];
#define STEMS_ENGINEX_PROCESSOR stems_no_enginex
#define STEMS_ENGINEX_BIN_PROCESSOR stems_no_enginex
static char stems_settings_file[4096];
#define STEMS_SETTINGS_PATH stems_settings_file
#define OA_LOADER_MS 0
#define OA_LOG "/tmp/test-az04-oa.log"
// QtCore as far as the sidebar's Stems rows need it (test_stems_row_az04).
static void *fake_qt_symbol(const char *name);
#define SFR_SYMBOL(name) fake_qt_symbol(name)
#include "engine_ui_hook.c"
#include <assert.h>

static int az04_dns_calls;
static int az04_dns_mock(const char *node, const char *service, const struct addrinfo *hints, struct addrinfo **result) {
    (void)node; (void)service; (void)hints;
    az04_dns_calls++;
    *result = NULL;
    return EAI_AGAIN;
}

static void test_vendor_update_dns_az04(void) {
    void *saved = getaddrinfo_cache;
    getaddrinfo_cache = az04_dns_mock;
    hook_test_engine = 1;
    struct addrinfo *result = NULL;
    assert(getaddrinfo("autoupdate.airmusictech.com", "443", NULL, &result) == EAI_AGAIN);
    assert(az04_dns_calls == 1);
    hook_test_engine = 0;
    getaddrinfo_cache = saved;
    puts("AZ04 vendor update host remains resolvable for the shared PrimeUpdates.xml Stems source: PASS (firmware split remains HOLD)");
}

static void *named_policy_worker(void *arg) {
    const char *name = arg;
    int before = getpriority(PRIO_PROCESS, 0);
    long io_before = syscall(SYS_ioprio_get, 1, 0);
    assert(!pthread_setname_np(pthread_self(), name));
    int kind = thread_class(name);
    assert(getpriority(PRIO_PROCESS, 0) == (kind == 1 ? before : 10));
    assert(syscall(SYS_ioprio_get, 1, 0) == (kind == 2 ? ((2 << 13) | 7) : io_before));
    cpu_set_t cpus;
    assert(!sched_getaffinity(0, sizeof cpus, &cpus));
    assert(!CPU_ISSET(1, &cpus) && !CPU_ISSET(2, &cpus));
    if (kind == 2) assert(sched_getscheduler(0) == SCHED_OTHER);
    return NULL;
}

static void test_thread_policy(void) {
    const char *jobs[] = {"J:I:Takingfreez", "J:N:Searching o", "J:I:Collecting", "Taking freeze", "Collecting anal", "Freeze Checker "};
    for (size_t i = 0; i < sizeof jobs / sizeof *jobs; i++) assert(thread_class(jobs[i]) == 0);
    assert(thread_class("Freeze Checker ") == 0);
    assert(thread_class("Analysis Queue ") == 2);
    assert(thread_class("OfflineAnalyzer") == 2);
    assert(thread_class("QQuickPixmapRea") == 1);
    assert(thread_class("FileInfoThread") == 3);
    assert(thread_class("AudioOut") == 0);
    assert(thread_class("AudioRenderer2") == 0);
    assert(thread_class("AudioWatcher") == 0);
    // Exercise the naming guard too: a job must retain CPU, I/O and scheduling policy.
    cpu_set_t before, after;
    assert(!sched_getaffinity(0, sizeof before, &before));
    int policy = sched_getscheduler(0), nice = getpriority(PRIO_PROCESS, 0);
    long io = syscall(SYS_ioprio_get, 1, 0);
    hook_test_engine = 1;
    guard_named_thread(pthread_self(), "J:I:Takingfreez");
    hook_test_engine = 0;
    assert(!sched_getaffinity(0, sizeof after, &after) && CPU_EQUAL(&before, &after));
    assert(sched_getscheduler(0) == policy && getpriority(PRIO_PROCESS, 0) == nice);
    assert(syscall(SYS_ioprio_get, 1, 0) == io);
    const char *workers[] = {"QQuickPixmapRea", "FileInfoThread", "Analysis Queue", "Dropbox"};
    hook_test_engine = 1;
    for (size_t i = 0; i < sizeof workers / sizeof *workers; i++) {
        pthread_t worker;
        assert(!pthread_create(&worker, NULL, named_policy_worker, (void *)workers[i]));
        assert(!pthread_join(worker, NULL));
    }
    hook_test_engine = 0;
    assert(getpriority(PRIO_PROCESS, 0) == nice && syscall(SYS_ioprio_get, 1, 0) == io);
    puts("JobController: transient job names retain scheduling, affinity and I/O priority: PASS");
}

// Qt reads a file at data + a 32-bit offset: the 64-bit hook must place the pack blob there.
static void test_resources(void) {
    char dir[] = "/tmp/hook-qrc-XXXXXX", path[64];
    assert(mkdtemp(dir));
    snprintf(path, sizeof path, "%s/a.qml", dir);
    FILE *f = fopen(path, "w"); assert(f && fputs("Item {}", f) >= 0 && !fclose(f));
    static const uchar names[] = {0, 5, 0, 0, 0, 0, 0, 'a', 0, '.', 0, 'q', 0, 'm', 0, 'l'};
    static const uchar data[] = {0, 0, 0, 4, 's', 't', 'o', 'k'}; // in the image, like Engine's rodata
    for (int round = 0; round < 2; round++) { // the second blob goes after the first
        uchar tree[44] = {0};
        tree[5] = FLAG_DIRECTORY; tree[9] = 1; tree[13] = 1;
        tree[27] = FLAG_COMPRESSED; tree[43] = 1;
        struct walk w = {.tree = tree, .names = names, .data = data, .node_size = 22};
        snprintf(w.pack, sizeof w.pack, "%s", dir);
        apply(&w, 0, "", 0);
        assert(w.replaced == 1 && !w.failed);
        const uchar *e = tree + 22;
        int32_t offset = (int32_t)be32(e + 10);
        assert(offset > 0); // Qt sign-extends with sxtw on aarch64; offset must be positive
        const uchar *blob = (const uchar *)((intptr_t)data + offset); // as Qt does: signed 32-bit sxtw offset
        assert(be32(blob) == 7 && !memcmp(blob + 4, "Item {}", 7));
        assert(!(be16(e + 4) & (FLAG_COMPRESSED | FLAG_ZSTD)));
        assert(((uint64_t)be32(e + 14) << 32 | be32(e + 18)) == content_stamp((const uchar *)"Item {}", 7));
    }
    unlink(path); rmdir(dir);
    puts("qrc (AArch64): pack blob mapped within positive signed 32-bit offset above data: PASS");
}

// A blob placed where something else is mapped must go after that mapping, not 16 MiB steps on.
static void test_collision(void) {
    size_t page = (size_t)sysconf(_SC_PAGESIZE), len = 64 * page;
    uchar *busy = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(busy != MAP_FAILED);
    assert(skip_mapping((uintptr_t)busy + page, page, page) + page == (uintptr_t)busy + len);
    // a candidate starting inside busy but extending past its end overlaps it too
    assert(skip_mapping((uintptr_t)busy + len - page, 4 * page, page) + page == (uintptr_t)busy + len);
    const uchar *data = busy - 0x20000000; // near_data only does arithmetic on it: first try lands in busy
    uchar *blob = malloc(8); assert(blob);
    memcpy(blob, "\0\0\0\4abcd", 8);
    near_next = 0;
    uchar *p = near_data(blob, data);
    assert(p && p >= busy + len && p < busy + 0x1000000 && !memcmp(p + 4, "abcd", 4));
    munmap(p, page); munmap(busy, len);
    puts("qrc (AArch64): blob placed right after a colliding mapping: PASS");
}

static void decode(const char *image, uint32_t q, uint32_t d, const uchar *tail, size_t n, int key, char *out) {
    uchar b[32];
    memcpy(b, image + q, 16); memcpy(b + 16, image + d, 8); memcpy(b + 24, tail, n);
    for (size_t i = 0; i < 24 + n; i++) out[i] = (char)(b[i] ^ (uchar)(key + i));
    out[24 + n] = 0;
}

static void test_engine(const char *filename) {
    FILE *f = fopen(filename, "rb"); assert(f);
    assert(!fseek(f, 0, SEEK_END)); long size = ftell(f); assert(size > 0);
    rewind(f); char *image = malloc((size_t)size); assert(image);
    assert(fread(image, 1, (size_t)size, f) == (size_t)size); fclose(f);
    ElfW(Ehdr) *header = (void *)image;
    struct dl_phdr_info info = {.dlpi_addr = (uintptr_t)image,
        .dlpi_phdr = (void *)(image + header->e_phoff), .dlpi_phnum = header->e_phnum};
    uintptr_t found = 0;
    engine_base(&info, sizeof info, &found);
    assert(found == (uintptr_t)image && build != NULL);
    assert(!strcmp(build->name, "5.4.0-az04"));
    char *at = memmem(image, (size_t)size, build->id, 20); assert(at);
    *at ^= 1; found = 0;
    engine_base(&info, sizeof info, &found);
    assert(found == 0);
    *at ^= 1;
    const uint32_t base_q = 0x1ed9a90u, base_d = 0x1edaaf8u;
    const uint32_t auth_q = 0x1ed9aa0u, auth_d = 0x1edab00u;
    const uint32_t mov_off = 0x527e00u, aac_off = 0x1e57af8u;
    const int base_key = 0x01, auth_key = 0x49;
    const uchar base_tail = (uchar)('/' ^ (base_key + 24));
    char url[40];
    decode(image, base_q, base_d, &base_tail, 1, base_key, url);
    assert(!strcmp(url, "https://api.tidal.com/v1/"));
    // The literal-pool image VAs equal file offsets: the first LOAD maps offset 0 at 0.
    for (size_t i = 0; i < build->edit_count; i++) {
        const struct engine_edit *e = &build->edits[i];
        assert(e->offset + e->size <= (size_t)size);
        assert(edit_state((uintptr_t)image, e) == 1);
        memcpy(image + e->offset, e->replacement, e->size);
        assert(edit_state((uintptr_t)image, e) == 2);
    }
    decode(image, base_q, base_d, &base_tail, 1, base_key, url);
    assert(!strcmp(url, "http://127.0.0.1:8080/v1/"));
    uint32_t mov; memcpy(&mov, image + mov_off, 4);
    assert((mov & 0xffe0001f) == 0x52800000); // still mov w0, #imm16
    const uchar suffix[2] = {(uchar)(mov >> 5), (uchar)(mov >> 13)};
    decode(image, auth_q, auth_d, suffix, 2, auth_key, url);
    assert(!strcmp(url, "http://127.0.0.1:8080/au//"));
    assert(!memcmp(image + aac_off, "mp3", 4));
    unsigned note_sites = 0; // the crash reporter's notes: the function is left at once, and it is the one that both writers of a note call
    for (size_t i = 0; i < build->edit_count; i++)
        if (build->edits[i].feature == HF_TELEMETRY_BLOCK) {
            const struct engine_edit *e = &build->edits[i];
            uint32_t word;
            memcpy(&word, e->replacement, 4);
            assert(e->group == EDIT_ONE && e->size == 8 && word == 0xd65f03c0u && !memcmp(e->replacement + 4, e->expected + 4, 4)); // ret
            unsigned calls = 0;
            for (uint32_t at = 0x3d0000u; at + 4 <= 0x1f00000u; at += 4) {
                memcpy(&word, image + at, 4);
                calls += word == (0x94000000u | (((e->offset - at) >> 2) & 0x3ffffffu));
            }
            assert(calls == 2);
            note_sites++;
        }
    assert(note_sites == 1);
    image[build->edits[0].offset] ^= 0xff;
    assert(edit_state((uintptr_t)image, &build->edits[0]) == 0);
    free(image);
    printf("AZ04 Engine %s (%s): BuildID, %u edits stock/patched/mismatched, gateway URLs decode: PASS\n",
           filename, build->name, build->edit_count);
}

// install_sqlite_hooks on the real image: mapped page-aligned, the relocated api slots filled in.
static void test_sqlite(const char *filename) {
    FILE *f = fopen(filename, "rb"); assert(f);
    assert(!fseek(f, 0, SEEK_END)); size_t size = (size_t)ftell(f); rewind(f);
    size_t page = (size_t)sysconf(_SC_PAGESIZE), len = (size + page - 1) / page * page;
    uchar *image = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(image != MAP_FAILED && fread(image, 1, size, f) == size); fclose(f);
    uintptr_t base = (uintptr_t)image;
    uint64_t *api = (uint64_t *)(image + build->sqlite_api);
    api[55] = base + build->sqlite_exec; api[70] = base + build->sqlite_open; api[135] = base + build->sqlite_open_v2;
    uchar entry[16]; memcpy(entry, image + build->sqlite_opendb, 16);
    install_sqlite_hooks(base, page);
    uint32_t *at = (uint32_t *)(image + build->sqlite_opendb), *tramp = (uint32_t *)sqlite_open_v2_original;
    uint64_t to; memcpy(&to, &at[2], 8);
    assert(at[0] == 0x58000050 && at[1] == 0xd61f0200 && to == (uintptr_t)tuned_sqlite_open_v2);
    assert(!memcmp(tramp, entry, 16) && tramp[4] == 0x58000050 && tramp[5] == 0xd61f0200);
    memcpy(&to, &tramp[6], 8);
    assert(to == base + build->sqlite_opendb + 16 && sqlite_exec_original == (sqlite_exec_fn)(base + build->sqlite_exec));
    // a changed prologue must be left alone
    mprotect(image, len, PROT_READ | PROT_WRITE);
    memcpy(image + build->sqlite_opendb, entry, 16); image[build->sqlite_opendb] ^= 1;
    sqlite_open_v2_original = NULL;
    install_sqlite_hooks(base, page);
    assert(!sqlite_open_v2_original);
    munmap(image, len);
    puts("AZ04 SQLite open_v2 hook: trampoline + redirect built, changed prologue refused: PASS");
}

static uchar *map_image(const char *filename, size_t *len_out) {
    FILE *f = fopen(filename, "rb"); assert(f);
    assert(!fseek(f, 0, SEEK_END)); size_t size = (size_t)ftell(f); rewind(f);
    size_t page = (size_t)sysconf(_SC_PAGESIZE), len = (size + page - 1) / page * page;
    uchar *image = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(image != MAP_FAILED && fread(image, 1, size, f) == size); fclose(f);
    *len_out = len;
    return image;
}

static uint64_t quad(const void *p) { uint64_t v; memcpy(&v, p, 8); return v; }
static uint32_t get32(const void *p) { uint32_t v; memcpy(&v, p, 4); return v; }

// function_trampoline: every prologue the hook moves, and none it cannot move.
static void test_a64_trampoline(void) {
    static const uint32_t shipped[][4] = {
        {0xd503233f, 0xd10243ff, 0xa9037bfd, 0x9100c3fd}, // SQLite opendb
        {0xd503245f, 0xa9418805, 0xf9401403, 0x9341fc64}, // DSP event
        {0xd503233f, 0xa9ba7bfd, 0x910003fd, 0xa90153f3}, // DSP common, sqlite3LockAndPrepare
        {0xd503233f, 0xa9b87bfd, 0x910003fd, 0xa90153f3}, // DSP flanger
        {0xd503233f, 0xa9bd7bfd, 0x910003fd, 0xa90153f3}, // Color FX value, sqlite3_bind_int64
        {0xd503233f, 0xa9bc7bfd, 0x910003fd, 0xa90153f3}, // Color FX process
        {0xd503233f, 0xa9be7bfd, 0xaa0003e1, 0x910003fd}, // Stems canUse
        {0xd503233f, 0xd10343ff, 0xa9067bfd, 0x910183fd}, // Track Gain
        {0xd503233f, 0xd10203ff, 0xa9037bfd, 0x9100c3fd}, // Bluetooth
        {0xd503233f, 0xa9ba7bfd, 0x52800003, 0x910003fd}, // reset UUID
        {0xd503233f, 0xa9ba7bfd, 0xd282040d, 0x910003fd}, // recorder
        {0xd503233f, 0xa9be7bfd, 0x910003fd, 0xa90153f3}, // the sqlite3_column functions
        {0xd503233f, 0xd10303ff, 0xa9077bfd, 0x9101c3fd}, // ListsModel::setData
        {0xd503233f, 0xa9ba7bfd, 0xf000e002, 0xf9438842}, // the TIDAL row decoder: adrp x2
        {0xd503233f, 0xd105c3ff, 0xd0011204, 0xf9438884}, // DatabaseModelItem: adrp x4
    };
    const size_t page = (size_t)sysconf(_SC_PAGESIZE);
    for (size_t i = 0; i < sizeof shipped / sizeof *shipped; i++) {
        const uint32_t *t = function_trampoline((uintptr_t)shipped[i], page);
        assert(t && t[0] == shipped[i][0] && t[1] == shipped[i][1]);
        if (i < 13) assert(!memcmp(t, shipped[i], 16) && t[4] == 0x58000050 && t[5] == 0xd61f0200 && quad(t + 6) == (uintptr_t)shipped[i] + 16);
    }
    static const uint32_t refused[] = {
        0x14000008, 0x94000008, 0x54000800, 0x34000800, 0xb5000800, 0x36000800, 0x37000800, // b, bl, b.eq, cbz, cbnz, tbz, tbnz
        0x10000400, 0x58000800, 0x98000800, 0x1c000800,                                     // adr, ldr, ldrsw and ldr s0 from a literal
        0x90000010, 0xb0000011, 0x91000210, 0xf9400211, 0xaa1003e0, 0xa9bf43f0, 0xd2800011, // x16 and x17
        0xd61f0200, 0xd63f0000, 0xd65f03c0, 0x00000000};                                    // br, blr, ret, not an instruction
    for (size_t i = 0; i < sizeof refused / sizeof *refused; i++)
        for (int at = 0; at < 4; at++) {
            uint32_t code[4] = {0xd503201f, 0xd503201f, 0xd503201f, 0xd503201f};
            code[at] = refused[i];
            assert(!function_trampoline((uintptr_t)code, page));
        }
    // Run: the page an adrp names is the original's, forwards and backwards, from any of the four places.
    uint32_t *fn = mmap(NULL, 3 * page, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(fn != MAP_FAILED);
    fn += page / 4 + 5;
    static const uint32_t adrp[] = {0xb0000000, 0xf0ffffe0, 0x90000000}; // x0 = this page + 4096, - 4096, + 0
    static const long offset[] = {4096, -4096, 0};
    for (int k = 0; k < 3; k++)
        for (int at = 0; at < 4; at++) {
            for (int i = 0; i < 4; i++) fn[i] = i == at ? adrp[k] : 0xd503201f;
            fn[4] = 0x91008c00, fn[5] = 0xd65f03c0; // add x0, x0, #0x23; ret
            __builtin___clear_cache((char *)fn, (char *)(fn + 6));
            uintptr_t (*moved)(void) = (uintptr_t (*)(void))function_trampoline((uintptr_t)fn, page);
            const uintptr_t want = ((uintptr_t)fn & ~(uintptr_t)4095) + (uintptr_t)offset[k] + 0x23;
            assert(moved && ((uintptr_t (*)(void))fn)() == want && moved() == want);
        }
    munmap(fn - page / 4 - 5, 3 * page);
    puts("AZ04 trampoline: the shipped prologues move, an adrp keeps its page, branches, literal loads and x16/x17 are refused: PASS");
}


static void select_elf_build(uchar *image) {
    ElfW(Ehdr) *header = (void *)image;
    struct dl_phdr_info info = {.dlpi_addr = (uintptr_t)image,
        .dlpi_phdr = (void *)(image + header->e_phoff), .dlpi_phnum = header->e_phnum};
    uintptr_t found = 0;
    build = NULL;
    engine_base(&info, sizeof info, &found);
    assert(found == (uintptr_t)image && build != NULL);
}

// install_dsp_hooks on the real image: every active site redirected, every stub continues where the
// displaced prologue ends, the PC-relative ones (AutoGate cbz, master adrp) rewritten, a changed prologue refused.
static void test_dsp(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    uchar *image = map_image(filename, &len);
    uintptr_t base = (uintptr_t)image;
    select_elf_build(image);
    const uint32_t want_master = 0xddf900u;
    const uint32_t want_wash = 0x10aa02cu;
    const uint32_t want_ag_zero = 0x10c3108u;
    const uint32_t want_dub_body = 0x1861e8cu;
    const uint32_t want_wash_body = 0x1862280u;
    const uint32_t want_got = 0x2f28710u;
    assert(DSP_HOOK_COUNT == 21 && dsp_hooks[DSP_MASTER].offset == want_master && dsp_hooks[DSP_WASH].offset == want_wash);
    uchar *stock = malloc(len); assert(stock);
    memcpy(stock, image, len);
    // a changed prologue in any one site refuses the whole group and patches nothing
    for (unsigned i = 0; i < DSP_HOOK_COUNT; i++) {
        if (!dsp_site_active(i)) continue;
        image[dsp_hooks[i].offset + 4] ^= 1;
        int refused = !install_dsp_hooks(base, page);
        image[dsp_hooks[i].offset + 4] ^= 1;
        assert(refused && !memcmp(image, stock, len));
    }
    assert(install_dsp_hooks(base, page));
    unsigned active = 0;
    for (unsigned i = 0; i < DSP_HOOK_COUNT; i++) {
        const uint32_t *at = (const uint32_t *)(image + dsp_hooks[i].offset);
        assert(dsp_site_active(i));
        active++;
        assert(at[0] == 0x58000050 && at[1] == 0xd61f0200 && quad(&at[2]) == (uint64_t)(uintptr_t)dsp_hooks[i].hook);
        const uint32_t *orig = dsp_originals[i], *old = (const uint32_t *)(stock + dsp_hooks[i].offset);
        uint64_t back = base + dsp_hooks[i].offset + 16;
        if (i == DSP_AUTOGATE) { // mov x2,x1; cbnz x3,+12; ldr x16,zero; br x16; ldp x7,x6,[x1]; ldr x16,back; br x16
            assert(orig[0] == old[1] && orig[1] == 0xb5000063 && orig[4] == old[3] && orig[3] == 0xd61f0200 && orig[6] == 0xd61f0200);
            assert(quad(&orig[8]) == base + want_ag_zero && quad(&orig[10]) == back);
            assert(orig[2] == 0x580000d0 && orig[5] == 0x580000b0 && !(((uintptr_t)&orig[8]) & 7));
        } else if (i == DSP_DUB_ECHO || i == DSP_WASH) { // mov x2,x1; add x0,x0,#imm; ldr x16; br x16; the shared body
            assert(orig[0] == old[1] && orig[1] == old[2] && orig[2] == 0x58000050 && orig[3] == 0xd61f0200);
            assert(quad(&orig[4]) == base + (i == DSP_DUB_ECHO ? want_dub_body : want_wash_body));
        } else if (i == DSP_MASTER) { // paciasp; sub sp; ldr x7,got; ldr x7,[x7]; ldr x16; br x16; got; back
            assert(orig[0] == old[0] && orig[1] == old[1] && orig[2] == 0x58000087 && orig[3] == 0xf94000e7);
            assert(orig[4] == 0x58000090 && orig[5] == 0xd61f0200 && quad(&orig[6]) == base + want_got && quad(&orig[8]) == back);
        } else {
            assert(!memcmp(orig, old, 16) && orig[4] == 0x58000050 && orig[5] == 0xd61f0200 && quad(&orig[6]) == back);
        }
    }
    assert(active == 21);
    // the GOT slot the master stub loads is the one the stock adrp/ldr pair addressed
    assert(dsp_originals[DSP_MASTER] && quad(&((const uint32_t *)dsp_originals[DSP_MASTER])[6]) == base + want_got);
    // handler owner: x5 = +24, x3 = +40 (this = owner + (adjustment >> 1))
    uint64_t handler[8] = {0}; handler[3] = 0x1000; handler[5] = 6;
    assert(dsp_bound_owner(handler) == (void *)0x1003);
    memset(dsp_originals, 0, sizeof dsp_originals);
    munmap(image, len); free(stock);
    printf("AZ04 DSP hooks (%s): 21 sites redirected, stubs for AutoGate/sweep/master rewritten, changed prologue refused: PASS\n", build->name);
}

static unsigned guard_event_calls;
static void *guard_last_handler;
static const void *guard_last_event;
static void count_dsp_event(void *h, const void *e) {
    guard_event_calls++;
    guard_last_handler = h;
    guard_last_event = e;
}

static void test_dsp_event_guards(void) {
    struct {
        unsigned slot;
        void (*hook)(void *, const void *);
        size_t off64, off32;
        int is_double;
    } cases[] = {
        {DSP_MIX, hook_fx_mix, 0x18, 0x0c, 0},
        {DSP_PARAMETER, hook_fx_parameter, 0x30, 0x20, 0},
        {DSP_NUDGE, hook_playback_nudge, 0x10, 0x08, 1},
        {DSP_TEMPO, hook_playback_tempo, 0x10, 0x08, 1},
        {DSP_JUMP, hook_time_stretch_jump, 0x10, 0x08, 1},
        {DSP_RAMP_TIME, hook_ramp_time, 0x10, 0x08, 1},
        {DSP_MOTOR_RAMP_TIME, hook_motor_ramp_time, 0x10, 0x08, 1},
    };
    unsigned char handler[64] = {0};
    for (size_t i = 0; i < sizeof cases / sizeof *cases; i++) {
        unsigned slot = cases[i].slot;
        dsp_originals[slot] = (void *)count_dsp_event;
        unsigned char ev[64];
        memset(ev, 0, sizeof ev);
        guard_event_calls = 0;

        // NULL event must be dropped.
        cases[i].hook(handler, NULL);
        assert(guard_event_calls == 0);

        // Finite 64-bit value passes even when the old 32-bit offset holds NaN.
        if (cases[i].is_double) {
            double ok = 1.25, bad = (double)NAN;
            memcpy(ev + cases[i].off64, &ok, sizeof ok);
            memcpy(ev + cases[i].off32, &bad, sizeof bad);
        } else {
            float ok = 0.5f, bad = (float)NAN;
            memcpy(ev + cases[i].off64, &ok, sizeof ok);
            memcpy(ev + cases[i].off32, &bad, sizeof bad);
        }
        cases[i].hook(handler, ev);
        assert(guard_event_calls == 1 && guard_last_handler == handler && guard_last_event == ev);

        // NaN, +Inf, -Inf at the 64-bit offset must all be rejected.
        double bad64[] = {(double)NAN, (double)INFINITY, -(double)INFINITY};
        for (size_t b = 0; b < 3; b++) {
            memset(ev, 0, sizeof ev);
            if (cases[i].is_double) {
                memcpy(ev + cases[i].off64, &bad64[b], sizeof bad64[b]);
            } else {
                float f = (float)bad64[b];
                memcpy(ev + cases[i].off64, &f, sizeof f);
            }
            cases[i].hook(handler, ev);
            assert(guard_event_calls == 1);
        }

        // Domain-specific rejections / bounds at 64-bit double offset.
        if (slot == DSP_TEMPO) {
            double vals[] = {0.0, -1.0};
            for (size_t k = 0; k < 2; k++) {
                memcpy(ev + cases[i].off64, &vals[k], sizeof vals[k]);
                cases[i].hook(handler, ev);
                assert(guard_event_calls == 1);
            }
        } else if (slot == DSP_RAMP_TIME || slot == DSP_MOTOR_RAMP_TIME) {
            double neg = -0.1, zero = 0.0;
            memcpy(ev + cases[i].off64, &neg, sizeof neg);
            cases[i].hook(handler, ev);
            assert(guard_event_calls == 1);
            memcpy(ev + cases[i].off64, &zero, sizeof zero);
            cases[i].hook(handler, ev);
            assert(guard_event_calls == 2);
        }
    }
    memset(dsp_originals, 0, sizeof dsp_originals);
    puts("AZ04 DSP event guards: all 7 handlers validate verified 64-bit struct offsets (NaN/Inf/bounds rejected): PASS");
}

// The OfflineAnalyzer .perf replay hook: the build identifier and the entry's prologue.
// install_bt_send on the real image: Engine's A2DP sender (BluetoothSignalSender::audio) goes to hook_bt_send, the
// displaced prologue continues after it, and a changed prologue is left alone.
static void test_bt_send(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    uchar *image = map_image(filename, &len);
    uintptr_t base = (uintptr_t)image;
    select_elf_build(image);
    assert(build->bt_send == 0x10f9b20u);
    uchar entry[16];
    memcpy(entry, image + build->bt_send, 16);
    image[build->bt_send] ^= 1;
    bt_send_orig = NULL;
    install_bt_send(base, page);
    assert(!bt_send_orig && !memcmp(image + build->bt_send + 1, entry + 1, 15));
    image[build->bt_send] ^= 1;
    install_bt_send(base, page);
    const uint32_t *at = (const uint32_t *)(image + build->bt_send), *tramp = (const uint32_t *)bt_send_orig;
    assert(bt_send_orig && at[0] == 0x58000050 && at[1] == 0xd61f0200 && quad(&at[2]) == (uint64_t)(uintptr_t)hook_bt_send);
    assert(!memcmp(tramp, entry, 16) && tramp[4] == 0x58000050 && tramp[5] == 0xd61f0200 && quad(&tramp[6]) == base + build->bt_send + 16);
    bt_send_orig = NULL;
    munmap(image, len);
    printf("AZ04 Bluetooth sender hook (%s): redirect + trampoline built, changed prologue refused: PASS\n", build->name);
}

static void test_offline_analyzer(const char *filename) {
    size_t len;
    uchar *image = map_image(filename, &len);
    ElfW(Ehdr) *hdr = (void *)image;
    struct dl_phdr_info info = {
        .dlpi_addr = (uintptr_t)image,
        .dlpi_phdr = (void *)(image + hdr->e_phoff),
        .dlpi_phnum = hdr->e_phnum,
    };
    struct oa_image_info oa_img = {0};
    oa_main_bias(&info, sizeof info, &oa_img);
    assert(oa_img.has_id && oa_build_id_ok(oa_img.id));
    oa_img.id[0] ^= 1;
    assert(!oa_build_id_ok(oa_img.id));
    oa_img.id[0] ^= 1;
    int matched = 0;
    for (size_t i = 0; i < sizeof oa_builds / sizeof *oa_builds; i++) {
        if (!memcmp(oa_img.id, oa_builds[i].id, 20) &&
            oa_builds[i].process_fn + sizeof oa_builds[i].prefix <= len &&
            !memcmp(image + oa_builds[i].process_fn, oa_builds[i].prefix, sizeof oa_builds[i].prefix)) {
            matched = 1;
            break;
        }
    }
    assert(matched);
    munmap(image, len);
    printf("AZ04 OfflineAnalyzer (%s): GNU Build ID + process() prologue match the .perf replay hook: PASS\n", filename);
}

// Pad LED Brightness: SysEx RGB is scaled after gamma and replayed when the level changes; single-colour NoteOn passes through untouched.
static uchar sent[64][SEQ_EV_SIZE], sent_sx[64][16];
static int nsent;
static pthread_t sent_by[64];
static int fake_direct(void *h, void *ev) {
    (void)h;
    sent_by[nsent] = pthread_self();
    memcpy(sent[nsent], ev, SEQ_EV_SIZE);
    struct sc_seq_ext x; memcpy(&x, (uchar *)ev + 16, sizeof x);
    if (sent[nsent][0] == SEQ_SYSEX) memcpy(sent_sx[nsent], x.ptr, x.len);
    return nsent++;
}
static void test_led(void) {
    uchar msg[15] = {0xF0, 0, 0x02, 0x0B, 0, 0, 0x03, 0, 0x05, 2, 7, 127, 0, 64, 0xF7}, screen[15] = {0xF0, 0, 0x02, 0x0B, 0, 0, 0x7C};
    int ch, idx, rgb;
    assert(led_sysex(msg, 15, &ch, &idx, &rgb) && ch == 2 && idx == 7 && rgb == 11 && !led_sysex(screen, 15, &ch, &idx, &rgb));
    uchar ev[SEQ_EV_SIZE] = {SEQ_SYSEX, 0x04};
    struct sc_seq_ext x = {15, msg};
    memcpy(ev + 16, &x, sizeof x);
    seq_direct_cache = fake_direct;
    hook_test_engine = 1;
    led_pct = 100;
    snd_seq_event_output_direct((void *)1, ev);
    assert(sent_sx[0][11] == 127 && sent_sx[0][13] == 64);
    uchar note[SEQ_EV_SIZE] = {6, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 5, 100};
    snd_seq_event_output_direct((void *)1, note);
    assert(sent[1][18] == 100);
    led_replay(20); // only publishes the level: nothing is sent from the settings thread (BH-O55-4)
    assert(nsent == 2);
    // Engine's next event on that handle first resends only the cached RGB SysEx, dimmed; NoteOn is never cached or altered
    snd_seq_event_output_direct((void *)1, note);
    assert(nsent == 4 && sent_sx[2][11] == 4 && sent_sx[2][12] == 0 && sent_sx[2][13] == 2 && msg[11] == 127);
    assert(sent[3][0] == 6 && sent[3][18] == 100);
    // a dim hot cue (gamma'd 30/10/0) and unselected mode key / dim pad (1/2/0) stay visible (never 0) and keep hue; off (0/0/0) stays 0
    uchar out[16], cue[15] = {0xF0, 0, 0x02, 0x0B, 0, 0, 0x03, 0, 0x05, 0, 0, 30, 10, 0, 0xF7};
    uchar dim_pad[15] = {0xF0, 0, 0x02, 0x0B, 0, 0, 0x03, 0, 0x05, 0, 0, 1, 2, 0, 0xF7};
    uchar off_pad[15] = {0xF0, 0, 0x02, 0x0B, 0, 0, 0x03, 0, 0x05, 0, 0, 0, 0, 0, 0xF7};
    led_scaled_sysex(cue, 15, 11, 20, out);
    assert(out[11] == 2 && out[12] == 1 && out[13] == 0);
    led_scaled_sysex(dim_pad, 15, 11, 20, out);
    assert(out[11] == 1 && out[12] == 1 && out[13] == 0);
    led_scaled_sysex(dim_pad, 15, 11, 80, out);
    assert(out[11] == 1 && out[12] == 1 && out[13] == 0);
    led_scaled_sysex(off_pad, 15, 11, 20, out);
    assert(out[11] == 0 && out[12] == 0 && out[13] == 0);
    led_scaled_sysex(cue, 15, 11, 50, out);
    assert(out[11] == 6 && out[12] == 2);
    // monotonic: no brightness step may be brighter than the one above it, no lit LED drops to 0, and active (m>=4) stays >=2 (above dim=1)
    for (unsigned m = 1; m <= 127; m++) {
        uchar px[15] = {0xF0, 0, 0x02, 0x0B, 0, 0, 0x03, 0, 0x05, 0, 0, (uchar)m, 0, 0, 0xF7};
        unsigned prev = m;
        for (int pct = 100; pct >= 20; pct -= 20) {
            led_scaled_sysex(px, 15, 11, pct, out);
            assert(out[11] >= (m >= 4 ? 2u : 1u) && out[11] <= prev);
            prev = out[11];
        }
    }
    uchar c16[15] = {0xF0, 0, 0x02, 0x0B, 0, 0, 0x03, 0, 0x05, 0, 0, 16, 0, 0, 0xF7};
    led_scaled_sysex(c16, 15, 11, 80, out); assert(out[11] == 12);
    led_scaled_sysex(c16, 15, 11, 60, out); assert(out[11] == 8);
    led_scaled_sysex(c16, 15, 11, 40, out); assert(out[11] == 5);
    led_scaled_sysex(c16, 15, 11, 20, out); assert(out[11] == 2);
    led_scaled_sysex(cue, 15, 11, 100, out);
    assert(out[11] == 30 && out[12] == 10);
    // 3 states (Off / Available-Inactive Dim / Active-On) x 6 brightness levels (100/80/60/50/40/20%):
    // single-colour NoteOn velocities (0, 1, 127) pass through verbatim; RGB SysEx keeps Off < Dim < Active.
    static const int steps[6] = {100, 80, 60, 50, 40, 20};
    static const uchar exp16[6] = {16, 12, 8, 5, 5, 2}, exp127[6] = {127, 64, 28, 12, 12, 4};
    uchar raw_dim1[15] = {0xF0, 0, 0x02, 0x0B, 0, 0, 0x03, 0, 0x05, 0, 0, 1, 1, 1, 0xF7};
    uchar raw_act127[15] = {0xF0, 0, 0x02, 0x0B, 0, 0, 0x03, 0, 0x05, 0, 0, 127, 0, 0, 0xF7};
    for (int i = 0; i < 6; i++) {
        int pct = steps[i];
        led_pct = pct;
        uchar vels[3] = {0, 1, 127}, got[3];
        for (int k = 0; k < 3; k++) {
            note[17] = 19;
            note[18] = vels[k];
            int idx_sent = snd_seq_event_output_direct((void *)1, note);
            got[k] = sent[idx_sent][18];
            assert(got[k] == vels[k]);
        }
        assert(got[0] < got[1] && got[1] < got[2]);
        uchar s_off[16], s_dim1[16], s_dim2[16], s_act16[16], s_act127[16];
        led_scaled_sysex(off_pad, 15, 11, pct, s_off);
        led_scaled_sysex(raw_dim1, 15, 11, pct, s_dim1);
        led_scaled_sysex(dim_pad, 15, 11, pct, s_dim2);
        led_scaled_sysex(c16, 15, 11, pct, s_act16);
        led_scaled_sysex(raw_act127, 15, 11, pct, s_act127);
        assert(s_off[11] == 0 && s_dim1[11] == 1 && s_dim2[12] == (pct == 100 ? 2 : 1));
        assert(s_act16[11] == exp16[i] && s_act127[11] == exp127[i]);
        assert(s_off[11] < s_dim1[11] && s_dim2[12] < s_act16[11] && s_act16[11] < s_act127[11]);
    }
    int before = nsent;
    led_replay(100);
    assert(nsent == before);
    snd_seq_event_output_direct((void *)1, note);
    assert(nsent == before + 2 && sent_sx[before][11] == 127);
    hook_test_engine = 0;
    puts("pad LED brightness: scale after gamma, replay from cache: PASS");
}

// BH-O55-4: a snd_seq_t is not thread-safe. A brightness change on the settings poll thread must never
// write to Engine's sequencer handle; the replay goes out on Engine's thread with its next event.
static void *change_brightness(void *arg) { led_replay(*(int *)arg); return NULL; }
static void test_led_replay_on_engine_thread(void) {
    uchar msg[15] = {0xF0, 0, 0x02, 0x0B, 0, 0, 0x03, 0, 0x05, 1, 9, 127, 127, 127, 0xF7};
    uchar ev[SEQ_EV_SIZE] = {SEQ_SYSEX, 0x04}, note[SEQ_EV_SIZE] = {6};
    struct sc_seq_ext x = {15, msg};
    memcpy(ev + 16, &x, sizeof x);
    seq_direct_cache = fake_direct;
    hook_test_engine = 1;
    nsent = 0;
    snd_seq_event_output_direct((void *)2, ev);
    int pct = 40;
    pthread_t poll;
    assert(!pthread_create(&poll, NULL, change_brightness, &pct) && !pthread_join(poll, NULL));
    assert(nsent == 1); // nothing sent from the poll thread
    snd_seq_event_output_direct((void *)2, note);
    assert(nsent == 3 && sent_sx[1][11] == 12 && sent[2][0] == 6);
    for (int i = 0; i < nsent; i++) assert(pthread_equal(sent_by[i], pthread_self()));
    snd_seq_event_output_direct((void *)2, note); // replayed once per change
    assert(nsent == 4);
    pct = 100;
    assert(!pthread_create(&poll, NULL, change_brightness, &pct) && !pthread_join(poll, NULL));
    hook_test_engine = 0;
    seq_direct_cache = NULL;
    puts("pad LED brightness: a change is replayed on Engine's thread with its next event, never from the poll thread (BH-O55-4): PASS");
}

static int stock_processor;
static int fake_access(const char *path, int mode) {
    if (mode != X_OK) return -1;
    if (stock_processor && (!strcmp(path, "/usr/local/bin/stems-processor") ||
                            !strcmp(path, "/usr/Engine/stems-processor") ||
                            !strcmp(path, "/secure-media/stems-processor/bin/stems-processor") ||
                            !strcmp(path, "/secure-media/stems-child-process/bin/stems-processor")))
        return 0;
    return syscall(SYS_faccessat, AT_FDCWD, path, mode, 0);
}

static void write_stems_target(const char *target) {
    FILE *f = fopen(stems_settings_file, "w");
    assert(f);
    if (target) assert(fprintf(f, "stems_target=%s\n", target) > 0);
    assert(!fclose(f));
}

static void test_stems_processor_fallback(void) {
    char dir[] = "/tmp/stems-fallback-XXXXXX", bin[PATH_MAX];
    assert(mkdtemp(dir));
    assert(snprintf(stems_bundle_file, sizeof stems_bundle_file, "%s/stems-processor", dir) > 0);
    assert(snprintf(bin, sizeof bin, "%s/bin", dir) > 0);
    assert(!mkdir(bin, 0700));
    assert(snprintf(stems_bin_file, sizeof stems_bin_file, "%s/bin/stems-processor", dir) > 0);
    assert(snprintf(stems_settings_file, sizeof stems_settings_file, "%s/settings.conf", dir) > 0);
    const char *stock = "/usr/local/bin/stems-processor";
    assert(raw_access(stock, F_OK) != 0); // Run on the build host, never a deck.
    const char *engine_paths[] = {
        "/usr/local/bin/stems-processor",
        "/usr/Engine/stems-processor",
        "/secure-media/stems-processor/bin/stems-processor",
        "/secure-media/stems-child-process/bin/stems-processor",
    };
    const char *targets[] = {"lan", "auto", "server", "local"};
    struct statx stx;
    struct stat st;

    // 1. Default / official leaves missing stock paths unmodified (including access/statx/stat/open).
    hook_test_engine = 1;
    write_stems_target(NULL);
    assert(!strcmp(stems_processor_path(stock), stock));
    assert(access(stock, X_OK) == -1);
    assert(statx(AT_FDCWD, stock, 0, 0xfffu, &stx) == -1);
    assert(open(stock, O_RDONLY) == -1);
    assert(stat(stock, &st) == -1);

    // 2. Explicit backend (stems_target=lan): verify isolated access/statx/stat/open redirect,
    // non-executable 0644 bundle refusal, both bundle locations, and non-Engine process isolation.
    write_stems_target("lan");
    assert(!strcmp(stems_processor_path(stock), stock));
    assert(statx(AT_FDCWD, stock, 0, 0xfffu, &stx) == -1);
    assert(open(stock, O_RDONLY) == -1);
    assert(stat(stock, &st) == -1);
    const char *bundle_paths[] = {stems_bundle_file, stems_bin_file};
    for (unsigned i = 0; i < sizeof bundle_paths / sizeof *bundle_paths; i++) {
        FILE *f = fopen(bundle_paths[i], "w");
        assert(f && fputs("#!/bin/sh\nexit 0\n", f) >= 0 && !fclose(f));
        assert(!chmod(bundle_paths[i], 0644));
        assert(!strcmp(stems_processor_path(stock), stock));
        assert(statx(AT_FDCWD, stock, 0, 0xfffu, &stx) == -1);
        assert(open(stock, O_RDONLY) == -1);
        assert(stat(stock, &st) == -1);
        assert(!chmod(bundle_paths[i], 0755));
        // Other processes must still see the missing original path.
        hook_test_engine = 0;
        assert(access(stock, X_OK) == -1);
        assert(statx(AT_FDCWD, stock, 0, 0xfffu, &stx) == -1);
        assert(open(stock, O_RDONLY) == -1);
        assert(stat(stock, &st) == -1);
        hook_test_engine = 1;
        assert(!strcmp(stems_processor_path(stock), bundle_paths[i]));
        assert(access(stock, X_OK) == 0);
        memset(&stx, 0, sizeof stx);
        assert(statx(AT_FDCWD, stock, AT_NO_AUTOMOUNT, 0xfffu, &stx) == 0);
        assert(S_ISREG(stx.stx_mode) && stx.stx_size > 0);
        // Engine's Stems launcher checks the processor with std::filesystem::status() (stat).
        memset(&st, 0, sizeof st);
        assert(stat(stock, &st) == 0 && S_ISREG(st.st_mode) && st.st_size > 0);
        int fd = open(stock, O_RDONLY);
        assert(fd >= 0);
        char bytes[2];
        assert(read(fd, bytes, sizeof bytes) == sizeof bytes && !memcmp(bytes, "#!", sizeof bytes));
        assert(!close(fd) && !unlink(bundle_paths[i]));
    }
    assert(!strcmp(stems_processor_path("/bin/sh"), "/bin/sh"));

    // 3. Full AZ04 target matrix across all Engine processor paths (official vs explicit targets).
    FILE *f = fopen(stems_bundle_file, "w");
    assert(f && fputs("#!/bin/sh\nexit 0\n", f) >= 0 && !fclose(f) && !chmod(stems_bundle_file, 0755));
    access_cache = (void *)fake_access;
    stock_processor = 0;
    write_stems_target(NULL);
    for (size_t i = 0; i < sizeof engine_paths / sizeof *engine_paths; i++)
        assert(!strcmp(stems_processor_path(engine_paths[i]), engine_paths[i]));
    write_stems_target("official");
    for (size_t i = 0; i < sizeof engine_paths / sizeof *engine_paths; i++)
        assert(!strcmp(stems_processor_path(engine_paths[i]), engine_paths[i]));
    stock_processor = 1;
    write_stems_target(NULL);
    for (size_t i = 0; i < sizeof engine_paths / sizeof *engine_paths; i++)
        assert(!strcmp(stems_processor_path(engine_paths[i]), engine_paths[i]));
    for (size_t t = 0; t < sizeof targets / sizeof *targets; t++) {
        write_stems_target(targets[t]);
        for (size_t i = 0; i < sizeof engine_paths / sizeof *engine_paths; i++)
            assert(!strcmp(stems_processor_path(engine_paths[i]), stems_bundle_file));
    }
    write_stems_target("bogus");
    for (size_t i = 0; i < sizeof engine_paths / sizeof *engine_paths; i++)
        assert(!strcmp(stems_processor_path(engine_paths[i]), engine_paths[i]));
    access_cache = NULL;
    hook_test_engine = 0;
    assert(!unlink(stems_bundle_file) && !unlink(stems_settings_file) && !rmdir(bin) && !rmdir(dir));
    stems_bundle_file[0] = stems_bin_file[0] = stems_settings_file[0] = 0;
    puts("AZ04 stems-processor: official preserves stock/missing paths; explicit backends pass full access/statx/stat/open & isolation checks: PASS");
}

// #206: the 8 AArch64 sites apply together on the all-in-one AZ04 decks, never on a
// player board code, and none of them on a 1-site mismatch.
static void test_rec_stream(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    size_t first = build->edit_count, count = 0;
    for (size_t i = 0; i < build->edit_count; i++)
        if (build->edits[i].group == EDIT_REC_STREAM) { if (first > i) first = i; count++; }
    assert(count == 8 && first + 8 == build->edit_count && build->edit_count == 29);
    // nop / mov w22,#0 x2 / mov w0,#0 / mov w27,#0 / b <loop tail> / b <menu> / nop
    const uint32_t want[8] = {0xd503201f, 0x52800016, 0x52800016, 0x52800000, 0x5280001b, 0, 0, 0xd503201f};
    const uint32_t target[8] = {0, 0, 0, 0, 0, 0x9db420u, 0x9eabe4u, 0};
    for (size_t k = 0; k < 8; k++) {
        const struct engine_edit *e = &build->edits[first + k];
        uint32_t ins; memcpy(&ins, e->replacement, 4);
        if (want[k]) assert(ins == want[k]);
        else assert((ins >> 26) == 0x05 && e->offset + ((int64_t)((int32_t)(ins << 6) >> 6) << 2) == target[k]);
    }
    char code_path[] = "/tmp/product-code-XXXXXX";
    int cfd = mkstemp(code_path); assert(cfd >= 0); close(cfd);
    const char *saved = product_code_path;
    product_code_path = code_path;
    const struct { const char *board; int corrupt, patched; } cases[] = {
        {"JC20", 0, 1}, {"JP07", 0, 0}, {"JC20", 1, 0}};
    for (size_t c = 0; c < sizeof cases / sizeof *cases; c++) {
        FILE *f = fopen(code_path, "w");
        assert(f && fputs(cases[c].board, f) >= 0 && !fclose(f));
        uchar *image = map_image(filename, &len);
        ElfW(Ehdr) *header = (void *)image;
        struct dl_phdr_info info = {.dlpi_addr = (uintptr_t)image,
            .dlpi_phdr = (void *)(image + header->e_phoff), .dlpi_phnum = header->e_phnum};
        uintptr_t found = 0;
        engine_base(&info, sizeof info, &found);
        assert(found == (uintptr_t)image);
        // The adjacent PlaylistDeck/PlayState read (ldrb w0, [x22, #450]) stays stock.
        uint32_t pdeck; memcpy(&pdeck, image + build->edits[first + 4].offset - 8, 4);
        assert(pdeck == 0x39470ac0);
        if (cases[c].corrupt) image[build->edits[first + 7].offset] ^= 0xff;
        apply_engine_edits((uintptr_t)image, page);
        apply_engine_edits((uintptr_t)image, page); // idempotent
        for (size_t k = 0; k < 8; k++) {
            int st = edit_state((uintptr_t)image, &build->edits[first + k]);
            if (cases[c].corrupt && k == 7) assert(st == 0);
            else assert(st == (cases[c].patched ? 2 : 1));
        }
        munmap(image, len);
    }
    product_code_path = saved;
    unlink(code_path);
    puts("#206 AZ04 recording with streaming tracks: 8 sites stock->patched, untouched on a player code, none on a 1-site mismatch: PASS");
}

// #336 S17: AZ04 InstantDoubleControl::doLoad() defaultValue for QJsonValue::toInt(int) and
// InstantDoubleControl::doPositionSync() zero/negative guard (0xdb8c14..0xdb8c20).
// Stock mov w1, #0 yields 0 on empty/missing remote TrackLength JSON and stock tbnz w2, #31
// only skips negative values, so both missing JSON and peer IntegerTranslator default "value": 0
// fall through into a false StreamingQualityMismatch.
static int eval_az04_toint_default(const uchar *image, uint32_t off, size_t page) {
    uint32_t ins;
    memcpy(&ins, image + off, 4);
    uint32_t code[] = {ins, 0x2a0103e0u, 0xd65f03c0u}; // mov w1, #0/-1; mov w0, w1; ret
    int (*fn)(void) = rx_code(code, sizeof code, page);
    int rc = fn();
    assert(!munmap((void *)fn, page));
    return rc;
}

static int eval_az04_sync_guard(const uchar *image, uint32_t sync_off, size_t page, int32_t remote_len, int64_t local_len) {
    uint32_t guard[3];
    memcpy(guard, image + sync_off, sizeof guard);
    uint32_t ins0 = guard[0];
    // Relocate stock tbnz w2, #31, +0x1a4/+0x1ac to skip_mismatch (+5 insns); patched cmp w2, #0 runs verbatim.
    if ((ins0 & 0xff00001fu) == 0x37000002u) ins0 = (ins0 & ~0x0007ffe0u) | (5u << 5);
    assert((guard[2] & 0xff00001fu) == 0x54000000u); // b.eq
    uint32_t ins2 = (guard[2] & ~0x00ffffe0u) | (3u << 5);
    uint32_t code[] = {
        0x2a0103e2u, // mov w2, w1 (zero-extends w1 -> x2, matching ldr w2, [sp])
        ins0,        // stock: tbnz w2, #31, skip; patched: cmp w2, #0
        guard[1],    // stock: cmp x0, w2, sxtw;   patched: ccmp x0, x2, #4, gt
        ins2,        // b.eq skip
        0x52800020u, // mov w0, #1 (mismatch)
        0xd65f03c0u, // ret
        0x52800000u, // skip: mov w0, #0 (no mismatch)
        0xd65f03c0u, // ret
    };
    int (*fn)(int64_t, int32_t) = rx_code(code, sizeof code, page);
    int rc = fn(local_len, remote_len);
    assert(!munmap((void *)fn, page));
    return rc;
}

static void test_instant_double_track_length(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    uchar *image = map_image(filename, &len);
    select_elf_build(image);
    const uint32_t toint_off = 0xe7a9a4u;
    const uint32_t sync_off = 0xe77008u;

    // Context pins: doLoad() mov x0, x23; mov w1, #0; bl QJsonValue::toInt; str w0, [x19, #424]
    uint32_t ctx[4];
    memcpy(ctx, image + (toint_off - 4u), sizeof ctx);
    assert(ctx[0] == 0xaa1703e0u && ctx[1] == 0x52800001u && (ctx[2] >> 26) == 0x25u && ctx[3] == 0xb901aa60u);
    // doPositionSync(): ldr w2, [sp]; tbnz w2, #31, skip; cmp x0, w2, sxtw; b.eq skip
    uint32_t guard[4];
    memcpy(guard, image + (sync_off - 4u), sizeof guard);
    assert(guard[0] == 0xb94003e2u && guard[1] == 0x37f80d62u &&
           guard[2] == 0xeb22c01fu && guard[3] == 0x54000d20u);

    // Stock executes both bugs: missing JSON yields 0, and remote=0 triggers false mismatch!
    int stock_def = eval_az04_toint_default(image, toint_off, page);
    assert(stock_def == 0 && !(stock_def < 0));
    assert(eval_az04_sync_guard(image, sync_off, page, -1, 240000) == 0);
    assert(eval_az04_sync_guard(image, sync_off, page, 0, 240000) == 1);
    assert(eval_az04_sync_guard(image, sync_off, page, 180000, 240000) == 1);
    assert(eval_az04_sync_guard(image, sync_off, page, 240000, 240000) == 0);

    apply_engine_edits((uintptr_t)image, page);

    // Patched returns -1 on missing JSON, skips <= 0 remote TrackLength, and preserves real mismatches.
    int patched_def = eval_az04_toint_default(image, toint_off, page);
    assert(patched_def == -1 && (patched_def < 0));
    assert(eval_az04_sync_guard(image, sync_off, page, -1, 240000) == 0);
    assert(eval_az04_sync_guard(image, sync_off, page, INT32_MIN, 240000) == 0);
    assert(eval_az04_sync_guard(image, sync_off, page, 0, 240000) == 0);
    assert(eval_az04_sync_guard(image, sync_off, page, 0, (int64_t)0x100000000LL) == 0);
    assert(eval_az04_sync_guard(image, sync_off, page, 180000, 240000) == 1);
    assert(eval_az04_sync_guard(image, sync_off, page, 180000, (int64_t)0x100000000LL + 180000) == 1);
    assert(eval_az04_sync_guard(image, sync_off, page, 240000, 240000) == 0);
    munmap(image, len);

    // Switching instant-double off in hook-disable.conf leaves both sites stock.
    char off_path[] = "/tmp/az04-id-off-XXXXXX";
    int ofd = mkstemp(off_path); assert(ofd >= 0);
    assert(write(ofd, "instant-double\n", 15) == 15);
    close(ofd);
    const char *saved_hf = hf_path;
    hf_path = off_path;
    hf_reload();
    image = map_image(filename, &len);
    apply_engine_edits((uintptr_t)image, page);
    assert(eval_az04_toint_default(image, toint_off, page) == 0);
    assert(eval_az04_sync_guard(image, sync_off, page, 0, 240000) == 1);
    munmap(image, len);
    hf_path = saved_hf;
    hf_reload();
    unlink(off_path);
    printf("#336 S17 AZ04 InstantDouble remote TrackLength (%s): toInt(-1) and <=0 guard verified, executed, and switchable: PASS\n", build->name);
}

// HF_SHADOW_PAUSED_FOLLOW on the real image: WaveFormPositionItem::currentPosition and its
// slot in both vtables, PlanckGUI's metaObject() in its own vtable, and the vector of the
// decks' items where PlanckGUI::waveformPositionItem reads it.
static uint64_t relative_at(const uchar *image, uint64_t address) {
    const Elf64_Ehdr *eh = (const void *)image;
    const Elf64_Shdr *sh = (const void *)(image + eh->e_shoff);
    for (unsigned i = 0; i < eh->e_shnum; i++) {
        if (sh[i].sh_type != SHT_RELA) continue;
        const Elf64_Rela *r = (const void *)(image + sh[i].sh_offset);
        for (size_t n = sh[i].sh_size / sizeof *r; n--; r++)
            if (r->r_offset == address && ELF64_R_TYPE(r->r_info) == R_AARCH64_RELATIVE) return (uint64_t)r->r_addend;
    }
    return 0;
}

static void test_shadow_follow_sites(const char *filename) {
    size_t len;
    uchar *image = map_image(filename, &len);
    select_elf_build(image);
    assert(build->shadow_position_fn && build->shadow_owner_slot && !build->shadow_capture_site);
    assert(!memcmp(image + build->shadow_position_fn, build->shadow_position_prefix, build->shadow_position_prefix_size));
    assert(relative_at(image, build->shadow_vtable_a + build->shadow_vtable_slot) == build->shadow_position_fn);
    assert(relative_at(image, build->shadow_vtable_b + build->shadow_vtable_slot) == build->shadow_position_fn);
    // The owner's slot is the first of the vtable whose type is named PlanckGUI, and holds
    // moc's metaObject(): bti c; ldr x0, [x0, #8]; ldr x1, [x0, #56]; cbz x1.
    assert(relative_at(image, build->shadow_owner_slot) == build->shadow_owner_fn);
    uint64_t type = relative_at(image, build->shadow_owner_slot - 8);
    uint64_t name = type ? relative_at(image, type + 8) : 0;
    assert(name && !strcmp((const char *)image + name, "9PlanckGUI")); // .rodata: file offset = address
    const uint32_t *meta = (const void *)(image + build->shadow_owner_fn);
    assert(meta[0] == 0xd503245f && meta[1] == 0xf9400400 && meta[2] == 0xf9401c01 && meta[3] >> 24 == 0xb4);
    // ldr x2, [x0, #vector]; ldr x0, [x0, #vector + 8]: begin and end, from x0 = PlanckGUI.
    const uint32_t begin = 0xf9400002 | ((build->shadow_array_offset / 8) << 10), end = 0xf9400000 | ((build->shadow_array_offset / 8 + 1) << 10);
    int found = 0;
    const size_t scan_lo = 0xb83000, scan_hi = 0xbb0000;
    for (size_t at = scan_lo; at < scan_hi; at += 4) {
        uint32_t pair[2];
        memcpy(pair, image + at, sizeof pair);
        found += pair[0] == begin && pair[1] == end;
    }
    assert(found == 1);
    munmap(image, len);
    printf("AZ04 paused shadow follow (%s): currentPosition in both vtables, PlanckGUI's metaObject slot, the deck vector: PASS\n", build->name);
}

// A C test has no libstdc++ for the hook to find _Rb_tree_increment in; never walked here.
void *hook_test_rb_increment(void *node) { return node; }

static void test_drive_protect_az04(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    uchar *image = map_image(filename, &len);
    uintptr_t base = (uintptr_t)image;
    select_elf_build(image);
    assert(build->eject_deck_cb == 0x8129b0u);
    assert(build->cached_file_map_mutex == 0x30597b8u);
    assert(build->cached_file_map_header == 0x30597f0u);
    assert(build->cache_factory == 0x1942f44u);
    const uint32_t want_got = 0x2f28710u;

    uchar entry[16], factory[16];
    memcpy(entry, image + build->eject_deck_cb, sizeof entry);
    memcpy(factory, image + build->cache_factory, sizeof factory);
    drive_protect_installed = 0;

    // 1. Corrupt 1 byte in prologue -> install_drive_protect_hook must refuse and leave entry untouched.
    image[build->eject_deck_cb] ^= 1u;
    dp_eject_cb_orig = NULL;
    dp_map_mutex = NULL;
    dp_map_header = NULL;
    dp_rb_increment = NULL;
    install_drive_protect_hook(base, page);
    assert(!dp_eject_cb_orig && !memcmp(image + build->eject_deck_cb + 1, entry + 1, 15));
    assert(!memcmp(image + build->cache_factory, factory, sizeof factory) && !drive_protect_installed);
    image[build->eject_deck_cb] ^= 1u;
    // 1b. A changed cache factory prologue -> nothing installed either.
    image[build->cache_factory + 8] ^= 1u;
    install_drive_protect_hook(base, page);
    assert(!dp_eject_cb_orig && !memcmp(image + build->eject_deck_cb, entry, sizeof entry) && !drive_protect_installed);
    image[build->cache_factory + 8] ^= 1u;

    // 2. Kill-switch drive-protect off -> leaves site completely untouched.
    char off_path[] = "/tmp/az04-dp-off-XXXXXX";
    int ofd = mkstemp(off_path);
    assert(ofd >= 0);
    assert(write(ofd, "drive-protect\n", 14) == 14);
    close(ofd);
    const char *saved_hf = hf_path;
    hf_path = off_path;
    hf_reload();
    install_drive_protect_hook(base, page);
    assert(!dp_eject_cb_orig && !memcmp(image + build->eject_deck_cb, entry, sizeof entry));
    assert(!memcmp(image + build->cache_factory, factory, sizeof factory) && !drive_protect_installed);
    hf_path = saved_hf;
    hf_reload();
    unlink(off_path);

    // 3. Enabled -> redirects eject callback and builds relocated GOT+branch trampoline.
    install_drive_protect_hook(base, page);
    const uint32_t *at = (const uint32_t *)(image + build->eject_deck_cb);
    const uint32_t *tramp = (const uint32_t *)dp_eject_cb_orig;
    const uint32_t *old = (const uint32_t *)entry;
    assert(dp_eject_cb_orig != NULL);
    assert(dp_map_mutex == (pthread_mutex_t *)(base + build->cached_file_map_mutex));
    assert(dp_map_header == (void *)(base + build->cached_file_map_header));
    assert(dp_rb_increment != NULL);
    assert(at[0] == 0x58000050u && at[1] == 0xd61f0200u &&
           quad(&at[2]) == (uint64_t)(uintptr_t)hook_eject_check_track_on_deck);
    assert(tramp[0] == old[0] && tramp[1] == old[1] &&
           tramp[2] == 0x58000083u && tramp[3] == 0xf9400063u &&
           tramp[4] == 0x58000090u && tramp[5] == 0xd61f0200u);
    assert(quad(&tramp[6]) == base + want_got && quad(&tramp[8]) == base + build->eject_deck_cb + 16u);
    // The cache factory jumps to its note thunk, which goes on at entry + 16 with the displaced prologue.
    const uint32_t *fac = (const uint32_t *)(image + build->cache_factory);
    assert(drive_protect_installed && fac[0] == 0x58000050u && fac[1] == 0xd61f0200u);
    const uint32_t *th = (const uint32_t *)(uintptr_t)quad(&fac[2]);
    assert(th[6] == 0x2a0203e0u && !memcmp(&th[15], factory, 16) && quad(&th[22]) == (uint64_t)(uintptr_t)sc_dp_note_cache_mode &&
           quad(&th[24]) == base + build->cache_factory + 16u);
    drive_protect_installed = 0;

    dp_eject_cb_orig = NULL;
    dp_eject_blocker_orig = NULL;
    dp_map_mutex = NULL;
    dp_map_header = NULL;
    dp_rb_increment = NULL;
    munmap(image, len);
    printf("AZ04 Drive Removal Protection (%s): eject callback + relocated GOT trampoline, cache factory note thunk, changed prologue at either & switch-off refused: PASS\n", build->name);
}

// #359: 4-channel Color FX on AZ04 (SweepFxControl::setValue, vtable slot 4, ChannelSweepFx::process).
static void test_cfx(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    uchar *elf = map_image(filename, &len);
    select_elf_build(elf);
    const uint32_t val_rva = 0xf22fc0u;
    const uint32_t slot_rva = 0x2e211c8u;
    const uint32_t proc_rva = 0x10504e0u;
    const uint32_t proc_slot = 0x2e336b8u;
    const uint32_t upd_node_rva = 0xf2b4fcu;
    const uint32_t upd_spare_rva = 0xf2b540u;
    const uint32_t obs_rva = 0xf2330cu;
    const uint32_t typ_rva = 0xf41100u;

    // 1. Verify real AZ04 Engine binary layout, RTTI, relocations, struct offsets, and devirt guards.
    assert(relative_at(elf, slot_rva) == val_rva);
    uint64_t ctrl_ti = relative_at(elf, slot_rva - 0x28u);
    uint64_t ctrl_name = ctrl_ti ? relative_at(elf, ctrl_ti + 8) : 0;
    assert(ctrl_name && !strcmp((const char *)elf + ctrl_name, "14SweepFxControl"));
    assert(relative_at(elf, proc_slot) == proc_rva);
    uint64_t node_ti = relative_at(elf, proc_slot - 0x28u);
    uint64_t node_name = node_ti ? relative_at(elf, node_ti + 8) : 0;
    assert(node_name && !strcmp((const char *)elf + node_name, "14ChannelSweepFx"));
    // SweepFxControl::updateNodes loads primary (+0x60) and spare (+0x68) ChannelSweepFx*.
    const uint32_t *upd_node = (const void *)(elf + upd_node_rva);
    const uint32_t *upd_spare = (const void *)(elf + upd_spare_rva);
    assert(*upd_node == 0xf9403276u && *upd_spare == 0xf9403673u);
    // Value observer and setType guard vtable slot 4 ([x1, #32]) against setValue.
    const uint32_t *obs_guard = (const void *)(elf + obs_rva);
    const uint32_t *typ_guard = (const void *)(elf + typ_rva);
    assert(obs_guard[0] == 0xf9401021u && obs_guard[1] == 0xeb00003fu);
    assert(typ_guard[0] == 0xf9401021u && typ_guard[1] == 0xeb00003fu);

    uchar orig_val[16], orig_proc[16];
    memcpy(orig_val, elf + val_rva, 16);
    memcpy(orig_proc, elf + proc_rva, 16);
    munmap(elf, len);

    // 2. Exercise install_cfx_scope on a runtime-laid-out sparse image (PT_LOAD VMA == offset from base).
    char code_path[] = "/tmp/product-code-cfx-XXXXXX", ready_path[] = "/tmp/cfx-ready-XXXXXX";
    int cfd = mkstemp(code_path), rfd = mkstemp(ready_path);
    assert(cfd >= 0 && rfd >= 0);
    close(cfd); close(rfd);
    unlink(ready_path);
    const char *saved_code = product_code_path, *saved_ready = cfx_ready_path;
    product_code_path = code_path;
    cfx_ready_path = ready_path;

    const size_t img_len = 0x2f00000;
    uchar *img = mmap(NULL, img_len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(img != MAP_FAILED);
    uintptr_t base = (uintptr_t)img;
    memcpy(img + val_rva, orig_val, 16);
    memcpy(img + proc_rva, orig_proc, 16);
    uintptr_t slot_val = base + val_rva;
    memcpy(img + slot_rva, &slot_val, sizeof slot_val);

    // Player board must be skipped, leaving image untouched and no ready marker.
    FILE *f = fopen(code_path, "w");
    assert(f && fputs("JP07\n", f) >= 0 && !fclose(f));
    assert(!install_cfx_scope(base, page, build->name));
    assert(!fopen(ready_path, "r"));

    // All-in-one AZ04 boards (JP24 PRIME 4 G2, RMZ2 SYSTEM ONE): prologue or slot mismatch fails closed.
    f = fopen(code_path, "w");
    assert(f && fputs("JP24\n", f) >= 0 && !fclose(f));
    const uintptr_t sites[2] = {val_rva, proc_rva};
    for (int s = 0; s < 2; s++) {
        img[sites[s]] ^= 1;
        assert(!install_cfx_scope(base, page, build->name));
        img[sites[s]] ^= 1;
        assert(!fopen(ready_path, "r"));
    }
    uintptr_t wrong_slot = base + val_rva + 4;
    memcpy(img + slot_rva, &wrong_slot, sizeof wrong_slot);
    assert(!install_cfx_scope(base, page, build->name));
    assert(!memcmp(img + val_rva, orig_val, 16) && !memcmp(img + proc_rva, orig_proc, 16));
    assert(!fopen(ready_path, "r"));
    memcpy(img + slot_rva, &slot_val, sizeof slot_val);

    // Valid prologues + valid slot 4 install trampolines, redirects, vtable slot 4, and ready marker.
    static const char *const boards[2] = {"JP24\n", "RMZ2\n"};
    for (int b = 0; b < 2; b++) {
        uchar *run = mmap(NULL, img_len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
        assert(run != MAP_FAILED);
        uintptr_t rbase = (uintptr_t)run;
        memcpy(run + val_rva, orig_val, 16);
        memcpy(run + proc_rva, orig_proc, 16);
        uintptr_t rslot = rbase + val_rva;
        memcpy(run + slot_rva, &rslot, sizeof rslot);
        f = fopen(code_path, "w");
        assert(f && fputs(boards[b], f) >= 0 && !fclose(f));
        unlink(ready_path);
        cfx_value_original = cfx_process_original = NULL;
        assert(install_cfx_scope(rbase, page, build->name));
        const uint32_t *vat = (const uint32_t *)(run + val_rva);
        const uint32_t *pat = (const uint32_t *)(run + proc_rva);
        assert(vat[0] == 0x58000050 && vat[1] == 0xd61f0200 && quad(&vat[2]) == (uint64_t)(uintptr_t)hook_cfx_value);
        assert(pat[0] == 0x58000050 && pat[1] == 0xd61f0200 && quad(&pat[2]) == (uint64_t)(uintptr_t)hook_cfx_process);
        uintptr_t patched_slot = 0;
        memcpy(&patched_slot, run + slot_rva, sizeof patched_slot);
        assert(patched_slot == (uintptr_t)hook_cfx_value);
        const uint32_t *vtr = (const uint32_t *)cfx_value_original;
        const uint32_t *ptr = (const uint32_t *)cfx_process_original;
        assert(!memcmp(vtr, orig_val, 16) && vtr[4] == 0x58000050 && vtr[5] == 0xd61f0200 && quad(&vtr[6]) == rbase + val_rva + 16);
        assert(!memcmp(ptr, orig_proc, 16) && ptr[4] == 0x58000050 && ptr[5] == 0xd61f0200 && quad(&ptr[6]) == rbase + proc_rva + 16);
        char buf[32] = "";
        f = fopen(ready_path, "r");
        assert(f && fgets(buf, sizeof buf, f) && !fclose(f));
        assert(!strcmp(buf, "armhf-cfx-v1\n"));
        munmap(run, img_len);
    }

    munmap(img, img_len);
    product_code_path = saved_code;
    cfx_ready_path = saved_ready;
    unlink(code_path);
    unlink(ready_path);
    printf("#359 AZ04 Color FX hook (%s): RTTI/offsets/devirt/slot4, trampolines, redirects, mismatch guards, ready marker: PASS\n", build->name);
}

static void test_track_gain_az04(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    uchar *elf = map_image(filename, &len);
    select_elf_build(elf);
    const struct engine_build *b = build;
    assert(b && b->tg_bl_site == 0xea5ed4u && b->tg_ctor_fn == 0xf0b240u &&
           b->tg_setpos_fn == 0xefe5c0u && b->tg_settarget_fn == 0x18624ecu &&
           b->tg_fader_vtable == 0x2e268e0u);
    assert(relative_at(elf, b->tg_fader_vtable) == b->tg_setpos_fn);
    assert(!memcmp(elf + b->tg_bl_site - 4, b->tg_site_words, sizeof b->tg_site_words));
    assert(!memcmp(elf + b->tg_ctor_fn, b->tg_ctor_prefix16, sizeof b->tg_ctor_prefix16));
    assert(!memcmp(elf + b->tg_setpos_fn, b->tg_setpos_prefix, sizeof b->tg_setpos_prefix));
    assert(!memcmp(elf + b->tg_settarget_fn, b->tg_settarget_prefix, sizeof b->tg_settarget_prefix));
    assert(sc_tg_a64_bl_target(*(const uint32_t *)(elf + b->tg_bl_site), b->tg_bl_site) == b->tg_ctor_fn);
    assert(*(const uint32_t *)(elf + b->tg_bl_site - 4) == 0x52800023u); /* mov w3, #1 */
    munmap(elf, len);

    char code_path[] = "/tmp/product-code-tg-XXXXXX", conf_path[] = "/tmp/settings-tg-XXXXXX",
         applied_path[] = "/tmp/applied-tg-XXXXXX";
    int cfd = mkstemp(code_path), sfd = mkstemp(conf_path), afd = mkstemp(applied_path);
    assert(cfd >= 0 && sfd >= 0 && afd >= 0);
    close(cfd); close(sfd); close(afd);
    unlink(applied_path);
    const char *saved_code = product_code_path, *saved_conf = four_deck_settings;
    product_code_path = code_path;
    four_deck_settings = conf_path;

    const size_t img_len = 0x2f00000;
    uchar *img = mmap(NULL, img_len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(img != MAP_FAILED);
    uintptr_t base = (uintptr_t)img;
    static const char *const boards[2] = {"JP24\n", "RMZ2\n"};
    static const float ceilings[2] = {3.375f, 6.075f};

    /* Track Gain Off -> TG_WAITING, untouched prologue; Track Gain 0 -> TG_INSTALLED with trampoline + redirect. */
    for (int bi = 0; bi < 2; bi++) {
        for (int on = 0; on < 2; on++) {
            mprotect(img, img_len, PROT_READ | PROT_WRITE);
            memcpy(img + b->tg_bl_site - 4, b->tg_site_words, sizeof b->tg_site_words);
            memcpy(img + b->tg_ctor_fn, b->tg_ctor_prefix16, sizeof b->tg_ctor_prefix16);
            memcpy(img + b->tg_setpos_fn, b->tg_setpos_prefix, sizeof b->tg_setpos_prefix);
            memcpy(img + b->tg_settarget_fn, b->tg_settarget_prefix, sizeof b->tg_settarget_prefix);
            uintptr_t slot_val = base + b->tg_setpos_fn;
            memcpy(img + b->tg_fader_vtable, &slot_val, sizeof slot_val);
            FILE *f = fopen(code_path, "w");
            assert(f && fputs(boards[bi], f) >= 0 && !fclose(f));
            f = fopen(conf_path, "w");
            assert(f && fputs(on ? "track_gain=0\n" : "track_gain=off\n", f) >= 0 && !fclose(f));
            memset(&tg, 0, sizeof tg);
            tg_ctor_az04_original = NULL;
            hf_reload();
            int r = install_track_gain(base, page);
            assert(r == (on ? TG_INSTALLED : TG_WAITING));
            if (on) {
                assert(tg.installed && !tg.player_mode && fabsf(tg.ceiling_db - ceilings[bi]) < 1e-4f);
                const uint32_t *cat = (const uint32_t *)(img + b->tg_ctor_fn);
                assert(cat[0] == 0x58000050u && cat[1] == 0xd61f0200u && quad(&cat[2]) == (uint64_t)(uintptr_t)hook_tg_ctor_az04);
                const uint32_t *tr = (const uint32_t *)tg_ctor_az04_original;
                assert(tr && !memcmp(tr, b->tg_ctor_prefix16, 16) && tr[4] == 0x58000050u && tr[5] == 0xd61f0200u &&
                       quad(&tr[6]) == base + b->tg_ctor_fn + 16);
                assert(hf_live_mask == UINT64_C(1) << HF_TRACK_GAIN);
            } else {
                assert(!tg.installed && !memcmp(img + b->tg_ctor_fn, b->tg_ctor_prefix16, 16));
            }
        }
    }
    /* Exercise hook_tg_ctor_az04 kind filtering (1 registers, 5 ignores) and track_gain_poll. */
    memset(tg_fader, 0, sizeof tg_fader);
    tg_ctor_az04_original = NULL;
    char mcc[0x200] = {0}, trim[0xa0] = {0};
    uintptr_t fv = tg.fader_vtable;
    static char fake_f[104];
    memcpy(fake_f, &fv, sizeof fv);
    *(uint32_t *)(mcc + b->tg_mcc_index) = 3;
    *(void **)(trim + b->tg_trim_fader) = fake_f;
    hook_tg_ctor_az04(trim, mcc, NULL, 5u, 0.0f);
    assert(tg_fader[3] == NULL);
    hook_tg_ctor_az04(trim, mcc, NULL, 1u, 0.0f);
    assert(tg_fader[3] == fake_f);
    tg_level = SC_TG_OFF;
    tg_feed = NULL;
    track_gain_poll();

    munmap(img, img_len);
    product_code_path = saved_code;
    four_deck_settings = saved_conf;
    unlink(code_path);
    unlink(conf_path);
    unlink(applied_path);
    printf("AZ04 Track Gain on Load (%s): ELF reloc/prefixes/vtable, JP24 & RMZ2 trampolines, kind filter: PASS\n", b->name);
}

static int az04_ro_orig_val;
static int az04_db_orig_calls;
static volatile void *az04_goc_seen_x0;
static volatile const void *az04_goc_seen_x1;
static volatile void *az04_goc_seen_x8;
static volatile int az04_goc_orig_calls;

static int az04_ro_statvfs(const char *path, struct statvfs *sv) {
    memset(sv, 0, sizeof *sv);
    if (!strcmp(path, "/media/RO_V34") || !strcmp(path, "/media/RO_V34/Engine Library") ||
        !strcmp(path, "/media/RO_NOEL") || !strcmp(path, "/media/HFS_VIEW") ||
        !strcmp(path, "/")) { // "/" is mounted read-only on every deck (stock fstab)
        sv->f_flag = ST_RDONLY;
        return 0;
    }
    if (!strcmp(path, "/media/HFS_VIEW/Engine Library") || !strcmp(path, "/media/RW_STICK") ||
        !strcmp(path, "/media/RW_STICK/Engine Library")) {
        sv->f_flag = 0;
        return 0;
    }
    errno = ENOENT;
    return -1;
}

static int az04_is_ro_orig(void *self, const struct oa_string *path) {
    (void)self; (void)path;
    return az04_ro_orig_val;
}

static int az04_db_is_ro_orig(void *db_self) {
    (void)db_self;
    az04_db_orig_calls++;
    return 0;
}

// Helper receiving (x0, x1, x8) via raw asm trampoline to verify x8 sret preservation.
static void az04_goc_record(void *x0, const void *x1, void **x8) {
    az04_goc_orig_calls++;
    az04_goc_seen_x0 = x0;
    az04_goc_seen_x1 = x1;
    az04_goc_seen_x8 = x8;
    x8[0] = (void *)(uintptr_t)0x1111222233334444ULL;
    x8[1] = (void *)(uintptr_t)0x5555666677778888ULL;
}

__attribute__((noinline, noipa)) static void call_a64_sret_stub(void *stub, void **out_sp, void *self, const void *bf_path) {
    register void *r0 __asm__("x0") = self;
    register const void *r1 __asm__("x1") = bf_path;
    register void **r8 __asm__("x8") = out_sp;
    register void *r9 __asm__("x9") = stub;
    __asm__ volatile(
        "blr %[fn]\n"
        : "+r"(r0), "+r"(r1), "+r"(r8), [fn] "+r"(r9)
        :
        : "x2", "x3", "x4", "x5", "x6", "x7", "x10", "x11", "x12", "x13", "x14", "x15", "x16", "x17", "x30", "memory", "cc"
    );
}

#include "test_no_drive_library.h"

static int no_drive_refused_a64(const char *path) {
    void *out_sp[2] = {NULL, NULL};
    return get_or_create_db_a64_check(out_sp, NULL, &path);
}

static void test_readonly_media_az04(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    uchar *elf = map_image(filename, &len);
    assert(build->is_readonly_fn == 0x180a000u &&
           build->db_is_readonly_fn == 0x1485ba0u &&
           build->get_or_create_db_fn == 0x14ba74cu);
    assert(dp_a64_trampoline((uintptr_t)(elf + build->is_readonly_fn), 0xd10143ffu, 2, page) != NULL);
    assert(dp_a64_trampoline((uintptr_t)(elf + build->db_is_readonly_fn), 0xd10203ffu, 2, page) != NULL);
    assert(dp_a64_trampoline((uintptr_t)(elf + build->get_or_create_db_fn), 0xa9bc7bfdu, 2, page) != NULL);
    uint32_t add_root = 0;
    memcpy(&add_root, elf + build->db_is_readonly_fn + 0x3cu, 4);
    assert(add_root == 0x91022261u); // add x1, x19, #0x88 (m_databaseRootPath)
    munmap(elf, len);

    ro_statvfs_override = az04_ro_statvfs;
    is_readonly_orig = az04_is_ro_orig;
    db_is_readonly_orig = az04_db_is_ro_orig;

    const struct { const char *s; int orig_ro; int want; } cases[] = {
        {"/media/RO_V34", 1, 1},
        {"/media/RO_NOEL", 1, 1},
        {"/media/HFS_VIEW", 1, 0},
        {"/media/RW_STICK", 0, 0},
        {"net://peer/RO_V34", 1, 1},
        {"/media/GONE", 1, 1},
    };
    for (size_t i = 0; i < sizeof cases / sizeof *cases; i++) {
        uint16_t u16[128];
        size_t n = strlen(cases[i].s);
        for (size_t k = 0; k < n; k++) u16[k] = (uint16_t)(unsigned char)cases[i].s[k];
        struct oa_string qs = {NULL, u16, (ssize_t)n};
        az04_ro_orig_val = cases[i].orig_ro;
        assert(is_readonly_hook(NULL, &qs) == cases[i].want);
    }

    char fake_db[0xc0];
    memset(fake_db, 0, sizeof fake_db);
    az04_db_orig_calls = 0;
    const char *p_v34 = "/media/RO_V34/Engine Library";
    memcpy(fake_db + DB_ROOT_PATH_OFF, &p_v34, sizeof p_v34);
    assert(db_is_readonly_hook(fake_db) == 1 && az04_db_orig_calls == 0);
    const char *p_hfs = "/media/HFS_VIEW/Engine Library";
    memcpy(fake_db + DB_ROOT_PATH_OFF, &p_hfs, sizeof p_hfs);
    assert(db_is_readonly_hook(fake_db) == 0 && az04_db_orig_calls == 1);

    // Live execution of get_or_create_db_a64_stub on real AArch64 hardware (x8 sret ABI).
    uint32_t fake_orig_code[6] = {
        0xaa0803e2u, /* mov x2, x8 */
        0x58000070u, /* ldr x16, [pc, #12]: words 4-5 */
        0xd61f0200u, /* br x16 */
        0xd503201fu, /* nop */
        0, 0,
    };
    uint64_t rec_addr = (uintptr_t)az04_goc_record;
    memcpy(&fake_orig_code[4], &rec_addr, 8);
    void *fake_orig = rx_code(fake_orig_code, sizeof fake_orig_code, page);
    void *stub = get_or_create_db_a64_stub(get_or_create_db_a64_check, fake_orig, page);
    assert(stub != NULL);
    void *out_sp[2] = {(void *)1, (void *)2};
    void *sentinel_self = (void *)(uintptr_t)0xabcdef0123456789ULL;
    const char *p_noel = "/media/RO_NOEL/Engine Library";
    az04_goc_orig_calls = 0;
    call_a64_sret_stub(stub, out_sp, sentinel_self, &p_noel);
    assert(out_sp[0] == NULL && out_sp[1] == NULL && az04_goc_orig_calls == 0);

    out_sp[0] = (void *)3; out_sp[1] = (void *)4;
    call_a64_sret_stub(stub, out_sp, sentinel_self, &p_hfs);
    assert(az04_goc_orig_calls == 1 && az04_goc_seen_x0 == sentinel_self &&
           az04_goc_seen_x1 == &p_hfs && az04_goc_seen_x8 == out_sp &&
           out_sp[0] == (void *)(uintptr_t)0x1111222233334444ULL &&
           out_sp[1] == (void *)(uintptr_t)0x5555666677778888ULL);

    // #451: "/" is the root of the deck's own library, which is kept under /data. It is no drive: Engine finds that library itself, or an
    // import of a file under /data (a streamed track's Stems) adds nothing.
    const char *p_root = "/";
    out_sp[0] = out_sp[1] = NULL;
    call_a64_sret_stub(stub, out_sp, sentinel_self, &p_root);
    assert(az04_goc_orig_calls == 2 && az04_goc_seen_x1 == &p_root && out_sp[0] == (void *)(uintptr_t)0x1111222233334444ULL);

    ro_statvfs_override = NULL;
    check_no_drive_library(no_drive_refused_a64);
    is_readonly_orig = NULL;
    db_is_readonly_orig = NULL;
    printf("#477 AZ04 read-only media hooks (%s): trampolines, +0x88 root path, live x8 sret stub, #451 the deck's own library: PASS\n", build->name);
}

static int mock_jp24_ctor_calls, mock_jp24_assign_calls, mock_jp24_dtor_calls;
static char mock_jp24_assigned[32];
static void mock_jp24_str_ctor(void *s, const char *cstr, void *alloc_dummy) {
    (void)alloc_dummy;
    mock_jp24_ctor_calls++;
    memset(s, 0, 32);
    snprintf((char *)s, 32, "%s", cstr ? cstr : "");
}
static void mock_jp24_vec_assign(void *vec, void *first, void *last) {
    mock_jp24_assign_calls++;
    assert((uintptr_t)last - (uintptr_t)first == 32u);
    memcpy(mock_jp24_assigned, first, sizeof mock_jp24_assigned);
    uintptr_t begin = (uintptr_t)mock_jp24_assigned, end = begin + 32u;
    memcpy(vec, &begin, sizeof begin);
    memcpy((unsigned char *)vec + sizeof(uintptr_t), &end, sizeof end);
}
static void mock_jp24_str_dtor(void *s) {
    (void)s;
    mock_jp24_dtor_calls++;
}

static void test_jp24_lc6000_az04(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    uchar *elf = map_image(filename, &len);
    select_elf_build(elf);
    const struct engine_build *b = build;
    assert(b && b->jp24_config_fn == 0x170e830u && b->jp24_str_ctor_fn == 0x5806a0u &&
           b->jp24_vec_assign_fn == 0x1b2c6f0u && b->jp24_str_dtor_fn == 0x5808c0u);
    assert(!memcmp(elf + b->jp24_config_fn, b->jp24_config_prefix20, sizeof b->jp24_config_prefix20));
    assert(!memcmp(elf + b->jp24_str_ctor_fn, b->jp24_str_ctor_prefix16, sizeof b->jp24_str_ctor_prefix16));
    assert(!memcmp(elf + b->jp24_vec_assign_fn, b->jp24_vec_assign_prefix16, sizeof b->jp24_vec_assign_prefix16));
    assert(!memcmp(elf + b->jp24_str_dtor_fn, b->jp24_str_dtor_prefix16, sizeof b->jp24_str_dtor_prefix16));
    munmap(elf, len);

    const size_t img_len = 0x3000000;
    uchar *img = mmap(NULL, img_len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(img != MAP_FAILED);
    uintptr_t base = (uintptr_t)img;

    /* 1. Both switches off leaves jp24_config untouched. */
    memcpy(img + b->jp24_config_fn, b->jp24_config_prefix20, sizeof b->jp24_config_prefix20);
    memcpy(img + b->jp24_str_ctor_fn, b->jp24_str_ctor_prefix16, sizeof b->jp24_str_ctor_prefix16);
    memcpy(img + b->jp24_vec_assign_fn, b->jp24_vec_assign_prefix16, sizeof b->jp24_vec_assign_prefix16);
    memcpy(img + b->jp24_str_dtor_fn, b->jp24_str_dtor_prefix16, sizeof b->jp24_str_dtor_prefix16);
    hf_reload();
    hf_runtime_off(HF_LC6000_USB_HUB);
    hf_runtime_off(HF_SILENT_CUE);
    assert(!install_jp24_lc6000_hook(base, page));
    assert(!memcmp(img + b->jp24_config_fn, b->jp24_config_prefix20, sizeof b->jp24_config_prefix20));
    hf_reload();

    /* 2. Fail-closed on any 1-byte mismatch at any of the 4 verified sites. */
    const uintptr_t sites[4] = {b->jp24_config_fn, b->jp24_str_ctor_fn, b->jp24_vec_assign_fn, b->jp24_str_dtor_fn};
    for (int s = 0; s < 4; s++) {
        img[sites[s]] ^= 1;
        assert(!install_jp24_lc6000_hook(base, page));
        img[sites[s]] ^= 1;
        assert(!memcmp(img + b->jp24_config_fn, b->jp24_config_prefix20, sizeof b->jp24_config_prefix20));
    }

    /* 3. Valid sites: place synthetic tail at entry+20 (`str x1,[x0,#8]; add sp,sp,#0x1d0; autiasp; ret`)
     *    and a sentinel pointer at GOT 0x2f28710 so we execute the real trampoline + sret wrapper live! */
    static uint64_t guard_sentinel = 0x1122334455667788ULL;
    uint64_t guard_ptr = (uint64_t)(uintptr_t)&guard_sentinel;
    memcpy(img + 0x2f28710u, &guard_ptr, sizeof guard_ptr);
    uint32_t tail[4] = {
        0xf9000401u, /* str x1, [x0, #8] (records GOT-loaded pointer into fake_cfg+8) */
        0x910743ffu, /* add sp, sp, #0x1d0 */
        0xd50323bfu, /* autiasp */
        0xd65f03c0u, /* ret */
    };
    memcpy(img + b->jp24_config_fn + 20, tail, sizeof tail);
    jp24_config_tramp = jp24_config_wrap = NULL;
    assert(install_jp24_lc6000_hook(base, page));
    const uint32_t *cat = (const uint32_t *)(img + b->jp24_config_fn);
    assert(cat[0] == 0x58000050u && cat[1] == 0xd61f0200u && quad(&cat[2]) == (uint64_t)(uintptr_t)jp24_config_wrap);
    const uint32_t *tr = (const uint32_t *)jp24_config_tramp;
    assert(tr && !memcmp(tr, b->jp24_config_prefix20, 12) &&
           quad(&tr[8]) == base + 0x2f28710u && quad(&tr[10]) == base + b->jp24_config_fn + 20);

    /* 4. Live AArch64 execution through patched entry -> wrapper -> trampoline -> tail -> sc_jp24_add_lc6000. */
    jp24_str_ctor = mock_jp24_str_ctor;
    jp24_vec_assign = mock_jp24_vec_assign;
    jp24_str_dtor = mock_jp24_str_dtor;
    mock_jp24_ctor_calls = mock_jp24_assign_calls = mock_jp24_dtor_calls = 0;
    memset(mock_jp24_assigned, 0, sizeof mock_jp24_assigned);
    unsigned char fake_cfg[0x400] __attribute__((aligned(16)));
    memset(fake_cfg, 0, sizeof fake_cfg);
    void *entry_ptr = img + b->jp24_config_fn;
    void *ret_cfg = NULL;
    register void *x8_reg __asm__("x8") = fake_cfg;
    register void *x0_reg __asm__("x0");
    __asm__ volatile("blr %2" : "=r"(x0_reg), "+r"(x8_reg) : "r"(entry_ptr)
                     : "x1", "x2", "x3", "x4", "x5", "x6", "x7", "x9", "x10", "x11",
                       "x12", "x13", "x14", "x15", "x16", "x17", "x30", "memory", "cc");
    ret_cfg = x0_reg;
    assert(ret_cfg == fake_cfg);
    uint64_t seen_guard_ptr = 0;
    memcpy(&seen_guard_ptr, fake_cfg + 8, sizeof seen_guard_ptr);
    assert(seen_guard_ptr == guard_ptr);
    assert(mock_jp24_ctor_calls == 1 && mock_jp24_assign_calls == 1 && mock_jp24_dtor_calls == 1);
    assert(!strcmp(mock_jp24_assigned, "JC20"));
    uintptr_t vbegin = 0, vend = 0;
    memcpy(&vbegin, fake_cfg + 0x2d0u, sizeof vbegin);
    memcpy(&vend, fake_cfg + 0x2d8u, sizeof vend);
    assert(vend - vbegin == 32u);
    /* Silent Cue: the mark the deck's constructor asks for, and no other byte beside it. */
    assert(fake_cfg[0x37d] == 0 && fake_cfg[0x37e] == 1 && fake_cfg[0x37f] == 0);
    /* Second call when already populated must be a no-op. */
    sc_jp24_add_lc6000(fake_cfg);
    assert(mock_jp24_ctor_calls == 1 && mock_jp24_assign_calls == 1 && mock_jp24_dtor_calls == 1);
    hf_runtime_off(HF_SILENT_CUE);
    memset(fake_cfg, 0, sizeof fake_cfg);
    sc_jp24_config(fake_cfg);
    assert(fake_cfg[0x37e] == 0 && mock_jp24_assign_calls == 2);

    /* Silent Cue alone installs the same wrapper but must not configure a controller. */
    hf_reload();
    hf_runtime_off(HF_LC6000_USB_HUB);
    assert(!mprotect(img + b->jp24_config_fn / page * page, page, PROT_READ | PROT_WRITE));
    memcpy(img + b->jp24_config_fn, b->jp24_config_prefix20, sizeof b->jp24_config_prefix20);
    if (!install_jp24_lc6000_hook(base, page)) {
        fputs("Silent Cue alone did not install the JP24 wrapper\n", stderr);
        exit(1);
    }
    assert(cat[0] == 0x58000050u && quad(&cat[2]) == (uint64_t)(uintptr_t)jp24_config_wrap);
    jp24_str_ctor = mock_jp24_str_ctor;
    jp24_vec_assign = mock_jp24_vec_assign;
    jp24_str_dtor = mock_jp24_str_dtor;
    memset(fake_cfg, 0, sizeof fake_cfg);
    x8_reg = fake_cfg;
    __asm__ volatile("blr %2" : "=r"(x0_reg), "+r"(x8_reg) : "r"(entry_ptr)
                     : "x1", "x2", "x3", "x4", "x5", "x6", "x7", "x9", "x10", "x11",
                       "x12", "x13", "x14", "x15", "x16", "x17", "x30", "memory", "cc");
    assert(x0_reg == fake_cfg && fake_cfg[0x37e] == 1 && mock_jp24_assign_calls == 2);
    hf_reload();
    sc_jp24_config(NULL);

    munmap(img, img_len);
    printf("#356 AZ04 JP24 LC6000 config hook (%s): ELF prologues, GOT trampoline, sret wrapper live exec, JC20 populated: PASS\n", b->name);
}

static void test_overview_rgb_3band_az04(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    uchar *img = map_image(filename, &len);
    uintptr_t base = (uintptr_t)img;
    select_elf_build(img);
    assert(build->analyze_skip_site == 0x1003f9cu && build->ov_paint_site == 0x6aef58u);
    img[build->analyze_skip_site] ^= 1;
    assert(!install_overview_analyze_fix(base, page));
    img[build->analyze_skip_site] ^= 1;
    img[build->ov_paint_site] ^= 1;
    assert(!install_overview_paint_fix(base, page));
    img[build->ov_paint_site] ^= 1;
    assert(install_overview_analyze_fix(base, page));
    assert(install_overview_paint_fix(base, page));
    munmap(img, len);
    printf("#480 AZ04 overview skip-guard & paint fallback (%s): verified and patched cleanly: PASS\n", build->name);
}

/* Lane C PX decision: AZ04 keeps stock DJFx/Flanger but does not ship the
 * Pioneer PX selector's extra effect names or its fxMode route. */
static void test_px_az04_stock(const char *filename) {
    size_t len;
    uchar *img = map_image(filename, &len);
    assert(memmem(img, len, "N7Effects7FlangerE", sizeof "N7Effects7FlangerE" - 1));
    assert(memmem(img, len, "hasDJFxSelectionPopout", sizeof "hasDJFxSelectionPopout" - 1));
    assert(!memmem(img, len, "Pitch Echo", sizeof "Pitch Echo" - 1));
    assert(!memmem(img, len, "Slip Roll", sizeof "Slip Roll" - 1));
    assert(!memmem(img, len, "Jet Flanger", sizeof "Jet Flanger" - 1));
    assert(!memmem(img, len, "fxMode", sizeof "fxMode" - 1));
    munmap(img, len);
    puts("Lane C AZ04 PX: stock Flanger/generic DJFx present; PX-only effects and fxMode selector absent: PASS");
}

/* AZ04 Reverb is stock software, not a missing hardware capability.  The
 * mapped A64 setter explicitly handles zero and computes finite reciprocal
 * values; feedback-gain/tail-length measurement remains a lane-A sandbox item. */
static void test_reverb_az04_stock(const char *filename) {
    size_t len;
    uchar *img = map_image(filename, &len);
    static const uchar process_prefix[] = {0x3f,0x23,0x03,0xd5,0xff,0xc3,0x00,0xd1,
                                           0xe2,0x03,0x01,0xaa,0x84,0xf4,0x00,0x90};
    static const uchar setter_prefix[] = {0x5f,0x24,0x03,0xd5,0x02,0x5c,0x40,0xf9,
                                          0x08,0x20,0x20,0x1e,0xe3,0x03,0x01,0xaa};
    /* Ghidra addresses include the AZ04 image base 0x100000; hook RVAs/file
     * offsets are the corresponding addresses minus that base. */
    assert(0x01098320u + sizeof process_prefix <= len &&
           !memcmp(img + 0x01098320u, process_prefix, sizeof process_prefix));
    assert(0x010985c0u + sizeof setter_prefix <= len &&
           !memcmp(img + 0x010985c0u, setter_prefix, sizeof setter_prefix));
    /* setter: param==0 branches to the clear-state path; nonzero path stores
     * 1/param and a reciprocal derived from the finite 1/60 constant. */
    static const uchar div_s3[] = {0x63,0x18,0x20,0x1e};
    static const uchar div_d0[] = {0x20,0x18,0x65,0x1e};
    static const uchar mul_rate[] = {0x21,0x08,0x64,0x1e};
    assert(!memcmp(img + 0x01098624u, div_s3, sizeof div_s3)); /* fdiv s3, s3, s0 */
    assert(!memcmp(img + 0x01098628u, div_d0, sizeof div_d0)); /* fdiv d0, d1, d5 */
    assert(!memcmp(img + 0x0109861cu, mul_rate, sizeof mul_rate)); /* fmul d1, d1, d4; d4 is the 1/60 constant */
    munmap(img, len);
    puts("Lane C AZ04 Reverb: stock Effects::Reverb setter/process mapped; reciprocal path proven, feedback/tail measurement pending: PASS");
}

static int oa_test_signals;
static size_t oa_test_overview_len;
static uchar oa_test_overview[SC_STREAM_OV_RAW_LEN];
static int oa_test_refs;
static uchar oa_test_bytes[SC_STREAM_OV_RAW_LEN + 64];
static int oa_test_orig_calls;

static void oa_test_orig(void *o, const struct oa_string *s, const uchar *prefs, int overview_size) {
    (void)o; (void)s; (void)prefs; (void)overview_size;
    oa_test_orig_calls++;
}

static void oa_test_activate(void *sender, const void *meta, int sig, void **args) {
    (void)sender; (void)meta;
    oa_test_signals |= 1 << (sig & 15);
    if (args && args[1] && (sig == OA_OVERVIEW || sig == OA_OVERVIEW_RGB)) {
        const struct oa_bytes *b = args[1];
        if (b->size >= 0 && (size_t)b->size <= sizeof oa_test_overview) {
            oa_test_overview_len = (size_t)b->size;
            memcpy(oa_test_overview, b->ptr, oa_test_overview_len);
        }
    }
}

static void oa_test_make_bytes(struct oa_bytes *out, const char *data, ssize_t len) {
    assert(len >= 0 && (size_t)len <= sizeof oa_test_bytes);
    oa_test_refs = 2;
    memcpy(oa_test_bytes, data, (size_t)len);
    out->d = &oa_test_refs;
    out->ptr = (char *)oa_test_bytes;
    out->size = len;
}

static void oa_test_put_be64(uchar *p, uint64_t v) {
    for (int i = 0; i < 8; i++) p[i] = (uchar)(v >> (56 - 8 * i));
}

static void oa_test_touch_file(const char *path, const void *data, size_t len) {
    FILE *f = fopen(path, "wb");
    assert(f && fwrite(data, 1, len, f) == len && !fclose(f));
}

static void oa_test_join3(char *out, size_t cap, const char *a, const char *b, const char *c) {
    size_t na = strlen(a), nb = strlen(b), nc = strlen(c);
    assert(na + nb + nc + 1 < cap);
    memcpy(out, a, na); memcpy(out + na, b, nb); memcpy(out + na + nb, c, nc);
    out[na + nb + nc] = '\0';
}

static void test_az04_stream_replay_a64(void) {
    char root[] = "/tmp/az04-oa-replay-XXXXXX";
    assert(mkdtemp(root));
    char ovdir[256], downloads[256], audio[256], replay[256], run[256], log[256];
    snprintf(ovdir, sizeof ovdir, "%s/ov", root);
    snprintf(downloads, sizeof downloads, "%s/downloads", root);
    assert(!mkdir(ovdir, 0700) && !mkdir(downloads, 0700));
    oa_test_join3(audio, sizeof audio, downloads, "/", "0123456789abcdef0123456789abcdef01234567.mp3");
    oa_test_touch_file(audio, "audio", 5);
    char fp[65]; assert(sc_stream_ov_fingerprint(audio, fp));
    char fp_run[80], fp_replay[80];
    snprintf(fp_replay, sizeof fp_replay, "%s.replay", fp);
    snprintf(fp_run, sizeof fp_run, "%s.replay.run", fp);
    oa_test_join3(replay, sizeof replay, ovdir, "/", fp_replay);
    oa_test_join3(run, sizeof run, ovdir, "/", fp_run);
    snprintf(log, sizeof log, "%s/oa.log", root);
    char disabled[256];
    snprintf(disabled, sizeof disabled, "%s/hook-disable.conf", root);
    oa_test_touch_file(disabled, "rb-bridge\n", sizeof "rb-bridge\n" - 1);
    const char *saved_hf_path = hf_path;
    hf_path = disabled;
    hf_reload();
    sc_stream_ov_dir = ovdir;
    sc_stream_ov_downloads = downloads;
    sc_stream_ov_downloads_rel = NULL;
    oa_log_path = log;
    oa_activate = oa_test_activate;
    oa_make_bytes = oa_test_make_bytes;
    oa_orig = oa_test_orig;

    uchar raw[SC_STREAM_OV_RAW_LEN] = {0};
    oa_test_put_be64(raw, SC_STREAM_OV_BINS);
    oa_test_put_be64(raw + 8, SC_STREAM_OV_BINS);
    double step = 4410.0; uint64_t bits = 0; memcpy(&bits, &step, sizeof bits);
    oa_test_put_be64(raw + 16, bits);
    for (size_t i = 0; i < SC_STREAM_OV_BINS; i++) {
        raw[24 + i * 3] = 7; raw[24 + i * 3 + 1] = 11; raw[24 + i * 3 + 2] = 13;
    }
    raw[SC_STREAM_OV_RAW_LEN - 3] = 7; raw[SC_STREAM_OV_RAW_LEN - 2] = 11; raw[SC_STREAM_OV_RAW_LEN - 1] = 13;
    assert(sc_stream_ov_validate_raw(raw));
    const uint32_t lens[3] = {20, 4, SC_STREAM_OV_RAW_LEN};
    size_t expf_len = 16 + 4 + lens[0] + 4 + lens[1] + 4 + lens[2];
    uchar *expf = calloc(1, expf_len); assert(expf);
    memcpy(expf, "EXPF", 4); uint32_t ver = 1; double bpm = 128.0;
    memcpy(expf + 4, &ver, 4); memcpy(expf + 8, &bpm, 8);
    size_t off = 16; memcpy(expf + off, &lens[0], 4); off += 4; memset(expf + off, 0x11, lens[0]); off += lens[0];
    memcpy(expf + off, &lens[1], 4); off += 4; memcpy(expf + off, "GRID", lens[1]); off += lens[1];
    memcpy(expf + off, &lens[2], 4); off += 4; memcpy(expf + off, raw, lens[2]);
    oa_test_touch_file(replay, expf, expf_len); oa_test_touch_file(run, fp, strlen(fp));

    uint16_t path16[PATH_MAX]; size_t pn = strlen(audio); assert(pn < PATH_MAX);
    for (size_t i = 0; i < pn; i++) path16[i] = (uint16_t)(unsigned char)audio[i];
    struct oa_string qs = {NULL, path16, (ssize_t)pn};
    uchar obj[256] = {0}, prefs[16] = {0};
    oa_test_signals = 0; oa_test_overview_len = 0;
    oa_test_orig_calls = 0;
    oa_process(obj, &qs, prefs, 0);
    assert(oa_test_overview_len == SC_STREAM_OV_RAW_LEN && !memcmp(oa_test_overview, raw, sizeof raw));
    assert(oa_test_orig_calls == 0);
    assert(access(run, F_OK) != 0 && access(replay, F_OK) != 0);

    /* Not-found is a harmless miss. */
    oa_test_overview_len = 0;
    oa_process(obj, &qs, prefs, 0);
    assert(oa_test_overview_len == 0 && oa_test_orig_calls == 1);

    /* A corrupt replay is consumed and fail-closed without emitting overview bytes. */
    oa_test_touch_file(replay, "BAD", 3); oa_test_touch_file(run, fp, strlen(fp));
    oa_test_overview_len = 0;
    oa_process(obj, &qs, prefs, 0);
    assert(oa_test_overview_len == 0 && oa_test_orig_calls == 1);
    assert(access(run, F_OK) != 0 && access(replay, F_OK) != 0);
    oa_orig = NULL; oa_activate = NULL; oa_make_bytes = NULL;
    hf_path = saved_hf_path; hf_reload();
    free(expf); unlink(audio); unlink(log); unlink(disabled); rmdir(ovdir); rmdir(downloads); rmdir(root);
    puts("Lane C AZ04 A64 stream overview replay: oa_process dispatches real oa_string/OA_STOP layout, valid/missing/bad EXPF paths: PASS");
}

/* Lane C parity decisions are intentionally fail-closed on AZ04.  Shadow Deck
 * Mode is generated only for standalone player boards; PRIME4G2/RMZ2 are
 * console boards, and the armhf #369 edit table has no AZ04 Reverb site. */
static void test_lane_c_az04_decisions(void) {
    assert(build && !strcmp(build->name, "5.4.0-az04"));
    char path[] = "/tmp/az04-product-XXXXXX";
    int fd = mkstemp(path); assert(fd >= 0);
    assert(write(fd, "JP24\n", 5) == 5); close(fd);
    const char *saved = product_code_path;
    product_code_path = path;
    assert(!player_board());
    assert(build->shadow_position_fn == 0x69a520u);
    assert(build->shadow_owner_fn == 0xb83884u);
    for (unsigned i = 0; i < build->edit_count; i++)
        assert(build->edits[i].replacement != (const char *)reverb_time_jump);
    FILE *f = fopen(path, "w"); assert(f && fputs("RMZ2\n", f) >= 0 && !fclose(f));
    assert(!player_board());
    product_code_path = saved;
    unlink(path);
    puts("Lane C AZ04 parity decisions: player-only shadow features fail closed; stock A64 Reverb mapping recorded, measurement pending: PASS");
}

/* #511 on the 64-bit mixers: the settings reach the master hook, the EQ runs on the first pair (Main) only, whatever the file
 * says about Booth, and a switched-off EQ leaves the block bit-exact. */
static uint32_t az04_fake_master(void *h, void *c, int ni, const float *const *in, int no, float *const *out, int frames) {
    (void)h; (void)c; (void)ni; (void)in;
    for (int ch = 0; ch < no; ch++) for (int i = 0; i < frames; i++) out[ch][i] = 0.25f;
    return (uint32_t)no;
}
static void test_output_eq_az04(void) {
    char board_path[] = "/tmp/az04-eq-board-XXXXXX", conf_path[] = "/tmp/az04-eq-conf-XXXXXX";
    int board_fd = mkstemp(board_path), conf_fd = mkstemp(conf_path);
    assert(board_fd >= 0 && conf_fd >= 0);
    const char *saved_board = product_code_path, *saved_conf = four_deck_settings;
    void *saved_master = dsp_originals[DSP_MASTER];
    product_code_path = board_path;
    four_deck_settings = conf_path;
    dsp_originals[DSP_MASTER] = (void *)az04_fake_master;
    static float buf[8][512];
    float *out[8];
    for (int i = 0; i < 8; i++) out[i] = buf[i];
    static const char *const boards[] = {"JP24\n", "RMZ2\n"};
    for (unsigned b = 0; b < 2; b++) {
        assert(!ftruncate(board_fd, 0) && pwrite(board_fd, boards[b], 5, 0) == 5);
        static const char on[] = "output_eq=1\noutput_eq_low=6\noutput_eq_booth=1\n", off[] = "lang=en\n";
        assert(!ftruncate(conf_fd, 0) && pwrite(conf_fd, on, sizeof on - 1, 0) == (ssize_t)sizeof on - 1);
        lim_poll_once();
        for (int n = 0; n < 400; n++) hook_master_output(NULL, NULL, 0, NULL, 8, out, 512);
        assert(buf[0][511] > 0.49f && buf[0][511] < 0.51f && buf[1][511] == buf[0][511]); /* +6 dB on a constant: all Low band */
        for (int ch = 2; ch < 8; ch++) assert(buf[ch][511] == 0.25f);
        assert(!ftruncate(conf_fd, 0) && pwrite(conf_fd, off, sizeof off - 1, 0) == (ssize_t)sizeof off - 1);
        lim_poll_once();
        for (int n = 0; n < 400; n++) hook_master_output(NULL, NULL, 0, NULL, 8, out, 512);
        for (int ch = 0; ch < 8; ch++) assert(buf[ch][511] == 0.25f);
    }
    dsp_originals[DSP_MASTER] = saved_master;
    product_code_path = saved_board;
    four_deck_settings = saved_conf;
    close(board_fd); close(conf_fd); unlink(board_path); unlink(conf_path);
    puts("AZ04 Output EQ: Main pair only on JP24 and RMZ2, Booth never, off = bit-exact: PASS");
}

static int redirected(const uchar *image, uint32_t at, const void *to) {
    return get32(image + at) == 0x58000050u && get32(image + at + 4) == 0xd61f0200u && quad(image + at + 8) == (uintptr_t)to;
}

static void rb_reset(void) {
    tidal_track_decode = NULL;
    rbx_prepare_original = NULL, rbx_bind_original = NULL, rbx_bind_text_original = NULL;
    rbx_bind_installed = sc_rbs_enabled = 0;
    memset(&stream_ov_sqlite, 0, sizeof stream_ov_sqlite);
    memset(&rbx_sqlite, 0, sizeof rbx_sqlite);
    sfr_ctor_original = NULL, sfr_set_data_original = NULL;
    memset(&sc_rbb_sq, 0, sizeof sc_rbb_sq);
    memset(&sfr_qt, 0, sizeof sfr_qt);
}


// The row fill of a rekordbox stick's load (install_rekordbox_analysis) on the real image: SQLite's bind functions are
// found in Engine's own API table and redirected, only Engine's two track reads ask for the drive, and the original call
// still gets every argument. A changed entry, or rb-bridge, Stems and the gateway switched off, patches nothing.
static const char *rbs_test_sql, *rbs_test_main;
static int rbs_test_drives, rbs_test_binds;
static void *rbs_test_args[4];
static const char *rbs_test_statement(void *stmt) { return assert(stmt), rbs_test_sql; }
static void *rbs_test_db(void *stmt) { return stmt; }
static const char *rbs_test_file(void *db, const char *name) { return assert(db && !strcmp(name, "main")), rbs_test_drives++, rbs_test_main; }
static int rbs_test_bind(void *stmt, int i, long long value) { return assert(stmt && i && value), rbs_test_binds++, 0; }
static int rbs_test_text(void *stmt, int i, const char *text, int64_t n, void (*dtor)(void *), unsigned char enc) {
    assert(enc == 1 && i == 1 && n == -1);
    rbs_test_args[0] = stmt, rbs_test_args[1] = (void *)text, rbs_test_args[2] = (void *)dtor;
    return 7;
}

// SQLite's table in the mapped program, with what the loader does to it: its RELATIVE relocations.
static uint64_t *sqlite_table(uchar *image) {
    const uintptr_t base = (uintptr_t)image;
    uint64_t *api = (uint64_t *)(image + build->sqlite_api);
    const ElfW(Ehdr) *eh = (const void *)image;
    const ElfW(Shdr) *sh = (const void *)(image + eh->e_shoff);
    int slots = 0;
    for (int i = 0; i < eh->e_shnum; i++) {
        if (sh[i].sh_type != SHT_RELA) continue;
        const ElfW(Rela) *r = (const void *)(image + sh[i].sh_offset);
        for (size_t k = 0; k < sh[i].sh_size / sizeof *r; k++)
            if (ELF64_R_TYPE(r[k].r_info) == R_AARCH64_RELATIVE && r[k].r_offset >= build->sqlite_api && r[k].r_offset < build->sqlite_api + 8 * 200)
                api[(r[k].r_offset - build->sqlite_api) / 8] = base + (uint64_t)r[k].r_addend, slots++;
    }
    assert(slots > 150 && api[55] == base + build->sqlite_exec);
    return api;
}

// The cues that follow a song to its copy with Stems need the same place as the bridge for rekordbox sticks, and keep it when that is
// switched off (No. 85 of the code check).
static void test_stems_binding_az04(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    uchar *image = map_image(filename, &len);
    select_elf_build(image);
    const uint64_t *api = sqlite_table(image);
    const uint32_t bind = (uint32_t)(api[5] - (uintptr_t)image), text = (uint32_t)(api[10] - (uintptr_t)image);
    char off[] = "/tmp/stems-on-XXXXXX";
    int fd = mkstemp(off);
    assert(fd >= 0 && write(fd, "rb-bridge\ngateway\n", 18) == 18 && !close(fd));
    const char *saved_hf = hf_path;
    hf_path = off, hf_reload();
    install_rekordbox_analysis((uintptr_t)image, page);
    assert(redirected(image, bind, rbx_bind) && redirected(image, text, rbx_bind_text));
    assert(!sc_rbs_enabled && rbx_bind_text_original == rbs_bind_text_stock); // and no row of a drive is filled
    hf_path = saved_hf, hf_reload();
    unlink(off);
    rb_reset();
    munmap(image, len);
    puts("AZ04 Stems cues: the bind hooks stay with rb-bridge off, and fill no drive's row: PASS");
}

static void test_rekordbox_analysis_az04(const char *filename) {
    size_t len, page = (size_t)sysconf(_SC_PAGESIZE);
    uchar *image = map_image(filename, &len);
    select_elf_build(image);
    const uintptr_t base = (uintptr_t)image;
    const uint64_t *api = sqlite_table(image);
    const uint64_t bind = api[5], text = api[10];
    uchar was[2][16];
    memcpy(was[0], (void *)bind, 16), memcpy(was[1], (void *)text, 16);

    // Any of the four functions with other instructions: nothing is patched.
    const uint64_t at[] = {bind, text, api[49], api[153], text + 12};
    for (int k = 0; k < 5; k++) {
        ((uchar *)at[k])[k == 4 ? 3 : 0] ^= k == 4 ? 0x80 : 1; // the last one: no branch to the common function
        install_rekordbox_analysis(base, page);
        assert(!sc_rbs_enabled && !rbx_bind_original);
        ((uchar *)at[k])[k == 4 ? 3 : 0] ^= k == 4 ? 0x80 : 1;
        assert(!memcmp(was[0], (void *)bind, 16) && !memcmp(was[1], (void *)text, 16));
    }
    char off[] = "/tmp/rbs-off-XXXXXX";
    int fd = mkstemp(off);
    assert(fd >= 0 && write(fd, "rb-bridge\ngateway\nstems\n", 24) == 24 && !close(fd)); // nobody is left who needs it
    const char *saved_hf = hf_path;
    hf_path = off, hf_reload();
    install_rekordbox_analysis(base, page);
    assert(!sc_rbs_enabled && !memcmp(was[0], (void *)bind, 16) && !memcmp(was[1], (void *)text, 16));
    hf_path = saved_hf, hf_reload();
    unlink(off);

    install_rekordbox_analysis(base, page);
    assert(sc_rbs_enabled && rbx_bind_original && rbx_bind_text_original == rbs_bind_text_stock);
    const uint32_t *b = (const void *)bind, *t = (const void *)text, *tramp = (const void *)rbx_bind_original;
    assert(b[0] == 0x58000050 && b[1] == 0xd61f0200 && quad(&b[2]) == (uintptr_t)rbx_bind);
    assert(t[0] == 0x58000050 && t[1] == 0xd61f0200 && quad(&t[2]) == (uintptr_t)rbx_bind_text);
    assert(!memcmp(tramp, was[0], 16) && quad(&tramp[6]) == bind + 16);
    assert((uintptr_t)rbx_statement_db == api[49] && (uintptr_t)rbx_statement_sql == api[153]);
    assert((uintptr_t)rbx_sqlite.filename == api[180] && (uintptr_t)rbx_sqlite.db_readonly == api[181]);

    // Which statements look for a rekordbox drive (the drive half alone).
    rbx_prepare_original = NULL;
    rbx_bind_original = rbs_test_bind, rbs_bind_text_common = rbs_test_text;
    rbx_statement_sql = rbs_test_statement, rbx_statement_db = rbs_test_db, rbx_sqlite.filename = rbs_test_file;
    rbs_test_main = "/data/internal/m.db"; // not a drive: the row is left alone
    static const struct { const char *sql; int asks; } reads[] = {
        {SC_SHADOW_TRACK_READ "t.isAnalyzed FROM Track AS t WHERE t.id = ?", 1},
        {SC_RBX_ANALYSIS_SELECT "?", 1},
        {"SELECT t.id FROM Track AS t WHERE t.id = ?", 0},
        {"UPDATE Track SET isAnalyzed = 1 WHERE id = ?", 0},
        {SC_RBX_ANALYSIS_SELECT "? AND 1", 0},
    };
    for (size_t k = 0; k < sizeof reads / sizeof *reads; k++) {
        rbs_test_sql = reads[k].sql, rbs_test_drives = rbs_test_binds = 0;
        assert(!rbx_bind(image, 1, 42) && rbs_test_binds == 1 && rbs_test_drives == reads[k].asks);
        assert(!rbx_bind(image, 2, 42) && rbs_test_drives == reads[k].asks); // another parameter
    }
    rbs_test_sql = reads[0].sql, rbs_test_drives = 0, analysis_filling = 1; // the fill's own statements
    assert(!rbx_bind(image, 1, 42) && !rbs_test_drives);
    analysis_filling = 0;
    assert(rbx_bind_text(image, 1, "../Contents/a.mp3", -1, free) == 7);
    assert(rbs_test_args[0] == image && !strcmp(rbs_test_args[1], "../Contents/a.mp3") && rbs_test_args[2] == (void *)free);
    rb_reset();
    munmap(image, len);
    puts("AZ04 rekordbox row fill: bind hooks installed on the real Engine, changed code or rb-bridge off refused: PASS");
}

// --- a rekordbox stick on the 64-bit models ------------------------------------------------------------------------

// What the loader puts into a pointer of the image: the addend of its RELATIVE relocation.
static uint64_t image_pointer(const uchar *image, uint64_t at) {
    const ElfW(Ehdr) *eh = (const void *)image;
    const ElfW(Shdr) *sh = (const void *)(image + eh->e_shoff);
    for (int i = 0; i < eh->e_shnum; i++) {
        if (sh[i].sh_type != SHT_RELA) continue;
        const ElfW(Rela) *r = (const void *)(image + sh[i].sh_offset);
        for (size_t n = sh[i].sh_size / sizeof *r, k = 0; k < n; k++)
            if (r[k].r_offset == at && ELF64_R_TYPE(r[k].r_info) == R_AARCH64_RELATIVE) return (uint64_t)r[k].r_addend;
    }
    return 0;
}

static const int rb_slots[] = {4, 5, 10, 19, 20, 22, 28, 29, 30, 38, 49, 55, 116, 131, 133, 153, 163, 164, 179, 180, 181};
enum { RB_LOCK = 0x1cac424, RB_BIND64 = 0x1c4112c, RB_DECODE = 0x1325470, RB_CTOR = 0xce6d60, RB_SET_DATA = 0xc24050,
       RB_ROLE_DATA = 0x8cd280, RB_ROLES_AT = 0x6643e4 };
static const uint32_t rb_columns[] = {0x1c45900, 0x1c453f0, 0x1c103e0, 0x1c102c0, 0x1c0fe48}; // blob, bytes, int, int64, type

// The image with sqlite3_api_routines as the loader would fill it.
static uchar *map_rb_image(const char *filename, size_t *len) {
    static uint64_t value[sizeof rb_slots / sizeof *rb_slots];
    uchar *image = map_image(filename, len);
    select_elf_build(image);
    uint64_t *api = (uint64_t *)(image + build->sqlite_api);
    for (size_t i = 0; i < sizeof rb_slots / sizeof *rb_slots; i++) {
        if (!value[i]) value[i] = image_pointer(image, build->sqlite_api + 8u * (unsigned)rb_slots[i]);
        assert(value[i]);
        api[rb_slots[i]] = (uint64_t)(uintptr_t)image + value[i];
    }
    return image;
}

static void rb_install(uchar *image) {
    const size_t page = (size_t)sysconf(_SC_PAGESIZE);
    install_rekordbox_rows((uintptr_t)image, page);
    install_rekordbox_analysis((uintptr_t)image, page);
    install_rekordbox_browse((uintptr_t)image, page);
    install_stems_folder_row((uintptr_t)image, page);
}

// All of it goes into the shipped Engine; one changed instruction leaves the part it belongs to untouched, and only that.
static void test_rekordbox_sites_az04(const char *filename) {
    size_t len;
    uchar *image = map_rb_image(filename, &len);
    rb_reset();
    rb_install(image);
    assert(redirected(image, RB_DECODE, rekordbox_track_decode) && redirected(image, RB_LOCK, rbx_prepare) && redirected(image, RB_BIND64, rbx_bind));
    const void *columns[] = {sc_rbb_column_blob_hook, sc_rbb_column_bytes_hook, sc_rbb_column_int_hook, sc_rbb_column_int64_hook, sc_rbb_column_type_hook};
    for (int i = 0; i < 5; i++) assert(redirected(image, rb_columns[i], columns[i]));
    assert(redirected(image, RB_CTOR, sfr_ctor_hook64) && redirected(image, RB_SET_DATA, sfr_set_data_hook));
    assert((uintptr_t)stream_ov_sqlite.db_config == (uintptr_t)image + 0x1c0b344 && (uintptr_t)stream_ov_sqlite.db_mutex == (uintptr_t)image + 0x1c01a40);
    assert((uintptr_t)stream_ov_sqlite.mutex_enter == (uintptr_t)image + 0x1bfdf68 && (uintptr_t)stream_ov_sqlite.mutex_leave == (uintptr_t)image + 0x1bfdf84);
    // The decoder's and the constructor's adrp still load their page, each into its own register.
    const uint32_t *moved = (const uint32_t *)(uintptr_t)tidal_track_decode;
    assert(moved[2] == (0x58000040u | 2u) && quad(moved + 4) == (uintptr_t)image + 0x2f28000u && moved[6] == 0xf9438842u && quad(moved + 9) == (uintptr_t)image + RB_DECODE + 16);
    moved = (const uint32_t *)(uintptr_t)sfr_ctor_original;
    assert(moved[2] == (0x58000040u | 4u) && quad(moved + 4) == (uintptr_t)image + 0x2f28000u && moved[6] == 0xf9438884u && quad(moved + 9) == (uintptr_t)image + RB_CTOR + 16);
    munmap(image, len);

    enum { ROWS, STREAMED, BROWSE, STEMS };
    static const uint32_t entries[4][5] = {{RB_DECODE}, {RB_LOCK}, {0x1c45900, 0x1c453f0, 0x1c103e0, 0x1c102c0, 0x1c0fe48}, {RB_CTOR, RB_SET_DATA}};
    static const struct { uint32_t at; int part; } sites[] = {
        {RB_DECODE + 8, ROWS}, {RB_LOCK, STREAMED}, {RB_LOCK + 12, STREAMED}, {0x1cac810, STREAMED}, {0x1c45904, BROWSE}, {0x1c453f8, BROWSE}, {0x1c103ec, BROWSE},
        {0x1c102c4, BROWSE}, {0x1c0fe4c, BROWSE}, {0x1c000d8, BROWSE}, {0x1c4830c, BROWSE}, {RB_CTOR + 8, STEMS}, {RB_SET_DATA + 4, STEMS}, {RB_ROLE_DATA + 12, STEMS}, {RB_ROLES_AT + 4, STEMS}};
    for (size_t i = 0; i < sizeof sites / sizeof *sites; i++) {
        image = map_rb_image(filename, &len);
        *(uint32_t *)(image + sites[i].at) ^= 0x400;
        uint32_t was[4][5] = {{0}};
        for (int p = 0; p < 4; p++)
            for (int k = 0; k < 5 && entries[p][k]; k++) was[p][k] = get32(image + entries[p][k]);
        rb_reset();
        rb_install(image);
        for (int p = 0; p < 4; p++)
            for (int k = 0; k < 5 && entries[p][k]; k++) assert((get32(image + entries[p][k]) == was[p][k]) == (p == sites[i].part));
        assert(redirected(image, RB_BIND64, rbx_bind) && sc_rbs_enabled); // the drive's fill does not hang on any of them
        munmap(image, len);
    }
    // The way a stored overview is swapped in is left out when it is not as known.
    image = map_rb_image(filename, &len);
    *(uint32_t *)(image + 0x1c01a44) ^= 0x400;
    rb_reset();
    rb_install(image);
    assert(!stream_ov_sqlite.db_config && redirected(image, RB_LOCK, rbx_prepare));
    munmap(image, len);
    rb_reset();
    puts("AZ04 rekordbox: row decoder, streamed rows, browse columns and Stems rows installed; one changed instruction leaves its part stock: PASS");
}

static void rb_no_decode(void *json, void *track, uintptr_t r2, uintptr_t r3) { (void)json; (void)track; (void)r2; (void)r3; }

// The BPM and key of a Pro DJ Link row land where Engine's own Beatport decoder puts them.
static void test_rekordbox_row_az04(const char *filename) {
    size_t len;
    uchar *image = map_image(filename, &len);
    assert(get32(image + 0x1325764) == (0x91000000u | TRACK_COPYRIGHT << 10 | 21u << 5 | 2u)); // TIDAL "copyright": add x2, x21 (track), #0x410
    assert(get32(image + 0x128ad6c) == (0x91000000u | TRACK_BPM << 10 | 20u << 5 | 2u));       // Beatport "bpm": add x2, x20 (track), #0x4c0
    assert(get32(image + 0x128b644) == (0x91000000u | TRACK_KEY << 10 | 20u << 5 | 0u));       // Beatport "key": add x0, x20, #0x4c8
    assert(get32(image + 0x128b648) == (0x39000000u | (0xb0 + KEY_SET) << 10 | 31u << 5 | 2u)); // its "set" byte, in the key on the stack at sp+0xb0
    munmap(image, len);
    assert(TRACK_BPM % sizeof(double) == 0 && (TRACK_KEY + KEY_LETTER) % sizeof(void *) == 0);

    struct { _Alignas(16) unsigned char b[0x600]; } track, stock;
    memset(&track, 0x5a, sizeof track);
    char *t = (char *)track.b, *letter = t + TRACK_KEY + KEY_LETTER;
    const char *label = "rekordbox [126.5 BPM 6A]";
    char *inside = letter + 16;
    memcpy(t + TRACK_COPYRIGHT, &label, sizeof label);
    memcpy(letter, &inside, sizeof inside);
    stock = track;
    tidal_track_decode = rb_no_decode;
    rekordbox_track_decode(NULL, track.b, 0, 0);
    double bpm;
    memcpy(&bpm, t + TRACK_BPM, sizeof bpm);
    assert(bpm == 126.5 && get32((uchar *)t + TRACK_KEY + KEY_KIND) == 5 && t[TRACK_KEY + KEY_SET] == 1 && get32((uchar *)t + TRACK_KEY + KEY_NUMBER) == 6);
    assert(quad(letter + 8) == 1 && !memcmp(inside, "A", 2));
    // Nothing else is written.
    memcpy(track.b + TRACK_BPM, stock.b + TRACK_BPM, 8);
    memcpy(track.b + TRACK_KEY + KEY_KIND, stock.b + TRACK_KEY + KEY_KIND, 5);
    memcpy(track.b + TRACK_KEY + KEY_NUMBER, stock.b + TRACK_KEY + KEY_NUMBER, 4);
    memcpy(letter + 8, stock.b + TRACK_KEY + KEY_LETTER + 8, 10);
    assert(!memcmp(&track, &stock, sizeof track));
    // Any other streamed track keeps its fields.
    const char *plain = "(P) 2024 A Label";
    memcpy(stock.b + TRACK_COPYRIGHT, &plain, sizeof plain);
    track = stock;
    rekordbox_track_decode(NULL, track.b, 0, 0);
    assert(!memcmp(&track, &stock, sizeof track));
    tidal_track_decode = NULL;
    puts("AZ04 rekordbox: a Pro DJ Link row's BPM and key are where Engine's Beatport decoder keeps them: PASS");
}

static int rb_execs, rb_prepares;
static int rb_exec(void *db, const char *sql, int (*cb)(void *, int, char **, char **), void *arg, char **err) {
    (void)db; (void)sql; (void)cb; (void)arg; (void)err;
    rb_execs++;
    return 0;
}
static const char *rb_filename(void *db, const char *name) { (void)db; (void)name; return "/data/stm.db"; }
static int rb_prepare(void *db, const char *sql, int n, unsigned flags, void *old, void **stmt, const char **tail) {
    (void)db; (void)sql; (void)n; (void)old; (void)stmt; (void)tail;
    assert(flags == 128);
    rb_prepares++;
    return 7;
}
static void *rb_prepare_on(void *name) {
    assert(!pthread_setname_np(pthread_self(), name));
    assert(rbx_prepare((void *)1, SC_RBX_ANALYSIS_SELECT "1", -1, 128, NULL, NULL, NULL) == 7);
    return NULL;
}

// A read on the screen's threads goes on as stock, without file or database work of ours; on a loader thread it is filled.
static void test_rekordbox_threads_az04(void) {
    rbx_prepare_original = rb_prepare;
    rbx_sqlite.exec = rb_exec, rbx_sqlite.filename = rb_filename;
    char dir[] = "/tmp/rb64-rbx-XXXXXX", loading[64];
    const char *saved = sc_rbx_dir;
    assert(mkdtemp(dir));
    snprintf(loading, sizeof loading, "%s/.loading", dir);
    oa_test_touch_file(loading, "1", 1); // stream-sync is bringing a Pro DJ Link track's analysis
    sc_rbx_dir = dir;
    static char names[][16] = {"SceneGraph", "EMain", "QSGRenderThread", "TrackLoad1"};
    for (unsigned i = 0; i < sizeof names / sizeof *names; i++) {
        pthread_t t;
        rb_execs = rb_prepares = 0;
        assert(!pthread_create(&t, NULL, rb_prepare_on, names[i]) && !pthread_join(t, NULL));
        assert(rb_prepares == 1 && !rb_execs == (i < 3));
    }
    rb_reset();
    sc_rbx_dir = saved;
    unlink(loading), rmdir(dir);
    puts("AZ04 rekordbox: no fill on the screen's threads, the loader's read is filled: PASS");
}

// QtCore 6.7 on 64-bit: 24 bytes of value or a pointer, then the shared and null bits and the type.
enum { FQ_INT, FQ_STRING, FQ_ULONG };
static const int fq_types[3];
static void fq_make(sfr_variant *v, int type, const void *value, size_t n) {
    memset(v, 0, sizeof *v);
    memcpy(v->b, value, n);
    const uintptr_t word = (uintptr_t)&fq_types[type];
    memcpy(v->b + 24, &word, 8);
}
static void fq_int(sfr_variant *v, int x) { fq_make(v, FQ_INT, &x, sizeof x); }
static void fq_string(sfr_variant *v, const struct sfr_qstring *s) { fq_make(v, FQ_STRING, s, sizeof *s); }
static void fq_meta(sfr_variant *v, const void *type, const void *value) { assert(type == &fq_types[FQ_ULONG]); fq_make(v, FQ_ULONG, value, 8); }
static void fq_free(sfr_variant *v) { memset(v, 0xa5, sizeof *v); }
static const void *fq_type(const sfr_variant *v) { return (const void *)(quad(v->b + 24) & ~(uint64_t)3); }
static void *fq_assign(void *to, const sfr_variant *from) { return memcpy(to, from, sizeof *from); }
static size_t fq_hash(intptr_t n, const uint16_t *s, size_t seed) {
    size_t h = 14695981039346656037u ^ seed;
    while (n--) h = (h ^ *s++) * 1099511628211u;
    return h;
}
static void *fake_qt_symbol(const char *name) {
    static const struct { const char *name; void *at; } all[] = {
        {"_ZN8QVariantC1Ei", fq_int}, {"_ZN8QVariantC1ERK7QString", fq_string}, {"_ZN8QVariantD1Ev", fq_free}, {"_ZNK8QVariant8metaTypeEv", fq_type},
        {"_ZN9QtPrivate25QMetaTypeInterfaceWrapperI7QStringE8metaTypeE", (void *)&fq_types[FQ_STRING]}, {"_ZN8QVariantC1E9QMetaTypePKv", fq_meta},
        {"_ZN9QtPrivate25QMetaTypeInterfaceWrapperImE8metaTypeE", (void *)&fq_types[FQ_ULONG]}, {"_ZN8QVariantaSERKS_", fq_assign}, {"_Z5qHash11QStringViewm", fq_hash}};
    for (size_t i = 0; i < sizeof all / sizeof *all; i++)
        if (!strcmp(all[i].name, name)) return all[i].at;
    return NULL;
}

// An item of Engine's list model: its roles map is at +0x40.
struct fq_item { uchar before[0x40]; sfr_variant role[16]; uint32_t have; };
static sfr_variant fq_role_data(const void *item, int role) {
    const struct fq_item *it = item;
    sfr_variant v = {{0}};
    v.b[24] = 2; // a null variant
    return it->have >> role & 1 ? it->role[role] : v;
}
static void *fq_roles_at(void *roles, const int *role) {
    struct fq_item *it = (struct fq_item *)((char *)roles - 0x40);
    it->have |= 1u << *role;
    return &it->role[*role];
}
static struct fq_item *fq_made;
static void fq_ctor(void *item, void *roles, void *parent) { (void)parent; memcpy(item, roles, sizeof(struct fq_item)); fq_made = item; }
struct fq_model { uchar before[0x10]; void *root; }; // Engine's list model keeps its root item at +0x10
static int fq_set_data(void *model, const void *index, const sfr_variant *value, int role) {
    if (!((const struct fq_model *)model)->root) return 0; // as itemFromIndex: an emptied list has no items
    struct fq_item *it = *(struct fq_item *const *)((const char *)index + 8);
    if (!it) return 0;
    *(sfr_variant *)fq_roles_at((char *)it + 0x40, &role) = *value;
    return 1;
}

static void test_stems_row_az04(const char *filename) {
    // Engine's own getter, run: it takes the roles from +0x40 and returns its QVariant through x8. Without roles: a null one.
    size_t len;
    uchar *image = map_image(filename, &len);
    uchar item[0x80] = {0};
    sfr_variant v;
    memset(&v, 0xee, sizeof v);
    assert(!mprotect(image, len, PROT_READ | PROT_EXEC));
    sfr_role_data = (sfr_variant (*)(const void *, int))(uintptr_t)(image + RB_ROLE_DATA);
    sfr_get64(&v, item, 0);
    assert(!quad(v.b) && !quad(v.b + 8) && !quad(v.b + 16) && quad(v.b + 24) == 2);
    munmap(image, len);

    sfr_role_data = fq_role_data, sfr_roles_at = fq_roles_at;
    sfr_qt.get = sfr_get64, sfr_qt.set = sfr_set64;
    sfr_ctor_original = fq_ctor, sfr_set_data_original = fq_set_data;
    assert(sfr_qt_ready());
    struct fq_item from = {.have = 0}, made;
    const struct sfr_qstring marker = {NULL, sfr_marker, SFR_MARKER_LEN}, other = {NULL, (const uint16_t[]){'S', 'e', 't'}, 3};
    fq_string(&from.role[SFR_NAME_ROLE], &marker), fq_string(&from.role[SFR_TITLE_ROLE], &marker), fq_int(&from.role[SFR_TYPE_ROLE], 3), fq_int(&from.role[10], 13);
    from.have = 1u << SFR_NAME_ROLE | 1u << SFR_TITLE_ROLE | 1u << SFR_TYPE_ROLE | 1u << 10;
    // The bridge's marker becomes Engine's Stems list as it is made, and stays it when Engine writes the row back.
    sfr_ctor_hook64(&made, &from, NULL);
    struct fq_model list = {.root = &made};
    const struct { int row, column; void *item; const void *model; } index = {0, 0, &made, &list}, nowhere = {-1, -1, NULL, NULL};
    for (int pass = 0; pass < 2; pass++) {
        const struct sfr_qstring *s = (const void *)made.role[SFR_TITLE_ROLE].b;
        assert(get32(made.role[SFR_TYPE_ROLE].b) == SFR_STEMS_TYPE && s->size == SFR_TITLE_LEN && !memcmp(s->ptr, sfr_title, 2 * SFR_TITLE_LEN));
        assert(quad(made.role[SFR_TITLE_HASH_ROLE].b) == fq_hash(SFR_TITLE_LEN, sfr_title, 0) && fq_type(&made.role[SFR_TITLE_HASH_ROLE]) == &fq_types[FQ_ULONG]);
        assert(get32(made.role[10].b) == 13 && ((const struct sfr_qstring *)(const void *)made.role[SFR_NAME_ROLE].b)->size == SFR_MARKER_LEN);
        assert(sfr_set_data_hook(&list, &index, &from.role[SFR_TITLE_ROLE], SFR_TITLE_ROLE) == 1 && sfr_set_data_hook(&list, &index, &from.role[SFR_TYPE_ROLE], SFR_TYPE_ROLE) == 1);
        assert(sfr_set_data_hook(&list, &index, &from.role[10], 10) == 1 && !sfr_set_data_hook(&list, &nowhere, &from.role[10], 10));
    }
    // A DJ's own list keeps its name and type.
    fq_string(&from.role[SFR_NAME_ROLE], &other), fq_string(&from.role[SFR_TITLE_ROLE], &other);
    sfr_ctor_hook64(&made, &from, NULL);
    assert(get32(made.role[SFR_TYPE_ROLE].b) == 3 && !(made.have >> SFR_TITLE_HASH_ROLE & 1));
    assert(sfr_set_data_hook(&list, &index, &from.role[SFR_TYPE_ROLE], SFR_TYPE_ROLE) == 1 && get32(made.role[SFR_TYPE_ROLE].b) == 3);
    // The drive is pulled while a row of it is being edited: the list is emptied, the index still holds the freed item.
    void *freed = mmap(NULL, 4096, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    const struct { int row, column; void *item; const void *model; } old = {0, 0, freed, &list};
    list.root = NULL;
    assert(freed != MAP_FAILED && !sfr_set_data_hook(&list, &old, &from.role[SFR_TITLE_ROLE], SFR_TITLE_ROLE));
    munmap(freed, 4096);
    puts("AZ04 rekordbox: an index of an emptied list is not followed: PASS");
    rb_reset();
    puts("AZ04 rekordbox: the folders' marker row is Engine's Stems list, any other list is left alone: PASS");
}

#include "test_rekordbox_file.h"
#include "test_rekordbox_wave.h"

int main(int argc, char **argv) {
    // 5.4.0.1 targets the official 5.4.0 base only: the one AZ04 build is 5.4.0-az04.
    assert(sizeof engine_builds / sizeof *engine_builds == 1 && !strcmp(engine_builds[0].name, "5.4.0-az04"));
    test_thread_policy();
    test_resources();
    test_a64_trampoline();
    test_rekordbox_threads_az04();
    test_collision();
    test_led();
    test_led_replay_on_engine_thread();
    test_stems_processor_fallback();
    test_vendor_update_dns_az04();
    test_dsp_event_guards();
    test_output_eq_az04();
    rbw_setup();
    test_rekordbox_guard();
    test_rekordbox_wave();
    for (int i = 1; i < argc; i++) { test_engine(argv[i]); test_lane_c_az04_decisions(); test_px_az04_stock(argv[i]); test_reverb_az04_stock(argv[i]); test_az04_stream_replay_a64(); test_rec_stream(argv[i]); test_instant_double_track_length(argv[i]); test_sqlite(argv[i]); test_rekordbox_analysis_az04(argv[i]); test_stems_binding_az04(argv[i]); test_rekordbox_sites_az04(argv[i]); test_rekordbox_row_az04(argv[i]); test_stems_row_az04(argv[i]); test_dsp(argv[i]); test_bt_send(argv[i]); test_shadow_follow_sites(argv[i]); test_drive_protect_az04(argv[i]); test_cfx(argv[i]); test_track_gain_az04(argv[i]); test_readonly_media_az04(argv[i]); test_jp24_lc6000_az04(argv[i]); test_overview_rgb_3band_az04(argv[i]); }
    const char *oa = getenv("AZ04_OFFLINE_ANALYZER");
    if (oa) test_offline_analyzer(oa);
    return 0;
}
