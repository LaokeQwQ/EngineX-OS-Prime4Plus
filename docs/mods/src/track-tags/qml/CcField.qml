import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.25.0: a text that can be tapped to type in it.
Rectangle {
    id: fd
    property var r: null
    property string text: ""
    property string hint: ""
    property int px: 20
    signal tapped()
    height: 60; radius: 10
    color: r ? r.ccEoBack : "#0b0f15"; border.width: 1; border.color: r ? r.ccEoLine : "#526688"
    Text { x: 14; width: parent.width - 28; height: parent.height; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight; textFormat: Text.PlainText; text: fd.text !== "" ? fd.text : fd.hint; font.family: fd.r ? fd.r.ccEoFont : ""; font.pixelSize: fd.px; font.bold: fd.text !== ""; color: fd.r ? (fd.text !== "" ? fd.r.ccEoText : fd.r.ccEoLabel) : "#ffffff" }
    MouseArea { anchors.fill: parent; onClicked: fd.tapped() }
}
