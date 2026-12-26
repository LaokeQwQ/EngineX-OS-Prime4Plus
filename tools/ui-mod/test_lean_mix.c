/* The same sound with less work (lean_mix.h, #506), against the official code itself: the send mixer of the two 32-bit 5.4.0 Engines runs as shipped and with ours in its
 * place on the same buffers, and the conversion to double beside the library's. Everything has to be equal to the last bit: what is heard, and what is left in the buffers.
 *
 *   arm-linux-gnueabihf-gcc -std=gnu11 -O2 -Wall -Wextra -Werror -U_FORTIFY_SOURCE tools/ui-mod/test_lean_mix.c -ldl -lpthread -lm -o t && \
 *       ./t <engine-5.4.0-gen1> <engine-5.4.0-sclive4>
 * Without -mfpu=neon, as the hook itself is built (build.sh): so the time below also says that the wide registers are really used there. */
#define _GNU_SOURCE
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>
#include "test_engine_image.h"

static uint32_t seed = 1;
static uint32_t dice(void) { seed = seed * 1664525u + 1013904223u; return seed ^ seed >> 15; }
static uint64_t ns(void) { struct timespec t; clock_gettime(CLOCK_MONOTONIC, &t); return (uint64_t)t.tv_sec * 1000000000u + (uint64_t)t.tv_nsec; }

/* --- a whole number becomes a double */
extern uint64_t __aeabi_l2d(int64_t) __attribute__((pcs("aapcs")));
typedef uint64_t (*l2d_fn)(int64_t) __attribute__((pcs("aapcs")));
static volatile uintptr_t ours_at;
static void test_l2d(void) {
    ours_at = (uintptr_t)sc_l2d; /* as Engine's list of imports has it */
    const l2d_fn ours = (l2d_fn)ours_at, library = __aeabi_l2d;
    static const int64_t edge[] = {0, 1, -1, 2, 1ll << 31, -(1ll << 31), 1ll << 32, -(1ll << 32), (1ll << 32) - 1, 1ll << 52, (1ll << 53) - 1, 1ll << 53, (1ll << 53) + 1, (1ll << 53) + 2, (1ll << 53) + 3,
                                   -(1ll << 53) - 1, (1ll << 54) + 2, (1ll << 54) + 6, INT64_MAX, INT64_MIN, INT64_MIN + 1, INT64_MAX - 511, INT64_MAX - 512, INT64_MAX - 1023};
    unsigned n = 0;
    for (size_t i = 0; i < sizeof edge / sizeof *edge; i++)
        for (int d = -3; d <= 3; d++, n++) {
            const int64_t v = (int64_t)((uint64_t)edge[i] + (uint64_t)(int64_t)d);
            assert(ours(v) == library(v));
        }
    for (int i = 0; i < 20000000; i++, n++) { /* numbers of every length, so that all ways to round come up */
        const int64_t v = (int64_t)((uint64_t)dice() << 32 | dice()) >> (dice() >> 26);
        assert(ours(v) == library(v));
    }
    register double kept __asm__("d0") = 3.25; /* what the caller has in d0 stays */
    register uint64_t r __asm__("r0") = 5;
    __asm__ volatile("blx %2" : "+r"(r), "+w"(kept) : "r"(ours) : "lr", "cc", "ip", "d16", "d17", "d18", "d19");
    assert(kept == 3.25);
    uint64_t took[2] = {UINT64_MAX, UINT64_MAX}, sink = 0;
    for (int round = 0; round < 20; round++)
        for (int w = 0; w < 2; w++) {
            const l2d_fn f = w ? ours : library;
            const uint64_t t = ns();
            for (int64_t i = 0; i < 200000; i++) sink += f(i * 1000003);
            const uint64_t e = ns() - t;
            if (e < took[w]) took[w] = e;
        }
    printf("lean-mix: %u whole numbers to double, all as the library makes them (%llu); one takes %.2f ns, the library's %.2f\n", n, (unsigned long long)(sink & 1), (double)took[1] / 2e5, (double)took[0] / 2e5);
}

