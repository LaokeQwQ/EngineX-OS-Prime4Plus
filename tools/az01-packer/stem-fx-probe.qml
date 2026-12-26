// Sandbox only (stem-fx-sandbox.sh), never shipped: takes QmlWarnings.qml's place in the sandbox's UI pack and is the driver's hands and
// eyes in the real Engine (#511). Every 40 ms it asks the driver for a command, a JavaScript expression evaluated here with `probe`, `root`
// and `Planck` in reach, and posts back its value. Touches are real: QtTest's TestEvent sends them through the window as the deck's screen
// does.
// Pads: the pack's own ActionPads and GlobalAssignmentConfig run here too, for deck 1, and pad(n, value) hands them a note as the panel's MIDI
// does (the way beatjump-pads-probe.qml does it). What they leave to stock's ActionOutput, which this QML engine cannot create, is written to
// the same property by `stockPad`. On boards whose panel controller-seq-fixture.c can play, the driver also presses real panel notes.
import QtQuick
import QtQuick.Window
import QtTest
import Planck
import ControlSurfaceModules 0.1

Item {
    id: probe
    visible: false
    readonly property string server: "http://127.0.0.1:@PORT@"
    readonly property var scene: probe.Window.window ? probe.Window.window.contentItem : null
    property bool busy: false
    property var shots: []

    TestEvent { id: ev }

    property var lights: ({}) // what the pads' lights were last sent, by pad
    property int stockPresses: 0
    property var stubbed: ({})
    QtObject {
        id: device
        property bool shift: false
        property bool leftParameter: false
        property var oleds: []
        function sendColor(channel, idx, c) { probe.lights[idx - 14] = String(c).toLowerCase() }
        function sendSimpleColor(channel, idx, v) { probe.lights[idx - 14] = v }
    }
    Utility { id: util }
    GlobalAssignmentConfig { id: globalConfig; midiChannel: 0 }
    QtObject {
        id: deckConfig
        property string name: ""
        property int midiChannel: 0
        property string activeDeckPath: "/Engine/Deck1/"
        readonly property string activeDeckTrackPath: activeDeckPath + "Track/"
        readonly property bool padsEnabled: true
        readonly property bool performanceModesEnabled: true
        readonly property bool inDJMode: true
        readonly property bool inComputerMode: false
        readonly property bool playerGridEditActive: false
        readonly property bool tempoSyncedFlashState: false
        readonly property var pTempoSyncedFlashState: null
        readonly property var pView: Planck.getProperty(activeDeckPath + "Pads/View")
        readonly property string padsMode: pView && pView.translator ? pView.translator.string : ""
        readonly property bool padsModeIsStems: padsMode === "STEMS"
        readonly property bool padsModeIsSlicer: false
        readonly property bool padsModeIsSlicerContinuous: false
        readonly property bool padsModeIsAutoLoop: false
        readonly property bool padsModeIsLoop: false
        readonly property bool padsModeIsSampler: false
        readonly property var pPadIndexOffset: ({ translator: { unnormalized: 0, maximum: 0 } })
        readonly property int padIndexOffset: 0
    }
    ActionPads { id: controllerPads; firstPadNote: 15; ledType: Config.device.name === "JP20" || Config.device.name.indexOf("NH") === 0 ? LedType.Simple : LedType.RGB }
    function named(o, name, seen) {
        if (!o || seen.has(o)) return null
        seen.add(o)
        if (o.objectName === name) return o
        for (const list of [o.children, o.data]) for (let i = 0; list && i < list.length; i++) { const f = named(list[i], name, seen); if (f) return f }
        return null
    }
    function pad(n, value, shift) {
        const o = named(controllerPads, "Action Pad " + n + " Deck", new Set())
        if (!o) return "no pad " + n
        if (!stubbed[n]) {
            stubbed[n] = true
            const make = 'import QtQuick; import Planck; QtObject { function setValue(c, v, on, t) { probe.stockPresses++; const p = Planck.getProperty("/Engine/Deck1/Pads/Pad' + n +
                '/" + (device.shift ? "ShiftAction" : "Action")); if (on && v > 0 && p && p.translator) p.translator.state = true } }'
            o.output.scStock = Qt.createQmlObject(make, probe)
        }
        device.shift = !!shift
        o.output.setValue(0, value, deckConfig.padsEnabled, 0) // what its onNote does; an assignment is disabled in this engine
        return "ok"
    }
    function parts() { return [1, 2, 3, 4].map(n => { const t = tr("/Engine/Deck1/Pads/Pad" + n + "/BackgroundActive"); return !!(t && t.state) }) } // Vocal, Melody, Bass, Drums: heard
    function later(ms, code) { // in Engine's own time: a busy host makes the driver's steps late
        const t = Qt.createQmlObject("import QtQuick; Timer {}", probe)
        t.interval = ms
        t.triggered.connect(function () { t.destroy(); eval(code) })
        t.start()
        return "set"
    }
    function setPlay(on) { tr("/Engine/Deck1/Play").state = on; return deck(1).playing }
    function openPlayback() { // Profile, Playback: the page that has the row
        const cc = PlanckGUI.views.controlCenter, bar = find(o => o.objectName === "ControlCenter_SubTabBar")[0]
        if (!cc.isOpen || !bar) { cc.openTab(ControlCenterTabNameUserProfile); return -1 }
        if (find(o => o.text === "Stems FX Pads" && "font" in o).length) return 1
        bar.currentIndex = (bar.currentIndex + 1) % 8
        return 0
    }
    function act(path) { tr("/Engine/Deck1/" + path).state = true; return parts() }

    function kids(o) {
        const k = []
        if (o.children) for (let i = 0; i < o.children.length; i++) k.push(o.children[i])
        if (o.contentItem && k.indexOf(o.contentItem) < 0) k.push(o.contentItem)
        if (o.item && k.indexOf(o.item) < 0) k.push(o.item)
        return k
    }
    function walk(o, f, seen) {
        if (!o || seen.has(o) || o.visible === false || o.opacity === 0) return
        seen.add(o)
        f(o)
        for (const c of kids(o)) walk(c, f, seen)
    }
    function find(test, from) {
        const out = []
        walk(from || scene, function (o) { if (test(o)) out.push(o) }, new Set())
        return out
    }
    function box(o) {
        const p = o.mapToItem(scene, 0, 0)
        return { x: Math.round(p.x), y: Math.round(p.y), w: Math.round(o.width), h: Math.round(o.height) }
    }
    function shown(o) {
        const b = box(o)
        return b.w > 0 && b.h > 0 && b.x + b.w > 0 && b.y + b.h > 0 && b.x < scene.width && b.y < scene.height
    }
    function texts(from) {
        return find(o => typeof o.text === "string" && o.text !== "" && "font" in o && shown(o), from).map(o => {
            const b = box(o)
            return [o.text.slice(0, 60), b.x, b.y]
        })
    }
    function dismiss() {
        const v = PlanckGUI.views
        if (v.outOfBoxUpdateScreenShowing) v.outOfBoxUpdateScreenShowing = false
        if (v.onBoardingController) { v.onBoardingController.close(); try { v.onBoardingController.onIgnoreOnBoarding() } catch (e) {} }
        if (v.sourceScreenView) v.sourceScreenView.close()
        const nf = v.newFeaturePopupView
        if (nf && nf.visible) {
            if (v.newFeaturePopupNotifier) v.newFeaturePopupNotifier.close()
            if (typeof nf.onDismissed === "function") nf.onDismissed()
        }
        const wifi = tr("/GUI/ShowWifiView")
        if (wifi) wifi.state = false
        tr("/GUI/CloseDialogs").state = true
        return "ok"
    }
    function tr(path) {
        const p = Planck.getProperty(path)
        return p && p.translator ? p.translator : null
    }
    function get(path) { // whatever the property is: its state, value or string
        const t = tr(path)
        if (!t) return null
        const o = {}
        for (const k of ["state", "value", "unnormalized", "string", "index"]) if (t[k] !== undefined) o[k] = t[k]
        if (t.color !== undefined) o.color = String(t.color)
        return o
    }
    function tap(item) {
        if (!item) return "nothing to tap"
        let s = ev.touchEvent(item)
        s.press(0, item, item.width / 2, item.height / 2)
        s.commit()
        tapped = item
        later(150, "const s = ev.touchEvent(tapped); s.release(0, tapped, tapped.width / 2, tapped.height / 2); s.commit()") // as long as a finger stays
        return "tapped"
    }
    property var tapped: null
    function tapText(text, nth) {
        const hit = find(o => o.text === text && "font" in o && shown(o))[nth || 0]
        return hit ? tap(hit) : "no such text"
    }
    function tapSwitch(text) { // the switch in the row with this text
        const label = find(o => o.text === text && "font" in o && shown(o))[0]
        const y = label ? box(label).y + label.height / 2 : 0
        const hit = find(o => o.checkedExternally !== undefined && o.width < 200 && shown(o) && Math.abs(box(o).y + o.height / 2 - y) < 20)[0]
        return hit ? tap(hit) : "no such switch"
    }
    function shot(name) {
        scene.grabToImage(function (r) { r.saveToFile("/tmp/shots/" + name + ".png"); shots = shots.concat([name]) })
        return "asked"
    }

    // --- the test tracks: import, Stems, load ---
    function importTrack(path) {
        const t = tr("/Client/Librarian/AddToDatabaseAndLoadToDeck1")
        t.url = "file://" + path + "#enginex-import-only=1"
        return "asked"
    }
    function trackId(path) {
        const ids = Array.from({ length: 64 }, (_, i) => i + 1)
        const lines = String(Planck.librarianController.collectionController.getTrackUrisFromUniversalIds(ids) || "").split("\n")
        const hit = lines.find(l => l.indexOf(path.replace("/data/", "/")) >= 0)
        const id = hit && /[?&]trackId=(\d+)/.exec(hit)
        return id ? id[1] : ""
    }
    function render(id) { Planck.librarianController.stemsQueueManager.startRenderTracks(id); return "asked" }
    function queue() {
        const q = Planck.librarianController.stemsQueueManager
        return { left: q.renderStemsQueueCount, total: q.totalRenderStemsQueueCount, progress: q.renderProgress }
    }
    function load(path, n) { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + n).url = "file://" + path; return "asked" }
    function deck(n) {
        const p = "/Engine/Deck" + n + "/"
        const s = q => { const t = tr(p + q); return t ? t.state : null }, u = q => { const t = tr(p + q); return t ? t.unnormalized : null }
        const v = tr(p + "Pads/View")
        return { loaded: s("Track/SongLoaded"), analyzed: s("Track/SongAnalyzed"), stemmed: s("Track/Stemmed"), playing: s("PlayState"), pads: v ? v.string : null, bpm: u("CurrentBPM"),
                 original: u("OriginalBPM") }
    }

    function reply(id, value, error) {
        const x = new XMLHttpRequest()
        x.open("POST", server + "/done")
        x.setRequestHeader("Content-Type", "application/json")
        x.onreadystatechange = function () { if (x.readyState === 4) probe.busy = false }
        x.send(JSON.stringify({ id: id, value: value === undefined ? null : value, error: error }))
    }
    function ask() {
        busy = true
        const x = new XMLHttpRequest()
        x.open("GET", server + "/next")
        x.onreadystatechange = function () {
            if (x.readyState !== 4) return
            let c = {}
            try { c = JSON.parse(x.responseText) } catch (e) {}
            if (!c.id) { probe.busy = false; return }
            let value, error
            try { value = eval(c.js) } catch (e) { error = String(e) + " " + (e.stack || "").split("\n")[0] }
            probe.reply(c.id, value, error)
        }
        x.send()
    }
    Timer {
        interval: 40; repeat: true; running: true
        onTriggered: if (!probe.busy && probe.scene) probe.ask()
    }
}
