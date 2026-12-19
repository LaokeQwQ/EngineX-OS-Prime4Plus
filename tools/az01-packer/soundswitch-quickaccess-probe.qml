// Check and documentation only: the top-bar SoundSwitch quick access button.
// doc-shots.sh (DOC_SHOT_SSQA=on|off|tap) fills @SETPROPS@ (JSON object of EngineX UI state properties, set before the shot) and @TAP@
// (true: tap the button and read the stock SoundSwitch view state). The probe logs SSQA-PROBE lines and saves /tmp/shot.png.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0
Item {
    id: probe
    visible: false
    property int tick: 0
    property int tapped: 0
    function walk(o, f) {
        if (!o) return
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f)
    }
    function setProps(win) {
        const props = @SETPROPS@
        probe.walk(win, function(o) {
            if (typeof o.scSoundSwitchQuickAccess === "undefined") return
            for (const k in props) o[k] = props[k]
        })
    }
    function findButton(win) {
        // Several status bars may exist (player view, browse view, Loaders that are not active): take a visible one.
        let b = null
        probe.walk(win, function(o) { if (o.objectName === "StatusBar_SoundSwitchButton" && (!b || o.visible)) b = o })
        return b
    }
    function quickAccess(win) {
        let v = "none"
        probe.walk(win, function(o) { if (typeof o.scSoundSwitchQuickAccess !== "undefined") v = o.scSoundSwitchQuickAccess })
        return v
    }
    function board(win) {
        let v = "none"
        probe.walk(win, function(o) { if (typeof o.scBoard !== "undefined") v = o.scBoard })
        return v
    }
    function viewState() {
        const p = Planck.getProperty("/GUI/SoundSwitchView")
        return p && p.translator ? p.translator.state : "none"
    }
    Timer {
        interval: 1000; repeat: true; running: true
        onTriggered: {
            probe.tick++
            const win = probe.Window.window ? probe.Window.window.contentItem : null
            if (!win) return
            if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
            if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
            PlanckGUI.views.prompts.drop("StemsDownload")
            if (!probe.tapped) Planck.getProperty("/GUI/CloseDialogs").translator.state = true
            probe.walk(win, function(o) {
                if (probe.tapped) return
                if (o.objectName === "DismissButton" && typeof o.clicked === "function") o.clicked()
                if (o.objectName === "NextButton" && typeof o.clicked === "function") o.clicked()
            })
            if (!probe.tapped) probe.setProps(win)
            // @LIGHTING@: "on" or "off" sets the stock Engine Lighting switch before the shot; "" leaves it alone.
            if ("@LIGHTING@" !== "" && "@LIGHTING@" !== "@" + "LIGHTING@") {
                const ssEn = Planck.getProperty("/GUI/SoundSwitchViewEnabled")
                if (ssEn && ssEn.translator) ssEn.translator.state = ("@LIGHTING@" === "on")
            }
            // The button sits in the player view's top bar, next to Bluetooth; the sandbox opens on the browse view.
            if (probe.tick >= 4) Planck.getProperty("/GUI/ShowBrowseView").translator.state = false
            const b = probe.findButton(win)
            if (probe.tick === 12) probe.walk(win, function(o) {
                if (o.objectName === "StatusBar_SoundSwitchButton")
                    console.log("SSQA-PROBE instance visible=" + o.visible + " size=" + o.width + "x" + o.height + " parent=" + o.parent
                        + " parentVisible=" + (o.parent ? o.parent.visible : "-") + " enabled=" + o.enabled + " opacity=" + o.opacity)
            })
            if (probe.tick % 3 === 0)
                console.log("SSQA-PROBE tick=" + probe.tick + " button=" + (b ? "present" : "absent") + " visible=" + (b ? b.visible : "-")
                    + " size=" + (b ? b.width + "x" + b.height : "-") + " viewState=" + probe.viewState()
                    + " lightingOn=" + (b ? b.lightingOn : "-")
                    + " soundSwitchIntegrated=" + (!!Config.integrations && !!Config.integrations.soundSwitch)
                    + " quickAccess=" + probe.quickAccess(win) + " board=" + probe.board(win))
            if (@TAP@ && !probe.tapped && probe.tick >= 10) {
                if (!b || !b.visible) { console.log("SSQA-PROBE TAP-FAIL button not visible"); probe.tapped = -1; return }
                console.log("SSQA-PROBE TAP before=" + probe.viewState())
                b.clicked()
                probe.tapped = probe.tick
            }
            if (probe.tapped > 0 && probe.tick === probe.tapped + 2) {
                console.log("SSQA-PROBE TAP after=" + probe.viewState())
                win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png"); console.log("SSQA-PROBE SHOT-SAVED") })
            }
            if (!@TAP@ && probe.tick === 14)
                win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png"); console.log("SSQA-PROBE SHOT-SAVED") })
        }
    }
}