/* --- the sends */
enum { MOST = 32, ROOM = 1024 };
struct mixer { struct sc_sends sends; struct sc_send *list[MOST], one[MOST]; struct sc_send_room room[MOST][2]; float *channel[MOST][2]; _Alignas(16) float data[MOST][2][ROOM]; };
static struct mixer stock, lean;
static float in[2][ROOM], out[2][2][ROOM];
static void build_mixer(struct mixer *m, unsigned n) {
    memset(m, 0, sizeof *m);
    for (unsigned k = 0; k < n; k++) {
        m->list[k] = &m->one[k];
        for (int c = 0; c < 2; c++) m->room[k][c] = (struct sc_send_room){m->data[k][c], m->data[k][c] + ROOM, m->data[k][c] + ROOM}, m->channel[k][c] = m->data[k][c];
        m->one[k] = (struct sc_send){m->room[k], m->room[k] + 2, m->room[k] + 2, m->channel[k], m->channel[k] + 2, m->channel[k] + 2, ROOM};
    }
    m->sends.list = m->list; m->sends.list_end = m->sends.list_cap = m->list + n; m->sends.count = n;
}
static float value(int kind) {
    switch (kind) {
    case 0: return 0.0f;
    case 1: return (float)(int32_t)dice() * 0x1p-31f;
    case 2: return ldexpf((float)(int32_t)dice(), -31 - (int)(dice() >> 25)); /* down to where numbers stop being normal */
    case 3: return dice() & 1 ? -0.0f : 0.0f;
    default: return dice() % 5 ? 0.0f : (float)(int32_t)dice() * 0x1p-31f;
    }
}
/* what the senders write for one block, into both */
static void block(unsigned n, int frames, int kind) {
    for (unsigned k = 0; k < n; k++) {
        const int mine = kind == 5 ? (int)(dice() % 5) : kind;
        if (kind == 5 && k && dice() % 3) continue; /* most senders are silent: they write nothing */
        for (int c = 0; c < 2; c++) for (int i = 0; i < frames; i++) stock.data[k][c][i] = lean.data[k][c][i] = value(mine);
    }
    for (int c = 0; c < 2; c++) for (int i = 0; i < frames; i++) in[c][i] = value(kind == 3 ? 3 : 2);
}
static void same(const char *what, int frames) {
    if (memcmp(out[0], out[1], sizeof out[0]) || memcmp(stock.data, lean.data, sizeof stock.data)) {
        for (int c = 0; c < 2; c++) for (int i = 0; i < frames; i++) if (memcmp(&out[0][c][i], &out[1][c][i], 4)) { printf("%s: sample %d of channel %d: %a, official %a\n", what, i, c, (double)out[1][c][i], (double)out[0][c][i]); assert(0); }
        printf("%s: the buffers are not left as the official function leaves them\n", what);
        assert(0);
    }
}
/* What is no number any more: infinities have to come out with the same bits, and so has what two of them against each other make. A NaN that comes in stays a NaN; its bits may be others
 * (lean_mix.h), so only that is asked of it. The buffers are cleared of both. */
