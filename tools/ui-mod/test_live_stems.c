/* Standalone #237 mixer tests. No hook, firmware, audio device or worker needed.
 * cc -O2 -Wall -Wextra -Werror -DLS_POISON_RT -pthread tools/ui-mod/test_live_stems.c -lm -o /tmp/test_live_stems
 * Also run with -O1 -g -fsanitize=address,undefined and separately -fsanitize=thread.
 */
#include <assert.h>
#include <math.h>
#include <pthread.h>
#include <sched.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifdef LS_POISON_RT
/* Reject references in the DSP header, even if dead-code elimination would
 * otherwise hide them. The test driver itself may allocate and use threads. */
#define malloc         LS_FORBIDDEN[-1]
#define calloc         LS_FORBIDDEN[-1]
#define realloc        LS_FORBIDDEN[-1]
#define free           LS_FORBIDDEN[-1]
#define pthread_mutex_lock LS_FORBIDDEN[-1]
#define pthread_mutex_trylock LS_FORBIDDEN[-1]
#define pthread_mutex_unlock LS_FORBIDDEN[-1]
#define pthread_cond_wait LS_FORBIDDEN[-1]
#define printf         LS_FORBIDDEN[-1]
#define fprintf        LS_FORBIDDEN[-1]
#define open           LS_FORBIDDEN[-1]
#define close          LS_FORBIDDEN[-1]
#define read           LS_FORBIDDEN[-1]
#define write          LS_FORBIDDEN[-1]
#define recv           LS_FORBIDDEN[-1]
#define send           LS_FORBIDDEN[-1]
#define poll           LS_FORBIDDEN[-1]
#define select         LS_FORBIDDEN[-1]
#define usleep         LS_FORBIDDEN[-1]
#define nanosleep      LS_FORBIDDEN[-1]
#define dlsym          LS_FORBIDDEN[-1]
#endif
#include "live_stems.h"
#undef malloc
#undef calloc
#undef realloc
#undef free
#undef pthread_mutex_lock
#undef pthread_mutex_trylock
#undef pthread_mutex_unlock
#undef pthread_cond_wait
#undef printf
#undef fprintf
#undef open
#undef close
#undef read
#undef write
#undef recv
#undef send
#undef poll
#undef select
#undef usleep
#undef nanosleep
#undef dlsym

enum { N = 512 };
static struct ls_deck_rt_state rt;
static struct ls_shm_region *region;
static float left[N], right[N], out_l[N], out_r[N];
static const float unity[] = {1, 1, 1, 1}, vocal[] = {1, 0, 0, 0};
static size_t bytes, stride;

static struct ls_shm_slot *slot(unsigned i)
{
    return (struct ls_shm_slot *)(region->slots + i * stride);
}

static void prepare(unsigned channels, unsigned capacity, unsigned max_frames)
{
    free(region);
    /* Independent of the header's sizing logic; exact allocation for ASan. */
    stride = (40 + 2 * channels * capacity * max_frames + 7) & ~7u;
    bytes = 64 + 16 * stride;
    region = calloc(1, bytes);
    assert(region);
    region->header = (struct ls_shm_header){
        .magic = LS_MAGIC, .version = 1, .num_slots = 16,
        .max_slot_frames = max_frames, .sample_rate = 44100,
        .channels = channels, .packed_stems = capacity, .generation = 7,
        .active = 1, .total_frames = 5000000
    };
    assert(!memcmp(region, "EXLS", 4));
    static float scratch[LS_MAX_BLOCK][2]; /* the hook takes it for the deck's first region */
    memset(&rt, 0, sizeof rt);
    assert(ls_rt_bind(&rt, region, bytes) && !ls_mix_block(region, &rt, 0, 1, left, right, out_l, out_r, vocal)); /* without it: the mix */
    memset(&rt, 0, sizeof rt);
    rt.scratch = scratch;
    assert(ls_rt_bind(&rt, region, bytes));
    for (unsigned i = 0; i < N; i++) {
        left[i] = .75f;
        right[i] = -.75f;
    }
}

/* As in the Go cache, the atomic word contains two LE int16s; the high
 * half may be next-plane sample 0 on an odd-length mono chunk. */
#define PUT(p, v) __atomic_store_n((p), (v), __ATOMIC_SEQ_CST)
static void publish(unsigned index, int64_t start, unsigned frames,
                    unsigned planes, const int16_t values[4])
{
    struct ls_shm_slot *s = slot(index);
    unsigned channels = region->header.channels;
    uint64_t seq = __atomic_load_n(&s->seq, __ATOMIC_RELAXED);
    PUT(&s->seq, seq + 1);
    PUT(&s->generation, 7);
    PUT(&s->start_frame, start);
    PUT(&s->frame_count, frames);
    PUT(&s->packed_stems, planes);
    PUT(&s->sample_rate, 44100);
    PUT(&s->channels_flags, channels | 1u << 16);
    unsigned span = channels * frames;
    for (unsigned i = 0; i < planes * span; i += 2) {
        uint32_t lo = (uint16_t)values[i / span], hi = 0;
        if (i + 1 < planes * span) {
            int v = values[(i + 1) / span];
            hi = (uint16_t)(channels == 1 ? v : -v);
        }
        PUT(&s->pcm[i / 2], lo | hi << 16);
    }
    PUT(&s->seq, seq + 2);
}

