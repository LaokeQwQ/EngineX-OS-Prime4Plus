/* The numbers of tools/ui-mod/song_reader.h (#464) beside Engine's own curve and beside the fixed converters of this lab.
 *   gcc -std=gnu11 -O2 -Itools/src-lab -Itools/ui-mod tools/src-lab/song_reader_report.c tools/src-lab/src_lab.c -lm -o report
 *   ./report sound      treble, mirror images, what folds back, two tones, noise
 *   ./report time [x]   one block of four decks, times x (a unit is about 3.2 times slower than the ARM build host)
 * Levels are in dB of the tone that goes in. "dirt" is the strongest thing below 20 kHz that is not the tone, "above" the same over 20 kHz. */
#define _GNU_SOURCE
#include <assert.h>
#include <complex.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#include "song_reader.h"
#include "src_lab.h"

enum { SONG = 1 << 18, LOOK = 1 << 15, WAYS = 4 };
static const char *const names[WAYS] = {"Engine", "Clean 32", "Clean 64", "src-lab 64"};
static float *song[SR_CHANNELS];
static struct sr_tables *tables[WAYS];

static int fetch(void *from, int64_t at, uint32_t n, uint32_t channels, float *const to[])
{
    (void)from;
    for (uint32_t c = 0; c < channels; c++) memcpy(to[c], song[c] + (at & (SONG / 2 - 1)), n * sizeof(float));
    return 1;
}
static __attribute__((noinline)) void engine(double at, uint32_t channels, float *out)
{
    const int64_t p = (int64_t)at;
    const float t = (float)(at - (double)p), u = t + 1.f;
    for (uint32_t k = 0; k < channels; k++) {
        const float *f = song[k] + (p & (SONG / 2 - 1)), a = f[-1], b = f[0], c = f[1], d = f[2];
        const float x = (b + d) * 0.5f - c, y = (a + c) * 0.5f - b;
        out[k] = t * (b + t * t * x + t * ((c - b) - x)) + (1.f - t) * (a + y * u * u + ((b - a) - y) * u);
    }
}

static void fft(double complex *x, size_t n)
{
    for (size_t i = 1, j = 0; i < n; i++) {
        size_t bit = n >> 1;
        for (; j & bit; bit >>= 1) j ^= bit;
        j ^= bit;
        if (i < j) { double complex t = x[i]; x[i] = x[j]; x[j] = t; }
    }
    for (size_t len = 2; len <= n; len <<= 1)
        for (size_t k = 0; k < len / 2; k++) {
            const double complex w = cexp(-2 * I * M_PI * (double)k / (double)len);
            for (size_t i = k; i < n; i += len) {
                const double complex a = x[i], b = x[i + len / 2] * w;
                x[i] = a + b;
                x[i + len / 2] = a - b;
            }
        }
}
static double look[LOOK / 2 + 1], w[LOOK], sum; /* levels per bin; the window's side lobes lie under -170 dB */
static const float *looked;
static void spectrum(const float *y)
{
    static double complex x[LOOK];
    looked = y;
    for (unsigned i = 0; !w[LOOK / 2] && i < LOOK; i++) {
        const unsigned at = (i + LOOK / 2 + 1) % LOOK;
        const double p = 2 * M_PI * at / LOOK;
        w[at] = 0.27105140069342 - 0.43329793923448 * cos(p) + 0.21812299954311 * cos(2 * p) - 0.06592544638803 * cos(3 * p) +
                0.01081174209837 * cos(4 * p) - 0.00077658482522 * cos(5 * p) + 0.00001388721735 * cos(6 * p);
        sum += w[at];
    }
    for (unsigned i = 0; i < LOOK; i++) x[i] = y[i] * w[i];
    fft(x, LOOK);
    for (unsigned i = 0; i <= LOOK / 2; i++) look[i] = 2 * cabs(x[i]) / sum;
}
static double db(double v) { return 20 * log10(v + 1e-9); }

