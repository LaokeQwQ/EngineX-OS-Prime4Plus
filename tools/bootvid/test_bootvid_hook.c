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

int main(void) {
    test_sentinel_matching();
    test_fallback_when_missing_or_disabled();
    test_gles_hijack_frame_advance_and_teardown();
    test_egl_swap_touches_fb0_stop_once();
    printf("PASS test_bootvid_hook (4/4)\n");
    return 0;
}
