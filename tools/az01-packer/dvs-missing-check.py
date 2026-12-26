#!/usr/bin/env python3
"""What the unit says when the switch on SC LIVE 4's back cuts an input off, in the real Engine (#333).

    for cuts in none both aux mic2; do
        SBX_BOARD=JP21 SBX_CUT=1 SBX_SWITCH_CUTS=$cuts SBX_ASK=tools/az01-packer/dvs-missing-check.py tools/az01-packer/dvs-sandbox.sh <dir>-$cuts serato_2a
    done

The unit has one switch "MIC 2 / AUX". No program can tell whether a second contact of it cuts the wire of the other input; the units that do and those that do
not are both played here: `none` lets all four channels through at both places, `both` cuts AUX at MIC 2 and MIC 2 at AUX, `aux` and `mic2` only one of them.
A deck whose record cannot arrive stands still and must say so on the screen and in the Web Console's status; a deck whose record does arrive must say nothing, ever.
"""
import json
import os
import shutil

from dvs_ask import SECOND, beats, steady

AUX, MIC = "serato_2a", "traktor_b"
CUTS = os.environ.get("SBX_SWITCH_CUTS", "none")
SELECT = '(function () { const t = opt("/Engine/Mixer/AuxMic2/InputSelect"); t.index = %d; return t.index })()'


def switch(ask, place):
    """The DJ moves it: Engine gets its message, and the wire what this kind of unit does to it."""
    cut = {"MIC 2": 1 if CUTS in ("both", "aux") else 0, "AUX": 4 if CUTS in ("both", "mic2") else 0}[place]
    ask.js(SELECT % (place == "AUX"))
    with open(ask.root + "/tmp/cut", "r+b") as f:
        f.write(bytes([cut]))


def said(ask):
    try:
        return json.load(open(ask.status_file)).get("missing", "")
    except (OSError, ValueError):
        return "?"


def banner(ask):
    """The words on the screen, "" when they are not there."""
    return ask.js('(function () { const b = named("EngineX_DvsMissingBanner")[0]; return b ? b.children[0].text : "" })()')


def picture(ask, name):
    ask.js("(function () { probe.fz = 0; named('EngineX_DvsMissingBanner')[0].parent.grabToImage(function (r) { probe.fz = r.saveToFile('/tmp/%s.png') ? 1 : 2 }); return 1 })()" % name)
    ask.until("probe.fz", 30)
    shutil.copy(ask.root + "/tmp/%s.png" % name, ask.work)


def look(ask, what, missing, one, two, words="", shot=""):
    """After three seconds of it: the status, the screen, and which of the two records are read."""
    ask.at(ask.heard() + 3.5)
    s, got = ask.js("[fresh[1], fresh[2]]"), said(ask)
    locked = [bool(x and x["locked"] and x["heard"]) for x in s]
    ask.check(got == missing, "%s: the status says %r, wanted %r" % (what, got, missing))
    ask.check(locked == [one, two], "%s: records read: %s, wanted %s" % (what, locked, [one, two]))
    ask.until('pack()["scDvsMissing"] === "%s"' % missing, 20)  # a page that is being drawn on a busy host is late
    if words and not banner(ask):  # it was there for its 15 s before the records started; a song on that deck brings it back
        ask.say("     the notice has gone by now; another song on both decks")
        for d in (1, 2):
            ask.js('tr("/Client/Librarian/AddToDatabaseAndLoadToDeck%d").url = "file:///data/music/another-%d.wav"' % (d, d))
        ask.until('pack()["scDvsMissingShown"]', 12)
    text = banner(ask)
    ask.check((words in text and bool(text)) if words else text == "", "%s: on the screen: %r" % (what, text))
    if shot and text:
        picture(ask, shot)
    for d, turns in ((1, one), (2, two)):
        a = ask.state(d); ask.at(ask.heard() + 1.5); b = ask.state(d)
        went = (b["pos"] - a["pos"]) / (b["at"] - a["at"])
        ask.check((went > 0.7) if turns else abs(went) < 0.02, "%s: Deck %d %s: %.2f" % (what, d, "goes with its record" if turns else "stands", went))


def run(ask):
    ask.song(1, 120); ask.song(2, 128)
    for d in (1, 2):
        beats(ask.root + "/data/music/another-%d.wav" % d, 120 + d, 180)
    kept = ask.root + "/data/enginex/ui/dvs-switch"
    ask.js("(function () { try { PlanckGUI.views.onBoardingController.close() } catch (e) {} return 1 })()")  # the decks are behind it
    ask.record(AUX, [(30.0, steady(1.0, 150))])
    ask.record(MIC, [(30.0, steady(1.0, 150))], SECOND)
    switch(ask, "MIC 2")
    ask.settings(dvs_deck1="serato", dvs_deck2="traktor")
    ask.start(); ask.at(2.0)
    aux_cut, mic_cut = CUTS in ("both", "aux"), CUTS in ("both", "mic2")
    look(ask, "the switch at MIC 2", "aux" if aux_cut else "", not aux_cut, True, "switch on the back at AUX" if aux_cut else "", "missing-aux")
    switch(ask, "AUX")
    look(ask, "moved to AUX", {"both": "oneonly", "mic2": "mic2switch"}.get(CUTS, ""), True, not mic_cut, {"both": "one turntable at a time", "mic2": "put it at MIC 2"}.get(CUTS, ""), "missing-at-aux")
    # Only Deck 1 with DVS: whatever happens to MIC 2 is nobody's business.
    ask.settings(dvs_deck1="serato")
    look(ask, "Deck 1 alone, the switch at AUX", "", True, False)
    switch(ask, "MIC 2")
    look(ask, "Deck 1 alone, back at MIC 2", "auxcut" if aux_cut else "", not aux_cut, False, "AUX is cut off" if aux_cut else "")
    want = {"none": "cut=0 through=3", "both": "cut=3 through=0", "aux": "cut=1 through=2", "mic2": "cut=2 through=1"}[CUTS]
    have = open(kept).read().strip() if os.path.exists(kept) else "nothing"
    ask.check(have == want, "what the unit has learned for good: %r, wanted %r" % (have, want))
    ask.settings()
    ask.at(ask.heard() + 2.0)
    ask.check(banner(ask) == "" and said(ask) == "", "DVS off: nothing is said any more")
    ask.stop()