static int mix(int64_t start, unsigned frames, const float gains[4])
{
    return ls_mix_block(region, &rt, start, frames, left, right, out_l, out_r, gains);
}

static void dry(unsigned n)
{
    assert(!memcmp(left, out_l, n * sizeof(float)));
    assert(!memcmp(right, out_r, n * sizeof(float)));
}

static void isolation(unsigned channels, unsigned planes)
{
    static const int16_t values[] = {4096, -8192, 16384, 12288};
    prepare(channels, planes, 511);
    publish(15, 100, 509, planes, values);
    /* Nonconstant PCM in the final frame tests both slot offset and stride. */
    if (channels == 2)
        PUT(&slot(15)->pcm[508], UINT32_C(0x7fff8000));
    left[2] = -0.f;
    right[3] = .1234567f;
    assert(!mix(100, 509, unity));
    dry(509);
    left[2] = .75f;
    right[3] = -.75f;
    rt.fade_frames = 1;
    for (unsigned k = 0; k < 4; k++) {
        float gains[4] = {0};
        gains[k] = 1;
        assert(mix(100, 508, gains));
        float v = values[k] / 32768.f;
        for (unsigned i = 0; i < 508; i++) {
            assert(out_l[i] == v);
            float r = channels == 2 ? -v : v;
            if (channels == 1 && planes == 3 && k == 3)
                r = -.75f - .375f;
            assert(out_r[i] == r);
        }
    }
    assert(mix(608, 1, vocal));
    assert(out_l[0] == (channels == 2 ? -1.f : .125f));
    assert(out_r[0] == (channels == 2 ? 32767.f / 32768 : .125f));
    float weighted[] = {.5f, .25f, .25f, .5f};
    assert(mix(100, 64, weighted));
    assert(out_l[0] == .3125f);
    /* Boost up to +10 dB (~3.1623x, <= 4.0) stays wet; > 4.0 bypasses. */
    float boosted[] = {3.f, 0.f, 0.f, 0.f};
    assert(mix(100, 64, boosted));
    assert(out_l[0] == (values[0] / 32768.f) * 3.f);
    assert(!mix(164, 64, (float[]){4.1f, 1.f, 1.f, 1.f}));
    dry(64);
    assert(!mix(164, 64, (float[]){1, 1, .9999995f, 1}));
    dry(64);
    left[1] = NAN;
    right[0] = INFINITY;
    assert(mix(100, 16, vocal));
    assert(out_l[1] == 0 && out_r[0] == 0);
    assert(!mix(116, 16, unity));
    assert(out_l[1] == 0 && out_r[0] == 0);
}

static void rejection(void)
{
    prepare(2, 4, N);
    publish(15, 0, N, 3, (int16_t[]){4096, 0, 0, 0});
    rt.fade_frames = 1;
    assert(!ls_rt_bind(&rt, region, bytes - 1));
    assert(!mix(0, N, vocal));
    dry(N);
    assert(!ls_rt_bind(&rt, region, 63));
    assert(ls_rt_bind(&rt, region, bytes));
    assert(mix(0, N, vocal));
    assert(!ls_mix_block(NULL, &rt, 0, N, left, right, out_l, out_r, vocal));
    dry(N);
    assert(!mix(-1, N, vocal));
    dry(N);
    assert(!mix(INT64_MAX, N, vocal));
    dry(N);
    assert(!mix(1, N, vocal)); /* final sample absent: no partial render */
    dry(N);
    assert(!mix(0, N, (float[]){1, NAN, 0, 0}));
    dry(N);
#define INVALID(member, bad) do {                                \
        __typeof__(member) saved = (member);                      \
        (member) = (bad);                                         \
        assert(!mix(0, N, vocal));                                \
        dry(N);                                                   \
        (member) = saved;                                         \
    } while (0)
    INVALID(region->header.active, 0);
    INVALID(region->header.magic, 0);
    INVALID(region->header.version, 2);
    INVALID(region->header.num_slots, 17);
    INVALID(region->header.max_slot_frames, UINT32_MAX);
    INVALID(region->header.max_slot_frames, N + 1);
    INVALID(region->header.total_frames, N - 1);
    INVALID(slot(15)->seq, 3);
    INVALID(slot(15)->generation, 6);
    INVALID(slot(15)->sample_rate, 48000);
    INVALID(slot(15)->packed_stems, 5);
    INVALID(slot(15)->channels_flags, 2);
    INVALID(slot(15)->channels_flags, 65537);
    INVALID(slot(15)->start_frame, -1);
    INVALID(slot(15)->frame_count, N + 1);
#undef INVALID
    assert(mix(0, N, vocal));
    PUT(&region->header.generation, 8);
    PUT(&slot(15)->generation, 8);
    assert(!mix(0, N, vocal));
    dry(N);
    assert(ls_mix_block(region, &rt, 0, N, left, right, left, right, vocal));
    assert(left[0] == .125f && right[0] == -.125f);
}

