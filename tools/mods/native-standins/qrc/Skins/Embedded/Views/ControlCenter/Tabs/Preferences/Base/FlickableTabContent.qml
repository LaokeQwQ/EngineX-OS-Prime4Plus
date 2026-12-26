import QtQuick 2.12
import QtQuick.Controls 2.12
import QtQuick.Layouts 1.12

Flickable {
    id: flickable
    property alias content: columnLayout.children
    clip: true
    contentWidth: width
    contentHeight: columnLayout.height
    interactive: contentHeight > height
    ScrollIndicator.vertical: ScrollIndicator {}
    ColumnLayout {
        id: columnLayout
        anchors { left: parent.left; right: parent.right }
        spacing: 4
    }
}
