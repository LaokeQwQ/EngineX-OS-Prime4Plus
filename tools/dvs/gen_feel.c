/*
 * EngineX OS — writes the 31 s turntable session of tc_synth.h as a WAV, and the record position behind it (#333).
 *
 *   gcc -std=c11 -O2 -Ithird_party/xwax tools/dvs/gen_feel.c third_party/xwax/[a-z]*.c -lm -o gen_feel
 *   ./gen_feel PROFILE out.wav out.pos        # out.pos: float64 seconds of record, one per frame
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#include "../dvs/tc_synth.h"

#include <stdio.h>

int main(int argc, char **argv) {
    struct tc_synth s;
    if (argc != 4 || !tc_synth_open(&s, argv[1], 90.0)) {
        fprintf(stderr, "usage: gen_feel PROFILE out.wav out.pos\n");
        return 2;
    }
    const unsigned sr = 44100u;
    size_t n = (size_t)(TC_FEEL_SECONDS * sr);
    struct tc_turntable t = {.level = 6500.0, .gain_r = 0.9, .azimuth_cyc = 3.0 / 360.0, .noise = 25.0, .rumble = 100.0, .hum = 8.0, .rng = 7u};
    int16_t *pcm = malloc(n * 4u);
    double *pos = malloc(n * sizeof *pos), at = 30.0; /* the needle starts 30 s into the record */
    if (!pcm || !pos) return 3;
    for (size_t i = 0; i < n; i++) {
        double time_s = (double)i / sr, v = tc_feel_speed(time_s);
        pos[i] = at;
        tc_turntable_sample(&s, &t, at * s.def->resolution, v, time_s, pcm + i * 2u);
        at += v / sr;
    }
    FILE *fp = fopen(argv[2], "wb");
    uint32_t data = (uint32_t)(n * 4u), riff = 36u + data, fmt = 16u, rate = sr, bytes = sr * 4u;
    uint16_t tag = 1u, ch = 2u, ba = 4u, bps = 16u;
    if (!fp) return 4;
    fwrite("RIFF", 1, 4, fp); fwrite(&riff, 4, 1, fp); fwrite("WAVEfmt ", 1, 8, fp); fwrite(&fmt, 4, 1, fp);
    fwrite(&tag, 2, 1, fp); fwrite(&ch, 2, 1, fp); fwrite(&rate, 4, 1, fp); fwrite(&bytes, 4, 1, fp);
    fwrite(&ba, 2, 1, fp); fwrite(&bps, 2, 1, fp); fwrite("data", 1, 4, fp); fwrite(&data, 4, 1, fp);
    fwrite(pcm, 4, n, fp);
    if (fclose(fp)) return 4;
    fp = fopen(argv[3], "wb");
    if (!fp || fwrite(pos, sizeof *pos, n, fp) != n || fclose(fp)) return 5;
    tc_synth_close(&s);
    free(pcm); free(pos);
    return 0;
}
