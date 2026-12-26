	// Auto Mix (#578): a second choice beside the official Continue, off by default. With Continue alone the next song of the list starts on the same
	// deck when the last one has ended. With Auto Mix it comes in on a free deck while the last one ends, over 2, 4 or 8 bars, in time with it or not.
	//
	// Continue stays switched on under it and is the safety net: as long as no transition runs, the unit does what it does without us, and whatever is
	// missing (no free deck, no next song, a stream that does not come, a hook that does not answer) ends there.
	//
	// Who does what. Here: when, and on which decks. Engine picks the next song itself (NextTrack on the free deck goes by the same list, the same row
	// and the same rules as Continue, whatever deck it is pressed on). stream-sync knows where a song's sound and its bars are (pkg/webui/auto_mix.go).
	// The hook fades by its own clock (auto_mix.h), before Key Lock and before the mixer: no fader, EQ or filter is moved here.
	//
	// The DJ always wins. Whatever they touch on one of the two decks or their channels ends the automatic at once: both decks come back to their full
	// level within a moment, and nothing is stopped.
	//
	// Where to mix, the glide back to the song's own tempo and the watch on the controls are ideas of Automix DJ by Loris Linic (GPL-3.0-or-later), the
	// Mod for the PRIME GO. While that Mod is on, this stays off.
	property bool scAutoMix: false
	property bool scAutoMixKnown: false // stream-sync has said it once since the start
	property bool scAutoMixSync: true
	property int scAutoMixBars: 4
	property bool scAutoMixReturn: true
	property int scAutoMixReturnBars: 16
	property bool scAutoMixMod: false // the Mod is on (stream-sync)
	readonly property bool scAutoMixOn: scAutoMix && !scAutoMixMod && !!scAmContinue && scAmContinue.state && !scOff("stems") // the gain sits in the Stems reader
	readonly property var scAmContinue: { const p = Planck.getProperty("/Client/Preferences/Profile/Application/AutoPlay"); return p ? p.translator : null }
	readonly property int scContinueMode: !scAmContinue || !scAmContinue.state ? 0 : scAutoMix && !scAutoMixMod ? 2 : 1 // Off, Continue, Auto Mix
	function scContinueChoose(mode) {
		if (mode === 2 && scAutoMixMod) return
		if (scAmContinue && !!scAmContinue.state !== mode > 0) scAmContinue.state = mode > 0
		if (scAutoMix !== (mode === 2)) scCall("autoMix=" + (mode === 2 ? 1 : 0))
	}
	readonly property var scAmSyncPref: { const p = Planck.getProperty("/Client/Preferences/Profile/Application/SyncMode"); return p ? p.translator : null } // Tempo, Beat, Bar
	property int scAmSyncWas: -1 // the unit's own Sync Mode, while it stands on Beat for a transition
	// Engine writes its settings down when the unit is switched off, and at no other time. The mix runs out with the sound.
	Connections { target: root; function onIsQuittingChanged() { if (root.isQuitting) root.scAmSyncBack() } }
	property var scAm: scAmFresh()
	property int scAmTurn: 0 // goes up when the plan ends: answers of the service to an older one are nobody's
	onScAutoMixOnChanged: scAmSwitched()
	onScAutoMixSyncChanged: if (scAm.phase === "wait") scAm.plan = null
	onScAutoMixBarsChanged: if (scAm.phase === "wait") scAm.plan = null
	Timer {
		interval: root.scAmQuick ? 50 : 250
		repeat: true
		running: root.scAutoMixOn || root.scAmQuick
		onTriggered: root.scAmTick(Date.now())
	}
	property int scAmKeepSpeed: 0 // "Restore BPM on Sync Off" (#289) leaves this deck alone once: its SYNC is switched off here, and a jump of the tempo would be heard
	property var scAmPitch: ({}) // decks whose tempo a transition has changed: {was: the deck's own pitch, now: what we have left there}
	property bool scAmQuick: false // a transition is near or runs, or a tempo glides
	property var scAmOwed: ({}) // decks that shall come back to their full level, until the hook has said so: {at: asked for last, n: how often}
	property real scAmNow: 0 // the time of the last look

	readonly property int scAmLeadMs: 40000   // so long before the transition the next song is loaded: a stream has to come, a new song has to be analysed
	readonly property int scAmArmMs: 1500     // and so long before it the free deck is set up, silent
	readonly property int scAmLateMs: 6000    // switched on, or jumped to, near the end of a song: a plain fade that begins so much later
	readonly property int scAmShortestMs: 2000
	readonly property int scAmPlayedMs: 20000 // a song that has played so long since its load has been played
	readonly property int scAmHandsOffMs: 8000 // a deck is free when nobody has touched it for so long
	readonly property int scAmSureLooks: 4    // a jump is seen by so many looks one after the other
	readonly property int scAmRowMs: 5000     // the browser's row has rested for so long
	readonly property int scAmRowLeftMs: 15000 // or there is no more time to wait for it

	function scAmFresh() {
		return {phase: "wait", out: 0, into: 0, song: "", plan: null, asked: false, next: null, inTime: false, looks: 0, at: 0, before: "", glide: null,
			hands: {}, last: {}, coming: null, ours: {}, played: {}, heard: {}, guard: {}, why: "", row: -1, rowAt: 0}
	}
	function scAmSwitched() {
		if (scAutoMixOn) return
		if (scAm.phase === "mix" || scAm.phase === "close") scAmLetGo("off")
		else if (scAm.phase !== "wait") scAmLeave("off") // Continue goes on from here
		scAm.glide = null
		scAmQuick = Object.keys(scAmOwed).length > 0
	}
	function scAmProp(d, name) { return root.scTr("/Engine/Deck" + d + "/" + name) || scShadowEmptyObject }

	// One look at a deck, in milliseconds of its song. rate: how fast it runs against its own tempo.
	function scAmLook(d) {
		const g = name => root.scAmProp(d, name)
		const hz = g("Track/SampleRate").value, len = g("Track/TrackLength").unnormalized, pos = g("Track/TrackPosition").unnormalized
		const own = g("OriginalBPM").unnormalized || 0, bpm = g("CurrentBPM").unnormalized || own
		const known = hz > 0 && len > 0, loaded = !!g("Track/SongLoaded").state && known
		return {
			loaded: loaded,
			loading: !!g("Track/SongLoading").state,
			plays: !!g("PlayState").state && loaded, // a deck that was emptied while it played says so for ever
			// Its path; that of the last song stays when a deck is emptied.
			song: !g("Track/SongLoaded").state ? "" : String(g("Track/TrackUri").string || g("Track/TrackNetworkPath").string || ""),
			len: known ? len / hz * 1000 : 0,
			pos: known ? pos / hz * 1000 : 0,
			own: own, bpm: bpm, rate: own > 0 && bpm > 0 ? bpm / own : 1,
			beat: g("BeatNumber").unnormalized,
			sync: String(g("SyncMode").string || "Off")
		}
	}
	// What only a hand moves on a deck and its channel. Numbers count from three hundredths of their way on: a fader that rests is not quite still.
	readonly property var scAmHandNames: ["ExternalScratchWheelTouch", "Track/KeyLock", "Track/SlipMode", "Track/LoopEnableState", "SpeedRange", "Track/NudgeForward", "Track/NudgeBackward",
		"Stems/VocalState", "Stems/BassState", "Stems/DrumsState", "Stems/MelodyState"]
	readonly property var scAmChannelNames: ["Volume/Level", "Trim/Knob", "Equalizer/EqLow", "Equalizer/EqMid", "Equalizer/EqHigh", "SweepFx/Value",
		"ChannelStrip/Level0", "ChannelStrip/Level1", "ChannelStrip/Level2"] // the last three: the EQ knobs of a unit whose EQ can stand on the Stems
	function scAmHand(d) {
		const v = []
		for (const name of scAmHandNames) {
			const t = root.scTr("/Engine/Deck" + d + "/" + name)
			v.push(!t ? "" : String(t.state) + " " + String(t.string || ""))
		}
		const speed = root.scTr("/Engine/Deck" + d + "/Speed")
		v.push(speed && speed.softValue !== undefined ? speed.softValue : 0) // the fader itself, not the speed that SYNC gives
		if (!scIsPlayerBoard) {
			for (const name of scAmChannelNames) { const t = root.scTr("/Engine/Mixer/Channel" + d + "/" + name); v.push(t && typeof t.value === "number" ? t.value : 0) }
			const x = root.scTr("/Engine/Mixer/CrossfaderPosition")
			v.push(x && typeof x.value === "number" ? x.value : 0)
		}
		return v
	}
	function scAmMoved(was, now) {
		if (!was || was.length !== now.length) return false
		for (let i = 0; i < now.length; i++) {
			if (typeof now[i] === "number" && typeof was[i] === "number") { if (Math.abs(now[i] - was[i]) > 0.03) return true }
			else if (now[i] !== was[i]) return true
		}
		return false
	}

	// The unit's own decks that this may use at all: no copy of another player's deck, no record on it, no turntable or CD player on its channel.
	function scAmUsable(d) {
		if (scIsPlayerBoard && d > 2 && scFourDeckRole === "") return false // four decks on a player: its own two are the ones of its role (scDeckLocked)
		if (!root.scTr("/Engine/Deck" + d + "/PlayState") || scDeckLocked(d) || scShadowVisible(d) || scDvsOn[d]) return false
		const line = scIsPlayerBoard ? null : root.scTr(scShadowLinePaths[d - 1])
		return !(line && line.state)
	}
	// What this deck plays can be heard: its fader is up, and the crossfader does not stand all the way on the other side. Every unit with a mixer says
	// so, the PRIME 4 with its mixer chip too. A player does not know the faders of the mixer it stands beside.
	function scAmOpen(d) {
		if (scIsPlayerBoard) return true
		const v = name => { const t = root.scTr("/Engine/Mixer/" + name); return t && typeof t.value === "number" ? t.value : -1 }
		const on = name => { const t = root.scTr("/Engine/Mixer/" + name); return t ? !!t.state : null }
		const level = v("Channel" + d + "/Volume/Level"), x = v("CrossfaderPosition")
		if (level >= 0 && (on("Channel" + d + "/Volume/Reverse") ? 1 - level : level) < 0.25) return false // SYSTEM ONE can turn its faders round
		if (x < 0 || on("EnableXfader") === false) return true
		const at = on("CrossfaderReverse") ? 1 - x : x
		return !(at > 0.9 && on("Channel" + d + "/Crossfader/SendLeft")) && !(at < 0.1 && on("Channel" + d + "/Crossfader/SendRight"))
	}
	// The other side first, then the layers.
	function scAmOrder(d) { return [[], [2, 4, 3], [1, 3, 4], [4, 2, 1], [3, 1, 2]][d] }
	// A deck stands free when nobody has touched it for a while and its song is over: it was played, or we had put it there. A song that the DJ has
	// loaded and not played stays, also when it is the next one of the list: it is the one they are about to play, and to take the deck from under
	// their hands costs more than a transition that does not happen.
	function scAmFree(d, look, now) {
		const h = scAm.heard[d]
		if (!scAmUsable(d) || !scAmOpen(d) || look.plays || look.loading || (h && now - h.touched < scAmHandsOffMs)) return false
		return !look.loaded || scAm.played[d] === look.song || scAm.ours[d] === look.song
	}

	function scAmRow() {
		const c = Planck.librarianController && Planck.librarianController.collectionController, i = c ? root.scTr("/Client/Librarian/" + c.who() + "/CurrentIndex") : null
		return i ? i.unnormalized : -1
	}
	// The DJ goes through the list. NextTrack moves the browser's row to the next song: it would pull the list away from them.
	function scAmScrolls(now) {
		const open = root.scTr("/GUI/ShowBrowseView")
		return !!(open && open.state) && now - scAm.rowAt < scAmRowMs
	}
	// Every look: what has been played, and what somebody has touched on a deck that is not in a transition.
	function scAmKeepBook(looks, now) {
		const row = scAmRow()
		if (row !== scAm.row) { scAm.row = row; scAm.rowAt = now }
		for (let d = 1; d <= 4; d++) {
			const look = looks[d]
			if (!look) continue
			const h = scAm.heard[d] || (scAm.heard[d] = {song: look.song, ms: 0, at: now, touched: 0, ownUntil: 0, pos: look.pos})
			let touched = false
			// While a deck loads nothing it says about its song counts: the new path stands beside the old song's "loaded", and then it has none for a moment.
			if (look.loading) { h.at = now; h.pos = look.pos; continue }
			if (h.song !== look.song) {
				h.song = look.song; h.ms = 0
				delete scAm.played[d]; delete scAm.ours[d] // also when it is the same one again: somebody has loaded it
				// The song we have asked for, also when it comes after we have given up waiting (a slow stream): it is not the DJ's.
				if (scAm.coming && scAm.coming.deck === d && look.song && look.song !== scAm.coming.before && now - scAm.coming.at < 180000) {
					scAm.ours[d] = look.song; scAm.coming = null
					// On a deck that was emptied while it played Engine starts the next song by itself, also when PLAY is off there since. Nobody asked for it.
					if (look.plays) scAmPlay(d, false)
				}
				else touched = true
			}
			else if (look.plays) h.ms += Math.min(1000, now - h.at)
			else if (Math.abs(look.pos - h.pos) > 5 && scAm.into !== d) touched = true // it stands, and its place moves: a hand
			if (h.ms >= scAmPlayedMs) scAm.played[d] = look.song
			const hands = scAmHand(d)
			if (scAmMoved(h.hands, hands)) touched = true
			if (touched && now >= h.ownUntil) h.touched = now
			h.hands = hands; h.at = now; h.pos = look.pos
			// After a transition that the DJ took over, the old song runs out beside the new one. Continue would play another one there.
			if (scAm.guard[d] && (scAm.guard[d] !== look.song || !look.plays)) delete scAm.guard[d]
			if (scAm.guard[d] && look.len - look.pos < 500 && looks.some((o, i) => o && i !== d && o.plays)) { scAmPlay(d, false); delete scAm.guard[d] }
		}
	}

	// The unit's SYNC button on the deck that comes in. With the official Sync Mode on Tempo it would only match the speed and the beats would fall beside
	// each other, so that setting stands on Beat during the transition. Engine switches SYNC off on every deck when it changes: it can go back at the end only.
	function scAmSyncOn(d) {
		const s = root.scTr("/Engine/Deck" + d + "/Speed"), mine = scAmPitch[d]
		if (s && !(mine && Math.abs(s.value - mine.now) < 0.0005)) scAmPitch[d] = {was: s.value, now: -1}
		const p = scAmSyncPref, beat = p && p.string === "Tempo" ? Array.from(p.entries || []).indexOf("Beat") : -1
		if (beat >= 0) { scAmSyncWas = p.index; p.index = beat }
		scPress("/Engine/Deck" + d + "/Sync")
	}
	// The song on this deck is over. Its tempo control stands where the deck had it before, or the next song would come in too slow or too fast; not when
	// a hand has moved it since.
	function scAmPitchBack(d) {
		const s = root.scTr("/Engine/Deck" + d + "/Speed"), mine = scAmPitch[d]
		if (s && mine && Math.abs(s.value - mine.now) < 0.0005) s.value = mine.was
		delete scAmPitch[d]
	}
	function scAmSyncBack() {
		if (scAmSyncWas < 0) return
		if (scAm.into && scAmProp(scAm.into, "SyncMode").string !== "Off") scAmKeepSpeed = scAm.into
		if (scAmSyncPref) scAmSyncPref.index = scAmSyncWas
		scAmSyncWas = -1
	}
	function scAmPlay(d, on) { const t = root.scTr("/Engine/Deck" + d + "/Play"); if (t) t.state = on }
	function scAmSeek(d, ms, len) { const t = root.scTr("/Engine/Deck" + d + "/Track/SetSongPosition"); if (t && len > 0) t.value = Math.max(0, Math.min(0.999999, ms / len)) }
	function scAmAsk(method, url, done, late) { // late: the answer counts also when the plan has ended since
		const x = new XMLHttpRequest(), turn = scAmTurn
		x.open(method, url)
		x.onreadystatechange = function() {
			if (x.readyState !== 4) return
			let v = null
			try { if (x.status === 200) v = JSON.parse(x.responseText) } catch (e) {}
			if (done && (late || turn === root.scAmTurn)) done(v)
		}
		x.send()
	}
	function scAmFade(what, done, late) {
		for (let d = 1; d <= 4; d++) if (!late && what.indexOf("d" + d + "=") >= 0) delete scAmOwed[d] // this is newer
		scAmAsk("POST", "http://127.0.0.1:8080/v1/enginex/automix/fade?" + what, done ? v => done(!!(v && v.taken)) : null, late)
	}
	// Back to the full level. Asked for again until the hook has taken it: the service can be starting anew at that very moment, and a deck that stays
	// silent is the worst that can happen here. After a minute the hook has let go by itself.
	function scAmFull(decks) {
		for (const d of decks) if (d) scAmOwed[d] = {at: scAmNow, n: 0}
		scAmFullAsk()
	}
	function scAmFullAsk() {
		const decks = Object.keys(scAmOwed).filter(d => !root.scAmOwed[d].n || root.scAmNow - root.scAmOwed[d].at >= 500), asked = decks.map(d => root.scAmOwed[d])
		if (!decks.length) return
		for (const d of decks) { scAmOwed[d].at = scAmNow; if (++scAmOwed[d].n > 120) delete scAmOwed[d] }
		scAmFade(decks.map(d => "d" + d + "=free").join("&"), ok => { if (ok) decks.forEach((d, i) => { if (root.scAmOwed[d] === asked[i]) delete root.scAmOwed[d] }) }, true)
	}

	// Where a deck's song goes out and comes in. The library says it; without a row there (a stream that is not analysed yet) Engine's own numbers do.
	function scAmPlanOf(d, look, done) {
		const uuid = /databaseUuid=([0-9A-Za-z-]+)/.exec(look.song), g = name => String(scAmProp(d, name).string || "")
		const tid = g("Track/TrackId"), id = /trackId=([0-9]+)/.exec(look.song) || /^([0-9]+)/.exec(tid)
		const who = uuid && id ? "databaseUuid=" + uuid[1] + "&trackId=" + id[1]
			: "net=" + encodeURIComponent(g("Track/TrackNetworkPath").substring(0, 512)) + "&uri=" + encodeURIComponent(g("Track/TrackUri").substring(0, 512)) + "&tid=" + encodeURIComponent(tid.substring(0, 32))
		scAmAsk("GET", "http://127.0.0.1:8080/v1/enginex/automix/song?bars=" + scAutoMixBars + "&" + who, v => done(v && v.known && Math.abs(v.lengthMs - look.len) < 3000 ? v : null))
	}
	function scAmPlanWithout(look) {
		const bpm = look.own >= 30 ? look.own : 120, to = Math.max(0, look.len - 500)
		const from = to - Math.min(scAutoMixBars * 4 * 60000 / bpm, to / 3)
		return {known: false, lengthMs: look.len, fromMs: from, toMs: to, beat: false, bpm: bpm, inMs: -1, inBeat: false, inBpm: 0, cue: false} // inMs -1: where Engine has put it
	}

	// The library did not know the song that plays: it is played for the first time and still analysed, or the drive was busy. Asked again now and then,
	// until shortly before the place that was made up without it.
	function scAmAskAgain(a, now) {
		if (!scAm.plan || scAm.plan.known || scAm.plan.late || now - scAm.askedAt < 8000 || (scAm.plan.fromMs - a.pos) / a.rate < 5000) return
		scAm.askedAt = now
		const song = a.song
		scAmPlanOf(scAm.out, a, v => { if (v && root.scAm.song === song && (root.scAm.phase === "wait" || root.scAm.phase === "ready")) root.scAm.plan = v })
	}
	function scAmTick(now) {
		if (root.isQuitting) return
		scAmNow = now
		scAmFullAsk()
		if (!scAutoMixOn) { scAmQuick = Object.keys(scAmOwed).length > 0; return } // switched off, and only that is still waited for
		if (scDvsOn[scAm.out] || scDvsOn[scAm.into]) scAmSteered()
		const looks = [null, null, null, null, null]
		for (let d = 1; d <= 4; d++) if (scAmUsable(d) || d === scAm.out || d === scAm.into) looks[d] = scAmLook(d)
		scAmKeepBook(looks, now)
		if (scAm.glide) scAmGlide(looks, now)
		if (scAm.phase === "wait") scAmWait(looks, now)
		else {
			const a = looks[scAm.out], b = looks[scAm.into]
			if (!a || !b) scAmLetGo("a deck is gone")
			else if (scAm.phase === "load") scAmLoad(a, b, now)
			else if (scAm.phase === "ready") scAmReady(a, b, now)
			else if (scAm.phase === "armed") scAmArmed(a, b, now)
			else if (scAm.phase === "mix") scAmMix(a, b, now)
			else if (scAm.phase === "close") scAmClose(a, b, now)
		}
		scAmQuick = !!scAm.glide || ["load", "armed", "mix", "close"].indexOf(scAm.phase) >= 0 || (scAm.phase === "ready" && scAm.soon)
	}

	// One song plays by itself. Load the next one when its end comes near.
	function scAmWait(looks, now) {
		const on = [1, 2, 3, 4].filter(d => looks[d] && looks[d].plays)
		const d = on.length === 1 ? on[0] : 0
		if (!d || !looks[d].loaded || !looks[d].song) { scAm.out = 0; scAm.song = ""; return }
		const a = looks[d]
		if (scAm.out !== d || scAm.song !== a.song) { scAm.out = d; scAm.song = a.song; scAm.plan = null; scAm.asked = false; scAm.none = false; scAm.why = ""; scAmTurn++ }
		if (scAm.none && a.pos < scAm.noneAt - 5000) scAm.none = false // the DJ has gone back: there is time again
		if (scAm.none) return
		scAm.noneAt = a.pos
		if (!scAm.plan) {
			if (scAm.asked && now - scAm.askedAt < 5000) return
			if (scAm.asked) { scAm.plan = scAmPlanWithout(a); return }
			scAm.asked = true; scAm.askedAt = now
			const song = a.song
			scAmPlanOf(d, a, v => { if (root.scAm.out === d && root.scAm.song === song && root.scAm.phase === "wait") root.scAm.plan = v || root.scAmPlanWithout(a) })
			return
		}
		scAmAskAgain(a, now)
		const left = scAmUntil(a, now)
		if (left === null) { scAm.none = true; scAm.why = "too late"; return } // plain Continue
		if (left > scAmLeadMs || (left > scAmRowLeftMs && scAmScrolls(now))) return
		for (const o of scAmOrder(d)) {
			const b = looks[o]
			if (!b || !scAmFree(o, b, now)) continue
			scAm.into = o; scAm.before = b.song; scAm.at = now; scAm.next = null; scAm.nextAsked = false; scAm.soon = false
			// Ours from the last time, never played: Engine passes over a song that is on a deck, and it would be left out.
			if (b.loaded && scAm.ours[o] === b.song && scAm.played[o] !== b.song) { scAm.phase = "ready"; return }
			// Silent while it is loaded: a song that Engine starts by itself (scAmKeepBook) is not heard.
			scAm.phase = "load"; scAm.pressed = false; scAm.stopped = false; scAm.heldAt = now
			scAmFade("d" + o + "=silent:1:12000", ok => {
				if (!ok) { root.scAm.none = true; root.scAmBack("the hook does not answer"); return }
				if (root.scDvsOn[o]) return // since then; the next look sees it
				root.scAm.pressed = true; root.scAm.coming = {deck: o, before: root.scAm.before, at: root.scAm.at}
				root.scPress("/Engine/Deck" + o + "/Track/NextTrack")
			})
			return
		}
		scAm.why = "no free deck" // looked for again until it is too late, and then Continue does it
	}
	// How long until the transition, in real time. null: there is not enough left of the song. Jumped past the place, or switched on behind it: a plain
	// fade that is as short as it has to be.
	function scAmUntil(a, now) {
		const p = scAm.plan
		if (a.pos <= p.fromMs + 250 * a.rate) return (p.fromMs - a.pos) / a.rate
		const from = a.pos + scAmLateMs * a.rate
		if ((p.toMs - from) / a.rate < scAmShortestMs) return null
		scAm.plan = {known: p.known, lengthMs: p.lengthMs, fromMs: from, toMs: p.toMs, beat: false, bpm: p.bpm, inMs: p.inMs, inBeat: false, inBpm: 0, cue: p.cue, late: true}
		return scAmLateMs
	}
	// Before the transition the DJ may do on the playing deck what they like. Another song on it, a stop, a second deck that plays: this plan is over.
	function scAmStands(a, b) {
		if (!a.plays || a.song !== scAm.song) { scAmBack("the song has changed"); return false }
		if (b.plays) { scAmBack("the DJ plays the other deck"); return false }
		for (let d = 1; d <= 4; d++) if (d !== scAm.out && d !== scAm.into && scAmUsable(d) && scAmProp(d, "PlayState").state) { scAmBack("another deck plays"); return false }
		return true
	}
	function scAmBack(why) { // nothing has been heard yet
		if (scAm.phase === "armed" || scAm.phase === "load") scAmFull([scAm.into])
		if (scAm.unsync) {
			const speed = root.scTr("/Engine/Deck" + scAm.into + "/Speed")
			if (speed && scAmPitch[scAm.into]) scAmPitch[scAm.into].now = speed.value // put back when the deck is used again: SYNC is still on now
			scPress("/Engine/Deck" + scAm.into + "/UnSync")
		}
		scAmOver(why)
	}
	// DVS was switched on for one of the two decks (#333): from now on a control record steers it, and nothing here touches it any more.
	function scAmSteered() {
		if (scAm.phase === "mix" || scAm.phase === "close") scAmLetGo("a control record")
		else if (scAm.phase !== "wait") scAmBack("a control record")
		if (scDvsOn[scAm.out]) { scAm.out = 0; scAm.song = "" }
	}
	// Plain Continue for this song. The next one that is on the free deck already is taken off again: Engine passes over a song that is on a deck,
	// and Continue would leave it out.
	function scAmLeave(why) {
		const d = scAm.into, b = d ? scAmLook(d) : null
		if (b && b.loaded && !b.plays && b.song === scAm.ours[d] && scAm.played[d] !== b.song) { delete scAm.ours[d]; scPress("/Engine/Deck" + d + "/Unload") }
		scAm.none = true
		scAmBack(why)
	}
	function scAmOver(why) {
		scAmTurn++
		scAmSyncBack()
		scAm.phase = "wait"; scAm.into = 0; scAm.why = why; scAm.unsync = false; scAm.soon = false
	}

	function scAmLoad(a, b, now) {
		const here = b.loaded && !!b.song && b.song === scAm.ours[scAm.into] && b.song !== scAm.before
		if (!scAmStands(a, here ? {plays: false} : b)) return
		if (!scAm.pressed) { if (now - scAm.at > 3000) { scAm.none = true; scAmBack("the hook does not answer") } return }
		if (!here && now - scAm.heldAt > 4000) { scAm.heldAt = now; scAmFade("d" + scAm.into + "=silent:1:12000") } // no longer than somebody asks for it
		if (b.loading) { scAm.at = now; if ((scAm.plan.toMs - a.pos) / a.rate < scAmShortestMs) { scAm.none = true; scAmBack("the next song did not come") } return }
		if (here) {
			if (b.plays) { if (scAm.stopped && now - scAm.at > 500) { scAmPlay(scAm.into, false); scAm.at = now } scAm.stopped = true; return }
			if (scAm.stopped) scAmSeek(scAm.into, 0, b.len)
			scAmFull([scAm.into])
			scAm.phase = "ready"
			return
		}
		// Engine has none (a list with one song), or it could not be loaded.
		if (now - scAm.at > 10000) { scAm.none = true; scAm.coming = null; scAmBack("no next song") }
	}
	function scAmReady(a, b, now) {
		if (!scAmStands(a, b)) return
		if (!b.loaded || b.song !== scAm.ours[scAm.into]) { scAm.none = true; scAmOver("another song on the free deck"); return }
		if (!scAm.nextAsked || (!scAm.next && now - scAm.nextAt > 4000)) { // asked again while a new song is still analysed
			scAm.nextAsked = true; scAm.nextAt = now
			scAmPlanOf(scAm.into, b, v => { if (v && root.scAm.phase === "ready") root.scAm.next = v })
		}
		scAmAskAgain(a, now)
		const left = scAmUntil(a, now)
		if (left === null) { scAmLeave("too late"); return }
		scAm.soon = left < scAmArmMs + 1000
		if (left > scAmArmMs) return
		if (!scAmOpen(scAm.into)) { scAmLeave("the channel is shut"); return }
		scAm.inTime = scAmFits(a, b)
		scAm.phase = "armed"; scAm.looks = 0; scAm.taken = false; scAm.set = false; scAm.at = now; scAm.unsync = false
		scAmFade("d" + scAm.into + "=silent:1:15000", ok => { root.scAm.taken = ok; if (!ok) root.scAmLeave("the hook does not answer") })
	}
	// In time only on two steady grids and within the range of the pitch fader of the deck that comes in.
	function scAmFits(a, b) {
		const n = scAm.next
		if (!scAutoMixSync || !scAm.plan.beat || !n || !n.inBeat || !(b.own > 0) || !(a.bpm > 0)) return false
		let range = parseFloat(scAmProp(scAm.into, "SpeedRange").string) || 8
		if (scSyncGuardPct > 0) range = Math.min(range, scSyncGuardPct)
		// Sync Mode on Tempo: the old song would lose the player it follows, see scAmSyncOn
		if (scAmSyncPref && scAmSyncPref.string === "Tempo" && a.sync !== "Off" && !scAmProp(scAm.out, "DeckIsMaster").state) return false
		return Math.abs(a.bpm / b.own - 1) * 100 < range - 0.05 && (scAmProp(scAm.out, "DeckIsMaster").state || a.sync !== "Off" || !scAmLedElsewhere())
	}
	// Another player leads, and the old song does not follow it. MASTER is never taken away from there: a plain fade.
	function scAmLedElsewhere() {
		for (let d = 1; d <= 4; d++) if (scAmUsable(d) && scAmProp(d, "DeckIsMaster").state) return false
		return true // Engine makes a deck that plays alone the leader by itself, so with none of ours it is somebody else
	}
	function scAmArmed(a, b, now) {
		if (!scAmStands(a, b)) return
		scAm.looks++
		if (now - scAm.at > (scAm.taken ? 8000 : 1000) && scAm.looks > 10) { if (scAm.taken) scAmBack("a jump on the old deck"); else scAmLeave("the hook does not answer"); return }
		if (!scAm.taken) return
		if (!scAm.set) {
			scAm.set = true; scAm.at = now
			scAm.glide = null // the tempo stands during a transition
			scAmPitchBack(scAm.into)
			const n = scAm.next
			if (n && n.inMs >= 0) scAmSeek(scAm.into, n.inMs, b.len)
			if (scAm.inTime) {
				if (!scAmProp(scAm.out, "DeckIsMaster").state && a.sync === "Off") scPress("/Engine/Deck" + scAm.out + "/RequestMaster")
				if (b.sync !== "BeatOrBarSync") { scAm.unsync = b.sync === "Off"; scAmSyncOn(scAm.into) }
			}
			return
		}
		if (scAm.inTime) {
			const held = b.sync === "BeatOrBarSync"
			// The deck has not taken it: two songs beside each other are no transition in time.
			if (!held && now - scAm.at > 1000) { scAm.inTime = false; scAmSyncBack(); if (scAm.unsync) { scAm.unsync = false; scPress("/Engine/Deck" + scAm.into + "/UnSync") } }
		}
		if ((scAm.plan.fromMs - a.pos) / a.rate > 25) return
		// The new song is silent when it starts and SYNC puts it on the beat of the old one, so a look that comes some hundredths late is not heard.
		const ms = Math.round(Math.max(scAmShortestMs / 2, (scAm.plan.toMs - a.pos) / a.rate))
		if (scAm.inTime && b.sync !== "BeatOrBarSync") { scAm.inTime = false; scAmSyncBack() }
		scAm.phase = "mix"; scAm.at = now; scAm.ms = ms; scAm.taken = false
		scAm.hands[1] = scAmHand(scAm.out); scAm.hands[2] = scAmHand(scAm.into)
		scAm.last = {a: {at: now, pos: a.pos, odd: 0}, b: {at: now, pos: b.pos, odd: 0}, plays: false, syncA: a.sync, syncB: b.sync}
		scAm.looks = 0
		const beats = scAm.inTime ? Math.round((a.pos - scAm.plan.fromMs) * a.own / 60000) : 0 // the screen stood still: it comes in so many beats later
		if (beats > 0) scAmSeek(scAm.into, scAm.next.inMs + beats * 60000 / b.own, b.len)
		scAmPlay(scAm.into, true)
		scAmFade("d" + scAm.out + "=out:" + ms + ":8000&d" + scAm.into + "=in:" + ms + (scAm.inTime ? "" : "&apart=1"), ok => { root.scAm.taken = ok; if (!ok) root.scAmLetGo("the hook does not answer") })
	}
	// The song is somewhere else than it would have played on to. A screen that stood still for a moment sees an old place once, and the right one with the
	// next look; what a hand has moved stays moved.
	function scAmJumped(was, look, now) {
		if (Math.abs(look.pos - was.pos - (now - was.at) * look.rate) <= 350) { was.pos = look.pos; was.at = now; was.odd = 0; return false }
		return ++was.odd >= scAmSureLooks
	}
	// While both are heard. Anything that we have not done ends it.
	function scAmMix(a, b, now) {
		const w = scAm.last, gone = now - scAm.at
		scAm.looks++ // times alone say nothing after the screen has stood still
		if (!scAm.taken && gone > 1000 && scAm.looks > 10) return scAmLetGo("the hook does not answer")
		if (scAmMoved(scAm.hands[1], scAmHand(scAm.out)) || scAmMoved(scAm.hands[2], scAmHand(scAm.into))) return scAmLetGo("a control was moved")
		if (a.song !== scAm.song || b.song !== scAm.ours[scAm.into]) return scAmLetGo("a song was loaded")
		if (!b.plays && (w.plays || (gone > 1500 && scAm.looks > 10))) return scAmLetGo(w.plays ? "the new song was stopped" : "the new song did not start")
		if (!a.plays && gone < scAm.ms - 300) return scAmLetGo("the old song was stopped")
		if (gone > 700 && (a.sync !== w.syncA || b.sync !== w.syncB)) return scAmLetGo("SYNC was pressed")
		if (a.plays && scAmJumped(w.a, a, now)) return scAmLetGo("a jump on the old deck")
		if (!w.plays || gone < 700 || scAm.looks <= 10) { w.b.pos = b.pos; w.b.at = now } // SYNC puts it on the beat when it starts
		else if (scAmJumped(w.b, b, now)) return scAmLetGo("a jump on the new deck")
		w.plays = b.plays
		if (gone < scAm.ms + 40 && a.pos < scAm.plan.toMs + 60) return
		scAm.phase = "close"; scAm.at = now
		scAm.heard[scAm.out].ownUntil = now + 2000 // our own stop, and its pitch put back, are no hand: the deck is free for the next song at once
		scAmPlay(scAm.out, false)
	}
	function scAmClose(a, b, now) {
		if (a.plays && a.song === scAm.song) {
			if (now - scAm.at > 1500) scAmLetGo("the old song did not stop")
			else if (now - scAm.at > 500) scAmPlay(scAm.out, false)
			return
		}
		scAmFull([scAm.out, scAm.into])
		scAm.played[scAm.out] = scAm.song
		const d = scAm.into, inTime = scAm.inTime, speed = root.scTr("/Engine/Deck" + d + "/Speed")
		scAmPitchBack(scAm.out)
		if (scAmPitch[d] && speed) scAmPitch[d].now = speed.value
		if (scAm.unsync) { scAmKeepSpeed = d; scAm.unsync = false; scPress("/Engine/Deck" + d + "/UnSync") }
		scAmOver("")
		if (inTime && scAutoMixReturn) scAm.glide = {deck: d, song: b.song, at: now + 1000, ms: scAutoMixReturnBars * 4 * 60000 / Math.max(60, (b.bpm + (b.own || b.bpm)) / 2), from: -1, wrote: -1} // the tempo moves evenly: its middle counts the bars
	}
	function scAmLetGo(why) {
		scAmFull([scAm.out, scAm.into])
		if (scAm.phase === "mix" || scAm.phase === "close") {
			scAm.guard[scAm.out] = scAm.song
			for (const d of [scAm.out, scAm.into]) if (scAm.heard[d]) scAm.heard[d].touched = scAmNow
		}
		scAm.glide = null; scAm.unsync = false
		scAmOver(why)
	}
	// Back to the song's own tempo over 4, 8 or 16 bars, in steps nobody hears. Ends where a hand takes the tempo.
	function scAmGlide(looks, now) {
		const g = scAm.glide, b = looks[g.deck], speed = root.scTr("/Engine/Deck" + g.deck + "/Speed")
		if (!b || !speed || b.song !== g.song || !b.plays) { scAm.glide = null; return }
		if (now < g.at) return
		if (g.from < 0) {
			if (b.sync !== "Off") { if (now - g.at > 3000) scAm.glide = null; return }
			g.from = g.wrote = speed.value; g.hand = speed.softValue; g.at = now
			return
		}
		if (b.sync !== "Off" || Math.abs(speed.value - g.wrote) > 0.002 || Math.abs(speed.softValue - g.hand) > 0.03 && speed.softValue !== speed.value) { scAm.glide = null; return }
		const k = Math.min(1, (now - g.at) / g.ms)
		g.wrote = speed.value = k >= 1 ? 0.5 : g.from + (0.5 - g.from) * k
		if (scAmPitch[g.deck]) scAmPitch[g.deck].now = g.wrote
		if (k >= 1) scAm.glide = null
	}
