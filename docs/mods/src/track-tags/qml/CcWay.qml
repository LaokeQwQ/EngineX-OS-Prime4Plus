import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.24.0: a way to mix; an own one has a small button to change it.
Rectangle {
    id: wy
    property var r: null
    property var w: null
    property bool on: false           // chosen
    property bool tick: false
    property bool dim: false
    property bool own: false
    signal tapped()
    signal edit()
    height: 76; radius: 10
    color: !r ? "#334055" : on ? Qt.rgba(r.ccEoOn.r, r.ccEoOn.g, r.ccEoOn.b, 0.35) : dim ? "transparent" : r.ccEoBtn
    border.width: on ? 2 : 1; border.color: on ? "#ffffff" : (r ? r.ccEoLine : "#526688")
    CcIcon { x: wy.own ? 12 : 16; anchors.verticalCenter: parent.verticalCenter; width: wy.own ? 30 : 36; height: width; opacity: wy.dim ? 0.5 : 1; r: wy.r; icon: wy.w && wy.w.icon ? String(wy.w.icon) : ""; ink: wy.w && wy.w.color ? String(wy.w.color) : "#ffffff" }
    Text {
        x: wy.own ? 50 : 64; anchors.verticalCenter: parent.verticalCenter; width: parent.width - x - (wy.own ? 46 : 0) - (wy.tick ? (wy.own ? 26 : 40) : 10); wrapMode: Text.WordWrap; maximumLineCount: 2; elide: Text.ElideRight; textFormat: Text.PlainText
        text: wy.w ? String(wy.w.name || "") : ""
        font.family: wy.r ? wy.r.ccEoFont : ""; font.pixelSize: wy.own ? 16 : 18; font.bold: !wy.dim; color: wy.r ? (wy.dim ? wy.r.ccEoLabel : wy.r.ccEoText) : "#ffffff"
    }
    CcGlyph { visible: wy.tick; anchors.right: parent.right; anchors.rightMargin: wy.own ? 52 : 16; anchors.verticalCenter: parent.verticalCenter; width: wy.own ? 16 : 20; height: width; kind: "check"; ink: wy.r ? wy.r.ccEoText : "#ffffff" }
    MouseArea { anchors.fill: parent; onClicked: wy.tapped() }
    Rectangle {
        objectName: "ccPrWayEdit"
        visible: wy.own
        anchors.right: parent.right; width: 46; height: parent.height; color: "transparent"
        Rectangle { width: 1; height: parent.height; color: wy.r ? wy.r.ccEoLine : "#526688" }
        Row { anchors.centerIn: parent; spacing: 5; Repeater { model: 3; delegate: Rectangle { width: 6; height: 6; radius: 3; color: wy.r ? wy.r.ccEoText : "#ffffff" } } }
        MouseArea { anchors.fill: parent; onClicked: wy.edit() }
    }
}
