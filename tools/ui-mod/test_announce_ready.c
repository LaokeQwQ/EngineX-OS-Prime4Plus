// #583, native ARM: a player says nothing of itself to the network before its software can answer whoever calls. An X1800 / X1850 that is on calls a
// player at its first announcement and asks once; the real Engine of the 5.4.0 announces about twenty seconds before it has made what is asked for, so
// after a restart beside a running mixer the mixer's effects no longer followed the tempo. Sent here as Engine sends it, with sendmsg, over the loopback.
// The real thing with a mixer and real Engines: tools/az01-packer/connect-mixer-sandbox.py --mixer real, cases beat and comeback.
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>

// The name the units' Qt calls, spelled out: it has 64-bit time on the 32-bit units.
#ifdef __LP64__
extern ssize_t units_sendmsg(int, const struct msghdr *, int) __asm__("sendmsg");
#else
extern ssize_t units_sendmsg(int, const struct msghdr *, int) __asm__("__sendmsg64");
#endif

static int in, out;
static struct sockaddr_in to;

static size_t put_string(unsigned char *b, const char *s) {
    const uint32_t n = 2 * (uint32_t)strlen(s);
    b[0] = 0, b[1] = 0, b[2] = (unsigned char)(n >> 8), b[3] = (unsigned char)n;
    for (size_t i = 0; s[i]; i++) b[4 + 2 * i] = 0, b[5 + 2 * i] = (unsigned char)s[i];
    return 4 + n;
}

static size_t announcement(unsigned char *b, const char *action, const char *model) {
    size_t n = 20;
    memcpy(b, "airD", 4);
    for (int i = 4; i < 20; i++) b[i] = (unsigned char)(17 * i);
    n += put_string(b + n, "sc6000");
    n += put_string(b + n, action);
    n += put_string(b + n, model);
    n += put_string(b + n, "1.0.0");
    b[n] = 0xa7, b[n + 1] = 0x2b;
    return n + 2;
}

// Sends as Qt does; whether it came out at the other end. Engine must never see that something was held back.
static int arrives(const unsigned char *b, size_t len) {
    struct iovec piece = {(void *)b, len};
    struct msghdr m = {.msg_name = &to, .msg_namelen = sizeof to, .msg_iov = &piece, .msg_iovlen = 1};
    assert(units_sendmsg(out, &m, 0) == (ssize_t)len);
    struct pollfd wait = {in, POLLIN, 0};
    if (poll(&wait, 1, 100) != 1) return 0;
    unsigned char got[512];
    assert(recv(in, got, sizeof got, 0) == (ssize_t)len && !memcmp(got, b, len));
    return 1;
}

static int says(const char *action, const char *model) {
    unsigned char b[256];
    return arrives(b, announcement(b, action, model));
}

#ifdef ANNOUNCE_WAIT_S
static int engine_exec(void) { return 7; } // stands for Engine's main loop
#endif

int main(void) {
    in = socket(AF_INET, SOCK_DGRAM, 0), out = socket(AF_INET, SOCK_DGRAM, 0);
    to.sin_family = AF_INET, to.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    socklen_t size = sizeof to;
    assert(in >= 0 && out >= 0 && !bind(in, (struct sockaddr *)&to, sizeof to) && !getsockname(in, (struct sockaddr *)&to, &size));
    hook_test_engine = 1;

    static const char *const players[] = {"JP07", "JP08", "JP13", "JP14"};
    for (int i = 0; i < 4; i++)
        if (says("DISCOVERER_HOWDY_", players[i])) {
            fprintf(stderr, "FAIL: a %s announces itself before its software can answer\n", players[i]);
            return 1;
        }

    // Everything else goes out as before: the analyser inside a player, a mixer, the consoles, a goodbye, and whatever is no announcement.
    static const char *const others[] = {"OfflineAnalyzer", "JM08", "JC11", "JC16", "JP11", "JP20", "NH08", "JP1", "JP130", "JP07X"};
    for (size_t i = 0; i < sizeof others / sizeof *others; i++) assert(says("DISCOVERER_HOWDY_", others[i]));
    for (int i = 0; i < 4; i++) assert(says("DISCOVERER_EXIT_", players[i]));
    unsigned char b[256];
    const size_t whole = announcement(b, "DISCOVERER_HOWDY_", "JP13");
    b[0] = 'A';
    assert(arrives(b, whole)); // not "airD"
    b[0] = 'a';
    for (size_t cut = 1; cut < whole - 12; cut += 7) assert(arrives(b, cut)); // cut short before its model is named
    memset(b + 20, 0xff, 4);
    assert(arrives(b, whole)); // a string longer than the datagram
    hook_test_engine = 0;
    assert(says("DISCOVERER_HOWDY_", "JP13")); // another program that loads the hook
    hook_test_engine = 1;
    assert(!says("DISCOVERER_HOWDY_", "JP13"));

#ifdef ANNOUNCE_WAIT_S
    // Never for longer than the limit, and once it has spoken it goes on speaking.
    announce_since = announce_now() - ANNOUNCE_WAIT_S + 3;
    assert(!says("DISCOVERER_HOWDY_", "JP13"));
    announce_since = announce_now() - ANNOUNCE_WAIT_S;
    assert(says("DISCOVERER_HOWDY_", "JP13") && says("DISCOVERER_HOWDY_", "JP14"));
    // Engine enters its main loop: from then on it says it at once. Its own exec is called and its value handed back.
    announce_ready = 0, announce_since = 0;
    assert(!says("DISCOVERER_HOWDY_", "JP13"));
    announce_loop_cache = (void *)engine_exec;
    assert(_ZN12QApplication4execEv() == 7);
    for (int i = 0; i < 4; i++) assert(says("DISCOVERER_HOWDY_", players[i]));
    puts("a player announces itself once its software can answer, after two minutes at the latest, and everything else as before (#583): PASS");
    return 0;
#else
    return 1;
#endif
}
