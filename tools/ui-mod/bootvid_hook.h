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
 *   6. On Engine's first eglSwapBuffers(), we touch /run/enginex/bootvid.stop so any
 *      early /dev/fb0 player exits cleanly before Engine takes the display.
 *   7. 32-bit second-generation units: the ALSA hook has started the film long before our Engine (bv_film_start), on the screen
 *      itself (tools/bootvid/start_film.h). It has a shared memory and a sentinel of the same kind, so our Engine's splash
 *      goes on with it where it is (bv_film_goes_on) in place of a film of its own. First-generation units have only this film:
 *      enginex-start-film.service starts it, before Engine. Where it does not run (after a crash, or it cannot) the still picture stands.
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
#include <strings.h>
#include <sys/ioctl.h>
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

/* #475. Both the early framebuffer player and the QML hand-off use this
 * decision. The built-in film defaults on in stock mode only. Other modes
 * keep the still logo until their own QML scene is ready, even if the image
 * or stream-sync's cached boot configuration is missing. */
static int bv_film_on(const char *ui_root) {
    char path[256], line[128];
    int on = 1, stock = 1, continued = 0;
    if (snprintf(path, sizeof(path), "%s/settings.conf", ui_root) >= (int)sizeof(path)) return 0;
    int fd = open(path, O_RDONLY | O_CLOEXEC | O_NOFOLLOW | O_NONBLOCK);
    if (fd < 0) {
        /* No settings on a fresh install. A missing /data tree or an orphaned
         * splash snapshot, however, is not a reliable stock selection. */
        if (errno != ENOENT || access(ui_root, F_OK)) return 0;
        if (snprintf(path, sizeof(path), "%s/boot-splash-config.qml", ui_root) >= (int)sizeof(path)) return 0;
        return access(path, F_OK) < 0 && errno == ENOENT;
    }
    struct stat st;
    FILE *f;
    /* Never wait for a pipe or scan a corrupt image as text at startup.
     * This is the 1 MiB settings import limit in webui/settings_file.go. */
    if (fstat(fd, &st) || !S_ISREG(st.st_mode) || st.st_size > (1 << 20) || !(f = fdopen(fd, "r"))) {
        close(fd);
        return 0;
    }
    while (fgets(line, sizeof(line), f)) {
        const int tail = continued;
        continued = strchr(line, '\n') == NULL && !feof(f);
        if (tail || continued) continue; /* e.g. a long custom_pads= line */
        /* Trim before comparing the two 10-byte prefixes. Always read
         * the value from the fixed buffer, even on a whitespace-only line. */
        size_t n = strlen(line);
        while (n && strchr(" \t\r\n", line[n - 1])) line[--n] = '\0';
        const size_t start = strspn(line, " \t");
        if (start > n || n - start < 10) continue;
        if (start) memmove(line, line + start, n - start + 1);
        if (!memcmp(line, "boot_film=", 10)) on = strcmp(line + 10, "0") && strcasecmp(line + 10, "false");
        if (!memcmp(line, "boot_anim=", 10)) {
            const char *mode = line + 10;
            if (!strcmp(mode, "stock")) stock = 1;
            else if (!strcmp(mode, "custom") || !strcmp(mode, "cyber") || !strcmp(mode, "vinyl") || !strcmp(mode, "minimal")) stock = 0;
        }
    }
    const int play = stock && on && !ferror(f);
    fclose(f);
    return play;
}

/* SplashScreen.qml (splash_anim.py) learns the choice from this picture: 1x1 plays the film, 2x1 leaves the still start
 * picture. Written before UI-pack QML loads; on PRIME 4+ a missing switch also leaves the still picture. */
#define BV_FILM_SWITCH_PATH "/tmp/enginex-boot-film.png"
static const unsigned char bv_film_play_png[] = {
    0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01,
    0x00, 0x00, 0x00, 0x01, 0x08, 0x00, 0x00, 0x00, 0x00, 0x3a, 0x7e, 0x9b, 0x55, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
    0x54, 0x78, 0xda, 0x63, 0x60, 0x00, 0x00, 0x00, 0x02, 0x00, 0x01, 0xe5, 0x27, 0xde, 0xfc, 0x00, 0x00, 0x00, 0x00, 0x49,
    0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82};
