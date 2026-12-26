// Sandbox only (fx-led-sandbox.sh, boards JC11S and JC11), never shipped: swapped in for the pack's QmlWarnings.qml.
// The channel level meters of PRIME 4 / PRIME 4+ after a turn on LINE (#333). The panel's LINE / USB switches are notes 21-24 on MIDI
// channel 16 for the channels 3, 1, 2, 4 (stock <board>_Controller_Assignments.qml); a channel's meter is CC 10 on MIDI channel 1-4. No
// deck plays, so Engine's level never changes. After "usb-<n>" the trace must hold that channel's CC 10 again:
//   FXLED_BOARD=JC11S FXLED_CARD="PRIME 4 Audio" bash tools/az01-packer/fx-led-sandbox.sh <dir> tools/az01-packer/line-meter-probe.qml
//   python3 -I tools/az01-packer/fx_led_trace.py <dir>/run/trace.log --line-meter
import QtQuick 2.12
import Planck 1.0

Item {
    id: probe
    visible: false
    readonly property var order: [3, 1, 2, 4]
    property var steps: []
    property int at: 0
    property real next: 0

    function tr(path) { const p = Planck.getProperty(path); return p ? p.translator : null }
    function http(path) {
        const x = new XMLHttpRequest()
        x.open("GET", "http://127.0.0.1:8098" + path, false)
        x.send()
    }
    function line(channel, on) {
        http("/mark?l=" + (on ? "line-" : "usb-") + channel)
        http("/note?ch=15&note=" + (21 + order.indexOf(channel)) + "&vel=" + (on ? 127 : 0))
    }
    function state() {
        return order.map(function (n) {
            const r = tr("/Engine/Mixer/Channel" + n + "/RequestLineIn"), l = tr("/Engine/Mixer/Channel" + n + "/Line")
            return n + ":" + (r ? Number(r.value) : "-") + "/" + (l ? (l.state ? 1 : 0) : "-")
        }).join(" ")
    }
    Component.onCompleted: {
        const s = [[8000, function () {
            const v = PlanckGUI.views
            if (v.outOfBoxUpdateScreenShowing) v.outOfBoxUpdateScreenShowing = false
            if (v.onBoardingController) v.onBoardingController.close()
            root.scUiLoaded = true
        }]]
        for (const n of [3, 4]) {
            s.push([3000, function () { probe.line(n, true) }])
            s.push([200, function () { console.warn("LINEM ON|" + n + "|" + probe.state() + "|") }])
            s.push([4000, function () { probe.line(n, false) }])
            s.push([200, function () { console.warn("LINEM OFF|" + n + "|" + probe.state() + "|") }])
        }
        s.push([500, function () { probe.http("/mark?l=end"); console.warn("LINEM DONE|") }])
        steps = s
        next = Date.now() + 500
    }
    Timer {
        interval: 50; running: true; repeat: true
        onTriggered: {
            if (probe.at >= probe.steps.length || Date.now() < probe.next) return
            const s = probe.steps[probe.at++]
            try { s[1]() } catch (e) { console.warn("LINEM ERROR|" + probe.at + "|" + e + "|") }
            probe.next = Date.now() + s[0]
        }
    }
}
