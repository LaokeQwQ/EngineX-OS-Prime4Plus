/* enginex-rmxd: Zero-dependency ALSA Sequencer + Sampler + HTTP Control Daemon for Akai LPD8 (Option A).
 * Runs outside the RT audio thread; communicates lock-free via /dev/shm/enginex_rmx. */
#define _POSIX_C_SOURCE 200809L
#define _DEFAULT_SOURCE

#include <arpa/inet.h>
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <poll.h>
#include <signal.h>
#include <sound/asequencer.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <time.h>
#include <unistd.h>

#include "enginex_rmxd_core.h"
#include "mixxx_ui.h"

static volatile sig_atomic_t g_stop = 0;
static int g_debug_midi = 0;

static void on_sig(int sig) {
    (void)sig;
    g_stop = 1;
}

static uint64_t now_ms(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000ULL + (uint64_t)ts.tv_nsec / 1000000ULL;
}

static void mkdir_p(const char *path) {
    char tmp[256];
    snprintf(tmp, sizeof(tmp), "%s", path);
    for (char *p = tmp + 1; *p; p++) {
        if (*p == '/') {
            *p = '\0';
            mkdir(tmp, 0755);
            *p = '/';
        }
    }
    mkdir(tmp, 0755);
}

static void mkdir_parent(const char *file_path) {
    if (!file_path || !file_path[0]) return;
    char tmp[256];
    snprintf(tmp, sizeof(tmp), "%s", file_path);
    char *slash = strrchr(tmp, '/');
    if (slash && slash > tmp) {
        *slash = '\0';
        mkdir_p(tmp);
    }
}

static int strcasestr_bool(const char *hay, const char *needle) {
    if (!hay || !needle || !needle[0]) return 0;
    size_t nlen = strlen(needle);
    for (const char *p = hay; *p; p++) {
        if (strncasecmp(p, needle, nlen) == 0) return 1;
    }
    return 0;
}

static int card_has_akai_usbid(int card) {
    if (card < 0) return 0;
    char path[128], buf[64];
    snprintf(path, sizeof(path), "/proc/asound/card%d/usbid", card);
    FILE *f = fopen(path, "r");
    if (!f) return 0;
    size_t n = fread(buf, 1, sizeof(buf) - 1, f);
    fclose(f);
    buf[n] = '\0';
    return strcasestr_bool(buf, "09e8:");
}

/* ---- ALSA Raw Sequencer (/dev/snd/seq) ---- */
struct alsa_seq_state {
    int fd;
    int my_client;
    int my_port;
    uint64_t last_scan_ms;
    char match_hint[64];
};

static void seq_close(struct alsa_seq_state *s) {
    if (s->fd >= 0) {
        close(s->fd);
        s->fd = -1;
    }
    s->my_client = -1;
    s->my_port = -1;
}

static int seq_open(struct alsa_seq_state *s, const char *match_hint) {
    memset(s, 0, sizeof(*s));
    s->fd = -1;
    s->my_client = -1;
    s->my_port = -1;
    snprintf(s->match_hint, sizeof(s->match_hint), "%s", match_hint && match_hint[0] ? match_hint : "LPD8");

    int fd = open("/dev/snd/seq", O_RDWR | O_NONBLOCK | O_CLOEXEC);
    if (fd < 0) return -1;

#ifdef SNDRV_SEQ_IOCTL_USER_PVERSION
    int ver = SNDRV_SEQ_VERSION;
    (void)ioctl(fd, SNDRV_SEQ_IOCTL_USER_PVERSION, &ver);
#endif

    int cid = -1;
    if (ioctl(fd, SNDRV_SEQ_IOCTL_CLIENT_ID, &cid) < 0) {
        close(fd);
        return -1;
    }

    struct snd_seq_client_info cinfo;
    memset(&cinfo, 0, sizeof(cinfo));
    cinfo.client = cid;
    if (ioctl(fd, SNDRV_SEQ_IOCTL_GET_CLIENT_INFO, &cinfo) == 0) {
        snprintf(cinfo.name, sizeof(cinfo.name), "EngineX RMX");
        (void)ioctl(fd, SNDRV_SEQ_IOCTL_SET_CLIENT_INFO, &cinfo);
    }

    struct snd_seq_port_info pinfo;
    memset(&pinfo, 0, sizeof(pinfo));
    pinfo.addr.client = (unsigned char)cid;
    pinfo.addr.port = 0;
    snprintf(pinfo.name, sizeof(pinfo.name), "RMX Control");
    pinfo.capability = SNDRV_SEQ_PORT_CAP_READ | SNDRV_SEQ_PORT_CAP_WRITE |
                       SNDRV_SEQ_PORT_CAP_SUBS_READ | SNDRV_SEQ_PORT_CAP_SUBS_WRITE |
                       SNDRV_SEQ_PORT_CAP_DUPLEX;
    pinfo.type = SNDRV_SEQ_PORT_TYPE_APPLICATION;
    pinfo.midi_channels = 16;
    if (ioctl(fd, SNDRV_SEQ_IOCTL_CREATE_PORT, &pinfo) < 0) {
        close(fd);
        return -1;
    }

    /* Subscribe to System:Announce (0:1) for hotplug/unplug */
    struct snd_seq_port_subscribe ann;
    memset(&ann, 0, sizeof(ann));
    ann.sender.client = 0;
    ann.sender.port = SNDRV_SEQ_PORT_SYSTEM_ANNOUNCE;
    ann.dest.client = (unsigned char)cid;
    ann.dest.port = pinfo.addr.port;
    (void)ioctl(fd, SNDRV_SEQ_IOCTL_SUBSCRIBE_PORT, &ann);

    s->fd = fd;
    s->my_client = cid;
    s->my_port = pinfo.addr.port;
    return 0;
}

