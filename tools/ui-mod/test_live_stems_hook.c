/* Tests for #197 Engine live-stems hooks in engine_ui_hook.c:
 * Deck::Deck capture, StemAccessSource::read mixing/bypass/reverse, StemsControl::canUseStems,
 * seqlock deck-index polling + SHM page pre-touch + Dekker double-buffer swap, TSan concurrency,
 * and real-binary RVA/prologue/vtable verification against 5.4.0-{gen1,sclive4,az04}.
 *
 * Host ARM64 / ARMHF:
 *   cc -O2 -Wall -Wextra -Werror -pthread tools/ui-mod/test_live_stems_hook.c -ldl -lm -o test_live_stems_hook
 *   cc -O1 -g -Wall -Wextra -Werror -fsanitize=address,undefined -pthread tools/ui-mod/test_live_stems_hook.c -ldl -lm -o test_live_stems_hook_asan
 *   cc -O1 -g -Wall -Wextra -Werror -fsanitize=thread -pthread tools/ui-mod/test_live_stems_hook.c -ldl -lm -o test_live_stems_hook_tsan
 *   REAL_BINARY=/path/to/engine-5.4.0-az04 ./test_live_stems_hook
 */
#define ENGINE_UI_HOOK_TEST
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>
#include <pthread.h>
#include <sched.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

int hook_test_engine;

static const struct engine_build *find_build_by_name(const char *name) {
    for (size_t i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++)
        if (!strcmp(engine_builds[i].name, name))
            return &engine_builds[i];
    return NULL;
}

static unsigned char fake_deck[1024];
static unsigned char fake_sas[1024];
static unsigned char fake_qobj[64];
static unsigned char fake_pb[64];
static unsigned char fake_ctrl[128];
static unsigned char fake_cb[16];
static int fake_ctor_deck_arg;
static int stock_can_use_ret;
static int stock_stem_read_ret = 1;

static void *fake_deck_ctor(void *self, int deck_idx, uintptr_t a2, uintptr_t a3,
                            uintptr_t a4, uintptr_t a5, uintptr_t a6) {
    (void)a2; (void)a3; (void)a4; (void)a5; (void)a6;
    fake_ctor_deck_arg = deck_idx;
    *(int *)((char *)self + build->ls_deck_idx_off) = deck_idx;
    void *sas = fake_sas;
    void *qobj = fake_qobj;
    memcpy((char *)self + build->ls_deck_sas_off, &sas, sizeof sas);
    memcpy((char *)self + build->ls_deck_stemmed_qobj_off, &qobj, sizeof qobj);
    return self;
}

static int fake_can_use_stems(void *ctrl) {
    (void)ctrl;
    return stock_can_use_ret;
}

static int fake_stem_read(void *self, float *const *ch, uint32_t nc,
                          int64_t start_sample, uint32_t num_frames) {
    (void)self; (void)start_sample;
    if (!stock_stem_read_ret) return 0;
    for (uint32_t c = 0; c < nc; c++)
        for (uint32_t i = 0; i < num_frames; i++)
            ch[c][i] = (c == 0) ? 0.75f : -0.75f;
    return 1;
}

/* Without key lock Engine asks for one frame at a time, through the same table's slot 4. */
static _Alignas(65536) uintptr_t fake_vtable[65536 / sizeof(uintptr_t)];
static uint32_t fake_single(double at, void *self, uint32_t channels, float *out) {
    (void)at; (void)self;
    if (!stock_stem_read_ret) return 0;
    for (uint32_t c = 0; c < channels; c++) out[c] = c ? -0.75f : 0.75f;
    return 1;
}
static float single_after(double *at, double speed, unsigned frames, float *worst) { /* what the deck gives after so many frames, and the biggest step on the way */
    static float last = 0.75f;
    *worst = 0;
    for (unsigned i = 0; i < frames; i++, *at += speed) {
        float two[2];
        assert(hook_ls_single(*at, fake_sas, 2u, two) == 1);
        assert(two[1] == -two[0]);
        *worst = fmaxf(*worst, fabsf(two[0] - last));
        last = two[0];
    }
    return last;
}

static void write_index_slot(const char *path, int deck_idx, uint32_t seq, uint32_t active,
                             uint64_t gen, const char *shm_path) {
    struct ls_deck_index_entry e;
    memset(&e, 0, sizeof e);
    e.seq = seq;
    e.active = active;
    e.generation = gen;
    e.total_frames = 500000;
    e.sample_rate = 44100;
    e.channels = 2;
    e.magic = LS_MAGIC;
    e.version = LS_INDEX_VERSION;
    e.updated_ns = 12345;
    if (shm_path) {
        size_t n = strnlen(shm_path, sizeof e.shm_path - 1);
        memcpy(e.shm_path, shm_path, n);
        e.shm_path[n] = '\0';
    }

    int fd = open(path, O_RDWR | O_CREAT | O_CLOEXEC, 0644);
    assert(fd >= 0);
    assert(ftruncate(fd, (off_t)(LS_INDEX_DECKS * sizeof e)) == 0);
    off_t off = (off_t)deck_idx * (off_t)sizeof e;
    uint32_t odd = seq ? (seq - 1u) : 1u;
    assert(pwrite(fd, &odd, sizeof odd, off) == (ssize_t)sizeof odd);
    assert(pwrite(fd, (const char *)&e + 4, sizeof e - 4, off + 4) == (ssize_t)(sizeof e - 4));
    assert(pwrite(fd, &e.seq, sizeof e.seq, off) == (ssize_t)sizeof e.seq);
    close(fd);
}

