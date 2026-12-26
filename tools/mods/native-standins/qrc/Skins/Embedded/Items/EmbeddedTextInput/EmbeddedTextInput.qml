import QtQuick 2.12
import EngineOS.UI.Style 1.0

// Stand-in for Engine's text field (Engine's keyboard opens with the real one).
FocusScope {
    id: field
    property alias text: input.text
    property alias inputHasFocus: input.activeFocus
    property alias inputMethodHints: input.inputMethodHints
    property alias placeholderText: placeholder.text
    property alias placeholderColor: placeholder.color
    property alias backgroundColor: background.color
    property alias textColor: input.color
    property alias selectionColor: input.selectionColor
    property alias selectedTextColor: input.selectedTextColor
    property color cursorColor: textColor
    property var fieldFont: Style.fontH2
    signal accepted
    Rectangle { id: background; anchors.fill: parent; color: Style.surface03Color }
    TextInput {
        id: input
        objectName: "TextInput"
        anchors { fill: parent; leftMargin: 20; rightMargin: 10 }
        verticalAlignment: TextInput.AlignVCenter
        font: field.fieldFont
        onAccepted: field.accepted()
        Text { id: placeholder; anchors.verticalCenter: parent.verticalCenter; visible: !input.text; font: field.fieldFont }
    }
}