static void block_limits(void)
{
    static float a[LS_MAX_BLOCK + 1], b[LS_MAX_BLOCK + 1];
    prepare(2, 4, LS_MAX_BLOCK);
    publish(15, 0, LS_MAX_BLOCK, 4, (int16_t[]){8192, 0, 0, 0});
    rt.fade_frames = 1;
    assert(ls_mix_block(region, &rt, 0, LS_MAX_BLOCK, a, b, a, b, vocal));
    for (unsigned i = 0; i < LS_MAX_BLOCK; i++)
        assert(a[i] == .25f && b[i] == -.25f);
    /* Over-cap callbacks never index scratch; hard off never tails old audio. */
    a[0] = a[LS_MAX_BLOCK] = -.625f;
    assert(!ls_mix_block(region, &rt, 0, LS_MAX_BLOCK + 1, a, b, a, b, vocal));
    assert(a[0] == -.625f && a[LS_MAX_BLOCK] == -.625f);
    rt.fade_frames = 128;
    assert(mix(0, 256, vocal));
    assert(out_l[255] == .25f);
    PUT(&region->header.active, 0);
    assert(!mix(256, 256, vocal));
    dry(256);
}

static void smooth(int64_t start, unsigned n, const float gains[4],
                   float *last, float max_step, int wet)
{
    assert(mix(start, n, gains) == wet);
    for (unsigned i = 0; i < n; i++) {
        assert(fabsf(out_l[i] - *last) <= max_step);
        assert(out_l[i] == -out_r[i]);
        *last = out_l[i];
    }
}

static void transitions(void)
{
    prepare(2, 4, 1024);
    publish(15, 0, 1024, 3, (int16_t[]){-24576, 0, 0, 0});
    publish(0, 1024, 1024, 4, (int16_t[]){24576, 0, 0, 0});
    float last = .75f;
    smooth(0, 32, unity, &last, 0, 0);
    smooth(32, 32, vocal, &last, .012f, 1);
    assert(last == .375f);
    smooth(64, 96, vocal, &last, .012f, 1);
    assert(last == -.75f);
    smooth(160, 128, unity, &last, .012f, 0);
    assert(last == .75f);
    smooth(288, 128, vocal, &last, .012f, 1);
    assert(last == -.75f);
    smooth(1200, 128, vocal, &last, .012f, 1); /* seek */
    assert(last == .75f);
    smooth(800, 128, vocal, &last, .012f, 1);
    assert(last == -.75f);
    smooth(928, 128, vocal, &last, .012f, 1); /* boundary after 96 samples */
    assert(last == -.375f);
    smooth(1056, 96, vocal, &last, .012f, 1);
    assert(last == .75f);
    /* Reverse a fade before it reaches dry. The next fade must start
     * at the emitted edge, not jump straight back to the mix. */
    smooth(100, 128, vocal, &last, .012f, 1);
    smooth(228, 16, unity, &last, .012f, 0);
    smooth(244, 128, vocal, &last, .012f, 1);
    assert(last == -.75f);
    smooth(1100, 128, vocal, &last, .012f, 1);
    rt.fade_frames = 1000;
    smooth(40, 256, vocal, &last, .006f, 1);
    assert(last == -.75f);
    smooth(3000, 256, vocal, &last, .006f, 0); /* hole */
    assert(last == .75f);
}

/* The pieces are cut out of one sound: over a joint it goes on as it was. The fade there held the last sample for 128 frames, a thump every four seconds
 * beside a muted bass with Key Lock on (#606). A real break is still faded, see above. */
static double tone(unsigned k, int64_t t) { return (k ? 5000 : 12000) * sin(6.283185307179586 * (k ? 3100.0 : 55.0) * (double)t / 44100); }
static void tone_slot(unsigned index, int64_t start, unsigned frames)
{
    publish(index, start, frames, 4, (int16_t[]){0, 0, 0, 0});
    struct ls_shm_slot *s = slot(index);
    for (unsigned k = 0; k < 2; k++)
        for (unsigned i = 0; i < frames; i++) {
            const int v = (int)lrint(tone(k, start + i));
            PUT(&s->pcm[k * frames + i], (uint32_t)(uint16_t)v | (uint32_t)(uint16_t)-v << 16);
        }
}
static float joint_error(int64_t from, int64_t to, unsigned block, const float gains[4])
{
    float most = 0;
    for (int64_t at = from; at < to; at += block) {
        for (unsigned i = 0; i < block; i++) { /* the whole song */
            left[i] = (float)(lrint(tone(0, at + i)) + lrint(tone(1, at + i))) / 32768.f;
            right[i] = -left[i];
        }
        mix(at, block, gains);
        for (unsigned i = 0; i < block; i++) {
            const float want = (gains[0] * (float)lrint(tone(0, at + i)) + gains[1] * (float)lrint(tone(1, at + i))) / 32768.f;
            most = fmaxf(most, fmaxf(fabsf(out_l[i] - want), fabsf(out_r[i] + want)));
        }
    }
    return most;
}
static void joints(void)
{
    static const float low[] = {1, 0, 0, 0}, high[] = {0, 1, 0, 0}, both[] = {1, 1, 0, 0};
    static const float *const sets[] = {low, high, both};
    for (unsigned g = 0; g < 3; g++)
        for (unsigned block = 32; block <= 512; block += 60) { /* the joint falls inside of a block, on its first frames and between two blocks */
            for (unsigned size = 960; size <= 1024; size += 16) {
                prepare(2, 4, 1024);
                for (unsigned k = 0; k < 5; k++)
                    tone_slot((k * 7 + 3) % 16, k * size, size);
                const int64_t in = (256 / block + 1) * block; /* with its own fade */
                joint_error(0, in, block, sets[g]);
                const float off = joint_error(in, (int64_t)(5 * size / block) * block, block, sets[g]);
                assert(off < 1e-6f);
            }
        }
    /* A piece that is written anew with the same sound, and the last part that comes back where nothing else is missing: nothing to hide, either. */
    prepare(2, 4, 1024);
    tone_slot(2, 0, 1024);
    joint_error(0, 256, 64, both);
    tone_slot(2, 0, 1024);
    assert(joint_error(256, 512, 64, both) < 1e-6f);
    assert(joint_error(512, 768, 64, unity) < 1e-6f);
    for (unsigned i = 0; i < N; i++) {
        left[i] = .75f;
        right[i] = -.75f;
    }
}

