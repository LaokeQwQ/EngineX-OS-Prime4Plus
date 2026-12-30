import QtQuick 2.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0

// ---------------------------------------------------------------- Song pairs (0.24.0)
// All pages of the pairs, used twice: in the Colours pop-up (host "pop") and in Track Info's Colour pop-up (host
// "info", without Options). Everything is kept by the helper (POST /deck/pairs): Engine throws clocks and their
// pop-ups away when the view changes, so a page only holds what it shows.
Column {
    id: pp
    property var r: null
    property string host: "pop"
    property bool active: false
    property real maxH: 600
    property string page: ""          // new, pair, how, detail, artist, options, more, ways, way, icon, colour, words, ask, all, detect, look; Track Info: list, picked
    readonly property real room: flick.room   // for the page itself ("flick" means something else inside a ListView)
    property bool busy: false
    property string msg: ""
    property bool msgBad: false
    // a new pair
    property var sel: null            // the song selected in the track list
    property var last: []             // the last songs played
    property var a: null
    property var b: null
    property var chk: null            // may these two be a pair: {can, n} or {why, drives}
    // the pair on screen
    property var view: null
    property bool fresh: false        // just saved here
    property string openDrive: ""     // its stick: told when we leave the page
    property var gone: null           // just removed, Undo offered: {drive}
    property int side: 1              // artist page: the comment it is for
    property var names: []            // ... the names tapped
    property string artist: ""
    // 0.25.0: a detail of the pair being chosen: {kind: len, place or note, side: whose comment, song, leave, len: seconds}
    property var det: null
    property string detTab: ""
    property string detVal: ""
    // options
    property var opt: null
    property var ask: null            // a word that some pairs have: change those too?
    property string from: ""          // "all": the pair was opened there, so we go back to it
    property var all: null            // the pairs on the stick
    property string allSort: "az"
    property real allY: 0
    property var found: null          // Detect: what it counted
    property var lk: null             // ... the one looked at
    property real lkPick: 0           // ... which song it is
    property string drive: ""
    property string waysBack: "options"
    property var way: null            // the own way being made or changed: {id, name, icon, color}
    property bool wayHex: false       // its colour was chosen, so a new icon keeps it
    property real hue: 0
    property real sat: 1
    property real lig: 0.5
    // Track Info
    property var song: null           // {path, uri, deck, trackId}
    property string songKey: ""
    property string songWhy: ""       // the track isn't known
    property var me: null             // the song as the helper knows it
    property var list: []
    spacing: 12

    readonly property string title: {
        if (page === "pair") return fresh ? "Pair saved" : "Change pair"
        if (page === "artist") return "Artist of " + artOf.title
        if (page === "detail") return !det ? "" : det.kind === "len" ? "How long do you mix?" : det.kind === "note" ? "Own note for " + det.title : (det.leave ? "Leave " : "Start ") + det.title + " at"
        if (page === "all") return "All pairs" + (all ? " · " + all.count : "")
        if (page === "look") return !lk ? "Detect" : ({ "new": "New pair in a comment", changed: "Changed in a comment", missing: "Missing from a comment", renamed: "Renamed song", gone: "Song not on this stick" })[lk.group] + " · " + lk.i + " of " + lk.of
        if (page === "way") return way && way.id ? "Change way to mix" : "New way to mix"
        return ({ "new": "New pair", picked: "New pair", how: "How do you mix these two?", options: "Options", more: "More options", ways: "Ways to mix", words: "Words", ask: "Words", detect: "Detect",
                  icon: "Choose an icon", colour: "Colour", list: "Pairs of this song" })[page] || "Pairs"
    }
    readonly property bool tick: page === "pair" && fresh
    readonly property bool undoOn: !busy && (page === "pair" ? !!view && view.undo === true : page === "detect" ? !!found && found.undo === true : page === "look" ? !!lk && lk.undo === true : (page === "new" || page === "list" || page === "all") && gone !== null)
    readonly property var artOf: view && view.songs && view.songs[side - 1] && view.songs[side - 1].art ? view.songs[side - 1].art : ({ title: "", now: "", people: [], full: "" })
    readonly property var backs: ({ how: ["pair", "Pair"], detail: ["pair", "Pair"], words: ["options", "Options"], ask: ["words", "Words"], all: from === "new" ? ["new", "New pair"] : ["options", "Options"],
                                    detect: ["options", "Options"], look: ["detect", "Detect"], artist: ["pair", "Pair"], options: ["new", "New pair"], more: ["options", "Options"],
                                    ways: [waysBack, waysBack === "how" ? "How to mix" : "Options"], way: ["ways", "Ways to mix"], icon: ["way", "Way to mix"], colour: ["way", "Way to mix"] })

    function say(m, bad) { msg = String(m || ""); msgBad = bad === true }
    function send(o, ok) {
        busy = true
        r.ccRequest("POST", "/deck/pairs", JSON.stringify(o), function(txt) {
            pp.busy = false
            ok(JSON.parse(txt) || {})
        }, function(txt) {
            var e = ""
            try { e = String((JSON.parse(txt) || {}).error || "") } catch (x) {}
            pp.busy = false
            pp.say(e !== "" ? e : "The Track Tags helper didn't answer. Try again.", true)
        }, 35000)
    }
    function go(p) { say(""); page = p; flick.contentY = 0 }
    function fileOf(x) { return { path: String(x.file) } }
    function same(x, y) { return !!x && !!y && String(x.file).toLowerCase() === String(y.file).toLowerCase() }
    onActiveChanged: active ? start() : leave()
    function start() {
        a = null; b = null; chk = null; view = null; fresh = false; gone = null; me = null; list = []; way = null
        from = ""; all = null; found = null; lk = null; det = null; ask = null
        goneTimer.stop()
        if (host === "pop") { go("new"); load() } else { go("list"); loadSong(true) }
    }
    // The page goes away: what was changed is written now (and an error isn't lost with the page).
    function leave() {
        again.stop(); goneTimer.stop()
        var d = openDrive
        openDrive = ""; view = null; gone = null
        if (d !== "") r.ccPairDone(d)
    }
    // ---- a new pair ----
    function load() {
        send({ op: "page", decks: r.ccPlayNow(), sel: host === "pop" ? r.ccPairSel() : [] }, function(v) {
            pp.sel = v.sel || null
            pp.last = (v.last || []).filter(function(x) { return !pp.me || !pp.same(x, pp.me) })
            pp.drive = String(v.drive || "")
        })
    }
    function tap(x) {
        if (!x || x.why) return
        if (host === "info") b = same(b, x) ? null : x
        else if (same(a, x)) a = null
        else if (same(b, x)) b = null
        else if (!a) a = x
        else b = x
        check()
    }
    function check() {
        say(""); chk = null
        if (!a || !b) return
        var x = a, y = b
        send({ op: "check", a: fileOf(x), b: fileOf(y) }, function(v) { if (pp.a === x && pp.b === y) pp.chk = v })
    }
    function save() {
        if (!chk || !chk.can) return
        gone = null
        send({ op: "new", a: fileOf(a), b: fileOf(b) }, function(v) { pp.show(v, v.saved === true); pp.go("pair") })
    }
    function swap() { var x = a; a = b; b = x; check() }
    function pickList() {   // song 2 is found in the track list: song 1 is remembered by the helper
        var me_ = me
        send({ op: "pick", file: fileOf(me_) }, function(v) {
            pp.r.ccPairPick = v.pick || null
            pp.go("list")
            pp.r.ccChipSay("Close this, open Track Info on song 2 and tap Tags", false)
            pp.closed()
        })
    }
    function pickEnd() { r.ccPairPickEnd(); go("list"); a = null; b = null }
    signal closed()
    // ---- a pair ----
    function show(v, isNew) {
        view = v; fresh = isNew; openDrive = String(v.drive || "")
        looks = 0
        if (v.dirty) again.restart(); else again.stop()
    }
    function open(d, n) { gone = null; send({ op: "open", drive: d, n: n }, function(v) { pp.show(v, false); pp.go("pair") }) }
    function set(o, then) {
        if (!view) return
        o.op = o.op || "set"; o.drive = view.drive; o.n = view.n
        say("")
        send(o, function(v) { pp.show(v, pp.fresh); if (then) pp.go(then) })
    }
    // The comments are written a moment after the last tap: one look then, to show that it worked or why it didn't.
    property int looks: 0
    Timer {
        id: again
        interval: 2500
        onTriggered: {
            var v0 = pp.view
            if (!v0) return
            pp.looks++
            pp.r.ccRequest("POST", "/deck/pairs", JSON.stringify({ op: "state", drive: v0.drive, n: v0.n }), function(txt) {
                if (pp.view !== v0) return   // tapped again meanwhile
                pp.view = JSON.parse(txt)
                if (pp.view.dirty && pp.looks < 5) again.restart()
            }, function() {}, 35000)
        }
    }
    function undo() {
        var d = page === "pair" && view ? view.drive : (page === "detect" || page === "look" ? openDrive : gone ? gone.drive : "")
        if (d === "") return
        var from = page
        goneTimer.stop()
        send({ op: "undo", drive: d }, function(v) {
            pp.gone = null
            if (from === "detect" || from === "look") { pp.detect(); return }
            if (from === "all" || (from === "pair" && v.gone && pp.from !== "")) { again.stop(); pp.view = null; pp.allLoad(); return }
            if (from === "pair" && !v.gone) { pp.show(v, pp.fresh); return }
            if (from === "new" && !v.gone) { pp.show(v, false); pp.go("pair"); return }
            again.stop(); pp.view = null; pp.fresh = false
            if (pp.host === "info") { pp.go("list"); pp.loadSong(false) } else { pp.go("new"); pp.check() }
        })
    }
    function remove() {
        if (!view) return
        again.stop()
        send({ op: "remove", drive: view.drive, n: view.n }, function(v) {
            var nm = v.names || ["", ""], other = pp.me && nm[0] === pp.me.title ? nm[1] : nm[0]
            pp.view = null; pp.fresh = false; pp.a = null; pp.b = null; pp.chk = null
            if (pp.from !== "") pp.allLoad()
            pp.go(pp.host === "info" ? "list" : pp.from !== "" ? "all" : "new")
            pp.say(pp.host === "info" ? "Pair with " + other + " removed." : "The pair of " + nm[0] + " and " + nm[1] + " is removed.")
            pp.gone = { drive: String(v.drive) }
            goneTimer.restart()
            if (pp.host === "info") pp.loadSong(false)
        })
    }
    Timer { id: goneTimer; interval: 8000; onTriggered: { pp.gone = null; pp.say("") } }
    function done() {
        again.stop()
        var d = openDrive
        openDrive = ""
        r.ccPairDone(d)
        if (from !== "") { view = null; allLoad(); return }
        start()
    }
    // ---- 0.25.0: length, places and notes ----
    function detOpen(kind, side_, place) {
        var c = view.songs[side_ - 1] || {}, song = place ? view.songs[place.song - 1] || {} : c
        det = { kind: kind, side: side_, song: place ? place.song : side_, leave: !!place && place.leave === true, title: String(song.title || ""), len: Number(song.len) || 0 }
        detVal = String((kind === "len" ? view.len : kind === "note" ? c.note : place.at) || "")
        detTab = kind === "note" ? "own" : tabOf(kind, detVal)
        go("detail")
    }
    function tabOf(kind, v) {
        if (kind === "len") return v === "" || /^[0-9]+ bars$/.test(v) ? "bars" : /^[0-9]+ sec$/.test(v) ? "sec" : /^[0-9]+ bar loop$/.test(v) ? "loop" : "own"
        return v === "" || places.indexOf(v) >= 0 ? "place" : /^cue [1-8]$/.test(v) ? "cue" : /^loop [1-8]$/.test(v) ? "loop" : /^[0-9]+:[0-9][0-9]$/.test(v) ? "time" : "own"
    }
    readonly property var places: ["intro", "vocal", "break", "build", "drop 1", "drop 2", "drop 3", "outro"]
    function choices() {
        var l = [], i
        if (!det) return l
        if (det.kind === "len") {
            if (detTab === "bars") return ["4 bars", "8 bars", "16 bars", "32 bars"]
            if (detTab === "sec") return ["10 sec", "15 sec", "30 sec", "45 sec", "60 sec"]
            return detTab === "loop" ? ["1 bar loop", "2 bar loop", "4 bar loop", "8 bar loop"] : l
        }
        if (detTab === "place") return places
        if (detTab === "cue" || detTab === "loop") for (i = 1; i <= 8; i++) l.push(detTab + " " + i)
        return l
    }
    function detTo(t) {
        detTab = t
        var fits = tabOf(det.kind, detVal) === t && detVal !== ""
        if (!fits) detVal = ""
        if (t === "time" && !fits) secsPut(det.leave && det.len > 60 ? Math.floor((det.len - 60) / 10) * 10 : 0)
    }
    function secs() { var m = /^([0-9]+):([0-9][0-9])$/.exec(detVal); return m ? Number(m[1]) * 60 + Number(m[2]) : 0 }
    function secsPut(n) { n = Math.max(0, det.len > 0 ? Math.min(det.len, n) : n); detVal = Math.floor(n / 60) + ":" + (n % 60 < 10 ? "0" : "") + (n % 60) }
    function detType() {
        var k = det.kind
        r.ccType({ title: title, label: k === "note" ? "Note" : "Your words", text: detVal, placeholder: k === "note" ? "watch the vocal" : k === "len" ? "until the vocal ends" : "after the second vocal", max: k === "note" ? 100 : 40, done: function(t) { pp.detVal = String(t).trim() } })
    }
    function detSave(v) {
        var o = det.kind === "len" ? { len: v } : det.kind === "note" ? { side: det.side, note: v } : { side: det.song, at: v }
        set(o, "pair")
    }
    // The text of the pair in one comment, typed by the DJ.
    function textOpen(side_) {
        var c = view.songs[side_ - 1] || {}
        r.ccType({ title: "Text in " + c.title, label: "Text", text: String(c.mine || ""), placeholder: "", max: 200, ink: "#7dff9b",
                   extra: { label: "Back to standard text", tapped: function() { pp.textSet(side_, "") } },
                   done: function(t) { if (String(t).trim() !== String(c.mine || "")) pp.textSet(side_, String(t).trim()) } })
    }
    function textSet(side_, t) {
        var c = view ? view.songs[side_ - 1] || {} : {}
        if (t !== "" || c.own) set({ side: side_, text: t })
    }
    // ---- 0.25.0: words ----
    function wordType(w, short_) {
        r.ccType({ title: w.label + (short_ ? ", short" : ""), label: "Word", text: short_ ? w["short"] : w.full, placeholder: "", max: short_ ? 12 : 24, done: function(t) { pp.wordSet({ key: w.key, "short": short_, word: String(t).trim() }) } })
    }
    function wordSet(o) {
        say("")
        o.op = "word"; o.drive = opt.drive
        send(o, function(v) {
            pp.opt = v; pp.ask = v.ask || null
            pp.go(v.ask ? "ask" : "words")
            var l = v.words || [], k = o["short"] ? "short" : "full", same_ = ""
            for (var i = 0; i < 3 && i < l.length; i++) for (var j = 0; j < i; j++) if (String(l[i][k]).toLowerCase() === String(l[j][k]).toLowerCase()) same_ = l[i][k]
            if (!v.ask && same_ !== "" && ["into", "from", "with"].indexOf(o.key) >= 0) pp.say("“" + same_ + "” now stands for two directions, so the comment doesn't show which one. Your saved pairs still know it.")
        })
    }
    // ---- 0.25.0: all pairs ----
    function allOpen(where) { from = where; allY = 0; openDrive = opt && where === "options" ? opt.drive : drive; allLoad() }
    function allLoad() {
        var d = openDrive !== "" ? openDrive : all ? all.drive : drive
        send({ op: "all", drive: d, sort: allSort }, function(v) {
            pp.all = v; pp.openDrive = String(v.drive); var m = pp.msg
            if (pp.page !== "all") { pp.go("all"); pp.say(m) }
        })
    }
    // ---- 0.25.0: Detect ----
    function detect() {
        var d = opt ? opt.drive : drive
        found = null; lk = null; go("detect"); openDrive = d
        send({ op: "detect", drive: d }, function(v) { pp.found = v })
    }
    function counts() { send({ op: "counts", drive: openDrive }, function(v) { pp.found = v; pp.go("detect") }) }
    function lookAt(o) {
        o.drive = openDrive
        send(o, function(v) {
            pp.lkPick = 0
            if (v.look) { v.look.undo = v.undo; pp.lk = v.look; pp.go("look") }
            else { pp.lk = null; pp.found = v; pp.go("detect"); if (v.msg) pp.say(v.msg) }
        })
    }
    function lookDo(act) { var o = { op: "fix", item: lk.item, act: act }; if (lkPick > 0) o.choice = lkPick; lookAt(o) }
    function thousands(n) { return String(n).replace(/([0-9])(?=([0-9][0-9][0-9])+$)/g, "$1,") }
    function pairs_(n) { return thousands(n) + (n === 1 ? " pair" : " pairs") }
    function artOpen(i) {
        side = i
        var p = artOf.people || [], now = String(artOf.now || "")
        artist = now
        names = p.filter(function(x) { return now === x || (" & " + now + " & ").indexOf(" & " + x + " & ") >= 0 })
        go("artist")
    }
    function artTap(x) {
        var n = names.slice(), i = n.indexOf(x)
        if (i >= 0) n.splice(i, 1); else n.push(x)
        names = n
        artist = n.join(" & ")
    }
    // ---- options ----
    function options(p) { send({ op: "options", drive: view ? view.drive : opt && p !== "ways" ? opt.drive : drive }, function(v) { pp.opt = v; pp.go(p) }) }
    function setOpt(o) { say(""); send({ op: "opts", drive: opt.drive, opts: o }, function(v) { pp.opt = v }) }
    function setWay(w, then) {
        say("")
        send({ op: "way", drive: opt.drive, way: w }, function(v) { pp.opt = v; if (then) pp.go(then) })
    }
    function back() {
        if (page === "ways" && waysBack === "how") { set({ op: "state" }, "how"); return }
        if (page === "look") { counts(); return }
        if (page === "all" || page === "detect") {   // what was changed there is written now
            var d = openDrive, to = backs[page][0]
            openDrive = ""; gone = null; r.ccPairDone(d)
            if (page === "all" && from === "new") { start(); return }
            from = ""
            options(to); return
        }
        go((backs[page] || ["new"])[0])
    }
    function wayOpen(w) {
        way = w ? { id: w.id, name: w.name, icon: w.icon, color: w.color } : { id: "", name: "", icon: "", color: "#0a84ff" }
        wayHex = !!w
        hslOf(way.color)
        go("way")
    }
    function wayPut(k, v) { var w = {}; for (var i in way) w[i] = way[i]; w[k] = v; way = w }
    function hslOf(hex) { var h = r.ccHslOf(hex, hue); if (h) { hue = h[0]; sat = h[1]; lig = h[2] } }
    function wayColour(hex) { wayHex = true; wayPut("color", hex) }
    function wayIcon(id) {
        if (id === "letter") {
            r.ccType({ title: "Letter badge", label: "Letter or digit", text: "", placeholder: "A", max: 1, done: function(t) {
                var c = String(t).trim().toUpperCase()
                if (/^[A-Z0-9]$/.test(c)) pp.wayIcon("l:" + c); else pp.say("A letter badge holds one letter or digit.", true)
            } })
            return
        }
        r.ccIconUsed(id)
        wayPut("icon", id)
        if (!wayHex) { wayPut("color", "#" + r.ccIconHex(id)); hslOf(way.color) }
        go("way")
    }
    function wayName() {
        r.ccType({ title: "Name of this way to mix", label: "Name", text: way.name, placeholder: "Bongo break", max: 24, done: function(t) { pp.wayPut("name", String(t).trim()) } })
    }
    // ---- Track Info ----
    // The track Track Info shows. While a page is open, a track that can't be told for a moment (its comment was just
    // saved) changes nothing.
    function take(t) {
        if (!t.ok) { if (!active) { song = null; songKey = ""; songWhy = String(t.why || "") } return }
        var k = [t.path || "", t.uri || "", t.deck || 0].join("|")
        songWhy = ""
        if (k === songKey) return
        songKey = k
        song = { path: String(t.path || ""), uri: String(t.uri || ""), deck: Number(t.deck) || 0, trackId: Number(t.trackId) || 0 }
        if (active) { leave(); start() }
    }
    function loadSong(first) {
        var k = songKey
        if (!song) return
        send({ op: "song", file: song }, function(v) {
            if (pp.songKey !== k) return
            pp.me = v.song || null
            pp.list = v.pairs || []
            pp.drive = String(v.drive || "")
            if (!first || !pp.me || pp.me.why || !v.pick || pp.same(v.pick, pp.me)) return
            pp.a = v.pick; pp.b = pp.me   // song 1 was picked in the track list: this is song 2
            pp.go("picked"); pp.check()
        })
    }
    function newHere() { gone = null; goneTimer.stop(); a = me; b = null; chk = null; go("new"); load() }
    // ---- what the pages use ----
    // Two songs with the same title on the page: then the artist is there too.
    function twins(x) {
        var l = [sel, a, b].concat(last)
        for (var i = 0; i < l.length; i++) if (l[i] && x && !same(l[i], x) && l[i].title === x.title) return true
        return false
    }
    function subOf(x, bySel) {
        if (!x) return ""
        if (x.why) return String(x.why)
        if (bySel) return String(x.artist || "")
        var s = r.ccPairClock(x.at) + (x.deck ? " · playing on deck " + x.deck : "")
        return twins(x) && x.artist ? s + " · " + x.artist : s
    }
    function slotSub(x) {
        if (!x) return ""
        if (chk && chk.drives) return String(x.drive)
        if (me && same(x, me)) return "this song"
        return twins(x) ? String(x.artist || "") : ""
    }

    CcBtn { objectName: "ccPrBack"; visible: pp.backs[pp.page] !== undefined; r: pp.r; label: "‹ " + (pp.backs[pp.page] || ["", ""])[1]; off: pp.busy; onTapped: pp.back() }
    Flickable {
        id: flick
        objectName: "ccPrFlick"
        width: parent.width + 18
        readonly property real room: Math.max(120, pp.maxH - (pp.backs[pp.page] !== undefined ? 68 : 0) - (msgT.visible ? msgT.height + 12 : 0) - (footL.visible ? footL.height + 12 : 0))
        height: Math.min(bodyL.height, room)
        contentWidth: width - 18; contentHeight: bodyL.height
        clip: true; interactive: contentHeight > height + 1
        flickableDirection: Flickable.VerticalFlick; boundsBehavior: Flickable.StopAtBounds
        CcScroll { parent: flick; anchors.fill: parent; r: pp.r; of: flick }
        Loader {
            id: bodyL
            width: flick.width - 18
            sourceComponent: !pp.active ? null : ({ "new": newC, picked: newC, pair: pairC, how: howC, detail: detailC, words: wordsC, ask: askC, all: allC, detect: detectC, look: lookC, artist: artistC, options: optC, more: moreC, ways: waysC, way: wayC, icon: iconC, colour: colourC, list: listC })[pp.page] || null
        }
    }
    Text {
        id: msgT
        objectName: "ccPrMsg"
        visible: text !== ""
        width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText
        text: pp.msg !== "" ? pp.msg : (pp.page === "pair" && pp.view && pp.view.err ? "Not in the comments yet: " + pp.view.err : "")
        font.family: pp.r ? pp.r.ccEoFont : ""; font.pixelSize: 17; color: !pp.r ? "#ffffff" : pp.msgBad || pp.msg === "" ? "#ffb08a" : pp.r.ccEoText
    }
    Loader {
        id: footL
        width: parent.width; visible: status === Loader.Ready
        sourceComponent: !pp.active ? null : ({ "new": newF, picked: newF, pair: pairF, detail: detailF, ask: askF, look: lookF, artist: artistF, way: wayF, list: listF, colour: colourF })[pp.page] || null
    }

    // ---- New pair ----
    Component {
        id: newC
        Column {
            spacing: 8
            Text { visible: pp.page === "new" && pp.a === null && pp.b === null; width: parent.width; wrapMode: Text.Wrap; bottomPadding: 6
                text: "A pair is two songs that mix well together. Save it once, and whenever song 1 plays, song 2 gets a white mark in your track list, with the number of that deck."
                font.family: pp.r.ccEoFont; font.pixelSize: 18; color: pp.r.ccEoText }
            Item {
                width: parent.width; height: 84
                CcSlot { objectName: "ccPrSlot1"; width: (parent.width - 48) / 2; r: pp.r; n: 1; ref: pp.a; sub: pp.slotSub(pp.a); any: pp.page === "new" && (pp.sel !== null || pp.last.length > 0); MouseArea { anchors.fill: parent; enabled: pp.host === "pop" && pp.a !== null; onClicked: pp.tap(pp.a) } }
                CcGlyph { anchors.centerIn: parent; width: 26; height: 26; kind: "arrow"; ink: pp.r.ccEoLabel }
                CcSlot { objectName: "ccPrSlot2"; anchors.right: parent.right; width: (parent.width - 48) / 2; r: pp.r; n: 2; ref: pp.b; sub: pp.slotSub(pp.b); any: pp.page === "new" && (pp.sel !== null || pp.last.length > 0); MouseArea { anchors.fill: parent; enabled: pp.page === "new" && pp.b !== null; onClicked: pp.tap(pp.b) } }
            }
            CcWarn { objectName: "ccPrWarn"; visible: text !== ""; width: parent.width; r: pp.r; text: pp.chk === null ? "" : pp.chk.why ? String(pp.chk.why) : pp.chk.n ? "You already saved this pair." : "" }
            Text { visible: pp.sel !== null && pp.page === "new"; text: "Selected in your track list"; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
            Repeater {
                model: pp.page === "new" ? (pp.sel ? [pp.sel] : []).concat(pp.last) : []
                delegate: Column {
                    readonly property bool bySel: pp.sel !== null && index === 0
                    readonly property bool dead: !!modelData.why
                    readonly property int num: pp.same(modelData, pp.a) ? 1 : (pp.same(modelData, pp.b) ? 2 : 0)
                    width: parent.width; spacing: 8
                    Text { visible: index === (pp.sel ? 1 : 0); text: "Last 5 songs you played"; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                    Rectangle {
                        objectName: parent.bySel ? "ccPrSel" : "ccPrLast" + (index - (pp.sel ? 1 : 0))
                        width: parent.width; height: 64; radius: 10
                        color: parent.num > 0 ? Qt.rgba(pp.r.ccEoOn.r, pp.r.ccEoOn.g, pp.r.ccEoOn.b, 0.35) : pp.r.ccEoBack
                        border.width: parent.num > 0 ? 2 : 1; border.color: parent.num > 0 ? "#ffffff" : pp.r.ccEoLine
                        opacity: parent.dead ? 0.45 : 1
                        CcNum { x: 16; anchors.verticalCenter: parent.verticalCenter; r: pp.r; n: parent.parent.num }
                        Column {
                            x: 64; anchors.verticalCenter: parent.verticalCenter; width: parent.width - 64 - 16
                            Text { width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: String(modelData.title || ""); font.family: pp.r.ccEoFont; font.pixelSize: 19; font.bold: true; color: pp.r.ccEoText }
                            Text { visible: text !== ""; width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: pp.subOf(modelData, bySel); font.family: pp.r.ccEoFont; font.pixelSize: 15; color: pp.r.ccEoLabel }
                        }
                        MouseArea { anchors.fill: parent; enabled: !dead; onClicked: pp.tap(modelData) }
                    }
                }
            }
            Text {
                objectName: "ccPrNoSongs"
                visible: pp.page === "new" && pp.last.length === 0 && !pp.busy
                width: parent.width; wrapMode: Text.Wrap
                text: pp.host === "pop" && !pp.sel ? "There is no song to choose yet. Close this window and select one in the track list, then come back here. Songs you play for 30 seconds show up here too." : "Songs you play for 30 seconds show up here too."
                font.family: pp.r.ccEoFont; font.pixelSize: 17; color: pp.r.ccEoLabel
            }
        }
    }
    Component {
        id: newF
        Item {
            height: 56
            Row {
                spacing: 10
                CcBtn { objectName: "ccPrSave"; r: pp.r; on: true; off: pp.busy || !pp.chk || !pp.chk.can; label: pp.chk && pp.chk.n ? "Open pair" : "Save pair"; onTapped: pp.save() }
                CcBtn { objectName: "ccPrClear"; visible: pp.host === "pop" && (pp.a !== null || pp.b !== null); r: pp.r; label: "Clear"; onTapped: { pp.a = null; pp.b = null; pp.check() } }
                CcBtn { objectName: "ccPrPickList"; visible: pp.host === "info" && pp.page === "new"; r: pp.r; off: pp.busy || !pp.me; label: "Pick from track list"; onTapped: pp.pickList() }
                CcBtn { objectName: "ccPrSwap"; visible: pp.page === "picked"; r: pp.r; off: pp.busy; label: "Switch 1 and 2"; onTapped: pp.swap() }
            }
            Row {
                visible: pp.host === "pop"; anchors.right: parent.right; spacing: 10
                CcBtn { objectName: "ccPrAll"; r: pp.r; off: pp.busy || pp.drive === ""; label: "All pairs"; onTapped: pp.allOpen("new") }
                CcBtn { objectName: "ccPrOptions"; r: pp.r; off: pp.busy; label: "Options"; onTapped: pp.options("options") }
            }
            CcBtn { objectName: "ccPrCancel"; visible: pp.host === "info"; anchors.right: parent.right; r: pp.r; label: "Cancel"; onTapped: pp.page === "picked" ? pp.pickEnd() : pp.go("list") }
        }
    }
    // ---- the pair: saved just now, or opened to change it ----
    Component {
        id: pairC
        Column {
            spacing: 10
            CcSeg {
                width: parent.width; fill: true; r: pp.r; name: "ccPrDir"; px: 18
                items: [[1, "1 into 2"], [2, "2 into 1"], [0, "Both ways"]]; cur: pp.view ? pp.view.dir : -1
                onPicked: function(v) { if (!pp.busy) pp.set({ dir: v }) }
            }
            Row {
                spacing: 12
                Text { height: 48; verticalAlignment: Text.AlignVCenter; text: "Both songs"; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                CcChip {
                    objectName: "ccPrHow"
                    readonly property var h: pp.view ? pp.view.how : null
                    r: pp.r; empty: !h; label: h ? String(h.name) : "+ how"; icon: h && h.icon ? String(h.icon) : ""; ink: h && h.color ? String(h.color) : "#ffffff"
                    onTapped: pp.go("how")
                }
                CcChip {
                    objectName: "ccPrLen"
                    readonly property string t: pp.view ? String(pp.view.len || "") : ""
                    r: pp.r; empty: t === ""; label: empty ? "+ length" : t; maxW: 320
                    onTapped: if (!pp.busy) pp.detOpen("len", 1, null)
                }
            }
            Repeater {
                model: pp.view && pp.view.songs ? pp.view.songs.length : 0
                delegate: Rectangle {
                    id: card
                    readonly property int k: index + 1
                    readonly property var s: pp.view && pp.view.songs ? pp.view.songs[index] || ({}) : ({})
                    objectName: "ccPrCard" + k
                    width: parent.width; height: cardCol.height + 24; radius: 10
                    color: pp.r.ccEoBack; border.width: 1; border.color: pp.r.ccEoLine
                    Column {
                        id: cardCol
                        x: 16; y: 12; width: parent.width - 32
                        spacing: 8
                        Item {
                            width: parent.width; height: 48
                            CcNum { anchors.verticalCenter: parent.verticalCenter; r: pp.r; n: card.k; opacity: card.s.write ? 1 : 0.5 }
                            Text { x: 46; width: parent.width - 46 - 200; height: parent.height; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight; textFormat: Text.PlainText; text: String(card.s.title || ""); opacity: card.s.write ? 1 : 0.5; font.family: pp.r.ccEoFont; font.pixelSize: 19; font.bold: true; color: pp.r.ccEoText }
                            Text { anchors.right: tog.left; anchors.rightMargin: 12; height: parent.height; verticalAlignment: Text.AlignVCenter; text: "Write here"; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                            Rectangle {
                                id: tog
                                anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter
                                width: 72; height: 40; radius: 20
                                color: card.s.write ? pp.r.ccEoOn : pp.r.ccEoBtn; border.width: 1; border.color: card.s.write ? pp.r.ccEoTeal : pp.r.ccEoLine
                                Rectangle { x: card.s.write ? 36 : 5; y: 5; width: 30; height: 30; radius: 15; color: card.s.write ? "#ffffff" : pp.r.ccEoLabel }
                            }
                            MouseArea { objectName: "ccPrWrite" + card.k; anchors.right: parent.right; width: 200; height: parent.height; enabled: !card.s.gone && !pp.busy; onClicked: pp.set({ side: card.k, write: !card.s.write }) }
                        }
                        Flow {
                            id: chips
                            width: parent.width; spacing: 10
                            visible: card.s.write === true && !card.s.gone && !card.s.changed && !card.s.own
                            CcChip {
                                objectName: "ccPrArtist" + card.k
                                readonly property var t: card.s.art || null
                                visible: t !== null; r: pp.r
                                empty: t === null || String(t.now) === ""
                                label: t === null ? "" : (empty ? "+ artist of " + t.song : "Artist of " + t.song + ": " + t.now)
                                maxW: cardCol.width
                                onTapped: pp.artOpen(card.k)
                            }
                            Repeater {
                                model: card.s.places || []
                                delegate: CcChip {
                                    objectName: "ccPrAt" + card.k + (modelData.leave ? "leave" : "start")
                                    r: pp.r; empty: String(modelData.at || "") === ""; maxW: cardCol.width
                                    label: (empty ? "+ " : "") + (modelData.leave ? "leave at" : "start at") + (empty ? "" : " " + modelData.at)
                                    onTapped: if (!pp.busy) pp.detOpen("place", card.k, modelData)
                                }
                            }
                            CcChip {
                                objectName: "ccPrOwn" + card.k
                                r: pp.r; empty: String(card.s.note || "") === ""; label: empty ? "+ own note" : String(card.s.note); maxW: cardCol.width
                                onTapped: if (!pp.busy) pp.detOpen("note", card.k, null)
                            }
                        }
                        CcComment {
                            visible: !card.s.gone
                            width: parent.width; r: pp.r; name: "ccPrComment" + card.k; opacity: card.s.write ? 1 : 0.5
                            before: String(card.s.before || ""); mine: String(card.s.mine || ""); after: String(card.s.after || "")
                            CcBtn { objectName: "ccPrEdit" + card.k; visible: card.s.write === true && String(card.s.mine || "") !== ""; width: visible ? 74 : 0; height: visible ? 44 : 0; px: 16; r: pp.r; off: pp.busy; label: "Edit"; onTapped: pp.textOpen(card.k) }
                        }
                        Row {
                            visible: !!card.s.own; spacing: 12
                            CcBtn { objectName: "ccPrStd" + card.k; height: 48; px: 17; r: pp.r; off: pp.busy; label: "Back to standard text"; onTapped: pp.textSet(card.k, "") }
                            Text { height: 48; width: cardCol.width - 240; verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap; text: "This is your own text, so the buttons above don't change it."; font.family: pp.r.ccEoFont; font.pixelSize: 15; color: pp.r.ccEoLabel }
                        }
                        CcWarn {
                            objectName: "ccPrNote" + card.k
                            visible: text !== ""; width: parent.width; r: pp.r
                            text: card.s.gone ? "This song isn't on the stick any more. The pair is still saved in the file."
                                : card.s.changed ? "You changed the pairs in this comment yourself. Which text do you want to keep?"
                                : card.s.full ? "This comment is full, so here the pair is only saved in the file."
                                : card.s.less ? "All the artists don't fit in this comment, so it has the first one." : ""
                        }
                        Row {
                            visible: card.s.changed === true
                            spacing: 10
                            CcBtn { objectName: "ccPrUse" + card.k; r: pp.r; off: pp.busy; label: "Keep the comment"; onTapped: pp.set({ op: "use", side: card.k }) }
                            CcBtn { objectName: "ccPrKeep" + card.k; r: pp.r; off: pp.busy; label: "Write the saved pair"; onTapped: pp.set({ op: "keep", side: card.k }) }
                        }
                    }
                }
            }
        }
    }
    Component {
        id: pairF
        Row {
            spacing: 10
            CcBtn { objectName: "ccPrDone"; r: pp.r; on: true; off: pp.busy; label: "Done"; onTapped: pp.done() }
            CcBtn { objectName: "ccPrRemove"; r: pp.r; off: pp.busy; label: "Remove pair"; onTapped: pp.remove() }
        }
    }
    // ---- how ----
    Component {
        id: howC
        Column {
            id: howCol
            readonly property string cur: pp.view && pp.view.how ? String(pp.view.how.id) : ""
            spacing: 12
            Grid {
                width: parent.width; columns: 3; spacing: 10
                Repeater {
                    model: {
                        var l = pp.view ? (pp.view.ways || []).filter(function(w) { return w.on || w.id === howCol.cur }) : [], h = pp.view ? pp.view.how : null
                        if (h && !l.some(function(w) { return w.id === h.id })) l.push(h)   // an own way that was removed since
                        return l
                    }
                    delegate: CcWay { objectName: "ccPrHow_" + modelData.id; width: (howCol.width - 20) / 3; r: pp.r; w: modelData; on: modelData.id === howCol.cur; onTapped: if (!pp.busy) pp.set({ how: modelData.id }, "pair") }
                }
            }
            Item {
                width: parent.width; height: 56
                CcBtn { objectName: "ccPrHowNone"; r: pp.r; off: pp.busy; label: "Leave empty"; onTapped: pp.set({ how: "" }, "pair") }
                CcBtn { objectName: "ccPrMoreWays"; anchors.right: parent.right; r: pp.r; off: pp.busy; label: "More ways ›"; onTapped: { pp.waysBack = "how"; pp.options("ways") } }
            }
        }
    }
    // ---- 0.25.0: length, leave at / start at, own note ----
    Component {
        id: detailC
        Column {
            id: dt
            readonly property string kind: pp.det ? pp.det.kind : ""
            spacing: 12
            Row {
                visible: dt.kind !== "note"; spacing: 8
                Repeater {
                    model: dt.kind === "len" ? [["bars", "Bars"], ["sec", "Seconds"], ["loop", "Loop"], ["own", "Own words"]] : [["place", "Place"], ["cue", "Cue"], ["time", "Time"], ["loop", "Loop"], ["own", "Own words"]]
                    delegate: CcBtn { objectName: "ccPrTab_" + modelData[0]; r: pp.r; on: pp.detTab === modelData[0]; label: modelData[1]; onTapped: pp.detTo(modelData[0]) }
                }
            }
            Grid {
                columns: 4; spacing: 10; visible: pp.detTab !== "own" && pp.detTab !== "time"
                Repeater {
                    model: pp.choices()
                    delegate: CcBtn { objectName: "ccPrIs_" + modelData; width: 132; height: 56; radius: 28; r: pp.r; on: pp.detVal === modelData; label: modelData; onTapped: pp.detVal = pp.detVal === modelData ? "" : modelData }
                }
            }
            Row {
                visible: pp.detTab === "time"; spacing: 10
                CcBtn { objectName: "ccPrT-10"; r: pp.r; label: "− 10 s"; onTapped: pp.secsPut(pp.secs() - 10) }
                CcBtn { objectName: "ccPrT-1"; r: pp.r; label: "− 1 s"; onTapped: pp.secsPut(pp.secs() - 1) }
                Text { objectName: "ccPrTime"; width: 150; height: 56; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter; text: pp.detVal; font.family: pp.r.ccEoFont; font.pixelSize: 38; font.bold: true; color: pp.r.ccEoText }
                CcBtn { objectName: "ccPrT1"; r: pp.r; label: "+ 1 s"; onTapped: pp.secsPut(pp.secs() + 1) }
                CcBtn { objectName: "ccPrT10"; r: pp.r; label: "+ 10 s"; onTapped: pp.secsPut(pp.secs() + 10) }
            }
            CcField { objectName: "ccPrField"; visible: pp.detTab === "own"; width: parent.width; r: pp.r; text: pp.detVal; hint: dt.kind === "note" ? "Tap to type a note" : "Tap to type"; onTapped: pp.detType() }
        }
    }
    Component {
        id: detailF
        Row {
            spacing: 10
            CcBtn { objectName: "ccPrDetDone"; r: pp.r; on: true; off: pp.busy; label: "Done"; onTapped: pp.detSave(pp.detVal) }
            CcBtn { objectName: "ccPrDetNone"; r: pp.r; off: pp.busy; label: "Leave empty"; onTapped: pp.detSave("") }
        }
    }
    // ---- the artist in one comment ----
    Component {
        id: artistC
        Column {
            spacing: 12
            Text { text: "In the comment"; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
            Rectangle {
                width: parent.width; height: arT.height + 32; radius: 10
                color: pp.r.ccEoBack; border.width: 1; border.color: pp.r.ccEoLine
                Text { id: arT; objectName: "ccPrArtNow"; x: 16; y: 16; width: parent.width - 32; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: pp.artist !== "" ? pp.artist : "No artist"; font.family: pp.r.ccEoFont; font.pixelSize: 20; font.bold: pp.artist !== ""; color: pp.artist !== "" ? pp.r.ccEoText : pp.r.ccEoLabel }
            }
            Flow {
                width: parent.width; spacing: 10
                Repeater {
                    model: pp.artOf.people || []
                    delegate: CcBtn { objectName: "ccPrName" + index; height: 52; radius: 26; px: 17; r: pp.r; on: pp.names.indexOf(modelData) >= 0; label: String(modelData); onTapped: pp.artTap(modelData) }
                }
            }
        }
    }
    Component {
        id: artistF
        Row {
            spacing: 10
            CcBtn { objectName: "ccPrArtDone"; r: pp.r; on: true; off: pp.busy; label: "Done"; onTapped: pp.set({ side: pp.side, artist: pp.artist }, "pair") }
            CcBtn { objectName: "ccPrArtFull"; r: pp.r; label: "Full"; onTapped: { pp.artist = String(pp.artOf.full || ""); pp.names = (pp.artOf.people || []).slice() } }
            CcBtn { objectName: "ccPrArtType"; r: pp.r; label: "Type it"; onTapped: pp.r.ccType({ title: pp.title, label: "Artist", text: pp.artist, placeholder: "Artist", max: 100, done: function(t) { pp.artist = String(t).trim(); pp.names = [] } }) }
            CcBtn { objectName: "ccPrArtNone"; r: pp.r; label: "No artist"; onTapped: { pp.artist = ""; pp.names = [] } }
        }
    }
    // ---- options ----
    Component {
        id: optC
        Column {
            Row {
                id: looks
                readonly property var l: pp.opt ? pp.opt.looks || [] : []
                width: parent.width; spacing: 10; bottomPadding: 8
                readonly property real most: { var m = 0; for (var i = 0; i < children.length; i++) if (children[i].need !== undefined) m = Math.max(m, children[i].need); return m }
                Repeater {
                    model: looks.l
                    delegate: Rectangle {
                        objectName: "ccPrLooks_" + modelData.id
                        readonly property real need: lkc.height + 28
                        width: (looks.width - 10 * (looks.l.length - 1)) / Math.max(1, looks.l.length); height: looks.most; radius: 10
                        color: modelData.on ? Qt.rgba(pp.r.ccEoOn.r, pp.r.ccEoOn.g, pp.r.ccEoOn.b, 0.35) : pp.r.ccEoBtn
                        border.width: modelData.on ? 2 : 1; border.color: modelData.on ? "#ffffff" : pp.r.ccEoLine
                        Column {
                            id: lkc
                            x: 16; y: 14; width: parent.width - 32; spacing: 4
                            Text { text: String(modelData.label); font.family: pp.r.ccEoFont; font.pixelSize: 20; font.bold: true; color: pp.r.ccEoText }
                            Text { width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: String(modelData.text); font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                        }
                        MouseArea { anchors.fill: parent; onClicked: if (!pp.busy && !modelData.on) { pp.say(""); pp.send({ op: "preset", drive: pp.opt.drive, preset: modelData.id }, function(v) { pp.opt = v }) } }
                    }
                }
            }
            CcOptRow { width: parent.width; r: pp.r; label: "All pairs"; sub: !pp.opt || pp.opt.drive === "" ? "No stick to show" : pp.pairs_(pp.opt.count) + " on " + pp.opt.drive; CcBtn { objectName: "ccPrAllOpen"; r: pp.r; off: pp.busy || !pp.opt || pp.opt.drive === ""; label: "Open ›"; onTapped: pp.allOpen("options") } }
            CcOptRow { width: parent.width; r: pp.r; label: "Ways to mix"; sub: "Blend, Bass swap, Cut and more"; CcBtn { objectName: "ccPrWays"; r: pp.r; label: "Open ›"; onTapped: { pp.waysBack = "options"; pp.go("ways") } } }
            CcOptRow { width: parent.width; r: pp.r; label: "Words"; sub: "“into”, “from”, “Bass swap” and more"; CcBtn { objectName: "ccPrWords"; r: pp.r; label: "Open ›"; onTapped: pp.go("words") } }
            CcOptRow { width: parent.width; r: pp.r; label: "More options"; sub: "What gets written in comments"; CcBtn { objectName: "ccPrMore"; r: pp.r; label: "Open ›"; onTapped: pp.go("more") } }
            CcOptRow { width: parent.width; r: pp.r; label: "Detect"; sub: "Compare your saved pairs with the comments"; CcBtn { objectName: "ccPrDetect"; r: pp.r; off: pp.busy || !pp.opt || pp.opt.drive === ""; label: "Open ›"; onTapped: pp.detect() } }
            CcOptRow { width: parent.width; r: pp.r; label: "White mark in the track list"; sub: "On songs that go well after one that plays, with the number of its deck"; CcSeg { r: pp.r; name: "ccPrMark_"; items: [[false, "Off"], [true, "On"]]; cur: pp.opt ? pp.opt.opts.mark : null; onPicked: function(v) { if (!pp.busy) pp.setOpt({ mark: v }) } } }
            Text {
                topPadding: 12; width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText
                text: pp.opt && pp.opt.drive ? "These options are saved on " + pp.opt.drive + "." : "These options are saved on this deck. A new stick starts with them."
                font.family: pp.r.ccEoFont; font.pixelSize: 15; color: pp.r.ccEoLabel
            }
        }
    }
    Component {
        id: moreC
        Column {
            id: mo
            readonly property var o: pp.opt ? pp.opt.opts : ({})
            readonly property var ofs: [["off", "Off"], ["short", "Short"], ["full", "Full"]]
            function put(k, v) { if (pp.busy) return; var x = {}; x[k] = v; pp.setOpt(x) }
            CcOptRow { width: parent.width; r: pp.r; label: "Write in"; CcSeg { r: pp.r; name: "ccPrIn_"; items: [["both", "Both"], ["1", "Song 1"], ["2", "Song 2"]]; cur: mo.o.write; onPicked: function(v) { mo.put("write", v) } } }
            CcOptRow { width: parent.width; r: pp.r; label: "How you mix"; sub: "Bass swap, Echo out"; CcSeg { r: pp.r; name: "ccPrHowW_"; items: mo.ofs; cur: mo.o.how; onPicked: function(v) { mo.put("how", v) } } }
            CcOptRow { width: parent.width; r: pp.r; label: "How long you mix"; sub: "16 bars, 30 sec"; CcSeg { r: pp.r; name: "ccPrLenW_"; items: mo.ofs; cur: mo.o.len; onPicked: function(v) { mo.put("len", v) } } }
            CcOptRow { width: parent.width; r: pp.r; label: "Leave at, start at"; sub: "drop 2, cue 3"; CcSeg { r: pp.r; name: "ccPrPlaceW_"; items: mo.ofs; cur: mo.o.place; onPicked: function(v) { mo.put("place", v) } } }
            CcOptRow { width: parent.width; r: pp.r; label: "Own note"; CcSeg { r: pp.r; name: "ccPrNoteW_"; items: [[false, "Off"], [true, "On"]]; cur: mo.o.note; onPicked: function(v) { mo.put("note", v) } } }
            CcOptRow { width: parent.width; r: pp.r; label: "Artist"; sub: "after the title"; CcSeg { r: pp.r; name: "ccPrArt_"; items: [["off", "Off"], ["needed", "If needed"], ["always", "Always"]]; cur: mo.o.artist; onPicked: function(v) { mo.put("artist", v) } } }
            Item { width: 1; height: 12 }
            Text { text: "Long artist names"; font.family: pp.r.ccEoFont; font.pixelSize: 19; font.bold: true; color: pp.r.ccEoText; opacity: mo.o.artist === "off" ? 0.4 : 1 }
            Text { text: "longer than 25 characters"; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel; opacity: mo.o.artist === "off" ? 0.4 : 1 }
            Item { width: 1; height: 8 }
            CcSeg { width: parent.width; fill: true; r: pp.r; name: "ccPrLong_"; items: [["full", "Full"], ["first", "First artist"], ["change", "First, can change"], ["choose", "I choose"]]; cur: mo.o["long"]; enabled: mo.o.artist !== "off"; opacity: enabled ? 1 : 0.4; onPicked: function(v) { mo.put("long", v) } }
            Text {
                topPadding: 14; width: parent.width; wrapMode: Text.Wrap
                text: "\"Off\" means it is not written in the comment. It stays in your saved pair. Pairs you already saved stay as they are, until you change one."
                font.family: pp.r.ccEoFont; font.pixelSize: 15; color: pp.r.ccEoLabel
            }
        }
    }
    // ---- 0.25.0: words ----
    Component {
        id: wordsC
        Column {
            id: wd
            readonly property real w1: 220
            readonly property real w2: 140
            Item {
                width: parent.width; height: 28
                Text { x: wd.width - wd.w1 - wd.w2 - 10; text: "Full"; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                Text { x: wd.width - wd.w2; text: "Short"; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
            }
            Repeater {
                model: pp.opt ? pp.opt.words || [] : []
                delegate: Item {
                    width: wd.width; height: 66
                    Text { width: wd.width - wd.w1 - wd.w2 - 30; height: parent.height; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight; textFormat: Text.PlainText; text: String(modelData.label); font.family: pp.r.ccEoFont; font.pixelSize: 19; color: pp.r.ccEoText }
                    CcField { objectName: "ccPrWord_" + modelData.key; x: wd.width - wd.w1 - wd.w2 - 10; y: 7; width: wd.w1; height: 52; px: 18; r: pp.r; text: String(modelData.full); onTapped: if (!pp.busy) pp.wordType(modelData, false) }
                    CcField { objectName: "ccPrShort_" + modelData.key; x: wd.width - wd.w2; y: 7; width: wd.w2; height: 52; px: 18; r: pp.r; text: String(modelData["short"]); onTapped: if (!pp.busy) pp.wordType(modelData, true) }
                    Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: pp.r.ccEoLine; opacity: 0.6 }
                }
            }
        }
    }
    Component {
        id: askC
        Text {
            objectName: "ccPrAsk"
            topPadding: 8; bottomPadding: 8; wrapMode: Text.Wrap; textFormat: Text.PlainText
            text: !pp.ask ? "" : "“" + pp.ask.old + "” is now “" + pp.ask["new"] + "”. You have " + pp.pairs_(pp.ask.total) + ", and " + pp.thousands(pp.ask.uses) + " of them " + (pp.ask.uses === 1 ? "uses" : "use") + " this word."
            font.family: pp.r.ccEoFont; font.pixelSize: 19; color: pp.r.ccEoText
        }
    }
    Component {
        id: askF
        Item {
            id: af
            height: 56
            function yes(all) { pp.wordSet({ key: pp.ask.key, "short": pp.ask["short"], word: pp.ask["new"], all: all }) }
            Row {
                spacing: 10
                CcBtn { objectName: "ccPrAskNew"; r: pp.r; on: true; off: pp.busy; label: "Only new pairs"; onTapped: af.yes(false) }
                CcBtn { objectName: "ccPrAskAll"; r: pp.r; off: pp.busy; label: pp.ask ? "Change all " + pp.thousands(pp.ask.uses) : ""; onTapped: af.yes(true) }
            }
            CcBtn { objectName: "ccPrAskNo"; anchors.right: parent.right; r: pp.r; label: "Cancel"; onTapped: pp.go("words") }
        }
    }
    // ---- 0.25.0: all pairs ----
    Component {
        id: allC
        Column {
            id: ac
            readonly property var l: pp.all ? pp.all.pairs || [] : []
            spacing: 10
            Row {
                spacing: 8; visible: ac.l.length > 0
                CcBtn { objectName: "ccPrSort_az"; r: pp.r; off: pp.busy; on: pp.allSort === "az"; label: "A to Z"; onTapped: { pp.allSort = "az"; pp.allY = 0; pp.allLoad() } }
                CcBtn { objectName: "ccPrSort_new"; r: pp.r; off: pp.busy; on: pp.allSort === "new"; label: "Newest first"; onTapped: { pp.allSort = "new"; pp.allY = 0; pp.allLoad() } }
            }
            Text { objectName: "ccPrAllNone"; visible: pp.all !== null && ac.l.length === 0; topPadding: 16; bottomPadding: 16; text: pp.all ? "No pairs on " + pp.all.drive + " yet." : ""; font.family: pp.r.ccEoFont; font.pixelSize: 19; color: pp.r.ccEoText }
            ListView {   // only the rows on screen exist: a stick can hold many pairs
                id: av
                objectName: "ccPrAllList"
                width: parent.width; height: Math.min(ac.l.length * 80, Math.max(160, pp.room - 66)); visible: ac.l.length > 0
                clip: true; boundsBehavior: Flickable.StopAtBounds; cacheBuffer: 160
                model: ac.l
                onModelChanged: contentY = Math.max(0, Math.min(pp.allY, ac.l.length * 80 - height))
                delegate: Item {
                    objectName: "ccPrRow" + index
                    width: av.width; height: 80
                    CcIcon { x: 8; anchors.verticalCenter: parent.verticalCenter; width: 38; height: 38; visible: !!(modelData.how && modelData.how.icon); r: pp.r; icon: modelData.how && modelData.how.icon ? String(modelData.how.icon) : ""; ink: modelData.how && modelData.how.color ? String(modelData.how.color) : "#ffffff" }
                    CcGlyph { x: 14; anchors.verticalCenter: parent.verticalCenter; width: 26; height: 26; visible: !(modelData.how && modelData.how.icon); kind: modelData.both ? "both" : "arrow"; ink: pp.r.ccEoText }
                    Column {
                        id: rowC
                        x: 64; anchors.verticalCenter: parent.verticalCenter; width: parent.width - 64 - chA.width - 16; spacing: 2
                        CcTwo { width: parent.width; r: pp.r; a: String(modelData.a); b: String(modelData.b); both: modelData.both === true }
                        Text { width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: String(modelData.sub || ""); font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                    }
                    CcBtn { id: chA; objectName: "ccPrAllChange" + index; anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter; r: pp.r; off: pp.busy; label: "Change"; onTapped: { pp.allY = av.contentY; pp.open(pp.all.drive, modelData.n) } }
                    Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: pp.r.ccEoLine; opacity: 0.6 }
                }
            }
        }
    }
    // ---- 0.25.0: Detect ----
    Component {
        id: detectC
        Column {
            id: dc
            readonly property var f: pp.found
            readonly property var n: f ? f.counts || ({}) : ({})
            spacing: 10
            Text {
                objectName: "ccPrFound"
                width: parent.width; topPadding: 6; bottomPadding: 6; wrapMode: Text.Wrap; textFormat: Text.PlainText
                text: !dc.f ? (pp.busy ? "Checking the comments of all songs on " + pp.openDrive + "…" : "") : "Checked " + pp.thousands(dc.f.songs) + (dc.f.songs === 1 ? " song. " : " songs. ")
                    + (dc.f.pairs === 0 && dc.f.left === 0 ? "There are no pairs in the comments, and none are saved." : dc.f.left === 0 && dc.f.fine >= dc.f.pairs ? "All " + pp.pairs_(dc.f.pairs) + " are fine." : pp.pairs_(dc.f.fine) + (dc.f.fine === 1 ? " is fine." : " are fine.")) + (dc.f.err ? "\nNot in the comments yet: " + dc.f.err : "")
                font.family: pp.r.ccEoFont; font.pixelSize: 19; color: pp.r.ccEoText
            }
            Repeater {
                model: [["new", "New pairs in comments", "", "Add all"], ["changed", "Changed in a comment", "The text differs from the saved pair", ""], ["missing", "Missing from a comment", "The pair is saved, the text is gone", "Write again"],
                        ["renamed", "Renamed songs", "The comment has the old name", "Update"], ["gone", "Song not on this stick", "Removed, or on another stick", ""]]
                delegate: Rectangle {
                    objectName: "ccPrDet_" + modelData[0]
                    readonly property int n: Number(dc.n[modelData[0]]) || 0
                    visible: n > 0
                    width: dc.width; height: 78; radius: 10
                    color: pp.r.ccEoBack; border.width: 1; border.color: pp.r.ccEoLine
                    Rectangle { x: 14; anchors.verticalCenter: parent.verticalCenter; width: Math.max(44, dnT.implicitWidth + 20); height: 44; radius: 22; color: pp.r.ccEoBtn; Text { id: dnT; anchors.centerIn: parent; text: pp.thousands(n); font.family: pp.r.ccEoFont; font.pixelSize: 19; font.bold: true; color: pp.r.ccEoText } }
                    Column {
                        x: 14 + Math.max(44, dnT.implicitWidth + 20) + 14; anchors.verticalCenter: parent.verticalCenter; width: detB.x - x - 10
                        Text { width: parent.width; elide: Text.ElideRight; text: modelData[1]; font.family: pp.r.ccEoFont; font.pixelSize: 19; font.bold: true; color: pp.r.ccEoText }
                        Text { width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: modelData[0] === "new" ? (dc.f && dc.f.words ? dc.f.words.map(function(w) { return "“" + w + "”" }).join(", ") : "") : modelData[2]; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                    }
                    Row {
                        id: detB
                        anchors.right: parent.right; anchors.rightMargin: 11; anchors.verticalCenter: parent.verticalCenter; spacing: 8
                        CcBtn { objectName: "ccPrLook_" + modelData[0]; r: pp.r; off: pp.busy; label: "Look"; onTapped: pp.lookAt({ op: "look", group: modelData[0] }) }
                        CcBtn { objectName: "ccPrFix_" + modelData[0]; visible: modelData[3] !== ""; r: pp.r; on: true; off: pp.busy; label: modelData[3]; onTapped: pp.lookAt({ op: "fixall", group: modelData[0] }) }
                    }
                }
            }
            CcBtn { objectName: "ccPrAgain"; visible: dc.f !== null || !pp.busy; r: pp.r; off: pp.busy; label: "Check again"; onTapped: pp.detect() }
        }
    }
    Component {
        id: lookC
        Column {
            id: lc2
            readonly property var k: pp.lk || ({})
            readonly property string g: String(k.group || "")
            spacing: 10
            Text {
                objectName: "ccPrHead"
                visible: lc2.g === "changed" || lc2.g === "missing" || lc2.g === "gone"
                width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; topPadding: 4
                text: String(lc2.k.head || "") + (lc2.g !== "changed" && lc2.k.sub ? ", " + lc2.k.sub : "") + (lc2.g === "gone" ? "\n" + lc2.k.song + " is not on " + pp.openDrive + "." : "")
                font.family: pp.r.ccEoFont; font.pixelSize: 20; font.bold: true; color: pp.r.ccEoText
            }
            Text { visible: lc2.g === "new" || lc2.g === "missing"; text: "Comment of " + lc2.k.song; textFormat: Text.PlainText; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
            CcComment { visible: lc2.g === "new" || lc2.g === "missing"; width: parent.width; r: pp.r; name: "ccPrLkComment"; before: String(lc2.k.before || ""); mine: String(lc2.k.mine || ""); after: String(lc2.k.after || "") }
            Text { visible: lc2.g === "new"; text: pp.lkMany ? "Which " + (lc2.k.can && lc2.k.can[0] ? lc2.k.can[0].title : "") + "?" : "The pair it found"; textFormat: Text.PlainText; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
            Rectangle {
                objectName: "ccPrLkPair"
                visible: lc2.g === "new" && !pp.lkMany
                width: parent.width; height: 78; radius: 10; color: pp.r.ccEoBack; border.width: 1; border.color: pp.r.ccEoLine
                Column {
                    x: 16; anchors.verticalCenter: parent.verticalCenter; width: parent.width - 32; spacing: 2
                    CcTwo { width: parent.width; r: pp.r; a: String(lc2.k.a || ""); b: String(lc2.k.b || ""); both: lc2.k.both === true }
                    Text { width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: String(lc2.k.sub || ""); font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                }
            }
            Repeater {
                model: lc2.g === "new" && pp.lkMany ? lc2.k.can : []
                delegate: Rectangle {
                    objectName: "ccPrCan" + index
                    readonly property bool on: pp.lkPick === modelData.id
                    width: lc2.width; height: 68; radius: 10
                    color: on ? Qt.rgba(pp.r.ccEoOn.r, pp.r.ccEoOn.g, pp.r.ccEoOn.b, 0.35) : pp.r.ccEoBack
                    border.width: on ? 2 : 1; border.color: on ? "#ffffff" : pp.r.ccEoLine
                    Rectangle { x: 16; anchors.verticalCenter: parent.verticalCenter; width: 34; height: 34; radius: 17; color: parent.on ? "#ffffff" : "transparent"; border.width: parent.on ? 0 : 2; border.color: pp.r.ccEoLine; CcGlyph { anchors.centerIn: parent; visible: parent.parent.on; width: 20; height: 20; kind: "check"; ink: "#0b0f15" } }
                    Column {
                        x: 64; anchors.verticalCenter: parent.verticalCenter; width: parent.width - 80
                        Text { width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: String(modelData.title); font.family: pp.r.ccEoFont; font.pixelSize: 19; font.bold: true; color: pp.r.ccEoText }
                        Text { width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: String(modelData.sub); font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                    }
                    MouseArea { anchors.fill: parent; onClicked: pp.lkPick = modelData.id }
                }
            }
            Text { objectName: "ccPrAlso"; visible: text !== ""; width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: lc2.g === "new" && lc2.k.also ? "This comment stays as it is. Add also writes the pair in the comment of " + lc2.k.also + "." : ""; font.family: pp.r.ccEoFont; font.pixelSize: 15; color: pp.r.ccEoLabel }
            Repeater {
                model: lc2.g === "changed" ? [["Saved pair", lc2.k.saved, "Keep saved", "saved"], ["Comment of " + lc2.k.song, lc2.k.said, "Use comment", "comment"]]
                     : lc2.g === "renamed" ? [["In the comment of " + lc2.k.song, lc2.k.was, "", ""], [String(lc2.k.was || "").indexOf(" ") >= 0 && String(lc2.k.now || "").length > 60 ? "The text now" : "Name of the song now", lc2.k.now, "", ""]] : []
                delegate: Rectangle {
                    objectName: "ccPrTwo" + index
                    width: lc2.width; height: Math.max(78, twC.height + 28); radius: 10; color: pp.r.ccEoBack; border.width: 1; border.color: pp.r.ccEoLine
                    Column {
                        id: twC
                        x: 16; anchors.verticalCenter: parent.verticalCenter; width: parent.width - 32 - (twB.visible ? twB.width + 12 : 0); spacing: 2
                        Text { width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: String(modelData[0]); font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                        Text { width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: String(modelData[1] || ""); font.family: pp.r.ccEoFont; font.pixelSize: 19; font.bold: true; color: pp.r.ccEoText }
                    }
                    CcBtn { id: twB; objectName: "ccPrTake_" + modelData[3]; visible: modelData[2] !== ""; anchors.right: parent.right; anchors.rightMargin: 11; anchors.verticalCenter: parent.verticalCenter; r: pp.r; on: index === 1; off: pp.busy; label: modelData[2]; onTapped: pp.lookDo(modelData[3]) }
                }
            }
        }
    }
    readonly property bool lkMany: !!lk && !!lk.can && lk.can.length > 1
    Component {
        id: lookF
        Row {
            spacing: 10
            Repeater {
                model: ({ "new": [["add", "Add"], ["skip", "Skip"]], changed: [["skip", "Skip"]], missing: [["write", "Write again"], ["without", "Keep without text"], ["remove", "Remove pair"]], renamed: [["update", "Update"], ["skip", "Skip"]], gone: [["keep", "Keep pair"], ["remove", "Remove pair"]] })[pp.lk ? pp.lk.group : ""] || []
                delegate: CcBtn { objectName: "ccPrDo_" + modelData[0]; r: pp.r; on: index === 0 && modelData[0] !== "skip"; off: pp.busy || (modelData[0] === "add" && pp.lkMany && pp.lkPick === 0); label: modelData[1]; onTapped: pp.lookDo(modelData[0]) }
            }
        }
    }
    // ---- ways to mix ----
    Component {
        id: waysC
        Column {
            id: wc
            spacing: 10
            Repeater {
                model: [["On", true], ["Off", false]]
                delegate: Column {
                    id: wg
                    readonly property bool isOn: modelData[1]
                    readonly property var l: pp.opt ? (pp.opt.ways || []).filter(function(w) { return (w.on === true) === wg.isOn }) : []
                    width: wc.width; spacing: 10; visible: l.length > 0
                    Text { text: modelData[0]; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                    Grid {
                        width: parent.width; columns: 3; spacing: 10
                        Repeater {
                            model: wg.l
                            delegate: CcWay { objectName: "ccPrWay_" + modelData.id; width: (wc.width - 20) / 3; r: pp.r; w: modelData; tick: wg.isOn; dim: !wg.isOn; own: modelData.own === true; onTapped: if (!pp.busy) pp.setWay({ id: modelData.id, on: !wg.isOn }); onEdit: pp.wayOpen(modelData) }
                        }
                    }
                }
            }
            CcBtn { objectName: "ccPrMake"; r: pp.r; on: true; label: "+ Make your own"; onTapped: pp.wayOpen(null) }
        }
    }
    Component {
        id: wayC
        Column {
            spacing: 12
            Text { text: "Name"; font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
            Rectangle {
                objectName: "ccPrWayName"
                width: parent.width; height: 60; radius: 10
                color: pp.r.ccEoBack; border.width: 1; border.color: pp.r.ccEoLine
                Text { x: 16; width: parent.width - 32; height: parent.height; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight; textFormat: Text.PlainText; text: pp.way && pp.way.name ? pp.way.name : "Tap to type a name"; font.family: pp.r.ccEoFont; font.pixelSize: 20; font.bold: !!(pp.way && pp.way.name); color: pp.way && pp.way.name ? pp.r.ccEoText : pp.r.ccEoLabel }
                MouseArea { anchors.fill: parent; onClicked: pp.wayName() }
            }
            Row {
                spacing: 14
                Rectangle {
                    width: 84; height: 84; radius: 10; color: "#1a222d"; border.width: 1; border.color: pp.r.ccEoLine
                    CcIcon { anchors.centerIn: parent; width: 52; height: 52; visible: !!(pp.way && pp.way.icon); r: pp.r; icon: pp.way ? String(pp.way.icon) : ""; ink: pp.way ? pp.way.color : "#ffffff" }
                    Text { anchors.centerIn: parent; visible: !(pp.way && pp.way.icon); text: "?"; font.pixelSize: 28; font.bold: true; color: pp.r.ccEoLabel }
                    MouseArea { anchors.fill: parent; onClicked: pp.go("icon") }
                }
                CcBtn { objectName: "ccPrWayIcon"; anchors.verticalCenter: parent.verticalCenter; r: pp.r; label: pp.way && pp.way.icon ? "Change icon" : "Choose icon"; onTapped: pp.go("icon") }
                CcBtn {
                    objectName: "ccPrWayColour"
                    anchors.verticalCenter: parent.verticalCenter; width: 150; r: pp.r; label: "      Colour"; onTapped: pp.go("colour")
                    Rectangle { x: 18; anchors.verticalCenter: parent.verticalCenter; width: 28; height: 28; radius: 6; color: pp.way ? pp.way.color : "#888888"; border.width: 1; border.color: "#66ffffff" }
                }
            }
        }
    }
    Component {
        id: wayF
        Item {
            height: 56
            Row {
                spacing: 10
                CcBtn { objectName: "ccPrWaySave"; r: pp.r; on: true; off: pp.busy || !pp.way || !pp.way.name || !pp.way.icon; label: "Save"; onTapped: { var w = { name: pp.way.name, icon: pp.way.icon, color: pp.way.color, on: true }; if (pp.way.id) w.id = pp.way.id; pp.setWay(w, "ways") } }
                CcBtn { objectName: "ccPrWayCancel"; r: pp.r; label: "Cancel"; onTapped: pp.go("ways") }
            }
            CcBtn { objectName: "ccPrWayGone"; visible: !!(pp.way && pp.way.id); anchors.right: parent.right; r: pp.r; off: pp.busy; ink: "#ff9f8f"; label: "Remove"; onTapped: pp.setWay({ id: pp.way.id, gone: true }, "ways") }
        }
    }
    Component {
        id: iconC
        CcIconGrid { r: pp.r; name: "ccPrIcon_"; open: true; cur: pp.way ? String(pp.way.icon) : ""; onPicked: function(icon) { pp.wayIcon(icon) } }
    }
    Component {
        id: colourC
        Column {
            spacing: 14
            CcPresets { width: parent.width; r: pp.r; name: "ccPrPreset_"; cur: pp.way ? pp.way.color : ""; onPicked: function(hex) { pp.hslOf(hex); pp.wayColour(hex) } }
            CcHsl {
                width: parent.width; r: pp.r; name: "ccPrSlider"; hue: pp.hue; sat: pp.sat; lig: pp.lig; cur: pp.way ? pp.way.color : ""
                onSlid: function(k, v, done) { if (k === 0) pp.hue = v * 360; else if (k === 1) pp.sat = v; else pp.lig = v; pp.wayColour(pp.r.ccHslHex(pp.hue, pp.sat, pp.lig)) }
            }
        }
    }
    Component { id: colourF; Row { CcBtn { objectName: "ccPrColourDone"; r: pp.r; on: true; label: "Done"; onTapped: pp.go("way") } } }
    // ---- Track Info: the pairs of this song ----
    Component {
        id: listC
        Column {
            id: lc
            readonly property string why: !pp.song ? (pp.songWhy !== "" ? pp.songWhy : "Can't tell which track this is") : pp.me && pp.me.why ? (pp.me.why.indexOf("rekordbox export") >= 0 ? "This song comes from a rekordbox export, so it can't have pairs." : pp.me.why.indexOf("rekordbox colours") >= 0 ? "This stick shows rekordbox colours, so this song can't have pairs. Choose something else for the stick under More, rekordbox options." : String(pp.me.why)) : ""
            Text {
                objectName: "ccPrWhy"
                visible: lc.why !== "" || (pp.me !== null && pp.list.length === 0)
                width: parent.width; topPadding: 24; bottomPadding: 24; horizontalAlignment: Text.AlignHCenter; wrapMode: Text.Wrap; textFormat: Text.PlainText
                text: lc.why !== "" ? lc.why : "No pairs with this song yet."
                font.family: pp.r.ccEoFont; font.pixelSize: 19; color: pp.r.ccEoText
            }
            Repeater {
                model: lc.why === "" ? pp.list : []
                delegate: Item {
                    objectName: "ccPrPair" + index
                    width: lc.width; height: 80
                    CcIcon { x: 8; anchors.verticalCenter: parent.verticalCenter; width: 38; height: 38; visible: !!(modelData.how && modelData.how.icon); r: pp.r; icon: modelData.how && modelData.how.icon ? String(modelData.how.icon) : ""; ink: modelData.how && modelData.how.color ? String(modelData.how.color) : "#ffffff" }
                    CcGlyph { x: 14; anchors.verticalCenter: parent.verticalCenter; width: 26; height: 26; visible: !(modelData.how && modelData.how.icon); kind: modelData.rel === "with" ? "both" : "arrow"; ink: pp.r.ccEoLabel }
                    Column {
                        x: 64; anchors.verticalCenter: parent.verticalCenter; width: parent.width - 64 - chB.width - 16
                        Text { width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: modelData.rel + " " + modelData.title; font.family: pp.r.ccEoFont; font.pixelSize: 20; font.bold: true; color: pp.r.ccEoText }
                        Text { visible: text !== ""; width: parent.width; elide: Text.ElideRight; textFormat: Text.PlainText; text: String(modelData.sub || ""); font.family: pp.r.ccEoFont; font.pixelSize: 16; color: pp.r.ccEoLabel }
                    }
                    CcBtn { id: chB; objectName: "ccPrChange" + index; anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter; r: pp.r; off: pp.busy; label: "Change"; onTapped: pp.open(pp.drive, modelData.n) }
                    Rectangle { anchors.bottom: parent.bottom; width: parent.width; height: 1; color: pp.r.ccEoLine; opacity: 0.6 }
                }
            }
        }
    }
    Component {
        id: listF
        Item {
            readonly property bool ok: pp.song !== null && pp.me !== null && !pp.me.why
            height: ok ? 56 : 1
            CcBtn { objectName: "ccPrNew"; visible: parent.ok; x: pp.list.length > 0 ? 0 : (parent.width - width) / 2; r: pp.r; on: true; off: pp.busy; label: "New pair"; onTapped: pp.newHere() }
        }
    }
}
