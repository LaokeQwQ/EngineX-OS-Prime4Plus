/* Unit tests of the shared TapeEchoCore (cfx_tape.h): delay accuracy at every rate, the glide, hold over ten minutes, stability
 * at and beyond unity feedback, wow, input guards. Host only. */
#define _POSIX_C_SOURCE 200809L
#include "cfx_tape.h"
#include "test_cfx_edj_common.h"

static float line[CFX_TAPE_LONG_LEN];

static void q_neutral(struct cfx_tape_q *q, uint32_t mask) {
    memset(q, 0, sizeof *q);
    q->a_hp = 0.0f; /* high-pass off */
    q->a_lp = 1.0f; /* low-passes off */
    q->a_lp2 = 1.0f;
    q->lim = 1.0e4f; /* saturator effectively linear */
    q->lim_inv = 1.0e-4f;
    q->dmax = (float)(mask - 4u);
}

static void test_mask(void) {
    static const unsigned rates[] = {22050u, 44100u, 48000u, 88200u, 96000u};
    for (unsigned r = 0; r < 5u; ++r) {
        uint32_t m = cfx_tape_mask_for(rates[r], 1.0f, CFX_TAPE_LONG_LEN);
        printf("line at %u Hz: %u floats (%.2f s)\n", rates[r], m + 1u, (double)(m + 1u) / (double)rates[r]);
        CFX_T_CHECK(((m + 1u) & m) == 0u, "mask %u is not a power of two minus one", m);
        CFX_T_CHECK((double)(m + 1u) >= (double)rates[r] * 1.0, "line at %u Hz shorter than 1 s", rates[r]);
        CFX_T_CHECK(m + 1u <= CFX_TAPE_LONG_LEN, "line at %u Hz over the maximum", rates[r]);
    }
}

/* Delay accuracy: an impulse comes out exactly d samples later (centroid of the Hermite kernel), integer and fractional d. */
static void test_delay_accuracy(void) {
    static const unsigned rates[] = {22050u, 44100u, 48000u, 88200u, 96000u};
    double worst = 0.0;
    for (unsigned r = 0; r < 5u; ++r) {
        uint32_t mask = cfx_tape_mask_for(rates[r], 1.0f, CFX_TAPE_LONG_LEN);
        const float ds[] = {3.0f, 17.0f, 100.0f, 1000.25f, (float)rates[r] / 4.0f + 0.37f, (float)rates[r] * 0.9f + 0.5f, (float)(mask - 8u) + 0.8f};
        for (unsigned k = 0; k < sizeof ds / sizeof ds[0]; ++k) {
            struct cfx_tape_q q;
            struct cfx_tape_st s;
            q_neutral(&q, mask);
            cfx_tape_st_clear(&s);
            memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
            s.dt = (double)ds[k];
            double sum = 0.0, mom = 0.0;
            unsigned total = (unsigned)ds[k] + 12u;
            for (unsigned i = 0; i < total; ++i) {
                float y = cfx_tape_run(&s, line, mask, &q, i == 0u ? 1.0f : 0.0f);
                sum += (double)y;
                mom += (double)y * (double)i;
            }
            double centroid = sum != 0.0 ? mom / sum : -1.0;
            double err = fabs(centroid - (double)ds[k]);
            if (err > worst) worst = err;
            CFX_T_CHECK(err < 2.0e-3, "%u Hz d=%.2f: centroid %.4f (error %.2g samples)", rates[r], (double)ds[k], centroid, err);
            CFX_T_CHECK(fabs(sum - 1.0) < 1.0e-4, "%u Hz d=%.2f: kernel gain %.6f", rates[r], (double)ds[k], sum);
        }
    }
    printf("delay accuracy: worst centroid error %.3g samples over 5 rates x 7 delays\n", worst);
}

/* Glide: speed limit, no overshoot, smooth speed, exact arrival, pitch ratio of the repeats = 1 - v. */
static void test_glide(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    for (int dir = 0; dir < 2; ++dir) {
        struct cfx_tape_q q;
        struct cfx_tape_st s;
        q_neutral(&q, mask);
        cfx_tape_set_glide(&q, 0.09f, 0.016f, 0.45f, rate);
        cfx_tape_st_clear(&s);
        memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
        float d0 = dir ? 30000.0f : 3000.0f, d1 = dir ? 3000.0f : 30000.0f;
        s.dt = (double)d0;
        s.d = (double)d0;
        float vmax = 0.0f, dv = 0.0f, vprev = 0.0f;
        double dprev = (double)d0;
        unsigned arrive = 0;
        int overshoot = 0, mono = 1;
        s.dt = (double)d1;
        for (unsigned i = 0; i < 6u * rate; ++i) {
            (void)cfx_tape_run(&s, line, mask, &q, 0.0f);
            if (cfx_absf((float)s.v) > vmax) vmax = cfx_absf((float)s.v);
            if (cfx_absf((float)(s.v - vprev)) > dv) dv = cfx_absf((float)(s.v - vprev));
            if ((d1 > d0 && s.d > (double)d1 + 1e-3) || (d1 < d0 && s.d < (double)d1 - 1e-3)) overshoot = 1;
            if ((d1 > d0 && s.d < dprev - 1e-9) || (d1 < d0 && s.d > dprev + 1e-9)) mono = 0;
            dprev = s.d;
            vprev = (float)s.v;
            if (!arrive && s.d == (double)d1) arrive = i;
        }
        printf("glide %s: %.0f -> %.0f samples, max speed %.3f (limit 0.45), max speed step %.2e, arrived after %.2f s\n", dir ? "down" : "up", (double)d0, (double)d1,
               (double)vmax, (double)dv, (double)arrive / (double)rate);
        CFX_T_CHECK(vmax <= 0.45f + 1e-6f && vmax > 0.445f, "glide speed %.4f against the limit 0.45 (a big move rides it)", (double)vmax);
        CFX_T_CHECK(!overshoot && mono, "glide overshoots or reverses");
        CFX_T_CHECK(arrive != 0u && arrive < 4u * rate, "glide did not arrive exactly (arrived at %u)", arrive);
        CFX_T_CHECK(dv < 0.45f * q.av * 1.0001f + 1e-7f, "speed jumps by %.3g per sample", (double)dv);
    }
}

