// Review sandbox only (#534): dumps the Control Center grid, times opening it, and runs the attack Mods when they are there.
import QtQuick 2.12
import QtQuick.Window 2.2
import QtTest
import Planck 1.0
Item {
    id: probe
    visible: false
    property int tick: 0
    property int step: 0
    property int at: 0
    property var main: null
    property var page: null
    property var seq: null
    property var held: null
    property bool replied: false
    property int cycle: 0
    property real opened: 0
    property real lastBeat: 0
    property real gap: 0
    property real fullAt: 0
    property real allAt: 0
    property string sum: ""
    readonly property int expect: 4
    TestEvent { id: ev }
    function say(t) { console.warn("RVT " + t) }
    function go(n) { step = n; at = tick + 1 }
    function win() { return probe.Window.window ? probe.Window.window.contentItem : null }
    function walk(o, f, seen) {
        seen = seen || new Set()
        if (!o || seen.has(o)) return
        seen.add(o); f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f, seen)
        if (o.contentItem) walk(o.contentItem, f, seen)
    }
    function gridOf(o) { for (let i = 0; i < o.children.length; i++) if (o.children[i].numColumns !== undefined) return o.children[i]; return null }
    function findPage() { if (!page) walk(win(), function (o) { if (o.objectName === "ControlCenter_TabContent" && gridOf(o)) probe.page = o }); return page }
    function grid() { return gridOf(page) }
    function places() { const c = grid().children, out = []; for (let i = 0; i < c.length; i++) if (String(c[i].objectName).indexOf("ControlCenter_ModTile_") === 0) out.push(c[i]); return out }
    function tile(mod) { const p = places().filter(x => x.objectName === "ControlCenter_ModTile_" + mod)[0]; return p && p.children[0] ? p.children[0].item : null }
    function loadedCount() { return places().filter(p => p.children[0] && p.children[0].item).length }
    function sumOf(mod) { const e = (main.scModTiles || []).filter(x => x.mod === mod)[0]; return e ? e.sum : "" }
    function names() { return (main.scModTiles || []).map(x => x.mod).join(" ") }
    function dump() {
        const c = grid().children, g = grid(); let n = 0
        for (let i = 0; i < c.length; i++) {
            if (!c[i].visible) continue
            const a = c[i].mapToItem(page, 0, 0), b = c[i].mapToItem(page, c[i].width, c[i].height)
            say("TILE " + (n++) + " " + String(c[i]).replace(/_QMLTYPE_\d+/, "").replace(/\(0x[0-9a-f]+.*/, "") + " " + c[i].objectName + " " + [a.x, a.y, b.x, b.y].map(v => v.toFixed(1)).join(","))
        }
        let items = 0; walk(page, function () { items++ })
        say("GRID visible=" + n + " visibleChildren=" + g.visibleChildren.length + " scale=" + g.scale.toFixed(3) + " cols=" + g.numColumns + " width=" + g.width)
        say("ITEMS " + items)
    }
    function shoot(name) { win().grabToImage(function (r) { r.saveToFile("/tmp/probe-shots/" + name + ".png") }) }
    function post(path, body, done) {
        const x = new XMLHttpRequest()
        x.onreadystatechange = function () { if (x.readyState === 4) { probe.say("POST " + path + " " + x.status + " " + x.responseText.slice(0, 60)); if (done) done() } }
        x.open("POST", "http://127.0.0.1:8080/v1/enginex/" + path)
        x.setRequestHeader("Content-Type", "application/json")
        x.send(JSON.stringify(body))
    }
    function touch(item, x, y) { held = { item: item, x: x, y: y }; seq = ev.touchEvent(item); seq.press(0, item, x, y); seq.commit(); lift.start() }
    Timer { id: lift; interval: 120; onTriggered: { probe.seq.release(0, probe.held.item, probe.held.x, probe.held.y); probe.seq.commit() } }
    Timer { // the interface's own thread: a gap between beats is time it was busy
        interval: 4; repeat: true; running: probe.opened > 0
        onTriggered: {
            const now = Date.now()
            if (probe.lastBeat) probe.gap = Math.max(probe.gap, now - probe.lastBeat)
            probe.lastBeat = now
            if (!probe.fullAt && PlanckGUI.views.controlCenter.dragPosition >= 1) probe.fullAt = now
            if (probe.fullAt && !probe.allAt && probe.loadedCount() >= probe.expect) probe.allAt = now
        }
    }
    Timer { interval: 250; repeat: true; running: true; onTriggered: { probe.tick++; try { probe.run(PlanckGUI.views.controlCenter, probe.tick - probe.at) } catch (e) { probe.say("ERROR step " + probe.step + " " + e + " line " + e.lineNumber); probe.step = 99 } } }
    function run(cc, t) {
        const w = win()
        if (!w || step === 100) return
        if (!main) walk(w, function (o) { if (!probe.main && typeof o.scCall === "function" && o.scMaestroMod !== undefined) probe.main = o })
        if (step === 0) {
            if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
            if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
            PlanckGUI.views.prompts.drop("StemsDownload")
            Planck.getProperty("/GUI/CloseDialogs").translator.state = true
            if (tick < 40 || !main || !main.scUiLoaded || (expect > 0 && !names() && tick < 160)) return
            say("LIST " + names())
            go(names().indexOf("ddd-late") >= 0 ? 20 : 1)
        } else if (step === 1) { // time to open, three times
            if (t === 1) cc.close()
            if (cc.dragPosition > 0 || t < 8) return
            gap = 0; lastBeat = 0; fullAt = 0; allAt = 0; opened = Date.now()
            cc.openTab(ControlCenterTabNameControlCenter)
            go(2)
        } else if (step === 2) {
            if (t < 14) return
            findPage()
            say("OPEN cycle=" + cycle + " slide=" + (fullAt - opened) + " tilesAfter=" + (allAt ? allAt - fullAt : -1) + " longestBusy=" + gap + " loaded=" + loadedCount())
            opened = 0; cycle++
            if (cycle === 1) { dump(); shoot("open") }
            go(cycle < 3 ? 1 : names().indexOf("bbb-grab") >= 0 ? 30 : 99)
        } else if (step === 20) { // never opened yet: on Layout, switch ddd-late off, then to the first page before the next poll
            if (t === 1) cc.openTab(ControlCenterTabNameLayout)
            if (!findPage() || cc.dragPosition < 1 || t < 8) return
            if (!replied && !held) { held = {}; post("mods", { id: "ddd-late", enabled: false }, function () { probe.replied = true; cc.openTab(ControlCenterTabNameControlCenter) }) }
            if (!replied) return
            if (names().indexOf("ddd-late") >= 0) return
            say("LATE gone from the list")
            post("mods", { id: "ddd-late", enabled: true }); go(21)
        } else if (step === 21) {
            if (names().indexOf("ddd-late") < 0 && t < 40) return
            if (!fullAt) { fullAt = 1; at = tick; return }
            if (t < 24) return
            const p = places().filter(x => x.objectName === "ControlCenter_ModTile_ddd-late")[0]
            say("RESULT late-again listed=" + (names().indexOf("ddd-late") >= 0) + " shown=" + !!(p && p.visible) + " loaded=" + !!tile("ddd-late"))
            go(22)
        } else if (step === 22) { // the same faster than the settings are read: off, asked for, on, and the list never without the tile
            if (t === 1) cc.openTab(ControlCenterTabNameLayout)
            if (t < 4) return
            sum = sumOf("ddd-late")
            post("mods", { id: "ddd-late", enabled: false }, function () { probe.post("mods", { id: "ddd-late", enabled: true }) })
            go(23)
        } else if (step === 23) { // an address nobody has asked for yet
            if ((sumOf("ddd-late") === "" || sumOf("ddd-late") === sum) && t < 60) return
            sum = sumOf("ddd-late")
            post("mods", { id: "ddd-late", enabled: false }, function () { cc.openTab(ControlCenterTabNameControlCenter) })
            go(24)
        } else if (step === 24) {
            const p = places().filter(x => x.objectName === "ControlCenter_ModTile_ddd-late")[0]
            if (p && p.visible && t < 8) return
            say("QUICK failed first " + !!(p && !p.visible) + ", listed " + (sumOf("ddd-late") !== ""))
            post("mods", { id: "ddd-late", enabled: true })
            go(25)
        } else if (step === 25) {
            if (t < 40) return
            const p = places().filter(x => x.objectName === "ControlCenter_ModTile_ddd-late")[0]
            say("RESULT quick-again listed=" + (sumOf("ddd-late") !== "") + " shown=" + !!(p && p.visible) + " loaded=" + !!tile("ddd-late"))
            go(1)
        } else if (step === 30) {
            const a = tile("aaa-nospace"), c = tile("ccc-good")
            if (t === 1) {
                say("RESULT nospace-import loaded=" + !!a + " stranger=" + (a ? a.stranger : ""))
                say("RESULT other-mods-type-in-my-folder evil=" + (c ? c.evil : "none"))
                touch(c, 128, 52)
            }
            if (t < 5) return
            const b = tile("bbb-grab")
            say("RESULT tap-on-neighbour mine=" + c.taps + " grabbed=" + (b ? b.hits : "none"))
            shoot("attack")
            go(99)
        } else if (step === 99) {
            if (t < 4) return
            say("DONE"); step = 100
            w.grabToImage(function (r) { r.saveToFile("/tmp/shot.png"); console.warn("CUSTOM-PROBE SHOT-SAVED") })
        }
    }
}
