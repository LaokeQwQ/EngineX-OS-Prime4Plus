// Sandbox only (fx-led-sandbox.sh), never shipped: swapped in for the pack's QmlWarnings.qml. On the SC LIVE 4 it
// loads a track on deck 1, sets hot cues 1-4 with real pad presses through controller-seq-fixture.c (pads 5-8 stay
// empty), holds pad 1, then steps Pad LED Brightness through every setting in Hot Cue and in a second pad mode.
// Each step is a MARK in the fixture's trace, so the trace shows the exact pad velocities at every level.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property int padCh: 4        // JP21 deck Left: MIDI channel 4, pads notes 15-22
    readonly property int firstPad: 15
    property var steps: []
    property int at: 0

    function tr(path) { const p = Planck.getProperty(path); return p ? p.translator : null }
    function log(s) { console.warn("PADLED " + s) }
    function http(path, sync) {
        const x = new XMLHttpRequest()
        x.open("GET", "http://127.0.0.1:8098" + path, !sync)
        x.send()
        return sync ? String(x.responseText || "") : ""
    }
    function add(label, wait, fn) { steps.push([label, wait, fn]) }
    function skipWaits() { while (at < steps.length && steps[at][0] === "wait-loaded") at++ }
    function closeStartupViews() {
        const views = PlanckGUI.views
        if (views.outOfBoxUpdateScreenShowing) views.outOfBoxUpdateScreenShowing = false
        if (views.onBoardingController) views.onBoardingController.close()
        if (views.sourceScreenView) views.sourceScreenView.close()
        const wifi = tr("/GUI/ShowWifiView")
        if (wifi) wifi.state = false
    }
    function levels(tag) {
        for (const b of [100, 80, 60, 50, 40, 20])
            add(tag + "-b" + b, 2000, function () { root.scLedBrightness = b })
        add(tag + "-b100-again", 2000, function () { root.scLedBrightness = 100 })
    }
    function build() {
        add("setup", 1500, function () { closeStartupViews(); root.scUiLoaded = true; root.scLedBrightness = 100 })
        add("load", 1000, function () { const p = tr("/Client/Librarian/AddToDatabaseAndLoadToDeck1"); if (p) p.url = "file:///data/music/fxled-a.wav" })
        for (let i = 0; i < 60; i++)
            add("wait-loaded", 500, function () { const l = tr("/Engine/Deck1/Track/SongLoaded"); if (l && l.state) probe.skipWaits() })
        levels("empty-hotcue")
        for (let i = 0; i < 4; i++) {
            add("seek" + i, 400, function () { const p = tr("/Engine/Deck1/Track/SetSongPosition") || tr("/Engine/Deck1/Track/PlayPosition"); if (p) p.value = 0.1 + i * 0.2 })
            add("set-cue" + (i + 1), 800, function () { http("/press?ch=" + probe.padCh + "&note=" + (probe.firstPad + i) + "&ms=80", false) })
        }
        levels("hotcue")
        add("hold-pad1", 1500, function () { http("/note?ch=" + probe.padCh + "&note=" + probe.firstPad + "&vel=127", true) })
        levels("held")
        add("release-pad1", 1500, function () { http("/note?ch=" + probe.padCh + "&note=" + probe.firstPad + "&vel=0", true) })
        for (const mode of [12, 13, 14]) {
            add("mode-note" + mode, 2000, function () { http("/press?ch=" + probe.padCh + "&note=" + mode + "&ms=80", false) })
            levels("mode" + mode)
        }
        add("done", 500, function () {})
    }
    Timer {
        id: stepper
        interval: 100
        onTriggered: {
            if (probe.at >= probe.steps.length) { probe.log("DONE|PASS|@BOARD@-@ARM@|"); return }
            const s = probe.steps[probe.at++]
            probe.http("/mark?l=" + s[0], true)
            s[2]()
            interval = s[1]
            start()
        }
    }
    Timer {
        interval: 1000; repeat: true; running: true
        property int tries: 0
        onTriggered: {
            const out = Number(probe.http("/count", true)) || 0
            if (++tries > 120) { probe.log("ERROR|panel never initialised|"); stop(); return }
            if (out < 50 || typeof PlanckGUI === "undefined" || !PlanckGUI.views) return
            stop()
            probe.log("READY|@BOARD@|panel messages=" + out + "|rgbPadOffColor=" + (Config.device ? Config.device.rgbPadOffColor : "?") + "|")
            probe.build()
            stepper.interval = 8000
            stepper.start()
        }
    }
}
