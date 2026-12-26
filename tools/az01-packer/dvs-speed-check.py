"""Does the deck run at the speed of its record, also when that changes WHILE it plays (#537)? In every state a DJ may have the deck in.

    SBX_DECK=3 SBX_LINE=3 SBX_ASK=tools/az01-packer/dvs-speed-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

The turntable's pitch slider moves in steps of 7 s: 0, +2, +4, +8, -4 %. For each step: the record's speed and the deck's. The clock is another deck that
plays at 0 % all the time: a busy host plays its stand-in sound card unevenly, and both decks with it.
"""
import os
import time

import numpy as np
from dvs_ask import ramp, steady

STEPS = (1.0, 1.02, 1.04, 1.08, 0.96)


def slider(steps=STEPS, seconds=7.0):
    out, was = [], steps[0]
    for v in steps:
        out += [ramp(was, v, 0.8), steady(v, seconds - 0.8)]
        was = v
    return np.concatenate(out)


def follow(ask, name, before=None, profile="serato_2a", steps=STEPS, start=60, during=None):
    """One take. Returns the deck's speed at every step."""
    d = ask.deck
    ask.seek(d, 10); time.sleep(0.3)
    if before:
        ask.js(before); time.sleep(1.0)
    ask.record(profile, [(start, slider(steps))])
    both = "[look(%d), look(%d)]" % (d, ask.other)
    ask.js('tr("/Engine/Deck%d/Track/SetSongPosition").value = 0.02; tr("/Engine/Deck%d/Play").state = true' % (ask.other, ask.other))
    ask.start()
    got = []
    for k in range(len(steps)):
        ask.at(7.0 * k + 3.0)
        if during and k == 0:
            ask.js(during)
        way, clock, was = 0.0, 0.0, ask.js(both)
        while ask.heard() < 7.0 * k + 6.6:
            time.sleep(0.25)
            now = ask.js(both)
            x, c = (now[i]["pos"] - was[i]["pos"] for i in (0, 1))
            if 0 < c < 2000 and 0 < x < 2.0 * c: # not over the end of a loop
                way, clock = way + x, clock + c
            was = now
        b = was[0]
        got.append(way / clock if clock else 0.0)
    s = ask.dvs()
    ok = all(abs(g - v) < 0.008 for g, v in zip(got, steps))
    ask.check(ok, "%s: record %s deck %s | loop %s held %s play %s sync %s shown %s | drive %s heard %s carrier %s locked %s pitch %s %s pair %s" % (
        name, " ".join("%.3f" % v for v in steps), " ".join("%.3f" % g for g in got), b["loop"], b["held"], b["play"], b["sync"], b["shown"],
        s.get("drive"), s.get("heard"), s.get("carrierHz"), s.get("locked"), s.get("pitch"), s.get("profile"), s.get("pair")))
    ask.stop()
    return got


def run(ask):
    d = ask.deck
    o = ask.other = 1 if d != 1 else 2
    p = "/Engine/Deck%d" % d
    ask.song(d, 120); ask.song(o, 126)
    play, rest = 'tr("%s/Play").state = true' % p, 'tr("%s/Play").state = false' % p
    sync, free = 'press("%s/Sync")' % p, 'press("%s/UnSync")' % p
    two = (1.0, 1.04, 0.98) # one step up and one down say it as well
    only = os.environ.get("SBX_ONLY", "")
    for name, before, during, after, steps in (
            ("deck paused", None, None, None, STEPS),
            ("PLAY pressed first", play, None, rest, two),
            ("PLAY pressed while it follows", None, play, rest, two),
            ("SYNC on", sync, None, free, two),
            ("SYNC on and PLAY", sync + "; " + play, None, free + "; " + rest, two),
            ("SYNC pressed while it follows", None, sync, free, two),
            ("key lock on", 'tr("%s/Track/KeyLock").state = true' % p, None, 'tr("%s/Track/KeyLock").state = false' % p, two),
            ("slip on", 'tr("%s/Track/SlipMode").state = true' % p, None, 'tr("%s/Track/SlipMode").state = false' % p, two),
            ("a loop of 4 s on", 'press("%s/Track/LoopIn"); tr("%s/Track/SetSongPosition").value = 14000 / ms(%d, "TrackLength"); press("%s/Track/LoopOut")' % (p, p, d, p), None,
             'tr("%s/Track/LoopEnableState").state = false' % p, two),
            ("a hand on and off the unit's platter, vinyl mode off", None,
             'tr("%s/ExternalScratchWheelTouch").state = false; tr("%s/ExternalScratchWheelScratchEnable").state = false' % (p, p), None, two),
            ("its fader at +6 %", 'tr("%s/Speed").value = 0.875' % p, None, 'tr("%s/Speed").value = 0.5' % p, two)):
        if only and only not in name:
            continue
        try:
            follow(ask, name, before, steps=steps, during=during)
        except Exception as e: # a path this Engine does not have: said, and on with the next
            ask.say("NOT RUN", name, repr(e)); ask.stop()
        if after:
            ask.js(after)
    ask.settings(**{"dvs_deck%d" % d: "traktor"}); time.sleep(1.5)
    ask.js(play)
    ask.failed, keep = [], list(ask.failed)
    follow(ask, "(must not follow) the row says Traktor, the record is Serato's, PLAY", steps=two)
    ask.failed = keep
