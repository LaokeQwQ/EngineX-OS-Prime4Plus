import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// Shows that a page scrolls: a bar at its right, and while there is more below a fade with an arrow button.
Item {
    id: sb
    property var r: null
    property var of: null             // the Flickable
    readonly property bool on: !!of && of.visible && of.contentHeight > of.height + 1
    readonly property bool more: on && of.contentY < of.contentHeight - of.height - 4
    visible: on
    z: 5
    Rectangle {
        anchors.right: parent.right; anchors.rightMargin: 2
        width: 6; height: parent.height; radius: 3; color: "#26ffffff"
        Rectangle {
            width: 6; radius: 3; color: sb.r ? sb.r.ccEoTeal : "#4d94ff"
            height: sb.on ? Math.max(48, parent.height * sb.of.height / sb.of.contentHeight) : 0
            y: sb.on ? (parent.height - height) * Math.max(0, Math.min(1, sb.of.contentY / (sb.of.contentHeight - sb.of.height))) : 0
        }
    }
    Rectangle {
        visible: sb.more
        anchors.bottom: parent.bottom; width: parent.width - 18; height: 84
        gradient: Gradient {
            GradientStop { position: 0; color: "#0014161a" }
            GradientStop { position: 0.75; color: "#f014161a" }
        }
        Rectangle {
            objectName: "ccScrollMore"
            anchors.horizontalCenter: parent.horizontalCenter; anchors.bottom: parent.bottom; anchors.bottomMargin: 6
            width: 88; height: 48; radius: 24
            color: sb.r ? sb.r.ccEoBtn : "#333"; border.width: 1; border.color: sb.r ? sb.r.ccEoTeal : "#4d94ff"
            CcGlyph { anchors.centerIn: parent; width: 22; height: 22; kind: "down"; ink: sb.r ? sb.r.ccEoText : "#fff" }
            MouseArea { anchors.fill: parent; onClicked: sb.of.contentY = Math.min(sb.of.contentHeight - sb.of.height, sb.of.contentY + sb.of.height * 0.8) }
        }
    }
}
