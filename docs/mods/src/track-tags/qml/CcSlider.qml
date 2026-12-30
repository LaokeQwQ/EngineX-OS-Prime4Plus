import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// val 0-1; slid(v, done): live while dragging, done on release.
Item {
    id: sl
    property var r: null
    property string label: ""
    property real val: 0
    property string valText: ""
    signal slid(real v, bool done)
    width: 400; height: 56
    Text { width: 130; height: sl.height; verticalAlignment: Text.AlignVCenter; text: sl.label; font.family: sl.r ? sl.r.ccEoFont : ""; font.pixelSize: 18; color: sl.r ? sl.r.ccEoLabel : "#9db3c8" }
    Item {
        id: slTrk
        x: 150; width: sl.width - 150 - 100; height: sl.height
        Rectangle { y: 23; width: parent.width; height: 10; radius: 5; color: sl.r ? sl.r.ccEoBtn : "#334055"; border.width: 1; border.color: sl.r ? sl.r.ccEoLine : "#526688" }
        Rectangle { y: 23; width: Math.max(10, sl.val * parent.width); height: 10; radius: 5; color: sl.r ? sl.r.ccEoTeal : "#4d94ff" }
        Rectangle { x: Math.round(sl.val * slTrk.width) - 20; y: 8; width: 40; height: 40; radius: 20; color: "#ffffff"; border.width: 1; border.color: "#80000000" }
        MouseArea {
            anchors.fill: parent; anchors.leftMargin: -20; anchors.rightMargin: -20
            preventStealing: true
            function at(mx) { return Math.max(0, Math.min(1, (mx - 20) / slTrk.width)) }
            onPressed: function(mouse) { sl.slid(at(mouse.x), false) }
            onPositionChanged: function(mouse) { sl.slid(at(mouse.x), false) }
            onReleased: function(mouse) { sl.slid(at(mouse.x), true) }
            onCanceled: sl.slid(sl.val, true)
        }
    }
    Text { anchors.right: parent.right; width: 86; height: sl.height; verticalAlignment: Text.AlignVCenter; horizontalAlignment: Text.AlignRight; text: sl.valText; font.family: sl.r ? sl.r.ccEoFont : ""; font.pixelSize: 18; font.bold: true; color: sl.r ? sl.r.ccEoText : "#ffffff" }
}
