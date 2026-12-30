#ifndef ENGINEX_LIVE_STEMS_H
#define ENGINEX_LIVE_STEMS_H

/* EXLS v1, paired with internal/stems/live_shm.go. No callback hook here.
 * Bind a resident, read-only mapping on a worker BEFORE handing it to the
 * audio thread. Keep the mapping and state alive until that reader retires.
 * Never resize/truncate/reuse an attached file for a new track.
 */
#include <stddef.h>
#include <stdint.h>

#include "song_reader.h"

#if __BYTE_ORDER__ != __ORDER_LITTLE_ENDIAN__
#error EXLS requires little-endian PCM and atomics
#endif
_Static_assert(__atomic_always_lock_free(4, 0) && __atomic_always_lock_free(8, 0),
               "EXLS needs native lock-free 32/64-bit loads");
#define LS_MAGIC UINT32_C(0x534c5845)
enum { LS_MAX_SLOTS = 16, LS_MAX_BLOCK = 8192, LS_MAP_LIMIT = 48 << 20 };

struct ls_shm_header {
    uint32_t magic, version, num_slots, max_slot_frames, sample_rate;
    uint16_t channels, packed_stems; /* capacity, not necessarily actual */
    uint64_t generation;
    uint32_t active, track_hash[4], reserved;
    int64_t total_frames;
};

struct ls_shm_region {
    struct ls_shm_header header;
    unsigned char slots[];
};

struct ls_shm_slot {
    uint64_t seq, generation;
    int64_t start_frame;
    uint32_t frame_count, packed_stems, sample_rate;
    union {
        struct { uint16_t channels, flags; };
        uint32_t channels_flags;
    };
    uint32_t pcm[]; /* tight stem-major LE int16s, atomic in pairs */
};

