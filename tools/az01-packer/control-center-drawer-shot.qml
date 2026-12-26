import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0

Item {
    id: probe
    visible: false
    property int tick: 0
    property bool switched: false
    function walk(o, f) { if (!o) return; f(o); if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f) }
    function find(name, root) { let hit = null; walk(root, function(o) { if (!hit && o.objectName === name && o.visible) hit = o }); return hit }
    Timer {
        interval: 1000; repeat: true; running: true
        onTriggered: {
            probe.tick++
            const win = probe.Window.window ? probe.Window.window.contentItem : null
            if (!win) return
            if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
            if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
            PlanckGUI.views.prompts.drop("StemsDownload")
            Planck.getProperty("/GUI/CloseDialogs").translator.state = true
            walk(win, function(o) { if (o.objectName === "DismissButton" && typeof o.clicked === "function") o.clicked(); if (o.objectName === "NextButton" && typeof o.clicked === "function") o.clicked() })
            if (!probe.switched) {
                try { PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameSettings) } catch (e) {}
                const view = find("ControlCenterTabView", win)
                if (view && probe.tick >= 5) {
                    try { PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameControlCenter) } catch (e) {}
                    probe.switched = true
                }
                return
            }
            const drawer = find("ControlCenterTabView", win)
            if (drawer && probe.tick >= 8) {
                let tiles = 0, faderStock = 0, faderCustom = 0
                walk(drawer, function(o) { if (o.objectName === "ControlCenter_UpfaderEcho" && o.visible) faderCustom = 1; if (o.objectName === "Preferences_Entry" && o.icon && String(o.icon.source || "").indexOf("Faderecho.png") >= 0 && o.visible) faderStock = 1; if (o.objectName && String(o.objectName).indexOf("ControlCenter_") === 0 && o.visible) tiles++ })
                console.warn("CCDRAWER tiles=" + tiles + " stock=" + faderStock + " custom=" + faderCustom + " size=" + Math.round(drawer.width) + "x" + Math.round(drawer.height) + "|")
                drawer.grabToImage(function(result) { result.saveToFile("/tmp/shot.png"); Qt.quit() })
            }
        }
    }
}
