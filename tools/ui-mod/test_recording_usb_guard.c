/* Recording slow-USB stop/overrun livelock guard unit & binary-anchor test.
 *
 * Build & run on ARM build host (native aarch64 and armhf):
 *   gcc -std=gnu11 -O2 -Wall -Wextra -Werror -U_FORTIFY_SOURCE tools/ui-mod/test_recording_usb_guard.c -ldl -lpthread -lm -o /tmp/test_rec_guard_64
 *   /tmp/test_rec_guard_64 $ENGINEX_LAB/re-library/inputs/engine-5.4.0-az04
 *   arm-linux-gnueabihf-gcc -std=gnu11 -O2 -Wall -Wextra -Werror -U_FORTIFY_SOURCE tools/ui-mod/test_recording_usb_guard.c -ldl -lpthread -lm -o /tmp/test_rec_guard_32
 *   /tmp/test_rec_guard_32 $ENGINEX_LAB/re-library/inputs/engine-5.4.0-gen1 \
 *                          $ENGINEX_LAB/re-library/inputs/engine-5.4.0-sclive4
 */
#define _GNU_SOURCE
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

static char tmpdir[] = "/tmp/rec-guard-test-XXXXXX";
static char board_file[sizeof tmpdir + 32];
static char conf_file[sizeof tmpdir + 32];

static void write_text(const char *path, const char *text) {
    FILE *f = fopen(path, "w");
    assert(f);
    fputs(text, f);
    fclose(f);
}

static void set_board(const char *code) {
    write_text(board_file, code);
    product_code_path = board_file;
}

static void set_disable_conf(const char *text) {
    if (text) write_text(conf_file, text);
    else unlink(conf_file);
    hf_path = conf_file;
    hf_reload();
}

/* Map an ELF binary laid out by PT_LOAD p_vaddr so base + VMA resolves identically to runtime,
 * and apply the single RELATIVE relocation at build->recorder_writer_slot. */
struct mapped_elf {
    uchar *base;
    size_t span;
    ElfW(Phdr) *phdrs;
    uint16_t phnum;
};

static struct mapped_elf load_elf_vma(const char *path) {
    int fd = open(path, O_RDONLY);
    assert(fd >= 0);
    struct stat st;
    assert(fstat(fd, &st) == 0);
    uchar *raw = mmap(NULL, (size_t)st.st_size, PROT_READ, MAP_PRIVATE, fd, 0);
    assert(raw != MAP_FAILED);
    close(fd);

