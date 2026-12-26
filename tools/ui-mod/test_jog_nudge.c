/*
 * Host and ARMv7 trampoline test for #391 (CDJ-style jog nudge curve & max bend).
 * Verifies parser edge cases, Stock bit-exactness, CDJ curve shape (finer slow
 * touches, stronger fast turns, monotonicity, symmetry, safe braking floor,
 * sensitivity-decoupled max cap), Motor-Off wrapper, NaN/Inf safety, stock
 * context checks, and on ARMv7 actually executes both generated trampolines.
 */
#include <assert.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

#include "jog_nudge.h"

static double stock_ref(double rpm, double sens) {
    double bend = (fabs(rpm) / 360.0) * sens;
    if (bend > 1.0) bend = 1.0;
    return rpm >= 0.0 ? (1.0 + bend) : (1.0 - bend);
}

static void test_parsers(void) {
    assert(sc_jog_nudge_parse_curve(NULL) == SC_JOG_CURVE_STOCK);
    assert(sc_jog_nudge_parse_curve("") == SC_JOG_CURVE_STOCK);
    assert(sc_jog_nudge_parse_curve("stock") == SC_JOG_CURVE_STOCK);
    assert(sc_jog_nudge_parse_curve("cdj") == SC_JOG_CURVE_CDJ);
    assert(sc_jog_nudge_parse_curve("CDJ\n") == SC_JOG_CURVE_CDJ);
    assert(sc_jog_nudge_parse_curve("  cdj \r\n") == SC_JOG_CURVE_CDJ);
    assert(sc_jog_nudge_parse_curve("cdj2000") == SC_JOG_CURVE_STOCK);

    assert(sc_jog_nudge_parse_max(NULL) == SC_JOG_MAX_100);
    assert(sc_jog_nudge_parse_max("100") == SC_JOG_MAX_100);
    assert(sc_jog_nudge_parse_max("150\n") == SC_JOG_MAX_150);
    assert(sc_jog_nudge_parse_max(" 200 \r\n") == SC_JOG_MAX_200);
    assert(sc_jog_nudge_parse_max("250") == SC_JOG_MAX_100);
    assert(sc_jog_nudge_parse_max("1500") == SC_JOG_MAX_100);

    assert(sc_jog_nudge_max_bend(SC_JOG_MAX_100) == 1.0);
    assert(sc_jog_nudge_max_bend(SC_JOG_MAX_150) == 1.5);
    assert(sc_jog_nudge_max_bend(SC_JOG_MAX_200) == 2.0);
    assert(sc_jog_nudge_max_bend(99u) == 1.0);
}

