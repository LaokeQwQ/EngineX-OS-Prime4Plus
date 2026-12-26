// A shadow lane on the other player's own line (shadow_line.h) and the hook's side of it: what goes out when, how the
// two clocks are compared, and that the lane falls back to stream-sync's feed when the other player says nothing.
// arm-linux-gnueabihf-gcc -O1 -g -Wall -Wextra -Werror -fsanitize=address,undefined -fno-sanitize-recover=undefined -static-libasan -static-libubsan -o test_shadow_line test_shadow_line.c -ldl -lpthread -lm
// ./test_shadow_line   (native armhf on the build host)
#define ENGINE_UI_HOOK_TEST
#define SHADOW_POSITION_FEED_PATH "/tmp/enginex-shadow-line-test/shadow-position"
#include "engine_ui_hook.c"
#include <assert.h>

int hook_test_engine;

#define MS UINT64_C(1000000)
#define SEC UINT64_C(1000000000)
#define NEAR(a, b, tol) assert(sl_abs((double)(a) - (double)(b)) <= (tol))

// Engine's audio blocks: 450 frames at 48 kHz, as a player hands them to the waveform.
#define BLOCK_NS 9375000.0
// What Engine gives as a block's length need not be the time to the next one: 450 / 44100 s on the bench (recorded).
static double named_length = 450.0 / 44100;
struct deck { double pos, rate; uint64_t at; }; // samples a second
static int play_block(struct sl_own *o, unsigned d, struct deck *k) {
    double p0 = k->pos, p1 = p0 + k->rate * BLOCK_NS / 1e9;
    int moved = sl_own_block(o, d, p0, p1, named_length, (double)k->at / 1e9, k->at);
    k->pos = p1, k->at += (uint64_t)BLOCK_NS;
    return moved;
}
// Plays n blocks; every line told meanwhile runs within ms of the deck, and at the end nothing new is told.
static int run_blocks(struct sl_own *o, struct deck *k, int n, double ms) {
    int told = 0;
    for (int i = 0; i < n; i++) {
        told += play_block(o, 0, k);
        struct sl_line l;
        assert(sl_get(&o->slot[0], &l));
        NEAR(sl_line_at(&l, k->at), k->pos, ms * 44.1);
    }
    return told;
}

static void test_a_line_is_told_when_the_deck_leaves_it(void) {
    static struct sl_own o;
    struct deck k = {.pos = 441000, .rate = 0, .at = 100 * SEC};
    assert(play_block(&o, 0, &k) == 1);             // the first is new
    assert(run_blocks(&o, &k, 50, 0.01) == 0);      // it stands: nothing to say
    k.rate = 44100;
    assert(play_block(&o, 0, &k) == 1);             // PLAY, told by its first block
    assert(run_blocks(&o, &k, 20, 2.5) <= 6);       // whose speed is off by what Engine's length is: 2 ms at most, then found
    assert(run_blocks(&o, &k, 6400, 0.3) == 0);     // a minute on one line
    struct sl_line l;
    assert(sl_get(&o.slot[0], &l));
    NEAR(l.rate, 44100, 1);
    k.pos += 44100 * 0.05;                          // a cue 50 ms on keeps the speed: one line, exact at once
    assert(play_block(&o, 0, &k) == 1 && run_blocks(&o, &k, 200, 0.3) == 0);
    k.rate = 44100 * 1.07;                          // a nudge
    assert(play_block(&o, 0, &k) + play_block(&o, 0, &k) >= 1);
    assert(run_blocks(&o, &k, 40, 0.8) <= 6);
    k.rate = 44100;
    play_block(&o, 0, &k), play_block(&o, 0, &k);
    run_blocks(&o, &k, 20, 0.8);
    assert(run_blocks(&o, &k, 100, 0.3) == 0);
    k.rate = -88200;                                // a hand on the platter, backwards
    assert(play_block(&o, 0, &k) == 1);
    run_blocks(&o, &k, 10, 4);
    k.rate = 0;                                     // and pause
    assert(play_block(&o, 0, &k) == 1 && play_block(&o, 0, &k) == 0);
    assert(sl_get(&o.slot[0], &l) && l.rate == 0 && l.pos == k.pos);
    k.rate = 44100;                                 // PLAY again: the length's error is known by now
    assert(play_block(&o, 0, &k) == 1 && run_blocks(&o, &k, 300, 0.3) <= 1);
    // The same block drawn twice (two frames in one block), no block yet, or not a number: nothing changes.
    assert(sl_get(&o.slot[0], &l));
    uint32_t count = l.count;
    assert(!sl_own_block(&o, 0, o.run[0].seen_pos, o.run[0].seen_pos + 413, named_length, o.run[0].seen_at, k.at));
    assert(!sl_own_block(&o, 0, 1, 2, 0, 5, k.at) && !sl_own_block(&o, 0, NAN, 2, 9, 5, k.at) && !sl_own_block(&o, 4, 1, 2, 9, 5, k.at));
    assert(sl_get(&o.slot[0], &l) && l.count == count);
    puts("a deck's line is told at its start, its stop and each departure, and at no other time: PASS");
}

