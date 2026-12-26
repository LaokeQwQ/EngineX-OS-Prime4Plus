import QtQuick 2.9
import Planck 1.0

// Real-Engine DVS "feel" probe (#333, #506): loads the position-coded track on Deck @DECK@, starts the recorded turntable
// session and leaves the deck alone while the fixture records what it plays. dvs-feel.py does the measuring.
Item {
    id: probe
    property int step: 0
    property double readyAt: Date.now() + 2000
    property double stepStarted: 0
    property double t0: 0
    readonly property string deck: "/Engine/Deck@DECK@"
    readonly property string ctrlUrl: "http://127.0.0.1:18999"

    function say(m) { console.warn("DVSSBX|" + m + "|") }
    function opt(p) { try { const prop = Planck.getProperty(p); return prop ? prop.translator : null } catch (e) { return null } }
    function tr(p) { const t = opt(p); if (!t) throw new Error("missing " + p); return t }
    function ping(path) { const x = new XMLHttpRequest(); x.open("GET", ctrlUrl + path, true); x.send() }
    function ms(p) {
        const sr = opt(deck + "/Track/SampleRate"), v = opt(deck + "/Track/" + p)
        return sr && v && sr.value > 0 ? v.unnormalized / sr.value * 1000 : -1
    }
    function pack() {
        let top = probe
        while (top && top.parent) top = top.parent
        if (top && top.scDvsDeck1 !== undefined) return top
        for (let i = 0; top && i < top.children.length; i++) if (top.children[i].scDvsDeck1 !== undefined) return top.children[i]
        return null
    }
    readonly property var steps: [
        [5000, function() {
            const d = opt("/Client/AlertDialog/Dismiss")
            if (d) d.state = true
            say("BOOTED")
        }],
        [500, function() {
            tr("/Client/Librarian/AddToDatabaseAndLoadToDeck@DECK@").url = "file:///data/music/dvs-track.wav"
            const v = opt("/Engine/Mixer/Channel@DECK@/Volume")
            if (v && v.value !== undefined) v.value = 1
        }],
        [500, function() { const l = opt(deck + "/Track/SongLoaded"); return !!l && l.state && ms("TrackLength") > 50000 }],
        [700, function() { tr(deck + "/Track/SetSongPosition").value = 5000.0 / ms("TrackLength") }],
        [500, function() { const r = pack(); return !!r && r["scDvsDeck@DECK@"] !== "off" }],
        [0, function() {
            probe.t0 = Date.now()
            ping("/start")
            say("TRIGGERED pos=" + ms("TrackPosition").toFixed(1))
            log.start()
        }],
        [0, function() { return Date.now() - probe.t0 >= 32500 }],
        [15000, function() { log.stop(); say("DONE pos=" + ms("TrackPosition").toFixed(1)); Planck.quit(QuitReasons.AnalyticsChange, true) }]
    ]
    Timer {
        id: log
        interval: 500; repeat: true
        onTriggered: {
            const r = pack(), ds = r && r.scDvsSnap ? r.scDvsSnap[@DECK@] : null, tc = opt(deck + "/ExternalScratchWheelTouch")
            say("F t=" + (Date.now() - probe.t0) + " p=" + ms("TrackPosition").toFixed(1) + " tc=" + (tc && tc.state ? 1 : 0)
                + " lk=" + (ds && ds.locked ? 1 : 0) + " sp=" + (ds ? ds.pitch : 0) + " pf=" + (ds ? ds.profile || "-" : "-")
                + " pair=" + (ds ? ds.pair : 0) + " drive=" + (ds && ds.drive ? 1 : 0) + " ns=" + (ds ? ds.needleSeq || 0 : 0))
        }
    }
    Timer {
        interval: 100; running: true; repeat: true
        onTriggered: {
            const now = Date.now()
            if (now < probe.readyAt || probe.step >= probe.steps.length) return
            if (probe.stepStarted === 0) probe.stepStarted = now
            try {
                const done = probe.steps[probe.step][1]()
                if (done === false && now - probe.stepStarted < 60000) return
                if (done === false) throw new Error("step " + probe.step + " timed out")
                probe.readyAt = now + probe.steps[probe.step][0]
                probe.stepStarted = 0
                probe.step++
            } catch (e) {
                say("ERROR step=" + probe.step + " msg=" + e)
                Planck.quit(QuitReasons.AnalyticsChange, true)
                running = false
            }
        }
    }
}
