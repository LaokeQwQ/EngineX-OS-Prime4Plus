import QtQuick 2.9
import Planck 1.0

// Real Engine of a PRIME 4 / PRIME 4+ (#333, #506), SBX_KEEP=1 of dvs-sandbox.sh: Deck 4 plays from the record on CH4. DVS goes on for Deck 3, whose record
// turns on CH3, and off again. dvs-keep-check.py listens to Deck 4 at the master socket.
Item {
    id: probe
    property int step: 0
    property double readyAt: Date.now() + 2000
    property double stepStarted: 0

    function say(m) { console.warn("DVSSBX|KEEP " + m + " at=" + Date.now() + "|") }
    function opt(p) { try { const prop = Planck.getProperty(p); return prop ? prop.translator : null } catch (e) { return null } }
    function tr(p) { const t = opt(p); if (!t) throw new Error("missing " + p); return t }
    function helper(path) { const x = new XMLHttpRequest(); x.open("GET", "http://127.0.0.1:18999" + path, true); x.send() }
    function position() { // seconds
        const sr = opt("/Engine/Deck4/Track/SampleRate"), pos = opt("/Engine/Deck4/Track/TrackPosition")
        return sr && pos && sr.value > 0 ? pos.unnormalized / sr.value : -1
    }
    readonly property var steps: [
        [6000, function() { say("booted") }],
        [500, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck4").url = "file:///data/music/dvs-track.wav" }],
        [1500, function() { const l = opt("/Engine/Deck4/Track/SongLoaded"), len = opt("/Engine/Deck4/Track/TrackLength"); return !!l && l.state && !!len && len.unnormalized > 0 }],
        [6000, function() { helper("/start"); say("records") }],
        [6000, function() { say("dvs-on pos=" + position().toFixed(2)); helper("/set?dvs_deck3=traktor&dvs_deck4=serato") }],
        [6000, function() { say("dvs-off pos=" + position().toFixed(2)); helper("/set?dvs_deck4=serato") }],
        [15000, function() { say("QUIT pos=" + position().toFixed(2)); Planck.quit(QuitReasons.AnalyticsChange, true) }]
    ]
    Timer {
        interval: 50; running: true; repeat: true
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
                say("ERROR step=" + probe.step + " " + e)
                Planck.quit(QuitReasons.AnalyticsChange, true)
                running = false
            }
        }
    }
}
