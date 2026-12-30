import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.21.7: a row's icon: drawn once per icon and colour by the clock (ccIconSrc) and shown as a picture every row
// shares (was a Canvas per icon on every row, drawn again for each row scrolled in). A Canvas of its own (CcIcon)
// only when that picture can't be made.
Item {
    id: ri
    property var r: null
    property string icon: ""
    property string ink: "#ffffff"
    readonly property string src: r && icon !== "" ? r.ccIconSrc(icon, ink) : ""
    readonly property bool pic: src.indexOf("data:") === 0
    readonly property bool num: /^n[1-5]$/.test(icon)
    readonly property bool letter: /^l:[A-Z0-9]$/.test(icon)
    readonly property bool unknown: icon !== "" && !num && !letter && !!r && !!r.ccIconDefs && !r.ccIconDefs[icon]
    width: 24; height: 24
    Image { anchors.fill: parent; visible: ri.pic; source: ri.pic ? ri.src : ""; smooth: true; mipmap: true }
    Text {
        visible: ri.src !== "" && (ri.num || ri.letter || ri.unknown)
        anchors.centerIn: parent
        text: ri.num ? ri.icon.charAt(1) : (ri.letter ? ri.icon.charAt(2) : (ri.unknown ? "?" : ""))
        font.family: ri.r ? ri.r.ccEoFont : ""; font.pixelSize: Math.round(ri.height * 0.55); font.bold: true; color: ri.ink
    }
    Loader {
        anchors.fill: parent
        active: ri.src === "" && ri.icon !== ""
        sourceComponent: Component { CcIcon { r: ri.r; icon: ri.icon; ink: ri.ink } }
    }
}