    const ElfW(Ehdr) *eh = (const ElfW(Ehdr) *)raw;
    const ElfW(Phdr) *ph = (const ElfW(Phdr) *)(raw + eh->e_phoff);
    size_t max_vaddr = 0;
    for (uint16_t i = 0; i < eh->e_phnum; i++) {
        if (ph[i].p_type == PT_LOAD) {
            size_t end = (size_t)(ph[i].p_vaddr + ph[i].p_memsz);
            if (end > max_vaddr) max_vaddr = end;
        }
    }
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    size_t span = (max_vaddr + page - 1u) & ~(page - 1u);
    uchar *base = mmap(NULL, span, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(base != MAP_FAILED);
    for (uint16_t i = 0; i < eh->e_phnum; i++) {
        if (ph[i].p_type == PT_LOAD && ph[i].p_filesz > 0) {
            memcpy(base + ph[i].p_vaddr, raw + ph[i].p_offset, (size_t)ph[i].p_filesz);
        }
    }
    uint16_t phnum = eh->e_phnum;
    ElfW(Phdr) *ph_copy = malloc((size_t)phnum * sizeof *ph_copy);
    assert(ph_copy);
    memcpy(ph_copy, ph, (size_t)phnum * sizeof *ph_copy);
    munmap(raw, (size_t)st.st_size);

    struct dl_phdr_info info = {
        .dlpi_addr = (ElfW(Addr))(uintptr_t)base,
        .dlpi_name = "",
        .dlpi_phdr = ph_copy,
        .dlpi_phnum = phnum,
    };
    uintptr_t found = 0;
    build = NULL;
    engine_base(&info, sizeof info, &found);
    assert(found == (uintptr_t)base && build != NULL);

    /* Apply the RELATIVE relocation on build->recorder_writer_slot just as ld.so does. */
    uintptr_t *slot = (uintptr_t *)(base + build->recorder_writer_slot);
    *slot = (uintptr_t)(base + build->recorder_writer_fn);

    struct mapped_elf m = {base, span, ph_copy, phnum};
    return m;
}

static void unload_elf_vma(struct mapped_elf *m) {
    munmap(m->base, m->span);
    free(m->phdrs);
}

static void verify_engine_binary(const char *path) {
    size_t page = (size_t)sysconf(_SC_PAGESIZE);

    /* 1. Verify on recording-capable console (JP21) with dsp-guards enabled:
     *    install_recorder_stop_guard patches vtable slot and redirects wav_write, and is idempotent. */
    struct mapped_elf m = load_elf_vma(path);
    uintptr_t base = (uintptr_t)m.base;
    uintptr_t *slot = (uintptr_t *)(base + build->recorder_writer_slot);
    uintptr_t writer_fn = base + build->recorder_writer_fn;
    uintptr_t wav_fn = base + build->recorder_wav_write_fn;
    uchar orig_wav_bytes[16];
    memcpy(orig_wav_bytes, (const void *)wav_fn, build->recorder_wav_write_prefix_size);
    assert(memcmp(orig_wav_bytes, build->recorder_wav_write_prefix, build->recorder_wav_write_prefix_size) == 0);

    set_board("JP21");
    set_disable_conf(NULL);
    sc_rec_writer_orig = NULL;
    sc_rec_wav_write_orig = NULL;
    install_recorder_stop_guard(base, page);
    assert(*slot == (uintptr_t)hook_recorder_writer_loop);
    assert(sc_rec_writer_orig == (sc_rec_writer_fn_t)writer_fn);
    assert(sc_rec_wav_write_orig != NULL);
    assert(memcmp((const void *)wav_fn, orig_wav_bytes, build->recorder_wav_write_prefix_size) != 0);

    /* Second call must be idempotent (slot already redirected). */
    sc_rec_wav_write_fn_t saved_tramp = sc_rec_wav_write_orig;
    install_recorder_stop_guard(base, page);
    assert(sc_rec_wav_write_orig == saved_tramp);
    assert(*slot == (uintptr_t)hook_recorder_writer_loop);
    unload_elf_vma(&m);

    /* 2. Standalone players (JP07, JP13) must stay completely untouched. */
    const char *players[2] = {"JP07", "JP13"};
    for (int i = 0; i < 2; i++) {
        m = load_elf_vma(path);
        base = (uintptr_t)m.base;
        slot = (uintptr_t *)(base + build->recorder_writer_slot);
        wav_fn = base + build->recorder_wav_write_fn;
        set_board(players[i]);
        set_disable_conf(NULL);
        install_recorder_stop_guard(base, page);
        assert(*slot == base + build->recorder_writer_fn);
        assert(memcmp((const void *)wav_fn, build->recorder_wav_write_prefix, build->recorder_wav_write_prefix_size) == 0);
        unload_elf_vma(&m);
    }

    /* 3. Disabling dsp-guards in hook-disable.conf must leave both sites untouched. */
    m = load_elf_vma(path);
    base = (uintptr_t)m.base;
    slot = (uintptr_t *)(base + build->recorder_writer_slot);
    wav_fn = base + build->recorder_wav_write_fn;
    set_board("JP21");
    set_disable_conf("dsp-guards\n");
    install_recorder_stop_guard(base, page);
    assert(*slot == base + build->recorder_writer_fn);
    assert(memcmp((const void *)wav_fn, build->recorder_wav_write_prefix, build->recorder_wav_write_prefix_size) == 0);
    unload_elf_vma(&m);

    /* 4. A single-byte prologue mismatch in wav_write must refuse without touching vtable slot. */
    m = load_elf_vma(path);
    base = (uintptr_t)m.base;
    slot = (uintptr_t *)(base + build->recorder_writer_slot);
    wav_fn = base + build->recorder_wav_write_fn;
    ((uchar *)wav_fn)[0] ^= 0xffu;
    set_board("JP21");
    set_disable_conf(NULL);
    install_recorder_stop_guard(base, page);
    assert(*slot == base + build->recorder_writer_fn);
    unload_elf_vma(&m);

    /* 5. A mismatched vtable slot must refuse without touching wav_write. */
    m = load_elf_vma(path);
    base = (uintptr_t)m.base;
    slot = (uintptr_t *)(base + build->recorder_writer_slot);
    wav_fn = base + build->recorder_wav_write_fn;
    *slot ^= 0x10u;
    set_board("JP21");
    set_disable_conf(NULL);
    install_recorder_stop_guard(base, page);
    assert(memcmp((const void *)wav_fn, build->recorder_wav_write_prefix, build->recorder_wav_write_prefix_size) == 0);
    unload_elf_vma(&m);

    printf("Recorder stop-guard binary verification %s (%s): PASS\n", build->name, path);
}

/* ---- Behavioral simulation exercising the real hook_recorder_writer_loop & hook_wav_write ---- */

struct sim_state {
    unsigned char dsp[0x400];
    unsigned char worker[64];
    struct sc_rec_ringbuf rb;
    unsigned char rb_storage[65536];
    int orig_wav_calls;
    int sleep_ms_per_write;
    int rotate_on_call;
    int split_triggered;
    int refill_while_recording;
    int max_iters;
    int iters;
    int use_hook;
};

static struct sim_state *g_sim;

static _Bool fake_orig_wav_write(void *wav, const void *samples, uint32_t count, uint32_t channels) {
    (void)wav; (void)samples; (void)count; (void)channels;
    g_sim->orig_wav_calls++;
    if (g_sim->sleep_ms_per_write > 0) {
        struct timespec ts = {0, (long)g_sim->sleep_ms_per_write * 1000000L};
        nanosleep(&ts, NULL);
    }
    if (g_sim->rotate_on_call > 0 && g_sim->orig_wav_calls == g_sim->rotate_on_call) return 0;
    return 1;
}

static void sim_push_packet(struct sim_state *s, size_t pkt_bytes) {
    assert(s->rb.used + pkt_bytes <= s->rb.cap);
    s->rb.write_pos = (s->rb.write_pos + pkt_bytes) % s->rb.cap;
    __atomic_fetch_add(&s->rb.used, pkt_bytes, __ATOMIC_RELEASE);
}

static void sim_write_all_available(struct sim_state *s) {
    const size_t pkt = 64;
    while (__atomic_load_n(&s->rb.used, __ATOMIC_ACQUIRE) > 0 && s->iters < s->max_iters) {
        s->iters++;
        /* Pop one packet as stock RecorderDsp::writeAllAvailable does. */
        size_t take = s->rb.used < pkt ? s->rb.used : pkt;
        s->rb.read_pos = (s->rb.read_pos + take) % s->rb.cap;
        __atomic_fetch_sub(&s->rb.used, take, __ATOMIC_ACQ_REL);

        /* Simulate RT audio producer pushing another packet whenever m_state == 2 && !m_overrun. */
        if (s->refill_while_recording &&
            __atomic_load_n(s->dsp + SC_REC_OFF_STATE, __ATOMIC_ACQUIRE) == 2 &&
            __atomic_load_n(s->dsp + SC_REC_OFF_OVERRUN, __ATOMIC_ACQUIRE) == 0 &&
            s->rb.used + pkt <= s->rb.cap) {
            sim_push_packet(s, pkt);
        }

        _Bool ok = s->use_hook ? hook_wav_write((void *)0x1, s->rb_storage, 12, 2)
                               : fake_orig_wav_write((void *)0x1, s->rb_storage, 12, 2);
        if (!ok) {
            /* Stock writeAllAvailable treats false from wav_write as 4 GiB file rotation. */
            s->split_triggered++;
        }
    }
}

static void fake_writer_loop_thunk(void *subobj) {
    unsigned char *dsp = (unsigned char *)subobj - SC_REC_SUBOBJ_DELTA;
    assert(dsp == g_sim->dsp);
    sim_write_all_available(g_sim);
}

static void init_sim(struct sim_state *s, int initial_packets) {
    memset(s, 0, sizeof *s);
    s->rb.data = s->rb_storage;
    s->rb.cap = sizeof s->rb_storage;
    struct sc_rec_ringbuf *rb_ptr = &s->rb;
    unsigned char *worker_ptr = s->worker;
    memcpy(s->dsp + SC_REC_OFF_RINGBUF, &rb_ptr, sizeof rb_ptr);
    memcpy(s->dsp + SC_REC_OFF_WORKER, &worker_ptr, sizeof worker_ptr);
    s->dsp[SC_REC_OFF_STATE] = 2; /* Recording */
    s->max_iters = 500;
    for (int i = 0; i < initial_packets; i++) sim_push_packet(s, 64);
    g_sim = s;
    sc_rec_writer_orig = fake_writer_loop_thunk;
    sc_rec_wav_write_orig = fake_orig_wav_write;
}

static void test_behavioral_scenarios(void) {
    struct sim_state s;

    /* A1. Healthy USB normal recording + 4 GiB WAV rotation preserved identically. */
    init_sim(&s, 10);
    s.use_hook = 1;
    s.rotate_on_call = 5;
    sc_rec_stop_drain_budget_ns = 5000000000ULL;
    hook_recorder_writer_loop(s.dsp + SC_REC_SUBOBJ_DELTA);
    assert(s.orig_wav_calls == 10);
    assert(s.split_triggered == 1);
    assert(s.rb.used == 0);
    assert(s.dsp[SC_REC_OFF_STATE] == 2);

    /* A2. Healthy USB Stop Recording: flips m_state 2->1 and drains 100% of buffered packets cleanly. */
    init_sim(&s, 20);
    s.use_hook = 1;
    s.worker[0] = 1; /* stop_flag set by stopRecording() */
    s.refill_while_recording = 1; /* would livelock without m_state flip */
    sc_rec_stop_drain_budget_ns = 5000000000ULL;
    hook_recorder_writer_loop(s.dsp + SC_REC_SUBOBJ_DELTA);
    assert(s.dsp[SC_REC_OFF_STATE] == 1);
    assert(s.rb.used == 0);
    /* 20 initial + at most 1 refill on the iteration before hook_wav_write flipped m_state 2->1. */
    assert(s.orig_wav_calls >= 20 && s.orig_wav_calls <= 21);
    assert(s.split_triggered == 0);

    /* B1. Unpatched stock behavior reproduces exact slow-USB stop livelock! */
    init_sim(&s, 10);
    s.use_hook = 0;
    s.worker[0] = 1; /* stop_flag = 1, but stock hasn't set m_state = 1 yet */
    s.refill_while_recording = 1;
    s.max_iters = 50;
    fake_writer_loop_thunk(s.dsp + SC_REC_SUBOBJ_DELTA);
    assert(s.iters == 50);
    assert(s.rb.used > 0);
    assert(s.dsp[SC_REC_OFF_STATE] == 2); /* STILL stuck in Recording! */

    /* B2. Guarded slow-USB Stop: flips m_state 2->1 immediately and drops backlog cleanly at drain budget. */
    init_sim(&s, 200);
    s.use_hook = 1;
    s.worker[0] = 1;
    s.refill_while_recording = 1;
    s.sleep_ms_per_write = 15;
    sc_rec_stop_drain_budget_ns = 50000000ULL; /* 50 ms test budget */
    hook_recorder_writer_loop(s.dsp + SC_REC_SUBOBJ_DELTA);
    assert(s.dsp[SC_REC_OFF_STATE] == 1);
    assert(s.rb.used == 0);
    assert(s.orig_wav_calls >= 1 && s.orig_wav_calls <= 6); /* Bounded exit instead of 200 writes! */
    assert(s.split_triggered == 0); /* NEVER triggers bogus .part2.wav split */

    /* C. Overrun fast-abort: drops remaining 24s backlog immediately without writing hundreds of slow chunks. */
    init_sim(&s, 200);
    s.use_hook = 1;
    s.dsp[SC_REC_OFF_OVERRUN] = 1;
    s.sleep_ms_per_write = 15;
    hook_recorder_writer_loop(s.dsp + SC_REC_SUBOBJ_DELTA);
    assert(s.orig_wav_calls == 0);
    assert(s.rb.used == 0);
    assert(s.split_triggered == 0);

    /* D. Non-writer thread calling wav_write passes straight through unchanged. */
    assert(sc_rec_tls_dsp == NULL);
    init_sim(&s, 1);
    s.rotate_on_call = 1;
    assert(hook_wav_write((void *)0x1, s.rb_storage, 12, 2) == 0);
    assert(s.orig_wav_calls == 1);

    puts("Recorder stop-guard behavioral scenarios (healthy/livelock/slow-stop/overrun/passthrough): PASS");
}

int main(int argc, char **argv) {
    assert(mkdtemp(tmpdir) != NULL);
    snprintf(board_file, sizeof board_file, "%s/product-code", tmpdir);
    snprintf(conf_file, sizeof conf_file, "%s/hook-disable.conf", tmpdir);

    test_behavioral_scenarios();
    for (int i = 1; i < argc; i++) verify_engine_binary(argv[i]);

    unlink(board_file);
    unlink(conf_file);
    rmdir(tmpdir);
    puts("ALL RECORDER USB GUARD TESTS PASSED");
    return 0;
}
