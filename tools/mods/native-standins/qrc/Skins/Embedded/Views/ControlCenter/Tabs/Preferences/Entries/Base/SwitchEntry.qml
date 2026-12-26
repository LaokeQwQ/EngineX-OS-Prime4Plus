import QtQuick 2.12
import QtQuick.Controls 2.12

PrefsEntry {
    property alias checked: control.checked
    property bool checkedExternally: false
    signal clicked
    Switch {
        id: control
        objectName: "Entry_Switch"
        anchors { right: parent.right; rightMargin: 36; verticalCenter: parent.verticalCenter }
        checked: parent.checkedExternally
        onToggled: parent.clicked()
        opacity: enabled ? 1 : 0.3
    }
}
