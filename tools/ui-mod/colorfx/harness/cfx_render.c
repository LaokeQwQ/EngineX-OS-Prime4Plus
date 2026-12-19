/* cfx_render: deterministic offline renderer for any ColorFX effect of the registry (cfx_all.h).
 *
 *   cfx_render --effect NAME (--in FILE.wav | --raw FILE [raw opts] | --gen SPEC) [options]
 *
 * Input   --in FILE.wav          PCM 8/16/24/32, float32/64, mono or stereo, WAVE_FORMAT_EXTENSIBLE
 *         --raw FILE             headerless float32 or int16 (--raw-format f32|s16, --raw-layout interleaved|planar,
 *                                --raw-channels N, rate from --rate)
 *         --gen SPEC             music, noise[:amp], sine:F[:amp], sweep[:amp], impulse[:at[:amp]], silence, dc[:amp]
 *         --seed N               seed of noise and music (default 1)
 *         --mute-ch N            zero channel N of the input (single-channel stimuli for cross-talk tests)
 * Setup   --effect NAME          registry name (--list prints them), "none" (input passes through: stimulus files),
 *                                or "_test" (the harness test effect, cfx_hfx.h)
 *         --rate R               processing rate (default: file rate, or 48000)
 *         --channels 1|2         processing channels (default: input's, generators 2); stereo to mono averages, mono to stereo copies
 *         --block N              host block size 1..65536 (default 512); the output does not depend on it
 *         --duration SEC         input length (generators default 8; files: truncate or zero-pad to it)
 *         --tail SEC             render this much silent input after the input ends
 *         --inplace              process in place (in == out), the result must equal the separate-buffer render
 * Control --set NAME=VALUE       initial parameter. NAME: color param hold time feedback level type tone x0..x7.
 *                                VALUE: 0..1 normalised, or an 8-bit code with a c suffix (127c).
 *         --auto "color:0@0,0.5@2.5,1@5; param:ramp:0@0,1@5"
 *                                step events NAME:VALUE@SEC,...; the ramp form expands to one event per millisecond
 *                                (linear in the normalised value), the last point is an event of its own.
 *         --reset-at SEC         cfx_reset() at that time (repeatable), also during silence, tail or active input
 *         --rate-switch SEC:RATE cfx_prepare() at another rate at that time (state cleared, parameters kept), as the cfx_t tests do;
 *                                the sample stream continues unchanged
 *         Event times are seconds converted to sample indices with the initial --rate. An event takes effect exactly at its
 *         sample: blocks are split there, so the result is independent of --block.
 * Output  --out FILE.wav         --format pcm16|pcm24|float32 (default float32)
 *         --hash                 print "hash=<16 hex> frames=N channels=C rate=R": FNV-1a 64 over the float32 output samples
 *                                (frame-interleaved, little-endian bytes), comparable between native and armhf renders
 *         --quiet                no summary on stderr
 */
#define _POSIX_C_SOURCE 200809L
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "cfx_gen.h"
#include "cfx_hfx.h"
#include "cfx_wav.h"

enum { EV_PARAM = 0, EV_RESET, EV_RATE };
struct ev { uint64_t at; unsigned seq; int kind, id; float v; unsigned rate; };
struct evlist { struct ev *e; size_t n, cap; };

static void ev_add(struct evlist *L, uint64_t at, int kind, int id, float v, unsigned rate) {
    if (L->n == L->cap) {
        L->cap = L->cap ? L->cap * 2 : 256;
        L->e = (struct ev *)realloc(L->e, L->cap * sizeof(struct ev));
        if (!L->e) { fprintf(stderr, "out of memory\n"); exit(1); }
    }
    struct ev *e = &L->e[L->n];
    e->at = at; e->seq = (unsigned)L->n; e->kind = kind; e->id = id; e->v = v; e->rate = rate;
    ++L->n;
}
static int ev_cmp(const void *a, const void *b) {
    const struct ev *x = (const struct ev *)a, *y = (const struct ev *)b;
    if (x->at != y->at) return x->at < y->at ? -1 : 1;
    return x->seq < y->seq ? -1 : (x->seq > y->seq ? 1 : 0);
}

