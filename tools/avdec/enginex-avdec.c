/*
 * enginex-avdec: lightweight streaming all-format audio decoder for EngineX OS.
 *
 * Dynamically loads the host's stock FFmpeg 4.4.3 shared libraries at runtime
 * (libavformat.so.58 / libavcodec.so.58 / libavutil.so.56 / libswresample.so.3,
 * shipped on Gen-1, Gen-2 armhf, and AZ04 arm64 Engine OS base images) and
 * streams mono float32 LE PCM to stdout in O(1) memory (< 4 MB RSS even on
 * multi-hour DJ sets). Carries no codec of its own and links only libc + libdl.
 *
 * Usage:
 *   enginex-avdec --check                               exit 0 if stock libav 58/56/3 loads, else 3
 *   enginex-avdec --probe <audio-path>                  print key=value stream metadata to stdout
 *   enginex-avdec --framed <audio-path> [sr=0]          write 40-byte EXA2 header then mono f32le PCM
 *   enginex-avdec --framed-stereo <audio-path> [sr=0]   write 40-byte EXA3 header then L/R f32le PCM (1 ch if mono)
 *   enginex-avdec --stereo <audio-path> [sr=0]          stream raw stereo f32le PCM interleaved L R (mono duped full-level)
 *   enginex-avdec --slice <audio-path> <start> <count>  write 16-byte EXS1 header then s16le PCM
 *   enginex-avdec --worker                              persistent EXW1 decode worker over stdin/stdout
 *   enginex-avdec <audio-path> [target-sr=22050]        stream raw mono f32le PCM (sr=0 keeps native rate)
 */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <errno.h>
#include <inttypes.h>
#include <limits.h>
#include <signal.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include <libavcodec/avcodec.h>
#include <libavformat/avformat.h>
#include <libavutil/avutil.h>
#include <libavutil/channel_layout.h>
#include <libavutil/opt.h>
#include <libswresample/swresample.h>

typedef struct {
    void *h_fmt;
    void *h_cod;
    void *h_utl;
    void *h_swr;

    unsigned (*avformat_version)(void);
    unsigned (*avcodec_version)(void);
    unsigned (*avutil_version)(void);
    unsigned (*swresample_version)(void);

    void (*av_log_set_level)(int);
    int (*avformat_open_input)(AVFormatContext **, const char *, AVInputFormat *, AVDictionary **);
    int (*avformat_find_stream_info)(AVFormatContext *, AVDictionary **);
    int (*av_find_best_stream)(AVFormatContext *, enum AVMediaType, int, int, AVCodec **, int);
    int (*av_read_frame)(AVFormatContext *, AVPacket *);
    int (*av_seek_frame)(AVFormatContext *, int, int64_t, int);
    void (*avformat_close_input)(AVFormatContext **);

    AVCodec *(*avcodec_find_decoder)(enum AVCodecID);
    const char *(*avcodec_get_name)(enum AVCodecID);
    AVCodecContext *(*avcodec_alloc_context3)(const AVCodec *);
    int (*avcodec_parameters_to_context)(AVCodecContext *, const AVCodecParameters *);
    int (*avcodec_open2)(AVCodecContext *, const AVCodec *, AVDictionary **);
    int (*avcodec_send_packet)(AVCodecContext *, const AVPacket *);
    int (*avcodec_receive_frame)(AVCodecContext *, AVFrame *);
    void (*avcodec_flush_buffers)(AVCodecContext *);
    void (*avcodec_free_context)(AVCodecContext **);

    AVPacket *(*av_packet_alloc)(void);
    void (*av_packet_unref)(AVPacket *);
    void (*av_packet_free)(AVPacket **);
    AVFrame *(*av_frame_alloc)(void);
    void (*av_frame_unref)(AVFrame *);
    void (*av_frame_free)(AVFrame **);
    int64_t (*av_get_default_channel_layout)(int);
    int (*av_get_bytes_per_sample)(enum AVSampleFormat);
    int64_t (*av_rescale_q)(int64_t, AVRational, AVRational);

    struct SwrContext *(*swr_alloc_set_opts)(struct SwrContext *, int64_t, enum AVSampleFormat, int,
                                             int64_t, enum AVSampleFormat, int, int, void *);
    int (*swr_init)(struct SwrContext *);
    int (*swr_convert)(struct SwrContext *, uint8_t **, int, const uint8_t **, int);
    int (*swr_get_out_samples)(struct SwrContext *, int);
    void (*swr_free)(struct SwrContext **);
} av_api_t;

static void *dlopen_any(const char *const *names) {
    for (int i = 0; names[i] != NULL; i++) {
        void *h = dlopen(names[i], RTLD_NOW | RTLD_LOCAL);
        if (h) return h;
    }
    return NULL;
}

