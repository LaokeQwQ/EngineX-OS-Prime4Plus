/* Sandbox only: an ALSA sequencer stand-in for a deck's own control surface. Never ship this library.
 *
 * On a deck the panel MCU is a kernel serial-MIDI card behind the ALSA sequencer; the build-host sandbox has
 * no /dev/snd, so stock Engine finds no controller, never loads the board's <board>_Controller_Assignments.qml
 * and sends no LED output. Preloaded after the UI hook (LD_PRELOAD=...:libengine-ui-hook.so:<this>), this file
 * defines every snd_seq_* function Engine imports and presents one kernel client with one duplex port, named
 * like the deck's panel. Everything Engine (after the hook, which forwards to this snd_seq_event_output_direct)
 * sends to that port is written to CTLSEQ_TRACE as raw MIDI bytes with a monotonic timestamp; button presses are
 * injected into Engine's real MIDI input path from a loopback HTTP control port, so the stock assignment
 * handles them exactly as a press on the panel.
 *
 * Environment: CTLSEQ_CLIENT_NAME, CTLSEQ_PORT_NAME (panel names), CTLSEQ_CARD (the client's card number, default 1;
 * Engine only looks it up in sysfs), CTLSEQ_TRACE (default /tmp/ctlseq-trace.log), CTLSEQ_HTTP_PORT (default 8098),
 * CTLSEQ_DEBUG=1
 * (log every sequencer call to stderr), CTLSEQ_IDENTITY (hex reply to a MIDI Identity Request; default JP21's with panel firmware 1.3.0.2:
 * Engine reads the version from bytes 11-14 and quits to update the panel when it differs from the image's).
 * CTLSEQ_MIXER_IDENTITY: the hex reply of the PRIME 4s' mixer hardware (panel_identity.py <root> JC11 Mixer). With it the client has a second port that
 * works as that hardware does, by its own program: it is told how to work by SysEx 63 (0 = by itself, 1 = as a computer's sound card, 2 = Engine mixes),
 * answers 0 and 1, sends its lights again when that changes, and says how a CUE button stands (SysEx 4D, and note 13 when one is pressed, except for a
 * computer's channels). What it does then with the sound is dvs-sandbox-fixture.c's part, which asks enginex_sbx_mixer_way().
 * CTLSEQ_DISPLAY1, CTLSEQ_DISPLAY2: "<client name>|<port name>|<identity reply>" (panel_identity.py <root> <board> Display): the displays in the jog
 * wheels, each a card of its own. They answer as the real ones do: who they are, that their pictures are decoded, and one confirmation for each piece of a
 * cover (SysEx 0F). Every message they get is kept whole in CTLSEQ_DISPLAY_LOG (default /tmp/wheel-display.bin): one byte which display, eight bytes
 * CLOCK_MONOTONIC in us, four bytes length (host order), the message. wheel_display.py reads it.
 * HTTP (GET, one request per connection): /display?refuse=<n>&lose=<n> (the n-th piece from now is refused, or never confirmed) /note?ch=&note=&vel=  /cc?ch=&cc=&val=  /press?ch=&note=&ms=  /way[?set=] (how the mixer works now)  /cue[?set=] (its CUE states, bit 0 = CH1)
 * /mark?l=<label>  /count (number of output events so far)  /plan (CTLSEQ_PLAN).
 *   arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -shared -fPIC -o controller-seq-fixture.so \
 *       controller-seq-fixture.c -ldl -lpthread */
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <poll.h>
#include <pthread.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

#define EV_NOTEON 6
#define EV_NOTEOFF 7
#define EV_CONTROLLER 10
#define EV_SYSEX 130
#define ADDR_SUBSCRIBERS 254
#define ADDR_BROADCAST 255
#define CAP_READ 1u
#define CAP_WRITE 2u
#define CAP_SUBS_READ 0x20u
#define CAP_SUBS_WRITE 0x40u
#define CAP_DUPLEX 0x10u
#define TYPE_MIDI_GENERIC (1u << 1)
#define TYPE_HARDWARE (1u << 16)
#define TYPE_PORT (1u << 19)

typedef struct { uint8_t client, port; } seq_addr;
typedef struct {
    uint8_t type, flags, tag, queue;
    uint32_t time[2];
    seq_addr source, dest;
    union {
        struct { uint8_t channel, note, velocity, off_velocity; uint32_t duration; } note;
        struct { uint8_t channel, unused[3]; uint32_t param; int32_t value; } control;
        struct { uint32_t len; void *ptr; } __attribute__((packed)) ext;
        uint8_t raw[12];
    } data;
} seq_event;
_Static_assert(sizeof(seq_event) == 28, "snd_seq_event_t is 28 bytes on armhf and aarch64");

typedef struct { int client, type, card, pid, num_ports; char name[64]; } client_info;
typedef struct { int client, port, midi_channels, ts, ts_real, ts_queue; unsigned caps, type; char name[64]; } port_info;
typedef struct { int input_pool, output_pool, output_room; } client_pool;
typedef struct { seq_addr sender, dest; int real, update; } port_sub;
typedef struct { unsigned tempo; int ppq; } queue_tempo;

#define MAX_HANDLES 16
#define MAX_PORTS 32
#define MAX_SUBS 64
#define QLEN 1024
struct handle {
    int used, client, rfd, wfd, nonblock;
    char name[64];
    seq_event q[QLEN];
    unsigned char qbuf[QLEN][64]; // SysEx payloads of queued input
    unsigned head, tail;
    seq_event cur;
    unsigned char curbuf[64];
};
static struct handle handles[MAX_HANDLES];
static struct { int used; seq_addr addr; char name[64]; unsigned caps, type; } uports[MAX_PORTS];
static struct { int used; seq_addr from, to; } subs[MAX_SUBS];
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
static int next_client = 128;
static int dbg = -1;
static FILE *trace;
static uint64_t t0, out_count;
static const int ctl_client = 24;
#define DISPLAYS 2
#define DISPLAY_CLIENT 25 // and 26
#define DISPLAY_MAX (1u << 18)
static struct { unsigned char *msg; unsigned n; } display_in[DISPLAYS]; // a message that is still coming, in pieces
static FILE *display_log;
static int display_refuse, display_lose;