static int stop_writer;
static unsigned published;
static void *writer(void *unused)
{
    (void)unused;
    unsigned count = 0;
    while (!__atomic_load_n(&stop_writer, __ATOMIC_RELAXED)) {
        int16_t v = 1000 + (count % 15000);
        publish(count & 1u, (count & 1u) * N, N, 3, (int16_t[]){v, -v, 0, 0});
        PUT(&published, ++count);
    }
    return NULL;
}

static void stress(void)
{
    prepare(2, 4, N);
    memset(left, 0, sizeof left);
    memset(right, 0, sizeof right);
    pthread_t thread;
    assert(!pthread_create(&thread, NULL, writer, NULL));
    while (__atomic_load_n(&published, __ATOMIC_ACQUIRE) < 2)
        sched_yield();
    unsigned hits = 0;
    uint32_t rnd = 7;
    for (unsigned i = 0; i < 20000; i++) {
        rnd = rnd * 1664525u + 1013904223u;
        /* Any coherent snapshot has V+B == 0; so does the dry fallback.
         * Neither cancellation nor a fade can hide the first torn sample. */
        hits += mix((rnd >> 8) % (2 * N - 63), 64, (float[]){1, 1, 0, 0});
        for (unsigned j = 0; j < 64; j++)
            assert(out_l[j] == 0 && out_r[j] == 0);
    }
    PUT(&stop_writer, 1);
    assert(!pthread_join(thread, NULL));
    assert(hits && published > 2);
    printf("44.1 kHz stress: 20000 x 64, wet=%u, writes=%u, torn/nonfinite=0\n",
           hits, published);
}

/* ---- a deck without key lock: one output frame at a time, between two frames of the track ---- */
static struct ls_single one;
static int16_t part_value(unsigned k, unsigned c, int64_t t) /* noise; every part and side its own */
{
    uint32_t v = ((uint32_t)t * 2654435761u) ^ ((k * 2 + c + 1) * 40503u * 65537u);
    v = (v ^ (v >> 15)) * 2246822519u;
    return (int16_t)((int32_t)(v ^ (v >> 13)) >> 18); /* a quarter of full level at most */
}
static float part_at(unsigned k, unsigned c, int64_t t)
{
    return t < 0 || t >= region->header.total_frames ? 0.f : part_value(k, c, t) / 32768.f;
}
static void put_slot(unsigned index, int64_t start, unsigned frames, unsigned planes)
{
    struct ls_shm_slot *s = slot(index);
    const unsigned channels = region->header.channels;
    s->seq = 2;
    s->generation = region->header.generation;
    s->start_frame = start;
    s->frame_count = frames;
    s->packed_stems = planes;
    s->sample_rate = 44100;
    s->channels_flags = channels | 1u << 16;
    for (unsigned k = 0; k < planes; k++)
        for (unsigned i = 0; i < frames; i++)
            for (unsigned c = 0; c < channels; c++)
                ((int16_t *)s->pcm)[(k * frames + i) * channels + c] = part_value(k, c, start + i);
}
/* Engine's own frame of one part or, k = 4, of the mix (which is not quite the sum of the parts): its curve, written down once more. */
static double engine_frame(unsigned k, unsigned c, double at)
{
    const int64_t n = (int64_t)floor(at);
    const double t = at - (double)n;
    double v[4];
    for (int i = 0; i < 4; i++) {
        v[i] = 0;
        for (unsigned p = 0; p < 4; p++)
            if (k == p || k == 4)
                v[i] += part_at(p, region->header.channels == 1 ? 0 : c, n - 1 + i);
        if (k == 4)
            v[i] += 1e-3 * ((n + i) % 5);
    }
    const double x = (v[1] + v[3]) / 2 - v[2], y = (v[0] + v[2]) / 2 - v[1];
    if (t == 0)
        return v[1];
    return t * (v[1] + t * t * x + t * ((v[2] - v[1]) - x)) + (1 - t) * (v[0] + y * (t + 1) * (t + 1) + ((v[1] - v[0]) - y) * (t + 1));
}
static void single_at(double at, const float gains[4], float out[2])
{
    out[0] = (float)engine_frame(4, 0, at);
    out[1] = (float)engine_frame(4, 1, at);
    ls_single_frame(&one, region, bytes, at, gains, out);
}
static void single_track(unsigned channels, unsigned planes, int64_t total)
{
    enum { CHUNK = 700 };
    prepare(channels, planes, CHUNK);
    region->header.total_frames = total;
    for (unsigned i = 0; (int64_t)i * CHUNK < total && i < 16; i++)
        put_slot((i * 7 + 3) % 16, (int64_t)i * CHUNK, total - i * CHUNK < CHUNK ? (unsigned)(total - i * CHUNK) : CHUNK, planes);
    memset(&one, 0, sizeof one);
}
static double want_frame(const float gains[4], unsigned planes, unsigned c, double at)
{
    double y = 0, sum = 0;
    for (unsigned k = 0; k < planes; k++) {
        const double v = engine_frame(k, c, at);
        y += gains[k] * v;
        sum += v;
    }
    return planes == 4 ? y : y + gains[3] * (engine_frame(4, c, at) - sum);
}

