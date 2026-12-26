import QtQuick 2.12
import Planck 1.0

// Open Decks Manager: the current set (light, countdown, progress, controls) on the left and the
// lineup on the right; on an upright screen (SYSTEM ONE) the set on top and the lineup below it.
// Created once in Engine's Overlay layer and then shown/hidden, over the deck view; the decks keep
// playing underneath. The state lives in Store.qml, not here.
Item {
    id: panel
    objectName: "OpenDecks_Panel"

    property var store: null
    property url engineInputUrl: "qrc:/Skins/Embedded/Items/EmbeddedTextInput/EmbeddedTextInput.qml"

    // Fill the layer we are attached to: Engine's Overlay layer, the screen as the DJ sees it. 1280x800, upright 800x1280 on
    // SYSTEM ONE, and with EngineX's UI Scale (75 to 110 %) larger or smaller than that: 727 is the narrowest.
    // z 5: above Control Center (ZValues.ControlCenter 3), below Engine's keyboard (6) and splash (8).
    x: 0
    y: 0
    z: 5
    width: parent ? parent.width : 1280
    readonly property real fullHeight: parent ? parent.height : 800
    property real keyboardTop: fullHeight
    height: Math.max(200, Math.min(fullHeight, keyboardTop))
    readonly property bool upright: width < fullHeight
    readonly property bool typing: keyboardTop < fullHeight

    // Engine's keyboard is a Loader in the same Overlay layer; its InputPanel fills the screen and the keys are
    // its `keyboard` child. Follow the keys' top edge. Qt.inputMethod.keyboardRectangle is in unrotated window
    // coordinates, which do not match Engine's rotated UI (every model but SYSTEM ONE).
    property var keyboardPanel: null
    function findKeyboard() {
        if (keyboardPanel || !parent) return
        for (var i = 0; i < parent.children.length; ++i) {
            var c = parent.children[i]
            if (c !== panel && c.item && c.item.keyboard !== undefined && c.item.active !== undefined) {
                keyboardPanel = c.item
                return
            }
        }
    }
    function updateKeyboardTop() {
        findKeyboard()
        if (!Qt.inputMethod.visible) { keyboardTop = fullHeight; return }
        if (keyboardPanel) {
            var keys = keyboardPanel.keyboard ? keyboardPanel.keyboard : keyboardPanel
            var top = keys.mapToItem(panel.parent, 0, 0).y
            keyboardTop = (top > 150 && top < fullHeight) ? Math.round(top) : fullHeight
        } else {
            keyboardTop = Math.round(fullHeight * 0.55) // unknown keyboard: keep the top half clear
        }
    }
    Connections {
        target: Qt.inputMethod
        function onVisibleChanged() { panel.updateKeyboardTop() }
    }
    // The InputPanel slides in (Behavior on y) after visibleChanged, so follow its y as well as the keys'.
    Connections {
        target: panel.keyboardPanel
        ignoreUnknownSignals: true
        function onYChanged() { panel.updateKeyboardTop() }
    }
    Connections {
        target: panel.keyboardPanel ? panel.keyboardPanel.keyboard : null
        ignoreUnknownSignals: true
        function onYChanged() { panel.updateKeyboardTop() }
        function onHeightChanged() { panel.updateKeyboardTop() }
    }

    // Engine's Control Center is a modal drawer: while it is down it swallows every touch outside itself, also
    // those on this panel drawn above it. Never be on screen together: close it when we open, and give way
    // whenever it opens.
    readonly property var controlCenter: PlanckGUI.views.controlCenter
    Connections {
        target: panel.controlCenter
        function onIsOpenChanged() { if (panel.visible && panel.controlCenter.isOpen) panel.hide() }
    }

    function show() {
        controlCenter.close()
        visible = true
    }
    function hide() {
        Qt.inputMethod.hide()
        panel.forceActiveFocus()
        visible = false
    }
    function addFromField() {
        if (store.addDj(nameField.text)) lineup.positionViewAtEnd()
        else if (store.cleanName(nameField.text) !== "") return // list full: keep the text
        else nameField.takeFocus()
        nameField.setText("")
    }

    readonly property color lightColor: store ? store.levelColor(store.level) : "#64748b"

    Rectangle {
        anchors.fill: parent
        color: "#0b1118"
        MouseArea { anchors.fill: parent } // nothing reaches the deck view below
    }

    // --- top bar ---
    Rectangle {
        id: topBar
        anchors { left: parent.left; right: parent.right; top: parent.top }
        height: 60
        color: "#111923"
        Text {
            id: titleText
            anchors { left: parent.left; leftMargin: 16; verticalCenter: parent.verticalCenter }
            text: "Open Decks Manager"
            color: "#ffffff"
            font.pixelSize: 24
            font.bold: true
        }
        Text {
            objectName: "OpenDecks_SaveState"
            anchors { left: titleText.right; leftMargin: 16; right: topButtons.left; rightMargin: 12; verticalCenter: parent.verticalCenter }
            elide: Text.ElideRight
            font.pixelSize: 15
            color: store && store.saveState === "offline" ? "#f59e0b" : "#8b98a9"
            text: !store ? "" : store.saveState === "saved" ? "Saved"
                : store.saveState === "saving" ? "Saving…"
                : store.saveState === "offline" ? "Not saved: helper offline (timer still runs)" : "Loading…"
        }
        Row {
            id: topButtons
            anchors { right: parent.right; rightMargin: 12; verticalCenter: parent.verticalCenter }
            spacing: 10
            Btn { objectName: "OpenDecks_Clear"; label: "Clear (hold)"; enabled: store && store.hasLineup; holdable: true; onHeld: store.clearLineup() }
            Btn { objectName: "OpenDecks_Close"; label: "Close"; accent: true; onTapped: panel.hide() }
        }
    }

    // --- now playing ---
    Rectangle {
        id: nowCard
        x: 16
        y: topBar.height + 16
        // 560 of 1280. Upright it takes the whole width and as much height as it needs; while a name is typed only its first
        // line, so that the field and the lineup stay above the keyboard.
        width: panel.upright ? panel.width - 32 : Math.min(560, Math.round(panel.width * 0.4375))
        height: !panel.upright ? panel.height - y - 16 : panel.typing ? 96 : nowColumn.height + 40
        radius: 12
        color: "#111923"
        border.color: store && store.active ? panel.lightColor : "#1e293b"
        border.width: 2
        clip: true

        Column {
            id: nowColumn
            anchors { left: parent.left; right: parent.right; top: parent.top; margins: 20 }
            spacing: 14

            Row {
                width: parent.width
                spacing: 16
                Rectangle {
                    objectName: "OpenDecks_BigLight"
                    width: 56; height: 56; radius: 28
                    color: panel.lightColor
                    opacity: store && store.level === "over" && store.blink ? 0.2 : 1
                }
                Column {
                    width: parent.width - 72
                    anchors.verticalCenter: parent.verticalCenter
                    Text {
                        text: !store ? "" : store.active ? (store.paused ? "PAUSED" : "ON NOW") : store.finished ? "DONE" : store.hasCurrent ? "UP NEXT" : "NOT STARTED"
                        color: "#8b98a9"
                        font.pixelSize: 15
                        font.bold: true
                    }
                    Text {
                        objectName: "OpenDecks_NowName"
                        width: parent.width
                        elide: Text.ElideRight
                        textFormat: Text.PlainText
                        color: "#ffffff"
                        font.pixelSize: 40
                        font.bold: true
                        text: !store ? "" : store.hasCurrent ? store.currentName : store.finished ? "Lineup finished" : store.hasLineup ? store.djs[0].name : panel.upright ? "Add DJs ↓" : "Add DJs →"
                    }
                }
            }

            Text {
                objectName: "OpenDecks_Countdown"
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                color: store && store.level === "over" ? "#ef4444" : "#ffffff"
                font.pixelSize: 128
                fontSizeMode: Text.HorizontalFit // "+123:45" on a narrow layer
                minimumPixelSize: 72
                font.bold: true
                text: !store ? "" : (store.active || store.hasCurrent) ? store.countdownText
                    : store.hasLineup ? store.fmt(store.djs[0].min * 60) : "--:--"
            }

            Rectangle {
                width: parent.width
                height: 18
                radius: 9
                color: "#1e293b"
                Rectangle {
                    objectName: "OpenDecks_Progress"
                    width: parent.width * (store ? store.progress : 0)
                    height: parent.height
                    radius: 9
                    color: panel.lightColor
                }
            }

            Text {
                width: parent.width
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
                color: "#b9c9df"
                font.pixelSize: 18
                text: {
                    if (!store || !store.hasLineup) return panel.upright ? "Add the lineup below, then press Start." : "Add the lineup on the right, then press Start."
                    var n = store.nextIndex
                    if (store.finished) return "Everyone has played."
                    if (n >= store.djs.length) return "Last DJ of the night."
                    return "Next: " + store.djs[n].name + "  (" + store.djs[n].min + " min)"
                }
            }

            Row {
                spacing: 12
                Btn {
                    objectName: "OpenDecks_StartPause"
                    width: 200
                    height: 64
                    accent: true
                    enabled: store && store.hasLineup
                    label: !store ? "" : !store.active ? "Start" : store.paused ? "Resume" : "Pause"
                    onTapped: store.toggle()
                }
                Btn {
                    objectName: "OpenDecks_Next"
                    width: 200
                    height: 64
                    enabled: store && store.hasLineup && !store.finished
                    label: store && store.hasCurrent && store.nextIndex >= store.djs.length ? "Finish" : "Next DJ"
                    onTapped: store.next()
                }
            }
            Row {
                spacing: 12
                Btn { objectName: "OpenDecks_Minus1"; label: "−1 min"; enabled: store && store.hasCurrent; onTapped: store.extend(-60) }
                Btn { objectName: "OpenDecks_Plus1"; label: "+1 min"; enabled: store && store.hasCurrent; onTapped: store.extend(60) }
                Btn { objectName: "OpenDecks_Plus5"; label: "+5 min"; enabled: store && store.hasCurrent; onTapped: store.extend(300) }
                Btn { objectName: "OpenDecks_Reset"; label: "Reset (hold)"; enabled: store && store.active; holdable: true; onHeld: store.stopTimer() }
            }
        }
    }

    // --- lineup ---
    Item {
        x: panel.upright ? 16 : nowCard.x + nowCard.width + 16
        y: panel.upright ? nowCard.y + nowCard.height + 16 : nowCard.y
        width: panel.width - x - 16
        height: panel.height - y - 16

        Row {
            id: addRow
            width: parent.width
            height: 52
            spacing: 10
            OdField {
                id: nameField
                objectName: "OpenDecks_NameField"
                width: parent.width - addBtn.width - parent.spacing
                height: parent.height
                engineInputUrl: panel.engineInputUrl
                placeholder: "DJ name"
                inputMethodHints: Qt.ImhNoPredictiveText
                onAccepted: panel.addFromField()
            }
            Btn { id: addBtn; objectName: "OpenDecks_Add"; label: "Add"; height: parent.height; accent: true; onTapped: panel.addFromField() }
        }

        Row {
            id: settingsRow
            anchors { top: addRow.bottom; topMargin: 12 }
            height: 48
            spacing: 10
            Text { text: "New set length"; color: "#8b98a9"; font.pixelSize: 17; anchors.verticalCenter: parent.verticalCenter }
            Btn { objectName: "OpenDecks_DefaultLess"; label: "−5"; width: 72; onTapped: store.setDefaultMin(store.defaultMin - 5) }
            Text {
                text: store ? store.defaultMin + "m" : ""
                color: "#ffffff"; font.pixelSize: 22; font.bold: true
                width: 60; horizontalAlignment: Text.AlignHCenter
                anchors.verticalCenter: parent.verticalCenter
            }
            Btn { objectName: "OpenDecks_DefaultMore"; label: "+5"; width: 72; onTapped: store.setDefaultMin(store.defaultMin + 5) }
        }

        Row {
            id: alertRow
            anchors { top: settingsRow.bottom; topMargin: 10 }
            height: 48
            spacing: 10
            Text { text: "Screen flash"; color: "#8b98a9"; font.pixelSize: 17; anchors.verticalCenter: parent.verticalCenter }
            Btn {
                objectName: "OpenDecks_FlashToggle"
                width: 72
                label: store && store.borderAlerts ? "On" : "Off"
                accent: store && store.borderAlerts
                onTapped: store.setBorderAlerts(!store.borderAlerts)
            }
            Item { width: 8; height: 1 }
            Text { text: "Warn at"; color: "#8b98a9"; font.pixelSize: 17; anchors.verticalCenter: parent.verticalCenter }
            Btn { objectName: "OpenDecks_WarnLess"; label: "−"; width: 60; onTapped: store.setWarnMin(store.warnMin - 1) }
            Text {
                objectName: "OpenDecks_WarnMin"
                text: store ? store.warnMin + "m" : ""
                color: "#ffffff"; font.pixelSize: 22; font.bold: true
                width: 56; horizontalAlignment: Text.AlignHCenter
                anchors.verticalCenter: parent.verticalCenter
            }
            Btn { objectName: "OpenDecks_WarnMore"; label: "+"; width: 60; onTapped: store.setWarnMin(store.warnMin + 1) }
            Btn { objectName: "OpenDecks_FlashTest"; label: "Test"; width: 80; onTapped: store.testBorder() }
        }

        ListView {
            id: lineup
            objectName: "OpenDecks_Lineup"
            anchors { left: parent.left; right: parent.right; top: alertRow.bottom; topMargin: 12; bottom: hint.top; bottomMargin: 8 }
            clip: true
            spacing: 6
            model: store ? store.djs : []
            delegate: Rectangle {
                id: row
                objectName: "OpenDecks_Row_" + index
                readonly property bool isCurrent: store.current === index
                width: lineup.width
                height: 60
                radius: 8
                color: isCurrent ? "#153243" : "#161e29"
                border.color: isCurrent ? panel.lightColor : "transparent"
                border.width: 2
                opacity: store.played(index) ? 0.45 : 1

                Text {
                    id: num
                    x: 12; width: 28
                    anchors.verticalCenter: parent.verticalCenter
                    text: index + 1
                    color: "#64748b"; font.pixelSize: 16
                }
                Text {
                    objectName: "OpenDecks_RowName"
                    anchors { left: num.right; right: controls.left; rightMargin: 8; verticalCenter: parent.verticalCenter }
                    elide: Text.ElideRight
                    textFormat: Text.PlainText
                    text: modelData.name
                    color: "#ffffff"; font.pixelSize: 20; font.bold: row.isCurrent
                    MouseArea {
                        anchors.fill: parent
                        onPressAndHold: store.select(index) // make this DJ the current slot (timer not started)
                    }
                }
                Row {
                    id: controls
                    anchors { right: parent.right; rightMargin: 8; verticalCenter: parent.verticalCenter }
                    spacing: 6
                    Btn { objectName: "OpenDecks_Shorter"; label: "−"; width: 54; onTapped: store.setMin(index, modelData.min - 5) }
                    Text {
                        objectName: "OpenDecks_RowMin"
                        width: 52; horizontalAlignment: Text.AlignHCenter
                        anchors.verticalCenter: parent.verticalCenter
                        text: modelData.min + "m"; color: "#ffffff"; font.pixelSize: 18
                    }
                    Btn { objectName: "OpenDecks_Longer"; label: "+"; width: 54; onTapped: store.setMin(index, modelData.min + 5) }
                    Item { width: 4; height: 1 }
                    Btn { objectName: "OpenDecks_Up"; width: 54; enabled: index > 0; onTapped: store.moveDj(index, -1); Chevron { anchors.centerIn: parent; up: true } }
                    Btn { objectName: "OpenDecks_Down"; width: 54; enabled: index < store.djs.length - 1; onTapped: store.moveDj(index, 1); Chevron { anchors.centerIn: parent; up: false } }
                    Btn { objectName: "OpenDecks_Delete"; label: "Del"; width: 56; danger: true; holdable: true; onHeld: store.removeDj(index) }
                }
            }
        }

        Text {
            id: hint
            anchors { left: parent.left; right: parent.right; bottom: parent.bottom }
            wrapMode: Text.Wrap
            color: "#64748b"
            font.pixelSize: 14
            text: "Hold a name to make that DJ current · hold Del to remove · screen flash: amber at the warning, red at 1 min, blinking when over"
        }
    }

    // Version, so a photo of the screen says which build is running.
    Text {
        objectName: "OpenDecks_Version"
        anchors { right: parent.right; bottom: parent.bottom; margins: 3 }
        text: "v1.1.0"
        color: "#475569"
        font.pixelSize: 11
    }

    component Btn: Rectangle {
        id: btn
        property string label: ""
        property bool accent: false
        property bool danger: false
        property bool holdable: false // acts on a hold instead of a tap
        signal tapped()
        signal held()
        width: Math.max(96, labelText.implicitWidth + 28)
        height: 44
        radius: 8
        opacity: enabled ? 1 : 0.35
        color: tap.pressed ? (danger ? "#7f1d1d" : "#007a94") : (accent ? "#00a6c7" : "#1e293b")
        border.color: danger ? "#ef4444" : accent ? "#00c3e3" : "#475569"
        Text {
            id: labelText
            anchors.centerIn: parent
            text: btn.label
            color: btn.accent ? "#0b1118" : "#ffffff"
            font.pixelSize: 17
            font.bold: true
        }
        MouseArea {
            id: tap
            anchors.fill: parent
            anchors.margins: -3 // half the gap to the next button
            enabled: btn.enabled
            preventStealing: true
            onClicked: btn.tapped()
            // An accepted hold cancels the click, so a slow press on a plain button must not accept it.
            onPressAndHold: function(mouse) {
                if (btn.holdable) btn.held()
                else mouse.accepted = false
            }
        }
    }

    // ^ or v drawn from two bars, so no font glyph is needed.
    component Chevron: Item {
        property bool up: true
        width: 18
        height: 12
        Rectangle { width: 12; height: 3; radius: 1.5; color: "#ffffff"; x: 0; y: 4.5; rotation: up ? -40 : 40 }
        Rectangle { width: 12; height: 3; radius: 1.5; color: "#ffffff"; x: 7; y: 4.5; rotation: up ? 40 : -40 }
    }
}
