import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.19.8: a bar of the colour sets' parts (tint: left to right; line: top to bottom), each with its
// name and share. Drag the border between two parts (those two change, always 100 %), or drag a part over its
// neighbour to swap their places (shares stay with the places).
Item {
    id: sb
    property var r: null
    property string kind: "tint"
    readonly property var st: r ? r.ccBarNow(kind) : { sh: [], ord: [] }
    readonly property int n: st.sh.length
    height: 92   // 0.21.16 (mockup): was 64; room for an icon group's icons above its name
    function cum(p) { var t = 0; for (var j = 0; j < p; j++) t += Number(st.sh[j]) || 0; return t }
    Repeater {
        model: sb.n
        delegate: Rectangle {
            objectName: (sb.kind === "tint" ? "ccLookSharePart" : "ccLookLinePart") + index
            readonly property int k: sb.st.ord[index]
            readonly property var rl: sb.r && k >= 0 ? sb.r.ccEdRules(k) : []
            readonly property bool blank: k < 0   // 0.19.9: a blank block (no colour)
            x: Math.round(sb.width * sb.cum(index) / 100)
            width: Math.round(sb.width * sb.cum(index + 1) / 100) - x
            height: sb.height
            radius: 10
            // 0.21.5: an icon group's part shows its first row tint colour
            readonly property string tc: { if (sb.kind !== "tint" || !sb.r || !sb.r.ccEdIsIcon(k)) return ""; for (var i = 0; i < rl.length; i++) if (rl[i].tint) return String(rl[i].tint); return "" }
            // 0.21.16: an icon group shows its icons in their colours (tint bar: the ones that tint), not a plain colour
            readonly property bool isIc: !blank && !!sb.r && sb.r.ccEdIsIcon(k)
            readonly property var ics: isIc ? rl.filter(function(x) { return !!x.icon && (sb.kind !== "tint" || !!x.tint) }) : []
            readonly property int icSz: width - 16 >= 32 ? 32 : 24
            readonly property int icN: Math.min(ics.length, width - 16 >= 32 ? Math.floor((width - 10) / 38) : (width >= 28 ? 1 : 0))
            color: blank ? "#1c232d" : isIc && sb.kind !== "tint" ? "#1a222d" : (tc !== "" ? tc : (rl.length && rl[0].color ? rl[0].color : ["#5a6b80", "#46566b", "#6c7c90"][k % 3]))
            readonly property bool held: !!sb.r && !!sb.r.ccBarDrag && sb.r.ccBarDrag.kind === sb.kind && sb.r.ccBarDrag.part === index
            opacity: held ? 1 : 0.85
            border.width: held ? 3 : 1
            border.color: held ? "#ffffff" : (sb.r ? sb.r.ccEoLine : "#526688")
            Column {
                anchors.centerIn: parent; width: parent.width - 16
                spacing: 2
                Rectangle {
                    visible: parent.parent.icN > 0
                    anchors.horizontalCenter: parent.horizontalCenter
                    width: icsRow.width + (sb.kind === "tint" ? 8 : 0); height: icsRow.height + 4; radius: 6
                    color: sb.kind === "tint" ? "#cc0b0f15" : "transparent"   // on a tint colour: the rows' dark backing
                    Row {
                        id: icsRow
                        anchors.centerIn: parent
                        spacing: 6
                        Repeater {
                            model: icsRow.parent.parent.parent.icN
                            delegate: CcRowIcon {
                                readonly property var rule: icsRow.parent.parent.parent.ics[index] || null
                                objectName: "ccBarIcon" + index
                                width: icsRow.parent.parent.parent.icSz; height: width
                                r: sb.r; icon: rule ? String(rule.icon) : ""; ink: rule ? String(rule.color) : "#ffffff"
                            }
                        }
                    }
                }
                Text { visible: parent.parent.width >= 50; width: parent.width; horizontalAlignment: Text.AlignHCenter; elide: Text.ElideRight; text: sb.r ? (blank ? "Empty" : sb.r.ccEdSetName(k)) : ""; font.family: sb.r ? sb.r.ccEoFont : ""; font.pixelSize: 18; font.bold: true; color: "#ffffff"; style: Text.Outline; styleColor: "#80000000" }
                Text { visible: parent.parent.width >= 50; width: parent.width; horizontalAlignment: Text.AlignHCenter; text: sb.r ? sb.r.ccPct(sb.st.sh[index]) + " %" : ""; font.family: sb.r ? sb.r.ccEoFont : ""; font.pixelSize: 17; color: "#ffffff"; style: Text.Outline; styleColor: "#80000000" }
            }
        }
    }
    Repeater {   // the borders: a white grip on each
        model: Math.max(0, sb.n - 1)
        delegate: Rectangle {
            x: Math.round(sb.width * sb.cum(index + 1) / 100) - 4
            y: -6; width: 8; height: sb.height + 12; radius: 4
            color: "#ffffff"; border.width: 1; border.color: "#80000000"
        }
    }
    MouseArea {
        anchors.fill: parent; anchors.topMargin: -10; anchors.bottomMargin: -10
        preventStealing: true
        property int grip: -1
        property int part: -1
        function frac(mx) { return Math.max(0, Math.min(1, mx / sb.width)) }
        onPressed: function(mouse) {   // the nearest border within reach of a finger, else the part under it
            grip = -1; part = -1
            var best = 40
            for (var g = 0; g < sb.n - 1; g++) {
                var d = Math.abs(mouse.x - sb.width * sb.cum(g + 1) / 100)
                if (d < best) { best = d; grip = g }
            }
            if (grip >= 0) { sb.r.ccBarBorder(sb.kind, grip, frac(mouse.x), false); return }
            for (var p = 0; p < sb.n; p++) if (mouse.x < sb.width * sb.cum(p + 1) / 100 || p === sb.n - 1) { part = p; break }
            if (part < 0) { mouse.accepted = false; return }
            sb.r.ccBarPart(sb.kind, part, frac(mouse.x), false)
        }
        onPositionChanged: function(mouse) {
            if (grip >= 0) sb.r.ccBarBorder(sb.kind, grip, frac(mouse.x), false)
            else if (part >= 0) sb.r.ccBarPart(sb.kind, part, frac(mouse.x), false)
        }
        onReleased: function(mouse) {
            if (grip >= 0) sb.r.ccBarBorder(sb.kind, grip, frac(mouse.x), true)
            else if (part >= 0) sb.r.ccBarPart(sb.kind, part, frac(mouse.x), true)
            grip = -1; part = -1
        }
        onCanceled: { if (grip >= 0 || part >= 0) sb.r.ccBarEnd(sb.kind); grip = -1; part = -1 }
    }
}
