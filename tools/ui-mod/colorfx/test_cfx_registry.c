/* Registry: every effect can be created, named, prepared and run at its defaults; names are unique and round-trip. */
#include "cfx_test.h"

int main(void) {
    for (int e = 0; e < CFX_EFFECT_COUNT; ++e) {
        const char *name = cfx_effect_name(e);
        CFX_T_CHECK(name[0] != '\0', "effect %d has no name", e);
        CFX_T_CHECK(cfx_effect_from_name(name) == e, "name %s does not map back to %d", name, e);
        CFX_T_CHECK(cfx_effect_size(e) >= sizeof(struct cfx_processor), "%s: size %zu", name, cfx_effect_size(e));
        CFX_T_CHECK(cfx_effect_size(e) <= sizeof(union cfx_any), "%s: bigger than the union slot", name);
        for (int f = e + 1; f < CFX_EFFECT_COUNT; ++f) CFX_T_CHECK(strcmp(name, cfx_effect_name(f)) != 0, "duplicate name %s", name);
        struct cfx_processor *p = cfx_t_make(e, 0, 48000u, 2u);
        if (!p) continue;
        CFX_T_CHECK(p->vt->effect == e, "%s: vtable effect id %d", name, p->vt->effect);
        const unsigned n = 48000u;
        cfx_t_gen_noise(cfx_t_in[0], n, 0.5f, 5u);
        cfx_t_gen_noise(cfx_t_in[1], n, 0.5f, 6u);
        const float *in[2] = {cfx_t_in[0], cfx_t_in[1]};
        float *out[2] = {cfx_t_out[0][0], cfx_t_out[0][1]};
        cfx_t_render(p, in, out, n, 512u, NULL, 0u, 0, 0);
        for (unsigned ch = 0; ch < 2u; ++ch) {
            struct cfx_t_stat s = cfx_t_stat_of(cfx_t_out[0][ch], n);
            CFX_T_CHECK(s.nonfinite == 0u && s.denormal == 0u && s.peak < 8.0f, "%s ch%u defaults: %u non-finite, %u denormal, peak %.3f", name, ch,
                        s.nonfinite, s.denormal, (double)s.peak);
        }
        printf("%-10s size %9zu bytes, latency %u\n", name, cfx_effect_size(e), cfx_get_latency_samples(p));
    }
    CFX_T_CHECK(cfx_effect_from_name("nope") == -1, "unknown name accepted");
    CFX_T_CHECK(cfx_create(CFX_EFFECT_COUNT, &cfx_t_slot[0], sizeof cfx_t_slot[0]) == NULL, "unknown effect created");
    CFX_T_CHECK(cfx_create(CFX_FILTER, &cfx_t_slot[0], 8u) == NULL, "created into too small a buffer");
    CFX_T_CHECK(cfx_create(CFX_FILTER, NULL, 1000u) == NULL, "created into NULL");
    printf("union cfx_any: %zu bytes\n", sizeof(union cfx_any));
    return cfx_t_done("test_cfx_registry");
}
