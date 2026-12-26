// folders_ahead.h (#508) on images made here, byte by byte: which folders are read, and that no card, however broken, holds it up.
// gcc -O2 -Wall -Wextra -fsanitize=address,undefined tools/edisksd-hook/test_folders_ahead.c -pthread -o /tmp/t && /tmp/t
#define _GNU_SOURCE
#include <assert.h>
#include <stdio.h>
#include <sys/mman.h>
#include <sys/types.h>
#include <unistd.h>
static ssize_t seen_pread(int fd, void *to, size_t n, off64_t at);
static void *seen_mmap(void *where, size_t n, int prot, int flags, int fd, off64_t at);
static int seen_madvise(void *m, size_t n, int advice);
#define pread64 seen_pread
#define mmap64 seen_mmap
#define madvise seen_madvise
#include "folders_ahead.h"
#undef pread64
#undef mmap64
#undef madvise

#define SIZE (64U << 20)
enum { FAT_AT = 1 << 20, HEAP_AT = 2 << 20, CLUSTERS = 400 };
static uint8_t *img;
static int unmounts, fail_after, stop_after;
static struct { uint64_t at; size_t n; } reads[1 << 17];
static unsigned count;
static ssize_t seen_pread(int fd, void *to, size_t n, off64_t at) {
    (void)fd;
    if (count < sizeof reads / sizeof *reads) reads[count] = (__typeof__(reads[0])){(uint64_t)at, n};
    count++;
    if (stop_after && count == (unsigned)stop_after) unmounts++;
    if (fail_after && count > (unsigned)fail_after) { errno = EIO; return -1; }
    if ((uint64_t)at >= SIZE) return 0;
    if (n > SIZE - (uint64_t)at) n = SIZE - (size_t)at;
    memcpy(to, img + at, n);
    return (ssize_t)n;
}
// The kernel sees a sector only in a page that was faulted in as single blocks (MADV_RANDOM, then POPULATE), before any plain read.
static struct { uint64_t at; unsigned before; } faults[1 << 15];
static unsigned fault_count;
static uint64_t mapped_at;
static int random_order;
static void *seen_mmap(void *where, size_t n, int prot, int flags, int fd, off64_t at) {
    (void)fd; assert(!where && n == 4096 && prot == PROT_READ && flags == MAP_SHARED && !(at & 4095));
    mapped_at = (uint64_t)at; random_order = 0;
    return mmap(NULL, n, prot, MAP_SHARED | MAP_ANONYMOUS, -1, 0);
}
static int seen_madvise(void *m, size_t n, int advice) {
    assert(m && n == 4096);
    if (advice == MADV_RANDOM) { random_order = 1; return 0; }
    assert(advice == MADV_POPULATE_READ && random_order);
    if (fault_count < sizeof faults / sizeof *faults) faults[fault_count++] = (__typeof__(faults[0])){mapped_at, count};
    return 0;
}
static int faulted_first(uint64_t at) {
    for (unsigned i = 0; i < fault_count; i++) if (faults[i].at == at) {
        for (unsigned k = 0; k < faults[i].before && k < count; k++) if (reads[k].at < at + 4096 && reads[k].at + reads[k].n > at) return 0;
        return 1;
    }
    return 0;
}
static int asked(uint64_t at, size_t n) { // is every byte of it read
    for (uint64_t p = at; p < at + n; p += 512) {
        int in = 0;
        for (unsigned i = 0; i < count && !in; i++) in = reads[i].at <= p && p + 512 <= reads[i].at + reads[i].n;
        if (!in) return 0;
    }
    return 1;
}
static void w16(uint8_t *p, uint32_t v) { p[0] = (uint8_t)v; p[1] = (uint8_t)(v >> 8); }
static void w32(uint8_t *p, uint32_t v) { w16(p, v); w16(p + 2, v >> 16); }
static uint32_t cluster_bytes;
static uint8_t *cl(uint32_t c) { return img + HEAP_AT + (size_t)(c - 2) * cluster_bytes; }
static void next(uint32_t c, uint32_t n) { w32(img + FAT_AT + 4 * (size_t)c, n); }
static void exfat(unsigned cluster_shift) {
    memset(img, 0, SIZE); cluster_bytes = 512U << cluster_shift;
    memcpy(img + 3, "EXFAT   ", 8); w32(img + 80, FAT_AT / 512); w32(img + 88, HEAP_AT / 512); w32(img + 92, CLUSTERS); w32(img + 96, 5);
    img[108] = 9; img[109] = (uint8_t)cluster_shift; w16(img + 510, 0xaa55); next(5, 0xffffffff);
}
static uint8_t *file(uint8_t *e, int dir, uint32_t first, uint32_t clusters, int one_piece) { // an entry set of exFAT: file, stream, name
    memset(e, 0, 96); e[0] = 0x85; e[1] = 2; e[4] = dir ? 0x10 : 0x20;
    e[32] = 0xc0; e[33] = one_piece ? 3 : 1; e[35] = 4; w32(e + 52, first); w32(e + 56, clusters * cluster_bytes);
    e[64] = 0xc1; memcpy(e + 66, "n\0a\0m\0e\0", 8);
    return e + 96;
}
static void fat32(unsigned per) {
    memset(img, 0, SIZE); cluster_bytes = 512 * per;
    memcpy(img + 82, "FAT32   ", 8); w16(img + 11, 512); img[13] = (uint8_t)per; w16(img + 14, FAT_AT / 512); img[16] = 2;
    w32(img + 36, (HEAP_AT - FAT_AT) / 512 / 2); w32(img + 32, SIZE / 512); w32(img + 44, 2); w16(img + 510, 0xaa55); next(2, 0x0fffffff);
}
static uint8_t *short_entry(uint8_t *e, const char *name, int attr, uint32_t first) {
    memset(e, 0, 32); memcpy(e, name, 11); e[11] = (uint8_t)attr; w16(e + 20, first >> 16); w16(e + 26, first); return e + 32;
}
static int run(void) {
    static int drive = -1;
    if (drive < 0) drive = open("/dev/zero", O_RDONLY | O_CLOEXEC);
    count = 0; fault_count = 0; unmounts = 0;
    return folders_ahead(drive, &unmounts);
}

