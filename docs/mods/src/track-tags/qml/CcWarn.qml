import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.24.0: a yellow box with something to know.
Rectangle {
    id: wn
    property var r: null
    property string text: ""
    height: wnText.height + 24; radius: 10
    color: "#1affd60a"; border.width: 1; border.color: "#b3ffd60a"
    Text { id: wnText; x: 16; y: 12; width: parent.width - 32; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: wn.text; font.family: wn.r ? wn.r.ccEoFont : ""; font.pixelSize: 17; color: "#ffe680" }
}
