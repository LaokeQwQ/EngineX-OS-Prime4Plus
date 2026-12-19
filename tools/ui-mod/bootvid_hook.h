/* GLES2 YUV video texture hook & enginex-bootvid lifecycle manager for libengine-ui-hook.so.
 *
 * Pure C11, zero Qt C++ ABI dependency, zero GL/EGL link-time dependency (-Wl,-z,defs clean).
 * Included once by tools/ui-mod/engine_ui_hook.c (and standalone unit tests).
 *
 * How it works:
 *   1. On Engine UI-pack startup (active, non-safe-mode, non-Ultra, ENGINEX_BOOTVID != "0"),
 *      bootvid_start() unlinks any stale sentinel PNG, locates enginex-bootvid and the
 *      orientation-matched intro.mp4, and spawns `enginex-bootvid shm` asynchronously (<1 ms).
 *   2. enginex-bootvid decodes Frame 0 into double-buffered packed GL_LUMINANCE SHM and ONLY
 *      THEN writes /tmp/enginex-bootvid-surface.png (640x600 magic sentinel PNG).
 *      If the binary or clip is missing, corrupt, or fails before Frame 0, the sentinel PNG
 *      never appears -> QML scBootVidTex gets Image.Error -> seamless fallback to v2.1 layers.
 *   3. When QQuickImage uploads the 640x600 sentinel via glTexImage2D (or glTexSubImage2D),
 *      we detect the 256-bit magic, replace the upload with a single GL_LUMINANCE W x (H*3/2)
 *      texture of Frame 0, and set hdr->display_started = 1 so 60 fps pacing begins on Frame 0.
 *   4. On each subsequent glBindTexture(GL_TEXTURE_2D, bootvid_tex) on QSGRenderThread, if
 *      hdr->seq advanced, we upload the latest slot via one glTexSubImage2D call (~0.15 ms) —
 *      running at full 60 fps even while EMain is blocked compiling Engine's QML tree.
 *   5. On glDeleteTextures(bootvid_tex) or process exit, we set stop_req=1, SIGTERM/reap
 *      enginex-bootvid, unmap/unlink SHM & sentinel PNG, and flip g_bootvid_active=0 so post-boot
 *      GL calls pay a single predicted branch.
 *   6. On Engine's first eglSwapBuffers(), we touch /run/enginex/bootvid.stop so any optional
 *      Gen-1 early-boot /dev/fb0 player exits cleanly before Engine takes the display.
 */
#ifndef ENGINEX_BOOTVID_HOOK_H
#define ENGINEX_BOOTVID_HOOK_H

#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <pthread.h>
#include <signal.h>
#include <spawn.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <unistd.h>

#include "../bootvid/bootvid_shm.h"

/* Standard GL/EGL constants (avoid requiring <GLES2/gl2.h> or <EGL/egl.h> headers). */
#define BV_GL_TEXTURE_2D        0x0DE1u
#define BV_GL_RGBA              0x1908u
#define BV_GL_LUMINANCE         0x1909u
#define BV_GL_UNSIGNED_BYTE     0x1401u
#define BV_GL_UNPACK_ROW_LENGTH 0x0CF2u
#define BV_GL_UNPACK_ALIGNMENT  0x0CF5u

typedef unsigned int bv_glenum_t;
typedef int bv_glint_t;
typedef int bv_glsizei_t;
typedef unsigned int bv_gluint_t;

typedef void (*bv_glTexImage2D_fn)(bv_glenum_t, bv_glint_t, bv_glint_t, bv_glsizei_t,
                                   bv_glsizei_t, bv_glint_t, bv_glenum_t, bv_glenum_t, const void *);
typedef void (*bv_glTexSubImage2D_fn)(bv_glenum_t, bv_glint_t, bv_glint_t, bv_glint_t,
                                      bv_glsizei_t, bv_glsizei_t, bv_glenum_t, bv_glenum_t, const void *);
