/* Lattice helpers of the Noise and Sweep group (prefix cfx_lat_). Not part of cfx_prim.h, whose API is frozen.
 *
 * A control smoother that is evaluated on the CFX_COEF_BLOCK lattice instead of every sample, and the linear interpolation
 * of the coefficients derived from it. At lattice tick T (base.tick & (CFX_COEF_BLOCK - 1) == 0) the effect asks the smoother
 * for its exact exponential value one block ahead, builds the coefficients for that value and interpolates linearly from the
 * values of the previous tick to the new ones, one add per coefficient per sample. A block of 16 samples is tiny against
 * the smoothing times (6 to 25 ms), so the interpolated path follows the exact per-sample smoother to about 1e-5 of the step,
 * and no coefficient ever steps. Control changes made between two lattice ticks are picked up at the next one (at most 15
 * samples later), which is what keeps the output independent of the host's block size. */
#ifndef CFX_LAT_H
#define CFX_LAT_H

#include "cfx_prim.h"

#define CFX_LAT_MAXV 12u /* interpolated values per effect */

/* One-pole smoother advanced 16 samples per lattice tick: y(T + 16) = target + e * k^16. */
struct cfx_lsm {
    struct cfx_sm s;
    float k16;
};
static inline void cfx_lsm_init(struct cfx_lsm *m, float v, float tau_s, unsigned rate) {
    cfx_sm_init(&m->s, v, tau_s, rate);
    float k = m->s.k;
    k *= k; /* ^2 */
    k *= k; /* ^4 */
    k *= k; /* ^8 */
    k *= k; /* ^16 */
    m->k16 = k;
}
static inline void cfx_lsm_set(struct cfx_lsm *m, float t) { cfx_sm_set(&m->s, t); }
static inline void cfx_lsm_snap(struct cfx_lsm *m) { cfx_sm_snap(&m->s); }
static inline int cfx_lsm_moving(const struct cfx_lsm *m) { return m->s.e != 0.0f; }
/* Value 16 samples ahead of the state; the state moves there. A change smaller than 1e-9 settles exactly on the target. */
static inline float cfx_lsm_advance(struct cfx_lsm *m) {
    float e = m->s.e * m->k16;
    if (e > -1.0e-9f && e < 1.0e-9f) e = 0.0f;
    m->s.e = e;
    m->s.y = m->s.t + e;
    return m->s.y;
}

/* The interpolated coefficient set: cur is what the sample uses, nxt the value cur reaches at the next lattice tick. */
struct cfx_lat {
    float cur[CFX_LAT_MAXV], nxt[CFX_LAT_MAXV], dlt[CFX_LAT_MAXV];
};
/* Start of a segment: cur takes the value planned for this tick; the slope towards the new plan is set by the caller's
 * cfx_lat_plan() (or zero when nothing moves). */
static inline void cfx_lat_begin(struct cfx_lat *c, unsigned n) {
    for (unsigned i = 0; i < n; ++i) c->cur[i] = c->nxt[i];
}
static inline void cfx_lat_plan(struct cfx_lat *c, unsigned n) {
    for (unsigned i = 0; i < n; ++i) c->dlt[i] = (c->nxt[i] - c->cur[i]) * (1.0f / (float)CFX_COEF_BLOCK);
}
static inline void cfx_lat_hold(struct cfx_lat *c, unsigned n) {
    for (unsigned i = 0; i < n; ++i) c->dlt[i] = 0.0f;
}
static inline void cfx_lat_step(struct cfx_lat *c, unsigned n) {
    for (unsigned i = 0; i < n; ++i) c->cur[i] += c->dlt[i];
}
/* Everything at once to the planned values (first sample after prepare / reset). */
static inline void cfx_lat_snap(struct cfx_lat *c, unsigned n) {
    for (unsigned i = 0; i < n; ++i) {
        c->cur[i] = c->nxt[i];
        c->dlt[i] = 0.0f;
    }
}

#endif /* CFX_LAT_H */
