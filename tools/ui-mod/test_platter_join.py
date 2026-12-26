#!/usr/bin/env python3
"""A platter and its deck are put together and parted by several threads of Engine at once: what can come of it? Every order of their steps, not some of them (#506).

    python3 test_platter_join.py

Engine joins them on the threads of the panel, of the page and of the MIDI that goes out, and parts them on the sound threads, without a lock (seen in the running Engine:
platter-callers.c). Here are the two functions step by step, one step for every word that is read or written and for every count, as the official 5.4.0 programs have them (join
0xf851e0 and part 0xf853ac of the 64-bit one; the 32-bit ones are the same). A count is one step: the processor does it in one (ldadd, ldrex/strex). A count that is smaller than the
pointers there are is freed memory, sooner or later. A count too many is an object that is not freed when Engine ends, and that is all.

What follows from it for the hook: it must not join them on a thread of its own. The capture asks, and the thread that parts them joins them (dvs_held_wake, hook_deck_block).
"""
import unittest

# The words: the platter's deck, the platter that the deck has now (conn), and the counts of both. Somebody else holds one of each for good.
APART, JOINED = dict(deck=0, conn=0, n_deck=1, n_platter=1), dict(deck=1, conn=1, n_deck=2, n_platter=2)


def join(s, r):
    r["deck"] = s["deck"]; yield
    if r["deck"]:                       # it has a deck: that is held for a moment, and that is all
        s["n_deck"] += 1; yield
        s["n_deck"] -= 1; yield
        return
    r["conn"] = s["conn"]; yield
    if r["conn"]:
        return
    s["n_deck"] += 1; yield             # the deck, for the hand
    r["is"] = s["deck"]; yield
    if not r["is"]:
        s["n_deck"] += 1; yield         # and for the platter
        r["old"] = s["deck"]; yield
        s["deck"] = 1; yield
        if r["old"]:
            s["n_deck"] -= 1; yield
    s["n_deck"] -= 1; yield
    s["n_platter"] += 1; yield
    r["old"] = s["conn"]; yield
    s["conn"] = 1; yield
    if r["old"]:
        s["n_platter"] -= 1; yield


def part(s, r):
    r["conn"] = s["conn"]; yield
    if not r["conn"]:
        return
    r["deck"] = s["deck"]; yield
    r["old"] = r["conn"]
    if r["deck"]:
        s["deck"] = 0; yield
        s["n_deck"] -= 1; yield
        r["old"] = s["conn"]; yield
    s["conn"] = 0; yield
    if r["old"]:
        s["n_platter"] -= 1; yield


def later(s, r):                        # so much later that whatever another thread had begun is over
    yield "later"


def on_one_thread(*what):
    def thread(s, r):
        for f in what:
            yield from f(s, r)
    thread.__name__ = " ".join(f.__name__ for f in what)
    return thread


def every_order(who, start):
    """Plays them in every order. Returns the ends that there are, how many states were seen, and the orders after which a count is too small."""
    done, todo, ends, bad = set(), [()], {}, []
    while todo:                         # an order is the list of who goes next; it is played from the beginning, which is slow and simple
        order = todo.pop()
        s = dict(start); regs = [{} for _ in who]; threads = [f(s, r) for f, r in zip(who, regs)]; alive = [True] * len(who); steps = [0] * len(who); said = [None] * len(who); short = False
        for k in order:
            try:
                said[k] = next(threads[k]); steps[k] += 1
            except StopIteration:
                alive[k] = False
            short = short or s["n_deck"] < 1 + s["deck"] or s["n_platter"] < 1 + s["conn"]
        state = (tuple(sorted(s.items())), tuple(alive), tuple(steps), tuple(tuple(sorted(r.items())) for r in regs))
        if state in done:
            continue
        done.add(state)
        if short:
            bad.append(order)
            continue
        if not any(alive):
            ends[tuple(sorted(s.items()))] = order
        todo += [order + (k,) for k in range(len(who)) if alive[k] and not (said[k] == "later" and any(alive[o] and steps[o] for o in range(len(who)) if o != k))]
    return [dict(e) for e in ends], len(done), bad


def whole_again(ends):
    """However it ended: the next touch joins them, and the next part parts them (or the one after it). If not, the platter is dead until Engine starts anew."""
    for e in ends:
        for again, want in ((join, 1), (part, 0)):
            for _ in range(2):
                for _ in again(e, {}):
                    pass
            if (e["deck"], e["conn"]) != (want, want):
                return False
    return True


class PlatterJoinTest(unittest.TestCase):
    def good(self, who, start):
        ends, states, bad = every_order(who, start)
        self.assertGreater(states, 10)
        return not bad and whole_again(ends)

    def test_as_the_hook_does_it(self):
        """A touch of Engine's own comes at any moment while the deck's thread lets go of the platter, joins it again for the record, or both. It parts them again when the scratch is over or
        after 300 ms: many blocks later."""
        for start in (APART, JOINED):
            for deck in ((part,), (join,), (part, join), (join, later, part), (part, join, later, part)):
                self.assertTrue(self.good((join, on_one_thread(*deck)), start), (start, [f.__name__ for f in deck]))

    def test_not_joined_only_to_part_them_at_once(self):
        """The hook had a look at the deck by joining them and having Engine part them in the same block: a touch that comes just then can leave a platter that is dead, or a count too few."""
        self.assertFalse(self.good((join, on_one_thread(join, part)), APART))

    def test_not_from_a_thread_of_its_own(self):
        """And it had the capture join them: one more thread, beside the one that parts them and the ones that Engine joins them on."""
        self.assertFalse(self.good((join, join, part), APART))
        self.assertTrue(every_order((join, join, part), APART)[2], "a count too few")


if __name__ == "__main__":
    unittest.main()
