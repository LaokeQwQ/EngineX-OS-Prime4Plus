/* For tests that start from a zeroed effect. An effect takes its delay lines when it is first prepared and the hook never
 * gives them back; a test that only zeroes the struct would lose 2 to 5 MB each time. Include it after the hook or the
 * headers under test. */
#ifndef SC_TEST_FX_MEMORY_H
#define SC_TEST_FX_MEMORY_H
static inline void fresh_instance(struct sc_pfx_instance *s) {
    free(s->bank);
    free(s->ms.l); /* l and r are one block */
    memset(s, 0, sizeof *s);
}
#ifdef SC_FX_SELECTOR_H
static inline void fresh_routes(void) {
    for (unsigned i = 0; i < SC_PFX_UNITS; ++i) fresh_instance(&sc_pfx_routes[i].dsp);
    memset(sc_pfx_routes, 0, sizeof sc_pfx_routes);
}
#endif
#ifdef CFX_READY /* engine_ui_hook.c is included: the new Color FX engine's channels */
static inline void fresh_cfxn(void) {
    for (unsigned i = 0; i < CFX_CHANNELS; ++i) free(cfxn[i].mem);
    memset(cfxn, 0, sizeof cfxn);
}
#endif
#endif
