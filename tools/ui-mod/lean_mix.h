/* The same sound with less work (feature lean-mix, #506; the 32-bit models). Three places of the official Engine 5.4.0 where a sound thread does much more than the result needs.
 * All give the same numbers to the last bit; test_lean_mix.c compares them with the official ones. Two things that are no sound are left out of that promise, both in the sends, because
 * the wide registers know no other way: a NaN that comes in stays a NaN, but not with the bits it had, and a number too small to be a normal one is a zero here also with the switch
 * flush-zero off (with it on, every sound thread does the same).
 *
 * 1. A whole number becomes a double (__aeabi_l2d). Engine works out the place in the song for every sample, and each time turns 64-bit sample counts into doubles: 2,800 times a
 *    block for a playing deck. The compiler's library does that with integer instructions, 33 of them for a small number. Here a number below 2^51 goes straight into the bits
 *    of a double: added to those of 2^52 + 2^51 it is the last digits of that number, and taking 2^52 + 2^51 off again leaves it, exactly. 10 instructions, and by the
 *    compiler's table for the Cortex-A17 14 cycles from the first to the result. Larger numbers go in two halves; both are exact, their sum is rounded once, as the library rounds it.
 *
 * 2. The mixer's sends (air::SideChainDsp). Every sender of the mixer, 23 on a PRIME 4, writes its block into a buffer of its own. The main bus adds them up, one value at a
 *    time, and then clears each buffer over all its room, 1,024 values, although a block is 256: 188 KB in every block, six times the first cache of a Cortex-A17. Here they
 *    are added four values at a time, and what was written is cleared as it is read.
 *
 * 3. The effects' parameters (ThreadNotified). In every block each sound thread asks every parameter of every effect of its channel whether the interface has set it, also of
 *    effects that are off. One such question is a call to find out which thread is asking, a note of it, and four memory barriers, for the answer "nothing new". The
 *    note is only for the setter: a change made by the reader's own thread is not sent through the box. Here the box is looked at first. Nothing new, and the note says this
 *    thread already: done. Everything else goes the official way from its first instruction, so a change is taken in the same block as ever, in the same order. (The decks are
 *    worked out by whichever sound thread is free, so it is often another one than in the block before. To write the note here, too, was tried: no gain in the real Engine.) */
#ifndef ENGINEX_LEAN_MIX_H
#define ENGINEX_LEAN_MIX_H
#include <stdint.h>
#include <string.h>
#include "song_reader.h" /* SR_NEON: the hook is built for the plain floating point unit, these functions ask for the one every deck has */

#if defined(__arm__)
/* low half in r0, high half in r1, the double back in r0 and r1, whatever the floating point calls of the rest use. It changes r2 and the flags, as the library's own does, and d16 to
 * d19; d0 is as it was. */
__attribute__((naked, target("arm,fpu=neon"), aligned(8), unused)) static void sc_l2d(void) {
    __asm__ volatile(
        "add r2, r1, #0x80000\n"
        "lsrs r2, r2, #20\n" /* 0: from -2^51 to 2^51 - 1 */
        "bne 3f\n"
        "add r1, r1, #0x43000000\n"
        "vldr d17, 1f\n"
        "add r1, r1, #0x380000\n"
        "vmov d16, r0, r1\n"
        "vsub.f64 d16, d16, d17\n"
        "vmov r0, r1, d16\n"
        "bx lr\n"
        "3: vmov.f64 d16, d0\n"
        "vmov s0, s1, r0, r1\n"
        "vldr d17, 2f\n"
        "vcvt.f64.s32 d18, s1\n"
        "vcvt.f64.u32 d19, s0\n"
        "vmla.f64 d19, d18, d17\n" /* high * 2^32 is exact: one rounding */
        "vmov.f64 d0, d16\n"
        "vmov r0, r1, d19\n"
        "bx lr\n"
        ".balign 8\n"
        "1: .word 0, 0x43380000\n"
        "2: .word 0, 0x41f00000\n");
}

/* The question of a parameter, put before Engine's own function: r0 the parameter, r1 what is asked (0: has the interface set you?). `thread` and `box` are where the parameter
 * keeps its reader and the mark of something new; own is pthread_self() less the thread pointer, the same for every thread. The function's first two instructions load two
 * numbers from behind its code: these are done here, then it goes on at its third (`on`).
 *
 * No barrier is missing here. A mark that is not seen yet is asked for again in the next block, with or without barriers. A mark that is seen goes Engine's own way with all of
 * its barriers, and our load of it is used for nothing else. Nor can a new mark come with an old value: the setter writes both as one 64-bit word (strexd), and Engine's
 * way reads both as one. */
enum { SC_ASK_WORDS = 17 };
__attribute__((unused)) static void sc_ask_code(uint32_t code[SC_ASK_WORDS], unsigned thread, unsigned box, uint32_t own, const uint32_t numbers[2], uint32_t on) {
    const uint32_t c[SC_ASK_WORDS] = {
        0xe3510000u,          /* cmp r1, #0 */
        0x05d02000u | box,    /* ldrbeq r2, [r0, #box] */
        0x03520000u,          /* cmpeq r2, #0 */
        0x1a000005u,          /* bne official */
        0xee1d3f70u,          /* mrc p15, 0, r3, c13, c0, 3: the thread pointer */
        0xe590c000u | thread, /* ldr ip, [r0, #thread] */
        0xe59f2018u,          /* ldr r2, own */
        0xe0833002u,          /* add r3, r3, r2 */
        0xe153000cu,          /* cmp r3, ip */
        0x012fff1eu,          /* bxeq lr */
        0xe59f200cu,          /* official: ldr r2, numbers[0] */
        0xe59f300cu,          /* ldr r3, numbers[1] */
        0xe51ff004u, on,      /* ldr pc, on */
        own, numbers[0], numbers[1]};
    memcpy(code, c, sizeof c);
}
#endif

