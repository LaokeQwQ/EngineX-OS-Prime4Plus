/*
 * EngineX OS — Standalone GPL-3.0 DVS Timecode Decoder Daemon (enginex-dvsd, #333)
 *
 * Separate process so GPL-3.0 Mixxx/xwax code (third_party/xwax/) is NEVER
 * compiled or linked into libengine-ui-hook.so or any LICENSE-EXCEPTION path.
 *
 * Receives muted stereo S16LE capture frames and per-deck modes from
 * libengine-ui-hook.so's off-RT feeder thread over a local Unix domain socket
 * (/run/enginex-dvs.sock) and atomically publishes decoded deck state to
 * /run/enginex-dvs.json for stream-sync (/v1/enginex/dvs/status) and QML.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

#define _GNU_SOURCE /* sched_setscheduler */

#include "dvs_cores.h"
#include "dvs_decoder.h"
#include "dvs_why.h"
#include "../ui-mod/dvs_rt.h"
#include "../ui-mod/dvs_missing.h"
#include "../ui-mod/flush_zero.h"

#include <errno.h>
#include <fcntl.h>
#include <math.h>
#include <poll.h>
#include <sched.h>
#include <signal.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <sys/un.h>
#include <time.h>
#include <unistd.h>

static volatile sig_atomic_t g_stop = 0;

static void on_signal(int sig) {
    (void)sig;
    g_stop = 1;
}

static uint64_t mono_ms(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0) return 0;
    return (uint64_t)ts.tv_sec * 1000u + (uint64_t)(ts.tv_nsec / 1000000L);
}

static const char *mode_name_u8(uint8_t m) {
    switch (m) {
    case 1: return "auto";
    case 2: return "serato";
    case 3: return "traktor";
    case 4: return "pioneer";
    default: return "off";
    }
}

static dvs_mode_t mode_enum_u8(uint8_t m) {
    switch (m) {
    case 1: return DVS_MODE_AUTO;
    case 2: return DVS_MODE_SERATO;
    case 3: return DVS_MODE_TRAKTOR;
    case 4: return DVS_MODE_PIONEER;
    default: return DVS_MODE_OFF;
    }
}

static void json_sanitize_profile(char *dst, size_t cap, const char *src) {
    size_t j = 0;
    if (!cap) return;
    if (src) {
        for (size_t i = 0; src[i] && j + 1 < cap; i++) {
            unsigned char c = (unsigned char)src[i];
            if ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
                (c >= '0' && c <= '9') || c == '_' || c == '-') {
                dst[j++] = (char)c;
            }
        }
    }
    dst[j] = '\0';
}

static void read_capture_refusal(char *dst, size_t cap) {
    if (!dst || cap == 0u) return;
    dst[0] = '\0';
    const char *path = getenv("ENGINEX_DVS_REFUSAL");
    if (!path || !*path) path = "/run/enginex-dvs-capture-refused";
    FILE *fp = fopen(path, "rb");
    if (!fp) return;
    size_t n = fread(dst, 1, cap - 1u, fp);
    fclose(fp);
    dst[n] = '\0';
    for (size_t i = 0; i < n; i++) {
        if (dst[i] == '\n' || dst[i] == '\r' || dst[i] == '\t' || dst[i] == '"' || dst[i] == '\\') {
            dst[i] = '\0';
            break;
        }
    }
}

/* Capture-side telemetry carried in the header (#333). */
struct dvs_capture_tel {
    uint16_t chan_peaks[DVS_RT_MAX_CHANNELS];
    uint8_t pair[4];  /* the stereo pair each deck reads, 1..4; 0 = none */
    uint8_t ch3;      /* DVS_CH3_* */
    uint8_t missing;  /* DVS_MISSING_* */
    uint8_t drive, heard; /* bit per deck: the hook moves it itself; its record turned a moment ago */
    uint8_t phono;        /* and its record is on a microphone input */
    uint8_t rests;        /* and when it was silent last, it had run down to a stop */
    uint8_t why[4];       /* DVS_WHY_*: something arrives on the deck's input, and no place is read from it */
    uint32_t dropped;
    uint32_t dup_frames;
};

