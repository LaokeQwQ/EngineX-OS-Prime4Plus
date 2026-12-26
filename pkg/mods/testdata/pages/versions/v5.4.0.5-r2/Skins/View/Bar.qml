import QtQuick 2.0

Item {
    id: bar
    width: 100
    height: 40
    readonly property bool scSmall: root.scUIScale < 1

    Text {
        id: title
        text: root.scT(deck.title)
        color: "white"
    }

    Row {
        id: buttons
        spacing: 4
        visible: !bar.scSmall
    }
}