static void odd_values(sends_fn official, const float *const *from, float *const (*to)[2]) {
    static const uint32_t infinite[] = {0x7f800000u, 0xff800000u}, no_number[] = {0x7fc00000u, 0xffc00000u, 0x7fc12345u, 0xffedcba9u, 0x7f800001u, 0xffa5a5a5u}; /* the last two: signalling */
    static const struct { unsigned n; int frames; } sizes[] = {{1, 256}, {2, 450}, {5, 17}, {23, 256}, {9, 512}};
    unsigned infinities = 0, nans = 0, others = 0;
    for (size_t z = 0; z < sizeof sizes / sizeof *sizes; z++) {
        const unsigned n = sizes[z].n;
        const int frames = sizes[z].frames;
        build_mixer(&stock, n); build_mixer(&lean, n); memset(sends_seen, 0, sizeof sends_seen);
        for (int i = 0; i < 24; i++) {
            const int nan = i % 2;
            const unsigned before = sends_lean;
            block(n, frames, i % 6);
            for (int put = 0; put < frames / 4 + 2; put++) {
                const uint32_t v = nan && dice() % 2 ? no_number[dice() % 6] : infinite[dice() % 2];
                const unsigned k = dice() % (n + 1);
                const int c = (int)(dice() % 2), at = (int)(dice() % (unsigned)frames);
                if (k == n) memcpy(&in[c][at], &v, 4);
                else memcpy(&stock.data[k][c][at], &v, 4), memcpy(&lean.data[k][c][at], &v, 4);
            }
            memset(out, 0x55, sizeof out);
            sends_original(&stock.sends, 2, from, 2, to[0], frames);
            official(&lean.sends, 2, from, 2, to[1], frames);
            assert(sends_lean - before == (i ? 1u : 0u));
            assert(!memcmp(stock.data, lean.data, sizeof stock.data));
            for (int c = 0; c < 2; c++) for (int at = 0; at < ROOM; at++) {
                uint32_t is[2];
                memcpy(&is[0], &out[0][c][at], 4); memcpy(&is[1], &out[1][c][at], 4);
                const int no[2] = {(is[0] & 0x7fffffffu) > 0x7f800000u, (is[1] & 0x7fffffffu) > 0x7f800000u};
                if (is[0] != is[1] && !(nan && no[0] && no[1])) { printf("no number any more: %u senders, sample %d of channel %d: %08x, official %08x\n", n, at, c, is[1], is[0]); assert(0); }
                infinities += (is[0] & 0x7fffffffu) == 0x7f800000u; nans += (unsigned)no[0]; others += is[0] != is[1];
            }
        }
    }
    printf("lean-mix: %u infinities as the official ones, %u NaN are a NaN here too, %u of them with other bits\n", infinities, nans, others);
    assert(infinities > 1000 && nans > 1000);
}
static int crowd_at;
static void *crowd(void *who) { /* a sound thread with a mixer of its own */
    const void *mine = (const void *)((uintptr_t)who * 4096);
    __atomic_add_fetch(&crowd_at, 1, __ATOMIC_ACQ_REL);
    while (__atomic_load_n(&crowd_at, __ATOMIC_ACQUIRE) < 8) { }
    int right = !sends_steady(mine, 512);
    for (int i = 0; i < 50; i++) right &= sends_steady(mine, 512);
    right &= !sends_steady(mine, 256) && sends_steady(mine, 256);
    return right ? who : NULL;
}

