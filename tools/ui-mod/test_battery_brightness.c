// Native C regression test for #350 (battery-boot screen brightness stuck at max).
//
// Build & run on armhf / aarch64 with 32-bit EL0:
//   arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -Ideps
//     tools/ui-mod/test_battery_brightness.c -ldl -lpthread -lm -o /tmp/test_battery_brightness
//   /tmp/test_battery_brightness
//     /path/to/engine-5.4.0-gen1 /path/to/engine-5.4.0-sclive4

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"

#include <assert.h>
#include <elf.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>

#if !defined(__aarch64__)

static struct {
    int power_ctor_calls;
    int set_on_ac_calls;
    uint32_t last_on_ac;
    uint32_t on_ac_history[8];
    int set_ac_calls;
    int set_batt_calls;
    uint8_t sbc_on_ac_during_set_ac;
    uint8_t fake_sbc[32];
} g_spy;

static void spy_power_ctor(void *self, void *parent, uint32_t has_battery, uintptr_t a3, uintptr_t a4) {
    (void)self;
    (void)parent;
    (void)has_battery;
    (void)a3;
    (void)a4;
    g_spy.power_ctor_calls++;
}

static void spy_set_on_ac(void *sbc_iface, uint32_t on_ac) {
    if (g_spy.set_on_ac_calls < 8)
        g_spy.on_ac_history[g_spy.set_on_ac_calls] = on_ac;
    g_spy.set_on_ac_calls++;
    g_spy.last_on_ac = on_ac;
    ((uint8_t *)sbc_iface)[17] = (uint8_t)(on_ac ? 1 : 0);
}

static void spy_set_ac_brightness(void *sbc_iface, uint32_t a1, uint32_t a2) {
    (void)a1;
    (void)a2;
    g_spy.sbc_on_ac_during_set_ac = ((const uint8_t *)sbc_iface)[17];
    g_spy.set_ac_calls++;
}

static void spy_set_batt_brightness(void *sbc_iface, uint32_t a1, uint32_t a2) {
    (void)sbc_iface;
    (void)a1;
    (void)a2;
    g_spy.set_batt_calls++;
}

static void reset_state(uint8_t initial_sbc_on_ac) {
    memset(&g_spy, 0, sizeof g_spy);
    g_spy.fake_sbc[17] = initial_sbc_on_ac;
    __atomic_store_n(&power_status_iface_ptr, NULL, __ATOMIC_RELEASE);
    __atomic_store_n(&sbc_iface_ptr, NULL, __ATOMIC_RELEASE);
    __atomic_store_n(&power_status_has_battery, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&sbc_ac_power_synced, 0, __ATOMIC_RELEASE);
}

static void write_stub(uintptr_t addr, const uint32_t prologue[2], uint32_t sp_undo, void *target) {
    uint32_t code[5] = {
        prologue[0],
        prologue[1],
        sp_undo ? sp_undo : 0xe1a00000u, /* nop if no stack frame undo needed */
        0xe51ff004u,
        (uint32_t)(uintptr_t)target,
    };
    memcpy((void *)addr, code, sizeof code);
    __builtin___clear_cache((char *)addr, (char *)addr + sizeof code);
}

