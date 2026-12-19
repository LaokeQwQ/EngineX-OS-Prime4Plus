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
    memset(&rt, 0, sizeof rt);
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
    stress();
    puts("PASS concurrent writer / rapid seek");
    index_reader();
    puts("PASS EXLS deck index seqlock validation");
    free(region);
    return 0;
}
