/* #237: host-side budget for our DSP helpers, NOT Engine or deck certification.
 * gcc -std=c11 -O2 -Wall -Wextra -Werror -pthread tools/ui-mod/test_rt_budget.c -lm -o rt-budget
 * ./rt-budget stem-roll runs only the PRIME 4+ source-domain cases.
 * Also run test_dsp_smooth.c with ASan/UBSan and TSan. This harness has no worker
 * concurrency; its timings include cold/reset blocks and must not be averaged.
 * A block's time is the least it took in PASSES identical passes: a shared build host
 * preempts a 0.07 ms block for 2 ms now and then, while a clear or a wait in the code
 * costs the same in every pass. So the least only filters the host out. It cannot hide
 * a lock, an allocation or a blocking call that happens to be quick once: those are
 * banned outright, here by the poison list and in the hook by test_rt_callback.c.
 * Vendor DSP, hook dispatch/routing, loader locks, faults and the tap consumer
 * need separate native/deck checks. No scheduler policy is changed here. */
#define _POSIX_C_SOURCE 200809L
#include <assert.h>
#include <math.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static uint64_t now_ns(void)
{
    struct timespec t;
    assert(clock_gettime(CLOCK_MONOTONIC, &t) == 0);
    return (uint64_t)t.tv_sec * 1000000000u + (uint64_t)t.tv_nsec;
}

static void report(const char *path, unsigned frames, unsigned ms,
                   uint64_t budget, uint64_t maximum, unsigned misses)
{
    printf("%s frames=%u ms=%u budget_ns=%llu max_ns=%llu misses=%u\n",
           path, frames, ms, (unsigned long long)budget,
           (unsigned long long)maximum, misses);
}

/* live_tap.h also defines the non-RT FIFO worker. Audit it separately; only
 * sc_tap_push is exercised below. The pure DSP headers get a compile-time ban
 * on common allocation, locking, I/O and waiting APIs, including unused paths.
 * This is a source check, not interposition on libc or vendor callees. */
#include "live_tap.h"
#include "tap4.h"
/* Control has a non-RT settings path; no device mapping in this fixture. */
#define SC_ROLL_SYNTHETIC_ONLY
#include "stem_roll_control.h"
#undef SC_ROLL_SYNTHETIC_ONLY
#pragma GCC poison malloc calloc realloc free aligned_alloc posix_memalign
#pragma GCC poison pthread_mutex_lock pthread_mutex_trylock pthread_rwlock_rdlock pthread_rwlock_wrlock
#pragma GCC poison pthread_cond_wait pthread_cond_timedwait pthread_join sem_wait sem_timedwait
#pragma GCC poison open openat fopen read write close fprintf printf syscall ioctl
#pragma GCC poison mmap munmap poll select sleep usleep nanosleep clock_nanosleep clock_gettime
#include "dsp_smooth.h"
#include "master_limiter.h"
#include "output_eq.h"
#include "mic_fx.h"
#include "mic_echo_beat.h"
#include "stem_fx.h"
#include "stem_roll.h"
#include "auto_mix.h"
#include "phono_output.h"
#include "jog_nudge.h"
#include "src_mode.h"
#include "song_reader.h"
#include "song_guard.h"
#include "keylock_curve.h"
#include "dvs_rt.h"
#include "mixer_inputs.h"
#include "mod_sound.h"
#include "pioneer_fx.h"
#include "color_fx_route.h" /* cfx_type_style: once per channel-knob block in hook_cfx_process */

/* Match the hook's maxima for master output and selector effects. Large buffers and
 * delay state live in BSS, never in an audio-thread stack frame. */
enum { PAIRS = 4, MAX_FRAMES = 8192, BLOCKS = 128, PASSES = 3 };
static float samples[PAIRS][2][MAX_FRAMES], dry[2][MAX_FRAMES];
static struct sc_gain gain[PAIRS];
static struct sc_lim limiter[PAIRS];
static struct sc_pfx_instance selector;
static struct dvs_rt_ring dvs_budget_ring;
static uint32_t dvs_budget_buf[MAX_FRAMES * 8];
static struct sc_tap tap;
static struct sc_tap4_shm tap4;
static int32_t capture_samples[MAX_FRAMES * 2];
static struct sc_phono_state phono_st;
static int32_t phono_in[MAX_FRAMES * 4], phono_out[MAX_FRAMES * 4];
static unsigned char gate[0x300];
static char common;
static volatile float observed;

/* Engine locks all its memory (mlockall): on a deck the hook's 40 MB of BSS is
 * resident before the first callback, so an audio block never takes a first-touch
 * page fault on this state. Untouched here, the first master effect change did:
 * 0.2 ms a pair to clear 488 KB of new pages, against 0.03 ms once they exist. */
static void resident(void *state, size_t size)
{
    volatile unsigned char *bytes = state;
    for (size_t i = 0; i < size; i += 4096) bytes[i] = 0;
}

static void guards(unsigned frames)
{
    float *in[] = {dry[0], dry[1]};
    float *out[] = {samples[0][0], samples[0][1]};
    sc_dsp_fx_mark_transition(&common, SC_DSP_FX_TRANSITION_CHANGE);
    sc_dsp_sampler_mark_event(&common, SC_DSP_SAMPLER_PLAY);
    sc_dsp_autogate_pre_process(gate, frames);
    float energy = sc_dsp_block_energy(in, frames);
    sc_dsp_sweep_fx_post_process(&common, out, frames);
    sc_dsp_makeup_apply(&common, out, frames, energy);
    struct sc_dsp_chain *chain = sc_dsp_chain_enter(&common);
    sc_dsp_fx_common_post_process(chain, in, out, frames, frames);
    sc_dsp_chain_exit(chain);
}

