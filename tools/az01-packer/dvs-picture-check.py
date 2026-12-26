"""Does the scrolling waveform move as evenly with a record on the deck as when the deck plays by itself (#506, #333: "stutters or freezes briefly now and then while
the record drives the deck; the sound never does")? In the real Engine.

    SBX_ASK=tools/az01-packer/dvs-picture-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a      PICTURE_S=60, PICTURE_DECKS=2

Read each time Engine has drawn a picture: where the waveform of each deck stands. And a hundred times a second in between, as a stand-in unit draws slower than a
real one: how far the waveform is from an even line, how long it stood still, and at which second it waited or jumped.
Engine's memory clean-ups, which stop every waveform, are written down with their times; how often they come on a unit is dvs-freeze-check.py. Two records: CH3 for Deck 1, CH4 for Deck 2.
"""
import os
import time

import numpy as np
from dvs_ask import turning

SECONDS = float(os.environ.get("PICTURE_S", "60"))
WATCH = r"""(function () {
    const t = Qt.createQmlObject('import QtQuick; import QtQuick.Window; Item { id: i; property var w: Window.window; property bool live: true; property var pics: []; property var steps: []; property int asked: 0; property Timer c: Timer { interval: 10; repeat: true; running: i.live } }', probe)
    probe.fz = t; probe.quiet = true
    const wave = DECKS.map(d => PlanckGUI.waveformPositionItem(d)), rate = DECKS.map(d => tr("/Engine/Deck" + d + "/Track/SampleRate"))
    const look = () => [Date.now()].concat(wave.map((w, k) => Math.round(w.currentPosition / rate[k].value * 1e5) / 100))
    const pics = [], steps = [], gone = [], page = pack()
    t.asked = 0
    const c = Qt.createQmlObject('import QtQml; Component { QtObject { property var cb; Component.onDestruction: if (cb) cb() } }', t)
    function canary() { const o = c.createObject(null); o.cb = function () { if (t.live) { gone.push(Date.now()); canary() } } } // thrown away: gone at the next clean-up
    canary()
    page.scDvsSnapChanged.connect(function () { if (t.live) t.asked++ })
    t.w.frameSwapped.connect(function () { if (t.live) pics.push(look()) })
    t.c.triggered.connect(function () { steps.push(look()) })
    probe.taken = function () { t.live = false; probe.quiet = false; return [pics, steps, gone, t.asked] }
    return true })()"""


def even(rows, k):
    """[pictures a second that show another place, longest time without one (ms), distance from an even line: usual and largest (ms of the track)]"""
    t, x = rows[:, 0], rows[:, k]
    moved = np.flatnonzero(np.abs(np.diff(x)) > 0.5) + 1
    gaps = np.diff(np.concatenate([[t[0]], t[moved], [t[-1]]]))
    off = []
    for a in np.arange(t[0], t[-1] - 2000, 1000):  # against the two seconds around it: a record's speed breathes
        w = (t >= a) & (t < a + 2000)
        if w.sum() > 8:
            off.append(x[w] - np.polyval(np.polyfit(t[w] - a, x[w], 1), t[w] - a))
    off = np.abs(np.concatenate(off)) if off else np.array([np.nan])
    return len(moved) / (t[-1] - t[0]) * 1000, gaps.max(), float(np.sqrt(np.mean(off ** 2))), float(off.max())


def steps_of(rows, k):
    """When the waveform stood, or jumped: [(seconds, ms of the track that it is ahead of its own speed)] where one reading is more than 12 ms away from it."""
    t, x = rows[:, 0], rows[:, k]
    speed = np.polyfit(t - t[0], x, 1)[0]
    out, at = [], 0
    for i in range(1, len(t)):
        if x[i] != x[at] or t[i] - t[at] > 60:
            ahead = (x[i] - x[at]) - speed * (t[i] - t[at])
            if abs(ahead) > 12 and t[i] - t[at] < 400:
                if out and t[i] - t[0] - out[-1][0] * 1000 < 150:
                    out[-1][1] += ahead
                else:
                    out.append([(t[i] - t[0]) / 1000, ahead])
            at = i
    return [(round(a, 2), round(b)) for a, b in out if abs(b) > 12]


