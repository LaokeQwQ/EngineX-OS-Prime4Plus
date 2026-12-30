import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.21.0, own part since 0.24.0: every icon to choose from: Recent, the sections, number and letter badges.
Column {
    id: ig
    property var r: null
    property string name: ""
    property bool open: false         // filled only while it is on screen
    property string cur: ""
    signal picked(string icon)        // "letter": the letter still has to be typed
    readonly property real cell: Math.floor((width - (cols - 1) * 6) / cols)
    readonly property int cols: Math.max(10, Math.floor((width + 6) / 66))
    spacing: 8
    Repeater {
        model: {
            if (!ig.open || !ig.r) return []
            var out = [], rc = ig.r.ccRecentIcons || []
            if (rc.length > 0) out.push({ t: "Recent", ids: rc })
            var cats = ig.r.ccIconCats || [], l = ig.r.ccIconList || []
            for (var c = 0; c < cats.length; c++) {
                var ids = []
                for (var i = 0; i < l.length; i++) if (l[i].cat === c && l[i].hidden !== true) ids.push(l[i].id)   // 0.21.9: retired icons aren't offered
                out.push({ t: cats[c], ids: ids })
            }
            out.push({ t: "Badges", ids: ["n1", "n2", "n3", "n4", "n5", "letter"] })
            return out
        }
        delegate: Column {
            width: ig.width
            spacing: 6
            Text { text: modelData.t; font.family: ig.r.ccEoFont; font.pixelSize: 17; font.bold: true; color: ig.r.ccEoText }
            Flow {
                width: parent.width
                spacing: 6
                Repeater {
                    model: modelData.ids
                    delegate: Rectangle {
                        objectName: ig.name + modelData
                        readonly property bool on: ig.cur !== "" && ig.cur === modelData
                        width: ig.cell; height: ig.cell; radius: 10
                        color: on ? ig.r.ccEoOn : "#1a222d"
                        border.width: on ? 2 : 1; border.color: on ? ig.r.ccEoTeal : ig.r.ccEoLine
                        CcIcon {
                            visible: modelData !== "letter"
                            anchors.centerIn: parent; width: Math.round(parent.width * 0.6); height: width
                            r: ig.r; icon: modelData === "letter" ? "" : modelData; ink: "#" + ig.r.ccIconHex(modelData)
                        }
                        Text {
                            visible: modelData === "letter"
                            anchors.centerIn: parent; text: "A…"
                            font.family: ig.r.ccEoFont; font.pixelSize: 20; font.bold: true; color: ig.r.ccEoText
                        }
                        MouseArea { anchors.fill: parent; onClicked: ig.picked(modelData) }
                    }
                }
            }
        }
    }
}
