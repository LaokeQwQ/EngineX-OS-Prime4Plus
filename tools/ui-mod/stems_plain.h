/* #576: Stems that a computer made for a drive that was plugged into it (tools/stems/drive_stems.py).
 *
 * Engine keeps each AAC packet of a ".stems" file encrypted, with a key of its own that we neither have nor want. A computer therefore writes a file of
 * ours: the same MP4, but its packets are not encrypted, and each one says so in its first 16 bytes. They lie in "<library>/.enginex/stems", which only
 * EngineX shows to Engine (stems_home.h).
 *
 * Engine opens every packet it has read with FFmpeg's av_aes_crypt, in place, in its loading threads (never in the sound thread). For a packet of ours the
 * mark is taken off there and the cipher is not called. Every other packet goes to FFmpeg as it came: this code never looks at a key, and it opens nothing
 * that is closed.
 *
 *   on the drive   16 bytes mark | AAC packet | zeros up to a multiple of 16   (Engine reads only packets of such a size)
 *   for Engine     AAC packet | zeros | 16 bytes of 16                         (it takes off as many bytes as the last one says, PKCS#7)
 * An AAC decoder skips zeros behind a packet. */
#ifndef ENGINEX_STEMS_PLAIN_H
#define ENGINEX_STEMS_PLAIN_H

#include <stdint.h>
#include <string.h>

enum { SC_STEMS_BLOCK = 16 };
#define SC_STEMS_PLAIN "EngineX plain 1" /* 16 bytes with its zero; drive_stems.py MARK */

/* A packet of ours made ready for Engine in dst (which may be src). 0: not one of ours, nothing was touched. */
static int sc_stems_plain(uint8_t *dst, const uint8_t *src, int blocks) {
    _Static_assert(sizeof SC_STEMS_PLAIN == SC_STEMS_BLOCK, "the mark is one block");
    if (blocks < 2 || memcmp(src, SC_STEMS_PLAIN, SC_STEMS_BLOCK)) return 0;
    const size_t n = (size_t)(blocks - 1) * SC_STEMS_BLOCK;
    memmove(dst, src + SC_STEMS_BLOCK, n);
    memset(dst + n, SC_STEMS_BLOCK, SC_STEMS_BLOCK);
    return 1;
}

#endif