static void write_shm_file(const char *path, uint64_t gen, int64_t start_frame,
                           unsigned frames, const int16_t vals[4]) {
    size_t stride = (40u + 2u * 2u * 4u * frames + 7u) & ~7u;
    size_t bytes = 64u + 2u * stride;
    unsigned char *buf = calloc(1, bytes);
    assert(buf);
    struct ls_shm_header h = {
        .magic = LS_MAGIC, .version = 1, .num_slots = 2,
        .max_slot_frames = frames, .sample_rate = 44100,
        .channels = 2, .packed_stems = 4, .generation = gen,
        .active = 1, .total_frames = 500000
    };
    memcpy(buf, &h, sizeof h);
    struct ls_shm_slot *s = (struct ls_shm_slot *)(buf + 64u);
    s->seq = 2;
    s->generation = gen;
    s->start_frame = start_frame;
    s->frame_count = frames;
    s->packed_stems = 4;
    s->sample_rate = 44100;
    s->channels_flags = 2u | (1u << 16);
    unsigned span = 2u * frames;
    for (unsigned p = 0; p < 4u; p++) {
        for (unsigned i = 0; i < frames; i++) {
            uint32_t idx_l = p * span + 2u * i;
            uint32_t idx_r = idx_l + 1u;
            uint32_t lo = (uint16_t)vals[p];
            uint32_t hi = (uint16_t)(int16_t)(-vals[p]);
            uint32_t word = lo | (hi << 16);
            (void)idx_r;
            memcpy(&s->pcm[idx_l / 2u], &word, sizeof word);
        }
    }
    int fd = open(path, O_RDWR | O_CREAT | O_TRUNC | O_CLOEXEC, 0644);
    assert(fd >= 0);
    assert(write(fd, buf, bytes) == (ssize_t)bytes);
    close(fd);
    free(buf);
}

static void reset_hook_state(void) {
    for (unsigned i = 0; i < LS_INDEX_DECKS; i++) {
        ls_retire_slot(&ls_hook_decks[i], 1);
        ls_retire_slot(&ls_hook_decks[i], 2);
        free(ls_hook_decks[i].rt.scratch); // the hook itself keeps it
    }
    memset(ls_hook_decks, 0, sizeof ls_hook_decks);
    memset(fake_deck, 0, sizeof fake_deck);
    memset(fake_sas, 0, sizeof fake_sas);
    memset(fake_qobj, 0, sizeof fake_qobj);
    memset(fake_pb, 0, sizeof fake_pb);
    memset(fake_ctrl, 0, sizeof fake_ctrl);
    void *pbp = fake_pb;
    memcpy(fake_sas + build->ls_sas_playback_state_off, &pbp, sizeof pbp);
    ls_deck_ctor_original = fake_deck_ctor;
    ls_can_use_stems_original = fake_can_use_stems;
    ls_stem_read_original = fake_stem_read;
    memset(ls_singles, 0, sizeof ls_singles);
    assert(!mprotect(fake_vtable, sizeof fake_vtable, PROT_READ | PROT_WRITE));
    fake_vtable[4] = (uintptr_t)fake_single;
    ls_single_slot = &fake_vtable[4];
    ls_single_original = fake_single;
    stock_can_use_ret = 0;
    stock_stem_read_ret = 1;
}

static void set_sas_gains(const float g[4]) {
    for (unsigned k = 0; k < 4; k++)
        memcpy(fake_sas + build->ls_sas_gain_off[k], &g[k], sizeof(float));
}