static void master_block(unsigned frames)
{
    for (unsigned p = 0; p < PAIRS; ++p) {
        float *l = samples[p][0], *r = samples[p][1];
        sc_gain_planar(&gain[p], l, r, frames);
        sc_lim_planar(&limiter[p], l, r, frames);
    }
    sc_tap_push(&tap, samples[0][0], samples[0][1], frames);
    float *t4_out[4] = {samples[0][0], samples[0][1], samples[1][0], samples[1][1]};
    sc_tap4_push(&tap4, 4, t4_out, frames);
    /* Exercise the same interleaved capture conversion used by the ALSA hook,
     * including source-rate publication for a capture/master handoff. */
    if (sc_tap_capture_has_signal(capture_samples, frames, 8u, SC_PHONO_FMT_S32_LE))
        sc_tap_push_capture_rate(&tap, capture_samples, frames, 8u, SC_PHONO_FMT_S32_LE, 48000u);
    observed = (float)sc_jog_nudge_speed(180.0, 1.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_150) +
               (float)sc_jog_nudge_motor_off_speed(1.10, SC_JOG_CURVE_CDJ, SC_JOG_MAX_150) +
               (float)sc_src_float_to_s32(sc_src_hermitian_clipped(0.1f, 0.2f, 0.3f, 0.4f, 0.5f)) * 1e-9f;
}

static unsigned stems_stand_in(void *from, int64_t at, uint32_t n, float *const to[2 * SC_SFX_PARTS])
{
    (void)from;
    for (unsigned c = 0; c < 2 * SC_SFX_PARTS; ++c)
        for (uint32_t i = 0; to[c] && i < n; ++i) to[c][i] = dry[c & 1][((uint32_t)at + i) % MAX_FRAMES];
    return 15;
}

/* #464: what a block costs with four decks without key lock, by the long filter, each with its Stems (eight channels) as well. */
static int song_stand_in(void *from, int64_t at, uint32_t n, uint32_t channels, float *const to[])
{
    (void)from;
    for (uint32_t c = 0; c < channels; ++c)
        for (uint32_t i = 0; i < n; ++i) to[c][i] = dry[c & 1][((uint32_t)at + i) % MAX_FRAMES];
    return 1;
}
static unsigned song_blocks(void)
{
    static struct sr_reader songs[4][2];
    static _Alignas(16) unsigned char room[1 << 20];
    struct sr_tables *t = (struct sr_tables *)room;
    static const double speeds[] = {0.92, 1.06, 2.2, 7.5};
    unsigned missed = 0;
    assert(sr_tables_bytes(64) <= sizeof room);
    sr_tables_make(t, 64);
    resident(songs, sizeof songs);
    for (unsigned i = 0; i < MAX_FRAMES; ++i) dry[0][i] = dry[1][i] = 0.1f * sinf((float)i * 0.065f);
    for (unsigned s = 0; s < 4; ++s) {
        const unsigned frames = s & 1 ? 512 : 225;
        const uint64_t budget = (uint64_t)frames * 1000000000u / 96000u;
        uint64_t best[BLOCKS], maximum = 0;
        unsigned misses = 0;
        for (unsigned block = 0; block < BLOCKS; ++block) best[block] = UINT64_MAX;
        for (unsigned pass = 0; pass < PASSES; ++pass)
            for (unsigned block = 0; block < BLOCKS; ++block) {
                uint64_t start = now_ns();
                for (unsigned d = 0; d < 4; ++d)
                    for (unsigned i = 0; i < frames; ++i) {
                        float two[2], eight[8];
                        const double at = 10000 + d * 100000 + (block * (double)frames + i) * speeds[s];
                        const int ok = sr_frame(&songs[d][0], t, at, 2, song_stand_in, NULL, two) & sr_frame(&songs[d][1], t, at, 8, song_stand_in, NULL, eight);
                        observed = ok ? two[0] + eight[7] : 0.0f;
                    }
                uint64_t elapsed = now_ns() - start;
                if (elapsed < best[block]) best[block] = elapsed;
            }
        for (unsigned block = 0; block < BLOCKS; ++block) {
            if (best[block] > maximum) maximum = best[block];
            misses += best[block] > budget;
        }
        report("songs-4-decks-stems", frames, (unsigned)(speeds[s] * 100), budget, maximum, misses);
        missed += misses;
    }
    return missed;
}

/* #547: the numbers of the official microphone echo, with another part of a beat, another tempo and back to the official speed in turn, so that every
 * block writes them. A thousandth of the block is all they may take. */
static unsigned mic_echo_blocks(void)
{
    static const float parts[] = {0.25f, 0.5f, 0.75f, 1.0f, 0.0f};
    static struct sc_meb_ring ring = {192100};
    static struct sc_meb_delay delay = {.ring = &ring, .rate = 44100.0f, .bpm = 120.0f, .beats = 1.0f};
    const uint64_t budget = (uint64_t)225 * 1000000u / 96000u;
    uint64_t least = UINT64_MAX;
    for (unsigned pass = 0; pass < 64u; ++pass) {
        uint64_t start = now_ns();
        for (unsigned block = 0; block < BLOCKS; ++block) {
            sc_meb_block(&delay, parts[block % 5u], 90.0f + (float)(block % 84u), 2.0f);
            observed = (float)delay.want;
        }
        uint64_t elapsed = (now_ns() - start) / BLOCKS;
        if (elapsed < least) least = elapsed;
    }
    assert(delay.want > 0 && (uint64_t)delay.want < ring.room);
    report("mic-echo-beat", 225, 0, budget, least, least > budget);
    return least > budget;
}

/* #493 / #589: the Mic FX on one microphone, at full amount, on the block a Mixstream's mixer has (512 frames at 44.1 kHz, measured in its Engine).
 * The Mixstream Pro has the PRIME 4's processor, which does about a tenth of a build host's work: a hundredth of the block is all it may take here. */
