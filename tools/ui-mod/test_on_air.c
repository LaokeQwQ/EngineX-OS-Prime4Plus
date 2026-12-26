/* On Air Mode: the platter takes the deck's colour at a fifth of the channel fader's way (#585; install_on_air in engine_ui_hook.c).
 *
 * In the stock 5.4.0 Engines: the number is where the table says, one instruction reads it and nothing else does, and the hook changes those bytes and no others.
 * When the platter changes its colour is looked at in the real Engine, tools/az01-packer/dvs-onair-check.py.
 *
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_on_air.c -ldl -lpthread -lm -o t && ./t <engine-5.4.0-az04>
 *   arm-linux-gnueabihf-gcc -std=gnu11 -O2 -Wall -Wextra -Werror -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard \
 *       tools/ui-mod/test_on_air.c -ldl -lpthread -lm -o t && ./t <engine-5.4.0-gen1> <engine-5.4.0-sclive4> */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"
#include <assert.h>
#include <sys/mman.h>
#include "test_engine_image.h"

/* What Engine makes of steps 24, 25 and 51, 52 of the fader's 127 (measured in the real Engine of PRIME 4 and PRIME 4 G2; 25 is a fifth of the way, the official light comes at 52).
 * An X1800 or X1850 tells a player its level, behind its own curve and the crossfader, in hundredths and cut off: 0.01 is the first thing that is not silence. */
static const float step24 = 0.00734f, step25 = 0.00848f, step51 = 0.09894f, step52 = 0.10485f, mixers_first = 0.01f;

static char conf[] = "/tmp/on-air-XXXXXX";
static uintptr_t base;
static const struct engine_build *b;

static float limit(void) { /* what Engine compares the channel's level with */
    const uint32_t *p = (const uint32_t *)(base + b->on_air_at);
    uint32_t v = p[0];
    float f;
#if defined(__aarch64__)
    assert((p[0] & 0xffe0001fu) == 0x52800000u && (p[1] & 0xffe0001fu) == 0x72a00000u); /* mov w0, #low; movk w0, #high, lsl #16 */
    v = ((p[0] >> 5) & 0xffffu) | ((p[1] >> 5) & 0xffffu) << 16;
#endif
    memcpy(&f, &v, sizeof f);
    return f;
}

/* How many instructions read the number. A load reaches 1,020 (vldr), 255 (ldrd) or 4,095 bytes (ldr) from its own address + 8, before the number or behind it; one of eight bytes
 * reads it from four bytes further down, too. An instruction that only makes its address counts as well, and so does a pointer to it anywhere in the program. */
static int readers(size_t size) {
#if defined(__aarch64__)
    (void)size;
    return 1; /* the number is in the instructions themselves */
#else
    int n = 0;
    const uintptr_t number = base + b->on_air_at;
    for (uintptr_t at = number - 4096 - 8; at <= number + 4096; at += 4) {
        const uint32_t w = *(const uint32_t *)at;
        const int32_t away = (int32_t)(number - (at + 8)), sign = w & 0x00800000u ? 1 : -1;
        const int32_t vldr = sign * (int32_t)((w & 255u) * 4), ldr = sign * (int32_t)(w & 4095u), ldrd = sign * (int32_t)((w >> 4 & 0xf0u) | (w & 15u));
        if ((w & 0x0f3f0f00u) == 0x0d1f0a00u) n += vldr == away;                                     /* vldr sN, [pc, #+-n] */
        else if ((w & 0x0f3f0f00u) == 0x0d1f0b00u) n += vldr == away || vldr == away - 4;            /* vldr dN */
        else if ((w & 0x0f7f0000u) == 0x051f0000u) n += ldr == away;                                 /* ldr rN */
        else if ((w & 0x0f7f00f0u) == 0x014f00d0u) n += ldrd == away || ldrd == away - 4;            /* ldrd */
        else if ((w & 0x0fff0000u) == 0x028f0000u || (w & 0x0fff0000u) == 0x024f0000u) {             /* add or sub rN, pc, #n */
            const uint32_t turn = (w >> 8 & 15u) * 2, v = turn ? (w & 255u) >> turn | (w & 255u) << (32 - turn) : w & 255u;
            const int32_t to = (w & 0x00800000u ? 1 : -1) * (int32_t)v;
            n += to == away || to == away - 4;
        }
    }
    for (size_t i = 0; i + 4 <= size; i += 4) n += *(const uintptr_t *)(base + i) == number;
    return n;
#endif
}

static void check(const char *path) {
    base = load_engine(path, &b);
    const size_t page = (size_t)getpagesize();
    const Ehdr *eh = (const Ehdr *)base;
    const Phdr *ph = (const Phdr *)(base + eh->e_phoff);
    size_t size = 0;
    for (int i = 0; i < eh->e_phnum; i++) if (ph[i].p_type == PT_LOAD && (ph[i].p_flags & PF_X)) size = ph[i].p_vaddr + ph[i].p_filesz;
    assert(size > b->on_air_at + 8u);
    char *was = malloc(size);
    assert(was);
    memcpy(was, (const void *)base, size);
    assert(limit() == 0.1f && readers(size) == 1);
    assert(step51 < limit() && step52 >= limit()); /* official: 41 % of the way */

    select_build(b);
    FILE *f = fopen(conf, "w"); assert(f); fputs("on-air\n", f); fclose(f);
    hf_path = conf; hf_reload();
    install_on_air(base, page);
    assert(!memcmp(was, (const void *)base, size)); /* switched off: as stock */

    unlink(conf); hf_reload();
    uint32_t *number = (uint32_t *)(base + b->on_air_at), kept = *number; /* another program than the one that was looked at: left alone */
    assert(!mprotect((void *)((uintptr_t)number & ~(page - 1)), 2 * page, PROT_READ | PROT_WRITE));
    *number ^= 0x20u;
    install_on_air(base, page);
    assert(*number == (kept ^ 0x20u));
    assert(!mprotect((void *)((uintptr_t)number & ~(page - 1)), 2 * page, PROT_READ | PROT_WRITE));
    *number = kept;

    install_on_air(base, page);
    if (!(step24 < limit() && step25 >= limit())) { fprintf(stderr, "FAIL %s: the platter changes its colour at a level of %g, not at a fifth of the fader's way\n", b->name, limit()); exit(1); }
    assert(mixers_first >= limit() && limit() > 0); /* a closed fader stays grey */
    size_t changed = 0;
    for (size_t i = 0; i < size; i++) if (was[i] != ((const char *)base)[i]) { assert(i >= b->on_air_at && i < b->on_air_at + (sizeof(void *) == 8 ? 8u : 4u)); changed++; }
    assert(changed);
    free(was);
    printf("PASS %s: colour from %g on, was 0.1; %zu bytes changed\n", b->name, limit(), changed);
}

int main(int argc, char **argv) {
    assert(argc > 1);
    int fd = mkstemp(conf);
    assert(fd >= 0);
    close(fd);
    for (int i = 1; i < argc; i++) check(argv[i]);
    unlink(conf);
    return 0;
}