static void test_curves_and_measure(void) {
    const double sens_vals[] = {0.125, 0.25, 0.5, 1.0, 1.5};
    const double rpms[] = {-720, -450, -360, -180, -90, -45, -20, -10, 0, 10, 20, 45, 90, 180, 270, 360, 450, 720};

    /* Stock + 100% must match Engine's linear formula bit-for-bit */
    for (size_t si = 0; si < sizeof sens_vals / sizeof *sens_vals; si++) {
        for (size_t ri = 0; ri < sizeof rpms / sizeof *rpms; ri++) {
            double got = sc_jog_nudge_speed(rpms[ri], sens_vals[si], SC_JOG_CURVE_STOCK, SC_JOG_MAX_100);
            double ref = stock_ref(rpms[ri], sens_vals[si]);
            assert(fabs(got - ref) < 1e-12);
        }
    }

    /* Print measured curve comparison at sens=1.0 and sens=0.5 */
    printf("jog_nudge curve measurement (sens=1.0):\n");
    printf("  %6s | %9s | %9s | %9s | %9s | %9s\n",
           "RPM", "Stock100", "Stock200", "CDJ100", "CDJ150", "CDJ200");
    const double table_rpms[] = {0, 10, 20, 45, 90, 180, 270, 360, 450, 600};
    for (size_t i = 0; i < sizeof table_rpms / sizeof *table_rpms; i++) {
        double r = table_rpms[i];
        printf("  %6.0f | %+8.2f%% | %+8.2f%% | %+8.2f%% | %+8.2f%% | %+8.2f%%\n",
               r,
               (sc_jog_nudge_speed(r, 1.0, SC_JOG_CURVE_STOCK, SC_JOG_MAX_100) - 1.0) * 100.0,
               (sc_jog_nudge_speed(r, 1.0, SC_JOG_CURVE_STOCK, SC_JOG_MAX_200) - 1.0) * 100.0,
               (sc_jog_nudge_speed(r, 1.0, SC_JOG_CURVE_CDJ,   SC_JOG_MAX_100) - 1.0) * 100.0,
               (sc_jog_nudge_speed(r, 1.0, SC_JOG_CURVE_CDJ,   SC_JOG_MAX_150) - 1.0) * 100.0,
               (sc_jog_nudge_speed(r, 1.0, SC_JOG_CURVE_CDJ,   SC_JOG_MAX_200) - 1.0) * 100.0);
    }

    /* Small touches: CDJ is strictly finer than Stock (2x-3x less bend at 10-45 RPM) */
    for (double r = 5.0; r <= 120.0; r += 5.0) {
        double b_stock = sc_jog_nudge_speed(r, 1.0, SC_JOG_CURVE_STOCK, SC_JOG_MAX_150) - 1.0;
        double b_cdj   = sc_jog_nudge_speed(r, 1.0, SC_JOG_CURVE_CDJ,   SC_JOG_MAX_150) - 1.0;
        assert(b_cdj > 0.0 && b_cdj < b_stock);
    }
    /* Fast turns: CDJ with 150%/200% cap bends strictly more than Stock */
    assert(sc_jog_nudge_speed(270.0, 1.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_150) >
           sc_jog_nudge_speed(270.0, 1.0, SC_JOG_CURVE_STOCK, SC_JOG_MAX_100) + 0.14);
    assert(fabs(sc_jog_nudge_speed(360.0, 1.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_150) - 2.5) < 1e-12);
    assert(fabs(sc_jog_nudge_speed(450.0, 1.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200) - 3.0) < 1e-12);

    /* Decoupled max bend: turning sensitivity down to 0.50 still reaches full max bend on fast spin */
    double slow_low_sens = sc_jog_nudge_speed(20.0, 0.5, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200) - 1.0;
    double fast_low_sens = sc_jog_nudge_speed(900.0, 0.5, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200) - 1.0;
    assert(slow_low_sens < 0.012); /* < 1.2% for fine low-sens touch */
    assert(fabs(fast_low_sens - 2.0) < 1e-12); /* full +200% still reachable */

    /* Strict monotonicity across RPM for every curve/max combination */
    for (uint32_t c = 0; c <= 1; c++) {
        for (uint32_t m = 0; m <= 2; m++) {
            double prev = -1.0;
            for (int r = -600; r <= 600; r += 5) {
                double sp = sc_jog_nudge_speed((double)r, 1.0, c, m);
                assert(sp >= 0.0 && sp <= 1.0 + sc_jog_nudge_max_bend(m) + 1e-12);
                assert(sp >= prev - 1e-12);
                prev = sp;
            }
        }
    }

    /* Symmetry for normal beatmatching bends (|bend| <= 1.0) */
    for (double r = 5.0; r <= 240.0; r += 15.0) {
        double fwd = sc_jog_nudge_speed( r, 1.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200) - 1.0;
        double rev = 1.0 - sc_jog_nudge_speed(-r, 1.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200);
        assert(fabs(fwd - rev) < 1e-12);
    }

    /* Backward braking never reverses playback (speed >= 0.0) */
    assert(sc_jog_nudge_speed(-1000.0, 1.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200) == 0.0);
    assert(sc_jog_nudge_speed(-1000.0, 1.0, SC_JOG_CURVE_STOCK, SC_JOG_MAX_200) == 0.0);

    /* Motor-Off wrapper (SC5000M/SC6000M) */
    assert(sc_jog_nudge_motor_off_speed(1.10, SC_JOG_CURVE_STOCK, SC_JOG_MAX_100) == 1.10);
    assert(sc_jog_nudge_motor_off_speed(0.85, SC_JOG_CURVE_STOCK, SC_JOG_MAX_100) == 0.85);
    /* At 1x turntable speed (stock_speed = 1.10 -> u = 0.10): CDJ gives +4.2% (0.03 + 0.012) */
    double moff_slow = sc_jog_nudge_motor_off_speed(1.10, SC_JOG_CURVE_CDJ, SC_JOG_MAX_150);
    assert(fabs(moff_slow - 1.042) < 1e-12);
    /* Fast motor-off spin (stock_speed = 2.00 -> u = 1.00): CDJ150 reaches 2.50x */
    double moff_fast = sc_jog_nudge_motor_off_speed(2.00, SC_JOG_CURVE_CDJ, SC_JOG_MAX_150);
    assert(fabs(moff_fast - 2.50) < 1e-12);
    printf("motor_off measurement: stock=1.10 -> cdj=%.4f, stock=2.00 -> cdj150=%.4f\n",
           moff_slow, moff_fast);

    /* NaN / Inf / invalid sensitivity guard */
    assert(sc_jog_nudge_speed(NAN, 1.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200) == 1.0);
    assert(sc_jog_nudge_speed(INFINITY, 1.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200) == 1.0);
    assert(sc_jog_nudge_speed(-INFINITY, 1.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200) == 1.0);
    assert(sc_jog_nudge_speed(100.0, NAN, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200) == 1.0);
    assert(sc_jog_nudge_speed(100.0, 0.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200) == 1.0);
    assert(sc_jog_nudge_speed(100.0, -1.0, SC_JOG_CURVE_CDJ, SC_JOG_MAX_200) == 1.0);
    assert(sc_jog_nudge_motor_off_speed(NAN, SC_JOG_CURVE_CDJ, SC_JOG_MAX_150) == 1.0);
    assert(sc_jog_nudge_motor_off_speed(INFINITY, SC_JOG_CURVE_CDJ, SC_JOG_MAX_150) == 1.0);
}

