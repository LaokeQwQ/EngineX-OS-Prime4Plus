import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

Item {
    id: cs
    property var r: null
    property string label: ""
    property string sub: ""
    property bool on: false
    property bool off: false
    property bool beta: false
    signal tapped()
    width: 400; height: Math.max(64, csCol.height + 16)
    opacity: off ? 0.35 : 1
    Column {
        id: csCol
        anchors.verticalCenter: parent.verticalCenter; width: cs.width - 116
        spacing: 2
        Text {
            id: csLab
            width: parent.width; wrapMode: Text.Wrap; text: cs.label; font.family: cs.r ? cs.r.ccEoFont : ""; font.pixelSize: 20; font.bold: true; color: cs.r ? cs.r.ccEoText : "#ffffff"
            Rectangle {
                visible: cs.beta
                x: csLab.contentWidth + 10; anchors.verticalCenter: parent.verticalCenter
                width: csBeta.implicitWidth + 14; height: 24; radius: 6; color: "#ff9500"
                Text { id: csBeta; anchors.centerIn: parent; text: "BETA"; font.family: cs.r ? cs.r.ccEoFont : ""; font.pixelSize: 13; font.bold: true; color: "#000000" }
            }
        }
        Text { visible: cs.sub !== ""; width: parent.width; wrapMode: Text.Wrap; text: cs.sub; font.family: cs.r ? cs.r.ccEoFont : ""; font.pixelSize: 15; color: cs.r ? cs.r.ccEoLabel : "#9db3c8" }
    }
    Rectangle {
        anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter
        width: 96; height: 52; radius: 26
        color: cs.r ? (cs.on ? cs.r.ccEoOn : cs.r.ccEoBtn) : "#334055"
        border.width: cs.on ? 2 : 1; border.color: cs.r ? (cs.on ? cs.r.ccEoTeal : cs.r.ccEoLine) : "#526688"
        Rectangle { x: cs.on ? 50 : 6; y: 6; width: 40; height: 40; radius: 20; color: cs.on ? "#ffffff" : (cs.r ? cs.r.ccEoLabel : "#9db3c8") }
    }
    MouseArea { anchors.fill: parent; enabled: !cs.off; onClicked: cs.tapped() }
}
