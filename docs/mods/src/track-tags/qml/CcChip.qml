import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.24.0: a detail of a pair: "+ how" (dashed) or what was chosen, with its icon.
Rectangle {
    id: ch
    property var r: null
    property string label: ""
    property string icon: ""
    property string ink: "#ffffff"
    property bool empty: false
    property real maxW: 9999
    signal tapped()
    width: chRow.width + 28; height: 48; radius: 10
    color: empty || !r ? "transparent" : r.ccEoBtn
    border.width: empty ? 0 : 1; border.color: r ? r.ccEoLine : "#526688"
    CcDash { anchors.fill: parent; visible: ch.empty; ink: ch.r ? ch.r.ccEoLabel : "#9db3c8" }
    Row {
        id: chRow
        anchors.centerIn: parent; spacing: 10
        CcIcon { visible: ch.icon !== ""; anchors.verticalCenter: parent.verticalCenter; width: 28; height: 28; r: ch.r; icon: ch.icon; ink: ch.ink }
        Text { anchors.verticalCenter: parent.verticalCenter; width: Math.min(implicitWidth, ch.maxW - 28 - (ch.icon !== "" ? 38 : 0)); elide: Text.ElideRight; text: ch.label; textFormat: Text.PlainText; font.family: ch.r ? ch.r.ccEoFont : ""; font.pixelSize: 17; font.bold: !ch.empty; color: ch.r ? (ch.empty ? ch.r.ccEoLabel : ch.r.ccEoText) : "#ffffff" }
    }
    MouseArea { anchors.fill: parent; onClicked: ch.tapped() }
}