static void test_functional(const char *tmp_dir) {
    reset_hook_state();
    char idx_path[256], shm1[256], shm2[256];
    snprintf(idx_path, sizeof idx_path, "%s/index", tmp_dir);
    snprintf(shm1, sizeof shm1, "%s/deck2-a.shm", tmp_dir);
    snprintf(shm2, sizeof shm2, "%s/deck2-b.shm", tmp_dir);

    /* 1. Deck::Deck captures sas and stemmed_qobj for deck index 1 (Deck 2). */
    assert(hook_ls_deck_ctor(fake_deck, 1, 11, 22, 33, 44, 55) == fake_deck);
    assert(fake_ctor_deck_arg == 1);
    assert(ls_hook_decks[1].sas == fake_sas);
    assert(ls_hook_decks[1].stemmed_qobj == fake_qobj);

    /* 2. StemsControl::canUseStems gating before and after ls_poll_once. */
    void *qobj = fake_qobj, *cb = fake_cb;
    memcpy(fake_ctrl + build->ls_can_use_stems_qobj_off, &qobj, sizeof qobj);
    memcpy(fake_ctrl + build->ls_can_use_stems_cb_off, &cb, sizeof cb);
    assert(hook_ls_can_use_stems(fake_ctrl) == 0);
    stock_can_use_ret = 1;
    assert(hook_ls_can_use_stems(fake_ctrl) == 1);
    stock_can_use_ret = 0;

    static const int16_t vals1[4] = {4096, -8192, 16384, 2048}; /* V=0.125, B=-0.25, D=0.5, M=0.0625 */
    static const int16_t vals2[4] = {8192, 0, 0, 0};              /* V=0.25 */
    write_shm_file(shm1, 7, 500, 512, vals1);
    write_shm_file(shm2, 8, 500, 512, vals2);
    ls_poll_once(idx_path); /* no index yet */
    assert(fake_vtable[4] == (uintptr_t)fake_single); /* no deck had Live Stems so far: Engine's way without key lock is not touched */
    write_index_slot(idx_path, 1, 2, 1, 7, shm1);
    ls_poll_once(idx_path);
    assert(fake_vtable[4] == (uintptr_t)hook_ls_single);
    assert(ls_hook_decks[1].published_slot == 1);
    assert(ls_hook_decks[1].live_active == 1);
    assert(hook_ls_can_use_stems(fake_ctrl) == 1);
    /* Missing cb ref keeps canUseStems false even when live_active == 1. */
    void *nullp = NULL;
    memcpy(fake_ctrl + build->ls_can_use_stems_cb_off, &nullp, sizeof nullp);
    assert(hook_ls_can_use_stems(fake_ctrl) == 0);
    memcpy(fake_ctrl + build->ls_can_use_stems_cb_off, &cb, sizeof cb);

    /* 3. Vocal solo with non-zero startSample[0] = 2000 alignment (2500 - 2000 = 500). */
    float lbuf[512], rbuf[512];
    float *ptrs[2] = {lbuf, rbuf};
    int64_t start0 = 2000;
    memcpy(fake_sas + build->ls_sas_start_sample_off, &start0, sizeof start0);
    set_sas_gains((const float[]){1.f, 0.f, 0.f, 0.f});
    assert(hook_ls_stem_read(fake_sas, ptrs, 2u, 2500, 256) == 1);
    assert(fabsf(lbuf[255] - 0.125f) < 1e-6f && fabsf(rbuf[255] + 0.125f) < 1e-6f);

    /* 4. +10 dB boost (~3.1623x) stays wet cleanly (gains take effect immediately on settled wet playback). */
    set_sas_gains((const float[]){3.f, 0.f, 0.f, 0.f});
    assert(hook_ls_stem_read(fake_sas, ptrs, 2u, 2500, 256) == 1);
    assert(fabsf(lbuf[255] - 0.375f) < 1e-6f && fabsf(rbuf[255] + 0.375f) < 1e-6f);

    /* 5. Native stems active/pending -> dry bypass. */
    uintptr_t one_u = 1u;
    memcpy(fake_sas + build->ls_sas_active_src_off, &one_u, sizeof one_u);
    assert(hook_ls_stem_read(fake_sas, ptrs, 2u, 2500, 64) == 1);
    assert(lbuf[0] == 0.75f && rbuf[0] == -0.75f);
    one_u = 0u;
    memcpy(fake_sas + build->ls_sas_active_src_off, &one_u, sizeof one_u);
    one_u = 1u;
    memcpy(fake_sas + build->ls_sas_pending_src_off, &one_u, sizeof one_u);
    assert(hook_ls_stem_read(fake_sas, ptrs, 2u, 2500, 64) == 1);
    assert(lbuf[0] == 0.75f);
    one_u = 0u;
    memcpy(fake_sas + build->ls_sas_pending_src_off, &one_u, sizeof one_u);

    /* 6. Reverse playback (direction == 1) -> unity fade -> dry passthrough. */
    uint32_t rev = 1u;
    memcpy(fake_pb + build->ls_sas_direction_off, &rev, sizeof rev);
    ls_hook_decks[1].rt.fade_frames = 1;
    set_sas_gains((const float[]){1.f, 0.f, 0.f, 0.f});
    assert(hook_ls_stem_read(fake_sas, ptrs, 2u, 2500, 64) == 1);
    assert(lbuf[0] == 0.75f && rbuf[0] == -0.75f);
    rev = 0u;
    memcpy(fake_pb + build->ls_sas_direction_off, &rev, sizeof rev);

    /* 6b. Without key lock: the same parts, soft in and out, and everything that is not ours is left alone. */
    const float soft = 2.f * 1.f / LS_RAMP;
    float worst, two[2];
    double at = 2501.5;
    ls_hook_decks[1].rt.mode = 0;
    set_sas_gains((const float[]){1.f, 1.f, 1.f, 1.f});
    assert(single_after(&at, 1.08, 50, &worst) == 0.75f && worst == 0);
    set_sas_gains((const float[]){1.f, 0.f, 0.f, 0.f});
    assert(fabsf(single_after(&at, 1.08, 200, &worst) - 0.125f) < 1e-6f && worst > 0 && worst <= soft);
    assert(hook_ls_single(at, fake_ctrl, 2u, two) == 1 && two[0] == 0.75f); /* no deck of ours */
    assert(hook_ls_single(at, fake_sas, 1u, two) == 1 && two[0] == 0.75f);  /* and no stereo */
    stock_stem_read_ret = 0;
    two[0] = 9.f;
    assert(hook_ls_single(at, fake_sas, 2u, two) == 0 && two[0] == 9.f);    /* Engine has nothing */
    stock_stem_read_ret = 1;
    at = 2600;
    memcpy(fake_pb + build->ls_sas_direction_off, &(uint32_t){1u}, sizeof(uint32_t));
    assert(single_after(&at, 1.08, 200, &worst) == 0.75f && worst <= soft);  /* reverse: the mix, as with key lock */
    memcpy(fake_pb + build->ls_sas_direction_off, &(uint32_t){0u}, sizeof(uint32_t));
    at = 2600;
    assert(fabsf(single_after(&at, 1.08, 200, &worst) - 0.125f) < 1e-6f && worst <= soft);
    memcpy(fake_sas + build->ls_sas_active_src_off, &(uintptr_t){1u}, sizeof(uintptr_t));
    at = 2600;
    assert(single_after(&at, 1.08, 200, &worst) == 0.75f && worst <= soft);  /* Engine plays Stems of its own */
    memcpy(fake_sas + build->ls_sas_active_src_off, &(uintptr_t){0u}, sizeof(uintptr_t));
    /* key lock off, on and off again while the other parts are out: they stay out */
    at = 2600;
    assert(fabsf(single_after(&at, 1.08, 200, &worst) - 0.125f) < 1e-6f);
    ls_hook_decks[1].rt.fade_frames = 0;
    assert(hook_ls_stem_read(fake_sas, ptrs, 2u, 2700, 256) == 1);
    for (unsigned i = 0; i < 256; i++) assert(fabsf(lbuf[i] - 0.125f) < 1e-6f);
    at = 2700;
    assert(fabsf(single_after(&at, 1.08, 100, &worst) - 0.125f) < 1e-6f && worst < 1e-6f);

    /* 7. Hot swap to a 2nd SHM ring cleanly retires slot 1 and uses slot 2. */
    write_index_slot(idx_path, 1, 4, 1, 8, shm2);
    ls_poll_once(idx_path);
    assert(ls_hook_decks[1].published_slot == 2);
    assert(ls_hook_decks[1].slots[0].shm == NULL);
    assert(hook_ls_stem_read(fake_sas, ptrs, 2u, 2500, 256) == 1);
    assert(fabsf(lbuf[255] - 0.25f) < 1e-6f);

    /* 8. Index removal drops live_active and unmaps cleanly. */
    at = 2700;
    assert(fabsf(single_after(&at, 1.08, 200, &worst) - 0.25f) < 1e-6f);
    assert(unlink(idx_path) == 0);
    ls_poll_once(idx_path);
    assert(ls_hook_decks[1].live_active == 0);
    assert(ls_hook_decks[1].published_slot == 0);
    at = 2700;
    assert(single_after(&at, 1.08, 200, &worst) == 0.75f && worst <= soft);
    assert(ls_hook_decks[1].slots[0].shm == NULL && ls_hook_decks[1].slots[1].shm == NULL);
    assert(hook_ls_can_use_stems(fake_ctrl) == 0);

    unlink(shm1);
    unlink(shm2);
    puts("PASS live stems hook functional: ctor, index poll, alignment, +10dB boost, native/reverse bypass, without key lock, hot swap, unload");
}

