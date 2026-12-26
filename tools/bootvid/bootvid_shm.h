/* Shared lock-free SHM transport and sentinel metadata between enginex-bootvid
 * (static H.264 decoder process) and libengine-ui-hook.so (GLES2 YUV texture hook).
 *
 * Pure C11, zero external library dependencies. Fixed-width uint32_t layout so
 * armhf and aarch64 views are identical. */
#ifndef ENGINEX_BOOTVID_SHM_H
#define ENGINEX_BOOTVID_SHM_H

#include <errno.h>
#include <fcntl.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

#define BOOTVID_SHM_MAGIC       0x44564245u /* "EBVD" */
#define BOOTVID_SHM_VERSION     1u

#define BOOTVID_STATE_INIT      0u
#define BOOTVID_STATE_PLAYING   1u
#define BOOTVID_STATE_EOS       2u
#define BOOTVID_STATE_ERROR     3u

#define BOOTVID_CS_BT601_TV     0u
#define BOOTVID_CS_BT709_TV     1u
#define BOOTVID_CS_BT601_PC     2u
#define BOOTVID_CS_BT709_PC     3u

#define BOOTVID_SENTINEL_W      1088u
#define BOOTVID_SENTINEL_H      1088u

#define BOOTVID_DEFAULT_SENTINEL_PATH "/tmp/enginex-bootvid-surface.png"
#define BOOTVID_DEFAULT_STOP_FILE     "/run/enginex/bootvid.stop"
#define BOOTVID_DEFAULT_PTS_FILE      "/run/enginex/bootvid.pts"

#define BOOTVID_MAX_DIM         2048u
#define BOOTVID_MIN_DIM         16u

/* First 8 pixels of the 640x600 sentinel PNG (symmetric R==B, A=0xFF so RGBA
 * and BGRA and premultiplied ARGB32 byte layouts are identical). */
static const uint8_t bootvid_sentinel_magic_rgba[32] = {
    0x45, 0x58, 0x45, 0xFF,
    0x42, 0x56, 0x42, 0xFF,
    0x31, 0x9A, 0x31, 0xFF,
    0xC7, 0x2D, 0xC7, 0xFF,
    0x6E, 0xF1, 0x6E, 0xFF,
    0x84, 0x13, 0x84, 0xFF,
    0xA9, 0x5C, 0xA9, 0xFF,
    0x21, 0xDE, 0x21, 0xFF,
};

struct bootvid_shm_hdr {
    uint32_t magic;           /* BOOTVID_SHM_MAGIC */
    uint32_t version;         /* BOOTVID_SHM_VERSION */
    uint32_t width;           /* decoded luma width (even) */
    uint32_t height;          /* decoded luma height (even) */
    uint32_t tex_w;           /* packed GL_LUMINANCE texture width == width */
    uint32_t tex_h;           /* packed GL_LUMINANCE texture height == height * 3 / 2 */
    uint32_t slot_bytes;      /* tex_w * tex_h */
    uint32_t duration_ms;     /* clip duration in ms (0 if unknown) */
    uint32_t fps_num;         /* e.g. 60 */
    uint32_t fps_den;         /* e.g. 1 */
    uint32_t colorspace;      /* BOOTVID_CS_* */
    uint32_t active_slot;     /* 0 or 1 (published before atomic seq bump) */
    uint32_t seq;             /* atomic monotonic frame counter (0 = none yet) */
    uint32_t pts_ms;          /* presentation time of active_slot in ms */
    uint32_t state;           /* BOOTVID_STATE_* */
    uint32_t display_started; /* written (=1) by GL hook when Frame 0 binds */
    uint32_t stop_req;        /* written (=1) by GL hook to stop player immediately */
    uint32_t slot0_off;       /* page-aligned offset of slot 0 */
    uint32_t slot1_off;       /* page-aligned offset of slot 1 */
    uint32_t total_bytes;     /* total SHM mapping size */
    uint32_t reserved[12];    /* [0]: the start film's player, its pid; and the two below */
};
/* Only of the start film: written by the hook, Engine's splash is about to show the film and wants every picture from now on; written by the player,
 * active_slot holds the picture of pts_ms. */
#define BOOTVID_ASKS 1
#define BOOTVID_FRESH 2

