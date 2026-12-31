/* Standalone, no Engine and no real controls: gcc -std=gnu11 -O2 -Wall -Wextra -Werror test_stem_roll_control.c -pthread */
#define _GNU_SOURCE
#include <assert.h>
#include <pthread.h>
#include <sched.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static char roll_dir[] = "/tmp/enginex-roll-test-XXXXXX";
static char roll_path[128];
#define SC_ROLL_DIR roll_dir
#define SC_ROLL_PATH roll_path
#include "stem_roll_control.h"

static struct sc_roll_slot *slots;

static void tick(uint64_t ns)
{
    const struct timespec began = {.tv_sec = (time_t)(ns / 1000000000u), .tv_nsec = (long)(ns % 1000000000u)};
    sc_roll_clock(&began);
}

static uint64_t epoch(void)
{
    return ((uint64_t)sc_roll_control.epoch_hi << 32) | sc_roll_control.epoch_lo;
}

static void post(unsigned n, uint32_t seq, uint32_t serial, uint32_t div, uint32_t start, uint64_t time_ns, uint64_t id)
{
    struct sc_roll_slot *s = &slots[n];
    assert(n < 8 && seq && !(seq & 1u));
    __atomic_store_n(&s->seq, seq - 1, __ATOMIC_RELAXED);
    __atomic_thread_fence(__ATOMIC_RELEASE);
    __atomic_store_n(&s->serial, serial, __ATOMIC_RELAXED);
    __atomic_store_n(&s->div, div, __ATOMIC_RELAXED);
    __atomic_store_n(&s->start, start, __ATOMIC_RELAXED);
    __atomic_store_n(&s->time_lo, (uint32_t)time_ns, __ATOMIC_RELAXED);
    __atomic_store_n(&s->time_hi, (uint32_t)(time_ns >> 32), __ATOMIC_RELAXED);
    __atomic_store_n(&s->id_lo, (uint32_t)id, __ATOMIC_RELAXED);
    __atomic_store_n(&s->id_hi, (uint32_t)(id >> 32), __ATOMIC_RELEASE);
    __atomic_store_n(&s->seq, seq, __ATOMIC_RELEASE);
}

static struct sc_roll_command get(unsigned slot)
{
    return sc_roll_command_for(slot / 2, slot % 2 ? 2 : 0);
}

