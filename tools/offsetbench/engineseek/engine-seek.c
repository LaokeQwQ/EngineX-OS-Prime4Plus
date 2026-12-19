/* engine-seek: after the stock Engine read path's open sequence (see engine-decode.c from helper H2), seek to given
 * times the way the stock reader's initial seek does (avformat_seek_file, AVSEEK_FLAG_ANY), decode the next 8192
 * samples, and print the timestamp libavformat reports for them. A Python step aligns each chunk against the linear
 * decode to see where the audio really is: the difference is the seek error a cue jump in Engine would inherit.
 *
 * usage: engine-seek <input> <out-prefix> <seconds>...
 * writes <out-prefix>-<k>.f32 (mono float) and one JSON line per seek on stdout.
 */
#define _GNU_SOURCE
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <libavformat/avformat.h>
#include <libavcodec/avcodec.h>
#include <libavutil/avutil.h>
#include <libavutil/channel_layout.h>
#include <libavutil/mathematics.h>
#include <libavutil/opt.h>
#include <libswresample/swresample.h>

static void die(const char *w, int e) { char t[256]; av_strerror(e, t, sizeof t); fprintf(stderr, "%s: %s\n", w, t); exit(1); }

int main(int argc, char **argv) {
    if (argc < 4) { fprintf(stderr, "usage: engine-seek <input> <out-prefix> <seconds>...\n"); return 2; }
    av_register_all();
    AVFormatContext *fmt = NULL;
    int ret = avformat_open_input(&fmt, argv[1], NULL, NULL);
    if (ret < 0) die("open", ret);
    if ((ret = avformat_find_stream_info(fmt, NULL)) < 0) die("find_stream_info", ret);
    int si = av_find_best_stream(fmt, AVMEDIA_TYPE_AUDIO, -1, -1, NULL, 0);
    if (si < 0) die("best_stream", si);
    AVStream *st = fmt->streams[si];
    const AVCodec *dec = avcodec_find_decoder(st->codecpar->codec_id);
    AVCodecContext *c = avcodec_alloc_context3(dec);
    avcodec_parameters_to_context(c, st->codecpar);
    if ((ret = avcodec_open2(c, dec, NULL)) < 0) die("codec_open", ret);
    int ch = c->channels, rate = c->sample_rate;
    int64_t layout = c->channel_layout ? (int64_t)c->channel_layout : av_get_default_channel_layout(ch);
    SwrContext *swr = swr_alloc();
    av_opt_set_int(swr, "in_channel_layout", layout, 0); av_opt_set_int(swr, "out_channel_layout", layout, 0);
    av_opt_set_int(swr, "in_sample_rate", rate, 0); av_opt_set_int(swr, "out_sample_rate", rate, 0);
    av_opt_set_sample_fmt(swr, "in_sample_fmt", c->sample_fmt, 0); av_opt_set_sample_fmt(swr, "out_sample_fmt", AV_SAMPLE_FMT_FLT, 0);
    if ((ret = swr_init(swr)) < 0) die("swr_init", ret);
    AVPacket *pkt = av_packet_alloc(); AVFrame *fr = av_frame_alloc();
    float *buf = malloc(sizeof(float) * 8192 * 16);
    for (int k = 3; k < argc; k++) {
        double secs = atof(argv[k]);
        int64_t ts = av_rescale_q((int64_t)(secs * rate), (AVRational){1, rate}, st->time_base);
        if (st->start_time != AV_NOPTS_VALUE) ts += st->start_time;
        if ((ret = avformat_seek_file(fmt, si, INT64_MIN, ts, INT64_MAX, AVSEEK_FLAG_ANY)) < 0) die("seek", ret);
        avcodec_flush_buffers(c);
        swr_init(swr);
        char name[4096]; snprintf(name, sizeof name, "%s-%d.f32", argv[2], k - 3);
        FILE *o = fopen(name, "wb");
        int64_t first = AV_NOPTS_VALUE; int got_total = 0;
        while (got_total < 8192 && av_read_frame(fmt, pkt) >= 0) {
            if (pkt->stream_index == si) {
                int got = 0;
                if (avcodec_decode_audio4(c, fr, &got, pkt) >= 0 && got) {
                    if (first == AV_NOPTS_VALUE) first = fr->pts != AV_NOPTS_VALUE ? fr->pts : fr->pkt_dts;
                    uint8_t *dst[1] = {(uint8_t *)buf};
                    int n = swr_convert(swr, dst, 8192 * 4, (const uint8_t **)fr->extended_data, fr->nb_samples);
                    for (int i = 0; i < n; i++) { float m = 0; for (int j = 0; j < ch; j++) m += buf[i * ch + j]; m /= ch; fwrite(&m, 4, 1, o); }
                    got_total += n;
                    av_frame_unref(fr);
                }
            }
            av_packet_unref(pkt);
        }
        fclose(o);
        int64_t first_samples = first == AV_NOPTS_VALUE ? -1 : av_rescale_q(first - (st->start_time != AV_NOPTS_VALUE ? st->start_time : 0), st->time_base, (AVRational){1, rate});
        printf("{\"k\":%d,\"request_s\":%.6f,\"request_samples\":%" PRId64 ",\"reported_first_sample\":%" PRId64 ",\"decoded\":%d,\"rate\":%d}\n",
               k - 3, secs, (int64_t)(secs * rate), first_samples, got_total, rate);
    }
    return 0;
}
