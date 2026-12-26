/* Sandbox-only. Never ship this library.
 * The gen-2 Engine exits with "TestApp" when its SoC identity check cannot read a deck's eFuse / OP-TEE service.
 * Stub that one predicate, as sclive-aux-hardware-fixture.c does, without changing the production hook. Each supported
 * Engine build is listed with its site, the original first two instructions and the architecture's replacement; the
 * build id and the original instructions are both required, and any other build exits 127, so a base change fails
 * loudly instead of patching a wrong address. Production hooks keep the check.
 *
 * Sites (file offset == virtual address, PIE base added at run time). The predicate has the same shape in both builds
 * (strd prologue, 740-byte frame, one direct caller whose zero result leads to the TestApp exit); the 5.4.0 site was
 * found by matching that prologue and frame in the 5.4.0 armhf Engine and its single caller:
 *   5.3.0-sclive4  build id b946c3b8...  predicate 0x3a6794, caller 0x195bc8
 *   5.4.0          build id 1e672e73...  predicate 0x3d6df4, caller 0x1a2558
 *   5.4.0-az04     build id aa7f6cc4...  predicate 0x5814e0, caller 0x407fa8
 */
#define _GNU_SOURCE
#ifndef CC_FIT_ENGINE_PATH  /* only the tests build with another path, to run the fixture on a test program */
#define CC_FIT_ENGINE_PATH "/usr/Engine/Engine"
#endif
#include <link.h>
#include <stdint.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

struct engine_build {
    unsigned char build_id[20];
    uintptr_t site;
    uint32_t expected[2];
    uint32_t replacement[2];
};

static const struct engine_build builds[] = {
    { {0xb9,0x46,0xc3,0xb8,0xd9,0x9d,0x32,0x99,0x8c,0x81,0x97,0xd5,0xdc,0x90,0x5a,0x6b,0xdd,0xaa,0x5d,0x2f},
      0x3a6794, {0xe16d42f4, 0xe3031e54}, {0xe3a00001, 0xe12fff1e} },  /* strd r4, [sp, #-36]!; movw r1, #0x3e54 */
    { {0x1e,0x67,0x2e,0x73,0x5d,0xea,0xef,0x5f,0x96,0xf6,0x6a,0x89,0xbd,0x0c,0x22,0xfc,0x79,0x42,0xf4,0x7a},
      0x3d6df4, {0xe16d42f4, 0xe3011971}, {0xe3a00001, 0xe12fff1e} },  /* strd r4, [sp, #-36]!; movw r1, #0x1971 */
    { {0xaa,0x7f,0x6c,0xc4,0xb0,0x63,0x96,0xd6,0x9a,0x49,0x8e,0x5e,0x02,0x28,0x64,0x9a,0xd5,0x8f,0x97,0x29},
      0x5814e0, {0xd503233f, 0xd10643ff}, {0x52800020, 0xd65f03c0} },  /* paciasp; sub sp, sp, #0x190 */
};

static uintptr_t base;
static const struct engine_build *found;

static void refuse(const char *why) {  /* the gate log shows why the Engine is gone, not just that it is */
    static const char head[] = "cc-fit-identity: ";
    (void)!write(2, head, sizeof head - 1);
    (void)!write(2, why, strlen(why));
    (void)!write(2, "\n", 1);
    _exit(127);
}

static int identify(struct dl_phdr_info *i, size_t size, void *unused) {
    (void)size; (void)unused;
    for (unsigned p = 0; p < i->dlpi_phnum; p++) {
        const ElfW(Phdr) *h = i->dlpi_phdr + p;
        if (h->p_type != PT_NOTE) continue;
        const unsigned char *n = (void *)(i->dlpi_addr + h->p_vaddr), *end = n + h->p_memsz;
        while (n + sizeof(ElfW(Nhdr)) <= end) {
            const ElfW(Nhdr) *note = (void *)n;
            size_t names = (note->n_namesz + 3u) & ~3u, desc = (note->n_descsz + 3u) & ~3u;
            n += sizeof *note;
            if (names > (size_t)(end-n) || desc > (size_t)(end-n)-names) break;
            if (note->n_type == NT_GNU_BUILD_ID && note->n_namesz == 4 && note->n_descsz == 20 && !memcmp(n, "GNU", 4)) {
                for (size_t b = 0; b < sizeof builds / sizeof *builds; b++) {
                    if (!memcmp(n + names, builds[b].build_id, 20)) { base = i->dlpi_addr; found = &builds[b]; }
                }
            }
            n += names + desc;
        }
    }
    return 1;
}
__attribute__((constructor)) static void mock_identity(void) {
    char exe[256];
    ssize_t n = readlink("/proc/self/exe", exe, sizeof exe - 1);
    if (n <= 0) return;
    exe[n] = 0;
    if (strcmp(exe, CC_FIT_ENGINE_PATH)) return;
    dl_iterate_phdr(identify, NULL);
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    if (!base || !found) refuse("no table entry for this Engine build id");
    void *at = (void *)(base + found->site);
    if (memcmp(at, found->expected, sizeof found->expected)) refuse("the original instructions differ at the site");
    void *start = (void *)((uintptr_t)at & ~(page - 1));
    if (mprotect(start, page, PROT_READ | PROT_WRITE)) refuse("mprotect to read-write failed");
    memcpy(at, found->replacement, sizeof found->replacement);
    if (mprotect(start, page, PROT_READ | PROT_EXEC)) refuse("mprotect back to read-execute failed");
    __builtin___clear_cache(at, (char *)at + sizeof found->replacement);
}
