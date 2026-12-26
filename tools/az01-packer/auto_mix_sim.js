// A unit that is only as real as Auto Mix needs it (#578): decks that play, a list that Continue and NextTrack go by, SYNC, a hook that answers.
// test_auto_mix_ui.py hands it tools/ui-mod/auto_mix.qml and a scenario. Time is simulated: a tick is a tick of the page's own timer.
"use strict"
const assert = require("node:assert/strict")

function load(source, env) {
    const root = Object.assign({}, env)
    root.root = root
    const run = body => new Function("root", "with (root) { return (" + body + ") }")
    // functions
    const at = /^\tfunction (\w+)(\([^)]*\)) \{/gm
    let m
    while ((m = at.exec(source))) {
        let i = source.indexOf("{", m.index + m[0].length - 1), depth = 0, j = i
        for (; ; j++) { if (source[j] === "{") depth++; else if (source[j] === "}" && --depth === 0) break }
        const text = "function " + m[2] + source.slice(i, j + 1)
        root[m[1]] = run(text)(root)
    }
    // properties of one line, and the two lists that go over two
    for (const p of source.matchAll(/^\t(?:readonly )?property (?:int|real|bool|string|var) (\w+): (.*(?:\n\t\t"[^\n]*)?)$/gm)) {
        const value = p[2].replace(/ \/\/ .*$/, "").trim()
        if (p[1] in root) continue
        if (/^(scContinueMode|scAutoMixOn)$/.test(p[1]) || value.startsWith("{ const p = Planck")) continue
        root[p[1]] = run(value)(root)
    }
    return root
}

function unit(source, opts) {
    const o = Object.assign({board: "JP24", decks: 4, list: [], range: 8, hook: true, syncJump: 0.03, loadMs: 1500, player: false}, opts)
    const sim = {now: 1e6, log: [], fades: [], cont: true, row: -1, mixer: {}, requests: []}
    const deck = () => ({song: null, plays: false, pos: 0, speed: 0.5, hand: 0.5, sync: "Off", master: false, loadingUntil: 0, coming: null, touch: false, key: false, loop: false,
        line: false, stems: true, gain: 1, fade: null, pressed: 0})
    sim.later = []
    sim.deck = [null, deck(), deck(), deck(), deck()]
    const D = sim.deck
    sim.touchMixer = (ch, name, v) => { sim.mixer[ch + name] = v }
    const mix = (ch, name) => sim.mixer[ch + name] === undefined ? 0.5 : sim.mixer[ch + name]
    const pct = d => (D[d].speed - 0.5) * 2 * o.range
    const bpm = d => D[d].song ? D[d].song.bpm * (1 + pct(d) / 100) : 0
    const uri = s => s ? "streaming://x?databaseUuid=u-1&trackId=" + s.id : ""
    const onDeck = s => D.some(x => x && (x.song === s || x.coming === s))
    sim.advance = d => { // Engine's own rule: from the browser's row on (that one too), round the end, over songs that are on a deck
        for (let k = 0; k < o.list.length; k++) {
            const s = o.list[(sim.row + k) % o.list.length]
            if (onDeck(s) || s.gone) continue
            sim.row = (sim.row + k) % o.list.length
            return s
        }
        return null
    }
    sim.load = (d, s, play) => { const x = D[d]; if (!s) return; x.coming = s; x.loadingUntil = sim.now + (s.loadMs === undefined ? o.loadMs : s.loadMs); x.playAfter = !!play }
    const beatOf = d => D[d].song ? (D[d].pos - D[d].song.first) / 60000 * D[d].song.bpm : 0
    sim.beat = beatOf; sim.bpm = bpm
    const props = (d, n) => {
        const x = D[d], s = x.song, rate = 44100
        // As the real Engine does it: the last song's path stays when a deck is emptied. When the next one is loaded, its path is there first, while the deck
        // still says that it has a song (the old one); shortly before it is there the deck has none for a moment (35 ms), and then the new one.
        const lately = x.coming && sim.now > x.loadingUntil - 80, none = x.coming && sim.now > x.loadingUntil - 60
        if (lately) x.name = uri(x.coming); else if (s && !x.coming) x.name = uri(s)
        switch (n) {
        case "Track/SampleRate": return {value: s ? rate : 0}
        case "Track/TrackLength": return {unnormalized: s ? s.len / 1000 * rate : 0}
        case "Track/TrackPosition": return {unnormalized: (sim.stale ? sim.stale[d].pos : x.pos) / 1000 * rate}
        case "Track/SongLoaded": return {state: !!s && !none}
        case "Track/SongLoading": return {state: !!x.coming}
        case "Track/TrackUri": return {string: x.name || ""}
        case "Track/TrackId": return {string: s ? String(s.id) : ""}
        case "Track/TrackNetworkPath": return {string: ""}
        case "Track/FileName": return {string: s ? "song-" + s.id + ".wav" : ""}
        case "PlayState": return {state: sim.stale ? sim.stale[d].plays : x.plays}
        case "Play": return {get state() { return x.plays }, set state(v) { sim.log.push([sim.now, (v ? "play " : "stop ") + d]); if (s && !v) x.latch = false
            if (!v) sim.later.push([sim.now + 40, () => { x.plays = false }]); else x.plays = !!s // a stop takes a moment
            if (v && x.sync !== "Off") { const m = D.findIndex((y, i) => y && i !== d && y.master && y.plays); if (m > 0) x.speed = Math.max(0, Math.min(1, 0.5 + (bpm(m) / s.bpm - 1) * 50 / o.range)) } }}
        case "OriginalBPM": return {unnormalized: s ? s.bpm : 0}
        case "CurrentBPM": return {unnormalized: bpm(d)}
        case "BeatNumber": return {unnormalized: beatOf(d)}
        case "SyncMode": return {string: x.sync}
        case "SpeedRange": return {string: String(o.range)}
        case "DeckIsMaster": return {state: x.master}
        case "Speed": return {get value() { return x.speed }, set value(v) { x.speed = v; sim.speeds = sim.speeds || []; sim.speeds.push([sim.now, d, v]) }, get softValue() { return x.hand }}
        case "ExternalScratchWheelTouch": return {state: x.touch}
        case "Track/KeyLock": return {state: x.key}
        case "Track/LoopEnableState": return {state: x.loop}
        case "Stems/VocalState": case "Stems/BassState": case "Stems/DrumsState": case "Stems/MelodyState": return {state: x.stems}
        case "Track/NudgeForward": case "Track/NudgeBackward": return {state: !!x.nudge}
        case "Track/SlipMode": return {state: false}
        case "Track/SetSongPosition": return {set value(v) { x.pos = v * s.len; sim.log.push([sim.now, "seek " + d + " " + Math.round(x.pos)]) }}
        }
        return null
    }
    const cache = {}
    let modeAt = o.syncMode === undefined ? 0 : o.syncMode // a change of the unit's Sync Mode switches SYNC off on every deck
    sim.syncMode = {entries: ["Bar", "Beat", "Tempo"], get string() { return this.entries[modeAt] },
        get index() { return modeAt }, set index(v) { if (v !== modeAt) { modeAt = v; for (const x of D) if (x) x.sync = "Off" } }}
    const root = load(source, {
        scTr(p) {
            if (p in cache) return cache[p]
            const m = /^\/Engine\/Deck(\d)\/(.*)$/.exec(p), c = /^\/Engine\/Mixer\/Channel(\d)\/(.*)$/.exec(p)
            if (m) return Number(m[1]) > o.decks ? null : props(Number(m[1]), m[2])
            if (c && c[2] === "Line") return {state: D[Number(c[1])].line}
            if (c && c[2] === "Volume/Reverse") return {state: !!sim.mixer[c[1] + c[2]]}
            if (c && c[2].startsWith("Crossfader/Send")) return {state: !!sim.mixer[c[1] + c[2]]}
            if (c) return Number(c[1]) > o.decks ? null : {value: mix(Number(c[1]), c[2])}
            if (p.endsWith("CrossfaderPosition")) return {value: mix(0, "x")}
            if (p === "/GUI/ShowBrowseView") return {state: !!sim.browse}
            if (p === "/Client/Librarian/Collections/CurrentIndex") return {get unnormalized() { return sim.row }}
            return null
        },
        scPress(p) {
            const m = /^\/Engine\/Deck(\d)\/(.*)$/.exec(p), d = Number(m[1])
            sim.log.push([sim.now, "press " + m[2] + " " + d])
            if (m[2] === "Track/NextTrack") sim.load(d, sim.advance(d), !!D[d].latch)
            if (m[2] === "RequestMaster") for (let i = 1; i <= 4; i++) D[i].master = i === d
            if (m[2] === "Sync" && !o.syncDead) { const mode = sim.syncMode.string; sim.later.push([sim.now + 30, () => { D[d].sync = mode === "Tempo" ? "TempoSync" : "BeatOrBarSync" }]) }
            if (m[2] === "UnSync") D[d].sync = "Off"
            if (m[2] === "Unload") { D[d].latch = D[d].plays && !!D[d].song; D[d].song = null } // emptied while it plays: PLAY stays lit, and the next song starts by itself
        },
        scCall(q) { sim.log.push([sim.now, "call " + q]) },
        XMLHttpRequest: function () {
            return {open(method, url) { this.method = method; this.url = new URL(url) }, send() {
                const x = this, q = this.url.searchParams, path = this.url.pathname.split("/").pop()
                sim.requests.push([sim.now, path])
                if (sim.away) { sim.later.push([sim.now + 5, () => { x.readyState = 4; x.status = 0; x.responseText = ""; x.onreadystatechange() }]); return } // stream-sync is starting anew
                const answer = v => sim.later.push([sim.now + 20, () => { x.readyState = 4; x.status = 200; x.responseText = JSON.stringify(v); x.onreadystatechange() }])
                if (path === "fade") {
                    for (let d = 1; d <= 4; d++) if (q.get("d" + d)) {
                        const [kind, ms, keep] = q.get("d" + d).split(":")
                        sim.fades.push([sim.now, d, kind, Number(ms || 0), q.get("apart") === "1"])
                        if (o.hook && !(o.hookDies && sim.fades.length > o.hookDies)) D[d].fade = {kind, ms: Number(ms || 0), keep: Number(keep || 0), at: sim.now, from: D[d].gain}
                    }
                    answer({taken: o.hook && !(o.hookDies && sim.fades.length > o.hookDies)})
                } else {
                    const s = o.list.concat(o.others || []).find(x => String(x.id) === q.get("trackId"))
                    answer(!s || s.unknown || (s.knownAt && sim.now < s.knownAt) ? {known: false} : sim.plan(s, Number(q.get("bars"))))
                }
            }}
        },
        scShadowEmptyObject: {}, scIsPlayerBoard: o.player, scFourDeckRole: o.role || "", scBoard: o.board, scDvsOn: [false, false, false, false, false], scSyncGuardPct: 0,
        scShadowLinePaths: [1, 2, 3, 4].map(n => "/Engine/Mixer/Channel" + n + "/Line"), scOff: () => false,
        scDeckLocked: d => (o.copies || []).includes(d), scShadowVisible: () => false, scAutoMixOn: true,
        scAmSyncPref: sim.syncMode, Planck: {librarianController: {collectionController: {who: () => "Collections"}}},
    })
    sim.root = root
    // what pkg/webui/auto_mix.go says, for a song on a straight grid
    sim.plan = (s, bars) => {
        const bar = 240000 / s.bpm, end = Math.min(s.end || s.len, s.len - 400)
        if (s.wild) return {known: true, lengthMs: s.len, fromMs: end - Math.min(bars * bar, end / 3), toMs: end, beat: false, bpm: s.bpm, inMs: s.first, inBeat: false, inBpm: 0}
        const to = s.first + Math.floor((end - s.first) / bar) * bar
        return {known: true, lengthMs: s.len, fromMs: to - bars * bar, toMs: to, beat: true, bpm: s.bpm, inMs: s.cue || s.first, inBeat: true, inBpm: s.bpm, cue: !!s.cue}
    }
    const f = x => 0.46 * Math.sin(Math.PI / 2 * x) + 0.54 * x
    sim.most = 0; sim.over = 0; sim.quiet = 0; sim.starts = []; sim.pairs = []
    sim.step = ms => { // one step of the unit itself
        sim.now += ms
        const on = [1, 2, 3, 4].filter(d => D[d].plays)
        if (!o.led && on.length === 1 && !D[on[0]].master) for (let i = 1; i <= 4; i++) D[i].master = i === on[0] // a deck that plays alone leads
        for (const e of sim.later.filter(e => e[0] <= sim.now)) { sim.later.splice(sim.later.indexOf(e), 1); e[1]() }
        for (let d = 1; d <= 4; d++) {
            const x = D[d]
            if (x.fade) {
                const t = sim.now - x.fade.at, k = Math.min(1, t / (x.fade.ms || 1)), k60 = Math.min(1, t / 60)
                if (x.fade.kind === "free") { x.gain = x.fade.from + (1 - x.fade.from) * k60; if (k60 >= 1) x.fade = null }
                else if (x.fade.kind === "silent") { x.gain = x.fade.from * (1 - k60); if (t > x.fade.keep) x.fade = {kind: "free", at: sim.now, from: x.gain} }
                else if (x.fade.kind === "in") { x.gain = x.fade.from + (1 - x.fade.from) * f(k); if (k >= 1) x.fade = null }
                else { x.gain = x.fade.from * f(1 - k); if (t > x.fade.ms + x.fade.keep) x.fade = {kind: "free", at: sim.now, from: x.gain} }
            }
            if (x.coming && sim.now >= x.loadingUntil) { x.song = x.coming; x.coming = null; x.pos = x.song.cue || 0; x.plays = !!x.playAfter; if (x.plays) { x.was = true; sim.starts.push([sim.now, d, x.song.id, x.latch ? "by itself" : "continue"]) } }
            if (x.latch && x.plays && x.song && x.gain > 0.02) sim.blip = (sim.blip || 0) + ms // heard, and nobody has pressed PLAY
            if (x.plays && x.song) {
                if (!x.was) sim.starts.push([sim.now, d, x.song.id, "mix"])
                if (!(x.loop && !x.loopRuns)) x.pos += ms * (1 + pct(d) / 100)
                if (x.pos >= x.song.len) { x.pos = x.song.len; x.plays = false; sim.log.push([sim.now, "end " + d]); if (sim.cont) sim.load(d, sim.advance(d), true) }
            }
            x.was = x.plays
        }
        const heard = [1, 2, 3, 4].filter(d => D[d].plays && D[d].gain > 0.02)
        if (heard.length > 1) sim.over += ms
        if (!heard.length) sim.quiet += ms; else { sim.longestQuiet = Math.max(sim.longestQuiet || 0, sim.quiet); sim.quiet = 0 }
        sim.most = Math.max(sim.most, heard.length)
        if (root.scAm.phase === "mix" && heard.length === 2 && root.scAm.inTime) sim.pairs.push([sim.now, beatOf(heard[0]) - beatOf(heard[1])])
    }
    let next = 0
    sim.run = (ms, each) => {
        for (const end = sim.now + ms; sim.now < end;) {
            sim.step(10)
            if (each && each(sim)) return true
            if (sim.now >= next && !sim.frozen && (root.scAutoMixOn || root.scAmQuick)) { root.scAmTick(sim.now); next = sim.now + (root.scAmQuick ? 50 : 250) }
        }
        return false
    }
    // The screen stands still for so long. When it goes on, its first look sees what stood there before: what has changed comes behind it.
    sim.stall = ms => {
        sim.stale = D.map(x => x && {pos: x.pos, plays: x.plays})
        const held = sim.later.splice(0)
        sim.frozen = true; sim.run(ms); sim.frozen = false
        next = sim.now; sim.run(20); sim.stale = null; sim.later.push(...held)
    }
    sim.until = (what, most) => { assert.ok(sim.run(most || 600000, what), "never: " + what); return sim.now }
    sim.begin = (d, i) => { sim.row = i; D[d].song = o.list[i]; D[d].pos = 0; D[d].plays = true; D[d].was = true }
    sim.said = what => sim.log.filter(e => e[1].startsWith(what)).map(e => e[1])
    return sim
}
module.exports = {unit, load}
if (require.main === module) {
    const fs = require("node:fs")
    const source = fs.readFileSync(process.argv[2], "utf8")
    const song = (id, bpm, len, more) => Object.assign({id, bpm, len, first: 200}, more)
    new Function("assert", "make", "song", "source", fs.readFileSync(0, "utf8"))(assert, opts => unit(source, opts), song, source)
}
