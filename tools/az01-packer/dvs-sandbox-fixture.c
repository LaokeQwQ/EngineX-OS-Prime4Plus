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
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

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

int snd_pcm_hw_params(snd_pcm_t *pcm, void *params) {
    int (*real_hw)(snd_pcm_t *, void *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params");
    int (*get_rate)(const void *, unsigned *, int *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_get_rate");
    int (*get_stream)(snd_pcm_t *) = dlsym(RTLD_NEXT, "snd_pcm_stream");
    int (*get_ch)(const void *, unsigned *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_get_channels");
    int rc = real_hw(pcm, params), dir = 0;
    unsigned r = 0, ch = 0;
    int st = get_stream ? get_stream(pcm) : -1;
    if (rc >= 0 && get_rate && get_rate(params, &r, &dir) >= 0 && r) hw_rate_hz = r;
    clock_hz = env_uint("SBX_CLOCK_HZ", hw_rate_hz);
    if (get_ch) get_ch(params, &ch);
    if (st == 0 && ch > 0 && ch <= 8) out_channels = ch;
    fprintf(stderr, "DVSSBX HW|pcm=%p|name=%s|stream=%d|hw_rate=%u|clock_hz=%u|ch=%u|rc=%d|\n",
            (void *)pcm, snd_pcm_name(pcm), st, hw_rate_hz, clock_hz, ch, rc);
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
static int scen_loaded;
static int trigger_active;
static uint64_t cap_blocks_fed;
static uint64_t cap_frames_fed;
static int32_t cap_peak_in;

static void load_scenario_once(void) {
    if (scen_loaded) return;
    scen_loaded = 1;
    const char *path = getenv("SBX_SCENARIO_WAV");
    if (!path || !*path) path = "/tmp/dvs-scenario.wav";
    FILE *fp = fopen(path, "rb");
    if (!fp) return;
    uint8_t hdr[12];
    if (fread(hdr, 1, 12, fp) != 12 || memcmp(hdr, "RIFF", 4) != 0) { fclose(fp); return; }
    while (!feof(fp)) {
        uint8_t ch[8];
        if (fread(ch, 1, 8, fp) != 8) break;
        uint32_t sz = (uint32_t)ch[4] | ((uint32_t)ch[5] << 8) | ((uint32_t)ch[6] << 16) | ((uint32_t)ch[7] << 24);
        if (memcmp(ch, "data", 4) == 0) {
            size_t nf = sz / 4;
            scen_pcm = malloc(nf * 2 * sizeof(int16_t));
            if (scen_pcm) scen_frames = fread(scen_pcm, 4, nf, fp);
            break;
        }
        fseek(fp, (long)(sz + (sz & 1u)), SEEK_CUR);
    }
    fclose(fp);
    fprintf(stderr, "DVSSBX SCENARIO|path=%s|frames=%zu|\n", path, scen_frames);
    fflush(stderr);
}

static int check_trigger(void) {
    if (__atomic_load_n(&trigger_active, __ATOMIC_ACQUIRE)) return 1;
    static unsigned poll_div;
    if ((++poll_div & 3u) != 0u) return 0;
    const char *tf = getenv("SBX_TRIGGER_FILE");
    if (!tf || !*tf) tf = "/tmp/dvs-play-trigger";
    struct stat st;
    if (stat(tf, &st) == 0) {
        __atomic_store_n(&trigger_active, 1, __ATOMIC_RELEASE);
        return 1;
    }
    return 0;
}

snd_pcm_sframes_t snd_pcm_readi(snd_pcm_t *pcm, void *buf, snd_pcm_uframes_t frames) {
    static snd_pcm_sframes_t (*real_readi)(snd_pcm_t *, void *, snd_pcm_uframes_t);
    if (!real_readi) real_readi = dlsym(RTLD_NEXT, "snd_pcm_readi");
    load_scenario_once();
    pace_stream(1, frames);
    snd_pcm_sframes_t rc = real_readi(pcm, buf, frames);
    if (rc <= 0 || !buf) return rc;

    int32_t *out = (int32_t *)buf;
    if (check_trigger() && scen_pcm && scen_pos < scen_frames) {
        cap_blocks_fed++;
        for (snd_pcm_sframes_t i = 0; i < rc; i++) {
            int16_t l = 0, r = 0;
            if (scen_pos < scen_frames) {
                l = scen_pcm[scen_pos * 2 + 0];
                r = scen_pcm[scen_pos * 2 + 1];
                scen_pos++;
                cap_frames_fed++;
            }
            int32_t al = l < 0 ? -(int32_t)l : (int32_t)l;
            int32_t ar = r < 0 ? -(int32_t)r : (int32_t)r;
            if (al > cap_peak_in) cap_peak_in = al;
            if (ar > cap_peak_in) cap_peak_in = ar;
            out[i * 2 + 0] = (int32_t)((uint32_t)(uint16_t)l << 16);
            out[i * 2 + 1] = (int32_t)((uint32_t)(uint16_t)r << 16);
        }
    } else {
        memset(out, 0, (size_t)rc * 2 * sizeof(int32_t));
    }
    return rc;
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

snd_pcm_sframes_t snd_pcm_writei(snd_pcm_t *pcm, const void *buf, snd_pcm_uframes_t frames) {
    static snd_pcm_sframes_t (*real_writei)(snd_pcm_t *, const void *, snd_pcm_uframes_t);
    if (!real_writei) real_writei = dlsym(RTLD_NEXT, "snd_pcm_writei");
    if (buf && frames) audit_playback((const int32_t *)buf, frames);
    pace_stream(0, frames);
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
