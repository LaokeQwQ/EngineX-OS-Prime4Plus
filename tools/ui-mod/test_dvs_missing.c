/*
 * EngineX OS — what a turntable's input lacks (dvs_missing.h, #333)
 *
 * Plays an SC LIVE 4 whose switch MIC 2 / AUX is only a message, and three whose switch cuts a wire as well: AUX when it stands at MIC 2, MIC 2 when it
 * stands at AUX, or each the other. Records start, stand, are lifted; the DJ moves the switch at any moment and follows what the screen says. What is said
 * must be true for that unit, must not change to and fro, and nothing may be claimed that is not known.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#include "dvs_missing.h"

#include <stdio.h>
#include <stdlib.h>

enum { RATE = 44100, BLOCK = 256 };
static int failed;
#define CHECK(ok, ...) do { if (!(ok)) { failed++; printf("FAIL %d: ", __LINE__); printf(__VA_ARGS__); printf("\n"); } } while (0)
static const char *const word[DVS_MISSING_KINDS] = {"nothing", "aux", "auxcut", "mic2switch", "oneonly", "mic1", "mic2"};

struct unit {
    int cuts;         /* DVS_AUX_AT_MIC2 | DVS_MIC2_AT_AUX: what its switch really cuts */
    int rear;         /* where it stands */
    int aux, mics;    /* a record turns there */
    int no1, no2;     /* that cable is missing */
    int deck1, deck2; /* DVS on */
    int hum;          /* on every input without a record */
    int bounce;       /* blocks since the switch moved, while its contacts bounce */
    unsigned seed;
    struct dvs_missing m;
};

static unsigned rnd(struct unit *u) { u->seed = u->seed * 1103515245u + 12345u; return u->seed >> 16 & 0x7fffu; }

static int run(struct unit *u, double seconds) {
    int what = 0;
    for (int i = 0; i < (int)(seconds * RATE / BLOCK); i++) {
        const int bounce = u->bounce > 0 && u->bounce-- && (rnd(u) & 1u);
        const int aux = u->aux && !(u->rear == DVS_REAR_MIC2 && (u->cuts & DVS_AUX_AT_MIC2) && !bounce);
        const int mic2 = u->mics && !u->no2 && !(u->rear == DVS_REAR_AUX && (u->cuts & DVS_MIC2_AT_AUX) && !bounce);
        const uint16_t peak[3] = {(uint16_t)(u->mics && !u->no1 ? 1500u + rnd(u) % 300u : (unsigned)u->hum + rnd(u) % 20u), (uint16_t)(mic2 ? 1100u + rnd(u) % 200u : (unsigned)u->hum + rnd(u) % 20u),
                                  (uint16_t)(aux ? 6000u + rnd(u) % 900u : (unsigned)u->hum + rnd(u) % 8u)};
        dvs_missing_hear(&u->m, u->rear, peak, BLOCK, RATE);
        what = dvs_missing_what(&u->m, u->deck1, u->deck2);
    }
    return what;
}
static void turn(struct unit *u, int to) { if (u->rear != to) { u->rear = to; u->bounce = 6; } }

static struct unit fresh(int cuts, int rear, int deck1, int deck2) {
    struct unit u = {.cuts = cuts, .rear = rear, .deck1 = deck1, .deck2 = deck2, .seed = 5u};
    dvs_missing_rest(&u.m);
    return u;
}

/* What may be said at all about such a unit now. */
static int true_of(const struct unit *u, int what) {
    switch (what) {
    case DVS_MISSING_AUX: return u->deck1 && u->rear == DVS_REAR_MIC2; /* only that nothing comes, and where the switch stands */
    case DVS_MISSING_AUX_CUT: return u->deck1 && u->rear == DVS_REAR_MIC2 && (u->cuts & DVS_AUX_AT_MIC2);
    case DVS_MISSING_SWITCH: return u->deck2 && u->rear == DVS_REAR_AUX && ((u->cuts & DVS_MIC2_AT_AUX) || u->no2);
    case DVS_MISSING_ONE: return u->deck1 && u->deck2 && u->cuts == (DVS_AUX_AT_MIC2 | DVS_MIC2_AT_AUX);
    case DVS_MISSING_MIC1: return u->deck2 && u->no1;
    case DVS_MISSING_MIC2: return u->deck2 && u->no2;
    }
    return 1;
}

