import QtQuick 2.12
import Planck 1.0

// #509 part 1, sandbox only (swapped in for the pack's QmlWarnings.qml by fx-led-sandbox.sh, never shipped): hidden Beat FX
// leave the touch list and the FX SELECT path, a running effect survives being hidden, and changes apply live.
// Run with FXLED_SUITE (stream-sync serves the settings the Web Console writes) and FXLED_SETTINGS=beatfx_hidden=...
//  - JP11 (PRIME GO): the real panel assignment loads and FX units exist, so the FX SELECT encoder is turned through the
//    panel fixture (JP21's panel loads too, but its sandbox builds no FX unit).
//  - JC11 (PRIME 4): Engine never accepts the sandbox panel (DFU), so where the PX selector runs the turns go through
//    the Planck actions the knob assignment writes (/GUI/Scripted/EngineXFx1Plus|Minus); without it only the list,
//    the live changes and Engine's own index (the screen-encoder path) are checked.
// Lines: "BFXH <board>-<arm>|<what>|", "BFXH CHECK|PASS|FAIL|<what>|"; ends with "BFXH DONE|PASS|FAIL|".
Item {
    id: probe
    visible: false
    readonly property string board: "@BOARD@"
    readonly property string arm: "@ARM@"
    // The FX SELECT encoder in the board's real assignment (JP11/JP21: <board>_Controller_Assignments.qml). JC11's panel
    // never loads in the sandbox; JP21 loads but has no FX unit there (no audio input), so JP11 carries the panel proof.
    readonly property var panel: ({ JP11: { ch: 4, cc: 33, push: 7 }, JP21: { ch: 15, cc: 35, push: 30 } })[board] || null
    readonly property var view: PlanckGUI.views.embeddedDJFx ? PlanckGUI.views.embeddedDJFx.fx1 : null
    readonly property string fxPath: Config.audio.fx.sendEffectSlots > 0 ? "/Engine/Mixer/DJFxUnit1/" : "/Engine/Mixer/Channel1/DJFx/"
    readonly property bool continuous: !!Config.device.hasDJFxContinuousKnobs
    property var steps: []
    property int at: 0
    property real stepAt: Date.now() + 9000
    property int fails: 0
    property var visited: []
    property string startHidden: ""
    property bool hw: false

    function say(s) { console.warn("BFXH " + board + "-" + arm + "|" + s + "|") }
    // Engine's log cuts a line at about 120 characters: long checks go on in MORE lines.
    function check(ok, what) {
        if (!ok) fails++
        console.warn("BFXH CHECK|" + (ok ? "PASS" : "FAIL") + "|" + what + "|")
        for (let i = 80; i < what.length; i += 80) console.warn("BFXH MORE|" + what.substr(i, 80) + "|")
    }
    function tr(path) { const p = Planck.getProperty(path); return p ? p.translator : null }
    function http(port, path, method) {
        try {
            const x = new XMLHttpRequest()
            x.open(method || "GET", "http://127.0.0.1:" + port + path, false)
            x.send()
            return { status: x.status, text: String(x.responseText || "") }
        } catch (e) { return { status: 0, text: String(e) } }
    }
    function names() { return view ? Array.from(view.effectsNames) : [] }
    function type() { const t = tr(fxPath + "Type"); return t ? String(t.string) : "" }
    function key(n) { return root.scBeatFxKey(n) }
    function isHidden(n) { return (root.scBeatFxHidden || []).map(key).indexOf(key(n)) >= 0 }
    function setHidden(list) { return http(8080, "/v1/enginex/ui?beatFxHidden=" + encodeURIComponent(list.join(",")), "POST") }
    // One FX SELECT step the way the board's hardware makes it.
    // JC11 without the PX selector: the continuous knob's fallback posts its turn on this property (DJFxSelectKnob
    // scFxHideTurn); the probe writes it the same way.
    property int turnSeq: 0
    function tick(dir) {
        if (panel) http(8098, "/cc?ch=" + panel.ch + "&cc=" + panel.cc + "&val=" + (dir > 0 ? 1 : 127))
        else if (root.scFxSelectorAvailable) { const p = tr("/GUI/Scripted/EngineXFx1" + (dir > 0 ? "Plus" : "Minus")); if (p) p.state = true }
        else {
            const p = tr("/GUI/Scripted/EngineXFxHideTurn" + (fxPath.indexOf("DJFxUnit1") >= 0 ? 0 : 2))
            turnSeq = (turnSeq + 1) % 128
            if (p) p.value = (turnSeq * 2 + (dir > 0 ? 1 : 0)) / 256
        }
    }
    function push() { if (panel) { http(8098, "/note?ch=" + panel.ch + "&note=" + panel.push + "&vel=127"); http(8098, "/note?ch=" + panel.ch + "&note=" + panel.push + "&vel=0") } }
    function selecting() { return !!(view && view.selectionPopoutVisible) }
    // The PX controller of this unit (where the selector runs): the hardware turns move its own index.
    function ctrl() { const cs = root.scFxControllers || []; for (let i = 0; i < cs.length; ++i) if (cs[i] && cs[i].djFxView === view) return cs[i]; return null }
    function where() {
        const c = ctrl()
        if (c && c.scFxEnabled && (c.scFxBrowsing || c.scFxPopupOpen) && c.scFxIndex >= 0) return c.scFxNames[c.scFxIndex]
        return selecting() && !continuous ? names()[view.selectionIndex] : type()
    }
    function record() { const t = where(); if (t && visited[visited.length - 1] !== t) visited.push(t) }
    // The DJFx view item of FX 1 (it carries the popup's list), found once by its own properties.
    property var djfxItem: null
    function djfx() {
        if (djfxItem) return djfxItem
        let top = probe
        while (top.parent) top = top.parent
        const stack = [top]
        while (stack.length) {
            const it = stack.pop()
            if (it.scFxShownNames !== undefined && it.djFxView === view) { djfxItem = it; return it }
            const kids = it.children || []
            for (let i = 0; i < kids.length; ++i) stack.push(kids[i])
        }
        return null
    }
    function shownList() { const d = djfx(); return d ? Array.from(d.scFxShownNames) : null }
    function maskWords() {
        const lo = tr("/GUI/Scripted/EngineXFxHideLo"), hi = tr("/GUI/Scripted/EngineXFxHideHi"), n = tr("/GUI/Scripted/EngineXFxHideN")
        return [lo ? Math.round(lo.value * 65536) : -1, hi ? Math.round(hi.value * 65536) : -1, n ? Math.round(n.value * 64) : -1]
    }
    function act(f) { return [0, f] }
    function wait(ms) { return [ms, function() {}] }
    // Repeats until `cond` holds (the pack polls stream-sync), at most `ms`; then goes on either way.
    function until(cond, ms) { return [200, function() { if (!cond() && Date.now() < probe.untilDeadline(ms)) return false; probe.deadline = 0 }] }
    property real deadline: 0
    function untilDeadline(ms) { if (!deadline) deadline = Date.now() + ms; return deadline }
    function sameHidden(list) { return (root.scBeatFxHidden || []).map(key).sort().join("|") === list.map(key).sort().join("|") }
    function openPopup() { if (view) { view.abortSelecting(); view.selecting() } }
    // The stock stepped knob's way in: Engine's Selecting state (the view call alone may not show the popup).
    function startSelecting() { if (view) view.selecting(); const s = tr(fxPath + "Selecting"); if (s) s.state = true }
    function turns(dir, count) {
        const s = []
        for (let i = 0; i < count; ++i) s.push(act(function() { tick(dir) }), wait(300), act(record))
        return s
    }
    function noneHidden(what, exempt) {
        const bad = visited.filter(n => isHidden(n) && n !== exempt)
        check(bad.length === 0 && visited.length > 2, what + ": " + visited.join(" > ") + (bad.length ? " HIDDEN " + bad.join(",") : ""))
    }
    function firstShown() { return names().find(n => !isHidden(n)) }
    function pxState() { const c = ctrl(); return c ? "sel " + c.scFxSelected + " busy " + c.scFxBusy + " browsing " + c.scFxBrowsing : "no PX" }

    Component.onCompleted: {
        let s = [act(function() {
            startHidden = (root.scBeatFxHidden || []).join(",")
            hw = !!panel || !!root.scFxSelectorAvailable || continuous
            say("names " + names().join(","))
            say("hidden " + startHidden + " on=" + root.scBeatFxHideOn + " px=" + root.scFxSelectorAvailable + " mask=" + maskWords().join("/") +
                " sendSlots=" + Config.audio.fx.sendEffectSlots + " continuous=" + continuous + " type=" + type() + " hw=" + (panel ? "panel" : (root.scFxSelectorAvailable ? "px-bus" : (continuous ? "turn-bus" : "none"))))
            check(names().length > 5 && root.scBeatFxHideOn && startHidden.length > 0, "the pack has the board's list and the hidden setting from settings.conf")
            const st = http(8080, "/v1/enginex/ui", "GET"), j = st.status === 200 ? JSON.parse(st.text) : {}
            check(Array.isArray(j.beatFxNames) && j.beatFxNames.join("|") === root.scBeatFxAll.join("|"), "stream-sync has the board's list the deck reported (" + (j.beatFxNames || []).length + ")")
            const m = maskWords(), ns = names()
            let lo = 0, hi = 0
            for (let i = 0; i < Math.min(32, ns.length); ++i) if (isHidden(ns[i])) { if (i < 16) lo |= 1 << i; else hi |= 1 << (i - 16) }
            check(m[0] === lo && m[1] === hi && m[2] === Math.min(32, ns.length), "the mask the controller assignments read: " + m.join("/") + " want " + lo + "/" + hi)
        }),
        // Engine's PreselectIndex is the view's selection in effectsNames order (the mask indexes it); EffectIndex
        // takes no direct write (the knob fallback sets the name instead).
        act(function() { openPopup() }), wait(800),
        act(function() { const t = tr(fxPath + "PreselectIndex"); if (t) t.unnormalized = 3 }), wait(800),
        act(function() {
            check(view && view.selectionIndex === 3, "PreselectIndex 3 is the view's selection " + (view ? view.selectionIndex : "?") + " (" + names()[3] + ")")
            const e = tr(fxPath + "EffectIndex"); if (e) e.unnormalized = 5
            if (view) view.abortSelecting()
        }), wait(800),
        act(function() { say("EffectIndex write 5: type " + type() + " (" + names()[5] + " if writable)") }),
        act(function() { tr(fxPath + "Type").string = firstShown() }), wait(1200),
        act(function() { visited = []; record(); say("start " + type()) })]
        // Hardware: the FX SELECT path up through the list and back (stepped knobs choose, then a push commits).
        // Stepped knobs move one entry a turn: 12 stay inside the stock list (a PX entry is committed through the
        // hook's carrier bind, #502's own test); continuous knobs need about three turns an entry.
        s = s.concat(turns(1, continuous ? 26 : 12), [wait(300), act(function() {
            if (hw) noneHidden("FX SELECT up", "")
            else say("no hardware path in this sandbox: " + visited.join(" > "))
        }), act(push), wait(800), act(function() { say("pushed: " + pxState()); if (hw) check(!isHidden(type()), "committed " + type()) ; visited = []; record() })],
            turns(-1, 26), [wait(300), act(function() { if (hw) noneHidden("FX SELECT down", "") }), act(push), wait(800)])
        // Touch list: the popup lists no hidden effect (but the one that is on) and every shown one.
        s = s.concat([act(function() {
            const m = shownList(), cur = type()
            const want = names().filter(n => !isHidden(n) || key(n) === key(cur))
            say("touch list " + (m ? m.join(",") : "none"))
            check(m && want.every(n => m.indexOf(n) >= 0) && m.filter(n => names().indexOf(n) >= 0 && isHidden(n) && key(n) !== key(cur)).length === 0,
                  "the touch list leaves the hidden effects out")
        })])
        // A running effect survives being hidden, live through the Web Console's POST.
        s = s.concat([act(function() { tr(fxPath + "Type").string = "Delay" }), wait(800),
            act(function() { const a = tr(fxPath + "Active"); if (a) a.state = true }), wait(800),
            act(function() { check(setHidden((root.scBeatFxHidden || []).concat(["Delay"])).status === 200, "Web Console POST hides Delay") }),
            until(function() { return isHidden("Delay") }, 15000),
            act(function() {
                const a = tr(fxPath + "Active")
                check(isHidden("Delay") && type() === "Delay" && a && a.state, "Delay hidden live, still the effect and still on (" + type() + ", on " + (a && a.state) + ")")
                const m = shownList()
                check(m && m.indexOf("Delay") >= 0, "the running hidden effect stays listed: " + (m ? m.join(",") : "none"))
                visited = []; record()
            })])
        // Away from it: the DJ picks another (the push; a stepped board's push commits only while Engine shows the
        // popup, which this sandbox never does, so there the pick is made by name), then turns back down.
        s = s.concat(turns(1, 4), [act(push), wait(800), act(function() {
            record()
            const up = visited.join(" > ")
            if (type() === "Delay") {
                const pick = visited.slice().reverse().find(n => n !== "Delay" && !isHidden(n)) || "Flanger"
                tr(fxPath + "Type").string = pick
                say("push did not commit (" + pxState() + "): picked " + pick + " by name")
            }
            say("up from Delay: " + up)
        }), wait(800), act(function() { visited = []; record() })], turns(-1, 10), [act(push), wait(800), act(function() {
            record()
            say("away: type " + type() + " " + pxState())
            if (hw) check(type() !== "Delay" && visited.indexOf("Delay") < 0 && visited.length > 1, "away from the hidden running effect, never back: " + visited.join(" > "))
        })])
        // Never hide everything: the console refuses.
        s = s.concat([act(function() { check(setHidden(root.scBeatFxAll).status === 400, "hiding every effect is refused") })])
        // Show all again, live: the hardware reaches the effects that were hidden.
        s = s.concat([act(function() { check(setHidden([]).status === 200, "show all") }), until(function() { return !root.scBeatFxHideOn }, 15000),
            act(function() {
                check(!root.scBeatFxHideOn && maskWords()[0] === 0 && maskWords()[1] === 0, "nothing hidden: mask " + maskWords().join("/"))
                tr(fxPath + "Type").string = names()[0]
            }), wait(1000), act(function() { visited = []; record() })], turns(1, 12), [act(push), wait(800), act(function() {
            if (hw) check(visited.length >= 4 && visited.indexOf(names()[1]) >= 0, "with nothing hidden the hardware steps through every effect: " + visited.join(" > "))
        })])
        // Engine's own index (the screen encoder, stepped knobs) landing on a hidden effect moves on, where no PX controller owns the list.
        s = s.concat([act(function() { setHidden(startHidden ? startHidden.split(",") : []) }),
            until(function() { return sameHidden(startHidden.split(",")) }, 15000),
            act(function() { tr(fxPath + "Type").string = names()[0] }), wait(800),
            act(function() { if (view) view.abortSelecting() }), wait(600),
            act(function() { startSelecting() }), until(function() { return selecting() }, 3000),
            act(function() {
                const ns = names(), h = ns.findIndex((n, i) => i > 0 && isHidden(n))
                say("preselect " + h + " " + ns[h] + " popup " + selecting())
                const p = tr(fxPath + "PreselectIndex"); if (p && h > 0) p.unnormalized = h
            }), wait(800),
            act(function() {
                const i = view ? view.selectionIndex : -1
                say("after preselect: selectionIndex " + i + " " + names()[i])
                if (!root.scFxSelectorAvailable) check(selecting() && i >= 0 && !isHidden(names()[i]), "Engine's index on a hidden effect moves to a shown one (" + names()[i] + ")")
                else say("the PX controller owns this unit's list: the index watcher stands aside")
            }),
            act(function() { if (view) view.abortSelecting() }), wait(500),
            act(function() { console.warn("BFXH DONE|" + (probe.fails ? "FAIL" : "PASS") + "|" + probe.board + "-" + probe.arm + "|") })])
        steps = s
    }
    Timer {
        interval: 20; running: true; repeat: true
        onTriggered: {
            const now = Date.now()
            if (probe.at >= probe.steps.length || now < probe.stepAt) return
            let again = false
            try { again = probe.steps[probe.at][1]() === false } catch (e) { probe.fails++; console.warn("BFXH ERROR|" + probe.at + "|" + e + "|") }
            if (again) { probe.stepAt = now + 200; return }
            probe.stepAt = now + probe.steps[probe.at][0]
            probe.at++
        }
    }
}