static unsigned mic_fx_blocks(void)
{
    enum { FRAMES = 512, RATE = 44100 };
    static float in[2][FRAMES], out[2][FRAMES];
    static struct sc_mfx effect;
    static float memory[SC_MFX_ECHO_SECONDS * SC_MFX_MAX_RATE + 1]; /* what the settings thread gets for one microphone */
    assert(sizeof memory == sc_mfx_bytes());
    resident(memory, sizeof memory);
    effect.mem = memory;
    for (unsigned i = 0; i < FRAMES; i++) in[0][i] = in[1][i] = 0.3f * sinf((float)i * 0.11f);
    const uint64_t budget = (uint64_t)FRAMES * 1000000000u / RATE / 100u;
    unsigned missed = 0;
    size_t clear = 0;
    for (int type = SC_MFX_REVERB; type <= SC_MFX_ECHO; type++) {
        const struct sc_mfx_params p = {type, 1.0f, 0.5f};
        for (unsigned block = 0; block < 4096u && !(effect.type == type && !clear); ++block) /* the other effect ends, its memory is cleared */
            (void)sc_mfx_block(&effect, &p, in[0], in[1], out[0], out[1], FRAMES, RATE, &clear);
        uint64_t least = UINT64_MAX;
        for (unsigned pass = 0; pass < 64u; ++pass) {
            uint64_t start = now_ns();
            for (unsigned block = 0; block < BLOCKS; ++block) assert(sc_mfx_block(&effect, &p, in[0], in[1], out[0], out[1], FRAMES, RATE, &clear));
            uint64_t elapsed = (now_ns() - start) / BLOCKS;
            if (elapsed < least) least = elapsed;
            observed = out[0][FRAMES - 1] + out[1][7];
        }
        report(type == SC_MFX_REVERB ? "mic-fx-reverb" : "mic-fx-echo", FRAMES, 0, budget, least, least > budget);
        missed += least > budget;
    }
    return missed;
}

/* #578, Auto Mix Style "EQ" on all four decks at once, three shelf steps for every two channels: two decks read in pieces and two frame by frame.
 * A thirty-second of a block of 225 frames at 96 kHz is all it may take here (measured: a fiftieth on 32 bits). The slowest unit needs about four
 * times as long, and reads its decks at 44.1 kHz; a transition has two of them on their way, not four. */
static unsigned auto_mix_eq_blocks(uint32_t channels, const char *name, unsigned share)
{
    static struct sc_am_deck decks[SC_AM_DECKS];
    static struct sc_am_feed feed;
    static float more[SC_AM_CHANNELS][225];
    enum { FRAMES = 225 };
    const uint64_t budget = (uint64_t)FRAMES * 1000000000u / 96000u / share;
    uint64_t least = UINT64_MAX, now = 1000000000u;
    for (unsigned pass = 0; pass < 64u; ++pass) {
        for (unsigned d = 0; d < SC_AM_DECKS; ++d) {
            feed.want[d] = (struct sc_am_want){.seq = 2, .serial = pass + 1, .kind = SC_AM_IN + d % 2, .ms = 700, .keep_ms = 500, .posted_ns = now};
            feed.eq[d] = (struct sc_am_eq_want){.serial = pass + 1, .rate = 44100, .swap = BLOCKS * FRAMES / 2};
        }
        uint64_t start = now_ns();
        for (unsigned block = 0; block < BLOCKS; ++block, now += 4687500u) {
            sc_am_block(decks, &feed, now, 0);
            for (unsigned d = 0; d < 4; ++d) {
                float *ch[SC_AM_CHANNELS];
                for (uint32_t c = 0; c < SC_AM_CHANNELS; ++c) ch[c] = c < 2 ? samples[d][c] : more[c];
                if (d < 2)
                    sc_am_planar_at(&decks[d], ch, channels, FRAMES, (double)block * FRAMES);
                else
                    for (unsigned i = 0; i < FRAMES; ++i) sc_am_frame_at(&decks[d], &samples[d][0][2 * i], 2, (double)block * FRAMES + i);
            }
        }
        uint64_t elapsed = (now_ns() - start) / BLOCKS;
        if (elapsed < least) least = elapsed;
        observed = samples[0][0][7] + samples[3][0][7];
    }
    assert(feed.told[3].serial == 64 && decks[0].engaged && decks[3].engaged);
    report(name, FRAMES, 0, budget, least, least > budget);
    return least > budget;
}

/* #578: Auto Mix with all four decks on their way, two read in pieces and two frame by frame. A hundredth of a block is all it may take. */
static unsigned auto_mix_blocks(void)
{
    static struct sc_am_deck decks[SC_AM_DECKS];
    static struct sc_am_feed feed;
    enum { FRAMES = 225 };
    const uint64_t budget = (uint64_t)FRAMES * 1000000000u / 96000u / 100u;
    uint64_t least = UINT64_MAX, now = 1000000000u;
    for (unsigned pass = 0; pass < 64u; ++pass) {
        for (unsigned d = 0; d < SC_AM_DECKS; ++d)
            feed.want[d] = (struct sc_am_want){.seq = 2, .serial = pass + 1, .kind = 1 + (pass + d) % 3, .ms = 700, .keep_ms = 500, .apart = (pass + d) % 2, .posted_ns = now};
        uint64_t start = now_ns();
        for (unsigned block = 0; block < BLOCKS; ++block, now += 4687500u) {
            sc_am_block(decks, &feed, now, 0);
            for (unsigned d = 0; d < 2; ++d) sc_am_planar(&decks[d], (float *[2]){samples[d][0], samples[d][1]}, 2, FRAMES);
            for (unsigned d = 2; d < 4; ++d)
                for (unsigned i = 0; i < FRAMES; ++i) sc_am_frame(&decks[d], &samples[d][0][2 * i], 2);
        }
        uint64_t elapsed = (now_ns() - start) / BLOCKS;
        if (elapsed < least) least = elapsed;
        observed = samples[0][0][7] + samples[3][0][7];
    }
    assert(feed.told[3].serial == 64);
    report("auto-mix-4-decks", FRAMES, 0, budget, least, least > budget);
    return least > budget;
}

