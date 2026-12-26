import QtQuick 2.12
import QtQuick.Layouts 1.12
import EngineOS.UI.Style 1.0

// Stand-in (panel check only) for Engine's Settings row: label on the left, 64 px high.
FocusScope {
    id: entry
    readonly property bool narrow: false
    property alias text: label.text
    property alias textColor: label.color
    property QtObject icon: QtObject { property url source; property bool useOriginal }
    Layout.fillWidth: true
    Layout.preferredWidth: 540
    Layout.preferredHeight: 64
    Rectangle { anchors.fill: parent; color: Style.surface02Color }
    Text {
        id: label
        anchors { left: parent.left; leftMargin: 24; verticalCenter: parent.verticalCenter }
        width: parent.width / 2
        elide: Text.ElideRight
        font: Style.fontH2
        color: Style.font01Color
        opacity: entry.enabled ? 1 : 0.3
    }
}