static const char *env(const char *k, const char *d) { const char *v = getenv(k); return v && *v ? v : d; }
static int ctl_card(void) { return atoi(env("CTLSEQ_CARD", "1")); }
static uint64_t now_us(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000000u + (uint64_t)ts.tv_nsec / 1000u;
}
static void dlog(const char *fmt, ...) {
    if (dbg < 0) dbg = atoi(env("CTLSEQ_DEBUG", "0"));
    if (!dbg) return;
    va_list ap;
    va_start(ap, fmt);
    fprintf(stderr, "CTLSEQ ");
    vfprintf(stderr, fmt, ap);
    fputc('\n', stderr);
    va_end(ap);
}
// Caller holds mu.
static void trace_line(const char *dir, const unsigned char *b, unsigned n, const char *extra) {
    if (!trace) {
        trace = fopen(env("CTLSEQ_TRACE", "/tmp/ctlseq-trace.log"), "a");
        if (!trace) return;
        setvbuf(trace, NULL, _IOLBF, 0);
    }
    if (!t0) t0 = now_us();
    fprintf(trace, "%.3f %s", (double)(now_us() - t0) / 1000.0, dir);
    for (unsigned i = 0; i < n; i++) fprintf(trace, " %02X", b[i]);
    if (extra) fprintf(trace, " %s", extra);
    fputc('\n', trace);
}

// Part 0 client name, 1 port name, 2 identity of display d; NULL without that display.
static const char *display_part(int d, int part, char *out, size_t cap) {
    char key[32];
    snprintf(key, sizeof key, "CTLSEQ_DISPLAY%d", d + 1);
    const char *v = d >= 0 && d < DISPLAYS ? getenv(key) : NULL;
    if (!v || !*v) return NULL;
    while (part-- > 0) { v = strchr(v, '|'); if (!v) return NULL; v++; }
    snprintf(out, cap, "%.*s", (int)strcspn(v, "|"), v);
    return out;
}
static int is_display(int c) { char b[8]; return c >= DISPLAY_CLIENT && c < DISPLAY_CLIENT + DISPLAYS && display_part(c - DISPLAY_CLIENT, 0, b, sizeof b) != NULL; }

static struct handle *H(void *h) {
    struct handle *p = h;
    return p >= handles && p < handles + MAX_HANDLES && p->used ? p : NULL;
}
static const char *client_name(int c) {
    if (c == 0) return "System";
    if (c == 14) return "Midi Through";
    if (c == ctl_client) return env("CTLSEQ_CLIENT_NAME", "SC LIVE 4");
    static char display_name[DISPLAYS][64];
    if (is_display(c)) return display_part(c - DISPLAY_CLIENT, 0, display_name[c - DISPLAY_CLIENT], sizeof display_name[0]);
    for (int i = 0; i < MAX_HANDLES; i++) if (handles[i].used && handles[i].client == c) return handles[i].name;
    return NULL;
}
static int client_ports(int c, port_info *out, int max) {
    int n = 0;
    port_info p;
    memset(&p, 0, sizeof p);
    p.client = c;
    if (c == 0) {
        const char *names[2] = {"Timer", "Announce"};
        for (int i = 0; i < 2 && n < max; i++) {
            p.port = i; snprintf(p.name, sizeof p.name, "%s", names[i]);
            p.caps = CAP_READ | CAP_SUBS_READ | (i ? 0 : CAP_WRITE | CAP_SUBS_WRITE); p.type = 0;
            out[n++] = p;
        }
    } else if (c == 14) {
        p.port = 0; snprintf(p.name, sizeof p.name, "Midi Through Port-0");
        p.caps = CAP_READ | CAP_WRITE | CAP_SUBS_READ | CAP_SUBS_WRITE; p.type = TYPE_MIDI_GENERIC | TYPE_PORT;
        if (n < max) out[n++] = p;
    } else if (c == ctl_client) {
        p.port = 0; snprintf(p.name, sizeof p.name, "%s", env("CTLSEQ_PORT_NAME", "SC LIVE 4 MIDI 1"));
        p.caps = CAP_READ | CAP_WRITE | CAP_SUBS_READ | CAP_SUBS_WRITE | CAP_DUPLEX;
        p.type = TYPE_MIDI_GENERIC | TYPE_HARDWARE | TYPE_PORT;
        if (n < max) out[n++] = p;
        if (getenv("CTLSEQ_MIXER_IDENTITY") && n < max) { p.port = 1; snprintf(p.name, sizeof p.name, "Mixer MIDI 2"); out[n++] = p; }
    } else if (is_display(c)) {
        p.port = 0;
        if (!display_part(c - DISPLAY_CLIENT, 1, p.name, sizeof p.name)) return n;
        p.caps = CAP_READ | CAP_WRITE | CAP_SUBS_READ | CAP_SUBS_WRITE | CAP_DUPLEX;
        p.type = TYPE_MIDI_GENERIC | TYPE_HARDWARE | TYPE_PORT;
        if (n < max) out[n++] = p;
    } else {
        for (int i = 0; i < MAX_PORTS && n < max; i++)
            if (uports[i].used && uports[i].addr.client == c) {
                p.port = uports[i].addr.port; snprintf(p.name, sizeof p.name, "%s", uports[i].name);
                p.caps = uports[i].caps; p.type = uports[i].type;
                out[n++] = p;
            }
    }
    return n;
}
static int fill_client(int c, client_info *ci) {
    const char *name = client_name(c);
    if (!name) return -ENOENT;
    memset(ci, 0, sizeof *ci);
    ci->client = c;
    ci->type = c < 128 ? 2 : 1; // KERNEL_CLIENT 2, USER_CLIENT 1
    ci->card = c == ctl_client ? ctl_card() : is_display(c) ? ctl_card() + 1 + c - DISPLAY_CLIENT : -1;
    ci->pid = c < 128 ? -1 : getpid();
    snprintf(ci->name, sizeof ci->name, "%s", name);
    port_info tmp[MAX_PORTS];
    ci->num_ports = client_ports(c, tmp, MAX_PORTS);
    return 0;
}
static int client_list(int *out, int max) {
    int n = 0;
    out[n++] = 0; out[n++] = 14; out[n++] = ctl_client;
    for (int d = 0; d < DISPLAYS; d++) if (is_display(DISPLAY_CLIENT + d)) out[n++] = DISPLAY_CLIENT + d;
    for (int i = 0; i < MAX_HANDLES && n < max; i++) if (handles[i].used) out[n++] = handles[i].client;
    for (int i = 0; i < n; i++) for (int j = i + 1; j < n; j++) if (out[j] < out[i]) { int t = out[i]; out[i] = out[j]; out[j] = t; }
    return n;
}

