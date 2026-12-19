/* cfx_compare: differential metrics between a reference render and ours.
 *
 *   cfx_compare REF.wav OURS.wav [options]        compare
 *   cfx_compare --info FILE.wav [--from S --to S] statistics of one file (JSON on stdout)
 *
 * Alignment: ours is compared against the reference at the integer lag k (samples) found by cross-correlation (FFT, summed over
 * channels, +-max-lag, parabolic sub-sample refinement reported as lag_frac). k > 0 means ours is DELAYED by k samples relative to
 * the reference: ref[n] is compared with ours[n + k]. Samples outside either file count as zero, so a truncated tail shows up as
 * residual. --lag N forces k (no estimation).
 *
 * Metrics (all computed on the aligned region, from --from seconds on; units in the JSON keys):
 *   lag / lag_frac        samples, see above (needs signal in both files; 0 if either is silent)
 *   lag_ref_in / lag_ours_in   (--input IN.wav) the same estimate of each file against the input: absolute latency
 *   first_sample_diff     max over channels |ref[0] - ours[k]|; first_active_ref/ours: first sample index above 1e-6
 *   gain_db               20 log10 |g|, g = sum(ref*ours)/sum(ref*ref) (least-squares gain of ours relative to ref); polarity = sign(g)
 *   rms_res_dbfs          RMS of (ours - ref), dB re full scale; peak_res: max |ours - ref| (linear) and peak_res_dbfs
 *   null_db               10 log10( sum (ours-ref)^2 / sum ref^2 ): the null-test residual relative to the reference (-300 when exact)
 *   tail: last_above_ref/ours   time (s) of the last 1 ms window whose peak exceeds --tail-floor (default -90 dBFS)
 *         tail_dur_ref/ours     last_above minus the input end (--input-end S, or the last active sample of --input), else null
 *         tail_diff             |last_above_ours - last_above_ref| (s)
 *         tail_res              max |ours - ref| over the tail region (from the input end, or --tail-start S, default last 20 %)
 *   phase_deg / mag_db    per --freqs: arg and ratio of the Hann-windowed DFT bin of ours over the reference (worst channel)
 *   xtalk (--xtalk-ch D)  the stimulus drove channel D only: leak = energy of the other channel relative to channel D, for ref and ours
 *
 * Thresholds (--thr name=value; PASS needs every applicable one): latency 0.5 (|lag+lag_frac| samples), first_sample 1e-3,
 * gain_db 0.1, rms_res_db -80, peak_res 1e-3, null_db -80, tail_sec 0.01, tail_res 1e-4, phase_deg 3,
 * xtalk_margin 3, xtalk_floor -80. For bit-exact checks use --thr peak_res=0 --thr null_db=-300.
 * Exit code: 0 PASS, 1 FAIL, 2 usage or file error. */
#define _POSIX_C_SOURCE 200809L
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "cfx_wav.h"

static void fft(double *re, double *im, size_t n, int inv) {
    for (size_t i = 1, j = 0; i < n; ++i) {
        size_t bit = n >> 1;
        for (; j & bit; bit >>= 1) j ^= bit;
        j ^= bit;
        if (i < j) { double t = re[i]; re[i] = re[j]; re[j] = t; t = im[i]; im[i] = im[j]; im[j] = t; }
    }
    for (size_t len = 2; len <= n; len <<= 1) {
        double ang = 6.283185307179586 / (double)len * (inv ? 1.0 : -1.0);
        double wr = cos(ang), wi = sin(ang);
        for (size_t i = 0; i < n; i += len) {
            double cr = 1.0, ci = 0.0;
            for (size_t k = 0; k < len / 2; ++k) {
                size_t a = i + k, b = i + k + len / 2;
                double xr = re[b] * cr - im[b] * ci, xi = re[b] * ci + im[b] * cr;
                re[b] = re[a] - xr; im[b] = im[a] - xi;
                re[a] += xr; im[a] += xi;
                double t = cr * wr - ci * wi; ci = cr * wi + ci * wr; cr = t;
            }
        }
    }
    if (inv) for (size_t i = 0; i < n; ++i) { re[i] /= (double)n; im[i] /= (double)n; }
}

