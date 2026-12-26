import QtQuick 2.9
import Planck 1.0
import StateMap 1.0

// Sandbox only (auto-tracklist-sandbox.sh, #199): runs the driver's JavaScript inside the real Engine, one request at a time.
Item {
    id: probe
    property bool busy: false
    readonly property string ctrl: "http://127.0.0.1:18999"

    function tr(p) { const q = Planck.getProperty(p); if (!q || !q.translator) throw new Error("missing " + p); return q.translator }
    function find(item) {
        if (!item) return null
        if (item.scAutoTracklist !== undefined) return item
        for (const c of item.children || []) { const r = find(c); if (r) return r }
        return null
    }
    function pack() { let t = probe; while (t.parent) { t = t.parent; if (t.scAutoTracklist !== undefined) return t } return find(t) }
    readonly property var rec: Planck.recordingViewController
    readonly property var recNames: ["DriveSelect", "Ready", "Recording", "Paused", "Stopped", "ClearPrompt", "FilenamePrompt", "Result", "Normalising"]
    function recState() { for (const n of recNames) if (rec.state === RecordingViewStateController[n]) return n; return "state" + rec.state }
    function recEvent(name) { rec.processEvent(RecordingViewStateController[name]); return recState() }
    function answer(id, value) {
        const x = new XMLHttpRequest()
        x.onreadystatechange = function() { if (x.readyState === 4) probe.busy = false }
        x.open("POST", ctrl + "/answer?id=" + id)
        x.send(JSON.stringify(value === undefined ? null : value))
    }
    Timer {
        interval: 50; repeat: true; running: true
        onTriggered: {
            if (probe.busy) return
            probe.busy = true
            const x = new XMLHttpRequest()
            x.onreadystatechange = function() {
                if (x.readyState !== 4) return
                if (x.status !== 200 || !x.responseText) { probe.busy = false; return }
                const req = JSON.parse(x.responseText)
                let out
                try { out = {ok: eval(req.js)} } catch (e) { out = {error: String(e)} }
                probe.answer(req.id, out)
            }
            x.open("GET", probe.ctrl + "/next")
            x.send()
        }
    }
}
