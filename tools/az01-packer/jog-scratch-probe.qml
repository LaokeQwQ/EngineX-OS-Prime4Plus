// Sandbox only: loaded over QmlWarnings.qml by jog-scratch-sandbox.sh (it fills in @BOARD@, @ARM@ and @MODULES@).
// All-in-one jog scratch on decks 1 and 2 (Left and Right) in the board's own stock 5.4.0 Engine, with the UI hook and the
// UI pack the arm names, and the full main UI running:
//   - controller side: the pack's real GlobalAssignmentConfig, and per deck the stock JogWheel and Wheel (or Vinyl)
//     modules as the board's assignment file places them (@MODULES@, cut from that file by the script), with a deckConfig
//     stand-in whose values are read from the same properties the stock DeckAssignmentConfig reads (the controller
//     engine's own DeckAssignmentConfig needs that engine's property type). The probe logs, per deck, what the stock
//     modules would do with a touch and a turn: enabled, target path, invert.
//   - Engine side: a track on each deck; then per deck the jog's own properties, as the touch note and the turn reach
//     them (ExternalScratchWheelScratchEnable, ExternalScratchWheelTouch, ExternalScratchWheelMove): paused scratch
//     forward and back, and a hand on a playing deck (hold, scratch back, let go). The position must follow the ticks.
//   - every change of ScratchEnable / Touch on decks 1 and 2 that the probe did not make is logged (who else drives them).
import QtQuick
import Planck

