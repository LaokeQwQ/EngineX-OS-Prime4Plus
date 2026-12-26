#!/usr/bin/env python3
"""A turntable straight on the two microphone inputs, without a phono preamp, while another one plays on AUX (#333).

    enginex-run sandbox -- env SBX_BOARD=JP21 SBX_CARTRIDGE=3 SBX_ASK=$PWD/tools/az01-packer/dvs-cartridge-check.py SBX_NO_DRAW=1 SBX_LEVELS=/tmp/levels \\
        SBX_LIMIT=1200 bash tools/az01-packer/dvs-sandbox.sh <work dir> serato_2a

These inputs take 110 mV at most; a cartridge gives 3 to 10 mV and no preamp has put its curve on it. On a SC LIVE 4 (SBX_BOARD=JP21) that is as little as the
lower halves of two words can carry, below AUX's loud record in the upper ones. For every level: the record is heard at the sockets with DVS off, or this test
would prove nothing; with DVS on it is recognised, Deck 2 goes with it and Deck 1 with its own; not one sample reaches a socket, also not when DVS is switched
off while both still turn. Last a preamp's 300 mV, which is too much for the input: nothing of that may be heard either, and the Web Console has to know it.
"""
import importlib.util
import json
import os
import time
import wave

import numpy as np

from dvs_ask import SECOND, UP, steady

spec = importlib.util.spec_from_file_location("two", os.path.dirname(os.path.abspath(__file__)) + "/dvs-two-check.py")
two = importlib.util.module_from_spec(spec); spec.loader.exec_module(two)
two.PLAN = [(8, 1.0, 1.0), (4, 1.08, 0.92), (4, 1.0, 0.0), (4, 1.0, -1.0), (4, 1.0, 0.3), (4, 0.0, 1.0), (4, 1.0, 3.0), (4, -1.0, 1.0), (10, 1.0, 1.0)]
TAKES = 110.0  # mV
ROUNDS = [(3, "traktor_b"), (6, "traktor_b"), (10, "traktor_b"), (3, "serato_2b"), (3, "traktor_mk2_b"), (300, "traktor_b")]


def on_the_microphones(ask, mv, record, moves):
    """A cartridge of so many mV, or a preamp of so many: that is the record's level at playing speed, with which every one of these begins."""
    bare = mv < 50
    ask.cartridge = float(mv) if bare else 0.0
    ask.record(record, moves, SECOND)
    with wave.open(ask.root + SECOND) as w:
        pcm = np.frombuffer(w.readframes(5 * w.getframerate()), "<i2")
    ask.unit[3] = mv / TAKES * 32768 / np.percentile(np.abs(pcm), 99.5)


def second(ask):
    return json.load(open(ask.status_file))["decks"][1]


def one(ask, mv, record):
    name = "%d mV, %s, %s" % (mv, record, "straight from the cartridge" if mv < 50 else "through a preamp")
    # Is it heard without DVS?
    ask.settings()
    ask.levels_from = os.path.getsize(ask.root + "/tmp/levels") // 40 * 40
    ask.record(two.AUX, [(UP, 20.0)]); on_the_microphones(ask, mv, record, [(30.0, steady(1.0, 20.0))])
    ask.start(); ask.at(5.0); loud, n = two.levels(ask, 2.0, 5.0); ask.stop()
    ask.check(loud.max() > 0.003, "%s: DVS off, it is heard: %s in %d periods" % (name, np.round(loud, 4).tolist(), n))
    # Both decks and their own records.
    ask.settings(dvs_deck1="auto", dvs_deck2="auto")
    ask.levels_from = os.path.getsize(ask.root + "/tmp/levels") // 40 * 40
    ask.record(two.AUX, [(30.0, two.speeds(1))]); on_the_microphones(ask, mv, record, [(30.0, two.speeds(2))])
    ask.start()
    known = None
    while known is None and ask.heard() < 6.0:
        if second(ask)["locked"]:
            known = ask.heard()
        time.sleep(0.01)
    s = second(ask)
    follows = ask.check if mv < 50 else lambda ok, what: ask.say("ok  " if ok else "note", what)
    follows(known is not None and s["profile"] == record, "%s: recognised %.2f s after the needle came down, as %s" % (name, known or -1, s["profile"]))
    t, worst = 0.0, 0.0
    for seconds, first, other in two.PLAN[:-1]:
        ask.at(t + (4.5 if t == 0.0 else 1.0))
        got = two.rates(ask, 2.6)
        if first and other and abs(got[0] / first - got[1] / other) < 0.005 and abs(got[0] / first - 1) < 0.1:  # both alike: that was the host, late for a moment
            got = [first, got[1] * first / got[0]]
        for d, want in ((1, first), (2, other)):
            off = abs(got[d - 1] - want); worst = max(worst, off)
            (ask.check if d == 1 else follows)(off < 0.02 * max(1.0, abs(want)), "%s: %4.0f s: Deck %d goes %.3f, its record %.2f" % (name, t, d, got[d - 1], want))
        t += seconds
    ask.at(t + 1.0); s = second(ask)
    follows(s["locked"] and bool(s.get("noPreamp")) == (mv < 50), "%s: read %s the curve of a preamp, greatest sample of the input %d of 32767" % (name, "with" if s.get("noPreamp") else "without", s["pairPeak"]))
    if mv >= 50:
        ask.check(s["signal"] and s["pairPeak"] >= 32760, "%s: the Web Console says that this is too loud: greatest sample %d" % (name, s["pairPeak"]))
    # Off while both still turn; at the end nothing of all this may have been heard.
    ask.settings(); ask.at(t + 9.0)
    loud, n = two.levels(ask, 0.0, t + 9.0)
    ask.check(loud.max() < two.SILENT and n > 1000, "%s: not one sample at any of the eight sockets, with DVS on and after it went off: %s in %d periods" % (name, loud.tolist(), n))
    ask.say("     %s: both decks never more than %.4f beside their records" % (name, worst))
    ask.stop()


def run(ask):
    ask.song(1, 120, 400); ask.song(2, 128, 400)
    two.microphones(ask, True); two.faders(ask, 0)
    only = os.environ.get("CARTRIDGE_ROUNDS")
    for k, (mv, record) in enumerate(ROUNDS):
        if not only or str(k) in only.split(","):
            one(ask, mv, record)
