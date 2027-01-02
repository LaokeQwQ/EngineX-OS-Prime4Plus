/* Included below engine_ui_hook.c in the armhf Stems harness. Generated
 * levels and a synthetic monotonic clock; no deck, playback, or sleeping. */
#ifndef TEST_STEM_NATIVE_METER_H
#define TEST_STEM_NATIVE_METER_H

#include <assert.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static void sc_nv_test_feed(unsigned d, uint32_t load, int64_t frame, double rate,
                            unsigned n, unsigned piece, float a, float b)
{
    static float l[1024], r[1024];
    assert(piece && piece <= 1024);
    for (unsigned i = 0; i < piece; i++) { l[i] = a; r[i] = b; }
    while (n) {
        const unsigned count = n < piece ? n : piece;
        sc_nv_feed(d, load, frame, rate, count, l, r);
        frame += count;
        n -= count;
    }
}

static void sc_nv_test_read(struct sc_nv_row rows[4])
{
    const int fd = open(sc_nv_test_path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
    struct stat st;
    assert(fd >= 0 && !fstat(fd, &st) && st.st_size == 128);
    assert(read(fd, rows, 128) == 128 && !close(fd));
    const struct sc_nv_row empty = {0};
    for (unsigned d = 0; d < 4; d++) {
        const struct sc_nv_row *r = &rows[d];
        if (!r->seq) {
            assert(!memcmp(r, &empty, 32));
            continue;
        }
        assert(!(r->seq & 1u) && !memcmp(r->magic, "EXV1", 4));
        assert(r->stamp_ns && r->level <= 100 && r->end_seq == r->seq);
    }
}

static void test_stem_native_meter(void)
{
    char dir[] = "/tmp/enginex-meter-test-XXXXXX", path[128], other[128];
    uint32_t loads[4] = {0, 7, 1, UINT32_MAX};
    struct sc_nv_row rows[4], first;
    uint64_t now = UINT64_C(9000000000);
    const uint64_t tick = UINT64_C(100000000);
    assert(!sc_nv_test_path && sc_nv_open() < 0 && mkdtemp(dir));
    snprintf(path, sizeof path, "%s/meter", dir);
    snprintf(other, sizeof other, "%s/other", dir);
    sc_nv_test_path = path;
    /* Never truncate or write through a link to another file. */
    const int file = open(other, O_RDWR | O_CREAT | O_EXCL, 0600);
    assert(file >= 0 && !symlink(other, path));
    assert(sc_nv_open() == -1 && !unlink(path));
    assert(!link(other, path) && sc_nv_open() == -1 && !unlink(path));
    assert(!close(file) && !unlink(other));
    const int bad = open(path, O_RDWR | O_CREAT | O_EXCL, 0600);
    struct stat st;
    assert(bad >= 0 && !ftruncate(bad, 129) && sc_nv_open() == -1);
    assert(!fstat(bad, &st) && st.st_size == 129 && !close(bad) && !unlink(path));
    assert(!mkfifo(path, 0600) && sc_nv_open() == -1 && !unlink(path));

    sc_nv_enable(0);
    sc_nv_test_feed(0, 0, 0, 48000, 4800, 64, 1.f, 1.f);
    sc_nv_poll(loads);
    sc_nv_enable(1);
    sc_nv_poll_at(loads, now);
    sc_nv_test_feed(0, 0, 48000, 48000, 4799, 64, .01739f, -.01739f);
    sc_nv_poll_at(loads, now += tick);
    assert(!sc_nv_test_writes && access(path, F_OK) < 0);
    sc_nv_enable(1); /* settings reload preserves the partial bin */
    sc_nv_test_feed(0, 0, 52799, 48000, 1, 1, .01739f, -.01739f);
    sc_nv_test_feed(1, 7, 0, 44100, 4410, 558, 0.f, .1f);
    sc_nv_test_feed(2, 1, 0, 8000, 800, 137, .001f, .001f);
    sc_nv_test_feed(3, UINT32_MAX, 0, 192000, 19200, 1024, .03162f, .03162f);
    sc_nv_poll_at(loads, now += tick);
    sc_nv_test_read(rows);
    assert(sc_nv_test_writes == 1 && sc_nv_worker.fd >= 0);
    const int held = sc_nv_worker.fd;
    for (unsigned d = 0; d < 4; d++) {
        assert(rows[d].stamp_ns == now && rows[d].loads == loads[d]);
        assert(rows[d].position_ms == (d ? 100u : 1100u));
    }
    assert(rows[0].level == 50 && rows[1].level == 100 && rows[2].level == 0 && rows[3].level == 100);
    first = rows[0];
    sc_nv_poll_at(loads, now += tick);
    assert(sc_nv_test_writes == 1);
    /* Changing the load and a render-side drop retire the respective
     * rows immediately, without refreshing the other decks' timestamps. */
    loads[1]++;
    sc_nv_drop(2);
    sc_nv_drop(2);
    sc_nv_test_feed(3, UINT32_MAX, 19200, 192000, 19200, 64, 0.f, 0.f);
    sc_nv_poll_at(loads, now += tick);
    sc_nv_test_read(rows);
    assert(sc_nv_worker.fd == held && sc_nv_test_writes == 2);
    assert(!memcmp(&first, rows, 32) && !rows[1].seq && !rows[2].seq);
    assert(rows[3].stamp_ns == now && rows[3].level == 0 && rows[3].position_ms == 200);
    sc_nv_test_feed(1, 7, 4410, 44100, 4410, 64, 1.f, 1.f); /* old source after load */
    sc_nv_poll_at(loads, now += tick);
    loads[1] = 7;
    sc_nv_poll_at(loads, now += tick);
    sc_nv_test_read(rows);
    assert(!rows[0].seq && !rows[1].seq && rows[3].seq);
    sc_nv_poll_at(loads, now += SC_NV_TTL_NS);
    sc_nv_test_read(rows);
    assert(!rows[3].seq);
    const unsigned idle = sc_nv_test_writes;
    sc_nv_poll_at(loads, now += tick);
    assert(sc_nv_test_writes == idle);

    /* Seek, rate change, load change, then a missing plane midway through
     * the bin: no partial window can bleed into the next song. */
    for (unsigned d = 0; d < 4; d++)
        sc_nv_test_feed(d, loads[d], 0, 48000, 2400, 64, 1.f, 1.f);
    sc_nv_test_feed(0, 0, 48000, 48000, 2400, 64, 0.f, 0.f);
    sc_nv_test_feed(1, 7, 2400, 44100, 2400, 64, 0.f, 0.f);
    sc_nv_test_feed(2, ++loads[2], 2400, 48000, 2400, 64, 0.f, 0.f);
    sc_nv_feed(3, UINT32_MAX, 2400, 48000, 64, NULL, NULL);
    sc_nv_test_feed(3, UINT32_MAX, 2400, 48000, 2400, 64, 0.f, 0.f);
    sc_nv_poll_at(loads, now += tick);
    assert(sc_nv_test_writes == idle);
    sc_nv_test_feed(0, 0, 50400, 48000, 2400, 64, 0.f, 0.f);
    sc_nv_test_feed(1, 7, 4800, 44100, 2010, 64, 0.f, 0.f);
    for (unsigned d = 2; d < 4; d++)
        sc_nv_test_feed(d, loads[d], 4800, 48000, 2400, 64, 0.f, 0.f);
    sc_nv_poll_at(loads, now += tick);
    sc_nv_test_read(rows);
    for (unsigned d = 0; d < 4; d++) assert(rows[d].seq && !rows[d].level);

    /* Lost device/invalid floats and a quick off/on between worker ticks. */
    sc_nv_test_feed(0, 0, 52800, 48000, 128, 64, NAN, 0.f);
    sc_nv_feed(4, 0, 0, 48000, 1, NULL, NULL);
    sc_nv_drop(4);
    sc_nv_poll_at(loads, now += tick);
    sc_nv_test_read(rows);
    assert(!rows[0].seq && rows[1].seq);
    sc_nv_enable(0);
    sc_nv_enable(1);
    sc_nv_poll_at(loads, now += tick);
    sc_nv_test_read(rows);
    for (unsigned d = 0; d < 4; d++) assert(!rows[d].seq);
    sc_nv_test_feed(0, 0, 0, 48000, 4800, 137, .25f, .25f);
    sc_nv_poll_at(loads, now += SC_NV_TTL_NS); /* worker stalled */
    sc_nv_poll_at(loads, now += tick);
    sc_nv_test_read(rows);
    assert(!rows[0].seq);
    sc_nv_test_feed(0, 0, 4800, 48000, 4800, 137, .25f, .25f);
    sc_nv_poll_at(loads, now += tick);
    sc_nv_test_read(rows);
    assert(rows[0].seq && rows[0].level == 100);
    sc_nv_enable(0);
    sc_nv_poll(loads);
    sc_nv_test_read(rows);
    assert(sc_nv_worker.fd == -1 && !rows[0].seq);
    sc_nv_test_path = NULL;
    assert(!unlink(path) && !rmdir(dir));
    puts("native vocal meter: four independent source clocks, load/seek/drop/expiry and idle writes OK");
}
#endif