/* Hold: ten minutes at 48 kHz stereo-equivalent (two cores), loop level constant, bit for bit. */
static void test_hold_ten_minutes(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    struct cfx_tape_q q;
    struct cfx_tape_st s;
    q_neutral(&q, mask);
    /* the real loop filter and saturator, so hold must bypass them to stay constant */
    q.a_hp = cfx_op_coef(90.0f, rate);
    q.a_lp = cfx_op_coef(5000.0f, rate);
    q.lim = 1.2f;
    q.lim_inv = 1.0f / 1.2f;
    q.dmax = (float)(mask - 4u);
    q.g = 0.7f;
    cfx_tape_set_glide(&q, 0.09f, 0.016f, 0.45f, rate);
    q.wow = 6.0f; /* wow on: hold must fade it out */
    q.flut = 0.8f;
    q.wow_inc = 0.6f / (float)rate;
    q.flut_inc = 6.8f / (float)rate;
    cfx_tape_st_clear(&s);
    memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
    s.dt = 17777.37; /* a fractional target: hold rounds it */
    s.d = s.dt;
    uint32_t rng = 5u;
    double ph = 0.0;
    float before_peak = 0.0f;
    double before_e = 0.0;
    for (unsigned i = 0; i < 3u * rate; ++i) { /* 3 s of music-ish input into the loop */
        ph += 220.0 / (double)rate;
        float x = 0.25f * cfx_rng_f(&rng);
        float y = cfx_tape_run(&s, line, mask, &q, x);
        if (i > 2u * rate) { before_e += (double)y * (double)y; if (cfx_absf(y) > before_peak) before_peak = cfx_absf(y); }
    }
    /* engage: hold ramps in over 40 ms, target rounded to an integer delay; the input keeps coming (it must be muted) */
    s.dt = floor(s.dt + 0.5);
    struct cfx_sm hs;
    cfx_sm_init(&hs, 0.0f, 0.04f, rate);
    cfx_sm_set(&hs, 1.0f);
    float peak_engage = 0.0f;
    double engage_e = 0.0;
    for (unsigned i = 0; i < 6u * rate; ++i) {
        q.hold = cfx_sm_step(&hs);
        ph += 220.0 / (double)rate;
        float x = 0.25f * cfx_rng_f(&rng);
        float y = cfx_tape_run(&s, line, mask, &q, x);
        if (i < rate) engage_e += (double)y * (double)y;
        if (cfx_absf(y) > peak_engage) peak_engage = cfx_absf(y);
    }
    CFX_T_CHECK(q.hold == 1.0f, "hold smoother did not reach exactly 1 (%.9g)", (double)q.hold);
    CFX_T_CHECK(s.d == s.dt, "frozen delay is not an exact integer (%.6f vs %.6f)", s.d, s.dt);
    double rms_before = sqrt(before_e / (double)rate), rms_engage = sqrt(engage_e / (double)rate);
    printf("hold engage: loop rms before %.4f, first second after engage %.4f (ratio %.3f); peaks %.4f -> %.4f\n", rms_before, rms_engage, rms_engage / rms_before, (double)before_peak,
           (double)peak_engage);
    CFX_T_CHECK(rms_engage < 1.1 * rms_before, "level surge when hold engages: rms %.4f vs %.4f", rms_engage, rms_before);
    /* ten minutes frozen: ten-second windows */
    double first_rms = -1.0, worst_dev = 0.0, last_rms = 0.0, first_dc = 0.0;
    float peak_all = 0.0f;
    const unsigned win = 27u * 17777u; /* a whole number of loop periods, about 10 s */
    for (unsigned w = 0; w < 60u; ++w) { /* 60 x 9.99 s = 10 minutes */
        double e = 0.0, dc = 0.0;
        for (unsigned i = 0; i < win; ++i) {
            ph += 220.0 / (double)rate;
            float x = 0.25f * cfx_rng_f(&rng);
            float y = cfx_tape_run(&s, line, mask, &q, x);
            e += (double)y * (double)y;
            dc += (double)y;
            if (cfx_absf(y) > peak_all) peak_all = cfx_absf(y);
        }
        double rms = sqrt(e / (double)win);
        if (first_rms < 0.0) { first_rms = rms; first_dc = dc / (double)win; }
        double dev = fabs(rms - first_rms) / first_rms;
        if (dev > worst_dev) worst_dev = dev;
        last_rms = rms;
    }
    printf("hold 10 min (%u windows of %.2f s): loop rms first window %.6f, last window %.6f, worst relative deviation %.3g, peak %.4f, dc %.2e\n", 60u, (double)win / (double)rate, first_rms, last_rms, worst_dev,
           (double)peak_all, first_dc);
    CFX_T_CHECK(worst_dev == 0.0, "hold changes the loop level over ten minutes (worst deviation %.3g)", worst_dev);
    CFX_T_CHECK(first_rms > 0.05, "frozen loop is silent (rms %.4f)", first_rms);
    /* release: no surge, then it decays */
    cfx_sm_set(&hs, 0.0f);
    float peak_rel = 0.0f;
    for (unsigned i = 0; i < 20u * rate; ++i) {
        q.hold = cfx_sm_step(&hs);
        float y = cfx_tape_run(&s, line, mask, &q, 0.0f);
        if (cfx_absf(y) > peak_rel) peak_rel = cfx_absf(y);
    }
    printf("hold release: peak %.4f (held peak %.4f)\n", (double)peak_rel, (double)peak_all);
    CFX_T_CHECK(peak_rel <= peak_all * 1.02f, "level surge when hold releases: %.4f over held %.4f", (double)peak_rel, (double)peak_all);
    float tail = 0.0f;
    for (unsigned i = 0; i < rate; ++i) {
        float y = cfx_tape_run(&s, line, mask, &q, 0.0f);
        if (cfx_absf(y) > tail) tail = cfx_absf(y);
    }
    CFX_T_CHECK(tail < 0.01f, "loop does not decay after hold release (%.4f after 21 s)", (double)tail);
}

