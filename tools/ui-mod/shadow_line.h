// A shadow lane follows the other player's deck by that deck's own line (two linked SC5000 / SC6000, 4 Decks).
//
// Engine's audio thread tells the waveform, for every audio block, where the block starts and ends in the track and
// when it is heard; the waveform is drawn from that. The hook of the player that owns the deck sends this line to the
// hook of the player that shows the copy, over UDP and at once when it changes (play, pause, cue, a loop's turn, nudge,
// scratch, pitch). Before, the position went through both screens' QML timers and stream-sync, a background process
// on one CPU: 100 ms and more, and an estimate at the end of it.
//
// The player with the copy asks (SL_HELLO, ten times a second while a lane is followed); the other answers with its
// decks (SL_LINES) and from then on sends a new line the moment it draws it, until it was not asked for a second.
// Question and answer also carry the times that tell how far the two players' clocks are apart, as NTP does.
// Nobody asks: the thread sleeps, nothing is sent. No answer (an older EngineX, a CDJ, a deck whose waveform is not
// drawn): the lane follows stream-sync's position feed as before.
//
// This file holds the lines, the clock and the packets, without Engine: test_shadow_line.c.
#ifndef SHADOW_LINE_H
#define SHADOW_LINE_H
#include <stdint.h>
#include <string.h>

#define SL_PORT 50196 // stream-sync has the next three: 50197 deck sharing, 50198 a console's ask, 50199 the players' beacon
#define SL_MAGIC 0x314c5845u // "EXL1"
#define SL_DECKS 4
#define SL_PEERS 3
#define SL_ASK_NS UINT64_C(100000000)     // a player with a copy asks this often
#define SL_WANT_NS UINT64_C(2000000000)   // and this long after it last drew the lane
#define SL_WATCH_NS UINT64_C(1000000000)  // a player that asked gets new lines this long
#define SL_FRESH_NS UINT64_C(500000000)   // older news of a player are none
#define SL_DRAWN_NS UINT64_C(1000000000)  // a deck not drawn this long (another view covers it) may have left its line
                                          // unseen; a screen that only stalls, on a load say, is back before that
#define SL_REPEAT_NS UINT64_C(12000000)   // a new line goes out twice: one lost datagram costs 12 ms, not 100
#define SL_TOLERANCE 12.0                 // samples: 0.25 ms

enum { SL_HELLO = 1, SL_LINES = 2 };
enum { SL_LINE_KNOWN = 1, SL_LINE_DRAWN = 2 };

struct sl_line {
    double pos, rate;        // track samples at at_ns, samples a second (0: it stands; below 0: backwards)
    uint64_t at_ns;          // the sender's CLOCK_MONOTONIC_RAW
    uint32_t flags, count;   // SL_LINE_*; count grows with every new line
};
struct sl_packet {
    uint32_t magic;
    uint16_t type, size;
    uint64_t echo_ns, got_ns, sent_ns; // SL_LINES: sent_ns of the question answered and when it came (0: not asked)
    struct sl_line deck[SL_DECKS];
};
_Static_assert(sizeof(struct sl_line) == 32 && sizeof(struct sl_packet) == 32 + 4 * 32, "the packet is the same on both players");

static inline double sl_abs(double v) { return v < 0 ? -v : v; }
static inline int sl_finite(double v) { return v - v == 0.0; }

// The line's position at t (its sender's clock).
static inline double sl_line_at(const struct sl_line *l, uint64_t t) {
    return l->pos + l->rate * ((double)(int64_t)(t - l->at_ns) / 1e9);
}

// A line written by one thread and read by another: the count is odd while it is written.
struct sl_slot {
    uint32_t seq;
    struct sl_line line;
};
static inline void sl_put(struct sl_slot *s, const struct sl_line *l) {
    uint32_t seq = s->seq | 1u;
    __atomic_store_n(&s->seq, seq, __ATOMIC_RELAXED);
    __atomic_thread_fence(__ATOMIC_SEQ_CST);
    s->line = *l;
    __atomic_store_n(&s->seq, seq + 1u ? seq + 1u : 2u, __ATOMIC_RELEASE);
}
static inline int sl_get(const struct sl_slot *s, struct sl_line *out) {
    for (unsigned tries = 0; tries < 4; tries++) {
        uint32_t seq = __atomic_load_n(&s->seq, __ATOMIC_ACQUIRE);
        if (!seq) return 0;
        if (seq & 1u) continue;
        *out = s->line;
        __atomic_thread_fence(__ATOMIC_ACQUIRE);
        if (__atomic_load_n(&s->seq, __ATOMIC_RELAXED) == seq) return 1;
    }
    return 0;
}

