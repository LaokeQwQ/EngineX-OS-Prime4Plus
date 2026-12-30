/*
 * End-to-end IPC test for standalone enginex-dvsd (#333).
 *
 * Spawns enginex-dvsd with a temp Unix socket and temp status JSON path,
 * streams synthetic serato_cd timecode packets using struct dvs_ipc_hdr
 * (exact wire format used by libengine-ui-hook.so), and verifies:
 *   1. JSON reports locked=true, profile="serato_cd", pitch ~ +1.000;
 *   2. Pitch reversal reports pitch ~ -1.000;
 *   3. Turning all decks off frees decoders and reports active=false;
 *   4. SIGTERM shuts enginex-dvsd down cleanly and removes the socket;
 *   5. the daemon answers on the same connection which record each deck reads (carrier, direction, input pair), and
 *      decodes from scratch when a deck changes its input;
 *   6. the status file is written about every 16 ms, not once per packet;
 *   7. blocks lost on the way are not taken for a needle drop, a real jump is;
 *   8. the speed for the screen and the record's lead-in are in the file (#537, #506);
 *   9. a Traktor MK2 table is built once, also across a reconnect of the hook;
 *  10. a record on a microphone input, straight from the cartridge and with one plug wired the other way round, is known, and the hook is told so;
 *  11. it keeps off the core of Engine's sound output, wherever stream-sync starts it (#506);
 *  12. a deck beside a record that turns says why it does not follow: one side of it does not arrive, or no control record is on its input (#506).
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

#define _GNU_SOURCE /* sched_setaffinity */

#include "dvs_cores.h"
#include "timecoder.h"
#include "../ui-mod/dvs_rt.h"
#include "tc_synth.h"

#include <errno.h>
#include <math.h>
#include <sched.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <elf.h>
#include <sys/inotify.h>
#include <sys/ptrace.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/uio.h>
#include <sys/un.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

static volatile sig_atomic_t test_stop_signal;
static pid_t test_child_pid = -1;
static int test_fd = -1;
static char test_dir[96];
static char test_sock[96];
static char test_status[96];
static char test_log[96];

static void sleep_us(long us);

static void test_signal_handler(int sig) {
    test_stop_signal = sig;
    if (test_child_pid > 0) (void)kill(test_child_pid, SIGTERM);
}

static int test_finish(int rc) {
    if (test_fd >= 0) {
        close(test_fd);
        test_fd = -1;
    }
    if (test_child_pid > 0) {
        int st = 0;
        (void)kill(test_child_pid, SIGTERM);
        int reaped = 0;
        for (unsigned i = 0u; i < 100u; i++) {
            pid_t w = waitpid(test_child_pid, &st, WNOHANG);
            if (w == test_child_pid) { reaped = 1; break; }
            if (w < 0 && errno != EINTR) break;
            sleep_us(10 * 1000L);
        }
        if (!reaped) {
            (void)kill(test_child_pid, SIGKILL);
            while (waitpid(test_child_pid, &st, 0) < 0 && errno == EINTR) {}
        }
        test_child_pid = -1;
    }
    if (test_sock[0]) (void)unlink(test_sock);
    if (test_status[0]) (void)unlink(test_status);
    if (test_log[0]) (void)unlink(test_log);
    if (test_dir[0]) (void)rmdir(test_dir);
    return rc;
}

static void sleep_us(long us) {
    struct timespec ts = { us / 1000000L, (us % 1000000L) * 1000L };
    nanosleep(&ts, NULL);
}

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

static int write_all(int fd, const void *buf, size_t n) {
    const uint8_t *p = (const uint8_t *)buf;
    while (n > 0) {
        if (test_stop_signal) return -EINTR;
        ssize_t w = write(fd, p, n);
        if (w < 0) {
            if (errno == EINTR) continue;
            return -1;
        }
        p += (size_t)w;
        n -= (size_t)w;
    }
    return 0;
}

static double parse_pitch(const char *json) {
    const char *p = strstr(json, "\"pitch\":");
    if (!p) return 999.0;
    return strtod(p + 8, NULL);
}

static int read_file(const char *path, char *buf, size_t cap) {
    FILE *fp = fopen(path, "rb");
    if (!fp) return -1;
    size_t n = fread(buf, 1, cap - 1, fp);
    buf[n] = '\0';
    fclose(fp);
    return (int)n;
}

static int wait_for_two_locked_profiles(const char *path, char *json, size_t cap, unsigned timeout_ms) {
    unsigned waited = 0u;
    while (waited <= timeout_ms) {
        int n = read_file(path, json, cap);
        if (n > 0 && strstr(json, "\"profile\":\"traktor_a\"") &&
            strstr(json, "\"profile\":\"serato_2a\"")) {
            const char *p = json;
            unsigned locks = 0u;
            while ((p = strstr(p, "\"locked\":true")) != NULL) {
                locks++;
                p += 14;
            }
            if (locks >= 2u) return 1;
        }
        sleep_us(20 * 1000L);
        waited += 20u;
    }
    return 0;
}