/* Feedback at and beyond unity stays bounded; the self-oscillation level is limited by the saturator. */
static void test_stability(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    static const float gains[] = {0.9f, 1.0f, 1.04f, 1.1f, 2.0f, 5.0f, -1.05f, -3.0f};
    for (unsigned k = 0; k < sizeof gains / sizeof gains[0]; ++k) {
        struct cfx_tape_q q;
        struct cfx_tape_st s;
        q_neutral(&q, mask);
        q.a_hp = cfx_op_coef(90.0f, rate);
        q.a_lp = cfx_op_coef(5000.0f, rate);
        q.lim = 1.2f;
        q.lim_inv = 1.0f / 1.2f;
        q.g = gains[k];
        cfx_tape_st_clear(&s);
        memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
        s.dt = 11111.0;
        uint32_t rng = 9u + k;
        float peak = 0.0f, tail_peak = 0.0f;
        for (unsigned i = 0; i < 40u * rate; ++i) {
            float x = i < 4u * rate ? 0.8f * cfx_rng_f(&rng) : 0.0f;
            float y = cfx_tape_run(&s, line, mask, &q, x);
            CFX_T_CHECK(cfx_isfinite(y), "g=%.2f: non-finite output", (double)gains[k]);
            if (!cfx_isfinite(y)) return;
            if (cfx_absf(y) > peak) peak = cfx_absf(y);
            if (i > 38u * rate && cfx_absf(y) > tail_peak) tail_peak = cfx_absf(y);
        }
        printf("loop gain %+.2f: peak %.3f, level after 38 s of silence %.4f\n", (double)gains[k], (double)peak, (double)tail_peak);
        CFX_T_CHECK(peak < 1.3f, "g=%.2f: peak %.3f over the saturator ceiling", (double)gains[k], (double)peak);
        if (gains[k] <= 0.9f && gains[k] > 0.0f) CFX_T_CHECK(tail_peak < 1.0e-3f, "g=%.2f: does not decay", (double)gains[k]);
    }
}


/* The read is a four-point Hermite (Catmull-Rom) interpolation: a noise signal through a neutral core at fractional delays equals an
 * independently written Catmull-Rom evaluation (explicit weights), and differs clearly from a linear read. */
static void test_hermite_read(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    static const double ds[] = {17.25, 100.5, 1000.75, 4000.125, 20000.875} /* exact in float: the read floors a float delay */;
    for (unsigned k = 0; k < sizeof ds / sizeof ds[0]; ++k) {
        struct cfx_tape_q q;
        struct cfx_tape_st s2;
        q_neutral(&q, mask);
        cfx_tape_st_clear(&s2);
        memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
        s2.dt = ds[k];
        uint32_t rng = 11u + k;
        const unsigned total = 30000u;
        static float x[30000];
        double worst = 0.0, lin_dev = 0.0;
        for (unsigned n = 0; n < total; ++n) {
            x[n] = 0.5f * cfx_rng_f(&rng);
            float y = cfx_tape_run(&s2, line, mask, &q, x[n]);
            if (n < 21000u) continue;
            /* the tap reads before the sample of this step is written: the sample at delay m is x[n - m] */
            const unsigned i = (unsigned)ds[k];
            const double fr = ds[k] - (double)i, t = 1.0 - fr; /* t = 0 at the older sample (delay i + 1), 1 at the newer one (delay i) */
            const double p0 = (double)x[n - i - 2u], p1 = (double)x[n - i - 1u], p2 = (double)x[n - i], p3 = (double)x[n - i + 1u];
            const double w0 = -0.5 * t * t * t + t * t - 0.5 * t, w1 = 1.5 * t * t * t - 2.5 * t * t + 1.0, w2 = -1.5 * t * t * t + 2.0 * t * t + 0.5 * t, w3 = 0.5 * t * t * t - 0.5 * t * t;
            const double want = w0 * p0 + w1 * p1 + w2 * p2 + w3 * p3, lin = p1 + (p2 - p1) * t;
            if (fabs((double)y - want) > worst) worst = fabs((double)y - want);
            if (fabs((double)y - lin) > lin_dev) lin_dev = fabs((double)y - lin);
        }
        printf("hermite read d=%.2f: worst difference to an independent Catmull-Rom %.2e, largest difference to a linear read %.3f\n", ds[k], worst, lin_dev);
        CFX_T_CHECK(worst < 2.0e-6, "d=%.2f: the read is not the four-point Hermite (difference %.2e)", ds[k], worst);
        CFX_T_CHECK(lin_dev > 0.02, "d=%.2f: the read is indistinguishable from a linear one (%.3f)", ds[k], lin_dev);
    }
}