static void verify_elf_sites(const char *path) {
    int fd = open(path, O_RDONLY);
    assert(fd >= 0);
    struct stat st;
    assert(fstat(fd, &st) == 0);
    void *map = mmap(NULL, (size_t)st.st_size, PROT_READ, MAP_PRIVATE, fd, 0);
    close(fd);
    assert(map != MAP_FAILED);

    const Elf32_Ehdr *eh = (const Elf32_Ehdr *)map;
    assert(memcmp(eh->e_ident, ELFMAG, SELFMAG) == 0);
    assert(eh->e_machine == EM_ARM);
    const Elf32_Phdr *ph = (const Elf32_Phdr *)((const char *)map + eh->e_phoff);

    uint8_t build_id[20];
    int has_id = 0;
    for (int p = 0; p < eh->e_phnum && !has_id; p++) {
        if (ph[p].p_type != PT_NOTE) continue;
        uint32_t off = ph[p].p_offset;
        uint32_t end = off + ph[p].p_filesz;
        while (off + sizeof(Elf32_Nhdr) <= end) {
            const Elf32_Nhdr *nh = (const Elf32_Nhdr *)((const char *)map + off);
            uint32_t name_off = off + sizeof(Elf32_Nhdr);
            uint32_t desc_off = name_off + ((nh->n_namesz + 3u) & ~3u);
            uint32_t next_off = desc_off + ((nh->n_descsz + 3u) & ~3u);
            if (next_off > end) break;
            if (nh->n_type == NT_GNU_BUILD_ID && nh->n_namesz == 4 &&
                memcmp((const char *)map + name_off, "GNU", 4) == 0 && nh->n_descsz == 20) {
                memcpy(build_id, (const char *)map + desc_off, 20);
                has_id = 1;
                break;
            }
            off = next_off;
        }
    }
    assert(has_id);

    const struct engine_build *matched = NULL;
    for (size_t i = 0; i < sizeof engine_builds / sizeof engine_builds[0]; i++) {
        const struct engine_build *b = &engine_builds[i];
        if (memcmp(b->id, build_id, 20) == 0) {
            matched = b;
            break;
        }
    }
    assert(matched != NULL);

    static const uint32_t stock_power_ctor[2] = {0xe16d42f4u, 0xe1cd60f8u};
    static const uint32_t stock_sbc_setter[2] = {0xe16d41f0u, 0xe58db008u};
    static const uint32_t stock_set_on_ac[2] = {0xe5d03011u, 0xe1530001u};

    const struct {
        const char *label;
        uint32_t vma;
        const uint32_t *expected;
    } checks[4] = {
        {"power_status_ctor_fn", matched->power_status_ctor_fn, stock_power_ctor},
        {"sbc_set_on_ac_power_fn", matched->sbc_set_on_ac_power_fn, stock_set_on_ac},
        {"sbc_set_ac_brightness_fn", matched->sbc_set_ac_brightness_fn, stock_sbc_setter},
        {"sbc_set_battery_brightness_fn", matched->sbc_set_battery_brightness_fn, stock_sbc_setter},
    };
    for (size_t i = 0; i < 4; i++) {
        assert(checks[i].vma != 0);
        int found = 0;
        for (int p = 0; p < eh->e_phnum; p++) {
            if (ph[p].p_type != PT_LOAD) continue;
            if (checks[i].vma >= ph[p].p_vaddr && checks[i].vma + 8 <= ph[p].p_vaddr + ph[p].p_filesz) {
                uint32_t off = ph[p].p_offset + (checks[i].vma - ph[p].p_vaddr);
                assert(memcmp((const char *)map + off, checks[i].expected, 8) == 0);
                found = 1;
                break;
            }
        }
        assert(found);
        printf("ELF %s (%s): %s @ 0x%x OK\n", path, matched->name, checks[i].label, checks[i].vma);
    }
    munmap(map, (size_t)st.st_size);
}

