	// Shared between settings.conf at boot, a partial deck query, and the
	// controller response. Apply paired settings together, never via a timer.
	// The two controller engines must agree on both ownership of SHIFT + ROLL
	// and the audio gate. A disabled gate may show a reason but must not leak
	// a Shift gesture through to a different native action. Echo is independent.
	property bool scRollShiftLayer: false
	readonly property bool scRollShiftLayerOn: scBoard === "JC11S" && scUiLoaded && scRollShiftLayer &&
		scPerformanceMode === "standard" && !scOff("stems") && !scOff("dsp-guards")
	readonly property var scRollShiftRef: scBoard === "JC11S" ? Planck.createProperty("EngineXRollShiftLayer", false, 1) : null
	readonly property var scRollReadyRef: scBoard === "JC11S" ? Planck.createProperty("EngineXRollShiftReady", false, 1) : null
	readonly property var scRollLayerDeckRefs: scBoard === "JC11S" ? [1, 2, 3, 4].map(n => Planck.createProperty("EngineXRollLayerDeck" + n, false, 1)) : []
	property bool scRollShiftSynced: false
	onScRollShiftLayerChanged: Qt.callLater(root.scPublishRollShift)
	onScRollShiftLayerOnChanged: Qt.callLater(root.scPublishRollShift)
	function scPublishRollShift() {
		if (scBoard !== "JC11S" || !scUiLoaded) return
		const layer = scRollShiftRef && Planck.getProperty("/GUI/Scripted/EngineXRollShiftLayer")
		const ready = scRollReadyRef && Planck.getProperty("/GUI/Scripted/EngineXRollShiftReady")
		scRollShiftSynced = !!(layer && layer.translator && ready && ready.translator)
		if (!scRollShiftSynced) return
		ready.translator.state = scRollShiftLayerOn
		layer.translator.state = scRollShiftLayer
	}
	function scStemPadHint() {
		if (scPerformanceMode !== "standard") return scT("Select Standard in Settings → Device → Performance.")
		if (scOff("stems")) return scT("Stems is inactive. Check Stems in the console. After leaving Club, restart Engine when stopped.")
		if (scOff("dsp-guards")) return scT("Enable DSP Guards in the console to use Stem FX.")
		if (!scHasStemsFx) return scT("Stems FX Pads unavailable on this system.")
		if (!scStemsFxOn) return scT("Enable Stems FX Pads in Profile → Playback → Stem FX.")
		return scT("Play a track with prepared Stems. Keep the target part audible.")
	}

	readonly property bool scInstantTarget: ["lan", "server", "auto"].indexOf(scStemsTarget) >= 0
	property bool scStreamStemsAuto: true
	property bool scPerfSettingsUnsaved: false
	property bool scKeyPlayHold: false
	property string scKeyPlayScale: "chromatic"
	property string scKeyPlayGlide: "off"
	property bool scKeyPlayVocal: false
	property string scBuildCurve: "even"
	property bool scBuildSpace: false
	property int scWordPitch: 0
	property bool scWordDecay: false
	property bool scRelayLatch: false
	property bool scMixMemory: true
	property bool scGigMemory: true
	property bool scDropGuide: false
	property bool scVocalRadar: false
	property int scGuideA: 1
	property int scGuideB: 2
	property int scGuideCueA: 1
	property int scGuideCueB: 1
	property int scRadarBars: 16

	function scReadPerformance(values, reset) {
		if (scBoard !== "JC11S") return
		function pick(api, disk, fallback, current, choices) {
			const value = values[api] !== undefined ? values[api] : values[disk]
			const otherwise = reset ? fallback : current
			if (value === undefined || value === null) return otherwise
			if (typeof fallback === "boolean") {
				if (value === true || value === 1 || value === "1" || value === "true") return true
				if (value === false || value === 0 || value === "0" || value === "false") return false
				return otherwise
			}
			const next = typeof fallback === "number" ? Number(value) : String(value)
			return choices.indexOf(next) >= 0 ? next : otherwise
		}
		scRollShiftLayer = pick("rollShiftLayer", "roll_shift_layer", false, scRollShiftLayer)
		scStreamStemsAuto = pick("streamStemsAuto", "stream_stems_auto", true, scStreamStemsAuto)
		scKeyPlayHold = pick("keyPlayHold", "key_play_hold", false, scKeyPlayHold)
		scKeyPlayScale = pick("keyPlayScale", "key_play_scale", "chromatic", scKeyPlayScale, ["chromatic", "major", "minor"])
		scKeyPlayGlide = pick("keyPlayGlide", "key_play_glide", "off", scKeyPlayGlide, ["off", "short", "long"])
		scKeyPlayVocal = pick("keyPlayVocal", "key_play_vocal", false, scKeyPlayVocal)
		scBuildCurve = pick("buildCurve", "build_curve", "even", scBuildCurve, ["even", "late", "early"])
		scBuildSpace = pick("buildSpace", "build_space", false, scBuildSpace)
		scWordPitch = pick("wordPitch", "word_pitch", 0, scWordPitch, [0, 12, -12, 7, -5])
		scWordDecay = pick("wordDecay", "word_decay", false, scWordDecay)
		scRelayLatch = pick("relayLatch", "relay_latch", false, scRelayLatch)
		scMixMemory = pick("mixMemory", "mix_memory", true, scMixMemory)
		scGigMemory = pick("gigMemory", "gig_memory", true, scGigMemory)
		scDropGuide = pick("dropGuide", "drop_guide", false, scDropGuide)
		scVocalRadar = pick("vocalRadar", "vocal_radar", false, scVocalRadar)
		const guideA = pick("guideA", "guide_a", 1, scGuideA, [1, 2, 3, 4])
		const guideB = pick("guideB", "guide_b", 2, scGuideB, [1, 2, 3, 4])
		scGuideCueA = pick("guideCueA", "guide_cue_a", 1, scGuideCueA, [1, 2, 3, 4, 5, 6, 7, 8])
		scGuideCueB = pick("guideCueB", "guide_cue_b", 1, scGuideCueB, [1, 2, 3, 4, 5, 6, 7, 8])
		scRadarBars = pick("radarBars", "radar_bars", 16, scRadarBars, [8, 16, 32])
		if (guideA !== guideB) { scGuideA = guideA; scGuideB = guideB }
		else if (reset) { scGuideA = 1; scGuideB = 2 }
	}

	// A dyadic fraction with 19 significant bits fits exactly in Planck's
	// float. The high bit distinguishes a published value from a fresh link.
	readonly property var scPerformanceRef: scBoard === "JC11S" ? Planck.createProperty("EngineXPerformance", 0.0, 0) : null
	property bool scPerformanceSynced: false
	readonly property int scPerformanceWord: scBoard === "JC11S" && scUiLoaded ?
		scPackPerformance() : 0
	function scPackPerformance() {
		return 0x40000 | (scKeyPlayHold ? 1 : 0) |
			(["chromatic", "major", "minor"].indexOf(scKeyPlayScale) << 1) |
			(["off", "short", "long"].indexOf(scKeyPlayGlide) << 3) |
			(scKeyPlayVocal ? 32 : 0) |
			(["even", "late", "early"].indexOf(scBuildCurve) << 6) |
			(scBuildSpace ? 256 : 0) | ([0, 12, -12, 7, -5].indexOf(scWordPitch) << 9) |
			(scWordDecay ? 4096 : 0) | (scRelayLatch ? 8192 : 0) |
			((scGuideA - 1) << 14) | ((scGuideB - 1) << 16)
	}
	onScPerformanceWordChanged: if (scPerformanceWord) Qt.callLater(root.scPublishPerformance)
	function scPublishPerformance() {
		if (!scPerformanceWord) return
		const p = scPerformanceRef && Planck.getProperty("/GUI/Scripted/EngineXPerformance")
		scPerformanceSynced = !!p && !!p.translator
		if (scPerformanceSynced) p.translator.value = scPerformanceWord / 524288.0
	}
