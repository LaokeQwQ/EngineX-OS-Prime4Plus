import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.46.0: what "N waiting" by the clock means, right under it. A tap anywhere closes it.
Item {
    id: wp
    objectName: "ccWaitPop"
    anchors.fill: parent
    z: 3000
    readonly property int n: root.ccWaiting
    MouseArea { x: -4000; y: -4000; width: wp.width + 8000; height: wp.height + 8000; onClicked: root.ccWaitClose() }
    Item {   // the screen as read: turned with the clock, centred on the host (as in CcPop)
        readonly property bool side: Math.abs(root.ccPopTurn % 180) === 90
        anchors.centerIn: parent
        width: side ? wp.height : wp.width
        height: side ? wp.width : wp.height
        rotation: root.ccPopTurn
        Rectangle {
            objectName: "ccWaitPanel"
            anchors { right: parent.right; rightMargin: 26 }
            y: 84; width: 540; height: wCol.height + 36; radius: 14
            gradient: Gradient {
                GradientStop { position: 0; color: root.ccEoPanelTop }
                GradientStop { position: 1; color: root.ccEoBack }
            }
            border.width: 1; border.color: "#ffb020"
            Column {
                id: wCol
                x: 22; y: 18; width: parent.width - 44; spacing: 8
                Text { objectName: "ccWaitTitle"; width: parent.width; text: wp.n + (wp.n === 1 ? " song waits for the stick" : " songs wait for the stick"); font.family: root.ccEoFont; font.pixelSize: 21; font.bold: true; color: "#ffd98a" }
                Text { width: parent.width; wrapMode: Text.Wrap; text: "What you changed is saved on the stick, and your track list shows it already. Engine itself, and its search, take it over when you take the stick out and put it back in. Do that when nothing plays from it."; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoText }
            }
        }
    }
}
