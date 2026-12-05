/* Prove default OFF does not fault in the optional rings on the worker,
 * and sc_pfx_instance itself does not embed the 3 MiB ms ring (saving 12 MiB on Color FX). */
#define _GNU_SOURCE
#include "pioneer_fx.h"
#include <assert.h>
#include <stdio.h>
#include <sys/mman.h>
#include <unistd.h>
struct lazy_pair {
    struct sc_pfx_instance dsp;
    struct sc_pfx_ms ms;
};
int main(void) {
    assert(sizeof(struct sc_pfx_instance) < sizeof(struct sc_pfx_ms));
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    size_t bytes = (sizeof(struct lazy_pair) + page - 1) & ~(page - 1);
    struct lazy_pair *s = mmap(NULL, bytes, PROT_READ | PROT_WRITE,
                               MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    assert(s != MAP_FAILED && !madvise(s, bytes, MADV_NOHUGEPAGE));
    s->dsp.ms = &s->ms;
    void *middle = (void *)((uintptr_t)(s->ms.l + SC_MS_RING / 2) & ~(uintptr_t)(page - 1));
    unsigned char resident = 0;
    sc_pfx_instance_prepare(&s->dsp);
    assert(s->ms.ready == 0);
    assert(!mincore(middle, page, &resident) && !(resident & 1));
    sc_ms_prepare(&s->ms);
    assert(s->ms.ready == 2);
    assert(!mincore(middle, page, &resident) && (resident & 1));
    assert(!munmap(s, bytes));
    puts("test_ms_lazy PASS (Color FX decoupled; OFF ring pages untouched; ON prepared before publication)");
    return 0;
}
