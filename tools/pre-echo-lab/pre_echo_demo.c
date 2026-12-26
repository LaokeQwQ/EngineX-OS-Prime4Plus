/* #465 lab: offline demonstrations of pre_echo.h. Not real-time code; not for the deck.
 *   gcc -std=c11 -O2 -Wall -Wextra -Werror tools/pre-echo-lab/pre_echo_demo.c -lm -o /tmp/pre_echo_demo
 *
 *   pre_echo_demo synth OUT.wav [--rate 48000] [--bpm 124]
 *       writes the demo material: a synthetic vocal phrase, drums and chord stabs
 *       (made here, so the repository carries no third-party audio)
 *   pre_echo_demo render IN.wav OUT.wav [options]
 *       plays IN through the effect the way a deck would: the file is the track, the
 *       future-audio provider serves it --horizon seconds ahead of the playhead
 *       --left pre|rr|off  --right echo|rdelay|off  --control -1..1  --bpm 124
 *       --beats 1  --feedback 0.5  --horizon 6  --block 128
 *       --scenario steady|performance   (performance: the knob, a cue jump, a scratch and
 *                                         a loop, logged to --events FILE as CSV;
 *                                         --dry-only 1 plays the same moves with the knob
 *                                         held at centre, which is exactly the dry signal)
 *   pre_echo_demo probe OUT.wav --left ... --right ... --control ... [--rate] [--bpm]
 *       plays one short plucked note at 3.0625 s (mid-chunk, so the reverse delay shows
 *       its reversal) and writes left = wet only, right = the dry note, for the plots
 *
 * Output WAVs are 32-bit float, stereo. */
#define _POSIX_C_SOURCE 200809L
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "pre_echo.h"
#include "px_track.h"

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

static struct px PX;

/* ---- WAV ------------------------------------------------------------------------ */

static unsigned rd16(const unsigned char *p) { return p[0] | p[1] << 8; }
static unsigned long rd32(const unsigned char *p) { return (unsigned long)p[0] | (unsigned long)p[1] << 8 | (unsigned long)p[2] << 16 | (unsigned long)p[3] << 24; }

static int wav_read(const char *path, float **l, float **r, int64_t *frames, float *rate)
{
    FILE *f = fopen(path, "rb");
    if (!f) return -1;
    fseek(f, 0, SEEK_END);
    long size = ftell(f);
    fseek(f, 0, SEEK_SET);
    unsigned char *buf = malloc((size_t)size);
    if (!buf || fread(buf, 1, (size_t)size, f) != (size_t)size) { fclose(f); free(buf); return -1; }
    fclose(f);
    if (size < 12 || memcmp(buf, "RIFF", 4) || memcmp(buf + 8, "WAVE", 4)) { free(buf); return -1; }
    unsigned fmt = 0, ch = 0, bits = 0;
    const unsigned char *data = 0;
    unsigned long dlen = 0;
    for (long p = 12; p <= size - 8;) {
        unsigned long len = rd32(buf + p + 4);
        if (len > (unsigned long)(size - p - 8)) { free(buf); return -1; }
        if (!memcmp(buf + p, "fmt ", 4) && len >= 16) {
            fmt = rd16(buf + p + 8);
            ch = rd16(buf + p + 10);
            *rate = (float)rd32(buf + p + 12);
            bits = rd16(buf + p + 22);
            if (fmt == 0xfffe && len >= 26) fmt = rd16(buf + p + 32);
        } else if (!memcmp(buf + p, "data", 4)) {
            data = buf + p + 8;
            dlen = len;
        }
        p += 8 + (long)len;
        if ((len & 1) && p < size) ++p;
    }
    if (!data || !ch || !px_rate_supported(*rate) || (fmt == 3 && bits != 32) || !(fmt == 1 || fmt == 3) || !(bits == 16 || bits == 24 || bits == 32)) { free(buf); return -1; }
    unsigned step = ch * bits / 8;
    *frames = (int64_t)(dlen / step);
    *l = malloc((size_t)*frames * sizeof(float));
    *r = malloc((size_t)*frames * sizeof(float));
    if (!*l || !*r) { free(buf); free(*l); free(*r); return -1; }
    for (int64_t i = 0; i < *frames; i++)
        for (unsigned c = 0; c < 2; c++) {
            const unsigned char *s = data + i * step + (c < ch ? c : 0) * (bits / 8);
            float v;
            if (fmt == 3) { uint32_t u = (uint32_t)rd32(s); memcpy(&v, &u, 4); }
            else if (bits == 16) v = (float)(int16_t)rd16(s) / 32768.0f;
            else if (bits == 24) v = (float)((int32_t)((uint32_t)rd16(s) << 8 | (uint32_t)s[2] << 24) >> 8) / 8388608.0f;
            else v = (float)(int32_t)rd32(s) / 2147483648.0f;
            (c ? *r : *l)[i] = v;
        }
    free(buf);
    return 0;
}