static void setup(void)
{
    assert(mkdtemp(roll_dir));
    int length = snprintf(roll_path, sizeof roll_path, "%s/stem-roll", roll_dir);
    assert(length > 0 && (size_t)length < sizeof roll_path);
    sc_roll_settings(0);
    assert(!sc_roll_ready() && access(roll_path, F_OK) != 0 && !get(0).div);
    int fd = open(roll_path, O_RDWR | O_CREAT | O_EXCL, 0600);
    assert(fd >= 0);
    const char other[257] = {0};
    assert(write(fd, other, sizeof other) == (ssize_t)sizeof other);
    sc_roll_settings(1);
    struct stat st, same;
    assert(!sc_roll_ready() && !fstat(fd, &st) && st.st_size == 257);
    assert(close(fd) == 0 && unlink(roll_path) == 0);

    /* The writer started first, and the existing slot belongs to the previous session. */
    fd = open(roll_path, O_RDWR | O_CREAT | O_EXCL, 0600);
    const struct sc_roll_slot old = {2, 1, 4, UINT32_MAX, 1, 0, 21, 0};
    assert(fd >= 0 && write(fd, &old, sizeof old) == (ssize_t)sizeof old);
    sc_roll_settings(1);
    assert(sc_roll_ready() && !fstat(fd, &st) && st.st_size == 256);
    assert(!stat(roll_path, &same) && st.st_dev == same.st_dev && st.st_ino == same.st_ino);
    slots = mmap(NULL, 256, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
    assert(slots != MAP_FAILED && !memcmp(slots, &old, sizeof old) && close(fd) == 0);
}

static void mapping_and_lease(void)
{
    const uint64_t e = epoch();
    tick(e);
    assert(!get(0).div);
    post(0, 4, 1, 4, UINT32_MAX, e + 1, 21); /* even a new keep cannot revive a pre-enable press */
    post(1, 2, 1, 8, 0, e - 1, 27);
    tick(e + 1);
    assert(!get(0).div && !get(1).div);

    const uint64_t at = ((e + 500000000u) | UINT32_MAX) - 100000000u; /* low word wraps at the first keep */
    const uint64_t id = UINT64_C(1) << 48;
    for (unsigned i = 0; i < 8; ++i) post(i, 6, i + 2, 1u << (i % 6), i ? i * 100 : UINT32_MAX, at, id + i);
    tick(at);
    sc_roll_settings(1); /* periodic config refresh does not restart a command */
    assert(e == epoch());
    for (unsigned i = 0; i < 8; ++i) {
        const struct sc_roll_command c = get(i);
        assert(c.serial == i + 2 && c.div == (1u << (i % 6)) && c.start == (i ? i * 100 : UINT32_MAX));
    }
    assert(!sc_roll_command_for(4, 0).div && !sc_roll_command_for(0, 1).div && !sc_roll_command_for(3, 3).div);

    const uint64_t keep = at + 200000000u;
    post(0, 8, 2, 1, UINT32_MAX, keep, id);
    tick(keep - 1);
    assert(get(0).div == 1);
    post(1, 8, 3, 0, 100, keep, id + 1);
    tick(keep);
    assert(get(0).div == 1 && get(1).serial == 3 && !get(1).div);
    __atomic_store_n(&slots[0].seq, 9, __ATOMIC_RELEASE);
    __atomic_store_n(&slots[0].start, 33, __ATOMIC_RELEASE); /* writer pauses in mid-update */
    tick(keep + SC_ROLL_TTL_NS - 1);
    assert(get(0).div == 1 && get(0).start == UINT32_MAX && !get(2).div);
    tick(keep + SC_ROLL_TTL_NS);
    assert(!get(0).div);
    post(0, 10, 2, 1, UINT32_MAX, keep + SC_ROLL_TTL_NS, id);
    tick(keep + SC_ROLL_TTL_NS + 1);
    assert(!get(0).div); /* after expiry only a new down can start a roll */
}

static void ordering(void)
{
    const struct sc_roll_slot *first_map = sc_roll_control.feed;
    sc_roll_settings(0);
    assert(!sc_roll_ready() && !get(0).div);
    sc_roll_settings(1);
    assert(sc_roll_ready() && first_map == sc_roll_control.feed && !get(0).div);
    const uint64_t t = epoch() + 20000000u;
    post(0, UINT32_MAX - 1, UINT32_MAX, 16, 0, t, 42);
    tick(t);
    assert(get(0).div == 16 && get(0).start == 0);
    post(0, 2, 1, 32, 1, t + 1, 43);
    tick(t + 1);
    assert(get(0).div == 32 && get(0).serial == 1);
    post(0, 4, 1, 0, 1, t + 2, 43);
    tick(t + 2);
    assert(!get(0).div);
    post(0, 6, 1, 32, 1, t + 3, 43); /* a late keep after release */
    tick(t + 3);
    assert(!get(0).div);
    post(0, 8, 7, 4, 0, t + 4, 44);
    tick(t + 4);
    assert(get(0).div == 4);

    /* Each change is invalid on its own. */
    post(0, 6, 8, 4, 0, t + 5, 45); tick(t + 5); assert(!get(0).div);  /* seq went back */
    post(0, 10, 6, 4, 0, t + 6, 45); tick(t + 6); assert(!get(0).div); /* serial went back */
    post(0, 12, 8, 4, 0, t + 3, 45); tick(t + 7); assert(!get(0).div); /* stamp went back */
    post(0, 14, 8, 4, 0, t + 8, 43); tick(t + 8); assert(!get(0).div); /* old id */
    post(0, 16, 8, 4, 0, t + 10, 45); tick(t + 9); assert(!get(0).div); /* not yet */
    post(0, 18, 8, 3, 0, t + 10, 45); tick(t + 10); assert(!get(0).div);
    post(0, 20, 8, 64, 0, t + 11, 45); tick(t + 11); assert(!get(0).div);
    post(0, 22, 0, 4, 0, t + 12, 45); tick(t + 12); assert(!get(0).div);
    post(0, 24, 8, 4, 0, t + 13, 0); tick(t + 13); assert(!get(0).div);
    post(0, 26, 8, 4, 0, t + 14, UINT64_C(1) << 53); tick(t + 14); assert(!get(0).div);
    const uint64_t later = t + UINT64_C(5000000004);
    post(0, 28, 8, 4, 0, later, 1); tick(later); assert(get(0).div == 4);
    sc_roll_settings(0);
    assert(!get(0).div);
    sc_roll_settings(1);
    tick(later + 1);
    assert(!get(0).div); /* no stale sound across re-enables, even with the same mapping */
}

static void stem_actions(void)
{
    sc_roll_settings(0);
    sc_roll_settings(1);
    const uint64_t t = epoch() + UINT64_C(6000000000);
    unsigned i = 200;
    const uint32_t lengths[] = {1, 2, 4, 8, 12, 16};
    for (unsigned option = 0; option <= 2; ++option) {
        for (unsigned space = 0; space < 2; ++space) for (uint32_t beats = 4; beats <= 32; beats *= 2) {
            const uint32_t cmd = 0x1000u | (space << 11) | (option << 8) | beats;
            assert(sc_roll_action(cmd, 1) == SC_ROLL_BUILD && !sc_roll_action(cmd, 0));
            post(1, 2 * i, i, cmd, 72000, t + i, i);
            tick(t + i);
            assert(get(1).div == cmd && get(1).start == 72000);
            ++i;
        }
        for (unsigned note = 0; note <= 24; ++note) {
            const uint32_t cmd = 0x3000u | (option << 8) | note;
            assert(sc_roll_action(cmd, 0) == SC_ROLL_KEY && !sc_roll_action(cmd, 1));
            post(0, 2 * i, i, cmd, UINT32_MAX, t + i, i);
            tick(t + i);
            assert(get(0).div == cmd);
            ++i;
        }
    }
    for (unsigned decay = 0; decay <= 1; ++decay)
        for (unsigned note = 0; note <= 4; ++note)
            for (unsigned j = 0; j < sizeof lengths / sizeof *lengths; j++) {
                const uint32_t cmd = 0x2000u | (decay << 11) | (note << 8) | lengths[j];
                assert(sc_roll_action(cmd, 0) == SC_ROLL_WORD && !sc_roll_action(cmd, 1));
                post(0, 2 * i, i, cmd, 48000, t + i, i);
                tick(t + i);
                assert(get(0).div == cmd);
                ++i;
            }
    const uint32_t bad[] = {0x1003, 0x1308, 0x1b08, 0x2000, 0x2504, 0x2d04, 0x2003, 0x3019, 0x330c, 0x11004, UINT32_MAX};
    for (unsigned j = 0; j < sizeof bad / sizeof *bad; ++j)
        assert(!sc_roll_action(bad[j], 0) && !sc_roll_action(bad[j], 1));
    post(0, 2 * i, i, 0x1004, 0, t + i, i); /* no drum effect on vocals */
    post(1, 2 * i, i, 0x2004, 0, t + i, i);
    tick(t + i);
    assert(!get(0).div && !get(1).div);
}

static unsigned started, done;
static uint64_t block_time;

static void *other_device(void *arg)
{
    (void)arg;
    __atomic_store_n(&started, 1, __ATOMIC_RELEASE);
    do {
        tick(block_time); /* two output threads can enter at once */
        const struct sc_roll_command c = sc_roll_command_for(3, 2);
        if (c.div) assert(c.serial && c.start == ~c.serial && c.div == (1u << (c.serial % 6)));
    } while (!__atomic_load_n(&done, __ATOMIC_ACQUIRE));
    return NULL;
}

static void concurrent(void)
{
    sc_roll_settings(0);
    sc_roll_settings(1);
    block_time = epoch() + UINT64_C(6000000000);
    pthread_t other;
    assert(!pthread_create(&other, NULL, other_device, NULL));
    while (!__atomic_load_n(&started, __ATOMIC_ACQUIRE)) sched_yield();
    for (unsigned i = 100; i <= 10000; ++i) {
        post(7, i * 2, i, 1u << (i % 6), ~i, block_time, i);
        tick(block_time);
    }
    __atomic_store_n(&done, 1, __ATOMIC_RELEASE);
    assert(!pthread_join(other, NULL));
    tick(block_time);
    assert(get(7).serial == 10000);
}

int main(void)
{
    setup();
    mapping_and_lease();
    ordering();
    stem_actions();
    concurrent();
    sc_roll_settings(0);
    assert(!munmap(slots, 256));
    assert(!unlink(roll_path) && !rmdir(roll_dir));
    puts("Vocal/Drum Roll controls: mapping, leases, ordering and concurrency OK");
    return 0;
}
