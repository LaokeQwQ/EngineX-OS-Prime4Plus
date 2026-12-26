/* The sound of a Mod in the headphones (#534): the thread that reads the Mods' pipes and fills the rings of mod_sound.h, which tells the whole of it.
 * Never the audio thread. It waits for nobody longer than ms_turn says, reads at most what there is room for, and opens nothing but pipes.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later WITH EngineX-exception (see LICENSE-EXCEPTION)
 */
#ifndef ENGINEX_MOD_SOUND_READER_H
#define ENGINEX_MOD_SOUND_READER_H

#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <sys/stat.h>
#include <unistd.h>

#include "mod_sound.h"
#include "song_reader.h" /* sr_sinc, sr_window */

#ifndef F_SETPIPE_SZ
#define F_SETPIPE_SZ 1031 /* Linux; <fcntl.h> has it only with _GNU_SOURCE */
#endif

/* 48 kHz to `rate`: a sinc under a Kaiser window. On a frame of the Mod at 48 kHz the frame comes out bit for bit. */
static inline void ms_table(struct ms_sound *s, unsigned rate) {
    const double corner = rate < MS_RATE ? 0.92 * rate / MS_RATE : 1.0;
    if (s->table_rate == rate) return;
    s->table_rate = rate;
    for (int row = 0; row <= MS_PHASES; row++) {
        double v[MS_TAPS], sum = 0.0;
        for (int i = 0; i < MS_TAPS; i++) {
            const double x = i - MS_TAPS / 2 + 1 - (double)row / MS_PHASES;
            v[i] = sr_sinc(x * corner) * sr_window(x / (MS_TAPS / 2), 7.0);
            sum += v[i];
        }
        for (int i = 0; i < MS_TAPS; i++) s->table[row][i] = (float)(v[i] / sum);
    }
}

/* Silence before the next frame: nothing of an earlier sound is in the filter. */
static inline void ms_silence(struct ms_mod *m) {
    memset(m->in, 0, sizeof m->in);
    m->have = MS_TAPS / 2;
    m->at = 0.0;
}
static inline void ms_fresh(struct ms_mod *m) {
    ms_silence(m);
    m->drift = 0.0;
    m->low = m->least = (float)MS_LOW;
    m->second = 0;
    m->part = 0;
}

/* What the pipe has, up to MS_CHUNK frames, behind the frames in `in`. -1: nothing now. */
static inline int ms_read(struct ms_mod *m) {
    ssize_t n;
    do n = read(m->fd, m->raw + m->part, sizeof m->raw - m->part);
    while (n < 0 && errno == EINTR);
    m->nobody = n == 0;
    if (n <= 0) {
        if (n == 0) m->part = 0; /* the program is gone; the next one begins with a whole frame */
        return -1;
    }
    const unsigned bytes = m->part + (unsigned)n, frames = bytes / 4u;
    for (unsigned i = 0; i < frames; i++) {
        int16_t v[2];
        memcpy(v, m->raw + i * 4u, sizeof v);
        m->in[0][m->have + i] = (float)v[0] / 32768.0f;
        m->in[1][m->have + i] = (float)v[1] / 32768.0f;
    }
    m->have += frames;
    m->part = bytes % 4u;
    memmove(m->raw, m->raw + frames * 4u, m->part);
    return (int)frames;
}

