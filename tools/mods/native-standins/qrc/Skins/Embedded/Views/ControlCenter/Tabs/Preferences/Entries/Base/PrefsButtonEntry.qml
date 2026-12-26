import QtQuick 2.12

PrefsEntry {
    property alias buttonText: button.text
    signal clicked
    signal pressAndHold
    PrefsEntryButton {
        id: button
        anchors { right: parent.right; rightMargin: 24; verticalCenter: parent.verticalCenter }
        implicitWidth: 136
        opacity: enabled ? 1 : 0.3
        onClicked: parent.clicked()
        onPressAndHold: parent.pressAndHold()
    }
}
