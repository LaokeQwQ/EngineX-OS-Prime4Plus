/* The start film of a 32-bit second-generation unit, from our first moment of control until Engine draws, and on in Engine's splash (#475).
 * First generation: the same, from enginex-start-film.service, as soon as /data is there. The boot loader has our start picture there, so the
 * film begins where that stands in it (--from-ms), and Engine's splash is told how much of it is left (--left).
 *
 * Who owns the screen: nobody here. The kernel of these units gives /dev/fb0 the very memory the boot loader's start picture is shown from
 * (rockchip_gem_dumb_create: the frame buffer client gets the reserved "rockchip,framebuffer-memory"). What is written to /dev/fb0 goes to a
 * copy the kernel keeps, and a moment later from there to that memory (drm_fbdev_dma_helper_fb_dirty). It stays on the panel until a program
 * sets a mode of its own. So writing changes the picture, also while the official Engine has the screen's device open, and
 * Engine's first own picture simply takes the panel over: nothing has to be handed over, nothing waits for us, and whatever goes wrong
 * here leaves a picture. Used are open, FBIOGET_VSCREENINFO, FBIOGET_FSCREENINFO, pread, pwrite and close. Never:
 *   mmap of it      shown 50 ms late, and a kernel without that copy would map memory of its own choice behind the display's IOMMU
 *   a pan or a mode through /dev/fb0      refused while Engine is master, and otherwise a mode set we have no use for
 *   /dev/dri      the first to open it becomes master, and Engine could then not draw
 *
 * How the picture is turned: the kernel's copy starts black, so the start picture cannot be read back on a unit. The device tree says it, where
 * Engine's own script looks too (setup-screenrotation.sh); in the official images of all seven boards it agrees with the start picture for that
 * board. Where the picture can be read (another kernel, a build host) it must be the one the film begins with, or the screen is left
 * alone, as with a panel that is not 800 x 1280 or 1280 x 800, or an unknown turn.
 *
 * 64-bit PRIME 4 G2: there the start picture belongs to a service of the boot image (az0x-splash). It paints it into a plain buffer, puts that on
 * the screen, gives the display up (DROP_MASTER) and keeps the buffer. The official Engine, which has the display's device open when we
 * get control, hands us that buffer (bv_screen_buffer in bootvid_hook.h): it is mapped, written to, and that is all. It can be read, so there
 * the picture on the screen must be the film's first. SYSTEM ONE is the same, but its picture stands upright: its clip holds the upright film lying on
 * its right side, and it is turned like the others.
 *
 * The film has one clock. Every frame goes to the shared memory that Engine's splash reads (bootvid_hook.h) as well, so it goes on there
 * where it was. */
#include <linux/dma-buf.h>
#include <stdarg.h>

#define START_W 1280
#define START_H 800
#define START_SLOT (START_W * START_H * 3 / 2)
#define START_STILL_MS 2200   /* "engine x" stands, before the X flies off: the still start picture */
#define START_FPS_MS 33

static volatile sig_atomic_t g_start_back; /* SIGUSR1: the official Engine goes on, its picture comes back */
static void on_start_back(int sig) { (void)sig; g_start_back = 1; }

static uint64_t g_start_t0;
static void start_say(const char *fmt, ...) {
    char text[400];
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(text, sizeof text, fmt, ap);
    va_end(ap);
    fprintf(stderr, "enginex-bootvid: start: %s (%.2f s)\n", text, (double)(now_ns() - g_start_t0) / 1e9);
}

/* ---- the picture's memory */
struct start_fb {
    int fd;
    uint8_t *map;      /* a buffer handed to us (--dmabuf): mapped; else NULL, and fd is written to */
    uint32_t w, h, stride;
    off_t at;          /* of the part that is on the panel */
    size_t size;
    int rot;           /* how the film is turned on it: 0, 90 (clockwise), 180, 270 */
    uint8_t *was;      /* what it holds: the boot loader's picture, or nothing (black) */
    uint8_t *px;       /* the film's first picture, turned: the same picture */
};

/* A mapped buffer may lie in the processor's cache: the kernel is told before and after. */
static void start_map_sync(const struct start_fb *f, uint64_t flags) {
    struct dma_buf_sync s = {flags};
    while (ioctl(f->fd, DMA_BUF_IOCTL_SYNC, &s) < 0 && (errno == EINTR || errno == EAGAIN)) {}
}

