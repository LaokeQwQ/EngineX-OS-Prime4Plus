// Plan-B prototype for read-only APFS on AZ04: lazy fill of sparse stub files on ext4 through
// fanotify pre-content events (FAN_PRE_ACCESS, Linux 6.14+, needs CONFIG_FANOTIFY_ACCESS_PERMISSIONS).
// The kernel stops a reader before it reads [offset, offset+count) of a marked file; this daemon
// copies that range from the APFS extents of the raw device into the stub, then lets the read go on.
//   fan_lazy <mountpoint> <stub file> <raw apfs image> <map.txt> <stats file>
// map.txt lines: "<logical byte> <absolute byte in raw image> <length>" (from apfs_extents.py's plan).
// Build: cc -O2 -static -o fan_lazy fan_lazy.c
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/fanotify.h>
#include <sys/stat.h>
#include <unistd.h>

#ifndef FAN_PRE_ACCESS
#define FAN_PRE_ACCESS 0x00100000
#endif
#ifndef FAN_EVENT_INFO_TYPE_RANGE
#define FAN_EVENT_INFO_TYPE_RANGE 6
struct fanotify_event_info_range {
    struct fanotify_event_info_header hdr;
    __u32 pad;
    __u64 offset;
    __u64 count;
};
#endif

#define BLK 4096ULL
#define CHUNK (64 * 1024ULL) // fill granularity: one event pulls whole 64 KiB chunks

struct ext { uint64_t logical, abs, len; };
static struct ext exts[4096];
static int n_ext;
static uint8_t *filled; // one byte per 4 KiB block of the stub
static uint64_t size, n_events, bytes_filled;

static int read_source(int raw, uint64_t off, uint8_t *buf, uint64_t len) {
    while (len) {
        int i;
        for (i = 0; i < n_ext; i++)
            if (off >= exts[i].logical && off < exts[i].logical + exts[i].len) break;
        if (i == n_ext) return -1;
        uint64_t in = off - exts[i].logical, n = exts[i].len - in;
        if (n > len) n = len;
        if (pread(raw, buf, n, exts[i].abs + in) != (ssize_t)n) return -1;
        off += n; buf += n; len -= n;
    }
    return 0;
}

static int fill(int fd, int raw, uint64_t off, uint64_t count) {
    static uint8_t buf[BLK];
    if (off >= size) return 0;
    uint64_t end = off + count;
    if (end > size || end < off) end = size;
    off -= off % CHUNK;
    end = (end + CHUNK - 1) / CHUNK * CHUNK;
    if (end > size) end = size;
    for (uint64_t b = off / BLK; b * BLK < end; b++) {
        if (filled[b]) continue;
        uint64_t n = size - b * BLK < BLK ? size - b * BLK : BLK;
        if (read_source(raw, b * BLK, buf, n)) return -1;
        if (pwrite(fd, buf, n, b * BLK) != (ssize_t)n) return -1;
        filled[b] = 1;
        bytes_filled += n;
    }
    return 0;
}

int main(int argc, char **argv) {
    if (argc != 6) { fprintf(stderr, "usage: fan_lazy <mnt> <stub> <raw> <map> <stats>\n"); return 2; }
    struct stat st, ev;
    if (stat(argv[2], &st)) { perror("stat stub"); return 1; }
    size = st.st_size;
    filled = calloc(size / BLK + 1, 1);
    int raw = open(argv[3], O_RDONLY);
    FILE *m = fopen(argv[4], "r");
    if (raw < 0 || !m) { perror("open raw/map"); return 1; }
    while (n_ext < 4096 && fscanf(m, "%lu %lu %lu", &exts[n_ext].logical, &exts[n_ext].abs, &exts[n_ext].len) == 3) n_ext++;
    int fan = fanotify_init(FAN_CLASS_PRE_CONTENT | FAN_CLOEXEC, O_RDWR | O_LARGEFILE | O_CLOEXEC);
    if (fan < 0) { perror("fanotify_init(FAN_CLASS_PRE_CONTENT)"); return 1; }
    if (fanotify_mark(fan, FAN_MARK_ADD | FAN_MARK_FILESYSTEM, FAN_PRE_ACCESS, AT_FDCWD, argv[1])) {
        perror("fanotify_mark(FAN_PRE_ACCESS)"); return 1;
    }
    fprintf(stderr, "fan_lazy: watching %s, stub %lu bytes, %d source extents\n", argv[1], (unsigned long)size, n_ext);
    for (;;) {
        char buf[8192];
        ssize_t len = read(fan, buf, sizeof buf);
        if (len < 0) { if (errno == EINTR) continue; perror("read"); return 1; }
        for (struct fanotify_event_metadata *e = (void *)buf; FAN_EVENT_OK(e, len); e = FAN_EVENT_NEXT(e, len)) {
            if (e->fd < 0) continue;
            uint64_t off = 0, count = UINT64_MAX;
            for (char *p = (char *)e + e->metadata_len; p < (char *)e + e->event_len;) {
                struct fanotify_event_info_header *h = (void *)p;
                if (h->info_type == FAN_EVENT_INFO_TYPE_RANGE) {
                    struct fanotify_event_info_range *r = (void *)p;
                    off = r->offset; count = r->count;
                }
                if (!h->len) break;
                p += h->len;
            }
            struct fanotify_response resp = { .fd = e->fd, .response = FAN_ALLOW };
            // Only the stub is ours; every other file on the file system passes untouched.
            if ((e->mask & FAN_PRE_ACCESS) && !fstat(e->fd, &ev) && ev.st_ino == st.st_ino && ev.st_dev == st.st_dev) {
                n_events++;
                if (fill(e->fd, raw, off, count)) resp.response = FAN_DENY; // the reader gets an error, never zeros
                FILE *s = fopen(argv[5], "w");
                if (s) { fprintf(s, "events=%lu filled=%lu\n", (unsigned long)n_events, (unsigned long)bytes_filled); fclose(s); }
            }
            if (write(fan, &resp, sizeof resp) != sizeof resp) perror("respond");
            close(e->fd);
        }
    }
}