def run(ask):
    decks = [1, 2] if os.environ.get("PICTURE_DECKS") == "2" else [ask.deck]
    for d in decks:
        ask.song(d, 120 + 3 * d, 240)
    out = {}
    for name in ("plays by itself", "follows a record"):
        ask.calm(SECONDS)
        if name == "plays by itself":
            ask.settings()
            for d in decks:
                ask.seek(d, 5); ask.js('tr("/Engine/Deck%d/Play").state = true' % d)
        else:
            for d in decks:
                ask.js('tr("/Engine/Deck%d/Play").state = false' % d); time.sleep(0.3); ask.seek(d, 5)
            ask.settings(**{"dvs_deck%d" % d: "auto" for d in decks})
            if len(decks) > 1:
                ask.record("traktor_a", [(100.0, turning(0.99, SECONDS + 12))], "/tmp/dvs-pair3.wav")
            ask.record("serato_2a", [(100.0, turning(1.02, SECONDS + 12))]); ask.start(); ask.at(4.0)
        time.sleep(2.0)
        ask.js(WATCH.replace("DECKS", str(decks))); time.sleep(SECONDS)
        pics, steps, gone, asked = ask.js("probe.taken()", 60)
        pics, steps, took = np.array(pics, float), np.array(steps, float), (pics[-1][0] - pics[0][0]) / 1000
        when = [(g - pics[0, 0]) / 1000 for g in gone]
        rate, every = asked / took, took / len(gone) if gone else None
        ask.say("%s: %.0f answers of the decoder a second; %d memory clean-ups in %.0f s, at second %s%s" % (name, rate, len(gone), took, ", ".join("%.1f" % w for w in when) or "none",
                "; one every %.0f s, every %.0f answers: with sixty a second every %.0f s" % (every, every * rate, every * rate / 60) if gone and rate > 1 else ""))
        out["gone", name] = len(gone) / took * 60
        for k, d in enumerate(decks, 1):
            p, s = even(pics, k), even(steps, k)
            out[name, d] = p, s
            ask.say("Deck %d %-17s %4.1f pictures a second, longest gap %4.0f ms, off an even line %4.1f ms (most %4.0f) | read 100 times a second: longest stand %4.0f ms, off the line %4.1f ms (most %4.0f)" % ((d, name) + p + (s[1], s[2], s[3])))
            jumps = steps_of(steps, k)
            ask.say("   the waveform waits (-) or jumps (+), ms of the track at second: %s%s" % (", ".join("%+d at %.1f" % (b, a) for a, b in jumps[:40]) or "never", " ... %d in all" % len(jumps) if len(jumps) > 40 else ""))
            gone = np.diff(pics[:, 0])
            ask.say("   pictures more than %d ms apart, at second: %s" % (2.5 * np.median(gone), ", ".join("%.1f (%d ms)" % ((pics[i, 0] - pics[0, 0]) / 1000, gone[i]) for i in np.flatnonzero(gone > 2.5 * np.median(gone))[:30]) or "never"))
        ask.check(name == "plays by itself" or all(ask.state(d)["held"] for d in decks), "%s: %s" % (name, "the records hold their decks" if name != "plays by itself" else "measured"))
    ask.stop()
    for d in decks:
        own, rec = out["plays by itself", d], out["follows a record", d]
        ask.check(rec[0][0] > own[0][0] * 0.85, "Deck %d: as many pictures with a record (%.1f) as without (%.1f)" % (d, rec[0][0], own[0][0]))
        ask.check(rec[0][1] < max(own[0][1] * 1.6, 400), "Deck %d: no longer gap between two pictures (%.0f ms) than without a record (%.0f)" % (d, rec[0][1], own[0][1]))
        ask.check(rec[1][2] < own[1][2] + 6, "Deck %d: the waveform runs as evenly (%.1f ms off the line, %.1f without a record)" % (d, rec[1][2], own[1][2]))
    ask.check(out["gone", "follows a record"] < out["gone", "plays by itself"] + 1.5, "the waveforms stand still for a memory clean-up %.1f times a minute with a record, %.1f without" % (out["gone", "follows a record"], out["gone", "plays by itself"]))