static void gen_profile(const char *prof, int16_t *pcm, size_t nframes, unsigned sr) {
    const struct timecode_def *def = NULL;
    for (size_t i = 0; i < timecoder_definition_count(); i++) {
        const struct timecode_def *d = timecoder_definition_at(i);
        if (d && strcmp(d->name, prof) == 0) { def = d; break; }
    }
    if (!def) abort();
    size_t nbits = (nframes / sr + 2) * (size_t)def->resolution + 64;
    uint8_t *bits = malloc(nbits);
    if (!bits) abort();
    unsigned st = def->seed;
    for (size_t k = 0; k < nbits; k++) {
        bits[k] = (uint8_t)((st >> (def->bits - 1)) & 1u);
        unsigned t = st & (def->taps | 1u), p = 0;
        while (t) { p ^= (t & 1u); t >>= 1; }
        st = (st >> 1) | (p << (def->bits - 1));
    }
    int sw_prim = (def->flags & TIMECODER_SWITCH_PRIMARY) != 0;
    int sw_ph = (def->flags & TIMECODER_SWITCH_PHASE) != 0;
    int sw_pol = (def->flags & TIMECODER_SWITCH_POLARITY) != 0;
    double ph0 = sw_pol ? M_PI : 0.0;
    for (size_t i = 0; i < nframes; i++) {
        double cyc = ((double)i / (double)sr) * (double)def->resolution;
        size_t bi = (size_t)floor(cyc + 0.25);
        if (bi >= nbits) bi = nbits - 1;
        double a = bits[bi] ? 16000.0 : 7500.0;
        double ph = 2.0 * M_PI * cyc + ph0;
        double prim = a * cos(ph);
        double sec = a * sin(ph) * (sw_ph ? -1.0 : 1.0);
        pcm[i * 2 + 0] = (int16_t)lrint(sw_prim ? prim : sec);
        pcm[i * 2 + 1] = (int16_t)lrint(sw_prim ? sec : prim);
    }
    free(bits);
}

static uint8_t test_pair = 1; /* the input deck 1 reads */
static uint32_t test_at;      /* frames "captured" so far */
static uint8_t test_phono;    /* bit per deck: its input is a microphone's */

/* The daemon's latest answer; 0 = nothing new. */
static int read_reply(int fd, struct dvs_ipc_reply *out) {
    struct dvs_ipc_reply r;
    int got = 0;
    while (recv(fd, &r, sizeof r, MSG_DONTWAIT) == (ssize_t)sizeof r) {
        if (r.magic != DVS_IPC_REPLY_MAGIC) return -1;
        *out = r;
        got = 1;
    }
    return got;
}

static int count_in_file(const char *path, const char *what) {
    static char text[65536];
    int n = 0;
    if (read_file(path, text, sizeof text) <= 0) return 0;
    for (const char *p = text; (p = strstr(p, what)); p += strlen(what)) n++;
    return n;
}

static int send_pcm(int fd, const int16_t *pcm, size_t nframes, unsigned sr, uint8_t m1) {
    size_t pos = 0;
    while (pos < nframes) {
        size_t chunk = nframes - pos;
        if (chunk > 256) chunk = 256;
        struct dvs_ipc_hdr hdr;
        memset(&hdr, 0, sizeof hdr);
        hdr.magic = DVS_IPC_MAGIC;
        hdr.rate = sr;
        hdr.frames = (uint16_t)chunk;
        hdr.flags = DVS_IPC_FLAG_CAPTURE_BOUND;
        hdr.at = test_at;
        test_at += (uint32_t)chunk;
        hdr.modes[0] = m1;
        hdr.pair_peak[0] = 111u;
        hdr.pair_peak[1] = 222u;
        hdr.pair_peak[2] = 333u;
        hdr.pair_peak[3] = 444u;
        /* Per-channel peaks, the pair each deck reads and ring counters. */
        for (unsigned c = 0u; c < DVS_RT_MAX_CHANNELS; c++) hdr.chan_peak[c] = (uint16_t)(10u + c);
        hdr.chan_peak[6] = (uint16_t)(1000u + pos / 256u); /* a level that changes with every packet */
        hdr.pair_peak[3] = hdr.chan_peak[6];
        hdr.pair[0] = test_pair;
        hdr.pair[1] = 2u;
        hdr.pair[3] = 3u; /* Deck 4 on capture channels 5,6; Deck 3 on none */
        hdr.phono = test_phono;
        hdr.drive = 1u | 0x90u; /* the hook moves deck 1, and has taken decks 1 and 4 back itself; Deck 4 has DVS off */
        hdr.ch3 = DVS_CH3_ZONE;
        hdr.missing = 4; /* DVS_MISSING_ONE */
        hdr.heard = 1u;
        hdr.rests = 9u; /* decks 1 and 4; Deck 4 has DVS off */
        hdr.dropped = 7u;
        hdr.dup_frames = 256u;
        if (write_all(fd, &hdr, sizeof hdr) != 0) return -1;
        if (write_all(fd, pcm + pos * 2, chunk * 2 * sizeof(int16_t)) != 0) return -1;
        int16_t zero[512] = {0};
        for (int p = 1; p < 4; p++) {
            if (write_all(fd, zero, chunk * 2 * sizeof(int16_t)) != 0) return -1;
        }
        pos += chunk;
        sleep_us(1000);
    }
    return 0;
}