static int start_fb_open(struct start_fb *f, const char *path, uint32_t file_w, uint32_t file_h, int dmabuf, uint32_t stride) {
    memset(f, 0, sizeof *f);
    f->fd = dmabuf >= 0 ? dmabuf : open(path, O_RDWR | O_CLOEXEC);
    for (int i = 0; f->fd < 0 && errno == ENOENT && i < 60; i++) { /* a first-generation deck that has just been switched on: 3 s for the screen to come */
        sleep_ns(50000000ull);
        f->fd = open(path, O_RDWR | O_CLOEXEC);
    }
    if (f->fd < 0) { start_say("%s: %s", path, strerror(errno)); return -1; }
    if (file_w) { /* a plain file in its place (tests) */
        f->w = file_w; f->h = file_h; f->stride = stride ? stride : file_w * 4;
    } else {
        struct fb_var_screeninfo v;
        struct fb_fix_screeninfo x;
        if (ioctl(f->fd, FBIOGET_VSCREENINFO, &v) < 0 || ioctl(f->fd, FBIOGET_FSCREENINFO, &x) < 0) {
            start_say("%s does not say what it is: %s", path, strerror(errno));
            return -1;
        }
        start_say("%s: %s, %ux%u of %ux%u, %u bits, %u bytes a line, shown from line %u", path, x.id, v.xres, v.yres, v.xres_virtual, v.yres_virtual,
                  v.bits_per_pixel, x.line_length, v.yoffset);
        if (v.bits_per_pixel != 32 || v.red.offset != 16 || v.green.offset != 8 || v.blue.offset != 0) { start_say("not a frame buffer we know"); return -1; }
        f->w = v.xres; f->h = v.yres; f->stride = x.line_length;
        f->at = (off_t)v.yoffset * x.line_length;
    }
    if (!((f->w == START_W && f->h == START_H) || (f->w == START_H && f->h == START_W)) || f->stride < f->w * 4 || f->stride > f->w * 8) {
        start_say("not a panel we know: %ux%u", f->w, f->h);
        return -1;
    }
    f->size = (size_t)f->stride * f->h;
    f->was = malloc(f->size);
    f->px = calloc(1, f->size);
    if (!f->was || !f->px) return -1;
    if (dmabuf >= 0) {
        f->map = mmap(NULL, f->size, PROT_READ | PROT_WRITE, MAP_SHARED, f->fd, 0);
        if (f->map == MAP_FAILED) { f->map = NULL; start_say("the picture's buffer cannot be mapped: %s", strerror(errno)); return -1; }
        start_map_sync(f, DMA_BUF_SYNC_START | DMA_BUF_SYNC_READ);
        memcpy(f->was, f->map, f->size);
        start_map_sync(f, DMA_BUF_SYNC_END | DMA_BUF_SYNC_READ);
        start_say("the start picture's own buffer: %ux%u, %u bytes a line", f->w, f->h, f->stride);
        return 0;
    }
    for (size_t n = 0; n < f->size;) {
        const ssize_t r = pread(f->fd, f->was + n, f->size - n, f->at + (off_t)n);
        if (r <= 0) { start_say("the start picture cannot be read: %s", r ? strerror(errno) : "too short"); return -1; }
        n += (size_t)r;
    }
    return 0;
}

/* How the panel is built in, 0 to 270; -1: not known here. */
static int start_panel_turn(void) {
    const char *env = getenv("ENGINEX_BOOTVID_DTB_ROTATION"), *path = "/sys/firmware/devicetree/base/mipi@ff960000/panel@0/rotation";
    uint8_t be[4] = {0};
    int turn = -1;
    if (env && env[0]) turn = atoi(env);
    else {
        const int fd = open(path, O_RDONLY | O_CLOEXEC);
        if (fd >= 0 && read(fd, be, 4) == 4) turn = be[0] << 24 | be[1] << 16 | be[2] << 8 | be[3];
        if (fd >= 0) close(fd);
    }
    return turn == 0 || turn == 90 || turn == 180 || turn == 270 ? turn : -1;
}

static int start_fb_put(const struct start_fb *f, const uint8_t *px, size_t at, size_t size) {
    if (f->map) {
        start_map_sync(f, DMA_BUF_SYNC_START | DMA_BUF_SYNC_WRITE);
        memcpy(f->map + at, px, size);
        start_map_sync(f, DMA_BUF_SYNC_END | DMA_BUF_SYNC_WRITE);
        return 0;
    }
    for (size_t n = 0; n < size;) {
        const ssize_t r = pwrite(f->fd, px + n, size - n, f->at + (off_t)(at + n));
        if (r < 0 && errno == EINTR) continue;
        if (r <= 0) return -1;
        n += (size_t)r;
    }
    return 0;
}

/* ---- one picture of the film (Y plane, below it U and V side by side: the layout of the shared memory) for the panel, BT.709
 * In 1/64: 74.5 (y - 16), red + 115 v, green - 14 u - 34 v, blue + 135 u; the test holds the two ways of computing it against each other. */
