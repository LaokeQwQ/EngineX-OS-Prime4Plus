import QtQuick 2.9
import Planck 1.0

Item {
    id: probe
    property int step: 0
    property double readyAt: Date.now() + 2000
    property double stepStarted: 0
    readonly property string ctrlUrl: "http://127.0.0.1:18999"

    function opt(p) { try { const prop = Planck.getProperty(p); return prop ? prop.translator : null } catch (e) { return null } }
    function tr(p) { const t = opt(p); if (!t) throw new Error("missing " + p); return t }
    function ping(path) { const x = new XMLHttpRequest(); x.open("GET", ctrlUrl + path, true); x.send() }
    function loaded() {
        const l = opt("/Engine/Deck1/Track/SongLoaded")
        const sr = opt("/Engine/Deck1/Track/SampleRate")
        const len = opt("/Engine/Deck1/Track/TrackLength")
        return !!l && l.state && !!sr && !!len && sr.value > 0 && len.unnormalized / sr.value * 1000 > 50000
    }
    readonly property var steps: [
        [5000, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck1").url = "file:///data/music/dvs-track.wav" }],
        [500, function() { return loaded() }],
        [500, function() { ping("/start") }],
        [26000, function() { Planck.quit(QuitReasons.AnalyticsChange, true) }]
    ]
    Timer {
        interval: 100; running: true; repeat: true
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
                console.warn("DVSSBX|MULTI_ERROR|" + e + "|")
                Planck.quit(QuitReasons.AnalyticsChange, true)
                running = false
            }
        }
    }
}
