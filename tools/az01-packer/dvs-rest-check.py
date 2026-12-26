"""The DJ's own controls while a hand holds the control record (#506, discussion 565), in the real Engine of a PRIME 4 / PRIME 4+ with its stand-in panel.

    SBX_NO_DRAW=1 SBX_ASK=tools/az01-packer/dvs-rest-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

After two seconds under a hand the deck is the DJ's: platter, PLAY, CUE, pads, LOAD and the pitch fader do what they do on a deck without DVS. Since the hook takes such a deck back by
itself when the record starts, nothing of that may have changed. The same things are done twice, once with DVS off and once while the record is held still, and what the deck did is
compared: how fast it went meanwhile, how far it came, whether it plays. Then the hand lets go of the record, after each of them: the deck has to follow it at once, also when it plays
by PLAY at that moment, and a hand on the platter keeps it.
"""
import importlib.util
import os
import time
import urllib.request

import numpy as np
from dvs_ask import beats, steady

spec = importlib.util.spec_from_file_location("buttons", os.path.join(os.path.dirname(os.path.abspath(__file__)), "dvs-buttons-check.py")); B = importlib.util.module_from_spec(spec); spec.loader.exec_module(B)
PANEL = {1: 4, 2: 5}  # MIDI channel of the left and the right platter
JOGS = {"JC11": (33, 0x37, 0x4d, 40), "JC11S": (33, 0x37, 0x4d, 40), "JP24": (17, None, 0x15, 8), "JP21": (33, 0x11, 0x31, 40)}  # touch, its angle (upper and lower 7 bits), and a step: <board>_Controller_Assignments.qml
LIST = "Track/QuickCue1"


class Platter:
    def __init__(self, d, board):
        self.ch, self.at = PANEL[d], 8192
        self.note, self.upper, self.lower, self.step = JOGS.get(board, JOGS["JC11"])
        try:
            self.there = board in JOGS and bool(self.get("/count"))
        except OSError:
            self.there = False  # no stand-in panel in this sandbox

    def get(self, path):
        return urllib.request.urlopen("http://127.0.0.1:8098" + path, timeout=5).read()

    def touch(self, on):
        self.get("/note?ch=%d&note=%d&vel=%d" % (self.ch, self.note, 127 if on else 0))

    def turn(self, step, seconds):
        for _ in range(int(seconds / 0.01)):
            self.at = (self.at + step * self.step) % 16384
            if self.upper is not None:
                self.get("/cc?ch=%d&cc=%d&val=%d" % (self.ch, self.upper, self.at >> 7))
            self.get("/cc?ch=%d&cc=%d&val=%d" % (self.ch, self.lower, self.at & 127)); time.sleep(0.008)


def things(ask, k, p):
    """name: what the DJ does. Each begins paused at 60 s and says [how fast the song went, how far it came, whether it plays, and what else can be said]."""
    def goes(act, seconds=0.0):
        a = ask.state(k.d); act(); time.sleep(seconds); b = ask.state(k.d); return a, b

    def far(a, b):
        return (b["pos"] - a["pos"]) / 1000

    def speed(seconds=0.6):
        a, b = goes(lambda: None, seconds); return far(a, b) / max(0.001, (b["at"] - a["at"]) / 1000)

    def turned(touch, step):
        def f():
            if touch:
                p.touch(True); time.sleep(0.05)
            p.turn(step, 0.02); time.sleep(0.25)  # the first word after a touch only says where the platter stands
            a, _ = goes(lambda: p.turn(step, 0.5)); time.sleep(0.25); b = ask.state(k.d)
            if touch:
                p.touch(False)
            time.sleep(0.4); c = ask.state(k.d)
            return [far(a, b), far(b, c), bool(c["play"])]
        return f

    def play():
        k.set("Play", True); time.sleep(0.4); v = speed(); on = bool(ask.state(k.d)["play"]); k.set("Play", False); time.sleep(0.4)
        return [v, on, speed(0.3), bool(ask.state(k.d)["play"])]

    def touched_while_it_plays():
        k.set("Play", True); time.sleep(0.4); p.touch(True); time.sleep(0.4); held = speed(0.4); p.touch(False); time.sleep(0.5); v = speed(0.4); k.set("Play", False); time.sleep(0.3)
        return [held, v]

    def held(what, seconds=0.9):
        def f():
            a = ask.state(k.d); k.set(what, True); time.sleep(0.3); v = speed(seconds - 0.3); k.set(what, False); time.sleep(0.4); b = ask.state(k.d)
            # A song that goes on: by the time that went by, or this says how long a busy host took from one press to the next.
            return [v, far(a, b) / ((b["at"] - a["at"]) / 1000 if b["play"] else 1.0), bool(b["play"])]
        return f

    def loop():
        k.press("Track/AutoLoopEnable"); time.sleep(0.2); on = ask.state(k.d)["loop"]; k.set("Play", True); time.sleep(1.2); s = ask.state(k.d); k.set("Track/LoopEnableState", False); k.set("Play", False); time.sleep(0.3)
        return [bool(on), bool(s["loop"]), bool(s["play"]), bool(ask.state(k.d)["loop"])]

    def fader():
        ask.js('tr("%s/Speed").value = 0.8' % k.p); time.sleep(0.2); out = play()[:2]; ask.js('tr("%s/Speed").value = 0.5' % k.p); return out

    def another():
        k.put("two"); ok = k.has("two", 20); time.sleep(0.4); s = ask.state(k.d); out = [ok, s["pos"] / 1000, bool(s["play"])] + play()[:2]; k.put("one"); return out + [k.has("one", 20)]

    out = {"PLAY on and off": play, "CUE held and let go": held("Track/CueAction"), "a hot cue held and let go": held(LIST), "an auto loop, PLAY, and out": loop, "the pitch fader, then PLAY": fader,
            "LOAD": another}
    if p.there:
        out.update({"the platter with a hand on it, forwards": turned(True, 1), "back": turned(True, -1), "the platter without a touch": turned(False, 1), "a hand on the platter while it plays": touched_while_it_plays})
    return out