// However wrong the named length is, the speed is found from the blocks themselves.
static void test_a_length_that_is_far_off(void) {
    for (int half = 0; half < 2; half++) {
        static struct sl_own o;
        memset(&o, 0, sizeof o);
        named_length = half ? BLOCK_NS / 2e9 : BLOCK_NS / 5e8;
        struct deck k = {.pos = 1000, .rate = 48000, .at = 100 * SEC};
        run_blocks(&o, &k, 10, 20);
        assert(run_blocks(&o, &k, 1000, 0.3) <= 1);
        k.pos += 480000; // a cue: the speed is known
        assert(play_block(&o, 0, &k) == 1 && run_blocks(&o, &k, 200, 0.3) == 0);
        k.rate = 0;
        assert(play_block(&o, 0, &k) == 1);
        k.rate = 48000;
        assert(play_block(&o, 0, &k) == 1 && run_blocks(&o, &k, 200, 0.3) <= 1);
    }
    named_length = 450.0 / 44100;
    puts("a block length that names half or twice the speed is seen through: PASS");
}

// The screen draws every frame, not every block, and at times a frame comes late: the line is as exact.
static void test_the_screen_skips_blocks(void) {
    static struct sl_own o;
    struct deck k = {.pos = 0, .rate = 44100 * 1.04, .at = 100 * SEC};
    unsigned rnd = 3;
    int told = 0;
    for (int i = 0; i < 2000; i++) {
        rnd = rnd * 1103515245u + 12345u;
        unsigned skip = rnd >> 16 & 1;
        if (i % 97 == 0) skip = 12;
        k.pos += skip * k.rate * BLOCK_NS / 1e9, k.at += skip * (uint64_t)BLOCK_NS;
        told += play_block(&o, 0, &k);
        struct sl_line l;
        assert(sl_get(&o.slot[0], &l));
        if (i > 20) NEAR(sl_line_at(&l, k.at), k.pos, 0.3 * 44.1);
    }
    assert(told < 10);
    puts("blocks the screen did not draw change nothing: PASS");
}

static void test_a_loop_is_a_line_per_turn(void) {
    static struct sl_own o;
    struct deck k = {.pos = 100000, .rate = 44100, .at = 100 * SEC};
    run_blocks(&o, &k, 100, 2.5);
    for (int turn = 0; turn < 20; turn++) { // half a second, over and over
        assert(play_block(&o, 0, &k) == (turn > 0));
        assert(run_blocks(&o, &k, 53, 0.3) == 0);
        k.pos -= 54 * 44100 * BLOCK_NS / 1e9;
    }
    puts("each turn of a loop is one new line, exact at once: PASS");
}

