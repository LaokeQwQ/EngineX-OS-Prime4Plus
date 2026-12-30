// Sandbox only (ui-monkey.sh), never shipped: loaded over QmlWarnings.qml (EmbeddedMain always creates it) in the sandbox /data.
// @MODE@ "tour" opens every page of the real Engine's screen one after the other, the same list with the stock UI and with
// the EngineX pack, so the QML warnings of the two runs can be compared. "monkey" then goes on with random real touches
// (QtTest's TestEvent: through the window, as the touch screen sends them), swipes, encoder turns and button properties,
// all drawn from @SEED@: the same seed plays the same list of actions. It works in episodes: close everything, check that the
// screen answers (a swipe down from the top edge must open the Control Center), open a page, @BURST@ random actions.
// Records are "UIMK <kind>|<field>|..." lines; ui_monkey_report.py reads them from the shim's log next to Qt's own messages.
import QtQuick 2.12
import QtQuick.Window 2.2
import QtQuick.Controls 2.12
import QtTest
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property string board: "@BOARD@"
    readonly property string ui: "@UI@"             // stock | enginex | ultra
    readonly property string mode: "@MODE@"         // tour | monkey | text | lang | air | repro | source | back | filter | usb | wait | drag | soak | storm (browse-storm.sh)
    readonly property int seconds: Number("@SECONDS@") || 180 // monkey time after the tour
    readonly property int burst: Number("@BURST@") || 25
    readonly property string onlyPages: "@PAGES@"   // comma-separated name prefixes; empty: all
    readonly property bool shots: "@SHOTS@" === "1"
    readonly property bool hasPack: ui !== "stock"
    readonly property bool skipTour: false          // the runner turns it on when it starts Engine again after a crash
    property int rng: Number("@SEED@") || 1
    property int stuck: 0
    property int dead: 0
    property int errors: 0
    property var languages: ["en", "zh-Hans", "zh-Hant", "es"]

    TestEvent { id: ev }

    function expect(ok, what) { if (!ok) say("FAIL|" + what) } // a finding
    function say(t) { console.warn("UIMK " + t) }
    function tr(path) { const p = Planck.getProperty(path); return p && p.translator ? p.translator : null }
    function setState(path, v) { const t = tr(path); if (t && t.state !== undefined && t.state !== v) t.state = v }
    function fire(path) {
        const t = tr(path)
        if (!t) return false
        if (typeof t.trigger === "function") t.trigger()
        else if (t.state !== undefined) t.state = !t.state
        else return false
        return true
    }
    function rand() { // mulberry32
        rng = (rng + 0x6D2B79F5) | 0
        let t = Math.imul(rng ^ (rng >>> 15), 1 | rng)
        t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
        return ((t ^ (t >>> 14)) >>> 0) / 4294967296
    }
    function irand(n) { return Math.floor(rand() * n) }
    function pick(a) { return a[irand(a.length)] }
    readonly property Item area: probe.Overlay.overlay || (probe.Window.window ? probe.Window.window.contentItem : null)

    function kids(o) {
        const k = []
        if (o.children) for (let i = 0; i < o.children.length; i++) k.push(o.children[i])
        if (o.contentItem && k.indexOf(o.contentItem) < 0) k.push(o.contentItem)
        return k
    }
    // Visible items below o, at most `limit` of them (a list-heavy page has tens of thousands).
    function scan(o, f, limit) {
        const todo = [o], seen = new Set()
        let n = 0
        while (todo.length && n < (limit || 60000)) {
            const x = todo.pop()
            if (!x || seen.has(x) || x.visible === false) continue
            seen.add(x); n++
            if (f(x) === true) return x
            for (const c of kids(x)) todo.push(c)
        }
        return null
    }
    // The whole window: the overlay (area) holds only popups and drawers, not the pages.
    function named(name, from) { return scan(from || (probe.Window.window ? probe.Window.window.contentItem : area), function (o) { return o.objectName === name && o.width > 0 }) }

    // ---- a queue of [label, ms before the next one, function, condition to wait for (up to 8 s)] ----------------------------------
    property var queue: []
    property double nextAt: 0
    property double condUntil: 0
    property var cond: null
    property string condName: ""
    function add(label, wait, fn, until, patience) { queue.push([label, wait, fn, until || null, patience || 8000]) }
    property int tick: 15  // ms between two looks at the queue, and at a condition
    property int look: 50
    property bool stepping: false
    Timer {
        interval: probe.tick; repeat: true; running: true
        onTriggered: {
            const now = Date.now()
            if (now < probe.nextAt) return
            if (probe.stepping && probe.mode === "storm" && probe.soakRounds) return // a touch lets other events run: not the next step
            if (probe.cond) {
                let ok = false
                try { ok = !!probe.cond() } catch (e) { ok = false }
                if (!ok && now < probe.condUntil) { probe.nextAt = now + probe.look; return }
                if (!ok) probe.say("TIMEOUT|" + probe.condName + (probe.soakRounds ? "|" + probe.lastAct + "|" + JSON.stringify(probe.stormState()) : ""))
                probe.cond = null
            }
            if (!probe.queue.length) { probe.more(); return }
            const s = probe.queue.shift()
            probe.stepping = true
            try { s[2]() } catch (e) { probe.errors++; probe.say("PROBE-ERROR|" + s[0] + "|" + e) }
            probe.stepping = false
            probe.nextAt = Date.now() + s[1]
            if (s[3]) { probe.cond = s[3]; probe.condName = s[0]; probe.condUntil = Date.now() + s[4] }
        }
    }

    // ---- touch ------------------------------------------------------------------------------------------------------------------------
    property var seq: null
    function press(item, x, y) { seq = ev.touchEvent(item); seq.press(0, item, x, y); seq.commit() }
    function move(item, x, y) { seq.move(0, item, x, y); seq.commit() }
    function release(item, x, y) { seq.release(0, item, x, y); seq.commit() }
    function qTap(x, y, hold) {
        add("press", hold || 60, function () { press(area, x, y) })
        add("release", 40, function () { release(area, x, y) })
    }
    function qSwipe(x0, y0, x1, y1, steps) {
        const n = steps || 6
        add("press", 16, function () { press(area, x0, y0) })
        for (let i = 1; i <= n; i++) {
            const x = x0 + (x1 - x0) * i / n, y = y0 + (y1 - y0) * i / n
            add("move", 16, function () { move(area, x, y) })
        }
        add("release", 60, function () { release(area, x1, y1) })
    }
    function qTapItem(find, what) { // find() runs when its turn comes
        let it = null, x = 0, y = 0
        add("find " + what, 1, function () {
            it = find()
            if (!it) { say("MISS|" + what); return }
            const p = it.mapToItem(area, it.width / 2, it.height / 2)
            x = p.x; y = p.y
            say("TAP|" + what + "|" + Math.round(x) + "," + Math.round(y))
        })
        add("press", 70, function () { if (it) press(area, x, y) })
        add("release", 350, function () { if (it) release(area, x, y) })
    }

    // ---- home: everything closed, as a DJ leaves a page --------------------------------------------------------------------------------
    readonly property var viewStates: ["/GUI/ShowWifiView", "/GUI/ShowTimeZoneView", "/GUI/MixerMenuShown", "/GUI/RecordingView", "/GUI/SoundSwitchView",
        "/GUI/FxViewEnabled", "/GUI/ShowTrackInfo", "/GUI/ShowRemoteDeckPicker", "/GUI/ShowLoadToDeckMenu", "/GUI/ShowBrowseView"]
    function startupViews() {
        const v = PlanckGUI.views
        if (v.outOfBoxUpdateScreenShowing) v.outOfBoxUpdateScreenShowing = false
        if (v.onBoardingController) {
            v.onBoardingController.close()
            if (typeof v.onBoardingController.onIgnoreOnBoarding === "function") v.onBoardingController.onIgnoreOnBoarding()
        }
        v.prompts.drop("StemsDownload")
        const nf = v.newFeaturePopupView
        if (nf && nf.visible) {
            if (v.newFeaturePopupNotifier) v.newFeaturePopupNotifier.close()
            if (typeof nf.onDismissed === "function") nf.onDismissed()
        }
    }
    function closeAll() {
        const v = PlanckGUI.views
        if (Qt.inputMethod.visible) Qt.inputMethod.hide()
        setState("/GUI/CloseDialogs", true)
        if (v.controlCenter.isOpen) v.controlCenter.close()
        if (v.sourceScreenView && v.sourceScreenView.visible) v.sourceScreenView.close()
        for (const p of viewStates) setState(p, false)
    }
    function dialogs() { // message boxes and prompts in front of everything (not the Control Center, a drawer)
        const out = []
        const f = root.foreground
        const take = function (c, popupOnly) {
            if (!c.visible || !(c.width > 0) || !(c.height > 0) || (popupOnly && !/^QQuickPopupItem/.test(String(c)))) return
            // A popup as wide as the screen is a dialog only while the screen says so (our sign-in page); the drawer never is.
            if (popupOnly && (c.width >= area.width * 0.98 && !root.messageBoxOpen || named("ControlCenterTabView", c))) return
            if (popupOnly && !scan(c, function (x) { return typeof x.clicked === "function" }, 3000)) return
            out.push(c)
        }
        if (f) for (let i = 0; i < f.children.length; i++) take(f.children[i], false)
        const o = probe.Overlay.overlay
        if (o) for (let i = 0; i < o.children.length; i++) take(o.children[i], true)
        return out
    }
    function describe(o) {
        const t = []
        scan(o, function (x) { if (typeof x.text === "string" && x.text && t.length < 6) t.push(x.text.replace(/\s+/g, " ").slice(0, 40)) }, 2000)
        return String(o).replace(/_QML.*/, "") + "/" + (o.objectName || "-") + " \"" + t.join(" / ") + "\""
    }
    function caption(x) { // of a button, or of the text next to a MouseArea
        if (x.text) return String(x.text)
        const t = x.parent ? kids(x.parent).find(function (k) { return typeof k.text === "string" && k.text }) : null
        return t ? t.text : ""
    }
    function dialogButton() { // Cancel / No / Close first, then every other button in turn
        const d = dialogs()
        if (!d.length) return null
        const b = [], first = /^(cancel|no|close|dismiss|later|not now|ok|取消|关闭|關閉|否|cerrar|cancelar|no)$/i
        const at = d[(d.length - 1 + homeTry) % d.length] // two at once: which one lies in front does not show in their order
        scan(at, function (x) { if (x !== at && typeof x.clicked === "function" && x.width > 0 && x.height > 0 && x.enabled) b.push(x) }, 3000)
        b.sort(function (p, q) { return (first.test(caption(q)) ? 1 : 0) - (first.test(caption(p)) ? 1 : 0) })
        return b.length ? b[Math.floor(homeTry / d.length) % b.length] : null
    }
    property int homeTry: 0
    property string homeSeen: ""
    function qHome(label) {
        add("home " + label, 350, function () { homeTry = 0; homeSeen = ""; closeAll() })
        for (let i = 0; i < (mode === "storm" ? 12 : 4); i++) { // a storm leaves several, one behind the other
            let it = null, x = 0, y = 0
            add("dialog", 1, function () {
                it = null
                const d = dialogs()
                if (!root.messageBoxOpen && !d.length) return
                const what = d.length + (d.length ? describe(d[d.length - 1]) : "")
                if (what !== homeSeen) { homeSeen = what; homeTry = 0 } // another dialog: its harmless button first again
                it = dialogButton()
                homeTry++
                say("DIALOG|" + label + "|" + (d.length ? describe(d[d.length - 1]) : "messageBoxOpen") + "|button=" + (it ? (caption(it) || it.objectName || "?") : "none"))
                if (it) { const p = it.mapToItem(area, it.width / 2, it.height / 2); x = p.x; y = p.y; press(area, x, y); nextGap = 70 }
            })
            add("dialog up", 1, function () { if (it) { release(area, x, y); nextGap = 450 } })
        }
        add("home check", 50, function () {
            closeAll()
            const d = dialogs()
            if (root.messageBoxOpen || d.length) { stuck++; say("STUCK|" + label + "|" + (d.length ? describe(d[d.length - 1]) : "messageBoxOpen")); shot("stuck-" + stuck) }
        })
    }
    property int nextGap: 0
    onNextGapChanged: if (nextGap > 0) { const g = nextGap; nextGap = 0; Qt.callLater(function () { probe.nextAt = Date.now() + g }) }
    // The screen answers: a swipe down from the top edge opens the Control Center (stock's own gesture).
    function qAlive(label, again, boxes) {
        let was = 0
        add("alive", 1, function () { was = PlanckGUI.views.controlCenter.isOpen ? 1 : 0 })
        qSwipe(area.width * 0.45, 4, area.width * 0.45, area.height * 0.7, 8)
        add("alive wait", 100, function () {}, function () { return PlanckGUI.views.controlCenter.isOpen })
        add("alive check", 10, function () {
            if (PlanckGUI.views.controlCenter.isOpen && !was) return
            // A message that came up meanwhile (a drive that went, a service that does not answer) takes the touch, as it should: it is answered first.
            const front = mode === "storm" ? dialogs() : [], answered = boxes || 0
            if (front.length && answered < 4) { say("BOX|" + label + "|" + describe(front[front.length - 1])); next(function () { qHome(label); qAlive(label, again, answered + 1) }); return }
            // A drawer that was still closing can stop half way under the finger; the next swipe has to open it.
            if (mode === "storm" && !again) { say("HALF|" + label); shot("half"); next(function () { add("half closed", 600, function () { closeAll() }); qAlive(label, true, answered) }); return }
            dead++
            say("DEAD|" + label + "|the swipe from the top edge did not open the Control Center (open before: " + was + ")|" + frontItems())
            shot("dead-" + dead)
        })
        add("alive close", 350, function () { closeAll() })
    }
    function frontItems() { // what lies on top, for a report
        const out = []
        const o = area
        if (o) for (let i = o.children.length - 1; i >= 0 && out.length < 6; i--) {
            const c = o.children[i]
            if (c.visible && c.width > 0 && c.height > 0 && c.opacity > 0) out.push(String(c).replace(/_QML.*|\(0x.*/, "") + "/" + (c.objectName || "-") + " " + Math.round(c.width) + "x" + Math.round(c.height))
        }
        return out.join("; ")
    }
    property int shotN: 0
    function shot(tag) {
        const f = "/tmp/uimk-shots/" + ("00" + shotN++).slice(-3) + "-" + tag.replace(/[^A-Za-z0-9._-]/g, "_") + ".png"
        probe.Window.window.contentItem.grabToImage(function (r) { r.saveToFile(f) })
    }

    // ---- the browse knob and BACK -----------------------------------------------------------------------------------------------------
    // Both act on what the screen has in front (/Qml/ControlFocus). A window that counts as open and has no place in ControlFocusNode's list takes them away
    // until it is closed with a finger: the official software has a dozen of those. Looked at all the time, before the next episode closes everything.
    function goes(name) { const p = Planck.getRedirectProperty("/Qml/ControlFocus/" + name); return p && p.path !== "/Qml/ControlFocus/" + name ? String(p.path) : "" }
    function knobState() {
        const v = PlanckGUI.views, m = v.prompts ? v.prompts.getView(planckQuickView.screenLocation) : null, f = tr("/Qml/ControlFocus/FocusArea")
        const cc = Planck.librarianController.currentCollectionController, d = tr("/Client/Librarian/DevicesController/CurrentDevice"), c = tr("/Client/Librarian/Collections")
        const e = typeof v.beatGridEditor === "function" ? v.beatGridEditor(planckQuickView.screenLocation) : null
        return {press: goes("Action"), back: goes("Back"), index: goes("Index"), browse: !!tr("/GUI/ShowBrowseView").state, area: f ? f.string : "", areas: f ? f.numEntries : 0, collection: c ? c.string : "",
            drive: d ? String(d.string).split("/").pop() : "", dialog: !!root.dialogOpen, children: root.foreground.children.length, fx: !!root.djFxSelectDialogOpen, box: !!(m && m.visible), grid: !!(e && e.isOpen),
            source: !!v.sourceScreenView.visible, center: !!v.controlCenter.isOpen, boarding: !!(v.onBoardingController && v.onBoardingController.onboardingScreenShown),
            focus: String(planckQuickView.activeFocusItem || "").replace(/_QML.*|\(0x.*/, "")}
    }
    function knobFault(k) { // "" while each of the two does something, or something in front says what they are for
        if (k.box || k.center || k.source || k.boarding || dialogs().length || Qt.inputMethod.visible) return ""
        if (!k.back) return "BACK goes nowhere"
        if (k.dialog) return "" // the press has nothing to take on a window like Track Info, and the list behind it is not meant to be reached
        if (k.browse && !k.press && k.area !== "SearchField") return "the knob's press goes nowhere"
        if (k.browse && k.areas < 2 && swipeRows().length) return "the list on the screen can not be reached"
        return ""
    }
    Timer {
        interval: 300; repeat: true; running: probe.mode === "monkey"
        property string last: ""
        property double since: 0
        onTriggered: {
            let k = null, fault = ""
            try { k = probe.knobState(); fault = probe.knobFault(k) } catch (e) { fault = "" + e }
            const now = fault ? fault + "|" + JSON.stringify(k) : ""
            if (now !== last) { last = now; since = Date.now(); return }
            if (!now || !since || Date.now() - since < 2500) return
            since = 0 // said once
            probe.say("KNOB|" + probe.episode + "|" + now)
            probe.shot("knob-" + probe.episode)
        }
    }

    // ---- pages --------------------------------------------------------------------------------------------------------------------------
    Repeater {
        id: availSources
        model: Planck.librarianController ? Planck.librarianController.browserSourceControllerPtr().availableSourceModel() : null
        delegate: Item { property string rowName: String(model.name || "") }
    }
    Repeater {
        id: connSources
        model: Planck.librarianController ? Planck.librarianController.browserSourceControllerPtr().connectedSourceModel() : null
        delegate: Item { property string rowName: String(model.name || ""); property bool isDemo: !!model.isDemoDevice }
    }
    function selectDemo() {
        const bsc = Planck.librarianController.browserSourceControllerPtr()
        for (let i = 0; i < connSources.count; i++) {
            const it = connSources.itemAt(i)
            if (it && (it.isDemo || /Demo/i.test(it.rowName))) { bsc.select(bsc.connectedSourceModel().index(i, 0)); return true }
        }
        for (let i = 0; i < availSources.count; i++) {
            const it = availSources.itemAt(i)
            if (it && /Demo/i.test(it.rowName)) { bsc.select(bsc.availableSourceModel().index(i, 0)); return false }
        }
        return false
    }
    function browse(collection) {
        const ssv = PlanckGUI.views.sourceScreenView
        if (ssv && ssv.visible) ssv.close()
        setState("/GUI/ShowBrowseView", true)
        tr("/Client/Librarian/Collections").string = collection
        if (collection === CollectionNameCraylist)
            Planck.librarianController.craylistController.select(Planck.librarianController.devicesController.selectedDeviceCraylistRootModelIndex, 1, true, false)
    }
    function subTabBar() { return named("ControlCenter_SubTabBar") }
    function ccPage(tab, sub) {
        const cc = PlanckGUI.views.controlCenter
        cc.openTab(tab)
        if (sub >= 0) { const b = subTabBar(); if (b && b.currentIndex !== sub && sub < (b.count || 99)) b.currentIndex = sub }
    }
    function deckView(n, waves) {
        const p = PlanckGUI.views.performanceViewController
        const dc = p && p.deckController, wc = p && p.waveformController
        if (dc && dc.deckCountSetting) dc.deckCountSetting.setCurrentIndex(n)
        if (wc && wc.waveformCountSetting) wc.waveformCountSetting.setCurrentIndex(waves)
    }
    function step(setting) { // the next choice of a stock view setting
        if (!setting || !setting.settingNames) return
        const n = setting.settingNames.length, i = setting.currentIndex
        if (n > 1) setting.setCurrentIndex(((i >= 0 ? i : 0) + 1) % n)
    }
    function load(deck, n) {
        const t = tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + deck)
        if (t) t.url = "file:///data/music/uimk-" + n + ".wav"
    }
    function loaded(deck) { const t = tr("/Engine/Deck" + deck + "/Track/SongLoaded"); return !!(t && t.state) }
    readonly property int decks: Config.audio.numberOfDecks === 4 ? 4 : 2
    function select(index) { // a row of the current list, as the encoder does
        const c = Planck.librarianController.currentCollectionController
        const t = c ? tr("/Client/Librarian/" + c.who() + "/CurrentIndex") : null
        if (t) t.unnormalized = index
    }
    property var pages: []
    function page(name, fn, scroll) { pages.push({ name: name, open: fn, scroll: scroll || 0 }) }
    function buildPages() {
        const cc = [[ControlCenterTabNameControlCenter, "cc", 1], [ControlCenterTabNameLayout, "layout", 1], [ControlCenterTabNameUserProfile, "profile", 6], [ControlCenterTabNameSettings, "settings", 7]]
        page("main", function () {})
        for (const t of cc)
            for (let s = 0; s < t[2]; s++) {
                const tab = t[0], sub = t[2] > 1 ? s : -1
                page(t[1] + (t[2] > 1 ? "." + s : ""), function () { ccPage(tab, sub) }, 3)
            }
        page("sources", function () { const v = PlanckGUI.views.sourceScreenView; if (!v.visible) v.onQuickSourceButtonClicked() })
        page("sources.expanded", function () { const v = PlanckGUI.views.sourceScreenView; if (!v.visible) v.onQuickSourceButtonClicked(); if (!v.expanded) v.onExpandButtonClicked() }, 1)
        page("browse.demo", function () { selectDemo(); browse(CollectionNameCraylist) }, 1)
        page("browse.playlists", function () { browse(CollectionNameCraylist) }, 1)
        page("browse.files", function () { browse(CollectionNameFiles) }, 1)
        page("browse.prepare", function () { browse(CollectionNamePreparelist) })
        page("browse.history", function () { browse(CollectionNameHistory) }, 1)
        page("browse.search", function () { browse(CollectionNameSearch) })
        page("browse.trackinfo", function () { browse(CollectionNameCraylist); select(0); fire("/GUI/Scripted/ShowTrackInfo"); setState("/GUI/ShowTrackInfo", true) })
        page("deck.trackinfo", function () { PlanckGUI.views.trackInfoViewController.openTrackInfoForDeckId(1); setState("/GUI/ShowTrackInfo", true) })
        page("wifi", function () { setState("/GUI/ShowWifiView", true) })
        page("bluetooth", function () { if (PlanckGUI.views.bluetoothSelect) PlanckGUI.views.bluetoothSelect.show() })
        page("timezone", function () { setState("/GUI/ShowTimeZoneView", true) }, 1)
        page("mixermenu", function () { setState("/GUI/MixerMenuShown", true) })
        page("recording", function () { setState("/GUI/RecordingView", true) })
        page("touchfx", function () { setState("/GUI/TouchFxViewEnabled", !tr("/GUI/TouchFxViewEnabled").state) })
        page("soundswitch", function () { setState("/GUI/SoundSwitchView", true) })
        page("fxview", function () { setState("/GUI/FxViewEnabled", true) })
        page("padsview", function () { const t = tr("/GUI/PadsViewEnabled"); if (t) t.state = !t.state })
        for (let u = 1; u <= 2; u++) {
            const unit = u
            page("djfx" + u, function () { fire("/GUI/Views/DJFxView" + unit + "/Select"); const s = tr("/Engine/Mixer/DJFxUnit" + unit + "/Selecting"); if (s) s.state = true })
        }
        page("gridedit", function () { setState("/GUI/TrackDeckEditBPM1", true) })
        page("loadmenu", function () { setState("/GUI/ShowLoadToDeckMenu", true) })
        for (let d = 0; d < 2; d++) for (let w = 0; w < 2; w++) {
            const dd = d, ww = w
            page("view." + (d ? 4 : 2) + "decks." + (w ? 4 : 2) + "waves", function () { deckView(dd, ww) })
        }
        const pv = function () { return PlanckGUI.views.performanceViewController }
        for (let i = 0; i < 3; i++) page("view.style" + i, function () { step(pv().deckController.deckStyleSetting) })
        for (let i = 0; i < 3; i++) page("view.layout" + i, function () { const c = pv().layoutController; if (c) step(c.layoutSetting) })
        for (let i = 0; i < 2; i++) page("view.orientation" + i, function () { step(pv().waveformController.waveformOrientationSetting) })
        page("view.swap", function () { step(pv().deckController.deckSwapSetting) })
        page("view.swap-back", function () { step(pv().deckController.deckSwapSetting) })
        // Each write is a page of its own, last in the tour and never in the monkey, and only where the board has a layer control.
        if (layerControls) page("layer.on", function () { setState("/GUI/ShowLayerB", true) })
        for (const s of layerControls ? ["Deck", "DeckLeft", "DeckRight"] : []) for (const v of ["B", "A"]) {
            const path = "/GUI/Decks/" + s + "/Layer", want = v
            page("layer." + s + "." + v, function () {
                const l = tr(path)
                say("LAYER|" + path + "|" + (l ? "entries=" + (l.entries ? Array.prototype.join.call(l.entries, ",") : "-") + "|index=" + l.index + "|string=" + l.string : "none"))
                if (l) l.string = want
            })
        }
        if (layerControls) page("layer.off", function () { setState("/GUI/ShowLayerB", false) })
        const want = onlyPages ? onlyPages.split(",") : []
        if (want.length) pages = pages.filter(function (p) { return want.some(function (w) { return p.name.indexOf(w) === 0 }) })
    }
    function qScroll(p) { // to the end of the page: by a finger in a list, directly in the Control Center (a swipe up closes it)
        if (!/^(cc|layout|profile|settings)/.test(p.name)) qSwipe(area.width * 0.35, area.height * 0.75, area.width * 0.35, area.height * 0.25, 5)
        else add("scroll", 50, function () {
            const f = PlanckGUI.views.controlCenter.currentFlickable
            if (f && f.contentHeight > f.height) f.contentY = Math.min(f.contentHeight - f.height, f.contentY + f.height * 0.8)
        })
        add("scrolled", 250, function () {})
    }
    function qPage(p, label) {
        add("page " + p.name, 900, function () { say("PAGE|" + label + "|" + p.name); p.open() })
    }
    function setLang(lang) { if (hasPack && typeof root.scCall === "function") { say("LANG|" + lang); root.scCall("lang=" + lang) } }

    // ---- tour ---------------------------------------------------------------------------------------------------------------------------
    property bool prepared: false
    property bool toured: false
    property double monkeyEnd: 0
    property int episode: 0
    function splashUnlocked() {
        const sc = PlanckGUI.views ? PlanckGUI.views.splashScreenController : null
        return !!(sc && sc.viewModel && sc.viewModel.isUnlocked)
    }
    function prepare() {
        prepared = true
        add("start", 500, function () {}, splashUnlocked)
        for (let i = 0; i < 4; i++) add("startup views", 700, startupViews)
        add("built", 100, function () {
            buildPages()
            say("START|" + board + "|" + ui + "|" + mode + "|seed=@SEED@|" + Config.device.name + "|decks=" + decks + "|area=" + Math.round(area.width) + "x" + Math.round(area.height) + "|pages=" + pages.length + "|pack=" + (typeof root.scCall === "function"))
        })
        qHome("start")
        add("demo source", 500, function () { selectDemo() })
        for (let d = 1; d <= 4; d++) {
            const deck = d
            add("load " + d, 300, function () { if (deck <= decks) load(deck, deck) }, function () { return deck > decks || loaded(deck) })
        }
        add("loads", 1000, function () { let s = ""; for (let d = 1; d <= decks; d++) s += loaded(d) ? 1 : 0; say("LOADED|" + s) })
        add("play 1", 200, function () { setState("/Engine/Deck1/Play", true); fire("/Engine/Deck1/PlayPause") })
    }
    function trackInfoSteps() {
        // The Track Info page's own fields (#520, PR #523): open each, type on the on-screen keyboard, Done; change the song meanwhile.
        const p = pages.find(function (x) { return x.name === "deck.trackinfo" })
        if (!p) return
        qHome("trackinfo.song"); qPage(p, "tour")
        add("next song", 1200, function () { load(1, 3) })
        add("still open?", 10, function () { say("TRACKINFO|song changed|open=" + !!named("Browser_TrackList_TrackInfo")) })
        for (const f of ["Comment", "Genre", "Label"]) {
            qHome("trackinfo." + f)
            qPage(p, "tour")
            if (!hasPack) continue
            qTapItem(function () { return named("TrackInfo_Edit" + f) }, "TrackInfo_Edit" + f)
            let typed = "", track = ""
            const info = function () { return named("Browser_TrackList_TrackInfo") }
            const songId = function () { return ["TrackUri", "TrackNetworkPath"].map(function (n) { const t = tr("/Engine/Deck1/Track/" + n); return t ? String(t.string || "") : "" }).join(" ").trim().split("/").pop() }
            add("keyboard", 700, function () {
                track = songId()
                const d = named("TrackInfo_MetadataDialog")
                if (d) d.field.text = ""
                expect(!!d && Qt.inputMethod.visible, "Track Info " + f + ": the keyboard did not open (dialog " + !!d + ")")
            })
            for (let i = 0; i < 4; i++) qTap(area.width * (0.12 + 0.2 * i), area.height * 0.72)
            add("typed", 100, function () {
                const d = named("TrackInfo_MetadataDialog")
                Qt.inputMethod.commit()
                typed = d ? String(d.field.text) : ""
                expect(typed.length > 0, "Track Info " + f + ": the keys typed nothing")
                if (shots) shot("trackinfo-" + f)
            })
            if (f === "Genre") add("song changes", 1200, function () { load(1, 2) }, function () { return loaded(1) && songId() !== track })
            qTapItem(function () { return named("TextInputLayoutAcceptButton") }, "Done")
            add("saved", 900, function () {})
            add("saved?", 100, function () {
                const i = info()
                say("TRACKINFO|" + f + "|typed=" + typed + "|open=" + !!i + "|value=" + (i ? i["sc" + f] : "") + "|status=" + (i ? i.scMetadataStatus : "") + "|song " + track + ">" + songId())
                expect(!named("TrackInfo_MetadataDialog"), "Track Info " + f + ": Done did not close the keyboard page")
                if (f !== "Genre") expect(i && i["sc" + f] === typed, "Track Info " + f + ": the typed text is not shown")
                else expect(!i || i.scGenre !== typed, "Track Info Genre: text typed for the last song landed on the new one")
            })
        }
    }
    // The swipe actions of every row in the list on screen: the runner gives the Demo list two streamed rows. ui_monkey_report.py
    // compares them, so an action stock offers and the pack loses is a finding (#513: the pack hands Engine a filtered list there).
    function swipeRows() {
        const out = []
        scan(probe.Window.window.contentItem, function (x) { if (x.objectName === "EmbeddedTracklistRowDelegate") out.push(x) })
        return out
    }
    // Engine makes a row's swipe action when a finger starts it; until then the property holds a Component.
    function swipeAction(row, side) {
        const a = row[side]
        if (a && a.actionLabels !== undefined) return a
        if (a && typeof a.createObject === "function") return a.createObject(row, { trackLoadPossible: true, rowIndex: row.index })
        return null
    }
    function raw(list) { const out = []; for (let i = 0; i < (list ? list.length : 0); i++) out.push(String(list[i].display.label)); return out.join(",") }
    // Every effect of both Beat FX units, the EngineX (PX) ones after stock's own (#518), with the unit's view open.
    function fxUnits() { return (hasPack && root.scFxControllers ? root.scFxControllers : []).filter(function (c) { return c && c.scFxEnabled && c.scFxNames && c.scFxNames.length }) }
    function fxSteps() {
        for (let u = 1; u <= 2; u++) {
            const p = pages.find(function (x) { return x.name === "djfx" + u }), unit = u - 1
            if (!p || !hasPack) continue
            qHome("fx" + u); qPage(p, "fx")
            for (let i = 0; i < 40; i++) {
                const n = i
                add("fx", 1, function () { const c = fxUnits()[unit]; if (c && n < c.scFxNames.length) { c.scFxIndex = n; nextGap = 160 } })
            }
            add("fx done", 200, function () {
                const c = fxUnits()[unit]
                say("FX|" + (unit + 1) + "|" + (c ? c.scFxNames.length + " effects, last " + c.scFxNames[c.scFxNames.length - 1] + ", index " + c.scFxIndex : "no EngineX selector on this board"))
                if (shots) shot("fx" + (unit + 1) + "-last")
                if (c) c.scFxIndex = 0
            })
        }
    }
    function swipeSteps() {
        const p = pages.find(function (x) { return x.name === "browse.demo" })
        if (!p) return
        qHome("swipe"); qPage(p, "swipe")
        add("rows", 200, function () {}, function () { return swipeRows().length > 1 })
        add("swipe actions", 200, function () {
            const rows = swipeRows()
            expect(rows.length > 1, "the Demo list has no rows to swipe")
            for (const r of rows) {
                const m = r.modelData || {}, l = swipeAction(r, "swipeLeftAction"), q = swipeAction(r, "swipeRightAction")
                expect(l && q, "a row's swipe actions could not be read: " + r.swipeLeftAction)
                if (!l || !q) continue
                const what = "SWIPE|" + String(m.song || m.title || r.index) + "|" + (r.isStreamingTrack || r.streamingProviderName ? "streamed" : "local")
                say(what + "|left|" + raw(l.leftActions) + "|shown=" + l.actionLabels.join(","))
                say(what + "|right|" + raw(q.rightActions) + "|shown=" + q.actionLabels.join(","))
            }
        })
        for (const dir of [1, -1]) { // a finger holds the streamed row half open, for the picture
            let x = 0, y = 0
            add("row", 60, function () {
                const r = swipeRows().find(function (r) { return r.isStreamingTrack || r.streamingProviderName })
                if (!r) { say("MISS|streamed row"); return }
                const q = r.mapToItem(area, r.width * (dir > 0 ? 0.2 : 0.8), r.height / 2)
                x = q.x; y = q.y; press(area, x, y)
            })
            for (let i = 1; i <= 10; i++) add("move", 30, function () { if (y) move(area, x + dir * i * area.width * 0.045, y) })
            add("held", 500, function () { if (y && shots) shot("swipe-streamed-" + (dir > 0 ? "right" : "left")) })
            add("release", 900, function () { if (y) release(area, x + dir * area.width * 0.45, y) })
            qHome("swiped"); qPage(p, "swipe")
        }
    }
    // The sliders of EngineX's own settings (#493) with a finger on their step buttons: a tap is one step, a finger that stays counts on
    // until it leaves, and a swipe that begins on a button scrolls the page and changes nothing.
    function sliderSteps() {
        if (!hasPack || typeof root.scCall !== "function") return
        const list = pages.filter(function (p) { return /^settings/.test(p.name) })
        if (!list.length) return
        add("sliders on", 1500, function () { for (const q of ["outputEq=1", "micFx=reverb"]) root.scCall(q) })
        for (const page of list) {
            const p = page
            qHome("sliders." + p.name); qPage(p, "sliders")
            add("slider rows", 10, function () {
                const rows = []
                scan(topLayer(), function (x) { if (x.objectName === "EngineX_SliderSteps" && x.visible) rows.push(x) })
                next(function () { for (const r of rows) sliderRow(p.name, r) })
            })
        }
        add("sliders off", 700, function () { for (const q of ["outputEq=0", "micFx=off"]) root.scCall(q) })
    }
    function sliderRow(page, row) {
        const entry = row.parent.parent, name = String(entry.text), lo = entry.from, hi = entry.to
        const button = function (n) { return named(n, row) }
        let v0 = 0, was = 0, at = null
        const value = function () { return entry.sliderValue }
        const touch = function (n) { const b = button(n), q = b.mapToItem(area, b.width / 2, b.height / 2); at = { x: q.x, y: q.y }; press(area, at.x, at.y) }
        const tap = function (n) {
            add("press", 60, function () { touch(n) })
            add("release", 120, function () { release(area, at.x, at.y) })
        }
        add("into view", 300, function () {
            const f = flick()
            if (f) f.contentY = Math.max(f.originY, Math.min(f.contentHeight - f.height, row.mapToItem(f.contentItem, 0, 0).y - f.height / 2))
        })
        add("from", 1, function () { v0 = value() })
        for (let i = 0; i < 3; i++) tap("EngineX_StepUp")
        add("up?", 1, function () { expect(value() === Math.min(hi, v0 + 3), name + ": three taps on + went from " + v0 + " to " + value()); was = value() })
        tap("EngineX_StepDown")
        add("down?", 1, function () { expect(value() === was - 1, name + ": a tap on - went from " + was + " to " + value()); was = value() })
        add("hold", 1300, function () { touch("EngineX_StepUp") })
        add("held", 500, function () { release(area, at.x, at.y); say("SLIDER|" + page + "|" + name + "|from " + v0 + ", held to " + value() + "|slider=" + Math.round(entry.scSliderWidth)); expect(value() >= Math.min(hi, was + 5), name + ": a finger that stayed on + went only from " + was + " to " + value()); was = value() })
        add("let go?", shots ? 350 : 1, function () { expect(value() === was, name + ": it went on counting without a finger, from " + was + " to " + value()); if (shots) shot("slider-" + name) })
        add("swipe", 30, function () { touch("EngineX_StepDown") })
        for (let i = 1; i <= 8; i++) { const n = i; add("move", 20, function () { move(area, at.x, at.y + n * 14) }) } // down: a swipe up closes the Control Center
        add("swiped", 900, function () { release(area, at.x, at.y + 112) })
        add("swiped?", 1, function () { expect(value() === was, name + ": scrolling the page from a button changed it from " + was + " to " + value()) })
    }
    function tour() {
        toured = true
        if (skipTour) { add("no tour", 1, function () { monkeyEnd = Date.now() + seconds * 1000 }); return }
        tourPages(pages.filter(function (p) { return !/^layer/.test(p.name) }))
        trackInfoSteps()
        fxSteps()
        swipeSteps()
        sliderSteps()
        tourPages(pages.filter(function (p) { return /^layer/.test(p.name) }))
        qHome("tour end")
        qAlive("tour end")
        add("tour done", 200, function () { say("TOUR-DONE|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors); monkeyEnd = Date.now() + seconds * 1000 })
    }
    function tourPages(list) {
        for (let i = 0; i < list.length; i++) {
            const p = list[i]
            qHome(p.name)
            qPage(p, "tour")
            if (shots) add("shot", 350, function () { shot(p.name) })
            for (let s = 0; s < p.scroll; s++) qScroll(p)
            if (p.scroll && shots) add("shot", 350, function () { shot(p.name + "-end") })
            if (hasPack && /^(settings\.0|browse\.demo|deck\.trackinfo|cc$|layout|main)/.test(p.name)) {
                const l = languages[1 + i % 3]
                add("lang", 1500, function () { setLang(l) })
                add("lang back", 1500, function () { setLang("en") })
            }
        }
    }

    // ---- text: the pages EngineX added or changed, in every language -----------------------------------------------------------
    // Each screenful is a picture and one TEXT line per visible text (where it is painted, whether Qt cut it); the report lists
    // text that is cut, spills out, lies on other text or is still English in another language.
    function flick() { return PlanckGUI.views.controlCenter.isOpen ? PlanckGUI.views.controlCenter.currentFlickable : null }
    function painted(x) { // the rectangle the glyphs cover, in screen coordinates, or null when a finger cannot see them
        let op = 1
        for (let p = x; p; p = p.parent) op *= p.visible === false ? 0 : p.opacity
        if (op < 0.2) return null
        const w = x.paintedWidth, h = x.paintedHeight
        const dx = x.effectiveHorizontalAlignment === Text.AlignHCenter ? (x.width - w) / 2 : x.effectiveHorizontalAlignment === Text.AlignRight ? x.width - w : (x.leftPadding || 0)
        const dy = x.verticalAlignment === Text.AlignVCenter ? (x.height - h) / 2 : x.verticalAlignment === Text.AlignBottom ? x.height - h : (x.topPadding || 0)
        const q = x.mapToItem(area, dx, dy)
        const cx = x.mapToItem(area, dx + Math.min(w, x.width) / 2, dy + h / 2)
        if (cx.x < 0 || cx.x > area.width || cx.y < 0 || cx.y > area.height) return null
        for (let p = x.parent; p; p = p.parent) if (p.clip) {
            const c = p.mapFromItem(area, cx.x, cx.y)
            if (c.x < 0 || c.x > p.width || c.y < 0 || c.y > p.height) return null
        }
        return [Math.round(q.x), Math.round(q.y), Math.round(w), Math.round(h), Math.round(x.width)]
    }
    function topLayer() { // the open dialog, else the Control Center's page, else the whole window
        const d = dialogs()
        if (d.length) return d[d.length - 1]
        let f = flick()
        while (f && f.parent && f.width < area.width * 0.95) f = f.parent
        return f || (probe.Window.window ? probe.Window.window.contentItem : area)
    }
    function dumpText(where) {
        let n = 0
        scan(topLayer(), function (x) {
            if (typeof x.text !== "string" || !x.text || x.paintedWidth === undefined || !(x.width > 0) || !(x.paintedWidth > 0)) return
            const r = painted(x)
            if (!r) return
            n++
            say("TEXT|" + where + "|" + r.join("|") + "|" + (x.truncated ? 1 : 0) + "|" + x.text.replace(/<[^>]*>/g, " ").replace(/[|\s]+/g, " ").trim().slice(0, 240))
        })
        say("SCREEN|" + where + "|" + n)
    }
    function qScreen(where) {
        add("settle", 250, function () {})
        add("dump " + where, 30, function () { dumpText(where) })
        add("shot " + where, 400, function () { shot(where) })
    }
    // Steps added by a running step go in front of the ones already queued, so a page takes only the steps it needs.
    function next(fill) { const rest = queue; queue = []; fill(); queue = queue.concat(rest) }
    function down(name, n) { // the next screenful, while there is one
        const f = flick()
        if (n >= 14 || !f || f.contentHeight <= f.height || f.contentY >= f.contentHeight - f.height - 2) return
        next(function () {
            add("down", 100, function () { f.contentY = Math.min(f.contentHeight - f.height, f.contentY + f.height * 0.85) })
            qScreen(name + "." + n)
            add("more", 10, function () { down(name, n + 1) })
        })
    }
    function qWholePage(name) { // screen by screen to the end
        // A page comes back where it was left: without this the later languages only saw the last screenful.
        add("top", 150, function () { const f = flick(); if (f) f.contentY = f.originY })
        qScreen(name + ".0")
        add("more", 10, function () { down(name, 1) })
    }
    // The dialogs EngineX puts up itself, by the functions that put them up.
    readonly property var textDialogs: [
        ["modsoff", function () { root.scModsOffTold = false; root.scModsOffCheck({modsOff: true}) }],
        ["copy-preview", function () { root.scCopyConfirm({native: ["a", "b"], ui: ["c"], skippedNative: ["TrackSpeed"], skippedUI: []}, false, false) }],
        ["copy-undo", function () { root.scCopyConfirm(null, true, false) }],
        ["copy-allow", function () { root.scCopySourcePrompt({token: "uimk", peer: "192.0.2.7"}) }],
        ["copy-approve", function () { root.scCopyNotice(root.scT("Approve the request on the source deck")) }],
        ["update-failed", function () { root.scUpdateFailed("Checking GitHub…") }]
    ]
    function textSteps() {
        const want = pages.filter(function (p) { return /^(main$|cc$|cc\.|layout|profile|settings|browse\.(demo|playlists|history|search)|deck\.trackinfo|sources)/.test(p.name) })
        add("extras", 800, function () { for (const q of ["analyzePlaylist=1", "outputEq=1", "micFx=echo", "dvsDeck1=auto", "autoTracklist=1"]) if (typeof root.scCall === "function") root.scCall(q) })
        add("extras on", 1500, function () {})
        for (const l of languages) {
            const lang = l
            add("lang", 4000, function () { setLang(lang) })
            for (const p of want) {
                qHome(lang + "." + p.name)
                qPage(p, lang)
                // A row's choices are all on the row, so the page shows them; a finger on one would change the setting (the
                // Language row switched the rest of the run to Spanish).
                if (/^(cc|layout|profile|settings)/.test(p.name)) qWholePage(lang + "." + p.name)
                else qScreen(lang + "." + p.name + ".0")
            }
            for (const d of textDialogs) {
                const name = d[0], open = d[1]
                qHome(lang + "." + name)
                add("dialog " + name, 900, function () { say("PAGE|" + lang + "|" + name); open() })
                qScreen(lang + "." + name + ".0")
            }
        }
        add("lang end", 1500, function () { setLang("en") })
        qHome("text end")
        add("tour done", 200, function () { say("TOUR-DONE|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors) })
    }

    // ---- lang: the four languages forty times over, for memory a language change does not give back -------------------------
    function langSteps() {
        for (let i = 1; i <= 40; i++) {
            const n = i
            add("lang", 3000, function () { say("PAGE|lang|" + n); setLang(languages[n % 4]) })
        }
        qHome("lang end")
        add("tour done", 200, function () { say("TOUR-DONE|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors) })
    }

    // ---- air: is a playing deck heard on the master, and does the Live Stream take its title (#531) ------------------------
    function readings(path) { const t = tr(path); return t ? t.value + "/" + t.unnormalized : "missing" }
    function state(path) { const t = tr(path); return t ? (t.state !== undefined ? t.state : t.string) : "missing" }
    function air(what) {
        say("AIR|" + what + "|play=" + state("/Engine/Deck1/PlayState") + "|line=" + state("/Engine/Mixer/Channel1/Line")
            + "|fader=" + readings("/Engine/Mixer/Channel1/Volume/Level") + "|xfader=" + readings("/Engine/Mixer/CrossfaderPosition")
            + "|post=" + readings("/Engine/Mixer/Channel1/Crossfader/PostCrossfadeLevel")
            + "|audible=" + (typeof root.scDeckAudibleOnMaster === "function" ? root.scDeckAudibleOnMaster(1) : "no function"))
    }
    function qSet(path, values) { // as the panel reports a moved control; Engine works out the gains when it moves
        for (const v of values) {
            const value = v
            add("set", 120, function () { const t = tr("/Engine/Mixer/" + path); if (t) t.value = value })
        }
    }
    function stopped() { const t = tr("/Engine/Deck1/PlayState"); return !!t && !t.state }
    function qPlay() { // the Play property as at the start of the run, the button if that did not take
        add("play off", 150, function () { if (stopped()) setState("/Engine/Deck1/Play", false) })
        add("play on", 900, function () { if (stopped()) setState("/Engine/Deck1/Play", true) })
        add("play button", 900, function () { if (stopped()) fire("/Engine/Deck1/PlayPause") })
    }
    property string liveTitle: ""
    function broadcast(method, body, what) {
        const x = new XMLHttpRequest()
        x.onreadystatechange = function () {
            if (x.readyState !== 4 || !what) return
            let v = {}
            try { v = JSON.parse(x.responseText) } catch (e) {}
            say("LIVE|" + what + "|status=" + x.status + "|enabled=" + v.enabled + "|currentTrack=" + (v.currentTrack || "") + "|song=" + state("/Engine/Deck1/Track/SongName")
                + "|play=" + state("/Engine/Deck1/PlayState") + "|audible=" + (typeof root.scDeckAudibleOnMaster === "function" ? root.scDeckAudibleOnMaster(1) : "?") + "|deckSaid=" + root.scLastBroadcastTrack)
        }
        x.open(method, "http://127.0.0.1:8080/v1/enginex/broadcast")
        x.send(body ? JSON.stringify(body) : undefined)
    }
    function qLive(what) {
        add("live " + what, 7000, function () {})
        add("read " + what, 600, function () { broadcast("GET", null, what) })
    }
    function airSteps() {
        qPlay()
        add("as booted", 100, function () { air("as booted") })
        qSet("Channel1/Volume/Level", [0, 1])
        qSet("CrossfaderPosition", [0, 1, 0.5])
        add("a", 500, function () { air("fader up, crossfader middle") })
        qSet("Channel1/Volume/Level", [0])
        add("b", 500, function () { air("fader down") })
        qSet("Channel1/Volume/Level", [1])
        qSet("CrossfaderPosition", [0])
        add("c0", 500, function () { air("crossfader at 0") })
        qSet("CrossfaderPosition", [1])
        add("c1", 500, function () { air("crossfader at 1") })
        qSet("CrossfaderPosition", [0.5])
        add("live on", 1500, function () {
            broadcast("POST", {enabled: true, protocol: "icecast", serverUrl: "http://127.0.0.1:18000", mountpoint: "/live", username: "source", password: "uimk"}, "")
            root.scCall("broadcast=1")
        })
        qLive("first title")
        add("next track", 2500, function () { load(1, 3) })
        qPlay()
        qLive("next title")
        qSet("Channel1/Volume/Level", [0])
        add("track with the fader down", 2500, function () { load(1, 4) })
        qPlay()
        qLive("fader down, title stays")
        qSet("Channel1/Volume/Level", [1])
        add("live off", 800, function () { broadcast("POST", {enabled: false}, ""); root.scCall("broadcast=0") })
        add("tour done", 200, function () { say("TOUR-DONE|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors) })
    }

    // ---- repro: the gesture a monkey run of SC LIVE 2 died after, again and again, on either screen -----------------------------
    function reproSteps() {
        for (let i = 1; i <= 12; i++) {
            const n = i
            qHome("repro" + n)
            add("playlists", 900, function () { say("PAGE|repro|" + n); selectDemo(); browse(CollectionNameCraylist) })
            qSwipe(776, 171, 776, 600, 6)
            add("after the pull", 550, function () {})
            add("tap", 1, function () { say("ACT|repro|" + n + "|tap 215,651") })
            qTap(215, 651)
            add("settle", 2500, function () {})
            add("picture", 200, function () { if (n <= 2) shot("repro-" + n) })
        }
        qHome("repro end")
        add("tour done", 200, function () { say("TOUR-DONE|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors) })
    }

    // ---- source: a playlist is open and the DJ picks another source; the library's models go away under the browser ---------------
    function otherSource(n) { // another connected drive, else a streaming service: whatever the source screen offers next to the Demo
        const bsc = Planck.librarianController.browserSourceControllerPtr(), names = []
        for (let i = 0; i < connSources.count; i++) { const it = connSources.itemAt(i); if (it && !it.isDemo && !/Demo/i.test(it.rowName)) names.push([it.rowName, bsc.connectedSourceModel().index(i, 0)]) }
        for (let i = 0; i < availSources.count; i++) { const it = availSources.itemAt(i); if (it && !/Demo/i.test(it.rowName)) names.push([it.rowName, bsc.availableSourceModel().index(i, 0)]) }
        if (!names.length) { say("MISS|another source"); return }
        const s = names[n % names.length]
        say("ACT|source|" + n + "|" + s[0])
        bsc.select(s[1])
    }
    function sourceSteps() {
        for (let i = 1; i <= 16; i++) {
            const n = i
            qHome("source" + n)
            add("playlists", 1200, function () { say("PAGE|source|" + n); selectDemo(); browse(CollectionNameCraylist) })
            qTap(area.width * 0.2, area.height * 0.3) // a row of the playlist list, under Collection
            add("playlist open", 900, function () { if (n <= 2) shot("source-" + n + "-playlist"); say("DEVICE|" + tr("/Client/Librarian/DevicesController/CurrentDevice").string) })
            add("other source", [150, 600, 1500][n % 3], function () { otherSource(n) })
            add("picture", 300, function () { if (n <= 2) shot("source-" + n + "-other") })
        }
        qHome("source end")
        qAlive("source end")
        add("tour done", 200, function () { say("TOUR-DONE|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors) })
    }

    // ---- back: out of a playlist folder, and something else happens to the list above while the folder still slides out ----------
    function textItem(t) { return scan(probe.Window.window.contentItem, function (x) { return x.text === t && x.paintedWidth > 0 }) }
    property string listName: "Browser_Craylists" // the breadcrumb list the steps below work on
    function craylist() { return named(listName) }
    function depth(list) { const c = list || craylist(), v = c ? named("Browser_Collection_StackView", c) : null; return v ? v.depth : 0 }
    readonly property var backCases: [
        ["back only", function () {}],
        ["a playlist is made", function () { const c = craylist(); c.controller.createList(c.rootModelIndex, "UIMK new " + Date.now() % 100000) }],
        ["edit mode on", function () { setState("/Client/Librarian/SongEditMode", true) }],
        ["another source", function () { otherSource(0) }],
        ["the browser closes", function () { setState("/GUI/ShowBrowseView", false) }],
        ["back again and in", function () { const c = craylist(); c.push() }],
        ["the language changes", function () { setLang(languages[1]) }],
        // Last, and once: it takes the test's own folder away.
        ["the folder above goes", function () { const at = listIndex("UIMK Set"); if (at) craylist().controller.removeList(at) }]]
    function listIndex(title) { // of a playlist of the first level, or null
        const c = craylist(), n = c ? c.model.rowCount(c.rootModelIndex) : 0
        for (let i = 0; i < n; i++) { const at = c.model.index(i, 0, c.rootModelIndex); if (c.model.data(at, 0) === title) return at }
        return null
    }
    function backSteps() {
        const only = onlyPages ? onlyPages.split(",").map(Number) : backCases.map(function (c, i) { return i })
        for (let i = 0; i < 2 * only.length; i++) {
            const n = only[i % only.length], gap = i < only.length ? 40 : 180
            if (/^the folder/.test(backCases[n][0]) && i < only.length) continue
            qHome("back" + i)
            add("playlists", 1300, function () { setState("/Client/Librarian/SongEditMode", false); say("PAGE|back|" + backCases[n][0] + "|" + gap + " ms"); selectDemo(); browse(CollectionNameCraylist) })
            for (let k = 0; k < 2; k++) qTapItem(function () { return depth() < 2 ? textItem("UIMK Set") : null }, "folder")
            add("inside", 700, function () {}, function () { return depth() > 1 })
            add("where", 1, function () { say("BACK|inside|depth=" + depth()); if (shots && i < only.length) shot("back-" + n) })
            qTapItem(function () { return textItem("UIMK One") }, "a list in it")
            // Stock looks at rows that come in only while the lists are being edited, as they are when a DJ makes a playlist.
            if (/^a playlist/.test(backCases[n][0])) add("edit", 500, function () { setState("/Client/Librarian/SongEditMode", true) })
            add("out", gap, function () { say("ACT|back|" + backCases[n][0] + "|depth=" + depth()); const c = craylist(); if (c) c.pop() })
            add("meanwhile", 1500, function () { backCases[n][1]() })
            add("after", 1, function () { say("BACK|after|depth=" + depth()) })
        }
        add("english", 500, function () { setLang("en") })
        qHome("back end")
        qAlive("back end")
        add("tour done", 200, function () { say("TOUR-DONE|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors) })
    }

    // ---- filter: Search with a filter category open, left and opened again: stock closes the category and rebuilds the panel -------
    function category(name) { const p = named("Browser_TrackList_Filters"); return p ? scan(p, function (x) { return x.text === name && x.paintedWidth > 0 }) : null }
    function qCategory(name) { // SYSTEM ONE keeps the panel folded behind a button of the status bar
        qTapItem(function () { return category(name) ? null : named("searchFilterButton") }, "filter panel")
        qTapItem(function () { return category(name) }, name)
    }
    function filterSteps() {
        const panel = function () { return named("Browser_TrackList_Filters") }
        for (let i = 0; i < 8; i++) {
            const n = i, name = ["Artist", "Genre", "Album", "Key"][i % 4]
            qHome("filter" + i)
            add("search", 1100, function () { say("PAGE|filter|" + n + "|" + name); if (!n) selectDemo(); browse(CollectionNameSearch) })
            qCategory(name)
            add("category", 600, function () {}, function () { return depth(panel()) > 1 })
            add("where", 1, function () { say("FILTER|open|depth=" + depth(panel())); if (shots && n < 2) shot("filter-" + n) })
            add("playlists", 900, function () { browse(CollectionNameCraylist) })
            add("search again", 1600, function () { say("ACT|filter|" + n + "|search again"); browse(CollectionNameSearch) })
            add("where", 1, function () { say("FILTER|after|depth=" + depth(panel())); if (shots && n < 2) shot("filter-" + n + "-after") })
        }
        qHome("filter end")
        qAlive("filter end")
        add("tour done", 200, function () { say("TOUR-DONE|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors) })
    }

    // ---- usb: a list is open and the DJ picks another USB drive (the runner puts them in, ui_monkey_drives.py) ---------------------
    function drive() { const t = tr("/Client/Librarian/DevicesController/CurrentDevice"); return t ? String(t.string).split("/").pop() : "" }
    function pickDrive(name) {
        const bsc = Planck.librarianController.browserSourceControllerPtr()
        for (let i = 0; i < connSources.count; i++) { const it = connSources.itemAt(i); if (it && it.rowName === name) { bsc.select(bsc.connectedSourceModel().index(i, 0)); return true } }
        say("MISS|drive " + name)
        return false
    }
    function hasDrive(name) { for (let i = 0; i < connSources.count; i++) { const it = connSources.itemAt(i); if (it && it.rowName === name) return true } return false }
    function plugs(what, name) { const x = new XMLHttpRequest(); x.open("GET", "http://127.0.0.1:18001/" + what + "?" + name); x.send() }
    function eject(name) { // the source list's own eject button
        const bsc = Planck.librarianController.browserSourceControllerPtr()
        for (let i = 0; i < connSources.count; i++) { const it = connSources.itemAt(i); if (it && it.rowName === name) bsc.detach(bsc.connectedSourceModel().index(i, 0)) }
    }
    function folderRow() { // the next playlist row that has lists in it, the maker's own first
        const c = craylist(), rows = []
        if (c) scan(c, function (x) { if (x.objectName === "Browser_Collection_StackView_ViewDelegate" && x.childModel && x.childModel.hasChildren && x.height > 0) rows.push(x) })
        return rows.find(function (r) { return /^(UIMK|Inner|Contents|Matrix)/.test(r.title) }) || rows[0] || null
    }
    function qDown(level) { // one touch selects, the second opens
        for (let k = 0; k < 2; k++) qTapItem(function () { return depth() === level ? folderRow() : null }, "folder " + level)
    }
    function qPick(how, name) {
        if (how === "touch") {
            add("sources", 450, function () { const v = PlanckGUI.views.sourceScreenView; if (!v.visible) v.onQuickSourceButtonClicked() })
            qTapItem(function () { return textItem(name) }, name)
        } else if (how === "encoder") {
            add("sources", 350, function () { fire("/GUI/Views/ToggleQuickBrowserSource") })
            for (let k = 0; k < 6; k++) add("turn", 30, function () { turn(-1) })
            for (let k = 0; k < (/[AC]$/.test(name) ? 0 : 1); k++) add("turn", 60, function () { turn(1) })
            add("push", 60, function () { fire("/Qml/ControlFocus/Action") })
        } else add("select", 1, function () { pickDrive(name) })
    }
    function usbSteps() { // UIMONKEY_PAGES=<drive>,<other drive>[,<case>]: 24 changes; with a case, 12 of that one, two and three levels deep
        const pair = (onlyPages || "USB-A,USB-B").split(","), only = pair[2] && pair[2].replace("@", " "), what = only ? [only] : ["open", "enter", "back", "load", "bounce", "filter", "pull", "eject", "files", "files back", "files pull", "filter before"], hows = ["select", "touch", "encoder"]
        add("drives come", 1500, function () {}, function () { return hasDrive(pair[0]) && hasDrive(pair[1]) })
        add("drives", 200, function () { let s = []; for (let i = 0; i < connSources.count; i++) s.push(connSources.itemAt(i).rowName); say("USB|drives|" + s.join(",")) })
        for (let i = rng - 1; i < (only ? 12 : 24); i++) { // after a crash the runner starts Engine again at the next one
            const n = i, files = /^files/.test(what[i % what.length]), from = pair[n % 2], to = pair[1 - n % 2], deep = only ? 2 + Math.floor(n / 2) % 2 : 1 + Math.floor(n / 2) % 3, how = hows[Math.floor(n / 3) % 3], w = what[n % what.length].replace(/^files ?/, "") || "open"
            if (n % 5 === 0) qHome("usb" + n)
            add("list", 30, function () { say("PAGE|usb|" + n + "|" + from + ">" + to + "|" + (files ? "files " : "") + w + "|" + deep + " deep|" + how); listName = files ? "Browser_Files" : "Browser_Craylists"; if (drive() !== from) { pickDrive(from); nextGap = 1500 } })
            add("list open", 900, function () { browse(files ? CollectionNameFiles : /^filter/.test(w) ? CollectionNameSearch : CollectionNameCraylist) })
            if (/^filter/.test(w)) {
                qCategory("Artist")
                add("category", 500, function () { say("USB|" + n + "|filter open|depth=" + depth(named("Browser_TrackList_Filters"))) })
                // The category stays open behind the playlists: the drive is changed at leisure, later.
                if (w === "filter before") add("playlists again", 4000, function () { browse(CollectionNameCraylist) })
            } else for (let k = 1; k < deep; k++) { qDown(k); add("in", 350, function () {}) }
            add("where", 1, function () { say("USB|" + n + "|on " + drive() + "|depth=" + (w === "filter" ? depth(named("Browser_TrackList_Filters")) : depth())) })
            if (w === "enter") add("enter", 60, function () { const c = craylist(), f = folderRow(); if (f) c.updateCurrentIndex(f.rowIndex); Qt.callLater(function () { c.push() }) })
            if (w === "back") add("back", 60, function () { const c = craylist(); if (c) c.pop(); else say("MISS|" + listName) })
            if (w === "load") add("load", 30, function () { load(1 + n % 2, 1 + n % 4) })
            add("switch", 1, function () { say("ACT|usb|" + n + "|" + (w === "pull" || w === "eject" ? w + " " + from : how + " " + to)) })
            if (w === "pull") add("pull", 1, function () { plugs("pull", from) })
            else if (w === "eject") add("eject", 1, function () { eject(from) })
            else qPick(how, to)
            if (w === "bounce") { add("wait", 90, function () {}); qPick("select", from); add("wait", 140, function () {}); qPick("select", to) }
            add("settle", n % 4 === 3 ? 350 : 1300, function () {})
            add("now", 1, function () { say("USB|" + n + "|now " + drive()) })
            if (w === "pull" || w === "eject") { // back in, for the next round
                add("out", 300, function () { if (w === "eject") plugs("pull", from) })
                add("in", 300, function () { plugs("plug", from) }, function () { return hasDrive(from) })
            }
        }
        qHome("usb end")
        qAlive("usb end")
        add("tour done", 200, function () { say("TOUR-DONE|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors) })
    }

    // ---- wait: Engine asks for a row while a list slides, and the row's drive goes before the slide has ended ---------------------
    property double pulledAt: 0
    property double goneAfter: 0 // ms from the pull until Engine has dropped the drive, measured first
    function waitSteps() {
        const name = "USB-A"
        add("drives come", 1500, function () {}, function () { return hasDrive(name) && hasDrive("USB-B") })
        for (let i = 0; i < 12; i++) {
            const n = i, early = 380 - 32 * i
            let row = null
            add("drive", 1500, function () { listName = "Browser_Craylists"; say("PAGE|wait|" + n); pickDrive(name) }, function () { return drive() === name })
            add("list", 1200, function () { browse(CollectionNameCraylist) })
            qDown(1)
            add("inside", 600, function () {}, function () { return depth() > 1 })
            if (!n) { // nothing is pulled yet: the row asked for during the slide must be the one chosen after it
                add("ask", 1200, function () { craylist().pop(); named("Browser_Collection_StackView", craylist()).selectIndexInDelegate(listIndex("Demo Tracks"), false) })
                add("chosen", 200, function () { const c = craylist(), at = listIndex("Demo Tracks"); say("WAIT|asked for row " + at.row + "|chosen " + c.currentIndex); expect(c.currentIndex === at.row, "the row Engine asked for during a slide was not chosen after it") })
                qDown(1)
                add("inside", 600, function () {}, function () { return depth() > 1 })
            }
            add("row", 1, function () { row = listIndex("UIMK Set") }) // a plain index, as the one in Engine's signal
            add("pull", 1, function () { pulledAt = Date.now(); plugs("pull", name); if (n) nextGap = Math.max(1, goneAfter - early) })
            if (n) add("slide", 1, function () {
                const v = named("Browser_Collection_StackView", craylist())
                craylist().pop()
                v.selectIndexInDelegate(row, false)
                say("ACT|wait|" + n + "|busy=" + v.busy + "|the drive should go " + early + " ms from now")
            })
            add("until gone", 1, function () {}, function () { return !hasDrive(name) })
            add("gone", 1, function () { if (!n) goneAfter = Date.now() - pulledAt; say("WAIT|" + n + "|gone after " + (Date.now() - pulledAt) + " ms|depth=" + depth()) })
            add("settle", 1500, function () { row = null })
            add("in", 300, function () { plugs("plug", name) }, function () { return hasDrive(name) })
        }
        qHome("wait end")
        qAlive("wait end")
        add("tour done", 200, function () { say("TOUR-DONE|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors) })
    }

    // ---- soak: an evening in fast motion, two decks playing all the time -------------------------------------------------------------
    readonly property int soakLoads: "@LOADS@" === "0" ? 0 : Number("@LOADS@") || 150
    property int soakN: 0
    property double soakEnd: 0
    property double soakT: 0
    property string soakOld: ""
    property var soakRow: ({})
    // How late a 10 ms timer on the GUI thread comes: the lag a DJ feels. lag() reports what came since the last call.
    Timer {
        id: lagTimer
        interval: 10; repeat: true; running: probe.mode === "soak"
        property double last: 0
        property var gaps: []
        onTriggered: { const now = Date.now(); if (last) gaps.push(now - last); last = now }
    }
    function lag(what) {
        const g = lagTimer.gaps.sort(function (a, b) { return a - b })
        lagTimer.gaps = []
        let all = 0, late = 0
        for (const x of g) { all += x; if (x > 40) late += x - 40 }
        if (g.length) say("LAG|" + soakN + "|" + what + "|ms=" + Math.round(all) + "|ticks=" + g.length + "|p50=" + g[g.length >> 1] + "|p95=" + g[Math.floor(g.length * 0.95)] + "|max=" + g[g.length - 1] + "|late=" + Math.round(late))
    }
    function timed(what, fn) { // how long the GUI thread is busy with one action, up to its next turn
        const t = Date.now()
        fn()
        const t1 = Date.now()
        Qt.callLater(function () { say("ACT|" + soakN + "|" + what + "|call=" + (t1 - t) + "|turn=" + (Date.now() - t)) })
    }
    function file(d) { const t = tr("/Engine/Deck" + d + "/Track/FileName"); return t ? String(t.string) : "" }
    function on(path) { const t = tr(path); return !!(t && t.state) }
    function rows() { const c = Planck.librarianController.currentCollectionController, m = c ? c.collectionModel : null; return m ? m.rowCount() : 0 }
    function part(name) { return !onlyPages || ("," + onlyPages + ",").indexOf("," + name + ",") >= 0 }
    function snap(label) {
        add("tidy", 1500, function () { closeAll() })
        // The second collection finds nothing to free: its time is what the collector needs for the live objects alone, each time it stops the screen.
        for (const k of ["first", "again"]) add("collect", 700, function () { const t = Date.now(); gc(); say("GC|" + soakN + "|" + k + "|" + (Date.now() - t)) })
        add("snap", 100, function () { say("SNAP|" + label) })
    }
    function soakLoad(n) {
        const deck = 1 + n % 2, from = ["USB-A", "RB-C"][Math.floor(n / 5) % 2], T = "/Engine/Deck" + deck
        add("rest", 600, function () { soakN = n; lagTimer.gaps = [] })
        add("rested", 1, function () { lag("rest") })
        if (n % 5 === 0) {
            add("drive", 300, function () { timed("drive " + from, function () { pickDrive(from) }) }, function () { return drive() === from })
            add("list", 200, function () { timed("list", function () { setState("/GUI/ShowBrowseView", true) }) }, function () { return rows() >= 5 }, 20000)
        } else add("list", 200, function () { timed("list", function () { setState("/GUI/ShowBrowseView", true) }) })
        add("row", 200, function () { const r = soakRow[from] || 0; soakRow[from] = r + 1; select(r % rows()) })
        add("stop", 120, function () { lag("browse"); setState(T + "/Play", false) })
        add("press", 20, function () {
            soakOld = file(deck); soakT = Date.now()
            timed("load", function () { fire("/Client/Librarian/LoadToDeck" + deck) })
        }, function () { return file(deck) !== soakOld && loaded(deck) && !on(T + "/Track/SongLoading") }, 30000)
        add("loaded", 1, function () { say("SOAK|" + n + "|deck" + deck + "|" + from + "|" + file(deck) + "|loaded=" + (Date.now() - soakT)); setState("/GUI/ShowBrowseView", false) },
            function () { return on(T + "/Track/SongAnalyzed") }, 60000)
        add("analysed", 800, function () { say("SOAK|" + n + "|analysed=" + (Date.now() - soakT)) })
        add("lag", 1, function () { lag("load") })
        if (part("play")) {
            add("play", 300, function () { setState(T + "/Play", true) })
            for (let k = 1; k <= 3; k++) {
                const pad = k
                add("cue", 90, function () { fire(T + "/Track/QuickCue" + pad) })
                add("jump", 90, function () { fire(T + "/Track/BeatJump/JumpForward") })
            }
            add("loop", 300, function () { fire(T + "/Track/AutoLoopEnable") })
            add("loop off", 100, function () { fire(T + "/Track/AutoLoopEnable") })
            add("played", 1, function () { lag("play"); say("PLAY|" + n + "|deck" + deck + "|play=" + on(T + "/Play") + "|cue1=" + on(T + "/Track/QuickCue1Exists")) })
        }
        if (n % 10 !== 9) return
        if (part("cc")) for (const p of pages.filter(function (p) { return /^(cc|layout|settings)/.test(p.name) }))
            add(p.name, 350, function () { timed(p.name, p.open) })
        if (part("cc")) add("cc close", 400, function () { timed("cc.close", closeAll) })
        if (part("layer") && layerControls) for (const l of ["B", "A"]) add("layer", 350, function () { timed("layer " + l, function () { tr("/GUI/Decks/Deck/Layer").string = l }) })
        add("lag", 1, function () { lag("control center and layers") })
        snap(String(n + 1))
    }
    // UIMONKEY_PAGES=xhrcost: a thousand failed requests four times over; the collector's times in soak.tsv say what they cost.
    // UIMONKEY_PAGES=xhr: 200 requests of each ending, made the way the pack makes its own (root.scRequest) where it has one; a measure
    // after each says which endings leave a QQmlXMLHttpRequest behind.
    function soakRequests() {
        const cost = onlyPages === "xhrcost", count = cost ? 1000 : 200
        const api = "http://127.0.0.1:8080/v1/enginex/"
        const fails = ["409", api + "boot/ready"], fine = ["200", api + "deck-share"]
        const kinds = cost ? [fails, fails, fails, fails, fine] : [fine, fails, ["404", api + "stems/source?id=1"], ["refused", "http://127.0.0.1:1/"], ["aborted", api + "media/prompt/wait?seen="], fine]
        const make = function () { return typeof root.scRequest === "function" && !cost ? root.scRequest() : new XMLHttpRequest() }
        for (let k = 0; k < kinds.length; k++) {
            const kind = kinds[k][0], url = kinds[k][1], label = String(10 * (k + 1))
            const state = {done: 0, last: 0, x: null}
            for (let i = 0; i < count; i++) {
              add("request", cost ? 1 : 25, function () {
                const x = make()
                state.x = x
                x.onreadystatechange = function () { if (x.readyState === XMLHttpRequest.DONE) { state.done++; state.last = x.status } }
                x.open(kind === "409" ? "POST" : "GET", url, true)
                x.send(kind === "409" ? '{"token":"none"}' : undefined)
              })
              if (/^aborted/.test(kind)) add("abort", 10, function () { state.x.abort() })
            }
            add("answers", 1200, function () { state.x = null })
            add("later", 3500, function () {})
            add("helper", 600, function () { make() })  // a request that failed is let go of with the next one made after three seconds
            add("said", 1, function () { say("XHR|" + label + "|" + kind + "|answered=" + state.done + "|status=" + state.last) })
            snap(label)
        }
    }
    // UIMONKEY_PAGES=cut: long polls that are cut off, and how long a plain request to the same service then waits for its answer.
    function soakCuts() {
        const api = "http://127.0.0.1:8080/v1/enginex/"
        for (const cuts of [0, 1, 2, 4, 5, 6, 8, 12, 0]) {
            const polls = []
            for (let i = 0; i < cuts; i++) {
                add("poll", 300, function () { const x = new XMLHttpRequest(); polls.push(x); x.open("GET", api + "media/prompt/wait?seen=", true); x.send() })
                add("cut", 30, function () { polls[i].abort() })
            }
            let at = 0, took = -1
            add("ask", 50, function () {
                const x = new XMLHttpRequest(); at = Date.now()
                x.onreadystatechange = function () { if (x.readyState === XMLHttpRequest.DONE) took = Date.now() - at }
                x.open("GET", api + "deck-share", true); x.send()
            }, function () { return took >= 0 }, 60000)
            add("said", 1, function () { say("CUT|" + cuts + "|" + took + " ms") })
            add("calm", 27000, function () {}) // longer than the service holds a poll
        }
    }
    // UIMONKEY_PAGES=wait: ten requests that wait (eight Stems taps on streamed rows, the update check, a track's place in the queue), made by
    // the pack's own functions, and how long the state of the services and the shadow decks then wait for their answer (ui-slow-service.py).
    function soakWaits() {
        const at = "http://127.0.0.1:8080"
        const ask = function (label, method, url, most) {
            let from = 0, took = -1
            add("ask", 50, function () {
                const x = new XMLHttpRequest(); from = Date.now()
                x.onreadystatechange = function () { if (x.readyState === XMLHttpRequest.DONE) took = Date.now() - from }
                x.open(method, at + url, true); x.send()
            }, function () { return took >= 0 }, most)
            add("said", 1, function () { say("WAIT|" + label + "|" + took + " ms") })
        }
        for (const wait of [0, 10, 60]) {
            ask("service waits " + wait + " s", "GET", "/slow/" + wait, 90000)
            add("ten", 400, function () {
                let taken = 0
                for (let i = 0; i < 8; i++) if (root.scStemStream("gid:" + (1900000001 + 10 * wait + i)) === true) taken++
                root.scFetchUpdate(false)
                root.scPrioritizeTrack("/media/RB-C/Contents/wait " + wait + ".mp3", "deck", 1, "")
                say("WAIT|" + wait + " s|stems taps taken=" + taken + "|role=" + root.scFourDeckRole)
            })
            for (const n of [1, 2, 3]) ask(wait + " s|state of the services " + n, "GET", "/v1/enginex/ui", 90000)
            ask(wait + " s|a setting", "POST", "/v1/enginex/ui?language=en", 90000)
            add("calm", wait * 2000 + 3000, function () {})
        }
    }
    // UIMONKEY_PAGES=preview: the preview button of a drive's track asks for its track with the pack's helper.
    function soakPreview() {
        add("drive", 300, function () { pickDrive("USB-A") }, function () { return drive() === "USB-A" })
        add("list", 1500, function () { setState("/GUI/ShowBrowseView", true) }, function () { return rows() >= 5 }, 20000)
        add("tap", 2500, function () {
            const b = scan(probe.Window.window.contentItem, function (x) { return typeof x.scToggle === "function" && x.height > 0 })
            if (b) b.scToggle()
            say("PREVIEW|" + (b ? "found|asks=" + !!b.scRead : "none"))
        })
    }
    function soakMore() { // false: the evening is over
        if (!soakEnd) {
            soakEnd = Date.now() + seconds * 1000
            add("drives come", 1500, function () {}, function () { return hasDrive("USB-A") && hasDrive("RB-C") }, 30000)
            snap("start")
            if (onlyPages === "preview") { soakPreview(); soakN = -1 }
            if (onlyPages === "cut") { soakCuts(); soakN = -1 }
            if (onlyPages === "wait") { soakWaits(); soakN = -1 }
            if (/^xhr/.test(onlyPages)) { soakRequests(); soakN = -1 }
            return true
        }
        if (soakN < 0) return false
        if (soakLoads > 0 && soakDone < soakLoads) { soakLoad(soakDone++); return true }
        if (soakLoads === 0 && Date.now() < soakEnd) { soakDone++; const k = soakDone; add("rest", 28000, function () { lagTimer.gaps = [] }); add("rested", 1, function () { lag("rest") }); snap("rest" + k); return true }
        soakN = -1
        for (const d of [1, 2]) add("stop", 300, function () { setState("/Engine/Deck" + d + "/Play", false) })
        add("still", 20000, function () { closeAll() })
        snap("end")
        add("trim", 300, function () { say("TRIM|trim") })
        return true
    }
    property int soakDone: 0

    // ---- drag: edit mode, a finger holds a history list or a playlist, its drive goes, the finger lifts ---------------------------
    function listRows() { // of the breadcrumb list on screen, top to bottom
        const c = craylist(), rows = []
        if (c) scan(c, function (x) { if (x.objectName === "Browser_Collection_StackView_ViewDelegate" && x.rowIndex >= 0 && x.height > 0) rows.push(x) })
        return rows.sort(function (a, b) { return a.rowIndex - b.rowIndex })
    }
    function dragSteps() {
        const name = "USB-A", kinds = (onlyPages || "history,playlists").split(",")
        add("drives come", 1500, function () {}, function () { return hasDrive(name) && hasDrive("USB-B") })
        for (let i = 0; i < 10 * kinds.length; i++) {
            const n = i, history = kinds[Math.floor(i / 10)] === "history", pulled = i % 10 !== 0
            let x = 0, y = 0, fresh = false, held = null // the list's drag handle, kept from the moment the finger holds a row
            const handle = function () { const c = craylist(); return c ? Array.prototype.find.call(c.children, function (k) { return k.objectName === "DragHandle" }) : null }
            const dragged = function () { try { return !!held && held.isDragged } catch (e) { return false } }
            const report = function (when) {
                let what = "no handle"
                try { if (held) what = "dragged=" + held.isDragged + "|payload=" + (held.payload ? "valid " + held.payload.valid : "none") } catch (e) { what = "handle gone" }
                say("DRAG|" + n + "|" + (history ? "history" : "playlists") + "|" + when + "|" + what + "|drive=" + drive())
            }
            add("drive", 1500, function () { listName = history ? "Browser_History" : "Browser_Craylists"; say("PAGE|drag|" + n); pickDrive(name) }, function () { return drive() === name })
            add("list", 1300, function () { browse(history ? CollectionNameHistory : CollectionNameCraylist) })
            if (history) for (let k = 0; k < 3; k++) add("into", 900, function () { // History puts its evenings into folders
                const r = listRows().find(function (r) { return r.childModel && r.childModel.hasChildren })
                if (r) { craylist().updateCurrentIndex(r.rowIndex); Qt.callLater(function () { craylist().push() }) }
            })
            add("edit", 700, function () { setState("/Client/Librarian/SongEditMode", true) })
            for (let k = 0; k < 4; k++) { // a long press picks the row up, not always the first one
                add("hold", 1100, function () {
                    fresh = !dragged()
                    if (!fresh) { nextGap = 1; return }
                    const rows = listRows(), t = history ? rows[0] : rows.find(function (r) { return r.title === "UIMK Set" })
                    if (!k) say("DRAG|" + n + "|rows " + rows.map(function (r) { return r.title }).join(", ").slice(0, 120) + "|depth=" + depth() + "|edit=" + (craylist() ? craylist().editMode : "?"))
                    if (!t) { say("MISS|a row to drag"); y = 0; return }
                    held = handle()
                    const p = t.mapToItem(area, t.width / 2, t.height / 2); x = p.x; y = p.y; press(area, x, y)
                })
                for (let m = 0; m < 3; m++) add("move", 40, function () { if (y && fresh) { y += 14; move(area, x, y) } })
                add("again", 500, function () { if (dragged() || k === 3) nextGap = 1; else if (y) release(area, x, y) })
            }
            add("held", 1, function () { report("held"); if (shots && n % 10 < 2) shot("drag-" + n) })
            if (pulled) {
                add("pull", 1, function () { plugs("pull", name) }, function () { return !hasDrive(name) })
                add("left", 1, function () { report("the drive is gone") }, function () { return drive() !== name }) // the list goes a second or two after its drive
                add("gone", [20, 120, 250, 400, 600, 900][i % 6], function () {})
            }
            add("before", 1, function () { report("before the finger lifts") })
            add("lift", 1500, function () { say("ACT|drag|" + n + "|lift|" + (dragged() ? "HIT" : "no drag")); if (y) release(area, x, y) })
            add("after", 300, function () { report("after"); held = null; setState("/Client/Librarian/SongEditMode", false) })
            add("in", 300, function () { if (pulled) plugs("plug", name) }, function () { return hasDrive(name) })
        }
        qHome("drag end")
        qAlive("drag end")
        add("tour done", 200, function () { say("TOUR-DONE|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors) })
    }

    // ---- monkey -------------------------------------------------------------------------------------------------------------------------
    readonly property var buttons: [
        "/Qml/ControlFocus/Action", "/Qml/ControlFocus/Back", "/Qml/ControlFocus/Forward", "/Qml/ControlFocus/ShiftAction", "/Engine/ShiftViewBehaviour/SinglePress",
        "/Engine/ShiftViewBehaviour/DoublePress", "/Engine/ShiftViewBehaviour/HoldPress", "/Engine/ShiftViewBehaviour/Shift/SinglePress",
        "/GUI/Views/ToggleQuickBrowserSource", "/GUI/ShowControlCenterTabOrClose", "/GUI/Scripted/ShowTrackInfo", "/GUI/CycleLayerCount",
        "/Engine/Deck1/PlayPause", "/Engine/Deck2/PlayPause", "/Engine/Deck1/Track/CueAction", "/Engine/Deck1/PadModeButton0Pressed", "/Engine/Deck1/PadModeButton1Pressed",
        "/Engine/Deck2/PadModeButton2Pressed", "/Engine/Deck2/PadModeButton3Pressed", "/Engine/Deck1/Pads/Pad1Action", "/Engine/Deck1/TryUnload",
        "/GUI/Views/DJFxView1/Select", "/GUI/Views/DJFxView2/Select", "/Engine/Mixer/DJFxEnabled"].concat(layerControls ? ["/GUI/ShowLayerB"] : [])
    // Boards whose stock controller assignments hold a layer control. On the others a DJ cannot reach the layer states, and
    // writing them ends Engine by itself (SC LIVE 2, stock UI too: switching /GUI/ShowLayerB off segfaults).
    readonly property bool layerControls: ["JP07", "JP08", "JP13", "JP14", "JC11", "JC11S", "JP21", "JP24"].indexOf(board) >= 0
    function turn(n) {
        const t = tr("/Qml/ControlFocus/Index")
        if (t && typeof t.incValue === "function") t.incValue(n, 1, 0, false, false)
        fire(n > 0 ? "/Qml/ControlFocus/Increment" : "/Qml/ControlFocus/Decrement")
    }
    function qRandom(i) {
        const w = area.width, h = area.height
        const r = rand() * 100
        const x = Math.round(rand() * (w - 1)), y = Math.round(rand() * (h - 1))
        const log = function (t) { add("log", 1, function () { say("ACT|" + episode + "|" + i + "|" + t) }) }
        if (r < 46) { log("tap " + x + "," + y); qTap(x, y) }
        else if (r < 50) { log("double " + x + "," + y); qTap(x, y, 30); qTap(x, y, 30) }
        else if (r < 56) { log("hold " + x + "," + y); qTap(x, y, 900) }
        else if (r < 66) { const x1 = Math.round(rand() * (w - 1)); log("swipe " + x + "," + y + " " + x1 + "," + y); qSwipe(x, y, x1, y, 4 + irand(5)) }
        else if (r < 78) { const y1 = Math.round(rand() * (h - 1)); log("swipe " + x + "," + y + " " + x + "," + y1); qSwipe(x, y, x, y1, 4 + irand(5)) }
        else if (r < 81) { const up = rand() < 0.5; log("edge " + (up ? "up" : "down") + " " + x); qSwipe(x, up ? h - 3 : 3, x, up ? h * 0.3 : h * 0.7, 7) }
        else if (r < 89) { const n = (1 + irand(6)) * (rand() < 0.35 ? -1 : 1); log("turn " + n); for (let k = 0; k < Math.abs(n); k++) add("turn", 25, function () { turn(n > 0 ? 1 : -1) }) }
        else if (r < 98) { const b = pick(buttons); log("button " + b); add("button", 60, function () { fire(b) }) }
        else if (r < 98.5) { const u = irand(2), v = rand(); log("fx" + (u + 1) + " " + v.toFixed(2)); add("fx", 80, function () { const c = fxUnits()[u]; if (c) c.scFxIndex = Math.floor(v * c.scFxNames.length) }) }
        else if (r < 99.3) { const d = 1 + irand(decks), n = 1 + irand(4); log("load deck" + d + " uimk-" + n); add("load", 200, function () { load(d, n) }) }
        else { const l = pick(languages); log("lang " + l); add("lang", 300, function () { setLang(l) }) }
    }
    function more() {
        if (finished) return
        if (!prepared) { prepare(); return }
        if (!toured && mode === "text") { toured = true; textSteps(); return }
        if (!toured && mode === "lang") { toured = true; langSteps(); return }
        if (!toured && mode === "air") { toured = true; airSteps(); return }
        if (!toured && mode === "repro") { toured = true; reproSteps(); return }
        if (mode === "storm") { stormMore(); return }
        if (!toured && mode === "source") { toured = true; sourceSteps(); return }
        if (!toured && mode === "back") { toured = true; backSteps(); return }
        if (!toured && mode === "filter") { toured = true; filterSteps(); return }
        if (!toured && mode === "usb") { toured = true; usbSteps(); return }
        if (!toured && mode === "wait") { toured = true; waitSteps(); return }
        if (mode === "soak" && soakMore()) return
        if (!toured && mode === "drag") { toured = true; dragSteps(); return }
        if (!toured && mode !== "soak") { tour(); return }
        if (mode !== "monkey" || Date.now() >= monkeyEnd) {
            finished = true
            say("DONE|episodes=" + episode + "|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors)
            return
        }
        episode++
        qHome("ep" + episode)
        qAlive("ep" + episode)
        qPage(pick(pages.filter(function (p) { return !/^layer/.test(p.name) })), "ep" + episode)
        for (let i = 0; i < burst; i++) qRandom(i)
    }
    property bool finished: false
    // @STORM@
}
