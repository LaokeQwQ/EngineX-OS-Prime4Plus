// Sandbox only (mod-tiles-sandbox.sh through doc-shots.sh), never shipped: loaded over QmlWarnings.qml in the sandbox /data. On the real
// Engine, with real touch events, it checks the Control Center tiles of Mods (#534). "MODTILES DONE passes=N fails=M" ends the run.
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
    property int passes: 0
    property int fails: 0
    property int early: 0
    property var main: null
    property var kept: null
    property var held: null
    property var seq: null
    property var page: null
    readonly property var all: ["unknown-type", "not-an-item", "example-tile", "wide-tile", "throwing-tile", "slow-tile"]
    readonly property string good: "example-tile wide-tile throwing-tile slow-tile"

    TestEvent { id: ev }
    function say(t) { console.warn("MODTILES " + t) }
    function check(ok, name, detail) {
        if (ok) passes++
        else fails++
        say((ok ? "PASS " : "FAIL ") + name + (detail !== undefined ? " | " + detail : ""))
    }
    function go(n) { step = n; at = tick + 1 }
    function win() { return probe.Window.window ? probe.Window.window.contentItem : null }
    function walk(o, f, seen) {
        seen = seen || new Set()
        if (!o || seen.has(o)) return
        seen.add(o)
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f, seen)
        if (o.contentItem) walk(o.contentItem, f, seen)
    }
    // Every page of the Control Center has this name; the one with the grid of tiles is ours.
    function findPage() {
        if (!page) walk(win(), function (o) { if (o.objectName === "ControlCenter_TabContent" && gridOf(o)) probe.page = o })
        return page
    }
    function gridOf(o) { for (let i = 0; i < o.children.length; i++) if (o.children[i].numColumns !== undefined) return o.children[i]; return null }
    function grid() { return gridOf(page) }
    function place(mod) {
        const c = grid().children
        for (let i = 0; i < c.length; i++) if (c[i].objectName === "ControlCenter_ModTile_" + mod) return c[i]
        return null
    }
    function tile(mod) { const p = place(mod); return p ? p.children[0].item : null }
    function loaded() { return all.filter(m => tile(m)).join(" ") }
    function shown() { return all.filter(m => place(m) && place(m).visible).join(" ") }
    function rect(o) { const a = o.mapToItem(page, 0, 0), b = o.mapToItem(page, o.width, o.height); return { x: a.x, y: a.y, r: b.x, b: b.y } }
    function layoutFits(when) {
        let bottom = null, bad = 0, n = 0, counted = 0
        for (let i = 0; i < page.children.length; i++) if (page.children[i].objectName === "ControlCenter_AdditionalControls") bottom = rect(page.children[i])
        const c = grid().children, v = grid().visibleChildren
        for (let i = 0; i < c.length; i++) {
            if (!c[i].visible) continue
            const q = rect(c[i])
            n++
            if (q.b > bottom.y || q.x < -0.01 || q.r > page.width + 0.01) bad++
        }
        for (let i = 0; i < v.length; i++) if (v[i].objectName === "ControlCenter_ModTiles") counted++
        check(n > 0 && bad === 0 && counted === 0, when + ": every tile is on the page and above the bottom row",
              n + " tiles, scale " + grid().scale.toFixed(2) + ", " + bad + " bad")
    }
    function shoot(name) { win().grabToImage(function (r) { r.saveToFile("/tmp/probe-shots/" + name + ".png"); probe.say("shot " + name) }) }
    function post(path, type, body) {
        const x = new XMLHttpRequest()
        x.onreadystatechange = function () { if (x.readyState === 4) probe.say("POST " + path + " " + x.status + " " + x.responseText.slice(0, 60)) }
        x.open("POST", "http://127.0.0.1:8080/v1/enginex/" + path)
        x.setRequestHeader("Content-Type", type)
        x.send(body)
    }
    function bytes(text) {
        const abc = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", out = []
        let bits = 0, n = 0
        for (let i = 0; i < text.length && text[i] !== "="; i++) {
            bits = bits << 6 | abc.indexOf(text[i]); n += 6
            if (n >= 8) { n -= 8; out.push(bits >> n & 255); bits &= (1 << n) - 1 }
        }
        return new Uint8Array(out).buffer
    }
    function touch(item, x, y) {
        held = { item: item, x: x, y: y }
        seq = ev.touchEvent(item)
        seq.press(0, item, x, y)
        seq.commit()
        lift.start()
    }
    Timer { id: lift; interval: 120; onTriggered: { probe.seq.release(0, probe.held.item, probe.held.x, probe.held.y); probe.seq.commit() } }

    Timer {
        interval: 500; repeat: true; running: true
        onTriggered: {
            probe.tick++
            try { probe.run(PlanckGUI.views.controlCenter, probe.tick - probe.at) }
            catch (e) { probe.check(false, "step " + probe.step, e + " line " + e.lineNumber); probe.step = 99 }
        }
    }
    function run(cc, t) {
        const w = win()
        if (!w || step === 100) return
        if (!main) walk(w, function (o) { if (!probe.main && typeof o.scCall === "function" && o.scModTiles !== undefined) probe.main = o })
        if (step === 0) {
            if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
            if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
            PlanckGUI.views.prompts.drop("StemsDownload")
            Planck.getProperty("/GUI/CloseDialogs").translator.state = true
            if (tick < 16 || !main || (!main.scModTiles.length && tick < 90)) return
            check(main.scModTiles.map(x => x.mod).join(" ") === all.join(" "), "the settings name the tiles in order", main.scModTiles.map(x => x.mod).join(" "))
            go(1)
        } else if (step === 1) {
            // A first opening only to find the page; then shut, and looked at while shut and while it slides.
            if (!findPage() || cc.dragPosition < 1) { cc.openTab(ControlCenterTabNameLayout); return }
            check(loaded() === "", "open on another tab: no tile is loaded", loaded())
            cc.close()
            go(2)
        } else if (step === 2) {
            if (cc.dragPosition > 0 || t < 2) return
            check(loaded() === "", "closed: no tile is loaded", loaded())
            cc.openTab(ControlCenterTabNameControlCenter)
            go(3)
        } else if (step === 3) {
            if (cc.dragPosition < 1) { if (loaded() !== "") early++; return }
            if (loaded() !== good && t < 60) return
            check(early === 0, "sliding: no tile is loaded")
            check(loaded() === good, "open: the tiles that can be loaded are there", loaded())
            check(shown() === good, "the two that cannot be loaded take no place", shown())
            const e = tile("example-tile"), l = tile("wide-tile")
            check(e.width === 256 && e.height === 104, "a tile has the size of its place", e.width + "x" + e.height)
            check(l.width === 536 && l.height === 104, "a tile wider than the screen is held to its place", l.width + "x" + l.height)
            check(String(grid().children[0].objectName).indexOf("ControlCenter_ModTile_") !== 0, "our tiles come first")
            layoutFits("open")
            go(4)
        } else if (step === 4) {
            if (t === 1) shoot("1-open")
            if (t === 3) touch(tile("example-tile"), 128, 52)
            if (t < 6) return
            check(tile("example-tile").taps === 1, "a real tap reaches the tile", tile("example-tile").taps)
            shoot("2-tapped")
            go(5)
        } else if (step === 5) {
            if (t === 2) cc.openTab(ControlCenterTabNameLayout)
            if (t < 5) return
            check(loaded() === "", "another tab: the tiles are unloaded", loaded())
            cc.openTab(ControlCenterTabNameControlCenter)
            go(6)
        } else if (step === 6) {
            if (loaded() !== good && t < 40) return
            check(loaded() === good && tile("example-tile").taps === 0, "back: they start afresh", loaded())
            check(shown() === good, "back: the broken ones stay out", shown())
            kept = tile("example-tile").text
            post("mods/upload", "application/gzip", bytes("@UPDATE@"))
            go(7)
        } else if (step === 7) {
            const e = tile("example-tile")
            if (!(e && e.text !== kept) && t < 40) return
            check(!!e && e.text === "Example, new", "an update shows in the open page", kept + " -> " + (e ? e.text : "none"))
            go(8)
        } else if (step === 8) {
            if (t < 6) return
            if (t === 6) shoot("3-updated")
            if (t < 8) return
            post("mods", "application/json", JSON.stringify({ id: "throwing-tile", enabled: false }))
            go(9)
        } else if (step === 9) {
            if (place("throwing-tile") && t < 40) return
            check(!place("throwing-tile"), "a Mod switched off takes its tile along")
            post("mods", "application/json", JSON.stringify({ id: "wide-tile", action: "uninstall" }))
            go(10)
        } else if (step === 10) {
            if (place("wide-tile") && t < 40) return
            check(!place("wide-tile"), "so does a Mod that is removed")
            go(11)
        } else if (step === 11) {
            if (loaded() !== "example-tile slow-tile" && t < 40) return
            check(loaded() === "example-tile slow-tile", "the others are still there", loaded())
            layoutFits("after")
            touch(tile("example-tile"), 128, 52)
            go(12)
        } else if (step === 12) {
            if (t < 3) return
            if (t === 3) { check(tile("example-tile").taps === 1, "and can be tapped", tile("example-tile").taps); shoot("4-after") }
            if (t < 5) return
            cc.close()
            go(13)
        } else if (step === 13) {
            if ((cc.dragPosition > 0 || t < 3) && t < 30) return
            check(loaded() === "", "closed again: no tile is loaded", loaded())
            go(99)
        } else if (step === 99) {
            say("DONE passes=" + passes + " fails=" + fails)
            step = 100
            w.grabToImage(function (r) { r.saveToFile("/tmp/shot.png"); console.warn("CUSTOM-PROBE SHOT-SAVED") })
        }
    }
}
