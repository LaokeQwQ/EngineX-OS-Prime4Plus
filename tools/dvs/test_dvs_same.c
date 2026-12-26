/* What the decoder says of a record, number for number: one line a record. The build line runs this twice, built plainly and with the options build.sh gives the 32-bit decks' service,
 * and compares: a cheaper program must say the same to the last bit (#506). Speeds that wander, a stop, backwards, a scratch, a needle that is lifted, dust; Auto and the record's own
 * setting; 44.1 and 48 kHz. stderr: how long a block took.
 *
 *   gcc -std=c11 -O2 -DNDEBUG -Ithird_party/xwax -Itools/dvs -Itools/ui-mod tools/dvs/test_dvs_same.c tools/dvs/dvs_decoder.c third_party/xwax/[a-z]*.c -lm -o t && ./t */
#define _GNU_SOURCE
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include "dvs_decoder.h"
#include "timecoder.h"
#include "tc_synth.h"

static uint64_t sum;
static void add(const void *p, size_t n) { for (const unsigned char *c = p; n--; c++) sum = (sum ^ *c) * UINT64_C(1099511628211); }
static void add_state(const dvs_state_t *s) {
    const unsigned char flags = (unsigned char)(s->active | s->signal_present << 1 | s->locked << 2 | s->swapped_lr << 3 | s->stopped << 4 | s->turned << 5 | s->curve << 6);
    const double v[] = {s->pitch, s->position_ms, s->signal_dbfs, s->needle_ms, s->needle_skip_ms, s->lead_ms, s->speed};
    add(&flags, 1); add(v, sizeof v); add(&s->needle_seq, 4); add(&s->carrier_hz, sizeof s->carrier_hz); add(s->profile, strlen(s->profile));
}
static double speed_at(double t) {
    if (t < 3) return 1.0 + 0.002 * sin(t * 3.5) + 0.0006 * sin(t * 40);
    if (t < 4) return 1.0 - (t - 3);          /* runs down */
    if (t < 4.5) return 0.0;
    if (t < 6) return -1.0;
    if (t < 7.5) return 3.0 * sin((t - 6) * 9); /* a scratch */
    return 1.08;
}
int main(void) {
    static const char *const records[] = {"serato_2a", "serato_cd", "traktor_a", "traktor_mk2_a", "pioneer_cd", "mixvibes_v2"};
    enum { BLOCK = 256 };
    double took = 0;
    unsigned blocks = 0, locked = 0;
    for (size_t r = 0; r < sizeof records / sizeof *records; r++)
        for (int how = 0; how < 3; how++) { /* Auto; the record's own setting; Auto at 48 kHz from a cartridge's level */
            const unsigned rate = how == 2 ? 48000 : 44100;
            struct tc_synth s;
            if (!tc_synth_open(&s, records[r], 40.0)) { printf("%s: no such record\n", records[r]); return 1; }
            struct dvs_decoder *d = dvs_decoder_create(rate, how == 1 ? DVS_MODE_EXACT : DVS_MODE_AUTO, how == 1 ? records[r] : NULL, how == 2, NULL);
            if (!d) return 1;
            uint32_t noise = 7;
            const double res = s.def->resolution;
            double cyc = 12.0 * res;
            sum = UINT64_C(14695981039346656037);
            for (unsigned b = 0; b < 9 * rate / BLOCK; b++) {
                int16_t pcm[BLOCK * 2];
                for (int i = 0; i < BLOCK; i++) {
                    const double t = (b * (double)BLOCK + i) / rate;
                    double L, R;
                    cyc += speed_at(t) * res / rate;
                    if (cyc < 1) cyc = 1;
                    tc_synth_sample(&s, cyc, &L, &R);
                    const double loud = t > 8.2 && t < 8.5 ? 0.0 : (how == 2 ? 0.05 : 0.4) * (b % 90 == 7 && i < 12 ? 2.2 : 1.0); /* lifted; a click of dust */
                    pcm[2 * i] = (int16_t)lrint(32767 * fmax(-1, fmin(1, L * loud + 0.002 * tc_synth_noise(&noise))));
                    pcm[2 * i + 1] = (int16_t)lrint(32767 * fmax(-1, fmin(1, R * loud + 0.002 * tc_synth_noise(&noise))));
                }
                dvs_state_t st;
                memset(&st, 0, sizeof st);
                struct timespec a, z;
                clock_gettime(CLOCK_MONOTONIC, &a);
                dvs_decoder_process(d, pcm, BLOCK, &st);
                clock_gettime(CLOCK_MONOTONIC, &z);
                took += (double)(z.tv_sec - a.tv_sec) * 1e6 + (double)(z.tv_nsec - a.tv_nsec) / 1e3;
                blocks++;
                locked += st.locked;
                add_state(&st);
            }
            printf("%s %s: %016llx\n", records[r], how == 0 ? "Auto" : how == 1 ? "chosen" : "Auto, 48 kHz, quiet", (unsigned long long)sum);
            dvs_decoder_destroy(d);
            tc_synth_close(&s);
        }
    printf("%u blocks, %u with a place\n", blocks, locked);
    fprintf(stderr, "a block takes %.1f us\n", took / blocks);
    return locked < blocks / 4;
}
