// Sandbox only (#510): open a view, start the stock screen saver the way Settings > Device > Screen Saver Time previews it
// (PlanckGUI.views.screensaverView.previewPressed()), then log where its dim layer lands in the window and save one frame.
// doc-shots.sh runs it as DOC_SHOT_CUSTOM_PROBE (it replaces QmlWarnings.qml in the sandbox pack only, never in an image).
// @VIEW@: "main" (the performance view) or "settings" (Control Center > Settings > About / Update).
// @SCALE@: the UI Scale percent to show (0 leaves it). A second-generation sandbox has no stream-sync to deliver ui_scale, so the
// probe sets the pack's scUIScale itself, as stream-sync would; stock has no UI Scale and is left alone.
// With DOC_SHOT_PAGE_SHOTS=1 the frame before the screen saver is saved too (/tmp/probe-shots/before.png).
// Lines stay short: Engine's log wraps a console line after about 120 characters.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0
Item {
    id: probe
    visible: false
    property int tick: 0
    property int opened: 0
    property int started: 0
    property bool done: false
    readonly property string view: "@VIEW@"
    readonly property int uiScale: @SCALE@
    function walk(o, f) {
        if (!o) return
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f)
    }
    function saver(win) {
        let s = null
        probe.walk(win, function(o) { if (o.objectName === "ScreenSaver") s = o })
        return s
    }
    function dismiss(win) {
        if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
        if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
        PlanckGUI.views.prompts.drop("StemsDownload")
        Planck.getProperty("/GUI/CloseDialogs").translator.state = true
        probe.walk(win, function(o) {
            if (o.objectName === "DismissButton" && typeof o.clicked === "function") o.clicked()
            if (o.objectName === "NextButton" && typeof o.clicked === "function") o.clicked()
        })
    }
    // /GUI/CloseDialogs closes the Control Center drawer too, and Engine ignores openTab while its start-up screens close:
    // dismiss only before opening, ask again each tick until the drawer is fully open, then pick the sub-tab.
    function openSettingsAbout(win) {
        const cc = PlanckGUI.views.controlCenter
        if (!cc.isOpen || cc.dragPosition < 0.95) { cc.openTab(ControlCenterTabNameSettings); return false }
        let ok = false
        probe.walk(win, function(o) {
            if (ok || o.objectName !== "ControlCenter_SubTabBar" || !o.visible || !o.parent || !o.parent.tabs) return
            const tabs = o.parent.tabs
            for (let i = 0; i < tabs.count; i++) {
                const d = String(tabs.get(i).display || "")
                if (d.indexOf("About") >= 0 || d.indexOf("关于") >= 0 || d.indexOf("關於") >= 0) { o.currentIndex = i; ok = true }
            }
        })
        return ok
    }
    Timer {
        interval: 1000; repeat: true; running: true
        onTriggered: {
            probe.tick++
            const win = probe.Window.window ? probe.Window.window.contentItem : null
            if (!win || probe.done) return
            if (probe.tick < 4) { probe.dismiss(win); return }
            if (probe.tick === 4 && probe.uiScale > 0) {
                const pack = typeof root !== "undefined" && root && typeof root.scUIScale === "number"
                if (pack && root.scUIScale !== probe.uiScale) root.scUIScale = probe.uiScale
                console.log("SCRSAVER-PROBE UI Scale " + (pack ? root.scUIScale : "none (stock)"))
            }
            if (!probe.opened) {
                if (probe.view === "settings") { if (probe.openSettingsAbout(win)) probe.opened = probe.tick }
                else probe.opened = probe.tick
                return
            }
            if (probe.opened && !probe.started && probe.tick === probe.opened + 3) {
                let has = "?"
                try { has = String(Config.ui.hasScreenSaver) } catch (e) {}
                console.log("SCRSAVER-PROBE view " + probe.view + " hasScreenSaver " + has + " win " + win.width + "x" + win.height)
                win.grabToImage(function(r) { r.saveToFile("/tmp/probe-shots/before.png") })
                return
            }
            if (probe.opened && !probe.started && probe.tick === probe.opened + 4) {
                PlanckGUI.views.screensaverView.previewPressed()
                probe.started = probe.tick
                return
            }
            if (probe.started && probe.tick === probe.started + 2) {
                probe.done = true
                const s = probe.saver(win)
                if (!s) {
                    console.log("SCRSAVER-PROBE FAIL no ScreenSaver item (view " + PlanckGUI.views.screensaverView.visible + ")")
                } else {
                    const a = s.mapToItem(win, 0, 0), b = s.mapToItem(win, s.width, s.height)
                    const f = function(v) { return (Math.round(v * 100) / 100).toString() }
                    console.log("SCRSAVER-PROBE rect " + f(a.x) + "," + f(a.y) + " " + f(b.x) + "," + f(b.y)
                                + " size " + f(s.width) + "x" + f(s.height) + " opacity " + s.opacity.toFixed(2))
                    const ui = typeof root !== "undefined" && root && root.transformed ? root.transformed : null
                    if (ui) console.log("SCRSAVER-PROBE canvas " + f(ui.x) + "," + f(ui.y) + " " + f(ui.width) + "x" + f(ui.height)
                                        + " scale " + f(ui.scale))
                    const pop = s.parent
                    if (pop) console.log("SCRSAVER-PROBE popup " + f(pop.x) + "," + f(pop.y) + " " + f(pop.width) + "x" + f(pop.height))
                    // Within a pixel: UI Scale's canvas is centred on whole pixels (anchors.alignWhenCentered), so its edges land up to a
                    // pixel off in window units; doc-shots.sh reads the frame's edge pixels as well.
                    const covers = a.x <= 1 && a.y <= 1 && b.x >= win.width - 1 && b.y >= win.height - 1
                    console.log("SCRSAVER-PROBE " + (covers ? "PASS" : "FAIL") + " dim layer covers the window")
                }
                win.grabToImage(function(r) { r.saveToFile("/tmp/shot.png"); console.log("SCRSAVER-PROBE SHOT-SAVED") })
            }
        }
    }
}
