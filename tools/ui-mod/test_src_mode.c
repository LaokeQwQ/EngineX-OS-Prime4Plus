/* Host DSP & binary-encoding test for #464 (48->96 kHz output SRC choice). */
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "src_mode.h"

static int fails;
#define CHECK(cond, msg, ...) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: " msg "\n", ##__VA_ARGS__); \
        fails++; \
    } \
} while (0)

static float u32_as_f32(uint32_t u) {
    float f;
    memcpy(&f, &u, sizeof f);
    return f;
}

/* Streaming 48->96 kHz upsampler mirroring InterpolationResampler::processInterleaved
 * (0x18b9eb4) with 450-frame output blocks (225 input frames per block). */
struct cubic_stream {
    float hist[4];
};

static void cubic_upsample_block(struct cubic_stream *st, const float *in225, int32_t *out450) {
    float buf[225 + 4];
    memcpy(buf, st->hist, sizeof st->hist);
    memcpy(buf + 4, in225, 225 * sizeof(float));
    for (int i = 0; i < 225; ++i) {
        int idx = i + 1;
        float y_even = sc_src_hermitian_clipped(buf[idx - 1], buf[idx], buf[idx + 1], buf[idx + 2], 0.0f);
        float y_odd  = sc_src_hermitian_clipped(buf[idx - 1], buf[idx], buf[idx + 1], buf[idx + 2], 0.5f);
        out450[2 * i]     = sc_src_float_to_s32(y_even);
        out450[2 * i + 1] = sc_src_float_to_s32(y_odd);
    }
    memcpy(st->hist, buf + 225, sizeof st->hist);
}