static void seq_scan_and_connect(struct alsa_seq_state *s, struct rmx_ctrl *ctx) {
    if (s->fd < 0 || ctx->midi_connected) return;

    struct snd_seq_client_info cinfo;
    memset(&cinfo, 0, sizeof(cinfo));
    cinfo.client = -1;
    while (ioctl(s->fd, SNDRV_SEQ_IOCTL_QUERY_NEXT_CLIENT, &cinfo) == 0) {
        if (cinfo.client == s->my_client || cinfo.client == 0) continue;
        /* Reject Engine's virtual User-Legacy ports ("Midi::Out::LPD8 MIDI 1" etc.);
         * physical USB-MIDI devices are always kernel clients with card >= 0. */
        if (cinfo.type != KERNEL_CLIENT || cinfo.card < 0) continue;
        if (strncasecmp(cinfo.name, "Midi::", 6) == 0) continue;

        int matched = strcasestr_bool(cinfo.name, s->match_hint) ||
                      strcasestr_bool(cinfo.name, "LPD8") ||
                      (strcasestr_bool(cinfo.name, "Akai") && card_has_akai_usbid(cinfo.card)) ||
                      card_has_akai_usbid(cinfo.card);
        if (!matched) continue;

        struct snd_seq_port_info pinfo;
        memset(&pinfo, 0, sizeof(pinfo));
        pinfo.addr.client = (unsigned char)cinfo.client;
        pinfo.addr.port = (unsigned char)0xffu;
        while (ioctl(s->fd, SNDRV_SEQ_IOCTL_QUERY_NEXT_PORT, &pinfo) == 0) {
            unsigned int need_in = SNDRV_SEQ_PORT_CAP_READ | SNDRV_SEQ_PORT_CAP_SUBS_READ;
            if ((pinfo.capability & need_in) == need_in) {
                struct snd_seq_port_subscribe sub;
                memset(&sub, 0, sizeof(sub));
                sub.sender = pinfo.addr;
                sub.dest.client = (unsigned char)s->my_client;
                sub.dest.port = (unsigned char)s->my_port;
                if (ioctl(s->fd, SNDRV_SEQ_IOCTL_SUBSCRIBE_PORT, &sub) == 0 || errno == EBUSY) {
                    /* Akai LPD8 MK1 (09e8:0075) halts its USB endpoint if sent Note/LED feedback;
                     * only enable LED output when explicitly requested via RMX_LED_FEEDBACK=1. */
                    const char *led_env = getenv("RMX_LED_FEEDBACK");
                    int want_leds = (led_env && strcmp(led_env, "1") == 0);
                    unsigned int need_out = SNDRV_SEQ_PORT_CAP_WRITE | SNDRV_SEQ_PORT_CAP_SUBS_WRITE;
                    if (want_leds && (pinfo.capability & need_out) == need_out) {
                        struct snd_seq_port_subscribe out_sub;
                        memset(&out_sub, 0, sizeof(out_sub));
                        out_sub.sender.client = (unsigned char)s->my_client;
                        out_sub.sender.port = (unsigned char)s->my_port;
                        out_sub.dest = pinfo.addr;
                        (void)ioctl(s->fd, SNDRV_SEQ_IOCTL_SUBSCRIBE_PORT, &out_sub);
                    }
                    ctx->midi_connected = 1;
                    ctx->midi_client_id = cinfo.client;
                    ctx->midi_port_id = pinfo.addr.port;
                    snprintf(ctx->device_name, sizeof(ctx->device_name), "%s", cinfo.name);
                    __atomic_store_n(&ctx->shm->connected, 1u, __ATOMIC_RELEASE);
                    snprintf(ctx->last_event, sizeof(ctx->last_event), "Connected: %.48s", cinfo.name);
                    fprintf(stderr, "enginex-rmxd: subscribed hardware client %d:%d (%s, leds=%d)\n",
                            cinfo.client, pinfo.addr.port, cinfo.name, want_leds);
                    rmx_update_leds(ctx);
                    return;
                }
            }
        }
    }
}

static void seq_flush_leds(struct alsa_seq_state *s, struct rmx_ctrl *ctx) {
    if (s->fd < 0 || !ctx->midi_connected || !ctx->dirty_leds) return;
    ctx->dirty_leds = 0;
    const char *led_env = getenv("RMX_LED_FEEDBACK");
    if (!led_env || strcmp(led_env, "1") != 0) return;

    for (int i = 0; i < 8; i++) {
        struct snd_seq_event ev;
        memset(&ev, 0, sizeof(ev));
        int note = (ctx->pad_note[i] >= 0) ? ctx->pad_note[i] : (36 + i);
        uint8_t vel = ctx->pad_led[i];
        ev.type = vel ? SNDRV_SEQ_EVENT_NOTEON : SNDRV_SEQ_EVENT_NOTEOFF;
        ev.flags = SNDRV_SEQ_TIME_STAMP_TICK;
        ev.queue = SNDRV_SEQ_QUEUE_DIRECT;
        ev.source.client = (unsigned char)s->my_client;
        ev.source.port = (unsigned char)s->my_port;
        ev.dest.client = (unsigned char)ctx->midi_client_id;
        ev.dest.port = (unsigned char)ctx->midi_port_id;
        ev.data.note.channel = 0;
        ev.data.note.note = (unsigned char)note;
        ev.data.note.velocity = vel;
        (void)write(s->fd, &ev, sizeof(ev));
    }
}