static const char *const pnames[] = {"color", "param", "hold", "time", "feedback", "level", "type", "tone", "x0", "x1", "x2", "x3", "x4", "x5", "x6", "x7"};
static int param_id(const char *s) {
    for (int i = 0; i < 16; ++i)
        if (!strcmp(s, pnames[i])) return i;
    return -1;
}
static int parse_val(const char *s, float *v) {
    char *end;
    double d = strtod(s, &end);
    if (end == s) return -1;
    if (*end == 'c' && end[1] == 0) { *v = cfx_ctl8_norm((int)(d + 0.5)); return 0; }
    if (*end) return -1;
    *v = (float)d;
    return 0;
}
static uint64_t at_sample(double sec, unsigned rate) { return (uint64_t)cfx_h_floor(sec * (double)rate + 0.5); }
static void die(const char *m, const char *a) { fprintf(stderr, "cfx_render: %s%s%s\n", m, a ? ": " : "", a ? a : ""); exit(2); }

/* --auto "name:v@t,v@t; name:ramp:v@t,..." */
static void parse_auto(const char *spec, struct evlist *L, unsigned rate) {
    char *copy = strdup(spec);
    char *save1 = NULL;
    for (char *seg = strtok_r(copy, ";", &save1); seg; seg = strtok_r(NULL, ";", &save1)) {
        while (*seg == ' ') ++seg;
        char *colon = strchr(seg, ':');
        if (!colon) die("bad --auto segment", seg);
        *colon = 0;
        int id = param_id(seg);
        if (id < 0) die("unknown parameter in --auto", seg);
        char *rest = colon + 1;
        int ramp = 0;
        if (!strncmp(rest, "ramp:", 5)) { ramp = 1; rest += 5; }
        static double pt[4096];
        static float pv[4096];
        size_t np = 0;
        char *save2 = NULL;
        for (char *p = strtok_r(rest, ",", &save2); p; p = strtok_r(NULL, ",", &save2)) {
            char *at = strchr(p, '@');
            if (!at || np >= 4096) die("bad --auto point (VALUE@SEC)", p);
            *at = 0;
            if (parse_val(p, &pv[np]) != 0) die("bad --auto value", p);
            pt[np] = atof(at + 1);
            if (pt[np] < 0.0) die("negative --auto time", at + 1);
            ++np;
        }
        for (size_t j = 0; j < np; ++j) {
            ev_add(L, at_sample(pt[j], rate), EV_PARAM, id, pv[j], 0);
            if (ramp && j + 1 < np)
                for (unsigned m = 1;; ++m) {
                    double t = pt[j] + (double)m * 0.001;
                    if (t >= pt[j + 1] - 1.0e-9) break;
                    double u = (t - pt[j]) / (pt[j + 1] - pt[j]);
                    ev_add(L, at_sample(t, rate), EV_PARAM, id, (float)((double)pv[j] + ((double)pv[j + 1] - (double)pv[j]) * u), 0);
                }
        }
    }
    free(copy);
}

static uint64_t fnv_planar(float *const *p, unsigned ch, size_t n) {
    uint64_t h = 1469598103934665603ull;
    for (size_t i = 0; i < n; ++i)
        for (unsigned c = 0; c < ch; ++c) {
            uint32_t u = cfx_f2u(p[c][i]);
            for (int b = 0; b < 4; ++b) { h ^= (u >> (8 * b)) & 0xffu; h *= 1099511628211ull; }
        }
    return h;
}

static union { union cfx_any a; struct cfx_h_test t; } slot;