Item {
    id: probe
    visible: false
    readonly property string board: "@BOARD@"
    readonly property string arm: "@ARM@"
    property int step: 0
    property real readyAt: Date.now() + 2000
    property real stepStarted: 0
    property int polls: 0
    property var ctx: ({})
    property var mods: ({})
    property var ownWrite: ({})
    property var foreign: []
    property bool failed: false
    property var globalConfig: null

    function say(text) { console.warn("JOGSBX|" + board + "-" + arm + "|" + text + "|") }
    function check(ok, what) { say((ok ? "PASS " : "FAIL ") + what); if (!ok) failed = true }
    function opt(path) { try { const p = Planck.getProperty(path); return p && p.translator ? p.translator : null } catch (e) { return null } }
    function tr(path) { const t = opt(path); if (!t) throw new Error("missing " + path); return t }
    function num(x) { return typeof x === "number" ? Math.round(x * 10) / 10 : x }
    function dismiss() { const c = opt("/GUI/CloseDialogs"); if (c) c.state = true }
    function posMs(d) {
        const sr = opt("/Engine/Deck" + d + "/Track/SampleRate"), pos = opt("/Engine/Deck" + d + "/Track/TrackPosition")
        if (!sr || !pos || !(sr.value > 0)) return -1
        return pos.unnormalized / sr.value * 1000
    }
    function lenMs(d) {
        const sr = opt("/Engine/Deck" + d + "/Track/SampleRate"), len = opt("/Engine/Deck" + d + "/Track/TrackLength")
        if (!sr || !len || !(sr.value > 0)) return 0
        return len.unnormalized / sr.value * 1000
    }
    function loaded(d) {
        const l = opt("/Engine/Deck" + d + "/Track/SongLoaded")
        if (++polls % 20 === 1) say("load poll deck" + d + " loaded=" + (l ? l.state : "absent") + " lenMs=" + Math.round(lenMs(d)))
        return !!l && l.state && lenMs(d) > 30000
    }
    // Our own writes are announced first, so the watcher can tell them from anyone else's.
    function setState(path, v) {
        const t = tr(path)
        if (!!t.state === v) return // no change, no notification to account for
        ownWrite[path] = (ownWrite[path] || 0) + 1
        t.state = v
    }
    function watch(path) {
        const t = opt(path)
        if (!t) { say("no translator for " + path); return }
        let last = t.state
        t.stateChanged.connect(function() {
            const now = t.state
            if (now === last) return
            last = now
            if ((probe.ownWrite[path] || 0) > 0) { probe.ownWrite[path]--; return }
            probe.foreign.push(path + "=" + now + "@" + (Date.now() - probe.ctx.t0))
            probe.say("FOREIGN write " + path + " -> " + now + " at +" + (Date.now() - probe.ctx.t0) + " ms")
        })
    }
    function ticks(d, n) {
        const mv = tr("/Engine/Deck" + d + "/ExternalScratchWheelMove")
        if (n > 0) mv.incValue(n, 0, 0, false, true, 0)
        else if (n < 0) mv.decValue(-n, 0, 0, false, true, 0)
    }
    // n ticks spread over frames of 16 ms, as a hand turns a jog (a burst would be one tick report).
    property var pending: [0, 0, 0, 0, 0]
    Timer {
        interval: 16; repeat: true; running: true
        onTriggered: {
            for (let d = 1; d <= 2; d++) {
                const left = probe.pending[d]
                if (!left) continue
                const step = Math.sign(left) * Math.min(Math.abs(left), 400)
                probe.ticks(d, step)
                probe.pending[d] = left - step
            }
        }
    }
    function turn(d, n) { const p = pending.slice(); p[d] += n; pending = p }
    function idle(d) { return pending[d] === 0 }

    // What the pack's DVS follower sees (#333): the deck's DVS row and enginex-dvsd's status for it.
    function dvsRoot() {
        let top = probe
        while (top && top.parent) top = top.parent
        if (top && top.scDvsDeck1 !== undefined) return top
        if (top && top.children) for (let i = 0; i < top.children.length; i++) if (top.children[i] && top.children[i].scDvsDeck1 !== undefined) return top.children[i]
        return null
    }
    function dvsState(tag) {
        const r = dvsRoot()
        if (!r) { say("dvs " + tag + ": no follower in this pack"); return }
        for (let d = 1; d <= 2; d++) {
            const ds = r.scDvsSnap ? r.scDvsSnap[d] : null, st = r.scDvsAt ? r.scDvsAt[d] : null
            say("dvs " + tag + " deck" + d + ": row=" + r["scDvsDeck" + d] + " status=" + (ds ? "active=" + ds.active + " signal=" + ds.signal
                + " locked=" + ds.locked + " stopped=" + ds.stopped : "none") + " follower=" + (st ? (st.engaged ? "holds the deck" : "idle") : "idle"))
        }
    }

    // ---- controller side -------------------------------------------------------------------------------------------
    function djTerms(deckName) {
        const gui = "/GUI/Decks/Deck" + deckName + "/"
        const a = opt(gui + "ActiveDeck"), idx = a ? a.string : ""
        const plActive = opt("/Client/Librarian/PlaylistDeck/Active"), plIdx = opt("/Client/Librarian/PlaylistDeck/DeckIndex")
        const playlist = !!(plActive && plActive.state) && !!plIdx && String(plIdx.string) === idx
        const line = !!(opt("/Engine/Mixer/Channel" + idx + "/Line") || {}).state
        const bt = opt("/Engine/Bluetooth/DeckNumber"), bluetooth = !!bt && bt.string === idx
        const comp = opt("/Engine/Mixer/Channel" + idx + "/Computer"), computer = !!(comp && comp.state)
        return { idx: idx, playlist: playlist, line: line, bluetooth: bluetooth, computer: computer,
                 inDJMode: !(playlist || line || bluetooth || computer) }
    }
    function find(name, from) {
        const seen = new Set()
        function walk(o) {
            if (!o || seen.has(o)) return null
            seen.add(o)
            if (o.objectName === name) return o
            const kids = []
            if (o.children) for (let i = 0; i < o.children.length; i++) kids.push(o.children[i])
            if (o.data) for (let i = 0; i < o.data.length; i++) kids.push(o.data[i])
            if (o.item) kids.push(o.item)
            for (const c of kids) { const f = walk(c); if (f) return f }
            return null
        }
        return walk(from)
    }
    function makeDeck(deckName, midiChannel) {
        const t = djTerms(deckName)
        const text = "import QtQuick 2.12\nimport Planck 1.0\nimport airAssignments 1.0\nimport ControlSurfaceModules 0.1\nItem {\n"
            + "    objectName: \"JOGSBX deck " + deckName + "\"\n"
            + "    QtObject {\n        id: deckConfig\n"
            + "        property string name: \"" + deckName + "\"\n"
            + "        property int midiChannel: " + midiChannel + "\n"
            + "        property string activeDeckIndex: \"" + t.idx + "\"\n"
            + "        readonly property string activeDeckPath: \"/Engine/Deck\" + activeDeckIndex + \"/\"\n"
            + "        readonly property string activeDeckTrackPath: activeDeckPath + \"Track/\"\n"
            + "        readonly property string gridEditPath: \"/GUI/TrackDeckEditBPM\" + activeDeckIndex\n"
            + "        property bool inDJMode: " + t.inDJMode + "\n"
            + "        property bool loopInEdit: false\n        property bool loopOutEdit: false\n"
            + "        property bool gridEditActive: false\n        property bool cueEditActive: false\n"
            + "        property bool tempoSyncedFlashState: false\n        property bool playing: false\n"
            + "    }\n"
            + "    QtObject {\n        id: device\n        property bool shift: false\n"
            + "        function sendSimpleColor(c, i, v) {}\n        function sendColor(c, i, v) {}\n        function sendNoteOn(c, i, v) {}\n    }\n"
            + "    readonly property var dc: deckConfig\n"
            + "@MODULES@\n"
            + "}\n"
        const o = Qt.createQmlObject(text, probe, "jog-deck-" + deckName + ".qml")
        return { item: o, terms: t }
    }
    function describe(deckName) {
        const m = mods[deckName], o = m.item
        const touch = find("Jog Touch Deck" + deckName, o), jog = find("Jog Wheel Deck" + deckName, o)
        const module = find("Jog Wheel Module " + deckName, o)
        // The stock touch note's enabled binding, term by term (the GUI engine's NoteAssignment reports its own
        // enabled as false without a MIDI device, so the terms are what the controller engine would see).
        const shift = !!(globalConfig && globalConfig.shift)
        const touchOn = !!(o.dc.inDJMode && !o.dc.loopInEdit && !o.dc.loopOutEdit && (!(module && module.hasTrackSearch) || !shift))
        say("controller " + deckName + ": touch terms inDJMode=" + o.dc.inDJMode + " loopInEdit=" + o.dc.loopInEdit + " loopOutEdit="
            + o.dc.loopOutEdit + " hasTrackSearch=" + (module ? module.hasTrackSearch : "-") + " shift=" + shift + " -> " + touchOn)
        const touchPath = touch && touch.output && touch.output.target ? String(touch.output.target.path) : "none"
        say("controller " + deckName + ": activeDeck=" + m.terms.idx + " playlist=" + m.terms.playlist + " line=" + m.terms.line
            + " bluetooth=" + m.terms.bluetooth + " computer=" + m.terms.computer + " inDJMode=" + m.terms.inDJMode)
        say("controller " + deckName + ": touch module=" + !!touch + " enabled=" + (touch ? touch.enabled : "-") + " target=" + touchPath
            + "; jog module=" + !!jog + " enabled=" + (jog ? jog.enabled : "-") + " invert=" + (jog ? jog.invert : "-")
            + " path=" + (jog ? jog.propertyPath : "-"))
        ctx["ctl" + deckName] = { touch: !!touch && touchOn && touchPath.endsWith("ExternalScratchWheelTouch"),
                                  jog: !!jog && jog.enabled === true && String(jog.propertyPath).endsWith("ExternalScratchWheelMove"),
                                  invert: jog ? !!jog.invert : null, idx: m.terms.idx }
        check(m.terms.inDJMode, "controller " + deckName + " deck is in DJ mode (the stock jog modules are enabled only then)")
        check(ctx["ctl" + deckName].touch, "controller " + deckName + " jog touch note reaches /Engine/Deck" + m.terms.idx + "/ExternalScratchWheelTouch")
        check(ctx["ctl" + deckName].jog, "controller " + deckName + " jog turn reaches /Engine/Deck" + m.terms.idx + "/ExternalScratchWheelMove")
        check(ctx["ctl" + deckName].invert === false, "controller " + deckName + " jog not inverted (Reverse Jog Wheel is off)")
    }

    // ---- Engine side -----------------------------------------------------------------------------------------------
    function trial(d) {
        const D = "/Engine/Deck" + d + "/"
        return [
            [300, function() {
                tr(D + "Play").state = false
                tr(D + "Track/SetSongPosition").value = 20000 / lenMs(d)
                const en = tr(D + "ExternalScratchWheelScratchEnable")
                ctx["vinyl" + d] = en.state
                say("deck" + d + " vinyl (ScratchEnable) at start=" + en.state)
                if (!en.state) setState(D + "ExternalScratchWheelScratchEnable", true)
            }],
            [400, function() { setState(D + "ExternalScratchWheelTouch", true) }],
            [300, function() { ctx.p0 = posMs(d); turn(d, 10000) }],
            [300, function() { return idle(d) }],
            [300, function() { ctx.p1 = posMs(d); turn(d, -10000) }],
            [300, function() { return idle(d) }],
            [300, function() {
                ctx.p2 = posMs(d)
                setState(D + "ExternalScratchWheelTouch", false)
                const fwd = ctx.p1 - ctx.p0, back = ctx.p2 - ctx.p1
                ctx["paused" + d] = { fwd: fwd, back: back }
                say("deck" + d + " paused scratch: +10000 ticks moved " + num(fwd) + " ms, -10000 ticks moved " + num(back) + " ms")
            }],
            [300, function() { setState(D + "Play", true) }],
            [1000, function() { ctx.q0 = posMs(d) }],
            [600, function() { ctx.q1 = posMs(d); setState(D + "ExternalScratchWheelTouch", true) }],
            [150, function() { ctx.q2 = posMs(d) }],
            [600, function() { ctx.q3 = posMs(d); turn(d, -6000) }],
            [300, function() { return idle(d) }],
            [300, function() { ctx.q4 = posMs(d); setState(D + "ExternalScratchWheelTouch", false) }],
            [1000, function() { ctx.q5 = posMs(d) }],
            [600, function() {
                ctx.q6 = posMs(d)
                tr(D + "Play").state = false
                const play = (ctx.q1 - ctx.q0) / 600, hold = ctx.q3 - ctx.q2, back = ctx.q4 - ctx.q3, resume = (ctx.q6 - ctx.q5) / 600
                ctx["play" + d] = { play: play, hold: hold, back: back, resume: resume }
                say("deck" + d + " playing: rate before touch " + num(play * 100) / 100 + ", moved " + num(hold)
                    + " ms in 600 ms under the hand, -6000 ticks moved " + num(back) + " ms, rate 1 s after release " + num(resume * 100) / 100)
            }]
        ]
    }
    function verdict(d) {
        const p = ctx["paused" + d], q = ctx["play" + d]
        check(p.fwd > 150, "deck" + d + " paused scratch forward follows the jog (" + num(p.fwd) + " ms)")
        check(p.back < -150, "deck" + d + " paused scratch back follows the jog (" + num(p.back) + " ms)")
        // The sandbox's null audio card runs its own clock: the deck's rate is compared with itself, not with 1x.
        check(q.play > 0.5, "deck" + d + " plays before the touch (" + num(q.play * 100) / 100 + " ms of track per ms)")
        check(Math.abs(q.hold) < 60, "deck" + d + " stops under the hand (" + num(q.hold) + " ms in 600 ms)")
        check(q.back < -100, "deck" + d + " scratches back under the hand (" + num(q.back) + " ms)")
        check(q.resume > 0.8 * q.play && q.resume < 1.2 * q.play, "deck" + d + " plays on after the release at its own rate ("
            + num(q.resume * 100) / 100 + " vs " + num(q.play * 100) / 100 + ")")
    }

    readonly property var steps: [].concat([
        [6000, function() { dismiss(); ctx.t0 = Date.now(); say("booted product=" + Config.device.name + " decks=" + Config.audio.numberOfDecks) }],
        [500, function() {
            for (let n = 1; n <= 2; n++) {
                for (const k of ["ExternalScratchWheelScratchEnable", "ExternalScratchWheelTouch"]) watch("/Engine/Deck" + n + "/" + k)
            }
            for (let n = 1; n <= 4; n++) { const p = opt("/Engine/Deck" + n + "/Play"); if (p) p.state = false }
            tr("/Client/Librarian/AddToDatabaseAndLoadToDeck1").url = "file:///data/music/jog-1.wav"
        }],
        [1000, function() { return loaded(1) }],
        [500, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck2").url = "file:///data/music/jog-2.wav" }],
        [1000, function() { return loaded(2) }],
        [1500, function() {
            try {
                globalConfig = Qt.createQmlObject("import QtQuick 2.12\nimport ControlSurfaceModules 0.1\nGlobalAssignmentConfig { midiChannel: 15 }", probe, "jog-global.qml")
            } catch (e) { say("GlobalAssignmentConfig: " + e) }
            say("controller globalConfig=" + !!globalConfig)
        }],
        [1200, function() {
            mods.Left = makeDeck("Left", 2)
            mods.Right = makeDeck("Right", 3)
        }],
        [800, function() { describe("Left"); describe("Right"); dvsState("before the jog") }]
    ], trial(1), trial(2), [
        [500, function() {
            dvsState("after the jog")
            verdict(1); verdict(2)
            check(foreign.length === 0, "nothing else wrote ScratchEnable or Touch on decks 1 and 2 (" + foreign.join(" ") + ")")
            console.warn("JOGSBX DONE|" + (failed ? "FAIL" : "PASS") + "|" + board + "-" + arm + "|")
        }],
        [1000, function() { Planck.quit(QuitReasons.AnalyticsChange, true) }]
    ])

    Timer {
        interval: 50; running: true; repeat: true
        onTriggered: {
            const now = Date.now()
            if (now < probe.readyAt || probe.step >= probe.steps.length) return
            if (probe.stepStarted === 0) probe.stepStarted = now
            try {
                const done = probe.steps[probe.step][1]()
                if (done === false && now - probe.stepStarted < 120000) return
                if (done === false) throw new Error("step " + probe.step + " timed out")
                probe.readyAt = now + probe.steps[probe.step][0]
                probe.stepStarted = 0
                probe.step++
            } catch (e) {
                console.warn("JOGSBX ERROR|" + probe.board + "-" + probe.arm + "|step " + probe.step + ": " + e + "|")
                console.warn("JOGSBX DONE|FAIL|" + probe.board + "-" + probe.arm + "|")
                Planck.quit(QuitReasons.AnalyticsChange, true)
                running = false
            }
        }
    }
}