/* Glide against the analytic overdamped second-order response of the design constants (tau 90 ms, speed lag 16 ms): a small move
 * (never reaching the speed limit) follows y(t) = 1 - (p2 e^{-p1 t} - p1 e^{-p2 t}) / (p2 - p1); a large one rides the limit 0.45. */
static void test_glide_response(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    const double tau_g = 0.09, tau_v = 0.016;
    const double disc = sqrt(1.0 - 4.0 * tau_v / tau_g), p1 = (1.0 - disc) / (2.0 * tau_v), p2 = (1.0 + disc) / (2.0 * tau_v);
    struct cfx_tape_q q;
    struct cfx_tape_st s;
    q_neutral(&q, mask);
    cfx_tape_set_glide(&q, (float)tau_g, (float)tau_v, 0.45f, rate);
    cfx_tape_st_clear(&s);
    memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
    s.d = 3000.0;
    s.dt = 3300.0; /* 300 samples: the largest speed stays far below 0.45 */
    static const unsigned at_ms[] = {20u, 50u, 100u, 200u, 300u};
    unsigned k = 0;
    double vmax_seen = 0.0;
    for (unsigned i = 1; i <= 300u * rate / 1000u; ++i) {
        (void)cfx_tape_run(&s, line, mask, &q, 0.0f);
        if (fabs(s.v) > vmax_seen) vmax_seen = fabs(s.v);
        if (k < 5u && i == at_ms[k] * rate / 1000u) {
            const double t = (double)i / (double)rate, y = 1.0 - (p2 * exp(-p1 * t) - p1 * exp(-p2 * t)) / (p2 - p1), got = (s.d - 3000.0) / 300.0;
            printf("glide response at %u ms: %.4f of the move (analytic %.4f)\n", at_ms[k], got, y);
            CFX_T_CHECK(fabs(got - y) < 0.012, "glide at %u ms: %.4f of the move vs analytic %.4f", at_ms[k], got, y);
            ++k;
        }
    }
    CFX_T_CHECK(vmax_seen < 0.15, "a small move reached speed %.3f", vmax_seen);
    /* a large move rides the limit: 27000 samples at 0.45 take 1.25 s, plus the long approach at the end (measured 2.344 s to land) */
    cfx_tape_st_clear(&s);
    s.d = 3000.0;
    s.dt = 30000.0;
    unsigned arrive = 0;
    double vtop = 0.0;
    for (unsigned i = 0; i < 4u * rate && !arrive; ++i) {
        (void)cfx_tape_run(&s, line, mask, &q, 0.0f);
        if (s.v > vtop) vtop = s.v;
        if (s.d == s.dt) arrive = i;
    }
    printf("glide of 27000 samples: top speed %.4f, landed after %.3f s\n", vtop, (double)arrive / (double)rate);
    CFX_T_CHECK(vtop > 0.445 && vtop <= 0.4501, "glide top speed %.4f vs the limit 0.45", vtop);
    CFX_T_CHECK(arrive != 0u && (double)arrive / (double)rate > 2.2 && (double)arrive / (double)rate < 2.5, "glide landed after %.3f s, measured 2.344 s (1.25 s at the limit plus the approach)", (double)arrive / (double)rate);
}

/* The delay is clamped to [2, mask - 4]: an impulse read at an absurd target arrives at exactly those whole delays. */
static void test_clamps(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    static const double targets[2] = {1.0e9, 0.25};
    const unsigned want[2] = {mask - 4u, 2u};
    for (unsigned k = 0; k < 2u; ++k) {
        struct cfx_tape_q q;
        struct cfx_tape_st s2;
        q_neutral(&q, mask);
        cfx_tape_st_clear(&s2);
        memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
        s2.dt = targets[k];
        unsigned at = 0;
        float best = 0.0f;
        for (unsigned i = 0; i < mask + 8u; ++i) {
            float y = cfx_tape_run(&s2, line, mask, &q, i == 0u ? 1.0f : 0.0f);
            if (fabsf(y) > best) { best = fabsf(y); at = i; }
        }
        CFX_T_CHECK(at == want[k], "delay target %g: impulse arrived after %u samples, design %u", targets[k], at, want[k]);
    }
}

/* Loop filters and saturator against their design numbers: the high-pass corner (90 Hz here) gives the one-pole magnitude on sines, DC is
 * removed; with feedback above 1 the oscillation level is lim x sqrt(3 (1 - 1 / g)) of the cubic law (header comment). */