// The other clock runs 7 s ahead and 60 ppm fast; the trip takes 1.8 ms and at times up to 25 ms more, one way.
static void test_clock(void) {
    static struct sl_peer p;
    const int64_t base = INT64_C(7000000000);
    uint64_t now = 1000 * SEC;
    unsigned rnd = 7;
    double worst = 0;
    int64_t last = 0;
    for (int i = 0; i < 600; i++, now += 100 * MS) {
        rnd = rnd * 1103515245u + 12345u;
        uint64_t there = 900000, back = 900000;
        if (rnd >> 16 & 1) there += (rnd >> 8 & 0xff) * 98000;
        else back += (rnd >> 20 & 0xff) * 30000;
        int64_t ahead = base + (int64_t)((now - 1000 * SEC) * 60 / 1000000);
        uint64_t got = now + there + (uint64_t)ahead, sent = got + 200000;
        sl_clock(&p, now, got, sent, now + there + back + 200000);
        assert(p.known);
        double off = sl_abs((double)(p.ahead_ns - ahead));
        if (i > 10 && off > worst) worst = off;
        if (i > 10) assert(p.ahead_ns - last <= 200000 && last - p.ahead_ns <= 200000); // no step a DJ could see
        last = p.ahead_ns;
    }
    assert(worst < 1.0e6); // under a millisecond
    int64_t have = p.ahead_ns;
    sl_clock(&p, now, now - 5 * SEC, now, now + MS); // times that cannot be: ignored
    sl_clock(&p, now + MS, now, now, now);
    assert(p.ahead_ns == have);
    // The other unit was restarted: its clock starts at 0, and counts at once.
    memset(p.clock, 0, sizeof p.clock);
    for (int i = 0; i < 2; i++, now += 5 * SEC) sl_clock(&p, now, 60 * SEC, 60 * SEC, now + 2 * MS);
    printf("clock: worst %.0f us\n", worst / 1000);
    puts("the two clocks are compared to under a millisecond over an uneven network, without a step: PASS");
}

static struct sl_packet answer(uint64_t sent, double pos, double rate) {
    struct sl_packet k = {.magic = SL_MAGIC, .type = SL_LINES, .size = sizeof k, .sent_ns = sent};
    k.deck[0] = (struct sl_line){.pos = pos, .rate = rate, .at_ns = sent, .flags = SL_LINE_KNOWN | SL_LINE_DRAWN};
    return k;
}

