#ifndef SC_HOLD_ECHO_OFF_H
#define SC_HOLD_ECHO_OFF_H

#include <stddef.h>
#include <stdint.h>
#include <string.h>

struct sc_hold_echo_layout {
    size_t mode, active, wet, feedback, hold_agc;
};

#define SC_HOLD_ECHO_ARMHF {56, 633, 584, 624, 692}
#define SC_HOLD_ECHO_ARM64 {100, 737, 688, 728, 796}

/* Hold Echo (DJDelay mode 0) stops taking input when switched off, but the
 * shared gain update leaves the delay playing and feeding itself. Set targets
 * only: the renderer already slews both gains from their current values. */
static inline void sc_hold_echo_off_apply(void *delay, const struct sc_hold_echo_layout *layout) {
    unsigned char *p = delay;
    uint32_t mode;
    memcpy(&mode, p + layout->mode, sizeof mode);
    if (mode != 0 || p[layout->active]) return;
    const float zero = 0.0f;
    memcpy(p + layout->wet, &zero, sizeof zero);
    memcpy(p + layout->feedback, &zero, sizeof zero);
    p[layout->hold_agc] = 0;
}

#endif