// ---- open / close / identity
int snd_seq_open(void **seq, const char *name, int streams, int mode) {
    pthread_mutex_lock(&mu);
    int i = 0;
    while (i < MAX_HANDLES && handles[i].used) i++;
    if (i == MAX_HANDLES) { pthread_mutex_unlock(&mu); return -ENOMEM; }
    int fds[2];
    if (pipe2(fds, O_CLOEXEC | O_NONBLOCK)) { pthread_mutex_unlock(&mu); return -errno; }
    struct handle *h = &handles[i];
    memset(h, 0, sizeof *h);
    h->used = 1; h->client = next_client++; h->rfd = fds[0]; h->wfd = fds[1]; h->nonblock = mode & 1;
    snprintf(h->name, sizeof h->name, "Client-%d", h->client);
    *seq = h;
    pthread_mutex_unlock(&mu);
    dlog("open name=%s streams=%d mode=%d -> client %d", name ? name : "(null)", streams, mode, h->client);
    return 0;
}
int snd_seq_close(void *seq) {
    pthread_mutex_lock(&mu);
    struct handle *h = H(seq);
    if (h) {
        for (int i = 0; i < MAX_PORTS; i++) if (uports[i].used && uports[i].addr.client == h->client) uports[i].used = 0;
        for (int i = 0; i < MAX_SUBS; i++)
            if (subs[i].used && (subs[i].from.client == h->client || subs[i].to.client == h->client)) subs[i].used = 0;
        close(h->rfd); close(h->wfd);
        dlog("close client %d", h->client);
        h->used = 0;
    }
    pthread_mutex_unlock(&mu);
    return 0;
}
int snd_seq_client_id(void *seq) { struct handle *h = H(seq); return h ? h->client : -EINVAL; }
int snd_seq_set_client_name(void *seq, const char *name) {
    struct handle *h = H(seq);
    if (!h) return -EINVAL;
    pthread_mutex_lock(&mu);
    snprintf(h->name, sizeof h->name, "%s", name ? name : "");
    pthread_mutex_unlock(&mu);
    dlog("client %d name=%s", h->client, h->name);
    return 0;
}
int snd_seq_set_input_buffer_size(void *seq, size_t n) { (void)seq; (void)n; return 0; }
int snd_seq_set_output_buffer_size(void *seq, size_t n) { (void)seq; (void)n; return 0; }
size_t snd_seq_client_pool_sizeof(void) { return sizeof(client_pool); }
void snd_seq_client_pool_set_input_pool(client_pool *p, size_t n) { p->input_pool = (int)n; }
int snd_seq_get_client_pool(void *seq, client_pool *p) { (void)seq; memset(p, 0, sizeof *p); p->input_pool = 200; p->output_pool = 500; return 0; }
int snd_seq_set_client_pool(void *seq, client_pool *p) { (void)seq; (void)p; return 0; }