static void test_answers(void) {
    static struct sl_peer peers[SL_PEERS];
    uint32_t ip = inet_addr("192.168.1.20"), other = inet_addr("192.168.1.99");
    uint64_t now = 50 * SEC;
    double at = -1;
    peers[1].ip = ip;
    struct sl_packet k = answer(now, 1000, 44100);
    assert(!sl_take(peers, other, &k, sizeof k, now)); // a player nobody asked
    assert(!sl_take(peers, ip, &k, sizeof k - 1, now));
    k.magic++;
    assert(!sl_take(peers, ip, &k, sizeof k, now));
    k.magic--;
    assert(sl_take(peers, ip, &k, sizeof k, now) && !sl_follow(peers, ip, 1, now, &at)); // its clock is not known yet
    k.echo_ns = now, k.got_ns = k.sent_ns = now + 1; // the answer to a question
    assert(sl_take(peers, ip, &k, sizeof k, now + 2) && sl_follow(peers, ip, 1, now + 100 * MS, &at));
    NEAR(at, 1000 + 4410, 2);
    assert(!sl_follow(peers, ip, 2, now, &at) && !sl_follow(peers, ip, 0, now, &at) && !sl_follow(peers, ip, 5, now, &at) && !sl_follow(peers, other, 1, now, &at));
    // Overtaken on the way: the newer line stays. A clock that starts again (the unit was restarted) is taken.
    struct sl_packet newer = answer(now + 200 * MS, 90000, 0), older = answer(now + 100 * MS, 5, 0);
    assert(sl_take(peers, ip, &newer, sizeof newer, now + 201 * MS) && !sl_take(peers, ip, &older, sizeof older, now + 202 * MS));
    assert(sl_follow(peers, ip, 1, now + 202 * MS, &at) && at == 90000);
    struct sl_packet again = answer(3 * SEC, 77, 0);
    assert(sl_take(peers, ip, &again, sizeof again, now + 300 * MS) && sl_follow(peers, ip, 1, now + 300 * MS, &at) && at == 77);
    again.sent_ns++, again.deck[0].flags = SL_LINE_KNOWN; // not drawn just now: told apart
    assert(sl_take(peers, ip, &again, sizeof again, now + 310 * MS) && sl_follow(peers, ip, 1, now + 310 * MS, &at) == 2 && at == 77);
    again.sent_ns++, again.deck[0].flags = SL_LINE_KNOWN | SL_LINE_DRAWN;
    assert(sl_take(peers, ip, &again, sizeof again, now + 320 * MS) && sl_follow(peers, ip, 1, now + 320 * MS, &at) == 1);
    // Half a second of silence, a deck that is not drawn, a position that is no number: the lane has no line.
    assert(!sl_follow(peers, ip, 1, now + 900 * MS, &at));
    again.sent_ns++, again.deck[0].flags = 0;
    assert(sl_take(peers, ip, &again, sizeof again, now + SEC) && !sl_follow(peers, ip, 1, now + SEC, &at));
    again.sent_ns++, again.deck[0].flags = SL_LINE_KNOWN | SL_LINE_DRAWN, again.deck[0].pos = NAN;
    assert(sl_take(peers, ip, &again, sizeof again, now + SEC) && !sl_follow(peers, ip, 1, now + SEC, &at));
    // On cable and Wi-Fi in one network it answers from its other address: taken once that knows a question's time.
    struct sl_packet twin = answer(now + 2 * SEC, 4000, 0);
    peers[1].asked[2] = 12345;
    assert(!sl_take(peers, other, &twin, sizeof twin, now + 2 * SEC));
    twin.echo_ns = 99999, twin.got_ns = 1;
    assert(!sl_take(peers, other, &twin, sizeof twin, now + 2 * SEC));
    twin.echo_ns = 12345;
    assert(sl_take(peers, other, &twin, sizeof twin, now + 2 * SEC) && sl_follow(peers, ip, 1, now + 2 * SEC, &at) && at == 4000);
    twin = answer(now + 2 * SEC + 1, 5000, 0); // and from then on without
    assert(sl_take(peers, other, &twin, sizeof twin, now + 2 * SEC) && sl_follow(peers, ip, 1, now + 2 * SEC, &at) && at == 5000);
    sl_peer_clear(&peers[1]);
    peers[1].ip = ip;
    twin.sent_ns++;
    assert(!sl_take(peers, other, &twin, sizeof twin, now + 2 * SEC)); // a player asked anew
    puts("only an asked player's newest, whole and fresh answer moves the lane: PASS");
}

// ---- the hook's side, on this machine's own network: the player asks itself ----
static struct { unsigned char pad[0x248]; uintptr_t *begin, *end; } planck;
static uintptr_t items[4];
static struct shadow_position_feed_record feed[4];
static struct shadow_drawn drawn[4];
static union { unsigned char bytes[SHADOW_BLOCK_OFFSET + sizeof(struct shadow_block)]; double align; } own_item, copy_item;
static struct shadow_block next_block;
static int updates;
static int stock_position(const void *self) { (void)self; return 77; }
static void stock_update(void *self) { // Engine takes the newest block into the item
    updates++;
    memcpy((char *)self + SHADOW_BLOCK_OFFSET, &next_block, sizeof next_block);
}

static void frame(double pos, double rate) { // the own deck draws a frame at this position
    uint64_t now = shadow_now_ns();
    next_block = (struct shadow_block){.start_position = pos, .end_position = pos + rate * BLOCK_NS / 1e9, .length = BLOCK_NS / 1e9, .start = (double)now / 1e9};
    shadow_update_hook(&own_item);
}