static uint8_t start_64(int v) { return clamp_u8((v + 32) >> 6); }
__attribute__((unused)) static void start_line_plain(uint32_t *out, const uint8_t *y, const uint8_t *u, const uint8_t *v, int n) {
    for (int i = 0; i < n; i++) {
        const int l = ((y[i] < 16 ? 0 : y[i] - 16) * 149) >> 1, cu = u[i >> 1] - 128, cv = v[i >> 1] - 128;
        out[i] = 0xFF000000u | (uint32_t)start_64(l + 115 * cv) << 16 | (uint32_t)start_64(l - 14 * cu - 34 * cv) << 8 | start_64(l + 135 * cu);
    }
}
#ifdef __ARM_NEON
#include <arm_neon.h>
static void start_line(uint32_t *out, const uint8_t *y, const uint8_t *u, const uint8_t *v, int n) { /* n: a multiple of 16 */
    const uint8x8_t half = vdup_n_u8(128);
    uint8x16x4_t px;
    px.val[3] = vdupq_n_u8(255);
    for (int i = 0; i < n; i += 16) {
        const uint8x16_t l8 = vqsubq_u8(vld1q_u8(y + i), vdupq_n_u8(16));
        const int16x8_t cu = vreinterpretq_s16_u16(vsubl_u8(vld1_u8(u + i / 2), half)), cv = vreinterpretq_s16_u16(vsubl_u8(vld1_u8(v + i / 2), half));
        const int16x8_t r = vmulq_n_s16(cv, 115), g = vmlaq_n_s16(vmulq_n_s16(cu, 14), cv, 34), b = vmulq_n_s16(cu, 135);
        const int16x8x2_t rr = vzipq_s16(r, r), gg = vzipq_s16(g, g), bb = vzipq_s16(b, b);
        const int16x8_t l0 = vreinterpretq_s16_u16(vshrq_n_u16(vmull_u8(vget_low_u8(l8), vdup_n_u8(149)), 1));
        const int16x8_t l1 = vreinterpretq_s16_u16(vshrq_n_u16(vmull_u8(vget_high_u8(l8), vdup_n_u8(149)), 1));
        px.val[0] = vcombine_u8(vqrshrun_n_s16(vqaddq_s16(l0, bb.val[0]), 6), vqrshrun_n_s16(vqaddq_s16(l1, bb.val[1]), 6));
        px.val[1] = vcombine_u8(vqrshrun_n_s16(vqsubq_s16(l0, gg.val[0]), 6), vqrshrun_n_s16(vqsubq_s16(l1, gg.val[1]), 6));
        px.val[2] = vcombine_u8(vqrshrun_n_s16(vqaddq_s16(l0, rr.val[0]), 6), vqrshrun_n_s16(vqaddq_s16(l1, rr.val[1]), 6));
        vst4q_u8((uint8_t *)(out + i), px);
    }
}
/* Eight columns of eight lines become eight lines of eight. */
static void start_turn8(uint8_t *out, int stride, const uint8_t *in, ptrdiff_t line) {
    uint8x8_t r[8];
    for (int i = 0; i < 8; i++) r[i] = vld1_u8(in + i * line);
    const uint8x8x2_t a = vtrn_u8(r[0], r[1]), b = vtrn_u8(r[2], r[3]), c = vtrn_u8(r[4], r[5]), d = vtrn_u8(r[6], r[7]);
    for (int i = 0; i < 2; i++) {
        const uint16x4x2_t e = vtrn_u16(vreinterpret_u16_u8(a.val[i]), vreinterpret_u16_u8(b.val[i])), f = vtrn_u16(vreinterpret_u16_u8(c.val[i]), vreinterpret_u16_u8(d.val[i]));
        for (int j = 0; j < 2; j++) {
            const uint32x2x2_t g = vtrn_u32(vreinterpret_u32_u16(e.val[j]), vreinterpret_u32_u16(f.val[j]));
            vst1_u8(out + (i + 2 * j) * stride, vreinterpret_u8_u32(g.val[0]));
            vst1_u8(out + (i + 2 * j + 4) * stride, vreinterpret_u8_u32(g.val[1]));
        }
    }
}
#else
#define start_line start_line_plain
static void start_turn8(uint8_t *out, int stride, const uint8_t *in, ptrdiff_t line) {
    for (int i = 0; i < 8; i++) for (int j = 0; j < 8; j++) out[i * stride + j] = in[j * line + i];
}
#endif
/* `w` columns of the plane, from the top (panel turned by 270) or from the bottom (90), as lines of `h`. */
static void start_columns(uint8_t *out, const uint8_t *in, ptrdiff_t line, int w, int h, int up) {
    for (int x = 0; x < w; x += 8)
        for (int y = 0; y < h; y += 8) start_turn8(out + x * h + y, h, in + x + (up ? h - 1 - y : y) * line, up ? -line : line);
}

/* A picture of the film, where it is: the decoder's own, or a copy laid out for Engine. */
struct start_pic { const uint8_t *y, *u, *v; ptrdiff_t line, chroma; };
static struct start_pic start_slot_pic(const uint8_t *slot) {
    const uint8_t *uv = slot + START_W * START_H;
    return (struct start_pic){slot, uv, uv + START_W / 2, START_W, START_W};
}
static struct start_pic start_frame_pic(const AVFrame *f) { return (struct start_pic){f->data[0], f->data[1], f->data[2], f->linesize[0], f->linesize[1]}; }

/* Which strips of sixteen of the panel's lines differ between two pictures; how many. Looked at in the film's own planes, line by line and no further than
 * needed: where the whole picture moves that is a few lines. */