def near(a, b):
    return len(a) == len(b) and all(x == y if isinstance(x, bool) or isinstance(y, bool) else abs(x - y) < max(0.08, 0.15 * max(abs(x), abs(y))) for x, y in zip(a, b))


def one_round(ask, k, p):
    out = {}
    for name, do in things(ask, k, p).items():
        k.set("Play", False); ask.seek(k.d, 60); time.sleep(0.3)
        out[name] = do()
    k.set("Play", False); ask.seek(k.d, 60); time.sleep(0.3)
    return out


def run(ask):
    k, p = B.Deck(ask, ask.deck), Platter(ask.deck, ask.board)
    for name, bpm in (("one", 120), ("two", 126)):
        beats(ask.root + "/data/music/%s.wav" % name, bpm, 180)
    ask.js('tr("%s").string = "Off"' % B.LOCK)
    k.put("one"); assert k.has("one", 90)
    ask.js('tr("%s/Track/KeyLock").state = false; tr("%s/ExternalScratchWheelScratchEnable").state = true; tr("%s/Speed").value = 0.5' % (k.p, k.p, k.p))
    ask.seek(k.d, 60); time.sleep(0.4); k.press(LIST); time.sleep(0.4); k.press("Track/CueAction"); time.sleep(0.4)
    ask.settings(**{"dvs_deck%d" % k.d: "off"})
    without = one_round(ask, k, p)
    ask.settings(**{"dvs_deck%d" % k.d: "auto", "dvs_start%d" % k.d: 0})
    # The record runs, a hand stops it and holds it. How long the round takes is the host's affair, so the record rests for as long as it has to, and what follows is a recording of its own.
    held = [steady(1, 4.0), 1 - (np.arange(1764) + 0.5) / 1764, steady(0, 150)]
    ask.record("serato_2a", [(70.0, np.concatenate(held))]); ask.start(); ask.at(7.0)
    ask.check(not ask.state(k.d)["held"], "held for three seconds: the deck is the DJ's")
    within = one_round(ask, k, p)
    ask.check(not ask.state(k.d)["held"], "and at the end it still is")
    ask.stop(0.5)
    if p.there:
        ask.check(all(r["the platter with a hand on it, forwards"][0] > 0.1 and r["back"][0] < -0.1 for r in (without, within)), "the platter moves the song forwards and back, with and without DVS")
    else:
        ask.say("     NOT RUN: the platter, this sandbox has no stand-in panel for %s" % ask.board)
    for name, a in without.items():
        ask.check(near(a, within[name]), "%s: without DVS %s, while the record is held %s" % (name, B.show(a), B.show(within[name])))
    # The hand lets go of the record in three situations, each after a hold of three seconds.
    go = [steady(1, 3.0), 1 - (np.arange(1764) + 0.5) / 1764, steady(0, 4.0), (np.arange(6615) + 0.5) / 6615]
    def lets_go(name, before, after, want):
        ask.seek(k.d, 60); time.sleep(0.4); ask.record("serato_2a", [(70.0, np.concatenate(go + [steady(1.04, 5.0)]))]); ask.start(); ask.at(5.6); before(); ask.at(7.04 + 0.15 + 0.8)
        a = ask.state(k.d); ask.at(7.04 + 0.15 + 2.3); b = ask.state(k.d); v = (b["pos"] - a["pos"]) / (b["at"] - a["at"]); after(); ask.stop(3.0); k.set("Play", False)
        ask.check(abs(v - want) < 0.03, "the hand lets go of the record, %s: the song goes %.3f times as fast, %.2f is right" % (name, v, want))
    lets_go("the deck is paused", lambda: None, lambda: None, 1.04)
    lets_go("PLAY was pressed meanwhile", lambda: k.set("Play", True), lambda: None, 1.04)
    lets_go("after a hot cue", lambda: k.press(LIST, 0.3), lambda: None, 1.04)