static void setup(void) {
    memset(feed, 0, sizeof feed);
    shadow_feed = feed, shadow_feed_drawn = drawn;
    shadow_position_original = stock_position;
    shadow_update_original = stock_update;
    items[0] = (uintptr_t)&own_item, items[1] = (uintptr_t)&copy_item;
    planck.begin = items, planck.end = items + 2;
    shadow_capture_waveform_item(&planck);
    build = NULL;
    for (size_t i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++)
        if (!strcmp(engine_builds[i].name, "5.4.0")) build = &engine_builds[i];
    assert(build && build->shadow_update_fn == 0x4fa244 && build->shadow_update_slot == build->shadow_vtable_slot - 4);
    memset(shadow_peers, 0, sizeof shadow_peers), memset(&shadow_own, 0, sizeof shadow_own), memset(shadow_want, 0, sizeof shadow_want);
    shadow_watched_until = 0, shadow_asking = 0, shadow_line_ready = 1;
    if (shadow_wake_fd < 0) shadow_wake_fd = eventfd(0, EFD_CLOEXEC | EFD_NONBLOCK);
}

static void record(double position, uint32_t ip, unsigned src) { // stream-sync's feed for slot 2
    struct shadow_position_feed_record *r = &feed[1];
    r->seq |= 1;
    r->active = 1 | src << 8, r->deck = 2, r->source_ip = ip;
    r->position_samples = position, r->rate_samples_per_sec = 0, r->mono_ns = shadow_now_ns();
    r->seq++;
}

static int stop_thread;
static void *turns(void *arg) {
    while (!__atomic_load_n(&stop_thread, __ATOMIC_ACQUIRE)) shadow_line_turn(arg);
    return NULL;
}

