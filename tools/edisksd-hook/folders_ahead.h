// Folders of an exFAT or FAT32 drive are read before Engine asks for them (#508).
//
// At the first look into a folder the unit's kernel (6.18) reads the folder's whole cluster ahead, sector by sector, each sector a
// request of its own (exfat_dir_readahead, fat_dir_readahead): 256 reads for one folder on a card with 128 KiB clusters, however
// little is in it. An SD card does about 1,500 reads a second, so a folder takes 0.17 s, and the drive's one lock is held
// meanwhile. Engine looks into every folder two levels down by itself, and each song of the folder the DJ opened waited for one of
// them: 632 songs, 110 s.
//
// The kernel leaves the reading ahead out when the folder's first sector is in its buffer cache already. So every folder's first
// 4 KiB (128 entries, all there is in most folders) are put there right after the mount: one read and one page of memory a folder.
// Only a folder with more entries is read on, in pieces; on FAT32 every folder to the end of its cluster, because the kernel does
// not stop at the last entry there. The drive is only read, through the kernel's own cache of it, so what is written meanwhile
// stays right. Anything not understood ends the walk: Engine then reads for itself, as before.
#ifndef FOLDERS_AHEAD_H
#define FOLDERS_AHEAD_H
#include <errno.h>
#include <fcntl.h>
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/prctl.h>
#include <unistd.h>

#ifndef MADV_POPULATE_READ
#define MADV_POPULATE_READ 22
#endif
#define FA_PAGE 4096U
#define FA_PIECE 131072U      // the kernel reads at most this much of a folder ahead
#define FA_FOLDERS 20000U
#define FA_BYTES (128U << 20) // in all: cache the kernel may drop at any time
#define FA_FOLDER_BYTES (8U << 20) // of one folder: some 40,000 songs

struct fa_volume { uint64_t heap, fat; uint32_t clusters, cluster_bytes, root; int fat32; };
struct fa_folder { uint32_t first; uint32_t size; }; // size in clusters for a folder in one piece, 0: follow the FAT
struct fa_parse { int directory, done; };