// ---- the player that owns the deck: the thread that draws it ----
// The speed of a line is measured from one block to the next (their positions and the times they are heard), over the
// whole run as it grows. Engine's own block length is not enough: it is taken from the device's nominal rate, and
// stock only ever carries a position on inside one block with it.
struct sl_run {
    double pos, at;    // where this line began (track samples, seconds)
    double seen_pos, seen_at, speed; // the last block, and the speed measured up to it
    double scale;      // measured speed over the one a block names
};
struct sl_own {
    struct sl_slot slot[SL_DECKS];
    struct sl_run run[SL_DECKS];
    uint64_t drawn_ns[SL_DECKS];
};
static inline int sl_like(double a, double b, double part) { return sl_abs(a - b) <= part * sl_abs(b); }

// One audio block as Engine hands it to the waveform: from p0 to p1 in the track, heard from start (seconds) for dur.
// 1: the deck left the line last told (the other player has to hear of it).
static inline int sl_own_block(struct sl_own *o, unsigned d, double p0, double p1, double dur, double start, uint64_t now) {
    if (d >= SL_DECKS || !(dur > 0.0) || !(start > 0.0) || !sl_finite(p0) || !sl_finite(p1) || !sl_finite(dur) || !sl_finite(start)) return 0;
    __atomic_store_n(&o->drawn_ns[d], now, __ATOMIC_RELEASE);
    struct sl_run *r = &o->run[d];
    const struct sl_line *last = &o->slot[d].line; // only this thread writes it
    if (o->slot[d].seq && start == r->seen_at) return 0; // the same block, drawn again
    struct sl_line l = {.pos = p0, .rate = 0.0, .at_ns = (uint64_t)(start * 1e9)};
    double named = (p1 - p0) / dur, gone = start - r->seen_at, measured = gone > 0.0 ? (p0 - r->seen_pos) / gone : 0.0;
    if (!(r->scale > 0.0)) r->scale = 1.0;
    // From the last block to this one at about the speed the block names, or at the speed before: one movement. Else it
    // jumped, turned or was not drawn for a while: a line begins here.
    int one = gone > 0.0 && gone < 0.5 && named != 0.0 && measured != 0.0 && (named > 0.0) == (measured > 0.0) &&
              (sl_like(measured, named * r->scale, 0.12) || sl_like(measured, r->speed, 0.03));
    r->seen_pos = p0, r->seen_at = start, r->speed = measured;
    int on = o->slot[d].seq && (named == 0.0) == (last->rate == 0.0) && (named == 0.0 || sl_like(last->rate, named * r->scale, 0.12)) &&
             sl_abs(sl_line_at(last, l.at_ns) - p0) <= SL_TOLERANCE;
    if (one) {
        double run = start - r->at, speed = run > 0.0 ? (p0 - r->pos) / run : measured;
        if (!sl_like(speed, measured, 0.02)) r->pos = p0 - measured * gone, r->at = start - gone, speed = measured; // it bends (a nudge, a hand)
        if (start - r->at > 0.05) r->scale = speed / named;
        l.rate = speed;
    } else {
        r->pos = p0, r->at = start;
        l.rate = named * r->scale;
        if (last->rate != 0.0 && sl_like(last->rate, l.rate, 0.002)) l.rate = last->rate; // a cue or a loop keeps the speed
    }
    if (on) return 0;
    l.count = last->count + 1u;
    sl_put(&o->slot[d], &l);
    return 1;
}
static inline void sl_own_fill(const struct sl_own *o, struct sl_packet *p, uint64_t now) {
    for (unsigned d = 0; d < SL_DECKS; d++) {
        memset(&p->deck[d], 0, sizeof p->deck[d]);
        uint64_t drawn = __atomic_load_n(&o->drawn_ns[d], __ATOMIC_ACQUIRE);
        if (!drawn || !sl_get(&o->slot[d], &p->deck[d])) continue;
        p->deck[d].flags = SL_LINE_KNOWN | ((int64_t)(now - drawn) <= (int64_t)SL_DRAWN_NS ? SL_LINE_DRAWN : 0);
    }
}

// ---- the player that shows the copy ----
#define SL_CLOCKS 32
struct sl_peer {
    uint32_t ip;         // network order; 0: free
    uint64_t heard_ns;   // 0: not yet
    int64_t ahead_ns;    // its clock minus ours
    int known;           // ahead_ns is measured
    struct sl_slot slot[SL_DECKS];
    // The network thread's own: the last questions answered.
    struct { uint64_t rtt; int64_t ahead; uint64_t at; } clock[SL_CLOCKS];
    unsigned clocks;
    uint64_t asked_ns, last_sent;
    uint32_t via;        // it answers from this address (a player on cable and Wi-Fi in one network has two); 0: from ip
    uint64_t asked[4];   // the times of the last questions: an answer from another address has to know one
    unsigned questions;
};

