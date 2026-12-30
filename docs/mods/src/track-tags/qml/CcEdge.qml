import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.47.0 (slant and empty start / end don't explain themselves): a button with a small picture of a row that shows
// what it does. lean: how the edge stands (0 straight, 1 "/", -1 "\"); a, b: the colours left and right of it, "" = no colour.
Rectangle {
    id: ce
    property var r: null
    property string label: ""
    property bool on: false
    property int lean: 0
    property string a: "#3b82f6"
    property string b: "#f59e0b"
    property real at: 0.5
    signal tapped()
    width: 14 + 52 + 10 + Math.ceil(ceText.implicitWidth) + 16; height: 56; radius: 10
    color: r ? (on ? r.ccEoOn : r.ccEoBtn) : "#334055"
    border.width: on ? 2 : 1; border.color: r ? (on ? r.ccEoTeal : r.ccEoLine) : "#526688"
    onLeanChanged: pic.requestPaint()
    Canvas {
        id: pic
        x: 14; anchors.verticalCenter: parent.verticalCenter; width: 52; height: 26
        onPaint: {
            var c = getContext("2d"), w = width, h = height, x = w * ce.at, d = ce.lean * h * 0.35
            c.reset()
            c.fillStyle = "#0b0f15"; c.fillRect(0, 0, w, h)
            if (ce.a !== "") { c.fillStyle = ce.a; c.beginPath(); c.moveTo(0, 0); c.lineTo(x + d, 0); c.lineTo(x - d, h); c.lineTo(0, h); c.closePath(); c.fill() }
            if (ce.b !== "") { c.fillStyle = ce.b; c.beginPath(); c.moveTo(x + d, 0); c.lineTo(w, 0); c.lineTo(w, h); c.lineTo(x - d, h); c.closePath(); c.fill() }
            c.strokeStyle = "#9db3c8"; c.lineWidth = 1; c.strokeRect(0.5, 0.5, w - 1, h - 1)
        }
    }
    Text {
        id: ceText
        x: 76; anchors.verticalCenter: parent.verticalCenter
        text: ce.label; font.family: ce.r ? ce.r.ccEoFont : ""; font.pixelSize: 18; font.bold: true; color: ce.r ? (ce.on ? ce.r.ccEoOnInk : ce.r.ccEoText) : "#ffffff"
    }
    MouseArea { anchors.fill: parent; onClicked: ce.tapped() }
}