static uint32_t fa_u16(const uint8_t *p) { return (uint32_t)p[0] | (uint32_t)p[1] << 8; }
static uint32_t fa_u32(const uint8_t *p) { return (uint32_t)p[0] | (uint32_t)p[1] << 8 | (uint32_t)p[2] << 16 | (uint32_t)p[3] << 24; }
static uint64_t fa_u64(const uint8_t *p) { return fa_u32(p) | (uint64_t)fa_u32(p + 4) << 32; }
static int fa_read(int fd, void *to, size_t n, uint64_t at) {
    for (uint8_t *p = to; n;) {
        ssize_t r = pread64(fd, p, n, (off64_t)at);
        if (r < 0 && errno == EINTR) continue;
        if (r <= 0) return -1;
        p += r; n -= (size_t)r; at += (uint64_t)r;
    }
    return 0;
}
// The page with a folder's first sector, faulted in: only so the kernel hangs its buffers on it. After a plain read the page is
// there, but the kernel does not see the sector in it. Asked for with madvise, a drive pulled now is an error, not a signal.
static void fa_first_page(int fd, uint64_t at) {
    void *m = mmap64(NULL, FA_PAGE, PROT_READ, MAP_SHARED, fd, (off64_t)(at & ~(uint64_t)(FA_PAGE - 1)));
    if (m == MAP_FAILED) return;
    if (!madvise(m, FA_PAGE, MADV_RANDOM)) (void)madvise(m, FA_PAGE, MADV_POPULATE_READ);
    munmap(m, FA_PAGE);
}
static int fa_volume_of(int fd, struct fa_volume *v) {
    uint8_t b[512];
    if (fa_read(fd, b, sizeof b, 0) || b[510] != 0x55 || b[511] != 0xaa) return -1;
    if (!memcmp(b + 3, "EXFAT   ", 8)) {
        unsigned sector = b[108], cluster = b[109];
        if (sector < 9 || sector > 12 || cluster > 25 - sector) return -1;
        *v = (struct fa_volume){(uint64_t)fa_u32(b + 88) << sector, (uint64_t)fa_u32(b + 80) << sector, fa_u32(b + 92), 1U << (sector + cluster), fa_u32(b + 96), 0};
        return 0;
    }
    uint32_t sector = fa_u16(b + 11), per = b[13], fats = b[16], length = fa_u32(b + 36), all = fa_u32(b + 32);
    uint64_t data = fa_u16(b + 14) + (uint64_t)fats * length;
    if (memcmp(b + 82, "FAT32   ", 8) || sector < 512 || sector > 4096 || sector & (sector - 1) || !per || per & (per - 1) || !length || fa_u16(b + 22) || data >= all) return -1;
    *v = (struct fa_volume){data * sector, (uint64_t)fa_u16(b + 14) * sector, (uint32_t)((all - data) / per), sector * per, fa_u32(b + 44), 1};
    return 0;
}
static int fa_cluster_ok(const struct fa_volume *v, uint32_t c) { return c >= 2 && c - 2 < v->clusters; }
// The folders among a piece of entries, added to the end of the list.
static void fa_entries(const struct fa_volume *v, const uint8_t *e, size_t n, struct fa_parse *s, struct fa_folder *list, unsigned *count) {
    for (; n >= 32 && !s->done; e += 32, n -= 32) {
        if (!e[0]) { s->done = 1; return; }
        if (v->fat32) { // not a deleted one, "." and "..", or a piece of a long name
            uint32_t first = (fa_u16(e + 20) << 16 | fa_u16(e + 26)) & 0x0fffffff;
            if (e[0] != 0xe5 && e[0] != '.' && (e[11] & 0x18) == 0x10 && fa_cluster_ok(v, first) && *count < FA_FOLDERS) list[(*count)++] = (struct fa_folder){first, 0};
            continue;
        }
        if (e[0] == 0x85) { s->directory = !!(e[4] & 0x10); continue; }
        if (e[0] != 0xc0 || !s->directory) continue;
        s->directory = 0;
        uint32_t first = fa_u32(e + 20);
        uint64_t size = (fa_u64(e + 24) + v->cluster_bytes - 1) / v->cluster_bytes;
        if (!fa_cluster_ok(v, first) || !size || *count >= FA_FOLDERS) continue;
        list[(*count)++] = (struct fa_folder){first, e[1] & 2 ? size > v->clusters ? v->clusters : (uint32_t)size : 0};
    }
}
// Every folder of the volume on fd, the upper levels first, until *unmounts changes. Returns how many folders were read, -1 for
// another file system.
static int folders_ahead(int fd, const volatile int *unmounts) {
    const int now = *unmounts;
    struct fa_volume v;
    if (fa_volume_of(fd, &v) || !fa_cluster_ok(&v, v.root)) return -1;
    posix_fadvise(fd, 0, 0, POSIX_FADV_RANDOM); // read what is asked for, nothing behind it
    struct fa_folder *list = malloc(FA_FOLDERS * sizeof *list);
    uint8_t *piece = malloc(FA_PIECE);
    unsigned count = 0, at = 0, all = 0;
    if (!list || !piece) goto out;
    list[count++] = (struct fa_folder){v.root, 0};
    for (; at < count && all < FA_BYTES && *unmounts == now; at++) {
        struct fa_folder f = list[at];
        struct fa_parse s = {0, 0};
        uint32_t c = f.first;
        for (uint32_t k = 0, bytes = 0; (v.fat32 || !s.done) && *unmounts == now && bytes < FA_FOLDER_BYTES; k++) {
            uint64_t base = v.heap + (uint64_t)(c - 2) * v.cluster_bytes;
            for (uint32_t o = 0; o < v.cluster_bytes && (v.fat32 || !s.done); ) {
                uint32_t n = v.cluster_bytes - o < FA_PIECE ? v.cluster_bytes - o : FA_PIECE;
                if (!v.fat32 && !k && !o && n > FA_PAGE) { // most folders end in here
                    fa_first_page(fd, base);
                    n = FA_PAGE;
                } else if (o % FA_PIECE) n = FA_PIECE - o % FA_PIECE < n ? FA_PIECE - o % FA_PIECE : n;
                if (fa_read(fd, piece, n, base + o)) goto out; // the drive is gone
                fa_entries(&v, piece, n, &s, list, &count);
                o += n; bytes += n; all += n;
            }
            if (!v.fat32 && s.done) break;
            if (f.size) { if (k + 1 >= f.size) break; c++; }
            else { uint8_t next[4]; if (fa_read(fd, next, 4, v.fat + (uint64_t)c * 4)) goto out; c = fa_u32(next) & (v.fat32 ? 0x0fffffff : 0xffffffff); }
            if (!fa_cluster_ok(&v, c)) break;
        }
    }
out:
    free(piece); free(list);
    return (int)at;
}
// The same beside the mount, on a descriptor of its own. Without a thread to be had the kernel reads for itself, as before.
#define FA_STACK (128 * 1024)
struct fa_job { int fd; const volatile int *unmounts; };
static void *fa_thread(void *arg) {
    struct fa_job job = *(struct fa_job *)arg;
    free(arg);
    prctl(PR_SET_NAME, "folders-ahead");
    folders_ahead(job.fd, job.unmounts);
    close(job.fd);
    return NULL;
}
static int folders_ahead_start(int fd, const volatile int *unmounts) {
    struct fa_job *job = fd < 0 ? NULL : malloc(sizeof *job);
    pthread_attr_t attr;
    pthread_t thread;
    if (!job) return -1;
    *job = (struct fa_job){fcntl(fd, F_DUPFD_CLOEXEC, 3), unmounts};
    int failed = job->fd < 0 || pthread_attr_init(&attr);
    if (!failed) {
        failed = pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED) || pthread_attr_setstacksize(&attr, FA_STACK) ||
                 pthread_create(&thread, &attr, fa_thread, job);
        pthread_attr_destroy(&attr);
    }
    if (failed) { if (job->fd >= 0) close(job->fd); free(job); }
    return failed ? -1 : 0;
}
#endif