static double at(const struct cfx_wav *w, unsigned c, long n) { return (n >= 0 && (size_t)n < w->frames) ? (double)w->ch[c][n] : 0.0; }

/* Cross-correlation lag of b against a over all channels: c[k] = sum a[n] b[n+k]. Returns the integer lag, sets *frac and *ok. */
static long xcorr_lag(const struct cfx_wav *a, const struct cfx_wav *b, unsigned nch, long maxlag, double *frac, int *polarity, int *ok) {
    size_t la = a->frames < (1u << 20) ? a->frames : (1u << 20), lb = b->frames < (1u << 20) ? b->frames : (1u << 20);
    size_t L = la > lb ? la : lb, N = 1;
    while (N < L + (size_t)maxlag + 2) N <<= 1;
    double *cr = (double *)calloc(N, sizeof(double)), *ar = (double *)malloc(N * sizeof(double)), *ai = (double *)malloc(N * sizeof(double));
    double *br = (double *)malloc(N * sizeof(double)), *bi = (double *)malloc(N * sizeof(double));
    double ea = 0, eb = 0;
    *ok = 0; *frac = 0.0; *polarity = 1;
    if (!cr || !ar || !ai || !br || !bi) { free(cr); free(ar); free(ai); free(br); free(bi); return 0; }
    for (unsigned c = 0; c < nch; ++c) {
        memset(ar, 0, N * sizeof(double)); memset(ai, 0, N * sizeof(double)); memset(br, 0, N * sizeof(double)); memset(bi, 0, N * sizeof(double));
        for (size_t i = 0; i < la; ++i) { ar[i] = a->ch[c][i]; ea += ar[i] * ar[i]; }
        for (size_t i = 0; i < lb; ++i) { br[i] = b->ch[c][i]; eb += br[i] * br[i]; }
        fft(ar, ai, N, 0); fft(br, bi, N, 0);
        for (size_t i = 0; i < N; ++i) { /* conj(A) * B */
            double xr = ar[i] * br[i] + ai[i] * bi[i], xi = ar[i] * bi[i] - ai[i] * br[i];
            ar[i] = xr; ai[i] = xi;
        }
        fft(ar, ai, N, 1);
        for (size_t i = 0; i < N; ++i) cr[i] += ar[i];
    }
    long best = 0;
    double bv = -1.0;
    if (ea > 0.0 && eb > 0.0) {
        for (long k = -maxlag; k <= maxlag; ++k) {
            double v = fabs(cr[k >= 0 ? (size_t)k : N - (size_t)(-k)]);
            if (v > bv) { bv = v; best = k; }
        }
        double c0 = cr[best >= 0 ? (size_t)best : N - (size_t)(-best)];
        *polarity = c0 < 0 ? -1 : 1;
        if (best > -maxlag && best < maxlag) {
            double m = fabs(cr[best - 1 >= 0 ? (size_t)(best - 1) : N - (size_t)(-(best - 1))]);
            double p = fabs(cr[best + 1 >= 0 ? (size_t)(best + 1) : N - (size_t)(-(best + 1))]);
            double den = m - 2.0 * bv + p;
            if (den < 0.0) *frac = 0.5 * (m - p) / den;
            if (*frac > 0.5) *frac = 0.5;
            if (*frac < -0.5) *frac = -0.5;
        }
        *ok = 1;
    }
    free(cr); free(ar); free(ai); free(br); free(bi);
    return best;
}

