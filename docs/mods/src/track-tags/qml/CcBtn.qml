import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.19.0: the Colours pop-up's buttons, switches and sliders (r: the clock, for Engine's Style colours).
Rectangle {
    id: cb
    property var r: null
    property string label: ""
    property bool on: false
    property bool off: false
    property int px: 19
    property color ink: r ? (on ? r.ccEoOnInk : r.ccEoText) : "#ffffff"
    signal tapped()
    width: Math.max(56, Math.ceil(cbText.implicitWidth) + 40); height: 56; radius: 10
    color: r ? (on ? r.ccEoOn : r.ccEoBtn) : "#334055"
    border.width: on ? 2 : 1; border.color: r ? (on ? r.ccEoTeal : r.ccEoLine) : "#526688"
    opacity: off ? 0.35 : 1
    Text {
        id: cbText
        anchors.centerIn: parent; width: Math.min(implicitWidth, cb.width - 16); elide: Text.ElideRight; horizontalAlignment: Text.AlignHCenter
        text: cb.label; font.family: cb.r ? cb.r.ccEoFont : ""; font.pixelSize: cb.px; font.bold: true; color: cb.ink
    }
    MouseArea { anchors.fill: parent; enabled: !cb.off; onClicked: cb.tapped() }
}
