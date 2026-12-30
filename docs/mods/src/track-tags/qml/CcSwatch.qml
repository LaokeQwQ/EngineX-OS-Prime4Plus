import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.44.0: a square with a group's colours on a track, side by side (cols: hex without "#").
Item {
    id: sw
    property var cols: []
    property color none: "transparent"
    Rectangle { anchors.fill: parent; radius: 6; visible: sw.cols.length === 0; color: sw.none }
    Repeater {
        model: sw.cols.length
        delegate: Item {   // each a slice of the whole rounded square
            x: Math.round(sw.width * index / sw.cols.length)
            width: Math.round(sw.width * (index + 1) / sw.cols.length) - x
            height: sw.height
            clip: true
            Rectangle { x: -parent.x; width: sw.width; height: sw.height; radius: 6; color: sw.cols[index] ? "#" + sw.cols[index] : "transparent" }
        }
    }
    Rectangle { anchors.fill: parent; radius: 6; color: "transparent"; border.width: 1; border.color: "#9a9aa0" }
}
