/* Track Gain on Load: the pure logic. Header-only C11, no libm (the hook is preloaded into Engine's helper
 * commands, which do not load it), no allocation, no lock, no I/O.
 *
 * Who does what. The UI pack tells stream-sync (pkg/webui/track_gain.go) when a track is loaded on deck N;
 * stream-sync looks up how loud the track is (BS.1770 sidecar, else an estimate from the overview blob) and
 * publishes it per mixer channel in /run/enginex/track-gain. The hook reads that file on its settings poll
 * thread, works out the gain from the level of the setting (track_gain= in settings.conf) and writes it into
 * the channel's trim fader (the extra-gain slot Engine's own TrimControl keeps at 1.0). Nothing here runs in
 * the audio callback: Engine's smoother ramps to the new target.
 *
 * The arithmetic is the same as pkg/analyzer/trackgain.go (TrackGainDB); both are tested with the same cases. */
#ifndef SC_TRACKGAIN_H
#define SC_TRACKGAIN_H

#include <stddef.h>
#include <stdint.h>
#include <string.h>

#define SC_TG_CHANNELS 4
#define SC_TG_RECORD_SIZE 32
#define SC_TG_FEED_PATH "/run/enginex/track-gain"

/* The gain G of a track is limited so that its peak P (dBFS) does not light the channel meter's PK LED with the
 * trim at the printed "0" mark: G <= ceiling - P, where the board's ceiling is
 *     (PK threshold - 1 dB margin) - trim gain at the "0" mark.
 * An unknown peak allows min(ceiling, +6 dB). Reductions are free down to -24 dB. The target is -9 LUFS plus the
 * level (0, -3 or -6). */
#define SC_TG_REF_LUFS (-9.0f)
#define SC_TG_MAX_NO_PEAK (6.0f)
#define SC_TG_MIN_DB (-24.0f)
/* Defence against a damaged feed: nothing above +36 dB is applied whatever the file says. */
#define SC_TG_ABS_MAX_DB (36.0f)

/* One record of the feed, 4 of them (mixer channel 1-4), little-endian, guarded by a sequence that is odd while
 * the writer works: seq, flags, channel (1-4), serial (counts the writer's posts), lufs, peak_db, posted_ns.
 * posted_ns is CLOCK_MONOTONIC, in nanoseconds, when the writer posted the record. /run outlives Engine (and
 * stream-sync): a record posted before this Engine process started describes a track of an earlier session, never
 * the one on the deck now, so sc_tg_fresh refuses it until a new post replaces it. */
struct sc_tg_record {
    uint32_t seq, flags, channel, serial;
    float lufs, peak_db;
    uint64_t posted_ns;
};
_Static_assert(sizeof(struct sc_tg_record) == SC_TG_RECORD_SIZE, "the feed record is 32 bytes");
enum {
    SC_TG_VALID = 1u,      /* the track's loudness is known */
    SC_TG_PEAK_KNOWN = 2u, /* peak_db is a measured sample peak */
    SC_TG_LINE = 4u,       /* the channel is on Line/Phono: gain 1.0 */
};

/* Per-board constants. A board is enabled only by a row in one of the board tables; a board without one leaves
 * the feature off (the hook logs that). All 16 EngineX models are enabled:
 *   - Gen-2 armhf mixers (`5.4.0-sclive4`): `sc_tg_boards` (trim fader extra-gain slot)
 *   - Gen-1 armhf mixers (`5.4.0`): `sc_tg_boards_gen1` (`SC_TG_GEN1_ENABLED 1`, trim fader extra-gain slot)
 *   - Gen-2 AZ04 64-bit mixers (`5.4.0-az04`): `sc_tg_boards_az04` (trim fader extra-gain slot)
 *   - Gen-1 armhf standalone players (`5.4.0`): `sc_tg_boards_players` (per-deck digital output gain, -1.0 dBFS ceiling)
 *   pk_db        the level at which the channel meter's PK LED lights (or 0.0 dBFS DAC limit on players).
 *   trim_zero_db the trim's digital gain at the printed "0" mark (0.0 dB on players without a trim stage).
 *                Gen-2 JP21/JP20/JC11S/JP11S/NH08S/NH10: measured / silk-screen checked.
 *                Gen-1 mixers (JC11/JC16/JP11/NH08) and AZ04 mixers (JP24/RMZ2): mark conservatively deduced at 1 o'clock.
 *                Hardware tests were done on SC LIVE 4 (JP21); the other 15 boards are verified in headless Engine chroots. */
