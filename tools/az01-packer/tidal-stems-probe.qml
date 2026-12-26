// Sandbox only (tidal-stems-sandbox.sh), never shipped: takes QmlWarnings.qml's place in the sandbox's UI pack and is the driver's hands
// and eyes in the real Engine (#513). Every 200 ms it asks the stand-in server for a command, a JavaScript expression evaluated here with
// `probe`, `root` and `Planck` in reach, and posts back its value. Touches are real: QtTest's TestEvent sends them through the window
// as the deck's touch screen does. Nothing is walked or drawn unless a command asks for it.
import QtQuick
import QtQuick.Window
import QtTest
import Planck

Item {
    id: probe
    visible: false
    readonly property string server: "http://127.0.0.1:@PORT@"
    readonly property var scene: probe.Window.window ? probe.Window.window.contentItem : null
    property bool busy: false
    property real upAt: 0     // when the last touch let go
    property var bag: ({})    // the driver's own things

    TestEvent { id: ev }

    // --- the scene ---
    function kids(o) {
        const k = []
        if (o.children) for (let i = 0; i < o.children.length; i++) k.push(o.children[i])
        if (o.contentItem && k.indexOf(o.contentItem) < 0) k.push(o.contentItem)
        if (o.item && k.indexOf(o.item) < 0) k.push(o.item)
        return k
    }
    // Only what is on show is walked: a full walk of the scene takes seconds and looks like a frozen Engine.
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
        const nf = v.newFeaturePopupView
        if (nf && nf.visible) {
            if (v.newFeaturePopupNotifier) v.newFeaturePopupNotifier.close()
            if (typeof nf.onDismissed === "function") nf.onDismissed()
        }
        Planck.getProperty("/GUI/CloseDialogs").translator.state = true
        return "ok"
    }

    // --- the track list ---
    property var trackList: null
    function list() {
        if (!trackList || !trackList.visible) trackList = find(o => o.objectName === "Browser_TrackList")[0] || null
        return trackList
    }
    function rowItems() {
        const l = list()
        return l ? find(o => o.objectName === "EmbeddedTracklistRowDelegate" && shown(o), l).sort((a, b) => a.index - b.index) : []
    }
    function row(name) {
        return rowItems().find(r => r.modelData && String(r.modelData.song || "").indexOf(name) === 0) || null
    }
    function rows() {
        const l = list()
        return {
            collection: l ? l.currentCollection : "", category: l ? l.currentCollectionCategory : "", streaming: l ? l.isStreamingCollection : null,
            rows: rowItems().map(r => {
                const m = r.modelData
                return { song: String(m.song || ""), artist: String(m.artist || ""), length: String(m.length || ""), uri: String(m.uri || ""),
                         provider: String(m.providerName || ""), id: String(m.trackId), flags: m.streamingFlags || 0, stems: m.stems || 0,
                         load: r.trackLoadPossible, lib: libUri(m.trackId) }
            })
        }
    }
    function libUri(id) {
        const c = Planck.librarianController.collectionController
        try { return String(c.getTrackUrisFromUniversalIds([id]) || "") } catch (e) { return "" }
    }
    // The side of a row that is swiped open: its labels and state; and the texts on the row (its length cell says "Stems…", a percentage or
    // "Download failed").
    function side(r) {
        return r ? find(o => "actionLabels" in o, r)[0] || null : null
    }
    function actions(name) {
        const r = row(name)
        if (!r) return null
        const s = side(r)
        return { labels: s ? Array.from(s.actionLabels).map(String) : [], state: s ? String(s.state) : "", texts: texts(r).map(t => t[0]) }
    }
    function close(name) { // slides an open row shut
        const s = side(row(name))
        if (s) s.abort()
        return !!s
    }

    // --- touch ---
    property var path: []     // points left to go, in the item's own coordinates
    property var held: null   // {item, x, y}
    property bool hold: false // stay down at the end of the path (release() lets go)
    Timer {
        id: finger
        interval: 30
        repeat: true
        onTriggered: {
            if (probe.path.length) {
                probe.step()
                if (!probe.path.length) interval = 400 // the finger rests before it lets go: a flick would load the track
                return
            }
            stop()
            if (!probe.hold) probe.release()
        }
    }
    function step() {
        const p = path.shift()
        held.x = p.x; held.y = p.y
        const s = ev.touchEvent(held.item)
        s.move(0, held.item, p.x, p.y)
        s.commit()
    }
    function press(item, x, y) {
        held = { item: item, x: x, y: y }
        const s = ev.touchEvent(item)
        s.press(0, item, x, y)
        s.commit()
    }
    function release() {
        if (!held) return "nothing held"
        const s = ev.touchEvent(held.item)
        s.release(0, held.item, held.x, held.y)
        upAt = Date.now()
        s.commit()
        held = null
        return "released"
    }
    function tap(item, fx, fy) {
        if (!item) return "nothing to tap"
        press(item, item.width * (fx === undefined ? 0.5 : fx), item.height * (fy === undefined ? 0.5 : fy))
        path = []; hold = false
        finger.interval = 120; finger.restart()
        return "tapped"
    }
    function at(x, y) { // a tap on a point of the screen
        press(scene, x, y)
        path = []; hold = false
        finger.interval = 120; finger.restart()
        return "tapped"
    }
    function tapText(text, nth) {
        const hit = find(o => o.text === text && "font" in o && shown(o))[nth || 0]
        return hit ? tap(hit) : "no such text"
    }
    // A swipe over a row from one side of the screen: dx pixels, in steps of 24, then released unless `stay`.
    function swipe(name, dx, stay) {
        const r = row(name)
        if (!r) return "no such row"
        // In screen coordinates: the row slides under the finger.
        const b = box(r), from = b.x + (dx > 0 ? 0.3 : 0.7) * b.w, y = b.y + b.h / 2, steps = Math.ceil(Math.abs(dx) / 24)
        press(scene, from, y)
        path = Array.from({ length: steps }, (_, i) => ({ x: from + dx * (i + 1) / steps, y: y }))
        hold = !!stay
        step() // at once: a render that holds the sandbox up here must not make this a press-and-hold
        finger.interval = 30; finger.restart()
        return "swiping"
    }

    // --- the decks and the pack ---
    function prop(p) {
        const v = Planck.getProperty(p)
        return v && v.translator ? v.translator : null
    }
    function deck(n) {
        const uri = prop("/Engine/Deck" + n + "/Track/TrackUri"), song = prop("/Engine/Deck" + n + "/Track/SongName")
        const loaded = prop("/Engine/Deck" + n + "/Track/SongLoaded"), stemmed = prop("/Engine/Deck" + n + "/Track/Stemmed")
        const pads = prop("/Engine/Deck" + n + "/Pads/View")
        return { uri: uri ? uri.string : null, song: song ? song.string : null, loaded: loaded ? loaded.state : null,
                 stemmed: stemmed ? stemmed.state : null, pads: pads ? pads.string : null }
    }
    function queue() {
        const q = Planck.librarianController.stemsQueueManager
        return { left: q.renderStemsQueueCount, total: q.totalRenderStemsQueueCount, progress: q.renderProgress, marks: root.scStemRows, official: root.scStemOfficialIds }
    }
    function pack() {
        return { scope: root.scScope, loggedIn: root.scTidalLoggedIn, synthetic: root.scTidalSynthetic, pending: root.scScopePending, loaded: root.scUiLoaded, sources: root.scSources,
                 provider: String(Planck.librarianController.streamingInterfaceController.selectedProviderName || "") }
    }
    function shot(name) {
        scene.grabToImage(function (r) { r.saveToFile("/tmp/shots/" + name + ".png"); shots = shots.concat([name]) })
        return "asked"
    }
    property var shots: []
    property var tools: ({}) // what a scenario keeps in here (soak)

    // --- the driver's commands ---
    function reply(id, value, error) {
        const x = new XMLHttpRequest()
        x.open("POST", server + "/agent/done")
        x.setRequestHeader("Content-Type", "application/json")
        x.onreadystatechange = function () { if (x.readyState === 4) probe.busy = false }
        x.send(JSON.stringify({ id: id, value: value === undefined ? null : value, error: error }))
    }
    function ask() {
        busy = true
        const x = new XMLHttpRequest()
        x.open("GET", server + "/agent/next")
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
        interval: 200; repeat: true; running: true
        onTriggered: if (!probe.busy && probe.scene) probe.ask()
    }
}
