"""Where the track starts on the record ("Track start", 0 to 30 s, #333 and #506), in the real Engine.

    SBX_ASK=tools/az01-packer/dvs-lead-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

The track begins N seconds into a control vinyl; before that it waits at its beginning, further in it is N seconds behind the record. A control CD has no such part. The
choice is each deck's own, and another one while the record plays counts from the next needle that is put down: nothing jumps. Track and record are read in
the same moment. The settings are written as the Web Console writes them.
"""
import time

import numpy as np
from dvs_ask import UP, steady

NEAR = 0.35  # s: Engine takes a moment to go there and the record goes on; on a very busy host this long, on an idle one 0.05
TAKES = [(n, r) for n in (0, 30) for r in ("serato_2a", "traktor_a", "traktor_mk2_a", "pioneer_a", "serato_cd")] + [(5, "serato_2a"), (10, "traktor_mk2_a"), (10, "serato_cd")]


def apart(rows, a, b):
    """Track - record while the record is between a and b seconds."""
    v = [r[0] - r[1] for r in rows if r[1] is not None and a <= r[1] <= b]
    return float(np.median(v)) if len(v) >= 3 else float("nan")


def run(ask):
    d = ask.deck
    ask.song(d, 120, 240)
    ask.seek(d, 60); time.sleep(0.3)
    for n, record in TAKES:
        ask.settings(**{"dvs_deck%d" % d: "auto", "dvs_start%d" % d: n})
        cd = record.endswith("_cd")
        first = 4.0 if record == "traktor_mk2_a" else 1.5  # its second generation takes longer to be recognised
        near = max(2.0, n - 2.0)  # two seconds before the track begins; dvs-start-check.py has all the other places
        long = ask.record(record, [(100.0, steady(1, first)), (UP, 0.5), (near, steady(1, 1.8 + (n - near if n else 0))), (UP, 0.5), (n + 8.0, steady(1, 2.0))])
        ask.js("watch(%d)" % d); ask.start(); ask.at(long - 0.05)
        rows = ask.js("watchEnd()"); ask.stop()
        got = apart(rows, max(near, n) + 0.6, max(near, n) + 1.7), apart(rows, n + 8.6, n + 9.9)
        want = 0.0 if cd else -float(n)
        stands = [r[0] for r in rows if r[1] is not None and near + 0.7 < r[1] < n - 0.1]
        waits = cd or not n or len(stands) >= 3 and max(map(abs, stands)) < 0.02
        ask.check(waits and all(abs(g - want) < NEAR for g in got), "%2d s, %-13s needle at %d s: %s, then the track is %+.2f s from its record (%+.2f), needle at %d s: %+.2f"
                  % (n, record, near, "it waits at its beginning" if stands and waits and not cd else "at once" if waits else "IT DOES NOT WAIT", got[0], want, n + 8, got[1]))

    ask.settings(**{"dvs_deck%d" % d: "auto", "dvs_start%d" % d: 5})
    ask.record("serato_2a", [(100.0, steady(1, 1.5)), (UP, 0.5), (40.0, steady(1, 14)), (UP, 0.5), (80.0, steady(1, 3))])
    ask.js("watch(%d)" % d); ask.start(); ask.at(5.0)
    ask.settings(**{"dvs_deck%d" % d: "auto", "dvs_start%d" % d: 20}); at = ask.heard()
    ask.at(19.2)
    rows = ask.js("watchEnd()"); ask.stop()
    before, after, then = apart(rows, 40.6, 42.5), apart(rows, 38 + at + 0.2, 53.8), apart(rows, 80.6, 82.4)
    ask.check(at < 14.5 and abs(before + 5) < NEAR and abs(after - before) < 0.15, "5 s, then 20 chosen while the record plays (after %.1f s): the track does not jump (%.2f, %.2f)" % (at, before, after))
    ask.check(abs(then + 20) < NEAR, "the next needle that is put down counts with it (%.2f)" % then)

    both(ask)


def both(ask):
    ask.song(1, 120, 240); ask.song(2, 124, 240)
    ask.settings(dvs_deck1="auto", dvs_deck2="auto", dvs_start1=5, dvs_start2=20)
    moves = [(100.0, steady(1, 4.0)), (UP, 0.6), (50.0, steady(1, 25))]
    ask.record("traktor_a", moves, "/tmp/dvs-pair3.wav")
    ask.record("serato_2a", moves); ask.start(); ask.at(7.0)
    got = [], []
    for _ in range(5):  # both in one question: with two waveforms to draw, a stand-in unit answers once or twice a second
        for g, s in zip(got, ask.js("[look(1), look(2)]")):
            if s["dvs"] and s["dvs"]["locked"]:
                g.append((s["pos"] - s["dvs"]["rec"]) / 1000)
    ask.stop()
    a, b = (float(np.median(g)) if g else float("nan") for g in got)
    ask.check(abs(a + 5) < 2 * NEAR and abs(b + 20) < 2 * NEAR, "two decks, 5 s and 20 s: each goes by its own (%.2f, %.2f)" % (a, b))  # and its page has its turn as rarely
