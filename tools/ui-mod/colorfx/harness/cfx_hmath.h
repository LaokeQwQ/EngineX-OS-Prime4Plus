/* Host-side deterministic double-precision math for the harness generators (sine, sweep).
 * Plain IEEE double add/multiply/divide only (no libm), so results are bit-identical on armhf and arm64 when built with
 * -ffp-contract=off. Accuracy is about 1e-15, far below float resolution. Not for the module itself. */
#ifndef CFX_HMATH_H
#define CFX_HMATH_H

static inline double cfx_h_floor(double x) {
    if (x >= 4.0e15 || x <= -4.0e15) return x;
    long long i = (long long)x;
    double d = (double)i;
    return d > x ? d - 1.0 : d;
}
static inline double cfx_h_exp(double x) {
    if (x > 700.0) x = 700.0;
    if (x < -700.0) return 0.0;
    double kf = x * 1.4426950408889634;
    long k = (long)(kf < 0.0 ? kf - 0.5 : kf + 0.5);
    double r = x - (double)k * 0.6931471805599453;
    double t = 1.0, s = 1.0;
    for (int i = 1; i <= 18; ++i) {
        t *= r / (double)i;
        s += t;
    }
    while (k > 0) { s *= 2.0; --k; }
    while (k < 0) { s *= 0.5; ++k; }
    return s;
}
static inline double cfx_h_log(double x) {
    if (!(x > 0.0)) return -700.0;
    int e = 0;
    while (x > 1.5) { x *= 0.5; ++e; }
    while (x < 0.75) { x *= 2.0; --e; }
    double z = (x - 1.0) / (x + 1.0), z2 = z * z, t = z, s = 0.0;
    for (int i = 1; i <= 41; i += 2) {
        s += t / (double)i;
        t *= z2;
    }
    return 2.0 * s + (double)e * 0.6931471805599453;
}
/* sin(2 pi t), t in turns, any magnitude. */
static inline double cfx_h_sin_turns(double t) {
    t -= cfx_h_floor(t + 0.5); /* -0.5 .. 0.5 */
    if (t > 0.25) t = 0.5 - t;
    if (t < -0.25) t = -0.5 - t;
    double x = 6.283185307179586 * t, x2 = x * x, term = x, s = x;
    for (int i = 1; i <= 11; ++i) {
        term *= -x2 / (double)((2 * i) * (2 * i + 1));
        s += term;
    }
    return s;
}

#endif /* CFX_HMATH_H */