static void put16(FILE *f, unsigned v) { fputc(v & 255, f); fputc(v >> 8 & 255, f); }
static void put32(FILE *f, unsigned long v) { put16(f, v & 0xffff); put16(f, v >> 16 & 0xffff); }

static int wav_write(const char *path, const float *l, const float *r, int64_t n, float rate)
{
    FILE *f = fopen(path, "wb");
    if (!f) return -1;
    unsigned long bytes = (unsigned long)n * 8;
    fwrite("RIFF", 1, 4, f); put32(f, 36 + bytes); fwrite("WAVE", 1, 4, f);
    fwrite("fmt ", 1, 4, f); put32(f, 16); put16(f, 3); put16(f, 2); put32(f, (unsigned long)rate);
    put32(f, (unsigned long)rate * 8); put16(f, 8); put16(f, 32);
    fwrite("data", 1, 4, f); put32(f, bytes);
    for (int64_t i = 0; i < n; i++) { fwrite(&l[i], 4, 1, f); fwrite(&r[i], 4, 1, f); }
    return fclose(f);
}

/* ---- demo material --------------------------------------------------------------- */

static unsigned rng = 12345;
static float white(void) { rng = rng * 1664525u + 1013904223u; return (float)(rng >> 8) / 8388608.0f - 1.0f; }

/* A sung vowel: additive harmonics weighted by three formant peaks, gliding and with
 * vibrato. vowel 0 is "ah", 1 is "oo"; the phrase moves from one to the other. */
static void voice(float *l, float *r, int64_t n, float fs, double at, double len, double f0, double gain)
{
    static const double fa[2][3] = {{730, 1090, 2440}, {300, 870, 2240}};
    double ph = 0;
    int64_t a = (int64_t)(at * fs), m = (int64_t)(len * fs);
    for (int64_t i = 0; i < m && a + i < n; i++) {
        double t = (double)i / fs, u = t / len;
        double env = fmin(1.0, t / 0.03) * fmin(1.0, (len - t) / 0.12);
        double f = f0 * (1.0 + 0.06 * fmin(1.0, t / 0.08)) * (1.0 + 0.012 * sin(2 * M_PI * 5.5 * t) * fmin(1.0, t / 0.2));
        ph += 2 * M_PI * f / fs;
        double s = 0;
        for (int h = 1; h * f < 5000.0; h++) {
            double hf = h * f, w = 0;
            for (int k = 0; k < 3; k++) {
                double fk = fa[0][k] + (fa[1][k] - fa[0][k]) * u, bw = 70.0 + 30.0 * k;
                w += (k == 0 ? 1.0 : k == 1 ? 0.7 : 0.35) / (1.0 + (hf - fk) * (hf - fk) / (bw * bw));
            }
            s += w * sin(h * ph) / h;
        }
        l[a + i] += (float)(gain * env * s);
        r[a + i] += (float)(gain * env * s);
    }
}

static void kick(float *l, float *r, int64_t n, float fs, double at)
{
    double ph = 0;
    int64_t a = (int64_t)(at * fs);
    for (int64_t i = 0; i < (int64_t)(0.4 * fs) && a + i < n; i++) {
        double t = (double)i / fs, f = 45.0 + 110.0 * exp(-t / 0.03);
        ph += 2 * M_PI * f / fs;
        float v = (float)(0.9 * sin(ph) * exp(-t / 0.18));
        l[a + i] += v;
        r[a + i] += v;
    }
}

