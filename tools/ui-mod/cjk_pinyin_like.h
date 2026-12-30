/* Native-keyboard Chinese Pinyin SQLite LIKE matcher (header-only).
 *
 * Designed for libengine-ui-hook.so on Denon DJ PRIME 4+ (Engine OS 5.4.0):
 *  - 100% SQLite-compatible LIKE first (ASCII case-insensitive, exact UTF-8,
 *    '%', '_', optional 3rd-arg ESCAPE, NULL -> NULL, iterative O(N*M) bounded).
 *  - ~5 ns fast bypass for non-CJK haystacks and non-search/path/SQL patterns.
 *  - Zero heap allocation, zero locks, zero libm, zero .bss bloat (~58 KiB .rodata).
 *  - Purely algorithmic Unihan U+4E00..U+9FFF + polyphone lookup (cjk_pinyin_table.h).
 *  - Strictly bounded stack-only bitset DP (qlen <= 64, hlen <= 256, max 8 tokens):
 *      initials, 2-char retroflex initials, full pinyin, live end-of-query prefix,
 *      mixed CJK+pinyin, apostrophe syllable boundaries, multi-token space/'%',
 *      polyphones, and fuzzy pinyin (zh/z, ch/c, sh/s, n/l, f/h, r/l,
 *      an/ang, en/eng, in/ing, ian/iang, uan/uang, v/u).
 */
#ifndef ENGINEX_CJK_PINYIN_LIKE_H
#define ENGINEX_CJK_PINYIN_LIKE_H

#include <stddef.h>
#include <stdint.h>
#include <string.h>
#include "cjk_pinyin_table.h"

struct sc_pinyin_sqlite_api {
    void (*result_int)(void *ctx, int v);
    void (*result_null)(void *ctx);
    int (*value_bytes)(void *val);
    const unsigned char *(*value_text)(void *val);
    int (*value_type)(void *val);
};

static inline uint32_t sc_pl_ascii_lower(uint32_t cp) {
    return (cp >= 'A' && cp <= 'Z') ? (cp + ('a' - 'A')) : cp;
}

static inline int sc_pl_is_ascii_alpha(uint32_t cp) {
    return (cp >= 'a' && cp <= 'z') || (cp >= 'A' && cp <= 'Z');
}

static inline int sc_pl_is_vowel(unsigned char c) {
    return c == 'a' || c == 'e' || c == 'i' || c == 'o' || c == 'u' || c == 'v';
}

/* Decode one UTF-8 codepoint from s[*pos .. len-1]. Always advances *pos >= 1. */
static inline uint32_t sc_pl_utf8_next(const unsigned char *s, size_t len, size_t *pos) {
    size_t i = *pos;
    unsigned char b = s[i];
    if (b < 0x80u) {
        *pos = i + 1;
        return (uint32_t)b;
    }
    if ((b & 0xE0u) == 0xC0u && i + 2 <= len && (s[i + 1] & 0xC0u) == 0x80u) {
        uint32_t cp = ((uint32_t)(b & 0x1Fu) << 6) | (uint32_t)(s[i + 1] & 0x3Fu);
        if (cp >= 0x80u) {
            *pos = i + 2;
            return cp;
        }
    } else if ((b & 0xF0u) == 0xE0u && i + 3 <= len &&
               (s[i + 1] & 0xC0u) == 0x80u && (s[i + 2] & 0xC0u) == 0x80u) {
        uint32_t cp = ((uint32_t)(b & 0x0Fu) << 12) |
                      ((uint32_t)(s[i + 1] & 0x3Fu) << 6) |
                      (uint32_t)(s[i + 2] & 0x3Fu);
        if (cp >= 0x800u && (cp < 0xD800u || cp > 0xDFFFu)) {
            *pos = i + 3;
            return cp;
        }
    } else if ((b & 0xF8u) == 0xF0u && i + 4 <= len &&
               (s[i + 1] & 0xC0u) == 0x80u && (s[i + 2] & 0xC0u) == 0x80u &&
               (s[i + 3] & 0xC0u) == 0x80u) {
        uint32_t cp = ((uint32_t)(b & 0x07u) << 18) |
                      ((uint32_t)(s[i + 1] & 0x3Fu) << 12) |
                      ((uint32_t)(s[i + 2] & 0x3Fu) << 6) |
                      (uint32_t)(s[i + 3] & 0x3Fu);
        if (cp >= 0x10000u && cp <= 0x10FFFFu) {
            *pos = i + 4;
            return cp;
        }
    }
    *pos = i + 1;
    return 0x110000u + (uint32_t)b;
}