static void seq_handle_events(struct alsa_seq_state *s, struct rmx_ctrl *ctx, uint64_t t_ms) {
    if (s->fd < 0) return;
    struct snd_seq_event evs[32];
    for (;;) {
        ssize_t n = read(s->fd, evs, sizeof(evs));
        if (n <= 0) break;
        size_t count = (size_t)n / sizeof(struct snd_seq_event);
        for (size_t i = 0; i < count; i++) {
            const struct snd_seq_event *ev = &evs[i];
            if (ev->source.client == 0) {
                if (ev->type == SNDRV_SEQ_EVENT_CLIENT_START || ev->type == SNDRV_SEQ_EVENT_PORT_START) {
                    s->last_scan_ms = 0;
                } else if (ev->type == SNDRV_SEQ_EVENT_CLIENT_EXIT) {
                    if (ctx->midi_connected && ev->data.addr.client == ctx->midi_client_id) {
                        rmx_on_usb_disconnect(ctx);
                    }
                } else if (ev->type == SNDRV_SEQ_EVENT_PORT_EXIT) {
                    if (ctx->midi_connected &&
                        ev->data.addr.client == ctx->midi_client_id &&
                        ev->data.addr.port == ctx->midi_port_id) {
                        rmx_on_usb_disconnect(ctx);
                    }
                }
                continue;
            }
            switch (ev->type) {
            case SNDRV_SEQ_EVENT_NOTEON:
                if (g_debug_midi)
                    fprintf(stderr, "[MIDI] NOTEON ch=%u note=%u vel=%u\n",
                            ev->data.note.channel, ev->data.note.note, ev->data.note.velocity);
                rmx_process_midi_msg_ch(ctx, (int)ev->data.note.channel,
                                        ev->data.note.velocity > 0 ? 0 : 1,
                                        ev->data.note.note, ev->data.note.velocity, t_ms);
                break;
            case SNDRV_SEQ_EVENT_NOTEOFF:
                if (g_debug_midi)
                    fprintf(stderr, "[MIDI] NOTEOFF ch=%u note=%u\n",
                            ev->data.note.channel, ev->data.note.note);
                rmx_process_midi_msg_ch(ctx, (int)ev->data.note.channel,
                                        1, ev->data.note.note, 0, t_ms);
                break;
            case SNDRV_SEQ_EVENT_CONTROLLER:
                if (g_debug_midi)
                    fprintf(stderr, "[MIDI] CC ch=%u cc=%u val=%d\n",
                            ev->data.control.channel, ev->data.control.param, ev->data.control.value);
                rmx_process_midi_msg_ch(ctx, (int)ev->data.control.channel,
                                        2, (int)ev->data.control.param, ev->data.control.value, t_ms);
                break;
            case SNDRV_SEQ_EVENT_PGMCHANGE:
                if (g_debug_midi)
                    fprintf(stderr, "[MIDI] PGM ch=%u pgm=%d\n",
                            ev->data.control.channel, ev->data.control.value);
                rmx_process_midi_msg_ch(ctx, (int)ev->data.control.channel,
                                        3, ev->data.control.value, 127, t_ms);
                break;
            case SNDRV_SEQ_EVENT_PITCHBEND:
                if (g_debug_midi)
                    fprintf(stderr, "[MIDI] PITCHBEND ch=%u val=%d\n",
                            ev->data.control.channel, ev->data.control.value);
                snprintf(ctx->last_midi, sizeof(ctx->last_midi),
                         "PITCH ch%u = %d", ev->data.control.channel + 1, ev->data.control.value);
                break;
            case SNDRV_SEQ_EVENT_CONTROL14:
            case SNDRV_SEQ_EVENT_NONREGPARAM:
            case SNDRV_SEQ_EVENT_REGPARAM:
                if (g_debug_midi)
                    fprintf(stderr, "[MIDI] EXT_CC type=%u ch=%u p=%u val=%d\n",
                            ev->type, ev->data.control.channel, ev->data.control.param, ev->data.control.value);
                snprintf(ctx->last_midi, sizeof(ctx->last_midi),
                         "CC14/RPN t%u ch%u p=%u v=%d", ev->type, ev->data.control.channel + 1,
                         ev->data.control.param, ev->data.control.value);
                break;
            case SNDRV_SEQ_EVENT_CHANPRESS:
            case SNDRV_SEQ_EVENT_KEYPRESS:
                if (g_debug_midi)
                    fprintf(stderr, "[MIDI] PRESS type=%u ch=%u note=%u val=%d\n",
                            ev->type, ev->data.control.channel, ev->data.note.note, ev->data.control.value);
                snprintf(ctx->last_midi, sizeof(ctx->last_midi),
                         "PRESS t%u ch%u v=%d", ev->type, ev->data.control.channel + 1, ev->data.control.value);
                break;
            default:
                /* Ignore ALSA internal port subscribe/sys announcements from overwriting lastMidi */
                if (ev->type < 60u) {
                    if (g_debug_midi)
                        fprintf(stderr, "[MIDI] RAW type=%u flags=0x%02x src=%u:%u\n",
                                ev->type, ev->flags, ev->source.client, ev->source.port);
                    snprintf(ctx->last_midi, sizeof(ctx->last_midi),
                             "RAW type=%u src=%u:%u", ev->type, ev->source.client, ev->source.port);
                }
                break;
            }
        }
    }
}

