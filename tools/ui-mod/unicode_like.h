/* Three-argument LIKE, adapted from SQLite 3.53.1's public-domain utf.c/func.c.
 * Preserve the original UTF-8 reader and wildcard/escape rules. GLOB and
 * two-argument LIKE never call this code. Only non-ASCII literal equality
 * is extended, using one-to-one simple folding independent of libc locale. */
#ifndef ENGINEX_UNICODE_LIKE_H
#define ENGINEX_UNICODE_LIKE_H

#include <limits.h>
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "sql_match.h"

#define SC_UNICODE_LIKE_NOESC_CP 0xe000u
#define SC_UNICODE_LIKE_NOESC_SQL " ESCAPE '\xee\x80\x80'"

/* Unicode Character Database 17.0.0, CaseFolding.txt: C/S entries in the
 * supported Latin, Greek, Cyrillic, Armenian and full-width Latin blocks.
 * Only non-ASCII to non-ASCII pairs; no full (multi-character) folds.
 *
 * UNICODE LICENSE V3
 * COPYRIGHT AND PERMISSION NOTICE
 *
 * Copyright © 1991-2026 Unicode, Inc.
 *
 * NOTICE TO USER: Carefully read the following legal agreement. BY
 * DOWNLOADING, INSTALLING, COPYING OR OTHERWISE USING DATA FILES, AND/OR
 * SOFTWARE, YOU UNEQUIVOCALLY ACCEPT, AND AGREE TO BE BOUND BY, ALL OF THE
 * TERMS AND CONDITIONS OF THIS AGREEMENT. IF YOU DO NOT AGREE, DO NOT
 * DOWNLOAD, INSTALL, COPY, DISTRIBUTE OR USE THE DATA FILES OR SOFTWARE.
 *
 * Permission is hereby granted, free of charge, to any person obtaining a
 * copy of data files and any associated documentation (the "Data Files") or
 * software and any associated documentation (the "Software") to deal in the
 * Data Files or Software without restriction, including without limitation
 * the rights to use, copy, modify, merge, publish, distribute, and/or sell
 * copies of the Data Files or Software, and to permit persons to whom the
 * Data Files or Software are furnished to do so, provided that either (a)
 * this copyright and permission notice appear with all copies of the Data
 * Files or Software, or (b) this copyright and permission notice appear in
 * associated Documentation.
 *
 * THE DATA FILES AND SOFTWARE ARE PROVIDED "AS IS", WITHOUT WARRANTY OF ANY
 * KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
 * MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT OF
 * THIRD PARTY RIGHTS.
 *
 * IN NO EVENT SHALL THE COPYRIGHT HOLDER OR HOLDERS INCLUDED IN THIS NOTICE
 * BE LIABLE FOR ANY CLAIM, OR ANY SPECIAL INDIRECT OR CONSEQUENTIAL DAMAGES,
 * OR ANY DAMAGES WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS,
 * WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION,
 * ARISING OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THE DATA
 * FILES OR SOFTWARE.
 *
 * Except as contained in this notice, the name of a copyright holder shall
 * not be used in advertising or otherwise to promote the sale, use or other
 * dealings in these Data Files or Software without prior written
 * authorization of the copyright holder.
 */
