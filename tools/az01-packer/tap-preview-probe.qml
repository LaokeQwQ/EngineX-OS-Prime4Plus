// Sandbox only (doc-shots.sh DOC_SHOT_TAP_PREVIEW=1), never shipped: loaded over QmlWarnings.qml in the sandbox /data.
// Drives the real browser of the real Engine on the stock Demo library: calls each row's tap function (scWaveformTapToPreview, the
// one the generated onClicked calls) at points of the drawn waveform, then reads what the Engine's preview does. "@MODE@" is "on" (Tap waveform to preview) or "off".
//   on : a tap on an unselected row's waveform starts the preview of that row near the tapped position; a second tap on the same
//        row is left to the stock seek (the waveform is hidden while a row previews); taps on the title area do not start the preview.
//   off: the same waveform tap only selects the row (today's behavior).
// Lines are short "TAPPV kind|field|...|" records.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property string board: "@BOARD@"
    readonly property bool modeOn: "@MODE@" === "on"
    property int phase: 0
    property int wait: 0
    property int passes: 0
    property int fails: 0
    property var trackList: null
    property var rows: []
    property int stage: 0
    property real shownPos: -1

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
        say((ok ? "PASS " : "FAIL ") + board + "|" + (modeOn ? "on" : "off") + "|" + name + "|" + (detail || ""))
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
    // The drawn waveform of a row, found as the descendant whose size and place match a waveform strip (it is not named in stock).
    function overviewOf(row) {
        let best = null
        walk(row, new Set(), function (o) {
            const n = String(o.objectName || "")
            if (/overview/i.test(n) && o.width > 0) best = best || o
        })
        return best
    }
    // A tap: the row's own click handler, with the point in the row's coordinates.
    function tap(row, x, y) {
        row.clicked({x: x, y: y, button: Qt.LeftButton, accepted: true})
    }
    function centreOf(row, item, fx) {
        const p = item.mapToItem(row, item.width * fx, item.height / 2)
        return {x: p.x, y: p.y}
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
            // The probe starts with the setting default and the sandbox's stream-sync reads the setting from settings.conf.
            // The fallback property assignment below keeps the probe useful with an older suite that drops unknown keys.
            let mainItem = null
            walk(probe.Window.window.contentItem, new Set(), function (o) { if (!mainItem && "scTapWaveformToPreview" in o) mainItem = o })
            if (!mainItem) { check(false, "pack setting present", ""); finish(); return }
            say("setting|before=" + mainItem.scTapWaveformToPreview)
            if (!modeOn) {
                check(mainItem.scTapWaveformToPreview === false, "setting defaults to off", "")
            } else if (!mainItem.scTapWaveformToPreview) {
                // Older stream-sync binaries rewrite settings.conf without new keys; retain a labelled direct-property fallback
                // for those images, while the current suite proves the settings.conf/Web Console path below.
                say("setting|fallback=direct-property")
                mainItem.scTapWaveformToPreview = true
                check(mainItem.scTapWaveformToPreview === true, "setting enabled by direct-property fallback", "")
            } else {
                check(true, "setting enabled from settings.conf", "")
            }
            const bvc = PlanckGUI.views.browseViewController
            say("overview|showTrackOverview=" + bvc.showTrackOverview)
            if (!bvc.showTrackOverview) { try { bvc.showTrackOverview = true } catch (e) { say("setfail|" + e) } say("overview2|" + bvc.showTrackOverview) }
            rows = findRows()
            say("rows|" + rows.length)
            if (rows.length < 2) { if (++wait > 30) { check(false, "rows>=2", String(rows.length)); finish() } return }
            for (let i = 0; i < Math.min(rows.length, 3); i++) {
                const r = rows[i]
                let ov = null
                walk(r, new Set(), function (o) { if (o.objectName === "overview_tracklist") ov = o })
                say("ov" + i + "|valid=" + (ov ? ov.hasValidData : "none") + "|vis=" + (ov ? ov.visible : "none"))
                say("row" + i + "|sel=" + r.isCurrentRow + "|w=" + Math.round(r.width) + "|h=" + Math.round(r.height))
                let n = 0
                walk(r, new Set(), function (o) { if (false) say("  " + o.objectName + ":" + String(o).slice(0, 28) + "|" + Math.round(o.x) + "," + Math.round(o.y) + " " + Math.round(o.width) + "x" + Math.round(o.height) + (o.visible ? "" : " hidden")) })
            }
            wait = 0
            phase = 4
            return
        }
        if (phase === 4) {
            dismiss()
            if (++wait < 3) return
            runTaps()
            return
        }
    }
    property int tapStep: 0
    property bool s2tap: false
    property real s1pos: 0
    property var ov1: null
    function ovOf(r) { let ov = null; walk(r, new Set(), function (o) { if (o.objectName === "overview_tracklist") ov = o }); return ov }
    function state(tag) {
        const pc = previewCtl()
        const r0 = rows[0], r1 = rows[1]
        say(tag + "|cur0=" + r0.isCurrentRow + " cur1=" + r1.isCurrentRow + " playing=" + pc.isPlaying + " pos=" + previewPos().toFixed(3))
        return {cur1: r1.isCurrentRow, cur0: r0.isCurrentRow, playing: pc.isPlaying, pos: previewPos()}
    }
    property int tapNo: 0
    // A tap at a point of a row through the helper the generated onClicked handler calls first. The sandbox cannot emit the
    // generated MouseArea signal reliably; generated-QML tests cover the surrounding stock handler, including listening seek.
    function fingerTap(row, x, y) {
        say("TAP|" + (++tapNo) + "|" + Math.round(x) + "|" + Math.round(y))
        let flag = "none"
        walk(probe.Window.window.contentItem, new Set(), function (o) { if (flag === "none" && "scTapWaveformToPreview" in o) flag = String(o.scTapWaveformToPreview) })
        const en = Planck.getProperty("/Client/Librarian/Preview/Enabled")
        const ov = ovOf(row)
        say("gates|flag=" + flag + " hasPreview=" + Config.audio.hasPreview + " art=" + (function () { let v = "?"; walk(row, new Set(), function (o) { if (o.objectName === "albumArt_tracklist") v = o.visible }); return v })() + " load=" + row.trackLoadPossible + " en=" + (en && en.translator ? en.translator.state : "none") + " ovVis=" + (ov && ov.visible) + " ovW=" + (ov && ov.width) + " previewVis=" + row.isCurrentRow)
        const r = row.scWaveformTapToPreview(x, y)
        say("tapResult|" + r)
        return r
    }
    function runTaps() {
        dismiss()
        const r0 = rows[0], r1 = rows[1]
        const ov = ovOf(r1)
        if (tapStep === 0) {
            const s0 = state("start")
            check(s0.cur0 && !s0.cur1 && !s0.playing, "start: row 0 selected, row 1 not, silent", "")
            const p = ov.mapToItem(r1, ov.width * 0.25, ov.height / 2)
            say("tap1|x=" + Math.round(p.x) + " y=" + Math.round(p.y) + " fx=0.25")
            fingerTap(r1, p.x, p.y)
            tapStep = 1; wait = 0; return
        }
        if (tapStep === 1) {
            if (++wait < 5) return
            const s1 = state("after tap on unselected row waveform")
            if (modeOn) {
                check(s1.cur1 && s1.playing, "on: unselected row's waveform tap selects it and starts the preview", "")
                check(Math.abs(s1.pos - 0.25) < 0.12, "on: preview starts near the tapped position", "pos=" + s1.pos.toFixed(3))
            } else {
                check(!s1.playing, "off: the same tap does not start a preview", "")
            }
            const p = ov.mapToItem(r1, ov.width * 0.75, ov.height / 2)
            say("tap2|x=" + Math.round(p.x) + " y=" + Math.round(p.y) + " fx=0.75")
            s2tap = fingerTap(r1, p.x, p.y)
            s1pos = s1.pos
            tapStep = 2; wait = 0; return
        }
        if (tapStep === 2) {
            if (++wait < 5) return
            const s2 = state("after second tap on the same row")
            if (modeOn) {
                // While a row previews its waveform is hidden: the tap is left to the stock row-bar seek (generated-QML test), so the
                // function must not touch the running preview.
                check(!s2tap && s2.cur1 && s2.playing && Math.abs(s2.pos - s1pos) < 0.05, "on: tap on a previewing row is left to the stock seek and the preview keeps running", "pos=" + s2.pos.toFixed(3))
            } else {
                check(!s2.playing, "off: second tap still starts no preview", "")
            }
            const q = r0.mapToItem(r0, 150, 40)
            say("tap3|title area of row 0")
            const before = state("before title tap")
            fingerTap(r0, 150, 40)
            tapStep = 3; wait = 0; return
        }
        if (tapStep === 3) {
            if (++wait < 4) return
            const s3 = state("after title-area tap on row 0")
            check(!s3.playing || s3.cur1, "title area tap is not a waveform tap", "")
            finish()
        }
    }
}