static void snare(float *l, float *r, int64_t n, float fs, double at)
{
    int64_t a = (int64_t)(at * fs);
    float hp = 0, prev = 0;
    for (int64_t i = 0; i < (int64_t)(0.3 * fs) && a + i < n; i++) {
        double t = (double)i / fs;
        float w = white(), h = w - prev + 0.6f * hp;
        prev = w;
        hp = h;
        float v = (float)(0.35 * h * exp(-t / 0.09) + 0.4 * sin(2 * M_PI * 190 * t) * exp(-t / 0.05));
        l[a + i] += v * 0.9f;
        r[a + i] += v;
    }
}

static void hat(float *l, float *r, int64_t n, float fs, double at)
{
    int64_t a = (int64_t)(at * fs);
    float prev = 0;
    for (int64_t i = 0; i < (int64_t)(0.08 * fs) && a + i < n; i++) {
        double t = (double)i / fs;
        float w = white(), v = (float)((w - prev) * 0.09 * exp(-t / 0.025));
        prev = w;
        l[a + i] += v * 0.6f;
        r[a + i] += v;
    }
}

static void stab(float *l, float *r, int64_t n, float fs, double at)
{
    static const double notes[] = {220.0, 261.63, 329.63, 392.0}; /* A minor 7 */
    int64_t a = (int64_t)(at * fs);
    for (int64_t i = 0; i < (int64_t)(0.6 * fs) && a + i < n; i++) {
        double t = (double)i / fs, env = fmin(1.0, t / 0.005) * exp(-t / 0.22), sl = 0, sr = 0;
        for (int k = 0; k < 4; k++)
            for (int h = 1; h <= 6; h++) {
                sl += sin(2 * M_PI * notes[k] * 1.003 * h * t) / (h * h);
                sr += sin(2 * M_PI * notes[k] * 0.997 * h * t) / (h * h);
            }
        l[a + i] += (float)(0.07 * env * sl);
        r[a + i] += (float)(0.07 * env * sr);
    }
}

static int synth(const char *out, float fs, double bpm)
{
    const double beat = 60.0 / bpm;
    const int bars = 6;
    const int64_t n = (int64_t)((bars * 4 + 2) * beat * fs);
    float *l = calloc((size_t)n, sizeof *l), *r = calloc((size_t)n, sizeof *r);
    /* bars 0-1: almost bare, so a pre-echo has silence to grow in */
    voice(l, r, n, fs, 4 * beat, 1.6 * beat, 196.0, 0.25);
    snare(l, r, n, fs, 6 * beat);
    /* bars 2-5: a groove */
    for (int b = 8; b < bars * 4; b++) {
        kick(l, r, n, fs, b * beat);
        if (b % 2) snare(l, r, n, fs, b * beat);
        hat(l, r, n, fs, (b + 0.5) * beat);
        if (b % 4 == 0) stab(l, r, n, fs, b * beat);
    }
    voice(l, r, n, fs, 12 * beat, 1.5 * beat, 220.0, 0.2);
    voice(l, r, n, fs, 18 * beat, 2.5 * beat, 174.6, 0.22);
    float peak = 0;
    for (int64_t i = 0; i < n; i++) peak = fmaxf(peak, fmaxf(fabsf(l[i]), fabsf(r[i])));
    for (int64_t i = 0; i < n; i++) { l[i] *= 0.5f / peak; r[i] *= 0.5f / peak; } /* -6 dBFS */
    int rc = wav_write(out, l, r, n, fs);
    free(l);
    free(r);
    return rc;
}

/* ---- rendering ------------------------------------------------------------------ */

struct opts {
    struct px_params p;
    float horizon;
    unsigned block;
    int performance, dry_only;
    const char *events;
};

static int left_of(const char *s) { return !strcmp(s, "pre") ? PX_LEFT_PRE_ECHO : !strcmp(s, "rr") ? PX_LEFT_REVERSE_REVERB : PX_LEFT_OFF; }
static int right_of(const char *s) { return !strcmp(s, "echo") ? PX_RIGHT_ECHO : !strcmp(s, "rdelay") ? PX_RIGHT_REVERSE_DELAY : PX_RIGHT_OFF; }

