/* Sandbox only (px-controls-sandbox.sh), never shipped: records what stock Engine hands to the sound card.
 * Preloaded in front of tools/shadow-twin/alsa_null_fixture.c. Every playback block's PXC_PAIR (default 0: channels 1 and 2)
 * goes to PXC_OUT as S32_LE stereo, and the probe marks its steps over HTTP (127.0.0.1:8097, GET /mark?l=<label>): one line
 * "<frame>\t<label>\t<peak of every channel since the last mark>" in PXC_MARKS, so the report cuts the recording by step.
 *   arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -shared -fPIC -o pxc.so px-controls-fixture.c -ldl -lpthread */
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <dlfcn.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

#define CHANNELS 16
static unsigned channels = 2;
static uint32_t peak[CHANNELS];
static uint64_t frames_out;
static void *playback;

int snd_pcm_hw_params(void *pcm, void *params) {
    static int (*next)(void *, void *);
    if (!next) next = dlsym(RTLD_NEXT, "snd_pcm_hw_params");
    int rc = next(pcm, params);
    int (*stream)(void *) = dlsym(RTLD_NEXT, "snd_pcm_stream");
    int (*count)(const void *, unsigned *) = dlsym(RTLD_NEXT, "snd_pcm_hw_params_get_channels");
    unsigned n = 0;
    if (rc >= 0 && stream && !stream(pcm) && count && count(params, &n) >= 0 && n && n <= CHANNELS) { channels = n; playback = pcm; }
    return rc;
}

long snd_pcm_writei(void *pcm, const void *data, unsigned long frames) {
    static long (*next)(void *, const void *, unsigned long);
    static int fd = -1;
    static unsigned pair;
    if (!next) {
        next = dlsym(RTLD_NEXT, "snd_pcm_writei");
        fd = open(getenv("PXC_OUT") ? getenv("PXC_OUT") : "/tmp/pxc-out.s32", O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0644);
        pair = getenv("PXC_PAIR") ? (unsigned)atoi(getenv("PXC_PAIR")) : 0;
    }
    if (pcm == playback && 2 * pair + 1 < channels) {
        const int32_t *s = data;
        int32_t out[1024];
        for (unsigned long i = 0, n = 0; i < frames; ++i, s += channels) {
            for (unsigned c = 0; c < channels; ++c) {
                uint32_t a = s[c] < 0 ? 0u - (uint32_t)s[c] : (uint32_t)s[c];
                if (a > peak[c]) peak[c] = a;
            }
            out[n++] = s[2 * pair]; out[n++] = s[2 * pair + 1];
            if (n == 1024 || i + 1 == frames) { (void)!write(fd, out, n * 4); n = 0; }
        }
        __atomic_add_fetch(&frames_out, frames, __ATOMIC_RELEASE);
    }
    return next(pcm, data, frames);
}

static void *serve(void *unused) {
    (void)unused;
    int s = socket(AF_INET, SOCK_STREAM | SOCK_CLOEXEC, 0), one = 1;
    struct sockaddr_in a = {.sin_family = AF_INET, .sin_port = htons(8097), .sin_addr.s_addr = htonl(INADDR_LOOPBACK)};
    setsockopt(s, SOL_SOCKET, SO_REUSEADDR, &one, sizeof one);
    if (bind(s, (struct sockaddr *)&a, sizeof a) || listen(s, 16)) { perror("PXC bind"); return NULL; }
    FILE *marks = fopen(getenv("PXC_MARKS") ? getenv("PXC_MARKS") : "/tmp/pxc-marks.tsv", "we");
    for (;;) {
        int c = accept4(s, NULL, NULL, SOCK_CLOEXEC);
        if (c < 0) continue;
        char req[1024] = {0}, label[128] = {0};
        if (recv(c, req, sizeof req - 1, 0) > 0 && sscanf(req, "GET /mark?l=%127[^ ]", label) == 1 && marks) {
            fprintf(marks, "%llu\t%s\t", (unsigned long long)__atomic_load_n(&frames_out, __ATOMIC_ACQUIRE), label);
            for (unsigned i = 0; i < channels; ++i) fprintf(marks, "%.4f ", (double)__atomic_exchange_n(&peak[i], 0, __ATOMIC_RELAXED) / 2147483648.0);
            fputc('\n', marks);
            fflush(marks);
        }
        static const char ok[] = "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok";
        (void)!send(c, ok, sizeof ok - 1, MSG_NOSIGNAL);
        close(c);
    }
}

__attribute__((constructor)) static void start(void) {
    char exe[128] = {0};
    if (readlink("/proc/self/exe", exe, sizeof exe - 1) <= 0 || !strstr(exe, "/Engine/Engine")) return;
    pthread_t t;
    if (!pthread_create(&t, NULL, serve, NULL)) pthread_detach(t);
}
