/* #465 lab: a deck stand-in that serves "future audio" the way pre_echo.h expects.
 *
 * A track (planar float stereo) plays from output frame `start` at track frame `seek_to`,
 * optionally inside a loop. The host moves `now` (the output frame being played) before
 * every px_process() call and changes `gen` when the mapping changes: seek, cue, loop in
 * or out, a new track. `blind` models the times a deck cannot predict its own output
 * (scratching, reverse play, a decoder that fell behind): fetch() then serves nothing.
 *
 * fetch() copies from memory the "deck" already has, so it is wait-free like the real
 * provider must be. It is also what the lab host plays as the dry signal (px_track_dry),
 * so dry and future always agree, as they would on a deck. */
#ifndef PX_TRACK_H
#define PX_TRACK_H
#include <stdint.h>

struct px_track {
    const float *l, *r;
    int64_t len;           /* track frames */
    int64_t start;         /* output frame where track frame seek_to plays */
    int64_t seek_to;
    int64_t loop_in, loop_out; /* track frames; loop active when loop_out > loop_in */
    int64_t now;           /* output frame being played */
    uint32_t horizon;      /* frames past `now` that are decoded and rendered */
    uint32_t gen;
    int blind;
};

static inline int64_t px_track_frame(const struct px_track *t, int64_t f)
{
    int64_t tf = t->seek_to + (f - t->start);
    if (t->loop_out > t->loop_in && tf >= t->loop_out) tf = t->loop_in + (tf - t->loop_in) % (t->loop_out - t->loop_in);
    return tf;
}

static inline void px_track_dry(const struct px_track *t, int64_t f, uint32_t n, float *l, float *r)
{
    for (uint32_t i = 0; i < n; i++) {
        int64_t tf = px_track_frame(t, f + (int64_t)i);
        int in = f + (int64_t)i >= t->start && tf >= 0 && tf < t->len;
        l[i] = in ? t->l[tf] : 0.0f;
        r[i] = in ? t->r[tf] : 0.0f;
    }
}

static inline uint32_t px_track_generation(void *ctx)
{
    return ((const struct px_track *)ctx)->gen;
}

static inline uint32_t px_track_fetch(void *ctx, uint32_t gen, int64_t frame, uint32_t n, float *l, float *r)
{
    const struct px_track *t = ctx;
    if (gen != t->gen || t->blind) return 0;
    int64_t last = t->now + (int64_t)t->horizon; /* last frame that is rendered */
    if (frame > last) return 0;
    if (frame + (int64_t)n - 1 > last) n = (uint32_t)(last - frame + 1);
    px_track_dry(t, frame, n, l, r);
    return n;
}

static inline struct px_provider px_track_provider(struct px_track *t)
{
    struct px_provider p = {px_track_generation, px_track_fetch, t, t->horizon};
    return p;
}

#endif