/* A deck that runs in reverse, with REVERSE or on the way back of a scratch: its places go on, and Engine turns them round (turn_round). A part that is
 * out stays out on the way back as well, and what plays is the part at the place of the track (#606). */
static double turn_at;
static double turn_round(const void *spot, double at) { (void)spot; return 2.0 * turn_at - at; }
static double turn_none(const void *spot, double at) { (void)spot; return at; }
static float vocal_at(double frame) { return (float)(frame * 16.0 / 32768.0); }
static void write_ramp_file(const char *path, uint64_t gen) { /* two pieces of 1000 frames side by side; the vocals say where in the track they are */
    enum { FRAMES = 1000 };
    size_t stride = (40u + 2u * 2u * 4u * FRAMES + 7u) & ~7u, bytes = 64u + 2u * stride;
    unsigned char *buf = calloc(1, bytes);
    assert(buf);
    struct ls_shm_header h = {.magic = LS_MAGIC, .version = 1, .num_slots = 2, .max_slot_frames = FRAMES, .sample_rate = 44100, .channels = 2,
                              .packed_stems = 4, .generation = gen, .active = 1, .total_frames = 500000};
    memcpy(buf, &h, sizeof h);
    for (unsigned piece = 0; piece < 2; piece++) {
        struct ls_shm_slot *s = (struct ls_shm_slot *)(buf + 64u + piece * stride);
        s->seq = 2, s->generation = gen, s->start_frame = piece * FRAMES, s->frame_count = FRAMES, s->packed_stems = 4;
        s->sample_rate = 44100, s->channels_flags = 2u | (1u << 16);
        for (unsigned i = 0; i < FRAMES; i++) {
            const uint32_t v = (piece * FRAMES + i) * 16u;
            const uint32_t word = (v & 0xffffu) | ((uint32_t)(uint16_t)(int16_t)-(int32_t)v << 16), bass = 0x20002000u;
            memcpy(&s->pcm[i], &word, sizeof word);
            memcpy(&s->pcm[FRAMES + i], &bass, sizeof bass);
        }
    }
    int fd = open(path, O_RDWR | O_CREAT | O_TRUNC | O_CLOEXEC, 0644);
    assert(fd >= 0 && write(fd, buf, bytes) == (ssize_t)bytes);
    close(fd);
    free(buf);
}
static void set_way(uint32_t reverse, double (*fn)(const void *, double)) {
    memcpy(fake_pb + build->ls_sas_direction_off, &reverse, sizeof reverse);
    memcpy(fake_pb + SPOT_FN, &fn, sizeof fn);
}
static void test_reverse(const char *tmp_dir) {
    reset_hook_state();
    char idx_path[256], shm[256];
    snprintf(idx_path, sizeof idx_path, "%s/reverse-index", tmp_dir);
    snprintf(shm, sizeof shm, "%s/reverse.shm", tmp_dir);
    write_ramp_file(shm, 9);
    assert(hook_ls_deck_ctor(fake_deck, 1, 0, 0, 0, 0, 0) == fake_deck);
    write_index_slot(idx_path, 1, 2, 1, 9, shm);
    ls_poll_once(idx_path);
    assert(ls_hook_decks[1].live_active == 1);
    int64_t start0 = 2000;
    memcpy(fake_sas + build->ls_sas_start_sample_off, &start0, sizeof start0);
    set_sas_gains((const float[]){1.f, 0.f, 0.f, 0.f});
    const float soft = 2.f * 1.f / LS_RAMP;
    float l[256], r[256], *two[2] = {l, r}, out[2], last = 0;

    /* Without key lock: forward to 1300 of the track, back over the joint of the two pieces, and forward again. */
    double at = 3100;
    for (unsigned i = 0; i < 200; i++, at += 1.0) assert(hook_ls_single(at, fake_sas, 2u, out) == 1);
    assert(fabsf(out[0] - vocal_at(at - 1.0 - 2000.0)) < 1e-5f);
    last = out[0];
    turn_at = at;
    set_way(1, turn_round);
    for (unsigned i = 0; i < 500; i++, at += 1.3) {
        assert(hook_ls_single(at, fake_sas, 2u, out) == 1);
        assert(fabsf(out[0] - vocal_at(turn_round(NULL, at) - 2000.0)) < 1e-5f && out[1] == -out[0] && fabsf(out[0] - last) < soft);
        last = out[0];
    }
    at = turn_round(NULL, at);
    assert(at < 2700);
    set_way(0, turn_none);
    for (unsigned i = 0; i < 300; i++, at += 0.7) {
        assert(hook_ls_single(at, fake_sas, 2u, out) == 1);
        assert(fabsf(out[0] - vocal_at(at - 2000.0)) < 1e-5f && fabsf(out[0] - last) < soft);
        last = out[0];
    }

    /* With key lock, in blocks: forward, back over the joint, forward. Never the mix, and always the place of the track. */
    int64_t block = (int64_t)at;
    for (unsigned n = 0; n < 2; n++, block += 256) {
        assert(hook_ls_stem_read(fake_sas, two, 2u, block, 256) == 1);
        for (unsigned i = 0; i < 256; i++) assert(fabsf(l[i] - vocal_at((double)(block + i - 2000))) < 1e-5f && r[i] == -l[i]);
    }
    block = 3400;
    turn_at = (double)block + 0.3; /* a deck turns between two frames, and Engine reads a block from the whole one before on */
    set_way(1, turn_round);
    for (unsigned n = 0; n < 4; n++, block += 256) {
        assert(hook_ls_stem_read(fake_sas, two, 2u, block, 256) == 1);
        for (unsigned i = 0; i < 256; i++) assert(fabsf(l[i] - vocal_at(floor(turn_round(NULL, (double)block)) - i - 2000.0)) < 1e-5f && r[i] == -l[i]);
    }
    block = (int64_t)turn_round(NULL, (double)block);
    set_way(0, turn_none);
    for (unsigned n = 0; n < 2; n++, block += 256) {
        assert(hook_ls_stem_read(fake_sas, two, 2u, block, 256) == 1);
        for (unsigned i = 0; i < 256; i++) assert(fabsf(l[i] - vocal_at((double)(block + i - 2000))) < 1e-5f);
    }

    /* Engine does not turn the places: the mix, softly, and the part is out again when the deck runs forward. */
    set_way(1, turn_none);
    at = 2600;
    for (unsigned i = 0; i < 200; i++, at += 1.0) assert(hook_ls_single(at, fake_sas, 2u, out) == 1);
    assert(out[0] == 0.75f);
    assert(hook_ls_stem_read(fake_sas, two, 2u, 2600, 256) == 1 && l[255] == 0.75f);
    set_way(0, turn_none);
    unlink(idx_path);
    ls_poll_once(idx_path);
    unlink(shm);
    printf("PASS a deck that runs in reverse keeps its parts out, build %s\n", build->name);
}