static void test_loop_filters_and_level(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    static const double fs[] = {45.0, 90.0, 180.0, 400.0};
    for (unsigned k = 0; k < 4u; ++k) {
        struct cfx_tape_q q;
        struct cfx_tape_st s2;
        q_neutral(&q, mask);
        q.a_hp = cfx_op_coef(90.0f, rate);
        cfx_tape_st_clear(&s2);
        memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
        s2.dt = 2000.0;
        double pk = 0.0;
        for (unsigned i = 0; i < 3u * rate; ++i) {
            float y = cfx_tape_run(&s2, line, mask, &q, 0.2f * (float)sin(6.283185307179586 * fs[k] * (double)i / (double)rate));
            if (i > 2u * rate && fabs((double)y) > pk) pk = fabs((double)y);
        }
        const double want = 0.2 * edj_loop_mag(fs[k], rate, 90.0, 1.0e9, 0.0);
        printf("loop high-pass 90 Hz at %.0f Hz: %.4f of the input, design %.4f\n", fs[k], pk / 0.2, want / 0.2);
        CFX_T_CHECK(fabs(pk - want) < 0.03 * want + 1e-4, "high-pass at %.0f Hz: amplitude %.4f vs design %.4f", fs[k], pk, want);
    }
    {
        struct cfx_tape_q q;
        struct cfx_tape_st s2;
        q_neutral(&q, mask);
        q.a_hp = cfx_op_coef(90.0f, rate);
        cfx_tape_st_clear(&s2);
        memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
        s2.dt = 2000.0;
        float y = 0.0f;
        for (unsigned i = 0; i < rate; ++i) y = cfx_tape_run(&s2, line, mask, &q, 0.5f);
        CFX_T_CHECK(fabsf(y) < 1.0e-4f, "loop high-pass leaves DC %.5f", (double)y);
    }
    static const float gains[] = {1.04f, 1.1f, 2.0f, 5.0f};
    for (unsigned k = 0; k < 4u; ++k) {
        struct cfx_tape_q q;
        struct cfx_tape_st s2;
        q_neutral(&q, mask);
        q.a_hp = cfx_op_coef(90.0f, rate);
        q.a_lp = cfx_op_coef(5000.0f, rate);
        q.lim = 1.2f;
        q.lim_inv = 1.0f / 1.2f;
        q.g = gains[k];
        cfx_tape_st_clear(&s2);
        memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
        s2.dt = 11111.0;
        uint32_t rng = 21u + k;
        float tail = 0.0f;
        double e = 0.0;
        unsigned cnt = 0;
        for (unsigned i = 0; i < 40u * rate; ++i) {
            float y = cfx_tape_run(&s2, line, mask, &q, i < 4u * rate ? 0.8f * cfx_rng_f(&rng) : 0.0f);
            if (i > 36u * rate) { if (fabsf(y) > tail) tail = fabsf(y); e += (double)y * (double)y; ++cnt; }
        }
        const double rms = sqrt(e / (double)cnt), g = (double)gains[k], cubic = 1.2 * sqrt(3.0 * (1.0 - 1.0 / g));
        printf("self-oscillation, loop gain %.2f: peak %.3f, rms %.3f (cubic law %.3f)\n", g, (double)tail, rms, cubic);
        /* the cubic-law estimate is lossless: the loop filters take some of it, so the measured rms stays below it */
        CFX_T_CHECK(tail > 0.0f && tail < 1.3f, "loop gain %.2f: tail peak %.3f", g, (double)tail);
        CFX_T_CHECK(rms < cubic * 1.05 + 1e-6, "loop gain %.2f: oscillation rms %.3f over the cubic-law estimate %.3f", g, rms, cubic);
        static const double measured[4] = {0.180, 0.454, 1.121, 1.183}; /* measured once with the real loop filters and ceiling 1.2 */
        CFX_T_CHECK(fabs(rms - measured[k]) < 0.10 * measured[k], "loop gain %.2f: oscillation rms %.3f vs the measured %.3f", g, rms, measured[k]);
    }
}

/* Wow and flutter: a 1 kHz sine through a core with a large wow (100 samples at 0.6 Hz) or flutter (20 samples at 6.8 Hz) is frequency
 * modulated by f0 x 2 pi f_mod depth / rate; measured on windowed zero crossings, with the position of the zero crossing of the deviation. */
