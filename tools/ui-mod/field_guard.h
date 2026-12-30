/* Engine trusts the counts inside two fields of a song's library row (official bug; feature field-guard, docs/OFFICIAL-BUGS.md).
 *
 * beatData, uncompressed: two doubles and a byte, then two beat grids (Engine's own and the DJ's), each a 64-bit count and count * 24
 * bytes of markers, then 9 bytes. The 32-bit programs make room for the low half of the count and then read by all of it: a count with
 * its upper half set writes past the memory that was asked for. A count that is merely far too large can end a program by an uncaught
 * exception. Two bytes too many in front of the first count are enough.
 * overviewWaveFormData, uncompressed: a 64-bit count, a second one, a double, then count * 3 bytes. A count far too large ends the
 * 64-bit program for want of memory.
 *
 * A field whose counts name more than it holds cannot be right. A grid without markers is no answer for it: Engine then analyses the
 * song as a new one and replaces its hot cues and loops. So Engine is given the grid that the field still holds whole, the DJ's first,
 * and an empty field only when there is none. An overview goes as an empty one: Engine then makes just the overview again. A field
 * with its counts inside its own bytes, every one that a program writes, goes to Engine as it is. */
#ifndef ENGINEX_FIELD_GUARD_H
#define ENGINEX_FIELD_GUARD_H
#include <stddef.h>
#include <stdint.h>
#include <string.h>

/* Qt 6: what a decoder is handed, a QByteArray. All zero is an empty one. */
struct sc_fg_bytes {
    void *data;
    const unsigned char *ptr;
    ptrdiff_t size;
};

static inline uint64_t sc_fg_be64(const unsigned char *p) {
    uint64_t v = 0;
    for (int i = 0; i < 8; i++) v = v << 8 | p[i];
    return v;
}

/* Every marker that a grid's count names is in the field. With fewer than 8 bytes left Engine reads a count of 0. */
static inline int sc_fg_beats_fit(const unsigned char *p, ptrdiff_t size) {
    ptrdiff_t at = 17;
    for (int grid = 0; grid < 2 && size - at >= 8; grid++) {
        uint64_t count = sc_fg_be64(p + at);
        at += 8;
        if (count > (uint64_t)(size - at) / 24) return 0;
        at += (ptrdiff_t)count * 24;
    }
    return 1;
}

/* A grid's markers in a field: where they start, how many, and the bytes behind the last grid. */
struct sc_fg_grid {
    ptrdiff_t at;
    uint64_t count;
    ptrdiff_t trailer;
};

/* Two markers at least, and the first two rise in place and in beat. */
static inline int sc_fg_grid_reads(const unsigned char *p, ptrdiff_t at, uint64_t count) {
    if (count < 2) return 0;
    double a, b;
    int64_t i, j;
    memcpy(&a, p + at, 8), memcpy(&i, p + at + 8, 8), memcpy(&b, p + at + 24, 8), memcpy(&j, p + at + 32, 8);
    return __builtin_isfinite(a) && __builtin_isfinite(b) && b > a && j > i;
}

/* The grid that a damaged beatData still holds whole. */
static inline int sc_fg_beats_find(const unsigned char *p, ptrdiff_t size, struct sc_fg_grid *g) {
    if (size < 25 + 48) return 0;
    /* The second grid ends the field, or stands 9 bytes before its end: its count is looked for from there. */
    for (ptrdiff_t trailer = 9; trailer >= 0; trailer -= 9)
        for (ptrdiff_t n = (size - trailer - 33) / 24; n >= 2; n--) {
            const ptrdiff_t at = size - trailer - 24 * n;
            if (sc_fg_be64(p + at - 8) != (uint64_t)n || !sc_fg_grid_reads(p, at, (uint64_t)n)) continue;
            *g = (struct sc_fg_grid){at, (uint64_t)n, trailer};
            return 1;
        }
    /* The first grid where it stands. A count with its upper half set may still have the right lower one. */
    const uint64_t room = (uint64_t)(size - 25) / 24;
    uint64_t first = sc_fg_be64(p + 17);
    if (first > room) first &= 0xffffffffu;
    if (first > room || !sc_fg_grid_reads(p, 25, first)) return 0;
    *g = (struct sc_fg_grid){25, first, 0};
    /* And behind it the second one, by the lower half of its count, when that ends the field as a program ends it. */
    const ptrdiff_t next = 25 + 24 * (ptrdiff_t)first, left = size - next - 8;
    if (left < 0) return 1;
    const uint64_t second = sc_fg_be64(p + next) & 0xffffffffu;
    if (second > (uint64_t)left / 24) return 1;
    const ptrdiff_t trailer = left - 24 * (ptrdiff_t)second;
    if ((trailer == 0 || trailer == 9) && sc_fg_grid_reads(p, next + 8, second)) *g = (struct sc_fg_grid){next + 8, second, trailer};
    return 1;
}

/* The bytes of a beatData that has that grid as both. */
static inline size_t sc_fg_beats_size(const struct sc_fg_grid *g) { return 17 + 2 * (8 + 24 * (size_t)g->count) + (size_t)g->trailer; }

static inline void sc_fg_beats_write(const unsigned char *p, ptrdiff_t size, const struct sc_fg_grid *g, unsigned char *out) {
    const size_t markers = 24 * (size_t)g->count;
    memcpy(out, p, 17);
    out += 17;
    for (int grid = 0; grid < 2; grid++, out += 8 + markers) {
        for (int i = 0; i < 8; i++) out[i] = (unsigned char)(g->count >> (56 - 8 * i));
        memcpy(out + 8, p + g->at, markers);
    }
    memcpy(out, p + size - g->trailer, (size_t)g->trailer);
}

/* Every column that the first count names is in the field (Engine reads no more of them than the second allows). */
static inline int sc_fg_overview_fits(const unsigned char *p, ptrdiff_t size) {
    if (size < 8) return 1;
    uint64_t count = sc_fg_be64(p);
    return !count || (size >= 24 && count <= (uint64_t)(size - 24) / 3);
}
#endif
