	// Auto Mix (#578): a second choice beside the official Continue, off by default. With Continue alone the next song of the list starts on the same
	// deck when the last one has ended. With Auto Mix it comes in on a free deck while the last one ends, over 2, 4, 8 or 16 bars, in time with it or not.
	//
	// Continue stays switched on under it and is the safety net: as long as no transition runs, the unit does what it does without us, and whatever is
	// missing (no free deck, no next song, a stream that does not come, a hook that does not answer) ends there.
	//
	// Who does what. Here: when, and on which decks. Engine picks the next song itself (NextTrack on the free deck goes by the same list, the same row
	// and the same rules as Continue, whatever deck it is pressed on). stream-sync knows where a song's sound and its bars are (pkg/webui/auto_mix.go).
	// The hook fades by its own clock (auto_mix.h), before Key Lock and before the mixer: no fader, EQ or filter is moved here.
	//
	// The DJ always wins. Whatever they touch on one of the two decks or their channels ends the automatic at once: both decks come back to their full
	// level within a moment, and nothing is stopped. Two things are for playing over a mix and do not end it: the Sweep FX (their buttons and every knob)
	// and the crossfader. Auto Mix never moves the crossfader; where the next song cannot be heard because of it, it says so and goes on from there.
	//
	// Where to mix, the glide back to the song's own tempo and the watch on the controls are ideas of Automix DJ by LoxlC (GPL-3.0-or-later), the
	// Mod for the PRIME GO. While that Mod is on, this stays off.
	property bool scAutoMix: false
	property bool scAutoMixKnown: false // stream-sync has said it once since the start
	property bool scAutoMixSync: true
	property string scAutoMixStyle: "fade" // or "eq": on the beat the hook mixes by shelves, the basses changing hands in the middle (auto_mix_eq.h); "light": the fade with the basses kept apart
	property int scAutoMixBars: 4
	property int scAutoMixRange: 0 // Auto Mix Range: 20 or 50 percent for a transition when the deck's own pitch range is too narrow; 0: As the Deck
	property bool scAutoMixReturn: true
	property int scAutoMixReturnBars: 16 // 0: Auto
	// The choice as it is written (settings.conf, the status): "auto", 2, 4, 8 or 16 bars; anything else is 16.
	function scAmBackBars(v) { return String(v) === "auto" ? 0 : [2, 4, 8, 16].indexOf(Number(v)) >= 0 ? Number(v) : 16 }
	// How long the way back is for a song that plays at bpm and is own by itself. Auto: 4 bars for each BPM between them, never less than 8 nor more than 64.
	function scAmBackOver(bpm, own) { return scAutoMixReturnBars || Math.max(8, Math.min(64, 4 * Math.abs(bpm - own))) }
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
	Connections { target: root; function onIsQuittingChanged() { if (root.isQuitting) { root.scAmSyncBack(); root.scAmRangesNow() } } }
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
	// How long each deck has played the song it holds, also while Auto Mix is off. Chosen in the middle of a set it finds the song that was mixed out before
	// still on the other deck; on a unit with two decks it had no free deck then until that song was taken off by hand (#590). Counted at PLAY, at a stop and
	// at a load, nothing runs for it. A minute, and not scAmPlayedMs: who listens to the next song in the headphones has not played it. Or to its end.
	// What was played with the fader down does not count at all (shut): a running Auto Mix sees it with its looks, else a fader that shuts or opens tells it.
	property var scAmBefore: ({})
	function scAmBeforeTold(d, now, was) { // was: whether Auto Mix was on until now
		const look = scAmLook(d), b = scAmBefore[d] || (scAmBefore[d] = {song: "", ms: 0, heard: 0, shut: 0, since: 0, open: false}), open = scAmOpen(d)
		if (b.since) {
			const ms = Math.max(0, now - b.since), on = was === undefined ? scAutoMixOn : was
			b.ms += ms
			if (b.open || on && open) b.heard += ms // the room could hear it, not the headphones alone
			else if (!on) b.shut += ms
		}
		if (b.song !== look.song) {
			b.song = look.song; b.ms = 0; b.heard = 0; b.shut = 0; b.place = -1
			if (typeof scAmPlaceTimer !== "undefined") scAmPlaceTimer.restart()
		}
		else if (b.since && !look.plays) {
			// A stop at its end. A song that has just been loaded stands where the last one ended for a moment, and it has not been played.
			if (look.len > 0 && look.len - look.pos < 1000) { b.ms = 60000; b.shut = 0 }
			// Played from where its load had left it, and no hand before that: where it stops is that place now (a preview moves no song).
			if (b.asLoaded && typeof scAmPlaceTimer !== "undefined") { b.place = -1; scAmPlaceTimer.restart() }
		}
		else if (!b.since && look.plays) b.asLoaded = !(b.place >= 0) || Math.abs(look.pos - b.place) < 500
		b.since = look.plays ? now : 0; b.open = open
	}
	function scAmFaderTold(d) {
		const b = scAmBefore[d]
		if (b && b.since && !scAutoMixOn && scAmOpen(d) !== b.open) scAmBeforeTold(d, Date.now())
	}
	Connections { target: root.scTr("/Engine/Mixer/Channel1/Volume/Level"); ignoreUnknownSignals: true; function onValueChanged() { root.scAmFaderTold(1) } }
	Connections { target: root.scTr("/Engine/Mixer/Channel2/Volume/Level"); ignoreUnknownSignals: true; function onValueChanged() { root.scAmFaderTold(2) } }
	Connections { target: root.scTr("/Engine/Mixer/Channel3/Volume/Level"); ignoreUnknownSignals: true; function onValueChanged() { root.scAmFaderTold(3) } }
	Connections { target: root.scTr("/Engine/Mixer/Channel4/Volume/Level"); ignoreUnknownSignals: true; function onValueChanged() { root.scAmFaderTold(4) } }
	Connections { target: root.scTr("/Engine/Mixer/CrossfaderPosition"); ignoreUnknownSignals: true; function onValueChanged() { for (let d = 1; d <= 4; d++) root.scAmFaderTold(d) } }
	// Where a LOAD has left a song is said nowhere: CuePosition is 0 also for a song with a saved Cue, and one without a Cue comes to stand on its
	// first beat (both seen in the real Engine). So it is read once, a moment after the load or after the analysis of a new song. A song that stands
	// somewhere else when this first looks at it was put there by the DJ, also before Auto Mix was chosen.
	Timer { id: scAmPlaceTimer; interval: root.scAmLoadedMs; onTriggered: root.scAmPlaces() }
	function scAmPlaces() {
		for (let d = 1; d <= 4; d++) {
			const b = scAmBefore[d]
			if (!b || !b.song || b.place >= 0) continue
			const look = scAmLook(d)
			if (look.song === b.song && look.analysed && !look.loading && !look.plays) b.place = look.pos
		}
	}
	function scAmMovedSinceLoad(d, look) {
		const b = scAmBefore[d]
		return !!b && b.song === look.song && b.place >= 0 && Math.abs(look.pos - b.place) > 50
	}
	function scAmJustLoaded(d, look) { // its load is not noted yet: it may still say the last song's place
		const b = scAmBefore[d]
		return !!b && b.song === look.song && b.place < 0
	}
	function scAmWasPlayed(d, song) {
		const b = scAmBefore[d]
		return !!song && (scAm.played[d] === song || (!!b && b.song === song && b.ms - b.shut >= 60000))
	}
	Connections { target: root.scTr("/Engine/Deck1/PlayState"); ignoreUnknownSignals: true; function onStateChanged() { root.scAmBeforeTold(1, Date.now()) } }
	Connections { target: root.scTr("/Engine/Deck2/PlayState"); ignoreUnknownSignals: true; function onStateChanged() { root.scAmBeforeTold(2, Date.now()) } }
	Connections { target: root.scTr("/Engine/Deck3/PlayState"); ignoreUnknownSignals: true; function onStateChanged() { root.scAmBeforeTold(3, Date.now()) } }
	Connections { target: root.scTr("/Engine/Deck4/PlayState"); ignoreUnknownSignals: true; function onStateChanged() { root.scAmBeforeTold(4, Date.now()) } }
	Connections { target: root.scTr("/Engine/Deck1/Track/SongLoaded"); ignoreUnknownSignals: true; function onStateChanged() { root.scAmBeforeTold(1, Date.now()) } }
	Connections { target: root.scTr("/Engine/Deck2/Track/SongLoaded"); ignoreUnknownSignals: true; function onStateChanged() { root.scAmBeforeTold(2, Date.now()) } }
	Connections { target: root.scTr("/Engine/Deck3/Track/SongLoaded"); ignoreUnknownSignals: true; function onStateChanged() { root.scAmBeforeTold(3, Date.now()) } }
	Connections { target: root.scTr("/Engine/Deck4/Track/SongLoaded"); ignoreUnknownSignals: true; function onStateChanged() { root.scAmBeforeTold(4, Date.now()) } }
	Connections { target: root.scTr("/Engine/Deck1/Track/SongAnalyzed"); ignoreUnknownSignals: true; function onStateChanged() { scAmPlaceTimer.restart() } }
	Connections { target: root.scTr("/Engine/Deck2/Track/SongAnalyzed"); ignoreUnknownSignals: true; function onStateChanged() { scAmPlaceTimer.restart() } }
	Connections { target: root.scTr("/Engine/Deck3/Track/SongAnalyzed"); ignoreUnknownSignals: true; function onStateChanged() { scAmPlaceTimer.restart() } }
	Connections { target: root.scTr("/Engine/Deck4/Track/SongAnalyzed"); ignoreUnknownSignals: true; function onStateChanged() { scAmPlaceTimer.restart() } }
	property int scAmKeepSpeed: 0 // "Restore BPM on Sync Off" (#289) leaves this deck alone once: its SYNC is switched off here, and a jump of the tempo would be heard
	property var scAmPitch: ({}) // decks whose tempo a transition has changed: {was: the deck's own pitch, now: what we have left there}
	property bool scAmQuick: false // a transition is near or runs, or a tempo glides
	property var scAmWide: ({}) // decks whose pitch range a transition has widened: {was: the DJ's, set: ours, song: then on it, due: theirs again}
	property var scAmOwed: ({}) // decks that shall come back to their full level, until the hook has said so: {at: asked for last, n: how often}
	property real scAmNow: 0 // the time of the last look
	property bool scAmLate: false // it came late: the screen had stood still
	property real scAmStood: 0 // for so long, the last time
	property real scAmStoodAt: 0 // and went on then
	property string scAmWhy: "" // one short, actionable reason for the current song
	property string scAmWhySaid: "" // song|kind|deck: one line per song, even if the reason persists
	property bool scAmWhyShown: false
	property int scAmWhyDeck: 0 // whose fader it is about: the line goes as soon as that deck can be heard
	property real scAmWhyAt: 0
	function scAmWhyClosed(d) {
		if (scIsPlayerBoard) return "" // the mixer beside a player is not visible to the player
		const v = name => { const t = root.scTr("/Engine/Mixer/" + name); return t && typeof t.value === "number" ? t.value : -1 }
		const on = name => { const t = root.scTr("/Engine/Mixer/" + name); return t ? !!t.state : null }
		const level = v("Channel" + d + "/Volume/Level"), x = v("CrossfaderPosition")
		if (level >= 0 && (on("Channel" + d + "/Volume/Reverse") ? 1 - level : level) < 0.25) return "fader"
		if (x < 0 || on("EnableXfader") === false) return ""
		const at = on("CrossfaderReverse") ? 1 - x : x
		if ((at > 0.9 && on("Channel" + d + "/Crossfader/SendLeft")) || (at < 0.1 && on("Channel" + d + "/Crossfader/SendRight"))) return "crossfader"
		return ""
	}
	function scAmWhyText(kind, d) {
		const t = text => typeof root.scT === "function" ? root.scT(text) : text
		if (kind === "fader") return String(t("Auto Mix: raise the fader of Deck %1")).replace("%1", d)
		if (kind === "crossfader") return String(t("Auto Mix: move the crossfader toward Deck %1")).replace("%1", d)
		return ""
	}
	function scAmWhyTell(kind, d) {
		if (!scAutoMixOn || !scAm.song || !kind || scAmWhySaid.indexOf(scAm.song + "|") === 0) return
		const text = scAmWhyText(kind, d), key = scAm.song + "|" + kind + "|" + d
		if (!text) return
		scAmWhy = text; scAmWhySaid = key; scAmWhyDeck = d; scAmWhyShown = true; scAmWhyAt = scAmNow
		if (typeof scAmWhyTimer !== "undefined" && scAmWhyTimer) scAmWhyTimer.restart()
	}
	Timer { id: scAmWhyTimer; interval: 12000; onTriggered: root.scAmWhyShown = false }

	readonly property int scAmLeadMs: 40000   // so long before the transition the next song is loaded: a stream has to come, a new song has to be analysed
	readonly property int scAmArmMs: 1500     // and so long before it the free deck is set up, silent
	readonly property int scAmLateMs: 6000    // switched on, or jumped to, near the end of a song: a plain fade that begins so much later
	readonly property int scAmShortestMs: 2000
	readonly property int scAmPlayedMs: 20000 // a song that the room has heard so long since its load has been played; in the headphones it does not count
	readonly property int scAmLoadedMs: 1500  // so long after a load Engine itself may still put a song in its place; a move after that is a hand
	readonly property int scAmHandsOffMs: 8000 // a deck is free when nobody has touched it for so long
	readonly property int scAmSureLooks: 4    // a jump is seen by so many looks one after the other
	readonly property int scAmRowMs: 5000     // the browser's row has rested for so long
	readonly property int scAmRowLeftMs: 15000 // or there is no more time to wait for it

	function scAmFresh() {
		return {phase: "wait", out: 0, into: 0, song: "", plan: null, asked: false, next: null, inTime: false, unfit: "", looks: 0, at: 0, before: "", glide: null,
			hands: {}, last: {}, coming: null, ours: {}, played: {}, heard: {}, guard: {}, ways: {}, why: "", row: -1, rowAt: 0,
			theirs: false, bring: "", chosen: 0, sought: -1, soughtAt: 0, hush: null}
	}
	function scAmSwitched() {
		for (const d in scAmBefore) if (scAmBefore[d].since) scAmBeforeTold(Number(d), Date.now(), !scAutoMixOn)
		if (scAutoMixOn) return
		if (scAm.phase === "mix" || scAm.phase === "close") scAmLetGo("off")
		else if (scAm.phase !== "wait") scAmLeave("off") // Continue goes on from here
		scAm.glide = null; scAm.ways = {}
		if (scAm.hush) { scAmPlay(scAm.hush.deck, false); scAmFull([scAm.hush.deck]); scAm.hush = null }
		for (const d in scAmWide) scAmWide[d].due = true
		scAmQuick = Object.keys(scAmOwed).length > 0 || Object.keys(scAmWide).length > 0 || scAmLent()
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
			analysed: !!g("Track/SongAnalyzed").state,
			own: own, bpm: bpm, rate: own > 0 && bpm > 0 ? bpm / own : 1,
			beat: g("BeatNumber").unnormalized,
			sync: String(g("SyncMode").string || "Off")
		}
	}
	// What only a hand moves on a deck and its channel. Numbers count from three hundredths of their way on: a fader that rests is not quite still.
	readonly property var scAmHandNames: ["ExternalScratchWheelTouch", "Track/KeyLock", "Track/SlipMode", "Track/LoopEnableState", "SpeedRange", "Track/NudgeForward", "Track/NudgeBackward",
		"Stems/VocalState", "Stems/BassState", "Stems/DrumsState", "Stems/MelodyState"]
	readonly property var scAmChannelNames: ["Volume/Level", "Trim/Knob", "Equalizer/EqLow", "Equalizer/EqMid", "Equalizer/EqHigh",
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
	// Nothing is taken from under the DJ's hands: a deck that was touched in the last seconds is left alone, so nothing they still listen to in the
	// headphones is thrown into the room.
	function scAmStill(d, look, now) {
		const h = scAm.heard[d]
		return scAmUsable(d) && !look.plays && !look.loading && !(h && now - h.touched < scAmHandsOffMs)
	}
	// A deck stands free for a song of the list when its own is over (played, or we had put it there), or it has none.
	function scAmFree(d, look, now) {
		return scAmStill(d, look, now) && scAmOpen(d) && (!look.loaded || scAmWasPlayed(d, look.song) || scAm.ours[d] === look.song)
	}
	// A song that the DJ has on a deck and has not played is the next one (#578): it comes in from where they have left it, or from its Cue point when
	// they have not moved it. Moved by hand, a song that we had put there is theirs as well. A song that the room has heard for a while, but not to its
	// end, is neither: it stays.
	function scAmPrepared(d, look) {
		const b = scAmBefore[d]
		return look.loaded && !!look.song && !scAmWasPlayed(d, look.song) && scAm.ours[d] !== look.song && !(b && b.song === look.song && b.heard >= scAmPlayedMs)
	}
	// The deck whose prepared song comes next, 0: none. The other side first; one whose fader is shut only on the other side, where the DJ cues the
	// next one: it is waited for and said. A shut layer with an old song on it holds nothing up.
	function scAmTheirs(d, looks) {
		const order = scAmOrder(d), ready = order.filter(o => looks[o] && scAmUsable(o) && !looks[o].plays && (looks[o].loading || scAmPrepared(o, looks[o])))
		return ready.find(o => scAmOpen(o)) || (ready.indexOf(order[0]) >= 0 ? order[0] : 0)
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
			const h = scAm.heard[d] || (scAm.heard[d] = {song: look.song, ms: 0, at: now, touched: 0, ownUntil: 0, ownLooks: 0, tempoLooks: 0, seekLooks: scAmJustLoaded(d, look) ? scAmSureLooks : 0, pos: look.pos, loaded: 0, moved: scAmMovedSinceLoad(d, look), analysed: look.analysed, fresh: 0})
			let touched = false
			// While a deck loads nothing it says about its song counts: the new path stands beside the old song's "loaded", and then it has none for a moment.
			if (look.loading) { h.at = now; h.pos = look.pos; continue }
			if (h.song !== look.song) {
				h.song = look.song; h.ms = 0; h.loaded = now; h.moved = scAmMovedSinceLoad(d, look); h.seekLooks = scAmSureLooks // Engine says the last song's place for a moment
				delete scAm.played[d]; delete scAm.ours[d] // also when it is the same one again: somebody has loaded it
				// The song we have asked for, also when it comes after we have given up waiting (a slow stream): it is not the DJ's.
				if (scAm.coming && scAm.coming.deck === d && look.song && look.song !== scAm.coming.before && now - scAm.coming.at < (scAm.coming.none ? 20000 : 180000)) {
					scAm.ours[d] = look.song; scAm.coming = null
					// On a deck that was emptied while it played Engine starts the next song by itself, also when PLAY is off there since. Nobody asked for it.
					if (look.plays) scAmPlay(d, false)
				}
				else touched = true
			}
			else if (look.plays) {
				const b = scAmBefore[d], ms = Math.min(1000, now - h.at)
				if (scAmOpen(d)) h.ms += ms
				else if (b && b.song === look.song) b.shut += ms
			}
			// A song that has never been on this unit: when its analysis ends, Engine puts it on its first beat, 50 ms later. No hand.
			else if (h.pos < 5 && look.analysed && (!h.analysed || h.fresh > 0)) {}
			else if (h.seekLooks > 0) {} // we have put it there, or its load has
			// It stands, and its place moves: a hand. On the deck of a transition we move it ourselves, except while the DJ's own song waits there.
			else if (Math.abs(look.pos - h.pos) > 5 && (scAm.into !== d || scAm.phase === "ready" && now - scAm.at > 500)) {
				touched = true
				if (now - h.loaded > scAmLoadedMs) { h.moved = true; if (!scAm.played[d]) delete scAm.ours[d] }
			}
			h.fresh = look.analysed && !h.analysed ? 2 : Math.max(0, h.fresh - 1) // for so many looks
			h.analysed = look.analysed
			if (h.ms >= scAmPlayedMs) scAm.played[d] = look.song
			const hands = scAmHand(d), tempo = scAmHandNames.length
			if ((h.tempoUntil > now || h.tempoLooks > 0) && h.hands && h.hands.length === hands.length) for (const i of [tempo, scAmHandNames.indexOf("SpeedRange")]) h.hands[i] = hands[i]
			if (scAmMoved(h.hands, hands)) touched = true
			if (touched && now >= h.ownUntil && !(h.ownLooks > 0)) h.touched = now
			if (h.tempoLooks > 0) h.tempoLooks--
			if (h.ownLooks > 0) h.ownLooks--
			if (h.seekLooks > 0) h.seekLooks--
			h.hands = hands; h.at = now; h.pos = look.pos
			// After a transition that the DJ took over, the old song runs out beside the new one. Continue would play another one there.
			if (scAm.guard[d] && (scAm.guard[d] !== look.song || !look.plays)) delete scAm.guard[d]
			if (scAm.guard[d] && look.len - look.pos < 500 && looks.some((o, i) => o && i !== d && o.plays)) { scAmPlay(d, false); delete scAm.guard[d] }
		}
	}

	// The unit's SYNC button on the deck that comes in. With the official Sync Mode on Tempo it would only match the speed and the beats would fall beside
	// each other, so that setting stands on Beat during the transition. Engine switches SYNC off on every deck when it changes: it can go back at the end only.
	// Our own writes to a deck's tempo are no hand on it, though they move what its pitch fader is said to stand at.
	// For so long, and for so many looks: after the screen has stood still the time alone is over before they are seen.
	function scAmOwnTempo(d) { const h = scAm.heard[d]; if (h) { h.tempoUntil = scAmNow + 800; h.tempoLooks = scAmSureLooks } }
	function scAmOwnSeek(d, ms, len) { const h = scAm.heard[d]; if (h) h.seekLooks = scAmSureLooks; scAmSeek(d, ms, len) }
	function scAmOwnHand(d, ms) { const h = scAm.heard[d]; if (h) { h.ownUntil = scAmNow + ms; h.ownLooks = scAmSureLooks } }
	function scAmUnSync(d) { scAmOwnTempo(d); scPress("/Engine/Deck" + d + "/UnSync") }
	function scAmPct(d) { return parseFloat(scAmProp(d, "SpeedRange").string) || 8 }
	// Changes a deck's pitch range. Engine keeps the tempo through it and says the pitch fader's value anew, and takes no range that the tempo does not
	// fit into (the smallest that does, then). What we have noted of that deck's pitch is said anew with it.
	function scAmRangeSet(d, index) {
		const t = root.scTr("/Engine/Deck" + d + "/SpeedRange")
		if (!t) return
		const from = scAmPct(d)
		scAmOwnTempo(d)
		t.index = index
		const k = from / scAmPct(d), anew = (o, names) => { if (o) for (const n of names) if (o[n] >= 0) o[n] = 0.5 + (o[n] - 0.5) * k }
		if (k === 1) return
		anew(scAmPitch[d], ["was", "now"])
		anew(scAmWide[d], ["left"])
		anew(scAm.ways[d], ["to", "now", "hand"])
		if (scAm.glide && scAm.glide.deck === Number(d)) anew(scAm.glide, ["to", "from", "wrote", "hand"])
	}
	// Auto Mix Range: the deck that comes in gets it for the mix when its own range is too narrow for the two tempos.
	function scAmWiden(d, song, ratio) {
		const t = root.scTr("/Engine/Deck" + d + "/SpeedRange")
		if (!t || !scAutoMixRange || Math.abs(ratio - 1) * 100 < scAmPct(d) - 0.05 || scAmPct(d) >= scAutoMixRange) { if (scAmWide[d]) { scAmWide[d].song = song; scAmWide[d].due = false; delete scAmWide[d].left } return }
		const i = Array.from(t.entries || []).indexOf(String(scAutoMixRange))
		if (i < 0) return
		const w = scAmWide[d] || (scAmWide[d] = {was: t.index})
		w.song = song; w.due = false; delete w.left
		scAmRangeSet(d, i)
		w.set = t.index
	}
	// The DJ has their range again: when our way back is over, when nothing came of the transition or they took it over, and when the song is gone. Never
	// while the tempo lies outside their range, and never after they have set the range themselves.
	function scAmRangesBack() {
		for (const d in scAmWide) {
			const w = scAmWide[d], t = root.scTr("/Engine/Deck" + d + "/SpeedRange"), speed = root.scTr("/Engine/Deck" + d + "/Speed")
			if (!t || !speed || t.index !== w.set) { delete scAmWide[d]; continue }
			if (scAm.into === Number(d) && scAm.phase !== "wait" || scAm.glide && scAm.glide.deck === Number(d) || scAm.ways[d]) continue
			const b = scAmLook(Number(d)), gone = !b.loading && b.song !== w.song
			if (!w.due && !gone) continue
			const theirs = parseFloat(Array.from(t.entries)[w.was])
			let pct = (speed.value - 0.5) * 2 * scAmPct(d)
			if (Math.abs(pct) > theirs + 0.001) {
				if (!gone || b.plays) continue // as wide as needed until the song is over
				// Not what we have left there: set by hand since the mix. It stays, and the range as wide as it needs.
				if (w.left !== undefined && Math.abs(speed.value - w.left) > 0.002) continue
				// The song is over: the deck's own pitch from before the transition.
				pct = scAmPitch[d] ? (scAmPitch[d].was - 0.5) * 2 * scAmPct(d) : 0
				delete scAmPitch[d]
				scAmOwnTempo(d)
				speed.value = 0.5 + pct / (2 * scAmPct(d))
			}
			scAmRangeSet(d, w.was)
			speed.value = 0.5 + pct / (2 * theirs) // said again: an empty deck keeps the number, which means another pitch in another range
			delete scAmWide[d]
		}
	}
	// Engine writes its settings down as it goes: the DJ's ranges, whatever the tempo (it takes the next that fits).
	function scAmRangesNow() { for (const d in scAmWide) scAmRangeSet(d, scAmWide[d].was); scAmWide = ({}) }
	function scAmSyncOn(d) {
		for (let i = 1; i <= 4; i++) scAmOwnTempo(i) // a change of the Sync Mode switches SYNC off on every deck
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
		if (s && mine && Math.abs(s.value - mine.now) < 0.0005) { scAmOwnTempo(d); s.value = mine.was }
		delete scAmPitch[d]; delete scAm.ways[d]
	}
	// A transition that has come to nothing: the deck that waited has the tempo it had before, or PLAY would start its song at the other one's. Not
	// while SYNC is still on it, and never once it plays: that would be heard.
	function scAmPitchDue() {
		for (const d in scAmPitch) {
			const p = scAmPitch[d]
			if (!p.due) continue
			const b = scAmLook(Number(d))
			if (b.plays || scDvsOn[d] || scAmNow - p.due > 3000) delete p.due
			else if (!b.loading && b.sync === "Off") scAmPitchBack(Number(d))
		}
	}
	function scAmLent() { return Object.keys(scAmPitch).some(d => scAmPitch[d].due) }
	function scAmSyncBack() {
		if (scAmSyncWas < 0) return
		for (let i = 1; i <= 4; i++) scAmOwnTempo(i)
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
	function scAmPlanOf(d, look, done, at) { // at: the place from which the DJ's song comes in, -1: its Cue point
		const uuid = /databaseUuid=([0-9A-Za-z-]+)/.exec(look.song), g = name => String(scAmProp(d, name).string || "")
		const tid = g("Track/TrackId"), id = /trackId=([0-9]+)/.exec(look.song) || /^([0-9]+)/.exec(tid)
		const who = uuid && id ? "databaseUuid=" + uuid[1] + "&trackId=" + id[1]
			: "net=" + encodeURIComponent(g("Track/TrackNetworkPath").substring(0, 512)) + "&uri=" + encodeURIComponent(g("Track/TrackUri").substring(0, 512)) + "&tid=" + encodeURIComponent(tid.substring(0, 32))
		scAmAsk("GET", "http://127.0.0.1:8080/v1/enginex/automix/song?bars=" + scAutoMixBars + "&" + who + (at >= 0 ? "&at=" + Math.round(at) : ""), v => done(v && v.known && Math.abs(v.lengthMs - look.len) < 3000 ? v : null))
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
		// The first look after the screen has stood still sees the decks as they were before, and the next one is right: it is passed over. Where every look
		// comes late, only the first of them is.
		const late = scAmNow > 0 && now - scAmNow > (scAmQuick ? 300 : 600), pass = late && !scAmLate
		if (late) { scAmStood = scAm.phase === "wait" ? 0 : now - scAmNow; scAmStoodAt = now }
		scAmLate = late; scAmNow = now
		if (pass) return
		if (scAmWhyShown && (now - scAmWhyAt >= 12000 || (scAmWhyDeck && !scAmWhyClosed(scAmWhyDeck)))) scAmWhyShown = false
		scAmFullAsk()
		if (!scAutoMixOn) { scAmPitchDue(); scAmRangesBack(); scAmQuick = Object.keys(scAmOwed).length > 0 || Object.keys(scAmWide).length > 0 || scAmLent(); return } // switched off: only that
		if (scAm.out && !scAmUsable(scAm.out) || scAm.into && !scAmUsable(scAm.into)) scAmSteered()
		if (scAm.coming && !scAmUsable(scAm.coming.deck)) scAm.coming = null
		const looks = [null, null, null, null, null]
		for (let d = 1; d <= 4; d++) if (scAmUsable(d) || d === scAm.out || d === scAm.into) looks[d] = scAmLook(d)
		if (scAm.hush) scAmHush(looks, now)
		scAmKeepBook(looks, now)
		scAmWaysLeft(looks, now)
		if (scAm.glide) scAmGlide(looks, now)
		scAmPitchDue()
		scAmRangesBack()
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
		scAmQuick = !!scAm.glide || Object.keys(scAmWide).length > 0 || scAmLent() || ["load", "armed", "mix", "close"].indexOf(scAm.phase) >= 0 || (scAm.phase === "ready" && scAm.soon)
	}

	// One song plays by itself. Load the next one when its end comes near.
	function scAmWait(looks, now) {
		const on = [1, 2, 3, 4].filter(d => looks[d] && looks[d].plays && !(scAm.hush && scAm.hush.deck === d))
		const d = on.length === 1 ? on[0] : 0
		if (!d || !looks[d].loaded || !looks[d].song) { scAm.out = 0; scAm.song = ""; return }
		const a = looks[d]
		if (scAm.out !== d || scAm.song !== a.song) { scAm.out = d; scAm.song = a.song; scAm.plan = null; scAm.asked = false; scAm.none = false; scAm.why = ""; scAmWhy = ""; scAmWhySaid = ""; scAmWhyShown = false; scAmTurn++ }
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
		const theirs = scAmTheirs(d, looks), left = scAmUntil(a, now, theirs > 0)
		if (left === null) { scAm.none = true; scAm.why = "too late"; return } // plain Continue
		if (left > scAmLeadMs || scAm.hush) return
		if (theirs) {
			const b = looks[theirs]
			if (!scAmStill(theirs, b, now)) { scAm.why = "the DJ is at the next song"; return } // looked for again until it is too late
			if (!scAmOpen(theirs)) { scAmWhyTell(scAmWhyClosed(theirs), theirs); scAm.why = "the next song's channel is shut"; return }
			scAm.into = theirs; scAm.before = b.song; scAm.at = now; scAm.next = null; scAm.nextAsked = false; scAm.soon = false
			scAm.theirs = true; scAm.bring = b.song; scAm.chosen = now; scAm.phase = "ready"; scAm.why = ""
			return
		}
		if (left > scAmRowLeftMs && scAmScrolls(now)) return
		for (const o of scAmOrder(d)) {
			const b = looks[o]
			if (!b || !scAmFree(o, b, now)) continue
			scAm.into = o; scAm.before = b.song; scAm.at = now; scAm.next = null; scAm.nextAsked = false; scAm.soon = false; scAm.theirs = false; scAm.bring = ""; scAm.chosen = now
			// Ours from the last time, never played: Engine passes over a song that is on a deck, and it would be left out.
			if (b.loaded && scAm.ours[o] === b.song && scAm.played[o] !== b.song) { scAm.bring = b.song; scAm.phase = "ready"; return }
			// Silent while it is loaded: a song that Engine starts by itself (scAmKeepBook) is not heard.
			scAm.phase = "load"; scAm.pressed = false; scAm.stopped = false; scAm.heldAt = now
			scAmFade("d" + o + "=silent:1:12000", ok => {
				if (!ok) { root.scAm.none = true; root.scAmBack("the hook does not answer"); return }
				if (!root.scAmUsable(o) || !root.scAmUsable(root.scAm.out)) return // since then; the next look sees it
				root.scAm.pressed = true; root.scAm.coming = {deck: o, before: root.scAm.before, at: root.scAm.at}
				root.scPress("/Engine/Deck" + o + "/Track/NextTrack")
			})
			return
		}
		for (const o of scAmOrder(d)) {
			const b = looks[o]
			if (!b || !scAmUsable(o) || b.plays || b.loading || (scAm.heard[o] && now - scAm.heard[o].touched < scAmHandsOffMs)) continue
			if (b.loaded && !scAmWasPlayed(o, b.song) && scAm.ours[o] !== b.song) continue // heard for a while and not to its end: it stays
			const kind = scAmWhyClosed(o)
			if (kind) { scAmWhyTell(kind, o); break }
		}
		scAm.why = "no free deck" // looked for again until it is too late, and then Continue does it
	}
	// How long until the transition, in real time. null: there is not enough left of the song. Jumped past the place, or switched on behind it: a plain
	// fade that is as short as it has to be. loaded: the next song is on its deck already (the DJ's own), so it is waited for as long as there is time.
	function scAmUntil(a, now, loaded) {
		const p = scAm.plan
		// Past the place only because the screen has stood still, and the next song is ready: on the beat all the same, and in by so much later (scAmArmed).
		const stood = scAm.phase === "ready" && now - scAmStoodAt < 1000 && (p.toMs - a.pos) / a.rate > scAmShortestMs + 1000 ? scAmStood : 0
		if (a.pos <= p.fromMs + (250 + stood) * a.rate) return (p.fromMs - a.pos) / a.rate
		const lead = loaded ? scAmArmMs + 500 : scAmLateMs, from = a.pos + lead * a.rate
		if ((p.toMs - from) / a.rate < scAmShortestMs) return null
		scAm.plan = {known: p.known, lengthMs: p.lengthMs, fromMs: from, toMs: p.toMs, beat: false, bpm: p.bpm, inMs: p.inMs, inBeat: false, inBpm: 0, cue: p.cue, late: true}
		return lead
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
			const speed = root.scTr("/Engine/Deck" + scAm.into + "/Speed"), mine = scAmPitch[scAm.into]
			if (speed && mine) {
				// Still what SYNC has put there, or no look has seen that yet: the DJ's own tempo goes back as soon as SYNC is off (scAmPitchDue).
				// Else when the deck is used again.
				if (!(mine.now >= 0) || Math.abs(speed.value - mine.now) < 0.0005) mine.due = scAmNow
				mine.now = speed.value
			}
			scAmUnSync(scAm.into)
		}
		if (scAm.relight) scPress("/Engine/Deck" + scAm.into + "/Sync") // as the DJ has left it
		if (scAmWide[scAm.into]) scAmWide[scAm.into].due = true
		scAmOver(why)
	}
	// One of the two decks is not ours any more: DVS was switched on for it (#333) and a control record steers it, its channel was switched to Line, or it
	// shows another player's deck. Nothing here touches it from now on.
	function scAmSteered() {
		const why = scDvsOn[scAm.out] || scDvsOn[scAm.into] ? "a control record" : "a deck is not ours any more"
		if (scAm.phase === "mix" || scAm.phase === "close") scAmLetGo(why)
		else if (scAm.phase !== "wait") scAmBack(why)
		if (!scAmUsable(scAm.out)) { scAm.out = 0; scAm.song = "" }
	}
	// Plain Continue for this song. The next one that is on the free deck already is taken off again: Engine passes over a song that is on a deck,
	// and Continue would leave it out.
	function scAmLeave(why) {
		const d = scAm.into, b = d ? scAmLook(d) : null
		if (b && b.loaded && !b.plays && !scAm.theirs && b.song === scAm.ours[d] && scAm.played[d] !== b.song) { delete scAm.ours[d]; scPress("/Engine/Deck" + d + "/Unload") }
		scAm.none = true
		scAmBack(why)
	}
	function scAmOver(why) {
		scAmTurn++
		scAmSyncBack()
		scAm.phase = "wait"; scAm.into = 0; scAm.why = why; scAm.unsync = false; scAm.relight = false; scAm.soon = false
	}

	function scAmLoad(a, b, now) {
		const here = b.loaded && !!b.song && b.song === scAm.ours[scAm.into] && b.song !== scAm.before
		if (!scAmStands(a, here ? {plays: false} : b)) return
		if (!scAm.pressed) { if (now - scAm.at > 3000) { scAm.none = true; scAmBack("the hook does not answer") } return }
		if (!here && now - scAm.heldAt > 4000) { scAm.heldAt = now; scAmFade("d" + scAm.into + "=silent:1:12000") } // no longer than somebody asks for it
		if (b.loading) { scAm.at = now; if ((scAm.plan.toMs - a.pos) / a.rate < scAmShortestMs) { scAm.none = true; scAmBack("the next song did not come") } return }
		if (here) {
			if (b.plays) { if (scAm.stopped && now - scAm.at > 500) { scAmPlay(scAm.into, false); scAm.at = now } scAm.stopped = true; return }
			if (scAm.stopped) scAmOwnSeek(scAm.into, 0, b.len)
			scAmFull([scAm.into])
			scAm.bring = b.song; scAm.phase = "ready"; scAm.at = now
			return
		}
		// Engine has none (a list with one song), or it could not be loaded.
		if (now - scAm.at > 10000) { scAm.none = true; scAm.coming = null; scAmBack("no next song") }
	}
	// Our next song gives way to one that the DJ has prepared since: it is taken off again, or Engine would pass over it.
	function scAmYield(now) {
		const d = scAm.into, order = scAmOrder(scAm.out)
		for (const o of order) {
			const h = scAm.heard[o], look = o !== d && h && h.loaded > scAm.chosen ? scAmLook(o) : null
			if (!look || look.loading || look.plays || !scAmUsable(o) || !scAmPrepared(o, look) || !(scAmOpen(o) || o === order[0])) continue
			scAmLeave("the DJ has another song ready"); scAm.none = false
			return true
		}
		return false
	}
	function scAmReady(a, b, now) {
		if (!scAmStands(a, b)) return
		if (b.loading) return
		// Another song on the free deck: the DJ's own, and it is the next one. Emptied: Continue, as ever.
		if (!b.loaded) { scAm.none = true; scAmOver("the free deck was emptied"); return }
		if (b.song !== scAm.bring) { scAmBack("another song on the free deck"); return }
		// The DJ is at it: it is taken again when they have let go, from where they have left it.
		if (scAm.heard[scAm.into].touched > scAm.chosen && (scAm.theirs || !scAm.ours[scAm.into])) { scAmBack("the DJ is at the next song"); return }
		if (!scAm.theirs && scAmYield(now)) return
		if (!scAm.nextAsked || (!scAm.next && now - scAm.nextAt > 4000)) { // asked again while a new song is still analysed
			scAm.nextAsked = true; scAm.nextAt = now
			const chosen = scAm.chosen
			// From where they have left it, unless its end is so near that nothing would be left of it after the transition.
			const enough = b.len - b.pos > (scAm.plan.toMs - scAm.plan.fromMs) / a.rate + 10000
			scAmPlanOf(scAm.into, b, v => { if (v && root.scAm.phase === "ready" && root.scAm.chosen === chosen) root.scAm.next = v }, scAm.theirs && scAm.heard[scAm.into].moved && enough ? b.pos : -1)
		}
		scAmAskAgain(a, now)
		const left = scAmUntil(a, now, scAm.theirs)
		if (left === null) { scAmLeave("too late"); return }
		scAm.soon = left < scAmArmMs + 1000
		if (left > scAmArmMs) return
		if (!scAmOpen(scAm.into)) {
			const kind = scAmWhyClosed(scAm.into)
			scAmWhyTell(kind, scAm.into)
			// A crossfader is not fought: the song stays where it is, and the mix goes on when the crossfader has been moved over, or ends with the time.
			// The DJ's own song is waited for as well; ours is taken off again, and Continue goes on.
			if (kind !== "crossfader") { if (scAm.theirs) scAmBack("the channel is shut"); else scAmLeave("the channel is shut") }
			return
		}
		scAm.unfit = scAmUnfit(a, b); scAm.inTime = !scAm.unfit
		scAm.phase = "armed"; scAm.looks = 0; scAm.taken = false; scAm.set = false; scAm.at = now; scAm.unsync = false
		scAmFade("d" + scAm.into + "=silent:1:15000", ok => { root.scAm.taken = ok; if (!ok) root.scAmLeave("the hook does not answer") })
	}
	// In time only on two steady grids and within the range of the pitch fader of the deck that comes in. "": so it is; else what stands against it, for
	// the log (autoMixApart in pkg/webui/auto_mix.go).
	function scAmUnfit(a, b) {
		const n = scAm.next, p = scAm.plan
		if (!scAutoMixSync) return "off"
		if (!p.beat) return p.late ? "late" : p.known ? "old-grid" : "old-unknown"
		if (!n || !n.inBeat || !(b.own > 0) || !(a.bpm > 0)) return n ? "new-grid" : "new-unknown"
		let range = Math.max(scAmPct(scAm.into), scAutoMixRange) // Auto Mix Range: scAmWiden
		if (scSyncGuardPct > 0) range = Math.min(range, scSyncGuardPct)
		// Sync Mode on Tempo: the old song would lose the player it follows, see scAmSyncOn
		if (scAmSyncPref && scAmSyncPref.string === "Tempo" && a.sync !== "Off" && !scAmProp(scAm.out, "DeckIsMaster").state) return "led"
		if (!(Math.abs(a.bpm / b.own - 1) * 100 < range - 0.05)) return "range"
		return scAmProp(scAm.out, "DeckIsMaster").state || a.sync !== "Off" || !scAmLedElsewhere() ? "" : "led"
	}
	// Another player leads, and the old song does not follow it. MASTER is never taken away from there: a plain fade.
	function scAmLedElsewhere() {
		for (let d = 1; d <= 4; d++) if (scAmUsable(d) && scAmProp(d, "DeckIsMaster").state) return false
		return true // Engine makes a deck that plays alone the leader by itself, so with none of ours it is somebody else
	}
	function scAmArmed(a, b, now) {
		if (!scAmStands(a, b)) return
		// Another song, or one that is still coming: the DJ's own, in the last moment. This transition was not made for it.
		if (!b.loading && !b.loaded) { scAm.none = true; scAmBack("the free deck was emptied"); return }
		if (b.loading || b.song !== scAm.bring) { scAmBack("another song on the free deck"); return }
		if (scAm.heard[scAm.into].touched > scAm.chosen && (scAm.theirs || !scAm.ours[scAm.into])) { scAmBack("the DJ is at the next song"); return }
		if (scAm.set && scAm.sought >= 0 && now - scAm.soughtAt > 300 && scAm.looks > scAmSureLooks && Math.abs(b.pos - scAm.sought) > 700) { scAm.heard[scAm.into].touched = now; scAm.heard[scAm.into].moved = true; delete scAm.ours[scAm.into]; scAmBack("the DJ is at the next song"); return }
		scAm.looks++
		if (now - scAm.at > (scAm.taken ? 8000 : 1000) && scAm.looks > 10) { if (scAm.taken) scAmBack("a jump on the old deck"); else scAmLeave("the hook does not answer"); return }
		if (!scAm.taken) return
		if (!scAm.set) {
			scAm.set = true; scAm.at = now; scAm.looks = 0 // from here on: a screen that stood still sees the deck as it was before, and times alone say nothing
			scAm.glide = null // the tempo stands during a transition
			scAmPitchBack(scAm.into)
			const n = scAm.next
			scAm.sought = -1
			if (n && n.inMs >= 0) { scAmSeek(scAm.into, n.inMs, b.len); scAm.sought = n.inMs; scAm.soughtAt = now }
			if (scAm.inTime) {
				scAmWiden(scAm.into, b.song, a.bpm / b.own)
				if (!scAmProp(scAm.out, "DeckIsMaster").state && a.sync === "Off") scPress("/Engine/Deck" + scAm.out + "/RequestMaster")
				// Lit by the DJ: off and on again. Engine holds a deck with SYNC on a clock of its own, and when the song that plays is moved by its waveform
				// while the next one stands ready, that clock can stay where it was: the next one came in a third of a beat beside it. A second press alone does not help.
				if (b.sync === "Off") { scAm.unsync = true; scAmSyncOn(scAm.into) }
				else { scAm.relight = true; scAmUnSync(scAm.into) }
			}
			return
		}
		if (scAm.relight) {
			if (b.sync !== "Off" && (now - scAm.at < 1000 || scAm.looks <= 10)) return
			scAm.relight = false; scAm.at = now; scAm.looks = 0
			scAmSyncOn(scAm.into)
			delete scAmPitch[scAm.into] // its tempo was the other song's, not the deck's own
			return
		}
		if (scAm.inTime) {
			const held = b.sync === "BeatOrBarSync", mine = scAmPitch[scAm.into], speed = root.scTr("/Engine/Deck" + scAm.into + "/Speed")
			// What SYNC has put there, also when it follows the other one's tempo. A tempo beside the other one's is not SYNC's.
			if (held && scAm.unsync && mine && speed && Math.abs(b.bpm - a.bpm) < 0.05) mine.now = speed.value
			// The deck has not taken it: two songs beside each other are no transition in time.
			if (!held && now - scAm.at > 1000 && scAm.looks > 10) { scAm.inTime = false; scAm.unfit = "not-taken"; scAmSyncBack(); if (scAm.unsync) { scAm.unsync = false; scAmUnSync(scAm.into) } }
		}
		if ((scAm.plan.fromMs - a.pos) / a.rate > 25) return
		if (scAm.inTime && b.sync !== "BeatOrBarSync" && scAm.looks <= 10) return // half a second at the most, and the new song comes in so many beats later
		// The new song is silent when it starts and SYNC puts it on the beat of the old one, so a look that comes some hundredths late is not heard.
		const ms = Math.round(Math.max(scAmShortestMs / 2, (scAm.plan.toMs - a.pos) / a.rate))
		if (scAm.inTime && b.sync !== "BeatOrBarSync") { scAm.inTime = false; scAm.unfit = "not-taken"; scAmSyncBack() }
		scAm.phase = "mix"; scAm.at = now; scAm.ms = ms; scAm.taken = false; scAm.shutAt = 0
		scAm.hands[1] = scAmHand(scAm.out); scAm.hands[2] = scAmHand(scAm.into)
		scAm.last = {a: {at: now, pos: a.pos, odd: 0}, b: {at: now, pos: b.pos, odd: 0}, plays: false, syncA: a.sync, syncB: b.sync}
		scAm.looks = 0
		// The screen stood still: it comes in so many beats later, to the fraction. SYNC goes to the nearest beat, and from a whole one that can be the wrong one.
		// A look in time is less than a tenth of a beat late, and nothing is moved then.
		const beats = scAm.inTime ? (a.pos - scAm.plan.fromMs) * a.own / 60000 : 0
		if (beats >= 0.25) scAmSeek(scAm.into, scAm.next.inMs + beats * 60000 / b.own, b.len)
		scAmPlay(scAm.into, true)
		const eq = scAmEqPlaces()
		scAmFade("d" + scAm.out + "=out:" + ms + ":8000" + eq[0] + "&d" + scAm.into + "=in:" + ms + (eq[1] ? ":0" + eq[1] : "") + (scAm.inTime ? "" : "&apart=1&why=" + scAm.unfit) + "&bpm=" + a.bpm.toFixed(1) + ":" + b.own.toFixed(1), ok => { root.scAm.taken = ok; if (!ok) root.scAmLetGo("the hook does not answer") })
	}
	// Auto Mix Style "EQ", for two songs on the same beat only: where in each song the basses change hands, as the frame of that song and its frames a
	// second (:frame:rate). On the bar line in the middle, or so many beats later as the new song is without bass. Else nothing: the plain fade.
	function scAmEqPlaces() {
		const p = scAm.plan, n = scAm.next, none = ["", ""]
		if (scAutoMixStyle !== "eq" && scAutoMixStyle !== "light" || !scAm.inTime || !n || !(p.midMs > 0) || !(p.beatMs > 0) || !(n.inBeatMs > 0)) return none
		// Both are counted from the plan of the song that goes: the other one may have been asked for when the length was another.
		const mid = Math.round((p.midMs - p.fromMs) / p.beatMs), late = Math.min(n.bassLate || 0, mid / 2)
		const at = (d, ms) => { const hz = scAmProp(d, "Track/SampleRate").value; return hz > 0 ? ":" + Math.round(ms * hz / 1000) + ":" + Math.round(hz) + (scAutoMixStyle === "light" ? ":1" : "") : "" }
		const places = [at(scAm.out, p.midMs + late * p.beatMs), at(scAm.into, n.inMs + (mid + late) * n.inBeatMs)]
		return places[0] && places[1] ? places : none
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
		// Its time is over and the old song has run out before it was stopped: no hand has loaded what is there now.
		if (gone > scAm.ms - 300 && b.song === scAm.bring && b.plays && (a.loading || a.song !== scAm.song)) { scAm.phase = "close"; scAm.at = now; scAmClose(a, b, now); return }
		if (!scAm.taken && gone > 1000 && scAm.looks > 10) return scAmLetGo("the hook does not answer")
		if (scAmMoved(scAm.hands[1], scAmHand(scAm.out)) || scAmMoved(scAm.hands[2], scAmHand(scAm.into))) return scAmLetGo("a control was moved")
		if (a.song !== scAm.song || b.song !== scAm.bring) return scAmLetGo("a song was loaded")
		if (!b.plays && (w.plays || (gone > 1500 && scAm.looks > 10))) return scAmLetGo(w.plays ? "the new song was stopped" : "the new song did not start")
		if (!a.plays && gone < scAm.ms - 300) return scAmLetGo("the old song was stopped")
		if (gone > 700 && (a.sync !== w.syncA || b.sync !== w.syncB)) return scAmLetGo("SYNC was pressed")
		if (a.plays && scAmJumped(w.a, a, now)) return scAmLetGo("a jump on the old deck")
		if (!w.plays || gone < 700 || scAm.looks <= 10) { w.b.pos = b.pos; w.b.at = now } // SYNC puts it on the beat when it starts
		else if (scAmJumped(w.b, b, now)) return scAmLetGo("a jump on the new deck")
		w.plays = b.plays
		// The DJ plays with the crossfader and it goes on. Where the new song has been out of hearing for a while, one line says so.
		if (scAmWhyClosed(scAm.into) !== "crossfader") scAm.shutAt = 0
		else if (!scAm.shutAt) scAm.shutAt = now
		else if (now - scAm.shutAt > 2000) scAmWhyTell("crossfader", scAm.into)
		if (gone < scAm.ms + 40 && a.pos < scAm.plan.toMs + 60) return
		// The DJ holds the crossfader on the old song's side: stopped now, there would be silence. It plays on, and Continue goes on behind it.
		if (scAm.shutAt && now - scAm.shutAt > 2000) { const old = scAm.out; scAmLetGo("the crossfader is on the other side"); delete scAm.guard[old]; return }
		scAm.phase = "close"; scAm.at = now
		scAmOwnHand(scAm.out, 2000) // our own stop, and its pitch put back, are no hand: the deck is free for the next song at once
		scAmPlay(scAm.out, false)
	}
	function scAmClose(a, b, now) {
		if (a.plays && a.song === scAm.song) {
			if (now - scAm.at > 1500) scAmLetGo("the old song did not stop")
			else if (now - scAm.at > 500) scAmPlay(scAm.out, false)
			return
		}
		if (a.loading || a.song !== scAm.song || a.len - a.pos < 60) { // at its very end
			scAm.hush = {deck: scAm.out, was: scAm.song, at: now, held: now, came: 0, here: 0, stopped: 0}
			scAm.coming = {deck: scAm.out, before: scAm.song, at: now}
			scAmFade("d" + scAm.out + "=silent:1:12000")
			scAmFull([scAm.into])
		} else scAmFull([scAm.out, scAm.into])
		scAm.played[scAm.out] = scAm.song
		const d = scAm.into, inTime = scAm.inTime, speed = root.scTr("/Engine/Deck" + d + "/Speed"), handed = scAmTempoHanded(d)
		scAmPitchBack(scAm.out)
		if (scAmWide[scAm.out]) scAmWide[scAm.out].due = true
		if (scAmPitch[d] && speed) scAmPitch[d].now = handed ? -1 : speed.value
		if (scAmWide[d] && speed) scAmWide[d].left = handed ? -1 : speed.value
		if (scAm.unsync) { scAmKeepSpeed = d; scAm.unsync = false; scAmUnSync(d) }
		scAmOver("")
		if (!inTime && scAmWide[d]) scAmWide[d].due = true // on a beat it keeps the old one's tempo: as wide as needed until the song is over
		if (inTime && scAutoMixReturn && speed && !handed) {
			scAm.glide = scAmWayBack(d, b, now + 1000, 0.5)
			scAm.ways[d] = {song: b.song, to: scAmPitch[d] ? scAmPitch[d].was : 0.5, now: speed.value, hand: speed.softValue}
		}
	}
	// The DJ has moved the pitch fader of the deck that comes in since the mix began.
	function scAmTempoHanded(d) {
		const s = root.scTr("/Engine/Deck" + d + "/Speed"), was = scAm.hands[2]
		return !!s && s.softValue !== undefined && !!was && Math.abs(s.softValue - was[scAmHandNames.length]) > 0.03
	}
	// The screen stood still at the end of a transition, and the old song ran to its very end: Continue puts the next one on that deck and starts it by
	// itself, beside the song that has just come in. It is not let into the room; it is stopped and waits there as our next song.
	function scAmHush(looks, now) {
		const h = scAm.hush, look = looks[h.deck], book = scAm.heard[h.deck]
		const over = () => { root.scAm.hush = null; root.scAmFull([h.deck]) }
		if (!look || now - h.at > 180000) return over()
		if (now - h.held > 4000) { h.held = now; scAmFade("d" + h.deck + "=silent:1:12000") } // no longer than somebody asks for it
		if (look.loading) { h.came = now; return }
		if (!look.loaded || look.song === h.was) { // Continue has none, or it did not come (a stream that failed): a song that comes on this deck much later is the DJ's
			if (now - h.at <= (h.came ? 20000 : 2000) || now - h.came < 3000) return
			if (scAm.coming && scAm.coming.deck === h.deck) scAm.coming.none = true
			return over()
		}
		if (!h.here) h.here = now
		if (look.plays) { if (now - h.stopped > 500) { h.stopped = now; scAmPlay(h.deck, false) } return }
		if (now - (h.stopped || h.here) < (h.stopped ? 300 : 1000)) return
		if (book) { scAmOwnHand(h.deck, 1000); book.touched = 0; book.moved = false }
		if (h.stopped) scAmOwnSeek(h.deck, 0, look.len)
		scAm.ours[h.deck] = look.song
		over()
	}
	// The way of a deck's tempo from where it is to `to`, over the chosen bars of the song there. It moves evenly: its middle counts the bars.
	function scAmWayBack(d, b, at, to) {
		const own = b.own || b.bpm
		return {deck: d, song: b.song, to: to, at: at, ms: scAmBackOver(b.bpm, own) * 4 * 60000 / Math.max(60, (b.bpm + own) / 2), from: -1, wrote: -1}
	}
	// A way back that has not come to its end is kept in mind for its deck, also after a pause or a transition that was taken over: {song: whose it is,
	// to: where the deck's tempo stood before the transition, now: what we have left there, hand: where the pitch fader stood}. When that song is gone or
	// another one is there, the tempo goes to where it stood, or the next song would come in as far off as the way back was from its end.
	function scAmWaysLeft(looks, now) {
		for (const d in scAm.ways) {
			const w = scAm.ways[d], b = looks[d], speed = root.scTr("/Engine/Deck" + d + "/Speed")
			if (b && (b.loading || b.song === w.song)) continue
			delete scAm.ways[d]
			// Not ours to set: a copy, a record or a player on Line by now; or a hand has been on the tempo since our last step.
			if (!b || !speed || scDvsOn[d] || Math.abs(speed.value - w.now) > 0.002 || Math.abs(speed.softValue - w.hand) > 0.03 && speed.softValue !== speed.value) continue
			delete scAmPitch[d]
			if (!b.plays) speed.value = w.to
			else { // the next song has started already, as Continue does it: no jump, the way goes on
				scAm.glide = scAmWayBack(Number(d), b, now, w.to)
				scAm.ways[d] = {song: b.song, to: w.to, now: speed.value, hand: speed.softValue}
			}
		}
	}
	function scAmLetGo(why) {
		scAmFull([scAm.out, scAm.into])
		if (scAm.phase === "mix" || scAm.phase === "close") {
			scAm.guard[scAm.out] = scAm.song
			for (const d of [scAm.out, scAm.into]) if (scAm.heard[d]) scAm.heard[d].touched = scAmNow
		}
		scAm.glide = null; scAm.unsync = false
		const s = root.scTr("/Engine/Deck" + scAm.into + "/Speed")
		if (scAmWide[scAm.into] && s && (scAm.phase === "mix" || scAm.phase === "close")) scAmWide[scAm.into].left = scAmTempoHanded(scAm.into) ? -1 : s.value
		for (const d of [scAm.out, scAm.into]) if (scAmWide[d]) scAmWide[d].due = true
		scAmOver(why)
	}
	// Back to the song's own tempo over 2 to 64 bars, in steps nobody hears. Ends where a hand takes the tempo.
	function scAmGlide(looks, now) {
		const g = scAm.glide, b = looks[g.deck], speed = root.scTr("/Engine/Deck" + g.deck + "/Speed")
		if (!b || !speed || b.song !== g.song || !b.plays) { scAm.glide = null; return } // scAm.ways keeps it in mind
		if (now < g.at) return
		// SYNC that the DJ has lit stays lit (#590). The deck that leads has a tempo of its own all the same, and who follows it comes along.
		const bound = b.sync !== "Off" && !scAmProp(g.deck, "DeckIsMaster").state
		const w = scAm.ways[g.deck]
		if (g.from < 0) {
			if (bound) { if (now - g.at > 3000) { scAm.glide = null; delete scAm.ways[g.deck] } return } // SYNC has the tempo: it is the DJ's
			// Changed since the mix has ended, where scAmClose has noted both: a hand, and the tempo is the DJ's.
			if (w && (Math.abs(speed.value - w.now) > 0.002 || Math.abs(speed.softValue - w.hand) > 0.03 && speed.softValue !== speed.value)) { scAm.glide = null; delete scAm.ways[g.deck]; return }
			g.from = g.wrote = speed.value; g.hand = speed.softValue; g.at = now
			if (w) { w.now = g.wrote; w.hand = g.hand }
			return
		}
		if (bound || Math.abs(speed.value - g.wrote) > 0.002 || Math.abs(speed.softValue - g.hand) > 0.03 && speed.softValue !== speed.value) { scAm.glide = null; delete scAm.ways[g.deck]; return }
		const k = Math.min(1, (now - g.at) / g.ms)
		g.wrote = speed.value = k >= 1 ? g.to : g.from + (g.to - g.from) * k
		if (scAmWide[g.deck]) scAmWide[g.deck].left = g.wrote
		if (scAmPitch[g.deck]) scAmPitch[g.deck].now = g.wrote
		if (w) w.now = g.wrote
		if (k >= 1) { scAm.glide = null; delete scAm.ways[g.deck]; if (scAmWide[g.deck]) scAmWide[g.deck].due = true }
	}