struct sc_tg_board {
    const char *code;
    float pk_db, trim_zero_db;
};
static const struct sc_tg_board sc_tg_boards[] = {
    /* Gen-2, 5.4.0-sclive4 Engine */
    {"JP21", -0.2f, -7.3f},     /* SC LIVE 4: measured, ceiling 6.1 dB */
    {"JP20", -0.2f, -7.3f},     /* SC LIVE 2: ceiling 6.1 dB */
    {"JC11S", -2.27f, -14.84f}, /* PRIME 4+: ceiling 11.57 dB */
    {"JP11S", -1.0f, -7.94f},   /* PRIME GO+: ceiling 5.94 dB */
    {"NH08S", -3.0f, -7.94f},   /* Mixstream Pro+: ceiling 3.94 dB */
    {"NH10", -3.0f, -7.94f},    /* Mixstream Pro Go: ceiling 3.94 dB */
};

/* Gen-1 mixers, 5.4.0 Engine */
#define SC_TG_GEN1_ENABLED 1
static const struct sc_tg_board sc_tg_boards_gen1[] = {
    {"JC11", -2.27f, -13.275f}, /* PRIME 4: ceiling 10.005 dB */
    {"JC16", 0.0f, -6.375f},    /* PRIME 2: ceiling 5.375 dB */
    {"JP11", -1.0f, -6.375f},   /* PRIME GO: ceiling 4.375 dB */
    {"NH08", -3.0f, -6.375f},   /* Mixstream Pro: ceiling 2.375 dB */
};

/* Gen-2 AZ04 64-bit mixers, 5.4.0-az04 Engine */
static const struct sc_tg_board sc_tg_boards_az04[] = {
    {"JP24", -2.0f, -6.375f},   /* PRIME 4 G2: specThresholds max 8 - headroomAdjustDb 10 = -2.0, ceiling 3.375 dB */
    {"RMZ2", -0.2f, -7.275f},   /* SYSTEM ONE: dBThresholds max -0.2, trimAdjustDb -0.9, ceiling 6.075 dB */
};

/* Gen-1 standalone players, 5.4.0 Engine (no channel trim stage: per-deck digital gain in hook_master_output, -1.0 dBFS ceiling) */
static const struct sc_tg_board sc_tg_boards_players[] = {
    {"JP07", 0.0f, 0.0f},       /* SC5000: ceiling -1.0 dBFS */
    {"JP08", 0.0f, 0.0f},       /* SC5000M: ceiling -1.0 dBFS */
    {"JP13", 0.0f, 0.0f},       /* SC6000: ceiling -1.0 dBFS */
    {"JP14", 0.0f, 0.0f},       /* SC6000M: ceiling -1.0 dBFS */
};

/* The row of an enabled board code in table (exact match), or NULL. */
static const struct sc_tg_board *sc_tg_table_find(const struct sc_tg_board *t, size_t n, const char *code) {
    if (!code) return NULL;
    for (size_t i = 0; i < n; i++)
        if (!strcmp(t[i].code, code)) return &t[i];
    return NULL;
}

/* The row of a board code (exact match), or NULL: not enabled. */
static const struct sc_tg_board *sc_tg_board_find(const char *code) {
    const struct sc_tg_board *b = sc_tg_table_find(sc_tg_boards, sizeof sc_tg_boards / sizeof *sc_tg_boards, code);
    if (!b && SC_TG_GEN1_ENABLED) b = sc_tg_table_find(sc_tg_boards_gen1, sizeof sc_tg_boards_gen1 / sizeof *sc_tg_boards_gen1, code);
    if (!b) b = sc_tg_table_find(sc_tg_boards_az04, sizeof sc_tg_boards_az04 / sizeof *sc_tg_boards_az04, code);
    if (!b) b = sc_tg_table_find(sc_tg_boards_players, sizeof sc_tg_boards_players / sizeof *sc_tg_boards_players, code);
    return b;
}

/* The highest gain, in dB, a track of 0 dBFS peak can have on the board. */
static float sc_tg_board_ceiling(const struct sc_tg_board *b) { return (b->pk_db - 1.0f) - b->trim_zero_db; }

/* The setting. -1: off. Otherwise the level in dB, 0, -3 or -6. */
#define SC_TG_OFF (-1000)

/* track_gain=<value> as a settings.conf line (with or without its newline). Returns 1 when the line is that
 * setting and sets *level to SC_TG_OFF or the dB; anything else after the "=" counts as off. */
static int sc_tg_setting_line(const char *line, int *level) {
    if (strncmp(line, "track_gain=", 11)) return 0;
    const char *v = line + 11;
    int n = 0;
    while (v[n] && v[n] != '\n' && v[n] != '\r') n++;
    *level = SC_TG_OFF;
    if (n == 1 && v[0] == '0') *level = 0;
    else if (n == 2 && v[0] == '-' && v[1] == '3') *level = -3;
    else if (n == 2 && v[0] == '-' && v[1] == '6') *level = -6;
    return 1;
}

