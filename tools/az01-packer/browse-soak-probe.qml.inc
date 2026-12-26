    // ---- an evening (browse-storm.sh with STORM_SOAK; goes into ui-monkey-probe.qml after browse-storm-probe.qml.inc) ------------
    // The same round of what a DJ does in the browser, again and again, one thing at a time. ui-monkey-census.c writes the clock down at
    //   MARK|t|b|<kind>|<n>   the finger lifts, the encoder turns
    //   MARK|t|s|<kind>|<n>   the result stands (the list has its rows, the page is there)
    //   MARK|t|e|<kind>|<n>   250 ms later, when what follows by itself is done too; the CPU time from b to e is what it cost
    // and counts what is alive every few rounds, after a full pass of the collector. The lists say how long they are (" #150").
    readonly property int soakRounds: Number("@SOAK@") || 0
    readonly property bool soakAll: "@SOAKALL@" === "1" && hasPack
    readonly property bool soakClose: "@SOAKCLOSE@" === "1" // the filter is closed again before Search is left (v5.4.0.4-r3 dies otherwise)
    readonly property var soakOnly: "@SOAKONLY@" ? "@SOAKONLY@".split(",") : null
    readonly property var soakSkip: "@SOAKSKIP@".split(",") // things left out, to find which of them makes something grow
    property int eveningN: 0
    property int soakRound: -1
    property bool soakFailed: false
    property var stacks: ({})
    property bool soakDue: false // the condition of the last step held

    function mark(t) { console.warn("UIMK MARK|" + t) }
    function wanted(kind) { return !soakOnly || soakOnly[0] === "folders" || soakOnly.indexOf(kind) >= 0 }
    function does(kind, fn, until, settle) { // one measured thing; fn runs when its turn comes and may say false: nothing to do
        if (soakSkip.indexOf(kind) >= 0) return
        if (!wanted(kind)) { add(kind, 20, fn, until); add("settle", settle || 150, function () {}); return }
        let n = 0, began = false
        add(kind, 1, function () {
            n = ++eveningN
            soakFailed = false
            mark("t|b|" + kind + "|" + n)
            began = fn() !== false
        }, until ? function () { return !began || until() } : null)
        add("stands", settle || 250, function () { if (began) mark("t|s|" + kind + "|" + n) })
        add("over", 30, function () { if (began) mark("t|e|" + kind + "|" + n) })
    }
    function stackIn(name) { // the list stack of a library view; they stay for good, but for the services'
        const s = stacks[name]
        try { if (s && s.depth !== undefined && s.objectName === "Browser_Collection_StackView") return s } catch (e) {}
        const v = named(name)
        return stacks[name] = v ? scan(v, function (o) { return o.objectName === "Browser_Collection_StackView" }, 3000) : null
    }
    function titles(list) {
        const out = [], m = list ? list.model : null
        for (let i = 0; m && i < list.rowCount; i++) { const r = m.roles ? m.roles() : null; out.push(String(m.data(m.index(i, 0), r && r.display !== undefined ? r.display : 0) || "")) }
        return out
    }
    function rowNamed(list, begins) { return titles(list).findIndex(function (t) { return t.indexOf(begins) === 0 }) }
    function sized(list, row) { const m = / #(\d+)$/.exec(titles(list)[row] || ""); return m ? Number(m[1]) : -1 }
    property var held: null
    function aim(list, row) { // the finger is down on the row, 60 ms, not measured
        held = null
        if (!list || row < 0) return
        const it = scan(list, function (o) { return o.objectName === "Browser_Collection_StackView_ViewDelegate" && o.rowIndex === row && o.height > 0 }, 4000)
        if (!it) { say("NOITEM|" + lastAct + "|row " + row); return }
        held = it.mapToItem(area, it.width * 0.4, it.height / 2)
        press(area, held.x, held.y)
    }
    function lift() { if (!held) { say("MISSED|" + lastAct); return false } release(area, held.x, held.y); return true }
    function tracks() { return kept("Browser_TrackList") }
    function busyLists() { const c = Planck.librarianController.currentCollectionController; return !!(c && c.isCollectionJobRunning) }
    function focusOn(area) { const t = tr("/Qml/ControlFocus/FocusArea"); if (t && t.string !== area) t.string = area }
    function trackRow() { const c = Planck.librarianController.currentCollectionController, t = c ? tr("/Client/Librarian/" + c.who() + "/CurrentIndex") : null; return t ? t.unnormalized : -1 }

    // A row of the open list, by the start of its name: the first tap chooses it, and a list's songs must stand; "in" also opens it.
    function touchRow(view, begins, kind, into) {
        let row = -1, size = -1, depth = 0
        add("look", 60, function () {
            const s = stackIn(view), l = s ? s.currentItem : null
            lastAct = kind + " " + begins
            row = l ? rowNamed(l, begins) : -1
            if (row >= 0) l.positionViewAtIndex(row)
            else say("NOROW|" + begins + "|depth " + (s ? s.depth : "-") + "|" + titles(l).slice(0, 5).join(","))
        })
        add("down", 60, function () { const s = stackIn(view); size = sized(s.currentItem, row); depth = s.depth; aim(s.currentItem, row) })
        does(kind, lift, function () {
            const s = stackIn(view)
            if (s.depth > depth) return !s.busy && s.currentItem.rowCount > 0
            return s.currentItem.currentRowIndex === row && (size < 0 || tracks().rowCount === size && !busyLists())
        })
        add("chosen", 1, function () { const s = stackIn(view); if (s.depth === depth && s.currentItemTitle.indexOf(begins) !== 0) say("WRONGROW|" + begins + " is " + s.currentItemTitle) })
        if (!into) return
        add("down", 60, function () { const s = stackIn(view); if (s.depth === depth) aim(s.currentItem, row); else held = null })
        does(kind + ".in", function () { return stackIn(view).depth > depth ? false : lift() }, function () { const s = stackIn(view); return s.depth > depth && !s.busy && s.currentItem.rowCount > 0 })
    }
    function goBack(view) {
        let depth = 0, b = null
        add("down", 60, function () { const s = stackIn(view); depth = s.depth; b = box(named(view)); held = Qt.point(b.x + b.w * 0.25, b.y + 38); press(area, held.x, held.y) })
        does("back", function () { return depth > 1 ? lift() : (release(area, held.x, held.y), false) }, function () { const s = stackIn(view); return s.depth === depth - 1 && !s.busy })
    }
    function encoder(kind, steps, where) { // in the songs or in the lists, a step every 30 ms, until the last one has arrived
        let from = 0
        add("focus", 150, function () { focusOn(where); lastAct = kind })
        does(kind, function () {
            from = where === FocusAreaTracklist ? trackRow() : 0
            for (let i = steps - 1; i >= 0; i--) queue.unshift(["turn", 30, function () { turn(1) }, null])
        })
        add("moved", 1, function () { if (where === FocusAreaTracklist && trackRow() < from + steps / 2) say("MISSED|" + kind + " " + from + ">" + trackRow() + "|" + tr("/Qml/ControlFocus/FocusArea").string) })
    }
    function flings(kind) {
        does(kind, function () {
            const b = listBox(), x = b.x + b.w * 0.5, c = []
            for (let k = 0; k < 3; k++) {
                const y0 = b.y + b.h * 0.85, y1 = b.y + b.h * 0.2
                c.push(["press", 16, function () { press(area, x, y0) }, null])
                for (let i = 1; i <= 5; i++) c.push(["move", 14, function () { move(area, x, y0 + (y1 - y0) * i / 5) }, null])
                c.push(["release", 260, function () { release(area, x, y1) }, null])
            }
            queue = c.concat(queue)
        })
    }
    function source(name, kind) {
        does(kind, function () { const n = sourceIndex(name); if (n < 0) { say("MISSED|no source " + name); return false } bsc().select(bsc().connectedSourceModel().index(n, 0)) },
            function () { const s = stackIn("Browser_Craylists"); return currentDevice().toUpperCase().indexOf(name) >= 0 && s && s.depth === 1 && !s.busy && s.currentItem && s.currentItem.rowCount > 0 && (name !== "BIG" || s.currentItem.rowCount > 10) })
    }
    function collectionTo(name, kind, ready) {
        does(kind, function () { tr("/Client/Librarian/CollectionCategories").string = CollectionCategoryPlanck; tr("/Client/Librarian/Collections").string = name }, ready)
    }
    function searchFor(text, kind) {
        let was = 0
        does(kind, function () { was = tracks().rowCount; tr("/Client/Librarian/Collection/Search").string = text },
            function () { const t = tr("/Client/Librarian/Collection/Searching"); return !(t && t.state) && !busyLists() && tracks().rowCount > 0 && (text ? tracks().rowCount !== was : true) })
    }
    function song(deck) { return ["TrackUri", "TrackNetworkPath"].map(function (n) { const t = tr("/Engine/Deck" + deck + "/Track/" + n); return t ? String(t.string || "") : "" }).join(" ") }
    function counts(label) {
        add("collector", 400, function () { mark("t|b|gc|" + soakRound); gc(); mark("t|s|gc|" + soakRound); mark("t|e|gc|" + soakRound) })
        add("count", 200, function () { mark("c|" + label) })
    }
    function folderStep(r) { // STORM_SOAK_ONLY=folders: folders only, for a comparison of two packs on a busy host
        const crate = 1 + r % 6, set = 1 + r % 3, cray = "Browser_Craylists"
        does("rest.open", function () {}, null, 700)
        touchRow(cray, "Crate " + crate, "folder", true)
        touchRow(cray, "Set " + crate + "-" + set, "folder", true)
        goBack(cray)
        goBack(cray)
    }
    function soakStep(r) {
        const crate = 1 + r % 6, set = 1 + r % 3, hour = 1 + (r >> 1) % 3, cray = "Browser_Craylists"
        does("rest.closed", function () { setState("/GUI/ShowBrowseView", false) }, null, 1000)
        does("browser", function () { setState("/GUI/ShowBrowseView", true) }, function () { return tracks() })
        source("BIG", "source")
        collectionTo(CollectionNameCraylist, "to.playlists", function () { const s = stackIn(cray); return s && s.currentItem && s.currentItem.rowCount > 0 })
        touchRow(cray, "Crate " + crate, "folder", true)
        touchRow(cray, "Set " + crate + "-" + set, "folder", true)
        touchRow(cray, "Hour " + crate + "-" + set + "-" + hour, "playlist")
        let was = ""
        add("focus", 250, function () { focusOn(FocusAreaTracklist); select(0) })
        does("load", function () { was = song(2); setState("/Client/Librarian/LoadToDeck2", false); setState("/Client/Librarian/LoadToDeck2", true) }, function () { return song(2) !== was && loaded(2) })
        add("browser again", 300, function () {
            const d = dialogs()
            if (d.length) say("DIALOG|" + lastAct + "|" + describe(d[d.length - 1]))
            setState("/GUI/CloseDialogs", true)
            setState("/GUI/ShowBrowseView", true)
        }, browsing) // a load closes the browser, a moment later on a busy host
        add("still open", 150, function () { setState("/GUI/ShowBrowseView", true) })
        encoder("scroll.encoder", 30, FocusAreaTracklist)
        flings("scroll.touch")
        does("trackinfo", function () { PlanckGUI.views.trackInfoViewController.openTrackInfoFromTrackList() }, null, 700)
        if (r === 0) add("shown", 1, function () { say("TRACKINFO|" + !!named("Browser_TrackList_TrackInfo")) })
        does("trackinfo.close", function () { setState("/GUI/ShowTrackInfo", false); fire("/GUI/CloseTrackInfo") }, null)
        if (r === 0) add("closed", 1, function () { say("TRACKINFO|" + !!named("Browser_TrackList_TrackInfo")) })
        goBack(cray)
        goBack(cray)
        encoder("lists.encoder", 8, FocusAreaCollections)
        touchRow(cray, "Main " + (r % 2 ? "09" : "10"), "playlist.big")
        encoder("scroll.big", 30, FocusAreaTracklist)
        does("rest.open", function () {}, null, 1000)
        collectionTo(CollectionNameSearch, "to.search", function () { return stackIn("Browser_TrackList_Filters") })
        searchFor("0" + (10 + r % 80), "search")
        add("filters", 60, function () { const s = stackIn("Browser_TrackList_Filters"); aim(s.currentItem, 1 + r % 3) })
        does("filter", lift, function () { const s = stackIn("Browser_TrackList_Filters"); return s.depth > 1 && !s.busy })
        add("filter row", 60, function () { const s = stackIn("Browser_TrackList_Filters"); aim(s.currentItem, 1) })
        does("filter.pick", lift, function () { return !busyLists() })
        if (soakClose) { goBack("Browser_TrackList_Filters"); add("slid out", 900, function () {}) }
        searchFor("", "search.clear")
        collectionTo(CollectionNameFiles, "to.files", function () { const s = stackIn("Browser_Files"); return s && s.currentItem && s.currentItem.rowCount > 0 })
        touchRow("Browser_Files", "Music", "files.folder")
        collectionTo(CollectionNameHistory, "to.history", function () { return named("Browser_History") })
        collectionTo(CollectionNameCraylist, "to.playlists", function () { const s = stackIn(cray); return s && s.currentItem && s.currentItem.rowCount > 0 })
        source("SMALL", "source.small")
        touchRow(cray, r % 2 ? "Openers" : "All", "playlist.small")
        if (!soakAll) return
        source("RB", "source.rb")
        touchRow(cray, "Matrix", "playlist.rb")
        encoder("scroll.rb", 30, FocusAreaTracklist)
        does("service", function () {
            tr("/Client/Librarian/CollectionCategories").string = CollectionCategoryStreaming
            tr("/Client/Librarian/Collections").string = CollectionNameStreamingPlaylists
            root.scOpen("tidal")
        }, function () { const s = stackIn("Browser_Streaming_Playlists"); return s && s.currentItem && s.currentItem.rowCount > 0 && !s.busy })
        for (const n of ["Playlists", "Mock Set"]) touchRow("Browser_Streaming_Playlists", n, "service.row", n !== "Mock Set")
        encoder("scroll.service", 30, FocusAreaTracklist)
    }
    // The library changes: every list model that is alive hears of it, also those that nobody shows any more. At the start and at the end.
    function changes() {
        const cray = "Browser_Craylists", rows = function () { const s = stackIn(cray); return s && s.depth === 1 && s.currentItem ? titles(s.currentItem) : [] }
        source("BIG", "source")
        collectionTo(CollectionNameCraylist, "to.playlists", function () { return rows().length > 0 })
        for (let k = 0; k < 4; k++) {
            const name = "Soak " + k
            does("list.make", function () { const c = named(cray); c.controller.createList(c.rootModelIndex, name) }, function () { return rows().indexOf(name) >= 0 })
            // The row now is a folder and says so; and again a plain list when what is in it goes.
            const arrow = function () { const s = stackIn(cray), n = rows().indexOf(name), it = n < 0 ? null : scan(s.currentItem, function (o) { return o.objectName === "Browser_Collection_StackView_ViewDelegate" && o.rowIndex === n && o.height > 0 }, 4000); return it ? !!it.hasChildren : null }
            const at = function () { const c = named(cray), n = rows().indexOf(name); return c.model.index(n, 0, c.rootModelIndex) }
            if (k === 0) {
                add("row in view", 200, function () { const s = stackIn(cray); s.currentItem.positionViewAtIndex(rows().indexOf(name)); say("ARROW|plain list|" + arrow()) })
                add("inside", 800, function () { named(cray).controller.createList(at(), "Inside") }) // Engine opens the list it made it in
                goBack(cray)
                add("inside", 300, function () { say("ARROW|with a list in it|" + arrow()); if (arrow() !== true) say("FAIL|the row of a playlist that got a list in it shows no arrow") })
                add("emptied", 800, function () { const c = named(cray), p = at(); if (rows().indexOf(name) >= 0 && c.model.rowCount(p) > 0) c.controller.removeList(c.model.index(0, 0, p)) })
                add("emptied", 300, function () { say("ARROW|empty again|" + arrow()); if (arrow() !== false) say("FAIL|the row of an emptied playlist still shows the arrow") })
            }
            does("list.remove", function () {
                const c = named(cray), n = rows().indexOf(name)
                if (n < 0) { say("MISSED|" + name); return false }
                c.controller.removeList(c.model.index(n, 0, c.rootModelIndex))
            }, function () { return rows().indexOf(name) < 0 })
        }
    }
    function eveningMore() {
        if (finished) return
        if (soakRound < 0) {
            soakRound = 0
            qHome("soak")
            qDrives(soakAll ? ["BIG", "RB", "SMALL"] : ["BIG", "SMALL"])
            add("first source", 1500, function () { ask(services + "/agent/slow?ms=300&fail=0"); setState("/GUI/ShowBrowseView", true); browse(CollectionNameCraylist) })
            add("soak", 300, function () { tick = 5; look = 5; say("SOAK|rounds=" + soakRounds + "|sources=" + sourceRows().join(",")) })
            return
        }
        const every = Math.max(1, Math.round(soakRounds / 20))
        if (soakRound % every === 0 || soakRound === soakRounds) counts("r" + soakRound)
        if (soakRound >= soakRounds) {
            finished = true
            if (!soakOnly) changes()
            add("done", 300, function () { shot("soak-end"); say("DONE|rounds=" + soakRound + "|things=" + eveningN + "|errors=" + errors) })
            return
        }
        if (soakRound % 20 === 1) add("picture", 200, function () { shot("soak-" + soakRound) })
        const r = soakRound++
        add("round", 1, function () { say("ROUND|" + r) })
        if (soakOnly && soakOnly[0] === "folders") { if (!r) source("BIG", "source"); folderStep(r); return }
        soakStep(r)
        if (r === 1) changes()
    }
