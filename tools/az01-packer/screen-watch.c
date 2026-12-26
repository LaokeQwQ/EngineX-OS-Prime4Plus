/* What the panel shows, over time: the frame buffer that is scanned out, ten times a second, as small pictures (320x200, only when it changed).
 * For gen2-start-sandbox.sh: tools/drmgrab with a clock. A line for each: seconds of the kernel's clock, the frame buffer's number, its
 * mean brightness, the picture's name. The device is opened, looked at and closed every time, for a program that keeps it open would change
 * what is tested: the kernel puts /dev/fb0 back on the screen when the last one closes it. Being the first to open it makes one the master,
 * which Engine must become: given back at once.
 *   gcc -O2 -Wall -Wextra -o screen-watch screen-watch.c;   screen-watch /dev/dri/card0 <folder> <seconds> */
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <time.h>
#include <unistd.h>

struct cap { uint64_t capability, value; };
struct planes { uint64_t ids; uint32_t n; };
struct plane { uint32_t plane_id, crtc_id, fb_id, possible, gamma, n_formats; uint64_t formats; };
struct fb { uint32_t fb_id, width, height, pitch, bpp, depth, handle; };
struct map { uint32_t handle, pad; uint64_t offset; };
struct gem { uint32_t handle, pad; };
#define IOWR(nr, type) _IOWR('d', nr, type)
enum { W = 320, H = 200 };

static double now(void) { struct timespec t; clock_gettime(CLOCK_MONOTONIC, &t); return (double)t.tv_sec + (double)t.tv_nsec / 1e9; }

/* The picture on the screen into px; its frame buffer's number, 0: the screen shows none. */
static uint32_t look(const char *dev, uint8_t *px) {
    const int fd = open(dev, O_RDWR | O_CLOEXEC);
    if (fd < 0) return 0;
    ioctl(fd, _IO('d', 0x1f)); /* DROP_MASTER */
    struct cap cap = {2, 1};
    ioctl(fd, IOWR(0x0D, struct cap), &cap);
    uint32_t ids[64] = {0};
    struct planes res = {(uintptr_t)ids, 64};
    struct fb fb = {0};
    if (ioctl(fd, IOWR(0xB5, struct planes), &res) == 0)
        for (uint32_t i = 0; i < res.n && i < 64; i++) {
            struct plane p = {.plane_id = ids[i]};
            if (ioctl(fd, IOWR(0xB6, struct plane), &p) || !p.fb_id || !p.crtc_id) continue;
            fb = (struct fb){.fb_id = p.fb_id};
            if (ioctl(fd, IOWR(0xAD, struct fb), &fb) == 0 && fb.handle && fb.width >= 640) break;
            fb.handle = 0;
        }
    if (fb.handle) {
        struct map m = {.handle = fb.handle};
        const size_t size = (size_t)fb.pitch * fb.height;
        const uint8_t *s = ioctl(fd, IOWR(0xB3, struct map), &m) ? MAP_FAILED : mmap(NULL, size, PROT_READ, MAP_SHARED, fd, (off_t)m.offset);
        if (s != MAP_FAILED) {
            for (int y = 0; y < H; y++)
                for (int x = 0; x < W; x++) {
                    const uint8_t *p = s + (size_t)(y * (int)fb.height / H) * fb.pitch + (size_t)(x * (int)fb.width / W) * 4;
                    uint8_t *d = px + 3 * (y * W + x);
                    d[0] = p[2]; d[1] = p[1]; d[2] = p[0];
                }
            munmap((void *)(uintptr_t)s, size);
        } else fb.fb_id = 0;
        struct gem g = {.handle = fb.handle};
        ioctl(fd, _IOW('d', 0x09, struct gem), &g);
    }
    close(fd);
    return fb.handle ? fb.fb_id : 0;
}

int main(int argc, char **argv) {
    if (argc != 4) return 2;
    static uint8_t px[W * H * 3], old[W * H * 3];
    const double end = now() + atof(argv[3]);
    uint32_t was = ~0u;
    for (int n = 0; now() < end; usleep(100000)) {
        const double t = now();
        memset(px, 0, sizeof px);
        const uint32_t fb = look(argv[1], px);
        if (fb == was && !memcmp(px, old, sizeof px)) continue;
        uint64_t sum = 0;
        for (size_t i = 0; i < sizeof px; i++) sum += px[i];
        char name[64], path[512];
        snprintf(name, sizeof name, "s%04d.ppm", n++);
        snprintf(path, sizeof path, "%s/%s", argv[2], name);
        FILE *f = fopen(path, "wb");
        if (f) { fprintf(f, "P6 %d %d 255\n", W, H); fwrite(px, 1, sizeof px, f); fclose(f); }
        printf("%.3f fb=%u mean=%.1f %s\n", t, fb, (double)sum / sizeof px, name);
        fflush(stdout);
        was = fb;
        memcpy(old, px, sizeof px);
    }
    return 0;
}
