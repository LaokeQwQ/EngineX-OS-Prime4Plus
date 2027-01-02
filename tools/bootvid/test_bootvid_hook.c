/* Unit tests for tools/ui-mod/bootvid_hook.h (GLES2 YUV hijack, frame pacing upload,
 * teardown, early-fb0 stop-file touch, and fallback when binary/clip is missing). */
#define _GNU_SOURCE
#include <assert.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <unistd.h>

#include "../ui-mod/bootvid_hook.h"

/* Mock GL/EGL call recorder. */
static struct {
    int tex_image_calls;
    bv_glint_t last_internal_fmt;
    bv_glsizei_t last_w;
    bv_glsizei_t last_h;
    bv_glenum_t last_fmt;
    uint8_t last_first_byte;

    int tex_sub_calls;
    bv_glsizei_t last_sub_w;
    bv_glsizei_t last_sub_h;
    uint8_t last_sub_first_byte;

    int bind_calls;
    int storage_calls;
    int delete_calls;
    int swap_calls;
    bv_glint_t unpack_align;
} g_mock;

static void mock_tex_image_2d(bv_glenum_t target, bv_glint_t level, bv_glint_t internalformat,
                              bv_glsizei_t width, bv_glsizei_t height, bv_glint_t border,
                              bv_glenum_t format, bv_glenum_t type, const void *pixels) {
    (void)target; (void)level; (void)border; (void)type;
    g_mock.tex_image_calls++;
    g_mock.last_internal_fmt = internalformat;
    g_mock.last_w = width;
    g_mock.last_h = height;
    g_mock.last_fmt = format;
    g_mock.last_first_byte = pixels ? ((const uint8_t *)pixels)[0] : 0;
}

static void mock_tex_sub_image_2d(bv_glenum_t target, bv_glint_t level,
                                  bv_glint_t xoffset, bv_glint_t yoffset,
                                  bv_glsizei_t width, bv_glsizei_t height,
                                  bv_glenum_t format, bv_glenum_t type, const void *pixels) {
    (void)target; (void)level; (void)xoffset; (void)yoffset; (void)format; (void)type;
    g_mock.tex_sub_calls++;
    g_mock.last_sub_w = width;
    g_mock.last_sub_h = height;
    g_mock.last_sub_first_byte = pixels ? ((const uint8_t *)pixels)[0] : 0;
}

static void mock_tex_storage_2d(bv_glenum_t target, bv_glsizei_t levels, bv_glenum_t internalformat,
                                bv_glsizei_t width, bv_glsizei_t height) {
    (void)target; (void)levels; (void)internalformat; (void)width; (void)height;
    g_mock.storage_calls++;
}

static void mock_bind_texture(bv_glenum_t target, bv_gluint_t texture) {
    (void)target; (void)texture;
    g_mock.bind_calls++;
}

static void mock_delete_textures(bv_glsizei_t n, const bv_gluint_t *textures) {
    (void)n; (void)textures;
    g_mock.delete_calls++;
}

static void mock_pixel_storei(bv_glenum_t pname, bv_glint_t param) {
    if (pname == BV_GL_UNPACK_ALIGNMENT) g_mock.unpack_align = param;
}

static void mock_get_integerv(bv_glenum_t pname, bv_glint_t *params) {
    if (pname == BV_GL_UNPACK_ALIGNMENT && params) *params = g_mock.unpack_align;
}

static unsigned int mock_egl_swap(void *dpy, void *surf) {
    (void)dpy; (void)surf;
    g_mock.swap_calls++;
    return 1u;
}

static void install_mocks(void) {
    memset(&g_mock, 0, sizeof(g_mock));
    g_mock.unpack_align = 4;
    g_bv_ops.tex_image_2d = mock_tex_image_2d;
    g_bv_ops.tex_sub_image_2d = mock_tex_sub_image_2d;
    g_bv_ops.tex_storage_2d = mock_tex_storage_2d;
    g_bv_ops.bind_texture = mock_bind_texture;
    g_bv_ops.delete_textures = mock_delete_textures;
    g_bv_ops.pixel_storei = mock_pixel_storei;
    g_bv_ops.get_integerv = mock_get_integerv;
    g_bv_ops.egl_swap_buffers = mock_egl_swap;
}