/* ASCII case-insensitive UTF-8 byte substring check (safe because non-ASCII bytes >= 0x80). */
static int sc_pl_utf8_istrstr(const unsigned char *hay, size_t hay_len,
                              const unsigned char *ned, size_t ned_len) {
    if (ned_len == 0) return 1;
    if (ned_len > hay_len) return 0;
    unsigned char first = (unsigned char)sc_pl_ascii_lower(ned[0]);
    size_t limit = hay_len - ned_len;
    for (size_t i = 0; i <= limit; i++) {
        if ((unsigned char)sc_pl_ascii_lower(hay[i]) != first) continue;
        size_t j = 1;
        while (j < ned_len &&
               sc_pl_ascii_lower(hay[i + j]) == sc_pl_ascii_lower(ned[j])) {
            j++;
        }
        if (j == ned_len) return 1;
    }
    return 0;
}

/* Iterative O(N*M) SQLite-compatible LIKE matcher (ASCII case-insensitive, exact UTF-8). */
static int sc_pl_sqlite_like(const unsigned char *pat, size_t pat_len,
                             const unsigned char *txt, size_t txt_len,
                             int has_esc, uint32_t esc_cp) {
    /* Fast path for the common substring search pattern '%literal%' (no inner wildcards). */
    if (!has_esc && pat_len >= 2 && pat[0] == '%' && pat[pat_len - 1] == '%') {
        int simple = 1;
        for (size_t i = 1; i + 1 < pat_len; i++) {
            if (pat[i] == '%' || pat[i] == '_') {
                simple = 0;
                break;
            }
        }
        if (simple) {
            return sc_pl_utf8_istrstr(txt, txt_len, pat + 1, pat_len - 2);
        }
    }

    size_t pi = 0, ti = 0;
    size_t star_pi = 0, star_ti = 0;
    int has_star = 0;

    for (;;) {
        if (pi < pat_len) {
            size_t next_pi = pi;
            uint32_t p_cp = sc_pl_utf8_next(pat, pat_len, &next_pi);
            int is_escaped = 0;
            if (has_esc && p_cp == esc_cp) {
                if (next_pi >= pat_len) return 0; /* trailing escape never matches */
                p_cp = sc_pl_utf8_next(pat, pat_len, &next_pi);
                is_escaped = 1;
            }
            if (!is_escaped && p_cp == '%') {
                while (next_pi < pat_len) {
                    size_t peek = next_pi;
                    uint32_t peek_cp = sc_pl_utf8_next(pat, pat_len, &peek);
                    if (peek_cp == '%' && (!has_esc || peek_cp != esc_cp)) {
                        next_pi = peek;
                    } else {
                        break;
                    }
                }
                if (next_pi == pat_len) return 1;
                has_star = 1;
                star_pi = next_pi;
                star_ti = ti;
                pi = next_pi;
                continue;
            }
            if (ti < txt_len) {
                size_t next_ti = ti;
                uint32_t t_cp = sc_pl_utf8_next(txt, txt_len, &next_ti);
                if ((!is_escaped && p_cp == '_') ||
                    sc_pl_ascii_lower(p_cp) == sc_pl_ascii_lower(t_cp)) {
                    pi = next_pi;
                    ti = next_ti;
                    continue;
                }
            }
        } else {
            if (ti == txt_len) return 1;
        }
        if (has_star && star_ti < txt_len) {
            (void)sc_pl_utf8_next(txt, txt_len, &star_ti);
            ti = star_ti;
            pi = star_pi;
            continue;
        }
        return 0;
    }
}

/* Fast UTF-8 byte scan: every U+4E00..U+9FFF codepoint starts with byte 0xE4..0xE9. */
static inline int sc_pl_has_cjk_utf8(const unsigned char *s, size_t len) {
    for (size_t i = 0; i < len; i++) {
        if ((unsigned int)(s[i] - 0xE4u) <= 5u) return 1;
    }
    return 0;
}