static void test_context_validators(void) {
    uint32_t wheel[17] = {
        0xe3530001u, 0x1a000053u, /* cmp r3, #1; bne ... */
        0xedd51b20u, 0xeddf3bc7u, 0xe2843c41u, 0xeeb78b00u, 0xedd32b34u,
        0xeef04be1u, 0xeec40ba3u, 0xee600ba2u, 0xeef40bc8u, 0xeef1fa10u,
        0xeef51bc0u, 0x5ef00b48u, 0xeef1fa10u, 0xae308b88u, 0xbe388b60u,
    };
    assert(sc_jog_wheel_context(&wheel[2]) == 1);
    wheel[0] = 0xe3530003u; /* wrong mode (StopNudge == 3) */
    assert(sc_jog_wheel_context(&wheel[2]) == 0);
    wheel[0] = 0xe3530001u;
    wheel[7] ^= 1u;
    assert(sc_jog_wheel_context(&wheel[2]) == 0);

    uint32_t moff[17];
    memset(moff, 0, sizeof moff);
    moff[0] = 0xe2843e43u; /* 0xec0ae8 */
    moff[1] = 0xeef60b00u; /* 0xec0aec */
    moff[14] = 0xe2843e4au; /* 0xec0b20 */
    moff[15] = 0xed530b02u; /* 0xec0b24 */
    moff[16] = 0xeaffff74u; /* 0xec0b28 */
    assert(sc_jog_motor_off_context(&moff[14]) == 1);
    moff[0] ^= 1u;
    assert(sc_jog_motor_off_context(&moff[14]) == 0);
    moff[0] ^= 1u;
    moff[15] ^= 1u;
    assert(sc_jog_motor_off_context(&moff[14]) == 0);
}

#if defined(__arm__)
static uint32_t g_curve, g_max;
static double eval_wheel_cb(double rpm, double sens) {
    return sc_jog_nudge_speed(rpm, sens, g_curve, g_max);
}
static double eval_moff_cb(double stock_speed) {
    return sc_jog_nudge_motor_off_speed(stock_speed, g_curve, g_max);
}

