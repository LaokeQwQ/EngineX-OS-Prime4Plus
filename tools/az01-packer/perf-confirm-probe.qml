// Sandbox-only probe of the Performance Mode confirm. It opens the real prompt for @MODE@, saves a screenshot of it, presses Cancel
// (the level must stay), asks again and presses Switch (the level must change, or for a level that needs a restart the restart question
// must appear). Lines start with PERFUI. It never ships.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0
Item {
    id: probe
    visible: false
    property int tick: 0
    property var ui: null
    property string before: ""
    function walk(o, f) {
        if (!o) return
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f)
        if (o.contentItem && o.contentItem !== o) walk(o.contentItem, f)
    }
    function press(label) {
        let hit = null
        const win = probe.Window.window ? probe.Window.window.contentItem : null
        walk(win, function(o) { if (!hit && o.visible && o.text === label && typeof o.clicked === "function") hit = o })
        if (hit) hit.clicked()
        return !!hit
    }
    function texts() {
        const out = []
        const win = probe.Window.window ? probe.Window.window.contentItem : null
        walk(win, function(o) { if (o.visible && o.message !== undefined && String(o.message) !== "") out.push(String(o.title || "") + " :: " + String(o.message).replace(/\n/g, " / ")) })
        return out.join(" ;; ")
    }
    function level(cb) {
        const x = new XMLHttpRequest()
        x.onreadystatechange = function() {
            if (x.readyState !== 4) return
            let m = "?"
            try { m = JSON.parse(x.responseText).performanceMode || "standard" } catch (e) {}
            cb(m)
        }
        x.open("GET", "http://127.0.0.1:8080/v1/enginex/ui")
        x.send()
    }
    Timer {
        interval: 1000; repeat: true; running: true
        onTriggered: {
            probe.tick++
            const win = probe.Window.window ? probe.Window.window.contentItem : null
            if (!win) return
            if (probe.tick < 12) {
                if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
                if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
                PlanckGUI.views.prompts.drop("StemsDownload")
                Planck.getProperty("/GUI/CloseDialogs").translator.state = true
            }
            if (probe.tick === 4) {
                probe.walk(win, function(o) { if (!probe.ui && typeof o.scSetPerformanceMode === "function") probe.ui = o })
                console.warn("PERFUI found=" + (probe.ui ? 1 : 0))
                if (!probe.ui) { Qt.quit(); return }
                probe.before = probe.ui.scPerformanceMode
                probe.ui.scSetPerformanceMode("@MODE@")
            }
            if (probe.tick === 7) {
                console.warn("PERFUI prompt=" + probe.texts())
                if ("@AFTER@" !== "1") win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png") })
            }
            if (probe.tick === 9) {
                console.warn("PERFUI cancel-pressed=" + (probe.press(probe.ui.scT("Cancel")) ? 1 : 0))
            }
            if (probe.tick === 11) {
                probe.level(function(m) { console.warn("PERFUI after-cancel level=" + m + " ui=" + probe.ui.scPerformanceMode + " before=" + probe.before + " KEPT=" + (m === probe.before && probe.ui.scPerformanceMode === probe.before ? 1 : 0)) })
                probe.ui.scSetPerformanceMode("@MODE@")
            }
            if (probe.tick === 14) {
                console.warn("PERFUI switch-pressed=" + (probe.press(probe.ui.scT("Switch")) ? 1 : 0))
            }
            if (probe.tick === 17) {
                console.warn("PERFUI after-switch prompts=" + probe.texts())
                probe.level(function(m) { console.warn("PERFUI after-switch level=" + m + " CHANGED=" + (m === "@MODE@" ? 1 : 0)) })
                // @AFTER@=1: the picture is the screen after Switch (for a level that restarts Engine, its restart question)
                if ("@AFTER@" === "1") win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png") })
            }
        }
    }
}
