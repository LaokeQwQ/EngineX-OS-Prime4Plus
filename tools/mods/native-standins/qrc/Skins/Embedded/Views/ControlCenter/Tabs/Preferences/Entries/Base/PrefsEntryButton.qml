import QtQuick 2.12
import QtQuick.Controls 2.12
import EngineOS.UI.Style 1.0

Button {
    objectName: "EntryButton"
    implicitHeight: 48
    background: Rectangle { color: parent.down ? Style.surface04Color : Style.surface03Color }
    contentItem: Text { text: parent.text; font: Style.fontH2; color: Style.font01Color; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
}
