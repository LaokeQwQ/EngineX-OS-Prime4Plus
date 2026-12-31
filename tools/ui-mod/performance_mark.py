"""PRIME 4+: show session memory on the artwork without changing row layout."""

# Keep the marker inside the existing artwork slot, *after* its placeholder so
# rows without a cover work too. The containing item already follows edit mode,
# dragging and permission changes. No polling, click targets or new list cells.
_MARKER = """    Rectangle {
        objectName: "scGigDot"
        readonly property int scGigKind: {
            if (!parent || !parent.visible || parent.width < 14 || parent.height < 14) return 0
            if (typeof root === "undefined" || !root || !root.scGigMemory || typeof root.scGigMark !== "function") return 0
            const data = typeof row !== "undefined" && row && row.modelData
            return data && data.song && data.artist ? root.scGigMark(data.song, data.artist) : 0
        }
        visible: scGigKind >= 1 && scGigKind <= 3
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.margins: 3
        width: 8
        height: 8
        radius: scGigKind === 2 ? 1 : 4
        color: scGigKind === 1 ? "#72eacb" : scGigKind === 2 ? "#ffbf69" : "#55151c25"
        border.width: 1
        border.color: scGigKind === 3 ? "#d3baff" : "#151c25"
    }
"""


def apply(out):
    """Extend an EngineX edit, not the vendor selector or any cover bindings."""
    path = "Skins/Embedded/Views/BrowseView/Components/Components/AlbumArt.qml"
    changes = out[path]
    for i, (old, new) in enumerate(changes):
        if 'objectName: "albumArt_placeholder"' in new:
            changes[i] = old, new + _MARKER
            return
    raise ValueError(f"{path}: no row artwork placeholder to attach the gig mark to")