typedef void (*bv_glTexStorage2D_fn)(bv_glenum_t, bv_glsizei_t, bv_glenum_t, bv_glsizei_t, bv_glsizei_t);
typedef void (*bv_glBindTexture_fn)(bv_glenum_t, bv_gluint_t);
typedef void (*bv_glDeleteTextures_fn)(bv_glsizei_t, const bv_gluint_t *);
typedef void (*bv_glPixelStorei_fn)(bv_glenum_t, bv_glint_t);
typedef void (*bv_glGetIntegerv_fn)(bv_glenum_t, bv_glint_t *);
typedef unsigned int (*bv_eglSwapBuffers_fn)(void *, void *);
typedef void *(*bv_eglGetProcAddress_fn)(const char *);

struct bootvid_gl_ops {
    bv_glTexImage2D_fn tex_image_2d;
    bv_glTexSubImage2D_fn tex_sub_image_2d;
    bv_glTexStorage2D_fn tex_storage_2d;
    bv_glBindTexture_fn bind_texture;
    bv_glDeleteTextures_fn delete_textures;
    bv_glPixelStorei_fn pixel_storei;
    bv_glGetIntegerv_fn get_integerv;
    bv_eglSwapBuffers_fn egl_swap_buffers;
    bv_eglGetProcAddress_fn egl_get_proc_address;
};

struct bootvid_state {
    int init_done;            /* 0=uninitialized, 1=spawned, -1=disabled/unavailable */
    pid_t child_pid;
    char shm_path[160];
    char sentinel_path[160];
    struct bootvid_shm_hdr *hdr;
    size_t map_len;
    bv_gluint_t tex_id;
    uint32_t tex_w;
    uint32_t tex_h;
    uint32_t last_seq;
    uint32_t uploads;
};

/* Zero-initialized .bss state (keeps libengine-ui-hook.so tiny). */
static struct bootvid_state g_bv;
static struct bootvid_gl_ops g_bv_ops;
static pthread_mutex_t g_bv_mu = PTHREAD_MUTEX_INITIALIZER;
static int g_bv_active;          /* atomic fast-path flag: 1 while bootvid session is live */
static bv_gluint_t g_bv_tex_id;  /* atomic fast-path texture id for glBindTexture */
static int g_bv_fb0_stop_done;   /* atomic fast-path flag for first eglSwapBuffers */
static _Thread_local bv_gluint_t g_bv_tl_bound_tex;

extern char **environ;

static void *bv_resolve_egl(void **cache, const char *name) {
    void *fn = __atomic_load_n(cache, __ATOMIC_ACQUIRE);
    if (fn) return fn;
    fn = dlsym(RTLD_NEXT, name);
    if (!fn) {
        void *h = dlopen("libEGL.so.1", RTLD_LAZY | RTLD_NOLOAD);
        if (!h) h = dlopen("libEGL.so", RTLD_LAZY | RTLD_NOLOAD);
        if (h) fn = dlsym(h, name);
    }
    if (fn) __atomic_store_n(cache, fn, __ATOMIC_RELEASE);
    return fn;
}

static void *bv_resolve_gl(void **cache, const char *name) {
    void *fn = __atomic_load_n(cache, __ATOMIC_ACQUIRE);
    if (fn) return fn;
    fn = dlsym(RTLD_NEXT, name);
    if (!fn) {
        void *h = dlopen("libGLESv2.so.2", RTLD_LAZY | RTLD_NOLOAD);
        if (!h) h = dlopen("libGLESv2.so", RTLD_LAZY | RTLD_NOLOAD);
        if (!h) h = dlopen("libGL.so.1", RTLD_LAZY | RTLD_NOLOAD);
        if (h) fn = dlsym(h, name);
    }
    if (!fn) {
        static void *gpa_cache;
        bv_eglGetProcAddress_fn gpa = (bv_eglGetProcAddress_fn)bv_resolve_egl(&gpa_cache, "eglGetProcAddress");
        if (gpa) fn = gpa(name);
    }
    if (fn) __atomic_store_n(cache, fn, __ATOMIC_RELEASE);
    return fn;
}

static inline bv_glTexImage2D_fn bv_real_tex_image_2d(void) {
    if (g_bv_ops.tex_image_2d) return g_bv_ops.tex_image_2d;
    static void *c;
    return (bv_glTexImage2D_fn)bv_resolve_gl(&c, "glTexImage2D");
}

static inline bv_glTexSubImage2D_fn bv_real_tex_sub_image_2d(void) {
    if (g_bv_ops.tex_sub_image_2d) return g_bv_ops.tex_sub_image_2d;
    static void *c;
    return (bv_glTexSubImage2D_fn)bv_resolve_gl(&c, "glTexSubImage2D");
}