// ---- client / port info
size_t snd_seq_client_info_sizeof(void) { return sizeof(client_info); }
void snd_seq_client_info_set_client(client_info *ci, int c) { ci->client = c; }
int snd_seq_client_info_get_client(const client_info *ci) { return ci->client; }
const char *snd_seq_client_info_get_name(client_info *ci) { return ci->name; }
int snd_seq_client_info_get_card(const client_info *ci) { return ci->card; }
int snd_seq_get_any_client_info(void *seq, int c, client_info *ci) {
    (void)seq;
    pthread_mutex_lock(&mu);
    int rc = fill_client(c, ci);
    pthread_mutex_unlock(&mu);
    dlog("get_any_client_info %d -> %d %s card=%d", c, rc, rc ? "" : ci->name, rc ? 0 : ci->card);
    return rc;
}
int snd_seq_query_next_client(void *seq, client_info *ci) {
    (void)seq;
    pthread_mutex_lock(&mu);
    int list[MAX_HANDLES + 3 + DISPLAYS], n = client_list(list, MAX_HANDLES + 3 + DISPLAYS), rc = -ENOENT, from = ci->client;
    for (int i = 0; i < n; i++) if (list[i] > from) { rc = fill_client(list[i], ci); break; }
    pthread_mutex_unlock(&mu);
    dlog("query_next_client after %d -> %d %s card=%d", from, rc, rc ? "" : ci->name, rc ? 0 : ci->card);
    return rc;
}
size_t snd_seq_port_info_sizeof(void) { return sizeof(port_info); }
void snd_seq_port_info_set_client(port_info *p, int c) { p->client = c; }
void snd_seq_port_info_set_port(port_info *p, int port) { p->port = port; }
int snd_seq_port_info_get_client(const port_info *p) { return p->client; }
int snd_seq_port_info_get_port(const port_info *p) { return p->port; }
const char *snd_seq_port_info_get_name(const port_info *p) { return p->name; }
unsigned snd_seq_port_info_get_capability(const port_info *p) { return p->caps; }
unsigned snd_seq_port_info_get_type(const port_info *p) { return p->type; }
void snd_seq_port_info_set_capability(port_info *p, unsigned c) { p->caps = c; }
void snd_seq_port_info_set_type(port_info *p, unsigned t) { p->type = t; }
void snd_seq_port_info_set_midi_channels(port_info *p, int n) { p->midi_channels = n; }
void snd_seq_port_info_set_timestamping(port_info *p, int e) { p->ts = e; }
void snd_seq_port_info_set_timestamp_real(port_info *p, int e) { p->ts_real = e; }
void snd_seq_port_info_set_timestamp_queue(port_info *p, int q) { p->ts_queue = q; }
void snd_seq_port_info_set_name(port_info *p, const char *n) { snprintf(p->name, sizeof p->name, "%s", n ? n : ""); }
int snd_seq_get_any_port_info(void *seq, int c, int port, port_info *p) {
    (void)seq;
    pthread_mutex_lock(&mu);
    port_info all[MAX_PORTS];
    int n = client_ports(c, all, MAX_PORTS), rc = -ENOENT;
    for (int i = 0; i < n; i++) if (all[i].port == port) { *p = all[i]; rc = 0; }
    pthread_mutex_unlock(&mu);
    dlog("get_any_port_info %d:%d -> %d %s", c, port, rc, rc ? "" : p->name);
    return rc;
}
int snd_seq_query_next_port(void *seq, port_info *p) {
    (void)seq;
    pthread_mutex_lock(&mu);
    port_info all[MAX_PORTS];
    int c = p->client, from = p->port, n = client_ports(c, all, MAX_PORTS), rc = -ENOENT;
    for (int i = 0; i < n; i++) if (all[i].port > from) { *p = all[i]; rc = 0; break; }
    pthread_mutex_unlock(&mu);
    dlog("query_next_port %d after %d -> %d %s caps=0x%x type=0x%x", c, from, rc, rc ? "" : p->name, rc ? 0 : p->caps, rc ? 0 : p->type);
    return rc;
}
static int add_port(struct handle *h, const char *name, unsigned caps, unsigned type, int want) {
    int port = want;
    if (port < 0) {
        port = 0;
        for (int busy = 1; busy; ) {
            busy = 0;
            for (int i = 0; i < MAX_PORTS; i++)
                if (uports[i].used && uports[i].addr.client == h->client && uports[i].addr.port == port) { port++; busy = 1; }
        }
    }
    for (int i = 0; i < MAX_PORTS; i++)
        if (!uports[i].used) {
            uports[i].used = 1; uports[i].addr.client = (uint8_t)h->client; uports[i].addr.port = (uint8_t)port;
            snprintf(uports[i].name, sizeof uports[i].name, "%s", name ? name : "");
            uports[i].caps = caps; uports[i].type = type;
            return port;
        }
    return -ENOMEM;
}
int snd_seq_create_simple_port(void *seq, const char *name, unsigned caps, unsigned type) {
    struct handle *h = H(seq);
    if (!h) return -EINVAL;
    pthread_mutex_lock(&mu);
    int port = add_port(h, name, caps, type, -1);
    pthread_mutex_unlock(&mu);
    dlog("create_simple_port client %d name=%s caps=0x%x type=0x%x -> %d", h->client, name, caps, type, port);
    return port;
}
int snd_seq_create_port(void *seq, port_info *p) {
    struct handle *h = H(seq);
    if (!h) return -EINVAL;
    pthread_mutex_lock(&mu);
    int port = add_port(h, p->name, p->caps, p->type, -1);
    pthread_mutex_unlock(&mu);
    if (port >= 0) { p->client = h->client; p->port = port; }
    dlog("create_port client %d name=%s caps=0x%x type=0x%x -> %d", h->client, p->name, p->caps, p->type, port);
    return port < 0 ? port : 0;
}
static int del_port(void *seq, int port) {
    struct handle *h = H(seq);
    if (!h) return -EINVAL;
    pthread_mutex_lock(&mu);
    for (int i = 0; i < MAX_PORTS; i++)
        if (uports[i].used && uports[i].addr.client == h->client && uports[i].addr.port == port) uports[i].used = 0;
    for (int i = 0; i < MAX_SUBS; i++)
        if (subs[i].used && ((subs[i].from.client == h->client && subs[i].from.port == port) ||
                             (subs[i].to.client == h->client && subs[i].to.port == port))) subs[i].used = 0;
    pthread_mutex_unlock(&mu);
    dlog("delete_port %d:%d", h->client, port);
    return 0;
}
int snd_seq_delete_simple_port(void *seq, int port) { return del_port(seq, port); }
int snd_seq_delete_port(void *seq, int port) { return del_port(seq, port); }

