#ifndef SC_REKORDBOX_WAVE_H
#define SC_REKORDBOX_WAVE_H

// rekordbox's detail waveform (PWV7 or PWV5, 150 entries a second) as the blocks of Engine's large waveform. It is asked
// for (SC_RBW_WAVE) on the thread of Engine's own "Calculating track waveform" job, before that reads any audio.
//
// Plain arithmetic without libm, tested on its own. Included once, by engine_ui_hook.c.

#include "rekordbox_file.h"

#define SC_RBW_WAVE "/v1/enginex/rekordbox/track-wave"
#define SC_RBW_COPY ".rbwave"           // beside a shadow deck's copy: the same reply for its source (pkg/webui saveShadowWave)
#define SC_RBW_COPY_COMES ".rbwave.part" // it is on its way
#define SC_RBW_COPY_ASK "/v1/enginex/shadow/copy-wave" // a copy without either: stream-sync is asked for it (pkg/webui serveShadowCopyWave)
#define SC_RBW_COPY_MORE ".rb"          // <copy>.rb.rbwave: rekordbox's picture beside the source's blocks, for a deck with another Waveform Style

// The copy has its waveform beside it, or it is on its way.
static int sc_rbw_copy_has(const char *file) {
    char path[PATH_MAX], comes[PATH_MAX];
    return snprintf(path, sizeof path, "%s" SC_RBW_COPY, file) < (int)sizeof path &&
           snprintf(comes, sizeof comes, "%s" SC_RBW_COPY_COMES, file) < (int)sizeof comes && (!access(path, F_OK) || !access(comes, F_OK));
}

// The waveform beside a shadow deck's copy of a track, or NULL. One that is on its way is waited for.
static unsigned char *sc_rbw_read_copy(const char *file, int timeout_ms, size_t *len) {
    char path[PATH_MAX], comes[PATH_MAX];
    if (snprintf(path, sizeof path, "%s" SC_RBW_COPY, file) >= (int)sizeof path ||
        snprintf(comes, sizeof comes, "%s" SC_RBW_COPY_COMES, file) >= (int)sizeof comes) return NULL;
    const long long deadline = sc_rbs_mono_ns() + (long long)timeout_ms * 1000000LL;
    while (access(path, F_OK) && !access(comes, F_OK) && sc_rbs_mono_ns() < deadline) nanosleep(&(struct timespec){0, 20000000}, NULL);
    const int fd = open(path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    struct stat st;
    unsigned char *b = NULL;
    if (fd >= 0 && !fstat(fd, &st) && S_ISREG(st.st_mode) && st.st_size > 0 && st.st_size <= (off_t)SC_RBW_MAX_BODY && (b = malloc((size_t)st.st_size))) {
        size_t have = 0;
        ssize_t n;
        while (have < (size_t)st.st_size && (n = read(fd, b + have, (size_t)st.st_size - have)) > 0) have += (size_t)n;
        if (have != (size_t)st.st_size) free(b), b = NULL;
        *len = have;
    }
    if (fd >= 0) close(fd);
    return b;
}

struct sc_rbw_wave {
    const unsigned char *bands; // low, mid, high of each entry, each band's highest entry 255
    uint32_t count;
    double per_second, rate, start; // entries and samples a second; Engine's sample position of entry 0
    float peak[3];                  // how loud each band's highest entry is, on Engine's scale
};

static int sc_rbw_parse_wave(const unsigned char *b, size_t n, struct sc_rbw_wave *w) {
    double v[6];
    if (n < 57 || memcmp(b, "RBXW1", 5)) return 0;
    w->count = sc_rbw_le32(b + 5);
    for (int i = 0; i < 6; i++) {
        uint64_t bits = (uint64_t)sc_rbw_le32(b + 9 + 8 * i) | (uint64_t)sc_rbw_le32(b + 13 + 8 * i) << 32;
        memcpy(&v[i], &bits, 8);
    }
    w->per_second = v[0], w->rate = v[1], w->start = v[2];
    for (int c = 0; c < 3; c++) {
        if (!(v[3 + c] > 0 && v[3 + c] <= 1)) return 0;
        w->peak[c] = (float)v[3 + c];
    }
    w->bands = b + 57;
    return w->count > 1 && (n - 57) / 3 == w->count && (n - 57) % 3 == 0 && w->per_second >= 1 && w->per_second <= 1000 &&
           w->rate >= 8000 && w->rate <= 400000 && w->start > -1e7 && w->start < 1e7;
}

// The waveform is this audio's: both are as long, to two seconds and a hundredth. Another file's, or a replaced
// file's, is not drawn: Engine builds its own then.
static int sc_rbw_fits(const struct sc_rbw_wave *w, long long frames) {
    const double audio = (double)frames / w->rate, wave = (double)w->count / w->per_second;
    const double apart = audio > wave ? audio - wave : wave - audio;
    return apart <= 2.0 + audio / 100;
}

// The bands (0..1) of the block of frames samples that starts at sample. An entry inside the block counts at its full
// height, so that no hit is lost where blocks are longer than entries; where they are shorter, two entries are joined
// by a line.
static void sc_rbw_block(const struct sc_rbw_wave *w, double sample, double frames, float out[3]) {
    const double scale = w->per_second / w->rate;
    const double from = (sample - w->start) * scale, to = from + frames * scale;
    const double at = (from + to) / 2 - 0.5; // entry i stands for its middle, i + 0.5
    long long i = (long long)at;
    if ((double)i > at) i--;
    const float share = (float)(at - (double)i);
    for (int c = 0; c < 3; c++) {
        const float a = i >= 0 && i < (long long)w->count ? w->bands[3 * i + c] : 0.f;
        const float b = i + 1 >= 0 && i + 1 < (long long)w->count ? w->bands[3 * (i + 1) + c] : 0.f;
        out[c] = a + (b - a) * share;
    }
    for (long long k = from < 0.5 ? 0 : (long long)(from - 0.5); k < (long long)w->count && (double)k + 0.5 < to; k++)
        if ((double)k + 0.5 >= from)
            for (int c = 0; c < 3; c++)
                if (w->bands[3 * k + c] > out[c]) out[c] = w->bands[3 * k + c];
    for (int c = 0; c < 3; c++) out[c] /= 255.f;
}

static uint16_t sc_rbw_u16(float v) {
    return v <= 0.f ? 0 : v >= 1.f ? 0xffff : (uint16_t)(v * 65535.f + 0.5f);
}

#endif