int main(int argc, char **argv) {
    const char *effect = "none", *infile = NULL, *rawfile = NULL, *gen = NULL, *outfile = NULL;
    const char *raw_fmt = "f32", *raw_layout = "interleaved";
    unsigned raw_ch = 2, rate = 0, channels = 0, block = 512;
    double duration = -1.0, tail = 0.0;
    int fmt = CFX_WAV_F32, inplace = 0, do_hash = 0, quiet = 0, mute = -1;
    unsigned long seed = 1;
    struct evlist L = {NULL, 0, 0};
    struct { int id; float v; } sets[64];
    unsigned nsets = 0;
    const char *autos[16]; unsigned nautos = 0;
    double resets[256]; unsigned nresets = 0;
    struct { double t; unsigned rate; } rsw[64]; unsigned nrsw = 0;

    for (int i = 1; i < argc; ++i) {
        const char *a = argv[i];
#define NEXT (i + 1 < argc ? argv[++i] : (die("missing value for", a), (char *)NULL))
        if (!strcmp(a, "--effect")) effect = NEXT;
        else if (!strcmp(a, "--in")) infile = NEXT;
        else if (!strcmp(a, "--raw")) rawfile = NEXT;
        else if (!strcmp(a, "--raw-format")) raw_fmt = NEXT;
        else if (!strcmp(a, "--raw-layout")) raw_layout = NEXT;
        else if (!strcmp(a, "--raw-channels")) raw_ch = (unsigned)atoi(NEXT);
        else if (!strcmp(a, "--gen")) gen = NEXT;
        else if (!strcmp(a, "--seed")) seed = strtoul(NEXT, NULL, 10);
        else if (!strcmp(a, "--mute-ch")) mute = atoi(NEXT);
        else if (!strcmp(a, "--rate")) rate = (unsigned)atoi(NEXT);
        else if (!strcmp(a, "--channels")) channels = (unsigned)atoi(NEXT);
        else if (!strcmp(a, "--block")) block = (unsigned)atoi(NEXT);
        else if (!strcmp(a, "--duration")) duration = atof(NEXT);
        else if (!strcmp(a, "--tail")) tail = atof(NEXT);
        else if (!strcmp(a, "--inplace")) inplace = 1;
        else if (!strcmp(a, "--out")) outfile = NEXT;
        else if (!strcmp(a, "--format")) {
            const char *f = NEXT;
            if (!strcmp(f, "pcm16")) fmt = CFX_WAV_PCM16; else if (!strcmp(f, "pcm24")) fmt = CFX_WAV_PCM24; else if (!strcmp(f, "float32")) fmt = CFX_WAV_F32; else die("bad --format", f);
        } else if (!strcmp(a, "--hash")) do_hash = 1;
        else if (!strcmp(a, "--quiet")) quiet = 1;
        else if (!strcmp(a, "--set")) {
            char *s = strdup(NEXT), *eq = strchr(s, '=');
            if (!eq || nsets >= 64) die("bad --set (NAME=VALUE)", s);
            *eq = 0;
            int id = param_id(s);
            if (id < 0) die("unknown parameter", s);
            float v;
            if (parse_val(eq + 1, &v) != 0) die("bad value", eq + 1);
            sets[nsets].id = id; sets[nsets].v = v; ++nsets;
            free(s);
        } else if (!strcmp(a, "--auto")) { if (nautos >= 16) die("too many --auto", NULL); autos[nautos++] = NEXT; }
        else if (!strcmp(a, "--reset-at")) { if (nresets >= 256) die("too many --reset-at", NULL); resets[nresets++] = atof(NEXT); }
        else if (!strcmp(a, "--rate-switch")) {
            char *s = strdup(NEXT), *c = strchr(s, ':');
            if (!c || nrsw >= 64) die("bad --rate-switch (SEC:RATE)", s);
            *c = 0;
            rsw[nrsw].t = atof(s); rsw[nrsw].rate = (unsigned)atoi(c + 1); ++nrsw;
            free(s);
        } else if (!strcmp(a, "--list")) {
            for (int e = 0; e < CFX_EFFECT_COUNT; ++e) printf("%s\n", cfx_effect_name(e));
            printf("none\n_test\n");
            return 0;
        } else if (!strcmp(a, "--help") || !strcmp(a, "-h")) {
            printf("usage: cfx_render --effect NAME (--in WAV | --raw FILE | --gen SPEC) [--rate R] [--channels N] [--block N] [--duration S]\n"
                   "  [--tail S] [--set name=v]... [--auto \"color:0@0,1@5\"]... [--reset-at S]... [--rate-switch S:R]... [--inplace]\n"
                   "  [--out FILE --format pcm16|pcm24|float32] [--hash] [--list]   (full help: top of cfx_render.c)\n");
            return 0;
        } else die("unknown option", a);
#undef NEXT
    }
    if (block < 1u || block > 65536u) die("--block must be 1..65536", NULL);
    if ((infile != NULL) + (rawfile != NULL) + (gen != NULL) != 1) die("give exactly one of --in, --raw, --gen", NULL);

    /* ---- processor ---- */
    struct cfx_processor *p = NULL;
    if (!strcmp(effect, "_test")) p = cfx_h_test_create(&slot, sizeof slot);
    else if (strcmp(effect, "none")) {
        int id = cfx_effect_from_name(effect);
        if (id < 0) die("unknown effect (--list)", effect);
        p = cfx_create(id, &slot, sizeof slot);
        if (!p) die("cannot create effect", effect);
    }

    /* ---- input ---- */
    size_t nin = 0;
    struct cfx_wav w;
    memset(&w, 0, sizeof w);
    char err[256] = "";
    unsigned in_ch = 2;
    float *src[8] = {NULL};
    if (infile) {
        if (cfx_wav_read(infile, &w, err, sizeof err) != 0) die(err, NULL);
        if (!rate) rate = w.rate;
        else if (rate != w.rate) fprintf(stderr, "cfx_render: warning: file rate %u treated as %u Hz (no resampling)\n", w.rate, rate);
        in_ch = w.channels; nin = w.frames;
        for (unsigned c = 0; c < in_ch && c < 8; ++c) src[c] = w.ch[c];
        if (in_ch > 2) in_ch = 2;
    } else if (rawfile) {
        if (!rate) rate = 48000;
        FILE *f = fopen(rawfile, "rb");
        if (!f) die("cannot open", rawfile);
        fseek(f, 0, SEEK_END); long sz = ftell(f); fseek(f, 0, SEEK_SET);
        int s16 = !strcmp(raw_fmt, "s16");
        if (!s16 && strcmp(raw_fmt, "f32")) die("--raw-format must be f32 or s16", NULL);
        if (raw_ch < 1 || raw_ch > 2) die("--raw-channels must be 1 or 2", NULL);
        size_t bps = s16 ? 2 : 4;
        nin = (size_t)sz / (bps * raw_ch);
        unsigned char *b = (unsigned char *)malloc((size_t)sz + 1);
        if (!b || fread(b, 1, (size_t)sz, f) != (size_t)sz) die("raw read error", rawfile);
        fclose(f);
        in_ch = raw_ch;
        int planar = !strcmp(raw_layout, "planar");
        for (unsigned c = 0; c < in_ch; ++c) {
            w.ch[c] = (float *)calloc(nin ? nin : 1, sizeof(float));
            src[c] = w.ch[c];
            for (size_t k = 0; k < nin; ++k) {
                const unsigned char *q = b + (planar ? ((size_t)c * nin + k) : (k * in_ch + c)) * bps;
                if (s16) src[c][k] = (float)(int16_t)(q[0] | (q[1] << 8)) * (1.0f / 32768.0f);
                else { uint32_t u = cfx_wav_u32(q); memcpy(&src[c][k], &u, 4); }
            }
        }
        free(b);
    } else {
        if (!rate) rate = 48000;
    }
    if (rate < 8000 || rate > 384000) die("rate out of range", NULL);
    if (!channels) channels = gen ? 2u : (in_ch > 1 ? 2u : 1u);
    if (channels < 1 || channels > 2) die("--channels must be 1 or 2", NULL);
    size_t want = duration >= 0.0 ? (size_t)(duration * (double)rate + 0.5) : (gen ? (size_t)(8.0 * (double)rate + 0.5) : nin);
    size_t ntail = (size_t)(tail * (double)rate + 0.5), total = want + ntail;
    if (total == 0) die("nothing to render (zero length)", NULL);
    float *ibuf = (float *)calloc(total * channels, sizeof(float)), *obuf = (float *)calloc(total * channels, sizeof(float));
    if (!ibuf || !obuf) die("out of memory", NULL);
    float *ip_[2] = {ibuf, ibuf + total}, *op_[2] = {obuf, obuf + total};
    if (gen) {
        if (cfx_gen_make(gen, ip_, channels, want, rate, (uint32_t)seed, err, sizeof err) != 0) die(err, NULL);
    } else {
        size_t cp = nin < want ? nin : want;
        for (size_t i = 0; i < cp; ++i) {
            if (channels == 1) ip_[0][i] = in_ch == 1 ? src[0][i] : 0.5f * (src[0][i] + src[1][i]);
            else { ip_[0][i] = src[0][i]; ip_[1][i] = in_ch == 1 ? src[0][i] : src[1][i]; }
        }
        cfx_wav_free(&w);
    }
    if (mute >= 0 && (unsigned)mute < channels) memset(ip_[mute], 0, total * sizeof(float));

    /* ---- events ---- */
    for (unsigned k = 0; k < nautos; ++k) parse_auto(autos[k], &L, rate);
    for (unsigned k = 0; k < nresets; ++k) ev_add(&L, at_sample(resets[k], rate), EV_RESET, 0, 0.0f, 0);
    for (unsigned k = 0; k < nrsw; ++k) ev_add(&L, at_sample(rsw[k].t, rate), EV_RATE, 0, 0.0f, rsw[k].rate);
    if (L.n) qsort(L.e, L.n, sizeof(struct ev), ev_cmp);

    if (p) {
        if (cfx_prepare(p, rate, block, channels) != 0) die("cfx_prepare failed (rate or channel count unsupported)", NULL);
        for (unsigned k = 0; k < nsets; ++k) cfx_set_parameter(p, sets[k].id, sets[k].v);
    }

    /* ---- render ---- */
    if (inplace) memcpy(obuf, ibuf, total * channels * sizeof(float));
    size_t pos = 0, e = 0;
    while (pos < total) {
        while (e < L.n && L.e[e].at <= pos) {
            struct ev *v = &L.e[e++];
            if (!p) continue;
            if (v->kind == EV_PARAM) cfx_set_parameter(p, v->id, v->v);
            else if (v->kind == EV_RESET) cfx_reset(p);
            else if (cfx_prepare(p, v->rate, block, channels) != 0) { fprintf(stderr, "cfx_render: rate switch to %u failed\n", v->rate); return 1; }
        }
        size_t end = pos + block;
        if (end > total) end = total;
        if (e < L.n && L.e[e].at < end) end = (size_t)L.e[e].at;
        const float *ip[2] = {NULL, NULL};
        float *op[2] = {NULL, NULL};
        for (unsigned c = 0; c < channels; ++c) {
            op[c] = op_[c] + pos;
            ip[c] = inplace ? (const float *)op[c] : ip_[c] + pos;
        }
        if (p) cfx_process(p, ip, op, (unsigned)(end - pos));
        else if (!inplace) for (unsigned c = 0; c < channels; ++c) memcpy(op[c], ip[c], (end - pos) * sizeof(float));
        pos = end;
    }

    /* ---- output ---- */
    if (outfile && cfx_wav_write(outfile, rate, channels, total, (const float *const *)op_, fmt) != 0) die("cannot write", outfile);
    double sum = 0.0, pk = 0.0;
    unsigned bad = 0;
    for (unsigned c = 0; c < channels; ++c)
        for (size_t i = 0; i < total; ++i) {
            double v = (double)op_[c][i];
            if (!(v == v) || v > 1e30 || v < -1e30) { ++bad; continue; }
            sum += v * v;
            if (fabs(v) > pk) pk = fabs(v);
        }
    if (!quiet)
        fprintf(stderr, "cfx_render: %s %zu frames (%zu tail) %u ch %u Hz block %u events %zu: rms %.2f dBFS peak %.2f dBFS%s\n", effect, total, ntail,
                channels, rate, block, L.n, sum > 0 ? 10.0 * log10(sum / (double)(total * channels)) : -999.0, pk > 0 ? 20.0 * log10(pk) : -999.0,
                bad ? " NON-FINITE SAMPLES" : "");
    if (do_hash) printf("hash=%016llx frames=%zu channels=%u rate=%u\n", (unsigned long long)fnv_planar(op_, channels, total), total, channels, rate);
    free(ibuf); free(obuf); free(L.e);
    return bad ? 3 : 0;
}