static void test_wow_fm(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    for (unsigned which = 0; which < 2u; ++which) {
        struct cfx_tape_q q;
        struct cfx_tape_st s2;
        q_neutral(&q, mask);
        const double depth = which ? 20.0 : 100.0, fm = which ? 6.8 : 0.6;
        if (which) { q.flut = (float)depth; q.flut_inc = (float)(fm / (double)rate); }
        else { q.wow = (float)depth; q.wow_inc = (float)(fm / (double)rate); }
        cfx_tape_st_clear(&s2);
        memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
        s2.dt = 4000.0;
        const unsigned n = 3u * rate;
        for (unsigned i = 0; i < n; ++i) edj_aux[0][i] = cfx_tape_run(&s2, line, mask, &q, 0.3f * (float)sin(6.283185307179586 * 1000.0 * (double)i / (double)rate));
        const unsigned win = which ? rate / 50u : rate / 10u;
        double dmax_hz = 0.0, up = -1.0;
        double prev = 0.0;
        for (unsigned c = 6000u; c + win < n; c += win / 2u) {
            double fq = edj_freq(edj_aux[0], c, c + win, rate), dev = fq - 1000.0;
            if (fabs(dev) > dmax_hz) dmax_hz = fabs(dev);
            double centre = ((double)c + (double)win / 2.0) / (double)rate;
            if (!which && up < 0.0 && centre > 0.2 && prev < 0.0 && dev >= 0.0) up = centre;
            prev = dev;
        }
        const double peak = 1000.0 * 6.283185307179586 * fm * depth / (double)rate;
        printf("%s: peak frequency deviation %.2f Hz (design %.2f Hz)%s", which ? "flutter" : "wow", dmax_hz, peak, which ? "\n" : "");
        if (!which) printf(", deviation turns positive at %.3f s (design %.3f s)\n", up, 0.25 / fm);
        const double lossy = which ? 0.95 : 0.995; /* the window averages the modulation: sinc(f_mod win) */
        CFX_T_CHECK(fabs(dmax_hz - peak * lossy) < 0.06 * peak, "%s: peak frequency deviation %.2f Hz vs design %.2f", which ? "flutter" : "wow", dmax_hz, peak);
        if (!which) CFX_T_CHECK(fabs(up - 0.25 / fm) < 0.05, "wow: the deviation crosses zero at %.3f s, design %.3f (sweep rate)", up, 0.25 / fm);
    }
}


/* Hold gain law: at h = 0.25 the send is scaled by 1 - 2h = 0.5 and the loop gain is g + (1 - g) h^2 (rises slower than the input is
 * muted); a neutral core makes the echoes of an impulse exactly those numbers. At h = 0.5 the input is fully muted. The second low-pass
 * pole is the one-pole magnitude at its corner. */
static void test_hold_gain_law_and_lp2(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    for (unsigned k = 0; k < 2u; ++k) {
        struct cfx_tape_q q;
        struct cfx_tape_st s2;
        q_neutral(&q, mask);
        q.g = 0.5f;
        q.hold = k ? 0.5f : 0.25f;
        cfx_tape_st_clear(&s2);
        memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
        s2.dt = 1000.0;
        float e[4] = {0, 0, 0, 0};
        for (unsigned i = 0; i < 4001u; ++i) {
            float y = cfx_tape_run(&s2, line, mask, &q, i == 0u ? 1.0f : 0.0f);
            if (i == 1000u || i == 2000u || i == 3000u || i == 4000u) e[i / 1000u - 1u] = y;
        }
        const double h = (double)q.hold, g = 0.5 + 0.5 * h * h;
        if (k == 0u) {
            printf("hold gain law at h=0.25: echoes %.5f %.5f %.5f %.5f (design %.5f, ratio %.5f)\n", (double)e[0], (double)e[1], (double)e[2], (double)e[3], 0.5, g);
            CFX_T_CHECK(fabs((double)e[0] - 0.5) < 1e-4 && fabs((double)e[1] / (double)e[0] - g) < 1e-4 && fabs((double)e[2] / (double)e[1] - g) < 1e-4, "hold gain law: echoes %.5f %.5f %.5f, ratio design %.5f", (double)e[0], (double)e[1], (double)e[2], g);
        } else {
            CFX_T_CHECK(e[0] == 0.0f, "hold at 0.5: the input is not muted (%.5f)", (double)e[0]);
        }
    }
    struct cfx_tape_q q;
    struct cfx_tape_st s2;
    q_neutral(&q, mask);
    q.a_lp2 = cfx_op_coef(2000.0f, rate);
    cfx_tape_st_clear(&s2);
    memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
    s2.dt = 500.0;
    double pk = 0.0;
    for (unsigned i = 0; i < rate; ++i) {
        float y = cfx_tape_run(&s2, line, mask, &q, 0.2f * (float)sin(6.283185307179586 * 2000.0 * (double)i / (double)rate));
        if (i > rate / 2u && fabs((double)y) > pk) pk = fabs((double)y);
    }
    const double want = 0.2 * edj_loop_mag(2000.0, rate, 1.0e-3, 1.0e9, 2000.0);
    CFX_T_CHECK(fabs(pk - want) < 0.03 * want, "second low-pass at its corner: amplitude %.4f vs design %.4f", pk, want);
}

