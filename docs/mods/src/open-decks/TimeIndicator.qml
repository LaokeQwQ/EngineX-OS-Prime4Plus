import QtQuick 2.12
import QtQuick.Window 2.12
import QtQuick.Controls 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0
import "../Buttons"
import "base"

// Engine's status-bar clock, plus the Open Decks indicator: a light, the DJ and the countdown, and a
// progress line. Tapping the indicator or the clock opens the manager. A long name gives way to the
// countdown, and where the bar has no room for the name there is only the light and the countdown.
Row {
    id: root
    objectName: "TimeIndicator"
    height: statusBar.height
    spacing: 10

    property alias dividerVisible: divider.visible
    property var store: null

    // Engine's Overlay layer: on all models but SYSTEM ONE the window is 800x1280 portrait and Engine rotates its
    // UI 90 degrees; Overlay.overlay is the screen as the DJ sees it (Engine's splash and keyboard live there
    // too). The window's content item is the unrotated portrait frame, so nothing may go there.
    readonly property var odWindow: root.Window.window
    onOdWindowChanged: ensureStore()
    function windowRoot() {
        if (!root.Window.window) return null
        return root.Overlay.overlay ? root.Overlay.overlay : root.Window.window.contentItem
    }
    function childNamed(r, name) {
        for (var i = 0; i < r.children.length; ++i)
            if (r.children[i].objectName === name) return r.children[i]
        return null
    }
    // Engine destroys and rebuilds the status bar whenever the view changes (library <-> decks), and anything
    // created from here would die with it. So ControlCenterBlend.qml, which stays, creates the store; the status
    // bar only finds it.
    function ensureStore() {
        if (store) return
        var r = windowRoot()
        if (r) store = childNamed(r, "OpenDecks_Store")
    }
    Timer {
        interval: 500
        repeat: true
        running: !root.store
        onTriggered: root.ensureStore()
    }
    function openPanel() {
        ensureStore()
        if (store) store.openPanel()
    }
    Component.onCompleted: ensureStore()

    // The bar is also the grab zone of Engine's Control Center drawer. It takes over any touch that slides a
    // little, whatever MouseArea.preventStealing says, so a sloppy tap would be lost. While a finger is down on
    // our two touch areas the grab zone is switched off; it comes back on release, cancel or destruction.
    readonly property var controlCenter: PlanckGUI.views.controlCenter
    property real heldMargin: 0
    function holdDrawer(on) {
        if (on && controlCenter.dragMargin > 0) {
            heldMargin = controlCenter.dragMargin
            controlCenter.dragMargin = 0
        } else if (!on && heldMargin > 0) {
            controlCenter.dragMargin = heldMargin
            heldMargin = 0
        }
    }
    Component.onDestruction: holdDrawer(false)

    // How much of the bar is free for the indicator. With the decks on the screen the left and the right half of the
    // bar are two items that grow towards each other, and nothing keeps them apart (a PRIME 4 with EQ badges and
    // SoundSwitch has little left between them). In the browser the name of the list gives way by itself.
    readonly property Item half: root.parent ? root.parent.parent : null
    readonly property Item bar: half ? half.parent : null
    readonly property real room: {
        if (!half || !bar) return 262
        let left = 0
        for (const c of bar.children)
            if (c !== half && c.item !== undefined && c.item && c.visible) left = Math.max(left, c.x + c.width)
        if (left === 0) return 262
        let beside = (divider.visible ? divider.width + spacing : 0) + clock.width + spacing
        for (const c of root.parent.children)
            if (c !== root && c.visible) beside += c.width
        return Math.min(262, bar.width - left - beside - 32)
    }

    DividerBar {
        id: divider
    }

    Item {
        id: od
        objectName: "OpenDecks_Indicator"
        visible: root.store !== null && root.room >= 14 // also without a lineup: it is the button that opens the manager
        height: root.height
        width: odRow.width

        Row {
            id: odRow
            anchors.verticalCenter: parent.verticalCenter
            spacing: 8
            Rectangle {
                id: odLight
                objectName: "OpenDecks_Light"
                anchors.verticalCenter: parent.verticalCenter
                width: 14
                height: 14
                radius: 7
                color: root.store ? root.store.levelColor(root.store.level) : "#64748b"
                opacity: root.store && root.store.level === "over" && root.store.blink ? 0.2 : 1
            }
            Row {
                anchors.verticalCenter: parent.verticalCenter
                spacing: 10
                readonly property real room: root.room - odLight.width - odRow.spacing
                // Decided here and not by the texts' own `visible`, which is false for as long as this row is not shown.
                readonly property bool showTime: root.store !== null && root.store.active && odTime.implicitWidth <= room
                readonly property real textRoom: room - (showTime ? odTime.implicitWidth + spacing : 0)
                readonly property bool showText: odText.text !== "" && textRoom >= Math.min(odText.implicitWidth, 56)
                visible: showText || showTime
                Text {
                    id: odText
                    objectName: "OpenDecks_Text"
                    width: Math.min(implicitWidth, Math.max(0, parent.textRoom))
                    visible: parent.showText
                    elide: Text.ElideRight
                    textFormat: Text.PlainText
                    color: odTime.color
                    font: Style.fontH4
                    text: !root.store ? "" : !root.store.hasLineup ? "Lineup" : root.store.active ? root.store.currentName : root.store.statusText
                }
                Text {
                    id: odTime
                    objectName: "OpenDecks_Time"
                    visible: parent.showTime
                    textFormat: Text.PlainText
                    color: root.store && root.store.level === "over" ? "#ef4444" : Style.font02Color
                    font: Style.fontH4
                    text: !root.store ? "" : root.store.countdownText + (root.store.paused ? "  (paused)" : "")
                }
            }
        }
        Rectangle {
            // 3 above the lower edge of the bar; upright our row is only 28 high in the middle of it.
            anchors { left: parent.left; right: parent.right }
            y: (root.height + statusBar.height) / 2 - 6
            height: 3
            radius: 1.5
            color: "#334155"
            visible: root.store !== null && root.store.active
            Rectangle {
                width: parent.width * (root.store ? root.store.progress : 0)
                height: parent.height
                radius: 1.5
                color: odLight.color
            }
        }
        // Full bar height, plus the gaps on both sides.
        MouseArea {
            objectName: "OpenDecks_IndicatorTap"
            x: -root.spacing
            y: (root.height - statusBar.height) / 2
            width: parent.width + 2 * root.spacing
            height: statusBar.height
            onPressedChanged: root.holdDrawer(pressed)
            onClicked: root.openPanel()
        }
    }

    TextIndicator {
        id: clock
        objectName: "Clock"

        anchors.verticalCenter: parent.verticalCenter

        TextMetrics {
            id: metrics
            font: clock.font
            text: clock.timeFormat
        }

        active: true
        color: Style.font02Color
        font: Style.fontH3
        horizontalAlignment: Text.AlignRight
        width: metrics.boundingRect.width + 10
        property string timeFormat: Planck.timeDateController.timeFormatString

        Timer {
            id: timer
            interval: 1000
            running: clock.visible
            repeat: true
            triggeredOnStart: true
            onTriggered: clock.text = new Date().toLocaleTimeString(Qt.locale(), clock.timeFormat)
        }

        MouseArea {
            objectName: "OpenDecks_ClockTap"
            // The clock item is only as tall as its digits (22 px): cover the whole bar.
            y: (root.height - statusBar.height) / 2 - clock.y
            width: parent.width
            height: statusBar.height
            onPressedChanged: root.holdDrawer(pressed)
            onClicked: root.openPanel()
        }
    }
}