static void test_sends(const char *path) {
    const uintptr_t img = load_engine(path, &build);
    const size_t page = (size_t)getpagesize();
    assert(build->sends_fn);
    const sends_fn official = (sends_fn)(img + build->sends_fn);
    const float *const from[2] = {in[0], in[1]};
    float *const to[2][2] = {{out[0][0], out[0][1]}, {out[1][0], out[1][1]}};
    static struct { unsigned n; int frames, kind; } plan[400];
    for (int i = 0; i < 400; i++) { static const int lengths[] = {256, 225, 512, 1024, 1, 3, 17, 64}; plan[i].n = i < 40 ? 23 : 1 + dice() % MOST; plan[i].frames = i < 200 ? 256 : lengths[dice() % 8]; plan[i].kind = (int)(dice() % 6); }
    /* the official one first, as shipped: what it makes of every block is kept */
    static uint32_t want[400][2];
    for (int pass = 0; pass < 2; pass++) {
        seed = 77;
        build_mixer(&stock, 23); build_mixer(&lean, 23);
        if (pass) {
            memset(sends_seen, 0, sizeof sends_seen);
            sends_lean = 0;
            assert(lean_sends(img, page));
            const uint32_t *p = (const uint32_t *)(img + build->sends_fn);
            assert(p[0] == 0xe51ff004u && p[1] == (uint32_t)(uintptr_t)hook_sends);
        }
        for (int i = 0; i < 400; i++) {
            if (plan[i].n != stock.sends.count) build_mixer(&stock, plan[i].n), build_mixer(&lean, plan[i].n);
            block(plan[i].n, plan[i].frames, plan[i].kind);
            memset(out, 0x55, sizeof out);
            if (pass) {
                sends_original(&stock.sends, 2, from, 2, to[0], plan[i].frames); /* the way back into the official one */
                official(&lean.sends, 2, from, 2, to[1], plan[i].frames);        /* Engine's own way in: ours */
                same("block", plan[i].frames);
                uint32_t h = 2166136261u; for (size_t k = 0; k < sizeof out[1] / 4; k++) h = (h ^ ((const uint32_t *)out[1])[k]) * 16777619u;
                assert(h == want[i][0]); /* and the same as before anything was changed */
            } else {
                official(&stock.sends, 2, from, 2, to[0], plan[i].frames);
                uint32_t h = 2166136261u; for (size_t k = 0; k < sizeof out[0] / 4; k++) h = (h ^ ((const uint32_t *)out[0])[k]) * 16777619u;
                want[i][0] = h;
                build_mixer(&lean, plan[i].n);
            }
        }
    }
    printf("lean-mix: %u of 400 mixes went the short way\n", sends_lean);
    assert(sends_lean > 200); /* and most blocks did go the short way */
    odd_values(official, from, to);
    /* What only the long way clears: something behind the block, a mono mixer, no block. */
    build_mixer(&stock, 5); build_mixer(&lean, 5); memset(sends_seen, 0, sizeof sends_seen);
    for (int i = 0; i < 6; i++) {
        const unsigned before = sends_lean;
        block(5, 256, 1);
        if (i == 3) stock.data[2][1][256] = lean.data[2][1][256] = 0.5f, stock.data[2][1][900] = lean.data[2][1][900] = 0.5f;
        const unsigned ins = i == 5 ? 1 : 2;
        memset(out, 0x55, sizeof out);
        sends_original(&stock.sends, ins, from, 2, to[0], 256);
        official(&lean.sends, ins, from, 2, to[1], 256);
        same("the long way", 256);
        assert(sends_lean - before == (i == 0 || i == 3 || i == 5 ? 0u : 1u));
    }
    /* A PRIME 4 has five mixers with 23 senders between them: each has its own first block, and all go the short way from the second on. */
    static struct mixer many[9];
    static const unsigned senders[9] = {4, 4, 9, 1, 5, 2, 7, 3, 32};
    memset(sends_seen, 0, sizeof sends_seen);
    for (int m = 0; m < 9; m++) build_mixer(&many[m], senders[m]);
    for (int i = 0; i < 4; i++) {
        const unsigned before = sends_lean;
        for (int m = 0; m < 9; m++) official(&many[m].sends, 2, from, 2, to[1], 256);
        assert(sends_lean - before == (i ? 9u : 0u));
    }
    /* Mixers are worked on by several sound threads: eight come for the first time in the same moment, and each still gets a place of its own. */
    for (int round = 0; round < 300; round++) {
        memset(sends_seen, 0, sizeof sends_seen);
        crowd_at = 0;
        pthread_t t[8];
        for (int i = 0; i < 8; i++) assert(!pthread_create(&t[i], NULL, crowd, (void *)(uintptr_t)(i + 1)));
        for (int i = 0; i < 8; i++) { void *right; assert(!pthread_join(t[i], &right) && right); }
        for (int i = 0; i < 8; i++) { int n = 0; for (unsigned k = 0; k < sizeof sends_seen / sizeof *sends_seen; k++) n += sends_seen[k].sends == (const void *)(uintptr_t)(4096 * (i + 1)); assert(n == 1); }
    }
    /* what it costs: 23 senders, two of them with sound */
    uint64_t took[2] = {UINT64_MAX, UINT64_MAX};
    build_mixer(&stock, 23); build_mixer(&lean, 23); memset(sends_seen, 0, sizeof sends_seen);
    for (int i = 0; i < 3000; i++) {
        for (int k = 3; k < 5; k++) for (int c = 0; c < 2; c++) for (int q = 0; q < 256; q++) stock.data[k][c][q] = lean.data[k][c][q] = 0.25f;
        uint64_t t = ns(); sends_original(&stock.sends, 2, from, 2, to[0], 256); uint64_t e = ns() - t; if (e < took[0]) took[0] = e;
        t = ns(); official(&lean.sends, 2, from, 2, to[1], 256); e = ns() - t; if (e < took[1]) took[1] = e;
    }
    printf("lean-mix: %s: 400 mixes the same to the last bit, %u the short way; one takes %.1f us, the official %.1f\n", build->name, sends_lean, (double)took[1] / 1e3, (double)took[0] / 1e3);
    assert(took[1] * 2 < took[0]);
    /* Engine's list of what it takes from libraries leads its conversions to ours */
    const Ehdr *eh = (const Ehdr *)img;
    struct dl_phdr_info engine = {.dlpi_addr = img, .dlpi_phdr = (const ElfW(Phdr) *)(img + eh->e_phoff), .dlpi_phnum = eh->e_phnum};
    struct oa_got_lookup q = {"__aeabi_l2d", NULL, NULL};
    oa_got_cb(&engine, sizeof engine, &q);
    assert(q.slot && *q.slot == (uintptr_t)dlsym(RTLD_DEFAULT, "__aeabi_l2d") && lean_import(&engine, page) && *q.slot == (uintptr_t)sc_l2d);
}