/* Wow off is exact; wow on moves the delay; hold fades it. Input guards. */
static void test_wow_and_guards(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    struct cfx_tape_q q;
    struct cfx_tape_st a, b;
    static float line2[CFX_TAPE_LONG_LEN];
    q_neutral(&q, mask);
    cfx_tape_st_clear(&a);
    cfx_tape_st_clear(&b);
    memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
    memset(line2, 0, ((size_t)mask + 1u) * sizeof(float));
    a.dt = b.dt = 4000.5;
    struct cfx_tape_q qw = q;
    qw.wow = 5.0f;
    qw.wow_inc = 0.6f / (float)rate;
    float dmax = 0.0f;
    uint32_t rng = 3u;
    for (unsigned i = 0; i < rate; ++i) {
        float x = cfx_rng_f(&rng);
        float y0 = cfx_tape_run(&a, line, mask, &q, x);
        float y1 = cfx_tape_run(&b, line2, mask, &qw, x);
        if (fabsf(y0 - y1) > dmax) dmax = fabsf(y0 - y1);
    }
    CFX_T_CHECK(dmax > 0.1f, "wow does not modulate the delay (difference %.3f)", (double)dmax);
    /* hold = 1: wow ignored, bit-exact with the unmodulated loop */
    cfx_tape_st_clear(&a);
    cfx_tape_st_clear(&b);
    memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
    memset(line2, 0, ((size_t)mask + 1u) * sizeof(float));
    a.dt = b.dt = 4000.0;
    q.hold = qw.hold = 1.0f;
    q.g = qw.g = 1.0f;
    float dm = 0.0f;
    for (unsigned i = 0; i < rate; ++i) {
        float x = cfx_rng_f(&rng);
        float y0 = cfx_tape_run(&a, line, mask, &q, x);
        float y1 = cfx_tape_run(&b, line2, mask, &qw, x);
        if (fabsf(y0 - y1) > dm) dm = fabsf(y0 - y1);
    }
    CFX_T_CHECK(dm == 0.0f, "hold does not remove wow (difference %.3g)", (double)dm);
    /* a NaN or inf in the send is cleaned by the line write and does not live on in the loop */
    cfx_tape_st_clear(&a);
    memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
    q.hold = 0.0f;
    q.g = 0.9f;
    a.dt = 2000.0;
    (void)cfx_tape_run(&a, line, mask, &q, (float)NAN);
    (void)cfx_tape_run(&a, line, mask, &q, (float)INFINITY);
    float worst = 0.0f;
    for (unsigned i = 0; i < 10000u; ++i) {
        float y = cfx_tape_run(&a, line, mask, &q, 0.0f);
        CFX_T_CHECK(cfx_isfinite(y), "NaN / inf lives on in the loop");
        if (!cfx_isfinite(y)) return;
        if (cfx_absf(y) > worst) worst = cfx_absf(y);
    }
    CFX_T_CHECK(worst == 0.0f, "NaN send left residue %.3g in the loop", (double)worst);
    /* input guard, expectations written from the contract: NaN 0, |x| <= 64 bit for bit, larger or infinite clamps to +-64, denormal 0 */
    CFX_T_CHECK(cfx_tape_in((float)NAN) == 0.0f && cfx_tape_in(0.25f) == 0.25f, "input guard: NaN or ordinary value");
    CFX_T_CHECK(cfx_tape_in((float)INFINITY) == 64.0f && cfx_tape_in(-(float)INFINITY) == -64.0f, "input guard: infinity must clamp to +-64");
    CFX_T_CHECK(cfx_tape_in(1.0e30f) == 64.0f && cfx_tape_in(-1.0e30f) == -64.0f && cfx_tape_in(64.5f) == 64.0f, "input guard: huge values must clamp to +-64");
    CFX_T_CHECK(cfx_tape_in(64.0f) == 64.0f && cfx_tape_in(-63.999f) == -63.999f && cfx_tape_in(1.0e-40f) == 0.0f, "input guard: values up to 64 pass, denormals read 0");
    CFX_T_CHECK(cfx_tape_send_in(1.0e30f) == 8.0f && cfx_tape_send_in(-1.0e30f) == -8.0f, "send clamp");
}

/* ---- mutation-hardening tests: models written from the header comment of cfx_tape.h, never read from the code ---- */

/* Wow and flutter add: d(i) = dt + wow sin(2 pi f_w i / rate) + flut sin(2 pi f_f i / rate), both phases 0 at the start. A ramp in the line makes the
 * tap an exact readout of the delay (a four-point Hermite read reproduces a line), so the delay is measured in samples, signs and phases included. */
static void test_wow_flutter_sum(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    static const float slope = 1.0e-4f;
    static const double depths[4][2] = {{3.0, 2.0}, {3.0, 0.0}, {0.0, 2.0}, {5.0, 1.5}};
    for (unsigned k = 0; k < 4u; ++k) {
        struct cfx_tape_q q;
        struct cfx_tape_st s;
        q_neutral(&q, mask);
        q.wow = (float)depths[k][0];
        q.flut = (float)depths[k][1];
        q.wow_inc = (float)(0.7 / (double)rate);
        q.flut_inc = (float)(7.0 / (double)rate);
        cfx_tape_st_clear(&s);
        memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
        s.dt = 2000.0;
        double worst = 0.0;
        for (unsigned i = 0; i < 14000u; ++i) {
            const float y = cfx_tape_run(&s, line, mask, &q, slope * (float)i);
            if (i < 2100u) continue;
            const double d_meas = (double)i - (double)y / (double)slope;
            const double d_model = 2000.0 + depths[k][0] * sin(6.283185307179586 * 0.7 * (double)i / (double)rate) + depths[k][1] * sin(6.283185307179586 * 7.0 * (double)i / (double)rate);
            if (fabs(d_meas - d_model) > worst) worst = fabs(d_meas - d_model);
        }
        printf("wow %.1f + flutter %.1f samples: delay follows the sum of the two sines to %.4f samples\n", depths[k][0], depths[k][1], worst);
        CFX_T_CHECK(worst < 0.03, "wow %.1f + flutter %.1f: the delay leaves d + wow sin + flutter sin by %.4f samples", depths[k][0], depths[k][1], worst);
    }
}

