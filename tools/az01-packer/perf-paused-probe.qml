// Sandbox-only: with the level set to Club, the notice the Stems action shows (scReRoute on a track that has Stems). It never ships.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0
Item {
    id: probe
    visible: false
    property int tick: 0
    property var ui: null
    function walk(o, f) {
        if (!o) return
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f)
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
                probe.walk(win, function(o) { if (!probe.ui && typeof o.scReRoute === "function") probe.ui = o })
                console.warn("PERFUI found=" + (probe.ui ? 1 : 0))
                if (!probe.ui) return
                probe.ui.scPerformanceMode = "club"
                const r = probe.ui.scReRoute({stemState: 3, modelData: {trackId: 5, stems: 3}}, false)
                console.warn("PERFUI scReRoute=" + r + " text=" + probe.ui.scPausedText())
            }
            if (probe.tick === 8)
                win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png") })
        }
    }
}
