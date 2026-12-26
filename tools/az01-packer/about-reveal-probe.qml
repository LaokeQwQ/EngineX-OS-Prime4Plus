// Sandbox only (doc-shots.sh DOC_SHOT_CUSTOM_PROBE with DOC_SHOT_PAGE_SHOTS=1), never shipped: loaded over QmlWarnings.qml in the
// sandbox /data. Settings > About keeps the access code and the console QR code hidden until a tap on their own "Tap to show" button
// (2026-12-20). On the real Engine this opens About, checks that no text on screen carries the access code and that the QR image is not
// fetched, shoots the page top and bottom, taps both buttons with real touch events (a press, 120 ms, a release, through the window),
// checks the code, the loaded QR image and that stock's secret taps on the version line did not count, shoots again, then checks each way
// back to hidden: a second tap, another Settings page, the screensaver, the Control Center shut and the one-minute timer. On a pack
// without the rows (the base) it only shoots. Lines are short "QRPRIV ..." records; "QRPRIV DONE passes=N fails=M" ends the run.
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
    property var mainItem: null
    property string code: ""
    property int secretsBefore: -1
    property int aboutIndex: -1
    property bool rows: false
    property bool done: false
    property real revealedAt: 0
    property bool fallback: false

    TestEvent { id: ev }

    function say(t) { console.warn("QRPRIV " + t) }
    function check(ok, name, detail) {
        if (ok) passes++
        else fails++
        say((ok ? "PASS " : "FAIL ") + name + (detail ? " | " + detail : ""))
    }
    // The first tick of a step has since() 0 (go() runs inside a tick; the next one counts up first).
    function go(n) { step = n; at = tick + 1 }
    function since() { return tick - at }
    function win() { return probe.Window.window ? probe.Window.window.contentItem : null }
    function kids(o) {
        const k = []
        if (o.children) for (let i = 0; i < o.children.length; i++) k.push(o.children[i])
        if (o.contentItem && k.indexOf(o.contentItem) < 0) k.push(o.contentItem)
        return k
    }
    function walk(o, f, seen) {
        seen = seen || new Set()
        if (!o || seen.has(o)) return
        seen.add(o)
        f(o)
        for (const c of kids(o)) walk(c, f, seen)
    }
    function walkVisible(o, f, a) {
        if (!o || o.visible === false) return
        const al = (a === undefined ? 1 : a) * (typeof o.opacity === "number" ? o.opacity : 1)
        if (al < 0.05) return
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walkVisible(o.children[i], f, al)
    }
    // Found once and kept: a walk of Engine's whole item tree is slow under the sandbox's software renderer (a 500 ms tick took 3-4 s).
    property var cache: ({})
    function named(name, root) {
        if (!root && cache[name]) return cache[name]
        let hit = null
        walk(root || win(), function(o) { if (!hit && o.objectName === name) hit = o })
        if (!root && hit) cache[name] = hit
        return hit
    }
    function inside(o, name) {
        let hit = null
        walk(o, function(c) { if (!hit && c !== o && c.objectName === name) hit = c })
        return hit
    }
    function isText(o) { return typeof o.contentWidth === "number" && typeof o.text === "string" && o.wrapMode !== undefined }
    // Every text a person can see on the screen right now that carries the access code (the screen, not only About).
    function codeOnScreen() {
        const w = win(), hits = []
        if (!w || !code) return hits
        walkVisible(w, function(o) {
            if (!isText(o) || String(o.text).indexOf(code) < 0) return
            const p = o.mapToItem(w, 0, 0), q = o.mapToItem(w, o.width, o.height)
            if (q.y > 0 && p.y < w.height && q.x > 0 && p.x < w.width) hits.push((o.objectName || "Text") + "@" + Math.round(p.y))
        })
        return hits
    }
    function flick() {
        const cc = PlanckGUI.views.controlCenter
        if (cc.currentFlickable) return cc.currentFlickable
        const v = named("Version")
        for (let p = v ? v.parent : null; p; p = p.parent) if (typeof p.contentY === "number" && typeof p.contentHeight === "number") return p
        return null
    }
    function scrollTo(bottom) {
        const f = flick()
        if (!f) { say("no flickable"); return }
        f.contentY = bottom ? Math.max(f.originY, f.originY + f.contentHeight - f.height) : f.originY
    }
    function shoot(name) {
        win().grabToImage(function(r) { r.saveToFile("/tmp/probe-shots/" + name + ".png"); probe.say("shot " + name) })
    }
    property var seq: null
    property var held: null
    Timer {
        id: releaseTimer
        interval: 120
        onTriggered: {
            probe.seq.release(0, probe.held.item, probe.held.x, probe.held.y)
            probe.seq.commit()
            probe.held = null
        }
    }
    function touch(item, what) {
        if (!item) { check(false, "tap " + what, "no button"); return }
        const x = item.width / 2, y = item.height / 2
        const p = item.mapToItem(win(), x, y)
        say("tap " + what + " at " + Math.round(p.x) + "," + Math.round(p.y))
        held = {item: item, x: x, y: y}
        seq = ev.touchEvent(item)
        seq.press(0, item, x, y)
        seq.commit()
        releaseTimer.start()
    }
    function codeButton() { const r = named("EngineX_AboutAccessCode"); return r ? inside(r, "EntryButton") : null }
    function qrButton() { const r = named("EngineX_AboutConsoleQRShow"); return r ? inside(r, "EntryButton") : null }
    function secrets() { const t = named("ControlCenterTabView"); return t && typeof t.secretTaps === "number" ? t.secretTaps : -1 }
    function shown() { return mainItem ? [!!mainItem.scAccessCodeShown, !!mainItem.scConsoleQrShown] : [false, false] }
    function bothHidden(name) {
        const s = shown(), img = named("EngineX_AboutConsoleQRImage")
        check(!s[0] && !s[1], name + ": both hidden", "code=" + s[0] + " qr=" + s[1])
        check(codeOnScreen().length === 0, name + ": no access code on the screen", codeOnScreen().join(","))
        if (img) check(String(img.source) === "", name + ": QR image released", String(img.source).substring(0, 48))
    }
    function reveal() {
        if (!mainItem || !rows) return
        if (!mainItem.scAccessCodeShown) mainItem.scConsoleSecretToggle("code")
        if (!mainItem.scConsoleQrShown) mainItem.scConsoleSecretToggle("qr")
    }
    function bar() {
        let b = null
        walkVisible(win(), function(o) { if (!b && o.objectName === "ControlCenter_SubTabBar") b = o })
        return b
    }
    // Settings open on About: true once there (asks again every tick, Engine ignores openTab while its start-up screens close).
    function onAbout() {
        const cc = PlanckGUI.views.controlCenter
        if (cc.dragPosition < 0.99) { cc.openTab(ControlCenterTabNameSettings); return false }
        const b = bar()
        if (!b) return false
        let view = b.parent
        while (view && view.tabs === undefined) view = view.parent
        const tabs = view ? view.tabs : null
        if (!tabs) return false
        for (let i = 0; i < tabs.count; i++) {
            const d = String(tabs.get(i).display || "")
            if (/About|关于|關於|Acerca/.test(d)) aboutIndex = i
        }
        if (aboutIndex < 0) return false
        if (b.currentIndex !== aboutIndex) { b.currentIndex = aboutIndex; return false }
        const v = named("Version")
        return !!(v && v.visible)
    }

    Timer {
        interval: 500; repeat: true; running: true
        onTriggered: {
            probe.tick++
            if (probe.done) return
            const w = probe.win()
            if (!w) return
            if (!probe.mainItem) probe.walk(w, function(o) { if (!probe.mainItem && typeof o.scCall === "function" && o.scAccessCode !== undefined) probe.mainItem = o })
            const cc = PlanckGUI.views.controlCenter
            const s = probe.step, t = probe.since()
            if (s === 0) {
                if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
                if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
                PlanckGUI.views.prompts.drop("StemsDownload")
                Planck.getProperty("/GUI/CloseDialogs").translator.state = true
                probe.walkVisible(w, function(o) {
                    if ((o.objectName === "DismissButton" || o.objectName === "NextButton") && typeof o.clicked === "function") o.clicked()
                })
                if (probe.tick >= 16) probe.go(1)
            } else if (s === 1) {
                probe.walkVisible(w, function(o) {
                    if ((o.objectName === "DismissButton" || o.objectName === "NextButton") && typeof o.clicked === "function") o.clicked()
                })
                if (!probe.onAbout()) { if (t > 120) { probe.check(false, "About opened", "drag=" + cc.dragPosition); probe.go(20) } return }
                if (!probe.mainItem) return
                if (!probe.mainItem.scAccessCode && t < 60) return
                probe.code = String(probe.mainItem.scAccessCode || "")
                probe.rows = !!probe.named("EngineX_AboutAccessCode")
                probe.say("about index=" + probe.aboutIndex + " code=" + (probe.code ? probe.code.length + " chars" : "none") + " rows=" + probe.rows)
                probe.check(probe.code.length > 0, "stream-sync gave the UI an access code")
                probe.go(2)
            } else if (s === 2) {
                if (t < 3) return
                const v = probe.named("Version")
                probe.secretsBefore = probe.secrets()
                probe.say("version line: " + String(v.text).replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").substring(0, 110))
                probe.check(String(v.text).indexOf(probe.mainItem.scConsoleUrl) >= 0, "the version line shows the console address", probe.mainItem.scConsoleUrl)
                probe.check(probe.codeOnScreen().length === 0, "hidden: no access code on the screen", probe.codeOnScreen().join(","))
                if (probe.rows) {
                    const b = probe.codeButton()
                    probe.check(!!b && b.visible && b.text !== probe.code && b.text.length > 0, "hidden: the access code row shows its button", b ? b.text : "none")
                }
                probe.shoot("1-hidden-top")
                probe.go(3)
            } else if (s === 3) {
                if (t === 0) probe.scrollTo(true)
                if (t < 2) return
                const img = probe.named("EngineX_AboutConsoleQRImage")
                probe.check(probe.codeOnScreen().length === 0, "hidden: no access code at the bottom", probe.codeOnScreen().join(","))
                if (probe.rows) {
                    const b = probe.qrButton()
                    probe.check(!!b && b.visible, "hidden: the QR row shows its button", b ? b.text : "none")
                    probe.check(!!img && String(img.source) === "" && !img.visible, "hidden: the QR image is not fetched", img ? String(img.source).substring(0, 48) : "none")
                } else {
                    probe.say("base: QR image visible=" + (img ? img.visible : "none") + " status=" + (img ? img.status : "none"))
                }
                probe.shoot("2-hidden-bottom")
                probe.go(probe.rows ? 4 : 20)
            } else if (s === 4) {
                if (t === 0) probe.touch(probe.qrButton(), "QR")
                if (t === 3) {
                    probe.check(probe.shown()[1] && !probe.shown()[0], "a real tap shows the QR code only", JSON.stringify(probe.shown()))
                    // Keep going if the touch did not land, so the other checks still run (the failure above stays).
                    if (!probe.shown()[1] && probe.qrButton()) { probe.fallback = true; probe.qrButton().clicked() }
                    probe.scrollTo(true)
                }
                const img = probe.named("EngineX_AboutConsoleQRImage")
                if (t < 4 || (t < 12 && !(img && img.status === Image.Ready))) return
                if (t === 4 || img.status !== Image.Ready) probe.scrollTo(true)
                probe.check(!!img && img.visible && img.status === Image.Ready && img.sourceSize.width > 0,
                            "the QR image loaded", img ? "status=" + img.status + " w=" + img.sourceSize.width : "none")
                probe.check(probe.secrets() === probe.secretsBefore, "the tap did not count as a secret tap", probe.secrets() + "/" + probe.secretsBefore)
                probe.check(probe.codeOnScreen().length === 0, "the QR code shown, the access code still hidden", probe.codeOnScreen().join(","))
                probe.shoot("3-revealed-bottom")
                probe.go(5)
            } else if (s === 5) {
                if (t === 0) probe.scrollTo(false)
                if (t === 1) probe.touch(probe.codeButton(), "code")
                if (t < 3) return
                if (t === 3 && !probe.shown()[0]) {
                    probe.check(false, "a real tap shows the access code", JSON.stringify(probe.shown()))
                    if (probe.codeButton()) { probe.fallback = true; probe.codeButton().clicked() }
                    return
                }
                const b = probe.codeButton()
                if (t === 3) probe.check(true, "a real tap shows the access code", JSON.stringify(probe.shown()))
                probe.check(!!b && b.text === probe.code, "the button shows the access code", b ? String(b.text.length) + " chars" : "none")
                probe.check(probe.codeOnScreen().length === 1, "the code is on the screen once", probe.codeOnScreen().join(","))
                probe.check(probe.secrets() === probe.secretsBefore, "the tap did not count as a secret tap", probe.secrets() + "/" + probe.secretsBefore)
                probe.shoot("4-revealed-top")
                probe.go(6)
            } else if (s === 6) {
                if (t === 0) probe.touch(probe.codeButton(), "code again")
                if (t < 3) return
                probe.check(!probe.shown()[0] && probe.shown()[1], "a second real tap hides the code, the QR code stays", JSON.stringify(probe.shown()))
                probe.check(probe.codeOnScreen().length === 0, "a second tap: no access code on the screen", probe.codeOnScreen().join(","))
                if (probe.shown()[0]) probe.mainItem.scConsoleSecretToggle("code")
                probe.go(7)
            } else if (s === 7) {
                const b = probe.bar()
                if (t === 0 && b) b.currentIndex = probe.aboutIndex === 0 ? 1 : 0
                if (t < 2) return
                if (t === 2) { probe.bothHidden("another Settings page"); return }
                if (!probe.onAbout()) return
                probe.go(8)
            } else if (s === 8) {
                const sv = PlanckGUI.views.screensaverView
                if (t === 1) probe.reveal()
                if (t === 2) {
                    probe.check(probe.shown()[0] && probe.shown()[1], "revealed before the screensaver", JSON.stringify(probe.shown()))
                    if (sv && typeof sv.previewPressed === "function") sv.previewPressed()
                    else probe.say("no screensaver view")
                }
                if (t < 4) return
                const v = probe.named("Version")
                probe.say("screensaver visible=" + (sv ? sv.visible : "none") + " ccOpen=" + cc.isOpen + " version visible=" + (v ? v.visible : "none"))
                probe.check(!!sv && sv.visible === true, "the screensaver came on")
                probe.check(cc.isOpen && !!v && v.visible, "About stayed open under the screensaver (the hide is the screensaver's)")
                probe.bothHidden("the screensaver")
                probe.shoot("5-screensaver")
                if (sv && typeof sv.prod === "function") sv.prod()
                probe.go(9)
            } else if (s === 9) {
                if (t < 2) return
                if (!probe.onAbout()) { if (t > 60) { probe.check(false, "About reopened after the screensaver"); probe.go(20) } return }
                probe.reveal()
                probe.check(probe.shown()[0] && probe.shown()[1], "revealed before the Control Center shuts", JSON.stringify(probe.shown()))
                cc.close()
                probe.go(10)
            } else if (s === 10) {
                if (t < 3) return
                probe.say("control center drag=" + cc.dragPosition + " isOpen=" + cc.isOpen)
                probe.bothHidden("the Control Center shut")
                probe.go(11)
            } else if (s === 11) {
                if (!probe.onAbout()) { if (t > 60) { probe.check(false, "About reopened"); probe.go(20) } return }
                probe.reveal()
                probe.revealedAt = Date.now()
                probe.check(probe.shown()[0] && probe.shown()[1], "revealed before the timer", JSON.stringify(probe.shown()))
                probe.go(12)
            } else if (s === 12) {
                // Wall-clock time: the probe's ticks run slow in the sandbox.
                const ms = Date.now() - probe.revealedAt
                if (ms >= 50000 && ms < 58000 && !probe.cache.still) {
                    probe.cache.still = true
                    probe.check(probe.shown()[0] && probe.shown()[1], "still shown after " + Math.round(ms / 1000) + " s", JSON.stringify(probe.shown()))
                }
                if (ms < 62000) return
                probe.say("timer check at " + Math.round(ms / 1000) + " s")
                probe.bothHidden("the one-minute timer")
                probe.go(20)
            } else if (s === 20) {
                probe.done = true
                probe.say("DONE passes=" + probe.passes + " fails=" + probe.fails + " rows=" + probe.rows + " fallback=" + probe.fallback)
                w.grabToImage(function(r) { r.saveToFile("/tmp/shot.png"); console.warn("CUSTOM-PROBE SHOT-SAVED"); Qt.quit() })
            }
        }
    }
}