static int send_pcm_two(int fd, const int16_t *pcm_a, const int16_t *pcm_b,
                        size_t nframes, unsigned sr, uint8_t mode_a, uint8_t mode_b) {
    size_t pos = 0;
    while (pos < nframes) {
        size_t chunk = nframes - pos;
        if (chunk > 256) chunk = 256;
        struct dvs_ipc_hdr hdr;
        memset(&hdr, 0, sizeof hdr);
        hdr.magic = DVS_IPC_MAGIC;
        hdr.rate = sr;
        hdr.frames = (uint16_t)chunk;
        hdr.flags = DVS_IPC_FLAG_CAPTURE_BOUND;
        for (unsigned d = 0u; d < 4u; d++) hdr.pair[d] = (uint8_t)(d + 1u);
        hdr.at = test_at;
        test_at += (uint32_t)chunk;
        hdr.modes[2] = mode_a;
        hdr.modes[3] = mode_b;
        hdr.pair_peak[0] = 111u;
        hdr.pair_peak[1] = 222u;
        hdr.pair_peak[2] = 333u;
        hdr.pair_peak[3] = 444u;
        if (write_all(fd, &hdr, sizeof hdr) != 0) return -1;
        int16_t zero[512] = {0};
        if (write_all(fd, zero, chunk * 2 * sizeof(int16_t)) != 0) return -1;
        if (write_all(fd, zero, chunk * 2 * sizeof(int16_t)) != 0) return -1;
        if (write_all(fd, pcm_a + pos * 2, chunk * 2 * sizeof(int16_t)) != 0) return -1;
        if (write_all(fd, pcm_b + pos * 2, chunk * 2 * sizeof(int16_t)) != 0) return -1;
        pos += chunk;
        sleep_us(1000);
    }
    return 0;
}

/* where stream-sync starts it (CPUAffinity=3) */
static void on_core_3(void) {
    cpu_set_t cores;
    CPU_ZERO(&cores);
    CPU_SET(3, &cores);
    (void)sched_setaffinity(0, sizeof cores, &cores);
}

/* flush_zero.h, in the running service: does it count numbers too small to be normal as zero? Asked from outside, by its registers. -1: this system does not let us look. */
static int flushes_zero(pid_t pid) {
    int on = -1, st;
    if (ptrace(PTRACE_ATTACH, pid, NULL, NULL) || waitpid(pid, &st, 0) != pid) return -1;
    _Alignas(16) unsigned char regs[1024];
    struct iovec v = {regs, sizeof regs};
    uint32_t w;
#if defined(__aarch64__)
    if (!ptrace(PTRACE_GETREGSET, pid, (void *)NT_PRFPREG, &v) && v.iov_len >= 520) { memcpy(&w, regs + 516, 4); on = w >> 24 & 1; } /* 32 vectors, fpsr, fpcr */
#elif defined(__arm__)
    if (!ptrace(PTRACE_GETREGSET, pid, (void *)NT_ARM_VFP, &v) && v.iov_len >= 260) { memcpy(&w, regs + 256, 4); on = w >> 24 & 1; }
#elif defined(__x86_64__)
    if (!ptrace(PTRACE_GETREGSET, pid, (void *)NT_PRFPREG, &v) && v.iov_len >= 28) { memcpy(&w, regs + 24, 4); on = (w & 0x8040) == 0x8040; }
#endif
    ptrace(PTRACE_DETACH, pid, NULL, NULL);
    return on;
}

