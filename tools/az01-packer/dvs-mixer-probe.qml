import QtQuick 2.9
import Planck 1.0

// Real Engine of a PRIME 4 / PRIME 4+ (#333, #506), SBX_SWITCH=1 of dvs-sandbox.sh: Deck 1 plays without DVS while DVS is switched on for Deck 3 and
// Deck 4, two records start on CH3 and CH4, CUE of CH1 is pressed twice on the panel, and DVS goes off again. dvs-mixer-check.py looks at the sockets.
Item {
    id: probe
    property int step: 0
    property double readyAt: Date.now() + 2000
    property double stepStarted: 0

    function say(m) { console.warn("DVSSBX|MIX " + m + " at=" + Date.now() + "|") }
    function opt(p) { try { const prop = Planck.getProperty(p); return prop ? prop.translator : null } catch (e) { return null } }
    function tr(p) { const t = opt(p); if (!t) throw new Error("missing " + p); return t }
    function get(url) { const x = new XMLHttpRequest(); x.open("GET", url, true); x.send() }
    function helper(path) { get("http://127.0.0.1:18999" + path) }
    function panel(path) { get("http://127.0.0.1:8098" + path) }
    function loaded() {
        const l = opt("/Engine/Deck1/Track/SongLoaded"), len = opt("/Engine/Deck1/Track/TrackLength")
        return !!l && l.state && !!len && len.unnormalized > 0
    }
    function pfl() { return tr("/Engine/Mixer/Channel1/PFL").state ? 1 : 0 }
    readonly property var steps: [
        [6000, function() { say("booted") }],
        [500, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck1").url = "file:///data/music/dvs-track.wav" }],
        [1000, function() { return loaded() }],
        [6000, function() { tr("/Engine/Deck1/Play").state = true; say("playing pfl=" + pfl()) }],
        [5000, function() { say("dvs-on"); helper("/set?dvs_deck3=traktor&dvs_deck4=serato") }],
        [7000, function() { helper("/start"); say("records") }],
        [1500, function() { say("cue-1 pfl=" + pfl()); panel("/press?ch=0&note=13&ms=80") }],
        [1500, function() { say("cue-1-pressed pfl=" + pfl()); panel("/press?ch=0&note=13&ms=80") }],
        [1500, function() { say("cue-1-again pfl=" + pfl()) }],
        [5000, function() { say("dvs-off"); helper("/set?") }],
        [1500, function() { say("cue-2 pfl=" + pfl()); panel("/press?ch=0&note=13&ms=80") }],
        [1000, function() { say("cue-2-pressed pfl=" + pfl()); panel("/press?ch=0&note=13&ms=80") }],
        [1500, function() { say("end pfl=" + pfl() + " playing=" + (tr("/Engine/Deck1/PlayState").state ? 1 : 0)) }],
        [15000, function() { say("QUIT"); Planck.quit(QuitReasons.AnalyticsChange, true) }]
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
