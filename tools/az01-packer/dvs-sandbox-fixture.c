//go:build ignore

/* Sandbox-only ALSA capture-feeder + 8-channel output leakage auditor for the
 * real-Engine JC11 DVS sandbox (#333). Never ship this library in release images.
 *
 * Preloaded AFTER libengine-ui-hook.so:
 *   LD_PRELOAD=/tmp/libengine-ui-hook.so:/tmp/dvs-sandbox-fixture.so
 *
 * Capture path:
 *   Engine -> libengine-ui-hook.so::snd_pcm_readi -> dvs-sandbox-fixture::snd_pcm_readi
 *   fills buffer with S32_LE stereo timecode from SBX_SCENARIO_WAV once SBX_TRIGGER_FILE
 *   appears -> returns to libengine-ui-hook.so which taps it into dvs_ring and mutes
 *   the buffer to zeros BEFORE returning to Engine.
 *
 * Playback path:
 *   Engine -> libengine-ui-hook.so::snd_pcm_writei -> dvs-sandbox-fixture::snd_pcm_writei
 *   audits ALL 8 playback channels (Master L/R, Booth L/R, Headphones L/R, Zone L/R)
 *   with Goertzel detectors at 80 Hz (loaded test track), 1000 Hz, and 2000 Hz
 *   (timecode carriers) to prove zero timecode reaches any output.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

#define _GNU_SOURCE
#include <dlfcn.h>
#include <fcntl.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

#include "../shadow-twin/no_draw.h"

typedef struct _snd_pcm snd_pcm_t;
typedef unsigned long snd_pcm_uframes_t;
typedef long snd_pcm_sframes_t;

static const char *card_name(void) {
    const char *c = getenv("SBX_CARD");
    return c && *c ? c : "PRIME 4 Audio";
}

static unsigned env_uint(const char *k, unsigned def) {
    const char *v = getenv(k);
    return v && *v ? (unsigned)atoi(v) : def;
}

static int denied(const char *name) {
    const char *d = getenv("SBX_DENY");
    return d && *d && strstr(name, d);
}

/* Remember requested ALSA PCM names so snd_pcm_name() reports the real device
 * Engine opened (e.g. "hw:0") rather than the backing ALSA "null" plugin. */
enum { MAX_PCMS = 16 };
static struct {
    snd_pcm_t *pcm;
    int stream;
    char name[64];
} pcm_tab[MAX_PCMS];

static void pcm_tab_set(snd_pcm_t *pcm, int stream, const char *name) {
    if (!pcm) return;
    for (int i = 0; i < MAX_PCMS; i++) {
        if (pcm_tab[i].pcm == pcm || pcm_tab[i].pcm == NULL) {
            pcm_tab[i].pcm = pcm;
            pcm_tab[i].stream = stream;
            snprintf(pcm_tab[i].name, sizeof pcm_tab[i].name, "%s", name ? name : "hw:0");
            return;
        }
    }
}

static const char *pcm_tab_name(snd_pcm_t *pcm) {
    for (int i = 0; i < MAX_PCMS; i++) {
        if (pcm_tab[i].pcm == pcm) return pcm_tab[i].name;
    }
    return NULL;
}

int snd_card_next(int *c) {
    *c = *c < 0 ? 0 : -1;
    return 0;
}

int snd_ctl_open(void **ctl, const char *name, int mode) {
    (void)mode;
    if (denied(name)) return -19;
    *ctl = (void *)0x333;
    return 0;
}

int snd_ctl_close(void *ctl) { (void)ctl; return 0; }
int snd_ctl_card_info(void *ctl, void *info) { (void)ctl; (void)info; return 0; }
const char *snd_ctl_card_info_get_name(const void *info) { (void)info; return card_name(); }
const char *snd_ctl_card_info_get_components(const void *info) {
    (void)info;
    const char *c = getenv("SBX_COMPONENTS");
    return c && *c ? c : "USB15e4:0001";
}
int snd_ctl_pcm_next_device(void *ctl, int *d) { (void)ctl; *d = *d < 0 ? 0 : -1; return 0; }
int snd_ctl_pcm_info(void *ctl, void *info) { (void)ctl; (void)info; return 0; }
int snd_ctl_elem_info(void *ctl, void *info) { (void)ctl; (void)info; return -2; }
int snd_ctl_elem_read(void *ctl, void *v) { (void)ctl; (void)v; return -2; }
int snd_ctl_elem_write(void *ctl, void *v) { (void)ctl; (void)v; return -2; }
const char *snd_pcm_info_get_name(const void *info) { (void)info; return card_name(); }

const char *snd_pcm_name(snd_pcm_t *pcm) {
    const char *saved = pcm_tab_name(pcm);
    if (saved) return saved;
    const char *(*real_name)(snd_pcm_t *) = dlsym(RTLD_NEXT, "snd_pcm_name");
    return real_name ? real_name(pcm) : "hw:0";
}

int snd_pcm_open(snd_pcm_t **pcm, const char *name, int stream, int mode) {
    int (*real_open)(snd_pcm_t **, const char *, int, int) = dlsym(RTLD_NEXT, "snd_pcm_open");
    int rc = denied(name) ? -19 : real_open(pcm, "null", stream, mode);
    if (rc == 0 && pcm && *pcm) pcm_tab_set(*pcm, stream, name);
    fprintf(stderr, "DVSSBX OPEN|name=%s|stream=%d|rc=%d|\n", name ? name : "", stream, rc);
    fflush(stderr);
    return rc;
}

