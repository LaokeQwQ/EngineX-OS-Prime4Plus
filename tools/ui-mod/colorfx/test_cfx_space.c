#define _POSIX_C_SOURCE 200809L
/* Space tests: the conformance suite, then the effect's own checks with numbers (see cfx_rs_testkit.h). Set CFX_LISTEN_DIR to
 * write the 48 kHz listening renders. */
#include "cfx_rs_testkit.h"

/* design RT60 of a colour code (the size is the distance from the centre band): 0.45 s, 3 s, 14 s, geometric in between (params/space.md) */
static double sp_rt_of_code(int code) { return rs_ref_rt(rs_ref_distance(code), 0.45, 3.0, 14.0); }

/* ---- independent expectations: the delay tables of params/space.md, written out here, not read from cfx_space.h ---- */
struct ref_table { unsigned rate; unsigned comb[2][8]; unsigned ap[2][4]; };
static const struct ref_table ref_tables[4] = {
    {44100u, {{797, 1031, 1277, 1511, 1867, 2267, 2671, 3079}, {839, 1091, 1319, 1571, 1931, 2333, 2729, 3163}}, {{223, 347, 499, 659}, {251, 367, 479, 683}}},
    {48000u, {{859, 1123, 1381, 1637, 2039, 2459, 2909, 3347}, {919, 1187, 1439, 1709, 2099, 2521, 2963, 3433}}, {{241, 373, 547, 719}, {269, 397, 521, 743}}},
    {88200u, {{1579, 2063, 2531, 3011, 3733, 4507, 5347, 6151}, {1693, 2179, 2647, 3163, 3847, 4637, 5441, 6287}}, {{449, 683, 1009, 1319}, {487, 727, 953, 1361}}},
    {96000u, {{1721, 2237, 2767, 3299, 4073, 4909, 5813, 6691}, {1831, 2371, 2879, 3433, 4201, 5051, 5923, 6841}}, {{487, 739, 1087, 1429}, {541, 787, 1039, 1481}}},
};
static const double ref_ap_g[4] = {0.70, 0.66, 0.60, 0.55};

/* The tables in the code are the documented ones; the lengths of a rate that is not in a table follow from the base table; all four tables
 * describe the same network in seconds (within 1.5 % per entry, the rounding to a prime). */