// ---- subscriptions
static int add_sub(seq_addr from, seq_addr to) {
    pthread_mutex_lock(&mu);
    int rc = -ENOMEM;
    for (int i = 0; i < MAX_SUBS; i++)
        if (subs[i].used && !memcmp(&subs[i].from, &from, sizeof from) && !memcmp(&subs[i].to, &to, sizeof to)) { rc = -EBUSY; goto out; }
    for (int i = 0; i < MAX_SUBS; i++) if (!subs[i].used) { subs[i].used = 1; subs[i].from = from; subs[i].to = to; rc = 0; break; }
out:
    pthread_mutex_unlock(&mu);
    dlog("subscribe %d:%d -> %d:%d rc=%d", from.client, from.port, to.client, to.port, rc);
    return rc;
}
static int del_sub(seq_addr from, seq_addr to) {
    pthread_mutex_lock(&mu);
    int rc = -ENOENT;
    for (int i = 0; i < MAX_SUBS; i++)
        if (subs[i].used && !memcmp(&subs[i].from, &from, sizeof from) && !memcmp(&subs[i].to, &to, sizeof to)) { subs[i].used = 0; rc = 0; }
    pthread_mutex_unlock(&mu);
    dlog("unsubscribe %d:%d -> %d:%d rc=%d", from.client, from.port, to.client, to.port, rc);
    return rc;
}
int snd_seq_connect_from(void *seq, int my, int c, int port) {
    struct handle *h = H(seq);
    if (!h) return -EINVAL;
    return add_sub((seq_addr){(uint8_t)c, (uint8_t)port}, (seq_addr){(uint8_t)h->client, (uint8_t)my});
}
int snd_seq_connect_to(void *seq, int my, int c, int port) {
    struct handle *h = H(seq);
    if (!h) return -EINVAL;
    return add_sub((seq_addr){(uint8_t)h->client, (uint8_t)my}, (seq_addr){(uint8_t)c, (uint8_t)port});
}
int snd_seq_port_subscribe_malloc(port_sub **p) { *p = calloc(1, sizeof **p); return *p ? 0 : -ENOMEM; }
void snd_seq_port_subscribe_free(port_sub *p) { free(p); }
void snd_seq_port_subscribe_set_sender(port_sub *p, const seq_addr *a) { p->sender = *a; }
void snd_seq_port_subscribe_set_dest(port_sub *p, const seq_addr *a) { p->dest = *a; }
void snd_seq_port_subscribe_set_time_real(port_sub *p, int v) { p->real = v; }
void snd_seq_port_subscribe_set_time_update(port_sub *p, int v) { p->update = v; }
int snd_seq_subscribe_port(void *seq, port_sub *p) { (void)seq; return add_sub(p->sender, p->dest); }
typedef struct { seq_addr root, addr; int type, index; } sub_query; // who reads from a port (type 0), who writes to it (1)
int snd_seq_query_subscribe_malloc(sub_query **q) { *q = calloc(1, sizeof **q); return *q ? 0 : -ENOMEM; }
void snd_seq_query_subscribe_free(sub_query *q) { free(q); }
void snd_seq_query_subscribe_set_root(sub_query *q, const seq_addr *a) { q->root = *a; }
void snd_seq_query_subscribe_set_type(sub_query *q, int t) { q->type = t; }
void snd_seq_query_subscribe_set_index(sub_query *q, int i) { q->index = i; }
const seq_addr *snd_seq_query_subscribe_get_addr(const sub_query *q) { return &q->addr; }
int snd_seq_query_port_subscribers(void *seq, sub_query *q) {
    if (!H(seq)) return -EINVAL;
    pthread_mutex_lock(&mu);
    int rc = -ENOENT;
    for (int i = 0, k = 0; i < MAX_SUBS && rc; i++) {
        if (!subs[i].used) continue;
        const seq_addr *root = q->type ? &subs[i].to : &subs[i].from;
        if (root->client != q->root.client || root->port != q->root.port || k++ != q->index) continue;
        q->addr = q->type ? subs[i].from : subs[i].to;
        rc = 0;
    }
    pthread_mutex_unlock(&mu);
    dlog("query_port_subscribers %d:%d type %d index %d -> %d %d:%d", q->root.client, q->root.port, q->type, q->index, rc, q->addr.client, q->addr.port);
    return rc;
}
int snd_seq_unsubscribe_port(void *seq, port_sub *p) { (void)seq; return del_sub(p->sender, p->dest); }

// ---- queues (Engine timestamps input with one; nothing here schedules)
int snd_seq_alloc_named_queue(void *seq, const char *name) { (void)seq; dlog("alloc_named_queue %s", name ? name : ""); return 0; }
int snd_seq_free_queue(void *seq, int q) { (void)seq; (void)q; return 0; }
size_t snd_seq_queue_tempo_sizeof(void) { return sizeof(queue_tempo); }
void snd_seq_queue_tempo_set_tempo(queue_tempo *t, unsigned v) { t->tempo = v; }
void snd_seq_queue_tempo_set_ppq(queue_tempo *t, int v) { t->ppq = v; }
int snd_seq_set_queue_tempo(void *seq, int q, queue_tempo *t) { (void)seq; (void)q; (void)t; return 0; }
int snd_seq_control_queue(void *seq, int q, int type, int value, seq_event *ev) { (void)seq; (void)q; (void)type; (void)value; (void)ev; return 0; }

// ---- input
int snd_seq_poll_descriptors_count(void *seq, short events) { (void)events; return H(seq) ? 1 : 0; }
int snd_seq_poll_descriptors(void *seq, struct pollfd *pfds, unsigned space, short events) {
    struct handle *h = H(seq);
    if (!h || !space) return 0;
    pfds[0].fd = h->rfd; pfds[0].events = (short)(events & POLLIN); pfds[0].revents = 0;
    return 1;
}
int snd_seq_poll_descriptors_revents(void *seq, struct pollfd *pfds, unsigned nfds, unsigned short *revents) {
    (void)seq;
    *revents = nfds ? (unsigned short)pfds[0].revents : 0;
    return 0;
}
int snd_seq_event_input(void *seq, seq_event **ev) {
    struct handle *h = H(seq);
    if (!h) return -EINVAL;
    for (;;) {
        pthread_mutex_lock(&mu);
        if (h->head != h->tail) {
            unsigned k = h->head % QLEN;
            h->cur = h->q[k];
            if (h->cur.type == EV_SYSEX) {
                memcpy(h->curbuf, h->qbuf[k], h->cur.data.ext.len);
                h->cur.data.ext.ptr = h->curbuf;
            }
            h->head++;
            int more = h->head != h->tail;
            if (!more) { char b[64]; while (read(h->rfd, b, sizeof b) > 0) {} }
            pthread_mutex_unlock(&mu);
            *ev = &h->cur;
            return more ? 1 : 0;
        }
        pthread_mutex_unlock(&mu);
        if (h->nonblock) return -EAGAIN;
        struct pollfd p = {h->rfd, POLLIN, 0};
        poll(&p, 1, 100);
    }
}
int snd_seq_free_event(seq_event *ev) { (void)ev; return 0; }
int snd_seq_drain_output(void *seq) { (void)seq; return 0; }