/* At Engine's start: the read without key lock is taken where this Engine has the known one, on the 64-bit models too. */
static void test_find_single(void) {
    const size_t len = build->ls_stem_read_slot + 3 * sizeof(uintptr_t);
    unsigned char *m = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(m != MAP_FAILED);
    uintptr_t *slot = (uintptr_t *)(m + build->ls_stem_read_slot) + 2;
    ls_single_slot = NULL;
    ls_single_original = NULL;
    *slot = (uintptr_t)m + build->ls_single_fn + 4; /* another Engine */
    find_ls_single((uintptr_t)m);
    assert(!ls_single_slot && !ls_single_original);
    *slot -= 4;
    find_ls_single((uintptr_t)m);
    assert(ls_single_slot == slot && ls_single_original == (ls_single_fn)*slot);
    munmap(m, len);
    printf("PASS the read without key lock is found in build %s\n", build->name);
}

#if defined(__aarch64__)
/* A pad on the 64-bit models, while the Stems are not in memory yet (#513): Engine has chosen the parts and plays the whole track on. Its main thread,
 * in QQuickItem::update, has the place kept ready where the deck will be in a second. (The 32-bit models: test_ahead in test_stem_fx_hook.c.) */
extern void _ZN10QQuickItem6updateEv(void *self);
static struct { int n; void *sas; int32_t place, entry; } kept;
static void fake_keep(void *sas, int32_t place, int32_t entry) { kept.n++; kept.sas = sas; kept.place = place; kept.entry = entry; }
static void deck_at(int64_t place, int lock) { /* one output block of a playing deck */
    float l[256], r[256], *ptrs[2] = {l, r};
    if (lock) assert(hook_ls_stem_read(fake_sas, ptrs, 2u, place, 256) == 1);
    else for (int i = 0; i < 256; i++) assert(((ls_single_fn)fake_vtable[4])((double)(place + i), fake_sas, 2u, l) == 1);
    __atomic_fetch_add(&sfx_ticks, 1, __ATOMIC_RELAXED); /* hook_master_output */
    stems_test_ms += 5;
}
static void *update_elsewhere(void *lock) {
    for (int i = 0; i < 20; i++) { deck_at(110000 + 256 * i, *(int *)lock); _ZN10QQuickItem6updateEv(lock); }
    return NULL;
}
static void put_word(unsigned off, uintptr_t v) { memcpy(fake_sas + off, &v, sizeof v); }
static void an_update_before(void *item) { _ZN10QQuickItem6updateEv(item); __atomic_fetch_add(&sfx_ticks, 1, __ATOMIC_RELAXED); stems_test_ms += 5; } /* the picture before, and an output block since */
static void test_ahead(void) {
    static uintptr_t reader[8], item[8];
    const double rates[] = {48000.0, 96000.0, 0.0};
    dsp_originals[DSP_MASTER] = (void *)fake_keep; /* the DSP guards are on: hook_master_output counts the output blocks */
    for (unsigned t = 0; t < sizeof rates / sizeof *rates; t++) for (int lock = 1; lock >= 0; lock--) {
        const int second = rates[t] > 0 ? (int)rates[t] : 44100;
        reset_hook_state();
        memset(&kept, 0, sizeof kept);
        memset(stems_next, 0, sizeof stems_next);
        stems_page = (size_t)sysconf(_SC_PAGESIZE);
        stems_reader_vtable = reader[0] = (uintptr_t)fake_vtable;
        memcpy((char *)reader + STEMS_READER_RATE, &rates[t], sizeof rates[t]);
        assert(hook_ls_deck_ctor(fake_deck, 1, 0, 0, 0, 0, 0) == fake_deck);
        put_word(build->ls_sas_active_src_off + 2 * sizeof(uintptr_t), (uintptr_t)reader);
        stems_keep = fake_keep;
        for (int i = 0; i < 60; i++) deck_at(100000 + 256 * i, lock);
        _ZN10QQuickItem6updateEv(item);
        assert(!kept.n); /* every part is on */
        put_word(build->ls_sas_pending_src_off, 1); /* a pad */
        pthread_t th;
        assert(!pthread_create(&th, NULL, update_elsewhere, &lock) && !pthread_join(th, NULL));
        assert(!kept.n && fake_vtable[4] == (uintptr_t)fake_single); /* Engine writes that place on its main thread and nowhere else */
        stems_test_ms += 120;
        an_update_before(item); /* the first look after a pause cannot tell whether the output still runs */
        assert(!kept.n && fake_vtable[4] == (uintptr_t)fake_single);
        _ZN10QQuickItem6updateEv(item);
        if (!lock) { /* Engine's way without key lock was not looked at so far: it is now */
            assert(!kept.n && fake_vtable[4] == (uintptr_t)hook_ls_single);
            deck_at(115360, lock);
            _ZN10QQuickItem6updateEv(item);
        }
        const int32_t at = ls_hook_decks[1].place;
        assert(kept.n == 1 && kept.sas == fake_sas && kept.place == at + second && kept.entry == STEMS_COMING);
        for (int i = 1; i <= 20; i++) { deck_at(at + 256 * i, lock); _ZN10QQuickItem6updateEv(item); }
        assert(kept.n == 1); /* it is on its way there */
        deck_at(at + second + 10, lock);
        _ZN10QQuickItem6updateEv(item);
        assert(kept.n == 2 && kept.place == ls_hook_decks[1].place + second); /* it got there, and the whole track still plays */
        deck_at(at - 90000, lock);
        _ZN10QQuickItem6updateEv(item);
        assert(kept.n == 3 && kept.place == ls_hook_decks[1].place + second); /* the DJ jumped */
        memcpy(fake_pb + build->ls_sas_direction_off, &(uint32_t){1u}, sizeof(uint32_t));
        deck_at(at - 90256, lock);
        _ZN10QQuickItem6updateEv(item);
        assert(kept.n == 4 && kept.place == ls_hook_decks[1].place - second); /* backwards */
        deck_at(at - 90512, lock);
        _ZN10QQuickItem6updateEv(item);
        assert(kept.n == 4);
        memcpy(fake_pb + build->ls_sas_direction_off, &(uint32_t){0u}, sizeof(uint32_t));
        put_word(build->ls_sas_active_src_off, 1); /* the parts play */
        deck_at(at, lock);
        _ZN10QQuickItem6updateEv(item);
        put_word(build->ls_sas_pending_src_off, 0); /* every part is on again */
        put_word(build->ls_sas_active_src_off, 0);
        _ZN10QQuickItem6updateEv(item);
        assert(kept.n == 4);
        sfx_ticks += SFX_STOOD_STILL + 1;
        put_word(build->ls_sas_pending_src_off, 1);
        _ZN10QQuickItem6updateEv(item);
        assert(kept.n == 4); /* it stands: Engine has the place where it does */
        deck_at(at + 256, lock);
        _ZN10QQuickItem6updateEv(item);
        assert(kept.n == 5); /* and plays on */
        /* Engine quits: after the last output block its decks go. Nothing of theirs is used then, however recently one played. */
        deck_at(at + 300000, lock);
        stems_test_ms += 120;
        for (int i = 0; i < 5; i++) { _ZN10QQuickItem6updateEv(item); stems_test_ms += 3; }
        assert(kept.n == 5);
        stems_test_ms += 120; /* and not at the first look either, which sees that there were blocks since the last one */
        sfx_ticks++;
        for (int i = 0; i < 5; i++) { _ZN10QQuickItem6updateEv(item); stems_test_ms += 3; }
        assert(kept.n == 5);
        deck_at(at + 300256, lock);
        _ZN10QQuickItem6updateEv(item);
        assert(kept.n == 6); /* it was only a pause of the sound card */
        dsp_originals[DSP_MASTER] = NULL; /* the DSP guards are off: no output block is counted, ever, and a pad is served all the same */
        const unsigned still = sfx_ticks;
        stems_test_ms += 120;
        deck_at(at + 600000, lock);
        sfx_ticks = still;
        _ZN10QQuickItem6updateEv(item);
        assert(kept.n == 7 && kept.place == ls_hook_decks[1].place + second);
        dsp_originals[DSP_MASTER] = (void *)fake_keep;
        kept.n = 5;
        stems_keep = NULL; /* another Engine */
        deck_at(at + 500000, lock);
        _ZN10QQuickItem6updateEv(item);
        assert(kept.n == 5);
    }
    reset_hook_state();
    puts("PASS a pad while the Stems still load: the place ahead of the deck is kept ready, on the main thread only");
}

