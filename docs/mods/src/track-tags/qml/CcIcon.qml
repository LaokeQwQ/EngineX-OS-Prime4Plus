import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.21.0: an icon of an icon group, drawn from the helper's outlines (24 x 24, stroke 2, round
// ends; the deck font has no emoji), or a number badge (n1..n5) or a letter badge (l:X).
// r: the clock (its ccIconDefs). Repaints when the icon, colour or size changes.
Item {
    id: ci
    property var r: null
    property string icon: ""
    property color ink: "#ffffff"
    readonly property bool num: /^n[1-5]$/.test(icon)
    readonly property bool letter: /^l:[A-Z0-9]$/.test(icon)
    readonly property var def: r && r.ccIconDefs && !num && !letter ? r.ccIconDefs[icon] || null : null
    // 0.21.6: an id this build doesn't know (a newer build's icon) stays in the rule and shows as "?"
    readonly property bool unknown: icon !== "" && !num && !letter && !!r && !!r.ccIconDefs && !def
    width: 24; height: 24
    Canvas {
        id: cic
        anchors.fill: parent
        renderStrategy: Canvas.Immediate
        onPaint: {
            var c = getContext("2d")
            if (ci.r) ci.r.ccIconDraw(c, ci.icon, ci.ink, width, height); else c.reset()
        }
    }
    Text {
        visible: ci.num || ci.letter || ci.unknown
        anchors.centerIn: parent
        text: ci.num ? ci.icon.charAt(1) : (ci.letter ? ci.icon.charAt(2) : (ci.unknown ? "?" : ""))
        font.family: ci.r ? ci.r.ccEoFont : ""; font.pixelSize: Math.round(ci.height * 0.55); font.bold: true; color: ci.ink
    }
    onIconChanged: cic.requestPaint()
    onInkChanged: cic.requestPaint()
    onDefChanged: cic.requestPaint()
    onWidthChanged: cic.requestPaint()
}
