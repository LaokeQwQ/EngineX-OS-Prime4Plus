import QtQuick 2.12
import QtQuick.Layouts 1.12
import EngineOS.UI.Style 1.0
import UIKit.Elements 1.0
import Planck 1.0
import "../Buttons"
import "base"

// Track Tags for EngineX OS.
// The status bar clock (same as the open-source CPU & RAM mod's TimeIndicator.qml, minus
// the load label), plus a small runtime that finds track rows on screen and lays a colour
// over each row whose Comment holds a colour word. No Engine file but this one is replaced.
Row {
    // 0.19.18: one piece of a row's tint, {x, y, w, h, c, d, e0, e1} in pc. Kept and updated in place: the Repeaters
    // count pieces, so a changed tint (each step of a drag, a row scrolled in) moves / recolours them instead of
    // destroying and making every piece again (it was an Item + Loader + Rectangle per piece).
    // Slanted (d): a Rectangle sheared with Matrix4x4, clipped to the piece's room.
    component CcTintPiece: Item {
        id: tp
        property var pc: null
        property Item po: null
        readonly property bool d: !!pc && pc.d === true
        x: pc ? pc.x : 0; y: pc ? pc.y : 0; width: pc ? pc.w : 0; height: pc ? pc.h : 0
        clip: d
        Rectangle {
            id: tf
            readonly property real hh: tp.po ? tp.po.height : 0
            readonly property real s: tp.po ? tp.po.slant : 0
            x: tp.d ? tp.pc.e0 - s / 2 - tp.x : 0
            y: tp.d ? -tp.y : 0
            width: tp.d ? tp.pc.e1 - tp.pc.e0 : tp.width
            height: tp.d ? hh : tp.height
            antialiasing: tp.d
            color: tp.pc && tp.po ? "#" + ("0" + Math.round(tp.po.tint * 255).toString(16)).slice(-2) + tp.pc.c : "transparent"
            // "/" leans right at the top; 0.19.3 tintBack: a backslash, right at the bottom (same centre line)
            readonly property bool bk: !!tp.po && tp.po.tintBack === true
            transform: Matrix4x4 { matrix: tp.d && tf.hh > 0 ? (tf.bk ? Qt.matrix4x4(1, tf.s / tf.hh, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1) : Qt.matrix4x4(1, -tf.s / tf.hh, 0, tf.s, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1)) : Qt.matrix4x4() }
        }
    }
    // 0.18.2: ✕ ▾ ▲ ▼ drawn as lines (the deck's font showed them as boxes). kind: x, down, up; 0.24.0: arrow, both, check.
    component CcGlyph: Canvas {
        property string kind: "x"
        property color ink: "#ffffff"
        property real stroke: 3
        width: 22; height: 22
        onInkChanged: requestPaint()
        onKindChanged: requestPaint()
        onPaint: {
            var c = getContext("2d"), w = width, h = height, p = stroke
            c.reset(); c.strokeStyle = ink; c.lineWidth = stroke; c.lineCap = "round"; c.lineJoin = "round"
            c.beginPath()
            if (kind === "x") { c.moveTo(p, p); c.lineTo(w - p, h - p); c.moveTo(w - p, p); c.lineTo(p, h - p) }
            else if (kind === "down") { c.moveTo(p, h * 0.3); c.lineTo(w / 2, h * 0.72); c.lineTo(w - p, h * 0.3) }
            else if (kind === "check") { c.moveTo(p, h * 0.55); c.lineTo(w * 0.4, h * 0.8); c.lineTo(w - p, h * 0.2) }
            else if (kind === "arrow" || kind === "both") {
                var a = h * 0.28
                c.moveTo(p, h / 2); c.lineTo(w - p, h / 2)
                c.moveTo(w - p - a, h / 2 - a); c.lineTo(w - p, h / 2); c.lineTo(w - p - a, h / 2 + a)
                if (kind === "both") { c.moveTo(p + a, h / 2 - a); c.lineTo(p, h / 2); c.lineTo(p + a, h / 2 + a) }
            }
            else { c.moveTo(p, h * 0.7); c.lineTo(w / 2, h * 0.28); c.lineTo(w - p, h * 0.7) }
            c.stroke()
        }
    }
    // 0.21.0: an icon of an icon group, drawn from the helper's outlines (24 x 24, stroke 2, round
    // ends; the deck font has no emoji), or a number badge (n1..n5) or a letter badge (l:X).
    // r: the clock (its ccIconDefs). Repaints when the icon, colour or size changes.
    component CcIcon: Item {
        id: ci
        property var r: null
        property string icon: ""
        property color ink: "#ffffff"
        readonly property bool num: /^n[1-5]$/.test(icon)
        readonly property bool letter: /^l:[A-Z0-9]$/.test(icon)
        readonly property var def: r && r.ccIconDefs && !num && !letter ? r.ccIconDefs[icon] || null : null
        // 0.21.6: an id this build doesn't know (a newer build's icon) stays in the rule and shows as "?"
        readonly property bool unknown: icon !== "" && !num && !letter && !!r && !!r.ccIconDefs && !def
        width: 24; height: 24
        Canvas {
            id: cic
            anchors.fill: parent
            renderStrategy: Canvas.Immediate
            onPaint: {
                var c = getContext("2d")
                if (ci.r) ci.r.ccIconDraw(c, ci.icon, ci.ink, width, height); else c.reset()
            }
        }
        Text {
            visible: ci.num || ci.letter || ci.unknown
            anchors.centerIn: parent
            text: ci.num ? ci.icon.charAt(1) : (ci.letter ? ci.icon.charAt(2) : (ci.unknown ? "?" : ""))
            font.family: ci.r ? ci.r.ccEoFont : ""; font.pixelSize: Math.round(ci.height * 0.55); font.bold: true; color: ci.ink
        }
        onIconChanged: cic.requestPaint()
        onInkChanged: cic.requestPaint()
        onDefChanged: cic.requestPaint()
        onWidthChanged: cic.requestPaint()
    }
    // 0.21.7: a row's icon: drawn once per icon and colour by the clock (ccIconSrc) and shown as a picture every row
    // shares (was a Canvas per icon on every row, drawn again for each row scrolled in). A Canvas of its own (CcIcon)
    // only when that picture can't be made.
    component CcRowIcon: Item {
        id: ri
        property var r: null
        property string icon: ""
        property string ink: "#ffffff"
        readonly property string src: r && icon !== "" ? r.ccIconSrc(icon, ink) : ""
        readonly property bool pic: src.indexOf("data:") === 0
        readonly property bool num: /^n[1-5]$/.test(icon)
        readonly property bool letter: /^l:[A-Z0-9]$/.test(icon)
        readonly property bool unknown: icon !== "" && !num && !letter && !!r && !!r.ccIconDefs && !r.ccIconDefs[icon]
        width: 24; height: 24
        Image { anchors.fill: parent; visible: ri.pic; source: ri.pic ? ri.src : ""; smooth: true; mipmap: true }
        Text {
            visible: ri.src !== "" && (ri.num || ri.letter || ri.unknown)
            anchors.centerIn: parent
            text: ri.num ? ri.icon.charAt(1) : (ri.letter ? ri.icon.charAt(2) : (ri.unknown ? "?" : ""))
            font.family: ri.r ? ri.r.ccEoFont : ""; font.pixelSize: Math.round(ri.height * 0.55); font.bold: true; color: ri.ink
        }
        Loader {
            anchors.fill: parent
            active: ri.src === "" && ri.icon !== ""
            sourceComponent: Component { CcIcon { r: ri.r; icon: ri.icon; ink: ri.ink } }
        }
    }
    // 0.24.0: the number of a song in a pair; n 0: an empty round.
    component CcNum: Rectangle {
        property var r: null
        property int n: 0
        width: 34; height: 34; radius: 17
        color: n > 0 ? "#ffffff" : "transparent"; border.width: n > 0 ? 0 : 2; border.color: r ? r.ccEoLine : "#526688"
        Text { anchors.centerIn: parent; visible: parent.n > 0; text: parent.n; font.family: parent.r ? parent.r.ccEoFont : ""; font.pixelSize: 18; font.bold: true; color: "#0b0f15" }
    }
    id: root
    objectName: "TimeIndicator"
    height: statusBar.height
    spacing: 10

    property alias dividerVisible: divider.visible

    // ---- settings: these defaults until the helper answers, then the helper's (set in the Colours pop-up) ----
    property var ccConfig: /*CC_CONFIG*/{
        "rules": [],   // 0.41.0: no colours until the helper has said which (these were the 8 built-in ones)
        "wholeWords": true,
        "tint": 0.16,
        "stripe": 6,
        "debug": false,
        "rbPalette": ["#ff4fd8", "#ff3b30", "#ff9500", "#ffd60a", "#34c759", "#32d6e8", "#0a84ff", "#af52de"],
        "chips": true,
        "chipsAt": "bottom",
        "pendingMarks": true,
        "deckStripe": true,
        "rowTint": true,
        "rowLine": true,
        "tags": true
    }/*END_CC_CONFIG*/
    // 0.15.0: the deck's brightness (bright or dark rooms) scales the tint, whatever stick is shown.
    property real ccBrightMine: 0         // the Colours pop-up's unsaved choice (0 none)
    readonly property real ccBright: ccBrightMine > 0 ? ccBrightMine : (Number(ccConfig.bright) > 0 ? Number(ccConfig.bright) : 1)
    readonly property real ccTint: Math.max(0, Math.min(0.8, (Math.min(0.6, Number(ccConfig.tint) || 0)) * ccBright))
    readonly property int ccStripe: Math.max(0, Math.min(24, Math.round(Number(ccConfig.stripe) || 0)))
    // 0.26.0: what the rekordbox tracks of a stick show is chosen per stick (More, rekordbox options, BETA): their
    // tags (sticks in neither list), their rekordbox colour (rbUse), or both, tags first (rbBoth). ccRbOn: any stick
    // shows rekordbox colours. As Config.rbBeta in the helper: a missing switch is on when rbUse has sticks.
    readonly property var ccRbUse: ccConfig.rbUse || []
    readonly property var ccRbBoth: ccConfig.rbBoth || []
    readonly property bool ccRbOn: (typeof ccConfig.rbBeta === "boolean" ? ccConfig.rbBeta : ccRbUse.length > 0) && ccRbUse.length + ccRbBoth.length > 0
    // The rekordbox colour ("" none) in an answer of the helper's /rbcolors: "#rrggbb|name", "+#rrggbb|name", "~#rrggbb|name".
    function ccRbHexOf(v) {
        var m = typeof v === "string" ? /^[+~]?#([0-9a-fA-F]{6})/.exec(v) : null
        return m ? m[1].toLowerCase() : ""
    }
    readonly property bool ccChipsOn: ccConfig.chips !== false
    readonly property bool ccPendOn: ccConfig.pendingMarks !== false
    readonly property bool ccDeckStripeOn: ccConfig.deckStripe !== false
    // 0.23.1: the track list's tint and stripe, each on or off as a whole (this deck, every stick). The decks'
    // stripes have their own switch (above); View's Tint / Line per group and the Look settings are kept while off.
    readonly property bool ccRowTintOn: ccConfig.rowTint !== false
    readonly property bool ccRowLineOn: ccConfig.rowLine !== false
    // Does this item paint its own area (a Rectangle with a colour, or an image)? (0.14.5)
    function ccPaints(c) {
        try {
            if (c.radius !== undefined && c.border !== undefined && c.color !== undefined) return c.color.a > 0
            if (c.source !== undefined && c.fillMode !== undefined) return String(c.source) !== ""
        } catch (e) {}
        return false
    }
    // A track row's title column (song_tracklist, else title_tracklist, else the Text showing the title), in row
    // coordinates {x, y, w, h}, or null. 0.21.16: stops at the named column (it used to walk the whole row for the
    // title and artist boxes, which nothing has used since 0.21.14).
    function ccRowFind(row) {
        var title = "", txt = null
        try { title = row.modelData && row.modelData.title ? String(row.modelData.title).trim() : "" } catch (e) {}
        var q = [row], qd = [0], qi = 0
        function boxOf(x) { var p = x.mapToItem(row, 0, 0); return { x: Math.round(p.x), y: Math.round(p.y), w: Math.round(x.width), h: Math.round(x.height) } }
        while (qi < q.length) {
            var x = q[qi], d = qd[qi]
            qi++
            if (!x) continue
            try {
                if (x !== row && x.visible && x.width > 0) {
                    if (/^(song|title)_tracklist$/i.test(String(x.objectName || ""))) return boxOf(x)
                    if (!txt && title !== "" && x.text !== undefined && x.font !== undefined && String(x.text).trim() === title) txt = x
                }
            } catch (er) {}
            if (d >= 7) continue
            var ch = null
            try { ch = x.children } catch (er2) {}
            if (ch) for (var c = 0; c < ch.length; c++) if (ch[c] && ch[c].objectName !== "ccOverlay" && ch[c].objectName !== "ccTintLayer") { q.push(ch[c]); qd.push(d + 1) }
        }
        try { return txt ? boxOf(txt) : null } catch (er3) { return null }
    }
    // Colour sets (0.14.0): set 1's rules are ccConfig.rules, sets 2 and 3 carry their own.
    // 0.20.0: up to 6 colour groups (called "sets" in the code and files; 3 before). Same limit as the helper's maxSets.
    readonly property int ccMaxSets: 6
    readonly property int ccAllMask: (1 << ccMaxSets) - 1
    readonly property int ccSetN: ccConfig.sets && ccConfig.sets.length > 1 ? Math.min(ccMaxSets, ccConfig.sets.length) : 1
    readonly property var ccSetNames: {
        var out = [], st = ccConfig.sets || []
        for (var k = 0; k < ccSetN; k++) out.push(st[k] && st[k].name ? String(st[k].name) : (ccSetN > 1 ? "Group " + (k + 1) : "Colours"))
        return out
    }
    // ---- 0.16.0: each stick's tracks in that stick's colours, at the same time ----
    // While a stick has a colours file, the helper sends every look in use (looks: by drive, "" the
    // deck's own; looksRoot: the folder the drives are in). A row, a deck header and Track Info take the
    // look of the drive their file is on; a drive without its own look takes the deck's. The settings
    // (ccConfig) are the shown stick's look, the one the Colours pop-up works with. What the deck taps
    // (sets shown) counts per slot (set 1, 2, 3) for every look. Without looks: ccConfig for all.
    property var ccLooksIn: null
    property string ccLooksRoot: ""
    function ccLookOf(cfg, key) {
        var st = cfg.sets || [], n = st.length > 1 ? Math.min(ccMaxSets, st.length) : 1
        var lk = { key: key, setN: n, names: [], opac: [], compiled: [], chips: [], splitW: [], iconMask: 0, iconTintMask: 0, sys: [] }
        for (var k = 0; k < n; k++) {
            if (st[k] && st[k].kind === "icon") lk.iconMask |= (1 << k)   // 0.21.0: an icon group
            lk.names.push(st[k] && st[k].name ? String(st[k].name) : (n > 1 ? "Group " + (k + 1) : "Colours"))
            var rl = k === 0 ? (cfg.rules || []) : ((st[k] || {}).rules || [])
            var sy = ccSysOf(st[k])
            lk.sys.push(sy)
            lk.compiled.push(ccCompileRules(rl, sy))
            // 0.21.5: an icon group whose rules have a row tint colour tints too (else it keeps no place in the tint)
            if ((lk.iconMask >> k) & 1) for (var ti = 0; ti < lk.compiled[k].length; ti++) if (lk.compiled[k][ti].t !== "") { lk.iconTintMask |= (1 << k); break }
            lk.chips.push(ccChipsFrom(rl, sy))
        }
        for (k = 0; k < ccMaxSets; k++) { var o = st[k] ? Number(st[k].opacity) : 1; lk.opac.push(o > 0 && o <= 1 ? Math.max(0.1, o) : 1) }
        var sp = cfg.split, ok = n > 1 && sp && sp.length === n
        for (k = 0; k < n; k++) { var v = ok ? Number(sp[k]) : 1; if (!(v > 0)) ok = false; lk.splitW.push(v) }
        if (!ok) { lk.splitW = []; for (k = 0; k < n; k++) lk.splitW.push(1) }
        while (lk.splitW.length < ccMaxSets) lk.splitW.push(0)
        lk.tintSplit = n > 1 && cfg.tintSplit === true
        // 0.19.1: the line's parts sized by stripeSplit (top to bottom); a split tint's parts may meet on slants.
        var ls = cfg.stripeSplit; lk.lineW = []
        ok = n > 1 && ls && ls.length === n
        for (k = 0; k < n; k++) { v = ok ? Number(ls[k]) : 1; if (!(v > 0)) ok = false; lk.lineW.push(v) }
        if (!ok) { lk.lineW = []; for (k = 0; k < n; k++) lk.lineW.push(1) }
        while (lk.lineW.length < ccMaxSets) lk.lineW.push(0)
        lk.tintDiag = lk.tintSplit && cfg.tintDiag === true
        // 0.19.8: the order of the parts (set numbers), tint left to right, line top to bottom
        lk.tintOrd = ccOrderOf(cfg.tintOrder, n)
        lk.lineOrd = ccOrderOf(cfg.stripeOrder, n)
        lk.tintTop = cfg.tintTop === true   // 0.44.0: several tags of one group: only the highest, or all of them
        lk.lineTop = cfg.lineTop === true
        lk.tintBack = lk.tintDiag && cfg.tintBack === true   // 0.19.3: slants the other way
        // 0.19.9: blank (uncoloured) blocks at the ends of a split tint, as fractions of the row; each
        // block's edge with its neighbour slanted or straight on its own.
        lk.blankS = lk.tintSplit ? ccBlankOf(cfg.blankStart) : 0
        lk.blankE = lk.tintSplit ? ccBlankOf(cfg.blankEnd) : 0
        if (lk.blankS + lk.blankE > 0.95) { lk.blankS = 0; lk.blankE = 0 }   // 0.21.5: was 60 %
        lk.blankSS = lk.blankS > 0 && cfg.blankStartSlant === true
        lk.blankES = lk.blankE > 0 && cfg.blankEndSlant === true
        lk.tintSet = typeof cfg.tintSet === "number" && cfg.tintSet >= -1 && cfg.tintSet < n ? cfg.tintSet : 0
        lk.tintRaw = Number(cfg.tint) || 0
        lk.stripe = Math.max(0, Math.min(24, Math.round(Number(cfg.stripe) || 0)))
        return lk
    }
    function ccBlankOf(v) { var b = Number(v) || 0; return b >= 2 && b <= 90 ? b / 100 : 0 }   // 0.21.5: up to 90 % (was 40)
    function ccBlankPct(v) { return Math.round(ccBlankOf(v) * 200) / 2 }   // 0.21.5: as half percent steps (10, not 10.000000000000002)
    // An order of n sets (0..n-1 once each), padded to ccMaxSets; anything else: the set order.
    function ccOrderOf(o, n) {
        var out = [], ok = !!o && o.length === n, seen = {}
        for (var k = 0; ok && k < n; k++) { var v = Number(o[k]); if (!(v >= 0 && v < n) || seen[v]) ok = false; else { seen[v] = 1; out.push(v) } }
        if (!ok) { out = []; for (k = 0; k < n; k++) out.push(k) }
        for (k = n; k < ccMaxSets; k++) out.push(k)
        return out
    }
    readonly property var ccMainLook: ccLookOf(ccConfig, "*")
    readonly property var ccLookMap: {
        var m = {}, l = ccLooksIn
        if (l) for (var k in l) m[k] = ccLookOf(l[k] || {}, "d:" + k)
        return m
    }
    // The drive (folder under the media root) a file is on, or "".
    function ccDriveOf(p) {
        var r = ccLooksRoot
        p = ccStr(p)
        if (r !== "" && p.indexOf(r) === 0) {
            var rest = p.slice(r.length), i = rest.indexOf("/")
            if (i > 0) return rest.slice(0, i)
        }
        if (p.slice(0, 4) === "net:") return ccNetKey(p)
        // (0.19.17's guess from other path forms is gone: it didn't fix the deck stripe; 0.20.1 asks the helper.)
        return ""
    }
    // The look that colours a file's track.
    function ccLookFor(p) {
        var l = ccLooksIn, lk = ccMainLook
        // 0.19.8 (deck photo: rows scrolled in showed another look for a moment): a new row's file path can
        // arrive a moment after the row; until then it takes the shown look (ccMainLook), not the deck's own.
        if (l && ccStr(p) !== "") {
            var d = ccDriveOf(p), key = d !== "" && l[d] !== undefined ? d : ""
            if (key !== ccStr(ccConfig.source)) lk = ccLookMap[key] || ccMainLook
        }
        // 0.19.4: while a Look slider / share border moves, every row shows the moving value (on the deck the
        // edited look's key and the rows' could differ, so 0.19.2/0.19.3 rows only changed after letting go).
        var lv = ccLkLive
        return lv ? ccLookLive(lk, lv) : lk
    }
    // 0.21.8: a row overlay's settings in one object, for the file p. Given to the overlay when it is made, so its
    // bindings (tint parts, colours, icons ...) are worked out once with the right values instead of once more for
    // each setting sync() then changed from the defaults; sync() compares against the same values later.
    function ccOvState(p) {
        var lk = ccLookFor(p), rk = ccRulesRev + "|" + lk.key
        return { rules: lk.compiled, rulesKey: rk, rulesRev: ccRulesRev, rulePack: { r: lk.compiled, key: rk }, lookKey: lk.key,
                 overrides: ccOverrides, overridesRev: ccOverridesRev, rb: ccRb, rbRev: ccRbRev,
                 tint: ccRowTintOn ? ccTintOf(lk.tintRaw) : 0, stripe: ccRowLineOn ? lk.stripe : 0, rbOn: ccRbOn, rbTintOn: (ccTintMaskAll & ((1 << lk.setN) - 1)) !== 0,
                 pendOn: ccPendOn, setN: lk.setN, viewMask: ccViewMaskAll, iconMask: lk.iconMask,
                 tintMask: ccTintMaskAll & ~(lk.iconMask & ~lk.iconTintMask),   // 0.21.5: icon groups tint only with tint colours
                 lineMask: ccLineMaskAll, tintSet: lk.tintSet, opac: lk.opac, wts: lk.splitW, tintSplit: lk.tintSplit, lineW: lk.lineW,
                 tintDiag: lk.tintDiag, tintBack: lk.tintBack, tintTop: lk.tintTop, lineTop: lk.lineTop, tintOrd: lk.tintOrd, lineOrd: lk.lineOrd,
                 blankS: lk.blankS, blankE: lk.blankE, blankSS: lk.blankSS, blankES: lk.blankES, mark: ccPairMarks[String(p).toLowerCase()] || null }
    }
    function ccOvInit(row, p, sib) {
        var o = ccOvState(p)
        o.row = row; o.sib = sib
        var w = 0
        try { w = Number(row.width) || 0 } catch (e) {}
        if (w > 0) o.tintW = w   // the tint is worked out at the row's width straight away
        return o
    }
    // 0.19.2: while a Look slider moves, the rows of the look being edited show its value at once.
    // ccLkLive: {key, tint?, stripe?, split?} (null: nothing moving).
    property var ccLkLive: null
    property real ccNarrowAt: 0.85         // 0.19.12: a track row narrower than this share of the screen: playlist menu open, no tint
    // 0.19.11 (a photo of 0.19.10: rows kept the saved shares during a drag): Engine runs more than one copy of
    // this clock, and every copy searched the lists and coloured rows, so a row's overlay could belong to a copy that
    // didn't know about the drag (or had older settings). Now ONE copy (the leader, the first one up) does all the
    // work; the others only show the clock and mirror the leader's "N waiting" and
    // pass taps on to it. When the leader goes away, another copy takes over.
    property var ccPeers: []
    property bool ccIdle: true            // not the leader (yet): no searching, polling or colouring
    property bool ccBooted: false
    // 0.21.16: typed, so it turns null (and says so) the moment the leader is destroyed: a follower then boots again
    // at once. That and the leader's own hand-over replace the 3 s "is my leader still there" check.
    property Item ccLeader: null
    onCcLeaderChanged: if (!ccLeader && ccIdle && ccBooted && !ccDying) Qt.callLater(ccBoot)
    readonly property var ccL: ccIdle && ccLeader ? ccLeader : root
    readonly property double ccBorn: Date.now()
    property int ccLedLooks: 0            // looks for an older leader still to do (0.21.16; 10 looks, 3 s apart)
    function ccIsLeader() { return !ccIdle && !ccDying }
    function ccPeerOk(p) { try { return !!p && p !== root && !p.ccDying && p.ccBooted === true } catch (e) { return false } }
    function ccBoot() {
        if (ccDying) return
        ccFindPeers()
        var lead = null
        for (var i = 0; i < ccPeers.length; i++) { var p = ccPeers[i]; if (ccPeerOk(p) && p.ccIsLeader()) { lead = p; break } }
        ccBooted = true
        if (lead) { ccFollow(lead); return }
        ccTakeOver()
    }
    function ccFollow(lead) {
        var was = !ccIdle
        ccLeader = lead
        ccIdle = true
        if (was) {
            ccStandDown()
            for (var i = 0; i < ccPeers.length; i++) { try { if (ccPeerOk(ccPeers[i]) && ccPeers[i] !== lead) ccPeers[i].ccFollow(lead) } catch (e) {} }   // 0.21.16: those that followed this one
        }
    }
    function ccTakeOver() {
        if (ccDying || !ccIdle) return
        ccIdle = false
        ccLeader = null
        ccLedLooks = 10
        ccFindPeers(ccBooted)   // taking over from a leader that went: clear what it left
        for (var i = 0; i < ccPeers.length; i++) { try { if (ccPeerOk(ccPeers[i])) ccPeers[i].ccFollow(root) } catch (e) {} }
        ccFetchConfig()
        ccStartFull()
        ccPlaySig = ""; ccPlayKick()
        ccTagFieldsTake()
        ccTileTake()
    }
    // A copy that led and now follows (two came up at once): its overlays and connections go; the leader makes its own.
    function ccStandDown() {
        ccColoursClose()
        ccPairPick = null   // its line in the track lists goes; the leader has its own
        ccSliceTimer.stop(); ccScanning = false
        for (var key in ccWatched) ccUnwatch(ccWatched[key])
        ccWatched = ({})
        for (var c = 0; c < ccHostConns.length; c++) {
            var e = ccHostConns[c]
            try { e.h.childrenChanged.disconnect(root, e.c); e.h.visibleChanged.disconnect(root, e.c) } catch (x) {}
        }
        ccHostConns = []
        for (var h = 0; h < ccHosts.length; h++) {
            var k = null
            try { k = ccHosts[h].children } catch (x) { continue }
            for (var j = 0; k && j < k.length; j++) {
                try {
                    var it = k[j]
                    if (it && it.objectName === "ccOverlay" && it.ownRoot === root) { it.destroy(); continue }
                    var kk = it ? it.children : null
                    for (var m = 0; kk && m < kk.length; m++) if (kk[m] && kk[m].objectName === "ccOverlay" && kk[m].ownRoot === root) kk[m].destroy()
                } catch (x) {}
            }
        }
        ccSibOv = ({})
        ccHosts = []
        for (var s2 = 0; s2 < ccDeckHeads.length; s2++) { try { if (ccDeckHeads[s2].st) ccDeckHeads[s2].st.destroy() } catch (x) {} }
        ccDeckHeads = []
        for (var b = 0; b < ccInfos.length; b++) { try { var cb = ccChipBarOf(ccInfos[b]); if (cb) cb.destroy() } catch (x) {} }
        ccInfos = []
    }
    // Two leaders can only come from copies starting at the same moment: a new leader looks for an older one during its
    // first 30 s, and follows it. 0.21.16: nothing runs after that, and never in a follower (ccLeader tells it).
    Timer {
        interval: 3000; repeat: true; running: root.ccLedLooks > 0 && !root.ccIdle && !root.ccDying
        onTriggered: {
            root.ccLedLooks--
            root.ccFindPeers()
            for (var i = 0; i < root.ccPeers.length; i++) {
                var p = root.ccPeers[i]
                if (root.ccPeerOk(p) && p.ccIsLeader() && p.ccBorn < root.ccBorn) { root.ccFollow(p); return }
            }
        }
    }
    // The other clock copies; with sweep, also destroys what another copy made (overlays, tint layers, deck stripes,
    // Track Info chips): after a takeover the old leader's are left behind with nothing to drive them.
    readonly property var ccOurNames: ({ ccOverlay: 1, ccTintLayer: 1, ccDeckStripe: 1, ccChips: 1, ccPickLine: 1 })
    function ccFindPeers(sweep) {
        var out = [], st = [ccTop()], n = 0, old = []
        while (st.length > 0 && n < 60000) {
            var x = st.pop(); n++
            var k = null
            try {
                if (x !== root && typeof x.ccTakeOver === "function") { out.push(x); continue }
                if (sweep && ccOurNames[x.objectName] === 1) { var o = null; try { o = x.ownRoot } catch (e2) {} if (o !== root) { old.push(x); continue } }
                k = x.children
            } catch (e) { continue }
            if (k) for (var i = 0; i < k.length; i++) st.push(k[i])
        }
        ccPeers = out
        for (var m = 0; m < old.length; m++) { try { old[m].destroy() } catch (e3) {} }
    }
    // 0.19.3 (rows scrolled into view showed the old shares for a moment): everything a row's look
    // depends on, in one key; every overlay (on screen or not) re-reads its settings the moment it changes,
    // instead of waiting for the next pass over the list.
    readonly property string ccSyncKey: ccRev + "|" + ccRulesRev + "|" + ccOverridesRev + "|" + ccRbRev + "|" + JSON.stringify(ccLkLive)
        + "|" + ccViewMaskAll + "|" + ccTintMaskAll + "|" + ccLineMaskAll + "|" + ccBright + "|" + ccPendOn + "|" + ccRbOn + "|" + ccRowTintOn + "|" + ccRowLineOn + "|" + ccPairMarksRev
    function ccLookLive(lk, lv) {
        var o = {}
        for (var k in lk) o[k] = lk[k]
        if (lv.tint !== undefined) o.tintRaw = lv.tint
        if (lv.stripe !== undefined) o.stripe = lv.stripe
        if (lv.split !== undefined && lv.split.length === lk.setN) {   // a look with another number of sets keeps its own
            o.splitW = lv.split.slice()
            while (o.splitW.length < ccMaxSets) o.splitW.push(0)
        }
        if (lv.stripeSplit !== undefined && lv.stripeSplit.length === lk.setN) {
            o.lineW = lv.stripeSplit.slice()
            while (o.lineW.length < ccMaxSets) o.lineW.push(0)
        }
        if (lv.tintOrder !== undefined && lv.tintOrder.length === lk.setN) o.tintOrd = ccOrderOf(lv.tintOrder, lk.setN)
        if (lv.stripeOrder !== undefined && lv.stripeOrder.length === lk.setN) o.lineOrd = ccOrderOf(lv.stripeOrder, lk.setN)
        if (lv.blankStart !== undefined && lk.tintSplit) { o.blankS = ccBlankOf(lv.blankStart); o.blankSS = o.blankS > 0 && lv.blankStartSlant === true }
        if (lv.blankEnd !== undefined && lk.tintSplit) { o.blankE = ccBlankOf(lv.blankEnd); o.blankES = o.blankE > 0 && lv.blankEndSlant === true }
        return o
    }
    function ccTintOf(raw) { return Math.max(0, Math.min(0.8, Math.min(0.6, Number(raw) || 0) * ccBright)) }
    // Sets shown, for every slot: a look with more sets than the shown one keeps its extra sets shown.
    // 0.20.0: besides shown / hidden, each group can be left out of the row tint or the row line
    // (and deck stripes) alone: ccTintMask / ccLineMask, a bit per group, from hideTint / hideLine.
    readonly property int ccExtraMask: ccAllMask & ~((1 << ccSetN) - 1)
    readonly property int ccViewMaskAll: ccViewMask | ccExtraMask
    readonly property int ccTintMaskAll: (ccTintMask | ccExtraMask) & ccViewMaskAll
    readonly property int ccLineMaskAll: (ccLineMask | ccExtraMask) & ccViewMaskAll
    // Sets shown on the deck: the Colours pop-up's unsaved taps, else the settings'. A bit per set.
    property bool ccViewBusy: false
    property int ccViewMine: ccAllMask
    property int ccTintMine: ccAllMask
    property int ccLineMine: ccAllMask
    function ccMaskOf(list) {
        var m = (1 << ccSetN) - 1, h = list || []
        for (var i = 0; i < h.length; i++) { var k = Number(h[i]); if (k >= 0 && k < ccSetN) m &= ~(1 << k) }
        return m
    }
    readonly property int ccViewMask: ccViewBusy ? ccViewMine & ((1 << ccSetN) - 1) : ccMaskOf(ccConfig.hidden)
    readonly property int ccTintMask: ccViewBusy ? ccTintMine & ((1 << ccSetN) - 1) : ccMaskOf(ccConfig.hideTint)
    readonly property int ccLineMask: ccViewBusy ? ccLineMine & ((1 << ccSetN) - 1) : ccMaskOf(ccConfig.hideLine)
    onCcViewMaskChanged: ccSchedule()
    property int ccWaiting: 0             // tracks whose edit waits in EngineX's queue (for "N waiting")
    property real ccRev: -1
    property var ccOverrides: ({})        // {byFile: {row absolutePath: comment}} saved in the editor, until EngineX applies it
    property int ccOverridesRev: 0
    property double ccOverRev: 0          // the helper's number for them (0.28.0)
    property var ccRb: ({})               // row file path -> what it shows of rekordbox, as the helper's /rbcolors says
    property int ccRbRev: 0
    property int ccRbN: 0                 // entries in ccRb
    property string ccRbKey: ""           // what ccRb was filled with (the choices, the palette, the sticks' rekordbox files)
    property bool ccRbBusy: false
    property int ccFails: 0               // helper requests failed in a row
    property int ccCfgDelay: 5000         // config poll while the helper doesn't answer: 5 s, doubling to 60 s
    property bool ccDying: false

    // Every request to the helper: one place for the time-out and for counting failures.
    // After two failures in a row (no answer at all) the editor is taken as closed, so its timers stop.
    // onFail gets the helper's answer when there was one (an error reply), else "".
    property var ccInflight: []
    function ccRequest(method, path, body, onOk, onFail, waitMs) {
        if (ccPort > 0) { ccSend(ccPort, method, path, body, onOk, onFail, waitMs); return }
        ccHeld.push([method, path, body, onOk, onFail, waitMs])
        ccFindHelper()
    }
    // 0.41.0 (another mod had our port, and this file believed its answers): the helper takes the first free
    // port of ccPorts (the same list as "ports" in helper/port.go). Nothing but GET /status is sent to a port until it
    // has answered as Track Tags; an answer without the helper's own header, or none, and the port is looked for
    // again at the next request. Requests made meanwhile are held, and fail when no helper is found.
    readonly property var ccPorts: [21861, 24861, 27861, 30861]
    property int ccPort: 0                // where our helper answered, 0 not known
    property var ccHeld: []
    property var ccFinding: null          // the search that is running: {xhrs, left, over}
    property int ccFindFails: 0           // searches in a row that found no helper
    readonly property bool ccHelperGone: ccFindFails >= 2   // the pop-up says so (the first one may just be too early)
    function ccIsOurs(xhr) {
        try { return String(xhr.getResponseHeader("X-Track-Tags") || "") === "1" } catch (e) { return false }
    }
    function ccLost(port) { if (ccPort === port) ccPort = 0 }
    function ccFindHelper() {
        if (ccFinding || ccDying) return
        var f = { xhrs: [], left: ccPorts.length, over: false }
        ccFinding = f
        ccFindTimer.restart()
        ccPorts.forEach(function(port) {
            var x = new XMLHttpRequest(), done = false
            var no = function() { if (done) return; done = true; if (--f.left === 0) root.ccFindDone(f, 0) }
            f.xhrs.push(x)
            x.onreadystatechange = function() {
                if (x.readyState !== XMLHttpRequest.DONE || f.over || done) return
                var app = ""
                try { if (x.status === 200 && root.ccIsOurs(x)) app = String(JSON.parse(x.responseText).app) } catch (e) {}
                if (app === "track-tags") { done = true; root.ccFindDone(f, port) } else no()
            }
            try { x.open("GET", "http://127.0.0.1:" + port + "/status"); x.send() } catch (e) { no() }
        })
    }
    function ccFindDone(f, port) {
        if (f.over) return
        f.over = true
        ccFindTimer.stop()
        if (ccDying) return
        f.xhrs.forEach(function(x) { try { if (x.readyState !== XMLHttpRequest.DONE) x.abort() } catch (e) {} })
        ccFinding = null
        ccPort = port
        ccFindFails = port > 0 ? 0 : ccFindFails + 1
        var l = ccHeld
        ccHeld = []
        l.forEach(function(q) {
            if (port > 0) { root.ccSend(port, q[0], q[1], q[2], q[3], q[4], q[5]); return }
            root.ccFails++
            if (q[4]) { try { q[4]("") } catch (e) {} }
        })
    }
    Timer { id: ccFindTimer; interval: 3000; onTriggered: if (root.ccFinding) root.ccFindDone(root.ccFinding, 0) }
    // 0.47.0: songs on a stick in another deck on the network are named "net://<that deck's id>/<stick>/...". A song
    // loaded from a stick in this deck is named so too, with this deck's own id, so the helper is told that id.
    function ccNetId() {
        var t = ccPlanckTr("/Network/NetworkId"), s = ""
        try { s = t ? ccStr(t.string) : "" } catch (e) {}
        s = s.replace(/[{}]/g, "").toLowerCase()
        return /^[0-9a-f-]{1,64}$/.test(s) ? s : ""
    }
    readonly property string ccNetWhy: "This song is on a stick in another deck. Tag or pair it on that deck"   // as errOtherDeck in helper/netfile.go
    // 0.48.0: the stick such a song is on, as the helper names it ("net:<deck id>/<stick>", netKey in helper/netstick.go);
    // "" for any other file. The helper reads that stick's settings from its deck; they are among ccLooksIn by this name.
    function ccNetKey(p) {
        p = ccStr(p)
        if (p.slice(0, 4).toLowerCase() !== "net:") return ""
        var a = p.slice(6).split("/")
        if (a.length < 3 || a[1] === "") return ""
        var h = a[0]
        try { h = decodeURIComponent(h) } catch (e) {}
        h = h.replace(/[{}]/g, "").toLowerCase()
        return h === "" ? "" : "net:" + h + "/" + a[1]
    }
    // A stick's name for the DJ, from its key in ccLooksIn.
    function ccLookName(k) {
        if (k.slice(0, 4) !== "net:") return k
        var v = k.slice(k.indexOf("/") + 1)
        try { v = decodeURIComponent(v) } catch (e) {}
        return v + " in the other deck"
    }
    property var ccNetMiss: null       // sticks in other decks whose settings didn't come: name -> why
    // The comments of such songs, as the list showed them: the helper can't look them up for a loaded song. Two halves of
    // at most 400, the older one goes.
    property var ccNetSongs: ({})
    property var ccNetSongsOld: ({})
    property int ccNetSongsN: 0
    function ccNetSongKey(p) { try { p = decodeURIComponent(p) } catch (e) {} return p.toLowerCase() }
    function ccNetSongNote(p, comment, genre) {
        var k = ccNetSongKey(p)
        if (ccNetSongs[k] === undefined && ++ccNetSongsN > 400) { ccNetSongsOld = ccNetSongs; ccNetSongs = ({}); ccNetSongsN = 1 }
        ccNetSongs[k] = { c: ccStr(comment), g: genre }
    }
    function ccNetSong(p) {
        p = ccStr(p)
        if (p.slice(0, 4).toLowerCase() !== "net:") return null
        var k = ccNetSongKey(p), s = ccNetSongs[k] || ccNetSongsOld[k] || null
        if (s) ccNetSongNote(p, s.c, s.g)   // still loaded: kept
        return s
    }
    // Is this file on a stick in another deck? The list names the songs of this deck's own sticks by their folder.
    function ccOnOtherDeck(p, fromList) {
        p = ccStr(p)
        if (p.slice(0, 4).toLowerCase() !== "net:") return false
        var h = p.slice(6), i = h.indexOf("/"), own = ccNetId()
        h = (i < 0 ? h : h.slice(0, i)).replace(/[{}]/g, "").toLowerCase()
        try { h = decodeURIComponent(h).replace(/[{}]/g, "") } catch (e) {}
        return own === "" ? fromList === true : h !== own
    }
    function ccSend(port, method, path, body, onOk, onFail, waitMs) {
        var xhr = new XMLHttpRequest()
        var rq = { xhr: xhr, t: Date.now(), done: false, fail: null, wait: waitMs || 10000 }
        var finish = function(ok, answered) {
            if (rq.done || root.ccDying) return
            rq.done = true
            var a = root.ccInflight, i = a.indexOf(rq)
            if (i >= 0) a.splice(i, 1)
            if (ok) {
                root.ccFails = 0
                if (onOk) { try { onOk(xhr.responseText) } catch (e) {} }
            } else {
                if (answered) root.ccFails = 0
                else {
                    root.ccFails++
                }
                var txt = ""
                try { txt = answered ? String(xhr.responseText || "") : "" } catch (e) {}
                if (onFail) { try { onFail(txt) } catch (e) {} }
            }
        }
        rq.fail = function() { finish(false, false) }
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            var ours = xhr.status > 0 && root.ccIsOurs(xhr)
            if (!ours && !rq.done) root.ccLost(port)
            finish(ours && xhr.status === 200, ours)
        }
        try {
            xhr.open(method, "http://127.0.0.1:" + port + path)
            if (body !== null) xhr.setRequestHeader("Content-Type", "application/json")
            var net = ccNetId()
            if (net !== "") xhr.setRequestHeader("X-Track-Tags-Net", net)
            ccInflight.push(rq)
            ccXhrArm()
            xhr.send(body === null ? undefined : body)
        } catch (e) { finish(false, false) }
    }
    // Requests the helper hasn't answered in 10 s (saves: 35 s) count as failed. 0.21.16: one shot at the moment the
    // first one is due, not a check every 2 s (the held settings request is always out, so that ran all the time).
    property double ccXhrDue: 0           // when the timer below goes off, 0 not running
    function ccXhrArm() {
        var due = 0
        for (var i = 0; i < ccInflight.length; i++) { var d = ccInflight[i].t + ccInflight[i].wait; if (due === 0 || d < due) due = d }
        if (due === 0 || (ccXhrDue > 0 && ccXhrDue <= due)) return   // nothing out, or it looks early enough already
        ccXhrDue = due
        ccXhrWatchdog.interval = Math.max(50, due - Date.now() + 20)
        ccXhrWatchdog.restart()
    }
    Timer {
        id: ccXhrWatchdog
        onTriggered: {
            root.ccXhrDue = 0
            var a = root.ccInflight.slice(), now = Date.now()
            for (var i = 0; i < a.length; i++) {
                if (now - a[i].t < a[i].wait) continue
                var f = a[i].fail
                try { a[i].xhr.abort() } catch (e) {}
                f()
            }
            root.ccXhrArm()
        }
    }

    // Ask the helper for the settings: at start until it answers, then while a track list is on screen.
    // The helper is told which settings rev this clock has: while nothing changed it answers
    // {same: true} without the settings and overrides, so there is little to parse here.
    // 0.19.3 (no polling every few seconds): extra adds query parts ("&wait=20": the helper holds
    // the answer until something changes; "&drives=A,B": drives the list shows tracks of), after(ok) runs last.
    function ccFetchConfig(extra, after, waitMs) {
        var q = "?rev=" + (root.ccRev >= 0 ? Math.round(root.ccRev).toFixed(0) : "-1") + "&over=" + Math.round(root.ccOverRev).toFixed(0) + (extra || "")
        ccRequest("GET", "/config" + q, null, function(txt) {
            root.ccCfgDelay = 3000
            var v = JSON.parse(txt)
            if (v && v.mediaRoot) root.ccMediaRoot = String(v.mediaRoot)
            if (!root.ccPollAlive && !root.ccPollBusy) Qt.callLater(root.ccLongPoll)
            if (after) Qt.callLater(after, true)
            if (!v) return
            if (root.ccIconDefs === null && !root.ccIconsBusy) root.ccLoadIcons()
            root.ccWaiting = Math.max(0, Number(v.waiting) || 0)
            if (!v.same && v.pairRev !== undefined) {
                if (JSON.stringify(root.ccPairPick) !== JSON.stringify(v.pairPick || null)) root.ccPairPick = v.pairPick || null
                root.ccPairRev = Number(v.pairRev) || 0
            }
            if (!v.same && v.config && v.rev !== root.ccRev) {
                root.ccConfig = v.config
                root.ccLooksRoot = v.looksRoot ? String(v.looksRoot) : ""
                if (JSON.stringify(v.looks || null) !== JSON.stringify(root.ccLooksIn)) root.ccLooksIn = v.looks || null
                root.ccNetMiss = v.netWhy || null
                root.ccLooksToast()
                // 0.28.0: the waiting edits only come along when they changed (2,000 of them are half a megabyte)
                var ov = v.overrides
                if (ov) {
                    root.ccOverrides = { byFile: ov.byFile || {}, waiting: ov.waiting || {} }
                    root.ccOverRev = Number(v.overRev) || 0
                    root.ccOverridesRev++
                } else root.ccRefreshChips()
                // Last: the rows and deck stripes read everything again when this changes (ccSyncKey, ccDeckCause).
                root.ccRev = v.rev
                // The rekordbox colours only when a choice, the palette or a stick's rekordbox files changed (rev also
                // changes on every save).
                var key = JSON.stringify([root.ccRbOn, v.config.rbPalette || null, root.ccRbUse, root.ccRbBoth, v.rbStamp || ""])
                if (key !== root.ccRbKey) {
                    if (root.ccRbKey !== "") { root.ccRb = ({}); root.ccRbN = 0; root.ccRbRev++; root.ccRbAsked = ({}); root.ccRbQueue = []; root.ccRbGen++ }
                    root.ccRbKey = key
                }
                root.ccSchedule()
                // New settings: look for the track list again at once rather than at the next back-off.
                if (root.ccHosts.length === 0 && !root.ccScanning) { root.ccBackoff = root.ccBackoffMin; root.ccStartFull() }
            }
            if (root.ccRbQueue.length > 0 && !ccRbTimer.running) ccRbTimer.start()
        }, function() {
            if (root.ccRev < 0 || root.ccFails >= 2) root.ccCfgDelay = Math.min(15000, Math.max(5000, root.ccCfgDelay * 2))
            if (after) Qt.callLater(after, false)
        }, waitMs)
    }
    // 0.21.0: the icons for icon groups, asked once: ccIconDefs id -> {name, cat, color, ops}; ccIconList in
    // the picker's order; ccIconCats the picker's section names.
    property var ccIconDefs: null
    // 0.21.7: draws an icon (id, colour) on a 2d context of w x h: the icon picker's CcIcon and the row pictures.
    function ccIconDraw(c, icon, ink, w, h) {
        c.reset()
        if (w <= 0 || icon === "") return
        var num = /^n[1-5]$/.test(icon), letter = /^l:[A-Z0-9]$/.test(icon)
        var def = !num && !letter && ccIconDefs ? ccIconDefs[icon] || null : null
        c.save(); c.scale(w / 24, h / 24)
        c.strokeStyle = ink; c.lineWidth = 2; c.lineCap = "round"; c.lineJoin = "round"
        if (num) { c.beginPath(); c.arc(12, 12, 9.5, 0, 2 * Math.PI); c.stroke() }
        else if (letter) { c.beginPath(); c.path = "M7.5 2.5h9a5 5 0 0 1 5 5v9a5 5 0 0 1-5 5h-9a5 5 0 0 1-5-5v-9a5 5 0 0 1 5-5z"; c.stroke() }
        else if (def) {
            var ops = def.ops || []
            for (var i = 0; i < ops.length; i++) {
                c.save()
                var rt = ops[i].r
                if (rt && rt.length === 3) { c.translate(rt[1], rt[2]); c.rotate(rt[0] * Math.PI / 180); c.translate(-rt[1], -rt[2]) }
                c.beginPath(); c.path = String(ops[i].d || ""); c.stroke()
                c.restore()
            }
        }
        c.restore()
    }
    // 0.21.7: row icons as pictures, drawn once per icon and colour on this hidden 64 px canvas and kept as PNG
    // data URLs (rows show them with Image, scaled down with mipmaps). "-": icons not loaded yet (draw nothing);
    // "": no picture (the row falls back to a Canvas of its own).
    property var ccIconImgs: ({})
    Canvas { id: ccIconPainter; width: 64; height: 64; visible: false; renderStrategy: Canvas.Immediate }
    function ccIconSrc(icon, ink) {
        if (icon === "") return ""
        var plain = /^n[1-5]$/.test(icon) || /^l:[A-Z0-9]$/.test(icon)
        if (!plain && !ccIconDefs) return "-"
        if (!ccIconPainter.available) return ""
        var key = icon + "|" + ink, u = ccIconImgs[key]
        if (u !== undefined) return u
        try {
            ccIconDraw(ccIconPainter.getContext("2d"), icon, ink, 64, 64)
            u = String(ccIconPainter.toDataURL("image/png"))
        } catch (e) { u = "" }
        if (u.indexOf("data:image/png") !== 0 || u.length < 64) u = ""
        ccIconImgs[key] = u
        return u
    }
    property var ccIconList: []
    property var ccIconCats: []
    property bool ccIconsBusy: false
    function ccLoadIcons() {
        ccIconsBusy = true
        ccRequest("GET", "/icons", null, function(txt) {
            root.ccIconsBusy = false
            var v = JSON.parse(txt) || {}, m = {}, l = v.icons || []
            for (var i = 0; i < l.length; i++) m[l[i].id] = l[i]
            root.ccIconList = l
            root.ccIconCats = v.cats || []
            root.ccIconDefs = m
        }, function() { root.ccIconsBusy = false })
    }
    // An icon's default colour (hex, no "#"): its own for a drawn icon; the badges are white.
    function ccIconHex(id) {
        var d = ccIconDefs ? ccIconDefs[id] : null
        return d && d.color ? String(d.color).replace("#", "").toLowerCase() : "e8edf3"
    }
    function ccIconName(id) {
        if (/^n[1-5]$/.test(id)) return "Number " + id.charAt(1)
        if (/^l:[A-Z0-9]$/.test(id)) return "Letter " + id.charAt(2)
        var d = ccIconDefs ? ccIconDefs[id] : null
        return d ? String(d.name) : (id && ccIconDefs ? "Unknown icon (" + id + ")" : "")
    }
    // 0.19.3: one request held open by the helper (up to 20 s, answered at once when the settings, a stick
    // or a queued edit change), asked again as soon as it answers. While it works, no 3 s checks.
    property bool ccPollBusy: false
    property bool ccPollAlive: false
    property string ccMediaRoot: ""
    function ccLongPoll() {
        if (ccDying || ccIdle || ccPollBusy || ccRev < 0) return
        ccPollBusy = true
        ccFetchConfig("&wait=20", function(ok) {
            root.ccPollBusy = false
            root.ccPollAlive = ok
            if (ok) root.ccLongPoll()
            else ccPollRetry.restart()
        }, 30000)
    }
    Timer { id: ccPollRetry; interval: 5000; onTriggered: root.ccLongPoll() }
    // 0.19.3: the list shows tracks of a drive it didn't show a moment ago (a stick just plugged in, or
    // opened): tell the helper now, so that stick's colours come at once.
    property var ccDrivesShown: []
    // 0.19.4: the drive of a file path in any form the deck reports: <media root>/X/…, file://X/…, or /X/…
    function ccDriveName(p0) {
        var r = ccMediaRoot !== "" ? ccMediaRoot : ccLooksRoot, p = String(p0), rest = ""
        if (r !== "" && p.indexOf(r) === 0) rest = p.slice(r.length)
        else if (p.slice(0, 7).toLowerCase() === "file:" + "/" + "/") rest = p.slice(7)   // no regex here: EngineX's check reads a doubled slash as a comment
        else rest = p
        while (rest.charAt(0) === "/") rest = rest.slice(1)
        var j = rest.indexOf("/")
        var d = j > 0 ? rest.slice(0, j) : ""
        try { d = decodeURIComponent(d) } catch (e) {}
        return d
    }
    // 0.19.6 (rows scrolled into view got their tint a moment late): a row waited for the helper's
    // rekordbox answer before showing any colour, on every drive. Only sticks that show rekordbox colours (rbUse,
    // rbBoth) need it; every other row colours at once.
    function ccRbMaybe(p) {
        if (!ccRbOn) return false
        var d = ccDriveName(p)
        return d === "" || ccRbUse.indexOf(d) >= 0 || ccRbBoth.indexOf(d) >= 0
    }
    // 0.26.0: with "Both" a row that has a tag doesn't wait for that answer either: its tags win.
    function ccRbTagsFirst(p) { return ccRbBoth.indexOf(ccDriveName(p)) >= 0 }
    function ccNoteDrives(paths) {
        var ds = [], ns = []
        for (var i = 0; i < paths.length; i++) {
            var n = ccNetKey(paths[i]), d = n !== "" ? n : ccDriveName(paths[i])
            if (d === "" || ds.indexOf(d) >= 0) continue
            ds.push(d)
            if (n !== "") ns.push(n)
        }
        var fresh = false
        for (i = 0; i < ds.length; i++) if (ccDrivesShown.indexOf(ds[i]) < 0) fresh = true
        ccDrivesShown = ds
        if (!fresh) return
        // 0.48.0: sticks in other decks go apart, one per line. Their settings are only asked for here, so a failed ask is made again.
        var own = ds.filter(function(x) { return ns.indexOf(x) < 0 })
        ccFetchConfig("&drives=" + encodeURIComponent(own.join(",")) + (ns.length > 0 ? "&nets=" + encodeURIComponent(ns.join("\n")) : ""),
                      ns.length > 0 ? function(ok) { if (!ok) root.ccDrivesShown = [] } : undefined)
    }
    // Before the helper answers (start-up), or if the held request stops working: the old checks.
    Timer { interval: root.ccCfgDelay; running: !root.ccIdle && (root.ccRev < 0 || (root.ccAnyShown && !root.ccPollAlive)); repeat: true; triggeredOnStart: true; onTriggered: root.ccFetchConfig() }
    // Otherwise, slowly while edits wait for a replug (so "N waiting" goes once the stick is replugged).
    Timer {
        interval: 15000; repeat: true
        running: !root.ccIdle && !(root.ccRev < 0 || root.ccAnyShown || root.ccPollAlive) && root.ccWaiting > 0
        onTriggered: root.ccFetchConfig()
    }

    // timing (not in the editor)
    property int ccBackoffMin: 3000    // retry search while no track list is known: 3 s, doubling...
    property int ccBackoffMax: 15000   // ... up to 15 s; any screen change on the deck searches at once
    property int ccBackoffEmptyMax: 120000 // a known list shown without rows: up to 2 min
    property int ccSafetyMs: 15000     // re-check a known list on screen (in case a row was missed; 0.19.3: was 2 s)
    property int ccSlice: 80           // items visited per slice of a search (one slice per 40 ms; 0.19.5's faster
                                       // slices felt slower on the deck, back to these in 0.19.6)
    property int ccWatchDepth: 5       // screens this close to the top are watched for showing/hiding
    property int ccChildDepth: 3       // ... and this close also for what they hold
    property int ccWatchMax: 400       // at most this many watched

    // Each rule as one regular-expression source and its colour: [{s, h}]. Plain strings, so they
    // pass between QML objects unchanged on any Qt version; each overlay builds its own RegExp.
    // ccRulesRev moves only when the compiled rules really change (ccConfig is replaced on every
    // settings rev, e.g. after each save), so the row overlays don't rebuild their RegExps for nothing.
    property int ccRulesRev: 0
    property string ccRulesSig: ""
    onCcCompiledSetsChanged: {
        var sig = JSON.stringify([ccCompiledSets, ccLooksIn])
        if (sig !== ccRulesSig) { ccRulesSig = sig; ccRulesRev++ }
    }
    onCcLooksInChanged: {
        var sig = JSON.stringify([ccCompiledSets, ccLooksIn])
        if (sig !== ccRulesSig) { ccRulesSig = sig; ccRulesRev++ }
    }
    // ---- 0.22.0: tag systems. A group's tags are symbols (#tag @tag ...), brackets ([tag] (tag)) or rekordbox
    // My Tags ("/* one / two */", read-only). The same rules as the helper's tagsys.go. A word is kept as written, but
    // "#peak" as "peak".
    readonly property string ccTagSymbols: "#!@$%^&"
    function ccSysOf(st) { var y = st ? st.sys : ""; return y === "bracket" || ccPlainSys(y) ? y : "" }
    // 0.29.0: "genre": a group that colours by the track's genre, read-only like My Tags (the helper's genre.go).
    // These two keep their words as they are.
    function ccPlainSys(y) { return y === "mytag" || y === "genre" }
    // A word taken apart: {o: its symbol or bracket, c: the closing bracket, t: the word itself}.
    function ccTagSplit(w) {
        w = String(w).trim()
        var n = w.length, a = w.charAt(0), z = w.charAt(n - 1)
        if (n > 1 && ccTagSymbols.indexOf(a) >= 0) return { o: a, c: "", t: w.slice(1) }
        if (n > 2 && ((a === "[" && z === "]") || (a === "(" && z === ")"))) return { o: a, c: z, t: w.slice(1, n - 1).trim() }
        return { o: "#", c: "", t: w }
    }
    // A word as it stands in a comment.
    function ccTagText(w, sys) {
        if (ccPlainSys(sys)) return String(w)
        var p = ccTagSplit(w)
        return p.o + p.t + p.c
    }
    // Each rule as plain data: {ws: its tags, lower case, split at whitespace, symbol or brackets included; mt: My Tags;
    // w: its first word as the settings have it, lower case; h: colour}. ccMatchHex finds the colour of a comment from
    // these. One list per colour set.
    readonly property var ccCompiledSets: {
        var out = []
        return ccMainLook.compiled
    }
    function ccCompileRules(rules, sys) {
        var out = []
        for (var i = 0; i < rules.length; i++) {
            var r = rules[i]
            var hex = String(r.color || "").replace("#", "").toLowerCase()
            if (!/^[0-9a-f]{6}$/.test(hex)) continue
            var ws = [], first = ""
            var words = r.words || []
            for (var j = 0; j < words.length; j++) {
                var w = String(words[j]).trim().toLowerCase()
                if (w === "") continue
                ws.push(ccTagText(w, sys).split(/\s+/))
                if (first === "") first = w
            }
            if (ws.length === 0) continue
            var th = String(r.tint || "").replace("#", "").toLowerCase()   // 0.21.5: an icon rule's own row tint
            out.push({ ws: ws, mt: sys === "mytag", gn: sys === "genre", w: first, h: hex, ic: String(r.icon || ""), t: /^[0-9a-f]{6}$/.test(th) ? th : "" })   // 0.21.0: icon
        }
        return out
    }
    // The colour (hex, no "#") the rules give a lower-case comment, or "". Every rule word is found
    // everywhere; a find inside a longer find of another rule doesn't count ("red" inside "red+blue"
    // or "red/blue"); of the rest, the first rule wins. Same as the helper's matchRule and the editor's matchInfo.
    function ccMatchHex(c, rules, all) {
        if (!c || !rules || rules.length === 0) return all === true ? [] : ""
        var f = [], items = null, gs = null, x = c.lastIndexOf("\u0002"), g = "", gAt = x + 1
        if (x >= 0) { g = c.slice(gAt); c = c.slice(0, x) }   // ccWithGenre: genre groups look in g, the others in c
        var bl = c.indexOf("/*") >= 0 ? ccTagBlocks(c) : null
        var own = bl ? ccTagMask(c, bl) : c, n = own.length
        for (var k = 0; k < rules.length; k++) {
            var r = rules[k], ws = r.ws || []
            if (r.gn) {
                if (!gs) gs = ccGenreItems(g)
                for (var gi = 0; gi < gs.length; gi++)
                    for (var gj = 0; gj < ws.length; gj++)
                        if (ws[gj].join(" ") === gs[gi].t) f.push({ s: gAt + gs[gi].s, e: gAt + gs[gi].e, k: k })
                continue
            }
            if (r.mt) {
                if (!bl) continue
                if (!items) items = ccMyTagItems(c, bl)
                for (var i = 0; i < items.length; i++)
                    for (var jj = 0; jj < ws.length; jj++)
                        if (ws[jj].join(" ") === items[i].t) f.push({ s: items[i].s, e: items[i].e, k: k })
                continue
            }
            for (var j = 0; j < ws.length; j++) {
                var parts = ws[j], p0 = parts[0]
                for (var s = own.indexOf(p0); s >= 0; s = own.indexOf(p0, s + 1)) {
                    if (s > 0 && !ccIsEdge(own.charAt(s - 1))) continue   // "a#red" isn't a tag
                    var q = s + p0.length, ok = true
                    for (var m = 1; m < parts.length && ok; m++) {
                        var q0 = q
                        while (q < n && /\s/.test(own.charAt(q))) q++
                        if (q === q0 || own.substr(q, parts[m].length) !== parts[m]) ok = false
                        else q += parts[m].length
                    }
                    if (!ok || (q < n && !ccIsEdge(own.charAt(q)))) continue
                    f.push({ s: s, e: q, k: k })
                }
            }
        }
        var ks = ccFoundKs(f, rules.length, all === true)
        if (all === true) return ks
        return ks.length > 0 ? String(rules[ks[0]].h) : ""
    }
    // Whether any look on the deck has a genre group; only then the matching text carries the genre.
    readonly property bool ccGenreOn: {
        if (ccMainLook.sys.indexOf("genre") >= 0) return true
        for (var d in ccLookMap) if (ccLookMap[d].sys.indexOf("genre") >= 0) return true
        return false
    }
    // The text a track's groups are matched with: its comment and, behind \u0002, its genre.
    function ccWithGenre(comment, genre) {
        return ccGenreOn && genre !== undefined && genre !== null && String(genre).trim() !== "" ? comment + "\u0002" + genre : comment
    }
    // The genres in a genre field, [{s, e, t}]: between "," ";" and "|" (not inside brackets), and the whole of it.
    function ccGenreItems(g) {
        var out = [], at = 0, deep = 0
        function gap(x) { return /\s/.test(g.charAt(x)) }
        function add(a, b) {
            while (a < b && gap(a)) a++
            while (b > a && gap(b - 1)) b--
            if (a < b && !out.some(function(o) { return o.s === a && o.e === b })) out.push({ s: a, e: b, t: g.slice(a, b).split(/\s+/).join(" ") })
        }
        for (var i = 0; i < g.length; i++) {
            var c = g.charAt(i)
            if (c === "(" || c === "[") deep++
            else if (c === ")" || c === "]") deep = Math.max(0, deep - 1)
            else if (deep === 0 && (c === "," || c === ";" || c === "|")) { add(at, i); at = i + 1 }
        }
        add(at, g.length)
        add(0, g.length)
        return out
    }
    // Whether a track has a tag of its own, given its groups' colours: only that beats its rekordbox colour ("Both"),
    // a genre doesn't.
    function ccOwnTag(hexes, path) {
        var y = ccLookFor(path).sys
        return hexes.some(function(h, k) { return h !== "" && y[k] !== "genre" })
    }
    // The rekordbox My Tags blocks of a comment, [[start, end]] (one that is never closed is ordinary text); null: none.
    function ccTagBlocks(c) {
        var out = [], i = c.indexOf("/*")
        while (i >= 0) {
            var e = c.indexOf("*/", i + 2)
            if (e < 0) break
            out.push([i, e + 2])
            i = c.indexOf("/*", e + 2)
        }
        return out.length ? out : null
    }
    // The comment without its blocks, every character still at its place.
    function ccTagMask(c, bl) {
        var out = "", at = 0
        for (var i = 0; i < bl.length; i++) {
            out += c.slice(at, bl[i][0])
            for (var j = bl[i][0]; j < bl[i][1]; j++) out += "\u0001"
            at = bl[i][1]
        }
        return out + c.slice(at)
    }
    // The My Tags in the blocks, [{s, e, t}]: split at each "/" with a space, or the block's edge, on both sides.
    function ccMyTagItems(c, bl) {
        var out = []
        function gap(x) { return /\s/.test(c.charAt(x)) }
        function add(a, b) {
            while (a < b && gap(a)) a++
            while (b > a && gap(b - 1)) b--
            if (a < b) out.push({ s: a, e: b, t: c.slice(a, b).split(/\s+/).join(" ") })
        }
        for (var i = 0; i < bl.length; i++) {
            var lo = bl[i][0] + 2, hi = bl[i][1] - 2, at = lo
            for (var j = lo; j < hi; j++)
                if (c.charAt(j) === "/" && (j === lo || gap(j - 1)) && (j === hi - 1 || gap(j + 1))) { add(at, j); at = j + 1 }
            add(at, hi)
        }
        return out
    }
    // The rules found (finds that aren't inside a longer find of another rule), in rule order: the first only,
    // or (all, 0.21.0 icon groups) every one.
    function ccFoundKs(f, n, all) {
        var out = []
        for (var kk = 0; kk < n; kk++) {
            for (var a = 0; a < f.length; a++) {
                var x = f[a]
                if (x.k !== kk) continue
                var covered = false
                for (var b = 0; b < f.length && !covered; b++) {
                    var y = f[b]
                    if (y.k !== kk && y.s <= x.s && x.e <= y.e && (y.s !== x.s || y.e !== x.e)) covered = true
                }
                if (!covered) { out.push(kk); if (!all) return out; break }
            }
        }
        return out
    }
    // 0.21.0: every rule of a group found in a lower-case comment (rule indexes, rule order).
    function ccMatchAll(c, rules) { return c && rules && rules.length > 0 ? ccMatchHex(c, rules, true) : [] }
    // 0.21.7: each group's found rules for a lower-case comment, [[rule indexes] per group], remembered per rules key
    // (rules rev | look) and comment: rows scrolled back in, and the colour, icons and icon tint of one row, don't
    // match the comment again. Cleared in place (no property change, so no row re-evaluates for it).
    property var ccMatchMemo: ({})
    function ccMatchesOf(key, r, n, c) {
        var m = ccMatchMemo, e = m[key]
        if (e === undefined) {
            if ((m.__n || 0) > 3000) { for (var d in m) delete m[d] }
            e = {}; m[key] = e
        }
        var ck = n + "#" + c, v = e[ck]   // n: a row may ask before it knows its number of groups
        if (v !== undefined) return v
        v = []
        for (var k = 0; k < n; k++) v.push(r[k] ? ccMatchAll(c, r[k]) : [])
        e[ck] = v
        m.__n = (m.__n || 0) + 1
        if (m.__n > 3000) { for (var d2 in m) delete m[d2] }
        return v
    }
    onCcRulesRevChanged: { var m = ccMatchMemo; for (var d in m) delete m[d] }
    // Each group's colours for its found tags (ms, ccMatchesOf), [[hex, ...] per group]: rule order, each colour once, at
    // most ccMaxIcons. 0.21.15: icon groups; 0.44.0: every group. They share the group's part of the
    // line / tint. top: only the highest tag in the group's list. tint: the row tint's colours, where an icon group has
    // its rules' own tint colours (0.21.5).
    function ccColsOfMatches(ms, r, n, top, tint, iconMask) {
        var out = []
        for (var k = 0; k < n; k++) {
            var ks = ms[k] || [], rk = r ? r[k] : null, l = [], own = tint && ((iconMask >> k) & 1) === 1
            for (var i = 0; rk && i < ks.length && l.length < (top ? 1 : ccMaxIcons); i++) {
                var c = String((own ? rk[ks[i]].t : rk[ks[i]].h) || "")
                if (c !== "" && l.indexOf(c) < 0) l.push(c)
            }
            out.push(l)
        }
        return out
    }
    // cols with the colour that is being changed on Edit (ccEdPrev p), for as long as it moves.
    function ccColsLive(cols, p) {
        if (!cols[p.set] || cols[p.set].indexOf(p.from) < 0) return cols
        var out = cols.slice()
        out[p.set] = out[p.set].map(function(x) { return x === p.from ? p.to : x })
        return out
    }
    // 0.21.16: each icon group's found icons for a comment, [[{ic, h}] per group] (rule order; colour groups []).
    function ccGroupIconsOf(comment, path) {
        var lk = ccLookFor(path), c = ccStr(comment).toLowerCase(), out = []
        for (var k = 0; k < lk.setN; k++) {
            var l = [], r = lk.compiled[k], ks = (lk.iconMask >> k) & 1 ? ccMatchAll(c, r) : []
            for (var i = 0; i < ks.length; i++) l.push({ ic: r[ks[i]].ic, h: r[ks[i]].h })
            out.push(l)
        }
        return out
    }
    // The colours of all a track's tags, per group; line: as the line and the deck stripes show them (only the highest).
    function ccColsOf(comment, path, line) {
        var lk = ccLookFor(path), c = ccStr(comment).toLowerCase(), ms = []
        for (var k = 0; k < lk.setN; k++) ms.push(ccMatchAll(c, lk.compiled[k]))
        return ccColsOfMatches(ms, lk.compiled, lk.setN, line === true && lk.lineTop, false, 0)
    }
    // 0.21.7: icons from found rules (ccMatchesOf): [{ic, h}], group then rule order, at most ccMaxIcons.
    function ccIconsOfMatches(ms, r, iconMask, n, viewMask) {
        var out = []
        if (!iconMask || !r) return out
        for (var k = 0; k < n && out.length < ccMaxIcons; k++) {
            if (!((iconMask >> k) & 1) || !((viewMask >> k) & 1) || !r[k]) continue
            var ks = ms[k] || []
            for (var i = 0; i < ks.length && out.length < ccMaxIcons; i++) if (r[k][ks[i]].ic) out.push({ ic: r[k][ks[i]].ic, h: r[k][ks[i]].h })
        }
        return out
    }
    // Most icons a row shows (0.21.3: raised from 4; the row also drops what doesn't fit in the title column).
    readonly property int ccMaxIcons: 8
    // "+" and "/" are part of a word: "red+blue" and "red/blue" don't hold "red" or "blue".
    // 0.21.7: a character code test (was a regular expression per character: the matcher's hottest line); same set.
    function ccIsEdge(ch) {
        var x = ch.charCodeAt(0)
        return !((x >= 97 && x <= 122) || (x >= 48 && x <= 57) || (x >= 0xc0 && x <= 0x24f) || x === 43 || x === 47)
    }

    DividerBar {
        id: divider
    }

    // "N waiting": edits in EngineX's queue, written into the library at the stick's next replug.
    Rectangle {
        id: ccWaitBadge
        objectName: "ccWaitBadge"
        anchors.verticalCenter: parent.verticalCenter
        visible: root.ccL.ccPendOn && root.ccL.ccWaiting > 0
        width: ccWaitText.implicitWidth + 30; height: 26; radius: 13
        color: "#33ffb020"
        border.width: 1; border.color: "#ffb020"
        Rectangle { x: 8; anchors.verticalCenter: parent.verticalCenter; width: 9; height: 9; radius: 4.5; color: "#ffb020" }
        Text {
            id: ccWaitText
            x: 22; anchors.verticalCenter: parent.verticalCenter
            text: root.ccL.ccWaiting + " waiting"
            font.pixelSize: 15
            color: "#ffd98a"
        }
        MouseArea { objectName: "ccWaitTap"; anchors.fill: parent; anchors.topMargin: -10; anchors.bottomMargin: -10; anchors.leftMargin: -4; anchors.rightMargin: -4; onClicked: root.ccL.ccWaitOpen() }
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
    }

    // ---------------------------------------------------------------- Track Tags
    property int ccRows: 0       // track rows seen on screen
    property int ccColoured: 0   // of those, rows coloured
    property var ccOnScreen: []  // file paths of the rows on screen at the last pass

    // Rekordbox colours: rows ask (ccWantRb) for paths not known yet; asks are batched and sent one
    // request at a time. The answer (also "none") is kept, so each path is asked about once.
    property var ccRbAsked: ({})  // path -> 1 while queued or asked
    property var ccRbQueue: []
    property int ccRbGen: 0       // bumped when the settings change, so older answers are dropped
    function ccWantRb(p) {
        if (!p || ccRb[p] !== undefined || ccRbAsked[p]) return   // also when off: rekordbox sticks are read-only
        ccRbAsked[p] = 1
        ccRbQueue.push(p)
        if (!ccRbTimer.running) ccRbTimer.start()
    }
    Timer {
        id: ccRbTimer
        interval: 150
        onTriggered: {
            if (root.ccRbQueue.length === 0) return
            if (root.ccRbBusy) { start(); return }
            if (root.ccFails >= 2) return     // helper away: the next config answer restarts this
            var q = root.ccRbQueue
            root.ccRbQueue = q.slice(200)
            root.ccFetchRb(q.slice(0, 200))
            if (root.ccRbQueue.length > 0) start()
        }
    }
    function ccFetchRb(paths) {
        ccRbBusy = true
        var gen = ccRbGen
        ccRequest("POST", "/rbcolors", JSON.stringify({ paths: paths }), function(txt) {
            root.ccRbBusy = false
            if (gen !== root.ccRbGen) return
            var v = JSON.parse(txt)
            var cols = (v && v.rb) || {}     // path -> "" | "-" | "#rrggbb|name" (see the helper's /rbcolors)
            var m = root.ccRb, next = {}, n = 0, asked = root.ccRbAsked
            if (root.ccRbN + paths.length > 5000) {
                // Start over, but keep the rows on screen.
                var on = root.ccOnScreen
                for (var i = 0; i < on.length; i++) if (m[on[i]] !== undefined && next[on[i]] === undefined) { next[on[i]] = m[on[i]]; n++ }
            } else {
                for (var k in m) next[k] = m[k]   // a new object, so bindings see the change
                n = root.ccRbN
            }
            for (var j = 0; j < paths.length; j++) {
                var p = paths[j]
                if (next[p] === undefined) n++
                next[p] = String(cols[p] || "")
                delete asked[p]
            }
            root.ccRb = next
            root.ccRbN = n
            root.ccRbRev++
            root.ccSchedule()
        }, function() {
            root.ccRbBusy = false
            if (gen !== root.ccRbGen) return
            // Asked again once the helper answers.
            root.ccRbQueue = root.ccRbQueue.concat(paths)
            if (root.ccFails < 2) ccRbTimer.start()
        })
    }

    property var ccPropCache: ({})
    function ccProp(n, name) {
        var key = "/Engine/Deck" + n + "/Track/" + name
        var c = ccPropCache[key], now = Date.now()
        if (c === undefined || (c.p === null && now - c.t > 10000)) {
            var p = null
            try { p = Planck.getProperty(key) } catch (e) {}
            c = { p: p || null, t: now, on: false }      // not there yet: asked again after 10 s
            ccPropCache[key] = c
            if (p) c.on = ccListenProp(p)
        }
        return c.p
    }
    // 0.19.3 (deck view colours at once, no 2 s checks): a deck's track properties tell us when they
    // change (Engine's property objects signal like any QML property), so a newly loaded track is looked
    // up at once. ccDeckCheck: some deck can't be listened to (yet), so the 15 s check runs.
    property bool ccDeckCheck: true
    function ccListenProp(p, kick) {
        var t = null
        try { t = p.translator } catch (e) {}
        var objs = [p, t], on = false
        for (var i = 0; i < objs.length; i++) {
            var o = objs[i]
            if (!o) continue
            var sigs = ["stringChanged", "valueChanged", "stateChanged", "unnormalizedChanged"]
            for (var j = 0; j < sigs.length; j++) {
                try { if (o[sigs[j]] && typeof o[sigs[j]].connect === "function") { o[sigs[j]].connect(root, kick || root.ccDeckKick); on = true } } catch (e) {}
            }
        }
        return on
    }
    property bool ccDeckAgain: false
    function ccDeckKick() { if (!ccDying) { ccDeckKickTimer.restart(); ccPlayKick() } }
    Timer { id: ccDeckKickTimer; interval: 150; onTriggered: { if (root.ccDeckBusy) root.ccDeckAgain = true; else root.ccDeckTick() } }
    function ccPropString(n, name) {
        var p = ccProp(n, name)
        try { return p && p.translator ? String(p.translator.string || "") : "" } catch (e) { return "" }
    }
    function ccPropNumber(n, name) {
        var p = ccProp(n, name)
        try { return p && p.translator ? (Number(p.translator.value || p.translator.unnormalized || 0) || 0) : 0 } catch (e) { return 0 }
    }
    function ccPropBool(n, name) {
        var p = ccProp(n, name)
        try {
            if (!p || !p.translator) return false
            var t = p.translator
            return !!(t.state !== undefined ? t.state : t.value)
        } catch (e) { return false }
    }
    function ccDeckInfo() {
        var out = [], check = false
        for (var n = 1; n <= 4; n++) {
            var loaded = ccPropBool(n, "SongLoaded"), sl = ccPropCache["/Engine/Deck" + n + "/Track/SongLoaded"]
            if (!sl || !sl.on) check = true
            if (!loaded) continue
            var id = ccPropNumber(n, "TrackId")
            var uri = ccPropString(n, "TrackUri"), np = ccPropString(n, "TrackNetworkPath")
            if (id <= 0 && uri === "" && np === "") { check = true; continue }   // id 0: the helper finds it by its file
            out.push({ deck: n, trackId: id, uri: uri, path: np,
                       title: ccPropString(n, "SongName"), artist: ccPropString(n, "ArtistName") })
        }
        if (ccDeckCheck !== check) ccDeckCheck = check
        return out
    }
    property var ccHosts: []     // list content items that hold track rows
    property var ccHostConns: [] // [{h, c, v}] their connected handlers
    property var ccStack: []     // pending [item, depth] of the running search
    property var ccFound: []     // hosts found by the running full scan

    // One overlay per track row. It follows its row (also a recycled one: its bindings track the
    // row's modelData and absolutePath) and takes the settings from this file as plain values.
    // A row that is a Row/Layout gets its overlay beside it (in the list), bound to its geometry.
    Component {
        id: ccOverlay
        Item {
            id: ov
            objectName: "ccOverlay"
            readonly property Item ownRoot: root   // 0.19.11: the clock copy that made it (diagnostics)
            property Item row: null           // guarded: null once the row is destroyed
            property bool sib: false          // beside the row (layout rows) rather than in it
            property real tint: 0.16
            property int stripe: 6
            property var rules: []
            property int rulesRev: -1
            property string rulesKey: ""      // rules rev and look (0.16.0: the look of the row's drive)
            property var overrides: ({})
            property int overridesRev: -1
            property var rb: ({})
            property int rbRev: -1
            property bool rbOn: true
            property bool rbTintOn: true      // 0.26.0: a group is in the row tint (icon groups count too)
            property bool pendOn: true
            property int setN: 1              // colour sets (0.14.0)
            property int viewMask: root.ccAllMask   // sets shown: a bit per set
            property int tintMask: root.ccAllMask   // 0.20.0: sets in the row tint (shown ones only)
            property int lineMask: root.ccAllMask   // 0.20.0: sets in the row line (shown ones only)
            property var opac: [1, 1, 1, 1, 1, 1]   // each set's part of the line
            property var wts: [1, 1, 1, 1, 1, 1]    // each set's share of a split row tint (0.14.4)
            property bool tintSplit: false
            property var lineW: [1, 1, 1, 1, 1, 1]  // each set's share of the line, top to bottom (0.19.1)
            property bool tintDiag: false     // split tint parts meet on slanted edges (0.19.1)
            property bool tintBack: false     // ... leaning the other way (0.19.3)
            // 0.19.8: parts in their own order (set numbers by place); shares (lineW, wts) are by place.
            property var lineOrd: [0, 1, 2, 3, 4, 5]
            property var tintOrd: [0, 1, 2, 3, 4, 5]
            property real blankS: 0             // 0.19.9: blank blocks at the tint's ends (fractions of the width)
            property real blankE: 0
            property bool blankSS: false        // ... and whether their edges are slanted
            property bool blankES: false
            function placeOf(ord, k) { for (var p = 0; p < setN; p++) if (ord[p] === k) return p; return k }
            // 0.21.7: groups out of the line (hidden, or Line off) give their room away, as in the tint and the Row line bar.
            function lineAt(k) {              // where set k's part of the line starts / ends, as a fraction of the height
                var sum = 0, before = 0, pk = placeOf(lineOrd, k)
                for (var p = 0; p < setN; p++) { if (!((lineMask >> lineOrd[p]) & 1)) continue; if (p < pk) before += lineW[p]; sum += lineW[p] }
                return sum > 0 ? before / sum : 0
            }
            function lineEnd(k) {
                var sum = 0, upto = 0, pk = placeOf(lineOrd, k)
                for (var p = 0; p < setN; p++) { if (!((lineMask >> lineOrd[p]) & 1)) continue; if (p <= pk) upto += lineW[p]; sum += lineW[p] }
                return sum > 0 ? upto / sum : 0
            }
            // Where set k's part of a split tint starts / ends, as a fraction of the row width (hidden sets give their room away).
            function tintFrom(k) {
                var sum = 0, before = 0, pk = placeOf(tintOrd, k)
                for (var p = 0; p < setN; p++) if ((tintMask >> tintOrd[p]) & 1) { if (p < pk) before += wts[p]; sum += wts[p] }
                return blankS + (1 - blankS - blankE) * (sum > 0 ? before / sum : 0)
            }
            function tintTo(k) {
                var sum = 0, upto = 0, pk = placeOf(tintOrd, k)
                for (var p = 0; p < setN; p++) if ((tintMask >> tintOrd[p]) & 1) { if (p <= pk) upto += wts[p]; sum += wts[p] }
                return blankS + (1 - blankS - blankE) * (sum > 0 ? upto / sum : 0)
            }
            property int tintSet: 0           // the set that tints the row, -1 none
            readonly property var rowData: row ? row.modelData : null
            readonly property string path_: {
                if (!row) return ""
                var a = row.absolutePath
                return a === undefined || a === null ? "" : String(a)
            }
            readonly property string comment_: {
                var d = rowData
                if (!d) return ""
                var c = d.comment
                try {
                    var bf = overrides ? overrides.byFile : null
                    var p = path_
                    if (bf && p !== "") { var o = bf[p.toLowerCase()]; if (o !== undefined && o !== null) c = o }   // 0.19.18: lower-case keys only
                } catch (e) {}
                return root.ccWithGenre((c === undefined || c === null) ? "" : String(c), d.genre).toLowerCase()
            }
            // Each colour set's colour for this comment ("" none).
            // 0.21.7: each group's found rules (indexes, rule order), worked out once per comment and rules (the clock
            // remembers them: a row scrolled back in doesn't match again); colours, icons and icon tints all read this.
            // rulePack {r, key} is set in one go, so the rules and their key never disagree.
            property var rulePack: null
            readonly property var matches: {
                var c = comment_, pk = rulePack, n = setN
                return c === "" || !pk || !pk.r ? [] : root.ccMatchesOf(pk.key, pk.r, n, c)
            }
            readonly property var ruleHexes: {
                var ms = matches, pk = rulePack, n = setN, out = []
                for (var k = 0; k < n; k++) {
                    var ks = ms[k], rk = pk && pk.r ? pk.r[k] : null
                    out.push(ks && ks.length > 0 && rk ? String(rk[ks[0]].h) : "")
                }
                return out
            }
            // The helper's answer for this row's file (its /rbcolors); undefined: not asked yet.
            readonly property var rbVal: {
                var n = rbRev, p = path_
                return rbOn && p !== "" && rb && root.ccRbMaybe(p) ? rb[p] : ""
            }
            // 0.26.0: a tag of any group, also one that isn't shown now: hiding a group doesn't turn its tracks into
            // rekordbox colours.
            readonly property bool tagged: {
                var ms = matches, r = rulePack ? rulePack.r : null
                for (var k = 0; k < ms.length; k++) if (ms[k] && ms[k].length > 0 && !(r && r[k] && r[k][ms[k][0]].gn)) return true   // 0.29.0: a genre isn't a tag
                return false
            }
            readonly property bool rbWait: rbVal === undefined && !(tagged && root.ccRbTagsFirst(path_))
            // The row shows its rekordbox colour ("-": it has none) and not its tags.
            readonly property bool rbOnly: {
                var v = rbVal
                if (typeof v !== "string" || v === "") return false
                var c = v.charAt(0)
                return c === "#" || c === "-" || (v.length > 1 && !tagged)
            }
            readonly property string rbHex: rbOnly ? root.ccRbHexOf(rbVal) : ""
            // Until the helper has answered, nothing.
            readonly property var hexesRaw: rbWait || rbOnly ? [] : ruleHexes
            // 0.18.0: while a colour slider moves in the Edit tab, rows of that colour show the new one.
            property string lookKey: ""
            readonly property var hexes: {
                var h = hexesRaw, p = root.ccEdPrev
                if (!p || p.tint || p.key !== lookKey || h[p.set] !== p.from) return h
                var o = h.slice(); o[p.set] = p.to
                return o
            }
            function hexOf(k) { var h = hexes[k]; return h === undefined ? "" : h }
            // Each group's colours in the line: all its found tags' (0.44.0), or only the highest one's (lineTop).
            property bool lineTop: false
            property bool tintTop: false
            readonly property var lineHexes: {
                if (rbWait || rbOnly) return []
                var out = root.ccColsOfMatches(matches, rulePack ? rulePack.r : null, setN, lineTop, false, iconMask), p = root.ccEdPrev
                return p && !p.tint && p.key === lookKey ? root.ccColsLive(out, p) : out
            }
            function lineOf(k) { var l = lineHexes[k]; return l ? l : [] }
            // Each group's colours in the tint, likewise (tintTop).
            readonly property var tintHexes: {
                if (rbWait || rbOnly) return []
                var out = root.ccColsOfMatches(matches, rulePack ? rulePack.r : null, setN, tintTop, true, iconMask), p = root.ccEdPrev
                return p && p.key === lookKey && (p.tint === true) === (((iconMask >> p.set) & 1) === 1) ? root.ccColsLive(out, p) : out
            }
            function tintsOf(k) { var l = tintHexes[k]; return l ? l : [] }
            function tintHexOf(k) { var l = tintsOf(k); return l.length > 0 ? l[0] : "" }
            readonly property string hex: rbOnly ? rbHex : hexOf(0)
            // 0.26.0: a rekordbox colour is one colour for the whole row and the whole line, not group 1's part.
            // It follows the groups' switches only when all of them are off: no tint, no line.
            readonly property int allMask: (1 << setN) - 1
            readonly property bool rbTint: rbHex !== "" && rbTintOn && (tintSplit || tintSet >= 0)
            readonly property bool rbLine: rbHex !== "" && (lineMask & allMask) !== 0
            function shownAt(k) { return k < setN && ((viewMask >> k) & 1) === 1 && hexOf(k) !== "" }
            function inTint(k) { return k < setN && ((viewMask >> k) & 1) === 1 && tintHexOf(k) !== "" && ((tintMask >> k) & 1) === 1 }   // 0.20.0: in the tint / in the line
            function inLine(k) { return shownAt(k) && ((lineMask >> k) & 1) === 1 }
            // Sets in the line: one alone fills the whole line; more split it, each in its own part.
            readonly property int shownSets: { var n = 0; for (var k = 0; k < setN; k++) if ((lineMask >> k) & 1) n++; return n }
            readonly property bool anyHex: { if (rbTint || rbLine) return true; for (var k = 0; k < setN; k++) if (inTint(k) || inLine(k)) return true; return false }
            // 0.21.0: icon groups' icons at the end of the title column, [{ic, h}] (at most 4). Rekordbox
            // tracks show none (their comments' rules don't apply).
            // 0.21.7: from the found rules; no longer from the look object itself, which is a new copy on every step of
            // a Look drag (every row's icons were matched and made again on each step).
            property int iconMask: 0
            readonly property var icons: {
                var m = iconMask, ms = matches, pk = rulePack
                if (!m || !pk || rbWait || rbOnly) return []
                return root.ccIconsOfMatches(ms, pk.r, m, setN, viewMask)
            }
            property var titleBox: null      // the title column's box in the row (where the icons end)
            function placeIcons() {
                var b = null
                try { b = row ? root.ccRowFind(row) : null } catch (e) { b = null }
                if (JSON.stringify(b) !== JSON.stringify(titleBox)) titleBox = b
            }
            onIconsChanged: if (icons.length > 0 && !titleBox) Qt.callLater(placeIcons)
            // 0.24.0: saved to come after a song that plays: [{deck, both, icon, color}]. Shown whatever is switched off.
            property var mark: null
            onMarkChanged: if (mark && !titleBox) Qt.callLater(placeIcons)
            readonly property string tintHex: tintSet >= 0 && inTint(tintSet) ? tintHexOf(tintSet) : ""
            // The row's edit waits in EngineX's queue (or was just saved and EngineX queued it).
            readonly property bool pending: {
                var n = overridesRev, p = path_
                if (!pendOn || p === "") return false
                try {
                    var w = overrides ? overrides.waiting : null
                    return !!w && w[p.toLowerCase()] === true
                } catch (e) { return false }
            }
            // Take the current settings from the clock.
            function sync() {
                try {
                    var st = root.ccOvState(path_)   // 0.21.8: the same values the overlay was made with
                    if (rulesKey !== st.rulesKey) { rules = st.rules; rulesKey = st.rulesKey; rulesRev = st.rulesRev; rulePack = st.rulePack }
                    if (lookKey !== st.lookKey) lookKey = st.lookKey
                    if (overridesRev !== st.overridesRev) { overrides = st.overrides; overridesRev = st.overridesRev }
                    if (rbRev !== st.rbRev) { rb = st.rb; rbRev = st.rbRev }
                    if (tint !== st.tint) tint = st.tint
                    if (stripe !== st.stripe) stripe = st.stripe
                    if (rbOn !== st.rbOn) rbOn = st.rbOn
                    if (rbTintOn !== st.rbTintOn) rbTintOn = st.rbTintOn
                    if (pendOn !== st.pendOn) pendOn = st.pendOn
                    if (setN !== st.setN) setN = st.setN
                    if (viewMask !== st.viewMask) viewMask = st.viewMask
                    if (iconMask !== st.iconMask) iconMask = st.iconMask
                    if (tintMask !== st.tintMask) tintMask = st.tintMask
                    if (lineMask !== st.lineMask) lineMask = st.lineMask
                    if (tintSet !== st.tintSet) tintSet = st.tintSet
                    if (JSON.stringify(opac) !== JSON.stringify(st.opac)) opac = st.opac
                    if (JSON.stringify(wts) !== JSON.stringify(st.wts)) wts = st.wts
                    if (tintSplit !== st.tintSplit) tintSplit = st.tintSplit
                    if (JSON.stringify(lineW) !== JSON.stringify(st.lineW)) lineW = st.lineW
                    if (tintDiag !== st.tintDiag) tintDiag = st.tintDiag
                    if (tintBack !== st.tintBack) tintBack = st.tintBack
                    if (tintTop !== st.tintTop) tintTop = st.tintTop
                    if (lineTop !== st.lineTop) lineTop = st.lineTop
                    if (JSON.stringify(tintOrd) !== JSON.stringify(st.tintOrd)) tintOrd = st.tintOrd
                    if (JSON.stringify(lineOrd) !== JSON.stringify(st.lineOrd)) lineOrd = st.lineOrd
                    if (blankS !== st.blankS) blankS = st.blankS
                    if (blankE !== st.blankE) blankE = st.blankE
                    if (blankSS !== st.blankSS) blankSS = st.blankSS
                    if (blankES !== st.blankES) blankES = st.blankES
                    if (JSON.stringify(mark) !== JSON.stringify(st.mark)) mark = st.mark
                } catch (e) {}
            }
            function follow() {
                if (width > 0 && (tintW <= 0 || !narrowKnown)) { tintW = width; checkNarrow() }   // 0.19.14: a row already laid out when we arrive
                sync()
                placeTint()
                if (icons.length > 0 || mark) placeIcons()
                if (path_ !== "" && rbOn && root.ccRbMaybe(path_) && (!rb || rb[path_] === undefined)) { try { root.ccWantRb(path_) } catch (e) {} }
            }
            // 0.21.8: the change handlers below wait until the overlay is made (they ran follow / sync again for every new row).
            property bool ready: false
            // 0.28.0: the parts only some rows have (see ccRowIconsC): order on the row by z.
            property Item icBox: null
            property Item markBox: null
            property Item rbStripe: null
            property Item dot: null
            function parts() {
                if (mark && !markBox) markBox = ccRowMarkC.createObject(ov, { ov: ov })
                if (icons.length > 0 && !icBox) icBox = ccRowIconsC.createObject(ov, { ov: ov })
                if (rbLine && !rbStripe) rbStripe = ccRowRbC.createObject(ov, { ov: ov })
                if (pending && !dot) dot = ccRowDotC.createObject(ov, { ov: ov })
            }
            readonly property int wants: (mark ? 1 : 0) + (icons.length > 0 ? 2 : 0) + (rbLine ? 8 : 0) + (pending ? 16 : 0)
            onWantsChanged: if (ready && wants) parts()
            onPath_Changed: { if (!ready) return; Qt.callLater(follow) }   // not inside the binding that read path_
            onRowChanged: if (!row) destroy()
            Component.onCompleted: { follow(); if (wants) parts(); ready = true }
            // 0.19.3: settings changed: re-read them now; a row that comes (back) into view: re-read too.
            readonly property string syncKey: root.ccSyncKey
            onSyncKeyChanged: if (ready) sync()
            readonly property bool rowShown: !!row && row.visible
            onRowShownChanged: if (ready && rowShown) sync()
            // 0.19.18: the row's selection changed: an open Track Info Colour bar looks again (it no longer polls).
            readonly property bool cur: !!row && row.isCurrentRow === true
            onCurChanged: root.ccSelChanged()
            x: sib && row ? row.x : 0
            y: sib && row ? row.y : 0
            width: row ? row.width : 0
            height: row ? row.height : 0
            z: 1000
            enabled: false
            visible: (anyHex || pending || icons.length > 0 || mark !== null) && !!row && row.visible
            // The tint (0.14.5; all of it since 0.21.14) sits under the row's cover, texts, waveform, stars, BPM …: in the
            // row's first painted full-size background, or at the bottom of a row that paints nothing. Only when no such
            // place is found (tintWhere "over") the overlay draws it over the row.
            property Item tintLayer: null
            property string tintWhere: ""
            // The tint's colour parts, left to right: [{x0, x1, c}]; slanted (0.19.1): x0..x1 is the room the part
            // may take, and its own edges are slants centred on e0 and e1 ("/", leaning right at the top).
            readonly property int slant: Math.round(height * 0.4)
            readonly property var tintSegs: {
                var out = [], W = tintW, RW = tintW   // 0.19.12: the width it settled at, not every step of a slide
                if (tint <= 0) return out
                if (rbOnly && !rbTint) return out
                if (!tintSplit) {
                    var one = rbOnly ? [rbHex] : tintHex !== "" ? tintsOf(tintSet) : []
                    for (var t = 0; t < one.length; t++) out.push({ x0: Math.round(W * t / one.length), x1: Math.round(W * (t + 1) / one.length), c: one[t] })
                    return out
                }
                // 0.19.2: every set switched on keeps its place (its part stays empty when the track has no tag
                // in it), and the slanted edges sit between those places, so rows missing a tag in one set line
                // up with the rest. 0.19.1 took the edges from the sets the track had a colour in only.
                var vis = []
                for (var q = 0; q < setN && !rbOnly; q++) if ((tintMask >> tintOrd[q]) & 1) vis.push(tintOrd[q])   // 0.19.8: in the tint's order
                if (rbOnly) vis.push(-1)   // 0.26.0: one part over all of them, between the blank blocks
                var diag = tintDiag && vis.length > 1, h = slant / 2
                // 0.19.9: each part's two edges are slanted or straight on their own: between two sets as Slant
                // says; at a blank block as that block's switch says; at the row's ends straight (past the edge).
                // A straight edge on a slanted part: its slant moved a whole slant outside, cut off by the clip.
                for (var i = 0; i < vis.length; i++) {
                    if (!rbOnly && !inTint(vis[i])) continue
                    var a = Math.round(RW * (rbOnly ? blankS : tintFrom(vis[i]))), b = Math.round(RW * (rbOnly ? 1 - blankE : tintTo(vis[i])))
                    var cs = rbOnly ? [rbHex] : tintsOf(vis[i])
                    if (b <= a || a >= W) continue
                    var sa = i === 0 ? (blankS > 0 && blankSS) : diag
                    var sb = i === vis.length - 1 ? (blankE > 0 && blankES) : diag
                    if (i === 0 && blankS <= 0 && diag) a = 0
                    if (i === vis.length - 1 && blankE <= 0 && diag) b = RW
                    if (b > W + slant) { b = W + slant; sb = false }   // cut off by the row's end: straight there
                    // 0.44.0: the group's tags share its part, with the same edges between them as between groups
                    for (var j = 0; j < cs.length; j++) {
                        var ja = Math.round(a + (b - a) * j / cs.length), jb = Math.round(a + (b - a) * (j + 1) / cs.length)
                        var ta = j === 0 ? sa : tintDiag, tb = j === cs.length - 1 ? sb : tintDiag
                        if (!ta && !tb) { out.push({ x0: ja, x1: Math.min(W, jb), c: cs[j] }); continue }
                        out.push({ x0: Math.max(0, ta ? Math.round(ja - h) : ja), x1: Math.min(W, tb ? Math.round(jb + h) : jb), c: cs[j], d: true,
                                   e0: ta ? ja : ja - slant, e1: tb ? jb : jb + slant })
                    }
                }
                return out
            }
            readonly property bool tintOver: tintWhere === "over" || tintWhere === ""
            readonly property var tintRects: tintSegs.map(function(g) { return { x: g.x0, y: 0, w: g.x1 - g.x0, h: height, c: g.c, d: g.d === true, e0: g.e0, e1: g.e1 } })
            readonly property var underRects: tintOver ? [] : tintRects
            readonly property var overRects: tintOver ? tintRects : []
            function placeTint() {
                if (!row) return
                // 0.21.8: a row with no tint gets no tint layer and no look for its title (made when a tint comes)
                if (tintSegs.length === 0 && !tintLayer) return
                var host = null, z = 0, where = "over"
                var keep = null   // 0.21.13: the host already holding the layer stays (it was picked before anything showed)
                try { if (tintLayer && tintLayer.parent && (tintLayer.parent === row || root.ccIsInside(tintLayer.parent, row))) keep = tintLayer.parent } catch (e) { keep = null }
                if (keep) { host = keep; z = tintLayer.z; where = tintWhere !== "" ? tintWhere : "behind:kept" }
                else if (!sib) {
                    var bg = null
                    try {
                        var ch = row.children
                        for (var i = 0; i < ch.length && !bg; i++) {
                            var c = ch[i]
                            if (!c || c === ov || c === tintLayer || c.objectName === "ccOverlay" || c.objectName === "ccTintLayer") continue
                            if (c.visible && c.opacity > 0 && c.x <= 1 && c.y <= 1 && c.width >= row.width - 2 && c.height >= row.height - 2 && root.ccPaints(c)) bg = c
                        }
                    } catch (e) {}
                    var box = null
                    if (!bg) {
                        // A row that paints itself (Engine's rows do) and keeps its parts in one full-size
                        // container: the tint goes at the bottom of that container, over the row's colour.
                        try {
                            var ch2 = row.children
                            for (var i2 = 0; i2 < ch2.length && !box; i2++) {
                                var c2 = ch2[i2]
                                if (!c2 || c2 === ov || c2.objectName === "ccOverlay" || c2.objectName === "ccTintLayer") continue
                                if (c2.visible && c2.opacity > 0 && Math.abs(c2.x) <= 1 && Math.abs(c2.y) <= 1 && c2.width >= row.width - 2 && c2.height >= row.height - 2 && !root.ccPaints(c2) && c2.children && c2.children.length > 2) box = c2
                            }
                        } catch (e) {}
                    }
                    if (bg) { host = bg; where = "behind:" + String(bg).split("(")[0] }
                    else if (box) { host = box; z = -1; where = "behind:in " + String(box).split("(")[0] }
                    else if (!root.ccPaints(row)) { host = row; z = -1; where = "behind:row" }
                }
                tintWhere = where
                if (!host) { try { if (tintLayer) tintLayer.destroy() } catch (e) {} tintLayer = null; return }
                var off = { x: 0, y: 0 }
                try { off = row.mapToItem(host, 0, 0) } catch (e) {}
                if (tintLayer && tintLayer.parent === host) { tintLayer.z = z; tintLayer.x = off.x; tintLayer.y = off.y; return }
                try { if (tintLayer) tintLayer.destroy() } catch (e) {}
                tintLayer = null
                try { tintLayer = ccTintLayerC.createObject(host, { ov: ov, z: z, x: off.x, y: off.y }) } catch (e) { tintLayer = null }
            }
            Component.onDestruction: {
                try { if (tintLayer && tintLayer.parent !== ov) tintLayer.destroy() } catch (e) {}
            }
            onTintSegsChanged: if (ready && !tintLayer && tintSegs.length > 0) Qt.callLater(placeTint)
            // 0.19.12 (opening / closing the playlist menu must not be slowed down by the mod): while the row's
            // width changes (the list slides narrower / wider) the tint does nothing at all: it is hidden, and is
            // worked out once, 50 ms after the width stops changing (0.19.13).
            property real tintW: 0
            property bool sliding: false
            // with the playlist menu open (the list clearly narrower than the screen) there's no tint at all.
            // Measured on screen (scene) so Engine's UI scaling (75-110 %) and the rotated deck screen don't matter;
            // checked only when the width settles, never while it slides.
            property bool narrow: false
            property bool narrowKnown: false   // 0.19.14 (a frame of tint before the check hid it): no tint until checked
            function checkNarrow() {
                var n = false
                try {
                    var top = root.ccTop(), a = ov.mapToItem(null, 0, 0), b = ov.mapToItem(null, width, 0)
                    var w = Math.sqrt((b.x - a.x) * (b.x - a.x) + (b.y - a.y) * (b.y - a.y)), full = Math.max(top.width, top.height)
                    n = full > 0 && w > 0 && w < full * root.ccNarrowAt
                } catch (e) {}
                if (narrow !== n) narrow = n
                narrowKnown = true
            }
            onWidthChanged: {
                if (!ready) return   // 0.21.8: follow() takes the first width
                if (tintW <= 0) { tintW = width; checkNarrow(); return }
                if (!sliding) sliding = true
                settleTimer.restart()
            }
            Timer { id: settleTimer; interval: 50; onTriggered: { ov.tintW = ov.width; ov.checkNarrow(); ov.sliding = false; if (ov.tintLayer && !ov.narrow) ov.placeTint(); if (ov.icons.length > 0 || ov.mark) ov.placeIcons() } }
            // The tint over the row: all of it, or (behind on) only over the title and artist.
            Repeater {
                model: ov.overRects.length
                delegate: CcTintPiece {
                    objectName: "ccTintOver"
                    visible: ov.narrowKnown && !ov.sliding && !ov.narrow
                    pc: ov.overRects[index] || null
                    po: ov
                }
            }
            // The line down the left edge: one part per colour set (top, middle, bottom), in a fixed place.
            Repeater {
                model: ov.setN   // 0.21.16: was 6 for every row
                delegate: Item {
                    id: stp
                    readonly property int k: index
                    // 0.21.15, 0.44.0: a group's part split top to bottom between its tags' colours
                    readonly property var cols: visible && ov ? ov.lineOf(k) : []   // no ov: the row is just going
                    objectName: "ccStripe" + k
                    x: 0; z: 3
                    y: ov.shownSets <= 1 ? 0 : Math.round(ov.height * ov.lineAt(k))
                    width: ov.stripe
                    height: ov.shownSets <= 1 ? ov.height : Math.round(ov.height * ov.lineEnd(k)) - y
                    visible: ov.stripe > 0 && ov.inLine(k)
                    opacity: ov.setN > 1 ? ov.opac[k] : 1
                    Repeater {
                        model: stp.cols.length
                        delegate: Rectangle {
                            objectName: "ccStripe" + stp.k + "_" + index
                            x: 0; width: stp.width
                            y: Math.round(stp.height * index / stp.cols.length)
                            height: Math.round(stp.height * (index + 1) / stp.cols.length) - y
                            color: stp.cols[index] ? "#" + stp.cols[index] : "transparent"
                        }
                    }
                }
            }
        }
    }

    // 0.28.0: the parts of a row's overlay that most rows don't have, made the first time a row needs one (ov.parts).
    // Their ov is a var on purpose: an Item property turns null, with a warning per binding, while the row goes.
    // 0.21.0: the icons, right-aligned to the title column's right edge, in rule order, on a dark backing so
    // they read over a long title (whose end they cover).
    Component {
        id: ccRowIconsC
        Rectangle {
            id: icBox
            property var ov: null
            objectName: "ccRowIcons"
            z: 50   // 0.21.1: on top of everything the overlay draws (the tint over the title included)
            readonly property real sz: Math.round(ov.height * 0.6)   // 0.21.2: always 60 % of the row's height, no pixel limit
            visible: ov.icons.length > 0 && !!ov.titleBox && !ov.sliding
            width: icRow.width + 8; height: sz + 6; radius: 6
            x: ov.titleBox ? Math.max(ov.titleBox.x, ov.titleBox.x + ov.titleBox.w - width - 4) : 0
            y: Math.round((ov.height - height) / 2)   // 0.21.3: centred on the row (the title column's box may be the title line only)
            color: "#cc0b0f15"
            Row {
                id: icRow
                x: 4; y: Math.round((icBox.height - height) / 2)
                spacing: 3
                Repeater {
                    // 0.21.3: no wider than the title column: what doesn't fit is left out (rule order kept)
                    // 0.21.7: a count, so changed icons update the ones there instead of making them all again
                    model: ov.titleBox ? Math.min(ov.icons.length, Math.max(1, Math.floor((ov.titleBox.w - 12 - (ov.markBox && ov.markBox.visible ? ov.markBox.width + 6 : 0)) / (icBox.sz + 3)))) : 0
                    delegate: CcRowIcon {
                        readonly property var ic: ov.icons[index] || null
                        r: root; icon: ic ? String(ic.ic) : ""; ink: ic ? "#" + ic.h : "#ffffff"
                        width: icBox.sz; height: icBox.sz
                    }
                }
            }
        }
    }
    // 0.24.0: the white mark of a pair, left of the icons: an arrow (two points: it works both ways) and the way to mix.
    // 0.47.0: in front of it the number of the deck whose song it goes with; decks with the same way share one part.
    Component {
        id: ccRowMarkC
        Rectangle {
            id: markBox
            property var ov: null
            objectName: "ccPairMark"
            z: 51
            readonly property var segs: {
                var l = ov.mark || [], out = []
                for (var i = 0; i < l.length; i++) {
                    var m = l[i], hit = null
                    for (var j = 0; j < out.length && !hit; j++) if (out[j].both === !!m.both && out[j].icon === String(m.icon || "") && out[j].color === String(m.color || "#ffffff")) hit = out[j]
                    if (hit) hit.decks.push(m.deck)
                    else out.push({ decks: [m.deck], both: !!m.both, icon: String(m.icon || ""), color: String(m.color || "#ffffff") })
                }
                return out
            }
            readonly property bool way: segs.length > 0 && segs[0].icon !== ""
            readonly property string decks: segs.map(function(s) { return s.decks.join("+") }).join(" ")
            readonly property real sz: Math.round(ov.height * 0.44)
            visible: ov.mark !== null && !!ov.titleBox && !ov.sliding
            height: Math.round(ov.height * 0.58); radius: height / 2
            width: markRow.width + 4 + Math.round(height * 0.4)
            x: !ov.titleBox ? 0 : Math.max(ov.titleBox.x, (ov.icBox && ov.icBox.visible ? ov.icBox.x - 6 : ov.titleBox.x + ov.titleBox.w - 4) - width)
            y: Math.round((ov.height - height) / 2)
            color: "#e60b0f15"; border.width: 2; border.color: "#ffffff"
            Row {
                id: markRow
                x: 4; anchors.verticalCenter: parent.verticalCenter
                spacing: 6
                Repeater {
                    model: markBox.segs
                    delegate: Row {
                        readonly property var seg: modelData
                        spacing: 6
                        Rectangle { visible: index > 0; anchors.verticalCenter: parent.verticalCenter; width: 1; height: markBox.sz; color: "#80ffffff" }
                        Row {
                            anchors.verticalCenter: parent.verticalCenter; spacing: 3
                            Repeater {
                                model: seg.decks
                                delegate: Rectangle {
                                    width: markBox.height - 8; height: width; radius: width / 2; color: "#ffffff"
                                    Text { anchors.centerIn: parent; text: modelData; font.family: root.ccEoFont; font.pixelSize: Math.round(parent.height * 0.75); font.bold: true; color: "#0b0f15" }
                                }
                            }
                        }
                        CcGlyph { anchors.verticalCenter: parent.verticalCenter; width: Math.round(markBox.sz * 0.9); height: width; stroke: Math.max(1.5, width / 9); kind: seg.both ? "both" : "arrow" }
                        CcRowIcon { visible: seg.icon !== ""; anchors.verticalCenter: parent.verticalCenter; width: markBox.sz; height: width; r: root; icon: seg.icon; ink: seg.color }
                    }
                }
            }
        }
    }
    // 0.26.0: a rekordbox colour's line: the row's full height.
    Component {
        id: ccRowRbC
        Rectangle {
            property var ov: null
            objectName: "ccStripeRb"
            z: 2
            visible: ov.stripe > 0 && ov.rbLine
            width: ov.stripe; height: ov.height
            color: visible ? "#" + ov.rbHex : "transparent"
        }
    }
    // Waiting for a replug: a small amber dot in the row's top left corner, beside the stripe.
    Component {
        id: ccRowDotC
        Rectangle {
            property var ov: null
            objectName: "ccPendingDot"
            z: 4
            visible: ov.pending
            x: ov.stripe + 3; y: 3
            width: 11; height: 11; radius: 5.5
            color: "#ffb020"
            border.width: 1.5; border.color: "#000000"
        }
    }

    // ---------------------------------------------------------------- Colours pop-up (0.14.0)
    // Opened from the mod's tile in the Control Center (CcTile.qml; 0.42.0: "do 1 and 2": the button by the clock and
    // colour focus are gone): a centred panel over the screen (a tap outside closes it).
    // 0.28.0: the pop-up, the Track Info bar and everything only they use are files of their own, loaded when needed or
    // a few seconds after the start, in the background: one big file took far longer to load than its parts
    // (docs/TECH-NOTES.md). EngineX puts a mod's extra files here; Engine's own resources only take files that exist
    // in it already, so they can't sit next to this one.
    readonly property string ccPartsDir: "file:///data/enginex/ui/mods-overlay/EngineXMods/track-tags/"
    property var ccParts: ({})
    function ccPart(name, early) {
        var c = ccParts[name]
        if (c && c.status === Component.Loading && !early) c = null   // wanted now: waits for the load that's under way
        if (c && c.status === Component.Error) c = null
        if (!c) {
            c = Qt.createComponent(ccPartsDir + name + ".qml", early ? Component.Asynchronous : Component.PreferSynchronous, root)
            ccParts[name] = c
        }
        if (early || (c && c.status === Component.Ready)) return c
        console.warn("track-tags: " + (c ? c.errorString() : name + " can't be loaded"))
        return null
    }
    Timer { id: ccPartsTimer; interval: 6000; running: !root.ccIdle; onTriggered: { root.ccPart("CcPop", true); root.ccPart("CcChipBar", true) } }
    property Item ccPop: null
    // Where the pop-up goes: the window's top item, so its dark backdrop covers the whole screen
    // (0.14.1: inside the deck's rotated UI item it covered only a square). The panel itself is turned
    // the way the clock is drawn, so it reads upright whatever the screen's rotation.
    property real ccPopTurn: 0
    // On the deck the window's top item is itself turned (-90°) and portrait (800x1280), while the UI
    // lives in its child, scaled to landscape: a pop-up in the top item showed only where the two
    // overlap (a square). So when the top item is turned, the pop-up goes in its child on our chain
    // (the whole UI); else in the top item.
    function ccPopHost() {
        var p = root, below = root
        while (p.parent) { below = p; p = p.parent }
        var turned = false
        try { turned = p.rotation !== 0 } catch (e) {}
        return turned && below !== root ? below : p
    }
    function ccTurnIn(top) {
        try {
            var a = root.mapToItem(top, 0, 0), b = root.mapToItem(top, 100, 0)
            return Math.round(Math.atan2(b.y - a.y, b.x - a.x) * 180 / Math.PI / 90) * 90
        } catch (e) { return 0 }
    }
    function ccColoursOpen() {
        if (ccPop) { ccColoursClose(); return }
        var top = ccPopHost()
        ccPopTurn = ccTurnIn(top)
        try { ccPop = ccPart("CcPop").createObject(top) } catch (e) { ccPop = null }
        if (!ccPop) { ccToast("A part of Track Tags is missing. Install the mod again."); return }
        ccEdUndoTake()
        // 0.18.0: the Edit tab's colours, fresh each time (greys the tab on a read-only stick)
        ccEdLoad(ccEd ? ccEd.target : undefined)
    }
    function ccColoursClose() {
        ccTypeEnd()
        ccEdPickStop()
        ccEdRule = -1; ccEdDraft = null; ccEdPrev = null; ccEdPickOn = false; ccEdDragging = false; ccEdIconPick = false
        ccEdCopying = false; ccConvOpen = false; ccRbDrive = ""; ccLkTint = -1; ccLkStripe = -1; ccLkDragging = false
        ccLkLive = null; ccBarDrag = null
        var p = ccPop
        ccPop = null
        try { if (p) p.pairs.leave() } catch (e2) {}
        try { if (p) p.destroy() } catch (e) {}
    }
    // ---------------------------------------------------------------- The tile in the Control Center (0.42.0)
    // CcTile.qml finds a clock on the screen and calls ccTileTap of the leading one. The Control Center lies over everything of
    // ours and the tile goes with it, so the clock closes it and opens the pop-up once it has slid away. Should Engine make
    // a new clock meanwhile, the helper still knows of the tap for a few seconds.
    property bool ccTileWaits: false
    readonly property var ccTileHexes: {   // the tile's four squares: the first colours in use, else the usual ones
        var out = [], more = ["ff3b30", "ffd60a", "22c55e", "4d94ff"]
        for (var k = 0; k < ccSetN; k++) ccChipModelOf(k).forEach(function(c) { if (out.indexOf(c.hex) < 0) out.push(c.hex) })
        for (var i = 0; i < 4; i++) if (out.length < 4 && out.indexOf(more[i]) < 0) out.push(more[i])
        return out.slice(0, 4)
    }
    function ccCenter() { try { return PlanckGUI.views.controlCenter || null } catch (e) { return null } }
    function ccCenterOpen() { try { return Number(ccCenter().dragPosition) > 0 } catch (e) { return false } }
    function ccTileKeep(on) { ccRequest("POST", "/deck/open", JSON.stringify({ on: on }), null, null) }
    function ccTileTap() {
        ccTagsClose()
        ccTileWaits = true
        if (ccCenterOpen()) {
            ccTileKeep(true)
            try { ccCenter().close() } catch (e) {}
        }
        ccTileTimer.restart()
        ccTileGo(false)
    }
    function ccTileGo(anyhow) {
        if (!ccTileWaits || ccDying || (!anyhow && ccCenterOpen())) return
        ccTileWaits = false
        ccTileTimer.stop()
        ccTileKeep(false)
        if (!ccPop) ccColoursOpen()
    }
    function ccTileTake() {   // a new clock leads: was the tile tapped just now?
        ccRequest("GET", "/deck/open", null, function(txt) {
            if (!JSON.parse(txt).open || root.ccTileWaits || root.ccPop) return
            root.ccTileWaits = true
            ccTileTimer.restart()
            root.ccTileGo(false)
        }, null)
    }
    Connections { target: root.ccTileWaits ? root.ccCenter() : null; ignoreUnknownSignals: true; function onDragPositionChanged() { Qt.callLater(root.ccTileGo, false) } }
    Timer { id: ccTileTimer; interval: 2000; onTriggered: root.ccTileGo(true) }
    // ---------------------------------------------------------------- Tags in Engine's search (0.30.0)
    // Engine's search box is part of the same bar as this clock (an item named "Search", there all the time, shown while
    // you search). The mod fills in the text and, if needed, ticks Comment (or Genre) among the fields it looks in: the
    // same things a DJ would do by hand. Each clock copy looks at its own bar; the leader shows the pop-up.
    property Item ccSearchIt: null
    readonly property bool ccSearchOn: ccSearchIt !== null && ccSearchIt.visible && !ccSearchStreams
    readonly property var ccSearchWhere: ccPlanckTr("/Client/Librarian/Collections")
    readonly property var ccSearchCat: ccPlanckTr("/Client/Librarian/CollectionCategories")
    readonly property bool ccSearchStreams: !!ccSearchCat && String(ccSearchCat.string).indexOf("Streaming") >= 0   // Tidal & co: no comments
    readonly property bool ccAnyTags: {   // in the shown look or a stick's own
        var any = function(lk) { return lk.chips.some(function(l) { return l.length > 0 }) }
        if (any(ccMainLook)) return true
        for (var k in ccLookMap) if (any(ccLookMap[k])) return true
        return false
    }
    onCcSearchOnChanged: if (!ccSearchOn) ccL.ccTagsClose(root)
    function ccPlanckTr(path) {
        try { var p = Planck.getProperty(path); return p && p.translator ? p.translator : null } catch (e) { return null }
    }
    function ccSearchUnder(top, most) {
        var st = [top], seen = 0
        while (st.length > 0 && seen++ < most) {
            var it = st.pop()
            try {
                if (it.objectName === "Search" && it.pSearchString !== undefined) return it
                var k = it.children
                for (var i = 0; i < k.length; i++) st.push(k[i])
            } catch (e) {}
        }
        return null
    }
    function ccFindSearch() {
        if (ccDying || ccAlive(ccSearchIt)) return
        var it = null
        try { it = ccSearchUnder(statusBar, 4000) } catch (e) {}
        // Not in this clock's bar: while searching, the leader looks on the whole screen, if no other copy has it.
        if (!it && !ccIdle && /search/i.test(ccSearchWhere ? String(ccSearchWhere.string) : "")
            && !ccPeers.some(function(p) { try { return ccPeerOk(p) && ccAlive(p.ccSearchIt) } catch (e) { return false } }))
            it = ccSearchUnder(ccTop(), 60000)
        if (it) ccSearchIt = it
    }
    // 0.39.0 (deck photo): the Tags button stood by the clock, and Engine hides the clock while you search. It now
    // belongs to the search box: the box gets a margin at its right (it fills the room its bar leaves it), and the button
    // stands in that margin, so between the box and what comes next (Engine's buttons, Cancel); nothing is covered.
    // A box that is in no layout, or cuts off what's outside it: the button stands at the right end of its text field.
    readonly property color ccTagsPill: ccSt("surface03Color", "#334055")   // as Engine's pill of a drive that isn't chosen
    property Item ccTagsBtn: null
    property Item ccTagsBtnOf: null        // the box it was made for
    property real ccTagsRoom: -1           // the margin the box had before (-1: untouched)
    readonly property bool ccTagsOn: ccSearchOn && ccL.ccAnyTags
    onCcTagsOnChanged: ccTagsPlace()
    onCcSearchItChanged: ccTagsPlace()
    function ccTagsPlace() {
        if (ccTagsBtnOf !== ccSearchIt) ccTagsGone()
        if (!ccTagsOn || ccDying) { ccTagsRoomBack(); return }
        var it = ccSearchIt
        if (!ccTagsBtn) { ccTagsBtn = ccTagsBtnC.createObject(it, { box: it, field: ccFindNamed(it, "SearchField", 0) }); ccTagsBtnOf = it }
        var lay = it.parent, beside = !!lay && lay.layoutDirection !== undefined && lay.padding === undefined && !it.clip   // a RowLayout; a Row has a padding
        ccTagsBtn.beside = beside
        if (beside && ccTagsRoom < 0) ccTagsRoom = it.Layout.rightMargin
        ccTagsFit()
    }
    function ccTagsFit() { if (ccTagsRoom >= 0 && ccTagsBtn && ccAlive(ccTagsBtnOf)) ccTagsBtnOf.Layout.rightMargin = ccTagsRoom + ccTagsBtn.width }
    function ccTagsRoomBack() {
        try { if (ccTagsRoom >= 0 && ccAlive(ccTagsBtnOf)) ccTagsBtnOf.Layout.rightMargin = ccTagsRoom } catch (e) {}
        ccTagsRoom = -1
    }
    function ccTagsGone() {
        ccTagsRoomBack()
        try { if (ccTagsBtn) ccTagsBtn.destroy() } catch (e) {}
        ccTagsBtn = null; ccTagsBtnOf = null
    }
    Component {
        id: ccTagsBtnC
        Item {
            id: tb
            objectName: "ccTagsButton"
            property Item box: null
            property Item field: null
            property bool beside: true
            visible: root.ccTagsOn
            z: 100
            // 0.40.0 ("doesn't fit ui style and size"): a pill like Engine's own ones in this bar (All, the drives), measured
            // in his photo as parts of the bar's height. Engine's UI scale enlarges the whole screen, so it comes along.
            // The tap area is the bar's whole height.
            readonly property real pillH: Math.round(height * 0.5)
            width: Math.round(tbText.implicitWidth + pillH * 1.2); height: box ? box.height : 0
            onWidthChanged: root.ccTagsFit()
            x: {
                if (!box) return 0
                if (beside || !field) return box.width - (beside ? 0 : width)
                var w = box.width + field.x + field.width   // follows both
                return w >= 0 ? Math.min(box.width, field.mapToItem(box, field.width, 0).x) - width : 0
            }
            Rectangle {
                objectName: "ccTagsPill"
                anchors.centerIn: parent
                width: parent.width - Math.round(tb.pillH * 0.4); height: tb.pillH; radius: height / 2
                color: ccTagsTap.pressed ? "#ffffff" : root.ccTagsPill
                Text { id: tbText; anchors.centerIn: parent; text: "Tags"; font.family: root.ccEoFont; font.pixelSize: Math.max(1, Math.round(tb.pillH * 0.5)); color: ccTagsTap.pressed ? root.ccTagsPill : "#ffffff" }
            }
            MouseArea { id: ccTagsTap; objectName: "ccTagsTap"; anchors.fill: parent; onClicked: root.ccL.ccTagsOpen(root) }
        }
    }
    // Looked for a moment after the start, and again (only while it isn't known) when Engine shows another collection.
    Timer { id: ccSearchTimer; interval: 1500; running: true; onTriggered: root.ccFindSearch() }
    Connections {
        target: root.ccSearchWhere
        ignoreUnknownSignals: true
        function onStringChanged() { if (!root.ccAlive(root.ccSearchIt)) { ccSearchTimer.interval = 150; ccSearchTimer.restart() } }
    }
    // 0.46.0: what "N waiting" means, when it's tapped.
    property Item ccWaitPop: null
    function ccWaitOpen() {
        if (ccWaitPop) { ccWaitClose(); return }
        var top = ccPopHost()
        ccPopTurn = ccTurnIn(top)
        try { ccWaitPop = ccPart("CcWaitPop").createObject(top) } catch (e) { ccWaitPop = null }
        if (!ccWaitPop) ccToast("A part of Track Tags is missing. Install the mod again.")
    }
    function ccWaitClose() {
        var p = ccWaitPop
        ccWaitPop = null
        try { if (p) p.destroy() } catch (e) {}
    }
    onCcWaitingChanged: if (ccWaiting === 0) ccWaitClose()
    property Item ccTagsPop: null
    property var ccTagsBy: null        // the clock copy whose Tags button was tapped
    // The look whose tags are offered: that of the first track in the list, else the shown one.
    function ccTagsLook() {
        for (var i = 0; i < ccHosts.length; i++) {
            try {
                var h = ccHosts[i], k = h.children
                if (!h.visible) continue
                for (var j = 0; j < k.length; j++) if (k[j].absolutePath) return ccLookFor(ccStr(k[j].absolutePath))
            } catch (e) {}
        }
        return ccMainLook
    }
    // What Enter does in Engine's search box: done(), then accepted(), which moves Engine's focus on to the songs. Without the
    // second the box keeps the focus, and the deck's LOAD buttons and knob do nothing on the found songs until the list is touched.
    function ccSearchEnter(it, text) {
        try { it.done(); if (text !== "" && typeof it.accepted === "function") it.accepted() } catch (e) {}
        try { Qt.inputMethod.hide() } catch (e) {}   // its keyboard goes
    }
    function ccTagsOpen(by) {
        if (ccTagsPop) { ccTagsClose(); return }
        var top = ccPopHost(), text = "", lk = ccTagsLook()
        try { text = ccStr(by.ccSearchIt.pSearchString.translator.string) } catch (e) {}
        ccSearchEnter(by.ccSearchIt, text)
        ccPopTurn = ccTurnIn(top)
        ccTagsBy = by
        try { ccTagsPop = ccPart("CcTagFind").createObject(top, { look: lk, before: text }) } catch (e) { ccTagsPop = null }
        if (!ccTagsPop) ccToast("A part of Track Tags is missing. Install the mod again.")
    }
    function ccTagsClose(by) {
        if (by && by !== ccTagsBy) return
        var p = ccTagsPop
        ccTagsWrite()
        ccTagsPop = null; ccTagsBy = null
        try { if (p) p.destroy() } catch (e) {}
    }
    // Engine's search looks in the fields the DJ ticked (the menu at the magnifying glass). 0.39.0: the ones the tags
    // are in are ticked for them, and unticked again when the tags are gone from the search field: taken out with the Tags
    // button, wiped, or the search left. A field the DJ had ticked, or touches in the menu meanwhile, is theirs.
    property var ccTagFields: null       // the fields we ticked: {comment: [how the tags begin], genre: [...]}
    property bool ccTagFieldsBusy: false
    readonly property var ccSearchText: ccPlanckTr("/Client/Librarian/Collection/Search")
    function ccRoles() {
        var h = Planck.librarianController.searchConstraintRolesList(), l = []
        for (var i = 0; i < h.length; i++) l.push(String(h[i]))
        return l
    }
    // false: Engine didn't take it.
    function ccRolesSet(l) {
        var same = function() { var h = ccRoles(); return h.length === l.length && l.every(function(x) { return h.indexOf(x) >= 0 }) }
        if (same()) return true
        ccTagFieldsBusy = true
        try {
            [root].concat(ccPeers).forEach(function(p) {   // Engine's own menu shows them as they are
                try { if (ccAlive(p.ccSearchIt)) { var o = {}; l.forEach(function(x) { o[x] = true }); p.ccSearchIt.searchConstraints = o } } catch (e) {}
            })
            if (!same()) Planck.librarianController.setSearchConstraint(l)
        } catch (e2) {}
        ccTagFieldsBusy = false
        try { return same() } catch (e3) { return false }
    }
    function ccTagFieldsSet(f) {
        if (f !== null && Object.keys(f).length === 0) f = null
        if (f === null && ccTagFields === null) return
        ccTagFields = f
        ccRequest("POST", "/deck/tagfields", JSON.stringify(f), null, null)
    }
    // Ticks what's in need, unticks what we ticked and isn't needed any more. The last field stays: Engine wants one.
    function ccSearchFields(need, firsts) {
        try {
            var all = ccPlanckTr("/Client/Librarian/SearchAll"), was = ccRoles(), mine = {}
            var l = was.filter(function(x) { return !(ccTagFields && ccTagFields[x]) || need.indexOf(x) >= 0 })
            if (l.length === 0) l = was
            for (var k in ccTagFields) if (need.indexOf(k) >= 0 && was.indexOf(k) >= 0) mine[k] = firsts ? firsts[k] : ccTagFields[k]
            if (!(all && all.state)) need.forEach(function(x) { if (l.indexOf(x) < 0) { l.push(x); if (firsts) mine[x] = firsts[x] } })
            var ok = ccRolesSet(l)
            ccTagFieldsSet(mine)
            return ok
        } catch (e) { return false }
    }
    // The search field's text changed (also while typing: a tag typed halfway counts).
    function ccTagFieldsCheck() {
        if (!ccTagFields || ccTagFieldsBusy || ccIdle || !ccSearchText) return
        var ws = ccStr(ccSearchText.string).toLowerCase().split(/\s+/).filter(function(x) { return x !== "" })
        var left = Object.keys(ccTagFields).filter(function(k) {
            return ccTagFields[k].some(function(t) { return ws.some(function(w) { return w.indexOf(t) === 0 || t.indexOf(w) === 0 }) })
        })
        if (left.length < Object.keys(ccTagFields).length) ccSearchFields(left, null)
    }
    // The DJ used Engine's menu: a field we ticked and they unticked is no longer ours.
    function ccTagFieldsSeen() {
        if (!ccTagFields || ccTagFieldsBusy) return
        try {
            var h = ccRoles(), m = {}, n = 0
            for (var k in ccTagFields) if (h.indexOf(k) >= 0) m[k] = ccTagFields[k]; else n++
            if (n > 0) ccTagFieldsSet(m)
        } catch (e) {}
    }
    function ccTagFieldsTake() {   // a new clock leads: what the one before it had ticked
        ccRequest("GET", "/deck/tagfields", null, function(txt) {
            var v = JSON.parse(txt)
            if (!v || root.ccTagFields) return
            root.ccTagFields = v
            root.ccTagFieldsSeen(); root.ccTagFieldsCheck()
        }, null)
    }
    Connections { target: root.ccSearchText; ignoreUnknownSignals: true; function onStringChanged() { root.ccTagFieldsCheck() } }
    Connections { target: root.ccSearchIt; ignoreUnknownSignals: true; function onSearchConstraintsChanged() { Qt.callLater(root.ccL.ccTagFieldsSeen) } }
    // 0.49.0: every tap in the Tags window searches at once; the window stays open.
    function ccTagsPut(text, fields, firsts) {
        var it = null, t = null
        try { it = ccTagsBy.ccSearchIt; t = it.pSearchString.translator } catch (e) {}
        if (!t || !ccAlive(it)) { ccToast("Engine's search didn't take the tags"); return }
        var was = ccRolesKey(), ok = ccSearchFields(fields, firsts)
        // 1.0.1: Engine searches again when a field is ticked, and can miss a text written in that same instant.
        ccTagsText = text; ccTagsTextIt = it
        if (ccRolesKey() !== was || ccTagsLate.running) ccTagsLate.restart(); else ccTagsWrite()
        if (!ok) ccToast("Tick Comment in the menu next to the search field")
    }
    property var ccTagsText: null      // the text that still has to go into Engine's search field
    property var ccTagsTextIt: null
    Timer { id: ccTagsLate; interval: 250; onTriggered: root.ccTagsWrite() }
    function ccRolesKey() { try { return ccRoles().sort().join(",") } catch (e) { return "" } }
    function ccTagsWrite() {
        var it = ccTagsTextIt, text = ccTagsText, t = null
        ccTagsLate.stop()
        ccTagsText = null; ccTagsTextIt = null
        if (text === null) return
        try { t = it.pSearchString.translator } catch (e) {}
        if (!t || !ccAlive(it)) return
        ccTagFieldsBusy = true   // until the text is whole
        var f = ccFindNamed(it, "SearchField", 0)
        try { if (f && f.text !== undefined) f.text = text } catch (e2) {}
        if (ccStr(t.string) !== text) t.string = text
        ccTagFieldsBusy = false
    }
    // Done, or a tap beside the window: it closes, and the deck's LOAD buttons and knob go to the found songs.
    function ccTagsDone() {
        var it = null, text = ""
        ccTagsWrite()
        try { it = ccTagsBy.ccSearchIt; text = ccStr(it.pSearchString.translator.string) } catch (e) {}
        ccTagsClose()
        if (ccAlive(it)) ccSearchEnter(it, text)
    }
    // How many songs Engine's list has now; -1 while it searches, or when its list isn't known.
    function ccTagsRows() {
        for (var i = 0; i < ccHosts.length; i++) {
            try {
                if (!ccHosts[i].visible) continue
                for (var v = ccHosts[i], up = 0; v && up < 12; v = v.parent, up++) if (v.objectName === "Browser_TrackList" && typeof v.rowCount === "number") return v.updating === true ? -1 : v.rowCount
            } catch (e) {}
        }
        return -1
    }
    // What Engine searches: {list: the playlist whose button is on in the search bar, "" for All; drive: the chosen stick, "" not
    // known}; null: something the helper can't count (Favorites, a stick in another deck).
    function ccTagsWhere() {
        var o = { list: "", drive: "" }
        try {
            var s = PlanckGUI.views.searchPlaylistOptions
            if (s.visible && s.searchFavoritesActive) return null
            if (s.visible && s.searchPlaylistActive) { o.list = ccStr(s.searchPlaylistLabel); if (o.list === "") return null }
        } catch (e) {}
        try {
            var d = ccStr(ccPlanckTr("/Client/Librarian/DevicesController/CurrentDevice").string)
            if (d.indexOf("net:") >= 0) return null
            o.drive = d.replace(/\/+$/, "").split("/").pop()
        } catch (e2) {}
        return o
    }
    // The helper counts the songs: done([{hits, tags: [one per tag]}, ...]), what Engine's list can be; [] when it can't.
    function ccTagsCount(words, need, tags, done) {
        var f = [], all = false, at = ccTagsWhere()
        if (!at) { done([]); return }
        try { f = ccRoles(); all = !!ccPlanckTr("/Client/Librarian/SearchAll").state } catch (e) {}
        need.forEach(function(x) { if (f.indexOf(x) < 0) f.push(x) })
        ccRequest("POST", "/deck/tagcount", JSON.stringify({ words: words, fields: f, all: all, tags: tags, list: at.list }), function(txt) {
            var by = JSON.parse(txt).drives || {}, out = [], sum = null, n = 0
            for (var d in by) {
                out = d === at.drive ? by[d].concat(out) : out.concat(by[d])
                n++
                var x = by[d][0]
                sum = !x ? sum : sum === null ? x : { hits: sum.hits + x.hits, tags: sum.tags.map(function(v, i) { return v + x.tags[i] }) }
            }
            // likeliest first: the chosen stick; all sticks together when that isn't known
            if (n > 1 && at.list === "") out.splice(by[at.drive] ? 1 : 0, 0, sum)
            done(out)
        }, function() { done([]) })
    }
    // ---------------------------------------------------------------- Edit tab (0.18.0)
    // The Colours pop-up's second tab: the colour words of a set (swatch, word, tracks, ▲ ▼ ✕), + Add
    // colour, Rename set, + Set, Strength and Undo; one colour opens with Engine OS's 12 presets and Hue /
    // Saturation / Lightness sliders. The helper saves like the phone editor (GET/POST /deck/edit), for
    // the deck's own colours or a stick's colours file; read-only and rekordbox sticks are greyed out.
    // Engine OS look (from a deck photo): navy panel, outlined slate buttons, teal for what's chosen.
    // 0.18.1 ("not styled in Engine OS colours"): the colours come from Engine's own Style, as
    // EngineX's dialogs use them: panel surface02, buttons surface03, chosen active01 with surface01
    // text, text font01 / font02. The values after them are only for a Style without these names.
    function ccSt(n, fb) {
        try { var c = Style[n]; if (c !== undefined && c !== null && String(c) !== "") return c } catch (e) {}
        return fb
    }
    // 0.18.2 ("not a fan of the green, use Engine's blue", and closer to 0.18.0's look): chosen =
    // Engine's selection blue (focus01, as EngineX's selected playlist), lines/underline systemBlue01;
    // panel a gradient from surface02 down to surface01 with a light edge, buttons see-through slate
    // with an outline, as in 0.18.0.
    readonly property color ccEoPanel: ccSt("surface02Color", "#1c2636")
    readonly property color ccEoBack: ccSt("surface01Color", "#0e131b")
    readonly property color ccEoPanelTop: Qt.lighter(ccEoPanel, 1.25)
    readonly property color ccEoEdge: Qt.lighter(ccSt("surface03Color", "#334055"), 1.35)
    readonly property color ccEoBtn: { var c = ccSt("surface03Color", "#334055"); return Qt.rgba(c.r, c.g, c.b, 0.6) }
    readonly property color ccEoLine: Qt.lighter(ccSt("surface03Color", "#334055"), 1.6)
    readonly property color ccEoOn: ccSt("focus01Color", ccSt("systemBlue01Color", "#2f6fd0"))
    readonly property color ccEoTeal: ccSt("systemBlue01Color", "#4d94ff")
    readonly property color ccEoOnInk: ccSt("font01Color", "#ffffff")
    readonly property color ccEoText: ccSt("font01Color", "#eaf2fa")
    readonly property color ccEoLabel: ccSt("font02Color", "#9db3c8")
    readonly property string ccEoFont: { try { var f = Style.fontH3.family; return f ? String(f) : "" } catch (e) { return "" } }
    // The deck's presets (chose the tuned 12); the phone editor offers the same.
    readonly property var ccPresets: [
        { name: "Red", hex: "ff3b30" }, { name: "Orange", hex: "ff9500" }, { name: "Yellow", hex: "ffd60a" },
        { name: "Lime", hex: "a3e635" }, { name: "Green", hex: "22c55e" }, { name: "Cyan", hex: "00e5ff" },
        { name: "Blue", hex: "4d94ff" }, { name: "Violet", hex: "8e6bff" }, { name: "Magenta", hex: "e040fb" },
        { name: "Pink", hex: "ff5c9a" }, { name: "White", hex: "ffffff" }, { name: "Black", hex: "000000" }]
    property int ccLookTab: 0             // the Look page: 0 Tint, 1 Stripes (0.23.1)
    property int ccPopTab: 0              // 0 View, 1 Edit, 2 Sets, 3 Look, 4 More (0.19.0), 5 not used (was Focus, until 0.41.0), 6 How do you tag? (0.23.0), 7 Pairs (0.24.0)
    property var ccEd: null               // the helper's answer for the target being edited
    property bool ccEdBusy: false
    property string ccEdMsg: ""
    property bool ccEdMsgBad: false
    property int ccEdSet: 0
    property int ccEdRule: -1             // -1 the list; a rule's index; -2 a new colour
    property var ccEdDraft: null          // the colour being edited: {words, color}
    property bool ccEdPickOn: false       // the "Editing" list is open
    // 0.26.1: a stick without colours of its own has nothing to edit yet. Edit, Groups and Look first ask what it
    // starts with (this deck's colours, or fresh); before, the first change made its file from the deck's without a word.
    readonly property bool ccEdNew: ccEd !== null && ccEd.target !== "" && ccEd.has !== true && ccEd.ok !== false
    readonly property bool ccEdPicking: ccEdPickOn || ccEdNew   // the list or that question, in place of the page
    function ccEdNewCopy() { var d = ccEd.target; ccEdSend({ op: "copy", to: d }, d + " starts with this deck's settings. Change them here.", null, false, "") }
    function ccEdNewFresh() { ccEdSend({ op: "fresh" }, ccEd.target + " starts fresh.") }
    property var ccEdUndo: []             // [{target, part}], newest last
    property real ccEdH: 0                // the sliders: hue 0-360, saturation and lightness 0-1
    property real ccEdS: 1
    property real ccEdL: 0.5
    property bool ccEdDragging: false
    property var ccEdPrev: null           // live tint while a slider moves: {key, set, from, to} (hex, no "#")
    readonly property int ccEdSetN: ccEd ? Math.max(1, Math.min(ccMaxSets, Number(ccEd.setN) || 1)) : 1
    // 0.19.0: one Undo for every change in the pop-up (Edit, Sets, Look, Copy, the stick buttons), newest
    // first, whichever deck or stick it changed.
    readonly property bool ccEdCanUndo: ccEdUndo.length > 0
    // 0.26.1 (Undo couldn't be pressed after ejecting the stick): Engine makes a new clock when its view changes,
    // and the list went with the old one. The helper holds it now (until the deck restarts); read when the pop-up opens.
    // 0.26.2: saved only by a real change (ccEdUndoSet), never by onCcEdUndoChanged: that also runs when a new clock is made,
    // and its empty list then replaced the one just kept.
    function ccEdUndoSet(u) { ccEdUndo = u; ccRequest("POST", "/deck/undo", JSON.stringify(u), null, null) }
    function ccEdUndoTake() {
        ccRequest("GET", "/deck/undo", null, function(txt) {
            var v = JSON.parse(txt)
            root.ccEdUndo = v && v.length ? v : []
        }, null)
    }
    function ccPopTabSet(k) {
        ccPopTab = k
        ccEdPickStop(); ccEdPickOn = false; ccEdCopying = false; ccConvOpen = false; ccRbDrive = ""
        ccSysOpen = -1; ccSysAsk = null
        ccEdRule = -1; ccEdDraft = null; ccEdPrev = null; ccEdIconPick = false; ccEdTintPick = false
        ccEdSay("", false)
        if (k >= 1 && k <= 4 && !ccEd) ccEdLoad()
    }
    readonly property string ccPageTitle: {
        if (ccPopTab >= 1 && ccPopTab <= 3 && ccEdNew && !ccEdPickOn) return ccEd.target + " has no settings yet"
        if (ccPopTab >= 1 && ccPopTab <= 3 && ccEdPicking) return "Whose settings to change"
        if (ccAskUp && ccDel) return "Delete a " + ccDelKind
        if (ccPopTab === 1 && ccEdCopying) return "Copy " + (ccEd && ccEd.target !== "" ? ccEd.target + "'s" : "this deck's") + " settings"
        if (ccPopTab === 1 && ccEdRule !== -1 && ccEdIconPick) return "Choose an icon"
        if (ccPopTab === 1 && ccEdRule !== -1 && ccEdIsIcon(ccEdSet)) return ccEdRule === -2 ? "New icon" : "Icon"
        if (ccPopTab === 1 && ccEdRule !== -1) return (ccEdRule === -2 ? "New " : "Edit ") + (ccEdIsIcon(ccEdSet) ? "icon" : ccEdSys(ccEdSet) === "genre" ? "genre" : "tag")
        if (ccPopTab === 4 && ccConvOpen) return "Tag converter"
        if (ccPopTab === 4 && ccRbStick !== null) return ccRbStick.drive
        return ["Show", "Tags", "Groups", "Look", "More", "", "Welcome to Track Tags"][ccPopTab] || ""
    }
    function ccEdTargetName(d) { return d === "" ? "This deck's settings" : d + "'s settings" }
    function ccEdShort(d) { return d === "" ? "This deck" : d }
    // 0.26.1: picking whose colours to change. The list stays until their colours are here (the first look through a stick
    // can take seconds); it used to close at once, on the old colours, so a change made then went there.
    property var ccEdPickTo: null         // the deck ("") or stick just picked, until its colours are loaded
    property int ccEdAsk: 0               // the newest load; answers to older ones are ignored
    function ccEdPick(d) { ccEdPickTo = d; ccEdSay("Loading " + ccEdTargetName(d) + "…", false); ccEdLoad(d) }
    function ccEdPickStop() { if (ccEdPickTo !== null) { ccEdPickTo = null; ccEdAsk++ } }
    function ccEdPickOpen(on) { ccEdPickStop(); ccEdPickOn = on; ccSysOpen = -1; ccSysAsk = null; ccEdCopying = false; ccEdRule = -1; ccEdDraft = null; ccEdSay("", false) }
    // ---- Copy these colours to… (0.19.0) ----
    property bool ccEdCopying: false
    property string ccEdCopyTo: "\u0000"   // none picked yet
    readonly property var ccEdCopyTargets: {
        var out = [], t = ccEd ? ccEd.targets || [] : []
        for (var i = 0; i < t.length; i++) if (t[i].drive !== ccEd.target) out.push(t[i])
        return out
    }
    function ccEdCopyOpen() { ccEdCopyTo = "\u0000"; ccEdCopying = true; ccEdSay("", false) }
    function ccEdCopyGo() {
        var to = ccEdCopyTo
        if (to === "\u0000" || !ccEd) return
        ccEdSend({ op: "copy", to: to }, ccEdShort(ccEd.target) + "'s settings copied to " + (to === "" ? "this deck" : to) + " (Undo puts its own back).",
                 function() { root.ccEdCopying = false })
    }
    // ---- Editing page: the stick buttons (0.19.0) ----
    function ccEdStickOp(op) {
        if (!ccEd || ccEd.target === "") return
        var d = ccEd.target
        var msg = op === "todeck" ? d + "'s settings are now this deck's own settings." :
                  op === "stopUsing" ? d + "'s tracks use this deck's settings now (Undo brings " + d + "'s back)." :
                  "What the deck shows is " + d + "'s default now."
        ccEdSend({ op: op }, msg)
    }
    function ccEdRenameSet(k) {
        if (ccEdSetN < 2) return
        ccType({ title: "Rename " + ccEdSetName(k), label: "Group name", text: ccEdSetName(k), placeholder: "Group " + (k + 1), max: 16, tags: false,
                 done: function(t) { t = String(t).trim(); if (t !== "") root.ccEdSend({ op: "name", set: k, name: t }, "Group renamed.") } })
    }
    // ---- Look (0.19.0): sliders save on release; shares ----
    property real ccLkTint: -1            // while a slider moves: its value (-1: what's saved)
    property int ccLkStripe: -1
    property bool ccLkDragging: false
    readonly property real ccLkTintNow: ccLkTint >= 0 ? ccLkTint : (ccEd ? Number(ccEd.tint) || 0 : 0)
    readonly property int ccLkStripeNow: ccLkStripe >= 0 ? ccLkStripe : (ccEd ? Number(ccEd.stripe) || 0 : 0)
    function ccLookSend(o, msg, after) {
        var b = { op: "look" }
        for (var k in o) b[k] = o[k]
        ccEdSend(b, msg, after)
    }
    function ccLookSlide(what, v, done) {
        ccLkDragging = !done
        if (what === "tint") ccLkTint = v; else ccLkStripe = v
        var o = {}
        o[what] = v
        // 0.19.2: the rows show the value while the slider moves; the pop-up steps aside meanwhile
        var lv = { key: ccEdLookKey(ccEd.target) }
        if (what === "tint") lv.tint = v; else lv.stripe = v
        ccLkLive = lv
        ccLkReadout = what === "tint" ? "Row tint " + (Math.round(v * 200) / 2) + " %" : "Stripe width " + v + " px"
        if (!done) return
        if ((what === "tint" && Math.abs(v - (Number(ccEd.tint) || 0)) < 0.002) || (what === "stripe" && v === Number(ccEd.stripe))) { ccLkTint = -1; ccLkStripe = -1; ccLkLive = null; return }
        ccEdSend({ op: "look", tint: o.tint, stripe: o.stripe }, what === "tint" ? "Row tint " + (Math.round(v * 200) / 2) + " %." : "Stripe " + v + " px.",
                 function() { root.ccLkTint = -1; root.ccLkStripe = -1; ccLkLiveTimer.restart() })
    }
    // 0.19.2 / 0.19.8: the share bars (tint, line). Dragging border b moves share between the parts at
    // places b and b+1 only (at least 5 % each, half percent steps); the others keep theirs; always 100 %.
    // Dragging a part over its neighbour's middle swaps the two parts' places (the shares stay with the places).
    property var ccBarDrag: null          // while dragging: {kind, sh, ord, base, part} (null: what's saved)
    property string ccLkReadout: ""       // the value shown while the pop-up steps aside
    function ccBarSaved(kind) {
        var n = ccEdSetN, src = ccEd ? (kind === "tint" ? ccEd.split : ccEd.stripeSplit) : null
        // 0.19.9: the tint bar also has the blank blocks (ord -1 at the start, -2 at the end), and every
        // part's share is of the whole row; the sets share what the blank blocks leave.
        var bs = kind === "tint" && ccEd ? ccBlankPct(ccEd.blankStart) : 0
        var be = kind === "tint" && ccEd ? ccBlankPct(ccEd.blankEnd) : 0
        if (bs + be > 95) { bs = 0; be = 0 }
        var rest = 100 - bs - be
        var sp = src && src.length === n ? src : null
        var all = ccOrderOf(ccEd ? (kind === "tint" ? ccEd.tintOrder : ccEd.stripeOrder) : null, n).slice(0, n)
        // 0.21.4: groups that don't tint (0.21.5: icon groups without tint colours) are left out; they keep their place and share
        // in the saved settings (hid), and the shown groups share the row between them.
        var ord = [], out = [], hid = [], sum = 0, i
        for (i = 0; i < n; i++) {
            if (ccBarHides(kind, all[i])) hid.push({ p: i, k: all[i], s: sp ? Number(sp[i]) : 5 })
            else { ord.push(all[i]); out.push(sp ? Number(sp[i]) : 0) }
        }
        var m = out.length
        if (m > 0 && !sp) {   // 0.20.0: equal parts in half % steps (6 groups: 16.5 … 17.5)
            for (i = 0; i < m; i++) { out[i] = Math.floor(rest * 2 / m) / 2; sum += out[i] }
            out[m - 1] += rest - sum; sum = rest
        } else for (i = 0; i < m; i++) sum += out[i]
        if (m > 0 && sum > 0 && sum !== rest) {   // shares that don't add up to what's left: shown (and dragged) as parts of it
            var t = 0
            for (i = 0; i < m; i++) { out[i] = Math.max(5, Math.round(out[i] * rest * 2 / sum) / 2); t += out[i] }
            out[m - 1] += rest - t
        }
        if (bs > 0) { out.unshift(bs); ord.unshift(-1) }
        if (be > 0) { out.push(be); ord.push(-2) }
        return { sh: out, ord: ord, hid: hid }
    }
    // 0.21.7: a bar leaves out the groups that aren't in it: hidden on View, or Tint (tint bar) / Line (line
    // bar) switched off there; the tint bar also icon groups without tint colours (0.21.4).
    function ccBarHides(kind, k) {
        if (kind === "tint") return !ccEdCanTint(k) || ((ccTintMaskAll >> k) & 1) === 0
        return ((ccLineMaskAll >> k) & 1) === 0
    }
    function ccBarNow(kind) {
        var d = ccBarDrag
        return d && d.kind === kind ? { sh: d.sh, ord: d.ord } : ccBarSaved(kind)
    }
    function ccLkBorderCalc(base, b, f, ord) {
        var out = base.slice(), before = 0
        // at least 5 % for a set, 2 % for a blank block (at most 90 %, 0.21.5: was 40)
        var mnA = ord && ord[b] < 0 ? 2 : 5, mnB = ord && ord[b + 1] < 0 ? 2 : 5
        for (var j = 0; j < b; j++) before += Number(base[j]) || 0
        var pair = (Number(base[b]) || 0) + (Number(base[b + 1]) || 0)
        var lo = before + mnA, hi = before + pair - mnB
        if (ord && ord[b] < 0) hi = Math.min(hi, before + 90)
        if (ord && ord[b + 1] < 0) lo = Math.max(lo, before + pair - 90)
        var pos = Math.max(lo, Math.min(hi, Math.round(f * 200) / 2))
        out[b] = pos - before; out[b + 1] = pair - out[b]
        return out
    }
    function ccBarShow(kind, st, done) {
        ccLkDragging = !done
        var names = []
        for (var i = 0; i < st.sh.length; i++) names.push(ccBarName(st.ord[i]) + ": " + ccPct(st.sh[i]) + " %")
        ccLkReadout = (kind === "tint" ? "Tint  " : "Stripe  ") + names.join("     ")
        var lv = ccBarLook(kind, st)
        lv.key = ccEdLookKey(ccEd.target)
        ccLkLive = lv
    }
    function ccBarBorder(kind, b, f, done) {
        if (!ccEd) return
        var d = ccBarDrag
        if (!d || d.kind !== kind) { var sv = ccBarSaved(kind); d = { kind: kind, base: sv.sh, sh: sv.sh, ord: sv.ord, part: -1 } }
        var nd = { kind: kind, base: d.base, sh: ccLkBorderCalc(d.base, b, f, d.ord), ord: d.ord, part: -1 }
        ccBarDrag = nd
        ccBarShow(kind, nd, done)
        if (done) ccBarSave(kind)
    }
    function ccPct(v) { return Math.round((Number(v) || 0) * 2) / 2 }   // 0.21.5: a share as shown, half percent steps
    function ccBarName(k) { return k === -1 ? "Empty start" : (k === -2 ? "Empty end" : ccEdSetName(k)) }
    // A bar's parts as look settings: the sets' shares and order, and (tint) the blank blocks.
    function ccBarLook(kind, st) {
        var sh = [], ord = [], o = {}
        for (var i = 0; i < st.ord.length; i++) if (st.ord[i] >= 0) { sh.push(st.sh[i]); ord.push(st.ord[i]) }
        var hid = ccBarSaved(kind).hid   // 0.21.4 / 0.21.7: the groups left out back in their places (the rows leave them out)
        if (hid.length) for (i = 0; i < sh.length; i++) sh[i] = Math.min(95, sh[i])   // one shown group: 100 % (the rows go by ratios)
        for (i = 0; i < hid.length; i++) {
            var at = Math.min(hid[i].p, ord.length)
            ord.splice(at, 0, hid[i].k); sh.splice(at, 0, Math.max(5, Math.min(95, Math.round(hid[i].s * 2) / 2)))
        }
        if (kind !== "tint") { o.stripeSplit = sh; o.stripeOrder = ord; return o }
        o.split = sh; o.tintOrder = ord
        o.blankStart = st.ord[0] === -1 ? ccPct(st.sh[0]) : 0
        o.blankEnd = st.ord[st.ord.length - 1] === -2 ? ccPct(st.sh[st.ord.length - 1]) : 0
        o.blankStartSlant = !!ccEd && ccEd.blankStartSlant === true
        o.blankEndSlant = !!ccEd && ccEd.blankEndSlant === true
        return o
    }
    function ccBarPart(kind, p, f, done) {
        if (!ccEd) return
        var d = ccBarDrag
        if (!d || d.kind !== kind) { var sv = ccBarSaved(kind); d = { kind: kind, base: sv.sh, sh: sv.sh, ord: sv.ord, part: p } }
        var ord = d.ord.slice(), at = d.part, sh = d.sh, cum = 0, x = f * 100
        if (ord[at] < 0) return   // 0.19.9: the blank blocks stay at the ends
        // over the middle of a neighbour: swap places with it (the shares stay with the places)
        for (var q = 0; q < sh.length; q++) {
            if (ord[q] < 0) { cum += sh[q]; continue }
            var mid = cum + sh[q] / 2
            if (q === at - 1 && x < mid) { var t = ord[q]; ord[q] = ord[at]; ord[at] = t; at = q; break }
            if (q === at + 1 && x > mid) { var t2 = ord[q]; ord[q] = ord[at]; ord[at] = t2; at = q; break }
            cum += sh[q]
        }
        var nd = { kind: kind, base: d.base, sh: sh, ord: ord, part: done ? -1 : at }
        ccBarDrag = nd
        ccBarShow(kind, nd, done)
        if (done) ccBarSave(kind)
    }
    function ccBarEnd(kind) { if (ccBarDrag && ccBarDrag.kind === kind) ccBarSave(kind) }
    function ccBarSave(kind) {
        var d = ccBarDrag, sv = ccBarSaved(kind)
        ccLkDragging = false
        if (!d || (JSON.stringify(d.sh) === JSON.stringify(sv.sh) && JSON.stringify(d.ord) === JSON.stringify(sv.ord))) { ccBarDrag = null; ccLkLive = null; return }
        var names = []
        for (var i = 0; i < d.sh.length; i++) names.push(ccBarName(d.ord[i]) + " " + ccPct(d.sh[i]) + " %")
        var o = ccBarLook(kind, d)
        delete o.blankStartSlant; delete o.blankEndSlant
        ccLookSend(o, (kind === "tint" ? "Row tint, from the left: " : "Stripe, from the top: ") + names.join(", ") + ".",
                   function() { root.ccBarDrag = null; ccLkLiveTimer.restart() })
    }
    // The live look stays until the saved settings have reached the rows.
    Timer { id: ccLkLiveTimer; interval: 2500; onTriggered: if (!root.ccLkDragging) root.ccLkLive = null }
    // ---- More › Tag converter (0.19.0): manual; on the tracks the colours being edited colour ----
    property bool ccConvOpen: false
    property string ccConvMode: "word"    // "word": add # to a colour word; "text": any text into a #tag
    property string ccConvFind: ""
    property string ccConvMake: ""
    property var ccConv: null             // the helper's answer: words, n, examples, job, last
    property bool ccConvBusy: false
    property string ccConvMsg: ""
    property bool ccConvMsgBad: false
    property int ccConvGen: 0
    readonly property var ccConvWords: ccConv && ccConv.words ? ccConv.words : []
    readonly property var ccConvLast: ccConv && ccConv.last ? ccConv.last : null
    readonly property string ccConvWhere: ccEd && ccEd.target !== "" ? "on " + ccEd.target : "on this deck's tracks"
    readonly property string ccConvWhereCap: ccEd && ccEd.target !== "" ? "On " + ccEd.target : "On this deck's tracks"
    readonly property bool ccConvReady: ccConvFind !== "" && (ccConvMode === "word" || ccConvMake !== "")
    function ccConvStart() {
        ccConvOpen = true
        ccConvMsg = ""; ccConvMsgBad = false
        ccConvPreview()
    }
    function ccConvSetMode(m) {
        if (m === ccConvMode) return
        ccConvMode = m
        ccConvFind = ""; ccConvMake = ""; ccConvMsg = ""
        ccConvPreview()
    }
    function ccConvPick(w) { ccConvFind = w; ccConvMsg = ""; ccConvPreview() }
    function ccConvTypeFind() {
        ccType({ title: "Text to find", label: "Find", text: ccConvFind, placeholder: "I like this", max: 64, tags: false,
                 done: function(t) { root.ccConvFind = String(t).replace(/\s+/g, " ").trim(); root.ccConvMsg = ""; root.ccConvPreview() } })
    }
    function ccConvTypeMake() {
        ccType({ title: "#tag to make", label: "#tag", text: ccConvMake, placeholder: "liked", max: 64, tags: true, picks: ccEd ? ccEd.tags || [] : [],
                 done: function(t) {
                     var w = String(t).trim().replace(/^#+/, "").toLowerCase()
                     if (w !== "" && !/^[a-z0-9\u00c0-\u024f+\/]+$/.test(w)) { root.ccConvMsg = "#tags are one word: letters, digits, + and / only."; root.ccConvMsgBad = true; return }
                     root.ccConvMake = w; root.ccConvMsg = ""; root.ccConvPreview()
                 } })
    }
    function ccConvQ() {
        var t = ccEd ? ccEd.target : ""
        var q = "?target=" + encodeURIComponent(t)
        if (ccConvReady) q += "&mode=" + ccConvMode + "&find=" + encodeURIComponent(ccConvFind) + "&make=" + encodeURIComponent(ccConvMode === "word" ? ccConvFind : ccConvMake)
        return q
    }
    // The words (and with Find, what would change) for the colours being edited.
    function ccConvPreview() {
        if (!ccEd) { ccEdLoad(); return }
        var gen = ++ccConvGen
        ccConvBusy = true
        ccRequest("GET", "/deck/convert" + ccConvQ(), null, function(txt) {
            if (gen !== root.ccConvGen) return
            root.ccConvBusy = false
            var v = JSON.parse(txt)
            if (v) root.ccConv = v
            if (v && v.job && v.job.running) ccConvPoll.start()
        }, function(txt) {
            if (gen !== root.ccConvGen) return
            root.ccConvBusy = false
            root.ccConvMsg = root.ccEdErr(txt, "The comments couldn't be read. Try again in a moment."); root.ccConvMsgBad = true
        }, 120000)
    }
    function ccConvRun() {
        if (!ccConvReady || !ccEd) return
        var body = { mode: ccConvMode, find: ccConvFind, make: ccConvMode === "word" ? ccConvFind : ccConvMake }
        ccConvBusy = true
        ccRequest("POST", "/deck/convert?target=" + encodeURIComponent(ccEd.target), JSON.stringify(body), function(txt) {
            root.ccConvBusy = false
            var v = JSON.parse(txt)
            if (v && root.ccConv) { var c = root.ccEdClone(root.ccConv); c.job = v.job; c.last = v.last; root.ccConv = c }
            root.ccConvMsg = ""; root.ccConvMsgBad = false
            ccConvPoll.start()
        }, function(txt) {
            root.ccConvBusy = false
            root.ccConvMsg = root.ccEdErr(txt, "Nothing changed: the helper didn't answer."); root.ccConvMsgBad = true
        }, 120000)
    }
    function ccConvUndo() {
        var l = ccConvLast
        if (!l) return
        ccRequest("POST", "/deck/convert/undo", JSON.stringify({ log: l.name }), function(txt) {
            var v = JSON.parse(txt)
            if (v && root.ccConv) { var c = root.ccEdClone(root.ccConv); c.job = v.job; c.last = v.last; root.ccConv = c }
            root.ccConvMsg = ""; root.ccConvMsgBad = false
            ccConvPoll.start()
        }, function(txt) {
            root.ccConvMsg = root.ccEdErr(txt, "Not undone: the helper didn't answer."); root.ccConvMsgBad = true
        })
    }
    // While a run goes: its progress; at the end, a fresh count and the rows' colours.
    Timer {
        id: ccConvPoll
        interval: 700; repeat: true
        onTriggered: root.ccRequest("GET", "/deck/convert/status", null, function(txt) {
            var v = JSON.parse(txt)
            if (!v) return
            if (root.ccConv) { var c = root.ccEdClone(root.ccConv); c.job = v.job; c.last = v.last; root.ccConv = c }
            if (!v.job || !v.job.running) {
                ccConvPoll.stop()
                var j = v.job || {}
                root.ccConvMsg = (j.undo ? "Undone: " : "Changed: ") + (j.saved || 0) + (j.skipped ? ", " + j.skipped + " left alone (changed meanwhile)" : "") +
                                 ((j.errors || []).length ? ". " + j.errors[0] : ". Search finds them after the stick has been out and back in.")
                root.ccConvMsgBad = (j.errors || []).length > 0
                root.ccFetchConfig()
                root.ccEdLoad(root.ccEd ? root.ccEd.target : undefined)
                var keep = root.ccConvMsg, bad = root.ccConvMsgBad
                root.ccConvPreview()
                root.ccConvMsg = keep; root.ccConvMsgBad = bad
            }
        }, function() { ccConvPoll.stop() })
    }
    // ---- More (0.19.0): the deck's own switches ----
    readonly property var ccEdDeck: ccEd && ccEd.deck ? ccEd.deck : ({})
    // 0.26.0: the choice per stick with rekordbox on it. ccRbDrive: the stick whose page is open ("" none); a stick that
    // is gone has no page.
    property string ccRbDrive: ""
    readonly property var ccRbStick: {
        var l = ccEdDeck.rbBeta === true ? ccEdDeck.rbSticks || [] : []
        for (var i = 0; i < l.length && ccRbDrive !== ""; i++) if (l[i].drive === ccRbDrive) return l[i]
        return null
    }
    function ccRbModeName(m) { return m === "rb" ? "rekordbox colours" : m === "both" ? "Both" : "Tags in comments" }
    function ccRbHas(st) { return st.shows === "rb" ? "Only rekordbox" : st.shows === "" ? "rekordbox" : "Engine and rekordbox" }
    function ccRbShowsText(st) {
        var no = !st.colours
        if (st.shows === "rb") return "The deck shows <b>tracks from rekordbox</b>" + (no ? ", but their rekordbox colours can't be read." : ". Their tags can't be changed here.")
        var t = st.shows === "engine" ? "The deck shows <b>this stick's Engine library</b>."
              : st.shows === "merged" ? "The deck shows <b>Engine and rekordbox tracks together</b>. Tags on the ones from rekordbox can't be changed here."
              : "Can't tell which library the deck shows from this stick."
        return t + (no ? " The rekordbox colours can't be read." : "")
    }
    function ccRbOpen(drive) {
        ccEdSay("", false)
        ccRbDrive = drive
        ccEdLoad(ccEd ? ccEd.target : undefined)   // what the deck shows may have changed since the page was opened
    }
    function ccRbPick(drive, m) {
        ccEdSend({ op: "deck", "switch": "rbMode", drive: drive, mode: m }, drive + ": " + ccRbModeName(m) + ".")
    }
    function ccDeckSwitch(name, on) {
        var names = { chips: "Tags button in Track Info", pendingMarks: "Waiting marks", deckStripe: "Deck stripes", rowTint: "Row tint", rowLine: "Track list stripe", rbBeta: "rekordbox options" }
        ccEdSend({ op: "deck", "switch": name, on: !!on }, (names[name] || name) + (on ? " on." : " off."))
    }
    function ccEdWhere() { return ccEd && ccEd.target !== "" ? "on " + ccEd.target : "here" }
    function ccEdSetName(k) {
        var st = ccEd && ccEd.sets ? ccEd.sets : []
        return st[k] && st[k].name ? String(st[k].name) : (ccEdSetN > 1 ? "Group " + (k + 1) : "Colours")
    }
    // 0.21.0: an icon group (its rules show icons on the rows). 0.21.5: it tints the row too once one of
    // its rules has a row tint colour (separate from the icon's colour).
    readonly property int ccEdTintN: { var t = 0; for (var k = 0; k < ccEdSetN; k++) if (!ccBarHides("tint", k)) t++; return t }   // 0.21.4: groups in the tint bar
    readonly property int ccEdLineN: { var t = 0; for (var k = 0; k < ccEdSetN; k++) if (!ccBarHides("line", k)) t++; return t }   // 0.21.7: groups in the line bar
    function ccEdCanTint(k) {
        if (!ccEdIsIcon(k)) return true
        var r = ccEdRules(k)
        for (var i = 0; i < r.length; i++) if (r[i].tint) return true
        return false
    }
    function ccEdIsIcon(k) { var st = ccEd && ccEd.sets ? ccEd.sets : []; return !!st[k] && st[k].kind === "icon" }
    function ccEdSetKind(k, icon) {
        ccEdSend({ op: "kind", set: k, kind: icon ? "icon" : "" }, ccEdSetName(k) + (icon ? " shows icons now: give each tag an icon on the Tags page." : " colours rows now."))
    }
    function ccEdOpacity(k) {
        var st = ccEd && ccEd.sets ? ccEd.sets : [], o = st[k] ? Number(st[k].opacity) : 1
        return o > 0 && o <= 1 ? o : 1
    }
    function ccEdRules(k) {
        if (!ccEd) return []
        var r = k === 0 ? ccEd.rules : ((ccEd.sets && ccEd.sets[k]) || {}).rules
        return r || []
    }
    // 0.19.0: one word per colour.
    function ccEdWordsText(r) {
        var w = r.words || []
        return w.length ? ccTagText(w[0], ccEdSys(ccEdSet)) : ""
    }
    function ccEdCount(k, i) {
        var c = ccEd && ccEd.counts && ccEd.counts[k] ? ccEd.counts[k][i] : undefined
        return c === undefined ? "" : c + (c === 1 ? " track" : " tracks")
    }
    // Tags in use of the group's own system that aren't a colour word yet (in any group): one-tap words.
    readonly property var ccEdTagPicks: {
        var sys = ccEdSys(ccEdSet), iu = ccEd && ccEd.inUse ? ccEd.inUse : {}, t = iu[sys === "" ? "sym" : sys] || [], out = [], used = {}
        for (var k = 0; k < ccEdSetN; k++) {
            if (ccEdSys(k) !== sys) continue
            var rs = ccEdRules(k)
            for (var i = 0; i < rs.length; i++) { var w = rs[i].words || []; for (var j = 0; j < w.length; j++) used[String(w[j]).toLowerCase()] = true }
        }
        for (var n = 0; n < t.length; n++) if (!used[String(t[n].word).toLowerCase()]) out.push(t[n])
        return out
    }
    // ---- 0.22.0: a group's tag system ----
    function ccEdSys(k) { return ccSysOf(ccEd && ccEd.sets ? ccEd.sets[k] : null) }
    // The group's usual symbol or bracket: put on a word typed without one.
    function ccEdSym(k) {
        var st = ccEd && ccEd.sets ? ccEd.sets[k] : null
        return st && st.sym ? String(st.sym) : (ccEdSys(k) === "bracket" ? "[" : "#")
    }
    function ccSysName(y) { return y === "bracket" ? "Brackets" : (y === "mytag" ? "My Tags" : (y === "genre" ? "Genre" : "Symbols")) }
    function ccSysShort(k) { var y = ccEdSys(k), m = ccEdSym(k); return ccPlainSys(y) ? ccSysName(y) : (m === "[" ? "[ ]" : (m === "(" ? "( )" : m)) }
    property int ccSysOpen: -1            // the group whose system is being chosen on the Groups page
    property var ccSysAsk: null           // the question before a switch: the helper's GET /deck/sys answer
    // m (0.31.0): the symbol or bracket the tags get, chosen in the question itself; "" the system's first.
    function ccSysPick(k, y, m) {
        if (y === ccEdSys(k) || ccEdBusy) return
        var sym = m || (y === "bracket" ? "[" : y === "" ? "#" : ""), again = ccSysAsk !== null && ccSysAsk.set === k && ccSysAsk.sys === y
        if (ccEdRules(k).length === 0) { ccSysGo(k, y, sym); return }   // nothing to ask about
        ccEdBusy = true
        ccEdSay("Looking through the comments…", false)
        ccRequest("GET", "/deck/sys" + ccEdQ(ccEd.target) + "&set=" + k + "&sys=" + y + "&sym=" + encodeURIComponent(sym), null, function(txt) {
            root.ccEdBusy = false
            root.ccEdSay("", false)
            var v = JSON.parse(txt)
            v.sym = sym
            root.ccSysTake(v, again)
        }, function(txt) {
            root.ccEdBusy = false
            root.ccEdSay(root.ccEdErr(txt, "The comments couldn't be read. Try again in a moment."), true)
        }, 120000)
    }
    // ---- 0.47.0: deleting a tag or a group asks first, and can take its tags out of the comments too ----
    // The same question page, choices and run as a switch; ccSysAsk has del: "tag" (rule: its place in the group) or "group".
    readonly property bool ccDel: ccSysAsk !== null && !!ccSysAsk.del
    readonly property string ccDelKind: !ccDel ? "" : ccSysAsk.del === "group" ? "group" : ccEdSys(ccSysAsk.set) === "genre" ? "genre" : "tag"
    readonly property string ccDelTitle: !ccDel ? "" : "Delete " + (ccSysAsk.del === "group" ? "the group " + ccEdSetName(ccSysAsk.set) : ccSysAsk.word !== "" ? ccSysAsk.word : "this tag") + "?"
    // The question or a run is on screen (on Tags only what belongs to a tag there).
    readonly property bool ccAskUp: (ccPopTab === 1 || ccPopTab === 2) && !ccEdPicking && !ccEdCopying && ccEdRule === -1
        && (ccSysAsk !== null || (ccSysRun !== null && ccSysRun.done !== true && (ccPopTab === 2 || ccRunTag(ccSysRun))))
    function ccDelOpen(del, k, i) {
        if (!ccEd || ccEdBusy) return
        var word = del === "group" ? ccEdSetName(k) : ccEdWordsText(ccEdRules(k)[i] || {})
        ccEdBusy = true
        ccEdSay("Looking through the comments…", false)
        function show(v) {
            root.ccEdBusy = false
            root.ccEdSay("", false)
            root.ccSysTake(v, false)
        }
        ccRequest("GET", "/deck/sys" + ccEdQ(ccEd.target) + "&set=" + k + "&del=" + del + "&rule=" + i, null, function(txt) { show(JSON.parse(txt)) },
                  function() { show({ set: k, del: del, rule: i, word: word, had: -1, sticks: [], left: 0 }) }, 120000)   // can't be counted: still asks
    }
    // ---- 0.51.0: another symbol or bracket asks whether the tags in the comments change too ----
    // Again the same page, choices and run; ccSysAsk has mark: "tag" (rule, word) or "group", and sym: the new one.
    readonly property bool ccMark: ccSysAsk !== null && !!ccSysAsk.mark
    readonly property string ccMarkTitle: {
        var a = ccSysAsk
        if (!ccMark) return ""
        if (a.mark === "tag") return "Change " + a.pairs[0].from + " to " + a.pairs[0].to + "?"
        return "Change the " + (a.sys === "bracket" ? "brackets" : "symbol") + " of " + ccEdSetName(a.set) + " from " + ccMarkText(ccEdSym(a.set)) + " to " + ccMarkText(a.sym) + "?"
    }
    function ccMarkText(m) { return m === "[" ? "[ ]" : (m === "(" ? "( )" : m) }
    function ccRunTag(u) { return u.del === "tag" || u.mark === "tag" }   // the change is about one tag: it shows on Tags
    // i: the tag's place in the group, -1 the whole group. to: the new tag as it is written, also with another word (1.0.0).
    function ccMarkPick(k, i, m, to) {
        if (!ccEd || ccEdBusy) return
        ccEdBusy = true
        ccEdSay("Looking through the comments…", false)
        ccRequest("GET", "/deck/sys" + ccEdQ(ccEd.target) + "&set=" + k + "&mark=" + (i < 0 ? "group" : "tag") + "&rule=" + i + "&sym=" + encodeURIComponent(m) + (to ? "&to=" + encodeURIComponent(to) : ""), null, function(txt) {
            root.ccEdBusy = false
            root.ccEdSay("", false)
            var v = JSON.parse(txt)
            if (v.had === 0 && v.dropped.length === 0) { root.ccMarkGo(v); return }   // no song has it: nothing to ask about
            if (i >= 0) root.ccEdCloseRule()
            root.ccSysTake(v, false)
        }, function(txt) {
            root.ccEdBusy = false
            root.ccEdSay(root.ccEdErr(txt, "The comments couldn't be read. Try again in a moment."), true)
        }, 120000)
    }
    // Only the settings.
    function ccMarkGo(a) {
        ccSysAsk = null
        if (a.mark === "group") { ccEdSend({ op: "sys", set: a.set, sys: a.sys, sym: a.sym }, ccEdSetName(a.set) + " uses " + ccMarkText(a.sym) + " now."); return }
        var r = ccEdClone(ccEdRules(a.set)), to = a.pairs[0].to
        if (a.rule >= r.length) return
        r[a.rule].words = [ccTagSplit(to).o === "#" ? to.slice(1) : to]
        ccEdSaveRules(r, to + " saved.")
        if (ccEdRule === a.rule && ccEdDraft) { var d = ccEdClone(ccEdDraft); d.words = r[a.rule].words; ccEdDraft = d }
    }
    function ccDelGo(a) {
        ccSysAsk = null
        if (a.del === "group") { ccEdSend({ op: "setRemove", set: a.set }, ccEdSetName(a.set) + " deleted (Undo brings it back).", function() { root.ccEdSet = 0 }); return }
        ccEdRemove(a.rule)
    }
    // An answer of GET /deck/sys goes on screen. again: only another symbol was chosen, the choices made stay.
    function ccSysTake(v, again) {
        var t = {}, st = v.sticks || []
        for (var i = 0; i < st.length; i++) t[st[i].drive] = st[i].ro !== true && (st[i].drive === ccSysHere || st.length === 1)
        if (!again) ccSysBoth = false
        ccSysList = false; ccSysTicks = t
        ccSysAsk = v
    }
    function ccSysGo(k, y, sym) {
        var was = ccSysName(ccEdSys(k))
        ccSysAsk = null
        ccEdSend({ op: "sys", set: k, sys: y, sym: sym }, ccEdSetName(k) + " uses " + ccSysName(y) + " now (Undo brings " + was + " back).")
    }
    // ---- 0.23.0: "Group and tracks", the old tags in the comments change too ----
    property bool ccSysBoth: false        // the question's second choice
    property bool ccSysList: false        // ... and its second page: which sticks
    property var ccSysTicks: ({})
    readonly property bool ccSysCan: ccSysAsk !== null && (ccSysAsk.sticks || []).length > 0
    readonly property bool ccSysNext: ccSysCan && ccSysAsk.sticks.length > 1 && !ccSysList
    readonly property string ccSysHere: ccDrivesShown.length === 1 ? String(ccDrivesShown[0]) : ""   // the stick whose tracks are on screen
    readonly property int ccSysN: {
        var st = ccSysAsk ? ccSysAsk.sticks || [] : [], n = 0
        for (var i = 0; i < st.length; i++) if (ccSysTicks[st[i].drive] === true) n += st[i].n
        return n
    }
    readonly property string ccSysBothWhat: {
        var st = ccSysAsk ? ccSysAsk.sticks || [] : [], n = 0
        for (var i = 0; i < st.length; i++) n += st[i].n
        if (ccDel) {
            var g = ccSysAsk.del === "group", d = (g ? "Its tags are" : "It is") + " also taken out of the comments of " + n + (n === 1 ? " track" : " tracks")
            d += (st.length === 1 ? " on " + st[0].drive : "") + ". The rest of each comment stays." + (st.length > 1 ? " Next: on which sticks." : "")
            if (st.length === 1 && st[0].ro === true) d += " " + st[0].drive + " is read-only right now, so that can't be done."
            if (ccSysAsk.left > 0) d += " " + ccSysAsk.left + (ccSysAsk.left === 1 ? " track keeps" : " tracks keep") + (g ? " its tags" : " it") + " (from rekordbox, or stuck to other text)."
            return d + " Only sticks that are in the deck now."
        }
        if (ccMark && ccSysAsk.mark === "tag") {
            var m = st.length === 0 ? "" : ccSysAsk.pairs[0].from + " becomes " + ccSysAsk.pairs[0].to + " in the comments of " + n + (n === 1 ? " track" : " tracks") + (st.length === 1 ? " on " + st[0].drive + "." : ". Next: on which sticks.")
            if (st.length === 1 && st[0].ro === true) m += " " + st[0].drive + " is read-only right now, so that can't be done."
            if (ccSysAsk.left > 0) m += " " + ccSysAsk.left + (ccSysAsk.left === 1 ? " track keeps " : " tracks keep ") + ccSysAsk.pairs[0].from + " (from rekordbox, or stuck to other text)."
            return m
        }
        var t = st.length > 1 ? "The old tags in your comments are changed too. Next: on which sticks (" + n + " tracks in all)."
                              : (st.length ? "The old tags in the comments of " + n + (n === 1 ? " track" : " tracks") + " on " + st[0].drive + " are changed too." : "")
        if (st.length === 1 && st[0].ro === true) t += " " + st[0].drive + " is read-only right now, so that can't be done."
        if (ccSysAsk && ccSysAsk.left > 0) t += " " + ccSysAsk.left + (ccSysAsk.left === 1 ? " track keeps its" : " tracks keep their") + " old tags (from rekordbox, or a tag that is left out)."
        return t
    }
    readonly property string ccSysUnticked: {
        var st = ccSysAsk ? ccSysAsk.sticks || [] : [], n = 0, ds = []
        for (var i = 0; i < st.length; i++) if (ccSysTicks[st[i].drive] !== true) { n += st[i].n; ds.push(st[i].drive) }
        if (ccDel) return "These sticks share " + (ccSysAsk.del === "group" ? "this group" : "this tag") + "." + (ds.length ? " Not ticked: " + ds.join(", ") + ". " + n + (n === 1 ? " comment there stays as it is." : " comments there stay as they are.") : "")
        return "These sticks share this " + (ccMark && ccSysAsk.mark === "tag" ? "tag" : "group") + "." + (ds.length ? " Not ticked: " + ds.join(", ") + ". " + (n === 1 ? "Its track keeps the old tags and loses its " : "Those " + n + " tracks keep the old tags and lose their ") + (ccSysAsk ? ccEdSetName(ccSysAsk.set) + (ccEdIsIcon(ccSysAsk.set) ? " icon." : " colour.") : "") : "")
    }
    // Cancel: a tag whose symbol was tapped opens again.
    function ccSysNo() {
        var a = ccSysAsk
        ccSysAsk = null
        if (a && a.mark === "tag") ccEdOpenRule(a.rule)
    }
    function ccSysTick(d) { var t = ccEdClone(ccSysTicks); t[d] = t[d] !== true; ccSysTicks = t }
    function ccSysYes() {
        var a = ccSysAsk
        if (!a || !ccEd) return
        if (!(ccSysCan && ccSysBoth)) { if (a.del) ccDelGo(a); else if (a.mark) ccMarkGo(a); else ccSysGo(a.set, a.sys, a.sym); return }
        if (ccSysNext) { ccSysList = true; return }
        var ds = []
        for (var i = 0; i < a.sticks.length; i++) if (ccSysTicks[a.sticks[i].drive] === true) ds.push(a.sticks[i].drive)
        ccSysPost(a.del ? { op: "start", target: ccEd.target, set: a.set, del: a.del, rule: a.rule, word: a.word, drives: ds }
                  : a.mark ? { op: "start", target: ccEd.target, set: a.set, mark: a.mark, rule: a.rule, word: a.word, sys: a.sys, sym: a.sym, to: a.mark === "tag" ? a.pairs[0].to : "", drives: ds }
                        : { op: "start", target: ccEd.target, set: a.set, sys: a.sys, sym: a.sym, drives: ds })
    }
    property var ccSysRun: null           // the change of tags in the comments: running, stopped halfway or done
    property string ccSysRunSeen: ""      // the stopped one the pop-up has already turned to
    readonly property bool ccSysRunning: ccSysRun !== null && ccSysRun.running === true
    readonly property string ccSysRunWhich: !ccSysRun ? "" : ccSysRun.del === "tag" ? String(ccSysRun.word) : "the group " + ccSysRun.name
    readonly property string ccSysRunName: ccSysRun && ccSysRun.del ? "Delete " + ccSysRunWhich : ccSysRun && ccSysRun.what ? String(ccSysRun.what) : ccSysRun ? ccSysRun.name + ", " + ccSysName(ccSysRun.from || "") + " › " + ccSysName(ccSysRun.to || "") : ""
    readonly property string ccSysRunTitle: {
        var u = ccSysRun
        if (!u) return ""
        var n = u.ok + " of " + u.total + (u.total === 1 ? " track" : " tracks")
        if (u.running) return (u.undo ? "Undoing: " : "Changing: ") + n
        return n + (u.undo ? " put back" : " changed")
    }
    readonly property string ccSysRunWhat: {
        var u = ccSysRun
        if (!u) return ""
        var t = ccSysRunName + ". "
        if (u.running) return t + "You can go on playing and close this. Please leave the stick in."
        if (u.why) t += u.why + ". "
        t += u.undo ? "Finish puts back the rest." : "Finish changes the rest" + (u.canUndo ? "; Undo puts back the " + (ccRunTag(u) ? "tag" : "group") + " and the changed comments." : ". Undo isn't possible right now: " + u.name + "'s settings changed since, or their stick isn't here.")
        return t + " Leave it so: nothing more is changed."
    }
    onCcEdChanged: if (ccEd) ccSysRunTake(ccEd.run || null)
    function ccSysRunTake(v) {
        var was = ccSysRun
        ccSysRun = v
        if (ccSysRunning) { ccSysPoll.start(); return }
        ccSysPoll.stop()
        function cap(x) { return x.charAt(0).toUpperCase() + x.slice(1) }
        if (was && v && was.running && was.at === v.at) {   // it has just ended
            var t = ""
            if (v.done) {
                t = v.ok + (v.ok === 1 ? " comment " : " comments ") + (v.undo ? "put back." : "changed.") + (v.left > 0 ? " " + v.left + " left alone (changed meanwhile, or not found)." : "")
                if (v.del) t = v.undo ? cap(ccSysRunWhich) + " is back. " + t : cap(ccSysRunWhich) + " is deleted. " + t
                if (v.ok > 0) t += " Eject the stick and plug it back in before you use it on a computer."
            }
            ccEdSay(t, false)
            if (!ccPop) ccToast(v.done ? t : "Changing tags stopped: " + (v.why || "") + ". See Groups in Track Tags (Control Center).")
            ccFetchConfig()
            ccEdLoad(ccEd ? ccEd.target : undefined)
        }
        // Stopped before the end (also by switching the deck off): the pop-up shows that first, once.
        if (v && v.done !== true && ccPop && ccSysRunSeen !== v.at + "/" + v.ok + v.why) {
            ccSysRunSeen = v.at + "/" + v.ok + v.why
            if (ccPopTab !== 2 && !(ccPopTab === 1 && ccRunTag(v)) && ccEdRule === -1) ccPopTabSet(2)
        }
    }
    function ccSysRunOp(op) {
        var u = ccSysRun
        if (!u) return
        if (op === "undo") {   // what was changed after the switch can't be undone on its own any more
            var keep = [], st = ccEdUndo
            for (var i = 0; i < st.length; i++) {
                if (st[i].run === u.at) break
                keep.push(st[i])
            }
            if (keep.length === st.length) keep = keep.filter(function(e) { return e.target !== u.target })
            ccSysPost({ op: "undo", at: u.at }, function() { root.ccEdUndoSet(keep) })
            return
        }
        ccSysPost({ op: op, at: u.at })
    }
    function ccSysPost(body, after) {
        ccEdBusy = true
        ccRequest("POST", "/deck/sysrun", JSON.stringify(body), function(txt) {
            root.ccEdBusy = false
            var v = JSON.parse(txt).run || null
            root.ccSysAsk = null; root.ccSysOpen = -1
            root.ccEdSay("", false)
            if (body.op === "start" && v) { var u = root.ccEdUndo.slice(-19); u.push({ target: body.target, run: v.at }); root.ccEdUndoSet(u) }
            if (after) after()
            if (v && !v.running && body.op !== "stop" && body.op !== "leave") { v.running = true; root.ccSysRun = v; root.ccSysPoll.restart(); return }   // over already: the next look tells how it ended
            root.ccSysRunTake(v)
            root.ccFetchConfig()
        }, function(txt) {
            root.ccEdBusy = false
            root.ccEdSay(root.ccEdErr(txt, "Nothing was changed: the helper didn't answer."), true)
        }, 120000)
    }
    property alias ccSysPoll: ccSysPollT
    Timer {
        id: ccSysPollT
        interval: 1000; repeat: true
        onTriggered: root.ccRequest("GET", "/deck/sysrun", null, function(txt) { root.ccSysRunTake(JSON.parse(txt).run || null) }, null)
    }
    // ---- 0.23.0: "How do you tag your tracks?", once ----
    // 0.46.0: no song has a tag yet: what the colours should tell, instead of how the tags are written.
    readonly property bool ccAskNone: ccNoTags(ccAsk)
    function ccNoTags(a) { return !!a && !["sym", "bracket", "mytag"].some(function(y) { return a[y] && a[y].n > 0 }) }
    // 0.46.0: how a song gets a tag, on the Tags page: from the first start until a tag is saved or "Got it".
    readonly property bool ccHow: !!ccEd && ccEd.how === true && ccEd.target === "" && !ccPlainSys(ccEdSys(ccEdSet))
    function ccHowDone() {
        var e = {}
        for (var k in ccEd) e[k] = ccEd[k]
        e.how = false; ccEd = e
        ccRequest("POST", "/deck/edit?target=", JSON.stringify({ op: "howDone" }), null, null)
    }
    readonly property var ccAsk: ccEd && ccEd.ask ? ccEd.ask : null
    property string ccAskPick: "sym"
    onCcAskChanged: if (ccAsk && ccPop && ccPopTab === 0) { ccAskPick = ccNoTags(ccAsk) ? "energy" : ccAsk.best || "sym"; ccPopTabSet(6) } else if (!ccAsk && ccPopTab === 6) ccPopTabSet(0)
    function ccAskGo() {
        var y = ccAskPick, n = ccAsk && ccAsk[y] ? (ccAsk[y].top || []).length : 0
        ccPopTabSet(1)
        if (y === "energy" || y === "colours") { ccEdSend({ op: "start", sys: "", starter: y }, "These are the tags to start with. Tap one to change it."); return }
        ccEdSend({ op: "start", sys: y === "sym" ? "" : y }, n > 0 ? "Your most used " + (y === "genre" ? "genres" : "tags") + " have a colour now. Tap one to change it." : (y === "mytag" ? "Add the My Tags you want a colour for." : y === "genre" ? "Your songs have no genre filled in yet. You can type one." : "These are the tags to start with. Tap one to change it."))
    }
    function ccAskLater() { ccPopTabSet(0); ccEdSend({ op: "startLater" }, "You can pick another way of tagging on Groups.") }
    // The group's own symbol: its tags get it too, so that asks first (0.51.0). None that would change: only words typed from now on.
    function ccSysSym(k, m) {
        if (m === ccEdSym(k) || ccEdBusy) return
        var rs = ccEdRules(k)
        for (var i = 0; i < rs.length; i++) if ((rs[i].words || []).some(function(w) { return root.ccTagSplit(w).o !== m })) { ccMarkPick(k, -1, m); return }
        ccEdSend({ op: "sym", set: k, sym: m }, "Words typed without a symbol get " + ccMarkText(m) + ".")
    }
    // The question's lines.
    readonly property string ccSysPairs: {
        var p = ccSysAsk ? ccSysAsk.pairs || [] : [], out = []
        for (var i = 0; i < p.length && i < 12; i++) out.push(p[i].from + " › " + p[i].to)
        return out.join("     ") + (p.length > 12 ? "     and " + (p.length - 12) + " more" : "")
    }
    readonly property string ccSysWhat: {
        var a = ccSysAsk
        if (!a) return ""
        if (a.del) {
            var gr = a.del === "group", ge = ccEdSys(a.set) === "genre", ic = ccEdIsIcon(a.set)
            var d = a.had < 0 ? "The tracks that have it couldn't be counted. " : a.had === 0 ? "No track in the deck now has " + (gr ? "one of its tags. " : "it. ").replace("tags", ge ? "genres" : "tags")
                  : a.had + (a.had === 1 ? " track" : " tracks") + (gr ? (a.had === 1 ? " has" : " have") + (ge ? " one of its genres. " : " one of its tags. ") : (a.had === 1 ? " has" : " have") + " it. ")
            return d + (gr ? "The group" + (ge ? "" : " and its tags") + (ge ? " goes" : " go") : "It goes") + " from Track Tags. " + (ge ? "Your songs" : "Your comments") + " stay as they are. Undo brings " + (gr ? "everything" : "it") + " back."
        }
        if (a.sys === "genre") return ccEdSetName(a.set) + " will look at the genre of your songs, not at tags. What it has now goes away, and " + (ccEdIsIcon(a.set) ? "you give each genre an icon." : "the genres you have most get a colour.") + " Your songs stay as they are, and Undo brings everything back."
        if (ccEdSys(a.set) === "genre") return "The genres go out of " + ccEdSetName(a.set) + ", and it starts empty. Your songs stay as they are, and Undo brings everything back."
        if (a.mark === "tag") {
            var f = a.pairs[0].from, l = "Comments stay as they are."
            if (a.lose > 0) l += " " + a.lose + (a.lose === 1 ? " track" : " tracks") + " with " + f + (a.lose === 1 ? " loses its" : " lose their") + (ccEdIsIcon(a.set) ? " icon." : " colour.")
            if (a.has > 0) l += " " + a.has + (a.has === 1 ? " track already has " : " tracks already have ") + a.pairs[0].to + "."
            return l
        }
        var nm = ccEdSetName(a.set), t = (ccSysCan ? "" : "Only the group changes. ") + "Comments stay as they are."
        if (a.lose > 0) t += " " + a.lose + (a.lose === 1 ? " track" : " tracks") + " tagged the old way " + (a.lose === 1 ? "loses its " : "lose their ") + nm + (ccEdIsIcon(a.set) ? " icon." : " colour.")
        if (a.has > 0) t += " " + a.has + (a.has === 1 ? " track already has" : " tracks already have") + " the new tags."
        if (a.sys === "mytag") t += " My Tags are read-only: the deck shows them but can't write them."
        return t
    }
    // The symbol or bracket of the tag being edited; for a new tag the one picked, else the group's usual one.
    property string ccEdMarkNew: ""
    readonly property string ccEdMark: {
        var w = ccEdDraft && ccEdDraft.words.length ? String(ccEdDraft.words[0]) : ""
        return w !== "" ? ccTagSplit(w).o : (ccEdMarkNew !== "" ? ccEdMarkNew : ccEdSym(ccEdSet))
    }
    function ccEdMarkSet(m) {
        if (m === ccEdMark || !ccEdDraft) return
        if (ccEdDraft.words.length === 0) { ccEdMarkNew = m; return }
        ccEdSetWord(m + ccTagSplit(ccEdDraft.words[0]).t + (m === "[" ? "]" : (m === "(" ? ")" : "")))
    }
    // A typed or picked word as the settings keep it, for group k's system; {err} when it can't be one.
    function ccEdCanon(t) {
        var y = ccEdSys(ccEdSet), w = String(t).replace(/\s+/g, " ").trim()
        if (w === "") return { w: "" }
        if (w.indexOf("/*") >= 0 || w.indexOf("*/") >= 0) return { err: "/* and */ can't be in a tag." }
        if (ccPlainSys(y)) return { w: w }
        if (y === "bracket") {
            var p = ccTagSplit(w), b = p.c !== "" ? p.o : ccEdMark, core = p.c !== "" ? p.t : w
            if (/[\[\]()]/.test(core) || !/[a-z0-9\u00c0-\uffff]/i.test(core)) return { err: "A bracket tag is any text without brackets in it, like [80s]." }
            return { w: b + core + (b === "(" ? ")" : "]") }
        }
        w = w.toLowerCase()
        var m = w.length > 1 && ccTagSymbols.indexOf(w.charAt(0)) >= 0 ? w.charAt(0) : ccEdMark
        while (w !== "" && ccTagSymbols.indexOf(w.charAt(0)) >= 0) w = w.slice(1)
        if (!/^[a-z0-9\u00c0-\u024f+\/]+$/.test(w)) return { err: "Tags with a symbol are one word: letters, digits, + and / only." }
        return { w: m === "#" ? w : m + w }
    }
    function ccEdSay(msg, bad) { ccEdMsg = msg; ccEdMsgBad = !!bad }
    function ccEdErr(txt, fallback) {
        var m = ""
        try { m = (JSON.parse(txt) || {}).error || "" } catch (e) {}
        return m !== "" ? m : fallback
    }
    function ccEdQ(t) { return t === undefined || t === null ? "" : "?target=" + encodeURIComponent(t) }
    // Load the Edit tab for a target (undefined: what the deck shows).
    function ccEdLoad(target) {
        if (ccEdPickTo !== null) target = ccEdPickTo
        var n = ++ccEdAsk
        ccRequest("GET", "/deck/edit" + ccEdQ(target), null, function(txt) {
            var v = JSON.parse(txt)
            if (!v || n !== root.ccEdAsk) return
            if (root.ccEdPickTo !== null) { root.ccEdPickTo = null; root.ccEdPickOn = false; root.ccEdSay("", false) }
            var changed = !root.ccEd || root.ccEd.target !== v.target
            root.ccEd = v
            if (changed) { root.ccSysOpen = -1; root.ccSysAsk = null; root.ccEdSet = 0; root.ccEdRule = -1; root.ccEdDraft = null; root.ccEdCopying = false; root.ccEdSay("", false); root.ccConv = null; if (root.ccConvOpen) root.ccConvPreview() }
            if (root.ccEdSet >= root.ccEdSetN) root.ccEdSet = 0
        }, function(txt) {
            if (n !== root.ccEdAsk) return
            root.ccEdPickTo = null
            if (!root.ccEdMsgBad || root.ccEdMsg === "") root.ccEdSay(root.ccEdErr(txt, "The settings couldn't be loaded. Try again in a moment."), true)   // "Not saved" stays
        }, 35000)
    }
    // Send one change; on success it can be undone (the helper sends what was there before).
    // toTarget: send to another deck or stick than the one shown (Undo of a Copy); the page stays.
    function ccEdSend(body, okMsg, after, isUndo, toTarget) {
        if (!ccEd) return
        var cur = ccEd.target, target = toTarget === undefined ? cur : toTarget
        var where = body.op === "copy" ? body.to : (body.op === "todeck" || body.op === "deck" ? "" : target)
        ccEdBusy = true
        ccRequest("POST", "/deck/edit" + ccEdQ(target), JSON.stringify(body), function(txt) {
            root.ccEdBusy = false
            var v = JSON.parse(txt)
            if (!v) return
            if (!isUndo && v.prev) { var u = root.ccEdUndo.slice(-19); u.push({ target: v.prevTarget !== undefined && v.prevTarget !== null ? v.prevTarget : target, part: v.prev }); root.ccEdUndoSet(u) }
            if (root.ccEdPickTo !== null) {}   // another one was picked meanwhile: its colours are on their way
            else if (target === cur) { root.ccEdAsk++; root.ccEd = v }
            else root.ccEdLoad(cur)
            if (root.ccEdSet >= root.ccEdSetN) root.ccEdSet = root.ccEdSetN - 1
            root.ccEdSay(okMsg + (where === "" ? " Saved on this deck." : " Saved to " + where + "."), false)
            ccEdPrevTimer.restart()
            root.ccFetchConfig()
            if (after) after(v)
        }, function(txt) {
            root.ccEdBusy = false
            root.ccEdPrev = null
            root.ccLkTint = -1; root.ccLkStripe = -1; root.ccLkDragging = false; root.ccLkLive = null; root.ccBarDrag = null
            var why = root.ccEdErr(txt, "Not saved: the helper didn't answer.")
            root.ccEdSay(why, true)
            if (isUndo && isUndo.part && (txt === "" || why.indexOf("isn't plugged in") >= 0)) root.ccEdUndoSet(root.ccEdUndo.concat([isUndo]).slice(-20))   // for when the stick is back
            root.ccEdLoad(cur)
        }, 35000)
    }
    // The live tint stays until the new settings have reached the rows.
    Timer { id: ccEdPrevTimer; interval: 2500; onTriggered: if (!root.ccEdDragging) root.ccEdPrev = null }
    function ccEdClone(x) { return JSON.parse(JSON.stringify(x)) }
    function ccEdSaveRules(rules, msg, after) { ccEdSend({ op: "rules", set: ccEdSet, rules: rules }, msg, after) }
    function ccEdMove(i, d) {
        var r = ccEdClone(ccEdRules(ccEdSet)), j = i + d
        if (j < 0 || j >= r.length) return
        var t = r[i]; r[i] = r[j]; r[j] = t
        ccEdSaveRules(r, "Order changed.")
    }
    function ccEdRemove(i) {
        var r = ccEdClone(ccEdRules(ccEdSet))
        if (i < 0 || i >= r.length) return
        var gone = r.splice(i, 1)[0]
        ccEdSaveRules(r, (ccEdWordsText(gone) || "The tag") + " deleted (Undo brings it back).")
    }
    function ccEdUndoLast() {
        var u = ccEdUndo.slice()
        if (!u.length || !ccEd) return
        var e = u.pop()
        if (e.run !== undefined) {   // a switch with its comments: one Undo for both
            if (ccSysRun && ccSysRun.at === e.run) { ccPopTabSet(ccRunTag(ccSysRun) ? 1 : 2); ccSysRunOp("undo") } else ccEdUndoSet(u)
            return
        }
        ccEdUndoSet(u)
        ccEdRule = -1; ccEdDraft = null
        ccSysOpen = -1; ccSysAsk = null   // groups may have moved
        ccEdSend({ op: "restore", restore: e.part }, "Undone.", null, e, e.target)
    }
    function ccEdAddSet() {
        if (ccEdSetN >= ccMaxSets) return
        ccEdSend({ op: "addSet" }, "Group added.", function(v) { root.ccEdSet = root.ccEdSetN - 1 })
    }
    // One colour (E3). i: a rule's index, -2 a new colour.
    function ccEdOpenRule(i) {
        var r = ccEdRules(ccEdSet)
        if (i >= 0 && i < r.length) ccEdDraft = ccEdClone(r[i])
        else {
            // a new colour starts with the first preset this set doesn't use yet
            var used = {}, c = "#" + ccPresets[0].hex
            for (var j = 0; j < r.length; j++) used[String(r[j].color).toLowerCase()] = true
            for (var p = 0; p < ccPresets.length; p++) if (!used["#" + ccPresets[p].hex]) { c = "#" + ccPresets[p].hex; break }
            ccEdDraft = { words: [], color: c }
            i = -2
        }
        ccEdRule = i
        ccEdMarkNew = ""
        ccEdTintPick = false
        ccEdTakeHsl(ccEdDraft.color)
        ccEdSay(i === -2 ? "Pick or type a " + (ccEdSys(ccEdSet) === "genre" ? "genre" : "tag") + ", then a colour." : "", false)
    }
    function ccEdCloseRule() {
        ccEdRule = -1; ccEdDraft = null; ccEdPrev = null; ccEdIconPick = false; ccEdTintPick = false
    }
    // 0.21.0: an icon group's rule gets an icon from the picker. Picking one sets the rule's colour to
    // the icon's own colour, unless the colour was changed from the old icon's (then it stays).
    property bool ccEdIconPick: false
    property var ccRecentIcons: ccConfig.recentIcons || []
    function ccIconUsed(id) {
        ccRequest("POST", "/deck/recent", JSON.stringify({ icon: id }), function(txt) {
            try { var v = JSON.parse(txt) || {}; if (v.recentIcons) root.ccRecentIcons = v.recentIcons } catch (e) {}
        }, function() {})
    }
    function ccEdPickIcon(id) {
        if (!ccEdDraft || id === "") return
        var d = ccEdClone(ccEdDraft), old = String(d.icon || "")
        var mine = old !== "" && String(d.color).toLowerCase() !== "#" + ccIconHex(old)
        if (!mine) d.color = "#" + ccIconHex(id)
        d.icon = id
        ccEdDraft = d
        ccEdTakeHsl(d.color)
        ccEdIconPick = false
        ccIconUsed(id)
        if (ccEdRule < 0) { ccEdSay(d.words.length ? "" : "Pick or type a tag to save this icon.", false); return }
        var r = ccEdClone(ccEdRules(ccEdSet))
        if (ccEdRule >= r.length) return
        r[ccEdRule].icon = id; r[ccEdRule].color = d.color
        ccEdSaveRules(r, ccIconName(id) + " saved.")
    }
    function ccEdTypeLetter() {
        ccType({ title: "Letter badge", label: "Letter or digit", text: "", placeholder: "A", max: 1,
                 done: function(t) {
                     var c = String(t).trim().toUpperCase()
                     if (!/^[A-Z0-9]$/.test(c)) { root.ccEdSay("A letter badge holds one letter or digit.", true); return }
                     root.ccEdPickIcon("l:" + c)
                 } })
    }
    // A word for the colour: from the #tags in use, or typed. A new colour is saved once it has one.
    function ccEdSetWord(w) {
        var cw = ccEdCanon(w)
        if (cw.err) { ccEdSay(cw.err, true); return }
        w = cw.w
        if (w === "") return
        var tx = ccTagText(w, ccEdSys(ccEdSet))
        var r = ccEdClone(ccEdRules(ccEdSet))
        for (var j = 0; j < r.length; j++) {
            if (j === ccEdRule) continue
            var ws = r[j].words || []
            for (var q = 0; q < ws.length; q++) if (String(ws[q]).toLowerCase() === w.toLowerCase()) { ccEdSay(tx + " already has a colour in this group.", true); return }
        }
        var d = ccEdClone(ccEdDraft)
        // 0.51.0 another symbol, 1.0.0 also another word: the tracks that have the tag may have to change too
        if (ccEdRule >= 0 && d.words.length && !ccPlainSys(ccEdSys(ccEdSet)) && ccEdWordsText(d).toLowerCase() !== tx.toLowerCase()) {
            ccMarkPick(ccEdSet, ccEdRule, ccTagSplit(w).o, tx)
            return
        }
        d.words = [w]   // 0.19.0: one word per colour
        ccEdDraft = d
        if (ccEdRule >= 0) { r[ccEdRule] = d; ccEdSaveRules(r, tx + " saved.") }
        else {
            r.push(d)
            var at = r.length - 1
            ccEdSaveRules(r, tx + " added.", function(v) { if (root.ccEdRule === -2) root.ccEdRule = at })
        }
    }
    function ccEdTypeWord() {
        var y = ccEdSys(ccEdSet)
        ccType({ title: y === "mytag" ? "rekordbox My Tag" : (y === "genre" ? "Genre" : "Tag"), label: y === "genre" ? "Genre" : "Tag", text: ccEdDraft && ccEdDraft.words.length ? ccEdDraft.words[0] : "", placeholder: y === "mytag" ? "Warm up" : y === "genre" ? "House" : (y === "bracket" ? "80s" : "peak"), max: 64, tags: true,
                 done: function(t) { root.ccEdSetWord(t) } })
    }
    // 0.21.5: an icon group's rule has a second colour, its row tint. ccEdTintPick: the presets and
    // sliders change that one instead of the icon's colour.
    property bool ccEdTintPick: false
    readonly property string ccEdCurHex: !ccEdDraft ? "" : (ccEdTintPick ? String(ccEdDraft.tint || "") : String(ccEdDraft.color))
    function ccEdTintMode(on) {
        ccEdTintPick = on && ccEdIsIcon(ccEdSet)
        if (ccEdDraft) ccEdTakeHsl(ccEdTintPick && ccEdDraft.tint ? ccEdDraft.tint : ccEdDraft.color)
    }
    function ccEdSetTint(hex) {
        if (!ccEdDraft) return
        hex = String(hex || "").toLowerCase()
        var d = ccEdClone(ccEdDraft)
        if (hex !== "") d.tint = hex; else delete d.tint
        ccEdDraft = d
        if (hex !== "") ccEdTakeHsl(hex)
        if (ccEdRule < 0) { ccEdSay(d.words.length ? "" : "Pick or type a tag to save this icon.", false); return }
        var r = ccEdClone(ccEdRules(ccEdSet))
        if (ccEdRule >= r.length) return
        var from = String(r[ccEdRule].tint || "").replace("#", "").toLowerCase()
        if (from !== "" && hex !== "") ccEdPrev = { key: ccEdLookKey(ccEd.target), set: ccEdSet, from: from, to: hex.replace("#", ""), tint: true }
        if (hex !== "") r[ccEdRule].tint = hex; else delete r[ccEdRule].tint
        ccEdSaveRules(r, hex !== "" ? "Row tint saved." : "No row tint for this icon.")
    }
    function ccEdPickColour(hex) {
        if (!ccEdDraft) return
        if (ccEdTintPick) { ccEdSetTint(hex); return }
        hex = String(hex).toLowerCase()
        var d = ccEdClone(ccEdDraft)
        d.color = hex
        ccEdDraft = d
        ccEdTakeHsl(hex)
        if (ccEdRule < 0) { ccEdSay(d.words.length ? "" : "Pick or type a " + (ccEdSys(ccEdSet) === "genre" ? "genre" : "tag") + " to save this.", false); return }
        var r = ccEdClone(ccEdRules(ccEdSet))
        if (ccEdRule >= r.length) return
        var from = String(r[ccEdRule].color).replace("#", "").toLowerCase()
        ccEdPrev = { key: ccEdLookKey(ccEd.target), set: ccEdSet, from: from, to: hex.replace("#", "") }
        r[ccEdRule].color = hex
        ccEdSaveRules(r, (ccEdIsIcon(ccEdSet) ? "Icon saved." : ccEdSys(ccEdSet) === "genre" ? "Genre saved." : "Tag saved."))
    }
    // A slider moved (k 0 hue, 1 saturation, 2 lightness; v 0-1): the tint follows live, saved on release.
    function ccEdSlide(k, v, release) {
        if (!ccEdDraft) return
        if (k === 0) ccEdH = v * 360; else if (k === 1) ccEdS = v; else ccEdL = v
        var hex = ccHslHex(ccEdH, ccEdS, ccEdL), d = ccEdClone(ccEdDraft), tp = ccEdTintPick
        if (tp) d.tint = hex; else d.color = hex
        ccEdDraft = d
        if (ccEdRule >= 0) {
            var r = ccEdRules(ccEdSet)
            var from = ccEdRule < r.length ? String((tp ? r[ccEdRule].tint : r[ccEdRule].color) || "").replace("#", "").toLowerCase() : ""
            if (from !== "") ccEdPrev = { key: ccEdLookKey(ccEd.target), set: ccEdSet, from: from, to: hex.replace("#", ""), tint: tp }
        }
        ccEdDragging = !release
        if (!release) return
        if (ccEdRule < 0) { ccEdSay(d.words.length ? "" : "Pick or type a " + (ccEdSys(ccEdSet) === "genre" ? "genre" : "tag") + " to save this.", false); return }
        var rr = ccEdClone(ccEdRules(ccEdSet))
        if (ccEdRule >= rr.length || String((tp ? rr[ccEdRule].tint : rr[ccEdRule].color) || "").toLowerCase() === hex) return
        if (tp) rr[ccEdRule].tint = hex; else rr[ccEdRule].color = hex
        ccEdSaveRules(rr, tp ? "Row tint saved." : (ccEdIsIcon(ccEdSet) ? "Icon saved." : ccEdSys(ccEdSet) === "genre" ? "Genre saved." : "Tag saved."))
    }
    // The look whose rows a target colours (see ccLookFor), for the live tint.
    function ccEdLookKey(t) {
        var src = ccStr(ccConfig.source), l = ccLooksIn
        if (t === src) return "*"
        if (l && l[t] !== undefined) return "d:" + t
        if (src === "") return "*"
        return l && l[""] !== undefined ? "d:" : "*"
    }
    function ccEdTakeHsl(hex) { var c = ccHslOf(hex, ccEdH); if (c) { ccEdH = c[0]; ccEdS = c[1]; ccEdL = c[2] } }
    // "#rrggbb" as [hue 0-360, saturation, lightness]; a grey has no hue: hue0. null: not a colour.
    function ccHslOf(hex, hue0) {
        var h = String(hex).replace("#", "")
        var r = parseInt(h.slice(0, 2), 16) / 255, g = parseInt(h.slice(2, 4), 16) / 255, b = parseInt(h.slice(4, 6), 16) / 255
        if (isNaN(r + g + b)) return null
        var mx = Math.max(r, g, b), mn = Math.min(r, g, b), l = (mx + mn) / 2, s = 0, hu = hue0
        if (mx !== mn) {
            var d = mx - mn
            s = l > 0.5 ? d / (2 - mx - mn) : d / (mx + mn)
            hu = mx === r ? ((g - b) / d + (g < b ? 6 : 0)) : (mx === g ? (b - r) / d + 2 : (r - g) / d + 4)
            hu *= 60
        }
        return [hu, s, l]
    }
    function ccHslHex(h, s, l) {
        h = ((h % 360) + 360) % 360 / 360
        function f(p, q, t) {
            if (t < 0) t += 1
            if (t > 1) t -= 1
            if (t < 1 / 6) return p + (q - p) * 6 * t
            if (t < 1 / 2) return q
            if (t < 2 / 3) return p + (q - p) * (2 / 3 - t) * 6
            return p
        }
        var r, g, b
        if (s === 0) r = g = b = l
        else {
            var q = l < 0.5 ? l * (1 + s) : l + s - l * s, p = 2 * l - q
            r = f(p, q, h + 1 / 3); g = f(p, q, h); b = f(p, q, h - 1 / 3)
        }
        function x(v) { return ("0" + Math.round(Math.max(0, Math.min(1, v)) * 255).toString(16)).slice(-2) }
        return "#" + x(r) + x(g) + x(b)
    }

    // ---------------------------------------------------------------- Typing (0.18.0)
    // As EngineX does for Track Info: Engine's own text dialog (TextInputDialog through the app's
    // openDialogComponent), so it types like the rest of Engine. If that dialog can't be made or no
    // keyboard comes up with it, our own text field in the pop-up: focused, it should bring up Engine's
    // own keyboard (Qt Virtual Keyboard, style "EngineOS"). If that doesn't show, our own Qt Virtual
    // Keyboard panel (the same keyboard and style); only if that fails too, a keyboard drawn to Engine's
    // layout. What worked is remembered until the mod restarts, and Diagnostics reports it (keyboard).
    property var ccTypeReq: null          // {title, label, text, placeholder, max, tags, done(text)}, 0.25.0 also ink, extra {label, tapped()}: a button more
    property string ccTypeMode: ""        // "" not typing, "dialog" Engine's dialog, "field" our field
    property var ccTypeDlg: null
    property Item ccTypeFieldIt: null
    property Item ccKbdHostIt: null
    property Item ccKbdPanel: null
    property bool ccKbdDrawn: false
    property string ccKbd: ""             // what typed last: dialog, engine, panel, drawn
    property bool ccKbdNoDialog: false    // Engine's dialog gave no keyboard: skip it until restart
    property bool ccKbdNoPanel: false
    property var ccKbdLog: []
    property string ccKbdLayer: "abc"     // drawn keyboard: abc or sym
    property bool ccKbdShift: false
    property double ccTypeAt: 0
    function ccKbdNote(m) { var l = ccKbdLog.slice(-11); l.push(m); ccKbdLog = l }
    // The tags offered below the typing field: the request's own (Tag converter), else those for the group being edited.
    readonly property var ccTypePicks: ccTypeReq && ccTypeReq.picks ? ccTypeReq.picks : ccEdTagPicks
    function ccTypePickText(w) { return ccTagText(w, ccTypeReq && ccTypeReq.picks ? "" : ccEdSys(ccEdSet)) }
    function ccType(req) {
        ccTypeReq = req
        ccTypeAt = Date.now()
        if (!ccKbdNoDialog && ccTypeDialog(req)) return
        ccTypeField()
    }
    function ccTypeDone(text) {
        var req = ccTypeReq
        ccTypeEnd()
        if (req && req.done) { try { req.done(String(text)) } catch (e) {} }
    }
    function ccTypeEnd() {
        var d = ccTypeDlg
        ccTypeDlg = null
        ccTypeMode = ""
        ccTypeReq = null
        ccKbdDrawn = false
        ccKbdShift = false; ccKbdLayer = "abc"
        ccKbdTimer.stop(); ccDlgTimer.stop()
        try { if (ccTypeFieldIt) ccTypeFieldIt.focus = false } catch (e) {}
        try { Qt.inputMethod.hide() } catch (e) {}
        try { if (ccKbdPanel) ccKbdPanel.destroy() } catch (e) {}
        ccKbdPanel = null
        if (d) { try { if (typeof d.close === "function") d.close() } catch (e) {} try { d.destroy() } catch (e) {} }
        if (ccTypeAlone) { ccTypeAlone = false; ccColoursClose() }
    }
    // ---- 1. Engine's own text dialog ----
    function ccAppRoot() {
        var p = root.parent
        while (p) {
            try { if (typeof p.openDialogComponent === "function") return p } catch (e) {}
            p = p.parent
        }
        return null
    }
    property var ccDlgComp: null
    function ccDialogComp() {
        if (ccDlgComp) return ccDlgComp
        var urls = [Qt.resolvedUrl("../../../Items/MessageBoxes/TextInputDialog.qml"), "qrc:/Skins/Embedded/Items/MessageBoxes/TextInputDialog.qml"]
        for (var i = 0; i < urls.length; i++) {
            try {
                var c = Qt.createComponent(urls[i])
                if (c && c.status === Component.Ready) { ccDlgComp = c; ccKbdNote("dialog: " + urls[i]); return c }
                if (c) ccKbdNote("dialog: " + urls[i] + " " + String(c.errorString()).slice(0, 120))
            } catch (e) { ccKbdNote("dialog: " + String(e).slice(0, 120)) }
        }
        return null
    }
    // Items with a text field set (field.title) under it: the dialogs on screen.
    function ccDialogsIn(it, depth, out) {
        if (!it || depth > 4) return out
        try { if (it !== root && it.field !== undefined && it.field !== null && it.field.title !== undefined) out.push(it) } catch (e) {}
        var ch = []
        try { ch = it.children || [] } catch (e) {}
        for (var i = 0; i < ch.length; i++) ccDialogsIn(ch[i], depth + 1, out)
        return out
    }
    function ccTypeDialog(req) {
        var app = ccAppRoot()
        if (!app) { ccKbdNote("dialog: no openDialogComponent above the clock"); return false }
        var comp = ccDialogComp()
        if (!comp) return false
        var before = ccDialogsIn(app, 0, [])
        var dlg = null
        try {
            var r = app.openDialogComponent(comp)
            if (r && typeof r === "object" && r.field !== undefined) dlg = r
        } catch (e) { ccKbdNote("dialog: openDialogComponent " + String(e).slice(0, 120)) }
        if (!dlg) {
            var now = ccDialogsIn(app, 0, [])
            for (var i = 0; i < now.length; i++) if (before.indexOf(now[i]) < 0) dlg = now[i]
        }
        if (!dlg) {
            try {
                dlg = comp.createObject(app.foreground || app)
                if (dlg && typeof dlg.open === "function") dlg.open()
            } catch (e) { dlg = null; ccKbdNote("dialog: create " + String(e).slice(0, 120)) }
        }
        if (!dlg || dlg.field === undefined || dlg.field === null) {
            try { if (dlg) dlg.destroy() } catch (e) {}
            ccKbdNote("dialog: no dialog")
            return false
        }
        try {
            var f = dlg.field
            f.title = req.title || ""
            f.label = req.label || ""
            f.text = req.text || ""
            f.placeholder = req.placeholder || ""
            try { f.doneButtonTitle = "Done"; f.cancelButtonTitle = "Cancel" } catch (e2) {}
        } catch (e) { ccKbdNote("dialog: field " + String(e).slice(0, 120)) }
        try {
            dlg.done.connect(function(t) {
                if (root.ccTypeDlg !== dlg) return
                root.ccKbd = "dialog"
                root.ccTypeDone(t)
            })
        } catch (e) { ccKbdNote("dialog: no done signal"); try { dlg.destroy() } catch (e3) {} return false }
        try { if (dlg.cancelled) dlg.cancelled.connect(function() { if (root.ccTypeDlg === dlg) root.ccTypeEnd() }) } catch (e) {}
        ccTypeDlg = dlg
        ccTypeMode = "dialog"
        ccDlgSeen = false
        ccDlgTries = 0
        ccDlgTimer.restart()
        ccKbdNote("dialog: opened")
        return true
    }
    property bool ccDlgSeen: false        // a keyboard showed while the dialog was up
    property int ccDlgTries: 0
    // Watches the dialog: closed by itself (cancel) ends typing; no keyboard after a few seconds: try to
    // focus its field, then give up on it (closed, remembered) and use our own field instead.
    Timer {
        id: ccDlgTimer
        interval: 500; repeat: true
        onTriggered: {
            var d = root.ccTypeDlg
            if (root.ccTypeMode !== "dialog") { stop(); return }
            var alive = false
            try { alive = !!d && d.visible !== false && d.width !== undefined } catch (e) { alive = false }
            if (!alive) { root.ccKbdNote("dialog: closed"); root.ccTypeEnd(); return }
            var vis = false
            try { vis = Qt.inputMethod.visible } catch (e) {}
            if (vis) { root.ccDlgSeen = true; root.ccKbd = "dialog"; return }
            if (root.ccDlgSeen) return
            root.ccDlgTries++
            if (root.ccDlgTries === 5) {
                try {
                    var inp = root.ccFindNamed(d, "EmbeddedTextInput", 0)
                    if (inp) inp.forceActiveFocus()
                    Qt.inputMethod.show()
                } catch (e) {}
            }
            if (root.ccDlgTries >= 9) {
                root.ccKbdNote("dialog: no keyboard after 4.5 s, using our own field")
                root.ccKbdNoDialog = true
                var req = root.ccTypeReq
                root.ccTypeDlg = null
                try { if (typeof d.close === "function") d.close() } catch (e) {}
                try { d.destroy() } catch (e) {}
                root.ccTypeMode = ""
                root.ccTypeReq = req
                root.ccTypeField()
            }
        }
    }
    function ccFindNamed(it, name, depth) {
        if (!it || depth > 12) return null
        try { if (it.objectName === name) return it } catch (e) {}
        var ch = []
        try { ch = it.children || [] } catch (e) {}
        for (var i = 0; i < ch.length; i++) { var f = ccFindNamed(ch[i], name, depth + 1); if (f) return f }
        return null
    }
    // ---- 2-4. our own field: Engine's keyboard, else our Qt keyboard panel, else the drawn keyboard ----
    property bool ccTypeAlone: false      // 0.24.0: the pop-up is only up for its text field (typing from Track Info)
    function ccTypeField() {
        if (!ccPop) { ccTypeAlone = true; ccColoursOpen() }
        ccTypeMode = "field"
        ccKbdShift = false; ccKbdLayer = "abc"
        Qt.callLater(function() {
            var f = root.ccTypeFieldIt
            if (!f || root.ccTypeMode !== "field") return
            f.text = root.ccTypeReq ? String(root.ccTypeReq.text || "") : ""
            f.cursorPosition = f.text.length
            f.forceActiveFocus()
            root.ccKbdShow()
        })
    }
    property int ccKbdStep: 0
    function ccKbdShow() {
        if (ccTypeMode !== "field") return
        if (ccKbd === "drawn" || ccKbdDrawn) { ccKbdDrawn = true; return }
        try { Qt.inputMethod.show() } catch (e) {}
        ccKbdStep = 0
        ccKbdTimer.restart()
    }
    Timer {
        id: ccKbdTimer
        interval: 900
        onTriggered: {
            if (root.ccTypeMode !== "field") return
            var vis = false
            try { vis = Qt.inputMethod.visible } catch (e) {}
            var pnl = root.ccKbdPanel, act = false
            try { act = !!pnl && pnl.active === true } catch (e) {}
            if (root.ccKbdStep === 0) {
                if (vis) { root.ccKbd = "engine"; root.ccKbdNote("engine: keyboard up"); return }
                if (!root.ccKbdNoPanel && root.ccKbdMakePanel()) { root.ccKbdStep = 1; restart(); return }
            } else if (act || vis) { root.ccKbd = "panel"; root.ccKbdNote("panel: keyboard up"); return }
            if (pnl) { try { pnl.destroy() } catch (e) {} root.ccKbdPanel = null; root.ccKbdNoPanel = true; root.ccKbdNote("panel: not active") }
            root.ccKbd = "drawn"
            root.ccKbdNote("drawn keyboard")
            root.ccKbdDrawn = true
        }
    }
    function ccKbdMakePanel() {
        var host = ccKbdHostIt
        if (!host) return false
        var srcs = ["import QtQuick; import QtQuick.VirtualKeyboard; InputPanel { width: parent.width; anchors.bottom: parent.bottom }",
                    "import QtQuick 2.12; import QtQuick.VirtualKeyboard 2.4; InputPanel { width: parent.width; anchors.bottom: parent.bottom }"]
        for (var i = 0; i < srcs.length; i++) {
            try {
                ccKbdPanel = Qt.createQmlObject(srcs[i], host, "ccKbdPanel")
                if (ccKbdPanel) { ccKbdNote("panel: made"); return true }
            } catch (e) { ccKbdNote("panel: " + String(e).slice(0, 120)) }
        }
        ccKbdNoPanel = true
        return false
    }
    // The drawn keyboard: Engine 5.4.0's layout (rows and key widths from its layout file).
    function ccKbdRows(layer, shift) {
        function L(s) { var o = []; for (var i = 0; i < s.length; i++) { var c = shift ? s[i].toUpperCase() : s[i]; o.push({ k: c, v: c, w: 154, sp: false }) } return o }
        function K(k, v, w, sp) { return { k: k, v: v, w: w, sp: !!sp } }
        if (layer === "sym") return [
            L("1234567890").concat([K("⌫", "bs", 154, true)]),
            [K("", "", 77)].concat(L("#@&-_+/()"), [K("Enter", "enter", 283, true)]),
            L("=*!?:;\",.%"),
            [K("ABC", "abc", 217, true), K("", " ", 1018), K("'", "'", 154), K("⌄", "hide", 204, true)]]
        return [
            L("qwertyuiop").concat([K("⌫", "bs", 154, true)]),
            [K("", "", 77)].concat(L("asdfghjkl"), [K("Enter", "enter", 283, true)]),
            [K("⇧", "shift", 154, true)].concat(L("zxcvbnm"), L(",."), [K("⇧", "shift", 204, true)]),
            [K("&123", "sym", 217, true), K("", " ", 1018), K("'", "'", 154), K("⌄", "hide", 204, true)]]
    }
    function ccKbdKey(v) {
        var f = ccTypeFieldIt
        if (!f) return
        if (v === "shift") { ccKbdShift = !ccKbdShift; return }
        if (v === "sym" || v === "abc") { ccKbdLayer = v; return }
        if (v === "hide") { ccKbdDrawn = false; return }
        if (v === "enter") { ccTypeDone(f.text); return }
        if (v === "bs") {
            if (f.selectedText !== "") f.remove(f.selectionStart, f.selectionEnd)
            else if (f.cursorPosition > 0) f.remove(f.cursorPosition - 1, f.cursorPosition)
            return
        }
        if (f.selectedText !== "") f.remove(f.selectionStart, f.selectionEnd)
        if (f.text.length < f.maximumLength) f.insert(f.cursorPosition, v)
        if (ccKbdShift) ccKbdShift = false
    }
    // ---------------------------------------------------------------- Song pairs (0.24.0): the clock's part
    // The helper keeps the pairs (pairs.go). Here: telling it what plays (the last 5 songs, and which songs in the track
    // list get the white mark), and song 1 while song 2 is being looked for in the track list.
    property double ccPairRev: -1         // the helper's: the marks may have changed
    property var ccPairPick: null         // song 1, picked in Track Info
    property var ccPairMarks: ({})        // row file (lower case) -> [{deck, both, icon, color}]
    property int ccPairMarksRev: 0
    property string ccPlaySig: ""
    property bool ccPlayBusy: false
    property bool ccPlayAgain: false
    property int ccPlayLooks: 0           // looks for play states that aren't there yet
    onCcPairRevChanged: { ccPlaySig = ""; ccPlayKick() }
    onCcPairPickChanged: ccPickLines()
    function ccPlayKick() { if (!ccDying && !ccIdle) ccPlayTimer.restart() }
    Timer { id: ccPlayTimer; interval: 200; onTriggered: root.ccPlayTick() }
    // A deck's play state; its signals start ccPlayTick. ok: it can be listened to.
    function ccPlaying(n) {
        var key = "/Engine/Deck" + n + "/PlayState", c = ccPropCache[key], now = Date.now()
        if (c === undefined || (c.p === null && now - c.t > 10000)) {
            var p = null
            try { p = Planck.getProperty(key) } catch (e) {}
            c = { p: p || null, t: now, on: p ? ccListenProp(p, ccPlayKick) : false }
            ccPropCache[key] = c
        }
        try {
            var t = c.p ? c.p.translator : null
            return { ok: c.on, on: !!t && !!(t.state !== undefined ? t.state : t.value) }
        } catch (e2) { return { ok: c.on, on: false } }
    }
    function ccPlayTick() {
        if (ccDying || ccIdle || ccRev < 0) return
        if (ccPlayBusy) { ccPlayAgain = true; return }
        var out = ccPlayNow(), sig = JSON.stringify(out)
        if (sig === ccPlaySig) return
        ccPlayBusy = true
        ccPlaySig = sig
        ccRequest("POST", "/deck/pairs", JSON.stringify({ op: "play", decks: out }), function(txt) {
            root.ccPlayBusy = false
            if (root.ccPlayAgain) { root.ccPlayAgain = false; root.ccPlayKick() }
            var v = JSON.parse(txt) || {}, m = v.marks || {}
            if (JSON.stringify(m) !== JSON.stringify(root.ccPairMarks)) { root.ccPairMarks = m; root.ccPairMarksRev++ }
        }, function() { root.ccPlayBusy = false; root.ccPlaySig = "" })
    }
    // What is on the decks and which of them play.
    function ccPlayNow() {
        var l = ccDeckInfo(), out = [], miss = false
        for (var n = 1; n <= 4; n++) {
            var s = ccPlaying(n)
            if (!s.ok) miss = true
            for (var i = 0; i < l.length; i++) if (l[i].deck === n) out.push({ deck: n, path: l[i].path, uri: l[i].uri, title: l[i].title, artist: l[i].artist, playing: s.on })
        }
        if (miss && ccPlayLooks < 8) { ccPlayLooks++; ccPlayRetry.restart() }   // Engine makes them while it starts
        return out
    }
    Timer { id: ccPlayRetry; interval: 11000; onTriggered: root.ccPlayTick() }
    // The rows selected in the track lists, the list on screen first.
    function ccPairSel() {
        var l = ccCurrentRows()
        l.sort(function(x, y) { return (y.shown ? 1 : 0) - (x.shown ? 1 : 0) })
        return l.slice(0, 4).map(function(x) { return { path: x.path, uri: x.uri } })
    }
    function ccPairClock(ms) {
        var t = ""
        try { t = new Date(Number(ms)).toLocaleTimeString(Qt.locale(), clock.timeFormat) } catch (e) {}
        return t
    }
    // The pair's page was left: what was changed is written now; what went wrong is said on the screen.
    function ccPairDone(drive) {
        ccRequest("POST", "/deck/pairs", JSON.stringify({ op: "done", drive: drive }), null, function(txt) {
            var e = ""
            try { e = String((JSON.parse(txt) || {}).error || "") } catch (x) {}
            if (e !== "") root.ccToast("Pair not in the comments yet: " + e)
        }, 35000)
    }
    function ccPairPickEnd() {
        ccPairPick = null
        ccRequest("POST", "/deck/pairs", JSON.stringify({ op: "pick" }), null, null)
    }
    // While song 2 is looked for: a line at the bottom of every track list we know. It sits in the list itself, so
    // whatever Engine shows over the list (Track Info, the deck view) covers it too.
    function ccPickLines() {
        if (!ccPairPick || ccIdle) return
        for (var i = 0; i < ccHosts.length; i++) {
            try {
                var v = ccHosts[i].parent, has = false
                for (var up = 0; v && v.parent && up < 3 && v.contentY === undefined; up++) v = v.parent
                if (!v || v.contentY === undefined) v = ccHosts[i].parent
                var k = v ? v.children : []
                for (var j = 0; j < k.length; j++) if (k[j] && k[j].objectName === "ccPickLine" && k[j].ownRoot === root) has = true
                if (v && !has) ccPickLineC.createObject(v, { parent: v })
            } catch (e) {}
        }
    }
    onCcHostsChanged: if (ccPairPick) ccPickLines()
    Component {
        id: ccPickLineC
        Rectangle {
            objectName: "ccPickLine"
            readonly property Item ownRoot: root
            visible: root.ccPairPick !== null && parent && parent.width > 200
            z: 2000
            anchors { bottom: parent ? parent.bottom : undefined; bottomMargin: 14; horizontalCenter: parent ? parent.horizontalCenter : undefined }
            width: parent ? Math.min(parent.width - 40, 950) : 0; height: 68; radius: 10
            color: "#f51c2a40"; border.width: 2; border.color: "#ffffff"
            MouseArea { anchors.fill: parent }   // a tap on the line doesn't pick the row behind it
            CcNum { x: 18; anchors.verticalCenter: parent.verticalCenter; r: root; n: 1 }
            Text { id: plT; x: 66; anchors.verticalCenter: parent.verticalCenter; width: Math.min(implicitWidth, (parent.width - 66 - 120) * 0.55); elide: Text.ElideRight; textFormat: Text.PlainText; text: root.ccPairPick ? String(root.ccPairPick.title || "") : ""; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoText }
            Text { anchors.left: plT.right; anchors.leftMargin: 16; anchors.right: plC.left; anchors.verticalCenter: parent.verticalCenter; elide: Text.ElideRight; text: "Now open Track Info on song 2 and tap Tags"; font.family: root.ccEoFont; font.pixelSize: 19; color: root.ccEoLabel }
            Item {
                id: plC
                objectName: "ccPickCancel"
                anchors.right: parent.right; width: 120; height: parent.height
                Text { anchors.centerIn: parent; text: "Cancel"; font.family: root.ccEoFont; font.pixelSize: 20; font.bold: true; color: root.ccEoText }
                MouseArea { anchors.fill: parent; onClicked: root.ccPairPickEnd() }
            }
        }
    }
    // ---------------------------------------------------------------- Toasts (0.16.0)
    // A short note at the top of the screen that takes no touches: a stick's colours loaded, a set
    // hidden or shown. In the same layer as the Colours pop-up, turned the way the clock reads.
    property string ccToastMsg: ""
    property Item ccToastIt: null
    property real ccToastTurn: 0
    function ccToast(msg) {
        ccToastMsg = msg
        ccToastTimer.restart()
        if (ccToastIt) return
        var top = ccPopHost()
        ccToastTurn = ccTurnIn(top)
        try { ccToastIt = ccToastC.createObject(top) } catch (e) { ccToastIt = null }
    }
    Timer { id: ccToastTimer; interval: 3500; onTriggered: root.ccToastMsg = "" }
    Component {
        id: ccToastC
        Item {
            id: tst
            objectName: "ccToastHost"
            anchors.fill: parent
            z: 3100
            enabled: false
            visible: root.ccToastMsg !== ""
            Item {   // the screen as read: turned with the clock, centred on the host
                readonly property bool side: Math.abs(root.ccToastTurn % 180) === 90
                anchors.centerIn: parent
                width: side ? tst.height : tst.width
                height: side ? tst.width : tst.height
                rotation: root.ccToastTurn
                Rectangle {
                    objectName: "ccToast"
                    anchors.horizontalCenter: parent.horizontalCenter
                    y: 70
                    width: ttext.width + 40; height: 52; radius: 26
                    color: "#e6202024"
                    border.width: 1; border.color: "#6a6a70"
                    Text { id: ttext; objectName: "ccToastText"; anchors.centerIn: parent; text: root.ccToastMsg; font.pixelSize: 20; color: "#ffffff" }
                }
            }
        }
    }
    // A stick's colours appeared (plugged in, or its file was made): say so.
    property var ccLooksSeen: null
    function ccLooksToast() {
        var l = ccLooksIn, seen = ccLooksSeen, now = {}, msg = []
        if (l) for (var k in l) if (k !== "") {
            now[k] = true
            if (seen !== null && !seen[k]) {
                var n = (ccLookMap[k] || {}).setN || 1
                msg.push(ccLookName(k) + (k.slice(0, 4) === "net:" ? ": settings loaded" : " settings loaded") + (n > 1 ? " (" + n + " groups)" : ""))
            }
        }
        ccLooksSeen = now
        if (msg.length) ccToast(msg.join(" · "))
    }
    // The Colours pop-up's brightness: shown at once, saved 500 ms after the last tap.
    function ccBrightSet(v) {
        ccBrightMine = v
        ccBrightTimer.restart()
    }
    Timer {
        id: ccBrightTimer
        interval: 500
        onTriggered: {
            var v = root.ccBrightMine
            root.ccRequest("POST", "/deck/bright", JSON.stringify({ bright: v }), function(txt) {
                if (root.ccBrightMine !== v || ccBrightTimer.running) return
                var c = JSON.parse(JSON.stringify(root.ccConfig))
                c.bright = v
                root.ccConfig = c
                root.ccBrightMine = 0
                root.ccFetchConfig()
            }, function() {
                if (root.ccBrightMine !== v || ccBrightTimer.running) return
                root.ccBrightMine = 0
            })
        }
    }
    // The Colours pop-up's group switches (shown; 0.20.0: in the tint, in the line): shown at once, saved 700 ms
    // after the last tap, all three lists together.
    function ccViewTap(kind, k) {
        if (!ccViewBusy) { ccViewMine = ccViewMask; ccTintMine = ccTintMask; ccLineMine = ccLineMask }
        var nm = ccSetNames[k] || ("Group " + (k + 1)), b = 1 << k
        if (kind === "tint") { ccTintMine = ccTintMine ^ b; ccToast(nm + ((ccTintMine & b) ? " in the row tint" : " left out of the row tint")) }
        else if (kind === "line") { ccLineMine = ccLineMine ^ b; ccToast(nm + ((ccLineMine & b) ? " in the stripe" : " left out of the stripe")) }
        else { ccViewMine = ccViewMine ^ b; ccToast(nm + ((ccViewMine & b) ? " shown" : " hidden")) }
        ccViewBusy = true
        ccViewTimer.restart()
    }
    function ccHiddenOf(m) { var out = []; for (var k = 0; k < ccSetN; k++) if (!((m >> k) & 1)) out.push(k); return out }
    Timer {
        id: ccViewTimer
        interval: 700
        onTriggered: {
            var sig = root.ccViewMine + "|" + root.ccTintMine + "|" + root.ccLineMine
            var body = { hidden: root.ccHiddenOf(root.ccViewMine), hideTint: root.ccHiddenOf(root.ccTintMine), hideLine: root.ccHiddenOf(root.ccLineMine) }
            function same() { return root.ccViewMine + "|" + root.ccTintMine + "|" + root.ccLineMine === sig && !ccViewTimer.running }
            root.ccRequest("POST", "/deck/view", JSON.stringify(body), function(txt) {
                if (!same()) return
                var c = JSON.parse(JSON.stringify(root.ccConfig))
                c.hidden = body.hidden; c.hideTint = body.hideTint; c.hideLine = body.hideLine
                root.ccConfig = c
                root.ccViewBusy = false
                root.ccFetchConfig()
            }, function() {
                if (!same()) return
                root.ccViewBusy = false
            })
        }
    }

    // ---------------------------------------------------------------- Deck colours
    // Each loaded track's colour on its deck's header: a stripe down the header's left edge. The header
    // is Engine's DeckTrackData (it has deckView.deckData.deckIndex); failing that, the title/artist
    // item (ArtistSong: songName, artistName, deckIndex) gets a line under it. (0.47.0: no numbered squares by the clock
    // any more while no header is found: they flashed up each time Engine made a new clock, until its headers were found.)
    property var ccDeckHeads: []          // [{it, n, kind: "head" | "title"}]
    property var ccDeckHeadFound: []      // ... by the running search
    property int ccDeckHeadsShown: 0      // heads on screen now
    property var ccDeckHex: ({})          // deck number -> hex (no "#"), "" none (set 1)
    property var ccDeckHexes: ({})        // deck number -> [hex per colour set] (0.14.0)
    property var ccDeckRb: ({})           // deck number -> true: the hex is its rekordbox colour, for the whole line (0.26.0)
    property var ccDeckLines: ({})        // deck number -> [[hex, ...] per group] (0.21.15: icon groups split)
    property var ccDeckLooks: ({})        // deck number -> the look of its track's drive (0.16.0)
    property var ccDeckFiles: ({})        // deck number -> {p, u: the deck's path / URI asked with, f: the file the helper found} (0.20.1)
    property string ccDeckSig: ""
    property double ccDeckAt: 0
    property bool ccDeckBusy: false

    function ccInkOn(h) {
        var l = 0.299 * parseInt(h.substr(0, 2), 16) + 0.587 * parseInt(h.substr(2, 2), 16) + 0.114 * parseInt(h.substr(4, 2), 16)
        return l > 150 ? "#000000" : "#ffffff"
    }
    // A deck header: {n (Engine's deckIndex as it is), kind}, or null. A "head" must be header-sized,
    // so a whole deck panel that happens to carry deckView isn't taken (nor skipped by the search).
    function ccDeckHeadOf(it) {
        try {
            var dv = it.deckView
            if (dv && typeof dv === "object" && dv.deckData) {
                var n = Number(dv.deckData.deckIndex)
                if (n >= 0 && n <= 4 && it.height <= 260) return { n: n, kind: "head" }
            }
            if (it.songName !== undefined && it.artistName !== undefined && it.deckIndex !== undefined) {
                var m = Number(it.deckIndex)
                if (m >= 0 && m <= 4) return { n: m, kind: "title" }
            }
        } catch (e) {}
        return null
    }
    // deckIndex is taken as 1-based (as /Engine/DeckN), unless some header says 0: then all are 0-based.
    property bool ccDeckZero: false
    // New heads get a stripe; a title item only where its deck has no header. A header laid out by a
    // Row/Column/Layout can't take a child (it would break its layout): its stripe goes beside it in
    // its parent, bound to its geometry, unless that parent is a layout too (then it gets none).
    function ccEnsureDeckStripes() {
        var keep = [], withHead = {}, zero = false
        for (var i = 0; i < ccDeckHeads.length; i++) {
            var e = ccDeckHeads[i]
            if (!ccAlive(e.it)) { try { if (e.st) e.st.destroy() } catch (x) {} continue }
            keep.push(e)
            if (e.kind === "head") withHead[e.n] = true
            if (e.n === 0) zero = true
        }
        ccDeckZero = zero
        for (var j = 0; j < keep.length; j++) {
            var h = keep[j]
            var st = null
            try { st = h.st && h.st.head === h.it ? h.st : null } catch (x) { st = null }
            var want = h.kind === "head" || !withHead[h.n]
            if (st && !want) { try { st.destroy() } catch (x) {} h.st = null }
            else if (!st && want) {
                try {
                    var lift = h.kind === "head" ? ccDeckLiftOf(h.it, h.n) : null
                    if (lift) h.st = ccDeckStripeC.createObject(lift, { head: h.it, n: h.n, kind: h.kind, sib: true })
                    else if (!ccIsLayout(h.it)) h.st = ccDeckStripeC.createObject(h.it, { head: h.it, n: h.n, kind: h.kind, sib: false })
                    else if (h.it.parent && !ccIsLayout(h.it.parent)) h.st = ccDeckStripeC.createObject(h.it.parent, { head: h.it, n: h.n, kind: h.kind, sib: true })
                    else h.st = null
                } catch (x) { h.st = null }
            }
        }
        ccDeckHeads = keep
        ccCountDeckHeads()
        ccPlaceDeckStripes()
        ccDeckKick()
    }
    // A waveform lane (0.18.4): a head holding Engine's lane number strip
    // (objectName DeckColor_Waveform_Indicator, shown or hidden). The stripe goes on the lane's inner left
    // edge: just right of the strip when it shows, else where the strip would start. -1: not a lane.
    // 0.19.4 (no 2 s check): the stripe moves the moment Engine's number strip shows, hides or resizes.
    property var ccLaneWatched: ({})
    function ccWatchLaneStrip(c) {
        var k = ccKey(c)
        if (ccLaneWatched[k] === c) return
        ccLaneWatched[k] = c
        try { c.visibleChanged.connect(root, root.ccDeckKick); c.widthChanged.connect(root, root.ccDeckKick); c.opacityChanged.connect(root, root.ccDeckKick) } catch (e) {}
    }
    function ccDeckLaneEdge(head) {
        try {
            var st = [[head, 0]]
            while (st.length > 0) {
                var e = st.shift(), kk = e[0].children
                for (var i = 0; kk && i < kk.length; i++) {
                    var c = kk[i]
                    if (!c || c.objectName === "ccDeckStripe") continue
                    if (c.objectName === "DeckColor_Waveform_Indicator") {
                        ccWatchLaneStrip(c)
                        var p = c.mapToItem(head, 0, 0)
                        var on = c.visible && c.opacity > 0 && c.width > 0
                        return Math.max(0, Math.round(on ? p.x + c.width : p.x))
                    }
                    if (e[1] < 8) st.push([c, e[1] + 1])
                }
            }
        } catch (x) {}
        return -1
    }
    // The lane around a lane number strip: its nearest ancestor that names a deck, with that deck. null if none.
    function ccDeckLaneOf(ind) {
        try {
            for (var p = ind.parent, d = 0; p && d < 8; p = p.parent, d++) {
                var n = -1, dv = p.deckView, dd = p.deckData, wv = p.waveformView
                if (dv && typeof dv === "object" && dv.deckData) n = Number(dv.deckData.deckIndex)
                else if (dd && typeof dd === "object" && dd.deckIndex !== undefined) n = Number(dd.deckIndex)
                else if (wv && typeof wv === "object" && wv.deckData) n = Number(wv.deckData.deckIndex)
                if (n >= 0 && n <= 4) return { it: p, n: n }
            }
        } catch (x) {}
        return null
    }
    // Does this item belong to deck n (deckView / deckData / waveformView / deckIndex)?
    function ccCarriesDeck(p, n) {
        try {
            var dv = p.deckView
            if (dv && typeof dv === "object" && dv.deckData && Number(dv.deckData.deckIndex) === n) return true
            var dd = p.deckData
            if (dd && typeof dd === "object" && dd.deckIndex !== undefined && Number(dd.deckIndex) === n) return true
            var wv = p.waveformView
            if (wv && typeof wv === "object" && wv.deckData && Number(wv.deckData.deckIndex) === n) return true
            if (typeof p.deckIndex === "number" && p.deckIndex === n) return true
        } catch (x) {}
        return false
    }
    // Where a stripe is drawn: in the highest item above its head that still belongs to the same deck
    // (the lane row), so it sits on top of the gradient Engine draws over the waveform. null: in the head.
    function ccDeckLiftOf(it, n) {
        var best = null
        try {
            for (var p = it.parent, d = 0; p && d < 8; p = p.parent, d++)
                if (ccCarriesDeck(p, n) && !ccIsLayout(p)) best = p
        } catch (x) {}
        return best
    }
    function ccIsInside(inner, outer) {
        try { for (var p = inner.parent, d = 0; p && d < 40; p = p.parent, d++) if (p === outer) return true } catch (x) {}
        return false
    }
    // Strictly one stripe per deck number on the whole screen (0.18.6). The place: a waveform lane if the
    // deck has one on screen (else a header, the browser's deck tiles); of those, the innermost (a tile's
    // same-size colour layer over the tile), then the biggest. Every other stripe is hidden.
    function ccPlaceDeckStripes() {
        var hs = [], best = {}
        for (var i = 0; i < ccDeckHeads.length; i++) {
            var e = ccDeckHeads[i]
            try {
                if (!e.st) continue
                if (e.kind === "head" && ccAlive(e.it) && e.it.visible && e.it.width > 0 && e.it.height > 0) {
                    e.edge = ccDeckLaneEdge(e.it)
                    hs.push(e)
                } else if (e.st.main) e.st.main = false
            } catch (x) {}
        }
        var titles = []
        for (var t = 0; t < ccDeckHeads.length; t++) if (ccDeckHeads[t].st && ccDeckHeads[t].kind === "title") titles.push(ccDeckHeads[t])
        function better(X, Y) {
            if ((X.edge >= 0) !== (Y.edge >= 0)) return X.edge >= 0
            if (ccIsInside(X.it, Y.it)) return true
            if (ccIsInside(Y.it, X.it)) return false
            return X.it.width * X.it.height > Y.it.width * Y.it.height
        }
        for (var a = 0; a < hs.length; a++) {
            var h = hs[a]
            try { if (!best[h.n] || better(h, best[h.n])) best[h.n] = h } catch (x) {}
        }
        for (var c = 0; c < hs.length; c++) {
            var g = hs[c], main = best[g.n] === g, lane = g.edge >= 0
            try {
                if (g.st.main !== main) g.st.main = main
                if (g.st.lane !== lane) g.st.lane = lane
                var off = lane ? g.edge : 0
                if (g.st.leftOff !== off) g.st.leftOff = off
            } catch (x) {}
        }
        // A title line only for a deck without any header on screen (one per deck too).
        var tDone = {}
        for (var u = 0; u < titles.length; u++) {
            var tt = titles[u], tm = false
            try { tm = !best[tt.n] && !tDone[tt.n] && ccAlive(tt.it) && tt.it.visible; if (tm) tDone[tt.n] = true; if (tt.st.main !== tm) tt.st.main = tm } catch (x) {}
        }
    }
    function ccCountDeckHeads() {
        var n = 0
        for (var i = 0; i < ccDeckHeads.length; i++) {
            var e = ccDeckHeads[i]
            try { if (e.st && e.it.visible && e.it.width > 0) n++ } catch (x) {}
        }
        ccDeckHeadsShown = n
    }
    Component {
        id: ccDeckStripeC
        Item {
            id: dstripe
            objectName: "ccDeckStripe"
            readonly property Item ownRoot: root   // 0.19.11: the clock copy that made it
            property Item head: null
            property int n: 0
            property string kind: "head"
            property bool sib: false          // beside its header (in the header's parent) rather than in it
            property int leftOff: 0           // a lane's inner left edge (ccDeckLaneEdge)
            property bool lane: false         // a waveform lane: stripe on its inner left edge (0.18.4)
            property bool main: false         // the one stripe of its deck (ccPlaceDeckStripes)
            readonly property int deck: n + (root.ccDeckZero ? 1 : 0)
            readonly property string hex: { var m = root.ccDeckHex; return m && m[deck] ? String(m[deck]) : "" }
            // Each colour set's colour of this deck's track; shown sets split the line, as on the rows.
            readonly property var hexes: { var m = root.ccDeckHexes; return m && m[deck] ? m[deck] : [] }
            function hexOf(k) { var h = hexes[k]; return h === undefined || h === null ? "" : String(h) }
            readonly property bool rb: { var m = root.ccDeckRb; return !!m && m[deck] === true }
            readonly property var lines: { var m = root.ccDeckLines; return m && m[deck] ? m[deck] : [] }
            function lineOf(k) { var l = lines[k]; return l && l.length > 0 ? l : (hexOf(k) !== "" ? [hexOf(k)] : []) }
            // 0.19.15 (the deck stripe didn't follow the row line's rules): the same shares and order as the
            // rows' line (stripeSplit / stripeOrder), also live while the Row line bar is dragged.
            readonly property var look: {
                var m = root.ccDeckLooks, lk = m && m[deck] ? m[deck] : root.ccMainLook, lv = root.ccLkLive
                return lv ? root.ccLookLive(lk, lv) : lk
            }
            function placeOf(k) { var o = look.lineOrd || [0, 1, 2, 3, 4, 5]; for (var p = 0; p < setN; p++) if (o[p] === k) return p; return k }
            // 0.21.7: groups out of the line give their room away (as the rows' line)
            function inPlace(p) { var o = look.lineOrd || [0, 1, 2, 3, 4, 5]; return ((root.ccLineMaskAll >> o[p]) & 1) === 1 }
            function partAt(k) {   // where set k's part starts, as a fraction (top to bottom / left to right)
                var w = look.lineW || [1, 1, 1, 1, 1, 1], sum = 0, before = 0, pk = placeOf(k)
                for (var p = 0; p < setN; p++) { if (!inPlace(p)) continue; if (p < pk) before += w[p]; sum += w[p] }
                return sum > 0 ? before / sum : 0
            }
            function partEnd(k) {
                var w = look.lineW || [1, 1, 1, 1, 1, 1], sum = 0, upto = 0, pk = placeOf(k)
                for (var p = 0; p < setN; p++) { if (!inPlace(p)) continue; if (p <= pk) upto += w[p]; sum += w[p] }
                return sum > 0 ? upto / sum : 1
            }
            readonly property int setN: look.setN
            // 0.20.0: like the rows' line, only groups shown and in the line (ccLineMaskAll)
            function shownAt(k) { return k < setN && (rb ? k === 0 && (root.ccLineMaskAll & ((1 << setN) - 1)) !== 0 : ((root.ccLineMaskAll >> k) & 1) === 1) && hexOf(k) !== "" }
            readonly property int shownSets: { if (rb) return 1; var n = 0; for (var k = 0; k < setN; k++) if ((root.ccLineMaskAll >> k) & 1) n++; return n }
            readonly property bool anyHex: { for (var k = 0; k < setN; k++) if (shownAt(k)) return true; return false }
            onHeadChanged: { if (!head) { destroy(); return } Qt.callLater(dstripe.rewire) }
            enabled: false
            z: 1000
            // Beside or above its header (sib): kept on it by place(), also when a layout moves it.
            x: 0
            y: 0
            function place() {
                if (!sib || !head || !parent) return
                try {
                    var p = head.mapToItem(parent, 0, 0)
                    if (Math.abs(x - p.x) > 0.5) x = Math.round(p.x)
                    if (Math.abs(y - p.y) > 0.5) y = Math.round(p.y)
                } catch (e) {}
            }
            // 0.19.18: placed again when the header or anything between it and the stripe's parent moves or is
            // re-parented (their x / y / parent signals), not by a timer.
            property var chain: []
            property var kick: null              // handlers, made once (the same function connects and disconnects)
            property var rewireF: null
            function unwire() {
                for (var i = 0; i < chain.length; i++) {
                    var c = chain[i]
                    try { c.xChanged.disconnect(kick); c.yChanged.disconnect(kick); c.parentChanged.disconnect(rewireF) } catch (e) {}
                }
                chain = []
            }
            function rewire() {
                unwire()
                if (!kick) { kick = function() { Qt.callLater(dstripe.place) }; rewireF = function() { Qt.callLater(dstripe.rewire) } }
                if (!sib || !head || !parent) return
                var out = [], it = head
                try {
                    for (var d = 0; it && it !== parent && d < 40; d++) {
                        it.xChanged.connect(kick); it.yChanged.connect(kick); it.parentChanged.connect(rewireF)
                        out.push(it)
                        it = it.parent
                    }
                } catch (e) {}
                chain = out
                place()
            }
            onSibChanged: rewire()
            onParentChanged: rewire()
            Component.onCompleted: rewire()
            Component.onDestruction: unwire()
            onVisibleChanged: if (visible) place()   // 0.21.16: no 3 s check; the signals above move it
            // 0.21.16: its header comes on or leaves the screen: which head shows the deck's stripe is worked out again
            readonly property bool headOn: !!head && head.visible && head.width > 0 && head.height > 0
            onHeadOnChanged: root.ccDeckKick()
            width: head ? head.width : 0
            height: head ? head.height : 0
            visible: root.ccDeckStripeOn && anyHex && main && !!head && head.visible
            Repeater {
                model: dstripe.setN
                delegate: Item {
                    id: dpart
                    readonly property int k: index
                    readonly property bool split: dstripe.shownSets > 1
                    // 0.21.15, 0.44.0: a group's part split between its tags' colours
                    readonly property var cols: visible ? dstripe.lineOf(k) : []
                    readonly property real a: split ? dstripe.partAt(k) : 0
                    readonly property real b: split ? dstripe.partEnd(k) : 1
                    anchors.fill: parent
                    visible: dstripe.shownAt(k)
                    opacity: dstripe.setN > 1 && !dstripe.rb ? dstripe.look.opac[k] : 1
                    Repeater {
                        model: dpart.cols.length
                        delegate: Item {
                            readonly property real f0: dpart.a + (dpart.b - dpart.a) * index / dpart.cols.length
                            readonly property real f1: dpart.a + (dpart.b - dpart.a) * (index + 1) / dpart.cols.length
                            readonly property string c: dpart.cols[index] ? "#" + dpart.cols[index] : "transparent"
                            anchors.fill: parent
                            Rectangle {   // a lane: on its inner left edge; a header: down its left edge (split top to bottom)
                                visible: dstripe.kind === "head"
                                x: dstripe.lane ? dstripe.leftOff : 0
                                y: Math.round(dstripe.height * parent.f0)
                                width: Math.max(6, dstripe.look.stripe)
                                height: Math.round(dstripe.height * parent.f1) - y
                                color: parent.c
                            }
                            Rectangle {   // a title line: along its bottom (split left to right)
                                visible: dstripe.kind === "title"
                                x: Math.round(dstripe.width * parent.f0)
                                y: dstripe.height - height
                                width: Math.round(dstripe.width * parent.f1) - x
                                height: 4; radius: 2
                                color: parent.c
                            }
                        }
                    }
                }
            }
        }
    }
    // The loaded tracks: asked about when they change, the settings change or a colour is saved; only while a deck header with a stripe is on screen, or (no header
    // found yet) at the start, so its stripe has its colour at once. A failed ask waits 30 s before the next.
    function ccDeckTick() {
        if (ccDying || ccIdle || ccDeckBusy) return
        ccCountDeckHeads()
        if (ccDeckHeads.length > 0 && ccDeckHeadsShown === 0) return
        ccPlaceDeckStripes()
        var decks = ccDeckInfo()
        if (decks.length === 0) {
            if (ccDeckSig !== "") { ccDeckSig = ""; ccDeckHex = ({}); ccDeckHexes = ({}); ccDeckRb = ({}); ccDeckLines = ({}); ccDeckLooks = ({}); ccDeckFiles = ({}) }
            return
        }
        var sig = JSON.stringify(decks) + "|" + ccRev + "|" + ccChipLocalRev + "|" + ccRulesRev
        var now = Date.now()
        if (sig === ccDeckSig) return
        if (ccDeckFailed && now - ccDeckAt < 30000) return
        ccDeckBusy = true
        ccDeckAt = now
        ccDeckSig = sig
        ccRequest("POST", "/deck/tracks", JSON.stringify({ decks: decks }), function(txt) {
            root.ccDeckBusy = false
            root.ccDeckFailed = false
            if (root.ccDeckAgain) { root.ccDeckAgain = false; root.ccDeckKick() }
            var v = JSON.parse(txt) || {}
            var list = v.decks || [], hx = {}, hxs = {}, rbs = {}, lns = {}, lks = {}, fls = {}
            for (var i = 0; i < list.length; i++) {
                var d = list[i], dn = Number(d.deck) || 0
                if (dn <= 0) continue
                // 0.20.1: the file as the helper found it (same form as the rows' paths, so the right stick's look
                // and queued comment); the deck's own path / URI forms didn't map to a drive, so the deck's own
                // look was used (the waveform stripe didn't match the list's line).
                var fp = root.ccStr(d.file) !== "" ? root.ccStr(d.file) : root.ccStr(d.path)
                var ns = root.ccNetSong(d.path) || root.ccNetSong(d.uri)   // on a stick in another deck: what the list said
                if (ns) { d.comment = ns.c; d.genre = ns.g; fp = root.ccNetKey(d.path) !== "" ? root.ccStr(d.path) : root.ccStr(d.uri) }
                var c = root.ccWithGenre(root.ccEffectiveComment(fp, root.ccStr(d.comment)), d.genre)
                // Its rekordbox colour: alone (rbLib), or because it has no tag (0.26.0, "Both").
                var tags = root.ccHexesOf(c, fp), rb = root.ccRbHexOf(d.rb)
                var only = d.rbLib === true || (rb !== "" && !root.ccOwnTag(tags, fp))
                var h = only ? rb : root.ccHexOf(c, 0, fp)
                hx[dn] = h
                hxs[dn] = only ? [h] : tags
                rbs[dn] = only
                lns[dn] = only ? [h !== "" ? [h] : []] : root.ccColsOf(c, fp, true)
                lks[dn] = root.ccLookFor(fp)
                fls[dn] = { p: root.ccStr(d.path), u: root.ccStr(d.uri), f: root.ccStr(d.file) }
            }
            root.ccDeckHex = hx
            root.ccDeckRb = rbs
            root.ccDeckHexes = hxs
            root.ccDeckLines = lns
            root.ccDeckLooks = lks
            root.ccDeckFiles = fls
        }, function() {
            root.ccDeckBusy = false
            root.ccDeckFailed = true
            root.ccDeckSig = ""      // asked again after 30 s
            ccDeckRetry.restart()
        })
    }
    property bool ccDeckFailed: false
    Timer { id: ccDeckRetry; interval: 30500; onTriggered: root.ccDeckKick() }
    // 0.21.16: the decks are looked at when something they show changes: a deck's track (ccListenProp), its headers and
    // number strip, the settings or queued comments, a colour saved from Track Info (its stripe came up to 15 s late).
    // The 15 s check only runs while a deck's properties can't be listened to.
    readonly property string ccDeckCause: ccIdle || !ccDeckStripeOn || ccRev < 0 ? "" : ccRev + "|" + ccRulesRev + "|" + ccOverridesRev + "|" + ccChipLocalRev
    onCcDeckCauseChanged: if (ccDeckCause !== "") ccDeckKick()
    Timer { interval: 15000; repeat: true; running: root.ccDeckCheck && root.ccDeckCause !== ""; onTriggered: root.ccDeckTick() }

    // ---------------------------------------------------------------- Track Info colour chips
    // A bar of colour chips in Engine's Track Info: one chip per rule (its first word), plus clear.
    // A tap waits 4 s with Undo, then asks the helper (POST /deck/colour) to set that colour word in
    // the track's comment; the helper saves it through EngineX with the exact drive and library number.
    property var ccInfos: []          // Track Info items found on screen
    property var ccInfoFound: []      // ... by the running search
    property var ccChipLocal: ({})    // file path -> {c: comment, t: ms}: saved from a chip, until the helper's overrides show it
    property int ccChipLocalRev: 0
    property var ccChipPend: null     // the last chip save, while it can still be undone
    property int ccChipLeft: 0        // seconds left to undo it
    property string ccChipMsg: ""     // the last result, shown for a few seconds
    property bool ccChipMsgBad: false
    property bool ccChipBusy: false

    function ccChipModelOf(k, look) {
        if (look) return look.chips[k] || []
        var st = ccConfig.sets && ccConfig.sets[k] || {}
        return ccChipsFrom(k === 0 ? (ccConfig.rules || []) : (st.rules || []), ccSysOf(st))
    }
    // label (0.22.0): the tag as written, in a group that has other tags than #tags; else the word alone, as before.
    function ccChipsFrom(rules, sys) {
        var out = [], full = false
        for (var j = 0; j < rules.length; j++) if (ccTagSplit((rules[j].words || [])[0] || "").o !== "#") full = true
        for (var i = 0; i < rules.length; i++) {
            var hex = String(rules[i].color || "").replace("#", "").toLowerCase()
            var w = String((rules[i].words || [])[0] || "").trim()
            if (w === "" || !/^[0-9a-f]{6}$/.test(hex)) continue
            out.push({ word: w, hex: hex, icon: String(rules[i].icon || ""), label: full ? ccTagText(w, sys) : w })
        }
        return out
    }

    // An item is Engine's Track Info when it has trackData with a comment and infoFromDeck.
    function ccIsTrackInfo(it) {
        try {
            var td = it.trackData
            return !!td && typeof td === "object" && td.comment !== undefined && td.infoFromDeck !== undefined
        } catch (e) { return false }
    }
    function ccStr(v) { return v === undefined || v === null ? "" : String(v) }

    // The colour the deck shows for a comment (rules only): hex without "#", or "".
    // path (0.16.0): the track's file, for the look of its drive; "" the shown look.
    function ccHexOf(comment, set, path) {
        var r = ccLookFor(path).compiled[set || 0]
        return r ? ccMatchHex(ccStr(comment).toLowerCase(), r) : ""
    }
    // Every set's colour for a comment: [hex, ...] ("" none).
    function ccHexesOf(comment, path) {
        var out = [], c = ccStr(comment).toLowerCase(), lk = ccLookFor(path)
        for (var k = 0; k < lk.setN; k++) out.push(ccMatchHex(c, lk.compiled[k]))
        return out
    }

    // The comment to judge a track's colour by: a chip save of the last 2 minutes, else what the
    // helper says is waiting in EngineX's queue, else what Track Info shows.
    function ccEffectiveComment(path, shown) {
        if (path !== "") {
            var l = ccChipLocal[path]
            if (l && Date.now() - l.t < 120000) return l.c
            try {
                var bf = ccOverrides ? ccOverrides.byFile : null
                if (bf) {
                    var o = bf[path.toLowerCase()]
                    if (o !== undefined && o !== null) return String(o)
                }
            } catch (e) {}
        }
        return shown
    }

    // A row's tint (0.14.5): the whole row in one set's colour, or (split) each set its own part, left to
    // right. Its parent is the overlay (over the row) or the row's background (behind waveform and text).
    // One tint piece's colour (0.19.1): fills its piece, or (slanted) the part's parallelogram, cut to the piece.
    Component {
        id: ccTintLayerC
        Item {
            id: tl
            objectName: "ccTintLayer"
            readonly property Item ownRoot: root   // 0.19.11: the clock copy that made it
            property Item ov: null
            onOvChanged: if (!ov) destroy()
            width: ov ? ov.width : 0
            height: ov ? ov.height : 0
            enabled: false
            visible: !!ov && !!ov.row && ov.row.visible && ov.narrowKnown && !ov.sliding && !ov.narrow
            Repeater {
                model: tl.ov ? tl.ov.underRects.length : 0
                delegate: CcTintPiece {
                    objectName: "ccTintPiece"
                    pc: tl.ov ? tl.ov.underRects[index] || null : null
                    po: tl.ov
                }
            }
        }
    }

    // The browser rows marked as current, in every known list (hidden ones too: Track Info may cover the list).
    function ccCurrentRows() {
        var out = []
        for (var i = 0; i < ccHosts.length; i++) {
            var h = ccHosts[i], k = null
            try { k = h.children } catch (e) { continue }
            if (!k) continue
            for (var j = 0; j < k.length; j++) {
                var it = k[j]
                try {
                    if (!it || it.isCurrentRow !== true || !ccIsRow(it)) continue
                    var d = it.modelData || {}
                    out.push({ path: ccStr(it.absolutePath), uri: ccStr(d.uri), comment: ccStr(d.comment), genre: ccStr(d.genre), label: ccStr(d.label), shown: h.visible === true })
                } catch (e) {}
            }
        }
        return out
    }

    // Which file a Track Info shows: {ok, why, path, uri, deck, trackId, shown (its comment), mode}.
    //   - From a deck: that deck's loaded file.
    //   - From the browser: the list's current row, only if its comment, genre and label equal Track Info's.
    function ccChipTarget(info) {
        var td = null
        try { td = info ? info.trackData : null } catch (e) {}
        if (!td) return { ok: false, why: "No track", mode: "" }
        var fromDeck = false, di = 0, shown = "", genre = "", label = ""
        try { fromDeck = !!td.infoFromDeck; di = Number(td.deckIndex) || 0 } catch (e) {}
        try { shown = ccStr(td.comment); genre = ccStr(td.genre); label = ccStr(td.label) } catch (e) {}
        if (fromDeck) {
            if (di <= 0) return { ok: false, why: "Can't tell which deck this is", mode: "deck", shown: shown }
            var decks = ccDeckInfo()
            for (var i = 0; i < decks.length; i++) {
                var d = decks[i]
                if (d.deck !== di) continue
                if (d.path === "" && d.uri === "") break
                if (ccOnOtherDeck(d.path, false) || ccOnOtherDeck(d.uri, false)) return { ok: false, why: ccNetWhy, mode: "deck", path: d.path, uri: d.uri, shown: shown }
                // 0.20.1: the file as the helper found it, so Track Info from a deck uses that stick's groups and colours
                var df = (ccDeckFiles || {})[di], fk = df && df.p === ccStr(d.path) && df.u === ccStr(d.uri) ? df.f : ""   // only for the same track
                return { ok: true, why: "", mode: "deck", path: fk !== "" ? fk : d.path, uri: d.uri, deck: di, trackId: d.trackId, shown: shown }
            }
            return { ok: false, why: "Deck " + di + " doesn't report its track's file", mode: "deck", shown: shown }
        }
        var rows = ccCurrentRows(), hit = null, n = 0
        for (var j = 0; j < rows.length; j++) {
            var r = rows[j]
            if (r.comment !== shown || r.genre !== genre || r.label !== label) continue
            if (r.path === "" && r.uri === "") continue
            if (hit && hit.path === r.path && hit.uri === r.uri) continue
            hit = r; n++
        }
        if (n === 1 && (ccOnOtherDeck(hit.path, true) || ccOnOtherDeck(hit.uri, true))) return { ok: false, why: ccNetWhy, mode: "list", path: hit.path, uri: hit.uri, shown: shown }
        if (n === 1) return { ok: true, why: "", mode: "list", path: hit.path, uri: hit.uri, deck: 0, trackId: 0, shown: shown }
        if (n > 1) return { ok: false, why: "Can't tell which track this is", mode: "list", shown: shown }
        return { ok: false, why: "Select this track in the list to tag it", mode: "list", shown: shown }
    }

    function ccChipSay(msg, bad) {
        ccChipMsg = msg
        ccChipMsgBad = !!bad
        ccChipMsgTimer.restart()
    }
    Timer { id: ccChipMsgTimer; interval: root.ccChipMsgBad ? 10000 : 6000; onTriggered: root.ccChipMsg = "" }

    // Track Info's Save (0.30.0): list is [{set, word, on}] (word "" = no colour; on: that icon on or off), saved as one
    // edit. For a few seconds after, Undo puts the comment from before back (a second save), if nothing else has changed
    // it meanwhile.
    property int ccUndoSecs: 8
    function ccChipSave(info, list) {
        var tg = ccChipTarget(info)
        if (!tg.ok) { ccChipSay(tg.why, true); return }
        if (ccChipBusy) { ccChipSay("Still saving the last one: tap again in a moment", true); return }
        ccChipSend({ info: info, list: list, path: tg.path, uri: tg.uri, deck: tg.deck, trackId: tg.trackId })
    }
    // A change in words: "peak", "vocal on", "no colour" ("no Energy" with 2+ groups).
    function ccChipLabel(path, c) {
        var lk = ccLookFor(path), m = lk.chips[c.set] || [], w = String(c.word).toLowerCase()
        if (w === "") return lk.setN > 1 ? "no " + lk.names[c.set] : "no tag"
        for (var i = 0; i < m.length; i++) if (m[i].word.toLowerCase() === w) { w = m[i].label; break }
        return w + (c.on === true ? " added" : c.on === false ? " removed" : "")
    }
    // The words of a group's rules found in a comment (lower case, rule order).
    function ccIconWordsOf(comment, set, path) {
        var lk = ccLookFor(path), r = lk.compiled[set || 0] || [], ks = ccMatchAll(ccStr(comment).toLowerCase(), r), out = []
        for (var i = 0; i < ks.length; i++) {
            var h = r[ks[i]]
            if (h && h.w) out.push(h.w)
        }
        return out
    }
    // Remember a saved comment by file at once (the row and the button follow it).
    function ccChipRemember(path, comment) {
        if (path === "") return
        var m = {}, cur = ccChipLocal, now = Date.now()
        for (var k in cur) if (now - cur[k].t < 120000) m[k] = cur[k]
        m[path] = { c: String(comment), t: now }
        ccChipLocal = m
        ccChipLocalRev++
    }
    function ccChipSend(p) {
        ccChipBusy = true
        ccChipPend = null
        ccChipSay("Saving…", false)
        var label = p.list.map(function(c) { return root.ccChipLabel(p.path, c) }).join(", ")
        ccRequest("POST", "/deck/colour", JSON.stringify({ path: p.path, uri: p.uri, deck: p.deck, trackId: p.trackId, changes: p.list }), function(txt) {
            root.ccChipBusy = false
            var v = JSON.parse(txt) || {}
            if (v.changed) {
                root.ccChipRemember(p.path, v.comment || "")
                p.prev = String(v.previous || "")
                p.saved = String(v.comment || "")
                p.due = Date.now() + root.ccUndoSecs * 1000
                root.ccChipLeft = root.ccUndoSecs
                root.ccChipPend = p        // Undo shows for a few seconds
            }
            root.ccChipSay(!v.changed ? "The track already has that"
                           : v.pending ? "Saved: " + label + ". Your track list shows it already.\nSearch follows after the stick has been out and back in. Do that when nothing plays from it." : "Saved: " + label, false)
            try { var cb = root.ccChipBarOf(p.info); if (cb) cb.kick() } catch (e) {}
            root.ccFetchConfig()
        }, function(txt) {
            root.ccChipBusy = false
            var why = ""
            try { why = (JSON.parse(txt) || {}).error || "" } catch (e) {}
            root.ccChipSay("Not saved: " + (why || "the Track Tags helper didn't answer in time (if the row changes colour, it was saved after all)"), true)
        }, 35000)
    }
    function ccChipUndo() {
        var p = ccChipPend
        if (!p || ccChipBusy) return
        ccChipPend = null
        ccChipBusy = true
        ccChipSay("Undoing…", false)
        ccRequest("POST", "/deck/restore", JSON.stringify({ path: p.path, uri: p.uri, deck: p.deck, trackId: p.trackId, comment: p.prev, expect: p.saved }), function(txt) {
            root.ccChipBusy = false
            root.ccChipRemember(p.path, p.prev)
            var one = p.list[0], w = root.ccIconWordsOf(p.prev, one.set, p.path)[0] || ""
            root.ccChipSay("Undone: " + (p.list.length > 1 || one.on !== undefined ? "the track is as it was before" : "back to " + (w === "" ? "no tag" : root.ccChipLabel(p.path, { set: one.set, word: w }))), false)
            root.ccFetchConfig()
        }, function(txt) {
            root.ccChipBusy = false
            var why = ""
            try { why = (JSON.parse(txt) || {}).error || "" } catch (e) {}
            root.ccChipSay("Not undone: " + (why || "the Track Tags helper didn't answer in time"), true)
        }, 35000)
    }
    Timer {
        id: ccChipTimer
        interval: 250; repeat: true
        running: root.ccChipPend !== null
        onTriggered: {
            var p = root.ccChipPend
            if (!p) return
            var left = p.due - Date.now()
            if (left <= 0) { root.ccChipPend = null; return }
            root.ccChipLeft = Math.max(1, Math.ceil(left / 1000))
        }
    }

    // New comments known: the open bars show their colour at once.
    onCcOverridesRevChanged: ccRefreshChips()
    onCcChipLocalRevChanged: ccRefreshChips()
    function ccSelChanged() { if (ccInfos.length > 0) ccSelTimer.restart() }
    Timer { id: ccSelTimer; interval: 80; onTriggered: root.ccRefreshChips() }
    function ccRefreshChips() {
        for (var i = 0; i < ccInfos.length; i++) {
            var b = ccChipBarOf(ccInfos[i])
            try { if (b && b.visible) b.refresh() } catch (e) {}
        }
    }

    // Each Track Info gets one chip bar (a child named "ccChips").
    function ccChipBarOf(info) {
        try {
            var kk = info.children
            for (var j = kk.length - 1; j >= 0; j--) if (kk[j] && kk[j].objectName === "ccChips") return kk[j]
        } catch (e) {}
        return null
    }
    function ccEnsureChips() {
        var keep = []
        for (var i = 0; i < ccInfos.length; i++) {
            var info = ccInfos[i]
            if (!ccAlive(info)) continue
            keep.push(info)
            if (!ccChipBarOf(info)) { try { ccPart("CcChipBar").createObject(info, { info: info }) } catch (e) {} }
        }
        ccInfos = keep
    }

    // Track Info's own close button: an item named like "close", else a visible text "Close", "Done",
    // "×" or "✕". The Colour button goes just left of it. null when none is found (then: top right).
    function ccFindClose(info) {
        var st = [[info, 0]], seen = 0, byText = null
        while (st.length > 0 && seen < 500) {
            var e = st.pop(), it = e[0], d = e[1]
            seen++
            var vis = false, k = null, n = ""
            try { vis = !!it.visible; k = it.children; n = String(it.objectName || "") } catch (x) { continue }
            if (!vis || n === "ccChips") continue
            if (d > 0 && /close/i.test(n) && it.width > 0 && it.height > 0) return it
            if (!byText) {
                try {
                    if (typeof it.text === "string" && /^\s*(close|done|×|✕|✖|x)\s*$/i.test(it.text)) {
                        var p = it.parent   // the tappable thing around the label, if it is small
                        byText = p && p !== info && p.width > 0 && p.width < 300 && p.height < 200 ? p : it
                    }
                } catch (x) {}
            }
            if (d >= 10 || !k) continue
            for (var j = 0; j < k.length; j++) if (k[j]) st.push([k[j], d + 1])
        }
        return byText
    }


    // A track row: an item whose modelData looks like a track (EngineX's rows also
    // carry absolutePath). Folders, playlists and settings lists have neither.
    function ccIsRow(it) {
        try {
            if (it.absolutePath !== undefined) return true
            var d = it.modelData
            return !!d && typeof d === "object" && (d.artist !== undefined || d.comment !== undefined)
        } catch (e) { return false }
    }
    // Rows laid out by a positioner or a Layout can't hold an anchored/sized child.
    function ccIsLayout(it) {
        try { return it.spacing !== undefined || it.rowSpacing !== undefined || it.layoutDirection !== undefined } catch (e) { return false }
    }
    // A stable key for an item while it lives: its address, as QObject's toString shows it.
    function ccKey(it) {
        var s = String(it)
        var m = /0x[0-9a-fA-F]+/.exec(s)
        return m ? m[0] : s
    }
    property var ccSibOv: ({})   // layout row key -> its overlay (overlays beside their rows)

    function ccOverlayOf(it) {
        var kk = it.children
        for (var j = kk.length - 1; j >= 0; j--) if (kk[j] && kk[j].objectName === "ccOverlay") return kk[j]
        return null
    }

    // Count and decorate the rows directly under one list content item.
    function ccDecorate(host, tally) {
        var k
        try { k = host.children } catch (e) { return false }
        if (!k) return false
        var rbOn = ccRbOn
        for (var i = 0; i < k.length; i++) {
            var it = k[i]
            if (!it || !it.visible || !ccIsRow(it)) continue
            tally.rows++
            var rp = ""
            try { rp = it.absolutePath !== undefined && it.absolutePath !== null ? String(it.absolutePath) : "" } catch (e) {}
            if (rp !== "") tally.paths.push(rp)
            if (rp.slice(0, 4) === "net:") { try { ccNetSongNote(rp, it.modelData.comment, it.modelData.genre) } catch (e) {} }
            var ov = null
            if (ccIsLayout(it)) {
                var key = ccKey(it)
                ov = ccSibOv[key]
                if (ov) { try { if (ov.row !== it) ov = null } catch (e) { ov = null } }
                if (ov && tally.full) { try { ov.sync() } catch (e) { try { ov.destroy() } catch (e2) {} ov = null } }
                if (!ov) {
                    ov = ccOverlay.createObject(it.parent, ccOvInit(it, rp, true))
                    ccSibOv[key] = ov
                }
            } else {
                ov = ccOverlayOf(it)
                // 0.19.18: a row that already has its overlay is left alone here (overlays re-read their settings
                // themselves when anything changes, since 0.19.3); only the 15 s safety pass syncs them all.
                if (ov && tally.full) { try { ov.sync() } catch (e) { try { ov.destroy() } catch (e2) {} ov = null } }
                if (!ov) ov = ccOverlay.createObject(it, ccOvInit(it, rp, false))
            }
            if (ov && ov.anyHex) tally.col++
            if (rbOn && rp !== "" && ccRb[rp] === undefined && ccRbMaybe(rp)) ccWantRb(rp)
        }
        return true
    }

    property bool ccAnyShown: false // a known list is on screen

    function ccAlive(it) {
        try { return !!it && it.children !== undefined } catch (e) { return false }
    }

    // A pass over the known lists, at most one per 100 ms however many rows arrive.
    function ccSchedule() { if (!ccPassTimer.running) ccPassTimer.start() }
    // 0.19.9: a list's new rows get a pass right away, but never more than one per 50 ms (a pass that itself
    // adds items to the list could otherwise run pass after pass and starve everything else, a drag included).
    property double ccPassAt: 0
    function ccRowsAdded() {
        if (Date.now() - ccPassAt > 50) Qt.callLater(root.ccFastPass)
        else ccSchedule()
    }
    Timer { id: ccPassTimer; interval: 100; onTriggered: root.ccFastPass() }   // 0.19.3: was 200 ms

    // Recount and decorate every known list. Runs when a list adds rows, and as a slow safety net.
    function ccFastPass(full) {
        if (ccDying || ccIdle) return
        ccPassAt = Date.now()
        var tally = { rows: 0, col: 0, paths: [], full: full === true }
        var keep = [], conns = [], any = false
        for (var i = 0; i < ccHosts.length; i++) {
            var h = ccHosts[i]
            if (!ccAlive(h)) continue
            keep.push(h)
            var shown = false
            try { shown = !!h.visible } catch (e) {}
            if (shown) { any = true; ccDecorate(h, tally) }
        }
        // Connections for new hosts; dead ones go (Qt drops their connections itself).
        for (var j = 0; j < ccHostConns.length; j++) if (keep.indexOf(ccHostConns[j].h) >= 0) conns.push(ccHostConns[j])
        for (var m = 0; m < keep.length; m++) {
            var known = false
            for (var q = 0; q < conns.length; q++) if (conns[q].h === keep[m]) { known = true; break }
            if (known) continue
            // 0.19.6: new rows are coloured before they are drawn (callLater runs once, after the list's own
            // changes in this round), not up to 100 ms later.
            var e = { h: keep[m], c: function() { root.ccRowsAdded() } }
            try { keep[m].childrenChanged.connect(root, e.c); keep[m].visibleChanged.connect(root, e.c) } catch (x) {}
            conns.push(e)
        }
        if (keep.length === 0 && ccHosts.length > 0) ccBackoff = ccBackoffMin   // lost the list: look again soon
        ccHosts = keep
        ccHostConns = conns
        ccAnyShown = any
        ccOnScreen = tally.paths
        ccNoteDrives(tally.paths)
        ccRows = tally.rows; ccColoured = tally.col
    }

    function ccTop() {
        var p = root
        while (p.parent) p = p.parent
        return p
    }

    property int ccBackoff: ccBackoffMin
    property bool ccScanning: false
    property bool ccScanIsFull: false
    property var ccWatched: ({})   // item key -> {it, f, c}: screens near the top whose showing/hiding starts a search
    property int ccWatchedN: 0
    property int ccWatchedPrunedN: 0
    property var ccQueued: []    // [item, depth] that changed since the last search

    // Watch a screen near the top: when it (or what it holds) changes, search just that part.
    // Small items (icons, LEDs, labels) are left alone; childless zero-size ones too (but Loaders).
    function ccWatch(it, depth) {
        var w = 0, h = 0, nk = 0, ld = false
        try { w = it.width; h = it.height; nk = it.children.length; ld = it.sourceComponent !== undefined } catch (x) { return }
        if (w > 0 && h > 0 ? w * h < 2500 : (nk === 0 && !ld)) return
        var key = ccKey(it)
        var e = ccWatched[key]
        if (e) {
            var same = false
            try { same = e.it === it } catch (x) {}
            if (same) return
            ccUnwatch(e)
        } else {
            if (ccWatchedN >= ccWatchMax) {
                if (ccWatchedN > ccWatchedPrunedN) ccPruneWatched()
                if (ccWatchedN >= ccWatchMax) return
            }
            ccWatchedN++
        }
        e = { it: it, f: function() { root.ccQueue(it, depth) }, c: depth <= ccChildDepth }
        try {
            it.visibleChanged.connect(root, e.f)
            if (e.c) it.childrenChanged.connect(root, e.f)
        } catch (x) {}
        ccWatched[key] = e
        if (ccWatchedN > ccWatchedPrunedN + 64) ccPruneWatched()
    }
    function ccUnwatch(e) {
        try {
            e.it.visibleChanged.disconnect(root, e.f)
            if (e.c) e.it.childrenChanged.disconnect(root, e.f)
        } catch (x) {}
    }
    // Forget watched items that are gone or no longer on the screen tree.
    function ccPruneWatched() {
        var top = ccTop(), next = {}, n = 0
        for (var key in ccWatched) {
            var e = ccWatched[key], ok = false
            try { ok = e.it.children !== undefined && (e.it.parent !== null || e.it === top) } catch (x) {}
            if (ok) { next[key] = e; n++ } else ccUnwatch(e)
        }
        ccWatched = next
        ccWatchedN = n
        ccWatchedPrunedN = n
    }
    function ccQueue(it, depth) {
        if (ccDying) return
        for (var i = 0; i < ccQueued.length; i++) if (ccQueued[i][0] === it) return
        ccQueued.push([it, depth])
        ccKickTimer.restart()
    }
    function ccOnKick() {
        if (ccIdle) return
        var q = ccQueued
        ccQueued = []
        ccFastPass()
        var roots = []
        for (var i = 0; i < q.length; i++) {
            try { if (q[i][0] && q[i][0].visible) roots.push(q[i]) } catch (x) {}
        }
        if (roots.length === 0) return
        if (ccScanning) { for (var j = 0; j < roots.length; j++) ccStack.push(roots[j]); return }
        ccScanning = true
        ccScanIsFull = false
        ccStack = roots
        ccFound = []
        ccInfoFound = []
        ccDeckHeadFound = []
        ccSliceTimer.start()
    }

    // The whole screen tree: at start, then as a slow fallback while nothing is found.
    function ccStartFull() {
        if (ccScanning || ccIdle || ccDying) return
        ccPruneWatched()
        ccScanning = true
        ccScanIsFull = true
        ccStack = [[ccTop(), 0]]
        ccFound = []
        ccInfoFound = []
        ccDeckHeadFound = []
        ccSliceTimer.start()
    }

    // Visits at most ccSlice items, skipping hidden subtrees, then yields to the GUI thread.
    function ccScanSlice() {
        var st = ccStack
        var n = 0
        while (st.length > 0 && n < ccSlice) {
            var e = st.pop()
            var it = e[0], depth = e[1]
            n++
            if (!it) continue
            var k = null, vis = false
            try { vis = !!it.visible; k = it.children } catch (x) { continue }
            // A deck header (or its title): gets the loaded track's colour. What it holds is searched too
            // (0.18.3): a deck panel can hold the real header; ccPlaceDeckStripes keeps one per deck.
            var dh = ccDeckStripeOn ? ccDeckHeadOf(it) : null, dhIt = it
            // Engine's lane number strip (0.18.4): its lane is a head whatever its height (2-deck lanes are tall).
            if (ccDeckStripeOn && !dh) {
                try { if (it.objectName === "DeckColor_Waveform_Indicator") { var ln = ccDeckLaneOf(it); if (ln) { dhIt = ln.it; dh = { n: ln.n, kind: "head" } } } } catch (x) {}
            }
            if (dh) {
                var dup = false
                for (var q = 0; q < ccDeckHeadFound.length; q++) if (ccDeckHeadFound[q].it === dhIt) { dup = true; break }
                if (!dup) ccDeckHeadFound.push({ it: dhIt, n: dh.n, kind: dh.kind })
            }
            // Engine's Track Info: gets a chip bar; what it holds isn't searched or watched.
            if (ccIsTrackInfo(it)) {
                if (ccFound.indexOf(it) < 0 && ccInfoFound.indexOf(it) < 0) ccInfoFound.push(it)
                continue
            }
            // A list of track rows: found. Its rows and whatever else it holds aren't searched or watched.
            var rowHere = false
            if (vis && k) for (var i = 0; i < k.length; i++) if (k[i] && ccIsRow(k[i])) { rowHere = true; break }
            if (rowHere) {
                if (ccFound.indexOf(it) < 0) ccFound.push(it)
                var wk = ccKey(it), we = ccWatched[wk]
                if (we) { ccUnwatch(we); delete ccWatched[wk]; ccWatchedN-- }
                continue
            }
            if (depth <= ccWatchDepth) ccWatch(it, depth)   // hidden ones too: they may show later
            if (!vis || !k) continue
            for (var j = 0; j < k.length; j++) if (k[j]) st.push([k[j], depth + 1])
        }
        if (st.length === 0) {
            ccSliceTimer.stop()
            var hosts = ccHosts.slice()
            for (var f = 0; f < ccFound.length; f++) if (hosts.indexOf(ccFound[f]) < 0) hosts.push(ccFound[f])
            // No list known: back off up to 15 s. A known list that is just empty (an empty playlist,
            // no search results): up to 2 minutes, since its rows arrive through childrenChanged anyway.
            if (ccFound.length > 0) ccBackoff = ccBackoffMin
            else if (ccScanIsFull) ccBackoff = Math.min(hosts.length === 0 ? ccBackoffMax : ccBackoffEmptyMax, ccBackoff * 2)
            ccHosts = hosts
            ccFound = []
            var infos = ccInfos.slice()
            for (var g = 0; g < ccInfoFound.length; g++) if (infos.indexOf(ccInfoFound[g]) < 0) infos.push(ccInfoFound[g])
            ccInfos = infos
            ccInfoFound = []
            ccEnsureChips()
            var heads = ccDeckHeads.slice()
            for (var dq = 0; dq < ccDeckHeadFound.length; dq++) {
                var known = false
                for (var dk = 0; dk < heads.length; dk++) if (heads[dk].it === ccDeckHeadFound[dq].it) { known = true; break }
                if (!known) heads.push(ccDeckHeadFound[dq])
            }
            ccDeckHeads = heads
            ccDeckHeadFound = []
                ccEnsureDeckStripes()
            ccScanning = false
            ccFastPass()
        }
    }

    Timer { id: ccSliceTimer; interval: 40; repeat: true; onTriggered: root.ccScanSlice() }
    // Safety net only while a known list is on screen; new rows arrive through childrenChanged.
    Timer { interval: root.ccSafetyMs; running: root.ccAnyShown; repeat: true; onTriggered: root.ccFastPass(true) }
    // A watched screen changed: search the changed parts once things have settled.
    Timer { id: ccKickTimer; interval: 120; onTriggered: root.ccOnKick() }   // 0.19.5: was 400 ms
    // Fallback: the whole tree, with back-off, only while no track list has been found yet
    // or a known list is on screen without track rows.
    Timer {
        interval: root.ccBackoff
        running: !root.ccIdle && (root.ccHosts.length === 0 || (root.ccAnyShown && root.ccRows === 0))
        repeat: true
        onTriggered: if (!root.ccScanning) root.ccStartFull()
    }
    Component.onCompleted: Qt.callLater(ccBoot)   // 0.19.11: lead, or follow the copy that already does
    // Nothing of ours may run once the clock is gone.
    Component.onDestruction: {
        // 0.20.6: the Colours pop-up lives outside this clock (on the screen), so it outlives it. When Engine
        // throws this clock copy away (as a view changes), a pop-up left behind loses its contents but keeps
        // its full-screen backdrop, which then swallows every touch. It goes with the copy that made it.
        if (ccPop) { try { ccColoursClose() } catch (x) { try { ccPop.destroy() } catch (y) {} ccPop = null } }
        try { ccTagsClose() } catch (x) {}
        try { ccWaitClose() } catch (x) {}
        try { ccTagsGone() } catch (x) {}
        try { ccL.ccTagsClose(root) } catch (x) {}
        ccPairPick = null
        var led = !ccIdle
        ccDying = true
        if (led) {   // 0.19.11: another copy takes over
            try { ccFindPeers() } catch (x) {}
            for (var pi = 0; pi < ccPeers.length; pi++) { try { if (ccPeerOk(ccPeers[pi])) { ccPeers[pi].ccTakeOver(); break } } catch (x) {} }
        }
        for (var key in ccWatched) ccUnwatch(ccWatched[key])
        ccWatched = ({})
        for (var i = 0; i < ccHostConns.length; i++) {
            var e = ccHostConns[i]
            try { e.h.childrenChanged.disconnect(root, e.c); e.h.visibleChanged.disconnect(root, e.c) } catch (x) {}
        }
        ccHostConns = []
        for (var b = 0; b < ccInfos.length; b++) { try { var cb = ccChipBarOf(ccInfos[b]); if (cb) cb.destroy() } catch (x) {} }
        ccInfos = []
        for (var s2 = 0; s2 < ccDeckHeads.length; s2++) { try { if (ccDeckHeads[s2].st) ccDeckHeads[s2].st.destroy() } catch (x) {} }
        ccDeckHeads = []
        ccChipPend = null
        try { if (ccToastIt) ccToastIt.destroy() } catch (x) {}
        ccToastIt = null
        var a = ccInflight
        ccInflight = []
        for (var j = 0; j < a.length; j++) { try { a[j].done = true; a[j].xhr.abort() } catch (x) {} }
    }
}
