import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// 0.30.0: from the Tags button in Engine's search: ticked tags go into Engine's own search field ("#peak #vocal"),
// which only finds songs that have them all. Words the DJ typed there stay.
// 0.49.0: a row per group, low and wide so that the songs above stay in view; every tap searches at once; each tag
// shows how many songs are left with it.
Item {
    id: tf
    objectName: "ccTagFind"
    property var look: null
    property string before: ""      // the search text when it opened
    anchors.fill: parent
    z: 3000
    // Every tag that can be ticked, by group: {id, label, hex, icon, words: [as written], genre}.
    readonly property var groups: {
        var out = [], lk = look
        for (var k = 0; lk && k < lk.setN; k++) {
            var l = lk.chips[k].map(function(c, i) {
                return { id: k + ":" + i, label: c.label, hex: c.hex, icon: (lk.iconMask >> k) & 1 ? c.icon : "",
                         words: root.ccTagText(c.word, lk.sys[k]).split(/\s+/), genre: lk.sys[k] === "genre" }
            })
            if (l.length > 0) out.push({ name: lk.names[k], tags: l })
        }
        return out
    }
    property var ticked: ({})
    property string rest: ""        // what else is in the search field
    function chosen() {
        var out = []
        for (var g = 0; g < groups.length; g++) for (var i = 0; i < groups[g].tags.length; i++) if (ticked[groups[g].tags[i].id]) out.push(groups[g].tags[i])
        return out
    }
    readonly property int n: { var t = ticked, c = 0; for (var k in t) c++; return c }
    function tap(id) {
        var t = {}
        for (var k in ticked) if (k !== id) t[k] = true
        if (!ticked[id]) t[id] = true
        ticked = t
        go()
    }
    function go() {
        var l = chosen(), w = rest === "" ? [] : [rest], f = []
        l.forEach(function(t) {
            t.words.forEach(function(x) { if (w.indexOf(x) < 0) w.push(x) })
            var y = t.genre ? "genre" : "comment"
            if (f.indexOf(y) < 0) f.push(y)
        })
        // how each tag begins: as long as one of them is in the search field, its field stays ticked
        var firsts = { comment: [], genre: [] }
        groups.forEach(function(g) { g.tags.forEach(function(t) { firsts[t.genre ? "genre" : "comment"].push(t.words[0].toLowerCase()) }) })
        root.ccTagsPut(w.join(" "), f, firsts)
        count(w.join(" ").split(/\s+/).filter(function(x) { return x !== "" }))
    }
    // ---- song counts, of what Engine searches: all songs of the chosen stick, or the playlist chosen in the search bar. The
    // length of Engine's own list has to fit; when it doesn't (one of Engine's filters is on), no numbers are shown.
    property var cands: []          // what it can be: {hits, tags: [one per tag, in the order of flat]}
    property int pick: 0            // which of them; -1 none fits
    property int asked: 0
    readonly property var nums: pick >= 0 && pick < cands.length ? cands[pick] : null
    readonly property var flat: { var l = []; groups.forEach(function(g) { l = l.concat(g.tags) }); return l }
    readonly property var at: { var o = {}; flat.forEach(function(t, i) { o[t.id] = i }); return o }
    function count(words) {
        var mine = ++asked, need = []
        fits.stop()
        flat.forEach(function(t) { var y = t.genre ? "genre" : "comment"; if (need.indexOf(y) < 0) need.push(y) })
        root.ccTagsCount(words, need, flat.map(function(t) { return t.words }), function(l) {
            if (mine !== tf.asked) return
            if (l.length !== tf.cands.length) tf.pick = 0
            tf.cands = l
            fits.last = -1; fits.tries = 0
            if (l.length > 0) fits.restart()
        })
    }
    function fit(rows) {
        var off = function(i) { return Math.abs(cands[i].hits - rows) }, most = Math.max(2, Math.round(rows * 0.02)), best = -1
        if (pick >= 0 && pick < cands.length && off(pick) <= most) return
        for (var i = 0; i < cands.length; i++) if (off(i) <= most && (best < 0 || off(i) < off(best))) best = i
        pick = best
    }
    Timer {   // once Engine's list has the same length twice in a row; one that doesn't fit may still be the list from before
        id: fits
        property int last: -1
        property int tries: 0
        interval: 250; repeat: true
        onTriggered: {
            var r = root.ccTagsRows()
            if (r >= 0 && r === last) { tf.fit(r); if (tf.pick >= 0) { stop(); return } }
            last = r
            if (++tries >= 20) stop()
        }
    }
    // The tags that are in the search field already are ticked.
    Component.onCompleted: {
        var ws = before.split(/\s+/).filter(function(x) { return x !== "" }), low = ws.map(function(x) { return x.toLowerCase() }), t = {}, used = {}
        groups.forEach(function(g) {
            g.tags.forEach(function(c) {
                var at = c.words.map(function(x) { return low.indexOf(x.toLowerCase()) })
                if (at.some(function(i) { return i < 0 })) return
                t[c.id] = true
                at.forEach(function(i) { used[i] = true })
            })
        })
        ticked = t
        rest = ws.filter(function(x, i) { return !used[i] }).join(" ")
        count(ws)
    }
    MouseArea { objectName: "ccTagFindOut"; x: -4000; y: -4000; width: tf.width + 8000; height: tf.height + 8000; onClicked: root.ccTagsDone() }
    Item {   // the screen as read: turned with the clock, centred on the host (as in CcPop)
        id: scr
        readonly property bool side: Math.abs(root.ccPopTurn % 180) === 90
        anchors.centerIn: parent
        width: side ? tf.height : tf.width
        height: side ? tf.width : tf.height
        rotation: root.ccPopTurn
        Rectangle {
            id: panel
            objectName: "ccTagFindPanel"
            anchors { horizontalCenter: parent.horizontalCenter; bottom: parent.bottom; bottomMargin: 20 }
            width: scr.width - 40
            height: flick.y + flick.height + 100
            radius: 16
            gradient: Gradient {
                GradientStop { position: 0; color: root.ccEoPanelTop }
                GradientStop { position: 1; color: root.ccEoBack }
            }
            border.width: 1; border.color: root.ccEoEdge
            MouseArea { anchors.fill: parent }
            Rectangle {
                id: wait
                objectName: "ccTagFindWait"
                visible: root.ccL.ccWaiting > 0
                x: 24; y: 18; width: parent.width - 48; height: waitText.height + 20; radius: 10; color: "#33ffb020"; border.width: 1; border.color: "#ffb020"
                Text { id: waitText; x: 18; y: 10; width: parent.width - 36; wrapMode: Text.Wrap; font.family: root.ccEoFont; font.pixelSize: 17; color: "#ffd98a"
                    text: root.ccL.ccWaiting + (root.ccL.ccWaiting === 1 ? " song you just changed isn't" : " songs you just changed aren't") + " found by its new tag yet. Take the stick out and put it back in first, when nothing plays from it." }
            }
            Flickable {
                id: flick
                x: 24; y: wait.visible ? wait.y + wait.height + 12 : 18
                width: parent.width - 30
                height: Math.min(groupsCol.height, scr.height - 240 - y - 100)   // the search bar and two songs stay in view
                contentHeight: groupsCol.height
                clip: true; boundsBehavior: Flickable.StopAtBounds
                CcScroll { parent: flick; anchors.fill: parent; r: root; of: flick }
                Column {
                    id: groupsCol
                    width: flick.width - 18; spacing: 10
                    property real nameW: 0   // the longest name, so that all tags begin at the same place
                    Repeater {
                        model: tf.groups
                        delegate: Item {
                            id: grp
                            readonly property var tags: modelData.tags
                            width: groupsCol.width; height: tagFlow.height
                            Text {
                                id: nameText
                                visible: tf.groups.length > 1
                                width: groupsCol.nameW; height: 56; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight
                                text: modelData.name; textFormat: Text.PlainText; font.family: root.ccEoFont; font.pixelSize: 19; color: root.ccEoLabel
                                onImplicitWidthChanged: groupsCol.nameW = Math.max(groupsCol.nameW, Math.min(180, Math.ceil(implicitWidth) + 1))
                            }
                            Flow {
                                id: tagFlow
                                x: tf.groups.length > 1 ? groupsCol.nameW + 20 : 0; width: parent.width - x; spacing: 10
                                Repeater {
                                    model: grp.tags
                                    delegate: Rectangle {
                                        id: chip
                                        objectName: "ccTagFind_" + modelData.label
                                        readonly property bool on: tf.ticked[modelData.id] === true
                                        readonly property int songs: tf.nums ? tf.nums.tags[tf.at[modelData.id]] : -1   // -1: not known
                                        width: Math.min(tagFlow.width, chRow.width + 32); height: 56; radius: 10
                                        opacity: songs === 0 && !on ? 0.35 : 1
                                        color: on ? root.ccEoOn : root.ccEoBtn
                                        border.width: on ? 2 : 1; border.color: on ? "#ffffff" : root.ccEoLine
                                        Row {
                                            id: chRow
                                            anchors.centerIn: parent; spacing: 10
                                            Rectangle { visible: modelData.icon === ""; anchors.verticalCenter: parent.verticalCenter; width: 24; height: 24; radius: 6; color: "#" + modelData.hex; border.width: 1; border.color: "#9a9aa0" }
                                            CcRowIcon { visible: modelData.icon !== ""; anchors.verticalCenter: parent.verticalCenter; width: 30; height: 30; r: root; icon: modelData.icon; ink: "#" + modelData.hex }
                                            Text { anchors.verticalCenter: parent.verticalCenter; width: Math.min(implicitWidth, tagFlow.width - 190); elide: Text.ElideRight; text: modelData.label; textFormat: Text.PlainText; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: chip.on ? root.ccEoOnInk : root.ccEoText }
                                            // as wide as the check, or as the number before: tags don't jump to another line while numbers change
                                            Item {
                                                anchors.verticalCenter: parent.verticalCenter; height: 24
                                                property real most: 20
                                                width: most
                                                Text { objectName: "ccTagFindLeft"; visible: !chip.on; height: parent.height; verticalAlignment: Text.AlignVCenter; text: chip.songs < 0 ? "" : chip.songs; font.family: root.ccEoFont; font.pixelSize: 18; color: root.ccEoLabel
                                                    onImplicitWidthChanged: parent.most = Math.max(parent.most, Math.ceil(implicitWidth)) }
                                                CcGlyph { visible: chip.on; anchors.verticalCenter: parent.verticalCenter; width: 20; height: 20; kind: "check"; ink: root.ccEoOnInk }
                                            }
                                        }
                                        MouseArea { anchors.fill: parent; onClicked: tf.tap(modelData.id) }
                                    }
                                }
                            }
                        }
                    }
                }
            }
            Item {
                anchors { left: parent.left; right: parent.right; bottom: parent.bottom; leftMargin: 24; rightMargin: 24; bottomMargin: 18 }
                height: 56
                Rectangle { y: -14; width: parent.width; height: 1; color: root.ccEoLine }
                Text {
                    objectName: "ccTagFindNote"
                    width: btns.x - 16; height: parent.height; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight; textFormat: Text.PlainText
                    text: {
                        var t = tf.ticked, l = tf.chosen().map(function(x) { return x.label })
                        if (l.length === 0) return "Tap one or more tags"
                        return l.join(" + ") + ": " + (tf.nums ? tf.nums.hits + (tf.nums.hits === 1 ? " song" : " songs") : l.length === 1 ? "songs with this tag" : l.length === 2 ? "songs with both" : "songs with all " + l.length)
                    }
                    font.family: root.ccEoFont; font.pixelSize: 20; color: root.ccEoText
                }
                Row {
                    id: btns
                    anchors.right: parent.right; spacing: 12
                    CcBtn { objectName: "ccTagFindClear"; r: root; label: "Clear"; off: tf.n === 0; onTapped: { tf.ticked = {}; tf.go() } }
                    CcBtn { objectName: "ccTagFindGo"; r: root; label: "Done"; on: true; onTapped: root.ccTagsDone() }
                }
            }
        }
    }
}
