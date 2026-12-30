import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.18.2, own part since 0.24.0 (the Pairs pages have one too): Hue, Saturation and Lightness.
Column {
    id: hs
    property var r: null
    property string name: ""
    property real hue: 0              // 0-360, the others 0-1
    property real sat: 1
    property real lig: 0.5
    property string cur: ""           // the colour itself, "#rrggbb"
    signal slid(int k, real v, bool done)
    function at(k, t) {               // a slider's track at t (0-1)
        if (!r) return "#888888"
        return k === 0 ? r.ccHslHex(t * 360, 1, 0.5) : (k === 1 ? r.ccHslHex(hue, t, lig) : r.ccHslHex(hue, sat, t))
    }
    spacing: 2
    Repeater {
        model: ["Hue", "Saturation", "Lightness"]
        delegate: Item {
            objectName: hs.name + modelData
            readonly property int k: index
            readonly property real val: k === 0 ? hs.hue / 360 : (k === 1 ? hs.sat : hs.lig)
            width: parent.width; height: 50
            Text { width: 100; height: parent.height; verticalAlignment: Text.AlignVCenter; text: modelData; font.family: hs.r ? hs.r.ccEoFont : ""; font.pixelSize: 18; color: hs.r ? hs.r.ccEoLabel : "#9db3c8" }
            Item {
                id: trk
                x: 110; width: parent.width - 110 - 86; height: parent.height
                Rectangle {
                    x: 0; y: 15; width: parent.width; height: 20; radius: 10
                    border.width: 1; border.color: "#4dffffff"
                    gradient: Gradient {
                        orientation: Gradient.Horizontal
                        GradientStop { position: 0; color: hs.at(trk.parent.k, 0) }
                        GradientStop { position: 0.1667; color: hs.at(trk.parent.k, 0.1667) }
                        GradientStop { position: 0.3333; color: hs.at(trk.parent.k, 0.3333) }
                        GradientStop { position: 0.5; color: hs.at(trk.parent.k, 0.5) }
                        GradientStop { position: 0.6667; color: hs.at(trk.parent.k, 0.6667) }
                        GradientStop { position: 0.8333; color: hs.at(trk.parent.k, 0.8333) }
                        GradientStop { position: 1; color: hs.at(trk.parent.k, 1) }
                    }
                }
                Rectangle {
                    x: Math.round(trk.parent.val * trk.width) - 22; y: 3
                    width: 44; height: 44; radius: 22
                    color: hs.cur !== "" ? hs.cur : "#888888"
                    border.width: 3; border.color: "#ffffff"
                }
                MouseArea {
                    anchors.fill: parent; anchors.leftMargin: -20; anchors.rightMargin: -20
                    preventStealing: true
                    function at(mx) { return Math.max(0, Math.min(1, (mx - 20) / trk.width)) }
                    onPressed: function(mouse) { hs.slid(trk.parent.k, at(mouse.x), false) }
                    onPositionChanged: function(mouse) { hs.slid(trk.parent.k, at(mouse.x), false) }
                    onReleased: function(mouse) { hs.slid(trk.parent.k, at(mouse.x), true) }
                    onCanceled: hs.slid(trk.parent.k, trk.parent.val, true)
                }
            }
            Text {
                anchors.right: parent.right; width: 62; height: parent.height
                verticalAlignment: Text.AlignVCenter; horizontalAlignment: Text.AlignRight
                text: trk.parent.k === 0 ? Math.round(hs.hue) + "°" : Math.round(trk.parent.val * 100) + "%"
                font.family: hs.r ? hs.r.ccEoFont : ""; font.pixelSize: 18; color: hs.r ? hs.r.ccEoText : "#ffffff"
            }
        }
    }
}
