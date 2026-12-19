#ifndef ENGINEX_LIVE_STEMS_H
#define ENGINEX_LIVE_STEMS_H

/* EXLS v1, paired with internal/stems/live_shm.go. No callback hook here.
 * Bind a resident, read-only mapping on a worker BEFORE handing it to the
 * audio thread. Keep the mapping and state alive until that reader retires.
 * Never resize/truncate/reuse an attached file for a new track.
 */
#include <stddef.h>
#include <stdint.h>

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

/* One zero-initialized instance per deck and single audio reader. Pre-touch
 * the scratch and mapping outside RT; never put this on the callback stack. */
struct ls_deck_rt_state {
    uint32_t fade_frames; /* 0 => 128, range 1..256 */
    const struct ls_shm_region *bound;
    size_t bytes;
    uint64_t generation, seq;
    int64_t next_frame;
    unsigned mode; /* 0 = original mix; otherwise slot index + 1 */
    unsigned remaining, fade_len, from_mix;
    float edge[2], source[2];
    float scratch[LS_MAX_BLOCK][2]; /* do not commit before validation */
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

/* Read each stereo pair once. Mono uses tight (possibly odd) plane lengths.
 * The checked span and immutable capacity bound all reads even if evicted. */
static inline void ls_stage(const struct ls_span *p, unsigned channels,
                            unsigned offset, unsigned n, const float gains[4],
                            const float *l, const float *r, float (*dst)[2])
{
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
        for (unsigned c = 0; c < 2; c++)
            dst[i][c] = gains[0] * v[0][c] + gains[1] * v[1][c] +
                        gains[2] * v[2][c] + gains[3] * v[3][c];
    }
}

static inline void ls_transition(struct ls_deck_rt_state *rt,
                                const struct ls_span *p, int seek)
{
    unsigned mode = p ? p->mode : 0;
    if (rt->mode == mode && (!mode || (!seek && rt->seq == p->seq)))
        return;
    unsigned n = rt->fade_frames ? rt->fade_frames : 128;
    int dry = !rt->mode && !rt->remaining;
    rt->fade_len = rt->remaining = n < 256 ? n : 256;
    /* Fade in from the actual mix. For a seek, slot switch or fade out,
     * keep only the last emitted edge, never old separated sample buffers. */
    rt->from_mix = dry && (!seek || rt->next_frame < 0);
    if (!rt->from_mix) {
        rt->source[0] = rt->edge[0];
        rt->source[1] = rt->edge[1];
    }
    rt->mode = mode;
    rt->seq = p ? p->seq : 0;
}

/* Like dsp_smooth.h, do not allow finite-math assumptions to erase guards. */
static inline int ls_finite(float x)
{
    union { float f; uint32_t bits; } u = {x};
    return (u.bits & UINT32_C(0x7f800000)) != UINT32_C(0x7f800000);
}

static inline float ls_sample(float input, float target, float source, float t)
{
    if (!ls_finite(input))
        return 0;
    float y = t == 1.f ? target : (1.f - t) * source + t * target;
    return ls_finite(y) ? y : 0;
}

/* 1: validated separated block, 0: original mix (possibly fading back).
 * in-place L/R supported. Call with stable audio-thread-local gain snapshot.
 * Hard off/unbound or changed generation invalidates all old audio at once;
 * ordinary coverage loss, slot changes, seeks and unity use bounded fades. */
static inline int ls_mix_block(const struct ls_shm_region *shm,
                               struct ls_deck_rt_state *rt,
                               int64_t start_frame, uint32_t frames,
                               const float *in_l, const float *in_r,
                               float *out_l, float *out_r,
                               const float stem_gains[4])
{
    if (!frames || !in_l || !in_r || !out_l || !out_r)
        return 0;
    if (!rt || !shm || shm != rt->bound || !stem_gains ||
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
    struct ls_span p[2];
    p[0].slot = p[1].slot = NULL;
    unsigned cut = frames;
    int64_t end = start_frame + frames;
    int wet = !unity && ls_find(shm, stride, gen, start_frame, end, p, &cut);
    if (wet) {
        ls_stage(&p[0], shm->header.channels, (unsigned)(start_frame - p[0].start),
                 cut, stem_gains, in_l, in_r, rt->scratch);
        if (cut < frames)
            ls_stage(&p[1], shm->header.channels, 0, frames - cut, stem_gains,
                     in_l + cut, in_r + cut, rt->scratch + cut);
        if (LS_LOAD(p[0].slot->seq) != p[0].seq ||
            (cut < frames && LS_LOAD(p[1].slot->seq) != p[1].seq))
            goto bypass;
    }
    if (LS_LOAD(shm->header.active) != 1 || LS_LOAD(shm->header.generation) != gen)
        goto bypass;

    ls_transition(rt, wet ? p : NULL, start_frame != rt->next_frame);
    for (unsigned i = 0; i < frames; i++) {
        if (i == cut)
            ls_transition(rt, p + 1, 0);
        float t = 1.f;
        if (rt->remaining)
            t -= (float)--rt->remaining / rt->fade_len;
        float l = in_l[i], r = in_r[i];
        float sl = rt->from_mix ? l : rt->source[0];
        float sr = rt->from_mix ? r : rt->source[1];
        out_l[i] = rt->edge[0] = ls_sample(l, wet ? rt->scratch[i][0] : l, sl, t);
        out_r[i] = rt->edge[1] = ls_sample(r, wet ? rt->scratch[i][1] : r, sr, t);
    }
    rt->next_frame = end;
    return wet;

bypass:
    if (rt) {
        rt->mode = rt->remaining = 0;
        rt->next_frame = -1;
    }
    for (unsigned i = 0; i < frames; i++) {
        float l = in_l[i], r = in_r[i];
        out_l[i] = ls_finite(l) ? l : 0;
        out_r[i] = ls_finite(r) ? r : 0;
    }
    return 0;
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
