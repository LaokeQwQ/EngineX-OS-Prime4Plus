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

#define _POSIX_C_SOURCE 200809L

#include "dvs_decoder.h"
#include "../ui-mod/dvs_rt.h"

#include <errno.h>
#include <fcntl.h>
#include <math.h>
#include <poll.h>
#include <signal.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/stat.h>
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

static void publish_status(const char *status_path,
                           uint64_t ts_ms,
                           uint32_t sample_rate,
                           int capture_bound,
                           const uint8_t modes[4],
                           const dvs_state_t states[4]) {
    char tmp[512];
    int n = snprintf(tmp, sizeof tmp, "%s.tmp", status_path);
    if (n <= 0 || (size_t)n >= sizeof tmp) return;

    FILE *fp = fopen(tmp, "wb");
    if (!fp) return;

    fprintf(fp, "{\"tsMs\":%llu,\"rate\":%u,\"captureBound\":%s,\"decks\":[",
            (unsigned long long)ts_ms, (unsigned)sample_rate,
            capture_bound ? "true" : "false");
    for (int d = 0; d < 4; d++) {
        const dvs_state_t *st = &states[d];
        int active = modes[d] != 0 && st->active;
        char prof[32];
        json_sanitize_profile(prof, sizeof prof, active ? st->profile : "");
        double pitch = (active && isfinite(st->pitch)) ? st->pitch : 0.0;
        double pos = (active && isfinite(st->position_ms)) ? st->position_ms : -1.0;
        double db = (active && isfinite(st->signal_dbfs)) ? st->signal_dbfs : -120.0;
        double nms = (active && isfinite(st->needle_ms)) ? st->needle_ms : -1.0;
        fprintf(fp,
                "%s{\"deck\":%d,\"mode\":\"%s\",\"active\":%s,\"signal\":%s,"
                "\"locked\":%s,\"stopped\":%s,\"swapped\":%s,\"profile\":\"%s\","
                "\"pitch\":%.5f,\"positionMs\":%.2f,\"signalDb\":%.1f,"
                "\"needleSeq\":%u,\"needleMs\":%.2f}",
                d ? "," : "",
                d + 1,
                mode_name_u8(modes[d]),
                active ? "true" : "false",
                (active && st->signal_present) ? "true" : "false",
                (active && st->locked) ? "true" : "false",
                (!active || st->stopped) ? "true" : "false",
                (active && st->swapped_lr) ? "true" : "false",
                prof,
                pitch, pos, db,
                active ? (unsigned)st->needle_seq : 0u,
                nms);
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

struct dvsd_ctx {
    struct dvs_decoder *dec[4];
    uint8_t cur_mode[4];
    uint32_t cur_rate[4];
    dvs_state_t states[4];
    uint32_t sample_rate;
    int capture_bound;
    uint64_t last_pub_ms;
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
    }
    if (free_luts && ctx->any_luts_used) {
        dvs_decoder_free_all_luts();
        ctx->any_luts_used = 0;
    }
    ctx->capture_bound = 0;
    uint64_t now = mono_ms();
    publish_status(status_path, now, ctx->sample_rate ? ctx->sample_rate : 44100u,
                   0, ctx->cur_mode, ctx->states);
    ctx->last_pub_ms = now;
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
            dvs_decoder_process(ctx->dec[d], pcm, hdr->frames, &ctx->states[d]);
            if (ctx->states[d].locked != prev_lock ||
                ctx->states[d].stopped != prev_stop ||
                ctx->states[d].needle_seq != prev_seq) {
                urgent = 1;
            }
        }
    }

    if (!any_active && ctx->any_luts_used) {
        dvs_decoder_free_all_luts();
        ctx->any_luts_used = 0;
        urgent = 1;
    }

    uint64_t now = mono_ms();
    if (urgent || now - ctx->last_pub_ms >= 12u) {
        publish_status(status_path, now, rate, ctx->capture_bound, ctx->cur_mode, ctx->states);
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
    ctx_reset_all(&ctx, status_path, 0);

    int cfd = -1;
    enum { MAX_PKT_BYTES = (int)(sizeof(struct dvs_ipc_hdr) + DVS_IPC_MAX_FRAMES * 2u * sizeof(int16_t)) };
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
                               ctx.capture_bound, ctx.cur_mode, ctx.states);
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
                rxlen = 0;
            }
        }

        if (cfd >= 0 && nfds > 1 && (pfds[1].revents & (POLLIN | POLLHUP | POLLERR))) {
            for (;;) {
                if (rxlen >= sizeof rxbuf) {
                    /* Desynchronized stream: drop client cleanly. */
                    close(cfd);
                    cfd = -1;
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
                            cfd = -1;
                            rxlen = 0;
                            ctx_reset_all(&ctx, status_path, 0);
                            break;
                        }
                        size_t need = sizeof hdr + (size_t)hdr.frames * 2u * sizeof(int16_t);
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
                    cfd = -1;
                    rxlen = 0;
                    ctx_reset_all(&ctx, status_path, 0);
                    break;
                } else {
                    if (errno == EAGAIN || errno == EWOULDBLOCK) break;
                    if (errno == EINTR) continue;
                    close(cfd);
                    cfd = -1;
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
