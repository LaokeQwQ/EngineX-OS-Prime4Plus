"""A hand holds the record at the cue, rocks it slowly, and lets it go (#506: "every once in a while the waveforms freeze for a moment or disappear and return,
with a glitch in the sound"), in the real Engine.

    SBX_ASK=tools/az01-packer/dvs-cue-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a      DVS_CUE_MODE=auto|serato

Measured each time it is let go: how long the deck has no record although it turns, how far the track is off it afterwards, and the needle drops the decoder
saw. There is none. In 5.4.0.5 a record that crept was taken for another maker's, which let go of the deck, and for a needle that was put down
somewhere else, which sent the track there.
"""
import os
import threading
import time

import numpy as np
from dvs_ask import RATE, UP, ramp, steady

TURNS = [(0.02, 5.0), (0.03, 3.0), (-0.03, 4.0), (0.05, 6.0), (0.04, 2.5), (-0.02, 6.0)]  # speed, seconds


def run(ask):
    d = ask.deck
    mode = os.environ.get("DVS_CUE_MODE", "auto")
    ask.settings(**{"dvs_deck%d" % d: mode})
    ask.song(d, 120, 240)
    ask.seek(d, 60); time.sleep(0.3)
    speeds, plays, at = [steady(1, 3)], [], 3.0
    for v, sec in TURNS:
        t = np.arange(int(sec * RATE)) / RATE
        speeds += [ramp(1, 0, 0.12), v + 0.03 * np.sin(2 * np.pi * 0.4 * t), steady(0, 0.3), ramp(0, 1, 0.1), steady(1, 2.5)]
        at += 0.12 + sec + 0.3; plays.append(at); at += 2.6
    speeds = np.concatenate(speeds)
    ask.record("serato_2a", [(100.0, steady(1, 1.5)), (UP, 0.6), (30.0, speeds)])
    offset = 2.1
    place = 30.0 + np.cumsum(speeds) / RATE
    known, stop = [], threading.Event()  # (seconds of the record heard, does the decoder know the record)

    def listen():
        while not stop.is_set():
            known.append((ask.heard(), bool(ask.dvs().get("carrierHz")))); time.sleep(0.01)
    ask.js("watch(%d)" % d); ask.start()
    n = ask.at(offset + 2.5) or ask.dvs().get("needleSeq", 0)
    listener = threading.Thread(target=listen, daemon=True); listener.start()
    ask.at(offset + at - 0.3)
    stop.set(); listener.join()
    rows = ask.js("watchEnd()"); ask.stop()
    drops = rows[-1][2] - n
    # A deck that stood although its record turned is behind it from then on.
    bad, last = 0, None
    for k, p in enumerate([-0.5] + plays):  # before the first time, and after each
        a, b = place[int((p + 1.4) * RATE)], place[int((p + 2.4) * RATE)]
        apart = [r[0] - r[1] for r in rows if r[1] is not None and a <= r[1] <= b]
        now = float(np.median(apart)) if len(apart) >= 3 else None
        if k == 0:
            last = now; continue
        mine = [(t, v) for t, v in known if offset + p <= t < offset + p + 2.4]
        deaf = sum(t1 - t0 for (t0, v), (t1, _) in zip(mine, mine[1:]) if not v)
        ask.say("let go after %.1f s at %+.2f of the speed: for %.2f s the deck had no record, then %s" % (
            TURNS[k - 1][1], TURNS[k - 1][0], deaf, "no reading of the two (%d)" % len(apart) if now is None or last is None else "the track is %+.2f s off it" % (now - last)))
        bad += deaf > 0.1 or (now is not None and last is not None and abs(now - last) > 0.25)
        last = last if now is None else now
    ask.say("needle drops counted: %d" % drops)
    ask.check(drops == 0, "%s: no needle drop: none was made (%d)" % (mode, drops))
    ask.check(bad == 0, "%s: the deck goes with its record each time it is let go (not %d times of %d)" % (mode, bad, len(plays)))