static inline bv_glTexStorage2D_fn bv_real_tex_storage_2d(void) {
    if (g_bv_ops.tex_storage_2d) return g_bv_ops.tex_storage_2d;
    static void *c;
    return (bv_glTexStorage2D_fn)bv_resolve_gl(&c, "glTexStorage2D");
}

static inline bv_glBindTexture_fn bv_real_bind_texture(void) {
    if (g_bv_ops.bind_texture) return g_bv_ops.bind_texture;
    static void *c;
    return (bv_glBindTexture_fn)bv_resolve_gl(&c, "glBindTexture");
}

static inline bv_glDeleteTextures_fn bv_real_delete_textures(void) {
    if (g_bv_ops.delete_textures) return g_bv_ops.delete_textures;
    static void *c;
    return (bv_glDeleteTextures_fn)bv_resolve_gl(&c, "glDeleteTextures");
}

static inline bv_glPixelStorei_fn bv_real_pixel_storei(void) {
    if (g_bv_ops.pixel_storei) return g_bv_ops.pixel_storei;
    static void *c;
    return (bv_glPixelStorei_fn)bv_resolve_gl(&c, "glPixelStorei");
}

static inline bv_glGetIntegerv_fn bv_real_get_integerv(void) {
    if (g_bv_ops.get_integerv) return g_bv_ops.get_integerv;
    static void *c;
    return (bv_glGetIntegerv_fn)bv_resolve_gl(&c, "glGetIntegerv");
}

static inline bv_eglSwapBuffers_fn bv_real_egl_swap_buffers(void) {
    if (g_bv_ops.egl_swap_buffers) return g_bv_ops.egl_swap_buffers;
    static void *c;
    return (bv_eglSwapBuffers_fn)bv_resolve_egl(&c, "eglSwapBuffers");
}

static inline bv_eglGetProcAddress_fn bv_real_egl_get_proc_address(void) {
    if (g_bv_ops.egl_get_proc_address) return g_bv_ops.egl_get_proc_address;
    static void *c;
    return (bv_eglGetProcAddress_fn)bv_resolve_egl(&c, "eglGetProcAddress");
}

static const char *bv_sentinel_path(void) {
    const char *env = getenv("ENGINEX_BOOTVID_SENTINEL");
    return (env && env[0]) ? env : BOOTVID_DEFAULT_SENTINEL_PATH;
}

static int bv_is_portrait_deck(void) {
    const char *env = getenv("ENGINEX_BOOTVID_PORTRAIT");
    if (env && env[0]) return env[0] == '1';
    int fd = open("/sys/firmware/devicetree/base/compatible", O_RDONLY | O_CLOEXEC);
    if (fd < 0) return 0;
    char buf[256];
    ssize_t n = read(fd, buf, sizeof(buf) - 1);
    close(fd);
    if (n <= 0) return 0;
    /* compatible strings are NUL-separated; replace NUL with space for strstr(). */
    for (ssize_t i = 0; i < n; i++) {
        if (buf[i] == '\0') buf[i] = ' ';
    }
    buf[n] = '\0';
    return strstr(buf, "rmz2") != NULL || strstr(buf, "systemone") != NULL;
}

static int bv_find_player_bin(char *out, size_t out_sz) {
    const char *env = getenv("ENGINEX_BOOTVID_BIN");
    if (env && env[0]) {
        if (access(env, X_OK) == 0 && snprintf(out, out_sz, "%s", env) < (int)out_sz) return 1;
        return 0;
    }
    /* Prefer enginex-bootvid sibling to libengine-ui-hook.so (Gen-2/AZ04 bundle layout). */
    Dl_info dli;
    if (dladdr((const void *)&bv_find_player_bin, &dli) && dli.dli_fname && dli.dli_fname[0]) {
        const char *slash = strrchr(dli.dli_fname, '/');
        if (slash) {
            size_t dir_len = (size_t)(slash - dli.dli_fname);
            if (dir_len + 32 < out_sz) {
                char cand[256];
                if (snprintf(cand, sizeof(cand), "%.*s/../bin/enginex-bootvid", (int)dir_len, dli.dli_fname) < (int)sizeof(cand) &&
                    access(cand, X_OK) == 0 && snprintf(out, out_sz, "%s", cand) < (int)out_sz) {
                    return 1;
                }
                if (snprintf(cand, sizeof(cand), "%.*s/enginex-bootvid", (int)dir_len, dli.dli_fname) < (int)sizeof(cand) &&
                    access(cand, X_OK) == 0 && snprintf(out, out_sz, "%s", cand) < (int)out_sz) {
                    return 1;
                }
            }
        }
    }
    static const char *const paths[] = {
        "/data/enginex/bundle/bin/enginex-bootvid",
        "/data/enginex/bin/enginex-bootvid",
        "/usr/local/lib/enginex/enginex-bootvid",
        "/usr/local/bin/enginex-bootvid",
    };
    for (size_t i = 0; i < sizeof(paths) / sizeof(paths[0]); i++) {
        if (access(paths[i], X_OK) == 0 && snprintf(out, out_sz, "%s", paths[i]) < (int)out_sz) {
            return 1;
        }
    }
    return 0;
}