static void test_sentinel_matching(void) {
    uint8_t buf[64];
    memset(buf, 0, sizeof(buf));
    memcpy(buf, bootvid_sentinel_magic_rgba, sizeof(bootvid_sentinel_magic_rgba));
    assert(bootvid_sentinel_matches(buf, (int)BOOTVID_SENTINEL_W, (int)BOOTVID_SENTINEL_H) == 1);
    assert(bootvid_sentinel_matches(buf, 640, 400) == 0);
    assert(bootvid_sentinel_matches(buf, 512, 512) == 0);

    /* Packed 3-byte RGB format fallback must also match. */
    uint8_t rgb[32];
    for (int i = 0; i < 8; i++) {
        rgb[i * 3 + 0] = bootvid_sentinel_magic_rgba[i * 4 + 0];
        rgb[i * 3 + 1] = bootvid_sentinel_magic_rgba[i * 4 + 1];
        rgb[i * 3 + 2] = bootvid_sentinel_magic_rgba[i * 4 + 2];
    }
    assert(bootvid_sentinel_matches(rgb, (int)BOOTVID_SENTINEL_W, (int)BOOTVID_SENTINEL_H) == 1);
    rgb[5] ^= 1;
    assert(bootvid_sentinel_matches(rgb, (int)BOOTVID_SENTINEL_W, (int)BOOTVID_SENTINEL_H) == 0);
}

static void test_fallback_when_missing_or_disabled(void) {
    install_mocks();
    char sp[] = "/tmp/bv-unit-stale-XXXXXX";
    int fd = mkstemp(sp);
    assert(fd >= 0);
    assert(write(fd, "stale", 5) == 5);
    close(fd);
    setenv("ENGINEX_BOOTVID_SENTINEL", sp, 1);
    setenv("ENGINEX_BOOTVID_BIN", "/nonexistent/enginex-bootvid", 1);
    unsetenv("ENGINEX_BOOTVID");

    g_bv.init_done = 0;
    int started = bootvid_start("/nonexistent/ui", 1);
    assert(started == 0);
    assert(access(sp, F_OK) != 0); /* stale sentinel removed so QML falls back cleanly */
    assert(__atomic_load_n(&g_bv_active, __ATOMIC_ACQUIRE) == 0);

    /* Stale sentinel clear helper must remove leftover sentinel files directly. */
    fd = open(sp, O_WRONLY | O_CREAT | O_TRUNC, 0644);
    assert(fd >= 0);
    close(fd);
    bootvid_clear_stale_sentinel();
    assert(access(sp, F_OK) != 0);

    /* Normal texture upload & sub-upload must pass straight through untouched. */
    uint8_t px[16] = {0xAA};
    bootvid_on_bind_texture(BV_GL_TEXTURE_2D, 7);
    bootvid_on_tex_image_2d(BV_GL_TEXTURE_2D, 0, 0x1908, 128, 128, 0, 0x1908, BV_GL_UNSIGNED_BYTE, px);
    bootvid_on_tex_sub_image_2d(BV_GL_TEXTURE_2D, 0, 0, 0, 128, 128, 0x1908, BV_GL_UNSIGNED_BYTE, px);
    assert(g_mock.tex_image_calls == 1);
    assert(g_mock.tex_sub_calls == 1);
    assert(g_mock.last_w == 128 && g_mock.last_h == 128 && g_mock.last_first_byte == 0xAA);
}