static void publish_status(const char *status_path,
                           uint64_t ts_ms,
                           uint32_t sample_rate,
                           int capture_bound,
                           const uint16_t pair_peaks[4],
                           const struct dvs_capture_tel *tel,
                           const uint8_t modes[4],
                           const dvs_state_t states[4]) {
    char tmp[512];
    int n = snprintf(tmp, sizeof tmp, "%s.tmp", status_path);
    if (n <= 0 || (size_t)n >= sizeof tmp) return;

    FILE *fp = fopen(tmp, "wb");
    if (!fp) return;

    char capture_refused[128];
    read_capture_refusal(capture_refused, sizeof capture_refused);

    fprintf(fp, "{\"tsMs\":%llu,\"rate\":%u,\"captureBound\":%s%s%s",
            (unsigned long long)ts_ms, (unsigned)sample_rate,
            capture_bound ? "true" : "false",
            capture_refused[0] ? ",\"captureRefused\":\"" : "",
            capture_refused[0] ? capture_refused : "");
    if (capture_refused[0]) fputc('"', fp);
    fprintf(fp, ",\"capturePairs\":[%u,%u,%u,%u]",
            pair_peaks ? pair_peaks[0] : 0u,
            pair_peaks ? pair_peaks[1] : 0u,
            pair_peaks ? pair_peaks[2] : 0u,
            pair_peaks ? pair_peaks[3] : 0u);
    /* One peak per physical capture channel: shows which input a turntable
     * actually reaches, even when its left and right land in different pairs. */
    fputs(",\"captureChannels\":[", fp);
    for (unsigned c = 0u; c < DVS_RT_MAX_CHANNELS; c++)
        fprintf(fp, "%s%u", c ? "," : "", tel ? (unsigned)tel->chan_peaks[c] : 0u);
    static const char *const ch3[] = {[DVS_CH3_ZONE] = "zone", [DVS_CH3_REFUSED] = "refused", [DVS_CH3_SETUP] = "setup", [DVS_CH3_FORMAT] = "format"};
    fputc(']', fp);
    if (tel && tel->ch3 && tel->ch3 < sizeof ch3 / sizeof *ch3) fprintf(fp, ",\"ch3\":\"%s\"", ch3[tel->ch3]);
    static const char *const missing[DVS_MISSING_KINDS] = {[DVS_MISSING_AUX] = "aux", [DVS_MISSING_AUX_CUT] = "auxcut", [DVS_MISSING_SWITCH] = "mic2switch",
                                                           [DVS_MISSING_ONE] = "oneonly", [DVS_MISSING_MIC1] = "mic1", [DVS_MISSING_MIC2] = "mic2"};
    if (tel && tel->missing && tel->missing < DVS_MISSING_KINDS && (modes[0] | modes[1] | modes[2] | modes[3])) /* DVS off: the last word is an old one */
        fprintf(fp, ",\"missing\":\"%s\"", missing[tel->missing]);
    fprintf(fp, ",\"ringDropped\":%u,\"mmapDupFrames\":%u,\"decks\":[",
            tel ? (unsigned)tel->dropped : 0u, tel ? (unsigned)tel->dup_frames : 0u);
    for (int d = 0; d < 4; d++) {
        const dvs_state_t *st = &states[d];
        int active = modes[d] != 0 && st->active;
        char prof[32];
        json_sanitize_profile(prof, sizeof prof, active ? st->profile : "");
        double pitch = (active && isfinite(st->pitch)) ? st->pitch : 0.0;
        double pos = (active && isfinite(st->position_ms)) ? st->position_ms : -1.0;
        double db = (active && isfinite(st->signal_dbfs)) ? st->signal_dbfs : -120.0;
        double nms = (active && isfinite(st->needle_ms)) ? st->needle_ms : -1.0;
        static const char *const whys[DVS_WHY_KINDS] = {[DVS_WHY_LEFT] = "left", [DVS_WHY_RIGHT] = "right", [DVS_WHY_RECORD] = "record", [DVS_WHY_SOUND] = "sound"};
        const char *why = active && tel && tel->why[d] < DVS_WHY_KINDS ? whys[tel->why[d]] : NULL;
        int pair = tel ? tel->pair[d] : 0;
        unsigned peak = pair_peaks && pair >= 1 && pair <= 4 ? pair_peaks[pair - 1] : 0u;
        /* Set once the hook has moved this deck on the audio thread; until then the UI sends jog ticks. */
        int drive = tel && (tel->drive & (1u << d)) != 0u;
        /* And it has taken it back itself, from a record that rested under the needle: whoever waits for the place of the needle need not. */
        int took = active && tel && (tel->drive & (16u << d)) != 0u;
        fprintf(fp,
                "%s{\"deck\":%d,\"mode\":\"%s\",\"active\":%s,\"signal\":%s,"
                "\"locked\":%s,\"stopped\":%s,\"swapped\":%s,%s%s%s%s%s%s%s\"profile\":\"%s\","
                "\"pair\":%d,\"pairPeak\":%u,\"drive\":%s,\"heard\":%s,\"carrierHz\":%d,\"speed\":%.5f,\"pitch\":%.5f,\"positionMs\":%.2f,\"signalDb\":%.1f,"
                "\"needleSeq\":%u,\"needleMs\":%.2f,\"needleSkipMs\":%.2f,\"leadMs\":%.0f}",
                d ? "," : "",
                d + 1,
                mode_name_u8(modes[d]),
                active ? "true" : "false",
                (active && st->signal_present) ? "true" : "false",
                (active && st->locked) ? "true" : "false",
                (!active || st->stopped) ? "true" : "false",
                (active && st->swapped_lr) ? "true" : "false",
                (active && st->carrier_hz && st->curve) ? "\"noPreamp\":true," : "",
                (active && st->turned) ? "\"turned\":true," : "",
                (active && tel && (tel->rests & (1u << d))) ? "\"rests\":true," : "",
                took ? "\"took\":true," : "",
                why ? "\"why\":\"" : "", why ? why : "", why ? "\"," : "",
                prof,
                pair, peak,
                drive ? "true" : "false",
                (tel && (tel->heard & (1u << d))) ? "true" : "false",
                active ? st->carrier_hz : 0,
                active ? st->speed : 0.0, /* the calm one, for the screen; 0 = no number yet */
                pitch, pos, db,
                active ? (unsigned)st->needle_seq : 0u,
                nms,
                active ? st->needle_skip_ms : 0.0,
                active ? st->lead_ms : 0.0);
    }
    fprintf(fp, "]}\n");
    if (fclose(fp) == 0) {
        (void)rename(tmp, status_path);
    } else {
        (void)unlink(tmp);
    }
}