/* That function is taken where this Engine has the known one. */
static void test_find_keep(void) {
    const size_t len = build->ls_stem_read_slot + 20 * sizeof(uintptr_t);
    unsigned char *m = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(m != MAP_FAILED && build->ls_keep_fn && build->sfx_reader_vtable);
    reset_hook_state();
    uintptr_t *slot = (uintptr_t *)(m + build->ls_stem_read_slot) + 19;
    stems_keep = NULL;
    *slot = (uintptr_t)m + build->ls_keep_fn + 4; /* another Engine */
    install_stems_ahead((uintptr_t)m, 4096);
    assert(!stems_keep);
    *slot -= 4;
    install_stems_ahead((uintptr_t)m, 4096);
    assert(stems_keep == (void (*)(void *, int32_t, int32_t))*slot);
    stems_keep = NULL;
    munmap(m, len);
    printf("PASS the function that keeps a place ready is found in build %s\n", build->name);
}
#endif

static char stress_idx[256], stress_shm_a[256], stress_shm_b[256];
static int stress_stop;

static void *stress_poll_worker(void *unused) {
    (void)unused;
    uint32_t seq = 2;
    for (unsigned step = 0; !__atomic_load_n(&stress_stop, __ATOMIC_ACQUIRE); step++) {
        seq += 2u;
        if ((step % 5u) == 4u) {
            write_index_slot(stress_idx, 0, seq, 0, step + 1, "");
        } else {
            const char *p = (step & 1u) ? stress_shm_b : stress_shm_a;
            write_index_slot(stress_idx, 0, seq, 1, 100, p);
        }
        ls_poll_once(stress_idx);
        sched_yield();
    }
    return NULL;
}