enum { START_STRIPS = START_W / 16 };
static int start_same16(const uint8_t *a, const uint8_t *b) {
    uint64_t x[2], y[2];
    memcpy(x, a, 16); memcpy(y, b, 16);
    return !((x[0] ^ y[0]) | (x[1] ^ y[1]));
}
static int start_changes(uint8_t *strip, const struct start_pic *now, const struct start_pic *was, int rot, int lines) {
    const int strips = lines / 16;
    int n = 0;
    memset(strip, 0, START_STRIPS);
    if (rot % 180 == 0) { /* a strip is sixteen lines of the film */
        for (int i = 0; i < strips; i++) {
            const int top = (rot ? strips - 1 - i : i) * 16;
            int differs = 0;
            for (int y = top; y < top + 16 && !differs; y++) differs = memcmp(now->y + y * now->line, was->y + y * was->line, START_W) != 0;
            for (int y = top / 2; y < top / 2 + 8 && !differs; y++)
                differs = memcmp(now->u + y * now->chroma, was->u + y * was->chroma, START_W / 2) || memcmp(now->v + y * now->chroma, was->v + y * was->chroma, START_W / 2);
            strip[i] = (uint8_t)differs;
            n += differs;
        }
        return n;
    }
    for (int y = 0; y < START_H && n < strips; y++) { /* sixteen columns of the luma */
        const uint8_t *a = now->y + y * now->line, *b = was->y + y * was->line;
        for (int c = 0; c < strips; c++) {
            uint8_t *to = &strip[rot == 270 ? strips - 1 - c : c];
            if (!*to && !start_same16(a + c * 16, b + c * 16)) { *to = 1; n++; }
        }
    }
    for (int y = 0; y < START_H / 2 && n < strips; y++) /* and eight of the colours */
        for (int c = 0; c < strips; c++) {
            uint8_t *to = &strip[rot == 270 ? strips - 1 - c : c];
            if (!*to && (memcmp(now->u + y * now->chroma + c * 8, was->u + y * was->chroma + c * 8, 8) || memcmp(now->v + y * now->chroma + c * 8, was->v + y * was->chroma + c * 8, 8))) { *to = 1; n++; }
        }
    return n;
}

/* The picture as the panel wants it: into f->px, or (put) to the screen, 160 lines at a time: they stay in the processor's cache, and the kernel, which
 * copies on after every write, is not asked too often. was: the picture that is on the screen; what is the same is left alone. A unit that loads Engine has
 * little memory bandwidth to spare, and more than half of what the film takes of it are these writes (#475: with the film a real SC LIVE 4 was ready
 * 4 s later than with the still picture). */
enum { START_STRIP = 160 };
static uint64_t g_start_wrote; /* lines of the panel */
static int start_turn(const struct start_fb *f, int rot, const struct start_pic *p, const struct start_pic *was, int put) {
    static uint8_t y[16 * START_H], u[8 * START_H / 2], v[8 * START_H / 2];
    static uint32_t row[START_W];
    static uint8_t strip[START_STRIP * START_W * 8];
    const int lines = (int)f->h;
    uint8_t changed[START_STRIPS];
    if (put && was && !start_changes(changed, p, was, rot, lines)) return 0;
    for (int top = 0, in = 0; top < lines; top += 16) {
        if (put && was && !changed[top / 16]) { in = 0; continue; }
        uint8_t *to = put ? strip + (size_t)in * f->stride : f->px + (size_t)top * f->stride;
        if (rot == 90 || rot == 270) { /* sixteen lines of the panel are sixteen columns of the film */
            const int cx = rot == 270 ? START_W - 16 - top : top;
            start_columns(y, p->y + cx, p->line, 16, START_H, rot == 90);
            start_columns(u, p->u + cx / 2, p->chroma, 8, START_H / 2, rot == 90);
            start_columns(v, p->v + cx / 2, p->chroma, 8, START_H / 2, rot == 90);
            for (int i = 0; i < 16; i++) {
                const int c = rot == 270 ? 15 - i : i;
                start_line((uint32_t *)(void *)(to + (size_t)i * f->stride), y + c * START_H, u + (c >> 1) * (START_H / 2), v + (c >> 1) * (START_H / 2), START_H);
            }
        } else {
            for (int i = 0; i < 16; i++) {
                const int ly = rot ? START_H - 1 - top - i : top + i;
                uint32_t *out = (uint32_t *)(void *)(to + (size_t)i * f->stride);
                start_line(rot ? row : out, p->y + ly * p->line, p->u + (ly >> 1) * p->chroma, p->v + (ly >> 1) * p->chroma, START_W);
                if (rot) for (int x = 0; x < START_W; x++) out[x] = row[START_W - 1 - x];
            }
        }
        if (f->stride > f->w * 4) /* what lies beside the picture stays as it was */
            for (int i = 0; i < 16; i++) memcpy(to + (size_t)i * f->stride + f->w * 4, f->was + (size_t)(top + i) * f->stride + f->w * 4, f->stride - f->w * 4);
        in += 16;
        if (!put || (in < START_STRIP && top + 16 < lines && (!was || changed[top / 16 + 1]))) continue;
        if (start_fb_put(f, strip, (size_t)(top + 16 - in) * f->stride, (size_t)in * f->stride) < 0) return -1;
        g_start_wrote += (unsigned)in;
        in = 0;
    }
    return 0;
}

/* How far the picture in f->px is from the one on the screen: the mean difference of a colour, every fourth pixel both ways. */
static double start_differs(const struct start_fb *f, unsigned *lit) {
    uint64_t sum = 0, n = 0;
    *lit = 0;
    for (uint32_t y = 0; y < f->h; y += 4)
        for (uint32_t x = 0; x < f->w; x += 4, n += 3) {
            const uint8_t *a = f->was + (size_t)y * f->stride + x * 4, *b = f->px + (size_t)y * f->stride + x * 4;
            for (int c = 0; c < 3; c++) sum += (uint64_t)abs(a[c] - b[c]);
            *lit += a[0] > 128;
        }
    return (double)sum / (double)n;
}

