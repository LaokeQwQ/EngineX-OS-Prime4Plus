import QtQuick 2.12
import QtQuick.Layouts 1.12
import EngineOS.UI.Style 1.0

ColumnLayout {
    id: section
    property string label
    property alias labelVisible: headline.visible
    Layout.fillWidth: true
    Layout.preferredWidth: 540
    spacing: 4
    Text {
        id: headline
        Layout.fillWidth: true
        Layout.preferredHeight: visible ? 40 : 0
        verticalAlignment: Text.AlignBottom
        text: section.label
        font.family: Style.fontH3.family
        font.pixelSize: Style.fontH3.pixelSize
        font.capitalization: Font.AllUppercase
        color: Style.font01Color
    }
}
