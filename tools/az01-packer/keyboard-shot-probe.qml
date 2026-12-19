import QtQuick 2.12
import QtQuick.VirtualKeyboard 2.4
import QtQuick.VirtualKeyboard.Settings 2.2

Item {
    id: probe
    anchors.fill: parent
    visible: true
    z: 100000
    property string locale: "@KEYBOARD_STATE@"
    Rectangle { anchors.fill: parent; color: "#11151d" }
    Text {
        x: 32; y: 24; color: "white"; font.pixelSize: 30
        text: "EngineX keyboard · " + probe.locale
    }
    TextInput {
        id: search
        x: 32; y: 76; width: parent.width - 64; height: 58
        color: "white"; font.pixelSize: 30
        text: probe.locale === "he_IL" ? "שלום" : (probe.locale === "ru_RU" ? "Поиск" : "Search")
        focus: true
        activeFocusOnPress: true
    }
    InputPanel {
        id: inputPanel
        anchors.left: parent.left; anchors.right: parent.right; anchors.bottom: parent.bottom
        visible: true
    }
    Component.onCompleted: {
        VirtualKeyboardSettings.activeLocales = ["en_US", "ru_RU", "he_IL"]
        VirtualKeyboardSettings.locale = probe.locale
        search.forceActiveFocus()
    }
    Timer {
        interval: 5000; running: true; repeat: false
        onTriggered: {
            probe.grabToImage(function(result) {
                result.saveToFile("/tmp/shot.png")
                console.log("KEYBOARD-PROBE PASS locale=" + probe.locale)
                Qt.quit()
            })
        }
    }
}