int main(int argc, char **argv) {
    for (int i = 1; i < argc; i++) {
        verify_elf_sites(argv[i]);
    }

    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    uint8_t *fake_text = mmap(NULL, page, PROT_READ | PROT_WRITE | PROT_EXEC,
                              MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(fake_text != MAP_FAILED);

    struct engine_build fake_build = {
        .name = "test-battery-brightness",
        .power_status_ctor_fn = 0x100,
        .sbc_set_on_ac_power_fn = 0x120,
        .sbc_set_ac_brightness_fn = 0x140,
        .sbc_set_battery_brightness_fn = 0x160,
    };
    build = &fake_build;

    static const uint32_t stock_power_ctor[2] = {0xe16d42f4u, 0xe1cd60f8u};
    static const uint32_t stock_sbc_setter[2] = {0xe16d41f0u, 0xe58db008u};
    static const uint32_t stock_set_on_ac[2] = {0xe5d03011u, 0xe1530001u};

    write_stub((uintptr_t)(fake_text + fake_build.power_status_ctor_fn), stock_power_ctor, 0xe28dd024u /* add sp, sp, #36 */, (void *)spy_power_ctor);
    write_stub((uintptr_t)(fake_text + fake_build.sbc_set_on_ac_power_fn), stock_set_on_ac, 0, (void *)spy_set_on_ac);
    write_stub((uintptr_t)(fake_text + fake_build.sbc_set_ac_brightness_fn), stock_sbc_setter, 0xe28dd010u /* add sp, sp, #16 */, (void *)spy_set_ac_brightness);
    write_stub((uintptr_t)(fake_text + fake_build.sbc_set_battery_brightness_fn), stock_sbc_setter, 0xe28dd010u /* add sp, sp, #16 */, (void *)spy_set_batt_brightness);

    /* Ensure fake_text is RX just like real .text before install_battery_brightness_fix. */
    assert(mprotect(fake_text, page, PROT_READ | PROT_EXEC) == 0);
    install_battery_brightness_fix((uintptr_t)fake_text, page);

    uint8_t fake_iface[32];
    uint8_t fake_psc[64];
    memset(fake_iface, 0, sizeof fake_iface);
    memset(fake_psc, 0, sizeof fake_psc);
    *(void **)(fake_psc + 24) = fake_iface;

    power_status_ctor_fn_t psc_ctor = (power_status_ctor_fn_t)(fake_text + fake_build.power_status_ctor_fn);
    sbc_set_on_ac_power_fn_t sbc_on_ac = (sbc_set_on_ac_power_fn_t)(fake_text + fake_build.sbc_set_on_ac_power_fn);
    sbc_set_brightness_fn_t sbc_set_ac = (sbc_set_brightness_fn_t)(fake_text + fake_build.sbc_set_ac_brightness_fn);
    sbc_set_brightness_fn_t sbc_set_batt = (sbc_set_brightness_fn_t)(fake_text + fake_build.sbc_set_battery_brightness_fn);

    /* Case A: Battery boot (hasSuperCap=0, iface[12]=hasBattery=1, iface[13]=onAc=0), startup calls setOnAcPower(1). */
    reset_state(1);
    fake_iface[12] = 1;
    fake_iface[13] = 0;
    psc_ctor(fake_psc, NULL, 0, 0, 0);
    sbc_on_ac(g_spy.fake_sbc, 1);
    assert(g_spy.power_ctor_calls == 1);
    assert(g_spy.set_on_ac_calls == 1);
    assert(g_spy.last_on_ac == 0);
    assert(g_spy.fake_sbc[17] == 0);
    /* Subsequent AC plug-in must pass through unchanged. */
    sbc_on_ac(g_spy.fake_sbc, 1);
    assert(g_spy.set_on_ac_calls == 2);
    assert(g_spy.last_on_ac == 1);
    assert(g_spy.fake_sbc[17] == 1);

    /* Case B: Battery boot where setAcBrightness runs before setOnAcPower (real NH10/JP11S order!). */
    reset_state(1);
    fake_iface[12] = 1;
    fake_iface[13] = 0;
    psc_ctor(fake_psc, NULL, 0, 0, 0);
    sbc_set_ac(g_spy.fake_sbc, 100, 0);
    assert(g_spy.set_on_ac_calls == 1);
    assert(g_spy.last_on_ac == 0);
    assert(g_spy.sbc_on_ac_during_set_ac == 0);
    assert(g_spy.fake_sbc[17] == 0);
    sbc_set_batt(g_spy.fake_sbc, 50, 0);
    assert(g_spy.set_batt_calls == 1);
    assert(g_spy.set_on_ac_calls == 1);

    /* Case C: AC boot on battery unit (hasSuperCap=0, iface[12]=hasBattery=1, iface[13]=onAc=1). */
    reset_state(1);
    fake_iface[12] = 1;
    fake_iface[13] = 1;
    psc_ctor(fake_psc, NULL, 0, 0, 0);
    sbc_on_ac(g_spy.fake_sbc, 1);
    assert(g_spy.set_on_ac_calls == 1);
    assert(g_spy.last_on_ac == 1);
    assert(g_spy.fake_sbc[17] == 1);

    /* Case D: Non-battery supercap unit (SC5000/PRIME 4: hasSuperCap=1, iface[12]=hasBattery=0, iface[13]=0). */
    reset_state(1);
    fake_iface[12] = 0;
    fake_iface[13] = 0;
    psc_ctor(fake_psc, NULL, 1, 0, 0);
    sbc_on_ac(g_spy.fake_sbc, 1);
    assert(g_spy.set_on_ac_calls == 1);
    assert(g_spy.last_on_ac == 1);
    assert(g_spy.fake_sbc[17] == 1);

    /* Case E: Reverse init order — setAcBrightness runs before PowerStatusControl ctor. */
    reset_state(1);
    fake_iface[12] = 1;
    fake_iface[13] = 0;
    sbc_set_ac(g_spy.fake_sbc, 100, 0);
    assert(g_spy.set_on_ac_calls == 0);
    assert(g_spy.fake_sbc[17] == 1);
    psc_ctor(fake_psc, NULL, 0, 0, 0);
    assert(g_spy.set_on_ac_calls == 1);
    assert(g_spy.last_on_ac == 0);
    assert(g_spy.fake_sbc[17] == 0);

    /* Case F: Partial prologue mismatch fails closed without patching any site. */
    uint8_t *bad_text = mmap(NULL, page, PROT_READ | PROT_WRITE | PROT_EXEC,
                             MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(bad_text != MAP_FAILED);
    write_stub((uintptr_t)(bad_text + fake_build.power_status_ctor_fn), stock_power_ctor, 0xe28dd024u, (void *)spy_power_ctor);
    write_stub((uintptr_t)(bad_text + fake_build.sbc_set_on_ac_power_fn), stock_set_on_ac, 0, (void *)spy_set_on_ac);
    write_stub((uintptr_t)(bad_text + fake_build.sbc_set_ac_brightness_fn), stock_sbc_setter, 0xe28dd010u, (void *)spy_set_ac_brightness);
    uint32_t wrong_prologue[2] = {0xe1a00000u, 0xe1a00000u};
    write_stub((uintptr_t)(bad_text + fake_build.sbc_set_battery_brightness_fn), wrong_prologue, 0, (void *)spy_set_batt_brightness);
    assert(mprotect(bad_text, page, PROT_READ | PROT_EXEC) == 0);
    install_battery_brightness_fix((uintptr_t)bad_text, page);
    assert(((const uint32_t *)(bad_text + fake_build.power_status_ctor_fn))[0] == stock_power_ctor[0]);
    assert(((const uint32_t *)(bad_text + fake_build.sbc_set_on_ac_power_fn))[0] == stock_set_on_ac[0]);
    assert(((const uint32_t *)(bad_text + fake_build.sbc_set_ac_brightness_fn))[0] == stock_sbc_setter[0]);
    munmap(bad_text, page);

    /* Case G: Post-sync calls must return before touching cached PowerStatusMonitorPrivate*. */
    reset_state(1);
    fake_iface[12] = 1;
    fake_iface[13] = 0;
    psc_ctor(fake_psc, NULL, 0, 0, 0);
    sbc_set_ac(g_spy.fake_sbc, 100, 0);
    assert(g_spy.fake_sbc[17] == 0);
    /* Poison cached pointer (simulating teardown/UAF); later calls must never dereference it. */
    __atomic_store_n(&power_status_iface_ptr, (void *)(uintptr_t)0x1, __ATOMIC_RELEASE);
    sbc_set_ac(g_spy.fake_sbc, 80, 0);
    sbc_set_batt(g_spy.fake_sbc, 40, 0);
    sbc_on_ac(g_spy.fake_sbc, 1);
    assert(g_spy.fake_sbc[17] == 1);
    __atomic_store_n(&power_status_iface_ptr, NULL, __ATOMIC_RELEASE);

    munmap(fake_text, page);
    printf("test_battery_brightness: PASS\n");
    return 0;
}

#else
int main(void) {
    printf("test_battery_brightness: skipped on aarch64\n");
    return 0;
}
#endif