static int listen_unix(const char *sock_path) {
    int fd = socket(AF_UNIX, SOCK_STREAM, 0);
    if (fd < 0) return -1;

    int fl = fcntl(fd, F_GETFL, 0);
    if (fl >= 0) (void)fcntl(fd, F_SETFL, fl | O_NONBLOCK);

    struct sockaddr_un addr;
    memset(&addr, 0, sizeof addr);
    addr.sun_family = AF_UNIX;
    if (strlen(sock_path) >= sizeof addr.sun_path) {
        close(fd);
        errno = ENAMETOOLONG;
        return -1;
    }
    memcpy(addr.sun_path, sock_path, strlen(sock_path) + 1);

    (void)unlink(sock_path);
    if (bind(fd, (struct sockaddr *)&addr, sizeof addr) != 0) {
        close(fd);
        return -1;
    }
    (void)chmod(sock_path, 0600);
    if (listen(fd, 4) != 0) {
        close(fd);
        (void)unlink(sock_path);
        return -1;
    }
    return fd;
}

static int rate_valid(uint32_t rate) {
    return rate == 44100u || rate == 48000u || rate == 88200u || rate == 96000u;
}

/* stream-sync, which starts this process, lives on CPU 3 in the background slice at idle priority. Decoding there means
 * waiting whenever the deck is busy, so this process runs at the lowest real-time priority, below every audio thread. Its
 * work is short (well under a millisecond per block) except for a lookup table (0.3 s on a fast host): that one stops for
 * 4 ms in every 8, so nothing else on this CPU ever waits longer than 4 ms.
 *
 * And not on the core of Engine's sound output (#506, dvs_cores.h). The log says where it really runs. */