// One answered question tells the other clock to within half of its trip. The quickest of the last three seconds
// counts (a slow one waited somewhere, on one way or the other), and the lane is moved over to it by a fifth of a
// millisecond a time: never a step on the screen.
static inline void sl_clock(struct sl_peer *p, uint64_t asked, uint64_t got, uint64_t sent, uint64_t now) {
    int64_t trip = (int64_t)(now - asked) - (int64_t)(sent - got);
    if ((int64_t)(now - asked) < 0 || (int64_t)(sent - got) < 0 || trip < 0 || trip > INT64_C(1000000000)) return;
    int64_t ahead = ((int64_t)(got - asked) + (int64_t)(sent - now)) / 2;
    unsigned n = p->clocks++ % SL_CLOCKS;
    p->clock[n].rtt = (uint64_t)trip, p->clock[n].ahead = ahead, p->clock[n].at = now;
    int64_t best = 0;
    uint64_t least = UINT64_MAX;
    for (unsigned i = 0; i < SL_CLOCKS && i < p->clocks; i++) {
        uint64_t age = now - p->clock[i].at;
        if (age > UINT64_C(4000000000)) continue;
        uint64_t cost = p->clock[i].rtt + age / 10000; // two crystals part by up to 100 us a second
        if (cost < least) least = cost, best = p->clock[i].ahead;
    }
    int64_t have = p->ahead_ns, off = best - have;
    if (!p->known || p->clocks < 6 || off > INT64_C(5000000) || off < -INT64_C(5000000)) have = best;
    else have += off > 200000 ? 200000 : off < -200000 ? -200000 : off;
    __atomic_store_n(&p->ahead_ns, have, __ATOMIC_RELAXED);
    __atomic_store_n(&p->known, 1, __ATOMIC_RELEASE);
}

static inline struct sl_peer *sl_peer_find(struct sl_peer *peers, uint32_t ip) {
    for (unsigned i = 0; ip && i < SL_PEERS; i++)
        if (__atomic_load_n(&peers[i].ip, __ATOMIC_ACQUIRE) == ip) return &peers[i];
    return 0;
}

// A datagram from a player we asked. An answer that overtook a newer one says nothing new.
static inline int sl_take(struct sl_peer *peers, uint32_t ip, const struct sl_packet *k, size_t size, uint64_t now) {
    if (size != sizeof *k || k->magic != SL_MAGIC || k->type != SL_LINES || k->size != sizeof *k) return 0;
    struct sl_peer *p = sl_peer_find(peers, ip);
    for (unsigned i = 0; !p && ip && i < SL_PEERS; i++) {
        if (!peers[i].ip) continue;
        int known = peers[i].via == ip;
        for (unsigned q = 0; !known && k->echo_ns && q < 4; q++) known = peers[i].asked[q] == k->echo_ns;
        if (known) p = &peers[i], p->via = ip;
    }
    if (!p) return 0;
    if (k->echo_ns) sl_clock(p, k->echo_ns, k->got_ns, k->sent_ns, now);
    int64_t newer = (int64_t)(k->sent_ns - p->last_sent);
    if (p->last_sent && newer <= 0 && newer > -INT64_C(2000000000)) return 0;
    p->last_sent = k->sent_ns;
    for (unsigned d = 0; d < SL_DECKS; d++) {
        struct sl_line l = k->deck[d];
        if (!sl_finite(l.pos) || !sl_finite(l.rate)) l.flags = 0;
        sl_put(&p->slot[d], &l);
    }
    __atomic_store_n(&p->heard_ns, now, __ATOMIC_RELEASE);
    return 1;
}

// The render thread: where deck src (1-4) of player ip is now. 0: it does not say. 2: that is where its last line
// leads, but its screen has not drawn the deck since (it stalls, or another view covers it): worth as much as it agrees
// with what stream-sync heard.
static inline int sl_follow(struct sl_peer *peers, uint32_t ip, unsigned src, uint64_t now, double *position) {
    struct sl_peer *p = sl_peer_find(peers, ip);
    if (!p || src < 1 || src > SL_DECKS || !__atomic_load_n(&p->known, __ATOMIC_ACQUIRE)) return 0;
    uint64_t heard = __atomic_load_n(&p->heard_ns, __ATOMIC_ACQUIRE);
    if (!heard || (int64_t)(now - heard) > (int64_t)SL_FRESH_NS) return 0;
    struct sl_line l;
    if (!sl_get(&p->slot[src - 1], &l) || !(l.flags & SL_LINE_KNOWN)) return 0;
    double at = sl_line_at(&l, now + (uint64_t)__atomic_load_n(&p->ahead_ns, __ATOMIC_RELAXED));
    if (!sl_finite(at)) return 0;
    *position = at;
    return l.flags & SL_LINE_DRAWN ? 1 : 2;
}

// Forgets a player nobody follows any more, so its place is free.
static inline void sl_peer_clear(struct sl_peer *p) {
    __atomic_store_n(&p->ip, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&p->heard_ns, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&p->known, 0, __ATOMIC_RELEASE);
    p->clocks = p->questions = 0, p->asked_ns = p->last_sent = 0, p->via = 0;
    memset(p->asked, 0, sizeof p->asked);
}
#endif
