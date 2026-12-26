"""A dusty control record on a deck, and another maker's record after it (#333), in the real Engine.

    SBX_BOARD=RMZ2 SBX_DECK=2 SBX_CARTRIDGE=6 SBX_ASK=tools/az01-packer/dvs-dust-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

Clicks of 5 to 10 ms, half as loud again as the record, every half to one and a half seconds, for DUST_SECONDS (30; 0: none) of a second-generation Traktor record: the deck goes
forwards with it all the time, and its place is known at the end. Then records of other makers and that one in turn: each is known.
"""
import os
import time
import wave

import numpy as np
from dvs_ask import RATE, steady

SECONDS = int(os.environ.get("DUST_SECONDS", "30"))
TURNS = int(os.environ.get("DUST_TURNS", "1"))  # how often through the nine changes of record


def dust(path, seed):
    with wave.open(path) as w:
        p, x = w.getparams(), np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).copy()
    rnd, at, n, peak = np.random.default_rng(seed), RATE * 2, 0, np.abs(x).max()
    while at < len(x) - RATE:
        k = int(RATE * rnd.uniform(0.005, 0.010))
        x[at:at + k] = np.clip((rnd.random((k, 2)) - 0.5) * 3 * peak, -32768, 32767)
        at += int(RATE * rnd.uniform(0.5, 1.5)); n += 1
    with wave.open(path + ".new", "wb") as w:
        w.setparams(p); w.writeframes(x.tobytes())
    os.rename(path + ".new", path)
    return n


def apart(rows):
    """How far track and record drift apart: where the track stands at first is its own matter."""
    v = np.array([r[0] - r[1] for r in rows if r[1] is not None])
    return list(np.abs(v - np.median(v))) if len(v) else []


def run(ask):
    d = ask.deck
    ask.song(d, 120, 240)
    ask.settings(**{"dvs_deck%d" % d: "auto", "dvs_start%d" % d: 0})
    for k, record in enumerate(("traktor_mk2_a", "traktor_mk2_b") if SECONDS else ()):
        long = ask.record(record, [(30.0, steady(1, SECONDS))])
        n = dust(ask.root + "/tmp/dvs-scenario.wav", k + 1)
        ask.js("watch(%d)" % d); ask.start(); ask.at(long - 0.3)
        rows = ask.js("watchEnd()"); last = ask.js("look(%d)" % d); ask.stop()
        pos = [r[0] for r in rows]
        back = sum(b < a - 0.05 for a, b in zip(pos[20:], pos[21:]))
        off = apart(rows[20:])
        ask.check(back == 0 and len(off) > len(rows) * 0.6 and max(off) < 0.3 and bool(last["dvs"] and last["dvs"]["locked"]),
                  "%s, %d s with %d clicks: backwards %d times, place known in %d of %d looks, at most %.3f s off it, known at the end: %s"
                  % (record, SECONDS, n, back, len(off), len(rows) - 20, max(off or [9]), last["dvs"]))
        time.sleep(2.0)
    for record in ("serato_2a", "traktor_mk2_a", "pioneer_a", "traktor_mk2_b", "serato_2b", "traktor_mk2_a", "traktor_a", "traktor_mk2_b", "pioneer_b") * TURNS:
        long = ask.record(record, [(40.0, steady(1, 5.0))])
        ask.js("watch(%d)" % d); ask.start(); ask.at(long - 0.3)
        rows = ask.js("watchEnd()"); ask.stop()
        first = next((i for i, r in enumerate(rows) if r[1] is not None and 40.0 <= r[1] < 42.0), len(rows))  # until then the last record's place may be shown
        stale, rows = sum(r[1] is not None for r in rows[:first]), rows[first:]
        off = apart([r for r in rows if r[1] is not None and r[1] > 42.0])
        known = [r for r in rows if r[1] is not None and r[1] > 40.0]
        end = np.median([r[0] - r[1] for r in known[-10:]]) if known else 0.0
        late = [r[1] - 40.0 for r in known if abs(r[0] - r[1] - end) > 0.3]
        ask.say("     %s: place first shown %.2f s after the needle, the track with it from %.2f s on (%d looks showed the last one's place)" % (record, known[0][1] - 40.0 if known else -1, max(late or [0]), stale))
        ask.check(len(off) >= 3 and max(off) < 0.3, "%s after the last one: known in %d looks from its third second on, at most %.3f s off" % (record, len(off), max(off or [9])))
