// Sandbox-only #487 observation. It raises the stock profile-load request and
// records the real Engine prompt tree and profile translators. It never ships.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0

Item {
    id: probe
    visible: false
    property int phase: 0
    property int ticks: 0
    property bool done: false

    function tr(path) {
        const p = Planck.getProperty(path)
        return p && p.translator ? p.translator : null
    }

    function value(path) {
        const t = tr(path)
        if (!t) return "missing"
        if (t.state !== undefined) return "state=" + (t.state ? 1 : 0)
        if (t.string !== undefined) return "string=" + String(t.string)
        return "present"
    }

    function walk(o, seen, f) {
        if (!o || seen.has(o)) return
        seen.add(o)
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; ++i) walk(o.children[i], seen, f)
        if (o.contentItem && o.contentItem !== o) walk(o.contentItem, seen, f)
        if (o.item && o.item !== o) walk(o.item, seen, f)
    }

    function dumpPrompt(tag) {
        const rows = []
        const re = /load|profile|copy|drive|yes|no|ok/i
        const win = probe.Window.window
        if (win && win.contentItem) walk(win.contentItem, new Set(), function(o) {
            const text = o.text !== undefined ? String(o.text) : ""
            const title = o.title !== undefined ? String(o.title) : ""
            const message = o.message !== undefined ? String(o.message) : ""
            const objectName = o.objectName !== undefined ? String(o.objectName) : ""
            const line = [objectName, text, title, message].filter(x => x !== "").join("|")
            if (line && re.test(line) && (o.visible === undefined || o.visible)) rows.push(line.slice(0, 240))
        })
        console.warn("I487 PROMPT|" + tag + "|" + (rows.length ? rows.join(";;") : "none") + "|")
    }

    function dumpProperties(tag) {
        const paths = [
            "/GUI/AskToLoadProfile",
            "/Client/Preferences/Profile/ShowLoadDialog",
            "/Client/Preferences/Profile/LoadApplicationProfile",
            "/Client/Preferences/Profile/Copy",
            "/Client/Preferences/Profile/SaveApplicationProfile",
            "/GUI/FinshedLoadingProfile",
            "/GUI/SelectDatabaseSource"
        ]
        console.warn("I487 PROPS|" + tag + "|" + paths.map(p => p + "=" + value(p)).join(";") + "|")
    }

    Timer {
        interval: 500
        repeat: true
        running: true
        onTriggered: {
            probe.ticks++
            if (probe.phase === 0 && probe.ticks >= 6) {
                probe.dumpProperties("before")
                const ask = probe.tr("/GUI/AskToLoadProfile")
                if (ask) ask.state = true
                probe.dumpProperties("after-ask")
                probe.phase = 1
                return
            }
            if (probe.phase === 1 && probe.ticks >= 10) {
                probe.dumpPrompt("ask")
                probe.dumpProperties("ask-visible")
                const show = probe.tr("/Client/Preferences/Profile/ShowLoadDialog")
                if (show && !show.state) show.state = true
                probe.phase = 2
                return
            }
            if (probe.phase === 2 && probe.ticks >= 14) {
                probe.dumpPrompt("show-load-dialog")
                probe.dumpProperties("show-load-dialog")
                console.warn("I487 DONE|PASS|prompt-observation|")
                const win = probe.Window.window
                const finish = function() {
                    const quit = probe.tr("/Client/Quit")
                    if (quit) quit.state = true
                }
                if (win && win.contentItem && win.contentItem.grabToImage) {
                    win.contentItem.grabToImage(function(result) {
                        result.saveToFile("/tmp/shot.png")
                        console.warn("OVERLAP-PROBE SHOT-SAVED")
                        finish()
                    })
                } else {
                    console.warn("OVERLAP-PROBE SHOT-SAVED")
                    finish()
                }
                stop()
            }
        }
    }
}