static void play(unsigned way, double step, double unit, float *y)
{
    static struct sr_reader r;
    memset(&r, 0, sizeof r);
    if (way == 3) { /* only for one step: 44.1 kHz in, 48 kHz out */
        struct srcl s;
        struct srcl_config c = {.in_rate = 44100, .out_rate = 48000, .kind = SRCL_SINC, .taps = 64};
        assert(!srcl_init(&s, &c));
        static float in[2 * (LOOK + 4000)], out[2 * (LOOK + 8000)];
        for (unsigned i = 0; i < LOOK + 4000; i++) in[2 * i] = song[0][i + 5000], in[2 * i + 1] = song[1][i + 5000];
        size_t used, n = srcl_process(&s, in, LOOK + 4000, out, LOOK + 8000, &used);
        assert(n > LOOK + 500);
        for (unsigned i = 0; i < LOOK; i++) y[i] = out[2 * (i + 500)];
        srcl_free(&s);
        return;
    }
    (void)unit;
    for (int i = -100; i < LOOK; i++) {
        float out[2];
        const double at = 9000.137 + i * step;
        if (way) assert(sr_frame(&r, tables[way], at, 2, fetch, NULL, out));
        else engine(at, 2, out);
        if (i >= 0) y[i] = out[0];
    }
}
static void put_tones(double f, double g)
{
    for (unsigned c = 0; c < 2; c++) for (unsigned i = 0; i < SONG; i++) song[c][i] = (float)((g ? 0.25 : 0.5) * (sin(2 * M_PI * f * i) + (g ? sin(2 * M_PI * g * i + 1) : 0)));
}
/* The strongest bin outside of the tones, below and above 20 kHz. */
static void dirt(double unit, double f, double g, double *low, double *high)
{
    *low = *high = 0;
    for (unsigned i = 20; i <= LOOK / 2; i++) {
        const double hz = i * unit / LOOK;
        if (fabs(hz - f) < 14 * unit / LOOK || (g && fabs(hz - g) < 14 * unit / LOOK)) continue;
        double *to = hz < 20000 ? low : high;
        if (look[i] > *to) *to = look[i];
    }
}
static double tone(double unit, double f)
{
    double complex v = 0;
    for (unsigned i = 0; i < LOOK; i++) v += looked[i] * w[i] * cexp(-2 * I * M_PI * f / unit * i);
    return 2 * cabs(v) / sum;
}

static void sound(void)
{
    static const struct { double rate, unit; const char *what; } on[] = {{44100, 48000, "44.1 kHz song on a player (48 kHz)"}, {44100, 44100, "44.1 kHz song on an all-in-one (44.1 kHz)"},
        {48000, 44100, "48 kHz song on an all-in-one (44.1 kHz)"}, {96000, 44100, "96 kHz song on an all-in-one (44.1 kHz)"}};
    static const double tempo[] = {0, 2, -2, 6, -6, 50, -50}, hz[] = {1000, 10000, 15000, 18000, 19000, 20000};
    static float y[LOOK];
    for (unsigned o = 0; o < 4; o++)
        for (unsigned p = 0; p < (o < 2 ? 7 : 1); p++) {
            const double step = on[o].rate / on[o].unit * (1 + tempo[p] / 100);
            printf("\n%s, tempo %+g %%%s\n%-11s", on[o].what, tempo[p], o == 1 && !p ? ", the deck 0.137 of a frame beside the frames" : "", "");
            for (unsigned h = 0; h < 6; h++) printf("| %5.0f Hz: level  dirt above ", hz[h]);
            puts("");
            double out[WAYS][6][3];
            for (unsigned h = 0; h < 6; h++) {
                put_tones(hz[h] / on[o].rate, 0);
                const double f = hz[h] / on[o].rate * step, at = fabs(f - round(f)) * on[o].unit;
                for (unsigned w = 0; w < WAYS; w++) {
                    if (w == 3 && (o || p)) continue;
                    play(w, step, on[o].unit, y);
                    spectrum(y);
                    double low, high;
                    dirt(on[o].unit, f > 0.5 ? -1e6 : at, 0, &low, &high);
                    out[w][h][0] = f > 0.5 ? -999 : db(tone(on[o].unit, at) / 0.5);
                    out[w][h][1] = db(low / 0.5);
                    out[w][h][2] = db(high / 0.5);
                }
            }
            for (unsigned w = 0; w < WAYS; w++) {
                if (w == 3 && (o || p)) continue;
                printf("%-11s", names[w]);
                for (unsigned h = 0; h < 6; h++) {
                    if (out[w][h][0] < -900) printf("|        gone, %6.1f %6.1f ", out[w][h][1], out[w][h][2]);
                    else printf("|      %8.2f %6.1f %6.1f ", out[w][h][0], out[w][h][1], out[w][h][2]);
                }
                puts("");
            }
        }
    puts("\nTwo tones, 18 and 19 kHz, each at -12 dB: the strongest other thing below and above 20 kHz, dB of full level");
    for (unsigned o = 0; o < 2; o++)
        for (unsigned p = 0; p < 7; p++) {
            const double step = on[o].rate / on[o].unit * (1 + tempo[p] / 100), k = 1 + tempo[p] / 100;
            put_tones(18000 / on[o].rate, 19000 / on[o].rate);
            printf("%2.0f kHz %+4g %%:", on[o].unit / 1000, tempo[p]);
            for (unsigned w = 0; w < 3; w++) {
                double low, high;
                play(w, step, on[o].unit, y);
                spectrum(y);
                dirt(on[o].unit, 18000 * k, 19000 * k, &low, &high);
                printf("  %s %6.1f %6.1f", names[w], db(low), db(high));
            }
            puts("");
        }
    /* A song with its peaks cut at full level: how far the true curve goes over. */
    puts("\nA loud song (noise to 16 kHz, pushed into a hard limit at 1.0), highest sample that comes out");
    double a = 0, b = 0;
    srand(1);
    for (unsigned i = 0; i < SONG; i++) {
        const double n = 2.0 * rand() / RAND_MAX - 1;
        a += 0.6 * (n - a);
        b += 0.6 * (a - b);
        const double v = 4 * b;
        song[0][i] = song[1][i] = (float)(v > 1 ? 1 : v < -1 ? -1 : v);
    }
    for (unsigned w = 0; w < 3; w++) {
        double top = 0;
        play(w, 0.91875, 48000, y);
        for (unsigned i = 0; i < LOOK; i++) top = fmax(top, fabs(y[i]));
        printf("  %s %.2f (%+.1f dB)", names[w], top, 20 * log10(top));
    }
    puts("");
}