/* Pipe to ring. Returns 1 when there was no room for more: the Mod is ahead and waits. */
static inline int ms_feed(struct ms_sound *s, struct ms_mod *m, uint64_t now) {
    const uint32_t full = m->rate / 1000u * MS_FULL, start = m->rate / 1000u * MS_START;
    const double step = (double)MS_RATE / m->rate * (1.0 + m->drift);
    uint32_t head = m->head, used = head - MS_GET(m->tail);
    const float there = (float)used * 1000.0f / (float)m->rate;
    int got = 0, waits = 0;
    if (m->empty && now - m->fed > 2000000u) m->late = now; /* a Mod that goes by the unit's clock fills the pipe at once */
    /* A sound has ended and is played: the filter still has its last frames, and they are not to come out in front of the next one. */
    if (!used && !__atomic_load_n(&m->playing, __ATOMIC_RELAXED) && now - m->heard > 20000000u) ms_silence(m);
    for (;;) {
        for (; used < full && (unsigned)m->at + MS_TAPS <= m->have; head++, used++, m->at += step) {
            const unsigned at = (unsigned)m->at;
            const float p = (float)(m->at - at) * MS_PHASES;
            const unsigned row = p < (float)(MS_PHASES - 1) ? (unsigned)p : MS_PHASES - 1;
            const float f = p - (float)row, *a = s->table[row], *b = s->table[row + 1], *x = m->in[0] + at, *y = m->in[1] + at;
            float l = 0.0f, r = 0.0f;
            for (int i = 0; i < MS_TAPS; i++) {
                const float c = a[i] + f * (b[i] - a[i]);
                l += c * x[i];
                r += c * y[i];
            }
            m->ring[0][head & (MS_RING - 1u)] = l;
            m->ring[1][head & (MS_RING - 1u)] = r;
        }
        if (used >= full) {
            waits = 1;
            break;
        }
        const unsigned gone = (unsigned)m->at < m->have ? (unsigned)m->at : m->have; /* the window goes on: what is behind it is not needed */
        memmove(m->in[0], m->in[0] + gone, (m->have - gone) * sizeof(float));
        memmove(m->in[1], m->in[1] + gone, (m->have - gone) * sizeof(float));
        m->have -= gone;
        m->at -= gone;
        const int n = ms_read(m);
        if (n < 0) break;
        got += n;
    }
    if (got) m->heard = now;
    m->empty = !waits;
    const uint32_t playing = __atomic_load_n(&m->playing, __ATOMIC_RELAXED);
    if (!waits && !got && now - m->heard > 20000000u) {
        if (now - m->heard > 200000000u) m->part = 0; /* half a frame of somebody who has stopped: the next one is a new beginning */
        if (!playing && used && used < start) /* a sound that is shorter than what a beginning takes: silence behind it, and it is heard */
            for (; used < start + MS_FADE; head++, used++) m->ring[0][head & (MS_RING - 1u)] = m->ring[1][head & (MS_RING - 1u)] = 0.0f;
    }
    MS_SET(m->head, head);

    /* The two clocks. */
    double dt = m->fed && now > m->fed ? (double)(now - m->fed) / 1e9 : 0.0, aim = 0.0;
    m->fed = now;
    if (dt > 0.25) dt = 0.25;
    if (!playing) {
        m->low = (float)MS_LOW;
        m->least = 1000.0f;
        m->second = now;
    } else {
        if (there < m->least) m->least = there;
        if (now - m->second >= 1000000000u) {
            m->low = m->least;
            m->least = 1000.0f;
            m->second = now;
        }
    }
    if (now - m->late < 500000000u) {
        aim = (double)(m->low - (float)MS_LOW) / MS_LOW * 3.0 * MS_DRIFT;
        if (aim > MS_DRIFT) aim = MS_DRIFT;
        if (aim < -MS_DRIFT) aim = -MS_DRIFT;
    }
    const double turn = MS_DRIFT * dt; /* a second from none to the most: nobody hears it move */
    m->drift += aim - m->drift > turn ? turn : aim - m->drift < -turn ? -turn : aim - m->drift;
    return waits;
}

/* One line of the list, "<level> <id>": the service writes it (soundList in pkg/mods/sound.go). 0: not such a line. */
static inline int ms_line(const char *line, size_t n, int *level, char id[MS_ID + 1]) {
    size_t at = 0, k = 0;
    int v = 0;
    for (; at < n && line[at] >= '0' && line[at] <= '9' && at < 2; at++) v = v * 10 + line[at] - '0';
    if (!at || v < 1 || v > MS_LEVELS || at >= n || line[at++] != ' ') return 0;
    for (; at < n; at++, k++) {
        const char c = line[at];
        const int letter = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z');
        if (k >= MS_ID || (!letter && (!k || (c != '.' && c != '_' && c != '-')))) return 0;
        id[k] = c;
    }
    id[k] = 0;
    *level = v;
    return k != 0;
}

