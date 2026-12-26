"""A record spun back by hand, fast and over several turns, and let go (#333: "on resuming forward rotation the track makes a single additional backward jump of 2 to 3
bars"). In the real Engine.

    SBX_ASK=tools/az01-packer/dvs-spin-check.py tools/az01-packer/dvs-sandbox.sh <dir> traktor_a

The needle never leaves the groove, so the track must not jump, and it goes back by as much as the record does. The tone of a Traktor record is out of hearing for
a moment at such speeds (tc_synth.h: tc_input_level).

    SPIN_NEEDLE=8000,20,0,7919 ...

A real needle does leave it: from that tone on it hops, lands some grooves (1.8 s each) further out and reads the arm's thumps meanwhile (tc_hops, from a film of a
PRIME 4+). The track must not jump either, and goes back by as much as the hand did.
"""
import json
import os

import numpy as np
from dvs_ask import RATE, steady

NEEDLE = os.environ.get("SPIN_NEEDLE", "")
SPINS = [(7.4, 1.9), (5.7, 1.2), (10, 3), (7, 2), (8, 4)] if NEEDLE else [(6, 2), (10, 4), (12, 5), (15, 3), (15, 5), (13, 9)]  # times the speed, turns
PROFILE = os.environ.get("SPIN_RECORD", "traktor_a")


def spin(top, turns):
    """Thrown back within 0.12 s; then it slows down evenly on its slipmat, until it runs with the platter again."""
    n = int(((1 + top) / 35 if NEEDLE else 0.12) * RATE)
    throw = 1 - (1 + top) * (0.5 - 0.5 * np.cos(np.pi * np.arange(n) / n))
    fall = top * top / (2 * turns * 1.8)
    return np.concatenate([throw, np.minimum(1.0, -top + fall * np.arange(int((1 + top) / fall * RATE)) / RATE)])


def run(ask):
    d = ask.deck
    ask.song(d, 120, 240)
    ask.seek(d, 150)
    parts, marks, at = [steady(1, 4)], [], 4.0
    for top, turns in SPINS:
        s = spin(top, turns)
        marks.append((at, at + len(s) / RATE))
        parts += [s, steady(1, 3)]
        at += len(s) / RATE + 3
    ask.record(PROFILE, [(150.0, np.concatenate(parts))], needle=NEEDLE or None)
    ask.js("watch(%d)" % d)
    ask.start()
    ask.at(at - 0.2)
    rows = ask.js("watchEnd()")
    ask.stop()
    with open(ask.work + "/spin-rows.json", "w") as f:
        json.dump(rows, f)
    # One spin after the other in the readings: from where the record ran forwards before it to where it does so again.
    calm = [i for i, r in enumerate(rows) if r[1] is not None and r[3] > 0.9]
    ends = [i for i, j in zip(calm, calm[1:]) if j - i > 3] + [calm[-1]]
    starts = [calm[0]] + [j for i, j in zip(calm, calm[1:]) if j - i > 3]
    runs = [(a, b) for a, b in zip(starts, ends) if b - a > 8]
    ask.check(len(runs) == len(SPINS) + 1, "%d stretches at playing speed around %d spins" % (len(runs), len(SPINS)))
    for (top, turns), (a, b), (a2, b2) in zip(SPINS, runs, runs[1:]):
        before = float(np.median([rows[i][0] - rows[i][1] for i in range(b - 8, b) if rows[i][1] is not None]))
        after = float(np.median([rows[i][0] - rows[i][1] for i in range(b2 - 8, b2) if rows[i][1] is not None]))
        track = np.array([r[0] for r in rows[b:b2]])
        fastest = min((rows[j][0] - rows[i][0]) / (rows[j][5] - rows[i][5]) * 1000 for i in range(b, b2) for j in range(i + 1, b2) if 200 <= rows[j][5] - rows[i][5] < 500) # Engine tells its place in steps, a busy host reads it late
        ask.check(rows[b2][2] == rows[b][2] and fastest > -1.8 * top, "spun back %4.1f turns at up to %4.1f times the speed: the track went back %.2f s, at up to %.1f times the speed, %d needle drops"
                  % (turns, top, track.max() - track.min(), -fastest, rows[b2][2] - rows[b][2]))
        if NEEDLE:
            hand = -float(np.min(np.cumsum(spin(top, turns)))) / RATE
            ask.check(abs(track.max() - track.min() - hand) < 0.5, "    the hand turned the record back by %.2f s; the needle is %.1f grooves further out now" % (hand, (after - before) / 1.8))
        else:
            ask.check(abs(after - before) < 0.25, "    and it is as far from its record as before: %+.2f s" % (after - before))
