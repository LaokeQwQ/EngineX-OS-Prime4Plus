import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.24.0: song 1 or 2 of a new pair; dashed while it isn't chosen.
Rectangle {
    id: sl2
    property var r: null
    property int n: 1
    property var ref: null
    property string sub: ""
    property bool any: false      // there are songs to tap
    height: 84; radius: 10
    color: ref && r ? r.ccEoBack : "transparent"; border.width: ref ? 2 : 0; border.color: "#ffffff"
    CcDash { anchors.fill: parent; visible: !sl2.ref; ink: sl2.r ? sl2.r.ccEoLabel : "#9db3c8" }
    CcNum { x: 16; anchors.verticalCenter: parent.verticalCenter; r: sl2.r; n: sl2.n }
    Column {
        x: 62; anchors.verticalCenter: parent.verticalCenter; width: parent.width - 62 - 12
        Text { width: parent.width; wrapMode: Text.Wrap; maximumLineCount: sl2.sub !== "" ? 1 : 2; elide: Text.ElideRight; textFormat: Text.PlainText; text: sl2.ref ? String(sl2.ref.title) : (sl2.any ? "Tap " : "") + (sl2.any ? "the" : "The") + " song that " + (sl2.n === 1 ? "plays" : "comes next"); font.family: sl2.r ? sl2.r.ccEoFont : ""; font.pixelSize: 19; font.bold: true; color: sl2.r ? (sl2.ref ? sl2.r.ccEoText : sl2.r.ccEoLabel) : "#ffffff" }
        Text { visible: sl2.sub !== "" && !!sl2.ref; width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: sl2.sub; font.family: sl2.r ? sl2.r.ccEoFont : ""; font.pixelSize: 15; color: sl2.r ? sl2.r.ccEoLabel : "#9db3c8" }
    }
}
