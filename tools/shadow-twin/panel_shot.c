/* Sandbox only, never shipped: what the panel really gets. The file /tmp/panel-shot.want asks for the next frame; it comes as /tmp/panel-shot.rgba:
 * width and height (32 bit each), then the rows from the bottom up. grabToImage draws an item once more on its own, upright and whole, so it cannot
 * show that something lies beside the picture on a panel that stands on its side, as nearly every model has it (#466).
 * build: arm-linux-gnueabihf-gcc -O2 -shared -fPIC -o panel-shot.so panel_shot.c -ldl, first in LD_PRELOAD (SHADOW_TWIN_PRELOAD) */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>

#define WANT "/tmp/panel-shot.want"
#define SHOT "/tmp/panel-shot.rgba"
typedef void (*read_fn)(int, int, int, int, unsigned, unsigned, void *);

static void shoot(void *display, void *surface) {
    unsigned (*query)(void *, void *, int, int *) = (unsigned (*)(void *, void *, int, int *))dlsym(RTLD_DEFAULT, "eglQuerySurface");
    void *(*address)(const char *) = (void *(*)(const char *))dlsym(RTLD_DEFAULT, "eglGetProcAddress");
    read_fn read_pixels = (read_fn)dlsym(RTLD_DEFAULT, "glReadPixels");
    if (!read_pixels && address) read_pixels = (read_fn)address("glReadPixels");
    int size[2] = {0, 0};
    if (!query || !read_pixels || !query(display, surface, 0x3057 /* EGL_WIDTH */, &size[0]) || !query(display, surface, 0x3056 /* EGL_HEIGHT */, &size[1])) return;
    const size_t bytes = (size_t)size[0] * (size_t)size[1] * 4;
    unsigned char *pixels = calloc(1, bytes ? bytes : 1);
    FILE *f = pixels ? fopen(SHOT ".new", "wb") : NULL;
    if (f) {
        const int32_t head[2] = {size[0], size[1]};
        read_pixels(0, 0, size[0], size[1], 0x1908 /* GL_RGBA */, 0x1401 /* GL_UNSIGNED_BYTE */, pixels);
        const int whole = fwrite(head, sizeof head, 1, f) == 1 && fwrite(pixels, 1, bytes, f) == bytes;
        if (!fclose(f) && whole) rename(SHOT ".new", SHOT);
    }
    free(pixels);
}

unsigned eglSwapBuffers(void *display, void *surface) {
    static unsigned (*next)(void *, void *);
    if (!next) next = (unsigned (*)(void *, void *))dlsym(RTLD_NEXT, "eglSwapBuffers");
    if (!access(WANT, F_OK)) {
        unlink(WANT);
        shoot(display, surface);
    }
    return next(display, surface);
}
