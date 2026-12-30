import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.24.0: a row of an options page: name, what it is, and what stands in it on the right.
Item {
    id: op
    property var r: null
    property string label: ""
    property string sub: ""
    default property alias inner: opSlot.data
    height: Math.max(72, opCol.height + 16)
    Column {
        id: opCol
        anchors.verticalCenter: parent.verticalCenter; width: parent.width - opSlot.width - 16
        Text { width: parent.width; wrapMode: Text.Wrap; text: op.label; font.family: op.r ? op.r.ccEoFont : ""; font.pixelSize: 19; font.bold: true; color: op.r ? op.r.ccEoText : "#ffffff" }
        Text { visible: op.sub !== ""; width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: op.sub; font.family: op.r ? op.r.ccEoFont : ""; font.pixelSize: 16; color: op.r ? op.r.ccEoLabel : "#9db3c8" }
    }
    Item { id: opSlot; anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter; width: childrenRect.width; height: childrenRect.height }
    Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: op.r ? op.r.ccEoLine : "#526688"; opacity: 0.6 }
}