/* #544: the end of the time stretcher of four decks with key lock in the same block. Each has 512 samples of its song at a time, so this comes once in
 * two to five blocks, and not for all four at once; and as many again with a key that is shifted up. #464: and with everything that is reckoned where the
 * lengths take turns (keylock_turns.h), at +2 %, as it is and with the key shifted up. */
static unsigned keylock_blocks(void)
{
    static struct sc_curve curves[4];
    static struct sc_curve_room rooms[4];
    static _Alignas(16) unsigned char room[1 << 20];
    static float out[2][4096];
    struct sr_tables *t = (struct sr_tables *)room;
    static const float steps[] = {0.998086f, 1.059463f}, keys[] = {1.0f, 1.059463f};
    unsigned missed = 0;
    sr_tables_make(t, 64);
    resident(curves, sizeof curves);
    resident(rooms, sizeof rooms);
    resident(out, sizeof out);
    for (unsigned s = 0; s < 4; ++s) {
        const uint64_t budget = (uint64_t)225 * 1000000000u / 96000u;
        const int turns = s >= 2;
        const double stretch = 1 / 1.02;
        uint64_t best[BLOCKS], maximum = 0;
        unsigned misses = 0, lengths = 0;
        for (unsigned block = 0; block < BLOCKS; ++block) best[block] = UINT64_MAX;
        for (unsigned pass = 0; pass < PASSES; ++pass) {
            double at[4] = {0, 0, 0, 0};
            struct sc_grid grid[4];
            memset(grid, 0, sizeof grid);
            for (unsigned d = 0; d < 4; ++d) {
                curves[d].room = &rooms[d];
                sc_curve_start(&curves[d]);
                sc_grid_begin(&grid[d], 0, 512, 3 * 512 + 1);
                grid[d].fed = 4 * 512;
            }
            for (unsigned block = 0; block < BLOCKS; ++block) {
                uint64_t start = now_ns();
                for (unsigned d = 0; d < 4; ++d) {
                    struct sc_curve *k = &curves[d];
                    int length = 501, theirs = 0;
                    float step = steps[s & 1];
                    double own = 0, ahead = 0;
                    if (turns) {
                        const double x = 512 * stretch * (double)keys[s & 1];
                        length = sc_turns_next(&k->turns, x, sc_turns_round(grid[d].fed / 512), 0);
                        step = (float)(length / (512 * stretch));
                        own = keys[s & 1];
                        lengths |= 1u << (length - (int)x);
                    }
                    for (; (int)at[d] < length; at[d] += (double)step) theirs++;
                    at[d] -= length;
                    sc_curve_take_in(k, (const float *const[2]){dry[0], dry[1]}, length);
                    if (turns) {
                        grid[d].fed += 512;
                        if (sc_grid_made(&grid[d], length, step, (float)stretch) == 1 && sc_grid_rests(&grid[d], stretch)) {
                            const double x = k->turns.was, end = (grid[d].begun + grid[d].fed) / 512, made = sc_turns_made(k->turns.number + 1, x);
                            ahead = own * sc_grid_frame(&grid[d], -sc_curve_next(k, length)) * stretch - made - (end - k->turns.number - 1) * x + grid[d].tail * x / 512 + 4 * 512 + 1 - sc_curve_next(k, length);
                            k->turns.rest = k->aside + ahead - sc_turns_wander(k->turns.number, x);
                        }
                    }
                    const int given = sc_curve_run(k, step, own, length, (float *const[2]){out[0], out[1]}, theirs, t, ahead);
                    observed = out[0][given / 2];
                    assert(k->known);
                }
                uint64_t elapsed = now_ns() - start;
                if (elapsed < best[block]) best[block] = elapsed;
            }
        }
        for (unsigned block = 0; block < BLOCKS; ++block) {
            if (best[block] > maximum) maximum = best[block];
            misses += best[block] > budget;
        }
        assert(!turns || lengths == 3); /* the shorter and the longer one */
        report(turns ? "key-lock-turns-4-decks" : "key-lock-4-decks", 225, (unsigned)(steps[s & 1] * 100), budget, maximum, misses);
        missed += misses;
    }
    return missed;
}

/* PRIME 4+ source-domain DSP only: neither the controller nor the decoder.
 * A timed block is two voices, as on one deck. Exercise the 64-frame direct
 * reader and a 512-frame time-stretcher read. At 197 BPM / 48 kHz the beat
 * is fractional and four beats plus a future grid point fit before lift.
 * Use the suite's 96 kHz deadline even with a 48 kHz source (2x speed). */
