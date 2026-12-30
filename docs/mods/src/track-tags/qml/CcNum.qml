import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.24.0: the number of a song in a pair; n 0: an empty round.
Rectangle {
    property var r: null
    property int n: 0
    width: 34; height: 34; radius: 17
    color: n > 0 ? "#ffffff" : "transparent"; border.width: n > 0 ? 0 : 2; border.color: r ? r.ccEoLine : "#526688"
    Text { anchors.centerIn: parent; visible: parent.n > 0; text: parent.n; font.family: parent.r ? parent.r.ccEoFont : ""; font.pixelSize: 18; font.bold: true; color: "#0b0f15" }
}
