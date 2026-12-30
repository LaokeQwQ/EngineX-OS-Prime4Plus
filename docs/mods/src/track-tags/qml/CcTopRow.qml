import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.44.0: Look's choice for a song with several tags of one group: all their colours, or only the highest tag's.
// key: the setting (tintTop / lineTop).
Item {
    id: tr
    property var r: null
    property string name: ""
    property string key: ""
    property string what: ""
    readonly property bool one: r.ccEd !== null && r.ccEd[key] === true
    function pick(v) { if (v === one) return; var o = {}; o[key] = v; r.ccLookSend(o, v ? "Only the highest tag in the group's list shows in the " + what + "." : "All tags of a group share its part of the " + what + ".") }
    width: parent.width; height: 56
    Text {
        width: parent.width - trB.width - 16; height: parent.height; verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap
        text: "When a song has several tags of one group"; font.family: tr.r.ccEoFont; font.pixelSize: 17; color: tr.r.ccEoLabel
    }
    Row {
        id: trB
        anchors.right: parent.right; spacing: 10
        CcBtn { objectName: tr.name + "All"; r: tr.r; on: !tr.one; label: "Split between all tags"; onTapped: tr.pick(false) }
        CcBtn { objectName: tr.name + "One"; r: tr.r; on: tr.one; label: "Only the highest tag"; onTapped: tr.pick(true) }
    }
}