static const unsigned char bv_film_off_png[] = {
    0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x02,
    0x00, 0x00, 0x00, 0x01, 0x08, 0x00, 0x00, 0x00, 0x00, 0xd1, 0x49, 0x20, 0x56, 0x00, 0x00, 0x00, 0x0b, 0x49, 0x44, 0x41,
    0x54, 0x78, 0xda, 0x63, 0x60, 0x60, 0x00, 0x00, 0x00, 0x03, 0x00, 0x01, 0x2b, 0x09, 0x4d, 0x84, 0x00, 0x00, 0x00, 0x00,
    0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82};

/* 1x2: the film runs already, the splash shows it from where it is (splash_anim.py scBootAnimRunning). */
static const unsigned char bv_film_runs_png[] = {
    0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01,
    0x00, 0x00, 0x00, 0x02, 0x08, 0x00, 0x00, 0x00, 0x00, 0xbc, 0xea, 0xe9, 0xfb, 0x00, 0x00, 0x00, 0x0c, 0x49, 0x44, 0x41,
    0x54, 0x78, 0xda, 0x63, 0x60, 0x60, 0x60, 0x00, 0x00, 0x00, 0x04, 0x00, 0x01, 0xc8, 0xea, 0xeb, 0xf9, 0x00, 0x00, 0x00,
    0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82};

/* 2x2: the film runs already and may come to its end, for it is nearly over when Engine is ready: a first-generation deck (splash_anim.py filmLeft). */
static const unsigned char bv_film_first_png[] = {
    0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x02,
    0x00, 0x00, 0x00, 0x02, 0x08, 0x00, 0x00, 0x00, 0x00, 0x57, 0xdd, 0x52, 0xf8, 0x00, 0x00, 0x00, 0x0b, 0x49, 0x44, 0x41,
    0x54, 0x78, 0xda, 0x63, 0x60, 0x00, 0x01, 0x00, 0x00, 0x06, 0x00, 0x01, 0x6d, 0x28, 0x10, 0x2f, 0x00, 0x00, 0x00, 0x00,
    0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82};

static const char *bv_film_switch_path(void) {
    const char *env = getenv("ENGINEX_BOOTFILM_SWITCH");
    return (env && env[0]) ? env : BV_FILM_SWITCH_PATH;
}

enum { BV_FILM_OFF, BV_FILM_PLAY, BV_FILM_RUNS, BV_FILM_FIRST };
static void bv_write_film_switch(int what) {
    static const struct { const unsigned char *png; size_t len; } say[] = {{bv_film_off_png, sizeof(bv_film_off_png)}, {bv_film_play_png, sizeof(bv_film_play_png)},
        {bv_film_runs_png, sizeof(bv_film_runs_png)}, {bv_film_first_png, sizeof(bv_film_first_png)}};
    const char *path = bv_film_switch_path();
    const unsigned char *png = say[what].png;
    const size_t len = say[what].len;
    unlink(path);
    int fd = open(path, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0644);
    if (fd < 0) return;
    if (write(fd, png, len) != (ssize_t)len) unlink(path);
    close(fd);
}

