#include "filter_endstop.h"
#include <assert.h>
#include <stdio.h>

static const struct sc_filter_endstop_layout *layout;

static void store_float(unsigned char *p, size_t off, float v) { memcpy(p + off, &v, sizeof v); }
static void store_u32(unsigned char *p, size_t off, uint32_t v) { memcpy(p + off, &v, sizeof v); }

static void set_target(void *smoother, float target) {
    unsigned char *df = (unsigned char *)smoother - layout->out_smoother;
    store_float(df, layout->out_target, target);
    df[layout->out_settled] = sc_filter_endstop_float(df, layout->out_current) == target;
}

// Model the gain smoother and the settled wet path's early return. The
// fixture isolates the gain discontinuity rather than modeling filter tone.
static float render(unsigned char *p, int repair, unsigned frames, int stale_bin) {
    const struct sc_filter_endstop_layout *l = layout;
    int restore = repair ? sc_filter_endstop_before(p, l, set_target) : 0;
    float first = 0.0f;
    for (unsigned i = 0; i < frames; ++i) {
        float gain = 1.0f;
        if (!(p[l->bypass] && p[l->wet_settled])) {
            gain = sc_filter_endstop_float(p, l->out_current);
            float target = sc_filter_endstop_float(p, l->out_target);
            if (stale_bin && i == 57 && target == 0.0f) {
                set_target(p + l->out_smoother, 1.0f);
                target = 1.0f;
            }
            if (target > gain) gain = target - gain <= 0.125f ? target : gain + 0.125f;
            if (target < gain) gain = gain - target <= 0.125f ? target : gain - 0.125f;
            store_float(p, l->out_current, gain);
            p[l->out_settled] = gain == target;
        }
        if (!i) first = gain;
        if (stale_bin && i < 57) assert(repair ? gain == 1.0f : gain == 0.0f);
    }
    sc_filter_endstop_after(p, l, restore);
    return first;
}

static void at_stop(unsigned char *p, int left) {
    const struct sc_filter_endstop_layout *l = layout;
    p[l->bypass] = 0;
    p[l->wet_settled] = 0;
    p[l->is_lpf] = left;
    p[l->at_endstop] = !left;
    store_float(p, l->lpf_target, 0.0f);
    store_float(p, l->hpf_target, 0.984f);
    store_u32(p, l->lpf_cutoff, 60);
    store_u32(p, l->hpf_cutoff, 20000);
    set_target(p + l->out_smoother, 0.0f);
    render(p, 1, 16, 0);
    assert(sc_filter_endstop_float(p, l->out_current) == 0.0f);
}

static void at_center(unsigned char *p) {
    p[layout->bypass] = 1;
    p[layout->wet_settled] = 1;
    p[layout->at_endstop] = 0;
}

static void move_away(unsigned char *p) {
    p[layout->bypass] = 0;
    p[layout->wet_settled] = 0;
    p[layout->at_endstop] = 0;
    store_float(p, layout->lpf_target, 0.3f);
    store_float(p, layout->hpf_target, 0.7f);
}

static void check(const struct sc_filter_endstop_layout *l, size_t size) {
    layout = l;
    unsigned char p[size], stock[size];
    for (int left = 0; left <= 1; ++left) {
        memset(p, 0, size);
        store_float(p, l->out_current, 1.0f);
        at_stop(p, left);
        memcpy(stock, p, size);
        at_center(stock);
        assert(render(stock, 0, 32, 0) == 1.0f);
        move_away(stock);
        assert(render(stock, 0, 58, 1) == 0.0f);

        at_center(p);
        assert(render(p, 1, 1, 0) == 0.125f);
        assert(p[l->bypass] == 1 && !p[l->out_settled]);
        render(p, 1, 16, 0);
        assert(p[l->bypass] && p[l->out_settled] && sc_filter_endstop_float(p, l->out_current) == 1.0f);
        move_away(p);
        assert(render(p, 1, 58, 1) == 1.0f);

        at_stop(p, left);
        at_center(p);
        render(p, 1, 16, 0);
        p[l->bypass] = 0;
        p[l->at_endstop] = !left;
        render(p, 1, 16, 0);
        assert(sc_filter_endstop_float(p, l->out_current) == 0.0f);

        for (int center_event = 0; center_event <= 1; ++center_event) {
            at_stop(p, left);
            if (center_event) at_center(p);
            move_away(p);
            assert(render(p, 1, 1, 0) == 0.125f);
            assert(sc_filter_endstop_float(p, l->out_target) == 1.0f);
        }
    }
    // A settled 60 Hz bin covers more than the exact left endpoint.
    at_stop(p, 1);
    store_float(p, l->lpf_target, 0.002f);
    assert(!sc_filter_endstop_before(p, l, set_target));
    assert(sc_filter_endstop_float(p, l->out_target) == 0.0f);
    // A stale 60 Hz bin must not mute beyond the first bin boundary.
    store_float(p, l->lpf_target, 0.01f);
    assert(!sc_filter_endstop_before(p, l, set_target));
    assert(sc_filter_endstop_float(p, l->out_target) == 1.0f);

    at_stop(p, 0);
    store_u32(p, l->hpf_cutoff, 17414);
    assert(!sc_filter_endstop_before(p, l, set_target));
    assert(sc_filter_endstop_float(p, l->out_target) == 0.0f);
    p[l->at_endstop] = 0;
    assert(!sc_filter_endstop_before(p, l, set_target));
    assert(sc_filter_endstop_float(p, l->out_target) == 1.0f);
    store_u32(p, l->hpf_cutoff, 20000);
    store_float(p, l->hpf_target, 0.997f);
    assert(!sc_filter_endstop_before(p, l, set_target));
    assert(sc_filter_endstop_float(p, l->out_target) == 0.0f);
    store_float(p, l->hpf_target, 0.984f);
    assert(!sc_filter_endstop_before(p, l, set_target));
    assert(sc_filter_endstop_float(p, l->out_target) == 1.0f);

    store_u32(p, l->mode, 1);
    set_target(p + l->out_smoother, 0.7f);
    p[l->at_endstop] = 1;
    assert(!sc_filter_endstop_before(p, l, set_target));
    assert(sc_filter_endstop_float(p, l->out_target) == 0.7f);
    printf("DualFilter %zu bytes: both stops mute; center resumes without a stale gain\n", size);
}

int main(void) {
    static const struct sc_filter_endstop_layout armhf = SC_FILTER_ENDSTOP_ARMHF, arm64 = SC_FILTER_ENDSTOP_ARM64;
    check(&armhf, 368);
    check(&arm64, 400);
}