static void single_frames(void)
{
    static const float sets[][4] = {{0, 1, 1, 1}, {1, 1, 1, 0}, {1, 0, 0, 0}, {0, 0, 0, 1}, {.5f, 1, 1.5f, 0}, {0, 0, 0, 0}};
    static const double speeds[] = {1.0, 1.0884353741, 0.5, 1.7, -1.0, -0.73, 0.013, 24.0};
    float out[2];
    for (unsigned ch = 1; ch <= 2; ch++)
        for (unsigned p = 3; p <= 4; p++)
            for (unsigned v = 0; v < sizeof speeds / sizeof *speeds; v++) {
                single_track(ch, p, 11000);
                double at = speeds[v] < 0 ? 10990.3 : 20.25;
                /* every part on: Engine's frame, bit for bit */
                for (unsigned i = 0; i < 100; i++, at += speeds[v]) {
                    single_at(at, unity, out);
                    assert(out[0] == (float)engine_frame(4, 0, at) && out[1] == (float)engine_frame(4, 1, at));
                }
                for (unsigned g = 0; g < sizeof sets / sizeof *sets; g++) {
                    for (unsigned i = 0; i < 200 + 120; i++, at += speeds[v]) {
                        if (at < 1 || at > 10998)
                            at = speeds[v] < 0 ? 10990.3 : 20.25;
                        single_at(at, sets[g], out);
                        if (i < 200) /* the ramps: 128 frames for a whole part */
                            continue;
                        for (unsigned c = 0; c < 2; c++)
                            assert(fabs(out[c] - want_frame(sets[g], p, c, at)) < 3e-6);
                    }
                }
                /* and back: within the ramp it is Engine's again, and stays so */
                for (unsigned i = 0; i < 400; i++, at += speeds[v]) {
                    if (at < 1 || at > 10998)
                        at = speeds[v] < 0 ? 10990.3 : 20.25;
                    single_at(at, unity, out);
                    if (i >= 2 * LS_RAMP)
                        assert(out[0] == (float)engine_frame(4, 0, at) && out[1] == (float)engine_frame(4, 1, at));
                }
            }
}

