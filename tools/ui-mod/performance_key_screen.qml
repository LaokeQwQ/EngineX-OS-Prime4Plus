
	// Touch and hardware pads share the controller's Key Play owner, including
	// the pre-hold key, key lock, retained hot cue and the exclusive vocal lease.
	readonly property bool scKeyPlayActive: scKeyPlayVocal || scKeyPlayHold || scKeyPlayGlide !== "off" || scKeyPlayScale !== "chromatic"
	readonly property var scKeyPlayLinks: {
		const refs = []
		if (scBoard !== "JC11S") return refs
		for (let d = 1; d <= 4; ++d) {
			refs.push(Planck.createProperty("EngineXKeyPlayTouch" + d, 0.0, 0))
			refs.push(Planck.createProperty("EngineXKeyPlayVoice" + d, 0.0, 0))
		}
		return refs
	}
	property var scKeyPlayTouches: [[], [], [], []]
	property var scKeyPlayEdges: [0, 0, 0, 0]

	function scKeyPlayPublish(d, index, semi) {
		// Exact 20-bit word: 8 held pads, 4 action (0=up,1..8=down,9=reset),
		// 5 pitch (+12), Vocal, Hold and an edge bit (CUE can reset after a hardware
		// pad without any other touch changing the last word).
		const t = scTr("/GUI/Scripted/EngineXKeyPlayTouch" + d)
		if (!t || t.editable === false) return false
		const keys = scKeyPlayTouches[d - 1]
		let mask = 0
		for (let i = 0; i < 8; ++i) if (keys[i]) mask |= 1 << i
		scKeyPlayEdges[d - 1] ^= 524288
		t.value = (scKeyPlayEdges[d - 1] + mask + index * 256 + (semi + 12) * 4096
		           + (scKeyPlayVocal ? 131072 : 0) + (scKeyPlayHold ? 262144 : 0)) / 1048576
		return true
	}

	function scKeyPlayTouchDown(d, index, semi) {
		if (!scIsKeyShiftDeck(d) || index < 0 || index > 7) return null
		const key = {deck: d, index: index}
		scKeyPlayTouches[d - 1][index] = key
		if (scKeyPlayPublish(d, index + 1, semi)) return key
		scKeyPlayTouches[d - 1][index] = null
		return null
	}

	function scKeyPlayTouchUp(key) {
		if (scKeyPlayTouches[key.deck - 1][key.index] !== key) return
		scKeyPlayTouches[key.deck - 1][key.index] = null
		scKeyPlayPublish(key.deck, 0, 0)
	}

	function scKeyPlayTouchReset(d) {
		scKeyPlayTouches[d - 1] = []
		scKeyPlayPublish(d, 9, 0)
	}

	function scKeyPlayCurrent(d) {
		const t = scTr("/GUI/Scripted/EngineXKeyPlayVoice" + d)
		return t && t.value > 0 ? Math.round(t.value * 32) - 13 : 0
	}