static void test_space_tables(void) {
    for (unsigned t = 0; t < 4u; ++t) {
        CFX_T_CHECK(cfx_sp_tables[t].rate == ref_tables[t].rate, "space: table %u has rate %u", t, cfx_sp_tables[t].rate);
        for (unsigned ch = 0; ch < 2u; ++ch) {
            for (unsigned i = 0; i < 8u; ++i)
                CFX_T_CHECK(cfx_sp_tables[t].comb[ch][i] == ref_tables[t].comb[ch][i], "space: %u Hz comb %u/%u is %u, the design table says %u", ref_tables[t].rate, ch, i,
                            cfx_sp_tables[t].comb[ch][i], ref_tables[t].comb[ch][i]);
            for (unsigned k = 0; k < 4u; ++k)
                CFX_T_CHECK(cfx_sp_tables[t].ap[ch][k] == ref_tables[t].ap[ch][k], "space: %u Hz all-pass %u/%u is %u, the design table says %u", ref_tables[t].rate, ch, k,
                            cfx_sp_tables[t].ap[ch][k], ref_tables[t].ap[ch][k]);
        }
    }
    for (unsigned ch = 0; ch < 2u; ++ch) {
        for (unsigned i = 0; i < 8u; ++i) {
            double mean = 0.0;
            for (unsigned t = 0; t < 4u; ++t) mean += (double)ref_tables[t].comb[ch][i] / ref_tables[t].rate / 4.0;
            for (unsigned t = 0; t < 4u; ++t) {
                double s = (double)cfx_sp_tables[t].comb[ch][i] / cfx_sp_tables[t].rate;
                CFX_T_CHECK(fabs(s / mean - 1.0) < 0.015, "space: comb %u/%u is %.3f ms at %u Hz against %.3f ms on average", ch, i, 1e3 * s, cfx_sp_tables[t].rate, 1e3 * mean);
            }
        }
        for (unsigned k = 0; k < 4u; ++k) {
            double mean = 0.0;
            for (unsigned t = 0; t < 4u; ++t) mean += (double)ref_tables[t].ap[ch][k] / ref_tables[t].rate / 4.0;
            for (unsigned t = 0; t < 4u; ++t) {
                double s = (double)cfx_sp_tables[t].ap[ch][k] / cfx_sp_tables[t].rate;
                CFX_T_CHECK(fabs(s / mean - 1.0) < 0.03, "space: all-pass %u/%u is %.3f ms at %u Hz against %.3f ms on average", ch, k, 1e3 * s, cfx_sp_tables[t].rate, 1e3 * mean);
            }
        }
    }
    /* what prepare() loads at the table rates, and at rates that scale a base table */
    static const unsigned rates[] = {44100u, 48000u, 88200u, 96000u, 22050u, 32000u, 64000u, 80000u};
    for (unsigned k = 0; k < 8u; ++k) {
        struct cfx_processor *p = cfx_t_make(CFX_SPACE, 2, rates[k], 2u);
        if (!p) return;
        struct cfx_space *s = (struct cfx_space *)p;
        const struct ref_table *b = &ref_tables[rates[k] >= 66150u ? 2 : 0];
        for (unsigned t = 0; t < 4u; ++t)
            if (ref_tables[t].rate == rates[k]) b = &ref_tables[t];
        for (unsigned ch = 0; ch < 2u; ++ch) {
            for (unsigned i = 0; i < 8u; ++i) {
                unsigned want = b->rate == rates[k] ? b->comb[ch][i] : rs_ref_prime((unsigned)floor((double)b->comb[ch][i] * rates[k] / b->rate + 0.5));
                CFX_T_CHECK(s->clen[ch][i] == want, "space %u Hz: comb %u/%u loaded as %u, design %u", rates[k], ch, i, s->clen[ch][i], want);
            }
            for (unsigned a = 0; a < 4u; ++a) {
                unsigned want = b->rate == rates[k] ? b->ap[ch][a] : rs_ref_prime((unsigned)floor((double)b->ap[ch][a] * rates[k] / b->rate + 0.5));
                CFX_T_CHECK(s->apl[ch][a] == want, "space %u Hz: all-pass %u/%u loaded as %u, design %u", rates[k], ch, a, s->apl[ch][a], want);
            }
        }
        CFX_T_CHECK(fabs((double)s->depth - 0.0003 * rates[k]) < 1.0e-3, "space %u Hz: modulation depth %.3f samples, design %.3f (0.3 ms)", rates[k], (double)s->depth,
                    0.0003 * rates[k]);
    }
}

/* Per-table impulse responses. One comb at a time is isolated inside a running processor (its input weight 1, the others 0, no feedback, no
 * input low cut, no all-pass modulation): the response is one pulse, delayed by the comb length, through the four series all-passes, which a
 * double-precision model written from params/space.md predicts sample for sample (w[n] = x[n] + g w[n-D], y[n] = w[n-D] - g w[n]). Silence before
 * the pulse and the first sample at exactly delay + 1 prove the comb lengths of every table, channel and comb; the match of the whole
 * response proves the all-pass lengths and gains. */