int snd_pcm_hw_params_any(snd_pcm_t *pcm, void *params) {
    int (*real_any)(snd_pcm_t *, void *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_any");
    int (*set_ch)(snd_pcm_t *, void *, unsigned) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_set_channels");
    int (*get_stream)(snd_pcm_t *) = dlsym(RTLD_NEXT, "snd_pcm_stream");
    int rc = real_any(pcm, params);
    unsigned count = get_stream(pcm) == 1 ? env_uint("SBX_IN", 2) : env_uint("SBX_OUT", 8);
    if (rc >= 0) rc = set_ch(pcm, params, count);
    return rc;
}

int snd_pcm_hw_params_test_format(snd_pcm_t *pcm, void *params, int format) {
    int (*real_test)(snd_pcm_t *, void *, int) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_test_format");
    return format == 10 ? real_test(pcm, params, format) : -22; /* SND_PCM_FORMAT_S32_LE */
}

static unsigned hw_rate_hz = 44100;
static unsigned clock_hz = 44100;
static unsigned out_channels = 8;
static unsigned in_channels = 2;
static unsigned period_frames = 0;
static unsigned buffer_frames = 0;

int snd_pcm_hw_params(snd_pcm_t *pcm, void *params) {
    int (*real_hw)(snd_pcm_t *, void *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params");
    int (*get_rate)(const void *, unsigned *, int *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_get_rate");
    int (*get_stream)(snd_pcm_t *) = dlsym(RTLD_NEXT, "snd_pcm_stream");
    int (*get_ch)(const void *, unsigned *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_get_channels");
    int (*set_period)(snd_pcm_t *, void *, snd_pcm_uframes_t, int) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_set_period_size");
    int (*set_buffer)(snd_pcm_t *, void *, snd_pcm_uframes_t) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_set_buffer_size");
    int st = get_stream ? get_stream(pcm) : -1;
    if (st == 1) {
        if (set_period) (void)set_period(pcm, params, 256u, 0);
        if (set_buffer) (void)set_buffer(pcm, params, 512u);
    }
    int rc = real_hw(pcm, params), dir = 0;
    unsigned r = 0, ch = 0;
    if (rc >= 0 && get_rate && get_rate(params, &r, &dir) >= 0 && r >= 8000u) hw_rate_hz = r; /* the USB gadget opens at 1 */
    clock_hz = env_uint("SBX_CLOCK_HZ", hw_rate_hz);
    if (get_ch) get_ch(params, &ch);
    if (st == 0 && ch > 0 && ch <= 8) out_channels = ch;
    if (st == 1 && ch > 0 && ch <= 8) in_channels = ch;
    if (st == 1) { period_frames = 256u; buffer_frames = 512u; }
    fprintf(stderr, "DVSSBX HW|pcm=%p|name=%s|stream=%d|hw_rate=%u|clock_hz=%u|ch=%u|period=%u|buffer=%u|rc=%d|\n",
            (void *)pcm, snd_pcm_name(pcm), st, hw_rate_hz, clock_hz, ch,
            period_frames, buffer_frames, rc);
    fflush(stderr);
    return rc;
}

int snd_pcm_start(snd_pcm_t *pcm) {
    int (*real_start)(snd_pcm_t *) = dlsym(RTLD_NEXT, "snd_pcm_start");
    int (*get_state)(snd_pcm_t *) = dlsym(RTLD_NEXT, "snd_pcm_state");
    int rc = real_start(pcm), st = get_state(pcm);
    return rc == -77 && st == 3 ? 0 : rc;
}

static uint64_t mono_ns(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec;
}

static void sleep_until_ns(uint64_t target_ns) {
    struct timespec ts = {
        .tv_sec = (time_t)(target_ns / 1000000000ull),
        .tv_nsec = (long)(target_ns % 1000000000ull),
    };
    clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &ts, NULL);
}

static uint64_t stream_next_ns[2];

static void pace_stream(int stream, snd_pcm_uframes_t frames) {
    uint64_t now = mono_ns();
    uint64_t step_ns = (uint64_t)((double)frames * 1000000000.0 / (double)clock_hz + 0.5);
    uint64_t next = stream_next_ns[stream];
    if (next == 0 || now > next + 50000000ull) next = now + step_ns;
    else next += step_ns;
    stream_next_ns[stream] = next;
    sleep_until_ns(next);
}

/* Scenario WAV loader (16-bit stereo 44100 Hz PCM). */
static int16_t *scen_pcm;
static size_t scen_frames;
static size_t scen_pos;
static int16_t *scen_pair3_pcm;
static size_t scen_pair3_frames;
static size_t scen_pair3_pos;
static int scen_loaded;
static int trigger_active;
static uint64_t cap_blocks_fed;
static uint64_t cap_frames_fed;
static int32_t cap_peak_in;

static int records_late(void);
static int load_wav(const char *path, int16_t **out_pcm, size_t *out_frames) {
    if (!path || !*path || !out_pcm || !out_frames) return 0;
    FILE *fp = fopen(path, "rb");
    if (!fp) return 0;
    struct stat st;
    if (records_late() && fstat(fileno(fp), &st) == 0 && st.st_size > 44) { /* 44 bytes of header; what is written into the file later is heard */
        char *m = mmap(NULL, (size_t)st.st_size, PROT_READ, MAP_SHARED, fileno(fp), 0);
        fclose(fp);
        if (m == MAP_FAILED) return 0;
        *out_pcm = (int16_t *)(m + 44);
        *out_frames = ((size_t)st.st_size - 44u) / 4u;
        return 1;
    }
    uint8_t hdr[12];
    if (fread(hdr, 1, 12, fp) != 12 || memcmp(hdr, "RIFF", 4) != 0) { fclose(fp); return 0; }
    while (!feof(fp)) {
        uint8_t ch[8];
        if (fread(ch, 1, 8, fp) != 8) break;
        uint32_t sz = (uint32_t)ch[4] | ((uint32_t)ch[5] << 8) | ((uint32_t)ch[6] << 16) | ((uint32_t)ch[7] << 24);
        if (memcmp(ch, "data", 4) == 0) {
            size_t nf = sz / 4;
            int16_t *pcm = malloc(nf * 2 * sizeof(int16_t));
            if (pcm) {
                size_t got = fread(pcm, 4, nf, fp);
                if (got) { *out_pcm = pcm; *out_frames = got; fclose(fp); return 1; }
                free(pcm);
            }
            break;
        }
        fseek(fp, (long)(sz + (sz & 1u)), SEEK_CUR);
    }
    fclose(fp);
    return 0;
}

/* SBX_RECORDS_LATE=1 (clip-recorder.sh): the records are read when the trigger file appears and are put back when it goes, so one Engine
 * can play several takes. */
static int records_late(void) {
    static int on = -1;
    if (on < 0) on = env_uint("SBX_RECORDS_LATE", 0u) != 0u;
    return on;
}

static void load_scenario_once(void) {
    if (scen_loaded || (records_late() && !__atomic_load_n(&trigger_active, __ATOMIC_ACQUIRE))) return;
    scen_loaded = 1;
    const char *path = getenv("SBX_SCENARIO_WAV");
    if (!path || !*path) path = "/tmp/dvs-scenario.wav";
    (void)load_wav(path, &scen_pcm, &scen_frames);
    fprintf(stderr, "DVSSBX SCENARIO|path=%s|frames=%zu|\n", path, scen_frames);
    const char *pair3 = getenv("SBX_SCENARIO_PAIR3_WAV");
    if (pair3 && *pair3 && load_wav(pair3, &scen_pair3_pcm, &scen_pair3_frames))
        fprintf(stderr, "DVSSBX SCENARIO_PAIR3|path=%s|frames=%zu|\n", pair3, scen_pair3_frames);
    fflush(stderr);
}

static int check_trigger(void) {
    const int active = __atomic_load_n(&trigger_active, __ATOMIC_ACQUIRE);
    if (active && !records_late()) return 1;
    static unsigned poll_div;
    if ((++poll_div & 3u) != 0u) return active;
    const char *tf = getenv("SBX_TRIGGER_FILE");
    if (!tf || !*tf) tf = "/tmp/dvs-play-trigger";
    struct stat st;
    if (stat(tf, &st) == 0) {
        __atomic_store_n(&trigger_active, 1, __ATOMIC_RELEASE);
        return 1;
    }
    if (active) { /* only this thread, the capture's, uses them */
        __atomic_store_n(&trigger_active, 0, __ATOMIC_RELEASE);
        if (scen_pcm) munmap((char *)scen_pcm - 44, scen_frames * 4u + 44u);
        if (scen_pair3_pcm) munmap((char *)scen_pair3_pcm - 44, scen_pair3_frames * 4u + 44u);
        scen_pcm = scen_pair3_pcm = NULL;
        scen_frames = scen_pair3_frames = scen_pos = scen_pair3_pos = 0;
        scen_loaded = 0;
    }
    return 0;
}

/* With SBX_RECORDS_LATE: how many frames of the record have been heard, for whoever looks at the unit (dvs_ask.py). A busy host plays slower than its clock. */
static void say_heard(void) {
    static int fd = -2;
    if (!records_late()) return;
    if (fd == -2) fd = open("/tmp/records-at", O_CREAT | O_RDWR | O_CLOEXEC, 0644);
    const uint64_t at = scen_pos;
    if (fd >= 0 && pwrite(fd, &at, sizeof at, 0) < 0) fd = -1;
}

/* SBX_CUT=1: the check that turns the unit's switch also says here what that switch cuts off in the wire: bit 0 AUX, bit 1 MIC 1, bit 2 MIC 2. */
static unsigned wires_cut(void) {
    static volatile const uint8_t *cut;
    if (!cut) {
        static const uint8_t none;
        cut = &none;
        const int fd = env_uint("SBX_CUT", 0u) ? open("/tmp/cut", O_CREAT | O_RDWR | O_CLOEXEC, 0644) : -1;
        if (fd >= 0) {
            void *m = ftruncate(fd, 1) == 0 ? mmap(NULL, 1, PROT_READ, MAP_SHARED, fd, 0) : MAP_FAILED;
            if (m != MAP_FAILED) cut = m;
            close(fd);
        }
    }
    return *cut;
}

/* SBX_UNIT=1 (SYSTEM ONE): places 5 and 6 of a frame are no sound but the left and the right motor platter, as the chip behind that unit's front panel writes
 * them: a 4-bit count of the marks that went past, and the time of the last one in 20 bits, 1/64 of a sample each. The check says in /tmp/unit (dvs_ask.py)
 * how fast both turn, how loud the first and the second record are on their inputs, and how much an open input hisses. */
static struct unit { double turns[2], loud[2], hiss, marks; } *unit;
static void unit_open(void) {
    static int asked;
    if (asked) return;
    asked = 1;
    const int fd = env_uint("SBX_UNIT", 0u) ? open("/tmp/unit", O_CREAT | O_RDWR | O_CLOEXEC, 0644) : -1;
    if (fd < 0) return;
    void *m = ftruncate(fd, (off_t)sizeof *unit) == 0 ? mmap(NULL, sizeof *unit, PROT_READ, MAP_SHARED, fd, 0) : MAP_FAILED;
    close(fd);
    if (m != MAP_FAILED) unit = m;
}
static void unit_platters(int32_t *out, unsigned long frames) {
    static double at[2], time_now;
    static long mark[2];
    static uint32_t word[2];
    static uint32_t seed = 7u;
    if (!unit || in_channels != 6u) return;
    for (unsigned long i = 0; i < frames; i++, out += 6u, time_now += 1.0) {
        for (unsigned p = 0u; p < 2u; p++) {
            const double step = unit->turns[p] * unit->marks / hw_rate_hz;
            at[p] += step;
            const long now = (long)floor(at[p]);
            if (now != mark[p]) { /* one word a sample, as there */
                const double when = time_now + 1.0 - (step > 0.0 ? (at[p] - (double)now) / step : (at[p] - (double)now - 1.0) / step);
                mark[p] = now;
                word[p] = ((uint32_t)now & 15u) << 28 | ((uint32_t)(int64_t)(when * 64.0) & 0xfffffu) << 8;
            }
            out[4u + p] = (int32_t)word[p];
        }
        for (unsigned c = 0u; c < 4u && unit->hiss > 0.0; c++) {
            double sum = -6.0;
            for (int k = 0; k < 12; k++) { seed = seed * 1664525u + 1013904223u; sum += seed / 4294967296.0; }
            const double v = (double)out[c] + sum * unit->hiss * 2147483648.0;
            out[c] = v > 2147483647.0 ? 2147483647 : v < -2147483648.0 ? -2147483647 - 1 : (int32_t)v;
        }
    }
}

/* The same two numbers on a SC LIVE 4 (SBX_HALVES=1): how loud a record is on its input, and an open input's hiss, each in the 16 bits it has there. */
static int32_t unit_loud16(int16_t v, unsigned second) {
    return unit && unit->loud[second] > 0.0 ? (int32_t)lrint(fmax(-32768.0, fmin(32767.0, v * unit->loud[second]))) : v;
}
static void unit_halves(int32_t *out, unsigned long frames) {
    static uint32_t seed = 11u;
    if (!unit || !(unit->hiss > 0.0)) return;
    for (unsigned long i = 0; i < frames * 2u; i++) {
        int32_t half[2] = {(int16_t)((uint32_t)out[i] >> 16), (int16_t)((uint32_t)out[i] & 0xffffu)};
        for (unsigned h = 0u; h < 2u; h++) {
            double sum = -6.0;
            for (int k = 0; k < 12; k++) { seed = seed * 1664525u + 1013904223u; sum += seed / 4294967296.0; }
            const int32_t v = half[h] + (int32_t)lrint(sum * unit->hiss * 32768.0);
            half[h] = v > 32767 ? 32767 : v < -32768 ? -32768 : v;
        }
        out[i] = (int32_t)((uint32_t)half[0] << 16 | ((uint32_t)half[1] & 0xffffu));
    }
}

static void loop_read(int32_t *out, snd_pcm_sframes_t frames);
/* SBX_TONES=1: capture channel c (0-based) carries its own steady tone, 311 + 137 * c Hz at -12 dBFS, so the output
 * shows which capture channels Engine really uses. */
static int tones_on(void) {
    static int on = -1;
    if (on < 0) on = env_uint("SBX_TONES", 0u) != 0u;
    return on;
}

static void fill_tones(int32_t *out, unsigned long frames) {
    static uint64_t n;
    for (unsigned long i = 0; i < frames; i++, n++)
        for (unsigned c = 0u; c < in_channels; c++)
            out[i * in_channels + c] = (int32_t)(536870912.0 * sin(2.0 * M_PI * (311.0 + 137.0 * c) * (double)n / (double)hw_rate_hz));
}

/* SBX_REC=<file>: what one output pair (SBX_REC_CH, default 0) plays while the scenario runs, kept in memory and written
 * once it is over: int32 L, R per frame. SBX_REC.idx gets one "capture frame, output frame" pair of uint64 per period,
 * so an output frame can be placed on the capture clock. SBX_REC_S: how many seconds at most (60). Off-line analysis: dvs-feel.py. */
static int32_t *rec_pcm;
static uint64_t *rec_idx, rec_frames, rec_blocks, rec_cap;
static int rec_done;

static void record_playback(const int32_t *data, unsigned long frames) {
    const char *path = getenv("SBX_REC");
    if (!path || !*path || rec_done || !__atomic_load_n(&trigger_active, __ATOMIC_ACQUIRE)) return;
    unsigned c0 = env_uint("SBX_REC_CH", 0u);
    if (c0 + 1u >= out_channels || (records_late() && !scen_frames)) return; /* a late record is not read yet */
    if (!rec_pcm) {
        rec_cap = (uint64_t)hw_rate_hz * env_uint("SBX_REC_S", 60u);
        rec_pcm = malloc(rec_cap * 8u);
        rec_idx = malloc(rec_cap); /* room for periods down to 16 frames */
        if (!rec_pcm || !rec_idx) { rec_done = 1; return; }
    }
    if (rec_frames + frames <= rec_cap && scen_pos < scen_frames) {
        rec_idx[rec_blocks * 2u] = scen_pos;
        rec_idx[rec_blocks * 2u + 1u] = rec_frames + frames;
        rec_blocks++;
        for (unsigned long i = 0; i < frames; i++, rec_frames++) {
            rec_pcm[rec_frames * 2u] = data[i * out_channels + c0];
            rec_pcm[rec_frames * 2u + 1u] = data[i * out_channels + c0 + 1u];
        }
        return;
    }
    rec_done = 1;
    char idx[256];
    snprintf(idx, sizeof idx, "%s.idx", path);
    FILE *fp = fopen(idx, "wb");
    if (fp) { fwrite(rec_idx, 16, rec_blocks, fp); fclose(fp); }
    fp = fopen(path, "wb");
    if (fp) { fwrite(rec_pcm, 8, rec_frames, fp); fclose(fp); }
    fprintf(stderr, "DVSSBX REC|frames=%llu|blocks=%llu|rate=%u|\n", (unsigned long long)rec_frames, (unsigned long long)rec_blocks, hw_rate_hz);
    fflush(stderr);
}

/* SBX_TONES: the level of every capture tone on every output pair, once a second, on stderr. */
static double goertzel_db(const float *x, unsigned n, double freq_hz, double sr);
static void audit_tones(const int32_t *data, unsigned long frames) {
    static float win[4][4096];
    static unsigned fill, windows;
    if (!tones_on()) return;
    for (unsigned long i = 0; i < frames; i++) {
        for (unsigned p = 0u; p < 4u && p * 2u + 1u < out_channels; p++)
            win[p][fill] = (float)data[i * out_channels + p * 2u] / 2147483648.0f;
        if (++fill < 4096u) continue;
        fill = 0u;
        if (++windows % 10u) continue;
        for (unsigned p = 0u; p < 4u && p * 2u + 1u < out_channels; p++) {
            fprintf(stderr, "DVSSBX TONES|t=%llu|out=%u/%u|", (unsigned long long)(mono_ns() / 1000000ull), p * 2u + 1u, p * 2u + 2u);
            for (unsigned c = 0u; c < in_channels; c++)
                fprintf(stderr, " C%u=%.0f", c + 1u, goertzel_db(win[p], 4096u, 311.0 + 137.0 * c, (double)hw_rate_hz));
            fprintf(stderr, "|\n");
        }
        fflush(stderr);
    }
}

/* SBX_RECMIX=1: capture pair 1 carries what output pair 1 played last, as the field logs of a PRIME 4 show (#506): the
 * unit sends its own mix back on USB channels 1/2. */
static int32_t recmix[4096][2];
static uint64_t recmix_w, recmix_r;
static int recmix_on(void) {
    static int on = -1;
    if (on < 0) on = env_uint("SBX_RECMIX", 0u) != 0u;
    return on;
}
static void recmix_push(const int32_t *data, unsigned long frames) {
    uint64_t w = __atomic_load_n(&recmix_w, __ATOMIC_RELAXED);
    for (unsigned long i = 0; i < frames; i++, w++)
        for (unsigned c = 0u; c < 2u; c++) recmix[w & 4095u][c] = data[i * out_channels + c];
    __atomic_store_n(&recmix_w, w, __ATOMIC_RELEASE);
}
static void recmix_fill(int32_t *out, unsigned long frames) {
    uint64_t w = __atomic_load_n(&recmix_w, __ATOMIC_ACQUIRE);
    if (w - recmix_r > 2048u) recmix_r = w - (w < 512u ? w : 512u);
    for (unsigned long i = 0; i < frames && recmix_r < w; i++, recmix_r++)
        for (unsigned c = 0u; c < 2u; c++) out[i * in_channels + c] = recmix[recmix_r & 4095u][c];
}

/* SBX_MIXER=1: the mixer hardware of a PRIME 4 / PRIME 4+ between Engine's sound card and the sockets, working as the stand-in panel was told
 * (controller-seq-fixture.c). Way 2, Engine's: Engine's 1/2 is the master, 3/4 the booth, 5/6 the headphones; the capture carries the unit's mix on 1/2, CH4
 * on 5/6 and digital silence elsewhere. Way 1, a computer's: Engine's 1/2 is master and booth, 3/4 the headphones, all 20 dB lower; CH3 comes on 1/2, CH4 on
 * 3/4, the mix on 5/6. (Way 2 as in the logs of #333 and #506, both by the hardware's own program.) What is played takes the two periods the stream holds
 * to get there, and a captured period was under way when it changed.
 * SBX_LINE=3 or 4: the socket the record is on; with a second record (SBX_SCENARIO_PAIR3_WAV) the first is on CH3 and that one on CH4. An open input is never
 * quite silent. SBX_HW=<file>: what the sockets give, five int16 a frame: master, booth, headphones, zone (left), and the way. */
enum { HW_RING = 4096, HW_QUEUE = 512 };
static int32_t hw_mix[HW_RING][2], hw_late[HW_RING][5];
static uint64_t hw_mix_w, hw_mix_r, hw_late_w;
static int mixer_on(void) {
    static int on = -1;
    if (on < 0) on = env_uint("SBX_MIXER", 0u) != 0u;
    return on;
}
static int mixer_way(void) {
    static int (*way)(void);
    static int asked;
    if (!asked) { asked = 1; way = (int (*)(void))dlsym(RTLD_DEFAULT, "enginex_sbx_mixer_way"); }
    return way ? way() : 2;
}
static void mixer_play(const int32_t *data, unsigned long frames) {
    static FILE *fp;
    static int asked;
    if (out_channels != 8u) return;
    if (!asked) { const char *path = getenv("SBX_HW"); asked = 1; if (path && *path) fp = fopen(path, "wb"); }
    const int way = mixer_way();
    const double gain = way == 1 ? .1 : 1.0;
    uint64_t w = __atomic_load_n(&hw_mix_w, __ATOMIC_RELAXED);
    for (unsigned long i = 0; i < frames; i++, hw_late_w++, w++) {
        int32_t *now = hw_late[hw_late_w % HW_RING];
        const int32_t *f = data + i * 8u, *was = hw_late[(hw_late_w - HW_QUEUE) % HW_RING];
        now[0] = f[0]; now[1] = f[1]; now[2] = f[2]; now[3] = f[4]; now[4] = f[6];
        for (unsigned c = 0u; c < 2u; c++) hw_mix[w % HW_RING][c] = (int32_t)(gain * .61 * was[c]);
        if (!fp) continue;
        const int16_t row[5] = {(int16_t)lrint(gain * was[0] / 65536.0), (int16_t)lrint(gain * was[way == 1 ? 0 : 2] / 65536.0),
                                (int16_t)lrint(gain * was[way == 1 ? 2 : 3] / 65536.0),
                                (int16_t)lrint(gain * was[way == 1 ? 0 : 4] / 65536.0), (int16_t)way};
        fwrite(row, sizeof row, 1, fp);
    }
    __atomic_store_n(&hw_mix_w, w, __ATOMIC_RELEASE);
}
static void mixer_capture(int32_t *out, unsigned long frames) {
    static unsigned seed = 1u;
    static int before;
    const int way = before;
    before = mixer_way();
    const int turning = check_trigger();
    struct { const int16_t *pcm; size_t frames, *pos; } record[2] = {{NULL, 0u, NULL}, {NULL, 0u, NULL}};
    const unsigned first = scen_pair3_pcm || env_uint("SBX_LINE", 4u) == 3u ? 0u : 1u;
    record[first].pcm = scen_pcm; record[first].frames = scen_frames; record[first].pos = &scen_pos;
    if (scen_pair3_pcm) { record[1].pcm = scen_pair3_pcm; record[1].frames = scen_pair3_frames; record[1].pos = &scen_pair3_pos; }
    const uint64_t w = __atomic_load_n(&hw_mix_w, __ATOMIC_ACQUIRE);
    if (w - hw_mix_r > 2048u) hw_mix_r = w - (w < 512u ? w : 512u);
    if (turning) cap_blocks_fed++;
    for (unsigned long i = 0; i < frames; i++, out += in_channels) {
        int32_t line[2][2], mix[2] = {0, 0};
        for (unsigned s = 0u; s < 2u; s++) {
            for (unsigned c = 0u; c < 2u; c++) {
                seed = seed * 1103515245u + 12345u;
                line[s][c] = ((int32_t)(seed >> 16 & 15u) - 7) * 65536;
            }
            if (!turning || !record[s].pcm || *record[s].pos >= record[s].frames) continue;
            const int16_t *f = record[s].pcm + *record[s].pos * 2u;
            for (unsigned c = 0u; c < 2u; c++) {
                const int32_t a = f[c] < 0 ? -(int32_t)f[c] : f[c];
                if (a > cap_peak_in) cap_peak_in = a;
                const int32_t v = f[c] + line[s][c] / 65536; /* a needle at rest is as noisy as an open input */
                line[s][c] = (v > 32767 ? 32767 : v < -32768 ? -32768 : v) * 65536;
            }
            ++*record[s].pos;
            if (s == first) cap_frames_fed++;
        }
        if (hw_mix_r < w) { mix[0] = hw_mix[hw_mix_r % HW_RING][0]; mix[1] = hw_mix[hw_mix_r % HW_RING][1]; hw_mix_r++; }
        for (unsigned c = 0u; c < in_channels; c++) out[c] = 0;
        if (in_channels != 8u) continue;
        for (unsigned c = 0u; c < 2u; c++) {
            if (way == 1) { out[c] = line[0][c]; out[2u + c] = line[1][c]; out[4u + c] = mix[c]; }
            else { out[c] = mix[c]; out[4u + c] = line[1][c]; }
        }
    }
}

snd_pcm_sframes_t snd_pcm_readi(snd_pcm_t *pcm, void *buf, snd_pcm_uframes_t frames) {
    static snd_pcm_sframes_t (*real_readi)(snd_pcm_t *, void *, snd_pcm_uframes_t);
    if (!real_readi) real_readi = dlsym(RTLD_NEXT, "snd_pcm_readi");
    load_scenario_once();
    pace_stream(1, frames);
    snd_pcm_sframes_t rc = real_readi(pcm, buf, frames);
    if (rc <= 0 || !buf) return rc;

    int32_t *out = (int32_t *)buf;
    say_heard();
    if (tones_on()) { fill_tones(out, (unsigned long)rc); return rc; }
    if (mixer_on()) { mixer_capture(out, (unsigned long)rc); return rc; }
    unit_open();
    /* The capture pairs, from 0, that the first and the second record are on. SBX_HALVES=1 (SC LIVE 4): two words a frame, pair 0 in their upper halves and
     * pair 1 in the lower ones, as the chip behind that unit's front panel puts its four converter channels together. */
    const int halves = env_uint("SBX_HALVES", 0u) != 0u;
    const int multi = scen_pair3_pcm != NULL;
    const unsigned cut = halves ? wires_cut() : 0u;
    if (in_channels < 2u) in_channels = 2u;
    const unsigned pairs = halves ? 2u : in_channels / 2u, second = env_uint("SBX_PAIR2", 2u);
    unsigned pair = multi ? env_uint("SBX_PAIR1", 1u) : env_uint("SBX_DVS_PAIR", 0u);
    if (pair >= pairs) pair = 0u;
    if (check_trigger() && ((scen_pcm && scen_pos < scen_frames) ||
                            (scen_pair3_pcm && scen_pair3_pos < scen_pair3_frames))) {
        cap_blocks_fed++;
        for (snd_pcm_sframes_t i = 0; i < rc; i++) {
            for (unsigned c = 0u; c < in_channels; c++) out[i * in_channels + c] = 0;
            for (unsigned p = 0u; p < 4u && p < pairs; p++) {
                int16_t *src = NULL;
                size_t *pos = NULL, limit = 0;
                if (p == pair) { src = scen_pcm; pos = &scen_pos; limit = scen_frames; }
                else if (multi && p == second) { src = scen_pair3_pcm; pos = &scen_pair3_pos; limit = scen_pair3_frames; }
                if (!src || !pos || *pos >= limit) continue;
                int16_t l = src[*pos * 2 + 0], r = src[*pos * 2 + 1];
                (*pos)++;
                if (cut & (p == 0u ? 1u : 2u)) l = 0;
                if (cut & (p == 0u ? 1u : 4u)) r = 0;
                if (p == pair) cap_frames_fed++;
                int32_t al = l < 0 ? -(int32_t)l : (int32_t)l;
                int32_t ar = r < 0 ? -(int32_t)r : (int32_t)r;
                if (al > cap_peak_in) cap_peak_in = al;
                if (ar > cap_peak_in) cap_peak_in = ar;
                int32_t *f = out + i * in_channels + (halves ? 0u : p * 2u);
                if (halves) {
                    l = (int16_t)unit_loud16(l, p != pair);
                    r = (int16_t)unit_loud16(r, p != pair);
                } else if (unit && unit->loud[p != pair] > 0.0) { /* with all 24 bits of the converter */
                    const double loud = unit->loud[p != pair] * 65536.0;
                    f[0] = (int32_t)(fmax(-32768.0 * 65536.0, fmin(32767.0 * 65536.0, l * loud)) / 256.0) * 256;
                    f[1] = (int32_t)(fmax(-32768.0 * 65536.0, fmin(32767.0 * 65536.0, r * loud)) / 256.0) * 256;
                    continue;
                }
                const unsigned up = halves && p == 1u ? 0u : 16u;
                f[0] |= (int32_t)((uint32_t)(uint16_t)l << up);
                f[1] |= (int32_t)((uint32_t)(uint16_t)r << up);
            }
        }
    } else {
        memset(out, 0, (size_t)rc * in_channels * sizeof(int32_t));
        loop_read(out, rc);
    }
    if (recmix_on()) recmix_fill(out, (unsigned long)rc);
    if (halves && in_channels == 2u) unit_halves(out, (unsigned long)rc);
    unit_platters(out, (unsigned long)rc);
    return rc;
}

/* SBX_LOOPBACK=1: every capture input hears the master (playback 1/2). PRIME 4's recorder takes its sound from the capture side,
 * where the real unit hears its own analog master; without this a recording made here is silent. */
enum { LOOP_FRAMES = 1 << 15 };
static int32_t loop_pcm[LOOP_FRAMES][2];
static unsigned loop_in, loop_out;

static int loop_on(void) {
    static int on = -1;
    if (on < 0) on = env_uint("SBX_LOOPBACK", 0u) != 0u;
    return on;
}

static void loop_write(const int32_t *data, unsigned long frames) {
    if (!loop_on() || out_channels < 2u) return;
    unsigned at = __atomic_load_n(&loop_in, __ATOMIC_RELAXED);
    for (unsigned long i = 0; i < frames; i++, at++) {
        loop_pcm[at % LOOP_FRAMES][0] = data[i * out_channels];
        loop_pcm[at % LOOP_FRAMES][1] = data[i * out_channels + 1u];
    }
    __atomic_store_n(&loop_in, at, __ATOMIC_RELEASE);
}

static void loop_read(int32_t *out, snd_pcm_sframes_t frames) {
    if (!loop_on()) return;
    unsigned end = __atomic_load_n(&loop_in, __ATOMIC_ACQUIRE);
    if (end - loop_out > LOOP_FRAMES / 2) loop_out = end - (unsigned)frames;
    for (snd_pcm_sframes_t i = 0; i < frames && loop_out != end; i++, loop_out++)
        for (unsigned c = 0u; c < in_channels; c++) out[i * in_channels + c] = loop_pcm[loop_out % LOOP_FRAMES][c & 1u];
}

/* 8-channel output leakage auditor (Goertzel at 440, 1000, 2000 Hz over 1024-sample blocks). */
enum { AUDIT_WIN = 1024, AUDIT_CH = 8 };
static float audit_buf[AUDIT_CH][AUDIT_WIN];
static unsigned audit_fill;
static double max_rms_db[AUDIT_CH];
static double max_80_db[AUDIT_CH];
static double max_1000_db[AUDIT_CH];
static double max_2000_db[AUDIT_CH];
static int audit_inited;
static uint64_t audit_windows;
static unsigned status_snapshot_div;

static void snapshot_dvs_status(void) {
    if ((++status_snapshot_div & 15u) != 0u) return;
    FILE *src = fopen("/run/enginex-dvs.json", "rb");
    if (!src) return;
    char buf[4096];
    size_t n = fread(buf, 1, sizeof buf - 1u, src);
    buf[n] = '\0';
    fclose(src);
    if (!strstr(buf, "\"profile\":\"traktor_a\"") ||
        !strstr(buf, "\"profile\":\"serato_2a\"") ||
        !strstr(buf, "\"locked\":true")) return;
    FILE *dst = fopen("/tmp/dvs-status-snapshot.json.tmp", "wb");
    if (!dst) return;
    fwrite(buf, 1, n, dst);
    fclose(dst);
    rename("/tmp/dvs-status-snapshot.json.tmp", "/tmp/dvs-status-snapshot.json");
}

static double goertzel_db(const float *x, unsigned n, double freq_hz, double sr) {
    double k = (double)n * freq_hz / sr;
    double w = 2.0 * M_PI * k / (double)n;
    double coeff = 2.0 * cos(w);
    double s0 = 0.0, s1 = 0.0, s2 = 0.0;
    for (unsigned i = 0; i < n; i++) {
        /* Hann window suppresses spectral leakage from 80 Hz into 1000/2000 Hz bins. */
        double win = 0.5 - 0.5 * cos(2.0 * M_PI * (double)i / (double)n);
        s0 = (double)x[i] * win + coeff * s1 - s2;
        s2 = s1;
        s1 = s0;
    }
    double power = s1 * s1 + s2 * s2 - coeff * s1 * s2;
    if (power <= 0.0) return -120.0;
    /* Normalize for Hann window coherent gain (0.5 * n / 2). */
    double amp = sqrt(power) / (0.25 * (double)n);
    if (amp <= 1e-6) return -120.0;
    return 20.0 * log10(amp);
}

static void flush_leak_log(void) {
    const char *path = getenv("SBX_LEAK_LOG");
    if (!path || !*path) path = "/tmp/dvs-leakage.txt";
    char tmp[256];
    snprintf(tmp, sizeof tmp, "%s.tmp", path);
    FILE *fp = fopen(tmp, "w");
    if (!fp) return;
    fprintf(fp, "capture_blocks_fed=%llu\ncapture_frames_fed=%llu\ncapture_peak_in=%d\naudit_windows=%llu\nout_channels=%u\n",
            (unsigned long long)cap_blocks_fed,
            (unsigned long long)cap_frames_fed,
            (int)cap_peak_in,
            (unsigned long long)audit_windows,
            out_channels);
    for (unsigned c = 0; c < out_channels && c < AUDIT_CH; c++) {
        fprintf(fp, "ch%u_rms_db=%.2f ch%u_80_db=%.2f ch%u_1000_db=%.2f ch%u_2000_db=%.2f\n",
                c, max_rms_db[c], c, max_80_db[c], c, max_1000_db[c], c, max_2000_db[c]);
    }
    fclose(fp);
    rename(tmp, path);
}

static void audit_playback(const int32_t *data, unsigned long frames) {
    if (!__atomic_load_n(&trigger_active, __ATOMIC_ACQUIRE)) return;
    if (!audit_inited) {
        for (unsigned c = 0; c < AUDIT_CH; c++) {
            max_rms_db[c] = -120.0;
            max_80_db[c] = -120.0;
            max_1000_db[c] = -120.0;
            max_2000_db[c] = -120.0;
        }
        audit_inited = 1;
    }
    unsigned ch = out_channels;
    if (ch > AUDIT_CH) ch = AUDIT_CH;
    for (unsigned long i = 0; i < frames; i++) {
        for (unsigned c = 0; c < ch; c++) {
            audit_buf[c][audit_fill] = (float)data[i * ch + c] / 2147483648.0f;
        }
        audit_fill++;
        if (audit_fill >= AUDIT_WIN) {
            for (unsigned c = 0; c < ch; c++) {
                double sum = 0.0;
                for (unsigned k = 0; k < AUDIT_WIN; k++) sum += (double)audit_buf[c][k] * (double)audit_buf[c][k];
                double rms = sqrt(sum / (double)AUDIT_WIN);
                double rdb = rms > 1e-6 ? 20.0 * log10(rms) : -120.0;
                double d80 = goertzel_db(audit_buf[c], AUDIT_WIN, 80.0, (double)clock_hz);
                double d1000 = goertzel_db(audit_buf[c], AUDIT_WIN, 1000.0, (double)clock_hz);
                double d2000 = goertzel_db(audit_buf[c], AUDIT_WIN, 2000.0, (double)clock_hz);
                if (rdb > max_rms_db[c]) max_rms_db[c] = rdb;
                if (d80 > max_80_db[c]) max_80_db[c] = d80;
                if (d1000 > max_1000_db[c]) max_1000_db[c] = d1000;
                if (d2000 > max_2000_db[c]) max_2000_db[c] = d2000;
            }
            audit_fill = 0;
            audit_windows++;
            if ((audit_windows & 15u) == 0u) flush_leak_log();
        }
    }
}

__attribute__((destructor)) static void on_exit_flush(void) {
    if (audit_inited) flush_leak_log();
}

/* SBX_LEVELS=<file>: what reaches the sockets, period by period, for a check that has to be sure of every single one: a row of float32, the seconds of the
 * record that were heard, whether it turns, and the greatest sample of each output channel since the row before. */
static void say_levels(const int32_t *data, unsigned long frames) {
    static int fd = -2;
    if (fd == -2) {
        const char *path = getenv("SBX_LEVELS");
        fd = path && *path ? open(path, O_CREAT | O_WRONLY | O_APPEND | O_CLOEXEC, 0644) : -1;
    }
    if (fd < 0) return;
    float row[2u + 8u] = {(float)((double)scen_pos / clock_hz), (float)__atomic_load_n(&trigger_active, __ATOMIC_ACQUIRE)};
    for (unsigned long i = 0; i < frames; i++)
        for (unsigned c = 0u; c < out_channels && c < 8u; c++) {
            const float v = fabsf((float)data[i * out_channels + c] / 2147483648.0f);
            if (v > row[2u + c]) row[2u + c] = v;
        }
    if (write(fd, row, sizeof row) != (ssize_t)sizeof row) fd = -1;
}

/* SBX_CLICKS=<file>: one line for every click that output 1 plays, "<ns since 1970 at which it is heard> <samples in the next 40 ms that are loud>": where it
 * rises out of 40 ms of quiet and is loud within 3 ms. A period is heard one buffer after there was room for it, as on a unit's sound card
 * (link-beat-check.py). */
static void hear_clicks(const int32_t *data, unsigned long frames) {
    enum { LOUD = 32212255, QUIET = 16106127 }; /* of 2^31: the master of a unit nobody touched plays 20 dB down */
    static int fd = -2;
    static uint64_t quiet;
    static double at_ns;
    static unsigned wait, loud, rising;
    if (fd == -2) {
        const char *path = getenv("SBX_CLICKS");
        fd = path && *path ? open(path, O_CREAT | O_WRONLY | O_APPEND | O_CLOEXEC, 0644) : -1;
    }
    if (fd < 0 || !out_channels) return;
    struct timespec now;
    clock_gettime(CLOCK_REALTIME, &now);
    const double real = (double)now.tv_sec * 1e9 + (double)now.tv_nsec - (double)mono_ns();
    const double first = (double)stream_next_ns[0] + real + 1e9 * (double)(buffer_frames > period_frames ? buffer_frames - period_frames : 0u) / clock_hz;
    for (unsigned long i = 0; i < frames; i++) {
        const int32_t v = data[i * out_channels], a = v < 0 ? -(v + 1) : v;
        if (wait) {
            loud += a > LOUD;
            if (--wait == 0u) {
                char line[64];
                const int n = snprintf(line, sizeof line, "%.0f %u\n", at_ns, loud);
                if (write(fd, line, (size_t)n) < 0) fd = -1;
            }
        } else {
            if (a > QUIET && quiet > clock_hz / 25u) {
                at_ns = first + 1e9 * (double)i / clock_hz;
                rising = clock_hz * 3u / 1000u;
            }
            if (rising) {
                rising--;
                if (a > LOUD) { wait = clock_hz / 25u; loud = 1u; rising = 0u; }
            }
        }
        quiet = a > QUIET ? 0u : quiet + 1u;
    }
}

snd_pcm_sframes_t snd_pcm_writei(snd_pcm_t *pcm, const void *buf, snd_pcm_uframes_t frames) {
    static snd_pcm_sframes_t (*real_writei)(snd_pcm_t *, const void *, snd_pcm_uframes_t);
    if (!real_writei) real_writei = dlsym(RTLD_NEXT, "snd_pcm_writei");
    if (buf && frames) audit_playback((const int32_t *)buf, frames);
    if (buf && frames) loop_write((const int32_t *)buf, frames);
    if (buf && frames && recmix_on()) recmix_push((const int32_t *)buf, frames);
    if (buf && frames && mixer_on()) mixer_play((const int32_t *)buf, frames);
    if (buf && frames) { record_playback((const int32_t *)buf, frames); audit_tones((const int32_t *)buf, frames); }
    snapshot_dvs_status();
    pace_stream(0, frames);
    if (buf && frames) hear_clicks((const int32_t *)buf, frames);
    if (buf && frames) say_levels((const int32_t *)buf, frames);
    return real_writei(pcm, buf, frames);
}

static uint64_t vsync_next_ns;
int _ZN19QEGLPlatformContext11swapBuffersEP16QPlatformSurface(void *ctx, void *surface) {
    static int (*real_swap)(void *, void *);
    static int vsync_mode = -1;
    if (!real_swap) real_swap = dlsym(RTLD_NEXT, "_ZN19QEGLPlatformContext11swapBuffersEP16QPlatformSurface");
    if (vsync_mode < 0) {
        const char *v = getenv("SBX_HEADLESS_VSYNC");
        vsync_mode = (v && !strcmp(v, "1")) ? 1 : 0;
    }
    int rc = real_swap(ctx, surface);
    if (vsync_mode) {
        const uint64_t frame_ns = 16666667ull;
        uint64_t now = mono_ns();
        if (vsync_next_ns == 0 || now > vsync_next_ns + 50000000ull) vsync_next_ns = now + frame_ns;
        else vsync_next_ns += frame_ns;
        sleep_until_ns(vsync_next_ns);
    }
    return rc;
}

int sched_setaffinity(int pid, size_t cpusetsize, const void *mask) {
    (void)pid; (void)cpusetsize; (void)mask;
    return 0;
}

int pthread_setaffinity_np(unsigned long thread, size_t cpusetsize, const void *cpuset) {
    (void)thread; (void)cpusetsize; (void)cpuset;
    return 0;
}