/* --- the parameters: Engine's own two functions beside the same with ours in front, on two copies of a parameter, with changes that come from another thread */
enum { KEPT = 160 }; /* bytes of a parameter that can change */
struct parameter { _Alignas(8) char bytes[KEPT + 16]; };
struct choice { float value; char other[24]; };
static struct parameter pair[2];
static struct choice choices[2][5];
static struct { int times; float last; int told; } heard[2];
static int asked_side;
static void parameter_value(void *callback, const float *v) { (void)callback; heard[asked_side].times++; heard[asked_side].last = *v; }
static void parameter_told(void *whole) { (void)whole; heard[asked_side].told++; }
static uint32_t parameter_choices(void *whole) { (void)whole; return 5; }
static uintptr_t parameter_table[20];
typedef void (*ask_fn)(void *, int);
static char *field(int side, unsigned at) { return pair[side].bytes + 4 + at; } /* the functions get the parameter's second base, 4 bytes in */
static void set32(int side, unsigned at, uint32_t v) { memcpy(field(side, at), &v, 4); }
static void setf(int side, unsigned at, float v) { memcpy(field(side, at), &v, 4); }
static void new_parameter(int kind) {
    parameter_table[4] = (uintptr_t)parameter_choices;
    parameter_table[18] = (uintptr_t)parameter_told;
    memset(heard, 0, sizeof heard);
    memset(pair, 0, sizeof pair);
    for (int s = 0; s < 2; s++) {
        set32(s, -4u, (uint32_t)(uintptr_t)parameter_table);
        if (!kind) { setf(s, 60, -1.0f); setf(s, 64, 2.0f); setf(s, 84, 0.25f); set32(s, 116, 1); set32(s, 120, (uint32_t)(uintptr_t)parameter_value); continue; }
        for (int i = 0; i < 5; i++) choices[s][i].value = 10.0f + (float)i;
        set32(s, 56, (uint32_t)(uintptr_t)choices[s]); set32(s, 60, (uint32_t)(uintptr_t)(choices[s] + 5));
        set32(s, 100, 1); set32(s, 104, (uint32_t)(uintptr_t)parameter_value);
    }
}
static ask_fn asked_fn[2];
static int asked_what;
static void *ask_both(void *kind) { /* one block of a sound thread */
    for (int s = 0; s < 2; s++) { asked_side = s; asked_fn[s](field(s, 0), asked_what); }
    (void)kind;
    return NULL;
}
static void ask_elsewhere(void) { pthread_t t; assert(!pthread_create(&t, NULL, ask_both, NULL) && !pthread_join(t, NULL)); }
static void alike(const char *what, int kind) {
    char a[KEPT], c[KEPT];
    memcpy(a, field(0, 0), KEPT); memcpy(c, field(1, 0), KEPT);
    if (kind) { memset(a + 56, 0, 8); memset(c + 56, 0, 8); } /* where each one's choices are */
    const unsigned box = lean_asks[kind].box;
    if (!a[box] && !c[box]) { memset(a + box - 4, 0, 4); memset(c + box - 4, 0, 4); } /* an emptied box: Engine leaves in it what lies on its stack */
    if (memcmp(a, c, KEPT) || memcmp(&heard[0], &heard[1], sizeof heard[0])) {
        fprintf(stderr, "FAIL: a parameter of kind %d is another one afterwards: %s; asked for its value %d and %d times, last %g and %g, told %d and %d times\n", kind, what, heard[0].times, heard[1].times,
                (double)heard[0].last, (double)heard[1].last, heard[0].told, heard[1].told);
        for (int i = 0; i < KEPT; i += 4) if (memcmp(a + i, c + i, 4)) fprintf(stderr, "  at %d: %08x and %08x\n", i, *(const unsigned *)(const void *)(a + i), *(const unsigned *)(const void *)(c + i));
        exit(1);
    }
}
static void test_asks(const char *path) {
    const struct engine_build *b;
    const uintptr_t img = load_engine(path, &b);
    const size_t page = (size_t)getpagesize();
    select_build(b);
    for (int kind = 0; kind < 2; kind++) {
        const uintptr_t at = img + b->ask_fn[kind];
        const unsigned box = lean_asks[kind].box, thread = lean_asks[kind].thread;
        uint32_t was[2], numbers[2];
        memcpy(was, (const void *)at, sizeof was);
        for (int i = 0; i < 2; i++) memcpy(&numbers[i], (const char *)at + 4 * i + 8 + (was[i] & 0xfffu), 4);
        const uint32_t whole[6] = {0xe59f2008u, 0xe59f3008u, 0xe51ff004u, (uint32_t)(at + 8), numbers[0], numbers[1]}; /* the official function, from its first instruction on */
        asked_fn[0] = (ask_fn)rx_code(whole, sizeof whole, page);
        void *const code = (void *)(at & ~(page - 1));
        assert(!mprotect(code, 2 * page, PROT_READ | PROT_WRITE));
        ((uint32_t *)at)[10] ^= 1u;
        assert(!lean_ask(img, kind, page) && !memcmp(was, (const void *)at, sizeof was)); /* another program: left alone */
        ((uint32_t *)at)[10] ^= 1u;
        assert(lean_ask(img, kind, page) && memcmp(was, (const void *)at, sizeof was));
        assert(!mprotect(code, 2 * page, PROT_READ | PROT_EXEC));
        asked_fn[1] = (ask_fn)at;
        new_parameter(kind);
        unsigned set = 0;
        for (int i = 0; i < 20000; i++) {
            asked_what = dice() % 50 ? 0 : 2; /* 1 is the interface's own question: the same code as before, and it calls on into Engine */
            if (dice() % 5 == 0) { /* the interface has set it: value and mark in one */
                const float v = kind ? (float)(dice() % 7) : (float)(int)(dice() % 4001) / 1000.0f - 1.5f; /* also beyond both ends */
                for (int s = 0; s < 2; s++) { setf(s, box - 4, v); set32(s, box, 1); }
                set++;
            }
            if (dice() % 40 == 0) ask_elsewhere(); else ask_both(NULL); /* the deck has gone to another sound thread, and comes back */
            alike("after a question", kind);
            const uint32_t self = (uint32_t)pthread_self();
            if (!asked_what && !memcmp(field(1, thread), &self, 4)) assert(!*field(1, box)); /* what is new is taken in this very block */
        }
        assert(heard[1].times > 1000 && heard[1].told > 1000);
        uint64_t took[2] = {UINT64_MAX, UINT64_MAX};
        asked_what = 0; ask_both(NULL);
        for (int k = 0; k < 20; k++) for (int s = 0; s < 2; s++) {
            const uint64_t t = ns();
            for (int i = 0; i < 20000; i++) asked_fn[s](field(s, 0), 0);
            const uint64_t e = ns() - t;
            if (e < took[s]) took[s] = e;
        }
        printf("lean-mix: %s: parameters of kind %d: 20000 questions and %u changes, the same as Engine's; nothing new takes %.1f ns, official %.1f\n", b->name, kind, set, (double)took[1] / 2e4, (double)took[0] / 2e4);
        assert(took[1] < took[0]);
    }
}

int main(int argc, char **argv) {
    setvbuf(stdout, NULL, _IOLBF, 0);
    assert(argc > 1);
    sc_flush_zero(); /* as Engine's threads have it */
    assert(hf_on(HF_LEAN_MIX));
    test_l2d();
    for (int i = 1; i < argc; i++) { test_sends(argv[i]); test_asks(argv[i]); }
    puts("lean-mix: PASS");
    return 0;
}