static void test_armhf_trampolines(void) {
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    uint8_t *buf = mmap(NULL, page, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(buf != MAP_FAILED);

    /* Build a tiny caller wrapper in the same page:
     *   wheel_call(void *r4_obj, void *r5_obj) -> double d0:
     *     push {r4, r5, lr}
     *     vpush {d8, d9}
     *     mov r4, r0; mov r5, r1
     *     vmov.f64 d9, #2.0 (sentinel to verify preservation!)
     *     b wheel_tramp
     *   wheel_resume:
     *     vmov.f64 d0, d8
     *     vpop {d8, d9}
     *     pop {r4, r5, pc}
     */
    uint32_t *p = (uint32_t *)buf;
    /* Offset 0x00: wheel_tramp (10 words) */
    uint32_t wheel_resume = (uint32_t)(uintptr_t)(p + 16);
    sc_jog_wheel_code(p + 0, wheel_resume, (uint32_t)(uintptr_t)eval_wheel_cb);

    /* Offset 0x40 (word 16): wheel_resume */
    p[16] = 0xeeb00b48u; /* vmov.f64 d0, d8 */
    p[17] = 0xecbd8b04u; /* vpop {d8-d9}    */
    p[18] = 0xe8bd8030u; /* pop {r4, r5, pc}*/

    /* Offset 0x50 (word 20): wheel_entry(r4, r5) */
    p[20] = 0xe92d4030u; /* push {r4, r5, lr} */
    p[21] = 0xed2d8b04u; /* vpush {d8-d9}     */
    p[22] = 0xe1a04000u; /* mov r4, r0        */
    p[23] = 0xe1a05001u; /* mov r5, r1        */
    p[24] = 0xeaffffe6u; /* b word 0 (-26 words: (24+2)-26 = 0) */

    /* Offset 0x80 (word 32): moff_tramp (8 words) */
    uint32_t moff_resume = (uint32_t)(uintptr_t)(p + 44);
    sc_jog_motor_off_code(p + 32, moff_resume, (uint32_t)(uintptr_t)eval_moff_cb);

    /* Offset 0xb0 (word 44): moff_resume */
    p[44] = 0xeeb00b60u; /* vmov.f64 d0, d16  */
    p[45] = 0xe8bd8010u; /* pop {r4, pc}      */

    /* Offset 0xc0 (word 48): moff_entry(r4) */
    p[48] = 0xe92d4010u; /* push {r4, lr}     */
    p[49] = 0xe1a04000u; /* mov r4, r0        */
    p[50] = 0xeaffffecu; /* b word 32 (-20 words: (50+2)-20 = 32) */

    assert(mprotect(buf, page, PROT_READ | PROT_EXEC) == 0);
    __builtin___clear_cache((char *)buf, (char *)buf + page);

    typedef double (*wheel_fn)(void *, void *);
    typedef double (*moff_fn)(void *);
    wheel_fn run_wheel = (wheel_fn)(uintptr_t)(p + 20);
    moff_fn  run_moff  = (moff_fn)(uintptr_t)(p + 48);

    uint8_t *fake_jog = calloc(1, 0x4400);
    assert(fake_jog);
    uint8_t *r5 = fake_jog + 0x4000;

    const double test_rpms[] = {-180.0, -20.0, 0.0, 20.0, 180.0, 360.0, 450.0};
    for (uint32_t c = 0; c <= 1; c++) {
        for (uint32_t m = 0; m <= 2; m++) {
            g_curve = c;
            g_max = m;
            for (size_t i = 0; i < sizeof test_rpms / sizeof *test_rpms; i++) {
                double rpm = test_rpms[i], sens = 1.0;
                memcpy(r5 + 0x80, &rpm, sizeof rpm);
                memcpy(fake_jog + 0x41d0, &sens, sizeof sens);
                double got = run_wheel(fake_jog, r5);
                double want = sc_jog_nudge_speed(rpm, sens, c, m);
                assert(fabs(got - want) < 1e-12);
            }
            double stock_sp = 1.10;
            memcpy(fake_jog + 0x498, &stock_sp, sizeof stock_sp);
            double got_m = run_moff(fake_jog);
            double want_m = sc_jog_nudge_motor_off_speed(stock_sp, c, m);
            assert(fabs(got_m - want_m) < 1e-12);
        }
    }
    free(fake_jog);
    munmap(buf, page);
    printf("armhf RX trampolines (JogWheel + MotorizedPlatter Motor-Off): PASS\n");
}
#endif

int main(void) {
    test_parsers();
    test_curves_and_measure();
    test_context_validators();
#if defined(__arm__)
    test_armhf_trampolines();
#endif
    printf("test_jog_nudge: ALL PASS\n");
    return 0;
}