/* ---- EngineX Clock Poller (127.0.0.1:8080/v1/enginex/clock) ---- */
static void poll_enginex_clock(struct rmx_ctrl *ctx, uint64_t t_ms) {
    if (ctx->manual_bpm_override && t_ms < ctx->manual_bpm_until_ms) return;
    if (!ctx->shm->quantize) return;

    int fd = socket(AF_INET, SOCK_STREAM | SOCK_CLOEXEC, 0);
    if (fd < 0) return;

    struct timeval tv = {0, 35000}; /* 35 ms budget max */
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof(tv));

    struct sockaddr_in sa;
    memset(&sa, 0, sizeof(sa));
    sa.sin_family = AF_INET;
    sa.sin_port = htons(8080);
    sa.sin_addr.s_addr = htonl(INADDR_LOOPBACK);

    if (connect(fd, (struct sockaddr *)&sa, sizeof(sa)) == 0) {
        static const char req[] = "GET /v1/enginex/clock HTTP/1.1\r\nHost: 127.0.0.1:8080\r\nConnection: close\r\n\r\n";
        if (send(fd, req, sizeof(req) - 1, 0) > 0) {
            char buf[8192];
            size_t tot = 0;
            while (tot < sizeof(buf) - 1) {
                ssize_t r = recv(fd, buf + tot, sizeof(buf) - 1 - tot, 0);
                if (r <= 0) break;
                tot += (size_t)r;
            }
            buf[tot] = '\0';
            const char *body = strstr(buf, "\r\n\r\n");
            if (body) {
                float bpm = 0.0f, phase = 0.0f;
                int playing = 0;
                char src[32] = "";
                if (rmx_parse_clock_json_ex(body + 4, &bpm, &phase, &playing, src, sizeof(src))) {
                    ctx->shm->bpm = bpm;
                    ctx->main_playing = playing;
                    if (playing) {
                        ctx->shm->beat_phase = phase;
                        __atomic_add_fetch(&ctx->shm->beat_seq, 1u, __ATOMIC_RELEASE);
                    }
                    snprintf(ctx->clock_source, sizeof(ctx->clock_source), "%s%s", src, playing ? " SYNC" : "");
                }
            }
        }
    }
    close(fd);
}

/* ---- Minimal RawMIDI Fallback (/dev/snd/midiC*D*) if /dev/snd/seq unavailable ---- */
struct rawmidi_state {
    int fd;
    int card;
    uint8_t status;
    uint8_t d1;
    uint8_t d_have;
    uint64_t last_scan_ms;
};

static void rawmidi_close(struct rawmidi_state *rm, struct rmx_ctrl *ctx) {
    if (rm->fd >= 0) {
        close(rm->fd);
        rm->fd = -1;
        rm->card = -1;
        if (ctx && ctx->midi_connected) rmx_on_usb_disconnect(ctx);
    }
    rm->d_have = 0;
}

static void rawmidi_scan(struct rawmidi_state *rm, struct rmx_ctrl *ctx, const char *hint) {
    if (rm->fd >= 0) return;
    DIR *dir = opendir("/dev/snd");
    if (!dir) return;
    struct dirent *de;
    while ((de = readdir(dir)) != NULL) {
        int card = -1, dev = -1;
        if (sscanf(de->d_name, "midiC%dD%d", &card, &dev) != 2) continue;
        char id_path[128], cname[64] = "";
        snprintf(id_path, sizeof(id_path), "/proc/asound/card%d/id", card);
        FILE *f = fopen(id_path, "r");
        if (f) {
            size_t nr = fread(cname, 1, sizeof(cname) - 1, f);
            fclose(f);
            while (nr > 0 && (cname[nr - 1] == '\n' || cname[nr - 1] == '\r')) nr--;
            cname[nr] = '\0';
        }
        if (!strcasestr_bool(cname, hint && hint[0] ? hint : "LPD8") &&
            !strcasestr_bool(cname, "LPD8") &&
            !card_has_akai_usbid(card)) continue;

        char dev_path[128];
        snprintf(dev_path, sizeof(dev_path), "/dev/snd/%.64s", de->d_name);
        int fd = open(dev_path, O_RDWR | O_NONBLOCK | O_CLOEXEC);
        if (fd < 0) fd = open(dev_path, O_RDONLY | O_NONBLOCK | O_CLOEXEC);
        if (fd >= 0) {
            rm->fd = fd;
            rm->card = card;
            rm->status = 0;
            rm->d_have = 0;
            ctx->midi_connected = 1;
            ctx->midi_client_id = card;
            ctx->midi_port_id = dev;
            snprintf(ctx->device_name, sizeof(ctx->device_name), "%s (RawMIDI)", cname[0] ? cname : "Akai LPD8");
            __atomic_store_n(&ctx->shm->connected, 1u, __ATOMIC_RELEASE);
            snprintf(ctx->last_event, sizeof(ctx->last_event), "Connected: %.48s", ctx->device_name);
            break;
        }
    }
    closedir(dir);
}

static void rawmidi_poll_read(struct rawmidi_state *rm, struct rmx_ctrl *ctx, uint64_t t_ms) {
    if (rm->fd < 0) return;
    uint8_t buf[128];
    for (;;) {
        ssize_t n = read(rm->fd, buf, sizeof(buf));
        if (n == 0 || (n < 0 && (errno == ENODEV || errno == EIO))) {
            rawmidi_close(rm, ctx);
            return;
        }
        if (n < 0) break;
        for (ssize_t i = 0; i < n; i++) {
            uint8_t b = buf[i];
            if (b >= 0xf8) continue; /* realtime clock ignore */
            if (b & 0x80) {
                rm->status = b;
                rm->d_have = 0;
                continue;
            }
            uint8_t st = rm->status & 0xf0;
            int rch = (int)(rm->status & 0x0f);
            if (st == 0xc0) {
                rmx_process_midi_msg_ch(ctx, rch, 3, b, 127, t_ms);
            } else if (st == 0x80 || st == 0x90 || st == 0xb0) {
                if (!rm->d_have) {
                    rm->d1 = b;
                    rm->d_have = 1;
                } else {
                    rm->d_have = 0;
                    if (st == 0x90) rmx_process_midi_msg_ch(ctx, rch, b > 0 ? 0 : 1, rm->d1, b, t_ms);
                    else if (st == 0x80) rmx_process_midi_msg_ch(ctx, rch, 1, rm->d1, 0, t_ms);
                    else if (st == 0xb0) rmx_process_midi_msg_ch(ctx, rch, 2, rm->d1, b, t_ms);
                }
            }
        }
    }
}

