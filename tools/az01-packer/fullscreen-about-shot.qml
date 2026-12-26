import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0

Item {
    id: probe
    visible: false
    property int tick: 0
    property bool selected: false
    function walk(o, f) {
        if (!o) return
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f)
    }
    Timer {
        interval: 1000; repeat: true; running: true
        onTriggered: {
            probe.tick++
            if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
            if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
            PlanckGUI.views.prompts.drop("StemsDownload")
            Planck.getProperty("/GUI/CloseDialogs").translator.state = true
            const win = probe.Window.window ? probe.Window.window.contentItem : null
            if (!win) return
            probe.walk(win, function(o) {
                if (o.objectName === "DismissButton" && typeof o.clicked === "function") o.clicked()
                if (o.objectName === "NextButton" && typeof o.clicked === "function") o.clicked()
            })
            if (!probe.selected) {
                PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameSettings)
                probe.walk(win, function(o) {
                    if (o.objectName === "ControlCenter_SubTabBar" && o.visible && o.parent && o.parent.tabs) {
                        for (let i = 0; i < o.parent.tabs.count; i++) {
                            const d = String(o.parent.tabs.get(i).display || "")
                            if (d.indexOf("About") >= 0 || d.indexOf("关于") >= 0 || d.indexOf("關於") >= 0) {
                                o.currentIndex = i
                                probe.selected = true
                            }
                        }
                    }
                })
                return
            }
            if (probe.tick >= 7) win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png"); Qt.quit() })
        }
    }
}
