import QtQuick 2.12
import QtQuick.Layouts 1.12
import EngineOS.UI.Style 1.0

// Help text under a settings row, as Engine's own Settings place it (left aligned with the row text).
Text {
    property bool warning: false
    Layout.fillWidth: true
    Layout.preferredHeight: visible ? implicitHeight : 0
    visible: text.length > 0
    leftPadding: 24
    rightPadding: 24
    topPadding: 2
    bottomPadding: 6
    wrapMode: Text.WordWrap
    textFormat: Text.PlainText   // Maestro's own error text can be in it
    color: warning ? Style.systemOrange01Color : Style.font02Color
    font.family: Style.fontH2.family
    font.pixelSize: 16
}
