    // ---- storm (browse-storm.sh puts this file into ui-monkey-probe.qml, which has the touches, the scene and the home check) ------
    // A DJ in a hurry with three drives, the services and the browser. An action is a list of plain values, [name, numbers...,
    // pause after it in ms], drawn from the seed; what it touches is worked out from the numbers and the screen when it runs, so
    // the ACT lines of a crashed run can be played again as they are (replayList).
    readonly property string control: "http://127.0.0.1:9101" // fake-edisksd.py
    readonly property string services: "http://127.0.0.1:9100" // tidal-stems-mock.py
    readonly property var replayList: @REPLAY@   // {start: state, acts: [...]} or null
    readonly property var stormDrives: ["BIG", "RB", "SMALL"]
    property var inDrives: []
    property var mountedDrives: []
    property int stormN: 0
    property bool stormReady: false
    property double lastBeat: 0
    property double lastSaid: 0
    property string lastAct: "none"
    property string lastKind: ""
    property int pictures: 0
    property int replayRound: 0
    property var items: ({})
    readonly property int episodeActions: 40

    // The screen counts as frozen when nothing ran on its thread for 5 s; the runner takes a silent log for a hang.
    Timer {
        interval: 250; repeat: true; running: probe.mode === "storm"
        onTriggered: {
            const now = Date.now()
            if (probe.lastBeat && now - probe.lastBeat > 5000) probe.say("FREEZE|" + (now - probe.lastBeat) + "|" + probe.lastAct)
            probe.lastBeat = now
            if (now - probe.lastSaid > 5000) { probe.lastSaid = now; probe.say("BEAT|" + probe.stormN) }
        }
    }
    function ask(url, done) {
        const x = new XMLHttpRequest()
        x.onreadystatechange = function () {
            if (x.readyState !== 4) return
            let v = null
            try { v = JSON.parse(x.responseText) } catch (e) {}
            if (v && v.in) { inDrives = v.in; mountedDrives = v.mounted }
            if (done) done(v)
        }
        x.open("GET", url)
        x.send()
    }
    function kept(name, from) { // a named item, looked up again only when it has gone or is hidden
        const o = items[name]
        try { if (o && o.objectName === name && o.width > 0 && o.visible) return o } catch (e) {}
        items[name] = named(name, from)
        return items[name]
    }
    function box(o) { const p = o.mapToItem(area, 0, 0); return { x: p.x, y: p.y, w: o.width, h: o.height } }
    function treeBox() { // the column with the playlists; the left third when it has no name of its own
        const t = kept("Browser_Playlist_Tree")
        return t ? box(t) : { x: 0, y: area.height * 0.12, w: area.width * 0.31, h: area.height * 0.8 }
    }
    function listBox() {
        const t = kept("Browser_TrackList")
        return t ? box(t) : { x: area.width * 0.33, y: area.height * 0.12, w: area.width * 0.6, h: area.height * 0.8 }
    }
    function sourceRows() {
        const out = []
        for (let i = 0; i < connSources.count; i++) { const it = connSources.itemAt(i); if (it) out.push(it.rowName) }
        return out
    }
    function sourceIndex(name) { return sourceRows().findIndex(function (n) { return n.toLowerCase().indexOf(name.toLowerCase()) >= 0 }) }
    function bsc() { return Planck.librarianController.browserSourceControllerPtr() }
    function currentDevice() { const t = tr("/Client/Librarian/DevicesController/CurrentDevice"); return t ? String(t.string || "") : "" }
    function collection() { const t = tr("/Client/Librarian/Collections"); return t ? String(t.string || "") : "" }
    function browsing() { const t = tr("/GUI/ShowBrowseView"); return !!(t && t.state) }
    function depthNow() { // of the list the DJ has open, 0 when there is none
        const t = kept("Browser_Playlist_Tree"), v = t ? scan(t, function (o) { return o.objectName === "Browser_Collection_StackView" && o.depth > 0 }, 3000) : null
        return v ? v.depth : 0
    }
    function rowsNow() { const l = kept("Browser_TrackList"); return l && l.rowCount !== undefined ? l.rowCount : -1 }
    function stormState() { return { box: dialogs().length, depth: depthNow(), rows: rowsNow(), in: inDrives, device: currentDevice().slice(-28), collection: collection(), browsing: browsing(), wide: PlanckGUI.views.browseViewController.showExtendedTrackList } }
    // Touches at a place worked out when their turn comes.
    function tapAt(where, hold) {
        let p = null
        add("press", hold || 60, function () { p = where(); if (p) press(area, Math.max(1, Math.min(area.width - 2, p[0])), Math.max(1, Math.min(area.height - 2, p[1]))) })
        add("release", 20, function () { if (p) release(area, Math.max(1, Math.min(area.width - 2, p[0])), Math.max(1, Math.min(area.height - 2, p[1]))) })
    }
    function swipeAt(where, steps, wait) { // where() -> [x0, y0, x1, y1]
        let p = null
        const c = function (v, m) { return Math.max(1, Math.min(m - 2, v)) }
        add("press", 16, function () { p = where(); if (p) press(area, c(p[0], area.width), c(p[1], area.height)) })
        for (let i = 1; i <= steps; i++) {
            const k = i / steps
            add("move", wait || 14, function () { if (p) move(area, c(p[0] + (p[2] - p[0]) * k, area.width), c(p[1] + (p[3] - p[1]) * k, area.height)) })
        }
        add("release", 20, function () { if (p) release(area, c(p[2], area.width), c(p[3], area.height)) })
    }
    function key(c) { // QtTest knows ASCII keys only and ends the program at any other
        if (c.charCodeAt(0) < 128) { ev.keyClickChar(c, Qt.NoModifier, -1); return }
        const f = kept("SearchField")
        if (f && typeof f.text === "string") f.text += c
    }
    function centre(o) { if (!o) return null; const b = box(o); return [b.x + b.w / 2, b.y + b.h / 2] }
    function all(name, limit) {
        const out = []
        scan(probe.Window.window.contentItem, function (o) { if (String(o.objectName).indexOf(name) === 0 && o.width > 0 && o.height > 0) out.push(o); return out.length >= (limit || 40) }, 40000)
        return out
    }
    function chosen(list, r) { return list.length ? list[Math.min(list.length - 1, Math.floor(r * list.length))] : null }

    function listRow(n) { // [left, middle, width] of the n-th playlist on the screen, the Stems row left out
        const t = treeBox(), rows = all("Browser_Collection_StackView_ViewDelegate").filter(function (x) { return !x.isStemslist && box(x).y >= t.y + 60 })
        rows.sort(function (a, b) { return box(a).y - box(b).y })
        if (!rows.length) return null
        const b = box(rows[n % rows.length])
        return [b.x, b.y + b.h / 2, b.w]
    }
    function clearTheWay() { // message boxes answered with their harmless button, pages closed
        add("close", 150, function () { homeTry = 0; homeSeen = ""; closeAll() })
        for (let i = 0; i < 4; i++) tapAt(function () { const b = dialogs().length ? dialogButton() : null; homeTry++; return centre(b) })
        add("cleared", 250, function () {})
    }
    function editList(drive) { // the playlists of a drive that has some, in edit mode
        clearTheWay()
        add("drive", 1, function () {
            const n = sourceIndex(drive)
            if (n >= 0 && currentDevice().indexOf(drive) < 0) { bsc().select(bsc().connectedSourceModel().index(n, 0)); nextGap = 900 }
        })
        add("top", 450, function () {
            PlanckGUI.views.browseViewController.showExtendedTrackList = false
            if (!browsing() || collection() !== CollectionNameCraylist) browse(CollectionNameCraylist)
            for (let i = depthNow(); i > 1; i--) fire("/Qml/ControlFocus/Back")
        })
        add("edit mode", 450, function () { setState("/Client/Librarian/SongEditMode", true) })
    }
    function editEnds() { add("edit mode off", 100, function () { setState("/Client/Librarian/SongEditMode", false) }) }
    function driveGoes(pulled) { // the one the lists are of
        add("drive goes", 1, function () {
            const d = driveOf({ device: currentDevice() })
            if (!d) return
            if (pulled) ask(control + "/pull?d=" + d)
            else Planck.librarianController.devicesController.ejectDevice("/media/" + d)
        })
    }

    // ---- what a DJ does: weight, how to draw it, how to do it -----------------------------------------------------------------
    readonly property var collections: [CollectionNameCraylist, CollectionNameCraylist, CollectionNameCraylist, CollectionNameCraylist, CollectionNameSearch, CollectionNameSearch,
        CollectionNameFiles, CollectionNamePreparelist, CollectionNameHistory]
    readonly property var options: ["analyzePlaylist", "browserDualColumn", "tracklistWaveform", "remoteLoad"]
    readonly property var typed: ["big", "0001", "a", "é", "mix", "zzz", "rek", "small 0", "list", " "]
    readonly property var stormKinds: ({
        source: [12, function () { return [pick(stormDrives.concat(["BIG", "BIG", "Demo", "Tidal", ""])), rand() < 0.5 ? 1 : 0] }, function (d) {
            const by = d[0]
            const pickRow = function () { const n = by ? sourceIndex(by) : Math.floor(connSources.count / 2); return n < 0 ? 0 : n }
            if (!d[1]) { add("source", 1, function () { if (connSources.count) bsc().select(bsc().connectedSourceModel().index(pickRow(), 0)) }); return }
            add("menu", 350, function () { const v = PlanckGUI.views.sourceScreenView; if (!v.visible) v.onQuickSourceButtonClicked() })
            tapAt(function () { return centre(all("ConnectedSourceDelegate")[pickRow()]) })
        }],
        // What a tap on a service's row does (the pack's own sources live there); its lists then load page by page while the DJ goes on.
        service: [hasPack ? 8 : 0, function () { return [rand() < 0.7 ? "tidal" : "deezer", rand() < 0.3 ? 1 : 0] }, function (d) {
            add("service", 1, function () {
                setState("/GUI/ShowBrowseView", true)
                tr("/Client/Librarian/CollectionCategories").string = CollectionCategoryStreaming
                tr("/Client/Librarian/Collections").string = d[1] ? CollectionNameStreamingSearch : CollectionNameStreamingPlaylists
                if (typeof root.scOpen === "function") root.scOpen(d[0])
            })
        }],
        dive: [16, function () { return [rand(), rand(), rand(), 1 + irand(3)] }, function (d) { // down the folders, each as soon as it is there
            add("playlists", 250, function () {
                PlanckGUI.views.browseViewController.showExtendedTrackList = false
                if (!browsing() || collection() !== CollectionNameCraylist) browse(CollectionNameCraylist)
            })
            for (let i = 0; i < d[3]; i++) {
                const r = d[i]
                tapAt(function () { const b = treeBox(); return [b.x + b.w * 0.4, b.y + 84 + (b.h - 90) * r * 0.8] })
                add("deeper", i + 1 < d[3] ? 480 : 20, function () {})
            }
        }],
        open: [14, function () { return [rand(), rand() < 0.75 ? 0.4 : 0.93] }, function (d) { tapAt(function () { const b = treeBox(); return [b.x + b.w * d[1], b.y + 84 + (b.h - 90) * d[0] * 0.8] }) }],
        back: [11, function () { return [] }, function () { tapAt(function () { const b = treeBox(); return [b.x + b.w * 0.25, b.y + 38] }) }],
        backbutton: [4, function () { return [1 + irand(3)] }, function (d) { for (let i = 0; i < d[0]; i++) add("back", 40, function () { fire("/Qml/ControlFocus/Back") }) }],
        tree: [6, function () { return [rand(), rand(), 3 + irand(5)] }, function (d) { swipeAt(function () { const b = treeBox(); return [b.x + b.w * 0.5, b.y + 90 + (b.h - 100) * d[0], b.x + b.w * 0.5, b.y + 90 + (b.h - 100) * d[1]] }, d[2]) }],
        fling: [8, function () { return [rand(), rand(), 2 + irand(5)] }, function (d) { swipeAt(function () { const b = listBox(); return [b.x + b.w * 0.5, b.y + b.h * d[0], b.x + b.w * 0.5, b.y + b.h * d[1]] }, d[2]) }],
        row: [5, function () { return [rand(), rand() < 0.3 ? 900 : 60] }, function (d) { tapAt(function () { const b = listBox(); return [b.x + b.w * 0.45, b.y + b.h * d[0]] }, d[1]) }],
        preview: [5, function () { return [rand()] }, function (d) { tapAt(function () { const b = listBox(); return [b.x + 38, b.y + b.h * d[0]] }) }],
        swipe: [6, function () { return [rand(), rand() < 0.5 ? 1 : -1, 0.12 + rand() * 0.6] }, function (d) { swipeAt(function () { const b = listBox(), y = b.y + b.h * d[0]; return d[1] > 0 ? [b.x + b.w * 0.15, y, b.x + b.w * (0.15 + d[2]), y] : [b.x + b.w * 0.85, y, b.x + b.w * (0.85 - d[2]), y] }, 6) }],
        collection: [8, function () { return [irand(collections.length)] }, function (d) { add("collection", 1, function () { setState("/GUI/ShowBrowseView", true); const c = tr("/Client/Librarian/CollectionCategories"), t = tr("/Client/Librarian/Collections"); if (c) c.string = CollectionCategoryPlanck; if (t) t.string = collections[d[0]] }) }],
        type: [6, function () { return [pick(typed), irand(4)] }, function (d) {
            tapAt(function () { return centre(kept("SearchField")) })
            add("keyboard", 150, function () {})
            for (let i = 0; i < d[1]; i++) add("delete", 30, function () { ev.keyClick(Qt.Key_Backspace, Qt.NoModifier, -1) })
            for (const c of d[0]) add("key", 45, function () { key(c) })
        }],
        filter: [5, function () { return [rand(), rand()] }, function (d) {
            for (const r of d.slice(0, 2)) { tapAt(function () { const p = named("Browser_TrackList_Filters"); if (!p) return null; const b = box(p); return [b.x + b.w * 0.4, b.y + 40 + (b.h - 60) * r] }); add("filter", 250, function () {}) }
        }],
        sort: [4, function () { return [rand(), rand() < 0.3 ? 1 : 0] }, function (d) {
            tapAt(function () { return centre(kept(d[1] ? "Browser_TrackList_SortMenuSortOrderButton" : "Browser_TrackList_SortMenuButton")) })
            if (!d[1]) { add("sort menu", 300, function () {}); tapAt(function () { return centre(chosen(all("SortMenu_Button_"), d[0])) }) }
        }],
        load: [6, function () { return [1 + irand(decks)] }, function (d) { add("load", 1, function () { setState("/Client/Librarian/LoadToDeck" + d[0], false); setState("/Client/Librarian/LoadToDeck" + d[0], true) }) }],
        trackinfo: [3, function () { return [rand() < 0.4 ? 1 : 0] }, function (d) {
            add("track info", 500, function () { fire("/GUI/Scripted/ShowTrackInfo") })
            if (d[0]) { tapAt(function () { return centre(chosen(all("TrackInfo_Edit", 4), 0.3)) }); add("keyboard", 200, function () {}); for (const c of "ab") add("key", 40, function () { key(c) }) }
        }],
        browser: [6, function () { return [] }, function () { add("browser", 1, function () { setState("/GUI/ShowBrowseView", !browsing()) }) }],
        wide: [3, function () { return [] }, function () { add("wide", 1, function () { const v = PlanckGUI.views.browseViewController; v.showExtendedTrackList = !v.showExtendedTrackList }) }],
        layer: [layerControls ? 2 : 0, function () { return [] }, function () { add("layer", 1, function () { fire("/GUI/ShowLayerB") }) }],
        center: [4, function () { return [irand(4), irand(7)] }, function (d) { add("centre", 1, function () { const cc = PlanckGUI.views.controlCenter; if (cc.isOpen) cc.close(); else ccPage([ControlCenterTabNameControlCenter, ControlCenterTabNameLayout, ControlCenterTabNameUserProfile, ControlCenterTabNameSettings][d[0]], d[0] > 1 ? d[1] : -1) }) }],
        view: [3, function () { return [irand(2), irand(2)] }, function (d) { add("view", 1, function () { deckView(d[0], d[1]) }) }],
        encoder: [6, function () { return [(1 + irand(8)) * (rand() < 0.35 ? -1 : 1), rand() < 0.5 ? 1 : 0] }, function (d) {
            for (let i = 0; i < Math.abs(d[0]); i++) add("turn", 22, function () { turn(d[0] > 0 ? 1 : -1) })
            if (d[1]) add("press", 30, function () { fire("/Qml/ControlFocus/Action") })
        }],
        tap: [4, function () { return [rand(), rand()] }, function (d) { tapAt(function () { return [area.width * d[0], area.height * d[1]] }) }],
        dialog: [6, function () { return [rand()] }, function (d) { tapAt(function () { const l = dialogs(); if (!l.length) return null; const b = []; scan(l[l.length - 1], function (x) { if (typeof x.clicked === "function" && x.width > 0 && x.enabled) b.push(x) }, 3000); return centre(chosen(b, d[0])) }) }],
        // A playlist is made, or the first one deleted: only a row that is there, as on the screen (Engine reads an empty index blindly).
        list: [2, function () { return [rand() < 0.6 ? 1 : 0] }, function (d) { add("list", 1, function () { const c = named("Browser_Craylists"); if (!c || !c.controller) return; if (d[0]) c.controller.createList(c.rootModelIndex, "Storm " + stormN); else if (c.model && c.model.rowCount(c.rootModelIndex) > 0) c.controller.removeList(c.model.index(0, 0, c.rootModelIndex)) })}],
        // Two that ended stock's Engine (#336): the drive goes while "Removed" still slides over a playlist, and while a finger holds one.
        remove: [4, function () { return [1 + irand(2), irand(600), rand() < 0.5 ? 1 : 0, rand() < 0.5 ? "BIG" : "SMALL"] }, function (d) {
            editList(d[3])
            swipeAt(function () { const q = listRow(d[0]); return q ? [q[0] + q[2] * 0.85, q[1], q[0] + q[2] * 0.1, q[1]] : null }, 8, 20)
            add("asked", 550, function () {})
            add("picture", 1, function () { if (pictures++ < 3) shot("remove") })
            tapAt(function () {
                const l = dialogs(), b = []
                for (const q of l) scan(q, function (x) { if (typeof x.clicked === "function" && x.width > 0 && x.enabled) b.push(x) }, 3000)
                const yes = b.find(function (x) { return /^(yes|s\u00ed|\u662f)$/i.test(caption(x)) })
                say("REMOVE|" + (yes ? "yes" : "no question on the screen"))
                return centre(yes)
            })
            add("sliding", d[1], function () {})
            driveGoes(d[2])
            editEnds()
        }],
        drag: [4, function () { return [1 + irand(2), irand(1200), rand() < 0.5 ? 1 : 0, rand() < 0.5 ? "BIG" : "SMALL"] }, function (d) {
            let q = null
            editList(d[3])
            add("hold", 700, function () { q = listRow(d[0]); if (q) press(area, q[0] + q[2] / 2, q[1]) })
            for (let i = 1; i <= 5; i++) add("drag", 40, function () { if (q) move(area, q[0] + q[2] / 2, q[1] + 14 * i) })
            add("picture", 1, function () { if (pictures++ < 3) shot("drag"); const t = named("DragHandle"); say("DRAG|" + (t && t.isDragged ? "held" : "no playlist under the finger")) })
            driveGoes(d[2])
            add("still held", d[1], function () {})
            add("lift", 60, function () { if (q) release(area, q[0] + q[2] / 2, q[1] + 70) })
            editEnds()
        }],
        edit: [1, function () { return [] }, function () { add("edit mode", 1, function () { const t = tr("/Client/Librarian/SongEditMode"); if (t) t.state = !t.state }) }],
        eject: [5, function () { return [pick(stormDrives), rand() < 0.5 ? 1 : 0] }, function (d) {
            const at = function () { return sourceIndex(d[0]) }
            if (!d[1]) { add("eject", 1, function () { if (at() >= 0) bsc().detach(bsc().connectedSourceModel().index(at(), 0)) }); return }
            add("menu", 400, function () { const v = PlanckGUI.views.sourceScreenView; if (!v.visible) v.onQuickSourceButtonClicked() })
            tapAt(function () { const row = at() < 0 ? null : all("ConnectedSourceDelegate")[at()]; return row ? centre(named("SourceSelect_ListDelegate_EjectButton", row)) : null })
        }],
        pull: [5, function () { return [pick(stormDrives)] }, function (d) { add("pull", 1, function () { ask(control + "/pull?d=" + d[0]) }) }],
        pulltwo: [1, function () { return [irand(3)] }, function (d) { add("pull two", 1, function () { for (let i = 0; i < 3; i++) if (i !== d[0]) ask(control + "/pull?d=" + stormDrives[i]) }) }],
        plug: [4, function () { return [pick(stormDrives)] }, function (d) { add("plug", 1, function () { ask(control + "/plug?d=" + d[0]) }) }],
        slow: [hasPack ? 1 : 0, function () { return [pick([0, 0, 0, 1500, 6000, 40000]), rand() < 0.2 ? 1 : 0] }, function (d) { add("slow service", 1, function () { ask(services + "/agent/slow?ms=" + d[0] + "&fail=" + d[1]) }) }],
        // Playlist Bank: a drive (held in the source menu) or the view on a button, and the buttons in a hurry. Every model has the
        // properties, only the second generation has the buttons.
        bank: [12, function () { const r = rand(); return [r < 0.7 ? "Recall" : r < 0.95 ? "Store" : "Remove", pick(["A", "B", "C"]), rand() < 0.5 ? pick(stormDrives) : ""] }, function (d) {
            if (d[0] === "Store" && d[2]) add("menu", 350, function () {
                const v = PlanckGUI.views.sourceScreenView, n = sourceIndex(d[2]), t = tr("/GUI/Views/BrowserSource/Index")
                if (!v.visible) v.onQuickSourceButtonClicked()
                if (t && n >= 0) t.unnormalized = n
            })
            add("bank", 1, function () { fire("/Client/Librarian/PlaylistBank/" + d[0] + d[1]) })
        }],
        // #601: the Playlist Bank buttons on the screen, with a finger: a tap, a hold, the same with SHIFT, and a finger that slides off. Only with
        // the buttons on (playlist_buttons=1); off, the weight is nothing and a seed draws what it drew before.
        banktap: [hasPack && typeof root !== "undefined" && root.scPlaylistButtons ? 14 : 0, function () { return [pick(["A", "B", "C"]), rand(), rand() < 0.25 ? 1 : 0] }, function (d) {
            const at = function () { return centre(named("EngineX_PlaylistButton" + d[0])) }
            const held = d[1] < 0.55 ? 60 : d[1] < 0.8 ? 700 : 0
            if (d[2]) add("shift", 40, function () { setState("/GUI/Scripted/EngineXShift", true) })
            if (held) tapAt(at, held)
            else swipeAt(function () { const q = at(); return q ? [q[0], q[1], q[0] + (d[1] < 0.9 ? 0 : 260), q[1] + (d[1] < 0.9 ? 130 : 0)] : null }, 4, d[1] < 0.95 ? 14 : 180)
            if (d[2]) add("shift off", 20, function () { setState("/GUI/Scripted/EngineXShift", false) })
        }],
        // Settings that rebuild the lists or read them again. Every start has its own mix of them (stormMore).
        option: [hasPack ? 1.5 : 0, function () { return [irand(options.length), rand() < 0.6 ? 1 : 0] }, function (d) { add("option", 150, function () { if (typeof root.scCall === "function") root.scCall(options[d[0]] + "=" + d[1]) }) }],
        lang: [hasPack ? 0.4 : 0, function () { return [pick(languages)] }, function (d) { add("lang", 300, function () { setLang(d[0]) }) }]
    })
    function drawAction() {
        // A drive that is out comes back soon: a storm without drives finds nothing.
        const out = stormDrives.filter(function (n) { return mountedDrives.indexOf(n) < 0 })
        let name = ""
        if (out.length && rand() < 0.07 * out.length) { lastKind = "plug"; return ["plug", pick(out), pause()] }
        if (rand() < 0.6 && dialogs().length) return ["dialog", Math.round(rand() * 1000) / 1000, pause()] // it takes every touch until it is answered
        if (!browsing() && rand() < 0.3) return ["browser", pause()] // closed: open again before long
        if (PlanckGUI.views.browseViewController.showExtendedTrackList && rand() < 0.3) return ["wide", pause()] // so the folders are back
        // The next thing while the last list still slides (about 0.4 s): where the faults are.
        const slides = ["dive", "open", "back", "backbutton", "source", "collection"].indexOf(lastKind) >= 0
        if (lastKind === "dive" && rand() < 0.45) name = "back"
        else if (slides && rand() < (lastKind === "back" ? 0.55 : 0.3)) name = pick(["source", "source", "back", "collection", "eject", "pull", "browser", "filter", hasPack ? "service" : "source"])
        if (["plug", "pull", "eject", "pulltwo"].indexOf(lastKind) >= 0 && rand() < 0.4) name = rand() < 0.7 ? "source" : "bank"
        let sum = 0
        for (const k in stormKinds) sum += stormKinds[k][0]
        let r = rand() * sum
        for (const k in stormKinds) { r -= stormKinds[k][0]; if (r < 0) { name = name || k; break } }
        lastKind = name || "back"
        return [lastKind].concat(stormKinds[lastKind][1]().map(function (v) { return typeof v === "number" ? Math.round(v * 1000) / 1000 : v }), [lastKind === "back" && rand() < 0.7 ? irand(380) : pause()])
    }
    function pause() { const r = rand(); return r < 0.35 ? irand(60) : r < 0.75 ? 60 + irand(340) : r < 0.92 ? 400 + irand(300) : 1500 }
    function perform(act) {
        const gap = act[act.length - 1], kind = stormKinds[act[0]]
        add("act", 1, function () { stormN++; lastAct = JSON.stringify(act); say("ACT|" + stormN + "|" + lastAct + "|" + JSON.stringify(stormState())) })
        if (kind) kind[2](act.slice(1, -1))
        add("pause", gap, function () {})
    }
    function driveOf(state) { return stormDrives.find(function (d) { return String(state.device).indexOf(d) >= 0 }) || "" }
    function align(state) { // a replay: the source, the browser and its page as they were before this action, when they are not
        add("align", 1, function () {
            const d = driveOf(state), n = d ? sourceIndex(d) : -1
            if (n >= 0 && currentDevice().indexOf(d) < 0) { bsc().select(bsc().connectedSourceModel().index(n, 0)); nextGap = 700 }
            if (browsing() !== state.browsing) setState("/GUI/ShowBrowseView", state.browsing)
            const v = PlanckGUI.views.browseViewController
            if (state.wide !== undefined && v.showExtendedTrackList !== state.wide) v.showExtendedTrackList = state.wide
            const t = tr("/Client/Librarian/Collections")
            if (t && state.collection && t.string !== state.collection) t.string = state.collection
        })
    }
    function plugged(names) { return names.every(function (n) { return sourceIndex(n) >= 0 }) }
    function qDrives(names, timeout) {
        add("drives", 300, function () { for (const n of stormDrives) if (names.indexOf(n) >= 0) ask(control + "/plug?d=" + n); else ask(control + "/pull?d=" + n) }, function () { return plugged(names) })
        add("drives in", 100, function () { say("DRIVES|" + names.join(",") + "|" + sourceRows().join(",")) })
    }
    function stormMore() {
        if (soakRounds) { eveningMore(); return }
        if (!stormReady) {
            stormReady = true
            const start = replayList ? replayList.start : null
            qHome("storm")
            qDrives(start ? start.in : stormDrives)
            add("first source", 900, function () { const n = sourceIndex(start && start.device ? driveOf(start) || "Demo" : "BIG"); if (n >= 0) bsc().select(bsc().connectedSourceModel().index(n, 0)); browse(start && start.collection ? start.collection : CollectionNameCraylist) })
            add("browser", 300, function () { setState("/GUI/ShowBrowseView", start ? !!start.browsing : true); shot("storm-start") })
            if (!replayList && hasPack) for (let i = 0; i < options.length; i++) if (rand() < 0.5) { const n = i; add("option", 200, function () { say("OPTION|" + options[n]); root.scCall(options[n] + "=1") }) }
            add("storm", 1, function () { say("STORM|" + (replayList ? "replay of " + replayList.acts.length : "seed @SEED@")); monkeyEnd = Date.now() + seconds * 1000 })
            return
        }
        if (replayList && replayRound < 6) { // six times over: the pauses are never quite the same
            if (replayRound++) { qHome("replay " + replayRound); qDrives(replayList.start.in) }
            replayList.acts.forEach(function (a, i) { if (replayList.states) align(replayList.states[i]); perform(a) })
            return
        }
        if (replayList || Date.now() >= monkeyEnd) {
            finished = true
            qHome("storm end")
            qAlive("storm end")
            add("done", 300, function () { say("DONE|actions=" + stormN + "|stuck=" + stuck + "|dead=" + dead + "|errors=" + errors) })
            return
        }
        // Every 40 actions everything is closed as a DJ would and the screen has to answer. All drives are back for half of them.
        if (stormN && !(stormN % episodeActions) && episode !== stormN / episodeActions) {
            episode = stormN / episodeActions
            qHome("storm " + stormN)
            qAlive("storm " + stormN)
            if (rand() < 0.5) add("all drives", 1200, function () { for (const n of stormDrives) if (mountedDrives.indexOf(n) < 0) ask(control + "/plug?d=" + n) })
            add("open", 400, function () { browse(CollectionNameCraylist) })
            if (episode % 5 === 1) add("picture", 200, function () { shot("storm-" + stormN) })
            return
        }
        perform(drawAction())
    }
