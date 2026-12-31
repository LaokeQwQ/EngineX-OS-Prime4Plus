	// PRIME 4+ advisory displays. No playback, tempo or Cue writes. A visible local header
	// opts into one shared clock for the pair, independent of the stock Cue Countdown option.
	property int scGuideViewers: 0
	readonly property bool scGuideEnabled: (root.scDropGuide || root.scVocalRadar) && root.scBoard === "JC11S" &&
		root.scUiLoaded && !root.scMinimalVisuals && !root.scControlCenterOpen && !root.dialogOpen && !root.scBrowserVisible() &&
		root.scGuideA >= 1 && root.scGuideA <= 4 && root.scGuideB >= 1 && root.scGuideB <= 4 && root.scGuideA !== root.scGuideB
	readonly property var scGuideSession: root.scGuideEnabled && root.scGuideViewers > 0 ? root.scGuidePair() : null
	property string scGuideDrop: ""
	property int scGuideInterval: 500
	property var scGuideRadar: null
	property var scGuideQuery: null
	property real scGuideNextRadar: 0

	// These bindings follow edits, transport edges and track identities. Position, beat and
	// pitch are sampled by the clock, NOT subscribed to at the rate of the waveform.
	function scGuideDeck(d, cue) {
		if (root.scShadowVisible(d)) return null
		const p = name => root.scTr("/Engine/Deck" + d + "/" + name)
		const state = name => { const t = p(name); return !!(t && t.state) }
		const preview = p("Track/CueAction")
		if (!state("Track/SongLoaded") || state("Track/SongLoading") || !state("Track/SongAnalyzed") ||
			state("Track/LoopEnableState") || state("Track/SlipModeActive") || state("ExternalScratchWheelTouch") ||
			state("PlatterUserAction") || (preview && Number(preview.value) > 0)) return null
		const text = name => { const t = p("Track/" + name); return t && t.string || "" }
		const song = text("TrackUri") || text("TrackNetworkPath")
		const track = /^([0-9]+)/.exec(String(text("TrackId")))
		const hz = p("Track/SampleRate"), pos = p("Track/TrackPosition"), len = p("Track/TrackLength")
		const own = p("OriginalBPM"), bpm = p("CurrentBPM"), beat = p("BeatNumber")
		if (!hz || !(hz.value > 0) || !pos || !len || !(len.unnormalized > 0) || !own || !bpm || !beat) return null
		const key = "Track/QuickCue" + cue
		const mark = cue >= 1 && cue <= 8 && state(key + "Exists") ? p(key + "Position") : null
		return { d: d, song: song, track: track ? Number(track[1]) : 0, playing: state("PlayState"),
			hz: hz.value, pos: pos, own: own, bpm: bpm, beat: beat,
			target: mark && mark.value >= 0 && mark.value <= len.unnormalized ? mark.value : -1 }
	}
	function scGuidePair() {
		const a = root.scGuideDeck(root.scGuideA, root.scDropGuide ? root.scGuideCueA : 0)
		if (!a) return null
		const b = root.scGuideDeck(root.scGuideB, root.scDropGuide ? root.scGuideCueB : 0)
		if (!b || (!a.playing && !b.playing)) return null
		const drop = root.scDropGuide && a.target >= 0 && b.target >= 0
		const bars = root.scVocalRadar && (a.song || a.track) && (b.song || b.track) &&
			[8, 16, 32].indexOf(root.scRadarBars) >= 0 ? root.scRadarBars : 0
		return drop || bars ? {a: a, b: b, drop: drop, bars: bars} : null
	}

	// Source seconds to target * original/current tempo = wall seconds. Express their
	// difference in beats of the playing reference deck (A for dual playback).
	function scGuideSeconds(deck) {
		const pos = deck.pos.unnormalized, own = deck.own.unnormalized, bpm = deck.bpm.unnormalized
		if (!(deck.beat.unnormalized >= 0 && pos >= 0 && pos <= deck.target && own > 0 && bpm > 0)) return NaN
		return (deck.target - pos) / deck.hz * own / bpm
	}
	function scGuideTiming(pair) {
		const first = pair.a.playing ? pair.a : pair.b, second = pair.a.playing ? pair.b : pair.a
		const beats = (root.scGuideSeconds(first) - root.scGuideSeconds(second)) * first.bpm.unnormalized / 60
		if (!isFinite(beats) || Math.abs(beats) > 2048) return ""
		const both = second.playing, d = "D" + second.d + " ", n = Math.abs(beats)
		// Accelerate only around the launch instant so even a short NOW window is visible.
		root.scGuideInterval = both || beats < -0.15 || beats > 8 ? 250 : beats > 2 ? 125 : 50
		const zh = root.scLang === "zh-Hans" || root.scLang === "zh-Hant", es = root.scLang === "es"
		if (n <= 0.15) return d + (both ? (zh ? "同步" : "SYNC") : (zh ? (root.scLang === "zh-Hant" ? "現在" : "现在") : es ? "YA" : "NOW"))
		const amount = (n < 4 ? Math.round(n * 4) / 4 : Math.round(n)) + (zh ? "拍" : es ? "p" : "b")
		if (beats < 0) return d + (zh ? "晚" : es ? "tarde " : "late ") + amount
		if (both) return d + (zh ? "早" : es ? "antes " : "early ") + amount
		return d + (zh ? amount + (root.scLang === "zh-Hant" ? "後" : "后") : (es ? "en " : "in ") + amount)
	}
	function scGuideText(d) {
		const r = root.scGuideRadar
		if (root.scGuideDrop && (d === root.scGuideA || !r || !r.overlap)) return root.scGuideDrop
		if (!r) return ""
		const tw = root.scLang === "zh-Hant", zh = root.scLang === "zh-Hans" || tw, es = root.scLang === "es"
		if (d === root.scGuideB && r.overlap && r.delayBars > 0)
			return (tw ? "人聲 +" : zh ? "人声 +" : es ? "VOZ +" : "VOX +") + r.delayBars + (tw ? "小節" : zh ? "小节" : es ? " comp" : " bars")
		return (tw ? "重疊 " : zh ? "重叠 " : es ? "VOZ × " : "VOX × ") + r.overlap + "/" + r.bars
	}

	// A prediction belongs to this exact pair and playhead path. A seek, reload, pitch
	// change or timeout must never carry a reassuring empty strip to another passage.
	function scGuideFresh(s, now) {
		if (!s || s.pair !== root.scGuideSession || now < s.at || now - s.at > 2600) return false
		const near = (deck, at, rate) => {
			const speed = deck.bpm.unnormalized / deck.own.unnormalized
			const ahead = deck.playing ? (now - s.at) / 1000 * rate : 0
			return Math.abs(speed - rate) < 0.01 && Math.abs(deck.pos.unnormalized / deck.hz - at - ahead) < (deck.playing ? 0.35 : 0.05)
		}
		return near(s.pair.a, s.posA, s.speedA) && near(s.pair.b, s.posB, s.speedB)
	}
	function scGuideReadRadar(stamp, r) {
		const pair = stamp.pair
		if (!r || r.ready !== true || r.a !== pair.a.d || r.b !== pair.b.d || r.bars !== pair.bars ||
			(r.trackA && pair.a.track && r.trackA !== pair.a.track) || (r.trackB && pair.b.track && r.trackB !== pair.b.track)) return null
		// A Hot Cue seek just BEFORE this request can leave the server on the old passage
		// until the next mix feed. Compare its forecast origin to our own at the same time.
		if (!Number.isInteger(r.at) || r.at < stamp.at || r.at > Date.now()) return null
		const elapsed = (r.at - stamp.at) / 1000
		const aligned = (deck, start, speed, position) => {
			const expected = start + (deck.playing ? elapsed * speed : 0)
			return typeof position === "number" && position >= 0 && Math.abs(position - expected) < (deck.playing ? 0.15 : 0.05)
		}
		if (!aligned(pair.a, stamp.posA, stamp.speedA, r.positionA) || !aligned(pair.b, stamp.posB, stamp.speedB, r.positionB)) return null
		for (const row of [r.voiceA, r.voiceB, r.clash])
			if (!Array.isArray(row) || row.length !== pair.bars || !row.every(v => typeof v === "number" && v >= 0 && v <= 100)) return null
		r.overlap = r.clash.filter(v => v >= 30).length
		if (!Number.isInteger(r.delayBars) || r.delayBars < 0 || r.delayBars > pair.bars || !pair.a.playing || pair.b.playing) r.delayBars = 0
		return r
	}
	function scGuideCancel() {
		const pending = root.scGuideQuery
		root.scGuideQuery = null
		if (pending) {
			pending.x.onreadystatechange = root.scNothing
			pending.x.abort()
		}
	}
	function scGuideAsk(pair, now) {
		const a = pair.a, b = pair.b
		const stamp = {pair: pair, at: now, posA: a.pos.unnormalized / a.hz, posB: b.pos.unnormalized / b.hz,
			speedA: a.bpm.unnormalized / a.own.unnormalized, speedB: b.bpm.unnormalized / b.own.unnormalized}
		if (!root.scGuideFresh(stamp, now)) return
		const x = new XMLHttpRequest()
		root.scGuideQuery = {stamp: stamp, x: x}
		x.onreadystatechange = function() {
			if (x.readyState !== 4 || !root.scGuideQuery || root.scGuideQuery.x !== x) return
			root.scGuideQuery = null
			let radar = null
			if (x.status === 200 && root.scGuideFresh(stamp, Date.now())) {
				try { radar = root.scGuideReadRadar(stamp, JSON.parse(x.responseText)) } catch (e) {}
			}
			if (radar) radar.stamp = stamp
			root.scGuideRadar = radar
		}
		x.open("GET", "http://127.0.0.1:8080/v1/enginex/performance/radar?a=" + a.d + "&b=" + b.d + "&bars=" + pair.bars)
		x.send()
	}
	function scGuideTick() {
		const pair = root.scGuideSession
		if (!pair) return
		const label = pair.drop ? root.scGuideTiming(pair) : ""
		if (label !== root.scGuideDrop) root.scGuideDrop = label
		if (!label) root.scGuideInterval = 500
		if (!pair.bars) return
		const now = Date.now()
		if (root.scGuideRadar && !root.scGuideFresh(root.scGuideRadar.stamp, now)) root.scGuideRadar = null
		if (root.scGuideQuery && !root.scGuideFresh(root.scGuideQuery.stamp, now)) root.scGuideCancel()
		if (!root.scGuideQuery && (now >= root.scGuideNextRadar || root.scGuideNextRadar - now > 1500)) {
			root.scGuideNextRadar = now + 1500
			root.scGuideAsk(pair, now)
		}
	}
	onScGuideSessionChanged: {
		root.scGuideCancel()
		root.scGuideDrop = ""
		root.scGuideRadar = null
		root.scGuideTick()
	}
	Timer {
		interval: root.scGuideInterval
		repeat: true
		running: !!root.scGuideSession
		onTriggered: root.scGuideTick()
	}