static int bv_find_clip(const char *ui_root, char *out, size_t out_sz) {
    const char *env = getenv("ENGINEX_BOOTVID_CLIP");
    if (env && env[0]) {
        if (access(env, R_OK) == 0 && snprintf(out, out_sz, "%s", env) < (int)out_sz) return 1;
        return 0;
    }
    const char *dir = bv_is_portrait_deck() ? "800x1280" : "1280x800";
    if (snprintf(out, out_sz, "%s/icons/splash/%s/intro.mp4", ui_root, dir) < (int)out_sz &&
        access(out, R_OK) == 0) {
        return 1;
    }
    return 0;
}

static void bv_touch_fb0_stop_once(void) {
    if (__atomic_exchange_n(&g_bv_fb0_stop_done, 1, __ATOMIC_ACQ_REL)) return;
    const char *stop_path = getenv("ENGINEX_BOOTVID_STOP_FILE");
    if (!stop_path || !stop_path[0]) stop_path = BOOTVID_DEFAULT_STOP_FILE;
    /* Only touch if parent dir exists (e.g. /run/enginex on deck); ignore errors in sandboxes. */
    int fd = open(stop_path, O_WRONLY | O_CREAT | O_CLOEXEC, 0644);
    if (fd >= 0) close(fd);
}

static void bv_stop_locked(void) {
    __atomic_store_n(&g_bv_active, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&g_bv_tex_id, 0u, __ATOMIC_RELEASE);
    if (g_bv.hdr) {
        __atomic_store_n(&g_bv.hdr->stop_req, 1u, __ATOMIC_RELEASE);
    }
    if (g_bv.child_pid > 0) {
        pid_t pid = g_bv.child_pid;
        g_bv.child_pid = 0;
        (void)kill(pid, SIGTERM);
        int status = 0;
        for (int i = 0; i < 15; i++) {
            pid_t r = waitpid(pid, &status, WNOHANG);
            if (r == pid || (r < 0 && errno == ECHILD)) break;
            struct timespec ts = {0, 5000000L};
            nanosleep(&ts, NULL);
        }
        if (waitpid(pid, &status, WNOHANG) == 0) {
            (void)kill(pid, SIGKILL);
            (void)waitpid(pid, &status, 0);
        }
    }
    if (g_bv.hdr && g_bv.map_len) {
        munmap(g_bv.hdr, g_bv.map_len);
        g_bv.hdr = NULL;
        g_bv.map_len = 0;
    }
    if (g_bv.shm_path[0]) {
        unlink(g_bv.shm_path);
        g_bv.shm_path[0] = '\0';
    }
    if (g_bv.sentinel_path[0]) {
        unlink(g_bv.sentinel_path);
        g_bv.sentinel_path[0] = '\0';
    }
    g_bv.tex_id = 0;
    g_bv.tex_w = 0;
    g_bv.tex_h = 0;
    g_bv.last_seq = 0;
}

static void bootvid_stop(void) {
    pthread_mutex_lock(&g_bv_mu);
    bv_stop_locked();
    pthread_mutex_unlock(&g_bv_mu);
}

static void bootvid_clear_stale_sentinel(void) {
    const char *sp = bv_sentinel_path();
    if (sp && sp[0]) unlink(sp);
}