static const struct { uint16_t from, to; } sc_unicode_folds[] = {
    {0x00b5, 0x03bc}, {0x00c0, 0x00e0}, {0x00c1, 0x00e1}, {0x00c2, 0x00e2},
    {0x00c3, 0x00e3}, {0x00c4, 0x00e4}, {0x00c5, 0x00e5}, {0x00c6, 0x00e6},
    {0x00c7, 0x00e7}, {0x00c8, 0x00e8}, {0x00c9, 0x00e9}, {0x00ca, 0x00ea},
    {0x00cb, 0x00eb}, {0x00cc, 0x00ec}, {0x00cd, 0x00ed}, {0x00ce, 0x00ee},
    {0x00cf, 0x00ef}, {0x00d0, 0x00f0}, {0x00d1, 0x00f1}, {0x00d2, 0x00f2},
    {0x00d3, 0x00f3}, {0x00d4, 0x00f4}, {0x00d5, 0x00f5}, {0x00d6, 0x00f6},
    {0x00d8, 0x00f8}, {0x00d9, 0x00f9}, {0x00da, 0x00fa}, {0x00db, 0x00fb},
    {0x00dc, 0x00fc}, {0x00dd, 0x00fd}, {0x00de, 0x00fe}, {0x0100, 0x0101},
    {0x0102, 0x0103}, {0x0104, 0x0105}, {0x0106, 0x0107}, {0x0108, 0x0109},
    {0x010a, 0x010b}, {0x010c, 0x010d}, {0x010e, 0x010f}, {0x0110, 0x0111},
    {0x0112, 0x0113}, {0x0114, 0x0115}, {0x0116, 0x0117}, {0x0118, 0x0119},
    {0x011a, 0x011b}, {0x011c, 0x011d}, {0x011e, 0x011f}, {0x0120, 0x0121},
    {0x0122, 0x0123}, {0x0124, 0x0125}, {0x0126, 0x0127}, {0x0128, 0x0129},
    {0x012a, 0x012b}, {0x012c, 0x012d}, {0x012e, 0x012f}, {0x0132, 0x0133},
    {0x0134, 0x0135}, {0x0136, 0x0137}, {0x0139, 0x013a}, {0x013b, 0x013c},
    {0x013d, 0x013e}, {0x013f, 0x0140}, {0x0141, 0x0142}, {0x0143, 0x0144},
    {0x0145, 0x0146}, {0x0147, 0x0148}, {0x014a, 0x014b}, {0x014c, 0x014d},
    {0x014e, 0x014f}, {0x0150, 0x0151}, {0x0152, 0x0153}, {0x0154, 0x0155},
    {0x0156, 0x0157}, {0x0158, 0x0159}, {0x015a, 0x015b}, {0x015c, 0x015d},
    {0x015e, 0x015f}, {0x0160, 0x0161}, {0x0162, 0x0163}, {0x0164, 0x0165},
    {0x0166, 0x0167}, {0x0168, 0x0169}, {0x016a, 0x016b}, {0x016c, 0x016d},
    {0x016e, 0x016f}, {0x0170, 0x0171}, {0x0172, 0x0173}, {0x0174, 0x0175},
    {0x0176, 0x0177}, {0x0178, 0x00ff}, {0x0179, 0x017a}, {0x017b, 0x017c},
    {0x017d, 0x017e}, {0x0181, 0x0253}, {0x0182, 0x0183}, {0x0184, 0x0185},
    {0x0186, 0x0254}, {0x0187, 0x0188}, {0x0189, 0x0256}, {0x018a, 0x0257},
    {0x018b, 0x018c}, {0x018e, 0x01dd}, {0x018f, 0x0259}, {0x0190, 0x025b},
    {0x0191, 0x0192}, {0x0193, 0x0260}, {0x0194, 0x0263}, {0x0196, 0x0269},
    {0x0197, 0x0268}, {0x0198, 0x0199}, {0x019c, 0x026f}, {0x019d, 0x0272},
    {0x019f, 0x0275}, {0x01a0, 0x01a1}, {0x01a2, 0x01a3}, {0x01a4, 0x01a5},
    {0x01a6, 0x0280}, {0x01a7, 0x01a8}, {0x01a9, 0x0283}, {0x01ac, 0x01ad},
    {0x01ae, 0x0288}, {0x01af, 0x01b0}, {0x01b1, 0x028a}, {0x01b2, 0x028b},
    {0x01b3, 0x01b4}, {0x01b5, 0x01b6}, {0x01b7, 0x0292}, {0x01b8, 0x01b9},
    {0x01bc, 0x01bd}, {0x01c4, 0x01c6}, {0x01c5, 0x01c6}, {0x01c7, 0x01c9},
    {0x01c8, 0x01c9}, {0x01ca, 0x01cc}, {0x01cb, 0x01cc}, {0x01cd, 0x01ce},
    {0x01cf, 0x01d0}, {0x01d1, 0x01d2}, {0x01d3, 0x01d4}, {0x01d5, 0x01d6},
    {0x01d7, 0x01d8}, {0x01d9, 0x01da}, {0x01db, 0x01dc}, {0x01de, 0x01df},
    {0x01e0, 0x01e1}, {0x01e2, 0x01e3}, {0x01e4, 0x01e5}, {0x01e6, 0x01e7},
    {0x01e8, 0x01e9}, {0x01ea, 0x01eb}, {0x01ec, 0x01ed}, {0x01ee, 0x01ef},
    {0x01f1, 0x01f3}, {0x01f2, 0x01f3}, {0x01f4, 0x01f5}, {0x01f6, 0x0195},
    {0x01f7, 0x01bf}, {0x01f8, 0x01f9}, {0x01fa, 0x01fb}, {0x01fc, 0x01fd},
    {0x01fe, 0x01ff}, {0x0200, 0x0201}, {0x0202, 0x0203}, {0x0204, 0x0205},
    {0x0206, 0x0207}, {0x0208, 0x0209}, {0x020a, 0x020b}, {0x020c, 0x020d},
    {0x020e, 0x020f}, {0x0210, 0x0211}, {0x0212, 0x0213}, {0x0214, 0x0215},
    {0x0216, 0x0217}, {0x0218, 0x0219}, {0x021a, 0x021b}, {0x021c, 0x021d},
    {0x021e, 0x021f}, {0x0220, 0x019e}, {0x0222, 0x0223}, {0x0224, 0x0225},
    {0x0226, 0x0227}, {0x0228, 0x0229}, {0x022a, 0x022b}, {0x022c, 0x022d},
    {0x022e, 0x022f}, {0x0230, 0x0231}, {0x0232, 0x0233}, {0x023a, 0x2c65},
    {0x023b, 0x023c}, {0x023d, 0x019a}, {0x023e, 0x2c66}, {0x0241, 0x0242},
    {0x0243, 0x0180}, {0x0244, 0x0289}, {0x0245, 0x028c}, {0x0246, 0x0247},
    {0x0248, 0x0249}, {0x024a, 0x024b}, {0x024c, 0x024d}, {0x024e, 0x024f},
    {0x0370, 0x0371}, {0x0372, 0x0373}, {0x0376, 0x0377}, {0x037f, 0x03f3},
    {0x0386, 0x03ac}, {0x0388, 0x03ad}, {0x0389, 0x03ae}, {0x038a, 0x03af},
    {0x038c, 0x03cc}, {0x038e, 0x03cd}, {0x038f, 0x03ce}, {0x0391, 0x03b1},
    {0x0392, 0x03b2}, {0x0393, 0x03b3}, {0x0394, 0x03b4}, {0x0395, 0x03b5},
    {0x0396, 0x03b6}, {0x0397, 0x03b7}, {0x0398, 0x03b8}, {0x0399, 0x03b9},
    {0x039a, 0x03ba}, {0x039b, 0x03bb}, {0x039c, 0x03bc}, {0x039d, 0x03bd},
    {0x039e, 0x03be}, {0x039f, 0x03bf}, {0x03a0, 0x03c0}, {0x03a1, 0x03c1},
    {0x03a3, 0x03c3}, {0x03a4, 0x03c4}, {0x03a5, 0x03c5}, {0x03a6, 0x03c6},
    {0x03a7, 0x03c7}, {0x03a8, 0x03c8}, {0x03a9, 0x03c9}, {0x03aa, 0x03ca},
    {0x03ab, 0x03cb}, {0x03c2, 0x03c3}, {0x03cf, 0x03d7}, {0x03d0, 0x03b2},
    {0x03d1, 0x03b8}, {0x03d5, 0x03c6}, {0x03d6, 0x03c0}, {0x03d8, 0x03d9},
    {0x03da, 0x03db}, {0x03dc, 0x03dd}, {0x03de, 0x03df}, {0x03e0, 0x03e1},
    {0x03e2, 0x03e3}, {0x03e4, 0x03e5}, {0x03e6, 0x03e7}, {0x03e8, 0x03e9},
    {0x03ea, 0x03eb}, {0x03ec, 0x03ed}, {0x03ee, 0x03ef}, {0x03f0, 0x03ba},
    {0x03f1, 0x03c1}, {0x03f4, 0x03b8}, {0x03f5, 0x03b5}, {0x03f7, 0x03f8},
    {0x03f9, 0x03f2}, {0x03fa, 0x03fb}, {0x03fd, 0x037b}, {0x03fe, 0x037c},
    {0x03ff, 0x037d}, {0x0400, 0x0450}, {0x0401, 0x0451}, {0x0402, 0x0452},
    {0x0403, 0x0453}, {0x0404, 0x0454}, {0x0405, 0x0455}, {0x0406, 0x0456},
    {0x0407, 0x0457}, {0x0408, 0x0458}, {0x0409, 0x0459}, {0x040a, 0x045a},
    {0x040b, 0x045b}, {0x040c, 0x045c}, {0x040d, 0x045d}, {0x040e, 0x045e},
    {0x040f, 0x045f}, {0x0410, 0x0430}, {0x0411, 0x0431}, {0x0412, 0x0432},
    {0x0413, 0x0433}, {0x0414, 0x0434}, {0x0415, 0x0435}, {0x0416, 0x0436},
    {0x0417, 0x0437}, {0x0418, 0x0438}, {0x0419, 0x0439}, {0x041a, 0x043a},
    {0x041b, 0x043b}, {0x041c, 0x043c}, {0x041d, 0x043d}, {0x041e, 0x043e},
    {0x041f, 0x043f}, {0x0420, 0x0440}, {0x0421, 0x0441}, {0x0422, 0x0442},
    {0x0423, 0x0443}, {0x0424, 0x0444}, {0x0425, 0x0445}, {0x0426, 0x0446},
    {0x0427, 0x0447}, {0x0428, 0x0448}, {0x0429, 0x0449}, {0x042a, 0x044a},
    {0x042b, 0x044b}, {0x042c, 0x044c}, {0x042d, 0x044d}, {0x042e, 0x044e},
    {0x042f, 0x044f}, {0x0460, 0x0461}, {0x0462, 0x0463}, {0x0464, 0x0465},
    {0x0466, 0x0467}, {0x0468, 0x0469}, {0x046a, 0x046b}, {0x046c, 0x046d},
    {0x046e, 0x046f}, {0x0470, 0x0471}, {0x0472, 0x0473}, {0x0474, 0x0475},
    {0x0476, 0x0477}, {0x0478, 0x0479}, {0x047a, 0x047b}, {0x047c, 0x047d},
    {0x047e, 0x047f}, {0x0480, 0x0481}, {0x048a, 0x048b}, {0x048c, 0x048d},
    {0x048e, 0x048f}, {0x0490, 0x0491}, {0x0492, 0x0493}, {0x0494, 0x0495},
    {0x0496, 0x0497}, {0x0498, 0x0499}, {0x049a, 0x049b}, {0x049c, 0x049d},
    {0x049e, 0x049f}, {0x04a0, 0x04a1}, {0x04a2, 0x04a3}, {0x04a4, 0x04a5},
    {0x04a6, 0x04a7}, {0x04a8, 0x04a9}, {0x04aa, 0x04ab}, {0x04ac, 0x04ad},
    {0x04ae, 0x04af}, {0x04b0, 0x04b1}, {0x04b2, 0x04b3}, {0x04b4, 0x04b5},
    {0x04b6, 0x04b7}, {0x04b8, 0x04b9}, {0x04ba, 0x04bb}, {0x04bc, 0x04bd},
    {0x04be, 0x04bf}, {0x04c0, 0x04cf}, {0x04c1, 0x04c2}, {0x04c3, 0x04c4},
    {0x04c5, 0x04c6}, {0x04c7, 0x04c8}, {0x04c9, 0x04ca}, {0x04cb, 0x04cc},
    {0x04cd, 0x04ce}, {0x04d0, 0x04d1}, {0x04d2, 0x04d3}, {0x04d4, 0x04d5},
    {0x04d6, 0x04d7}, {0x04d8, 0x04d9}, {0x04da, 0x04db}, {0x04dc, 0x04dd},
    {0x04de, 0x04df}, {0x04e0, 0x04e1}, {0x04e2, 0x04e3}, {0x04e4, 0x04e5},
    {0x04e6, 0x04e7}, {0x04e8, 0x04e9}, {0x04ea, 0x04eb}, {0x04ec, 0x04ed},
    {0x04ee, 0x04ef}, {0x04f0, 0x04f1}, {0x04f2, 0x04f3}, {0x04f4, 0x04f5},
    {0x04f6, 0x04f7}, {0x04f8, 0x04f9}, {0x04fa, 0x04fb}, {0x04fc, 0x04fd},
    {0x04fe, 0x04ff}, {0x0500, 0x0501}, {0x0502, 0x0503}, {0x0504, 0x0505},
    {0x0506, 0x0507}, {0x0508, 0x0509}, {0x050a, 0x050b}, {0x050c, 0x050d},
    {0x050e, 0x050f}, {0x0510, 0x0511}, {0x0512, 0x0513}, {0x0514, 0x0515},
    {0x0516, 0x0517}, {0x0518, 0x0519}, {0x051a, 0x051b}, {0x051c, 0x051d},
    {0x051e, 0x051f}, {0x0520, 0x0521}, {0x0522, 0x0523}, {0x0524, 0x0525},
    {0x0526, 0x0527}, {0x0528, 0x0529}, {0x052a, 0x052b}, {0x052c, 0x052d},
    {0x052e, 0x052f}, {0x0531, 0x0561}, {0x0532, 0x0562}, {0x0533, 0x0563},
    {0x0534, 0x0564}, {0x0535, 0x0565}, {0x0536, 0x0566}, {0x0537, 0x0567},
    {0x0538, 0x0568}, {0x0539, 0x0569}, {0x053a, 0x056a}, {0x053b, 0x056b},
    {0x053c, 0x056c}, {0x053d, 0x056d}, {0x053e, 0x056e}, {0x053f, 0x056f},
    {0x0540, 0x0570}, {0x0541, 0x0571}, {0x0542, 0x0572}, {0x0543, 0x0573},
    {0x0544, 0x0574}, {0x0545, 0x0575}, {0x0546, 0x0576}, {0x0547, 0x0577},
    {0x0548, 0x0578}, {0x0549, 0x0579}, {0x054a, 0x057a}, {0x054b, 0x057b},
    {0x054c, 0x057c}, {0x054d, 0x057d}, {0x054e, 0x057e}, {0x054f, 0x057f},
    {0x0550, 0x0580}, {0x0551, 0x0581}, {0x0552, 0x0582}, {0x0553, 0x0583},
    {0x0554, 0x0584}, {0x0555, 0x0585}, {0x0556, 0x0586}, {0x1e00, 0x1e01},
    {0x1e02, 0x1e03}, {0x1e04, 0x1e05}, {0x1e06, 0x1e07}, {0x1e08, 0x1e09},
    {0x1e0a, 0x1e0b}, {0x1e0c, 0x1e0d}, {0x1e0e, 0x1e0f}, {0x1e10, 0x1e11},
    {0x1e12, 0x1e13}, {0x1e14, 0x1e15}, {0x1e16, 0x1e17}, {0x1e18, 0x1e19},
    {0x1e1a, 0x1e1b}, {0x1e1c, 0x1e1d}, {0x1e1e, 0x1e1f}, {0x1e20, 0x1e21},
    {0x1e22, 0x1e23}, {0x1e24, 0x1e25}, {0x1e26, 0x1e27}, {0x1e28, 0x1e29},
    {0x1e2a, 0x1e2b}, {0x1e2c, 0x1e2d}, {0x1e2e, 0x1e2f}, {0x1e30, 0x1e31},
    {0x1e32, 0x1e33}, {0x1e34, 0x1e35}, {0x1e36, 0x1e37}, {0x1e38, 0x1e39},
    {0x1e3a, 0x1e3b}, {0x1e3c, 0x1e3d}, {0x1e3e, 0x1e3f}, {0x1e40, 0x1e41},
    {0x1e42, 0x1e43}, {0x1e44, 0x1e45}, {0x1e46, 0x1e47}, {0x1e48, 0x1e49},
    {0x1e4a, 0x1e4b}, {0x1e4c, 0x1e4d}, {0x1e4e, 0x1e4f}, {0x1e50, 0x1e51},
    {0x1e52, 0x1e53}, {0x1e54, 0x1e55}, {0x1e56, 0x1e57}, {0x1e58, 0x1e59},
    {0x1e5a, 0x1e5b}, {0x1e5c, 0x1e5d}, {0x1e5e, 0x1e5f}, {0x1e60, 0x1e61},
    {0x1e62, 0x1e63}, {0x1e64, 0x1e65}, {0x1e66, 0x1e67}, {0x1e68, 0x1e69},
    {0x1e6a, 0x1e6b}, {0x1e6c, 0x1e6d}, {0x1e6e, 0x1e6f}, {0x1e70, 0x1e71},
    {0x1e72, 0x1e73}, {0x1e74, 0x1e75}, {0x1e76, 0x1e77}, {0x1e78, 0x1e79},
    {0x1e7a, 0x1e7b}, {0x1e7c, 0x1e7d}, {0x1e7e, 0x1e7f}, {0x1e80, 0x1e81},
    {0x1e82, 0x1e83}, {0x1e84, 0x1e85}, {0x1e86, 0x1e87}, {0x1e88, 0x1e89},
    {0x1e8a, 0x1e8b}, {0x1e8c, 0x1e8d}, {0x1e8e, 0x1e8f}, {0x1e90, 0x1e91},
    {0x1e92, 0x1e93}, {0x1e94, 0x1e95}, {0x1e9b, 0x1e61}, {0x1e9e, 0x00df},
    {0x1ea0, 0x1ea1}, {0x1ea2, 0x1ea3}, {0x1ea4, 0x1ea5}, {0x1ea6, 0x1ea7},
    {0x1ea8, 0x1ea9}, {0x1eaa, 0x1eab}, {0x1eac, 0x1ead}, {0x1eae, 0x1eaf},
    {0x1eb0, 0x1eb1}, {0x1eb2, 0x1eb3}, {0x1eb4, 0x1eb5}, {0x1eb6, 0x1eb7},
    {0x1eb8, 0x1eb9}, {0x1eba, 0x1ebb}, {0x1ebc, 0x1ebd}, {0x1ebe, 0x1ebf},
    {0x1ec0, 0x1ec1}, {0x1ec2, 0x1ec3}, {0x1ec4, 0x1ec5}, {0x1ec6, 0x1ec7},
    {0x1ec8, 0x1ec9}, {0x1eca, 0x1ecb}, {0x1ecc, 0x1ecd}, {0x1ece, 0x1ecf},
    {0x1ed0, 0x1ed1}, {0x1ed2, 0x1ed3}, {0x1ed4, 0x1ed5}, {0x1ed6, 0x1ed7},
    {0x1ed8, 0x1ed9}, {0x1eda, 0x1edb}, {0x1edc, 0x1edd}, {0x1ede, 0x1edf},
    {0x1ee0, 0x1ee1}, {0x1ee2, 0x1ee3}, {0x1ee4, 0x1ee5}, {0x1ee6, 0x1ee7},
    {0x1ee8, 0x1ee9}, {0x1eea, 0x1eeb}, {0x1eec, 0x1eed}, {0x1eee, 0x1eef},
    {0x1ef0, 0x1ef1}, {0x1ef2, 0x1ef3}, {0x1ef4, 0x1ef5}, {0x1ef6, 0x1ef7},
    {0x1ef8, 0x1ef9}, {0x1efa, 0x1efb}, {0x1efc, 0x1efd}, {0x1efe, 0x1eff},
    {0x1f08, 0x1f00}, {0x1f09, 0x1f01}, {0x1f0a, 0x1f02}, {0x1f0b, 0x1f03},
    {0x1f0c, 0x1f04}, {0x1f0d, 0x1f05}, {0x1f0e, 0x1f06}, {0x1f0f, 0x1f07},
    {0x1f18, 0x1f10}, {0x1f19, 0x1f11}, {0x1f1a, 0x1f12}, {0x1f1b, 0x1f13},
    {0x1f1c, 0x1f14}, {0x1f1d, 0x1f15}, {0x1f28, 0x1f20}, {0x1f29, 0x1f21},
    {0x1f2a, 0x1f22}, {0x1f2b, 0x1f23}, {0x1f2c, 0x1f24}, {0x1f2d, 0x1f25},
    {0x1f2e, 0x1f26}, {0x1f2f, 0x1f27}, {0x1f38, 0x1f30}, {0x1f39, 0x1f31},
    {0x1f3a, 0x1f32}, {0x1f3b, 0x1f33}, {0x1f3c, 0x1f34}, {0x1f3d, 0x1f35},
    {0x1f3e, 0x1f36}, {0x1f3f, 0x1f37}, {0x1f48, 0x1f40}, {0x1f49, 0x1f41},
    {0x1f4a, 0x1f42}, {0x1f4b, 0x1f43}, {0x1f4c, 0x1f44}, {0x1f4d, 0x1f45},
    {0x1f59, 0x1f51}, {0x1f5b, 0x1f53}, {0x1f5d, 0x1f55}, {0x1f5f, 0x1f57},
    {0x1f68, 0x1f60}, {0x1f69, 0x1f61}, {0x1f6a, 0x1f62}, {0x1f6b, 0x1f63},
    {0x1f6c, 0x1f64}, {0x1f6d, 0x1f65}, {0x1f6e, 0x1f66}, {0x1f6f, 0x1f67},
    {0x1f88, 0x1f80}, {0x1f89, 0x1f81}, {0x1f8a, 0x1f82}, {0x1f8b, 0x1f83},
    {0x1f8c, 0x1f84}, {0x1f8d, 0x1f85}, {0x1f8e, 0x1f86}, {0x1f8f, 0x1f87},
    {0x1f98, 0x1f90}, {0x1f99, 0x1f91}, {0x1f9a, 0x1f92}, {0x1f9b, 0x1f93},
    {0x1f9c, 0x1f94}, {0x1f9d, 0x1f95}, {0x1f9e, 0x1f96}, {0x1f9f, 0x1f97},
    {0x1fa8, 0x1fa0}, {0x1fa9, 0x1fa1}, {0x1faa, 0x1fa2}, {0x1fab, 0x1fa3},
    {0x1fac, 0x1fa4}, {0x1fad, 0x1fa5}, {0x1fae, 0x1fa6}, {0x1faf, 0x1fa7},
    {0x1fb8, 0x1fb0}, {0x1fb9, 0x1fb1}, {0x1fba, 0x1f70}, {0x1fbb, 0x1f71},
    {0x1fbc, 0x1fb3}, {0x1fbe, 0x03b9}, {0x1fc8, 0x1f72}, {0x1fc9, 0x1f73},
    {0x1fca, 0x1f74}, {0x1fcb, 0x1f75}, {0x1fcc, 0x1fc3}, {0x1fd3, 0x0390},
    {0x1fd8, 0x1fd0}, {0x1fd9, 0x1fd1}, {0x1fda, 0x1f76}, {0x1fdb, 0x1f77},
    {0x1fe3, 0x03b0}, {0x1fe8, 0x1fe0}, {0x1fe9, 0x1fe1}, {0x1fea, 0x1f7a},
    {0x1feb, 0x1f7b}, {0x1fec, 0x1fe5}, {0x1ff8, 0x1f78}, {0x1ff9, 0x1f79},
    {0x1ffa, 0x1f7c}, {0x1ffb, 0x1f7d}, {0x1ffc, 0x1ff3}, {0xff21, 0xff41},
    {0xff22, 0xff42}, {0xff23, 0xff43}, {0xff24, 0xff44}, {0xff25, 0xff45},
    {0xff26, 0xff46}, {0xff27, 0xff47}, {0xff28, 0xff48}, {0xff29, 0xff49},
    {0xff2a, 0xff4a}, {0xff2b, 0xff4b}, {0xff2c, 0xff4c}, {0xff2d, 0xff4d},
    {0xff2e, 0xff4e}, {0xff2f, 0xff4f}, {0xff30, 0xff50}, {0xff31, 0xff51},
    {0xff32, 0xff52}, {0xff33, 0xff53}, {0xff34, 0xff54}, {0xff35, 0xff55},
    {0xff36, 0xff56}, {0xff37, 0xff57}, {0xff38, 0xff58}, {0xff39, 0xff59},
    {0xff3a, 0xff5a},
};