/* What the pads do, and what goes wrong on the way, must not click. The parts are steady here, so that every step is one we made. */
static void single_steady(unsigned planes, const int16_t v[4], int64_t frames)
{
    prepare(2, planes, 1024);
    region->header.total_frames = 1024 * 200;
    for (unsigned i = 0; (int64_t)i * 1024 < frames; i++)
        publish(i, (int64_t)i * 1024, 1024, planes, v);
    memset(&one, 0, sizeof one);
}
static float steady_to(double *at, double speed, unsigned n, const struct ls_shm_region *shm, const float gains[4], float *last)
{
    float worst = 0;
    for (unsigned i = 0; i < n; i++, *at += speed) {
        float out[2] = {.75f, -.75f};
        ls_single_frame(&one, shm, bytes, *at, gains, out);
        assert(out[0] == -out[1]);
        worst = fmaxf(worst, fabsf(out[0] - *last));
        *last = out[0];
    }
    return worst;
}
static int near(float x, float want) { return fabsf(x - want) < 1e-6f; }
static void single_transitions(void)
{
    const int16_t v[4] = {8192, 4096, 4096, 8192}; /* .25 .125 .125 .25 = the mix */
    const float no_vocal[4] = {0, 1, 1, 1}, only_bass[4] = {0, 1, 0, 0};
    const float soft = 2.f * .75f / LS_RAMP; /* two ramps at once at most */
    for (unsigned planes = 3; planes <= 4; planes++) {
        double at = 5;
        float last = .75f;
        single_steady(planes, v, 1024 * 8);
        assert(steady_to(&at, 1.1, 50, region, unity, &last) == 0 && last == .75f);
        assert(steady_to(&at, 1.1, 300, region, no_vocal, &last) <= soft && near(last, .5f));
        assert(steady_to(&at, 1.1, 30, region, only_bass, &last) <= soft);     /* another pad, and back before it is there */
        assert(steady_to(&at, 1.1, 30, region, no_vocal, &last) <= soft);
        assert(steady_to(&at, 1.1, 300, region, unity, &last) <= soft && last == .75f && one.wet == 0);
        assert(steady_to(&at, 1.1, 300, region, no_vocal, &last) <= soft && near(last, .5f));
        at = 7000.5;                                                           /* a jump */
        assert(steady_to(&at, 1.1, 300, region, no_vocal, &last) <= soft && near(last, .5f));
        at = 1024 * 8 - 200;                                                   /* on into what is not there yet: the mix, softly */
        assert(steady_to(&at, 1.1, 600, region, no_vocal, &last) <= soft && last == .75f && one.wet == 0);
        for (unsigned i = 8; i < 12; i++) publish(i, i * 1024, 1024, planes, v);
        assert(steady_to(&at, 1.1, 300, region, no_vocal, &last) <= soft && near(last, .5f)); /* it came: the part goes out by itself */
        PUT(&region->header.generation, 8);                                    /* another track in the same memory */
        assert(steady_to(&at, 1.1, 300, region, no_vocal, &last) <= soft && last == .75f);
        PUT(&region->header.generation, 7);
        assert(steady_to(&at, 1.1, 300, region, no_vocal, &last) <= soft && near(last, .5f));
        assert(steady_to(&at, 1.1, 300, NULL, no_vocal, &last) <= soft && last == .75f); /* the deck has none any more */
        assert(steady_to(&at, 1.1, 300, region, no_vocal, &last) <= soft && near(last, .5f));
        PUT(&region->header.active, 0);
        assert(steady_to(&at, 1.1, 300, region, no_vocal, &last) <= soft && last == .75f);
        PUT(&region->header.active, 1);
        steady_to(&at, 1.1, 300, region, no_vocal, &last);
        assert(steady_to(&at, 1.1, 300, region, (float[]){0, NAN, 1, 1}, &last) <= soft && last == .75f);
        steady_to(&at, 0, 300, region, no_vocal, &last); /* a deck that stands, and is given another track */
        assert(near(last, .5f));
        PUT(&region->header.generation, 8);
        assert(steady_to(&at, 0, 300, region, no_vocal, &last) <= soft && last == .75f);
        PUT(&region->header.generation, 7);
        steady_to(&at, 0, 300, region, no_vocal, &last);
        assert(near(last, .5f));
        /* key lock is switched on and off with the part out: it stays out */
        float l[256], r[256], ol[256], or[256];
        for (unsigned i = 0; i < 256; i++) { l[i] = .75f; r[i] = -.75f; }
        assert(ls_rt_bind(&rt, region, bytes));
        rt.fade_frames = 0;
        ls_to_blocks(&one, &rt);
        assert(ls_mix_block(region, &rt, 3000, 256, l, r, ol, or, no_vocal));
        for (unsigned i = 0; i < 256; i++) assert(fabsf(ol[i] - .5f) < 1e-6f);
        ls_to_blocks(&one, &rt); /* the next blocks are nothing special */
        assert(ls_mix_block(region, &rt, 3256, 256, l, r, ol, or, no_vocal) && ol[0] == .5f);
        ls_to_single(&one, &rt, no_vocal);
        at = 3300;
        assert(steady_to(&at, 1.1, 300, region, no_vocal, &last) <= 1e-6f && near(last, .5f) && !rt.mode);
        /* and with every part on nothing is taken over */
        assert(steady_to(&at, 1.1, 300, region, unity, &last) <= soft && one.wet == 0);
        ls_to_blocks(&one, &rt);
        assert(!rt.mode);
    }
    /* before the first and after the last frame of the track, and where a frame's neighbours are outside of it */
    single_track(2, 4, 11000);
    float out[2];
    const float bass[4] = {0, 1, 0, 0};
    for (double at = -40; at < 200; at += .37) single_at(at, bass, out);
    for (double at = -3.6; at < 3; at += .3) { single_at(at, bass, out); assert(fabs(out[0] - want_frame(bass, 4, 0, at)) < 3e-6); }
    for (double at = 10997.3; at < 11004; at += .3) { single_at(at, bass, out); assert(fabs(out[1] - want_frame(bass, 4, 1, at)) < 3e-6); }
    single_at(-1e11, bass, out);
    single_at(1e11, bass, out);
    assert(ls_finite(out[0]) && ls_finite(out[1]));
}
static void single_costs(void) /* the memory is asked once for many frames, also where it is empty */
{
    single_steady(4, (const int16_t[4]){8192, 4096, 4096, 8192}, 4096);
    for (int way = 1; way >= -1; way -= 2) {
        float out[2];
        unsigned windows = 0;
        for (double at = way > 0 ? 100 : 3000; at > 99 && at < 3001; at += way) {
            const int64_t from = one.from;
            out[0] = out[1] = .5f;
            ls_single_frame(&one, region, bytes, at, vocal, out);
            windows += one.from != from;
        }
        assert(windows >= 2900 / LS_WINDOW && windows <= 2900 / (LS_WINDOW - 4) + 2);
    }
}

static void *swapper(void *unused) /* chunks come and go; a frame is one version of a chunk or Engine's, never half of each */
{
    (void)unused;
    unsigned n = 0;
    while (!__atomic_load_n(&stop_writer, __ATOMIC_RELAXED)) {
        const int16_t v = (int16_t)(1000 + n % 15000);
        publish(n & 1u, (n & 1u) * N, N, 4, (const int16_t[4]){v, (int16_t)-v, 0, 0});
        PUT(&published, ++n);
    }
    return NULL;
}
static void single_stress(void)
{
    prepare(2, 4, N);
    memset(&one, 0, sizeof one);
    stop_writer = 0;
    published = 0;
    pthread_t thread;
    assert(!pthread_create(&thread, NULL, swapper, NULL));
    while (__atomic_load_n(&published, __ATOMIC_ACQUIRE) < 2)
        sched_yield();
    double at = 3;
    for (unsigned i = 0; i < 1500000; i++) {
        float out[2] = {0, 0};
        ls_single_frame(&one, region, bytes, at, (const float[4]){1, 1, 0, 0}, out);
        assert(out[0] == 0 && out[1] == 0);
        at = at > 2 * N - 5 ? 3 : at + 1.37;
    }
    PUT(&stop_writer, 1);
    assert(!pthread_join(thread, NULL));
}

