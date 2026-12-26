import QtQuick 2.12

// Open Decks state: the lineup, the current slot and its timer. One instance lives in Engine's
// Overlay layer, created by ControlCenterBlend.qml, so it outlives the panel and any status-bar rebuild.
// The timer is pure QML on the wall clock: it keeps running when the helper is paused (Performance
// Mode); only saving stops, and resumes when the helper is back.
Item {
    id: store
    objectName: "OpenDecks_Store"
    visible: false

    property string helper: "http://127.0.0.1:17872"
    property real debugOffsetMs: 0          // tests move time forward with this
    function now() { return Date.now() + debugOffsetMs }

    // --- lineup and timer (everything below is saved) ---
    property var djs: []                    // [{ id, name, min }]
    property int nextId: 1
    property int defaultMin: 30
    property int current: -1                // slot on now (or ready to start); -1 = none
    property real startedAt: 0              // ms; 0 = current slot not started
    property real pausedAt: 0               // ms; 0 = not paused
    property real pausedMs: 0               // total paused time of the current slot
    property int extraSec: 0                // +/- time added to the current slot
    property bool finished: false           // Next pressed on the last DJ
    property bool borderAlerts: true        // flash the screen border at the warnings
    property int warnMin: 5                 // first (amber) warning; red is fixed at 1 min

    // --- derived ---
    property real tickNow: now()
    onDebugOffsetMsChanged: tickNow = now()
    readonly property bool hasLineup: djs.length > 0
    readonly property bool hasCurrent: current >= 0 && current < djs.length
    readonly property bool active: hasCurrent && startedAt > 0
    readonly property bool paused: active && pausedAt > 0
    readonly property int slotSec: hasCurrent ? djs[current].min * 60 + extraSec : 0
    readonly property real elapsedMs: active ? Math.max(0, (paused ? pausedAt : tickNow) - startedAt - pausedMs) : 0
    readonly property int remainingSec: active ? Math.ceil(slotSec - elapsedMs / 1000) : slotSec
    readonly property real progress: (active && slotSec > 0) ? Math.min(1, elapsedMs / 1000 / slotSec) : 0
    // green above the warning, amber <= warnMin, red <= 1 min, over = past the slot (blinks)
    readonly property string level: !active ? "idle" : remainingSec <= 0 ? "over" : remainingSec <= 60 ? "red" : remainingSec <= warnMin * 60 ? "amber" : "green"
    readonly property string currentName: hasCurrent ? djs[current].name : ""
    readonly property int nextIndex: current + 1
    readonly property string nextName: nextIndex < djs.length ? djs[nextIndex].name : ""
    readonly property string countdownText: remainingSec > 0 ? fmt(remainingSec) : "+" + fmt(-remainingSec)
    readonly property string statusText: {
        if (active) return currentName + "  " + countdownText + (paused ? "  (paused)" : "")
        if (finished) return "Lineup done"
        if (hasCurrent) return "Up: " + currentName
        return nextName ? "Next: " + nextName : ""
    }
    property bool blink: false

    function fmt(sec) {
        var m = Math.floor(sec / 60), s = sec % 60
        return m + ":" + (s < 10 ? "0" : "") + s
    }
    function played(i) { return finished || (hasCurrent && i < current) }
    function levelColor(l) {
        return l === "green" ? "#22c55e" : l === "amber" ? "#f59e0b" : (l === "red" || l === "over") ? "#ef4444" : "#64748b"
    }

    Timer {
        interval: store.paused ? 1000 : 250
        repeat: true
        running: store.active
        triggeredOnStart: true
        onTriggered: store.tickNow = store.now()
    }
    Timer {
        interval: 500
        repeat: true
        running: store.level === "over"
        onTriggered: store.blink = !store.blink
        onRunningChanged: if (!running) store.blink = false
    }

    // --- screen-border alerts (Border.qml, a sibling in the Overlay layer) ---
    // Stage 0 none, 1 amber, 2 red, 3 over. Crossing into a higher stage flashes once; going back
    // (extension) re-arms. Starting, loading or changing the warning never flashes by itself.
    property var border: null
    property int alertStage: 0
    function stageNow() {
        if (!active) return 0
        var r = remainingSec
        return r <= 0 ? 3 : r <= 60 ? 2 : r <= warnMin * 60 ? 1 : 0
    }
    function checkAlerts() {
        var st = stageNow()
        if (st > alertStage && borderAlerts && border && !paused) {
            if (st === 1) border.flash("#f59e0b", 3)
            else if (st === 2) border.flash("#ef4444", 4)
            // stage 3 is the continuous blink, bound in Border.qml
        }
        alertStage = st
    }
    function rearm() { alertStage = stageNow() }
    onRemainingSecChanged: Qt.callLater(checkAlerts)
    onActiveChanged: Qt.callLater(checkAlerts)
    function setBorderAlerts(on) {
        borderAlerts = !!on
        if (!borderAlerts && border) border.stopAll()
        changed()
    }
    function setWarnMin(m) {
        m = Math.round(Number(m))
        warnMin = isNaN(m) ? 5 : Math.max(2, Math.min(30, m))
        rearm()
        changed()
    }
    function testBorder() { if (border) border.flash("#f59e0b", 2) }
    function createBorder() {
        if (border || !parent) return
        var c = Qt.createComponent(Qt.resolvedUrl("Border.qml"))
        if (c.status !== Component.Ready) { console.warn("open-decks: " + c.errorString()); return }
        border = c.createObject(parent, { store: store })
    }
    onParentChanged: createBorder()
    // The manager, created once next to this store in the Overlay layer.
    property var panel: null
    function openPanel() {
        if (panel) { panel.show(); return true }
        var c = Qt.createComponent(Qt.resolvedUrl("Panel.qml"))
        if (c.status !== Component.Ready) { console.warn("open-decks: " + c.errorString()); return false }
        panel = c.createObject(parent, { store: store })
        if (!panel) return false
        panel.show()
        return true
    }
    Component.onDestruction: {
        if (border) border.destroy()
        if (panel) panel.destroy()
    }

    // --- lineup edits ---
    function cleanName(s) {
        s = String(s === undefined || s === null ? "" : s).replace(/[\u0000-\u001f\u007f]/g, " ").trim()
        return s.length > 40 ? s.substring(0, 40).trim() : s
    }
    function clampMin(m) { m = Math.round(Number(m)); return isNaN(m) ? 30 : Math.max(1, Math.min(240, m)) }
    function copyDjs() { return djs.map(function(d) { return { id: d.id, name: d.name, min: d.min } }) }

    function addDj(name) {
        name = cleanName(name)
        if (!name || djs.length >= 100) return false
        var l = copyDjs()
        l.push({ id: nextId, name: name, min: defaultMin })
        nextId += 1
        djs = l
        changed()
        return true
    }
    function removeDj(i) {
        if (i < 0 || i >= djs.length) return
        var l = copyDjs()
        l.splice(i, 1)
        if (i === current) { current = -1; resetTimerFields() }
        else if (i < current) current -= 1
        djs = l
        changed()
    }
    function moveDj(i, dir) {
        var j = i + dir
        if (i < 0 || j < 0 || i >= djs.length || j >= djs.length) return
        var l = copyDjs()
        var t = l[i]; l[i] = l[j]; l[j] = t
        if (current === i) current = j
        else if (current === j) current = i
        djs = l
        changed()
    }
    function setMin(i, m) {
        if (i < 0 || i >= djs.length) return
        var l = copyDjs()
        l[i].min = clampMin(m)
        djs = l
        if (i === current) extraSec = Math.max(extraSec, 60 - l[i].min * 60)
        changed()
    }
    function setDefaultMin(m) { defaultMin = clampMin(m); changed() }
    function clearLineup() { current = -1; resetTimerFields(); finished = false; djs = []; changed() }

    // --- timer ---
    function resetTimerFields() { startedAt = 0; pausedAt = 0; pausedMs = 0; extraSec = 0 }
    function start() {
        if (!djs.length) return
        if (!hasCurrent) current = 0
        resetTimerFields()
        finished = false
        startedAt = now()
        tickNow = startedAt
        rearm()
        changed()
    }
    function pause() { if (active && !paused) { pausedAt = now(); changed() } }
    function resume() {
        if (!paused) return
        pausedMs += now() - pausedAt
        pausedAt = 0
        tickNow = now()
        changed()
    }
    function toggle() { if (!active) start(); else if (paused) resume(); else pause() }
    function next() {
        if (!djs.length) return
        if (current + 1 >= djs.length) {
            current = -1
            resetTimerFields()
            finished = true
            changed()
            return
        }
        current += 1
        start()
    }
    // Make slot i the current one, ready to start (does not start the timer).
    function select(i) {
        if (i < 0 || i >= djs.length) return
        current = i
        resetTimerFields()
        finished = false
        changed()
    }
    function stopTimer() { if (hasCurrent) { resetTimerFields(); changed() } }
    function extend(sec) {
        if (!hasCurrent) return
        extraSec = Math.max(extraSec + sec, 60 - djs[current].min * 60, -240 * 60)
        extraSec = Math.min(extraSec, 240 * 60)
        changed()
    }

    // --- persistence through the helper ---
    property bool loaded: false             // helper state applied (or local edits pushed to it)
    property int rev: 0                     // bumped on every change
    property int savedRev: 0
    property string saveState: "connecting" // connecting, saving, saved, offline
    readonly property bool dirty: rev !== savedRev

    function changed() {
        rev += 1
        if (loaded) saveState = "saving"
        saveTimer.restart()
    }
    function toJSON() {
        return { v: 1, djs: copyDjs(), nextId: nextId, defaultMin: defaultMin,
                 current: current, startedAt: startedAt, pausedAt: pausedAt, pausedMs: pausedMs,
                 extraSec: extraSec, finished: finished, borderAlerts: borderAlerts, warnMin: warnMin }
    }
    function apply(s) {
        if (!s || typeof s !== "object" || s.v !== 1) return
        var l = [], maxId = 0
        if (Array.isArray(s.djs)) {
            for (var i = 0; i < s.djs.length && l.length < 100; ++i) {
                var d = s.djs[i]
                var n = cleanName(d && d.name)
                var id = Math.round(Number(d && d.id))
                if (!n || !(id > 0)) continue
                l.push({ id: id, name: n, min: clampMin(d.min) })
                maxId = Math.max(maxId, id)
            }
        }
        current = -1
        djs = l
        nextId = Math.max(Math.round(Number(s.nextId)) || 1, maxId + 1)
        defaultMin = clampMin(s.defaultMin)
        var num = function(v) { v = Number(v); return v > 0 ? v : 0 }
        startedAt = num(s.startedAt); pausedAt = num(s.pausedAt); pausedMs = num(s.pausedMs)
        extraSec = Math.round(Number(s.extraSec)) || 0
        finished = s.finished === true
        borderAlerts = s.borderAlerts !== false
        var w = Math.round(Number(s.warnMin))
        warnMin = (w >= 2 && w <= 30) ? w : 5
        current = (Number.isInteger(s.current) && s.current >= -1 && s.current < l.length) ? s.current : -1
        if (current < 0) resetTimerFields()
        tickNow = now()
        rearm()
    }
    function request(method, body, done) {
        var xhr = new XMLHttpRequest()
        xhr.open(method, helper + "/state")
        if (body !== null) xhr.setRequestHeader("Content-Type", "application/json")
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            var v = null
            try { v = JSON.parse(xhr.responseText) } catch (e) {}
            done(xhr.status, v)
        }
        xhr.send(body === null ? "" : JSON.stringify(body))
    }
    function tryLoad() {
        request("GET", null, function(code, v) {
            if (code !== 200) { saveState = "offline"; return }
            // Edits made while the helper was not up yet win over what it has stored.
            if (!loaded && !dirty) apply(v)
            loaded = true
            if (dirty) save()
            else saveState = "saved"
        })
    }
    function save() {
        if (!loaded) { tryLoad(); return }
        var r = rev
        saveState = "saving"
        request("PUT", toJSON(), function(code) {
            if (code === 200) {
                savedRev = Math.max(savedRev, r)
                saveState = dirty ? "saving" : "saved"
            } else {
                saveState = "offline"
            }
        })
    }
    Timer { id: saveTimer; interval: 400; onTriggered: store.save() }
    Timer {
        interval: 5000
        repeat: true
        running: store.saveState === "offline" || store.saveState === "connecting"
        onTriggered: store.loaded ? store.save() : store.tryLoad()
    }
    Component.onCompleted: { createBorder(); tryLoad() }
}
