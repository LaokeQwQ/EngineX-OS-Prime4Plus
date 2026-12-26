import QtQuick 2.12
import QtQuick.Controls 2.12
import EngineOS.UI.Style 1.0

// Stand-in: a row of option buttons, or − value + for longer lists (style 1).
PrefsEntry {
    id: entry
    property var values: []
    property var currentValue
    property int style: 0
    property int entryWidth: 136
    signal selected(int index)
    readonly property int currentIndex: Math.max(0, (values || []).indexOf(currentValue))
    Row {
        anchors { right: parent.right; rightMargin: 24; verticalCenter: parent.verticalCenter }
        visible: entry.style === 0
        Repeater {
            model: entry.style === 0 ? entry.values : []
            Text {
                width: entry.entryWidth
                text: modelData
                horizontalAlignment: Text.AlignHCenter
                font: Style.fontH2
                color: modelData === entry.currentValue ? Style.active01Color : Style.font01Color
                MouseArea { anchors.fill: parent; onClicked: entry.selected(index) }
            }
        }
    }
    Row {
        anchors { right: parent.right; rightMargin: 24; verticalCenter: parent.verticalCenter }
        visible: entry.style === 1
        spacing: 8
        Text { text: "−"; font: Style.fontH0; color: Style.font01Color; MouseArea { anchors.fill: parent; onClicked: if (entry.currentIndex > 0) entry.selected(entry.currentIndex - 1) } }
        Text { width: 90; horizontalAlignment: Text.AlignHCenter; text: entry.currentValue === undefined ? "" : String(entry.currentValue); font: Style.fontH2; color: Style.font01Color }
        Text { text: "+"; font: Style.fontH0; color: Style.font01Color; MouseArea { anchors.fill: parent; onClicked: if (entry.currentIndex < entry.values.length - 1) entry.selected(entry.currentIndex + 1) } }
    }
}
