import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.23.0: one choice of a question, with a round (one of them) or square (any of them) mark.
Rectangle {
    id: pk
    property var r: null
    property string label: ""
    property string sub: ""
    property string count: ""
    property bool on: false
    property bool off: false
    property bool square: false
    signal tapped()
    width: 400; height: Math.max(64, pkCol.height + 20); radius: 10
    color: r ? (on ? Qt.rgba(r.ccEoOn.r, r.ccEoOn.g, r.ccEoOn.b, 0.35) : r.ccEoBtn) : "#334055"
    border.width: on ? 2 : 1; border.color: r ? (on ? r.ccEoTeal : r.ccEoLine) : "#526688"
    opacity: off ? 0.35 : 1
    Rectangle {
        x: 18; anchors.verticalCenter: parent.verticalCenter
        width: 30; height: 30; radius: pk.square ? 7 : 15
        color: pk.on ? "#ffffff" : "transparent"; border.width: 2; border.color: pk.on ? "#ffffff" : (pk.r ? pk.r.ccEoLabel : "#9db3c8")
        Rectangle { visible: pk.on && !pk.square; anchors.centerIn: parent; width: 12; height: 12; radius: 6; color: pk.r ? pk.r.ccEoOn : "#2d6fd2" }
        Text { visible: pk.on && pk.square; anchors.centerIn: parent; text: "✓"; font.pixelSize: 22; font.bold: true; color: pk.r ? pk.r.ccEoOn : "#2d6fd2" }
    }
    Column {
        id: pkCol
        x: 64; anchors.verticalCenter: parent.verticalCenter; width: pk.width - 64 - (pkRight.visible ? pkRight.width + 32 : 16)
        spacing: 3
        Text { width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: pk.label; font.family: pk.r ? pk.r.ccEoFont : ""; font.pixelSize: 19; font.bold: true; color: pk.r ? pk.r.ccEoText : "#ffffff" }
        Text { visible: pk.sub !== ""; width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: pk.sub; font.family: pk.r ? pk.r.ccEoFont : ""; font.pixelSize: 16; color: pk.r ? pk.r.ccEoLabel : "#9db3c8" }
    }
    Text { id: pkRight; visible: pk.count !== ""; anchors.right: parent.right; anchors.rightMargin: 18; anchors.verticalCenter: parent.verticalCenter; text: pk.count; font.family: pk.r ? pk.r.ccEoFont : ""; font.pixelSize: 17; font.bold: true; color: pk.r ? pk.r.ccEoText : "#ffffff" }
    MouseArea { anchors.fill: parent; enabled: !pk.off; onClicked: pk.tapped() }
}