static inline uint32_t sc_unicode_fold(uint32_t c) {
    if (c < 0x80 || c > 0xff3a) return c;
    unsigned lo = 0, hi = sizeof sc_unicode_folds / sizeof sc_unicode_folds[0];
    while (lo < hi) {
        const unsigned i = lo + (hi - lo) / 2;
        if (c < sc_unicode_folds[i].from) hi = i;
        else if (c > sc_unicode_folds[i].from) lo = i + 1;
        else return sc_unicode_folds[i].to;
    }
    return c;
}

static const unsigned char sc_utf8_trans1[64] = {
    0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07,
    0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f,
    0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17,
    0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f,
    0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07,
    0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f,
    0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07,
    0x00, 0x01, 0x02, 0x03, 0x00, 0x01, 0x00, 0x00,
};

static inline uint32_t sc_utf8_read(const unsigned char **p) {
    uint32_t c = *((*p)++);
    if (c >= 0xc0) {
        c = sc_utf8_trans1[c - 0xc0];
        while ((**p & 0xc0) == 0x80) c = (c << 6) + (0x3f & *((*p)++));
        if (c < 0x80 || (c & 0xfffff800u) == 0xd800 || (c & 0xfffffffeu) == 0xfffe) c = 0xfffd;
    }
    return c;
}

