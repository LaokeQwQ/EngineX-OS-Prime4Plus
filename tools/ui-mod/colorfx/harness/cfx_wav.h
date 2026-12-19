/* Host-side WAV reader and writer for the harness (stdio and malloc are fine here).
 * Reads PCM 8/16/24/32, float32 and float64, mono or multichannel, WAVE_FORMAT_EXTENSIBLE, odd chunk padding, data
 * chunks whose size field is zero or too large (streamed files). Samples become planar float in -1..1.
 * Writes PCM16, PCM24 and float32 (plain WAVE_FORMAT_PCM / IEEE_FLOAT headers). */
#ifndef CFX_WAV_H
#define CFX_WAV_H

#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

enum { CFX_WAV_PCM16 = 0, CFX_WAV_PCM24 = 1, CFX_WAV_F32 = 2 };

struct cfx_wav {
    unsigned rate, channels, bits, tag; /* tag: 1 PCM, 3 float */
    size_t frames;
    float *ch[8]; /* planar, each `frames` long (up to 8 channels read; the rest are dropped) */
    unsigned nch_read;
};

static inline uint32_t cfx_wav_u32(const unsigned char *p) { return (uint32_t)p[0] | ((uint32_t)p[1] << 8) | ((uint32_t)p[2] << 16) | ((uint32_t)p[3] << 24); }
static inline uint32_t cfx_wav_u16(const unsigned char *p) { return (uint32_t)p[0] | ((uint32_t)p[1] << 8); }

static inline void cfx_wav_free(struct cfx_wav *w) {
    for (unsigned i = 0; i < 8; ++i) { free(w->ch[i]); w->ch[i] = NULL; }
    w->frames = 0;
}

/* Returns 0 on success, -1 with a message in err. */
static inline int cfx_wav_read(const char *path, struct cfx_wav *w, char *err, size_t errn) {
    memset(w, 0, sizeof *w);
    FILE *f = fopen(path, "rb");
    if (!f) { snprintf(err, errn, "cannot open %s", path); return -1; }
    fseek(f, 0, SEEK_END);
    long sz = ftell(f);
    fseek(f, 0, SEEK_SET);
    if (sz < 44) { fclose(f); snprintf(err, errn, "%s: too short for a WAV file", path); return -1; }
    unsigned char *b = (unsigned char *)malloc((size_t)sz);
    if (!b || fread(b, 1, (size_t)sz, f) != (size_t)sz) { free(b); fclose(f); snprintf(err, errn, "%s: read error", path); return -1; }
    fclose(f);
    if (memcmp(b, "RIFF", 4) || memcmp(b + 8, "WAVE", 4)) { free(b); snprintf(err, errn, "%s: not a RIFF/WAVE file", path); return -1; }
    size_t pos = 12, dpos = 0, dlen = 0;
    int have_fmt = 0, have_data = 0;
    unsigned tag = 0, nch = 0, rate = 0, bits = 0;
    while (pos + 8 <= (size_t)sz) {
        uint32_t clen = cfx_wav_u32(b + pos + 4);
        size_t body = pos + 8;
        if (!memcmp(b + pos, "fmt ", 4) && clen >= 16 && body + 16 <= (size_t)sz) {
            tag = cfx_wav_u16(b + body);
            nch = cfx_wav_u16(b + body + 2);
            rate = cfx_wav_u32(b + body + 4);
            bits = cfx_wav_u16(b + body + 14);
            if (tag == 0xFFFEu && clen >= 40 && body + 26 <= (size_t)sz) tag = cfx_wav_u16(b + body + 24);
            have_fmt = 1;
        } else if (!memcmp(b + pos, "data", 4)) {
            dpos = body;
            dlen = clen;
            if (dlen > (size_t)sz - dpos) dlen = (size_t)sz - dpos;
            have_data = 1;
            break;
        }
        size_t adv = 8 + (size_t)clen + (clen & 1u);
        if (adv == 0 || pos + adv > (size_t)sz) break;
        pos += adv;
    }
    if (!have_fmt || !have_data) { free(b); snprintf(err, errn, "%s: missing fmt or data chunk", path); return -1; }
    if (nch < 1 || nch > 8 || rate == 0) { free(b); snprintf(err, errn, "%s: unsupported channel count %u or rate %u", path, nch, rate); return -1; }
    int ok = (tag == 1 && (bits == 8 || bits == 16 || bits == 24 || bits == 32)) || (tag == 3 && (bits == 32 || bits == 64));
    if (!ok) { free(b); snprintf(err, errn, "%s: unsupported format tag %u, %u bits", path, tag, bits); return -1; }
    unsigned bps = bits / 8u;
    size_t frames = dlen / ((size_t)bps * nch);
    for (unsigned c = 0; c < nch; ++c) {
        w->ch[c] = (float *)calloc(frames ? frames : 1, sizeof(float));
        if (!w->ch[c]) { cfx_wav_free(w); free(b); snprintf(err, errn, "out of memory"); return -1; }
    }
    const unsigned char *d = b + dpos;
    for (size_t i = 0; i < frames; ++i) {
        for (unsigned c = 0; c < nch; ++c) {
            const unsigned char *s = d + (i * nch + c) * bps;
            float v;
            if (tag == 3 && bits == 32) { uint32_t u = cfx_wav_u32(s); memcpy(&v, &u, 4); }
            else if (tag == 3) { uint64_t u = (uint64_t)cfx_wav_u32(s) | ((uint64_t)cfx_wav_u32(s + 4) << 32); double dd; memcpy(&dd, &u, 8); v = (float)dd; }
            else if (bits == 8) v = ((float)((int)s[0] - 128)) * (1.0f / 128.0f);
            else if (bits == 16) v = (float)(int16_t)cfx_wav_u16(s) * (1.0f / 32768.0f);
            else if (bits == 24) { int32_t x = (int32_t)((uint32_t)s[0] << 8 | (uint32_t)s[1] << 16 | (uint32_t)s[2] << 24) >> 8; v = (float)x * (1.0f / 8388608.0f); }
            else v = (float)((double)(int32_t)cfx_wav_u32(s) / 2147483648.0);
            w->ch[c][i] = v;
        }
    }
    free(b);
    w->rate = rate; w->channels = nch; w->bits = bits; w->tag = tag; w->frames = frames; w->nch_read = nch;
    return 0;
}