/* Non-alphanumeric separator characters skippable mid-match in track titles/artists. */
static inline int sc_pl_is_hay_sep(uint32_t cp) {
    if (cp <= 0x7Fu) {
        return cp == ' ' || cp == '\t' || cp == '\r' || cp == '\n' ||
               cp == '-' || cp == '_' || cp == '.' || cp == ',' ||
               cp == '/' || cp == '(' || cp == ')' || cp == '[' ||
               cp == ']' || cp == '{' || cp == '}' || cp == '\'' ||
               cp == '"' || cp == '&' || cp == '+' || cp == '~' ||
               cp == '!' || cp == '?' || cp == ':' || cp == ';';
    }
    if (cp == 0x00B7u || cp == 0x2013u || cp == 0x2014u || cp == 0x2026u ||
        cp == 0x3000u) {
        return 1;
    }
    if ((cp >= 0x2018u && cp <= 0x201Fu) || (cp >= 0x3001u && cp <= 0x301Fu)) {
        return 1;
    }
    if ((cp >= 0xFF01u && cp <= 0xFF0Fu) || (cp >= 0xFF1Au && cp <= 0xFF20u) ||
        (cp >= 0xFF3Bu && cp <= 0xFF40u) || (cp >= 0xFF5Bu && cp <= 0xFF65u)) {
        return 1;
    }
    return 0;
}

/* Fetch primary + all polyphone syllables for CJK codepoint cp. Returns count (0..16). */
static int sc_pl_cjk_get_syls(uint32_t cp, const char *out[16]) {
    if (cp < SC_CJK_PINYIN_START || cp > SC_CJK_PINYIN_END) return 0;
    uint16_t off = (uint16_t)(cp - SC_CJK_PINYIN_START);
    int n = 0;
    uint16_t pri = sc_cjk_pinyin_primary[off];
    if (pri > 0 && pri < SC_CJK_PINYIN_SYL_COUNT) {
        out[n++] = sc_cjk_pinyin_syls[pri];
    }
    uint32_t lo = 0, hi = SC_CJK_PINYIN_POLY_COUNT;
    while (lo < hi) {
        uint32_t mid = lo + ((hi - lo) >> 1);
        if (sc_cjk_pinyin_poly[mid].off < off) lo = mid + 1;
        else hi = mid;
    }
    while (lo < SC_CJK_PINYIN_POLY_COUNT && sc_cjk_pinyin_poly[lo].off == off) {
        uint16_t sid = sc_cjk_pinyin_poly[lo].syl;
        if (sid > 0 && sid < SC_CJK_PINYIN_SYL_COUNT && n < 16) {
            out[n++] = sc_cjk_pinyin_syls[sid];
        }
        lo++;
    }
    return n;
}

/* Exact prefilter: every exact, initial, retroflex, prefix, and fuzzy rule preserves
 * first letter except n<->l, f<->h, and r<->l. */
static inline int sc_pl_first_char_compat(char a, char b) {
    if (a == b) return 1;
    if ((a == 'n' && b == 'l') || (a == 'l' && b == 'n')) return 1;
    if ((a == 'f' && b == 'h') || (a == 'h' && b == 'f')) return 1;
    if ((a == 'r' && b == 'l') || (a == 'l' && b == 'r')) return 1;
    return 0;
}

/* Split lowercase ASCII syllable into initial (0, 1, or 2 chars) + vowel-led final. */
static inline size_t sc_pl_split_initial(const char *s, size_t len) {
    if (len >= 3 && (s[0] == 'z' || s[0] == 'c' || s[0] == 's') && s[1] == 'h' &&
        sc_pl_is_vowel((unsigned char)s[2])) {
        return 2;
    }
    if (len >= 2 && !sc_pl_is_vowel((unsigned char)s[0]) &&
        sc_pl_is_vowel((unsigned char)s[1])) {
        return 1;
    }
    return 0;
}

