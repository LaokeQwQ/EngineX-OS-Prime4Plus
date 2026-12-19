// Sandbox only (jog-scratch-sandbox.sh with JOG_PROBE and JOG_CTLSEQ_SRC, board NH08), never shipped: swapped in for the pack's QmlWarnings.qml.
// MIXSTREAM PRO channel level meters. The two meter columns are the panel's LEDs, driven by the stock VUMeter module
// of NH08_Controller_Assignments.qml (CC 32 = channel "1", CC 33 = channel "2", MIDI channel 16, status 0xBF) from
// /Engine/Mixer/Channel<N>/Meter/{Volume,Peak}, or from the master output in VU Meter Mode "Main". The probe plays
// deck 1 and deck 2 in phases (both, 1 alone, 2 alone, none), sets the faders through the panel's own CCs (so the
// stock MixerChannelCore runs as on a deck), marks each phase in the fixture's trace and logs Engine's own meter
// values every 100 ms as "MSPM S|<phase>|...". The trace's CC 32/33 against those values is the verdict.
import QtQuick 2.12
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property string board: "@BOARD@"
    readonly property string arm: "@ARM@"
    property var steps: []
    property int at: 0
    property real stepAt: 0
    property string phase: "boot"
    property real t0: Date.now()

    function tr(path) { const p = Planck.getProperty(path); return p ? p.translator : null }
    function log(s) { console.warn("MSPM " + s) }
    function http(path) {
        const x = new XMLHttpRequest()
        x.open("GET", "http://127.0.0.1:8098" + path, false)
        x.send()
        return String(x.responseText || "")
    }
    function mark(label) { phase = label; http("/mark?l=" + label); log("PHASE|" + label + "|t=" + (Date.now() - t0) + "|") }
    function cc(ch, num, val) { http("/cc?ch=" + ch + "&cc=" + num + "&val=" + val) }
    function db(path, field) { const t = tr(path); return t ? Math.round(t[field] * 10) / 10 : "-" }
    function sample() {
        const m = tr("/Client/Preferences/VUMeterMode"), p1 = tr("/Engine/Mixer/Channel1/PFL"), p2 = tr("/Engine/Mixer/Channel2/PFL")
        const s1 = tr("/Engine/Deck1/PlayState"), s2 = tr("/Engine/Deck2/PlayState")
        log("S|" + phase + "|t=" + (Date.now() - t0)
            + "|c1=" + db("/Engine/Mixer/Channel1/Meter/Volume", "unnormalized") + "|c2=" + db("/Engine/Mixer/Channel2/Meter/Volume", "unnormalized")
            + "|c1pk=" + db("/Engine/Mixer/Channel1/Meter/Peak", "unnormalized") + "|c2pk=" + db("/Engine/Mixer/Channel2/Meter/Peak", "unnormalized")
            + "|oL=" + db("/Engine/Mixer/Output/Meter/Volume", "leftUnnormalized") + "|oR=" + db("/Engine/Mixer/Output/Meter/Volume", "rightUnnormalized")
            + "|mode=" + (m ? m.string : "-") + "|pfl=" + (p1 && p1.state ? 1 : 0) + (p2 && p2.state ? 1 : 0)
            + "|play=" + (s1 && s1.state ? 1 : 0) + (s2 && s2.state ? 1 : 0) + "|")
    }
    function play(d, on) { const t = tr("/Engine/Deck" + d + "/Play"); if (t) t.state = on }
    function setMode(v) {
        const m = tr("/Client/Preferences/VUMeterMode")
        if (!m) { log("MODE|no /Client/Preferences/VUMeterMode|"); return }
        if (v !== "") m.string = v
        log("MODE|" + m.string + "|entries=" + JSON.stringify(m.entries || []) + "|")
    }
    // The phases of one VU Meter Mode: both decks, deck 1 alone, deck 2 alone, none (4 s each).
    function phases(mode) {
        return [
            [4000, function() { setMode(mode); mark(mode + "-both"); play(1, true); play(2, true) }],
            [4000, function() { mark(mode + "-deck1"); play(2, false) }],
            [4000, function() { mark(mode + "-deck2"); play(1, false); play(2, true) }],
            [4000, function() { mark(mode + "-none"); play(2, false) }],
            [2500, function() {}]
        ]
    }

    Component.onCompleted: {
        steps = [].concat([
            [6000, function() {
                const c = Planck.getProperty("/GUI/CloseDialogs"); if (c && c.translator) c.translator.state = true
                log("BOOT|product=" + Config.device.name + "|hasVUMeterCombo=" + Config.device.hasVUMeterCombo + "|")
                setMode("")
            }],
            [500, function() {
                for (let d = 1; d <= 2; d++) play(d, false)
                tr("/Client/Librarian/AddToDatabaseAndLoadToDeck1").url = "file:///data/music/jog-1.wav"
            }],
            [3000, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck2").url = "file:///data/music/jog-2.wav" }],
            [3000, function() {
                const l1 = tr("/Engine/Deck1/Track/SongLoaded"), l2 = tr("/Engine/Deck2/Track/SongLoaded")
                log("LOADED|" + (l1 && l1.state ? 1 : 0) + (l2 && l2.state ? 1 : 0) + "|")
                // The panel's own controls (stock NH08 assignment): mixer channel MIDI channels 0 and 1, fader CC 14,
                // trim CC 3 (centre), EQ CC 4/6/8 (centre), Sweep FX knob CC 11 (centre); global channel 15:
                // crossfader CC 14 (centre), master CC 15 (top).
                for (const ch of [0, 1]) { cc(ch, 3, 64); cc(ch, 4, 64); cc(ch, 6, 64); cc(ch, 8, 64); cc(ch, 11, 64) }
                cc(0, 14, 127); cc(1, 14, 90)
                cc(15, 14, 64); cc(15, 15, 127)
            }],
            [1500, function() { mark("ready") }]
        ], phases("Channel"), phases("Main"), [
            [1500, function() { setMode("Channel"); mark("end"); console.warn("MSPM DONE|" + probe.board + "-" + probe.arm + "|") }],
            [1000, function() { Planck.quit(QuitReasons.AnalyticsChange, true) }]
        ])
    }
    Timer { interval: 100; running: true; repeat: true; onTriggered: if (probe.at > 2) probe.sample() }
    Timer {
        interval: 50; running: true; repeat: true
        onTriggered: {
            const now = Date.now()
            if (probe.at >= probe.steps.length || now < probe.stepAt) return
            try { probe.steps[probe.at][1]() } catch (e) { console.warn("MSPM ERROR|" + probe.at + "|" + e + "|") }
            probe.stepAt = now + probe.steps[probe.at][0]
            probe.at++
        }
    }
}