int main(void) {
    /* 1. Mode parsing */
    CHECK(sc_src_parse_mode(NULL) == SC_SRC_SINC, "NULL -> sinc");
    CHECK(sc_src_parse_mode("") == SC_SRC_SINC, "empty -> sinc");
    CHECK(sc_src_parse_mode("sinc") == SC_SRC_SINC, "sinc -> sinc");
    CHECK(sc_src_parse_mode("cubic") == SC_SRC_CUBIC, "cubic -> cubic");
    CHECK(sc_src_parse_mode("direct") == SC_SRC_DIRECT, "direct -> direct");
    CHECK(sc_src_parse_mode("unknown") == SC_SRC_SINC, "unknown -> sinc");

    /* 2. Exact float32 literal & S32_LE scale verification */
    float stock_f = u32_as_f32(SC_SRC_SCALE_STOCK);
    float cubic_f = u32_as_f32(SC_SRC_SCALE_CUBIC);
    CHECK(fabsf(stock_f - 16777215.0f) == 0.0f, "stock literal = 16777215.0f (got %.1f)", stock_f);
    CHECK(fabsf(cubic_f - 2147483520.0f) == 0.0f, "cubic literal = 2147483520.0f (got %.1f)", cubic_f);
    double gain_err_db = 20.0 * log10((double)cubic_f / 2147483647.5);
    CHECK(fabs(gain_err_db) < 1e-5, "S32 scale error %.8f dB must be < 1e-5 dB", gain_err_db);
    CHECK(sc_src_float_to_s32(1.0f) == 2147483520, "+1.0f must not overflow int32");
    CHECK(sc_src_float_to_s32(-1.0f) == -2147483520, "-1.0f must map to -2147483520");
    CHECK(sc_src_float_to_s32(1.5f) == 2147483520, "overshoot +1.5f clamped safely");
    CHECK(sc_src_float_to_s32(-1.5f) == -2147483520, "overshoot -1.5f clamped safely");

    /* 3. Impulse response: unity peak, minimal pre/post ringing (3 samples = 0.031 ms at 96 kHz) */
    {
        struct cubic_stream st;
        memset(&st, 0, sizeof st);
        float in[225];
        int32_t out[450 * 4];
        for (int b = 0; b < 4; ++b) {
            memset(in, 0, sizeof in);
            if (b == 1) in[100] = 0.5f;
            cubic_upsample_block(&st, in, out + b * 450);
        }
        int pk_i = 0; double pk_v = 0.0;
        for (int i = 0; i < 450 * 4; ++i) {
            double v = fabs((double)out[i] / 2147483648.0);
            if (v > pk_v) { pk_v = v; pk_i = i; }
        }
        int pre60 = 0, post60 = 0;
        for (int i = 0; i < pk_i; ++i) {
            double v = fabs((double)out[i] / 2147483648.0);
            if (v > pk_v * 1e-3 && (pk_i - i) > pre60) pre60 = pk_i - i;
        }
        for (int i = pk_i + 1; i < 450 * 4; ++i) {
            double v = fabs((double)out[i] / 2147483648.0);
            if (v > pk_v * 1e-3 && (i - pk_i) > post60) post60 = i - pk_i;
        }
        printf("CUBIC IMPULSE: peak=%.6f (%.4f dB) pre_-60=%.3f ms (%d smp) post_-60=%.3f ms (%d smp)\n",
               pk_v, 20.0 * log10(pk_v / 0.5), pre60 / 96.0, pre60, post60 / 96.0, post60);
        CHECK(fabs(pk_v - 0.5) < 1e-5, "impulse peak must be 0.5 (got %.6f)", pk_v);
        CHECK(pre60 <= 3 && post60 <= 3, "cubic ringing must stay <= 3 samples (pre=%d post=%d)", pre60, post60);
    }

    /* 4. Exact integer-cycle frequency response & block-boundary continuity at 1k, 10k, 16k, 20k Hz */
    {
        const double freqs[4] = {1000.0, 10000.0, 16000.0, 20000.0};
        const double want_db[4] = {-0.002, -0.28, -1.48, -3.23};
        const double tol_db[4] = {0.02, 0.05, 0.05, 0.05};
        for (int fi = 0; fi < 4; ++fi) {
            struct cubic_stream st;
            memset(&st, 0, sizeof st);
            int32_t out[450 * 8];
            for (int b = 0; b < 8; ++b) {
                float in[225];
                for (int i = 0; i < 225; ++i) {
                    uint64_t t = (uint64_t)b * 225u + (uint64_t)i;
                    in[i] = 0.5f * sinf((float)(2.0 * 3.14159265358979323846 * freqs[fi] * (double)t / 48000.0));
                }
                cubic_upsample_block(&st, in, out + b * 450);
            }
            /* N = 1920 samples at 96 kHz = 20 ms = exact integer cycles for 1k, 10k, 16k, 20k Hz */
            int N = 1920, start = 900;
            double re = 0.0, im = 0.0, tot_e = 0.0;
            for (int i = 0; i < N; ++i) {
                double x = (double)out[start + i] / 2147483648.0;
                double ph = 2.0 * 3.14159265358979323846 * freqs[fi] * (double)i / 96000.0;
                re += x * cos(ph);
                im += x * sin(ph);
                tot_e += x * x;
            }
            double mag = 2.0 * sqrt(re * re + im * im) / (double)N;
            double db = 20.0 * log10(mag / 0.5);
            double fund_e = 0.5 * mag * mag * (double)N;
            double resid_db = 10.0 * log10(fmax(tot_e - fund_e, 1e-30) / fund_e);
            double max_bnd = 0.0, max_int = 0.0;
            for (int i = start + 1; i < start + N; ++i) {
                double d = fabs((double)out[i] - (double)out[i - 1]) / 2147483648.0;
                if (i % 450 == 0) { if (d > max_bnd) max_bnd = d; }
                else { if (d > max_int) max_int = d; }
            }
            printf("CUBIC TONE %5.0f Hz: gain=%+.3f dB | resid=%.1f dB | bnd_step=%.5f int_step=%.5f\n",
                   freqs[fi], db, resid_db, max_bnd, max_int);
            CHECK(fabs(db - want_db[fi]) <= tol_db[fi],
                  "tone %.0f Hz gain %.3f dB outside %.3f +/- %.3f", freqs[fi], db, want_db[fi], tol_db[fi]);
            CHECK(max_bnd <= max_int * 1.01,
                  "block boundary click at %.0f Hz (bnd=%.5f > int=%.5f)", freqs[fi], max_bnd, max_int);
        }
    }

    if (fails) {
        fprintf(stderr, "test_src_mode: %d failure(s)\n", fails);
        return 1;
    }
    puts("test_src_mode: ALL PASS");
    return 0;
}