/* True when the record was posted after this Engine process started: epoch_ns is CLOCK_MONOTONIC when the hook
 * loaded. A record with no time (an older writer, or none: 0) is never fresh. */
static int sc_tg_fresh(const struct sc_tg_record *r, uint64_t epoch_ns) { return r->posted_ns != 0 && r->posted_ns >= epoch_ns; }

static int sc_tg_finite(float v) { return v == v && v - v == 0.0f; }

/* The gain in dB of a record at a level, on a board whose ceiling is ceiling_db (sc_tg_board_ceiling). 0: the track
 * is not analysed, on a line, or the feed is unusable. *cap, when not NULL, gets the highest gain the track's peak and
 * the board allow (the ceiling the wish was held to); *limited, when not NULL, is 1 when that ceiling, the floor or the
 * absolute limit changed the wish. */
static int sc_tg_gain_ex(const struct sc_tg_record *r, int level, float ceiling_db, float *db, float *cap, int *limited) {
    if (level == SC_TG_OFF || !(r->flags & SC_TG_VALID) || (r->flags & SC_TG_LINE)) return 0;
    if (!sc_tg_finite(r->lufs) || r->lufs < -200.0f || r->lufs > 50.0f) return 0;
    float g = SC_TG_REF_LUFS + (float)level - r->lufs;
    float ceiling = ceiling_db < SC_TG_MAX_NO_PEAK ? ceiling_db : SC_TG_MAX_NO_PEAK;
    if ((r->flags & SC_TG_PEAK_KNOWN) && sc_tg_finite(r->peak_db)) ceiling = ceiling_db - r->peak_db;
    float wish = g;
    if (g > ceiling) g = ceiling;
    if (g < SC_TG_MIN_DB) g = SC_TG_MIN_DB;
    if (g > SC_TG_ABS_MAX_DB) g = SC_TG_ABS_MAX_DB;
    *db = g;
    if (cap) *cap = ceiling;
    if (limited) *limited = g != wish;
    return 1;
}
static int sc_tg_gain_db(const struct sc_tg_record *r, int level, float ceiling_db, float *db) {
    return sc_tg_gain_ex(r, level, ceiling_db, db, NULL, NULL);
}

/* What the hook applied to one channel, for the badge in the deck header (pkg/webui/track_gain_status.go reads it).
 * The hook publishes it from its settings poll thread, only when it changes, in /run/enginex/track-gain-applied: 4
 * records (channel 1-4), little-endian, guarded by the same kind of sequence as the feed (odd while it is written). The
 * console cannot work this out: the ceiling of the board and the level of the setting are the hook's. */
#ifndef SC_TG_APPLIED_PATH
#define SC_TG_APPLIED_PATH "/run/enginex/track-gain-applied"
#endif
struct sc_tg_applied {
    uint32_t seq, flags, channel, serial;
    float applied_db, lufs, cap_db;
    uint32_t reserved;
};
_Static_assert(sizeof(struct sc_tg_applied) == SC_TG_RECORD_SIZE, "the applied record is 32 bytes");
enum {
    SC_TG_AP_ACTIVE = 1u,  /* a gain from the feed is in force (applied_db) */
    SC_TG_AP_LIMITED = 2u, /* the ceiling (board or peak), the floor or the absolute limit held the wish back */
};

/* The record of channel ch (0-3) for the feed record r (NULL: none readable) at a level. serial is the feed record's, so
 * the console knows which post the hook has answered; flags 0 mean "no gain" (Off, a line, not analysed). seq is left
 * to the writer. */
static void sc_tg_applied_make(unsigned ch, const struct sc_tg_record *r, int level, float ceiling_db, struct sc_tg_applied *out) {
    float db, cap;
    int limited;
    memset(out, 0, sizeof *out);
    out->channel = ch + 1;
    if (!r || level == SC_TG_OFF) return;
    out->serial = r->serial;
    out->lufs = r->lufs;
    if (!sc_tg_gain_ex(r, level, ceiling_db, &db, &cap, &limited)) return;
    out->flags = SC_TG_AP_ACTIVE | (limited ? SC_TG_AP_LIMITED : 0u);
    out->applied_db = db;
    out->cap_db = cap;
}

/* True when two records say the same (the sequence is not part of it): nothing to write. */
static int sc_tg_applied_same(const struct sc_tg_applied *a, const struct sc_tg_applied *b) {
    return a->flags == b->flags && a->channel == b->channel && a->serial == b->serial &&
           !memcmp(&a->applied_db, &b->applied_db, sizeof a->applied_db) && !memcmp(&a->lufs, &b->lufs, sizeof a->lufs) &&
           !memcmp(&a->cap_db, &b->cap_db, sizeof a->cap_db);
}

/* 10^(db/20) without libm: 2^(db / 6.0206) from the integer part (exponent bits) and a degree-7 polynomial of
 * the fraction. Relative error under 5e-6 (0.00004 dB) on -48..+48 dB, which test_trackgain.c checks. */
