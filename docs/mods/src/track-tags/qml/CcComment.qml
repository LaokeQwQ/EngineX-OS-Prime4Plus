import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.25.0: a comment as it is or will be, the part that belongs to a pair in green; room on the right for a button.
Rectangle {
    id: cm
    property var r: null
    property string name: ""
    property string before: ""
    property string mine: ""
    property string after: ""
    default property alias inner: cmSlot.data
    function esc(t) { return String(t || "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;") }
    height: Math.max(cmText.height + 24, cmSlot.height > 0 ? cmSlot.height + 12 : 0); radius: 6
    color: "#59000000"; border.width: 1; border.color: Qt.rgba(1, 1, 1, 0.12)
    Text {
        id: cmText
        objectName: cm.name
        x: 14; anchors.verticalCenter: parent.verticalCenter; width: parent.width - 28 - (cmSlot.width > 0 ? cmSlot.width + 4 : 0); wrapMode: Text.Wrap; textFormat: Text.StyledText
        text: cm.before + cm.mine + cm.after === "" ? "Empty comment" : cm.esc(cm.before) + (cm.mine !== "" ? "<font color=\"#7dff9b\"><b>" + cm.esc(cm.mine) + "</b></font>" : "") + cm.esc(cm.after)
        font.family: cm.r ? cm.r.ccEoFont : ""; font.pixelSize: 17; color: cm.r ? cm.r.ccEoLabel : "#9db3c8"
    }
    Item { id: cmSlot; anchors.right: parent.right; anchors.rightMargin: 6; anchors.verticalCenter: parent.verticalCenter; width: childrenRect.width; height: childrenRect.height }
}
