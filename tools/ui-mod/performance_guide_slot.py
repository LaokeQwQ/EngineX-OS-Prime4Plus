"""PRIME 4+: reuse the local deck's fixed Cue slot; never move the pitch or LEAD controls."""


def performance_guide_slot(q: str, deck_expr: str) -> str:
    """Called before cue_capsule indents its QML. No extra item in bare or shadow rows."""
    cue = "visible: info !== null && root.scCueCountdown && !scTgBadge.holds"
    badge = "visible: holds && (showFull || showBrief)"
    if cue not in q or badge not in q:
        return q
    if not q.endswith("}\n") or q.count(cue) != 1 or q.count(badge) != 1:
        raise ValueError("unexpected local Cue slot")
    for visibility in (cue, badge):
        q = q.replace(visibility, visibility + " && !scGuideSlot.visible")
    # active depends only on space, settings and visibility, never on having a result.
    # The controller can sleep once the last relevant row is hidden or unloaded.
    return q[:-2] + """    Loader {
        id: scGuideSlot
        objectName: "EngineX_PerformanceGuide"
        anchors.fill: parent
        readonly property int deckNo: Number(@DECK@) || 0
        active: parent.visible && width >= 68 && typeof root !== "undefined" && root && !!root.scGuideEnabled &&
                (deckNo === root.scGuideA || deckNo === root.scGuideB)
        visible: active && !!item && item.hasHint
        sourceComponent: Item {
            Component.onCompleted: { root.scGuideViewers++ }
            Component.onDestruction: { if (typeof root !== "undefined" && root && root.scGuideViewers > 0) root.scGuideViewers-- }
            readonly property bool hasHint: hint.text !== ""
            readonly property var radar: root.scGuideRadar
            readonly property var voice: !radar ? null : scGuideSlot.deckNo === root.scGuideA ? radar.voiceA : radar.voiceB
            readonly property int bars: radar ? radar.bars : 0
            Text {
                id: hint
                width: parent.width
                height: parent.height - (parent.bars ? 4 : 0)
                text: root.scGuideText(scGuideSlot.deckNo)
                textFormat: Text.PlainText
                font.pixelSize: 14
                minimumPixelSize: 10
                fontSizeMode: Text.HorizontalFit
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
                elide: Text.ElideRight
                color: parent.radar && parent.radar.overlap ? "#ff9369" : Style.font01Color
            }
            // Keep cells across replies. Each is one future bar, red on both decks for a clash.
            Repeater {
                model: parent.bars
                delegate: Rectangle {
                    x: Math.floor(parent.width * index / Math.max(1, parent.bars))
                    y: parent.height - 3
                    width: Math.max(1, Math.floor(parent.width * (index + 1) / Math.max(1, parent.bars)) - x - 1)
                    height: 3
                    color: !parent.radar || !parent.voice ? "transparent" :
                           parent.radar.clash[index] >= 30 ? "#ff6849" : parent.voice[index] >= 30 ? "#56daca" : "#55616b"
                }
            }
        }
    }
}
""".replace("@DECK@", deck_expr)