static void index_reader(void)
{
    struct ls_deck_index_entry entries[LS_INDEX_DECKS];
    struct ls_deck_index_entry out;
    memset(entries, 0, sizeof entries);
    assert(!ls_index_read_entry(NULL, sizeof entries, 0, &out));
    assert(!ls_index_read_entry(entries, sizeof entries - 1, 0, &out));
    assert(!ls_index_read_entry(entries, sizeof entries, -1, &out));
    assert(!ls_index_read_entry(entries, sizeof entries, 4, &out));
    assert(!ls_index_read_entry(entries, sizeof entries, 1, &out)); /* seq == 0 */

    /* Odd seqlock must reject. */
    entries[1] = (struct ls_deck_index_entry){
        .seq = 3, .active = 1, .generation = 9, .total_frames = 441000,
        .sample_rate = 48000, .channels = 2, .magic = LS_MAGIC,
        .version = LS_INDEX_VERSION, .shm_path = "/dev/shm/d2.shm",
    };
    assert(!ls_index_read_entry(entries, sizeof entries, 1, &out));

    /* Even seq with invalid magic/version rejects. */
    entries[1].seq = 4;
    entries[1].magic = 0;
    assert(!ls_index_read_entry(entries, sizeof entries, 1, &out));
    entries[1].magic = LS_MAGIC;
    entries[1].version = 2;
    assert(!ls_index_read_entry(entries, sizeof entries, 1, &out));

    /* Missing NUL byte is forcibly clamped at [255]. */
    entries[1].version = LS_INDEX_VERSION;
    memset(entries[1].shm_path, 'x', sizeof entries[1].shm_path);
    assert(ls_index_read_entry(entries, sizeof entries, 1, &out));
    assert(out.active == 1 && out.generation == 9 && out.sample_rate == 48000);
    assert(out.shm_path[sizeof(out.shm_path) - 1] == '\0');
}

/* #606 No. 69: the pads of a deck with Key Lock, block by block. Two tones make the mix, the first part and the second, so what is heard is known for
 * every sample: once the first part that goes out has been faded in from the mix, each part's level moves by 1/128 a sample from where it is to what the
 * pads ask for. The second pad used to change the level from one sample to the next (the fade looked at the piece, not at the pads), and the last part
 * that came back was faded in from one held sample. A pad inside the first fade: pads_again(). */
static void tone_pieces(void)
{
    prepare(2, 4, 1024);
    for (unsigned k = 0; k < 8; k++)
        tone_slot(k, k * 1024, 1024);
}
static float tone_part(unsigned k, int64_t t) { return (float)lrint(tone(k, t)) / 32768.f; }
static void tone_mix(int64_t at, unsigned n)
{
    for (unsigned i = 0; i < n; i++) {
        left[i] = tone_part(0, at + i) + tone_part(1, at + i);
        right[i] = -left[i];
    }
}
static void pads(void)
{
    static const float steps[][4] = {{1, 1, 1, 1}, {0, 1, 1, 1}, {0, 0, 1, 1}, {1, 0, 1, 1}, {1, 1, 1, 1}, {1, 0, 1, 1}, {0, 1, 1, 1}, {1, 1, 1, 1}};
    static const unsigned blocks[] = {64, 225, 256, 401};
    for (unsigned b = 0; b < sizeof blocks / sizeof *blocks; b++)
        for (unsigned hold = 1; hold <= 3; hold += 2) { /* one block of 64 is half a fade: the next pad comes in the middle of it */
            tone_pieces();
            float level[2] = {1, 1};
            int64_t at = 100;
            for (unsigned step = 0; step < sizeof steps / sizeof *steps; step++)
                /* waited out: the first fade from the mix, 128 samples, and with every pad back the mix taking over again, another 128 after the levels */
                for (unsigned h = 0, n = step <= 1 || (steps[step][0] == 1 && steps[step][1] == 1) || (steps[step - 1][0] == 1 && steps[step - 1][1] == 1)
                                        ? 256 / blocks[b] + 1 : hold; h < n; h++, at += blocks[b]) {
                    tone_mix(at, blocks[b]);
                    mix(at, blocks[b], steps[step]);
                    for (unsigned i = 0; i < blocks[b]; i++) {
                        for (unsigned k = 0; k < 2; k++)
                            level[k] = ls_towards(level[k], steps[step][k]);
                        const float want = level[0] * tone_part(0, at + i) + level[1] * tone_part(1, at + i);
                        assert(fabsf(out_l[i] - want) < 1e-5f && fabsf(out_r[i] + want) < 1e-5f);
                    }
                }
        }
}
/* A piece that is not in memory: the mix goes on, and what the parts differed from it by is held and faded away. It used to be the last sample that
 * was held, so the song stood still for 128 samples. The piece that comes back after that is faded in from the mix. */