/* Spawn enginex-bootvid asynchronously (<1 ms). Safe to call multiple times; runs once. */
static __attribute__((unused)) int bootvid_start(const char *ui_root, int enabled) {
    pthread_mutex_lock(&g_bv_mu);
    if (g_bv.init_done != 0) {
        int ok = (g_bv.init_done > 0);
        pthread_mutex_unlock(&g_bv_mu);
        return ok;
    }
    const char *sentinel = bv_sentinel_path();
    if (sentinel && sentinel[0]) unlink(sentinel);

    const char *env_toggle = getenv("ENGINEX_BOOTVID");
    if (!enabled || (env_toggle && strcmp(env_toggle, "0") == 0)) {
        g_bv.init_done = -1;
        pthread_mutex_unlock(&g_bv_mu);
        return 0;
    }

    char bin[256], clip[256];
    if (!bv_find_player_bin(bin, sizeof(bin)) || !bv_find_clip(ui_root, clip, sizeof(clip))) {
        g_bv.init_done = -1;
        pthread_mutex_unlock(&g_bv_mu);
        return 0;
    }

    const char *shm_dir = (access("/dev/shm", W_OK) == 0) ? "/dev/shm" : "/tmp";
    snprintf(g_bv.shm_path, sizeof(g_bv.shm_path), "%s/enginex-bootvid.%ld", shm_dir, (long)getpid());
    snprintf(g_bv.sentinel_path, sizeof(g_bv.sentinel_path), "%s", sentinel);
    unlink(g_bv.shm_path);

    const char *threads_arg = getenv("ENGINEX_BOOTVID_THREADS");
#if defined(__aarch64__)
    if (!threads_arg || !threads_arg[0]) threads_arg = "2";
#else
    if (!threads_arg || !threads_arg[0]) threads_arg = "1";
#endif
    const char *max_sec_arg = getenv("ENGINEX_BOOTVID_MAX_SEC");
    if (!max_sec_arg || !max_sec_arg[0]) max_sec_arg = "30";

    const char *delay_arg = getenv("ENGINEX_BOOTVID_START_DELAY_MS");
    if (!delay_arg || !delay_arg[0]) delay_arg = "5000";

    const char *no_wait_env = getenv("ENGINEX_BOOTVID_NO_WAIT");
    int no_wait = (no_wait_env && no_wait_env[0] == '1');

    char *argv_spawn[16];
    int argc_spawn = 0;
    argv_spawn[argc_spawn++] = bin;
    argv_spawn[argc_spawn++] = (char *)"shm";
    argv_spawn[argc_spawn++] = clip;
    argv_spawn[argc_spawn++] = g_bv.shm_path;
    argv_spawn[argc_spawn++] = (char *)"--sentinel";
    argv_spawn[argc_spawn++] = g_bv.sentinel_path;
    argv_spawn[argc_spawn++] = (char *)"--threads";
    argv_spawn[argc_spawn++] = (char *)threads_arg;
    argv_spawn[argc_spawn++] = (char *)"--max-sec";
    argv_spawn[argc_spawn++] = (char *)max_sec_arg;
    argv_spawn[argc_spawn++] = (char *)"--start-delay-ms";
    argv_spawn[argc_spawn++] = (char *)delay_arg;
    if (no_wait) argv_spawn[argc_spawn++] = (char *)"--no-wait-start";
    argv_spawn[argc_spawn] = NULL;

    posix_spawn_file_actions_t fa;
    int fa_ok = (posix_spawn_file_actions_init(&fa) == 0);
    if (fa_ok) {
        (void)posix_spawn_file_actions_addopen(&fa, STDIN_FILENO, "/dev/null", O_RDONLY, 0);
    }

    pid_t pid = 0;
    int rc = posix_spawn(&pid, bin, fa_ok ? &fa : NULL, NULL, argv_spawn, environ);
    if (fa_ok) posix_spawn_file_actions_destroy(&fa);

    if (rc != 0 || pid <= 0) {
        g_bv.shm_path[0] = '\0';
        g_bv.sentinel_path[0] = '\0';
        g_bv.init_done = -1;
        pthread_mutex_unlock(&g_bv_mu);
        return 0;
    }

    g_bv.child_pid = pid;
    g_bv.init_done = 1;
    __atomic_store_n(&g_bv_active, 1, __ATOMIC_RELEASE);
    fprintf(stderr, "engine-ui-hook: bootvid started (pid=%ld clip=%s threads=%s delay=%sms)\n",
            (long)pid, clip, threads_arg, delay_arg);
    pthread_mutex_unlock(&g_bv_mu);
    return 1;
}

