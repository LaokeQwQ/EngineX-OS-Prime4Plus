import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// Each Track Info gets one of these (named "ccChips"): a Colour button just left of Track Info's
// close button, and the grid of large colour squares it opens in the middle. Apart from the button,
// it takes no touches while the grid is closed.
Item {
    id: bar
    objectName: "ccChips"
    readonly property Item ownRoot: root   // 0.19.11: the clock copy that made it
    property Item info: null
    property var tgt: ({ ok: false, why: "", path: "" })
    property string curHex: ""
    property var curCols: []          // each group's colours of the track, [[hex, ...]] (0.44.0; was one per group)
    property var curIcons: []         // 0.21.16: each icon group's found icons, [[{ic, h}]]
    // 0.21.16: what the Colour button shows: a swatch per colour group, the icons of the icon groups
    // (3 at most, then "+N"), in group order.
    readonly property var cells: {
        if (rbOnly) return [{ k: 0, ic: "", h: "", cols: rbHex === "" ? [] : [rbHex], more: 0 }]
        var out = [], n = 0, more = 0, at = 0
        for (var k = 0; k < setN; k++) {
            if (((look.iconMask >> k) & 1) === 0) { out.push({ k: k, ic: "", h: "", cols: curCols[k] || [], more: 0 }); continue }
            var l = curIcons[k] || []
            for (var i = 0; i < l.length; i++) { if (n >= 3) { more++; continue } n++; out.push({ k: k, ic: l[i].ic, h: l[i].h, more: 0 }); at = out.length }
        }
        if (more > 0) out.splice(at, 0, { k: -1, ic: "", h: "", more: more })
        return out.length > 0 ? out : [{ k: 0, ic: "", h: "", cols: [], more: 0 }]
    }
    readonly property int swatchN: { var t = 0; for (var i = 0; i < cells.length; i++) if (cells[i].ic === "" && cells[i].more === 0) t++; return t }
    property var had: []              // 0.30.0: each group's words the track has (lower case, rule order)
    // 0.30.0: a tap only chooses; Save saves everything that was chosen at once. picks: group -> its words, for
    // the groups that differ from what the track has. Leaving any other way saves nothing, and says so.
    property var picks: ({})
    readonly property bool dirty: Object.keys(picks).length > 0
    readonly property var curWords: wordsOf(Math.min(tab, setN - 1), picks, had)
    readonly property bool canPick: tgt.ok && !rbMode
    function wordsOf(k, p, h) { return p[k] !== undefined ? p[k] : h[k] || [] }
    function chipOf(k, w) {
        var m = root.ccChipModelOf(k, look)
        for (var i = 0; i < m.length; i++) if (m[i].word.toLowerCase() === w) return m[i]
        return null
    }
    readonly property bool iconTab: ((look.iconMask >> Math.min(tab, setN - 1)) & 1) === 1
    property int tab: 0               // the colour set the grid shows
    readonly property var look: root.ccLookFor(tgt.path || "")   // 0.16.0: the colours of the track's stick
    readonly property int setN: look.setN
    readonly property var model_: root.ccChipModelOf(Math.min(tab, setN - 1), look)
    property bool open: false
    property bool onPairs: false      // 0.24.0: the Pairs tab, after the groups
    readonly property bool rbTab: rbMode && !onPairs   // its colours can't be changed: why, instead of the squares
    property bool rbMode: false     // read-only: it came from rekordbox, or its stick shows rekordbox colours only
    property bool rbOnly: false     // it shows its rekordbox colour (rbHex, named rbName as in rekordbox), not the groups'
    property string rbHex: ""
    property string rbName: ""
    readonly property bool rbRules: rbMode && !rbOnly   // read-only, coloured by its tags
    readonly property bool myTags: look.sys[Math.min(tab, setN - 1)] === "mytag" || genres   // 0.22.0: this tab's group is read-only
    readonly property bool genres: look.sys[Math.min(tab, setN - 1)] === "genre"   // 0.29.0: ... it shows the genre
    property string genre: ""
    readonly property bool pendHere: root.ccChipPend !== null && root.ccChipPend.info === info
    onInfoChanged: if (!info) destroy()
    z: 2000
    x: 0; y: 0
    width: parent ? parent.width : 0
    height: parent ? parent.height : 0
    visible: root.ccChipsOn && !!info && info.visible && width > 0
    onVisibleChanged: { if (!visible) open = false; closeIt = null; closeAt = 0; looks = 0 }
    onOpenChanged: if (!open) drop()
    // Nothing chosen is kept. On the screen itself, not in Track Info: that may be what was closed.
    function drop() {
        if (!dirty) return
        picks = {}
        root.ccToast(onPairs ? "Tags not saved" : "Nothing saved")
    }
    function refresh() {
        var was = tgt.path || ""
        tgt = root.ccChipTarget(info)
        var p = tgt.path || "", rv = ""
        if (p !== was) drop()   // Track Info shows another track now
        if (p !== "") {
            rv = root.ccRb[p]
            if (rv === undefined) { root.ccWantRb(p); rv = "" }
        }
        rv = root.ccStr(rv)
        var has = tgt.ok || tgt.shown !== undefined, c = has ? root.ccEffectiveComment(p, tgt.shown || "") : ""
        try { genre = root.ccStr(info.trackData.genre).trim() } catch (e) { genre = "" }
        c = root.ccWithGenre(c, genre)
        var hs = has ? root.ccHexesOf(c, p) : [], c0 = rv.charAt(0)
        rbMode = rv !== "" && c0 !== "+"
        rbOnly = c0 === "#" || c0 === "-" || (rv.length > 1 && !root.ccOwnTag(hs, p))
        rbHex = rbOnly ? root.ccRbHexOf(rv) : ""
        rbName = rbOnly && rv.indexOf("|") > 0 ? rv.slice(rv.indexOf("|") + 1) : ""
        curHex = rbOnly ? rbHex : has ? root.ccHexOf(c, 0, p) : ""
        curCols = rbOnly && rbMode ? [rbHex === "" ? [] : [rbHex]] : has ? root.ccColsOf(c, p) : []   // 0.26.0: a track that can be tagged opens the grid with no colour ticked
        curIcons = !rbOnly && has ? root.ccGroupIconsOf(c, p) : []
        if (tab >= bar.setN) tab = 0
        pairsHere.take(tgt)
        var hw = []
        for (var k = 0; k < bar.setN; k++) hw.push(!rbMode && has ? root.ccIconWordsOf(c, k, p) : [])
        had = hw
        place()
    }
    // Where the Colour button goes: left of Track Info's close button, same height band.
    property real btnX: width - 16
    property real btnY: 16
    property real btnH: 64
    // Track Info's close button, found once per opening (a tree walk), not on every refresh.
    // Looked for again when it goes away or hides, and at most every 3 s while none is found.
    property var closeIt: null
    property double closeAt: 0
    function closeButton() {
        var c = closeIt
        try { if (c && root.ccAlive(c) && c.visible && c.width > 0) return c } catch (e) {}
        if (c === null && looks > 4 && Date.now() - closeAt < 3000) return null
        closeAt = Date.now()
        c = null
        try { c = root.ccFindClose(info) } catch (e) {}
        closeIt = c
        return c
    }
    function place() {
        var cl = closeButton()
        if (cl) {
            try {
                var p = cl.mapToItem(bar, 0, 0)
                btnH = Math.max(56, Math.min(80, cl.height))
                btnX = p.x - 12
                btnY = Math.max(4, Math.min(height - btnH - 4, p.y + (cl.height - btnH) / 2))
                return
            } catch (e) {}
        }
        btnH = 64; btnX = width - 16; btnY = 16
    }
    onWidthChanged: place()
    onHeightChanged: place()
    // A tapped square goes on or off (word "" = all off). 0.44.0: several tags in every group, not only icons.
    function pick(word) {
        if (!canPick) return
        var k = Math.min(tab, setN - 1), w = String(word).toLowerCase(), now = curWords, h = had[k] || [], l
        if (w === "") l = []
        else l = now.indexOf(w) >= 0 ? now.filter(function(x) { return x !== w }) : now.concat([w])
        var same = l.length === h.length && l.every(function(x) { return h.indexOf(x) >= 0 })
        var p = {}
        for (var i in picks) if (Number(i) !== k) p[i] = picks[i]
        if (!same) p[k] = l
        picks = p
    }
    // What Save sends: each tag that goes on or off.
    readonly property var changes: {
        var out = []
        for (var i in picks) {
            var k = Number(i), l = picks[i], h = had[k] || []
            for (var a = 0; a < l.length; a++) if (h.indexOf(l[a]) < 0) out.push({ set: k, word: l[a], on: true })
            for (var b = 0; b < h.length; b++) if (l.indexOf(h[b]) < 0) out.push({ set: k, word: h[b], on: false })
        }
        return out
    }
    readonly property string changeText: changes.map(function(c) { return root.ccChipLabel(tgt.path || "", c) }).join(", ")
    function save() {
        if (changes.length === 0 || root.ccChipBusy) return
        var l = changes
        picks = {}
        open = false
        root.ccChipSave(info, l)
    }
    onTabChanged: refresh()
    // 0.19.18: refreshed when something it shows changes (Track Info's track data, rekordbox answers, the
    // decks' tracks; new comments via ccRefreshChips), not every 0.5 s. A few looks while Track Info opens
    // (its parts settle; a few more while its close button isn't found); 0.21.16: then nothing runs.
    function kick() { if (bar.visible) kickTimer.restart() }
    Timer { id: kickTimer; interval: 80; onTriggered: if (bar.visible) bar.refresh() }
    property int looks: 0
    Timer {
        id: safetyTimer
        interval: bar.looks < 3 ? 350 : 1000; repeat: true; triggeredOnStart: true
        running: bar.visible && (bar.looks < 4 || (bar.closeIt === null && bar.looks < 12))
        onTriggered: { bar.looks++; bar.refresh() }
    }
    property var tdObj: null
    property var tdConns: []
    function unwire() {
        for (var i = 0; i < tdConns.length; i++) { try { tdConns[i].s.disconnect(bar.kick) } catch (e) {} }
        tdConns = []
    }
    function wire() {
        unwire()
        var td = null
        try { td = info ? info.trackData : null } catch (e) {}
        tdObj = td
        if (!td) return
        var out = []
        try {
            for (var k in td) {
                if (k.length < 8 || k.slice(-7) !== "Changed") continue
                var sg = td[k]
                if (sg && typeof sg.connect === "function") { try { sg.connect(bar.kick); out.push({ s: sg }) } catch (e) {} }
            }
        } catch (e) {}
        tdConns = out
    }
    Connections {
        target: bar.info
        ignoreUnknownSignals: true
        function onTrackDataChanged() { bar.wire(); bar.kick() }
    }
    Connections {
        target: root
        function onCcRbRevChanged() { bar.kick() }
        function onCcDeckHexesChanged() { bar.kick() }
        function onCcDeckHexChanged() { bar.kick() }
    }
    Component.onCompleted: wire()
    Component.onDestruction: unwire()

    // The Colour button (swatch and "Colour"; while a pick waits: its countdown, then Undo).
    Row {
        id: btnRow
        visible: !bar.open
        spacing: 10
        x: bar.btnX - width
        y: bar.btnY
        Rectangle {
            id: undoBtn
            objectName: "ccUndoButton"
            visible: bar.pendHere
            width: 110; height: bar.btnH; radius: 10
            color: root.ccEoOn; border.width: 2; border.color: root.ccEoTeal
            Text { anchors.centerIn: parent; text: "Undo " + root.ccChipLeft; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoOnInk }
            MouseArea { anchors.fill: parent; onClicked: root.ccChipUndo() }
        }
        Rectangle {
            id: colourBtn
            objectName: "ccColourButton"
            width: btnInner.width + 28; height: bar.btnH; radius: 10
            color: root.ccEoBtn; border.width: 1; border.color: root.ccEoLine
            Row {
                id: btnInner
                anchors.centerIn: parent
                spacing: 10
                Repeater {
                    model: bar.cells
                    delegate: Item {
                        objectName: modelData.more > 0 ? "ccColourMore" : modelData.ic !== "" ? "ccColourIcon" + modelData.k + "_" + modelData.ic : "ccColourSwatch" + (bar.setN < 2 || bar.rbOnly ? "" : modelData.k)
                        readonly property var cols: modelData.cols || []
                        anchors.verticalCenter: parent.verticalCenter
                        height: bar.btnH - 20
                        width: modelData.more > 0 ? moreText.implicitWidth : modelData.ic !== "" ? 36 : bar.setN < 2 || bar.rbOnly ? height : (bar.swatchN > 3 ? 20 : 36)
                        CcSwatch { anchors.fill: parent; visible: modelData.ic === "" && modelData.more === 0; none: root.ccEoBack; cols: parent.cols }
                        CcRowIcon { anchors.centerIn: parent; width: 36; height: 36; visible: modelData.ic !== ""; r: root; icon: modelData.ic; ink: "#" + modelData.h }
                        Text { id: moreText; anchors.centerIn: parent; visible: modelData.more > 0; text: "+" + modelData.more; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoLabel }
                    }
                }
                Text {
                    anchors.verticalCenter: parent.verticalCenter
                    font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoText
                    text: root.ccChipBusy ? "Saving…" : bar.rbRules ? "Read-only · rekordbox" : bar.rbMode ? (bar.rbName || "No colour") + " · rekordbox" : "Tags"
                }
            }
            MouseArea {
                anchors.fill: parent
                onClicked: {
                    bar.refresh()
                    if (bar.rbRules) root.ccChipSay("This track came from rekordbox, so it's read-only: change its comment in rekordbox and export the stick again", false)
                    else if (bar.rbMode) root.ccChipSay("This stick's colours come from rekordbox: change the colour in rekordbox and export the stick again", false)
                    if (root.ccPairPick !== null) bar.onPairs = true   // song 1 waits for this one
                    bar.open = true
                }
            }
        }
    }
    // The last result, for a few seconds at the top of Track Info. It takes no touches.
    Rectangle {
        visible: !bar.open && root.ccChipMsg !== ""
        width: Math.min(bar.width - 32, msgText.implicitWidth + 24)
        height: msgText.height + 16
        radius: 10
        x: (bar.width - width) / 2
        y: bar.btnY < bar.height / 2 ? bar.btnY + bar.btnH + 10 : 12
        color: root.ccEoPanel; border.width: 1; border.color: root.ccEoEdge
        Text {
            id: msgText
            anchors.centerIn: parent
            width: Math.min(implicitWidth, bar.width - 56)
            wrapMode: Text.WordWrap
            font.pixelSize: 16
            font.family: root.ccEoFont
            color: root.ccChipMsgBad ? "#ff9f8f" : root.ccEoText
            text: root.ccChipMsg
        }
    }

    // The grid: a dark backdrop over Track Info (a tap outside closes it) and large squares.
    Rectangle {
        id: shade
        objectName: "ccChipsGrid"
        anchors.fill: parent
        visible: bar.open
        color: "#b0000000"
        MouseArea { anchors.fill: parent; onClicked: bar.open = false }
        Rectangle {
            id: panel
            readonly property int tabsH: 80
            readonly property int footH: foot.visible ? 72 : 0
            // 0.30.0: more squares side by side (then smaller ones) when they'd push Save off the screen
            readonly property int n: (bar.myTags ? 0 : bar.model_.length) + 1
            readonly property int room: bar.height - 140 - tabsH - footH
            readonly property int cols: colsFor(n)
            readonly property int cell: cellFor(n)
            function colsFor(n) {
                var most = Math.min(n, Math.max(1, Math.floor((bar.width - 80) / 104))), c = Math.min(most, 5)
                while (c < most && Math.ceil(n / c) * 104 > room) c++
                return c
            }
            function cellFor(n) {
                var c = colsFor(n)
                return Math.max(64, Math.min(130, Math.floor(room / Math.ceil(n / c)) - 14, Math.floor((bar.width - 80) / c) - 14))
            }
            // 0.47.0: one height for all tabs, the tallest group's
            readonly property int most: {
                var h = 0
                for (var k = 0; bar.open && !bar.rbMode && k < bar.setN; k++) {
                    var sys = bar.look.sys[k], m = sys === "mytag" || sys === "genre" ? 0 : root.ccChipModelOf(k, bar.look).length + 1
                    if (m > 0) h = Math.max(h, Math.ceil(m / colsFor(m)) * (cellFor(m) + 14) - 14)
                }
                return h
            }
            anchors.centerIn: parent
            readonly property Item page: bar.onPairs ? pairsHere : bar.rbMode ? rbPage : bar.myTags ? mtPage : grid
            width: Math.max(page.width, tabs.width, foot.visible ? Math.min(bar.width - 80, 560) : 0) + 40
            height: Math.max(page.height + footH, most + (bar.canPick ? 72 : 0)) + head.height + tabsH + 50
            radius: 16
            gradient: Gradient {
                GradientStop { position: 0; color: root.ccEoPanelTop }
                GradientStop { position: 1; color: root.ccEoBack }
            }
            border.width: 1; border.color: root.ccEoEdge
            MouseArea { anchors.fill: parent }   // taps between squares don't close it
            Text {
                id: head
                anchors { top: parent.top; topMargin: 16; left: parent.left; leftMargin: 20; right: parent.right; rightMargin: 20 }
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.WordWrap
                font.pixelSize: 18
                font.bold: bar.tgt.ok || bar.onPairs
                font.family: root.ccEoFont
                color: bar.tgt.ok || bar.onPairs ? root.ccEoText : "#ff9f8f"
                text: bar.onPairs ? pairsHere.title : bar.tgt.ok ? (bar.rbMode ? "Colour for this track" : bar.genres ? "Genre of this track" : bar.myTags ? "rekordbox My Tags on this track" : bar.iconTab ? "Icons for this track" : "Tags for this track") : String(bar.tgt.why || "")
            }
            CcGlyph { visible: bar.onPairs && pairsHere.tick; x: Math.round((panel.width + head.contentWidth) / 2) + 8; anchors.verticalCenter: head.verticalCenter; width: 20; height: 20; kind: "check"; ink: root.ccEoText }
            CcBtn { objectName: "ccPrUndoHere"; visible: bar.onPairs && pairsHere.undoOn; z: 1; anchors { top: parent.top; topMargin: 12; right: parent.right; rightMargin: 20 } width: 110; r: root; label: "Undo"; onTapped: pairsHere.undo() }
            // 2+ colour sets: a tab per set; a pick changes that set's colour only.
            Row {
                id: tabs
                objectName: "ccChipsTabs"
                anchors { top: head.bottom; topMargin: 14; horizontalCenter: parent.horizontalCenter }
                spacing: 10
                Repeater {
                    model: bar.setN
                    delegate: Rectangle {
                        objectName: "ccChipsTab" + index
                        readonly property bool on: bar.tab === index && !bar.onPairs
                        // 0.21.16: the track's colour, or its icons (2 at most, then "+N"), 32 px (was a 16 px square)
                        readonly property bool isIc: ((bar.look.iconMask >> index) & 1) === 1
                        readonly property var chosen: bar.picks[index]   // 0.30.0: what was tapped, before it's saved
                        readonly property var ics: !isIc ? [] : chosen === undefined ? bar.curIcons[index] || [] : chosen.map(function(w) { return bar.chipOf(index, w) }).filter(function(m) { return !!m && m.icon !== "" }).map(function(m) { return { ic: m.icon, h: m.hex } })
                        readonly property var cols: {
                            if (isIc) return []
                            if (chosen === undefined) return bar.curCols[index] || []
                            return root.ccChipModelOf(index, bar.look).filter(function(m) { return chosen.indexOf(m.word.toLowerCase()) >= 0 }).map(function(m) { return m.hex })
                        }
                        width: Math.min(Math.floor((bar.width - 80 - pairsTab.width) / bar.setN) - 10, 270, Math.max(130, tabMark.width + tabText.implicitWidth + 38)); height: 64; radius: 10   // 6 groups fit
                        color: on ? root.ccEoOn : root.ccEoBtn
                        border.width: on ? 2 : 1; border.color: on ? root.ccEoTeal : root.ccEoLine
                        Row {
                            id: tabMark
                            x: 12; anchors.verticalCenter: parent.verticalCenter
                            spacing: 6
                            CcSwatch { visible: !tabMark.parent.isIc; width: 32; height: 32; cols: tabMark.parent.cols }
                            Repeater {
                                model: Math.min(2, tabMark.parent.ics.length)
                                delegate: CcRowIcon {
                                    readonly property var it: tabMark.parent.ics[index] || null
                                    objectName: "ccTabIcon" + index
                                    width: 32; height: 32; r: root; icon: it ? it.ic : ""; ink: it ? "#" + it.h : "#ffffff"
                                }
                            }
                            Text { visible: tabMark.parent.ics.length > 2; anchors.verticalCenter: parent.verticalCenter; text: "+" + (tabMark.parent.ics.length - 2); font.family: root.ccEoFont; font.pixelSize: 18; font.bold: true; color: root.ccEoLabel }
                        }
                        Text {
                            id: tabText
                            x: tabMark.width > 0 ? 12 + tabMark.width + 10 : 16; anchors.verticalCenter: parent.verticalCenter; width: Math.min(implicitWidth, parent.width - x - 12); elide: Text.ElideRight
                            text: bar.look.names[index] || ""
                            font.family: root.ccEoFont; font.pixelSize: 20; font.bold: parent.on
                            color: parent.on ? root.ccEoOnInk : root.ccEoText
                        }
                        MouseArea { anchors.fill: parent; onClicked: { bar.onPairs = false; bar.tab = index } }
                    }
                }
                Rectangle {
                    id: pairsTab
                    objectName: "ccChipsTabPairs"
                    width: 130; height: 64; radius: 10
                    color: bar.onPairs ? root.ccEoOn : root.ccEoBtn
                    border.width: bar.onPairs ? 2 : 1; border.color: bar.onPairs ? root.ccEoTeal : root.ccEoLine
                    CcGlyph { x: 16; anchors.verticalCenter: parent.verticalCenter; width: 24; height: 24; kind: "arrow"; ink: root.ccEoText }
                    Text { x: 52; anchors.verticalCenter: parent.verticalCenter; text: "Pairs"; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: bar.onPairs; color: bar.onPairs ? root.ccEoOnInk : root.ccEoText }
                    MouseArea { anchors.fill: parent; onClicked: bar.onPairs = true }
                }
            }
            CcPairs {   // 0.24.0
                id: pairsHere
                objectName: "ccPairsHere"
                anchors { top: tabs.bottom; topMargin: 16; horizontalCenter: parent.horizontalCenter }
                width: Math.min(bar.width - 80, 860)
                visible: active
                r: root; host: "info"; active: bar.open && bar.onPairs; maxH: Math.max(180, bar.height - head.height - panel.tabsH - 80 - panel.footH)
                onClosed: bar.open = false
            }
            Text {   // a track from rekordbox: why its colours can't be changed here
                id: rbPage
                objectName: "ccChipsRb"
                visible: bar.rbTab
                anchors { top: tabs.bottom; topMargin: 16; horizontalCenter: parent.horizontalCenter }
                width: Math.min(bar.width - 80, 620); topPadding: 16; bottomPadding: 16
                horizontalAlignment: Text.AlignHCenter; wrapMode: Text.Wrap
                text: bar.rbRules ? "This track came from rekordbox, so it's read-only. Change its comment in rekordbox and export the stick again." : "This stick's colours come from rekordbox. Change the colour in rekordbox and export the stick again."
                font.family: root.ccEoFont; font.pixelSize: 19; color: root.ccEoText
            }
            // 0.22.0: a My Tags group only shows what the track has: nothing here can be tapped.
            Column {
                id: mtPage
                objectName: "ccChipsMyTags"
                visible: bar.myTags && !bar.onPairs && !bar.rbMode
                anchors { top: tabs.bottom; topMargin: 16; horizontalCenter: parent.horizontalCenter }
                width: Math.min(bar.width - 80, 520)
                spacing: 12
                Repeater {
                    model: bar.myTags ? bar.model_.filter(function(m) { return bar.curWords.indexOf(m.word.toLowerCase()) >= 0 }) : []
                    delegate: Item {
                        objectName: "ccChipsMyTag_" + modelData.word
                        width: mtPage.width; height: 48
                        Rectangle { visible: !bar.iconTab; width: 48; height: 48; radius: 8; color: "#" + modelData.hex; border.width: 1; border.color: "#9a9aa0" }
                        CcIcon { visible: bar.iconTab && modelData.icon !== ""; width: 48; height: 48; r: root; icon: modelData.icon; ink: "#" + modelData.hex }
                        Text { x: 62; width: parent.width - 62; height: 48; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight; text: modelData.word; font.family: root.ccEoFont; font.pixelSize: 24; font.bold: true; color: root.ccEoText }
                    }
                }
                Text { visible: bar.curWords.length === 0; text: !bar.genres ? "This track has none of this group's tags." : bar.genre === "" ? "This track has no genre filled in." : bar.genre + " has no " + (bar.iconTab ? "icon" : "colour") + " yet. Give it one with the Track Tags tile in the Control Center, under Tags."; width: mtPage.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; font.family: root.ccEoFont; font.pixelSize: 20; color: root.ccEoText }
                Text { width: parent.width; wrapMode: Text.Wrap; text: bar.genres ? "The deck only reads the genre here." : "rekordbox My Tags are read-only. Change them in rekordbox."; font.family: root.ccEoFont; font.pixelSize: 18; color: root.ccEoLabel }
            }
            Grid {
                id: grid
                visible: !bar.myTags && !bar.onPairs && !bar.rbMode
                anchors { top: tabs.bottom; topMargin: 16; horizontalCenter: parent.horizontalCenter }
                columns: panel.cols
                spacing: 14
                Repeater {
                    model: bar.model_
                    delegate: Rectangle {
                        readonly property bool cur: bar.curWords.indexOf(String(modelData.word).toLowerCase()) >= 0
                        readonly property bool hadIt: (bar.had[Math.min(bar.tab, bar.setN - 1)] || []).indexOf(String(modelData.word).toLowerCase()) >= 0
                        width: panel.cell; height: panel.cell
                        radius: 12
                        color: bar.iconTab ? "#1a222d" : "#" + modelData.hex
                        // 0.21.0: an icon group's square shows its icon in its colour
                        CcIcon {
                            visible: bar.iconTab && modelData.icon !== ""
                            anchors.centerIn: parent; anchors.verticalCenterOffset: -12
                            width: Math.round(panel.cell * 0.42); height: width
                            r: root; icon: modelData.icon || ""; ink: "#" + modelData.hex
                        }
                        opacity: bar.tgt.ok ? 1 : 0.35
                        border.width: cur ? 5 : 0
                        border.color: "#ffffff"
                        CcDash { ink: "#ffffff"; stroke: 3; visible: !parent.cur && parent.hadIt; anchors.fill: parent }   // what the track has now
                        Text {
                            anchors.centerIn: parent; anchors.verticalCenterOffset: panel.cell < 90 ? -10 : 0
                            visible: parent.cur && !bar.iconTab
                            text: "✓"
                            font.pixelSize: Math.min(44, Math.round(panel.cell * 0.4))
                            font.bold: true
                            color: wordText.color
                        }
                        Text {
                            id: wordText
                            anchors { horizontalCenter: parent.horizontalCenter; bottom: parent.bottom; bottomMargin: 8 }
                            width: parent.width - 10
                            horizontalAlignment: Text.AlignHCenter
                            elide: Text.ElideRight
                            text: modelData.label
                            font.family: root.ccEoFont; font.pixelSize: 17
                            font.bold: parent.cur
                            color: {
                                if (bar.iconTab) return "#ffffff"
                                var h = modelData.hex
                                var l = 0.299 * parseInt(h.substr(0, 2), 16) + 0.587 * parseInt(h.substr(2, 2), 16) + 0.114 * parseInt(h.substr(4, 2), 16)
                                return l > 150 ? "#000000" : "#ffffff"
                            }
                        }
                        // the tick of an icon that's on
                        Rectangle {
                            visible: bar.iconTab && parent.cur
                            x: parent.width - width - 6; y: 6; width: 30; height: 30; radius: 15
                            color: root.ccEoTeal
                            Text { anchors.centerIn: parent; text: "✓"; font.pixelSize: 20; font.bold: true; color: "#0b0f15" }
                        }
                        MouseArea { anchors.fill: parent; onClicked: bar.pick(modelData.word) }
                    }
                }
                Rectangle {
                    objectName: "ccChipsNone"
                    width: panel.cell; height: panel.cell
                    radius: 12
                    color: root.ccEoBtn
                    opacity: bar.tgt.ok ? 1 : 0.35
                    border.width: bar.curWords.length === 0 ? 5 : 1
                    border.color: bar.curWords.length === 0 ? "#ffffff" : root.ccEoLine
                    CcDash { ink: "#ffffff"; stroke: 3; visible: bar.curWords.length > 0 && (bar.had[Math.min(bar.tab, bar.setN - 1)] || []).length === 0; anchors.fill: parent }
                    // 0.21.0: on an icon tab, "none" takes every icon of the group off
                    CcGlyph { anchors.centerIn: parent; anchors.verticalCenterOffset: -10; width: 34; height: 34; stroke: 4; ink: root.ccEoText }
                    Text {
                        anchors { horizontalCenter: parent.horizontalCenter; bottom: parent.bottom; bottomMargin: 8 }
                        text: "none"; font.family: root.ccEoFont; font.pixelSize: 17; color: root.ccEoLabel
                    }
                    MouseArea { anchors.fill: parent; onClicked: bar.pick("") }
                }
            }
            // 0.30.0: what isn't saved yet, Cancel and Save. On the Pairs tab (its own Save saves the pair) only while
            // a colour waits.
            Item {
                id: foot
                objectName: "ccChipsFoot"
                visible: bar.canPick && (bar.dirty || !bar.onPairs && !bar.myTags)
                anchors { left: parent.left; right: parent.right; bottom: parent.bottom; leftMargin: 20; rightMargin: 20; bottomMargin: 14 }
                height: 56
                Rectangle { y: -10; width: parent.width; height: 1; color: root.ccEoLine }
                Text {
                    objectName: "ccChipsFootText"
                    width: footBtns.x - 16; height: parent.height
                    verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap; maximumLineCount: 2; elide: Text.ElideRight; textFormat: Text.PlainText
                    font.family: root.ccEoFont; font.pixelSize: 17
                    color: bar.dirty ? "#ffd60a" : root.ccEoLabel
                    text: bar.dirty ? "Not saved yet: " + bar.changeText : bar.iconTab ? "Tap what fits this song, then Save" : "Tap what fits this song, then Save"
                }
                Row {
                    id: footBtns
                    anchors.right: parent.right
                    spacing: 12
                    CcBtn { objectName: "ccChipsCancel"; width: 120; r: root; label: "Cancel"; onTapped: bar.open = false }
                    CcBtn { objectName: "ccChipsSave"; width: bar.onPairs ? 160 : 120; r: root; label: bar.onPairs ? "Save tags" : "Save"; on: !off; off: !bar.dirty || root.ccChipBusy; onTapped: bar.save() }
                }
            }
        }
    }
}
