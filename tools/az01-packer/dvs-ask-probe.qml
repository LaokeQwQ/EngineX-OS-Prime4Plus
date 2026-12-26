import QtQuick 2.9
import Planck 1.0
import StateMap 1.0

// (Item has a `top` and a `state` of its own.)
// Sandbox only (SBX_ASK=<script> dvs-sandbox.sh): runs the script's questions inside the real Engine, one at a time.
Item {
    id: probe
    property bool busy: false
    readonly property string ctrl: "http://127.0.0.1:18999"

    function opt(p) { try { const q = Planck.getProperty(p); return q ? q.translator : null } catch (e) { return null } }
    function tr(p) { const t = opt(p); if (!t) throw new Error("missing " + p); return t }
    function press(p) { const t = tr(p); t.state = true; t.state = false }
    function roof() { let t = probe; while (t.parent) t = t.parent; return t }
    function pack() { const t = roof(); if (t.scDvsDeck1 !== undefined) return t; for (const c of t.children) if (c.scDvsDeck1 !== undefined) return c; return null }
    function shown(o) { for (let i = o; i; i = i.parent) if (!i.visible || i.opacity === 0) return false; return o.width > 0 }
    function named(name) {
        const out = [], todo = [roof()]
        while (todo.length) { const o = todo.pop(); if (o.objectName === name && shown(o)) out.push(o); for (const c of o.children || []) todo.push(c) }
        return out
    }
    function deckOf(o) {
        for (let i = o; i; i = i.parent) {
            if (typeof i.deckIndex === "number" && i.deckIndex > 0) return i.deckIndex
            if (i.deckData && i.deckData.deckIndex > 0) return i.deckData.deckIndex
        }
        return 0
    }
    // What stands on the screen for this deck.
    function text(name, d) { for (const o of named(name)) if (deckOf(o) === d) return o.text; return null }
    function header(d) { return [String(text("Deck_Bpm", d) || "") + String(text("Deck_Bpm_FractionalText", d) || ""), text("Deck_SpeedInfo_PitchValue", d)] }
    function ms(d, what) { const sr = opt("/Engine/Deck" + d + "/Track/SampleRate"), v = opt("/Engine/Deck" + d + "/Track/" + what); return sr && v && sr.value > 0 ? v.unnormalized / sr.value * 1000 : -1 }
    function num(p) { const t = opt(p); return t ? t.unnormalized : null }
    function look(d) {
        const p = "/Engine/Deck" + d, m = PlanckGUI.views.getPhaseMeter(d - 1), s = fresh[d] || null
        return {at: Date.now(), pos: ms(d, "TrackPosition"), bpm: num(p + "/CurrentBPM"), own: num(p + "/OriginalBPM"), speed: (opt(p + "/SpeedState") || {}).string, fader: (opt(p + "/Speed") || {}).value,
            sync: (opt(p + "/SyncMode") || {}).string, lead: !!(opt(p + "/DeckIsMaster") || {}).state, master: num("/Engine/Master/MasterTempo"), play: !!(opt(p + "/PlayState") || {}).state,
            held: !!(opt(p + "/ExternalScratchWheelTouch") || {}).state, loop: !!(opt(p + "/Track/LoopEnableState") || {}).state, phase: m ? [m.enabled, m.active, m.isAligned, m.phaseOffset] : null,
            shown: header(d), dvs: s ? {pitch: s.pitch, locked: s.locked, heard: s.heard, rec: s.positionMs, seq: s.needleSeq, needle: s.needleMs, profile: s.profile, speed: s.speed, start: s.startSeq} : null}
    }
    // Where the track and its record are, read in one moment, 25 times a second: a busy host answers questions too slowly for that.
    property int watched: 0
    property var seen: []
    property var fz: null // what a check notes down for itself
    property var taken: null
    function watch(d) { seen = []; watched = d }
    function watchEnd() { watched = 0; return seen }
    // Where two decks stand, read in one moment, for as long as `pair` is a list: [clock, deck 1, deck 2]
    property var pair: null
    Timer { interval: 30; repeat: true; running: probe.pair !== null; onTriggered: probe.pair.push([Date.now(), ms(1, "TrackPosition"), ms(2, "TrackPosition")]) }
    // The deck of the other turntable, for the whole of a script (SBX_BESIDE)
    property var far: null
    property int farDeck: 0
    Timer { interval: 400; repeat: true; running: probe.far !== null; onTriggered: probe.far.push([Date.now(), ms(probe.farDeck, "TrackPosition")]) }
    function pairEnd() { const p = pair; pair = null; return p }
    // The decoder's own words, asked for here: the page's copy (scDvsSnap) is up to 2 s old while nothing has changed that the page goes by.
    property var fresh: ({})
    property var freshReq: null
    property bool quiet: false // dvs-freeze-check.py: what is thrown away here counts as well
    Timer {
        interval: 40; repeat: true; running: !probe.quiet
        onTriggered: {
            const r = probe.pack()
            if (probe.freshReq || !r || !r.scDvsStatusUrl) return
            const x = new XMLHttpRequest()
            probe.freshReq = x
            x.onreadystatechange = function() {
                if (x.readyState !== 4) return
                probe.freshReq = null
                try { const m = {}; for (const k of JSON.parse(x.responseText).decks) m[k.deck] = k; probe.fresh = m } catch (e) { return }
                if (!probe.watched) return
                const s = probe.fresh[probe.watched] || {}
                probe.seen.push([ms(probe.watched, "TrackPosition") / 1000, s.locked ? s.positionMs / 1000 : null, s.needleSeq || 0, s.pitch || 0, s.carrierHz || 0, Date.now()])
            }
            x.open("GET", r.scDvsStatusUrl)
            x.send()
        }
    }
    function answer(id, value) {
        const x = new XMLHttpRequest()
        x.onreadystatechange = function() { if (x.readyState === 4) probe.busy = false }
        x.open("POST", ctrl + "/answer?id=" + id)
        x.send(JSON.stringify(value))
    }
    Timer {
        interval: 25; repeat: true; running: true
        onTriggered: {
            if (probe.busy) return
            probe.busy = true
            const x = new XMLHttpRequest()
            x.onreadystatechange = function() {
                if (x.readyState !== 4) return
                if (x.status !== 200 || !x.responseText) { probe.busy = false; return }
                const req = JSON.parse(x.responseText)
                let out
                try { const v = eval(req.js); out = {ok: v === undefined ? null : v} } catch (e) { out = {error: String(e)} }
                probe.answer(req.id, out)
            }
            x.open("GET", probe.ctrl + "/next")
            x.send()
        }
    }
}
