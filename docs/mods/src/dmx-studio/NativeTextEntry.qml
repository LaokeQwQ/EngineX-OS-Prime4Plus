import QtQuick 2.12
import EngineOS.UI.Style 1.0
import "qrc:/Skins/Embedded/Views/ControlCenter/Tabs/Preferences/Entries/Base" as Entry
import "qrc:/Skins/Embedded/Items/EmbeddedTextInput" as Input

// A settings row with Engine's own text field on the right; Engine's keyboard opens with it.
// A change is committed when the keyboard closes the field or the field loses focus.
Entry.PrefsEntry {
    id: entry
    property string value: ""
    property string placeholder: ""
    property int inputMethodHints: Qt.ImhNone
    property int fieldWidth: 286
    signal committed(string text)

    onValueChanged: if (!field.inputHasFocus) field.text = value
    Component.onCompleted: field.text = value

    Input.EmbeddedTextInput {
        id: field
        objectName: entry.objectName ? entry.objectName + "_Field" : "NativeTextField"
        anchors {
            right: parent.right
            rightMargin: 24
            verticalCenter: parent.verticalCenter
        }
        width: entry.fieldWidth
        height: 48
        enabled: entry.enabled
        opacity: enabled ? 1 : 0.3
        placeholderText: entry.placeholder
        inputMethodHints: entry.inputMethodHints
        backgroundColor: inputHasFocus ? Style.surface04Color : Style.surface03Color
        textColor: Style.font01Color
        placeholderColor: Style.font02Color
        selectionColor: Style.icon01Color
        selectedTextColor: Style.fontInverted02Color
        cursorColor: Style.icon02Color
        fieldFont: Style.fontH2
        onAccepted: entry.commit()
        onInputHasFocusChanged: if (!inputHasFocus) entry.commit()
    }

    function commit() {
        var text = field.text.trim()
        if (text !== value) committed(text)
    }
    function setText(text) { field.text = text }
    // The text in the field (the row's own `text` is its label).
    readonly property string fieldText: field.text
}