/* ---- the version, laid over the film: build-data-bundle.py start_overlay() */
struct start_sprite { uint32_t x, y, w, h, in0, in1, out0, out1; const uint8_t *px; /* luma and coverage of every pixel, no colour */ };
static struct { struct start_sprite s[4]; int n; uint8_t *file; } start_over;
static uint32_t start_u32(const uint8_t *p) { return p[0] | (uint32_t)p[1] << 8 | (uint32_t)p[2] << 16 | (uint32_t)p[3] << 24; }
static int start_over_load(const char *path) {
    struct stat st;
    const int fd = open(path, O_RDONLY | O_CLOEXEC);
    free(start_over.file);
    start_over.file = NULL;
    if (fd < 0) return -1;
    if (fstat(fd, &st) || st.st_size < 12 || st.st_size > (1 << 20) || !(start_over.file = malloc((size_t)st.st_size)) ||
        read(fd, start_over.file, (size_t)st.st_size) != st.st_size) { close(fd); return -1; }
    close(fd);
    const uint8_t *p = start_over.file, *end = p + st.st_size;
    if (memcmp(p, "EXSTART1", 8)) return -1;
    const uint32_t n = start_u32(p + 8);
    p += 12;
    for (uint32_t i = 0; i < n && i < 4; i++) {
        struct start_sprite s;
        if (end - p < 32) return -1;
        uint32_t *to[8] = {&s.x, &s.y, &s.w, &s.h, &s.in0, &s.in1, &s.out0, &s.out1};
        for (int k = 0; k < 8; k++) *to[k] = start_u32(p + 4 * k);
        p += 32;
        if (!s.w || !s.h || s.w > START_W || s.h > START_H || s.x > START_W - s.w || s.y > START_H - s.h || (size_t)(end - p) < (size_t)s.w * s.h * 2) return -1;
        s.px = p;
        p += (size_t)s.w * s.h * 2;
        start_over.s[start_over.n++] = s;
    }
    return 0;
}
static int start_ramp(uint32_t t, uint32_t a, uint32_t b) { /* 0 .. 256, smooth at both ends */
    if (t <= a) return 0;
    if (t >= b) return 256;
    const double k = (double)(t - a) / (double)(b - a);
    return (int)(256 * k * k * (3 - 2 * k) + 0.5);
}
static int start_lays(uint32_t t) {
    for (int i = 0; i < start_over.n; i++)
        if (start_ramp(t, start_over.s[i].in0, start_over.s[i].in1) - (start_over.s[i].out1 ? start_ramp(t, start_over.s[i].out0, start_over.s[i].out1) : 0) > 0) return 1;
    return 0;
}
static void start_lay(uint8_t *slot, uint32_t t) {
    uint8_t *UV = slot + START_W * START_H;
    for (int i = 0; i < start_over.n; i++) {
        const struct start_sprite *s = &start_over.s[i];
        const int op = start_ramp(t, s->in0, s->in1) - (s->out1 ? start_ramp(t, s->out0, s->out1) : 0);
        if (op <= 0) continue;
        for (uint32_t y = 0; y < s->h; y++)
            for (uint32_t x = 0; x < s->w; x++) {
                const uint8_t *p = s->px + 2 * ((size_t)y * s->w + x);
                const int a = p[1] * op / 255;
                if (!a) continue;
                uint8_t *d = slot + (size_t)(s->y + y) * START_W + s->x + x;
                *d = (uint8_t)(*d + (p[0] - *d) * a / 256);
                if (!((s->y + y) & 1) && !((s->x + x) & 1)) {
                    uint8_t *c = UV + (size_t)((s->y + y) / 2) * START_W + (s->x + x) / 2;
                    c[0] = (uint8_t)(c[0] + (128 - c[0]) * a / 256);
                    c[START_W / 2] = (uint8_t)(c[START_W / 2] + (128 - c[START_W / 2]) * a / 256);
                }
            }
    }
}

/* ---- */
static int start_decode(struct decoder_ctx *d, int *flushing, uint64_t idx, uint32_t *t) {
    if (decoder_next_frame(d, flushing) != 1) return 0;
    *t = (uint32_t)(frame_pts_ns(d, d->frame, idx) / 1000000ull);
    return d->frame->width == START_W && d->frame->height == START_H;
}
static void start_pack(uint8_t *slot, const AVFrame *f) {
    bootvid_pack_yuv420p(slot, f->data[0], f->linesize[0], f->data[1], f->linesize[1], f->data[2], f->linesize[2], START_W, START_H);
}

/* What Engine's splash gets. As long as Engine draws nothing, nobody looks at the shared memory, and a copy of every picture would only cost memory
 * bandwidth: the hook asks when it needs one (bootvid_shm.h BOOTVID_ASKS) and waits the moment until it is there. */
static struct { struct bootvid_shm_hdr *h; uint8_t *slot[2]; uint32_t at, t; const AVFrame *shown; /* the picture on the screen, if Engine has no copy of it */
                int pending; /* the other slot holds the next picture, whose time comes in a moment: that is what Engine gets then */ } start_give;