_Static_assert(sizeof(struct bootvid_shm_hdr) == 128, "bootvid_shm_hdr must be 128 bytes");

static inline uint32_t bootvid_align4k(uint32_t n) {
    return (n + 4095u) & ~4095u;
}

static inline uint32_t bootvid_shm_total_bytes(uint32_t w, uint32_t h,
                                               uint32_t *slot0_out,
                                               uint32_t *slot1_out,
                                               uint32_t *slot_bytes_out) {
    uint32_t tex_h = (h * 3u) / 2u;
    uint32_t slot_bytes = w * tex_h;
    uint32_t slot_stride = bootvid_align4k(slot_bytes);
    uint32_t s0 = 4096u;
    uint32_t s1 = s0 + slot_stride;
    if (slot0_out) *slot0_out = s0;
    if (slot1_out) *slot1_out = s1;
    if (slot_bytes_out) *slot_bytes_out = slot_bytes;
    return s1 + slot_stride;
}

/* Pack planar YUV420P into a single GL_LUMINANCE buffer of size W x (H * 3 / 2):
 *   rows [0 .. H-1]       : Y plane (W bytes/row)
 *   rows [H .. H+H/2-1]   : cols [0 .. W/2-1] = U plane, cols [W/2 .. W-1] = V plane.
 */
static inline void bootvid_pack_yuv420p(uint8_t *dst,
                                        const uint8_t *y, int y_stride,
                                        const uint8_t *u, int u_stride,
                                        const uint8_t *v, int v_stride,
                                        uint32_t w, uint32_t h) {
    uint32_t hw = w / 2u;
    uint32_t hh = h / 2u;
    for (uint32_t row = 0; row < h; row++) {
        memcpy(dst + (size_t)row * w, y + (size_t)row * (size_t)y_stride, w);
    }
    uint8_t *uv_base = dst + (size_t)h * w;
    for (uint32_t row = 0; row < hh; row++) {
        uint8_t *drow = uv_base + (size_t)row * w;
        memcpy(drow, u + (size_t)row * (size_t)u_stride, hw);
        memcpy(drow + hw, v + (size_t)row * (size_t)v_stride, hw);
    }
}

/* Match 640x600 sentinel pixel buffer across 4-byte (RGBA/BGRA/ARGB32) or 3-byte (RGB) formats. */
static inline int bootvid_sentinel_matches(const void *pixels, int width, int height) {
    if (!pixels || width != (int)BOOTVID_SENTINEL_W || height != (int)BOOTVID_SENTINEL_H) {
        return 0;
    }
    const uint8_t *p = (const uint8_t *)pixels;
    if (memcmp(p, bootvid_sentinel_magic_rgba, sizeof(bootvid_sentinel_magic_rgba)) == 0) {
        return 1;
    }
    /* Fallback: 3-byte packed RGB (R, G, B without alpha). */
    for (size_t i = 0; i < 8; i++) {
        if (p[i * 3 + 0] != bootvid_sentinel_magic_rgba[i * 4 + 0] ||
            p[i * 3 + 1] != bootvid_sentinel_magic_rgba[i * 4 + 1] ||
            p[i * 3 + 2] != bootvid_sentinel_magic_rgba[i * 4 + 2]) {
            return 0;
        }
    }
    return 1;
}

static inline int bootvid_write_file_atomic(const char *path, const uint8_t *data, size_t len, mode_t mode) {
    char tmp[512];
    int n = snprintf(tmp, sizeof(tmp), "%s.tmp.%ld", path, (long)getpid());
    if (n <= 0 || (size_t)n >= sizeof(tmp)) return -1;
    int fd = open(tmp, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, mode);
    if (fd < 0) return -1;
    size_t off = 0;
    while (off < len) {
        ssize_t w = write(fd, data + off, len - off);
        if (w < 0) {
            if (errno == EINTR) continue;
            close(fd);
            unlink(tmp);
            return -1;
        }
        off += (size_t)w;
    }
    if (fchmod(fd, mode) < 0 || close(fd) < 0) {
        unlink(tmp);
        return -1;
    }
    if (rename(tmp, path) < 0) {
        unlink(tmp);
        return -1;
    }
    return 0;
}

#endif /* ENGINEX_BOOTVID_SHM_H */