static void holes(void)
{
    static const float low_out[4] = {0, 1, 1, 1};
    tone_pieces();
    int64_t at = 8 * 1024 - 512;
    for (unsigned n = 0; n < 2; n++, at += 256) {
        tone_mix(at, 256);
        assert(mix(at, 256, low_out));
    }
    const float apart = -tone_part(0, at - 1);
    assert(fabsf(apart) > .1f);
    tone_mix(at, 256);
    assert(!mix(at, 256, low_out));
    for (unsigned i = 0; i < 256; i++) {
        const float want = left[i] + (i < 128 ? apart * (1.f - (i + 1) / 128.f) : 0);
        assert(fabsf(out_l[i] - want) < 1e-5f && fabsf(out_r[i] + want) < 1e-5f);
    }
    at += 256;
    tone_slot(8, 8 * 1024, 1024);
    tone_mix(at, 256);
    assert(mix(at, 256, low_out));
    for (unsigned i = 0; i < 256; i++) {
        const float w = i < 128 ? (i + 1) / 128.f : 1.f, want = left[i] - w * tone_part(0, at + i);
        assert(fabsf(out_l[i] - want) < 1e-5f);
    }
}
/* A second pad inside the first fade from the mix, and a pad again while the mix is still taking over from the parts, which add up to a little less
 * than the mix here: no step, at any point. */
static void pads_again(void)
{
    static const float low_out[4] = {0, 1, 1, 1}, two_out[4] = {0, 0, 1, 1};
    const int16_t v[4] = {8192, 4096, 4096, 4096}; /* .25 .125 .125 .125: an eighth short of the mix */
    for (unsigned gap = 100; gap <= 260; gap += 16) {
        single_steady(4, v, 1024 * 8);
        assert(ls_rt_bind(&rt, region, bytes));
        rt.fade_frames = 0;
        for (unsigned i = 0; i < N; i++) {
            left[i] = .75f;
            right[i] = -.75f;
        }
        float last = .75f;
        int64_t at = 100;
        const struct { const float *gains; unsigned n; } runs[] = {{unity, 64}, {low_out, gap - 80}, {two_out, 200}, {low_out, 300}, {unity, gap},
                                                                   {low_out, 300}, {unity, 400}};
        for (unsigned r = 0; r < sizeof runs / sizeof *runs; r++, at += runs[r - 1].n) {
            mix(at, runs[r].n, runs[r].gains);
            for (unsigned i = 0; i < runs[r].n; i++) {
                assert(fabsf(out_l[i] - last) <= .625f / 128);
                last = out_l[i];
            }
        }
        assert(last == .75f);
    }
}
/* Key Lock switched while a part is on its way out or back: the other way of reading goes on from the same levels. */
static void pads_handed_over(void)
{
    static const float low_out[4] = {0, 1, 1, 1};
    const int16_t v[4] = {8192, 4096, 4096, 8192}; /* .25 .125 .125 .25 = the mix */
    single_steady(4, v, 1024 * 8);
    assert(ls_rt_bind(&rt, region, bytes));
    rt.fade_frames = 0;
    for (unsigned i = 0; i < 256; i++) {
        left[i] = .75f;
        right[i] = -.75f;
    }
    ls_to_blocks(&one, &rt);
    mix(3000, 256, unity);
    mix(3256, 64, low_out); /* half way out */
    float last = out_l[63];
    assert(fabsf(last - (.75f - .25f * .5f)) < 1e-6f);
    double at = 3320;
    ls_to_single(&one, &rt, low_out);
    float out[2] = {.75f, -.75f};
    ls_single_frame(&one, region, bytes, at, low_out, out);
    assert(fabsf(out[0] - last) <= .25f / 64); /* not to the end of the fade at once */
    last = out[0];
    at += 1;
    assert(steady_to(&at, 1.1, 300, region, low_out, &last) <= .25f / 64 && near(last, .5f));
    /* and the other way: the part comes back, half way Key Lock goes on */
    assert(steady_to(&at, 1.1, 64, region, unity, &last) <= .25f / 64);
    assert(last > .55f && last < .7f);
    const float from = last;
    ls_to_blocks(&one, &rt);
    mix(4000, 256, unity);
    assert(fabsf(out_l[0] - from) <= .25f / 64);
    for (unsigned i = 1; i < 256; i++)
        assert(fabsf(out_l[i] - out_l[i - 1]) <= .25f / 64);
    assert(out_l[255] == .75f);
}

int main(void)
{
    for (unsigned ch = 1; ch <= 2; ch++)
        for (unsigned p = 3; p <= 4; p++)
            isolation(ch, p);
    puts("PASS exact unity, V/B/D/M solos, gain weights and finite guards (mono/stereo x 3/4)");
    rejection();
    block_limits();
    puts("PASS map bounds, invalid/stale/odd/partial fallback, in-place");
    transitions();
    puts("PASS linear fades: mix, stems, seek, split slots, reversal, missing coverage, clamp");
    joints();
    puts("PASS joints: the sound goes on from one piece to the next");
    pads();
    puts("PASS pads: every part moves by 1/128 a sample, a second and a third pad too, at any block size");
    holes();
    puts("PASS a piece that is missing: the mix goes on, and what the parts differed by fades");
    stress();
    puts("PASS concurrent writer / rapid seek");
    single_frames();
    puts("PASS without key lock: Engine's frame untouched with every part on; parts out at any speed and backwards, on Engine's own curve");
    single_transitions();
    pads_again();
    pads_handed_over();
    puts("PASS a pad again while the mix takes over, and Key Lock switched in the middle of a glide");
    single_costs();
    single_stress();
    puts("PASS without key lock: soft in and out, jumps, missing and replaced memory, key lock switched, ends of the track");
    index_reader();
    puts("PASS EXLS deck index seqlock validation");
    free(region);
    return 0;
}
