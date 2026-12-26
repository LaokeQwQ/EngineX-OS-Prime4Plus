import QtQuick
import QtQuick.Controls
import UIKit.Style
import Planck

Rectangle {
    id: background
    anchors.fill: parent
    z: ZValues.ControlCenter
    opacity: 0
    visible: opacity > 0
    color: Style.surface01Color

    PropertyAnimation {
        id: animation
        target: background
        properties: "opacity"
        from: 1
        to: 0
        easing.type: Easing.InQuint
    }

    Connections {
        target: PlanckGUI.views.controlCenter
        function onIsOpenChanged(isOpen) {
            if (isOpen) {
                animation.restart()
            }
        }
    }

    // Open Decks Manager: this file is otherwise Engine's own. It is loaded once and stays for as long as Engine's
    // screen does, so the store (lineup, timer, manager, screen flash) is created here. The status bar can't own it:
    // Engine rebuilds that on every change between library and decks, and what it created dies with it.
    property var openDecksStore: null
    readonly property var openDecksLayer: background.Overlay.overlay
    onOpenDecksLayerChanged: createOpenDecksStore()
    Component.onCompleted: createOpenDecksStore()
    Component.onDestruction: if (openDecksStore) openDecksStore.destroy()
    function createOpenDecksStore() {
        if (openDecksStore || !openDecksLayer) return
        const c = Qt.createComponent("file:///data/enginex/ui/mods-overlay/EngineXMods/open-decks/Store.qml")
        if (c.status === Component.Ready) openDecksStore = c.createObject(openDecksLayer)
        else console.warn("open-decks: " + c.errorString())
    }
}