/* First generation: our Engine is the only one that starts, there is no second-generation bundle beside the UI pack. */
static int bv_first_generation(const char *ui_root) {
    const char *force = getenv("ENGINEX_BOOTVID_FIRST"); /* tests */
    if (force && force[0]) return force[0] == '1';
#if defined(__arm__)
    char path[256];
    return snprintf(path, sizeof(path), "%s/../bundle", ui_root) < (int)sizeof(path) && access(path, F_OK) != 0;
#else
    (void)ui_root;
    return 0;
#endif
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
    if (!delay_arg || !delay_arg[0]) delay_arg = "5000"; /* Engine's splash draws the first 5 s itself */

    const char *no_wait_env = getenv("ENGINEX_BOOTVID_NO_WAIT");
    int no_wait = (no_wait_env && no_wait_env[0] == '1');

    char *argv_spawn[20];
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

static const char *bv_start_shm(void) {
    const char *env = getenv("ENGINEX_START_FILM_SHM");
    return env && env[0] ? env : "/dev/shm/enginex-bootvid.start";
}

static int bv_ensure_shm_mapped_locked(void);

/* Is the start film on? Then this Engine shows it on from where it is: its player is alive, its picture memory and its sentinel are there.
 * first: a first-generation deck, where the film starts again with an Engine that starts again, so its player may need a moment yet. */
static int bv_film_goes_on(int first) {
    int ok = 0;
    for (int i = 0; first && i < 100 && access(bv_start_shm(), F_OK) == 0 && access(bv_sentinel_path(), R_OK) != 0; i++) nanosleep(&(struct timespec){0, 5000000L}, NULL);
    pthread_mutex_lock(&g_bv_mu);
    snprintf(g_bv.shm_path, sizeof(g_bv.shm_path), "%s", bv_start_shm());
    if (access(bv_sentinel_path(), R_OK) == 0 && bv_ensure_shm_mapped_locked()) {
        const pid_t player = (pid_t)g_bv.hdr->reserved[0];
        if (player > 1 && (kill(player, 0) == 0 || errno == EPERM)) {
            snprintf(g_bv.sentinel_path, sizeof(g_bv.sentinel_path), "%s", bv_sentinel_path());
            g_bv.init_done = 1; /* child_pid stays 0: it is not ours to wait for, stop_req ends it */
            __atomic_store_n(&g_bv_active, 1, __ATOMIC_RELEASE);
            fprintf(stderr, "engine-ui-hook: start: the film goes on in Engine's splash, it is at %.2f s now\n", g_bv.hdr->pts_ms / 1000.0);
            ok = 1;
        }
    }
    if (!ok) {
        if (g_bv.hdr) munmap(g_bv.hdr, g_bv.map_len);
        g_bv.hdr = NULL;
        g_bv.map_len = 0;
        g_bv.shm_path[0] = '\0';
    }
    pthread_mutex_unlock(&g_bv_mu);
    return ok;
}

/* At pack load: read the switch, tell the splash, and start the video player only when the film is on. Once per Engine
 * start: the hook comes here for every resource tree it replaces. */
static __attribute__((unused)) int bootvid_boot(const char *ui_root, int enabled) {
    if (g_bv.init_done) return g_bv.init_done > 0;
    const int on = bv_film_on(ui_root), first = bv_first_generation(ui_root);
    if (on && bv_film_goes_on(first)) {
        bv_write_film_switch(first ? BV_FILM_FIRST : BV_FILM_RUNS);
        return 1;
    }
    bv_write_film_switch(on && !first ? BV_FILM_PLAY : BV_FILM_OFF);
    if (!on) fprintf(stderr, "engine-ui-hook: start-up film off (settings)\n");
    else if (first) fprintf(stderr, "engine-ui-hook: start: no film runs, the still start picture stays\n");
    return bootvid_start(ui_root, on && enabled && !first);
}

/* The display's device as the official Engine has it open, and the buffer that is on the screen (64-bit models: the start picture's, see
 * start_film.h). Only questions are asked and a descriptor for the buffer is made; nothing about the screen changes. -1: not to be had. */
struct bv_drm_res { uint64_t fbs, crtcs, connectors, encoders; uint32_t n_fbs, n_crtcs, n_connectors, n_encoders, min_w, max_w, min_h, max_h; };
struct bv_drm_mode { uint32_t clock; uint16_t t[10]; uint32_t vrefresh, flags, type; char name[32]; };
struct bv_drm_crtc { uint64_t connectors; uint32_t n_connectors, crtc, fb, x, y, gamma, mode_valid; struct bv_drm_mode mode; };
struct bv_drm_fb { uint32_t fb, w, h, format, flags, handles[4], pitches[4], offsets[4]; uint64_t modifier[4]; };
struct bv_drm_prime { uint32_t handle, flags; int32_t fd; };
struct bv_drm_gem { uint32_t handle, pad; };
#define BV_DRM_RES _IOWR('d', 0xA0, struct bv_drm_res)
#define BV_DRM_CRTC _IOWR('d', 0xA1, struct bv_drm_crtc)
#define BV_DRM_FB2 _IOWR('d', 0xCE, struct bv_drm_fb)
#define BV_DRM_PRIME _IOWR('d', 0x2D, struct bv_drm_prime)
#define BV_DRM_CLOSE _IOW('d', 0x09, struct bv_drm_gem)
_Static_assert(sizeof(struct bv_drm_res) == 64 && sizeof(struct bv_drm_crtc) == 104 && sizeof(struct bv_drm_fb) == 104, "the kernel's layouts");
struct bv_screen { uint32_t w, h, stride; };
static __attribute__((unused)) int bv_screen_buffer(struct bv_screen *s) {
    int dev = -1, out = -1;
    for (int fd = 3; fd < 1024 && dev < 0; fd++) {
        char link[40], to[64];
        snprintf(link, sizeof(link), "/proc/self/fd/%d", fd);
        const ssize_t n = readlink(link, to, sizeof(to) - 1);
        if (n > 0) { to[n] = 0; if (strstr(to, "/dev/dri/card")) dev = fd; }
    }
    if (dev < 0) return -1;
    uint32_t ids[8] = {0};
    struct bv_drm_res r = {.crtcs = (uintptr_t)ids, .n_crtcs = 8};
    if (ioctl(dev, BV_DRM_RES, &r) < 0) return -1;
    for (uint32_t i = 0; i < r.n_crtcs && i < 8 && out < 0; i++) {
        struct bv_drm_crtc c = {.crtc = ids[i]};
        if (ioctl(dev, BV_DRM_CRTC, &c) < 0 || !c.mode_valid || !c.fb || c.x || c.y) continue;
        struct bv_drm_fb f = {.fb = c.fb};
        if (ioctl(dev, BV_DRM_FB2, &f) < 0) continue;
        /* One plane of plain XRGB8888: what the service paints. */
        if (f.handles[0] && !f.offsets[0] && (f.format == 0x34325258u || f.format == 0x34325241u) && (!(f.flags & 2) || !f.modifier[0])) {
            struct bv_drm_prime p = {f.handles[0], O_RDWR | O_CLOEXEC, -1};
            if (ioctl(dev, BV_DRM_PRIME, &p) == 0) { out = p.fd; *s = (struct bv_screen){f.w, f.h, f.pitches[0]}; }
        }
        for (int k = 0; k < 4; k++) {
            int seen = 0;
            for (int j = 0; j < k; j++) seen |= f.handles[j] == f.handles[k];
            if (f.handles[k] && !seen) { struct bv_drm_gem g = {f.handles[k], 0}; ioctl(dev, BV_DRM_CLOSE, &g); }
        }
    }
    return out;
}

/* Which units: the 32-bit second generation, whose /dev/fb0 is the memory of the start picture, and the 64-bit ones, whose start picture's
 * buffer can be asked for (see start_film.h). SYSTEM ONE's start picture stands upright and has a film of its own. */
static int bv_start_way(void) { /* 0: none, 1: /dev/fb0, 2: the buffer on the screen, 3: that, upright */
    const char *force = getenv("ENGINEX_START_FILM");
    if (force && force[0] >= '0' && force[0] <= '3' && !force[1]) return force[0] - '0';
#if defined(__arm__)
    return 1;
#else
    char b[16] = "";
    const int fd = open("/sys/firmware/devicetree/base/inmusic,product-code", O_RDONLY | O_CLOEXEC);
    if (fd < 0) return 0;
    if (read(fd, b, sizeof(b) - 1) < 4) b[0] = 0;
    close(fd);
    return !strncmp(b, "JP24", 4) ? 2 : !strncmp(b, "RMZ2", 4) ? 3 : 0;
#endif
}

/* In the official Engine, at our first moment of control (enginex_alsa_boot_hook): the start film on the screen, or our still start picture when
 * the film is off. Returns the player, 0: none, the official picture stays. */
static __attribute__((unused)) pid_t bv_film_start(const char *custom) {
    const char *fb = getenv("ENGINEX_START_FILM_FB");
    const int way = bv_start_way();
    char ui[200], path[256], clip[256], over[256], bin[256], size[24], stride[16];
    if (!way || snprintf(ui, sizeof(ui), "%s/ui", custom) >= (int)sizeof(ui)) return 0;
    if (!fb || !fb[0]) fb = "/dev/fb0";
    snprintf(path, sizeof(path), "%s/safe-mode", ui);
    if (access(path, F_OK) == 0) return 0; /* the official software is what starts */
    snprintf(path, sizeof(path), "%s/.base-upgrade-pending", custom);
    if (access(path, F_OK) == 0) return 0;
    snprintf(clip, sizeof(clip), "%s/icons/splash/%s/start.mp4", ui, way == 3 ? "800x1280" : "1280x800");
    snprintf(over, sizeof(over), "%s/icons/splash/%s/start.ovl", ui, way == 3 ? "800x1280" : "1280x800");
    const char *missing = access(clip, R_OK) ? "no clip" : !bv_find_player_bin(bin, sizeof(bin)) ? "no player" : way == 1 && access(fb, R_OK | W_OK) ? "no frame buffer" : NULL;
    struct bv_screen s = {0, 0, 0};
    const int buffer = way >= 2 && !missing ? bv_screen_buffer(&s) : -1;
    if (way >= 2 && !missing && buffer < 0) missing = "the start picture's buffer is not to be had";
    if (missing) {
        fprintf(stderr, "engine-ui-hook: start: no start film (%s)\n", missing);
        return 0;
    }
    const int film = bv_film_on(ui);
    char *argv[24] = {bin, (char *)"start", clip, (char *)"--overlay", over, (char *)"--shm", (char *)bv_start_shm(), (char *)"--sentinel", (char *)bv_sentinel_path()};
    int n = 9;
    if (way >= 2) {
        snprintf(size, sizeof(size), "%ux%u", s.w, s.h);
        snprintf(stride, sizeof(stride), "%u", s.stride);
        char *const more[] = {(char *)"--dmabuf", (char *)"3", (char *)"--fb-size", size, (char *)"--stride", stride};
        for (int i = 0; i < 6; i++) argv[n++] = more[i];
    } else {
        argv[n++] = (char *)"--fb";
        argv[n++] = (char *)fb;
    }
    if (!film) argv[n++] = (char *)"--still";
    const char *stop = getenv("ENGINEX_BOOTVID_STOP_FILE");
    unlink(stop && stop[0] ? stop : BOOTVID_DEFAULT_STOP_FILE);
    unlink(bv_sentinel_path());
    unlink(bv_start_shm());
    const pid_t pid = fork();
    if (pid == 0) {
        setsid();
        unsetenv("LD_PRELOAD");
        const int null = open("/dev/null", O_RDWR);
        if (null >= 0) { dup2(null, 0); dup2(null, 1); if (null > 2) close(null); } /* stderr stays: what it says belongs to the journal */
        if (buffer > 3) dup2(buffer, 3);
        else if (buffer == 3) fcntl(3, F_SETFD, 0);
        for (int fd = buffer >= 0 ? 4 : 3; fd < 1024; fd++) close(fd); /* above all the screen's device, which the official Engine has open */
        execv(bin, argv);
        _exit(127);
    }
    if (buffer >= 0) close(buffer);
    fprintf(stderr, pid > 0 ? "engine-ui-hook: start: our %s, player %ld\n" : "engine-ui-hook: start: our %s could not be started (%ld)\n",
            film ? "start film" : "still start picture", (long)pid);
    return pid > 0 ? pid : 0;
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

static uint64_t bv_now_ms(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (uint64_t)t.tv_sec * 1000u + (uint64_t)t.tv_nsec / 1000000u;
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
    if (hdr->reserved[0]) { /* the start film's player copies pictures for Engine only from now on (start_film.h): the first one takes it a moment */
        __atomic_store_n(&hdr->reserved[BOOTVID_ASKS], 1u, __ATOMIC_RELEASE);
        /* 150 ms by the clock: a nap of 2 ms takes far longer while a unit loads Engine. A player that is gone gives nothing: what lies there is taken at once. */
        const pid_t player = (pid_t)hdr->reserved[0];
        const uint64_t until = bv_now_ms() + 150;
        while (!__atomic_load_n(&hdr->reserved[BOOTVID_FRESH], __ATOMIC_ACQUIRE) && bv_now_ms() < until && (kill(player, 0) == 0 || errno == EPERM))
            nanosleep(&(struct timespec){0, 2000000L}, NULL);
    }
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