static inline int sc_pl_initial_fuzzy(const char *a, size_t alen,
                                      const char *b, size_t blen) {
    if (alen == blen && (alen == 0 || memcmp(a, b, alen) == 0)) return 1;
    if (alen == 0 || blen == 0) return 0;
    if (alen == 1 && blen == 2 && b[1] == 'h' && a[0] == b[0] &&
        (a[0] == 'z' || a[0] == 'c' || a[0] == 's')) {
        return 1;
    }
    if (blen == 1 && alen == 2 && a[1] == 'h' && a[0] == b[0] &&
        (b[0] == 'z' || b[0] == 'c' || b[0] == 's')) {
        return 1;
    }
    if (alen == 1 && blen == 1) {
        char x = a[0], y = b[0];
        if ((x == 'n' && y == 'l') || (x == 'l' && y == 'n')) return 1;
        if ((x == 'f' && y == 'h') || (x == 'h' && y == 'f')) return 1;
        if ((x == 'r' && y == 'l') || (x == 'l' && y == 'r')) return 1;
    }
    return 0;
}

/* Canonicalize final: v->u and {ang,eng,ing,iang,uang} -> {an,en,in,ian,uan}. */
static inline size_t sc_pl_canon_final(const char *f, size_t flen, char out[8]) {
    if (flen == 0 || flen > 6) return 0;
    for (size_t i = 0; i < flen; i++) {
        out[i] = (f[i] == 'v') ? 'u' : f[i];
    }
    if ((flen == 3 && out[2] == 'g' && out[1] == 'n' &&
         (out[0] == 'a' || out[0] == 'e' || out[0] == 'i')) ||
        (flen == 4 && out[3] == 'g' && out[2] == 'n' && out[1] == 'a' &&
         (out[0] == 'i' || out[0] == 'u'))) {
        flen--;
    }
    return flen;
}

static inline int sc_pl_fuzzy_full(const char *q, size_t qlen,
                                   const char *syl, size_t slen) {
    if (qlen < 2 || qlen > 6 || slen < 1 || slen > 6) return 0;
    size_t qi = sc_pl_split_initial(q, qlen);
    size_t si = sc_pl_split_initial(syl, slen);
    if (qi == 0 && !sc_pl_is_vowel((unsigned char)q[0])) return 0;
    if (si == 0 && !sc_pl_is_vowel((unsigned char)syl[0])) return 0;
    if (!sc_pl_initial_fuzzy(q, qi, syl, si)) return 0;
    char qf[8], sf[8];
    size_t qfl = sc_pl_canon_final(q + qi, qlen - qi, qf);
    size_t sfl = sc_pl_canon_final(syl + si, slen - si, sf);
    return qfl > 0 && qfl == sfl && memcmp(qf, sf, qfl) == 0;
}

/* Fuzzy live-typing prefix at the very end of a query token (requires qlen >= 2). */
static inline int sc_pl_fuzzy_prefix_end(const char *q, size_t qlen,
                                         const char *syl, size_t slen) {
    if (qlen < 2 || qlen > 6 || slen < 1 || slen > 6) return 0;
    size_t si = sc_pl_split_initial(syl, slen);
    if (qlen == 2 && (q[0] == 'z' || q[0] == 'c' || q[0] == 's') && q[1] == 'h') {
        return sc_pl_initial_fuzzy(q, 2, syl, si);
    }
    size_t qi = sc_pl_split_initial(q, qlen);
    if (qi == 0 && !sc_pl_is_vowel((unsigned char)q[0])) return 0;
    if (si == 0 && !sc_pl_is_vowel((unsigned char)syl[0])) return 0;
    if (!sc_pl_initial_fuzzy(q, qi, syl, si)) return 0;
    size_t qfl = qlen - qi;
    size_t sfl = slen - si;
    if (qfl == 0 || qfl > sfl) return 0;
    for (size_t i = 0; i < qfl; i++) {
        char qc = (q[qi + i] == 'v') ? 'u' : q[qi + i];
        char sc = (syl[si + i] == 'v') ? 'u' : syl[si + i];
        if (qc != sc) return 0;
    }
    return 1;
}

/* Bounded forward bitset DP: O(hlen * qlen), zero recursion, zero heap.
 * Matches qcp[0..qlen-1] (1 <= qlen <= 64) anywhere inside hcp[0..hlen-1]. */