#define LS_OFFSET(type, field, off) \
    _Static_assert(offsetof(struct type, field) == off, "EXLS offset: " #field)
_Static_assert(sizeof(struct ls_shm_header) == 64 && sizeof(struct ls_shm_region) == 64,
               "EXLS header size");
_Static_assert(sizeof(struct ls_shm_slot) == 40, "EXLS slot size");
LS_OFFSET(ls_shm_header, magic, 0);
LS_OFFSET(ls_shm_header, version, 4);
LS_OFFSET(ls_shm_header, num_slots, 8);
LS_OFFSET(ls_shm_header, max_slot_frames, 12);
LS_OFFSET(ls_shm_header, sample_rate, 16);
LS_OFFSET(ls_shm_header, channels, 20);
LS_OFFSET(ls_shm_header, packed_stems, 22);
LS_OFFSET(ls_shm_header, generation, 24);
LS_OFFSET(ls_shm_header, active, 32);
LS_OFFSET(ls_shm_header, track_hash, 36);
LS_OFFSET(ls_shm_header, reserved, 52);
LS_OFFSET(ls_shm_header, total_frames, 56);
LS_OFFSET(ls_shm_region, slots, 64);
LS_OFFSET(ls_shm_slot, seq, 0);
LS_OFFSET(ls_shm_slot, generation, 8);
LS_OFFSET(ls_shm_slot, start_frame, 16);
LS_OFFSET(ls_shm_slot, frame_count, 24);
LS_OFFSET(ls_shm_slot, packed_stems, 28);
LS_OFFSET(ls_shm_slot, sample_rate, 32);
LS_OFFSET(ls_shm_slot, channels, 36);
LS_OFFSET(ls_shm_slot, flags, 38);
LS_OFFSET(ls_shm_slot, channels_flags, 36);
LS_OFFSET(ls_shm_slot, pcm, 40);
#undef LS_OFFSET

/* One zero-initialized instance per deck and single audio reader. The owner takes the scratch and
 * pre-touches it and the mapping outside RT, before the reader can see either; without it nothing is mixed. */
struct ls_deck_rt_state {
    uint32_t fade_frames; /* 0 => 128, range 1..256 */
    const struct ls_shm_region *bound;
    size_t bytes;
    uint64_t generation, seq;
    int64_t next_frame;
    unsigned mode; /* 0 = no piece is read; otherwise slot index + 1 */
    unsigned remaining, fade_len; /* the fade from the last sample that was played, over a jump or a joint that breaks */
    float gain[4], wet, apart[2]; /* each part's level now, how far Engine's mix is replaced and by what it differs (as ls_single has them) */
    float edge[2], source[2];
    float steps[2]; /* the largest step from one sample to the next at the end of the last block */
    float (*scratch)[2]; /* LS_MAX_BLOCK of them; do not commit before validation */
};

/* Every load of a concurrently mutable field matches the Go store width.
 * Acquire on payload as well as sequence keeps the final sequence check
 * after sample reads, including on weakly ordered ARM. No spinning/retry. */
#define LS_LOAD(field) __atomic_load_n(&(field), __ATOMIC_ACQUIRE)

static inline size_t ls_stride(const struct ls_shm_region *shm, size_t bytes)
{
    if (!shm || ((uintptr_t)shm & 7u) || bytes < 64 || bytes > LS_MAP_LIMIT)
        return 0;
    const struct ls_shm_header *h = &shm->header;
    /* Geometry immutable after publication of magic. Widen BEFORE products. */
    if (LS_LOAD(h->magic) != LS_MAGIC || h->version != 1 ||
        !h->num_slots || h->num_slots > LS_MAX_SLOTS || !h->max_slot_frames ||
        h->sample_rate < 8000 || h->sample_rate > 192000 ||
        h->channels < 1 || h->channels > 2 ||
        h->packed_stems < 3 || h->packed_stems > 4 || h->reserved ||
        LS_LOAD(h->total_frames) <= 0)
        return 0;
    uint64_t len = (uint64_t)h->max_slot_frames * h->channels * h->packed_stems * 2;
    uint64_t stride = (40 + len + 7) & ~UINT64_C(7);
    return 64 + stride * h->num_slots == bytes ? (size_t)stride : 0;
}

/* Pass actual file size, not a size inferred from the potentially short map.
 * An unbound deck (including after a bind failure) can only bypass. */
static inline int ls_rt_bind(struct ls_deck_rt_state *rt,
                             const struct ls_shm_region *shm, size_t bytes)
{
    rt->bound = ls_stride(shm, bytes) ? shm : NULL;
    rt->bytes = bytes;
    rt->generation = rt->bound ? LS_LOAD(shm->header.generation) : 0;
    rt->mode = rt->remaining = 0;
    rt->wet = 0.f;
    rt->next_frame = -1;
    return rt->bound != NULL;
}

struct ls_span {
    const struct ls_shm_slot *slot;
    uint64_t seq;
    int64_t start;
    unsigned count, planes, mode;
};

/* Scheduler cores are disjoint. Handle a callback straddling two cores in
 * one slot scan, regardless of LRU order. Any gap rejects the WHOLE block. */
static inline int ls_find(const struct ls_shm_region *shm, size_t stride,
                          uint64_t generation, int64_t begin, int64_t end,
                          struct ls_span spans[2], unsigned *cut)
{
    const struct ls_shm_header *h = &shm->header;
    int64_t total = LS_LOAD(h->total_frames);
    if (begin < 0 || end > total)
        return 0;
    for (unsigned i = 0; i < h->num_slots; i++) {
        const struct ls_shm_slot *s =
            (const struct ls_shm_slot *)(shm->slots + i * stride);
        uint64_t seq = LS_LOAD(s->seq);
        if (!seq || (seq & 1) || LS_LOAD(s->generation) != generation)
            continue;
        int64_t start = LS_LOAD(s->start_frame);
        unsigned count = LS_LOAD(s->frame_count), planes = LS_LOAD(s->packed_stems);
        if (start < 0 || start >= end || !count || count > h->max_slot_frames ||
            start > total - count || start + count <= begin ||
            planes < 3 || planes > h->packed_stems ||
            LS_LOAD(s->sample_rate) != h->sample_rate ||
            LS_LOAD(s->channels_flags) != (UINT32_C(0x10000) | h->channels))
            continue;
        unsigned side = start > begin;
        spans[side] = (struct ls_span){s, seq, start, count, planes, i + 1};
    }
    if (!spans[0].slot)
        return 0;
    int64_t split = spans[0].start + spans[0].count;
    if (split >= end) {
        *cut = (unsigned)(end - begin);
        return 1;
    }
    if (!spans[1].slot || spans[1].start != split ||
        spans[1].start + spans[1].count < end)
        return 0;
    *cut = (unsigned)(split - begin);
    return 1;
}

static inline float ls_s16(uint32_t word)
{
    return (float)(int16_t)word * (1.f / 32768.f);
}

/* One level towards what is asked for, by `step` at most. */
static inline float ls_by(float v, float to, float step)
{
    return v < to - step ? v + step : v > to + step ? v - step : to;
}

/* Read each stereo pair once. Mono uses tight (possibly odd) plane lengths.
 * The checked span and immutable capacity bound all reads even if evicted.
 * Each part's level moves towards `to` by `step` a frame; returns how many frames, from the first on, ended with one still on its way. */
static inline unsigned ls_stage(const struct ls_span *p, unsigned channels, unsigned offset, unsigned n, float gain[4], const float to[4],
                                const float step[4], const float *l, const float *r, float (*dst)[2])
{
    unsigned moved = 0;
    int moving = gain[0] != to[0] || gain[1] != to[1] || gain[2] != to[2] || gain[3] != to[3];
    for (unsigned i = 0; i < n; i++) {
        float v[4][2];
        for (unsigned k = 0; k < p->planes; k++) {
            unsigned index = (p->count * k + offset + i) * channels;
            uint32_t pair = LS_LOAD(p->slot->pcm[index >> 1]);
            v[k][0] = ls_s16(pair >> ((index & 1) * 16));
            v[k][1] = channels == 2 ? ls_s16(pair >> 16) : v[k][0];
        }
        if (p->planes == 3) {
            v[3][0] = l[i] - (v[0][0] + v[1][0] + v[2][0]);
            v[3][1] = r[i] - (v[0][1] + v[1][1] + v[2][1]);
        }
        if (moving) {
            moving = 0;
            for (unsigned k = 0; k < 4; k++) {
                gain[k] = ls_by(gain[k], to[k], step[k]);
                moving |= gain[k] != to[k];
            }
            moved += (unsigned)moving;
        }
        for (unsigned c = 0; c < 2; c++)
            dst[i][c] = gain[0] * v[0][c] + gain[1] * v[1][c] +
                        gain[2] * v[2][c] + gain[3] * v[3][c];
    }
    return moved;
}

/* The largest step between neighbours in n samples, `stride` floats apart. */
enum { LS_NEAR = 16 };
static inline float ls_largest_step(const float *x, unsigned stride, unsigned n)
{
    float most = 0.f;
    for (unsigned i = 1; i < n; i++) {
        const float d = __builtin_fabsf(x[i * stride] - x[(i - 1) * stride]);
        if (d > most)
            most = d;
    }
    return most;
}

/* Does what comes now (n samples of each side, `stride` floats apart) go on from the last sample that was played? The step into it is no larger than
 * twice the steps around it. The pieces of a song are cut out of one sound, so the next one does; a fade there held one sample for 128 frames: a thump
 * every four seconds, plain to hear beside a muted bass. */
static inline int ls_goes_on(const struct ls_deck_rt_state *rt, const float before[2], const float *l, const float *r, unsigned stride, unsigned n)
{
    if (n > LS_NEAR)
        n = LS_NEAR;
    const float *const side[2] = {l, r};
    for (unsigned c = 0; c < 2; c++) {
        const float after = ls_largest_step(side[c], stride, n);
        if (!(__builtin_fabsf(side[c][0] - rt->edge[c]) <= 2.f * (before[c] > after ? before[c] : after)))
            return 0;
    }
    return 1;
}

/* Like dsp_smooth.h, do not allow finite-math assumptions to erase guards. */
static inline int ls_finite(float x)
{
    union { float f; uint32_t bits; } u = {x};
    return (u.bits & UINT32_C(0x7f800000)) != UINT32_C(0x7f800000);
}

/* Engine's sample with the part sum `y` in its place as far as `wet` says. */
static inline float ls_mixed(float input, float y, float wet)
{
    return wet == 1.f ? y : wet == 0.f ? input : (1.f - wet) * input + wet * y;
}

/* Fade from the last sample that was played to what comes now. */
static inline void ls_from_edge(struct ls_deck_rt_state *rt)
{
    const unsigned n = rt->fade_frames ? rt->fade_frames : 128;
    rt->fade_len = rt->remaining = n < 256 ? n : 256;
    rt->source[0] = rt->edge[0];
    rt->source[1] = rt->edge[1];
}

/* 1: validated separated block, 0: original mix (possibly taking over again).
 * in-place L/R supported. Call with stable audio-thread-local gain snapshot.
 * Hard off/unbound or changed generation invalidates all old audio at once.
 * A pad moves its part by 1/fade_frames a sample. From the mix the parts are faded in; back to the mix the levels go to 1 first and the mix then takes
 * over, as packed parts do not add up to it exactly. Where a piece is missing the mix goes on, and what the parts differed by is held and faded away.
 * Only a jump, and a joint where the sound really breaks, fade from the last sample that was played. */
static inline int ls_mix_block(const struct ls_shm_region *shm,
                               struct ls_deck_rt_state *rt,
                               int64_t start_frame, uint32_t frames,
                               const float *in_l, const float *in_r,
                               float *out_l, float *out_r,
                               const float stem_gains[4])
{
    if (!frames || !in_l || !in_r || !out_l || !out_r)
        return 0;
    if (!rt || !rt->scratch || !shm || shm != rt->bound || !stem_gains ||
        frames > LS_MAX_BLOCK || start_frame < 0 ||
        start_frame > INT64_MAX - frames)
        goto bypass;
    size_t stride = ls_stride(shm, rt->bytes);
    if (!stride || LS_LOAD(shm->header.active) != 1)
        goto bypass;
    uint64_t gen = LS_LOAD(shm->header.generation);
    if (!gen || rt->generation != gen) {
        rt->generation = gen;
        goto bypass;
    }
    int unity = 1;
    for (unsigned k = 0; k < 4; k++) {
        float g = stem_gains[k];
        if (!ls_finite(g) || g < 0.f || g > 4.f)
            goto bypass;
        if (__builtin_fabsf(g - 1.f) >= 1e-6f)
            unity = 0;
    }
    const unsigned len = !rt->fade_frames ? 128 : rt->fade_frames < 256 ? rt->fade_frames : 256;
    const float was = rt->wet;
    const int jump = rt->next_frame >= 0 && start_frame != rt->next_frame;
    struct ls_span p[2];
    p[0].slot = p[1].slot = NULL;
    unsigned cut = frames, moved = 0;
    int64_t end = start_frame + frames;
    int there = (!unity || was > 0.f) && ls_find(shm, stride, gen, start_frame, end, p, &cut);
    float before_stage[4], step[4];
    if (there) {
        for (unsigned k = 0; k < 4; k++) {
            if (was == 0.f) /* so far the mix, with every part in it: the fade from it is enough */
                rt->gain[k] = stem_gains[k];
            before_stage[k] = rt->gain[k];
            const float far = __builtin_fabsf(stem_gains[k] - rt->gain[k]); /* a boost of more than 1 takes `len` samples, too */
            step[k] = (far > 1.f ? far : 1.f) / (float)len;
        }
        moved = ls_stage(&p[0], shm->header.channels, (unsigned)(start_frame - p[0].start),
                         cut, rt->gain, stem_gains, step, in_l, in_r, rt->scratch);
        if (cut < frames)
            moved += ls_stage(&p[1], shm->header.channels, 0, frames - cut, rt->gain, stem_gains, step,
                              in_l + cut, in_r + cut, rt->scratch + cut);
        if (LS_LOAD(p[0].slot->seq) != p[0].seq ||
            (cut < frames && LS_LOAD(p[1].slot->seq) != p[1].seq)) {
            there = 0; /* replaced while it was read: as if it were not there */
            for (unsigned k = 0; k < 4; k++)
                rt->gain[k] = before_stage[k];
        }
    }
    if (LS_LOAD(shm->header.active) != 1 || LS_LOAD(shm->header.generation) != gen)
        goto bypass;
    if (!there)
        cut = frames;

    if (jump && (was > 0.f || there)) { /* another place of the song: from the sample that was played to what is there */
        ls_from_edge(rt);
        rt->wet = there ? 1.f : 0.f;
    }
    for (unsigned i = 0; i < frames; i++) {
        if (i == 0 || i == cut) {
            const struct ls_span *now = there ? &p[i ? 1 : 0] : NULL;
            const unsigned mode = now ? now->mode : 0;
            /* A new piece in the place of one that was being heard. The pieces of a song are cut out of one sound, so it goes on. */
            if (now && !jump && rt->next_frame >= 0 && (rt->wet > 0.f || rt->remaining) && (rt->mode != mode || rt->seq != now->seq)) {
                float first[LS_NEAR][2], w = rt->wet, before[2];
                unsigned n = (i ? frames : cut) - i;
                if (n > LS_NEAR)
                    n = LS_NEAR;
                for (unsigned j = 0; j < n; j++) {
                    w = ls_by(w, unity && i + j >= moved ? 0.f : 1.f, 1.f / (float)len);
                    first[j][0] = ls_mixed(in_l[i + j], rt->scratch[i + j][0], w);
                    first[j][1] = ls_mixed(in_r[i + j], rt->scratch[i + j][1], w);
                }
                const unsigned had = i < LS_NEAR ? i : LS_NEAR;
                before[0] = ls_largest_step(out_l + i - had, 1, had);
                before[1] = ls_largest_step(out_r + i - had, 1, had);
                if (had < LS_NEAR)
                    for (unsigned c = 0; c < 2; c++)
                        if (rt->steps[c] > before[c])
                            before[c] = rt->steps[c];
                if (!ls_goes_on(rt, before, &first[0][0], &first[0][1], 2, n)) {
                    ls_from_edge(rt);
                    rt->wet = 1.f;
                }
            }
            rt->mode = mode;
            rt->seq = now ? now->seq : 0;
        }
        const float l = in_l[i], r = in_r[i];
        float y[2] = {l + rt->apart[0], r + rt->apart[1]};
        if (there) {
            y[0] = rt->scratch[i][0];
            y[1] = rt->scratch[i][1];
            rt->apart[0] = ls_finite(y[0] - l) ? y[0] - l : 0.f;
            rt->apart[1] = ls_finite(y[1] - r) ? y[1] - r : 0.f;
        }
        rt->wet = ls_by(rt->wet, there && !(unity && i >= moved) ? 1.f : 0.f, 1.f / (float)len);
        float v[2] = {ls_mixed(l, y[0], rt->wet), ls_mixed(r, y[1], rt->wet)};
        if (rt->remaining) {
            const float t = 1.f - (float)--rt->remaining / rt->fade_len;
            for (unsigned c = 0; c < 2; c++)
                v[c] = ls_mixed(rt->source[c], v[c], t);
        }
        out_l[i] = rt->edge[0] = ls_finite(l) && ls_finite(v[0]) ? v[0] : 0.f;
        out_r[i] = rt->edge[1] = ls_finite(r) && ls_finite(v[1]) ? v[1] : 0.f;
    }
    const unsigned n = frames < LS_NEAR ? frames : LS_NEAR;
    rt->steps[0] = ls_largest_step(out_l + frames - n, 1, n);
    rt->steps[1] = ls_largest_step(out_r + frames - n, 1, n);
    rt->next_frame = end;
    return there && !unity;

bypass:
    if (rt) {
        rt->mode = rt->remaining = 0;
        rt->wet = 0.f;
        rt->next_frame = -1;
    }
    for (unsigned i = 0; i < frames; i++) {
        float l = in_l[i], r = in_r[i];
        out_l[i] = ls_finite(l) ? l : 0;
        out_r[i] = ls_finite(r) ? r : 0;
    }
    return 0;
}

static inline void ls_plane(const struct ls_span *p, unsigned channels, unsigned part, unsigned offset, unsigned n, float (*dst)[2])
{
    for (unsigned i = 0; i < n; i++) {
        unsigned index = (p->count * part + offset + i) * channels;
        uint32_t pair = LS_LOAD(p->slot->pcm[index >> 1]);
        dst[i][0] = ls_s16(pair >> ((index & 1) * 16));
        dst[i][1] = channels == 2 ? ls_s16(pair >> 16) : dst[i][0];
    }
}

/* n <= LS_MAX_BLOCK frames of one part from `at` on, for the Stems FX (stem_fx.h). 0: not in memory, or replaced while it was read;
 * also a part that is only what the others leave of the mix (three packed parts). */
static inline int ls_read_part(const struct ls_shm_region *shm, size_t bytes, unsigned part, int64_t at, uint32_t n, float (*dst)[2])
{
    size_t stride = ls_stride(shm, bytes);
    if (!stride || part > 3 || !n || n > LS_MAX_BLOCK || LS_LOAD(shm->header.active) != 1)
        return 0;
    struct ls_span p[2];
    p[0].slot = p[1].slot = NULL;
    unsigned cut = n;
    if (!ls_find(shm, stride, LS_LOAD(shm->header.generation), at, at + n, p, &cut) || p[0].planes <= part ||
        (cut < n && p[1].planes <= part))
        return 0;
    ls_plane(&p[0], shm->header.channels, part, (unsigned)(at - p[0].start), cut, dst);
    if (cut < n)
        ls_plane(&p[1], shm->header.channels, part, 0, n - cut, dst + cut);
    return LS_LOAD(p[0].slot->seq) == p[0].seq && (cut == n || LS_LOAD(p[1].slot->seq) == p[1].seq);
}

/* ---- a deck without key lock ----
 * Engine reads such a deck one output frame at a time, anywhere between two frames of the track, in any direction and at any speed, through
 * another function than the blocks above. What it gives is the mix. ls_single_frame puts the parts in its place, read between the same four
 * frames with the same curve, so that a part which stays on sounds as before. While every part is on, Engine's frame is not touched. */
enum { LS_WINDOW = 64, LS_RAMP = 128 };
struct ls_single {
    float part[4][LS_WINDOW][2]; /* the parts from frame `from` of the track on */
    int64_t from;
    unsigned planes; /* how many of them are there; 0: none, 3: the melody is what the others leave of the mix */
    unsigned wait;   /* frames until the memory is asked again */
    unsigned tick;
    const struct ls_shm_region *bound;
    uint64_t generation;
    double was;
    float gain[4], wet, apart[2]; /* wet: how far Engine's mix is replaced; apart: by what it differs */
    float edge[2];                /* the last frame that was played */
    const struct sr_tables *tables; /* the song is made by song_reader.h (#464): the parts as well, or what the others leave of the mix is not the melody */
    struct sr_reader *reader;       /* where it keeps them; NULL: Engine's curve */
};

/* Key lock switched while a part is out or on its way: the other way of reading goes on from the same levels, or the part would flash up. */
static inline void ls_to_single(struct ls_single *s, struct ls_deck_rt_state *rt, const float gains[4])
{
    (void)gains; /* the levels are those the blocks had reached; ls_single_frame goes on towards what is asked for */
    if (rt->wet > 0.f) {
        s->wet = rt->wet;
        for (unsigned k = 0; k < 4; k++)
            s->gain[k] = rt->gain[k];
        s->apart[0] = rt->apart[0];
        s->apart[1] = rt->apart[1];
    }
    rt->mode = rt->remaining = 0;
    rt->wet = 0.f;
    rt->next_frame = -1;
}
static inline void ls_to_blocks(struct ls_single *s, struct ls_deck_rt_state *rt)
{
    if (s->wet > 0.f && rt->wet == 0.f) {
        rt->wet = s->wet;
        for (unsigned k = 0; k < 4; k++)
            rt->gain[k] = s->gain[k];
        rt->apart[0] = s->apart[0];
        rt->apart[1] = s->apart[1];
        rt->mode = rt->remaining = 0;
        rt->next_frame = -1; /* the blocks ask for other places than the frames did: nothing to compare with */
    }
    s->wet = 0.f;
}

/* Engine's own curve through four frames, at `t` between the second and the third (DirectAccessSource, the same in all three builds). */
static inline float ls_between(float a, float b, float c, float d, float t)
{
    const float x = (b + d) * 0.5f - c, y = (a + c) * 0.5f - b, s = t + 1.f;
    return t * (b + t * t * x + t * ((c - b) - x)) + (1.f - t) * (a + y * s * s + ((b - a) - y) * s);
}

/* The parts of LS_WINDOW frames from `at` on; before and after the track they are silent. Returns how many, 0 if they are not in memory. */
static inline unsigned ls_window(const struct ls_shm_region *shm, size_t bytes, int64_t at, float part[4][LS_WINDOW][2])
{
    size_t stride = ls_stride(shm, bytes);
    if (!stride || LS_LOAD(shm->header.active) != 1)
        return 0;
    const int64_t total = LS_LOAD(shm->header.total_frames);
    const int64_t lo = at < 0 ? 0 : at, hi = at + LS_WINDOW > total ? total : at + LS_WINDOW;
    for (unsigned i = 0; i < LS_WINDOW; i++)
        if (at + i < lo || at + i >= hi)
            for (unsigned k = 0; k < 4; k++)
                part[k][i][0] = part[k][i][1] = 0.f;
    if (lo >= hi)
        return 3;
    struct ls_span p[2];
    p[0].slot = p[1].slot = NULL;
    unsigned cut = (unsigned)(hi - lo), n = cut, first = (unsigned)(lo - at);
    if (!ls_find(shm, stride, LS_LOAD(shm->header.generation), lo, hi, p, &cut))
        return 0;
    const unsigned planes = cut < n && p[1].planes < p[0].planes ? p[1].planes : p[0].planes;
    for (unsigned k = 0; k < planes; k++) {
        ls_plane(&p[0], shm->header.channels, k, (unsigned)(lo - p[0].start), cut, part[k] + first);
        if (cut < n)
            ls_plane(&p[1], shm->header.channels, k, 0, n - cut, part[k] + first + cut);
    }
    return LS_LOAD(p[0].slot->seq) == p[0].seq && (cut == n || LS_LOAD(p[1].slot->seq) == p[1].seq) ? planes : 0;
}

/* The parts for song_reader.h: vocals left and right, bass, drums, melody. */
struct ls_from { struct ls_single *s; const struct ls_shm_region *shm; size_t bytes; };
static inline int ls_fetch(void *from, int64_t at, uint32_t n, uint32_t channels, float *const to[])
{
    const struct ls_from *f = (const struct ls_from *)from;
    float part[4][LS_WINDOW][2];
    for (uint32_t done = 0; done < n; done += LS_WINDOW) {
        const uint32_t run = n - done < LS_WINDOW ? n - done : LS_WINDOW;
        const unsigned planes = ls_window(f->shm, f->bytes, at + done, part);
        if (!planes)
            return 0;
        if (at + done + LS_WINDOW > 0 && at + done < (int64_t)LS_LOAD(f->shm->header.total_frames)) /* outside of the track it says nothing */
            f->s->planes = planes;
        for (uint32_t c = 0; c < channels; c++)
            for (uint32_t i = 0; i < run; i++)
                to[c][done + i] = c / 2 < planes ? part[c / 2][i][c & 1] : 0.f;
    }
    return 1;
}

static inline float ls_towards(float v, float to)
{
    return ls_by(v, to, 1.f / LS_RAMP);
}

/* out: Engine's frame at `at` of the track, left and right. shm NULL: the deck has no Live Stems (any more), or they do not count now. */
static inline void ls_single_frame(struct ls_single *s, const struct ls_shm_region *shm, size_t bytes, double at, const float gains[4], float out[2])
{
    int all = 1, there = 0;
    float now[4][2] = {{0.f, 0.f}};
    for (unsigned k = 0; k < 4; k++) {
        if (!ls_finite(gains[k]) || gains[k] < 0.f || gains[k] > 4.f)
            shm = NULL;
        all &= __builtin_fabsf(gains[k] - 1.f) < 1e-6f;
    }
    if ((all || !shm) && s->wet == 0.f)
        return;
    if (s->wet == 0.f) /* so far Engine's mix, with every part in it */
        s->gain[0] = s->gain[1] = s->gain[2] = s->gain[3] = 1.f;
    if (shm != s->bound || (shm && !(s->tick++ & 31) && (LS_LOAD(shm->header.active) != 1 || LS_LOAD(shm->header.generation) != s->generation))) {
        s->bound = shm;
        s->generation = shm ? LS_LOAD(shm->header.generation) : 0;
        s->planes = s->wait = 0;
        if (s->reader)
            sr_forget(s->reader);
    }
    int64_t place = (int64_t)at;
    place -= at < (double)place;
    const float t = (float)(at - (double)place);
    if (shm && s->tables && s->reader) {
        struct ls_from from = {s, shm, bytes};
        there = sr_frame(s->reader, s->tables, at, 8, ls_fetch, &from, &now[0][0]);
        s->from = -LS_WINDOW * 4; /* s->part is not read now */
    } else if (shm) {
        there = s->planes && place > s->from && place + 2 < s->from + LS_WINDOW;
        if (!there && s->wait)
            s->wait--;
        else if (!there) {
            s->from = at < s->was ? place + 3 - LS_WINDOW : place - 1; /* the way the deck goes */
            s->planes = ls_window(shm, bytes, s->from, s->part);
            s->wait = s->planes ? 0 : LS_WINDOW / 2;
            there = s->planes != 0;
        }
    }
    s->was = at;
    if (there && !(s->tables && s->reader)) {
        const unsigned i = (unsigned)(place - s->from);
        for (unsigned k = 0; k < s->planes; k++) {
            const float (*f)[2] = (const float (*)[2])&s->part[k][i];
            for (unsigned c = 0; c < 2; c++)
                now[k][c] = t == 0.f ? f[0][c] : ls_between(f[-1][c], f[0][c], f[1][c], f[2][c], t);
        }
    }
    if (there) {
        for (unsigned k = 0; k < 4; k++)
            s->gain[k] = ls_towards(s->gain[k], gains[k]);
        for (unsigned c = 0; c < 2; c++) {
            float y = 0.f, sum = 0.f;
            for (unsigned k = 0; k < s->planes; k++) {
                y += s->gain[k] * now[k][c];
                sum += now[k][c];
            }
            if (s->planes == 3)
                y += s->gain[3] * (out[c] - sum);
            s->apart[c] = y - out[c];
        }
        all &= s->gain[0] == gains[0] && s->gain[1] == gains[1] && s->gain[2] == gains[2] && s->gain[3] == gains[3];
    }
    s->wet = ls_towards(s->wet, there && !all ? 1.f : 0.f);
    for (unsigned c = 0; c < 2; c++) {
        const float y = out[c] + s->wet * s->apart[c];
        if (ls_finite(y))
            out[c] = y;
        s->edge[c] = out[c];
    }
}

#ifndef LS_DECK_INDEX_PATH
#define LS_DECK_INDEX_PATH "/dev/shm/enginex-live-stems-index"
#endif
#define LS_INDEX_VERSION UINT32_C(1)
#define LS_INDEX_DECKS 4u

/* Shared 4-deck SHM discovery table paired with internal/stems/live_index.go. */
struct ls_deck_index_entry {
    uint32_t seq;
    uint32_t active;
    uint64_t generation;
    uint64_t total_frames;
    uint32_t sample_rate;
    uint32_t channels;
    uint8_t track_hash[16];
    uint32_t magic;
    uint32_t version;
    uint64_t updated_ns;
    char shm_path[256];
};

_Static_assert(sizeof(struct ls_deck_index_entry) == 320, "EXLS deck index entry size");
_Static_assert(_Alignof(struct ls_deck_index_entry) >= 8, "EXLS deck index alignment");
_Static_assert(offsetof(struct ls_deck_index_entry, seq) == 0, "EXLS deck index seq");
_Static_assert(offsetof(struct ls_deck_index_entry, active) == 4, "EXLS deck index active");
_Static_assert(offsetof(struct ls_deck_index_entry, generation) == 8, "EXLS deck index generation");
_Static_assert(offsetof(struct ls_deck_index_entry, total_frames) == 16, "EXLS deck index total_frames");
_Static_assert(offsetof(struct ls_deck_index_entry, sample_rate) == 24, "EXLS deck index sample_rate");
_Static_assert(offsetof(struct ls_deck_index_entry, channels) == 28, "EXLS deck index channels");
_Static_assert(offsetof(struct ls_deck_index_entry, track_hash) == 32, "EXLS deck index track_hash");
_Static_assert(offsetof(struct ls_deck_index_entry, magic) == 48, "EXLS deck index magic");
_Static_assert(offsetof(struct ls_deck_index_entry, version) == 52, "EXLS deck index version");
_Static_assert(offsetof(struct ls_deck_index_entry, updated_ns) == 56, "EXLS deck index updated_ns");
_Static_assert(offsetof(struct ls_deck_index_entry, shm_path) == 64, "EXLS deck index shm_path");

/* Lock-free seqlock snapshot reader over the 4-deck mapped index (non-RT). */
static inline int ls_index_read_entry(const void *index_mem, size_t index_bytes,
                                      int deck_idx,
                                      struct ls_deck_index_entry *out)
{
    if (!index_mem || !out || deck_idx < 0 || deck_idx >= (int)LS_INDEX_DECKS ||
        ((uintptr_t)index_mem & 7u) ||
        index_bytes < (size_t)LS_INDEX_DECKS * sizeof(struct ls_deck_index_entry))
        return 0;

    const struct ls_deck_index_entry *entries =
        (const struct ls_deck_index_entry *)index_mem;
    const struct ls_deck_index_entry *e = &entries[deck_idx];

    for (unsigned attempt = 0; attempt < 8; attempt++) {
        uint32_t s1 = __atomic_load_n(&e->seq, __ATOMIC_ACQUIRE);
        if (!s1 || (s1 & 1u))
            continue;

        struct ls_deck_index_entry tmp;
        tmp.seq = s1;
        tmp.active = LS_LOAD(e->active);
        tmp.generation = LS_LOAD(e->generation);
        tmp.total_frames = LS_LOAD(e->total_frames);
        tmp.sample_rate = LS_LOAD(e->sample_rate);
        tmp.channels = LS_LOAD(e->channels);
        for (size_t i = 0; i < sizeof(tmp.track_hash); i++)
            tmp.track_hash[i] = LS_LOAD(e->track_hash[i]);
        tmp.magic = LS_LOAD(e->magic);
        tmp.version = LS_LOAD(e->version);
        tmp.updated_ns = LS_LOAD(e->updated_ns);
        for (size_t i = 0; i < sizeof(tmp.shm_path); i++)
            tmp.shm_path[i] = (char)LS_LOAD(e->shm_path[i]);

        uint32_t s2 = LS_LOAD(e->seq);
        if (s1 != s2)
            continue;
        if (tmp.magic != LS_MAGIC || tmp.version != LS_INDEX_VERSION)
            return 0;
        tmp.shm_path[sizeof(tmp.shm_path) - 1] = '\0';
        *out = tmp;
        return 1;
    }
    return 0;
}

#undef LS_LOAD
#endif
