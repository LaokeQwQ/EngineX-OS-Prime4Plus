import QtQuick 2.12
import EngineOS.UI.Style 1.0
import "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/Entries/Base" as Entry

// A row of bars to the right of the row text: the cues of a show (height = energy) or the
// beats of a phrase (lit up to the current beat). The current item takes the active colour.
Entry.PrefsEntry {
    id: entry
    property var heights: []      // 0..1 per bar; all 1 for an even row of beats
    property int current: -1      // index of the highlighted bar
    property int litUntil: -1     // bars up to this index use the active colour (phrase progress)
    property real stripWidth: Math.min(560, width * 0.6)

    Item {
        id: strip
        objectName: "NativeStrip"
        anchors {
            right: parent.right
            rightMargin: 24
            top: parent.top
            topMargin: 12
            bottom: parent.bottom
            bottomMargin: 12
        }
        width: entry.stripWidth
        readonly property real slot: width / Math.max(1, entry.heights.length)
        Repeater {
            model: entry.heights
            Rectangle {
                x: index * strip.slot
                width: Math.max(2, strip.slot - Math.min(6, strip.slot * 0.25))
                height: Math.max(4, strip.height * modelData)
                anchors.bottom: parent.bottom
                color: index === entry.current || index <= entry.litUntil ? Style.active01Color : Style.surface04Color
            }
        }
    }
}
