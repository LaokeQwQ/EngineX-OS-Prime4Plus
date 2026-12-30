import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.18.0, own part since 0.24.0: the deck's 12 colours, two rows of 6.
Grid {
    id: ps
    property var r: null
    property string name: ""
    property string cur: ""           // "#rrggbb"
    signal picked(string hex)
    columns: 6; spacing: 8
    readonly property real cell: Math.min(76, Math.floor((width - 5 * 8) / 6))
    Repeater {
        model: ps.r ? ps.r.ccPresets : []
        delegate: Rectangle {
            objectName: ps.name + modelData.name
            readonly property bool on: ps.cur.toLowerCase() === "#" + modelData.hex
            width: ps.cell; height: ps.cell; radius: 10
            color: "#" + modelData.hex
            border.width: on ? 3 : 1; border.color: on ? "#ffffff" : "#66ffffff"
            Text { anchors.centerIn: parent; visible: parent.on; text: "✓"; font.pixelSize: 24; font.bold: true; color: ps.r ? ps.r.ccInkOn(modelData.hex) : "#000000" }
            MouseArea { anchors.fill: parent; onClicked: ps.picked("#" + modelData.hex) }
        }
    }
}