static int check_health_http(int port) {
    int fd = socket(AF_INET, SOCK_STREAM | SOCK_CLOEXEC, 0);
    if (fd < 0) return 1;
    struct timeval tv = {1, 0};
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof(tv));
    struct sockaddr_in sa;
    memset(&sa, 0, sizeof(sa));
    sa.sin_family = AF_INET;
    sa.sin_port = htons((uint16_t)port);
    sa.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    int ok = 1;
    if (connect(fd, (struct sockaddr *)&sa, sizeof(sa)) == 0) {
        static const char req[] = "GET /health HTTP/1.0\r\n\r\n";
        if (send(fd, req, sizeof(req) - 1, 0) > 0) {
            char buf[512];
            size_t tot = 0;
            while (tot < sizeof(buf) - 1) {
                ssize_t r = recv(fd, buf + tot, sizeof(buf) - 1 - tot, 0);
                if (r <= 0) break;
                tot += (size_t)r;
                buf[tot] = '\0';
                if (strstr(buf, "200 OK") && strstr(buf, "\"ok\":true")) {
                    ok = 0;
                    break;
                }
            }
        }
    }
    close(fd);
    return ok;
}

/* ---- Local HTTP API & Mixxx Web UI (default 127.0.0.1:17840) ---- */
static int open_http_listener(int port, const char *bind_ip) {
    int fd = socket(AF_INET, SOCK_STREAM | SOCK_NONBLOCK | SOCK_CLOEXEC, 0);
    if (fd < 0) return -1;
    int one = 1;
    setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &one, sizeof(one));
    struct sockaddr_in sa;
    memset(&sa, 0, sizeof(sa));
    sa.sin_family = AF_INET;
    sa.sin_port = htons((uint16_t)port);
    sa.sin_addr.s_addr = (bind_ip && strcmp(bind_ip, "0.0.0.0") == 0)
                       ? htonl(INADDR_ANY)
                       : (bind_ip ? inet_addr(bind_ip) : htonl(INADDR_LOOPBACK));
    if (sa.sin_addr.s_addr == INADDR_NONE) sa.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    if (bind(fd, (struct sockaddr *)&sa, sizeof(sa)) < 0 || listen(fd, 16) < 0) {
        close(fd);
        return -1;
    }
    return fd;
}

static int query_param(const char *qs, const char *key, char *out, size_t cap) {
    if (!qs || !key || !key[0]) return -1;
    size_t klen = strlen(key);
    const char *p = qs;
    while (p && *p) {
        if (strncmp(p, key, klen) == 0 && p[klen] == '=') {
            p += klen + 1;
            const char *amp = strchr(p, '&');
            size_t len = amp ? (size_t)(amp - p) : strlen(p);
            if (len >= cap) len = cap - 1;
            memcpy(out, p, len);
            out[len] = '\0';
            return 0;
        }
        p = strchr(p, '&');
        if (p) p++;
    }
    return -1;
}

static void send_all(int fd, const char *buf, size_t len) {
    size_t sent = 0;
    while (sent < len) {
        ssize_t r = send(fd, buf + sent, len - sent, MSG_NOSIGNAL);
        if (r < 0) {
            if (errno == EINTR) continue;
            if (errno == EAGAIN || errno == EWOULDBLOCK) {
                struct pollfd pfd = { .fd = fd, .events = POLLOUT };
                if (poll(&pfd, 1, 250) <= 0) break;
                continue;
            }
            break;
        }
        if (r == 0) break;
        sent += (size_t)r;
    }
}

