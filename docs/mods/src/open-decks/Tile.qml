import QtQuick
import QtQuick.Controls
import UIKit.Style

// Control Center tile: the current DJ and countdown; a tap opens the manager. EngineX loads it only while Control
// Center is open, so it holds nothing itself and looks the store up in Engine's Overlay layer.
Rectangle {
    id: tile
    objectName: "OpenDecks_Tile"
    property var store: null
    readonly property bool lit: store !== null && store.active
    function findStore() {
        const layers = [typeof root !== "undefined" && root ? root.Overlay.overlay : null, tile.Overlay.overlay]
        for (const l of layers)
            for (let i = 0; l && i < l.children.length; ++i)
                if (l.children[i].objectName === "OpenDecks_Store") { store = l.children[i]; return }
    }
    Component.onCompleted: findStore()

    radius: 16
    color: tap.pressed ? "#007a94" : lit ? "#153243" : "#222933"
    border { width: 2; color: lit ? "#00c3e3" : "#4b5563" }

    Column {
        anchors.centerIn: parent
        width: parent.width - 20
        spacing: 6
        Text {
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            text: "Open Decks"
            font: Style.fontH3
            color: "#ffffff"
        }
        Text {
            objectName: "OpenDecks_TileDetail"
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            elide: Text.ElideRight
            textFormat: Text.PlainText
            // The time first: a long name is cut at its end.
            text: !tile.store ? "Restart Engine to finish"
                : tile.store.active ? tile.store.countdownText + "  " + tile.store.currentName + (tile.store.paused ? "  (paused)" : "")
                : tile.store.hasLineup ? tile.store.statusText : "Lineup and set timer"
            font.family: Style.fontH3.family
            font.pixelSize: 15
            font.bold: true
            color: tile.lit ? "#7ef0ff" : "#9ca3af"
        }
    }
    MouseArea {
        id: tap
        anchors.fill: parent
        onClicked: {
            if (!tile.store) tile.findStore()
            if (tile.store) tile.store.openPanel()
        }
    }
}