/* air::SideChainDsp and a buffer of it, as both 32-bit programs have them */
struct sc_send_room { float *data, *end, *cap; };
struct sc_send { struct sc_send_room *room, *room_end, *room_cap; float **channel, **channel_end, **channel_cap; uint32_t frames; };
struct sc_sends { unsigned char other[28]; struct sc_send **list, **list_end, **list_cap; uint32_t count; };
enum { SC_SENDS_MOST = 1024 };

/* Is everything as a block leaves it: stereo buffers, room for the block, and nothing written behind it? Only then is what we clear all there is to clear.
 *
 * One value behind the block is looked at, and that is enough: the only code that writes into these buffers (SideChainSenderDsp) adds as many values as the block has, from the
 * first on, so something behind the block can only come from a longer block, and the first block of another length goes the official way (sends_steady). Counted as well, with a
 * hook that looked through every buffer to its end in every block, on four models with all effects, records, Stems, the sampler and the microphone: never anything there. */
__attribute__((unused)) static int sc_sends_usual(const struct sc_sends *s, int frames) {
    if (frames <= 0 || frames > SC_SENDS_MOST || !s->count || s->count > 64u || (size_t)(s->list_end - s->list) < s->count) return 0;
    for (uint32_t k = 0; k < s->count; k++) {
        const struct sc_send *b = s->list[k];
        if (b->room_end - b->room != 2 || b->frames < (uint32_t)frames || b->channel[0] != b->room[0].data || b->channel[1] != b->room[1].data) return 0;
        if (b->frames == (uint32_t)frames) continue;
        uint32_t behind[2];
        memcpy(&behind[0], b->channel[0] + frames, 4);
        memcpy(&behind[1], b->channel[1] + frames, 4);
        if (behind[0] | behind[1]) return 0;
    }
    return 1;
}

/* sum = sum + a; a is zero afterwards. Most senders are silent: 16 values at a time that are all zero are neither added nor written. That leaves one thing to keep: adding a zero
 * makes -0 a +0. `zeros` says where one was left out, and it is added once at the end; when it is added makes no difference. */
SR_NEON __attribute__((unused)) static void sc_sends_take(float *sum, float *a, uint8_t *zeros, int frames) {
    int i = 0;
#if SR_HAVE_NEON
    const float32x4_t zero = vdupq_n_f32(0.0f);
    for (; i + 16 <= frames; i += 16) {
        const float32x4_t x0 = vld1q_f32(a + i), x1 = vld1q_f32(a + i + 4), x2 = vld1q_f32(a + i + 8), x3 = vld1q_f32(a + i + 12);
        const uint32x4_t any = vorrq_u32(vorrq_u32(vreinterpretq_u32_f32(x0), vreinterpretq_u32_f32(x1)), vorrq_u32(vreinterpretq_u32_f32(x2), vreinterpretq_u32_f32(x3)));
        if (!vget_lane_u64(vreinterpret_u64_u32(vorr_u32(vget_low_u32(any), vget_high_u32(any))), 0)) { zeros[i / 16] = 1; continue; }
        vst1q_f32(sum + i, vaddq_f32(vld1q_f32(sum + i), x0));
        vst1q_f32(sum + i + 4, vaddq_f32(vld1q_f32(sum + i + 4), x1));
        vst1q_f32(sum + i + 8, vaddq_f32(vld1q_f32(sum + i + 8), x2));
        vst1q_f32(sum + i + 12, vaddq_f32(vld1q_f32(sum + i + 12), x3));
        vst1q_f32(a + i, zero); vst1q_f32(a + i + 4, zero); vst1q_f32(a + i + 8, zero); vst1q_f32(a + i + 12, zero);
    }
#else
    (void)zeros;
#endif
    for (; i < frames; i++) { sum[i] += a[i]; a[i] = 0.0f; }
}

/* out = in + (first + second + ...), as Engine adds them. The first sender's own buffer takes the sum: it has to be cleared at the end anyway, and is where the output is written, so
 * nothing is copied. Call it only where sc_sends_usual() says so. */
SR_NEON __attribute__((unused)) static void sc_sends_mix(const struct sc_sends *s, const float *const *in, float *const *out, int frames) {
    for (int c = 0; c < 2; c++) {
        float *sum = s->list[0]->channel[c];
        uint8_t zeros[SC_SENDS_MOST / 16] = {0};
        for (uint32_t k = 1; k < s->count; k++) sc_sends_take(sum, s->list[k]->channel[c], zeros, frames);
        for (int i = 0; i < frames / 16; i++) if (zeros[i]) for (int q = 16 * i; q < 16 * i + 16; q++) sum[q] += 0.0f;
        const float *x = in[c];
        float *y = out[c];
        int i = 0;
#if SR_HAVE_NEON
        const float32x4_t zero = vdupq_n_f32(0.0f);
        for (; i + 4 <= frames; i += 4) {
            const float32x4_t all = vaddq_f32(vld1q_f32(x + i), vld1q_f32(sum + i));
            vst1q_f32(sum + i, zero);
            vst1q_f32(y + i, all);
        }
#endif
        for (; i < frames; i++) { const float all = x[i] + sum[i]; sum[i] = 0.0f; y[i] = all; }
    }
}
#endif
