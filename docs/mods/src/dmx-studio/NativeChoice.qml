import QtQuick 2.12
import EngineOS.UI.Style 1.0
import "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/Entries/Base" as Entry

// One option of a longer list (shows, MIDI inputs) as a native row: tap to choose. Engine's
// own option buttons only fit a few short values, and pop-up lists do not open in the
// Control Center, so a list of rows is the native way to choose among many.
Entry.PrefsValueEntry {
    id: choice
    property bool selected: false
    property string detail: ""
    signal chosen()
    textColor: selected ? Style.active01Color : Style.font01Color
    value: selected ? (detail ? detail + "  ✓" : "✓") : detail
    textItem.color: selected ? Style.active01Color : Style.font02Color
    MouseArea {
        anchors.fill: parent
        enabled: choice.enabled
        onClicked: choice.chosen()
    }
}