static void handle_http_client(int cfd, struct rmx_ctrl *ctx, uint64_t t_ms) {
    char req[8192];
    ssize_t n = recv(cfd, req, sizeof(req) - 1, 0);
    if (n <= 0) { close(cfd); return; }
    req[n] = '\0';

    char method[16] = "", url[512] = "";
    if (sscanf(req, "%15s %511s", method, url) != 2) { close(cfd); return; }

    char *qs = strchr(url, '?');
    if (qs) { *qs = '\0'; qs++; }

    const char *hdr_end = strstr(req, "\r\n\r\n");
    if (!qs && hdr_end && strcmp(method, "POST") == 0) qs = (char *)(hdr_end + 4);

    if (strcmp(method, "GET") == 0 && (strcmp(url, "/") == 0 || strcmp(url, "/index.html") == 0)) {
        size_t htmllen = sizeof(MIXXX_UI_HTML) - 1u;
        char hdr[256];
        int hlen = snprintf(hdr, sizeof(hdr),
                            "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\n"
                            "Content-Length: %zu\r\nConnection: close\r\n\r\n", htmllen);
        if (hlen > 0) {
            size_t hsz = (size_t)hlen < sizeof(hdr) ? (size_t)hlen : sizeof(hdr) - 1u;
            send_all(cfd, hdr, hsz);
        }
        send_all(cfd, MIXXX_UI_HTML, htmllen);
        close(cfd);
        return;
    }

    char body[4096];
    const char *status = "200 OK";
    char val[64];

    if (strcmp(url, "/api/upload") == 0 && strcmp(method, "POST") == 0) {
        int slot = (query_param(qs, "slot", val, sizeof(val)) == 0) ? atoi(val) : -1;
        long clen = 0;
        if (hdr_end) {
            for (const char *p = req; *p && p < hdr_end; p++) {
                if (strncasecmp(p, "Content-Length:", 15) == 0) {
                    clen = atol(p + 15);
                    break;
                }
            }
        }
        int uploaded = 0;
        if (hdr_end && slot >= 0 && slot < (int)SC_RMX_SAMPLE_SLOTS &&
            clen > 44 && clen <= (4L << 20)) {
            char *wbuf = (char *)malloc((size_t)clen);
            if (wbuf) {
                size_t head_bytes = (size_t)((req + n) - (hdr_end + 4));
                if (head_bytes > (size_t)clen) head_bytes = (size_t)clen;
                memcpy(wbuf, hdr_end + 4, head_bytes);
                size_t got = head_bytes;
                struct pollfd rpfd = { .fd = cfd, .events = POLLIN };
                while (got < (size_t)clen) {
                    if (poll(&rpfd, 1, 500) <= 0) break;
                    ssize_t r = recv(cfd, wbuf + got, (size_t)clen - got, 0);
                    if (r <= 0) break;
                    got += (size_t)r;
                }
                if (got == (size_t)clen &&
                    memcmp(wbuf, "RIFF", 4) == 0 && memcmp(wbuf + 8, "WAVE", 4) == 0) {
                    char bdir[300], wpath[512];
                    const char *base = ctx->bank_dir[0] ? ctx->bank_dir : RMX_DEFAULT_BANK_DIR;
                    snprintf(bdir, sizeof(bdir), "%s/bank%d", base, ctx->active_bank + 1);
                    mkdir_p(bdir);
                    snprintf(wpath, sizeof(wpath), "%s/%d.wav", bdir, slot + 1);
                    FILE *wf = fopen(wpath, "wb");
                    if (wf) {
                        if (fwrite(wbuf, 1, got, wf) == got) uploaded = 1;
                        fclose(wf);
                        if (uploaded) {
                            rmx_load_bank(ctx, ctx->active_bank);
                            snprintf(ctx->last_event, sizeof(ctx->last_event), "WAV loaded -> Pad %d", slot + 1);
                        }
                    }
                }
                free(wbuf);
            }
        }
        if (!uploaded) {
            status = "400 Bad Request";
            snprintf(body, sizeof(body), "{\"error\":\"invalid WAV upload\"}");
        } else {
            rmx_format_state_json(ctx, body, sizeof(body));
        }
    } else if (strcmp(url, "/health") == 0) {
        snprintf(body, sizeof(body), "{\"ok\":true}");
    } else if (strcmp(url, "/api/pad") == 0 || strcmp(url, "/api/trigger") == 0) {
        int slot = (query_param(qs, "slot", val, sizeof(val)) == 0) ? atoi(val) : 0;
        float vel = (query_param(qs, "vel", val, sizeof(val)) == 0) ? (float)atof(val) : 0.9f;
        int down = (query_param(qs, "down", val, sizeof(val)) == 0) ? atoi(val) : 1;
        __atomic_store_n(&ctx->shm->connected, 1u, __ATOMIC_RELEASE);
        if (query_param(qs, "fxpad", val, sizeof(val)) == 0) {
            rmx_fxstation_pad(ctx, atoi(val), (int)(vel * 127.0f), down, 0, t_ms);
        } else if (down && slot >= 0 && slot < (int)SC_RMX_SAMPLE_SLOTS) {
            ctx->shm->xpad_instrument = (uint32_t)slot;
            ctx->shm->trig_vel[slot] = rmx_clampf(vel, 0.1f, 1.0f);
            __atomic_add_fetch(&ctx->shm->trig_seq[slot], 1u, __ATOMIC_RELEASE);
            rmx_update_leds(ctx);
        }
        rmx_format_state_json(ctx, body, sizeof(body));
    } else if (strcmp(url, "/api/selector") == 0) {
        int pad = (query_param(qs, "pad", val, sizeof(val)) == 0) ? atoi(val) : 0;
        int is_long = (query_param(qs, "long", val, sizeof(val)) == 0) ? atoi(val) : 0;
        __atomic_store_n(&ctx->shm->connected, 1u, __ATOMIC_RELEASE);
        rmx_exec_selector(ctx, pad, is_long, t_ms);
        rmx_format_state_json(ctx, body, sizeof(body));
    } else if (strcmp(url, "/api/learn") == 0) {
        if (query_param(qs, "cancel", val, sizeof(val)) == 0 && atoi(val)) {
            ctx->learn_kind = RMX_LEARN_NONE;
        } else if (query_param(qs, "reset", val, sizeof(val)) == 0 && atoi(val)) {
            for (int i = 0; i < 8; i++) ctx->knob_cc[i] = ctx->pad_note[i] = ctx->pad_cc[i] = -1;
            ctx->learn_kind = RMX_LEARN_NONE;
            ctx->dirty_conf = 1;
            snprintf(ctx->last_event, sizeof(ctx->last_event), "Option A mapping reset");
        } else if (query_param(qs, "kind", val, sizeof(val)) == 0) {
            char idx_s[16] = "0";
            (void)query_param(qs, "idx", idx_s, sizeof(idx_s));
            ctx->learn_idx = atoi(idx_s) & 7;
            ctx->learn_expires_ms = t_ms + 10000ULL;
            if (strcmp(val, "knob") == 0) ctx->learn_kind = RMX_LEARN_KNOB;
            else if (strcmp(val, "pad") == 0) ctx->learn_kind = RMX_LEARN_PAD_NOTE;
            else if (strcmp(val, "cc") == 0) ctx->learn_kind = RMX_LEARN_PAD_CC;
        }
        rmx_format_state_json(ctx, body, sizeof(body));
    } else if (strcmp(url, "/api/control") == 0) {
        struct sc_rmx_shm *s = ctx->shm;
        __atomic_store_n(&s->connected, 1u, __ATOMIC_RELEASE);
        if (query_param(qs, "enabled", val, sizeof(val)) == 0) {
            (void)val;
            /* Safe subset: the Engine DSP hook is deliberately absent. */
            s->enabled = 0u;
        }
        if (query_param(qs, "knobPreset", val, sizeof(val)) == 0) {
            int kp = atoi(val);
            if (kp >= 0 && kp <= 2) {
                ctx->knob_preset = (uint32_t)kp;
                for (int k = 0; k < 8; k++) ctx->knob_cc[k] = -1;
                snprintf(ctx->last_event, sizeof(ctx->last_event), "Preset Knobs -> %s",
                         kp == 1 ? "CC 1-8" : (kp == 2 ? "7 Knobs K2-K8" : "Mixxx Auto"));
            }
        }
        if (query_param(qs, "sceneType", val, sizeof(val)) == 0) {
            int st = atoi(val);
            if (st >= 0 && st < (int)SC_RMX_SCENE_COUNT) s->scene_type = (uint32_t)st;
        }
        if (query_param(qs, "xpadInst", val, sizeof(val)) == 0) {
            int xi = atoi(val);
            if (xi >= 0 && xi < 4) s->xpad_instrument = (uint32_t)xi;
        }
        if (query_param(qs, "xpadRoll", val, sizeof(val)) == 0) {
            int xr = atoi(val);
            if (xr >= 0 && xr <= 5) {
                ctx->latched_roll = (uint32_t)xr;
                rmx_recompute_xpad_roll(ctx);
            }
        }
        if (query_param(qs, "sourceInput", val, sizeof(val)) == 0) s->source_input = atoi(val) ? 1u : 0u;
        if (query_param(qs, "sourceXPad", val, sizeof(val)) == 0) s->source_xpad = atoi(val) ? 1u : 0u;
        if (query_param(qs, "bank", val, sizeof(val)) == 0) rmx_load_bank(ctx, atoi(val));
        if (query_param(qs, "overdub", val, sizeof(val)) == 0) s->overdub_on = atoi(val) ? 1u : 0u;
        if (query_param(qs, "overdubClear", val, sizeof(val)) == 0 && atoi(val))
            __atomic_add_fetch(&s->overdub_clear_seq, 1u, __ATOMIC_RELEASE);
        if (query_param(qs, "quantize", val, sizeof(val)) == 0) s->quantize = atoi(val) ? 1u : 0u;
        if (query_param(qs, "band0", val, sizeof(val)) == 0) s->band_knob[0] = rmx_clampf((float)atof(val), 0.0f, 1.0f);
        if (query_param(qs, "band1", val, sizeof(val)) == 0) s->band_knob[1] = rmx_clampf((float)atof(val), 0.0f, 1.0f);
        if (query_param(qs, "band2", val, sizeof(val)) == 0) s->band_knob[2] = rmx_clampf((float)atof(val), 0.0f, 1.0f);
        if (query_param(qs, "scene", val, sizeof(val)) == 0) s->scene_knob = rmx_clampf((float)atof(val), 0.0f, 1.0f);
        if (query_param(qs, "time", val, sizeof(val)) == 0) s->subparam_time = rmx_clampf((float)atof(val), 0.0f, 1.0f);
        if (query_param(qs, "res", val, sizeof(val)) == 0) s->subparam_res = rmx_clampf((float)atof(val), 0.0f, 1.0f);
        if (query_param(qs, "pitch", val, sizeof(val)) == 0) s->sampler_pitch = rmx_clampf((float)atof(val), 0.5f, 2.0f);
        if (query_param(qs, "level", val, sizeof(val)) == 0) s->sampler_level = rmx_clampf((float)atof(val), 0.0f, 1.5f);
        if (query_param(qs, "bpm", val, sizeof(val)) == 0) {
            float b = (float)atof(val);
            if (b >= 40.0f && b <= 240.0f) { s->bpm = b; ctx->manual_bpm_override = 1; ctx->manual_bpm_until_ms = t_ms + 8000ULL; }
        }
        ctx->dirty_conf = 1;
        rmx_update_leds(ctx);
        rmx_format_state_json(ctx, body, sizeof(body));
    } else if (strcmp(url, "/api/state") == 0) {
        rmx_format_state_json(ctx, body, sizeof(body));
    } else {
        status = "404 Not Found";
        snprintf(body, sizeof(body), "{\"error\":\"not found\"}");
    }

    char hdr[512];
    int hlen = snprintf(hdr, sizeof(hdr),
                        "HTTP/1.1 %s\r\nContent-Type: application/json\r\n"
                        "Access-Control-Allow-Origin: *\r\nContent-Length: %zu\r\nConnection: close\r\n\r\n",
                        status, strlen(body));
    if (hlen > 0) {
        size_t hsz = (size_t)hlen < sizeof(hdr) ? (size_t)hlen : sizeof(hdr) - 1u;
        send_all(cfd, hdr, hsz);
    }
    send_all(cfd, body, strlen(body));
    close(cfd);
}

