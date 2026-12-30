// Sandbox only (fx-led-sandbox.sh with FXLED_STARTS), never shipped: swapped in for the pack's QmlWarnings.qml. It presses every
// control of the board's own panel through controller-seq-fixture.c and writes down what each one did: every state path of
// restart_keys_panel.py that changed, on all four decks, and, in the fixture's trace between two MARK lines, the lights sent
// back. That is the control's signature; restart_keys_report.py compares the signatures of the starts of one unit.
// Before each control the unit is put back by writing the state itself, never by pressing a button.
// The plan of a start (CTLSEQ_PLAN): "full" every button short, held 700 ms, twice and with SHIFT, "quick" short only,
// "only=<regex>" just the controls whose name matches, "quit" lets Engine end at the end as after a changed setting of ours,
// "number=<n>" gives the unit that player number first.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property var panel: @PANEL@
    property var plan: []
    property var actions: []
    property int at: 0
    property int stage: 0
    property int waited: 0
    property int quietFor: 0
    property var current: null
    property var watched: ({})
    property var order: []
    property var changed: ({})
    property var before: ({})
    property var base: ({})
    property var restored: ({})
    property var moved: []
    property var positions: []
    property var own: [] // the decks that took a song at the start: only they are loaded again
    property real t0: Date.now()
    property real lastChange: 0
    property int hits: 0

    // What the unit is put back to between two controls: everything it was at the start. Never an action, never what a button's
    // press is (those fall back by themselves), never what Engine alone says.
    readonly property var actionPath: /(^\/Qml\/|\/LoadToDeck|\/AddTo|\/Play$|PlayState$|CueAction$|Jump|Seek|TryUnload|InstantDouble|SetSongPosition|SongLoaded|SongLoading|ActiveDeck|PassiveDeck|Master|\/Touch$|Move$|Nudge|PlayStutter|Reloop|\/Loop$|LoopIn$|LoopOut$|AutoLoop|Halve|Double$|Reset|Remote|Downloading|Download|Bleep|CueLEDState|ShiftAllCues|ShiftLoop|DeleteLoopIn|SilentCue|HintEnabled|Hint$|RequestLineIn|SongAnalyzed|Stemmed|TrackUri|Cycle|Toggle|Close|TempoSynced|OffsetPhase|OffsetDown$|OffsetUp$|Neutral|PadModeButton|\/Pads\/Pad|PowerFail|Connected|DeviceSlots|Has[A-Z]|NumberOf)/
    property string songs: "fxled"

    function tr(path) { const p = Planck.getProperty(path); return p ? p.translator : null }
    function log(s) { console.warn("RK " + s) }
    function http(path, sync) {
        const x = new XMLHttpRequest()
        x.open("GET", "http://127.0.0.1:8098" + path, !sync)
        x.send()
        return sync ? String(x.responseText || "") : ""
    }
    function clean(v) { return String(v).replace(/[|;\n\r]/g, " ").slice(0, 70) }
    function parts(t) {
        const out = {}
        for (const k of ["state", "index", "unnormalized", "string", "url"]) {
            const v = t[k]
            if (v === undefined || v === null || typeof v === "object" && k !== "url") continue
            out[k] = typeof v === "number" ? Math.round(v * 100) / 100 : String(v)
        }
        return out
    }
    function val(t) {
        if (!t) return "-"
        const p = parts(t), a = []
        for (const k in p) a.push(k.charAt(0) + "=" + clean(p[k]))
        return a.join(",")
    }
    function write(path, key, v) {
        const t = tr(path)
        if (t && t[key] !== undefined && t[key] !== v) t[key] = v
    }
    property var noise: ({})
    function hit(path) { changed[path] = true; lastChange = Date.now(); hits++; noise[path] = (noise[path] || 0) + 1 }

    Component {
        id: watcher
        Connections {
            property string path
            ignoreUnknownSignals: true
            function onStateChanged() { probe.hit(path) }
            function onStringChanged() { probe.hit(path) }
            function onIndexChanged() { probe.hit(path) }
            function onUnnormalizedChanged() { probe.hit(path) }
            function onUrlChanged() { probe.hit(path) }
        }
    }
    function watch() {
        for (const path of panel.paths) {
            const t = tr(path)
            if (!t || watched[path]) continue
            watched[path] = t
            order.push(path)
            watcher.createObject(probe, {target: t, path: path})
        }
    }

    function closeViews() {
        const views = PlanckGUI.views
        try { root.closeDialogs() } catch (e) {}
        try { if (root.currentOverlay) root.currentOverlay.hide() } catch (e) {}
        if (views.outOfBoxUpdateScreenShowing) views.outOfBoxUpdateScreenShowing = false
        if (views.onBoardingController) views.onBoardingController.close()
        if (views.sourceScreenView) views.sourceScreenView.close()
        for (const p of ["/GUI/ShowWifiView", "/GUI/ControlCenterOpen", "/GUI/ShowControlCenterTab", "/GUI/ShowUserProfileTab",
                         "/GUI/SelectDatabaseSource", "/GUI/SoundSwitchView", "/GUI/TouchFxViewEnabled", "/GUI/FxViewEnabled",
                         "/GUI/RecordingView", "/GUI/MixerMenuShown"]) write(p, "state", false)
        for (let d = 1; d <= 4; d++)
            for (const p of ["/GUI/ShowCueEdit", "/GUI/TrackDeckEditBPM", "/GUI/TrackDeckEditLoopIn", "/GUI/TrackDeckEditLoopOut"])
                write(p + d, "state", false)
    }
    function playing(d) { const t = tr("/Engine/Deck" + d + "/PlayState"); return !!(t && t.state) }
    function position(d) { const t = tr("/Engine/Deck" + d + "/Track/SongPosition"); return t ? Number(t.value !== undefined ? t.value : t.unnormalized) || 0 : 0 }
    function loaded(d) { const t = tr("/Engine/Deck" + d + "/Track/SongLoaded"); return !!(t && t.state) }
    function load(d) {
        const p = tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d)
        if (p) p.url = "file:///data/music/" + songs + (d % 2 ? "-a" : "-b") + ".wav"
    }
    function seek() { for (let d = 1; d <= 4; d++) if (loaded(d)) write("/Engine/Deck" + d + "/Track/SetSongPosition", "value", 0.3) }

    // Back to the rest state: no window, no song running, every restorable state as it was at the start.
    function rest(library) {
        closeViews()
        for (let d = 1; d <= 4; d++) if (playing(d)) { const p = tr("/Engine/Deck" + d + "/Play"); if (p) p.state = false }
        for (const path of order) {
            const was = base[path]
            if (was === undefined) continue
            const t = watched[path], now = parts(t)
            for (const k of ["state", "index", "unnormalized", "string"]) {
                if (was[k] === undefined || now[k] === was[k]) continue
                try { t[k] = k === "state" ? was[k] === "true" : was[k]; restored[path] = true } catch (e) {}
                break
            }
        }
        for (const d of own) if (!loaded(d)) load(d)
        seek()
        write("/GUI/ShowBrowseView", "state", !!library)
    }

    function leads(n) { const p = Planck.getRedirectProperty("/Qml/ControlFocus/" + n); return p ? String(p.path) : "" }
    function open() {
        const on = function (p) { const t = tr(p); return !!(t && t.state) }
        const a = []
        if (root.dialogOpen || on("/GUI/HasOpenDialogs")) a.push("dialog")
        if (on("/GUI/ControlCenterOpen")) a.push("controlcenter")
        if (root.currentOverlay) a.push("overlay")
        if (on("/GUI/ShowRemoteDeckPicker")) a.push("instantdouble")
        return a.join("+")
    }
    function backButton() { return panel.buttons.filter(function (x) { return x[2].indexOf("Back.note") >= 0 })[0] }
    function screenDeck() { return root.activeDeck !== undefined ? Number(root.activeDeck) : Number(root.activeDecks[0]) }

    function context() {
        const a = []
        for (const g of ["", "Left", "Right"]) a.push(val(tr("/GUI/Decks/Deck" + g + "/ActiveDeck")) + "/" + val(tr("/GUI/Decks/Deck" + g + "/Layer")))
        const f = tr("/Qml/ControlFocus/FocusArea")
        const to = leads("Index"), turned = to ? tr(to) : null
        return ("deck=" + screenDeck() + " " + a.join(" ") + " focus=" + (f ? f.string : "-") + " lib=" + val(tr("/GUI/ShowBrowseView"))
                + " turn=" + (to || "-") + "=" + val(turned)).replace(/[|;\n\r]/g, " ")
    }

    function add(id, library, steps, moves) { actions.push({id: id, library: library, steps: steps, moves: !!moves}) }
    function note(ch, n, vel) { return "/note?ch=" + ch + "&note=" + n + "&vel=" + vel }
    function press(ch, n, ms) { return "/press?ch=" + ch + "&note=" + n + "&ms=" + ms }
    function cc(ch, c, v) { return "/cc?ch=" + ch + "&cc=" + c + "&val=" + v }
    function shiftOf(ch) {
        for (const s of panel.shift) if (s[0] === ch) return s
        return panel.shift[0]
    }
    // A step is [ms after the step before, request].
    function build() {
        const full = plan.indexOf("full") >= 0
        const want = function (kind) { return full || probe.plan.indexOf(kind) >= 0 }
        let only = null
        for (const p of plan) if (p.indexOf("only=") === 0) only = new RegExp(p.slice(5))
        const browse = /BrowseEncoder|Back|Forward|View|Shortcuts|Media|Load/
        for (const b of panel.buttons) {
            const ch = b[0], n = b[1], name = b[2] + "@" + ch + ":" + n
            if (only && !only.test(b[2])) continue
            const moves = /playNote|cueNote|pad\d|touchNote/.test(b[2])
            // The same control after LAYER: it has to follow the screen to the other deck.
            const layer = panel.buttons.filter(function (x) { return x[2] === "Layer.note" })[0]
            if (probe.plan.indexOf("layer") >= 0 && layer && b[2] !== "Layer.note" && b[2] !== "Shift.note") {
                const sh = shiftOf(ch), to = [0, press(layer[0], layer[1], 80)]
                add(name + " after LAYER", false, [to, [700, press(ch, n, 80)]], moves)
                if (/Media.Eject/.test(b[2])) add(name + " after LAYER shift", false, [to, [700, note(sh[0], sh[1], 127)], [150, press(ch, n, 80)], [250, note(sh[0], sh[1], 0)]], false)
            }
            const s = shiftOf(ch)
            add(name + " short", false, [[0, press(ch, n, 80)]], moves)
            if (want("lib") && browse.test(b[2])) add(name + " short lib", true, [[0, press(ch, n, 80)]], false)
            if (want("held")) add(name + " held", false, [[0, press(ch, n, 700)]], false)
            if (want("twice")) add(name + " twice", false, [[0, press(ch, n, 60)], [200, press(ch, n, 60)]], false)
            if (want("shift") && s && !(s[0] === ch && s[1] === n)) {
                add(name + " shift", false, [[0, note(s[0], s[1], 127)], [150, press(ch, n, 80)], [250, note(s[0], s[1], 0)]], false)
                if (want("lib") && browse.test(b[2])) add(name + " shift lib", true, [[0, note(s[0], s[1], 127)], [150, press(ch, n, 80)], [250, note(s[0], s[1], 0)]], false)
            }
        }
        for (const t of panel.turns) {
            const kind = t[0], ch = t[1], c = t[2], name = t[3] + "@" + ch + ":" + c
            if (only && !only.test(t[3])) continue
            if (kind === "encoder") {
                const right = [[0, cc(ch, c, 1)], [60, cc(ch, c, 1)], [60, cc(ch, c, 1)]]
                const left = [[0, cc(ch, c, 127)], [60, cc(ch, c, 127)], [60, cc(ch, c, 127)]]
                add(name + " right", false, right)
                add(name + " left", false, left)
                if (want("lib") && /BrowseEncoder/.test(t[3])) { add(name + " right lib", true, right); add(name + " left lib", true, left) }
                const s = shiftOf(ch)
                if (want("shift") && s) add(name + " right shift", false, [[0, note(s[0], s[1], 127)], [150, cc(ch, c, 1)], [150, note(s[0], s[1], 0)]])
            } else if (kind === "wide") {
                const steps = []
                for (const v of [64, 66, 68, 70, 72]) { steps.push([steps.length ? 30 : 0, cc(ch, c[0], v)]); steps.push([0, cc(ch, c[1], 0)]) }
                add(name + " move", false, steps)
            } else {
                add(name + " move", false, [[0, cc(ch, c, 100)], [200, cc(ch, c, 30)]])
            }
        }
    }

    function start() {
        for (const p of plan) {
            if (p.indexOf("number=") === 0) write("/Client/Preferences/Player", "string", p.slice(7))
            if (p.indexOf("songs=") === 0) songs = p.slice(6)
            // rightlayer=1: the right side's Layer stands on B, as a session in another role left it.
            if (p.indexOf("rightlayer=") === 0) write("/GUI/Decks/DeckRight/Layer", "index", Number(p.slice(11)))
        }
        closeViews()
        root.scUiLoaded = true
    }

    property int step: 0
    property int stepWait: 0
    Timer {
        id: runner
        interval: 50; repeat: true
        onTriggered: {
            if (probe.stage === 0) { // put the unit back
                if (probe.at >= probe.actions.length) {
                    stop()
                    probe.log("NOISY|" + Object.keys(probe.noise).sort(function (a, b) { return probe.noise[b] - probe.noise[a] }).slice(0, 12).map(function (k) { return k + "=" + probe.noise[k] }).join(" ") + "|")
                    probe.log("END|" + probe.actions.length + "|hits=" + probe.hits + "|s=" + Math.round((Date.now() - probe.t0) / 1000) + "|")
                    if (probe.plan.indexOf("quit") >= 0) quitter.start()
                    return
                }
                probe.current = probe.actions[probe.at++]
                probe.rest(probe.current.library)
                probe.waited = 0
                probe.stage = 1
                return
            }
            probe.waited += interval
            if (probe.stage === 1) { // until the unit is quiet
                if (probe.waited < 100 || (Date.now() - probe.lastChange < 100 && probe.waited < 1200)) return
                probe.watch()
                probe.before = {}
                for (const path of probe.order) probe.before[path] = probe.val(probe.watched[path])
                probe.changed = {}
                probe.moved = []
                probe.positions = [1, 2, 3, 4].map(probe.position)
                probe.at_context = probe.context()
                probe.turnTo = probe.leads("Index")
                probe.turnWas = probe.turnTo ? probe.val(probe.tr(probe.turnTo)) : "-"
                probe.http("/mark?l=" + encodeURIComponent("A " + probe.current.id), true)
                probe.step = 0; probe.stepWait = 0; probe.waited = 0
                probe.stage = 2
                return
            }
            if (probe.stage === 2) { // the presses
                const steps = probe.current.steps
                probe.stepWait += interval
                while (probe.step < steps.length && probe.stepWait >= steps[probe.step][0]) {
                    probe.stepWait = 0
                    probe.http(steps[probe.step][1], false)
                    probe.step++
                }
                if (probe.step >= steps.length) { probe.stage = 3; probe.waited = 0; probe.lastChange = Date.now() }
                return
            }
            // VIEW and MENU act only when no second press came.
            if (probe.stage === 4) { // BACK was pressed on what the control had opened
                if (probe.waited < 700) return
                const still = probe.open()
                probe.log("WAY|" + probe.current.id + "|" + probe.wasOpen + "|" + (still ? "STAYS " + still + " back>" + probe.leads("Back") + " knob>" + probe.leads("Action") : "closed") + "|")
                probe.stage = 0
                return
            }
            const held = / held$/.test(probe.current.id) ? 800 : /View|Navigation/.test(probe.current.id) ? 300 : 0
            // At least longer than the dark half of a blinking light (restart_keys_report.py).
            if (probe.waited < 320 + held || (Date.now() - probe.lastChange < 100 && probe.waited < 1100 + held)) return
            const out = []
            for (const path of probe.order) {
                const now = probe.val(probe.watched[path])
                if (now !== probe.before[path]) out.push(path + " " + probe.before[path] + " > " + now)
                else if (probe.changed[path]) out.push(path + " pulse")
            }
            let moving = ""
            if (probe.current.moves) {
                for (let d = 1; d <= 4; d++) if (probe.position(d) !== probe.positions[d - 1] || probe.playing(d)) moving += d
            }
            // Where the knob led when the press began, and what stands there now: the value may belong to no file that names it.
            const at = probe.turnTo ? probe.val(probe.tr(probe.turnTo)) : "-"
            if (at !== probe.turnWas) out.push("knob:" + probe.turnTo + " " + probe.turnWas + " > " + at)
            probe.log("P|" + probe.current.id + "|" + probe.at_context + "|" + out.join(";") + "|" + moving + "|" + probe.screenDeck() + "|")
            probe.http("/mark?l=" + encodeURIComponent("Z " + probe.current.id), true)
            probe.stage = 0
            // A press that leaves the knob or BACK leading nowhere is a dead button on its own.
            if (!probe.leads("Back") || !probe.leads("Action")) probe.log("WAY|" + probe.current.id + "|" + probe.open() + "|NOWHERE back>" + probe.leads("Back") + " knob>" + probe.leads("Action") + "|")
            probe.wasOpen = probe.open()
            const b = probe.backButton()
            if (probe.wasOpen && b) { probe.http(probe.press(b[0], b[1], 80), false); probe.waited = 0; probe.stage = 4 }
        }
    }
    property string at_context: ""
    property string wasOpen: ""
    property string turnTo: ""
    property string turnWas: "-"

    Timer {
        id: quitter
        interval: 1500; repeat: true
        property int tries: 0
        onTriggered: Planck.quit(QuitReasons.AnalyticsChange, tries++ > 0)
    }

    function report() {
        const n = tr("/Client/Preferences/Player")
        log("CTX|player=" + (n ? n.string : "?") + "|role=" + (root.scFourDeckRole ? root.scFourDeckRole : "stock") + "|conflict=" + (root.scRoleConflict || 0)
            + "|isPlayer=" + Config.device.isPlayer + "|loaded=" + [1, 2, 3, 4].map(function (d) { return probe.loaded(d) ? d : "" }).join("")
            + "|shown=" + context() + "|paths=" + order.length + "|")
    }

    property int setupStep: 0
    property int stable: 0
    Timer {
        id: setup
        interval: 400; repeat: true
        onTriggered: {
            probe.setupStep++
            if (probe.setupStep === 1) { probe.start(); return }
            if (probe.setupStep === 3) { for (let d = 1; d <= 4; d++) probe.load(d); return }
            if (probe.setupStep < 3) return
            const now = [1, 2, 3, 4].filter(probe.loaded)
            if (now.join() !== probe.own.join()) { probe.own = now; probe.stable = 0; return }
            probe.stable++
            if ((probe.own.length < 1 || probe.stable < 3) && probe.setupStep < 75) return
            // The role reaches the screen with the service's first answer: wait for it, a stock layout has none.
            if (!root.scFourDeckRole && probe.plan.indexOf("linked") >= 0 && probe.setupStep < 40) return
            stop()
            probe.seek()
            settle.start()
        }
    }
    Timer {
        id: settle
        interval: 1000
        onTriggered: {
            probe.closeViews()
            probe.watch()
            for (const path of probe.order) if (!probe.actionPath.test(path)) probe.base[path] = probe.parts(probe.watched[path])
            probe.report()
            probe.log("LAYERS|left=" + probe.val(probe.tr("/GUI/Decks/DeckLeft/Layer")) + "|right=" + probe.val(probe.tr("/GUI/Decks/DeckRight/Layer")) + "|")
            probe.build()
            probe.log("BEGIN|" + probe.actions.length + "|")
            runner.start()
        }
    }
    // Start once the controller assignment is talking to the panel (its lights are out) and the UI is up.
    Timer {
        id: waitReady
        interval: 500; repeat: true; running: true
        property int tries: 0
        onTriggered: {
            const out = Number(probe.http("/count", true)) || 0
            if (++tries > 160) { stop(); probe.log("ERROR|panel never initialised|out=" + out + "|"); probe.log("END|0|"); return }
            if (out < 40 || typeof PlanckGUI === "undefined" || !PlanckGUI.views) return
            stop()
            probe.plan = probe.http("/plan", true).split(",")
            if (probe.plan.indexOf("done") < 0) { probe.log("ERROR|the plan came cut off|"); probe.log("END|0|"); return }
            probe.log("READY|panel messages=" + out + "|plan=" + probe.plan.join(",") + "|s=" + Math.round((Date.now() - probe.t0) / 1000) + "|")
            setup.start()
        }
    }
}