static float sc_tg_db_to_lin(float db) {
    if (!sc_tg_finite(db)) return 1.0f;
    if (db > 48.0f) db = 48.0f;
    if (db < -48.0f) db = -48.0f;
    float x = db * 0.16609640474436813f; /* log2(10) / 20 */
    int i = (int)x;
    if ((float)i > x) i--;
    float f = x - (float)i; /* [0, 1) */
    float p = 1.0f + f * (0.6931472f + f * (0.2402265f + f * (0.0555041f + f * (0.0096181f + f * (0.0013333f + f * (0.0001540f + f * 0.0000153f))))));
    union { float f; uint32_t u; } s = {.u = (uint32_t)(i + 127) << 23};
    return p * s.f;
}

/* One whole record from the mapped feed, or 0 while the writer is in it (three tries). */
static int sc_tg_read(const struct sc_tg_record *feed, unsigned channel, struct sc_tg_record *out) {
    if (channel >= SC_TG_CHANNELS) return 0;
    const struct sc_tg_record *r = &feed[channel];
    for (unsigned tries = 0; tries < 3; tries++) {
        uint32_t seq = __atomic_load_n(&r->seq, __ATOMIC_ACQUIRE);
        if (!seq) return 0;
        if (seq & 1u) continue;
        memcpy(out, r, sizeof *out);
        __atomic_thread_fence(__ATOMIC_ACQUIRE);
        if (__atomic_load_n(&r->seq, __ATOMIC_ACQUIRE) != seq) continue;
        return out->channel == channel + 1 ? 1 : 0;
    }
    return 0;
}

/* What the hook has applied to one channel's fader. A fader the hook did not know yet is at Engine's own 1.0. */
struct sc_tg_chan {
    const void *fader;
    float applied;
};

/* Decides whether the extra gain of fader must be written: the gain it should have is want (1.0: none). A
 * different fader than last time (Engine rebuilt the channel) starts from Engine's 1.0. */
static int sc_tg_chan_update(struct sc_tg_chan *c, const void *fader, float want) {
    if (c->fader != fader) {
        c->fader = fader;
        c->applied = 1.0f;
    }
    if (!fader || c->applied == want) return 0;
    c->applied = want;
    return 1;
}

/* True when a smoother's target is not value * extra (relative tolerance 1e-4): Engine's setPosition read the old
 * extra and set its target after the hook's store (the knob moved while the hook applied a gain), so the target
 * carries the old gain. A target that is not a number counts as stale. */
static int sc_tg_target_stale(float value, float extra, float target) {
    float want = value * extra, d = target - want, tol;
    if (d < 0) d = -d;
    tol = (want < 0 ? -want : want) * 1e-4f + 1e-9f;
    return !(d <= tol);
}

/* The BL at site (A32): where it goes, or 0 for any other instruction. */
static inline uintptr_t sc_tg_bl_target(uint32_t insn, uintptr_t site) {
    if ((insn & 0xff000000u) != 0xeb000000u) return 0;
    int32_t off = (int32_t)(insn << 8) >> 6; /* imm24 << 2, signed */
    return (uintptr_t)((intptr_t)site + 8 + off);
}

/* Wait-free 1-pole ~10 ms smoother for per-deck digital Track Gain on standalone players (zero libm/locks/allocs). */
struct sc_tg_player_smoother {
    double cur;
    int init;
};

static inline void sc_tg_player_apply_planar(struct sc_tg_player_smoother *st, float *l, float *r, unsigned frames,
                                             float target, unsigned rate) {
    if (!st || frames == 0 || (!l && !r)) return;
    if (!st->init) {
        st->cur = 1.0;
        st->init = 1;
    }
    if (!sc_tg_finite(target) || target <= 0.0f) target = 1.0f;
    double cur = st->cur;
    double tgt = (double)target;
    if (cur == tgt) {
        if (tgt == 1.0) return;
        float g = (float)cur;
        for (unsigned i = 0; i < frames; i++) {
            if (l) l[i] *= g;
            if (r) r[i] *= g;
        }
        return;
    }
    unsigned sr = rate ? rate : 44100u;
    double alpha = 1.0 / (0.010 * (double)sr);
    if (alpha > 1.0) alpha = 1.0;
    if (alpha < 1e-4) alpha = 1e-4;
    for (unsigned i = 0; i < frames; i++) {
        cur += (tgt - cur) * alpha;
        float g = (float)cur;
        if (l) l[i] *= g;
        if (r) r[i] *= g;
    }
    double diff = tgt - cur;
    if (diff < 0.0) diff = -diff;
    if (diff < 1e-6) cur = tgt;
    st->cur = cur;
}

#endif
