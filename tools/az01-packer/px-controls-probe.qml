// Sandbox only (px-controls-sandbox.sh), never shipped: swapped in for the pack's QmlWarnings.qml. Moves the Beat FX controls of the
// real Engine the way the panel does and marks every step in the recording.
import QtQuick 2.12
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property string board: "@BOARD@"
    readonly property string plan: "@PLAN@"
    readonly property bool send: Config.audio.fx.sendEffectSlots > 0
    readonly property int unit: send ? 1 : 3
    readonly property string fx: send ? "/Engine/Mixer/DJFxUnit1/" : "/Engine/Mixer/Channel1/DJFx/"
    readonly property var ctl: root.scFxControllers[unit - 1] || null
    readonly property var view: ctl ? ctl.djFxView : null
    property var todo: []
    property int at: 0
    property int polls: 0

    function tr(path) { const p = Planck.getProperty(path); return p ? p.translator : null }
    function log(s) { console.warn("PXC " + s) }
    function mark(l) {
        const x = new XMLHttpRequest()
        x.open("GET", "http://127.0.0.1:8097/mark?l=" + l, false)
        x.send()
    }
    function val(t) {
        if (!t) return "-"
        for (const k of ["string", "state", "value"]) if (t[k] !== undefined) return typeof t[k] === "number" ? Number(t[k]).toFixed(4) : String(t[k])
        return "?"
    }
    function state() {
        const v = ["bpm=" + val(tr("/Engine/Deck" + deck + "/CurrentBPM"))]
        const list = view ? view.variantParameters : []
        for (let i = 0; i < list.length; ++i) v.push(list[i].label + "=" + list[i].valueText + "(" + list[i].value + ")" + (list[i].isTouchable ? "t" : "") + (list[i].ledOn ? "*" : ""))
        return "type=" + val(tr(fx + "Type")) + " on=" + val(tr(fx + "Active")) + " mix=" + val(tr(fx + "Mix")) + " sel=" + (ctl ? ctl.scFxSelected : "-") + " busy=" + (ctl ? ctl.scFxBusy : "-") + " | " + v.join(" ")
    }
    function param(label) {
        const list = view ? view.variantParameters : []
        for (let i = 0; i < list.length; ++i) if (list[i].label === label) return list[i]
        return null
    }
    function set(path, value) {
        const t = tr(path)
        if (!t) { log("NOPROP " + path); return }
        if (typeof value === "boolean") t.state = value; else if (typeof value === "string") t.string = value; else t.value = value
    }
    // The panel's Wet/Dry knob and FX button write to every channel of the unit (FxAssignmentConfig.channelNames).
    readonly property var paths: send ? [fx] : ["Channel1", "Channel2", "Channel3", "Channel4", "Main"].map(c => "/Engine/Mixer/" + c + "/DJFx/").filter(p => tr(p + "Mix"))
    function setAll(name, value) { for (const p of paths) if (typeof value !== "boolean" || val(tr(p + name)) !== (value ? "On" : "Off")) set(p + name, value) }
    function add(label, wait, fn, until) { todo.push({label: label, wait: wait, fn: fn, until: until}) }
    // Choose an effect as the list on the screen does, and switch the unit on again: stock turns it off when the type changes.
    function pick(name) { select(name); add("on", 250, () => setAll("Active", true)) }
    function select(name) { add("select:" + name.replace(/ /g, "_"), 900, () => ctl.scFxCommit(ctl.scFxNames.indexOf(name), false), () => !ctl.scFxBusy && val(tr(fx + "Type")) === (name.indexOf("(PX)") > 0 ? "Flanger" : name)) }
    function common() {
        add("views", 300, () => {
            const v = PlanckGUI.views
            if (v.outOfBoxUpdateScreenShowing) v.outOfBoxUpdateScreenShowing = false
            if (v.onBoardingController) { v.onBoardingController.close(); if (v.onBoardingController.onIgnoreOnBoarding) v.onBoardingController.onIgnoreOnBoarding() }
            if (v.sourceScreenView) v.sourceScreenView.close()
            root.scUiLoaded = true
        })
        add("mixer", 300, () => {
            for (const c of [1, 2, 3, 4]) { const p = "/Engine/Mixer/Channel" + c + "/"; if (tr(p + "Volume/Level")) { set(p + "Volume/Level", 1.0); set(p + "Trim/Knob", 0.5) } }
            set("/Engine/Mixer/CrossfaderPosition", 0.5)
        })
        add("load", 1500, () => { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck1").url = "file:///data/music/" + track + ".wav" },
            () => { const t = tr("/Engine/Deck1/Track/SongLoaded"); return !!(t && t.state) })
        add("play", 1000, () => set("/Engine/Deck1/Play", true))
    }
    function look() {
        common()
        add("config", 100, () => {
            // Never walk Config: reading an unknown key makes Engine quit.
            log("FXNAMES " + (ctl ? ctl.scFxNames.join(",") : "no controller"))
            for (const base of ["DJFxUnit1", "DJFxUnit2", "Channel1/DJFx", "Channel2/DJFx", "Channel3/DJFx", "Channel4/DJFx", "Main/DJFx"]) {
                const v = []
                for (const n of ["Type", "Active", "Assigned", "Mix", "Rate", "Parameter", "FilterCutoff", "FxHwParamTwist", "FxHwParamTarget", "IncrementBeats", "DecrementBeats", "Tempo", "BPM"]) {
                    const t = tr("/Engine/Mixer/" + base + "/" + n)
                    if (t) v.push(n + "=" + val(t))
                }
                log("PROPS " + base + " " + v.join(" "))
            }
            for (const n of ["CurrentBPM", "BPM", "SongPosition"]) log("DECK " + n + "=" + val(tr("/Engine/Deck1/Track/" + n)))
            for (const n of ["CurrentBPM", "Speed", "BPM"]) log("DECK " + n + "=" + val(tr("/Engine/Deck1/" + n)))
        })
        add("assign", 300, () => { set("/Engine/Mixer/Channel1/DJFx/Assigned", true) })
        select("Flanger")
        add("on", 1000, () => setAll("Active", true))
        add("wet", 1000, () => setAll("Mix", 1.0))
        const controls = () => {
            add("beats-", 350, () => param("Beats").decValue())
            add("beats-", 350, () => param("Beats").decValue())
            add("beats+", 350, () => param("Beats").incValue())
            add("feedback0.3", 350, () => { param("Feedback").value = 0.3 })
            add("freq0.2", 350, () => { param("Frequency").value = 0.2 })
            add("freq0.8", 350, () => { param("Frequency").value = 0.8 })
            add("freq0.5", 350, () => { param("Frequency").value = 0.5 })
            for (let k = 0; k < 4; ++k) {
                add("twist-", 350, () => tr(fx + "FxHwParamTwist").decValue(1, 1))
                add("push", 350, () => { tr(fx + "FxHwParamPush").state = true; tr(fx + "FxHwParamPush").state = false })
            }
        }
        controls()
        select("Dub Echo (PX)")
        controls()
        add("assign2", 500, () => set("/Engine/Mixer/Channel2/DJFx/Assigned", true))
        add("beats-", 350, () => param("Beats").decValue())
        add("unassign1", 500, () => set("/Engine/Mixer/Channel1/DJFx/Assigned", false))
        add("beats-", 350, () => param("Beats").decValue())
        add("assign1", 500, () => set("/Engine/Mixer/Channel1/DJFx/Assigned", true))
        add("off", 500, () => setAll("Active", false))
        add("beats-", 350, () => param("Beats").decValue())
        add("on", 500, () => setAll("Active", true))
        select("Echo")
        select("Spiral (PX)")
        add("beats+", 350, () => param("Beats").incValue())
        add("end", 500, () => {})
    }
    property string track: "pxc-clicks"
    property int deck: 1
    // One division, as the panel makes it: the Time knob where it is on Beats, else the beat buttons (PRIME 4).
    function turn(up) {
        const knob = param("Beats").ledOn
        for (const p of paths) {
            const t = tr(p + (knob ? "FxHwParamTwist" : up ? "IncrementBeats" : "DecrementBeats"))
            if (!knob) { t.state = true; t.state = false } else if (up) t.incValue(1, 1); else t.decValue(1, 1)
        }
    }
    function beats(want) {
        let from = -1, wait = 0
        const step = () => { // the next step when the deck shows the last one
            const p = param("Beats")
            if (wait > 0 && p.value === from) { --wait; return false }
            if (p.value === want) return true
            from = p.value; wait = 5
            turn(from < want)
            return false
        }
        add("beats:" + want, 200, step, step)
    }
    function slider(label, v, wait) { add(label + ":" + v, wait || 200, () => { param(label).value = v }) }
    // The unit on one channel, as the assign switch of the SC LIVE and the buttons of the PRIME GO leave it.
    function assign(channel) {
        for (const c of ["Channel1", "Channel2", "Channel3", "Channel4", "Main"]) {
            const t = tr("/Engine/Mixer/" + c + "/DJFx/Assigned")
            if (t) { log("ASSIGNED " + c + " was " + val(t)); if (c !== channel) t.state = false }
        }
        set("/Engine/Mixer/" + channel + "/DJFx/Assigned", true)
    }
    function start(name) {
        track = name
        common()
        if (!send) add("assign", 400, () => assign("Channel1"))
        else add("assign", 300, () => set("/Engine/Mixer/Channel1/FxSlot1", true))
        select("Echo")
        add("on", 300, () => { setAll("Active", true); setAll("Mix", 1.0) })
    }
    // Half wet: every burst of the click track stays, and the effect's repeats follow it.
    function echo() {
        start("pxc-clicks")
        const listen = 4300
        add("half", 100, () => setAll("Mix", 0.5))
        pick("Spiral (PX)"); add("m:Spiral:1:start", listen, () => {})
        beats(0.5); add("m:Spiral:0.5", listen, () => {})
        slider("Feedback", 0.1); add("m:Spiral:0.5:low", listen, () => {})
        pick("Pitch Echo (PX)"); slider("Feedback", 0.8); beats(0.75); add("m:Pitch_Echo:0.75", listen, () => {})
        pick("Dub Echo (PX)"); beats(0.5); add("m:Dub_Echo:0.5", listen, () => {})
        slider("Feedback", 0.1); add("m:Dub_Echo:0.5:low", listen, () => {})
        pick("Space (PX)"); slider("Feedback", 0.8); add("m:Space_tail:1", listen, () => {})
        slider("Feedback", 0.1); add("m:Space_tail:1:low", listen, () => {})
    }
    // Full wet on steady noise: Slip Roll's loop, the flanger's sweep, FX Frequency, Space's tone, and the same after stock effects
    // in between and at another tempo.
    function tone() {
        start("pxc-noise")
        pick("Slip Roll (PX)"); add("m:Slip_Roll:0.25:start", 1500, () => {})
        beats(1); add("m:Slip_Roll:1", 2200, () => {})
        beats(0.5); add("m:Slip_Roll:0.5", 1500, () => {})
        pick("Jet Flanger (PX)"); beats(1); add("m:Jet_Flanger:1", 3200, () => {})
        beats(2); add("m:Jet_Flanger:2", 4200, () => {})
        pick("Space (PX)"); add("m:Space:1:start", 1800, () => {})
        slider("Frequency", 0.2); add("m:Space:1:f0.2", 1500, () => {})
        slider("Frequency", 0.8); add("m:Space:1:f0.8", 1500, () => {})
        slider("Frequency", 0.5); beats(16); add("m:Space:16", 1500, () => {})
        pick("Echo"); pick("Flanger"); add("m:Flanger:16:start", 300, () => {})
        pick("Slip Roll (PX)"); beats(1)
        add("speed", 800, () => set("/Engine/Deck1/Speed", 0.75)) // the pitch fader, past the middle
        add("m:Slip_Roll:1:fast", 2200, () => {})
    }
    // The other channel with its own track and tempo, a new track under a running effect, the units together.
    function second() {
        start("pxc-noise")
        pick("Slip Roll (PX)"); beats(0.5)
        add("deck2", 1500, () => { tr("/Client/Librarian/AddToDatabaseAndLoadToDeck2").url = "file:///data/music/pxc-noise.wav" },
            () => { const t = tr("/Engine/Deck2/Track/SongLoaded"); return !!(t && t.state) })
        add("play2", 900, () => { set("/Engine/Deck1/Play", false); set("/Engine/Deck2/Speed", 0.75); set("/Engine/Deck2/Play", true); deck = 2 })
        if (!send) add("assign2", 400, () => assign("Channel2"))
        else add("assign2", 300, () => set("/Engine/Mixer/Channel2/FxSlot1", true))
        pick("Slip Roll (PX)")
        add("again", 400, () => setAll("Active", false)); add("on", 300, () => setAll("Active", true))
        add("m:Slip_Roll:0.5:deck2", 2000, () => {})
        beats(0.25); add("m:Slip_Roll:0.25:deck2", 1500, () => {})
        add("newtrack", 1500, () => { set("/Engine/Deck2/Play", false); tr("/Client/Librarian/AddToDatabaseAndLoadToDeck2").url = "file:///data/music/pxc-noise2.wav" },
            () => { const t = tr("/Engine/Deck2/Track/SongLoaded"); return !!(t && t.state) })
        add("play2", 900, () => set("/Engine/Deck2/Play", true))
        add("on", 400, () => { setAll("Active", false) }); add("on", 300, () => setAll("Active", true))
        add("m:Slip_Roll:0.25:newtrack", 1500, () => {})
    }
    // One step at a time on every path stock has: the view's own step (nothing calls it where the bar is not touchable), the Time
    // knob on one channel and on all of them (one turn writes to every channel of FxAssignmentConfig), the beat buttons, the knob's
    // push from Beats to Feedback to Frequency. The log has the time of every step and of every value it shows.
    Connections { target: probe.view ? probe.param("Beats") : null; function onValueChanged() { if (probe.plan === "steps") probe.log("BEATS " + target.value + " at " + Date.now()) } }
    function shown() { return ["Beats", "Feedback", "Frequency"].map(l => { const p = param(l); return p ? l + "=" + p.valueText + (p.ledOn ? "*" : "") : l + "=-" }).join(" ") }
    function step(kind, up, on) {
        add(kind, 450, () => {
            const from = shown()
            for (const p of kind === "view" ? [""] : on) {
                const t = kind === "view" ? param("Beats") : tr(p + (kind === "knob" ? "FxHwParamTwist" : kind === "push" ? "FxHwParamPush" : up ? "IncrementBeats" : "DecrementBeats"))
                if (!t) { log("NOPROP " + kind + " " + p); continue }
                if (kind === "knob") { if (up) t.incValue(1, 1); else t.decValue(1, 1) } else if (kind === "view") { if (up) t.incValue(); else t.decValue() } else { t.state = true; t.state = false }
            }
            log("STEPPING " + kind + (up ? "+ " : "- ") + (kind === "view" ? "" : on.map(p => p.split("/")[3]).join(",")) + " | " + from + " -> " + shown())
        })
    }
    function steps() {
        const all = paths, one = [paths[0]], last = [paths[paths.length - 1]]
        start("pxc-noise")
        for (const name of ["Flanger", "Jet Flanger (PX)"]) {
            pick(name); add("settle", 1500, () => {})
            step("view", false); step("view", true)
            for (const on of [one, last, all]) { step("knob", false, on); step("knob", true, on); step("button", false, on); step("button", true, on) }
        }
        step("push", true, all); step("knob", false, all); step("knob", false, all)
        step("push", true, all); for (const k of [1, 2, 3, 4]) step("knob", false, all)
        step("push", true, all); step("knob", false, all)
        add("nowhere", 500, () => { for (const p of paths) set(p + "Assigned", false) })
        step("knob", true, one); step("button", false, one); step("view", true)
    }
    // PXC_THEN=restart: what the unit comes back with, and that a PX effect chosen then follows its controls.
    function restart() {
        add("m:any:0:restarted", 300, () => {})
        start("pxc-noise")
        pick("Slip Roll (PX)"); beats(0.5); add("m:Slip_Roll:0.5", 1600, () => {})
    }
    Timer {
        id: stepper
        interval: 100
        onTriggered: {
            const prev = probe.at > 0 ? probe.todo[probe.at - 1] : null
            if (prev && prev.until && probe.polls >= 0) {
                let ok = false
                try { ok = !!prev.until() } catch (e) {}
                if (!ok && ++probe.polls < 200) { interval = 100; start(); return }
                if (!ok) probe.log("ERROR " + prev.label + " never completed: " + probe.state())
                probe.polls = -1
                interval = prev.wait
                start()
                return
            }
            probe.polls = 0
            if (prev) probe.log("STEP " + prev.label + " " + probe.state())
            if (probe.at >= probe.todo.length) { probe.mark("end"); probe.log("DONE|"); return }
            const s = probe.todo[probe.at++]
            probe.mark(s.label)
            try { s.fn() } catch (e) { probe.log("ERROR " + s.label + " " + e) }
            interval = s.until ? 100 : s.wait
            start()
        }
    }
    Timer {
        interval: 200; repeat: true; running: true
        property int tries: 0
        onTriggered: {
            ++tries
            const ready = typeof PlanckGUI !== "undefined" && PlanckGUI.views && probe.view && probe.ctl.scFxEnabled
            if (!ready && tries < 100) return
            stop()
            if (!ready) { probe.log("ERROR no PX effects on this board"); probe.log("DONE|"); return }
            probe.log("READY after " + tries / 5 + " s board=" + probe.board + " unit=" + probe.unit)
            probe[probe.plan]()
            stepper.start()
        }
    }
}