static double now(void)
{
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (double)t.tv_sec * 1e6 + (double)t.tv_nsec * 1e-3;
}
static void timing(double slower)
{
    static struct sr_reader r[4][2];
    static float out[1024][SR_CHANNELS];
    static const unsigned frames[] = {225, 450, 512};
    static const double steps[] = {0.91875, 1.06, 2.2, 7.5};
    for (unsigned c = 0; c < SR_CHANNELS; c++) for (unsigned i = 0; i < SONG; i++) song[c][i] = (float)(2.0 * rand() / RAND_MAX - 1);
    struct sr_tables *made = NULL;
    assert(!posix_memalign((void **)&made, 16, sr_tables_bytes(64)));
    double t0 = now();
    sr_tables_make(made, 64);
    printf("tables of 64: %.0f ms, %zu KB; of 32: %zu KB; a reader %zu KB\n", (now() - t0) * slower / 1000, sr_tables_bytes(64) >> 10, sr_tables_bytes(32) >> 10, sizeof r[0][0] >> 10);
    printf("One block of FOUR decks, microseconds times %g: average, longest of 200 blocks (each the least of 5 runs), share of the block's time at 48 kHz\n", slower);
    for (unsigned stems = 0; stems < 2; stems++)
        for (unsigned f = 0; f < 3; f++)
            for (unsigned s = 0; s < 4; s++) {
                printf("%s %u frames, speed %.2f:", stems ? "song + 4 parts" : "song          ", frames[f], steps[s]);
                for (unsigned w = 0; w < 3; w++) {
                    enum { BLOCKS = 200, RUNS = 5 };
                    static double best[BLOCKS];
                    for (unsigned b = 0; b < BLOCKS; b++) best[b] = 1e9;
                    for (unsigned run = 0; run < RUNS; run++) {
                        memset(r, 0, sizeof r);
                        for (int b = -4; b < BLOCKS; b++) {
                            const double t = now();
                            for (unsigned d = 0; d < 4; d++)
                                for (unsigned k = 0; k <= stems; k++) /* a deck with its parts: two channels of the song and eight of the parts */
                                    for (unsigned i = 0; i < frames[f]; i++) {
                                        const double at = 5000 + d * 9000.3 + ((b + 4) * (double)frames[f] + i) * steps[s];
                                        if (w) sr_frame(&r[d][k], tables[w], at, k ? 8 : 2, fetch, NULL, out[i]);
                                        else engine(at, k ? 8 : 2, out[i]);
                                    }
                            const double took = now() - t;
                            if (b >= 0 && took < best[b]) best[b] = took;
                        }
                    }
                    double most = 0, sum = 0;
                    for (unsigned b = 0; b < BLOCKS; b++) most = fmax(most, best[b]), sum += best[b];
                    printf("  %s %5.0f %5.0f %4.1f %%", names[w], sum / BLOCKS * slower, most * slower, 100 * most * slower / (frames[f] / 0.048));
                }
                puts("");
            }
}

int main(int argc, char **argv)
{
    setvbuf(stdout, NULL, _IOLBF, 0);
    for (unsigned c = 0; c < SR_CHANNELS; c++) assert((song[c] = (float *)calloc(SONG + 64, sizeof(float)) + 32));
    for (unsigned w = 1; w < 3; w++) {
        const unsigned taps = w == 1 ? 32 : 64;
        assert(!posix_memalign((void **)&tables[w], 16, sr_tables_bytes(taps)));
        sr_tables_make(tables[w], taps);
    }
    if (argc > 1 && !strcmp(argv[1], "time")) timing(argc > 2 ? atof(argv[2]) : 1);
    else sound();
    return 0;
}
