import QtQuick 2.12
import EngineOS.UI.Style 1.0

PrefsEntry {
    property alias value: valueText.text
    property alias textItem: valueText
    Text {
        id: valueText
        anchors { right: parent.right; rightMargin: 24; verticalCenter: parent.verticalCenter }
        width: parent.width / 2
        horizontalAlignment: Text.AlignRight
        elide: Text.ElideRight
        font: Style.fontH2
        color: Style.font01Color
    }
}
