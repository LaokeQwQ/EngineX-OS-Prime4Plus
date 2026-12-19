/* #237: host-side budget for our DSP helpers, NOT Engine or deck certification.
 * gcc -std=c11 -O2 -Wall -Wextra -Werror -pthread tools/ui-mod/test_rt_budget.c -lm -o rt-budget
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
#pragma GCC poison malloc calloc realloc free aligned_alloc posix_memalign
#pragma GCC poison pthread_mutex_lock pthread_mutex_trylock pthread_rwlock_rdlock pthread_rwlock_wrlock
#pragma GCC poison pthread_cond_wait pthread_cond_timedwait pthread_join sem_wait sem_timedwait
#pragma GCC poison open openat fopen read write close fprintf printf syscall ioctl
#pragma GCC poison mmap munmap poll select sleep usleep nanosleep clock_nanosleep clock_gettime
#include "dsp_smooth.h"
#include "master_limiter.h"
#include "phono_output.h"
#include "jog_nudge.h"
#include "src_mode.h"
#include "dvs_rt.h"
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
static uint32_t dvs_budget_buf[MAX_FRAMES * 2];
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

int main(void)
{
    resident(limiter, sizeof limiter); resident(&selector, sizeof selector);
    resident(&tap, sizeof tap);
    resident(&tap4, sizeof tap4);
    resident(&phono_st, sizeof phono_st);
    resident(phono_in, sizeof phono_in);
    resident(phono_out, sizeof phono_out);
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
            for (unsigned ms_case = 0; ms_case < (path == 2 ? 3u : 1u); ++ms_case) {
                unsigned ms = ms_case == 0 ? 0 : (ms_case == 1 ? 10 : 4000);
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
                    int mode = (int)((block / 8) % 7); /* OFF, all selector modes (#195), transitions */
                    if (path == 2) {
                        selector.time_ms = ms;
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
                report(path == 0 ? "guards" : (path == 1 ? "master-4-pairs" : (path == 2 ? "selector-1-pair" : "phono-4ch-96k")),
                       frames, ms, budget, maximum, misses);
                failures += misses;
            }
        }
    }
    dvs_budget_ring.active_mask = 1u;
    dvs_budget_ring.packed_aux_mic = 0;
    {
        uint64_t best_dvs = UINT64_MAX;
        unsigned misses = 0;
        uint64_t budget = 5333333ULL; /* 512 frames @ 96 kHz */
        for (int pass = 0; pass < PASSES; pass++) {
            uint64_t peak = 0;
            for (int b = 0; b < BLOCKS; b++) {
                dvs_budget_ring.tail = dvs_budget_ring.head;
                for (unsigned i = 0; i < 512 * 2; i++) dvs_budget_buf[i] = 0x12340000u;
                uint64_t t0 = now_ns();
                int muted = dvs_rt_capture_tap_and_mute(&dvs_budget_ring, dvs_budget_buf, 512,
                                                        DVS_ALSA_FMT_S32_LE, 2, 8, 48000);
                uint64_t dt = now_ns() - t0;
                assert(muted == 1 && dvs_budget_buf[0] == 0u);
                if (dt > peak) peak = dt;
            }
            if (peak < best_dvs) best_dvs = peak;
        }
        if (best_dvs > budget) misses = 1;
        report("dvs-rt-tap-mute", 512, 5, budget, best_dvs, misses);
        failures += misses;
    }
    return failures ? EXIT_FAILURE : EXIT_SUCCESS;
}
