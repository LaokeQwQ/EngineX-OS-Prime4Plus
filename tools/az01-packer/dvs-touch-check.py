"""The deck's own platter is touched while a control record drives the deck (#506), in the real Engine of a PRIME 4 / PRIME 4+ with its stand-in panel.

    SBX_ASK=tools/az01-packer/dvs-touch-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

A hand that brushes the platter must do nothing to a deck that follows its record. A second after the record has let go of the deck, and on a deck without one,
the platter stops the track and lets it go on, as ever.
"""
import time
import urllib.request

import numpy as np
from dvs_ask import steady

TOUCH = (4, 33)  # channel of the left platter, note: JC11_Controller_Assignments.qml


def note(on):
    urllib.request.urlopen("http://127.0.0.1:8098/note?ch=%d&note=%d&vel=%d" % (TOUCH + (127 if on else 0,)), timeout=5).read()


def touch(ms):
    note(True); time.sleep(ms / 1000); note(False)


def run(ask):
    d = ask.deck
    ask.song(d, 120, 240)
    ask.seek(d, 60); time.sleep(0.5)
    ask.js('tr("/Engine/Deck%d/ExternalScratchWheelScratchEnable").state = true' % d) # VINYL is lit: the platter scratches
    ask.js('tr("/Engine/Deck%d/Play").state = true' % d); time.sleep(1.5)
    hold = '(opt("/GUI/Scripted/EngineXRecordHolds%d") || {}).state' % d

    def platter(name):
        note(True); time.sleep(0.6)
        a = ask.state(d); time.sleep(0.5); b = ask.state(d); note(False)
        time.sleep(1.5); c = ask.state(d); time.sleep(1.5); e = ask.state(d)
        held, on = (b["pos"] - a["pos"]) / (b["at"] - a["at"]), (e["pos"] - c["pos"]) / (e["at"] - c["at"])
        ask.check(abs(held) < 0.1 and 0.85 < on < 1.15, "%s: the platter holds the track (%.2f of the speed) and lets it go on (%.2f)" % (name, held, on))
    platter("no record")
    ask.js('tr("/Engine/Deck%d/Play").state = false' % d); time.sleep(0.5)
    ask.seek(d, 60); time.sleep(0.3)

    ask.record("serato_2a", [(100.0, steady(1, 24))])
    ask.start(); ask.at(3.0)
    ask.say("told to the platter's file: a record holds the deck:", ask.js(hold))
    ask.js("""(function () { const t = tr("/Engine/Deck%d/ExternalScratchWheelTouch"); probe.fz = {n: 0}; t.stateChanged.connect(function () { probe.fz.n++ }) })()""" % d)

    def drift(act):
        ask.js("watch(%d)" % d); a = ask.heard(); act(); ask.at(a + 5.0)
        rows = [r[0] - r[1] for r in ask.js("watchEnd()") if r[1] is not None]
        return float(np.median(rows[-20:]) - np.median(rows[:20])), float(max(abs(np.median(rows[k:k + 5]) - np.median(rows[:20])) for k in range(len(rows) - 5)))

    def brush():
        for ms in (300, 60, 60, 60, 1200):
            touch(ms); time.sleep(0.3)
    alone, away = drift(lambda: None)
    changes = ask.js("probe.fz.n")
    moved, off = drift(brush)
    changes = ask.js("probe.fz.n") - changes
    ask.say("the track against its record in 5 s: %.3f s and at most %.3f s without a touch, %.3f and at most %.3f with five" % (alone, away, moved, off))
    ask.check(changes == 0, "touched five times: Engine hears nothing of it (it heard %d changes)" % changes)
    ask.check(abs(moved - alone) < 0.06 and off < away + 0.08, "and the track stays with its record")
    ask.check(ask.state(d)["held"], "the record holds the deck")
    ask.stop(3.0)
    ask.check(not ask.state(d)["held"], "the record has let go")
    ask.js('tr("/Engine/Deck%d/Play").state = true' % d); time.sleep(1.5)
    platter("a second after the record")
    ask.say("told now:", ask.js(hold))