static void test_the_hook_asks_and_tells(void) {
    setup();
    struct shadow_line_state s = {.port = 50000 + (uint16_t)(getpid() % 10000)};
    s.fd = shadow_line_open(s.port);
    assert(s.fd >= 0);
    uint32_t me = htonl(INADDR_LOOPBACK);

    // Nobody shows our deck: the update hook runs Engine's own and nothing else.
    frame(5000, 44100);
    assert(updates == 1 && !shadow_own.slot[0].seq);
    // A record without a player (a CDJ): the record's position, and nobody is asked.
    record(1234, 0, 0);
    assert(shadow_position_hook(&copy_item) == 1234 && !shadow_want[1].at && !drawn[1].line_ns && drawn[1].position == 1234);

    pthread_t t;
    assert(!pthread_create(&t, NULL, turns, &s));
    // The slot shows deck 1 of a player: asked at once, and until it answers the record counts.
    record(1234, me, 1);
    assert(shadow_position_hook(&copy_item) == 1234);
    int got = 0, polls = 0;
    for (; polls < 400 && got != 5000; polls++) {
        frame(5000, 0);
        usleep(2000);
        record(1234, me, 1);
        got = shadow_position_hook(&copy_item);
    }
    assert(got == 5000); // from then on the deck's own line, and stream-sync can see it
    assert(drawn[1].position == 5000 && shadow_now_ns() - drawn[1].line_ns < SEC && !drawn[0].line_ns && !drawn[2].line_ns && !drawn[3].line_ns);
    // Every action is there a moment after the frame that shows it (the wait here is this test's own polling).
    double worst = 0;
    for (int i = 0; i < 40; i++) {
        double to = 100000 + i * 50000.0;
        frame(to, 0);
        uint64_t from = shadow_now_ns();
        while (shadow_position_hook(&copy_item) != (int)to && shadow_now_ns() - from < SEC) usleep(100);
        uint64_t took = shadow_now_ns() - from;
        assert(took < 200 * MS);
        if ((double)took > worst) worst = (double)took;
        usleep(3000);
    }
    printf("hook to hook: worst %.1f ms\n", worst / 1e6);
    // It plays: between two answers the lane runs on along the line, to half a millisecond.
    frame(400000, 44100);
    usleep(20000);
    uint64_t t0 = shadow_now_ns();
    double begin = shadow_position_hook(&copy_item);
    for (int i = 0; i < 20; i++) {
        usleep(10000);
        double run = (double)(shadow_now_ns() - t0) / 1e9 * 44100;
        frame(begin + run, 44100);
        NEAR(shadow_position_hook(&copy_item), begin + (double)(shadow_now_ns() - t0) / 1e9 * 44100, 60);
    }
    assert(shadow_position_hook(&own_item) == 77); // the own deck keeps Engine's line

    // A frame of the lane: Engine updates the item once, then draws its parts one after the other. All of them, and the
    // moment they stand for, are the frame's.
    int before = updates;
    shadow_update_hook(&copy_item);
    assert(updates == before + 1);
    int part = shadow_position_hook(&copy_item);
    double want = begin + (double)(shadow_now_ns() - t0) / 1e9 * 44100;
    NEAR(part, want, 60);
    for (int i = 0; i < 8; i++) {
        usleep(4000);
        assert(shadow_position_hook(&copy_item) == part);
    }
    shadow_update_hook(&copy_item); // the next frame
    assert(shadow_position_hook(&copy_item) > part + 1000);
    usleep(120000); // Engine draws without a frame of its own: nothing stands still
    part = shadow_position_hook(&copy_item);
    usleep(10000);
    assert(shadow_position_hook(&copy_item) > part);

    // Its screen stalls for half a second: the lane goes on by the line, whatever the record says (after a loop's turn
    // or a pitch move it is up to 200 ms off, recorded).
    frame(600000, 0);
    for (int i = 0; i < 25; i++) {
        usleep(20000);
        record(600000 - 9000, me, 1);
        if (i > 1) assert(shadow_position_hook(&copy_item) == 600000);
    }
    // Not drawn for longer (another view covers it): by the line while the record tells about the same ...
    for (int i = 0; i < 35; i++) {
        usleep(20000);
        record(600000 + 900, me, 1);
        assert(shadow_position_hook(&copy_item) == 600000);
    }
    // ... and when the deck has left it unseen, by the record.
    record(1234, me, 1);
    for (polls = 0; polls < 200 && (got = shadow_position_hook(&copy_item)) != 1234; polls++) usleep(5000), record(1234, me, 1);
    assert(got == 1234);
    uint64_t by_line = drawn[1].line_ns;
    assert(shadow_position_hook(&copy_item) == 1234 && drawn[1].line_ns == by_line && drawn[1].position == 1234);

    // The slot is given up: after two seconds nobody is asked, a second later nothing is told.
    shadow_update_hook(&copy_item);
    feed[1].active = 0;
    assert(shadow_position_hook(&copy_item) == 77);
    shadow_update_hook(&copy_item);
    assert(shadow_position_hook(&copy_item) == 77); // the last frame's place is not read for a slot nobody follows
    for (polls = 0; polls < 500 && __atomic_load_n(&shadow_asking, __ATOMIC_ACQUIRE); polls++) usleep(10000);
    assert(!shadow_asking && !shadow_peers[0].ip);
    uint64_t until = shadow_watched_until;
    usleep(1100000);
    assert(until == shadow_watched_until && (int64_t)(until - shadow_now_ns()) < 0);
    uint32_t count = shadow_own.slot[0].line.count;
    frame(9, 0);
    assert(shadow_own.slot[0].line.count == count);
    __atomic_store_n(&stop_thread, 1, __ATOMIC_RELEASE);
    shadow_line_wake();
    pthread_join(t, NULL);
    close(s.fd);
    puts("the hook asks for a lane's deck, tells its own at once, falls back to the feed and goes quiet: PASS");
}

int main(void) {
    hf_reload();
    test_a_line_is_told_when_the_deck_leaves_it();
    test_a_length_that_is_far_off();
    test_the_screen_skips_blocks();
    test_a_loop_is_a_line_per_turn();
    test_clock();
    test_answers();
    test_the_hook_asks_and_tells();
    return 0;
}