static void run_steady(void) {
    const char *stays = NULL;
    const unsigned want = dvs_cores(sysconf(_SC_NPROCESSORS_CONF));
    if (want) {
        cpu_set_t cores;
        CPU_ZERO(&cores);
        for (int c = 0; c < 8; c++)
            if (want >> c & 1u) CPU_SET(c, &cores);
        if (sched_setaffinity(0, sizeof cores, &cores) != 0) stays = strerror(errno);
    }
    struct sched_param sp;
    memset(&sp, 0, sizeof sp);
    sp.sched_priority = 1;
    (void)sched_setscheduler(0, SCHED_FIFO, &sp);

    cpu_set_t now;
    char where[128] = "";
    CPU_ZERO(&now);
    if (sched_getaffinity(0, sizeof now, &now) == 0)
        for (int c = 0, n = 0; c < 32 && n < (int)sizeof where - 4; c++)
            if (CPU_ISSET(c, &now)) n += snprintf(where + n, sizeof where - (size_t)n, " %d", c);
    fprintf(stderr, "enginex-dvsd: runs on core%s%s%s\n", where, stays ? ", beside Engine's sound output: it could not leave: " : "", stays ? stays : "");
}

static void on_breath(int sig) {
    int saved = errno;
    struct timeval rest = {0, 4000};
    (void)sig;
    (void)select(0, NULL, NULL, NULL, &rest);
    errno = saved;
}

static void on_building(int begin) {
    struct itimerval every;
    memset(&every, 0, sizeof every);
    if (begin) {
        struct sigaction sa;
        memset(&sa, 0, sizeof sa);
        sa.sa_handler = on_breath;
        sa.sa_flags = SA_RESTART;
        sigaction(SIGALRM, &sa, NULL);
        every.it_value.tv_usec = every.it_interval.tv_usec = 8000;
    }
    (void)setitimer(ITIMER_REAL, &every, NULL);
}

struct dvsd_ctx {
    int fd;                          /* the hook, for the answer */
    struct dvs_ipc_reply said;
    struct dvs_decoder *dec[4];
    uint8_t cur_mode[4];
    uint32_t cur_rate[4];
    dvs_state_t states[4];
    uint32_t sample_rate;
    int capture_bound;
    uint16_t pair_peaks[4];
    struct dvs_capture_tel tel;
    uint64_t last_pub_ms;
    uint64_t tell_from;              /* tell_record(): the journal lines up to now are paid from here */
    uint8_t cables[4], cables_told[4]; /* tell_cables() */
    unsigned cables_ms[4], cables_lines;
    struct dvs_why why[4];           /* tell_why() */
    uint8_t why_told[4];
    uint64_t why_from;
    uint32_t next_at;                /* dvs_ipc_hdr.at of the block that should come next */
    int at_known;
    int any_luts_used;
};

static void ctx_reset_all(struct dvsd_ctx *ctx, const char *status_path, int free_luts) {
    for (int d = 0; d < 4; d++) {
        if (ctx->dec[d]) {
            dvs_decoder_destroy(ctx->dec[d]);
            ctx->dec[d] = NULL;
        }
        ctx->cur_mode[d] = 0;
        ctx->cur_rate[d] = 0;
        memset(&ctx->states[d], 0, sizeof ctx->states[d]);
        ctx->states[d].stopped = true;
        ctx->states[d].position_ms = -1.0;
        ctx->states[d].signal_dbfs = -120.0;
        ctx->states[d].needle_ms = -1.0;
        memset(&ctx->why[d], 0, sizeof ctx->why[d]);
        ctx->tel.why[d] = ctx->why_told[d] = DVS_WHY_NOTHING;
    }
    if (free_luts && ctx->any_luts_used) {
        dvs_decoder_free_all_luts();
        ctx->any_luts_used = 0;
    }
    ctx->capture_bound = 0;
    ctx->at_known = 0;
    uint64_t now = mono_ms();
    publish_status(status_path, now, ctx->sample_rate ? ctx->sample_rate : 44100u,
                   0, ctx->pair_peaks, &ctx->tel, ctx->cur_mode, ctx->states);
    ctx->last_pub_ms = now;
}

enum { DVSD_PUBLISH_MS = 16 };

/* The journal has every needle drop and every time a deck lost or found its record: what a deck that stopped or jumped for a moment was told (#506). At most
 * 40 lines, and one more every 15 s. */
