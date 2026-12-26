import QtQuick 2.9
import Planck 1.0

// Real Engine of a PRIME 4 / PRIME 4+ (#333, #506), SBX_ZONE=1 of dvs-sandbox.sh: Deck 4 plays without DVS, Zone goes on, DVS goes on for Deck 1 (which needs
// CH3), Zone goes off and on again, and DVS goes off. dvs-zone-check.py looks at the sockets.
Item {
    id: probe
    property int step: 0
    property double readyAt: Date.now() + 2000
    property double stepStarted: 0

    function say(m) { console.warn("DVSSBX|ZONE " + m + " at=" + Date.now() + "|") }
    function opt(p) { try { const prop = Planck.getProperty(p); return prop ? prop.translator : null } catch (e) { return null } }
    function tr(p) { const t = opt(p); if (!t) throw new Error("missing " + p); return t }
    function helper(path) { const x = new XMLHttpRequest(); x.open("GET", "http://127.0.0.1:18999" + path, true); x.send() }
    property string got: ""
    function status(name, wanted) { // what the Web Console is given: asked until it says so (a minute, then the step fails)
        if (got === wanted) { say(name + " " + got); got = ""; return true }
        const x = new XMLHttpRequest()
        x.onreadystatechange = function() {
            if (x.readyState === XMLHttpRequest.DONE) got = x.responseText.indexOf("captureBound") < 0 ? "no status" : (/"ch3":"\w+"/.exec(x.responseText) || ["ch3 used"])[0]
        }
        x.open("GET", "http://127.0.0.1:18999/status", true); x.send()
        return false
    }
    function zone(on) { tr("/Engine/Mixer/Zone/Active").state = on }
    readonly property var steps: [
        [6000, function() { say("booted zone=" + (tr("/Engine/Mixer/Zone/Active").state ? 1 : 0)) }],
        [500, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck4").url = "file:///data/music/dvs-track.wav" }],
        [1000, function() { const l = opt("/Engine/Deck4/Track/SongLoaded"), len = opt("/Engine/Deck4/Track/TrackLength"); return !!l && l.state && !!len && len.unnormalized > 0 }],
        [5000, function() { tr("/Engine/Deck4/Play").state = true; say("playing") }],
        [3000, function() { zone(true); say("zone-on") }],
        [4000, function() { helper("/set?dvs_deck1=traktor"); say("dvs-on") }],
        [100, function() { return status("with-zone", "\"ch3\":\"zone\"") }],
        [6000, function() { zone(false); say("zone-off") }],
        [100, function() { return status("without-zone", "ch3 used") }],
        [4000, function() { zone(true); say("zone-again") }],
        [3000, function() { helper("/set?"); say("dvs-off") }],
        [3000, function() { zone(false); say("end playing=" + (tr("/Engine/Deck4/PlayState").state ? 1 : 0)) }],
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