// Caller holds mu: queue an event from a port of ours to every Engine port that reads it.
static int inject_at(int client, uint8_t port, const char *dir, const unsigned char *b, unsigned n) {
    seq_event e;
    memset(&e, 0, sizeof e);
    unsigned st = b[0] & 0xf0;
    if (b[0] == 0xf0) {
        if (n > 64) return -EINVAL;
        e.type = EV_SYSEX;
        e.flags = 0x04; // SND_SEQ_EVENT_LENGTH_VARIABLE
        e.data.ext.len = n;
    } else if (st == 0x90 || st == 0x80) {
        e.type = st == 0x90 && b[2] ? EV_NOTEON : EV_NOTEOFF;
        e.data.note.channel = b[0] & 0x0f; e.data.note.note = b[1]; e.data.note.velocity = b[2];
    } else if (st == 0xb0) {
        e.type = EV_CONTROLLER;
        e.data.control.channel = b[0] & 0x0f; e.data.control.param = b[1]; e.data.control.value = b[2];
    } else return -EINVAL;
    e.source.client = (uint8_t)client; e.source.port = port;
    int delivered = 0;
    for (int i = 0; i < MAX_SUBS; i++) {
        if (!subs[i].used || subs[i].from.client != client || subs[i].from.port != port) continue;
        for (int k = 0; k < MAX_HANDLES; k++) {
            struct handle *h = &handles[k];
            if (!h->used || h->client != subs[i].to.client || h->tail - h->head >= QLEN) continue;
            e.dest = subs[i].to;
            if (e.type == EV_SYSEX) memcpy(h->qbuf[h->tail % QLEN], b, n);
            h->q[h->tail % QLEN] = e;
            h->tail++;
            if (write(h->wfd, "x", 1) < 0) {}
            delivered++;
        }
    }
    trace_line(dir, b, n, delivered ? NULL : "(no reader)");
    return delivered;
}
// From the panel port (0) or the mixer's (1).
static int inject_from(uint8_t port, const unsigned char *b, unsigned n) { return inject_at(ctl_client, port, port ? "MIXIN" : "IN", b, n); }
static int inject(const unsigned char *b, unsigned n) { return inject_from(0, b, n); }

static unsigned from_hex(const char *hex, unsigned char *out, unsigned max) {
    unsigned k = 0;
    for (char *end; *hex && k < max; hex = end) {
        unsigned long v = strtoul(hex, &end, 16);
        if (end == hex) break;
        out[k++] = (unsigned char)v;
    }
    return k;
}

// ---- the mixer hardware of the PRIME 4s
static int mixer_way, mixer_cue, mixer_line, mixer_solo; // cue, line: bit 0 = CH1
int enginex_sbx_mixer_way(void) { return __atomic_load_n(&mixer_way, __ATOMIC_ACQUIRE); }
// Caller holds mu. The lights it sends itself: SPLIT, CUE and the microphones' (note 13 of CH1-CH4 tells Engine how CUE stands, too).
static void mixer_lights(int way) {
    for (unsigned char n = 12; n < 16; n++) inject_from(1, (const unsigned char[]){0x9f, n, 1}, 3);
    if (way != 1) return;
    inject_from(1, (const unsigned char[]){0x9f, 11, 1}, 3);
    for (unsigned char c = 0; c < 4; c++) inject_from(1, (const unsigned char[]){(unsigned char)(0x90 | c), 13, mixer_cue >> c & 1 ? 127 : 1}, 3);
    for (unsigned char n = 35; n < 40; n++) inject_from(1, (const unsigned char[]){0x9f, n, 1}, 3);
}
// Caller holds mu. Its own program turns CUE over at every press, whoever sends it and wherever the LINE switch stands (#506: seen in the simulator of that
// program). With Cue Solo (CC 0x45) the others go off with it. As a computer's sound card it does not tell of a channel that is on USB, but turns it over.
static void mixer_cue_pressed(int ch) {
    mixer_cue ^= 1 << ch;
    if (mixer_solo && mixer_cue >> ch & 1) mixer_cue = 1 << ch;
    if (mixer_way != 1 || mixer_line >> ch & 1) inject_from(1, (const unsigned char[]){(unsigned char)(0x90 | ch), 13, mixer_cue >> ch & 1 ? 127 : 1}, 3);
}
// Caller holds mu: a button of the panel, which the mixer hears as well as Engine.
static void mixer_hears_panel(const unsigned char *b) {
    if (!getenv("CTLSEQ_MIXER_IDENTITY") || (b[0] & 0xf0) != 0x90) return;
    const int ch = b[0] & 15;
    static const int line_of[4] = {21, 22, 23, 24}, channel_of[4] = {2, 0, 1, 3}; // LINE switches of CH3, CH1, CH2, CH4
    for (int k = 0; k < 4 && ch == 15; k++) if (b[1] == line_of[k]) mixer_line = (mixer_line & ~(1 << channel_of[k])) | (b[2] ? 1 << channel_of[k] : 0);
    if (ch > 3 || b[1] != 13 || !b[2]) return;
    mixer_cue_pressed(ch);
}
// Caller holds mu.
static void mixer_message(const unsigned char *b, unsigned n) {
    unsigned char r[64];
    if (n == 6 && b[0] == 0xf0 && b[1] == 0x7e && b[3] == 0x06 && b[4] == 0x01) {
        unsigned k = from_hex(env("CTLSEQ_MIXER_IDENTITY", ""), r, sizeof r);
        if (k >= 6) inject_from(1, r, k);
        return;
    }
    if (n == 3 && (b[0] & 0xfc) == 0x90 && b[1] == 13 && b[2]) mixer_cue_pressed(b[0] & 3); // Engine may press it as well as the panel
    if (n == 3 && b[0] == 0xbf && b[1] == 0x45) mixer_solo = b[2] != 0;
    if (n < 10 || b[0] != 0xf0 || b[1] || b[2] != 0x02 || b[3] != 0x0b || b[5] != 0x08) return;
    if (b[6] == 0x63 && n == 11 && b[9] <= 2) {
        const int was = mixer_way, way = b[9];
        __atomic_store_n(&mixer_way, way, __ATOMIC_RELEASE);
        if (way != 2) inject_from(1, b, n); // the answer is the message itself; "Engine mixes" gets none
        if (way != was) mixer_lights(way);
        fprintf(stderr, "DVSSBX WAY|t=%llu|way=%d|\n", (unsigned long long)(now_us() / 1000u), way);
    } else if (b[6] == 0x4d) {
        inject_from(1, (const unsigned char[]){0xf0, 0x00, 0x02, 0x0b, 0x00, 0x08, 0x4d, 0x00, 0x01, (unsigned char)mixer_cue, 0xf7}, 11);
    }
}