static int sc_pl_dp_match(const uint32_t *hcp, size_t hlen,
                          const uint32_t *qcp, size_t qlen,
                          uint64_t sep_mask) {
    if (qlen == 0 || qlen > 64 || hlen == 0) return 0;
    uint64_t states = 0;

    for (size_t hi = 0; hi < hlen; hi++) {
        uint32_t hc = hcp[hi];
        uint64_t cur = states | UINT64_C(1);
        uint64_t next = 0;

        /* Skip non-alphanumeric separators mid-match (after matching >= 1 query char). */
        if (sc_pl_is_hay_sep(hc)) {
            next |= (states & ~UINT64_C(1));
        }

        int is_cjk = (hc >= SC_CJK_PINYIN_START && hc <= SC_CJK_PINYIN_END);
        const char *syls[16];
        int nsyl = -1;

        uint64_t bits = cur;
        while (bits) {
            unsigned qi = (unsigned)__builtin_ctzll(bits);
            bits &= bits - 1;

            /* Exact codepoint match (handles ASCII, digits, punctuation, mixed CJK). */
            if (hc == qcp[qi]) {
                if ((size_t)qi + 1 == qlen) return 1;
                next |= (UINT64_C(1) << (qi + 1));
            }

            if (!is_cjk) continue;
            uint32_t qc0 = qcp[qi];
            if (qc0 < 'a' || qc0 > 'z') continue;

            if (nsyl < 0) {
                nsyl = sc_pl_cjk_get_syls(hc, syls);
            }
            if (nsyl == 0) continue;

            /* Extract up to 6 contiguous ASCII letters without crossing an apostrophe. */
            char qrun[8];
            size_t qmax = 0;
            while ((size_t)qi + qmax < qlen && qmax < 6) {
                if (qmax > 0 && (sep_mask & (UINT64_C(1) << (qi + qmax)))) break;
                uint32_t c = qcp[qi + qmax];
                if (c < 'a' || c > 'z') break;
                qrun[qmax++] = (char)c;
            }
            int at_end = ((size_t)qi + qmax == qlen);

            for (int si = 0; si < nsyl; si++) {
                const char *syl = syls[si];
                if (!sc_pl_first_char_compat(qrun[0], syl[0])) continue;
                size_t slen = strlen(syl);
                if (slen == 0) continue;

                /* 1. Exact 1-char initial */
                if (qrun[0] == syl[0]) {
                    if ((size_t)qi + 1 == qlen) return 1;
                    next |= (UINT64_C(1) << (qi + 1));

                    /* 2. Exact 2-char retroflex initial (zh/ch/sh) */
                    if (qmax >= 2 && slen >= 2 && qrun[1] == 'h' && syl[1] == 'h' &&
                        (syl[0] == 'z' || syl[0] == 'c' || syl[0] == 's')) {
                        if ((size_t)qi + 2 == qlen) return 1;
                        next |= (UINT64_C(1) << (qi + 2));
                    }

                    /* 3. Exact full syllable */
                    if (slen <= qmax && memcmp(qrun, syl, slen) == 0) {
                        if ((size_t)qi + slen == qlen) return 1;
                        next |= (UINT64_C(1) << (qi + slen));
                    }

                    /* 4. Exact prefix of syllable at very end of token (live typing) */
                    if (at_end && qmax < slen && memcmp(qrun, syl, qmax) == 0) {
                        return 1;
                    }
                }

                /* 5. Fuzzy full syllable (k >= 2 so 1-letter initials stay crisp) */
                for (size_t k = 2; k <= qmax; k++) {
                    if (sc_pl_fuzzy_full(qrun, k, syl, slen)) {
                        if ((size_t)qi + k == qlen) return 1;
                        next |= (UINT64_C(1) << (qi + k));
                    }
                }

                /* 6. Fuzzy prefix at very end of token (k >= 2) */
                if (at_end && qmax >= 2 && sc_pl_fuzzy_prefix_end(qrun, qmax, syl, slen)) {
                    return 1;
                }
            }
        }
        states = next;
    }
    return 0;
}

/* Parse & validate pattern for Pinyin search, splitting on unescaped '%' and spaces.
 * Rejects path/URI delimiters ('/', '\\', ':'), sqlite_ prefix, extension filters,
 * stripped lengths outside 1..64 bytes, queries without ASCII letters, and >8 tokens. */