static double db10(double x) { return x > 1e-30 ? 10.0 * log10(x) : -300.0; }
static double db20(double x) { return x > 1e-15 ? 20.0 * log10(x) : -300.0; }
static void jnum(FILE *f, const char *k, double v, int comma) {
    if (v != v) fprintf(f, "\"%s\": null%s", k, comma ? ", " : "");
    else fprintf(f, "\"%s\": %.9g%s", k, v, comma ? ", " : "");
}
static long first_active(const struct cfx_wav *w, double thr) {
    long best = -1;
    for (unsigned c = 0; c < w->channels; ++c)
        for (size_t i = 0; i < w->frames && (best < 0 || (long)i < best); ++i)
            if (fabs((double)w->ch[c][i]) > thr) { best = (long)i; break; }
    return best;
}
static long last_active(const struct cfx_wav *w, double thr) {
    long best = -1;
    for (unsigned c = 0; c < w->channels; ++c)
        for (size_t i = w->frames; i > 0; --i)
            if (fabs((double)w->ch[c][i - 1]) > thr) { if ((long)(i - 1) > best) best = (long)(i - 1); break; }
    return best;
}
/* time (s) of the end of the last 1 ms window with peak above floor; -1 when none */
static double last_above(const struct cfx_wav *w, double floor_lin) {
    size_t win = w->rate / 1000u ? w->rate / 1000u : 1u;
    long last = -1;
    for (size_t i0 = 0; i0 < w->frames; i0 += win) {
        size_t i1 = i0 + win < w->frames ? i0 + win : w->frames;
        int hot = 0;
        for (unsigned c = 0; c < w->channels && !hot; ++c)
            for (size_t i = i0; i < i1; ++i) if (fabs((double)w->ch[c][i]) > floor_lin) { hot = 1; break; }
        if (hot) last = (long)i1;
    }
    return last < 0 ? -1.0 : (double)last / (double)w->rate;
}

static int load(const char *path, struct cfx_wav *w) {
    char err[256];
    if (cfx_wav_read(path, w, err, sizeof err) != 0) { fprintf(stderr, "cfx_compare: %s\n", err); return -1; }
    return 0;
}

struct thr { const char *name; double v; int set; };
static struct thr thr_tab[] = {{"latency", 0.5, 0}, {"first_sample", 1e-3, 0}, {"gain_db", 0.1, 0}, {"rms_res_db", -80.0, 0}, {"peak_res", 1e-3, 0},
                               {"null_db", -80.0, 0}, {"tail_sec", 0.01, 0}, {"tail_res", 1e-4, 0}, {"phase_deg", 3.0, 0}, {"xtalk_margin", 3.0, 0},
                               {"xtalk_floor", -80.0, 0}};
static double T(const char *n) { for (size_t i = 0; i < sizeof thr_tab / sizeof thr_tab[0]; ++i) if (!strcmp(thr_tab[i].name, n)) return thr_tab[i].v; return 0.0; }

