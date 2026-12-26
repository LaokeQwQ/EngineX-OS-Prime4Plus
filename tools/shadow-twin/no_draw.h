/* Sandbox only: part of the preloaded sound-card fixtures (alsa_null_fixture.c, ../az01-packer/dvs-sandbox-fixture.c). Never ship.
 * SPDX-License-Identifier: GPL-3.0-or-later */
#ifndef ENGINEX_NO_DRAW_H
#define ENGINEX_NO_DRAW_H

#include <dlfcn.h>
#include <stdlib.h>
#include <string.h>

/* SBX_NO_DRAW=1: nothing is painted. The software renderer spends 100 to 250 ms on a frame with four waveforms; a deck's
 * GPU does it within 16. Without the draw calls Engine still lays out, updates and submits every frame, at a deck's
 * rate, so what depends on its frames and timers can be measured. The screen stays black: not for screenshots. */
static int no_draw(void) {
    static int off = -1;
    if (off < 0) {
        const char *v = getenv("SBX_NO_DRAW");
        off = v && !strcmp(v, "1");
    }
    return off;
}
static void skip_arrays(unsigned mode, int first, int count) { (void)mode, (void)first, (void)count; }
static void skip_elements(unsigned mode, int count, unsigned type, const void *at) { (void)mode, (void)count, (void)type, (void)at; }

void glDrawArrays(unsigned mode, int first, int count) {
    static void (*real)(unsigned, int, int);
    if (no_draw()) return;
    if (!real) real = dlsym(RTLD_NEXT, "glDrawArrays");
    if (real) real(mode, first, count);
}

void glDrawElements(unsigned mode, int count, unsigned type, const void *at) {
    static void (*real)(unsigned, int, unsigned, const void *);
    if (no_draw()) return;
    if (!real) real = dlsym(RTLD_NEXT, "glDrawElements");
    if (real) real(mode, count, type, at);
}

void *eglGetProcAddress(const char *name) {
    static void *(*real)(const char *);
    if (no_draw() && name) {
        if (!strcmp(name, "glDrawArrays")) return (void *)skip_arrays;
        if (!strcmp(name, "glDrawElements")) return (void *)skip_elements;
    }
    if (!real) real = dlsym(RTLD_NEXT, "eglGetProcAddress");
    return real ? real(name) : NULL;
}

#endif /* ENGINEX_NO_DRAW_H */