static int sc_pl_extract_tokens(const unsigned char *pat, size_t pat_len,
                                int has_esc, uint32_t esc_cp,
                                unsigned char tok_buf[64],
                                uint8_t tok_off[8], uint8_t tok_len[8],
                                int *ntok_out) {
    int leading_pct = 0;
    int started = 0;
    int pending_pct = 0;
    size_t pending_pct_bytes = 0;
    size_t stripped_bytes = 0;
    size_t buf_used = 0;
    int ntok = 0;
    int in_tok = 0;
    int has_ascii_alpha = 0;

    size_t pi = 0;
    while (pi < pat_len) {
        size_t item_start = pi;
        uint32_t cp = sc_pl_utf8_next(pat, pat_len, &pi);
        int is_escaped = 0;
        if (has_esc && cp == esc_cp) {
            if (pi >= pat_len) return 0;
            item_start = pi;
            cp = sc_pl_utf8_next(pat, pat_len, &pi);
            is_escaped = 1;
        }
        size_t item_len = pi - item_start;

        /* Never match internal file paths or URI schemes. */
        if (cp == '/' || cp == '\\' || cp == ':') return 0;

        if (!is_escaped && cp == '%') {
            if (!started) {
                leading_pct = 1;
            } else {
                pending_pct = 1;
                pending_pct_bytes += item_len;
                in_tok = 0;
            }
            continue;
        }

        if (!started) {
            started = 1;
        } else if (pending_pct) {
            stripped_bytes += pending_pct_bytes;
            pending_pct = 0;
            pending_pct_bytes = 0;
        }

        stripped_bytes += item_len;
        if (stripped_bytes > 64) return 0;

        if (cp == ' ' || cp == '\t') {
            in_tok = 0;
            continue;
        }

        if (sc_pl_is_ascii_alpha(cp)) has_ascii_alpha = 1;

        if (!in_tok) {
            if (ntok >= 8) return 0;
            tok_off[ntok] = (uint8_t)buf_used;
            tok_len[ntok] = 0;
            ntok++;
            in_tok = 1;
        }
        if (buf_used + item_len > 64) return 0;
        memcpy(tok_buf + buf_used, pat + item_start, item_len);
        buf_used += item_len;
        tok_len[ntok - 1] = (uint8_t)(tok_len[ntok - 1] + item_len);
    }

    int ends_with_pct = pending_pct;
    if (!started || stripped_bytes == 0 || stripped_bytes > 64) return 0;
    if (!has_ascii_alpha || ntok <= 0) return 0;

    /* Reject SQLite internal table patterns (sqlite_master, sqlite_sequence, ...). */
    if (tok_len[0] >= 7) {
        static const char sq_pfx[7] = "sqlite_";
        int is_sq = 1;
        for (size_t i = 0; i < 7; i++) {
            if ((char)sc_pl_ascii_lower(tok_buf[tok_off[0] + i]) != sq_pfx[i]) {
                is_sq = 0;
                break;
            }
        }
        if (is_sq) return 0;
    }

    /* Reject file-extension suffix filters like '%.mp3', '%.flac', '%.db'. */
    if (leading_pct && !ends_with_pct && tok_len[0] > 0 && tok_buf[tok_off[0]] == '.') {
        return 0;
    }

    *ntok_out = ntok;
    return 1;
}