#define LOAD_SYM(handle, field) do { \
    *(void **)(&api->field) = dlsym((handle), #field); \
    if (!api->field) { \
        fprintf(stderr, "enginex-avdec: missing symbol %s\n", #field); \
        return -1; \
    } \
} while (0)

static int load_av_api(av_api_t *api) {
    memset(api, 0, sizeof(*api));
    static const char *const utl_names[] = {"libavutil.so.56", NULL};
    static const char *const swr_names[] = {"libswresample.so.3", NULL};
    static const char *const cod_names[] = {"libavcodec.so.58", NULL};
    static const char *const fmt_names[] = {"libavformat.so.58", NULL};

    api->h_utl = dlopen_any(utl_names);
    api->h_swr = dlopen_any(swr_names);
    api->h_cod = dlopen_any(cod_names);
    api->h_fmt = dlopen_any(fmt_names);
    if (!api->h_utl || !api->h_swr || !api->h_cod || !api->h_fmt) {
        fprintf(stderr, "enginex-avdec: failed to dlopen stock libav 58/56/3 (%s)\n", dlerror());
        return -1;
    }

    LOAD_SYM(api->h_fmt, avformat_version);
    LOAD_SYM(api->h_cod, avcodec_version);
    LOAD_SYM(api->h_utl, avutil_version);
    LOAD_SYM(api->h_swr, swresample_version);
    if ((api->avformat_version() >> 16) != LIBAVFORMAT_VERSION_MAJOR ||
        (api->avcodec_version() >> 16) != LIBAVCODEC_VERSION_MAJOR ||
        (api->avutil_version() >> 16) != LIBAVUTIL_VERSION_MAJOR ||
        (api->swresample_version() >> 16) != LIBSWRESAMPLE_VERSION_MAJOR) {
        fprintf(stderr, "enginex-avdec: ABI mismatch (got %u/%u/%u/%u, built for %d/%d/%d/%d)\n",
                api->avformat_version() >> 16, api->avcodec_version() >> 16,
                api->avutil_version() >> 16, api->swresample_version() >> 16,
                LIBAVFORMAT_VERSION_MAJOR, LIBAVCODEC_VERSION_MAJOR,
                LIBAVUTIL_VERSION_MAJOR, LIBSWRESAMPLE_VERSION_MAJOR);
        return -1;
    }

    LOAD_SYM(api->h_utl, av_log_set_level);
    LOAD_SYM(api->h_utl, av_frame_alloc);
    LOAD_SYM(api->h_utl, av_frame_unref);
    LOAD_SYM(api->h_utl, av_frame_free);
    LOAD_SYM(api->h_utl, av_get_default_channel_layout);
    LOAD_SYM(api->h_utl, av_get_bytes_per_sample);
    LOAD_SYM(api->h_utl, av_rescale_q);

    LOAD_SYM(api->h_swr, swr_alloc_set_opts);
    LOAD_SYM(api->h_swr, swr_init);
    LOAD_SYM(api->h_swr, swr_convert);
    LOAD_SYM(api->h_swr, swr_get_out_samples);
    LOAD_SYM(api->h_swr, swr_free);

    LOAD_SYM(api->h_cod, avcodec_find_decoder);
    LOAD_SYM(api->h_cod, avcodec_get_name);
    LOAD_SYM(api->h_cod, avcodec_alloc_context3);
    LOAD_SYM(api->h_cod, avcodec_parameters_to_context);
    LOAD_SYM(api->h_cod, avcodec_open2);
    LOAD_SYM(api->h_cod, avcodec_send_packet);
    LOAD_SYM(api->h_cod, avcodec_receive_frame);
    LOAD_SYM(api->h_cod, avcodec_flush_buffers);
    LOAD_SYM(api->h_cod, avcodec_free_context);
    LOAD_SYM(api->h_cod, av_packet_alloc);
    LOAD_SYM(api->h_cod, av_packet_unref);
    LOAD_SYM(api->h_cod, av_packet_free);

    LOAD_SYM(api->h_fmt, avformat_open_input);
    LOAD_SYM(api->h_fmt, avformat_find_stream_info);
    LOAD_SYM(api->h_fmt, av_find_best_stream);
    LOAD_SYM(api->h_fmt, av_read_frame);
    LOAD_SYM(api->h_fmt, av_seek_frame);
    LOAD_SYM(api->h_fmt, avformat_close_input);
    return 0;
}

static void put_le32(uint8_t *dst, uint32_t v) {
    dst[0] = (uint8_t)(v & 0xffU);
    dst[1] = (uint8_t)((v >> 8) & 0xffU);
    dst[2] = (uint8_t)((v >> 16) & 0xffU);
    dst[3] = (uint8_t)((v >> 24) & 0xffU);
}

static uint32_t get_le32(const uint8_t *src) {
    return (uint32_t)src[0] | ((uint32_t)src[1] << 8) |
           ((uint32_t)src[2] << 16) | ((uint32_t)src[3] << 24);
}

enum {
    WORKER_DATA_CHUNK = 65536,
    WORKER_OUT_CAP_RESET = 262144
};

typedef struct {
    int worker_mode;
    int dup_mono; /* CLI --stereo on mono source: write (v, v) pairs without swr -3 dB pan law */
    int io_failed;
    char err_msg[512];
    uint8_t *wbuf;
    size_t wlen;
    size_t wcap;
} pcm_sink_t;

static void sink_set_err(pcm_sink_t *sink, const char *fmt, ...) {
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(sink->err_msg, sizeof(sink->err_msg), fmt, ap);
    va_end(ap);
    if (!sink->worker_mode) {
        fprintf(stderr, "%s\n", sink->err_msg);
    }
}

static int sink_write_frame(pcm_sink_t *sink, uint8_t type, const void *payload, uint32_t len) {
    uint8_t fh[5];
    fh[0] = type;
    put_le32(fh + 1, len);
    if (fwrite(fh, 1, sizeof(fh), stdout) != sizeof(fh)) {
        sink->io_failed = 1;
        return -1;
    }
    if (len > 0 && fwrite(payload, 1, (size_t)len, stdout) != (size_t)len) {
        sink->io_failed = 1;
        return -1;
    }
    return 0;
}

static int sink_flush_data(pcm_sink_t *sink) {
    if (!sink->worker_mode || sink->wlen == 0) return 0;
    if (sink_write_frame(sink, 'D', sink->wbuf, (uint32_t)sink->wlen) != 0) {
        sink->wlen = 0;
        return -1;
    }
    sink->wlen = 0;
    return 0;
}

static int sink_write_header(pcm_sink_t *sink, const uint8_t *hdr, size_t len) {
    if (sink->worker_mode) {
        if (sink_write_frame(sink, 'H', hdr, (uint32_t)len) != 0) return -1;
        if (fflush(stdout) != 0) {
            sink->io_failed = 1;
            return -1;
        }
        return 0;
    }
    if (fwrite(hdr, 1, len, stdout) != len) {
        sink->io_failed = 1;
        return -1;
    }
    return 0;
}

static int sink_write_pcm(pcm_sink_t *sink, const void *data, size_t nbytes) {
    if (nbytes == 0) return 0;
    if (!sink->worker_mode) {
        if (sink->dup_mono) {
            const float *src = (const float *)data;
            size_t total = nbytes / sizeof(float);
            float pair[2 * 1024];
            size_t i = 0;
            while (i < total) {
                size_t chunk = total - i > 1024 ? 1024 : total - i;
                for (size_t k = 0; k < chunk; k++) {
                    pair[2 * k] = src[i + k];
                    pair[2 * k + 1] = src[i + k];
                }
                if (fwrite(pair, sizeof(float) * 2U, chunk, stdout) != chunk) {
                    sink->io_failed = 1;
                    return -1;
                }
                i += chunk;
            }
            return 0;
        }
        if (fwrite(data, 1, nbytes, stdout) != nbytes) {
            sink->io_failed = 1;
            return -1;
        }
        return 0;
    }
    const uint8_t *p = (const uint8_t *)data;
    size_t rem = nbytes;
    if (sink->wlen > 0) {
        size_t space = sink->wcap - sink->wlen;
        if (rem < space) {
            memcpy(sink->wbuf + sink->wlen, p, rem);
            sink->wlen += rem;
            return 0;
        }
        memcpy(sink->wbuf + sink->wlen, p, space);
        sink->wlen = sink->wcap;
        p += space;
        rem -= space;
        if (sink_flush_data(sink) != 0) return -1;
    }
    while (rem >= sink->wcap) {
        if (sink_write_frame(sink, 'D', p, (uint32_t)sink->wcap) != 0) return -1;
        p += sink->wcap;
        rem -= sink->wcap;
    }
    if (rem > 0) {
        memcpy(sink->wbuf, p, rem);
        sink->wlen = rem;
    }
    return 0;
}

static int sink_finish_ok(pcm_sink_t *sink) {
    if (sink->worker_mode) {
        if (sink_flush_data(sink) != 0) return -1;
        if (sink_write_frame(sink, 'E', NULL, 0) != 0) return -1;
        if (fflush(stdout) != 0) {
            sink->io_failed = 1;
            return -1;
        }
        return 0;
    }
    if (fflush(stdout) != 0) {
        sink->io_failed = 1;
        return -1;
    }
    return 0;
}

static int sink_finish_err(pcm_sink_t *sink) {
    if (!sink->worker_mode || sink->io_failed) return -1;
    sink->wlen = 0;
    const char *msg = sink->err_msg[0] ? sink->err_msg : "enginex-avdec: decode failed";
    uint32_t mlen = (uint32_t)strlen(msg);
    if (sink_write_frame(sink, 'X', msg, mlen) != 0 || fflush(stdout) != 0) {
        sink->io_failed = 1;
        return -1;
    }
    return 0;
}

static int realloc_out_floats(float **out_buf, int *out_cap, int need_frames, int out_channels) {
    if (need_frames > (16 << 20)) return -1;
    size_t total_floats = (size_t)need_frames * (size_t)out_channels;
    if (total_floats > (size_t)*out_cap) {
        if (total_floats > (size_t)INT32_MAX / sizeof(float)) return -1;
        float *nb = (float *)realloc(*out_buf, total_floats * sizeof(float));
        if (!nb) return -1;
        *out_buf = nb;
        *out_cap = (int)total_floats;
    }
    return 0;
}

static int ensure_swr(const av_api_t *api, struct SwrContext **swr_p,
                      uint64_t out_layout, int target_sr,
                      int64_t in_layout, enum AVSampleFormat in_fmt, int in_sr) {
    if (*swr_p) return 0;
    struct SwrContext *swr = api->swr_alloc_set_opts(
        NULL,
        (int64_t)out_layout, AV_SAMPLE_FMT_FLT, target_sr,
        in_layout, in_fmt, in_sr,
        0, NULL
    );
    if (!swr || api->swr_init(swr) < 0) {
        if (swr) api->swr_free(&swr);
        return -1;
    }
    *swr_p = swr;
    return 0;
}

static int emit_converted(av_api_t *api, struct SwrContext *swr,
                          const uint8_t **in_data, int in_samples,
                          int out_channels, float **out_buf, int *out_cap,
                          pcm_sink_t *sink) {
    int est = api->swr_get_out_samples(swr, in_samples);
    if (est < 0) return -1;
    int need = est + 256;
    if (need < 16384) need = 16384;
    if (realloc_out_floats(out_buf, out_cap, need, out_channels) != 0) return -1;
    uint8_t *dst[1] = {(uint8_t *)(*out_buf)};
    int got = api->swr_convert(swr, dst, need, in_data, in_samples);
    if (got < 0) return -1;
    if (got > 0) {
        if (sink_write_pcm(sink, *out_buf, sizeof(float) * (size_t)out_channels * (size_t)got) != 0) {
            return -1;
        }
    }
    return got;
}

/* Native-rate frames cannot produce more samples than the input frame plus the
 * resampler's small delay. Fast-path common 1ch/2ch sample formats without
 * touching swr_convert (or allocating SwrContext) when no resampling or format
 * switching has occurred. */
static int emit_converted_native_rate(av_api_t *api, struct SwrContext **swr_p,
                                      uint64_t out_layout,
                                      const AVFrame *frame,
                                      enum AVSampleFormat expected_fmt,
                                      int in_channels, int64_t in_layout,
                                      int target_sr, int out_channels,
                                      float **out_buf, int *out_cap,
                                      int *used_swr, pcm_sink_t *sink) {
    int n = frame->nb_samples;
    if (n <= 0) return 0;

    if (!*used_swr &&
        frame->sample_rate == target_sr &&
        frame->channels == in_channels &&
        frame->format == (int)expected_fmt &&
        (in_channels == 1 || (in_channels == 2 && (uint64_t)in_layout == AV_CH_LAYOUT_STEREO))) {
        static const float k_sqrt1_2_f = 0.70710678118654752440f;
        static const double k_sqrt1_2_d = 0.70710678118654752440;
        switch (expected_fmt) {
        case AV_SAMPLE_FMT_FLT: {
            const float *src = (const float *)frame->data[0];
            if (in_channels == out_channels) {
                size_t total = (size_t)n * (size_t)out_channels;
                return sink_write_pcm(sink, src, total * sizeof(float)) == 0 ? n : -1;
            }
            if (realloc_out_floats(out_buf, out_cap, n, 1) != 0) return -1;
            float *dst = *out_buf;
            for (int i = 0; i < n; i++) {
                dst[i] = k_sqrt1_2_f * src[i * 2] + k_sqrt1_2_f * src[i * 2 + 1];
            }
            return sink_write_pcm(sink, dst, (size_t)n * sizeof(float)) == 0 ? n : -1;
        }
        case AV_SAMPLE_FMT_FLTP: {
            const float *ch0 = (const float *)frame->extended_data[0];
            if (in_channels == 1) {
                return sink_write_pcm(sink, ch0, (size_t)n * sizeof(float)) == 0 ? n : -1;
            }
            const float *ch1 = (const float *)frame->extended_data[1];
            if (realloc_out_floats(out_buf, out_cap, n, out_channels) != 0) return -1;
            float *dst = *out_buf;
            if (out_channels == 1) {
                for (int i = 0; i < n; i++) {
                    dst[i] = k_sqrt1_2_f * ch0[i] + k_sqrt1_2_f * ch1[i];
                }
                return sink_write_pcm(sink, dst, (size_t)n * sizeof(float)) == 0 ? n : -1;
            }
            for (int i = 0; i < n; i++) {
                dst[i * 2] = ch0[i];
                dst[i * 2 + 1] = ch1[i];
            }
            size_t total = (size_t)n * 2U;
            return sink_write_pcm(sink, dst, total * sizeof(float)) == 0 ? n : -1;
        }
        case AV_SAMPLE_FMT_S16: {
            const int16_t *src = (const int16_t *)frame->data[0];
            if (realloc_out_floats(out_buf, out_cap, n, out_channels) != 0) return -1;
            float *dst = *out_buf;
            if (in_channels == 1) {
                const float k = 1.0f / 32768.0f;
                for (int i = 0; i < n; i++) dst[i] = (float)src[i] * k;
                return sink_write_pcm(sink, dst, (size_t)n * sizeof(float)) == 0 ? n : -1;
            }
            if (out_channels == 1) {
                const float k = k_sqrt1_2_f / 32768.0f;
                for (int i = 0; i < n; i++) {
                    dst[i] = (float)((int32_t)src[i * 2] + (int32_t)src[i * 2 + 1]) * k;
                }
                return sink_write_pcm(sink, dst, (size_t)n * sizeof(float)) == 0 ? n : -1;
            }
            const float k = 1.0f / 32768.0f;
            size_t total = (size_t)n * 2U;
            for (size_t i = 0; i < total; i++) dst[i] = (float)src[i] * k;
            return sink_write_pcm(sink, dst, total * sizeof(float)) == 0 ? n : -1;
        }
        case AV_SAMPLE_FMT_S16P: {
            const int16_t *ch0 = (const int16_t *)frame->extended_data[0];
            if (realloc_out_floats(out_buf, out_cap, n, out_channels) != 0) return -1;
            float *dst = *out_buf;
            if (in_channels == 1) {
                const float k = 1.0f / 32768.0f;
                for (int i = 0; i < n; i++) dst[i] = (float)ch0[i] * k;
                return sink_write_pcm(sink, dst, (size_t)n * sizeof(float)) == 0 ? n : -1;
            }
            const int16_t *ch1 = (const int16_t *)frame->extended_data[1];
            if (out_channels == 1) {
                const float k = k_sqrt1_2_f / 32768.0f;
                for (int i = 0; i < n; i++) {
                    dst[i] = (float)((int32_t)ch0[i] + (int32_t)ch1[i]) * k;
                }
                return sink_write_pcm(sink, dst, (size_t)n * sizeof(float)) == 0 ? n : -1;
            }
            const float k = 1.0f / 32768.0f;
            for (int i = 0; i < n; i++) {
                dst[i * 2] = (float)ch0[i] * k;
                dst[i * 2 + 1] = (float)ch1[i] * k;
            }
            size_t total = (size_t)n * 2U;
            return sink_write_pcm(sink, dst, total * sizeof(float)) == 0 ? n : -1;
        }
        case AV_SAMPLE_FMT_S32: {
            const int32_t *src = (const int32_t *)frame->data[0];
            if (realloc_out_floats(out_buf, out_cap, n, out_channels) != 0) return -1;
            float *dst = *out_buf;
            if (in_channels == 1) {
                const double k = 1.0 / 2147483648.0;
                for (int i = 0; i < n; i++) dst[i] = (float)((double)src[i] * k);
                return sink_write_pcm(sink, dst, (size_t)n * sizeof(float)) == 0 ? n : -1;
            }
            if (out_channels == 1) {
                const double k = k_sqrt1_2_d / 2147483648.0;
                for (int i = 0; i < n; i++) {
                    dst[i] = (float)(((double)src[i * 2] + (double)src[i * 2 + 1]) * k);
                }
                return sink_write_pcm(sink, dst, (size_t)n * sizeof(float)) == 0 ? n : -1;
            }
            const double k = 1.0 / 2147483648.0;
            size_t total = (size_t)n * 2U;
            for (size_t i = 0; i < total; i++) dst[i] = (float)((double)src[i] * k);
            return sink_write_pcm(sink, dst, total * sizeof(float)) == 0 ? n : -1;
        }
        case AV_SAMPLE_FMT_S32P: {
            const int32_t *ch0 = (const int32_t *)frame->extended_data[0];
            if (realloc_out_floats(out_buf, out_cap, n, out_channels) != 0) return -1;
            float *dst = *out_buf;
            if (in_channels == 1) {
                const double k = 1.0 / 2147483648.0;
                for (int i = 0; i < n; i++) dst[i] = (float)((double)ch0[i] * k);
                return sink_write_pcm(sink, dst, (size_t)n * sizeof(float)) == 0 ? n : -1;
            }
            const int32_t *ch1 = (const int32_t *)frame->extended_data[1];
            if (out_channels == 1) {
                const double k = k_sqrt1_2_d / 2147483648.0;
                for (int i = 0; i < n; i++) {
                    dst[i] = (float)(((double)ch0[i] + (double)ch1[i]) * k);
                }
                return sink_write_pcm(sink, dst, (size_t)n * sizeof(float)) == 0 ? n : -1;
            }
            const double k = 1.0 / 2147483648.0;
            for (int i = 0; i < n; i++) {
                dst[i * 2] = (float)((double)ch0[i] * k);
                dst[i * 2 + 1] = (float)((double)ch1[i] * k);
            }
            size_t total = (size_t)n * 2U;
            return sink_write_pcm(sink, dst, total * sizeof(float)) == 0 ? n : -1;
        }
        default:
            break;
        }
    }

    int64_t f_layout = frame->channel_layout ? (int64_t)frame->channel_layout
                     : (frame->channels > 0 ? api->av_get_default_channel_layout(frame->channels) : in_layout);
    if (f_layout == 0) f_layout = in_layout;
    enum AVSampleFormat f_fmt = (frame->format >= 0) ? (enum AVSampleFormat)frame->format : expected_fmt;
    int f_sr = (frame->sample_rate > 0) ? frame->sample_rate : target_sr;
    if (ensure_swr(api, swr_p, out_layout, target_sr, f_layout, f_fmt, f_sr) != 0) {
        sink_set_err(sink, "enginex-avdec: swr_init failed");
        return -1;
    }
    *used_swr = 1;
    int need = n + 256;
    if (need < 16384) need = 16384;
    if (realloc_out_floats(out_buf, out_cap, need, out_channels) != 0) return -1;
    uint8_t *dst[1] = {(uint8_t *)(*out_buf)};
    int got = api->swr_convert(*swr_p, dst, need, (const uint8_t **)frame->extended_data, n);
    if (got < 0) return -1;
    if (got > 0 && sink_write_pcm(sink, *out_buf, sizeof(float) * (size_t)out_channels * (size_t)got) != 0) {
        return -1;
    }
    return got;
}

/* Advisory output-frame count, not a decode limit. Use double arithmetic
 * because stock armhf compilers do not support __int128. */
static double audio_duration(const AVFormatContext *fmt, int stream_idx) {
    const AVStream *st = fmt->streams[stream_idx];
    if (st->duration > 0 && st->time_base.num > 0 && st->time_base.den > 0) {
        return (double)st->duration * st->time_base.num / st->time_base.den;
    }
    return fmt->duration > 0 ? (double)fmt->duration / AV_TIME_BASE : 0.0;
}

static uint64_t total_frames_hint(double seconds, int rate) {
    const uint64_t cap = UINT64_C(1) << 48;
    if (!(seconds > 0.0 && seconds <= 1e7) || rate <= 0) return 0;
    double estimate = seconds * rate + 0.5;
    return estimate >= (double)cap ? cap : (uint64_t)estimate;
}

static int parse_target_sr(const char *s, int *out_sr) {
    char *end = NULL;
    long v = strtol(s, &end, 10);
    if (!s[0] || !end || *end != '\0' || v < 0 || v > 384000) return -1;
    if (v != 0 && v < 8000) return -1;
    *out_sr = (int)v;
    return 0;
}

static int parse_nonneg_i64(const char *s, int64_t *out) {
    if (!s || !s[0] || s[0] == '-' || s[0] == '+' || s[0] == ' ') return -1;
    errno = 0;
    char *end = NULL;
    long long v = strtoll(s, &end, 10);
    if (errno != 0 || !end || *end != '\0' || v < 0) return -1;
    *out = (int64_t)v;
    return 0;
}

static int realloc_slice_s16(int16_t **buf, int *cap, int need_frames, int out_channels) {
    if (need_frames > (16 << 20)) return -1;
    size_t total_samples = (size_t)need_frames * (size_t)out_channels;
    if (total_samples > (size_t)*cap) {
        if (total_samples > (size_t)INT32_MAX / sizeof(int16_t)) return -1;
        int16_t *nb = (int16_t *)realloc(*buf, total_samples * sizeof(int16_t));
        if (!nb) return -1;
        *buf = nb;
        *cap = (int)total_samples;
    }
    return 0;
}

static int slice_convert_copy(av_api_t *api, struct SwrContext *swr,
                              const uint8_t **in_data, int in_samples,
                              int out_channels, int16_t **conv_buf, int *conv_cap,
                              int16_t *pcm, int64_t slice_start, int64_t slice_end,
                              int64_t *cur_frame, int64_t *max_written) {
    int need = in_samples + 256;
    if (need < 16384) need = 16384;
    if (realloc_slice_s16(conv_buf, conv_cap, need, out_channels) != 0) return -1;
    uint8_t *dst[1] = {(uint8_t *)(*conv_buf)};
    int got = api->swr_convert(swr, dst, need, in_data, in_samples);
    if (got < 0) return -1;
    if (got > 0) {
        int64_t cs = *cur_frame;
        int64_t ce = cs + (int64_t)got;
        if (ce > slice_start && cs < slice_end) {
            int64_t lo = (cs > slice_start) ? cs : slice_start;
            int64_t hi = (ce < slice_end) ? ce : slice_end;
            size_t src_off = (size_t)(lo - cs) * (size_t)out_channels;
            size_t dst_off = (size_t)(lo - slice_start) * (size_t)out_channels;
            size_t copy_samples = (size_t)(hi - lo) * (size_t)out_channels;
            memcpy(pcm + dst_off, (*conv_buf) + src_off, copy_samples * sizeof(int16_t));
            if (hi - slice_start > *max_written) *max_written = hi - slice_start;
        }
        *cur_frame = ce;
    }
    return got;
}

static int run_slice_mode(av_api_t *api, AVFormatContext *fmt, int stream_idx,
                          AVCodecContext *ctx, int64_t in_layout,
                          int64_t slice_start, int64_t slice_count) {
    int sr = ctx->sample_rate;
    int out_channels = (ctx->channels >= 2) ? 2 : 1;
    uint64_t out_layout = (out_channels == 2) ? AV_CH_LAYOUT_STEREO : AV_CH_LAYOUT_MONO;
    if ((uint64_t)slice_count > SIZE_MAX / ((size_t)out_channels * sizeof(int16_t))) {
        fprintf(stderr, "enginex-avdec: slice buffer overflow\n");
        return 1;
    }
    int16_t *pcm = (int16_t *)calloc((size_t)slice_count * (size_t)out_channels, sizeof(int16_t));
    if (!pcm) {
        fprintf(stderr, "enginex-avdec: slice calloc failed\n");
        return 1;
    }
    struct SwrContext *swr = api->swr_alloc_set_opts(
        NULL,
        (int64_t)out_layout, AV_SAMPLE_FMT_S16, sr,
        in_layout, ctx->sample_fmt, sr,
        0, NULL
    );
    if (!swr || api->swr_init(swr) < 0) {
        fprintf(stderr, "enginex-avdec: swr_init failed\n");
        if (swr) api->swr_free(&swr);
        free(pcm);
        return 1;
    }
    AVPacket *pkt = api->av_packet_alloc();
    AVFrame *frame = api->av_frame_alloc();
    if (!pkt || !frame) {
        if (frame) api->av_frame_free(&frame);
        if (pkt) api->av_packet_free(&pkt);
        api->swr_free(&swr);
        free(pcm);
        return 1;
    }

    AVStream *st = fmt->streams[stream_idx];
    int64_t base_ts = (st->start_time != AV_NOPTS_VALUE) ? st->start_time : 0;
    AVRational sample_tb = {1, sr};
    int64_t slice_end = slice_start + slice_count;
    int64_t max_written = 0;
    int16_t *conv_buf = NULL;
    int conv_cap = 0;
    int rc = 0;

    for (int pass = 0; pass < 2; pass++) {
        int need_first_pts = 0;
        int fallback_seq = 0;
        int64_t cur_frame = 0;
        if (pass == 0 && slice_start > 2 * (int64_t)sr) {
            int64_t seek_frame = slice_start - (int64_t)sr;
            int64_t seek_ts = base_ts + api->av_rescale_q(seek_frame, sample_tb, st->time_base);
            if (api->av_seek_frame(fmt, stream_idx, seek_ts, AVSEEK_FLAG_BACKWARD) >= 0) {
                api->avcodec_flush_buffers(ctx);
                need_first_pts = 1;
            } else if (api->av_seek_frame(fmt, stream_idx, base_ts, AVSEEK_FLAG_BACKWARD) < 0) {
                rc = 1;
                break;
            } else {
                api->avcodec_flush_buffers(ctx);
            }
        }

        int read_ret = 0;
        while (rc == 0 && !fallback_seq && cur_frame < slice_end &&
               (read_ret = api->av_read_frame(fmt, pkt)) >= 0) {
            if (pkt->stream_index == stream_idx) {
                for (;;) {
                    int sret = api->avcodec_send_packet(ctx, pkt);
                    int drained = 0;
                    if (sret >= 0 || sret == AVERROR(EAGAIN)) {
                        while (api->avcodec_receive_frame(ctx, frame) >= 0) {
                            drained = 1;
                            if (need_first_pts) {
                                int64_t pts = (frame->pts != AV_NOPTS_VALUE) ? frame->pts
                                    : (pkt->pts != AV_NOPTS_VALUE ? pkt->pts : pkt->dts);
                                if (pts == AV_NOPTS_VALUE) {
                                    fallback_seq = 1;
                                    api->av_frame_unref(frame);
                                    break;
                                }
                                int64_t pos = api->av_rescale_q(pts - base_ts, st->time_base, sample_tb);
                                if (pos < 0) pos = 0;
                                if (pos > slice_start) {
                                    fallback_seq = 1;
                                    api->av_frame_unref(frame);
                                    break;
                                }
                                cur_frame = pos;
                                need_first_pts = 0;
                            }
                            if (slice_convert_copy(api, swr, (const uint8_t **)frame->extended_data,
                                                   frame->nb_samples, out_channels,
                                                   &conv_buf, &conv_cap, pcm,
                                                   slice_start, slice_end, &cur_frame, &max_written) < 0) {
                                rc = 1;
                                api->av_frame_unref(frame);
                                break;
                            }
                            api->av_frame_unref(frame);
                            if (cur_frame >= slice_end) break;
                        }
                    }
                    if (rc != 0 || fallback_seq || cur_frame >= slice_end) break;
                    if (sret == AVERROR(EAGAIN)) {
                        if (!drained) {
                            fprintf(stderr, "enginex-avdec: decoder stalled on EAGAIN\n");
                            rc = 1;
                            break;
                        }
                        continue;
                    }
                    break;
                }
            }
            api->av_packet_unref(pkt);
        }

        if (rc == 0 && !fallback_seq && cur_frame < slice_end && read_ret != AVERROR_EOF) {
            fprintf(stderr, "enginex-avdec: read failed (%d)\n", read_ret);
            rc = 1;
        }
        if (rc == 0 && !fallback_seq && cur_frame < slice_end) {
            api->avcodec_send_packet(ctx, NULL);
            while (cur_frame < slice_end && api->avcodec_receive_frame(ctx, frame) >= 0) {
                if (need_first_pts) {
                    if (frame->pts == AV_NOPTS_VALUE) {
                        fallback_seq = 1;
                        api->av_frame_unref(frame);
                        break;
                    }
                    int64_t pos = api->av_rescale_q(frame->pts - base_ts, st->time_base, sample_tb);
                    if (pos < 0) pos = 0;
                    if (pos > slice_start) {
                        fallback_seq = 1;
                        api->av_frame_unref(frame);
                        break;
                    }
                    cur_frame = pos;
                    need_first_pts = 0;
                }
                if (slice_convert_copy(api, swr, (const uint8_t **)frame->extended_data,
                                       frame->nb_samples, out_channels,
                                       &conv_buf, &conv_cap, pcm,
                                       slice_start, slice_end, &cur_frame, &max_written) < 0) {
                    rc = 1;
                    api->av_frame_unref(frame);
                    break;
                }
                api->av_frame_unref(frame);
            }
        }
        if (rc == 0 && !fallback_seq && cur_frame < slice_end) {
            for (;;) {
                int got = slice_convert_copy(api, swr, NULL, 0, out_channels,
                                             &conv_buf, &conv_cap, pcm,
                                             slice_start, slice_end, &cur_frame, &max_written);
                if (got < 0) { rc = 1; break; }
                if (got == 0 || cur_frame >= slice_end) break;
            }
        }
        if (!fallback_seq || rc != 0) break;
        if (pass == 0) {
            if (api->av_seek_frame(fmt, stream_idx, base_ts, AVSEEK_FLAG_BACKWARD) < 0) {
                rc = 1;
                break;
            }
            api->avcodec_flush_buffers(ctx);
            max_written = 0;
            memset(pcm, 0, (size_t)slice_count * (size_t)out_channels * sizeof(int16_t));
        }
    }

    if (rc == 0) {
        uint8_t hdr[16];
        memcpy(hdr, "EXS1", 4);
        put_le32(hdr + 4, (uint32_t)sr);
        put_le32(hdr + 8, (uint32_t)out_channels);
        put_le32(hdr + 12, (uint32_t)max_written);
        if (fwrite(hdr, 1, sizeof(hdr), stdout) != sizeof(hdr)) rc = 1;
        if (rc == 0 && max_written > 0 &&
            fwrite(pcm, sizeof(int16_t) * (size_t)out_channels, (size_t)max_written, stdout) != (size_t)max_written) {
            rc = 1;
        }
        if (rc == 0 && fflush(stdout) != 0) rc = 1;
    }

    free(conv_buf);
    api->av_frame_free(&frame);
    api->av_packet_free(&pkt);
    api->swr_free(&swr);
    free(pcm);
    return rc;
}

static int decode_audio_request(av_api_t *api, const char *path, int req_target_sr,
                                int framed_mode, int stereo_mode, pcm_sink_t *sink,
                                AVPacket *pkt, AVFrame *frame,
                                float **out_buf, int *out_cap) {
    AVFormatContext *fmt = NULL;
    if (api->avformat_open_input(&fmt, path, NULL, NULL) < 0) {
        sink_set_err(sink, "enginex-avdec: open failed: %s", path);
        return sink_finish_err(sink);
    }
    if (api->avformat_find_stream_info(fmt, NULL) < 0) {
        sink_set_err(sink, "enginex-avdec: find_stream_info failed");
        api->avformat_close_input(&fmt);
        return sink_finish_err(sink);
    }
    AVCodec *dec = NULL;
    int stream_idx = api->av_find_best_stream(fmt, AVMEDIA_TYPE_AUDIO, -1, -1, &dec, 0);
    if (stream_idx < 0) {
        sink_set_err(sink, "enginex-avdec: no audio stream found");
        api->avformat_close_input(&fmt);
        return sink_finish_err(sink);
    }
    AVCodecParameters *par = fmt->streams[stream_idx]->codecpar;
    if (!dec) dec = api->avcodec_find_decoder(par->codec_id);
    if (!dec) {
        sink_set_err(sink, "enginex-avdec: decoder not found");
        api->avformat_close_input(&fmt);
        return sink_finish_err(sink);
    }
    AVCodecContext *ctx = api->avcodec_alloc_context3(dec);
    if (!ctx || api->avcodec_parameters_to_context(ctx, par) < 0 || api->avcodec_open2(ctx, dec, NULL) < 0) {
        sink_set_err(sink, "enginex-avdec: codec open failed");
        if (ctx) api->avcodec_free_context(&ctx);
        api->avformat_close_input(&fmt);
        return sink_finish_err(sink);
    }
    if (ctx->sample_rate < 8000 || ctx->sample_rate > 384000 || ctx->channels < 1 || ctx->channels > 32) {
        sink_set_err(sink, "enginex-avdec: invalid stream params sr=%d ch=%d", ctx->sample_rate, ctx->channels);
        api->avcodec_free_context(&ctx);
        api->avformat_close_input(&fmt);
        return sink_finish_err(sink);
    }

    int64_t in_layout = ctx->channel_layout ? (int64_t)ctx->channel_layout : api->av_get_default_channel_layout(ctx->channels);
    if (in_layout == 0) {
        sink_set_err(sink, "enginex-avdec: unsupported channel layout for %d channels", ctx->channels);
        api->avcodec_free_context(&ctx);
        api->avformat_close_input(&fmt);
        return sink_finish_err(sink);
    }

    int bits = par->bits_per_raw_sample;
    if (bits <= 0) bits = par->bits_per_coded_sample;
    if (bits <= 0) bits = api->av_get_bytes_per_sample(ctx->sample_fmt) * 8;
    if (bits <= 0) bits = 16;
    const char *codec_name = api->avcodec_get_name(par->codec_id);
    if (!codec_name) codec_name = "unknown";

    int target_sr = (req_target_sr == 0) ? ctx->sample_rate : req_target_sr;
    const double dur_s = audio_duration(fmt, stream_idx);
    const uint64_t total_frames = total_frames_hint(dur_s, target_sr);
    int out_channels = (stereo_mode && ctx->channels >= 2) ? 2 : 1;
    uint64_t out_layout = (out_channels == 2) ? AV_CH_LAYOUT_STEREO : AV_CH_LAYOUT_MONO;
    sink->dup_mono = (!sink->worker_mode && !framed_mode && stereo_mode && ctx->channels == 1) ? 1 : 0;

    struct SwrContext *swr = NULL;
    int used_swr = (target_sr != ctx->sample_rate);
    if (used_swr) {
        if (ensure_swr(api, &swr, out_layout, target_sr, in_layout, ctx->sample_fmt, ctx->sample_rate) != 0) {
            sink_set_err(sink, "enginex-avdec: swr_init failed");
            api->avcodec_free_context(&ctx);
            api->avformat_close_input(&fmt);
            return sink_finish_err(sink);
        }
    }

    if (framed_mode) {
        uint8_t hdr[40];
        memset(hdr, 0, sizeof(hdr));
        memcpy(hdr, stereo_mode ? "EXA3" : "EXA2", 4);
        put_le32(hdr + 4, (uint32_t)target_sr);
        put_le32(hdr + 8, (uint32_t)ctx->channels);
        put_le32(hdr + 12, (uint32_t)bits);
        size_t clen = strlen(codec_name);
        if (clen > 15) clen = 15;
        memcpy(hdr + 16, codec_name, clen);
        put_le32(hdr + 32, (uint32_t)total_frames);
        put_le32(hdr + 36, (uint32_t)(total_frames >> 32));
        if (sink_write_header(sink, hdr, sizeof(hdr)) != 0) {
            if (swr) api->swr_free(&swr);
            api->avcodec_free_context(&ctx);
            api->avformat_close_input(&fmt);
            return sink_finish_err(sink);
        }
    }

    int rc = 0;
    const enum AVSampleFormat expected_fmt = ctx->sample_fmt;
    const int in_channels = ctx->channels;

    int read_ret;
    while ((read_ret = api->av_read_frame(fmt, pkt)) >= 0) {
        if (pkt->stream_index == stream_idx) {
            for (;;) {
                int sret = api->avcodec_send_packet(ctx, pkt);
                int drained = 0;
                if (sret >= 0 || sret == AVERROR(EAGAIN)) {
                    while (api->avcodec_receive_frame(ctx, frame) >= 0) {
                        drained = 1;
                        int emitted = !used_swr
                            ? emit_converted_native_rate(api, &swr, out_layout, frame, expected_fmt, in_channels, in_layout, target_sr, out_channels, out_buf, out_cap, &used_swr, sink)
                            : emit_converted(api, swr, (const uint8_t **)frame->extended_data, frame->nb_samples, out_channels, out_buf, out_cap, sink);
                        api->av_frame_unref(frame);
                        if (emitted < 0) {
                            rc = 1;
                            break;
                        }
                    }
                }
                if (rc != 0) break;
                if (sret == AVERROR(EAGAIN)) {
                    if (!drained) {
                        sink_set_err(sink, "enginex-avdec: decoder stalled on EAGAIN");
                        rc = 1;
                        break;
                    }
                    continue;
                }
                break;
            }
        }
        api->av_packet_unref(pkt);
        if (rc != 0) break;
    }
    if (rc == 0 && read_ret != AVERROR_EOF) {
        sink_set_err(sink, "enginex-avdec: read failed (%d)", read_ret);
        rc = 1;
    }

    if (rc == 0) {
        api->avcodec_send_packet(ctx, NULL);
        while (api->avcodec_receive_frame(ctx, frame) >= 0) {
            int emitted = !used_swr
                ? emit_converted_native_rate(api, &swr, out_layout, frame, expected_fmt, in_channels, in_layout, target_sr, out_channels, out_buf, out_cap, &used_swr, sink)
                : emit_converted(api, swr, (const uint8_t **)frame->extended_data, frame->nb_samples, out_channels, out_buf, out_cap, sink);
            api->av_frame_unref(frame);
            if (emitted < 0) {
                rc = 1;
                break;
            }
        }
    }
    if (rc == 0 && used_swr && swr) {
        for (;;) {
            int got = emit_converted(api, swr, NULL, 0, out_channels, out_buf, out_cap, sink);
            if (got < 0) { rc = 1; break; }
            if (got == 0) break;
        }
    }

    if (swr) api->swr_free(&swr);
    api->avcodec_free_context(&ctx);
    api->avformat_close_input(&fmt);

    if (rc == 0) {
        if (sink_finish_ok(sink) != 0) return -1;
        return 0;
    }
    return sink_finish_err(sink);
}

static int run_worker_mode(av_api_t *api) {
    static char worker_stdout_buf[262144];
    static char worker_stdin_buf[65536];
    static uint8_t worker_data_buf[WORKER_DATA_CHUNK];
    signal(SIGPIPE, SIG_IGN);
    setvbuf(stdout, worker_stdout_buf, _IOFBF, sizeof(worker_stdout_buf));
    setvbuf(stdin, worker_stdin_buf, _IOFBF, sizeof(worker_stdin_buf));

    AVPacket *pkt = api->av_packet_alloc();
    AVFrame *frame = api->av_frame_alloc();
    if (!pkt || !frame) {
        if (frame) api->av_frame_free(&frame);
        if (pkt) api->av_packet_free(&pkt);
        return 1;
    }

    static const uint8_t ready[8] = {'E', 'X', 'W', '1', 1, 0, 0, 0};
    if (fwrite(ready, 1, sizeof(ready), stdout) != sizeof(ready) || fflush(stdout) != 0) {
        api->av_frame_free(&frame);
        api->av_packet_free(&pkt);
        return 1;
    }

    float *out_buf = NULL;
    int out_cap = 0;
    int exit_rc = 0;

    for (;;) {
        uint8_t req_hdr[16];
        size_t n = fread(req_hdr, 1, sizeof(req_hdr), stdin);
        if (n == 0 && feof(stdin)) {
            break;
        }
        if (n != sizeof(req_hdr) || memcmp(req_hdr, "REQ1", 4) != 0) {
            exit_rc = 1;
            break;
        }
        uint32_t flags = get_le32(req_hdr + 4);
        uint32_t target_sr_u32 = get_le32(req_hdr + 8);
        uint32_t path_len = get_le32(req_hdr + 12);
        if (path_len == 0 || path_len > 4096U) {
            exit_rc = 1;
            break;
        }
        char path_buf[4097];
        if (fread(path_buf, 1, (size_t)path_len, stdin) != (size_t)path_len) {
            exit_rc = 1;
            break;
        }
        path_buf[path_len] = '\0';

        pcm_sink_t sink;
        memset(&sink, 0, sizeof(sink));
        sink.worker_mode = 1;
        sink.wbuf = worker_data_buf;
        sink.wcap = sizeof(worker_data_buf);

        if ((flags & ~1U) != 0 ||
            memchr(path_buf, '\0', (size_t)path_len) != NULL ||
            target_sr_u32 > 384000U ||
            (target_sr_u32 != 0U && target_sr_u32 < 8000U)) {
            sink_set_err(&sink, "enginex-avdec: invalid worker request");
            if (sink_finish_err(&sink) != 0 || sink.io_failed) {
                exit_rc = 1;
                break;
            }
            continue;
        }

        int stereo_mode = (flags & 1U) != 0;
        (void)decode_audio_request(api, path_buf, (int)target_sr_u32, 1, stereo_mode, &sink, pkt, frame, &out_buf, &out_cap);
        if (out_cap > WORKER_OUT_CAP_RESET) {
            free(out_buf);
            out_buf = NULL;
            out_cap = 0;
        }
        if (sink.io_failed) {
            exit_rc = 1;
            break;
        }
    }

    free(out_buf);
    api->av_frame_free(&frame);
    api->av_packet_free(&pkt);
    return exit_rc;
}

int main(int argc, char **argv) {
    if (argc < 2) {
        fprintf(stderr, "Usage: enginex-avdec --check | --probe <path> | --framed <path> [sr=0] | --framed-stereo <path> [sr=0] | --stereo <path> [sr=0] | --slice <path> <start> <count> | --worker | <path> [sr=22050]\n");
        return 2;
    }
    av_api_t api;
    if (strcmp(argv[1], "--check") == 0) {
        if (load_av_api(&api) != 0) return 3;
        return 0;
    }
    if (strcmp(argv[1], "--worker") == 0) {
        if (load_av_api(&api) != 0) return 3;
        api.av_log_set_level(AV_LOG_QUIET);
        return run_worker_mode(&api);
    }

    int probe_only = 0;
    int framed_mode = 0;
    int stereo_mode = 0;
    int slice_mode = 0;
    int64_t slice_start = 0;
    int64_t slice_count = 0;
    const char *path = NULL;
    int target_sr = 22050;
    if (strcmp(argv[1], "--probe") == 0) {
        if (argc < 3) {
            fprintf(stderr, "Usage: enginex-avdec --probe <audio-path>\n");
            return 2;
        }
        probe_only = 1;
        target_sr = 0;
        path = argv[2];
    } else if (strcmp(argv[1], "--framed") == 0 || strcmp(argv[1], "--stereo") == 0 ||
               strcmp(argv[1], "--framed-stereo") == 0) {
        if (argc < 3) {
            fprintf(stderr, "Usage: enginex-avdec %s <audio-path> [target-sr=0]\n", argv[1]);
            return 2;
        }
        framed_mode = strcmp(argv[1], "--stereo") != 0;
        stereo_mode = strcmp(argv[1], "--framed") != 0;
        path = argv[2];
        target_sr = 0;
        if (argc >= 4 && parse_target_sr(argv[3], &target_sr) != 0) {
            fprintf(stderr, "enginex-avdec: invalid target_sr %s\n", argv[3]);
            return 2;
        }
    } else if (strcmp(argv[1], "--slice") == 0) {
        if (argc != 5) {
            fprintf(stderr, "Usage: enginex-avdec --slice <audio-path> <start-frame> <frame-count>\n");
            return 2;
        }
        slice_mode = 1;
        path = argv[2];
        target_sr = 0;
        if (parse_nonneg_i64(argv[3], &slice_start) != 0 ||
            parse_nonneg_i64(argv[4], &slice_count) != 0 ||
            slice_count <= 0 || slice_count > (1LL << 22)) {
            fprintf(stderr, "enginex-avdec: invalid slice range %s %s\n", argv[3], argv[4]);
            return 2;
        }
    } else {
        path = argv[1];
        if (argc >= 3 && parse_target_sr(argv[2], &target_sr) != 0) {
            fprintf(stderr, "enginex-avdec: invalid target_sr %s\n", argv[2]);
            return 2;
        }
    }

    if (load_av_api(&api) != 0) return 3;
    api.av_log_set_level(AV_LOG_QUIET);

    if (!probe_only && !slice_mode) {
        static char stdout_buf[262144];
        setvbuf(stdout, stdout_buf, _IOFBF, sizeof(stdout_buf));
        AVPacket *pkt = api.av_packet_alloc();
        AVFrame *frame = api.av_frame_alloc();
        if (!pkt || !frame) {
            if (frame) api.av_frame_free(&frame);
            if (pkt) api.av_packet_free(&pkt);
            return 1;
        }
        pcm_sink_t sink;
        memset(&sink, 0, sizeof(sink));
        float *out_buf = NULL;
        int out_cap = 0;
        int rc = decode_audio_request(&api, path, target_sr, framed_mode, stereo_mode, &sink, pkt, frame, &out_buf, &out_cap);
        free(out_buf);
        api.av_frame_free(&frame);
        api.av_packet_free(&pkt);
        return rc == 0 ? 0 : 1;
    }

    AVFormatContext *fmt = NULL;
    if (api.avformat_open_input(&fmt, path, NULL, NULL) < 0) {
        fprintf(stderr, "enginex-avdec: open failed: %s\n", path);
        return 1;
    }
    if (api.avformat_find_stream_info(fmt, NULL) < 0) {
        fprintf(stderr, "enginex-avdec: find_stream_info failed\n");
        api.avformat_close_input(&fmt);
        return 1;
    }
    AVCodec *dec = NULL;
    int stream_idx = api.av_find_best_stream(fmt, AVMEDIA_TYPE_AUDIO, -1, -1, &dec, 0);
    if (stream_idx < 0) {
        fprintf(stderr, "enginex-avdec: no audio stream found\n");
        api.avformat_close_input(&fmt);
        return 1;
    }
    AVCodecParameters *par = fmt->streams[stream_idx]->codecpar;
    if (!dec) dec = api.avcodec_find_decoder(par->codec_id);
    if (!dec) {
        fprintf(stderr, "enginex-avdec: decoder not found\n");
        api.avformat_close_input(&fmt);
        return 1;
    }
    AVCodecContext *ctx = api.avcodec_alloc_context3(dec);
    if (!ctx || api.avcodec_parameters_to_context(ctx, par) < 0 || api.avcodec_open2(ctx, dec, NULL) < 0) {
        fprintf(stderr, "enginex-avdec: codec open failed\n");
        if (ctx) api.avcodec_free_context(&ctx);
        api.avformat_close_input(&fmt);
        return 1;
    }
    if (ctx->sample_rate < 8000 || ctx->sample_rate > 384000 || ctx->channels < 1 || ctx->channels > 32) {
        fprintf(stderr, "enginex-avdec: invalid stream params sr=%d ch=%d\n", ctx->sample_rate, ctx->channels);
        api.avcodec_free_context(&ctx);
        api.avformat_close_input(&fmt);
        return 1;
    }

    int bits = par->bits_per_raw_sample;
    if (bits <= 0) bits = par->bits_per_coded_sample;
    if (bits <= 0) bits = api.av_get_bytes_per_sample(ctx->sample_fmt) * 8;
    if (bits <= 0) bits = 16;
    const char *codec_name = api.avcodec_get_name(par->codec_id);
    if (!codec_name) codec_name = "unknown";

    if (target_sr == 0) target_sr = ctx->sample_rate;
    const double dur_s = audio_duration(fmt, stream_idx);
    const uint64_t total_frames = total_frames_hint(dur_s, target_sr);

    if (probe_only) {
        const double format_s = fmt->duration > 0 ? (double)fmt->duration / AV_TIME_BASE : 0.0;
        const char *fmt_name = (fmt->iformat && fmt->iformat->name) ? fmt->iformat->name : "unknown";
        printf("sample_rate=%d\nchannels=%d\nbits=%d\ncodec=%s\nformat=%s\nduration_s=%.6f\ntotal_frames=%" PRIu64 "\n",
               ctx->sample_rate, ctx->channels, bits, codec_name, fmt_name, format_s, total_frames);
        fflush(stdout);
        api.avcodec_free_context(&ctx);
        api.avformat_close_input(&fmt);
        return 0;
    }

    int64_t in_layout = ctx->channel_layout ? (int64_t)ctx->channel_layout : api.av_get_default_channel_layout(ctx->channels);
    if (in_layout == 0) {
        fprintf(stderr, "enginex-avdec: unsupported channel layout for %d channels\n", ctx->channels);
        api.avcodec_free_context(&ctx);
        api.avformat_close_input(&fmt);
        return 1;
    }
    static char slice_stdout_buf[262144];
    setvbuf(stdout, slice_stdout_buf, _IOFBF, sizeof(slice_stdout_buf));
    int src = run_slice_mode(&api, fmt, stream_idx, ctx, in_layout, slice_start, slice_count);
    api.avcodec_free_context(&ctx);
    api.avformat_close_input(&fmt);
    return src;
}