static unsigned stem_roll_blocks(void)
{
    enum { FRAMES = 512, DOWN = 8, LIFT = BLOCKS - 3, CHANGE = 12 };
    enum { ROLL_IDLE, ROLL_FAST, ROLL_BUILD };
    static const char *const names[] = {"stem-roll-idle", "stem-roll-fast-dual", "stem-roll-quantized-build"};
    static struct sc_roll_voice voice[2];
    static struct sc_roll_storage store[2];
    static float in[2][2][FRAMES], add[2][FRAMES];
    static uint64_t best[BLOCKS];
    const uint64_t budget = (uint64_t)FRAMES * 1000000000u / 96000u;
    unsigned failures = 0;
    resident(store, sizeof store);
    for (unsigned path = ROLL_IDLE; path <= ROLL_BUILD; ++path) {
        const unsigned piece = path == ROLL_BUILD ? FRAMES : 64;
        for (unsigned b = 0; b < BLOCKS; ++b) best[b] = UINT64_MAX;
        for (unsigned pass = 0; pass < PASSES; ++pass) {
            struct sc_roll_command cmd[2] = {{0}};
            uint32_t seed = 1;
            int heard = 0;
            memset(voice, 0, sizeof voice);
            for (unsigned b = 0; b < BLOCKS; ++b) {
                const uint32_t at = b * FRAMES;
                /* Deterministic stereo input. Timings exclude setup
                 * and verification, but include each capture, seam and fade. */
                for (unsigned v = 0; v < 2; ++v)
                    for (unsigned c = 0; c < 2; ++c)
                        for (unsigned i = 0; i < FRAMES; ++i) {
                            seed = seed * 1664525u + 1013904223u;
                            in[v][c][i] = (float)(seed >> 16) / 131072.0f - 0.25f;
                        }
                memset(add, 0, sizeof add);
                const uint32_t grid = at + FRAMES + 129; /* one frame inside a direct read */
                if (path == ROLL_FAST && b >= DOWN && b < LIFT && (b - DOWN) % CHANGE == 0) {
                    static const uint32_t divs[] = {8, 16, 4, 32};
                    const unsigned k = (b - DOWN) / CHANGE;
                    for (unsigned v = 0; v < 2; ++v)
                        cmd[v] = (struct sc_roll_command){k + 1, divs[(k + 2 * v) % 4], grid};
                } else if (path == ROLL_BUILD && b == DOWN) {
                    cmd[1] = (struct sc_roll_command){1, 0x1804u, grid}; /* four beats, even, space */
                }
                if (b == LIFT) cmd[0].div = cmd[1].div = 0;
                const uint64_t start = now_ns();
                for (unsigned off = 0; off < FRAMES; off += piece)
                    for (unsigned v = 0; v < 2; ++v)
                        sc_roll_render(&voice[v], &store[v], cmd[v], at + off, piece, 197.0, 48000.0,
                                       1.0f, in[v][0] + off, in[v][1] + off, add[0] + off, add[1] + off);
                const uint64_t elapsed = now_ns() - start;
                if (elapsed < best[b]) best[b] = elapsed;

                int changed = 0;
                for (unsigned i = 0; i < FRAMES; ++i) {
                    assert(sc_dsp_finite_f32(add[0][i]) && sc_dsp_finite_f32(add[1][i]));
                    changed |= add[0][i] != 0.0f || add[1][i] != 0.0f;
                }
                heard |= changed;
                if (path == ROLL_IDLE || b <= DOWN + 1 || b > LIFT) assert(!changed);
                for (unsigned v = 0; v < 2; ++v) {
                    assert(voice[v].history && voice[v].next == at + FRAMES);
                    if (path == ROLL_FAST && b >= DOWN + CHANGE && b < LIFT) {
                        /* The previous voice must remain wet until the new grid. */
                        const unsigned pending = (b - DOWN) % CHANGE == 0;
                        assert(voice[v].wet && voice[v].serial == cmd[v].serial - pending);
                    }
                    if (b > LIFT) assert(!voice[v].period && !voice[v].wet);
                }
                if (path == ROLL_BUILD && b == LIFT - 1) {
                    assert(voice[1].repeat == cmd[1].start + sc_roll_period(197.0, 48000.0, 2));
                    assert(!voice[0].wet && voice[1].wet && voice[1].stage == 4 && voice[1].space.written);
                }
                observed = add[0][FRAMES - 1];
            }
            assert(heard == (path != ROLL_IDLE));
        }
        uint64_t maximum = 0;
        unsigned misses = 0;
        for (unsigned b = 0; b < BLOCKS; ++b) {
            if (best[b] > maximum) maximum = best[b];
            misses += best[b] > budget;
        }
        report(names[path], FRAMES, 0, budget, maximum, misses);
        failures += misses;
    }
    return failures;
}

