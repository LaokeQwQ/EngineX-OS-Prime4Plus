import QtQuick 2.12

// Open Decks screen alert: a soft coloured vignette fading in from the screen edges, above the deck
// view and the Open Decks panel. Touch-transparent (no input handlers), so the screen works normally
// under it. Drawn with four gradient strips (no shaders, no image files: the Mod loader only ships
// .qml); where two strips meet, the corners come out a little stronger, like a lens vignette.
// Store.qml creates it in the Overlay layer and calls flash(); the overtime blink is bound to the store.
Item {
    id: frame
    objectName: "OpenDecks_Border"

    property var store: null
    property color tint: "#ef4444"
    property real glow: 0
    // How far the colour reaches in from each edge.
    property real depth: Math.round(Math.min(width, height) * 0.22)
    readonly property bool flashing: pulse.running
    readonly property bool continuous: store !== null && store.borderAlerts && store.level === "over" && !store.paused

    anchors.fill: parent
    // z 7: above the panel (5) and Engine's keyboard (6), below Engine's boot/shutdown splash (8), so a set
    // restored in overtime after a reboot never blinks over the splash.
    z: 7
    enabled: false
    visible: glow > 0.01
    opacity: glow

    function flash(c, times) {
        if (continuous) return // the overtime blink already owns the frame
        pulse.stop()
        tint = c
        pulse.loops = Math.max(1, times)
        pulse.start()
    }
    function stopAll() {
        pulse.stop()
        blink.stop()
        glow = 0
    }
    onContinuousChanged: {
        if (continuous) {
            pulse.stop()
            tint = "#ef4444"
            blink.start()
        } else {
            blink.stop()
            if (!pulse.running) glow = 0
        }
    }
    Component.onCompleted: if (continuous) { tint = "#ef4444"; blink.start() }

    SequentialAnimation {
        id: pulse
        NumberAnimation { target: frame; property: "glow"; from: 0; to: 1; duration: 220; easing.type: Easing.OutQuad }
        PauseAnimation { duration: 200 }
        NumberAnimation { target: frame; property: "glow"; to: 0; duration: 380; easing.type: Easing.InOutQuad }
        PauseAnimation { duration: 120 }
        onStopped: if (!blink.running) frame.glow = 0
    }
    SequentialAnimation {
        id: blink
        loops: Animation.Infinite
        NumberAnimation { target: frame; property: "glow"; from: 0.2; to: 1; duration: 300; easing.type: Easing.OutQuad }
        PauseAnimation { duration: 200 }
        NumberAnimation { target: frame; property: "glow"; to: 0.2; duration: 400; easing.type: Easing.InOutQuad }
        PauseAnimation { duration: 100 }
    }

    function c(a) { return Qt.rgba(tint.r, tint.g, tint.b, a) }

    // Eased falloff: strong at the edge, mostly gone a third of the way in, nothing at `depth`.
    component Strip: Rectangle {
        property bool reversed: false
        property bool horizontal: false
        gradient: Gradient {
            orientation: horizontal ? Gradient.Horizontal : Gradient.Vertical
            GradientStop { position: reversed ? 1.0 : 0.0; color: frame.c(0.85) }
            GradientStop { position: reversed ? 0.85 : 0.15; color: frame.c(0.5) }
            GradientStop { position: reversed ? 0.6 : 0.4; color: frame.c(0.18) }
            GradientStop { position: reversed ? 0.3 : 0.7; color: frame.c(0.04) }
            GradientStop { position: reversed ? 0.0 : 1.0; color: frame.c(0) }
        }
    }

    Strip { anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top; height: frame.depth }
    Strip { anchors.left: parent.left; anchors.right: parent.right; anchors.bottom: parent.bottom; height: frame.depth; reversed: true }
    Strip { anchors.top: parent.top; anchors.bottom: parent.bottom; anchors.left: parent.left; width: frame.depth; horizontal: true }
    Strip { anchors.top: parent.top; anchors.bottom: parent.bottom; anchors.right: parent.right; width: frame.depth; horizontal: true; reversed: true }
}
