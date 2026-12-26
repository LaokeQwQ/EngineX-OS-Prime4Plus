"""A needle that skips, a deck that hums, and a needle put back beside its groove (#506), in the real Engine.

    [SBX_LATE=1.5] SBX_ASK=tools/az01-packer/dvs-skip-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

A needle that skips some grooves moves the track by as much, however far the track is from its record at that moment: PLAY started it before the record was there, or it went to a
hot cue; also when a hand holds the record. A needle that was lifted is a new place, 10 s behind the record, also right beside the old one after a long while, and
where it hops right after it came down. And while a record stands with the needle on it, the hum of a badly earthed deck is no needle drop. Track and record are
read in the same moment.
SBX_LATE: each jump the page asks for reaches Engine so many seconds later, as when a slow stick is still being read or the unit has much to do. The track has to come to the
same places, some seconds later.
"""
import json
import os
import time
import wave

import numpy as np
from dvs_ask import RATE, UP, ramp, steady

GROOVE = 1.8  # s
NEAR = 0.35  # s: Engine takes a moment to go there and the record goes on; on a very busy host this long, on an idle one 0.05
LATE = float(os.environ.get("SBX_LATE") or 0)
MORE, WAIT = 2 * LATE, 2 * LATE + 0.5 if LATE else 0  # s: what the first late jump needs to be put right; and from when on after a needle drop the places count
SLOW = """(function () { const st = pack().scDvsDeckProps(%d), real = st.seek, due = [], w = Qt.createQmlObject('import QtQml; Timer { interval: 5; repeat: true; running: true }', probe, 'late')
  w.triggered.connect(function () { while (due.length && Date.now() >= due[0][0]) real.value = due.shift()[1] })
  st.seek = {get value() { return real.value }, set value(v) { due.push([Date.now() + %d, v]) }} })()"""


