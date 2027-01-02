/* enginex-bootvid: tiny static single-codec H.264 player for EngineX OS startup.
 *
 * No audio, single video codec (H.264 via static minimal libavcodec/libavformat/libavutil).
 * Two modes:
 *   1) shm   <clip.mp4> <shm_path> [--sentinel <png>] [--max-sec N] [--threads N] [--no-pace] [--no-wait-start]
 *        Decodes YUV420P frames into a lock-free double-buffered packed GL_LUMINANCE SHM ring
 *        consumed by libengine-ui-hook.so's GLES2 YUV ShaderEffect on Qt's render thread.
 *   2) fbdev <clip.mp4> [--fb /dev/fb0] [--rot auto|0|90|180|270] [--max-sec N] [--threads N]
 *            [--stop-file /run/enginex/bootvid.stop] [--pts-file /run/enginex/bootvid.pts]
 *            [--no-pace] [--raw-out <path> --raw-size WxH]
 *        Optional early-boot Gen-1 player writing strictly to /dev/fb0 (NEVER opens /dev/dri,
 *        zero DRM-master conflict) with automatic DTB panel rotation and FBIOPAN_DISPLAY.
 *        Off by default until enabled by opt-in flag on a verified physical deck.
 *   3) start <clip.mp4> [--still] [--overlay F] [--shm F] [--sentinel F] [--stop-file F] ...    see start_film.h
 *        The start film of the 32-bit second-generation units: on /dev/fb0 until Engine draws, then on in its splash.
 */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <inttypes.h>
#include <linux/fb.h>
#include <sched.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/prctl.h>
#include <sys/resource.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#include <libavcodec/avcodec.h>
#include <libavformat/avformat.h>
#include <libavutil/avutil.h>
#include <libavutil/mathematics.h>
#include <libavutil/pixfmt.h>

#include "bootvid_sentinel_png.h"
#include "bootvid_shm.h"

static volatile sig_atomic_t g_stop = 0;

static void on_signal(int sig) {
    (void)sig;
    g_stop = 1;
}

static uint64_t now_ns(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec;
}

static void sleep_ns(uint64_t ns) {
    struct timespec req;
    req.tv_sec = (time_t)(ns / 1000000000ull);
    req.tv_nsec = (long)(ns % 1000000000ull);
    while (nanosleep(&req, &req) == -1 && errno == EINTR && !g_stop) {
    }
}

static int file_exists(const char *path) {
    return path && path[0] && access(path, F_OK) == 0;
}

static int sleep_until_ns(uint64_t target_ns, uint64_t deadline_ns,
                          const struct bootvid_shm_hdr *hdr,
                          const char *stop_file) {
    for (;;) {
        if (g_stop) return 0;
        if (hdr && __atomic_load_n(&hdr->stop_req, __ATOMIC_ACQUIRE)) return 0;
        if (stop_file && file_exists(stop_file)) return 0;
        uint64_t cur = now_ns();
        if (cur >= deadline_ns) return 0;
        if (cur >= target_ns) return 1;
        uint64_t rem = target_ns - cur;
        uint64_t lim = deadline_ns - cur;
        if (rem > lim) rem = lim;
        /* Wake at least every 10 ms so stop_req / stop_file / signals take effect immediately. */
        if (rem > 10000000ull) rem = 10000000ull;
        sleep_ns(rem);
    }
}

static uint32_t detect_colorspace(const AVCodecContext *dec, const AVFrame *f) {
    int full = (f->color_range == AVCOL_RANGE_JPEG ||
                dec->color_range == AVCOL_RANGE_JPEG ||
                f->format == AV_PIX_FMT_YUVJ420P);
    int bt709 = (f->colorspace == AVCOL_SPC_BT709 ||
                 dec->colorspace == AVCOL_SPC_BT709);
    if (bt709) return full ? BOOTVID_CS_BT709_PC : BOOTVID_CS_BT709_TV;
    return full ? BOOTVID_CS_BT601_PC : BOOTVID_CS_BT601_TV;
}

struct decoder_ctx {
    AVFormatContext *fmt;
    AVCodecContext *dec;
    AVPacket *pkt;
    AVFrame *frame;
    int vidx;
    AVRational tb;
    uint32_t fps_num;
    uint32_t fps_den;
    uint32_t duration_ms;
};

static void decoder_close(struct decoder_ctx *d) {
    if (d->frame) av_frame_free(&d->frame);
    if (d->pkt) av_packet_free(&d->pkt);
    if (d->dec) avcodec_free_context(&d->dec);
    if (d->fmt) avformat_close_input(&d->fmt);
    memset(d, 0, sizeof(*d));
    d->vidx = -1;
}

