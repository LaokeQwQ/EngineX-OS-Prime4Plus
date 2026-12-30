import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.22.0: a group's tag system and its usual symbol, on the Groups page.
Column {
    id: sp
    property var r: null
    property int k: 0
    readonly property string sys: r ? r.ccEdSys(k) : ""
    spacing: 10
    Text { text: sp.r ? "What does " + (sp.r.ccEdSetN > 1 ? sp.r.ccEdSetName(sp.k) : "this group") + " look at?" : ""; font.family: sp.r ? sp.r.ccEoFont : ""; font.pixelSize: 16; color: sp.r ? sp.r.ccEoLabel : "#ffffff" }
    Row {
        spacing: 10
        CcBtn { objectName: "ccSys" + sp.k + "_sym"; r: sp.r; label: "Symbols"; on: sp.sys === ""; onTapped: sp.r.ccSysPick(sp.k, "") }
        CcBtn { objectName: "ccSys" + sp.k + "_bracket"; r: sp.r; label: "Brackets"; on: sp.sys === "bracket"; onTapped: sp.r.ccSysPick(sp.k, "bracket") }
        CcBtn { objectName: "ccSys" + sp.k + "_genre"; r: sp.r; label: "Genre"; on: sp.sys === "genre"; onTapped: sp.r.ccSysPick(sp.k, "genre") }   // 0.29.0
        CcBtn { objectName: "ccSys" + sp.k + "_mytag"; r: sp.r; label: "rekordbox My Tags"; on: sp.sys === "mytag"; onTapped: sp.r.ccSysPick(sp.k, "mytag") }
        Rectangle {
            anchors.verticalCenter: parent.verticalCenter
            width: spBeta.implicitWidth + 14; height: 24; radius: 6; color: "#ff9500"
            Text { id: spBeta; anchors.centerIn: parent; text: "BETA"; font.family: sp.r ? sp.r.ccEoFont : ""; font.pixelSize: 13; font.bold: true; color: "#000000" }
        }
    }
    Text {
        width: sp.width; wrapMode: Text.Wrap
        text: sp.sys === "genre" ? "The genre your songs already have. The deck only reads it and never changes your songs." : sp.sys === "mytag" ? "Read-only: the deck shows the My Tags rekordbox wrote into the comments, but can't write them." : (sp.sys === "bracket" ? "Usual brackets" : "Usual symbol") + ", added to a word typed without one"
        font.family: sp.r ? sp.r.ccEoFont : ""; font.pixelSize: 16; color: sp.r ? sp.r.ccEoLabel : "#ffffff"
    }
    CcSymRow { visible: !(sp.r && sp.r.ccPlainSys(sp.sys)); r: sp.r; sys: sp.sys; cur: sp.r ? sp.r.ccEdSym(sp.k) : ""; name: "ccSym" + sp.k + "_"; onPicked: function(m) { sp.r.ccSysSym(sp.k, m) } }
}