static void test_gles_hijack_frame_advance_and_teardown(void) {
    install_mocks();
    char shm_path[] = "/tmp/bv-unit-shm-XXXXXX";
    int fd = mkstemp(shm_path);
    assert(fd >= 0);
    uint32_t s0 = 0, s1 = 0, sb = 0;
    uint32_t total = bootvid_shm_total_bytes(640, 400, &s0, &s1, &sb);
    assert(ftruncate(fd, (off_t)total) == 0);
    void *mem = mmap(NULL, total, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    close(fd);
    assert(mem != MAP_FAILED);

    struct bootvid_shm_hdr *hdr = (struct bootvid_shm_hdr *)mem;
    memset(hdr, 0, sizeof(*hdr));
    hdr->magic = BOOTVID_SHM_MAGIC;
    hdr->version = BOOTVID_SHM_VERSION;
    hdr->width = 640;
    hdr->height = 400;
    hdr->tex_w = 640;
    hdr->tex_h = 600;
    hdr->slot_bytes = sb;
    hdr->active_slot = 0;
    hdr->seq = 1;
    hdr->state = BOOTVID_STATE_PLAYING;
    hdr->slot0_off = s0;
    hdr->slot1_off = s1;
    hdr->total_bytes = total;
    memset((uint8_t *)mem + s0, 0x33, sb);
    memset((uint8_t *)mem + s1, 0x77, sb);

    /* Attach hook directly to prepared SHM (simulating live enginex-bootvid). */
    memset(&g_bv, 0, sizeof(g_bv));
    g_bv.init_done = 1;
    snprintf(g_bv.shm_path, sizeof(g_bv.shm_path), "%s", shm_path);
    __atomic_store_n(&g_bv_active, 1, __ATOMIC_RELEASE);

    /* Bind tex 42, simulate Qt6 QRhiGles2 glTexStorage2D(640x600) + glTexSubImage2D(sentinel)! */
    uint8_t sentinel_px[64];
    memset(sentinel_px, 0, sizeof(sentinel_px));
    memcpy(sentinel_px, bootvid_sentinel_magic_rgba, sizeof(bootvid_sentinel_magic_rgba));

    bootvid_on_bind_texture(BV_GL_TEXTURE_2D, 42);
    /* glTexStorage2D(sentinel) must be redirected to mutable glTexImage2D(NULL), NOT immutable storage! */
    bootvid_on_tex_storage_2d(BV_GL_TEXTURE_2D, 1, 0x8058 /* GL_RGBA8 */,
                              (bv_glsizei_t)BOOTVID_SENTINEL_W, (bv_glsizei_t)BOOTVID_SENTINEL_H);
    assert(g_mock.storage_calls == 0);
    assert(g_mock.tex_image_calls == 1);
    assert(g_mock.last_w == (bv_glsizei_t)BOOTVID_SENTINEL_W &&
           g_mock.last_h == (bv_glsizei_t)BOOTVID_SENTINEL_H && g_mock.last_first_byte == 0);
    /* Non-sentinel size passes straight to real glTexStorage2D. */
    bootvid_on_tex_storage_2d(BV_GL_TEXTURE_2D, 1, 0x8058, 256, 256);
    assert(g_mock.storage_calls == 1);

    /* Now Qt6 uploads sentinel pixels via glTexSubImage2D -> hijacked into GL_LUMINANCE slot 0! */
    bootvid_on_tex_sub_image_2d(BV_GL_TEXTURE_2D, 0, 0, 0,
                                (bv_glsizei_t)BOOTVID_SENTINEL_W, (bv_glsizei_t)BOOTVID_SENTINEL_H,
                                0x1908, BV_GL_UNSIGNED_BYTE, sentinel_px);
    assert(g_mock.tex_image_calls == 2);
    assert(g_mock.last_internal_fmt == (bv_glint_t)BV_GL_LUMINANCE);
    assert(g_mock.last_fmt == BV_GL_LUMINANCE);
    assert(g_mock.last_w == 640 && g_mock.last_h == 600);
    assert(g_mock.last_first_byte == 0x33);
    assert(g_mock.unpack_align == 4); /* restored! */
    assert(__atomic_load_n(&hdr->display_started, __ATOMIC_ACQUIRE) == 1u);

    /* Rebinding same seq=1 must NOT trigger redundant glTexSubImage2D. */
    bootvid_on_bind_texture(BV_GL_TEXTURE_2D, 42);
    assert(g_mock.tex_sub_calls == 0);

    /* Producer publishes slot 1 with seq=2 -> next glBindTexture(42) uploads slot 1! */
    __atomic_store_n(&hdr->active_slot, 1u, __ATOMIC_RELEASE);
    __atomic_store_n(&hdr->seq, 2u, __ATOMIC_RELEASE);
    bootvid_on_bind_texture(BV_GL_TEXTURE_2D, 42);
    assert(g_mock.tex_sub_calls == 1);
    assert(g_mock.last_sub_w == 640 && g_mock.last_sub_h == 600);
    assert(g_mock.last_sub_first_byte == 0x77);
    assert(g_mock.unpack_align == 4);

    /* Deleting texture 42 stops the session, sets stop_req=1, unlinks SHM, and clears fast-path. */
    bv_gluint_t ids[2] = {99, 42};
    bootvid_on_delete_textures(2, ids);
    assert(g_mock.delete_calls == 1);
    assert(__atomic_load_n(&hdr->stop_req, __ATOMIC_ACQUIRE) == 1u);
    assert(__atomic_load_n(&g_bv_active, __ATOMIC_ACQUIRE) == 0);
    assert(access(shm_path, F_OK) != 0);

    munmap(mem, total);
}

static void test_egl_swap_touches_fb0_stop_once(void) {
    install_mocks();
    char stop_path[] = "/tmp/bv-unit-stop-XXXXXX";
    int fd = mkstemp(stop_path);
    assert(fd >= 0);
    close(fd);
    unlink(stop_path);
    setenv("ENGINEX_BOOTVID_STOP_FILE", stop_path, 1);
    __atomic_store_n(&g_bv_fb0_stop_done, 0, __ATOMIC_RELEASE);

    /* Non-Engine process must NOT touch stop file. */
    assert(bootvid_on_egl_swap_buffers(NULL, NULL, 0) == 1u);
    assert(access(stop_path, F_OK) != 0);

    /* Engine's first eglSwapBuffers touches stop file once. */
    assert(bootvid_on_egl_swap_buffers(NULL, NULL, 1) == 1u);
    assert(access(stop_path, F_OK) == 0);
    unlink(stop_path);

    /* Second eglSwapBuffers takes fast-path and does NOT recreate it. */
    assert(bootvid_on_egl_swap_buffers(NULL, NULL, 1) == 1u);
    assert(access(stop_path, F_OK) != 0);
}

/* #475: the start film's player copies no picture into the shared memory before Engine's splash wants one: the hook asks, and takes the one it then gets, not
 * the old one that lies there. A player that does not answer costs 150 ms, on a busy unit too, where every nap takes far longer than it was asked for; one that
 * is gone costs nothing. */
static int g_nap_late; /* ns that every nap of the hook takes longer */
int nanosleep(const struct timespec *want, struct timespec *left) {
    struct timespec t = *want;
    t.tv_nsec += g_nap_late;
    return clock_nanosleep(CLOCK_MONOTONIC, 0, &t, left) ? -1 : 0;
}
static struct { struct bootvid_shm_hdr h; uint8_t px[2][64 * 96]; } g_given;
static void *gives(void *late) {
    while (!__atomic_load_n(&g_given.h.reserved[BOOTVID_ASKS], __ATOMIC_ACQUIRE)) usleep(1000);
    usleep(*(int *)late);
    __atomic_store_n(&g_given.h.active_slot, 1u, __ATOMIC_RELEASE);
    __atomic_store_n(&g_given.h.seq, 2u, __ATOMIC_RELEASE);
    __atomic_store_n(&g_given.h.reserved[BOOTVID_FRESH], 1u, __ATOMIC_RELEASE);
    return NULL;
}
static void test_start_film_is_asked_for_its_picture(void) {
    uint8_t sentinel[64] = {0};
    memcpy(sentinel, bootvid_sentinel_magic_rgba, sizeof(bootvid_sentinel_magic_rgba));
    const pid_t gone = fork();
    if (!gone) _exit(0);
    assert(gone > 0 && waitpid(gone, NULL, 0) == gone);
    for (int way = 0; way < 4; way++) { /* 0: it answers, 1: it is stopped, 2: another player, which always copies, 3: it is gone */
        install_mocks();
        memset(&g_bv, 0, sizeof(g_bv));
        memset(g_given.px[0], 0x11, sizeof(g_given.px[0])); memset(g_given.px[1], 0x22, sizeof(g_given.px[1]));
        g_given.h = (struct bootvid_shm_hdr){.state = BOOTVID_STATE_PLAYING, .seq = 1, .tex_w = 64, .tex_h = 96, .slot_bytes = 64 * 96,
                                             .slot0_off = sizeof(g_given.h), .slot1_off = sizeof(g_given.h) + 64 * 96, .reserved = {way == 2 ? 0 : (uint32_t)(way == 3 ? gone : getpid())}};
        g_bv.hdr = &g_given.h;
        __atomic_store_n(&g_bv_active, 1, __ATOMIC_RELEASE);
        bootvid_on_bind_texture(BV_GL_TEXTURE_2D, 5);
        pthread_t t;
        int late = 30000;
        if (way == 0) assert(pthread_create(&t, NULL, gives, &late) == 0);
        struct timespec a, b;
        g_nap_late = way == 1 ? 18000000 : 0;
        clock_gettime(CLOCK_MONOTONIC, &a);
        bootvid_on_tex_image_2d(BV_GL_TEXTURE_2D, 0, 0x1908, (bv_glsizei_t)BOOTVID_SENTINEL_W, (bv_glsizei_t)BOOTVID_SENTINEL_H, 0, 0x1908, BV_GL_UNSIGNED_BYTE, sentinel);
        clock_gettime(CLOCK_MONOTONIC, &b);
        const double ms = (double)(b.tv_sec - a.tv_sec) * 1e3 + (double)(b.tv_nsec - a.tv_nsec) / 1e6;
        if (way == 0) pthread_join(t, NULL);
        assert(g_mock.tex_image_calls == 1 && g_mock.last_first_byte == (way ? 0x11 : 0x22));
        assert(g_given.h.reserved[BOOTVID_ASKS] == (way != 2) && (way || ms < 1500) && (way != 1 || (ms > 100 && ms < 400)) && (way < 2 || ms < 100));
        g_nap_late = 0;
        __atomic_store_n(&g_bv_active, 0, __ATOMIC_RELEASE);
        __atomic_store_n(&g_bv_tex_id, 0u, __ATOMIC_RELEASE);
    }
    memset(&g_bv, 0, sizeof(g_bv));
}

static void write_file(const char *path, const char *text, mode_t mode) {
    int fd = open(path, O_WRONLY | O_CREAT | O_TRUNC, mode);
    assert(fd >= 0);
    assert(write(fd, text, strlen(text)) == (ssize_t)strlen(text));
    close(fd);
}

/* The picture the splash reads is a PNG; its IHDR width and height are bytes 16..23. 2x1 = film off. */
static int switch_says_off(const char *path) {
    unsigned char b[24];
    int fd = open(path, O_RDONLY);
    assert(fd >= 0);
    assert(read(fd, b, sizeof(b)) == (ssize_t)sizeof(b));
    close(fd);
    assert(!memcmp(b, "\x89PNG\r\n\x1a\n", 8) && !memcmp(b + 12, "IHDR", 4));
    const unsigned w = b[19], h = b[23];
    assert((h == 1 || h == 2) && (w == 1 || w == 2));
    return (h == 2) * 2 + (w == 2); /* 0: plays, 1: off, 2: runs already, 3: runs already, on a first-generation deck */
}

/* #475: the Web Console switch "Start-up film". Off (boot_film=0 in settings.conf) starts no video player and tells the
 * splash so before its QML is loaded; a deck without the key, or without the file, keeps the film. */
static void test_film_switch(void) {
    install_mocks();
    char root[] = "/tmp/bv-unit-film-XXXXXX";
    assert(mkdtemp(root));
    char conf[256], clip[256], bin[256], sw[256], sentinel[256];
    snprintf(conf, sizeof(conf), "%s/settings.conf", root);
    snprintf(clip, sizeof(clip), "%s/clip.mp4", root);
    snprintf(bin, sizeof(bin), "%s/player", root);
    snprintf(sw, sizeof(sw), "%s/film.png", root);
    snprintf(sentinel, sizeof(sentinel), "%s/surface.png", root);
    write_file(clip, "x", 0644);
    write_file(bin, "#!/bin/sh\nexit 0\n", 0755);
    setenv("ENGINEX_BOOTFILM_SWITCH", sw, 1);
    setenv("ENGINEX_BOOTVID_SENTINEL", sentinel, 1);
    setenv("ENGINEX_BOOTVID_BIN", bin, 1);
    setenv("ENGINEX_BOOTVID_CLIP", clip, 1);
    unsetenv("ENGINEX_BOOTVID");
    setenv("ENGINEX_BOOTVID_FIRST", "0", 1);

    assert(bv_film_on(root) == 1); /* no settings.conf */
    char snapshot[256];
    snprintf(snapshot, sizeof(snapshot), "%s/boot-splash-config.qml", root);
    write_file(snapshot, "import QtQml\nQtObject { readonly property string bootAnim: \"custom\" }\n", 0644);
    assert(!bv_film_on(root)); /* interrupted update with no settings */
    assert(unlink(snapshot) == 0);
    write_file(conf, "lang=en\nboot_film_old=0\n", 0644);
    assert(bv_film_on(root) == 1);
    write_file(conf, "boot_film=1\nboot_film=0\n", 0644);
    assert(bv_film_on(root) == 0); /* the last line wins */
    /* PRIME 4+: the film switch does not elect the built-in film over a
     * custom image or another scene. No decoder, even before HTTP is up. */
    const char *modes[] = {"custom", "cyber", "vinyl", "minimal"};
    for (size_t i = 0; i < sizeof(modes) / sizeof(*modes); i++) {
        char choice[96];
        snprintf(choice, sizeof(choice), "boot_anim=stock\nboot_anim=%s\r\nboot_film=1\n", modes[i]);
        write_file(conf, choice, 0644);
        memset(&g_bv, 0, sizeof(g_bv));
        assert(!bv_film_on(root) && !bootvid_boot(root, 1));
        assert(!g_bv.child_pid && switch_says_off(sw) == 1);
    }
    write_file(conf, "boot_anim=custom\nboot_anim=stock", 0644);
    assert(bv_film_on(root));
    write_file(conf, "boot_anim=custom\nboot_anim=not-a-mode\n", 0644);
    assert(!bv_film_on(root));
    write_file(conf, "boot_film=0\nboot_anim=stock\n", 0644);
    assert(!bv_film_on(root));
    write_file(conf, "custom_pads=LONG\nboot_anim_old=custom\n", 0644);
    assert(bv_film_on(root));
    /* A continuation of a long settings line is never a new key. */
    char longline[200];
    memset(longline, 'a', 127);
    strcpy(longline + 127, "boot_anim=custom\n");
    write_file(conf, longline, 0644);
    assert(bv_film_on(root));
    assert(unlink(conf) == 0 && mkdir(conf, 0700) == 0);
    assert(!bv_film_on(root)); /* read failure is not an opt-in to the movie */
    assert(rmdir(conf) == 0);
    assert(mkfifo(conf, 0600) == 0);
    assert(!bv_film_on(root)); /* do not wait for a writer */
    assert(unlink(conf) == 0);
    write_file(conf, "boot_film=FALSE\n", 0644);
    assert(!bv_film_on(root));
    write_file(conf, "\t \r\n    boot_ani\n  boot_film=0 \t\r\nboot_anim=\n", 0644);
    assert(!bv_film_on(root));
    write_file(conf, " \tboot_anim=custom\t\n\tboot_film=1\n", 0644);
    assert(!bv_film_on(root));
    write_file(conf, " \tboot_anim=stock\t\n  boot_film=on\r\n", 0644);
    assert(bv_film_on(root));

    write_file(conf, "lang=en\nboot_film=0\n", 0644);
    memset(&g_bv, 0, sizeof(g_bv));
    assert(bootvid_boot(root, 1) == 0);
    assert(g_bv.child_pid == 0 && __atomic_load_n(&g_bv_active, __ATOMIC_ACQUIRE) == 0);
    assert(switch_says_off(sw));

    /* The second resource tree of the same Engine start reads nothing again. */
    write_file(conf, "lang=en\n", 0644);
    assert(bootvid_boot(root, 1) == 0);
    assert(switch_says_off(sw) && g_bv.child_pid == 0);

    /* Turned on again: the picture says so at the next start and the player runs. */
    write_file(conf, "lang=en\n", 0644);
    memset(&g_bv, 0, sizeof(g_bv));
    assert(bootvid_boot(root, 1) == 1);
    assert(g_bv.child_pid > 0);
    assert(!switch_says_off(sw));
    waitpid(g_bv.child_pid, NULL, 0);
    __atomic_store_n(&g_bv_active, 0, __ATOMIC_RELEASE);

    /* Ultra (enabled = 0) keeps the player off as before, and the splash film as the switch says. */
    memset(&g_bv, 0, sizeof(g_bv));
    assert(bootvid_boot(root, 0) == 0);
    assert(!switch_says_off(sw));

    /* A first-generation deck has only the film that runs already (test_start_film): where none does, no player is started and the still picture stands. */
    char args[256], cmd[700], said[1024] = "";
    snprintf(args, sizeof(args), "%s/args", root);
    snprintf(cmd, sizeof(cmd), "#!/bin/sh\necho \"$*\" > %s\n", args);
    write_file(bin, cmd, 0755);
    setenv("ENGINEX_START_FILM_SHM", "/nonexistent/shm", 1);
    for (int first = 0; first < 2; first++) {
        setenv("ENGINEX_BOOTVID_FIRST", first ? "1" : "0", 1);
        memset(&g_bv, 0, sizeof(g_bv));
        assert(bootvid_boot(root, 1) == !first && (g_bv.child_pid > 0) == !first && switch_says_off(sw) == first);
        if (!first) waitpid(g_bv.child_pid, NULL, 0);
        __atomic_store_n(&g_bv_active, 0, __ATOMIC_RELEASE);
        const int fd = open(args, O_RDONLY);
        assert((fd >= 0) == !first);
        if (fd < 0) continue;
        assert(read(fd, said, sizeof(said) - 1) > 0 && close(fd) == 0 && unlink(args) == 0);
        assert(strstr(said, "--start-delay-ms 5000") && !strstr(said, "--from-ms")); /* Engine's splash draws the first 5 s */
    }
    unsetenv("ENGINEX_START_FILM_SHM");
    setenv("ENGINEX_BOOTVID_FIRST", "0", 1);
    memset(&g_bv, 0, sizeof(g_bv));
    assert(bootvid_boot(root, 0) == 0 && switch_says_off(sw) == 0);
    write_file(conf, "boot_film=0\n", 0644);
    memset(&g_bv, 0, sizeof(g_bv));
    assert(bootvid_boot(root, 1) == 0 && switch_says_off(sw) == 1);
    write_file(conf, "lang=en\n", 0644);
    unsetenv("ENGINEX_BOOTVID_FIRST");
    { /* which one it is: 32 bit, and no second-generation bundle beside the UI pack */
        char ui[300], bundle[300];
        snprintf(ui, sizeof(ui), "%s/ui", root); snprintf(bundle, sizeof(bundle), "%s/bundle", root);
        assert(mkdir(ui, 0755) == 0);
#if defined(__arm__)
        assert(bv_first_generation(ui) == 1);
        assert(mkdir(bundle, 0755) == 0 && bv_first_generation(ui) == 0 && rmdir(bundle) == 0);
#else
        assert(bv_first_generation(ui) == 0);
#endif
        rmdir(ui);
    }

    memset(&g_bv, 0, sizeof(g_bv));
    unsetenv("ENGINEX_BOOTFILM_SWITCH");
    unsetenv("ENGINEX_BOOTVID_SENTINEL");
    unsetenv("ENGINEX_BOOTVID_BIN");
    unsetenv("ENGINEX_BOOTVID_CLIP");
    unlink(conf);
    unlink(clip);
    unlink(bin);
    unlink(sw);
    unlink(sentinel);
    rmdir(root);
}

/* #475, 32-bit second generation: in the official Engine the hook starts the film on the screen itself, in our Engine it goes on with it. */
static char fdir[64];
static const char *fpath(const char *name) { static char b[6][160]; static int i; i = (i + 1) % 6; snprintf(b[i], sizeof(b[i]), "%s/%s", fdir, name); return b[i]; }
static char *slurp(const char *path) {
    static char b[2048];
    int fd = open(path, O_RDONLY);
    memset(b, 0, sizeof(b));
    if (fd >= 0) { (void)!read(fd, b, sizeof(b) - 1); close(fd); }
    return b;
}
static void *comes_late(void *none) { usleep(120000); write_file(fpath("sentinel.png"), "x", 0600); return none; }
static void test_start_film(void) {
    install_mocks();
    snprintf(fdir, sizeof(fdir), "/tmp/bv-unit-start-%d", (int)getpid());
    char cmd[4 * sizeof(fdir) + 128]; /* mock player script embeds the directory four times */
    snprintf(cmd, sizeof(cmd), "mkdir -p %s/ui/icons/splash/1280x800", fdir);
    assert(system(cmd) == 0);
    /* The player: says what it was given and what it has open. */
    snprintf(cmd, sizeof(cmd), "#!/bin/sh\necho \"$*\" > %s/args.new; ls -l /proc/$$/fd > %s/fds; mv %s/args.new %s/args\n", fdir, fdir, fdir, fdir);
    write_file(fpath("player"), cmd, 0755);
    write_file(fpath("fb0"), "x", 0600);
    write_file(fpath("official-screen"), "x", 0600);
    const int screen = open(fpath("official-screen"), O_RDONLY); /* open and handed on to every child, like the official Engine's */
    assert(screen > 2);
    setenv("ENGINEX_BOOTVID_BIN", fpath("player"), 1);
    setenv("ENGINEX_START_FILM_FB", fpath("fb0"), 1);
    setenv("ENGINEX_START_FILM_SHM", fpath("shm"), 1);
    setenv("ENGINEX_BOOTVID_SENTINEL", fpath("sentinel.png"), 1);
    setenv("ENGINEX_BOOTVID_STOP_FILE", fpath("stop"), 1);
    setenv("ENGINEX_BOOTFILM_SWITCH", fpath("switch.png"), 1);
    unsetenv("ENGINEX_BOOTVID_CLIP");
#if !defined(__arm__)
    unsetenv("ENGINEX_START_FILM");
    write_file(fpath("ui/icons/splash/1280x800/start.mp4"), "x", 0600);
    assert(bv_film_start(fdir) == 0); /* the 64-bit models: not there */
    unlink(fpath("ui/icons/splash/1280x800/start.mp4"));
#endif
    /* SYSTEM ONE's upright start picture has a film of its own; the others' is not taken for it. Nobody has a display open here, so that is where it ends. */
    snprintf(cmd, sizeof(cmd), "mkdir -p %s/ui/icons/splash/800x1280", fdir);
    assert(system(cmd) == 0);
    write_file(fpath("ui/icons/splash/800x1280/start.mp4"), "x", 0600);
    for (int upright = 0; upright < 2; upright++) {
        setenv("ENGINEX_START_FILM", upright ? "3" : "2", 1);
        const int err = dup(2), to = open(fpath("said"), O_WRONLY | O_CREAT | O_TRUNC, 0600);
        dup2(to, 2);
        const pid_t none = bv_film_start(fdir);
        dup2(err, 2); close(err); close(to);
        assert(none == 0 && strstr(slurp(fpath("said")), upright ? "the start picture's buffer is not to be had" : "no clip"));
    }
    setenv("ENGINEX_START_FILM", "1", 1);
    assert(bv_film_start(fdir) == 0); /* no clip (another model, an older pack) */
    write_file(fpath("ui/icons/splash/1280x800/start.mp4"), "x", 0600);
    write_file(fpath("stop"), "", 0600); write_file(fpath("shm"), "", 0600); write_file(fpath("sentinel.png"), "", 0600);
    for (int still = 0; still < 3; still++) {
        write_file(fpath("ui/settings.conf"), still == 2 ? "boot_anim=custom\n" : still ? "boot_film=0\n" : "lang=en\n", 0600);
        unlink(fpath("args"));
        const pid_t p = bv_film_start(fdir);
        int status;
        assert(p > 0 && waitpid(p, &status, 0) == p && status == 0);
        assert(access(fpath("stop"), F_OK) && access(fpath("shm"), F_OK) && access(fpath("sentinel.png"), F_OK)); /* nothing of an earlier Engine is taken for this film's */
        const char *a = slurp(fpath("args"));
        assert(!strncmp(a, "start ", 6) && strstr(a, "/ui/icons/splash/1280x800/start.mp4 --overlay ") && strstr(a, "--fb ") && strstr(a, "--shm ") && strstr(a, "--sentinel "));
        assert(!strstr(a, "--still") == !still);
        const char *open_there = slurp(fpath("fds"));
        assert(strstr(open_there, "/dev/null") && !strstr(open_there, "official-screen")); /* the official Engine's screen device is not kept open */
    }
    close(screen);
    write_file(fpath("ui/safe-mode"), "", 0600);
    assert(bv_film_start(fdir) == 0);
    unlink(fpath("ui/safe-mode"));
    write_file(fpath(".base-upgrade-pending"), "", 0600);
    assert(bv_film_start(fdir) == 0);
    unlink(fpath(".base-upgrade-pending"));
    setenv("ENGINEX_START_FILM_FB", fpath("no-fb"), 1);
    assert(bv_film_start(fdir) == 0);

    /* Our Engine: the running film is taken over, whatever the performance mode, and ends with stop_req, not with a signal to a stranger. */
    uint32_t s0, s1, sb;
    const uint32_t total = bootvid_shm_total_bytes(1280, 800, &s0, &s1, &sb);
    for (int i = 0; i < 11; i++) { /* 0: runs, 1: its player is gone, 2: no sentinel, 3: half written, 4: film switched off meanwhile; then a first-generation deck, */
        const int first = i > 4, late = i == 10, way = late ? 0 : i % 5; /* and there one whose player is a moment behind Engine, for both start together */
        setenv("ENGINEX_BOOTVID_FIRST", first ? "1" : "0", 1);
        write_file(fpath("shm"), "", 0600); write_file(fpath("sentinel.png"), "x", 0600);
        write_file(fpath("ui/settings.conf"), way == 4 ? "boot_film=0\n" : "lang=en\n", 0600);
        assert(truncate(fpath("shm"), total) == 0);
        int fd = open(fpath("shm"), O_RDWR);
        struct bootvid_shm_hdr *h = mmap(NULL, total, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
        close(fd);
        assert(h != MAP_FAILED);
        const pid_t other = fork();
        if (!other) { pause(); _exit(0); }
        h->version = BOOTVID_SHM_VERSION; h->width = 1280; h->height = 800; h->tex_w = 1280; h->tex_h = 1200; h->slot_bytes = sb; h->slot0_off = s0; h->slot1_off = s1;
        h->total_bytes = total; h->seq = 7; h->pts_ms = 9100; h->state = BOOTVID_STATE_PLAYING; h->reserved[0] = (uint32_t)other;
        h->magic = way == 3 ? 0 : BOOTVID_SHM_MAGIC;
        if (way == 1) { kill(other, SIGKILL); waitpid(other, NULL, 0); }
        if (way == 2 || late) unlink(fpath("sentinel.png"));
        pthread_t t;
        if (late) assert(pthread_create(&t, NULL, comes_late, NULL) == 0);
        memset(&g_bv, 0, sizeof(g_bv));
        setenv("ENGINEX_BOOTVID_BIN", "/nonexistent", 1);
        const int runs = bootvid_boot(fpath("ui"), 0);
        assert(runs == (way == 0));
        if (late) pthread_join(t, NULL);
        assert(switch_says_off(fpath("switch.png")) == (way == 0 ? 2 + first : way == 4 || first ? 1 : 0));
        if (way == 0) {
            assert(g_bv.child_pid == 0 && __atomic_load_n(&g_bv_active, __ATOMIC_ACQUIRE) == 1 && access(fpath("sentinel.png"), F_OK) == 0);
            assert(bootvid_boot(fpath("ui"), 1) == 1 && switch_says_off(fpath("switch.png")) == 2 + first); /* the next resource tree of this Engine */
            uint8_t px[64] = {0};
            memcpy(px, bootvid_sentinel_magic_rgba, sizeof(bootvid_sentinel_magic_rgba));
            bootvid_on_bind_texture(BV_GL_TEXTURE_2D, 42);
            bootvid_on_tex_image_2d(BV_GL_TEXTURE_2D, 0, 0x1908, (bv_glsizei_t)BOOTVID_SENTINEL_W, (bv_glsizei_t)BOOTVID_SENTINEL_H, 0, 0x1908, BV_GL_UNSIGNED_BYTE, px);
            assert(g_mock.last_w == 1280 && g_mock.last_h == 1200 && h->display_started == 1);
            bv_gluint_t id = 42;
            bootvid_on_delete_textures(1, &id);
            assert(h->stop_req == 1 && kill(other, 0) == 0 && access(fpath("shm"), F_OK) != 0);
        } else assert(__atomic_load_n(&g_bv_active, __ATOMIC_ACQUIRE) == 0 && h->stop_req == 0 && !g_bv.hdr);
        kill(other, SIGKILL);
        waitpid(other, NULL, 0);
        munmap(h, total);
    }
    memset(&g_bv, 0, sizeof(g_bv));
    static const char *const names[] = {"ENGINEX_BOOTVID_BIN", "ENGINEX_START_FILM_FB", "ENGINEX_START_FILM_SHM", "ENGINEX_BOOTVID_SENTINEL", "ENGINEX_BOOTVID_STOP_FILE",
                                        "ENGINEX_BOOTFILM_SWITCH", "ENGINEX_START_FILM", "ENGINEX_BOOTVID_FIRST"};
    for (size_t i = 0; i < sizeof(names) / sizeof(names[0]); i++) unsetenv(names[i]);
    snprintf(cmd, sizeof(cmd), "rm -rf %s", fdir);
    assert(system(cmd) == 0);
}

int main(void) {
    test_start_film();
    test_film_switch();
    test_sentinel_matching();
    test_fallback_when_missing_or_disabled();
    test_gles_hijack_frame_advance_and_teardown();
    test_egl_swap_touches_fb0_stop_once();
    test_start_film_is_asked_for_its_picture();
    printf("PASS test_bootvid_hook (7/7)\n");
    return 0;
}
