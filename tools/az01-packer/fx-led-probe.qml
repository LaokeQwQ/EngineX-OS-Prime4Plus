// Sandbox only (fx-led-sandbox.sh), never shipped: swapped in for the pack's QmlWarnings.qml, which EmbeddedMain
// always creates. It plays an FX session on the board's own controls through controller-seq-fixture.c (panel
// presses reach Engine's real MIDI input) and loads tracks the stock way, so the stock FX assignment and the pack's
// FX Off on Track Load run exactly as on a deck. Each step is marked in the fixture's trace; the Engine log gets
// short "FXLED STATE|<step>|..." records with the FX state of every channel the board's FX button switches.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property string board: "@BOARD@"
    // The FX section of each board's stock <board>_Controller_Assignments.qml: the one FX button and how a channel is
    // picked (JP20/JP21: a switch, note 40 with one velocity per position; JP11: one toggle button per channel).
    readonly property var cfg: ({
        JP21: { fxCh: 15, fxNote: 26, names: ["Channel3", "Channel1", "Channel2", "Channel4", "Main"], assign: "switch", assignNote: 40, velocities: [0, 1, 2, 3, 127] },
        JP20: { fxCh: 15, fxNote: 26, names: ["Channel1", "Channel2", "Main"], assign: "switch", assignNote: 40, velocities: [0, 1, 127] },
        JP11: { fxCh: 4, fxNote: 6, names: ["Channel1", "Channel2"], assign: "buttons", assignNotes: [11, 12] }
    })[board]
    readonly property int loads: Number("@LOADS@") > 0 ? Number("@LOADS@") : 30
    property var steps: []
    property int at: 0
    property int loadN: 0
    property int loaded: 0 // SongLoaded false -> true transitions on deck 1 (what FX Off on Track Load reacts to)
    property bool failed: false
    readonly property var songLoaded: tr("/Engine/Deck1/Track/SongLoaded")
    Connections {
        target: probe.songLoaded
        ignoreUnknownSignals: true
        function onStateChanged() { if (probe.songLoaded.state) probe.loaded++ }
    }

    function tr(path) { const p = Planck.getProperty(path); return p ? p.translator : null }
    function log(s) { console.warn("FXLED " + s) }
    function http(path, sync) {
        const x = new XMLHttpRequest()
        x.open("GET", "http://127.0.0.1:8098" + path, !sync)
        x.send()
        return sync ? String(x.responseText || "") : ""
    }
    function mark(label) { http("/mark?l=" + label, true) }
    function press(ch, note) { http("/press?ch=" + ch + "&note=" + note + "&ms=80", false) }
    function noteOn(ch, note, vel) { http("/note?ch=" + ch + "&note=" + note + "&vel=" + vel, true) }
    function fxState() {
        const a = [], s = []
        for (const n of cfg.names) {
            const act = tr("/Engine/Mixer/" + n + "/DJFx/Active"), asg = tr("/Engine/Mixer/" + n + "/DJFx/Assigned")
            a.push(act ? (act.state ? 1 : 0) : "-")
            s.push(asg ? (asg.state ? 1 : 0) : "-")
        }
        return "act=" + a.join("") + "|asg=" + s.join("")
    }
    function report(step) {
        const en = tr("/Engine/Mixer/DJFxEnabled")
        log("STATE|" + step + "|" + fxState() + "|en=" + (en && en.state ? 1 : 0) + "|offOnLoad=" + root.scFxOffOnLoad + "|loaded=" + loaded + "|")
    }
    function assignTo(channelName) {
        if (cfg.assign === "switch") {
            noteOn(cfg.fxCh, cfg.assignNote, cfg.velocities[cfg.names.indexOf(channelName)])
            return
        }
        // Assign buttons toggle: leave exactly the wanted channel assigned.
        for (let i = 0; i < cfg.names.length; i++) {
            const asg = tr("/Engine/Mixer/" + cfg.names[i] + "/DJFx/Assigned")
            const want = cfg.names[i] === channelName
            if (asg && !!asg.state !== want) press(cfg.fxCh, cfg.assignNotes[i])
        }
    }
    function load(deck) {
        const p = tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + deck)
        if (!p) { log("ERROR|no load property|"); failed = true; return }
        loadN++
        p.url = "file:///data/music/" + (loadN % 2 ? "fxled-b" : "fxled-a") + ".wav"
    }
    function closeStartupViews() {
        const views = PlanckGUI.views
        if (views.outOfBoxUpdateScreenShowing) views.outOfBoxUpdateScreenShowing = false
        if (views.onBoardingController) views.onBoardingController.close()
        if (views.sourceScreenView) views.sourceScreenView.close()
        const wifi = tr("/GUI/ShowWifiView")
        if (wifi) wifi.state = false
    }
    // A step is [label, ms to wait after it, action, optional condition polled every 100 ms (up to 30 s) before that
    // wait]. Labels go to the trace as MARK lines.
    function add(label, wait, fn, until) { steps.push([label, wait, fn, until]) }
    function addLoad(label, wait) {
        let before = 0
        add(label, wait, function () { before = probe.loaded; probe.load(1) }, function () { return probe.loaded > before })
    }
    function build() {
        add("setup", 1500, function () {
            closeStartupViews()
            root.scUiLoaded = true
            root.scLedBrightness = 100
            root.scFxOffOnLoad = "@OFFONLOAD@" !== "0"
        })
        add("assign-deck1", 1000, function () { assignTo("Channel1") })
        addLoad("first-load", 3000)
        for (const b of [100, 50]) {
            add("brightness-" + b, 1500, function () { root.scLedBrightness = b })
            // The reference: the DJ turns the FX on, then off with the FX button.
            add("press-on-b" + b, 2500, function () { press(cfg.fxCh, cfg.fxNote) })
            add("press-off-b" + b, 2500, function () { press(cfg.fxCh, cfg.fxNote) })
            for (let i = 0; i < loads / 2; i++) {
                add("on-before-load" + i + "-b" + b, 1500, function () { press(cfg.fxCh, cfg.fxNote) })
                addLoad("load" + i + "-b" + b, 2500)
                if (i % 5 === 4) {
                    // A user press about 200 ms after the load must still switch the FX on and back off.
                    addLoad("load-press" + i + "-b" + b, 200)
                    add("press-after-load" + i + "-b" + b, 2500, function () { press(cfg.fxCh, cfg.fxNote) })
                    add("press-off-after-load" + i + "-b" + b, 1500, function () { press(cfg.fxCh, cfg.fxNote) })
                }
            }
        }
        // The FX on another channel: loading deck 1 must not touch it.
        add("assign-deck2", 1000, function () { assignTo("Channel2") })
        add("on-deck2", 1500, function () { press(cfg.fxCh, cfg.fxNote) })
        addLoad("load-deck1-fx-on-deck2", 2500)
        add("off-deck2", 1500, function () { press(cfg.fxCh, cfg.fxNote) })
        if (cfg.names.indexOf("Main") >= 0) {
            add("assign-main", 1000, function () { assignTo("Main") })
            add("on-main", 1500, function () { press(cfg.fxCh, cfg.fxNote) })
            addLoad("load-deck1-fx-on-main", 2500)
            add("off-main", 1500, function () { press(cfg.fxCh, cfg.fxNote) })
        }
        add("done", 500, function () {})
    }
    property int polls: 0
    Timer {
        id: stepper
        interval: 100
        onTriggered: {
            const prev = probe.at > 0 ? probe.steps[probe.at - 1] : null
            if (prev && prev[3] && probe.polls >= 0) {
                if (!prev[3]()) {
                    if (++probe.polls > 300) { probe.log("ERROR|" + prev[0] + " never completed|"); probe.failed = true }
                    else { interval = 100; start(); return }
                }
                probe.polls = -1 // condition met: now the step's own wait
                interval = prev[1]
                start()
                return
            }
            probe.polls = 0
            if (probe.at > 0) probe.report(probe.steps[probe.at - 1][0])
            if (probe.at >= probe.steps.length || probe.failed) {
                probe.log("DONE|" + (probe.failed ? "FAIL" : "PASS") + "|" + probe.board + "-@ARM@|loads=" + probe.loadN + "|")
                return
            }
            const s = probe.steps[probe.at++]
            probe.mark(s[0])
            s[2]()
            interval = s[3] ? 100 : s[1]
            start()
        }
    }
    // Start once the controller assignment is talking to the panel (its LEDs are out) and the UI is up.
    Timer {
        id: waitReady
        interval: 1000; repeat: true; running: true
        property int tries: 0
        onTriggered: {
            const out = Number(probe.http("/count", true)) || 0
            if (++tries > 120) { probe.log("ERROR|panel never initialised|out=" + out + "|"); probe.failed = true; stop(); stepper.start(); return }
            if (out < 50 || typeof PlanckGUI === "undefined" || !PlanckGUI.views) return
            stop()
            probe.log("READY|" + probe.board + "|panel messages=" + out + "|tries=" + tries + "|")
            probe.build()
            stepper.interval = 8000 // let the assignment finish its start-up LED pass
            stepper.start()
        }
    }
}
