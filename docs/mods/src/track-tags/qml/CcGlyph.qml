import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.18.2: ✕ ▾ ▲ ▼ drawn as lines (the deck's font showed them as boxes). kind: x, down, up; 0.24.0: arrow, both, check.
Canvas {
    property string kind: "x"
    property color ink: "#ffffff"
    property real stroke: 3
    width: 22; height: 22
    onInkChanged: requestPaint()
    onKindChanged: requestPaint()
    onPaint: {
        var c = getContext("2d"), w = width, h = height, p = stroke
        c.reset(); c.strokeStyle = ink; c.lineWidth = stroke; c.lineCap = "round"; c.lineJoin = "round"
        c.beginPath()
        if (kind === "x") { c.moveTo(p, p); c.lineTo(w - p, h - p); c.moveTo(w - p, p); c.lineTo(p, h - p) }
        else if (kind === "down") { c.moveTo(p, h * 0.3); c.lineTo(w / 2, h * 0.72); c.lineTo(w - p, h * 0.3) }
        else if (kind === "check") { c.moveTo(p, h * 0.55); c.lineTo(w * 0.4, h * 0.8); c.lineTo(w - p, h * 0.2) }
        else if (kind === "arrow" || kind === "both") {
            var a = h * 0.28
            c.moveTo(p, h / 2); c.lineTo(w - p, h / 2)
            c.moveTo(w - p - a, h / 2 - a); c.lineTo(w - p, h / 2); c.lineTo(w - p - a, h / 2 + a)
            if (kind === "both") { c.moveTo(p + a, h / 2 - a); c.lineTo(p, h / 2); c.lineTo(p + a, h / 2 + a) }
        }
        else { c.moveTo(p, h * 0.7); c.lineTo(w / 2, h * 0.28); c.lineTo(w - p, h * 0.7) }
        c.stroke()
    }
}