int main(int argc, char **argv)
{
    if (argc > 1) {
        if (argc != 2 || strcmp(argv[1], "stem-roll")) return EXIT_FAILURE;
        return stem_roll_blocks() ? EXIT_FAILURE : EXIT_SUCCESS;
    }
    resident(limiter, sizeof limiter); resident(&selector, sizeof selector);
    resident(&tap, sizeof tap);
    resident(&tap4, sizeof tap4);
    resident(&phono_st, sizeof phono_st);
    resident(phono_in, sizeof phono_in);
    resident(phono_out, sizeof phono_out);
    if (!sc_tap_memory(&tap)) return 1; /* the drain thread takes the ring before it switches the tap on */
    tap.on = 1;
    tap4.armed = 1;
    for (unsigned i = 0; i < MAX_FRAMES * 2u; i++) capture_samples[i] = (i & 1u) ? -100000000 : 100000000;
    for (unsigned i = 0; i < MAX_FRAMES * 4u; ++i)
        phono_in[i] = ((int32_t)(0.3 * sinf((float)i * 0.031f) * 2147483647.5)) | 1;
    const unsigned sizes[] = {64, 128, 256, 450, 512, 1024, 4096, MAX_FRAMES};
    unsigned failures = 0;
    for (unsigned n = 0; n < sizeof sizes / sizeof *sizes; ++n) {
        unsigned frames = sizes[n];
        uint64_t budget = (uint64_t)frames * 1000000000u / 96000u;
        for (unsigned path = 0; path < 4; ++path) {
            for (unsigned ms_case = 0; ms_case < (path == 2 ? 5u : 1u); ++ms_case) {
                unsigned beat = ms_case < 3 ? 0 : (ms_case == 3 ? 10 : 4000); /* #342: the deck's beats as a time, on a 44.1 kHz unit */
                unsigned ms = beat ? beat : (ms_case == 0 ? 0 : (ms_case == 1 ? 10 : 4000));
                uint64_t maximum = 0, best[BLOCKS];
                unsigned misses = 0;
                for (unsigned block = 0; block < BLOCKS; ++block) best[block] = UINT64_MAX;
                if (path == 3) {
                    memset(&phono_st, 0, sizeof phono_st);
                    phono_st.layer[0].phase = SC_PHONO_ST_PHONO;
                    phono_st.layer[0].cur_gain = sc_phono_mode_gain(SC_PHONO_5MV);
                    phono_st.layer[1].phase = SC_PHONO_ST_PHONO;
                    phono_st.layer[1].cur_gain = sc_phono_mode_gain(SC_PHONO_10MV);
                }
                for (unsigned pass = 0; pass < PASSES; ++pass)
                for (unsigned block = 0; block < BLOCKS; ++block) {
                    /* Fresh finite input; setup and worker clears are not timed. */
                    if (path < 3) {
                        for (unsigned i = 0; i < frames; ++i) {
                            float x = 0.2f * sinf((float)(block * frames + i) * 0.065f);
                            dry[0][i] = x; dry[1][i] = -x;
                            for (unsigned p = 0; p < PAIRS; ++p) {
                                samples[p][0][i] = x; samples[p][1][i] = -x;
                            }
                        }
                    }
                    /* Include all supported modes, not just 0..6: Color FX IDs have holes. */
                    static const int modes[] = {
                        SC_PFX_OFF, SC_PFX_SPIRAL, SC_PFX_PITCH_ECHO, SC_PFX_SLIP_ROLL,
                        SC_PFX_DUB_ECHO, SC_PFX_SPACE, SC_PFX_FLANGER, SC_PFX_FILTER,
                        SC_PFX_CRUSH, SC_PFX_LOW_CUT_ECHO, SC_PFX_MOBIUS_SAW, SC_PFX_PITCH
                    };
                    int mode = modes[(block / 8) % (sizeof modes / sizeof *modes)];
                    if (path == 2) {
                        selector.time_ms = beat ? 0 : ms;
                        selector.beat_ms = (float)beat; selector.unit_rate = beat ? 44100.0f : 0.0f;
                        selector.beat_fx = beat != 0;
                        sc_pfx_instance_prepare(&selector);
                        sc_ms_prepare(&selector.ms);
                    }
                    uint64_t start = now_ns();
                    if (path == 0) guards(frames);
                    else if (path == 1) master_block(frames);
                    else if (path == 2) (void)sc_pfx_process(&selector, samples[0][0], samples[0][1],
                                                             frames, mode, 0.5f, 0.5f, 1.0f);
                    else (void)sc_phono_process_interleaved(&phono_st, phono_in, phono_out, frames,
                                                            4u, SC_PHONO_FMT_S32_LE, 96000u,
                                                            SC_PHONO_5MV, SC_PHONO_10MV, 0);
                    uint64_t elapsed = now_ns() - start;
                    if (elapsed < best[block]) best[block] = elapsed;
                    /* Keep the computation observable; inspect outside the budget. */
                    if (path < 3) {
                        for (unsigned i = 0; i < frames; ++i) {
                            assert(sc_dsp_finite_f32(samples[0][0][i]));
                            assert(sc_dsp_finite_f32(samples[0][1][i]));
                        }
                        observed = samples[0][0][frames - 1];
                    } else {
                        observed = (float)(phono_out[0] >> 8);
                    }
                }
                for (unsigned block = 0; block < BLOCKS; ++block) {
                    if (best[block] > maximum) maximum = best[block];
                    if (best[block] > budget) ++misses;
                }
                report(path == 0 ? "guards" : (path == 1 ? "master-4-pairs" : (path == 2 ? (beat ? "selector-beats" : "selector-1-pair") : "phono-4ch-96k")),
                       frames, ms, budget, maximum, misses);
                failures += misses;
            }
        }
    }
    for (int as_one = 0; as_one < 2; ++as_one) {
        /* #511 Stems FX: four decks put their parts on tape, then every part of each goes out at once and rings into the later repeats (whose seam
         * falls into the timed blocks). The stand-in for Engine's Stems is a plain copy. as_one: by an arrow (#582), one echo of all four. */
        static struct sc_sfx_part parts[4][SC_SFX_PARTS], sum[4];
        static struct sc_sfx_tape tape[4];
        static float rings[4][2 * SC_SFX_PARTS][SC_SFX_RING];
        const unsigned frames = 512;
        const uint64_t budget = (uint64_t)frames * 1000000000u / 96000u;
        uint64_t best[BLOCKS], maximum = 0;
        unsigned misses = 0;
        resident(rings, sizeof rings);
        for (unsigned i = 0; i < MAX_FRAMES; ++i) dry[0][i] = dry[1][i] = 0.1f * sinf((float)i * 0.065f);
        for (unsigned block = 0; block < BLOCKS; ++block) best[block] = UINT64_MAX;
        for (unsigned pass = 0; pass < PASSES; ++pass) {
            for (unsigned d = 0; d < 4; ++d) {
                for (unsigned c = 0; c < 2 * SC_SFX_PARTS; ++c) tape[d].side[c] = rings[d][c];
                for (unsigned k = 0; k < SC_SFX_PARTS; ++k) sc_sfx_drop(&parts[d][k]);
                sc_sfx_hear(&tape[d], parts[d], 1000000 * (int64_t)d - 52000, 52000, stems_stand_in, NULL);
            }
            for (unsigned block = 0; block < BLOCKS; ++block) {
                for (unsigned d = 0; d < 4; ++d) for (unsigned i = 0; i < frames; ++i) samples[d][0][i] = samples[d][1][i] = 0.0f;
                uint64_t start = now_ns();
                for (unsigned d = 0; d < 4; ++d) {
                    sc_sfx_hear(&tape[d], parts[d], 1000000 * (int64_t)d + block * frames, frames, stems_stand_in, NULL);
                    if (block == 8) {
                        for (unsigned k = 0; k < SC_SFX_PARTS; ++k)
                            sc_sfx_start(&parts[d][k], sc_sfx_beat(120.0 + d * 4 + (as_one ? 0 : k), 48000.0), 1.0f, tape[d].total - frames);
                        if (as_one) sc_sfx_together(&sum[d], parts[d], 15u);
                    }
                    sc_sfx_add_sum(&sum[d], parts[d], &tape[d], tape[d].total - frames, samples[d][0], samples[d][1], frames);
                    for (unsigned k = 0; k < SC_SFX_PARTS; ++k) {
                        sc_sfx_add(&parts[d][k], &tape[d], k, tape[d].total - frames, samples[d][0], samples[d][1], frames);
                    }
                }
                uint64_t elapsed = now_ns() - start;
                if (elapsed < best[block]) best[block] = elapsed;
                for (unsigned i = 0; i < frames; ++i) assert(sc_dsp_finite_f32(samples[3][1][i]));
                observed = samples[3][0][frames - 1];
            }
            const struct sc_sfx_part *rings_on = as_one ? &sum[0] : &parts[0][3];
            assert(parts[0][3].joined == as_one && rings_on->beat && rings_on->next > 2 * (int64_t)rings_on->beat); /* still ringing, past the first repeat */
        }
        for (unsigned block = 0; block < BLOCKS; ++block) {
            if (best[block] > maximum) maximum = best[block];
            misses += best[block] > budget;
        }
        report(as_one ? "stem-fx-as-one" : "stem-fx-4-decks", frames, 0, budget, maximum, misses);
        failures += misses;
    }
    failures += stem_roll_blocks();
    failures += song_blocks();
    failures += keylock_blocks();
    failures += mic_echo_blocks();
    failures += auto_mix_blocks();
    failures += auto_mix_eq_blocks(2, "auto-mix-eq-4-decks", 32);
    failures += auto_mix_eq_blocks(SC_AM_CHANNELS, "auto-mix-eq-4-decks-8ch", 20);
    failures += mic_fx_blocks();
    dvs_budget_ring.active_mask = 1u;
    dvs_budget_ring.packed_aux_mic = 0;
    {
        static struct dvs_rt_slot dvs_budget_slots[DVS_RT_SLOTS]; /* the hook takes them when DVS is switched on */
        dvs_budget_ring.slots = dvs_budget_slots;
        /* Every pair carries a turning record (1 kHz at 48 kHz): the motion tracker does its full work on each sample. */
        static uint32_t tone[48][2];
        static double speeds[4][512];
        for (int i = 0; i < 48; i++) {
            tone[i][0] = (uint32_t)(int32_t)(2.5e8 * sin(6.283185307179586 * i / 48.0)) & 0xffffff00u;
            tone[i][1] = (uint32_t)(int32_t)(2.5e8 * cos(6.283185307179586 * i / 48.0)) & 0xffffff00u;
        }
        unsigned at = 0u;
        for (unsigned d = 0u; d < 4u; d++) dvs_budget_ring.carrier[d] = 1000;
        const uint32_t masks[] = {UINT32_C(0x1), UINT32_C(0x3), UINT32_C(0xf)};
        for (unsigned mi = 0u; mi < sizeof masks / sizeof *masks; mi++) {
            uint64_t best_dvs = UINT64_MAX;
            unsigned misses = 0;
            uint64_t budget = 5333333ULL; /* 512 frames @ 96 kHz */
            dvs_budget_ring.active_mask = masks[mi];
            for (int pass = 0; pass < PASSES; pass++) {
                uint64_t peak = 0;
                for (int b = 0; b < BLOCKS; b++) {
                    dvs_budget_ring.tail = dvs_budget_ring.head;
                    for (unsigned i = 0; i < 512 * 8; i++) dvs_budget_buf[i] = tone[(at + i / 8u) % 48u][i & 1u];
                    uint64_t t0 = now_ns();
                    int muted = dvs_rt_capture_tap_and_mute(&dvs_budget_ring, dvs_budget_buf, 512,
                                                            DVS_ALSA_FMT_S32_LE, 8, 32, 48000);
                    int late = b & 1; /* every other block all decks catch up from as far back as they ever do */
                    for (unsigned d = 0u; d < 4u; d++) { /* and what the decks' scratch code takes from it */
                        struct dvs_motion_queue *q = &dvs_budget_ring.queue[d];
                        if ((masks[mi] & (UINT32_C(1) << d)) == 0u) continue;
                        q->r = q->w - (late ? DVS_MOTION_LATE : 512u);
                        q->late = late;
                        (void)dvs_motion_take(q, speeds[d], 512, 0.2f, 48000, 48000);
                    }
                    uint64_t dt = now_ns() - t0;
                    assert(muted == 1);
                    if (b > 24) assert(fabs(speeds[0][511] / (0.2 / 48.0 * (late ? DVS_MOTION_CATCH_UP : 1.0)) - 1.0) < 0.01);
                    for (unsigned f = 0u; f < 512u; f++) {
                        for (unsigned p = 0u; p < 4u; p++) {
                            uint32_t v0 = dvs_budget_buf[f * 8u + p * 2u];
                            uint32_t v1 = dvs_budget_buf[f * 8u + p * 2u + 1u];
                            if (masks[mi] & (UINT32_C(1) << p)) assert(v0 == 0u && v1 == 0u);
                            else assert(v0 == tone[(at + f) % 48u][0] && v1 == tone[(at + f) % 48u][1]);
                        }
                    }
                    at += 512u;
                    if (dt > peak) peak = dt;
                }
                if (peak < best_dvs) best_dvs = peak;
            }
            if (best_dvs > budget) misses = 1;
            report(mi == 0u ? "dvs-rt-tap-1-pair" : (mi == 1u ? "dvs-rt-tap-2-pairs" : "dvs-rt-tap-4-pairs"),
                   512, 5, budget, best_dvs, misses);
            failures += misses;
        }
    }
    /* SC LIVE 4 with two turntables: AUX in the upper halves of two words, MIC 1 and MIC 2 in the lower ones, all of it read and all of it silent for Engine. Once
     * more with Deck 2's record straight from the cartridge: the missing curve of a preamp is put on in front of its tracker. */
    for (int bare = 0; bare < 2; bare++) {
        static struct dvs_rt_ring both;
        static struct dvs_rt_slot slots[DVS_RT_SLOTS];
        static uint32_t words[512 * 2];
        static double speeds[2][512];
        uint64_t best = UINT64_MAX;
        const uint64_t budget = 5333333ULL; /* 512 frames @ 96 kHz */
        both.slots = slots;
        both.packed_aux_mic = 1;
        both.active_mask = both.hush = 3u;
        both.carrier[0] = both.carrier[1] = 1000;
        both.mics = bare ? 2u : 0u;
        both.curve = bare ? 2u : 0u;
        for (int pass = 0; pass < PASSES; pass++) {
            uint64_t peak = 0;
            for (int b = 0, at = 0; b < BLOCKS; b++) {
                both.tail = both.head;
                for (int f = 0; f < 512; f++, at++)
                    for (int c = 0; c < 2; c++) {
                        const double turn = 6.283185307179586 * at / 48.0, back = -turn; /* Deck 2's record goes backwards */
                        words[f * 2 + c] = (uint32_t)(uint16_t)(int16_t)(8000.0 * (c ? cos(turn) : sin(turn))) << 16 | (uint16_t)(int16_t)(6000.0 * (c ? cos(back) : sin(back)));
                    }
                const uint64_t t0 = now_ns();
                const int muted = dvs_rt_capture_tap_and_mute(&both, words, 512, DVS_ALSA_FMT_S32_LE, 2, 8, 48000);
                for (unsigned d = 0u; d < 2u; d++) {
                    both.queue[d].r = both.queue[d].w - 512u;
                    (void)dvs_motion_take(&both.queue[d], speeds[d], 512, 0.2f, 48000, 48000);
                }
                const uint64_t dt = now_ns() - t0;
                assert(muted == 1);
                if (b > 24) assert(fabs(speeds[0][511] / (0.2 / 48.0) - 1.0) < 0.01 && fabs(speeds[1][511] / (0.2 / 48.0) + 1.0) < 0.01);
                for (int i = 0; i < 512 * 2; i++) assert(words[i] == 0u);
                if (dt > peak) peak = dt;
            }
            if (peak < best) best = peak;
        }
        report(bare ? "dvs-rt-tap-aux-and-cartridge" : "dvs-rt-tap-aux-and-mics", 512, 5, budget, best, best > budget);
        failures += best > budget;
    }
    { /* PRIME 4 / PRIME 4+ with CH3 and CH4 for DVS: what the tap above gets on top, Engine's block limited and sorted, a captured one sorted back */
        static struct mixer_inputs m;
        static int32_t made[512 * MI_CH], sent[512 * MI_CH], heard[512 * MI_CH];
        uint64_t best = UINT64_MAX;
        const uint64_t budget = 5333333ULL; /* 512 frames @ 96 kHz */
        for (int i = 0; i < 512 * MI_CH; i++) made[i] = (int32_t)(0.5 * sin((double)i * 0.031) * 2147483647.0); /* loud: the limiters work all the time */
        m.armed = m.want = m.now = m.sound = 1;
        for (int pass = 0; pass < PASSES; pass++) {
            uint64_t peak = 0;
            for (int b = 0; b < BLOCKS; b++) {
                memcpy(heard, made, sizeof heard);
                uint64_t t0 = now_ns();
                assert(mi_hear(&m, heard, 512));
                mi_place(heard, 512);
                mi_sort(heard, 512);
                mi_play(&m, made, sent, 512, 48000);
                uint64_t dt = now_ns() - t0;
                assert(!heard[2] && !sent[4]);
                if (dt > peak) peak = dt;
            }
            if (peak < best) best = peak;
        }
        report("mixer-inputs-8ch", 512, 5, budget, best, best > budget);
        failures += best > budget;
        best = UINT64_MAX;
        for (int pass = 0; pass < PASSES; pass++) { /* and Engine's way again, coming up slowly on all eight channels */
            uint64_t peak = 0;
            m.want = m.now = 0;
            for (int b = 0; b < BLOCKS; b++) {
                m.rise = MI_LOW; m.rising = 1;
                uint64_t t0 = now_ns();
                mi_play(&m, made, sent, 512, 48000);
                uint64_t dt = now_ns() - t0;
                assert(m.rising && m.rise > MI_LOW);
                if (dt > peak) peak = dt;
            }
            if (peak < best) best = peak;
        }
        report("mixer-inputs-rise", 512, 5, budget, best, best > budget);
        failures += best > budget;
    }
    { /* #534: four Mods in the headphones at full level: the bus, its loudness, the knob, the limiter */
        static struct ms_sound s;
        static float l[512], r[512];
        uint64_t best = UINT64_MAX;
        const uint64_t budget = 5333333ULL; /* 512 frames @ 96 kHz */
        const float loud = 1.0f;
        ms_init(&s);
        for (int i = 0; i < MS_MODS; i++) {
            memcpy(&s.mod[i].level, &loud, sizeof loud);
            s.mod[i].order = 1;
            for (unsigned k = 0; k < MS_RING; k++) s.mod[i].ring[0][k] = s.mod[i].ring[1][k] = 0.9f * sinf((float)k * 0.031f);
        }
        for (int pass = 0; pass < PASSES; pass++) {
            uint64_t peak = 0;
            for (int b = 0; b < BLOCKS; b++) {
                for (int i = 0; i < 512; i++) l[i] = r[i] = 0.9f * sinf((float)i * 0.021f);
                for (int i = 0; i < MS_MODS; i++) s.mod[i].head = s.mod[i].tail + 6000u;
                uint64_t t0 = now_ns();
                ms_mix(&s, l, r, 512, 96000, b & 1 ? 1.6f : 0.4f, 0);
                uint64_t dt = now_ns() - t0;
                if (dt > peak) peak = dt;
            }
            if (peak < best) best = peak;
        }
        for (int i = 0; i < MS_MODS; i++) assert(s.mod[i].playing);
        report("mods-in-headphones-4", 512, 5, budget, best, best > budget);
        failures += best > budget;
    }
    return failures ? EXIT_FAILURE : EXIT_SUCCESS;
}