/* As in SQLite's Utf8Read / SQLITE_SKIP_UTF8, not a strict UTF-8 validator. */
#define SC_LIKE_UTF8_READ(p) ((p)[0] < 0x80 ? *((p)++) : sc_utf8_read(&(p)))
static inline const unsigned char *sc_utf8_skip(const unsigned char *p) {
    if (*(p++) >= 0xc0) while ((*p & 0xc0) == 0x80) ++p;
    return p;
}

static inline int sc_utf8_char_len(const unsigned char *p) {
    int n = 0;
    while (*p) { p = sc_utf8_skip(p); ++n; }
    return n;
}

static inline uint32_t sc_like_ascii_lower(uint32_t c) {
    return c >= 'A' && c <= 'Z' ? c + ('a' - 'A') : c;
}

static inline uint32_t sc_like_ascii_upper(uint32_t c) {
    return c >= 'a' && c <= 'z' ? c - ('a' - 'A') : c;
}

enum { SC_LIKE_MATCH = 0, SC_LIKE_NOMATCH = 1, SC_LIKE_NOWILDCARDMATCH = 2 };

static inline int sc_pattern_compare(const unsigned char *pattern, const unsigned char *text,
                                     uint32_t all, uint32_t one, uint32_t esc, int fold) {
    uint32_t c, d;
    const unsigned char *escaped = NULL;
    while ((c = SC_LIKE_UTF8_READ(pattern)) != 0) {
        if (c == all) {
            while ((c = SC_LIKE_UTF8_READ(pattern)) == all || (c == one && one != 0)) {
                if (c == one && sc_utf8_read(&text) == 0) return SC_LIKE_NOWILDCARDMATCH;
            }
            if (c == 0) return SC_LIKE_MATCH;
            if (c == esc) {
                c = sc_utf8_read(&pattern);
                if (c == 0) return SC_LIKE_NOWILDCARDMATCH;
            }
            if (c < 0x80) {
                const char stop[3] = {(char)sc_like_ascii_upper(c), (char)sc_like_ascii_lower(c), 0};
                for (;;) {
                    text += strcspn((const char *)text, stop);
                    if (*text == 0) break;
                    const int match = sc_pattern_compare(pattern, ++text, all, one, esc, fold);
                    if (match != SC_LIKE_NOMATCH) return match;
                }
            } else {
                const uint32_t folded = fold ? sc_unicode_fold(c) : c;
                for (;;) {
                    while (*text && *text < 0x80) ++text;
                    if (!*text) break;
                    d = sc_utf8_read(&text);
                    if (c != d && (!fold || d < 0x80 || sc_unicode_fold(d) != folded)) continue;
                    const int match = sc_pattern_compare(pattern, text, all, one, esc, fold);
                    if (match != SC_LIKE_NOMATCH) return match;
                }
            }
            return SC_LIKE_NOWILDCARDMATCH;
        }
        if (c == esc) {
            c = sc_utf8_read(&pattern);
            if (c == 0) return SC_LIKE_NOMATCH;
            escaped = pattern;
        }
        d = SC_LIKE_UTF8_READ(text);
        if (c == d) continue;
        if (c < 0x80 && d < 0x80 && sc_like_ascii_lower(c) == sc_like_ascii_lower(d)) continue;
        if (fold && c >= 0x80 && d >= 0x80 && sc_unicode_fold(c) == sc_unicode_fold(d)) continue;
        if (c == one && pattern != escaped && d != 0) continue;
        return SC_LIKE_NOMATCH;
    }
    return *text == 0 ? SC_LIKE_MATCH : SC_LIKE_NOMATCH;
}
#undef SC_LIKE_UTF8_READ