static void tell_record(struct dvsd_ctx *ctx, int d, int32_t carrier_before, uint32_t seq_before) {
    const dvs_state_t *st = &ctx->states[d];
    const int drop = st->needle_seq != seq_before, record = (st->carrier_hz != 0) != (carrier_before != 0);
    if (!drop && !record) return;
    const uint64_t now = mono_ms();
    if (ctx->tell_from == 0u || now - ctx->tell_from > 40u * 15000u) ctx->tell_from = now - 40u * 15000u;
    if (now - ctx->tell_from < 15000u) return;
    ctx->tell_from += 15000u;
    if (record) fprintf(stderr, "enginex-dvsd: Deck %d: %s%s\n", d + 1, st->carrier_hz ? "reads " : "the record is not known any more", st->carrier_hz ? st->profile : "");
    if (!drop) return;
    if (st->needle_skip_ms != 0.0) fprintf(stderr, "enginex-dvsd: Deck %d: the needle skipped by %+.1f s, to %.1f s\n", d + 1, st->needle_skip_ms / 1000.0, st->needle_ms / 1000.0);
    else fprintf(stderr, "enginex-dvsd: Deck %d: the needle was put down at %.1f s\n", d + 1, st->needle_ms / 1000.0);
}

/* What the turntable's cables are like, once it has been the same for half a second: for whoever helps a DJ whose second record jumps. At most 20 lines. */
static void tell_cables(struct dvsd_ctx *ctx, int d, unsigned ms) {
    const dvs_state_t *st = &ctx->states[d];
    const uint8_t now = (uint8_t)(1 + (st->curve ? 1 : 0) + (st->turned ? 2 : 0));
    if (!st->locked) return;
    if (now != ctx->cables[d]) {
        ctx->cables[d] = now;
        ctx->cables_ms[d] = 0u;
    }
    if (ctx->cables_ms[d] >= 500u || (ctx->cables_ms[d] += ms) < 500u || now == ctx->cables_told[d] || ctx->cables_lines >= 20u) return;
    if (now > 1 || ctx->cables_told[d] > 1) {
        ctx->cables_lines++;
        fprintf(stderr, "enginex-dvsd: Deck %d: %s%s\n", d + 1, st->curve ? "straight from the cartridge, without a phono preamp" : "through a phono preamp", st->turned ? "; one of the two plugs has its wires the other way round" : "");
    }
    ctx->cables_told[d] = now;
}

/* A deck stands beside a record that turns: what is on its input, for whoever helps the DJ with nothing but a log (#506). At most 20 lines, and one more a minute. */
static void tell_why(struct dvsd_ctx *ctx, int d) {
    static const char *const says[DVS_WHY_KINDS] = {
        [DVS_WHY_LEFT] = "only the left side of its record arrives", [DVS_WHY_RIGHT] = "only the right side of its record arrives",
        [DVS_WHY_RECORD] = "a control record that is not recognised", [DVS_WHY_SOUND] = "sound on its input, and no control record in it"};
    const uint8_t now = ctx->why[d].word;
    if (now == ctx->why_told[d] || (now == DVS_WHY_NOTHING && !ctx->states[d].locked)) return; /* silence is no answer, and a word that comes back is no news */
    ctx->why_told[d] = now;
    const uint64_t t = mono_ms();
    if (ctx->why_from == 0u || t - ctx->why_from > 20u * 60000u) ctx->why_from = t - 20u * 60000u;
    if (t - ctx->why_from < 60000u) return;
    ctx->why_from += 60000u;
    if (now == DVS_WHY_NOTHING) fprintf(stderr, "enginex-dvsd: Deck %d: its record is read now\n", d + 1);
    else fprintf(stderr, "enginex-dvsd: Deck %d: %s: left %.0f dB, right %.0f dB (set to %s)\n", d + 1, says[now], (double)ctx->why[d].db[0], (double)ctx->why[d].db[1], mode_name_u8(ctx->cur_mode[d]));
}

/* Tells the hook which record each deck reads, when that changed. */
static void ctx_answer(struct dvsd_ctx *ctx) {
    struct dvs_ipc_reply r;
    memset(&r, 0, sizeof r);
    r.magic = DVS_IPC_REPLY_MAGIC;
    for (int d = 0; d < 4; d++) {
        r.carrier[d] = ctx->dec[d] && ctx->cur_mode[d] ? ctx->states[d].carrier_hz : 0;
        r.pair[d] = ctx->tel.pair[d];
        if (ctx->dec[d] && ctx->cur_mode[d] && ctx->states[d].curve) {
            r.curve |= (uint8_t)(1u << d);
            r.dull |= (uint16_t)(ctx->states[d].dull << 4 * d);
        }
    }
    if (ctx->fd < 0 || memcmp(&r, &ctx->said, sizeof r) == 0) return;
    /* 28 bytes into an empty local socket: all of it, or the hook is gone and the next read says so. */
    if (send(ctx->fd, &r, sizeof r, MSG_NOSIGNAL | MSG_DONTWAIT) == (ssize_t)sizeof r) ctx->said = r;
}

