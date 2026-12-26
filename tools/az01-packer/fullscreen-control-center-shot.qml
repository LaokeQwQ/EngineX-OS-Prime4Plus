import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0

Item {
    id: probe
    visible: false
    property int tick: 0
    property bool opened: false
    function walk(o) {
        if (!o) return
        if (o.objectName === "DismissButton" && typeof o.clicked === "function") o.clicked()
        if (o.objectName === "NextButton" && typeof o.clicked === "function") o.clicked()
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i])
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
            probe.walk(win)
            if (!probe.opened && probe.tick >= 3) {
                PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameControlCenter)
                probe.opened = true
                return
            }
            if (probe.opened && probe.tick >= 7) win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png"); Qt.quit() })
        }
    }
}