static void test_tsan_stress(const char *tmp_dir) {
    reset_hook_state();
    snprintf(stress_idx, sizeof stress_idx, "%s/stress-idx", tmp_dir);
    snprintf(stress_shm_a, sizeof stress_shm_a, "%s/stress-a.shm", tmp_dir);
    snprintf(stress_shm_b, sizeof stress_shm_b, "%s/stress-b.shm", tmp_dir);

    /* Both SHM rings have identical cancelling V=+4096, B=-4096 so any valid mix = 0, dry = +0.75 / -0.75. */
    write_shm_file(stress_shm_a, 100, 0, 512, (const int16_t[4]){4096, -4096, 0, 0});
    write_shm_file(stress_shm_b, 100, 0, 512, (const int16_t[4]){8192, -8192, 0, 0});

    assert(hook_ls_deck_ctor(fake_deck, 0, 0, 0, 0, 0, 0) == fake_deck);
    void *qobj = fake_qobj, *cb = fake_cb;
    memcpy(fake_ctrl + build->ls_can_use_stems_qobj_off, &qobj, sizeof qobj);
    memcpy(fake_ctrl + build->ls_can_use_stems_cb_off, &cb, sizeof cb);
    set_sas_gains((const float[]){1.f, 1.f, 0.f, 0.f});

    __atomic_store_n(&stress_stop, 0, __ATOMIC_RELEASE);
    pthread_t th;
    assert(pthread_create(&th, NULL, stress_poll_worker, NULL) == 0);

    float lbuf[128], rbuf[128];
    float *ptrs[2] = {lbuf, rbuf};
    unsigned reads = 0;
    for (unsigned i = 0; i < 15000; i++) {
        (void)hook_ls_can_use_stems(fake_ctrl);
        assert(hook_ls_stem_read(fake_sas, ptrs, 2u, 0, 128) == 1);
        for (unsigned j = 0; j < 128; j++) {
            assert(isfinite(lbuf[j]) && isfinite(rbuf[j]));
            assert(lbuf[j] >= -0.01f && lbuf[j] <= 0.76f);
        }
        for (unsigned j = 0; j < 40; j++) { /* the same thread, key lock off */
            float two[2];
            assert(hook_ls_single(1.0 + 1.3 * j, fake_sas, 2u, two) == 1);
            assert(isfinite(two[0]) && two[0] >= -0.01f && two[0] <= 0.76f && two[1] == -two[0]);
        }
        reads++;
    }

    __atomic_store_n(&stress_stop, 1, __ATOMIC_RELEASE);
    assert(pthread_join(th, NULL) == 0);
    unlink(stress_idx);
    unlink(stress_shm_a);
    unlink(stress_shm_b);
    reset_hook_state();
    printf("PASS concurrent poll + RT mix stress (%u reads, 0 torn/UAF/races)\n", reads);
}

static size_t elf_rva_to_off(const unsigned char *img, size_t len, uint64_t rva, const struct engine_build **matched_build) {
    (void)matched_build;
    if (len >= 64 && img[0] == 0x7f && img[1] == 'E' && img[2] == 'L' && img[3] == 'F') {
        if (img[4] == 1) {
            const Elf32_Ehdr *eh = (const Elf32_Ehdr *)img;
            const Elf32_Phdr *ph = (const Elf32_Phdr *)(img + eh->e_phoff);
            for (unsigned i = 0; i < eh->e_phnum; i++) {
                if (ph[i].p_type == PT_LOAD && rva >= ph[i].p_vaddr && rva < ph[i].p_vaddr + ph[i].p_filesz)
                    return (size_t)(ph[i].p_offset + (rva - ph[i].p_vaddr));
            }
        } else if (img[4] == 2) {
            const Elf64_Ehdr *eh = (const Elf64_Ehdr *)img;
            const Elf64_Phdr *ph = (const Elf64_Phdr *)(img + eh->e_phoff);
            for (unsigned i = 0; i < eh->e_phnum; i++) {
                if (ph[i].p_type == PT_LOAD && rva >= ph[i].p_vaddr && rva < ph[i].p_vaddr + ph[i].p_filesz)
                    return (size_t)(ph[i].p_offset + (rva - ph[i].p_vaddr));
            }
        }
    }
    return (size_t)-1;
}

