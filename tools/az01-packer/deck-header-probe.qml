// Sandbox only: loaded over QmlWarnings.qml by doc-shots.sh (DOC_SHOT_DECK_HEADER=1). Loads one long-titled track per deck, waits, and
// reports where each deck header's title and artist text ended up (DECKHDR lines), then saves the whole screen to /tmp/shot.png.
// @TRACKS@ is a JSON array of file URLs (Deck 1 first), @DECKS@ the number of decks to load.
import QtQuick 2.12
import QtQuick.Window 2.2
import QtQuick.Layouts 1.12
import Planck 1.0
import EngineOS.UI.Style 1.0
Item {
    id: probe
    visible: false
    property int tick: 0
    property int shotAt: 0
    property var inkMetrics: null
    readonly property var tracks: @TRACKS@
    readonly property int decks: @DECKS@
    // UI state properties of the EngineX root set every tick (JSON object, DOC_SHOT_SET_PROPS), for example {"scPairedEmpty":1} to make the
    // lazy shadow layer active, which a lone deck never does (four-deck roles, console Line view and an empty Paired Player lane do).
    readonly property var setProps: @SETPROPS@
    // @FLOW@ (DOC_SHOT_HDR_FLOW): "s2l" switches to the view first and loads after; "l2s" loads every deck in the 2-deck view first,
    // then switches to the 4-deck view (headers created on loaded decks, as when a DJ switches 2 -> 4 decks mid-set), back to 2 decks
    // and to 4 again, reporting after each switch.
    readonly property string flow: "@FLOW@"
    function setView(four) {
        const pvc = PlanckGUI.views.performanceViewController, dc = pvc && pvc.deckController, wc = pvc && pvc.waveformController
        if (dc && dc.deckCountSetting) dc.deckCountSetting.setCurrentIndex(four ? 1 : 0)
        if (wc && wc.waveformCountSetting) wc.waveformCountSetting.setCurrentIndex(four ? 1 : 0)
        probe.say("view " + (four ? "4d" : "2d") + " deckCount=" + (dc && dc.deckCountSetting ? dc.deckCountSetting.currentIndex : "none"))
    }
    function applyProps(win) {
        probe.walk(win, function(o) {
            if (typeof o.scPairedEmpty === "undefined") return
            for (const k in probe.setProps) o[k] = probe.setProps[k]
        }, new Set())
    }
    // [title, artist] per deck: @TITLES@ is DOC_SHOT_HDR_TITLES (a JSON array of pairs) or null for these long ones.
    readonly property var titles: @TITLES@ || [
        ["Jumping Gypsy Puppy, Jiggly Rhythm Type (Deep Mix)", "Jaggy Pygmy Group, Yogi Jay feat. Peggy"],
        ["Another Remarkably Lengthy Song Name That Keeps Going (Dub)", "DJ Someone With An Unusually Long Stage Name and Friends"],
        ["Third Deck Track With A Title Far Longer Than Any Header (Remix)", "Orchestra Of The Seventeen Thousand Sunsets"],
        ["Fourth Track Of The Evening Also Quite Long Indeed (Radio Edit)", "Maximilian Bartholomew Featherstonehaugh-Smythe"]]
    function say(m) { console.log("DECKHDR " + m) }
    function walk(o, f, seen) {
        if (!o || seen.has(o)) return
        seen.add(o)
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f, seen)
        if (o.contentItem) walk(o.contentItem, f, seen)
        if (o.item) walk(o.item, f, seen)
    }
    function tr(path) { const p = Planck.getProperty(path); return p && p.translator ? p.translator : null }
    function loaded(n) { const t = tr("/Engine/Deck" + n + "/Track/SongLoaded"); return !!t && !!t.state }
    function dismiss(win) {
        if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
        if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
        PlanckGUI.views.prompts.drop("StemsDownload")
        // The stock "Failed to load track" prompt of the JC11 sandbox (one deck's file, a sandbox timing artefact) dims the whole
        // screen: drop it by its stock id (FileLoadErrorMessageBox.qml), so the shot shows every header undimmed.
        for (let n = 1; n <= 4; n++) PlanckGUI.views.prompts.drop("FileLoadErrorMessageBox Deck" + n)
        Planck.getProperty("/GUI/CloseDialogs").translator.state = true
        probe.walk(win, function(o) {
            if (o.objectName === "DismissButton" && typeof o.clicked === "function") o.clicked()
            if (o.objectName === "NextButton" && typeof o.clicked === "function") o.clicked()
            if (o.text === "Dismiss" && o.visible && o.parent && typeof o.parent.clicked === "function") o.parent.clicked()
        }, new Set())
    }
    // Title and artist texts of the loaded tracks (the tracks' tags and file names start with these words).
    function report(win, tag) {
        const out = []
        probe.walk(win, function(o) {
            if (typeof o.text !== "string" || !o.visible || o.text === "") return
            if (!/(Long|Lengthy|Longer|Extraordinar|Remarkabl|Maximilian|Orchestra|Artist|Stage Name)/.test(o.text)) return
            const p = o.mapToItem(null, 0, 0)
            out.push("T " + o.text.slice(0, 6) + " x=" + Math.round(p.x) + " y=" + Math.round(p.y) + " w=" + Math.round(o.width) + " h=" + Math.round(o.height) + " imp=" + Math.round(o.implicitWidth)
                + " el=" + (o.truncated === true ? 1 : 0))
        }, new Set())
        // The stock ArtistSong item itself: its text, its width on screen and the space its parent row gives it.
        const songs = []
        probe.walk(win, function(o) {
            if (typeof o.songName !== "string" || typeof o.artistName !== "string" || typeof o.deckIndex !== "number") return
            const p = o.mapToItem(null, 0, 0)
            songs.push("AS d" + o.deckIndex + " x=" + Math.round(p.x) + " w=" + Math.round(o.width) + " pw=" + Math.round(o.parent ? o.parent.width : -1)
                + " v=" + (o.visible ? 1 : 0) + " s=" + o.songName.length + "/" + o.artistName.length)
        }, new Set())
        for (const l of songs) say(tag + " " + l)
        // The title and artist lines of each ArtistSong: the two ScrollableWrappers of its text column (height) and the Text inside.
        probe.walk(win, function(o) {
            if (typeof o.songName !== "string" || typeof o.artistName !== "string" || typeof o.deckIndex !== "number" || !o.visible) return
            const col = o.children && o.children.length ? o.children.find(c => c.children && c.children.length >= 2 && typeof c.spacing === "number") : null
            const parts = []
            if (col) for (let i = 0; i < col.children.length; i++) {
                const w = col.children[i]
                if (!w.visible) continue
                parts.push("line" + i + " y=" + Math.round(w.mapToItem(null, 0, 0).y) + " h=" + Math.round(w.height) + " implicitH=" + Math.round(w.implicitHeight) + " clip=" + w.clip)
            }
            say(tag + " LINES d" + o.deckIndex + " asH=" + Math.round(o.height) + " " + parts.join(" | "))
        }, new Set())
        // FIT: every visible title / artist Text lies inside its own line (its ScrollableWrapper, which clips while it scrolls),
        // the two lines do not overlap (the title line ends where the artist line starts, below it or beside it), both lines lie
        // inside the ArtistSong column, a Text wider than its line is clipped by it, and the column does not reach into the items
        // next to it in its row: nothing clipped, nothing overlapping. RECT gives each line's on-screen box (scene pixels) for the
        // pixel measurement of the saved shot.
        probe.walk(win, function(o) {
            if (typeof o.songName !== "string" || typeof o.artistName !== "string" || typeof o.deckIndex !== "number" || !o.visible) return
            const boxes = {}
            probe.walk(o, function(t) {
                if ((t.objectName !== "Deck_Title" && t.objectName !== "Deck_Artist") || !t.visible) return
                let w = t.parent
                while (w && !(typeof w.scroll === "boolean" && typeof w.overflow === "boolean")) w = w.parent
                if (!w) return
                // In ArtistSong's own (logical) coordinates: the scene is scaled by UI Scale, the heights are not.
                const tp = t.mapToItem(o, 0, 0), wp = w.mapToItem(o, 0, 0)
                const ws = w.mapToItem(null, 0, 0), we = w.mapToItem(null, w.width, w.height)
                // The first copy of a scrolling line is the one at rest; the second Loader's copy only exists while it scrolls.
                if (boxes[t.objectName] && boxes[t.objectName].tx <= tp.x) return
                // The glyphs' own extent (ink, from the baseline): a Text box may stand a pixel past its line by its font's leading
                // (stock's 2-deck H1 title: a 27 px box in a 26 px line) without clipping anything.
                if (!probe.inkMetrics) probe.inkMetrics = Qt.createQmlObject("import QtQuick 2.12; TextMetrics {}", probe)
                probe.inkMetrics.font = t.font
                probe.inkMetrics.text = t.text
                const ink = probe.inkMetrics.tightBoundingRect
                boxes[t.objectName] = {tx: tp.x, ty: tp.y, tw: t.width, th: t.height, wx: wp.x, wy: wp.y, ww: w.width, wh: w.height, size: t.font.pixelSize,
                    clip: w.clip, sx: ws.x, sy: ws.y, ex: we.x, ey: we.y, it: tp.y + t.baselineOffset + ink.y, ib: tp.y + t.baselineOffset + ink.y + ink.height}
            }, new Set())
            const T = boxes.Deck_Title, A = boxes.Deck_Artist
            let ok = !!T
            const why = []
            const inside = b => b.it >= b.wy - 0.5 && b.ib <= b.wy + b.wh + 0.5
            const inColumn = b => b.wx >= -0.5 && b.wx + b.ww <= o.width + 0.5 && b.wy >= -0.5 && b.wy + b.wh <= o.height + 0.5
            const clipped = b => b.clip || (b.tx >= b.wx - 0.5 && b.tx + b.tw <= b.wx + b.ww + 0.5)
            for (const [n, b] of [["title", T], ["artist", A]]) {
                if (!b) continue
                if (!inside(b)) { ok = false; why.push(n + "-outside-line") }
                if (!inColumn(b)) { ok = false; why.push(n + "-outside-column") }
                if (!clipped(b)) { ok = false; why.push(n + "-unclipped") }
            }
            let mode = A ? "stacked" : "one-line"
            if (T && A) {
                const below = T.wy + T.wh <= A.wy + 0.5, beside = T.wx + T.ww <= A.wx + 0.5
                if (beside && !below) mode = "beside"
                if (!below && !beside) { ok = false; why.push("lines-overlap") }
            }
            // The column takes the free width of its row, and so does every fill layout above it up to the header: the parent
            // minus what the other items ask for (their preferred width, or implicit width, within their minimum and maximum),
            // their margins and the spacing (beside it in a row; a column gives the full width). A layout maximum that followed
            // its own width caps an item below that, and the cap shows at the level it sits (the review of 2efb16e3e: ArtistSong
            // 133 of 234 px, its row short by the same amount) -> column-short.
            let free = -1, shortBy = ""
            for (let it = o, level = 0; it && it.parent && level < 4; it = it.parent, level++) {
                const p = it.parent
                if (!it.Layout || !it.Layout.fillWidth || typeof p.spacing !== "number" || !p.children) break
                const ip = it.mapToItem(null, 0, 0)
                let others = 0, count = 0, fills = 0, row = true
                for (let i = 0; i < p.children.length; i++) {
                    const c = p.children[i]
                    if (!c.visible || ("" + c).indexOf("Repeater") >= 0) continue
                    count++
                    if (c === it) continue
                    const cp = c.mapToItem(null, 0, 0)
                    if (c.height > 0 && (cp.y >= ip.y + it.height - 0.5 || cp.y + c.height <= ip.y + 0.5)) row = false
                    const L = c.Layout
                    const want = L && L.preferredWidth >= 0 ? L.preferredWidth : c.implicitWidth
                    others += (L ? Math.min(Math.max(want, L.minimumWidth), L.maximumWidth) + L.leftMargin + L.rightMargin : c.width)
                    if (L && L.fillWidth) fills++
                }
                const room = row ? (fills ? -1 : p.width - others - p.spacing * (count - 1)) : p.width
                if (room < 0) break
                const f = room - it.Layout.leftMargin - it.Layout.rightMargin
                if (level === 0) free = f
                if (it.width < f - 1.5) shortBy += (shortBy ? "," : "") + "L" + level + ":" + Math.round(it.width) + "<" + Math.round(f)
            }
            if (shortBy) { ok = false; why.push("column-short(" + shortBy + ")") }
            // The column against its row neighbours (the time / key / BPM block): no overlap on screen.
            const op = o.mapToItem(null, 0, 0), oe = o.mapToItem(null, o.width, o.height)
            if (o.parent) for (let i = 0; i < o.parent.children.length; i++) {
                const c = o.parent.children[i]
                if (c === o || !c.visible || c.width <= 0 || c.height <= 0) continue
                const cp = c.mapToItem(null, 0, 0), ce = c.mapToItem(null, c.width, c.height)
                if (cp.x < oe.x - 0.5 && ce.x > op.x + 0.5 && cp.y < oe.y - 0.5 && ce.y > op.y + 0.5) { ok = false; why.push("column-overlaps-row-item") }
            }
            const f = b => b ? "px=" + b.size + " text=" + Math.round(b.ty) + "+" + Math.round(b.th) + " ink=" + Math.round(b.it) + ".." + Math.round(b.ib)
                + " line=" + Math.round(b.wy) + "+" + Math.round(b.wh)
                + " x=" + Math.round(b.wx) + "+" + Math.round(b.ww) : "none"
            say(tag + " FIT d" + o.deckIndex + " " + (ok ? "ok" : "FAIL") + " mode=" + mode + " column=" + Math.round(o.width) + "x" + Math.round(o.height) + " free=" + Math.round(free)
                + " title " + f(T) + " | artist " + f(A) + (why.length ? " why=" + why.join(",") : ""))
            const r = b => b ? Math.round(b.sx) + "," + Math.round(b.sy) + "," + Math.round(b.ex) + "," + Math.round(b.ey) + "," + b.size : "none"
            say(tag + " RECT d" + o.deckIndex + " title=" + r(T) + " artist=" + r(A))
        }, new Set())
        say(tag + " FONTS H0=" + Style.fontH0.pixelSize + "/" + Style.fontH0.pointSize + " H1=" + Style.fontH1.pixelSize + "/" + Style.fontH1.pointSize
            + " H2=" + Style.fontH2.pixelSize + "/" + Style.fontH2.pointSize + " H3=" + Style.fontH3.pixelSize + "/" + Style.fontH3.pointSize)
        // The lazy shadow layer's Loader: whether it is active (four-deck role, console Line view, empty Paired Player lane) and visible.
        probe.walk(win, function(o) {
            if (typeof o.objectName !== "string" || o.objectName.indexOf("EngineX_ShadowLoader_track") !== 0) return
            say(tag + " LOADER active=" + (o.active ? 1 : 0) + " visible=" + (o.visible ? 1 : 0) + " w=" + Math.round(o.width) + " parentW=" + Math.round(o.parent ? o.parent.width : -1))
        }, new Set())
        // The row that holds the first ArtistSong of each deck: what every neighbour asks for (min / preferred / max width, fill).
        const seenRows = new Set()
        probe.walk(win, function(o) {
            if (typeof o.songName !== "string" || typeof o.artistName !== "string" || typeof o.deckIndex !== "number" || !o.visible || !o.parent || seenRows.has(o.parent)) return
            seenRows.add(o.parent)
            for (let i = 0; i < o.parent.children.length; i++) {
                const c = o.parent.children[i]
                if (!c.visible) continue
                say(tag + " ROW d" + o.deckIndex + " " + ("" + c).replace(/\(0x[0-9a-f]+.*$/, "").replace(/_QML.*$/, "") + " w=" + Math.round(c.width) + " imp=" + Math.round(c.implicitWidth)
                    + " min=" + Math.round(c.Layout.minimumWidth) + " pref=" + Math.round(c.Layout.preferredWidth) + " max=" + Math.round(c.Layout.maximumWidth)
                    + " fill=" + (c.Layout.fillWidth ? 1 : 0))
                if (c.children && ("" + c).indexOf("QQuickRowLayout") === 0)
                    for (let j = 0; j < c.children.length; j++) {
                        const d = c.children[j]
                        if (!d.visible) continue
                        say(tag + " BLK d" + o.deckIndex + " " + ("" + d).replace(/\(0x[0-9a-f]+.*$/, "").replace(/_QML.*$/, "") + " w=" + Math.round(d.width) + " imp=" + Math.round(d.implicitWidth)
                            + " min=" + Math.round(d.Layout.minimumWidth) + " pref=" + Math.round(d.Layout.preferredWidth) + " max=" + Math.round(d.Layout.maximumWidth)
                            + " fill=" + (d.Layout.fillWidth ? 1 : 0))
                    }
            }
        }, new Set())
        if (@DUMP@) probe.walk(win, function(o) {
            if (!o.visible || o.width <= 0) return
            const p = o.mapToItem(null, 0, 0)
            if (p.y > 190 || p.x > 660) return
            const t = ("" + o).replace(/\(0x[0-9a-f]+\)/, "").replace(/_QML_[0-9]+/, "")
            say(tag + " dump " + t + "|" + (o.objectName || "-") + "|x=" + Math.round(p.x) + "|y=" + Math.round(p.y) + "|w=" + Math.round(o.width) + "|h=" + Math.round(o.height) + (typeof o.text === "string" ? "|text=" + o.text.slice(0, 20) : ""))
        }, new Set())
        probe.headerItems(win, tag)
        say(tag + " found=" + out.length + " screen=" + Math.round(win.width) + "x" + Math.round(win.height))
        for (const l of out) say(tag + " " + l)
        return out.length
    }
    // HDR: every item of each deck header row, track data (album art, time, key, BPM) and performance data (Auto Loop, Beat Jump,
    // LEAD, Cue, soft takeover, pitch range and pitch), lies inside its header on screen and inside any item that clips it, and no two
    // of its texts or icons overlap (the photo of 2026-12-20: the 2-deck pitch "%" under the next deck's loop icon, the other deck's
    // pitch cut at the screen edge). Texts are measured by what they paint (contentWidth at their alignment), not by their box. The
    // title and artist lines (ScrollableWrapper: they fade and scroll by design) are FIT's. slack= is the room left at the header's
    // right edge after its rightmost item (negative: cut). HROW lists what each item of a row asks for.
    function headerItems(win, tag) {
        const typeOf = o => ("" + o).replace(/\(0x[0-9a-f]+.*$/, "").replace(/_QML.*$/, "")
        probe.walk(win, function(r) {
            const type = typeOf(r)
            if (!/(DeckTrackDataContent|DeckPerformanceDataContent)$/.test(type) || !r.visible || r.width <= 0 || r.height <= 0) return
            const deck = typeof r.deckIndex === "number" ? r.deckIndex : (r.deckData ? r.deckData.deckIndex : 0)
            const rs = r.mapToItem(null, 0, 0), re = r.mapToItem(null, r.width, r.height)
            const items = []
            probe.walk(r, function(o) {
                if (o === r || !o.visible || o.width <= 0 || o.height <= 0) return
                const t = typeOf(o)
                const isText = typeof o.text === "string" && typeof o.contentWidth === "number" && typeof o.font === "object"
                const isImage = (t.indexOf("QQuickImage") === 0 && o.status === 1) || /ColoredImage$/.test(t)
                const isSync = /SyncIndicator$/.test(t) || /SoftTakeoverIcon$/.test(t)
                if (!isSync && !isImage && !(isText && o.text.trim() !== "")) return
                let alpha = 1, clipper = null, skip = false
                for (let a = o; a && a !== win; a = a.parent) {
                    alpha *= a.opacity
                    if (a !== o && a !== r && /(SyncIndicator|ColoredImage|SoftTakeoverIcon)$/.test(typeOf(a))) skip = true  // inside a measured item
                    if (a !== o && typeof a.scroll === "boolean" && typeof a.overflow === "boolean") skip = true                   // FIT's lines
                    if (a !== o && a.clip && !clipper && a !== r) clipper = a
                    if (a === r) break
                }
                if (skip || alpha < 0.05) return
                let x0 = 0, x1 = o.width, y0 = 0, y1 = o.height
                if (isText) {
                    const al = typeof o.effectiveHorizontalAlignment === "number" ? o.effectiveHorizontalAlignment : o.horizontalAlignment
                    const cw = Math.min(o.contentWidth, o.elide !== Text.ElideNone ? o.width : o.contentWidth)
                    x0 = al === Text.AlignRight ? o.width - cw : al === Text.AlignHCenter ? (o.width - cw) / 2 : 0
                    x1 = x0 + cw
                    // Vertically the glyphs (baseline + the font's tight bounds), not the box: the 4-deck BPM's box reaches into the
                    // controls row by its touch margins without any glyph there.
                    if (!probe.inkMetrics) probe.inkMetrics = Qt.createQmlObject("import QtQuick 2.12; TextMetrics {}", probe)
                    probe.inkMetrics.font = o.font
                    probe.inkMetrics.text = o.text
                    const ink = probe.inkMetrics.tightBoundingRect
                    y0 = o.baselineOffset + ink.y
                    y1 = y0 + ink.height
                }
                const a = o.mapToItem(null, x0, y0), b = o.mapToItem(null, x1, y1)
                const name = isText ? "t:" + JSON.stringify(o.text.slice(0, 14)) : /SoftTakeoverIcon$/.test(t) ? "takeover" : isSync ? "sync" : "img:" + ("" + (o.source || t)).replace(/^.*\//, "").slice(0, 24)
                const it = {o: o, name: name, x0: a.x, x1: b.x, y0: a.y, y1: b.y, why: []}
                if (it.x0 < rs.x - 0.5 || it.x1 > re.x + 0.5) it.why.push("past-header-edge")
                if (it.x1 > win.width + 0.5 || it.x0 < -0.5) it.why.push("past-screen-edge")
                if (clipper) {
                    const cs = clipper.mapToItem(null, 0, 0), ce = clipper.mapToItem(null, clipper.width, clipper.height)
                    if (it.x0 < cs.x - 0.5 || it.x1 > ce.x + 0.5) it.why.push("clipped-by-" + (clipper.objectName || typeOf(clipper)))
                }
                items.push(it)
            }, new Set())
            const isAncestor = (p, c) => { for (let a = c.parent; a; a = a.parent) if (a === p) return true; return false }
            for (let i = 0; i < items.length; i++) for (let j = i + 1; j < items.length; j++) {
                const A = items[i], B = items[j]
                if (isAncestor(A.o, B.o) || isAncestor(B.o, A.o)) continue
                const ox = Math.min(A.x1, B.x1) - Math.max(A.x0, B.x0), oy = Math.min(A.y1, B.y1) - Math.max(A.y0, B.y0)
                if (ox > 1 && oy > 2) { A.why.push("overlaps-" + B.name); B.why.push("overlaps-" + A.name) }
            }
            let right = rs.x, last = "none"
            for (const it of items) if (it.x1 > right) { right = it.x1; last = it.name }
            const bad = items.filter(it => it.why.length)
            say(tag + " HDR d" + deck + " " + type.replace(/DataContent$/, "") + " " + (bad.length ? "FAIL" : "ok") + " x=" + Math.round(rs.x) + ".." + Math.round(re.x) + " n=" + items.length
                + " slack=" + (Math.round((re.x - right) * 10) / 10) + " last=" + last.slice(0, 18))
            // Engine's log wraps a line after about 120 characters (the rest goes to an unprefixed line): one short line per finding.
            for (const it of bad) say(tag + " HDRBAD d" + deck + " " + it.name + " x=" + Math.round(it.x0) + ".." + Math.round(it.x1) + " " + it.why.join(",").slice(0, 60))
            // What each item of the row asks for (the RowLayout gives a fillWidth item its minimum..maximum and any other item its preferred width).
            const rowsOf = []
            probe.walk(r, function(o) {
                if (!o.visible || !o.children || typeOf(o).indexOf("QQuickRowLayout") !== 0 && o !== r) return
                let n = 0
                for (let i = 0; i < o.children.length; i++) if (o.children[i].visible) n++
                if (n >= 3 && typeof o.spacing === "number") rowsOf.push(o)
            }, new Set())
            for (let k = 0; k < rowsOf.length; k++) {
                const row = rowsOf[k]
                say(tag + " HROW d" + deck + " " + type.replace(/DataContent$/, "") + "#" + k + " w=" + Math.round(row.width) + " sp=" + row.spacing)
                for (let i = 0; i < row.children.length; i++) {
                    const c = row.children[i], L = c.Layout
                    if (!c.visible || ("" + c).indexOf("Repeater") >= 0) continue
                    say(tag + " HROWI d" + deck + "#" + k + " " + (c.objectName || typeOf(c)).replace(/^EngineX_/, "").slice(0, 26) + " w=" + Math.round(c.width) + " [" + Math.round(L.minimumWidth)
                        + "/" + Math.round(L.preferredWidth >= 0 ? L.preferredWidth : c.implicitWidth) + "/" + (L.maximumWidth > 1e6 ? "inf" : Math.round(L.maximumWidth)) + (L.fillWidth ? " fill" : "")
                        + "] m=" + Math.round(L.leftMargin) + "+" + Math.round(L.rightMargin))
                }
            }
        }, new Set())
    }
    Timer {
        interval: 1000; repeat: true; running: true
        onTriggered: {
            probe.tick++
            const win = probe.Window.window ? probe.Window.window.contentItem : null
            if (!win) return
            // Whole-tree walks cost seconds a tick on the larger all-in-one trees under software rendering (JC11 ran 13 s a tick and never
            // loaded its decks): walk only in the first ticks and then every sixth.
            if (probe.tick <= 8 || probe.tick % 6 === 0) {
                probe.dismiss(win)
                probe.applyProps(win)
            }
            if (probe.tick < 4) return
            if (probe.tick === 4) {
                try { Planck.getProperty("/GUI/ShowBrowseView").translator.state = false } catch (e) {}
                // @VIEW@: "4d" shows the stock four-deck view (deck count 4, four waveforms), as layer-switch-probe.qml does; with the
                // "l2s" flow only after every deck has loaded.
                if ("@VIEW@" === "4d" && probe.flow !== "l2s") probe.setView(true)
                for (let n = 1; n <= probe.decks; n++) {
                    const t = probe.tr("/Client/Librarian/AddToDatabaseAndLoadToDeck" + n)
                    if (t) t.url = probe.tracks[n - 1]; else probe.say("no load property for deck " + n)
                }
                return
            }
            let all = true
            for (let n = 1; n <= probe.decks; n++) if (!probe.loaded(n)) all = false
            if (probe.tick % 5 === 0) {
                probe.say("tick=" + probe.tick + " allLoaded=" + all)
                for (let n = 1; n <= probe.decks; n++) {
                    const a = probe.tr("/Engine/Deck" + n + "/Track/SongName"), b = probe.tr("/Engine/Deck" + n + "/Track/TrackName")
                    probe.say("names deck=" + n + " songName=" + (a ? a.string : "none") + " trackName=" + (b ? b.string : "none"))
                }
            }
            if (!all && probe.tick < 60) return
            if (!probe.shotAt) probe.say("loaded=" + all + " at tick " + probe.tick)
            if (!probe.shotAt) { probe.shotAt = probe.tick; return }
            // The sandbox library has no tags for these files: put the long names where the stock deck reads them (Track/SongName, ArtistName).
            // Again every tick until the shot: a library that fills the names in later would undo a single write.
            if (probe.tick >= probe.shotAt + 2) for (let n = 1; n <= probe.decks; n++) {
                const a = probe.tr("/Engine/Deck" + n + "/Track/SongName"), b = probe.tr("/Engine/Deck" + n + "/Track/ArtistName")
                try { if (a) a.string = probe.titles[n - 1][0]; if (b) b.string = probe.titles[n - 1][1] } catch (e) { probe.say("set names: " + e) }
                if (probe.tick === probe.shotAt + 2) probe.say("set names deck=" + n + " now=" + (a ? a.string : "none") + " / " + (b ? b.string : "none"))
            }
            // Negative and positive pitch on the decks (the tempo fader's value, 0.5 = centre, as cue-countdown-probe.qml moves it): the
            // pitch readout at its widest ("-8.00%") and with a plus sign, as in the photo of 2026-12-20.
            if (probe.tick === probe.shotAt + 2) for (let n = 1; n <= probe.decks; n++) {
                const sp = probe.tr("/Engine/Deck" + n + "/Speed")
                try { if (sp) sp.value = [0.0, 0.6, 1.0, 0.45][n - 1] } catch (e) { probe.say("set pitch: " + e) }
            }
            if (probe.tick === probe.shotAt + 4) for (let n = 1; n <= probe.decks; n++) {
                const st = probe.tr("/Engine/Deck" + n + "/SpeedState")
                probe.say("pitch deck=" + n + " " + (st ? (st.string || st.unnormalized) : "none"))
            }
            // "l2s": 4 decks at +4 (reported at +7), back to 2 at +8 (+11), 4 again at +12; the shot follows 8 ticks later than "s2l".
            const late = probe.flow === "l2s" && "@VIEW@" === "4d" ? 8 : 0
            if (late) {
                if (probe.tick === probe.shotAt + 4 || probe.tick === probe.shotAt + 12) probe.setView(true)
                if (probe.tick === probe.shotAt + 7) probe.report(win, "after-switch")
                if (probe.tick === probe.shotAt + 8) probe.setView(false)
                if (probe.tick === probe.shotAt + 11) probe.report(win, "back-2d")
            }
            if (probe.tick === probe.shotAt + 6 + late) probe.dismiss(win)
            if (probe.tick < probe.shotAt + 7 + late) return
            if (probe.tick === probe.shotAt + 7 + late) probe.report(win, "before-shot")
            if (probe.tick === probe.shotAt + 8 + late)
                win.grabToImage(function(result) { probe.say("SHOT " + result.saveToFile("/tmp/shot.png")); probe.say("SHOT-SAVED") })
        }
    }
}