/* The Mods the DJ allows now, from the text of the list. */
static inline void ms_allow(struct ms_sound *s, const char *text, size_t size) {
    for (int i = 0; i < MS_MODS; i++) s->mod[i].listed = 0;
    for (size_t at = 0; at < size;) {
        const char *end = memchr(text + at, '\n', size - at);
        const size_t n = end ? (size_t)(end - text) - at : size - at;
        char id[MS_ID + 1];
        int level;
        if (end && ms_line(text + at, n, &level, id)) { /* a line without its end is not written yet */
            struct ms_mod *m = NULL;
            for (int i = 0; i < MS_MODS && !m; i++) if (!strcmp(s->mod[i].id, id)) m = &s->mod[i];
            for (int i = 0; i < MS_MODS && !m; i++) if (!s->mod[i].id[0]) m = &s->mod[i];
            if (m) {
                uint32_t bits;
                if (!m->id[0]) memcpy(m->id, id, sizeof m->id);
                memcpy(&bits, &ms_levels[level], sizeof bits);
                __atomic_store_n(&m->level, bits, __ATOMIC_RELAXED);
                m->listed = 1;
            }
        }
        at += n + 1;
    }
}

static inline void ms_close(struct ms_mod *m) {
    if (m->fd >= 0) close(m->fd); /* a program that still writes is told: EPIPE */
    m->fd = -1;
}

/* The Mod's pipe, <dir>/<id>/pipe: opened once it is there, and anew when another one stands in its place. */
static inline void ms_open(struct ms_mod *m, const char *dir) {
    char path[256];
    struct stat st;
    if ((size_t)snprintf(path, sizeof path, "%s/%s/pipe", dir, m->id) >= sizeof path) return;
    if (m->fd >= 0) {
        if (!lstat(path, &st) && (uint64_t)st.st_dev == m->dev && (uint64_t)st.st_ino == m->ino) return;
        ms_close(m);
    }
    const int fd = open(path, O_RDONLY | O_NONBLOCK | O_NOFOLLOW | O_CLOEXEC);
    if (fd < 0) return;
    if (fstat(fd, &st) || !S_ISFIFO(st.st_mode)) {
        close(fd);
        return;
    }
    (void)fcntl(fd, F_SETPIPE_SZ, MS_PIPE);
    m->fd = fd;
    m->dev = st.st_dev;
    m->ino = st.st_ino;
    m->nobody = 1;
}

/* One turn of the reader. Returns the ms until the next one has to come at the latest; fds: the pipes in which sound is to be waited for until then. */
static inline int ms_turn(struct ms_sound *s, uint64_t now, int fds[MS_MODS], int *count) {
    const unsigned rate = __atomic_load_n(&s->rate, __ATOMIC_RELAXED);
    int wait = MS_LOOK_MS;
    *count = 0;
    for (int i = 0; i < MS_MODS; i++) {
        struct ms_mod *m = &s->mod[i];
        if (!m->id[0]) continue;
        const int play = m->order & 1, wanted = m->listed && m->fd >= 0 && rate;
        if (play && (!wanted || m->rate != rate)) MS_SET(m->order, m->order + 1u);
        if (!(m->order & 1)) {
            if (MS_GET(m->done) != m->order) { /* it is still fading out */
                if (wait > 5) wait = 5;
                continue;
            }
            if (!m->listed) {
                ms_close(m);
                m->id[0] = 0;
                continue;
            }
            if (!wanted) continue;
            ms_table(s, rate);
            ms_fresh(m);
            m->rate = rate;
            m->fed = m->heard = m->late = 0;
            m->empty = 0;
            MS_SET(m->order, m->order + 1u);
        }
        if (ms_feed(s, m, now)) {
            if (wait > 4) wait = 4; /* a twelfth of the ring */
        } else if (m->nobody || now - m->heard < 40000000u) { /* a pipe that nobody has open is always "ready": it cannot be waited for */
            if (wait > 10) wait = 10; /* half of what the pipe holds */
            if (!m->nobody) fds[(*count)++] = m->fd;
        } else {
            fds[(*count)++] = m->fd;
        }
    }
    return wait;
}

/* 1: no Mod is left, and nothing of one is to be heard any more. */
static inline int ms_empty(struct ms_sound *s) {
    for (int i = 0; i < MS_MODS; i++) if (s->mod[i].id[0]) return 0;
    return MS_GET(s->quiet) != 0;
}

#endif