static int decoder_open(struct decoder_ctx *d, const char *clip_path, int threads) {
    memset(d, 0, sizeof(*d));
    d->vidx = -1;

    if (avformat_open_input(&d->fmt, clip_path, NULL, NULL) < 0) {
        fprintf(stderr, "enginex-bootvid: failed to open %s\n", clip_path);
        return -1;
    }
    if (avformat_find_stream_info(d->fmt, NULL) < 0) {
        fprintf(stderr, "enginex-bootvid: failed to probe %s\n", clip_path);
        decoder_close(d);
        return -1;
    }

    for (unsigned i = 0; i < d->fmt->nb_streams; i++) {
        AVCodecParameters *par = d->fmt->streams[i]->codecpar;
        if (par->codec_type == AVMEDIA_TYPE_VIDEO && par->codec_id == AV_CODEC_ID_H264) {
            d->vidx = (int)i;
            break;
        }
    }
    if (d->vidx < 0) {
        fprintf(stderr, "enginex-bootvid: no H.264 video stream in %s\n", clip_path);
        decoder_close(d);
        return -1;
    }

    AVStream *st = d->fmt->streams[d->vidx];
    const AVCodec *codec = avcodec_find_decoder(AV_CODEC_ID_H264);
    if (!codec) {
        fprintf(stderr, "enginex-bootvid: H.264 decoder unavailable\n");
        decoder_close(d);
        return -1;
    }

    d->dec = avcodec_alloc_context3(codec);
    if (!d->dec) {
        decoder_close(d);
        return -1;
    }
    if (avcodec_parameters_to_context(d->dec, st->codecpar) < 0) {
        decoder_close(d);
        return -1;
    }
    if (threads < 1) threads = 1;
    if (threads > 4) threads = 4;
    d->dec->thread_count = threads;
    d->dec->thread_type = (threads > 1) ? (FF_THREAD_SLICE | FF_THREAD_FRAME) : 0;
    d->dec->flags2 |= AV_CODEC_FLAG2_FAST;

    if (avcodec_open2(d->dec, codec, NULL) < 0) {
        fprintf(stderr, "enginex-bootvid: failed to open H.264 decoder\n");
        decoder_close(d);
        return -1;
    }

    d->pkt = av_packet_alloc();
    d->frame = av_frame_alloc();
    if (!d->pkt || !d->frame) {
        decoder_close(d);
        return -1;
    }

    d->tb = st->time_base;
    AVRational fr = av_guess_frame_rate(d->fmt, st, NULL);
    if (fr.num > 0 && fr.den > 0) {
        d->fps_num = (uint32_t)fr.num;
        d->fps_den = (uint32_t)fr.den;
    } else {
        d->fps_num = 60u;
        d->fps_den = 1u;
    }

    int64_t dur_us = d->fmt->duration;
    if (dur_us > 0) {
        d->duration_ms = (uint32_t)(dur_us / 1000);
    } else if (st->duration > 0 && d->tb.den > 0) {
        d->duration_ms = (uint32_t)((st->duration * (int64_t)d->tb.num * 1000) / d->tb.den);
    }
    return 0;
}

/* Pull next decoded YUV420P frame. Returns 1 on frame, 0 on EOF, -1 on error. */
static int decoder_next_frame(struct decoder_ctx *d, int *flushing) {
    for (;;) {
        int r = avcodec_receive_frame(d->dec, d->frame);
        if (r == 0) {
            if (d->frame->format != AV_PIX_FMT_YUV420P &&
                d->frame->format != AV_PIX_FMT_YUVJ420P) {
                av_frame_unref(d->frame);
                return -1;
            }
            return 1;
        }
        if (r == AVERROR_EOF) {
            return 0;
        }
        if (r != AVERROR(EAGAIN)) {
            return -1;
        }
        if (*flushing) {
            return 0;
        }
        for (;;) {
            int rr = av_read_frame(d->fmt, d->pkt);
            if (rr < 0) {
                avcodec_send_packet(d->dec, NULL);
                *flushing = 1;
                break;
            }
            if (d->pkt->stream_index != d->vidx) {
                av_packet_unref(d->pkt);
                continue;
            }
            int sr = avcodec_send_packet(d->dec, d->pkt);
            av_packet_unref(d->pkt);
            if (sr < 0 && sr != AVERROR(EAGAIN)) {
                return -1;
            }
            break;
        }
    }
}

static uint64_t frame_pts_ns(const struct decoder_ctx *d, const AVFrame *f, uint64_t frame_idx) {
    int64_t pts = f->best_effort_timestamp;
    if (pts != AV_NOPTS_VALUE && d->tb.den > 0) {
        if (pts < 0) pts = 0;
        AVRational ns_tb = {1, 1000000000};
        int64_t ns = av_rescale_q(pts, d->tb, ns_tb);
        return ns > 0 ? (uint64_t)ns : 0ull;
    }
    int64_t ns = av_rescale((int64_t)frame_idx, (int64_t)d->fps_den * 1000000000ll, (int64_t)d->fps_num);
    return ns > 0 ? (uint64_t)ns : 0ull;
}

static void tune_cpus(void) {
    /* Steer off Engine's CPU 1 & CPU 2 on 4+ core decks whenever other CPUs are permitted by the current cpuset. */
    cpu_set_t cur;
    if (sched_getaffinity(0, sizeof(cur), &cur) == 0 && CPU_COUNT(&cur) >= 4) {
        cpu_set_t pref = cur;
        CPU_CLR(1, &pref);
        CPU_CLR(2, &pref);
        if (CPU_COUNT(&pref) > 0) {
            (void)sched_setaffinity(0, sizeof(pref), &pref);
        }
    }
}

