/* src-lab (#464): offline converter used by measure.py.
 *
 * Reads raw interleaved stereo float32 (native endian) from stdin, writes the
 * converted stream to stdout, and with --flush also pushes the filter tail
 * out. --info prints the converter's parameters as one JSON line on stderr.
 *
 *   src_cli --in 44100 --out 48000 --kind sinc --taps 64 [--cutoff 0.97]
 *           [--beta 9] [--gain-db -6] [--chunk 225] [--flush] [--info]
 */
#define _POSIX_C_SOURCE 200809L
#include "src_lab.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static int parse_kind(const char *s, enum srcl_kind *k)
{
    if (!strcmp(s, "cubic")) *k = SRCL_CUBIC;
    else if (!strcmp(s, "sinc")) *k = SRCL_SINC;
    else if (!strcmp(s, "sinc-minphase") || !strcmp(s, "minphase")) *k = SRCL_SINC_MINPHASE;
    else return -1;
    return 0;
}

static int usage(void)
{
    fprintf(stderr, "usage: src_cli --in RATE --out RATE --kind cubic|sinc|sinc-minphase "
                    "[--taps N] [--cutoff F] [--beta B] [--gain-db G] [--chunk FRAMES] "
                    "[--flush] [--info] [--scalar]\n");
    return 2;
}

int main(int argc, char **argv)
{
    struct srcl_config cfg = {0};
    size_t chunk = 4096;
    int flush = 0, info = 0, have_kind = 0;
    for (int i = 1; i < argc; i++) {
        const char *a = argv[i], *v = i + 1 < argc ? argv[i + 1] : NULL;
        if (!strcmp(a, "--flush")) flush = 1;
        else if (!strcmp(a, "--info")) info = 1;
        else if (!strcmp(a, "--scalar")) cfg.force_scalar = 1;
        else if (!v) return usage();
        else if (!strcmp(a, "--in")) { cfg.in_rate = (unsigned)strtoul(v, NULL, 10); i++; }
        else if (!strcmp(a, "--out")) { cfg.out_rate = (unsigned)strtoul(v, NULL, 10); i++; }
        else if (!strcmp(a, "--kind")) { if (parse_kind(v, &cfg.kind)) return usage(); have_kind = 1; i++; }
        else if (!strcmp(a, "--taps")) { cfg.taps = (unsigned)strtoul(v, NULL, 10); i++; }
        else if (!strcmp(a, "--cutoff")) { cfg.cutoff = strtod(v, NULL); i++; }
        else if (!strcmp(a, "--beta")) { cfg.kaiser_beta = strtod(v, NULL); i++; }
        else if (!strcmp(a, "--gain-db")) { cfg.gain_db = strtod(v, NULL); i++; }
        else if (!strcmp(a, "--chunk")) { chunk = strtoul(v, NULL, 10); i++; }
        else return usage();
    }
    if (!have_kind || chunk == 0)
        return usage();

    struct srcl s;
    int rc = srcl_init(&s, &cfg);
    if (rc) {
        fprintf(stderr, "src_cli: bad config or out of memory (%d)\n", rc);
        return 2;
    }
    if (info) {
        srcl_config_normalise(&cfg);
        fprintf(stderr, "{\"kind\":\"%s\",\"in\":%u,\"out\":%u,\"L\":%u,\"M\":%u,\"taps_per_phase\":%u,"
                        "\"cutoff\":%.4f,\"beta\":%.3f,\"gain_db\":%.2f,\"latency_in_frames\":%.6f,"
                        "\"latency_ms\":%.6f,\"table_bytes\":%zu,\"state_bytes\":%zu,\"neon\":%d}\n",
                srcl_kind_name(cfg.kind), cfg.in_rate, cfg.out_rate, s.L, s.M, s.N, cfg.cutoff,
                cfg.kaiser_beta, cfg.gain_db, s.latency_in_frames,
                1000.0 * s.latency_in_frames / cfg.in_rate, s.table_bytes, s.state_bytes, s.use_neon);
    }

    float *in = malloc(chunk * 2 * sizeof *in);
    size_t out_cap = srcl_out_frames_max(&s, chunk);
    float *out = malloc(out_cap * 2 * sizeof *out);
    if (!in || !out)
        return 2;
    size_t got;
    int tail = 0;
    for (;;) {
        got = fread(in, 2 * sizeof(float), chunk, stdin);
        if (got == 0) {
            if (!flush || tail)
                break;
            /* One extra pass of silence long enough to clear the filter. */
            unsigned z = srcl_flush_frames(&s);
            free(in);
            in = calloc((size_t)z * 2, sizeof *in);
            free(out);
            out_cap = srcl_out_frames_max(&s, z);
            out = malloc(out_cap * 2 * sizeof *out);
            if (!in || !out)
                return 2;
            got = z;
            tail = 1;
        }
        size_t used = 0;
        size_t n = srcl_process(&s, in, got, out, out_cap, &used);
        if (used != got) {
            fprintf(stderr, "src_cli: converter left input unconsumed\n");
            return 1;
        }
        if (fwrite(out, 2 * sizeof(float), n, stdout) != n)
            return 1;
        if (tail)
            break;
    }
    free(in);
    free(out);
    srcl_free(&s);
    return 0;
}
