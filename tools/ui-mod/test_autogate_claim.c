// gcc -std=c11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_autogate_claim.c -o gate-test
// Force the second render to start just before the first writes the generation.
// No sleeps or scheduler assumptions: these are two different gate instances.
#include <assert.h>
#include <stdio.h>
static void other_render(const void *address);
#define __atomic_store_n(p, v, order) (other_render(p), __atomic_store_n(p, v, order))
#include "dsp_smooth.h"
#undef __atomic_store_n

static float gates[2][SC_DSP_AUTOGATE_PHASE_OFFSET / sizeof(float) + 1];
static int entered;
static void other_render(const void *address) {
    if (entered || address != &sc_dsp_state()->autogate[0].generation) return;
    entered = 1;
    sc_dsp_autogate_pre_process(gates[1], 128);
}

int main(void) {
    const unsigned phase = SC_DSP_AUTOGATE_PHASE_OFFSET / sizeof(float);
    gates[0][phase] = 0.25f;
    gates[1][phase] = 0.75f;
    sc_dsp_autogate_pre_process(gates[0], 128);
    assert(entered && gates[0][phase] == 0.25f && gates[1][phase] == 0.75f);
    sc_dsp_fx_mark_transition(NULL, SC_DSP_FX_TRANSITION_SWITCH);
    for (int i = 0; i < 2; i++) {
        sc_dsp_autogate_pre_process(gates[i], 128);
        assert(gates[i][phase] == 0.0f);
    }
    puts("AutoGate: both concurrent registrations observe the next transition");
    return 0;
}