static void test_space_table_impulses(void) {
    enum { NIR = 16384 };
    static double ref[NIR], w[4][NIR];
    for (unsigned t = 0; t < 4u; ++t) {
        const unsigned rate = ref_tables[t].rate;
        for (unsigned iso = 0; iso < 8u; ++iso) {
            struct cfx_processor *p = cfx_t_make(CFX_SPACE, 2, rate, 2u);
            if (!p) return;
            struct cfx_space *s = (struct cfx_space *)p;
            cfx_set_parameter(p, CFX_P_COLOR, rs_code(200));
            cfx_set_parameter(p, CFX_P_PARAM, rs_code(127));
            static float zin[2][NIR], zout[2][NIR];
            memset(zin, 0, sizeof zin);
            const float *ip[2] = {zin[0], zin[1]};
            float *op[2] = {zout[0], zout[1]};
            cfx_process(p, ip, op, rate / 500u + 1u); /* wakes the processor, designs the coefficients and lets the 2 ms pass in which it starts */
            CFX_T_CHECK(s->idle == 0u, "space %u Hz: the processor did not wake", rate);
            for (unsigned ch = 0; ch < 2u; ++ch)
                for (unsigned i = 0; i < 8u; ++i) {
                    s->cin[ch][i] = i == iso ? 1.0f : 0.0f;
                    s->cg[ch][i] = 0.0f;
                }
            s->a_hp = 0.0f;
            s->depth = 0.0f;
            memset(zin, 0, sizeof zin);
            zin[0][0] = zin[1][0] = 1.0f; /* (behind the first 2 ms) both channels, so both sides carry the same unit pulse (the send gain is a common factor) */
            cfx_process(p, ip, op, NIR);
            for (unsigned ch = 0; ch < 2u; ++ch) {
                float *y = zout[ch];
                y[0] = 0.0f; /* the dry impulse */
                unsigned first = 0;
                while (first < NIR && y[first] == 0.0f) ++first;
                unsigned want = ref_tables[t].comb[ch][iso]; /* index in this call: the impulse is at index 0 */
                CFX_T_CHECK(first == want, "space %u Hz: comb %u/%u first sounds %u samples after the impulse, the design table gives %u", rate, ch, iso, first, want);
                /* reference: unit pulse at `want` through the four all-passes */
                for (unsigned i = 0; i < NIR; ++i) ref[i] = i == want ? 1.0 : 0.0;
                for (unsigned k = 0; k < 4u; ++k) {
                    unsigned D = ref_tables[t].ap[ch][k];
                    for (unsigned i = 0; i < NIR; ++i) {
                        double wi = ref[i] + ref_ap_g[k] * (i >= D ? w[k][i - D] : 0.0);
                        w[k][i] = wi;
                        ref[i] = (i >= D ? w[k][i - D] : 0.0) - ref_ap_g[k] * wi;
                    }
                }
                double sxy = 0.0, sxx = 0.0;
                for (unsigned i = 1; i < NIR; ++i) { sxy += ref[i] * (double)y[i]; sxx += ref[i] * ref[i]; }
                double scale = sxy / sxx, num = 0.0, den = 0.0;
                for (unsigned i = 1; i < NIR; ++i) {
                    double e = (double)y[i] - scale * ref[i];
                    num += e * e;
                    den += (double)y[i] * y[i];
                }
                double rel = sqrt(num / (den + 1e-300));
                CFX_T_CHECK(den > 0.0 && rel < 2.0e-4, "space %u Hz: comb %u/%u response differs from the all-pass model by %.3g (relative rms)", rate, ch, iso, rel);
                CFX_T_CHECK(scale > 0.01, "space %u Hz: comb %u/%u response scale %.3g", rate, ch, iso, scale);
            }
        }
    }
}

/* fingerprints of the renders in cfx_rs_testkit.h (rs_gold_cases order), measured on aarch64 and armhf (equal); CFX_PRINT_GOLDEN=1 prints new ones */
static const unsigned long long golden[RS_GOLDEN_N] = {
    0x6c49b9b8916c5d90ull, 0xdc6fb04fd1a85a60ull, 0x47f1398707366928ull, 0xd3c03de135a256b1ull, 0x69f0822655453a2bull, 0xef79d8eccb4c58d9ull,
    0xe708469686d83f0eull, 0x844a1ca3fb1ce6e4ull, 0xc25e7cd403f0e509ull, 0x6c70ecaa55a12e7eull, 0xe45ca84586b36899ull, 0x6100bf190aa25421ull,
    0x8dd34c700498b861ull, 0x6dd31b00e4f8c824ull, 0xe823c6ba55c6e9c5ull,
};