int main(int argc, char **argv) {
    if (argc < 2) {
        fprintf(stderr, "usage: %s /path/to/enginex-dvsd\n", argv[0]);
        return 2;
    }
    const char *bin = argv[1];
    char dir[] = "/tmp/dvsd-test-XXXXXX";
    if (!mkdtemp(dir)) { perror("mkdtemp"); return test_finish(1); }
    snprintf(test_dir, sizeof test_dir, "%s", dir);
    char sock[96], status[96];
    snprintf(sock, sizeof sock, "%s/dvs.sock", dir);
    snprintf(status, sizeof status, "%s/dvs.json", dir);
    snprintf(test_sock, sizeof test_sock, "%s", sock);
    snprintf(test_status, sizeof test_status, "%s", status);
    snprintf(test_log, sizeof test_log, "%s/log", dir);
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_handler = test_signal_handler;
    sigemptyset(&sa.sa_mask);
    sigaction(SIGINT, &sa, NULL);
    sigaction(SIGTERM, &sa, NULL);

    pid_t pid = fork();
    if (pid < 0) { perror("fork"); return test_finish(1); }
    test_child_pid = pid;
    if (pid == 0) {
        long max_fd = sysconf(_SC_OPEN_MAX);
        if (max_fd < 0) max_fd = 1024;
        if (max_fd > 65536) max_fd = 65536;
        for (int fd = 3; fd < max_fd; fd++) close(fd);
        if (!freopen(test_log, "w", stderr)) _exit(126);
        on_core_3();
        execl(bin, bin, "--sock", sock, "--status", status, (char *)NULL);
        _exit(127);
    }

    int fd = -1;
    struct sockaddr_un addr;
    memset(&addr, 0, sizeof addr);
    addr.sun_family = AF_UNIX;
    snprintf(addr.sun_path, sizeof addr.sun_path, "%s", sock);
    for (int i = 0; i < 100; i++) {
        fd = socket(AF_UNIX, SOCK_STREAM, 0);
        if (fd >= 0 && connect(fd, (struct sockaddr *)&addr, sizeof addr) == 0) break;
        if (fd >= 0) { close(fd); fd = -1; }
        sleep_us(20000);
    }
    if (fd < 0) {
        fprintf(stderr, "FAIL: could not connect to %s\n", sock);
        return test_finish(1);
    }
    test_fd = fd;

    for (long n = 1; n <= 16; n++)
        if (dvs_cores(n) & 1u << 3 || (n == 4 && dvs_cores(n) != 0x05u) || (n == 8 && dvs_cores(n) != 0xf0u) || (n != 4 && n != 8 && dvs_cores(n))) {
            fprintf(stderr, "FAIL: %ld cores: enginex-dvsd would go to %x\n", n, dvs_cores(n));
            return test_finish(1);
        }

    /* On a unit with four cores the service keeps off core 3, Engine's sound output, and core 1, the decoders of all decks (#506), and the log of a unit says so.
     * It listens before it is set, so this looks for a while. */
    if (sysconf(_SC_NPROCESSORS_CONF) == 4) {
        cpu_set_t cores;
        char said[4096] = "";
        int off = 0, told = 0;
        for (int i = 0; i < 100 && !(off && told); i++) {
            if (i) sleep_us(10000);
            CPU_ZERO(&cores);
            off = sched_getaffinity(pid, sizeof cores, &cores) == 0 && CPU_COUNT(&cores) && !CPU_ISSET(3, &cores) && !CPU_ISSET(1, &cores);
            told = read_file(test_log, said, sizeof said) >= 0 && strstr(said, "enginex-dvsd: runs on core 0 2\n");
        }
        if (!off) {
            fprintf(stderr, "FAIL: enginex-dvsd may run on core 3 (%d) or 1 (%d): with Engine's output thread it fills that core, and the sound gets holes\n",
                    CPU_ISSET(3, &cores) != 0, CPU_ISSET(1, &cores) != 0);
            return test_finish(1);
        }
        if (!told) {
            fprintf(stderr, "FAIL: the log does not say which cores enginex-dvsd runs on\n");
            return test_finish(1);
        }
    }

    const int flushes = flushes_zero(pid);
    if (flushes < 0) fprintf(stderr, "note: not looked whether enginex-dvsd counts numbers too small to be normal as zero (no ptrace here)\n");
    if (flushes == 0) {
        fprintf(stderr, "FAIL: enginex-dvsd calculates with numbers too small to be normal: a record that stands costs more than one that turns\n");
        return test_finish(1);
    }

    unsigned sr = 44100;
    size_t nframes = sr * 2; /* 2 seconds */
    int16_t *pcm = malloc(nframes * 2 * sizeof(int16_t));
    if (!pcm) abort();
    gen_profile("serato_cd", pcm, nframes, sr);

    int16_t *pcm_pair3 = malloc(nframes * 2 * sizeof(int16_t));
    int16_t *pcm_pair4 = malloc(nframes * 2 * sizeof(int16_t));
    if (!pcm_pair3 || !pcm_pair4) abort();
    gen_profile("traktor_a", pcm_pair3, nframes, sr);
    gen_profile("serato_2a", pcm_pair4, nframes, sr);

    /* 0. Two physical DVS pairs at once: deck 3 gets pair 2 and deck 4 gets
     * pair 3. Each decoder must lock its own stream and status must expose the
     * one-based physical pair and level. */
    if (send_pcm_two(fd, pcm_pair3, pcm_pair4, nframes, sr, 3, 2) != 0) {
        fprintf(stderr, "FAIL: send_pcm_two simultaneous\n");
        return test_finish(1);
    }
    char json[4096];
    if (!wait_for_two_locked_profiles(status, json, sizeof json, 5000u) ||
        !strstr(json, "\"deck\":3") || !strstr(json, "\"deck\":4") ||
        !strstr(json, "\"pair\":3,\"pairPeak\":333") ||
        !strstr(json, "\"pair\":4,\"pairPeak\":444") ||
        !strstr(json, "\"profile\":\"traktor_a\"") ||
        !strstr(json, "\"profile\":\"serato_2a\"")) {
        fprintf(stderr, "FAIL: simultaneous status timeout/unexpected: %s\n", json);
        return test_finish(1);
    }

    /* The right side of Deck 4's record goes away (a headshell's contact), Deck 3's goes on: the status says it for Deck 4 only, and so does the journal, once. When it is back
     * nothing is said any more. Then sound that is no record, on Deck 3 alone. */
    {
        int16_t *one = malloc(nframes * 2 * sizeof *one), *hum = malloc(nframes * 2 * sizeof *hum);
        if (!one || !hum) abort();
        for (size_t i = 0; i < nframes; i++) {
            one[i * 2] = pcm_pair4[i * 2];
            one[i * 2 + 1] = (int16_t)(pcm_pair4[i * 2] / 40); /* what the other coil lets through */
            const double s = (double)i / sr;
            hum[i * 2] = hum[i * 2 + 1] = (int16_t)lrint(6000.0 * sin(2.0 * M_PI * 440.0 * s) + 3000.0 * sin(2.0 * M_PI * 1320.0 * s));
        }
        for (int again = 0; again < 2; again++)
            if (send_pcm_two(fd, pcm_pair3, one, nframes, sr, 3, 2) != 0) return test_finish(1);
        sleep_us(50000);
        read_file(status, json, sizeof json);
        const char *d3 = strstr(json, "\"deck\":3"), *d4 = strstr(json, "\"deck\":4"), *why = strstr(json, "\"why\":\"left\"");
        if (!d3 || !d4 || !why || why < d4 || strstr(why + 1, "\"why\":") || count_in_file(test_log, "Deck 4: only the left side of its record arrives: left -") != 1 || count_in_file(test_log, "Deck 3: only") != 0) {
            fprintf(stderr, "FAIL: one side of Deck 4's record is gone, and the status says: %s\n", json);
            return test_finish(1);
        }
        if (send_pcm_two(fd, pcm_pair3, pcm_pair4, nframes, sr, 3, 2) != 0) return test_finish(1);
        sleep_us(50000);
        read_file(status, json, sizeof json);
        if (strstr(json, "\"why\":") || count_in_file(test_log, "Deck 4: its record is read now\n") != 1) {
            fprintf(stderr, "FAIL: both sides are back, and the status says: %s\n", json);
            return test_finish(1);
        }
        struct dvs_ipc_hdr anew; /* Deck 3 off and on: nothing is known of its input */
        memset(&anew, 0, sizeof anew);
        anew.magic = DVS_IPC_MAGIC; anew.rate = sr; anew.flags = DVS_IPC_FLAG_CAPTURE_BOUND;
        for (unsigned d = 0u; d < 4u; d++) anew.pair[d] = (uint8_t)(d + 1u);
        anew.modes[3] = 2;
        if (write_all(fd, &anew, sizeof anew) != 0) return test_finish(1);
        for (int again = 0; again < 3; again++)
            if (send_pcm_two(fd, hum, pcm_pair4, nframes, sr, 3, 2) != 0) return test_finish(1);
        sleep_us(50000);
        read_file(status, json, sizeof json);
        if (!strstr(json, "\"why\":\"sound\"") || count_in_file(test_log, "Deck 3: sound on its input, and no control record in it: left -") != 1) {
            fprintf(stderr, "FAIL: no record on Deck 3's input, and the status says: %s\n", json);
            return test_finish(1);
        }
        free(one);
        free(hum);
    }

    /* Switch deck 3 off while deck 4 continues to receive its own pair. */
    if (send_pcm_two(fd, pcm_pair4, pcm_pair4, nframes, sr, 0, 2) != 0) {
        fprintf(stderr, "FAIL: send_pcm_two deck-off\n");
        return test_finish(1);
    }
    sleep_us(50000);
    read_file(status, json, sizeof json);
    if (!strstr(json, "\"deck\":3,\"mode\":\"off\",\"active\":false") ||
        !strstr(json, "\"deck\":4,\"mode\":\"serato\",\"active\":true")) {
        fprintf(stderr, "FAIL: deck-off status unexpected: %s\n", json);
        return test_finish(1);
    }

    /* 1. Forward playback in serato mode (2) */
    struct dvs_ipc_reply said;
    memset(&said, 0, sizeof said);
    if (read_reply(fd, &said) != 1 || said.carrier[3] != 1000 || said.carrier[2] != 0 || said.pair[3] != 4) {
        fprintf(stderr, "FAIL: answer for decks 3 and 4: %d %d\n", said.carrier[2], said.carrier[3]);
        return test_finish(1);
    }
    if (send_pcm(fd, pcm, nframes, sr, 2) != 0) {
        fprintf(stderr, "FAIL: send_pcm forward\n");
        return test_finish(1);
    }
    {
        if (read_reply(fd, &said) != 1 || said.carrier[0] != 1000 || said.pair[0] != 1) {
            fprintf(stderr, "FAIL: answer for serato_cd: carrier %d on pair %d\n", said.carrier[0], said.pair[0]);
            return test_finish(1);
        }
    }
    sleep_us(50000);
    if (read_file(status, json, sizeof json) <= 0) {
        fprintf(stderr, "FAIL: status json missing\n");
        return test_finish(1);
    }
    if (!strstr(json, "\"locked\":true") || !strstr(json, "\"profile\":\"serato_cd\"") ||
        !strstr(json, "\"capturePairs\":[111,222,333,1344]") ||
        !strstr(json, "\"captureChannels\":[10,11,12,13,14,15,1344,17]") ||
        !strstr(json, "\"ringDropped\":7,\"mmapDupFrames\":256") ||
        !strstr(json, ",\"ch3\":\"zone\"") || !strstr(json, ",\"missing\":\"oneonly\"") ||
        !strstr(json, "\"deck\":1,") || !strstr(json, "\"took\":true,\"profile\":\"serato_cd\"") || count_in_file(status, "\"rests\":") != 1 || !strstr(json, "\"rests\":true,\"took\":true,") || count_in_file(status, "\"took\":") != 1 ||
        !strstr(json, "\"pair\":1,\"pairPeak\":111,\"drive\":true,\"heard\":true,\"carrierHz\":1000") ||
        !strstr(json, "\"pair\":0,\"pairPeak\":0,\"drive\":false") ||
        !strstr(json, "\"pair\":3,\"pairPeak\":333,\"drive\":false,\"heard\":false,\"carrierHz\":0") ||
        fabs(parse_pitch(json) - 1.0) > 0.02 ||
        !strstr(json, "\"speed\":") || fabs(strtod(strstr(json, "\"speed\":") + 8, NULL) - 1.0) > 0.005 ||
        !strstr(json, "\"leadMs\":0}")) { /* a control CD has none */
        fprintf(stderr, "FAIL: forward status unexpected: %s\n", json);
        return test_finish(1);
    }

    /* Blocks lost while the daemon was busy (0.4 s): the record is further on, but nobody lifted the needle. The same
     * jump without a gap in the capture is a needle drop. */
    if (!strstr(json, "\"needleSeq\":0")) { fprintf(stderr, "FAIL: a needle drop at the first lock: %s\n", json); return test_finish(1); }
    for (int real = 0; real < 2; real++) {
        if (send_pcm(fd, pcm, 256 * 100, sr, 2) != 0) return test_finish(1);
        sleep_us(50000);
        read_file(status, json, sizeof json);
        unsigned before = (unsigned)strtoul(strstr(json, "\"needleSeq\":") + 12, NULL, 10);
        if (!real) test_at += 256u * 70u;
        if (send_pcm(fd, pcm + 256 * 170 * 2, 256 * 100, sr, 2) != 0) return test_finish(1);
        sleep_us(50000);
        read_file(status, json, sizeof json);
        unsigned after = (unsigned)strtoul(strstr(json, "\"needleSeq\":") + 12, NULL, 10);
        if (after - before != (unsigned)real || !strstr(json, "\"locked\":true")) {
            fprintf(stderr, "FAIL: %s: %u needle drops\n", real ? "a real needle drop" : "lost blocks", after - before);
            return test_finish(1);
        }
        const char *skip = strstr(json, "\"needleSkipMs\":"); /* 70 blocks further on, without a moment in the air: it skipped */
        if (real && (!skip || fabs(strtod(skip + 15, NULL) - 70.0 * 256.0 / sr * 1000.0) > 10.0)) {
            fprintf(stderr, "FAIL: how far the needle skipped: %s\n", skip ? skip : json);
            return test_finish(1);
        }
    }

    /* On a microphone input: 6 mV of a cartridge, where 110 mV are full scale. The same record on an ordinary input afterwards has no curve. */
    {
        double *raw = malloc(nframes * 2 * sizeof *raw);
        static int16_t silent[44100]; /* half a second: another record is put on */
        if (!raw) abort();
        for (int turned = 0; turned < 2; turned++) {
            gen_profile("traktor_a", pcm, nframes, sr);
            for (size_t i = 0; i < nframes * 2; i++) raw[i] = pcm[i] / 16000.0;
            tc_without_preamp(raw, nframes, sr);
            for (size_t i = 0; i < nframes * 2; i++) pcm[i] = (int16_t)floor(32768.0 * 6.0 / 110.0 * 0.5 * raw[i] * (turned && (i & 1u) ? -1.0 : 1.0));
            test_phono = 1u;
            test_pair = turned ? 2u : 1u;
            if (send_pcm(fd, pcm, nframes, sr, 3) != 0) return test_finish(1);
            sleep_us(100000);
            /* As the hook hears the signal, a record with one channel turned round goes backwards: it is told to follow it that way. */
            if (read_reply(fd, &said) != 1 || said.carrier[0] != (turned ? -2000 : 2000) || said.curve != 1u) {
                fprintf(stderr, "FAIL: a cartridge on a microphone input%s: carrier %d, curve %u\n", turned ? ", one plug turned" : "", said.carrier[0], said.curve);
                return test_finish(1);
            }
            read_file(status, json, sizeof json);
            if (!strstr(json, "\"locked\":true") || fabs(parse_pitch(json) - 1.0) > 0.02 || !strstr(json, "\"noPreamp\":true,")) {
                fprintf(stderr, "FAIL: and the deck is told to go backwards: %s\n", json);
                return test_finish(1);
            }
        }
        /* A second-generation Traktor record, and a coil that takes the treble from 1000 Hz on: 8 times 20 us of it are missing (dvs_curve_dull). Deck 1's four bits. */
        struct tc_synth mk2;
        if (!tc_synth_open(&mk2, "traktor_mk2_a", 60.0)) abort();
        for (size_t i = 0; i < nframes; i++) tc_synth_sample(&mk2, (30.0 + (double)i / sr) * mk2.def->resolution, &raw[i * 2], &raw[i * 2 + 1]);
        tc_synth_close(&mk2);
        tc_without_preamp(raw, nframes, sr);
        tc_through_coil(raw, nframes, sr, 1000.0);
        for (size_t i = 0; i < nframes * 2; i++) pcm[i] = (int16_t)floor(32768.0 * 6.0 / 110.0 * 0.5 * raw[i]);
        memset(silent, 0, sizeof silent);
        test_pair = 1u;
        if (send_pcm(fd, silent, sizeof silent / 4u, sr, 3) != 0 || send_pcm(fd, pcm, nframes, sr, 3) != 0) return test_finish(1);
        sleep_us(150000);
        if (read_reply(fd, &said) != 1 || said.carrier[0] != 2500 || said.curve != 1u || (said.dull & 15u) < 7u || (said.dull & 15u) > 9u || said.dull >> 4) {
            fprintf(stderr, "FAIL: a coil that takes the treble: carrier %d, curve %u, dull %#x\n", said.carrier[0], said.curve, said.dull);
            return test_finish(1);
        }
        free(raw);
        gen_profile("serato_cd", pcm, nframes, sr); /* and it goes on with that one */
        test_phono = 0u;
        test_pair = 1u;
        if (send_pcm(fd, pcm, nframes, sr, 2) != 0) return test_finish(1);
        sleep_us(100000);
        if (read_reply(fd, &said) != 1 || said.carrier[0] != 1000 || said.curve != 0u || said.dull != 0u) {
            fprintf(stderr, "FAIL: an ordinary input again: carrier %d, curve %u, dull %#x\n", said.carrier[0], said.curve, said.dull);
            return test_finish(1);
        }
        const char *const cables[] = {"Deck 1: straight from the cartridge, without a phono preamp\n", "Deck 1: through a phono preamp\n"};
        for (int i = 0; i < 2; i++)
            if (count_in_file(test_log, cables[i]) != 1) {
                fprintf(stderr, "FAIL: the journal says %d times: %s", count_in_file(test_log, cables[i]), cables[i]);
                return test_finish(1);
            }
    }

    /* The journal says so, and does not fill up: 40 lines, then one more every 15 s. */
    for (int i = 0; i < 60; i++)
        if (send_pcm(fd, pcm + (i % 2) * 256 * 170 * 2, 256 * 60, sr, 2) != 0) return test_finish(1);
    sleep_us(50000);
    {
        static char said_so[65536];
        read_file(test_log, said_so, sizeof said_so);
        int lines = 0;
        for (const char *at = said_so; (at = strstr(at, ": the needle skipped by ")) != NULL; at++) lines++;
        if (!strstr(said_so, "Deck 1: reads serato_cd\n") || !strstr(said_so, "Deck 1: the needle skipped by +0.4 s, to ") || lines < 30 || lines > 40) {
            fprintf(stderr, "FAIL: the journal has %d needle drops:\n%s\n", lines, said_so);
            return test_finish(1);
        }
    }

    /* 2. Reverse playback */
    int16_t *rev = malloc(nframes * 2 * sizeof(int16_t));
    if (!rev) abort();
    for (size_t i = 0; i < nframes; i++) {
        rev[i * 2 + 0] = pcm[(nframes - 1 - i) * 2 + 0];
        rev[i * 2 + 1] = pcm[(nframes - 1 - i) * 2 + 1];
    }
    /* Both sides of each rename: the kernel merges equal events in a row, so one side alone always counts 1. */
    int watch = inotify_init1(IN_NONBLOCK);
    if (watch < 0 || inotify_add_watch(watch, dir, IN_MOVED_FROM | IN_MOVED_TO) < 0) return test_finish(1);
    struct timespec t0, t1;
    clock_gettime(CLOCK_MONOTONIC, &t0);
    if (send_pcm(fd, rev, nframes, sr, 2) != 0) {
        fprintf(stderr, "FAIL: send_pcm reverse\n");
        return test_finish(1);
    }
    clock_gettime(CLOCK_MONOTONIC, &t1);
    {
        static _Alignas(struct inotify_event) char ev[65536];
        double ms = (double)(t1.tv_sec - t0.tv_sec) * 1e3 + (double)(t1.tv_nsec - t0.tv_nsec) / 1e6;
        ssize_t n = read(watch, ev, sizeof ev);
        int writes = 0;
        for (ssize_t at = 0; at < n;) {
            const struct inotify_event *one = (const struct inotify_event *)(const void *)(ev + at);
            writes += (one->mask & IN_MOVED_TO) != 0;
            at += (ssize_t)sizeof *one + (ssize_t)one->len;
        }
        close(watch);
        if (writes < (int)(ms / 100.0) || writes > (int)(ms / 16.0) + 12) {
            fprintf(stderr, "FAIL: %d status writes for %zu packets in %.0f ms\n", writes, nframes / 256, ms);
            return test_finish(1);
        }
    }
    sleep_us(50000);
    read_file(status, json, sizeof json);
    if (!strstr(json, "\"locked\":true") || fabs(parse_pitch(json) - (-1.0)) > 0.02) {
        fprintf(stderr, "FAIL: reverse status unexpected: %s\n", json);
        return test_finish(1);
    }

    /* 3. Switch to traktor_a (2000 Hz, 1.5M-slot LUT) + reconnect must stay warm & lock cleanly */
    gen_profile("traktor_a", pcm, nframes, sr);
    if (send_pcm(fd, pcm, nframes, sr, 3) != 0) {
        fprintf(stderr, "FAIL: send_pcm traktor_a\n");
        return test_finish(1);
    }
    sleep_us(50000);
    read_file(status, json, sizeof json);
    if (!strstr(json, "\"locked\":true") || !strstr(json, "\"profile\":\"traktor_a\"") ||
        fabs(parse_pitch(json) - 1.0) > 0.02) {
        fprintf(stderr, "FAIL: traktor_a status unexpected: %s\n", json);
        return test_finish(1);
    }
    /* Transient reconnect preserves cached LUT and locks again cleanly. */
    close(fd);
    test_fd = -1;
    sleep_us(20000);
    fd = socket(AF_UNIX, SOCK_STREAM, 0);
    if (fd < 0 || connect(fd, (struct sockaddr *)&addr, sizeof addr) != 0) {
        if (fd >= 0) close(fd);
        fprintf(stderr, "FAIL: reconnect failed\n");
        return test_finish(1);
    }
    test_fd = fd;
    if (send_pcm(fd, pcm, nframes, sr, 3) != 0) return test_finish(1);
    sleep_us(50000);
    read_file(status, json, sizeof json);
    if (!strstr(json, "\"locked\":true") || !strstr(json, "\"profile\":\"traktor_a\"")) {
        fprintf(stderr, "FAIL: traktor_a post-reconnect unexpected: %s\n", json);
        return test_finish(1);
    }

    /* Another input for the deck: the old record is forgotten, the new one recognised with exchanged channels. */
    if (read_reply(fd, &said) != 1 || said.carrier[0] != 2000) {
        fprintf(stderr, "FAIL: answer for traktor_a: carrier %d\n", said.carrier[0]);
        return test_finish(1);
    }
    gen_profile("pioneer_a", pcm, nframes, sr);
    for (size_t i = 0; i < nframes; i++) {
        int16_t l = pcm[i * 2];
        pcm[i * 2] = pcm[i * 2 + 1];
        pcm[i * 2 + 1] = l;
    }
    test_pair = 4;
    struct dvs_ipc_hdr moved; /* the news may come without audio */
    memset(&moved, 0, sizeof moved);
    moved.magic = DVS_IPC_MAGIC;
    moved.rate = sr;
    moved.flags = DVS_IPC_FLAG_CAPTURE_BOUND;
    moved.modes[0] = 3;
    moved.pair[0] = test_pair;
    if (write_all(fd, &moved, sizeof moved) != 0) return test_finish(1);
    sleep_us(50000);
    if (read_reply(fd, &said) != 1 || said.carrier[0] != 0 || said.pair[0] != 4) {
        fprintf(stderr, "FAIL: input change without audio: %d on pair %d\n", said.carrier[0], said.pair[0]);
        return test_finish(1);
    }
    if (send_pcm(fd, pcm, 2560, sr, 1) != 0) return test_finish(1);
    sleep_us(50000);
    (void)read_reply(fd, &said);
    if (said.carrier[0] != 0 || said.pair[0] != 4) {
        fprintf(stderr, "FAIL: after an input change the daemon still says %d on pair %d\n", said.carrier[0], said.pair[0]);
        return test_finish(1);
    }
    if (send_pcm(fd, pcm + 2560 * 2, nframes - 2560, sr, 1) != 0) return test_finish(1);
    sleep_us(50000);
    if (read_reply(fd, &said) != 1 || said.carrier[0] != -1000) {
        fprintf(stderr, "FAIL: answer for an exchanged pioneer_a: carrier %d\n", said.carrier[0]);
        return test_finish(1);
    }

    /* Traktor MK2: one table, also when the hook reconnects. */
    {
        struct tc_synth mk2;
        const int tables = count_in_file(test_log, "Building LUT for 110 bit");
        if (!tc_synth_open(&mk2, "traktor_mk2_a", 10.0)) return test_finish(1);
        for (size_t i = 0; i < nframes; i++) {
            double l, r;
            tc_synth_sample(&mk2, 2500.0 + (double)i / sr * 2500.0, &l, &r);
            pcm[i * 2] = (int16_t)lrint(16000.0 * l);
            pcm[i * 2 + 1] = (int16_t)lrint(16000.0 * r);
        }
        tc_synth_close(&mk2);
        for (int round = 0; round < 2; round++) {
            if (send_pcm(fd, pcm, nframes, sr, 3) != 0) return test_finish(1);
            sleep_us(100000);
            if (read_reply(fd, &said) != 1 || said.carrier[0] != 2500) {
                fprintf(stderr, "FAIL: traktor_mk2_a round %d: carrier %d\n", round, said.carrier[0]);
                return test_finish(1);
            }
            if (round) break;
            close(fd);
            test_fd = -1;
            sleep_us(20000);
            fd = socket(AF_UNIX, SOCK_STREAM, 0);
            if (fd < 0 || connect(fd, (struct sockaddr *)&addr, sizeof addr) != 0) return test_finish(1);
            test_fd = fd;
        }
        int built = count_in_file(test_log, "Building LUT for 110 bit") - tables;
        if (built != 1) {
            fprintf(stderr, "FAIL: the MK2 table was built %d times\n", built);
            return test_finish(1);
        }
    }

    /* 4. Turn deck off -> active:false */
    struct dvs_ipc_hdr off;
    memset(&off, 0, sizeof off);
    off.magic = DVS_IPC_MAGIC;
    off.rate = sr;
    off.flags = DVS_IPC_FLAG_CAPTURE_BOUND;
    if (write_all(fd, &off, sizeof off) != 0) return test_finish(1);
    sleep_us(50000);
    read_file(status, json, sizeof json);
    if (!strstr(json, "\"deck\":1,\"mode\":\"off\",\"active\":false")) {
        fprintf(stderr, "FAIL: off status unexpected: %s\n", json);
        return test_finish(1);
    }

    close(fd);
    test_fd = -1;
    kill(pid, SIGTERM);
    int st = 0;
    while (waitpid(pid, &st, 0) < 0 && errno == EINTR) {}
    test_child_pid = -1;
    if (!WIFEXITED(st) || WEXITSTATUS(st) != 0) {
        fprintf(stderr, "FAIL: enginex-dvsd exit status %d\n", st);
        return test_finish(1);
    }
    struct stat sb;
    if (stat(sock, &sb) == 0) {
        fprintf(stderr, "FAIL: socket %s not cleaned up\n", sock);
        return test_finish(1);
    }

    free(pcm);
    free(pcm_pair3);
    free(pcm_pair4);
    free(rev);
    if (test_stop_signal) return test_finish(128 + test_stop_signal);
    (void)test_finish(0);
    printf("PASS: test_dvsd IPC (forward lock, reverse, answers, status rate, one MK2 table, off reset, clean SIGTERM)\n");
    return 0;
}