static void test_exfat(void) {
    exfat(8);
    uint8_t *e = cl(5);
    e[0] = 0x83; e += 32; e[0] = 0x81; e += 32;      // label, bitmap
    e = file(e, 1, 10, 1, 1);                        // a small folder in one piece, no FAT entry
    e = file(e, 0, 50, 3, 1);                        // a file: not read
    e = file(e, 1, 11, 2, 0);                        // a folder in two pieces: 11 -> 20
    e = file(e, 1, 30, 2, 1);                        // two clusters in one piece
    uint8_t *gone = e; e = file(e, 1, 60, 1, 1); gone[0] = 0x05; gone[32] = 0x40; gone[64] = 0x41; // deleted: not read
    file(cl(10), 1, 12, 1, 1);                       // a folder in the small one, and one in that
    file(cl(12), 1, 13, 1, 1);
    next(11, 20); next(20, 0xffffffff);
    for (e = cl(11); e + 96 <= cl(11) + cluster_bytes; ) e = file(e, 0, 51, 1, 1);
    assert(e + 32 == cl(11) + cluster_bytes);        // a set over the cluster's end: its first entry here, the rest in the next piece
    { uint8_t s[96]; file(s, 1, 40, 1, 1); memcpy(e, s, 32); memcpy(cl(20), s + 32, 64); }
    for (e = cl(30); e < cl(31) + 96 * 10; ) e = file(e, 0, 51, 1, 1);
    file(e, 1, 41, 1, 1);
    assert(run() == 8);
    static const uint32_t folders[] = {5, 10, 12, 13, 40, 41};
    for (unsigned i = 0; i < 6; i++) assert(asked(HEAP_AT + (uint64_t)(folders[i] - 2) * cluster_bytes, 4096));
    static const uint32_t all[] = {5, 10, 11, 12, 13, 30, 40, 41};
    for (unsigned i = 0; i < 8; i++) assert(faulted_first(HEAP_AT + (uint64_t)(all[i] - 2) * cluster_bytes));
    assert(!asked(HEAP_AT + (uint64_t)(10 - 2) * cluster_bytes + 4096, 512)); // a small folder: its first page and no more
    assert(asked(HEAP_AT + (uint64_t)(11 - 2) * cluster_bytes, cluster_bytes) && asked(HEAP_AT + (uint64_t)(30 - 2) * cluster_bytes, cluster_bytes));
    assert(asked(HEAP_AT + (uint64_t)(20 - 2) * cluster_bytes, 512) && asked(HEAP_AT + (uint64_t)(31 - 2) * cluster_bytes, 512));
    static const uint32_t others[] = {50, 51, 60};
    for (unsigned i = 0; i < 3; i++) assert(!asked(HEAP_AT + (uint64_t)(others[i] - 2) * cluster_bytes, 512));
    for (unsigned i = 0; i < count; i++) assert(reads[i].n <= FA_PIECE);
    assert(count < 25); // not one read a sector
    puts("exFAT: every folder, in one piece, in two, a set over the end of a cluster; no file, no deleted folder: PASS");
}
static void test_cluster_sizes(void) {
    for (unsigned shift = 0; shift <= 10; shift++) {
        exfat(shift);
        uint8_t *e = cl(5), *end = cl(5) + cluster_bytes; uint32_t c = 6; int n = 1;
        while (e + 96 <= end && n < 40) { e = file(e, 1, c++, 1, 1); n++; }
        assert(run() == n);
        for (uint32_t k = 5; k < c; k++) assert(asked(HEAP_AT + (uint64_t)(k - 2) * cluster_bytes, cluster_bytes < 4096 ? cluster_bytes : 4096));
    }
    puts("exFAT: clusters of 512 bytes to 512 KiB: PASS");
}
static void test_fat32(void) {
    fat32(64);
    uint8_t *e = cl(2);
    e = short_entry(e, "MYCARD     ", 0x08, 0); e = short_entry(e, "Am\0y\0s\0e\0t\0", 0x0f, 0); e = short_entry(e, "MYSET      ", 0x10, 10);
    e = short_entry(e, "\xe5LD        ", 0x10, 60); e = short_entry(e, "SONG    MP3", 0x20, 50);
    e = short_entry(cl(10), ".          ", 0x10, 10); e = short_entry(e, "..         ", 0x10, 0); short_entry(e, "INNER      ", 0x10, 70);
    next(10, 0x5fffffff & 11); next(10, 11); next(11, 0x0fffffff); next(70, 0xffffffff);
    memset(cl(10) + 96, 0xe5, cluster_bytes - 96); short_entry(cl(11), "LATE       ", 0x10, 71); next(71, 0x0fffffff);
    assert(run() == 4);
    static const uint32_t folders[] = {2, 10, 11, 70, 71}; // to the end of the cluster: the kernel does not stop at the last entry
    for (unsigned i = 0; i < 5; i++) assert(asked(HEAP_AT + (uint64_t)(folders[i] - 2) * cluster_bytes, cluster_bytes));
    assert(!asked(HEAP_AT + (uint64_t)(60 - 2) * cluster_bytes, 512) && !asked(HEAP_AT + (uint64_t)(50 - 2) * cluster_bytes, 512));
    puts("FAT32: whole clusters of every folder; no label, long name, deleted folder or file: PASS");
}
static void test_others(void) {
    memset(img, 0, SIZE); assert(run() == -1);
    exfat(8); img[510] = 0; assert(run() == -1);
    exfat(8); img[108] = 13; assert(run() == -1);
    exfat(8); img[109] = 17; assert(run() == -1);
    exfat(8); w32(img + 96, 1); assert(run() == -1);
    exfat(8); w32(img + 96, CLUSTERS + 2); assert(run() == -1);
    fat32(64); memcpy(img + 82, "FAT16   ", 8); assert(run() == -1);
    fat32(64); img[13] = 3; assert(run() == -1);
    fat32(64); w32(img + 32, 100); assert(run() == -1);
    exfat(8); fail_after = 0; memcpy(img + 3, "NTFS    ", 8); assert(run() == -1);
    puts("other file systems and broken first sectors are left alone: PASS");
}
static void test_ends(void) {
    exfat(8); // a folder that holds itself and the root, with a FAT that goes round
    uint8_t *e = file(cl(5), 1, 10, 0x7fff, 0); file(e, 1, 11, 1, 0);
    memset(cl(10), 0x85, cluster_bytes); next(10, 10); file(cl(11), 1, 5, 1, 1); next(5, 5);
    int n = run(); assert(n > 0 && n <= (int)FA_FOLDERS);
    uint64_t bytes = 0; for (unsigned i = 0; i < count; i++) bytes += reads[i].n;
    assert(bytes <= (uint64_t)FA_BYTES + FA_FOLDER_BYTES + FA_PIECE * 2);
    exfat(8); e = cl(5); for (uint32_t c = 10; c < 30; c++) e = file(e, 1, c, 1, 1);
    const int all = run(); assert(all == 21); const unsigned whole = count;
    for (unsigned k = 1; k < whole; k++) { fail_after = (int)k; assert(run() < all); } // pulled at any moment
    fail_after = 0;
    stop_after = 8; assert(run() < all && count < 11); stop_after = 0; // an unmount
    puts("a loop, a pulled drive, an unmount: it ends: PASS");
}
static void test_thread(void) { // in the small stack of its own thread, on the drive's own descriptor
    exfat(8); uint8_t *e = cl(5); for (uint32_t c = 10; c < 30; c++) e = file(e, 1, c, 1, 1);
    for (e = cl(29); e + 96 <= cl(29) + cluster_bytes; ) e = file(e, 0, 51, 1, 1);
    assert(run() == 21); const unsigned whole = count;
    int drive = open("/dev/zero", O_RDONLY | O_CLOEXEC); assert(drive >= 0);
    count = 0; assert(!folders_ahead_start(drive, &unmounts)); assert(!close(drive));
    for (int i = 0; __atomic_load_n(&count, __ATOMIC_RELAXED) < whole && i < 5000; i++) usleep(1000);
    assert(count == whole); usleep(20000);
    assert(folders_ahead_start(-1, &unmounts) == -1 && open("/dev/null", O_RDONLY | O_CLOEXEC) == drive); close(drive); // its descriptor is closed
    puts("beside the mount: the same folders, nothing left open: PASS");
}
static void test_random(void) {
    srand(508);
    for (int round = 0; round < 3000; round++) {
        if (round & 1) { exfat((unsigned)rand() % 9); uint8_t *e = cl(5); for (int i = 0; i < 4 && e + 96 <= cl(6); i++) e = file(e, 1, 6 + (uint32_t)i, (uint32_t)rand() % 5, rand() & 1); }
        else { fat32(1U << (rand() % 8)); uint8_t *e = cl(2); for (int i = 0; i < 8; i++) e = short_entry(e, "FOLDER     ", 0x10, 3 + (uint32_t)i); }
        for (int i = 0; i < 12; i++) img[rand() % 3 ? (size_t)rand() % 512 : HEAP_AT + (size_t)rand() % 16384] = (uint8_t)rand();
        img[510] = 0x55; img[511] = 0xaa; memcpy(img + (round & 1 ? 3 : 82), round & 1 ? "EXFAT   " : "FAT32   ", 8);
        for (int i = 0; i < 20; i++) w32(img + FAT_AT + 4 * (rand() % 40), (uint32_t)rand());
        fail_after = 400; run(); fail_after = 0;
    }
    puts("3,000 damaged cards: PASS");
}
int main(void) {
    img = malloc(SIZE); assert(img);
    test_exfat(); test_cluster_sizes(); test_fat32(); test_others(); test_ends(); test_thread(); test_random();
    free(img); return 0;
}