static void ctx_handle_packet(struct dvsd_ctx *ctx,
                              const char *status_path,
                              const struct dvs_ipc_hdr *hdr,
                              const int16_t *pcm) {
    uint32_t rate = rate_valid(hdr->rate) ? hdr->rate
                    : (ctx->sample_rate ? ctx->sample_rate : 44100u);
    ctx->sample_rate = rate;
    int bound = (hdr->flags & DVS_IPC_FLAG_CAPTURE_BOUND) != 0u ? 1 : 0;
    int urgent = (bound != ctx->capture_bound);
    ctx->capture_bound = bound;
    memcpy(ctx->pair_peaks, hdr->pair_peak, sizeof ctx->pair_peaks); /* changes with every packet: never urgent */
    struct dvs_capture_tel tel;
    memcpy(tel.chan_peaks, hdr->chan_peak, sizeof tel.chan_peaks);
    memcpy(tel.pair, hdr->pair, sizeof tel.pair);
    tel.ch3 = hdr->ch3;
    tel.missing = hdr->missing;
    urgent |= tel.ch3 != ctx->tel.ch3 || tel.missing != ctx->tel.missing;
    tel.phono = hdr->phono;
    tel.drive = hdr->drive;
    tel.heard = hdr->heard;
    tel.rests = hdr->rests;
    tel.dropped = hdr->dropped;
    tel.dup_frames = hdr->dup_frames;
    memcpy(tel.why, ctx->tel.why, sizeof tel.why);
    /* Another input is another record: decode it from scratch. */
    for (int d = 0; d < 4; d++)
        if (tel.pair[d] != ctx->tel.pair[d]) {
            if (ctx->dec[d]) dvs_decoder_reset(ctx->dec[d]);
            ctx->states[d].locked = false;
            ctx->states[d].carrier_hz = 0; /* also when this packet brings no audio: the old record is not on the new input */
            memset(&ctx->why[d], 0, sizeof ctx->why[d]);
            tel.why[d] = ctx->why_told[d] = DVS_WHY_NOTHING;
            urgent = 1;
        }
    ctx->tel = tel;

    if (hdr->frames) {
        if (ctx->at_known && hdr->at != ctx->next_at)
            for (int d = 0; d < 4; d++) dvs_decoder_gap(ctx->dec[d]);
        ctx->next_at = hdr->at + hdr->frames;
        ctx->at_known = 1;
    }

    int any_active = 0;

    for (int d = 0; d < 4; d++) {
        uint8_t want = hdr->modes[d] <= 4u ? hdr->modes[d] : 0u;
        if (want != 0u) any_active = 1;

        if (want == 0u) {
            if (ctx->dec[d]) {
                dvs_decoder_destroy(ctx->dec[d]);
                ctx->dec[d] = NULL;
                urgent = 1;
            }
            if (ctx->cur_mode[d] != 0u) {
                ctx->cur_mode[d] = 0u;
                ctx->cur_rate[d] = 0u;
                urgent = 1;
            }
            memset(&ctx->states[d], 0, sizeof ctx->states[d]);
            ctx->states[d].stopped = true;
            ctx->states[d].position_ms = -1.0;
            ctx->states[d].signal_dbfs = -120.0;
            ctx->states[d].needle_ms = -1.0;
            memset(&ctx->why[d], 0, sizeof ctx->why[d]);
            ctx->tel.why[d] = ctx->why_told[d] = DVS_WHY_NOTHING;
            continue;
        }

        if (!ctx->dec[d]) {
            ctx->dec[d] = dvs_decoder_create(rate, mode_enum_u8(want), NULL, false, NULL);
            ctx->cur_mode[d] = want;
            ctx->cur_rate[d] = rate;
            ctx->any_luts_used = 1;
            urgent = 1;
            memset(&ctx->states[d], 0, sizeof ctx->states[d]);
            ctx->states[d].active = true;
            ctx->states[d].stopped = true;
            ctx->states[d].position_ms = -1.0;
            ctx->states[d].signal_dbfs = -120.0;
            ctx->states[d].needle_ms = -1.0;
        } else {
            if (ctx->cur_mode[d] != want) {
                dvs_decoder_set_mode(ctx->dec[d], mode_enum_u8(want), NULL);
                ctx->cur_mode[d] = want;
                urgent = 1;
            }
            if (ctx->cur_rate[d] != rate) {
                dvs_decoder_set_sample_rate(ctx->dec[d], rate);
                ctx->cur_rate[d] = rate;
                urgent = 1;
            }
        }

        if (ctx->dec[d] && hdr->frames > 0u) {
            bool prev_lock = ctx->states[d].locked;
            bool prev_stop = ctx->states[d].stopped;
            uint32_t prev_seq = ctx->states[d].needle_seq;
            int32_t prev_carrier = ctx->states[d].carrier_hz;
            dvs_decoder_set_phono(ctx->dec[d], (tel.phono >> d & 1u) != 0u);
            dvs_decoder_process(ctx->dec[d], pcm + (size_t)d * hdr->frames * 2u,
                                hdr->frames, &ctx->states[d]);
            if (ctx->states[d].locked != prev_lock ||
                ctx->states[d].stopped != prev_stop ||
                ctx->states[d].needle_seq != prev_seq) {
                urgent = 1;
            }
            tell_record(ctx, d, prev_carrier, prev_seq);
            tell_cables(ctx, d, rate ? hdr->frames * 1000u / rate : 0u);
            if (dvs_why_hear(&ctx->why[d], pcm + (size_t)d * hdr->frames * 2u, hdr->frames, rate, ctx->states[d].locked, ctx->states[d].carrier_hz != 0)) {
                ctx->tel.why[d] = ctx->why[d].word;
                urgent = 1;
            }
            tell_why(ctx, d);
        }
    }

    if (!any_active && ctx->any_luts_used) {
        dvs_decoder_free_all_luts();
        ctx->any_luts_used = 0;
        urgent = 1;
    }

    ctx_answer(ctx);
    uint64_t now = mono_ms();
    if (urgent || now - ctx->last_pub_ms >= DVSD_PUBLISH_MS) {
        publish_status(status_path, now, rate, ctx->capture_bound, ctx->pair_peaks,
                       &ctx->tel, ctx->cur_mode, ctx->states);
        ctx->last_pub_ms = now;
    }
}

