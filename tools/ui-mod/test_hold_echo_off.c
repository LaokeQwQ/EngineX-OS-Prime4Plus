#include <assert.h>
#include <stdio.h>

#include "hold_echo_off.h"

static void check(const struct sc_hold_echo_layout *layout, uint32_t mode, unsigned active) {
    unsigned char state[960], expected[sizeof state];
    const float wet = 0.94f, feedback = 1.0f, zero = 0.0f;
    memset(state, 0xa5, sizeof state);
    memcpy(state + layout->mode, &mode, sizeof mode);
    state[layout->active] = active;
    memcpy(state + layout->wet, &wet, sizeof wet);
    memcpy(state + layout->feedback, &feedback, sizeof feedback);
    state[layout->hold_agc] = 1;
    memcpy(expected, state, sizeof state);
    if (!mode && !active) {
        memcpy(expected + layout->wet, &zero, sizeof zero);
        memcpy(expected + layout->feedback, &zero, sizeof zero);
        expected[layout->hold_agc] = 0;
    }
    sc_hold_echo_off_apply(state, layout);
    assert(!memcmp(expected, state, sizeof state));
}

int main(void) {
    const struct sc_hold_echo_layout layouts[] = {SC_HOLD_ECHO_ARMHF, SC_HOLD_ECHO_ARM64};
    for (size_t i = 0; i < sizeof layouts / sizeof *layouts; i++)
        for (uint32_t mode = 0; mode <= 16; mode++)
            for (unsigned active = 0; active <= 1; active++) check(&layouts[i], mode, active);
    puts("Hold Echo: both layouts, only the inactive Hold Echo may change its targets");
    return 0;
}