/* After ordinary LIKE (or the Unicode-folded version) has already missed. */
static inline int sc_pinyin_like_fallback(const unsigned char *pat, size_t pat_len,
                                          const unsigned char *txt, size_t txt_len,
                                          int has_esc, uint32_t esc_cp) {
    /* 2. ~5 ns fast bypass when haystack contains no CJK UTF-8 bytes (0xE4..0xE9). */
    if (!sc_pl_has_cjk_utf8(txt, txt_len)) {
        return 0;
    }

    /* 3. Validate search pattern and tokenize on unescaped '%' and ASCII spaces. */
    unsigned char tok_buf[64];
    uint8_t tok_off[8], tok_len[8];
    int ntok = 0;
    if (!sc_pl_extract_tokens(pat, pat_len, has_esc, esc_cp,
                              tok_buf, tok_off, tok_len, &ntok)) {
        return 0;
    }

    /* 4. Lazily decode haystack into up to 256 lowercased codepoints on the stack. */
    uint32_t hcp[256];
    size_t hlen = 0;
    int h_decoded = 0;

    for (int t = 0; t < ntok; t++) {
        const unsigned char *ts = tok_buf + tok_off[t];
        size_t tl = tok_len[t];

        /* Fast path: literal ASCII case-insensitive UTF-8 substring match. */
        if (sc_pl_utf8_istrstr(txt, txt_len, ts, tl)) {
            continue;
        }

        if (!h_decoded) {
            size_t pos = 0;
            while (pos < txt_len && hlen < 256) {
                hcp[hlen++] = sc_pl_ascii_lower(sc_pl_utf8_next(txt, txt_len, &pos));
            }
            h_decoded = 1;
        }

        /* Decode query token, stripping apostrophe separators into sep_mask. */
        uint32_t qcp[64];
        size_t qlen = 0;
        uint64_t sep_mask = 0;
        int prev_sep = 0;
        size_t qpos = 0;
        while (qpos < tl && qlen < 64) {
            uint32_t cp = sc_pl_ascii_lower(sc_pl_utf8_next(ts, tl, &qpos));
            if (cp == '\'') {
                if (qlen > 0) prev_sep = 1;
                continue;
            }
            if (prev_sep) {
                sep_mask |= (UINT64_C(1) << qlen);
                prev_sep = 0;
            }
            qcp[qlen++] = cp;
        }
        if (qlen == 0) return 0;

        if (!sc_pl_dp_match(hcp, hlen, qcp, qlen, sep_mask)) {
            return 0;
        }
    }
    return 1;
}

/* Main matcher entry point: stock SQLite LIKE first, then fast-gated Pinyin search. */
static int sc_pinyin_like_match(const unsigned char *pat, size_t pat_len,
                                const unsigned char *txt, size_t txt_len,
                                int has_esc, const unsigned char *esc, size_t esc_len) {
    uint32_t esc_cp = 0;
    if (has_esc) {
        if (!esc || esc_len == 0) return 0;
        size_t epos = 0;
        esc_cp = sc_pl_utf8_next(esc, esc_len, &epos);
        if (epos != esc_len) return 0; /* SQLite ESCAPE must be a single character */
    }

    /* 1. 100% SQLite-compatible LIKE first. */
    if (sc_pl_sqlite_like(pat, pat_len, txt, txt_len, has_esc, esc_cp)) {
        return 1;
    }
    return sc_pinyin_like_fallback(pat, pat_len, txt, txt_len, has_esc, esc_cp);
}

/* SQLite scalar function callback body for both like(Y, X) and like(Y, X, Z). */
static void sc_pinyin_like_sqlite_eval(void *ctx, int argc, void **argv,
                                       const struct sc_pinyin_sqlite_api *sq) {
    if (!sq || argc < 2 || argc > 3) return;
    /* SQLITE_NULL == 5 */
    if (sq->value_type(argv[0]) == 5 || sq->value_type(argv[1]) == 5 ||
        (argc == 3 && sq->value_type(argv[2]) == 5)) {
        sq->result_null(ctx);
        return;
    }
    const unsigned char *pat = sq->value_text(argv[0]);
    int pat_len = pat ? sq->value_bytes(argv[0]) : 0;
    const unsigned char *txt = sq->value_text(argv[1]);
    int txt_len = txt ? sq->value_bytes(argv[1]) : 0;
    if (!pat) pat = (const unsigned char *)"";
    if (!txt) txt = (const unsigned char *)"";
    if (pat_len < 0) pat_len = 0;
    if (txt_len < 0) txt_len = 0;

    const unsigned char *esc = NULL;
    int esc_len = 0;
    int has_esc = 0;
    if (argc == 3) {
        esc = sq->value_text(argv[2]);
        esc_len = esc ? sq->value_bytes(argv[2]) : 0;
        if (!esc) esc = (const unsigned char *)"";
        if (esc_len < 0) esc_len = 0;
        has_esc = 1;
    }
    int matched = sc_pinyin_like_match(pat, (size_t)pat_len, txt, (size_t)txt_len,
                                       has_esc, esc, (size_t)esc_len);
    sq->result_int(ctx, matched);
}

#endif /* ENGINEX_CJK_PINYIN_LIKE_H */
