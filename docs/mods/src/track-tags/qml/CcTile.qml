import QtQuick 2.12
import EngineOS.UI.Style 1.0

// The mod's tile in Engine's Control Center (0.42.0): a tap opens the Colours pop-up. EngineX gives it its place (256 x 104,
// with the background) and loads it only while the Control Center is open, so all it does is find the clock (TimeIndicator.qml),
// which does the rest. EngineX's rules for a tile: one file, no other files of the mod in it, imports only from Engine.
Item {
    id: tile
    objectName: "ccTile"
    property Item clock: null           // one of the mod's clocks, any copy: its ccL is the one that leads
    property bool failed: false
    readonly property var hexes: clock ? clock.ccL.ccTileHexes : ["ff3b30", "ffd60a", "22c55e", "4d94ff"]
    // Level by level from the top of the screen: the status bar is near it.
    function find() {
        var top = tile
        while (top.parent) top = top.parent
        var q = [top]
        for (var i = 0; i < q.length && i < 60000; i++) {
            try {
                if (typeof q[i].ccTileTap === "function") return q[i]
                var k = q[i].children
                for (var j = 0; j < k.length; j++) if (k[j]) q.push(k[j])
            } catch (e) {}
        }
        return null
    }
    function open() {
        if (!clock) clock = find()
        failed = !clock
        if (clock) clock.ccL.ccTileTap()
    }
    Component.onCompleted: clock = find()
    Rectangle {
        anchors.fill: parent
        radius: 16
        color: "#ffffff"
        opacity: tap.pressed ? 0.15 : 0
    }
    // As Engine's own buttons here: the picture above, the name under it.
    Grid {
        anchors.horizontalCenter: parent.horizontalCenter
        y: 16
        columns: 2; spacing: 5
        Repeater {
            model: tile.hexes
            delegate: Rectangle { width: 19; height: 19; radius: 4; color: "#" + modelData; border.width: 1; border.color: "#40ffffff" }
        }
    }
    Text {
        objectName: "ccTileText"
        anchors.horizontalCenter: parent.horizontalCenter
        y: 68
        width: parent.width - 16
        horizontalAlignment: Text.AlignHCenter
        elide: Text.ElideRight
        text: tile.failed ? "Restart the deck" : "Track Tags"
        font: Style.fontH3
        color: Style.font01Color
    }
    MouseArea { id: tap; anchors.fill: parent; onClicked: tile.open() }
}
