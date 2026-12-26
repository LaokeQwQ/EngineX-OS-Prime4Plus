import QtQuick 2.12
import EngineOS.UI.Style 1.0
import "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/Entries/Base" as Entry

// A read-only level (a channel fader) in the place and size of Engine's own slider rows.
Entry.PrefsEntry {
    id: entry
    property real level: -1        // 0..1, or below 0 when unknown
    property string valueText: ""

    Rectangle {
        id: track
        anchors {
            right: label.left
            rightMargin: 8
            verticalCenter: parent.verticalCenter
        }
        width: 250
        height: 6
        radius: 3
        color: Style.surface03Color
        visible: entry.level >= 0
        Rectangle {
            width: parent.width * Math.max(0, Math.min(1, entry.level))
            height: parent.height
            radius: 3
            color: Style.active01Color
        }
    }
    Text {
        id: label
        anchors {
            right: parent.right
            rightMargin: 24
            verticalCenter: parent.verticalCenter
        }
        width: 142
        horizontalAlignment: Text.AlignHCenter
        text: entry.valueText
        font: Style.fontH2
        color: entry.level >= 0 ? Style.font01Color : Style.font02Color
    }
}