int main(void) {
    /* The switch is only a message: with both records turning nothing is missing in either place, and that is remembered. */
    struct unit u = fresh(0, DVS_REAR_MIC2, 1, 1);
    CHECK(run(&u, 2.0) == DVS_MISSING_AUX, "nothing turns yet: %s", word[run(&u, 0.1)]); /* the one case where it may be something else */
    u.aux = u.mics = 1;
    CHECK(run(&u, 1.0) == DVS_MISSING_NOTHING, "both turn");
    CHECK((u.m.through & DVS_AUX_AT_MIC2) != 0, "AUX was heard with the switch at MIC 2");
    turn(&u, DVS_REAR_AUX);
    CHECK(run(&u, 2.0) == DVS_MISSING_NOTHING && u.m.through == 3u && u.m.cut == 0u, "all four in both places: through %u cut %u", u.m.through, u.m.cut);
    turn(&u, DVS_REAR_MIC2); u.aux = u.mics = 0;
    CHECK(run(&u, 5.0) == DVS_MISSING_NOTHING, "the records stand, and it is known that the switch is not the reason");
    dvs_missing_rest(&u.m);
    CHECK(run(&u, 5.0) == DVS_MISSING_NOTHING, "nor after a pause of DVS");

    /* It cuts both ways. The DJ does what the screen says, and learns after the second move at the latest that there is room for one turntable. */
    for (int first = 0; first < 2; first++) {
        u = fresh(3, first ? DVS_REAR_AUX : DVS_REAR_MIC2, 1, 1);
        u.aux = u.mics = 1;
        const int one = run(&u, 2.0);
        CHECK(one == (first ? DVS_MISSING_SWITCH : DVS_MISSING_AUX), "first %d: %s", first, word[one]);
        turn(&u, first ? DVS_REAR_MIC2 : DVS_REAR_AUX);
        int two = run(&u, 2.5);
        CHECK(two == DVS_MISSING_ONE, "first %d, after the first move: %s (cut %u)", first, word[two], u.m.cut);
        for (int k = 0; k < 6; k++) { turn(&u, k & 1 ? DVS_REAR_AUX : DVS_REAR_MIC2); two = run(&u, 1.7); CHECK(two == DVS_MISSING_ONE, "and it stays: %s", word[two]); }
        u.aux = u.mics = 0;
        CHECK(run(&u, 3.0) == DVS_MISSING_ONE, "also while the records stand");
        u.deck2 = 0; turn(&u, DVS_REAR_AUX);
        CHECK(run(&u, 3.0) == DVS_MISSING_NOTHING, "Deck 1 alone, the switch at AUX");
        turn(&u, DVS_REAR_MIC2);
        CHECK(run(&u, 3.0) == DVS_MISSING_AUX_CUT, "Deck 1 alone, the switch at MIC 2");
        u.deck1 = 0; u.deck2 = 1; u.mics = 1;
        CHECK(run(&u, 3.0) == DVS_MISSING_NOTHING, "Deck 2 alone, the switch at MIC 2");
        turn(&u, DVS_REAR_AUX);
        CHECK(run(&u, 3.0) == DVS_MISSING_SWITCH, "Deck 2 alone, the switch at AUX");
    }

    /* It cuts one way: there is a place with all four, and the screen leads there. */
    u = fresh(DVS_AUX_AT_MIC2, DVS_REAR_MIC2, 1, 1); u.aux = u.mics = 1;
    CHECK(run(&u, 2.0) == DVS_MISSING_AUX, "AUX is cut");
    turn(&u, DVS_REAR_AUX); CHECK(run(&u, 3.0) == DVS_MISSING_NOTHING, "at AUX everything arrives");
    turn(&u, DVS_REAR_MIC2); CHECK(run(&u, 3.0) == DVS_MISSING_AUX_CUT, "back at MIC 2, and now it is known");
    u = fresh(DVS_MIC2_AT_AUX, DVS_REAR_AUX, 1, 1); u.aux = u.mics = 1;
    CHECK(run(&u, 2.0) == DVS_MISSING_SWITCH, "MIC 2 is cut");
    turn(&u, DVS_REAR_MIC2); CHECK(run(&u, 3.0) == DVS_MISSING_NOTHING, "at MIC 2 everything arrives");

    /* A cable, with and without a switch on the unit; and a record that stands or a microphone nobody speaks into is nothing to report. */
    for (int rear = 0; rear < 2; rear++) {
        u = fresh(0, rear ? DVS_REAR_MIC2 : DVS_REAR_NONE, 0, 1); u.mics = 1;
        u.no2 = 1; CHECK(run(&u, 3.0) == DVS_MISSING_MIC2, "MIC 2's cable");
        u.no2 = 0; u.no1 = 1; CHECK(run(&u, 3.0) == DVS_MISSING_MIC1, "MIC 1's cable");
        u.no1 = 0; CHECK(run(&u, 3.0) == DVS_MISSING_NOTHING, "both there");
        u.mics = 0; CHECK(run(&u, 3.0) == DVS_MISSING_NOTHING, "the record stands");
    }
    u = fresh(0, DVS_REAR_NONE, 1, 1);
    CHECK(run(&u, 5.0) == DVS_MISSING_NOTHING, "SYSTEM ONE, nothing turns");

    /* Hum on a socket that is cut off is no record: it proves nothing. */
    for (int hum = 40; hum <= 900; hum += 215) {
        u = fresh(3, DVS_REAR_MIC2, 1, 1); u.aux = u.mics = 1; u.hum = hum;
        for (int k = 0; k < 8; k++) { run(&u, 3.0); turn(&u, k & 1 ? DVS_REAR_MIC2 : DVS_REAR_AUX); }
        CHECK(u.m.through == 0u, "hum of %d: through %u", hum, u.m.through);
    }

    /* A DJ at random, for hours: whatever is said is true of that unit. A record that stops in the very moment the switch moves can deceive it; so rarely that
     * it is left out here, and what was learned wrongly goes as soon as the input is heard. */
    long said[DVS_MISSING_KINDS] = {0}, wrong = 0, all = 0;
    for (int kind = 0; kind < 4; kind++)
        for (unsigned seed = 1; seed <= 40u; seed++) {
            u = fresh(kind, seed & 1u ? DVS_REAR_MIC2 : DVS_REAR_AUX, 1, 1);
            u.seed = seed * 977u;
            for (int step = 0; step < 150; step++) {
                const unsigned r = rnd(&u) % 10u;
                if (r < 3u) turn(&u, u.rear == DVS_REAR_MIC2 ? DVS_REAR_AUX : DVS_REAR_MIC2);
                else if (r < 5u) u.aux = !u.aux;
                else if (r < 7u) u.mics = !u.mics;
                else if (r == 7u) u.deck1 = !u.deck1;
                else if (r == 8u) u.deck2 = !u.deck2;
                const int what = run(&u, 1.6 + rnd(&u) % 100u / 50.0);
                said[what]++; all++;
                if (!true_of(&u, what)) wrong++;
            }
        }
    CHECK(wrong == 0, "%ld of %ld statements are not true of the unit", wrong, all);
    for (int k = 0; k < DVS_MISSING_KINDS; k++) CHECK(said[k] || k == DVS_MISSING_MIC1 || k == DVS_MISSING_MIC2, "%s was never said", word[k]);
    if (!failed) printf("PASS: test_dvs_missing (%ld statements)\n", all);
    return failed != 0;
}