int main(int argc, char **argv) {
    const char *ref = NULL, *ours = NULL, *json = NULL, *input = NULL, *info = NULL, *label = "";
    long maxlag = 4096, forced = 0;
    int have_lag = 0, xtalk = -1, quiet = 0;
    double from = 0.0, to = -1.0, tail_floor_db = -90.0, tail_start = -1.0, input_end = -1.0;
    double freqs[16]; unsigned nf = 0;
    for (int i = 1; i < argc; ++i) {
        const char *a = argv[i];
#define NEXT (i + 1 < argc ? argv[++i] : (fprintf(stderr, "cfx_compare: missing value for %s\n", a), exit(2), (char *)NULL))
        if (!strcmp(a, "--info")) info = NEXT;
        else if (!strcmp(a, "--json")) json = NEXT;
        else if (!strcmp(a, "--max-lag")) maxlag = atol(NEXT);
        else if (!strcmp(a, "--lag")) { forced = atol(NEXT); have_lag = 1; }
        else if (!strcmp(a, "--from")) from = atof(NEXT);
        else if (!strcmp(a, "--to")) to = atof(NEXT);
        else if (!strcmp(a, "--input")) input = NEXT;
        else if (!strcmp(a, "--input-end")) input_end = atof(NEXT);
        else if (!strcmp(a, "--tail-start")) tail_start = atof(NEXT);
        else if (!strcmp(a, "--tail-floor")) tail_floor_db = atof(NEXT);
        else if (!strcmp(a, "--xtalk-ch")) xtalk = atoi(NEXT);
        else if (!strcmp(a, "--label")) label = NEXT;
        else if (!strcmp(a, "--quiet")) quiet = 1;
        else if (!strcmp(a, "--freqs")) {
            char *s = strdup(NEXT);
            for (char *t = strtok(s, ","); t && nf < 16; t = strtok(NULL, ",")) freqs[nf++] = atof(t);
            free(s);
        } else if (!strcmp(a, "--thr")) {
            char *s = strdup(NEXT), *eq = strchr(s, '=');
            int found = 0;
            if (eq) { *eq = 0; for (size_t k = 0; k < sizeof thr_tab / sizeof thr_tab[0]; ++k) if (!strcmp(thr_tab[k].name, s)) { thr_tab[k].v = atof(eq + 1); thr_tab[k].set = 1; found = 1; } }
            if (!found) { fprintf(stderr, "cfx_compare: bad --thr %s\n", s); return 2; }
            free(s);
        } else if (a[0] != '-' && !ref) ref = a;
        else if (a[0] != '-' && !ours) ours = a;
        else { fprintf(stderr, "usage: cfx_compare REF.wav OURS.wav [--json F] [--lag N|--max-lag N] [--from S] [--input IN.wav] [--input-end S] [--tail-start S]\n"
                               "       [--tail-floor DB] [--freqs a,b] [--xtalk-ch D] [--thr name=v] [--label T] [--quiet]  |  cfx_compare --info FILE.wav [--from S --to S]\n"); return 2; }
#undef NEXT
    }
    if (info) {
        struct cfx_wav w;
        if (load(info, &w) != 0) return 2;
        size_t i0 = (size_t)(from * w.rate), i1 = to >= 0 ? (size_t)(to * w.rate) : w.frames;
        if (i1 > w.frames) i1 = w.frames;
        if (i0 > i1) i0 = i1;
        double s = 0, pk = 0;
        for (unsigned c = 0; c < w.channels; ++c) for (size_t i = i0; i < i1; ++i) { double v = w.ch[c][i]; s += v * v; if (fabs(v) > pk) pk = fabs(v); }
        double n = (double)((i1 - i0) * w.channels);
        printf("{\"rate\": %u, \"channels\": %u, \"frames\": %zu, \"duration\": %.6f, \"peak\": %.9g, \"rms_db\": %.3f, \"first_active\": %ld, \"last_active\": %ld, \"last_above_floor_sec\": %.6f}\n",
               w.rate, w.channels, w.frames, (double)w.frames / w.rate, pk, n > 0 ? db10(s / n) : -300.0, first_active(&w, 1e-6), last_active(&w, 1e-6), last_above(&w, pow(10.0, tail_floor_db / 20.0)));
        cfx_wav_free(&w);
        return 0;
    }
    if (!ref || !ours) { fprintf(stderr, "cfx_compare: need REF.wav OURS.wav\n"); return 2; }
    struct cfx_wav R, O, I;
    memset(&I, 0, sizeof I);
    if (load(ref, &R) != 0 || load(ours, &O) != 0) return 2;
    if (R.rate != O.rate || R.channels != O.channels) { fprintf(stderr, "cfx_compare: rate or channel count differs (%u Hz/%u ch vs %u Hz/%u ch)\n", R.rate, R.channels, O.rate, O.channels); return 2; }
    unsigned nch = R.channels > 2 ? 2 : R.channels, rate = R.rate;
    double fr = (double)rate;
    if (input && load(input, &I) != 0) return 2;
    if (input && I.rate != rate) { fprintf(stderr, "cfx_compare: input rate differs\n"); return 2; }
    if (!nf) { double d[4] = {100, 1000, 5000, 10000}; for (unsigned k = 0; k < 4; ++k) freqs[nf++] = d[k]; }

    /* ---- alignment ---- */
    int ok = 0, pol = 1;
    double lagf = 0.0;
    long k = 0;
    if (have_lag) { k = forced; }
    else k = xcorr_lag(&R, &O, nch, maxlag, &lagf, &pol, &ok);
    double lag_ref_in = NAN, lag_ours_in = NAN;
    if (input) {
        double f1, f2; int p1, p2, o1, o2;
        long a = xcorr_lag(&I, &R, nch < I.channels ? nch : I.channels, maxlag, &f1, &p1, &o1), b = xcorr_lag(&I, &O, nch < I.channels ? nch : I.channels, maxlag, &f2, &p2, &o2);
        if (o1) lag_ref_in = (double)a + f1;
        if (o2) lag_ours_in = (double)b + f2;
        if (input_end < 0.0) { long la = last_active(&I, 1e-6); if (la >= 0) input_end = (double)(la + 1) / fr; }
    }
    size_t lenmax = R.frames;
    if (O.frames + (k < 0 ? (size_t)(-k) : 0) > lenmax && k <= 0) lenmax = O.frames + (size_t)(-k);
    if (k > 0 && O.frames > (size_t)k && O.frames - (size_t)k > lenmax) lenmax = O.frames - (size_t)k;
    long n_lo = (long)(from * fr), n_hi = (long)lenmax;
    if (n_lo < 0) n_lo = 0;
    if (-k > n_lo) n_lo = -k;
    if (n_hi < n_lo) n_hi = n_lo;

    /* ---- residual, gain ---- */
    double se = 0, sr = 0, so = 0, sro = 0, peak_res = 0, first_diff = 0;
    for (unsigned c = 0; c < nch; ++c)
        for (long n = n_lo; n < n_hi; ++n) {
            double r = at(&R, c, n), o = at(&O, c, n + k), e = o - r;
            se += e * e; sr += r * r; so += o * o; sro += r * o;
            if (fabs(e) > peak_res) peak_res = fabs(e);
        }
    for (unsigned c = 0; c < nch; ++c) { double d = fabs(at(&R, c, 0) - at(&O, c, k)); if (d > first_diff) first_diff = d; }
    double cnt = (double)(n_hi - n_lo) * nch;
    double gain = sr > 0 ? sro / sr : (so > 0 ? 1e6 : 1.0);
    double gain_db = db20(fabs(gain));
    double rms_res = cnt > 0 ? db10(se / cnt) : -300.0, null_db = sr > 0 ? db10(se / sr) : (se > 0 ? 300.0 : -300.0);
    if (se == 0.0) { null_db = -300.0; rms_res = -300.0; }

    /* ---- tail ---- */
    double floor_lin = pow(10.0, tail_floor_db / 20.0);
    double lr = last_above(&R, floor_lin), lo = last_above(&O, floor_lin);
    double tdr = (input_end >= 0 && lr >= 0) ? lr - input_end : NAN, tdo = (input_end >= 0 && lo >= 0) ? lo - input_end : NAN;
    if (tdr < 0) tdr = 0.0;
    if (tdo < 0) tdo = 0.0;
    double tail_diff = fabs((lo < 0 ? 0 : lo) - (lr < 0 ? 0 : lr));
    long t0 = tail_start >= 0 ? (long)(tail_start * fr) : (input_end >= 0 ? (long)(input_end * fr) : (long)((double)n_hi * 0.8));
    if (t0 < n_lo) t0 = n_lo;
    double tail_res = 0;
    for (unsigned c = 0; c < nch; ++c)
        for (long n = t0; n < n_hi; ++n) { double e = fabs(at(&O, c, n + k) - at(&R, c, n)); if (e > tail_res) tail_res = e; }

    /* ---- phase and magnitude at frequencies ---- */
    double ph[16], mg[16];
    {
        long a0 = n_lo, a1 = n_hi;
        long nn = a1 - a0;
        for (unsigned q = 0; q < nf; ++q) {
            ph[q] = NAN; mg[q] = NAN;
            if (nn < 256 || freqs[q] >= 0.45 * fr) continue;
            double worst_ph = 0, worst_mg = 0;
            int have = 0;
            for (unsigned c = 0; c < nch; ++c) {
                double rr = 0, ri = 0, orr = 0, oi = 0, wsum = 0;
                for (long n = 0; n < nn; ++n) {
                    double w = 0.5 - 0.5 * cos(6.283185307179586 * (double)n / (double)nn), x = 6.283185307179586 * freqs[q] * (double)(n + a0) / fr;
                    double cs = cos(x), sn = sin(x), r = at(&R, c, a0 + n) * w, o = at(&O, c, a0 + n + k) * w;
                    rr += r * cs; ri -= r * sn; orr += o * cs; oi -= o * sn; wsum += w;
                }
                double ar = sqrt(rr * rr + ri * ri), ao = sqrt(orr * orr + oi * oi);
                if (ar < 1e-6 * wsum) continue; /* nothing at this frequency in the reference */
                double dph = atan2(oi, orr) - atan2(ri, rr);
                while (dph > 3.141592653589793) dph -= 6.283185307179586;
                while (dph < -3.141592653589793) dph += 6.283185307179586;
                dph *= 57.29577951308232;
                double dm = db20(ao / ar);
                if (!have || fabs(dph) > fabs(worst_ph)) worst_ph = dph;
                if (!have || fabs(dm) > fabs(worst_mg)) worst_mg = dm;
                have = 1;
            }
            if (have) { ph[q] = worst_ph; mg[q] = worst_mg; }
        }
    }

    /* ---- cross-talk ---- */
    double leak_ref = NAN, leak_ours = NAN;
    if (xtalk >= 0 && nch == 2 && xtalk < 2) {
        unsigned d = (unsigned)xtalk, o = 1u - d;
        double ed = 0, eo = 0, rd = 0, ro = 0;
        for (long n = n_lo; n < n_hi; ++n) {
            double a = at(&O, d, n + k), b = at(&O, o, n + k), c = at(&R, d, n), e = at(&R, o, n);
            ed += a * a; eo += b * b; rd += c * c; ro += e * e;
        }
        leak_ours = ed > 0 ? db10(eo / ed) : NAN;
        leak_ref = rd > 0 ? db10(ro / rd) : NAN;
    }

    /* ---- verdicts ---- */
    struct { const char *name; double val, thr; int pass, applies; } m[16];
    unsigned nm = 0;
#define ADD(nm_, v_, t_, p_, ap_) do { m[nm].name = nm_; m[nm].val = (v_); m[nm].thr = (t_); m[nm].pass = (p_); m[nm].applies = (ap_); ++nm; } while (0)
    double lag_total = (double)k + lagf;
    ADD("latency_samples", lag_total, T("latency"), fabs(lag_total) <= T("latency"), 1);
    ADD("first_sample_diff", first_diff, T("first_sample"), first_diff <= T("first_sample"), 1);
    ADD("gain_db", gain_db, T("gain_db"), fabs(gain_db) <= T("gain_db") && gain > 0, sr > 0);
    ADD("rms_res_dbfs", rms_res, T("rms_res_db"), rms_res <= T("rms_res_db"), 1);
    ADD("peak_res", peak_res, T("peak_res"), peak_res <= T("peak_res"), 1);
    ADD("null_db", null_db, T("null_db"), null_db <= T("null_db"), 1);
    ADD("tail_diff_sec", tail_diff, T("tail_sec"), tail_diff <= T("tail_sec"), 1);
    ADD("tail_res", tail_res, T("tail_res"), tail_res <= T("tail_res"), 1);
    double wph = 0;
    int any_ph = 0;
    for (unsigned q = 0; q < nf; ++q) if (ph[q] == ph[q]) { any_ph = 1; if (fabs(ph[q]) > wph) wph = fabs(ph[q]); }
    ADD("phase_deg_max", wph, T("phase_deg"), wph <= T("phase_deg"), any_ph);
    if (leak_ours == leak_ours) {
        double lim = (leak_ref == leak_ref ? (leak_ref + T("xtalk_margin") > T("xtalk_floor") ? leak_ref + T("xtalk_margin") : T("xtalk_floor")) : T("xtalk_floor"));
        ADD("xtalk_leak_db", leak_ours, lim, leak_ours <= lim, 1);
    }
    int pass = 1;
    for (unsigned q = 0; q < nm; ++q) if (m[q].applies && !m[q].pass) pass = 0;

    if (!quiet) {
        printf("%s%s\n", label, pass ? "PASS" : "FAIL");
        printf("  lag %ld (+%.3f) polarity %d | first active ref %ld ours %ld | lengths ref %zu ours %zu\n", k, lagf, gain < 0 ? -1 : 1, first_active(&R, 1e-6), first_active(&O, 1e-6), R.frames, O.frames);
        for (unsigned q = 0; q < nm; ++q) printf("  %-18s %14.6g  limit %-10.4g %s\n", m[q].name, m[q].val, m[q].thr, !m[q].applies ? "n/a" : (m[q].pass ? "ok" : "FAIL"));
        printf("  last above %.0f dBFS: ref %.4f s ours %.4f s", tail_floor_db, lr, lo);
        if (tdr == tdr) printf(" | tail after input end: ref %.4f s ours %.4f s", tdr, tdo);
        printf("\n");
        for (unsigned q = 0; q < nf; ++q) if (ph[q] == ph[q]) printf("  %7.0f Hz: phase %+.3f deg, magnitude %+.4f dB\n", freqs[q], ph[q], mg[q]);
        if (leak_ours == leak_ours) printf("  cross-talk ref %.1f dB ours %.1f dB\n", leak_ref, leak_ours);
    }
    if (json) {
        FILE *f = fopen(json, "w");
        if (!f) { fprintf(stderr, "cfx_compare: cannot write %s\n", json); return 2; }
        fprintf(f, "{\"result\": \"%s\", \"rate\": %u, \"channels\": %u, \"frames_ref\": %zu, \"frames_ours\": %zu, ", pass ? "PASS" : "FAIL", rate, R.channels, R.frames, O.frames);
        jnum(f, "lag", (double)k, 1); jnum(f, "lag_frac", lagf, 1); jnum(f, "lag_total", lag_total, 1); jnum(f, "polarity", gain < 0 ? -1.0 : 1.0, 1);
        jnum(f, "lag_ref_in", lag_ref_in, 1); jnum(f, "lag_ours_in", lag_ours_in, 1);
        jnum(f, "first_sample_diff", first_diff, 1); jnum(f, "first_active_ref", (double)first_active(&R, 1e-6), 1); jnum(f, "first_active_ours", (double)first_active(&O, 1e-6), 1);
        jnum(f, "gain_db", gain_db, 1); jnum(f, "rms_res_dbfs", rms_res, 1); jnum(f, "peak_res", peak_res, 1); jnum(f, "peak_res_dbfs", db20(peak_res), 1); jnum(f, "null_db", null_db, 1);
        jnum(f, "last_above_ref", lr, 1); jnum(f, "last_above_ours", lo, 1); jnum(f, "tail_dur_ref", tdr, 1); jnum(f, "tail_dur_ours", tdo, 1);
        jnum(f, "tail_diff", tail_diff, 1); jnum(f, "tail_res", tail_res, 1); jnum(f, "tail_res_dbfs", db20(tail_res), 1); jnum(f, "tail_floor_db", tail_floor_db, 1);
        jnum(f, "leak_ref_db", leak_ref, 1); jnum(f, "leak_ours_db", leak_ours, 1);
        fprintf(f, "\"phase\": [");
        for (unsigned q = 0; q < nf; ++q) { fprintf(f, "%s{\"hz\": %.1f, ", q ? ", " : "", freqs[q]); jnum(f, "phase_deg", ph[q], 1); jnum(f, "mag_db", mg[q], 0); fprintf(f, "}"); }
        fprintf(f, "], \"checks\": [");
        for (unsigned q = 0; q < nm; ++q) {
            fprintf(f, "%s{\"name\": \"%s\", ", q ? ", " : "", m[q].name);
            jnum(f, "value", m[q].val, 1); jnum(f, "limit", m[q].thr, 1);
            fprintf(f, "\"result\": \"%s\"}", !m[q].applies ? "n/a" : (m[q].pass ? "PASS" : "FAIL"));
        }
        fprintf(f, "]}\n");
        fclose(f);
    }
    cfx_wav_free(&R);
    cfx_wav_free(&O);
    cfx_wav_free(&I);
    return pass ? 0 : 1;
}
