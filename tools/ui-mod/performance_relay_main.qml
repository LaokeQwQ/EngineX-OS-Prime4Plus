	// Mirror the controller's relay token. Keep pending/live feedback in the
	// existing Custom tile; no banner over the waveform and no UI timer.
	readonly property var scRelayHeldRef: scBoard === "JC11S" ? Planck.createProperty("EngineXRelayHeld", 0.0, 0) : null
	function scRelayTile(d, what) {
		const a = root.scGuideA, b = root.scGuideB
		const other = d === a ? b : d === b ? a : 0
		const k = ["VOCAL", "MELODY", "BASS", "DRUMS", "MASHUP"].indexOf(what)
		if (root.scBoard !== "JC11S" || !root.scStemRollEnabled || k < 0 || d === other ||
		    !(a >= 1 && a <= 4 && b >= 1 && b <= 4) || !other) return { text: "" }
		const p = root.scRelayHeldRef && Planck.getProperty("/GUI/Scripted/EngineXRelayHeld")
		const word = p && p.translator ? Math.round(p.translator.value * 64) : 0
		const id = (d - 1) * 8 + k + 1
		const label = k === 4 ? "VOC " + d + " + INST " + other : what + " → " + other
		return { text: label + (word === id + 32 ? " …" : ""),
		         on: "/Engine/Deck" + d + "/Stems/" + ["Vocal", "Melody", "Bass", "Drums", "Vocal"][k] + "State",
		         light: ["#db63f5", "#ffac52", "#518bf6", "#20c9c4", "#f4d338"][k], fx: true, out: word === id }
	}