static inline void cfx_wav_put32(unsigned char *p, uint32_t v) { p[0] = (unsigned char)v; p[1] = (unsigned char)(v >> 8); p[2] = (unsigned char)(v >> 16); p[3] = (unsigned char)(v >> 24); }
static inline void cfx_wav_put16(unsigned char *p, uint32_t v) { p[0] = (unsigned char)v; p[1] = (unsigned char)(v >> 8); }

/* Writes planar float data. 0 on success. PCM conversion: x * 2^(bits-1), round half away from zero, clipped; NaN -> 0. */
static inline int cfx_wav_write(const char *path, unsigned rate, unsigned channels, size_t frames, const float *const *planar, int format) {
    unsigned bits = format == CFX_WAV_PCM16 ? 16u : (format == CFX_WAV_PCM24 ? 24u : 32u);
    unsigned bps = bits / 8u;
    size_t dbytes = frames * channels * bps;
    if (dbytes > 0xFFFFFF00u) return -1;
    FILE *f = fopen(path, "wb");
    if (!f) return -1;
    unsigned char h[44];
    memcpy(h, "RIFF", 4); cfx_wav_put32(h + 4, (uint32_t)(36 + dbytes)); memcpy(h + 8, "WAVEfmt ", 8);
    cfx_wav_put32(h + 16, 16); cfx_wav_put16(h + 20, format == CFX_WAV_F32 ? 3u : 1u); cfx_wav_put16(h + 22, channels);
    cfx_wav_put32(h + 24, rate); cfx_wav_put32(h + 28, rate * channels * bps); cfx_wav_put16(h + 32, channels * bps); cfx_wav_put16(h + 34, bits);
    memcpy(h + 36, "data", 4); cfx_wav_put32(h + 40, (uint32_t)dbytes);
    int rc = fwrite(h, 1, 44, f) == 44 ? 0 : -1;
    enum { CH = 4096 };
    unsigned char *buf = (unsigned char *)malloc((size_t)CH * channels * bps);
    if (!buf) { fclose(f); return -1; }
    for (size_t i0 = 0; i0 < frames && rc == 0; i0 += CH) {
        size_t n = frames - i0 < CH ? frames - i0 : CH;
        unsigned char *o = buf;
        for (size_t i = 0; i < n; ++i)
            for (unsigned c = 0; c < channels; ++c) {
                float x = planar[c][i0 + i];
                if (format == CFX_WAV_F32) { uint32_t u; memcpy(&u, &x, 4); cfx_wav_put32(o, u); o += 4; continue; }
                double s = x == x ? (double)x * (bits == 16 ? 32768.0 : 8388608.0) : 0.0;
                double lim = bits == 16 ? 32767.0 : 8388607.0;
                s = s >= 0.0 ? s + 0.5 : s - 0.5;
                long v = s > lim ? (long)lim : (s < -lim - 1.0 ? (long)(-lim - 1.0) : (long)s);
                if (bits == 16) { cfx_wav_put16(o, (uint32_t)(int32_t)v & 0xFFFFu); o += 2; }
                else { o[0] = (unsigned char)(v & 0xFF); o[1] = (unsigned char)((v >> 8) & 0xFF); o[2] = (unsigned char)((v >> 16) & 0xFF); o += 3; }
            }
        if (fwrite(buf, 1, (size_t)(o - buf), f) != (size_t)(o - buf)) rc = -1;
    }
    free(buf);
    if (fclose(f)) rc = -1;
    return rc;
}

#endif /* CFX_WAV_H */