int main(int argc, char **argv) {
    const char *sock_path = getenv("ENGINEX_DVS_SOCK");
    if (!sock_path || !*sock_path) sock_path = DVS_IPC_SOCK_PATH;
    const char *status_path = getenv("ENGINEX_DVS_STATUS");
    if (!status_path || !*status_path) status_path = "/run/enginex-dvs.json";

    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "--sock") == 0 && i + 1 < argc) {
            sock_path = argv[++i];
        } else if (strcmp(argv[i], "--status") == 0 && i + 1 < argc) {
            status_path = argv[++i];
        } else if (strcmp(argv[i], "--help") == 0 || strcmp(argv[i], "-h") == 0) {
            fprintf(stderr, "Usage: enginex-dvsd [--sock PATH] [--status PATH]\n");
            return 0;
        }
    }

    sc_flush_zero(); /* the filters of a record that stands or is lifted ring out here as Engine's do; the threads that build the tables get it from this one */
    signal(SIGPIPE, SIG_IGN);
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_handler = on_signal;
    sigaction(SIGTERM, &sa, NULL);
    sigaction(SIGINT, &sa, NULL);

    int lfd = listen_unix(sock_path);
    if (lfd < 0) {
        fprintf(stderr, "enginex-dvsd: listen(%s): %s\n", sock_path, strerror(errno));
        return 1;
    }

    struct dvsd_ctx ctx;
    memset(&ctx, 0, sizeof ctx);
    ctx.sample_rate = 44100u;
    ctx.fd = -1;
    dvs_decoder_building = on_building;
    run_steady();
    ctx_reset_all(&ctx, status_path, 0);

    int cfd = -1;
    enum { MAX_PKT_BYTES = (int)(sizeof(struct dvs_ipc_hdr) + DVS_IPC_MAX_FRAMES * 2u * sizeof(int16_t) * 4u) };
    _Alignas(4) uint8_t rxbuf[MAX_PKT_BYTES * 2];
    size_t rxlen = 0;

    while (!g_stop) {
        struct pollfd pfds[2];
        nfds_t nfds = 0;
        pfds[nfds].fd = lfd;
        pfds[nfds].events = POLLIN;
        pfds[nfds].revents = 0;
        nfds++;
        if (cfd >= 0) {
            pfds[nfds].fd = cfd;
            pfds[nfds].events = POLLIN;
            pfds[nfds].revents = 0;
            nfds++;
        }

        int pr = poll(pfds, nfds, 25);
        if (pr < 0) {
            if (errno == EINTR) continue;
            break;
        }
        if (pr == 0 && cfd >= 0) {
            uint64_t now = mono_ms();
            if (now - ctx.last_pub_ms >= 20u) {
                publish_status(status_path, now, ctx.sample_rate ? ctx.sample_rate : 44100u,
                               ctx.capture_bound, ctx.pair_peaks, &ctx.tel, ctx.cur_mode, ctx.states);
                ctx.last_pub_ms = now;
            }
            continue;
        }

        /* Accept new client (replaces any stale client cleanly if Engine restarted). */
        if (pfds[0].revents & POLLIN) {
            int nfd = accept(lfd, NULL, NULL);
            if (nfd >= 0) {
                int fl = fcntl(nfd, F_GETFL, 0);
                if (fl >= 0) (void)fcntl(nfd, F_SETFL, fl | O_NONBLOCK);
                int rcvbuf = 262144;
                (void)setsockopt(nfd, SOL_SOCKET, SO_RCVBUF, &rcvbuf, sizeof rcvbuf);
                if (cfd >= 0) {
                    close(cfd);
                    ctx_reset_all(&ctx, status_path, 0);
                }
                cfd = nfd;
                ctx.fd = cfd;
                memset(&ctx.said, 0, sizeof ctx.said);
                rxlen = 0;
            }
        }

        if (cfd >= 0 && nfds > 1 && (pfds[1].revents & (POLLIN | POLLHUP | POLLERR))) {
            for (;;) {
                if (rxlen >= sizeof rxbuf) {
                    /* Desynchronized stream: drop client cleanly. */
                    close(cfd);
                    cfd = ctx.fd = -1;
                    rxlen = 0;
                    ctx_reset_all(&ctx, status_path, 0);
                    break;
                }
                ssize_t r = read(cfd, rxbuf + rxlen, sizeof rxbuf - rxlen);
                if (r > 0) {
                    rxlen += (size_t)r;
                    /* Drain complete packets. */
                    while (rxlen >= sizeof(struct dvs_ipc_hdr)) {
                        struct dvs_ipc_hdr hdr;
                        memcpy(&hdr, rxbuf, sizeof hdr);
                        if (hdr.magic != DVS_IPC_MAGIC || hdr.frames > DVS_IPC_MAX_FRAMES) {
                            close(cfd);
                            cfd = ctx.fd = -1;
                            rxlen = 0;
                            ctx_reset_all(&ctx, status_path, 0);
                            break;
                        }
                        size_t need = sizeof hdr + (size_t)hdr.frames * 2u * sizeof(int16_t) * 4u;
                        if (rxlen < need) break;
                        const int16_t *pcm = (const int16_t *)(rxbuf + sizeof hdr);
                        ctx_handle_packet(&ctx, status_path, &hdr, pcm);
                        if (rxlen > need) {
                            memmove(rxbuf, rxbuf + need, rxlen - need);
                        }
                        rxlen -= need;
                    }
                    if (cfd < 0) break;
                } else if (r == 0) {
                    close(cfd);
                    cfd = ctx.fd = -1;
                    rxlen = 0;
                    ctx_reset_all(&ctx, status_path, 0);
                    break;
                } else {
                    if (errno == EAGAIN || errno == EWOULDBLOCK) break;
                    if (errno == EINTR) continue;
                    close(cfd);
                    cfd = ctx.fd = -1;
                    rxlen = 0;
                    ctx_reset_all(&ctx, status_path, 0);
                    break;
                }
            }
        }
    }

    if (cfd >= 0) close(cfd);
    close(lfd);
    ctx_reset_all(&ctx, status_path, 1);
    (void)unlink(sock_path);
    return 0;
}
