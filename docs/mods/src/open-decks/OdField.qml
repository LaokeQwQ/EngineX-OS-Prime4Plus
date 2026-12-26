import QtQuick 2.12

// One text field. It uses Engine's own EmbeddedTextInput, which brings up Engine's
// keyboard, and falls back to a plain TextInput when that file is not there.
Item {
    id: field
    property string placeholder: ""
    property int inputMethodHints: Qt.ImhNone
    property url engineInputUrl: "qrc:/Skins/Embedded/Items/EmbeddedTextInput/EmbeddedTextInput.qml"
    property bool usingEngineInput: false
    readonly property string text: loader.item ? loader.item.text : ""
    readonly property bool inputHasFocus: loader.item ? !!loader.item.inputHasFocus : false
    signal accepted()

    function setText(t) { if (loader.item) loader.item.text = t }
    function takeFocus() {
        if (!loader.item) return
        loader.item.forceActiveFocus()
        Qt.inputMethod.show()
    }

    height: 48

    Text { id: fontRef; visible: false; font.pixelSize: 20 }

    Loader {
        id: loader
        anchors.fill: parent
        source: field.engineInputUrl
        onStatusChanged: if (status === Loader.Error) sourceComponent = plainInput
        onLoaded: {
            var it = item
            it.placeholderText = field.placeholder
            it.inputMethodHints = field.inputMethodHints
            if (sourceComponent === plainInput) return
            field.usingEngineInput = true
            // EmbeddedTextInput's styling properties.
            it.backgroundColor = Qt.binding(function() { return it.inputHasFocus ? "#2a3442" : "#1d2530" })
            it.textColor = "#f1f5f9"
            it.placeholderColor = "#7b8794"
            it.selectionColor = "#00a6c7"
            it.selectedTextColor = "#0b1118"
            it.cursorColor = "#7ef0ff"
            it.fieldFont = fontRef.font
        }
    }

    Connections {
        target: loader.item
        ignoreUnknownSignals: true
        function onAccepted() { field.accepted() }
    }

    Component {
        id: plainInput
        FocusScope {
            property alias text: input.text
            property alias placeholderText: placeholderLabel.text
            property alias inputMethodHints: input.inputMethodHints
            readonly property bool inputHasFocus: input.activeFocus
            signal accepted()
            Rectangle {
                anchors.fill: parent
                radius: 8
                color: input.activeFocus ? "#2a3442" : "#1d2530"
                border.color: input.activeFocus ? "#00c3e3" : "#334155"
            }
            TextInput {
                id: input
                focus: true
                anchors.fill: parent
                anchors.leftMargin: 12
                anchors.rightMargin: 12
                verticalAlignment: TextInput.AlignVCenter
                color: "#f1f5f9"
                font.pixelSize: 20
                clip: true
                selectByMouse: true
                onAccepted: parent.accepted()
                onActiveFocusChanged: if (activeFocus) Qt.inputMethod.show()
            }
            Text {
                id: placeholderLabel
                anchors.fill: input
                verticalAlignment: Text.AlignVCenter
                color: "#7b8794"
                font.pixelSize: 20
                elide: Text.ElideRight
                visible: input.text.length === 0 && !input.activeFocus
            }
        }
    }
}