static void start_publish(uint32_t slot, uint32_t t) {
    __atomic_store_n(&start_give.h->active_slot, start_give.at = slot, __ATOMIC_RELEASE);
    __atomic_store_n(&start_give.h->pts_ms, t, __ATOMIC_RELEASE);
    __atomic_add_fetch(&start_give.h->seq, 1u, __ATOMIC_ACQ_REL);
    __atomic_store_n(&start_give.h->reserved[BOOTVID_FRESH], 1u, __ATOMIC_RELEASE);
    start_give.pending = 0;
}
static int start_asked(void) {
    if (!start_give.h || !__atomic_load_n(&start_give.h->reserved[BOOTVID_ASKS], __ATOMIC_ACQUIRE)) return 0;
    if (start_give.shown && !start_give.pending) {
        const uint32_t to = 1 - start_give.at;
        start_pack(start_give.slot[to], start_give.shown);
        start_give.shown = NULL;
        start_publish(to, start_give.t);
    }
    return 1;
}

/* For a splash that lets the film come to its end (splash_anim.py filmLeft): the width of a small picture says how much is left, a point for every tenth of
 * a second and one more, so 1 is the end. QML can read pictures, and nothing else without asking somebody. Plain PBM: a line of text, then the points. */
static void start_left(const char *path, uint32_t ms) {
    static uint32_t said;
    const uint32_t w = (ms + 99) / 100 + 1;
    uint8_t file[24 + 256] = "";
    if (!path || w == said || w > 2048) return;
    const int n = snprintf((char *)file, 24, "P4\n%u 1\n", w);
    if (bootvid_write_file_atomic(path, file, (size_t)n + (w + 7) / 8, 0644) == 0) said = w;
}

/* The clock is read once a turn: between two readings it can pass `due`, and what is left is then a sleep of centuries. */
static void start_until(uint64_t due) {
    for (uint64_t now; !g_stop && !g_start_back && (now = now_ns()) < due;) {
        (void)start_asked();
        sleep_ns(due - now > 5000000ull ? 5000000ull : due - now);
    }
}

/* engine.service is restarted a moment from now, and systemd then ends everything in its control group. */
static void start_leave_group(const char *procs) {
    const int fd = open(procs, O_WRONLY | O_CLOEXEC);
    const int ok = fd >= 0 && write(fd, "0", 1) == 1;
    if (!ok) start_say("still in the group of engine.service: %s", strerror(errno));
    if (fd >= 0) close(fd);
}

