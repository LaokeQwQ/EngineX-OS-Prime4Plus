	// Sandbox only (stems-reanalyze-sandbox.sh): never part of a build.
	property int scReSmokeStep: 0
	Timer {
		interval: 1000; running: true; repeat: true
		onTriggered: root.scReSmoke()
	}
	function scReSmokeText(o, acc) {
		if (!o) return
		if (o.visible && typeof o.text === "string" && o.text.length) acc.push(o.text)
		if (o.children) for (let i = 0; i < o.children.length; i++) scReSmokeText(o.children[i], acc)
	}
	function scReSmoke() {
		scReSmokeStep++
		const q = root.scStemQueue
		if (scReSmokeStep === 8) {
			console.log("SR-SMOKE api queue=" + !!q + " remove=" + typeof (q && q.removeStemsFromDrive) + " render=" + typeof (q && q.startRenderTracks)
				+ " continue=" + typeof (q && q.continueStemsFileRemoval) + " tracksRemoved=" + typeof (q && q.tracksRemoved)
				+ " warning=" + typeof (q && q.showStemsFileRemovalWarning))
			if (q && q.tracksRemoved) q.tracksRemoved.connect(function(ids) { console.log("SR-SMOKE tracksRemoved " + JSON.stringify(ids) + " isArray=" + Array.isArray(ids) + " type0=" + typeof ids[0]) })
			if (q && q.showStemsFileRemovalWarning) q.showStemsFileRemovalWarning.connect(function() { console.log("SR-SMOKE warning signal") })
			const probe = {stemState: 3, isStreamingTrack: false, streamingProviderName: "", modelData: {trackId: 42, stems: 3}}
			console.log("SR-SMOKE uri=[" + root.scReUri("42") + "] occupancy=" + root.scReOccupancy("42"))
			console.log("SR-SMOKE route stemmed=" + root.scReRoute(probe, false))
			probe.stemState = 0; probe.modelData.stems = 0
			console.log("SR-SMOKE route not-stemmed=" + root.scReRoute(probe, false))
		} else if (scReSmokeStep === 10) {
			const acc = []
			scReSmokeText(root.Window.window ? root.Window.window.contentItem : null, acc)
			console.log("SR-SMOKE prompt-nodes " + JSON.stringify(acc.filter(t => /Stems|unknown|Analyze|loaded/.test(t))))
			if (q && typeof q.removeStemsFromDrive === "function") { console.log("SR-SMOKE native remove of absent id 424242"); q.removeStemsFromDrive("424242") }
		} else if (scReSmokeStep === 14) {
			console.log("SR-SMOKE DONE")
		}
	}