/* The extension API takes opaque SQLite types; this header neither links a
 * second SQLite into Engine nor depends on its private structure layout. */
typedef struct sqlite3 sqlite3;
typedef struct sqlite3_context sqlite3_context;
typedef struct sqlite3_value sqlite3_value;
typedef struct sqlite3_stmt sqlite3_stmt;
typedef void (*sc_like_callback)(sqlite3_context *, int, sqlite3_value **);
struct sc_sqlite_like_api {
    void (*result_error)(sqlite3_context *, const char *, int);
    void (*result_int)(sqlite3_context *, int);
    int (*value_bytes)(sqlite3_value *);
    const unsigned char *(*value_text)(sqlite3_value *);
    sqlite3 *(*context_db_handle)(sqlite3_context *);
    int (*limit)(sqlite3 *, int, int);
    int (*create_function_v2)(sqlite3 *, const char *, int, int, void *, sc_like_callback,
                              sc_like_callback, void (*)(sqlite3_context *), void (*)(void *));
    int (*finalize)(sqlite3_stmt *);
};

/* Optional library-search extension. It sees only a valid, non-NULL LIKE
 * that missed; SQLite errors, escapes and successful matches take precedence. */
typedef int (*sc_like3_fallback)(const unsigned char *, size_t, const unsigned char *, size_t, int, uint32_t);
static inline void sc_like3_eval_with_fallback(const struct sc_sqlite_like_api *api, sqlite3_context *ctx,
                                               sqlite3_value **argv, int fold_escaped, sc_like3_fallback fallback) {
    const int n = api->value_bytes(argv[0]);
    if (n > api->limit(api->context_db_handle(ctx), 8 /* SQLITE_LIMIT_LIKE_PATTERN_LENGTH */, -1)) {
        api->result_error(ctx, "LIKE or GLOB pattern too complex", -1);
        return;
    }
    const unsigned char *e = api->value_text(argv[2]);
    if (!e) return;
    if (sc_utf8_char_len(e) != 1) {
        api->result_error(ctx, "ESCAPE expression must be a single character", -1);
        return;
    }
    uint32_t esc = sc_utf8_read(&e);
    const int fold = fold_escaped || esc == SC_UNICODE_LIKE_NOESC_CP;
    if (esc == SC_UNICODE_LIKE_NOESC_CP) esc = 0;
    const unsigned char *pattern = api->value_text(argv[0]);
    const unsigned char *text = api->value_text(argv[1]);
    if (pattern && text) {
        int matched = sc_pattern_compare(pattern, text, esc == '%' ? 0 : '%',
                                         esc == '_' ? 0 : '_', esc, fold) == SC_LIKE_MATCH;
        /* Match the same NUL-terminated UTF-8 spans as sc_pattern_compare, including
         * when SQLite reports a larger byte count due to embedded NULs. */
        if (!matched && fallback)
            matched = fallback(pattern, strlen((const char *)pattern), text, strlen((const char *)text), esc != 0, esc);
        api->result_int(ctx, matched);
    }
}