int main(int argc, char **argv) {
    int http_port = getenv("RMX_HTTP_PORT") ? atoi(getenv("RMX_HTTP_PORT")) : 17840;
    if (argc > 1 && strcmp(argv[1], "--health") == 0) {
        return check_health_http(http_port);
    }

    setvbuf(stderr, NULL, _IOLBF, 0);
    signal(SIGINT, on_sig);
    signal(SIGTERM, on_sig);
    signal(SIGPIPE, SIG_IGN);

    const char *shm_path = getenv("RMX_SHM_PATH");
    if (!shm_path || !shm_path[0]) shm_path = SC_RMX_SHM_PATH;
    const char *conf_path = getenv("RMX_CONF_PATH");
    if (!conf_path || !conf_path[0]) conf_path = RMX_DEFAULT_CONF_PATH;
    const char *bank_dir = getenv("RMX_BANK_DIR");
    if (!bank_dir || !bank_dir[0]) bank_dir = RMX_DEFAULT_BANK_DIR;
    const char *match_hint = getenv("RMX_MIDI_MATCH");

    const char *dbg_env = getenv("RMX_DEBUG_MIDI");
    g_debug_midi = (dbg_env && strcmp(dbg_env, "1") == 0);

    mkdir_parent(conf_path);
    mkdir_p(bank_dir);
    for (int b = 1; b <= 4; b++) {
        char bdir[300];
        snprintf(bdir, sizeof(bdir), "%s/bank%d", bank_dir, b);
        mkdir_p(bdir);
    }

    int shm_fd = open(shm_path, O_CREAT | O_RDWR | O_CLOEXEC, 0666);
    if (shm_fd < 0) {
        perror("enginex-rmxd: open shm");
        return 1;
    }
    if (ftruncate(shm_fd, (off_t)sizeof(struct sc_rmx_shm)) != 0) {
        perror("enginex-rmxd: ftruncate shm");
        close(shm_fd);
        return 1;
    }
    void *mapped = mmap(NULL, sizeof(struct sc_rmx_shm), PROT_READ | PROT_WRITE, MAP_SHARED, shm_fd, 0);
    close(shm_fd);
    if (mapped == MAP_FAILED) {
        perror("enginex-rmxd: mmap shm");
        return 1;
    }

    struct rmx_ctrl ctx;
    rmx_ctrl_init(&ctx, (struct sc_rmx_shm *)mapped, conf_path, bank_dir);
    (void)rmx_config_load(&ctx);
    /* Never inherit an old config's audio-enable bit while this safe subset has
     * no Engine consumer. A future DSP implementation must add its own gate. */
    __atomic_store_n(&ctx.shm->enabled, 0u, __ATOMIC_RELEASE);
    __atomic_store_n(&ctx.shm->connected, 1u, __ATOMIC_RELEASE); /* live for UI even before USB plug */

    struct alsa_seq_state seq;
    struct rawmidi_state rmidi;
    memset(&rmidi, 0, sizeof(rmidi));
    rmidi.fd = -1;
    rmidi.card = -1;

    int use_rawmidi = (seq_open(&seq, match_hint) != 0);
    if (!use_rawmidi) {
        seq_scan_and_connect(&seq, &ctx);
    } else {
        rawmidi_scan(&rmidi, &ctx, match_hint);
    }

    const char *bind_ip = getenv("RMX_HTTP_BIND");
    int http_fd = open_http_listener(http_port, bind_ip);
    uint64_t last_clock_ms = 0, last_conf_ms = 0;

    fprintf(stderr, "enginex-rmxd: ready (shm=%s, http=%s:%d, backend=%s, midi=%s)\n",
            shm_path, bind_ip ? bind_ip : "127.0.0.1", http_port,
            use_rawmidi ? "rawmidi" : "alsa-seq",
            ctx.midi_connected ? ctx.device_name : "waiting");

    while (!g_stop) {
        struct pollfd pfds[2];
        int npfd = 0;
        if (!use_rawmidi && seq.fd >= 0) {
            pfds[npfd].fd = seq.fd;
            pfds[npfd].events = POLLIN;
            pfds[npfd].revents = 0;
            npfd++;
        } else if (use_rawmidi && rmidi.fd >= 0) {
            pfds[npfd].fd = rmidi.fd;
            pfds[npfd].events = POLLIN;
            pfds[npfd].revents = 0;
            npfd++;
        }
        if (http_fd >= 0) {
            pfds[npfd].fd = http_fd;
            pfds[npfd].events = POLLIN;
            pfds[npfd].revents = 0;
            npfd++;
        }

        if (npfd > 0) (void)poll(pfds, (nfds_t)npfd, 50);
        else { struct timespec ts = {0, 50000000L}; nanosleep(&ts, NULL); }

        uint64_t t_ms = now_ms();

        if (!use_rawmidi) {
            if (seq.fd < 0 && (t_ms - seq.last_scan_ms) >= 1500ULL) {
                seq.last_scan_ms = t_ms;
                if (seq_open(&seq, match_hint) == 0) seq_scan_and_connect(&seq, &ctx);
            }
            if (seq.fd >= 0) {
                seq_handle_events(&seq, &ctx, t_ms);
                if (!ctx.midi_connected && (t_ms - seq.last_scan_ms) >= 1000ULL) {
                    seq.last_scan_ms = t_ms;
                    seq_scan_and_connect(&seq, &ctx);
                }
                seq_flush_leds(&seq, &ctx);
            }
        } else {
            rawmidi_poll_read(&rmidi, &ctx, t_ms);
            if (rmidi.fd < 0 && (t_ms - rmidi.last_scan_ms) >= 1000ULL) {
                rmidi.last_scan_ms = t_ms;
                rawmidi_scan(&rmidi, &ctx, match_hint);
            }
        }

        if (http_fd >= 0) {
            for (;;) {
                int cfd = accept(http_fd, NULL, NULL);
                if (cfd < 0) break;
                (void)fcntl(cfd, F_SETFD, FD_CLOEXEC);
                struct timeval ctv = {0, 400000};
                setsockopt(cfd, SOL_SOCKET, SO_RCVTIMEO, &ctv, sizeof(ctv));
                setsockopt(cfd, SOL_SOCKET, SO_SNDTIMEO, &ctv, sizeof(ctv));
                handle_http_client(cfd, &ctx, t_ms);
            }
        }

        rmx_tick_long_presses(&ctx, t_ms);

        if ((t_ms - last_clock_ms) >= 50ULL) {
            last_clock_ms = t_ms;
            poll_enginex_clock(&ctx, t_ms);
        }
        if (ctx.dirty_conf && (t_ms - last_conf_ms) >= 1500ULL) {
            last_conf_ms = t_ms;
            ctx.dirty_conf = 0;
            (void)rmx_config_save(&ctx);
        }
    }

    /* Clean shutdown: zero held FX and connected flag, keep SHM mapping valid */
    rmx_on_usb_disconnect(&ctx);
    __atomic_store_n(&ctx.shm->connected, 0u, __ATOMIC_RELEASE);
    (void)rmx_config_save(&ctx);
    seq_close(&seq);
    rawmidi_close(&rmidi, NULL);
    if (http_fd >= 0) close(http_fd);
    munmap(mapped, sizeof(struct sc_rmx_shm));
    return 0;
}
