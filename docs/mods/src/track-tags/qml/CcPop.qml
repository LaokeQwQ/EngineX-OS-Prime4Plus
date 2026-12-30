import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

Item {
    id: pop
    objectName: "ccColoursPop"
    property alias pairs: pairsPage
    anchors.fill: parent
    z: 3000
    // 0.18.0: while Engine's own text dialog is up, the pop-up steps aside so it never covers it.
    visible: root.ccTypeMode !== "dialog"
    // 0.14.4: the dark backdrop (and its tap-to-close area) reaches far past the host on every
    // side, so it covers the whole screen even where the host item is smaller than the screen.
    Rectangle {
        objectName: "ccColoursBackdrop"
        x: -4000; y: -4000
        width: pop.width + 8000; height: pop.height + 8000
        color: "#b0030812"
        opacity: root.ccLkDragging ? 0 : 1   // 0.19.2: out of the way while a Look slider moves
        MouseArea { anchors.fill: parent; onClicked: root.ccTypeMode !== "" ? root.ccTypeEnd() : root.ccColoursClose() }
    }
    // The screen as read: turned the way the clock is drawn, centred on the host.
    Item {
        id: scr
        objectName: "ccPopScreen"
        readonly property bool side: Math.abs(root.ccPopTurn % 180) === 90
        anchors.centerIn: parent
        width: side ? pop.height : pop.width
        height: side ? pop.width : pop.height
        rotation: root.ccPopTurn
        readonly property bool typing: root.ccTypeMode === "field"
        readonly property int kbdH: Math.round(height * 0.44)
    // 0.19.2: while the pop-up steps aside for a Look slider, a small label at the top shows the value.
    Rectangle {
        objectName: "ccLkReadout"
        z: 10
        visible: root.ccLkDragging && root.ccLkReadout !== ""
        x: Math.round((scr.width - width) / 2); y: 14
        width: lkRo.implicitWidth + 40; height: 48; radius: 24
        color: "#e0101822"; border.width: 1; border.color: root.ccEoEdge
        Text { id: lkRo; anchors.centerIn: parent; text: root.ccLkReadout; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoText }
    }
    Rectangle {
        id: ppanel
        objectName: "ccColoursPanel"
        readonly property real roomW: scr.width
        readonly property real roomH: scr.height
        // the most the panel may be tall: the screen, or (typing) the room above the keyboard
        readonly property real maxH: scr.typing ? roomH - scr.kbdH - 28 : roomH - 40
        // 0.19.0 (layout B): the sections in a menu on the left, always there.
        readonly property bool menuOn: !scr.typing
        // 0.47.0 (the height kept changing with every page): with the menu one size on every page, the largest a
        // full page needs (Look's stripes with six groups).
        readonly property real fixedH: Math.min(maxH, 840)
        readonly property real bodyMaxH: (menuOn ? fixedH : maxH) - 44 - (gone.visible ? gone.height + 14 : 0)
        x: Math.round((scr.width - width) / 2)
        y: scr.typing ? 14 : Math.round((scr.height - height) / 2)
        width: Math.min(roomW - 40, 1120)
        height: menuOn ? fixedH : Math.min(maxH, body.height + 44)
        radius: 16
        gradient: Gradient {
            GradientStop { position: 0; color: root.ccEoPanelTop }
            GradientStop { position: 1; color: root.ccEoBack }
        }
        border.width: 1; border.color: root.ccEoEdge
        clip: true
        // 0.19.2: while a Look slider is dragged the pop-up steps aside (still holding the
        // finger) so the track list shows the change; it comes back on release.
        opacity: root.ccLkDragging ? 0 : 1
        MouseArea { anchors.fill: parent }   // taps between the buttons don't close it
        // ---- the menu: View, Edit, Sets, Look, More; whose colours (Editing ▾) at its foot ----
        Item {
            id: pmenu
            objectName: "ccPopMenu"
            visible: ppanel.menuOn
            x: 20; y: 20; width: 180; height: ppanel.height - 40
            Rectangle { anchors.right: parent.right; width: 1; height: parent.height; color: root.ccEoLine }
            Column {
                width: 164
                spacing: 6
                Repeater {
                    model: [{ n: "Show", k: 0 }, { n: "Pairs", k: 7 }, { n: "Tags", k: 1 }, { n: "Groups", k: 2 }, { n: "Look", k: 3 }, { n: "More", k: 4 }]
                    delegate: Rectangle {
                        objectName: "ccPopTab" + ({ Show: "View", Tags: "Edit" }[modelData.n] || modelData.n)
                        readonly property bool on: root.ccPopTab === modelData.k
                        width: 164; height: 62; radius: 10
                        color: on ? root.ccEoOn : "transparent"
                        border.width: on ? 2 : 0; border.color: root.ccEoTeal
                        Text {
                            x: 18; anchors.verticalCenter: parent.verticalCenter
                            text: modelData.n
                            font.family: root.ccEoFont; font.pixelSize: 21; font.bold: parent.on
                            color: parent.on ? root.ccEoOnInk : root.ccEoLabel
                        }
                        MouseArea { anchors.fill: parent; onClicked: root.ccPopTabSet(modelData.k) }
                    }
                }
            }
            Column {
                anchors.bottom: parent.bottom
                width: 164
                spacing: 8
                visible: root.ccPopTab >= 1 && root.ccPopTab <= 3 && root.ccEd !== null
                Text { text: "Editing"; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                Rectangle {
                    objectName: "ccEdTargetBtn"
                    width: 164; height: 56; radius: 10
                    color: root.ccEdPickOn ? root.ccEoOn : root.ccEoBtn
                    border.width: root.ccEdPickOn ? 2 : 1; border.color: root.ccEdPickOn ? root.ccEoTeal : root.ccEoLine
                    Text {
                        x: 14; anchors.verticalCenter: parent.verticalCenter; width: parent.width - 14 - 38; elide: Text.ElideRight
                        text: root.ccEdShort(root.ccEd ? root.ccEd.target : "")
                        font.family: root.ccEoFont; font.pixelSize: 18; font.bold: true; color: root.ccEoText
                    }
                    CcGlyph { anchors.right: parent.right; anchors.rightMargin: 14; anchors.verticalCenter: parent.verticalCenter; width: 16; height: 16; kind: root.ccEdPickOn ? "up" : "down"; ink: root.ccEoText }
                    MouseArea { anchors.fill: parent; onClicked: root.ccEdPickOpen(!root.ccEdPickOn) }
                }
                Text {
                    width: 164; wrapMode: Text.Wrap
                    text: !root.ccEd ? "" : (root.ccEd.target === "" ? "Saved on this deck" : "Saved to " + root.ccEd.target)
                    font.family: root.ccEoFont; font.pixelSize: 15; color: root.ccEoLabel
                }
            }
        }
        Column {
            id: body
            x: ppanel.menuOn ? 20 + 180 + 20 : 24; y: 20; width: ppanel.width - x - 24
            spacing: 14
            // ---- the page's title and ✕ ----
            Item {
                objectName: "ccPopHeader"
                visible: !scr.typing
                width: parent.width; height: 56
                Text {
                    anchors.verticalCenter: parent.verticalCenter; width: parent.width - 70 - (popUndo.visible ? 120 : 0); elide: Text.ElideRight
                    text: root.ccPopTab === 7 ? pairsPage.title : root.ccPageTitle
                    font.family: root.ccEoFont; font.pixelSize: 24; font.bold: true; color: root.ccEoText
                    CcGlyph { visible: root.ccPopTab === 7 && pairsPage.tick; x: parent.contentWidth + 12; anchors.verticalCenter: parent.verticalCenter; width: 24; height: 24; kind: "check"; ink: root.ccEoText }
                }
                // 0.21.16: one Undo for Edit, Groups, Look and More, always in the same place (was on Edit only,
                // while the other pages' messages promised it too)
                Rectangle {
                    id: popUndo
                    objectName: "ccEdUndo"
                    readonly property bool pairs: root.ccPopTab === 7 && pairsPage.undoOn
                    readonly property bool can: pairs || (root.ccEdCanUndo && !root.ccEdBusy && !root.ccSysRunning)
                    visible: pairs || root.ccPopTab >= 1 && root.ccPopTab <= 4 && (!root.ccEdPicking || (root.ccEdNew && !root.ccEdPickOn)) && !root.ccEdCopying && root.ccEdRule === -1 && !root.ccConvOpen
                    anchors.right: parent.right; anchors.rightMargin: 66
                    width: 110; height: 56; radius: 10
                    color: root.ccEoBtn; border.width: 1; border.color: root.ccEoLine
                    opacity: can ? 1 : 0.35
                    Text { anchors.centerIn: parent; text: "Undo"; font.family: root.ccEoFont; font.pixelSize: 19; font.bold: true; color: root.ccEoText }
                    MouseArea { anchors.fill: parent; enabled: popUndo.can; onClicked: popUndo.pairs ? pairsPage.undo() : root.ccEdUndoLast() }
                }
                Item {
                    objectName: "ccPopClose"
                    anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter
                    width: 56; height: 56
                    CcGlyph { anchors.centerIn: parent; width: 24; height: 24; ink: root.ccEoLabel }
                    MouseArea { anchors.fill: parent; onClicked: root.ccColoursClose() }
                }
            }
            CcWarn {   // 0.41.0
                id: gone
                objectName: "ccHelperGone"
                visible: root.ccHelperGone && !scr.typing
                width: parent.width
                r: root
                text: "Helper not running. Your colours and settings are safe, but nothing can be saved right now. The deck keeps trying by itself."
            }
            CcPairs {   // 0.24.0
                id: pairsPage
                objectName: "ccPairs"
                visible: active && !scr.typing
                width: parent.width
                r: root; active: root.ccPopTab === 7 && !root.ccTypeAlone; maxH: ppanel.bodyMaxH - 56 - 14
            }
            // ---- View: which sets show, brightness ----
            // 0.20.0: up to 6 groups make the page taller than the panel: it scrolls then (drags on bars and sliders stay theirs).
            Flickable {
                id: fl1
                visible: !scr.typing && root.ccPopTab === 0
                width: parent.width + 18
                height: Math.min(pcol.height, ppanel.bodyMaxH - 56 - 14)
                contentWidth: width - 18; contentHeight: pcol.height
                clip: true; interactive: contentHeight > height + 1
                flickableDirection: Flickable.VerticalFlick; boundsBehavior: Flickable.StopAtBounds
                Column {
                    id: pcol
                    objectName: "ccViewPage"
                    width: parent.width
                    spacing: 14
                    // 0.15.0: whose colours these are (a stick's colours file, or the deck's own).
                    Text {
                        objectName: "ccColoursSource"
                        text: root.ccConfig.source ? "From the stick " + root.ccConfig.source : "The deck's own settings"
                        font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel
                    }
                    // 0.16.0: other sticks with a colours file colour their own tracks.
                    Text {
                        objectName: "ccColoursOthers"
                        readonly property var others: { var o = [], l = root.ccLooksIn; if (l) for (var k in l) if (k !== "" && k !== root.ccStr(root.ccConfig.source)) o.push(root.ccLookName(k)); return o.sort() }
                        visible: others.length > 0
                        width: parent.width; wrapMode: Text.Wrap
                        text: others.join(", ") + (others.length === 1 ? "'s tracks use its own settings" : ": their tracks use their own settings")
                        font.family: root.ccEoFont; font.pixelSize: 15; color: root.ccEoLabel
                    }
                    // 0.48.0: sticks in other decks whose settings didn't come.
                    Text {
                        objectName: "ccNetMiss"
                        readonly property var names: root.ccNetMiss ? Object.keys(root.ccNetMiss).sort() : []
                        visible: names.length > 0
                        width: parent.width; wrapMode: Text.Wrap
                        text: names.map(function(n) { return "Songs on " + n + " in the other deck use this deck's settings: " + root.ccNetMiss[n] + "." }).join("\n")
                        font.family: root.ccEoFont; font.pixelSize: 15; color: root.ccEoLabel
                    }
                    // Which groups the rows show (2+ groups); 0.20.0: per group also in the row tint / row line.
                    Text {
                        visible: root.ccSetN > 1
                        width: parent.width; wrapMode: Text.Wrap
                        text: "Tap a group to show or hide it in your track list. Tint is the coloured background of a row, Stripe the line at its left and on the decks."
                        font.family: root.ccEoFont; font.pixelSize: 15; color: root.ccEoLabel
                    }
                    Column {
                        objectName: "ccSetSwitches"
                        visible: root.ccSetN > 1
                        width: parent.width
                        spacing: 8
                        Repeater {
                            model: root.ccSetN > 1 ? root.ccSetN : 0
                            delegate: Item {
                                readonly property int k: index
                                readonly property bool on: ((root.ccViewMask >> index) & 1) === 1
                                width: pcol.width; height: 56
                                Rectangle {
                                    objectName: "ccSetSwitch" + parent.k
                                    width: parent.width - 2 * (120 + 10); height: 56; radius: 10
                                    color: parent.on ? root.ccEoOn : root.ccEoBtn
                                    border.width: parent.on ? 2 : 1; border.color: parent.on ? root.ccEoTeal : root.ccEoLine
                                    Text {
                                        x: 14; anchors.verticalCenter: parent.verticalCenter
                                        text: parent.parent.on ? "✓" : ""
                                        font.pixelSize: 22; font.bold: true; color: root.ccEoTeal
                                    }
                                    Text {
                                        x: 42; anchors.verticalCenter: parent.verticalCenter; width: parent.width - 42 - 12; elide: Text.ElideRight
                                        text: root.ccSetNames[parent.parent.k] || ""
                                        font.family: root.ccEoFont; font.pixelSize: 20; font.bold: parent.parent.on
                                        color: parent.parent.on ? root.ccEoOnInk : root.ccEoText
                                    }
                                    MouseArea { anchors.fill: parent; onClicked: root.ccViewTap("view", parent.parent.k) }
                                }
                                CcBtn {
                                    objectName: "ccSetTint" + parent.k
                                    x: parent.width - 2 * 120 - 10; width: 120; r: root
                                    // 0.21.0: an icon group; 0.21.5: it tints once one of its icons has a row tint colour
                                    readonly property bool icons: ((root.ccMainLook.iconMask >> parent.k) & 1) === 1 && ((root.ccMainLook.iconTintMask >> parent.k) & 1) === 0
                                    label: icons ? "Icons" : "Tint"
                                    on: !icons && ((root.ccTintMask >> parent.k) & 1) === 1; off: !parent.on || icons || !root.ccRowTintOn   // 0.23.1: the whole tint is off
                                    onTapped: root.ccViewTap("tint", parent.k)
                                }
                                CcBtn {
                                    objectName: "ccSetLine" + parent.k
                                    x: parent.width - 120; width: 120; r: root; label: "Stripe"
                                    on: ((root.ccLineMask >> parent.k) & 1) === 1; off: !parent.on || (!root.ccRowLineOn && !root.ccDeckStripeOn)   // 0.23.1: both stripes are off
                                    onTapped: root.ccViewTap("line", parent.k)
                                }
                            }
                        }
                    }
                    // 0.23.1: why Tint / Line above are greyed out
                    Text {
                        objectName: "ccViewOffNote"
                        readonly property bool noLine: !root.ccRowLineOn && !root.ccDeckStripeOn
                        visible: text !== ""
                        width: parent.width; wrapMode: Text.Wrap
                        text: !root.ccRowTintOn && noLine ? "The row tint and both stripes are switched off. Switch them on again on Look." :
                              !root.ccRowTintOn ? "Row tint is switched off for the whole track list. Switch it on again on Look." :
                              noLine ? "Both stripes are switched off. Switch them on again on Look." : ""
                        font.family: root.ccEoFont; font.pixelSize: 16; color: "#ffb08a"
                    }
                    Text { visible: root.ccSetN === 1; width: parent.width; wrapMode: Text.Wrap; text: "You have one group of tags, so there is nothing to switch here yet. With two or more groups, for example energy and mood, you choose here which ones show."; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                    // Brightness for the room (0.15.0): kept on the deck, for every stick.
                    Text { text: "How bright the colours are, for a dark club or a sunny terrace"; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                    Row {
                        objectName: "ccBrightRow"
                        spacing: 8
                        Repeater {
                            model: [0.5, 0.75, 1, 1.25, 1.5]
                            delegate: Rectangle {
                                objectName: "ccBright" + Math.round(modelData * 100)
                                readonly property bool cur: Math.abs(root.ccBright - modelData) < 0.01
                                width: 84; height: 56; radius: 10
                                color: cur ? root.ccEoOn : root.ccEoBtn
                                border.width: cur ? 2 : 1; border.color: cur ? root.ccEoTeal : root.ccEoLine
                                Text {
                                    anchors.centerIn: parent
                                    text: Math.round(modelData * 100) + "%"
                                    font.family: root.ccEoFont; font.pixelSize: 18; font.bold: parent.cur
                                    color: parent.cur ? root.ccEoOnInk : root.ccEoText
                                }
                                MouseArea { anchors.fill: parent; onClicked: root.ccBrightSet(modelData) }
                            }
                        }
                    }
                }
                CcScroll { parent: fl1; anchors.fill: parent; r: root; of: fl1 }
            }
            // ---- Edit: whose colours ("Editing:" list) ----
            Column {
                objectName: "ccEdPickPage"
                visible: !scr.typing && root.ccPopTab >= 1 && root.ccPopTab <= 3 && root.ccEdPicking && root.ccEd !== null
                width: parent.width
                spacing: 10
                CcBtn { objectName: "ccEdPickBack"; visible: root.ccEdPickOn; r: root; label: "‹ Back"; onTapped: root.ccEdPickOpen(false) }
                Column {   // 0.26.1
                    objectName: "ccEdNewPage"
                    visible: root.ccEdNew && !root.ccEdPickOn
                    width: parent.width
                    spacing: 10
                    readonly property string d: root.ccEd ? root.ccEd.target : ""
                    Text { width: parent.width; wrapMode: Text.Wrap; text: "What should " + parent.d + " start with? It is saved on the stick."; font.family: root.ccEoFont; font.pixelSize: 18; color: root.ccEoLabel }
                    CcPick { objectName: "ccEdNewCopy"; width: parent.width; r: root; label: "Copy this deck's settings"; sub: "All groups, tags, colours and Look settings of this deck, to change for " + parent.d + "."; onTapped: if (!root.ccEdBusy) root.ccEdNewCopy() }
                    CcPick { objectName: "ccEdNewFresh"; width: parent.width; r: root; label: "Start fresh"; sub: "One group, with a colour for each of the tags used most on " + parent.d + ", or the eight starting tags when it has none."; onTapped: if (!root.ccEdBusy) root.ccEdNewFresh() }
                    CcPick { objectName: "ccEdNewDeck"; width: parent.width; r: root; label: "Keep using this deck's settings"; sub: "Nothing is saved on " + parent.d + ". You edit this deck's settings."; onTapped: if (!root.ccEdBusy) root.ccEdPick("") }
                }
                Repeater {
                    model: root.ccEd && root.ccEdPickOn ? root.ccEd.targets : []
                    delegate: Rectangle {
                        objectName: "ccEdTarget_" + (modelData.drive === "" ? "deck" : modelData.drive)
                        readonly property bool on: root.ccEd && root.ccEd.target === modelData.drive
                        width: parent.width; height: tCol.height + 24; radius: 12
                        color: on ? root.ccEoOn : root.ccEoBtn
                        border.width: on ? 2 : 1; border.color: on ? root.ccEoTeal : root.ccEoLine
                        opacity: modelData.ok ? 1 : 0.6
                        Column {
                            id: tCol
                            x: 16; y: 12; width: parent.width - 32
                            spacing: 4
                            Text { text: root.ccEdShort(modelData.drive) + (modelData.drive !== "" && root.ccEd.active === modelData.drive ? "  ·  shown now" : ""); font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoText }
                            Text {
                                width: parent.width; wrapMode: Text.Wrap
                                visible: text !== ""
                                text: !modelData.ok ? (modelData.why || "") : modelData.bad ? modelData.bad : (modelData.drive === "" ? "Kept on the deck; the SD card and sticks without their own settings use them" : (modelData.has ? "Own settings on the stick" : "No settings of its own yet: uses this deck's. Tap to give it its own."))
                                font.family: root.ccEoFont; font.pixelSize: 15; color: modelData.ok && !modelData.bad ? root.ccEoLabel : "#ffb08a"
                            }
                        }
                        MouseArea { anchors.fill: parent; onClicked: root.ccEdPick(modelData.drive) }
                    }
                }
                // 0.19.0: the stick buttons the phone editor had, for the stick being edited.
                Column {
                    objectName: "ccEdStickBtns"
                    visible: root.ccEdPickOn && root.ccEd !== null && root.ccEd.target !== "" && root.ccEd.has === true
                    width: parent.width
                    spacing: 10
                    enabled: root.ccEd !== null && root.ccEd.ok !== false && !root.ccEdBusy
                    opacity: root.ccEd !== null && root.ccEd.ok === false ? 0.35 : 1
                    Item { width: 1; height: 4 }
                    Text { text: root.ccEdTargetName(root.ccEd ? root.ccEd.target : ""); font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                    Flow {
                        width: parent.width
                        spacing: 10
                        CcBtn { objectName: "ccEdToDeck"; r: root; label: "Use " + (root.ccEd ? root.ccEd.target : "") + "'s settings on this deck"; onTapped: root.ccEdStickOp("todeck") }
                        CcBtn { objectName: "ccEdStopUsing"; r: root; label: "Stop using " + (root.ccEd ? root.ccEd.target : "") + "'s own settings"; onTapped: root.ccEdStickOp("stopUsing") }
                        CcBtn { objectName: "ccEdSaveDefault"; r: root; label: "Save what the deck shows as " + (root.ccEd ? root.ccEd.target : "") + "'s default"; onTapped: root.ccEdStickOp("saveDefault") }
                    }
                }
                Text {
                    visible: root.ccEdMsg !== ""
                    width: parent.width; wrapMode: Text.Wrap
                    text: root.ccEdMsg
                    font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEdMsgBad ? "#ffb08a" : root.ccEoLabel
                }
            }
            // ---- Edit: the chosen set's colour words (E2) ----
            Column {
                id: edPage
                objectName: "ccEdPage"
                visible: !scr.typing && root.ccPopTab === 1 && !root.ccEdPicking && !root.ccEdCopying && root.ccEdRule === -1 && !root.ccAskUp
                width: parent.width
                spacing: 12
                Text {
                    objectName: "ccEdLoading"
                    visible: root.ccEd === null
                    text: root.ccEdMsg !== "" ? root.ccEdMsg : "Loading…"
                    width: parent.width; wrapMode: Text.Wrap
                    font.family: root.ccEoFont; font.pixelSize: 18; color: root.ccEdMsgBad ? "#ffb08a" : root.ccEoLabel
                }
                // Read-only or rekordbox stick: greyed out, with the reason.
                Text {
                    objectName: "ccEdWhy"
                    visible: root.ccEd !== null && root.ccEd.ok === false
                    text: root.ccEd && root.ccEd.why ? root.ccEd.why : ""
                    width: parent.width; wrapMode: Text.Wrap
                    font.family: root.ccEoFont; font.pixelSize: 17; color: "#ffb08a"
                }
                Column {
                    visible: root.ccEd !== null
                    width: parent.width
                    spacing: 12
                    enabled: root.ccEd !== null && root.ccEd.ok !== false && !root.ccEdBusy
                    opacity: root.ccEd !== null && root.ccEd.ok === false ? 0.35 : 1
                    // Sets, + Set, Strength
                    Flow {   // 0.20.0: up to 6 groups wrap onto a second line
                        id: edSetsFlow
                        objectName: "ccEdSets"
                        width: parent.width
                        spacing: 10
                        visible: root.ccEdSetN > 1
                        Repeater {
                            model: root.ccEdSetN > 1 ? root.ccEdSetN : 0
                            delegate: Rectangle {
                                objectName: "ccEdSet" + index
                                readonly property bool on: root.ccEdSet === index
                                width: Math.min(170, esText.implicitWidth + 44); height: 56; radius: 10
                                color: on ? root.ccEoOn : root.ccEoBtn
                                border.width: on ? 2 : 1; border.color: on ? root.ccEoTeal : root.ccEoLine
                                Text { id: esText; anchors.centerIn: parent; width: Math.min(implicitWidth, 130); elide: Text.ElideRight; text: root.ccEdSetName(index); font.family: root.ccEoFont; font.pixelSize: 19; font.bold: true; color: root.ccEoText }
                                MouseArea { anchors.fill: parent; onClicked: root.ccEdSet = index }
                            }
                        }
                    }
                    Rectangle {
                        id: how
                        objectName: "ccHow"; visible: root.ccHow
                        width: parent.width; height: 112; radius: 12
                        color: "#14263f"; border.width: 1; border.color: root.ccEoTeal
                        Text { x: 18; y: 12; text: "Now give a song a tag"; font.family: root.ccEoFont; font.pixelSize: 19; font.bold: true; color: root.ccEoText }
                        CcBtn { objectName: "ccHowDone"; anchors.right: parent.right; anchors.rightMargin: 14; anchors.verticalCenter: parent.verticalCenter; r: root; label: "Got it"; onTapped: root.ccHowDone() }
                        Row {
                            x: 18; y: 48; spacing: 26
                            Repeater {
                                model: ["Tap and hold a song\nin the track list", "Tap Tags, next to\nthe close button", "Tap a tag,\nthen Save"]
                                delegate: Row { spacing: 10
                                    CcNum { anchors.verticalCenter: parent.verticalCenter; r: root; n: index + 1 }
                                    Text { text: modelData; font.family: root.ccEoFont; font.pixelSize: 18; color: root.ccEoText } }
                            }
                        }
                    }
                    // The set's colour words: swatch, word, tracks, ▲ ▼ ✕
                    Rectangle { width: parent.width; height: 1; color: root.ccEoLine }
                    Flickable {
                        id: edFlick
                        objectName: "ccEdRulesFlick"
                        width: parent.width + 18
                        height: Math.max(68, Math.min(edRules.height, ppanel.bodyMaxH - 56 - 14 - (root.ccEdSetN > 1 ? edSetsFlow.height + 12 : 0) - 1 - 12 - 12 - 56 - 12 - (root.ccEdMsg !== "" ? 44 : 0) - (root.ccHow ? 124 : 0)))
                        contentHeight: edRules.height
                        clip: true
                        boundsBehavior: Flickable.StopAtBounds
                        Column {
                            id: edRules
                            width: edFlick.width - 18
                            Text {
                                visible: root.ccEdRules(root.ccEdSet).length === 0
                                height: 68; verticalAlignment: Text.AlignVCenter
                                text: root.ccEdSys(root.ccEdSet) === "genre" ? (root.ccEdTagPicks.length > 0 ? "Tap a genre to give it " + (root.ccEdIsIcon(root.ccEdSet) ? "an icon." : "a colour.") : "No genre found in the songs " + root.ccEdWhere() + ".")
                                    : root.ccEdIsIcon(root.ccEdSet) ? "No icons in this group yet. Add one." : "No tags in this group yet. Add one."
                                font.family: root.ccEoFont; font.pixelSize: 18; color: root.ccEoLabel
                            }
                            Repeater {
                                model: root.ccEdRules(root.ccEdSet)
                                delegate: Item {
                                    objectName: "ccEdRule" + index
                                    readonly property int i: index
                                    width: edRules.width; height: 68
                                    Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: root.ccEoLine }
                                    Rectangle {
                                        x: 0; anchors.verticalCenter: parent.verticalCenter
                                        width: 56; height: 52; radius: 10
                                        readonly property bool isIcon: root.ccEdIsIcon(root.ccEdSet)
                                        color: isIcon ? "#1a222d" : String(modelData.color || "#000000")
                                        border.width: 1; border.color: "#73ffffff"
                                        // 0.21.0: an icon group's rule shows its icon in its colour ("?" until it has one)
                                        CcIcon { anchors.centerIn: parent; width: 34; height: 34; visible: parent.isIcon && !!modelData.icon; r: root; icon: String(modelData.icon || ""); ink: String(modelData.color || "#ffffff") }
                                        Text { anchors.centerIn: parent; visible: parent.isIcon && !modelData.icon; text: "?"; font.pixelSize: 24; font.bold: true; color: root.ccEoLabel }
                                        // 0.21.5: its row tint colour as a strip at the bottom
                                        Rectangle { visible: parent.isIcon && !!modelData.tint; anchors.bottom: parent.bottom; anchors.horizontalCenter: parent.horizontalCenter; anchors.bottomMargin: 3; width: parent.width - 10; height: 7; radius: 3; color: String(modelData.tint || "#000000") }
                                        MouseArea { anchors.fill: parent; onClicked: root.ccEdOpenRule(parent.parent.i) }
                                    }
                                    Text {
                                        x: 70; width: parent.width - 70 - 90 - 3 * 66 - 12; height: parent.height
                                        verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight
                                        text: root.ccEdWordsText(modelData)
                                        font.family: root.ccEoFont; font.pixelSize: 22; font.bold: true; color: root.ccEoText
                                        MouseArea { anchors.fill: parent; onClicked: root.ccEdOpenRule(parent.parent.i) }
                                    }
                                    Text {
                                        x: parent.width - 3 * 66 - 90 - 6; width: 90; height: parent.height
                                        verticalAlignment: Text.AlignVCenter; horizontalAlignment: Text.AlignRight
                                        text: root.ccEdCount(root.ccEdSet, parent.i)
                                        font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel
                                    }
                                    Row {
                                        anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter
                                        spacing: 10
                                        Repeater {
                                            model: ["up", "down", "x"]
                                            delegate: Rectangle {
                                                objectName: "ccEdRuleBtn" + index
                                                readonly property bool off: (index === 0 && parent.parent.i === 0) || (index === 1 && parent.parent.i === root.ccEdRules(root.ccEdSet).length - 1)
                                                width: 56; height: 52; radius: 10
                                                color: root.ccEoBtn; border.width: 1; border.color: root.ccEoLine
                                                opacity: off ? 0.35 : 1
                                                CcGlyph { anchors.centerIn: parent; width: 20; height: 20; kind: modelData; ink: index === 2 ? "#ff9f8f" : root.ccEoText }
                                                MouseArea {
                                                    anchors.fill: parent; enabled: !parent.off
                                                    onClicked: { var ri = parent.parent.parent.i; if (index === 2) root.ccDelOpen("tag", root.ccEdSet, ri); else root.ccEdMove(ri, index === 0 ? -1 : 1) }
                                                }
                                            }
                                        }
                                    }
                                }
                            }
                            // 0.29.0: a genre group: the other genres of these songs, most used first; a tap gives one a colour
                            Repeater {
                                model: root.ccEdSys(root.ccEdSet) === "genre" ? root.ccEdTagPicks.slice(0, 40) : []
                                delegate: Item {
                                    objectName: "ccEdGenre_" + modelData.word
                                    width: edRules.width; height: 68
                                    Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: root.ccEoLine }
                                    CcDash { x: 0; anchors.verticalCenter: parent.verticalCenter; width: 56; height: 52; ink: root.ccEoLabel }
                                    Text {
                                        x: 70; width: parent.width - 70 - 280; height: parent.height
                                        verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight; textFormat: Text.PlainText
                                        text: modelData.word; font.family: root.ccEoFont; font.pixelSize: 22; font.bold: true; color: root.ccEoText
                                    }
                                    Text {
                                        anchors.right: parent.right; height: parent.height; verticalAlignment: Text.AlignVCenter
                                        text: modelData.n + (modelData.n === 1 ? " track" : " tracks") + (root.ccEdIsIcon(root.ccEdSet) ? "  ·  no icon yet" : "  ·  no colour yet")
                                        font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel
                                    }
                                    MouseArea {
                                        anchors.fill: parent; enabled: root.ccEdRules(root.ccEdSet).length < 40
                                        onClicked: { var w = String(modelData.word); root.ccEdOpenRule(-2); root.ccEdSetWord(w) }
                                    }
                                }
                            }
                        }
                        CcScroll { parent: edFlick; anchors.fill: parent; r: root; of: edFlick }
                    }
                    // + Add colour, Copy these colours to…, Undo
                    Item {
                        width: parent.width; height: 56
                        Row {
                            spacing: 10
                            Rectangle {
                                objectName: "ccEdAdd"
                                width: 160; height: 56; radius: 10
                                color: root.ccEoBtn; border.width: 1; border.color: root.ccEoLine
                                opacity: root.ccEdRules(root.ccEdSet).length >= 40 ? 0.35 : 1
                                Text { anchors.centerIn: parent; text: root.ccEdIsIcon(root.ccEdSet) ? "+ Add icon" : "+ Add " + (root.ccEdSys(root.ccEdSet) === "genre" ? "genre" : "tag"); font.family: root.ccEoFont; font.pixelSize: 19; font.bold: true; color: root.ccEoText }
                                MouseArea { anchors.fill: parent; enabled: root.ccEdRules(root.ccEdSet).length < 40; onClicked: root.ccEdOpenRule(-2) }
                            }
                            // 0.19.0: this deck's or stick's colours (and Look) to another one.
                            CcBtn { objectName: "ccEdCopy"; r: root; label: "Copy these settings to…"; onTapped: root.ccEdCopyOpen() }
                        }
                    }
                    // Only where a stick's rekordbox export colours tracks with these colours (G2).
                    CcBtn {
                        objectName: "ccEdRbReset"
                        visible: root.ccEd !== null && root.ccEd.rbHere === true
                        r: root; label: "Reset to rekordbox colours"
                        onTapped: root.ccEdSend({ op: "rbReset", set: root.ccEdSet }, "Back to rekordbox's eight colours (Undo brings yours back).")
                    }
                }
                Text {
                    objectName: "ccEdMsg"
                    visible: root.ccEd !== null && root.ccEdMsg !== ""
                    width: parent.width; wrapMode: Text.Wrap
                    text: root.ccEdMsg
                    font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEdMsgBad ? "#ffb08a" : root.ccEoLabel
                }
            }
            // ---- Edit: one colour (E3): word, 12 presets, Hue / Saturation / Lightness, preview ----
            // 0.22.0: scrolls when it doesn't fit (a group's symbols, icon and tags in use all take a row).
            Flickable {
                id: ruleFlick
                visible: !scr.typing && root.ccPopTab === 1 && !root.ccEdPicking && root.ccEdRule !== -1 && root.ccEdDraft !== null && !root.ccEdIconPick
                width: parent.width + 18
                height: Math.min(rulePage.height, ppanel.bodyMaxH - 56 - 14 - 56 - 14)
                contentWidth: width - 18; contentHeight: rulePage.height
                clip: true; interactive: contentHeight > height + 1
                flickableDirection: Flickable.VerticalFlick; boundsBehavior: Flickable.StopAtBounds
                Column {
                    id: rulePage
                    objectName: "ccEdRulePage"
                    width: parent.width
                    spacing: 12
                    enabled: !root.ccEdBusy || root.ccEdDragging
                    Row {
                        width: parent.width
                        spacing: 12
                        Rectangle {
                            objectName: "ccEdBack"
                            width: Math.max(110, backText.implicitWidth + 36); height: 56; radius: 10
                            color: root.ccEoBtn; border.width: 1; border.color: root.ccEoLine
                            Text { id: backText; anchors.centerIn: parent; text: "‹ " + (root.ccEdSetN > 1 ? root.ccEdSetName(root.ccEdSet) : "Back"); font.family: root.ccEoFont; font.pixelSize: 19; font.bold: true; color: root.ccEoText }
                            MouseArea { anchors.fill: parent; onClicked: root.ccEdCloseRule() }
                        }
                        Text { anchors.verticalCenter: parent.verticalCenter; text: root.ccEdSys(root.ccEdSet) === "genre" ? "Genre" : "Tag"; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                        Rectangle {
                            objectName: "ccEdWord"
                            width: parent.width - backText.parent.width - 68 - 110 - 36; height: 56; radius: 10
                            color: root.ccEoBack; border.width: 1; border.color: root.ccEoTeal
                            Text {
                                x: 16; width: parent.width - 32; height: parent.height; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight
                                text: root.ccEdDraft && root.ccEdDraft.words.length ? root.ccEdWordsText(root.ccEdDraft) : root.ccEdSys(root.ccEdSet) === "genre" ? "Tap to type a genre" : "Tap to type a tag"
                                font.family: root.ccEoFont; font.pixelSize: 24; font.bold: root.ccEdDraft && root.ccEdDraft.words.length > 0
                                color: root.ccEdDraft && root.ccEdDraft.words.length ? root.ccEoText : root.ccEoLabel
                            }
                            MouseArea { anchors.fill: parent; onClicked: root.ccEdTypeWord() }
                        }
                        Text {
                            width: 110; anchors.verticalCenter: parent.verticalCenter; horizontalAlignment: Text.AlignRight
                            text: root.ccEdRule >= 0 ? root.ccEdCount(root.ccEdSet, root.ccEdRule) : "new"
                            font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel
                        }
                    }
                    // 0.22.0: the tag's symbol or brackets (the group's usual one for a new tag)
                    Row {
                        width: parent.width; spacing: 32
                        Column {
                            id: ruleL
                            width: (parent.width - 32) / 2 - 20; spacing: 12
                            Text { visible: !root.ccPlainSys(root.ccEdSys(root.ccEdSet)); text: "Written with"; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                    CcSymRow {
                        objectName: "ccEdSymRow"
                        visible: !root.ccPlainSys(root.ccEdSys(root.ccEdSet))
                        width_: 46; r: root; sys: root.ccEdSys(root.ccEdSet); cur: root.ccEdMark; name: "ccEdSym_"; h: 48
                        onPicked: function(m) { root.ccEdMarkSet(m) }
                    }
                    Flow {
                        objectName: "ccEdTags"
                        visible: root.ccEdTagPicks.length > 0
                        width: parent.width
                        spacing: 8
                        Text { height: 44; verticalAlignment: Text.AlignVCenter; text: "In use " + root.ccEdWhere() + "  "; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                        Repeater {
                            model: root.ccEdTagPicks.slice(0, 12)
                            delegate: Rectangle {
                                objectName: "ccEdTag_" + modelData.word
                                width: tgw.implicitWidth + 30; height: 44; radius: 22
                                color: root.ccEoBtn; border.width: 1; border.color: root.ccEoLine
                                Row {
                                    id: tgw
                                    anchors.centerIn: parent; spacing: 8
                                    Text { text: root.ccTagText(modelData.word, root.ccEdSys(root.ccEdSet)); textFormat: Text.PlainText; font.family: root.ccEoFont; font.pixelSize: 18; color: root.ccEoText }
                                    Text { anchors.verticalCenter: parent.verticalCenter; text: modelData.n; font.family: root.ccEoFont; font.pixelSize: 15; color: root.ccEoLabel }
                                }
                                MouseArea { anchors.fill: parent; onClicked: root.ccEdSetWord(root.ccTagText(modelData.word, root.ccEdSys(root.ccEdSet))) }
                            }
                        }
                    }
                    Row {
                        objectName: "ccEdIconRow"
                        visible: root.ccEdIsIcon(root.ccEdSet)
                        spacing: 12
                        Rectangle {
                            width: 64; height: 64; radius: 10
                            color: "#1a222d"; border.width: 1; border.color: root.ccEoLine
                            CcIcon { anchors.centerIn: parent; width: 44; height: 44; r: root; visible: !!(root.ccEdDraft && root.ccEdDraft.icon); icon: root.ccEdDraft && root.ccEdDraft.icon ? String(root.ccEdDraft.icon) : ""; ink: root.ccEdDraft ? String(root.ccEdDraft.color) : "#ffffff" }
                            Text { anchors.centerIn: parent; visible: !(root.ccEdDraft && root.ccEdDraft.icon); text: "?"; font.pixelSize: 28; font.bold: true; color: root.ccEoLabel }
                            MouseArea { anchors.fill: parent; onClicked: root.ccEdIconPick = true }
                        }
                        CcBtn { objectName: "ccEdChooseIcon"; anchors.verticalCenter: parent.verticalCenter; r: root; label: root.ccEdDraft && root.ccEdDraft.icon ? "Change icon…" : "Choose icon…"; onTapped: root.ccEdIconPick = true }
                        Text {
                            anchors.verticalCenter: parent.verticalCenter
                            text: root.ccEdDraft && root.ccEdDraft.icon ? root.ccIconName(String(root.ccEdDraft.icon)) : "No icon yet"
                            font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel
                        }
                    }
                        }
                        Column {
                            width: parent.width - ruleL.width - 32; spacing: 12
                    Text { visible: root.ccEdIsIcon(root.ccEdSet); text: "Colour of"; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                    Row {
                        objectName: "ccEdTintRow"
                        visible: root.ccEdIsIcon(root.ccEdSet)
                        spacing: 10
                        CcBtn { objectName: "ccEdForIcon"; r: root; label: "Icon and stripe"; on: !root.ccEdTintPick; onTapped: root.ccEdTintMode(false) }
                        CcBtn { objectName: "ccEdForTint"; r: root; label: "Row tint"; on: root.ccEdTintPick; onTapped: root.ccEdTintMode(true) }
                        CcBtn { objectName: "ccEdNoTint"; r: root; visible: !!(root.ccEdDraft && root.ccEdDraft.tint); label: "No tint"; onTapped: root.ccEdSetTint("") }
                        Text {
                            visible: !(root.ccEdDraft && root.ccEdDraft.tint)
                            anchors.verticalCenter: parent.verticalCenter
                            text: root.ccEdDraft && root.ccEdDraft.tint ? "Tint " + String(root.ccEdDraft.tint).toUpperCase() : "No row tint"
                            font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel
                        }
                    }
                    CcPresets { objectName: "ccEdPresets"; width: parent.width; r: root; name: "ccEdPreset_"; cur: root.ccEdDraft !== null ? root.ccEdCurHex : ""; onPicked: function(hex) { root.ccEdPickColour(hex) } }
                    CcHsl { width: parent.width; r: root; name: "ccEdSlider"; hue: root.ccEdH; sat: root.ccEdS; lig: root.ccEdL; cur: root.ccEdCurHex; onSlid: function(k, v, done) { root.ccEdSlide(k, v, done) } }
                        }
                    }
                    Rectangle {
                        objectName: "ccEdPreview"
                        readonly property string hx: root.ccEdDraft ? String(root.ccEdDraft.color).replace("#", "") : "000000"
                        width: parent.width; height: 60; radius: 4
                        color: root.ccEoBack
                        Rectangle {
                            anchors.fill: parent; radius: 4
                            // 0.21.5: an icon group tints with the rule's own row tint colour, if it has one
                            readonly property string th: root.ccEdIsIcon(root.ccEdSet) ? (root.ccEdDraft && root.ccEdDraft.tint ? String(root.ccEdDraft.tint).replace("#", "") : "") : parent.hx
                            visible: th !== ""
                            color: "#" + ("0" + Math.round(root.ccTintOf(root.ccMainLook.tintRaw) * 255).toString(16)).slice(-2) + th
                        }
                        CcIcon {
                            visible: root.ccEdIsIcon(root.ccEdSet) && !!(root.ccEdDraft && root.ccEdDraft.icon)
                            x: 260; anchors.verticalCenter: parent.verticalCenter; width: 28; height: 28
                            r: root; icon: root.ccEdDraft && root.ccEdDraft.icon ? String(root.ccEdDraft.icon) : ""; ink: "#" + parent.hx
                        }
                        Rectangle { x: 0; width: Math.max(4, root.ccStripe); height: parent.height; color: "#" + parent.hx }
                        Column {
                            x: 24; anchors.verticalCenter: parent.verticalCenter
                            Text { text: "Track title"; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoText }
                            Text { text: "Artist · " + (root.ccEdDraft && root.ccEdDraft.words.length ? root.ccEdWordsText(root.ccEdDraft) : "…"); font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                        }
                        Text {
                            objectName: "ccEdSwatch"
                            anchors.right: parent.right; anchors.rightMargin: 18; anchors.verticalCenter: parent.verticalCenter
                            text: root.ccEdDraft ? String(root.ccEdDraft.color).toUpperCase() : ""
                            font.family: root.ccEoFont; font.pixelSize: 18; font.bold: true; color: root.ccEoText
                        }
                    }
                    Text {
                        visible: root.ccEdSys(root.ccEdSet) === "mytag"
                        width: parent.width; wrapMode: Text.Wrap
                        text: "rekordbox My Tags (BETA) are read-only: the deck shows them but can't write them."
                        font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel
                    }
                    // The group's kind of tags in use on the stick, as one-tap words
                    // 0.21.0: an icon group's rule: its icon, and the picker (the colour below stays the user's to change)
                    // 0.21.5: an icon's row tint, in its own colour: which colour the squares and sliders change
                    // 0.18.2 (room not used well, the button cut off): the 12 squares in one row,
                    // the sliders full width, the preview with the code in it, no headings in between.

                }
                CcScroll { parent: ruleFlick; anchors.fill: parent; r: root; of: ruleFlick }
            }
            Item {
                visible: ruleFlick.visible; width: parent.width; height: 56
                enabled: !root.ccEdBusy || root.ccEdDragging
                    Item {
                        width: parent.width; height: 56
                        Rectangle {
                            objectName: "ccEdRemoveRule"
                            visible: root.ccEdRule >= 0
                            width: rmText.implicitWidth + 40; height: 56; radius: 10
                            color: root.ccEoBtn; border.width: 1; border.color: root.ccEoLine
                            Text { id: rmText; anchors.centerIn: parent; text: "Delete " + (root.ccEdDraft && root.ccEdDraft.words.length ? root.ccEdWordsText(root.ccEdDraft) : "this " + (root.ccEdSys(root.ccEdSet) === "genre" ? "genre" : "tag")); font.family: root.ccEoFont; font.pixelSize: 19; font.bold: true; color: "#ff9f8f" }
                            MouseArea { anchors.fill: parent; onClicked: { var i = root.ccEdRule; root.ccEdCloseRule(); root.ccDelOpen("tag", root.ccEdSet, i) } }
                        }
                        Text {
                            objectName: "ccEdRuleMsg"
                            x: root.ccEdRule >= 0 ? rmText.parent.width + 16 : 0
                            width: parent.width - x - 140; height: parent.height
                            verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap; elide: Text.ElideRight; maximumLineCount: 2
                            text: root.ccEdMsg
                            font.family: root.ccEoFont; font.pixelSize: 15; color: root.ccEdMsgBad ? "#ffb08a" : root.ccEoLabel
                        }
                        Rectangle {
                            objectName: "ccEdDone"
                            anchors.right: parent.right
                            width: 130; height: 56; radius: 10
                            color: root.ccEoOn; border.width: 2; border.color: root.ccEoTeal
                            Text { anchors.centerIn: parent; text: "Done"; font.family: root.ccEoFont; font.pixelSize: 19; font.bold: true; color: root.ccEoOnInk }
                            MouseArea { anchors.fill: parent; onClicked: root.ccEdCloseRule() }
                        }
                    }            }
            // ---- Edit: choose an icon (0.21.0): Recent, the six sections, number and letter badges ----
            Column {
                id: iconPage
                objectName: "ccEdIconPage"
                visible: !scr.typing && root.ccPopTab === 1 && root.ccEdIconPick && root.ccEdDraft !== null
                width: parent.width
                spacing: 10
                readonly property bool open: visible
                Row {
                    spacing: 12
                    CcBtn { objectName: "ccEdIconBack"; r: root; label: "‹ Back"; onTapped: root.ccEdIconPick = false }
                    Text { anchors.verticalCenter: parent.verticalCenter; text: "Tap an icon. It takes its own colour unless you changed the colour."; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                }
                Flickable {
                    id: fl4
                    objectName: "ccEdIconFlick"
                    width: parent.width + 18
                    height: Math.min(icCol.height, ppanel.bodyMaxH - 56 - 14 - 56 - 10)
                    contentWidth: width - 18; contentHeight: icCol.height
                    clip: true; interactive: contentHeight > height + 1
                    flickableDirection: Flickable.VerticalFlick; boundsBehavior: Flickable.StopAtBounds
                    CcIconGrid {
                        id: icCol
                        width: parent.width
                        r: root; name: "ccIconPick_"; open: iconPage.open
                        cur: root.ccEdDraft !== null ? String(root.ccEdDraft.icon || "") : ""
                        onPicked: function(icon) { icon === "letter" ? root.ccEdTypeLetter() : root.ccEdPickIcon(icon) }
                    }
                    CcScroll { parent: fl4; anchors.fill: parent; r: root; of: fl4 }
                }
            }
            // ---- Edit: Copy these colours to… (0.19.0, G3) ----
            Column {
                objectName: "ccEdCopyPage"
                visible: !scr.typing && root.ccPopTab === 1 && !root.ccEdPicking && root.ccEdCopying && root.ccEd !== null
                width: parent.width
                spacing: 12
                enabled: !root.ccEdBusy
                CcBtn { objectName: "ccEdCopyBack"; r: root; label: "‹ Tags"; onTapped: root.ccEdCopying = false }
                Text {
                    width: parent.width; wrapMode: Text.Wrap
                    text: "All groups, tags, colours, stripe strength and Look settings of " + (root.ccEd && root.ccEd.target !== "" ? root.ccEd.target : "this deck") + " go to the one you pick. Its own settings are replaced (Undo puts them back)."
                    font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel
                }
                Text { text: "Copy to"; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                Repeater {
                    model: root.ccEdCopyTargets
                    delegate: Rectangle {
                        objectName: "ccEdCopyTo_" + (modelData.drive === "" ? "deck" : modelData.drive)
                        readonly property bool on: root.ccEdCopyTo === modelData.drive
                        width: parent.width; height: ctCol.height + 24; radius: 12
                        color: on ? root.ccEoOn : root.ccEoBtn
                        border.width: on ? 2 : 1; border.color: on ? root.ccEoTeal : root.ccEoLine
                        opacity: modelData.ok ? 1 : 0.5
                        Column {
                            id: ctCol
                            x: 16; y: 12; width: parent.width - 32 - 40
                            spacing: 4
                            Text { text: root.ccEdShort(modelData.drive); font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoText }
                            Text {
                                width: parent.width; wrapMode: Text.Wrap
                                text: !modelData.ok ? (modelData.why || "") : (modelData.drive === "" ? "Its own settings, used by the SD card and sticks without their own" : (modelData.has ? "Has its own settings: they get replaced" : "No settings of its own yet: it gets them"))
                                font.family: root.ccEoFont; font.pixelSize: 15; color: modelData.ok ? root.ccEoLabel : "#ffb08a"
                            }
                        }
                        Text { anchors.right: parent.right; anchors.rightMargin: 18; anchors.verticalCenter: parent.verticalCenter; visible: parent.on; text: "✓"; font.pixelSize: 28; font.bold: true; color: root.ccEoOnInk }
                        MouseArea { anchors.fill: parent; enabled: modelData.ok; onClicked: root.ccEdCopyTo = modelData.drive }
                    }
                }
                Text {
                    visible: root.ccEdCopyTargets.length === 0
                    width: parent.width; wrapMode: Text.Wrap
                    text: "Plug in a stick to copy these settings to it."
                    font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel
                }
                Item {
                    width: parent.width; height: 56
                    CcBtn { r: root; label: "Cancel"; onTapped: root.ccEdCopying = false }
                    CcBtn {
                        objectName: "ccEdCopyGo"
                        anchors.right: parent.right
                        r: root; on: true; off: root.ccEdCopyTo === "\u0000"
                        label: root.ccEdCopyTo === "\u0000" ? "Copy" : "Copy to " + (root.ccEdCopyTo === "" ? "this deck" : root.ccEdCopyTo)
                        onTapped: root.ccEdCopyGo()
                    }
                }
                Text {
                    visible: root.ccEdMsg !== ""
                    width: parent.width; wrapMode: Text.Wrap
                    text: root.ccEdMsg
                    font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEdMsgBad ? "#ffb08a" : root.ccEoLabel
                }
            }
            // ---- Tags and Groups: a question (switch a group's tags; 0.47.0 delete a tag or group), or comments being changed ----
            Flickable {
                id: askFlick
                visible: !scr.typing && root.ccAskUp
                width: parent.width + 18
                height: Math.min(askPage.height, ppanel.bodyMaxH - 56 - 14)
                contentWidth: width - 18; contentHeight: askPage.height
                clip: true; interactive: contentHeight > height + 1
                flickableDirection: Flickable.VerticalFlick; boundsBehavior: Flickable.StopAtBounds
                Column {
                    id: askPage
                    objectName: "ccQuestPage"
                    width: parent.width
                    spacing: 12
                    // 0.22.0: the question before a group with tags gets another system.
                    Column {
                        objectName: "ccSysQuestion"
                        visible: root.ccSysAsk !== null
                        width: parent.width
                        spacing: 14
                        enabled: !root.ccEdBusy
                        Text {
                            width: parent.width; wrapMode: Text.Wrap
                            text: root.ccDel ? root.ccDelTitle : root.ccMark ? root.ccMarkTitle : root.ccSysAsk ? "Switch " + root.ccEdSetName(root.ccSysAsk.set) + " from " + root.ccSysName(root.ccEdSys(root.ccSysAsk.set)) + " to " + root.ccSysName(root.ccSysAsk.sys) + "?" : ""
                            font.family: root.ccEoFont; font.pixelSize: 21; font.bold: true; color: root.ccEoText
                        }
                        // 0.31.0: which bracket or symbol, before anything changes; the examples below follow
                        Column {
                            objectName: "ccSysWhich"
                            visible: root.ccSysAsk !== null && !root.ccDel && !root.ccMark && !root.ccSysList && !root.ccPlainSys(root.ccSysAsk.sys) && root.ccSysPairs !== ""
                            width: parent.width; spacing: 8
                            Text { text: root.ccSysAsk && root.ccSysAsk.sys === "bracket" ? "Which brackets?" : "Which symbol?"; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                            CcSymRow { r: root; sys: root.ccSysAsk ? root.ccSysAsk.sys || "" : ""; cur: root.ccSysAsk ? root.ccSysAsk.sym || "" : ""; name: "ccSysSym_"; onPicked: function(m) { if (m !== root.ccSysAsk.sym) root.ccSysPick(root.ccSysAsk.set, root.ccSysAsk.sys, m) } }
                        }
                        Text { objectName: "ccSysPairs"; visible: text !== "" && !(root.ccMark && root.ccSysAsk.mark === "tag"); width: parent.width; wrapMode: Text.Wrap; text: root.ccSysPairs; textFormat: Text.PlainText; font.family: root.ccEoFont; font.pixelSize: 18; color: root.ccEoText }
                        Text {
                            objectName: "ccSysDropped"
                            visible: root.ccSysAsk !== null && (root.ccSysAsk.dropped || []).length > 0
                            width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText
                            text: root.ccSysAsk ? "Left out, because another tag of the group would become the same: " + (root.ccSysAsk.dropped || []).join(", ") : ""
                            font.family: root.ccEoFont; font.pixelSize: 16; color: "#ffb08a"
                        }
                        Text { objectName: "ccSysWhat"; visible: !root.ccSysCan; width: parent.width; wrapMode: Text.Wrap; text: root.ccSysWhat; textFormat: Text.PlainText; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                        // 0.23.0: or the old tags in the comments too
                        CcPick { objectName: "ccSysOnly"; visible: root.ccSysCan && !root.ccSysList; width: parent.width; r: root; on: !root.ccSysBoth; label: "Only the " + (root.ccDel ? root.ccDelKind : root.ccMark ? root.ccSysAsk.mark : "group"); sub: root.ccSysWhat; onTapped: root.ccSysBoth = false }
                        CcPick { objectName: "ccSysBoth"; visible: root.ccSysCan && !root.ccSysList; width: parent.width; r: root; on: root.ccSysBoth; label: root.ccDel ? (root.ccDelKind === "group" ? "Group and comments" : "Tag and comments") : root.ccMark && root.ccSysAsk.mark === "tag" ? "Tag and tracks" : "Group and tracks"; sub: root.ccSysBothWhat; onTapped: root.ccSysBoth = true }
                        Text { visible: root.ccSysList; width: parent.width; text: "Change the comments on which sticks?"; font.family: root.ccEoFont; font.pixelSize: 18; font.bold: true; color: root.ccEoText }
                        Repeater {
                            model: root.ccSysList && root.ccSysAsk ? root.ccSysAsk.sticks || [] : []
                            delegate: CcPick {
                                objectName: "ccSysStick_" + modelData.drive
                                width: askPage.width; r: root; square: true
                                off: modelData.ro === true
                                on: root.ccSysTicks[modelData.drive] === true
                                label: modelData.drive
                                sub: modelData.ro === true ? "Read-only right now: nothing can be saved on it" : (modelData.drive === root.ccSysHere ? "The stick you're working from" : "")
                                count: modelData.n + (modelData.n === 1 ? " track" : " tracks")
                                onTapped: root.ccSysTick(modelData.drive)
                            }
                        }
                        Text { objectName: "ccSysUnticked"; visible: root.ccSysList; width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: root.ccSysUnticked; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                        Row {
                            spacing: 10
                            CcBtn {
                                objectName: "ccSysGo"; r: root; on: true
                                off: root.ccSysCan && root.ccSysBoth && !root.ccSysNext && root.ccSysN === 0
                                label: !(root.ccSysCan && root.ccSysBoth) ? (root.ccDel ? "Delete" : root.ccMark ? "Change" : "Switch") : (root.ccSysNext ? "Next" : (root.ccDel ? "Delete and change " : "Change ") + root.ccSysN + (root.ccSysN === 1 ? " track" : " tracks"))
                                onTapped: root.ccSysYes()
                            }
                            CcBtn { objectName: "ccSysCancel"; r: root; label: root.ccSysList ? "Back" : "Cancel"; onTapped: { if (root.ccSysList) root.ccSysList = false; else root.ccSysNo() } }
                        }
                    }
                    // 0.23.0: the comments being changed, or a change that stopped before the end
                    Column {
                        objectName: "ccSysRunPage"
                        visible: root.ccSysAsk === null && root.ccSysRun !== null && root.ccSysRun.done !== true
                        width: parent.width
                        spacing: 14
                        Text { objectName: "ccSysRunTitle"; width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: root.ccSysRunTitle; font.family: root.ccEoFont; font.pixelSize: 21; font.bold: true; color: root.ccEoText }
                        Rectangle {
                            width: parent.width; height: 14; radius: 7; color: root.ccEoBtn; border.width: 1; border.color: root.ccEoLine
                            Rectangle { height: parent.height; radius: 7; width: root.ccSysRun && root.ccSysRun.total > 0 ? Math.max(14, parent.width * (root.ccSysRun.ok + root.ccSysRun.left) / root.ccSysRun.total) : 14; color: root.ccEoTeal }
                        }
                        Text { objectName: "ccSysRunWhat"; width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: root.ccSysRunWhat; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                        Row {
                            spacing: 10
                            CcBtn { objectName: "ccSysRunStop"; visible: root.ccSysRunning; r: root; label: "Stop"; onTapped: root.ccSysRunOp("stop") }
                            CcBtn { objectName: "ccSysRunFinish"; visible: !root.ccSysRunning; off: root.ccEdBusy; r: root; on: true; label: "Finish"; onTapped: root.ccSysRunOp("finish") }
                            CcBtn { objectName: "ccSysRunUndo"; visible: !root.ccSysRunning && root.ccSysRun !== null && root.ccSysRun.undo !== true; off: root.ccEdBusy || root.ccSysRun === null || root.ccSysRun.canUndo !== true; r: root; label: "Undo"; onTapped: root.ccSysRunOp("undo") }
                            CcBtn { objectName: "ccSysRunLeave"; visible: !root.ccSysRunning; off: root.ccEdBusy; r: root; label: "Leave it so"; onTapped: root.ccSysRunOp("leave") }
                        }
                    }
                    Text {
                        visible: root.ccEdMsg !== ""
                        width: parent.width; wrapMode: Text.Wrap
                        text: root.ccEdMsg
                        font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEdMsgBad ? "#ffb08a" : root.ccEoLabel
                    }
                }
                CcScroll { parent: askFlick; anchors.fill: parent; r: root; of: askFlick }
            }
            // ---- Sets (0.19.0, G1): rename, line strength, order, remove, + Add set ----
            // 0.20.0: up to 6 groups make the page taller than the panel: it scrolls then (drags on bars and sliders stay theirs).
            Flickable {
                id: fl5
                visible: !scr.typing && root.ccPopTab === 2 && !root.ccEdPicking && !root.ccAskUp
                width: parent.width + 18
                height: Math.min(setsPage.height, ppanel.bodyMaxH - 56 - 14)
                contentWidth: width - 18; contentHeight: setsPage.height
                clip: true; interactive: contentHeight > height + 1
                flickableDirection: Flickable.VerticalFlick; boundsBehavior: Flickable.StopAtBounds
                Column {
                    id: setsPage
                    objectName: "ccSetsPage"
                    width: parent.width
                    spacing: 12
                    Text {
                        visible: root.ccEd === null || root.ccEd.ok === false
                        text: root.ccEd === null ? (root.ccEdMsg !== "" ? root.ccEdMsg : "Loading…") : (root.ccEd.why || "")
                        width: parent.width; wrapMode: Text.Wrap
                        font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEd === null ? root.ccEoLabel : "#ffb08a"
                    }
                    Column {
                        visible: root.ccEd !== null && root.ccSysAsk === null && (root.ccSysRun === null || root.ccSysRun.done === true)
                        width: parent.width
                        spacing: 12
                        enabled: root.ccEd !== null && root.ccEd.ok !== false && !root.ccEdBusy
                        opacity: root.ccEd !== null && root.ccEd.ok === false ? 0.35 : 1
                        Text {
                            visible: root.ccEdSetN === 1
                            width: parent.width; wrapMode: Text.Wrap
                            text: "You have one group of tags. Add a second one to see two things about a song at once, for example its energy and its mood."
                            font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel
                        }
                        // 0.21.0: one group: still a choice of colours or icons
                        Row {
                            objectName: "ccKindOne"
                            visible: root.ccEdSetN === 1
                            spacing: 8
                            Text { anchors.verticalCenter: parent.verticalCenter; text: "Shows"; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                            CcBtn { objectName: "ccKindOneColour"; width: 120; r: root; label: "Colours"; on: !root.ccEdIsIcon(0); onTapped: if (root.ccEdIsIcon(0)) root.ccEdSetKind(0, false) }
                            CcBtn { objectName: "ccKindOneIcon"; width: 120; r: root; label: "Icons"; on: root.ccEdIsIcon(0); onTapped: if (!root.ccEdIsIcon(0)) root.ccEdSetKind(0, true) }
                        }
                        CcSysPanel { objectName: "ccSysPanelOne"; visible: root.ccEdSetN === 1; width: parent.width; r: root; k: 0 }
                        Item { visible: root.ccEdSetN > 1; width: parent.width; height: 22
                            readonly property int nw: Math.min(340, width - 2 * 96 - 3 * 50 - 2 * 6 - 3 * 10)
                            Text { text: "Group (tap to rename)"; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                            Text { x: parent.nw + 10; text: "Shows as"; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                            Text { x: parent.nw + 116; text: "Looks for"; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                            Text { x: parent.width - 162; text: "Order"; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                            Text { x: parent.width - 50; width: 50; horizontalAlignment: Text.AlignHCenter; text: "Delete"; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel } }
                        Repeater {
                            model: root.ccEdSetN > 1 ? root.ccEdSetN : 0
                            delegate: Item {
                                objectName: "ccSetRow" + index
                                readonly property int k: index
                                width: setsPage.width; height: 64 + (sysPanel.visible ? sysPanel.height + 12 : 0)
                                CcSysPanel { id: sysPanel; objectName: "ccSysPanel" + parent.k; visible: root.ccSysOpen === parent.k; y: 64; width: parent.width; r: root; k: parent.k }
                                Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: root.ccEoLine; opacity: 0.6 }
                                CcBtn {
                                    objectName: "ccSetName" + parent.k
                                    y: 4
                                    // 0.21.1 (deck photo: Colours/Icons overlapped the order buttons): the name takes what's left
                                    width: Math.min(340, parent.width - 2 * 96 - 3 * 50 - 2 * 6 - 3 * 10); r: root; label: root.ccEdSetName(parent.k)
                                    onTapped: root.ccEdRenameSet(parent.k)
                                }
                                // 0.21.0: a colour group or an icon group
                                CcBtn {
                                    objectName: "ccSetKind" + parent.k
                                    x: Math.min(340, parent.width - 2 * 96 - 3 * 50 - 2 * 6 - 3 * 10) + 10; y: 4
                                    width: 96; px: 16; r: root
                                    on: root.ccEdIsIcon(parent.k)
                                    label: on ? "Icons" : "Colours"
                                    onTapped: root.ccEdSetKind(parent.k, !on)
                                }
                                // 0.22.0: the group's tag system
                                CcBtn {
                                    objectName: "ccSetSys" + parent.k
                                    x: Math.min(340, parent.width - 2 * 96 - 3 * 50 - 2 * 6 - 3 * 10) + 116; y: 4
                                    width: 96; px: 16; r: root
                                    on: root.ccSysOpen === parent.k
                                    label: root.ccSysShort(parent.k) === "#" ? "#tags" : root.ccSysShort(parent.k)
                                    onTapped: { root.ccEdSay("", false); root.ccSysOpen = on ? -1 : parent.k }
                                }
                                Row {
                                    anchors.right: parent.right; y: 6
                                    spacing: 6
                                    Repeater {
                                        model: ["up", "down", "x"]
                                        delegate: Rectangle {
                                            objectName: "ccSetBtn" + parent.parent.k + "_" + modelData
                                            readonly property int k: parent.parent.k
                                            readonly property bool off: (index === 0 && k === 0) || (index === 1 && k === root.ccEdSetN - 1)
                                            width: 50; height: 52; radius: 10
                                            color: root.ccEoBtn; border.width: 1; border.color: root.ccEoLine
                                            opacity: off ? 0.35 : 1
                                            CcGlyph { anchors.centerIn: parent; width: 20; height: 20; kind: modelData; ink: index === 2 ? "#ff9f8f" : root.ccEoText }
                                            MouseArea {
                                                anchors.fill: parent; enabled: !parent.off
                                                onClicked: {
                                                    var kk = parent.k
                                                    root.ccSysOpen = -1
                                                    if (index === 2) root.ccDelOpen("group", kk, -1)
                                                    else root.ccEdSend({ op: "setMove", set: kk, dir: index === 0 ? -1 : 1 }, "Order changed.")
                                                }
                                            }
                                        }
                                    }
                                }
                            }
                        }
                        CcBtn { objectName: "ccSetAdd"; visible: root.ccEdSetN < root.ccMaxSets; r: root; label: "+ Add group"; onTapped: root.ccEdAddSet() }
                        // 0.23.0: the last change of tags in the comments can be undone later too, also after a restart
                        Item {
                            objectName: "ccSysLast"
                            visible: root.ccSysAsk === null && root.ccSysRun !== null && root.ccSysRun.done === true && root.ccSysRun.canUndo === true
                            width: parent.width; height: 64
                            Text {
                                anchors.verticalCenter: parent.verticalCenter; width: parent.width - 140; wrapMode: Text.Wrap; textFormat: Text.PlainText
                                text: root.ccSysRun ? "Last change of tags in comments: " + root.ccSysRunName + " (" + root.ccSysRun.ok + (root.ccSysRun.ok === 1 ? " track)" : " tracks)") : ""
                                font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel
                            }
                            CcBtn { objectName: "ccSysLastUndo"; anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter; off: root.ccEdBusy; r: root; label: "Undo it"; onTapped: root.ccSysRunOp("undo") }
                        }
                        Text {
                            visible: root.ccEdSetN > 1
                            width: parent.width; wrapMode: Text.Wrap
                            text: "Use a group for each thing you want to see about a song, for example energy, mood and crowd. A tag belongs to one group."
                            font.family: root.ccEoFont; font.pixelSize: 15; color: root.ccEoLabel
                        }
                    }
                    Text {
                        visible: root.ccEd !== null && root.ccEdMsg !== ""
                        width: parent.width; wrapMode: Text.Wrap
                        text: root.ccEdMsg
                        font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEdMsgBad ? "#ffb08a" : root.ccEoLabel
                    }
                }
                CcScroll { parent: fl5; anchors.fill: parent; r: root; of: fl5 }
            }
            // ---- How do you tag your tracks? (0.23.0): asked once, on a deck whose colours were never changed ----
            Column {
                objectName: "ccAskPage"
                visible: !scr.typing && root.ccPopTab === 6 && root.ccEd !== null && root.ccAsk !== null
                width: parent.width
                spacing: 14
                enabled: !root.ccEdBusy
                Text { width: parent.width; wrapMode: Text.Wrap; text: root.ccAskNone ? "Track Tags gives songs a colour in your track list, so you see at a glance what fits. What should the colours tell you about a song?" : "Your songs already have tags in their comments. Track Tags gives those songs a colour in your track list. Which tags should it use?"; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                Repeater {
                    model: !root.ccAskNone ? [] : [
                        { y: "energy", t: "How much energy it has", s: "Four tags to start with. Change or add your own later.", w: ["warmup", "groove", "peak", "closing"], h: ["32d6e8", "34c759", "ff9500", "af52de"] },
                        { y: "colours", t: "Just colours", s: "You decide yourself what each colour means.", w: ["pink", "red", "orange", "yellow", "green", "aqua", "blue", "purple"], h: ["ff4fd8", "ff3b30", "ff9500", "ffd60a", "34c759", "32d6e8", "0a84ff", "af52de"] },
                        { y: "genre", t: "Its genre", s: "Uses the genre your songs already have, so there is nothing to tag.", w: root.ccAsk && root.ccAsk.genre ? (root.ccAsk.genre.top || []).slice(0, 5) : [], h: ["ff4fd8", "ff3b30", "ff9500", "ffd60a", "34c759"] }].filter(function(x) { return x.w.length > 0 })
                    delegate: Rectangle {
                        objectName: "ccStart_" + modelData.y
                        width: parent.width; height: 118; radius: 10
                        readonly property bool on: root.ccAskPick === modelData.y
                        color: on ? Qt.rgba(root.ccEoOn.r, root.ccEoOn.g, root.ccEoOn.b, 0.35) : root.ccEoBtn
                        border.width: on ? 2 : 1; border.color: on ? root.ccEoTeal : root.ccEoLine
                        Rectangle { x: 18; anchors.verticalCenter: parent.verticalCenter; width: 30; height: 30; radius: 15; color: parent.on ? "#fff" : "transparent"; border.width: 2; border.color: parent.on ? "#fff" : root.ccEoLabel
                            Rectangle { visible: parent.parent.on; anchors.centerIn: parent; width: 12; height: 12; radius: 6; color: root.ccEoOn } }
                        Text { x: 64; y: 10; text: modelData.t; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoText }
                        Text { x: 64; y: 36; text: modelData.s; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                        Flow { x: 64; y: 68; width: parent.width - 80; height: 36; clip: true; spacing: 7
                            Repeater { model: modelData.w
                                delegate: Rectangle { width: cw.implicitWidth + 50; height: 36; radius: 18; color: root.ccEoBack; border.width: 1; border.color: root.ccEoLine
                                    Rectangle { x: 10; anchors.verticalCenter: parent.verticalCenter; width: 20; height: 20; radius: 5; color: "#" + parent.parent.parent.hs[index] }
                                    Text { id: cw; x: 38; anchors.verticalCenter: parent.verticalCenter; text: modelData; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoText } } } }
                        readonly property var hs: modelData.h
                        MouseArea { anchors.fill: parent; onClicked: root.ccAskPick = modelData.y }
                    }
                }
                Repeater {
                    model: root.ccAskNone ? [] : [{ y: "sym", t: "Symbols, like #peak or @club" }, { y: "bracket", t: "Brackets, like [peak]" }, { y: "mytag", t: "rekordbox My Tags (BETA)" }, { y: "genre", t: "I don't tag: colour by genre" }]
                    delegate: CcPick {
                        objectName: "ccAsk_" + modelData.y
                        readonly property var a: root.ccAsk ? root.ccAsk[modelData.y] || ({}) : ({})
                        width: parent.width; r: root
                        on: root.ccAskPick === modelData.y
                        label: modelData.t + (root.ccAsk && root.ccAsk.best === modelData.y && a.n > 0 ? "  ·  suggested" : "")
                        sub: ((a.top || []).length ? "Starts with your most used: " + a.top.join("   ") : "") + (root.ccPlainSys(modelData.y) ? ((a.top || []).length ? ". " : "") + "Read-only: you can see them here, but not change them." : "")
                        count: a.n > 0 ? a.n + (a.n === 1 ? " track" : " tracks") : "none found"
                        onTapped: root.ccAskPick = modelData.y
                    }
                }
                Text {
                    objectName: "ccAskNoStick"
                    visible: root.ccAskNone && root.ccEd !== null && (root.ccEd.drives || []).length === 0
                    width: parent.width; wrapMode: Text.Wrap
                    text: "Do your songs have tags already? There is no stick in the deck yet. Close this window, put the stick in and open it again."
                    font.family: root.ccEoFont; font.pixelSize: 17; color: "#ffd98a"
                }
                Row {
                    spacing: 10
                    CcBtn { objectName: "ccAskGo"; r: root; on: true; label: root.ccAskNone ? "Start" : "Use " + (root.ccAskPick === "bracket" ? "brackets" : (root.ccAskPick === "mytag" ? "My Tags" : (root.ccAskPick === "genre" ? "genres" : "symbols"))); onTapped: root.ccAskGo() }
                    CcBtn { objectName: "ccAskLater"; r: root; label: "Not now"; onTapped: root.ccAskLater() }
                }
                Text { visible: root.ccEdMsg !== ""; width: parent.width; wrapMode: Text.Wrap; text: root.ccEdMsg; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEdMsgBad ? "#ffb08a" : root.ccEoLabel }
            }
            // ---- Look (0.19.0, G4). 0.23.1: two tabs, Tint (switch, strength, split and shares) and Stripes (a
            // switch for the track list and one for the decks, width, shares, line strength) ----
            // 0.20.0: up to 6 groups make the page taller than the panel: it scrolls then (drags on bars and sliders stay theirs).
            Flickable {
                id: fl6
                visible: !scr.typing && root.ccPopTab === 3 && !root.ccEdPicking
                width: parent.width + 18
                height: Math.min(lookPage.height, ppanel.bodyMaxH - 56 - 14)
                contentWidth: width - 18; contentHeight: lookPage.height
                readonly property int tab: root.ccLookTab
                onTabChanged: contentY = 0
                clip: true; interactive: contentHeight > height + 1
                flickableDirection: Flickable.VerticalFlick; boundsBehavior: Flickable.StopAtBounds
                Column {
                    id: lookPage
                    objectName: "ccLookPage"
                    // what a switched-off part would set does nothing: hidden (its values are kept)
                    readonly property bool tintUp: root.ccEdDeck.rowTint === true
                    readonly property bool lineUp: root.ccEdDeck.rowLine === true || root.ccEdDeck.deckStripe === true
                    width: parent.width
                    spacing: 12
                    Text {
                        visible: root.ccEd === null || root.ccEd.ok === false
                        text: root.ccEd === null ? (root.ccEdMsg !== "" ? root.ccEdMsg : "Loading…") : (root.ccEd.why || "")
                        width: parent.width; wrapMode: Text.Wrap
                        font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEd === null ? root.ccEoLabel : "#ffb08a"
                    }
                    Row {
                        visible: root.ccEd !== null
                        spacing: 10
                        Repeater {
                            model: ["Tint", "Stripes"]
                            delegate: CcBtn {
                                objectName: "ccLookTab" + index
                                width: 160; r: root; label: modelData; on: root.ccLookTab === index
                                onTapped: { root.ccEdSay("", false); root.ccLookTab = index }
                            }
                        }
                    }
                    // The deck's own switches: also for a stick whose colours can't be changed.
                    
                    Column {
                        visible: root.ccEd !== null
                        width: parent.width
                        enabled: !root.ccEdBusy
                        CcSwitch {
                            objectName: "ccLookRowTint"
                            visible: root.ccLookTab === 0
                            width: parent.width; r: root
                            label: "Tint in the track list"; sub: "On or off for every stick"
                            on: root.ccEdDeck.rowTint === true
                            onTapped: root.ccDeckSwitch("rowTint", !on)
                        }
                        CcSwitch {
                            objectName: "ccLookRowLine"
                            visible: root.ccLookTab === 1
                            width: parent.width; r: root
                            label: "Stripe in the track list"; sub: "On or off for every stick"
                            on: root.ccEdDeck.rowLine === true
                            onTapped: root.ccDeckSwitch("rowLine", !on)
                        }
                        CcSwitch {
                            objectName: "ccLookDeckStripe"
                            visible: root.ccLookTab === 1
                            width: parent.width; r: root
                            label: "Stripe on the decks"; sub: "The loaded track's colour on its deck"
                            on: root.ccEdDeck.deckStripe === true
                            onTapped: root.ccDeckSwitch("deckStripe", !on)
                        }
                    }
                    Rectangle { visible: root.ccEd !== null; width: parent.width; height: 1; color: root.ccEoLine; opacity: 0.6 }
                    Text {
                        objectName: "ccLookOffNote"
                        visible: root.ccEd !== null && !(root.ccLookTab === 0 ? lookPage.tintUp : lookPage.lineUp)
                        width: parent.width; wrapMode: Text.Wrap
                        text: root.ccLookTab === 0 ? "The tint's settings are kept. They show here again when it is on." : "The stripes' settings are kept. They show here again when a stripe is on."
                        font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel
                    }
                    // ---- Tint tab ----
                    Column {
                        visible: root.ccEd !== null && root.ccLookTab === 0 && lookPage.tintUp
                        width: parent.width
                        spacing: 12
                        enabled: root.ccEd !== null && root.ccEd.ok !== false && (!root.ccEdBusy || root.ccLkDragging)
                        opacity: root.ccEd !== null && root.ccEd.ok === false ? 0.35 : 1
                        CcSlider {
                            objectName: "ccLookTint"
                            width: parent.width; r: root; label: "Strength"
                            val: root.ccLkTintNow / 0.6
                            valText: (Math.round(root.ccLkTintNow * 200) / 2) + " %"
                            onSlid: function(v, done) { root.ccLookSlide("tint", Math.round(v * 120) / 200, done) }   // 0.19.3: half % steps
                        }
                        // 0.44.0: several tags of one group on a song
                        CcTopRow { name: "ccLookTintTop"; r: root; key: "tintTop"; what: "tint" }
                        Text { visible: root.ccEdSetN > 1; text: "Which groups tint the row"; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                        Flow {
                            visible: root.ccEdSetN > 1
                            width: parent.width
                            spacing: 10
                            CcBtn { objectName: "ccLookOneSet"; r: root; on: root.ccEd !== null && !root.ccEd.tintSplit; label: "One group"; onTapped: root.ccLookSend({ tintSplit: false }, "One group tints the row.") }
                            CcBtn { objectName: "ccLookSplit"; r: root; on: root.ccEd !== null && root.ccEd.tintSplit === true; label: "All groups, side by side"; onTapped: root.ccLookSend({ tintSplit: true }, "The row tint is split across the groups.") }
                        }
                        Flow {
                            visible: root.ccEdSetN > 1 && root.ccEd !== null && !root.ccEd.tintSplit
                            width: parent.width
                            spacing: 10
                            Repeater {
                                model: root.ccEdSetN
                                delegate: CcBtn {
                                    objectName: "ccLookTintSet" + index
                                    r: root; on: root.ccEd !== null && root.ccEd.tintSet === index
                                    off: !root.ccEdCanTint(index)   // 0.21.5: an icon group tints only with tint colours
                                    label: root.ccEdSetName(index)
                                    onTapped: root.ccLookSend({ tintSet: index }, root.ccEdSetName(index) + " tints the row.")
                                }
                            }
                            CcBtn { objectName: "ccLookTintNone"; r: root; on: root.ccEd !== null && root.ccEd.tintSet === -1; label: "No tint"; onTapped: root.ccLookSend({ tintSet: -1 }, "No tint, only the stripe.") }
                        }
                        // 0.19.2 / 0.19.8: tint shares and order as a bar, left to right, each part with its set's
                        // name and share; drag a border (only those two change, always 100 %) or a part (moves it).
                        Text { visible: lookTintBar.visible; text: "Each group's part of the row: drag a white border to make it wider, drag a name to move it"; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                        CcShareBar { id: lookTintBar; objectName: "ccLookShareBar"; visible: root.ccEdSetN > 1 && root.ccEd !== null && root.ccEd.tintSplit === true && root.ccEdTintN > 0; width: parent.width; r: root; kind: "tint" }
                        // How two parts meet: straight, or slanted either way (0.19.1, 0.19.3).
                        Item {
                            visible: lookTintBar.visible && root.ccEdTintN > 1
                            width: parent.width; height: 56
                            readonly property int lean: root.ccEd === null || root.ccEd.tintDiag !== true ? 0 : root.ccEd.tintBack === true ? -1 : 1
                            Text { width: parent.width - edgeRow.width - 16; height: parent.height; verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap; text: "Where two colours meet"; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                            Row {
                                id: edgeRow
                                anchors.right: parent.right; spacing: 10
                                CcEdge { objectName: "ccLookStraight"; r: root; on: parent.parent.lean === 0; lean: 0; label: "Straight"; onTapped: if (!on) root.ccLookSend({ tintDiag: false, tintBack: false }, "The colours meet in a straight line.") }
                                CcEdge { objectName: "ccLookSlant"; r: root; on: parent.parent.lean === 1; lean: 1; label: "Slanted"; onTapped: if (!on) root.ccLookSend({ tintDiag: true, tintBack: false }, "The colours meet in a slanted line.") }
                                CcEdge { objectName: "ccLookSlantBack"; r: root; on: parent.parent.lean === -1; lean: -1; label: "Slanted"; onTapped: if (!on) root.ccLookSend({ tintDiag: true, tintBack: true }, "The colours meet in a line slanted the other way.") }
                            }
                        }
                        // 0.19.9: an uncoloured part at the start and / or end of the split tint; its size is a part
                        // of the bar above (drag its border); each one's edge slanted or straight on its own.
                        Item {
                            id: blanks
                            visible: lookTintBar.visible
                            width: parent.width; height: 56
                            readonly property bool hasS: root.ccEd !== null && root.ccBlankOf(root.ccEd.blankStart) > 0
                            readonly property bool hasE: root.ccEd !== null && root.ccBlankOf(root.ccEd.blankEnd) > 0
                            readonly property int way: root.ccEd !== null && root.ccEd.tintDiag === true && root.ccEd.tintBack === true ? -1 : 1
                            readonly property bool slS: root.ccEd !== null && root.ccEd.blankStartSlant === true
                            readonly property bool slE: root.ccEd !== null && root.ccEd.blankEndSlant === true
                            Text { width: parent.width - blankRow.width - 16; height: parent.height; verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap; text: "Keep without colour"; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                            Row {
                                id: blankRow
                                anchors.right: parent.right; spacing: 10
                                CcEdge { objectName: "ccLookBlankStart"; r: root; on: blanks.hasS; a: ""; at: 0.35; label: "Left end"
                                         onTapped: root.ccLookSend({ blankStart: on ? 0 : 10 }, on ? "The colours start at the left edge again." : "The left end of the row stays without colour. Drag its border in the bar to size it.") }
                                CcEdge { objectName: "ccLookBlankStartSlant"; visible: blanks.hasS; r: root; on: blanks.slS; a: ""; at: 0.35; lean: blanks.way; label: "Slanted"
                                         onTapped: root.ccLookSend({ blankStartSlant: !on }, on ? "The left end stops in a straight line." : "The left end stops in a slanted line.") }
                                CcEdge { objectName: "ccLookBlankEnd"; r: root; on: blanks.hasE; b: ""; at: 0.65; a: "#f59e0b"; label: "Right end"
                                         onTapped: root.ccLookSend({ blankEnd: on ? 0 : 10 }, on ? "The colours go on to the right edge again." : "The right end of the row stays without colour. Drag its border in the bar to size it.") }
                                CcEdge { objectName: "ccLookBlankEndSlant"; visible: blanks.hasE; r: root; on: blanks.slE; b: ""; at: 0.65; a: "#f59e0b"; lean: blanks.way; label: "Slanted"
                                         onTapped: root.ccLookSend({ blankEndSlant: !on }, on ? "The right end starts in a straight line." : "The right end starts in a slanted line.") }
                            }
                        }
                    }
                    // ---- Stripes tab (the row line's parts are the deck stripes' too) ----
                    Column {
                        visible: root.ccEd !== null && root.ccLookTab === 1 && lookPage.lineUp
                        width: parent.width
                        spacing: 12
                        enabled: root.ccEd !== null && root.ccEd.ok !== false && (!root.ccEdBusy || root.ccLkDragging)
                        opacity: root.ccEd !== null && root.ccEd.ok === false ? 0.35 : 1
                        CcSlider {
                            objectName: "ccLookStripe"
                            width: parent.width; r: root; label: "Stripe width"
                            val: root.ccLkStripeNow / 24
                            valText: root.ccLkStripeNow + " px"
                            onSlid: function(v, done) { root.ccLookSlide("stripe", Math.round(v * 24), done) }
                        }
                        CcTopRow { name: "ccLookLineTop"; r: root; key: "lineTop"; what: "stripe" }
                        // 0.19.8: the row line's parts as a bar too: shares and order (top to bottom, shown left to right)
                        Text { visible: root.ccEdSetN > 1; text: "Each group's part of the stripe, top to bottom: drag a white border, or drag a name to move it"; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                        CcShareBar { objectName: "ccLookLineBar"; visible: root.ccEdSetN > 1 && root.ccEdLineN > 0; width: parent.width; r: root; kind: "line" }
                        // 0.21.16: how strong each group shows in the row line (was on the Groups page)
                        Text { visible: root.ccEdSetN > 1 && root.ccEdLineN > 0; text: "How strong each group shows in the stripe"; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel }
                        Grid {
                            width: parent.width; columns: 2; columnSpacing: 32; rowSpacing: 12
                            Repeater {
                            model: root.ccEdSetN > 1 ? root.ccEdSetN : 0
                            delegate: Item {
                                id: strItem
                                readonly property int k: index
                                visible: !root.ccBarHides("line", index)
                                width: (lookPage.width - 32) / 2; height: 52
                                Text { anchors.verticalCenter: parent.verticalCenter; width: parent.width - 4 * 66 - 3 * 6 - 12; elide: Text.ElideRight; text: root.ccEdSetName(strItem.k); font.family: root.ccEoFont; font.pixelSize: 19; font.bold: true; color: root.ccEoText }
                                Row {
                                    anchors.right: parent.right
                                    spacing: 6
                                    Repeater {
                                        model: [1, 0.75, 0.5, 0.25]
                                        delegate: CcBtn {
                                            objectName: "ccSetStr" + strItem.k + "_" + Math.round(modelData * 100)
                                            width: 66; height: 52; px: 16; r: root
                                            on: Math.abs(root.ccEdOpacity(strItem.k) - modelData) < 0.01
                                            label: Math.round(modelData * 100) + "%"
                                            onTapped: root.ccEdSend({ op: "opacity", set: strItem.k, opacity: modelData }, root.ccEdSetName(strItem.k) + ": stripe " + Math.round(modelData * 100) + "%.")
                                        }
                                    }
                                }
                            }
                        }
                        }
                    }
                    Text {
                        visible: root.ccEd !== null && root.ccEdMsg !== ""
                        width: parent.width; wrapMode: Text.Wrap
                        text: root.ccEdMsg
                        font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEdMsgBad ? "#ffb08a" : root.ccEoLabel
                    }
                }
                CcScroll { parent: fl6; anchors.fill: parent; r: root; of: fl6 }
            }
            // ---- More (0.19.0, G5): the deck's switches, rekordbox (BETA), tag converter ----
            // 0.26.0: a row per rekordbox stick can make the page taller than the panel: it scrolls then.
            Flickable {
                id: fl7
                visible: !scr.typing && root.ccPopTab === 4 && !root.ccConvOpen && root.ccRbStick === null
                width: parent.width + 18
                height: Math.min(moreCol.height, ppanel.bodyMaxH - 56 - 14)
                contentWidth: width - 18; contentHeight: moreCol.height
                clip: true; interactive: contentHeight > height + 1
                flickableDirection: Flickable.VerticalFlick; boundsBehavior: Flickable.StopAtBounds
                Column {
                    id: moreCol
                    objectName: "ccMorePage"
                    width: parent.width
                    spacing: 6
                    enabled: root.ccEd !== null && !root.ccEdBusy
                    Text {
                        visible: root.ccEd === null
                        text: root.ccEdMsg !== "" ? root.ccEdMsg : "Loading…"
                        width: parent.width; wrapMode: Text.Wrap
                        font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel
                    }
                    CcSwitch {
                        objectName: "ccMoreChips"
                        width: parent.width; r: root
                        label: "Tags button in Track Info"; sub: "Your tags as big squares, next to Track Info's close button"
                        on: root.ccEdDeck.chips === true
                        onTapped: root.ccDeckSwitch("chips", !on)
                    }
                    CcSwitch {
                        objectName: "ccMorePending"
                        width: parent.width; r: root
                        label: "Show which songs wait for the stick"; sub: "Amber dot on the row and \"1 waiting\" by the clock. Tap that to read why."
                        on: root.ccEdDeck.pendingMarks === true
                        onTapped: root.ccDeckSwitch("pendingMarks", !on)
                    }
                    Rectangle { width: parent.width; height: 1; color: root.ccEoLine; opacity: 0.6 }
                    // 0.26.0: one switch, then a choice per stick with rekordbox on it.
                    CcSwitch {
                        objectName: "ccMoreRbBeta"
                        width: parent.width; r: root; beta: true
                        label: "rekordbox options"; sub: "Choose what colours the tracks on rekordbox sticks"
                        on: root.ccEdDeck.rbBeta === true
                        onTapped: root.ccDeckSwitch("rbBeta", !on)
                    }
                    Repeater {
                        model: root.ccEdDeck.rbBeta === true ? root.ccEdDeck.rbSticks || [] : []
                        delegate: Item {
                            width: moreCol.width; height: 64
                            Column {
                                x: 22; anchors.verticalCenter: parent.verticalCenter; width: parent.width - x - rbPickBtn.width - 16
                                spacing: 2
                                Text { width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: modelData.drive; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoText }
                                Text { width: parent.width; elide: Text.ElideRight; text: root.ccRbHas(modelData); font.family: root.ccEoFont; font.pixelSize: 15; color: root.ccEoLabel }
                            }
                            CcBtn {
                                id: rbPickBtn
                                objectName: "ccMoreRb_" + modelData.drive
                                anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter; r: root
                                label: root.ccRbModeName(modelData.mode) + " ›"
                                onTapped: root.ccRbOpen(modelData.drive)
                            }
                        }
                    }
                    Text {
                        objectName: "ccMoreRbNone"
                        visible: root.ccEdDeck.rbBeta === true && (root.ccEdDeck.rbSticks || []).length === 0
                        width: parent.width; wrapMode: Text.Wrap; height: 36; verticalAlignment: Text.AlignVCenter
                        text: "No stick with rekordbox on it is plugged in."
                        font.family: root.ccEoFont; font.pixelSize: 15; color: root.ccEoLabel
                    }
                    Rectangle { width: parent.width; height: 1; color: root.ccEoLine; opacity: 0.6 }
                    Item {
                        width: parent.width; height: 72
                        Column {
                            anchors.verticalCenter: parent.verticalCenter; width: parent.width - 140
                            spacing: 2
                            Text { text: "Tag converter"; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoText }
                            Text { width: parent.width; wrapMode: Text.Wrap; text: "Turn a word or a phrase in comments into a #tag"; font.family: root.ccEoFont; font.pixelSize: 15; color: root.ccEoLabel }
                        }
                        CcBtn { objectName: "ccConvOpen"; anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter; r: root; label: "Open ›"; onTapped: root.ccConvStart() }
                    }
                    Text {
                        visible: root.ccEd !== null && root.ccEdMsg !== ""
                        width: parent.width; wrapMode: Text.Wrap
                        text: root.ccEdMsg
                        font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEdMsgBad ? "#ffb08a" : root.ccEoLabel
                    }
                }
                CcScroll { parent: fl7; anchors.fill: parent; r: root; of: fl7 }
            }
            // ---- More › a stick with rekordbox (0.26.0): what colours its tracks ----
            Column {
                id: rbPage
                objectName: "ccRbPage"
                visible: !scr.typing && root.ccPopTab === 4 && !root.ccConvOpen && root.ccRbStick !== null
                width: parent.width
                spacing: 12
                enabled: !root.ccEdBusy
                readonly property var st: root.ccRbStick || ({ drive: "", mode: "tags", shows: "", colours: false })
                CcBtn { objectName: "ccRbBack"; r: root; label: "‹ More"; onTapped: root.ccRbDrive = "" }
                Text {
                    objectName: "ccRbShows"
                    width: parent.width; wrapMode: Text.Wrap; textFormat: Text.StyledText
                    text: root.ccRbShowsText(rbPage.st)
                    font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoText
                }
                Repeater {
                    model: [
                        { m: "tags", t: "Your groups colour the tracks, as on any stick." },
                        { m: "rb", t: rbPage.st.shows === "rb" ? "The colour each track has in rekordbox." : "Tracks that are not in rekordbox use your tags." },
                        { m: "both", t: "Tags first. A track with no tag gets its rekordbox colour." }
                    ]
                    delegate: CcPick {
                        objectName: "ccRbPick_" + modelData.m
                        width: rbPage.width; r: root
                        on: rbPage.st.mode === modelData.m
                        off: modelData.m !== "tags" && !rbPage.st.colours
                        label: root.ccRbModeName(modelData.m)
                        sub: off ? "Not available on this stick." : modelData.t
                        onTapped: root.ccRbPick(rbPage.st.drive, modelData.m)
                    }
                }
                Text {
                    visible: root.ccEdMsg !== ""
                    width: parent.width; wrapMode: Text.Wrap
                    text: root.ccEdMsg
                    font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEdMsgBad ? "#ffb08a" : root.ccEoLabel
                }
            }
            // ---- More › Tag converter (0.19.0, G6): Add # to a word, or Text into a #tag ----
            Column {
                id: convPage
                objectName: "ccConvPage"
                visible: !scr.typing && root.ccPopTab === 4 && root.ccConvOpen
                width: parent.width
                spacing: 12
                readonly property bool running: root.ccConv !== null && root.ccConv.job !== null && root.ccConv.job !== undefined && root.ccConv.job.running === true
                CcBtn { objectName: "ccConvBack"; r: root; label: "‹ More"; onTapped: root.ccConvOpen = false }
                Row {
                    spacing: 10
                    CcBtn { objectName: "ccConvModeWord"; r: root; on: root.ccConvMode === "word"; label: "Add # to a word"; onTapped: root.ccConvSetMode("word") }
                    CcBtn { objectName: "ccConvModeText"; r: root; on: root.ccConvMode === "text"; label: "Text into a #tag"; onTapped: root.ccConvSetMode("text") }
                }
                // Add # to a word: the colour words written without "#", with how many comments.
                Text {
                    visible: root.ccConvMode === "word"
                    width: parent.width; wrapMode: Text.Wrap
                    text: root.ccConv === null ? "Looking through the comments…" : (root.ccConvWords.length ? "Tags written without #" + " (" + root.ccConvWhere + "):" : "Every tag " + root.ccConvWhere + " already has its #.")
                    font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel
                }
                Flow {
                    objectName: "ccConvWords"
                    visible: root.ccConvMode === "word"
                    width: parent.width
                    spacing: 8
                    Repeater {
                        model: root.ccConvWords.slice(0, 16)
                        delegate: CcBtn {
                            objectName: "ccConvWord_" + modelData.word
                            r: root; height: 48; px: 18
                            on: root.ccConvFind === modelData.word
                            label: modelData.word + "  ·  " + modelData.n
                            onTapped: root.ccConvPick(modelData.word)
                        }
                    }
                }
                // Text into a #tag: Find (typed) and Make (a #tag in use, or typed).
                Item {
                    visible: root.ccConvMode === "text"
                    width: parent.width; height: 56
                    Text { width: 80; height: parent.height; verticalAlignment: Text.AlignVCenter; text: "Find"; font.family: root.ccEoFont; font.pixelSize: 18; color: root.ccEoLabel }
                    Rectangle {
                        objectName: "ccConvFind"
                        x: 90; width: parent.width - 90; height: 56; radius: 10
                        color: root.ccEoBack; border.width: 1; border.color: root.ccEoTeal
                        Text {
                            x: 16; width: parent.width - 32; height: parent.height; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight
                            text: root.ccConvFind !== "" ? "\"" + root.ccConvFind + "\"" : "Tap to type the text, e.g. I like this"
                            font.family: root.ccEoFont; font.pixelSize: 22; font.bold: root.ccConvFind !== ""
                            color: root.ccConvFind !== "" ? root.ccEoText : root.ccEoLabel
                        }
                        MouseArea { anchors.fill: parent; onClicked: root.ccConvTypeFind() }
                    }
                }
                Item {
                    visible: root.ccConvMode === "text"
                    width: parent.width; height: 56
                    Text { width: 80; height: parent.height; verticalAlignment: Text.AlignVCenter; text: "Make"; font.family: root.ccEoFont; font.pixelSize: 18; color: root.ccEoLabel }
                    Rectangle {
                        objectName: "ccConvMake"
                        x: 90; width: parent.width - 90; height: 56; radius: 10
                        color: root.ccEoBack; border.width: 1; border.color: root.ccEoTeal
                        Text {
                            x: 16; width: parent.width - 32; height: parent.height; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight
                            text: root.ccConvMake !== "" ? "#" + root.ccConvMake : "Tap to type a #tag, or pick one below"
                            font.family: root.ccEoFont; font.pixelSize: 22; font.bold: root.ccConvMake !== ""
                            color: root.ccConvMake !== "" ? root.ccEoText : root.ccEoLabel
                        }
                        MouseArea { anchors.fill: parent; onClicked: root.ccConvTypeMake() }
                    }
                }
                Flow {
                    objectName: "ccConvTags"
                    visible: root.ccConvMode === "text" && root.ccEd !== null && (root.ccEd.tags || []).length > 0
                    width: parent.width
                    spacing: 8
                    Repeater {
                        model: root.ccEd && root.ccEd.tags ? root.ccEd.tags.slice(0, 10) : []
                        delegate: CcBtn {
                            objectName: "ccConvTag_" + modelData.word
                            r: root; height: 44; px: 17
                            on: root.ccConvMake === modelData.word
                            label: "#" + modelData.word
                            onTapped: { root.ccConvMake = modelData.word; root.ccConvPreview() }
                        }
                    }
                }
                // What would change: how many comments, and a few of them.
                Text {
                    objectName: "ccConvCount"
                    visible: root.ccConvReady
                    width: parent.width; wrapMode: Text.Wrap
                    text: root.ccConvBusy ? "Looking…" : (root.ccConv && root.ccConv.n > 0 ? root.ccConvWhereCap + ": " + root.ccConv.n + (root.ccConv.n === 1 ? " comment" : " comments") : "No comment " + root.ccConvWhere + " has \"" + root.ccConvFind + "\" without a # yet.")
                    font.family: root.ccEoFont; font.pixelSize: 18; font.bold: true; color: root.ccEoText
                }
                Repeater {
                    model: root.ccConvReady && root.ccConv && root.ccConv.examples ? root.ccConv.examples : []
                    delegate: Text {
                        width: convPage.width; elide: Text.ElideRight
                        text: modelData.from + "   ›   " + modelData.to
                        font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel
                    }
                }
                Item {
                    width: parent.width; height: 56
                    CcBtn {
                        objectName: "ccConvGo"
                        r: root; on: true
                        off: !root.ccConvReady || root.ccConvBusy || convPage.running || !root.ccConv || !(root.ccConv.n > 0)
                        label: root.ccConv && root.ccConv.n > 0 && root.ccConvReady ? "Change " + root.ccConv.n + (root.ccConv.n === 1 ? " comment" : " comments") : "Change"
                        onTapped: root.ccConvRun()
                    }
                    Text {
                        x: 260; width: parent.width - 260; height: parent.height; verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap; maximumLineCount: 2; elide: Text.ElideRight
                        text: convPage.running ? (root.ccConv.job.undo ? "Undoing… " : "Changing… ") + root.ccConv.job.done + " / " + root.ccConv.job.total : root.ccConvMsg
                        font.family: root.ccEoFont; font.pixelSize: 15; color: root.ccConvMsgBad ? "#ffb08a" : root.ccEoLabel
                    }
                }
                Rectangle { width: parent.width; height: 1; color: root.ccEoLine; opacity: 0.6; visible: root.ccConvLast !== null }
                Item {
                    visible: root.ccConvLast !== null
                    width: parent.width; height: 56
                    Text {
                        width: parent.width - 200; height: parent.height; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight
                        text: root.ccConvLast ? "Last run: " + (root.ccConvLast.what || "") + " (" + root.ccConvLast.saved + ")" : ""
                        font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel
                    }
                    CcBtn {
                        objectName: "ccConvUndo"
                        anchors.right: parent.right
                        r: root; label: "Undo that run"
                        off: root.ccConvLast === null || !(root.ccConvLast.saved > 0) || convPage.running
                        onTapped: root.ccConvUndo()
                    }
                }
                Text {
                    width: parent.width; wrapMode: Text.Wrap
                    text: "Whole words, capitals don't matter. Nothing changes until you press Change; each comment is saved through EngineX like every edit."
                    font.family: root.ccEoFont; font.pixelSize: 14; color: root.ccEoLabel
                }
            }
            // ---- typing (0.18.0): our own text field, for Engine's keyboard or the backup ----
            Column {
                id: typePage
                objectName: "ccTypePage"
                visible: scr.typing
                width: parent.width
                spacing: 12
                Item { width: 1; height: 6 }
                Text { text: root.ccTypeReq ? root.ccTypeReq.title : ""; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoText }
                Rectangle {
                    width: parent.width; height: 60; radius: 10
                    color: root.ccEoBack; border.width: 2; border.color: root.ccEoTeal
                    TextInput {
                        id: ccTypeField
                        objectName: "ccTypeField"
                        x: 16; width: parent.width - 32; height: parent.height
                        verticalAlignment: TextInput.AlignVCenter
                        font.family: root.ccEoFont; font.pixelSize: 26; font.bold: true
                        color: root.ccTypeReq && root.ccTypeReq.ink ? root.ccTypeReq.ink : root.ccEoText; selectionColor: root.ccEoTeal; selectedTextColor: root.ccEoOnInk
                        clip: true
                        maximumLength: root.ccTypeReq && root.ccTypeReq.max ? root.ccTypeReq.max : 64
                        inputMethodHints: Qt.ImhNoPredictiveText | Qt.ImhNoAutoUppercase
                        onAccepted: root.ccTypeDone(text)
                        Component.onCompleted: root.ccTypeFieldIt = ccTypeField
                        Text {
                            anchors.fill: parent; verticalAlignment: Text.AlignVCenter
                            visible: ccTypeField.text === ""
                            text: root.ccTypeReq ? (root.ccTypeReq.placeholder || "") : ""
                            font: ccTypeField.font; color: root.ccEoLabel; opacity: 0.6
                        }
                        MouseArea {
                            anchors.fill: parent
                            onClicked: { ccTypeField.forceActiveFocus(); root.ccKbdShow() }
                        }
                    }
                }
                Flow {
                    objectName: "ccTypeTags"
                    visible: root.ccTypeReq !== null && root.ccTypeReq.tags === true && root.ccTypePicks.length > 0
                    width: parent.width
                    spacing: 8
                    Text { height: 44; verticalAlignment: Text.AlignVCenter; text: "In use " + root.ccEdWhere() + "  "; font.family: root.ccEoFont; font.pixelSize: 16; color: root.ccEoLabel }
                    Repeater {
                        model: root.ccTypePicks.slice(0, 10)
                        delegate: Rectangle {
                            width: ttw.implicitWidth + 30; height: 44; radius: 22
                            color: root.ccEoBtn; border.width: 1; border.color: root.ccEoLine
                            Text { id: ttw; anchors.centerIn: parent; text: root.ccTypePickText(modelData.word); font.family: root.ccEoFont; font.pixelSize: 18; color: root.ccEoText }
                            MouseArea { anchors.fill: parent; onClicked: root.ccTypeDone(root.ccTypePickText(modelData.word)) }
                        }
                    }
                }
                Item {
                    width: parent.width; height: 56
                    Rectangle {
                        objectName: "ccTypeCancel"
                        width: 130; height: 56; radius: 10
                        color: root.ccEoBtn; border.width: 1; border.color: root.ccEoLine
                        Text { anchors.centerIn: parent; text: "Cancel"; font.family: root.ccEoFont; font.pixelSize: 19; font.bold: true; color: root.ccEoText }
                        MouseArea { anchors.fill: parent; onClicked: root.ccTypeEnd() }
                    }
                    CcBtn {   // 0.25.0
                        objectName: "ccTypeExtra"
                        visible: root.ccTypeReq !== null && !!root.ccTypeReq.extra
                        anchors.right: parent.right; anchors.rightMargin: 140
                        r: root; label: visible ? root.ccTypeReq.extra.label : ""
                        onTapped: { var x = root.ccTypeReq.extra; root.ccTypeEnd(); x.tapped() }
                    }
                    Rectangle {
                        objectName: "ccTypeOk"
                        anchors.right: parent.right
                        width: 130; height: 56; radius: 10
                        color: root.ccEoOn; border.width: 2; border.color: root.ccEoTeal
                        Text { anchors.centerIn: parent; text: "Done"; font.family: root.ccEoFont; font.pixelSize: 19; font.bold: true; color: root.ccEoOnInk }
                        MouseArea { anchors.fill: parent; onClicked: root.ccTypeDone(ccTypeField.text) }
                    }
                }
            }
        }
    }
        // Where our own Qt Virtual Keyboard panel goes (the backup when Engine's doesn't come up).
        Item {
            objectName: "ccKbdHost"
            y: scr.height - scr.kbdH; width: scr.width; height: scr.kbdH
            visible: scr.typing
            Component.onCompleted: root.ccKbdHostIt = this
        }
        // The last backup (0.18.0): a keyboard drawn to Engine's own layout and look, only when
        // neither Engine's keyboard nor its Qt keyboard came up for our field.
        Rectangle {
            objectName: "ccKbdDrawn"
            y: scr.height - scr.kbdH; width: scr.width; height: scr.kbdH
            visible: scr.typing && root.ccKbdDrawn
            color: root.ccSt("surface01Color", "#121316")
            MouseArea { anchors.fill: parent }
            Column {
                x: 8; y: 8; width: parent.width - 16; height: parent.height - 16
                Repeater {
                    model: root.ccKbdRows(root.ccKbdLayer, root.ccKbdShift)
                    delegate: Row {
                        readonly property var keys: modelData
                        readonly property real sum: { var s = 0; for (var i = 0; i < keys.length; i++) s += keys[i].w; return s }
                        width: parent.width; height: parent.height / 4
                        Repeater {
                            model: parent.keys
                            delegate: Item {
                                width: parent.width * modelData.w / parent.sum; height: parent.height
                                Rectangle {
                                    objectName: "ccKey_" + modelData.v
                                    visible: modelData.v !== ""
                                    anchors.fill: parent; anchors.margins: 4
                                    radius: 5
                                    color: modelData.sp ? (modelData.v === "shift" && root.ccKbdShift ? root.ccEoOn : root.ccSt("keyboardNonAlphanumericColor", "#26282c")) : root.ccSt("keyboardAlphanumericColor", "#3b3e44")
                                    Text {
                                        anchors.centerIn: parent
                                        text: modelData.k
                                        font.pixelSize: modelData.sp ? 20 : 30; font.weight: Font.Medium
                                        color: modelData.v === "shift" && root.ccKbdShift ? root.ccEoOnInk : root.ccSt("font02Color", "#f2f2f2")
                                    }
                                    MouseArea { anchors.fill: parent; onClicked: root.ccKbdKey(modelData.v) }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