static void tune_shm_scheduler(void) {
    (void)setpriority(PRIO_PROCESS, 0, 2); /* slightly nicer than EMain/SceneGraph */
    tune_cpus();
}

/* ========================================================================== */
/* Mode 1: SHM producer for libengine-ui-hook.so GLES2 ShaderEffect           */
/* ========================================================================== */

static int run_shm(int argc, char **argv) {
    if (argc < 4) {
        fprintf(stderr, "usage: enginex-bootvid shm <clip.mp4> <shm_path> "
                        "[--sentinel <png>] [--max-sec N] [--threads N] [--from-ms N] [--no-pace] [--no-wait-start]\n");
        return 2;
    }
    const char *clip_path = argv[2];
    const char *shm_path = argv[3];
    const char *sentinel_path = NULL;
    double max_sec = 20.0;
    int threads = 1;
    int start_delay_ms = 0;
    int from_ms = 0;
    int no_pace = 0;
    int no_wait_start = 0;

    for (int i = 4; i < argc; i++) {
        if (strcmp(argv[i], "--sentinel") == 0 && i + 1 < argc) {
            sentinel_path = argv[++i];
        } else if (strcmp(argv[i], "--max-sec") == 0 && i + 1 < argc) {
            max_sec = atof(argv[++i]);
        } else if (strcmp(argv[i], "--threads") == 0 && i + 1 < argc) {
            threads = atoi(argv[++i]);
        } else if (strcmp(argv[i], "--start-delay-ms") == 0 && i + 1 < argc) {
            start_delay_ms = atoi(argv[++i]);
        } else if (strcmp(argv[i], "--from-ms") == 0 && i + 1 < argc) { /* begin there, not with the clip's first picture */
            from_ms = atoi(argv[++i]);
        } else if (strcmp(argv[i], "--no-pace") == 0) {
            no_pace = 1;
        } else if (strcmp(argv[i], "--no-wait-start") == 0) {
            no_wait_start = 1;
        } else {
            fprintf(stderr, "enginex-bootvid shm: unknown option %s\n", argv[i]);
            return 2;
        }
    }
    if (max_sec < 1.0) max_sec = 1.0;
    if (max_sec > 120.0) max_sec = 120.0;
    if (start_delay_ms < 0) start_delay_ms = 0;
    if (start_delay_ms > 30000) start_delay_ms = 30000;

    pid_t initial_ppid = getppid();
    (void)prctl(PR_SET_PDEATHSIG, SIGTERM);
    if (getppid() != initial_ppid) return 0;
    tune_shm_scheduler();

    uint64_t start_wall_ns = now_ns();
    uint64_t deadline_ns = start_wall_ns + (uint64_t)(max_sec * 1e9);

    struct decoder_ctx dec;
    if (decoder_open(&dec, clip_path, threads) < 0) return 1;

    int flushing = 0;
    if (from_ms > 0) (void)av_seek_frame(dec.fmt, dec.vidx, av_rescale_q(from_ms, (AVRational){1, 1000}, dec.tb), AVSEEK_FLAG_BACKWARD);
    int r = decoder_next_frame(&dec, &flushing);
    while (r == 1 && from_ms > 0 && frame_pts_ns(&dec, dec.frame, 0) + 1000000ull < (uint64_t)from_ms * 1000000ull) {
        av_frame_unref(dec.frame);
        r = decoder_next_frame(&dec, &flushing);
    }
    if (r != 1) {
        fprintf(stderr, "enginex-bootvid: failed to decode Frame 0\n");
        decoder_close(&dec);
        return 1;
    }

    uint32_t w = (uint32_t)dec.frame->width;
    uint32_t h = (uint32_t)dec.frame->height;
    if (w < BOOTVID_MIN_DIM || h < BOOTVID_MIN_DIM ||
        w > BOOTVID_MAX_DIM || h > BOOTVID_MAX_DIM ||
        (w & 1u) || (h & 1u)) {
        fprintf(stderr, "enginex-bootvid: unsupported frame dimensions %ux%u\n", w, h);
        decoder_close(&dec);
        return 1;
    }

    uint32_t slot0_off = 0, slot1_off = 0, slot_bytes = 0;
    uint32_t total_bytes = bootvid_shm_total_bytes(w, h, &slot0_off, &slot1_off, &slot_bytes);

    int fd = open(shm_path, O_RDWR | O_CREAT | O_TRUNC | O_CLOEXEC, 0600);
    if (fd < 0) {
        fprintf(stderr, "enginex-bootvid: open(%s): %s\n", shm_path, strerror(errno));
        decoder_close(&dec);
        return 1;
    }
    if (ftruncate(fd, (off_t)total_bytes) < 0) {
        fprintf(stderr, "enginex-bootvid: ftruncate(%s): %s\n", shm_path, strerror(errno));
        close(fd);
        decoder_close(&dec);
        return 1;
    }
    void *mem = mmap(NULL, total_bytes, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    close(fd);
    if (mem == MAP_FAILED) {
        fprintf(stderr, "enginex-bootvid: mmap(%s): %s\n", shm_path, strerror(errno));
        decoder_close(&dec);
        return 1;
    }

    struct bootvid_shm_hdr *hdr = (struct bootvid_shm_hdr *)mem;
    memset(hdr, 0, sizeof(*hdr));
    uint8_t *slot0 = (uint8_t *)mem + slot0_off;
    uint8_t *slot1 = (uint8_t *)mem + slot1_off;

    /* Pack Frame 0 into slot 0 before publishing header + sentinel PNG. */
    bootvid_pack_yuv420p(slot0,
                         dec.frame->data[0], dec.frame->linesize[0],
                         dec.frame->data[1], dec.frame->linesize[1],
                         dec.frame->data[2], dec.frame->linesize[2],
                         w, h);
    uint64_t pts0_ns = frame_pts_ns(&dec, dec.frame, 0);
    uint32_t cs = detect_colorspace(dec.dec, dec.frame);
    av_frame_unref(dec.frame);

    hdr->version = BOOTVID_SHM_VERSION;
    hdr->width = w;
    hdr->height = h;
    hdr->tex_w = w;
    hdr->tex_h = (h * 3u) / 2u;
    hdr->slot_bytes = slot_bytes;
    hdr->duration_ms = dec.duration_ms;
    hdr->fps_num = dec.fps_num;
    hdr->fps_den = dec.fps_den;
    hdr->colorspace = cs;
    hdr->active_slot = 0u;
    hdr->pts_ms = 0u;
    hdr->state = BOOTVID_STATE_PLAYING;
    hdr->slot0_off = slot0_off;
    hdr->slot1_off = slot1_off;
    hdr->total_bytes = total_bytes;
    __atomic_store_n(&hdr->magic, BOOTVID_SHM_MAGIC, __ATOMIC_RELEASE);
    __atomic_store_n(&hdr->seq, 1u, __ATOMIC_RELEASE);

    /* Only write the sentinel PNG AFTER Frame 0 is safely in SHM (guarantees zero black flash
     * and automatic fallback if decoding fails before Frame 0). */
    if (sentinel_path && sentinel_path[0]) {
        if (bootvid_write_file_atomic(sentinel_path,
                                      bootvid_sentinel_png_bytes,
                                      sizeof(bootvid_sentinel_png_bytes),
                                      0644) < 0) {
            fprintf(stderr, "enginex-bootvid: failed to write sentinel %s\n", sentinel_path);
            __atomic_store_n(&hdr->state, BOOTVID_STATE_ERROR, __ATOMIC_RELEASE);
            munmap(mem, total_bytes);
            decoder_close(&dec);
            return 1;
        }
    }

    /* Wait until GL hook binds Frame 0 so pacing starts at exact first-paint time. */
    if (!no_wait_start) {
        while (!g_stop &&
               !__atomic_load_n(&hdr->stop_req, __ATOMIC_ACQUIRE) &&
               !__atomic_load_n(&hdr->display_started, __ATOMIC_ACQUIRE)) {
            if (now_ns() >= deadline_ns) break;
            sleep_ns(5000000ull);
        }
    }

    uint64_t t_bind_ns = now_ns();
    uint64_t delay_ns = (uint64_t)start_delay_ms * 1000000ull;
    /* Extend deadline from display start so slow Qt startup + prologue never truncates the video. */
    uint64_t play_deadline_ns = t_bind_ns + delay_ns + (uint64_t)(max_sec * 1e9);
    if (!no_pace && delay_ns > 0 && !g_stop && !__atomic_load_n(&hdr->stop_req, __ATOMIC_ACQUIRE)) {
        (void)sleep_until_ns(t_bind_ns + delay_ns, play_deadline_ns, hdr, NULL);
    }
    uint64_t t0_ns = t_bind_ns + delay_ns;
    uint64_t frame_idx = 1;
    uint32_t cur_slot = 0;

    while (!g_stop && !__atomic_load_n(&hdr->stop_req, __ATOMIC_ACQUIRE)) {
        if (now_ns() >= play_deadline_ns) break;
        r = decoder_next_frame(&dec, &flushing);
        if (r <= 0) break;
        if ((uint32_t)dec.frame->width != w || (uint32_t)dec.frame->height != h) {
            av_frame_unref(dec.frame);
            break;
        }

        uint64_t p_ns = frame_pts_ns(&dec, dec.frame, frame_idx);
        uint64_t rel_ns = (p_ns >= pts0_ns) ? (p_ns - pts0_ns) : 0ull;

        if (!no_pace) {
            if (!sleep_until_ns(t0_ns + rel_ns, play_deadline_ns, hdr, NULL)) {
                av_frame_unref(dec.frame);
                break;
            }
        }

        uint32_t next_slot = 1u - cur_slot;
        uint8_t *dst = next_slot ? slot1 : slot0;
        bootvid_pack_yuv420p(dst,
                             dec.frame->data[0], dec.frame->linesize[0],
                             dec.frame->data[1], dec.frame->linesize[1],
                             dec.frame->data[2], dec.frame->linesize[2],
                             w, h);
        av_frame_unref(dec.frame);

        cur_slot = next_slot;
        __atomic_store_n(&hdr->active_slot, cur_slot, __ATOMIC_RELEASE);
        __atomic_store_n(&hdr->pts_ms, (uint32_t)(rel_ns / 1000000ull), __ATOMIC_RELEASE);
        __atomic_add_fetch(&hdr->seq, 1u, __ATOMIC_ACQ_REL);
        frame_idx++;
    }

    __atomic_store_n(&hdr->state, BOOTVID_STATE_EOS, __ATOMIC_RELEASE);
    munmap(mem, total_bytes);
    decoder_close(&dec);
    return 0;
}

/* ========================================================================== */
/* Mode 2: Optional Gen-1 /dev/fb0 early-boot player (OFF by default)         */
/* ========================================================================== */

static int read_dtb_rotation(int fb_w, int fb_h) {
    const char *env_rot = getenv("ENGINEX_BOOTVID_DTB_ROTATION");
    if (env_rot && env_rot[0]) {
        int v = atoi(env_rot);
        if (v == 0 || v == 90 || v == 180 || v == 270) return v;
    }
    static const char *const paths[] = {
        "/sys/firmware/devicetree/base/mipi@ff960000/panel@0/rotation",
        "/proc/device-tree/mipi@ff960000/panel@0/rotation",
    };
    for (size_t i = 0; i < sizeof(paths) / sizeof(paths[0]); i++) {
        int fd = open(paths[i], O_RDONLY | O_CLOEXEC);
        if (fd < 0) continue;
        uint8_t be[4];
        ssize_t n = read(fd, be, sizeof(be));
        close(fd);
        if (n == 4) {
            uint32_t deg = ((uint32_t)be[0] << 24) | ((uint32_t)be[1] << 16) |
                           ((uint32_t)be[2] << 8) | (uint32_t)be[3];
            if (deg == 0 || deg == 90 || deg == 180 || deg == 270) return (int)deg;
        }
    }
    return (fb_w < fb_h) ? 270 : 0;
}

static inline uint8_t clamp_u8(int v) {
    return (uint8_t)(v < 0 ? 0 : (v > 255 ? 255 : v));
}

static inline uint32_t pack_pixel32(uint8_t r, uint8_t g, uint8_t b,
                                    uint32_t r_off, uint32_t g_off, uint32_t b_off) {
    return (0xFFu << 24) | ((uint32_t)r << r_off) | ((uint32_t)g << g_off) | ((uint32_t)b << b_off);
}

static inline uint16_t pack_rgb565(uint8_t r, uint8_t g, uint8_t b) {
    return (uint16_t)(((uint16_t)(r >> 3) << 11) | ((uint16_t)(g >> 2) << 5) | (uint16_t)(b >> 3));
}

struct fb_surface {
    uint8_t *base;
    uint32_t fb_w;
    uint32_t fb_h;
    uint32_t stride;
    uint32_t bpp;
    uint32_t r_off;
    uint32_t g_off;
    uint32_t b_off;
    int rot;
};

/* Convert YUV420P frame into fb_surface with scaling and hardware-matching panel rotation:
 *   rot ==   0 : panel (px, py) = (lx, ly)
 *   rot == 180 : panel (px, py) = (fb_w - 1 - lx, fb_h - 1 - ly)
 *   rot == 270 : 90 deg CCW (SC5000/SC6000/PRIMEGO): px = ly, py = (fb_h - 1) - lx
 *   rot ==  90 : 90 deg CW  (PRIME4/PRIME2/MIXSTREAM): px = (fb_w - 1) - ly, py = lx
 *
 * Notice we iterate in destination scanline order (py outer, px inner) so writes to
 * write-combined /dev/fb0 memory are 100% sequential! */
static void blit_yuv420_to_fb(const struct fb_surface *s, const AVFrame *f, uint32_t cs,
                              uint8_t *dst_buf) {
    const uint32_t sw = (uint32_t)f->width;
    const uint32_t sh = (uint32_t)f->height;
    const uint32_t fb_w = s->fb_w;
    const uint32_t fb_h = s->fb_h;
    const int rot = s->rot;
    const uint32_t lw = (rot == 90 || rot == 270) ? fb_h : fb_w;
    const uint32_t lh = (rot == 90 || rot == 270) ? fb_w : fb_h;

    const uint8_t *y_plane = f->data[0];
    const uint8_t *u_plane = f->data[1];
    const uint8_t *v_plane = f->data[2];
    const int y_ls = f->linesize[0];
    const int u_ls = f->linesize[1];
    const int v_ls = f->linesize[2];

    /* Fixed-point (Q10) YUV->RGB matrix coefficients. */
    int c_y, y_off, c_rv, c_gu, c_gv, c_bu;
    if (cs == BOOTVID_CS_BT709_TV) {
        c_y = 1192; y_off = 16; c_rv = 1836; c_gu = -218; c_gv = -546; c_bu = 2163;
    } else if (cs == BOOTVID_CS_BT709_PC) {
        c_y = 1024; y_off = 0;  c_rv = 1613; c_gu = -192; c_gv = -479; c_bu = 1900;
    } else if (cs == BOOTVID_CS_BT601_PC) {
        c_y = 1024; y_off = 0;  c_rv = 1436; c_gu = -352; c_gv = -731; c_bu = 1815;
    } else {
        /* BT.601 limited (default) */
        c_y = 1192; y_off = 16; c_rv = 1634; c_gu = -401; c_gv = -832; c_bu = 2066;
    }

    /* Precompute source X/Y lookup tables for fast inner loop. */
    uint16_t lx_map[2048];
    uint16_t ly_map[2048];
    if (lw > 2048 || lh > 2048) return;
    for (uint32_t i = 0; i < lw; i++) lx_map[i] = (uint16_t)((i * sw) / lw);
    for (uint32_t i = 0; i < lh; i++) ly_map[i] = (uint16_t)((i * sh) / lh);

    const int fast_xrgb = (s->bpp == 32 && s->r_off == 16 && s->g_off == 8 && s->b_off == 0);

    for (uint32_t py = 0; py < fb_h; py++) {
        uint8_t *row_ptr = dst_buf + (size_t)py * s->stride;
        uint32_t *row32 = (uint32_t *)row_ptr;
        uint16_t *row16 = (uint16_t *)row_ptr;

        if (rot == 0 || rot == 180) {
            uint32_t ly = (rot == 0) ? py : (fb_h - 1u - py);
            uint32_t sy = ly_map[ly];
            const uint8_t *yr = y_plane + (size_t)sy * (size_t)y_ls;
            const uint8_t *ur = u_plane + (size_t)(sy >> 1) * (size_t)u_ls;
            const uint8_t *vr = v_plane + (size_t)(sy >> 1) * (size_t)v_ls;

            for (uint32_t px = 0; px < fb_w; px++) {
                uint32_t lx = (rot == 0) ? px : (fb_w - 1u - px);
                uint32_t sx = lx_map[lx];
                int yv = ((int)yr[sx] - y_off) * c_y;
                int uv = (int)ur[sx >> 1] - 128;
                int vv = (int)vr[sx >> 1] - 128;
                uint8_t r = clamp_u8((yv + c_rv * vv + 512) >> 10);
                uint8_t g = clamp_u8((yv + c_gu * uv + c_gv * vv + 512) >> 10);
                uint8_t b = clamp_u8((yv + c_bu * uv + 512) >> 10);
                if (fast_xrgb) row32[px] = 0xFF000000u | ((uint32_t)r << 16) | ((uint32_t)g << 8) | b;
                else if (s->bpp == 32) row32[px] = pack_pixel32(r, g, b, s->r_off, s->g_off, s->b_off);
                else row16[px] = pack_rgb565(r, g, b);
            }
        } else {
            /* rot == 270 (90 CCW: lx = fb_h - 1 - py, ly = px)
             * rot ==  90 (90 CW : lx = py,            ly = fb_w - 1 - px) */
            uint32_t lx = (rot == 270) ? (fb_h - 1u - py) : py;
            uint32_t sx = lx_map[lx];
            uint32_t cx = sx >> 1;

            for (uint32_t px = 0; px < fb_w; px++) {
                uint32_t ly = (rot == 270) ? px : (fb_w - 1u - px);
                uint32_t sy = ly_map[ly];
                uint32_t cy = sy >> 1;
                int yv = ((int)y_plane[(size_t)sy * (size_t)y_ls + sx] - y_off) * c_y;
                int uv = (int)u_plane[(size_t)cy * (size_t)u_ls + cx] - 128;
                int vv = (int)v_plane[(size_t)cy * (size_t)v_ls + cx] - 128;
                uint8_t r = clamp_u8((yv + c_rv * vv + 512) >> 10);
                uint8_t g = clamp_u8((yv + c_gu * uv + c_gv * vv + 512) >> 10);
                uint8_t b = clamp_u8((yv + c_bu * uv + 512) >> 10);
                if (fast_xrgb) row32[px] = 0xFF000000u | ((uint32_t)r << 16) | ((uint32_t)g << 8) | b;
                else if (s->bpp == 32) row32[px] = pack_pixel32(r, g, b, s->r_off, s->g_off, s->b_off);
                else row16[px] = pack_rgb565(r, g, b);
            }
        }
    }
}

static void write_pts_file(const char *path, uint32_t pts_ms) {
    if (!path || !path[0]) return;
    char buf[32];
    int n = snprintf(buf, sizeof(buf), "%u\n", pts_ms);
    if (n > 0) (void)bootvid_write_file_atomic(path, (const uint8_t *)buf, (size_t)n, 0644);
}

static int run_fbdev(int argc, char **argv) {
    if (argc < 3) {
        fprintf(stderr, "usage: enginex-bootvid fbdev <clip.mp4> [--fb /dev/fb0] [--rot auto|0|90|180|270] "
                        "[--max-sec N] [--threads N] [--stop-file <path>] [--pts-file <path>] "
                        "[--no-pace] [--raw-out <path> --raw-size WxH]\n");
        return 2;
    }
    const char *clip_path = argv[2];
    const char *fb_path = "/dev/fb0";
    const char *rot_arg = "auto";
    const char *stop_file = BOOTVID_DEFAULT_STOP_FILE;
    const char *pts_file = BOOTVID_DEFAULT_PTS_FILE;
    const char *raw_out = NULL;
    uint32_t raw_w = 0, raw_h = 0;
    double max_sec = 20.0;
    int threads = 1;
    int no_pace = 0;

    for (int i = 3; i < argc; i++) {
        if (strcmp(argv[i], "--fb") == 0 && i + 1 < argc) {
            fb_path = argv[++i];
        } else if (strcmp(argv[i], "--rot") == 0 && i + 1 < argc) {
            rot_arg = argv[++i];
        } else if (strcmp(argv[i], "--max-sec") == 0 && i + 1 < argc) {
            max_sec = atof(argv[++i]);
        } else if (strcmp(argv[i], "--threads") == 0 && i + 1 < argc) {
            threads = atoi(argv[++i]);
        } else if (strcmp(argv[i], "--stop-file") == 0 && i + 1 < argc) {
            stop_file = argv[++i];
        } else if (strcmp(argv[i], "--pts-file") == 0 && i + 1 < argc) {
            pts_file = argv[++i];
        } else if (strcmp(argv[i], "--no-pace") == 0) {
            no_pace = 1;
        } else if (strcmp(argv[i], "--raw-out") == 0 && i + 1 < argc) {
            raw_out = argv[++i];
        } else if (strcmp(argv[i], "--raw-size") == 0 && i + 1 < argc) {
            if (sscanf(argv[++i], "%ux%u", &raw_w, &raw_h) != 2) {
                fprintf(stderr, "enginex-bootvid fbdev: invalid --raw-size\n");
                return 2;
            }
        } else {
            fprintf(stderr, "enginex-bootvid fbdev: unknown option %s\n", argv[i]);
            return 2;
        }
    }
    if (max_sec < 1.0) max_sec = 1.0;
    if (max_sec > 120.0) max_sec = 120.0;
    if (file_exists(stop_file)) return 0;

    struct decoder_ctx dec;
    if (decoder_open(&dec, clip_path, threads) < 0) return 1;

    struct fb_surface surf;
    memset(&surf, 0, sizeof(surf));
    int fb_fd = -1;
    struct fb_var_screeninfo vinfo;
    struct fb_fix_screeninfo finfo;
    uint32_t nb_bufs = 1;
    size_t map_len = 0;

    if (raw_out) {
        if (raw_w < 16 || raw_h < 16 || raw_w > 2048 || raw_h > 2048) {
            fprintf(stderr, "enginex-bootvid fbdev: --raw-out requires valid --raw-size WxH\n");
            decoder_close(&dec);
            return 2;
        }
        surf.fb_w = raw_w;
        surf.fb_h = raw_h;
        surf.bpp = 32;
        surf.stride = raw_w * 4u;
        surf.r_off = 16; surf.g_off = 8; surf.b_off = 0;
        surf.base = (uint8_t *)calloc(1, (size_t)surf.stride * surf.fb_h);
        if (!surf.base) {
            decoder_close(&dec);
            return 1;
        }
    } else {
        /* Strictly /dev/fb0 ONLY — NEVER open /dev/dri (prevents DRM-master freeze). */
        fb_fd = open(fb_path, O_RDWR | O_CLOEXEC);
        if (fb_fd < 0) {
            fprintf(stderr, "enginex-bootvid fbdev: open(%s): %s\n", fb_path, strerror(errno));
            decoder_close(&dec);
            return 1;
        }
        if (ioctl(fb_fd, FBIOGET_VSCREENINFO, &vinfo) < 0 ||
            ioctl(fb_fd, FBIOGET_FSCREENINFO, &finfo) < 0) {
            fprintf(stderr, "enginex-bootvid fbdev: FBIOGET_*SCREENINFO failed: %s\n", strerror(errno));
            close(fb_fd);
            decoder_close(&dec);
            return 1;
        }
        if (vinfo.bits_per_pixel != 32 && vinfo.bits_per_pixel != 16) {
            fprintf(stderr, "enginex-bootvid fbdev: unsupported bpp=%u\n", vinfo.bits_per_pixel);
            close(fb_fd);
            decoder_close(&dec);
            return 1;
        }
        map_len = finfo.smem_len;
        void *mapped = mmap(NULL, map_len, PROT_READ | PROT_WRITE, MAP_SHARED, fb_fd, 0);
        if (mapped == MAP_FAILED) {
            fprintf(stderr, "enginex-bootvid fbdev: mmap(%s): %s\n", fb_path, strerror(errno));
            close(fb_fd);
            decoder_close(&dec);
            return 1;
        }
        surf.base = (uint8_t *)mapped;
        surf.fb_w = vinfo.xres;
        surf.fb_h = vinfo.yres;
        surf.stride = finfo.line_length;
        surf.bpp = vinfo.bits_per_pixel;
        surf.r_off = vinfo.red.offset;
        surf.g_off = vinfo.green.offset;
        surf.b_off = vinfo.blue.offset;
        if (vinfo.yres_virtual >= 2u * vinfo.yres &&
            (size_t)finfo.line_length * (size_t)vinfo.yres * 2u <= map_len) {
            nb_bufs = (vinfo.yres_virtual >= 3u * vinfo.yres &&
                       (size_t)finfo.line_length * (size_t)vinfo.yres * 3u <= map_len) ? 3u : 2u;
        }
    }

    if (strcmp(rot_arg, "auto") == 0) {
        surf.rot = read_dtb_rotation((int)surf.fb_w, (int)surf.fb_h);
    } else {
        int v = atoi(rot_arg);
        if (v != 0 && v != 90 && v != 180 && v != 270) {
            fprintf(stderr, "enginex-bootvid fbdev: invalid --rot %s\n", rot_arg);
            if (raw_out) free(surf.base);
            else { munmap(surf.base, map_len); close(fb_fd); }
            decoder_close(&dec);
            return 2;
        }
        surf.rot = v;
    }

    uint64_t t0_ns = now_ns();
    uint64_t deadline_ns = t0_ns + (uint64_t)(max_sec * 1e9);
    int flushing = 0;
    uint64_t frame_idx = 0;
    uint64_t pts0_ns = 0;
    uint32_t buf_idx = 0;
    uint32_t last_pts_written = 0;
    int first = 1;

    while (!g_stop && !file_exists(stop_file)) {
        if (now_ns() >= deadline_ns) break;
        int r = decoder_next_frame(&dec, &flushing);
        if (r <= 0) break;

        uint64_t p_ns = frame_pts_ns(&dec, dec.frame, frame_idx);
        if (first) {
            pts0_ns = p_ns;
            t0_ns = now_ns();
            first = 0;
        }
        uint64_t rel_ns = (p_ns >= pts0_ns) ? (p_ns - pts0_ns) : 0ull;
        if (!no_pace && frame_idx > 0) {
            if (!sleep_until_ns(t0_ns + rel_ns, deadline_ns, NULL, stop_file)) {
                av_frame_unref(dec.frame);
                break;
            }
        }

        uint32_t cs = detect_colorspace(dec.dec, dec.frame);
        uint32_t target_buf = (nb_bufs > 1) ? ((buf_idx + 1u) % nb_bufs) : 0u;
        uint8_t *dst = surf.base + (size_t)target_buf * (size_t)surf.fb_h * (size_t)surf.stride;
        blit_yuv420_to_fb(&surf, dec.frame, cs, dst);
        av_frame_unref(dec.frame);

        if (fb_fd >= 0 && nb_bufs > 1) {
            vinfo.yoffset = target_buf * surf.fb_h;
            vinfo.xoffset = 0;
            (void)ioctl(fb_fd, FBIOPAN_DISPLAY, &vinfo);
            buf_idx = target_buf;
        }

        uint32_t pts_ms = (uint32_t)(rel_ns / 1000000ull);
        if (pts_ms == 0 || pts_ms >= last_pts_written + 100u) {
            write_pts_file(pts_file, pts_ms);
            last_pts_written = pts_ms;
        }
        frame_idx++;
    }

    int rc = 0;
    if (raw_out) {
        if (bootvid_write_file_atomic(raw_out, surf.base, (size_t)surf.stride * surf.fb_h, 0644) < 0) {
            fprintf(stderr, "enginex-bootvid fbdev: failed to write %s\n", raw_out);
            rc = 1;
        }
        free(surf.base);
    } else {
        munmap(surf.base, map_len);
        close(fb_fd);
    }
    decoder_close(&dec);
    return rc;
}

/* ========================================================================== */
/* Mode 3: the start film of the 32-bit second-generation units               */
/* ========================================================================== */

#include "start_film.h"
#include "boot_error.h"

int main(int argc, char **argv) {
    signal(SIGTERM, on_signal);
    signal(SIGINT, on_signal);
    signal(SIGPIPE, SIG_IGN);
    av_log_set_level(AV_LOG_QUIET);

    if (argc >= 2 && strcmp(argv[1], "boot-error") == 0) {
        return run_boot_error(argc, argv);
    }
    if (argc >= 2 && strcmp(argv[1], "shm") == 0) {
        return run_shm(argc, argv);
    }
    if (argc >= 2 && strcmp(argv[1], "fbdev") == 0) {
        return run_fbdev(argc, argv);
    }
    if (argc >= 2 && strcmp(argv[1], "start") == 0) {
        return run_start(argc, argv);
    }
    fprintf(stderr, "enginex-bootvid: mode must be 'shm', 'fbdev', 'start' or 'boot-error'\n");
    return 2;
}
