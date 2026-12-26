/* Sandbox-only. Never ship this library.
 * Engine's windows are ARGB8888. The display of a unit takes that for its first plane, the virtual card of a build host takes XRGB8888 there
 * and refuses Engine's first mode set ("Could not set DRM mode for screen Virtual1 (Invalid argument)"), with every version of ours and with the
 * official Engine alone. The same memory is announced as XRGB8888 here; nothing else changes.
 * SCREEN_MODE=800x1280: the card says it has that one mode (SYSTEM ONE's panel stands upright, the virtual card is 1280 x 800).
 * SCREEN_PANEL=270: the connector says how the panel is built in, as a unit's panel driver does from the "rotation" of the device tree (the kernel's
 * of_drm_get_panel_orientation). The start picture's service of the 64-bit models turns its picture by it. */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

struct mode { uint32_t clock; uint16_t h, h0, h1, ht, hskew, v, v0, v1, vt, vscan; uint32_t hz, flags, type; char name[32]; };
struct connector { uint32_t id, encoder, type, type_id; int connection; uint32_t mm_w, mm_h; int subpixel, n_modes; struct mode *modes; int n_props; uint32_t *props;
                   uint64_t *values; };

struct choice { uint64_t value; char name[32]; };
struct prop { uint32_t id, flags; char name[32]; int n_values; uint64_t *values; int n_enums; struct choice *enums; int n_blobs; uint32_t *blobs; };
enum { ORIENTATION = 0x7ffffff0 };

/* The connector's list gets one more: the program that asked frees it with free(), as libdrm does. */
static void say_panel(struct connector *c, int deg) {
    const size_t n = (size_t)c->n_props;
    uint32_t *props = realloc(c->props, (n + 1) * sizeof *props);
    if (props) c->props = props;
    uint64_t *values = realloc(c->values, (n + 1) * sizeof *values);
    if (values) c->values = values;
    if (!props || !values) return;
    props[n] = ORIENTATION;
    values[n] = deg == 180 ? 1 : deg == 270 ? 2 : deg == 90 ? 3 : 0;
    c->n_props++;
}

struct connector *drmModeGetConnector(int fd, uint32_t id) {
    struct connector *(*real)(int, uint32_t) = dlsym(RTLD_NEXT, "drmModeGetConnector");
    struct connector *c = real(fd, id);
    const char *want = getenv("SCREEN_MODE");
    unsigned w, h;
    if (c && c->n_modes > 0 && want && sscanf(want, "%ux%u", &w, &h) == 2) {
        c->modes[0] = (struct mode){(w + 80) * (h + 20) * 60 / 1000, (uint16_t)w, (uint16_t)(w + 24), (uint16_t)(w + 48), (uint16_t)(w + 80), 0,
                                    (uint16_t)h, (uint16_t)(h + 4), (uint16_t)(h + 10), (uint16_t)(h + 20), 0, 60, 0, 8 | 64 /* preferred */, ""};
        snprintf(c->modes[0].name, sizeof c->modes[0].name, "%ux%u", w, h);
        c->n_modes = 1;
    }
    const char *turn = getenv("SCREEN_PANEL");
    if (c && turn && turn[0]) say_panel(c, atoi(turn));
    return c;
}

struct prop *drmModeGetProperty(int fd, uint32_t id) {
    struct prop *(*real)(int, uint32_t) = dlsym(RTLD_NEXT, "drmModeGetProperty");
    if (id != ORIENTATION) return real(fd, id);
    static const char *const names[] = {"Normal", "Upside Down", "Left Side Up", "Right Side Up"};
    struct prop *p = calloc(1, sizeof *p);
    if (!p || !(p->enums = calloc(4, sizeof *p->enums))) { free(p); return NULL; }
    p->id = id;
    p->flags = 1 << 2 | 1 << 3; /* immutable, one of */
    strcpy(p->name, "panel orientation");
    p->n_enums = 4;
    for (int i = 0; i < 4; i++) { p->enums[i].value = (uint64_t)i; strcpy(p->enums[i].name, names[i]); }
    return p;
}

static uint32_t opaque(uint32_t format) { return format == 0x34325241u /* AR24 */ ? 0x34325258u /* XR24 */ : format; }

int drmModeAddFB2(int fd, uint32_t w, uint32_t h, uint32_t format, const uint32_t handles[4], const uint32_t pitches[4], const uint32_t offsets[4],
                  uint32_t *id, uint32_t flags) {
    int (*real)(int, uint32_t, uint32_t, uint32_t, const uint32_t *, const uint32_t *, const uint32_t *, uint32_t *, uint32_t) = dlsym(RTLD_NEXT, "drmModeAddFB2");
    return real(fd, w, h, opaque(format), handles, pitches, offsets, id, flags);
}

int drmModeAddFB2WithModifiers(int fd, uint32_t w, uint32_t h, uint32_t format, const uint32_t handles[4], const uint32_t pitches[4],
                               const uint32_t offsets[4], const uint64_t modifier[4], uint32_t *id, uint32_t flags) {
    int (*real)(int, uint32_t, uint32_t, uint32_t, const uint32_t *, const uint32_t *, const uint32_t *, const uint64_t *, uint32_t *, uint32_t) =
        dlsym(RTLD_NEXT, "drmModeAddFB2WithModifiers");
    return real(fd, w, h, opaque(format), handles, pitches, offsets, modifier, id, flags);
}