static inline void sc_like3_eval_mode(const struct sc_sqlite_like_api *api, sqlite3_context *ctx,
                                      sqlite3_value **argv, int fold_escaped) {
    sc_like3_eval_with_fallback(api, ctx, argv, fold_escaped, NULL);
}

static inline void sc_like3_eval(const struct sc_sqlite_like_api *api, sqlite3_context *ctx,
                                 sqlite3_value **argv) {
    sc_like3_eval_mode(api, ctx, argv, 0);
}

/* Addresses are invalidated by the existing open hooks before Engine can use a
 * new connection. Never hold this lock while entering SQLite. */
static pthread_mutex_t sc_unicode_like_mu = PTHREAD_MUTEX_INITIALIZER;
static sqlite3 *sc_unicode_like_dbs[64];
static unsigned sc_unicode_like_next;

static inline void sc_unicode_like_forget(sqlite3 *db) {
    pthread_mutex_lock(&sc_unicode_like_mu);
    for (size_t i = 0; i < 64; ++i)
        if (sc_unicode_like_dbs[i] == db) sc_unicode_like_dbs[i] = NULL;
    pthread_mutex_unlock(&sc_unicode_like_mu);
}

static inline void sc_unicode_like_reset_cache(void) {
    pthread_mutex_lock(&sc_unicode_like_mu);
    memset(sc_unicode_like_dbs, 0, sizeof sc_unicode_like_dbs);
    sc_unicode_like_next = 0;
    pthread_mutex_unlock(&sc_unicode_like_mu);
}