// ---- output: what reaches the panel (after the UI hook, which forwards here)
// The kernel stamps the sender's client into an event; Engine leaves source.client 0 and sets only the port.
static int reaches_at(const struct handle *h, const seq_event *e, int client, int port) {
    if (e->dest.client == client) return e->dest.port == port;
    if (e->dest.client != ADDR_SUBSCRIBERS && e->dest.client != ADDR_BROADCAST) return 0;
    for (int i = 0; i < MAX_SUBS; i++)
        if (subs[i].used && subs[i].from.client == h->client && subs[i].from.port == e->source.port &&
            subs[i].to.client == client && subs[i].to.port == port) return 1;
    return 0;
}
static int reaches(const struct handle *h, const seq_event *e, int port) { return reaches_at(h, e, ctl_client, port); }

// ---- the displays in the jog wheels. Caller holds mu.
// A display confirms a piece once it has decoded it, never before Engine has counted the pieces it sent: Engine misses such an early one and
// waits three seconds.
struct confirm { int client; unsigned char msg[11]; };
static void *confirm_later(void *p) {
    struct confirm c = *(struct confirm *)p;
    free(p);
    usleep(20000);
    pthread_mutex_lock(&mu);
    inject_at(c.client, 0, "DISPIN", c.msg, sizeof c.msg);
    pthread_mutex_unlock(&mu);
    return NULL;
}
static void display_whole(int d, const unsigned char *b, unsigned n) {
    const int client = DISPLAY_CLIENT + d;
    if (n == 6 && b[1] == 0x7e && b[3] == 0x06 && b[4] == 0x01) {
        char hex[192];
        unsigned char r[64];
        unsigned k = display_part(d, 2, hex, sizeof hex) ? from_hex(hex, r, sizeof r) : 0;
        if (k >= 6) inject_at(client, 0, "DISPIN", r, k);
        return;
    }
    if (n < 10 || b[1] || b[2] != 0x02 || b[3] != 0x0b || b[6] == 0x7f /* the SC6000's "still here", 25 times a second */) return;
    if (!display_log) display_log = fopen(env("CTLSEQ_DISPLAY_LOG", "/tmp/wheel-display.bin"), "a");
    if (display_log) {
        const uint8_t which = (uint8_t)d;
        const uint64_t t = now_us();
        const uint32_t len = n;
        fwrite(&which, 1, 1, display_log); fwrite(&t, sizeof t, 1, display_log); fwrite(&len, sizeof len, 1, display_log); fwrite(b, 1, n, display_log);
        fflush(display_log);
    }
    if (b[6] == 0x10) inject_at(client, 0, "DISPIN", (const unsigned char[]){0xf0, 0x00, 0x02, 0x0b, b[4], b[5], 0x10, 0x00, 0x00, 0xf7}, 10);
    if (n <= 32) return;
    const int refuse = display_refuse > 0 && --display_refuse == 0, lose = display_lose > 0 && --display_lose == 0; // a piece of a cover
    struct confirm *c = lose ? NULL : malloc(sizeof *c);
    pthread_t thread;
    if (!c) return;
    *c = (struct confirm){client, {0xf0, 0x00, 0x02, 0x0b, b[4], b[5], 0x0f, 0x00, 0x01, (unsigned char)refuse, 0xf7}};
    if (pthread_create(&thread, NULL, confirm_later, c)) free(c);
    else pthread_detach(thread);
}
static void display_message(int d, const unsigned char *b, unsigned n) { // a long SysEx comes in several events
    if (!display_in[d].msg && !(display_in[d].msg = malloc(DISPLAY_MAX))) return;
    if (n && b[0] == 0xf0) display_in[d].n = 0;
    if (!n || display_in[d].n + n > DISPLAY_MAX) { display_in[d].n = 0; return; }
    memcpy(display_in[d].msg + display_in[d].n, b, n);
    display_in[d].n += n;
    if (b[n - 1] != 0xf7) return;
    if (display_in[d].msg[0] == 0xf0) display_whole(d, display_in[d].msg, display_in[d].n);
    display_in[d].n = 0;
}
int snd_seq_event_output_direct(void *seq, seq_event *e) {
    struct handle *h = H(seq);
    if (!h || !e) return -EINVAL;
    unsigned char b[3];
    unsigned n = 0;
    const unsigned char *bytes = b;
    switch (e->type) {
    case EV_NOTEON: b[0] = 0x90 | (e->data.note.channel & 15); b[1] = e->data.note.note; b[2] = e->data.note.velocity; n = 3; break;
    case EV_NOTEOFF: b[0] = 0x80 | (e->data.note.channel & 15); b[1] = e->data.note.note; b[2] = e->data.note.velocity; n = 3; break;
    case EV_CONTROLLER: b[0] = 0xb0 | (e->data.control.channel & 15); b[1] = (uint8_t)e->data.control.param; b[2] = (uint8_t)e->data.control.value; n = 3; break;
    case EV_SYSEX: { uint32_t len; void *ptr; memcpy(&len, &e->data.ext.len, 4); memcpy(&ptr, (const char *)e + 20, sizeof ptr); bytes = ptr; n = ptr ? len : 0; break; }
    default: break;
    }
    pthread_mutex_lock(&mu);
    out_count++;
    for (int d = 0; d < DISPLAYS; d++)
        if (is_display(DISPLAY_CLIENT + d) && reaches_at(h, e, DISPLAY_CLIENT + d, 0)) { // the platter's place comes 80 times a second: not in the trace
            if (e->type == EV_SYSEX && n) display_message(d, bytes, n);
            pthread_mutex_unlock(&mu);
            return (int)sizeof *e;
        }
    int panel = reaches(h, e, 0), mixer = getenv("CTLSEQ_MIXER_IDENTITY") && reaches(h, e, 1);
    char extra[48];
    snprintf(extra, sizeof extra, "%s%d:%d>%d:%d", panel ? "" : mixer ? "(mixer) " : "(not panel) ", h->client, e->source.port, e->dest.client, e->dest.port);
    if (n) trace_line("OUT", bytes, n, extra);
    else { char t[24]; snprintf(t, sizeof t, "type=%u", e->type); trace_line("OUT", NULL, 0, t); }
    // MIDI Identity Request (F0 7E <id> 06 01 F7): answer as the panel MCU, which is how Engine's KnownDevices.xml
    // names the internal surface ("7E ?? 06 02 00 02 0B 12" is "JP21 Controller").
    if (panel && n == 6 && bytes[0] == 0xf0 && bytes[1] == 0x7e && bytes[3] == 0x06 && bytes[4] == 0x01) {
        unsigned char reply[64];
        unsigned k = from_hex(env("CTLSEQ_IDENTITY", "F0 7E 00 06 02 00 02 0B 12 00 00 01 03 00 02 00 F7"), reply, sizeof reply);
        if (k >= 6) inject(reply, k);
    }
    if (mixer && n) mixer_message(bytes, n);
    pthread_mutex_unlock(&mu);
    return (int)sizeof *e;
}

