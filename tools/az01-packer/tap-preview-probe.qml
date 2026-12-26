// Sandbox only (doc-shots.sh DOC_SHOT_TAP_PREVIEW=1), never shipped: loaded over QmlWarnings.qml in the sandbox /data.
// Drives the real browser of the real Engine on the stock Demo library with real touch events (QtTest's TestEvent: a press,
// 120 ms, a release, through the window as the deck's touch screen sends them), then reads what the Engine's preview does.
// "@MODE@" is "stock" (a pack holding only this probe: stock track list), "off" or "on" (Tap waveform to preview).
//   T1 a tap on an unselected row's waveform: stock and off select the row only; on selects it and previews from the tap.
//   T2 a tap on the waveform of the selected, silent row: stock does nothing; off and on preview from the tap (#270 / #337).
//   T3 a tap on the waveform of the row that previews: every mode keeps the preview and seeks by the stock row bar.
//   T4 a tap on an unselected row's title: every mode selects only (#337).
//   T5 a tap on an unselected row's cover: every mode selects it and previews it, as stock (stock run of 2026-12-19, JP21).
//   T6 (off and on) the setting is switched the way the switch row does it (stream-sync), live: T1 again shows the new behavior.
// Lines are short "TAPPV kind|field|...|" records.
import QtQuick 2.12
import QtQuick.Window 2.2
import QtTest
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property string board: "@BOARD@"
    readonly property string mode: "@MODE@"
    readonly property bool modeOn: mode === "on"
    property int phase: 0
    property int wait: 0
    property int passes: 0
    property int fails: 0
    property var trackList: null
    property var touchList: null
    property var mainItem: null
    property var rows: []
    property int ia: 1   // row A: the row the waveform taps go to
    property int ib: 0   // row B: the other row

    TestEvent { id: ev }

    function kids(o) {
        const k = []
        if (o.children) for (let i = 0; i < o.children.length; i++) k.push(o.children[i])
        if (o.contentItem && k.indexOf(o.contentItem) < 0) k.push(o.contentItem)
        if (o.item && k.indexOf(o.item) < 0) k.push(o.item)
        return k
    }
    function walk(o, seen, f) {
        if (!o || seen.has(o)) return
        seen.add(o)
        f(o)
        for (const c of kids(o)) walk(c, seen, f)
    }
    function say(text) { console.warn("TAPPV " + text + "|") }
    function check(ok, name, detail) {
        if (ok) passes++
        else fails++
        say((ok ? "PASS " : "FAIL ") + board + "|" + mode + "|" + name + "|" + (detail || ""))
    }
    function splashUnlocked() {
        const sc = PlanckGUI.views ? PlanckGUI.views.splashScreenController : null
        return !!(sc && sc.viewModel && sc.viewModel.isUnlocked)
    }
    function dismiss() {
        if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
        if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
        PlanckGUI.views.prompts.drop("StemsDownload")
        const nf = PlanckGUI.views.newFeaturePopupView
        if (nf && nf.visible) {
            if (PlanckGUI.views.newFeaturePopupNotifier) PlanckGUI.views.newFeaturePopupNotifier.close()
            if (typeof nf.onDismissed === "function") nf.onDismissed()
        }
        Planck.getProperty("/GUI/CloseDialogs").translator.state = true
    }
    Repeater {
        id: availSources
        model: Planck.librarianController ? Planck.librarianController.browserSourceControllerPtr().availableSourceModel() : null
        delegate: Item { property string rowName: String(model.name || "") }
    }
    Repeater {
        id: connSources
        model: Planck.librarianController ? Planck.librarianController.browserSourceControllerPtr().connectedSourceModel() : null
        delegate: Item {
            property string rowName: String(model.name || "")
            property bool isDemo: !!model.isDemoDevice
        }
    }
    function selectDemoAvailable() {
        const bsc = Planck.librarianController.browserSourceControllerPtr()
        const am = bsc.availableSourceModel()
        for (let i = 0; i < availSources.count; i++) {
            const it = availSources.itemAt(i)
            if (it && /Demo/i.test(it.rowName)) { bsc.select(am.index(i, 0)); return true }
        }
        return false
    }
    function previewCtl() { return Planck.librarianController.previewController }
    function previewPos() {
        const p = Planck.getProperty("/Client/Librarian/Preview/Position")
        return p && p.translator ? Number(p.translator.value) : -1
    }
    function findRows() {
        const found = []
        walk(trackList, new Set(), function (o) {
            if ("isCurrentRow" in o && "index" in o && "modelData" in o && typeof o.clicked === "function") found.push(o)
        })
        found.sort(function (a, b) { return a.index - b.index })
        return found
    }
    function named(row, name) {
        let hit = null
        walk(row, new Set(), function (o) { if (!hit && o.objectName === name) hit = o })
        return hit
    }
    function previewOf(row) {
        let hit = null
        walk(row, new Set(), function (o) { if (!hit && o !== row && "isListening" in o && "iconSourceSize" in o) hit = o })
        return hit
    }
    function rowAt(i) {
        for (const r of rows) if (r.index === i) return r
        return null
    }
    function listening() {
        const out = []
        for (const r of rows) {
            const p = previewOf(r)
            if (p && p.isListening) out.push(r.index)
        }
        return out.join(",") || "-"
    }
    function current() {
        const out = []
        for (const r of rows) if (r.isCurrentRow) out.push(r.index)
        return out.join(",") || "-"
    }
    function snapshot(tag) {
        const pc = previewCtl()
        const s = {cur: current(), playing: !!pc.isPlaying, pos: previewPos(), listening: listening()}
        say(tag + "|cur=" + s.cur + " playing=" + s.playing + " pos=" + s.pos.toFixed(3) + " listening=" + s.listening)
        return s
    }
    function flag() { return mainItem ? String(mainItem.scTapWaveformToPreview) : "none" }

    // The tap: a real touch press, 120 ms, a real touch release, at a point of an item of the row.
    property var seq: null
    property var held: null
    property real tapX: 0
    Timer {
        id: releaseTimer
        interval: 120
        onTriggered: {
            const h = probe.held
            probe.seq.release(0, h.item, h.x, h.y)
            probe.seq.commit()
            probe.say("touch|up|row=" + h.row.index + " cur=" + h.row.isCurrentRow)
            probe.held = null
        }
    }
    function touchTap(row, item, fx, fy) {
        // The sandbox browse controller drops showTrackOverview after each touch selection (its value on a fresh /data; the
        // deck in the #503 video keeps the list waveforms), so the probe shows them again before every tap.
        const bvc = PlanckGUI.views.browseViewController
        if (!bvc.showTrackOverview) { bvc.showTrackOverview = true; say("overview|shown again") }
        const x = item.width * fx, y = item.height * fy
        held = {row: row, item: item, x: x, y: y}
        const at = item.mapToItem(row, x, y)
        tapX = at.x
        say("touch|down|row=" + row.index + " on=" + item.objectName + " fx=" + fx.toFixed(2) + " flag=" + flag() + " curBefore=" + row.isCurrentRow +
            " atRow=" + Math.round(at.x) + "," + Math.round(at.y))
        seq = ev.touchEvent(item)
        seq.press(0, item, x, y)
        seq.commit()
        say("touch|held|row=" + row.index + " cur=" + row.isCurrentRow + " pressed=" + row.pressed)
        releaseTimer.start()
    }
    property var wired: []
    function wire(row) {
        if (wired.indexOf(row) >= 0) return
        wired.push(row)
        const p = previewOf(row)
        if (row.pressedChanged) row.pressedChanged.connect(function () { probe.say("ev|row=" + row.index + " pressed=" + row.pressed + " cur=" + row.isCurrentRow) })
        if (row.isCurrentRowChanged) row.isCurrentRowChanged.connect(function () { probe.say("ev|row=" + row.index + " cur=" + row.isCurrentRow + " pressed=" + row.pressed) })
        row.clicked.connect(function (mouse) {
            const ov = probe.named(row, "overview_tracklist")
            let where = ""
            if (mouse && ov) {
                const q = ov.mapFromItem(row, mouse.x, mouse.y)
                const o = ov.mapToItem(row, 0, 0)
                where = " mouse=" + Math.round(mouse.x) + "," + Math.round(mouse.y) + " row=" + Math.round(row.width) + "x" + Math.round(row.height) +
                    " ov@" + Math.round(o.x) + "," + Math.round(o.y) + " " + Math.round(ov.width) + "x" + Math.round(ov.height) + " vis=" + ov.visible +
                    " inOv=" + ov.contains(Qt.point(q.x, q.y))
            }
            probe.say("ev|row=" + row.index + " clicked cur=" + row.isCurrentRow + " previewVisible=" + (p ? p.visible : "none") + where)
        })
        if (p && p.isListeningChanged) p.isListeningChanged.connect(function () { probe.say("ev|row=" + row.index + " listening=" + p.isListening + " pos=" + probe.previewPos().toFixed(3)) })
        if (p && p.scPendingSeekChanged) p.scPendingSeekChanged.connect(function () { probe.say("ev|row=" + row.index + " pendingSeek=" + p.scPendingSeek) })
    }
    property bool pcWired: false
    function wirePreview() {
        if (pcWired) return
        pcWired = true
        const pc = previewCtl()
        if (pc.isPlayingChanged) pc.isPlayingChanged.connect(function () { probe.say("ev|preview playing=" + pc.isPlaying + " pos=" + probe.previewPos().toFixed(3)) })
        const bvc = PlanckGUI.views.browseViewController
        if (bvc.showTrackOverviewChanged) bvc.showTrackOverviewChanged.connect(function () { probe.say("ev|showTrackOverview=" + bvc.showTrackOverview) })
    }
    function setCurrent(i) {
        if (touchList.currentRowIndex !== i) touchList.currentRowIndex = i
    }
    function stopPreview() {
        if (previewCtl().isPlaying) previewCtl().stopPreview()
    }

    Timer {
        id: timer
        interval: 1000
        repeat: true
        running: true
        onTriggered: {
            try { probe.step() } catch (e) { probe.say("ERROR|" + e); probe.fails++; probe.finish() }
        }
    }
    property bool finished: false
    function finish() {
        if (finished) return
        finished = true
        timer.running = false
        stopPreview()
        say("DONE passes=" + passes + " fails=" + fails)
        const win = probe.Window.window.contentItem
        win.grabToImage(function (result) { result.saveToFile("/tmp/shot.png"); console.log("TAPPV-PROBE SHOT-SAVED"); Qt.quit() })
    }
    function step() {
        if (phase === 0) {
            if (!splashUnlocked() && ++wait < 120) return
            dismiss()
            const ssv = PlanckGUI.views.sourceScreenView
            if (!ssv.visible) ssv.onQuickSourceButtonClicked()
            if (!ssv.expanded) ssv.onExpandButtonClicked()
            selectDemoAvailable()
            wait = 0
            phase = 1
            return
        }
        if (phase === 1) {
            let idx = -1
            for (let i = 0; i < connSources.count; i++) {
                const it = connSources.itemAt(i)
                if (it && (it.isDemo || /Demo/i.test(it.rowName))) idx = i
            }
            if (idx < 0) {
                if (++wait > 20) { check(false, "demo-connected", ""); finish(); return }
                selectDemoAvailable()
                return
            }
            const bsc = Planck.librarianController.browserSourceControllerPtr()
            bsc.select(bsc.connectedSourceModel().index(idx, 0))
            wait = 0
            phase = 2
            return
        }
        if (phase === 2) {
            if (PlanckGUI.views.sourceScreenView.visible) PlanckGUI.views.sourceScreenView.close()
            Planck.getProperty("/GUI/ShowBrowseView").translator.state = true
            Planck.getProperty("/Client/Librarian/Collections").translator.string = CollectionNameCraylist
            const rootIndex = Planck.librarianController.devicesController.selectedDeviceCraylistRootModelIndex
            Planck.librarianController.craylistController.select(rootIndex, 1, true, false)
            wait = 0
            phase = 3
            return
        }
        if (phase === 3) {
            walk(probe.Window.window.contentItem, new Set(), function (o) {
                if (o.objectName === "Browser_TrackList" && o.visible) trackList = o
            })
            if (!trackList) { if (++wait > 30) { check(false, "track-list", ""); finish() } return }
            walk(trackList, new Set(), function (o) { if (!touchList && "currentRowIndex" in o && "rowCount" in o) touchList = o })
            const bvc = PlanckGUI.views.browseViewController
            if (!bvc.showTrackOverview) { try { bvc.showTrackOverview = true } catch (e) { say("setfail|" + e) } }
            rows = findRows()
            // Two rows are enough (the SC5000 Demo list shows two): A is tapped while B is selected, and the other way round.
            if (rows.length < 2 || !touchList) { if (++wait > 30) { check(false, "rows>=2", String(rows.length)); finish() } return }
            ib = rows[0].index
            ia = rows[1].index
            const lay = Planck.getProperty("/GUI/SongListLayoutStyle")
            say("layout|" + (lay && lay.translator ? lay.translator.string : "none") + " showTrackOverview=" + bvc.showTrackOverview)
            say("rows|" + rows.length + " A=" + ia + " B=" + ib + " pressedSignal=" + typeof rows[0].pressedChanged)
            walk(probe.Window.window.contentItem, new Set(), function (o) { if (!mainItem && "scTapWaveformToPreview" in o) mainItem = o })
            if (mode === "stock") {
                check(!mainItem, "stock: no EngineX pack in this run", "")
            } else if (!mainItem) {
                check(false, "pack setting present", ""); finish(); return
            } else {
                check(mainItem.scTapWaveformToPreview === modeOn, "setting from settings.conf is " + mode, "flag=" + flag())
            }
            for (const r of rows) {
                const ov = named(r, "overview_tracklist")
                say("row" + r.index + "|cur=" + r.isCurrentRow + " ov=" + (ov ? ov.visible + "/" + Math.round(ov.width) : "none") +
                    " art=" + !!named(r, "albumArt_tracklist") + " preview=" + !!previewOf(r))
                wire(r)
            }
            wirePreview()
            wait = 0
            phase = 4
            return
        }
        if (phase === 4) {
            dismiss()
            if (++wait < 3) return
            runScenario()
        }
    }

    // Scenario steps run one per tick: setup, tap, then a few ticks for Engine to start or seek the preview, then the record.
    property int sc: 0
    property int scTick: 0
    property var before: null
    // Engine's preview toggle reads a start asked for about a second after stopPreview() as a stop (sandbox runs of 2026-12-19),
    // so a tap comes 4 s after the probe stopped the previous preview, and the record 4 s after the tap.
    readonly property int tapAt: 4
    readonly property int readAt: 8
    readonly property var scenarios: modeOn || mode === "off"
        ? ["T1", "T2", "T3", "T4", "T5", "T6"] : ["T1", "T2", "T3", "T4", "T5"]
    function runScenario() {
        if (held) return
        const name = scenarios[sc]
        if (name === undefined) { finish(); return }
        const t = scTick++
        if (name === "T1") {
            // An unselected row's waveform (A), B selected and silent.
            const r = rowAt(ia)
            if (t === 0) { stopPreview(); setCurrent(ib); return }
            if (t === tapAt) { before = snapshot("T1 before"); touchTap(r, named(r, "overview_tracklist"), 0.25, 0.5); return }
            if (t < readAt) return
            const s = snapshot("T1 after tap on an unselected row's waveform")
            check(s.cur === String(ia), "T1 the tap selects the row", "cur=" + s.cur)
            if (modeOn) {
                check(s.playing && s.listening === String(ia), "T1 on: the tap starts the row's preview", "playing=" + s.playing)
                check(Math.abs(s.pos - 0.25) < 0.12, "T1 on: from the tapped point", "pos=" + s.pos.toFixed(3))
            } else {
                check(!s.playing, "T1 " + mode + ": the tap only selects the row (no preview)", "playing=" + s.playing + " pos=" + s.pos.toFixed(3))
            }
        } else if (name === "T2") {
            // The selected, silent row's waveform.
            const r = rowAt(ia)
            if (t === 0) { stopPreview(); setCurrent(ia); return }
            if (t === tapAt) { before = snapshot("T2 before"); touchTap(r, named(r, "overview_tracklist"), 0.60, 0.5); return }
            if (t < readAt) return
            const s = snapshot("T2 after tap on the selected row's waveform")
            if (mode === "stock") {
                check(!s.playing, "T2 stock: no preview from a waveform tap", "playing=" + s.playing)
            } else {
                check(s.playing && s.listening === String(ia), "T2 " + mode + ": the selected row previews (#270)", "playing=" + s.playing)
                check(Math.abs(s.pos - 0.60) < 0.12, "T2 " + mode + ": from the tapped point", "pos=" + s.pos.toFixed(3))
            }
        } else if (name === "T3") {
            // The waveform of the row that previews: started from its cover the stock way if T2 did not start it.
            const r = rowAt(ia)
            if (t === 0) { setCurrent(ia); if (!previewCtl().isPlaying) touchTap(r, named(r, "albumArt_tracklist"), 0.5, 0.5); return }
            if (t < 4) return
            if (t === 4) { before = snapshot("T3 before"); touchTap(r, named(r, "overview_tracklist"), 0.90, 0.5); return }
            if (t < 8) return
            const s = snapshot("T3 after tap on the previewing row's waveform")
            check(before.playing, "T3 the row previews before the tap", "")
            check(s.playing && s.listening === String(ia), "T3 the preview keeps running", "playing=" + s.playing)
            // Stock seeks a previewing row by the whole row bar right of the cover: (x - cover) / (row - cover).
            const art = named(r, "albumArt_tracklist")
            const want = (tapX - art.width) / (r.width - art.width)
            check(Math.abs(s.pos - want) < 0.05, "T3 the tap seeks by the stock row bar", "before=" + before.pos.toFixed(3) + " after=" + s.pos.toFixed(3) + " bar=" + want.toFixed(3))
        } else if (name === "T4") {
            const r = rowAt(ib)
            if (t === 0) { stopPreview(); setCurrent(ia); return }
            if (t === tapAt) { before = snapshot("T4 before"); touchTap(r, named(r, "song_tracklist"), 0.3, 0.5); return }
            if (t < readAt) return
            const s = snapshot("T4 after tap on an unselected row's title")
            check(s.cur === String(ib) && !s.playing, "T4 a title tap selects only (#337)", "cur=" + s.cur + " playing=" + s.playing)
        } else if (name === "T5") {
            const r = rowAt(ib)
            if (t === 0) { stopPreview(); setCurrent(ia); return }
            if (t === tapAt) { before = snapshot("T5 before"); touchTap(r, named(r, "albumArt_tracklist"), 0.5, 0.5); return }
            if (t < readAt) return
            const s = snapshot("T5 after tap on an unselected row's cover")
            say("T5 cover|stock-way=" + (s.playing ? "selects and previews" : "selects only"))
            check(s.cur === String(ib) && s.playing && s.listening === String(ib), "T5 a cover tap selects the row and previews it, as stock", "cur=" + s.cur + " playing=" + s.playing)
        } else if (name === "T6") {
            // Live: the switch row's own call (stream-sync), then T1 again (A unselected, B selected).
            const r = rowAt(ia)
            if (t === 0) { stopPreview(); setCurrent(ib); mainItem.scCall("tapWaveformToPreview=" + (modeOn ? 0 : 1)); return }
            if (t < 100) {
                if (t < tapAt) return
                if (mainItem.scTapWaveformToPreview === modeOn) {
                    if (t > 12) { check(false, "T6 the switch call reaches the setting", "flag=" + flag()); sc++; scTick = 0 }
                    return
                }
                before = snapshot("T6 before (flag=" + flag() + ")")
                scTick = 100
                touchTap(r, named(r, "overview_tracklist"), 0.25, 0.5)
                return
            }
            if (t < 100 + readAt - tapAt) return
            const s = snapshot("T6 after tap on an unselected row's waveform, setting switched live to " + flag())
            check(s.cur === String(ia), "T6 the tap selects the row", "cur=" + s.cur)
            if (!modeOn) check(s.playing && s.listening === String(ia), "T6 off->on live: the tap previews without a restart", "playing=" + s.playing)
            else check(!s.playing, "T6 on->off live: the tap only selects, without a restart", "playing=" + s.playing)
        }
        sc++
        scTick = 0
    }
}
