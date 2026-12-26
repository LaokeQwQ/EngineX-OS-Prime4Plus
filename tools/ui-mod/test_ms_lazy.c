/* An effect that is off costs no memory, one that is on has all of it in place before the audio thread can see it, and one
 * that finds none stays off. Engine locks every mapping, so a table that is only mapped is already lost to the deck. */
#define _GNU_SOURCE
#include <stdlib.h>
static size_t taken;     /* bytes the effects asked for so far */
static int refuse;       /* 1: there is no memory */
static void *test_calloc(size_t bytes) { taken += bytes; return refuse ? NULL : calloc(1, bytes); }
#define SC_MEM_CALLOC(bytes) test_calloc(bytes)
#include "fx_selector.h"
#include <assert.h>
#include <sys/mman.h>
#include <unistd.h>

/* Every page that lies wholly inside the block is there (and not the shared zero page: mincore counts that one too, so the
 * test of the written pages is the page count of the process, below). */
static void all_resident(const void *block, size_t bytes) {
    size_t page = (size_t)sysconf(_SC_PAGESIZE);
    uintptr_t from = ((uintptr_t)block + page - 1) & ~(uintptr_t)(page - 1), to = ((uintptr_t)block + bytes) & ~(uintptr_t)(page - 1);
    for (uintptr_t at = from; at < to; at += page) {
        unsigned char there = 0;
        assert(!mincore((void *)at, page, &there) && (there & 1));
    }
}
static size_t resident_bytes(void) {
    unsigned long size = 0, resident = 0;
    FILE *f = fopen("/proc/self/statm", "r");
    assert(f && fscanf(f, "%lu %lu", &size, &resident) == 2);
    fclose(f);
    return resident * (size_t)sysconf(_SC_PAGESIZE);
}

int main(void) {
    static struct sc_pfx_instance fx;
    float l[64], r[64], dry[64];
    for (unsigned i = 0; i < 64; ++i) dry[i] = l[i] = r[i] = 0.01f * (float)i;

    /* Off: six units of the selector together cost less than a few pages. */
    assert(sizeof sc_pfx_routes < 8192 && sizeof fx < 1024);
    assert(!taken && !fx.bank && !fx.ms.l);

    /* No memory: nothing is published, the track passes untouched, and the next try is a fresh one. */
    refuse = 1;
    assert(!sc_pfx_instance_prepare(&fx) && !sc_pfx_instance_prepare(&fx) && !sc_ms_prepare(&fx.ms));
    assert(!fx.bank && fx.bank_state[0] == SC_PFX_DIRTY && fx.bank_state[1] == SC_PFX_DIRTY && fx.ms.ready == 0 && !fx.ms.l);
    fx.time_ms = 500;
    assert(!sc_pfx_process(&fx, l, r, 64, SC_PFX_DUB_ECHO, 0.5f, 0.5f, 1.0f));
    assert(!memcmp(l, dry, sizeof l) && !memcmp(r, dry, sizeof r));
    refuse = 0;

    /* On: both banks at once, written page by page; the echo ring is not touched before it is asked for. */
    size_t before = resident_bytes();
    taken = 0;
    assert(sc_pfx_instance_prepare(&fx));
    assert(taken == 2 * sizeof(struct sc_pioneer_fx) && fx.bank && fx.bank_state[0] == SC_PFX_READY && fx.bank_state[1] == SC_PFX_READY);
    all_resident(fx.bank, taken);
    assert(resident_bytes() - before >= taken / 10 * 9);
    assert(fx.ms.ready == 0 && !fx.ms.l);
    void *bank = fx.bank;
    before = resident_bytes();
    taken = 0;
    assert(sc_ms_prepare(&fx.ms));
    assert(taken == 2u * SC_MS_RING * sizeof(float) && fx.ms.ready == 2 && fx.ms.r == fx.ms.l + SC_MS_RING);
    all_resident(fx.ms.l, taken);
    assert(resident_bytes() - before >= taken / 10 * 9);

    /* Once taken it stays: no second block, however often the worker comes by or the effect starts over. */
    void *ring = fx.ms.l;
    taken = 0;
    for (unsigned i = 0; i < 100; ++i) {
        assert(sc_pfx_instance_prepare(&fx) && sc_ms_prepare(&fx.ms));
        assert(sc_pfx_process(&fx, l, r, 64, 1 + (int)(i % 6), 0.5f, 0.5f, 1.0f));
        if (i % 10 == 9) sc_pfx_instance_reset(&fx);
    }
    assert(!taken && fx.bank == bank && fx.ms.l == ring);
    puts("test_ms_lazy PASS (off costs nothing; on is faulted in before publication; without memory it stays off)");
    return 0;
}
