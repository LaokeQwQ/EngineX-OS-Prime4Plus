// gcc -std=c11 -O2 -Wall -Wextra -Werror tools/ui-mod/test_makeup_claim.c -o makeup-test
// Force a second renderer to acquire and release the observed empty slot
// before the first can claim it. Both owners must preserve their envelopes.
#include <assert.h>
#include <stdio.h>
static void competing_makeup(const void *address);
#define __atomic_exchange_n(p, v, order) (competing_makeup(p), __atomic_exchange_n(p, v, order))
#include "dsp_smooth.h"
#undef __atomic_exchange_n

static int first, second, entered;
static void render(int *owner) {
    float l[2] = {0.3f, 0.3f}, r[2] = {0.2f, 0.2f};
    float *pair[] = {l, r};
    sc_dsp_makeup_apply(owner, pair, 2, 0.25f);
}
static void competing_makeup(const void *address) {
    if (entered || address != &sc_dsp_state()->makeup[0].busy) return;
    entered = 1;
    render(&second);
}
int main(void) {
    render(&first);
    const struct sc_dsp_makeup *slots = sc_dsp_state()->makeup;
    assert(entered && slots[0].self == &second && slots[1].self == &first);
    assert(!slots[0].busy && !slots[1].busy && slots[0].gain > 1.0f && slots[1].gain > 1.0f);
    puts("Flanger: simultaneous first blocks retain independent makeup envelopes");
    return 0;
}
