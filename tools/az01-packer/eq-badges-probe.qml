// Check and documentation only, never shipped: the status bar's channel EQ/Stems mode badges (#463).
// doc-shots.sh (DOC_SHOT_EQ_BADGES=off|on) fills @START@ ("off": no eq_mode_badges in settings.conf, "on": eq_mode_badges=1).
// On the player view the probe reads the badge grid (EngineX_ChannelModes) as Engine starts, switches the setting the way the
// Settings row does (root.scCall, through stream-sync), reads it again, switches it back and reads it a third time: no Engine
// restart in between. Each state is saved in /tmp/probe-shots; lines are "EQBADGE-PROBE ..." records.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0
Item {
    id: probe
    visible: false
    readonly property bool startOn: "@START@" === "on"
    property int tick: 0
    property int fails: 0
    property var main: null
    function walk(o, f) {
        if (!o) return
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f)
    }
    function say(text) { console.log("EQBADGE-PROBE " + text) }
    function check(ok, what) { if (!ok) fails++; say((ok ? "PASS " : "FAIL ") + what) }
    // Every badge grid (main status bar, side screen status bar) and what a shown one says.
    function grids(win) {
        const all = [], shown = []
        probe.walk(win, function(o) {
            if (o.objectName !== "EngineX_ChannelModes") return
            all.push(o)
            let on = o.visible
            for (let p = o.parent; on && p; p = p.parent) on = p.visible
            if (on) shown.push(o)
        })
        const labels = []
        for (const g of shown) for (let i = 0; i < g.children.length; i++) if (typeof g.children[i].text === "string") labels.push(g.children[i].text)
        return {all: all.length, shown: shown.length, labels: labels.join(",")}
    }
    function record(win, tag, wantShown) {
        const g = grids(win)
        say("state=" + tag + " flag=" + main.scEqModeBadges + " hasStemsEq=" + main.scHasStemsEq + " board=" + main.scBoard +
            " grids=" + g.all + " shown=" + g.shown + " labels=" + g.labels)
        check(main.scEqModeBadges === wantShown, tag + ": setting is " + (wantShown ? "on" : "off"))
        check(wantShown ? (g.shown >= 1 && /^1 (EQ|ST)/.test(g.labels)) : g.shown === 0, tag + ": badges " + (wantShown ? "shown" : "hidden"))
        win.grabToImage(function(result) { result.saveToFile("/tmp/probe-shots/" + tag + ".png"); probe.say("saved " + tag) })
    }
    function finish(win) {
        say("DONE fails=" + fails)
        win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png"); console.log("EQBADGE-PROBE SHOT-SAVED") })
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
            Planck.getProperty("/GUI/CloseDialogs").translator.state = true
            probe.walk(win, function(o) {
                if (o.objectName === "DismissButton" && typeof o.clicked === "function") o.clicked()
                if (o.objectName === "NextButton" && typeof o.clicked === "function") o.clicked()
            })
            if (!probe.main) probe.walk(win, function(o) { if (!probe.main && typeof o.scEqModeBadges !== "undefined") probe.main = o })
            if (!probe.main) { if (probe.tick === 30) { probe.check(false, "pack loaded"); probe.finish(win) } return }
            // The status bar of the player view (the sandbox opens on the browse view).
            if (probe.tick >= 4) Planck.getProperty("/GUI/ShowBrowseView").translator.state = false
            if (probe.tick === 10) probe.record(win, "1-start", probe.startOn)
            if (probe.tick === 11) probe.main.scCall("eqModeBadges=" + (probe.startOn ? 0 : 1))   // the Settings row's own call
            if (probe.tick === 16) probe.record(win, "2-switched", !probe.startOn)
            if (probe.tick === 17) probe.main.scCall("eqModeBadges=" + (probe.startOn ? 1 : 0))
            if (probe.tick === 22) probe.record(win, "3-switched-back", probe.startOn)
            if (probe.tick === 24) probe.finish(win)
        }
    }
}
