import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0

Item {
    id: probe
    visible: false
    property int tick: 0
    property bool requested: false
    property bool switched: false
    function controlCenterVisible(win) {
        let yes = false
        walk(win, function(o) { if (o.objectName === "ControlCenterTabView" && o.visible) yes = true })
        return yes
    }
    property bool captured: false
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
            if (probe.tick <= 12) console.warn("CCPROBE tick|" + probe.tick + "|open=" + (!!PlanckGUI.views.controlCenter.isOpen ? 1 : 0) + "|")
            probe.walk(win, function(o) {
                if (o.objectName === "DismissButton" && typeof o.clicked === "function") o.clicked()
                if (o.objectName === "NextButton" && typeof o.clicked === "function") o.clicked()
            })
            if (!probe.requested && probe.tick >= 3) {
                try { PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameSettings) } catch (e) {}
                probe.requested = true
                return
            }
            if (probe.requested && !probe.switched && probe.controlCenterVisible(win) && probe.tick >= 6) {
                try { PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameControlCenter) } catch (e) {}
                probe.switched = true
                return
            }
            if (probe.requested && !probe.switched && !probe.controlCenterVisible(win) && probe.tick < 20) {
                try { PlanckGUI.views.controlCenter.openTab(ControlCenterTabNameSettings) } catch (e) {}
            }
            if (probe.switched && !probe.captured && (PlanckGUI.views.controlCenter.isOpen || probe.tick >= 10)) {
                let stock = 0, custom = 0, content = 0
                probe.walk(win, function(o) {
                    if (o.objectName === "ControlCenter_TabContent" && o.visible) content = 1
                    if (o.objectName === "ControlCenter_UpfaderEcho" && o.visible) custom = 1
                    if (o.objectName === "Preferences_Entry" && o.icon && String(o.icon.source || "").indexOf("Faderecho.png") >= 0 && o.visible) stock = 1
                })
                console.warn("CCPROBE open|" + (PlanckGUI.views.controlCenter.isOpen ? 1 : 0) + "|content=" + content + "|stock=" + stock + "|custom=" + custom + "|hardwareFader=" + (!!Config.device.hasHardwareFaderFxButtons ? 1 : 0) + "|hasTransition=" + (!!Config.audio.fx.hasTransitionFx ? 1 : 0) + "|")
                if (probe.tick >= 10) {
                    probe.captured = true
                    win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png"); Qt.quit() })
                }
            }
        }
    }
}
