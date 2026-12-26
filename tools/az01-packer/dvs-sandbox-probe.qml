import QtQuick 2.9
import Planck 1.0

// Real-Engine JC11 DVS sandbox probe (#333): loads a 440 Hz musical track onto
// the deck under test, arms DVS timecode capture via the trigger helper, logs its
// TrackPosition and decoded DVS state at 10 Hz across forward (+1.0x), +8%,
// reverse (-1.0x), stop (0.0x), and needle-drop (+30 s) phases, then quits cleanly.
Item {
    id: probe
    property int step: 0
    property double readyAt: Date.now() + 2000
    property double stepStarted: 0
    property double t0: 0
    property int polls: 0
    readonly property string ctrlUrl: "http://127.0.0.1:18999"

    function say(m) { console.warn("DVSSBX|" + m + "|") }
    function opt(p) { try { const prop = Planck.getProperty(p); return prop ? prop.translator : null } catch (e) { return null } }
    function tr(p) { const t = opt(p); if (!t) throw new Error("missing " + p); return t }
    function ping(path) {
        const x = new XMLHttpRequest()
        x.open("GET", ctrlUrl + path, true)
        x.send()
    }
    function dismiss() {
        for (const p of ["/Client/Quit", "/Client/ShowAbout", "/Client/AlertDialog/Dismiss"]) {
            const t = opt(p)
            if (t && p.indexOf("Dismiss") >= 0) t.state = true
        }
    }
    function deckPosMs() {
        const sr = opt("/Engine/Deck@DECK@/Track/SampleRate")
        const pos = opt("/Engine/Deck@DECK@/Track/TrackPosition")
        if (!sr || !pos || !(sr.value > 0)) return -1
        return pos.unnormalized / sr.value * 1000
    }
    function deckLenMs() {
        const sr = opt("/Engine/Deck@DECK@/Track/SampleRate")
        const len = opt("/Engine/Deck@DECK@/Track/TrackLength")
        if (!sr || !len || !(sr.value > 0)) return 0
        return len.unnormalized / sr.value * 1000
    }
    function loaded() {
        const l = opt("/Engine/Deck@DECK@/Track/SongLoaded")
        const len = deckLenMs()
        if (++probe.polls % 20 === 1) say("LOAD_POLL loaded=" + (l ? l.state : "absent") + " lenMs=" + Math.round(len))
        return !!l && l.state && len > 50000
    }
    function findDvsRoot(item) {
        let top = item
        while (top && top.parent) top = top.parent
        if (top && top.scDvsDeck@DECK@ !== undefined) return top
        if (top && top.children) {
            for (let i = 0; i < top.children.length; i++) {
                if (top.children[i] && top.children[i].scDvsDeck@DECK@ !== undefined) return top.children[i]
            }
        }
        return top
    }
    function logFrame() {
        const elapsed = Math.round(Date.now() - probe.t0)
        const posMs = deckPosMs()
        const tc = opt("/Engine/Deck@DECK@/ExternalScratchWheelTouch")
        const r = findDvsRoot(probe)
        const ds = (r && r.scDvsSnap && r.scDvsSnap[@DECK@]) ? r.scDvsSnap[@DECK@] : null
        say("F t=" + elapsed
            + " p=" + posMs.toFixed(1)
            + " tc=" + (tc && tc.state ? 1 : 0)
            + " lk=" + (ds && ds.locked ? 1 : 0)
            + " sp=" + (ds && typeof ds.pitch === "number" ? ds.pitch.toFixed(3) : "0")
            + " pf=" + (ds ? (ds.profile || "-") : "-")
            + " ns=" + (ds ? (ds.needleSeq || 0) : 0))
    }

    readonly property var steps: [
        [5000, function() { dismiss(); say("BOOTED") }],
        [500, function() {
            const p = opt("/Engine/Deck@DECK@/Play")
            if (p) p.state = false
            tr("/Client/Librarian/AddToDatabaseAndLoadToDeck@DECK@").url = "file:///data/music/dvs-track.wav"
            say("LOAD_REQUESTED")
        }],
        [500, function() { return loaded() }],
        [700, function() {
            const lenMs = deckLenMs()
            tr("/Engine/Deck@DECK@/Track/SetSongPosition").value = 5000.0 / lenMs
        }],
        [500, function() {
            const r = findDvsRoot(probe)
            say("READY pos=" + deckPosMs().toFixed(1) + " dvs1=" + (r ? r.scDvsDeck@DECK@ : "?"))
            return r && r.scDvsDeck@DECK@ && r.scDvsDeck@DECK@ !== "off"
        }],
        [0, function() {
            probe.t0 = Date.now()
            ping("/start")
            say("TRIGGERED at=" + probe.t0)
            frameTimer.start()
        }],
        [0, function() { return (Date.now() - probe.t0) >= 21500 }],
        [500, function() {
            frameTimer.stop()
            ping("/done")
            const p = opt("/Engine/Deck@DECK@/Play")
            if (p) p.state = false
            const tc = opt("/Engine/Deck@DECK@/ExternalScratchWheelTouch")
            if (tc) tc.state = false
            say("DONE posMs=" + deckPosMs().toFixed(1))
        }],
        [15000, function() {
            say("QUIT at=" + Date.now())
            Planck.quit(QuitReasons.AnalyticsChange, true)
        }],
        [0, function() { say("QUIT_STUCK") }]
    ]

    Timer {
        id: frameTimer
        interval: 100
        repeat: true
        running: false
        onTriggered: probe.logFrame()
    }

    Timer {
        interval: 100
        running: true
        repeat: true
        onTriggered: {
            const now = Date.now()
            if (now < probe.readyAt || probe.step >= probe.steps.length) return
            if (probe.stepStarted === 0) probe.stepStarted = now
            try {
                const done = probe.steps[probe.step][1]()
                if (done === false && now - probe.stepStarted < 180000) return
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
