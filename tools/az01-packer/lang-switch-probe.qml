// Sandbox only (doc-shots.sh DOC_SHOT_LANG_SWITCH=<from>:<to>), never shipped: loaded over QmlWarnings.qml in the sandbox /data.
// Engine starts with the <from> pack and lang=<from>. The probe opens the library (Playlists, the stock Demo device), then switches
// the language the way a DJ does: Settings > Device > Language, a real touch tap (QtTest TestEvent) on the <to> button. With no
// Engine restart it then walks the library views (Playlists, Prepare, Files, History, Search), the Settings page and the source
// screen, and names every text on screen that is still in another language than <to>: a text the pack's dictionaries know whose
// <to> spelling differs, or, for en and es, any CJK text. With <from> equal to <to> there is no switch (the run after a restart).
// Every text a scan sees is also listed (TXT): doc-shots.sh runs a fresh start in <to> too and lang_switch_compare.py fails the check
// when any view's texts differ between the two runs. STALE lines only help to read a failure.
// Lines are short "LANGSW-PROBE ..." records (Engine's logger cuts a message at about 120 characters). Shots: /tmp/probe-shots.
import QtQuick 2.12
import QtQuick.Window 2.2
import QtTest
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property string board: "@BOARD@"
    readonly property string from: "@FROM@"
    readonly property string to: "@TO@"
    readonly property var names: ({ "en": "English", "zh-Hans": "简体中文", "zh-Hant": "繁體中文", "es": "Español" })
    property int phase: 0
    property int wait: 0
    property int tick: 0
    property int stale: 0
    property int staleBefore: 0 // in the <from> language before the switch: a gap of that pack, not of the switch
    property int fails: 0
    property int shotIndex: 0
    property bool grabbing: false
    property bool switched: false
    property bool touched: false
    property string tapFrom: ""
    property int taps: 0
    property var mainItem: null
    property var dict: null
    property var fromDict: null
    property var views: []
    property int viewAt: 0

    TestEvent { id: ev }

    function say(text) { console.warn("LANGSW-PROBE " + text) }
    function kids(o) {
        const k = []
        if (o.children) for (let i = 0; i < o.children.length; i++) k.push(o.children[i])
        if (o.contentItem && k.indexOf(o.contentItem) < 0) k.push(o.contentItem)
        return k
    }
    function walk(o, seen, f) {
        if (!o || seen.has(o)) return
        seen.add(o)
        if (o.visible === false) return
        if (typeof o.opacity === "number" && o.opacity < 0.05) return
        f(o)
        for (const c of kids(o)) walk(c, seen, f)
    }
    function rootItem() {
        const w = probe.Window.window
        if (!w) return null
        return w.contentItem.parent || w.contentItem
    }
    function find(pred) {
        let hit = null
        walk(rootItem(), new Set(), function (o) { if (!hit && pred(o)) hit = o })
        return hit
    }
    function splashUnlocked() {
        const sc = PlanckGUI.views ? PlanckGUI.views.splashScreenController : null
        return !!(sc && sc.viewModel && sc.viewModel.isUnlocked)
    }
    function dismiss() {
        if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
        if (PlanckGUI.views.onBoardingController) {
            PlanckGUI.views.onBoardingController.close()
            if (typeof PlanckGUI.views.onBoardingController.onIgnoreOnBoarding === "function") PlanckGUI.views.onBoardingController.onIgnoreOnBoarding()
        }
        PlanckGUI.views.prompts.drop("StemsDownload")
        const nf = PlanckGUI.views.newFeaturePopupView
        if (nf && nf.visible) {
            if (PlanckGUI.views.newFeaturePopupNotifier) PlanckGUI.views.newFeaturePopupNotifier.close()
            if (typeof nf.onDismissed === "function") nf.onDismissed()
        }
    }
    function path(o) {
        const p = []
        for (let x = o; x && p.length < 4; x = x.parent) if (x.objectName) p.push(x.objectName)
        return p.join("<") || "-"
    }
    // A text on screen in another language than <to>.
    function wrong(t) {
        if (t === names["zh-Hans"] || t === names["zh-Hant"] || t === names.es || t === names.en) return false // the Language row's own choices
        const lang = switched || from === to ? to : from
        const d = lang === to ? dict : fromDict
        if (d && d[t] !== undefined && d[t] !== t) return true
        return (lang === "en" || lang === "es") && /[㐀-鿿＀-￯]/.test(t)
    }
    function scan(where) {
        const w = probe.Window.window
        const seen = {}
        let n = 0, bad = 0
        walk(rootItem(), new Set(), function (o) {
            if (typeof o.text !== "string" || !o.text || o.font === undefined || o.width <= 0 || o.height <= 0) return
            const p = o.mapToItem(null, 0, 0)
            if (p.x + o.width <= 0 || p.y + o.height <= 0 || p.x >= w.width || p.y >= w.height) return
            const t = o.text.replace(/\n/g, " ").trim()
            if (/^(上午|下午)?\s*\d{1,2}:\d{2}(:\d{2})?\s*([AaPp]\.?\s?[Mm]\.?)?$/.test(t)) return // the clock: not translated text, and it moves on
            const key = t + "@" + Math.round(p.x) + "," + Math.round(p.y)
            if (!t || seen[key]) return
            seen[key] = true
            n++
            say("TXT " + where + "|" + t.slice(0, 48))
            if (wrong(t)) {
                bad++
                const d = switched || from === to ? dict : fromDict
                say((switched || from === to ? "STALE " : "STALE-BEFORE ") + where + " | " + t.slice(0, 40) + " | " + (d && d[t] ? d[t].slice(0, 30) : "?") + " | " + path(o).slice(0, 40))
            }
        })
        if (switched || from === to) stale += bad
        else staleBefore += bad
        say("SCAN " + where + " texts=" + n + " stale=" + bad)
    }
    function shot(tag) {
        const w = probe.Window.window
        const name = "/tmp/probe-shots/" + ("0" + shotIndex++).slice(-2) + "-" + tag + ".png"
        grabbing = true
        w.contentItem.grabToImage(function (r) { r.saveToFile(name); probe.grabbing = false; probe.say("saved " + tag) })
    }

    // Library: the stock Demo device, as tap-preview-probe.qml opens it.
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
    function selectDemo() {
        const bsc = Planck.librarianController.browserSourceControllerPtr()
        for (let i = 0; i < connSources.count; i++) {
            const it = connSources.itemAt(i)
            if (it && (it.isDemo || /Demo/i.test(it.rowName))) { bsc.select(bsc.connectedSourceModel().index(i, 0)); return true }
        }
        const am = bsc.availableSourceModel()
        for (let i = 0; i < availSources.count; i++) {
            const it = availSources.itemAt(i)
            if (it && /Demo/i.test(it.rowName)) { bsc.select(am.index(i, 0)); return false }
        }
        return false
    }
    function showCollection(name) {
        const ssv = PlanckGUI.views.sourceScreenView
        if (ssv.visible) ssv.close()
        Planck.getProperty("/GUI/ShowBrowseView").translator.state = true
        Planck.getProperty("/Client/Librarian/Collections").translator.string = name
        if (name === CollectionNameCraylist) {
            const rootIndex = Planck.librarianController.devicesController.selectedDeviceCraylistRootModelIndex
            Planck.librarianController.craylistController.select(rootIndex, 1, true, false)
        }
    }

    // The Language row of Settings > Device and its button for <to>.
    function languageEntry() {
        return find(function (o) { return o.ids !== undefined && o.ids && o.ids.length === 4 && o.ids[1] === "zh-Hans" && typeof o.selected === "function" })
    }
    // The compact row's button for <to>, else (four choices do not fit) the spin box's - or + button one step towards <to>.
    function buttonFor(entry) {
        let hit = null
        walk(entry, new Set(), function (o) { if (!hit && o.objectName === "ListEntryButton" && o.modelData === names[to]) hit = o })
        if (hit) return hit
        const now = entry.ids.indexOf(mainItem.scLang), want = entry.ids.indexOf(to)
        const name = want < now ? "decButton" : "incButton"
        walk(entry, new Set(), function (o) { if (!hit && o.objectName === name && o.visible) hit = o })
        return hit
    }
    function scrollIntoView(item) {
        for (let f = item.parent; f; f = f.parent) {
            if (typeof f.contentY === "number" && typeof f.contentHeight === "number" && f.contentItem && f.height > 0) {
                const p = item.mapToItem(f.contentItem, 0, 0)
                const top = Math.max(f.originY || 0, Math.min(p.y - f.height / 3, (f.originY || 0) + f.contentHeight - f.height))
                f.contentY = top
                return
            }
        }
    }
    property var seq: null
    property var held: null
    Timer {
        id: releaseTimer
        interval: 120
        onTriggered: {
            probe.seq.release(0, probe.held, probe.held.width / 2, probe.held.height / 2)
            probe.seq.commit()
            probe.say("touch up on " + (probe.held.modelData || probe.held.objectName))
            probe.held = null
        }
    }
    function tap(item) {
        held = item
        seq = ev.touchEvent(item)
        seq.press(0, item, item.width / 2, item.height / 2)
        seq.commit()
        releaseTimer.start()
    }
    function consoleLang(tag) {
        const x = new XMLHttpRequest()
        x.onreadystatechange = function () {
            if (x.readyState !== 4) return
            let lang = "?"
            try { lang = JSON.parse(x.responseText).language } catch (e) {}
            probe.say("CONSOLE " + tag + " language=" + lang + " status=" + x.status)
        }
        x.open("GET", "http://127.0.0.1:8080/v1/enginex/ui")
        x.send()
    }

    Timer {
        id: timer
        interval: 500
        repeat: true
        running: true
        onTriggered: {
            if (probe.grabbing || probe.held) return
            probe.tick++
            try { probe.step() } catch (e) { probe.say("ERROR " + e); probe.fails++; probe.finish() }
        }
    }
    property bool finished: false
    function finish() {
        if (finished) return
        finished = true
        timer.running = false
        say("DONE switched=" + switched + " touched=" + touched + " lang=" + (mainItem ? mainItem.scLang : "none") + " stale=" + stale + " fails=" + fails + " before=" + staleBefore)
        probe.Window.window.contentItem.grabToImage(function (r) { r.saveToFile("/tmp/shot.png"); console.log("LANGSW-PROBE SHOT-SAVED") })
    }
    function step() {
        if (phase === 0) {
            if (!splashUnlocked() && ++wait < 240) return
            wait = 0
            phase = 10
            return
        }
        if (phase === 10) {
            dismiss()
            if (++wait < 8) return
            wait = 0
            mainItem = find(function (o) { return typeof o.scCall === "function" && typeof o.scLang === "string" && o.scDicts !== undefined })
            if (!mainItem) { say("FAIL no EngineX main item"); fails++; finish(); return }
            dict = JSON.parse(mainItem.scDicts[to] || "{}")
            fromDict = JSON.parse(mainItem.scDicts[from] || "{}")
            say("START board=" + board + " pack-lang=" + mainItem.scLang + " to=" + to)
            consoleLang("start")
            selectDemo()
            phase = 1
            return
        }
        if (phase === 1) {
            dismiss()
            if (!selectDemo() && ++wait < 30) return
            wait = 0
            showCollection(CollectionNameCraylist)
            phase = 2
            return
        }
        if (phase === 2) {
            if (++wait < 6) return
            wait = 0
            scan("before Playlists")
            shot("before-playlists")
            phase = 3
            return
        }
        if (phase === 3) {
            const cc = PlanckGUI.views.controlCenter
            cc.openTab(ControlCenterTabNameSettings)
            const bar = find(function (o) { return o.objectName === "ControlCenter_SubTabBar" })
            if (bar && bar.currentIndex !== 0) bar.currentIndex = 0
            const entry = languageEntry()
            if (!entry || cc.dragPosition < 0.99) { if (++wait > 40) { say("FAIL Language row not found"); fails++; finish() } return }
            scrollIntoView(entry)
            if (++wait < 3) return
            wait = 0
            shot("before-settings")
            phase = 4
            return
        }
        if (phase === 4) {
            if (from === to) { phase = 5; return } // the run after a restart: the same pages, nothing tapped
            const entry = languageEntry()
            const b = entry ? buttonFor(entry) : null
            if (!b) {
                // A row too narrow for four buttons shows a spin box: no touch target for the language itself.
                say("FAIL no " + names[to] + " button on the Language row")
                fails++
                finish()
                return
            }
            const p = b.mapToItem(null, b.width / 2, b.height / 2)
            say("TAP " + (b.objectName === "ListEntryButton" ? names[to] : b.objectName) + " at " + Math.round(p.x) + "," + Math.round(p.y) + " lang=" + mainItem.scLang)
            touched = true
            tapFrom = mainItem.scLang
            tap(b)
            phase = 5
            return
        }
        if (phase === 5) {
            if (mainItem.scLang !== to) {
                // A spin box steps one language per tap: tap again once the last one took effect.
                if (mainItem.scLang !== tapFrom && ++taps < 4) { wait = 0; phase = 4; return }
                if (++wait > 30) { say("FAIL scLang stayed " + mainItem.scLang); fails++; finish() }
                return
            }
            if (!switched && from !== to) { switched = true; wait = 0; say("SWITCHED scLang=" + mainItem.scLang) }
            if (++wait < 6) return
            wait = 0
            consoleLang("after")
            scan("Settings > Device")
            shot("after-settings")
            phase = 6
            return
        }
        if (phase === 6) {
            const cc = PlanckGUI.views.controlCenter
            if (cc.dragPosition > 0.05) { cc.close(); if (++wait < 20) return }
            wait = 0
            views = [["Playlists", CollectionNameCraylist], ["Prepare", CollectionNamePreparelist], ["Files", CollectionNameFiles],
                     ["History", CollectionNameHistory], ["Search", CollectionNameSearch]]
            viewAt = 0
            phase = 7
            return
        }
        if (phase === 7) {
            if (viewAt >= views.length) { phase = 8; return }
            const v = views[viewAt]
            if (wait === 0) showCollection(v[1])
            if (++wait < 6) return
            wait = 0
            scan("after " + v[0])
            shot("after-" + v[0].toLowerCase())
            viewAt++
            return
        }
        if (phase === 8) {
            const ssv = PlanckGUI.views.sourceScreenView
            if (wait === 0 && !ssv.visible) ssv.onQuickSourceButtonClicked()
            if (++wait < 6) return
            wait = 0
            scan("Sources")
            shot("after-sources")
            phase = 9
            return
        }
        if (phase === 9) finish()
    }
}
