import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.24.0: two or more choices side by side, one of them on. items: [[value, label], ...]
Rectangle {
    id: sg
    property var r: null
    property var items: []
    property var cur
    property bool fill: false         // as wide as asked, else as wide as its labels
    property int px: 17
    property string name: ""
    signal picked(var v)
    width: sgRow.width; height: 56; radius: 10
    color: r ? r.ccEoBtn : "#334055"; border.width: 1; border.color: r ? r.ccEoLine : "#526688"
    Row {
        id: sgRow
        Repeater {
            model: sg.items.length
            delegate: Rectangle {
                readonly property var it: sg.items[index] || ["", ""]
                readonly property bool on: sg.cur === it[0]
                objectName: sg.name + it[0]
                width: sg.fill ? sg.width / Math.max(1, sg.items.length) : sgText.implicitWidth + 36; height: sg.height; radius: 10
                color: on && sg.r ? sg.r.ccEoOn : "transparent"
                border.width: on ? 2 : 0; border.color: sg.r ? sg.r.ccEoTeal : "#4d94ff"
                Rectangle { visible: index > 0 && !parent.on && sg.cur !== (sg.items[index - 1] || [])[0]; width: 1; height: parent.height; color: sg.r ? sg.r.ccEoLine : "#526688" }
                Text { id: sgText; anchors.centerIn: parent; text: String(parent.it[1]); font.family: sg.r ? sg.r.ccEoFont : ""; font.pixelSize: sg.px; font.bold: parent.on; color: sg.r ? (parent.on ? sg.r.ccEoOnInk : sg.r.ccEoText) : "#ffffff" }
                MouseArea { anchors.fill: parent; onClicked: sg.picked(parent.it[0]) }
            }
        }
    }
}