static inline int sc_unicode_like_ensure(const struct sc_sqlite_like_api *api, sqlite3 *db, sc_like_callback func) {
    if (!db || !api->create_function_v2) return 1;
    pthread_mutex_lock(&sc_unicode_like_mu);
    for (size_t i = 0; i < 64; ++i) {
        if (sc_unicode_like_dbs[i] != db) continue;
        pthread_mutex_unlock(&sc_unicode_like_mu);
        return 0;
    }
    pthread_mutex_unlock(&sc_unicode_like_mu);
    const int rc = api->create_function_v2(db, "like", 3, 0x801 /* UTF8 | DETERMINISTIC */,
                                           NULL, func, NULL, NULL, NULL);
    if (rc) return rc;
    pthread_mutex_lock(&sc_unicode_like_mu);
    size_t vacant = 64;
    for (size_t i = 0; i < 64; ++i) {
        if (sc_unicode_like_dbs[i] == db) {
            pthread_mutex_unlock(&sc_unicode_like_mu);
            return 0;
        }
        if (!sc_unicode_like_dbs[i] && vacant == 64) vacant = i;
    }
    sc_unicode_like_dbs[vacant < 64 ? vacant : sc_unicode_like_next++ % 64] = db;
    pthread_mutex_unlock(&sc_unicode_like_mu);
    return 0;
}

#define SC_UNICODE_SEARCH_PREFIX "SELECT Track.id,"
static inline int sc_unicode_search_prefix(const char *sql, int n) {
    const size_t len = sizeof SC_UNICODE_SEARCH_PREFIX - 1;
    return sql && (n < 0 || (size_t)n >= len) && !strncmp(sql, SC_UNICODE_SEARCH_PREFIX, len);
}

