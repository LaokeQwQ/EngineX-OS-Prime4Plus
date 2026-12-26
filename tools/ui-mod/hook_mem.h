/* Memory a feature takes when it is first used.
 *
 * Engine calls mlockall for its current and all future mappings, so every byte this library maps is taken from the deck for
 * good, used or not: a static table for an effect costs its whole size on a player without a mixer too (62 MB in 5.4.0.4 r3).
 * Large tables are therefore pointers, and sc_mem_take() fills them in when the DJ first uses the feature.
 *
 * Normal threads only, never the audio thread. The block is zero and every page of it has been written, so the audio thread
 * does not fault in it, not even where Engine's lock is missing. The caller publishes it with a release store that the audio
 * thread reads with acquire (a bank going READY, a flag). It is never given back. NULL: there is no memory, the caller leaves
 * the feature off; the log says so once per `said`. */
#ifndef SC_HOOK_MEM_H
#define SC_HOOK_MEM_H
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

#ifndef SC_MEM_CALLOC
#define SC_MEM_CALLOC(bytes) calloc(1, (bytes)) /* tests: an allocation that fails */
#endif

static inline void *sc_mem_take(size_t bytes, const char *what, int *said) {
    unsigned char *p = SC_MEM_CALLOC(bytes);
    if (!p) {
        if (!*said) fprintf(stderr, "engine-ui-hook: no memory for %s (%zu KB): it stays off\n", what, bytes / 1024u);
        *said = 1;
        return NULL;
    }
    /* volatile: the compiler knows calloc's bytes are zero and would leave a memset out */
    for (size_t at = 0; at < bytes; at += 4096u) *(volatile unsigned char *)(p + at) = 0;
    *(volatile unsigned char *)(p + bytes - 1u) = 0;
    return p;
}
#endif