static void parse(int argc, char **argv, struct opts *o, float *rate)
{
    struct px_params p = {0.0f, 124.0f, 1.0f, 0.5f, PX_LEFT_PRE_ECHO, PX_RIGHT_ECHO};
    o->p = p;
    o->horizon = 6.0f;
    o->block = 128;
    o->performance = 0;
    o->dry_only = 0;
    o->events = 0;
    for (int i = 0; i + 1 < argc; i += 2) {
        const char *k = argv[i], *v = argv[i + 1];
        if (!strcmp(k, "--left")) o->p.left = left_of(v);
        else if (!strcmp(k, "--right")) o->p.right = right_of(v);
        else if (!strcmp(k, "--control")) o->p.control = strtof(v, 0);
        else if (!strcmp(k, "--bpm")) o->p.bpm = strtof(v, 0);
        else if (!strcmp(k, "--beats")) o->p.beats = strtof(v, 0);
        else if (!strcmp(k, "--feedback")) o->p.feedback = strtof(v, 0);
        else if (!strcmp(k, "--horizon")) o->horizon = strtof(v, 0);
        else if (!strcmp(k, "--block")) o->block = (unsigned)strtoul(v, 0, 10);
        else if (!strcmp(k, "--scenario")) o->performance = !strcmp(v, "performance");
        else if (!strcmp(k, "--events")) o->events = v;
        else if (!strcmp(k, "--dry-only")) o->dry_only = atoi(v);
        else if (!strcmp(k, "--rate") && rate) *rate = strtof(v, 0);
        else { fprintf(stderr, "unknown option %s\n", k); exit(2); }
    }
    if ((rate && !px_rate_supported(*rate)) || !(o->p.bpm >= 40 && o->p.bpm <= 300) ||
        !(o->horizon >= 0 && o->horizon <= 3600)) {
        fprintf(stderr, "unsupported sample rate, BPM or horizon\n");
        exit(2);
    }
    if (o->block < 1 || o->block > 8192) o->block = 128;
}

/* The performance: what a DJ might do in 12 s, with the deck events a provider must
 * report. Times in beats at the track tempo. */
static void perform(double beat_s, float fs, int64_t f, unsigned block, struct px_track *t,
                    struct px_params *p, FILE *log)
{
#define AT(b) ((int64_t)((b) * beat_s * fs) >= f && (int64_t)((b) * beat_s * fs) < f + (int64_t)block)
#define LOG(what) do { if (log) fprintf(log, "%lld,%.4f,%s\n", (long long)f, (double)f / fs, what); } while (0)
    if (AT(0)) { p->control = 0.0f; p->left = PX_LEFT_PRE_ECHO; p->right = PX_RIGHT_ECHO; LOG("start: centre (dry)"); }
    if (AT(2)) { p->control = -0.9f; LOG("knob left: pre-echo"); }
    if (AT(7)) { p->left = PX_LEFT_REVERSE_REVERB; LOG("left style: reverse reverb"); }
    if (AT(9.5)) { p->control = 0.0f; LOG("knob centre"); }
    if (AT(10)) { p->control = 0.8f; LOG("knob right: echo 3/4"); p->beats = 0.75f; }
    if (AT(13)) { /* hot cue back to beat 3 */
        t->seek_to = (int64_t)(3 * beat_s * fs);
        t->start = f;
        t->gen++;
        p->control = -1.0f;
        p->beats = 1.0f;
        LOG("hot cue to beat 3 (new generation), knob left: reverse reverb");
    }
    if (AT(17)) { t->blind = 1; LOG("scratch: future unknown"); }
    if (AT(18)) {
        t->blind = 0;
        t->seek_to = px_track_frame(t, f) - (int64_t)(0.5 * beat_s * fs);
        t->start = f;
        t->gen++;
        LOG("platter released (new generation)");
    }
    if (AT(19)) { p->left = PX_LEFT_PRE_ECHO; p->beats = 0.5f; LOG("left style: pre-echo 1/2"); }
    if (AT(21)) {
        t->loop_in = px_track_frame(t, f);
        t->loop_out = t->loop_in + (int64_t)(beat_s * fs);
        t->gen++;
        LOG("1-beat loop in (new generation)");
    }
    if (AT(24)) {
        t->seek_to = px_track_frame(t, f);
        t->start = f;
        t->loop_in = t->loop_out = 0;
        t->gen++;
        p->control = 0.85f;
        p->right = PX_RIGHT_REVERSE_DELAY;
        p->beats = 1.0f;
        LOG("loop out (new generation), knob right: reverse delay");
    }
    if (AT(28)) { p->control = 0.0f; LOG("knob centre"); }
#undef AT
#undef LOG
}

