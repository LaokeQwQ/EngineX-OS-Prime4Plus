import QtQuick 2.9
import Planck 1.0

// Real-Engine probe (#333, #506): every capture channel carries its own tone (SBX_TONES=1). Switches one mixer channel
// at a time to its line input and says when, so the output's tones name the capture pair Engine reads for it. Then the
// same for the microphones and AUX, where Engine mixes them itself.
Item {
    id: probe
    property int step: 0
    property double readyAt: Date.now() + 2000
    function say(m) { console.warn("DVSSBX|TONES " + m + "|") }
    function opt(p) { try { const prop = Planck.getProperty(p); return prop ? prop.translator : null } catch (e) { return null } }
    function set(p, key, v) { const t = opt(p); if (t) t[key] = v; else say("missing " + p) }
    readonly property bool software: Config.audio.hasSoftwareLineIn // the Mixer Menu's Line In (SC LIVE 4, PRIME 4 G2)
    readonly property var inputs: ["Mic1", "Mic2", "Aux"]
    // Where the unit's faders and knobs are software (64-bit units), nobody turned them up yet.
    function level(p, v) { const t = opt("/Engine/Mixer/" + p); if (t) t.value = v }
    function open(name) { for (const n of inputs) { const t = opt("/Engine/Mixer/" + n + "/Active"); if (t) t.state = n === name } }
    function input(name) {
        open(name)
        if (opt("/Engine/Mixer/" + name + "/Active")) say("select=" + name)
    }
    function aux(on) { // SYSTEM ONE's switch between AUX (on) and Bluetooth
        open("")
        const t = opt("/Engine/Mixer/BluetoothAuxSwitch/Toggle")
        if (!t) return
        t.state = on
        level("BluetoothAuxSwitch/Volume", 1)
        say("select=" + (on ? "SwitchOn" : "SwitchOff"))
    }
    // The channels of the stock Mixer Menu, each with its inputs ("Engine", "Line In", ...).
    function sections() {
        const out = [], m = PlanckGUI.views.mixerMenu, pages = m ? m.pages : null
        for (let i = 0; pages && i < pages.length; i++) if (pages[i] && pages[i].sections) for (const x of pages[i].sections) out.push(x)
        return out
    }
    function menu(ch) { // false: this channel has no line input
        const all = sections(), order = all.length === 4 ? [3, 1, 2, 4] : [1, 2] // as the channels stand on the panel
        let found = ch === 0
        for (let i = 0; i < all.length; i++) {
            const names = [...all[i].inputs], line = names.findIndex(n => /line|phono|aux/i.test(n)), engine = names.findIndex(n => /engine/i.test(n))
            if (order[i] === ch) { say("inputs " + ch + "=" + names.join(",")); found = line >= 0 }
            if (order[i] === ch && line >= 0) all[i].selectInput(line); else if (engine >= 0) all[i].selectInput(engine)
        }
        return found
    }
    function select(ch) {
        open("")
        for (let c = 1; c <= 4; c++) {
            if (!software) set("/Engine/Mixer/Channel" + c + "/RequestLineIn", "value", c === ch ? 1 : 0)
            level("Channel" + c + "/Volume/Level", 1)
            level("Channel" + c + "/Trim/Knob", 0.5)
        }
        level("CrossfaderPosition", 0.5)
        for (const n of ["Output", "Booth", "Zone", "Mic1", "Mic2"]) level(n + "/Volume/Level", 0.8)
        if (software && !menu(ch)) return
        say("select=" + ch)
    }
    function state() {
        let s = ""
        for (let c = 1; c <= 4; c++) {
            const l = opt("/Engine/Mixer/Channel" + c + "/Line")
            s += (l ? (l.state ? 1 : 0) : "?")
        }
        say("line=" + s)
    }
    readonly property var steps: [
        [4000, function() { select(0) }], [3000, function() { state() }],
        [4000, function() { select(1) }], [0, function() { state() }],
        [4000, function() { select(2) }], [0, function() { state() }],
        [4000, function() { select(3) }], [0, function() { state() }],
        [4000, function() { select(4) }], [0, function() { state() }],
        [1000, function() { select(0) }],
        [4000, function() { input("Mic1") }], [4000, function() { input("Mic2") }], [4000, function() { input("Aux") }],
        [4000, function() { aux(true) }], [4000, function() { aux(false) }],
        [5000, function() { say("select=end"); Planck.quit(QuitReasons.AnalyticsChange, true) }]
    ]
    Timer {
        interval: 100; running: true; repeat: true
        onTriggered: {
            if (Date.now() < probe.readyAt || probe.step >= probe.steps.length) return
            try { probe.steps[probe.step][1]() } catch (e) { say("ERROR step=" + probe.step + " " + e) }
            probe.readyAt = Date.now() + probe.steps[probe.step][0]
            probe.step++
        }
    }
}