/* A partial hold (0 < h < 1) against a double-precision model of the loop written from the header comment: the send is muted by 1 - 2h, the
 * feedback path crosses linearly from the filtered tap to the raw tap, the loop gain is g + (1 - g) h^2; the returned wet tap stays the filtered one.
 * Filters are on (80 Hz high-pass, two low-passes), so a wrong crossfade weight shows. */
static void test_hold_partial_model(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    static const float hs[] = {0.1f, 0.25f, 0.4f, 0.5f, 0.75f, 0.9f};
    enum { D = 100, N = 4000 };
    static double mb[N];
    for (unsigned k = 0; k < sizeof hs / sizeof hs[0]; ++k) {
        struct cfx_tape_q q;
        struct cfx_tape_st s;
        q_neutral(&q, mask);
        q.g = 0.6f;
        q.a_hp = cfx_op_coef(80.0f, rate);
        q.a_lp = cfx_op_coef(3000.0f, rate);
        q.a_lp2 = cfx_op_coef(5000.0f, rate);
        cfx_tape_st_clear(&s);
        memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
        s.dt = (double)D;
        uint32_t rng = 17u;
        double hp = 0.0, lp = 0.0, lp2 = 0.0, worst = 0.0;
        for (unsigned i = 0; i < N; ++i) {
            /* 30 samples of noise go in with the loop open (h = 0); then h jumps to its value (the loop is loaded, so h >= 0.5 is tested too) */
            const double h = i < 30u ? 0.0 : (double)hs[k], g = (double)q.g + (1.0 - (double)q.g) * h * h, mute = 1.0 - 2.0 * h > 0.0 ? 1.0 - 2.0 * h : 0.0;
            q.hold = (float)h;
            const float send = i < 30u ? 0.25f * cfx_rng_f(&rng) : 0.0f;
            const float y = cfx_tape_run(&s, line, mask, &q, send);
            const double tap = i >= (unsigned)D ? mb[i - D] : 0.0;
            hp += (double)q.a_hp * (tap - hp);
            lp += (double)q.a_lp * (tap - hp - lp);
            lp2 += (double)q.a_lp2 * (lp - lp2);
            const double fbv = lp2 + (tap - lp2) * h;
            mb[i] = (double)send * mute + fbv * g;
            if (fabs((double)y - lp2) > worst) worst = fabs((double)y - lp2);
        }
        printf("partial hold h=%.2f: wet tap follows the model to %.3g\n", (double)hs[k], worst);
        CFX_T_CHECK(worst < 2.0e-5, "partial hold h=%.2f: the loop leaves the design model by %.3g", (double)hs[k], worst);
    }
}

/* Wow and flutter fade out linearly with HOLD: the delay is dt + (1 - h) (wow sin + flutter sin). An impulse sent in at sample 0 (muted to 1 - 2h by
 * the hold) comes back where i - d(i) = 0; the model solves that by fixed-point iteration and the peak of the echo must be within 1.5 samples. */
static void test_wow_fade_with_hold(void) {
    const unsigned rate = 48000u;
    uint32_t mask = cfx_tape_mask_for(rate, 1.0f, CFX_TAPE_LONG_LEN);
    static const float hs[] = {0.0f, 0.1f, 0.2f, 0.3f, 0.4f};
    for (unsigned which = 0; which < 2u; ++which) {
        for (unsigned k = 0; k < sizeof hs / sizeof hs[0]; ++k) {
            struct cfx_tape_q q;
            struct cfx_tape_st s;
            q_neutral(&q, mask);
            const double depth = which ? 40.0 : 400.0, fm = which ? 7.0 : 0.7, D = which ? 2500.0 : 3000.0;
            if (which) { q.flut = (float)depth; q.flut_inc = (float)(fm / (double)rate); }
            else { q.wow = (float)depth; q.wow_inc = (float)(fm / (double)rate); }
            q.hold = hs[k];
            cfx_tape_st_clear(&s);
            memset(line, 0, ((size_t)mask + 1u) * sizeof(float));
            s.dt = D;
            unsigned at = 0;
            float best = 0.0f;
            for (unsigned i = 0; i < 4500u; ++i) {
                const float y = cfx_tape_run(&s, line, mask, &q, i == 0u ? 1.0f : 0.0f);
                if (i > 100u && fabsf(y) > best) { best = fabsf(y); at = i; }
            }
            double istar = D;
            for (int it = 0; it < 60; ++it) istar = D + (1.0 - (double)hs[k]) * depth * sin(6.283185307179586 * fm * istar / (double)rate);
            printf("%s fade with hold h=%.1f: echo peak at %u, model %.2f\n", which ? "flutter" : "wow", (double)hs[k], at, istar);
            CFX_T_CHECK(best > 0.0f && fabs((double)at - istar) < 1.5, "%s with hold %.1f: the echo comes back at sample %u, design %.2f ((1 - h) fade)", which ? "flutter" : "wow", (double)hs[k], at, istar);
        }
    }
}

int main(void) {
    test_mask();
    test_delay_accuracy();
    test_glide();
    test_hermite_read();
    test_glide_response();
    test_clamps();
    test_loop_filters_and_level();
    test_wow_fm();
    test_hold_gain_law_and_lp2();
    test_hold_ten_minutes();
    test_stability();
    test_wow_and_guards();
    test_wow_flutter_sum();
    test_hold_partial_model();
    test_wow_fade_with_hold();
    return cfx_t_done("test_cfx_tape");
}