static int render(const char *in, const char *out, struct opts *o, int impulse, float rate)
{
    float *l, *r, fs = rate;
    int64_t len;
    if (impulse) {
        len = (int64_t)(6 * fs);
        l = calloc((size_t)len, sizeof *l);
        r = calloc((size_t)len, sizeof *r);
        int64_t at = (int64_t)(3.0625 * fs);
        for (int64_t i = 0; i < (int64_t)(0.25 * fs); i++) { /* a pluck: 330 Hz, 50 ms decay */
            double t = (double)i / fs;
            l[at + i] = r[at + i] = (float)(0.8 * sin(2 * M_PI * 330 * t) * exp(-t / 0.05) * fmin(1.0, t / 0.001));
        }
    } else if (wav_read(in, &l, &r, &len, &fs)) {
        fprintf(stderr, "cannot read %s (PCM 16/24/32-bit or 32-bit float WAV)\n", in);
        return 1;
    }
    struct px_track t;
    memset(&t, 0, sizeof t);
    t.l = l;
    t.r = r;
    t.len = len;
    t.horizon = (uint32_t)(o->horizon * fs);
    struct px_provider prov = px_track_provider(&t);
    px_init(&PX, fs, &prov);
    const int64_t n = len + (int64_t)(1.5 * fs); /* let tails ring out */
    float *ol = calloc((size_t)n, sizeof *ol), *orr = calloc((size_t)n, sizeof *orr);
    FILE *log = o->events ? fopen(o->events, "w") : 0;
    if (log) fprintf(log, "frame,seconds,event\n");
    const double beat_s = 60.0 / o->p.bpm;
    for (int64_t f = 0; f < n; f += o->block) {
        uint32_t m = (uint32_t)(n - f < o->block ? n - f : o->block);
        if (o->performance) perform(beat_s, fs, f, o->block, &t, &o->p, log);
        if (o->dry_only) o->p.control = 0.0f; /* the same deck moves, knob at centre: exact dry */
        t.now = f;
        px_track_dry(&t, f, m, ol + f, orr + f);
        px_set_params(&PX, &o->p);
        px_process(&PX, f, ol + f, orr + f, ol + f, orr + f, m);
    }
    if (log) fclose(log);
    if (impulse) /* left: wet only; right: the dry note */
        for (int64_t i = 0; i < n; i++) {
            float d = i < len ? l[i] : 0.0f;
            ol[i] -= d;
            orr[i] = d;
        }
    int rc = wav_write(out, ol, orr, n, fs);
    fprintf(stderr, "%s: %.2f s at %.0f Hz, transitions %u, starvations %u, reverse reverb restarts %u\n",
            out, (double)n / fs, fs, PX.transitions, PX.starvations, PX.restarts);
    free(l); free(r); free(ol); free(orr);
    return rc;
}

int main(int argc, char **argv)
{
    if (argc >= 3 && !strcmp(argv[1], "synth")) {
        struct opts o;
        float rate = 48000;
        parse(argc - 3, argv + 3, &o, &rate);
        return synth(argv[2], rate, o.p.bpm);
    }
    if (argc >= 4 && !strcmp(argv[1], "render")) {
        struct opts o;
        parse(argc - 4, argv + 4, &o, 0);
        return render(argv[2], argv[3], &o, 0, 0);
    }
    if (argc >= 3 && !strcmp(argv[1], "probe")) {
        struct opts o;
        float rate = 48000;
        parse(argc - 3, argv + 3, &o, &rate);
        return render(0, argv[2], &o, 1, rate);
    }
    fprintf(stderr, "usage: see the comment at the top of pre_echo_demo.c\n");
    return 2;
}
