import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.24.0: a dashed outline ("nothing here yet").
Canvas {
    property color ink: "#9db3c8"
    property int rad: 10
    property real stroke: 1.5
    onInkChanged: requestPaint()
    onWidthChanged: requestPaint()
    onHeightChanged: requestPaint()
    onPaint: {
        var c = getContext("2d")
        c.reset(); c.strokeStyle = ink; c.lineWidth = stroke
        try { c.setLineDash([4, 3]) } catch (e) {}
        c.beginPath(); c.roundedRect(1, 1, width - 2, height - 2, rad, rad); c.stroke()
    }
}
