#!/usr/bin/env python3
"""A deck that stands beside a turning control record says why, in the real Engine of a PRIME 4 (#506).

    SBX_BOARD=JC11 SBX_DECK=4 SBX_ASK=tools/az01-packer/dvs-why-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a

A PRIME 4 owner's Deck 4 stood for nine minutes beside its record, and neither the unit nor its log could say what was wrong. Here one side of the record does not arrive
(the contact of a needle, a headshell or a plug), then both do, then music is on the input. The screen says it in words, once and again with a new song, not while the
channel is on LINE, and never when the record is read. Two pictures of the screen end up in the work directory: look at them.
"""
import os
import shutil
import time
import urllib.request
import wave

import numpy as np
from dvs_ask import RATE, beats, steady


def panel(path):
    return urllib.request.urlopen("http://127.0.0.1:8098" + path, timeout=5).read().decode()


def sides(ask, left, right):
    """The record as its input gets it: so much of each side; what is missing lets a fortieth of the other one through."""
    path = ask.root + "/tmp/dvs-scenario.wav"
    with wave.open(path, "rb") as w:
        rate, pcm = w.getframerate(), np.frombuffer(w.readframes(w.getnframes()), "<i2").reshape(-1, 2).astype(float)
    out = np.stack([pcm[:, 0] * left + (1 - left) * pcm[:, 1] / 40, pcm[:, 1] * right + (1 - right) * pcm[:, 0] / 40], 1)
    with wave.open(path + ".new", "wb") as w:
        w.setnchannels(2); w.setsampwidth(2); w.setframerate(rate); w.writeframes(np.round(out).astype("<i2").tobytes())
    os.rename(path + ".new", path)


def banner(ask):
    return ask.js('(function () { const b = named("EngineX_DvsMissingBanner")[0]; return b && b.visible ? b.children[0].text : "" })()')


def word(ask):
    return ask.js('pack()["scDvsMissing"]')


def wait(ask, wanted, seconds=8):
    """The page has the word, and after how much of the record."""
    end = ask.heard() + seconds
    while ask.heard() < end:
        if word(ask) == wanted:
            return ask.heard()
        time.sleep(0.1)
    return None


def picture(ask, name):
    ask.js("(function () { probe.fz = 0; named('EngineX_DvsMissingBanner')[0].parent.grabToImage(function (r) { probe.fz = r.saveToFile('/tmp/%s.png') ? 1 : 2 }); return 1 })()" % name)
    ask.until("probe.fz", 30)
    shutil.copy(ask.root + "/tmp/%s.png" % name, ask.work)


def run(ask):
    ask.settings(dvs_deck3="serato", dvs_deck4="serato")
    ask.song(4, 124)
    ask.check(word(ask) == "" and banner(ask) == "", "nothing on the input yet, and nothing is said")

    ask.record("serato_2b", [(20.0, steady(1.0, 60))])
    sides(ask, 1.0, 0.0)
    ask.start()
    at = wait(ask, "left4")
    ask.check(at is not None and at < 4.5, "one side of the record does not arrive: the page knows after %s s of it" % (at and round(at, 1)))
    said = banner(ask)
    ask.check(said.startswith("DVS: Deck 4: only the left side of its record arrives"), "the screen says: %r" % said)
    picture(ask, "why-left")
    ask.check(abs(ask.rate(4, 2.0)) < 0.02, "and the deck stands")
    ask.at(ask.heard() + 14)
    ask.check(word(ask) == "left4" and banner(ask) == "", "the notice goes after fifteen seconds; in the settings it stays")
    beats(ask.root + "/data/music/new.wav", 126, 120)
    ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck4").url = "file:///data/music/new.wav"')
    ask.until('(function () { const b = named("EngineX_DvsMissingBanner")[0]; return b && b.visible })()', 15)
    ask.check(True, "a new song on the deck brings it back")
    panel("/note?ch=15&note=24&vel=127")
    ask.until('pack()["scDvsMissing"] === ""', 10)
    ask.check(banner(ask) == "", "CH4 on LINE: the DJ hears the input itself, and nothing is said")
    panel("/note?ch=15&note=24&vel=0")
    ask.until('pack()["scDvsMissing"] === "left4"', 10)
    ask.check(True, "and again when it is back on USB")

    ask.stop()
    ask.record("serato_2b", [(20.0, steady(1.0, 40))])
    ask.start()
    ask.until('pack()["scDvsMissing"] === ""', 20)
    ask.song(4, 124)
    ask.at(ask.heard() + 2)
    said, a, at = banner(ask), ask.state(4), ask.heard()
    time.sleep(3)
    b, went = ask.state(4), ask.heard() - at  # by the record's own clock: a busy host plays its stand-in sound card slower than the clock on the wall
    ask.check(said == "" and abs((b["pos"] - a["pos"]) / 1000 / went - 1.0) < 0.05,
              "both sides arrive: the deck follows (%.2f s of the song in %.2f s of the record), and the screen says %r" % ((b["pos"] - a["pos"]) / 1000, went, said))
    ask.stop(3.0)

    beats(ask.root + "/tmp/dvs-scenario.wav", 120, 40, tone=300.0)
    ask.settings(dvs_deck3="serato", dvs_deck4="off")
    ask.settings(dvs_deck3="serato", dvs_deck4="serato")  # the record of before is forgotten
    ask.start()
    at = wait(ask, "sound4", 12)
    said = banner(ask)
    ask.check(at is not None and "no control record" in said, "music on the input: the screen says %r after %s s" % (said, at and round(at, 1)))
    picture(ask, "why-sound")
    ask.stop()