static int run_start(int argc, char **argv) {
    const char *clip = argc > 2 ? argv[2] : NULL, *over = NULL, *fb = "/dev/fb0", *shm = NULL, *sentinel = NULL, *tells = NULL, *stop = BOOTVID_DEFAULT_STOP_FILE;
    const char *procs = "/sys/fs/cgroup/cgroup.procs";
    uint32_t file_w = 0, file_h = 0, stride = 0, from = 0;
    int still = 0, threads = 1, dmabuf = -1;
    double max_sec = 120, quick = 1;
    for (int i = 3; i < argc; i++) {
        const char *a = argv[i], *v = i + 1 < argc ? argv[i + 1] : NULL;
        if (!strcmp(a, "--still")) still = 1;
        else if (!v) return 2;
        else if (!strcmp(a, "--overlay")) over = argv[++i];
        else if (!strcmp(a, "--fb")) fb = argv[++i];
        else if (!strcmp(a, "--fb-size") && sscanf(v, "%ux%u", &file_w, &file_h) == 2) i++;
        else if (!strcmp(a, "--dmabuf")) dmabuf = atoi(argv[++i]); /* an open descriptor; with --fb-size and --stride */
        else if (!strcmp(a, "--stride")) stride = (uint32_t)atoi(argv[++i]);
        else if (!strcmp(a, "--shm")) shm = argv[++i];
        else if (!strcmp(a, "--sentinel")) sentinel = argv[++i];
        else if (!strcmp(a, "--stop-file")) stop = argv[++i];
        else if (!strcmp(a, "--from-ms")) from = (uint32_t)atoi(argv[++i]); /* the film begins here: this is what the screen shows */
        else if (!strcmp(a, "--left")) tells = argv[++i];
        else if (!strcmp(a, "--group")) procs = argv[++i];
        else if (!strcmp(a, "--threads")) threads = atoi(argv[++i]);
        else if (!strcmp(a, "--max-sec")) max_sec = atof(argv[++i]);
        else if (!strcmp(a, "--quick")) quick = atof(argv[++i]); /* tests: the film's clock runs this much faster */
        else return 2;
    }
    if (!clip || !(quick > 0)) return 2;
    signal(SIGUSR1, on_start_back);
    g_start_t0 = now_ns();
    start_leave_group(procs);
    (void)setpriority(PRIO_PROCESS, 0, 10);
    tune_cpus();

    struct start_fb f;
    struct decoder_ctx dec;
    if ((dmabuf >= 0 && !file_w) || start_fb_open(&f, fb, file_w, file_h, dmabuf, stride) < 0) return 3; /* what is left is the kernel's to clean up, here and in the next line */
    if (decoder_open(&dec, clip, threads) < 0) return 1;
    if (over && start_over_load(over) < 0) { start_over.n = 0; start_say("the version cannot be laid over the film: %s", over); }

    uint32_t s0 = 0, s1 = 0, slot_bytes = 0;
    const uint32_t total = bootvid_shm_total_bytes(START_W, START_H, &s0, &s1, &slot_bytes);
    uint8_t *mem = MAP_FAILED;
    if (shm && !still) {
        const int fd = open(shm, O_RDWR | O_CREAT | O_TRUNC | O_CLOEXEC, 0600);
        const int no = fd < 0 ? errno : posix_fallocate(fd, 0, (off_t)total); /* all of it now: writing to a page that is not there would be the end */
        if (!no) mem = mmap(NULL, total, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
        else { start_say("no shared memory for Engine's splash (%s), the film plays until Engine draws", strerror(no)); unlink(shm); }
        if (fd >= 0) close(fd);
    }
    const int shared = mem != MAP_FAILED;
    if (!shared) mem = calloc(1, total); /* the film on the screen only */
    uint8_t *lasting = malloc(START_SLOT);
    if (!mem || !lasting) return 1;
    struct bootvid_shm_hdr *hdr = (struct bootvid_shm_hdr *)(void *)mem;
    uint8_t *slot[2] = {mem + s0, mem + s1};
    AVFrame *kept[2] = {av_frame_alloc(), av_frame_alloc()}; /* the picture on the screen and the next one, in the decoder's own memory */
    if (!kept[0] || !kept[1]) return 1;
    struct start_pic pic[2] = {start_slot_pic(slot[0]), start_slot_pic(slot[1])};
    const struct start_pic still_pic = start_slot_pic(lasting);

    int flushing = 0, rc = 0, copied = 1, have_still = 0, on_screen = 1, drawn = 0, skipped = 0, in_a_row = 0, left = 0;
    uint64_t idx = 0;
    uint32_t t = 0, cur = 0;
    int first = start_decode(&dec, &flushing, idx++, &t);
    while (first && t < from) { av_frame_unref(dec.frame); first = start_decode(&dec, &flushing, idx++, &t); }
    if (!first) { start_say("the film cannot be played: %s", clip); rc = 1; goto out; }
    start_pack(slot[0], dec.frame);
    av_frame_unref(dec.frame);
    start_lay(slot[0], t);
    if (t >= START_STILL_MS) { memcpy(lasting, slot[0], START_SLOT); have_still = 1; }
    from = t; /* the picture on the screen, now */

    { /* The film begins with the picture that is on the screen. */
        static const int turns[2][2] = {{270, 90}, {0, 180}};
        double best = 1e9;
        unsigned lit = 0;
        for (int i = 0; i < 2; i++) {
            const int r = turns[f.w > f.h][i];
            start_turn(&f, r, &pic[0], NULL, 0);
            const double d = start_differs(&f, &lit);
            if (d < best) { best = d; f.rot = r; }
        }
        if (lit) {
            if (best > 4 || lit < 500) {
                start_say("the screen shows another picture (%.1f away, %u bright points), left alone", best, lit);
                rc = 3;
                goto out;
            }
            start_say("the start picture is on the screen, turned by %d (%.2f away)", f.rot, best);
        } else {
            f.rot = f.map ? -1 : start_panel_turn(); /* a buffer that is on the screen can be read: a black one is not the start picture's */
            if (f.rot < 0 || (f.rot % 180 == 0) != (f.w > f.h)) {
                start_say("it cannot be read what the screen shows, and how the panel is turned is not known (%d): left alone", f.rot);
                rc = 3;
                goto out;
            }
            start_say("what the screen shows cannot be read here (as expected), the panel is turned by %d", f.rot);
        }
        start_turn(&f, f.rot, &pic[0], NULL, 0);
        if (!lit) memcpy(f.was, f.px, f.size); /* the official start picture, should the official Engine go on */
    }

    hdr->width = START_W; hdr->height = START_H; hdr->tex_w = START_W; hdr->tex_h = START_H * 3 / 2;
    hdr->slot_bytes = slot_bytes; hdr->duration_ms = dec.duration_ms; hdr->fps_num = dec.fps_num; hdr->fps_den = dec.fps_den;
    hdr->colorspace = BOOTVID_CS_BT709_TV; hdr->slot0_off = s0; hdr->slot1_off = s1; hdr->total_bytes = total;
    hdr->state = BOOTVID_STATE_PLAYING;
    hdr->pts_ms = t;
    hdr->reserved[0] = (uint32_t)getpid();
    hdr->version = BOOTVID_SHM_VERSION;
    __atomic_store_n(&hdr->seq, 1u, __ATOMIC_RELEASE);
    __atomic_store_n(&hdr->magic, BOOTVID_SHM_MAGIC, __ATOMIC_RELEASE);
    start_left(tells, dec.duration_ms - t);
    if (shared && sentinel && bootvid_write_file_atomic(sentinel, bootvid_sentinel_png_bytes, sizeof bootvid_sentinel_png_bytes, 0644) < 0)
        start_say("Engine's splash will not find the film: %s", strerror(errno));

    start_give.h = hdr;
    start_give.slot[0] = slot[0]; start_give.slot[1] = slot[1];
    hdr->reserved[BOOTVID_FRESH] = 1;
    if (!still) { /* whole, for the kernel's copy of the screen is black; from here on only what changes */
        if (start_turn(&f, f.rot, &pic[0], NULL, 1) < 0) { start_say("the screen does not take the picture: %s", strerror(errno)); rc = 1; goto out; }
        drawn = 1;
        start_say("our film is on the screen");
    }

    const uint64_t began = now_ns(), last = g_start_t0 + (uint64_t)(max_sec * 1e9);
    uint64_t gone = 0; /* when Engine took the screen */
    int put_lasting = 0, eof = 0;
    while (now_ns() < last) {
        if (g_start_back) {
            const int bad = start_fb_put(&f, f.was, 0, f.size) < 0;
            start_say(bad ? "the official Engine goes on, its picture cannot be put back" : "the official Engine goes on, its picture is back");
            break;
        }
        if (g_stop) {
            if (on_screen && have_still) (void)start_turn(&f, f.rot, &still_pic, NULL, 1);
            start_say("ended from outside");
            break;
        }
        if (on_screen && file_exists(stop)) {
            on_screen = 0;
            gone = now_ns();
            start_say("Engine draws, the film is at %.2f s; %d pictures drawn, %d left out, %.0f whole ones written", t / 1000.0, drawn, skipped, (double)g_start_wrote / f.h);
            if (still || !shared) eof = 1;
        }
        if (!on_screen && !put_lasting && now_ns() - gone > 3000000000ull) {
            /* Out of sight behind Engine's picture. The kernel shows it again when Engine closes the screen: at a restart, or before the power goes. */
            put_lasting = 1;
            if (have_still) (void)start_turn(&f, f.rot, &still_pic, NULL, 1);
            if (still || !shared) break;
            if (!__atomic_load_n(&hdr->display_started, __ATOMIC_ACQUIRE)) { /* the Ultra mode has the official splash, or this Engine has no film */
                start_say("Engine's splash does not show the film, which ends here");
                break;
            }
        }
        if (__atomic_load_n(&hdr->stop_req, __ATOMIC_ACQUIRE)) {
            if (!put_lasting && have_still) (void)start_turn(&f, f.rot, &still_pic, NULL, 1);
            start_say("Engine is done with the film");
            break;
        }
        if (eof) { (void)start_asked(); sleep_ns(20000000ull); continue; }

        const int more = start_decode(&dec, &flushing, idx++, &t), next = 1 - cur;
        if (!more && !left) {
            eof = 1;
            start_left(tells, 0);
            __atomic_store_n(&hdr->state, BOOTVID_STATE_EOS, __ATOMIC_RELEASE);
            start_say(t + 200 >= dec.duration_ms ? "the film is over; %d pictures drawn, %d left out, %.0f whole ones written" :
                      "the film breaks off; %d pictures drawn, %d left out, %.0f whole ones written", drawn, skipped, (double)g_start_wrote / f.h);
            continue;
        }
        const int is_still = more && !have_still && t >= START_STILL_MS;
        if (still && !is_still) { av_frame_unref(dec.frame); continue; }
        const int copy = still || is_still || !on_screen || start_lays(t) || start_asked(); /* else the picture stays where the decoder has put it */
        const uint32_t to = 1 - start_give.at;
        if (more) {
            av_frame_unref(kept[next]);
            if (copy) start_pack(slot[to], dec.frame);
            else av_frame_move_ref(kept[next], dec.frame);
            av_frame_unref(dec.frame);
            pic[next] = copy ? start_slot_pic(slot[to]) : start_frame_pic(kept[next]);
            start_give.pending = copied = copy;
        }
        const uint64_t due = began + (uint64_t)((double)(t - from) * 1e6 / quick);
        left = more && !still && !is_still && now_ns() > due + (START_FPS_MS + 7) * 1000000ull && ++in_a_row < 6;
        if (left) { skipped++; continue; } /* a busy unit: decode on, draw the next; the film's last picture is drawn when nothing follows */
        in_a_row = 0;
        cur = next;
        if (copied) start_lay(slot[to], t);
        if (is_still) { memcpy(lasting, slot[to], START_SLOT); have_still = 1; }
        if (!still) start_until(due);
        if (g_stop || g_start_back) continue;
        if (on_screen && !file_exists(stop)) {
            if (start_turn(&f, f.rot, &pic[cur], still ? NULL : &pic[1 - cur], 1) < 0) { start_say("the screen does not take the picture: %s", strerror(errno)); rc = 1; break; }
            if (!drawn++) start_say("our start picture is on the screen");
        }
        start_give.t = t;
        start_left(tells, dec.duration_ms > t ? dec.duration_ms - t : 0);
        if (copied) { start_give.shown = NULL; start_publish(to, t); }
        else {
            start_give.shown = kept[cur];
            __atomic_store_n(&hdr->reserved[BOOTVID_FRESH], 0u, __ATOMIC_RELEASE);
            __atomic_store_n(&hdr->pts_ms, t, __ATOMIC_RELEASE);
        }
        if (still) eof = 1;
    }
out:
    if (shared) {
        __atomic_store_n(&hdr->magic, 0u, __ATOMIC_RELEASE);
        munmap(mem, total);
        unlink(shm);
        if (sentinel) unlink(sentinel);
    }
    else free(mem);
    if (tells) unlink(tells);
    av_frame_free(&kept[0]); av_frame_free(&kept[1]);
    decoder_close(&dec);
    if (f.map) munmap(f.map, f.size);
    close(f.fd);
    free(f.was); free(f.px); free(lasting); free(start_over.file);
    return rc;
}
