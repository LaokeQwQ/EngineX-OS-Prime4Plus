/* #464: selectable 48->96 kHz ALSA output resampler, or none, on standalone players
 * (SC5000 JP07, SC5000M JP08, SC6000 JP13, SC6000M JP14).
 *
 * Engine 5.4.0's air::Resampler factory (0x1b17ce0 in 5.4.0 Gen-1) still builds
 * both stock 5.4.0's FFmpegResampler (type 3, 32-tap Kaiser-windowed sinc via
 * libswresample) and stock 5.3.0's HermitianClippedResampler (type 2, 4-point
 * cubic Catmull-Rom polynomial clamped to [-1.0, +1.0]).
 *
 * ALSADevice::setSampleRate(96000) calls air::Resampler::Resampler(..., type, 1)
 * with type hardcoded to 3 at 0x17771a8, and the ALSA playback write loop
 * (0x175b860) always calls vtable slot 6 (processInterleaved(int32_t *)).
 * InterpolationResampler::processInterleaved (0x18b9eb4) is wait-free and
 * zero-allocation, but Denon left its output scale at 0.5f * 16777215.0f
 * (S24_LE, -48.16 dB relative to the S32_LE ALSA PCM stream).
 *
 * When src_mode=cubic is selected on a player, apply_engine_edits patches all
 * three words atomically at Engine startup (off the audio thread):
 *   0x17771a8: mov ip, #3 (0xe3a0c003)       -> mov ip, #2 (0xe3a0c002)
 *   0x18ba098: vmov.f32 s17, #0.5 (0xeef68a00) -> vmov.f32 s17, #1.0 (0xeef78a00)
 *   0x18ba23c: 16777215.0f (0x4b7fffff)      -> 2147483520.0f (0x4effffff, 2^31 - 128)
 *
 * When src_mode=sinc (default), none of the three words are touched and Engine
 * runs 100% stock 5.4.0 FFmpegResampler.
 *
 * src_mode=direct leaves the resampler out: the outputs run at the 48 kHz Engine
 * works at. That is Engine's own way on every all-in-one, and two of its settings
 * decide it: Config.audio.upsamplingRate (96000 on the players, 0 elsewhere) and
 * Config.audio.bufferSize (450 frames at 96 kHz; Engine renders 225).
 * They are not enough. The sound card opens at 44.1 kHz, the rate of the all-in-ones,
 * and only the resampler stage ever moved it: ALSACombinedDevice::setSampleRate
 * (0x177746c) stores the new rate first, and the function it calls then (0x1753dd8)
 * finds "already 48000" and never tells the card. Engine renders 48000 frames a second
 * into a 44.1 kHz card: everything 8 % slow. direct takes that one branch out
 * (0x1753f38), and changes nothing at all when it is not the one we know.
 * The players' hardware has a place for it: their codec driver lists 44.1, 48,
 * 88.2 and 96 kHz (jp07_params, rates 0x6c0), and the board driver sets the two
 * clock-select lines to 1 for 48 kHz as it sets them to 3 for 96 (jp07_hw_params).
 * 256 frames, not 225: what PRIME 2 uses with the same sound driver, and a whole
 * number of DMA bursts.
 */
#ifndef SC_SRC_MODE_H
#define SC_SRC_MODE_H

#include <stdint.h>
#include <string.h>

enum {
    SC_SRC_SINC = 0,  /* Stock 5.4.0: 32-tap Kaiser sinc (FFmpegResampler, type 3) */
    SC_SRC_CUBIC = 1, /* Classic 5.3.0: 4-point Catmull-Rom (HermitianClippedResampler, type 2) */
    SC_SRC_DIRECT = 2, /* No resampler: 48 kHz to the DACs and S/PDIF */
};

/* Fields of Engine 5.4.0's audio config (it starts the config object), and what direct puts there. */
#define SC_SRC_CFG_BUFFER_SIZE 0x88u
#define SC_SRC_CFG_UPSAMPLING  0x9cu
#define SC_SRC_DIRECT_FRAMES   256u

/* "the device has this rate already": beq over the loop that hands the rate to the sound card. */
#define SC_SRC_OFF_SAME_RATE   0x1753f38u
#define SC_SRC_SAME_RATE_STOCK UINT32_C(0x0a000049) /* beq 0x1754064 */
#define SC_SRC_SAME_RATE_NEVER UINT32_C(0xe320f000) /* nop */

/* Verified 5.4.0 Gen-1 armhf (BuildID cc223c87...) binary words. */
#define SC_SRC_OFF_CTOR_TYPE   0x17771a8u
#define SC_SRC_OFF_INTERL_VMOV 0x18ba098u
#define SC_SRC_OFF_INTERL_MAX  0x18ba23cu

#define SC_SRC_CTOR_STOCK  UINT32_C(0xe3a0c003) /* mov ip, #3 */
#define SC_SRC_CTOR_CUBIC  UINT32_C(0xe3a0c002) /* mov ip, #2 */
#define SC_SRC_VMOV_STOCK  UINT32_C(0xeef68a00) /* vmov.f32 s17, #0.5 */
#define SC_SRC_VMOV_CUBIC  UINT32_C(0xeef78a00) /* vmov.f32 s17, #1.0 */
#define SC_SRC_SCALE_STOCK UINT32_C(0x4b7fffff) /* 16777215.0f (0.5 * -> 2^23 - 0.5, S24_LE) */
#define SC_SRC_SCALE_CUBIC UINT32_C(0x4effffff) /* 2147483520.0f (2^31 - 128, exact S32_LE without +1.0 overflow) */

#define SC_SRC_SCALE_CUBIC_F 2147483520.0f

static inline int sc_src_parse_mode(const char *val) {
    if (!val) return SC_SRC_SINC;
    if (!strcmp(val, "cubic")) return SC_SRC_CUBIC;
    if (!strcmp(val, "direct")) return SC_SRC_DIRECT;
    return SC_SRC_SINC;
}

/* Exact C equivalent of Engine 5.4.0 air::HermitianClippedResampler::interpolate (0x18b18e4):
 * 4-point Catmull-Rom cubic Hermite interpolation clamped to [-1.0f, +1.0f]. */
static inline float sc_src_hermitian_clipped(float ym1, float y0, float y1, float y2, float t) {
    float c0 = y0;
    float c1 = 0.5f * (y1 - ym1);
    float c2 = ym1 - 2.5f * y0 + 2.0f * y1 - 0.5f * y2;
    float c3 = 0.5f * (y2 - ym1) + 1.5f * (y0 - y1);
    float v = ((c3 * t + c2) * t + c1) * t + c0;
    if (v < -1.0f) v = -1.0f;
    else if (v > 1.0f) v = 1.0f;
    return v;
}

/* Exact C equivalent of patched InterpolationResampler::processInterleaved (0x18ba0f8..0x18ba104):
 * converts clipped [-1.0f, +1.0f] float sample to full-scale S32_LE without +1.0f int32 overflow. */
static inline int32_t sc_src_float_to_s32(float v) {
    if (v < -1.0f) v = -1.0f;
    else if (v > 1.0f) v = 1.0f;
    return (int32_t)(v * SC_SRC_SCALE_CUBIC_F);
}

#endif
