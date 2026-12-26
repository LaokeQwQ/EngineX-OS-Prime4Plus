/*
 * EngineX OS — a timecode record under a hand: writes what a turntable's needle gives for any movement of the record (#333).
 * Used by tools/az01-packer/clip-recorder.sh.
 *
 *   gcc -std=c11 -O2 -Ithird_party/xwax tools/dvs/gen_record.c third_party/xwax/[a-z]*.c -lm -o gen_record
 *   ./gen_record PROFILE START moves.f32 out.wav [HZ,GROOVES,AIR,SEED]
 *
 * moves.f32: float32 little-endian, 44100 a second: the speed of the record (1 = as it was cut, below 0 = backwards), or NaN while the
 * needle is up. The needle is put down START seconds into the record, of which the first ten minutes are there. The last argument is a real needle in a fast
 * spin (tc_hops): it hops from that tone on, over so many grooves a second, and what is heard meanwhile is the arm (0), hiss (1) or nothing (2).
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#include "tc_synth.h"

#include <stdio.h>

int main(int argc, char **argv) {
    struct tc_synth s;
    struct tc_hops hops = {0};
    if (argc == 6) {
        double hz, grooves;
        unsigned air, seed;
        if (sscanf(argv[5], "%lf,%lf,%u,%u", &hz, &grooves, &air, &seed) != 4 || air >= TC_AIRS || !seed) return 2;
        hops = (struct tc_hops){.hz = hz, .grooves = grooves, .air = (enum tc_air)air, .rng = seed};
    }
    if (argc < 5 || argc > 6 || !tc_synth_open(&s, argv[1], 600.0)) {
        fprintf(stderr, "usage: gen_record PROFILE START moves.f32 out.wav [HZ,GROOVES,AIR,SEED]\n");
        return 2;
    }
    const unsigned sr = 44100u;
    struct tc_turntable t = {.level = 6500.0, .gain_r = 0.9, .azimuth_cyc = 3.0 / 360.0, .noise = 25.0, .rumble = 100.0, .hum = 8.0, .rng = 7u, .input_hz = sr};
    FILE *in = fopen(argv[3], "rb"), *fp = fopen(argv[4], "wb");
    if (!in || !fp || fseek(in, 0, SEEK_END)) return 3;
    const uint32_t n = (uint32_t)(ftell(in) / 4);
    rewind(in);
    uint32_t data = n * 4u, riff = 36u + data, fmt = 16u, rate = sr, bytes = sr * 4u;
    uint16_t tag = 1u, ch = 2u, ba = 4u, bps = 16u;
    fwrite("RIFF", 1, 4, fp); fwrite(&riff, 4, 1, fp); fwrite("WAVEfmt ", 1, 8, fp); fwrite(&fmt, 4, 1, fp);
    fwrite(&tag, 2, 1, fp); fwrite(&ch, 2, 1, fp); fwrite(&rate, 4, 1, fp); fwrite(&bytes, 4, 1, fp);
    fwrite(&ba, 2, 1, fp); fwrite(&bps, 2, 1, fp); fwrite("data", 1, 4, fp); fwrite(&data, 4, 1, fp);
    double at = atof(argv[2]);
    uint32_t down = 0u; /* frames since the needle touched the record */
    for (uint32_t i = 0; i < n; i++) {
        float v;
        int16_t f[2];
        if (fread(&v, 4, 1, in) != 1) return 4;
        const double time_s = (double)i / sr;
        if (isnan(v)) {
            for (int c = 0; c < 2; c++) f[c] = (int16_t)lrint(2.0 * tc_synth_noise(&t.rng));
            down = 0u;
        } else {
            double arm[2] = {0.0, 0.0};
            const double level = t.level;
            t.level *= tc_hops_sample(&hops, v * s.def->resolution, sr, level, arm);
            tc_turntable_sample(&s, &t, (at + hops.out) * s.def->resolution, v, time_s, f);
            t.level = level;
            for (int c = 0; c < 2; c++) f[c] = (int16_t)fmax(-32768.0, fmin(32767.0, f[c] + arm[c]));
            if (down < 900u) { /* the needle settles in the groove: 20 ms */
                const double g = down / 900.0, thump = 5000.0 * (1.0 - g) * sin(2.0 * M_PI * 60.0 * down / sr);
                for (int c = 0; c < 2; c++) f[c] = (int16_t)lrint(f[c] * g + thump);
                down++;
            }
            at += v / sr;
            if (at < 0.0) at = 0.0;
        }
        fwrite(f, 2, 2, fp);
    }
    if (hops.hz > 0.0) printf("%.1f\n", hops.out / 1.8); /* so many grooves further in than it began */
    tc_synth_close(&s);
    return fclose(fp) || fclose(in) ? 5 : 0;
}
