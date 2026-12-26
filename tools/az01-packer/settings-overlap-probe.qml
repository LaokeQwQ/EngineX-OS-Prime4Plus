// Check only (doc-shots.sh DOC_SHOT_OVERLAP=1): opens Layout and every Profile and Settings sub-tab of the
// Control Center in the real Engine and logs each list row whose options run into the row's label, into
// each other or past the screen edge, or whose text does not fit its button. Replaces QmlWarnings.qml in
// the sandbox only; never shipped.
import QtQuick 2.12
import QtQuick.Window 2.2
import Planck 1.0
Item {
    id: probe
    visible: false
    property int tick: 0
    property var steps: [[1, -1], [0, -1]]
    property int step: -1
    property int stepTick: 0
    property int openTick: 0
    property int rows: 0
    property int bad: 0
    property int warn: 0
    property int texts: 0
    property int pages: 0
    // doc-shots.sh DOC_SHOT_PAGE_SHOTS=1 turns this on (a sed on the sandbox copy): one screenshot per page checked, for a person to look at.
    property bool pageShots: false
    property int shotIndex: 0
    property bool grabbing: false
    property int grabTicks: 0
    property bool pendingAdvance: false
    property int scrollN: 0
    property int settleTick: 0
    property int scrolled: 0
    // The Control Center drawer is driven by a small state machine before each page (close fully, then open); it is
    // never touched while a scroll is in flight, where openTab resets the scroll and a half-open drawer stalls the step.
    property bool closing: false
    property bool opening: false
    property int phaseTick: 0
    property int openFails: 0
    property bool selected: false
    // The drawer and the scroll position are verified before every look. A look that finds the drawer shut, or the page no longer where
    // the look scrolled it, reopens the drawer and repeats that look (reopening); after two such repeats the page counts as not covered.
    property bool reopening: false
    property real scrollTarget: 0
    property bool positioned: false
    // End of the continuous interval seen from the top. A screenshot can finish after the live view has moved.
    property real coveredEnd: 0
    property var measured: null
    property var subModels: ({})
    property int redo: 0
    property int lost: 0
    property int uncovered: 0
    // Looks per page before the probe gives up on reaching its end (a failure, never a silent stop).
    property int maxLooks: 40
    property var counted: ({})
    function walk(o, f) {
        if (!o) return
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walk(o.children[i], f)
    }
    // Skip invisible and fully transparent subtrees altogether (including children whose own visible/opacity is true).
    function walkVisible(o, f, alpha) {
        if (!o || o.visible === false) return
        const a = (alpha === undefined ? 1 : alpha) * (typeof o.opacity === "number" ? o.opacity : 1)
        if (a < 0.05) return
        f(o)
        if (o.children) for (let i = 0; i < o.children.length; i++) walkVisible(o.children[i], f, a)
    }
    function first(o, name) {
        let hit = null
        walkVisible(o, function(c) { if (!hit && c.objectName === name) hit = c })
        return hit
    }
    // When the Control Center panel is open, scan inside it so deck items occluded behind its opaque background are not mixed in.
    function scopeOf(win) {
        return first(win, "ControlCenterTabView") || win
    }
    // Window pixels, not the item's own: UI Scale scales uiContainer, so an item is `sx`/`sy` window pixels per own pixel.
    function sx(o, win) {
        return o.mapToItem(win, 1, 0).x - o.mapToItem(win, 0, 0).x
    }
    function sy(o, win) {
        return o.mapToItem(win, 0, 1).y - o.mapToItem(win, 0, 0).y
    }
    function box(o, win) {
        const p = o.mapToItem(win, 0, 0)
        const q = o.mapToItem(win, o.width, o.height)
        return { x: p.x, y: p.y, w: q.x - p.x, h: q.y - p.y }
    }
    function fail(where, row, what, info) {
        // Engine's log cuts long messages: one short line per fact.
        probe.bad++
        console.log("OVERLAP-PROBE FAIL " + where + " | " + row)
        console.log("OVERLAP-PROBE   " + what)
        for (const k in info) console.log("OVERLAP-PROBE   " + k + "=" + info[k])
    }
    // 1 when the values are numbers that rise (a word such as Off may stand among them), -1 when they fall, 0 for a list without an order.
    function levels(values) {
        const n = []
        for (const v of values) {
            const m = /(-?\d+(?:\.\d+)?)(?:\/(\d+))?/.exec(v)
            if (m) n.push(m[2] ? m[1] / m[2] : Number(m[1]))
        }
        if (n.length < 3 || n.length < values.length - 1) return 0
        if (n.every(function(x, i) { return i === 0 || x > n[i - 1] })) return 1
        return n.every(function(x, i) { return i === 0 || x < n[i - 1] }) ? -1 : 0
    }
    function check(win, where) {
        walkVisible(scopeOf(win), function(e) {
            if (e.objectName !== "Preferences_Entry" || !e.values || e.values.length === undefined) return
            const key = where + "|" + e.text
            if (probe.counted[key]) return
            probe.counted[key] = true
            probe.rows++
            const row = box(e, win)
            let label = null
            walkVisible(e, function(c) { if (!label && c.text === e.text && typeof c.contentWidth === "number" && c !== e) label = c })
            const labelRight = label ? box(label, win).x + Math.min(label.contentWidth, label.width) * sx(label, win) : row.x
            const parts = []
            walkVisible(e, function(c) {
                if (c.objectName === "ListEntryButton") {
                    const b = box(c, win)
                    const need = c.contentItem ? c.contentItem.implicitWidth + c.leftPadding + c.rightPadding : 0
                    if (need > c.width + 1) fail(where, e.text, "text wider than its button", { text: c.text, need: Math.ceil(need), width: c.width })
                    parts.push({ x: b.x, r: b.x + b.w, y: b.y, name: c.text })
                } else if (c.objectName === "decButton" || c.objectName === "incButton") {
                    const b = box(c, win)
                    parts.push({ x: b.x, r: b.x + b.w, y: b.y, name: c.objectName })
                } else if (c.objectName === "valueItem") {
                    const b = box(c, win)
                    const shown = Math.min(c.contentWidth, 4000) * sx(c, win)
                    const x = b.x + (c.horizontalAlignment === Text.AlignLeft ? 0 : c.horizontalAlignment === Text.AlignRight ? b.w - shown : (b.w - shown) / 2)
                    parts.push({ x: x, r: x + shown, y: b.y, name: "value '" + c.text + "'" })
                }
            })
            if (!parts.length) return
            // A row whose control has no room beside the label stacks (ListEntry.scStacked, stock's narrow way): the control is then a
            // line below the label and does not have to clear it sideways.
            const below = label && Math.min.apply(null, parts.map(function(p) { return p.y })) >= box(label, win).y + box(label, win).h - 1
            console.log("OVERLAP-PROBE ROW " + e.text + " | " + (parts.some(function(p) { return p.name === "incButton" }) ? "spin box" : parts.length + " options")
                        + (below ? " | stacked" : "") + " | row " + Math.round(e.width) + " label " + Math.round(e.scLabelWidth || 0)
                        + " need " + (e.scNeed || []).join(" "))
            // A spin box: "+" takes the next value, so a list of sizes or levels runs up and stops at both ends (#519, #475), stock's rows too.
            walkVisible(e, function(c) {
                if (typeof c.wrap !== "boolean" || c.from === undefined || c.to === undefined) return
                const values = []
                for (let i = 0; i < e.values.length; i++) values.push(String(e.values[i]))
                const order = levels(values)
                console.log("OVERLAP-PROBE SPIN " + e.text + " | wrap=" + c.wrap + " order=" + order + " n=" + values.length
                            + " buttons=" + Math.round(e.scCompactRowWidth) + " of " + Math.round(e.scAvailWidth))
                for (let i = 0; i < values.length; i += 8) console.log("OVERLAP-PROBE   " + values.slice(i, i + 8).join(", "))
                if (order < 0) fail(where, e.text, "+ takes a smaller value", { first: values[0], last: values[values.length - 1] })
                else if (order > 0 && c.wrap) fail(where, e.text, "a list of levels jumps from one end to the other", { first: values[0], last: values[values.length - 1] })
            })
            parts.sort(function(a, b) { return a.x - b.x })
            if (!below && parts[0].x < labelRight + 2)
                fail(where, e.text, "options cover the label", { labelRight: Math.round(labelRight), optionsLeft: Math.round(parts[0].x), first: parts[0].name })
            const screenRight = win.width
            const last = parts[parts.length - 1]
            if (last.r > Math.min(screenRight, row.x + row.w) + 1 || parts[0].x < row.x - 1)
                fail(where, e.text, "options outside the row", { rowLeft: Math.round(row.x), rowRight: Math.round(row.x + row.w), optionsLeft: Math.round(parts[0].x), optionsRight: Math.round(last.r) })
            for (let i = 1; i < parts.length; i++)
                if (parts[i - 1].r > parts[i].x + 1)
                    fail(where, e.text, "options cover each other", { a: parts[i - 1].name, b: parts[i].name, aRight: Math.round(parts[i - 1].r), bLeft: Math.round(parts[i].x) })
        })
    }
    // #453: every row and control of a page lies inside the screen. A row that cannot shrink (the Layout page's view buttons,
    // Save View and Reset beside them) makes Qt lay the whole page out wider than the screen, so each right-hand control (switch,
    // "+", the UI Scale options) sat off the screen edge. Window pixels, so it holds at every UI Scale.
    readonly property var edgeNames: ["ViewPresetButton", "SaveCurrentViewButton", "ResetCurrentViewButton", "Entry_Switch",
                                      "ListEntryButton", "decButton", "incButton"]
    function bounds(win, where) {
        let n = 0
        const scope = scopeOf(win)
        walkVisible(scope, function(e) {
            if (!(e.width > 0) || !(e.height > 0)) return
            const row = e.objectName === "Preferences_Entry"
            if (!row && probe.edgeNames.indexOf(e.objectName) < 0) return
            const b = box(e, win)
            n++
            if (b.x >= -1 && b.x + b.w <= win.width + 1) return
            const key = where + "|edge|" + e.objectName + "|" + (e.text || "") + "|" + Math.round(b.x)
            if (probe.counted[key]) return
            probe.counted[key] = true
            fail(where, e.text || e.objectName, "outside the screen", { object: e.objectName, left: Math.round(b.x), right: Math.round(b.x + b.w),
                                                                       screenWidth: win.width })
        })
        const pill = first(scope, "ViewPresetButton")
        const save = first(scope, "SaveCurrentViewButton")
        const reset = first(scope, "ResetCurrentViewButton")
        if (pill && save && reset) {
            // The view buttons: window pixels of each, and whether Save View / Reset sit on a second line.
            const bp = box(pill, win), bs = box(save, win), br = box(reset, win)
            console.log("OVERLAP-PROBE VIEWROW " + where + " | pill=" + Math.round(bp.w) + " save=" + Math.round(bs.w) + " reset=" + Math.round(br.w)
                        + " lines=" + (bs.y > bp.y + bp.h / 2 ? 2 : 1))
            if (br.y > bs.y + bs.h / 2 || bs.x + bs.w > br.x + 1)
                fail(where, "view buttons", "Save View and Reset Current View overlap", { saveRight: Math.round(bs.x + bs.w), resetLeft: Math.round(br.x) })
            // The row is as tall as its lines (80 px each, the stock row's height) and no taller: a one-line row that grows to the
            // page's two-line maximum pushes everything below it down. Only our row has scStacked; stock's RowLayout has none.
            let tab = pill.parent
            while (tab && tab.scStacked === undefined) tab = tab.parent
            if (tab) {
                const lines = bs.y > bp.y + bp.h / 2 ? 2 : 1
                console.log("OVERLAP-PROBE VIEWROW height=" + Math.round(tab.height) + " lines=" + lines)
                if (Math.abs(tab.height - 80 * lines) > 1)
                    fail(where, "view buttons", "the view row is taller than its lines", { height: Math.round(tab.height), want: 80 * lines })
            }
        }
        console.log("OVERLAP-PROBE GEOMETRY " + where + " | screen=" + win.width + "x" + win.height + " narrow=" + PlanckGUI.views.controlCenter.narrow
                    + (pill ? " scale=" + sx(pill, win).toFixed(3) : "") + " checked=" + n)
    }
    // ---- Text, buttons and headers on every page (#453, UI Scale): found by painted extent, in window pixels --------------------
    // A control or its value text that is clipped, runs off the screen or sits under another is a failure; text that Engine
    // elides with "..." is counted as a warning (stock's own answer when a label is long). One short line per finding.
    function isButton(o) { return o.down !== undefined && o.checkable !== undefined && typeof o.clicked === "function" }
    // A slider is a control a label must not run under either (Spanish "Realimentacion de Fader Echo" ran under its slider at UI Scale 110 %).
    function isSlider(o) { return o.objectName === "ControlCenterSlider" }
    function isText(o) { return typeof o.contentWidth === "number" && typeof o.text === "string" && o.elide !== undefined && o.wrapMode !== undefined }
    function inside(o, a) {
        for (let p = o.parent; p; p = p.parent) if (p === a) return true
        return false
    }
    // Where a Text paints: its content (not its box), placed by its alignment and padding, in both directions. A text box is often taller
    // than its glyphs (a row's label fills the row), so two labels can share a box and still not touch.
    function painted(t, win) {
        const b = box(t, win), s = sx(t, win), sy_ = sy(t, win)
        const w = Math.min(t.contentWidth, 4000) * s
        const h = typeof t.contentHeight === "number" ? Math.min(t.contentHeight, 4000) * sy_ : b.h
        const pl = (t.leftPadding || 0) * s, pr = (t.rightPadding || 0) * s, pt = (t.topPadding || 0) * sy_, pb = (t.bottomPadding || 0) * sy_
        const al = t.horizontalAlignment, av = t.verticalAlignment
        const innerW = b.w - pl - pr, innerH = b.h - pt - pb
        const x = al === Text.AlignRight ? b.x + b.w - pr - w : (al === Text.AlignHCenter ? b.x + pl + (innerW - w) / 2 : b.x + pl)
        const y = av === Text.AlignBottom ? b.y + b.h - pb - h : (av === Text.AlignVCenter ? b.y + pt + (innerH - h) / 2 : b.y + pt)
        return { x: x, r: x + w, y: y, b: y + h, h: h, box: b }
    }
    // What a person sees of an item also depends on its ancestors' opacity: a subtree at 0 draws nothing (a cross-fade, a hidden page).
    function opacityOf(o) {
        let a = 1
        for (let p = o; p; p = p.parent) if (typeof p.opacity === "number") a *= p.opacity
        return a
    }
    // A clipping item that scrolls (a Flickable or a list with more content than it shows, or one scrolled away from its top): what it
    // cuts at its top or bottom edge is further up or down, and the probe reaches it by scrolling. Any other clipping item has a fixed size,
    // and what it cuts off stays cut off.
    function scrolls(p) {
        return typeof p.contentY === "number" && typeof p.contentHeight === "number"
            && (p.contentHeight > p.height + 0.5 || Math.abs(p.contentY - (p.originY || 0)) > 0.5)
    }
    // What the clipping ancestors (and a self-clipping Text) let through, in window pixels: x/r and y/b for all of them; oy/ob only for the
    // nearest scroll viewport and the clipping items above it (a row beyond them is scrolled away, not cut off); fy/fb for the fixed-size
    // clipping items between the item and that viewport (a text they cut is cut off for good). A clipping item with no width or no height
    // lets nothing through (Qt clips to an empty rectangle): the item is not drawn at all (empty).
    function view(o, win) {
        const v = { x: 0, r: win.width, y: 0, b: win.height, oy: 0, ob: win.height, fy: -Infinity, fb: Infinity, by: null, fby: null, empty: false }
        let outer = false
        for (let p = o.clip === true ? o : o.parent; p; p = p.parent) {
            if (p.clip !== true) continue
            const b = box(p, win)
            if (!(b.w > 0) || !(b.h > 0)) {
                v.empty = true
                continue
            }
            const nx = Math.max(v.x, b.x), nr = Math.min(v.r, b.x + b.w)
            if (nx > v.x || nr < v.r || !v.by) v.by = p
            v.x = nx
            v.r = nr
            v.y = Math.max(v.y, b.y)
            v.b = Math.min(v.b, b.y + b.h)
            if (!outer && scrolls(p)) outer = true
            if (outer) {
                v.oy = Math.max(v.oy, b.y)
                v.ob = Math.min(v.ob, b.y + b.h)
            } else {
                if (b.y > v.fy || b.y + b.h < v.fb || !v.fby) v.fby = p
                v.fy = Math.max(v.fy, b.y)
                v.fb = Math.min(v.fb, b.y + b.h)
            }
        }
        return v
    }
    function nameOf(p) { return p && p.objectName ? p.objectName : "item" }
    // The part of a box a clipping ancestor lets through (window pixels): two items collide only where both are drawn, so a row half scrolled
    // under the tab bar is not "over" the tab bar.
    function clipTo(k, v) {
        const x = Math.max(k.x, v.x), y = Math.max(k.y, v.y)
        return { x: x, y: y, w: Math.max(0, Math.min(k.x + k.w, v.r) - x), h: Math.max(0, Math.min(k.y + k.h, v.b) - y) }
    }
    function label(t) { return String(t.text !== undefined ? t.text : t.objectName).replace(/<[^>]*>/g, "").replace(/\s+/g, " ").substring(0, 36) }
    // A finding is counted once per run: a header (the sub-tab bar) is on every page of its tab, a row only on its own.
    function tfail(where, what, t, extra) {
        const key = what + "|" + t + "|" + (extra || "")
        if (probe.counted[key]) return
        probe.counted[key] = true
        probe.bad++
        probe.pageBad++
        // Engine's log cuts long messages: the numbers come before the text.
        if (probe.pageBad <= 40) console.log("OVERLAP-PROBE TEXT FAIL " + what + (extra ? " [" + extra + "]" : "") + " " + where + " | " + t)
    }
    function twarn(where, what, t) {
        const key = "warn|" + what + "|" + t
        if (probe.counted[key]) return
        probe.counted[key] = true
        probe.warn++
        probe.pageWarn++
        if (probe.pageWarn <= 12) console.log("OVERLAP-PROBE TEXT WARN " + what + " " + where + " | " + t)
    }
    property int pageBad: 0
    property int pageWarn: 0
    function scanText(win, where) {
        probe.pageBad = 0
        probe.pageWarn = 0
        const scope = scopeOf(win)
        const items = [], buttons = []
        walkVisible(scope, function(o) {
            if (!(o.width > 0) || !(o.height > 0)) return
            if (isText(o) && o.text.trim().length) items.push(o)
            else if (isButton(o) || isSlider(o)) buttons.push(o)
        })
        const texts = []
        for (const o of items) {
            const r = painted(o, win), v = view(o, win)
            // Only what a person can see now: a row scrolled out of its Flickable is not clipped, it is further down. Seen is measured
            // against the scroll viewport only, so a label that a fixed-size parent cuts in half is still looked at (and fails below).
            const seen = Math.min(r.b, v.ob) - Math.max(r.y, v.oy)
            if (v.empty || !(seen > 0.5 * r.h) || !(r.r > r.x)) continue
            // The drawn part of the text: what the clipping ancestors let through.
            const rc = { x: Math.max(r.x, v.x), r: Math.min(r.r, v.r), y: Math.max(r.y, v.y), b: Math.min(r.b, v.b) }
            rc.h = rc.b - rc.y
            texts.push({ o: o, r: r, rc: rc, v: v })
            probe.texts++
            const name = label(o)
            if (r.x < -1 || r.r > win.width + 1)
                tfail(where, "text off the screen", name, "left=" + Math.round(r.x) + " right=" + Math.round(r.r) + " screen=" + win.width)
            else if (r.r > v.r + 1 || r.x < v.x - 1)
                tfail(where, "text clipped by its parent", name, "right=" + Math.round(r.r) + " clip=" + Math.round(v.r) + " by=" + nameOf(v.by))
            else if (r.b > v.fb + 2 || r.y < v.fy - 2)
                tfail(where, "text cut off by a fixed-size parent", name, (r.b > v.fb + 2 ? "bottom=" + Math.round(r.b) + " clip=" + Math.round(v.fb)
                                                                                         : "top=" + Math.round(r.y) + " clip=" + Math.round(v.fy)) + " by=" + nameOf(v.fby))
            else if (o.truncated === true)
                twarn(where, "text elided", name)
        }
        // Text over text (a sub-tab label running into its neighbour).
        for (let i = 0; i < texts.length; i++)
            for (let j = i + 1; j < texts.length; j++) {
                const a = texts[i].rc, b = texts[j].rc
                const w = Math.min(a.r, b.r) - Math.max(a.x, b.x)
                const h = Math.min(a.b, b.b) - Math.max(a.y, b.y)
                // Two different texts on the same spot are a collision like any other: no pair is exempt by where it sits.
                if (w > 3 && h > 0.4 * Math.min(a.h, b.h))
                    tfail(where, "text over text", label(texts[i].o), "and " + label(texts[j].o) + " by " + Math.round(w))
            }
        // A button's text lies inside the button (the Profile page's "Guardar en mi unidad" ran 7 px out of its own button).
        for (const t of texts) {
            let btn = null
            for (let p = t.o.parent; p && !btn; p = p.parent) if (isButton(p)) btn = p
            if (!btn) continue
            const k = box(btn, win)
            if (t.r.r > k.x + k.w + 1.5 || t.r.x < k.x - 1.5)
                tfail(where, "text wider than its button", label(t.o), "over by " + Math.round(Math.max(t.r.r - k.x - k.w, k.x - t.r.x)))
        }
        // Text under a button it does not belong to; buttons over buttons.
        const boxes = []
        for (const b of buttons) {
            const k = box(b, win), v = view(b, win)
            if (v.empty || Math.min(k.y + k.h, v.b) - Math.max(k.y, v.y) < 0.5 * k.h) continue
            boxes.push({ b: b, k: k, c: clipTo(k, v) })
            if (k.x + k.w > win.width + 1 || k.x < -1)
                tfail(where, "button off the screen", label(b), "left=" + Math.round(k.x) + " right=" + Math.round(k.x + k.w))
            else if (k.x + k.w > v.r + 1 || k.x < v.x - 1)
                tfail(where, "button clipped by its parent", label(b), "right=" + Math.round(k.x + k.w) + " clip=" + Math.round(v.r))
        }
        for (let i = 0; i < boxes.length; i++) {
            for (let j = i + 1; j < boxes.length; j++) {
                const a = boxes[i], b = boxes[j]
                if (inside(a.b, b.b) || inside(b.b, a.b)) continue
                const w = Math.min(a.c.x + a.c.w, b.c.x + b.c.w) - Math.max(a.c.x, b.c.x)
                const h = Math.min(a.c.y + a.c.h, b.c.y + b.c.h) - Math.max(a.c.y, b.c.y)
                if (w > 3 && h > 3) tfail(where, "buttons over buttons", label(a.b), "and " + label(b.b) + " by " + Math.round(w))
            }
            for (const t of texts) {
                const a = boxes[i]
                if (inside(t.o, a.b)) continue
                const w = Math.min(a.c.x + a.c.w, t.rc.r) - Math.max(a.c.x, t.rc.x)
                const h = Math.min(a.c.y + a.c.h, t.rc.b) - Math.max(a.c.y, t.rc.y)
                if (w > 3 && h > 0.4 * Math.min(t.rc.h, a.c.h))
                    tfail(where, isSlider(a.b) ? "text under a slider" : "text under a button", label(t.o), (isSlider(a.b) ? "slider " : "button ") + label(a.b) + " by " + Math.round(w))
            }
        }
        // The sub-tab bar of Profile and Settings: what each tab wants and how many lines the bar took (once per tab).
        const bar = first(scope, "ControlCenter_SubTabBar")
        const barKey = "subtabs|" + where.split(" > ")[0]
        if (bar && !probe.counted[barKey]) {
            probe.counted[barKey] = true
            const w = []
            walkVisible(bar, function(o) { if (o.objectName === "ControlCenter_SubTab") w.push(Math.round(o.implicitWidth)) })
            const bb = box(bar, win)
            walkVisible(bar, function(o) {
                if (o.objectName !== "ControlCenter_SubTab") return
                const k = box(o, win)
                if (k.y + k.h > bb.y + bb.h + 1 || k.y < bb.y - 1)
                    tfail(where, "tab outside its bar", label(o), "bottom=" + Math.round(k.y + k.h) + " bar=" + Math.round(bb.y + bb.h))
            })
            console.log("OVERLAP-PROBE SUBTABS " + where + " | bar=" + Math.round(bar.width) + " implicit=" + w.join(",") + " lines=" + Math.round(bar.height / 64))
        }
        console.log("OVERLAP-PROBE TEXTPAGE " + where + " | texts=" + texts.length + " buttons=" + boxes.length + " fail=" + probe.pageBad + " warn=" + probe.pageWarn)
    }
    // ---- Scrolling: a page longer than the screen is walked to its end, one viewport at a time ------------------------------------
    // The scrollable of the page: stock's own tab content (FlickableTabContent, which registers itself as the control center's current
    // flickable). Nothing else is scrolled: the Control Center panel and its tiles are not pages (setting their contentY closed the panel).
    // Any height counts: a short viewport takes more looks, it is not skipped.
    function scroller(win) {
        const fl = first(scopeOf(win), "ControlCenter_TabContent")
        return fl && typeof fl.contentY === "number" && typeof fl.contentHeight === "number" && fl.height > 0 && opacityOf(fl) >= 0.05 ? fl : null
    }
    // The tiles are a plain Item. Profile's Deck Colors is a Loader: its actual picker must have loaded and be visible.
    function fixedPage(win, tab) {
        const scope = first(win, "ControlCenterTabView")
        if (!scope) return false
        if (tab === 0) {
            const tiles = first(scope, "ControlCenter_TabContent")
            return tiles && tiles.contentY === undefined && tiles.width > 0 && tiles.height > 0
        }
        if (tab !== 2) return false
        let found = false
        walkVisible(scope, function(o) {
            if (o.colorSelectEntry !== "ConsoleColorSelect" && o.colorSelectEntry !== "PlayerColorSelect") return
            const picker = o.item
            if (picker && picker.visible && opacityOf(picker) >= 0.05 && picker.width > 0 && picker.height > 0) found = true
        })
        return found
    }
    // The last contentY of the page: the content end sits on the viewport bottom.
    function scrollEnd(fl) {
        return (fl.originY || 0) + fl.contentHeight - fl.height + (fl.bottomMargin || 0)
    }
    // Where the next look goes: 80 % of a viewport further (so a row at the edge is seen whole once); null once the look is at the end.
    // Looks before the last stay at least 12 px short of the end: a Flickable at its end reports atYEnd, which makes the Control Center
    // drawer draggable (stock ControlCenter.qml keepFlickableInteractive), and in the headless sandbox a phantom edge drag can then pull
    // the drawer shut. The last look lands exactly on the end, so the bottom of every page is checked; the drawer check before every look
    // (see lose) catches a drawer pulled shut there.
    function nextScroll(fl) {
        const end = scrollEnd(fl)
        if (!(fl.contentY < end - 0.5)) return null
        const next = fl.contentY + 0.8 * fl.height
        return next < end - 12 ? next : end
    }
    // How far a fixed-size clipping parent (or the screen) cuts into the page viewport itself, in window pixels: a row beyond such a cut
    // would be dropped as scrolled away by every look, so the page could never be seen to its end.
    function viewportCut(fl, win) {
        const k = box(fl, win)
        let top = 0, bottom = win.height
        for (let p = fl.parent; p; p = p.parent) {
            if (p.clip !== true) continue
            const b = box(p, win)
            top = Math.max(top, b.y)
            bottom = Math.min(bottom, b.y + b.h)
        }
        return Math.max(0, top - k.y, k.y + k.h - bottom)
    }
    // The page has been looked at down to its end.
    function atEnd(fl) {
        return !(fl.contentY < scrollEnd(fl) - 0.5)
    }
    function open(win, tab, sub) {
        PlanckGUI.views.controlCenter.openTab([ControlCenterTabNameControlCenter, ControlCenterTabNameLayout,
                                               ControlCenterTabNameUserProfile, ControlCenterTabNameSettings][tab])
        const sb = subTabs(win)
        if (sub >= 0 && sb.bar) sb.bar.currentIndex = sub
    }
    // The visible sub-tab bar and the tab view that owns its model (the bar's own count stays 0).
    function subTabs(win) {
        const bar = first(scopeOf(win), "ControlCenter_SubTabBar")
        let view = bar ? bar.parent : null
        while (view && view.tabs === undefined) view = view.parent
        const tabs = view ? view.tabs : null // a ListModel on Settings, a string list on Profile
        const count = !tabs ? 0 : (tabs.count !== undefined ? tabs.count : tabs.length)
        const names = []
        if (typeof count === "number" && isFinite(count) && count === Math.floor(count)) {
            for (let i = 0; i < count; i++) {
                const row = typeof tabs.get === "function" ? tabs.get(i) : tabs[i]
                const name = typeof row === "string" ? row : row && row.display
                if (typeof name !== "string" || !name.trim()) return {bar: bar, names: []}
                names.push(name)
            }
        }
        return {bar: bar, names: names}
    }
    function pageName(win, tab, sub) {
        const t = sub >= 0 ? (subTabs(win).names[sub] || String(sub)) : ""
        return ["Control Center", "Layout", "Profile", "Settings"][tab] + (t ? " > " + t : "")
    }
    function advance(win, s) {
        const page = probe.pageName(win, s[0], s[1])
        const fl = probe.measured
        const next = fl && probe.scrollN < probe.maxLooks ? probe.nextScroll(fl) : null
        if (next !== null) {
            const live = probe.scroller(win)
            if (live) live.contentY = next
            probe.scrollTarget = next
            probe.scrollN++
            probe.scrolled++
            probe.settleTick = probe.tick
            return
        }
        if (fl && (probe.scrollN > 0 || fl.contentHeight > fl.height + 0.5)) {
            const top = fl.originY || 0
            const total = Math.max(1, Math.round(fl.contentHeight + (fl.bottomMargin || 0)))
            const covered = Math.min(total, Math.round(probe.coveredEnd))
            const pct = Math.min(100, Math.floor(100 * covered / total))
            console.log("OVERLAP-PROBE SCROLLED " + page + " | viewports=" + (probe.scrollN + 1) + " covered=" + covered + "/" + total + " (" + pct + "%)")
            if (!probe.atEnd(fl)) {
                probe.fail(page, page, "scroll hit the viewport cap before the end", { contentY: Math.round(fl.contentY), end: Math.round(probe.scrollEnd(fl)) })
                probe.uncovered++
                console.log("OVERLAP-PROBE UNCOVERED " + page + " | checked down to " + covered + " of " + total)
            }
            const live = probe.scroller(win)
            if (live) live.contentY = top
        }
        probe.nextStep()
    }
    // The drawer was found shut, or the page was not where this look scrolled it (openTab resets the scroll): nothing is measured. The drawer
    // is reopened and the look repeated at the same position; the third loss in a row on one look fails the page and counts it as not covered,
    // so a lost drawer can never end in a zero-failure summary.
    function lose(win, s, page, where, why) {
        const cc = PlanckGUI.views.controlCenter
        probe.lost++
        probe.redo++
        if (probe.redo > 2) {
            probe.fail(page, page, "page not covered: " + why + " at every try", { at: where, drag: cc.dragPosition, isOpen: cc.isOpen })
            probe.uncovered++
            console.log("OVERLAP-PROBE UNCOVERED " + page + " | lost at " + where)
            // The first look of a tab is where its sub-tabs and the next tab are queued: give up on this page, not on the tabs after it.
            if (s[1] <= 0 && probe.scrollN === 0) {
                if (s[0] === 1) probe.steps.push([2, 0])
                if (s[0] === 2) probe.steps.push([3, 0])
                if (s[0] === 2 || s[0] === 3) console.log("OVERLAP-PROBE UNCOVERED " + page + " | its other sub-tabs were not counted")
            }
            const fl = probe.scroller(win)
            if (fl) fl.contentY = fl.originY || 0
            probe.nextStep()
            return
        }
        // Engine's log cuts long messages: the numbers come first.
        console.log("OVERLAP-PROBE LOST try=" + (probe.redo + 1) + " drag=" + Math.round(100 * cc.dragPosition) / 100 + " isOpen=" + cc.isOpen + " | " + why + " | " + where)
        probe.reopening = true
        probe.selected = false
        probe.closing = false
        probe.opening = false
        probe.openTick = probe.tick
    }
    function nextStep() {
        probe.scrollN = 0
        probe.scrollTarget = 0
        probe.positioned = false
        probe.coveredEnd = 0
        probe.measured = null
        probe.redo = 0
        probe.reopening = false
        probe.step++
        probe.stepTick = probe.tick
        probe.openTick = probe.tick
        probe.selected = false
        probe.closing = false
        probe.opening = false
        if (probe.step >= probe.steps.length) {
            probe.done()
            probe.step = -100
        }
    }
    // The summary doc-shots.sh reads: it passes only with bad=0 and uncovered=0 (lost counts the looks repeated after a lost drawer).
    function done() {
        // The fields doc-shots.sh tests come first: Engine cuts a log message after about 116 characters.
        console.log("OVERLAP-PROBE DONE rows=" + probe.rows + " bad=" + probe.bad + " uncovered=" + probe.uncovered + " lost=" + probe.lost
                    + " warn=" + probe.warn + " texts=" + probe.texts + " scrolled=" + probe.scrolled + " pages=" + probe.pages)
    }
    Timer {
        interval: 400; repeat: true; running: true
        onTriggered: {
            probe.tick++
            const win = probe.Window.window ? probe.Window.window.contentItem : null
            if (!win) return
            if (probe.grabbing) {
                if (++probe.grabTicks < 15) return
                probe.grabbing = false
            }
            if (probe.pendingAdvance) {
                probe.pendingAdvance = false
                if (probe.step >= 0 && probe.step < probe.steps.length) probe.advance(win, probe.steps[probe.step])
                return
            }
            if (PlanckGUI.views.outOfBoxUpdateScreenShowing) PlanckGUI.views.outOfBoxUpdateScreenShowing = false
            if (PlanckGUI.views.onBoardingController) PlanckGUI.views.onBoardingController.close()
            PlanckGUI.views.prompts.drop("StemsDownload")
            // Close startup dialogs only before opening the Control Center: /GUI/CloseDialogs closes the Control Center drawer itself.
            if (probe.tick < 8) {
                Planck.getProperty("/GUI/CloseDialogs").translator.state = true
            }
            probe.walkVisible(win, function(o) {
                if ((o.objectName === "DismissButton" || o.objectName === "NextButton") && typeof o.clicked === "function") o.clicked()
            })
            if (probe.tick < 8) return
            if (probe.step === -1) {
                probe.step = 0
                probe.stepTick = probe.tick
                probe.openTick = probe.tick
            }
            // Engine ignores openTab while its start-up screens close, so the drawer is driven by a small state
            // machine before each page (close fully, then open) and only at a step boundary, or to repeat a look that
            // found the drawer lost: openTab mid-scroll resets the scroll, and a half-open drawer stalls the step window.
            const s = probe.step >= 0 ? probe.steps[probe.step] : (probe.step === -100 ? [1, -1] : null)
            const cc = PlanckGUI.views.controlCenter
            if (s && (probe.scrollN === 0 || probe.reopening)) {
                if (probe.closing) {
                    if (cc.dragPosition < 0.05 || !cc.isOpen) {
                        probe.closing = false
                        probe.opening = true
                        probe.phaseTick = probe.tick
                        probe.open(win, s[0], s[1])
                    }
                    return
                }
                if (probe.opening) {
                    probe.open(win, s[0], s[1]) // ask again each tick while the start-up screens swallow openTab
                    if (cc.dragPosition >= 0.99) {
                        probe.opening = false
                        probe.openFails = 0
                        probe.openTick = probe.tick
                    } else if (probe.tick > probe.phaseTick + 40) {
                        probe.openFails++
                        if (probe.openFails >= 2 || probe.step === -100) {
                            if (probe.step === -100) {
                                // The final screenshot: the page checks already ran; grab whatever is there and finish.
                                running = false
                                win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png"); console.log("OVERLAP-PROBE SHOT-SAVED"); Qt.quit() })
                                return
                            }
                            console.log("OVERLAP-PROBE FAIL the Control Center did not open | drag=" + cc.dragPosition + " isOpen=" + cc.isOpen + " step=" + probe.step + " scrollN=" + probe.scrollN)
                            probe.bad++
                            probe.uncovered += probe.steps.length - probe.step
                            probe.scrollN = 0
                            probe.step = probe.steps.length
                            probe.done()
                            probe.step = -100
                            probe.stepTick = probe.tick
                            probe.openTick = probe.tick
                            probe.selected = false
                            probe.closing = false
                            probe.opening = false
                        } else {
                            console.log("OVERLAP-PROBE the Control Center will not open | drag=" + cc.dragPosition + " isOpen=" + cc.isOpen + " step=" + probe.step + " attempt=" + probe.openFails)
                            probe.opening = false
                            probe.closing = true
                            cc.close()
                            probe.phaseTick = probe.tick
                        }
                    }
                    return
                }
                if (cc.dragPosition < 0.99) {
                    if (probe.selected && probe.step >= 0) {
                        // Opened and selected for this look, then shut before it: a lost look like any other (counted, at most two repeats).
                        const lostPage = probe.pageName(win, s[0], s[1])
                        probe.lose(win, s, lostPage, probe.scrollN > 0 ? lostPage + " @" + probe.scrollN : lostPage, "the Control Center was shut")
                        return
                    }
                    // Partially open, or logically open but physically shut: close first for a clean open.
                    if (cc.dragPosition > 0.05 || cc.isOpen) {
                        probe.closing = true
                        cc.close()
                        probe.phaseTick = probe.tick
                    } else {
                        probe.opening = true
                        probe.phaseTick = probe.tick
                        probe.open(win, s[0], s[1])
                    }
                    return
                }
                // Fully open: select the tab and sub-tab for this step once, then let the page settle.
                if (!probe.selected) {
                    probe.selected = true
                    probe.open(win, s[0], s[1])
                    probe.openTick = probe.tick
                }
            }
            if (s && probe.tick < probe.openTick + 4) return
            if (probe.reopening) {
                // Open again after a lost look: back to where that look was (openTab put the page at its top), then settle and look.
                probe.reopening = false
                const back = probe.scroller(win)
                if (back) back.contentY = probe.scrollN > 0 ? probe.scrollTarget : (back.originY || 0)
                probe.settleTick = probe.tick
                return
            }
            if (probe.tick < probe.settleTick + 2) return // a scrolled or reopened page settles before it is looked at
            if (probe.step === -100) {
                // Back on Layout for the screenshot.
                running = false
                win.grabToImage(function(result) { result.saveToFile("/tmp/shot.png"); console.log("OVERLAP-PROBE SHOT-SAVED"); Qt.quit() })
                return
            }
            if (probe.step >= 0 && probe.step < probe.steps.length) {
                const page = probe.pageName(win, s[0], s[1])
                const where = probe.scrollN > 0 ? page + " @" + probe.scrollN : page
                // Every look, not only the first: measure only with the drawer fully open and the page where this look put it.
                const at = probe.scroller(win)
                const sb = s[1] >= 0 ? subTabs(win) : null
                if (cc.dragPosition < 0.99) {
                    probe.lose(win, s, page, where, "the Control Center was shut")
                    return
                }
                if (!at) {
                    if (probe.scrollN > 0 || !probe.fixedPage(win, s[0])) {
                        probe.lose(win, s, page, where, "the page scroll view was not found")
                        return
                    }
                    console.log("OVERLAP-PROBE NOSCROLL " + page + " | visible fixed page")
                }
                // The model from the first verified look defines the remaining sub-tabs, including after a reopen.
                if (sb && (!sb.bar || !(sb.bar.width > 0 && sb.bar.height > 0) || s[1] >= sb.names.length
                        || (probe.subModels[s[0]] && probe.subModels[s[0]] !== JSON.stringify(sb.names)))) {
                    probe.lose(win, s, page, where, sb.names.length ? "sub-tab bar or model changed" : "no sub-tabs found")
                    return
                }
                if (sb && sb.bar.currentIndex !== s[1]) {
                    probe.lose(win, s, page, where, "sub-tab " + sb.bar.currentIndex + " was shown, not " + s[1])
                    return
                }
                if (at && !probe.positioned) {
                    probe.positioned = true
                    probe.scrollTarget = at.originY || 0
                    at.contentY = probe.scrollTarget
                    probe.settleTick = probe.tick
                    return
                }
                const start = at ? at.contentY - (at.originY || 0) : 0
                if ((!at && probe.positioned) || (at && !(Math.abs(at.contentY - probe.scrollTarget) <= 0.5
                        && start <= probe.coveredEnd + 0.5 && (probe.scrollN > 0 || Math.abs(start) <= 0.5)))) {
                    probe.lose(win, s, page, where, "the page was not at its scroll position")
                    return
                }
                if (at && !probe.counted["viewport|" + page]) {
                    const cut = probe.viewportCut(at, win)
                    if (cut > 1) {
                        probe.counted["viewport|" + page] = true
                        probe.fail(page, page, "the page viewport is cut off by its parent", { by: Math.round(cut) })
                    }
                }
                probe.measured = at ? {contentY: at.contentY, originY: at.originY, height: at.height,
                                       contentHeight: at.contentHeight, bottomMargin: at.bottomMargin} : null
                if (at) probe.coveredEnd = Math.max(probe.coveredEnd, start + at.height)
                const before = probe.rows
                probe.check(win, page)
                probe.bounds(win, where)
                probe.scanText(win, where)
                probe.pages++
                probe.redo = 0
                const flNow = probe.scroller(win)
                console.log("OVERLAP-PROBE PAGE " + where + " rows=" + (probe.rows - before)
                            + (flNow ? " | scroll=" + Math.round(flNow.contentY) + "/" + Math.max(0, Math.round(flNow.contentHeight - flNow.height)) : ""))
                // The Profile and Settings sub-tab counts are known once their tab is open.
                if (s[1] <= 0 && probe.scrollN === 0) {
                    if (sb) probe.subModels[s[0]] = JSON.stringify(sb.names)
                    const n = sb ? sb.names.length : 0
                    for (let i = 1; i < n; i++) probe.steps.push([s[0], i])
                    if (s[0] === 1) probe.steps.push([2, 0])
                    if (s[0] === 2) probe.steps.push([3, 0])
                }
                // File names are ASCII (a page name can hold "/" or Chinese): step number, tab, sub-tab and scroll position.
                // Wait for grabToImage to complete before scrolling or changing tab so the shot captures the checked view.
                if (probe.pageShots) {
                    const shotName = "/tmp/probe-shots/" + ("0" + probe.shotIndex++).slice(-2) + "-t" + s[0] + "-s" + s[1] + (probe.scrollN > 0 ? "-sc" + probe.scrollN : "") + ".png"
                    probe.grabbing = true
                    probe.grabTicks = 0
                    probe.pendingAdvance = true
                    win.grabToImage(function(result) { result.saveToFile(shotName); probe.grabbing = false })
                    return
                }
                probe.advance(win, s)
            }
        }
    }
}