static int bv_ensure_shm_mapped_locked(void) {
    if (g_bv.hdr) return 1;
    if (!g_bv.shm_path[0]) return 0;
    int fd = open(g_bv.shm_path, O_RDWR | O_CLOEXEC);
    if (fd < 0) return 0;
    struct stat st;
    if (fstat(fd, &st) < 0 || st.st_size < (off_t)sizeof(struct bootvid_shm_hdr)) {
        close(fd);
        return 0;
    }
    size_t map_len = (size_t)st.st_size;
    void *mem = mmap(NULL, map_len, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    close(fd);
    if (mem == MAP_FAILED) return 0;

    struct bootvid_shm_hdr *hdr = (struct bootvid_shm_hdr *)mem;
    uint32_t magic = __atomic_load_n(&hdr->magic, __ATOMIC_ACQUIRE);
    if (magic != BOOTVID_SHM_MAGIC ||
        hdr->version != BOOTVID_SHM_VERSION ||
        hdr->tex_w < BOOTVID_MIN_DIM || hdr->tex_h < BOOTVID_MIN_DIM ||
        hdr->tex_w > BOOTVID_MAX_DIM || hdr->tex_h > (BOOTVID_MAX_DIM * 3u) / 2u ||
        hdr->slot_bytes != hdr->tex_w * hdr->tex_h ||
        (size_t)hdr->slot0_off + hdr->slot_bytes > map_len ||
        (size_t)hdr->slot1_off + hdr->slot_bytes > map_len) {
        munmap(mem, map_len);
        return 0;
    }
    g_bv.hdr = hdr;
    g_bv.map_len = map_len;
    return 1;
}

static int bv_try_hijack_sentinel_upload(bv_glenum_t target, bv_glint_t level,
                                         bv_glsizei_t width, bv_glsizei_t height,
                                         const void *pixels) {
    if (target != BV_GL_TEXTURE_2D || level != 0) return 0;
    if (!bootvid_sentinel_matches(pixels, width, height)) return 0;

    bv_glTexImage2D_fn real_tex = bv_real_tex_image_2d();
    if (!real_tex) return 0;

    pthread_mutex_lock(&g_bv_mu);
    if (!__atomic_load_n(&g_bv_active, __ATOMIC_ACQUIRE) || !bv_ensure_shm_mapped_locked()) {
        pthread_mutex_unlock(&g_bv_mu);
        return 0;
    }
    struct bootvid_shm_hdr *hdr = g_bv.hdr;
    uint32_t seq = __atomic_load_n(&hdr->seq, __ATOMIC_ACQUIRE);
    if (seq == 0) {
        pthread_mutex_unlock(&g_bv_mu);
        return 0;
    }
    uint32_t slot = __atomic_load_n(&hdr->active_slot, __ATOMIC_ACQUIRE) & 1u;
    const uint8_t *src = (const uint8_t *)hdr + (slot ? hdr->slot1_off : hdr->slot0_off);
    uint32_t tw = hdr->tex_w;
    uint32_t th = hdr->tex_h;

    bv_glGetIntegerv_fn real_get = bv_real_get_integerv();
    bv_glPixelStorei_fn real_ps = bv_real_pixel_storei();
    bv_glint_t prev_align = 4;
    bv_glint_t prev_row_len = 0;
    if (real_get) {
        real_get(BV_GL_UNPACK_ALIGNMENT, &prev_align);
        real_get(BV_GL_UNPACK_ROW_LENGTH, &prev_row_len);
    }
    if (real_ps && prev_align != 1) real_ps(BV_GL_UNPACK_ALIGNMENT, 1);
    if (real_ps && prev_row_len != 0) real_ps(BV_GL_UNPACK_ROW_LENGTH, 0);

    real_tex(BV_GL_TEXTURE_2D, 0, (bv_glint_t)BV_GL_LUMINANCE,
             (bv_glsizei_t)tw, (bv_glsizei_t)th, 0,
             BV_GL_LUMINANCE, BV_GL_UNSIGNED_BYTE, src);

    if (real_ps && prev_row_len != 0) real_ps(BV_GL_UNPACK_ROW_LENGTH, prev_row_len);
    if (real_ps && prev_align != 1) real_ps(BV_GL_UNPACK_ALIGNMENT, prev_align);

    g_bv.tex_id = g_bv_tl_bound_tex;
    g_bv.tex_w = tw;
    g_bv.tex_h = th;
    g_bv.last_seq = seq;
    g_bv.uploads = 1;
    __atomic_store_n(&hdr->display_started, 1u, __ATOMIC_RELEASE);
    __atomic_store_n(&g_bv_tex_id, g_bv_tl_bound_tex, __ATOMIC_RELEASE);
    fprintf(stderr, "engine-ui-hook: bootvid bound GL tex=%u (%ux%u YUV420P -> %ux%u LUMINANCE)\n",
            g_bv.tex_id, hdr->width, hdr->height, tw, th);
    pthread_mutex_unlock(&g_bv_mu);
    return 1;
}

static void bootvid_on_tex_image_2d(bv_glenum_t target, bv_glint_t level, bv_glint_t internalformat,
                                    bv_glsizei_t width, bv_glsizei_t height, bv_glint_t border,
                                    bv_glenum_t format, bv_glenum_t type, const void *pixels) {
    if (__builtin_expect(__atomic_load_n(&g_bv_active, __ATOMIC_RELAXED), 0) &&
        width == (bv_glsizei_t)BOOTVID_SENTINEL_W &&
        height == (bv_glsizei_t)BOOTVID_SENTINEL_H &&
        pixels != NULL) {
        if (bv_try_hijack_sentinel_upload(target, level, width, height, pixels)) {
            return;
        }
    }
    bv_glTexImage2D_fn real = bv_real_tex_image_2d();
    if (real) real(target, level, internalformat, width, height, border, format, type, pixels);
}

static void bootvid_on_tex_storage_2d(bv_glenum_t target, bv_glsizei_t levels,
                                      bv_glenum_t internalformat,
                                      bv_glsizei_t width, bv_glsizei_t height) {
    /* Qt 6 QRhiGles2 on GLES 3.0 may allocate QImage textures via immutable glTexStorage2D
     * followed by glTexSubImage2D. Keep sentinel dimensions mutable while bootvid is active
     * so if glTexSubImage2D carries our sentinel magic, we can cleanly reallocate it as a
     * GL_LUMINANCE Wx(H*3/2) texture at any video resolution. */
    if (__builtin_expect(__atomic_load_n(&g_bv_active, __ATOMIC_RELAXED), 0) &&
        target == BV_GL_TEXTURE_2D && levels == 1 &&
        width == (bv_glsizei_t)BOOTVID_SENTINEL_W &&
        height == (bv_glsizei_t)BOOTVID_SENTINEL_H) {
        bv_glTexImage2D_fn real_tex = bv_real_tex_image_2d();
        if (real_tex) {
            real_tex(BV_GL_TEXTURE_2D, 0, (bv_glint_t)BV_GL_RGBA, width, height, 0,
                     BV_GL_RGBA, BV_GL_UNSIGNED_BYTE, NULL);
            return;
        }
    }
    bv_glTexStorage2D_fn real = bv_real_tex_storage_2d();
    if (real) real(target, levels, internalformat, width, height);
}

static void bootvid_on_tex_sub_image_2d(bv_glenum_t target, bv_glint_t level,
                                        bv_glint_t xoffset, bv_glint_t yoffset,
                                        bv_glsizei_t width, bv_glsizei_t height,
                                        bv_glenum_t format, bv_glenum_t type, const void *pixels) {
    if (__builtin_expect(__atomic_load_n(&g_bv_active, __ATOMIC_RELAXED), 0) &&
        xoffset == 0 && yoffset == 0 &&
        width == (bv_glsizei_t)BOOTVID_SENTINEL_W &&
        height == (bv_glsizei_t)BOOTVID_SENTINEL_H &&
        pixels != NULL) {
        if (bv_try_hijack_sentinel_upload(target, level, width, height, pixels)) {
            return;
        }
    }
    bv_glTexSubImage2D_fn real = bv_real_tex_sub_image_2d();
    if (real) real(target, level, xoffset, yoffset, width, height, format, type, pixels);
}

static void bootvid_on_bind_texture(bv_glenum_t target, bv_gluint_t texture) {
    if (target == BV_GL_TEXTURE_2D) {
        g_bv_tl_bound_tex = texture;
    }
    bv_glBindTexture_fn real = bv_real_bind_texture();
    if (real) real(target, texture);

    if (__builtin_expect(!__atomic_load_n(&g_bv_active, __ATOMIC_RELAXED), 1)) return;
    if (target != BV_GL_TEXTURE_2D || texture == 0) return;
    if (texture != __atomic_load_n(&g_bv_tex_id, __ATOMIC_ACQUIRE)) return;

    pthread_mutex_lock(&g_bv_mu);
    if (__atomic_load_n(&g_bv_active, __ATOMIC_ACQUIRE) &&
        g_bv.hdr && g_bv.tex_id == texture) {
        uint32_t seq = __atomic_load_n(&g_bv.hdr->seq, __ATOMIC_ACQUIRE);
        if (seq > 0 && seq != g_bv.last_seq) {
            uint32_t slot = __atomic_load_n(&g_bv.hdr->active_slot, __ATOMIC_ACQUIRE) & 1u;
            const uint8_t *src = (const uint8_t *)g_bv.hdr + (slot ? g_bv.hdr->slot1_off : g_bv.hdr->slot0_off);
            bv_glTexSubImage2D_fn real_sub = bv_real_tex_sub_image_2d();
            if (real_sub) {
                bv_glGetIntegerv_fn real_get = bv_real_get_integerv();
                bv_glPixelStorei_fn real_ps = bv_real_pixel_storei();
                bv_glint_t prev_align = 4;
                bv_glint_t prev_row_len = 0;
                if (real_get) {
                    real_get(BV_GL_UNPACK_ALIGNMENT, &prev_align);
                    real_get(BV_GL_UNPACK_ROW_LENGTH, &prev_row_len);
                }
                if (real_ps && prev_align != 1) real_ps(BV_GL_UNPACK_ALIGNMENT, 1);
                if (real_ps && prev_row_len != 0) real_ps(BV_GL_UNPACK_ROW_LENGTH, 0);

                real_sub(BV_GL_TEXTURE_2D, 0, 0, 0,
                         (bv_glsizei_t)g_bv.tex_w, (bv_glsizei_t)g_bv.tex_h,
                         BV_GL_LUMINANCE, BV_GL_UNSIGNED_BYTE, src);

                if (real_ps && prev_row_len != 0) real_ps(BV_GL_UNPACK_ROW_LENGTH, prev_row_len);
                if (real_ps && prev_align != 1) real_ps(BV_GL_UNPACK_ALIGNMENT, prev_align);
                g_bv.last_seq = seq;
                g_bv.uploads++;
            }
        }
    }
    pthread_mutex_unlock(&g_bv_mu);
}

static void bootvid_on_delete_textures(bv_glsizei_t n, const bv_gluint_t *textures) {
    if (__builtin_expect(__atomic_load_n(&g_bv_active, __ATOMIC_RELAXED), 0) &&
        n > 0 && textures != NULL) {
        bv_gluint_t tid = __atomic_load_n(&g_bv_tex_id, __ATOMIC_ACQUIRE);
        if (tid != 0) {
            for (bv_glsizei_t i = 0; i < n; i++) {
                if (textures[i] == tid) {
                    fprintf(stderr, "engine-ui-hook: bootvid texture deleted after %u uploads, stopping\n",
                            g_bv.uploads);
                    bootvid_stop();
                    break;
                }
            }
        }
    }
    bv_glDeleteTextures_fn real = bv_real_delete_textures();
    if (real) real(n, textures);
}

static unsigned int bootvid_on_egl_swap_buffers(void *dpy, void *surface, int is_eng) {
    if (__builtin_expect(!__atomic_load_n(&g_bv_fb0_stop_done, __ATOMIC_RELAXED), 0) && is_eng) {
        bv_touch_fb0_stop_once();
    }
    bv_eglSwapBuffers_fn real = bv_real_egl_swap_buffers();
    return real ? real(dpy, surface) : 0u;
}

#endif /* ENGINEX_BOOTVID_HOOK_H */
