"""How often do all waveforms stand still while a deck follows a record (#506, #333: "every few seconds, the sound stays clean")? In the real Engine.

    SBX_ASK=tools/az01-packer/dvs-freeze-check.py tools/az01-packer/dvs-sandbox.sh <dir> serato_2a      FREEZE_S=90

Engine's interface clears its memory in one go on the thread that moves the pictures on, and every waveform stands still meanwhile (100 to 180 ms on a unit). How
often it does that follows from how much is thrown away, and with 5.4.0.5 the page threw away an answer of the decoder for every picture. A unit draws sixty
pictures a second, this one eight, and a page's timers run with the pictures. So while it is counted nothing is drawn, and the page gets its turn from here, sixty
times a second as on a unit. First the deck plays by itself, then a record drives it, each for FREEZE_S seconds.
"""
import os
import time

from dvs_ask import turning

SECONDS = float(os.environ.get("FREEZE_S", "90"))
WATCH = r"""(function () {
    const t = Qt.createQmlObject('import QtQml; Timer { interval: 10; repeat: true; running: true; property real last: 0; property int asked: 0; property int turns: 0; property bool gone: false; property bool live: true; property var gcs: []; property var stood: []; property var hidden: [] }', probe);
    probe.fz = t; probe.quiet = true
    const page = pack(), from = Date.now(), hidden = []
    for (const c of Array.from(roof().children)) if (c.visible) { c.visible = false; hidden.push(c) }
    t.hidden = hidden
    const w = new XMLHttpRequest() // one for good
    function turn() { w.open("GET", ctrl + "/turn"); w.send() }
    w.onreadystatechange = function () { if (w.readyState !== 4 || !t.live) return; t.turns++; if (page.scDvsAnyActive && !page.scDvsReq) page.scDvsPollStatus(); Qt.callLater(turn) } // not from in here: Qt would never answer it
    turn()
    page.scDvsSnapChanged.connect(function () { if (t.live) t.asked++ })
    const c = Qt.createQmlObject('import QtQml; Component { QtObject { property var cb; Component.onDestruction: if (cb) cb() } }', t);
    function canary() { const o = c.createObject(null); o.cb = function () { if (!t.live) return; t.gone = true; canary() } } // thrown away: gone at the next clean-up
    t.triggered.connect(function () {
        const n = Date.now(), wait = t.last ? n - t.last : 0
        t.last = n
        if (t.gone) { t.gone = false; t.gcs = t.gcs.concat([[(n - from) / 1000, wait]]) } else if (wait > 300) t.stood = t.stood.concat([[(n - from) / 1000, wait]])
    })
    canary(); return true })()"""
READ = "(function () { const t = probe.fz, v = {gcs: t.gcs, stood: t.stood, asked: t.asked, turns: t.turns}; t.live = false; t.stop(); probe.quiet = false; for (const c of t.hidden) c.visible = true; return v })()"


def times(v):
    return ", ".join("%.1f (%d ms)" % (a, b) for a, b in v) or "never"


def run(ask):
    d = ask.deck
    ask.song(d, 120, 240)
    rate = {}
    for name in ("plays by itself", "follows a record"):
        ask.calm(SECONDS)
        if name == "plays by itself":
            ask.settings()
            ask.js('tr("/Engine/Deck%d/Play").state = true' % d)
        else:
            ask.js('tr("/Engine/Deck%d/Play").state = false' % d); time.sleep(0.5); ask.seek(d, 0)
            ask.settings(**{"dvs_deck%d" % d: "serato"})
            ask.record("serato_2a", [(100.0, turning(1.02, SECONDS + 15))]); ask.start(); ask.at(3.0)
        time.sleep(3)
        ask.js(WATCH); a, busy = time.time(), ask.engine()[2]; time.sleep(SECONDS); busy = ask.engine()[2] - busy; v = ask.js(READ); took = time.time() - a
        rate[name] = len(v["gcs"]) / took * 60
        ask.say("%s: %.0f turns and %.1f answers of the decoder a second; %d memory clean-ups in %.0f s%s, at second %s; other pauses over 300 ms at second %s; the interface thread works %.0f %% of the time" % (
            name, v["turns"] / took, v["asked"] / took, len(v["gcs"]), took, ", one every %.0f s" % (took / len(v["gcs"])) if v["gcs"] else "", times(v["gcs"]), times(v["stood"]), busy / took * 100))
        ask.check(v["turns"] / took > 40, "%s: the page has its turn as often as on a unit" % name)
        ask.check(name == "plays by itself" or ask.state(d)["held"], "%s: %s" % (name, "to the end" if name != "plays by itself" else "measured"))
    ask.stop()
    ask.check(v["asked"] / took < 10, "a record that plays is no news: %.1f answers a second" % (v["asked"] / took))
    ask.check(rate["follows a record"] <= rate["plays by itself"] + 1.0, "the waveforms stand still %.1f times a minute with a record, %.1f times without" % (rate["follows a record"], rate["plays by itself"]))