def hum(ask, start, end, size, hz, apart, name="/tmp/dvs-scenario.wav"):
    """On both channels of the record that ask.record() wrote, the right one behind by `apart`."""
    path = ask.root + name
    with wave.open(path) as w:
        pcm = np.frombuffer(w.readframes(w.getnframes()), "<i2").astype(float).reshape(-1, 2)
    a, b = int(start * ask.rate_in), int(end * ask.rate_in)
    t = 2 * np.pi * hz * np.arange(len(pcm[a:b])) / ask.rate_in
    pcm[a:b] += size * np.stack([np.sin(t), np.sin(t - apart)], 1)
    with wave.open(path + ".new", "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(RATE); w.writeframes(np.clip(np.rint(pcm), -32768, 32767).astype("<i2").tobytes())
    os.rename(path + ".new", path)


def takes(rows):
    """[needle drops so far, track - record in the middle of it, how much that moved] for every needle count, and for every jump of the track in between."""
    out, last, since = [], None, 0
    for track, rec, drops, speed, _, at in rows:
        if drops != last:
            last, since = drops, at
        if rec is None or abs(speed) < 0.5 or at - since < WAIT * 1000:
            continue
        apart = track - rec
        if not out or out[-1][0] != drops or abs(apart - np.median(out[-1][1][-5:])) > 0.5:
            out.append((drops, []))
        out[-1][1].append(apart)
    return [(n, float(np.median(v)), max(v) - min(v)) for n, v in out if len(v) >= 5]


def play(ask, moves, seconds, *act, noise=None):
    ask.record("serato_2a", moves)
    if noise:
        hum(ask, *noise)
    ask.js("watch(%d)" % ask.deck)
    ask.start()
    for at, what in act:
        ask.at(at); what()
    ask.at(seconds)
    rows = ask.js("watchEnd()")
    ask.stop()
    with open(ask.work + "/skip-rows.jsonl", "a") as f:
        f.write(json.dumps(rows) + "\n")
    return rows


def run(ask):
    d = ask.deck
    ask.song(d, 120, 240)
    ask.seek(d, 60); time.sleep(0.3)
    if LATE:
        ask.js(SLOW % (d, LATE * 1000))
    go = lambda: ask.js('tr("/Engine/Deck%d/Play").state = true' % d)  # the needle is down 1.5 s into the record, and the DJ does not wait for "Track start"

    moves, place = [(100.0, steady(1, 1.5)), (UP, 0.6)], 1.5
    for grooves, seconds in ((0, 6), (-1, 3), (2, 3), (-3, 5), (1, 3)):  # at 2.1, 8.1, 11.1, 14.1, 19.1
        place += grooves * GROOVE; moves.append((place, steady(1, seconds + MORE))); place += seconds + MORE
    down = place + 20.3  # 40.0 without SBX_LATE, 10 s behind it is the track; nearer it would be a needle that skipped
    rows = play(ask, moves + [(UP, 1), (down, steady(1, 2 + MORE)), (down + 2 + MORE - GROOVE, steady(1, 4 + MORE))], 28.5 + 7 * MORE,  # 23.1, 25.1
                (2.5, go), (16.5 + 4 * MORE, lambda: ask.seek(d, 100)))
    got = takes(rows)
    ask.say("needle drops, track - record, spread:", "; ".join("%d %.2f %.2f" % g for g in got))
    first = [g for g in got if -2.8 < g[1] < -1.3]  # PLAY was pressed about 0.4 s after the needle came down
    ask.check(len(first) >= 4 and max(g[1] for g in first) - min(g[1] for g in first) < NEAR,
              "started with PLAY in the lead-in, then one groove back, two on, three back: the track stays as far from its record (%s)" % ", ".join("%.2f" % g[1] for g in first))
    cue = [g[1] for g in got if g[1] > 50]
    ask.check(len(cue) == 2 and abs(cue[0] - cue[1]) < NEAR, "after a hot cue, one groove on: the same (%s)" % ", ".join("%.2f" % v for v in cue))
    last = [g[1] for g in got if g[0] >= got[-1][0] - 1 and g[1] < 0]
    ask.check(last and got[-1][0] - got[0][0] >= 6 and all(abs(v + 10) < NEAR for v in last), "lifted and put down at 40 s: 10 s behind the record, and after another groove back still (%s)" % ", ".join("%.2f" % v for v in last))

    stood = np.concatenate([steady(1, 5), ramp(1, 0, 0.4), steady(0, 20), ramp(0, 1, 0.4), steady(1, 4)])
    got = takes(play(ask, [(100.0, steady(1, 1.5)), (UP, 0.5), (1.5, stood)], 31.5, (2.4, go), noise=(2.0, 31.8, 180, 100, 0.3)))
    ask.say("needle drops, track - record, spread:", "; ".join("%d %.2f %.2f" % g for g in got))
    last = [g for g in got if g[1] > -5]
    ask.check(last and last[-1] is got[-1] and max(g[1] for g in last) - min(g[1] for g in last) < 0.3 and last[0][0] == last[-1][0],
              "a record stands for 20 s, its needle on it, while the deck hums (100 Hz, -48 dBFS): no needle drop, the track goes on from there (%s)" % ", ".join("%.2f" % g[1] for g in last))

    got = takes(play(ask, [(100.0, steady(1, 1.5)), (UP, 0.5), (30.0, steady(1, 4 + MORE)), (UP, 15), (34.6 + MORE, steady(1, 3 + MORE))], 24.0 + 2 * MORE))
    ask.say("needle drops, track - record, spread:", "; ".join("%d %.2f %.2f" % g for g in got))
    ask.check(len(got) >= 2 and got[-1][0] == got[-2][0] + 1 and abs(got[-1][1] - got[-2][1]) < NEAR and abs(got[-1][1] + 10) < NEAR,
              "up for 15 s and put down 0.6 s further on: seen, the track is where the record is (%.2f, before %.2f)" % (got[-1][1], got[-2][1] if len(got) > 1 else 0))

    # A hand stops the record, the needle jumps a groove under it, and the hand lets go; then the needle is lifted, put down at 40 s and hops a groove back at once.
    stops = 1.5 + 4 + MORE + 0.03
    held = [(1.5, np.concatenate([steady(1, 4 + MORE), ramp(1, 0, 0.06), steady(0, 0.5)])), (stops - GROOVE, np.concatenate([steady(0, 0.2), ramp(0, 1, 0.1), steady(1, 3 + 2 * MORE)]))]
    got = takes(play(ask, [(100.0, steady(1, 1.5)), (UP, 0.6)] + held + [(UP, 0.8), (40.0, steady(1, 0.15)), (40.15 - GROOVE, steady(1, 4 + MORE))], 14.6 + 4 * MORE, (2.5, go)))
    ask.say("needle drops, track - record, spread:", "; ".join("%d %.2f %.2f" % g for g in got))
    first = [g[1] for g in got if g[1] > -5]
    ask.check(len(first) >= 2 and max(first) - min(first) < NEAR, "a groove skipped under a hand that holds the record: the track stays as far from its record (%s)" % ", ".join("%.2f" % v for v in first))
    ask.check(abs(got[-1][1] + 10) < NEAR, "put down at 40 s and hopped a groove back 0.15 s later: 10 s behind the record (%.2f)" % got[-1][1])
