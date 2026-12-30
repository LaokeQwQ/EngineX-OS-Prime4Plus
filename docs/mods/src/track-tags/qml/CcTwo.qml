import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.25.0: two songs with an arrow between them; long names share the room.
Row {
    id: tw
    property var r: null
    property string a: ""
    property string b: ""
    property bool both: false
    readonly property real room: width - 26 - 20
    spacing: 10
    Text { id: twA; width: Math.min(implicitWidth, Math.max(tw.room / 2, tw.room - twT.implicitWidth)); elide: Text.ElideRight; textFormat: Text.PlainText; text: tw.a; font.family: tw.r ? tw.r.ccEoFont : ""; font.pixelSize: 20; font.bold: true; color: tw.r ? tw.r.ccEoText : "#ffffff" }
    CcGlyph { anchors.verticalCenter: parent.verticalCenter; width: 22; height: 22; kind: tw.both ? "both" : "arrow"; ink: tw.r ? tw.r.ccEoLabel : "#9db3c8" }
    Text { id: twT; width: Math.min(implicitWidth, tw.room - twA.width); elide: Text.ElideRight; textFormat: Text.PlainText; text: tw.b; font.family: tw.r ? tw.r.ccEoFont : ""; font.pixelSize: 20; font.bold: true; color: tw.r ? tw.r.ccEoText : "#ffffff" }
}