// ---- loopback control port
static int qint(const char *q, const char *k, int d) {
    char pat[16];
    snprintf(pat, sizeof pat, "%s=", k);
    for (const char *p = q; p && (p = strstr(p, pat)); p++)
        if (p == q || p[-1] == '?' || p[-1] == '&') return atoi(p + strlen(pat));
    return d;
}
static void *server(void *unused) {
    (void)unused;
    int s = socket(AF_INET, SOCK_STREAM | SOCK_CLOEXEC, 0), one = 1;
    setsockopt(s, SOL_SOCKET, SO_REUSEADDR, &one, sizeof one);
    struct sockaddr_in a = {.sin_family = AF_INET, .sin_port = htons((uint16_t)atoi(env("CTLSEQ_HTTP_PORT", "8098"))),
                            .sin_addr.s_addr = htonl(INADDR_LOOPBACK)};
    if (bind(s, (struct sockaddr *)&a, sizeof a) || listen(s, 8)) { dlog("http bind failed: %s", strerror(errno)); return NULL; }
    for (;;) {
        int c = accept4(s, NULL, NULL, SOCK_CLOEXEC);
        if (c < 0) continue;
        char req[1024] = {0};
        ssize_t n = read(c, req, sizeof req - 1);
        char body[768] = "ok";
        if (n > 0) {
            char *sp = strchr(req, ' '), *path = sp ? sp + 1 : req, *end = strchr(path, ' ');
            if (end) *end = 0;
            int ch = qint(path, "ch", 0) & 15;
            unsigned char m[3];
            if (!strncmp(path, "/note", 5)) {
                m[0] = 0x90 | ch; m[1] = qint(path, "note", 0) & 127; m[2] = qint(path, "vel", 127) & 127;
                pthread_mutex_lock(&mu); snprintf(body, sizeof body, "%d", inject(m, 3)); mixer_hears_panel(m); pthread_mutex_unlock(&mu);
            } else if (!strncmp(path, "/cc", 3)) {
                m[0] = 0xb0 | ch; m[1] = qint(path, "cc", 0) & 127; m[2] = qint(path, "val", 0) & 127;
                pthread_mutex_lock(&mu); snprintf(body, sizeof body, "%d", inject(m, 3)); pthread_mutex_unlock(&mu);
            } else if (!strncmp(path, "/press", 6)) {
                m[0] = 0x90 | ch; m[1] = qint(path, "note", 0) & 127; m[2] = 127;
                pthread_mutex_lock(&mu); int d = inject(m, 3); mixer_hears_panel(m); pthread_mutex_unlock(&mu);
                usleep((useconds_t)qint(path, "ms", 80) * 1000u);
                m[2] = 0;
                pthread_mutex_lock(&mu); inject(m, 3); pthread_mutex_unlock(&mu);
                snprintf(body, sizeof body, "%d", d);
            } else if (!strncmp(path, "/mark", 5)) {
                const char *l = strstr(path, "l=");
                char label[96];
                snprintf(label, sizeof label, "%s", l ? l + 2 : "");
                pthread_mutex_lock(&mu); trace_line("MARK", NULL, 0, label); pthread_mutex_unlock(&mu);
            } else if (!strncmp(path, "/cue", 4)) { // the CUE states of the mixer hardware; ?set= as if they were there from before Engine started
                pthread_mutex_lock(&mu); mixer_cue = qint(path, "set", mixer_cue) & 15; snprintf(body, sizeof body, "%d", mixer_cue); pthread_mutex_unlock(&mu);
            } else if (!strncmp(path, "/way", 4)) {
                pthread_mutex_lock(&mu); mixer_way = qint(path, "set", mixer_way) & 3; pthread_mutex_unlock(&mu);
                snprintf(body, sizeof body, "%d", enginex_sbx_mixer_way());
            } else if (!strncmp(path, "/display", 8)) {
                pthread_mutex_lock(&mu); display_refuse = qint(path, "refuse", 0); display_lose = qint(path, "lose", 0); pthread_mutex_unlock(&mu);
            } else if (!strncmp(path, "/plan", 5)) { // what this start of the unit is for (fx-led-sandbox.sh, FXLED_STARTS)
                snprintf(body, sizeof body, "%s", env("CTLSEQ_PLAN", ""));
            } else if (!strncmp(path, "/count", 6)) {
                pthread_mutex_lock(&mu); snprintf(body, sizeof body, "%llu", (unsigned long long)out_count); pthread_mutex_unlock(&mu);
            }
        }
        char resp[1024];
        int len = snprintf(resp, sizeof resp, "HTTP/1.0 200 OK\r\nContent-Type: text/plain\r\nAccess-Control-Allow-Origin: *\r\n"
                                              "Content-Length: %zu\r\nConnection: close\r\n\r\n%s", strlen(body), body);
        if (write(c, resp, (size_t)len) < 0) {}
        close(c);
    }
    return NULL;
}
__attribute__((constructor)) static void start(void) {
    // Only the Engine process; helper programs Engine starts inherit LD_PRELOAD.
    char exe[256] = {0};
    ssize_t n = readlink("/proc/self/exe", exe, sizeof exe - 1);
    if (n <= 0 || !strstr(exe, "/Engine")) return;
    if (strstr(exe, "/usr/Engine/") && strcmp(exe, "/usr/Engine/Engine")) return;
    pthread_mutex_lock(&mu);
    trace_line("MARK", NULL, 0, "start");
    pthread_mutex_unlock(&mu);
    pthread_t t;
    pthread_create(&t, NULL, server, NULL);
    pthread_detach(t);
}
