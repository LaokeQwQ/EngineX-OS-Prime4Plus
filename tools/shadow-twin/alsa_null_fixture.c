//go:build ignore

/* Sandbox-only ALSA null + monotonic audio clock + headless eglfs_kms vsync
 * fixture for tools/shadow-twin. Derived from tools/az01-packer/sclive-aux-audio-fixture.c.
 * Never ship this library in release images. */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

typedef struct _snd_pcm snd_pcm_t;
typedef unsigned long snd_pcm_uframes_t;
typedef long snd_pcm_sframes_t;

static const char *card_name(void) {
    const char *c = getenv("SBX_CARD");
    return c && *c ? c : "JP07";
}

static unsigned env_uint(const char *k, unsigned def) {
    const char *v = getenv(k);
    return v && *v ? (unsigned)atoi(v) : def;
}

static double env_double(const char *k, double def) {
    const char *v = getenv(k);
    return v && *v ? atof(v) : def;
}

static int denied(const char *name) {
    const char *d = getenv("SBX_DENY");
    return d && *d && strstr(name, d);
}

int snd_card_next(int *c) {
    *c = *c < 0 ? 0 : -1;
    return 0;
}

int snd_ctl_open(void **ctl, const char *name, int mode) {
    (void)mode;
    if (denied(name)) return -19;
    *ctl = (void *)0x171;
    if (name && !strncmp(name, "hw:", 3) && atoi(name + 3) > 1) *ctl = (void *)(uintptr_t)(0x171 + atoi(name + 3));
    return 0;
}

int snd_ctl_close(void *ctl) {
    (void)ctl;
    return 0;
}

static __thread int asked_card; /* the card this thread asked about last: Engine reads its answer at once */
int snd_ctl_card_info(void *ctl, void *info) {
    (void)info;
    asked_card = (int)((uintptr_t)ctl - 0x171);
    return 0;
}

const char *snd_ctl_card_info_get_name(const void *info) {
    (void)info;
    return card_name();
}

const char *snd_ctl_card_info_get_components(const void *info) {
    /* The displays in the jog wheels (CTLSEQ_DISPLAY1 and 2 of controller-seq-fixture.c) are cards 2 and 3; Engine knows them by their USB number. */
    static __thread char usb[16];
    char key[32];
    snprintf(key, sizeof key, "CTLSEQ_DISPLAY%d", asked_card - 1);
    const char *display = asked_card > 1 ? getenv(key) : NULL, *number = display ? strrchr(display, '|') : NULL;
    if (number) {
        snprintf(usb, sizeof usb, "USB1cc5:%.4s", number + 1);
        return usb;
    }
    (void)info;
    const char *c = getenv("SBX_COMPONENTS");
    return c && *c ? c : "USB15e4:0001";
}

int snd_ctl_pcm_next_device(void *ctl, int *d) {
    (void)ctl;
    *d = *d < 0 ? 0 : -1;
    return 0;
}

int snd_ctl_pcm_info(void *ctl, void *info) {
    (void)ctl;
    (void)info;
    return 0;
}

int snd_ctl_elem_info(void *ctl, void *info) {
    (void)ctl;
    (void)info;
    return -2;
}

int snd_ctl_elem_read(void *ctl, void *v) {
    (void)ctl;
    (void)v;
    return -2;
}

int snd_ctl_elem_write(void *ctl, void *v) {
    (void)ctl;
    (void)v;
    return -2;
}

const char *snd_pcm_info_get_name(const void *info) {
    (void)info;
    return card_name();
}