static uint32_t wk_idle(const struct cfx_processor *p) { return ((const struct cfx_space *)p)->idle; }
static uint32_t wk_filled(const struct cfx_processor *p) { return ((const struct cfx_space *)p)->fill == CFX_RS_FILLED; }
static void wk_wipe(struct cfx_processor *p) { cfx_sp_wipe((struct cfx_space *)p); }
static void wk_hold(struct cfx_processor *p) { ((struct cfx_space *)p)->quiet_blocks = 0u; }

int main(void) {
    struct rs_cfg c = {CFX_SPACE, "space", 190, 14.0f};
    struct cfx_t_opts o = cfx_t_opts_default();
    o.neutral_centre = 1;
    o.neutral_tol = 0.0f;
    o.tail_seconds = 40.0f;
    o.tail_floor = 1.0e-5f;
    cfx_t_conformance(CFX_SPACE, &o);
    printf("space struct: %zu bytes\n", sizeof(struct cfx_space));

    /* the tables: lengths are primes and fit the pool */
    for (unsigned t = 0; t < 4u; ++t) {
        unsigned total = 0;
        for (unsigned ch = 0; ch < 2u; ++ch)
            for (unsigned i = 0; i < CFX_SP_COMBS; ++i) {
                unsigned l = cfx_sp_tables[t].comb[ch][i];
                total += l;
                CFX_T_CHECK(cfx_rs_next_prime(l) == l, "table %u: comb length %u is not prime", cfx_sp_tables[t].rate, l);
            }
        CFX_T_CHECK(total <= CFX_SP_POOL, "table %u: %u comb samples over the pool %u", cfx_sp_tables[t].rate, total, CFX_SP_POOL);
    }

    test_space_tables();
    test_space_table_impulses();
    rs_test_hostile(&c);
    rs_test_golden(&c, golden);
    rs_test_neutral(&c);
    rs_test_curve(&c);
    rs_test_clicks(&c);
    rs_test_tail(&c, sp_rt_of_code(c.wet_color));
    /* RT60 against the colour code at the four table rates */
    static const int codes[] = {130, 150, 175, 200};
    for (unsigned k = 0; k < 4u; ++k) rs_test_rt(&c, codes[k], 127, sp_rt_of_code(codes[k]), 0.12, 0.06);
    /* size grows with the control: decay, wet level */
    {
        const unsigned rate = 48000u;
        double prev = 0.0;
        static const int cc[] = {132, 150, 180, 215, 255};
        for (unsigned k = 0; k < 5u; ++k) {
            unsigned n = RS_N;
            rs_impulse(CFX_SPACE, rate, cc[k], 127, n);
            double rt = rs_rt60(rs_ir[0], n, rate / 20u, rate, 0), e = 0.0;
            for (unsigned i = 0; i < n; ++i) e += (double)rs_ir[0][i] * rs_ir[0][i];
            printf("space size code %3d: broadband RT60 %.2f s, wet energy of the impulse response %.1f dB, design low-band RT60 %.2f s\n", cc[k], rt, 10.0 * log10(e),
                   sp_rt_of_code(cc[k]));
            CFX_T_CHECK(rt > prev, "space: decay does not grow with the control (code %d: %.2f s)", cc[k], rt);
            prev = rt;
        }
        CFX_T_CHECK(prev > 4.0, "space: the largest space decays in only %.2f s", prev);
    }
    /* Space is bigger and more washy than the Reverb at the same colour code, and ducks the dry */
    {
        const unsigned rate = 48000u;
        unsigned n = RS_N;
        rs_impulse(CFX_SPACE, rate, 255, 127, n);
        double rt_sp = rs_rt60(rs_ir[0], n, rate / 20u, rate, 0);
        rs_impulse(CFX_REVERB, rate, 255, 127, n);
        double rt_rv = rs_rt60(rs_ir[0], n, rate / 20u, rate, 0);
        printf("space against reverb at colour 255, PARAM centre: RT60 %.2f s against %.2f s\n", rt_sp, rt_rv);
        CFX_T_CHECK(rt_sp > 3.0 * rt_rv, "space is not clearly larger than reverb (%.2f s against %.2f s)", rt_sp, rt_rv);
        double dg[3];
        static const int dcodes[3] = {140, 190, 255};
        cfx_t_gen_noise(rs_x[0], 3000u, 0.3f, 5u);
        for (unsigned k = 0; k < 3u; ++k) {
            struct cfx_t_ev ev[1] = {{0, CFX_P_COLOR, rs_code(dcodes[k])}};
            rs_run(CFX_SPACE, rate, 2u, rs_x[0], rs_x[0], rs_y[0], rs_y[1], 3000u, ev, 1u);
            double sxy = 0.0, sxx = 0.0;
            for (unsigned i = 0; i < 500u; ++i) {
                sxy += (double)rs_y[0][i] * rs_x[0][i];
                sxx += (double)rs_x[0][i] * rs_x[0][i];
            }
            dg[k] = sxy / sxx;
        }
        printf("space dry gain at colour 140 / 190 / 255: %.3f %.3f %.3f\n", dg[0], dg[1], dg[2]);
        CFX_T_CHECK(dg[0] > dg[1] && dg[1] > dg[2] && dg[2] > 0.3 && dg[0] > 0.95, "space: the dry does not duck smoothly as the space grows");
    }
    /* PARAM shapes the tail brightness: high-band decay grows with PARAM, the low band stays */
    {
        const unsigned rate = 48000u;
        unsigned n = rate * 12u;
        double lo[2], hi[2];
        static const int pc[2] = {20, 235};
        for (unsigned k = 0; k < 2u; ++k) {
            rs_impulse(CFX_SPACE, rate, 190, pc[k], n);
            lo[k] = rs_rt60(rs_ir[0], n, rate / 20u, rate, 1);
            hi[k] = rs_rt60(rs_ir[0], n, rate / 20u, rate, 2);
        }
        printf("space PARAM 20 / 235 at colour 190: low band %.2f / %.2f s, high band %.2f / %.2f s\n", lo[0], lo[1], hi[0], hi[1]);
        CFX_T_CHECK(hi[1] > 1.5 * hi[0], "space: PARAM does not brighten the tail (%.2f s against %.2f s)", hi[1], hi[0]);
        CFX_T_CHECK(fabs(lo[1] / lo[0] - 1.0) < 0.1, "space: PARAM changes the low-band decay (%.2f s against %.2f s)", lo[1], lo[0]);
    }
    /* rates that are not in the tables scale a base table and keep the decay time */
    {
        static const unsigned odd[] = {22050u, 32000u, 64000u, 80000u};
        for (unsigned k = 0; k < 4u; ++k) {
            unsigned n = (unsigned)(odd[k] * 8.0);
            rs_impulse(CFX_SPACE, odd[k], 175, 127, n);
            double rt = rs_rt60(rs_ir[0], n, odd[k] / 20u, odd[k], 1), want = sp_rt_of_code(175);
            printf("space at %u Hz (scaled table): low-band RT60 %.2f s (design %.2f s)\n", odd[k], rt, want);
            CFX_T_CHECK(fabs(rt / want - 1.0) < 0.12, "space %u Hz: RT60 %.2f s against %.2f s", odd[k], rt, want);
        }
    }
    rs_test_texture(&c, 150, 127, 0.55, 0.92);
    rs_test_channels(&c);
    rs_test_reset(&c);
    static const struct rs_wake_ops wake_ops = {wk_idle, wk_filled, wk_wipe, wk_hold};
    rs_test_wake(&c, &wake_ops);
    rs_test_stability(&c);
    rs_test_cpu(&c, "colour and PARAM at maximum, 16 combs and 8 all-passes");
    const char *dir = getenv("CFX_LISTEN_DIR");
    static const struct rs_render extra[] = {{"param-dark", 200, 20}, {"param-bright", 200, 235}, {"left-mid", 40, 127}, {"right-mid", 215, 127}, {"small-room", 140, 127}};
    rs_test_renders(&c, dir && *dir ? dir : NULL, extra, 5u);
    return cfx_t_done("test_cfx_space");
}