static void verify_real_binary(const char *path) {
    int fd = open(path, O_RDONLY);
    assert(fd >= 0);
    struct stat st;
    assert(fstat(fd, &st) == 0 && st.st_size > 1024);
    size_t len = (size_t)st.st_size;
    const unsigned char *img = mmap(NULL, len, PROT_READ, MAP_SHARED, fd, 0);
    close(fd);
    assert(img != MAP_FAILED);

    const struct engine_build *matched = NULL;
    for (size_t i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++) {
        size_t o_ctor = elf_rva_to_off(img, len, engine_builds[i].ls_deck_ctor_fn, NULL);
        size_t o_can = elf_rva_to_off(img, len, engine_builds[i].ls_can_use_stems_fn, NULL);
        size_t o_slot = elf_rva_to_off(img, len, engine_builds[i].ls_stem_read_slot, NULL);
        if (o_ctor == (size_t)-1 || o_can == (size_t)-1 || o_slot == (size_t)-1)
            continue;
        if (!memcmp(img + o_ctor, engine_builds[i].ls_deck_ctor_prefix, engine_builds[i].ls_deck_ctor_prefix_size) &&
            !memcmp(img + o_can, engine_builds[i].ls_can_use_stems_prefix, engine_builds[i].ls_can_use_stems_prefix_size)) {
            matched = &engine_builds[i];
            break;
        }
    }
    assert(matched != NULL);
    size_t o_slot = elf_rva_to_off(img, len, matched->ls_stem_read_slot, NULL);
    assert(o_slot != (size_t)-1);
    uintptr_t slot_val = 0;
    memcpy(&slot_val, img + o_slot, sizeof slot_val);
    assert(slot_val == matched->ls_stem_read_fn);
    memcpy(&slot_val, img + o_slot + 2 * sizeof slot_val, sizeof slot_val);
    assert(slot_val && slot_val == matched->ls_single_fn); /* slot 4: one frame at a time */
    memcpy(&slot_val, img + o_slot + 19 * sizeof slot_val, sizeof slot_val);
    assert(slot_val && slot_val == matched->ls_keep_fn); /* slot 21: keep a place in memory (#513) */

#if defined(__aarch64__)
    size_t o_ctor = elf_rva_to_off(img, len, matched->ls_deck_ctor_fn, NULL);
    const uint32_t *p = (const uint32_t *)(img + o_ctor);
    uint64_t lo7 = (((uint64_t)((p[2] >> 5) & 0x7ffffu) << 2) | ((p[2] >> 29) & 3u));
    int64_t imm7 = (int64_t)(lo7 << 43) >> 43;
    uint64_t page7 = ((matched->ls_deck_ctor_fn + 8u) & ~(uint64_t)0xfffu) + ((uint64_t)imm7 << 12);
    uint64_t lo8 = (((uint64_t)((p[3] >> 5) & 0x7ffffu) << 2) | ((p[3] >> 29) & 3u));
    int64_t imm8 = (int64_t)(lo8 << 43) >> 43;
    uint64_t page8 = ((matched->ls_deck_ctor_fn + 12u) & ~(uint64_t)0xfffu) + ((uint64_t)imm8 << 12);
    assert(page7 == 0x2e75000ull && page8 == 0x2f28000ull);
#endif
    munmap((void *)(uintptr_t)img, len);
    printf("PASS REAL_BINARY verified %s -> build %s (Deck ctor, StemsControl::canUseStems, StemAccessSource's two reads)\n",
           path, matched->name);
}

int main(void) {
    build = find_build_by_name(sizeof(void *) == 8 ? "5.4.0-az04" : "5.4.0");
    assert(build != NULL);

    char tmp_dir[128];
    snprintf(tmp_dir, sizeof tmp_dir, "/tmp/engx-ls-hook-%ld", (long)getpid());
    assert(mkdir(tmp_dir, 0755) == 0);

    test_find_single();
    test_functional(tmp_dir);
    test_reverse(tmp_dir);
#if defined(__aarch64__)
    test_find_keep();
    test_ahead();
#endif
    test_tsan_stress(tmp_dir);
    rmdir(tmp_dir);

    const char *rb = getenv("REAL_BINARY");
    if (rb && rb[0]) verify_real_binary(rb);
#if defined(__aarch64__)
    {
        uint32_t stub[8] = {
            0xd503233fu, // paciasp
            0xd10743ffu, // sub sp, sp, #0x1d0
            0x9000f487u, // adrp x7
            0xf000fa08u, // adrp x8
            0xd65f03c0u, 0, 0, 0
        };
        void *tramp = a64_ls_deck_ctor_trampoline((uintptr_t)stub, 4096u);
        assert(tramp != NULL);
        const uint32_t *c = (const uint32_t *)tramp;
        assert(c[0] == stub[0] && c[1] == stub[1] && c[2] == 0x58000087u && c[3] == 0x580000a8u &&
               c[4] == 0x580000d0u && c[5] == 0xd61f0200u);
        uint64_t p7 = 0, p8 = 0, back = 0;
        memcpy(&p7, &c[6], 8);
        memcpy(&p8, &c[8], 8);
        memcpy(&back, &c[10], 8);
        assert(back == (uintptr_t)stub + 16u && p7 != 0 && p8 != 0);
        munmap(tramp, 4096u);
        puts("PASS a64_ls_deck_ctor_trampoline relocates dual ADRP prologue");
    }
#endif
    return 0;
}