int snd_pcm_hw_params_any(snd_pcm_t *pcm, void *params) {
    int (*real_any)(snd_pcm_t *, void *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_any");
    int (*set_ch)(snd_pcm_t *, void *, unsigned) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_set_channels");
    int (*get_stream)(snd_pcm_t *) = dlsym(RTLD_NEXT, "snd_pcm_stream");
    int rc = real_any(pcm, params);
    /* JP07 SC5000 has 4 playback channels (2 stereo pairs: Main + Layer B) and 2 capture channels. */
    unsigned count = get_stream(pcm) == 1 ? env_uint("SBX_IN", 2) : env_uint("SBX_OUT", 4);
    if (rc >= 0) rc = set_ch(pcm, params, count);
    return rc;
}

int snd_pcm_hw_params_test_format(snd_pcm_t *pcm, void *params, int format) {
    int (*real_test)(snd_pcm_t *, void *, int) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_test_format");
    return format == 10 ? real_test(pcm, params, format) : -22; /* SND_PCM_FORMAT_S32_LE */
}

#ifdef LSW_PLAY
#include <sys/mman.h>
// JP07 sandbox only. One AudioOut writer; read the trace only after exit.
struct play_block { uint64_t us; uint32_t peak[2]; };
static struct play_block *blocks;
static unsigned block_count;
static snd_pcm_t *play_pcm;
#define BLOCK_LIMIT 131072
static void trace_block(const int32_t *data, unsigned long frames) {
    if (block_count >= BLOCK_LIMIT) return;
    struct timespec ts;
    clock_gettime(CLOCK_REALTIME, &ts);
    struct play_block b = { .us = (uint64_t)ts.tv_sec * 1000000 + ts.tv_nsec / 1000 };
    for (unsigned long i = 0; i < frames * 4; i++) {
        unsigned pair = (i / 2) % 2;
        uint32_t v = data[i] < 0 ? 0u - (uint32_t)data[i] : (uint32_t)data[i];
        if (v > b.peak[pair]) b.peak[pair] = v;
    }
    blocks[block_count++] = b;
}
#endif

/* SBX_TRACE=<file>: what is really played. One record per written block: when, and for each stereo pair of outputs the peak and the
 * number of upward zero crossings of its left channel, so a test tone tells which track is heard. The file is a ring; its first
 * record holds the number of blocks written so far, the block length and the rate. */
#include <sys/mman.h>
#define TRACE_PAIRS 4
#define TRACE_BLOCKS 131072
struct sound_block { uint64_t us; uint32_t peak[TRACE_PAIRS], up[TRACE_PAIRS]; };
static struct sound_block *sound;
static snd_pcm_t *sound_pcm;
static snd_pcm_t *usb_pcm[2]; /* the 64-bit models' USB audio towards a computer: not what the DJ hears */
static unsigned sound_channels;
static int32_t sound_last[TRACE_PAIRS];

static void sound_open(snd_pcm_t *pcm, unsigned channels) {
    const char *name = getenv("SBX_TRACE");
    if (!name || !*name) return;
    if (!sound) {
        size_t len = (TRACE_BLOCKS + 1) * sizeof(*sound);
        int fd = open(name, O_CREAT | O_RDWR | O_TRUNC | O_CLOEXEC, 0644);
        if (fd >= 0 && !ftruncate(fd, (off_t)len)) {
            void *m = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
            if (m != MAP_FAILED) sound = m;
        }
        if (fd >= 0) close(fd);
    }
    sound_channels = channels;
    sound_pcm = sound ? pcm : NULL;
}

static void sound_block(const int32_t *data, unsigned long frames, unsigned rate) {
    struct timespec ts;
    clock_gettime(CLOCK_REALTIME, &ts);
    struct sound_block b = { .us = (uint64_t)ts.tv_sec * 1000000 + (uint64_t)ts.tv_nsec / 1000 };
    unsigned pairs = sound_channels / 2 < TRACE_PAIRS ? sound_channels / 2 : TRACE_PAIRS;
    for (unsigned p = 0; p < pairs; p++) {
        const int32_t *s = data + p * 2;
        for (unsigned long i = 0; i < frames; i++, s += sound_channels) {
            uint32_t l = s[0] < 0 ? 0u - (uint32_t)s[0] : (uint32_t)s[0], r = s[1] < 0 ? 0u - (uint32_t)s[1] : (uint32_t)s[1];
            if (l > b.peak[p]) b.peak[p] = l;
            if (r > b.peak[p]) b.peak[p] = r;
            if (sound_last[p] < 0 && s[0] >= 0) b.up[p]++;
            sound_last[p] = s[0];
        }
    }
    uint64_t n = sound[0].us;
    sound[1 + n % TRACE_BLOCKS] = b;
    sound[0].peak[0] = (uint32_t)frames;
    sound[0].peak[1] = rate;
    __atomic_store_n(&sound[0].us, n + 1, __ATOMIC_RELEASE);
}

static unsigned hw_rate_hz = 96000;
static unsigned clock_hz = 48000;

int snd_pcm_hw_params(snd_pcm_t *pcm, void *params) {
    int (*real_hw)(snd_pcm_t *, void *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params");
    int (*get_rate)(const void *, unsigned *, int *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_get_rate");
    int (*get_stream)(snd_pcm_t *) = dlsym(RTLD_NEXT, "snd_pcm_stream");
    int (*get_ch)(const void *, unsigned *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_get_channels");
    int rc = real_hw(pcm, params), dir = 0;
    unsigned r = 0, ch = 0;
    int usb = pcm == usb_pcm[0] || pcm == usb_pcm[1];
    if (rc >= 0 && !usb && get_rate && get_rate(params, &r, &dir) >= 0 && r) {
        hw_rate_hz = r;
    }
    clock_hz = env_uint("SBX_CLOCK_HZ", 48000);
    if (!clock_hz) clock_hz = hw_rate_hz; /* SBX_CLOCK_HZ=0: the rate the card was opened with, as a real one plays */
    if (get_ch) get_ch(params, &ch);
    if (rc >= 0 && !usb && ch >= 2 && get_stream && get_stream(pcm) == 0) sound_open(pcm, ch);
#ifdef LSW_PLAY
    int (*format)(const void *, int *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_get_format");
    int fmt = -1;
    if (get_stream && get_stream(pcm) == 0) {
        play_pcm = NULL;
        if (rc >= 0 && ch == 4 && format && format(params, &fmt) >= 0 && fmt == 10) {
            if (!blocks) {
                size_t len = BLOCK_LIMIT * sizeof(*blocks);
                int fd = open("/tmp/play.bin", O_CREAT | O_RDWR | O_TRUNC | O_CLOEXEC, 0600);
                if (fd >= 0 && !ftruncate(fd, len)) {
                    void *m = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
                    if (m != MAP_FAILED) { memset(m, 0, len); blocks = m; }
                }
                if (fd >= 0) close(fd);
            }
            if (blocks) play_pcm = pcm;
        }
    }
#endif
    fprintf(stderr, "SBXA HW|pcm=%p|stream=%d|hw_rate=%u|clock_hz=%u|ch=%u|rc=%d|\n",
            (void *)pcm, get_stream ? get_stream(pcm) : -1, hw_rate_hz, clock_hz, ch, rc);
    fflush(stderr);
    return rc;
}

/* SBX_NAMES=1: a stream is called what it was opened as ("hw:0"), as on a unit, and not "null". The hook goes by that name to know the converter. It only
 * gets these when this library is behind the hook in LD_PRELOAD. */
static struct { snd_pcm_t *pcm; char name[64]; } named[16];
static unsigned named_count;
const char *snd_pcm_name(snd_pcm_t *pcm) {
    static const char *(*real_name)(snd_pcm_t *);
    for (unsigned i = 0; env_uint("SBX_NAMES", 0) && i < 16; i++)
        if (named[i].pcm == pcm) return named[i].name;
    if (!real_name) real_name = dlsym(RTLD_NEXT, "snd_pcm_name");
    return real_name(pcm);
}

int snd_pcm_open(snd_pcm_t **pcm, const char *name, int stream, int mode) {
    int (*real_open)(snd_pcm_t **, const char *, int, int) = dlsym(RTLD_NEXT, "snd_pcm_open");
    int rc = denied(name) || (stream == 1 && env_uint("SBX_NO_CAPTURE", 0)) ? -19 : real_open(pcm, "null", stream, mode);
    if (rc >= 0 && strstr(name, "UAC2") && stream >= 0 && stream < 2) usb_pcm[stream] = *pcm;
    if (rc >= 0) {
        unsigned i = 0;
        while (i < named_count && named[i].pcm != *pcm) i++;
        if (i == named_count) named_count < 16 ? named_count++ : (i = 0);
        named[i].pcm = *pcm;
        snprintf(named[i].name, sizeof named[i].name, "%s", name);
    }
    fprintf(stderr, "SBXA OPEN|name=%s|stream=%d|rc=%d|\n", name, stream, rc);
    fflush(stderr);
    return rc;
}

int snd_pcm_start(snd_pcm_t *pcm) {
    int (*real_start)(snd_pcm_t *) = dlsym(RTLD_NEXT, "snd_pcm_start");
    int (*get_state)(snd_pcm_t *) = dlsym(RTLD_NEXT, "snd_pcm_state");
    int rc = real_start(pcm), st = get_state(pcm);
    return rc == -77 && st == 3 ? 0 : rc; /* EBADFD when null PCM already RUNNING */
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

/* Engine on JP07 runs two separate RT threads: AudioOut (stream 0, writei) and
 * AudioIn (stream 1, readi), each transferring 450 frames per block. Both must
 * be paced at the same monotonic rate so AudioIn neither spins nor overflows
 * the ringbuffer shared with AudioOut. */
static uint64_t stream_next_ns[2];
static uint64_t write_start_ns;
static uint64_t write_origin_frames;
static uint64_t write_total_frames;
static uint64_t write_calls;

static void pace_stream(int stream, snd_pcm_uframes_t frames) {
    static int ppm_init = 0;
    static double rate_scale = 1.0;
    if (!ppm_init) {
        double ppm = env_double("SBX_CLOCK_PPM", 0.0);
        rate_scale = 1.0 + ppm * 1e-6;
        ppm_init = 1;
    }
    uint64_t now = mono_ns();
    double eff_rate = (double)clock_hz * rate_scale;
    uint64_t step_ns = (uint64_t)((double)frames * 1000000000.0 / eff_rate + 0.5);
    uint64_t next = stream_next_ns[stream];
    if (next == 0 || now > next + 50000000ull) {
        next = now + step_ns;
        if (stream == 0) {
            write_start_ns = now;
            write_origin_frames = write_total_frames;
        }
    } else {
        next += step_ns;
    }
    stream_next_ns[stream] = next;
    sleep_until_ns(next);

    if (stream == 0) {
        write_total_frames += frames;
        write_calls++;
        if ((write_calls & 255) == 0) {
            uint64_t t = mono_ns();
            double wall_s = (double)(t - write_start_ns) / 1e9;
            double audio_s = (double)(write_total_frames - write_origin_frames) / (double)clock_hz;
            double ppm = wall_s > 1.0 ? (audio_s / wall_s - 1.0) * 1e6 : 0.0;
            int fd = open("/tmp/alsa-clock.txt", O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0644);
            if (fd >= 0) {
                char buf[256];
                int n = snprintf(buf, sizeof buf,
                    "clock_hz=%u\nhw_rate_hz=%u\nframes=%llu\nwall_s=%.6f\naudio_s=%.6f\nppm=%.2f\n",
                    clock_hz, hw_rate_hz, (unsigned long long)write_total_frames, wall_s, audio_s, ppm);
                if (n > 0) (void)!write(fd, buf, (size_t)n);
                close(fd);
            }
        }
    }
}

/* SBX_MIC=<file>: what somebody says into the first input channel (S32_LE, one channel). It begins with the block after the file appears, and the file is
 * called <file>.said when it has been heard to its end; then the next one can come. SBX_MIC2=<file>: the same for the second input channel. */
struct voice { const char *path; char said[512]; int fd, asked; };
static void microphone(struct voice *v, const char *variable, unsigned channel, snd_pcm_t *pcm, int32_t *buf, snd_pcm_uframes_t frames, size_t frame_bytes) {
    if (!v->asked) v->asked = 1, v->fd = -1, v->path = getenv(variable);
    if (!v->path || !*v->path || pcm == usb_pcm[1] || frame_bytes < 4 * (channel + 1)) return;
    if (v->fd < 0 && (v->fd = open(v->path, O_RDONLY | O_CLOEXEC)) < 0) return;
    int32_t block[1024];
    const size_t step = frame_bytes / 4;
    for (snd_pcm_uframes_t at = 0; at < frames;) {
        const size_t want = frames - at < 1024 ? frames - at : 1024;
        const ssize_t n = read(v->fd, block, want * 4) / 4;
        for (ssize_t i = 0; i < n; i++) buf[(at + (size_t)i) * step + channel] = block[i];
        if (n < (ssize_t)want) {
            close(v->fd);
            v->fd = -1;
            if (snprintf(v->said, sizeof v->said, "%s.said", v->path) < (int)sizeof v->said) (void)rename(v->path, v->said);
            return;
        }
        at += want;
    }
}

snd_pcm_sframes_t snd_pcm_readi(snd_pcm_t *pcm, void *buf, snd_pcm_uframes_t frames) {
    static snd_pcm_sframes_t (*real_readi)(snd_pcm_t *, void *, snd_pcm_uframes_t);
    static unsigned long n;
    if (!real_readi) real_readi = dlsym(RTLD_NEXT, "snd_pcm_readi");
    pace_stream(1, frames);
    if (++n == 1) {
        fprintf(stderr, "SBXA READI|pcm=%p|frames=%lu|clock_hz=%u|\n", (void *)pcm, (unsigned long)frames, clock_hz);
        fflush(stderr);
    }
    const snd_pcm_sframes_t got = real_readi(pcm, buf, frames);
    /* The null device leaves the buffer as it was. The Mixstreams record and play with one buffer, so their microphone heard the block that was played
     * last, headphones included, and Engine put it on Main (2026-12-24: the cue seemed to reach the audience). Nobody speaks here: silence. */
    static snd_pcm_sframes_t (*to_bytes)(snd_pcm_t *, snd_pcm_sframes_t);
    if (!to_bytes) to_bytes = dlsym(RTLD_NEXT, "snd_pcm_frames_to_bytes");
    if (got > 0 && buf && to_bytes) {
        memset(buf, 0, (size_t)to_bytes(pcm, got));
        static struct voice first, second;
        microphone(&first, "SBX_MIC", 0, pcm, buf, (snd_pcm_uframes_t)got, (size_t)to_bytes(pcm, 1));
        microphone(&second, "SBX_MIC2", 1, pcm, buf, (snd_pcm_uframes_t)got, (size_t)to_bytes(pcm, 1));
    }
    return got;
}

/* SBX_PCM=<file>: everything the outputs play is appended to it as it is written (interleaved S32_LE, all channels).
 * <file>.t gets one record per block, three 64-bit numbers: the block's first frame, its length, and the CLOCK_MONOTONIC ns at
 * which its last frame has left the card. Two units on one host have that clock in common: check_link_phase.py. O_LARGEFILE: without it a 32-bit
 * Engine's recording ends at 2 GB, which is 25 minutes of eight channels. */
static void record_time(snd_pcm_uframes_t frames) {
    static int fd = -2;
    static uint64_t first;
    if (fd == -2) {
        const char *path = getenv("SBX_PCM");
        char name[512];
        fd = path && *path && snprintf(name, sizeof name, "%s.t", path) < (int)sizeof name ? open(name, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC | O_LARGEFILE, 0644) : -1;
    }
    const uint64_t rec[3] = {first, frames, stream_next_ns[0]};
    if (fd >= 0) (void)!write(fd, rec, sizeof rec);
    first += frames;
}

static void record_pcm(snd_pcm_t *pcm, const void *buf, snd_pcm_uframes_t frames) {
    static int fd = -2;
    static snd_pcm_sframes_t (*to_bytes)(snd_pcm_t *, snd_pcm_sframes_t);
    if (fd == -2) {
        const char *path = getenv("SBX_PCM");
        fd = path && *path ? open(path, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC | O_LARGEFILE, 0644) : -1;
        to_bytes = dlsym(RTLD_NEXT, "snd_pcm_frames_to_bytes");
    }
    if (fd >= 0 && to_bytes) (void)!write(fd, buf, (size_t)to_bytes(pcm, (snd_pcm_sframes_t)frames));
}

snd_pcm_sframes_t snd_pcm_writei(snd_pcm_t *pcm, const void *buf, snd_pcm_uframes_t frames) {
    static snd_pcm_sframes_t (*real_writei)(snd_pcm_t *, const void *, snd_pcm_uframes_t);
    static unsigned long n;
    if (!real_writei) real_writei = dlsym(RTLD_NEXT, "snd_pcm_writei");
#ifdef LSW_PLAY
    if (pcm == play_pcm) trace_block(buf, frames);
#endif
    record_pcm(pcm, buf, frames);
    if (pcm == sound_pcm) sound_block(buf, frames, hw_rate_hz < clock_hz ? hw_rate_hz : clock_hz); /* 44.1 kHz on the all-in-ones */
    pace_stream(0, frames);
    record_time(frames);
    if (++n == 1) {
        fprintf(stderr, "SBXA WRITEI|pcm=%p|frames=%lu|clock_hz=%u|\n", (void *)pcm, (unsigned long)frames, clock_hz);
        fflush(stderr);
    }
    return real_writei(pcm, buf, frames);
}

/* When ScreenConfiguration.json uses "headless": "1280x800", Qt's
 * QEglFSKmsGbmScreen::waitForFlip() returns immediately without waiting for KMS
 * vblank. Pace QEGLPlatformContext::swapBuffers at 60 Hz when SBX_HEADLESS_VSYNC=1
 * so both instances A and B can render full OpenGL simultaneously at 60 FPS. */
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
        const uint64_t frame_ns = 16666667ull; /* 60.00 Hz */
        uint64_t now = mono_ns();
        if (vsync_next_ns == 0 || now > vsync_next_ns + 50000000ull) {
            vsync_next_ns = now + frame_ns;
        } else {
            vsync_next_ns += frame_ns;
        }
        sleep_until_ns(vsync_next_ns);
    }
    return rc;
}

#include "no_draw.h"

/* Engine pins both EMain and SceneGraph (plus llvmpipe software GL) to CPU 1,
 * and pins TrackLoad1 + AudioIn to CPU 2. In a dual-instance software-GL
 * sandbox on a 4-core host, letting the kernel scheduler balance across all 4
 * cores avoids single-core contention between EMain and llvmpipe. */
int sched_setaffinity(int pid, size_t cpusetsize, const void *mask) {
    (void)pid;
    (void)cpusetsize;
    (void)mask;
    return 0;
}

int pthread_setaffinity_np(unsigned long thread, size_t cpusetsize, const void *cpuset) {
    (void)thread;
    (void)cpusetsize;
    (void)cpuset;
    return 0;
}
