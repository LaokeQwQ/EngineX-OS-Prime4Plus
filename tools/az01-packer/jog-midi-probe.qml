// Sandbox only (jog-scratch-sandbox.sh with JOG_PROBE and JOG_CTLSEQ_SRC), never shipped: swapped in for QmlWarnings.qml.
// All-in-one jog through the panel's own MIDI: controller-seq-fixture.c feeds Engine's real MIDI input, so the board's
// stock controller assignment (JogWheel: touch note, high-speed rotation CCs; Wheel/Vinyl; Shift) handles every message
// exactly as from the panel. A health check: playing, touch the platter, turn it forward and back (the track must
// follow), release; paused, Shift+jog (the track must seek, on boards whose JogWheel has hasTrackSearch). Mode "@MODE@":
//   calibrate  - which encoding of the rotation CCs moves the deck (absolute 14-bit MSB+LSB, LSB+MSB, or relative)
//   soak       - a long seeded random sequence of things a DJ and EngineX do (Bluetooth input on a deck and closed,
//                the WHEEL button tap/hold, Shift+WHEEL, Shift+jog, loads, Reverse Jog, grid edit, Control Center,
//                play/pause), a health check of decks 1 and 2 after every step (@SEED@, @STEPS@)
//   bt         - #339 with /Engine/Bluetooth/DeckNumber written directly ("", "-1", closeClicked, the BT switch)
//   bt2        - stock's own Bluetooth calls without a device: what setChannel / closeClicked write, which values Engine takes
//   bt3        - #339 steps through stock calls (setChannel, closeClicked, menu None, Main Out), decks 2 and 1
//   btreal     - the same with a connected phone (JOG_FAKE_BLUEZ=1), plus the phone dropping, reconnecting, pausing
//   btfuzz     - random stock Bluetooth actions with the phone; logs SPLIT when DeckNumber names a deck without its view
//   btx        - the pack's real touchscreen X (BluetoothDeckInfo onClose) on decks 2 and 1, and the "" / "-1" values
//   btfreeze   - Bluetooth input closed and no track loaded: the deck is empty (stock unloads it), then reloads
//   vinylsave  - Shift+WHEEL switches deck 1's Vinyl mode; with JOG_RESTART=1 the second run shows it was saved
//   srcinfo    - the Mixer menu's channel sections and their inputs (Engine, Bluetooth, Computer, Line In)
//   src        - a deck's channel switched to another input and back (the Mixer menu's dropdown as tapped, stock's
//                C++, /Engine/Mixer/Channel<N>/Line, the PRIME 4/4+ hardware switch's RequestLineIn, Bluetooth):
//                is the track still loaded, at its position; @LOCK@ = On sets Engine's Lock Playing Deck first
//   layer      - a playing deck's layer switched away (deck 3/4) and back, slow and fast, the other layer empty and
//                loaded; through the board's Layer button when the panel is stood in (SC LIVE 4), else the property
// Every src/layer case logs a PTRACE of the decks' track, play and unload properties.
// @TRACK1@ / @TRACK2@ name the sandbox's test tracks (default jog-1.wav / jog-2.wav).
// Lines: "JMID ..." in Engine's log; a failed check logs what the deck's controller state is at that moment.
import QtQuick 2.12
import QtQuick.Window 2.12
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property string board: "@BOARD@"
    readonly property string arm: "@ARM@"
    readonly property string mode: "@MODE@"
    readonly property int seed: Number("@SEED@") || 1
    readonly property int stepsWanted: Number("@STEPS@") || 60
    // The board's panel layout (stock <board>_Controller_Assignments.qml).
    readonly property var panel: ({
        // search: the board's JogWheel has hasTrackSearch (Shift+jog seeks); without it Shift+jog still scratches.
        NH08: { ch: [0, 2, 3], touch: 33, msb: 0x37, lsb: 0x4d, wheel: 35, shift: 28, play: 10, cue: 9, search: true },
        JP11: { ch: [0, 4, 5], touch: 33, msb: 0x37, lsb: 0x4d, wheel: 35, shift: 28, play: 10, cue: 9, search: true },
        JC11: { ch: [0, 4, 5], touch: 33, msb: 0x37, lsb: 0x4d, wheel: 35, shift: 28, play: 10, cue: 9, search: false },
        JC11S: { ch: [0, 4, 5], touch: 33, msb: 0x37, lsb: 0x4d, wheel: 35, shift: 28, play: 10, cue: 9, search: false },
        JP21: { ch: [0, 4, 5], touch: 33, msb: 0x11, lsb: 0x31, wheel: 35, shift: 28, play: 10, cue: 9, search: false, layer: 31 }
    })[board] || ({ ch: [0, 2, 3], touch: 33, msb: 0x37, lsb: 0x4d, wheel: 35, shift: 28, play: 10, cue: 9, search: true })
    // The sandbox's two test tracks (jog-scratch-sandbox.sh: jog-1/jog-2, fx-led-sandbox.sh: fxled-a/fxled-b).
    readonly property var tracks: ["", "@TRACK1@".charAt(0) === "@" ? "jog-1.wav" : "@TRACK1@", "@TRACK2@".charAt(0) === "@" ? "jog-2.wav" : "@TRACK2@"]
    function load(d) { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d).url = "file:///data/music/" + tracks[d] }
    property var steps: []
    property int at: 0
    property real stepAt: 0
    property real t0: Date.now()
    property var cnt: ({})
    property int fails: 0
    property int checks: 0
    property var jogPos: [0, 8192, 8192, 8192, 8192]
    property int rng: 1
    property int pendingSplit: 0
    property bool noReload: false
    property bool noRecover: false
    property string keepUri: ""
    function d1() { const u = tr("/Engine/Deck1/Track/TrackUri"); if (u && u.string) probe.keepUri = u.string; return 1 }

    function say(s) { console.warn("JMID " + board + "-" + arm + "|" + s + "|") }
    function tr(path) { const p = Planck.getProperty(path); return p ? p.translator : null }
    function http(path) {
        try {
            const x = new XMLHttpRequest()
            x.open("GET", "http://127.0.0.1:8098" + path, false)
            x.send()
            return String(x.responseText || "")
        } catch (e) { return "" }
    }
    function mark(l) { http("/mark?l=" + l) }
    // The stand-in phone (fake-bluez.py, JOG_FAKE_BLUEZ=1): /disconnect, /connect, /pause, /play, /state.
    function phone(cmd) {
        try {
            const x = new XMLHttpRequest()
            x.open("GET", "http://127.0.0.1:8097/" + cmd, false)
            x.send()
            return String(x.responseText || "")
        } catch (e) { return "no phone" }
    }
    function note(ch, n, v) { http("/note?ch=" + ch + "&note=" + n + "&vel=" + v) }
    function cc(ch, n, v) { http("/cc?ch=" + ch + "&cc=" + n + "&val=" + v) }
    function rand() { rng = (rng * 1103515245 + 12345) & 0x7fffffff; return rng / 0x7fffffff }
    function posMs(d) {
        const sr = tr("/Engine/Deck" + d + "/Track/SampleRate"), pos = tr("/Engine/Deck" + d + "/Track/TrackPosition")
        return sr && pos && sr.value > 0 ? pos.unnormalized / sr.value * 1000 : -1
    }
    function lenMs(d) {
        const sr = tr("/Engine/Deck" + d + "/Track/SampleRate"), len = tr("/Engine/Deck" + d + "/Track/TrackLength")
        return sr && len && sr.value > 0 ? len.unnormalized / sr.value * 1000 : 0
    }
    // Counters on what the controller writes: Move (scratch), PhaseMove (grid edit), Touch.
    function watch(d) {
        for (const k of ["ExternalScratchWheelMove", "ExternalScratchWheelPhaseMove", "ExternalScratchWheelLoopInMove", "ExternalScratchWheelLoopOutMove", "ExternalScratchWheelTouch"]) {
            const t = tr("/Engine/Deck" + d + "/" + k), key = d + k
            if (!t) continue
            cnt[key] = 0
            t.valueChanged.connect(function() { probe.cnt[key] = (probe.cnt[key] || 0) + 1 })
        }
    }
    function c(d, k) { return cnt[d + k] || 0 }
    // One turn of n messages through the panel's rotation CCs, in the encoding e.
    function turn(d, n, step, e) {
        const ch = panel.ch[d]
        for (let i = 0; i < n; i++) {
            if (e === "rel") { cc(ch, panel.msb, step > 0 ? 1 : 127); continue }
            jogPos[d] = (jogPos[d] + step + 16384) % 16384
            const msb = jogPos[d] >> 7, lsb = jogPos[d] & 127
            if (e === "msblsb") { cc(ch, panel.msb, msb); cc(ch, panel.lsb, lsb) }
            else { cc(ch, panel.lsb, lsb); cc(ch, panel.msb, msb) }
        }
    }
    property string enc: "msblsb"
    // Is a beat-grid editor on screen? (the controller's grid edit follows /GUI/TrackDeckEditBPM<N>, the screen follows
    // PlanckGUI's editor; a flag on with no editor shown would send the platter's turns to the grid, unseen).
    function editorOpen() {
        try {
            const v = PlanckGUI.views
            const loc = typeof root !== "undefined" && root && root.planckQuickView && root.planckQuickView.screenLocation !== undefined ? root.planckQuickView.screenLocation : 0
            const ed = v && typeof v.beatGridEditor === "function" ? v.beatGridEditor(loc) : null
            return ed ? (ed.isOpen ? 1 : 0) : "-"
        } catch (e) { return "err" }
    }
    function state(d) {
        const g = tr("/GUI/TrackDeckEditBPM" + d), ce = tr("/GUI/ShowCueEdit" + d), li = tr("/GUI/TrackDeckEditLoopIn" + d), lo = tr("/GUI/TrackDeckEditLoopOut" + d)
        const bt = tr("/Engine/Bluetooth/DeckNumber"), en = tr("/Engine/Deck" + d + "/ExternalScratchWheelScratchEnable"), tc = tr("/Engine/Deck" + d + "/ExternalScratchWheelTouch")
        const ad = tr("/GUI/Decks/Deck" + (d === 1 ? "Left" : "Right") + "/ActiveDeck"), line = tr("/Engine/Mixer/Channel" + d + "/Line")
        const pl = tr("/Client/Librarian/PlaylistDeck/Active"), inv = tr("/GUI/Scripted/EngineXJogInvert" + (d === 1 ? "Left" : "Right"))
        return "grid=" + (g && g.state ? 1 : 0) + " editor=" + editorOpen() + " cue=" + (ce && ce.state ? 1 : 0) + " loopIn=" + (li && li.state ? 1 : 0) + " loopOut=" + (lo && lo.state ? 1 : 0)
            + " bt=" + (bt ? "'" + bt.string + "'" : "-") + " vinyl=" + (en && en.state ? 1 : 0) + " touch=" + (tc && tc.state ? 1 : 0)
            + " active=" + (ad ? ad.string : "-") + " line=" + (line && line.state ? 1 : 0) + " playlist=" + (pl && pl.state ? 1 : 0) + " invert=" + (inv && inv.state ? 1 : 0)
    }
    // Health of one deck's jog, as a DJ feels it: playing, touch the platter (vinyl: the deck holds still), turn it forward
    // and back (the track moves), let go; then paused, Shift+jog track search (the position moves). counted=false: the
    // deck is expected to be dead (Bluetooth on it), the result is only logged.
    function healthSteps(d, tag, counted) {
        const D = "/Engine/Deck" + d + "/"
        if (counted === undefined) counted = true
        let ctx = {}
        return [
            [250, function() {
                // A Bluetooth input assigned to a deck unloads its track (stock: SongLoaded goes false, the old length and
                // position stay behind): load one first, as a DJ would.
                const songLoaded = tr(D + "Track/SongLoaded")
                if (songLoaded && !songLoaded.state && !probe.noReload) { load(d); probe.steps[probe.at][0] = 3500; say("NOTRACK deck" + d + " " + tag + " loaded again"); return }
                const p = tr(D + "Play"); if (p) p.state = false
                const len = lenMs(d); ctx.start = len > 40000 ? 20000 : len / 3; if (len > 0) tr(D + "Track/SetSongPosition").value = ctx.start / len
            }],
            [500, function() {
                const len = lenMs(d); ctx.start = len > 40000 ? 20000 : len / 3; if (len > 0) tr(D + "Track/SetSongPosition").value = ctx.start / len
                const p = tr(D + "Play"); if (p) p.state = true
            }],
            [400, function() { ctx.m0 = c(d, "ExternalScratchWheelMove"); ctx.p0 = c(d, "ExternalScratchWheelPhaseMove"); ctx.t0 = c(d, "ExternalScratchWheelTouch"); ctx.a = posMs(d); note(panel.ch[d], panel.touch, 127) }],
            [200, function() { ctx.b = posMs(d); turn(d, 40, 48, enc) }],
            [300, function() { ctx.c = posMs(d); turn(d, 40, -48, enc) }],
            [300, function() {
                ctx.d = posMs(d); note(panel.ch[d], panel.touch, 0)
                const p = tr(D + "Play"); if (p) p.state = false
            }],
            [300, function() { ctx.e = posMs(d); note(panel.ch[d], panel.shift, 127) }],
            [100, function() { turn(d, 30, 96, enc) }],
            [400, function() {
                ctx.f = posMs(d); note(panel.ch[d], panel.shift, 0)
                // Touch: with the platter held the deck stops (it would run ~200 ms in 200 ms otherwise); the 400 ms before
                // the touch must have played (the deck is live at all).
                const fwd = ctx.c - ctx.b, back = ctx.d - ctx.c, search = ctx.f - ctx.e
                const rot = fwd > 40 && back < -40
                const srch = !panel.search || Math.abs(search) > 150
                const ok = rot && srch
                if (counted) { probe.checks++; if (!ok) probe.fails++ }
                say((counted ? "CHECK " + (ok ? "PASS" : "FAIL") : "INFO " + (ok ? "live" : "dead")) + "|" + tag + "|deck" + d
                    + " rotation=" + (rot ? "ok" : "DEAD") + " search=" + (!panel.search ? "n/a" : srch ? "ok" : "DEAD")
                    + " fwd=" + Math.round(fwd) + " back=" + Math.round(back) + " search=" + Math.round(search) + " played=" + Math.round(ctx.a > 0 ? ctx.a - ctx.start : -1) + " len=" + Math.round(lenMs(d))
                    + " move+" + (c(d, "ExternalScratchWheelMove") - ctx.m0) + " phase+" + (c(d, "ExternalScratchWheelPhaseMove") - ctx.p0)
                    + " touch+" + (c(d, "ExternalScratchWheelTouch") - ctx.t0) + " " + state(d))
                if (counted && !ok && !probe.noRecover) recover(d, tag)
            }]
        ]
    }
    // The stock Bluetooth deck as Engine's C++ sees it (Planck.bluetooth, PlanckGUI.views.bluetoothSelect/bluetoothDeck).
    function btState() {
        try {
            const b = Planck.bluetooth, sel = PlanckGUI.views.bluetoothSelect, bd = PlanckGUI.views.bluetoothDeck, n = tr("/Engine/Bluetooth/DeckNumber")
            return "planck.bluetooth=" + (b ? "yes enabled=" + b.isBluetoothEnabled + " connected=" + b.isDeviceConnected : "null")
                + " select=" + (sel ? "channels=" + JSON.stringify(sel.availableChannels) + " current=" + JSON.stringify(sel.currentChannel) : "null")
                + " deck=" + (bd ? "deckIndex=" + bd.deckIndex + " playing=" + bd.isPlaying + " title=" + bd.trackTitle : "null")
                + " DeckNumber=" + (n ? "'" + n.string + "'" : "-")
        } catch (e) { return "btState error " + e }
    }
    function btChannel(i) {
        const sel = PlanckGUI.views.bluetoothSelect
        const ch = sel && sel.availableChannels ? sel.availableChannels[i] : undefined
        say("BT setChannel [" + ch + "]")
        if (ch !== undefined) sel.setChannel(ch)
    }
    function btChannelNamed(name) {
        const sel = PlanckGUI.views.bluetoothSelect, chs = sel && sel.availableChannels ? sel.availableChannels : []
        for (let i = 0; i < chs.length; i++) if (String(chs[i]) === name) return btChannel(i)
        say("BT no channel [" + name + "] in " + JSON.stringify(chs))
    }
    // The touchscreen X itself: the deck's BluetoothDeckInfo (objectName "BluetoothDeck_Info", the pack's patched
    // onClose) found in the window's item tree and its close() signal emitted, as a tap on X does.
    function findItem(item, name, depth) {
        if (!item || depth > 60) return null
        if (item.objectName === name) return item
        const kids = item.children || []
        for (let i = 0; i < kids.length; i++) { const f = findItem(kids[i], name, depth + 1); if (f) return f }
        return null
    }
    function tapX(d) {
        const w = probe.Window.window, rootItem = w ? w.contentItem : null
        const info = findItem(rootItem, "BluetoothDeck_Info", 0)
        say("BT tap X deck" + d + " " + (info ? "found deckIndex=" + info.deckIndex : "NOT FOUND"))
        if (info && typeof info.close === "function") info.close()
        else btClose()
    }
    function btClose() { say("BT closeClicked()"); const bd = PlanckGUI.views.bluetoothDeck; if (bd) bd.closeClicked() }
    function btSet(v) { say("BT set DeckNumber to [" + v + "]"); const n = tr("/Engine/Bluetooth/DeckNumber"); if (n) n.string = v }
    // After a failed check: what brings the jog back? Undo one thing at a time and log it (the next checks need a working jog).
    function recover(d, tag) {
        const fixes = []
        const g = tr("/GUI/TrackDeckEditBPM" + d); if (g && g.state) { g.state = false; fixes.push("grid flag off") }
        const ce = tr("/GUI/ShowCueEdit" + d); if (ce && ce.state) { ce.state = false; fixes.push("cue edit off") }
        for (const k of ["LoopIn", "LoopOut"]) { const t = tr("/GUI/TrackDeckEdit" + k + d); if (t && t.state) { t.state = false; fixes.push(k + " edit off") } }
        const bt = tr("/Engine/Bluetooth/DeckNumber"); if (bt && bt.string !== "-1") { fixes.push("BT deck [" + bt.string + "] set to [-1]"); bt.string = "-1" }
        const en = tr("/Engine/Deck" + d + "/ExternalScratchWheelScratchEnable"); if (en && !en.state) { en.state = true; fixes.push("vinyl on") }
        note(panel.ch[d], panel.touch, 0); note(panel.ch[d], panel.shift, 0)
        say("RECOVER|" + tag + "|deck" + d + " " + (fixes.length ? fixes.join(", ") : "nothing to undo"))
    }
    // What the deck holds, as Engine and the GUI see it.
    function trackState(d) {
        const D = "/Engine/Deck" + d + "/"
        const g = (k) => { const t = tr(D + k); return t }
        const sl = g("Track/SongLoaded"), ps = g("PlayState"), pl = g("Play"), sn = g("Track/SongName"), ld = g("Track/SongLoading")
        const pos = posMs(d), len = lenMs(d)
        return "loaded=" + (sl ? (sl.state ? 1 : 0) : "-") + " loading=" + (ld ? (ld.state ? 1 : 0) : "-") + " playState=" + (ps ? (ps.state ? 1 : 0) : "-")
            + " play=" + (pl ? (pl.state ? 1 : 0) : "-") + " song=" + (sn ? JSON.stringify(sn.string) : "-") + " pos=" + Math.round(pos) + " len=" + Math.round(len)
    }
    function tinfo(d, s) { return [[50, function() { say("TRACK deck" + d + " " + s + " " + trackState(d)) }]] }
    // The channel's input as stock's Mixer menu sets it (PlanckGUI.views.mixerMenu → page.sections[] → inputs,
    // currentInput, selectInput(index)); JC11's hardware switch writes /Engine/Mixer/Channel<N>/RequestLineIn instead.
    function mixerSections() {
        const out = []
        try {
            const mm = PlanckGUI.views.mixerMenu, pages = mm ? mm.pages : null
            for (let i = 0; pages && i < pages.length; i++) {
                const p = pages[i]
                if (p && p.sections) for (let j = 0; j < p.sections.length; j++) out.push(p.sections[j])
            }
        } catch (e) { say("MIXER error " + e) }
        return out
    }
    function keysOf(o) { const k = []; try { for (const n in o) if (typeof o[n] !== "function") k.push(n) } catch (e) {} return k.join(",") }
    function sectionFor(d) {
        const secs = mixerSections()
        for (const sec of secs) {
            for (const k of ["channel", "channelIndex", "channelNumber", "index", "deckIndex", "name", "title", "channelName"]) {
                if (sec[k] !== undefined && String(sec[k]).replace(/[^0-9]/g, "") === String(d)) return sec
            }
        }
        return secs.length >= d ? secs[d - 1] : null
    }
    function mixerInfo() {
        const secs = mixerSections()
        let t = secs.length + " sections"
        for (let i = 0; i < secs.length; i++) {
            const sec = secs[i]
            t += " | #" + i + " keys=" + keysOf(sec) + " inputs=" + JSON.stringify(sec.inputs) + " current=" + JSON.stringify(sec.currentInput)
        }
        return t
    }
    function selectInputNamed(d, re) {
        const sec = sectionFor(d), ins = sec && sec.inputs ? sec.inputs : []
        for (let i = 0; i < ins.length; i++) if (re.test(String(ins[i]))) { say("INPUT ch" + d + " select [" + ins[i] + "] #" + i); sec.selectInput(i); return String(ins[i]) }
        say("INPUT ch" + d + " none matching " + re + " in " + JSON.stringify(ins))
        return ""
    }
    function tapInput(d, re) {
        const mm = PlanckGUI.views.mixerMenu
        if (!mm) { say("INPUT ch" + d + " no Mixer menu"); return false }
        try { if (typeof mm.show === "function") mm.show(); else mm.visible = true } catch (e) {}
        try { for (let i = 0; mm.pages && i < mm.pages.length; i++) if (mm.pages[i] && mm.pages[i].sections) { mm.tabIndex = i; break } } catch (e) {}
        const w = probe.Window.window, rootItem = w ? w.contentItem : null
        const sec = sectionFor(d)
        const found = []
        ;(function walk(it, depth) {
            if (!it || depth > 80) return
            if (it.objectName === "InputSelect_DropDownButton") found.push(it)
            const kids = it.children || []
            for (let i = 0; i < kids.length; i++) walk(kids[i], depth + 1)
        })(rootItem, 0)
        for (const dd of found) {
            let p = dd.parent
            while (p && p.controller === undefined) p = p.parent
            if (!p || p.controller !== sec) continue
            const opts = dd.options
            for (let k = 0; opts && k < opts.count; k++) {
                const name = String(opts.get(k).optionName)
                if (re.test(name)) { say("INPUT ch" + d + " tap [" + name + "] option " + k + " of " + opts.count); dd.optionSelected(k); return true }
            }
            const names = []; for (let k = 0; opts && k < opts.count; k++) names.push(String(opts.get(k).optionName))
            say("INPUT ch" + d + " no option matching " + re + " in " + JSON.stringify(names))
            return false
        }
        say("INPUT ch" + d + " dropdown not found (" + found.length + " dropdowns on screen)")
        return false
    }
    // Property trace: every change of a deck's track, play and load/unload properties, with the time since t0.
    property var traced: ({})
    function traceDeck(d) {
        if (traced[d]) return
        traced[d] = true
        const D = "/Engine/Deck" + d + "/"
        for (const k of ["Track/SongLoaded", "Track/SongName", "Track/SongLoading", "Track/TrackNetworkPath", "Track/Unload", "Unload", "TryUnload",
                         "Play", "PlayState", "Track/PlayPauseButtonState", "Track/CueAction", "Track/LoopEnableState"]) {
            const t = tr(D + k)
            if (!t) continue
            const show = () => t.string !== undefined && t.string !== "" ? JSON.stringify(t.string) : t.state !== undefined ? (t.state ? 1 : 0) : t.value
            const f = function() { say("PTRACE +" + (Date.now() - probe.t0) + "ms deck" + d + " " + k + "=" + show()) }
            for (const sig of ["stateChanged", "stringChanged", "valueChanged", "triggered"]) {
                try { if (t[sig] && typeof t[sig].connect === "function") t[sig].connect(f) } catch (e) {}
            }
        }
    }
    function layerProp(side) { return tr("/GUI/Decks/Deck" + side + "/Layer") }
    function layerState() {
        const l = layerProp("Left"), r = layerProp("Right"), al = tr("/GUI/Decks/DeckLeft/ActiveDeck"), ar = tr("/GUI/Decks/DeckRight/ActiveDeck")
        return "layerL=" + (l ? l.index + "/" + JSON.stringify(l.entries) : "-") + " activeL=" + (al ? al.string : "-")
            + " layerR=" + (r ? r.index : "-") + " activeR=" + (ar ? ar.string : "-")
    }
    // One press of the deck-select button, as stock DeckSelect does it (IncDecValueOutput, roundRobin, +1).
    function pressLayer(side) {
        const t = layerProp(side)
        if (!t) { say("LAYER " + side + " no property"); return }
        if (panel.layer !== undefined) {
            // The board's own Layer button through the panel MIDI (stock Layer module, IncDecValueOutput roundRobin).
            const ch = panel.ch[side === "Left" ? 1 : 2]
            note(ch, panel.layer, 127); note(ch, panel.layer, 0)
            say("LAYER panel press " + side + " (ch " + ch + " note " + panel.layer + ") " + layerState())
            return
        }
        const n = t.numEntries || (t.entries ? t.entries.length : 2)
        t.index = (t.index + 1) % n
        say("LAYER press " + side + " -> index " + t.index + " " + layerState())
    }
    function chanState(d) {
        const l = tr("/Engine/Mixer/Channel" + d + "/Line"), sec = sectionFor(d)
        const bt = tr("/Engine/Bluetooth/DeckNumber")
        return "line=" + (l ? (l.state ? 1 : 0) : "-") + " input=" + (sec ? JSON.stringify(sec.currentInput) : "-") + " bt=" + (bt ? bt.string : "-")
    }
    function health(tag) { return [].concat(healthSteps(1, tag), healthSteps(2, tag)) }
    function info(s) { return [[50, function() { say(s + " " + btState()) }]] }
    function ph0(cmd) { return [[50, function() { say("PHONE " + cmd + " " + phone(cmd)) }]] }
    // #339 as reported, on deck d, through the stock Bluetooth controller where the sandbox has one, else the property.
    function bt339(d, how) {
        const other = d === 1 ? 2 : 1
        let s = [[50, function() { mark("bt339-" + d + "-" + how); say("BT339 deck" + d + " " + how) }]]
        s = s.concat(info("before"))
        s.push([1500, function() { btSet(String(d)) }])
        s = s.concat(info("assigned"), healthSteps(d, "bt-on-deck" + d + "-" + how, false), healthSteps(other, "bt-on-deck" + d + "-other", true))
        if (how === "x") s.push([1000, function() { btClose() }])
        else if (how === "x-patch") s.push([1000, function() { btSet("") ; btClose() }])
        else if (how === "menu") s.push([1000, function() { btSet("-1") }])
        else if (how === "toggle") s.push([1000, function() { const b = Planck.bluetooth; if (b) { b.toggleBluetoothEnabled(); b.toggleBluetoothEnabled() } }])
        s = s.concat(info("closed"))
        s.push([3000, function() { load(d) }])
        s = s.concat(info("reloaded"), health("after-bt339-deck" + d + "-" + how))
        return s
    }
    // The random actions; each is a list of [delay-after, fn] steps.
    function press(ch, n, ms) { return [[ms, function() { note(ch, n, 127) }], [150, function() { note(ch, n, 0) }]] }
    function actions() {
        const L = panel.ch[1], R = panel.ch[2]
        return [
            ["wheel-tap-1", () => press(L, panel.wheel, 120)],
            ["wheel-hold-1", () => press(L, panel.wheel, 1400)],
            ["shift-wheel-1", () => [[60, function() { note(L, panel.shift, 127) }]].concat(press(L, panel.wheel, 120), [[150, function() { note(L, panel.shift, 0) }]])],
            ["shift-jog-1", () => [[60, function() { note(L, panel.shift, 127) }], [200, function() { turn(1, 30, 64, enc) }], [150, function() { note(L, panel.shift, 0) }]]],
            ["touch-only-1", () => [[400, function() { note(L, panel.touch, 127) }], [100, function() { note(L, panel.touch, 0) }]]],
            ["play-pause-1", () => press(L, panel.play, 120).concat([[1500, function() {}]], press(L, panel.play, 120))],
            ["play-scratch-1", () => press(L, panel.play, 120).concat([[600, function() { note(L, panel.touch, 127) }], [300, function() { turn(1, 30, -64, enc) }], [400, function() { note(L, panel.touch, 0) }]], press(L, panel.play, 120))],
            // Bluetooth input on a deck through stock's own calls, closed by the X (the pack's onClose) or the menu.
            ["bt-deck1-x", () => [[1500, function() { btChannelNamed("Deck 1") }], [800, function() { tapX(1) }]]],
            ["bt-deck1-menu", () => [[1500, function() { btChannelNamed("Deck 1") }], [800, function() { btChannelNamed("None") }]]],
            ["bt-deck2-x", () => [[1500, function() { btChannelNamed("Deck 2") }], [800, function() { tapX(2) }]]],
            ["bt-deck1-touch-held", () => [[300, function() { note(panel.ch[1], panel.touch, 127) }], [1500, function() { btChannelNamed("Deck 1") }],
                                           [300, function() { note(panel.ch[1], panel.touch, 0) }], [800, function() { tapX(1) }]]],
            ["shift-held-bt-1", () => [[300, function() { note(panel.ch[1], panel.shift, 127) }], [1500, function() { btChannelNamed("Deck 1") }],
                                       [300, function() { note(panel.ch[1], panel.shift, 0) }], [800, function() { btChannelNamed("None") }]]],
            ["grid-open-close-1", () => [[1200, function() { tr("/GUI/TrackDeckEditBPM1").state = true }], [600, function() { tr("/GUI/TrackDeckEditBPM1").state = false }]]],
            ["grid-open-load-1", () => [[1200, function() { tr("/GUI/TrackDeckEditBPM1").state = true }], [3000, function() { load(1) }]]],
            ["load-1", () => [[3000, function() { load(1) }]]],
            ["load-2", () => [[3000, function() { load(2) }]]],
            ["reverse-jog-left-on-off", () => [[1200, function() { const r = tr("/GUI/Scripted/EngineXJogInvertLeft"), y = tr("/GUI/Scripted/EngineXJogInvertReady"); if (y) y.state = true; if (r) r.state = true }],
                                               [600, function() { const r = tr("/GUI/Scripted/EngineXJogInvertLeft"); if (r) r.state = false }]]],
            ["control-center-1", () => [[800, function() { const p = tr("/GUI/ShowControlCenter"); if (p) p.state = true }], [800, function() { const p = tr("/GUI/ShowControlCenter"); if (p) p.state = false }]]],
            ["browse-open-close", () => [[800, function() { const p = tr("/GUI/ShowBrowseView"); if (p) p.state = true }], [800, function() { const p = tr("/GUI/ShowBrowseView"); if (p) p.state = false }]]],
            ["shift-hold-long", () => [[2500, function() { note(L, panel.shift, 127) }], [300, function() { note(L, panel.shift, 0) }]]],
            ["vinyl-off-on-1", () => [[600, function() { tr("/Engine/Deck1/ExternalScratchWheelScratchEnable").state = false }], [600, function() { tr("/Engine/Deck1/ExternalScratchWheelScratchEnable").state = true }]]]
        ]
    }

    function loadSteps() {
        return [
            [6000, function() { const cl = tr("/GUI/CloseDialogs"); if (cl) cl.state = true; say("BOOT product=" + Config.device.name); watch(1); watch(2) }],
            [500, function() { for (let d = 1; d <= 2; d++) { const p = tr("/Engine/Deck" + d + "/Play"); if (p) p.state = false }
                               load(1) }],
            [3000, function() { load(2) }],
            [3000, function() {
                const l1 = tr("/Engine/Deck1/Track/SongLoaded"), l2 = tr("/Engine/Deck2/Track/SongLoaded")
                say("LOADED " + (l1 && l1.state ? 1 : 0) + (l2 && l2.state ? 1 : 0) + " deck1 " + state(1) + " | deck2 " + state(2))
                for (const ch of [0, 1]) { cc(ch, 14, 127); cc(ch, 3, 64) }
            }]
        ]
    }

    Component.onCompleted: {
        rng = seed
        let s = loadSteps()
        if (mode === "bt2") {
            // Stock's own Bluetooth API without a device: what writes DeckNumber, what clears it, which values it takes.
            const step = (ms, f, tag) => [[ms, function() { f(); }], [50, function() { say("AFTER " + tag + " " + btState()) }]]
            s = s.concat(info("boot"), health("boot"))
            s = s.concat(step(1500, () => btChannelNamed("Deck 2"), "setChannel-deck2"), healthSteps(2, "channel-deck2", false))
            s = s.concat(step(1500, () => btClose(), "closeClicked"))
            s = s.concat(step(1500, () => btChannelNamed("None"), "setChannel-none"))
            s = s.concat(step(1500, () => btChannelNamed("Deck 1"), "setChannel-deck1"))
            s = s.concat(step(1500, () => { const b = Planck.bluetooth; if (b) b.toggleBluetoothEnabled() }, "toggle-enabled-1"))
            s = s.concat(step(1500, () => { const b = Planck.bluetooth; if (b) b.toggleBluetoothEnabled() }, "toggle-enabled-2"))
            s = s.concat(step(1500, () => btChannelNamed("Main Out"), "setChannel-main"))
            s = s.concat(step(1500, () => btChannelNamed("None"), "setChannel-none-2"))
            for (const v of ["2", "", "-1", "2", "0", "-1", "1", "none", "-1"]) s = s.concat(step(600, () => btSet(v), "set-" + (v === "" ? "empty" : v)))
            s = s.concat(health("after-values"))
            // Left on Bluetooth for JOG_RESTART=1: does the assignment survive a restart?
            s = s.concat(step(1000, () => btChannelNamed("Deck 2"), "leave-channel-deck2"), step(1000, () => btSet("2"), "leave-decknumber-2"))
        } else if (mode === "bt3") {
            // #339 through stock's own calls: Bluetooth input assigned to the deck (setChannel), closed by the X
            // (closeClicked) or the menu (setChannel None), a local track loaded (before or after the close), then the jog.
            s = s.concat(info("boot"), health("boot"))
            for (const d of [2, 1]) {
                const other = d === 1 ? 2 : 1, deckName = "Deck " + d
                for (const v of ["x", "menu", "load-while-assigned-x", "turned-while-assigned-x", "touch-held-x", "main-out"]) {
                    s.push([50, function() { mark("bt3-" + d + "-" + v); say("BT3 deck" + d + " " + v) }])
                    s.push([1500, function() { btChannelNamed(deckName) }])
                    s = s.concat(info("assigned"), healthSteps(other, "assigned-deck" + d + "-other", true))
                    if (v === "load-while-assigned-x") s.push([3000, function() { load(d) }])
                    if (v === "turned-while-assigned-x") s.push([400, function() { note(panel.ch[d], panel.touch, 127); turn(d, 60, 120, enc); note(panel.ch[d], panel.touch, 0) }])
                    if (v === "touch-held-x") s.push([300, function() { note(panel.ch[d], panel.touch, 127) }])
                    if (v === "menu") s.push([1000, function() { btChannelNamed("None") }])
                    else if (v === "main-out") s.push([1000, function() { btChannelNamed("Main Out") }], [1000, function() { btChannelNamed("None") }])
                    else s.push([1000, function() { btClose() }])
                    if (v === "touch-held-x") s.push([300, function() { note(panel.ch[d], panel.touch, 0) }])
                    s = s.concat(info("closed"))
                    if (v !== "load-while-assigned-x") s.push([3000, function() { load(d) }])
                    s = s.concat(info("reloaded"), health("after-" + d + "-" + v))
                }
            }
        } else if (mode === "btreal") {
            // #339 with a connected phone (stand-in BlueZ): the deck really is the Bluetooth deck while the phone plays.
            const ph = (cmd) => [[50, function() { say("PHONE " + cmd + " " + phone(cmd)) }]]
            s = s.concat(ph("state"), info("boot"))
            s.push([3000, function() { const b = Planck.bluetooth; if (b && !b.isBluetoothEnabled) { say("BT enable"); b.toggleBluetoothEnabled() } }])
            s = s.concat(info("enabled"), health("boot"))
            for (const d of [2, 1]) {
                const deckName = "Deck " + d
                for (const v of ["x", "menu", "phone-drop", "phone-drop-reconnect-x", "phone-pause-x"]) {
                    s.push([50, function() { mark("btreal-" + d + "-" + v); say("BTREAL deck" + d + " " + v) }])
                    s = s.concat(ph("connect"), ph("play"))
                    s.push([3000, function() { btChannelNamed(deckName) }])
                    s = s.concat(info("assigned"), healthSteps(d, "assigned-deck" + d, false))
                    if (v === "x") s.push([1500, function() { btClose() }])
                    else if (v === "menu") s.push([1500, function() { btChannelNamed("None") }])
                    else if (v === "phone-drop") {
                        s.push([3000, function() { say("PHONE disconnect " + phone("disconnect")) }])
                        s = s.concat(info("dropped"))
                        s.push([3000, function() { load(d) }])
                        s = s.concat(info("dropped-reloaded"), health("after-drop-" + d))
                        s.push([3000, function() { say("PHONE connect " + phone("connect")) }])
                        s = s.concat(info("reconnected"))
                        s.push([1500, function() { btClose() }])
                    } else if (v === "phone-drop-reconnect-x") {
                        s.push([3000, function() { say("PHONE disconnect " + phone("disconnect")) }], [3000, function() { say("PHONE connect " + phone("connect")) }])
                        s = s.concat(info("reconnected"))
                        s.push([1500, function() { btClose() }])
                    } else if (v === "phone-pause-x") {
                        s.push([2000, function() { say("PHONE pause " + phone("pause")) }], [1500, function() { btClose() }])
                    }
                    s = s.concat(info("closed"), ph("state"))
                    s.push([3000, function() { load(d) }])
                    s = s.concat(info("reloaded"), health("after-" + d + "-" + v))
                }
            }
            // Left for JOG_RESTART=1: deck 2 on Bluetooth, the phone connected (the restarted run logs what came back).
            s = s.concat(ph("connect"), ph("play"))
            s.push([3000, function() { btChannelNamed("Deck 2") }])
            s = s.concat(info("left-for-restart"))
        } else if (mode === "btfuzz") {
            // Random walks through stock's Bluetooth controls with a connected phone. After every step, the split that
            // kills a jog with nothing on screen: DeckNumber names a deck that does not show the Bluetooth deck
            // (bluetoothDeck.deckIndex). A split is checked with the jog (health) and logged as SPLIT.
            const acts = [
                ["assign-1", () => btChannelNamed("Deck 1")], ["assign-2", () => btChannelNamed("Deck 2")],
                ["main-out", () => btChannelNamed("Main Out")], ["menu-none", () => btChannelNamed("None")],
                ["x", () => btClose()], ["phone-drop", () => phone("disconnect")], ["phone-connect", () => phone("connect")],
                ["phone-pause", () => phone("pause")], ["phone-play", () => phone("play")],
                ["load-1", () => load(1)], ["load-2", () => load(2)],
                ["bt-switch", () => { const b = Planck.bluetooth; if (b) b.toggleBluetoothEnabled() }]
            ]
            s = s.concat(ph0("state"), info("boot"))
            s.push([3000, function() { const b = Planck.bluetooth; if (b && !b.isBluetoothEnabled) b.toggleBluetoothEnabled() }])
            s = s.concat(health("boot"))
            for (let i = 0; i < stepsWanted; i++) {
                const a = acts[Math.floor(rand() * acts.length)], n = i + 1
                s.push([2500, function() { mark("fuzz" + n + "-" + a[0]); a[1]() }])
                s.push([50, function() {
                    const bd = PlanckGUI.views.bluetoothDeck, dn = tr("/Engine/Bluetooth/DeckNumber")
                    const num = dn ? dn.string : "?", view = bd ? bd.deckIndex : -9
                    const split = (num === "1" || num === "2") && String(view) !== num
                    say((split ? "SPLIT " : "STEP ") + n + " " + a[0] + " " + btState())
                    if (split) {
                        // Check the jog of the deck the number names, then leave the split as it is (the walk goes on).
                        probe.pendingSplit = Number(num)
                    }
                }])
                s.push([10, function() {
                    if (!probe.pendingSplit) return
                    const d = probe.pendingSplit
                    probe.pendingSplit = 0
                    // Inline health (the step list is fixed in advance): run the steps now on the deck named.
                    probe.steps.splice.apply(probe.steps, [probe.at + 1, 0].concat(
                        [[3000, function() { load(d) }]], healthSteps(d, "split-" + n, true)))
                }])
            }
        } else if (mode === "btfreeze") {
            // Bluetooth input on a deck closed by the X (or the menu), then NO new load: is the deck still playable?
            // Then the same track loaded again, then the other test track.
            s = s.concat(info("boot"), health("boot"))
            for (const d of [1, 2]) for (const how of ["x", "menu"]) {
                const deckName = "Deck " + d, other = d === 1 ? 2 : 1
                s.push([50, function() { mark("freeze-" + d + "-" + how); say("FREEZE deck" + d + " " + how) }])
                s = s.concat(tinfo(d, "before"))
                s.push([3000, function() { btChannelNamed(deckName) }])
                s = s.concat(tinfo(d, "assigned"), info("assigned"))
                s.push([1500, function() { if (how === "x") tapX(d); else btChannelNamed("None") }])
                s = s.concat(tinfo(d, "closed"), info("closed"))
                s.push([1000, function() { probe.noReload = true }])
                s = s.concat(healthSteps(d, "closed-no-load-" + d + "-" + how, true))
                s.push([50, function() { probe.noReload = false }])
                s = s.concat(tinfo(d, "after-check"))
                s.push([3000, function() { load(d) }])
                s = s.concat(tinfo(d, "same-track-loaded"), healthSteps(d, "same-track-" + d + "-" + how, true))
                s.push([3000, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d).url = "file:///data/music/" + tracks[other] }])
                s = s.concat(tinfo(d, "other-track-loaded"), healthSteps(d, "other-track-" + d + "-" + how, true))
                s.push([3000, function() { load(d) }])
            }
        } else if (mode === "vinylsave") {
            // Shift+WHEEL (stock NH08: Wheel shiftAction Action.Scratch) switches deck 1's Vinyl mode; with JOG_RESTART=1
            // the second run's LOADED line shows whether Engine brought the deck back with it.
            s = s.concat(health("boot"))
            s.push([60, function() { say("VINYL deck1 before " + state(1)); note(panel.ch[1], panel.shift, 127) }],
                   [150, function() { note(panel.ch[1], panel.wheel, 127) }], [150, function() { note(panel.ch[1], panel.wheel, 0) }],
                   [500, function() { note(panel.ch[1], panel.shift, 0) }],
                   [50, function() { say("VINYL deck1 after shift-wheel " + state(1)) }])
            s.push([50, function() { probe.noRecover = true }])
            s = s.concat(healthSteps(1, "vinyl-switched", false))
            s.push([2000, function() { say("VINYL deck1 left " + state(1)) }])
        } else if (mode === "srcinfo") {
            s = s.concat(info("boot"))
            s.push([500, function() { say("MIXER " + mixerInfo()) }])
            s.push([500, function() { const mm = PlanckGUI.views.mixerMenu; say("MIXERMENU keys=" + keysOf(mm) + " pages=" + (mm && mm.pages ? mm.pages.length : "-")) }])
        } else if (mode === "src") {
            // Report 12-19: a deck's channel switched to an external input and back to the deck: is the track still there?
            // Ways: the Mixer menu's Input dropdown as tapped (menu-*: the QML item, so the pack's patch runs), the same
            // through stock's C++ (cxx-line), /Engine/Mixer/Channel<N>/Line written (prop-line: what Engine's line-in
            // control sets; NH08 has a hardware line input and no Mixer menu), JC11's hardware switch (requestline),
            // Bluetooth input closed by the X or the menu. Playing and paused. TRACK before / during / after and a
            // SRC PASS|FAIL|SKIP verdict per case; then the jog (information only).
            s = s.concat(info("boot"))
            s.push([500, function() {
                // @LOCK@ = On: Engine's own Lock Playing Deck setting (Settings, Profile) for the run.
                if ("@LOCK@" === "On") { const lk = tr("/Client/Preferences/Profile/Application/LockPlayingDeck"); if (lk) lk.string = "On"; say("LOCKPLAYINGDECK " + (lk ? lk.string : "-")) }
                for (let d = 1; d <= 4; d++) traceDeck(d)
                say("CONFIG hasSoftwareLineIn=" + Config.audio.hasSoftwareLineIn + " hasHardwareLineIn=" + Config.audio.hasHardwareLineIn
                    + " hasMixerMenu=" + Config.ui.hasMixerMenu + " decks=" + Config.audio.numberOfDecks)
                say("MIXER " + mixerInfo())
            }])
            const ways = ["menu-line", "menu-bluetooth", "menu-computer", "cxx-line", "prop-line", "requestline", "bt-x", "bt-menu"]
            for (const d of [1, 2]) for (const w of ways) for (const playing of [true, false]) {
                const D = "/Engine/Deck" + d + "/", tag = "deck" + d + "-" + w + (playing ? "-playing" : "-paused")
                let ctx = {}
                s.push([50, function() { mark("src-" + tag); say("SRC " + tag) }])
                s.push([3000, function() {
                    // Start each case from the deck's own input with its own track loaded.
                    const l = tr("/Engine/Mixer/Channel" + d + "/Line"); if (l && l.state) l.state = false
                    const sl = tr(D + "Track/SongLoaded"); if (!sl || !sl.state || tr(D + "Track/SongName").string !== tracks[d]) load(d)
                }])
                s.push([600, function() {
                    const len = lenMs(d); if (len > 0) tr(D + "Track/SetSongPosition").value = Math.min(20000, len / 3) / len
                    const p = tr(D + "Play"); if (p) p.state = playing
                }])
                s.push([1500, function() { ctx.song = tr(D + "Track/SongName").string; ctx.pos = posMs(d); say("TRACK " + tag + " before " + trackState(d) + " " + chanState(d)) }])
                s.push([2500, function() {
                    ctx.did = true
                    if (w.indexOf("menu-") === 0) ctx.did = tapInput(d, w === "menu-line" ? /line/i : w === "menu-bluetooth" ? /bluetooth/i : /computer/i)
                    else if (w === "cxx-line") ctx.did = !!selectInputNamed(d, /line/i)
                    else if (w === "prop-line") { const l = tr("/Engine/Mixer/Channel" + d + "/Line"); if (l) { say("LINE ch" + d + " on"); l.state = true } else ctx.did = false }
                    else if (w === "requestline") { const r = tr("/Engine/Mixer/Channel" + d + "/RequestLineIn"); if (r) { say("REQUESTLINE ch" + d + " 1"); r.value = 1 } else ctx.did = false }
                    else btChannelNamed("Deck " + d)
                }])
                s.push([50, function() { say("TRACK " + tag + " during " + trackState(d) + " " + chanState(d)) }])
                s.push([2500, function() {
                    if (!ctx.did) return
                    if (w.indexOf("menu-") === 0) tapInput(d, /^engine$|engine/i)
                    else if (w === "cxx-line") selectInputNamed(d, /^engine$/i)
                    else if (w === "prop-line") { const l = tr("/Engine/Mixer/Channel" + d + "/Line"); say("LINE ch" + d + " off"); l.state = false }
                    else if (w === "requestline") { const r = tr("/Engine/Mixer/Channel" + d + "/RequestLineIn"); say("REQUESTLINE ch" + d + " 0"); r.value = 0 }
                    else if (w === "bt-x") tapX(d)
                    else btChannelNamed("None")
                }])
                s.push([50, function() {
                    if (!ctx.did) { say("SRC SKIP|" + tag + "|no such input on this board"); return }
                    const sl = tr(D + "Track/SongLoaded"), song = tr(D + "Track/SongName").string, pos = posMs(d)
                    const kept = !!(sl && sl.state) && song === ctx.song
                    const posKept = kept && (playing ? pos >= ctx.pos - 200 : Math.abs(pos - ctx.pos) < 300)
                    probe.checks++; if (!kept) probe.fails++
                    say("SRC " + (kept ? "PASS" : "FAIL") + "|" + tag + "|track " + (kept ? "kept" : "GONE") + " position " + (posKept ? "kept" : "moved")
                        + " before=" + Math.round(ctx.pos) + " after=" + Math.round(pos) + " " + trackState(d) + " " + chanState(d))
                }])
                s = s.concat(healthSteps(d, "jog-after-" + tag, false))
            }
        } else if (mode === "layer") {
            // Report 12-19 (PRIME 4+): a playing track, the deck layer switched away and back: is it still loaded and playing?
            // Left side (deck 1 / 3) and right side (deck 2 / 4); slow (2 s on the other layer) and fast (250 ms);
            // the other layer empty and loaded; a property trace of every deck's track, play and unload properties.
            s.push([500, function() { for (let d = 1; d <= 4; d++) traceDeck(d); say("CONFIG decks=" + Config.audio.numberOfDecks + " " + layerState()) }])
            for (const side of ["Left", "Right"]) {
                const d = side === "Left" ? 1 : 2, o = d + 2
                for (const otherLoaded of [false, true]) for (const dwell of [2000, 250]) for (let rep = 1; rep <= 2; rep++) {
                    const tag = "deck" + d + "-via" + o + (otherLoaded ? "-loaded" : "-empty") + "-" + dwell + "ms-" + rep
                    let ctx = {}
                    s.push([50, function() { mark("layer-" + tag); say("LAYERCASE " + tag) }])
                    s.push([200, function() {
                        // Back on the deck's own layer first.
                        const t = layerProp(side), a = tr("/GUI/Decks/Deck" + side + "/ActiveDeck")
                        if (t && a && a.string !== String(d)) pressLayer(side)
                    }])
                    s.push([3000, function() {
                        const sl = tr("/Engine/Deck" + d + "/Track/SongLoaded")
                        if (!sl || !sl.state) load(d)
                        const so = tr("/Engine/Deck" + o + "/Track/SongLoaded")
                        if (otherLoaded && (!so || !so.state)) tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + o).url = "file:///data/music/" + tracks[2]
                        if (!otherLoaded && so && so.state) { const u = tr("/Engine/Deck" + o + "/TryUnload"); if (u) u.trigger() }
                    }])
                    s.push([1500, function() {
                        const D = "/Engine/Deck" + d + "/", len = lenMs(d)
                        if (len > 0) tr(D + "Track/SetSongPosition").value = Math.min(20000, len / 3) / len
                        tr(D + "Play").state = true
                    }])
                    s.push([1000, function() { ctx.song = tr("/Engine/Deck" + d + "/Track/SongName").string; ctx.pos = posMs(d); say("TRACK " + tag + " before " + trackState(d) + " | deck" + o + " " + trackState(o) + " " + layerState()) }])
                    s.push([dwell, function() { pressLayer(side) }])
                    s.push([50, function() { say("TRACK " + tag + " on-other " + trackState(d) + " " + layerState()) }])
                    s.push([1500, function() { pressLayer(side) }])
                    s.push([50, function() {
                        const D = "/Engine/Deck" + d + "/"
                        const sl = tr(D + "Track/SongLoaded"), ps = tr(D + "PlayState"), song = tr(D + "Track/SongName").string, pos = posMs(d)
                        const kept = !!(sl && sl.state) && song === ctx.song, playing = !!(ps && ps.state) && pos > ctx.pos
                        probe.checks++; if (!(kept && playing)) probe.fails++
                        say("LAYER " + (kept && playing ? "PASS" : "FAIL") + "|" + tag + "|track " + (kept ? "kept" : "GONE") + " " + (playing ? "playing" : "NOT PLAYING")
                            + " before=" + Math.round(ctx.pos) + " after=" + Math.round(pos) + " " + trackState(d) + " " + layerState())
                    }])
                }
            }
        } else if (mode === "apiinfo") {
            // Which Engine objects offer a load-by-identity call to QML, and how drives map to library ids.
            const fns = (o) => { const k = []; try { for (const n in o) if (typeof o[n] === "function" && /load|track|uuid|path|device/i.test(n)) k.push(n) } catch (e) {} return k.join(",") }
            s.push([3000, function() { load(1) }])
            s.push([1500, function() {
                const lc = Planck.librarianController
                const objs = {lib: lc, arbitrator: lc && lc.trackLoadArbitrator, devices: lc && lc.devicesController, collection: lc && lc.collectionController,
                    fileBrowser: lc && lc.fileBrowserController, perf: PlanckGUI.views.performanceViewController,
                    deckCtl: PlanckGUI.views.performanceViewController && PlanckGUI.views.performanceViewController.deckController}
                try { objs.deckView1 = objs.deckCtl.deckViews[0] } catch (e) {}
                for (const k in objs) say("API " + k + " " + (objs[k] ? fns(objs[k]) : "null"))
                const dc = lc && lc.devicesController
                const devs = (tr("/Client/Librarian/DevicesController/Devices") || {}).entries || []
                for (const p of devs.concat(["/data", "/data/music", "/media/az01-internal"])) {
                    let u = "-"; try { u = dc.getDatabaseUuid(p) } catch (e) { u = "err " + e }
                    say("API uuid " + p + " -> " + JSON.stringify(u))
                }
                say("API net1 " + JSON.stringify((tr("/Engine/Deck1/Track/TrackNetworkPath") || {}).string))
            }])
        } else if (mode === "keepinfo") {
            // What Engine says about a deck's track before and after the stock LINE eject, and what a load of a
            // missing file does (for keeping a deck's track across a LINE switch).
            const D = "/Engine/Deck1/"
            const show = (tag) => say("KEEPINFO " + tag + " uri=" + JSON.stringify((tr(D + "Track/TrackUri") || {}).string)
                + " net=" + JSON.stringify((tr(D + "Track/TrackNetworkPath") || {}).string) + " id=" + JSON.stringify((tr(D + "Track/TrackId") || {}).value)
                + " pos=" + Math.round(posMs(d1())) + " posRaw=" + ((tr(D + "Track/TrackPosition") || {}).unnormalized) + " len=" + Math.round(lenMs(1)) + " " + trackState(1))
            s.push([500, function() {
                const sl = tr(D + "Track/SongLoaded")
                sl.stateChanged.connect(function() { show("on-songloaded-change") })
                const r = tr("/Engine/Mixer/Channel1/RequestLineIn")
                if (r) r.valueChanged.connect(function() { show("on-requestline-change value=" + r.value) })
            }])
            s.push([3000, function() { load(1) }], [1500, function() { tr(D + "Track/SetSongPosition").value = 0.4; show("loaded") }])
            s.push([1000, function() { say("KEEPINFO request 1"); tr("/Engine/Mixer/Channel1/RequestLineIn").value = 1 }])
            s.push([1500, function() { show("1.5s-after-eject") }])
            s.push([1500, function() { say("KEEPINFO request 0"); tr("/Engine/Mixer/Channel1/RequestLineIn").value = 0 }])
            s.push([1500, function() { show("back") }])
            // Engine's own identity of the track, the network path, loaded back as is.
            s.push([4000, function() { const u = (tr(D + "Track/TrackNetworkPath") || {}).string; say("KEEPINFO reload net " + u); tr("/Client/Librarian/AddToDatabaseAndLoadToDeck1").url = u }])
            s.push([50, function() { show("after-reload-by-net") }])
            s.push([2000, function() { show("2s-after-reload-by-net") }])
            // A missing file and a missing volume, on an empty deck 2.
            s.push([2000, function() { const u = tr("/Engine/Deck2/TryUnload"); if (u) u.trigger(); say("KEEPINFO devices=" + JSON.stringify((tr("/Client/Librarian/DevicesController/Devices") || {}).entries) + " current=" + JSON.stringify((tr("/Client/Librarian/DevicesController/CurrentDeviceNetworkPath") || {}).string)) }])
            s.push([4000, function() { say("KEEPINFO missing file on empty deck2 " + trackState(2)); tr("/Client/Librarian/AddToDatabaseAndLoadToDeck2").url = "file:///media/GONE/missing.wav" }])
            s.push([50, function() { say("KEEPINFO missing file deck2 " + trackState(2)) }])
            s.push([4000, function() { const n = (tr(D + "Track/TrackNetworkPath") || {}).string.replace(/\/[0-9a-f]{16}\//, "/deadbeefdeadbeef/"); say("KEEPINFO missing volume net " + n); tr("/Client/Librarian/AddToDatabaseAndLoadToDeck2").url = n }])
            s.push([50, function() { say("KEEPINFO missing volume deck2 " + trackState(2)) }])
            s.push([2000, function() { say("KEEPINFO end deck2 " + trackState(2)) }])
        } else if (mode === "inputsel") {
            // Which properties the stock Mixer-menu input change writes (SC LIVE 4, PRIME 4 G2: no hardware LINE switch)
            // and whether it unloads the deck; then the PRIME 4 switch's own write, RequestLineIn, on channel 1.
            const D = (d, k) => tr("/Engine/Deck" + d + "/" + k)
            const lines = () => { let t = ""; for (let c = 1; c <= 4; c++) { const r = tr("/Engine/Mixer/Channel" + c + "/RequestLineIn"), l = tr("/Engine/Mixer/Channel" + c + "/Line"); t += " ch" + c + "(req=" + (r ? r.value : "-") + " line=" + (l ? (l.state ? 1 : 0) : "-") + ")" } return t }
            const decks = () => { let t = ""; for (let d = 1; d <= 4; d++) t += " | deck" + d + " " + trackState(d); return t }
            s.push([3000, function() {
                for (let c = 1; c <= 4; c++) {
                    const ch = c, r = tr("/Engine/Mixer/Channel" + c + "/RequestLineIn"), l = tr("/Engine/Mixer/Channel" + c + "/Line"), sl = D(c, "Track/SongLoaded")
                    if (r) r.valueChanged.connect(function() { say("TRACE ch" + ch + " RequestLineIn=" + r.value) })
                    if (l) l.stateChanged.connect(function() { say("TRACE ch" + ch + " Line=" + l.state) })
                    if (sl) sl.stateChanged.connect(function() { say("TRACE deck" + ch + " SongLoaded=" + sl.state) })
                }
                const o = PlanckGUI.views.onBoardingController
                if (o) { o.close(); if (typeof o.onIgnoreOnBoarding === "function") o.onIgnoreOnBoarding() }
                say("INPUTSEL " + mixerInfo())
            }])
            for (let d = 1; d <= 4; d++) { const dd = d; s.push([2500, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + dd).url = "file:///data/music/" + tracks[dd <= 2 ? dd : dd - 2] }]) }
            s.push([1500, function() { for (let d = 1; d <= 4; d++) { const p = D(d, "Track/SetSongPosition"); if (p) p.value = 0.4 } }],
                [1000, function() { say("INPUTSEL loaded" + lines() + decks()) }])
            for (let i = 0; i < 4; i++) {
                const idx = i, st = {}
                s.push([2000, function() {
                        const sec = mixerSections()[idx], ins = sec && sec.inputs ? sec.inputs : []
                        st.line = -1; st.engine = -1
                        for (let k = 0; k < ins.length; k++) { if (/line/i.test(String(ins[k]))) st.line = k; if (/engine/i.test(String(ins[k]))) st.engine = k }
                        say("INPUTSEL section " + idx + " title=" + JSON.stringify(sec ? sec.title : null) + " inputs=" + JSON.stringify(ins) + " current=" + JSON.stringify(sec ? sec.currentInput : null))
                        if (sec && st.line >= 0) { say("INPUTSEL section " + idx + " selectInput(" + st.line + ") " + ins[st.line]); sec.selectInput(st.line) }
                    }],
                    [6000, function() { say("INPUTSEL section " + idx + " on line" + lines() + decks())
                        const sec = mixerSections()[idx]
                        if (sec && st.line >= 0 && st.engine >= 0) { say("INPUTSEL section " + idx + " selectInput(" + st.engine + ") back"); sec.selectInput(st.engine) } }],
                    [50, function() { say("INPUTSEL section " + idx + " back" + lines() + decks()) }])
            }
            s.push([1500, function() { say("INPUTSEL request ch1 1"); const r = tr("/Engine/Mixer/Channel1/RequestLineIn"); if (r) r.value = 1 }],
                [6000, function() { say("INPUTSEL request ch1 on" + lines() + decks()); const r = tr("/Engine/Mixer/Channel1/RequestLineIn"); if (r) r.value = 0 }],
                [50, function() { say("INPUTSEL request ch1 back" + lines() + decks()) }])
        } else if (mode === "inputback") {
            // What a switch back from "Line In" to "Engine" changes, per channel with a line input (SC LIVE 4, PRIME 4 G2):
            // the section is found by its title every time, the menu's own dropdown is tapped as a DJ would.
            const chs = [3, 4]
            const st = (c) => {
                const g = (k) => tr("/Engine/Mixer/Channel" + c + "/" + k), sec = sectionFor(c)
                const r = g("RequestLineIn"), l = g("Line"), cp = g("Computer"), bt = tr("/Engine/Bluetooth/DeckNumber")
                return "ch" + c + " section=" + JSON.stringify(sec ? sec.title : null) + " current=" + JSON.stringify(sec ? sec.currentInput : null)
                    + " req=" + (r ? r.value : "-") + " line=" + (l ? (l.state ? 1 : 0) : "-") + " computer=" + (cp ? (cp.state ? 1 : 0) : "-")
                    + " bt=" + (bt ? JSON.stringify(bt.string) : "-") + " | deck" + c + " " + trackState(c)
            }
            s.push([3000, function() {
                for (const c of chs) {
                    const ch = c, l = tr("/Engine/Mixer/Channel" + c + "/Line"), cp = tr("/Engine/Mixer/Channel" + c + "/Computer"), sl = tr("/Engine/Deck" + c + "/Track/SongLoaded")
                    if (l) l.stateChanged.connect(function() { say("TRACE ch" + ch + " Line=" + l.state) })
                    if (cp) cp.stateChanged.connect(function() { say("TRACE ch" + ch + " Computer=" + cp.state) })
                    if (sl) sl.stateChanged.connect(function() { say("TRACE deck" + ch + " SongLoaded=" + sl.state) })
                }
                const o = PlanckGUI.views.onBoardingController
                if (o) { o.close(); if (typeof o.onIgnoreOnBoarding === "function") o.onIgnoreOnBoarding() }
                say("INPUTBACK " + mixerInfo())
            }])
            for (const c of chs) {
                const ch = c
                s.push([4000, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + ch).url = "file:///data/music/" + tracks[ch - 2] }],
                    [1000, function() { const p = tr("/Engine/Deck" + ch + "/Track/SetSongPosition"); if (p) p.value = 0.4 }],
                    [500, function() { say("INPUTBACK start " + st(ch)) }],
                    [2000, function() { selectInputNamed(ch, /line/i) }],
                    [50, function() { say("INPUTBACK on line " + st(ch)) }],
                    [1500, function() { selectInputNamed(ch, /engine/i) }],
                    [1000, function() { say("INPUTBACK engine by controller +1s " + st(ch)) }],
                    [3000, function() { say("INPUTBACK engine by controller +4s " + st(ch)) }],
                    [1500, function() { selectInputNamed(ch, /line/i) }],
                    [1500, function() { say("INPUTBACK line again " + st(ch)); tapInput(ch, /engine/i) }],
                    [3000, function() { say("INPUTBACK engine by dropdown +3s " + st(ch)) }],
                    [500, function() { const mm = PlanckGUI.views.mixerMenu; try { if (mm && typeof mm.hide === "function") mm.hide(); else if (mm) mm.visible = false } catch (e) {} }])
            }
        } else if (mode === "keepmenu") {
            // The keeper on SC LIVE 4 / PRIME 4 G2: "Line In" and back to "Engine" through each channel's stock Mixer-menu
            // section (found by title), as the DJ's dropdown does. Channels 3 and 4 have the line input.
            const DATA = "file:///data/music/"
            const ld = (d, url) => { say("KEEP load deck" + d + " " + url); tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d).url = url }
            const net = (d) => String((tr("/Engine/Deck" + d + "/Track/TrackNetworkPath") || {}).string || "")
            const loaded = (d) => !!(tr("/Engine/Deck" + d + "/Track/SongLoaded") || {}).state
            const playingNow = (d) => !!(tr("/Engine/Deck" + d + "/PlayState") || {}).state
            const lineOf = (d) => !!(tr("/Engine/Mixer/Channel" + d + "/Line") || {}).state
            const check = (name, ok, detail) => { probe.checks++; if (!ok) probe.fails++; say("CHECK " + (ok ? "PASS" : "FAIL") + "|" + name + "|" + detail) }
            const sel = (d, re) => { const r = selectInputNamed(d, re); say("KEEP ch" + d + " input now " + JSON.stringify((sectionFor(d) || {}).currentInput) + " line=" + lineOf(d)) ; return r }
            const ctx = {}
            // The AZ04 sandbox (software GL) loads a track in seconds, not milliseconds: give it time.
            const slow = board === "JP24" || board === "RMZ2" ? 3 : 1
            const restore = (name, d, url, posNorm, play) => [
                [3000 * slow, function() { ld(d, url) }],
                [800 * slow, function() { tr("/Engine/Deck" + d + "/Track/SetSongPosition").value = posNorm; if (play) tr("/Engine/Deck" + d + "/Play").state = true }],
                [1500 * slow, function() { say("KEEP " + name + " before " + trackState(d)) }],
                [1500, function() { ctx[name] = {net: net(d), pos: posMs(d)}; say("KEEP " + name + " Line In at " + Math.round(ctx[name].pos)); sel(d, /line/i) }],
                [50, function() { say("KEEP " + name + " on LINE " + trackState(d)); check(name + " stock-unloads", !loaded(d) && lineOf(d), "line=" + lineOf(d) + " " + trackState(d)) }],
                [5000 * slow, function() { say("KEEP " + name + " back to Engine"); sel(d, /engine/i) }],
                [50, function() { const c = ctx[name], dp = Math.abs(posMs(d) - c.pos)
                    check(name, loaded(d) && net(d) === c.net && dp <= 500 && !playingNow(d) && !lineOf(d), "line=" + lineOf(d)
                        + " kept=" + Math.round(c.pos) + " now=" + Math.round(posMs(d)) + " off=" + Math.round(dp) + "ms " + trackState(d)) }]
            ]
            s.push([3000, function() {
                const o = PlanckGUI.views.onBoardingController
                if (o) { o.close(); if (typeof o.onIgnoreOnBoarding === "function") o.onIgnoreOnBoarding() }
                say("KEEP " + mixerInfo())
            }])
            s = s.concat(restore("menu-restore-playing", 3, DATA + "fxled-a.wav", 0.4, true))
            s = s.concat(restore("menu-restore-paused", 4, DATA + "fxled-b.wav", 0.25, false))
            // The DJ loads another track while on LINE: it stays.
            s.push([1500, function() { ctx.n = {old: net(3)}; sel(3, /line/i) }],
                [2500, function() { ld(3, DATA + "fxled-b.wav") }],
                [3000 * slow, function() { ctx.n.net = net(3); ctx.n.pos = posMs(3); say("KEEP menu-new-track on LINE " + trackState(3)) }],
                [5000 * slow, function() { sel(3, /engine/i) }],
                [50, function() { check("menu-new-track-kept", loaded(3) && net(3) === ctx.n.net && Math.abs(posMs(3) - ctx.n.pos) < 100, "pos " + Math.round(ctx.n.pos) + "->" + Math.round(posMs(3)) + " " + trackState(3)) }])
            // Bluetooth on the deck and back: never LINE, so the keeper stays out of it (without a phone stock leaves the
            // deck as it is; with one it unloads it, #339, which the Node tests cover).
            s.push([1500, function() { ctx.b = {loaded: loaded(3), net: net(3)}; sel(3, /bluetooth/i) }],
                [2500, function() { say("KEEP bluetooth " + trackState(3)); sel(3, /engine/i) }],
                [5000 * slow, function() { check("menu-bluetooth-no-keeper", loaded(3) === ctx.b.loaded && net(3) === ctx.b.net && !lineOf(3), trackState(3)) }])
            // Fast toggles on the paused deck 4.
            s.push([3000 * slow, function() { ld(4, DATA + "fxled-b.wav") }],
                [800 * slow, function() { tr("/Engine/Deck4/Track/SetSongPosition").value = 0.3 }],
                [1500 * slow, function() { ctx.f = {net: net(4), pos: posMs(4)}; say("KEEP menu-toggles before " + trackState(4)) }])
            for (let i = 0; i < 20; i++) s.push([60 + Math.floor(rand() * 240), function() { selectInputNamed(4, /line/i) }], [60 + Math.floor(rand() * 240), function() { selectInputNamed(4, /engine/i) }])
            s.push([8000 * slow, function() { say("KEEP menu-toggles done " + trackState(4)) }],
                [50, function() { const dp = Math.abs(posMs(4) - ctx.f.pos)
                    check("menu-twenty-toggles", loaded(4) && net(4) === ctx.f.net && dp <= 500 && !playingNow(4) && !lineOf(4), "kept=" + Math.round(ctx.f.pos) + " now=" + Math.round(posMs(4)) + " line=" + lineOf(4) + " " + trackState(4)) }],
                [500, function() { check("engine-alive", true, "deck3 " + trackState(3) + " deck4 " + trackState(4)) }])
        } else if (mode === "keeptrace") {
            // What moves a restored, paused deck after the keeper's restore (PRIME 4 G2 sandbox: back to 0:00 some seconds
            // later): deck 4's load, play and cue properties traced, its position sampled every 250 ms for 40 s.
            const DATA = "file:///data/music/", d = 4
            const slow = board === "JP24" || board === "RMZ2" ? 3 : 1
            const ctx = {last: -1}
            s.push([3000, function() {
                const o = PlanckGUI.views.onBoardingController
                if (o) { o.close(); if (typeof o.onIgnoreOnBoarding === "function") o.onIgnoreOnBoarding() }
                traceDeck(d)
                for (const k of ["Track/TrackLength", "Track/TrackBytes", "Track/CurrentBPM", "Track/TrackWasPlayed", "Track/CuePosition", "Track/SongAnalyzed", "Track/TrackData"]) {
                    const t = tr("/Engine/Deck" + d + "/" + k)
                    if (t) { const kk = k; const sig = t.valueChanged || t.stateChanged || t.stringChanged; if (sig) sig.connect(function() { say("PTRACE deck" + d + " " + kk + "=" + JSON.stringify(t.string !== undefined && t.string !== "" ? t.string : t.state !== undefined ? t.state : t.value)) }) }
                }
                say("KEEPTRACE start")
            }],
                [3000 * slow, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d).url = DATA + "fxled-b.wav" }],
                [800 * slow, function() { tr("/Engine/Deck" + d + "/Track/SetSongPosition").value = 0.25 }],
                [1500 * slow, function() { say("KEEPTRACE before " + trackState(d)); selectInputNamed(d, /line/i) }],
                [5000 * slow, function() { say("KEEPTRACE on line " + trackState(d)); selectInputNamed(d, /engine/i); ctx.back = Date.now() }])
            for (let i = 0; i < 160; i++) s.push([250, function() {
                const p = Math.round(posMs(d))
                if (Math.abs(p - ctx.last) > 200) { say("KEEPTRACE +" + (Date.now() - ctx.back) + "ms pos=" + p + " " + trackState(d)); ctx.last = p }
            }])
        } else if (mode === "keepdj") {
            // Review 2 of 49d5e4e5 on a real Engine (PRIME 4 G2 sandbox, where every load is analysed again, so the keeper
            // holds the kept position for a while): the paused deck comes back and is kept; while the keeper holds it, a DJ
            // jump to 0.5 s, a momentary hot cue at 0:00 (jump, play while held, release) and a DJ load of the same track
            // are left alone. A bare jump exactly to the cue inside Engine's own cue windows is only reported (INFO): by
            // position alone it is Engine's move, which the keeper undoes once (the known limit).
            const DATA = "file:///data/music/", d = 4
            const slow = board === "JP24" || board === "RMZ2" ? 3 : 1
            const net = () => String((tr("/Engine/Deck" + d + "/Track/TrackNetworkPath") || {}).string || "")
            const loaded = () => !!(tr("/Engine/Deck" + d + "/Track/SongLoaded") || {}).state
            const analysed = () => !!(tr("/Engine/Deck" + d + "/Track/SongAnalyzed") || {}).state
            const paused = () => !(tr("/Engine/Deck" + d + "/PlayState") || {}).state
            const check = (name, ok, detail) => { probe.checks++; if (!ok) probe.fails++; say("CHECK " + (ok ? "PASS" : "FAIL") + "|" + name + "|" + detail) }
            const ctx = {back: 0, loadEdges: 0}
            s.push([3000, function() {
                const o = PlanckGUI.views.onBoardingController
                if (o) { o.close(); if (typeof o.onIgnoreOnBoarding === "function") o.onIgnoreOnBoarding() }
                // Engine's own load and analysis signals, to tell whether a same-track load reloads the deck at all.
                for (const k of ["Track/SongLoading", "Track/SongLoaded", "Track/SongAnalyzed", "PlayState"]) {
                    const t = tr("/Engine/Deck" + d + "/" + k)
                    if (!t) continue
                    const kk = k
                    t.stateChanged.connect(function() {
                        if ((kk === "Track/SongLoading" && t.state) || (kk === "Track/SongLoaded" && !t.state)) ctx.loadEdges++
                        say("KSIG +" + (Date.now() - ctx.back) + "ms " + kk + " " + t.state + " pos=" + Math.round(posMs(d)))
                    })
                }
                say("KEEPDJ start")
            }],
                [3000 * slow, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d).url = DATA + "fxled-b.wav" }],
                [800 * slow, function() { tr("/Engine/Deck" + d + "/Track/SetSongPosition").value = 0.25 }],
                [1500 * slow, function() { say("KEEPDJ before " + trackState(d)) }])
            // One LINE stay; act(c): the DJ's move, made the first moment ours is back in place while the keeper holds it.
            // tick(c) runs on every later step (the AZ04 sandbox runs them about 1 s apart).
            const cycle = (name, act, verify, tick) => {
                const c = {}
                s.push([1500, function() { c.kept = posMs(d); selectInputNamed(d, /line/i) }],
                    [5000 * slow, function() {}],
                    [50, function() { say("KEEPDJ " + name + " back to Engine"); selectInputNamed(d, /engine/i); c.back = ctx.back = Date.now() }])
                for (let i = 0; i < 60; i++) s.push([50, function() {
                    if (c.acted) { if (tick) tick(c); return }
                    if (!loaded() || Math.abs(posMs(d) - c.kept) > 50) return
                    c.acted = true
                    c.edges = ctx.loadEdges
                    say("KEEPDJ " + name + " in place +" + (Date.now() - c.back) + "ms analysed=" + analysed() + " " + trackState(d))
                    act(c)
                }])
                s.push([15000, function() { say("KEEPDJ " + name + " after " + trackState(d)); verify(c) }])
            }
            cycle("hold", function() {}, function(c) { check("paused-deck-kept", c.acted && loaded() && Math.abs(posMs(d) - c.kept) <= 500 && paused(), "kept=" + Math.round(c.kept) + " " + trackState(d)) })
            // Each DJ cycle starts from the kept 0:05 again.
            const back5 = () => s.push([2000, function() { tr("/Engine/Deck" + d + "/Track/SetSongPosition").value = 0.25 }])
            const jump = (t) => { tr("/Engine/Deck" + d + "/Track/SetSongPosition").value = t }
            back5()
            cycle("hotcue-0.5", function() { jump(0.025) },   // 0.5 s of the 20 s track
                function(c) { check("dj-jump-to-0.5s-left-alone", c.acted && loaded() && Math.abs(posMs(d) - 500) <= 100, trackState(d)) })
            back5()
            // A hot cue on a paused deck plays while the pad is held (stock "Paused Hot Cue Behavior"): jump, play, release.
            cycle("hotcue-0-held", function(c) { jump(0); tr("/Engine/Deck" + d + "/Play").state = true; c.playAt = Date.now() },
                function(c) { check("dj-hot-cue-at-0s-held-left-alone", c.acted && c.released && loaded() && paused() && posMs(d) < 3000, trackState(d)) },
                function(c) { if (c.playAt && !c.released && Date.now() - c.playAt >= 300) { tr("/Engine/Deck" + d + "/Play").state = false; c.released = true } })
            back5()
            cycle("jump-0-bare", function() { jump(0) },
                function(c) { say("KEEPDJ INFO bare jump to 0:00 at the landing (inside Engine's cue windows; known limit) ends at " + Math.round(posMs(d)) + " ms") })
            back5()
            cycle("reload", function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d).url = DATA + "fxled-b.wav" },
                function(c) {
                    // Left alone: if Engine reloads it, it stays where Engine put it (its start); if Engine ignores a load
                    // of the track already on the deck, nothing moves.
                    const reloaded = ctx.loadEdges > c.edges
                    check("dj-same-track-load-left-alone", c.acted && loaded() && (reloaded ? posMs(d) < 1000 : Math.abs(posMs(d) - c.kept) <= 100), "engineReloaded=" + reloaded + " " + trackState(d))
                })
        } else if (mode === "keepoverlap") {
            // Review 3 of 49d5e4e5 on a real Engine: the DJ loads a track while the keeper's own load is still on its way
            // (the first moment the deck shows loading after the switch back). The keeper must not move the DJ's load; what
            // Engine does with two loads is traced (KSIG), and the keeper's line is in the log.
            const DATA = "file:///data/music/", d = 4
            const slow = board === "JP24" || board === "RMZ2" ? 3 : 1
            const loaded = () => !!(tr("/Engine/Deck" + d + "/Track/SongLoaded") || {}).state
            const loading = () => !!(tr("/Engine/Deck" + d + "/Track/SongLoading") || {}).state
            const net = () => String((tr("/Engine/Deck" + d + "/Track/TrackNetworkPath") || {}).string || "")
            const check = (name, ok, detail) => { probe.checks++; if (!ok) probe.fails++; say("CHECK " + (ok ? "PASS" : "FAIL") + "|" + name + "|" + detail) }
            const ctx = {back: 0, rises: 0, landings: 0, unloads: 0}
            s.push([3000, function() {
                const o = PlanckGUI.views.onBoardingController
                if (o) { o.close(); if (typeof o.onIgnoreOnBoarding === "function") o.onIgnoreOnBoarding() }
                for (const k of ["Track/SongLoading", "Track/SongLoaded", "Track/SongAnalyzed", "PlayState"]) {
                    const t = tr("/Engine/Deck" + d + "/" + k)
                    if (!t) continue
                    const kk = k
                    t.stateChanged.connect(function() {
                        if (kk === "Track/SongLoading" && t.state) ctx.rises++
                        if (kk === "Track/SongLoaded") { if (t.state) ctx.landings++; else ctx.unloads++ }
                        say("KSIG +" + (Date.now() - ctx.back) + "ms " + kk + " " + t.state + " pos=" + Math.round(posMs(d)) + " net=" + net().replace(/.*\//, ""))
                    })
                }
                say("KEEPOV start")
            }],
                [3000 * slow, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d).url = DATA + "fxled-b.wav" }],
                [800 * slow, function() { tr("/Engine/Deck" + d + "/Track/SetSongPosition").value = 0.25 }],
                [1500 * slow, function() { say("KEEPOV before " + trackState(d)) }])
            const cycle = (name, track, verify) => {
                const c = {}
                s.push([1500, function() { c.kept = posMs(d); selectInputNamed(d, /line/i) }],
                    [5000 * slow, function() {}],
                    [50, function() { say("KEEPOV " + name + " back to Engine"); selectInputNamed(d, /engine/i); c.back = ctx.back = Date.now(); c.r0 = ctx.rises; c.l0 = ctx.landings; c.u0 = ctx.unloads }])
                for (let i = 0; i < 60; i++) s.push([50, function() {   // the AZ04 sandbox runs these about 1 s apart
                    if (c.acted || !loading()) return
                    c.acted = true
                    say("KEEPOV " + name + " keeper's load seen +" + (Date.now() - c.back) + "ms; DJ loads " + track + " " + trackState(d))
                    tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d).url = DATA + track
                }])
                s.push([15000, function() {
                    c.rises = ctx.rises - c.r0; c.landings = ctx.landings - c.l0; c.unloads = ctx.unloads - c.u0
                    say("KEEPOV " + name + " after rises=" + c.rises + " landings=" + c.landings + " unloads=" + c.unloads + " net=" + net().replace(/.*\//, "") + " " + trackState(d))
                    verify(c)
                }])
            }
            // The same track: if Engine shows the DJ's load (a second loading rise, an unload or a second landing) the deck
            // is the DJ's and stays where Engine put it; if Engine shows nothing of it, only the keeper's load happened.
            cycle("same", "fxled-b.wav", function(c) {
                const djSeen = c.rises > 1 || c.unloads > 0 || c.landings > 1
                check("dj-same-track-load-during-restore-left-alone", c.acted && loaded() && (djSeen ? posMs(d) < 1000 : Math.abs(posMs(d) - c.kept) <= 100), "djSeen=" + djSeen + " " + trackState(d))
            })
            s.push([2000, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d).url = DATA + "fxled-b.wav" }],
                [1500 * slow, function() { tr("/Engine/Deck" + d + "/Track/SetSongPosition").value = 0.25 }])
            // Another track: whatever Engine does, the keeper never moves it.
            cycle("other", "fxled-a.wav", function(c) {
                check("dj-other-track-load-during-restore-left-alone", c.acted && loaded() && (/fxled-a/.test(net()) ? posMs(d) < 1000 : Math.abs(posMs(d) - c.kept) <= 100), "net=" + net().replace(/.*\//, "") + " " + trackState(d))
            })
        } else if (mode === "keeptrace2") {
            // The restore's first seconds on a real Engine, 50 ms apart: position, load, analysis and play/cue signals of
            // deck 4 from the moment the channel is back (to tell Engine's own moves from a DJ's).
            const DATA = "file:///data/music/", d = 4
            const slow = board === "JP24" || board === "RMZ2" ? 3 : 1
            const ctx = {last: -2}
            s.push([3000, function() {
                const o = PlanckGUI.views.onBoardingController
                if (o) { o.close(); if (typeof o.onIgnoreOnBoarding === "function") o.onIgnoreOnBoarding() }
                for (const k of ["Track/SongLoaded", "Track/SongLoading", "PlayState", "Track/CueAction", "Track/SongAnalyzed", "ExternalScratchWheelTouch"]) {
                    const t = tr("/Engine/Deck" + d + "/" + k)
                    if (!t) continue
                    const kk = k, show = () => "s=" + t.state + " v=" + t.value + " str=" + JSON.stringify(t.string)
                    t.stateChanged.connect(function() { say("SIG +" + (Date.now() - (ctx.back || 0)) + "ms " + kk + " " + show() + " pos=" + Math.round(posMs(d))) })
                    if (t.valueChanged) t.valueChanged.connect(function() { say("SIGV +" + (Date.now() - (ctx.back || 0)) + "ms " + kk + " " + show() + " pos=" + Math.round(posMs(d))) })
                }
            }],
                [3000 * slow, function() { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d).url = DATA + "fxled-b.wav" }],
                [800 * slow, function() { tr("/Engine/Deck" + d + "/Track/SetSongPosition").value = 0.25 }],
                [1500 * slow, function() { say("KT2 before " + trackState(d)) }],
                [5000 * slow, function() { selectInputNamed(d, /line/i) }],
                [50, function() { ctx.back = Date.now(); say("KT2 back to Engine"); selectInputNamed(d, /engine/i) }])
            for (let i = 0; i < 400; i++) s.push([50, function() {
                const p = Math.round(posMs(d))
                if (p !== ctx.last) { say("POS +" + (Date.now() - ctx.back) + "ms " + p + " loaded=" + !!(tr("/Engine/Deck" + d + "/Track/SongLoaded") || {}).state); ctx.last = p }
            }])
        } else if (mode === "keep") {
            // The pack keeps a deck's track across its channel's LINE switch (fx-led-sandbox.sh with FXLED_SUITE for
            // stream-sync and FXLED_MEDIA=LINEKEEP for a drive holding stick-a.wav / stick-b.wav). Engine's log hides
            // volume names, so a logged net:// name is not the one Engine holds; stream-sync's answer names the file. The probe writes RequestLineIn as the PRIME 4 / 4+
            // switch's assignment does; stock unloads the deck, the pack must load the same track back, paused, within
            // one beat (the test tracks click every 0.5 s).
            const STICK = "file:///media/LINEKEEP/music/", DATA = "file:///data/music/", LOCKP = "/Client/Preferences/Profile/Application/LockPlayingDeck"
            const ld = (d, url) => { say("KEEP load deck" + d + " " + url); tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + d).url = url }
            const req = (ch, v) => { tr("/Engine/Mixer/Channel" + ch + "/RequestLineIn").value = v }
            const net = (d) => String((tr("/Engine/Deck" + d + "/Track/TrackNetworkPath") || {}).string || "")
            const loaded = (d) => !!(tr("/Engine/Deck" + d + "/Track/SongLoaded") || {}).state
            const playingNow = (d) => !!(tr("/Engine/Deck" + d + "/PlayState") || {}).state
            const check = (name, ok, detail) => { probe.checks++; if (!ok) probe.fails++; say("CHECK " + (ok ? "PASS" : "FAIL") + "|" + name + "|" + detail) }
            const lib = () => !!(tr("/GUI/ShowBrowseView") || {}).state
            // What stream-sync answers the pack for a deck's track name (GET /v1/enginex/line-keep).
            const ask = (d) => {
                try {
                    const x = new XMLHttpRequest()
                    x.open("GET", "http://127.0.0.1:8080/v1/enginex/line-keep?net=" + encodeURIComponent(net(d)), false)
                    x.send()
                    return "net=" + JSON.stringify(net(d)) + " answer=" + x.status + " " + String(x.responseText || "").trim()
                } catch (e) { return "net=" + JSON.stringify(net(d)) + " answer=error " + e }
            }
            const ctx = {}
            const restore = (name, d, url, posNorm, play) => [
                [2500, function() { ld(d, url) }],
                [800, function() { tr("/Engine/Deck" + d + "/Track/SetSongPosition").value = posNorm; if (play) tr("/Engine/Deck" + d + "/Play").state = true }],
                [1200, function() { say("KEEP " + name + " before " + trackState(d)); say("KEEP " + name + " " + ask(d)) }],
                [1500, function() { ctx[name] = {net: net(d), pos: posMs(d), lib: lib()}; say("KEEP " + name + " request 1 at " + Math.round(ctx[name].pos) + " library=" + lib()); req(d, 1) }],
                [50, function() { say("KEEP " + name + " on LINE " + trackState(d) + " " + dlg()); check(name + " stock-unloads", !loaded(d), trackState(d)) }],
                [6000, function() { say("KEEP " + name + " request 0"); req(d, 0) }],
                [50, function() { const c = ctx[name], dp = Math.abs(posMs(d) - c.pos)
                    check(name, loaded(d) && net(d) === c.net && dp <= 500 && !playingNow(d), "net=" + (net(d) === c.net ? "same" : JSON.stringify(net(d)))
                        + " kept=" + Math.round(c.pos) + " now=" + Math.round(posMs(d)) + " off=" + Math.round(dp) + "ms " + trackState(d))
                    check(name + " library-as-before", lib() === c.lib, "before=" + c.lib + " now=" + lib()) }]
            ]
            // A fresh sandbox /data shows stock's first-start wizard (and, without a known drive, maybe the Source screen):
            // dialogs (root.dialogOpen) the pack waits for. A set-up deck shows neither; close them the stock way first
            // (as doc-shots.sh does).
            const dlg = () => "dialogOpen=" + (typeof root !== "undefined" && root ? root.dialogOpen : "?")
                + " source=" + !!(PlanckGUI.views.sourceScreenView && PlanckGUI.views.sourceScreenView.visible) + " library=" + lib()
            s.push([3000, function() { say("KEEP networkId=" + JSON.stringify((tr("/Network/NetworkId") || {}).string) + " " + dlg()) }],
                [1500, function() {
                    const o = PlanckGUI.views.onBoardingController
                    if (o) { o.close(); if (typeof o.onIgnoreOnBoarding === "function") o.onIgnoreOnBoarding() }
                    const v = PlanckGUI.views.sourceScreenView; if (v && v.visible) v.close()
                    say("KEEP first-start wizard and Source screen closed " + dlg()) }],
                [50, function() { say("KEEP before cases " + dlg()) }])
            // 1. A playing track on a drive (deck 1); 2. a paused track on /data (deck 2).
            s = s.concat(restore("restore-playing-drive", 1, STICK + "stick-a.wav", 0.4, true))
            s = s.concat(restore("restore-paused-data", 2, DATA + "fxled-b.wav", 0.25, false))
            // 2a. A name with '#', '?' and '%' (review 49d5e4e5): the restore URL must name that file, not a cut-off one.
            s = s.concat(restore("restore-special-name", 2, STICK + "stick%20%232%20%3Ftake%20100%25.wav", 0.3, false))
            // 2b. The library on screen (the usual PRIME 4 / 4+ screen): Engine's load of a file leaves it; it comes back.
            s.push([800, function() { const b = tr("/GUI/ShowBrowseView"); if (b) b.state = true; say("KEEP library shown " + lib()) }])
            s = s.concat(restore("restore-library-on-screen", 1, STICK + "stick-a.wav", 0.6, false))
            s.push([800, function() { const b = tr("/GUI/ShowBrowseView"); if (b) b.state = false; say("KEEP library closed " + lib()) }])
            // 3. The DJ loads another track while the channel is on LINE: it stays.
            s.push([1500, function() { ctx.n = {old: net(1)}; say("KEEP new-track request 1 " + trackState(1)); req(1, 1) }],
                [3000, function() { ld(1, STICK + "stick-b.wav") }],
                [500, function() { ctx.n.net = net(1); ctx.n.pos = posMs(1); say("KEEP new-track on LINE " + trackState(1)) }],
                [6000, function() { say("KEEP new-track request 0"); req(1, 0) }],
                [50, function() { check("new-track-kept", loaded(1) && ctx.n.net !== ctx.n.old && net(1) === ctx.n.net && Math.abs(posMs(1) - ctx.n.pos) < 100,
                    "old=" + JSON.stringify(ctx.n.old.split("/").pop()) + " new=" + JSON.stringify(net(1).split("/").pop()) + " pos " + Math.round(ctx.n.pos) + "->" + Math.round(posMs(1)) + " " + trackState(1)) }])
            // 4. Lock Playing Deck on: the track still comes back, the preference is untouched, and stock's lock still holds
            // a playing deck (its DeckProtectFilter blocks Track/NextTrack; the controller's LOAD reads the same preference).
            s.push([500, function() { const lk = tr(LOCKP); if (lk) lk.string = "On"; say("KEEP lock " + (lk ? lk.string : "-")) }])
            s = s.concat(restore("restore-playing-locked", 2, DATA + "fxled-b.wav", 0.5, true))
            s.push([1500, function() { tr("/Engine/Deck2/Play").state = true; ctx.l = {net: net(2)} }],
                [2000, function() { say("KEEP lock " + ((tr(LOCKP) || {}).string) + " NextTrack on the playing deck " + trackState(2)); const n = tr("/Engine/Deck2/Track/NextTrack"); if (n) n.state = true }],
                [2000, function() { check("lock-holds-playing-deck", (tr(LOCKP) || {}).string === "On" && loaded(2) && net(2) === ctx.l.net && playingNow(2), "lock=" + (tr(LOCKP) || {}).string + " " + trackState(2)) }],
                [800, function() { tr("/Engine/Deck2/Play").state = false; const lk = tr(LOCKP); if (lk) lk.string = "Off" }])
            // 5. A plain eject (as the Bluetooth assignment unloads, #339) is not undone, nor by a later LINE switch.
            s.push([3000, function() { const u = tr("/Engine/Deck2/TryUnload"); if (u) u.trigger(); say("KEEP eject deck2") }],
                [1000, function() { say("KEEP eject request 1 " + trackState(2)); req(2, 1) }],
                [1500, function() { req(2, 0) }],
                [5000, function() { check("eject-not-restored", !loaded(2), trackState(2)) }])
            // 6. Fifty fast toggles (40-250 ms) on a paused track.
            s.push([2500, function() { ld(2, DATA + "fxled-b.wav") }],
                [800, function() { tr("/Engine/Deck2/Track/SetSongPosition").value = 0.3 }],
                [1500, function() { ctx.f = {net: net(2), pos: posMs(2)}; say("KEEP toggles before " + trackState(2)) }])
            for (let i = 0; i < 50; i++) s.push([40 + Math.floor(rand() * 210), function() { req(2, 1) }], [40 + Math.floor(rand() * 210), function() { req(2, 0) }])
            s.push([8000, function() { say("KEEP toggles done " + trackState(2)) }],
                [50, function() { const dp = Math.abs(posMs(2) - ctx.f.pos)
                    check("fifty-toggles", loaded(2) && net(2) === ctx.f.net && dp <= 500 && !playingNow(2), "kept=" + Math.round(ctx.f.pos) + " now=" + Math.round(posMs(2)) + " " + trackState(2)) }])
            // 7. The drive is pulled while the channel is on LINE: the deck stays empty (deck 1 holds stick-b from the drive).
            s.push([1500, function() { ctx.p = {net: net(1)}; say("KEEP pull request 1 " + trackState(1)); say("KEEP pull " + ask(1)); req(1, 1) }],
                [6000, function() { say("KEEP PULL-DRIVE") }],
                [8000, function() { say("KEEP pull after " + ask(1)); say("KEEP pull request 0"); req(1, 0) }],
                [50, function() { check("pulled-drive-empty", !loaded(1), "kept " + JSON.stringify(ctx.p.net.split("/").pop()) + " " + trackState(1)) }],
                [3000, function() { check("engine-alive", true, "deck1 " + trackState(1) + " deck2 " + trackState(2)) }])
        } else if (mode === "btx") {
            // #339 steps with the real touchscreen X (the pack's BluetoothDeckInfo.onClose), each deck, then the jog;
            // plus the property check the first fix relied on: does Engine take "" / "-1" for DeckNumber?
            s = s.concat(info("boot"), health("boot"))
            for (const d of [2, 1]) {
                const deckName = "Deck " + d
                s.push([50, function() { mark("btx-" + d); say("BTX deck" + d) }])
                s.push([3000, function() { btChannelNamed(deckName) }])
                s = s.concat(info("assigned"), healthSteps(d, "assigned-deck" + d, false))
                s.push([1500, function() { tapX(d) }])
                s = s.concat(info("closed"))
                s.push([3000, function() { load(d) }])
                s = s.concat(info("reloaded"), health("after-x-" + d))
            }
            for (const v of ["", "-1"]) {
                s.push([600, function() { btSet("2") }], [600, function() { btSet(v) }])
                s = s.concat(info("value-" + (v || "empty")), healthSteps(2, "value-" + (v || "empty"), v === "-1"))
                s.push([600, function() { btSet("-1") }])
            }
        } else if (mode === "bt") {
            s = s.concat(info("boot"), health("baseline"))
            for (const d of [2, 1]) for (const how of ["x", "x-patch", "menu", "toggle"]) s = s.concat(bt339(d, how))
        } else if (mode === "calibrate") {
            for (const e of ["msblsb", "lsbmsb", "rel"]) {
                s = s.concat([[50, function() { probe.enc = e; mark("enc-" + e); say("ENC " + e) }]], healthSteps(1, "enc-" + e))
            }
        } else {
            s = s.concat(health("baseline"))
            const acts = actions()
            for (let i = 0; i < stepsWanted; i++) {
                const a = acts[Math.floor(rand() * acts.length)]
                const name = a[0], n = i + 1
                s = s.concat([[50, function() { mark("step" + n + "-" + name); say("STEP " + n + " " + name) }]], a[1](), health("after-" + n + "-" + name))
            }
        }
        s = s.concat([[500, function() {
            say("SUMMARY checks=" + probe.checks + " fails=" + probe.fails)
            console.warn("JMID DONE|" + (probe.fails ? "FAIL" : "PASS") + "|" + probe.board + "-" + probe.arm + "|")
        }], [1000, function() { Planck.quit(QuitReasons.AnalyticsChange, true) }]])
        steps = s
    }
    Timer {
        interval: 20; running: true; repeat: true
        onTriggered: {
            const now = Date.now()
            if (probe.at >= probe.steps.length || now < probe.stepAt) return
            try { probe.steps[probe.at][1]() } catch (e) { console.warn("JMID ERROR|" + probe.at + "|" + e + "|") }
            probe.stepAt = now + probe.steps[probe.at][0]
            probe.at++
        }
    }
}
