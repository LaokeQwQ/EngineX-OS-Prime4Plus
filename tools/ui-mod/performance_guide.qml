	// PRIME 4+: the deck headers and settings share one request and one clock.
	// The Control Center hides the deck headers, but its visible preview still
	// needs a live feed. A prebuilt, hidden settings tab never opts in.
	property int scGuideViewers: 0
	property int scGuidePanels: 0
	readonly property bool scGuideConfigured: (root.scDropGuide || root.scVocalRadar) && root.scBoard === "JC11S" &&
		root.scUiLoaded && !root.scMinimalVisuals &&
		root.scGuideA >= 1 && root.scGuideA <= 4 && root.scGuideB >= 1 && root.scGuideB <= 4 && root.scGuideA !== root.scGuideB
	readonly property bool scGuideEnabled: root.scGuideConfigured && !root.scControlCenterOpen && !root.dialogOpen && !root.scBrowserVisible()
	readonly property bool scGuidePreview: root.scGuideConfigured && root.scVocalRadar && root.scControlCenterOpen && root.scGuidePanels > 0
	readonly property bool scGuideWatching: (root.scGuideEnabled && root.scGuideViewers > 0) || root.scGuidePreview
	// scShadowVisible reads the shared display map. Only a change of ownership on
	// a selected deck should invalidate our session, not another player's updates.
	readonly property bool scGuideShadowA: root.scGuideWatching && root.scShadowVisible(root.scGuideA)
	readonly property bool scGuideShadowB: root.scGuideWatching && root.scShadowVisible(root.scGuideB)
	readonly property var scGuideSession: root.scGuideWatching ? root.scGuidePair() : null
	property string scGuideDrop: ""
	property int scGuideInterval: 500
	property var scGuideRadar: null
	property var scGuideNotice: null
	property var scGuideQuery: null
	property real scGuideNextRadar: 0
	property real scGuideSince: 0

	// These bindings follow edits, transport edges and track identities. Position, beat and
	// pitch are sampled by the clock, NOT subscribed to at the rate of the waveform.
	function scGuideDeck(d, cue) {
		if (d === root.scGuideA ? root.scGuideShadowA : root.scGuideShadowB) return {d: d, reason: "local"}
		const p = name => root.scTr("/Engine/Deck" + d + "/" + name)
		const state = name => { const t = p(name); return !!(t && t.state) }
		if (state("Track/SongLoading")) return {d: d, reason: "loading"}
		if (!state("Track/SongLoaded")) return {d: d, reason: "empty"}
		if (!state("Track/SongAnalyzed")) return {d: d, reason: "tempo"}
		const preview = p("Track/CueAction")
		if (state("Track/LoopEnableState") || state("Track/SlipModeActive") || state("ExternalScratchWheelTouch") ||
			state("PlatterUserAction") || (preview && Number(preview.value) > 0)) return {d: d, reason: "transport"}
		const text = name => { const t = p("Track/" + name); return t && t.string || "" }
		const uri = text("TrackUri"), net = text("TrackNetworkPath"), track = root.scMixTrackId(d, uri)
		const hz = p("Track/SampleRate"), pos = p("Track/TrackPosition"), len = p("Track/TrackLength")
		const own = p("OriginalBPM"), bpm = p("CurrentBPM"), beat = p("BeatNumber")
		if (!hz || !(hz.value > 0) || !pos || !len || !(len.unnormalized > 0) || !own || !bpm)
			return {d: d, reason: "loading"}
		const key = "Track/QuickCue" + cue
		const mark = cue >= 1 && cue <= 8 && beat && state(key + "Exists") ? p(key + "Position") : null
		// The per-part availability bit can arrive after a file-backed stem.
		// The lamp alone is not a level; it can only veto a muted reading.
		const fileStems = root.scVocalRadar && state("Track/Stemmed")
		const vocal = fileStems || (root.scVocalRadar && state("Stems/VocalState")) ? p("Stems/VocalBackgroundActive") : null
		return {d: d, track: track, live: root.scMixStreamId(uri, net), playing: state("PlayState"),
			canMeter: !!(fileStems && vocal && vocal.state),
			reason: vocal && !vocal.state ? "muted" : !uri && !net && !track ? "missing" : "",
			hz: hz.value, pos: pos, own: own, bpm: bpm, pitch: p("SpeedState"), beat: beat,
			target: mark && mark.value >= 0 && mark.value <= len.unnormalized ? mark.value : -1}
	}
	function scGuidePair() {
		const a = root.scGuideDeck(root.scGuideA, root.scDropGuide ? root.scGuideCueA : 0)
		const b = root.scGuideDeck(root.scGuideB, root.scDropGuide ? root.scGuideCueB : 0)
		// Only the launch guide needs two Hot Cues and a running timeline.
		// Radar can preview one deck, even while paused before the set.
		const drop = root.scDropGuide && !root.scGuidePreview && a.target >= 0 && b.target >= 0 && (a.playing || b.playing)
		const bars = root.scVocalRadar && (!a.reason || !b.reason) &&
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
	function scGuideVoice(d) {
		const r = root.scGuideRadar
		if (!r) return []
		return d === root.scGuideA ? r.voiceA : d === root.scGuideB ? r.voiceB : []
	}
	// Never make a current reading into a one-bar forecast. Zero is a measured
	// quiet part, distinct from a deck with no current reading.
	function scGuideNow(d) {
		const r = root.scGuideRadar
		if (!r || !root.scVocalRadar) return -1
		const value = d === root.scGuideA ? r.nowA : d === root.scGuideB ? r.nowB : undefined
		return value === undefined ? -1 : value
	}
	function scGuideColor(d, i) {
		const row = root.scGuideVoice(d)
		if (i < 0 || i >= row.length) return "transparent"
		if (root.scGuideRadar.clash[i] >= 30) return "#ff6849"
		return row[i] >= 65 ? "#56e8d8" : row[i] >= 30 ? "#31afa5" : "#55616b"
	}
	function scGuideStatus(d) {
		const say = (en, zh, tw, es) => root.scLang === "zh-Hans" ? zh : root.scLang === "zh-Hant" ? tw : root.scLang === "es" ? es : en
		if (!root.scVocalRadar) return ""
		if (root.scMinimalVisuals) return say("Select Standard mode", "请切换到标准模式", "請切換到標準模式", "Selecciona el modo estándar")
		const left = d === root.scGuideA, pair = root.scGuideSession
		const deck = pair ? (left ? pair.a : pair.b) : root.scGuideDeck(d, 0)
		const count = root.scGuideVoice(d).length
		if (count > 0) {
			const clash = root.scGuideRadar.clash.length
			const span = count + "/" + root.scRadarBars + say(" bars · Teal: voice", " 小节 · 青色人声", " 小節 · 青色人聲", " compases · Turquesa: voz")
			return !clash ? span : span + say(" · Red: overlap ", " · 红色重叠 ", " · 紅色重疊 ", " · Rojo: cruce ") + root.scGuideRadar.overlap + "/" + clash
		}
		const level = root.scGuideNow(d)
		if (level >= 0 && !deck.reason)
			return say("Vocals now ", "当前人声 ", "目前人聲 ", "Voz ahora ") + level +
				say("/100 · Original Stems: no forecast", "/100 · 原厂分轨无预览", "/100 · 原廠分軌無預覽", "/100 · Stems originales sin previsión")
		const status = root.scGuideNotice
		const reason = deck.reason || (status && ((left ? status.reasonA : status.reasonB) || status.reason))
		switch (reason) {
		case "local": return say("Use a local deck", "请选择本机播放的盘", "請選擇本機播放的盤", "Elige un deck local")
		case "empty":
			if (root.scGuideVoice(left ? root.scGuideB : root.scGuideA).length)
				return say("Optional: load a track to compare", "可选：载入曲目比较人声重叠", "可選：載入曲目比對人聲重疊", "Opcional: carga una pista para comparar")
			return left ? say("Load a track · one deck is enough", "请载入曲目 · 可单盘预览", "請載入曲目 · 可單盤預覽", "Carga una pista · basta un deck") :
				say("Load a track to compare both decks (optional)", "请载入曲目 · 双盘可比较人声重叠（可选）", "請載入曲目 · 雙盤可比對人聲重疊（可選）", "Carga una pista para comparar ambos decks (opcional)")
		case "loading": return say("Loading track", "正在载入曲目", "正在載入曲目", "Cargando la pista")
		case "transport": return say("Exit Loop, Slip, scratch or Cue preview", "请退出循环、Slip、搓盘或 Cue 预听", "請退出循環、Slip、搓盤或 Cue 預聽", "Sal de Loop, Slip, scratch o escucha Cue")
		case "tempo": return say("Check beat analysis and BPM", "请检查节拍分析和 BPM", "請檢查節拍分析和 BPM", "Comprueba el análisis de ritmo y BPM")
		case "muted": return say("Unmute vocals", "请取消人声静音", "請取消人聲靜音", "Activa las voces")
		case "missing": return say("Prepare EngineX Stems with vocal analysis", "请准备含人声分析的 EngineX 分轨", "請準備含人聲分析的 EngineX 分軌", "Prepara Stems de EngineX con análisis de voz")
		case "native": return say("Original Stems: current vocals during playback only, no forecast", "原厂分轨仅显示播放时的当前人声，无预览", "原廠分軌僅顯示播放時的目前人聲，無預覽", "Stems originales: solo voz actual al reproducir, sin previsión")
		case "analysis": return say("Update vocal analysis on a computer", "请用电脑补充分轨的人声分析", "請用電腦補充分軌的人聲分析", "Actualiza el análisis de voz en el ordenador")
		case "short": return say("Less than one bar available", "可预览长度不足一小节", "可預覽長度不足一小節", "Hay menos de un compás disponible")
		case "rendering": return say("Waiting for live Stems", "等待实时分轨", "等待即時分軌", "Esperando Stems en tiempo real")
		case "offline": return say("Radar service unavailable", "雷达服务暂不可用", "雷達服務暫不可用", "Radar no disponible")
		case "stale": return say("Waiting for deck position", "等待盘位更新", "等待盤位更新", "Esperando posición del deck")
		default: return say("Reading vocal analysis", "正在读取人声分析", "正在讀取人聲分析", "Leyendo análisis de voz")
		}
	}
	function scGuideText(d, compact) {
		const r = root.scGuideRadar
		if (!compact && root.scGuideDrop && (d === root.scGuideA || !r || !r.overlap)) return root.scGuideDrop
		if (!r) return ""
		const tw = root.scLang === "zh-Hant", zh = root.scLang === "zh-Hans" || tw, es = root.scLang === "es"
		const level = root.scGuideNow(d)
		if (level >= 0) {
			if (compact) return (tw ? "現 " : zh ? "现 " : es ? "YA " : "NOW ") + level
			return (tw ? "目前人聲 " : zh ? "当前人声 " : es ? "VOZ AHORA " : "VOX NOW ") + level
		}
		const n = root.scGuideVoice(d).length
		if (compact || !n) return ""
		if (!r.clash.length) return (tw ? "人聲 " : zh ? "人声 " : es ? "VOZ " : "VOX ") + n +
			(tw ? "小節" : zh ? "小节" : es ? " comp" : " bars")
		if (d === root.scGuideB && r.overlap && r.delayBars > 0)
			return (tw ? "人聲 +" : zh ? "人声 +" : es ? "VOZ +" : "VOX +") + r.delayBars + (tw ? "小節" : zh ? "小节" : es ? " comp" : " bars")
		return (tw ? "重疊 " : zh ? "重叠 " : es ? "VOZ × " : "VOX × ") + r.overlap + "/" + r.clash.length
	}

	// Mirror the mix feed's CurrentBPM / OriginalBPM conversion. When Engine
	// omits CurrentBPM while cued, the feed uses the displayed pitch instead.
	function scGuideRate(deck) {
		if (deck.reason || !(deck.own.unnormalized > 0)) return 0
		const rate = deck.bpm.unnormalized > 0 ? deck.bpm.unnormalized / deck.own.unnormalized :
			1 + (parseFloat(deck.pitch && deck.pitch.string) || 0) / 100
		return rate >= 0.5 && rate <= 2 ? rate : 0
	}
	// A prediction belongs to this exact pair and playhead path. A seek, reload, pitch
	// change or timeout must never carry a reassuring empty strip to another passage.
	function scGuideFresh(s, now) {
		if (!s || s.pair !== root.scGuideSession || now < s.at || now - s.at > 2600) return false
		const near = (deck, at, rate) => {
			if (!rate) return true // this side cannot contribute forecast data
			const speed = root.scGuideRate(deck)
			const ahead = deck.playing ? (now - s.at) / 1000 * rate : 0
			return Math.abs(speed - rate) < 0.01 && Math.abs(deck.pos.unnormalized / deck.hz - at - ahead) < (deck.playing ? 0.35 : 0.05)
		}
		return near(s.pair.a, s.posA, s.speedA) && near(s.pair.b, s.posB, s.speedB)
	}
	function scGuideReadRadar(stamp, r) {
		const pair = stamp.pair
		if (!r || typeof r.ready !== "boolean" || r.a !== pair.a.d || r.b !== pair.b.d || r.bars !== pair.bars) return null
		// A Hot Cue seek just BEFORE this request can leave the server on the old passage
		// until the next mix feed. Compare its forecast origin to our own at the same time.
		if (!Number.isInteger(r.at) || r.at < stamp.at || r.at > Date.now()) return null
		const elapsed = (r.at - stamp.at) / 1000
		const aligned = (deck, start, speed, position, track, live, playing) => {
			if (!speed || deck.reason || (deck.track && track !== deck.track) || (deck.live || 0) !== (live || 0) ||
				(playing !== undefined && playing !== deck.playing)) return false
			const expected = start + (deck.playing ? elapsed * speed : 0)
			return typeof position === "number" && position >= 0 && Math.abs(position - expected) < (deck.playing ? 0.15 : 0.05)
		}
		// Never pad the missing tail with zeroes. Only two full rows can carry an
		// entry suggestion; shorter rows can compare their common prefix only.
		for (const key of ["voiceA", "voiceB", "clash"]) {
			const row = r[key] === undefined ? [] : r[key]
			if (!Array.isArray(row) || row.length > pair.bars || !row.every(v => typeof v === "number" && v >= 0 && v <= 100)) return null
			r[key] = row
		}
		const n = Math.min(r.voiceA.length, r.voiceB.length)
		if (r.ready !== (n === pair.bars) || r.clash.length !== n) return null
		const meter = (level, why, deck, playing, row) => level === undefined ||
			(Number.isInteger(level) && level >= 0 && level <= 100 && why === "native" && !row.length &&
			 deck.canMeter && !deck.live && playing === true && deck.playing)
		if (!meter(r.nowA, r.reasonA, pair.a, r.playingA, r.voiceA) ||
			!meter(r.nowB, r.reasonB, pair.b, r.playingB, r.voiceB)) return null
		const hasA = r.voiceA.length || r.nowA !== undefined, hasB = r.voiceB.length || r.nowB !== undefined
		const measured = r.nowA !== undefined || r.nowB !== undefined
		if (measured && (!Number.isInteger(r.feedAt) || r.feedAt <= 0 || r.feedAt > r.at + 250 || r.at - r.feedAt > 1250)) return null
		// Two drives can both have track #1 paused at 0:00. Wait for a new local
		// mix sample after a URI/transport change rather than trusting that match.
		if ((hasA || hasB) && root.scGuideSince &&
			(!Number.isInteger(r.feedAt) || r.feedAt < root.scGuideSince || r.feedAt > r.at + 250)) return null
		if (hasA && !aligned(pair.a, stamp.posA, stamp.speedA, r.positionA, r.trackA, r.liveIdA, r.playingA)) return null
		if (hasB && !aligned(pair.b, stamp.posB, stamp.speedB, r.positionB, r.trackB, r.liveIdB, r.playingB)) return null
		// A delayed transport may still carry a valid forecast for the other side.
		if (measured && Date.now() - r.at > 750) r.nowA = r.nowB = undefined
		r.overlap = r.clash.filter(v => v >= 30).length
		if (!r.ready || !Number.isInteger(r.delayBars) || r.delayBars < 0 || r.delayBars > pair.bars || !pair.a.playing || pair.b.playing)
			r.delayBars = 0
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
		const speedA = root.scGuideRate(a), speedB = root.scGuideRate(b)
		if (!speedA && !speedB) {
			root.scGuideRadar = null
			root.scGuideNotice = {reason: "tempo"}
			return
		}
		const stamp = {pair: pair, at: now, posA: speedA ? a.pos.unnormalized / a.hz : 0, posB: speedB ? b.pos.unnormalized / b.hz : 0,
			speedA: speedA, speedB: speedB}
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
			root.scGuideNotice = radar ? {reasonA: radar.reasonA, reasonB: radar.reasonB, reason: radar.reason} :
				{reason: x.status === 200 ? "stale" : "offline"}
			const current = radar && (radar.nowA !== undefined || radar.nowB !== undefined)
			if (radar && (radar.voiceA.length || radar.voiceB.length || current)) {
				// Reuse the existing clock and in-flight guard. Passive previews
				// and decks without a fresh reading retain the 1.5 second cadence.
				if (current) root.scGuideNextRadar = stamp.at + 500
				radar.stamp = stamp
				root.scGuideRadar = radar
			} else root.scGuideRadar = null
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
		if (now < root.scGuideSince) root.scGuideSince = now
		const radar = root.scGuideRadar
		if (radar && !root.scGuideFresh(radar.stamp, now)) root.scGuideRadar = null
		else if (radar && (radar.nowA !== undefined || radar.nowB !== undefined) && now - radar.at > 750) {
			// A delayed reply must not freeze the meter or hide a valid partner forecast.
			root.scGuideRadar = radar.voiceA.length || radar.voiceB.length ?
				Object.assign({}, radar, {nowA: undefined, nowB: undefined}) : null
		}
		if (root.scGuideQuery && !root.scGuideFresh(root.scGuideQuery.stamp, now)) {
			root.scGuideNotice = {reason: now - root.scGuideQuery.stamp.at > 2600 ? "offline" : "stale"}
			root.scGuideCancel()
		}
		if (!root.scGuideQuery && (now >= root.scGuideNextRadar || root.scGuideNextRadar - now > 1500)) {
			root.scGuideNextRadar = now + 1500
			root.scGuideAsk(pair, now)
		}
	}
	onScGuideSessionChanged: {
		root.scGuideCancel()
		root.scGuideDrop = ""
		root.scGuideSince = root.scGuideSession ? Date.now() : 0
		root.scGuideNotice = null
		root.scGuideRadar = null
		root.scGuideTick()
	}
	Timer {
		interval: root.scGuideInterval
		repeat: true
		running: !!root.scGuideSession
		onTriggered: root.scGuideTick()
	}