static inline int sc_unicode_sql_id(unsigned char c) {
    return c >= 0x80 || (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') ||
           (c >= 'a' && c <= 'z') || c == '_' || c == '$';
}

/* Two passes: validate the single statement and count bytes, then copy it.
 * Match only parameterized LIKE in the observed Track-id SELECT, never a
 * quoted or commented token or a predicate that already has an ESCAPE. */
static inline int sc_unicode_search_scan(const char *sql, const char *start, const char *end,
                                         char *dst, size_t *extra_out, size_t *last_ins) {
    size_t extra = 0;
    const char *from = sql;
    unsigned depth = 1;
    for (const char *p = start; p < end;) {
        const unsigned char c = (unsigned char)*p;
        if (c == ';') {
            if (depth || !sc_sql_only_trailing_ws_semi_comments_n(p, end)) return 0;
            break;
        }
        if (c == '\'' || c == '"' || c == '`' || c == '[') {
            const char close = c == '[' ? ']' : (char)c;
            for (++p;;) {
                while (p < end && *p != close) ++p;
                if (p == end) return 0;
                ++p;
                if (c == '[' || p == end || *p != close) break;
            }
            continue;
        }
        if (end - p >= 2 && (p[0] == '-' && p[1] == '-')) {
            while (p < end && *p != '\n') ++p;
            continue;
        }
        if (end - p >= 2 && (p[0] == '/' && p[1] == '*')) {
            p += 2;
            while (end - p >= 2 && !(p[0] == '*' && p[1] == '/')) ++p;
            if (end - p < 2) return 0;
            p += 2;
            continue;
        }
        if (c == '(') ++depth;
        if (c == ')') {
            if (!depth) return 0;
            --depth;
        }
        if (c != 'L' || end - p < 6 || !(p[-1] == ')' || sc_sql_is_ws((unsigned char)p[-1])) ||
            memcmp(p, "LIKE", 4) || !sc_sql_is_ws((unsigned char)p[4])) { ++p; continue; }
        const char *q = p + 5;
        while (q < end && sc_sql_is_ws((unsigned char)*q)) ++q;
        if (q == end || *q++ != '?') { ++p; continue; }
        while (q < end && *q >= '0' && *q <= '9') ++q;
        if (q < end && sc_unicode_sql_id((unsigned char)*q)) { ++p; continue; }
        const char *next = sc_sql_skip_ws_and_comments_n(q, (int)(end - q), NULL);
        if (sc_sql_istarts_with_n(next, (int)(end - next), "ESCAPE", 6) &&
            (end - next == 6 || !sc_unicode_sql_id((unsigned char)next[6]))) { p = q; continue; }
        if (extra > (size_t)INT_MAX - sizeof SC_UNICODE_LIKE_NOESC_SQL) return 0;
        if (dst) {
            memcpy(dst, from, (size_t)(q - from));
            dst += q - from;
            memcpy(dst, SC_UNICODE_LIKE_NOESC_SQL, sizeof SC_UNICODE_LIKE_NOESC_SQL - 1);
            dst += sizeof SC_UNICODE_LIKE_NOESC_SQL - 1;
        }
        extra += sizeof SC_UNICODE_LIKE_NOESC_SQL - 1;
        *last_ins = (size_t)(q - sql) + extra;
        from = p = q;
    }
    if (depth || !extra) return 0;
    if (dst) {
        memcpy(dst, from, (size_t)(end - from));
        dst[end - from] = 0;
    }
    *extra_out = extra;
    return 1;
}

static inline int sc_unicode_search_rewrite(const char *sql, int n, char *stack_buf, size_t stack_cap,
                                            char **out, size_t *out_len, size_t *orig_len, size_t *last_ins) {
    static const char *const tokens[] = {"(SELECT", "uuid", "FROM", "main.Information", "LIMIT",
                                        "1)", "as", "databaseUuid", "FROM", "main.Track", "WHERE", "("};
    if (!sc_unicode_search_prefix(sql, n)) return 0;
    const size_t len = n < 0 ? strlen(sql) : strnlen(sql, (size_t)n);
    if (len >= INT_MAX) return 0;
    const char *p = sql + sizeof SC_UNICODE_SEARCH_PREFIX - 1, *end = sql + len;
    for (size_t i = 0; i < sizeof tokens / sizeof tokens[0]; ++i) {
        if (p == end || !sc_sql_is_ws((unsigned char)*p)) return 0;
        do ++p; while (p < end && sc_sql_is_ws((unsigned char)*p));
        const size_t width = strlen(tokens[i]);
        if ((size_t)(end - p) < width || memcmp(p, tokens[i], width)) return 0;
        p += width;
    }
    size_t extra;
    if (!sc_unicode_search_scan(sql, p, end, NULL, &extra, last_ins) || extra > (size_t)INT_MAX - len - 1) return 0;
    const size_t new_len = len + extra;
    char *copy = new_len < stack_cap ? stack_buf : malloc(new_len + 1);
    if (!copy) return -1;
    if (!sc_unicode_search_scan(sql, p, end, copy, &extra, last_ins)) {
        if (copy != stack_buf) free(copy);
        return 0;
    }
    *out = copy;
    *out_len = new_len;
    *orig_len = len;
    return 1;
}

typedef int (*sc_unicode_prepare_fn)(void *, const char *, int, unsigned, void *, void **, const char **);
static inline int sc_unicode_search_prepare(void *db, const char *sql, int n, unsigned flags, void *old,
                                            void **stmt, const char **tail, sc_unicode_prepare_fn orig,
                                            const struct sc_sqlite_like_api *api, sc_like_callback callback) {
    char small[512], *copy;
    size_t len, original, last;
    if (old || !api->finalize || sc_unicode_search_rewrite(sql, n, small, sizeof small, &copy, &len, &original, &last) <= 0)
        return orig(db, sql, n, flags, old, stmt, tail);
    int rc = sc_unicode_like_ensure(api, db, callback);
    if (!rc) {
        const char *copy_tail = NULL;
        rc = orig(db, copy, (int)len + 1, flags, old, stmt, tail ? &copy_tail : NULL);
        if (!rc && tail) {
            const uintptr_t addr = (uintptr_t)copy_tail, end_addr = (uintptr_t)(copy + len);
            if (addr >= (uintptr_t)(copy + last) && addr <= end_addr && end_addr - addr <= original) {
                *tail = sql + (original - (end_addr - addr));
            } else {
                if (stmt && *stmt) { api->finalize(*stmt); *stmt = NULL; }
                rc = 1;
            }
        }
    }
    if (copy != small) free(copy);
    return rc ? orig(db, sql, n, flags, old, stmt, tail) : 0;
}

#endif
