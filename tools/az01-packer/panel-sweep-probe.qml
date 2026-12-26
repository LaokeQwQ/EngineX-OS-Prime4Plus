// Sandbox only (panel-sweep.sh), never shipped: swapped in for the pack's QmlWarnings.qml. With a track on decks 1 and 2 it presses
// and releases every note and moves every controller of the panel's MIDI channels through controller-seq-fixture.c, so the board's
// own controller file handles each as on a deck; then all of it again with Shift held. Dialogs and side views are closed on the way.
// "SWEEP DONE|strip mode changes=<n>|" ends the run: on an all-in-one Shift + PFL changes that mode, so n > 0 shows Shift was held.
import QtQuick 2.12
import Planck 1.0

Item {
    id: probe
    visible: false
    // The Shift button of each board's controller file: its note and MIDI channels.
    readonly property var shift: ({
        JC11: [28, [4, 5]], JC11S: [28, [4, 5]], JP21: [28, [4, 5]], JC16: [28, [2, 3]], NH08: [28, [2, 3]], NH08S: [28, [2, 3]], NH10: [28, [2, 3]],
        JP20: [28, [2, 3]], JP11: [8, [4, 15]], JP11S: [8, [4, 15]], JP07: [26, [0]], JP08: [26, [0]], JP13: [26, [0]], JP14: [26, [0]],
        JP24: [93, [4, 5]], RMZ2: [93, [4, 5]]
    })["@BOARD@"]
    property int stripModes: 0
    Connections { target: probe.tr("/Engine/Mixer/Channel1/ChannelStrip/Mode"); ignoreUnknownSignals: true; function onStateChanged() { probe.stripModes++ } }
    property var events: []
    property int at: 0
    property int phase: 0
    property real next: 0
    property int batch: 6
    function tr(path) { const p = Planck.getProperty(path); return p ? p.translator : null }
    function http(path) {
        const x = new XMLHttpRequest()
        x.open("GET", "http://127.0.0.1:8098" + path, false)
        x.send()
    }
    function closeViews() {
        try {
            const v = PlanckGUI.views
            if (v.outOfBoxUpdateScreenShowing) v.outOfBoxUpdateScreenShowing = false
            if (v.onBoardingController) v.onBoardingController.close()
            if (v.sourceScreenView) v.sourceScreenView.close()
        } catch (e) {}
        const w = tr("/GUI/ShowWifiView"); if (w) w.state = false
        const c = tr("/GUI/CloseDialogs"); if (c) c.state = true
        try { root.scUiLoaded = true } catch (e) {}
    }
    function load(d, f) { const p = tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d); if (p) p.url = "file:///data/music/" + f + ".wav" }
    // MIDI channels: 4 and 5 the decks, 0-3 the mixer, 15 the rest; 6 and 7 are nobody's.
    function build(held) {
        const e = held ? shift[1].map(function (ch) { return "/note?ch=" + ch + "&note=" + shift[0] + "&vel=127" }) : []
        for (const ch of [4, 5, 0, 1, 2, 3, 15, 6, 7]) {
            for (let n = 0; n < 128; n++) { if (n === shift[0] && shift[1].indexOf(ch) >= 0) continue; e.push("/note?ch=" + ch + "&note=" + n + "&vel=127"); e.push("/note?ch=" + ch + "&note=" + n + "&vel=0") }
            for (let c = 0; c < 128; c++) for (const v of [0, 1, 64, 127, 64]) e.push("/cc?ch=" + ch + "&cc=" + c + "&val=" + v)
        }
        return e
    }
    Component.onCompleted: next = Date.now() + 9000
    Timer {
        interval: 20; running: true; repeat: true
        onTriggered: {
            const now = Date.now()
            if (now < probe.next) return
            if (probe.phase === 0) { probe.closeViews(); probe.next = now + 1500; probe.phase = 1; return }
            if (probe.phase === 1) { probe.load(1, "fxled-a"); probe.next = now + 3000; probe.phase = 2; return }
            if (probe.phase === 2) { probe.load(2, "fxled-b"); probe.next = now + 3000; probe.phase = 3; probe.events = probe.build(false).concat(probe.build(true)); console.warn("SWEEP START|" + probe.events.length + "|loaded=" + (probe.tr("/Engine/Deck1/Track/SongLoaded") || {}).state + "|"); return }
            for (let i = 0; i < probe.batch && probe.at < probe.events.length; i++) probe.http(probe.events[probe.at++])
            if (probe.at % 1536 < probe.batch) { probe.closeViews(); console.warn("SWEEP AT|" + probe.at + "|" + (probe.events[probe.at - 1] || "") + "|") }
            if (probe.at >= probe.events.length) { console.warn("SWEEP DONE|strip mode changes=" + probe.stripModes + "|"); probe.next = now + 1e9 }
        }
    }
}
